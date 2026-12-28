package world3d_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestPass3AutoSplatAndTerrainLODParity(t *testing.T) {
	hm := world3d.NewHeightmap(33, 33, 1.5, 18.0)
	hm.Origin = math3d.Vec3{X: -10, Y: 2, Z: 5}
	for r := range hm.Rows {
		for c := range hm.Cols {
			hm.Heights[r*hm.Cols+c] = float32(0.5 + 0.4*math.Sin(float64(c)*0.25)*math.Cos(float64(r)*0.25))
		}
	}
	hm.SetHole(4, 4, true)
	hm.SetHole(12, 15, true)

	rules := []world3d.AutoSplatRule{
		{LayerIndex: 0, Name: "grass", Weight: 1, UseHeight: true, MinHeight: 0, MaxHeight: 14, HeightFalloff: 2, UseSlope: true, MinSlopeDeg: 0, MaxSlopeDeg: 35, SlopeFalloff: 5, NoiseStrength: 0.2, NoiseScale: 0.05, NoiseSeed: 1},
		{LayerIndex: 1, Name: "rock", Weight: 1, UseSlope: true, MinSlopeDeg: 28, MaxSlopeDeg: 90, SlopeFalloff: 8, UseCurvature: true, MinCurvature: -1, MaxCurvature: 1, CurvatureFalloff: 0.2},
		{LayerIndex: 2, Name: "moss", Weight: 1, AspectDeg: 45, AspectSpreadDeg: 60, AspectFalloff: 15},
		{LayerIndex: 3, Name: "snow", Weight: 1, UseHeight: true, MinHeight: 12, MaxHeight: 25, HeightFalloff: 3},
	}

	sm1, err := world3d.GenerateAutoSplatMap(hm, rules)
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap 1: %v", err)
	}
	sm2, err := world3d.GenerateAutoSplatMap(hm, rules)
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap 2: %v", err)
	}
	s1, _ := sm1.SplatImages()
	s2, _ := sm2.SplatImages()
	if !bytes.Equal(s1.Pix, s2.Pix) {
		t.Fatalf("GenerateAutoSplatMap not deterministic")
	}
	// Every texel's 4-channel weights must sum strictly to 255.
	for i := 0; i < len(s1.Pix); i += 4 {
		sum := int(s1.Pix[i]) + int(s1.Pix[i+1]) + int(s1.Pix[i+2]) + int(s1.Pix[i+3])
		if sum != 255 {
			t.Fatalf("texel %d weights sum=%d, want 255", i/4, sum)
		}
	}

	// Regular LOD chunk normals must match Heightmap.BuildMesh normals on the same region.
	cleanHM := world3d.NewHeightmap(33, 33, 1.5, 18.0)
	copy(cleanHM.Heights, hm.Heights)
	cleanHM.Origin = hm.Origin
	lodMesh := cleanHM.BuildMeshLOD(0, 0, 32, 32, 0, world3d.TerrainEdgeLODs{})
	fullMesh := cleanHM.BuildMesh(0, 0, 32, 32)
	if len(lodMesh.Normals) != len(fullMesh.Normals) {
		t.Fatalf("normal count mismatch: %d vs %d", len(lodMesh.Normals), len(fullMesh.Normals))
	}
	for i := range lodMesh.Normals {
		if lodMesh.Normals[i] != fullMesh.Normals[i] {
			t.Fatalf("normal[%d] mismatch: got %v want %v", i, lodMesh.Normals[i], fullMesh.Normals[i])
		}
	}
}
