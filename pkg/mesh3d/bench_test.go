package mesh3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

func benchGridMesh(n int) mesh3d.Mesh {
	vCount := (n + 1) * (n + 1)
	m := mesh3d.Mesh{
		Positions: make([]math3d.Vec3, 0, vCount),
		Normals:   make([]math3d.Vec3, 0, vCount),
		UVs:       make([]math3d.Vec2, 0, vCount),
		Indices:   make([]uint32, 0, n*n*6),
	}
	for y := 0; y <= n; y++ {
		for x := 0; x <= n; x++ {
			u, v := float32(x)/float32(n), float32(y)/float32(n)
			m.Positions = append(m.Positions, math3d.Vec3{X: u*2 - 1, Y: v*2 - 1, Z: 0.1 * u * v})
			m.Normals = append(m.Normals, math3d.Vec3{Z: 1})
			m.UVs = append(m.UVs, math3d.Vec2{X: u, Y: v})
		}
	}
	row := uint32(n + 1)
	for y := uint32(0); y < uint32(n); y++ {
		for x := uint32(0); x < uint32(n); x++ {
			i := y*row + x
			m.Indices = append(m.Indices, i, i+1, i+row+1, i, i+row+1, i+row)
		}
	}
	return m
}

func BenchmarkMeshValidate(b *testing.B) {
	m := benchGridMesh(128)
	b.ReportAllocs()
	for b.Loop() {
		if err := m.Validate(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMeshBounds(b *testing.B) {
	m := benchGridMesh(128)
	b.ReportAllocs()
	for b.Loop() {
		_ = m.Bounds()
	}
}

func BenchmarkMeshAppendVertexData(b *testing.B) {
	m := benchGridMesh(128)
	buf := make([]byte, 0, m.VertexDataSize())
	b.SetBytes(int64(m.VertexDataSize()))
	b.ReportAllocs()
	for b.Loop() {
		buf = m.AppendVertexData(buf[:0])
	}
}

func BenchmarkMeshAppendIndexData(b *testing.B) {
	m := benchGridMesh(128)
	buf := make([]byte, 0, m.IndexDataSize())
	b.SetBytes(int64(m.IndexDataSize()))
	b.ReportAllocs()
	for b.Loop() {
		buf = m.AppendIndexData(buf[:0])
	}
}

func BenchmarkMergeMeshes(b *testing.B) {
	part := benchGridMesh(32)
	parts := []mesh3d.Mesh{part, part, part, part, part, part, part, part}
	b.ReportAllocs()
	for b.Loop() {
		merged, err := mesh3d.MergeMeshes(parts, true)
		if err != nil {
			b.Fatal(err)
		}
		_ = merged
	}
}

func BenchmarkGenerateNormalsSmooth(b *testing.B) {
	base := benchGridMesh(64)
	b.ReportAllocs()
	for b.Loop() {
		m := base
		m.Normals = nil
		if err := m.GenerateNormals(true, 0); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGenerateTangents(b *testing.B) {
	base := benchGridMesh(64)
	b.ReportAllocs()
	for b.Loop() {
		m := base
		m.Tangents = nil
		if err := m.GenerateTangents(); err != nil {
			b.Fatal(err)
		}
	}
}
