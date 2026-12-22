package sceneformat_test

import (
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type compositingSceneResolver map[string]*sceneformat.SceneDoc

func (r compositingSceneResolver) Scene(path string) (*sceneformat.SceneDoc, error) {
	return r[path].Clone(), nil
}

func makeCompositingTestAtlas() *sprite.Atlas {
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

func renderBuiltDrawing(t *testing.T, d *core.Drawing, w, h int) *image.RGBA {
	t.Helper()
	img, err := nsgotest.Render(d, core.Size{Width: core.Points(w), Height: core.Points(h)}, 1)
	if err != nil {
		t.Fatalf("nsgotest.Render: %v", err)
	}
	return img
}

func TestBuiltSceneCanvasGroupIsolationNoDoubleBlendAndLayerIsolate(t *testing.T) {
	atlas := makeCompositingTestAtlas()
	resolver := sceneformat.AtlasMap{"main": atlas}

	// 1. Parent with CanvasGroup{Alpha: 0.5} and two overlapping child sprites:
	// verify children keep Sprite.Alpha == 1.0 (NOT double-multiplied!) and overlap has uniform ~0.5 alpha.
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  48,
		VirtualHeight: 36,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "world",
				Space: sceneformat.SpaceScreen,
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "hero",
						X:  4,
						Y:  4,
						CanvasGroup: &sceneformat.CanvasGroupDoc{
							Alpha: sceneformat.Float32(0.5),
						},
						Children: []sceneformat.ObjectDoc{
							{ID: "torso", Z: 0, Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"}},
							{ID: "arm", X: 8, Z: 1, Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"}},
						},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// Children inside CanvasGroup MUST NOT have group alpha pre-multiplied onto them!
	if got := built.Object("torso").Sprite.Alpha; got != 1 {
		t.Fatalf("torso.Sprite.Alpha = %v, want 1 (group opacity must not double-multiply onto children)", got)
	}
	if got := built.Object("arm").Sprite.Alpha; got != 1 {
		t.Fatalf("arm.Sprite.Alpha = %v, want 1", got)
	}

	dSprites := core.NewDrawing(nil)
	built.Draw(dSprites)
	const top4Mask uint64 = 0xF << 60
	const wantCGPrefix uint64 = (1 << 63) | (1 << 61)
	foundOff := false
	for _, img := range dSprites.Images {
		if img.Offscreen != nil {
			foundOff = true
			if got := img.Offscreen.ID & top4Mask; got != wantCGPrefix {
				t.Fatalf("BuiltScene CanvasGroup offscreen prefix = %#x, want %#x", got, wantCGPrefix)
			}
		}
	}
	if !foundOff {
		t.Fatal("BuiltScene CanvasGroup did not emit an OffscreenCanvas image")
	}

	// Pixel verification via overlapping vector drawables inside a BuiltScene CanvasGroup (safe under -race).
	docPix := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  48,
		VirtualHeight: 36,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "world",
				Space: sceneformat.SpaceScreen,
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "group",
						CanvasGroup: &sceneformat.CanvasGroupDoc{
							Alpha:  sceneformat.Float32(0.5),
							Bounds: &sceneformat.BoundsDoc{X: 0, Y: 0, Width: 48, Height: 36},
						},
						Children: []sceneformat.ObjectDoc{
							{ID: "partA", Z: 0},
							{ID: "partB", Z: 1},
						},
					},
				},
			},
		},
	}
	builtPix, err := sceneformat.Build(docPix, nil)
	if err != nil {
		t.Fatalf("Build pixel scene: %v", err)
	}
	builtPix.SetObjectDraw("partA", func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff0000)).FillRect(4, 4, 20, 20)
	})
	builtPix.SetObjectDraw("partB", func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff0000)).FillRect(12, 4, 20, 20)
	})

	dPix := core.NewDrawing(nil)
	builtPix.Draw(dPix)
	imgPix := renderBuiltDrawing(t, dPix, 48, 36)
	pNonOverlap := imgPix.RGBAAt(6, 14)
	pOverlap := imgPix.RGBAAt(18, 14)
	if math.Abs(float64(pNonOverlap.A)-128) > 4 || math.Abs(float64(pOverlap.A)-128) > 4 {
		t.Fatalf("BuiltScene CanvasGroup pixels: non-overlap=%v overlap=%v, want uniform ~128 alpha", pNonOverlap, pOverlap)
	}

	// Hiding the parent CanvasGroup hides the entire subtree.
	builtPix.Object("group").Hidden = true
	builtPix.Object("group").Sync()
	dHidden := core.NewDrawing(nil)
	builtPix.Draw(dHidden)
	if len(dHidden.Ops) != 0 {
		t.Fatalf("hidden CanvasGroup recorded %d ops, want 0", len(dHidden.Ops))
	}

	// 2. LayerDoc.Isolate prevents double-blending at layer opacity 0.5.
	docLayerIso := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  48,
		VirtualHeight: 36,
		Layers: []sceneformat.LayerDoc{
			{
				Name:    "iso",
				Space:   sceneformat.SpaceScreen,
				Opacity: sceneformat.Float32(0.5),
				Isolate: true,
				Objects: []sceneformat.ObjectDoc{
					{ID: "a", Z: 0},
					{ID: "b", Z: 1},
				},
			},
		},
	}
	builtIso, err := sceneformat.Build(docLayerIso, nil)
	if err != nil {
		t.Fatalf("Build isolated layer: %v", err)
	}
	builtIso.SetObjectDraw("a", func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x00ff00)).FillRect(4, 4, 20, 20)
	})
	builtIso.SetObjectDraw("b", func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x00ff00)).FillRect(12, 4, 20, 20)
	})
	dIso := core.NewDrawing(nil)
	builtIso.Draw(dIso)
	imgIso := renderBuiltDrawing(t, dIso, 48, 36)
	if p := imgIso.RGBAAt(18, 14); math.Abs(float64(p.A)-128) > 4 {
		t.Fatalf("BuiltLayer.Isolate overlap pixel = %v, want uniform ~128 alpha", p)
	}
}

func TestBuiltSceneCacheAsTextureLayerAndObjectLifecycle(t *testing.T) {
	// 1. LayerDoc.CacheAsTexture: invokes subtree draw callback ONCE across 5 draws until InvalidateCache().
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  64,
		VirtualHeight: 48,
		Layers: []sceneformat.LayerDoc{
			{
				Name:           "static",
				Space:          sceneformat.SpaceWorld,
				CacheAsTexture: true,
				Objects: []sceneformat.ObjectDoc{
					{ID: "art"},
				},
			},
		},
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	calls := 0
	fill := core.RGB(0xff4000)
	built.SetObjectDraw("art", func(d *core.Drawing) {
		calls++
		d.SetFillColor(fill).FillRect(8, 8, 24, 24)
	})

	for range 5 {
		built.Draw(core.NewDrawing(nil))
	}
	if calls != 1 {
		t.Fatalf("BuiltLayer.CacheAsTexture invoked callback %d times across 5 draws, want 1", calls)
	}

	fill = core.RGB(0x0040ff)
	built.Layer("static").InvalidateCache()
	d2 := core.NewDrawing(nil)
	built.Draw(d2)
	if calls != 2 {
		t.Fatalf("after BuiltLayer.InvalidateCache: calls = %d, want 2", calls)
	}
	img2 := renderBuiltDrawing(t, d2, 64, 48)
	p := img2.RGBAAt(16, 16)
	if p.R > 5 || p.G < 60 || p.G > 70 || p.B < 250 || p.A != 255 {
		t.Fatalf("invalidated cached layer pixel = %v, want ~(0,64,255,255)", p)
	}

	// 2. Scope-backed CanvasGroup.CacheAsTexture + BuiltScene.Close() releases OffscreenImage.
	cgDoc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  48,
		VirtualHeight: 48,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "ui",
				Space: sceneformat.SpaceScreen,
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "panel",
						CanvasGroup: &sceneformat.CanvasGroupDoc{
							Bounds:         &sceneformat.BoundsDoc{X: 0, Y: 0, Width: 32, Height: 32},
							CacheAsTexture: true,
						},
						Children: []sceneformat.ObjectDoc{{ID: "bg"}},
					},
				},
			},
		},
	}
	cgBuilt, err := sceneformat.Build(cgDoc, nil)
	if err != nil {
		t.Fatalf("Build cgDoc: %v", err)
	}
	cgCalls := 0
	cgBuilt.SetObjectDraw("bg", func(d *core.Drawing) {
		cgCalls++
		d.SetFillColor(core.RGB(0x22cc44)).FillRect(4, 4, 24, 24)
	})

	var scope *core.Scope
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		return core.View{}
	})
	cgBuilt.CacheScope = scope
	for range 5 {
		cgBuilt.Draw(core.NewDrawing(nil))
	}
	if cgCalls != 1 {
		t.Fatalf("CanvasGroup.CacheAsTexture invoked callback %d times across 5 draws, want 1", cgCalls)
	}
	cgBuilt.Close()
	cgBuilt.Close() // idempotent
	cgBuilt.Draw(core.NewDrawing(nil))
	if cgCalls != 2 {
		t.Fatalf("re-draw after BuiltScene.Close: cgCalls = %d, want 2", cgCalls)
	}
	cgBuilt.Close()
}

func TestBuiltSceneBackBufferCopyMidFrameShaderAndHUD(t *testing.T) {
	invertProg, err := core.CompileShader(`package main

var RectOrigin vec2

func Fragment(dst vec4, pos vec2) vec4 {
	c := image0At(RectOrigin + pos)
	a := clamp(c.a, 0.0, 1.0)
	if a <= 0.0001 {
		return vec4(0.0)
	}
	rgb := clamp(c.rgb/a, 0.0, 1.0)
	return vec4((vec3(1.0)-rgb)*a, a)
}
`)
	if err != nil {
		t.Skipf("shader compilation unavailable: %v", err)
	}
	// Quick probe for windowless shader execution support.
	probeD := core.NewDrawing(nil)
	if pTest, pErr := core.CompileShader(`package main
func Fragment(dst vec4, pos vec2) vec4 { return vec4(1, 0, 0, 1) }`); pErr == nil {
		probeD.DrawShader(pTest.Paint(nil), 0, 0, 4, 4)
		if pImg, rErr := nsgotest.Render(probeD, core.Size{Width: 4, Height: 4}, 1); rErr != nil || pImg.RGBAAt(2, 2).R < 200 {
			t.Skip("windowless canvas shaders unavailable on this platform")
		}
	}

	const w, h = 64, 48
	doc := &sceneformat.SceneDoc{
		Version:         sceneformat.CurrentVersion,
		VirtualWidth:    w,
		VirtualHeight:   h,
		BackgroundColor: "#ff0000",
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "world",
				Space: sceneformat.SpaceScreen,
				Order: 0,
				Objects: []sceneformat.ObjectDoc{
					{ID: "before_mark", Z: 0},
					{
						ID:             "copy_vp",
						Z:              5,
						BackBufferCopy: &sceneformat.BackBufferCopyDoc{Mode: sceneformat.BackBufferCopyViewport},
					},
					{ID: "water_fx", Z: 10},
				},
			},
			{
				Name:  "hud",
				Space: sceneformat.SpaceScreen,
				Order: 10,
				Objects: []sceneformat.ObjectDoc{
					{ID: "hud_bar", Z: 0},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SetObjectDraw("before_mark", func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xffff00)).FillRect(8, 8, 24, 24)
	})
	built.SetObjectDraw("water_fx", func(d *core.Drawing) {
		src := built.BackBufferImage("copy_vp")
		if src.Empty() {
			t.Error("BuiltScene.BackBufferImage(copy_vp) was empty during water_fx draw")
			return
		}
		u := core.Uniforms{"RectOrigin": []float64{20, 14}}
		d.DrawShader(invertProg.Paint(u, src), 20, 14, 36, 26)
	})
	built.SetObjectDraw("hud_bar", func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff00ff)).FillRect(40, 20, 18, 16)
	})

	d := core.NewDrawing(nil)
	built.Draw(d)

	src := built.BackBufferImage("copy_vp")
	const top4Mask uint64 = 0xF << 60
	const wantBBCPrefix uint64 = (1 << 63) | (1 << 61) | (1 << 60)
	if src.Offscreen == nil || (src.Offscreen.ID&top4Mask) != wantBBCPrefix {
		t.Fatalf("BuiltScene BackBufferCopy offscreen ID = %v, want prefix %#x", src.Offscreen, wantBBCPrefix)
	}

	img := renderBuiltDrawing(t, d, w, h)
	assertRGBA := func(x, y int, want color.RGBA, label string) {
		t.Helper()
		got := img.RGBAAt(x, y)
		abs := func(a, b uint8) uint8 {
			if a > b {
				return a - b
			}
			return b - a
		}
		if abs(got.R, want.R) > 4 || abs(got.G, want.G) > 4 || abs(got.B, want.B) > 4 || abs(got.A, want.A) > 4 {
			t.Fatalf("%s at (%d,%d) = %v, want %v", label, x, y, got, want)
		}
	}
	// Background red outside shader at (4, 4).
	assertRGBA(4, 4, color.RGBA{R: 255, G: 0, B: 0, A: 255}, "bg red")
	// Prior yellow mark outside shader at (12, 12).
	assertRGBA(12, 12, color.RGBA{R: 255, G: 255, B: 0, A: 255}, "before_mark yellow")
	// Inside shader over yellow at (26, 22) -> inverted blue.
	assertRGBA(26, 22, color.RGBA{R: 0, G: 0, B: 255, A: 255}, "shader inverted yellow->blue")
	// Inside shader over red at (35, 22) -> inverted cyan.
	assertRGBA(35, 22, color.RGBA{R: 0, G: 255, B: 255, A: 255}, "shader inverted red->cyan")
	// HUD layer drawn after at (48, 28) -> untouched magenta!
	assertRGBA(48, 28, color.RGBA{R: 255, G: 0, B: 255, A: 255}, "HUD magenta")
}

func TestCompositingYAMLRoundTripValidationResolveMergeApplyAndPartition(t *testing.T) {
	// 1. Lossless YAML round-trip.
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "compositing",
		VirtualWidth:  320,
		VirtualHeight: 180,
		Layers: []sceneformat.LayerDoc{
			{
				Name:           "world",
				Space:          sceneformat.SpaceWorld,
				Isolate:        true,
				CacheAsTexture: true,
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "hero",
						X:  10,
						Y:  20,
						CanvasGroup: &sceneformat.CanvasGroupDoc{
							Alpha:          sceneformat.Float32(0.75),
							Tint:           "#ff8844",
							Blend:          sceneformat.CanvasGroupBlendLighter,
							Bounds:         &sceneformat.BoundsDoc{X: 0, Y: 0, Width: 64, Height: 64},
							Padding:        8,
							Scale:          sceneformat.Float32(2),
							CacheAsTexture: true,
						},
					},
					{
						ID: "water_copy",
						Z:  5,
						BackBufferCopy: &sceneformat.BackBufferCopyDoc{
							Mode:    sceneformat.BackBufferCopyRect,
							Rect:    &sceneformat.BoundsDoc{X: 16, Y: 32, Width: 120, Height: 80},
							Padding: 4,
							Scale:   sceneformat.Float32(1.5),
						},
					},
				},
			},
		},
	}

	raw, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v\nYAML:\n%s", err, raw)
	}
	l := parsed.Layers[0]
	if !l.Isolate || !l.CacheAsTexture {
		t.Fatalf("layer flags lost on round-trip: isolate=%v cache=%v", l.Isolate, l.CacheAsTexture)
	}
	cg := l.Objects[0].CanvasGroup
	if cg == nil || cg.EffectiveAlpha() != 0.75 || cg.Tint != "#ff8844" || cg.Blend != sceneformat.CanvasGroupBlendLighter ||
		cg.Bounds == nil || cg.Bounds.Width != 64 || cg.Padding != 8 || cg.EffectiveScale() != 2 || !cg.CacheAsTexture {
		t.Fatalf("CanvasGroup lost on round-trip: %+v", cg)
	}
	bbc := l.Objects[1].BackBufferCopy
	if bbc == nil || bbc.Mode != sceneformat.BackBufferCopyRect || bbc.Rect == nil || bbc.Rect.Width != 120 || bbc.Padding != 4 || bbc.EffectiveScale() != 1.5 {
		t.Fatalf("BackBufferCopy lost on round-trip: %+v", bbc)
	}

	// 2. Strict unknown-field rejection & invalid value validation.
	badYAMLs := []struct {
		name string
		yaml string
	}{
		{"unknown_canvasGroup_field", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        canvasGroup:\n          bogus: 1\n"},
		{"unknown_backBufferCopy_field", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        backBufferCopy:\n          bogus: 1\n"},
		{"invalid_blend", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        canvasGroup:\n          blend: invalidMode\n"},
		{"invalid_alpha", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        canvasGroup:\n          alpha: 1.5\n"},
		{"invalid_tint", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        canvasGroup:\n          tint: red\n"},
		{"invalid_bbc_mode", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        backBufferCopy:\n          mode: bogus\n"},
		{"bbc_rect_missing_rect", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        backBufferCopy:\n          mode: rect\n"},
		{"bbc_rect_zero_width", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        backBufferCopy:\n          mode: rect\n          rect: { x: 0, y: 0, width: 0, height: 10 }\n"},
	}
	for _, tc := range badYAMLs {
		if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil {
			t.Errorf("%s: expected Parse error, got nil", tc.name)
		}
	}

	// 3. Clone deep-copy isolation.
	cloned := doc.Clone()
	*cloned.Layers[0].Objects[0].CanvasGroup.Alpha = 0.25
	cloned.Layers[0].Objects[0].CanvasGroup.Bounds.Width = 999
	cloned.Layers[0].Objects[1].BackBufferCopy.Rect.Height = 999
	if doc.Layers[0].Objects[0].CanvasGroup.EffectiveAlpha() != 0.75 ||
		doc.Layers[0].Objects[0].CanvasGroup.Bounds.Width != 64 ||
		doc.Layers[0].Objects[1].BackBufferCopy.Rect.Height != 80 {
		t.Fatal("Clone shared nested pointers in CanvasGroup or BackBufferCopy")
	}

	// 4. Resolve with Inherits + LayerOverrides + Overrides.
	childDoc := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Inherits: "base.scene.yaml",
		LayerOverrides: map[string]sceneformat.LayerOverride{
			"world": {
				Isolate:        sceneformat.Bool(false),
				CacheAsTexture: sceneformat.Bool(false),
			},
		},
		Overrides: map[string]sceneformat.ObjectOverride{
			"hero": {
				CanvasGroup: &sceneformat.CanvasGroupDoc{
					Alpha: sceneformat.Float32(0.5),
					Blend: sceneformat.CanvasGroupBlendMultiply,
				},
			},
			"water_copy": {
				BackBufferCopy: &sceneformat.BackBufferCopyDoc{
					Mode: sceneformat.BackBufferCopyViewport,
				},
			},
		},
	}
	resolved, err := sceneformat.Resolve(childDoc, compositingSceneResolver{
		"base.scene.yaml": doc.Clone(),
	})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Layers[0].Isolate || resolved.Layers[0].CacheAsTexture {
		t.Fatal("LayerOverride failed to clear Isolate/CacheAsTexture")
	}
	if resolved.Layers[0].Objects[0].CanvasGroup.Blend != sceneformat.CanvasGroupBlendMultiply ||
		resolved.Layers[0].Objects[0].CanvasGroup.EffectiveAlpha() != 0.5 {
		t.Fatalf("ObjectOverride CanvasGroup = %+v", resolved.Layers[0].Objects[0].CanvasGroup)
	}
	if resolved.Layers[0].Objects[1].BackBufferCopy.Mode != sceneformat.BackBufferCopyViewport {
		t.Fatalf("ObjectOverride BackBufferCopy = %+v", resolved.Layers[0].Objects[1].BackBufferCopy)
	}

	// 5. Merge + ApplyObjectConflictField.
	base := doc.Clone()
	ours := doc.Clone()
	theirs := doc.Clone()
	ours.Layers[0].Objects[0].CanvasGroup.Alpha = sceneformat.Float32(0.4)
	theirs.Layers[0].Objects[0].CanvasGroup.Blend = sceneformat.CanvasGroupBlendScreen
	theirs.Layers[0].Objects[1].BackBufferCopy.Padding = 12
	merged, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(merged.Conflicts) != 0 {
		t.Fatalf("non-conflicting CanvasGroup/BackBufferCopy merge reported conflicts: %+v", merged.Conflicts)
	}
	if merged.Doc.Layers[0].Objects[0].CanvasGroup.EffectiveAlpha() != 0.4 ||
		merged.Doc.Layers[0].Objects[0].CanvasGroup.Blend != sceneformat.CanvasGroupBlendScreen ||
		merged.Doc.Layers[0].Objects[1].BackBufferCopy.Padding != 12 {
		t.Fatalf("merged fields unexpected: cg=%+v bbc=%+v",
			merged.Doc.Layers[0].Objects[0].CanvasGroup, merged.Doc.Layers[0].Objects[1].BackBufferCopy)
	}

	// Conflicting edits + ApplyObjectConflictField resolution.
	oursC := doc.Clone()
	theirsC := doc.Clone()
	oursC.Layers[0].Objects[0].CanvasGroup.Blend = sceneformat.CanvasGroupBlendMultiply
	theirsC.Layers[0].Objects[0].CanvasGroup.Blend = sceneformat.CanvasGroupBlendOverlay
	oursC.Layers[0].Objects[1].BackBufferCopy.Mode = sceneformat.BackBufferCopyViewport
	theirsC.Layers[0].Objects[1].BackBufferCopy.Mode = sceneformat.BackBufferCopyDisabled
	resC, err := sceneformat.Merge(base, oursC, theirsC)
	if err != nil {
		t.Fatalf("Merge conflict case: %v", err)
	}
	if len(resC.Conflicts) < 2 {
		t.Fatalf("expected >= 2 conflicts, got %d (%+v)", len(resC.Conflicts), resC.Conflicts)
	}
	for _, c := range resC.Conflicts {
		switch c.Object {
		case "hero":
			if !strings.HasPrefix(c.Field, "canvasGroup.") {
				t.Fatalf("unexpected hero conflict field %q", c.Field)
			}
			if err := sceneformat.ApplyObjectConflictField(&resC.Doc.Layers[0].Objects[0], &theirsC.Layers[0].Objects[0], c.Field); err != nil {
				t.Fatalf("ApplyObjectConflictField(%s): %v", c.Field, err)
			}
		case "water_copy":
			if !strings.HasPrefix(c.Field, "backBufferCopy.") {
				t.Fatalf("unexpected water_copy conflict field %q", c.Field)
			}
			if err := sceneformat.ApplyObjectConflictField(&resC.Doc.Layers[0].Objects[1], &theirsC.Layers[0].Objects[1], c.Field); err != nil {
				t.Fatalf("ApplyObjectConflictField(%s): %v", c.Field, err)
			}
		}
	}
	if resC.Doc.Layers[0].Objects[0].CanvasGroup.Blend != sceneformat.CanvasGroupBlendOverlay {
		t.Fatalf("ApplyObjectConflictField did not resolve canvasGroup.blend: got %q", resC.Doc.Layers[0].Objects[0].CanvasGroup.Blend)
	}
	if resC.Doc.Layers[0].Objects[1].BackBufferCopy.Mode != sceneformat.BackBufferCopyDisabled {
		t.Fatalf("ApplyObjectConflictField did not resolve backBufferCopy.mode: got %q", resC.Doc.Layers[0].Objects[1].BackBufferCopy.Mode)
	}

	// 6. PartitionScene preserves LayerDoc.Isolate, CacheAsTexture, CanvasGroup, and BackBufferCopy.
	partDoc := doc.Clone()
	partDoc.Partition = &sceneformat.Partition{
		CellSize:     256,
		LoadRadius:   1,
		UnloadRadius: 2,
	}
	partRes, err := sceneformat.PartitionScene(partDoc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatalf("PartitionScene: %v", err)
	}
	if !partRes.AlwaysLoaded.Layers[0].Isolate || !partRes.AlwaysLoaded.Layers[0].CacheAsTexture {
		t.Fatal("PartitionScene dropped LayerDoc Isolate/CacheAsTexture on AlwaysLoaded")
	}
	foundCG, foundBBC := false, false
	for _, cell := range partRes.Cells {
		for _, cl := range cell.Layers {
			if !cl.Isolate || !cl.CacheAsTexture {
				t.Fatal("PartitionScene dropped LayerDoc Isolate/CacheAsTexture on cell fragment")
			}
			for _, obj := range cl.Objects {
				if obj.ID == "hero" && obj.CanvasGroup != nil && obj.CanvasGroup.Blend == sceneformat.CanvasGroupBlendLighter {
					foundCG = true
				}
				if obj.ID == "water_copy" && obj.BackBufferCopy != nil && obj.BackBufferCopy.Mode == sceneformat.BackBufferCopyRect {
					foundBBC = true
				}
			}
		}
	}
	if !foundCG || !foundBBC {
		t.Fatalf("PartitionScene lost objects: foundCG=%v foundBBC=%v", foundCG, foundBBC)
	}
}
