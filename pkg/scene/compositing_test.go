package scene_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makeWhiteSquareAtlas() *sprite.Atlas {
	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for y := range 20 {
		for x := range 20 {
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	return &sprite.Atlas{
		Image: core.ImageSource{Pixels: img, Version: 1},
		Frames: map[string]sprite.Frame{
			"box": {Name: "box", X: 0, Y: 0, W: 20, H: 20, Width: 20, Height: 20},
		},
	}
}

func TestCanvasGroupPreventsDoubleBlendingAndSupportsTintBlendColorMatrixShader(t *testing.T) {
	// 1. Overlapping rects inside CanvasGroup{Alpha: 0.5} vs direct Alpha 0.5 without isolation.
	// Rect A: [4..24, 4..24], Rect B: [12..32, 4..24] -> overlap at [12..24, 4..24].
	cg := scene.NewCanvasGroup(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff0000)).FillRect(4, 4, 20, 20)
		d.SetFillColor(core.RGB(0xff0000)).FillRect(12, 4, 20, 20)
	}).SetAlpha(0.5)

	dIso := core.NewDrawing(nil)
	cg.Render(dIso)

	imgIso := renderTransitionDrawing(t, dIso, 40, 32)
	// Non-overlap (6, 14) and overlap (18, 14) must BOTH have uniform ~0.5 alpha (~128)!
	pNonOverlap := imgIso.RGBAAt(6, 14)
	pOverlap := imgIso.RGBAAt(18, 14)
	if !(math.Abs(float64(pNonOverlap.A)-128) <= 4) {
		t.Fatalf("CanvasGroup non-overlap alpha = %v, want ~128", pNonOverlap)
	}
	if !(math.Abs(float64(pOverlap.A)-128) <= 4) {
		t.Fatalf("CanvasGroup overlap alpha = %v, want uniform ~128 (no double-blending!)", pOverlap)
	}
	if !(math.Abs(float64(pOverlap.A)-float64(pNonOverlap.A)) <= 2) {
		t.Fatalf("CanvasGroup overlap alpha %d differs from non-overlap %d", pOverlap.A, pNonOverlap.A)
	}

	// Contrast: without CanvasGroup, two overlapping 0.5-alpha rects double-blend to ~0.75 (~191)!
	dDirect := core.NewDrawing(nil)
	dDirect.SetAlpha(0.5).SetFillColor(core.RGB(0xff0000)).FillRect(4, 4, 20, 20)
	dDirect.SetAlpha(0.5).SetFillColor(core.RGB(0xff0000)).FillRect(12, 4, 20, 20)
	imgDirect := renderTransitionDrawing(t, dDirect, 40, 32)
	if p := imgDirect.RGBAAt(18, 14); p.A < 180 {
		t.Fatalf("expected non-isolated overlap to double-blend to ~191, got %v", p)
	}

	// 2. Verify CanvasGroup with overlapping Sprites (Batch inside CanvasGroup.Items) + HitTest!
	atlas := makeWhiteSquareAtlas()
	s1 := sprite.NewSprite(atlas.Frames["box"])
	s1.X, s1.Y = 4, 4
	s2 := sprite.NewSprite(atlas.Frames["box"])
	s2.X, s2.Y, s2.Z = 12, 4, 1
	batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s1, &s2}}

	cgSprites := scene.NewCanvasGroup(nil).SetAlpha(0.5)
	cgSprites.AddBatch(batch)

	layer := scene.NewLayer("actors", scene.SpaceScreen, 0)
	layer.AddCanvasGroup(cgSprites)
	sc := scene.NewScene(nil)
	sc.AddLayer(layer)

	// HitTest reaches sprites inside CanvasGroup.Items in reverse Z order.
	if hit, ok := sc.HitTest(core.Point{X: 18, Y: 14}); !ok || hit.Sprite != &s2 {
		t.Fatalf("HitTest inside CanvasGroup = (%v, %v), want s2", hit, ok)
	}
	dSprites := core.NewDrawing(nil)
	sc.Draw(dSprites)
	if len(dSprites.Ops) == 0 {
		t.Fatal("CanvasGroup with sprite batch recorded 0 ops")
	}
	// Verify offscreen ID uses reserved top-4-bit prefix 1<<63.
	const top4Mask uint64 = 0xF << 60
	const wantCGPrefix uint64 = 1 << 63
	foundOff := false
	for _, img := range dSprites.Images {
		if img.Offscreen != nil {
			foundOff = true
			if got := img.Offscreen.ID & top4Mask; got != wantCGPrefix {
				t.Fatalf("CanvasGroup offscreen ID prefix = %#x, want %#x", got, wantCGPrefix)
			}
		}
	}
	if !foundOff {
		t.Fatal("CanvasGroup did not emit an OffscreenCanvas image")
	}

	// 3. Layer.Isolate prevents double-blending when Layer.Opacity < 1.
	isoLayer := scene.NewLayer("iso", scene.SpaceScreen, 0).SetOpacity(0.5)
	isoLayer.Isolate = true
	isoLayer.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x00ff00)).FillRect(4, 4, 20, 20)
		d.SetFillColor(core.RGB(0x00ff00)).FillRect(12, 4, 20, 20)
	}))
	scIso := scene.NewScene(nil)
	scIso.AddLayer(isoLayer)
	dLayerIso := core.NewDrawing(nil)
	scIso.Draw(dLayerIso)
	imgLayerIso := renderTransitionDrawing(t, dLayerIso, 40, 32)
	if p := imgLayerIso.RGBAAt(18, 14); !(math.Abs(float64(p.A)-128) <= 4) {
		t.Fatalf("Layer.Isolate overlap alpha = %v, want uniform ~128", p)
	}

	// 4. CanvasGroup Tint and additive Blend (CompositeLighter).
	dBlend := core.NewDrawing(nil)
	dBlend.SetFillColor(core.RGB(0x000080)).FillRect(0, 0, 32, 32)
	cgTint := scene.NewCanvasGroup(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xffffff)).FillRect(4, 4, 16, 16)
	})
	cgTint.Tint = core.RGB(0xff0000)
	cgTint.Blend = core.CompositeLighter
	cgTint.Render(dBlend)
	imgBlend := renderTransitionDrawing(t, dBlend, 32, 32)
	// Red tinted white (255,0,0) added onto dark blue (0,0,128) -> (255, 0, 128, 255).
	pBlend := imgBlend.RGBAAt(10, 10)
	if pBlend.R < 245 || pBlend.G > 5 || pBlend.B < 120 || pBlend.A != 255 {
		t.Fatalf("CanvasGroup Tint+Lighter pixel = %v, want ~(255,0,128,255)", pBlend)
	}

	// 5. CanvasGroup ColorMatrix (Invert) and custom ShaderPaint.
	if supportsWindowlessCanvasShaders(t) {
		inv := sprite.Invert()
		cgCM := scene.NewCanvasGroup(func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xff2828)).FillRect(4, 4, 16, 16)
		})
		cgCM.ColorMatrix = &inv
		dCM := core.NewDrawing(nil)
		cgCM.Render(dCM)
		imgCM := renderTransitionDrawing(t, dCM, 28, 28)
		pCM := imgCM.RGBAAt(10, 10)
		if pCM.R > 5 || pCM.G < 205 || pCM.B < 205 || pCM.A != 255 {
			t.Fatalf("CanvasGroup ColorMatrix(Invert) pixel = %v, want ~(0,215,215,255)", pCM)
		}

		// Custom SetShader swapping R and B channels of image0.
		prog, err := core.CompileShader(`package main
func Fragment(dst vec4, pos vec2) vec4 {
	c := image0At(dst.xy)
	return vec4(c.b, c.g, c.r, c.a)
}
`)
		if err != nil {
			t.Fatalf("CompileShader: %v", err)
		}
		paint := prog.Paint(nil)
		cgSh := scene.NewCanvasGroup(func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(4, 4, 16, 16)
		})
		cgSh.Shader = &paint
		dSh := core.NewDrawing(nil)
		cgSh.Render(dSh)
		imgSh := renderTransitionDrawing(t, dSh, 28, 28)
		pSh := imgSh.RGBAAt(10, 10)
		if pSh.R > 5 || pSh.G > 5 || pSh.B < 245 || pSh.A != 255 {
			t.Fatalf("CanvasGroup custom Shader pixel = %v, want ~(0,0,255,255)", pSh)
		}
	}

	// 6. Nested CanvasGroups have distinct offscreen IDs and preserve prefix 1<<63.
	inner := scene.NewCanvasGroup(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x00ff00)).FillRect(6, 6, 12, 12)
	}).SetAlpha(0.5)
	outer := scene.NewCanvasGroup(nil).SetAlpha(0.5)
	outer.AddCanvasGroup(inner)

	dNested := core.NewDrawing(nil)
	outer.Render(dNested)
	var outerID, innerID uint64
	if len(dNested.Images) > 0 && dNested.Images[0].Offscreen != nil {
		outerOff := dNested.Images[0].Offscreen
		outerID = outerOff.ID
		if outerOff.Drawing != nil && len(outerOff.Drawing.Images) > 0 && outerOff.Drawing.Images[0].Offscreen != nil {
			innerID = outerOff.Drawing.Images[0].Offscreen.ID
		}
	}
	if outerID == 0 || innerID == 0 || outerID == innerID {
		t.Fatalf("nested CanvasGroups must have distinct non-zero offscreen IDs, got outer=%#x inner=%#x", outerID, innerID)
	}
	if (outerID&top4Mask) != wantCGPrefix || (innerID&top4Mask) != wantCGPrefix {
		t.Fatalf("nested CanvasGroup prefixes = (%#x, %#x), want %#x", outerID&top4Mask, innerID&top4Mask, wantCGPrefix)
	}
	imgNested := renderTransitionDrawing(t, dNested, 24, 24)
	// 0.5 * 0.5 = 0.25 -> ~64 alpha.
	if p := imgNested.RGBAAt(10, 10); !(math.Abs(float64(p.A)-64) <= 5) {
		t.Fatalf("nested CanvasGroup pixel = %v, want ~64 alpha", p)
	}

	// 7. Edge cases: empty bounds, NaN bounds, zero alpha, negative bounds -> safe no-ops.
	for _, tc := range []struct {
		name string
		g    *scene.CanvasGroup
	}{
		{"nil", nil},
		{"empty_content", scene.NewCanvasGroup(func(d *core.Drawing) {})},
		{"zero_alpha", scene.NewCanvasGroup(func(d *core.Drawing) { d.FillRect(0, 0, 10, 10) }).SetAlpha(0)},
		{"nan_bounds", &scene.CanvasGroup{
			Draw:    func(d *core.Drawing) { d.FillRect(0, 0, 10, 10) },
			Bounds:  core.Bounds{Origin: core.Point{X: core.Points(math.NaN())}, Size: core.Size{Width: 10, Height: 10}},
			Visible: true,
		}},
		{"neg_bounds_auto_fallback", &scene.CanvasGroup{
			Draw:    func(d *core.Drawing) {},
			Bounds:  core.Bounds{Size: core.Size{Width: -5, Height: -5}},
			Visible: true,
		}},
	} {
		d := core.NewDrawing(nil)
		tc.g.Render(d)
		if len(d.Ops) != 0 {
			t.Fatalf("%s: expected 0 ops, got %d", tc.name, len(d.Ops))
		}
	}
}

func TestCachedGroupAndLayerCacheAsTextureLifecycleAndPixels(t *testing.T) {
	// 1. Standalone CachedGroup (Scope == nil): invokes callback ONCE across 5 draws,
	// re-invokes once after Invalidate(), bounds/scale/content-version change, and Release().
	calls := 0
	fillColor := core.RGB(0xff0000)
	cg := scene.NewCachedGroup(nil, func(d *core.Drawing) {
		calls++
		d.SetFillColor(fillColor).FillRect(4, 4, 20, 20)
	})

	var firstOff *core.OffscreenCanvas
	for i := range 5 {
		d := core.NewDrawing(nil)
		cg.Render(d)
		if calls != 1 {
			t.Fatalf("draw %d: callback invoked %d times, want 1", i, calls)
		}
		if len(d.Images) != 1 || d.Images[0].Offscreen == nil {
			t.Fatalf("draw %d: expected 1 cached offscreen image", i)
		}
		if i == 0 {
			firstOff = d.Images[0].Offscreen
			img := renderTransitionDrawing(t, d, 32, 32)
			assertPixelNear(t, img, 12, 12, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 2, "cached red")
		} else if d.Images[0].Offscreen != firstOff {
			t.Fatalf("draw %d: offscreen snapshot changed without Invalidate", i)
		}
	}

	// Invalidate triggers exactly 1 re-record on next Render.
	fillColor = core.RGB(0x00ff00)
	cg.Invalidate()
	d2 := core.NewDrawing(nil)
	cg.Render(d2)
	if calls != 2 {
		t.Fatalf("after Invalidate: calls = %d, want 2", calls)
	}
	img2 := renderTransitionDrawing(t, d2, 32, 32)
	assertPixelNear(t, img2, 12, 12, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 2, "invalidated green")

	// Changing ContentVersion invalidates automatically.
	cg.ContentVersion = 2
	cg.Render(core.NewDrawing(nil))
	if calls != 3 {
		t.Fatalf("after ContentVersion change: calls = %d, want 3", calls)
	}
	// Changing Scale invalidates automatically.
	cg.Scale = 2
	cg.Render(core.NewDrawing(nil))
	if calls != 4 {
		t.Fatalf("after Scale change: calls = %d, want 4", calls)
	}
	// Changing explicit Bounds invalidates automatically.
	cg.Bounds = core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 32, Height: 32}}
	cg.Render(core.NewDrawing(nil))
	if calls != 5 {
		t.Fatalf("after Bounds change: calls = %d, want 5", calls)
	}
	// Repeated draw at same Bounds does NOT re-invoke.
	cg.Render(core.NewDrawing(nil))
	if calls != 5 {
		t.Fatalf("repeated draw with explicit Bounds: calls = %d, want 5", calls)
	}

	// Huge bounds clamp safely to <= 4096x4096.
	cgHuge := scene.NewCachedGroup(nil, func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 10, 10)
	})
	cgHuge.Bounds = core.Bounds{Size: core.Size{Width: 20000, Height: 12000}}
	dHuge := core.NewDrawing(nil)
	cgHuge.Render(dHuge)
	if len(dHuge.Images) != 1 || dHuge.Images[0].Offscreen == nil {
		t.Fatal("huge-bounds CachedGroup did not clamp and render")
	}
	if sz := dHuge.Images[0].Offscreen.Size; !(sz.Width <= 4096) || !(sz.Height <= 4096) {
		t.Fatalf("huge-bounds CachedGroup not clamped: got %v", sz)
	}

	// Release / Close are idempotent and allow safe re-draw afterwards.
	cg.Close()
	cg.Release()
	if cg.Cached() {
		t.Fatal("CachedGroup still reports Cached() after Close/Release")
	}
	cg.Render(core.NewDrawing(nil))
	if calls != 6 || !cg.Cached() {
		t.Fatalf("re-draw after Release: calls=%d cached=%v, want 6, true", calls, cg.Cached())
	}

	// 2. Scope-backed CachedGroup allocates a real *core.OffscreenImage and releases it on Close.
	var scopeOffImg *core.OffscreenImage
	scopeCalls := 0
	var scopeCG *scene.CachedGroup
	h := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scopeCG = scene.NewCachedGroup(cx, func(d *core.Drawing) {
			scopeCalls++
			d.SetFillColor(core.RGB(0x112233)).FillRect(0, 0, 24, 24)
		})
		scopeCG.Bounds = core.Bounds{Size: core.Size{Width: 24, Height: 24}}
		return core.Canvas{
			Style: core.Style{Width: core.Pt(32), Height: core.Pt(32)},
			Draw: func(d *core.Drawing, _ core.Size) {
				scopeCG.Render(d)
			},
		}
	})
	_ = h
	// Draw 4 additional times without invalidation.
	for range 4 {
		scopeCG.Render(core.NewDrawing(nil))
	}
	if scopeCalls != 1 {
		t.Fatalf("Scope-backed CachedGroup invoked callback %d times across 5 draws, want 1", scopeCalls)
	}
	scopeOffImg = scopeCG.OffscreenImage()
	if scopeOffImg == nil || scopeOffImg.Released() {
		t.Fatal("expected active *core.OffscreenImage when Scope != nil")
	}
	scopeCG.Close()
	if !scopeOffImg.Released() {
		t.Fatal("CachedGroup.Close did not release underlying *core.OffscreenImage")
	}

	// 3. Layer.CacheAsTexture in SpaceWorld: panning camera does NOT re-invoke subtree draw!
	layerCalls := 0
	cam := &tilemap.Camera{X: 20, Y: 20, Width: 64, Height: 64, Zoom: 1}
	layer := scene.NewLayer("static_bg", scene.SpaceWorld, 0)
	layer.CacheAsTexture = true
	layer.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		layerCalls++
		d.SetFillColor(core.RGB(0xff8800)).FillRect(10, 10, 20, 20)
	}))
	sc := scene.NewScene(cam)
	sc.AddLayer(layer)

	for step := range 5 {
		cam.X = float32(20 + step*3)
		sc.Draw(core.NewDrawing(nil))
	}
	if layerCalls != 1 {
		t.Fatalf("Layer.CacheAsTexture invoked callback %d times across 5 camera-panned draws, want 1", layerCalls)
	}
	layer.InvalidateCache()
	sc.Draw(core.NewDrawing(nil))
	if layerCalls != 2 {
		t.Fatalf("after Layer.InvalidateCache: layerCalls = %d, want 2", layerCalls)
	}
	sc.ReleaseCaches()
	sc.Draw(core.NewDrawing(nil))
	if layerCalls != 3 {
		t.Fatalf("after Scene.ReleaseCaches + redraw: layerCalls = %d, want 3", layerCalls)
	}
}

func TestBackBufferCopyMidFrameCaptureShaderAndHUD(t *testing.T) {
	if !supportsWindowlessCanvasShaders(t) {
		t.Skip("windowless canvas shaders unavailable on this platform")
	}

	// Invert RGB shader reading image0 (captured back buffer) at rect's screen coordinates.
	invertProg, err := core.CompileShader(`package main

var RectOrigin vec2

func Fragment(dst vec4, pos vec2) vec4 {
	c := image0At(RectOrigin + pos)
	a := clamp(c.a, 0.0, 1.0)
	if a <= 0.0001 {
		return vec4(0.0)
	}
	rgb := clamp(c.rgb/a, 0.0, 1.0)
	inv := vec3(1.0) - rgb
	return vec4(inv*a, a)
}
`)
	if err != nil {
		t.Fatalf("CompileShader: %v", err)
	}

	// 1. Viewport mode: BG layer + prior item -> BackBufferCopy -> DrawShader -> HUD layer on top.
	const w, h = 64, 48
	cam := &tilemap.Camera{X: w / 2, Y: h / 2, Width: w, Height: h, Zoom: 1}

	bg := scene.NewLayer("bg", scene.SpaceWorld, 0)
	bg.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		// Solid red background across the whole viewport.
		d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, w, h)
	}))

	world := scene.NewLayer("world", scene.SpaceWorld, 5)
	priorItem := scene.NewDrawable(func(d *core.Drawing) {
		// Yellow square at [10..34, 10..34] drawn BEFORE BackBufferCopy.
		d.SetFillColor(core.RGB(0xffff00)).FillRect(10, 10, 24, 24)
	})
	priorItem.Z = 0
	world.AddDrawable(priorItem)

	bbc := scene.NewBackBufferCopy(scene.BackBufferCopyViewport)
	bbc.Z = 5
	capturedEvent := false
	bbc.OnCapture = func(img core.ImageSource, bounds core.Bounds) {
		capturedEvent = !img.Empty() && bounds.Size.Width == w && bounds.Size.Height == h
	}
	world.AddBackBufferCopy(bbc)

	waterShader := scene.NewDrawable(func(d *core.Drawing) {
		src := bbc.Image()
		if src.Empty() {
			t.Error("BackBufferCopy.Image() was empty inside subsequent drawable")
			return
		}
		// Invert region [20..56, 16..42] (overlaps yellow at [20..34, 16..34] and red at [34..56, 16..42]).
		u := core.Uniforms{"RectOrigin": []float64{20, 16}}
		d.DrawShader(invertProg.Paint(u, src), 20, 16, 36, 26)
	})
	waterShader.Z = 10
	world.AddDrawable(waterShader)

	hud := scene.NewLayer("hud", scene.SpaceScreen, 10)
	hud.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		// Crisp magenta HUD bar at [40..60, 20..36] overlapping the inverted shader region!
		d.SetFillColor(core.RGB(0xff00ff)).FillRect(40, 20, 20, 16)
	}))

	sc := scene.NewScene(cam)
	sc.AddLayer(hud)
	sc.AddLayer(world)
	sc.AddLayer(bg)

	d := core.NewDrawing(nil)
	sc.Draw(d)

	if !capturedEvent {
		t.Fatal("BackBufferCopy.OnCapture was not invoked with viewport bounds")
	}
	img := renderTransitionDrawing(t, d, w, h)

	// Untouched red background outside shader region at (4, 4).
	assertPixelNear(t, img, 4, 4, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 3, "bg red outside shader")
	// Untouched yellow prior item outside shader region at (14, 14).
	assertPixelNear(t, img, 14, 14, color.RGBA{R: 255, G: 255, B: 0, A: 255}, 3, "prior yellow outside shader")
	// Inside shader over yellow at (26, 24) -> inverted yellow = blue (0, 0, 255)!
	assertPixelNear(t, img, 26, 24, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 4, "shader inverted yellow->blue")
	// Inside shader over red at (36, 24) -> inverted red = cyan (0, 255, 255)!
	assertPixelNear(t, img, 36, 24, color.RGBA{R: 0, G: 255, B: 255, A: 255}, 4, "shader inverted red->cyan")
	// HUD drawn AFTER shader at (48, 28) -> crisp untouched magenta (255, 0, 255)!
	assertPixelNear(t, img, 48, 28, color.RGBA{R: 255, G: 0, B: 255, A: 255}, 3, "crisp HUD on top")

	// 2. Multiple chained BackBufferCopy nodes in the same frame!
	// bbc1 captures red -> shader1 inverts [10..50, 10..40] to cyan ->
	// bbc2 captures cyan -> shader2 inverts [20..40, 15..35] BACK to red!
	bbc1 := scene.NewBackBufferCopy(scene.BackBufferCopyViewport)
	bbc1.Z = 1
	sh1 := scene.NewDrawable(func(d *core.Drawing) {
		u := core.Uniforms{"RectOrigin": []float64{10, 10}}
		d.DrawShader(invertProg.Paint(u, bbc1.Image()), 10, 10, 40, 30)
	})
	sh1.Z = 2
	bbc2 := scene.NewBackBufferCopy(scene.BackBufferCopyViewport)
	bbc2.Z = 3
	sh2 := scene.NewDrawable(func(d *core.Drawing) {
		u := core.Uniforms{"RectOrigin": []float64{20, 15}}
		d.DrawShader(invertProg.Paint(u, bbc2.Image()), 20, 15, 20, 20)
	})
	sh2.Z = 4

	chainLayer := scene.NewLayer("chain", scene.SpaceWorld, 5)
	chainLayer.AddBackBufferCopy(bbc1)
	chainLayer.AddDrawable(sh1)
	chainLayer.AddBackBufferCopy(bbc2)
	chainLayer.AddDrawable(sh2)

	scChain := scene.NewScene(cam)
	scChain.AddLayer(bg)
	scChain.AddLayer(chainLayer)

	dChain := core.NewDrawing(nil)
	scChain.Draw(dChain)

	id1 := bbc1.Image().Offscreen.ID
	id2 := bbc2.Image().Offscreen.ID
	const top4Mask uint64 = 0xF << 60
	const wantBBCPrefix uint64 = (1 << 63) | (1 << 60)
	if id1 == 0 || id2 == 0 || id1 == id2 {
		t.Fatalf("chained BackBufferCopy IDs must be distinct non-zero: id1=%#x id2=%#x", id1, id2)
	}
	if (id1&top4Mask) != wantBBCPrefix || (id2&top4Mask) != wantBBCPrefix {
		t.Fatalf("BackBufferCopy ID prefixes = (%#x, %#x), want %#x", id1&top4Mask, id2&top4Mask, wantBBCPrefix)
	}

	imgChain := renderTransitionDrawing(t, dChain, w, h)
	// Outside both shaders (4, 4): red.
	assertPixelNear(t, imgChain, 4, 4, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 3, "chain outside red")
	// Inside shader1 only (14, 20): cyan.
	assertPixelNear(t, imgChain, 14, 20, color.RGBA{R: 0, G: 255, B: 255, A: 255}, 4, "chain shader1 cyan")
	// Inside shader2 (30, 25): double-inverted back to red!
	assertPixelNear(t, imgChain, 30, 25, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 4, "chain shader2 back to red")

	// 3. BackBufferCopyRect mode: captures ONLY the requested sub-rect while keeping outside pixels intact.
	rectInvertProg, err := core.CompileShader(`package main
func Fragment(dst vec4, pos vec2) vec4 {
	c := image0At(pos)
	a := clamp(c.a, 0.0, 1.0)
	if a <= 0.0001 {
		return vec4(0.0)
	}
	rgb := clamp(c.rgb/a, 0.0, 1.0)
	return vec4((vec3(1.0)-rgb)*a, a)
}
`)
	if err != nil {
		t.Fatalf("CompileShader rect: %v", err)
	}
	bbcRect := scene.NewBackBufferCopyRect(core.Bounds{
		Origin: core.Point{X: 16, Y: 12},
		Size:   core.Size{Width: 24, Height: 20},
	})
	bbcRect.Z = 1
	rectSh := scene.NewDrawable(func(d *core.Drawing) {
		src := bbcRect.Image()
		if src.Size.Width != 24 || src.Size.Height != 20 {
			t.Errorf("BackBufferCopyRect size = %v, want 24x20", src.Size)
		}
		d.DrawShader(rectInvertProg.Paint(nil, src), 16, 12, 24, 20)
	})
	rectSh.Z = 2

	rectLayer := scene.NewLayer("rect_fx", scene.SpaceWorld, 5)
	rectLayer.AddBackBufferCopy(bbcRect)
	rectLayer.AddDrawable(rectSh)

	scRect := scene.NewScene(cam)
	scRect.AddLayer(bg)
	scRect.AddLayer(rectLayer)
	dRect := core.NewDrawing(nil)
	scRect.Draw(dRect)
	imgRect := renderTransitionDrawing(t, dRect, w, h)
	// Outside rect (4, 4): original red preserved!
	assertPixelNear(t, imgRect, 4, 4, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 3, "rect mode outside preserved")
	// Inside rect (24, 20): inverted to cyan!
	assertPixelNear(t, imgRect, 24, 20, color.RGBA{R: 0, G: 255, B: 255, A: 255}, 4, "rect mode inside inverted")

	// 4. BackBufferCopyDisabled is a no-op pass-through.
	bbcDis := scene.NewBackBufferCopy(scene.BackBufferCopyDisabled)
	disLayer := scene.NewLayer("dis", scene.SpaceWorld, 5)
	disLayer.AddBackBufferCopy(bbcDis)
	scDis := scene.NewScene(cam)
	scDis.AddLayer(bg)
	scDis.AddLayer(disLayer)
	dDis := core.NewDrawing(nil)
	scDis.Draw(dDis)
	if !bbcDis.Image().Empty() {
		t.Fatal("disabled BackBufferCopy must leave Image() empty")
	}
}

func TestBackBufferCopySkippedLayerPreservesScene(t *testing.T) {
	const w, h = 48, 36
	cam := &tilemap.Camera{X: 24, Y: 18, Zoom: 1, Width: w, Height: h}

	cases := []struct {
		name      string
		configure func(l *scene.Layer)
	}{
		{"opacity_zero", func(l *scene.Layer) { l.SetOpacity(0) }},
		{"transparent_tint", func(l *scene.Layer) { l.Tint = core.RGBA(0xff0000, 0) }},
		{"scale_zero", func(l *scene.Layer) { l.SetScale(0) }},
		{"nan_rotation", func(l *scene.Layer) { l.Rotation = float32(math.NaN()) }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bg := scene.NewLayer("bg", scene.SpaceWorld, 0)
			bg.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
				d.SetFillColor(core.RGB(0x22aa44)).FillRect(0, 0, w, h)
			}))

			skip := scene.NewLayer("skip", scene.SpaceWorld, 5)
			tc.configure(skip)
			bbc := scene.NewBackBufferCopy(scene.BackBufferCopyViewport)
			skip.AddBackBufferCopy(bbc)

			sc := scene.NewScene(cam)
			sc.AddLayer(bg)
			sc.AddLayer(skip)

			d := core.NewDrawing(nil)
			sc.Draw(d)
			if !bbc.Image().Empty() {
				t.Fatalf("%s: skipped layer must not capture BackBufferCopy", tc.name)
			}
			img := renderTransitionDrawing(t, d, w, h)
			assertPixelNear(t, img, 24, 18, color.RGBA{R: 0x22, G: 0xaa, B: 0x44, A: 255}, 3, tc.name+" prior bg preserved")
		})
	}
}

func TestCanvasGroupCyclicNoOverflowAndNestedSingleProbe(t *testing.T) {
	// 1. Cyclic CanvasGroup without explicit bounds (and with explicit bounds) must not overflow stack.
	cyclic := scene.NewCanvasGroup(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 12, 12)
	})
	cyclic.AddCanvasGroup(cyclic)
	d := core.NewDrawing(nil)
	cyclic.Render(d)

	cyclicExplicit := scene.NewCanvasGroup(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, 12, 12)
	})
	cyclicExplicit.Bounds = core.Bounds{Size: core.Size{Width: 12, Height: 12}}
	cyclicExplicit.AddCanvasGroup(cyclicExplicit)
	cyclicExplicit.Render(core.NewDrawing(nil))

	// 2. Cyclic CachedGroup without explicit bounds must not overflow stack.
	cyclicCache := scene.NewCachedGroup(nil, func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 12, 12)
	})
	cyclicCache.AddItem(scene.Item{CachedGroup: cyclicCache})
	cyclicCache.Render(core.NewDrawing(nil))

	// 3. Nested 3-level auto-bounded CanvasGroups invoke innermost Draw callback ONCE per Render.
	innerCalls := 0
	inner := scene.NewCanvasGroup(func(d *core.Drawing) {
		innerCalls++
		d.SetFillColor(core.RGB(0x3366ff)).FillRect(4, 4, 16, 16)
	})
	mid := scene.NewCanvasGroup(nil)
	mid.AddCanvasGroup(inner)
	outer := scene.NewCanvasGroup(nil)
	outer.AddCanvasGroup(mid)
	outer.SetAlpha(0.5)

	dNest := core.NewDrawing(nil)
	outer.Render(dNest)
	if innerCalls != 1 {
		t.Fatalf("3-level nested auto-bounded CanvasGroup invoked inner Draw %d times, want 1", innerCalls)
	}
	img := renderTransitionDrawing(t, dNest, 28, 28)
	assertPixelNear(t, img, 10, 10, color.RGBA{R: 26, G: 51, B: 128, A: 128}, 5, "nested auto-bounded pixel")
}

func TestBackBufferCopyDrawLitAndDrawLitRange(t *testing.T) {
	const w, h = 64, 48
	cam := &tilemap.Camera{X: 32, Y: 24, Zoom: 1, Width: w, Height: h}

	invertProg, err := core.CompileShader(`package main
func Fragment(dst vec4, pos vec2) vec4 {
	c := image0At(pos)
	a := clamp(c.a, 0.0, 1.0)
	if a <= 0.0001 {
		return vec4(0.0)
	}
	rgb := clamp(c.rgb/a, 0.0, 1.0)
	return vec4((vec3(1.0)-rgb)*a, a)
}
`)
	if err != nil {
		t.Fatalf("CompileShader: %v", err)
	}

	makeLitScene := func() (*scene.Scene, *scene.BackBufferCopy) {
		bg := scene.NewLayer("world", scene.SpaceWorld, 0)
		bg.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, w, h)
		}))

		fx := scene.NewLayer("fx", scene.SpaceScreen, 5)
		bbc := scene.NewBackBufferCopy(scene.BackBufferCopyViewport)
		bbc.Z = 1
		fx.AddBackBufferCopy(bbc)
		sh := scene.NewDrawable(func(d *core.Drawing) {
			src := bbc.Image()
			if src.Empty() {
				t.Error("DrawLit BackBufferCopy.Image() is empty")
				return
			}
			d.DrawShader(invertProg.Paint(nil, src), 8, 8, 24, 24)
		})
		sh.Z = 2
		fx.AddDrawable(sh)

		hud := scene.NewLayer("hud", scene.SpaceScreen, 10)
		hud.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0x00ff00)).FillRect(40, 8, 16, 16)
		}))

		sc := scene.NewScene(cam)
		sc.AddLayer(bg)
		sc.AddLayer(fx)
		sc.AddLayer(hud)
		return sc, bbc
	}

	// DrawLit: darken world by multiplying with red (leaves red = (255,0,0)), then BBC shader inverts red -> cyan!
	scLit, bbcLit := makeLitScene()
	dLit := core.NewDrawing(nil)
	scLit.DrawLit(dLit, func(dst *core.Drawing, _ uint32) {
		dst.Save()
		dst.SetComposite(core.CompositeMultiply)
		dst.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, w, h)
		dst.Restore()
	})
	if bbcLit.Image().Empty() {
		t.Fatal("DrawLit did not capture BackBufferCopy")
	}
	imgLit := renderTransitionDrawing(t, dLit, w, h)
	assertPixelNear(t, imgLit, 4, 4, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 4, "DrawLit prior red")
	assertPixelNear(t, imgLit, 16, 16, color.RGBA{R: 0, G: 255, B: 255, A: 255}, 5, "DrawLit shader inverted cyan")
	assertPixelNear(t, imgLit, 48, 16, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 3, "DrawLit crisp HUD")

	// DrawLitRange (splitZ=true)
	scRange, bbcRange := makeLitScene()
	dRange := core.NewDrawing(nil)
	scRange.DrawLitRange(dRange, true, func(dst *core.Drawing, _ scene.LitRange) {
		dst.Save()
		dst.SetComposite(core.CompositeMultiply)
		dst.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, w, h)
		dst.Restore()
	})
	if bbcRange.Image().Empty() {
		t.Fatal("DrawLitRange did not capture BackBufferCopy")
	}
	imgRange := renderTransitionDrawing(t, dRange, w, h)
	assertPixelNear(t, imgRange, 4, 4, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 4, "DrawLitRange prior blue")
	assertPixelNear(t, imgRange, 16, 16, color.RGBA{R: 255, G: 255, B: 0, A: 255}, 5, "DrawLitRange shader inverted yellow")
	assertPixelNear(t, imgRange, 48, 16, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 3, "DrawLitRange crisp HUD")
}

func TestBackBufferCopyNonReplayablePaddingAndSemiTransparentNoDoubleBlend(t *testing.T) {
	// 1. Non-replayable prior drawing (SetShader) + Padding > 0 (negative x0/y0) preserves pixels cleanly.
	solidProg, err := core.CompileShader(`package main
func Fragment(dst vec4, pos vec2) vec4 {
	return vec4(0.8, 0.2, 0.4, 1.0)
}
`)
	if err != nil {
		t.Fatalf("CompileShader solid: %v", err)
	}
	const w, h = 48, 36
	cam := &tilemap.Camera{X: 24, Y: 18, Zoom: 1, Width: w, Height: h}

	bg := scene.NewLayer("bg", scene.SpaceScreen, 0)
	bg.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		d.Save()
		d.SetShader(solidProg.Paint(nil))
		d.SetFillColor(core.RGB(0xffffff)).FillRect(4, 4, 32, 24)
		d.Restore()
	}))
	bbcPad := scene.NewBackBufferCopy(scene.BackBufferCopyViewport)
	bbcPad.Padding = 6 // x0 = -6, y0 = -6
	fx := scene.NewLayer("fx", scene.SpaceScreen, 1)
	fx.AddBackBufferCopy(bbcPad)

	sc := scene.NewScene(cam)
	sc.AddLayer(bg)
	sc.AddLayer(fx)
	d := core.NewDrawing(nil)
	sc.Draw(d)
	if bbcPad.Image().Empty() {
		t.Fatal("non-replayable padded BackBufferCopy did not capture")
	}
	img := renderTransitionDrawing(t, d, w, h)
	if p := img.RGBAAt(16, 16); p.A < 250 {
		t.Fatalf("non-replayable padded BackBufferCopy pixel = %v, want opaque", p)
	}

	// 2. Unsized non-replayable BackBufferCopyRect with huge coords clamps safely without dropping drawing.
	bbcHuge := scene.NewBackBufferCopyRect(core.Bounds{
		Origin: core.Point{X: -10, Y: -10},
		Size:   core.Size{Width: 6000, Height: 6000},
	})
	dHuge := core.NewDrawing(nil)
	bbcHuge.Capture(dHuge, core.Size{}, func(sub *core.Drawing) {
		sub.Save()
		sub.SetShader(solidProg.Paint(nil))
		sub.SetFillColor(core.RGB(0xffffff)).FillRect(4, 4, 24, 24)
		sub.Restore()
	})
	if bbcHuge.Image().Empty() {
		t.Fatal("huge BackBufferCopyRect did not capture")
	}
	if !(bbcHuge.Image().Size.Width <= 4096) || !(bbcHuge.Image().Size.Height <= 4096) {
		t.Fatalf("huge BackBufferCopyRect was not clamped: %v", bbcHuge.Image().Size)
	}

	// 3. Semi-transparent (Alpha: 0.5) prior content before BackBufferCopy in Viewport, Rect, and chained modes
	//    must have uniform ~128 alpha (zero double-blending!).
	semiBG := scene.NewLayer("semi", scene.SpaceScreen, 0)
	semiBG.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		d.Save()
		d.SetAlpha(0.5)
		d.SetFillColor(core.RGB(0xff0000)).FillRect(4, 4, 36, 28)
		d.Restore()
	}))
	for _, tc := range []struct {
		name  string
		setup func(*scene.Layer)
	}{
		{"viewport", func(l *scene.Layer) {
			l.AddBackBufferCopy(scene.NewBackBufferCopy(scene.BackBufferCopyViewport))
		}},
		{"rect", func(l *scene.Layer) {
			l.AddBackBufferCopy(scene.NewBackBufferCopyRect(core.Bounds{
				Origin: core.Point{X: 8, Y: 8},
				Size:   core.Size{Width: 20, Height: 16},
			}))
		}},
		{"chained", func(l *scene.Layer) {
			b1 := scene.NewBackBufferCopy(scene.BackBufferCopyViewport)
			b1.Z = 1
			b2 := scene.NewBackBufferCopy(scene.BackBufferCopyViewport)
			b2.Z = 2
			l.AddBackBufferCopy(b1)
			l.AddBackBufferCopy(b2)
		}},
	} {
		t.Run("semi_"+tc.name, func(t *testing.T) {
			l := scene.NewLayer("bbc", scene.SpaceScreen, 5)
			tc.setup(l)
			scSemi := scene.NewScene(cam)
			scSemi.AddLayer(semiBG)
			scSemi.AddLayer(l)
			dSemi := core.NewDrawing(nil)
			scSemi.Draw(dSemi)
			imgSemi := renderTransitionDrawing(t, dSemi, w, h)
			// Inside rect (16, 16) and outside rect (6, 6) both must be ~128 alpha (NOT ~191 double-blended!).
			assertPixelNear(t, imgSemi, 16, 16, color.RGBA{R: 128, G: 0, B: 0, A: 128}, 5, tc.name+" inside")
			assertPixelNear(t, imgSemi, 6, 6, color.RGBA{R: 128, G: 0, B: 0, A: 128}, 5, tc.name+" outside")
		})
	}
}

func TestLayerCacheAsTextureDepthSortReleaseCachesSameFrameIDsAndWorldCamera(t *testing.T) {
	// 1. Layer.CacheAsTexture preserves DepthSort = SortY (lower Y drawn behind higher Y).
	lSort := scene.NewLayer("ysort_cache", scene.SpaceScreen, 0)
	lSort.CacheAsTexture = true
	lSort.DepthSort = scene.SortY
	top := scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(4, 4, 20, 20)
	})
	top.Y = 30 // higher Y -> drawn on top!
	bottom := scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff0000)).FillRect(4, 4, 20, 20)
	})
	bottom.Y = 10 // lower Y -> drawn behind!
	// Add higher Y FIRST so without SortY red would overwrite blue.
	lSort.AddDrawable(top)
	lSort.AddDrawable(bottom)

	scSort := scene.NewScene(nil)
	scSort.AddLayer(lSort)
	dSort := core.NewDrawing(nil)
	scSort.Draw(dSort)
	imgSort := renderTransitionDrawing(t, dSort, 28, 28)
	assertPixelNear(t, imgSort, 12, 12, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 3, "SortY cached layer blue on top")

	// 2. Scene.ReleaseCaches recurses into nested CachedGroup inside CanvasGroup.
	var scope *core.Scope
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		return core.View{}
	})
	nestedCached := scene.NewCachedGroup(scope, func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xffaa00)).FillRect(0, 0, 16, 16)
	})
	parentCG := scene.NewCanvasGroup(nil)
	parentCG.AddCachedGroup(nestedCached)
	lNest := scene.NewLayer("nest", scene.SpaceScreen, 0)
	lNest.AddCanvasGroup(parentCG)
	scNest := scene.NewScene(nil)
	scNest.AddLayer(lNest)
	scNest.Draw(core.NewDrawing(nil))
	off := nestedCached.OffscreenImage()
	if off == nil || off.Released() {
		t.Fatal("nested CachedGroup OffscreenImage was not created")
	}
	scNest.ReleaseCaches()
	if !off.Released() {
		t.Fatal("Scene.ReleaseCaches did not release nested CachedGroup inside CanvasGroup")
	}

	// 3. Same CanvasGroup and BackBufferCopy drawn twice in one Drawing allocate distinct offscreen IDs.
	cgDup := scene.NewCanvasGroup(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 10, 10)
	})
	dDup := core.NewDrawing(nil)
	cgDup.Render(dDup)
	cgDup.Render(dDup)
	if len(dDup.Images) < 2 || dDup.Images[0].Offscreen == nil || dDup.Images[1].Offscreen == nil {
		t.Fatalf("expected 2 offscreen images, got %d", len(dDup.Images))
	}
	if dDup.Images[0].Offscreen.ID == dDup.Images[1].Offscreen.ID {
		t.Fatalf("same-frame repeated CanvasGroup reused offscreen ID %#x", dDup.Images[0].Offscreen.ID)
	}

	bbcDup := scene.NewBackBufferCopy(scene.BackBufferCopyViewport)
	dDupBBC := core.NewDrawing(nil)
	img1 := bbcDup.Capture(dDupBBC, core.Size{Width: 16, Height: 16}, func(sub *core.Drawing) {
		sub.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, 16, 16)
	})
	img2 := bbcDup.Capture(dDupBBC, core.Size{Width: 16, Height: 16}, func(sub *core.Drawing) {
		sub.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 16, 16)
	})
	if img1.Offscreen == nil || img2.Offscreen == nil || img1.Offscreen.ID == img2.Offscreen.ID {
		t.Fatalf("same-frame repeated BackBufferCopy.Capture reused offscreen ID")
	}

	// 4. Semi-transparent children (0.5) inside CanvasGroup{Alpha: 0.5}:
	//    non-overlap = 0.25 (~64), overlap = 0.5 * (0.5 + 0.5*0.5) = 0.375 (~96).
	cgSemi := scene.NewCanvasGroup(func(d *core.Drawing) {
		d.Save()
		d.SetAlpha(0.5)
		d.SetFillColor(core.RGB(0xff0000)).FillRect(4, 4, 20, 20)
		d.SetFillColor(core.RGB(0xff0000)).FillRect(14, 4, 20, 20)
		d.Restore()
	})
	cgSemi.SetAlpha(0.5)
	dSemiCG := core.NewDrawing(nil)
	cgSemi.Render(dSemiCG)
	imgSemiCG := renderTransitionDrawing(t, dSemiCG, 40, 28)
	assertPixelNear(t, imgSemiCG, 8, 12, color.RGBA{R: 64, G: 0, B: 0, A: 64}, 5, "semi child non-overlap ~0.25")
	assertPixelNear(t, imgSemiCG, 18, 12, color.RGBA{R: 96, G: 0, B: 0, A: 96}, 5, "semi child overlap ~0.375")

	// 5. SpaceWorld CanvasGroup under camera pan + zoom + rotation + parallax.
	cam := &tilemap.Camera{X: 10, Y: 10, Zoom: 2, Rotation: math.Pi / 2, Width: 64, Height: 64}
	lWorld := scene.NewLayer("world_cg", scene.SpaceWorld, 0)
	lWorld.SetParallax(0.5, 0.5) // parallax camera at (5, 5)
	worldCG := scene.NewCanvasGroup(func(d *core.Drawing) {
		// Draw centered on (5, 5) -> maps to screen center (32, 32) regardless of zoom/rotation.
		d.SetFillColor(core.RGB(0x00cc88)).FillRect(1, 1, 8, 8)
	})
	worldCG.SetAlpha(0.5)
	lWorld.AddCanvasGroup(worldCG)
	scWorld := scene.NewScene(cam)
	scWorld.AddLayer(lWorld)
	dWorld := core.NewDrawing(nil)
	scWorld.Draw(dWorld)
	imgWorld := renderTransitionDrawing(t, dWorld, 64, 64)
	assertPixelNear(t, imgWorld, 32, 32, color.RGBA{R: 0, G: 102, B: 68, A: 128}, 5, "world camera+parallax CanvasGroup center")

	// 6. Layer.Isolate + active Layer.Filters does not clip or double-pad.
	lFilt := scene.NewLayer("iso_filt", scene.SpaceScreen, 0)
	lFilt.Isolate = true
	lFilt.SetOpacity(0.5)
	lFilt.Filters = sprite.NewFilterStack(&sprite.BlurFilter{Radius: 2})
	lFilt.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff4400)).FillRect(12, 12, 16, 16)
	}))
	scFilt := scene.NewScene(nil)
	scFilt.AddLayer(lFilt)
	dFilt := core.NewDrawing(nil)
	scFilt.Draw(dFilt)
	imgFilt := renderTransitionDrawing(t, dFilt, 40, 40)
	if p := imgFilt.RGBAAt(20, 20); p.A < 110 || p.A > 145 {
		t.Fatalf("Layer.Isolate + Filters center pixel = %v, want ~128 alpha", p)
	}
}
