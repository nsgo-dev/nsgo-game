package fog_test

import (
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fog"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestWorldFogOccludersAndExploredMemory(t *testing.T) {
	bounds := core.Bounds{
		Origin: core.Point{X: 0, Y: 0},
		Size:   core.Size{Width: 200, Height: 200},
	}
	wf := fog.NewWorldFog(bounds, fog.WorldFogOptions{
		Resolution: 1.0,
		FadeSpeed:  5.0,
	})

	// Vertical wall blocking x in [120, 130], y in [60, 140].
	wall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 120, Y: 60},
		Size:   core.Size{Width: 10, Height: 80},
	})
	wf.SetOccluders([]lights2d.Occluder{wall})

	scout := wf.AddSource(fog.WorldSource{
		Team:   blue,
		X:      80,
		Y:      100,
		Radius: 80,
	})
	if !wf.Update() {
		t.Fatal("first Update reported no change")
	}

	// Source origin and point in front of wall are Visible.
	if !wf.VisibleAt(blue, 80, 100) || !wf.VisibleAt(blue, 110, 100) {
		t.Fatal("expected points in front of wall to be visible")
	}
	// Point directly behind the wall (within radius 80 of (80,100)!) must stay Unseen.
	if wf.StateAt(blue, 145, 100) != fog.Unseen {
		t.Fatalf("point behind wall = %v, want Unseen", wf.StateAt(blue, 145, 100))
	}
	// Point outside radius (e.g. (10, 10), distance ~114 > 80) stays Unseen.
	if wf.StateAt(blue, 10, 10) != fog.Unseen {
		t.Fatalf("point outside radius = %v, want Unseen", wf.StateAt(blue, 10, 10))
	}
	// Point around the top corner of the wall (100, 45) has clear sightline within radius ~58 -> Visible.
	if !wf.VisibleAt(blue, 100, 45) {
		t.Fatal("point above wall within radius should be visible")
	}
	// Other team sees nothing.
	if wf.ExploredAt(red, 80, 100) {
		t.Fatal("red team saw through blue's world source")
	}

	// Move scout far away to (30, 30): previously visible (110, 100) becomes Explored,
	// (30, 30) becomes Visible, and (145, 100) remains Unseen.
	wf.Move(scout, 30, 30)
	if !wf.Update() {
		t.Fatal("Update after Move reported no change")
	}
	if got := wf.StateAt(blue, 110, 100); got != fog.Explored {
		t.Fatalf("previously seen point = %v, want Explored", got)
	}
	if !wf.VisibleAt(blue, 30, 30) {
		t.Fatal("new scout location should be Visible")
	}
	if got := wf.StateAt(blue, 145, 100); got != fog.Unseen {
		t.Fatalf("unseen point behind wall = %v, want Unseen", got)
	}

	// ResetExplored clears remembered region (110, 100) to Unseen while preserving active vision at (30, 30).
	wf.ResetExplored(blue)
	if got := wf.StateAt(blue, 110, 100); got != fog.Unseen {
		t.Fatalf("after ResetExplored, old point = %v, want Unseen", got)
	}
	if !wf.VisibleAt(blue, 30, 30) {
		t.Fatal("after ResetExplored, active source area should remain Visible")
	}

	// Removing source + Update + ResetExplored clears everything.
	wf.RemoveSource(scout)
	wf.Update()
	wf.ResetExplored(blue)
	if wf.StateAt(blue, 30, 30) != fog.Unseen {
		t.Fatalf("after RemoveSource + ResetExplored, point = %v, want Unseen", wf.StateAt(blue, 30, 30))
	}
}

func TestWorldFogDirectionalConeAcrossPiSeam(t *testing.T) {
	bounds := core.Bounds{
		Origin: core.Point{X: 0, Y: 0},
		Size:   core.Size{Width: 200, Height: 200},
	}
	wf := fog.NewWorldFog(bounds, fog.WorldFogOptions{Resolution: 1.0})

	// Pillar occluder inside the west cone.
	pillar := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 60, Y: 95},
		Size:   core.Size{Width: 10, Height: 10},
	})
	wf.SetOccluders([]lights2d.Occluder{pillar})

	// Guard facing west (Angle = -pi, wrapping across ±pi) with 90° cone.
	wf.AddSource(fog.WorldSource{
		Team:   blue,
		X:      100,
		Y:      100,
		Radius: 80,
		Angle:  -math.Pi,
		Spread: math.Pi / 2,
	})
	wf.Update()

	// Origin and points inside west cone in front of pillar and above/below pillar are Visible.
	if !wf.VisibleAt(blue, 100, 100) || !wf.VisibleAt(blue, 80, 100) || !wf.VisibleAt(blue, 60, 75) || !wf.VisibleAt(blue, 60, 125) {
		t.Fatal("west directional world cone missed expected visible points")
	}
	// Point behind the pillar at (40, 100) is shadowed.
	if wf.VisibleAt(blue, 40, 100) {
		t.Fatal("pillar failed to shadow point behind it inside world cone")
	}
	// Points east, north, south are outside the 90° west cone.
	for _, pt := range [][2]float32{{130, 100}, {100, 70}, {100, 130}} {
		if wf.VisibleAt(blue, pt[0], pt[1]) {
			t.Fatalf("point %v should be outside west 90° world cone", pt)
		}
	}
}

func TestWorldFogSmoothTransitionsFeatherAndDraw(t *testing.T) {
	bounds := core.Bounds{
		Origin: core.Point{X: 20, Y: 10},
		Size:   core.Size{Width: 100, Height: 100},
	}
	wf := fog.NewWorldFog(bounds, fog.WorldFogOptions{
		Resolution: 1.0,
		FadeMode:   fog.FadeExponential,
		FadeSpeed:  5.0,
		BlurRadius: 2,
	})
	scout := wf.AddSource(fog.WorldSource{Team: blue, X: 50, Y: 60, Radius: 20})
	wf.Update()

	// Non-positive / NaN / Inf dt guards.
	for _, dt := range []float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if wf.Step(dt) {
			t.Fatalf("Step(%v) reported change, want false", dt)
		}
	}

	// Partial step produces intermediate alpha at source center.
	if !wf.Step(0.1) {
		t.Fatal("Step(0.1) should report change")
	}
	midA := wf.ImageSource(blue).Pixels.RGBAAt(30, 50).A // world (50,60) -> pixel (30,50)
	if midA == 0 || midA == 255 {
		t.Fatalf("mid-fade alpha at source = %d, want strictly between 0 and 255", midA)
	}

	// Large finite dt snaps cleanly.
	wf.Step(1000.0)
	if got := wf.ImageSource(blue).Pixels.RGBAAt(30, 50).A; got != 0 {
		t.Fatalf("settled visible center alpha = %d, want 0", got)
	}
	if got := wf.ImageSource(blue).Pixels.RGBAAt(90, 90).A; got != 255 {
		t.Fatalf("settled unseen corner alpha = %d, want 255", got)
	}
	// Check blurred feathering across circle rim (around radius 20 from pixel (30,50), i.e., x ~ 48..52).
	feathered := false
	for px := 45; px <= 55; px++ {
		if a := wf.ImageSource(blue).Pixels.RGBAAt(px, 50).A; a > 10 && a < 245 {
			feathered = true
			break
		}
	}
	if !feathered {
		t.Fatal("expected feathered alpha gradient around visibility circle rim")
	}

	// Move scout and snap so (50,60) is Explored and (90,60) is Visible, then verify Draw pixels via RenderOps.
	wf.Move(scout, 90, 60)
	wf.Update()
	wf.Snap()

	bg := color.RGBA{R: 100, G: 200, B: 120, A: 255}
	var d core.Drawing
	wf.Draw(&d, blue, nil)
	img := gametest.RenderOps(140, 120, &d, gametest.RenderOptions{Background: bg})

	// Outside bounds (5, 5) stays untouched backdrop.
	if got := img.RGBAAt(5, 5); got != bg {
		t.Fatalf("pixel outside WorldFog bounds = %+v, want backdrop %+v", got, bg)
	}
	// Currently visible center at world (90, 60) shows clear backdrop.
	if got := img.RGBAAt(90, 60); got != bg {
		t.Fatalf("visible pixel (90,60) = %+v, want backdrop %+v", got, bg)
	}
	// Explored center at world (50, 60) is dimmed (~45% of backdrop).
	gotExp := img.RGBAAt(50, 60)
	if gotExp.G <= 60 || gotExp.G >= 140 {
		t.Fatalf("explored pixel (50,60) = %+v, expected dimmed green (~90)", gotExp)
	}
	// Unseen corner at world (115, 105) is opaque black.
	if got := img.RGBAAt(115, 105); got != (color.RGBA{R: 0, G: 0, B: 0, A: 255}) {
		t.Fatalf("unseen pixel (115,105) = %+v, want black", got)
	}

	// Camera culling skips draw when disjoint.
	var culled core.Drawing
	wf.Draw(&culled, blue, &tilemap.Camera{X: 1000, Y: 1000, Width: 100, Height: 100})
	if len(culled.Ops) != 0 {
		t.Fatalf("off-screen camera emitted %d ops, want 0", len(culled.Ops))
	}
}

func TestWorldFogInvalidInputsAndOOMCaps(t *testing.T) {
	// Invalid bounds produce inactive WorldFog with no panics.
	badBounds := []core.Bounds{
		{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 0, Height: 100}},
		{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: -50, Height: 100}},
		{Origin: core.Point{X: core.Points(math.NaN()), Y: 0}, Size: core.Size{Width: 100, Height: 100}},
		{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: core.Points(math.Inf(1)), Height: 100}},
	}
	for i, b := range badBounds {
		wf := fog.NewWorldFog(b, fog.WorldFogOptions{Resolution: 1})
		if w, h := wf.MaskSize(); w != 0 || h != 0 {
			t.Fatalf("badBounds[%d]: MaskSize = %dx%d, want 0x0", i, w, h)
		}
		wf.AddSource(fog.WorldSource{Team: blue, X: 10, Y: 10, Radius: 20})
		wf.Update()
		wf.Step(0.1)
		if wf.StateAt(blue, 10, 10) != fog.Unseen || !wf.ImageSource(blue).Empty() {
			t.Fatalf("badBounds[%d]: expected inactive WorldFog", i)
		}
		var d core.Drawing
		wf.Draw(&d, blue, nil)
		if len(d.Ops) != 0 {
			t.Fatalf("badBounds[%d]: Draw emitted ops", i)
		}
	}

	// Huge bounds & huge resolution are strictly capped within MaxMaskDim and MaxMaskPixels (no OOM!).
	huge := fog.NewWorldFog(
		core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1e7, Height: 5e6}},
		fog.WorldFogOptions{Resolution: 100},
	)
	mw, mh := huge.MaskSize()
	if mw <= 0 || mh <= 0 || mw > fog.MaxMaskDim || mh > fog.MaxMaskDim || int64(mw)*int64(mh) > fog.MaxMaskPixels {
		t.Fatalf("huge WorldFog MaskSize = %dx%d exceeded caps (dim<=%d, pixels<=%d)", mw, mh, fog.MaxMaskDim, fog.MaxMaskPixels)
	}

	// Non-finite / negative source inputs and huge radius are safely handled without panics.
	wf := fog.NewWorldFog(
		core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 64, Height: 64}},
		fog.WorldFogOptions{Resolution: 1, BlurRadius: 999},
	)
	wf.AddSource(fog.WorldSource{Team: blue, X: float32(math.NaN()), Y: 10, Radius: 20})
	wf.AddSource(fog.WorldSource{Team: blue, X: 10, Y: 10, Radius: -5})
	wf.AddSource(fog.WorldSource{Team: blue, X: 10, Y: 10, Radius: float32(math.Inf(1))})
	wf.AddSource(fog.WorldSource{Team: blue, X: 10, Y: 10, Radius: 20, Angle: float32(math.NaN()), Spread: 1})
	wf.Update()
	if wf.StateAt(blue, 10, 10) != fog.Unseen {
		t.Fatal("invalid sources should reveal nothing")
	}
	if wf.StateAt(blue, float32(math.NaN()), 10) != fog.Unseen {
		t.Fatal("NaN query should return Unseen")
	}

	// Huge finite radius clamps cleanly and illuminates the entire bounds.
	wf.AddSource(fog.WorldSource{Team: red, X: 32, Y: 32, Radius: 1e30})
	wf.Update()
	if !wf.VisibleAt(red, 1, 1) || !wf.VisibleAt(red, 62, 62) {
		t.Fatal("huge finite radius should illuminate entire bounds cleanly")
	}
}

func TestWorldFogSegmentOccludersExteriorSourceAndLinearFade(t *testing.T) {
	bounds := core.Bounds{
		Origin: core.Point{X: 0, Y: 0},
		Size:   core.Size{Width: 100, Height: 100},
	}
	wf := fog.NewWorldFog(bounds, fog.WorldFogOptions{
		MaskWidth:  100,
		MaskHeight: 100,
		FadeMode:   fog.FadeLinear,
		FadeSpeed:  2.0,
	})
	wf.SetOccluders([]lights2d.Occluder{
		lights2d.SegmentOccluder(lights2d.Segment{
			A: core.Point{X: 40, Y: 20},
			B: core.Point{X: 40, Y: 80},
		}),
	})
	// Source slightly outside left edge of bounds illuminates inside bounds up to segment wall at x=40.
	wf.AddSource(fog.WorldSource{Team: blue, X: -10, Y: 50, Radius: 80})
	wf.Update()
	if !wf.VisibleAt(blue, 20, 50) {
		t.Fatal("exterior source should illuminate points in front of segment wall")
	}
	if wf.VisibleAt(blue, 55, 50) {
		t.Fatal("segment wall should block exterior source at (55, 50)")
	}

	// Linear fade reaches ~50% after 0.25s at speed 2.0.
	wf.Step(0.25)
	a := wf.ImageSource(blue).Pixels.RGBAAt(20, 50).A
	if a == 0 || a == 255 {
		t.Fatalf("linear fade alpha after 0.25s = %d, want intermediate value", a)
	}
	wf.Step(0.25)
	if a := wf.ImageSource(blue).Pixels.RGBAAt(20, 50).A; a != 0 {
		t.Fatalf("linear fade alpha after 0.50s = %d, want 0", a)
	}

	// ExploreAll and ResetAllExplored work cleanly.
	wf.ExploreAll(red)
	if wf.StateAt(red, 50, 50) != fog.Explored {
		t.Fatalf("after ExploreAll, red state = %v, want Explored", wf.StateAt(red, 50, 50))
	}
	wf.ResetAllExplored()
	if wf.StateAt(red, 50, 50) != fog.Unseen {
		t.Fatalf("after ResetAllExplored, red state = %v, want Unseen", wf.StateAt(red, 50, 50))
	}
}

func TestWorldFogAdversarialGeometryIsolationAndHugeBounds(t *testing.T) {
	t.Run("occluders_defensive_copy", func(t *testing.T) {
		bounds := core.Bounds{Size: core.Size{Width: 100, Height: 100}}
		wf := fog.NewWorldFog(bounds, fog.WorldFogOptions{Resolution: 1})
		occs := []lights2d.Occluder{
			lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 45, Y: 20}, Size: core.Size{Width: 10, Height: 60}}),
		}
		wf.SetOccluders(occs)
		// Mutate caller's slice and vertex coordinates after SetOccluders.
		occs[0].Vertices[0] = core.Point{X: 999, Y: 999}
		occs[0] = lights2d.Occluder{}

		wf.AddSource(fog.WorldSource{Team: blue, X: 25, Y: 50, Radius: 60})
		wf.Update()
		if wf.VisibleAt(blue, 70, 50) {
			t.Fatal("mutating caller's occluder slice altered WorldFog internal occluders")
		}
	})

	t.Run("source_inside_closed_rect_and_on_edge", func(t *testing.T) {
		bounds := core.Bounds{Size: core.Size{Width: 120, Height: 120}}
		wf := fog.NewWorldFog(bounds, fog.WorldFogOptions{Resolution: 1})
		box := lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 40, Y: 40}, Size: core.Size{Width: 40, Height: 40}})
		wf.SetOccluders([]lights2d.Occluder{box})

		// Source trapped inside box sees inside [40,80]^2, never leaks outside.
		wf.AddSource(fog.WorldSource{Team: blue, X: 60, Y: 60, Radius: 50})
		// Source placed directly on an occluder edge does not panic and sees its own cell.
		wf.AddSource(fog.WorldSource{Team: red, X: 40, Y: 60, Radius: 30})
		wf.Update()

		if !wf.VisibleAt(blue, 60, 60) || !wf.VisibleAt(blue, 50, 50) {
			t.Fatal("source inside closed rect should see interior")
		}
		if wf.VisibleAt(blue, 25, 60) || wf.VisibleAt(blue, 95, 60) || wf.VisibleAt(blue, 60, 25) || wf.VisibleAt(blue, 60, 95) {
			t.Fatal("source inside closed rect leaked visibility outside box")
		}
		if !wf.VisibleAt(red, 40, 60) {
			t.Fatal("source on occluder edge should at least see its own position")
		}
	})

	t.Run("multi_pillar_concave_scanlines", func(t *testing.T) {
		// Two pillars side-by-side cast two distinct shadow corridors on the same horizontal scanline
		// (forcing len(xs) >= 4 scanline intersections across a single row).
		bounds := core.Bounds{Size: core.Size{Width: 200, Height: 140}}
		wf := fog.NewWorldFog(bounds, fog.WorldFogOptions{Resolution: 1})
		wf.SetOccluders([]lights2d.Occluder{
			lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 55, Y: 55}, Size: core.Size{Width: 20, Height: 15}}),
			lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 125, Y: 55}, Size: core.Size{Width: 20, Height: 15}}),
		})
		wf.AddSource(fog.WorldSource{Team: blue, X: 100, Y: 20, Radius: 120})
		wf.Update()

		// Center corridor between the two pillars at y=95 is lit, outer flanks are lit,
		// while points directly behind each pillar at y=95 are shadowed.
		if !wf.VisibleAt(blue, 100, 95) {
			t.Fatal("center corridor between pillars should be visible")
		}
		if wf.VisibleAt(blue, 40, 95) {
			t.Fatal("point in shadow behind left pillar should be hidden")
		}
		if wf.VisibleAt(blue, 160, 95) {
			t.Fatal("point in shadow behind right pillar should be hidden")
		}
	})

	t.Run("negative_origin_step_team_snap_team_and_set_style", func(t *testing.T) {
		bounds := core.Bounds{
			Origin: core.Point{X: -100, Y: -80},
			Size:   core.Size{Width: 100, Height: 80},
		}
		wf := fog.NewWorldFog(bounds, fog.WorldFogOptions{Resolution: 1, FadeSpeed: 4})
		wf.AddSource(fog.WorldSource{Team: blue, X: -70, Y: -40, Radius: 20})
		wf.AddSource(fog.WorldSource{Team: red, X: -25, Y: -40, Radius: 20})
		wf.Update()

		if !wf.VisibleAt(blue, -70, -40) || wf.VisibleAt(blue, -25, -40) {
			t.Fatal("negative origin blue visibility mismatch")
		}
		// StepTeam / SnapTeam isolate teams cleanly.
		if !wf.StepTeam(blue, 0.1) {
			t.Fatal("StepTeam(blue) should report change")
		}
		// Red has not stepped yet, so its ImageSource stays uniform Unseen (opaque black at red's source).
		redPix := wf.ImageSource(red).Pixels.RGBAAt(75, 40) // world (-25, -40) -> pixel (75, 40)
		if redPix.A != 255 {
			t.Fatalf("unstepped red team pixel alpha = %d, want 255", redPix.A)
		}
		wf.SnapTeam(red)
		if a := wf.ImageSource(red).Pixels.RGBAAt(75, 40).A; a != 0 {
			t.Fatalf("snapped red center alpha = %d, want 0", a)
		}
		// SetStyle re-bakes pixels on demand without resetting SnapTeam progress.
		wf.SetStyle(fog.Style{Unseen: core.RGB(0x102030), Explored: core.RGBA(0x102030, 0.5)})
		if got := wf.ImageSource(red).Pixels.RGBAAt(5, 5); got != (color.RGBA{R: 0x10, G: 0x20, B: 0x30, A: 255}) {
			t.Fatalf("after SetStyle unseen pixel = %+v, want (16,32,48,255)", got)
		}
		if got := wf.ImageSource(red).Pixels.RGBAAt(75, 40); got.A != 0 {
			t.Fatalf("after SetStyle visible center alpha = %d, want 0", got.A)
		}

		// RenderOps verification with negative bounds translated into canvas viewport.
		bg := color.RGBA{R: 90, G: 180, B: 100, A: 255}
		var d core.Drawing
		d.Save()
		d.Translate(100, 80)
		wf.Draw(&d, red, nil)
		d.Restore()
		img := gametest.RenderOps(100, 80, &d, gametest.RenderOptions{Background: bg})
		if got := img.RGBAAt(75, 40); got != bg {
			t.Fatalf("negative-origin rendered visible pixel = %+v, want backdrop %+v", got, bg)
		}
		if got := img.RGBAAt(5, 5); got != (color.RGBA{R: 0x10, G: 0x20, B: 0x30, A: 255}) {
			t.Fatalf("negative-origin rendered unseen pixel = %+v, want tinted unseen", got)
		}
	})

	t.Run("huge_bounds_and_huge_radius_no_overflow", func(t *testing.T) {
		// Huge bounds (1e20 x 1e20) + huge finite Radius (1e30):
		// must clamp float64 pixel indices safely before int conversion and cap polyRadius <= MaxFloat32.
		bounds := core.Bounds{
			Origin: core.Point{X: 0, Y: 0},
			Size:   core.Size{Width: 1e20, Height: 1e20},
		}
		wf := fog.NewWorldFog(bounds, fog.WorldFogOptions{MaskWidth: 32, MaskHeight: 32})
		wf.AddSource(fog.WorldSource{Team: blue, X: 5e19, Y: 5e19, Radius: 1e30})
		wf.Update()
		if !wf.VisibleAt(blue, 1e19, 1e19) || !wf.VisibleAt(blue, 9e19, 9e19) {
			t.Fatal("huge bounds + huge radius failed to illuminate mask cleanly")
		}
	})
}
