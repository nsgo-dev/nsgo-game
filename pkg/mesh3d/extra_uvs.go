package mesh3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// gatherExtraUVs returns sets with every set of vertices entries gathered from src, set i of the result holding sets[i][src[j]] at j. A set without vertices entries becomes nil so the numbering of the later ones is kept; the result is nil when no set is gathered.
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

// extraUVVertexKeys returns, for each of vertices vertices, an identifier that is equal for two vertices exactly when every set of sets with vertices entries holds the same cleaned value for them, or nil when no set has vertices entries.
func extraUVVertexKeys(sets [][]math3d.Vec2, vertices int) []uint32 {
	var full [][]math3d.Vec2
	for _, set := range sets {
		if len(set) == vertices && vertices > 0 {
			full = append(full, set)
		}
	}
	if len(full) == 0 {
		return nil
	}
	keys := make([]uint32, vertices)
	ids := make(map[string]uint32)
	buf := make([]byte, 0, 8*len(full))
	for v := range vertices {
		buf = buf[:0]
		for _, set := range full {
			uv := cleanMeshVec2(set[v])
			for _, b := range [2]uint32{math.Float32bits(uv.X), math.Float32bits(uv.Y)} {
				buf = append(buf, byte(b), byte(b>>8), byte(b>>16), byte(b>>24))
			}
		}
		id, ok := ids[string(buf)]
		if !ok {
			id = uint32(len(ids))
			ids[string(buf)] = id
		}
		keys[v] = id
	}
	return keys
}
