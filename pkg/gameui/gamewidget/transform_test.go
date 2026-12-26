package gamewidget_test

import (
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestWidgetTransformDrawAlphaScaleRotationPivot(t *testing.T) {
	btn := &gamewidget.Button{
		Text:   "Pop",
		Width:  100,
		Height: 40,
		Transform: gamewidget.Transform{
			X:        20,
			Y:        -10,
			ScaleX:   gamewidget.Float32(1.5),
			ScaleY:   gamewidget.Float32(0.5),
			Rotation: math.Pi / 4,
			Alpha:    gamewidget.Float32(0.5),
			Pivot:    &gamewidget.Pivot{X: 0.25, Y: 0.5},
		},
	}
	parent := &gamewidget.ScreenCanvas{
		Transform: gamewidget.Transform{
			Alpha: gamewidget.Float32(0.5),
		},
		Items: []gamewidget.AnchoredItem{
			{
				ID:          "btn",
				Widget:      btn,
				Anchor:      gamewidget.AnchorTopLeft,
				Offset:      gamewidget.ScreenOffsetDoc{X: 40, Y: 60},
				FixedWidth:  100,
				FixedHeight: 40,
			},
		},
	}
	root := gamewidget.NewRoot(parent)
	d := core.NewDrawing(nil)
	root.Draw(d, core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	// Expect parent alpha 0.5, child multiplied alpha 0.25, rotation pi/4, scale (1.5, 0.5),
	// and pivot translation to (40 + 25 + 20, 60 + 20 - 10) = (85, 70) then (-65, -80).
	var alphas []float32
	var foundRot, foundScale, foundPivotIn, foundPivotOut bool
	for _, op := range d.Ops {
		switch op.Kind {
		case core.DrawAlpha:
			alphas = append(alphas, op.A())
		case core.DrawRotate:
			if math.Abs(float64(op.A())-math.Pi/4) < 1e-4 {
				foundRot = true
			}
		case core.DrawScale:
			if math.Abs(float64(op.X-1.5)) < 1e-4 && math.Abs(float64(op.Y-0.5)) < 1e-4 {
				foundScale = true
			}
		case core.DrawTranslate:
			if math.Abs(float64(op.X-85)) < 1e-3 && math.Abs(float64(op.Y-70)) < 1e-3 {
				foundPivotIn = true
			}
			if math.Abs(float64(op.X+65)) < 1e-3 && math.Abs(float64(op.Y+80)) < 1e-3 {
				foundPivotOut = true
			}
		}
	}
	if len(alphas) < 2 || !(math.Abs(float64(alphas[0]-0.5)) <= 1e-4) || !(math.Abs(float64(alphas[1]-0.25)) <= 1e-4) {
		t.Fatalf("recorded DrawAlpha ops = %v, want [0.5, 0.25]", alphas)
	}
	if !foundRot || !foundScale || !foundPivotIn || !foundPivotOut {
		t.Fatalf("missing transform ops: rot=%v scale=%v pivotIn=%v pivotOut=%v", foundRot, foundScale, foundPivotIn, foundPivotOut)
	}

	// Zero alpha or zero scale skips drawing the widget entirely.
	zeroAlpha := &gamewidget.ColorRect{
		Color:     core.RGB(0xff0000),
		Width:     80,
		Height:    40,
		Transform: gamewidget.Transform{Alpha: gamewidget.Float32(0)},
	}
	dZeroA := core.NewDrawing(nil)
	gamewidget.NewRoot(zeroAlpha).Draw(dZeroA, core.Bounds{Size: core.Size{Width: 100, Height: 100}})
	for _, op := range dZeroA.Ops {
		if op.Kind == core.DrawFill {
			t.Fatal("expected alpha=0 widget to skip drawing")
		}
	}

	zeroScale := &gamewidget.ColorRect{
		Color:     core.RGB(0x00ff00),
		Width:     80,
		Height:    40,
		Transform: gamewidget.Transform{ScaleX: gamewidget.Float32(0)},
	}
	dZeroS := core.NewDrawing(nil)
	gamewidget.NewRoot(zeroScale).Draw(dZeroS, core.Bounds{Size: core.Size{Width: 100, Height: 100}})
	for _, op := range dZeroS.Ops {
		if op.Kind == core.DrawFill {
			t.Fatal("expected scaleX=0 widget to skip drawing")
		}
	}
}

func TestWidgetTransformHitTestTranslationScaleRotationPivotAndNested(t *testing.T) {
	// Button laid out at [100, 100, 100x40] (center 150, 120).
	clicks := 0
	btn := &gamewidget.Button{
		Text:    "Hit",
		Width:   100,
		Height:  40,
		OnClick: func() { clicks++ },
	}
	canvas := &gamewidget.ScreenCanvas{
		Items: []gamewidget.AnchoredItem{
			{
				ID:          "btn",
				Widget:      btn,
				Anchor:      gamewidget.AnchorTopLeft,
				Offset:      gamewidget.ScreenOffsetDoc{X: 100, Y: 100},
				FixedWidth:  100,
				FixedHeight: 40,
			},
		},
	}
	root := gamewidget.NewRoot(canvas)
	root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	// 1. Translation: shift +80 X, -30 Y -> screen rect [180..280, 70..110].
	btn.Transform = gamewidget.Transform{X: 80, Y: -30}
	if root.HitTest(core.Point{X: 120, Y: 120}) != nil {
		t.Fatal("old untransformed position should miss after translation")
	}
	if root.HitTest(core.Point{X: 230, Y: 90}) != btn {
		t.Fatal("translated center should hit button")
	}

	// 2. Scale 2x about top-left pivot (0, 0): rect [100..300, 100..180].
	btn.Transform = gamewidget.Transform{
		ScaleX: gamewidget.Float32(2),
		ScaleY: gamewidget.Float32(2),
		Pivot:  &gamewidget.Pivot{X: 0, Y: 0},
	}
	if root.HitTest(core.Point{X: 290, Y: 170}) != btn {
		t.Fatal("scaled corner inside 2x box from top-left pivot should hit")
	}
	if root.HitTest(core.Point{X: 95, Y: 120}) != nil {
		t.Fatal("point left of top-left pivot should miss")
	}

	// 3. Rotation 90° clockwise (pi/2) about center (150, 120):
	// Width 100 × Height 40 becomes Width 40 × Height 100 -> [130..170, 70..170].
	btn.Transform = gamewidget.Transform{
		Rotation: math.Pi / 2,
	}
	if root.HitTest(core.Point{X: 150, Y: 80}) != btn {
		t.Fatal("rotated top arm (150, 80) should hit")
	}
	if root.HitTest(core.Point{X: 150, Y: 160}) != btn {
		t.Fatal("rotated bottom arm (150, 160) should hit")
	}
	if root.HitTest(core.Point{X: 110, Y: 120}) != nil {
		t.Fatal("old left arm (110, 120) should miss after 90-degree rotation")
	}
	if root.HitTest(core.Point{X: 190, Y: 120}) != nil {
		t.Fatal("old right arm (190, 120) should miss after 90-degree rotation")
	}

	// Pointer press & release on rotated button fires OnClick.
	if !root.OnPointerDown(core.Point{X: 150, Y: 80}) || !root.OnPointerUp(core.Point{X: 150, Y: 80}) {
		t.Fatal("clicking rotated button did not complete press")
	}
	if clicks != 1 {
		t.Fatalf("clicks = %d, want 1", clicks)
	}

	// 4. Nested container + child transform composition:
	// Parent canvas shifts (+40, +20); child keeps 90° rotation -> rotated arm now at (190, 100).
	canvas.Transform = gamewidget.Transform{X: 40, Y: 20}
	if root.HitTest(core.Point{X: 150, Y: 80}) != nil {
		t.Fatal("unshifted rotated point should miss when parent canvas is shifted")
	}
	if root.HitTest(core.Point{X: 190, Y: 100}) != btn {
		t.Fatal("composed parent+child transformed point should hit")
	}

	// 5. Collapsed scale (0) cannot be hit.
	btn.Transform = gamewidget.Transform{ScaleX: gamewidget.Float32(0)}
	if root.HitTest(core.Point{X: 190, Y: 140}) != nil {
		t.Fatal("zero-scaled button should never hit")
	}

	// 6. Transformed Slider drag maps pointer into widget-local coordinates.
	slider := &gamewidget.Slider{Min: 0, Max: 100, Value: 0, Width: 100, Height: 24}
	sliderCanvas := &gamewidget.ScreenCanvas{
		Transform: gamewidget.Transform{X: 100, Y: 50},
		Items: []gamewidget.AnchoredItem{
			{ID: "sl", Widget: slider, Anchor: gamewidget.AnchorTopLeft, Offset: gamewidget.ScreenOffsetDoc{X: 0, Y: 0}, FixedWidth: 100, FixedHeight: 24},
		},
	}
	sRoot := gamewidget.NewRoot(sliderCanvas)
	sRoot.Layout(core.Bounds{Size: core.Size{Width: 400, Height: 200}})
	// Slider track sits inside [0..100] locally -> [100..200] visually after parent +100 X transform.
	if !sRoot.OnPointerDown(core.Point{X: 150, Y: 62}) {
		t.Fatal("OnPointerDown missed translated slider")
	}
	if !(math.Abs(float64(slider.Value-50)) <= 5) {
		t.Fatalf("slider.Value after clicking transformed midpoint = %v, want ~50", slider.Value)
	}
}

func TestScreenFormatAnimationsAndTransformRoundTrip(t *testing.T) {
	raw := []byte(`# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: reward
designWidth: 640
designHeight: 360
animations:
  reward_in: anims/reward_in.animation.yaml
  reward_out: anims/reward_out.animation.yaml
nodes:
  - id: title
    type: label
    anchor: top_center
    offset:
      "y": 24
    width: 240
    height: 36
    textKey: reward.title
    alpha: 0
    scaleX: 0.5
    scaleY: 0.5
    rotation: 0.25
    pivot:
      x: 0.5
      "y": 0.5
`)
	doc, err := gamewidget.ParseScreen(raw)
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	if got := doc.Animations["reward_in"]; got != "anims/reward_in.animation.yaml" {
		t.Fatalf("doc.Animations[reward_in] = %q", got)
	}
	enc, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen: %v", err)
	}
	if !bytes.Equal(raw, enc) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", enc, raw)
	}

	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	tr := gamewidget.WidgetTransform(built.Widget("title"))
	if tr == nil {
		t.Fatal("title widget has nil transform")
	}
	if tr.EffectiveAlpha() != 0 || tr.EffectiveScaleX() != 0.5 || tr.EffectiveScaleY() != 0.5 || tr.Rotation != 0.25 {
		t.Fatalf("built transform = %+v, want alpha=0 scale=(0.5,0.5) rot=0.25", tr)
	}
	if p := tr.EffectivePivot(); p.X != 0.5 || p.Y != 0.5 {
		t.Fatalf("built pivot = %+v, want (0.5, 0.5)", p)
	}
}

func TestScreenFormatRejectsInvalidAnimationsAndTransforms(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "absolute animation path",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nanimations:\n  in: /anims/in.animation.yaml\n",
		},
		{
			name: "escaping animation path",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nanimations:\n  in: ../anims/in.animation.yaml\n",
		},
		{
			name: "alpha above 1",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: label\n    alpha: 1.5\n",
		},
		{
			name: "alpha below 0",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: label\n    alpha: -0.1\n",
		},
		{
			name: "transform on controller_reconnect",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: r\n    type: controller_reconnect\n    alpha: 0.5\n",
		},
	}
	for _, tc := range cases {
		if _, err := gamewidget.ParseScreen([]byte(tc.yaml)); err == nil {
			t.Errorf("%s: ParseScreen succeeded, want error", tc.name)
		}
	}
}

func TestScreenAnimationScreenshots(t *testing.T) {
	screenYAML := []byte(`version: 1
name: reward_popup
designWidth: 640
designHeight: 360
animations:
  reward_in: anims/reward_in.animation.yaml
nodes:
  - id: bg
    type: color_rect
    anchor: fill
    background: "#0f172a"
  - id: top_banner
    type: color_rect
    anchor: top_center
    offset:
      "y": 24
    width: 480
    height: 44
    background: "#1e3a5f"
    cornerRadius: 8
  - id: banner_label
    type: label
    anchor: top_center
    offset:
      "y": 32
    width: 440
    height: 28
    textKey: reward.banner
    fontSize: 18
    textColor: "#f8fafc"
    outline: 1.5
    outlineColor: "#0f172a"
  - id: card
    type: vbox
    anchor: center
    offset:
      "y": 14
    width: 340
    height: 156
    spacing: 12
    padding:
      top: 18
      right: 20
      bottom: 18
      left: 20
    background: "#1e293b"
    cornerRadius: 12
    pivot:
      x: 0.5
      "y": 0.5
    children:
      - id: title
        type: label
        textKey: reward.title
        fontSize: 22
        textColor: "#fbbf24"
        height: 30
      - id: subtitle
        type: label
        textKey: reward.subtitle
        fontSize: 13
        textColor: "#cbd5e1"
        height: 24
      - id: claim
        type: button
        textKey: reward.claim
        width: 160
        height: 38
        background: "#2563eb"
        textColor: "#ffffff"
        cornerRadius: 8
`)
	clipYAML := []byte(`type: animation
version: 1
name: reward_in
length: 0.5
tracks:
  - target: top_banner
    property: y
    keys:
      - time: 0
        value: -70
        interp: expo_out
      - time: 0.5
        value: 0
  - target: banner_label
    property: y
    keys:
      - time: 0
        value: -70
        interp: expo_out
      - time: 0.5
        value: 0
  - target: card
    property: scaleX
    keys:
      - time: 0
        value: 0.45
        interp: back_out
      - time: 0.5
        value: 1
  - target: card
    property: scaleY
    keys:
      - time: 0
        value: 0.45
        interp: back_out
      - time: 0.5
        value: 1
  - target: card
    property: rotation
    keys:
      - time: 0
        value: -0.18
        interp: back_out
      - time: 0.5
        value: 0
  - target: card
    property: alpha
    keys:
      - time: 0
        value: 0.25
        interp: quad_out
      - time: 0.5
        value: 1
`)
	doc, err := gamewidget.ParseScreen(screenYAML)
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	clip, err := resource.ParseAs[*resource.Animation](clipYAML)
	if err != nil {
		t.Fatalf("ParseAs clip: %v", err)
	}
	texts := map[string]string{
		"reward.banner":   "VICTORY REWARD",
		"reward.title":    "Golden Compass",
		"reward.subtitle": "expo_out banner + back_out scale, rotation & fade",
		"reward.claim":    "Claim Reward",
	}
	screen, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Text: func(k string) string { return texts[k] },
		Animations: animclip.ScreenAnimations(animclip.ClipMap{
			"anims/reward_in.animation.yaml": clip,
		}),
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	screen.Play("reward_in")
	screen.Update(60 * time.Millisecond)

	var redrawSig *core.Signal[int]
	const w, h = 640, 360
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		redrawSig = core.NewSignal(cx, 0)
		return core.Canvas{
			TestID: "screen-anim-demo",
			Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			Draw: func(d *core.Drawing, size core.Size) {
				_ = redrawSig.Get()
				screen.Draw(d, core.Bounds{Size: size})
			},
		}
	}, nsgotest.Size(w, h))

	app.Settle()
	app.Screenshot("screen-animations/before")

	app.Post(func() {
		screen.Update(440 * time.Millisecond)
		redrawSig.Set(1)
	})
	app.Settle()
	app.Screenshot("screen-animations/after")
}

func TestWidgetTransformSanitizesNonFiniteValues(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	tr := &gamewidget.Transform{
		X:        nan,
		Y:        inf,
		Rotation: negInf,
		ScaleX:   gamewidget.Float32(inf),
		ScaleY:   gamewidget.Float32(nan),
		Alpha:    gamewidget.Float32(nan),
		Pivot:    &gamewidget.Pivot{X: nan, Y: inf},
	}
	if !tr.IsIdentity() {
		t.Fatalf("non-finite Transform should normalize to identity")
	}
	if tr.EffectiveScaleX() != 1 || tr.EffectiveScaleY() != 1 || tr.EffectiveAlpha() != 1 {
		t.Fatalf("effective scale=(%v,%v) alpha=%v, want (1,1) 1", tr.EffectiveScaleX(), tr.EffectiveScaleY(), tr.EffectiveAlpha())
	}
	if piv := tr.EffectivePivot(); piv.X != 0.5 || piv.Y != 0.5 {
		t.Fatalf("effective pivot = %+v, want (0.5, 0.5)", piv)
	}
	bounds := core.Bounds{Size: core.Size{Width: 100, Height: 40}}
	pt := core.Point{X: 25, Y: 15}
	if got := tr.ApplyPoint(bounds, pt); got != pt {
		t.Fatalf("ApplyPoint with non-finite transform = %+v, want %+v", got, pt)
	}
	if got, ok := tr.InvertPoint(bounds, pt); !ok || got != pt {
		t.Fatalf("InvertPoint with non-finite transform = (%+v, %v), want (%+v, true)", got, ok, pt)
	}
	tr.SetAlpha(nan)
	if tr.Alpha == nil || *tr.Alpha != 1 {
		t.Fatalf("SetAlpha(NaN) stored %v, want 1", tr.Alpha)
	}
}

func TestBuiltScreenUpdateEventReentrancy(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte(`version: 1
name: reentrant
designWidth: 640
designHeight: 360
animations:
  a_intro: anims/a_intro.animation.yaml
  b_next: anims/b_next.animation.yaml
  c_other: anims/c_other.animation.yaml
nodes:
  - id: card
    type: label
    textKey: card.title
`))
	if err != nil {
		t.Fatal(err)
	}
	makeClip := func(name string, prop string, to float32, ev string) *resource.Animation {
		a := &resource.Animation{
			Header: resource.NewHeader(resource.KindAnimation),
			Name:   name,
			Length: 0.2,
			Tracks: []resource.Track{{
				Target:   "card",
				Property: prop,
				Keys:     []resource.Key{{Time: 0, Value: 0}, {Time: 0.2, Value: to}},
			}},
		}
		if ev != "" {
			a.Events = []resource.Event{{Time: 0.1, Name: ev}}
		}
		return a
	}

	var screen *gamewidget.BuiltScreen
	screen, err = gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Animations: animclip.ScreenAnimations(animclip.ClipMap{
			"anims/a_intro.animation.yaml": makeClip("a_intro", "x", 100, "switch"),
			"anims/b_next.animation.yaml":  makeClip("b_next", "y", 200, ""),
			"anims/c_other.animation.yaml": makeClip("c_other", "rotation", 1, ""),
		}),
		OnEvent: func(name string) {
			if name == "switch" {
				// Start b_next (alphabetically after a_intro) and stop c_other.
				screen.Play("b_next")
				screen.Stop("c_other")
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	screen.Play("a_intro")
	screen.Play("c_other")
	screen.Update(100 * time.Millisecond)

	cardTr := gamewidget.WidgetTransform(screen.Widget("card"))
	// a_intro advanced to 100ms -> x = 50.
	if !(math.Abs(float64(cardTr.X-50)) <= 1e-3) {
		t.Fatalf("after first Update card.X = %v, want 50", cardTr.X)
	}
	// b_next was started inside OnEvent so it must sit at t=0 (y=0) until the NEXT Update.
	if cardTr.Y != 0 {
		t.Fatalf("newly started b_next advanced on the same Update: card.Y = %v, want 0", cardTr.Y)
	}
	// c_other was stopped inside OnEvent before it ran, so rotation must still be 0.
	if cardTr.Rotation != 0 {
		t.Fatalf("stopped c_other still advanced: card.Rotation = %v, want 0", cardTr.Rotation)
	}
	// On the next Update, b_next advances to 100ms -> y = 100.
	screen.Update(100 * time.Millisecond)
	if !(math.Abs(float64(cardTr.Y-100)) <= 1e-3) {
		t.Fatalf("after second Update card.Y = %v, want 100", cardTr.Y)
	}
}
