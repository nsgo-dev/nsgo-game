package mesh3d

import (
	"runtime"
	"testing"
)

func BenchmarkPass9_MikkTSpaceSubdividedPropCold(b *testing.B) {
	// 128x128 sphere = 32,768 triangles, mirroring subdivided normal-mapped office props.
	base := makeMikkBenchSphere(128, 128)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		b.StopTimer()
		runtime.GC()
		runtime.GC()
		b.StartTimer()
		m := base
		if err := m.GenerateMikkTSpaceTangents(); err != nil {
			b.Fatal(err)
		}
	}
}
