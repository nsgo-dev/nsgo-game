package mesh3d

import (
	"math"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func makeMikkBenchSphere(segU, segV int) Mesh {
	cols := segU + 1
	rows := segV + 1
	nVerts := cols * rows
	pos := make([]math3d.Vec3, nVerts)
	nrm := make([]math3d.Vec3, nVerts)
	uv := make([]math3d.Vec2, nVerts)
	for iv := range rows {
		v := float64(iv) / float64(segV)
		theta := v * math.Pi
		sinT, cosT := math.Sin(theta), math.Cos(theta)
		for iu := range cols {
			u := float64(iu) / float64(segU)
			phi := u * 2 * math.Pi
			idx := iv*cols + iu
			p := math3d.Vec3{
				X: float32(sinT * math.Cos(phi)),
				Y: float32(cosT),
				Z: float32(sinT * math.Sin(phi)),
			}
			pos[idx] = p
			nrm[idx] = p.Norm()
			uv[idx] = math3d.Vec2{X: float32(u), Y: float32(v)}
		}
	}
	indices := make([]uint32, 0, segU*segV*6)
	for iv := range segV {
		for iu := range segU {
			a := uint32(iv*cols + iu)
			b := a + 1
			c := a + uint32(cols)
			d := c + 1
			indices = append(indices, a, c, b, b, c, d)
		}
	}
	return Mesh{Positions: pos, Normals: nrm, UVs: uv, Indices: indices}
}

func BenchmarkGenerateMikkTSpaceWarm(b *testing.B) {
	base := makeMikkBenchSphere(64, 48)
	m := base
	if err := m.GenerateMikkTSpaceTangents(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m := base
		if err := m.GenerateMikkTSpaceTangents(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGenerateMikkTSpaceCold(b *testing.B) {
	base := makeMikkBenchSphere(64, 48)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		b.StopTimer()
		// Evict sync.Pool entries to mirror tight-GOGC scene load behavior.
		runtime.GC()
		runtime.GC()
		b.StartTimer()
		m := base
		if err := m.GenerateMikkTSpaceTangents(); err != nil {
			b.Fatal(err)
		}
	}
}
