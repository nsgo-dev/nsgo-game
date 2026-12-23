package render3d

import (
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// gltfExtraColors returns prim's COLOR_1 and later sets as [Mesh.ExtraColors] (sharing the set slices), or nil when it has none.
func gltfExtraColors(prim gltf.Primitive) [][]math3d.Vec4 {
	if len(prim.Colors) <= 1 {
		return nil
	}
	return prim.Colors[1:len(prim.Colors):len(prim.Colors)]
}

// gatherExtraColors returns sets with every set of vertices entries gathered from src, set i of the result holding sets[i][src[j]] at j. A set without vertices entries becomes nil so the numbering of the later ones is kept; the result is nil when no set is gathered.
func gatherExtraColors(sets [][]math3d.Vec4, vertices int, src []uint32) [][]math3d.Vec4 {
	var out [][]math3d.Vec4
	for k, set := range sets {
		if len(set) != vertices || vertices == 0 {
			continue
		}
		if out == nil {
			out = make([][]math3d.Vec4, len(sets))
		}
		g := make([]math3d.Vec4, len(src))
		for j, v := range src {
			g[j] = set[v]
		}
		out[k] = g
	}
	return out
}
