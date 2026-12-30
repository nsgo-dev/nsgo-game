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
	"sync/atomic"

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
	sc := getMikkScratch()
	defer putMikkScratch(sc)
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
	m.Tangents = make([]math3d.Vec4, len(m.Positions))
	sc.generateTrianglesDirect(m.Positions, m.Normals, m.UVs, rawTris, nTris, m.Tangents, mikkThresCos)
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

	sc := getMikkScratch()
	defer putMikkScratch(sc)

	// Build initial triangle list and corner mapping (GenerateInitialVerticesIndexList).
	rawTris := mikkResetCap(&sc.rawTris, nTris*3)
	rawMeta := mikkResetCap(&sc.rawMeta, nTris)
	cornerVerts := mikkResetCap(&sc.cornerVerts, nCorners)
	tspaceOffs := int32(0)
	for f, face := range faces {
		cornerVerts = append(cornerVerts, face...)
		if len(face) == 3 {
			rawMeta = append(rawMeta, mikkTriMeta{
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
				rawMeta = append(rawMeta,
					mikkTriMeta{origFace: int32(f), tspaceOffs: tspaceOffs, vertNum: [3]uint8{0, 1, 2}},
					mikkTriMeta{origFace: int32(f), tspaceOffs: tspaceOffs, vertNum: [3]uint8{0, 2, 3}},
				)
				rawTris = append(rawTris, v0, v1, v2, v0, v2, v3)
			} else {
				rawMeta = append(rawMeta,
					mikkTriMeta{origFace: int32(f), tspaceOffs: tspaceOffs, vertNum: [3]uint8{0, 1, 3}},
					mikkTriMeta{origFace: int32(f), tspaceOffs: tspaceOffs, vertNum: [3]uint8{1, 2, 3}},
				)
				rawTris = append(rawTris, v0, v1, v3, v1, v2, v3)
			}
		}
		tspaceOffs += int32(len(face))
	}
	sc.rawTris, sc.rawMeta, sc.cornerVerts = rawTris, rawMeta, cornerVerts

	thresCos := float32(math.Cos(float64((angularThreshold * float32(math.Pi)) / 180)))
	spaces := sc.generate(positions, normals, uvs, rawTris, rawMeta, cornerVerts, nCorners, thresCos)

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

// Triangle flags, matching mikktspace.c plus 3 corner-assigned bits so buildGroups
// does not need a separate [3]int32 group array per triangle.
const (
	mikkMarkDegenerate    = 1
	mikkQuadOneDegenTri   = 2
	mikkGroupWithAny      = 4
	mikkOrientPreserve    = 8
	mikkCorner0Assigned   = 16
	mikkCorner1Assigned   = 32
	mikkCorner2Assigned   = 64
	mikkAnyCornerAssigned = mikkCorner0Assigned | mikkCorner1Assigned | mikkCorner2Assigned
)

// mikkThresCos is the cosine of the default 180-degree angular threshold, as genTangSpaceDefault computes it in float32.
const mikkThresCos = float32(-1)

// mikkFltMin is C's FLT_MIN, the smallest normal float32.
const mikkFltMin = 0x1p-126

// mikkBasis holds a good triangle's unit first-order surface derivatives (24 bytes).
type mikkBasis struct {
	os, ot math3d.Vec3
}

// mikkTriMeta holds quad/corner-only metadata not needed on the pure-triangle Mesh.GenerateMikkTSpaceTangents path.
type mikkTriMeta struct {
	magS, magT float32
	origFace   int32
	tspaceOffs int32
	vertNum    [3]uint8
}

// mikkGroup's faces are faces[prevEnd:end] of the buffer buildGroups returns;
// orient is packed into the high bit of vertRepOrient (8 bytes per group).
const mikkGroupOrientBit = uint32(1 << 31)

type mikkGroup struct {
	end           int32
	vertRepOrient uint32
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
	return math.Float32bits(x)&0x7fffffff > 0x00800000
}

func mikkVNotZero(v math3d.Vec3) bool {
	return mikkNotZero(v.X) || mikkNotZero(v.Y) || mikkNotZero(v.Z)
}

func mikkNormalize(v math3d.Vec3) math3d.Vec3 {
	lenSq := v.X*v.X + v.Y*v.Y + v.Z*v.Z
	if lenSq > 1e-30 {
		inv := float32(1.0 / math.Sqrt(float64(lenSq)))
		return math3d.Vec3{X: v.X * inv, Y: v.Y * inv, Z: v.Z * inv}
	}
	if mikkVNotZero(v) {
		return v.Scale(1 / v.Len())
	}
	return v
}

// mikkProject returns v made orthogonal to the unit normal n and normalized.
func mikkProject(v, n math3d.Vec3) math3d.Vec3 {
	d := n.X*v.X + n.Y*v.Y + n.Z*v.Z
	return mikkNormalize(math3d.Vec3{
		X: v.X - n.X*d,
		Y: v.Y - n.Y*d,
		Z: v.Z - n.Z*d,
	})
}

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
	neighbors, triOrig, degenOrig                             []int32
	triBasis                                                  []mikkBasis
	triFlags, degenFlags                                      []uint8
	rawMeta, degenMeta                                        []mikkTriMeta
	faces                                                     []uint32
	pairs                                                     []mikkEdgePair
	groups                                                    []mikkGroup
	spaces, subSpaces                                         []mikkSpace
	projOs, projOt                                            []math3d.Vec3
	order, members, memberIdx, subBuf                         []int32
	subEnds                                                   []int
}

// maxRetainedMikkScratchBytes bounds the single persistent MikkTSpace scratch cache slot
// so sequential scene-load calls under tight GOGC (including subdivided normal-mapped
// props up to ~60k triangles) avoid repeated sync.Pool eviction churn while keeping
// idle heap bounded to at most 8 MB.
const (
	maxRetainedMikkScratchBytes = 8 << 20
	maxPooledMikkCorners        = 1_500_000
)

var (
	mikkScratchCache atomic.Pointer[mikkScratch]
	mikkScratchPool  = sync.Pool{New: func() any { return new(mikkScratch) }}
)

func getMikkScratch() *mikkScratch {
	if sc := mikkScratchCache.Swap(nil); sc != nil {
		return sc
	}
	return mikkScratchPool.Get().(*mikkScratch)
}

func mikkScratchBytes(sc *mikkScratch) int {
	return (cap(sc.rawTris)+cap(sc.cornerVerts)+cap(sc.canon)+cap(sc.welded)+cap(sc.degenList)+cap(sc.weldSlots)+
		cap(sc.neighbors)+cap(sc.triOrig)+cap(sc.degenOrig)+cap(sc.faces)+
		cap(sc.order)+cap(sc.members)+cap(sc.memberIdx)+cap(sc.subBuf))*4 +
		cap(sc.subEnds)*8 +
		(cap(sc.triFlags) + cap(sc.degenFlags)) +
		(cap(sc.pairs)+cap(sc.groups))*8 +
		(cap(sc.projOs)+cap(sc.projOt))*12 +
		(cap(sc.rawMeta)+cap(sc.degenMeta))*20 +
		cap(sc.triBasis)*24 +
		(cap(sc.spaces)+cap(sc.subSpaces))*36
}

func putMikkScratch(sc *mikkScratch) {
	if mikkScratchBytes(sc) <= maxRetainedMikkScratchBytes {
		if mikkScratchCache.CompareAndSwap(nil, sc) {
			return
		}
	}
	if cap(sc.neighbors) <= maxPooledMikkCorners && cap(sc.pairs) <= maxPooledMikkCorners {
		mikkScratchPool.Put(sc)
	}
}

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
	// Adding +0 normalizes -0.0 to +0.0 branchlessly per IEEE 754.
	return math.Float32bits(f + 0)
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
func (sc *mikkScratch) generateTrianglesDirect(pos, nrm []math3d.Vec3, uv []math3d.Vec2, rawTris []uint32, nTris int, outTangents []math3d.Vec4, thresCos float32) {
	sc.generateCore(pos, nrm, uv, rawTris, nTris, nil, nil, nil, outTangents, thresCos)
}

// generate runs MikkTSpace (genTangSpace) over rawTris / rawMeta and returns the frame of every output corner; the result lives in sc.
func (sc *mikkScratch) generate(pos, nrm []math3d.Vec3, uv []math3d.Vec2, rawTris []uint32, rawMeta []mikkTriMeta, cornerVerts []uint32, nCorners int, thresCos float32) []mikkSpace {
	spaces := mikkResize(&sc.spaces, nCorners)
	sc.generateCore(pos, nrm, uv, rawTris, len(rawMeta), rawMeta, cornerVerts, spaces, nil, thresCos)
	return spaces
}

func (sc *mikkScratch) generateCore(pos, nrm []math3d.Vec3, uv []math3d.Vec2, rawTris []uint32, nTris int, rawMeta []mikkTriMeta, cornerVerts []uint32, spaces []mikkSpace, outTangents []math3d.Vec4, thresCos float32) {
	triOnly := outTangents != nil

	// Weld vertices with identical positions, normals and UVs (GenerateSharedVerticesIndexList): the first vertex in corner order with a key stands for every vertex with it.
	// Load factor <= 0.5 is guaranteed because len(pos) <= len(weldSlots)/2.
	// canon stores canonical vertex index + 1 (0 = unseen), avoiding a separate seen slice.
	// Delay allocating sc.welded until a vertex actually welds (or degenerate compaction needs a copy),
	// saving a full 3*nTris buffer on the common non-welding indexed mesh case.
	weldSlots := mikkResize(&sc.weldSlots, mikkNextPow2(len(pos)*2))
	mask := uint64(len(weldSlots) - 1)
	canon := mikkResize(&sc.canon, len(pos))
	flags := mikkResizeNoZero(&sc.triFlags, nTris)

	var welded []uint32
	anyWelded := false
	degenCount := 0
	if nTris > 0 {
		_ = rawTris[nTris*3-1]
		_ = flags[nTris-1]
	}
	weldVert := func(v uint32) uint32 {
		cp1 := canon[v]
		if cp1 != 0 {
			return cp1 - 1
		}
		p, n, tc := pos[v], nrm[v], uv[v]
		h := mikkHashVertex(p, n, tc) & mask
		for {
			entry := weldSlots[h]
			if entry == 0 {
				cp1 = v + 1
				weldSlots[h] = cp1
				canon[v] = cp1
				return v
			}
			u := entry - 1
			if pos[u] == p && nrm[u] == n && uv[u] == tc {
				canon[v] = entry
				return u
			}
			h = (h + 1) & mask
		}
	}
	for t := range nTris {
		base := 3 * t
		v0, v1, v2 := rawTris[base], rawTris[base+1], rawTris[base+2]
		i0 := weldVert(v0)
		i1 := weldVert(v1)
		i2 := weldVert(v2)
		if !anyWelded {
			if i0 != v0 || i1 != v1 || i2 != v2 {
				anyWelded = true
				welded = mikkResizeNoZero(&sc.welded, len(rawTris))
				copy(welded[:base], rawTris[:base])
				welded[base], welded[base+1], welded[base+2] = i0, i1, i2
			}
		} else {
			welded[base], welded[base+1], welded[base+2] = i0, i1, i2
		}
		if i0 == i1 || i0 == i2 || i1 == i2 {
			flags[t] = mikkMarkDegenerate
			degenCount++
		} else {
			p0, p1, p2 := pos[i0], pos[i1], pos[i2]
			if p0 == p1 || p0 == p2 || p1 == p2 {
				flags[t] = mikkMarkDegenerate
				degenCount++
			} else {
				flags[t] = 0
			}
		}
	}

	// Mark quads with exactly one degenerate triangle (DegenPrologue).
	if !triOnly && degenCount > 0 {
		for t := 0; t < nTris-1; {
			if rawMeta[t].origFace == rawMeta[t+1].origFace {
				degA := flags[t]&mikkMarkDegenerate != 0
				degB := flags[t+1]&mikkMarkDegenerate != 0
				if degA != degB {
					flags[t] |= mikkQuadOneDegenTri
					flags[t+1] |= mikkQuadOneDegenTri
				}
				t += 2
			} else {
				t++
			}
		}
	}

	// Partition into good triangles (preserving relative order) and degenerate triangles (DegenPrologue).
	var (
		nGood      int
		list       []uint32
		meta       []mikkTriMeta
		triOrig    []int32
		degenOrig  []int32
		degenMeta  []mikkTriMeta
		degenFlags []uint8
		degenList  []uint32
	)
	if degenCount == 0 {
		nGood = nTris
		if anyWelded {
			list = welded
		} else {
			list = rawTris
		}
		meta = rawMeta
	} else {
		srcList := rawTris
		if anyWelded {
			srcList = welded
		} else {
			welded = mikkResizeNoZero(&sc.welded, (nTris-degenCount)*3)
		}
		goodCount := 0
		degenList = mikkResetCap(&sc.degenList, degenCount*3)
		if triOnly {
			triOrig = mikkResizeNoZero(&sc.triOrig, nTris-degenCount)
			degenOrig = mikkResetCap(&sc.degenOrig, degenCount)
			for t := range nTris {
				i0, i1, i2 := srcList[3*t], srcList[3*t+1], srcList[3*t+2]
				if flags[t]&mikkMarkDegenerate != 0 {
					degenOrig = append(degenOrig, int32(t))
					degenList = append(degenList, i0, i1, i2)
					continue
				}
				triOrig[goodCount] = int32(t)
				if !anyWelded || goodCount != t {
					flags[goodCount] = flags[t]
					welded[3*goodCount] = i0
					welded[3*goodCount+1] = i1
					welded[3*goodCount+2] = i2
				}
				goodCount++
			}
			sc.degenOrig = degenOrig
		} else {
			degenMeta = mikkResetCap(&sc.degenMeta, degenCount)
			degenFlags = mikkResetCap(&sc.degenFlags, degenCount)
			for t := range nTris {
				i0, i1, i2 := srcList[3*t], srcList[3*t+1], srcList[3*t+2]
				if flags[t]&mikkMarkDegenerate != 0 {
					degenMeta = append(degenMeta, rawMeta[t])
					degenFlags = append(degenFlags, flags[t])
					degenList = append(degenList, i0, i1, i2)
					continue
				}
				if !anyWelded || goodCount != t {
					rawMeta[goodCount] = rawMeta[t]
					flags[goodCount] = flags[t]
					welded[3*goodCount] = i0
					welded[3*goodCount+1] = i1
					welded[3*goodCount+2] = i2
				}
				goodCount++
			}
			meta = rawMeta[:goodCount]
			sc.degenMeta, sc.degenFlags = degenMeta, degenFlags
		}
		nGood = goodCount
		flags = flags[:goodCount]
		list = welded[:goodCount*3]
		sc.degenList = degenList
	}

	basis := mikkResizeNoZero(&sc.triBasis, nGood)
	mikkInitTriInfo(basis, flags, meta, list, pos, uv)
	neighbors := sc.buildNeighbors(nGood, list, len(pos))
	groups, faces := sc.buildGroups(nGood, flags, neighbors, list, len(pos))

	// For triangle-only meshes (outTangents != nil), write directly into outTangents tracking each vertex's
	// smallest winning corner index in sc.canon (dead after buildNeighbors), eliminating the 3*nTris Vec4
	// triSpaces buffer even when degenerate triangles are present.
	if triOnly {
		bestCorner := sc.canon[:len(pos)]
		for i := range bestCorner {
			bestCorner[i] = math.MaxUint32
		}
		sc.generateSpaces(nil, outTangents, bestCorner, rawTris, triOrig, anyWelded, basis, flags, nil, groups, faces, list, pos, nrm, thresCos)
		if degenCount > 0 {
			// Reuse dead sc.weldSlots for firstGood (index+1 of earliest good corner per welded vertex).
			firstGood := mikkResize(&sc.weldSlots, len(pos))
			for j := len(list) - 1; j >= 0; j-- {
				firstGood[list[j]] = uint32(j) + 1
			}
			for d, origD := range degenOrig {
				for i := range 3 {
					if jp1 := firstGood[degenList[3*d+i]]; jp1 > 0 {
						j := int(jp1 - 1)
						srcTri, srcVert := j/3, j%3
						srcSlot := uint32(3*int(triOrig[srcTri]) + srcVert)
						srcV := rawTris[srcSlot]
						// srcSlot is the smallest good-triangle corner index for its welded vertex (and thus for srcV),
						// so bestCorner[srcV] == srcSlot iff srcSlot received a non-zero tangent.
						if bestCorner[srcV] == srcSlot {
							dstSlot := uint32(3*int(origD) + i)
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

	sc.generateSpaces(spaces, nil, nil, nil, nil, anyWelded, basis, flags, meta, groups, faces, list, pos, nrm, thresCos)

	// Degenerate triangles and quads with one degenerate triangle (DegenEpilogue).
	if degenCount > 0 {
		firstGood := mikkResize(&sc.weldSlots, len(pos))
		for j := len(list) - 1; j >= 0; j-- {
			firstGood[list[j]] = uint32(j) + 1
		}
		for d, dm := range degenMeta {
			if degenFlags[d]&mikkQuadOneDegenTri != 0 {
				continue
			}
			for i := range 3 {
				if jp1 := firstGood[degenList[3*d+i]]; jp1 > 0 {
					j := int(jp1 - 1)
					srcTri, srcVert := j/3, j%3
					srcSlot := int(meta[srcTri].tspaceOffs) + int(meta[srcTri].vertNum[srcVert])
					dstSlot := int(dm.tspaceOffs) + int(dm.vertNum[i])
					spaces[dstSlot] = spaces[srcSlot]
				}
			}
		}
		for t := range nGood {
			if flags[t]&mikkQuadOneDegenTri == 0 {
				continue
			}
			pv := meta[t].vertNum
			mask := (1 << pv[0]) | (1 << pv[1]) | (1 << pv[2])
			missingIdx := 0
			if mask&2 == 0 {
				missingIdx = 1
			} else if mask&4 == 0 {
				missingIdx = 2
			} else if mask&8 == 0 {
				missingIdx = 3
			}
			offs := int(meta[t].tspaceOffs)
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
func mikkInitTriInfo(basis []mikkBasis, flags []uint8, meta []mikkTriMeta, list []uint32, pos []math3d.Vec3, uv []math3d.Vec2) {
	if len(basis) == 0 {
		return
	}
	hasQuads := meta != nil
	_ = flags[len(basis)-1]
	_ = list[len(basis)*3-1]
	for f := range basis {
		fl := (flags[f] & mikkQuadOneDegenTri) | mikkGroupWithAny
		b3 := 3 * f
		i0, i1, i2 := list[b3], list[b3+1], list[b3+2]
		v1, v2, v3 := pos[i0], pos[i1], pos[i2]
		t1, t2, t3 := uv[i0], uv[i1], uv[i2]
		t21x, t21y := t2.X-t1.X, t2.Y-t1.Y
		t31x, t31y := t3.X-t1.X, t3.Y-t1.Y
		d1x, d1y, d1z := v2.X-v1.X, v2.Y-v1.Y, v2.Z-v1.Z
		d2x, d2y, d2z := v3.X-v1.X, v3.Y-v1.Y, v3.Z-v1.Z
		area := t21x*t31y - t21y*t31x
		if area > 0 {
			fl |= mikkOrientPreserve
		}
		var os, ot math3d.Vec3
		var magS, magT float32
		if mikkNotZero(area) {
			vOsX := d1x*t31y - d2x*t21y
			vOsY := d1y*t31y - d2y*t21y
			vOsZ := d1z*t31y - d2z*t21y
			vOtX := d2x*t21x - d1x*t31x
			vOtY := d2y*t21x - d1y*t31x
			vOtZ := d2z*t21x - d1z*t31x
			absArea := area
			if absArea < 0 {
				absArea = -absArea
			}
			lenOs := float32(math.Sqrt(float64(vOsX*vOsX + vOsY*vOsY + vOsZ*vOsZ)))
			lenOt := float32(math.Sqrt(float64(vOtX*vOtX + vOtY*vOtY + vOtZ*vOtZ)))
			s := float32(1)
			if fl&mikkOrientPreserve == 0 {
				s = -1
			}
			if mikkNotZero(lenOs) {
				inv := s / lenOs
				os = math3d.Vec3{X: vOsX * inv, Y: vOsY * inv, Z: vOsZ * inv}
			}
			if mikkNotZero(lenOt) {
				inv := s / lenOt
				ot = math3d.Vec3{X: vOtX * inv, Y: vOtY * inv, Z: vOtZ * inv}
			}
			invArea := 1 / absArea
			magS = lenOs * invArea
			magT = lenOt * invArea
			if mikkNotZero(magS) && mikkNotZero(magT) {
				fl &^= mikkGroupWithAny
			}
		}
		basis[f] = mikkBasis{os: os, ot: ot}
		flags[f] = fl
		if hasQuads {
			meta[f].magS = magS
			meta[f].magT = magT
		}
	}

	// Force otherwise healthy quads to a fixed orientation.
	if !hasQuads {
		return
	}
	for t := 0; t < len(meta)-1; {
		if meta[t].origFace == meta[t+1].origFace {
			orientA := flags[t]&mikkOrientPreserve != 0
			orientB := flags[t+1]&mikkOrientPreserve != 0
			if orientA != orientB {
				chooseFirst := false
				if flags[t+1]&mikkGroupWithAny != 0 {
					chooseFirst = true
				} else if mikkCalcTexArea(uv, list[3*t:3*t+3]) >= mikkCalcTexArea(uv, list[3*(t+1):3*(t+1)+3]) {
					chooseFirst = true
				}
				t0, t1 := t+1, t
				if chooseFirst {
					t0, t1 = t, t+1
				}
				flags[t1] = (flags[t1] &^ mikkOrientPreserve) | (flags[t0] & mikkOrientPreserve)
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
func (sc *mikkScratch) buildNeighbors(nTris int, list []uint32, nVerts int) []int32 {
	neighbors := mikkResizeNoZero(&sc.neighbors, nTris*3)
	for i := range neighbors {
		neighbors[i] = -1
	}
	if nTris == 0 {
		return neighbors
	}
	// Reuse dead weldSlots (len >= nextPow2(2*nVerts) >= nVerts+1) for starts and dead canon (len == nVerts) for next.
	starts := mikkResize(&sc.weldSlots, nVerts+1)
	next := mikkResizeNoZero(&sc.canon, nVerts)
	for f := range nTris {
		base := 3 * f
		v0, v1, v2 := list[base], list[base+1], list[base+2]
		starts[min(v0, v1)+1]++
		starts[min(v1, v2)+1]++
		starts[min(v2, v0)+1]++
	}
	for v := range nVerts {
		starts[v+1] += starts[v]
	}
	pairs := mikkResizeNoZero(&sc.pairs, nTris*3)
	copy(next, starts[:nVerts])
	packed := nTris < (1 << 29)
	if packed {
		for f := range nTris {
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
		for f := range nTris {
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
		s0, s1 := starts[v], starts[v+1]
		blen := s1 - s0
		if blen < 2 {
			continue
		}
		bucket := pairs[s0:s1]
		if blen == 2 && packed {
			e0, e1 := bucket[0], bucket[1]
			if e0.hi == e1.hi && (e0.meta^e1.meta)&1 != 0 {
				f0 := int32(e0.meta >> 3)
				ea0 := (e0.meta >> 1) & 3
				f1 := int32(e1.meta >> 3)
				ea1 := (e1.meta >> 1) & 3
				neighbors[3*uint32(f0)+ea0] = f1
				neighbors[3*uint32(f1)+ea1] = f0
			}
			continue
		}
		if blen > 32 {
			// A fan's hub can carry thousands of edges.
			slices.SortStableFunc(bucket, func(x, y mikkEdgePair) int { return cmp.Compare(x.hi, y.hi) })
		} else {
			for i := uint32(1); i < blen; i++ {
				key := bucket[i]
				j := i
				for j > 0 && key.hi < bucket[j-1].hi {
					bucket[j] = bucket[j-1]
					j--
				}
				bucket[j] = key
			}
		}
		if packed {
			for i := 0; i < len(bucket); {
				e := bucket[i]
				i1 := e.hi
				runEnd := i + 1
				for runEnd < len(bucket) && bucket[runEnd].hi == i1 {
					runEnd++
				}
				runLen := runEnd - i
				if runLen == 2 {
					e1 := bucket[i+1]
					if (e.meta^e1.meta)&1 != 0 {
						f0 := int32(e.meta >> 3)
						ea0 := (e.meta >> 1) & 3
						f1 := int32(e1.meta >> 3)
						ea1 := (e1.meta >> 1) & 3
						neighbors[3*uint32(f0)+ea0] = f1
						neighbors[3*uint32(f1)+ea1] = f0
					}
				} else if runLen > 2 {
					for a := i; a < runEnd; a++ {
						eaMeta := bucket[a].meta
						f := int32(eaMeta >> 3)
						ea := (eaMeta >> 1) & 3
						cA := 3*uint32(f) + ea
						if neighbors[cA] != -1 {
							continue
						}
						dirA := eaMeta & 1
						for b := a + 1; b < runEnd; b++ {
							ebMeta := bucket[b].meta
							if (ebMeta & 1) == dirA {
								continue
							}
							t := int32(ebMeta >> 3)
							eb := (ebMeta >> 1) & 3
							cB := 3*uint32(t) + eb
							if neighbors[cB] == -1 {
								neighbors[cA] = t
								neighbors[cB] = f
								break
							}
						}
					}
				}
				i = runEnd
			}
			continue
		}
		i0 := uint32(v)
		for i, e := range bucket {
			f, i1 := int32(e.meta), e.hi
			a0, a1, ea := mikkEdge(list[3*f:3*f+3], i0, i1)
			if neighbors[3*int(f)+ea] != -1 {
				continue
			}
			for j := i + 1; j < len(bucket) && bucket[j].hi == i1; j++ {
				t := int32(bucket[j].meta)
				b1, b0, eb := mikkEdge(list[3*t:3*t+3], i0, i1)
				if a0 == b0 && a1 == b1 && neighbors[3*int(t)+eb] == -1 {
					neighbors[3*int(f)+ea] = t
					neighbors[3*int(t)+eb] = f
					break
				}
			}
		}
	}
	return neighbors
}

var mikkPrevCorner = [3]int{2, 0, 1}

// buildGroups groups the corners around each welded vertex that are connected through neighbors of the same orientation (Build4RuleGroups), returning the groups and the packed (f<<2 | cornerIdx) buffer holding their faces.
func (sc *mikkScratch) buildGroups(nTris int, flags []uint8, neighbors []int32, list []uint32, nVerts int) ([]mikkGroup, []uint32) {
	groups := mikkResetCap(&sc.groups, nVerts)
	faces := mikkResizeNoZero(&sc.faces, nTris*3)
	nFaces := 0
	for f := range nTris {
		fl0 := flags[f]
		if fl0&mikkGroupWithAny != 0 || fl0&mikkAnyCornerAssigned == mikkAnyCornerAssigned {
			continue
		}
		fBase := 3 * f
		for i := range 3 {
			cMask0 := uint8(mikkCorner0Assigned << uint(i))
			if flags[f]&cMask0 != 0 {
				continue
			}
			orientBit := flags[f] & mikkOrientPreserve
			vertRep := list[fBase+i]
			flags[f] |= cMask0
			faces[nFaces] = (uint32(f) << 2) | uint32(i)
			nFaces++
			// Walk both incident fan directions iteratively: every triangle has at most 2 edges
			// incident to vertRep, and buildNeighbors links edges symmetrically, so each direction
			// is a simple chain/cycle matching AssignRecur's exact visit order with zero recursion.
			l := neighbors[fBase+i]
			r := neighbors[fBase+mikkPrevCorner[i]]
			for dir := range 2 {
				cur := l
				if dir == 1 {
					cur = r
				}
				prev := int32(f)
				closedLoop := false
				for cur >= 0 {
					if cur == int32(f) {
						closedLoop = true
						break
					}
					cBase := 3 * int(cur)
					var ci int
					if list[cBase] == vertRep {
						ci = 0
					} else if list[cBase+1] == vertRep {
						ci = 1
					} else if list[cBase+2] == vertRep {
						ci = 2
					} else {
						cur = -1
						continue
					}
					fl := flags[cur]
					cMask := uint8(mikkCorner0Assigned << uint(ci))
					if fl&cMask != 0 {
						break
					}
					if fl&mikkGroupWithAny != 0 && fl&mikkAnyCornerAssigned == 0 {
						// The first group to take a group-with-anything triangle sets its orientation, MikkTSpace's only order dependency.
						fl = (fl &^ mikkOrientPreserve) | orientBit
					}
					if fl&mikkOrientPreserve != orientBit {
						break
					}
					flags[cur] = fl | cMask
					faces[nFaces] = (uint32(cur) << 2) | uint32(ci)
					nFaces++
					nl := neighbors[cBase+ci]
					nr := neighbors[cBase+mikkPrevCorner[ci]]
					if nl == prev {
						prev, cur = cur, nr
					} else {
						prev, cur = cur, nl
					}
				}
				if closedLoop {
					break
				}
			}
			vo := vertRep
			if orientBit != 0 {
				vo |= mikkGroupOrientBit
			}
			groups = append(groups, mikkGroup{end: int32(nFaces), vertRepOrient: vo})
		}
	}
	faces = faces[:nFaces]
	sc.groups, sc.faces = groups, faces
	return groups, faces
}

// generateSpaces splits each group into subgroups whose projected derivatives agree within the threshold and gives every corner its subgroup's frame (GenerateTSpaces). Each face's derivatives are projected once per group, and subgroups share one buffer.
func (sc *mikkScratch) generateSpaces(spaces []mikkSpace, outTangents []math3d.Vec4, bestCorner, rawTris []uint32, triOrig []int32, anyWelded bool, basis []mikkBasis, flags []uint8, meta []mikkTriMeta, groups []mikkGroup, faces []uint32, list []uint32, pos, nrm []math3d.Vec3, thresCos float32) {
	projOs, projOt, order, members, memberIdx, subBuf, subEnds, subSpaces := sc.projOs, sc.projOt, sc.order, sc.members, sc.memberIdx, sc.subBuf, sc.subEnds, sc.subSpaces
	defer func() {
		sc.projOs, sc.projOt, sc.order, sc.members, sc.memberIdx, sc.subBuf, sc.subEnds, sc.subSpaces = projOs, projOt, order, members, memberIdx, subBuf, subEnds, subSpaces
	}()
	triOnly := spaces == nil
	hasTriOrig := triOrig != nil
	defaultThres := thresCos == mikkThresCos
	var (
		ordFCBuf     [64]uint32
		ordOsBuf     [64]math3d.Vec3
		ordOtBuf     [64]math3d.Vec3
		ordOrigBuf   [64]int32
		ordFlagBuf   [64]uint8
		adjBuf       [64]uint64
		subMasksBuf  [64]uint64
		subSpacesBuf [64]mikkSpace
		subOsBuf     [64]math3d.Vec3
	)
	start := int32(0)
	for g := range groups {
		grp := groups[g]
		gf := faces[start:grp.end]
		start = grp.end
		k := len(gf)
		vertRep := grp.vertRepOrient &^ mikkGroupOrientBit
		orient := grp.vertRepOrient&mikkGroupOrientBit != 0
		pRep := pos[vertRep]
		n := nrm[vertRep]
		w := float32(1)
		if orient {
			w = -1
		}

		// Single-face group: no sorting, dot products, or subgroup deduplication needed.
		if k == 1 {
			fc := gf[0]
			f := fc >> 2
			idx := fc & 3
			if triOnly {
				if flags[f]&mikkGroupWithAny == 0 {
					pOs := mikkProject(basis[f].os, n)
					os := mikkEvalSingleTri(f, idx, pOs, list, pos, pRep, n)
					if mikkVNotZero(os) {
						var slot uint32
						if hasTriOrig {
							slot = uint32(3*int(triOrig[f])) + idx
						} else {
							slot = 3*f + idx
						}
						v := vertRep
						if anyWelded {
							v = rawTris[slot]
						}
						if slot < bestCorner[v] {
							bestCorner[v] = slot
							outTangents[v] = math3d.Vec4{X: os.X, Y: os.Y, Z: os.Z, W: w}
						}
					}
				}
			} else {
				ordFCBuf[0] = fc
				ordOsBuf[0] = mikkProject(basis[f].os, n)
				ordOtBuf[0] = mikkProject(basis[f].ot, n)
				s := mikkEvalSpaceSorted(ordFCBuf[:1], ordOsBuf[:1], ordOtBuf[:1], flags, meta, list, pos, pRep, n)
				slot := int(meta[f].tspaceOffs) + int(meta[f].vertNum[idx])
				dst := &spaces[slot]
				if dst.counter == 1 {
					*dst = mikkAvgSpace(*dst, s)
					dst.counter = 2
					dst.orient = orient
				} else {
					*dst = s
					dst.counter = 1
					dst.orient = orient
				}
			}
			continue
		}

		// Fast path for pure-triangle default 180-degree threshold (Mesh.GenerateMikkTSpaceTangents):
		// single pass over gf verifies the provably-exact O(k) all-connected certificate (cos > 0.01
		// against a reference face => pairwise dot > -1 by spherical triangle inequality) while
		// simultaneously accumulating the angle-weighted tangent.
		if triOnly && defaultThres && k <= 64 {
			if os, minFC, ok := mikkEvalFastTriGroup(gf, basis, flags, list, pos, pRep, n); ok {
				if mikkVNotZero(os) {
					v4 := math3d.Vec4{X: os.X, Y: os.Y, Z: os.Z, W: w}
					if !anyWelded && !hasTriOrig {
						slot := 3*(minFC>>2) + (minFC & 3)
						if slot < bestCorner[vertRep] {
							bestCorner[vertRep] = slot
							outTangents[vertRep] = v4
						}
					} else if !hasTriOrig {
						for _, fc := range gf {
							slot := 3*(fc>>2) + (fc & 3)
							v := rawTris[slot]
							if slot < bestCorner[v] {
								bestCorner[v] = slot
								outTangents[v] = v4
							}
						}
					} else {
						for _, fc := range gf {
							slot := uint32(3*int(triOrig[fc>>2])) + (fc & 3)
							v := rawTris[slot]
							if slot < bestCorner[v] {
								bestCorner[v] = slot
								outTangents[v] = v4
							}
						}
					}
				}
				continue
			}
		}

		// Common case (valence <= 64): stack-allocated arrays + exact O(k^2) subgroup check.
		if k <= 64 {
			ordOs := ordOsBuf[:k]
			ordOt := ordOtBuf[:k]
			ordFlag := ordFlagBuf[:k]
			// Check allConnected directly in gf order first so all-connected groups match the
			// single-pass triangle path's exact floating-point summation order without sorting.
			for p, fc := range gf {
				f := fc >> 2
				b := basis[f]
				ordOs[p] = mikkProject(b.os, n)
				ordOt[p] = mikkProject(b.ot, n)
				ordFlag[p] = flags[f]
			}
			allConnected := true
			if triOnly {
				for i := 0; i < k && allConnected; i++ {
					fi := ordFlag[i]
					osI, otI := ordOs[i], ordOt[i]
					for j := i + 1; j < k; j++ {
						if (fi|ordFlag[j])&mikkGroupWithAny == 0 && !(osI.Dot(ordOs[j]) > thresCos && otI.Dot(ordOt[j]) > thresCos) {
							allConnected = false
							break
						}
					}
				}
			} else {
				ordOrig := ordOrigBuf[:k]
				for p, fc := range gf {
					ordOrig[p] = meta[fc>>2].origFace
				}
				for i := 0; i < k && allConnected; i++ {
					fi := ordFlag[i]
					oi := ordOrig[i]
					osI, otI := ordOs[i], ordOt[i]
					for j := i + 1; j < k; j++ {
						if (fi|ordFlag[j])&mikkGroupWithAny == 0 && oi != ordOrig[j] && !(osI.Dot(ordOs[j]) > thresCos && otI.Dot(ordOt[j]) > thresCos) {
							allConnected = false
							break
						}
					}
				}
			}

			if allConnected {
				if triOnly {
					os := mikkEvalSpaceTriSorted(gf, ordOs, ordFlag, list, pos, pRep, n)
					if mikkVNotZero(os) {
						v4 := math3d.Vec4{X: os.X, Y: os.Y, Z: os.Z, W: w}
						if !anyWelded && !hasTriOrig {
							minFC := gf[0]
							for _, fc := range gf[1:] {
								if fc < minFC {
									minFC = fc
								}
							}
							slot := 3*(minFC>>2) + (minFC & 3)
							if slot < bestCorner[vertRep] {
								bestCorner[vertRep] = slot
								outTangents[vertRep] = v4
							}
						} else if !hasTriOrig {
							for _, fc := range gf {
								slot := 3*(fc>>2) + (fc & 3)
								v := rawTris[slot]
								if slot < bestCorner[v] {
									bestCorner[v] = slot
									outTangents[v] = v4
								}
							}
						} else {
							for _, fc := range gf {
								slot := uint32(3*int(triOrig[fc>>2])) + (fc & 3)
								v := rawTris[slot]
								if slot < bestCorner[v] {
									bestCorner[v] = slot
									outTangents[v] = v4
								}
							}
						}
					}
				} else {
					s := mikkEvalSpaceSorted(gf, ordOs, ordOt, flags, meta, list, pos, pRep, n)
					for _, fc := range gf {
						f := fc >> 2
						idx := fc & 3
						slot := int(meta[f].tspaceOffs) + int(meta[f].vertNum[idx])
						dst := &spaces[slot]
						if dst.counter == 1 {
							*dst = mikkAvgSpace(*dst, s)
							dst.counter = 2
							dst.orient = orient
						} else {
							*dst = s
							dst.counter = 1
							dst.orient = orient
						}
					}
				}
				continue
			}

			// Disconnected subgroups: sort ordFC canonically and build symmetric adjacency bitmasks.
			ordFC := ordFCBuf[:k]
			copy(ordFC, gf)
			if k <= 16 {
				for i := 1; i < k; i++ {
					key := ordFC[i]
					j := i - 1
					for j >= 0 && ordFC[j] > key {
						ordFC[j+1] = ordFC[j]
						j--
					}
					ordFC[j+1] = key
				}
			} else {
				slices.Sort(ordFC)
			}
			for p, fc := range ordFC {
				f := fc >> 2
				b := basis[f]
				ordOs[p] = mikkProject(b.os, n)
				ordOt[p] = mikkProject(b.ot, n)
				ordFlag[p] = flags[f]
			}
			adj := adjBuf[:k]
			for p := range k {
				adj[p] = uint64(1) << p
			}
			if triOnly {
				for i := 0; i < k; i++ {
					fi := ordFlag[i]
					osI, otI := ordOs[i], ordOt[i]
					for j := i + 1; j < k; j++ {
						if (fi|ordFlag[j])&mikkGroupWithAny != 0 || (osI.Dot(ordOs[j]) > thresCos && otI.Dot(ordOt[j]) > thresCos) {
							adj[i] |= uint64(1) << j
							adj[j] |= uint64(1) << i
						}
					}
				}
			} else {
				ordOrig := ordOrigBuf[:k]
				for p, fc := range ordFC {
					ordOrig[p] = meta[fc>>2].origFace
				}
				for i := 0; i < k; i++ {
					fi := ordFlag[i]
					oi := ordOrig[i]
					osI, otI := ordOs[i], ordOt[i]
					for j := i + 1; j < k; j++ {
						if (fi|ordFlag[j])&mikkGroupWithAny != 0 || oi == ordOrig[j] || (osI.Dot(ordOs[j]) > thresCos && otI.Dot(ordOt[j]) > thresCos) {
							adj[i] |= uint64(1) << j
							adj[j] |= uint64(1) << i
						}
					}
				}
			}

			nSub := 0
			for p, fc := range ordFC {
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
						subOsBuf[l] = mikkEvalSpaceTriMask(m, ordFC, ordOs, ordFlag, list, pos, pRep, n)
					} else {
						subSpacesBuf[l] = mikkEvalSpaceMask(m, ordFC, ordOs, ordOt, flags, meta, list, pos, pRep, n)
					}
					nSub++
				}
				f := fc >> 2
				idx := fc & 3
				if triOnly {
					os := subOsBuf[l]
					if mikkVNotZero(os) {
						var slot uint32
						if hasTriOrig {
							slot = uint32(3*int(triOrig[f])) + idx
						} else {
							slot = 3*f + idx
						}
						v := vertRep
						if anyWelded {
							v = rawTris[slot]
						}
						if slot < bestCorner[v] {
							bestCorner[v] = slot
							outTangents[v] = math3d.Vec4{X: os.X, Y: os.Y, Z: os.Z, W: w}
						}
					}
				} else {
					slot := int(meta[f].tspaceOffs) + int(meta[f].vertNum[idx])
					dst := &spaces[slot]
					if dst.counter == 1 {
						*dst = mikkAvgSpace(*dst, subSpacesBuf[l])
						dst.counter = 2
						dst.orient = orient
					} else {
						*dst = subSpacesBuf[l]
						dst.counter = 1
						dst.orient = orient
					}
				}
			}
			continue
		}

		// High-valence fallback (k > 64).
		projOs, projOt, order = projOs[:0], projOt[:0], order[:0]
		for b, fc := range gf {
			f := fc >> 2
			projOs = append(projOs, mikkProject(basis[f].os, n))
			projOt = append(projOt, mikkProject(basis[f].ot, n))
			order = append(order, int32(b))
		}
		slices.SortFunc(order, func(x, y int32) int { return cmp.Compare(gf[x], gf[y]) })
		subBuf, subEnds, subSpaces = subBuf[:0], subEnds[:0], subSpaces[:0]
		for a, fc := range gf {
			f := fc >> 2
			idx := fc & 3
			fFlag := flags[f]
			paOs, paOt := projOs[a], projOt[a]
			members, memberIdx = members[:0], memberIdx[:0]
			if triOnly {
				for _, b := range order {
					tfc := gf[b]
					t := tfc >> 2
					if (fFlag|flags[t])&mikkGroupWithAny != 0 || (paOs.Dot(projOs[b]) > thresCos && paOt.Dot(projOt[b]) > thresCos) {
						members = append(members, int32(tfc))
						memberIdx = append(memberIdx, b)
					}
				}
			} else {
				of1 := meta[f].origFace
				for _, b := range order {
					tfc := gf[b]
					t := tfc >> 2
					if (fFlag|flags[t])&mikkGroupWithAny != 0 || of1 == meta[t].origFace || (paOs.Dot(projOs[b]) > thresCos && paOt.Dot(projOt[b]) > thresCos) {
						members = append(members, int32(tfc))
						memberIdx = append(memberIdx, b)
					}
				}
			}
			l, subStart := -1, 0
			for si, end := range subEnds {
				if slices.Equal(subBuf[subStart:end], members) {
					l = si
					break
				}
				subStart = end
			}
			if l < 0 {
				l = len(subEnds)
				subBuf = append(subBuf, members...)
				subEnds = append(subEnds, len(subBuf))
				subSpaces = append(subSpaces, mikkEvalSpace(members, memberIdx, projOs, projOt, flags, meta, list, pos, pRep, n))
			}
			if triOnly {
				s := subSpaces[l]
				if mikkVNotZero(s.os) {
					var slot uint32
					if hasTriOrig {
						slot = uint32(3*int(triOrig[f])) + idx
					} else {
						slot = 3*f + idx
					}
					v := rawTris[slot]
					if slot < bestCorner[v] {
						bestCorner[v] = slot
						outTangents[v] = math3d.Vec4{X: s.os.X, Y: s.os.Y, Z: s.os.Z, W: w}
					}
				}
			} else {
				slot := int(meta[f].tspaceOffs) + int(meta[f].vertNum[idx])
				dst := &spaces[slot]
				if dst.counter == 1 {
					*dst = mikkAvgSpace(*dst, subSpaces[l])
					dst.counter = 2
					dst.orient = orient
				} else {
					*dst = subSpaces[l]
					dst.counter = 1
					dst.orient = orient
				}
			}
		}
	}
}

// mikkEvalFastTriGroup checks the exact O(k) all-connected certificate for thresCos == -1
// and accumulates the angle-weighted tangent in a single pass over gf without touching
// generateSpaces's stack arrays.
func mikkEvalFastTriGroup(gf []uint32, basis []mikkBasis, flags []uint8, list []uint32, pos []math3d.Vec3, pRep, n math3d.Vec3) (math3d.Vec3, uint32, bool) {
	var (
		res      math3d.Vec3
		os0, ot0 math3d.Vec3
		ot0LenSq float32
		haveRef  bool
		minFC    = gf[0]
	)
	for _, fc := range gf {
		if fc < minFC {
			minFC = fc
		}
		f := fc >> 2
		if flags[f]&mikkGroupWithAny != 0 {
			continue
		}
		b := basis[f]
		pOs := mikkProject(b.os, n)
		otRaw := b.ot
		dp := n.X*otRaw.X + n.Y*otRaw.Y + n.Z*otRaw.Z
		otp := math3d.Vec3{X: otRaw.X - n.X*dp, Y: otRaw.Y - n.Y*dp, Z: otRaw.Z - n.Z*dp}
		otpLenSq := otp.X*otp.X + otp.Y*otp.Y + otp.Z*otp.Z
		if !haveRef {
			haveRef = true
			os0, ot0, ot0LenSq = pOs, otp, otpLenSq
			if ot0LenSq <= 1e-30 {
				return math3d.Vec3{}, 0, false
			}
		} else {
			if os0.Dot(pOs) <= 0.01 {
				return math3d.Vec3{}, 0, false
			}
			otDot := ot0.X*otp.X + ot0.Y*otp.Y + ot0.Z*otp.Z
			if otDot <= 0 || otpLenSq <= 1e-30 || float64(otDot)*float64(otDot) <= 1e-4*float64(ot0LenSq)*float64(otpLenSq) {
				return math3d.Vec3{}, 0, false
			}
		}
		angle := mikkCornerAngle(f, fc&3, list, pos, pRep, n)
		res.X += pOs.X * angle
		res.Y += pOs.Y * angle
		res.Z += pOs.Z * angle
	}
	return mikkNormalize(res), minFC, true
}

func mikkCornerAngleSlow(ux, uy, uz, vx, vy, vz float32) float32 {
	e1 := mikkNormalize(math3d.Vec3{X: ux, Y: uy, Z: uz})
	e2 := mikkNormalize(math3d.Vec3{X: vx, Y: vy, Z: vz})
	return e1.Dot(e2)
}

// mikkAcos32 computes acos(c) for c in [-1, 1] using a degree-8 Chebyshev
// approximation of acos(x)/sqrt(1-x) accurate to <= 1 float32 ULP across [-1, 1],
// matching math.Acos exactly at +-1.
func mikkAcos32(c float32) float32 {
	ax := float64(c)
	neg := ax < 0
	if neg {
		ax = -ax
	}
	p := 0.000684531816299
	p = p*ax - 0.00397457770314
	p = p*ax + 0.0110283806663
	p = p*ax - 0.0207276652541
	p = p*ax + 0.0325711701749
	p = p*ax - 0.0505935738842
	p = p*ax + 0.0890301369397
	p = p*ax - 0.214601160732
	p = p*ax + 1.57079632264
	r := math.Sqrt(max(0.0, 1.0-ax)) * p
	if neg {
		r = math.Pi - r
	}
	return float32(r)
}

func mikkCornerAngle(f, cornerIdx uint32, list []uint32, pos []math3d.Vec3, p1, n math3d.Vec3) float32 {
	base := 3 * int(f)
	var p0, p2 math3d.Vec3
	switch cornerIdx {
	case 0:
		p0, p2 = pos[list[base+2]], pos[list[base+1]]
	case 1:
		p0, p2 = pos[list[base]], pos[list[base+2]]
	default:
		p0, p2 = pos[list[base+1]], pos[list[base]]
	}
	d1x, d1y, d1z := p0.X-p1.X, p0.Y-p1.Y, p0.Z-p1.Z
	d2x, d2y, d2z := p2.X-p1.X, p2.Y-p1.Y, p2.Z-p1.Z
	dot1 := n.X*d1x + n.Y*d1y + n.Z*d1z
	dot2 := n.X*d2x + n.Y*d2y + n.Z*d2z
	ux, uy, uz := d1x-n.X*dot1, d1y-n.Y*dot1, d1z-n.Z*dot1
	vx, vy, vz := d2x-n.X*dot2, d2y-n.Y*dot2, d2z-n.Z*dot2
	lenSqU := ux*ux + uy*uy + uz*uz
	lenSqV := vx*vx + vy*vy + vz*vz
	var c float32
	if lenSqU > 1e-30 && lenSqV > 1e-30 {
		c = float32(float64(ux*vx+uy*vy+uz*vz) / math.Sqrt(float64(lenSqU)*float64(lenSqV)))
	} else {
		c = mikkCornerAngleSlow(ux, uy, uz, vx, vy, vz)
	}
	c = min(max(c, -1), 1)
	return mikkAcos32(c)
}

func mikkEvalSingleTri(f, cornerIdx uint32, pOs math3d.Vec3, list []uint32, pos []math3d.Vec3, pRep, n math3d.Vec3) math3d.Vec3 {
	angle := mikkCornerAngle(f, cornerIdx, list, pos, pRep, n)
	return mikkNormalize(pOs.Scale(angle))
}

func mikkEvalSpaceTriSorted(ordFC []uint32, ordOs []math3d.Vec3, ordFlag []uint8, list []uint32, pos []math3d.Vec3, pRep, n math3d.Vec3) math3d.Vec3 {
	var res math3d.Vec3
	for p, fc := range ordFC {
		if ordFlag[p]&mikkGroupWithAny != 0 {
			continue
		}
		angle := mikkCornerAngle(fc>>2, fc&3, list, pos, pRep, n)
		res = res.Add(ordOs[p].Scale(angle))
	}
	return mikkNormalize(res)
}

func mikkEvalSpaceTriMask(mask uint64, ordFC []uint32, ordOs []math3d.Vec3, ordFlag []uint8, list []uint32, pos []math3d.Vec3, pRep, n math3d.Vec3) math3d.Vec3 {
	var res math3d.Vec3
	for mask != 0 {
		p := bits.TrailingZeros64(mask)
		mask &= mask - 1
		if ordFlag[p]&mikkGroupWithAny != 0 {
			continue
		}
		fc := ordFC[p]
		angle := mikkCornerAngle(fc>>2, fc&3, list, pos, pRep, n)
		res = res.Add(ordOs[p].Scale(angle))
	}
	return mikkNormalize(res)
}

func mikkEvalSpaceSorted(ordFC []uint32, ordOs, ordOt []math3d.Vec3, flags []uint8, meta []mikkTriMeta, list []uint32, pos []math3d.Vec3, pRep, n math3d.Vec3) mikkSpace {
	var res mikkSpace
	var angleSum float32
	for p, fc := range ordFC {
		f := fc >> 2
		if flags[f]&mikkGroupWithAny != 0 {
			continue
		}
		angle := mikkCornerAngle(f, fc&3, list, pos, pRep, n)
		res.os = res.os.Add(ordOs[p].Scale(angle))
		res.ot = res.ot.Add(ordOt[p].Scale(angle))
		res.magS += angle * meta[f].magS
		res.magT += angle * meta[f].magT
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

func mikkEvalSpaceMask(mask uint64, ordFC []uint32, ordOs, ordOt []math3d.Vec3, flags []uint8, meta []mikkTriMeta, list []uint32, pos []math3d.Vec3, pRep, n math3d.Vec3) mikkSpace {
	var res mikkSpace
	var angleSum float32
	for mask != 0 {
		p := bits.TrailingZeros64(mask)
		mask &= mask - 1
		fc := ordFC[p]
		f := fc >> 2
		if flags[f]&mikkGroupWithAny != 0 {
			continue
		}
		angle := mikkCornerAngle(f, fc&3, list, pos, pRep, n)
		res.os = res.os.Add(ordOs[p].Scale(angle))
		res.ot = res.ot.Add(ordOt[p].Scale(angle))
		res.magS += angle * meta[f].magS
		res.magT += angle * meta[f].magT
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
func mikkEvalSpace(faces, localIdx []int32, projOs, projOt []math3d.Vec3, flags []uint8, meta []mikkTriMeta, list []uint32, pos []math3d.Vec3, pRep, n math3d.Vec3) mikkSpace {
	var res mikkSpace
	var angleSum float32
	for k, fc32 := range faces {
		fc := uint32(fc32)
		f := fc >> 2
		if flags[f]&mikkGroupWithAny != 0 {
			continue
		}
		li := localIdx[k]
		angle := mikkCornerAngle(f, fc&3, list, pos, pRep, n)
		res.os = res.os.Add(projOs[li].Scale(angle))
		res.ot = res.ot.Add(projOt[li].Scale(angle))
		if meta != nil {
			res.magS += angle * meta[f].magS
			res.magT += angle * meta[f].magT
		}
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
