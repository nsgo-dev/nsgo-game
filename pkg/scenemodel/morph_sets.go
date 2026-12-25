package scenemodel

import (
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// meshUVSet returns UV set set of m, numbered as ExportGLB writes the sets as TEXCOORD_n: UVs, UV2s, then ExtraUVs. It is nil for a set m does not have.
func meshUVSet(m *render3d.Mesh, set int) []math3d.Vec2 {
	switch {
	case set == 0:
		return m.UVs
	case set == 1:
		return m.UV2s
	case set >= 2 && set-2 < len(m.ExtraUVs):
		return m.ExtraUVs[set-2]
	}
	return nil
}

// drawnUVSet returns the UV set of m a part whose vertex UVs hold set set is drawn with: set, or 0 when m does not have it for every vertex.
func drawnUVSet(m *render3d.Mesh, set uint8) int {
	if set != 0 && len(meshUVSet(m, int(set))) == len(m.Positions) {
		return int(set)
	}
	return 0
}

// vertexUVs returns the UVs of m a part whose vertex UVs hold set set uploads (drawnUVSet).
func vertexUVs(m *render3d.Mesh, set uint8) []math3d.Vec2 {
	return meshUVSet(m, drawnUVSet(m, set))
}

// withVertexUVs returns m with the UVs vertexUVs returns for set.
func withVertexUVs(m render3d.Mesh, set uint8) render3d.Mesh {
	m.UVs = vertexUVs(&m, set)
	return m
}

// morphWithVertexUVs returns mm with the UVs vertexUVs returns for set as its base's UVs, and their deltas as those of set 0, which render3d.GPUMorphMesh draws.
func morphWithVertexUVs(mm render3d.MorphMesh, set uint8) render3d.MorphMesh {
	s := drawnUVSet(&mm.Base, set)
	if s == 0 {
		return mm
	}
	mm.Base = withVertexUVs(mm.Base, set)
	mm.Targets = slices.Clone(mm.Targets)
	for i := range mm.Targets {
		t := &mm.Targets[i]
		var deltas []math3d.Vec2
		if s < len(t.TexCoords) {
			deltas = t.TexCoords[s]
		}
		if len(t.TexCoords) != 0 {
			t.TexCoords = slices.Clone(t.TexCoords)
			t.TexCoords[0] = deltas
		}
	}
	return mm
}

// setMeshUVSet makes uvs UV set set of m, as meshUVSet numbers it, copying ExtraUVs first so a mesh sharing it is not changed. A set m does not have is left out.
func setMeshUVSet(m *render3d.Mesh, set int, uvs []math3d.Vec2) {
	switch {
	case set == 0:
		m.UVs = uvs
	case set == 1:
		m.UV2s = uvs
	case set >= 2 && set-2 < len(m.ExtraUVs):
		m.ExtraUVs = slices.Clone(m.ExtraUVs)
		m.ExtraUVs[set-2] = uvs
	}
}

// meshExtraColorSet returns vertex color set set of m, 1 or more, as glTF COLOR_n numbers it (m.ExtraColors[set-1]), or nil when m does not have it.
func meshExtraColorSet(m *render3d.Mesh, set int) []math3d.Vec4 {
	if set >= 1 && set-1 < len(m.ExtraColors) {
		return m.ExtraColors[set-1]
	}
	return nil
}

// morphUVSets returns one more than the highest UV set number a target of mm has deltas for, 0 when none has.
func morphUVSets(mm *render3d.MorphMesh) int {
	sets := 0
	for _, t := range mm.Targets {
		for set := len(t.TexCoords) - 1; set >= sets; set-- {
			if len(t.TexCoords[set]) != 0 {
				sets = set + 1
				break
			}
		}
	}
	return sets
}

// morphColorSets returns one more than the highest color set number a target of mm has deltas for, 0 when none has.
func morphColorSets(mm *render3d.MorphMesh) int {
	sets := 0
	for _, t := range mm.Targets {
		for set := len(t.Colors) - 1; set >= sets; set-- {
			if len(t.Colors[set]) != 0 {
				sets = set + 1
				break
			}
		}
	}
	return sets
}

// hasUVDeltas reports whether a target of mm has one delta per vertex for UV set set.
func hasUVDeltas(mm *render3d.MorphMesh, set int) bool {
	if mm == nil {
		return false
	}
	n := len(mm.Base.Positions)
	return slices.ContainsFunc(mm.Targets, func(t render3d.MorphTarget) bool { return set < len(t.TexCoords) && len(t.TexCoords[set]) == n })
}

// hasColorDeltas reports whether a target of mm has one delta per vertex for color set set.
func hasColorDeltas(mm *render3d.MorphMesh, set int) bool {
	if mm == nil {
		return false
	}
	n := len(mm.Base.Positions)
	return slices.ContainsFunc(mm.Targets, func(t render3d.MorphTarget) bool { return set < len(t.Colors) && len(t.Colors[set]) == n })
}

// morphMeshSets sets, in m, each UV set and vertex color set (LinearColors and ExtraColors) that both m and mm's base have and a target of mm has deltas for, to mm's base set morphed at weights, in fresh slices; m's other sets are left as they are.
func morphMeshSets(m *render3d.Mesh, mm *render3d.MorphMesh, weights []float32) {
	n := len(mm.Base.Positions)
	for set := range morphUVSets(mm) {
		base := meshUVSet(&mm.Base, set)
		if len(base) == n && len(meshUVSet(m, set)) == n && hasUVDeltas(mm, set) {
			setMeshUVSet(m, set, render3d.MorphTexCoords(nil, base, set, mm.Targets, weights))
		}
	}
	sets := morphColorSets(mm)
	if sets > 0 && len(m.LinearColors) == n && len(mm.Base.LinearColors) == n && hasColorDeltas(mm, 0) {
		m.LinearColors = render3d.MorphColors(nil, mm.Base.LinearColors, 0, mm.Targets, weights)
	}
	for set := 1; set < sets; set++ {
		base := meshExtraColorSet(&mm.Base, set)
		if len(base) == n && len(meshExtraColorSet(m, set)) == n && hasColorDeltas(mm, set) {
			m.ExtraColors = slices.Clone(m.ExtraColors)
			m.ExtraColors[set-1] = render3d.MorphColors(nil, base, set, mm.Targets, weights)
		}
	}
}

// morphedColors returns colors, the COLOR_0 values a part or level with morph targets mm draws with, morphed at weights: mm's Base.LinearColors, which holds the base of colors whenever a target has COLOR_0 deltas, morphed by those deltas, or colors as they are when no target has them.
func morphedColors(mm *render3d.MorphMesh, colors []math3d.Vec4, weights []float32) []math3d.Vec4 {
	if mm == nil || len(colors) != len(mm.Base.Positions) || len(mm.Base.LinearColors) != len(colors) || !hasColorDeltas(mm, 0) {
		return colors
	}
	return render3d.MorphColors(nil, mm.Base.LinearColors, 0, mm.Targets, weights)
}

// morphedUVs returns UV set 0 of mm's base morphed at weights when a target has deltas for it, as render3d.GPUMorphMesh draws it, or base's UVs as they are.
func morphedUVs(mm *render3d.MorphMesh, weights []float32) []math3d.Vec2 {
	if len(mm.Base.UVs) != len(mm.Base.Positions) || !hasUVDeltas(mm, 0) {
		return mm.Base.UVs
	}
	return render3d.MorphTexCoords(nil, mm.Base.UVs, 0, mm.Targets, weights)
}

// gatherDeltas returns the deltas of set at the vertices src lists, set[src[j]] at j, or nil when set is empty or src indexes past it.
func gatherDeltas[T any](set []T, src []uint32) []T {
	if len(set) == 0 {
		return nil
	}
	out := make([]T, len(src))
	for j, v := range src {
		if int(v) >= len(set) {
			return nil
		}
		out[j] = set[v]
	}
	return out
}

// cloneSets returns a deep copy of sets, nil when it has no non-empty set, with trailing empty sets dropped.
func cloneSets[T any](sets [][]T) [][]T {
	last := -1
	for i, s := range sets {
		if len(s) != 0 {
			last = i
		}
	}
	if last < 0 {
		return nil
	}
	out := make([][]T, last+1)
	for i, s := range sets[:last+1] {
		if len(s) != 0 {
			out[i] = slices.Clone(s)
		}
	}
	return out
}

// gltfMorphSets returns the UV and color delta sets of glTF morph target rt numbered as the sets of base, a primitive's mesh before flat shading: base's UV set 0 comes from TEXCOORD_src[0] under transform tr (nil for none), so its deltas are TEXCOORD_src[0]'s through tr's linear part, set 1 from TEXCOORD_src[1], each later UV set k from TEXCOORD_k, and color set k from COLOR_k. A set base lacks, or whose deltas are not one per vertex, is nil, and trailing nil sets are dropped.
func gltfMorphSets(rt gltf.MorphTarget, base *render3d.Mesh, src [2]int, tr *gltf.TextureTransform) ([][]math3d.Vec2, [][]math3d.Vec4) {
	n := len(base.Positions)
	var uvs [][]math3d.Vec2
	for set := range 2 + len(base.ExtraUVs) {
		from := set
		if set < 2 {
			from = src[set]
		}
		if len(meshUVSet(base, set)) != n || from < 0 || from >= len(rt.TexCoords) || len(rt.TexCoords[from]) != n {
			continue
		}
		d := rt.TexCoords[from]
		if set == 0 && tr != nil && !tr.IsIdentity() {
			// A delta moves with the transform's scale and rotation, not its offset.
			o := tr.Apply(math3d.Vec2{})
			moved := make([]math3d.Vec2, n)
			for i, v := range d {
				moved[i] = tr.Apply(v).Sub(o)
			}
			d = moved
		}
		uvs = append(uvs, make([][]math3d.Vec2, set+1-len(uvs))...)
		uvs[set] = d
	}
	var colors [][]math3d.Vec4
	for set := range len(rt.Colors) {
		has := len(base.LinearColors) == n
		if set > 0 {
			has = len(meshExtraColorSet(base, set)) == n
		}
		if !has || len(rt.Colors[set]) != n {
			continue
		}
		colors = append(colors, make([][]math3d.Vec4, set+1-len(colors))...)
		colors[set] = rt.Colors[set]
	}
	return uvs, colors
}

// morphBaseSets sets, in m, each UV and extra color set a target of mm has deltas for to mm's base set, and returns colors, the COLOR_0 values m is written with, as mm's base LinearColors when a target has COLOR_0 deltas: what ExportGLB writes under targets with TEXCOORD_n and COLOR_n deltas, as it writes the base positions under POSITION deltas.
func morphBaseSets(m *render3d.Mesh, mm *render3d.MorphMesh, colors []math3d.Vec4) []math3d.Vec4 {
	n := len(m.Positions)
	if len(mm.Base.Positions) != n {
		return colors
	}
	for set := range morphUVSets(mm) {
		if b := meshUVSet(&mm.Base, set); len(b) == n && len(meshUVSet(m, set)) == n && hasUVDeltas(mm, set) {
			setMeshUVSet(m, set, b)
		}
	}
	for set := 1; set < morphColorSets(mm); set++ {
		if b := meshExtraColorSet(&mm.Base, set); len(b) == n && len(meshExtraColorSet(m, set)) == n && hasColorDeltas(mm, set) {
			m.ExtraColors = slices.Clone(m.ExtraColors)
			m.ExtraColors[set-1] = b
		}
	}
	if len(colors) == n && len(mm.Base.LinearColors) == n && hasColorDeltas(mm, 0) {
		return mm.Base.LinearColors
	}
	return colors
}
