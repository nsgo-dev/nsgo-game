package render3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestLODGroupWithoutImpostorMatchesSelectLOD(t *testing.T) {
	levels := []render3d.LODLevel{
		{MeshID: 1, MaxDistance: 20},
		{MeshID: 2, MaxDistance: 50},
		{MeshID: 3},
	}
	g := render3d.LODGroup{Levels: levels, Hysteresis: 0.1}
	if g.HasImpostor() {
		t.Fatal("HasImpostor() = true, want false")
	}
	for _, dist := range []float32{5, 25, 60} {
		got := g.Select(dist, -1, -1)
		want := render3d.SelectLOD(levels, dist, -1, 0.1, -1)
		if got.MeshIndex != want || got.MeshFade != 1 || got.UseImpostor || got.ImpostorFade != 0 {
			t.Fatalf("dist=%v: got %+v, want mesh=%d fade=1 no impostor", dist, got, want)
		}
	}
}

func TestLODGroupImpostorTierCrossFadeAndCulling(t *testing.T) {
	g := render3d.LODGroup{
		Levels: []render3d.LODLevel{
			{MeshID: 10, MaxDistance: 25},
			{MeshID: 11, MaxDistance: 50},
		},
		Impostor: render3d.ImpostorLODTier{
			Enabled:        true,
			StartDistance:  50,
			CrossFadeWidth: 10,
			MaxDistance:    200,
			FadeOutWidth:   20,
			MaxScreenRatio: 0.03,
		},
	}
	if !g.HasImpostor() {
		t.Fatal("HasImpostor() = false, want true")
	}

	// Near: pure LOD0 mesh.
	sNear := g.Select(15, 0.4, -1)
	if sNear.MeshIndex != 0 || sNear.MeshFade != 1 || sNear.UseImpostor {
		t.Fatalf("near selection = %+v, want LOD0 only", sNear)
	}

	// Mid: pure LOD1 mesh.
	sMid := g.Select(40, 0.15, -1)
	if sMid.MeshIndex != 1 || sMid.MeshFade != 1 || sMid.UseImpostor {
		t.Fatalf("mid selection = %+v, want LOD1 only", sMid)
	}

	// Cross-fade midpoint (55 in [50, 60]): complementary MeshFade + ImpostorFade == 1, CrossFadeIn == true.
	sCross := g.Select(55, 0.1, -1)
	if sCross.MeshIndex != 1 || !sCross.UseImpostor || !sCross.ImpostorCrossFadeIn {
		t.Fatalf("cross-fade selection = %+v, want LOD1 + impostor cross-fade", sCross)
	}
	if !(math.Abs(float64(sCross.MeshFade+sCross.ImpostorFade-1)) <= 1e-5) {
		t.Fatalf("cross-fade sum = %v + %v != 1", sCross.MeshFade, sCross.ImpostorFade)
	}

	// Pure impostor range.
	sImp := g.Select(120, 0.05, -1)
	if sImp.MeshIndex != -1 || !sImp.UseImpostor || sImp.ImpostorFade != 1 || sImp.ImpostorCrossFadeIn {
		t.Fatalf("impostor selection = %+v, want impostor fade=1", sImp)
	}

	// Far fade-out tail [180, 200].
	sTail := g.Select(190, 0.04, -1)
	if sTail.MeshIndex != -1 || !sTail.UseImpostor || !(sTail.ImpostorFade > 0) || !(sTail.ImpostorFade < 1) {
		t.Fatalf("far tail selection = %+v, want impostor fade in (0, 1)", sTail)
	}

	// Beyond MaxDistance: culled completely.
	sFar := g.Select(210, 0.04, -1)
	if sFar.MeshIndex != -1 || sFar.UseImpostor || sFar.ImpostorFade != 0 {
		t.Fatalf("culled selection = %+v, want fully culled", sFar)
	}

	// Screen ratio trigger below MaxScreenRatio switches to impostor even at closer distance.
	sSmall := g.Select(30, 0.01, -1)
	if sSmall.MeshIndex != -1 || !sSmall.UseImpostor || sSmall.ImpostorFade != 1 {
		t.Fatalf("screen ratio impostor selection = %+v, want impostor", sSmall)
	}

	// Impostor-only group with no 3D mesh levels.
	onlyImp := render3d.LODGroup{
		Impostor: render3d.ImpostorLODTier{Enabled: true, MaxDistance: 100},
	}
	sOnly := onlyImp.Select(40, -1, -1)
	if sOnly.MeshIndex != -1 || !sOnly.UseImpostor || sOnly.ImpostorFade != 1 {
		t.Fatalf("impostor-only group selection = %+v, want impostor", sOnly)
	}

	// Cross-fade entry preserves resolved meshIdx (including hysteresis holding LOD0 across StartDistance).
	hystGroup := render3d.LODGroup{
		Levels: []render3d.LODLevel{
			{MeshID: 1, MaxDistance: 50},
			{MeshID: 2, MaxDistance: 80},
		},
		Hysteresis: 0.2,
		Impostor: render3d.ImpostorLODTier{
			Enabled:        true,
			StartDistance:  50,
			CrossFadeWidth: 10,
			MaxDistance:    200,
		},
	}
	// With prevMeshIndex=0 and hysteresis=0.2, LOD0 stays eligible up to 50*(1+0.2)=60, so at dist=54 cross-fade keeps MeshIndex=0.
	sKeep := hystGroup.Select(54, -1, 0)
	if sKeep.MeshIndex != 0 || !sKeep.UseImpostor || !sKeep.ImpostorCrossFadeIn {
		t.Fatalf("cross-fade did not preserve hysteresis meshIdx=0: got %+v", sKeep)
	}

	// Toggling Impostor.Enabled = false disables impostor even when StartDistance/MaxDistance remain set.
	hystGroup.Impostor.Enabled = false
	if hystGroup.HasImpostor() {
		t.Fatal("HasImpostor() = true with Enabled=false, want false")
	}
	sOff := hystGroup.Select(120, -1, -1)
	if sOff.UseImpostor || sOff.MeshIndex != 1 {
		t.Fatalf("disabled impostor tier selection = %+v, want mesh LOD1 only", sOff)
	}
}
