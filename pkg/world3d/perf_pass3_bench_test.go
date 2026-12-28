package world3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func benchTerrainHeightmap(size int) *world3d.Heightmap {
	hm := world3d.NewHeightmap(size, size, 1.0, 20.0)
	for r := range size {
		for c := range size {
			x := float64(c) / float64(size) * 6.0
			z := float64(r) / float64(size) * 6.0
			hm.Heights[r*size+c] = float32(0.5 + 0.35*math.Sin(x)*math.Cos(z) + 0.15*math.Sin(x*2.3+z*1.7))
		}
	}
	return hm
}

func BenchmarkGenerateAutoSplatMapSimple(b *testing.B) {
	hm := benchTerrainHeightmap(256)
	rules := []world3d.AutoSplatRule{
		{LayerIndex: 0, Name: "grass", Weight: 1, UseHeight: true, MinHeight: 0, MaxHeight: 12, HeightFalloff: 2, UseSlope: true, MinSlopeDeg: 0, MaxSlopeDeg: 35, SlopeFalloff: 5},
		{LayerIndex: 1, Name: "rock", Weight: 1, UseSlope: true, MinSlopeDeg: 30, MaxSlopeDeg: 90, SlopeFalloff: 10},
		{LayerIndex: 2, Name: "snow", Weight: 1, UseHeight: true, MinHeight: 11, MaxHeight: 25, HeightFalloff: 3},
	}
	b.ReportAllocs()
	for b.Loop() {
		sm, err := world3d.GenerateAutoSplatMap(hm, rules)
		if err != nil || sm == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGenerateAutoSplatMapFull(b *testing.B) {
	hm := benchTerrainHeightmap(256)
	rules := []world3d.AutoSplatRule{
		{LayerIndex: 0, Name: "grass", Weight: 1, UseHeight: true, MinHeight: 0, MaxHeight: 12, HeightFalloff: 2, UseSlope: true, MinSlopeDeg: 0, MaxSlopeDeg: 35, SlopeFalloff: 5, NoiseStrength: 0.2, NoiseScale: 0.05, NoiseSeed: 1},
		{LayerIndex: 1, Name: "rock", Weight: 1, UseSlope: true, MinSlopeDeg: 30, MaxSlopeDeg: 90, SlopeFalloff: 10, UseCurvature: true, MinCurvature: -1, MaxCurvature: 1, CurvatureFalloff: 0.2},
		{LayerIndex: 2, Name: "moss", Weight: 1, AspectDeg: 0, AspectSpreadDeg: 60, AspectFalloff: 20, NoiseStrength: 0.3, NoiseScale: 0.08, NoiseSeed: 2},
		{LayerIndex: 3, Name: "snow", Weight: 1, UseHeight: true, MinHeight: 11, MaxHeight: 25, HeightFalloff: 3},
	}
	b.ReportAllocs()
	for b.Loop() {
		sm, err := world3d.GenerateAutoSplatMap(hm, rules)
		if err != nil || sm == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBuildMeshLODRegular(b *testing.B) {
	hm := benchTerrainHeightmap(257)
	b.ReportAllocs()
	for b.Loop() {
		m := hm.BuildMeshLOD(0, 0, 64, 64, 0, world3d.TerrainEdgeLODs{})
		if len(m.Indices) == 0 {
			b.Fatal("empty terrain mesh")
		}
	}
}
