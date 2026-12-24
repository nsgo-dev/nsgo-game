package world3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestFoliageCollectVisibleTiersSplitAndCrossFade(t *testing.T) {
	hm := world3d.NewHeightmap(65, 65, 4.0, 1.0) // 256m x 256m flat heightmap
	hm.Origin = math3d.Vec3{X: -128, Y: 0, Z: -256}

	baseLayer := world3d.FoliageLayer{
		Name:            "pine",
		Density:         0.02,
		MinScale:        1,
		MaxScale:        1,
		BaseMaxDistance: 60,
		Seed:            42,
	}

	camPos := math3d.Vec3{X: 0, Y: 5, Z: 10}
	view := math3d.LookAt(camPos, math3d.Vec3{X: 0, Y: 0, Z: -100}, math3d.Vec3Up())
	proj := math3d.PerspectiveZO(math3d.DegToRad(70), 1.5, 0.5, 400)
	frustum := math3d.FrustumFromMat4(proj.Mul(view))
	quality := world3d.QualityProfile{DensityScale: 1, MaxDistance: 200, FadeStartRatio: 0.75}

	// Without impostors, CollectVisibleTiers matches CollectVisible and emits zero impostors.
	plainField := world3d.Scatter(hm, baseLayer, math3d.AABB{})
	visOnly := plainField.CollectVisible(camPos, frustum, quality, nil)
	meshTier, impTier := plainField.CollectVisibleTiers(camPos, frustum, quality, nil, nil)
	if len(impTier) != 0 {
		t.Fatalf("disabled impostor tier emitted %d impostors, want 0", len(impTier))
	}
	if len(meshTier) != len(visOnly) {
		t.Fatalf("disabled impostor mesh count = %d, want %d", len(meshTier), len(visOnly))
	}

	// With impostors enabled: full-3D up to 60m (cross-fade [48, 60]), impostors up to 220m.
	impLayer := baseLayer
	impLayer.ImpostorEnabled = true
	impLayer.ImpostorStartDistance = 60
	impLayer.ImpostorCrossFadeWidth = 12
	impLayer.ImpostorMaxDistance = 220
	impLayer.ImpostorFadeStartRatio = 0.85

	impField := world3d.Scatter(hm, impLayer, math3d.AABB{})
	if !impField.Layer.HasImpostor() {
		t.Fatal("HasImpostor() = false, want true")
	}

	meshes, impostors := impField.CollectVisibleTiers(camPos, frustum, quality, nil, nil)
	if len(meshes) == 0 || len(impostors) == 0 {
		t.Fatalf("expected both near meshes (%d) and distant impostors (%d)", len(meshes), len(impostors))
	}

	var crossFadeMeshes, crossFadeImpostors, pureFarImpostors, farFadingImpostors int
	for _, m := range meshes {
		p := math3d.Vec3{X: m.Transform[12], Y: m.Transform[13], Z: m.Transform[14]}
		d := p.Dist(camPos)
		if !(d <= 60.01) {
			t.Fatalf("near mesh emitted beyond ImpostorStartDistance: dist=%v", d)
		}
		if m.Fade < 1 {
			crossFadeMeshes++
		}
	}
	for _, imp := range impostors {
		p := math3d.Vec3{X: imp.Transform[12], Y: imp.Transform[13], Z: imp.Transform[14]}
		d := p.Dist(camPos)
		if !(d >= 47.99) || !(d <= 220.01) {
			t.Fatalf("impostor emitted outside [48, 220]: dist=%v", d)
		}
		if !(imp.Fade > 0) || !(imp.Fade <= 1) {
			t.Fatalf("impostor fade out of (0, 1]: %v", imp.Fade)
		}
		if imp.CrossFadeIn {
			crossFadeImpostors++
		} else {
			pureFarImpostors++
			if imp.Fade < 1 {
				farFadingImpostors++
			}
		}
	}

	if crossFadeMeshes == 0 || crossFadeImpostors == 0 || crossFadeMeshes != crossFadeImpostors {
		t.Fatalf("expected matching cross-fade counts: meshes=%d impostors=%d", crossFadeMeshes, crossFadeImpostors)
	}
	if pureFarImpostors == 0 {
		t.Fatal("expected distant pure impostors beyond full-3D BaseMaxDistance")
	}
	if farFadingImpostors == 0 {
		t.Fatal("expected far fade-out impostors near ImpostorMaxDistance")
	}

	// Verify matching cross-fade pair fades sum to 1 (hole-free complementary Bayer dither).
	byPos := make(map[[3]float32]float32, crossFadeMeshes)
	for _, m := range meshes {
		if m.Fade < 1 {
			byPos[[3]float32{m.Transform[12], m.Transform[13], m.Transform[14]}] = m.Fade
		}
	}
	for _, imp := range impostors {
		if imp.CrossFadeIn {
			key := [3]float32{imp.Transform[12], imp.Transform[13], imp.Transform[14]}
			mf, ok := byPos[key]
			if !ok {
				t.Fatalf("cross-fade impostor at %v missing matching mesh instance", key)
			}
			if !(math.Abs(float64(mf+imp.Fade-1)) <= 1e-4) {
				t.Fatalf("cross-fade sum at %v: mesh=%v + imp=%v != 1", key, mf, imp.Fade)
			}
		}
	}

	// Steady-state zero allocations when reusing output slices.
	if allocs := testing.AllocsPerRun(20, func() {
		meshes, impostors = impField.CollectVisibleTiers(camPos, frustum, quality, meshes, impostors)
	}); allocs != 0 {
		t.Fatalf("steady-state CollectVisibleTiers allocs = %.2f, want 0", allocs)
	}

	// Toggling ImpostorEnabled = false must disable impostors even when BaseMaxDistance and ImpostorMaxDistance are set.
	disabledLayer := impLayer
	disabledLayer.ImpostorEnabled = false
	if disabledLayer.HasImpostor() {
		t.Fatal("HasImpostor() = true when ImpostorEnabled is false, want false")
	}
	disabledField := world3d.Scatter(hm, disabledLayer, math3d.AABB{})
	_, disabledImps := disabledField.CollectVisibleTiers(camPos, frustum, quality, nil, nil)
	if len(disabledImps) != 0 {
		t.Fatalf("ImpostorEnabled=false emitted %d impostors, want 0", len(disabledImps))
	}
}
