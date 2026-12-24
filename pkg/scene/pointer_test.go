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
	"github.com/nsgo-dev/nsgo/nsgotest"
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

	// DispatchPress keeps the topmost-target contract: the handler-less EventAuto decorAuto sprite blocks the press, and EventPassive/EventNone targets pass it through to bottom.
	pressed := false
	bottom.OnPress = func(scene.HitResult, core.PressEvent) { pressed = true }
	if sc.DispatchPress(core.PressEvent{Position: core.Point{X: 10, Y: 10}}) || pressed {
		t.Fatalf("DispatchPress passed through the handler-less topmost decorAuto sprite")
	}
	sc.SetSpriteHit(&decorAuto, scene.HitOptions{EventMode: scene.EventPassive})
	if !sc.DispatchPress(core.PressEvent{Position: core.Point{X: 10, Y: 10}}) || !pressed {
		t.Fatalf("DispatchPress should pass through EventNone/EventPassive targets to bottom")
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
	if !(math.Abs(float64(lastDragWorld.X)-128) <= 1e-3) || !(math.Abs(float64(lastDragLocal.X)-36) <= 1e-3) {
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

func TestPointerDispatcherStaleCaptureAndLayerVisibility(t *testing.T) {
	sc := scene.NewScene(nil)
	layer := sc.AddLayer(scene.NewLayer("ui", scene.SpaceScreen, 1))

	var moves, ups int
	dr := scene.NewDrawable(nil)
	dr.Hit = scene.RectHit(core.Bounds{Size: core.Size{Width: 50, Height: 50}})
	dr.Cursor = core.CursorGrabbing
	dr.OnPointerMove = func(*scene.PointerEvent) { moves++ }
	dr.OnPointerUp = func(*scene.PointerEvent) { ups++ }

	cg := &scene.CanvasGroup{Visible: true, Items: []scene.Item{{Drawable: dr}}}
	layer.AddCanvasGroup(cg)

	d := sc.NewPointerDispatcher()
	if !d.Capture(1, scene.DrawableTarget(dr)) {
		t.Fatal("Capture failed on active drawable in visible CanvasGroup")
	}
	if d.Cursor() != core.CursorGrabbing {
		t.Fatalf("Cursor() = %v, want CursorGrabbing", d.Cursor())
	}

	// Hide ancestor CanvasGroup -> capture must invalidate, cursor resets, move does not reach dr.
	cg.Visible = false
	if d.Cursor() != core.CursorDefault || d.CursorFor(1) != core.CursorDefault {
		t.Fatalf("hidden CanvasGroup leaked cursor: %v / %v", d.Cursor(), d.CursorFor(1))
	}
	if _, ok := d.Captured(1); ok {
		t.Fatal("Captured(1) still true after hiding CanvasGroup")
	}
	d.DispatchMove(1, core.Point{X: 10, Y: 10}, core.Modifiers{})
	if moves != 0 {
		t.Fatalf("stale captured drawable received %d moves", moves)
	}

	// Restore CanvasGroup, capture again, then hide Layer -> cursor and capture must drop.
	cg.Visible = true
	if !d.Capture(1, scene.DrawableTarget(dr)) {
		t.Fatal("re-capture failed")
	}
	layer.Visible = false
	if d.Cursor() != core.CursorDefault {
		t.Fatalf("hidden Layer leaked drawable cursor: %v", d.Cursor())
	}
	d.DispatchUp(1, core.Point{X: 10, Y: 10}, core.MouseButtonLeft, core.Modifiers{})
	if ups != 0 {
		t.Fatalf("stale captured drawable received %d ups on hidden layer", ups)
	}

	// Restore Layer, capture, then set Layer.EventMode = EventNone -> drops capture and cursor.
	layer.Visible = true
	if !d.Capture(1, scene.DrawableTarget(dr)) {
		t.Fatal("re-capture failed")
	}
	layer.EventMode = scene.EventNone
	if d.Cursor() != core.CursorDefault {
		t.Fatalf("EventNone Layer leaked drawable cursor: %v", d.Cursor())
	}
	if _, ok := d.Captured(1); ok {
		t.Fatal("Captured(1) still true on EventNone layer")
	}
	layer.EventMode = scene.EventAuto

	// Sprite capture invalidated on Alpha == 0 and on removal from Batch.Sprites.
	sp := sprite.NewSprite(testAtlas.Frames["hero"])
	sp.X, sp.Y = 60, 0
	batch := &sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&sp}}
	layer.AddBatch(batch)
	sc.SetSpriteHit(&sp, scene.HitOptions{
		Cursor:        core.CursorPointer,
		OnPointerMove: func(*scene.PointerEvent) { moves++ },
	})
	if !d.Capture(2, scene.SpriteTarget(&sp)) {
		t.Fatal("Capture failed on active sprite")
	}
	sp.Alpha = 0
	if d.CursorFor(2) != core.CursorDefault {
		t.Fatalf("Alpha==0 sprite leaked cursor: %v", d.CursorFor(2))
	}
	d.DispatchMove(2, core.Point{X: 65, Y: 5}, core.Modifiers{})
	if moves != 0 {
		t.Fatalf("Alpha==0 captured sprite received %d moves", moves)
	}

	sp.Alpha = 1
	if !d.Capture(2, scene.SpriteTarget(&sp)) {
		t.Fatal("re-capture sprite failed")
	}
	batch.Sprites = nil // removed from scene
	if _, ok := d.Captured(2); ok {
		t.Fatal("removed sprite remained captured")
	}
	if d.CursorFor(2) != core.CursorDefault {
		t.Fatalf("removed sprite leaked cursor: %v", d.CursorFor(2))
	}
}

func TestPointerDispatcherReentrantLeaveAndCleanHoverFields(t *testing.T) {
	sc := scene.NewScene(nil)
	layer := sc.AddLayer(scene.NewLayer("ui", scene.SpaceScreen, 1))
	d := sc.NewPointerDispatcher()

	var log []string
	var mode string
	var enterEv, leaveEv scene.PointerEvent

	a := scene.NewDrawable(nil)
	a.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 40, Height: 40}})
	a.OnPointerEnter = func(ev *scene.PointerEvent) {
		enterEv = *ev
		log = append(log, "a:enter")
	}
	a.OnPointerLeave = func(ev *scene.PointerEvent) {
		leaveEv = *ev
		log = append(log, "a:leave")
		switch mode {
		case "leave":
			d.Leave(ev.PointerID)
		case "cancel":
			d.DispatchCancel(ev.PointerID)
		}
	}

	b := scene.NewDrawable(nil)
	b.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 50, Y: 0}, Size: core.Size{Width: 40, Height: 40}})
	b.OnPointerEnter = func(ev *scene.PointerEvent) { log = append(log, "b:enter") }
	b.OnPointerLeave = func(ev *scene.PointerEvent) { log = append(log, "b:leave") }

	layer.AddDrawable(a)
	layer.AddDrawable(b)

	// Trigger enter via DispatchDown and leave via DispatchWheel -> synthetic enter/leave must zero Button/Clicks/WheelDelta.
	d.DispatchDown(1, core.Point{X: 10, Y: 10}, core.MouseButtonLeft, core.Modifiers{})
	if enterEv.Button != core.MouseButtonNone || enterEv.Clicks != 0 || enterEv.WheelDeltaX != 0 || enterEv.WheelDeltaY != 0 {
		t.Fatalf("synthetic PointerEnter leaked fields: %+v", enterEv)
	}

	// Re-entrant Leave() inside a.OnPointerLeave while moving to b must NOT fire b:leave and must abort b:enter!
	mode = "leave"
	log = log[:0]
	d.DispatchWheel(1, core.Point{X: 60, Y: 10}, 4, -8, core.Modifiers{})
	if leaveEv.Button != core.MouseButtonNone || leaveEv.Clicks != 0 || leaveEv.WheelDeltaX != 0 || leaveEv.WheelDeltaY != 0 {
		t.Fatalf("synthetic PointerLeave leaked fields: %+v", leaveEv)
	}
	if !slices.Equal(log, []string{"a:leave"}) {
		t.Fatalf("re-entrant Leave log = %v, want [a:leave]", log)
	}
	if _, ok := d.Hovered(1); ok {
		t.Fatal("pointer 1 should not be hovered after re-entrant Leave")
	}

	// Re-entrant DispatchCancel() inside a.OnPointerLeave must also abort b:enter and never fire b:leave.
	mode = ""
	d.DispatchMove(1, core.Point{X: 10, Y: 10}, core.Modifiers{})
	mode = "cancel"
	log = log[:0]
	d.DispatchMove(1, core.Point{X: 60, Y: 10}, core.Modifiers{})
	if !slices.Equal(log, []string{"a:leave"}) {
		t.Fatalf("re-entrant Cancel log = %v, want [a:leave]", log)
	}
	if _, ok := d.Hovered(1); ok {
		t.Fatal("pointer 1 should not be hovered after re-entrant Cancel")
	}
}

func TestPointerDispatcherTouchCleanupWheelCaptureButtonsAndRepeatDrag(t *testing.T) {
	cam := &tilemap.Camera{X: 150, Y: 50, Zoom: 1, Width: 300, Height: 100}
	sc := scene.NewScene(cam)
	layer := sc.AddLayer(scene.NewLayer("rep", scene.SpaceWorld, 1))
	layer.RepeatX = true
	layer.RepeatWidth = 100

	sp := sprite.NewSprite(testAtlas.Frames["hero"]) // 16x16 at world (10..26, 40..56)
	sp.X, sp.Y = 10, 40
	other := sprite.NewSprite(testAtlas.Frames["hero"]) // 16x16 at world (50..66, 40..56)
	other.X, other.Y = 50, 40
	layer.AddBatch(&sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&sp, &other}})

	d := sc.NewPointerDispatcher()
	var touchLeaves, otherEnters, spWheels int
	var lastButtons uint32
	var dragWorldX []core.Points

	sc.SetSpriteHit(&sp, scene.HitOptions{
		Cursor:         core.CursorPointer,
		OnPointerLeave: func(*scene.PointerEvent) { touchLeaves++ },
		OnPointerMove: func(ev *scene.PointerEvent) {
			lastButtons = ev.Buttons
			dragWorldX = append(dragWorldX, ev.WorldPos.X)
		},
		OnWheel: func(*scene.PointerEvent) { spWheels++ },
	})
	sc.SetSpriteHit(&other, scene.HitOptions{
		Cursor:         core.CursorText,
		OnPointerEnter: func(*scene.PointerEvent) { otherEnters++ },
	})

	// 1. TouchStart -> TouchEnd across multiple Touch IDs fires PointerLeave and clears Hovered & Cursor.
	for id := 1; id <= 5; id++ {
		d.HandleTouch(core.TouchEvent{
			Phase:   core.TouchStart,
			Touches: []core.Touch{{ID: id, Position: core.Point{X: 18, Y: 48}, Changed: true}},
		})
		if h, ok := d.Hovered(int64(id)); !ok || h.Sprite != &sp {
			t.Fatalf("touch %d not hovered on start", id)
		}
		d.HandleTouch(core.TouchEvent{
			Phase:   core.TouchEnd,
			Touches: []core.Touch{{ID: id, Position: core.Point{X: 18, Y: 48}, Changed: true}},
		})
		if _, ok := d.Hovered(int64(id)); ok {
			t.Fatalf("touch %d still hovered after TouchEnd", id)
		}
	}
	if touchLeaves != 5 {
		t.Fatalf("touchLeaves = %d, want 5", touchLeaves)
	}
	if d.Cursor() != core.CursorDefault {
		t.Fatalf("Cursor() after TouchEnd = %v, want CursorDefault", d.Cursor())
	}

	// 2. Captured drag on repeated copy (1, 0): view (118, 48) hits copy 1 -> WorldPos.X = 18.
	// Dragging to view (133, 48) must smoothly report WorldPos.X = 33 (not jump to 133).
	dragWorldX = nil
	d.HandleMouseDown(core.MouseButtonEvent{Position: core.Point{X: 118, Y: 48}, Button: core.MouseButtonLeft, Clicks: 1})
	if !d.Capture(0, scene.SpriteTarget(&sp)) {
		t.Fatal("Capture on repeated copy failed")
	}
	// Wheel and secondary button down over `other` while captured must NOT corrupt hover or enter `other`.
	d.DispatchWheel(0, core.Point{X: 158, Y: 48}, 0, -3, core.Modifiers{})
	d.HandleMouseDown(core.MouseButtonEvent{Position: core.Point{X: 158, Y: 48}, Button: core.MouseButtonRight, Clicks: 1})
	if otherEnters != 0 || spWheels != 1 {
		t.Fatalf("during capture: otherEnters=%d spWheels=%d, want 0 and 1", otherEnters, spWheels)
	}

	// Multi-button move keeps both bits; MouseButtonNone clears stale buttons (released outside window).
	d.HandleMouseMove(core.MouseEvent{Position: core.Point{X: 133, Y: 48}, PressedButton: core.MouseButtonLeft})
	wantBoth := uint32((1 << uint(core.MouseButtonLeft)) | (1 << uint(core.MouseButtonRight)))
	if lastButtons != wantBoth {
		t.Fatalf("multi-button move Buttons = %#x, want %#x", lastButtons, wantBoth)
	}
	if len(dragWorldX) == 0 || !(math.Abs(float64(dragWorldX[len(dragWorldX)-1])-33) <= 1e-3) {
		t.Fatalf("repeated-layer captured drag WorldPos.X = %v, want 33", dragWorldX)
	}
	d.HandleMouseMove(core.MouseEvent{Position: core.Point{X: 135, Y: 48}, PressedButton: core.MouseButtonNone})
	if lastButtons != 0 {
		t.Fatalf("MouseButtonNone move did not clear stale Buttons: got %#x", lastButtons)
	}
}

func TestFrameAlphaEdgeCasesImageTypesAndOverlay3DPassThrough(t *testing.T) {
	// 1. Non-zero Bounds().Min on *image.RGBA + DPI scaling + huge finite coords (no int overflow).
	sub := image.NewRGBA(image.Rect(10, 20, 30, 40)) // 20x20 pixels at non-zero Min(10,20)
	// Set pixel at (10+4, 20+6) opaque.
	sub.SetRGBA(14, 26, color.RGBA{R: 255, A: 255})
	dpiAtlas := &sprite.Atlas{
		Image: core.ImageSource{
			Pixels: sub,
			Size:   core.Size{Width: 10, Height: 10}, // 2x DPI (pxPerPt = 2)
		},
		Frames: map[string]sprite.Frame{
			"f": {X: 0, Y: 0, W: 10, H: 10, Width: 10, Height: 10},
		},
	}
	// Local point (2.25, 3.25) * 2 = (4.5, 6.5) -> pixel (10+4, 20+6) -> OPAQUE!
	if !scene.FrameAlphaAt(dpiAtlas, dpiAtlas.Frames["f"], core.Point{X: 2.25, Y: 3.25}, 200) {
		t.Fatal("non-zero Bounds.Min + 2x DPI opaque pixel missed")
	}
	if scene.FrameAlphaAt(dpiAtlas, dpiAtlas.Frames["f"], core.Point{X: 0.25, Y: 0.25}, 1) {
		t.Fatal("non-zero Bounds.Min + 2x DPI transparent pixel hit")
	}
	// Non-finite Image.Size and huge finite frame X must safely return false.
	nanSizeAtlas := *dpiAtlas
	nanSizeAtlas.Image.Size = core.Size{Width: core.Points(math.NaN()), Height: 10}
	if scene.FrameAlphaAt(&nanSizeAtlas, dpiAtlas.Frames["f"], core.Point{X: 2.25, Y: 3.25}, 1) {
		t.Fatal("NaN Image.Size hit")
	}
	hugeFrame := sprite.Frame{X: 1e30, Y: 0, W: 10, H: 10, Width: 10, Height: 10}
	if scene.FrameAlphaAt(dpiAtlas, hugeFrame, core.Point{X: 2, Y: 2}, 1) {
		t.Fatal("huge finite frame.X overflowed and hit")
	}

	// 2. Non-RGBA PNG image formats: NRGBA, Paletted, Gray.
	nrgba := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	nrgba.SetNRGBA(2, 2, color.NRGBA{R: 255, G: 0, B: 0, A: 180})
	pal := image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{
		color.NRGBA{0, 0, 0, 0},
		color.NRGBA{255, 255, 255, 255},
	})
	pal.SetColorIndex(2, 2, 1)
	gray := image.NewGray(image.Rect(0, 0, 8, 8))
	gray.SetGray(2, 2, color.Gray{Y: 128})

	for _, tc := range []struct {
		name      string
		img       image.Image
		wantHit2  bool
		wantHit0  bool
		threshold uint8
	}{
		{"nrgba", nrgba, true, false, 150},
		{"paletted", pal, true, false, 200},
		{"gray", gray, true, true, 255}, // Gray is always opaque alpha 255
	} {
		var buf bytes.Buffer
		if err := png.Encode(&buf, tc.img); err != nil {
			t.Fatalf("png.Encode(%s): %v", tc.name, err)
		}
		at := &sprite.Atlas{Image: core.ImageSource{Data: buf.Bytes()}}
		fr := sprite.Frame{W: 8, H: 8, Width: 8, Height: 8}
		if got := scene.FrameAlphaAt(at, fr, core.Point{X: 2.5, Y: 2.5}, tc.threshold); got != tc.wantHit2 {
			t.Fatalf("%s (2.5,2.5) = %v, want %v", tc.name, got, tc.wantHit2)
		}
		if got := scene.FrameAlphaAt(at, fr, core.Point{X: 0.5, Y: 0.5}, tc.threshold); got != tc.wantHit0 {
			t.Fatalf("%s (0.5,0.5) = %v, want %v", tc.name, got, tc.wantHit0)
		}
	}

	// 3. Overlay3D EventMode parity with Scene & SplitScreen: a handler-less EventAuto sprite blocks presses and touches, EventPassive/EventNone pass them through.
	var ov *scene.Overlay3D
	var sc *scene.Scene
	var decor sprite.Sprite
	var pressed, touched int
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ov = scene.NewOverlay3D(cx)
		sc = scene.NewScene(nil)
		bgLayer := sc.AddLayer(scene.NewLayer("bg", scene.SpaceScreen, 1))
		btn := scene.NewDrawable(nil)
		btn.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 40, Height: 40}})
		btn.OnPress = func(scene.HitResult, core.PressEvent) { pressed++ }
		btn.OnTouch = func(scene.HitResult, core.TouchEvent) { touched++ }
		bgLayer.AddDrawable(btn)

		noneLayer := sc.AddLayer(scene.NewLayer("none_layer", scene.SpaceScreen, 10))
		noneLayer.EventMode = scene.EventNone
		blocked := scene.NewDrawable(nil)
		blocked.Hit = scene.RectHit(core.Bounds{Size: core.Size{Width: 40, Height: 40}})
		blocked.OnPress = func(scene.HitResult, core.PressEvent) { t.Error("EventNone layer intercepted press") }
		noneLayer.AddDrawable(blocked)

		// Decorative standalone batch sprite over btn (no OnPress/OnTouch, EventAuto) + EventPassive sprite.
		decor = sprite.NewSprite(testAtlas.Frames["btn"])
		decor.X, decor.Y = 0, 0
		passiveSp := sprite.NewSprite(testAtlas.Frames["btn"])
		passiveSp.X, passiveSp.Y, passiveSp.Z = 0, 0, 5
		sc.SetSpriteHit(&passiveSp, scene.HitOptions{
			EventMode: scene.EventPassive,
			OnPress:   func(scene.HitResult, core.PressEvent) { t.Error("EventPassive sprite intercepted press") },
		})

		ov.Scene = sc
		ov.AddBatch(&sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&decor, &passiveSp}})
		return core.View{}
	})

	win := core.Size{Width: 100, Height: 100}
	if ov.DispatchPress(win, core.PressEvent{Position: core.Point{X: 10, Y: 10}}) || pressed != 0 {
		t.Fatalf("Overlay3D.DispatchPress passed through a handler-less topmost sprite (pressed=%d)", pressed)
	}
	if ov.DispatchTouch(win, core.TouchEvent{
		Phase:   core.TouchStart,
		Touches: []core.Touch{{ID: 1, Position: core.Point{X: 10, Y: 10}, Changed: true}},
	}) || touched != 0 {
		t.Fatalf("Overlay3D.DispatchTouch passed through a handler-less topmost sprite (touched=%d)", touched)
	}
	sc.SetSpriteHit(&decor, scene.HitOptions{EventMode: scene.EventPassive})
	if !ov.DispatchPress(win, core.PressEvent{Position: core.Point{X: 10, Y: 10}}) || pressed != 1 {
		t.Fatalf("Overlay3D.DispatchPress did not pass through EventPassive/EventNone to btn (pressed=%d)", pressed)
	}
	if !ov.DispatchTouch(win, core.TouchEvent{
		Phase:   core.TouchStart,
		Touches: []core.Touch{{ID: 1, Position: core.Point{X: 10, Y: 10}, Changed: true}},
	}) || touched != 1 {
		t.Fatalf("Overlay3D.DispatchTouch did not pass through EventPassive/EventNone to btn (touched=%d)", touched)
	}
}

func TestDispatchPressAndTouchHandlerlessBackdropBlocksTargetsBelow(t *testing.T) {
	sc := scene.NewScene(nil)
	game := sc.AddLayer(scene.NewLayer("game", scene.SpaceScreen, 1))
	modal := sc.AddLayer(scene.NewLayer("modal", scene.SpaceScreen, 10))

	var pressed, touched int
	button := scene.NewDrawable(nil)
	button.Hit = scene.RectHit(core.Bounds{Size: core.Size{Width: 40, Height: 40}})
	button.OnPress = func(scene.HitResult, core.PressEvent) { pressed++ }
	button.OnTouch = func(scene.HitResult, core.TouchEvent) { touched++ }
	game.AddDrawable(button)

	// A full-screen dim backdrop without callbacks swallows clicks meant for the gameplay button.
	backdrop := scene.NewDrawable(nil)
	backdrop.Hit = scene.RectHit(core.Bounds{Size: core.Size{Width: 100, Height: 100}})
	modal.AddDrawable(backdrop)

	ss := scene.NewSplitScreen(scene.SplitViewport{Region: core.Bounds{Size: core.Size{Width: 100, Height: 100}}, Scene: sc})
	press := core.PressEvent{Position: core.Point{X: 10, Y: 10}}
	touch := core.TouchEvent{
		Phase:   core.TouchStart,
		Touches: []core.Touch{{ID: 1, Position: core.Point{X: 10, Y: 10}, Changed: true}},
	}

	if sc.DispatchPress(press) || pressed != 0 {
		t.Fatalf("Scene.DispatchPress leaked through a handler-less backdrop (pressed=%d)", pressed)
	}
	if sc.DispatchTouch(touch) || touched != 0 {
		t.Fatalf("Scene.DispatchTouch leaked through a handler-less backdrop (touched=%d)", touched)
	}
	if _, handled := ss.DispatchPress(nil, press); handled || pressed != 0 {
		t.Fatalf("SplitScreen.DispatchPress leaked through a handler-less backdrop (pressed=%d)", pressed)
	}
	if ss.DispatchTouch(nil, touch) || touched != 0 {
		t.Fatalf("SplitScreen.DispatchTouch leaked through a handler-less backdrop (touched=%d)", touched)
	}

	// EventPassive opts the backdrop out, so presses and touches reach the button.
	backdrop.EventMode = scene.EventPassive
	if !sc.DispatchPress(press) || pressed != 1 {
		t.Fatalf("Scene.DispatchPress did not pass through an EventPassive backdrop (pressed=%d)", pressed)
	}
	if !sc.DispatchTouch(touch) || touched != 1 {
		t.Fatalf("Scene.DispatchTouch did not pass through an EventPassive backdrop (touched=%d)", touched)
	}
	if _, handled := ss.DispatchPress(nil, press); !handled || pressed != 2 {
		t.Fatalf("SplitScreen.DispatchPress did not pass through an EventPassive backdrop (pressed=%d)", pressed)
	}
	if !ss.DispatchTouch(nil, touch) || touched != 2 {
		t.Fatalf("SplitScreen.DispatchTouch did not pass through an EventPassive backdrop (touched=%d)", touched)
	}
}

func TestFrameAlphaAtRotatedAndMeshFrames(t *testing.T) {
	opaque := color.RGBA{A: 255}
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	at := &sprite.Atlas{Image: core.ImageSource{Pixels: img, Size: core.Size{Width: 4, Height: 4}}}

	// A rotated frame 3 wide and 2 high is stored 2 wide and 3 high: the picture's top left pixel is the part's top right one.
	img.SetRGBA(1, 0, opaque)
	img.SetRGBA(2, 0, opaque) // a neighbouring frame's pixel, right of the stored part
	rotated := sprite.Frame{W: 3, H: 2, Width: 3, Height: 2, Rotated: true}
	if !scene.FrameAlphaAt(at, rotated, core.Point{X: 0.5, Y: 0.5}, 1) {
		t.Fatal("rotated frame missed the picture's opaque top left pixel")
	}
	if scene.FrameAlphaAt(at, rotated, core.Point{X: 2.5, Y: 0.5}, 1) {
		t.Fatal("rotated frame hit a neighbouring frame's pixel outside its stored part")
	}
	if scene.FrameAlphaAt(at, rotated, core.Point{X: 0, Y: 0}, 1) != scene.FrameAlphaAt(at, rotated, core.Point{X: 0.5, Y: 0.5}, 1) {
		t.Fatal("rotated frame's top left corner sampled a different pixel than its top left pixel")
	}

	// A polygon-packed frame shows only its mesh's triangle; the rectangle's other corner holds a neighbour's pixels.
	img2 := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img2.SetRGBA(0, 0, opaque)
	img2.SetRGBA(3, 3, opaque)
	at2 := &sprite.Atlas{Image: core.ImageSource{Pixels: img2, Size: core.Size{Width: 4, Height: 4}}}
	tri := []math2d.Vec2{{X: 0, Y: 0}, {X: 4, Y: 0}, {X: 0, Y: 4}}
	meshed := sprite.Frame{W: 4, H: 4, Width: 4, Height: 4, Mesh: &sprite.FrameMesh{Vertices: tri, UV: tri, Triangles: [][3]int{{0, 1, 2}}}}
	if !scene.FrameAlphaAt(at2, meshed, core.Point{X: 0.5, Y: 0.5}, 1) {
		t.Fatal("mesh frame missed an opaque pixel inside its triangle")
	}
	if scene.FrameAlphaAt(at2, meshed, core.Point{X: 3.5, Y: 3.5}, 1) {
		t.Fatal("mesh frame hit a neighbour's pixel outside its triangle")
	}
}
