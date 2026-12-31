package render3d

import (
	"bytes"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func makeBenchGridColoredMesh5244(rows, cols int) ColoredMesh {
	n := rows * cols
	pos := make([]math3d.Vec3, n)
	nrm := make([]math3d.Vec3, n)
	uvs := make([]math3d.Vec2, n)
	col := make([]math3d.Vec4, n)
	for r := range rows {
		for c := range cols {
			i := r*cols + c
			u := float32(c) / float32(cols-1)
			v := float32(r) / float32(rows-1)
			pos[i] = math3d.Vec3{X: (u - 0.5) * 4, Y: (v - 0.5) * 4, Z: 0.2 * float32(math.Sin(float64(r+c)))}
			nrm[i] = math3d.Vec3{X: 0.1, Y: 0.2, Z: 1}.Norm()
			uvs[i] = math3d.Vec2{X: u, Y: v}
			col[i] = math3d.Vec4{X: u, Y: v, Z: 0.5, W: 1}
		}
	}
	idx := make([]uint32, 0, (rows-1)*(cols-1)*6)
	for r := range rows - 1 {
		for c := range cols - 1 {
			i0 := uint32(r*cols + c)
			i1 := i0 + 1
			i2 := i0 + uint32(cols)
			i3 := i2 + 1
			idx = append(idx, i0, i1, i2, i1, i3, i2)
		}
	}
	return ColoredMesh{
		Positions: pos,
		Normals:   nrm,
		UVs:       uvs,
		Colors:    col,
		Indices:   idx,
	}
}

func BenchmarkUploadColoredMesh5244(b *testing.B) {
	cm := makeBenchGridColoredMesh5244(64, 64)
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		gm, err := UploadColoredMesh(nil, dev, cm, MeshUpload{Label: "bench.colored"})
		if err != nil {
			b.Fatal(err)
		}
		_ = gm.Close()
	}
}

func BenchmarkColoredMeshAppendVertexData4096_5244(b *testing.B) {
	cm := makeBenchGridColoredMesh5244(64, 64)
	dst := make([]byte, 0, cm.VertexDataSize())
	b.SetBytes(int64(cm.VertexDataSize()))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		dst = cm.AppendVertexData(dst[:0])
	}
}

func BenchmarkSmoothOutlineNormals5244(b *testing.B) {
	m := makeBenchGridColoredMesh5244(64, 64).Mesh()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := SmoothOutlineNormals(m); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeEXR_ZIPS_1024x512_5244(b *testing.B) {
	raw := makePass4SyntheticEXR(1024, 512, exrZIPS)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := DecodeEXR(bytes.NewReader(raw)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeEXR_ZIP_1024x512_5244(b *testing.B) {
	raw := makePass4SyntheticEXR(1024, 512, exrZIP)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := DecodeEXR(bytes.NewReader(raw)); err != nil {
			b.Fatal(err)
		}
	}
}
