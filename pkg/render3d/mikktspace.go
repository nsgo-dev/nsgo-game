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
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/game/pkg/math3d"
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
	var tris []uint32
	m.eachTriangle(func(a, b, c uint32) { tris = append(tris, a, b, c) })
	spaces := mikkGenerate(m.Positions, m.Normals, m.UVs, tris)

	m.Tangents = make([]math3d.Vec4, len(m.Positions))
	done := make([]bool, len(m.Positions))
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
	neighbors  [3]int32
	group      [3]int32
	os, ot     math3d.Vec3
	magS, magT float32
	orig       int32 // the triangle's place in the input, which numbers its corners
	flag       uint8
}

type mikkGroup struct {
	faces   []int32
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

// mikkGenerate runs MikkTSpace (genTangSpaceDefault) over the triangle list tris and returns the frame of every corner, in the order of tris.
func mikkGenerate(pos, nrm []math3d.Vec3, uv []math3d.Vec2, tris []uint32) []mikkSpace {
	nTris := len(tris) / 3
	spaces := make([]mikkSpace, len(tris))

	// Weld vertices with identical positions, normals and UVs (GenerateSharedVerticesIndexList); Go's == on float32 treats -0 and +0 alike, as C's does.
	type weldKey struct {
		p, n math3d.Vec3
		t    math3d.Vec2
	}
	weld := make(map[weldKey]uint32)
	canon := func(v uint32) uint32 {
		k := weldKey{pos[v], nrm[v], uv[v]}
		if c, ok := weld[k]; ok {
			return c
		}
		weld[k] = v
		return v
	}
	welded := make([]uint32, len(tris))
	for i, v := range tris {
		welded[i] = canon(v)
	}

	// Mark degenerate triangles and put them last, keeping the order of the good ones (DegenPrologue).
	infos := make([]mikkTri, 0, nTris)
	list := make([]uint32, 0, len(tris))
	var degen []int32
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
	mikkInitTriInfo(infos, list, pos, uv)
	groups := mikkBuildGroups(infos, list)
	mikkGenerateSpaces(spaces, infos, groups, list, pos, nrm)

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

// mikkInitTriInfo evaluates each good triangle's first-order derivatives and orientation and finds its neighbors (InitTriInfo).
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
			ti.magS = lenOs / absArea
			ti.magT = lenOt / absArea
			if mikkNotZero(ti.magS) && mikkNotZero(ti.magT) {
				ti.flag &^= mikkGroupWithAny
			}
		}
	}
	mikkBuildNeighbors(infos, list)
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

// mikkBuildNeighbors pairs each triangle edge with the edge of another triangle running the opposite way (BuildNeighborsFast).
func mikkBuildNeighbors(infos []mikkTri, list []uint32) {
	type edge struct {
		i0, i1 uint32
		f      int32
	}
	edges := make([]edge, 0, len(list))
	for f := range infos {
		for i := range 3 {
			a, b := list[3*f+i], list[3*f+(i+1)%3]
			edges = append(edges, edge{min(a, b), max(a, b), int32(f)})
		}
	}
	slices.SortFunc(edges, func(x, y edge) int {
		switch {
		case x.i0 != y.i0:
			return cmpU32(x.i0, y.i0)
		case x.i1 != y.i1:
			return cmpU32(x.i1, y.i1)
		}
		return int(x.f) - int(y.f)
	})
	for i, e := range edges {
		f := e.f
		a0, a1, ea := mikkEdge(list[3*f:3*f+3], e.i0, e.i1)
		if infos[f].neighbors[ea] != -1 {
			continue
		}
		for j := i + 1; j < len(edges) && edges[j].i0 == e.i0 && edges[j].i1 == e.i1; j++ {
			t := edges[j].f
			b1, b0, eb := mikkEdge(list[3*t:3*t+3], edges[j].i0, edges[j].i1)
			if a0 == b0 && a1 == b1 && infos[t].neighbors[eb] == -1 {
				infos[f].neighbors[ea] = t
				infos[t].neighbors[eb] = f
				break
			}
		}
	}
}

func cmpU32(a, b uint32) int {
	if a < b {
		return -1
	}
	return 1
}

// mikkBuildGroups groups the corners around each welded vertex that are connected through neighbors of the same orientation (Build4RuleGroups).
func mikkBuildGroups(infos []mikkTri, list []uint32) []mikkGroup {
	var groups []mikkGroup
	for f := range infos {
		for i := range 3 {
			if infos[f].flag&mikkGroupWithAny != 0 || infos[f].group[i] != -1 {
				continue
			}
			g := int32(len(groups))
			groups = append(groups, mikkGroup{vertRep: list[3*f+i], orient: infos[f].flag&mikkOrientPreserve != 0})
			infos[f].group[i] = g
			groups[g].faces = append(groups[g].faces, int32(f))
			l, r := infos[f].neighbors[i], infos[f].neighbors[(i+2)%3]
			if l >= 0 {
				mikkAssign(infos, list, groups, l, g)
			}
			if r >= 0 {
				mikkAssign(infos, list, groups, r, g)
			}
		}
	}
	return groups
}

// mikkAssign adds triangle f to group g through its corner at the group's vertex when the orientations agree, then visits its neighbors around that vertex (AssignRecur).
func mikkAssign(infos []mikkTri, list []uint32, groups []mikkGroup, f, g int32) {
	ti := &infos[f]
	rep := groups[g].vertRep
	i := 0
	switch rep {
	case list[3*f]:
	case list[3*f+1]:
		i = 1
	case list[3*f+2]:
		i = 2
	default:
		return
	}
	if ti.group[i] != -1 {
		return
	}
	if ti.flag&mikkGroupWithAny != 0 && ti.group == [3]int32{-1, -1, -1} {
		// The first group to take a group-with-anything triangle sets its orientation, MikkTSpace's only order dependency.
		ti.flag &^= mikkOrientPreserve
		if groups[g].orient {
			ti.flag |= mikkOrientPreserve
		}
	}
	if (ti.flag&mikkOrientPreserve != 0) != groups[g].orient {
		return
	}
	groups[g].faces = append(groups[g].faces, f)
	ti.group[i] = g
	l, r := ti.neighbors[i], ti.neighbors[(i+2)%3]
	if l >= 0 {
		mikkAssign(infos, list, groups, l, g)
	}
	if r >= 0 {
		mikkAssign(infos, list, groups, r, g)
	}
}

// mikkGenerateSpaces splits each group into subgroups whose projected derivatives agree within the threshold and gives every corner its subgroup's frame (GenerateTSpaces).
func mikkGenerateSpaces(spaces []mikkSpace, infos []mikkTri, groups []mikkGroup, list []uint32, pos, nrm []math3d.Vec3) {
	var members []int32
	var subs [][]int32
	var subSpaces []mikkSpace
	for g := range groups {
		grp := &groups[g]
		subs, subSpaces = subs[:0], subSpaces[:0]
		for _, f := range grp.faces {
			idx := slices.Index(infos[f].group[:], int32(g))
			n := nrm[grp.vertRep]
			vOs, vOt := mikkProject(infos[f].os, n), mikkProject(infos[f].ot, n)
			members = members[:0]
			for _, t := range grp.faces {
				vOs2, vOt2 := mikkProject(infos[t].os, n), mikkProject(infos[t].ot, n)
				withAny := (infos[f].flag|infos[t].flag)&mikkGroupWithAny != 0
				if withAny || f == t || vOs.Dot(vOs2) > mikkThresCos && vOt.Dot(vOt2) > mikkThresCos {
					members = append(members, t)
				}
			}
			slices.Sort(members)
			l := slices.IndexFunc(subs, func(s []int32) bool { return slices.Equal(s, members) })
			if l < 0 {
				l = len(subs)
				subs = append(subs, slices.Clone(members))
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
