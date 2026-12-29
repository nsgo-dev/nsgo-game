package loopsubdiv

import (
	"runtime"
	"testing"
)

func BenchmarkLoopSubdivWithAttrsWarm(b *testing.B) {
	in := makeBenchSphere(24, 16, true)
	_ = Subdivide(in, 2)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := Subdivide(in, 2)
		if len(out.Indices) == 0 {
			b.Fatal("empty output")
		}
	}
}

func BenchmarkLoopSubdivWithAttrsCold(b *testing.B) {
	in := makeBenchSphere(24, 16, true)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		b.StopTimer()
		runtime.GC()
		runtime.GC()
		b.StartTimer()
		out := Subdivide(in, 2)
		if len(out.Indices) == 0 {
			b.Fatal("empty output")
		}
	}
}

func BenchmarkLoopSubdivNoAttrsCold(b *testing.B) {
	src := makeBenchSphere(24, 16, false)
	in := Input{Positions: src.Positions, Indices: src.Indices}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		b.StopTimer()
		runtime.GC()
		runtime.GC()
		b.StartTimer()
		out := Subdivide(in, 2)
		if len(out.Indices) == 0 {
			b.Fatal("empty output")
		}
	}
}
