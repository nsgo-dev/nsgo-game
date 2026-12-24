package render3d_test

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestMaterialFeaturesValidation(t *testing.T) {
	var f render3d.MaterialFeatures
	if f.Enabled() {
		t.Fatal("zero features enabled")
	}
	f.Rim = &render3d.RimFeature{Amount: .4, Tint: .7}
	f.Anisotropy = &render3d.AnisotropyFeature{Strength: -0.9, Rotation: 0.5}
	f.DistanceFade = &render3d.DistanceFadeFeature{Mode: render3d.DistanceFadeDither, Min: 2, Max: 20}
	f.Stencil = &render3d.StencilFeature{Mode: render3d.StencilOutline, Color: [4]float32{0, 0, 0, 1}, Thickness: .02}
	if !f.Enabled() {
		t.Fatal("features not enabled")
	}
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	f.Anisotropy.Rotation = float32(math.NaN())
	if err := f.Validate(); err == nil {
		t.Fatal("expected non-finite anisotropy rotation to fail validation")
	}
	f.Anisotropy = nil
	f.Height = &render3d.HeightFeature{Scale: 1, MinLayers: 16, MaxLayers: 8}
	if err := f.Validate(); err == nil {
		t.Fatal("expected invalid layer range")
	}
	f.Height = nil
	f.ProximityFade = &render3d.ProximityFadeFeature{Distance: float32(math.NaN())}
	if err := f.Validate(); err == nil {
		t.Fatal("expected non-finite proximity distance")
	}
	f.ProximityFade = nil
	f.Rim = &render3d.RimFeature{Amount: float32(math.NaN()), Tint: .5}
	if err := f.Validate(); err == nil {
		t.Fatal("expected non-finite rim amount")
	}
	f.Rim = &render3d.RimFeature{Amount: .5, Tint: float32(math.NaN())}
	if err := f.Validate(); err == nil {
		t.Fatal("expected non-finite rim tint")
	}
}

func TestMaterialFeaturesAreValidatedByMaterial(t *testing.T) {
	m := render3d.DefaultMaterial()
	m.Features.Rim = &render3d.RimFeature{Amount: 2}
	if err := m.Validate(); err == nil {
		t.Fatal("expected invalid feature to fail material validation")
	}
}

func TestMaterialFeatureUniformEncodeAndPBRDrawUniformSizeUnchanged(t *testing.T) {
	// Zero-cost rule: PBRDrawUniformSize stays 224 bytes (unchanged by optional features, which live in MaterialFeatureUniform).
	if render3d.PBRDrawUniformSize != 224 {
		t.Fatalf("PBRDrawUniformSize = %d, want 224", render3d.PBRDrawUniformSize)
	}
	if render3d.MaterialFeatureUniformSize != 32 {
		t.Fatalf("MaterialFeatureUniformSize = %d, want 32", render3d.MaterialFeatureUniformSize)
	}
	var zero render3d.MaterialFeatureUniform
	if zero.Enabled() {
		t.Fatal("zero MaterialFeatureUniform reported Enabled")
	}
	u := render3d.MaterialFeatureUniform{
		RimAmount:          0.8,
		RimTint:            0.3,
		AnisotropyStrength: -0.9,
		AnisotropyRotation: 0.75,
		BacklightColor:     math3d.Vec3{X: 0.5, Y: 1.0, Z: 0.25},
	}
	if !u.Enabled() {
		t.Fatal("populated MaterialFeatureUniform reported !Enabled")
	}
	var buf [render3d.MaterialFeatureUniformSize]byte
	encoded := u.Encode(buf[:])
	readF32 := func(off int) float32 {
		return math.Float32frombits(binary.LittleEndian.Uint32(encoded[off:]))
	}
	wants := []float32{0.8, 0.3, -0.9, 0.75, 0.5, 1.0, 0.25, 0}
	for i, want := range wants {
		if got := readF32(i * 4); !(math.Abs(float64(got-want)) <= 1e-6) {
			t.Errorf("lane %d = %v, want %v", i, got, want)
		}
	}
}

func TestEvaluatePBRAndShadePointFeatures(t *testing.T) {
	n := math3d.Vec3{Z: 1}
	lFront := math3d.Vec3{Y: 0.4, Z: 0.9165151}.Norm()
	lBack := math3d.Vec3{Z: -1}
	vCenter := math3d.Vec3{Z: 1}
	vEdge := math3d.Vec3{X: 0.96, Z: 0.28}.Norm()

	base := render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.2, Y: 0.05, Z: 0.08},
		Metallic:  0,
		Roughness: 0.7,
	}

	// Rim: zero at N·V == 1, strong at grazing edge, and tinted by Rim.Tint.
	withRimWhite := base
	withRimWhite.Rim = render3d.RimFeature{Amount: 0.8, Tint: 0}
	withRimTinted := base
	withRimTinted.Rim = render3d.RimFeature{Amount: 0.8, Tint: 1}
	if got, want := render3d.EvaluatePBR(n, vCenter, lFront, withRimWhite), render3d.EvaluatePBR(n, vCenter, lFront, base); !(got.Sub(want).Len() <= 1e-6) {
		t.Fatalf("rim at N·V=1 altered BRDF: got %v, want %v", got, want)
	}
	baseEdge := render3d.EvaluatePBR(n, vEdge, lFront, base)
	whiteEdge := render3d.EvaluatePBR(n, vEdge, lFront, withRimWhite)
	tintedEdge := render3d.EvaluatePBR(n, vEdge, lFront, withRimTinted)
	if !(whiteEdge.X > baseEdge.X+0.05) || !(whiteEdge.Y > baseEdge.Y+0.05) {
		t.Fatalf("white rim did not brighten grazing edge: base=%v rim=%v", baseEdge, whiteEdge)
	}
	if !(tintedEdge.Y < whiteEdge.Y-0.05) {
		t.Fatalf("tinted rim did not tint toward dark-green baseColor: white=%v tinted=%v", whiteEdge, tintedEdge)
	}

	// Backlight: lights a surface when N·L < 0 and leaves N·L > 0 unchanged.
	blMat := base
	blMat.Backlight = render3d.BacklightFeature{Color: [3]float32{0.5, 1.0, 0.2}}
	rigBack := render3d.LightRig{
		Directional: []render3d.DirectionalLight{{
			Direction: lBack.Scale(-1), // travels along +Z, so toLight = -Z = lBack
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3,
		}},
	}
	noBl := render3d.ShadePoint(math3d.Vec3{}, n, vCenter, base, rigBack)
	withBl := render3d.ShadePoint(math3d.Vec3{}, n, vCenter, blMat, rigBack)
	if !(noBl.Len() <= 1e-6) {
		t.Fatalf("front-only surface lit from behind = %v, want 0", noBl)
	}
	wantBl := math3d.Vec3{X: 0.5 * 3 / math.Pi, Y: 1.0 * 3 / math.Pi, Z: 0.2 * 3 / math.Pi}
	if !(withBl.Sub(wantBl).Len() <= 1e-4) {
		t.Fatalf("backlight radiance = %v, want %v", withBl, wantBl)
	}
	rigFront := render3d.LightRig{
		Directional: []render3d.DirectionalLight{{
			Direction: lFront.Scale(-1),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3,
		}},
	}
	if got, want := render3d.ShadePoint(math3d.Vec3{}, n, vCenter, blMat, rigFront), render3d.ShadePoint(math3d.Vec3{}, n, vCenter, base, rigFront); !(got.Sub(want).Len() <= 1e-6) {
		t.Fatalf("backlight altered front-lit pixel: got %v, want %v", got, want)
	}

	// Anisotropy: continuous at 0; +0.9 and -0.9 elongate specular highlight along perpendicular axes; rotation by pi/2 swaps +0.9 into -0.9.
	metal := render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.82},
		Metallic:  1,
		Roughness: 0.35,
	}
	vTiltX := math3d.Vec3{X: 0.55, Z: 0.8351646}.Norm()
	lTiltX := math3d.Vec3{X: 0.1, Z: 0.9949874}.Norm()
	iso := render3d.EvaluatePBR(n, vTiltX, lTiltX, metal)
	anisoPos := metal
	anisoPos.Anisotropy = render3d.AnisotropyFeature{Strength: 0.9}
	anisoNeg := metal
	anisoNeg.Anisotropy = render3d.AnisotropyFeature{Strength: -0.9}
	anisoRot := metal
	anisoRot.Anisotropy = render3d.AnisotropyFeature{Strength: 0.9, Rotation: math.Pi / 2}

	resPos := render3d.EvaluatePBR(n, vTiltX, lTiltX, anisoPos)
	resNeg := render3d.EvaluatePBR(n, vTiltX, lTiltX, anisoNeg)
	resRot := render3d.EvaluatePBR(n, vTiltX, lTiltX, anisoRot)
	if !(math.Abs(float64(resPos.X-resNeg.X)) >= 0.05) {
		t.Fatalf("anisotropy +0.9 (%v) and -0.9 (%v) did not separate along off-axis highlight", resPos.X, resNeg.X)
	}
	if !(resPos.Sub(iso).Len() >= 0.01) {
		t.Fatalf("anisotropy +0.9 (%v) did not differ from isotropic (%v)", resPos, iso)
	}
	if !(resRot.Sub(resNeg).Len() <= 1e-4) {
		t.Fatalf("rotating +0.9 anisotropy by pi/2 (%v) did not match -0.9 (%v)", resRot, resNeg)
	}

	// Fallback tangent when normal is parallel to +X falls back to +Z without NaN.
	tX := render3d.FallbackTangent(math3d.Vec3{X: 1})
	if !(math.Abs(float64(tX.Len()-1)) <= 1e-5) || !(math.Abs(float64(tX.X)) <= 1e-5) {
		t.Fatalf("FallbackTangent(+X) = %v, want unit vector orthogonal to +X", tX)
	}
}

func TestMaterialFeatureUniformSanitizesNonFiniteAndClusteredBacklight(t *testing.T) {
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))
	negZero := float32(math.Copysign(0, -1))

	bad := render3d.MaterialFeatureUniform{
		RimAmount:          nan,
		RimTint:            posInf,
		AnisotropyStrength: nan,
		AnisotropyRotation: posInf,
		BacklightColor:     math3d.Vec3{X: nan, Y: posInf, Z: negInf},
	}
	if bad.Enabled() {
		t.Fatal("all-non-finite MaterialFeatureUniform reported Enabled")
	}
	var buf [render3d.MaterialFeatureUniformSize]byte
	encoded := bad.Encode(buf[:])
	for i := range 8 {
		v := math.Float32frombits(binary.LittleEndian.Uint32(encoded[i*4:]))
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("lane %d encoded non-finite %v", i, v)
		}
	}
	// Negative zero normalizes to +0 bits so cache/map keys match.
	nz := render3d.MaterialFeatureUniform{AnisotropyStrength: negZero, AnisotropyRotation: negZero}
	if nz.Enabled() {
		t.Fatal("-0 anisotropy reported Enabled")
	}
	encodedNZ := nz.Encode(buf[:])
	if got := binary.LittleEndian.Uint32(encodedNZ[8:]); got != 0 {
		t.Fatalf("-0 anisotropy strength bits = %#x, want 0", got)
	}
	if got := binary.LittleEndian.Uint32(encodedNZ[12:]); got != 0 {
		t.Fatalf("-0 anisotropy rotation bits = %#x, want 0", got)
	}

	// EvaluatePBR and ShadePoint handle NaN/Inf feature values without propagating NaN.
	badMat := render3d.PBRMaterial{
		BaseColor:  math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
		Roughness:  0.5,
		Rim:        render3d.RimFeature{Amount: nan, Tint: nan},
		Backlight:  render3d.BacklightFeature{Color: [3]float32{nan, posInf, -1}},
		Anisotropy: render3d.AnisotropyFeature{Strength: nan, Rotation: posInf},
	}
	res := render3d.EvaluatePBR(math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, badMat)
	if math.IsNaN(float64(res.X+res.Y+res.Z)) || math.IsInf(float64(res.X+res.Y+res.Z), 0) {
		t.Fatalf("EvaluatePBR produced non-finite output %v for non-finite features", res)
	}

	// ShadeClusteredPoint evaluates backlight on clustered local lights behind a surface.
	blMat := render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.2, Y: 0.5, Z: 0.2},
		Roughness: 0.6,
		Backlight: render3d.BacklightFeature{Color: [3]float32{0.4, 0.9, 0.2}},
	}
	local := []render3d.ClusterLight{{
		Kind:      render3d.ClusterLightPoint,
		Position:  math3d.Vec3{Z: -1},
		Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
		Intensity: 4,
		Range:     5,
	}}
	got := render3d.ShadeClusteredPoint(math3d.Vec3{}, math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, blMat, render3d.LightRig{}, local)
	if !(got.Y > 0.5) {
		t.Fatalf("ShadeClusteredPoint backlight from behind = %v, want bright green backlight", got)
	}
}
