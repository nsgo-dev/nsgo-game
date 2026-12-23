package mesh3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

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

// extraColorVertexKeys returns, for each of vertices vertices, an identifier that is equal for two vertices exactly when every set of sets with vertices entries holds the same cleaned value for them, or nil when no set has vertices entries.
func extraColorVertexKeys(sets [][]math3d.Vec4, vertices int) []uint32 {
	var full [][]math3d.Vec4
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
	buf := make([]byte, 0, 16*len(full))
	for v := range vertices {
		buf = buf[:0]
		for _, set := range full {
			c := cleanMeshVec4(set[v])
			for _, b := range [4]uint32{math.Float32bits(c.X), math.Float32bits(c.Y), math.Float32bits(c.Z), math.Float32bits(c.W)} {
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
