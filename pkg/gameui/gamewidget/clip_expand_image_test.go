package gamewidget

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/core"
)

func boundsCenter(b core.Bounds) core.Point {
	return core.Point{
		X: b.Origin.X + b.Size.Width/2,
		Y: b.Origin.Y + b.Size.Height/2,
	}
}

func hasClipOp(ops []core.DrawOp) bool {
	for _, op := range ops {
		if op.Kind == core.DrawClip {
			return true
		}
	}
	return false
}

func imageDrawOps(ops []core.DrawOp) []core.DrawOp {
	var out []core.DrawOp
	for _, op := range ops {
		if op.Kind == core.DrawImage {
			out = append(out, op)
		}
	}
	return out
}

func TestContainerClipContentsDrawingAndHitTesting(t *testing.T) {
	t.Run("Panel_clips_drawing_overflow_and_rounded_corners", func(t *testing.T) {
		var clicked int
		overflowBtn := &Button{
			Text:    "Wide",
			Width:   220,
			Height:  120,
			OnClick: func() { clicked++ },
		}
		panel := &Panel{
			Width:        100,
			Height:       100,
			CornerRadius: 24,
			ClipContents: true,
			Child:        overflowBtn,
		}
		root := NewRoot(&ScreenCanvas{
			Items: []AnchoredItem{
				{Widget: panel, Anchor: AnchorTopLeft, FixedWidth: 100, FixedHeight: 100},
			},
		})
		frame := core.Bounds{Size: core.Size{Width: 300, Height: 200}}
		root.Layout(frame)

		// Force overflowing child bounds past panel's right/bottom edges to exercise clipping.
		overflowBtn.setBounds(core.Bounds{
			Origin: core.Point{X: 0, Y: 0},
			Size:   core.Size{Width: 220, Height: 120},
		})

		d := &core.Drawing{}
		root.Draw(d, frame)
		if !hasClipOp(d.Ops) {
			t.Fatalf("expected Panel with ClipContents=true to emit DrawClip op")
		}

		// Outside panel bounds (overflowing portion of child) must not hit.
		if hit := root.HitTest(core.Point{X: 150, Y: 50}); hit != nil {
			t.Fatalf("HitTest outside clipped panel = %T, want nil", hit)
		}
		if root.OnPointerDown(core.Point{X: 150, Y: 50}) {
			t.Fatalf("OnPointerDown outside clipped panel returned true, want false")
		}

		// Inside bounding box but outside rounded corner (radius=24: (1,1) is distance ~32.5 from (24,24) > 24).
		if hit := root.HitTest(core.Point{X: 1, Y: 1}); hit != nil {
			t.Fatalf("HitTest in clipped rounded corner = %T, want nil", hit)
		}

		// Inside rounded panel interior hits the child button cleanly.
		if hit := root.HitTest(core.Point{X: 50, Y: 50}); hit != overflowBtn {
			t.Fatalf("HitTest inside clipped panel = %T, want *Button", hit)
		}
		if !root.OnPointerDown(core.Point{X: 50, Y: 50}) || !root.OnPointerUp(core.Point{X: 50, Y: 50}) {
			t.Fatalf("click inside clipped panel did not activate button")
		}
		if clicked != 1 {
			t.Fatalf("clicked = %d, want 1", clicked)
		}
	})

	containers := []struct {
		name  string
		build func(clip bool, child Widget) Widget
	}{
		{
			name: "VBox",
			build: func(clip bool, child Widget) Widget {
				return &VBox{Width: 80, Height: 60, ClipContents: clip, Children: []Widget{child}}
			},
		},
		{
			name: "HBox",
			build: func(clip bool, child Widget) Widget {
				return &HBox{Width: 80, Height: 60, ClipContents: clip, Children: []Widget{child}}
			},
		},
		{
			name: "Flow",
			build: func(clip bool, child Widget) Widget {
				return &Flow{Width: 80, Height: 60, ClipContents: clip, Children: []Widget{child}}
			},
		},
		{
			name: "Grid",
			build: func(clip bool, child Widget) Widget {
				return &Grid{Width: 80, Height: 60, Columns: 1, ClipContents: clip, Children: []Widget{child}}
			},
		},
		{
			name: "ScreenCanvas",
			build: func(clip bool, child Widget) Widget {
				return &ScreenCanvas{
					Width:        80,
					Height:       60,
					ClipContents: clip,
					Items: []AnchoredItem{
						{Widget: child, Anchor: AnchorTopLeft, FixedWidth: 200, FixedHeight: 120},
					},
				}
			},
		},
	}

	for _, tc := range containers {
		t.Run(tc.name, func(t *testing.T) {
			frame := core.Bounds{Size: core.Size{Width: 300, Height: 200}}
			childClipped := &Button{Text: "Overflow", Width: 200, Height: 120}
			cClipped := tc.build(true, childClipped)
			rootClipped := NewRoot(&ScreenCanvas{
				Items: []AnchoredItem{
					{Widget: cClipped, Anchor: AnchorTopLeft, FixedWidth: 80, FixedHeight: 60},
				},
			})
			rootClipped.Layout(frame)
			childClipped.setBounds(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 200, Height: 120}})

			d := &core.Drawing{}
			rootClipped.Draw(d, frame)
			if !hasClipOp(d.Ops) {
				t.Fatalf("%s with ClipContents=true did not emit DrawClip", tc.name)
			}
			// Re-apply overflowing child bounds after Draw (Draw re-runs Layout).
			childClipped.setBounds(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 200, Height: 120}})
			if hit := rootClipped.HitTest(core.Point{X: 150, Y: 30}); hit != nil {
				t.Fatalf("%s with ClipContents=true hit overflowing child: %T", tc.name, hit)
			}
			if hit := rootClipped.HitTest(core.Point{X: 40, Y: 30}); hit != childClipped {
				t.Fatalf("%s with ClipContents=true missed child inside bounds: got %T", tc.name, hit)
			}

			// Contrast with ClipContents=false: overflowing child remains hittable and no DrawClip is emitted.
			childOpen := &Button{Text: "Overflow", Width: 200, Height: 120}
			cOpen := tc.build(false, childOpen)
			rootOpen := NewRoot(&ScreenCanvas{
				Items: []AnchoredItem{
					{Widget: cOpen, Anchor: AnchorTopLeft, FixedWidth: 80, FixedHeight: 60},
				},
			})
			rootOpen.Layout(frame)

			dOpen := &core.Drawing{}
			rootOpen.Draw(dOpen, frame)
			if hasClipOp(dOpen.Ops) {
				t.Fatalf("%s with ClipContents=false unexpectedly emitted DrawClip", tc.name)
			}
			childOpen.setBounds(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 200, Height: 120}})
			if hit := rootOpen.HitTest(core.Point{X: 150, Y: 30}); hit != childOpen {
				t.Fatalf("%s with ClipContents=false should hit overflowing child, got %T", tc.name, hit)
			}
		})
	}
}

func TestScreenYAMLClipContentsRoundTripAndValidation(t *testing.T) {
	yamlSrc := `version: 2
designWidth: 1280
designHeight: 720
nodes:
  - id: root_canvas
    type: container
    width: 400
    height: 300
    clipContents: true
    children:
      - id: vb
        type: vbox
        width: 200
        height: 100
        clipContents: true
      - id: hb
        type: hbox
        width: 200
        height: 100
        clipContents: true
      - id: gr
        type: grid
        columns: 2
        width: 200
        height: 100
        clipContents: true
      - id: fl
        type: flow
        width: 200
        height: 100
        clipContents: true
      - id: sp
        type: split_container
        width: 200
        height: 100
        clipContents: true
`
	doc, err := ParseScreen([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("ParseScreen failed: %v", err)
	}
	encoded, err := EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen failed: %v", err)
	}
	doc2, err := ParseScreen(encoded)
	if err != nil {
		t.Fatalf("re-ParseScreen failed: %v", err)
	}
	built, err := BuildScreen(doc2, ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen failed: %v", err)
	}

	if c, ok := built.Widget("root_canvas").(*ScreenCanvas); !ok || !c.ClipContents {
		t.Fatalf("root_canvas ClipContents = %v (ok=%v), want true", c, ok)
	}
	if vb, ok := built.Widget("vb").(*VBox); !ok || !vb.ClipContents {
		t.Fatalf("vb ClipContents not true")
	}
	if hb, ok := built.Widget("hb").(*HBox); !ok || !hb.ClipContents {
		t.Fatalf("hb ClipContents not true")
	}
	if gr, ok := built.Widget("gr").(*Grid); !ok || !gr.ClipContents {
		t.Fatalf("gr ClipContents not true")
	}
	if fl, ok := built.Widget("fl").(*Flow); !ok || !fl.ClipContents {
		t.Fatalf("fl ClipContents not true")
	}
	if sp, ok := built.Widget("sp").(*SplitContainer); !ok || !sp.ClipContents {
		t.Fatalf("sp ClipContents not true")
	}

	// Unsupported node types must reject clipContents (both true and false).
	for _, bad := range []string{
		`version: 2
designWidth: 1280
designHeight: 720
nodes:
  - id: lbl
    type: label
    textKey: k
    clipContents: true
`,
		`version: 2
designWidth: 1280
designHeight: 720
nodes:
  - id: btn
    type: button
    textKey: k
    clipContents: false
`,
	} {
		if _, err := ParseScreen([]byte(bad)); err == nil {
			t.Fatalf("expected ParseScreen error for clipContents on non-container:\n%s", bad)
		}
	}
}

func TestViewportScaleExpandMatchesScreenModeExpand(t *testing.T) {
	cases := []struct {
		name         string
		vw, vh       float32
		hostW, hostH float32
	}{
		{"same_16_9", 1280, 720, 1920, 1080},
		{"ultrawide_21_9", 1280, 720, 2560, 1080},
		{"tablet_4_3", 1280, 720, 1024, 768},
		{"portrait_phone", 1280, 720, 390, 844},
		{"square", 1280, 720, 1000, 1000},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			winSize := core.Size{Width: core.Points(tc.hostW), Height: core.Points(tc.hostH)}
			gvp := NewViewport(tc.vw, tc.vh, ScaleExpand)
			gvp.SetWindowSize(winSize)
			svp := screen.Viewport{Width: tc.vw, Height: tc.vh, Mode: screen.ModeExpand}
			pl := svp.Layout(winSize)

			gotVB := gvp.VirtualBounds()
			if !(math.Abs(float64(gotVB.Size.Width-pl.VirtualSize.Width)) <= 1e-3) || !(math.Abs(float64(gotVB.Size.Height-pl.VirtualSize.Height)) <= 1e-3) {
				t.Fatalf("VirtualBounds = (%v, %v), want (%v, %v)", gotVB.Size.Width, gotVB.Size.Height, pl.VirtualSize.Width, pl.VirtualSize.Height)
			}

			sx, sy := gvp.ScaleXY()
			if !(math.Abs(float64(sx-pl.ScaleX)) <= 1e-4) || !(math.Abs(float64(sy-pl.ScaleY)) <= 1e-4) {
				t.Fatalf("ScaleXY = (%v, %v), want (%v, %v)", sx, sy, pl.ScaleX, pl.ScaleY)
			}

			rect := gvp.Rect()
			if !(math.Abs(float64(rect.Origin.X-pl.Rect.Origin.X)) <= 1e-3) ||
				!(math.Abs(float64(rect.Origin.Y-pl.Rect.Origin.Y)) <= 1e-3) ||
				!(math.Abs(float64(rect.Size.Width-pl.Rect.Size.Width)) <= 1e-3) ||
				!(math.Abs(float64(rect.Size.Height-pl.Rect.Size.Height)) <= 1e-3) {
				t.Fatalf("Rect = %+v, want %+v", rect, pl.Rect)
			}
			if bars := gvp.LetterboxBars(); len(bars) != 0 {
				t.Fatalf("ScaleExpand should have no letterbox bars, got %d", len(bars))
			}

			// Verify WindowToVirtual and VirtualToWindow parity against screen.Viewport.
			testWin := core.Point{X: core.Points(tc.hostW * 0.75), Y: core.Points(tc.hostH * 0.25)}
			gotVirt, inside := gvp.WindowToVirtual(testWin)
			wantVirt, wantInside := svp.ViewToGame(winSize, testWin)
			if inside != wantInside || !inside {
				t.Fatalf("WindowToVirtual inside=%v, want %v", inside, wantInside)
			}
			if !(math.Abs(float64(gotVirt.X-wantVirt.X)) <= 1e-2) || !(math.Abs(float64(gotVirt.Y-wantVirt.Y)) <= 1e-2) {
				t.Fatalf("WindowToVirtual = (%v, %v), want (%v, %v)", gotVirt.X, gotVirt.Y, wantVirt.X, wantVirt.Y)
			}
			backWin := gvp.VirtualToWindow(gotVirt)
			wantBack := svp.GameToView(winSize, wantVirt)
			if !(math.Abs(float64(backWin.X-wantBack.X)) <= 1e-2) || !(math.Abs(float64(backWin.Y-wantBack.Y)) <= 1e-2) {
				t.Fatalf("VirtualToWindow = %+v, want %+v", backWin, wantBack)
			}
		})
	}

	// Verify Root.OnPointerDown hits a button anchored in the expanded ultrawide area (x > 1280).
	var pressed int
	btn := &Button{Text: "Edge", Width: 100, Height: 60, OnClick: func() { pressed++ }}
	vp := NewViewport(1280, 720, ScaleExpand)
	host := core.Bounds{Size: core.Size{Width: 2560, Height: 1080}} // scale=1.5, expanded virtual width = 1706.67
	canvas := &ScreenCanvas{
		Items: []AnchoredItem{
			{
				Widget:      btn,
				Anchor:      AnchorTopLeft,
				Offset:      ScreenOffsetDoc{X: 1550, Y: 100},
				FixedWidth:  100,
				FixedHeight: 60,
			},
		},
	}
	root := NewRoot(canvas)
	root.Viewport = &vp
	root.Layout(host)

	btnCenterVirt := boundsCenter(btn.Bounds())
	if !(float32(btnCenterVirt.X) > 1280) {
		t.Fatalf("expected button in expanded virtual space > 1280, got %+v", btn.Bounds())
	}
	winPt := vp.VirtualToWindow(btnCenterVirt)
	if !root.OnPointerDown(winPt) || !root.OnPointerUp(winPt) {
		t.Fatalf("click in expanded viewport region missed button at winPt=%+v", winPt)
	}
	if pressed != 1 {
		t.Fatalf("pressed = %d, want 1", pressed)
	}
}

func TestScreenYAMLScaleExpandRoundTrip(t *testing.T) {
	yamlSrc := `version: 2
designWidth: 1280
designHeight: 720
scaleMode: expand
nodes:
  - id: title
    type: label
    textKey: ui.title
`
	doc, err := ParseScreen([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("ParseScreen scaleMode=expand failed: %v", err)
	}
	if doc.ScaleMode != ScreenScaleExpand {
		t.Fatalf("ScaleMode = %q, want %q", doc.ScaleMode, ScreenScaleExpand)
	}
	encoded, err := EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen failed: %v", err)
	}
	doc2, err := ParseScreen(encoded)
	if err != nil {
		t.Fatalf("re-ParseScreen failed: %v", err)
	}
	if doc2.ScaleMode != ScreenScaleExpand {
		t.Fatalf("round-trip ScaleMode = %q, want %q", doc2.ScaleMode, ScreenScaleExpand)
	}
	built, err := BuildScreen(doc2, ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen failed: %v", err)
	}
	if built.Root.Viewport == nil || built.Root.Viewport.ScaleMode != ScaleExpand {
		t.Fatalf("built.Root.Viewport = %+v, want ScaleMode ScaleExpand", built.Root.Viewport)
	}
}

func TestImageAspectModesAndTinting(t *testing.T) {
	srcImg := core.ImageSource{URI: "asset:portrait.png", Size: core.Size{Width: 200, Height: 100}}
	tint := core.Color(0xff8040b4)
	box := core.Bounds{Origin: core.Point{X: 10, Y: 20}, Size: core.Size{Width: 100, Height: 100}}

	t.Run("KeepAspect", func(t *testing.T) {
		im := &Image{Image: srcImg, HasImage: true, Scale: ImageScaleKeepAspect, Color: tint}
		im.layout(box, nil)
		d := &core.Drawing{}
		th := DefaultTheme()
		im.draw(d, &th, WidgetState{})
		imgs := imageDrawOps(d.Ops)
		if len(imgs) != 1 {
			t.Fatalf("got %d image ops, want 1", len(imgs))
		}
		op := imgs[0]
		// 200x100 fitted into 100x100 => 100x50 at top-left (10, 20).
		if op.X != 10 || op.Y != 20 || op.W != 100 || op.H != 50 {
			t.Fatalf("KeepAspect rect = (%v,%v,%v,%v), want (10,20,100,50)", op.X, op.Y, op.W, op.H)
		}
		if !op.Tinted() || op.Color != tint {
			t.Fatalf("KeepAspect tint = (%v, %#x), want (true, %#x)", op.Tinted(), op.Color, tint)
		}
	})

	t.Run("KeepAspectCentered", func(t *testing.T) {
		im := &Image{Image: srcImg, HasImage: true, Scale: ImageScaleKeepAspectCentered, Color: tint}
		im.layout(box, nil)
		d := &core.Drawing{}
		th := DefaultTheme()
		im.draw(d, &th, WidgetState{})
		imgs := imageDrawOps(d.Ops)
		if len(imgs) != 1 {
			t.Fatalf("got %d image ops, want 1", len(imgs))
		}
		op := imgs[0]
		// 200x100 centered in 100x100 at (10,20) => 100x50 at (10, 45).
		if op.X != 10 || op.Y != 45 || op.W != 100 || op.H != 50 {
			t.Fatalf("KeepAspectCentered rect = (%v,%v,%v,%v), want (10,45,100,50)", op.X, op.Y, op.W, op.H)
		}
		if !op.Tinted() || op.Color != tint {
			t.Fatalf("KeepAspectCentered tint = (%v, %#x), want (true, %#x)", op.Tinted(), op.Color, tint)
		}
	})

	t.Run("KeepAspectCovered", func(t *testing.T) {
		im := &Image{Image: srcImg, HasImage: true, Scale: ImageScaleKeepAspectCovered, Color: tint}
		im.layout(box, nil)
		d := &core.Drawing{}
		th := DefaultTheme()
		im.draw(d, &th, WidgetState{})
		if !hasClipOp(d.Ops) {
			t.Fatalf("KeepAspectCovered must clip to widget bounds")
		}
		imgs := imageDrawOps(d.Ops)
		if len(imgs) != 1 {
			t.Fatalf("got %d image ops, want 1", len(imgs))
		}
		op := imgs[0]
		// 200x100 covering 100x100 at (10,20) => scale=1.0, 200x100 centered at (-40, 20).
		if op.X != -40 || op.Y != 20 || op.W != 200 || op.H != 100 {
			t.Fatalf("KeepAspectCovered rect = (%v,%v,%v,%v), want (-40,20,200,100)", op.X, op.Y, op.W, op.H)
		}
		if !op.Tinted() || op.Color != tint {
			t.Fatalf("KeepAspectCovered tint = (%v, %#x), want (true, %#x)", op.Tinted(), op.Color, tint)
		}
	})

	t.Run("TintingAcrossAllModesAndUntintedWhenZero", func(t *testing.T) {
		modes := []ImageScale{
			ImageScaleSimple,
			ImageScaleNineSlice,
			ImageScaleTile,
			ImageScaleKeepAspect,
			ImageScaleKeepAspectCentered,
			ImageScaleKeepAspectCovered,
		}
		th := DefaultTheme()
		for _, mode := range modes {
			im := &Image{
				Image:    srcImg,
				Src:      core.Bounds{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: 60, Height: 40}},
				HasImage: true,
				Scale:    mode,
				Insets:   NineSliceInsets{Left: 8, Top: 8, Right: 8, Bottom: 8},
				Color:    tint,
			}
			im.layout(box, &th)
			d := &core.Drawing{}
			im.draw(d, &th, WidgetState{})
			imgs := imageDrawOps(d.Ops)
			if len(imgs) == 0 {
				t.Fatalf("mode %q emitted no image draw ops", mode)
			}
			for _, op := range imgs {
				if !op.Tinted() || op.Color != tint {
					t.Fatalf("mode %q expected tinted op with %#x, got Tinted=%v Color=%#x", mode, tint, op.Tinted(), op.Color)
				}
			}

			// Zero Color must remain untinted.
			im.Color = 0
			d0 := &core.Drawing{}
			im.draw(d0, &th, WidgetState{})
			for _, op := range imageDrawOps(d0.Ops) {
				if op.Tinted() {
					t.Fatalf("mode %q with Color=0 unexpectedly emitted Tinted=true", mode)
				}
			}
		}
	})

	t.Run("ScreenYAMLImageAspectModesRoundTrip", func(t *testing.T) {
		yamlSrc := `version: 2
designWidth: 1280
designHeight: 720
nodes:
  - id: img_fit
    type: image
    sprite: portrait.png
    scale: keep_aspect
    background: "#ff8844cc"
    width: 100
    height: 100
  - id: img_center
    type: image
    sprite: portrait.png
    scale: keep_aspect_centered
    width: 100
    height: 100
  - id: img_cover
    type: image
    sprite: portrait.png
    scale: keep_aspect_covered
    width: 100
    height: 100
`
		doc, err := ParseScreen([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("ParseScreen failed: %v", err)
		}
		encoded, err := EncodeScreen(doc)
		if err != nil {
			t.Fatalf("EncodeScreen failed: %v", err)
		}
		doc2, err := ParseScreen(encoded)
		if err != nil {
			t.Fatalf("re-ParseScreen failed: %v", err)
		}
		built, err := BuildScreen(doc2, ScreenBuildOptions{})
		if err != nil {
			t.Fatalf("BuildScreen failed: %v", err)
		}
		if got := built.Widget("img_fit").(*Image); got.Scale != ImageScaleKeepAspect || got.Color == 0 {
			t.Fatalf("img_fit = scale=%q color=%#x", got.Scale, got.Color)
		}
		if got := built.Widget("img_center").(*Image); got.Scale != ImageScaleKeepAspectCentered {
			t.Fatalf("img_center scale = %q", got.Scale)
		}
		if got := built.Widget("img_cover").(*Image); got.Scale != ImageScaleKeepAspectCovered {
			t.Fatalf("img_cover scale = %q", got.Scale)
		}
	})
}
