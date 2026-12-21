package render3d

import (
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// gltfExtraUVs returns prim's TEXCOORD_2 and later sets as [Mesh.ExtraUVs] (sharing the set slices), or nil when it has none.
func gltfExtraUVs(prim gltf.Primitive) [][]math3d.Vec2 {
	if len(prim.TexCoords) <= 2 {
		return nil
	}
	return prim.TexCoords[2:len(prim.TexCoords):len(prim.TexCoords)]
}

// gatherExtraUVs returns sets with every set of vertices entries gathered from src, set i of the result holding sets[i][src[j]] at j, as mesh3d's copy does for [Mesh.GenerateNormals]. A set without vertices entries becomes nil so the numbering of the later ones is kept; the result is nil when no set is gathered.
func gatherExtraUVs(sets [][]math3d.Vec2, vertices int, src []uint32) [][]math3d.Vec2 {
	var out [][]math3d.Vec2
	for k, set := range sets {
		if len(set) != vertices || vertices == 0 {
			continue
		}
		if out == nil {
			out = make([][]math3d.Vec2, len(sets))
		}
		g := make([]math3d.Vec2, len(src))
		for j, v := range src {
			g[j] = set[v]
		}
		out[k] = g
	}
	return out
}
