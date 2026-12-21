package scene_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/postfx"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// renderFilterStackOnGPU executes fs's padded capture and filter stages through
// nsgotest.Render using Pixels-backed handoffs (workaround for
// https://github.com/nsgo-dev/nsgo/issues/5272, where macOS windowless
// nsgotest.Render drops host.image inside offscreenImage and races with
// OnMain(endCanvasPass) under -race when an OffscreenCanvas draws images).
func renderFilterStackOnGPU(t *testing.T, canvasW, canvasH int, fs *sprite.FilterStack, bounds math2d.Rect, drawContent func(d *core.Drawing)) *image.RGBA {
	t.Helper()
	pad := fs.Padding()
	x0 := float32(math.Floor(float64(bounds.X) - float64(pad.Left)))
	y0 := float32(math.Floor(float64(bounds.Y) - float64(pad.Top)))
	x1 := float32(math.Ceil(float64(bounds.X) + float64(bounds.W) + float64(pad.Right)))
	y1 := float32(math.Ceil(float64(bounds.Y) + float64(bounds.H) + float64(pad.Bottom)))
	w, h := int(math.Ceil(float64(x1-x0))), int(math.Ceil(float64(y1-y0)))

	capDraw := core.NewDrawing(nil)
	if x0 != 0 || y0 != 0 {
		capDraw.Translate(-x0, -y0)
	}
	drawContent(capDraw)
	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}
	curImg, err := nsgotest.Render(capDraw, capSize, 1)
	if err != nil {
		t.Fatalf("nsgotest.Render capture: %v", err)
	}
	for i, f := range fs.Filters {
		if f == nil || !f.Active() {
			continue
		}
		passDraw := core.NewDrawing(nil)
		src := core.ImageSource{Pixels: curImg, Size: capSize, Version: uint64(i + 1)}
		if !f.Apply(passDraw, src, 0, 0, float32(w), float32(h)) {
			continue
		}
		nextImg, err := nsgotest.Render(passDraw, capSize, 1)
		if err != nil {
			t.Fatalf("nsgotest.Render filter %d: %v", i, err)
		}
		curImg = nextImg
	}
	finalDraw := core.NewDrawing(nil)
	finalDraw.DrawImageIn(core.ImageSource{Pixels: curImg, Size: capSize, Version: 999}, x0, y0, float32(w), float32(h))
	out, err := nsgotest.Render(finalDraw, core.Size{Width: core.Points(canvasW), Height: core.Points(canvasH)}, 1)
	if err != nil {
		t.Fatalf("nsgotest.Render composite: %v", err)
	}
	return out
}

func makeLayerTestAtlas() *sprite.Atlas {
	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	// Left tile (0..15): solid bright red.
	for y := range 16 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 40, B: 40, A: 255})
		}
	}
	// Right tile (16..31): solid bright green.
	for y := range 16 {
		for x := 16; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 40, G: 255, B: 40, A: 255})
		}
	}
	return &sprite.Atlas{
		Image: core.ImageSource{Pixels: img, Version: 1},
		Frames: map[string]sprite.Frame{
			"red":   {Name: "red", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
			"green": {Name: "green", X: 16, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		},
	}
}

func TestLayerFilterStackIsolatesOverlappingSpritesAndPadsOverflow(t *testing.T) {
	atlas := makeLayerTestAtlas()

	// Two overlapping 16x16 sprites:
	// - red at (10, 10) -> [10, 26) x [10, 26)
	// - green at (14, 14) -> [14, 30) x [14, 30)
	// Shadow offset (-5, -5) shifts green's shadow over (9..25, 9..25) — RIGHT ON TOP OF red's exposed (11, 11)!
	// When attached to scene.Layer.Filters, both sprites composite first so green NEVER casts a shadow onto red,
	// while the combined silhouette casts a clean shadow outside both sprites at (6, 6).
	makeOverlappingBatch := func(perSpriteFilter *sprite.FilterStack) *sprite.Batch {
		sRed := sprite.NewSprite(atlas.Frames["red"])
		sRed.X, sRed.Y, sRed.Z = 10, 10, 0
		sGreen := sprite.NewSprite(atlas.Frames["green"])
		sGreen.X, sGreen.Y, sGreen.Z = 14, 14, 1
		if perSpriteFilter != nil {
			sGreen.Filters = perSpriteFilter
		}
		return &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sRed, &sGreen}}
	}

	shadow := &sprite.DropShadowFilter{
		OffsetX: -5,
		OffsetY: -5,
		Blur:    1,
		Color:   core.RGB(0x000000),
		Alpha:   0.95,
	}

	// 1. Layer-filtered scene (SpaceScreen, nil camera -> auto content bounds + overflow padding).
	layerFS := sprite.NewFilterStack(shadow)
	layer := scene.NewLayer("actors", scene.SpaceScreen, 0)
	layer.Filters = layerFS
	layer.AddBatch(makeOverlappingBatch(nil))

	sc := scene.NewScene(nil)
	sc.AddLayer(layer)

	dLayer := core.NewDrawing(nil)
	sc.Draw(dLayer)

	if len(dLayer.Ops) == 0 {
		t.Fatal("filtered Layer drew 0 ops")
	}

	// 2. Per-sprite filtered comparison (green casts shadow onto red underneath).
	perSpriteFS := sprite.NewFilterStack(shadow)
	scPerSprite := scene.NewScene(nil)
	unfilteredLayer := scene.NewLayer("actors", scene.SpaceScreen, 0)
	unfilteredLayer.AddBatch(makeOverlappingBatch(perSpriteFS))
	scPerSprite.AddLayer(unfilteredLayer)

	dPerSprite := core.NewDrawing(nil)
	scPerSprite.Draw(dPerSprite)

	if supportsWindowlessCanvasShaders(t) {
		if !dLayer.Shaded() {
			t.Fatal("expected Layer.Filters to record GPU shader op")
		}
		// Render layer-isolated result on GPU: composite both sprites first, then apply shadow once.
		plainBatch := makeOverlappingBatch(nil)
		imgLayer := renderFilterStackOnGPU(t, 44, 44, layerFS, plainBatch.ContentBounds(), plainBatch.Draw)

		// Render per-sprite shadow comparison on GPU: draw red, then draw filtered green on top!
		sGreenOnly := sprite.NewSprite(atlas.Frames["green"])
		sGreenOnly.X, sGreenOnly.Y = 14, 14
		greenBatch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sGreenOnly}}
		greenFiltered := renderFilterStackOnGPU(t, 44, 44, perSpriteFS, sGreenOnly.Bounds(), greenBatch.Draw)

		sRedOnly := sprite.NewSprite(atlas.Frames["red"])
		sRedOnly.X, sRedOnly.Y = 10, 10
		redBatch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sRedOnly}}
		compDraw := core.NewDrawing(nil)
		redBatch.Draw(compDraw)
		compDraw.DrawImageIn(core.ImageSource{Pixels: greenFiltered, Size: core.Size{Width: 44, Height: 44}, Version: 50}, 0, 0, 44, 44)
		imgPerSprite := renderTransitionDrawing(t, compDraw, 44, 44)

		// At (11, 11) (red sprite exposed area where green's (-5,-5) shadow would land):
		// Layer-isolated result keeps pure bright red (R >= 245, G <= 50) with ZERO shadow darkening!
		pIsolated := imgLayer.RGBAAt(11, 11)
		if pIsolated.R < 245 || pIsolated.G > 50 || pIsolated.A != 255 {
			t.Fatalf("Layer.Filters double-shadowed overlapping red sprite at (11,11): got %v, want pure red", pIsolated)
		}
		// Contrast: per-sprite filter on green darkens red at (11, 11) significantly!
		pDoubleShadow := imgPerSprite.RGBAAt(11, 11)
		if pDoubleShadow.R >= 120 {
			t.Fatalf("expected per-sprite DropShadow on green to darken underlying red at (11,11), got %v", pDoubleShadow)
		}

		// Overflow outside original combined rect [10,30)x[10,30): at (6, 6) shadow MUST be visible (not clipped)!
		pOverflow := imgLayer.RGBAAt(6, 6)
		if pOverflow.A < 150 || pOverflow.R > 20 {
			t.Fatalf("Layer.Filters shadow clipped at overflow (6,6): got %v, want dark shadow", pOverflow)
		}
	}

	layer.DisposeFilters()
	if !layerFS.Disposed() {
		t.Fatal("Layer.DisposeFilters did not dispose layer.Filters")
	}
	perSpriteFS.Dispose()
}

func TestLayerFilterStackSpaceWorldWithCameraResizeReuseAndChainFilter(t *testing.T) {
	atlas := makeLayerTestAtlas()
	cam := &tilemap.Camera{X: 20, Y: 20, Zoom: 1, Width: 60, Height: 48}

	sRed := sprite.NewSprite(atlas.Frames["red"])
	sRed.X, sRed.Y = 12, 12 // world (12..28, 12..28) -> view (22..38, 16..32)

	batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sRed}}

	chain, err := postfx.Compile(postfx.ColorMatrixEffect())
	if err != nil {
		t.Fatalf("postfx.Compile: %v", err)
	}
	cf := sprite.NewChainFilter(chain, []core.Uniforms{postfx.InvertColorMatrix().Uniforms()}, nil)
	fs := sprite.NewFilterStack(cf)

	layer := scene.NewLayer("world", scene.SpaceWorld, 0)
	layer.Filters = fs
	layer.AddBatch(batch)

	sc := scene.NewScene(cam)
	sc.AddLayer(layer)

	d1 := core.NewDrawing(nil)
	sc.Draw(d1)
	if fs.ResizeCount() != 0 {
		t.Fatalf("initial ResizeCount = %d, want 0", fs.ResizeCount())
	}

	if supportsWindowlessCanvasShaders(t) {
		if !d1.Shaded() {
			t.Fatal("expected SpaceWorld ChainFilter to record GPU shader op")
		}
		plainLayer := scene.NewLayer("world", scene.SpaceWorld, 0)
		plainLayer.AddBatch(batch)
		plainSc := scene.NewScene(cam)
		plainSc.AddLayer(plainLayer)
		out := renderFilterStackOnGPU(t, 60, 48, fs, math2d.Rect{W: cam.Width, H: cam.Height}, plainSc.Draw)
		// Red (255, 40, 40) inverted -> cyan (0, 215, 215) at view center (30, 24).
		p := out.RGBAAt(30, 24)
		if p.R > 3 || p.G < 205 || p.B < 205 || p.A != 255 {
			t.Fatalf("SpaceWorld ChainFilter(Invert) pixel at (30,24) = %v, want ~(0,215,215,255)", p)
		}
	}

	// Resizing camera viewport updates ResizeCount while reusing offscreen slot IDs cleanly.
	cam.Width = 80
	cam.Height = 64
	d2 := core.NewDrawing(nil)
	sc.Draw(d2)
	if fs.ResizeCount() != 1 {
		t.Fatalf("after camera resize ResizeCount = %d, want 1", fs.ResizeCount())
	}

	// Drawable-only SpaceScreen layer with nil camera computes bounds via drawingOpBounds.
	glowFS := sprite.NewFilterStack(&sprite.GlowFilter{Radius: 3, Color: core.RGB(0x00ff00), Intensity: 1.5})
	dLayer := scene.NewLayer("hud", scene.SpaceScreen, 5)
	dLayer.Filters = glowFS
	dLayer.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff0000)).FillRect(10, 10, 12, 12)
	}))
	sc2 := scene.NewScene(nil)
	sc2.AddLayer(dLayer)
	dHUD := core.NewDrawing(nil)
	sc2.Draw(dHUD)
	if len(dHUD.Ops) == 0 {
		t.Fatal("Drawable-only filtered SpaceScreen layer recorded 0 ops")
	}

	// Hidden / degenerate layers with Filters must skip offscreen allocation completely.
	hiddenFS := sprite.NewFilterStack(&sprite.DropShadowFilter{OffsetX: 2, OffsetY: 2, Alpha: 0.5})
	hiddenLayer := scene.NewLayer("hidden", scene.SpaceWorld, 0)
	hiddenLayer.SetOpacity(0)
	hiddenLayer.Filters = hiddenFS
	hiddenLayer.AddBatch(batch)
	scHidden := scene.NewScene(cam)
	scHidden.AddLayer(hiddenLayer)
	dHidden := core.NewDrawing(nil)
	scHidden.Draw(dHidden)
	if len(dHidden.Ops) != 0 {
		t.Fatalf("opacity-0 filtered layer recorded %d ops, want 0", len(dHidden.Ops))
	}

	// NaN layer rotation must safely draw nothing.
	nanLayer := scene.NewLayer("nan", scene.SpaceWorld, 0)
	nanLayer.Rotation = float32(math.NaN())
	nanLayer.Filters = hiddenFS
	nanLayer.AddBatch(batch)
	scNaN := scene.NewScene(cam)
	scNaN.AddLayer(nanLayer)
	dNaN := core.NewDrawing(nil)
	scNaN.Draw(dNaN)
	if len(dNaN.Ops) != 0 {
		t.Fatalf("NaN-rotated filtered layer recorded %d ops, want 0", len(dNaN.Ops))
	}

	fs.Dispose()
	glowFS.Dispose()
	hiddenFS.Dispose()
}

func TestYSortLayerPreservesBatchShaderAndColorMatrix(t *testing.T) {
	atlas := makeLayerTestAtlas()
	inv := sprite.Invert()

	s1 := sprite.NewSprite(atlas.Frames["red"])
	s1.X, s1.Y = 4, 16
	s2 := sprite.NewSprite(atlas.Frames["red"])
	s2.X, s2.Y = 24, 4

	batch := &sprite.Batch{
		Atlas:       atlas,
		ColorMatrix: &inv,
		Sprites:     []*sprite.Sprite{&s1, &s2},
	}

	layer := scene.NewLayer("ysort", scene.SpaceScreen, 0)
	layer.DepthSort = scene.SortY
	layer.AddBatch(batch)

	sc := scene.NewScene(nil)
	sc.AddLayer(layer)

	d := core.NewDrawing(nil)
	sc.Draw(d)

	if supportsWindowlessCanvasShaders(t) {
		out := renderTransitionDrawing(t, d, 48, 36)
		// Both sprites must be inverted (0, 215, 215) even when routed through Y-sort scratchBatch!
		for _, pt := range []image.Point{{12, 24}, {32, 12}} {
			p := out.RGBAAt(pt.X, pt.Y)
			if p.R > 3 || p.G < 205 || p.B < 205 || p.A != 255 {
				t.Fatalf("Y-sorted Batch.ColorMatrix pixel at %v = %v, want cyan ~(0,215,215,255)", pt, p)
			}
		}
	}
}

func TestSpaceWorldUnsizedCameraLayerFilters(t *testing.T) {
	atlas := makeLayerTestAtlas()

	// Unsized camera (Width=0, Height=0) panned to (100, 50) at Zoom=2.
	// Sprite at world (104, 54) of size 16x16 maps to view (8..40, 8..40).
	cam := &tilemap.Camera{X: 100, Y: 50, Zoom: 2}
	sRed := sprite.NewSprite(atlas.Frames["red"])
	sRed.X, sRed.Y = 104, 54

	batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sRed}}
	fs := sprite.NewFilterStack(&sprite.ColorMatrixFilter{Matrix: sprite.Invert()})
	defer fs.Dispose()

	layer := scene.NewLayer("world", scene.SpaceWorld, 0)
	layer.Filters = fs
	layer.AddBatch(batch)

	sc := scene.NewScene(cam)
	sc.AddLayer(layer)

	d := core.NewDrawing(nil)
	sc.Draw(d)
	if len(d.Ops) == 0 {
		t.Fatal("SpaceWorld filtered layer with unsized camera drew 0 ops")
	}

	// Verify the emitted draw op is positioned in view space around (8, 8) of size (32, 32),
	// NOT world space (104, 54)!
	found := false
	for _, op := range d.Ops {
		if op.Kind == core.DrawShader || op.Kind == core.DrawImage {
			if math.Abs(float64(op.X-8)) > 1 || math.Abs(float64(op.Y-8)) > 1 || math.Abs(float64(op.W-32)) > 1 || math.Abs(float64(op.H-32)) > 1 {
				t.Fatalf("unsized camera filter rect = (%.1f,%.1f,%.1f,%.1f), want ~(8,8,32,32)", op.X, op.Y, op.W, op.H)
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatal("unsized camera filtered layer emitted neither DrawShader nor DrawImage")
	}

	if supportsWindowlessCanvasShaders(t) {
		plainLayer := scene.NewLayer("world", scene.SpaceWorld, 0)
		plainLayer.AddBatch(batch)
		plainSc := scene.NewScene(cam)
		plainSc.AddLayer(plainLayer)
		out := renderFilterStackOnGPU(t, 48, 48, fs, math2d.Rect{X: 8, Y: 8, W: 32, H: 32}, plainSc.Draw)
		if p := out.RGBAAt(24, 24); p.R > 5 || p.G < 205 || p.B < 205 || p.A != 255 {
			t.Fatalf("SpaceWorld unsized camera filtered pixel = %v, want inverted cyan ~(0,215,215,255)", p)
		}
	}
}

func TestYSortAndSortCustomPreserveBatchFiltersAndSeparateReduceFlashes(t *testing.T) {
	atlas := makeLayerTestAtlas()

	t.Run("sort_y_preserves_batch_filters_and_y_order", func(t *testing.T) {
		fs := sprite.NewFilterStack(&sprite.DropShadowFilter{OffsetX: 3, OffsetY: 3, Blur: 1, Alpha: 0.8})
		defer fs.Dispose()

		// Green is lower Y (drawn first/behind) and Red is higher Y (drawn second/in front),
		// inserted out of Y order to verify internal Y sorting inside the filtered batch.
		sRed := sprite.NewSprite(atlas.Frames["red"])
		sRed.X, sRed.Y = 8, 12
		sGreen := sprite.NewSprite(atlas.Frames["green"])
		sGreen.X, sGreen.Y = 8, 4

		batch := &sprite.Batch{
			Atlas:   atlas,
			Filters: fs,
			Sprites: []*sprite.Sprite{&sRed, &sGreen},
		}

		layer := scene.NewLayer("ysort-filtered", scene.SpaceScreen, 0)
		layer.DepthSort = scene.SortY
		layer.AddBatch(batch)

		sc := scene.NewScene(nil)
		sc.AddLayer(layer)

		d := core.NewDrawing(nil)
		sc.Draw(d)
		if len(d.Ops) == 0 {
			t.Fatal("SortY filtered batch recorded 0 ops")
		}
		// Batch.Filters must wrap the batch (DrawShader on GPU, Offscreen DrawImage on noshader).
		hasFilterOp := false
		for _, op := range d.Ops {
			if op.Kind == core.DrawShader {
				hasFilterOp = true
				break
			}
			if op.Kind == core.DrawImage {
				if img := d.Image(&op); img != nil && img.Offscreen != nil {
					hasFilterOp = true
					break
				}
			}
		}
		if !hasFilterOp {
			t.Fatal("SortY dropped Batch.Filters (no filter shader or offscreen op emitted)")
		}
		// HitTest at overlapping point (12, 16) must hit frontmost sRed (higher Y=12) before sGreen (Y=4).
		hits := sc.HitTestAll(core.Point{X: 12, Y: 16})
		if len(hits) != 2 || hits[0].Sprite != &sRed || hits[1].Sprite != &sGreen {
			t.Fatalf("HitTest order on SortY filtered batch = %v, want [sRed, sGreen]", hits)
		}
	})

	t.Run("sort_custom_with_sprite_sort_key_preserves_batch_filters", func(t *testing.T) {
		fs := sprite.NewFilterStack(&sprite.ColorMatrixFilter{Matrix: sprite.Invert()})
		defer fs.Dispose()

		s1 := sprite.NewSprite(atlas.Frames["red"])
		s1.X, s1.Y = 4, 4
		s2 := sprite.NewSprite(atlas.Frames["green"])
		s2.X, s2.Y = 8, 4
		batch := &sprite.Batch{Atlas: atlas, Filters: fs, Sprites: []*sprite.Sprite{&s1, &s2}}

		layer := scene.NewLayer("custom-filtered", scene.SpaceScreen, 0)
		layer.DepthSort = scene.SortCustom
		layer.SpriteSortKey = func(sp *sprite.Sprite) float32 { return -sp.X }
		layer.AddBatch(batch)

		sc := scene.NewScene(nil)
		sc.AddLayer(layer)

		d := core.NewDrawing(nil)
		sc.Draw(d)
		hasFilterOp := false
		for _, op := range d.Ops {
			if op.Kind == core.DrawShader {
				hasFilterOp = true
				break
			}
			if op.Kind == core.DrawImage {
				if img := d.Image(&op); img != nil && img.Offscreen != nil {
					hasFilterOp = true
					break
				}
			}
		}
		if !hasFilterOp {
			t.Fatal("SortCustom + SpriteSortKey dropped Batch.Filters")
		}
	})

	t.Run("sort_y_does_not_merge_mismatched_reduce_flashes", func(t *testing.T) {
		// Two batches sharing the same Atlas, one with ReduceFlashes=true and one with ReduceFlashes=false.
		// Both contain a red sprite with full white Flash(Strength=1.0).
		sReduced := sprite.NewSprite(atlas.Frames["red"])
		sReduced.X, sReduced.Y = 2, 2
		sReduced.Effect = &sprite.Effect{Flash: sprite.Flash{Color: core.RGB(0xffffff), Strength: 1.0}}

		sFull := sprite.NewSprite(atlas.Frames["red"])
		sFull.X, sFull.Y = 24, 4
		sFull.Effect = &sprite.Effect{Flash: sprite.Flash{Color: core.RGB(0xffffff), Strength: 1.0}}

		bReduced := &sprite.Batch{
			Atlas:         atlas,
			ReduceFlashes: func() bool { return true },
			Sprites:       []*sprite.Sprite{&sReduced},
		}
		bFull := &sprite.Batch{
			Atlas:         atlas,
			ReduceFlashes: func() bool { return false },
			Sprites:       []*sprite.Sprite{&sFull},
		}

		layer := scene.NewLayer("ysort-flashes", scene.SpaceScreen, 0)
		layer.DepthSort = scene.SortY
		layer.AddBatch(bReduced)
		layer.AddBatch(bFull)

		sc := scene.NewScene(nil)
		sc.AddLayer(layer)

		d := core.NewDrawing(nil)
		sc.Draw(d)
		if supportsWindowlessCanvasShaders(t) {
			out := renderTransitionDrawing(t, d, 48, 24)
			// sReduced is capped at ReducedFlashStrength (0.2) -> G stays well below 150.
			pRed := out.RGBAAt(10, 10)
			// sFull keeps Strength 1.0 -> pure white (255, 255, 255).
			pFull := out.RGBAAt(32, 12)
			if pRed.G > 140 {
				t.Fatalf("reduced-flash sprite got %v, want capped flash (G <= 140)", pRed)
			}
			if pFull.R < 245 || pFull.G < 245 || pFull.B < 245 {
				t.Fatalf("full-flash sprite got %v, want white ~(255,255,255) (ReduceFlashes leaked from prior batch)", pFull)
			}
		}
	})
}

func TestSpaceScreenDrawableBoundsAndSingleInvocation(t *testing.T) {
	atlas := makeLayerTestAtlas()

	drawCalls := 0
	dr := scene.NewDrawable(func(d *core.Drawing) {
		drawCalls++
		// 1. RoundRect
		d.SetFillColor(core.RGB(0xff0000)).BeginPath().RoundRect(10, 10, 16, 12, 3).Fill()
		// 2. Natural-size DrawImage (W=0, H=0)
		d.DrawImage(atlas.Image, 40, 10)
		// 3. DrawVertices
		d.DrawVertices(atlas.Image, []core.CanvasVertex{
			{Position: core.Point{X: 10, Y: 40}, TexCoord: core.Point{X: 0, Y: 0}},
			{Position: core.Point{X: 30, Y: 40}, TexCoord: core.Point{X: 16, Y: 0}},
			{Position: core.Point{X: 20, Y: 60}, TexCoord: core.Point{X: 8, Y: 16}},
		})
		// 4. Stroked path (MoveTo + LineTo + QuadTo + CubicTo)
		d.SetStrokeColor(core.RGB(0x00ff00)).SetLineWidth(2)
		d.BeginPath().MoveTo(80, 10).LineTo(100, 10).QuadTo(105, 20, 100, 30).CubicTo(95, 40, 85, 40, 80, 30).Stroke()
	})

	fs := sprite.NewFilterStack(&sprite.DropShadowFilter{OffsetX: 2, OffsetY: 2, Blur: 1, Alpha: 0.7})
	defer fs.Dispose()

	layer := scene.NewLayer("hud-shapes", scene.SpaceScreen, 0)
	layer.Filters = fs
	layer.AddDrawable(dr)

	sc := scene.NewScene(nil)
	sc.AddLayer(layer)

	d := core.NewDrawing(nil)
	sc.Draw(d)

	if drawCalls != 1 {
		t.Fatalf("Drawable.Draw invoked %d times, want 1 (replayed without double-invocation)", drawCalls)
	}
	if len(d.Ops) == 0 {
		t.Fatal("filtered Drawable layer recorded 0 ops")
	}

	// Verify emitted foreground filter rect covers RoundRect (x=10), natural DrawImage (x=40..72),
	// DrawVertices (y=40..60), and stroked path (x=80..105), plus shadow padding.
	// Take the last DrawShader/DrawImage op because nsgo_noshader DropShadowFilter draws
	// the offset shadow image first and the foreground image second at (x0, y0, w, h).
	var got core.DrawOp
	found := false
	for _, op := range d.Ops {
		if op.Kind == core.DrawShader || op.Kind == core.DrawImage {
			got = op
			found = true
		}
	}
	if !found {
		t.Fatal("filtered Drawable layer emitted no DrawShader/DrawImage op")
	}
	if got.X > 10 || got.Y > 10 || got.X+got.W < 105 || got.Y+got.H < 60 {
		t.Fatalf("filtered Drawable capture rect = (%.1f,%.1f,%.1f,%.1f), failed to enclose [10..105] x [10..60]",
			got.X, got.Y, got.W, got.H)
	}
}

func TestSharedFilterStackAcrossLayerAndSpriteNoCycle(t *testing.T) {
	atlas := makeLayerTestAtlas()
	shared := sprite.NewFilterStack(
		&sprite.BlurFilter{Radius: 2, Passes: 1},
		&sprite.DropShadowFilter{OffsetX: 2, OffsetY: 2, Alpha: 0.6},
	)
	defer shared.Dispose()

	sp := sprite.NewSprite(atlas.Frames["red"])
	sp.X, sp.Y = 8, 8
	sp.Filters = shared

	batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}}
	layer := scene.NewLayer("nested", scene.SpaceScreen, 0)
	layer.Filters = shared
	layer.AddBatch(batch)

	sc := scene.NewScene(nil)
	sc.AddLayer(layer)

	d := core.NewDrawing(nil)
	sc.Draw(d)
	if len(d.Ops) == 0 {
		t.Fatal("nested shared FilterStack across Layer and Sprite drew 0 ops")
	}
}
