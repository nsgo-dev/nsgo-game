package render3d

// This file is a Go port of the triangle path of mikktspace.c, the MikkTSpace reference implementation, altered from the original: quads, the angular threshold parameter and the per-corner callbacks are left out, and the result is written per vertex with glTF's handedness. The original carries this notice:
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
	tris := sc.tris[:0]
	m.eachTriangle(func(a, b, c uint32) { tris = append(tris, a, b, c) })
	sc.tris = tris
	spaces := sc.generate(m.Positions, m.Normals, m.UVs, tris)

	m.Tangents = make([]math3d.Vec4, len(m.Positions))
	done := mikkResize(&sc.done, len(m.Positions))
	for corner, v := range tris {
		ts := spaces[corner]
		if done[v] || !ts.set || !mikkVNotZero(ts.os) {
			continue
		}
		done[v] = true
		// MikkTSpace's orientation is for V up the image; glTF's V runs down it, which mirrors the bitangent and leaves the tangent.
		w := float32(1)
		if ts.orient {
			w = -1
		}
		m.Tangents[v] = math3d.Vec4{X: ts.os.X, Y: ts.os.Y, Z: ts.os.Z, W: w}
	}
	for v, n := range m.Normals {
		if !done[v] {
			t := orthogonalTangent(n)
			m.Tangents[v] = math3d.Vec4{X: t.X, Y: t.Y, Z: t.Z, W: 1}
		}
	}
	return nil
}

// orthogonalTangent returns an arbitrary unit vector orthogonal to the unit normal n.
func orthogonalTangent(n math3d.Vec3) math3d.Vec3 {
	t := math3d.Vec3Right()
	if float32(math.Abs(float64(n.Dot(t)))) > .9 {
		t = math3d.Vec3Up()
	}
	return t.Sub(n.Scale(n.Dot(t))).Norm()
}

// Triangle flags, as in mikktspace.c; degenerate triangles are kept apart instead of flagged.
const (
	mikkGroupWithAny   = 4
	mikkOrientPreserve = 8
)

// mikkThresCos is the cosine of the default 180-degree angular threshold, as genTangSpaceDefault computes it in float32.
const mikkThresCos = float32(-1)

// mikkFltMin is C's FLT_MIN, the smallest normal float32.
const mikkFltMin = 0x1p-126

type mikkTri struct {
	neighbors [3]int32
	group     [3]int32
	os, ot    math3d.Vec3
	orig      int32 // the triangle's place in the input, which numbers its corners
	flag      uint8
}

// mikkGroup's faces are buf[start:end] of the buffer buildGroups returns: a group is complete before the next one starts, so groups share one buffer as in mikktspace.c.
type mikkGroup struct {
	start   int
	end     int
	vertRep uint32
	orient  bool
}

// mikkSpace is a corner's frame: os is its unit tangent, orient whether its UVs preserve orientation, and set whether a group gave it one at all.
type mikkSpace struct {
	os     math3d.Vec3
	orient bool
	set    bool
}

func mikkNotZero(x float32) bool { return float32(math.Abs(float64(x))) > mikkFltMin }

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

// mikkScratch holds the buffers one MikkTSpace run needs. Runs reuse them through mikkScratchPool, since skinned and morphing normal-mapped parts regenerate tangents every frame their shape changes.
type mikkScratch struct {
	tris, canon, welded, list []uint32
	seen, done                []bool
	weld                      map[mikkWeldKey]uint32
	infos                     []mikkTri
	degen, faces, starts      []int32
	pairs                     []mikkEdgePair
	groups                    []mikkGroup
	spaces, subSpaces         []mikkSpace
	projOs, projOt            []math3d.Vec3
	order, members, subBuf    []int32
	subEnds                   []int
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

// mikkWeldKey is a vertex's position, normal and UV as float bits.
type mikkWeldKey [8]uint32

// generate runs MikkTSpace (genTangSpaceDefault) over the triangle list tris and returns the frame of every corner, in the order of tris; the result lives in sc.
func (sc *mikkScratch) generate(pos, nrm []math3d.Vec3, uv []math3d.Vec2, tris []uint32) []mikkSpace {
	nTris := len(tris) / 3
	spaces := mikkResize(&sc.spaces, len(tris))

	// Weld vertices with identical positions, normals and UVs (GenerateSharedVerticesIndexList): the first vertex in corner order with a key stands for every vertex with it. Keys compare float bits with -0 folded into +0, so they match as C's == does on the finite values Validate admits, and each vertex is looked up once.
	bits := func(f float32) uint32 {
		if f == 0 {
			return 0
		}
		return math.Float32bits(f)
	}
	if sc.weld == nil {
		sc.weld = make(map[mikkWeldKey]uint32, len(pos))
	}
	weld := sc.weld
	clear(weld)
	canon := mikkResize(&sc.canon, len(pos))
	seen := mikkResize(&sc.seen, len(pos))
	welded := mikkResize(&sc.welded, len(tris))
	for i, v := range tris {
		if !seen[v] {
			seen[v] = true
			p, n, t := pos[v], nrm[v], uv[v]
			k := mikkWeldKey{bits(p.X), bits(p.Y), bits(p.Z), bits(n.X), bits(n.Y), bits(n.Z), bits(t.X), bits(t.Y)}
			c, ok := weld[k]
			if !ok {
				c = v
				weld[k] = v
			}
			canon[v] = c
		}
		welded[i] = canon[v]
	}

	// Mark degenerate triangles and put them last, keeping the order of the good ones (DegenPrologue).
	infos, list, degen := sc.infos[:0], sc.list[:0], sc.degen[:0]
	for t := range nTris {
		i0, i1, i2 := welded[3*t], welded[3*t+1], welded[3*t+2]
		p0, p1, p2 := pos[i0], pos[i1], pos[i2]
		if p0 == p1 || p0 == p2 || p1 == p2 {
			degen = append(degen, int32(t))
			continue
		}
		infos = append(infos, mikkTri{orig: int32(t)})
		list = append(list, i0, i1, i2)
	}
	sc.infos, sc.list, sc.degen = infos, list, degen
	mikkInitTriInfo(infos, list, pos, uv)
	sc.buildNeighbors(infos, list, len(pos))
	groups, faces := sc.buildGroups(infos, list)
	sc.generateSpaces(spaces, infos, groups, faces, list, pos, nrm)
	if len(degen) == 0 {
		return spaces
	}

	// A degenerate triangle's corner copies the frame of the first good corner with the same welded vertex (DegenEpilogue).
	firstGood := make(map[uint32]int, len(list))
	for j := len(list) - 1; j >= 0; j-- {
		firstGood[list[j]] = j
	}
	for _, t := range degen {
		for i := range 3 {
			if j, ok := firstGood[welded[3*int(t)+i]]; ok {
				spaces[3*int(t)+i] = spaces[3*int(infos[j/3].orig)+j%3]
			}
		}
	}
	return spaces
}

// mikkInitTriInfo evaluates each good triangle's first-order derivatives and orientation (InitTriInfo, up to its neighbors).
func mikkInitTriInfo(infos []mikkTri, list []uint32, pos []math3d.Vec3, uv []math3d.Vec2) {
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
			if mikkNotZero(lenOs/absArea) && mikkNotZero(lenOt/absArea) {
				ti.flag &^= mikkGroupWithAny
			}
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

// mikkEdgePair is an edge in buildNeighbors: its higher vertex and its triangle; the lower vertex is the bucket's.
type mikkEdgePair struct{ hi, f uint32 }

// buildNeighbors pairs each triangle edge with the edge of another triangle running the opposite way (BuildNeighborsFast). Edges sort by their lower vertex, then their higher one, then their triangle, as there: a counting sort on the lower vertex keeps triangle order, and a stable sort of each vertex's edges on the higher one finishes it in linear time for ordinary valences.
func (sc *mikkScratch) buildNeighbors(infos []mikkTri, list []uint32, nVerts int) {
	starts := mikkResize(&sc.starts, 2*nVerts+1)
	starts, next := starts[:nVerts+1], starts[nVerts+1:]
	for f := range infos {
		for i := range 3 {
			starts[min(list[3*f+i], list[3*f+(i+1)%3])+1]++
		}
	}
	for v := range nVerts {
		starts[v+1] += starts[v]
	}
	pairs := mikkResize(&sc.pairs, len(infos)*3)
	copy(next, starts[:nVerts])
	for f := range infos {
		for i := range 3 {
			a, b := list[3*f+i], list[3*f+(i+1)%3]
			lo := min(a, b)
			pairs[next[lo]] = mikkEdgePair{max(a, b), uint32(f)}
			next[lo]++
		}
	}
	for v := range nVerts {
		bucket := pairs[starts[v]:starts[v+1]]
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
		i0 := uint32(v)
		for i, e := range bucket {
			f, i1 := int32(e.f), e.hi
			a0, a1, ea := mikkEdge(list[3*f:3*f+3], i0, i1)
			if infos[f].neighbors[ea] != -1 {
				continue
			}
			for j := i + 1; j < len(bucket) && bucket[j].hi == i1; j++ {
				t := int32(bucket[j].f)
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
func (sc *mikkScratch) buildGroups(infos []mikkTri, list []uint32) ([]mikkGroup, []int32) {
	groups, faces := sc.groups[:0], sc.faces[:0]
	for f := range infos {
		for i := range 3 {
			if infos[f].flag&mikkGroupWithAny != 0 || infos[f].group[i] != -1 {
				continue
			}
			g := int32(len(groups))
			groups = append(groups, mikkGroup{start: len(faces), vertRep: list[3*f+i], orient: infos[f].flag&mikkOrientPreserve != 0})
			infos[f].group[i] = g
			faces = append(faces, int32(f))
			l, r := infos[f].neighbors[i], infos[f].neighbors[(i+2)%3]
			if l >= 0 {
				faces = mikkAssign(infos, list, &groups[g], faces, l, g)
			}
			if r >= 0 {
				faces = mikkAssign(infos, list, &groups[g], faces, r, g)
			}
			groups[g].end = len(faces)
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
func (sc *mikkScratch) generateSpaces(spaces []mikkSpace, infos []mikkTri, groups []mikkGroup, faces []int32, list []uint32, pos, nrm []math3d.Vec3) {
	projOs, projOt, order, members, subBuf, subEnds, subSpaces := sc.projOs, sc.projOt, sc.order, sc.members, sc.subBuf, sc.subEnds, sc.subSpaces
	defer func() {
		sc.projOs, sc.projOt, sc.order, sc.members, sc.subBuf, sc.subEnds, sc.subSpaces = projOs, projOt, order, members, subBuf, subEnds, subSpaces
	}()
	for g := range groups {
		grp := &groups[g]
		gf := faces[grp.start:grp.end]
		n := nrm[grp.vertRep]
		projOs, projOt, order = projOs[:0], projOt[:0], order[:0]
		for b, f := range gf {
			projOs = append(projOs, mikkProject(infos[f].os, n))
			projOt = append(projOt, mikkProject(infos[f].ot, n))
			order = append(order, int32(b))
		}
		// Visiting the faces in index order collects each subgroup already sorted, as mikktspace.c sorts it.
		slices.SortFunc(order, func(x, y int32) int { return cmp.Compare(gf[x], gf[y]) })
		subBuf, subEnds, subSpaces = subBuf[:0], subEnds[:0], subSpaces[:0]
		for a, f := range gf {
			idx := slices.Index(infos[f].group[:], int32(g))
			members = members[:0]
			for _, b := range order {
				t := gf[b]
				withAny := (infos[f].flag|infos[t].flag)&mikkGroupWithAny != 0
				if withAny || f == t || projOs[a].Dot(projOs[b]) > mikkThresCos && projOt[a].Dot(projOt[b]) > mikkThresCos {
					members = append(members, t)
				}
			}
			l, start := -1, 0
			for k, end := range subEnds {
				if slices.Equal(subBuf[start:end], members) {
					l = k
					break
				}
				start = end
			}
			if l < 0 {
				l = len(subEnds)
				subBuf = append(subBuf, members...)
				subEnds = append(subEnds, len(subBuf))
				subSpaces = append(subSpaces, mikkEvalSpace(members, infos, list, pos, nrm, grp.vertRep))
			}
			ts := subSpaces[l]
			ts.orient = grp.orient
			ts.set = true
			spaces[3*int(infos[f].orig)+idx] = ts
		}
	}
}

// mikkEvalSpace averages the projected tangents of the good triangles in faces at the vertex rep, weighted by each triangle's angle there (EvalTspace); the bitangents and magnitudes MikkTSpace also averages are left out, as only the tangent and orientation are written.
func mikkEvalSpace(faces []int32, infos []mikkTri, list []uint32, pos, nrm []math3d.Vec3, rep uint32) mikkSpace {
	var res mikkSpace
	for _, f := range faces {
		ti := &infos[f]
		if ti.flag&mikkGroupWithAny != 0 {
			continue
		}
		i := slices.Index(list[3*f:3*f+3], rep)
		n := nrm[rep]
		vOs := mikkProject(ti.os, n)
		p0 := pos[list[3*int(f)+(i+2)%3]]
		p1 := pos[list[3*int(f)+i]]
		p2 := pos[list[3*int(f)+(i+1)%3]]
		v1, v2 := mikkProject(p0.Sub(p1), n), mikkProject(p2.Sub(p1), n)
		c := min(max(v1.Dot(v2), -1), 1)
		angle := float32(math.Acos(float64(c)))
		res.os = res.os.Add(vOs.Scale(angle))
	}
	res.os = mikkNormalize(res.os)
	return res
}
