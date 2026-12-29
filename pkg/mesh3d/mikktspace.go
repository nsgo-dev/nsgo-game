package mesh3d

// This file is a Go port of mikktspace.c, the MikkTSpace reference implementation, altered from the original: it writes results with glTF's handedness (bitangent toward decreasing V) and falls back to an arbitrary tangent orthogonal to the normal with W = +1 for unassigned corners. The original carries this notice:
//
// Copyright (C) 2011 by Morten S. Mikkelsen
//
// This software is provided 'as-is', without any express or implied
// warranty.  In no event will the authors be held liable for any damages
// arising from the use of this software.
//
// Permission is granted to anyone to use this software for any purpose,
// including commercial applications, and to alter it and redistribute it
// freely, subject to the following restrictions:
//
// 1. The origin of this software must not be misrepresented; you must not
//    claim that you wrote the original software. If you use this software
//    in a product, an acknowledgment in the product documentation would be
//    appreciated but is not required.
// 2. Altered source versions must be plainly marked as such, and must not be
//    misrepresented as being the original software.
// 3. This notice may not be removed or altered from any source distribution.

import (
	"cmp"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// GenerateMikkTSpaceTangents replaces m.Tangents with MikkTSpace tangents, the tangent space glTF 2.0 specifies for primitives without a TANGENT attribute and the one Blender, Substance and other bakers write normal maps in, so a baked normal map shades as it was baked.
//
// W is glTF's handedness: the bitangent, cross(normal, tangent) * W, points toward decreasing V, up the image. MikkTSpace gives each triangle corner a frame; a vertex shared by corners it gives different frames (a mirrored-UV seam whose two sides share vertices, for instance) keeps the frame of its first corner in index order, so split such vertices to match the reference exactly. A vertex no triangle uses, or whose triangles have degenerate UVs everywhere, gets an arbitrary tangent orthogonal to its normal with W = +1. Smooth normals are generated first when m has none, and tangents require one UV per position.
//
// [Mesh.GenerateTangents] is the faster, non-MikkTSpace alternative.
func (m *Mesh) GenerateMikkTSpaceTangents() error {
	return m.generateMikkTSpaceTangents(nil)
}

// GenerateMikkTSpaceTangentsReport is [Mesh.GenerateMikkTSpaceTangents] that also returns, in ascending order, the vertices given an arbitrary tangent because no triangle gives them one: a normal map shades there in a direction unrelated to the UVs.
func (m *Mesh) GenerateMikkTSpaceTangentsReport() (fallback []uint32, err error) {
	err = m.generateMikkTSpaceTangents(&fallback)
	return fallback, err
}

// generateMikkTSpaceTangents appends the vertices it gives a fallback tangent to fallback, unless that is nil.
func (m *Mesh) generateMikkTSpaceTangents(fallback *[]uint32) error {
	if m == nil {
		return fmt.Errorf("%w: nil mesh", ErrInvalidMesh)
	}
	if err := m.Validate(); err != nil {
		return err
	}
	if len(m.UVs) != len(m.Positions) {
		return fmt.Errorf("%w: tangents require one UV per position", ErrInvalidMesh)
	}
	if len(m.Normals) != len(m.Positions) {
		if err := m.GenerateNormals(true, 0); err != nil {
			return err
		}
	}
	sc := mikkScratchPool.Get().(*mikkScratch)
	defer mikkScratchPool.Put(sc)
	var rawTris []uint32
	var nTris int
	if len(m.Indices) > 0 {
		nTris = len(m.Indices) / 3
		rawTris = m.Indices[:nTris*3]
	} else {
		nTris = len(m.Positions) / 3
		rawTris = mikkResizeNoZero(&sc.rawTris, nTris*3)
		for i := range rawTris {
			rawTris[i] = uint32(i)
		}
	}
	rawInfos := mikkResizeNoZero(&sc.rawInfos, nTris)
	for triIdx := range nTris {
		rawInfos[triIdx] = mikkTri{
			origFace:   int32(triIdx),
			tspaceOffs: int32(triIdx * 3),
			vertNum:    [3]uint8{0, 1, 2},
		}
	}
	m.Tangents = make([]math3d.Vec4, len(m.Positions))
	sc.generateTrianglesDirect(m.Positions, m.Normals, m.UVs, rawTris, rawInfos, m.Tangents, mikkThresCos)
	for v, n := range m.Normals {
		if m.Tangents[v].W == 0 {
			t := orthogonalTangent(n)
			m.Tangents[v] = math3d.Vec4{X: t.X, Y: t.Y, Z: t.Z, W: 1}
			if fallback != nil {
				*fallback = append(*fallback, uint32(v))
			}
		}
	}
	return nil
}

// GenerateMikkTSpaceCorners computes per-corner MikkTSpace tangents for a mesh of triangles (3 corners) and quads (4 corners) using the default 180-degree angular threshold.
//
// Each returned [math3d.Vec4] corresponds to one face corner in the exact input face and corner order (len(out) equals the sum of len(face) over faces). W uses glTF's handedness, matching [Mesh.GenerateMikkTSpaceTangents]: the bitangent, cross(normal, tangent) * W, points toward decreasing V (up the image). Quads are split along the shorter UV-space diagonal (falling back to 3D position diagonal on ties), grouped across the original quad, and averaged at shared diagonal corners, matching the reference mikktspace.c implementation. A corner whose face is completely isolated with degenerate UVs or degenerate geometry receives an arbitrary unit tangent orthogonal to its normal with W = +1.
func GenerateMikkTSpaceCorners(faces [][]uint32, positions, normals []math3d.Vec3, uvs []math3d.Vec2) ([]math3d.Vec4, error) {
	return GenerateMikkTSpaceCornersWithThreshold(faces, positions, normals, uvs, 180)
}

// GenerateMikkTSpaceCornersReport is [GenerateMikkTSpaceCorners] that also returns, in ascending order, the corners given an arbitrary tangent, as indices into tangents.
func GenerateMikkTSpaceCornersReport(faces [][]uint32, positions, normals []math3d.Vec3, uvs []math3d.Vec2) (tangents []math3d.Vec4, fallback []uint32, err error) {
	tangents, err = generateMikkTSpaceCorners(faces, positions, normals, uvs, 180, &fallback)
	return tangents, fallback, err
}

// GenerateMikkTSpaceCornersWithThreshold computes per-corner MikkTSpace tangents for triangles and quads, splitting tangent-space subgroups at a vertex when adjacent faces' projected derivatives differ by more than angularThreshold degrees (in [0, 180]; 180 is the MikkTSpace default).
//
// See [GenerateMikkTSpaceCorners] for the output order, quad handling, glTF handedness convention, and fallback behavior. Every validation error wraps [ErrInvalidMesh].
func GenerateMikkTSpaceCornersWithThreshold(faces [][]uint32, positions, normals []math3d.Vec3, uvs []math3d.Vec2, angularThreshold float32) ([]math3d.Vec4, error) {
	return generateMikkTSpaceCorners(faces, positions, normals, uvs, angularThreshold, nil)
}

// generateMikkTSpaceCorners appends the corners it gives a fallback tangent to fallback, unless that is nil.
func generateMikkTSpaceCorners(faces [][]uint32, positions, normals []math3d.Vec3, uvs []math3d.Vec2, angularThreshold float32, fallback *[]uint32) ([]math3d.Vec4, error) {
	if len(faces) == 0 {
		return nil, fmt.Errorf("%w: no faces", ErrInvalidMesh)
	}
	nVerts := len(positions)
	if nVerts == 0 {
		return nil, fmt.Errorf("%w: no positions", ErrInvalidMesh)
	}
	if uint64(nVerts) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: %d positions exceed the uint32 index range", ErrInvalidMesh, nVerts)
	}
	if len(normals) != nVerts {
		return nil, fmt.Errorf("%w: %d normals for %d positions", ErrInvalidMesh, len(normals), nVerts)
	}
	if len(uvs) != nVerts {
		return nil, fmt.Errorf("%w: %d UVs for %d positions", ErrInvalidMesh, len(uvs), nVerts)
	}
	if !finite(angularThreshold) || angularThreshold < 0 || angularThreshold > 180 {
		return nil, fmt.Errorf("%w: angular threshold %v must be in [0, 180]", ErrInvalidMesh, angularThreshold)
	}
	for i, p := range positions {
		if !finite3(p) {
			return nil, fmt.Errorf("%w: position %d is not finite", ErrInvalidMesh, i)
		}
	}
	for i, n := range normals {
		if !finite3(n) {
			return nil, fmt.Errorf("%w: normal %d is not finite", ErrInvalidMesh, i)
		}
	}
	for i, uv := range uvs {
		if !finite(uv.X) || !finite(uv.Y) {
			return nil, fmt.Errorf("%w: UV %d is not finite", ErrInvalidMesh, i)
		}
	}

	nCorners := 0
	nTris := 0
	for f, face := range faces {
		if len(face) != 3 && len(face) != 4 {
			return nil, fmt.Errorf("%w: face %d has %d corners; want 3 or 4", ErrInvalidMesh, f, len(face))
		}
		for c, idx := range face {
			if uint64(idx) >= uint64(nVerts) {
				return nil, fmt.Errorf("%w: face %d corner %d index %d out of range [0, %d)", ErrInvalidMesh, f, c, idx, nVerts)
			}
		}
		nCorners += len(face)
		nTris += len(face) - 2
	}

	sc := mikkScratchPool.Get().(*mikkScratch)
	defer mikkScratchPool.Put(sc)

	// Build initial triangle list and corner mapping (GenerateInitialVerticesIndexList).
	rawTris := mikkResetCap(&sc.rawTris, nTris*3)
	rawInfos := mikkResetCap(&sc.rawInfos, nTris)
	cornerVerts := mikkResetCap(&sc.cornerVerts, nCorners)
	tspaceOffs := int32(0)
	for f, face := range faces {
		cornerVerts = append(cornerVerts, face...)
		if len(face) == 3 {
			rawInfos = append(rawInfos, mikkTri{
				origFace:   int32(f),
				tspaceOffs: tspaceOffs,
				vertNum:    [3]uint8{0, 1, 2},
			})
			rawTris = append(rawTris, face[0], face[1], face[2])
		} else {
			v0, v1, v2, v3 := face[0], face[1], face[2], face[3]
			distSQ02 := mikkDistSQ2(uvs[v2], uvs[v0])
			distSQ13 := mikkDistSQ2(uvs[v3], uvs[v1])
			var diag02 bool
			if distSQ02 < distSQ13 {
				diag02 = true
			} else if distSQ13 < distSQ02 {
				diag02 = false
			} else {
				pDistSQ02 := positions[v2].Sub(positions[v0]).LenSq()
				pDistSQ13 := positions[v3].Sub(positions[v1]).LenSq()
				diag02 = !(pDistSQ13 < pDistSQ02)
			}
			if diag02 {
				rawInfos = append(rawInfos,
					mikkTri{origFace: int32(f), tspaceOffs: tspaceOffs, vertNum: [3]uint8{0, 1, 2}},
					mikkTri{origFace: int32(f), tspaceOffs: tspaceOffs, vertNum: [3]uint8{0, 2, 3}},
				)
				rawTris = append(rawTris, v0, v1, v2, v0, v2, v3)
			} else {
				rawInfos = append(rawInfos,
					mikkTri{origFace: int32(f), tspaceOffs: tspaceOffs, vertNum: [3]uint8{0, 1, 3}},
					mikkTri{origFace: int32(f), tspaceOffs: tspaceOffs, vertNum: [3]uint8{1, 2, 3}},
				)
				rawTris = append(rawTris, v0, v1, v3, v1, v2, v3)
			}
		}
		tspaceOffs += int32(len(face))
	}
	sc.rawTris, sc.rawInfos, sc.cornerVerts = rawTris, rawInfos, cornerVerts

	thresCos := float32(math.Cos(float64((angularThreshold * float32(math.Pi)) / 180)))
	spaces := sc.generate(positions, normals, uvs, rawTris, rawInfos, cornerVerts, nCorners, thresCos)

	out := make([]math3d.Vec4, nCorners)
	for c := range nCorners {
		ts := spaces[c]
		if ts.counter > 0 && mikkVNotZero(ts.os) {
			w := float32(1)
			if ts.orient {
				w = -1
			}
			out[c] = math3d.Vec4{X: ts.os.X, Y: ts.os.Y, Z: ts.os.Z, W: w}
		} else {
			t := orthogonalTangent(normals[cornerVerts[c]])
			out[c] = math3d.Vec4{X: t.X, Y: t.Y, Z: t.Z, W: 1}
			if fallback != nil {
				*fallback = append(*fallback, uint32(c))
			}
		}
	}
	return out, nil
}

// orthogonalTangent returns an arbitrary unit vector orthogonal to the unit normal n.
func orthogonalTangent(n math3d.Vec3) math3d.Vec3 {
	t := math3d.Vec3Right()
	if float32(math.Abs(float64(n.Dot(t)))) > .9 {
		t = math3d.Vec3Up()
	}
	return t.Sub(n.Scale(n.Dot(t))).Norm()
}

// Triangle flags, matching mikktspace.c.
const (
	mikkMarkDegenerate  = 1
	mikkQuadOneDegenTri = 2
	mikkGroupWithAny    = 4
	mikkOrientPreserve  = 8
)

// mikkThresCos is the cosine of the default 180-degree angular threshold, as genTangSpaceDefault computes it in float32.
const mikkThresCos = float32(-1)

// mikkFltMin is C's FLT_MIN, the smallest normal float32.
const mikkFltMin = 0x1p-126

type mikkTri struct {
	neighbors  [3]int32
	group      [3]int32
	os, ot     math3d.Vec3
	magS, magT float32
	origFace   int32
	tspaceOffs int32
	vertNum    [3]uint8
	flag       uint8
}

// mikkGroup's faces are buf[start:end] of the buffer buildGroups returns: a group is complete before the next one starts, so groups share one buffer as in mikktspace.c.
type mikkGroup struct {
	start   int32
	end     int32
	vertRep uint32
	orient  bool
}

// mikkSpace is a corner's frame: os and ot are its unit tangent and bitangent, magS and magT their magnitudes, counter tracks how many quad triangles contributed (0 = unassigned, 1 or 2), and orient is whether its UVs preserve orientation.
type mikkSpace struct {
	os, ot     math3d.Vec3
	magS, magT float32
	counter    uint8
	orient     bool
}

func mikkDistSQ2(a, b math3d.Vec2) float32 {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx + dy*dy
}

func mikkNotZero(x float32) bool {
	return math.Float32frombits(math.Float32bits(x)&0x7fffffff) > mikkFltMin
}

func mikkVNotZero(v math3d.Vec3) bool {
	return mikkNotZero(v.X) || mikkNotZero(v.Y) || mikkNotZero(v.Z)
}

func mikkNormalize(v math3d.Vec3) math3d.Vec3 {
	if mikkVNotZero(v) {
		return v.Scale(1 / v.Len())
	}
	return v
}

// mikkProject returns v made orthogonal to the unit normal n and normalized.
func mikkProject(v, n math3d.Vec3) math3d.Vec3 { return mikkNormalize(v.Sub(n.Scale(n.Dot(v)))) }

// mikkAvgSpace averages two tangent spaces at a shared quad diagonal corner (AvgTSpace).
func mikkAvgSpace(a, b mikkSpace) mikkSpace {
	if a.magS == b.magS && a.magT == b.magT && a.os == b.os && a.ot == b.ot {
		return mikkSpace{os: a.os, ot: a.ot, magS: a.magS, magT: a.magT}
	}
	return mikkSpace{
		os:   mikkNormalize(a.os.Add(b.os)),
		ot:   mikkNormalize(a.ot.Add(b.ot)),
		magS: 0.5 * (a.magS + b.magS),
		magT: 0.5 * (a.magT + b.magT),
	}
}

// mikkScratch holds the buffers one MikkTSpace run needs. Runs reuse them through mikkScratchPool, since skinned and morphing normal-mapped parts regenerate tangents every frame their shape changes.
type mikkScratch struct {
	rawTris, cornerVerts, canon, welded, degenList, weldSlots []uint32
	rawInfos, degenInfos                                      []mikkTri
	faces                                                     []int32
	pairs                                                     []mikkEdgePair
	groups                                                    []mikkGroup
	spaces, subSpaces                                         []mikkSpace
	projOs, projOt                                            []math3d.Vec3
	order, members, memberIdx, subBuf                         []int32
	subEnds                                                   []int
}

var mikkScratchPool = sync.Pool{New: func() any { return new(mikkScratch) }}

// mikkResize sets *buf to n zero values, reusing its storage when it is large enough, and returns it.
func mikkResize[T any](buf *[]T, n int) []T {
	if cap(*buf) < n {
		*buf = make([]T, n)
	} else {
		*buf = (*buf)[:n]
		clear(*buf)
	}
	return *buf
}

// mikkResizeNoZero sets *buf to length n without zeroing, reusing storage when large enough.
func mikkResizeNoZero[T any](buf *[]T, n int) []T {
	if cap(*buf) < n {
		*buf = make([]T, n)
	} else {
		*buf = (*buf)[:n]
	}
	return *buf
}

// mikkResetCap resets *buf to length 0 with at least minCap capacity.
func mikkResetCap[T any](buf *[]T, minCap int) []T {
	if cap(*buf) < minCap {
		*buf = make([]T, 0, minCap)
	} else {
		*buf = (*buf)[:0]
	}
	return *buf
}

func mikkNextPow2(n int) int {
	if n <= 16 {
		return 16
	}
	return 1 << bits.Len(uint(n-1))
}

func mikkFloatBits(f float32) uint32 {
	if f == 0 {
		return 0
	}
	return math.Float32bits(f)
}

func mikkHashVertex(p, n math3d.Vec3, uv math3d.Vec2) uint64 {
	const k1 = 0x9e3779b97f4a7c15
	const k2 = 0xbf58476d1ce4e5b9
	const k3 = 0x94d049bb133111eb
	h := uint64(mikkFloatBits(p.X)) | (uint64(mikkFloatBits(p.Y)) << 32)
	h = (h ^ (uint64(mikkFloatBits(p.Z)) | (uint64(mikkFloatBits(n.X)) << 32))) * k1
	h = (h ^ (uint64(mikkFloatBits(n.Y)) | (uint64(mikkFloatBits(n.Z)) << 32))) * k2
	h = (h ^ (uint64(mikkFloatBits(uv.X)) | (uint64(mikkFloatBits(uv.Y)) << 32))) * k3
	h ^= h >> 30
	h *= k2
	h ^= h >> 27
	return h
}

// generateTrianglesDirect runs MikkTSpace over pure triangle corners (no quads) and writes per-vertex Vec4 tangents directly into outTangents (W = +1 or -1 for glTF handedness, W = 0 for unassigned vertices).
func (sc *mikkScratch) generateTrianglesDirect(pos, nrm []math3d.Vec3, uv []math3d.Vec2, rawTris []uint32, rawInfos []mikkTri, outTangents []math3d.Vec4, thresCos float32) {
	sc.generateCore(pos, nrm, uv, rawTris, rawInfos, nil, nil, outTangents, thresCos)
}

// generate runs MikkTSpace (genTangSpace) over rawTris / rawInfos and returns the frame of every output corner; the result lives in sc.
func (sc *mikkScratch) generate(pos, nrm []math3d.Vec3, uv []math3d.Vec2, rawTris []uint32, rawInfos []mikkTri, cornerVerts []uint32, nCorners int, thresCos float32) []mikkSpace {
	spaces := mikkResize(&sc.spaces, nCorners)
	sc.generateCore(pos, nrm, uv, rawTris, rawInfos, cornerVerts, spaces, nil, thresCos)
	return spaces
}

func (sc *mikkScratch) generateCore(pos, nrm []math3d.Vec3, uv []math3d.Vec2, rawTris []uint32, rawInfos []mikkTri, cornerVerts []uint32, spaces []mikkSpace, outTangents []math3d.Vec4, thresCos float32) {
	nTris := len(rawInfos)

	// Weld vertices with identical positions, normals and UVs (GenerateSharedVerticesIndexList): the first vertex in corner order with a key stands for every vertex with it.
	// Load factor <= 0.5 is guaranteed because len(pos) <= len(weldSlots)/2.
	// canon stores canonical vertex index + 1 (0 = unseen), avoiding a separate seen slice.
	weldSlots := mikkResize(&sc.weldSlots, mikkNextPow2(len(pos)*2))
	mask := uint64(len(weldSlots) - 1)
	canon := mikkResize(&sc.canon, len(pos))
	welded := mikkResizeNoZero(&sc.welded, len(rawTris))
	for i, v := range rawTris {
		cp1 := canon[v]
		if cp1 == 0 {
			p, n, t := pos[v], nrm[v], uv[v]
			h := mikkHashVertex(p, n, t) & mask
			for {
				entry := weldSlots[h]
				if entry == 0 {
					cp1 = v + 1
					weldSlots[h] = cp1
					canon[v] = cp1
					break
				}
				u := entry - 1
				if pos[u] == p && nrm[u] == n && uv[u] == t {
					cp1 = entry
					canon[v] = cp1
					break
				}
				h = (h + 1) & mask
			}
		}
		welded[i] = cp1 - 1
	}

	// Mark degenerate triangles and count them so degenInfos/degenList can be pre-sized in one allocation.
	degenCount := 0
	for t := range nTris {
		i0, i1, i2 := welded[3*t], welded[3*t+1], welded[3*t+2]
		p0, p1, p2 := pos[i0], pos[i1], pos[i2]
		if p0 == p1 || p0 == p2 || p1 == p2 {
			rawInfos[t].flag |= mikkMarkDegenerate
			degenCount++
		}
	}

	// Mark quads with exactly one degenerate triangle (DegenPrologue).
	if outTangents == nil && degenCount > 0 {
		for t := 0; t < nTris-1; {
			if rawInfos[t].origFace == rawInfos[t+1].origFace {
				degA := rawInfos[t].flag&mikkMarkDegenerate != 0
				degB := rawInfos[t+1].flag&mikkMarkDegenerate != 0
				if degA != degB {
					rawInfos[t].flag |= mikkQuadOneDegenTri
					rawInfos[t+1].flag |= mikkQuadOneDegenTri
				}
				t += 2
			} else {
				t++
			}
		}
	}

	// Partition into good triangles (in-place in rawInfos/welded, preserving relative order) and degenerate triangles (DegenPrologue).
	var infos []mikkTri
	var list []uint32
	var degenInfos []mikkTri
	var degenList []uint32
	if degenCount == 0 {
		infos = rawInfos
		list = welded
	} else {
		goodCount := 0
		degenInfos = mikkResetCap(&sc.degenInfos, degenCount)
		degenList = mikkResetCap(&sc.degenList, degenCount*3)
		for t := range nTris {
			i0, i1, i2 := welded[3*t], welded[3*t+1], welded[3*t+2]
			if rawInfos[t].flag&mikkMarkDegenerate != 0 {
				degenInfos = append(degenInfos, rawInfos[t])
				degenList = append(degenList, i0, i1, i2)
				continue
			}
			if goodCount != t {
				rawInfos[goodCount] = rawInfos[t]
				welded[3*goodCount] = i0
				welded[3*goodCount+1] = i1
				welded[3*goodCount+2] = i2
			}
			goodCount++
		}
		infos = rawInfos[:goodCount]
		list = welded[:goodCount*3]
		sc.degenInfos, sc.degenList = degenInfos, degenList
	}

	mikkInitTriInfo(infos, list, pos, uv, outTangents == nil)
	sc.buildNeighbors(infos, list, len(pos))
	groups, faces := sc.buildGroups(infos, list, len(pos))

	// For triangle-only meshes (outTangents != nil), write directly into outTangents tracking each vertex's
	// smallest winning corner index in sc.canon (dead after buildNeighbors), eliminating the 3*nTris Vec4
	// triSpaces buffer even when degenerate triangles are present.
	if outTangents != nil {
		bestCorner := sc.canon[:len(pos)]
		for i := range bestCorner {
			bestCorner[i] = math.MaxUint32
		}
		sc.generateSpaces(nil, outTangents, bestCorner, rawTris, infos, groups, faces, list, pos, nrm, thresCos)
		if len(degenInfos) > 0 {
			// Reuse dead sc.weldSlots for firstGood (index+1 of earliest good corner per welded vertex).
			firstGood := mikkResize(&sc.weldSlots, len(pos))
			for j := len(list) - 1; j >= 0; j-- {
				firstGood[list[j]] = uint32(j) + 1
			}
			for d, di := range degenInfos {
				for i := range 3 {
					if jp1 := firstGood[degenList[3*d+i]]; jp1 > 0 {
						j := int(jp1 - 1)
						srcTri, srcVert := j/3, j%3
						srcSlot := uint32(int(infos[srcTri].tspaceOffs) + int(infos[srcTri].vertNum[srcVert]))
						srcV := rawTris[srcSlot]
						// srcSlot is the smallest good-triangle corner index for its welded vertex (and thus for srcV),
						// so bestCorner[srcV] == srcSlot iff srcSlot received a non-zero tangent.
						if bestCorner[srcV] == srcSlot {
							dstSlot := uint32(int(di.tspaceOffs) + int(di.vertNum[i]))
							dstV := rawTris[dstSlot]
							if dstSlot < bestCorner[dstV] {
								bestCorner[dstV] = dstSlot
								outTangents[dstV] = outTangents[srcV]
							}
						}
					}
				}
			}
		}
		return
	}

	sc.generateSpaces(spaces, nil, nil, nil, infos, groups, faces, list, pos, nrm, thresCos)

	// Degenerate triangles and quads with one degenerate triangle (DegenEpilogue).
	if len(degenInfos) > 0 {
		firstGood := mikkResize(&sc.weldSlots, len(pos))
		for j := len(list) - 1; j >= 0; j-- {
			firstGood[list[j]] = uint32(j) + 1
		}
		for d, di := range degenInfos {
			if di.flag&mikkQuadOneDegenTri != 0 {
				continue
			}
			for i := range 3 {
				if jp1 := firstGood[degenList[3*d+i]]; jp1 > 0 {
					j := int(jp1 - 1)
					srcTri, srcVert := j/3, j%3
					srcSlot := int(infos[srcTri].tspaceOffs) + int(infos[srcTri].vertNum[srcVert])
					dstSlot := int(di.tspaceOffs) + int(di.vertNum[i])
					spaces[dstSlot] = spaces[srcSlot]
				}
			}
		}
		for t := range infos {
			if infos[t].flag&mikkQuadOneDegenTri == 0 {
				continue
			}
			pv := infos[t].vertNum
			mask := (1 << pv[0]) | (1 << pv[1]) | (1 << pv[2])
			missingIdx := 0
			if mask&2 == 0 {
				missingIdx = 1
			} else if mask&4 == 0 {
				missingIdx = 2
			} else if mask&8 == 0 {
				missingIdx = 3
			}
			offs := int(infos[t].tspaceOffs)
			dstPos := pos[cornerVerts[offs+missingIdx]]
			for i := range 3 {
				v := int(pv[i])
				if pos[cornerVerts[offs+v]] == dstPos {
					spaces[offs+missingIdx] = spaces[offs+v]
					break
				}
			}
		}
	}
}

// mikkCalcTexArea returns twice the unsigned UV-space area of a triangle (CalcTexArea).
func mikkCalcTexArea(uv []math3d.Vec2, idx []uint32) float32 {
	t1, t2, t3 := uv[idx[0]], uv[idx[1]], uv[idx[2]]
	area := (t2.X-t1.X)*(t3.Y-t1.Y) - (t2.Y-t1.Y)*(t3.X-t1.X)
	if area < 0 {
		return -area
	}
	return area
}

// mikkInitTriInfo evaluates each good triangle's first-order derivatives and orientation, then forces healthy quads to a single orientation (InitTriInfo, up to its neighbors).
func mikkInitTriInfo(infos []mikkTri, list []uint32, pos []math3d.Vec3, uv []math3d.Vec2, hasQuads bool) {
	for f := range infos {
		ti := &infos[f]
		ti.neighbors = [3]int32{-1, -1, -1}
		ti.group = [3]int32{-1, -1, -1}
		ti.flag |= mikkGroupWithAny

		v1, v2, v3 := pos[list[3*f]], pos[list[3*f+1]], pos[list[3*f+2]]
		t1, t2, t3 := uv[list[3*f]], uv[list[3*f+1]], uv[list[3*f+2]]
		t21x, t21y := t2.X-t1.X, t2.Y-t1.Y
		t31x, t31y := t3.X-t1.X, t3.Y-t1.Y
		d1, d2 := v2.Sub(v1), v3.Sub(v1)
		area := t21x*t31y - t21y*t31x
		vOs := d1.Scale(t31y).Sub(d2.Scale(t21y))
		vOt := d1.Scale(-t31x).Add(d2.Scale(t21x))
		if area > 0 {
			ti.flag |= mikkOrientPreserve
		}
		if mikkNotZero(area) {
			absArea := float32(math.Abs(float64(area)))
			lenOs, lenOt := vOs.Len(), vOt.Len()
			s := float32(1)
			if ti.flag&mikkOrientPreserve == 0 {
				s = -1
			}
			if mikkNotZero(lenOs) {
				ti.os = vOs.Scale(s / lenOs)
			}
			if mikkNotZero(lenOt) {
				ti.ot = vOt.Scale(s / lenOt)
			}
			ti.magS = lenOs / absArea
			ti.magT = lenOt / absArea
			if mikkNotZero(ti.magS) && mikkNotZero(ti.magT) {
				ti.flag &^= mikkGroupWithAny
			}
		}
	}

	// Force otherwise healthy quads to a fixed orientation.
	if !hasQuads {
		return
	}
	for t := 0; t < len(infos)-1; {
		if infos[t].origFace == infos[t+1].origFace {
			orientA := infos[t].flag&mikkOrientPreserve != 0
			orientB := infos[t+1].flag&mikkOrientPreserve != 0
			if orientA != orientB {
				chooseFirst := false
				if infos[t+1].flag&mikkGroupWithAny != 0 {
					chooseFirst = true
				} else if mikkCalcTexArea(uv, list[3*t:3*t+3]) >= mikkCalcTexArea(uv, list[3*(t+1):3*(t+1)+3]) {
					chooseFirst = true
				}
				t0, t1 := t+1, t
				if chooseFirst {
					t0, t1 = t, t+1
				}
				infos[t1].flag &^= mikkOrientPreserve
				infos[t1].flag |= infos[t0].flag & mikkOrientPreserve
			}
			t += 2
		} else {
			t++
		}
	}
}

// mikkEdge resolves which edge of the triangle with corners idx joins i0 and i1, and its two ends in the triangle's winding (GetEdge).
func mikkEdge(idx []uint32, i0, i1 uint32) (a, b uint32, edge int) {
	if idx[0] == i0 || idx[0] == i1 {
		if idx[1] == i0 || idx[1] == i1 {
			return idx[0], idx[1], 0
		}
		return idx[2], idx[0], 2
	}
	return idx[1], idx[2], 1
}

// mikkEdgePair is an edge in buildNeighbors: its higher vertex and packed metadata
// (triangle index << 3 | edge index << 1 | reversed direction bit); the lower vertex is the bucket's.
type mikkEdgePair struct{ hi, meta uint32 }

// buildNeighbors pairs each triangle edge with the edge of another triangle running the opposite way (BuildNeighborsFast). Edges sort by their lower vertex, then their higher one, then their triangle, as there: a counting sort on the lower vertex keeps triangle order, and a stable sort of each vertex's edges on the higher one finishes it in linear time for ordinary valences.
func (sc *mikkScratch) buildNeighbors(infos []mikkTri, list []uint32, nVerts int) {
	if len(infos) == 0 {
		return
	}
	// Reuse dead weldSlots (len >= nextPow2(2*nVerts) >= nVerts+1) for starts and dead canon (len == nVerts) for next.
	starts := mikkResize(&sc.weldSlots, nVerts+1)
	next := mikkResizeNoZero(&sc.canon, nVerts)
	for f := range infos {
		base := 3 * f
		v0, v1, v2 := list[base], list[base+1], list[base+2]
		starts[min(v0, v1)+1]++
		starts[min(v1, v2)+1]++
		starts[min(v2, v0)+1]++
	}
	for v := range nVerts {
		starts[v+1] += starts[v]
	}
	pairs := mikkResizeNoZero(&sc.pairs, len(infos)*3)
	copy(next, starts[:nVerts])
	packed := len(infos) < (1 << 29)
	if packed {
		for f := range infos {
			base := 3 * f
			fShift := uint32(f) << 3
			v0, v1, v2 := list[base], list[base+1], list[base+2]
			if v0 < v1 {
				pairs[next[v0]] = mikkEdgePair{v1, fShift}
				next[v0]++
			} else {
				pairs[next[v1]] = mikkEdgePair{v0, fShift | 1}
				next[v1]++
			}
			if v1 < v2 {
				pairs[next[v1]] = mikkEdgePair{v2, fShift | 2}
				next[v1]++
			} else {
				pairs[next[v2]] = mikkEdgePair{v1, fShift | 3}
				next[v2]++
			}
			if v2 < v0 {
				pairs[next[v2]] = mikkEdgePair{v0, fShift | 4}
				next[v2]++
			} else {
				pairs[next[v0]] = mikkEdgePair{v2, fShift | 5}
				next[v0]++
			}
		}
	} else {
		for f := range infos {
			base := 3 * f
			v0, v1, v2 := list[base], list[base+1], list[base+2]
			lo0, hi0 := min(v0, v1), max(v0, v1)
			pairs[next[lo0]] = mikkEdgePair{hi0, uint32(f)}
			next[lo0]++
			lo1, hi1 := min(v1, v2), max(v1, v2)
			pairs[next[lo1]] = mikkEdgePair{hi1, uint32(f)}
			next[lo1]++
			lo2, hi2 := min(v2, v0), max(v2, v0)
			pairs[next[lo2]] = mikkEdgePair{hi2, uint32(f)}
			next[lo2]++
		}
	}
	for v := range nVerts {
		bucket := pairs[starts[v]:starts[v+1]]
		if len(bucket) < 2 {
			continue
		}
		if len(bucket) > 32 {
			// A fan's hub can carry thousands of edges.
			slices.SortStableFunc(bucket, func(x, y mikkEdgePair) int { return cmp.Compare(x.hi, y.hi) })
		} else {
			for i := 1; i < len(bucket); i++ {
				for j := i; j > 0 && bucket[j].hi < bucket[j-1].hi; j-- {
					bucket[j], bucket[j-1] = bucket[j-1], bucket[j]
				}
			}
		}
		if packed {
			for i, e := range bucket {
				f := int32(e.meta >> 3)
				ea := (e.meta >> 1) & 3
				if infos[f].neighbors[ea] != -1 {
					continue
				}
				i1 := e.hi
				dirA := e.meta & 1
				for j := i + 1; j < len(bucket) && bucket[j].hi == i1; j++ {
					em := bucket[j].meta
					if (em & 1) == dirA {
						continue
					}
					t := int32(em >> 3)
					eb := (em >> 1) & 3
					if infos[t].neighbors[eb] == -1 {
						infos[f].neighbors[ea] = t
						infos[t].neighbors[eb] = f
						break
					}
				}
			}
			continue
		}
		i0 := uint32(v)
		for i, e := range bucket {
			f, i1 := int32(e.meta), e.hi
			a0, a1, ea := mikkEdge(list[3*f:3*f+3], i0, i1)
			if infos[f].neighbors[ea] != -1 {
				continue
			}
			for j := i + 1; j < len(bucket) && bucket[j].hi == i1; j++ {
				t := int32(bucket[j].meta)
				b1, b0, eb := mikkEdge(list[3*t:3*t+3], i0, i1)
				if a0 == b0 && a1 == b1 && infos[t].neighbors[eb] == -1 {
					infos[f].neighbors[ea] = t
					infos[t].neighbors[eb] = f
					break
				}
			}
		}
	}
}

// buildGroups groups the corners around each welded vertex that are connected through neighbors of the same orientation (Build4RuleGroups), returning the groups and the buffer holding their faces.
func (sc *mikkScratch) buildGroups(infos []mikkTri, list []uint32, nVerts int) ([]mikkGroup, []int32) {
	groups := mikkResetCap(&sc.groups, nVerts)
	faces := mikkResetCap(&sc.faces, len(infos)*3)
	for f := range infos {
		for i := range 3 {
			if infos[f].flag&mikkGroupWithAny != 0 || infos[f].group[i] != -1 {
				continue
			}
			g := int32(len(groups))
			groups = append(groups, mikkGroup{start: int32(len(faces)), vertRep: list[3*f+i], orient: infos[f].flag&mikkOrientPreserve != 0})
			infos[f].group[i] = g
			faces = append(faces, int32(f))
			l, r := infos[f].neighbors[i], infos[f].neighbors[(i+2)%3]
			if l >= 0 {
				faces = mikkAssign(infos, list, &groups[g], faces, l, g)
			}
			if r >= 0 {
				faces = mikkAssign(infos, list, &groups[g], faces, r, g)
			}
			groups[g].end = int32(len(faces))
		}
	}
	sc.groups, sc.faces = groups, faces
	return groups, faces
}

// mikkAssign adds triangle f to group g through its corner at the group's vertex when the orientations agree, then visits its neighbors around that vertex (AssignRecur); it returns faces with the triangles it added.
func mikkAssign(infos []mikkTri, list []uint32, grp *mikkGroup, faces []int32, f, g int32) []int32 {
	ti := &infos[f]
	i := 0
	switch grp.vertRep {
	case list[3*f]:
	case list[3*f+1]:
		i = 1
	case list[3*f+2]:
		i = 2
	default:
		return faces
	}
	if ti.group[i] != -1 {
		return faces
	}
	if ti.flag&mikkGroupWithAny != 0 && ti.group == [3]int32{-1, -1, -1} {
		// The first group to take a group-with-anything triangle sets its orientation, MikkTSpace's only order dependency.
		ti.flag &^= mikkOrientPreserve
		if grp.orient {
			ti.flag |= mikkOrientPreserve
		}
	}
	if (ti.flag&mikkOrientPreserve != 0) != grp.orient {
		return faces
	}
	faces = append(faces, f)
	ti.group[i] = g
	l, r := ti.neighbors[i], ti.neighbors[(i+2)%3]
	if l >= 0 {
		faces = mikkAssign(infos, list, grp, faces, l, g)
	}
	if r >= 0 {
		faces = mikkAssign(infos, list, grp, faces, r, g)
	}
	return faces
}

// generateSpaces splits each group into subgroups whose projected derivatives agree within the threshold and gives every corner its subgroup's frame (GenerateTSpaces). Each face's derivatives are projected once per group, and subgroups share one buffer.
func (sc *mikkScratch) generateSpaces(spaces []mikkSpace, outTangents []math3d.Vec4, bestCorner, rawTris []uint32, infos []mikkTri, groups []mikkGroup, faces []int32, list []uint32, pos, nrm []math3d.Vec3, thresCos float32) {
	projOs, projOt, order, members, memberIdx, subBuf, subEnds, subSpaces := sc.projOs, sc.projOt, sc.order, sc.members, sc.memberIdx, sc.subBuf, sc.subEnds, sc.subSpaces
	defer func() {
		sc.projOs, sc.projOt, sc.order, sc.members, sc.memberIdx, sc.subBuf, sc.subEnds, sc.subSpaces = projOs, projOt, order, members, memberIdx, subBuf, subEnds, subSpaces
	}()
	triOnly := spaces == nil
	var (
		ordFBuf      [64]int32
		ordOsBuf     [64]math3d.Vec3
		ordOtBuf     [64]math3d.Vec3
		ordOrigBuf   [64]int32
		ordFlagBuf   [64]uint8
		adjBuf       [64]uint64
		subMasksBuf  [64]uint64
		subSpacesBuf [64]mikkSpace
		subOsBuf     [64]math3d.Vec3
	)
	for g := range groups {
		grp := &groups[g]
		gf := faces[grp.start:grp.end]
		k := len(gf)
		n := nrm[grp.vertRep]
		w := float32(1)
		if grp.orient {
			w = -1
		}

		// Single-face group: no sorting, dot products, or subgroup deduplication needed.
		if k == 1 {
			f := gf[0]
			ti := &infos[f]
			fg := ti.group
			idx := 0
			if fg[1] == int32(g) {
				idx = 1
			} else if fg[2] == int32(g) {
				idx = 2
			}
			slot := int(ti.tspaceOffs) + int(ti.vertNum[idx])
			if triOnly {
				if ti.flag&mikkGroupWithAny == 0 {
					pOs := mikkProject(ti.os, n)
					os := mikkEvalSingleTri(f, pOs, list, pos, n, grp.vertRep)
					if mikkVNotZero(os) {
						v := rawTris[slot]
						if uint32(slot) < bestCorner[v] {
							bestCorner[v] = uint32(slot)
							outTangents[v] = math3d.Vec4{X: os.X, Y: os.Y, Z: os.Z, W: w}
						}
					}
				}
			} else {
				ordFBuf[0] = f
				ordOsBuf[0] = mikkProject(ti.os, n)
				ordOtBuf[0] = mikkProject(ti.ot, n)
				s := mikkEvalSpaceSorted(ordFBuf[:1], ordOsBuf[:1], ordOtBuf[:1], infos, list, pos, n, grp.vertRep)
				dst := &spaces[slot]
				if dst.counter == 1 {
					*dst = mikkAvgSpace(*dst, s)
					dst.counter = 2
					dst.orient = grp.orient
				} else {
					*dst = s
					dst.counter = 1
					dst.orient = grp.orient
				}
			}
			continue
		}

		// Common case (valence <= 64): stack-allocated sorted arrays + symmetric upper-triangle bitmask.
		if k <= 64 {
			ordF := ordFBuf[:k]
			copy(ordF, gf)
			if k <= 16 {
				for i := 1; i < k; i++ {
					key := ordF[i]
					j := i - 1
					for j >= 0 && ordF[j] > key {
						ordF[j+1] = ordF[j]
						j--
					}
					ordF[j+1] = key
				}
			} else {
				slices.Sort(ordF)
			}
			ordOs := ordOsBuf[:k]
			ordOt := ordOtBuf[:k]
			ordOrig := ordOrigBuf[:k]
			ordFlag := ordFlagBuf[:k]
			for p, f := range ordF {
				ti := &infos[f]
				ordOs[p] = mikkProject(ti.os, n)
				ordOt[p] = mikkProject(ti.ot, n)
				ordOrig[p] = ti.origFace
				ordFlag[p] = ti.flag
			}
			adj := adjBuf[:k]
			for p := range k {
				adj[p] = uint64(1) << p
			}
			allConnected := true
			for i := 0; i < k; i++ {
				fi := ordFlag[i]
				oi := ordOrig[i]
				osI, otI := ordOs[i], ordOt[i]
				for j := i + 1; j < k; j++ {
					if (fi|ordFlag[j])&mikkGroupWithAny != 0 || oi == ordOrig[j] || (osI.Dot(ordOs[j]) > thresCos && otI.Dot(ordOt[j]) > thresCos) {
						adj[i] |= uint64(1) << j
						adj[j] |= uint64(1) << i
					} else {
						allConnected = false
					}
				}
			}
			if allConnected {
				if triOnly {
					os := mikkEvalSpaceTriSorted(ordF, ordOs, infos, list, pos, n, grp.vertRep)
					if mikkVNotZero(os) {
						v4 := math3d.Vec4{X: os.X, Y: os.Y, Z: os.Z, W: w}
						for _, f := range ordF {
							ti := &infos[f]
							fg := ti.group
							idx := 0
							if fg[1] == int32(g) {
								idx = 1
							} else if fg[2] == int32(g) {
								idx = 2
							}
							slot := int(ti.tspaceOffs) + int(ti.vertNum[idx])
							v := rawTris[slot]
							if uint32(slot) < bestCorner[v] {
								bestCorner[v] = uint32(slot)
								outTangents[v] = v4
							}
						}
					}
				} else {
					s := mikkEvalSpaceSorted(ordF, ordOs, ordOt, infos, list, pos, n, grp.vertRep)
					for _, f := range ordF {
						ti := &infos[f]
						fg := ti.group
						idx := 0
						if fg[1] == int32(g) {
							idx = 1
						} else if fg[2] == int32(g) {
							idx = 2
						}
						slot := int(ti.tspaceOffs) + int(ti.vertNum[idx])
						dst := &spaces[slot]
						if dst.counter == 1 {
							*dst = mikkAvgSpace(*dst, s)
							dst.counter = 2
							dst.orient = grp.orient
						} else {
							*dst = s
							dst.counter = 1
							dst.orient = grp.orient
						}
					}
				}
				continue
			}
			nSub := 0
			for p, f := range ordF {
				m := adj[p]
				l := -1
				for si := range nSub {
					if subMasksBuf[si] == m {
						l = si
						break
					}
				}
				if l < 0 {
					l = nSub
					subMasksBuf[l] = m
					if triOnly {
						subOsBuf[l] = mikkEvalSpaceTriMask(m, ordF, ordOs, infos, list, pos, n, grp.vertRep)
					} else {
						subSpacesBuf[l] = mikkEvalSpaceMask(m, ordF, ordOs, ordOt, infos, list, pos, n, grp.vertRep)
					}
					nSub++
				}
				ti := &infos[f]
				fg := ti.group
				idx := 0
				if fg[1] == int32(g) {
					idx = 1
				} else if fg[2] == int32(g) {
					idx = 2
				}
				slot := int(ti.tspaceOffs) + int(ti.vertNum[idx])
				if triOnly {
					os := subOsBuf[l]
					if mikkVNotZero(os) {
						v := rawTris[slot]
						if uint32(slot) < bestCorner[v] {
							bestCorner[v] = uint32(slot)
							outTangents[v] = math3d.Vec4{X: os.X, Y: os.Y, Z: os.Z, W: w}
						}
					}
				} else {
					dst := &spaces[slot]
					if dst.counter == 1 {
						*dst = mikkAvgSpace(*dst, subSpacesBuf[l])
						dst.counter = 2
						dst.orient = grp.orient
					} else {
						*dst = subSpacesBuf[l]
						dst.counter = 1
						dst.orient = grp.orient
					}
				}
			}
			continue
		}

		// High-valence fallback (k > 64).
		projOs, projOt, order = projOs[:0], projOt[:0], order[:0]
		for b, f := range gf {
			projOs = append(projOs, mikkProject(infos[f].os, n))
			projOt = append(projOt, mikkProject(infos[f].ot, n))
			order = append(order, int32(b))
		}
		slices.SortFunc(order, func(x, y int32) int { return cmp.Compare(gf[x], gf[y]) })
		subBuf, subEnds, subSpaces = subBuf[:0], subEnds[:0], subSpaces[:0]
		for a, f := range gf {
			fg := infos[f].group
			idx := 0
			if fg[1] == int32(g) {
				idx = 1
			} else if fg[2] == int32(g) {
				idx = 2
			}
			of1 := infos[f].origFace
			fFlag := infos[f].flag
			paOs, paOt := projOs[a], projOt[a]
			members, memberIdx = members[:0], memberIdx[:0]
			for _, b := range order {
				t := gf[b]
				withAny := (fFlag|infos[t].flag)&mikkGroupWithAny != 0
				sameOrgFace := of1 == infos[t].origFace
				if withAny || sameOrgFace || paOs.Dot(projOs[b]) > thresCos && paOt.Dot(projOt[b]) > thresCos {
					members = append(members, t)
					memberIdx = append(memberIdx, b)
				}
			}
			l, start := -1, 0
			for si, end := range subEnds {
				if slices.Equal(subBuf[start:end], members) {
					l = si
					break
				}
				start = end
			}
			if l < 0 {
				l = len(subEnds)
				subBuf = append(subBuf, members...)
				subEnds = append(subEnds, len(subBuf))
				subSpaces = append(subSpaces, mikkEvalSpace(members, memberIdx, projOs, projOt, infos, list, pos, n, grp.vertRep))
			}
			slot := int(infos[f].tspaceOffs) + int(infos[f].vertNum[idx])
			if triOnly {
				s := subSpaces[l]
				if mikkVNotZero(s.os) {
					v := rawTris[slot]
					if uint32(slot) < bestCorner[v] {
						bestCorner[v] = uint32(slot)
						outTangents[v] = math3d.Vec4{X: s.os.X, Y: s.os.Y, Z: s.os.Z, W: w}
					}
				}
			} else {
				dst := &spaces[slot]
				if dst.counter == 1 {
					*dst = mikkAvgSpace(*dst, subSpaces[l])
					dst.counter = 2
					dst.orient = grp.orient
				} else {
					*dst = subSpaces[l]
					dst.counter = 1
					dst.orient = grp.orient
				}
			}
		}
	}
}

func mikkCornerAngle(f int32, list []uint32, pos []math3d.Vec3, n math3d.Vec3, rep uint32) float32 {
	base := 3 * int(f)
	v0, v1, v2 := list[base], list[base+1], list[base+2]
	var p0, p1, p2 math3d.Vec3
	switch {
	case v1 == rep:
		p0, p1, p2 = pos[v0], pos[v1], pos[v2]
	case v2 == rep:
		p0, p1, p2 = pos[v1], pos[v2], pos[v0]
	default:
		p0, p1, p2 = pos[v2], pos[v0], pos[v1]
	}
	e1, e2 := mikkProject(p0.Sub(p1), n), mikkProject(p2.Sub(p1), n)
	c := min(max(e1.Dot(e2), -1), 1)
	return float32(math.Acos(float64(c)))
}

func mikkEvalSingleTri(f int32, pOs math3d.Vec3, list []uint32, pos []math3d.Vec3, n math3d.Vec3, rep uint32) math3d.Vec3 {
	angle := mikkCornerAngle(f, list, pos, n, rep)
	return mikkNormalize(pOs.Scale(angle))
}

func mikkEvalSpaceTriSorted(ordF []int32, ordOs []math3d.Vec3, infos []mikkTri, list []uint32, pos []math3d.Vec3, n math3d.Vec3, rep uint32) math3d.Vec3 {
	var res math3d.Vec3
	for p, f := range ordF {
		if infos[f].flag&mikkGroupWithAny != 0 {
			continue
		}
		angle := mikkCornerAngle(f, list, pos, n, rep)
		res = res.Add(ordOs[p].Scale(angle))
	}
	return mikkNormalize(res)
}

func mikkEvalSpaceTriMask(mask uint64, ordF []int32, ordOs []math3d.Vec3, infos []mikkTri, list []uint32, pos []math3d.Vec3, n math3d.Vec3, rep uint32) math3d.Vec3 {
	var res math3d.Vec3
	for mask != 0 {
		p := bits.TrailingZeros64(mask)
		mask &= mask - 1
		f := ordF[p]
		if infos[f].flag&mikkGroupWithAny != 0 {
			continue
		}
		angle := mikkCornerAngle(f, list, pos, n, rep)
		res = res.Add(ordOs[p].Scale(angle))
	}
	return mikkNormalize(res)
}

func mikkEvalSpaceSorted(ordF []int32, ordOs, ordOt []math3d.Vec3, infos []mikkTri, list []uint32, pos []math3d.Vec3, n math3d.Vec3, rep uint32) mikkSpace {
	var res mikkSpace
	var angleSum float32
	for p, f := range ordF {
		ti := &infos[f]
		if ti.flag&mikkGroupWithAny != 0 {
			continue
		}
		angle := mikkCornerAngle(f, list, pos, n, rep)
		res.os = res.os.Add(ordOs[p].Scale(angle))
		res.ot = res.ot.Add(ordOt[p].Scale(angle))
		res.magS += angle * ti.magS
		res.magT += angle * ti.magT
		angleSum += angle
	}
	res.os = mikkNormalize(res.os)
	res.ot = mikkNormalize(res.ot)
	if angleSum > 0 {
		res.magS /= angleSum
		res.magT /= angleSum
	}
	return res
}

func mikkEvalSpaceMask(mask uint64, ordF []int32, ordOs, ordOt []math3d.Vec3, infos []mikkTri, list []uint32, pos []math3d.Vec3, n math3d.Vec3, rep uint32) mikkSpace {
	var res mikkSpace
	var angleSum float32
	for mask != 0 {
		p := bits.TrailingZeros64(mask)
		mask &= mask - 1
		f := ordF[p]
		ti := &infos[f]
		if ti.flag&mikkGroupWithAny != 0 {
			continue
		}
		angle := mikkCornerAngle(f, list, pos, n, rep)
		res.os = res.os.Add(ordOs[p].Scale(angle))
		res.ot = res.ot.Add(ordOt[p].Scale(angle))
		res.magS += angle * ti.magS
		res.magT += angle * ti.magT
		angleSum += angle
	}
	res.os = mikkNormalize(res.os)
	res.ot = mikkNormalize(res.ot)
	if angleSum > 0 {
		res.magS /= angleSum
		res.magT /= angleSum
	}
	return res
}

// mikkEvalSpace averages the projected tangents, bitangents and magnitudes of the good triangles in faces at the vertex rep, weighted by each triangle's angle there (EvalTspace).
func mikkEvalSpace(faces, localIdx []int32, projOs, projOt []math3d.Vec3, infos []mikkTri, list []uint32, pos []math3d.Vec3, n math3d.Vec3, rep uint32) mikkSpace {
	var res mikkSpace
	var angleSum float32
	for k, f := range faces {
		ti := &infos[f]
		if ti.flag&mikkGroupWithAny != 0 {
			continue
		}
		li := localIdx[k]
		angle := mikkCornerAngle(f, list, pos, n, rep)
		res.os = res.os.Add(projOs[li].Scale(angle))
		res.ot = res.ot.Add(projOt[li].Scale(angle))
		res.magS += angle * ti.magS
		res.magT += angle * ti.magT
		angleSum += angle
	}
	res.os = mikkNormalize(res.os)
	res.ot = mikkNormalize(res.ot)
	if angleSum > 0 {
		res.magS /= angleSum
		res.magT /= angleSum
	}
	return res
}
