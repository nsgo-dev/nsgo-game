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

// gltfExtraColors returns prim's COLOR_1 and later sets as render3d.Mesh.ExtraColors (sharing the set slices), or nil when it has none.
func gltfExtraColors(prim *gltf.Primitive) [][]math3d.Vec4 {
	if len(prim.Colors) <= 1 {
		return nil
	}
	return prim.Colors[1:len(prim.Colors):len(prim.Colors)]
}

// gatherExtraColors returns sets with every non-empty set gathered from src, set i of the result holding sets[i][src[j]] at j, or nil when sets is empty. An empty set stays nil so the numbering of the later ones is kept.
func gatherExtraColors(sets [][]math3d.Vec4, src []uint32) [][]math3d.Vec4 {
	if len(sets) == 0 {
		return nil
	}
	out := make([][]math3d.Vec4, len(sets))
	for k, set := range sets {
		if len(set) == 0 {
			continue
		}
		g := make([]math3d.Vec4, len(src))
		for j, v := range src {
			g[j] = set[v]
		}
		out[k] = g
	}
	return out
}

// cloneExtraColors returns a copy of sets that shares no slice with it, or nil when sets is empty.
func cloneExtraColors(sets [][]math3d.Vec4) [][]math3d.Vec4 {
	if len(sets) == 0 {
		return nil
	}
	out := make([][]math3d.Vec4, len(sets))
	for k, set := range sets {
		out[k] = slices.Clone(set)
	}
	return out
}

// hasPartColor0 reports whether p carries a COLOR_0 set matching its vertex count.
func hasPartColor0(p *Part) bool {
	n := len(p.Mesh.Positions)
	if n == 0 {
		return false
	}
	return len(p.VertexColors) == n || len(p.Mesh.LinearColors) == n || len(p.Mesh.Colors) == n
}

// exportableExtraColors returns how many of m's extra color sets ExportGLB can write: glTF numbers COLOR_n from 0 without gaps, so COLOR_(k+1) needs COLOR_0 and every earlier extra set, each with one entry per position.
func exportableExtraColors(m *render3d.Mesh, hasColor0 bool) int {
	if !hasColor0 {
		return 0
	}
	n := len(m.Positions)
	for k, set := range m.ExtraColors {
		if len(set) != n {
			return k
		}
	}
	return len(m.ExtraColors)
}

// validateExtraColors checks that every exportable extra color set of m has finite non-negative components, matching partColor0's validation for COLOR_0.
func validateExtraColors(m *render3d.Mesh, hasColor0 bool) error {
	for k := range exportableExtraColors(m, hasColor0) {
		for i, c := range m.ExtraColors[k] {
			if !isFinite(c.X) || !isFinite(c.Y) || !isFinite(c.Z) || !isFinite(c.W) {
				return fmt.Errorf("extra color set %d element %d is not finite", k, i)
			}
			if c.X < 0 || c.Y < 0 || c.Z < 0 || c.W < 0 {
				return fmt.Errorf("extra color set %d element %d has negative component", k, i)
			}
		}
	}
	return nil
}

// reportExtraColorGaps records each of m's extra color sets that a lower-numbered missing set keeps ExportGLB from writing, as "extra_color_set".
func (e *glbExporter) reportExtraColorGaps(m *render3d.Mesh, hasColor0 bool, object string, part int) {
	n := len(m.Positions)
	for k := exportableExtraColors(m, hasColor0); k < len(m.ExtraColors); k++ {
		if len(m.ExtraColors[k]) == n && n > 0 {
			e.addSkip("extra_color_set", object, fmt.Sprintf("part %d has COLOR_%d (ExtraColors[%d]) but no %s, which glTF requires before it", part, k+1, k, missingColorSet(m, hasColor0, k)))
		}
	}
}

// missingColorSet names the lowest color set below COLOR_(k+1) that m lacks.
func missingColorSet(m *render3d.Mesh, hasColor0 bool, k int) string {
	if !hasColor0 {
		return "COLOR_0"
	}
	n := len(m.Positions)
	for j := range k {
		if len(m.ExtraColors[j]) != n {
			return fmt.Sprintf("COLOR_%d", j+1)
		}
	}
	return fmt.Sprintf("COLOR_%d", k+1)
}

// hashExtraColors tells apart the extra color sets of parts that share a MeshID.
func hashExtraColors(sets [][]math3d.Vec4) [32]byte {
	h := sha256.New()
	var buf [16]byte
	for _, set := range sets {
		_, _ = fmt.Fprintf(h, "%d|", len(set))
		for _, c := range set {
			binary.LittleEndian.PutUint32(buf[0:4], math.Float32bits(cleanFloat32(c.X)))
			binary.LittleEndian.PutUint32(buf[4:8], math.Float32bits(cleanFloat32(c.Y)))
			binary.LittleEndian.PutUint32(buf[8:12], math.Float32bits(cleanFloat32(c.Z)))
			binary.LittleEndian.PutUint32(buf[12:16], math.Float32bits(cleanFloat32(c.W)))
			_, _ = h.Write(buf[:])
		}
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

// exportExtraColors writes the extra color sets of m that exportableExtraColors allows as float VEC4 accessors COLOR_1, COLOR_2, ... into attrs.
func (e *glbExporter) exportExtraColors(m *render3d.Mesh, hasColor0 bool, attrs map[string]int) {
	n := len(m.Positions)
	for k := range exportableExtraColors(m, hasColor0) {
		buf := make([]byte, n*16)
		for i, c := range m.ExtraColors[k] {
			binary.LittleEndian.PutUint32(buf[i*16+0:], math.Float32bits(cleanFloat32(c.X)))
			binary.LittleEndian.PutUint32(buf[i*16+4:], math.Float32bits(cleanFloat32(c.Y)))
			binary.LittleEndian.PutUint32(buf[i*16+8:], math.Float32bits(cleanFloat32(c.Z)))
			binary.LittleEndian.PutUint32(buf[i*16+12:], math.Float32bits(cleanFloat32(c.W)))
		}
		attrs[fmt.Sprintf("COLOR_%d", k+1)] = e.addAccessor(exportGLTFAccessor{
			BufferView:    e.addBufferView(buf, 34962),
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(gltf.AccessorVec4),
		})
	}
}
