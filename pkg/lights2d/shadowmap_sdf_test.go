package lights2d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo/core"
)

// TestShadowFilterEnumString verifies String formatting for ShadowFilter values.
func TestShadowFilterEnumString(t *testing.T) {
	if got := lights2d.ShadowFilterNone.String(); got != "none" {
		t.Errorf("ShadowFilterNone.String() = %q, want none", got)
	}
	if got := lights2d.ShadowFilterPCF5.String(); got != "pcf5" {
		t.Errorf("ShadowFilterPCF5.String() = %q, want pcf5", got)
	}
	if got := lights2d.ShadowFilterPCF13.String(); got != "pcf13" {
		t.Errorf("ShadowFilterPCF13.String() = %q, want pcf13", got)
	}
	if got := lights2d.ShadowFilter(99).String(); got != "none" {
		t.Errorf("unknown ShadowFilter.String() = %q, want none", got)
	}
}

// TestPointLightPCF5AndPCF13SmoothPenumbraMonotonic verifies that
// ShadowFilterPCF5 and ShadowFilterPCF13 produce smooth, monotonic penumbra
// gradients without 7-band ghosting on GPU targets and deterministic CPU
// fallback on nsgo_noshader builds.
func TestPointLightPCF5AndPCF13SmoothPenumbraMonotonic(t *testing.T) {
	const W, H = 260, 180
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}
	wall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 110, Y: 90},
		Size:   core.Size{Width: 12, Height: 70},
	})

	_, shaderErr := lights2d.NormalMapShader()
	shadersAvailable := !errors.Is(shaderErr, errors.ErrUnsupported)

	renderWith := func(filter lights2d.ShadowFilter, smooth float32) (*image.RGBA, *core.Drawing) {
		l := lights2d.NewLight(50, 90, 260, core.RGB(0xffffff))
		l.Falloff = 1
		l.CastShadows = true
		l.ShadowFilter = filter
		l.ShadowFilterSmooth = smooth

		sc := &lights2d.Scene{
			Mode:      lights2d.Multiply,
			Ambient:   core.RGB(0x080808),
			Lights:    []*lights2d.Light{l},
			Occluders: []lights2d.Occluder{wall},
		}
		d := core.NewDrawing(nil)
		d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
		sc.Draw(d, bounds)
		return renderSceneOrSkip(t, d, W, H), d
	}

	imgHard, _ := renderWith(lights2d.ShadowFilterNone, 0)
	imgPCF5, dPCF5 := renderWith(lights2d.ShadowFilterPCF5, 1.5)
	imgPCF13, dPCF13 := renderWith(lights2d.ShadowFilterPCF13, 1.5)

	// On GPU builds, PCF5/PCF13 draws into the light buffer via DrawShader.
	if shadersAvailable {
		for name, d := range map[string]*core.Drawing{"PCF5": dPCF5, "PCF13": dPCF13} {
			off := d.Images[len(d.Images)-1].Offscreen
			if off == nil || off.Drawing == nil || !off.Drawing.Shaded() {
				t.Errorf("%s light buffer drawing did not use GPU DrawShader", name)
			}
		}
	}

	// Scan vertically at x=190 across the shadow edge at y=90:
	// y=50 is fully lit, y=130 is deep umbra.
	// Verify smooth monotonic transition (no inversions/ghosting) and that
	// PCF13 produces a wider, smoother penumbra than PCF5, which in turn has
	// more intermediate gray levels than hard shadows.
	scanProfile := func(img *image.RGBA) (distinctMid int, maxJump int, inversions int) {
		litV := int(img.RGBAAt(190, 50).R)
		umbraV := int(img.RGBAAt(190, 130).R)
		if litV <= umbraV+80 {
			t.Fatalf("insufficient contrast along x=190: lit=%d umbra=%d", litV, umbraV)
		}
		seen := map[int]bool{}
		prev := int(img.RGBAAt(190, 60).R)
		for y := 61; y <= 125; y++ {
			cur := int(img.RGBAAt(190, y).R)
			if cur > umbraV+8 && cur < litV-8 {
				seen[cur] = true
			}
			diff := prev - cur
			if diff < -2 {
				inversions++
			}
			if diff > maxJump {
				maxJump = diff
			}
			prev = cur
		}
		return len(seen), maxJump, inversions
	}

	hardMid, hardMaxJump, _ := scanProfile(imgHard)
	pcf5Mid, pcf5MaxJump, pcf5Inv := scanProfile(imgPCF5)
	pcf13Mid, pcf13MaxJump, pcf13Inv := scanProfile(imgPCF13)

	if pcf5Inv > 0 {
		t.Errorf("PCF5 penumbra had %d non-monotonic inversions", pcf5Inv)
	}
	if pcf13Inv > 0 {
		t.Errorf("PCF13 penumbra had %d non-monotonic inversions", pcf13Inv)
	}
	if pcf5Mid < 4 {
		t.Errorf("PCF5 produced only %d distinct intermediate gray values (hard=%d), want >= 4", pcf5Mid, hardMid)
	}
	if pcf13Mid <= pcf5Mid || pcf13Mid < 8 {
		t.Errorf("PCF13 produced %d distinct intermediate gray values (PCF5=%d), want smoother wider penumbra (> PCF5 and >= 8)", pcf13Mid, pcf5Mid)
	}
	if pcf5MaxJump >= hardMaxJump {
		t.Errorf("PCF5 max per-pixel jump = %d vs hard=%d, want smoother slope than hard shadow", pcf5MaxJump, hardMaxJump)
	}
	if pcf13MaxJump >= hardMaxJump/2 {
		t.Errorf("PCF13 max per-pixel jump = %d vs hard=%d, want smooth low-slope gradient", pcf13MaxJump, hardMaxJump)
	}

	// Verify EvaluateAt matches PCF13 monotonic penumbra profile as well.
	lEval := lights2d.NewLight(50, 90, 260, core.RGB(0xffffff))
	lEval.Falloff = 1
	lEval.CastShadows = true
	lEval.ShadowFilter = lights2d.ShadowFilterPCF13
	lEval.ShadowFilterSmooth = 1.5
	scEval := &lights2d.Scene{
		Ambient:   core.RGB(0x080808),
		Lights:    []*lights2d.Light{lEval},
		Occluders: []lights2d.Occluder{wall},
	}
	prevEval, _, _ := scEval.EvaluateAt(190, 60)
	midEvalCount := 0
	litEval, _, _ := scEval.EvaluateAt(190, 50)
	umbraEval, _, _ := scEval.EvaluateAt(190, 130)
	for y := 61; y <= 125; y++ {
		cur, _, _ := scEval.EvaluateAt(190, float32(y))
		if !(cur <= prevEval+0.01) {
			t.Errorf("EvaluateAt PCF13 non-monotonic at y=%d: prev=%.4f cur=%.4f", y, prevEval, cur)
		}
		if cur > umbraEval+0.03 && cur < litEval-0.03 {
			midEvalCount++
		}
		prevEval = cur
	}
	if midEvalCount < 8 {
		t.Errorf("EvaluateAt PCF13 intermediate samples = %d, want >= 8", midEvalCount)
	}
}

// TestPolarShadowMapWrapAroundPiSeam verifies that polar 1D shadow maps and
// PCF5/PCF13 taps wrap seamlessly across the ±pi seam (along -X from light)
// with zero hard seam artifact or discontinuity.
func TestPolarShadowMapWrapAroundPiSeam(t *testing.T) {
	const W, H = 200, 140
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}
	// Light at (150, 70) shining left across the -X (angle = ±pi) axis.
	// Wall centered directly on y=70 at x=100..110 casts a shadow straddling ±pi.
	wall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 100, Y: 58},
		Size:   core.Size{Width: 10, Height: 24},
	})

	for _, filter := range []lights2d.ShadowFilter{lights2d.ShadowFilterPCF5, lights2d.ShadowFilterPCF13} {
		// Case 1: Shadow directly across ±pi seam (symmetric above/below y=70).
		l := lights2d.NewLight(150, 70, 180, core.RGB(0xffffff))
		l.Falloff = 1
		l.CastShadows = true
		l.ShadowFilter = filter
		l.ShadowFilterSmooth = 2.0

		sc := &lights2d.Scene{
			Mode:      lights2d.Multiply,
			Ambient:   core.RGB(0x080808),
			Lights:    []*lights2d.Light{l},
			Occluders: []lights2d.Occluder{wall},
		}
		d := core.NewDrawing(nil)
		d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
		sc.Draw(d, bounds)
		img := renderSceneOrSkip(t, d, W, H)

		// Directly behind wall on the ±pi seam at x=50, y=69 and y=70: both must be dark umbra (no bright seam leak!).
		for _, y := range []int{68, 69, 70, 71, 72} {
			if p := img.RGBAAt(50, y); p.R > 25 {
				t.Errorf("%s behind wall at ±pi seam (50,%d) = %+v, want dark umbra (no seam leak)", filter, y, p)
			}
		}

		// Symmetry across y=70.0: pixel y=70-dy (center 70-dy+0.5) mirrors pixel y=69+dy (center 70+dy-0.5).
		for _, dy := range []int{20, 26, 32, 42} {
			top := int(img.RGBAAt(50, 70-dy).R)
			bot := int(img.RGBAAt(50, 69+dy).R)
			if diff := absInt(top - bot); diff > 4 {
				t.Errorf("%s ±pi symmetry mismatch at dy=%d: top=%d bot=%d (diff=%d)", filter, dy, top, bot, diff)
			}
		}

		// Case 2: Wall top edge placed right ON y=70 so the penumbra itself crosses the ±pi seam!
		edgeWall := lights2d.RectOccluder(core.Bounds{
			Origin: core.Point{X: 100, Y: 70},
			Size:   core.Size{Width: 10, Height: 40},
		})
		scEdge := &lights2d.Scene{
			Mode:      lights2d.Multiply,
			Ambient:   core.RGB(0x080808),
			Lights:    []*lights2d.Light{l},
			Occluders: []lights2d.Occluder{edgeWall},
		}
		dEdge := core.NewDrawing(nil)
		dEdge.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
		scEdge.Draw(dEdge, bounds)
		imgEdge := renderSceneOrSkip(t, dEdge, W, H)

		// Scanning across y=70 from y=55 (lit) to y=85 (shadow) at x=50 must be smooth
		// across y=69->70->71 without any discontinuity or seam jump.
		prev := int(imgEdge.RGBAAt(50, 55).R)
		for y := 56; y <= 85; y++ {
			cur := int(imgEdge.RGBAAt(50, y).R)
			if cur > prev+2 {
				t.Errorf("%s penumbra crossing ±pi seam non-monotonic at y=%d: prev=%d cur=%d", filter, y, prev, cur)
			}
			prev = cur
		}
		// At y=70 (the exact edge on the ±pi seam), visibility should be ~0.5 (strictly between lit and umbra).
		litTop := int(imgEdge.RGBAAt(50, 45).R)
		shadBot := int(imgEdge.RGBAAt(50, 95).R)
		seamMid := int(imgEdge.RGBAAt(50, 70).R)
		if seamMid <= shadBot+15 || seamMid >= litTop-15 {
			t.Errorf("%s penumbra midpoint on ±pi seam = %d, want strictly between umbra=%d and lit=%d", filter, seamMid, shadBot, litTop)
		}
	}
}

// TestDirectionalLight1DShadowMapPCF5AndPCF13 verifies that DirectionalLight
// with ShadowFilterPCF5 / ShadowFilterPCF13 renders smooth penumbras, respects
// MaxDistance and ShadowColor, and allocates ZERO per-directional-light
// offscreen viewport canvases.
func TestDirectionalLight1DShadowMapPCF5AndPCF13(t *testing.T) {
	const W, H = 240, 140
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}
	wall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 60, Y: 50},
		Size:   core.Size{Width: 12, Height: 40},
	})

	for _, filter := range []lights2d.ShadowFilter{lights2d.ShadowFilterPCF5, lights2d.ShadowFilterPCF13} {
		dl := &lights2d.DirectionalLight{
			Angle:              0, // shines east (+X)
			Color:              core.RGB(0xe0ecff),
			Energy:             0.9,
			MaxDistance:        80,
			CastShadows:        true,
			ShadowFilter:       filter,
			ShadowFilterSmooth: 2.0,
		}
		sc := &lights2d.Scene{
			Mode:              lights2d.Multiply,
			Ambient:           core.RGB(0x101018),
			DirectionalLights: []*lights2d.DirectionalLight{dl},
			Occluders:         []lights2d.Occluder{wall},
		}

		d := core.NewDrawing(nil)
		d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
		sc.Draw(d, bounds)

		// Verify ZERO per-directional-light OffscreenCanvas allocations inside the light buffer.
		bufOff := d.Images[len(d.Images)-1].Offscreen
		if bufOff == nil || bufOff.Drawing == nil {
			t.Fatalf("%s: missing Multiply light buffer", filter)
		}
		for i, imgSrc := range bufOff.Drawing.Images {
			if imgSrc.Offscreen != nil {
				t.Errorf("%s: directional light allocated unexpected offscreen canvas at Images[%d]", filter, i)
			}
		}

		img := renderSceneOrSkip(t, d, W, H)
		// Upwind of wall (30, 70): lit.
		pUp := img.RGBAAt(30, 70)
		// Behind wall within MaxDistance (110, 70): shadowed.
		pUmbra := img.RGBAAt(110, 70)
		// Beyond MaxDistance (72 + 80 = 152 -> at x=180, y=70): lit again.
		pFar := img.RGBAAt(180, 70)

		if pUp.B < 180 {
			t.Errorf("%s upwind pixel = %+v, want bright lit", filter, pUp)
		}
		if pUmbra.B > 55 {
			t.Errorf("%s umbra pixel = %+v, want dark shadow", filter, pUmbra)
		}
		if pFar.B < 180 {
			t.Errorf("%s beyond MaxDistance pixel = %+v, want lit again", filter, pFar)
		}

		// Scan across top shadow boundary y=50 at x=110 from y=35 (lit) to y=65 (umbra).
		midVals := 0
		prev := int(img.RGBAAt(110, 35).B)
		for y := 36; y <= 65; y++ {
			cur := int(img.RGBAAt(110, y).B)
			if cur > prev+2 {
				t.Errorf("%s directional penumbra non-monotonic at y=%d: prev=%d cur=%d", filter, y, prev, cur)
			}
			if cur > int(pUmbra.B)+12 && cur < int(pUp.B)-12 {
				midVals++
			}
			prev = cur
		}
		if midVals < 3 {
			t.Errorf("%s directional penumbra had only %d intermediate pixels, want >= 3", filter, midVals)
		}
	}

	// Verify ShadowFilterSmooth / NaN / Inf / <= 0 guards on both Light and DirectionalLight.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, badSmooth := range []float32{-5, 0, nan, inf} {
		l := lights2d.NewLight(40, 70, 120, core.RGB(0xffffff))
		l.CastShadows = true
		l.ShadowFilter = lights2d.ShadowFilterPCF5
		l.ShadowFilterSmooth = badSmooth
		dl := &lights2d.DirectionalLight{
			Angle:              0,
			Color:              core.RGB(0xffffff),
			Energy:             0.5,
			CastShadows:        true,
			ShadowFilter:       lights2d.ShadowFilterPCF13,
			ShadowFilterSmooth: badSmooth,
		}
		sc := &lights2d.Scene{
			Mode:              lights2d.Multiply,
			Ambient:           core.RGB(0x101010),
			Lights:            []*lights2d.Light{l},
			DirectionalLights: []*lights2d.DirectionalLight{dl},
			Occluders:         []lights2d.Occluder{wall},
		}
		r, g, b := sc.EvaluateAt(100, 70)
		if math.IsNaN(float64(r)) || math.IsNaN(float64(g)) || math.IsNaN(float64(b)) {
			t.Fatalf("EvaluateAt with ShadowFilterSmooth=%v produced NaN", badSmooth)
		}
		d := core.NewDrawing(nil)
		sc.Draw(d, bounds)
		_ = renderSceneOrSkip(t, d, W, H)
	}
}

// TestPointLightOccluderOnCenterAndZeroOccluders guards degenerate shadow-map
// geometry: zero occluders and occluders placed directly on the light center.
func TestPointLightOccluderOnCenterAndZeroOccluders(t *testing.T) {
	const W, H = 120, 120
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}

	// Occluder edge passing directly through light center (60, 60).
	onCenterWall := lights2d.SegmentOccluder(lights2d.Segment{
		A: core.Point{X: 40, Y: 60},
		B: core.Point{X: 80, Y: 60},
	})
	l := lights2d.NewLight(60, 60, 80, core.RGB(0xffffff))
	l.CastShadows = true
	l.ShadowFilter = lights2d.ShadowFilterPCF5

	sc := &lights2d.Scene{
		Mode:      lights2d.Multiply,
		Ambient:   core.RGB(0x101010),
		Lights:    []*lights2d.Light{l},
		Occluders: []lights2d.Occluder{onCenterWall},
	}
	r, g, b := sc.EvaluateAt(60, 40)
	if math.IsNaN(float64(r)) || math.IsNaN(float64(g)) || math.IsNaN(float64(b)) || !(r > 0.1) {
		t.Fatalf("occluder on light center produced bad lighting at (60,40): (%v,%v,%v)", r, g, b)
	}
	d := core.NewDrawing(nil)
	d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	sc.Draw(d, bounds)
	img := renderSceneOrSkip(t, d, W, H)
	if p := img.RGBAAt(60, 40); p.R < 80 {
		t.Errorf("occluder on light center rendered dark pixel at (60,40) = %+v", p)
	}

	// Zero occluders with PCF13 must still light cleanly.
	sc.Occluders = nil
	d2 := core.NewDrawing(nil)
	d2.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	sc.Draw(d2, bounds)
	img2 := renderSceneOrSkip(t, d2, W, H)
	if p := img2.RGBAAt(60, 40); p.R < 80 {
		t.Errorf("zero occluders rendered dark pixel at (60,40) = %+v", p)
	}
}

// TestNormalSpriteGPUShadowedMatchesCPU verifies that NormalSprite.Draw stays
// on the GPU Kage path when shadow-casting lights and occluders are active,
// and that rendered GPU pixels match CPU ShadeNormalMapWithOccluders within
// tight tolerance across unshadowed, shadowed, and PCF5/PCF13 penumbra regions.
func TestNormalSpriteGPUShadowedMatchesCPU(t *testing.T) {
	_, shaderErr := lights2d.NormalMapShader()
	shadersAvailable := !errors.Is(shaderErr, errors.ErrUnsupported)

	const W, H = 128, 96
	diffuse, normalMap := makeHemisphereSprite(48)

	// Wall blocks the bottom half of the sprite (y >= 48) from the left point light at (12, 48).
	wall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 34, Y: 48},
		Size:   core.Size{Width: 6, Height: 40},
	})

	cases := []struct {
		name      string
		filter    lights2d.ShadowFilter
		smooth    float32
		dirShadow bool
	}{
		{"hard_point_shadow", lights2d.ShadowFilterNone, 0, false},
		{"pcf5_point_shadow", lights2d.ShadowFilterPCF5, 1.5, false},
		{"pcf13_point_shadow", lights2d.ShadowFilterPCF13, 1.5, false},
		{"pcf5_point_and_dir_shadow", lights2d.ShadowFilterPCF5, 1.5, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ptLight := lights2d.NewLight(12, 48, 160, core.RGB(0xffc888))
			ptLight.Intensity = 1.1
			ptLight.Height = 28
			ptLight.CastShadows = true
			ptLight.ShadowFilter = tc.filter
			ptLight.ShadowFilterSmooth = tc.smooth

			sc := &lights2d.Scene{
				Ambient:   core.RGB(0x181c28),
				Lights:    []*lights2d.Light{ptLight},
				Occluders: []lights2d.Occluder{wall},
			}
			if tc.dirShadow {
				sc.DirectionalLights = []*lights2d.DirectionalLight{
					{
						Angle:              0,
						Color:              core.RGB(0x6699ff),
						Energy:             0.55,
						Height:             0.6,
						MaxDistance:        90,
						CastShadows:        true,
						ShadowFilter:       tc.filter,
						ShadowFilterSmooth: tc.smooth,
					},
				}
			}

			nsGPU := lights2d.NewNormalSprite(diffuse, normalMap)
			nsGPU.X, nsGPU.Y = 48, 24

			nsCPU := lights2d.NewNormalSprite(diffuse, normalMap)
			nsCPU.X, nsCPU.Y = 48, 24
			nsCPU.PreferCPU = true

			dGPU := core.NewDrawing(nil)
			dGPU.SetFillColor(core.RGB(0x000000)).FillRect(0, 0, W, H)
			nsGPU.Draw(dGPU, sc)
			if shadersAvailable && !dGPU.Shaded() {
				t.Fatalf("%s: NormalSprite.Draw fell back to CPU instead of running GPU Kage shader", tc.name)
			}
			if !shadersAvailable && dGPU.Shaded() {
				t.Fatalf("%s: NormalSprite.Draw unexpectedly recorded shader op on nsgo_noshader", tc.name)
			}

			dCPU := core.NewDrawing(nil)
			dCPU.SetFillColor(core.RGB(0x000000)).FillRect(0, 0, W, H)
			nsCPU.Draw(dCPU, sc)

			imgGPU := renderSceneOrSkip(t, dGPU, W, H)
			imgCPU := renderSceneOrSkip(t, dCPU, W, H)

			// Verify unshadowed upper-left pixel facing the light (x=58, y=38) is
			// significantly brighter than shadowed lower-left pixel (x=58, y=58).
			litGPU := imgGPU.RGBAAt(58, 38)
			shadGPU := imgGPU.RGBAAt(58, 58)
			if int(litGPU.R) <= int(shadGPU.R)+30 {
				t.Errorf("%s: GPU shadowed NormalSprite lacks shadow contrast: lit=%+v shad=%+v", tc.name, litGPU, shadGPU)
			}

			// Compare GPU vs CPU across all opaque sprite pixels.
			// Away from the single-pixel hard edge, GPU and CPU must match tightly.
			var sumAbsErr, count, interiorMaxErr int
			for sy := range 48 {
				for sx := range 48 {
					if diffuse.NRGBAAt(sx, sy).A < 250 {
						continue
					}
					wx, wy := 48+sx, 24+sy
					pg := imgGPU.RGBAAt(wx, wy)
					pc := imgCPU.RGBAAt(wx, wy)
					dr := absInt(int(pg.R) - int(pc.R))
					dg := absInt(int(pg.G) - int(pc.G))
					db := absInt(int(pg.B) - int(pc.B))
					m := max(dr, max(dg, db))
					sumAbsErr += m
					count++
					// Interior points away from the hard wall boundary at wy=48.
					if absInt(wy-48) >= 4 && m > interiorMaxErr {
						interiorMaxErr = m
					}
				}
			}
			meanErr := float64(sumAbsErr) / float64(max(1, count))
			if !(meanErr <= 4.0) {
				t.Errorf("%s: GPU vs CPU mean channel error = %.2f (> 4.0/255)", tc.name, meanErr)
			}
			if interiorMaxErr > 6 {
				t.Errorf("%s: GPU vs CPU interior max channel error = %d (> 6/255)", tc.name, interiorMaxErr)
			}

			// Also cross-check against ShadeNormalMapWithOccluders directly for point-only cases.
			if !tc.dirShadow {
				ref := lights2d.ShadeNormalMapWithOccluders(diffuse, normalMap, 48, 24, sc.Ambient, sc.Lights, nsGPU.LightZ, sc.Occluders)
				refLit := ref.NRGBAAt(10, 14)  // world (58, 38)
				refShad := ref.NRGBAAt(10, 34) // world (58, 58)
				if diff := absInt(int(litGPU.R) - int(refLit.R)); diff > 4 {
					t.Errorf("%s: GPU lit pixel R=%d vs ShadeNormalMapWithOccluders R=%d", tc.name, litGPU.R, refLit.R)
				}
				if diff := absInt(int(shadGPU.R) - int(refShad.R)); diff > 4 {
					t.Errorf("%s: GPU shadowed pixel R=%d vs ShadeNormalMapWithOccluders R=%d", tc.name, shadGPU.R, refShad.R)
				}
			}
		})
	}
}

// TestBuildOccluderSDFAccuracyAndShaderDecode verifies exact signed distances
// for closed rect, polygon, circle-polygon, and open segment occluders,
// SampleSDF bilinear accuracy, ImageSource 16-bit RG8 decode round-trip inside
// a custom Kage shader, and all edge-case guards.
func TestBuildOccluderSDFAccuracyAndShaderDecode(t *testing.T) {
	bounds := core.Bounds{
		Origin: core.Point{X: 0, Y: 0},
		Size:   core.Size{Width: 200, Height: 100},
	}

	// Closed rectangle [20..60] x [30..70] (center (40,50), half-size 20).
	rect := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 20, Y: 30},
		Size:   core.Size{Width: 40, Height: 40},
	})
	// Approximate circle polygon centered at (120, 50), radius 15 (32 sides).
	circlePts := make([]core.Point, 32)
	for i := range 32 {
		ang := float64(i) * (2 * math.Pi / 32)
		circlePts[i] = core.Point{
			X: core.Points(120 + 15*math.Cos(ang)),
			Y: core.Points(50 + 15*math.Sin(ang)),
		}
	}
	circle := lights2d.PolygonOccluder(circlePts...)
	// Open horizontal segment at y=20, x=150..180 (must always produce unsigned >= 0 distance).
	seg := lights2d.SegmentOccluder(lights2d.Segment{
		A: core.Point{X: 150, Y: 20},
		B: core.Point{X: 180, Y: 20},
	})

	sc := &lights2d.Scene{
		Occluders: []lights2d.Occluder{rect, circle, seg},
	}

	sdf := sc.BuildOccluderSDF(bounds, 200)
	if sdf == nil {
		t.Fatal("BuildOccluderSDF returned nil")
	}
	if sdf.Width() != 200 || sdf.Height() != 100 {
		t.Fatalf("SDF dims = %dx%d, want 200x100", sdf.Width(), sdf.Height())
	}
	if sdf.Bounds() != bounds {
		t.Fatalf("SDF bounds = %+v, want %+v", sdf.Bounds(), bounds)
	}
	wantMaxDist := float32(math.Hypot(200, 100))
	if !(math.Abs(float64(sdf.MaxDist()-wantMaxDist)) <= 1e-3) {
		t.Fatalf("SDF MaxDist = %v, want %v", sdf.MaxDist(), wantMaxDist)
	}

	// 1. Inside closed rect center (40, 50): exact signed distance is -20.
	if d := sdf.SampleSDF(40, 50); !(math.Abs(float64(d)-(-20)) <= 0.75) {
		t.Errorf("SampleSDF(rect center 40,50) = %.3f, want ~ -20", d)
	}
	// 2. On rect edge (20, 50): ~0.
	if d := sdf.SampleSDF(20, 50); !(math.Abs(float64(d)) <= 0.75) {
		t.Errorf("SampleSDF(rect edge 20,50) = %.3f, want ~ 0", d)
	}
	// 3. Outside rect at (10, 50): +10.
	if d := sdf.SampleSDF(10, 50); !(math.Abs(float64(d)-10) <= 0.75) {
		t.Errorf("SampleSDF(outside rect 10,50) = %.3f, want ~ +10", d)
	}
	// 4. Inside circle center (120, 50): ~ -15.
	if d := sdf.SampleSDF(120, 50); !(math.Abs(float64(d)-(-15)) <= 0.9) {
		t.Errorf("SampleSDF(circle center 120,50) = %.3f, want ~ -15", d)
	}
	// 5. On circle boundary (135, 50): ~ 0.
	if d := sdf.SampleSDF(135, 50); !(math.Abs(float64(d)) <= 0.9) {
		t.Errorf("SampleSDF(circle edge 135,50) = %.3f, want ~ 0", d)
	}
	// 6. Near open segment (165, 20): must be non-negative (~0 on segment, +5 at y=25).
	if d := sdf.SampleSDF(165, 20); !(d >= -1e-4) || !(d <= 0.75) {
		t.Errorf("SampleSDF(open segment 165,20) = %.3f, want in [0, 0.75]", d)
	}
	if d := sdf.SampleSDF(165, 25); !(math.Abs(float64(d)-5) <= 0.75) {
		t.Errorf("SampleSDF(near open segment 165,25) = %.3f, want ~ +5", d)
	}

	// 7. ImageSource pixel round-trip & premultiplied-alpha safety (A == 255 everywhere).
	src := sdf.ImageSource()
	if src.Empty() || src.Pixels == nil {
		t.Fatal("OccluderSDF.ImageSource returned empty/nil Pixels")
	}
	if src.Size.Width != 200 || src.Size.Height != 100 {
		t.Fatalf("ImageSource.Size = %+v, want 200x100", src.Size)
	}
	pix := src.Pixels
	// Check texel (40, 50) -> world (40.5, 50.5) inside rect (~ -19.5).
	cIn := pix.RGBAAt(40, 50)
	if cIn.A != 255 {
		t.Fatalf("SDF texel A = %d, want 255 (premultiplied-safe)", cIn.A)
	}
	normIn := float64(uint16(cIn.R)<<8|uint16(cIn.G)) / 65535.0
	decIn := (normIn*2.0 - 1.0) * float64(sdf.MaxDist())
	if !(math.Abs(decIn-(-19.5)) <= 0.6) {
		t.Errorf("16-bit RG8 decoded inside rect = %.3f, want ~ -19.5", decIn)
	}
	// Check texel (10, 50) -> world (10.5, 50.5) outside rect (~ +9.5).
	cOut := pix.RGBAAt(10, 50)
	normOut := float64(uint16(cOut.R)<<8|uint16(cOut.G)) / 65535.0
	decOut := (normOut*2.0 - 1.0) * float64(sdf.MaxDist())
	if !(math.Abs(decOut-9.5) <= 0.6) {
		t.Errorf("16-bit RG8 decoded outside rect = %.3f, want ~ +9.5", decOut)
	}

	// 8. Verify ImageSource is directly usable in a custom Kage shader when shaders are enabled.
	customProg, err := core.CompileShader(`package main

var MaxDist float

func Fragment(dst vec4, pos vec2) vec4 {
	tex := image0At(pos)
	norm := (tex.r*65280.0 + tex.g*255.0) / 65535.0
	dist := (norm*2.0 - 1.0) * MaxDist
	if dist < 0.0 {
		return vec4(1.0, 0.0, 0.0, 1.0)
	}
	return vec4(0.0, 1.0, 0.0, 1.0)
}
`)
	if !errors.Is(err, errors.ErrUnsupported) {
		if err != nil {
			t.Fatalf("CompileShader custom SDF consumer: %v", err)
		}
		d := core.NewDrawing(nil)
		d.DrawShader(customProg.Paint(core.Uniforms{"MaxDist": sdf.MaxDist()}, src), 0, 0, 200, 100)
		img := renderSceneOrSkip(t, d, 200, 100)
		if p := img.RGBAAt(40, 50); p.R < 220 || p.G > 20 {
			t.Errorf("custom SDF shader inside rect = %+v, want red (dist < 0)", p)
		}
		if p := img.RGBAAt(10, 50); p.G < 220 || p.R > 20 {
			t.Errorf("custom SDF shader outside rect = %+v, want green (dist > 0)", p)
		}
	}

	// 9. Out-of-bounds SampleSDF queries stay finite and monotonic outside bounds.
	outNear := sdf.SampleSDF(-5, 50)
	outFar := sdf.SampleSDF(-25, 50)
	if !(outNear > 0) || !(outFar > outNear+15) {
		t.Errorf("out-of-bounds SampleSDF not monotonically increasing: near=%.2f far=%.2f", outNear, outFar)
	}
}

// TestBuildOccluderSDFEdgeGuards verifies nil, NaN/Inf, zero/negative bounds,
// OOM resolution cap, empty occluders, and degenerate/self-intersecting polygons.
func TestBuildOccluderSDFEdgeGuards(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	validBounds := core.Bounds{Size: core.Size{Width: 100, Height: 100}}

	// Nil scene and nil OccluderSDF safety.
	var nilScene *lights2d.Scene
	if sdf := nilScene.BuildOccluderSDF(validBounds, 64); sdf != nil {
		t.Fatalf("nil Scene.BuildOccluderSDF = %v, want nil", sdf)
	}
	var nilSDF *lights2d.OccluderSDF
	if !nilSDF.ImageSource().Empty() || nilSDF.Width() != 0 || nilSDF.Height() != 0 || nilSDF.MaxDist() != 0 || nilSDF.SampleSDF(10, 10) != 0 {
		t.Fatal("nil OccluderSDF accessors returned non-zero values")
	}

	sc := &lights2d.Scene{}
	// Invalid resolution / bounds.
	for _, tc := range []struct {
		name   string
		bounds core.Bounds
		res    int
	}{
		{"zero_res", validBounds, 0},
		{"neg_res", validBounds, -32},
		{"zero_bounds", core.Bounds{}, 64},
		{"neg_width", core.Bounds{Size: core.Size{Width: -10, Height: 50}}, 64},
		{"nan_origin", core.Bounds{Origin: core.Point{X: core.Points(nan)}, Size: core.Size{Width: 50, Height: 50}}, 64},
		{"inf_size", core.Bounds{Size: core.Size{Width: core.Points(inf), Height: 50}}, 64},
	} {
		if sdf := sc.BuildOccluderSDF(tc.bounds, tc.res); sdf != nil {
			t.Errorf("%s: BuildOccluderSDF = %v, want nil", tc.name, sdf)
		}
	}

	// Empty occluders returns a valid positive SDF equal to MaxDist.
	emptySDF := sc.BuildOccluderSDF(validBounds, 32)
	if emptySDF == nil {
		t.Fatal("empty occluders BuildOccluderSDF returned nil")
	}
	if d := emptySDF.SampleSDF(50, 50); !(math.Abs(float64(d-emptySDF.MaxDist())) <= 1e-3) {
		t.Errorf("empty SDF SampleSDF = %v, want MaxDist %v", d, emptySDF.MaxDist())
	}
	// NaN/Inf SampleSDF queries return 0 safely.
	if d := emptySDF.SampleSDF(nan, 50); d != 0 {
		t.Errorf("SampleSDF(NaN) = %v, want 0", d)
	}
	if d := emptySDF.SampleSDF(50, inf); d != 0 {
		t.Errorf("SampleSDF(Inf) = %v, want 0", d)
	}

	// OOM cap: huge resolution clamps cleanly to MaxOccluderSDFResolution.
	capped := sc.BuildOccluderSDF(core.Bounds{Size: core.Size{Width: 100, Height: 1}}, 1_000_000)
	if capped == nil || capped.Width() != lights2d.MaxOccluderSDFResolution {
		t.Fatalf("huge resolution not capped: sdf=%v", capped)
	}

	// Degenerate (collinear, NaN vertex) + self-intersecting bowtie polygon must not panic or NaN.
	sc.Occluders = []lights2d.Occluder{
		// Collinear degenerate polygon.
		lights2d.PolygonOccluder(core.Point{X: 10, Y: 10}, core.Point{X: 20, Y: 10}, core.Point{X: 30, Y: 10}),
		// Polygon with a NaN vertex.
		lights2d.PolygonOccluder(core.Point{X: core.Points(nan), Y: 0}, core.Point{X: 5, Y: 5}, core.Point{X: 15, Y: 5}),
		// Self-intersecting bowtie polygon in [40..80] x [40..80].
		lights2d.PolygonOccluder(
			core.Point{X: 40, Y: 40},
			core.Point{X: 80, Y: 80},
			core.Point{X: 80, Y: 40},
			core.Point{X: 40, Y: 80},
		),
	}
	degSDF := sc.BuildOccluderSDF(validBounds, 64)
	if degSDF == nil {
		t.Fatal("degenerate/bowtie BuildOccluderSDF returned nil")
	}
	for _, pt := range [][2]float32{{20, 10}, {45, 60}, {60, 60}, {95, 95}} {
		d := degSDF.SampleSDF(pt[0], pt[1])
		if math.IsNaN(float64(d)) || math.IsInf(float64(d), 0) {
			t.Errorf("SampleSDF(%v,%v) = %v, want finite", pt[0], pt[1], d)
		}
	}
	// Left lobe of bowtie (45, 60) is inside the bowtie -> negative signed distance.
	if d := degSDF.SampleSDF(45, 60); !(d < 0) {
		t.Errorf("bowtie interior (45,60) = %.3f, want negative", d)
	}
}

// TestShadowFilterBlendModesShadowColorAndOverlay verifies PCF5/PCF13 with
// ShadowColor tinting, BlendSubtract, spotlight cones, Overlay mode, and
// non-zero bounds.Origin.
func TestShadowFilterBlendModesShadowColorAndOverlay(t *testing.T) {
	const W, H = 200, 140
	// Non-zero bounds origin to verify RectOrigin alignment in GPU and CPU paths.
	bounds := core.Bounds{
		Origin: core.Point{X: 20, Y: 10},
		Size:   core.Size{Width: W, Height: H},
	}
	wall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 110, Y: 55},
		Size:   core.Size{Width: 10, Height: 50},
	})

	// 1. Point light with PCF5 + ShadowColor purple tint in Multiply mode.
	torch := lights2d.NewLight(70, 80, 150, core.RGB(0xffe090))
	torch.Falloff = 1
	torch.CastShadows = true
	torch.ShadowFilter = lights2d.ShadowFilterPCF5
	torch.ShadowFilterSmooth = 1.5
	torch.ShadowColor = core.RGBA(0x5020d0, 0.85)

	sc := &lights2d.Scene{
		Mode:      lights2d.Multiply,
		Ambient:   core.RGB(0x101010),
		Lights:    []*lights2d.Light{torch},
		Occluders: []lights2d.Occluder{wall},
	}
	d := core.NewDrawing(nil)
	d.Translate(-20, -10)
	d.SetFillColor(core.RGB(0xffffff)).FillRect(20, 10, W, H)
	sc.Draw(d, bounds)
	img := renderSceneOrSkip(t, d, W, H)
	// World (150, 80) -> pixel (130, 70) behind wall: purple shadow tint (B > G+25).
	if p := img.RGBAAt(130, 70); p.B <= p.G+25 {
		t.Errorf("PCF5 colored shadow pixel = %+v, want purple tint (B > G+25)", p)
	}
	// World (90, 80) -> pixel (70, 70) in front of wall: warm yellow lit (R > B+20).
	if p := img.RGBAAt(70, 70); p.R <= p.B+20 {
		t.Errorf("PCF5 lit pixel = %+v, want warm lit color (R > B+20)", p)
	}

	// 2. DirectionalLight with PCF5 + ShadowColor in Overlay mode.
	dl := &lights2d.DirectionalLight{
		Angle:              0,
		Color:              core.RGB(0xffdd88),
		Energy:             0.7,
		MaxDistance:        80,
		CastShadows:        true,
		ShadowFilter:       lights2d.ShadowFilterPCF5,
		ShadowFilterSmooth: 2.0,
		ShadowColor:        core.RGBA(0x2040d0, 0.7),
	}
	ovScene := &lights2d.Scene{
		Mode:              lights2d.Overlay,
		Ambient:           core.RGBA(0x080810, 0.6),
		DirectionalLights: []*lights2d.DirectionalLight{dl},
		Occluders:         []lights2d.Occluder{wall},
	}
	dOv := core.NewDrawing(nil)
	dOv.Translate(-20, -10)
	dOv.SetFillColor(core.RGB(0x606060)).FillRect(20, 10, W, H)
	ovScene.Draw(dOv, bounds)
	imgOv := renderSceneOrSkip(t, dOv, W, H)
	pUp := imgOv.RGBAAt(50, 70)    // world (70, 80): lit warm
	pShad := imgOv.RGBAAt(130, 70) // world (150, 80): blue shadow tint
	if pUp.R <= pShad.R+25 || pShad.B <= pShad.G+15 {
		t.Errorf("Overlay directional PCF5+ShadowColor: lit=%+v shad=%+v", pUp, pShad)
	}

	// 3. Spotlight + BlendSubtract with PCF5.
	subSpot := lights2d.NewLight(70, 80, 140, core.RGB(0xffffff))
	subSpot.Blend = lights2d.BlendSubtract
	subSpot.Intensity = 0.75
	subSpot.ConeAngle = 0
	subSpot.ConeSpread = math.Pi / 2
	subSpot.CastShadows = true
	subSpot.ShadowFilter = lights2d.ShadowFilterPCF5

	subSc := &lights2d.Scene{
		Mode:      lights2d.Multiply,
		Ambient:   core.RGB(0xc0c0c0),
		Lights:    []*lights2d.Light{subSpot},
		Occluders: []lights2d.Occluder{wall},
	}
	dSub := core.NewDrawing(nil)
	dSub.Translate(-20, -10)
	dSub.SetFillColor(core.RGB(0xffffff)).FillRect(20, 10, W, H)
	subSc.Draw(dSub, bounds)
	imgSub := renderSceneOrSkip(t, dSub, W, H)
	pSubFront := imgSub.RGBAAt(70, 70)   // world (90, 80): inside cone in front of wall -> darkened
	pSubBehind := imgSub.RGBAAt(130, 70) // world (150, 80): behind wall -> still bright ambient
	if int(pSubFront.R) >= int(pSubBehind.R)-40 {
		t.Errorf("BlendSubtract spotlight PCF5: front=%+v behind=%+v, want front darker than shadowed behind", pSubFront, pSubBehind)
	}
}

// TestDirectionalDownwindOccludersAndLargeWorldEvaluateAt verifies:
//  1. Offscreen downwind occluders never falsely shadow sunlit in-bounds pixels
//     when MaxDistance > 0 (clipDownwind = true).
//  2. EvaluateAtMask on a 10000x10000 world keeps full perpendicular resolution
//     around the query point so thin walls still cast accurate shadows.
func TestDirectionalDownwindOccludersAndLargeWorldEvaluateAt(t *testing.T) {
	const W, H = 200, 120
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}

	// Upwind wall at x=40..50, y=40..80 with MaxDistance=60 -> shadows [40..110].
	// Offscreen downwind wall at x=600..620, y=40..80 must NOT extend the in-bounds
	// shadow to x=150 or inflate bias!
	upwindWall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 40, Y: 40},
		Size:   core.Size{Width: 10, Height: 40},
	})
	farDownwindWall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 600, Y: 40},
		Size:   core.Size{Width: 20, Height: 40},
	})
	dl := &lights2d.DirectionalLight{
		Angle:              0, // shines +X
		Color:              core.RGB(0xffffff),
		Energy:             0.9,
		MaxDistance:        60,
		CastShadows:        true,
		ShadowFilter:       lights2d.ShadowFilterPCF5,
		ShadowFilterSmooth: 1.5,
	}
	sc := &lights2d.Scene{
		Mode:              lights2d.Multiply,
		Ambient:           core.RGB(0x101010),
		DirectionalLights: []*lights2d.DirectionalLight{dl},
		Occluders:         []lights2d.Occluder{upwindWall, farDownwindWall},
	}

	d := core.NewDrawing(nil)
	d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	sc.Draw(d, bounds)
	img := renderSceneOrSkip(t, d, W, H)

	// Upwind of upwindWall (20, 60): lit.
	if p := img.RGBAAt(20, 60); p.R < 180 {
		t.Errorf("upwind pixel = %+v, want bright lit", p)
	}
	// Behind upwindWall within MaxDistance (80, 60): shadowed.
	if p := img.RGBAAt(80, 60); p.R > 45 {
		t.Errorf("in-shadow pixel = %+v, want dark shadow", p)
	}
	// Beyond upwindWall MaxDistance (50+60=110 -> x=150, y=60): MUST be sunlit
	// despite farDownwindWall at x=600!
	if p := img.RGBAAt(150, 60); p.R < 180 {
		t.Errorf("sunlit pixel with offscreen downwind occluder = %+v, want bright lit (clipDownwind bug)", p)
	}

	// Large 10000x10000 world: thin 4px tall wall at (500, 500) + distant walls at
	// (9800, 9800) and (-5000, -5000). EvaluateAtMask must retain crisp local
	// perpendicular resolution without collapsing to distant occluder span.
	thinWall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 500, Y: 498},
		Size:   core.Size{Width: 6, Height: 4},
	})
	distantA := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 9800, Y: 9800},
		Size:   core.Size{Width: 50, Height: 50},
	})
	distantB := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: -5000, Y: -5000},
		Size:   core.Size{Width: 50, Height: 50},
	})
	largeScene := &lights2d.Scene{
		Ambient: core.RGB(0x080808),
		DirectionalLights: []*lights2d.DirectionalLight{
			{
				Angle:              0,
				Color:              core.RGB(0xffffff),
				Energy:             0.9,
				CastShadows:        true,
				ShadowFilter:       lights2d.ShadowFilterPCF5,
				ShadowFilterSmooth: 0.5,
			},
		},
		Occluders: []lights2d.Occluder{thinWall, distantA, distantB},
	}
	rShad, _, _ := largeScene.EvaluateAt(530, 500)
	rLit, _, _ := largeScene.EvaluateAt(530, 512)
	if !(rShad <= 0.25) {
		t.Errorf("10000x10000 world behind thin 4px wall EvaluateAt = %.3f, want dark shadow (<= 0.25)", rShad)
	}
	if !(rLit >= 0.85) {
		t.Errorf("10000x10000 world beside thin 4px wall EvaluateAt = %.3f, want full lit (>= 0.85)", rLit)
	}
}

// TestNormalSpriteDoubleDrawImmutableShadowAtlas verifies that drawing the same
// NormalSprite twice into one core.Drawing at different positions (or after
// moving occluders) allocates fresh immutable shadow atlases on cache miss and
// never mutates draw 1's backing pixels in place.
func TestNormalSpriteDoubleDrawImmutableShadowAtlas(t *testing.T) {
	const W, H = 160, 80
	diffuse, normalMap := makeHemisphereSprite(32)
	ns := lights2d.NewNormalSprite(diffuse, normalMap)

	// Wall sits at x=60..66. Light is on the left at (12, 36).
	wall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 60, Y: 10},
		Size:   core.Size{Width: 6, Height: 60},
	})
	light := lights2d.NewLight(12, 36, 150, core.RGB(0xffffff))
	light.Height = 24
	light.CastShadows = true
	light.ShadowFilter = lights2d.ShadowFilterPCF5

	sc := &lights2d.Scene{
		Ambient:   core.RGB(0x141414),
		Lights:    []*lights2d.Light{light},
		Occluders: []lights2d.Occluder{wall},
	}

	d := core.NewDrawing(nil)
	d.SetFillColor(core.RGB(0x000000)).FillRect(0, 0, W, H)

	// Draw 1: sprite at (20, 20) — UNSHADOWED (in front of wall).
	ns.X, ns.Y = 20, 20
	ns.Draw(d, sc)

	// Shift light to force a shadow-atlas cache miss on the SAME NormalSprite
	// before draw 2 at (80, 20) — SHADOWED (behind wall).
	light.X = 14
	ns.X, ns.Y = 80, 20
	ns.Draw(d, sc)

	img := renderSceneOrSkip(t, d, W, H)
	// Local (8, 16) is opaque and faces the left light (-X normal): world (28, 36) vs (88, 36).
	p1 := img.RGBAAt(28, 36)
	p2 := img.RGBAAt(88, 36)
	if p1.R < 100 {
		t.Errorf("draw 1 (lit) pixel = %+v, want bright lit (R >= 100)", p1)
	}
	if p2.R > 35 {
		t.Errorf("draw 2 (shadowed) pixel = %+v, want dark ambient (R <= 35)", p2)
	}

	// Second check: move occluder in front of x=24 between draw 1 (unblocked) and
	// draw 2 (blocked) in the same Drawing. Compare draw 1 against a single-draw
	// baseline; if draw 2 mutated draw 1's atlas in place, draw 1 would turn dark!
	wall2 := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 16, Y: 10},
		Size:   core.Size{Width: 4, Height: 60},
	})
	sc2 := &lights2d.Scene{
		Ambient:   core.RGB(0x141414),
		Lights:    []*lights2d.Light{lights2d.NewLight(6, 36, 150, core.RGB(0xffffff))},
		Occluders: []lights2d.Occluder{wall},
	}
	sc2.Lights[0].CastShadows = true
	sc2.Lights[0].Height = 24

	d2 := core.NewDrawing(nil)
	d2.SetFillColor(core.RGB(0x000000)).FillRect(0, 0, W, H)
	ns.X, ns.Y = 24, 20
	ns.Draw(d2, sc2) // Draw 1: lit!

	sc2.Occluders = []lights2d.Occluder{wall2}
	ns.X, ns.Y = 84, 20
	ns.Draw(d2, sc2) // Draw 2: shadowed!

	img2 := renderSceneOrSkip(t, d2, W, H)
	pFirst := img2.RGBAAt(32, 36)
	pSecond := img2.RGBAAt(92, 36)
	if pFirst.R < 100 {
		t.Errorf("retained draw 1 pixel was corrupted by draw 2 cache miss: got %+v, want R >= 100", pFirst)
	}
	if pSecond.R > 35 {
		t.Errorf("draw 2 shadowed pixel = %+v, want dark ambient (R <= 35)", pSecond)
	}
}

// TestDirectionalEmptyColumnSentinelBeyondFMax verifies that unoccluded columns
// (encoded with fStart = 1.0) remain lit even when MaxDistance == 0 and a
// fragment has fNorm > 1.0 + bias (such as NormalMapPaint with unknown spriteW).
func TestDirectionalEmptyColumnSentinelBeyondFMax(t *testing.T) {
	_, shaderErr := lights2d.NormalMapShader()
	if errors.Is(shaderErr, errors.ErrUnsupported) {
		return
	}

	const W, H = 220, 48
	sprite := image.NewRGBA(image.Rect(0, 0, 200, 32))
	for y := range 32 {
		for x := range 200 {
			sprite.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	spriteSrc := core.ImageSource{
		Pixels:  sprite,
		Version: 1,
		Frozen:  true,
		Size:    core.Size{Width: 200, Height: 32},
	}

	// Wall only covers top strip y=8..18 at x=30..36; bottom strip y=24..38 is unoccluded.
	topWall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 30, Y: 8},
		Size:   core.Size{Width: 6, Height: 10},
	})
	sc := &lights2d.Scene{
		Ambient: core.RGB(0x101010),
		DirectionalLights: []*lights2d.DirectionalLight{
			{
				Angle:       0, // shines +X, MaxDistance == 0 (unbounded)
				Color:       core.RGB(0xffffff),
				Energy:      0.9,
				Height:      1.0,
				CastShadows: true,
			},
		},
		Occluders: []lights2d.Occluder{topWall},
	}

	paint, ok := sc.NormalMapPaint(core.ImageSource{}, 10, 8, 0, 0, 32, 0)
	if !ok {
		t.Fatal("NormalMapPaint failed")
	}
	d := core.NewDrawing(nil)
	d.SetFillColor(core.RGB(0x000000)).FillRect(0, 0, W, H)
	d.SetShader(paint)
	d.DrawImage(spriteSrc, 10, 8)
	d.ClearShader()

	img := renderSceneOrSkip(t, d, W, H)
	// Behind topWall at x=180, y=12 (fNorm > 1.0, occluded column): shadowed.
	pShad := img.RGBAAt(180, 12)
	// Below topWall at x=180, y=30 (fNorm > 1.0, EMPTY column sentinel fStart=1.0): MUST stay lit!
	pUnoccluded := img.RGBAAt(180, 30)
	if pShad.R > 35 {
		t.Errorf("occluded column at fNorm>1 pixel = %+v, want shadowed (R <= 35)", pShad)
	}
	if pUnoccluded.R < 120 {
		t.Errorf("unoccluded column at fNorm>1 pixel = %+v, want bright lit (empty-column sentinel bug)", pUnoccluded)
	}
}

// TestShadowFilterHighIntensityAndEnergy verifies Intensity > 1 and Energy > 1
// produce brighter output than 1.0 under both BlendAdd and BlendMix on both GPU
// and nsgo_noshader CPU fallback paths.
func TestShadowFilterHighIntensityAndEnergy(t *testing.T) {
	const W, H = 180, 120
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}
	wall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 90, Y: 70},
		Size:   core.Size{Width: 10, Height: 40},
	})

	// 1. Point light: Intensity=2.5 vs Intensity=1.0 at mid-radius (atten ~ 0.29).
	for _, blend := range []lights2d.BlendMode{lights2d.BlendAdd, lights2d.BlendMix} {
		renderPt := func(intensity float32) color.RGBA {
			l := lights2d.NewLight(40, 50, 120, core.RGB(0xffffff))
			l.Falloff = 2
			l.Intensity = intensity
			l.Blend = blend
			l.CastShadows = true
			l.ShadowFilter = lights2d.ShadowFilterPCF5
			sc := &lights2d.Scene{
				Mode:      lights2d.Multiply,
				Ambient:   core.RGB(0x101010),
				Lights:    []*lights2d.Light{l},
				Occluders: []lights2d.Occluder{wall},
			}
			d := core.NewDrawing(nil)
			d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
			sc.Draw(d, bounds)
			img := renderSceneOrSkip(t, d, W, H)
			return img.RGBAAt(95, 50)
		}
		p1 := renderPt(1.0)
		pHigh := renderPt(2.5)
		if int(pHigh.R) <= int(p1.R)+60 {
			t.Errorf("point light %s Intensity=2.5 (%+v) not much brighter than Intensity=1.0 (%+v)", blend, pHigh, p1)
		}
	}

	// 2. Directional light: Energy=2.5 vs Energy=1.0 in PCF5 penumbra (vis ~ 0.5).
	for _, blend := range []lights2d.BlendMode{lights2d.BlendAdd, lights2d.BlendMix} {
		renderDir := func(energy float32) color.RGBA {
			dl := &lights2d.DirectionalLight{
				Angle:              0,
				Color:              core.RGB(0xffffff),
				Energy:             energy,
				Blend:              blend,
				CastShadows:        true,
				ShadowFilter:       lights2d.ShadowFilterPCF5,
				ShadowFilterSmooth: 3.0,
			}
			sc := &lights2d.Scene{
				Mode:              lights2d.Multiply,
				Ambient:           core.RGB(0x101010),
				DirectionalLights: []*lights2d.DirectionalLight{dl},
				Occluders:         []lights2d.Occluder{wall},
			}
			d := core.NewDrawing(nil)
			d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
			sc.Draw(d, bounds)
			img := renderSceneOrSkip(t, d, W, H)
			return img.RGBAAt(130, 70)
		}
		p1 := renderDir(1.0)
		pHigh := renderDir(2.5)
		if int(pHigh.R) <= int(p1.R)+40 {
			t.Errorf("directional light %s Energy=2.5 (%+v) not brighter than Energy=1.0 (%+v) in penumbra", blend, pHigh, p1)
		}
	}
}

// TestShadowFilterShadowMaskAndOccluderLightMask verifies ShadowMask /
// Occluder.LightMask isolation with PCF5/PCF13 on both Scene.Draw and GPU
// NormalSprite.Draw.
func TestShadowFilterShadowMaskAndOccluderLightMask(t *testing.T) {
	const W, H = 180, 100
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}

	wallBit0 := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 70, Y: 20},
		Size:   core.Size{Width: 8, Height: 60},
	})
	wallBit0.LightMask = 1 << 0

	redMasked := lights2d.NewLight(40, 50, 130, core.RGB(0xff0000))
	redMasked.CastShadows = true
	redMasked.ShadowMask = 1 << 0
	redMasked.ShadowFilter = lights2d.ShadowFilterPCF5

	greenBypass := lights2d.NewLight(40, 50, 130, core.RGB(0x00ff00))
	greenBypass.CastShadows = true
	greenBypass.ShadowMask = 1 << 1
	greenBypass.ShadowFilter = lights2d.ShadowFilterPCF13

	sc := &lights2d.Scene{
		Mode:      lights2d.Multiply,
		Ambient:   core.RGB(0x080808),
		Lights:    []*lights2d.Light{redMasked, greenBypass},
		Occluders: []lights2d.Occluder{wallBit0},
	}

	d := core.NewDrawing(nil)
	d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	sc.Draw(d, bounds)
	img := renderSceneOrSkip(t, d, W, H)
	p := img.RGBAAt(105, 50)
	if p.R > 25 || p.G < 50 {
		t.Errorf("Scene.Draw PCF ShadowMask behind wallBit0 = %+v, want red blocked (R<=25) and green lit (G>=50)", p)
	}

	diffuse, normalMap := makeHemisphereSprite(32)
	ns := lights2d.NewNormalSprite(diffuse, normalMap)
	ns.X, ns.Y = 92, 34
	dNS := core.NewDrawing(nil)
	dNS.SetFillColor(core.RGB(0x000000)).FillRect(0, 0, W, H)
	ns.Draw(dNS, sc)
	imgNS := renderSceneOrSkip(t, dNS, W, H)
	pNS := imgNS.RGBAAt(102, 50)
	if pNS.R > 25 || pNS.G < 45 {
		t.Errorf("NormalSprite.Draw PCF ShadowMask behind wallBit0 = %+v, want red blocked and green lit", pNS)
	}
}

// TestShadowFilterCookieTextureRotationAndGuards verifies rotated cookie
// textures with PCF5 shadows, NaN ConeAngle safety, and non-Pixels cookie
// fallback on nsgo_noshader builds.
func TestShadowFilterCookieTextureRotationAndGuards(t *testing.T) {
	const W, H = 180, 140
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}

	cookie := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := 16; x < 32; x++ {
			cookie.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	cookieSrc := core.ImageSource{
		Pixels:  cookie,
		Version: 1,
		Frozen:  true,
		Size:    core.Size{Width: 32, Height: 32},
	}

	wall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 60, Y: 95},
		Size:   core.Size{Width: 60, Height: 8},
	})

	l := &lights2d.Light{
		X:                  90,
		Y:                  70,
		Color:              core.RGB(0xffffff),
		Intensity:          1,
		ConeAngle:          math.Pi / 2,
		Texture:            cookieSrc,
		TextureScale:       3,
		CastShadows:        true,
		ShadowFilter:       lights2d.ShadowFilterPCF5,
		ShadowFilterSmooth: 1.5,
		Enabled:            true,
	}
	sc := &lights2d.Scene{
		Mode:      lights2d.Multiply,
		Ambient:   core.RGB(0x0c0c0c),
		Lights:    []*lights2d.Light{l},
		Occluders: []lights2d.Occluder{wall},
	}
	d := core.NewDrawing(nil)
	d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	sc.Draw(d, bounds)
	img := renderSceneOrSkip(t, d, W, H)

	if p := img.RGBAAt(90, 48); p.R > 30 {
		t.Errorf("rotated cookie dark half (90,48) = %+v, want dark", p)
	}
	if p := img.RGBAAt(90, 84); p.R < 200 {
		t.Errorf("rotated cookie lit half (90,84) = %+v, want bright", p)
	}
	if p := img.RGBAAt(90, 110); p.R > 35 {
		t.Errorf("rotated cookie behind wall (90,110) = %+v, want shadowed", p)
	}

	// NaN ConeAngle must default cleanly to angle 0 (+X half lit).
	l.ConeAngle = float32(math.NaN())
	dNaN := core.NewDrawing(nil)
	dNaN.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	sc.Draw(dNaN, bounds)
	imgNaN := renderSceneOrSkip(t, dNaN, W, H)
	if p := imgNaN.RGBAAt(110, 70); p.R < 200 {
		t.Errorf("NaN ConeAngle cookie +X pixel (110,70) = %+v, want bright fallback at angle 0", p)
	}

	// Non-Pixels (Offscreen) cookie texture must render cleanly on both GPU and nsgo_noshader.
	offDraw := core.NewDrawing(nil)
	offDraw.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, 32, 32)
	offCookie := core.ImageSource{
		Offscreen: &core.OffscreenCanvas{
			ID:      9001,
			Version: 1,
			Size:    core.Size{Width: 32, Height: 32},
			Scale:   1,
			Drawing: offDraw,
		},
		Version: 1,
		Size:    core.Size{Width: 32, Height: 32},
	}
	lOff := &lights2d.Light{
		X:            90,
		Y:            70,
		Color:        core.RGB(0xffffff),
		Intensity:    1,
		Texture:      offCookie,
		TextureScale: 3,
		CastShadows:  true,
		ShadowFilter: lights2d.ShadowFilterPCF5,
		Enabled:      true,
	}
	scOff := &lights2d.Scene{
		Mode:      lights2d.Multiply,
		Ambient:   core.RGB(0x0c0c0c),
		Lights:    []*lights2d.Light{lOff},
		Occluders: []lights2d.Occluder{wall},
	}
	dOff := core.NewDrawing(nil)
	dOff.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	scOff.Draw(dOff, bounds)
	imgOff := renderSceneOrSkip(t, dOff, W, H)
	if p := imgOff.RGBAAt(90, 50); p.R < 180 {
		t.Errorf("Offscreen cookie light (90,50) = %+v, want bright lit on both GPU and noshader", p)
	}
}

// TestBuildOccluderSDFNegativeOriginWindingAndConcave verifies BuildOccluderSDF
// with negative non-zero bounds.Origin, CW vs CCW polygon winding parity, and
// concave L-shaped polygon interior/exterior classification.
func TestBuildOccluderSDFNegativeOriginWindingAndConcave(t *testing.T) {
	bounds := core.Bounds{
		Origin: core.Point{X: -100, Y: -80},
		Size:   core.Size{Width: 200, Height: 160},
	}

	// Concave L-shaped polygon in negative coordinates:
	// [-60..-20] x [-40..40] union [-20..20] x [0..40], leaving concave notch [-20..20] x [-40..0] OUTSIDE.
	ccwL := []core.Point{
		{X: -60, Y: -40},
		{X: -20, Y: -40},
		{X: -20, Y: 0},
		{X: 20, Y: 0},
		{X: 20, Y: 40},
		{X: -60, Y: 40},
	}
	cwL := make([]core.Point, len(ccwL))
	for i := range ccwL {
		cwL[i] = ccwL[len(ccwL)-1-i]
	}

	sdfCCW := (&lights2d.Scene{Occluders: []lights2d.Occluder{lights2d.PolygonOccluder(ccwL...)}}).BuildOccluderSDF(bounds, 200)
	sdfCW := (&lights2d.Scene{Occluders: []lights2d.Occluder{lights2d.PolygonOccluder(cwL...)}}).BuildOccluderSDF(bounds, 200)
	if sdfCCW == nil || sdfCW == nil {
		t.Fatal("BuildOccluderSDF returned nil for negative-origin concave polygon")
	}

	for _, pt := range []struct {
		name      string
		x, y      float32
		wantExact float64
		tol       float64
	}{
		{"vertical_arm_interior", -40, -20, -20, 0.8},
		{"horizontal_arm_interior", 0, 20, -20, 0.8},
		{"concave_notch_exterior", 0, -20, +20, 0.8},
		{"concave_corner_edge", -20, 0, 0, 0.8},
		{"far_exterior", 60, -40, math.Hypot(40, 40), 1.0},
	} {
		dCCW := sdfCCW.SampleSDF(pt.x, pt.y)
		dCW := sdfCW.SampleSDF(pt.x, pt.y)
		if !(math.Abs(float64(dCCW-dCW)) <= 1e-4) {
			t.Errorf("%s: CW (%.4f) != CCW (%.4f)", pt.name, dCW, dCCW)
		}
		if !(math.Abs(float64(dCCW)-pt.wantExact) <= pt.tol) {
			t.Errorf("%s (%v,%v): SampleSDF = %.3f, want %.3f ± %.2f", pt.name, pt.x, pt.y, dCCW, pt.wantExact, pt.tol)
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
