package world3d_test

import (
	"bytes"
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestGenerateAutoSplatMapElevationSlopeAndEightLayerNormalization(t *testing.T) {
	// 33x33 alpine ridge: low flat valley (Z < -4), steep mid cliff, high snowy peak (Z > 6).
	const cols, rows = 33, 33
	hm := world3d.NewHeightmap(cols, rows, 1.0, 20.0)
	hm.Origin = math3d.Vec3{X: -16, Y: 0, Z: -16}
	for r := range rows {
		wz := hm.Origin.Z + float32(r)*hm.CellSize
		var normH float32
		switch {
		case wz <= -4:
			normH = 0.05 // Y = 1m (flat valley)
		case wz < 4:
			// Steep ramp rising 18m over 8m -> slope ~66 deg
			tVal := (wz + 4) / 8
			normH = 0.05 + 0.90*tVal
		default:
			normH = 0.95 // Y = 19m (flat snowy plateau)
		}
		for c := range cols {
			hm.Heights[r*cols+c] = normH
		}
	}

	rules := []world3d.AutoSplatRule{
		{LayerIndex: 0, Name: "grass", Weight: 1, UseHeight: true, MinHeight: 0, MaxHeight: 6, HeightFalloff: 2, UseSlope: true, MinSlopeDeg: 0, MaxSlopeDeg: 25, SlopeFalloff: 5},
		{LayerIndex: 1, Name: "dirt", Weight: 0.6, UseHeight: true, MinHeight: 4, MaxHeight: 14, HeightFalloff: 2, UseSlope: true, MinSlopeDeg: 0, MaxSlopeDeg: 35, SlopeFalloff: 5},
		{LayerIndex: 2, Name: "rock", Weight: 2.0, UseSlope: true, MinSlopeDeg: 35, MaxSlopeDeg: 90, SlopeFalloff: 8},
		{LayerIndex: 3, Name: "snow", Weight: 1.5, UseHeight: true, MinHeight: 15, MaxHeight: 25, HeightFalloff: 2, UseSlope: true, MinSlopeDeg: 0, MaxSlopeDeg: 30, SlopeFalloff: 5},
		{LayerIndex: 7, Name: "ice", Weight: 0.2, UseHeight: true, MinHeight: 18, MaxHeight: 25, HeightFalloff: 1},
	}

	sm1, err := world3d.GenerateAutoSplatMap(hm, rules)
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap: %v", err)
	}
	sm2, err := world3d.GenerateAutoSplatMap(hm, rules)
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap(2): %v", err)
	}
	if sm1.LayerCount() != 8 {
		t.Fatalf("LayerCount = %d, want 8 (max LayerIndex 7 + 1)", sm1.LayerCount())
	}
	if sm1.Width() != cols || sm1.Height() != rows {
		t.Fatalf("splat dims = %dx%d, want %dx%d", sm1.Width(), sm1.Height(), cols, rows)
	}

	// Verify strict determinism across repeated calls.
	a0, a1 := sm1.SplatImages()
	b0, b1 := sm2.SplatImages()
	if !bytes.Equal(a0.Pix, b0.Pix) || !bytes.Equal(a1.Pix, b1.Pix) {
		t.Fatalf("GenerateAutoSplatMap is not deterministic")
	}

	// Verify every single texel sums to strictly 255 (1.0 normalized).
	for y := range rows {
		for x := range cols {
			var sum float32
			for li := range 8 {
				sum += sm1.TexelWeight(li, x, y)
			}
			if !math3d.ApproxEqual(sum, 1.0, 1e-5) {
				t.Fatalf("texel (%d,%d) weight sum = %v, want 1.0", x, y, sum)
			}
		}
	}

	hm.Splat = sm1
	if s, ok := hm.LayerAt(0, -10); !ok || s.Name != "grass" {
		t.Fatalf("valley LayerAt(0,-10) = (%+v, ok=%v), want grass", s, ok)
	}
	if s, ok := hm.LayerAt(0, 0); !ok || s.Name != "rock" {
		t.Fatalf("cliff LayerAt(0,0) = (%+v, ok=%v), want rock", s, ok)
	}
	if s, ok := hm.LayerAt(0, 12); !ok || s.Name != "snow" || !(s.Weight(7) > 0.05) {
		t.Fatalf("peak LayerAt(0,12) = (%+v, ok=%v), want dominant snow with non-zero ice (layer 7)", s, ok)
	}
}

func TestGenerateAutoSplatMapAspectCurvatureAndNoise(t *testing.T) {
	// 25x25 terrain with a central convex dome (peak) and a concave crater beside it,
	// providing both East (+X, aspect 90°) and West (-X, aspect 270°) slopes.
	const cols, rows = 25, 25
	hm := world3d.NewHeightmap(cols, rows, 1.0, 10.0)
	hm.Origin = math3d.Vec3{X: -12, Y: 0, Z: -12}
	for r := range rows {
		z := hm.Origin.Z + float32(r)
		for c := range cols {
			x := hm.Origin.X + float32(c)
			// Convex hill at (-4, 0) and concave bowl at (+5, 0).
			hill := float32(0.8 * math.Exp(-float64((x+4)*(x+4)+z*z)/12.0))
			bowl := float32(-0.6 * math.Exp(-float64((x-5)*(x-5)+z*z)/12.0))
			hm.Heights[r*cols+c] = 0.5 + hill + bowl
		}
	}

	// 1. Aspect test: layer 1 prefers East-facing (+X, 90°), layer 2 prefers West-facing (-X, 270°).
	aspectRules := []world3d.AutoSplatRule{
		{LayerIndex: 0, Name: "base", Weight: 0.05},
		{LayerIndex: 1, Name: "east", Weight: 2.0, AspectDeg: 90, AspectSpreadDeg: 45, AspectFalloff: 15},
		{LayerIndex: 2, Name: "west", Weight: 2.0, AspectDeg: 270, AspectSpreadDeg: 45, AspectFalloff: 15},
	}
	smAspect, err := world3d.GenerateAutoSplatMap(hm, aspectRules)
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap(aspect): %v", err)
	}
	hm.Splat = smAspect
	// East side of hill at x=-2 (normal points +X -> east) vs West side at x=-6 (normal points -X -> west).
	if s, _ := hm.LayerAt(-2, 0); s.Name != "east" {
		t.Fatalf("east slope LayerAt(-2,0) = %+v, want east", s)
	}
	if s, _ := hm.LayerAt(-6, 0); s.Name != "west" {
		t.Fatalf("west slope LayerAt(-6,0) = %+v, want west", s)
	}

	// 2. Curvature test: positive curvature -> convex peak (ridge), negative curvature -> concave basin.
	curvRules := []world3d.AutoSplatRule{
		{LayerIndex: 0, Name: "neutral", Weight: 0.1},
		{LayerIndex: 1, Name: "ridge", Weight: 2.0, UseCurvature: true, MinCurvature: 0.2, MaxCurvature: 50, CurvatureFalloff: 0.1},
		{LayerIndex: 2, Name: "basin", Weight: 2.0, UseCurvature: true, MinCurvature: -50, MaxCurvature: -0.2, CurvatureFalloff: 0.1},
	}
	smCurv, err := world3d.GenerateAutoSplatMap(hm, curvRules)
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap(curvature): %v", err)
	}
	hm.Splat = smCurv
	if s, _ := hm.LayerAt(-4, 0); s.Name != "ridge" {
		t.Fatalf("hill crest LayerAt(-4,0) = %+v, want ridge", s)
	}
	if s, _ := hm.LayerAt(5, 0); s.Name != "basin" {
		t.Fatalf("crater center LayerAt(5,0) = %+v, want basin", s)
	}

	// 3. Seeded noise test: same seed matches identically; different seed produces different spatial distribution.
	noiseRulesA := []world3d.AutoSplatRule{
		{LayerIndex: 0, Name: "a", Weight: 1.0, NoiseStrength: 0.9, NoiseScale: 0.25, NoiseSeed: 101},
		{LayerIndex: 1, Name: "b", Weight: 1.0, NoiseStrength: 0.9, NoiseScale: 0.25, NoiseSeed: 202},
	}
	noiseRulesB := []world3d.AutoSplatRule{
		{LayerIndex: 0, Name: "a", Weight: 1.0, NoiseStrength: 0.9, NoiseScale: 0.25, NoiseSeed: 303},
		{LayerIndex: 1, Name: "b", Weight: 1.0, NoiseStrength: 0.9, NoiseScale: 0.25, NoiseSeed: 404},
	}
	smNA1, err := world3d.GenerateAutoSplatMap(hm, noiseRulesA)
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap(noiseA1): %v", err)
	}
	smNA2, err := world3d.GenerateAutoSplatMap(hm, noiseRulesA)
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap(noiseA2): %v", err)
	}
	smNB, err := world3d.GenerateAutoSplatMap(hm, noiseRulesB)
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap(noiseB): %v", err)
	}
	imgA1, _ := smNA1.SplatImages()
	imgA2, _ := smNA2.SplatImages()
	imgB, _ := smNB.SplatImages()
	if !bytes.Equal(imgA1.Pix, imgA2.Pix) {
		t.Fatalf("same noise seed produced non-deterministic splat maps")
	}
	if bytes.Equal(imgA1.Pix, imgB.Pix) {
		t.Fatalf("different noise seeds produced identical splat maps")
	}
}

func TestGenerateAutoSplatMapValidationErrors(t *testing.T) {
	hm := world3d.NewHeightmap(5, 5, 1, 10)
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	if _, err := world3d.GenerateAutoSplatMap(nil, []world3d.AutoSplatRule{{LayerIndex: 0}}); !errors.Is(err, world3d.ErrInvalidAutoSplat) {
		t.Fatalf("nil heightmap err = %v, want ErrInvalidAutoSplat", err)
	}
	if _, err := world3d.GenerateAutoSplatMap(&world3d.Heightmap{Cols: 1, Rows: 1}, []world3d.AutoSplatRule{{LayerIndex: 0}}); !errors.Is(err, world3d.ErrInvalidAutoSplat) {
		t.Fatalf("1x1 heightmap err = %v, want ErrInvalidAutoSplat", err)
	}
	if _, err := world3d.GenerateAutoSplatMap(hm, nil); !errors.Is(err, world3d.ErrInvalidAutoSplat) {
		t.Fatalf("empty rules err = %v, want ErrInvalidAutoSplat", err)
	}

	badRules := []world3d.AutoSplatRule{
		{LayerIndex: -1},
		{LayerIndex: world3d.MaxTerrainLayers},
		{LayerIndex: 0, Weight: -1},
		{LayerIndex: 0, Weight: nan},
		{LayerIndex: 0, MinHeight: 10, MaxHeight: 5},
		{LayerIndex: 0, HeightFalloff: -1},
		{LayerIndex: 0, MinHeight: inf},
		{LayerIndex: 0, MinSlopeDeg: -5, MaxSlopeDeg: 30},
		{LayerIndex: 0, MinSlopeDeg: 0, MaxSlopeDeg: 95},
		{LayerIndex: 0, MinSlopeDeg: 40, MaxSlopeDeg: 20},
		{LayerIndex: 0, SlopeFalloff: -2},
		{LayerIndex: 0, AspectSpreadDeg: -10},
		{LayerIndex: 0, AspectSpreadDeg: 200},
		{LayerIndex: 0, AspectFalloff: -1},
		{LayerIndex: 0, AspectDeg: nan},
		{LayerIndex: 0, MinCurvature: 5, MaxCurvature: 1},
		{LayerIndex: 0, CurvatureFalloff: -0.5},
		{LayerIndex: 0, NoiseStrength: -0.1},
		{LayerIndex: 0, NoiseStrength: 1.2},
		{LayerIndex: 0, NoiseScale: -1},
	}
	for i, r := range badRules {
		if _, err := world3d.GenerateAutoSplatMap(hm, []world3d.AutoSplatRule{r}); !errors.Is(err, world3d.ErrInvalidAutoSplat) {
			t.Fatalf("badRules[%d] (%+v): got err=%v, want ErrInvalidAutoSplat", i, r, err)
		}
	}

	// Non-finite Heightmap fields and samples must be rejected with ErrInvalidAutoSplat.
	badHMs := []*world3d.Heightmap{
		{Cols: 3, Rows: 3, CellSize: inf, HeightScale: 10, Heights: make([]float32, 9)},
		{Cols: 3, Rows: 3, CellSize: 1, HeightScale: nan, Heights: make([]float32, 9)},
		{Cols: 3, Rows: 3, CellSize: 1, HeightScale: 10, Origin: math3d.Vec3{X: nan}, Heights: make([]float32, 9)},
		{Cols: 3, Rows: 3, CellSize: 1, HeightScale: 10, Heights: []float32{0, 0, 0, 0, nan, 0, 0, 0, 0}},
		{Cols: 3, Rows: 3, CellSize: 1, HeightScale: 10, Heights: []float32{0, 0, 0, 0, inf, 0, 0, 0, 0}},
	}
	for i, bhm := range badHMs {
		if _, err := world3d.GenerateAutoSplatMap(bhm, []world3d.AutoSplatRule{{LayerIndex: 0}}); !errors.Is(err, world3d.ErrInvalidAutoSplat) {
			t.Fatalf("badHMs[%d]: got err=%v, want ErrInvalidAutoSplat", i, err)
		}
	}
}

func TestGenerateAutoSplatMapFallbackAspectWrapAndBoundaryCurvature(t *testing.T) {
	// 1. All rules evaluate to 0 -> deterministic fallback to layer 0 = 255 (1.0).
	hmFlat := world3d.NewHeightmap(7, 7, 1, 10)
	smFallback, err := world3d.GenerateAutoSplatMap(hmFlat, []world3d.AutoSplatRule{
		{LayerIndex: 0, Name: "grass", UseHeight: true, MinHeight: 100, MaxHeight: 200},
		{LayerIndex: 1, Name: "snow", UseHeight: true, MinHeight: 300, MaxHeight: 400},
	})
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap(fallback): %v", err)
	}
	for y := range 7 {
		for x := range 7 {
			if w0, w1 := smFallback.TexelWeight(0, x, y), smFallback.TexelWeight(1, x, y); w0 != 1 || w1 != 0 {
				t.Fatalf("fallback texel (%d,%d) = (%v, %v), want (1, 0)", x, y, w0, w1)
			}
		}
	}

	// 2. Flat tilted ramp facing +Z (south, azimuth = 0° / 360°):
	//    - Tests aspect wrap-around across 0°/360° (AspectDeg=350 with spread 20 matches 0°).
	//    - Tests zero perimeter curvature artifact along ALL 4 boundaries!
	//    - Tests CellSize scale invariance when CellSize and HeightScale scale proportionally.
	for _, scale := range []float32{1.0, 4.0} {
		const cols, rows = 9, 9
		ramp := world3d.NewHeightmap(cols, rows, scale, 10*scale)
		for r := range rows {
			// Slope descending toward +Z so surface normal points (+Z, +Y) -> azimuth 0°.
			h := float32(rows-1-r) / float32(rows-1)
			for c := range cols {
				ramp.Heights[r*cols+c] = h
			}
		}

		// Aspect wrap-around across 0°/360°.
		smWrap, err := world3d.GenerateAutoSplatMap(ramp, []world3d.AutoSplatRule{
			{LayerIndex: 0, Name: "other", Weight: 0.01},
			{LayerIndex: 1, Name: "south_wrap", Weight: 2.0, AspectDeg: 350, AspectSpreadDeg: 20, AspectFalloff: 5},
		})
		if err != nil {
			t.Fatalf("GenerateAutoSplatMap(wrap scale=%v): %v", scale, err)
		}
		for y := range rows {
			for x := range cols {
				if !(smWrap.TexelWeight(1, x, y) >= 0.95) {
					t.Fatalf("scale=%v aspect wrap texel (%d,%d) south weight = %v, want > 0.95", scale, x, y, smWrap.TexelWeight(1, x, y))
				}
			}
		}

		// Curvature on a flat tilted plane MUST be 0 everywhere including all boundary texels.
		smCurv, err := world3d.GenerateAutoSplatMap(ramp, []world3d.AutoSplatRule{
			{LayerIndex: 0, Name: "flat_plane", Weight: 1.0, UseCurvature: true, MinCurvature: -0.001, MaxCurvature: 0.001},
			{LayerIndex: 1, Name: "convex_artifact", Weight: 10.0, UseCurvature: true, MinCurvature: 0.01, MaxCurvature: 100},
			{LayerIndex: 2, Name: "concave_artifact", Weight: 10.0, UseCurvature: true, MinCurvature: -100, MaxCurvature: -0.01},
		})
		if err != nil {
			t.Fatalf("GenerateAutoSplatMap(boundary curvature scale=%v): %v", scale, err)
		}
		for y := range rows {
			for x := range cols {
				if smCurv.TexelWeight(0, x, y) != 1.0 {
					t.Fatalf("scale=%v boundary curvature artifact at (%d,%d): weights=[%v, %v, %v], want [1, 0, 0]",
						scale, x, y, smCurv.TexelWeight(0, x, y), smCurv.TexelWeight(1, x, y), smCurv.TexelWeight(2, x, y))
				}
			}
		}
	}
}
