package scene_test

import (
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestSubViewportRenderSceneAndDisplayInParentScene(t *testing.T) {
	// Inner scene (32x32) with its own camera (starts with unrelated size 999x777 to verify no permanent mutation).
	innerCam := &tilemap.Camera{X: 16, Y: 16, Width: 999, Height: 777, Zoom: 1}
	innerScene := scene.NewScene(innerCam)
	world := scene.NewLayer("world", scene.SpaceWorld, 0)
	world.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		// Red square in world [4..28, 4..28].
		d.SetFillColor(core.RGB(0xff0000)).FillRect(4, 4, 24, 24)
	}))
	innerHUD := scene.NewLayer("hud", scene.SpaceScreen, 10)
	innerHUD.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		// Green dot in top-left screen corner [0..6, 0..6].
		d.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, 6, 6)
	}))
	innerScene.AddLayer(world)
	innerScene.AddLayer(innerHUD)

	sv := scene.NewSubViewport(32, 32)
	sv.ClearColor = core.RGB(0x0000ff)
	sv.Filter = scene.SubViewportFilterNearest

	// Before first render, ImageSource is empty and Dirty is true.
	if !sv.ImageSource().Empty() {
		t.Fatal("ImageSource() must be empty before first Render")
	}
	if !sv.Dirty() {
		t.Fatal("Dirty() must be true before first Render")
	}

	if ok := sv.RenderScene(innerScene); !ok {
		t.Fatal("RenderScene returned false, want true")
	}
	if innerCam.Width != 999 || innerCam.Height != 777 {
		t.Fatalf("RenderScene mutated innerCam dimensions to (%v, %v), want (999, 777)", innerCam.Width, innerCam.Height)
	}
	if sv.RenderCount() != 1 || sv.Dirty() {
		t.Fatalf("after RenderScene: count=%d dirty=%v, want 1, false", sv.RenderCount(), sv.Dirty())
	}

	src := sv.ImageSource()
	if src.Empty() || src.Offscreen == nil {
		t.Fatal("ImageSource() empty after RenderScene")
	}
	const top4Mask uint64 = 0xF << 60
	const wantPrefix uint64 = uint64(0xC) << 60
	if got := src.Offscreen.ID & top4Mask; got != wantPrefix {
		t.Fatalf("SubViewport offscreen ID prefix = %#x (full %#x), want %#x", got, src.Offscreen.ID, wantPrefix)
	}

	// Display the SubViewport inside another parent Scene at dstBounds (20, 10, 64, 64) (2x scale).
	dstBounds := core.Bounds{
		Origin: core.Point{X: 20, Y: 10},
		Size:   core.Size{Width: 64, Height: 64},
	}
	parentScene := scene.NewScene(&tilemap.Camera{X: 50, Y: 45, Width: 100, Height: 90, Zoom: 1})
	parentLayer := scene.NewLayer("screen", scene.SpaceScreen, 0)
	parentLayer.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x202020)).FillRect(0, 0, 100, 90)
		sv.Draw(d, dstBounds)
	}))
	parentScene.AddLayer(parentLayer)

	parentDraw := core.NewDrawing(nil)
	parentScene.Draw(parentDraw)
	img := renderTransitionDrawing(t, parentDraw, 100, 90)

	// Outside dstBounds: dark gray background.
	assertPixelNear(t, img, 5, 5, color.RGBA{R: 0x20, G: 0x20, B: 0x20, A: 255}, 2, "parent bg")
	// Inside dstBounds top-left (20..32, 10..22): green HUD dot from inner scene.
	assertPixelNear(t, img, 24, 14, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 3, "inner hud green")
	// Inside dstBounds center (52, 42): red world rect from inner scene.
	assertPixelNear(t, img, 52, 42, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 3, "inner world red")
	// Inside dstBounds bottom-right border (82, 72): blue ClearColor border.
	assertPixelNear(t, img, 82, 72, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 3, "inner clear blue")

	// Also verify binding ImageSource() directly on a sprite.Atlas renders cleanly.
	atlas := &sprite.Atlas{
		Image: src,
		Frames: map[string]sprite.Frame{
			"vp": {Name: "vp", X: 0, Y: 0, W: 32, H: 32, Width: 32, Height: 32},
		},
	}
	sp := sprite.NewSprite(atlas.Frames["vp"])
	sp.X, sp.Y = 4, 4
	batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}}
	dSprite := core.NewDrawing(nil)
	batch.Draw(dSprite)
	imgSprite := renderTransitionDrawing(t, dSprite, 40, 40)
	assertPixelNear(t, imgSprite, 20, 20, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 3, "sprite bound to SubViewport.ImageSource")
}

func TestSubViewportRenderSceneLit(t *testing.T) {
	cam := &tilemap.Camera{X: 16, Y: 16, Width: 0, Height: 0, Zoom: 1}
	sc := scene.NewScene(cam)

	unlitBG := scene.NewLayer("bg", scene.SpaceWorld, 0).SetLightMask(0)
	unlitBG.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, 16, 32)
	}))

	litWorld := scene.NewLayer("world", scene.SpaceWorld, 1).SetLightMask(1 << 1)
	litWorld.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xffffff)).FillRect(16, 0, 16, 32)
	}))

	sc.AddLayer(unlitBG)
	sc.AddLayer(litWorld)

	sv := scene.NewSubViewport(32, 32)
	var seenMasks []uint32
	ok := sv.RenderSceneLit(sc, func(d *core.Drawing, mask uint32) {
		seenMasks = append(seenMasks, mask)
		// Multiply half-brightness red light over lit run.
		d.Save()
		d.SetComposite(core.CompositeMultiply)
		d.SetFillColor(core.RGB(0x800000)).FillRect(0, 0, 32, 32)
		d.Restore()
	})
	if !ok {
		t.Fatal("RenderSceneLit returned false")
	}
	if cam.Width != 0 || cam.Height != 0 {
		t.Fatalf("RenderSceneLit mutated camera size to (%v, %v), want (0, 0)", cam.Width, cam.Height)
	}
	if len(seenMasks) != 1 || seenMasks[0] != (1<<1) {
		t.Fatalf("RenderSceneLit saw masks %v, want [2]", seenMasks)
	}

	d := core.NewDrawing(nil)
	sv.Draw(d, core.Bounds{Size: core.Size{Width: 32, Height: 32}})
	img := renderTransitionDrawing(t, d, 32, 32)

	// Left half (unlit green) must stay bright green (not darkened by isolated lit run).
	assertPixelNear(t, img, 8, 16, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 4, "unlit left half")
	// Right half (white * 0x800000) must be darkened red ~(128, 0, 0, 255).
	assertPixelNear(t, img, 24, 16, color.RGBA{R: 128, G: 0, B: 0, A: 255}, 5, "lit right half")
}

func TestSubViewportUpdateModesClearColorFilterAndShader(t *testing.T) {
	// 1. Enum String() methods.
	if got := scene.SubViewportFilterLinear.String(); got != "linear" {
		t.Fatalf("FilterLinear.String() = %q", got)
	}
	if got := scene.SubViewportFilterNearest.String(); got != "nearest" {
		t.Fatalf("FilterNearest.String() = %q", got)
	}
	if got := scene.SubViewportFilter(99).String(); got != "unknown" {
		t.Fatalf("Filter(99).String() = %q", got)
	}
	for mode, want := range map[scene.SubViewportUpdateMode]string{
		scene.SubViewportUpdateAlways:    "always",
		scene.SubViewportUpdateWhenDirty: "when_dirty",
		scene.SubViewportUpdateOnce:      "once",
		scene.SubViewportUpdateDisabled:  "disabled",
		scene.SubViewportUpdateMode(99):  "unknown",
	} {
		if got := mode.String(); got != want {
			t.Fatalf("UpdateMode(%d).String() = %q, want %q", mode, got, want)
		}
	}

	// 2. UpdateAlways vs UpdateWhenDirty vs UpdateOnce vs UpdateDisabled.
	sv := scene.NewSubViewport(16, 16)
	calls := 0
	drawFn := func(d *core.Drawing) {
		calls++
		d.SetFillColor(core.RGB(0xff0000)).FillRect(2, 2, 12, 12)
	}

	// UpdateAlways renders every time.
	for range 3 {
		if !sv.Render(drawFn) {
			t.Fatal("UpdateAlways should return true")
		}
	}
	if calls != 3 || sv.RenderCount() != 3 {
		t.Fatalf("UpdateAlways: calls=%d count=%d, want 3, 3", calls, sv.RenderCount())
	}

	// UpdateWhenDirty skips when clean, re-renders once after MarkDirty() or Resize().
	sv.UpdateMode = scene.SubViewportUpdateWhenDirty
	if sv.Render(drawFn) {
		t.Fatal("UpdateWhenDirty should skip when clean")
	}
	if calls != 3 {
		t.Fatalf("UpdateWhenDirty clean call ran fn: calls=%d", calls)
	}
	sv.MarkDirty()
	if !sv.Dirty() {
		t.Fatal("Dirty() must be true after MarkDirty")
	}
	if !sv.Render(drawFn) || sv.Render(drawFn) {
		t.Fatal("UpdateWhenDirty should render once after MarkDirty then skip")
	}
	if calls != 4 || sv.RenderCount() != 4 {
		t.Fatalf("UpdateWhenDirty after MarkDirty: calls=%d count=%d, want 4, 4", calls, sv.RenderCount())
	}
	sv.Resize(24, 24)
	if !sv.Dirty() || !sv.Render(drawFn) || sv.Render(drawFn) {
		t.Fatal("Resize should mark dirty and trigger one render under UpdateWhenDirty")
	}
	if calls != 5 {
		t.Fatalf("after Resize: calls=%d, want 5", calls)
	}
	// Resize with unchanged or invalid dims does not mark dirty.
	sv.Resize(24, 24)
	sv.Resize(0, 16)
	sv.Resize(-5, 16)
	sv.Resize(float32(math.NaN()), 16)
	sv.Resize(float32(math.Inf(1)), 16)
	if sv.Dirty() || sv.Width != 24 || sv.Height != 24 {
		t.Fatalf("invalid/noop Resize corrupted viewport: dirty=%v size=(%v,%v)", sv.Dirty(), sv.Width, sv.Height)
	}

	// UpdateOnce renders once on fresh viewport and skips afterwards.
	svOnce := scene.NewSubViewport(16, 16)
	svOnce.UpdateMode = scene.SubViewportUpdateOnce
	onceCalls := 0
	for range 4 {
		svOnce.Render(func(d *core.Drawing) { onceCalls++ })
	}
	if onceCalls != 1 || svOnce.RenderCount() != 1 {
		t.Fatalf("UpdateOnce: calls=%d count=%d, want 1, 1", onceCalls, svOnce.RenderCount())
	}

	// UpdateDisabled never renders even when dirty.
	svDis := scene.NewSubViewport(16, 16)
	svDis.UpdateMode = scene.SubViewportUpdateDisabled
	svDis.MarkDirty()
	disCalls := 0
	if svDis.Render(func(d *core.Drawing) { disCalls++ }) {
		t.Fatal("UpdateDisabled should return false")
	}
	if disCalls != 0 || svDis.RenderCount() != 0 || !svDis.ImageSource().Empty() {
		t.Fatalf("UpdateDisabled rendered unexpectedly: calls=%d count=%d", disCalls, svDis.RenderCount())
	}

	// Switching from UpdateDisabled into UpdateOnce triggers one render then stops.
	svDis.UpdateMode = scene.SubViewportUpdateOnce
	if !svDis.Render(func(d *core.Drawing) { disCalls++ }) || svDis.Render(func(d *core.Drawing) { disCalls++ }) {
		t.Fatal("transition Disabled->Once should render once then skip")
	}
	if disCalls != 1 {
		t.Fatalf("Disabled->Once calls=%d, want 1", disCalls)
	}

	// 3. Transparent vs opaque ClearColor.
	svTrans := scene.NewSubViewport(16, 16)
	svTrans.ClearColor = 0 // transparent
	svTrans.Render(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff0000)).FillRect(4, 4, 8, 8)
	})
	dTrans := core.NewDrawing(nil)
	svTrans.Draw(dTrans, core.Bounds{Size: core.Size{Width: 16, Height: 16}})
	imgTrans := renderTransitionDrawing(t, dTrans, 16, 16)
	assertPixelNear(t, imgTrans, 1, 1, color.RGBA{R: 0, G: 0, B: 0, A: 0}, 1, "transparent clear corner")
	assertPixelNear(t, imgTrans, 8, 8, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 2, "transparent clear center")

	// 4. FilterNearest vs FilterLinear emits matching Sampling and restores parent Drawing smoothing.
	dFilter := core.NewDrawing(nil)
	dFilter.SetImageSmoothing(true) // parent starts smooth
	svNear := scene.NewSubViewport(8, 8)
	svNear.Filter = scene.SubViewportFilterNearest
	svNear.Render(func(d *core.Drawing) { d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, 8, 8) })
	svNear.Draw(dFilter, core.Bounds{Size: core.Size{Width: 16, Height: 16}})
	// Subsequent draw on parent must inherit parent's restored smoothing (smooth).
	dFilter.DrawImageIn(svNear.ImageSource(), 20, 0, 16, 16)

	var samplings []core.ImageSampling
	for _, op := range dFilter.Ops {
		if op.Kind == core.DrawImage {
			samplings = append(samplings, op.Sampling())
		}
	}
	if len(samplings) != 2 || samplings[0] != core.ImageSamplingNearest || samplings[1] != core.ImageSamplingSmooth {
		t.Fatalf("Draw image samplings = %v, want [Nearest, Smooth] (parent restored)", samplings)
	}

	// Reverse test: parent starts nearest, FilterLinear draws smooth, parent stays nearest afterwards.
	dFilter2 := core.NewDrawing(nil)
	dFilter2.SetImageSmoothing(false)
	svLin := scene.NewSubViewport(8, 8)
	svLin.Filter = scene.SubViewportFilterLinear
	svLin.Render(func(d *core.Drawing) { d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, 8, 8) })
	svLin.Draw(dFilter2, core.Bounds{Size: core.Size{Width: 16, Height: 16}})
	dFilter2.DrawImageIn(svLin.ImageSource(), 20, 0, 16, 16)

	samplings = nil
	for _, op := range dFilter2.Ops {
		if op.Kind == core.DrawImage {
			samplings = append(samplings, op.Sampling())
		}
	}
	if len(samplings) != 2 || samplings[0] != core.ImageSamplingSmooth || samplings[1] != core.ImageSamplingNearest {
		t.Fatalf("Draw linear image samplings = %v, want [Smooth, Nearest] (parent restored)", samplings)
	}

	// 5. Optional Shader applies cleanly and does not leak to subsequent draws.
	if supportsWindowlessCanvasShaders(t) {
		prog, err := core.CompileShader(`package main
func Fragment(dst vec4, pos vec2) vec4 {
	c := image0At(dst.xy)
	return vec4(c.b, c.g, c.r, c.a)
}
`)
		if err != nil {
			t.Fatalf("CompileShader: %v", err)
		}
		svSh := scene.NewSubViewport(16, 16)
		svSh.Shader = prog.Paint(nil)
		svSh.Render(func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 16, 16)
		})
		dSh := core.NewDrawing(nil)
		svSh.Draw(dSh, core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 16, Height: 16}})
		// Draw a plain red rect next to it; shader must NOT leak onto this rect.
		dSh.SetFillColor(core.RGB(0xff0000)).FillRect(16, 0, 16, 16)

		imgSh := renderTransitionDrawing(t, dSh, 32, 16)
		// Shaded viewport swaps R<->B -> blue.
		assertPixelNear(t, imgSh, 8, 8, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 4, "shaded SubViewport")
		// Sibling rect remains red.
		assertPixelNear(t, imgSh, 24, 8, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 4, "unshaded sibling rect")
	}

	// 6. Absurd OOM dimensions clamp safely and invalid Scale/Width/Height are rejected.
	svHuge := scene.NewSubViewport(50000, 50000)
	svHuge.Scale = 2
	if !svHuge.Render(func(d *core.Drawing) { d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, 10, 10) }) {
		t.Fatal("huge SubViewport should clamp safely and render")
	}
	if pw, ph := svHuge.ImageSource().Offscreen.PixelSize(); pw > 4096 || ph > 4096 || pw*ph > (1<<24) {
		t.Fatalf("huge SubViewport pixel size = %dx%d, exceeds budget", pw, ph)
	}
	for _, bad := range []*scene.SubViewport{
		scene.NewSubViewport(0, 16),
		scene.NewSubViewport(16, -4),
		scene.NewSubViewport(float32(math.NaN()), 16),
		scene.NewSubViewport(float32(math.Inf(1)), 16),
		{Width: 16, Height: 16, Scale: -1},
		{Width: 16, Height: 16, Scale: float32(math.NaN())},
		{Width: 16, Height: 16, Scale: float32(math.Inf(1))},
	} {
		if bad.Render(func(d *core.Drawing) {}) {
			t.Fatalf("invalid SubViewport %+v unexpectedly rendered", bad)
		}
	}
}

func TestSubViewportScopeLifecycleResizeAndPostDisposalSafety(t *testing.T) {
	var sv *scene.SubViewport
	var childScope *core.Scope

	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		childScope = cx.Child()
		sv = scene.NewSubViewportWithScope(childScope, 32, 32)
		return core.Canvas{
			Style: core.Style{Width: core.Pt(64), Height: core.Pt(64)},
			Draw: func(d *core.Drawing, _ core.Size) {
				sv.Render(func(off *core.Drawing) {
					off.SetFillColor(core.RGB(0x00aaff)).FillRect(0, 0, sv.Width, sv.Height)
				})
				sv.Draw(d, core.Bounds{Size: core.Size{Width: 64, Height: 64}})
			},
		}
	})

	firstImg := sv.OffscreenImage()
	if firstImg == nil || firstImg.Released() {
		t.Fatal("Scope-backed SubViewport did not create an active *core.OffscreenImage")
	}

	// Repeated resizes dispose prior image child scope cleanly and release prior OffscreenImage.
	prevImg := firstImg
	for i := range 25 {
		w := float32(32 + (i%5)*8 + 4)
		h := float32(32 + (i%4)*8 + 4)
		sv.Resize(w, h)
		if !sv.Render(func(off *core.Drawing) {
			off.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, w, h)
		}) {
			t.Fatalf("resize %d: Render returned false", i)
		}
		cur := sv.OffscreenImage()
		if cur == nil || cur.Released() {
			t.Fatalf("resize %d: active OffscreenImage missing", i)
		}
		if cur == prevImg {
			t.Fatalf("resize %d: expected fresh OffscreenImage in child scope on size change", i)
		}
		if !prevImg.Released() {
			t.Fatalf("resize %d: previous OffscreenImage was not released on resize", i)
		}
		prevImg = cur
	}

	// Disposing parent scope automatically closes the SubViewport and releases OffscreenImage.
	childScope.Dispose()
	if !sv.Closed() {
		t.Fatal("SubViewport not closed after owning Scope disposal")
	}
	if !prevImg.Released() {
		t.Fatal("OffscreenImage not released after owning Scope disposal")
	}
	if !sv.ImageSource().Empty() {
		t.Fatal("ImageSource() must be empty after Scope disposal")
	}
	// Post-disposal calls must be safe no-ops (no panic!).
	if sv.Render(func(d *core.Drawing) { t.Error("callback must not run after disposal") }) {
		t.Fatal("Render returned true after Scope disposal")
	}
	sv.Resize(64, 64)
	sv.MarkDirty()
	sv.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 32, Height: 32}})
	sv.Close()
	sv.Close()

	// Creating a SubViewport with an already-disposed Scope starts closed safely.
	svDisposed := scene.NewSubViewportWithScope(childScope, 32, 32)
	if !svDisposed.Closed() || svDisposed.Render(func(d *core.Drawing) {}) {
		t.Fatal("NewSubViewportWithScope on disposed scope should start closed")
	}

	// Manual idempotent Close() releases OffscreenImage before Scope disposal.
	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		sv2 := scene.NewSubViewportWithScope(cx, 20, 20)
		sv2.Render(func(off *core.Drawing) { off.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, 20, 20) })
		img2 := sv2.OffscreenImage()
		if img2 == nil || img2.Released() {
			t.Fatal("sv2 OffscreenImage not active")
		}
		sv2.Close()
		sv2.Close()
		if !img2.Released() || !sv2.Closed() || !sv2.ImageSource().Empty() {
			t.Fatal("manual Close() did not release sv2 cleanly")
		}
		return core.View{}
	})
}

func TestSubViewportToLocalAndToWorld(t *testing.T) {
	sv := scene.NewSubViewport(160, 90)
	dst := core.Bounds{
		Origin: core.Point{X: 100, Y: 50},
		Size:   core.Size{Width: 320, Height: 180}, // 2x stretched & offset
	}

	// Top-left, center, quarter, and bottom-right corners.
	cases := []struct {
		parent core.Point
		want   core.Point
	}{
		{core.Point{X: 100, Y: 50}, core.Point{X: 0, Y: 0}},
		{core.Point{X: 260, Y: 140}, core.Point{X: 80, Y: 45}},
		{core.Point{X: 180, Y: 95}, core.Point{X: 40, Y: 22.5}},
		{core.Point{X: 420, Y: 230}, core.Point{X: 160, Y: 90}},
	}
	for _, tc := range cases {
		got, ok := sv.ToLocal(dst, tc.parent)
		if !ok {
			t.Fatalf("ToLocal(%v) returned ok=false", tc.parent)
		}
		if !(math.Abs(float64(got.X-tc.want.X)) <= 1e-3) || !(math.Abs(float64(got.Y-tc.want.Y)) <= 1e-3) {
			t.Fatalf("ToLocal(%v) = %v, want %v", tc.parent, got, tc.want)
		}
	}

	// ToWorld maps through camera without mutating camera.Width/Height.
	cam := &tilemap.Camera{X: 500, Y: 300, Width: 10, Height: 10, Zoom: 2}
	// Center of dst -> local (80, 45) = camera center -> world (500, 300).
	worldCenter, ok := sv.ToWorld(dst, core.Point{X: 260, Y: 140}, cam)
	if !ok || !(math.Abs(float64(worldCenter.X-500)) <= 1e-3) || !(math.Abs(float64(worldCenter.Y-300)) <= 1e-3) {
		t.Fatalf("ToWorld(center) = (%v, %v), want ((500, 300), true)", worldCenter, ok)
	}
	// +20 local pts at zoom 2 -> +10 world pts: parent (260+40, 140) -> local (100, 45) -> world (510, 300).
	worldOff, ok := sv.ToWorld(dst, core.Point{X: 300, Y: 140}, cam)
	if !ok || !(math.Abs(float64(worldOff.X-510)) <= 1e-3) || !(math.Abs(float64(worldOff.Y-300)) <= 1e-3) {
		t.Fatalf("ToWorld(offset) = (%v, %v), want ((510, 300), true)", worldOff, ok)
	}
	if cam.Width != 10 || cam.Height != 10 {
		t.Fatalf("ToWorld mutated camera dimensions to (%v, %v)", cam.Width, cam.Height)
	}

	// Outside, degenerate, non-finite, nil, and closed inputs return false.
	rejects := []struct {
		name string
		sv   *scene.SubViewport
		b    core.Bounds
		p    core.Point
	}{
		{"outside_left", sv, dst, core.Point{X: 99.9, Y: 100}},
		{"outside_right", sv, dst, core.Point{X: 420.1, Y: 100}},
		{"outside_top", sv, dst, core.Point{X: 200, Y: 49.9}},
		{"outside_bottom", sv, dst, core.Point{X: 200, Y: 230.1}},
		{"empty_dst", sv, core.Bounds{}, core.Point{X: 0, Y: 0}},
		{"neg_dst", sv, core.Bounds{Size: core.Size{Width: -10, Height: 10}}, core.Point{X: 0, Y: 0}},
		{"nan_point", sv, dst, core.Point{X: core.Points(math.NaN()), Y: 100}},
		{"inf_point", sv, dst, core.Point{X: core.Points(math.Inf(1)), Y: 100}},
		{"nan_bounds", sv, core.Bounds{Origin: core.Point{X: core.Points(math.NaN())}, Size: core.Size{Width: 10, Height: 10}}, core.Point{X: 5, Y: 5}},
		{"nil_sv", nil, dst, core.Point{X: 200, Y: 100}},
	}
	for _, r := range rejects {
		if got, ok := r.sv.ToLocal(r.b, r.p); ok {
			t.Errorf("%s: ToLocal returned (%v, true), want false", r.name, got)
		}
	}

	sv.Close()
	if got, ok := sv.ToLocal(dst, core.Point{X: 260, Y: 140}); ok {
		t.Fatalf("closed SubViewport ToLocal returned (%v, true), want false", got)
	}
}

func TestSubViewportScaleSupersamplingAndDownsampling(t *testing.T) {
	runCase := func(t *testing.T, cx *core.Scope, scale float32, wantPW, wantPH int) {
		t.Helper()
		var sv *scene.SubViewport
		if cx != nil {
			sv = scene.NewSubViewportWithScope(cx, 32, 24)
		} else {
			sv = scene.NewSubViewport(32, 24)
		}
		sv.Scale = scale
		sv.Filter = scene.SubViewportFilterNearest

		if !sv.Render(func(d *core.Drawing) {
			// Blue full background, red top-left quadrant, green bottom-right quadrant.
			d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 32, 24)
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 16, 12)
			d.SetFillColor(core.RGB(0x00ff00)).FillRect(16, 12, 16, 12)
		}) {
			t.Fatal("Render returned false")
		}

		src := sv.ImageSource()
		if src.Empty() || src.Offscreen == nil {
			t.Fatal("ImageSource empty after Render")
		}
		if pw, ph := src.Offscreen.PixelSize(); pw != wantPW || ph != wantPH {
			t.Fatalf("PixelSize() = %dx%d, want %dx%d", pw, ph, wantPW, wantPH)
		}

		dst := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 32, Height: 24}}
		d := core.NewDrawing(nil)
		sv.Draw(d, dst)
		img := renderTransitionDrawing(t, d, 32, 24)

		// Verify full [0..32, 0..24] logical coverage regardless of backing pixel scale.
		assertPixelNear(t, img, 4, 4, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 4, "top-left red")
		assertPixelNear(t, img, 28, 4, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 4, "top-right blue")
		assertPixelNear(t, img, 4, 20, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 4, "bottom-left blue")
		assertPixelNear(t, img, 28, 20, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 4, "bottom-right green")

		// ToLocal and ToWorld remain in logical [0..32, 0..24] independent of Scale.
		dstScaled := core.Bounds{Origin: core.Point{X: 10, Y: 20}, Size: core.Size{Width: 64, Height: 48}}
		local, ok := sv.ToLocal(dstScaled, core.Point{X: 42, Y: 44})
		if !ok || !(math.Abs(float64(local.X-16)) <= 1e-3) || !(math.Abs(float64(local.Y-12)) <= 1e-3) {
			t.Fatalf("ToLocal(center) = (%v, %v), want ((16, 12), true)", local, ok)
		}
		cam := &tilemap.Camera{X: 100, Y: 50, Zoom: 1}
		world, ok := sv.ToWorld(dstScaled, core.Point{X: 42, Y: 44}, cam)
		if !ok || !(math.Abs(float64(world.X-100)) <= 1e-3) || !(math.Abs(float64(world.Y-50)) <= 1e-3) {
			t.Fatalf("ToWorld(center) = (%v, %v), want ((100, 50), true)", world, ok)
		}
		sv.Close()
	}

	t.Run("standalone_2x", func(t *testing.T) { runCase(t, nil, 2.0, 64, 48) })
	t.Run("standalone_0.5x", func(t *testing.T) { runCase(t, nil, 0.5, 16, 12) })

	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		t.Run("scoped_2x", func(t *testing.T) { runCase(t, cx, 2.0, 64, 48) })
		t.Run("scoped_0.5x", func(t *testing.T) { runCase(t, cx, 0.5, 16, 12) })
		return core.View{}
	})
}

func TestSubViewportScopeRebindExternalInvalidationAndCleanupIsolation(t *testing.T) {
	var scopeA, scopeB, parentScope *core.Scope
	var sv *scene.SubViewport
	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		parentScope = cx
		scopeA = cx.Child()
		scopeB = cx.Child()
		sv = scene.NewSubViewportWithScope(scopeA, 24, 24)
		return core.View{}
	})

	// 1. Render on scopeA (red).
	if !sv.Render(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 24, 24)
	}) {
		t.Fatal("initial render on scopeA returned false")
	}
	imgA := sv.OffscreenImage()
	if imgA == nil || imgA.Released() {
		t.Fatal("expected active OffscreenImage on scopeA")
	}

	// 2. External OffscreenImage.Invalidate() (simulating FontsChanged / RegisterFont)
	// must NOT blank out ImageSource() or Draw().
	imgA.Invalidate()
	dAfterExtInv := core.NewDrawing(nil)
	sv.Draw(dAfterExtInv, core.Bounds{Size: core.Size{Width: 24, Height: 24}})
	pxAfterExtInv := renderTransitionDrawing(t, dAfterExtInv, 24, 24)
	assertPixelNear(t, pxAfterExtInv, 12, 12, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 3, "preserved after external Invalidate")

	// 3. Rebind sv.Scope from scopeA -> scopeB and render green.
	// Detaching scopeA must NOT wipe pendingDraw or close sv!
	sv.Scope = scopeB
	if !sv.Dirty() {
		t.Fatal("Dirty() must be true after changing Scope")
	}
	if !sv.Render(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, 24, 24)
	}) {
		t.Fatal("render after rebinding to scopeB returned false")
	}
	if !imgA.Released() {
		t.Fatal("previous OffscreenImage on scopeA was not released on rebind")
	}
	imgB := sv.OffscreenImage()
	if imgB == nil || imgB.Released() || imgB == imgA {
		t.Fatal("expected fresh active OffscreenImage on scopeB")
	}
	// Disposing old scopeA must NOT close the viewport now owned by scopeB!
	scopeA.Dispose()
	if sv.Closed() || imgB.Released() {
		t.Fatal("disposing previous scopeA closed rebound SubViewport on scopeB")
	}
	dB := core.NewDrawing(nil)
	sv.Draw(dB, core.Bounds{Size: core.Size{Width: 24, Height: 24}})
	pxB := renderTransitionDrawing(t, dB, 24, 24)
	assertPixelNear(t, pxB, 12, 12, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 3, "rendered green after rebind to scopeB")

	// 4. Releasing underlying offImg externally makes Dirty() true (matching shouldRender).
	imgB.Release()
	if !sv.Dirty() {
		t.Fatal("Dirty() must be true when underlying OffscreenImage is externally released")
	}

	// 5. Rebind sv.Scope from scopeB -> nil (standalone) and render blue.
	// Detaching scopeB must NOT wipe pendingDraw or close sv!
	sv.Scope = nil
	if !sv.Render(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 24, 24)
	}) {
		t.Fatal("render after rebinding to nil Scope returned false")
	}
	scopeB.Dispose()
	if sv.Closed() {
		t.Fatal("disposing previous scopeB closed standalone SubViewport")
	}
	dStandalone := core.NewDrawing(nil)
	sv.Draw(dStandalone, core.Bounds{Size: core.Size{Width: 24, Height: 24}})
	pxStandalone := renderTransitionDrawing(t, dStandalone, 24, 24)
	assertPixelNear(t, pxStandalone, 12, 12, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 3, "rendered blue after rebind to nil Scope")

	// 6. Verify child-scope cleanup isolation: creating and closing many viewports on parentScope
	// leaves parentScope live and clean without closing sibling viewports.
	liveSV := scene.NewSubViewportWithScope(parentScope, 16, 16)
	liveSV.Render(func(d *core.Drawing) { d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, 16, 16) })
	for range 20 {
		tmp := scene.NewSubViewportWithScope(parentScope, 16, 16)
		tmp.Render(func(d *core.Drawing) { d.SetFillColor(core.RGB(0x112233)).FillRect(0, 0, 16, 16) })
		tmp.Close()
	}
	if liveSV.Closed() || liveSV.OffscreenImage() == nil || liveSV.OffscreenImage().Released() {
		t.Fatal("closing sibling SubViewports affected live SubViewport on parentScope")
	}
}
