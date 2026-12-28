package mesh3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

func BenchmarkGenerateMikkTSpaceTangents(b *testing.B) {
	base := benchGridMesh(64)
	b.ReportAllocs()
	for b.Loop() {
		m := base
		m.Tangents = nil
		if err := m.GenerateMikkTSpaceTangents(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWeldVerticesExact(b *testing.B) {
	base := benchGridMesh(64)
	// Unroll into non-indexed triangles so WeldVertices deduplicates shared vertices.
	unrolled := mesh3d.Mesh{
		Positions: make([]math3d.Vec3, len(base.Indices)),
		Normals:   make([]math3d.Vec3, len(base.Indices)),
		UVs:       make([]math3d.Vec2, len(base.Indices)),
	}
	for i, idx := range base.Indices {
		unrolled.Positions[i] = base.Positions[idx]
		unrolled.Normals[i] = base.Normals[idx]
		unrolled.UVs[i] = base.UVs[idx]
	}
	b.ReportAllocs()
	for b.Loop() {
		m := unrolled
		if err := m.WeldVertices(0); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAppendIndexData32Bit(b *testing.B) {
	// 257x257 = 66,049 vertices -> forces 32-bit indices.
	m := benchGridMesh(256)
	buf := make([]byte, 0, m.IndexDataSize())
	b.SetBytes(int64(m.IndexDataSize()))
	b.ReportAllocs()
	for b.Loop() {
		buf = m.AppendIndexData(buf[:0])
	}
}
