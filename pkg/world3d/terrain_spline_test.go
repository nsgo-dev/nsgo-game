package world3d_test

import (
	"errors"
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestStampSplineRoadConformSplatFoliageAndDirtyRect(t *testing.T) {
	// 41x41 terrain spanning [-20, 20] x [-20, 20] with a rolling hill across the middle.
	const cols, rows = 41, 41
	hm := world3d.NewHeightmap(cols, rows, 1.0, 10.0)
	hm.Origin = math3d.Vec3{X: -20, Y: 0, Z: -20}
	for r := range rows {
		wz := hm.Origin.Z + float32(r)
		for c := range cols {
			wx := hm.Origin.X + float32(c)
			// Sloping terrain from Y=2 (west) to Y=8 (east) with a hump in the center.
			h := 0.2 + 0.6*float32(c)/float32(cols-1) + 0.25*float32(math.Exp(-float64(wx*wx+wz*wz)/40.0))
			hm.Heights[r*cols+c] = h
		}
	}
	origHeights := append([]float32(nil), hm.Heights...)

	// 6-layer splat map (testing both splat0 and splat1 layers!).
	splat, err := world3d.GenerateAutoSplatMap(hm, []world3d.AutoSplatRule{
		{LayerIndex: 0, Name: "grass", Weight: 1},
		{LayerIndex: 5, Name: "road", Weight: 0.001, UseHeight: true, MinHeight: 100, MaxHeight: 200},
	})
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap: %v", err)
	}
	hm.Splat = splat

	// Foliage density maps: full density (1.0) everywhere for both "trees" and "grass".
	treesDM := world3d.NewDensityMap(41, 41)
	grassDM := world3d.NewDensityMap(41, 41)
	for y := range 41 {
		for x := range 41 {
			treesDM.Set(x, y, 1.0)
			grassDM.Set(x, y, 1.0)
		}
	}
	hm.FoliageDensity = map[string]*world3d.DensityMap{
		"trees": treesDM,
		"grass": grassDM,
	}

	// Flat elevated road along Z=0 from X=-10 to X=10 at Y=5.0.
	road := math3d.NewLineCurve3D(
		math3d.Vec3{X: -10, Y: 5.0, Z: 0},
		math3d.Vec3{X: 10, Y: 5.0, Z: 0},
	)
	opts := world3d.SplineStampOptions{
		Width:              4.0,
		ShoulderWidth:      3.0,
		HeightMode:         world3d.SplineHeightConform,
		SplatLayer:         5, // road layer in splat1
		ClearFoliage:       true,
		FoliageLayers:      []string{"trees"},
		FoliageClearMargin: 1.0,
	}

	dirty, err := world3d.StampSpline(hm, splat, road, opts)
	if err != nil {
		t.Fatalf("StampSpline: %v", err)
	}
	if !dirty.Valid {
		t.Fatalf("expected valid dirty world rect")
	}

	// 1. Core of roadbed conforms exactly to Y = 5.0.
	for _, x := range []float32{-8, -4, 0, 4, 8} {
		for _, z := range []float32{-1.5, 0, 1.5} {
			y, ok := hm.HeightAt(x, z)
			if !ok || !math3d.ApproxEqual(y, 5.0, 0.05) {
				t.Fatalf("roadbed HeightAt(%v,%v) = %v (ok=%v), want 5.0", x, z, y, ok)
			}
		}
	}

	// 2. Shoulder transitions smoothly between roadbed (|z|=2) and untouched terrain (|z|>=5).
	yEdge, _ := hm.HeightAt(0, 2)
	yMid, _ := hm.HeightAt(0, 3.5)
	yFar, _ := hm.HeightAt(0, 6)
	if !(yMid > yEdge && yMid < yFar) && !(yMid < yEdge && yMid > yFar) {
		t.Fatalf("expected shoulder at z=3.5 (%v) to transition smoothly between roadbed (%v) and terrain (%v)", yMid, yEdge, yFar)
	}

	// 3. Samples outside influence radius remain untouched, and every modified sample lies inside dirty rect.
	for r := range rows {
		wz := hm.Origin.Z + float32(r)
		for c := range cols {
			wx := hm.Origin.X + float32(c)
			idx := r*cols + c
			if hm.Heights[idx] != origHeights[idx] {
				if !(wx >= dirty.MinX-1e-4) || !(wx <= dirty.MaxX+1e-4) || !(wz >= dirty.MinZ-1e-4) || !(wz <= dirty.MaxZ+1e-4) {
					t.Fatalf("modified vertex (%v,%v) lies outside dirty rect %+v", wx, wz, dirty)
				}
			}
		}
	}
	// Far corner must stay untouched.
	if hm.Heights[0] != origHeights[0] {
		t.Fatalf("far corner (-20,-20) unexpectedly modified")
	}

	// 4. Splat layer 5 ("road") painted to 1.0 along core, and all texels sum strictly to 1.0.
	if s, ok := hm.LayerAt(0, 0); !ok || s.Dominant != 5 || !math3d.ApproxEqual(s.Weight(5), 1.0, 1e-4) {
		t.Fatalf("road center LayerAt(0,0) = (%+v, ok=%v), want layer 5 weight 1.0", s, ok)
	}
	if s, ok := hm.LayerAt(0, 14); !ok || s.Dominant != 0 {
		t.Fatalf("off-road LayerAt(0,14) = (%+v, ok=%v), want grass layer 0", s, ok)
	}
	for y := range splat.Height() {
		for x := range splat.Width() {
			var sum float32
			for li := range splat.LayerCount() {
				sum += splat.TexelWeight(li, x, y)
			}
			if !math3d.ApproxEqual(sum, 1.0, 1e-5) {
				t.Fatalf("splat texel (%d,%d) weight sum = %v, want 1.0", x, y, sum)
			}
		}
	}

	// 5. Foliage clearing: "trees" cleared in core (|z| <= 2+1=3), preserved far away; "grass" untouched.
	if d, _ := hm.FoliageDensityAt("trees", 0, 0); d != 0 {
		t.Fatalf("trees density at road center = %v, want 0", d)
	}
	if d, _ := hm.FoliageDensityAt("trees", 0, 2.5); d != 0 {
		t.Fatalf("trees density within FoliageClearMargin = %v, want 0", d)
	}
	if d, _ := hm.FoliageDensityAt("trees", 0, 12); d != 1.0 {
		t.Fatalf("trees density far from road = %v, want 1.0", d)
	}
	if d, _ := hm.FoliageDensityAt("grass", 0, 0); d != 1.0 {
		t.Fatalf("grass density (not in FoliageLayers) = %v, want untouched 1.0", d)
	}
}

func TestStampSplineHeightModesAndClosedCurve(t *testing.T) {
	// Cut-only (riverbed): terrain has a high left half (Y=8) and a low right half (Y=2).
	// Stamping a river at Y=5 with CutOnly lowers left half to 5 and leaves right half at 2!
	hm := world3d.NewHeightmap(21, 21, 1.0, 10.0)
	hm.Origin = math3d.Vec3{X: -10, Y: 0, Z: -10}
	for r := range 21 {
		for c := range 21 {
			if c < 10 {
				hm.Heights[r*21+c] = 0.8 // Y=8
			} else {
				hm.Heights[r*21+c] = 0.2 // Y=2
			}
		}
	}
	river := math3d.NewLineCurve3D(math3d.Vec3{X: -8, Y: 6, Z: 0}, math3d.Vec3{X: 8, Y: 6, Z: 0})
	if _, err := world3d.StampSpline(hm, nil, river, world3d.SplineStampOptions{
		Width:          4,
		ShoulderWidth:  2,
		HeightMode:     world3d.SplineHeightCutOnly,
		VerticalOffset: -1.0, // target Y = 5.0
	}); err != nil {
		t.Fatalf("StampSpline(CutOnly): %v", err)
	}
	if y, _ := hm.HeightAt(-4, 0); !math3d.ApproxEqual(y, 5.0, 0.05) {
		t.Fatalf("CutOnly high side HeightAt(-4,0) = %v, want cut down to 5.0", y)
	}
	if y, _ := hm.HeightAt(4, 0); !math3d.ApproxEqual(y, 2.0, 1e-4) {
		t.Fatalf("CutOnly low side HeightAt(4,0) = %v, want untouched 2.0", y)
	}

	// Fill-only (embankment): raises low right half to Y=5, leaves high left half untouched (if > 5).
	hmFill := world3d.NewHeightmap(21, 21, 1.0, 10.0)
	hmFill.Origin = math3d.Vec3{X: -10, Y: 0, Z: -10}
	for r := range 21 {
		for c := range 21 {
			if c < 10 {
				hmFill.Heights[r*21+c] = 0.8
			} else {
				hmFill.Heights[r*21+c] = 0.2
			}
		}
	}
	if _, err := world3d.StampSpline(hmFill, nil, river, world3d.SplineStampOptions{
		Width:          4,
		ShoulderWidth:  2,
		HeightMode:     world3d.SplineHeightFillOnly,
		VerticalOffset: -1.0, // target Y = 5.0
	}); err != nil {
		t.Fatalf("StampSpline(FillOnly): %v", err)
	}
	if y, _ := hmFill.HeightAt(-4, 0); !math3d.ApproxEqual(y, 8.0, 1e-4) {
		t.Fatalf("FillOnly high side HeightAt(-4,0) = %v, want untouched 8.0", y)
	}
	if y, _ := hmFill.HeightAt(4, 0); !math3d.ApproxEqual(y, 5.0, 0.05) {
		t.Fatalf("FillOnly low side HeightAt(4,0) = %v, want raised to 5.0", y)
	}

	// HeightModeNone: leaves heights untouched while clearing foliage.
	hmNone := world3d.NewHeightmap(11, 11, 1.0, 0) // HeightScale=0 is allowed for HeightModeNone!
	dm := world3d.NewDensityMap(11, 11)
	for y := range 11 {
		for x := range 11 {
			dm.Set(x, y, 0.8)
		}
	}
	hmNone.FoliageDensity = map[string]*world3d.DensityMap{"shrubs": dm}
	trail := math3d.NewLineCurve3D(math3d.Vec3{X: 2, Y: 0, Z: 5}, math3d.Vec3{X: 8, Y: 0, Z: 5})
	dirty, err := world3d.StampSpline(hmNone, nil, trail, world3d.SplineStampOptions{
		Width:        2,
		HeightMode:   world3d.SplineHeightNone,
		ClearFoliage: true,
	})
	if err != nil || !dirty.Valid {
		t.Fatalf("StampSpline(None): dirty=%+v err=%v", dirty, err)
	}
	if d, _ := hmNone.FoliageDensityAt("shrubs", 5, 5); d != 0 {
		t.Fatalf("shrubs density on trail = %v, want 0", d)
	}

	// Closed circular loop (EllipseCurve3D) stamps smoothly around the entire ring.
	hmLoop := world3d.NewHeightmap(25, 25, 1.0, 10.0)
	hmLoop.Origin = math3d.Vec3{X: -12, Y: 0, Z: -12}
	ring := math3d.NewArcCurve3D(math3d.Vec3{Y: 4}, math3d.Vec3UnitX(), math3d.Vec3UnitZ(), 6, 0, float32(2*math.Pi), false)
	if _, err := world3d.StampSpline(hmLoop, nil, ring, world3d.SplineStampOptions{
		Width:         2.5,
		ShoulderWidth: 1.5,
		HeightMode:    world3d.SplineHeightConform,
	}); err != nil {
		t.Fatalf("StampSpline(closed ring): %v", err)
	}
	for _, pt := range [][2]float32{{6, 0}, {-6, 0}, {0, 6}, {0, -6}} {
		if y, _ := hmLoop.HeightAt(pt[0], pt[1]); !math3d.ApproxEqual(y, 4.0, 0.1) {
			t.Fatalf("closed ring HeightAt(%v,%v) = %v, want 4.0", pt[0], pt[1], y)
		}
	}
	if y, _ := hmLoop.HeightAt(0, 0); !math3d.ApproxEqual(y, 0, 1e-4) {
		t.Fatalf("center inside ring HeightAt(0,0) = %v, want untouched 0", y)
	}
}

func TestStampSplineEdgeCasesAndValidationErrors(t *testing.T) {
	hm := world3d.NewHeightmap(11, 11, 1.0, 10.0)
	splat, err := world3d.GenerateAutoSplatMap(hm, []world3d.AutoSplatRule{{LayerIndex: 0, Name: "grass"}, {LayerIndex: 1, Name: "dirt"}})
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap: %v", err)
	}

	// Out-of-bounds curve returns Valid=false and nil error without mutating terrain.
	oobCurve := math3d.NewLineCurve3D(math3d.Vec3{X: 100, Y: 5, Z: 100}, math3d.Vec3{X: 120, Y: 5, Z: 100})
	dirty, err := world3d.StampSpline(hm, splat, oobCurve, world3d.SplineStampOptions{Width: 4, ShoulderWidth: 2, SplatLayer: 1})
	if err != nil || dirty.Valid {
		t.Fatalf("out-of-bounds stamp = (dirty=%+v, err=%v), want (Valid=false, nil)", dirty, err)
	}

	// Degenerate zero-length curve stamps cleanly around its single point.
	ptCurve := math3d.NewLineCurve3D(math3d.Vec3{X: 5, Y: 3, Z: 5}, math3d.Vec3{X: 5, Y: 3, Z: 5})
	dirty, err = world3d.StampSpline(hm, splat, ptCurve, world3d.SplineStampOptions{Width: 2, ShoulderWidth: 1, SplatLayer: 1})
	if err != nil || !dirty.Valid {
		t.Fatalf("zero-length curve stamp = (dirty=%+v, err=%v), want valid", dirty, err)
	}
	if y, _ := hm.HeightAt(5, 5); !math3d.ApproxEqual(y, 3.0, 1e-4) {
		t.Fatalf("zero-length curve HeightAt(5,5) = %v, want 3.0", y)
	}

	// SplatLayer < 0 skips splat painting even when splat != nil.
	hm2 := world3d.NewHeightmap(11, 11, 1.0, 10.0)
	splat2, _ := world3d.GenerateAutoSplatMap(hm2, []world3d.AutoSplatRule{{LayerIndex: 0, Name: "grass"}, {LayerIndex: 1, Name: "dirt"}})
	before0, _ := splat2.SplatImages()
	if _, err := world3d.StampSpline(hm2, splat2, ptCurve, world3d.SplineStampOptions{Width: 2, SplatLayer: -1}); err != nil {
		t.Fatalf("StampSpline(SplatLayer=-1): %v", err)
	}
	after0, _ := splat2.SplatImages()
	for i := range before0.Pix {
		if before0.Pix[i] != after0.Pix[i] {
			t.Fatalf("SplatLayer=-1 unexpectedly modified splat map")
		}
	}

	// Validation errors must wrap ErrInvalidSplineStamp.
	nan := float32(math.NaN())
	nanCurve := math3d.NewLineCurve3D(math3d.Vec3{X: nan, Y: 0, Z: 0}, math3d.Vec3{X: 5, Y: 0, Z: 0})
	validCurve := math3d.NewLineCurve3D(math3d.Vec3{X: 2, Y: 2, Z: 5}, math3d.Vec3{X: 8, Y: 2, Z: 5})

	errCases := []struct {
		name  string
		hm    *world3d.Heightmap
		splat *world3d.TerrainSplatMap
		curve math3d.Curve3D
		opts  world3d.SplineStampOptions
	}{
		{"nil heightmap", nil, splat, validCurve, world3d.SplineStampOptions{Width: 2}},
		{"nil curve", hm, splat, nil, world3d.SplineStampOptions{Width: 2}},
		{"zero width", hm, splat, validCurve, world3d.SplineStampOptions{Width: 0}},
		{"negative width", hm, splat, validCurve, world3d.SplineStampOptions{Width: -2}},
		{"NaN width", hm, splat, validCurve, world3d.SplineStampOptions{Width: nan}},
		{"negative shoulder", hm, splat, validCurve, world3d.SplineStampOptions{Width: 2, ShoulderWidth: -1}},
		{"invalid HeightMode", hm, splat, validCurve, world3d.SplineStampOptions{Width: 2, HeightMode: 99}},
		{"NaN VerticalOffset", hm, splat, validCurve, world3d.SplineStampOptions{Width: 2, VerticalOffset: nan}},
		{"HeightStrength > 1", hm, splat, validCurve, world3d.SplineStampOptions{Width: 2, HeightStrength: 1.5}},
		{"HeightScale == 0 with conform", world3d.NewHeightmap(5, 5, 1, 0), nil, validCurve, world3d.SplineStampOptions{Width: 2}},
		{"out-of-range SplatLayer", hm, splat, validCurve, world3d.SplineStampOptions{Width: 2, SplatLayer: 5}},
		{"SplatStrength > 1", hm, splat, validCurve, world3d.SplineStampOptions{Width: 2, SplatStrength: 1.2}},
		{"negative FoliageClearMargin", hm, splat, validCurve, world3d.SplineStampOptions{Width: 2, FoliageClearMargin: -1}},
		{"FoliageStrength > 1", hm, splat, validCurve, world3d.SplineStampOptions{Width: 2, FoliageStrength: 2}},
		{"negative SampleSpacing", hm, splat, validCurve, world3d.SplineStampOptions{Width: 2, SampleSpacing: -0.5}},
		{"NaN curve point", hm, splat, nanCurve, world3d.SplineStampOptions{Width: 2}},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := world3d.StampSpline(tc.hm, tc.splat, tc.curve, tc.opts); !errors.Is(err, world3d.ErrInvalidSplineStamp) {
				t.Fatalf("got err=%v, want ErrInvalidSplineStamp", err)
			}
		})
	}

	// Mismatched splat0/splat1 dimensions must be rejected with ErrInvalidSplineStamp.
	mismatchedLayers := make([]world3d.TerrainLayerInfo, 6)
	for i := range mismatchedLayers {
		mismatchedLayers[i] = world3d.TerrainLayerInfo{Name: string(rune('a' + i))}
	}
	badSplat, err := world3d.LoadTerrainSplatMap(
		mismatchedLayers,
		image.NewNRGBA(image.Rect(0, 0, 8, 8)),
		image.NewNRGBA(image.Rect(0, 0, 4, 4)),
	)
	if err != nil {
		t.Fatalf("LoadTerrainSplatMap(mismatched): %v", err)
	}
	if _, err := world3d.StampSpline(hm, badSplat, validCurve, world3d.SplineStampOptions{Width: 2, SplatLayer: 5}); !errors.Is(err, world3d.ErrInvalidSplineStamp) {
		t.Fatalf("mismatched splat1 dims err = %v, want ErrInvalidSplineStamp", err)
	}

	// Non-finite Heightmap fields/samples must be rejected with ErrInvalidSplineStamp.
	inf := float32(math.Inf(1))
	for i, bhm := range []*world3d.Heightmap{
		{Cols: 3, Rows: 3, CellSize: inf, HeightScale: 10, Heights: make([]float32, 9)},
		{Cols: 3, Rows: 3, CellSize: 1, HeightScale: 10, Origin: math3d.Vec3{Y: nan}, Heights: make([]float32, 9)},
		{Cols: 3, Rows: 3, CellSize: 1, HeightScale: 10, Heights: []float32{0, 0, 0, 0, nan, 0, 0, 0, 0}},
	} {
		if _, err := world3d.StampSpline(bhm, nil, validCurve, world3d.SplineStampOptions{Width: 2}); !errors.Is(err, world3d.ErrInvalidSplineStamp) {
			t.Fatalf("non-finite hm[%d] err = %v, want ErrInvalidSplineStamp", i, err)
		}
	}
}

func TestStampSplinePartialStrengthSelfIntersectingAndClippedRect(t *testing.T) {
	// 1. Partial SplatStrength=0.5 over multi-layer weights [0.6, 0.4, 0] -> [0.3, 0.2, 0.5] and sum == 1.0.
	hm := world3d.NewHeightmap(11, 11, 1.0, 10.0)
	layers := []world3d.TerrainLayerInfo{{Name: "grass"}, {Name: "rock"}, {Name: "dirt"}}
	rgba := make([]byte, 11*11*4)
	for i := 0; i < len(rgba); i += 4 {
		rgba[i] = 153   // 0.6
		rgba[i+1] = 102 // 0.4
		rgba[i+2] = 0
		rgba[i+3] = 0
	}
	splat, err := world3d.NewTerrainSplatMapFromRGBA(11, 11, layers, rgba, nil)
	if err != nil {
		t.Fatalf("NewTerrainSplatMapFromRGBA: %v", err)
	}
	line := math3d.NewLineCurve3D(math3d.Vec3{X: 2, Y: 0, Z: 5}, math3d.Vec3{X: 8, Y: 0, Z: 5})
	if _, err := world3d.StampSpline(hm, splat, line, world3d.SplineStampOptions{
		Width:         2.0,
		HeightMode:    world3d.SplineHeightNone,
		SplatLayer:    2,
		SplatStrength: 0.5,
	}); err != nil {
		t.Fatalf("StampSpline(partial strength): %v", err)
	}
	w0, w1, w2 := splat.TexelWeight(0, 5, 5), splat.TexelWeight(1, 5, 5), splat.TexelWeight(2, 5, 5)
	if !math3d.ApproxEqual(w0, 0.3, 0.01) || !math3d.ApproxEqual(w1, 0.2, 0.01) || !math3d.ApproxEqual(w2, 0.5, 0.01) {
		t.Fatalf("partial splat weights at (5,5) = [%v, %v, %v], want [0.3, 0.2, 0.5]", w0, w1, w2)
	}
	if !math3d.ApproxEqual(w0+w1+w2, 1.0, 1e-5) {
		t.Fatalf("partial splat weight sum = %v, want 1.0", w0+w1+w2)
	}

	// 2. Self-intersecting X-crossing spline applies HeightStrength=0.5 ONCE at the intersection (no double-blending).
	hmCross := world3d.NewHeightmap(21, 21, 1.0, 10.0)
	cross := math3d.NewCurvePath3D([]math3d.Curve3D{
		math3d.NewLineCurve3D(math3d.Vec3{X: 2, Y: 4, Z: 2}, math3d.Vec3{X: 18, Y: 4, Z: 18}),
		math3d.NewLineCurve3D(math3d.Vec3{X: 18, Y: 4, Z: 18}, math3d.Vec3{X: 18, Y: 4, Z: 2}),
		math3d.NewLineCurve3D(math3d.Vec3{X: 18, Y: 4, Z: 2}, math3d.Vec3{X: 2, Y: 4, Z: 18}),
	}, false)
	if _, err := world3d.StampSpline(hmCross, nil, cross, world3d.SplineStampOptions{
		Width:          3.0,
		ShoulderWidth:  1.0,
		HeightMode:     world3d.SplineHeightConform,
		HeightStrength: 0.5,
	}); err != nil {
		t.Fatalf("StampSpline(self-intersecting): %v", err)
	}
	// At intersection (10, 10), starting from Y=0 toward target Y=4 with strength 0.5 must be 2.0 (NOT 3.0 from double-blending!).
	if y, _ := hmCross.HeightAt(10, 10); !math3d.ApproxEqual(y, 2.0, 0.02) {
		t.Fatalf("self-intersecting center HeightAt(10,10) = %v, want 2.0 (no double-blending)", y)
	}

	// 3. Spline extending far past terrain bounds clips dirty TerrainWorldRect strictly to terrain footprint.
	hmClip := world3d.NewHeightmap(11, 11, 2.0, 10.0) // footprint [0, 20] x [0, 20]
	longRoad := math3d.NewLineCurve3D(math3d.Vec3{X: -50, Y: 3, Z: 10}, math3d.Vec3{X: 80, Y: 3, Z: 10})
	dirty, err := world3d.StampSpline(hmClip, nil, longRoad, world3d.SplineStampOptions{
		Width:         4.0,
		ShoulderWidth: 2.0,
	})
	if err != nil || !dirty.Valid {
		t.Fatalf("StampSpline(extending past bounds): dirty=%+v err=%v", dirty, err)
	}
	if !(dirty.MinX >= 0) || !(dirty.MaxX <= 20) || !(dirty.MinZ >= 0) || !(dirty.MaxZ <= 20) {
		t.Fatalf("dirty rect %+v exceeded terrain bounds [0,20]x[0,20]", dirty)
	}
}
