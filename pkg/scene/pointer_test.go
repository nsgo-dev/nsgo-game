package scene_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func makeAlphaTestAtlas(t *testing.T, asPNG bool) *sprite.Atlas {
	t.Helper()
	// 32x32 atlas; trimmed frame "gem" is at (8, 4) size 6x8 inside untrimmed 16x16 at Offset(4, 3).
	// Within the 6x8 trimmed region:
	//   local (0..2, 0..3) -> opaque (alpha 255)
	//   local (3..5, 0..3) -> semi-transparent (alpha 100)
	//   local (0..5, 4..7) -> transparent (alpha 0)
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 8; y++ {
		for x := 0; x < 6; x++ {
			var a uint8
			switch {
			case y < 4 && x < 3:
				a = 255
			case y < 4 && x >= 3:
				a = 100
			default:
				a = 0
			}
			img.SetRGBA(8+x, 4+y, color.RGBA{R: a, G: 0, B: 0, A: a})
		}
	}
	var src core.ImageSource
	if asPNG {
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatalf("png.Encode: %v", err)
		}
		src = core.ImageSource{Data: buf.Bytes()}
	} else {
		src = core.ImageSource{Pixels: img}
	}
	return &sprite.Atlas{
		Image: src,
		Frames: map[string]sprite.Frame{
			"gem": {
				Name:    "gem",
				X:       8,
				Y:       4,
				W:       6,
				H:       8,
				OffsetX: 4,
				OffsetY: 3,
				Width:   16,
				Height:  16,
			},
		},
	}
}

func TestPointerDispatcherEnterLeaveOverlappingAndPassThrough(t *testing.T) {
	sc := scene.NewScene(nil)
	layer := sc.AddLayer(scene.NewLayer("ui", scene.SpaceScreen, 1))

	var log []string
	record := func(name string) func(*scene.PointerEvent) {
		return func(ev *scene.PointerEvent) {
			log = append(log, name+":"+ev.Type.String())
		}
	}

	bottom := scene.NewDrawable(nil)
	bottom.Z = 1
	bottom.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 100, Height: 100}})
	bottom.Cursor = core.CursorPointer
	bottom.OnPointerEnter = record("bottom")
	bottom.OnPointerLeave = record("bottom")
	bottom.OnPointerMove = record("bottom")
	bottom.OnPointerDown = record("bottom")

	top := scene.NewDrawable(nil)
	top.Z = 5
	top.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 40, Y: 40}, Size: core.Size{Width: 40, Height: 40}})
	top.Cursor = core.CursorGrab
	top.OnPointerEnter = record("top")
	top.OnPointerLeave = record("top")
	top.OnPointerMove = record("top")
	top.OnPointerDown = record("top")

	// EventPassive drawable above top: must not receive events and must let pointers pass through.
	passive := scene.NewDrawable(nil)
	passive.Z = 8
	passive.EventMode = scene.EventPassive
	passive.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 100, Height: 100}})
	passive.OnPointerDown = record("passive")
	passive.OnPointerEnter = record("passive")

	// Decorative sprites above everything: one explicit EventNone (even with a handler), one default EventAuto with no handlers.
	decorNone := sprite.NewSprite(testAtlas.Frames["btn"])
	decorNone.X, decorNone.Y, decorNone.ScaleX, decorNone.ScaleY, decorNone.Z = 0, 0, 4, 6, 10
	decorAuto := sprite.NewSprite(testAtlas.Frames["btn"])
	decorAuto.X, decorAuto.Y, decorAuto.ScaleX, decorAuto.ScaleY, decorAuto.Z = 0, 0, 4, 6, 9
	batch := &sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&decorAuto, &decorNone}}
	sc.SetSpriteHit(&decorNone, scene.HitOptions{
		EventMode:     scene.EventNone,
		OnPointerDown: record("decorNone"),
		OnPress:       func(scene.HitResult, core.PressEvent) { log = append(log, "decorNone:press") },
	})

	layer.AddDrawable(bottom)
	layer.AddDrawable(top)
	layer.AddDrawable(passive)
	layer.AddItem(scene.Item{Batch: batch, Z: 20})

	d := sc.NewPointerDispatcher()
	if got := d.Cursor(); got != core.CursorDefault {
		t.Fatalf("initial Cursor() = %v, want CursorDefault", got)
	}

	// Move onto bottom-only region (covered by passive, decorAuto, decorNone).
	d.DispatchMove(1, core.Point{X: 10, Y: 10}, core.Modifiers{})
	if got := d.Cursor(); got != core.CursorPointer {
		t.Fatalf("over bottom Cursor() = %v, want CursorPointer", got)
	}

	// Move into overlap with top -> bottom leaves, top enters.
	d.DispatchMove(1, core.Point{X: 50, Y: 50}, core.Modifiers{})
	if got := d.Cursor(); got != core.CursorGrab {
		t.Fatalf("over top Cursor() = %v, want CursorGrab", got)
	}

	// Move within top -> only move, no duplicate enter/leave.
	d.DispatchMove(1, core.Point{X: 55, Y: 55}, core.Modifiers{})

	// Switch top to EventNone while pointer stays over it -> top leaves, bottom enters!
	top.EventMode = scene.EventNone
	if got := d.Cursor(); got != core.CursorDefault {
		t.Fatalf("after top becomes EventNone before next move, Cursor() = %v, want CursorDefault", got)
	}
	d.DispatchMove(1, core.Point{X: 56, Y: 56}, core.Modifiers{})
	if got := d.Cursor(); got != core.CursorPointer {
		t.Fatalf("after top EventNone and move, Cursor() = %v, want CursorPointer", got)
	}

	// Restore top, hover it again, then hide it -> top leaves, bottom enters.
	top.EventMode = scene.EventAuto
	d.DispatchMove(1, core.Point{X: 56, Y: 56}, core.Modifiers{})
	top.Visible = false
	d.DispatchMove(1, core.Point{X: 57, Y: 57}, core.Modifiers{})

	// LeaveAll clears hover and fires leave on bottom.
	d.LeaveAll()
	if got := d.Cursor(); got != core.CursorDefault {
		t.Fatalf("after LeaveAll Cursor() = %v, want CursorDefault", got)
	}

	want := []string{
		"bottom:pointerenter", "bottom:pointermove",
		"bottom:pointerleave", "top:pointerenter", "top:pointermove",
		"top:pointermove",
		"top:pointerleave", "bottom:pointerenter", "bottom:pointermove",
		"bottom:pointerleave", "top:pointerenter", "top:pointermove",
		"top:pointerleave", "bottom:pointerenter", "bottom:pointermove",
		"bottom:pointerleave",
	}
	if !slices.Equal(log, want) {
		t.Fatalf("event log =\n  %v\nwant\n  %v", log, want)
	}

	// Also verify DispatchPress lets decorative foreground sprites and EventPassive pass through to bottom.
	pressed := false
	bottom.OnPress = func(scene.HitResult, core.PressEvent) { pressed = true }
	if !sc.DispatchPress(core.PressEvent{Position: core.Point{X: 10, Y: 10}}) || !pressed {
		t.Fatalf("DispatchPress should pass through decorative/EventNone/EventPassive targets to bottom")
	}
}

func TestPointerDispatcherCaptureDragCancelAndRelease(t *testing.T) {
	cam := &tilemap.Camera{X: 100, Y: 100, Zoom: 2, Width: 200, Height: 200}
	sc := scene.NewScene(cam)
	layer := sc.AddLayer(scene.NewLayer("world", scene.SpaceWorld, 1))

	a := sprite.NewSprite(testAtlas.Frames["hero"]) // 16x16 at world (92..108, 92..108) -> view (84..116, 84..116)
	a.X, a.Y, a.OriginX, a.OriginY = 100, 100, 8, 8
	b := sprite.NewSprite(testAtlas.Frames["hero"]) // 16x16 at world (120..136, 92..108) -> view (140..172, 84..116)
	b.X, b.Y, b.OriginX, b.OriginY = 128, 100, 8, 8
	batch := &sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&a, &b}}
	layer.AddBatch(batch)

	d := sc.NewPointerDispatcher()
	var log []string
	var lastDragWorld, lastDragLocal core.Point

	sc.SetSpriteHit(&a, scene.HitOptions{
		Cursor: core.CursorGrabbing,
		OnPointerDown: func(ev *scene.PointerEvent) {
			log = append(log, "a:down")
			d.Capture(ev.PointerID, ev.Target)
		},
		OnPointerMove: func(ev *scene.PointerEvent) {
			log = append(log, "a:move")
			lastDragWorld = ev.WorldPos
			lastDragLocal = ev.LocalPos
		},
		OnPointerUp:     func(ev *scene.PointerEvent) { log = append(log, "a:up") },
		OnPointerCancel: func(ev *scene.PointerEvent) { log = append(log, "a:cancel") },
		OnPointerEnter:  func(ev *scene.PointerEvent) { log = append(log, "a:enter") },
		OnPointerLeave:  func(ev *scene.PointerEvent) { log = append(log, "a:leave") },
	})
	sc.SetSpriteHit(&b, scene.HitOptions{
		Cursor:         core.CursorPointer,
		OnPointerEnter: func(ev *scene.PointerEvent) { log = append(log, "b:enter") },
		OnPointerLeave: func(ev *scene.PointerEvent) { log = append(log, "b:leave") },
		OnPointerMove:  func(ev *scene.PointerEvent) { log = append(log, "b:move") },
		OnPointerUp:    func(ev *scene.PointerEvent) { log = append(log, "b:up") },
	})

	// Press on a at view (100, 100) == world (100, 100).
	d.DispatchDown(1, core.Point{X: 100, Y: 100}, core.MouseButtonLeft, core.Modifiers{})
	if capT, ok := d.Captured(1); !ok || capT.Sprite != &a {
		t.Fatalf("Captured(1) = %+v, %v; want a", capT, ok)
	}
	if got := d.Cursor(); got != core.CursorGrabbing {
		t.Fatalf("drag Cursor() = %v, want CursorGrabbing", got)
	}

	// Drag off a directly over b at view (156, 100) == world (128, 100):
	// a keeps receiving move, b receives nothing, cursor stays Grabbing.
	d.DispatchMove(1, core.Point{X: 156, Y: 100}, core.Modifiers{})
	if math.Abs(float64(lastDragWorld.X)-128) > 1e-3 || math.Abs(float64(lastDragLocal.X)-36) > 1e-3 {
		t.Fatalf("captured drag pos world=%+v local=%+v, want world.X=128 local.X=36", lastDragWorld, lastDragLocal)
	}
	if got := d.Cursor(); got != core.CursorGrabbing {
		t.Fatalf("off-target drag Cursor() = %v, want CursorGrabbing", got)
	}

	// Release over b: a gets PointerUp, capture auto-releases, hover reconciles (a leaves, b enters), cursor becomes Pointer.
	d.DispatchUp(1, core.Point{X: 156, Y: 100}, core.MouseButtonLeft, core.Modifiers{})
	if _, ok := d.Captured(1); ok {
		t.Fatal("capture not released after PointerUp")
	}
	if got := d.Cursor(); got != core.CursorPointer {
		t.Fatalf("after release over b Cursor() = %v, want CursorPointer", got)
	}

	want := []string{"a:enter", "a:down", "a:move", "a:up", "a:leave", "b:enter"}
	if !slices.Equal(log, want) {
		t.Fatalf("drag log = %v, want %v", log, want)
	}

	// Now start another capture on a and cancel it.
	log = log[:0]
	d.DispatchDown(1, core.Point{X: 100, Y: 100}, core.MouseButtonLeft, core.Modifiers{})
	d.DispatchMove(1, core.Point{X: 10, Y: 10}, core.Modifiers{})
	d.DispatchCancel(1)
	if _, ok := d.Captured(1); ok {
		t.Fatal("capture not released after PointerCancel")
	}
	if _, ok := d.Hovered(1); ok {
		t.Fatal("hover not cleared after PointerCancel")
	}
	if got := d.Cursor(); got != core.CursorDefault {
		t.Fatalf("after cancel Cursor() = %v, want CursorDefault", got)
	}
	wantCancel := []string{"b:leave", "a:enter", "a:down", "a:move", "a:cancel", "a:leave"}
	if !slices.Equal(log, wantCancel) {
		t.Fatalf("cancel log = %v, want %v", log, wantCancel)
	}

	// Manual ReleaseCapture mid-drag allows hover to move to b on next move.
	log = log[:0]
	d.Capture(2, scene.SpriteTarget(&a))
	d.DispatchMove(2, core.Point{X: 156, Y: 100}, core.Modifiers{})
	if !d.ReleaseCapture(2) || d.ReleaseCapture(2) {
		t.Fatal("ReleaseCapture should return true once then false")
	}
	d.DispatchMove(2, core.Point{X: 156, Y: 100}, core.Modifiers{})
	wantManual := []string{"a:move", "b:enter", "b:move"}
	if !slices.Equal(log, wantManual) {
		t.Fatalf("manual release log = %v, want %v", log, wantManual)
	}
}

func TestPointerDispatcherMultiPointerWheelPropagationAndNonFinite(t *testing.T) {
	sc := scene.NewScene(nil)
	layer := sc.AddLayer(scene.NewLayer("ui", scene.SpaceScreen, 1))
	layer.Cursor = core.CursorCrosshair

	var events []string
	var stopAt string
	var stopImmediate bool

	left := scene.NewDrawable(nil)
	left.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 50, Height: 50}})
	left.OnPointer = func(ev *scene.PointerEvent) {
		events = append(events, "left:onPointer:"+ev.Type.String())
		if stopAt == "target" {
			if stopImmediate {
				ev.StopImmediatePropagation()
			} else {
				ev.StopPropagation()
			}
		}
	}
	left.OnPointerDown = func(ev *scene.PointerEvent) {
		events = append(events, "left:down")
	}
	left.OnWheel = func(ev *scene.PointerEvent) {
		if ev.WheelDeltaX == 2 && ev.WheelDeltaY == -12 {
			events = append(events, "left:wheel")
		}
	}

	right := scene.NewDrawable(nil)
	right.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 60, Y: 0}, Size: core.Size{Width: 50, Height: 50}})
	right.Cursor = core.CursorText
	right.OnPointerEnter = func(ev *scene.PointerEvent) { events = append(events, "right:enter") }
	right.OnPointerDown = func(ev *scene.PointerEvent) { events = append(events, "right:down") }
	right.OnPointerUp = func(ev *scene.PointerEvent) { events = append(events, "right:up") }

	layer.AddDrawable(left)
	layer.AddDrawable(right)

	d := sc.NewPointerDispatcher()
	d.OnCapture = func(ev *scene.PointerEvent) {
		events = append(events, "disp:capture:"+ev.Phase.String())
		if stopAt == "disp:capture" {
			ev.StopPropagation()
		}
	}
	layer.OnPointerCapture = func(ev *scene.PointerEvent) {
		events = append(events, "layer:capture:"+ev.Phase.String())
		if stopAt == "layer:capture" {
			ev.StopPropagation()
		}
	}
	layer.OnPointer = func(ev *scene.PointerEvent) {
		events = append(events, "layer:bubble:"+ev.Phase.String())
	}
	d.OnBubble = func(ev *scene.PointerEvent) {
		events = append(events, "disp:bubble:"+ev.Phase.String())
	}

	// Full capture -> target -> bubble on left.
	d.DispatchDown(1, core.Point{X: 10, Y: 10}, core.MouseButtonLeft, core.Modifiers{})
	// Hover inherits layer.Cursor (CursorCrosshair) since left.Cursor is CursorAuto.
	if got := d.CursorFor(1); got != core.CursorCrosshair {
		t.Fatalf("CursorFor(1) = %v, want CursorCrosshair", got)
	}
	wantFull := []string{
		"left:onPointer:pointerenter",
		"disp:capture:capture",
		"layer:capture:capture",
		"left:onPointer:pointerdown",
		"left:down",
		"layer:bubble:bubble",
		"disp:bubble:bubble",
	}
	if !slices.Equal(events, wantFull) {
		t.Fatalf("full propagation = %v, want %v", events, wantFull)
	}

	// StopPropagation in layer capture stops target and bubble.
	events = events[:0]
	stopAt = "layer:capture"
	d.DispatchDown(1, core.Point{X: 10, Y: 10}, core.MouseButtonLeft, core.Modifiers{})
	wantCapStop := []string{"disp:capture:capture", "layer:capture:capture"}
	if !slices.Equal(events, wantCapStop) {
		t.Fatalf("capture stop = %v, want %v", events, wantCapStop)
	}

	// StopPropagation in target OnPointer allows target's typed OnPointerDown, stops bubble.
	events = events[:0]
	stopAt = "target"
	stopImmediate = false
	d.DispatchDown(1, core.Point{X: 10, Y: 10}, core.MouseButtonLeft, core.Modifiers{})
	wantTargetStop := []string{"disp:capture:capture", "layer:capture:capture", "left:onPointer:pointerdown", "left:down"}
	if !slices.Equal(events, wantTargetStop) {
		t.Fatalf("target stop = %v, want %v", events, wantTargetStop)
	}

	// StopImmediatePropagation in target OnPointer skips target's OnPointerDown AND bubble.
	events = events[:0]
	stopAt = "target"
	stopImmediate = true
	d.DispatchDown(1, core.Point{X: 10, Y: 10}, core.MouseButtonLeft, core.Modifiers{})
	wantImmStop := []string{"disp:capture:capture", "layer:capture:capture", "left:onPointer:pointerdown"}
	if !slices.Equal(events, wantImmStop) {
		t.Fatalf("immediate stop = %v, want %v", events, wantImmStop)
	}

	// Reset stops; test Wheel event and multi-pointer touch IDs.
	stopAt = ""
	stopImmediate = false
	events = events[:0]
	d.DispatchWheel(1, core.Point{X: 15, Y: 15}, 2, -12, core.Modifiers{})
	if !slices.Contains(events, "left:wheel") {
		t.Fatalf("expected left:wheel in %v", events)
	}

	// Independent second pointer (ID 2) hovers/presses right without disturbing pointer 1 on left.
	events = events[:0]
	d.HandleTouch(core.TouchEvent{
		Phase: core.TouchStart,
		Touches: []core.Touch{
			{ID: 2, Position: core.Point{X: 70, Y: 10}, Changed: true},
		},
	})
	if h1, ok1 := d.Hovered(1); !ok1 || h1.Drawable != left {
		t.Fatalf("pointer 1 hover disturbed: %+v, %v", h1, ok1)
	}
	if h2, ok2 := d.Hovered(2); !ok2 || h2.Drawable != right {
		t.Fatalf("pointer 2 hover = %+v, %v; want right", h2, ok2)
	}
	if got := d.CursorFor(2); got != core.CursorText {
		t.Fatalf("CursorFor(2) = %v, want CursorText", got)
	}

	// Non-finite positions and wheel deltas must be safely ignored.
	nan := core.Points(math.NaN())
	inf := core.Points(math.Inf(1))
	if d.DispatchMove(1, core.Point{X: nan, Y: 10}, core.Modifiers{}) {
		t.Fatal("NaN move returned true")
	}
	if d.DispatchDown(1, core.Point{X: 10, Y: inf}, core.MouseButtonLeft, core.Modifiers{}) {
		t.Fatal("Inf down returned true")
	}
	if d.DispatchWheel(1, core.Point{X: 10, Y: 10}, float32(math.NaN()), 1, core.Modifiers{}) {
		t.Fatal("NaN wheel delta returned true")
	}
	if h1, ok1 := d.Hovered(1); !ok1 || h1.Drawable != left {
		t.Fatalf("non-finite events corrupted pointer 1 hover: %+v, %v", h1, ok1)
	}
}

func TestAlphaHitUnderTRSOriginTrimFlipsSkewAndPNG(t *testing.T) {
	for _, asPNG := range []bool{false, true} {
		name := "rgba"
		if asPNG {
			name = "png"
		}
		t.Run(name, func(t *testing.T) {
			atlas := makeAlphaTestAtlas(t, asPNG)
			baseFrame := atlas.Frames["gem"]

			// Untransformed basic checks:
			// Untrimmed 16x16, trimmed content at [4..10) x [3..11).
			// Opaque: [4..7) x [3..7); semi (100): [7..10) x [3..7); transparent: [4..10) x [7..11); padding outside.
			sp := sprite.NewSprite(baseFrame)
			hit128 := scene.AlphaHit(atlas, &sp, 128)
			hitAny := scene.AlphaHit(atlas, &sp, 0) // 0 defaults to 1

			if !hit128(core.Point{X: 5.5, Y: 4.5}) {
				t.Fatal("opaque pixel missed with threshold 128")
			}
			if hit128(core.Point{X: 8.5, Y: 4.5}) {
				t.Fatal("semi-transparent pixel (alpha 100) hit with threshold 128")
			}
			if !hitAny(core.Point{X: 8.5, Y: 4.5}) {
				t.Fatal("semi-transparent pixel (alpha 100) missed with threshold 0 (default 1)")
			}
			if hitAny(core.Point{X: 5.5, Y: 9.5}) {
				t.Fatal("transparent pixel inside trimmed rect hit")
			}
			if hitAny(core.Point{X: 1.5, Y: 1.5}) || hitAny(core.Point{X: 14.5, Y: 14.5}) {
				t.Fatal("transparent trimmed padding hit")
			}

			// Test arbitrary TRS + non-centered origin + every combination of Sprite and Frame FlipX/FlipY!
			opaqueLocal := math2d.Vec2{X: 5.5, Y: 4.5}      // alpha 255
			semiLocal := math2d.Vec2{X: 8.5, Y: 4.5}        // alpha 100
			transparentLocal := math2d.Vec2{X: 5.5, Y: 9.5} // alpha 0
			paddingLocal := math2d.Vec2{X: 1.5, Y: 1.5}     // outside trimmed rect

			for _, frameFlip := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
				for _, spriteFlip := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
					for _, rot := range []float32{0, math.Pi / 2, 0.7} {
						f := baseFrame
						f.FlipX, f.FlipY = frameFlip[0], frameFlip[1]
						s := sprite.NewSprite(f)
						s.X, s.Y = 50, -30
						s.OriginX, s.OriginY = 3, 11
						s.ScaleX, s.ScaleY = 2, 1.5
						s.Rotation = rot
						s.FlipX, s.FlipY = spriteFlip[0], spriteFlip[1]

						m := s.Transform()
						toWorld := func(v math2d.Vec2) core.Point {
							w := m.TransformPoint(v)
							return core.Point{X: core.Points(w.X), Y: core.Points(w.Y)}
						}
						ah := scene.AlphaHit(atlas, &s, 128)
						if !ah(toWorld(opaqueLocal)) {
							t.Fatalf("frameFlip=%v spriteFlip=%v rot=%v: opaque missed", frameFlip, spriteFlip, rot)
						}
						if ah(toWorld(semiLocal)) {
							t.Fatalf("frameFlip=%v spriteFlip=%v rot=%v: semi hit at threshold 128", frameFlip, spriteFlip, rot)
						}
						if ah(toWorld(transparentLocal)) {
							t.Fatalf("frameFlip=%v spriteFlip=%v rot=%v: transparent hit", frameFlip, spriteFlip, rot)
						}
						if ah(toWorld(paddingLocal)) {
							t.Fatalf("frameFlip=%v spriteFlip=%v rot=%v: trimmed padding hit", frameFlip, spriteFlip, rot)
						}
					}
				}
			}

			// Test arbitrary affine matrix with skew/shear via AlphaHitAffine.
			shear := math2d.Affine{A: 1.5, B: 0.5, C: 0.75, D: 1.25, Tx: 40, Ty: 20}
			ahSkew := scene.AlphaHitAffine(atlas, baseFrame, shear, 128)
			pOpaque := shear.TransformPoint(opaqueLocal)
			pPad := shear.TransformPoint(paddingLocal)
			pTrans := shear.TransformPoint(transparentLocal)
			if !ahSkew(core.Point{X: core.Points(pOpaque.X), Y: core.Points(pOpaque.Y)}) {
				t.Fatal("sheared opaque pixel missed")
			}
			if ahSkew(core.Point{X: core.Points(pPad.X), Y: core.Points(pPad.Y)}) {
				t.Fatal("sheared trimmed padding hit")
			}
			if ahSkew(core.Point{X: core.Points(pTrans.X), Y: core.Points(pTrans.Y)}) {
				t.Fatal("sheared transparent pixel hit")
			}
		})
	}

	// Safety checks: nil atlas, URI-only atlas, nil sprite, invisible sprite, NaN/Inf.
	uriAtlas := &sprite.Atlas{Image: core.ImageSource{URI: "asset:missing.png"}}
	sp := sprite.NewSprite(testAtlas.Frames["hero"])
	if scene.AlphaHit(nil, &sp, 1)(core.Point{X: 5, Y: 5}) {
		t.Fatal("nil atlas hit")
	}
	if scene.AlphaHit(uriAtlas, &sp, 1)(core.Point{X: 5, Y: 5}) {
		t.Fatal("URI-only atlas hit")
	}
	if scene.AlphaHit(testAtlas, nil, 1)(core.Point{X: 5, Y: 5}) {
		t.Fatal("nil sprite hit")
	}
	atlas := makeAlphaTestAtlas(t, false)
	invSp := sprite.NewSprite(atlas.Frames["gem"])
	invSp.Alpha = 0
	if scene.AlphaHit(atlas, &invSp, 1)(core.Point{X: 5.5, Y: 4.5}) {
		t.Fatal("invisible sprite hit")
	}
	visSp := sprite.NewSprite(atlas.Frames["gem"])
	if scene.AlphaHit(atlas, &visSp, 1)(core.Point{X: core.Points(math.NaN()), Y: 4.5}) {
		t.Fatal("NaN point hit")
	}
	if scene.AlphaHit(atlas, &visSp, 1)(core.Point{X: core.Points(math.Inf(1)), Y: 4.5}) {
		t.Fatal("Inf point hit")
	}
}
