package scenemodel

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// gltfExtraUVs returns prim's TEXCOORD_2 and later sets as render3d.Mesh.ExtraUVs (sharing the set slices), or nil when it has none.
func gltfExtraUVs(prim *gltf.Primitive) [][]math3d.Vec2 {
	if len(prim.TexCoords) <= 2 {
		return nil
	}
	return prim.TexCoords[2:len(prim.TexCoords):len(prim.TexCoords)]
}

// gatherExtraUVs returns sets with every non-empty set gathered from src, set i of the result holding sets[i][src[j]] at j, or nil when sets is empty. An empty set stays nil so the numbering of the later ones is kept.
func gatherExtraUVs(sets [][]math3d.Vec2, src []uint32) [][]math3d.Vec2 {
	if len(sets) == 0 {
		return nil
	}
	out := make([][]math3d.Vec2, len(sets))
	for k, set := range sets {
		if len(set) == 0 {
			continue
		}
		g := make([]math3d.Vec2, len(src))
		for j, v := range src {
			g[j] = set[v]
		}
		out[k] = g
	}
	return out
}

// cloneExtraUVs returns a copy of sets that shares no slice with it, or nil when sets is empty.
func cloneExtraUVs(sets [][]math3d.Vec2) [][]math3d.Vec2 {
	if len(sets) == 0 {
		return nil
	}
	out := make([][]math3d.Vec2, len(sets))
	for k, set := range sets {
		out[k] = slices.Clone(set)
	}
	return out
}

// exportableExtraUVs returns how many of m's extra UV sets ExportGLB can write: glTF numbers TEXCOORD_n from 0 without gaps, so TEXCOORD_(k+2) needs UVs, UV2s and every earlier extra set, each with one entry per position.
func exportableExtraUVs(m *render3d.Mesh) int {
	n := len(m.Positions)
	if len(m.UVs) != n || len(m.UV2s) != n {
		return 0
	}
	for k, set := range m.ExtraUVs {
		if len(set) != n {
			return k
		}
	}
	return len(m.ExtraUVs)
}

// reportExtraUVGaps records each of m's extra UV sets that a lower-numbered missing set keeps ExportGLB from writing, as "extra_uv_set".
func (e *glbExporter) reportExtraUVGaps(m *render3d.Mesh, object string, part int) {
	n := len(m.Positions)
	for k := exportableExtraUVs(m); k < len(m.ExtraUVs); k++ {
		if len(m.ExtraUVs[k]) == n && n > 0 {
			e.addSkip("extra_uv_set", object, fmt.Sprintf("part %d has TEXCOORD_%d (ExtraUVs[%d]) but no %s, which glTF requires before it", part, k+2, k, missingTexCoord(m, k)))
		}
	}
}

// missingTexCoord names the lowest UV set below TEXCOORD_(k+2) that m lacks.
func missingTexCoord(m *render3d.Mesh, k int) string {
	n := len(m.Positions)
	switch {
	case len(m.UVs) != n:
		return "TEXCOORD_0"
	case len(m.UV2s) != n:
		return "TEXCOORD_1"
	}
	for j := range k {
		if len(m.ExtraUVs[j]) != n {
			return fmt.Sprintf("TEXCOORD_%d", j+2)
		}
	}
	return fmt.Sprintf("TEXCOORD_%d", k+2)
}

// hashExtraUVs tells apart the extra UV sets of parts that share a MeshID.
func hashExtraUVs(sets [][]math3d.Vec2) [32]byte {
	h := sha256.New()
	var buf [8]byte
	for _, set := range sets {
		_, _ = fmt.Fprintf(h, "%d|", len(set))
		for _, uv := range set {
			binary.LittleEndian.PutUint32(buf[0:4], math.Float32bits(cleanFloat32(uv.X)))
			binary.LittleEndian.PutUint32(buf[4:8], math.Float32bits(cleanFloat32(uv.Y)))
			_, _ = h.Write(buf[:])
		}
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

// exportExtraUVs writes the extra UV sets of m that exportableExtraUVs allows as float VEC2 accessors TEXCOORD_2, TEXCOORD_3, ... into attrs.
func (e *glbExporter) exportExtraUVs(m *render3d.Mesh, attrs map[string]int) {
	n := len(m.Positions)
	for k := range exportableExtraUVs(m) {
		buf := make([]byte, n*8)
		for i, uv := range m.ExtraUVs[k] {
			binary.LittleEndian.PutUint32(buf[i*8+0:], math.Float32bits(cleanFloat32(uv.X)))
			binary.LittleEndian.PutUint32(buf[i*8+4:], math.Float32bits(cleanFloat32(uv.Y)))
		}
		attrs[fmt.Sprintf("TEXCOORD_%d", k+2)] = e.addAccessor(exportGLTFAccessor{
			BufferView:    e.addBufferView(buf, 34962),
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(gltf.AccessorVec2),
		})
	}
}
