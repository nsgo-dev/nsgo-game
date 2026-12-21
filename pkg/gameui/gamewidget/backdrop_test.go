package gamewidget_test

import (
	"image"
	"image/color"
	"math"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func almostEq32(a, b, tol float32) bool {
	return float32(math.Abs(float64(a-b))) <= tol
}

func makeSplitTestImage(w, h int, left, right color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	mid := w / 2
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x < mid {
				img.SetRGBA(x, y, left)
			} else {
				img.SetRGBA(x, y, right)
			}
		}
	}
	return img
}

func TestBackdropEffectHelpersAndMaterialNames(t *testing.T) {
	var nilEff *gamewidget.BackdropEffect
	if nilEff.Active() || nilEff.HasBlur() || nilEff.Clone() != nil {
		t.Fatal("nil BackdropEffect should be inactive and clone to nil")
	}

	eff := &gamewidget.BackdropEffect{
		BlurRadius:  16,
		Saturation:  1.4,
		Tint:        core.RGBA(0x0f172a, 0.45),
		Material:    core.BackdropRegular,
		GlassEffect: true,
	}
	if !eff.Active() || !eff.HasBlur() {
		t.Fatal("configured BackdropEffect should be active and have blur")
	}
	cp := eff.Clone()
	if cp == eff || *cp != *eff {
		t.Fatal("Clone should return an equal shallow copy")
	}
	cp.Disabled = true
	if cp.Active() || cp.HasBlur() {
		t.Fatal("disabled BackdropEffect should be inactive")
	}

	scaledHalf := eff.Scaled(0.5)
	if !almostEq32(scaledHalf.BlurRadius, 8, 1e-3) {
		t.Fatalf("Scaled(0.5).BlurRadius = %v, want 8", scaledHalf.BlurRadius)
	}
	if !almostEq32(scaledHalf.Saturation, 1.2, 1e-3) {
		t.Fatalf("Scaled(0.5).Saturation = %v, want 1.2", scaledHalf.Saturation)
	}
	if scaledHalf.Tint != eff.Tint {
		t.Fatalf("Scaled(0.5).Tint = %#x, want unscaled %#x", scaledHalf.Tint, eff.Tint)
	}
	scaledZero := eff.Scaled(0)
	if scaledZero.BlurRadius != 0 || scaledZero.GlassEffect || scaledZero.Material != 0 {
		t.Fatalf("Scaled(0) = %+v, want zero blur/glass/material", scaledZero)
	}

	norm := (gamewidget.BackdropEffect{
		BlurRadius: float32(math.NaN()),
		Saturation: -2,
	}).Normalized()
	if norm.BlurRadius != 0 || norm.Saturation != 0 {
		t.Fatalf("Normalized() = %+v, want zeroed non-finite/negative fields", norm)
	}

	for _, tc := range []struct {
		name string
		mat  core.BackdropMaterial
	}{
		{"ultra_thin", core.BackdropUltraThin},
		{"thin", core.BackdropThin},
		{"regular", core.BackdropRegular},
		{"thick", core.BackdropThick},
		{"chrome", core.BackdropChrome},
	} {
		got, ok := gamewidget.ParseBackdropMaterial(tc.name)
		if !ok || got != tc.mat {
			t.Fatalf("ParseBackdropMaterial(%q) = (%v, %v), want (%v, true)", tc.name, got, ok, tc.mat)
		}
		if fmtName := gamewidget.FormatBackdropMaterial(tc.mat); fmtName != tc.name {
			t.Fatalf("FormatBackdropMaterial(%v) = %q, want %q", tc.mat, fmtName, tc.name)
		}
	}
	if _, ok := gamewidget.ParseBackdropMaterial("frosted_invalid"); ok {
		t.Fatal("ParseBackdropMaterial should reject unknown names")
	}
}

func TestBackdropRegionCollectionViewportTransformAndClip(t *testing.T) {
	// Virtual 320x180 inside 640x400 window with ScaleFit:
	// scale = min(640/320, 400/180) = 2.0, offsetX = 0, offsetY = (400 - 360)/2 = 20.
	vp := gamewidget.NewViewport(320, 180, gamewidget.ScaleFit)

	glassPanel := &gamewidget.Panel{
		Width:        100,
		Height:       50,
		CornerRadius: 8,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius:  10,
			Saturation:  1.3,
			Tint:        core.RGBA(0x0f172a, 0.4),
			Material:    core.BackdropThin,
			GlassEffect: true,
		},
		Transform: gamewidget.Transform{
			X:        10,
			Y:        5,
			ScaleX:   gamewidget.Float32(1.5),
			ScaleY:   gamewidget.Float32(1.5),
			Rotation: 0.25,
			Alpha:    gamewidget.Float32(0.8),
		},
	}

	styledBtn := &gamewidget.Button{
		Text:   "Glass",
		Width:  80,
		Height: 30,
	}

	hiddenPanel := &gamewidget.Panel{
		Width:  60,
		Height: 30,
		Hidden: true,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius: 12,
		},
	}

	disabledBackdrop := &gamewidget.Panel{
		Width:  60,
		Height: 30,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius: 12,
			Disabled:   true,
		},
	}

	scrollChild := &gamewidget.Panel{
		Width:        120,
		Height:       100,
		CornerRadius: 6,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius: 6,
			Tint:       core.RGBA(0x111827, 0.5),
		},
	}
	scroll := &gamewidget.Scroll{
		Width:    120,
		Height:   40,
		Vertical: true,
		Child:    scrollChild,
	}

	rootChild := &gamewidget.VBox{
		Spacing: 6,
		Children: []gamewidget.Widget{
			glassPanel,
			styledBtn,
			hiddenPanel,
			disabledBackdrop,
			scroll,
		},
	}

	th := gamewidget.DefaultTheme()
	th.Styles = map[string]gamewidget.WidgetStyle{
		"button": {
			Normal: gamewidget.StateStyle{
				Box: &gamewidget.StyleBox{
					Radius: gamewidget.CornerRadii{TopLeft: 4, TopRight: 6, BottomRight: 8, BottomLeft: 10},
					Expand: core.All(2),
					Backdrop: &gamewidget.BackdropEffect{
						BlurRadius: 5,
						Tint:       core.RGBA(0x38bdf8, 0.25),
					},
				},
			},
		},
	}

	root := gamewidget.NewRoot(rootChild)
	root.Theme = &th
	root.Viewport = &vp
	root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 400}})

	regions := root.BackdropRegions()
	if len(regions) != 3 {
		t.Fatalf("got %d backdrop regions, want 3 (glassPanel, styledBtn, scrollChild): %+v", len(regions), regions)
	}

	// 1. glassPanel: virtual bounds (0,0,100,50) with Transform (pivot center 50,25, scale 1.5, translate +10,+5):
	//    transformed virtual size = 150x75, center = (60, 30) => origin = (-15, -7.5).
	//    viewport scale 2, offset (0, 20) => window origin (-30, 5), size (300, 150).
	r0 := regions[0]
	if !almostEq32(float32(r0.Bounds.Origin.X), -30, 0.1) ||
		!almostEq32(float32(r0.Bounds.Origin.Y), 5, 0.1) ||
		!almostEq32(float32(r0.Bounds.Size.Width), 300, 0.1) ||
		!almostEq32(float32(r0.Bounds.Size.Height), 150, 0.1) {
		t.Fatalf("region[0] bounds = %+v, want (-30, 5, 300, 150)", r0.Bounds)
	}
	// Radius scaled by transform (1.5) * viewport (2.0) = 3.0 => 8 * 3 = 24.
	if !almostEq32(r0.Radius.TopLeft, 24, 0.1) {
		t.Fatalf("region[0] radius = %+v, want 24", r0.Radius)
	}
	if !almostEq32(r0.Rotation, 0.25, 1e-4) {
		t.Fatalf("region[0] rotation = %v, want 0.25", r0.Rotation)
	}
	if !almostEq32(r0.Opacity, 0.8, 1e-4) {
		t.Fatalf("region[0] opacity = %v, want 0.8", r0.Opacity)
	}
	// BlurRadius scaled by transform scale (1.5) * viewport scale (2.0) => 10 * 3 = 30.
	if !almostEq32(r0.Effect.BlurRadius, 30, 0.1) || !r0.Effect.GlassEffect || r0.Effect.Material != core.BackdropThin {
		t.Fatalf("region[0] effect = %+v, want BlurRadius=30 GlassEffect=true Material=Thin", r0.Effect)
	}

	// 2. styledBtn: StyleBox.Expand=2 on all sides in virtual space => +4pt on each side in window space,
	//    per-corner radii doubled by viewport scale 2 => (8, 12, 16, 20).
	r1 := regions[1]
	sb := styledBtn.Bounds()
	wantBtnX := float32(sb.Origin.X-2) * 2
	wantBtnY := float32(sb.Origin.Y-2)*2 + 20
	wantBtnW := float32(sb.Size.Width+4) * 2
	wantBtnH := float32(sb.Size.Height+4) * 2
	if !almostEq32(float32(r1.Bounds.Origin.X), wantBtnX, 0.1) ||
		!almostEq32(float32(r1.Bounds.Origin.Y), wantBtnY, 0.1) ||
		!almostEq32(float32(r1.Bounds.Size.Width), wantBtnW, 0.1) ||
		!almostEq32(float32(r1.Bounds.Size.Height), wantBtnH, 0.1) {
		t.Fatalf("region[1] bounds = %+v, want (%v, %v, %v, %v)", r1.Bounds, wantBtnX, wantBtnY, wantBtnW, wantBtnH)
	}
	if !almostEq32(r1.Radius.TopLeft, 8, 0.1) ||
		!almostEq32(r1.Radius.TopRight, 12, 0.1) ||
		!almostEq32(r1.Radius.BottomRight, 16, 0.1) ||
		!almostEq32(r1.Radius.BottomLeft, 20, 0.1) {
		t.Fatalf("region[1] corner radii = %+v, want (8, 12, 16, 20)", r1.Radius)
	}
	if !almostEq32(r1.Effect.BlurRadius, 10, 0.1) {
		t.Fatalf("region[1] blurRadius = %v, want 10", r1.Effect.BlurRadius)
	}

	// 3. scrollChild: clipped by Scroll viewport in window coordinates.
	r2 := regions[2]
	if !r2.HasClip {
		t.Fatal("region[2] inside Scroll should report HasClip=true")
	}
	if !almostEq32(float32(r2.Clip.Size.Height), 80, 0.1) {
		t.Fatalf("region[2] clip height = %v, want 80 (40 * 2)", r2.Clip.Size.Height)
	}
	if r2.ID == r0.ID || r2.ID == r1.ID || r0.ID == r1.ID {
		t.Fatalf("region IDs must be unique: %q, %q, %q", r0.ID, r1.ID, r2.ID)
	}
}

func TestBackdropSyncZeroAllocations(t *testing.T) {
	basePanel := &gamewidget.Panel{
		Width:        180,
		Height:       60,
		CornerRadius: 10,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius: 12,
			Saturation: 1.25,
			Tint:       core.RGBA(0x0f172a, 0.4),
		},
		Child: &gamewidget.VBox{
			Spacing: 4,
			Children: []gamewidget.Widget{
				&gamewidget.Button{
					Text:   "Play",
					Width:  120,
					Height: 32,
					Backdrop: &gamewidget.BackdropEffect{
						BlurRadius: 6,
						Tint:       core.RGBA(0xffffff, 0.12),
					},
				},
			},
		},
	}
	root := gamewidget.NewRoot(basePanel)

	modalPanel := &gamewidget.Panel{
		Width:        240,
		Height:       140,
		CornerRadius: 14,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius: 18,
			Material:   core.BackdropRegular,
		},
	}
	modalRoot := gamewidget.NewRoot(modalPanel)

	layers := gamewidget.NewLayers(root)
	layers.Push(modalRoot, gamewidget.LayerOptions{
		Modal: true,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius: 20,
			Tint:       core.RGBA(0x020617, 0.5),
		},
	})

	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}
	root.Layout(bounds)
	layers.Layout(bounds)

	var overlay *gamewidget.BackdropOverlay
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		overlay = gamewidget.NewBackdropOverlay(cx)
		return overlay.Node(cx)
	}, nsgotest.Size(640, 360))
	_ = app

	root.BackdropOverlay = overlay
	root.SyncBackdrops()
	rootAllocs := testing.AllocsPerRun(20, func() {
		root.SyncBackdrops()
	})
	if rootAllocs != 0 {
		t.Fatalf("Root.SyncBackdrops allocated %.1f allocs/run on unchanged geometry, want 0", rootAllocs)
	}

	layers.BackdropOverlay = overlay
	layers.SyncBackdrops()
	layerAllocs := testing.AllocsPerRun(20, func() {
		layers.SyncBackdrops()
	})
	if layerAllocs != 0 {
		t.Fatalf("Layers.SyncBackdrops allocated %.1f allocs/run on unchanged geometry, want 0", layerAllocs)
	}
}

func TestBackdropOverlayMountsNativeViewsAndUpdates(t *testing.T) {
	glassCard := &gamewidget.Panel{
		Width:        160,
		Height:       72,
		CornerRadius: 12,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius:  14,
			Saturation:  1.35,
			Tint:        core.RGBA(0x0f172a, 0.45),
			Material:    core.BackdropRegular,
			GlassEffect: true,
		},
	}
	clippedCard := &gamewidget.Panel{
		Width:  140,
		Height: 80,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius: 8,
			Tint:       core.RGBA(0x1e293b, 0.5),
		},
	}
	scroll := &gamewidget.Scroll{
		Width:  140,
		Height: 40,
		Child:  clippedCard,
	}
	root := gamewidget.NewRoot(&gamewidget.VBox{
		Spacing:  8,
		Children: []gamewidget.Widget{glassCard, scroll},
	})
	root.Layout(core.Bounds{Size: core.Size{Width: 320, Height: 200}})

	var overlay *gamewidget.BackdropOverlay
	var bgPresses int
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		overlay = gamewidget.NewBackdropOverlay(cx)
		overlay.TestID = "backdrop-overlay"
		root.BackdropOverlay = overlay
		root.SyncBackdrops()
		return core.View{
			Style: core.Style{Width: core.Pt(320), Height: core.Pt(200)},
			Children: []core.Node{
				core.Canvas{
					TestID:  "game-bg",
					Style:   core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)},
					OnPress: func(core.PressEvent) { bgPresses++ },
					Draw: func(d *core.Drawing, s core.Size) {
						d.SetFillColor(core.RGB(0x1d4ed8))
						d.FillRect(0, 0, float32(s.Width), float32(s.Height))
					},
				},
				overlay.Node(cx),
				core.Canvas{
					TestID: "hud-canvas",
					Style:  core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), PointerEvents: core.PointerEventsNone},
					Draw: func(d *core.Drawing, s core.Size) {
						b := core.Bounds{Size: s}
						root.Layout(b)
						root.Draw(d, b)
					},
				},
			},
		}
	}, nsgotest.Size(320, 200))

	ovNode := app.Find("id:backdrop-overlay")
	if ovNode.Props.PointerEvents != core.PointerEventsNone {
		t.Fatalf("overlay PointerEvents = %v, want PointerEventsNone", ovNode.Props.PointerEvents)
	}
	if len(ovNode.Children) != 2 {
		t.Fatalf("overlay children = %d, want 2", len(ovNode.Children))
	}

	// Verify pointers pass straight through the frosted backdrop views to the underlying game canvas.
	app.PressAt("id:game-bg", core.Point{X: 40, Y: 20})
	if bgPresses != 1 {
		t.Fatalf("game-bg OnPress count = %d, want 1 (BackdropOverlay must not intercept pointers)", bgPresses)
	}

	// First region: unclipped frosted glass panel (wrapper + inner backdrop view).
	wrap0 := ovNode.Children[0]
	if wrap0.Style.Clip {
		t.Fatal("region[0] wrapper Style.Clip = true, want false")
	}
	if len(wrap0.Children) != 1 {
		t.Fatalf("region[0] wrapper children = %d, want 1", len(wrap0.Children))
	}
	n0 := wrap0.Children[0]
	if n0.Style.Material != core.BackdropRegular {
		t.Fatalf("region[0] Material = %v, want BackdropRegular", n0.Style.Material)
	}
	if n0.Style.Glass != core.GlassRegular {
		t.Fatalf("region[0] Glass = %v, want GlassRegular", n0.Style.Glass)
	}
	if n0.Style.Background != core.RGBA(0x0f172a, 0.45) {
		t.Fatalf("region[0] Background = %#x, want tint", n0.Style.Background)
	}
	if !almostEq32(float32(n0.Style.CornerRadius), 12, 0.1) {
		t.Fatalf("region[0] CornerRadius = %v, want 12", n0.Style.CornerRadius)
	}
	if len(n0.Style.Effects.BackdropFilters) != 2 {
		t.Fatalf("region[0] BackdropFilters = %+v, want [Blur(14), Saturate(1.35)]", n0.Style.Effects.BackdropFilters)
	}

	// Second region: clipped by Scroll -> wrapper node with Clip=true containing inner glass node.
	clipWrap := ovNode.Children[1]
	if !clipWrap.Style.Clip {
		t.Fatal("clip wrapper Style.Clip = false, want true")
	}
	if len(clipWrap.Children) != 1 {
		t.Fatalf("clip wrapper children = %d, want 1", len(clipWrap.Children))
	}

	// Disable glassCard backdrop and re-sync: only 1 native backdrop view remains.
	app.Post(func() {
		glassCard.Backdrop.Disabled = true
		root.SyncBackdrops()
	})
	app.Settle()

	ovNode = app.Find("id:backdrop-overlay")
	if len(ovNode.Children) != 1 {
		t.Fatalf("after disabling glassCard, overlay children = %d, want 1", len(ovNode.Children))
	}
}

func TestLayersModalBackdropStackingAndOpenCloseAnimation(t *testing.T) {
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}

	hudPanel := &gamewidget.Panel{
		Width:        180,
		Height:       48,
		CornerRadius: 8,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius: 8,
			Tint:       core.RGBA(0x0f172a, 0.35),
		},
	}
	baseRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Align:      gamewidget.AlignStart,
		Child:      hudPanel,
	})

	modalDialog := &gamewidget.Panel{
		Width:        280,
		Height:       160,
		CornerRadius: 14,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius:  12,
			Material:    core.BackdropThin,
			GlassEffect: true,
		},
	}
	modalRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Align:      gamewidget.AlignCenter,
		Child:      modalDialog,
	})

	openTL := tween.NewTimeline()
	var openAlpha float64
	openTL.Add(0, tween.Float64(0, 1, 200*time.Millisecond, core.Linear, func(v float64) {
		openAlpha = v
	}))
	_ = openAlpha

	closeRes := &resource.Animation{
		Version: 1,
		Type:    "animation",
		Length:  0.2,
		Tracks: []resource.Track{
			{
				Target:   "panel",
				Property: "alpha",
				Keys: []resource.Key{
					{Time: 0, Value: 1},
					{Time: 0.2, Value: 0},
				},
			},
		},
	}
	closePlayer, err := animclip.NewPlayer(closeRes, nil, func(_ string, _ animclip.Property) (func(float64), error) {
		return func(float64) {}, nil
	})
	if err != nil {
		t.Fatalf("animclip.NewPlayer: %v", err)
	}

	layers := gamewidget.NewLayers(baseRoot)
	layer := layers.Push(modalRoot, gamewidget.LayerOptions{
		Modal: true,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius: 20,
			Saturation: 1.5,
			Tint:       core.RGBA(0x020617, 0.6),
		},
		OpenClip:  openTL,
		CloseClip: closePlayer,
	})
	layers.Layout(bounds)

	// Immediately at t=0 of OpenClip, modal backdrop factor is 0 (fullscreen backdrop not emitted yet;
	// base HUD panel + modal dialog panel are collected).
	if f := layer.BackdropFactor(); f != 0 {
		t.Fatalf("at open start, BackdropFactor() = %v, want 0", f)
	}
	if regs := layers.BackdropRegions(); len(regs) != 2 {
		t.Fatalf("at open start, got %d regions, want 2 (hud + modal dialog without fullscreen backdrop yet)", len(regs))
	}

	// Halfway through OpenClip (100ms / 200ms => factor = 0.5):
	layers.Update(100 * time.Millisecond)
	if f := layer.BackdropFactor(); !almostEq32(f, 0.5, 0.02) {
		t.Fatalf("mid-open BackdropFactor() = %v, want ~0.5", f)
	}
	regs := layers.BackdropRegions()
	if len(regs) != 3 {
		t.Fatalf("mid-open got %d regions, want 3 [hud, modal-backdrop, modal-dialog]", len(regs))
	}
	// Stack order: [0] hudPanel, [1] fullscreen modal backdrop, [2] modal dialog panel.
	if !almostEq32(float32(regs[1].Bounds.Size.Width), 640, 0.1) ||
		!almostEq32(float32(regs[1].Bounds.Size.Height), 360, 0.1) {
		t.Fatalf("modal backdrop bounds = %+v, want full 640x360", regs[1].Bounds)
	}
	if !almostEq32(regs[1].Effect.BlurRadius, 10, 0.5) || !almostEq32(regs[1].Opacity, 0.5, 0.02) {
		t.Fatalf("mid-open modal backdrop = (blur=%v, opacity=%v), want (~10, ~0.5)", regs[1].Effect.BlurRadius, regs[1].Opacity)
	}
	if !almostEq32(regs[1].Effect.Saturation, 1.25, 0.05) {
		t.Fatalf("mid-open modal saturation = %v, want ~1.25", regs[1].Effect.Saturation)
	}

	// Complete OpenClip: factor reaches 1.0.
	layers.Update(120 * time.Millisecond)
	if f := layer.BackdropFactor(); !almostEq32(f, 1, 1e-4) {
		t.Fatalf("after open, BackdropFactor() = %v, want 1", f)
	}
	regs = layers.BackdropRegions()
	if !almostEq32(regs[1].Effect.BlurRadius, 20, 0.1) || !almostEq32(regs[1].Opacity, 1, 1e-4) {
		t.Fatalf("opened modal backdrop = (blur=%v, opacity=%v), want (20, 1)", regs[1].Effect.BlurRadius, regs[1].Opacity)
	}

	// Close layer: CloseClip smoothly fades blur/opacity down to 0 and removes the layer.
	layers.Pop()
	layers.Update(100 * time.Millisecond)
	if f := layer.BackdropFactor(); !almostEq32(f, 0.5, 0.05) {
		t.Fatalf("mid-close BackdropFactor() = %v, want ~0.5", f)
	}
	regs = layers.BackdropRegions()
	if len(regs) != 3 || !almostEq32(regs[1].Effect.BlurRadius, 10, 1.0) {
		t.Fatalf("mid-close regions = %+v, want modal backdrop blur ~10", regs)
	}

	// Finish close: modal layer is removed, only base layer (Len == 1) and base HUD remain.
	layers.Update(150 * time.Millisecond)
	if layers.Len() != 1 {
		t.Fatalf("after close clip finished, Layers.Len() = %d, want 1 (base layer only)", layers.Len())
	}
	if regs := layers.BackdropRegions(); len(regs) != 1 {
		t.Fatalf("after close, got %d regions, want 1 (base HUD)", len(regs))
	}

	// Test standalone BackdropFade without OpenClip/CloseClip, including closing mid-open.
	fadeLayer := layers.Push(modalRoot, gamewidget.LayerOptions{
		Modal: true,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius: 16,
			Tint:       core.RGBA(0x000000, 0.5),
		},
		BackdropFade: 200 * time.Millisecond,
	})
	layers.Layout(bounds)
	layers.Update(100 * time.Millisecond)
	if f := fadeLayer.BackdropFactor(); !almostEq32(f, 0.5, 0.02) {
		t.Fatalf("BackdropFade mid-open = %v, want ~0.5", f)
	}
	layers.Pop()
	// Closing mid-open starts from 0.5 and decays smoothly over BackdropFade (200ms):
	// after 50ms (25% of close duration), factor = 0.5 * 0.75 = 0.375.
	layers.Update(50 * time.Millisecond)
	if f := fadeLayer.BackdropFactor(); !almostEq32(f, 0.375, 0.02) {
		t.Fatalf("BackdropFade mid-close from 0.5 = %v, want ~0.375", f)
	}
	layers.Update(160 * time.Millisecond)
	if layers.Len() != 1 {
		t.Fatalf("BackdropFade layer should close after reaching 0, Len() = %d, want 1", layers.Len())
	}
}

func TestBackdropScreenYAMLParseBuildValidateAndOverrides(t *testing.T) {
	raw, err := os.ReadFile("testdata/backdrop.screen.yaml")
	if err != nil {
		t.Fatalf("ReadFile(backdrop.screen.yaml): %v", err)
	}
	doc, err := gamewidget.ParseScreen(raw)
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	encoded, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen: %v", err)
	}
	if string(encoded) != string(raw) {
		t.Fatalf("EncodeScreen round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, raw)
	}

	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	hudEff := built.Backdrop("hud_panel")
	if hudEff == nil || !almostEq32(hudEff.BlurRadius, 16, 1e-4) || !almostEq32(hudEff.Saturation, 1.35, 1e-4) ||
		hudEff.Material != core.BackdropRegular || !hudEff.GlassEffect {
		t.Fatalf("BuiltScreen.Backdrop(hud_panel) = %+v", hudEff)
	}
	if got := gamewidget.WidgetBackdrop(built.Widget("action_btn")); got == nil || !almostEq32(got.BlurRadius, 8, 1e-4) || got.Material != core.BackdropThin {
		t.Fatalf("WidgetBackdrop(action_btn) = %+v", got)
	}
	if got := built.Backdrop("alert_bar"); got == nil || !almostEq32(got.BlurRadius, 12, 1e-4) || got.Material != core.BackdropUltraThin {
		t.Fatalf("BuiltScreen.Backdrop(alert_bar) = %+v", got)
	}

	// Verify v2 fragment override applies backdrop cleanly.
	fsys := fstest.MapFS{
		"card.screen.yaml": &fstest.MapFile{Data: []byte(`version: 2
name: card_frag
designWidth: 320
designHeight: 180
nodes:
  - id: card
    type: container
    width: 120
    height: 60
    cornerRadius: 8
`)},
		"main.screen.yaml": &fstest.MapFile{Data: []byte(`version: 2
name: main_screen
designWidth: 320
designHeight: 180
nodes:
  - id: main_card
    screen: card.screen.yaml
    overrides:
      card:
        backdrop:
          blurRadius: 10
          tint: rgba(15,23,42,0.5)
          material: chrome
          glassEffect: true
`)},
	}
	mainDoc, err := gamewidget.LoadScreenFS(fsys, "main.screen.yaml")
	if err != nil {
		t.Fatalf("LoadScreenFS: %v", err)
	}
	resolved, err := gamewidget.ResolveScreen(mainDoc, fsys)
	if err != nil {
		t.Fatalf("ResolveScreen: %v", err)
	}
	resolvedBuilt, err := gamewidget.BuildScreen(resolved, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen(resolved): %v", err)
	}
	overridden := resolvedBuilt.Backdrop("main_card/card")
	if overridden == nil || !almostEq32(overridden.BlurRadius, 10, 1e-4) ||
		overridden.Material != core.BackdropChrome || !overridden.GlassEffect {
		t.Fatalf("overridden backdrop = %+v", overridden)
	}

	// Validation refusal cases.
	invalidCases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "unsupported node type label",
			yaml: "version: 1\nname: bad\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: lbl\n    type: label\n    textKey: a\n    backdrop:\n      blurRadius: 8\n",
			want: "does not support backdrop",
		},
		{
			name: "empty backdrop",
			yaml: "version: 1\nname: bad\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: p\n    type: container\n    width: 40\n    height: 40\n    backdrop: {}\n",
			want: "must configure at least one",
		},
		{
			name: "negative blurRadius",
			yaml: "version: 1\nname: bad\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: p\n    type: container\n    width: 40\n    height: 40\n    backdrop:\n      blurRadius: -4\n",
			want: "blurRadius must be non-negative",
		},
		{
			name: "negative saturation",
			yaml: "version: 1\nname: bad\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: p\n    type: container\n    width: 40\n    height: 40\n    backdrop:\n      blurRadius: 4\n      saturation: -0.5\n",
			want: "saturation must be non-negative",
		},
		{
			name: "unknown material",
			yaml: "version: 1\nname: bad\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: p\n    type: container\n    width: 40\n    height: 40\n    backdrop:\n      material: glass_max\n",
			want: "has unknown material",
		},
		{
			name: "invalid tint color",
			yaml: "version: 1\nname: bad\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: p\n    type: container\n    width: 40\n    height: 40\n    backdrop:\n      tint: notacolor\n",
			want: "has invalid tint",
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gamewidget.ParseScreen([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseScreen error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestBackdropFallbackSoftwareBlurAndTintDegradation(t *testing.T) {
	// 1. Software separable blur softens a sharp vertical black/white edge and applies saturation.
	src := makeSplitTestImage(64, 32, color.RGBA{R: 0, G: 0, B: 0, A: 255}, color.RGBA{R: 240, G: 240, B: 240, A: 255})
	fb := gamewidget.NewBackdropFallback()
	fb.SetSource(src)

	blurred := fb.BlurImage(src, 12, 1)
	if blurred == nil {
		t.Fatal("BlurImage returned nil for valid source and positive BlurRadius")
	}
	// Downsample=2 -> 32x16. Edge is at x=16; pixels near the seam must blend into mid-gray.
	seam := blurred.RGBAAt(15, 8)
	if seam.R <= 20 || seam.R >= 220 {
		t.Fatalf("blurred seam pixel R=%d, want intermediate blurred value between 20 and 220", seam.R)
	}

	// Low saturation (0.1) noticeably reduces chroma on a vivid red/blue split image.
	colorSrc := makeSplitTestImage(32, 16, color.RGBA{R: 240, G: 20, B: 20, A: 255}, color.RGBA{R: 20, G: 20, B: 240, A: 255})
	fb.SetSource(colorSrc)
	desat := fb.BlurImage(colorSrc, 2, 0.1)
	if desat == nil {
		t.Fatal("BlurImage(saturation=0.1) returned nil")
	}
	p := desat.RGBAAt(2, 4)
	if int(p.R)-int(p.G) > 40 {
		t.Fatalf("desaturated red pixel = %+v, want R-G <= 40", p)
	}

	// 2. Single-canvas draw with BackdropFallback emits DrawImage + Tint fill.
	tint := core.RGBA(0x0f172a, 0.45)
	panel := &gamewidget.Panel{
		Width:        100,
		Height:       60,
		CornerRadius: 8,
		Backdrop: &gamewidget.BackdropEffect{
			BlurRadius: 10,
			Tint:       tint,
		},
	}
	root := gamewidget.NewRoot(panel)
	root.BackdropFallback = fb
	fbBounds := core.Bounds{Size: core.Size{Width: 120, Height: 80}}
	root.Layout(fbBounds)

	var withFallback core.Drawing
	root.Draw(&withFallback, fbBounds)
	var sawImage, sawTint bool
	for _, op := range withFallback.Ops {
		if op.Kind == core.DrawImage {
			sawImage = true
		}
		if op.Kind == core.DrawFillColor && op.Color == tint {
			sawTint = true
		}
	}
	if !sawImage || !sawTint {
		t.Fatalf("BackdropFallback draw: sawImage=%v sawTint=%v, want both true", sawImage, sawTint)
	}

	// 3. Without BackdropFallback source or BackdropOverlay, degrades cleanly to Tint only
	//    (and skips opaque theme.PanelBackground).
	fb.SetSource(nil)
	root.BackdropFallback = nil
	var tintOnly core.Drawing
	root.Draw(&tintOnly, fbBounds)
	var tintOnlyImages, tintOnlyFills int
	var sawPanelBG bool
	defaultPanelBG := gamewidget.DefaultTheme().PanelBackground
	for _, op := range tintOnly.Ops {
		switch op.Kind {
		case core.DrawImage:
			tintOnlyImages++
		case core.DrawFillColor:
			if op.Color == tint {
				tintOnlyFills++
			}
			if op.Color == defaultPanelBG {
				sawPanelBG = true
			}
		}
	}
	if tintOnlyImages != 0 || tintOnlyFills != 1 || sawPanelBG {
		t.Fatalf("tint degradation: images=%d tintFills=%d sawPanelBG=%v, want 0, 1, false", tintOnlyImages, tintOnlyFills, sawPanelBG)
	}

	// 4. With native BackdropOverlay attached, canvas skips tint fill so native view owns frosted glass.
	var overlay *gamewidget.BackdropOverlay
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		overlay = gamewidget.NewBackdropOverlay(cx)
		return overlay.Node(cx)
	}, nsgotest.Size(120, 80))

	root.BackdropOverlay = overlay
	var withNative core.Drawing
	root.Draw(&withNative, fbBounds)
	for _, op := range withNative.Ops {
		if op.Kind == core.DrawFillColor && op.Color == tint {
			t.Fatal("canvas should skip BackdropEffect.Tint fill when native BackdropOverlay is active")
		}
		if op.Kind == core.DrawImage {
			t.Fatal("canvas should skip fallback DrawImage when native BackdropOverlay is active")
		}
	}
}
