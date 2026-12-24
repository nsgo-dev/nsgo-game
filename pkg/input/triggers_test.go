package input_test

import (
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func keyEv(k, code string) core.KeyEvent { return core.KeyEvent{Key: k, Code: code} }

func TestTriggerSpecValidation(t *testing.T) {
	for _, x := range []input.TriggerSpec{
		{Kind: input.TriggerHold, TimeMillis: 500},
		{Kind: input.TriggerTap, TimeMillis: 200},
		{Kind: input.TriggerDoubleTap, TimeMillis: 150, IntervalMillis: 300},
		{Kind: input.TriggerChord, With: "shift"},
		{Kind: input.TriggerRepeat, IntervalMillis: 100},
	} {
		if err := x.Validate(); err != nil {
			t.Fatalf("%+v: %v", x, err)
		}
	}
	for _, bad := range []input.TriggerSpec{
		{Kind: "bogus"},
		{Kind: input.TriggerHold, TimeMillis: -1},
		{Kind: input.TriggerDoubleTap, IntervalMillis: -5},
		{Kind: input.TriggerChord},
		{Kind: input.TriggerRepeat},
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("expected error for invalid trigger %+v", bad)
		}
	}
}

func TestModifierValidationAndApply(t *testing.T) {
	for _, ok := range []input.Modifier{
		{Kind: input.ModifierNegate},
		{Kind: input.ModifierSwizzle},
		{Kind: input.ModifierScale, Scale: 0.5},
		{Kind: input.ModifierScale, X: 2, Y: 0.5},
	} {
		if err := ok.Validate(); err != nil {
			t.Fatalf("%+v: %v", ok, err)
		}
	}
	for _, bad := range []input.Modifier{
		{Kind: "bogus"},
		{Kind: input.ModifierNegate, Scale: 1},
		{Kind: input.ModifierSwizzle, X: 1},
		{Kind: input.ModifierScale},
		{Kind: input.ModifierScale, Scale: -1},
		{Kind: input.ModifierScale, Scale: math.NaN()},
		{Kind: input.ModifierScale, Scale: math.Inf(1)},
		{Kind: input.ModifierScale, X: math.NaN()},
		{Kind: input.ModifierScale, Y: -0.5},
		{Kind: input.ModifierScale, Scale: 2, X: 1},
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("expected error for invalid modifier %+v", bad)
		}
	}

	got := input.ApplyModifiers(math2d.Vec2{X: 1, Y: 2}, []input.Modifier{
		{Kind: input.ModifierSwizzle},
		{Kind: input.ModifierScale, X: 0.5, Y: 3},
		{Kind: input.ModifierNegate},
	})
	if !(math.Abs(float64(got.X)+1) <= 1e-6) || !(math.Abs(float64(got.Y)+3) <= 1e-6) {
		t.Fatalf("ApplyModifiers = %+v, want {-1 -3}", got)
	}
	// Non-finite / negative scale factors must be ignored safely without producing NaN/Inf.
	safe := input.ApplyModifiers(math2d.Vec2{X: 1, Y: 2}, []input.Modifier{
		{Kind: input.ModifierScale, Scale: math.NaN()},
		{Kind: input.ModifierScale, Scale: math.Inf(1)},
		{Kind: input.ModifierScale, Scale: -2},
	})
	if safe.X != 1 || safe.Y != 2 {
		t.Fatalf("ApplyModifiers unsafe scale = %+v, want {1 2}", safe)
	}
	// Non-finite inputs and float32-overflowing scales must stay finite.
	nanIn := input.ApplyModifiers(math2d.Vec2{X: float32(math.NaN()), Y: float32(math.Inf(1))}, nil)
	if nanIn.X != 0 || nanIn.Y != 0 {
		t.Fatalf("ApplyModifiers non-finite input = %+v, want {0 0}", nanIn)
	}
	huge := input.ApplyModifiers(math2d.Vec2{X: 1, Y: -1}, []input.Modifier{{Kind: input.ModifierScale, Scale: 1e40}})
	if math.IsInf(float64(huge.X), 0) || math.IsNaN(float64(huge.X)) || huge.X != math.MaxFloat32 || huge.Y != -math.MaxFloat32 {
		t.Fatalf("ApplyModifiers huge scale = %+v, want finite clamped MaxFloat32", huge)
	}
}

func TestTriggerHoldPhasesAndCancel(t *testing.T) {
	a := input.NewActions()
	a.SetStepRate(60)
	// 100ms at 60Hz = 6 steps.
	a.BindAction("charge", input.ActionBinding{
		Input:   input.Key("e"),
		Trigger: &input.TriggerSpec{Kind: input.TriggerHold, TimeMillis: 100},
	})

	a.Step()
	if a.Phase("charge") != input.PhaseNone || a.Pressed("charge") {
		t.Fatalf("idle: phase=%v pressed=%v", a.Phase("charge"), a.Pressed("charge"))
	}

	// Early release cancels before reaching 6 steps.
	a.OnKeyDown(keyEv("e", "KeyE"))
	a.Step() // step 1
	if a.Phase("charge") != input.PhaseStarted || a.Pressed("charge") {
		t.Fatalf("step 1: phase=%v pressed=%v, want started/false", a.Phase("charge"), a.Pressed("charge"))
	}
	a.Step() // step 2
	if a.Phase("charge") != input.PhaseOngoing || a.Pressed("charge") {
		t.Fatalf("step 2: phase=%v pressed=%v, want ongoing/false", a.Phase("charge"), a.Pressed("charge"))
	}
	a.OnKeyUp(keyEv("e", "KeyE"))
	a.Step()
	if a.Phase("charge") != input.PhaseCanceled || a.Pressed("charge") {
		t.Fatalf("early release: phase=%v pressed=%v, want canceled/false", a.Phase("charge"), a.Pressed("charge"))
	}
	a.Step()
	if a.Phase("charge") != input.PhaseNone {
		t.Fatalf("after cancel: phase=%v, want none", a.Phase("charge"))
	}

	// Full hold of 6 steps triggers on step 6, stays triggered while held, completes on release.
	a.OnKeyDown(keyEv("e", "KeyE"))
	for step := 1; step <= 5; step++ {
		a.Step()
		want := input.PhaseOngoing
		if step == 1 {
			want = input.PhaseStarted
		}
		if a.Phase("charge") != want || a.Pressed("charge") {
			t.Fatalf("hold step %d: phase=%v pressed=%v, want %v/false", step, a.Phase("charge"), a.Pressed("charge"), want)
		}
	}
	a.Step() // step 6
	if a.Phase("charge") != input.PhaseTriggered || !a.Pressed("charge") || !a.JustPressed("charge") {
		t.Fatalf("hold step 6: phase=%v pressed=%v justPressed=%v", a.Phase("charge"), a.Pressed("charge"), a.JustPressed("charge"))
	}
	a.Step() // step 7 still held
	if a.Phase("charge") != input.PhaseTriggered || !a.Pressed("charge") || a.JustPressed("charge") {
		t.Fatalf("hold step 7: phase=%v pressed=%v justPressed=%v", a.Phase("charge"), a.Pressed("charge"), a.JustPressed("charge"))
	}
	a.OnKeyUp(keyEv("e", "KeyE"))
	a.Step()
	if a.Phase("charge") != input.PhaseCompleted || a.Pressed("charge") || !a.JustReleased("charge") {
		t.Fatalf("release after hold: phase=%v pressed=%v justReleased=%v", a.Phase("charge"), a.Pressed("charge"), a.JustReleased("charge"))
	}
	a.Step()
	if a.Phase("charge") != input.PhaseNone {
		t.Fatalf("after complete: phase=%v, want none", a.Phase("charge"))
	}
}

func TestTriggerTapPhasesCancelAndBetweenSteps(t *testing.T) {
	a := input.NewActions()
	a.SetStepRate(60)
	// 50ms at 60Hz = 3 steps max.
	a.BindAction("dodge", input.ActionBinding{
		Input:   input.Key("space"),
		Trigger: &input.TriggerSpec{Kind: input.TriggerTap, TimeMillis: 50},
	})

	// Hold 2 steps then release -> triggers on release step, completes on next step.
	a.OnKeyDown(keyEv("space", "Space"))
	a.Step() // 1
	if a.Phase("dodge") != input.PhaseStarted || a.Pressed("dodge") {
		t.Fatalf("tap step 1: phase=%v pressed=%v", a.Phase("dodge"), a.Pressed("dodge"))
	}
	a.Step() // 2
	if a.Phase("dodge") != input.PhaseOngoing || a.Pressed("dodge") {
		t.Fatalf("tap step 2: phase=%v pressed=%v", a.Phase("dodge"), a.Pressed("dodge"))
	}
	a.OnKeyUp(keyEv("space", "Space"))
	a.Step()
	if a.Phase("dodge") != input.PhaseTriggered || !a.Pressed("dodge") || !a.JustPressed("dodge") {
		t.Fatalf("tap release: phase=%v pressed=%v justPressed=%v", a.Phase("dodge"), a.Pressed("dodge"), a.JustPressed("dodge"))
	}
	a.Step()
	if a.Phase("dodge") != input.PhaseCompleted || a.Pressed("dodge") || !a.JustReleased("dodge") {
		t.Fatalf("tap post-release: phase=%v pressed=%v justReleased=%v", a.Phase("dodge"), a.Pressed("dodge"), a.JustReleased("dodge"))
	}

	// Hold past 3 steps -> cancels on step 4 and does not fire on release.
	a.OnKeyDown(keyEv("space", "Space"))
	a.Step() // 1 started
	a.Step() // 2 ongoing
	a.Step() // 3 ongoing
	a.Step() // 4 canceled
	if a.Phase("dodge") != input.PhaseCanceled || a.Pressed("dodge") {
		t.Fatalf("over-held tap step 4: phase=%v pressed=%v, want canceled/false", a.Phase("dodge"), a.Pressed("dodge"))
	}
	a.OnKeyUp(keyEv("space", "Space"))
	a.Step()
	if a.Phase("dodge") != input.PhaseNone || a.Pressed("dodge") {
		t.Fatalf("release after over-held tap: phase=%v pressed=%v, want none/false", a.Phase("dodge"), a.Pressed("dodge"))
	}

	// Between-step quick tap (down + up before Step) still triggers.
	a.OnKeyDown(keyEv("space", "Space"))
	a.OnKeyUp(keyEv("space", "Space"))
	a.Step()
	if a.Phase("dodge") != input.PhaseTriggered || !a.Pressed("dodge") || !a.JustPressed("dodge") {
		t.Fatalf("between-step tap: phase=%v pressed=%v justPressed=%v", a.Phase("dodge"), a.Pressed("dodge"), a.JustPressed("dodge"))
	}
	a.Step()
	if a.Phase("dodge") != input.PhaseCompleted {
		t.Fatalf("after between-step tap: phase=%v, want completed", a.Phase("dodge"))
	}
}

func TestTriggerDoubleTapPhasesAndExpiry(t *testing.T) {
	a := input.NewActions()
	a.SetStepRate(60)
	// max tap 50ms (3 steps), window 100ms (6 steps).
	a.BindAction("dash", input.ActionBinding{
		Input:   input.Key("d"),
		Trigger: &input.TriggerSpec{Kind: input.TriggerDoubleTap, TimeMillis: 50, IntervalMillis: 100},
	})

	// Successful double tap.
	a.OnKeyDown(keyEv("d", "KeyD"))
	a.Step()
	if a.Phase("dash") != input.PhaseStarted {
		t.Fatalf("1st down: phase=%v, want started", a.Phase("dash"))
	}
	a.OnKeyUp(keyEv("d", "KeyD"))
	a.Step()
	if a.Phase("dash") != input.PhaseOngoing || a.Pressed("dash") {
		t.Fatalf("1st up: phase=%v pressed=%v, want ongoing/false", a.Phase("dash"), a.Pressed("dash"))
	}
	// Wait 3 idle steps (within 6-step window).
	for range 3 {
		a.Step()
		if a.Phase("dash") != input.PhaseOngoing {
			t.Fatalf("waiting: phase=%v, want ongoing", a.Phase("dash"))
		}
	}
	a.OnKeyDown(keyEv("d", "KeyD"))
	a.Step()
	if a.Phase("dash") != input.PhaseOngoing || a.Pressed("dash") {
		t.Fatalf("2nd down: phase=%v pressed=%v, want ongoing/false", a.Phase("dash"), a.Pressed("dash"))
	}
	a.OnKeyUp(keyEv("d", "KeyD"))
	a.Step()
	if a.Phase("dash") != input.PhaseTriggered || !a.Pressed("dash") || !a.JustPressed("dash") {
		t.Fatalf("2nd up: phase=%v pressed=%v justPressed=%v", a.Phase("dash"), a.Pressed("dash"), a.JustPressed("dash"))
	}
	a.Step()
	if a.Phase("dash") != input.PhaseCompleted || a.Pressed("dash") {
		t.Fatalf("after doubleTap: phase=%v pressed=%v, want completed/false", a.Phase("dash"), a.Pressed("dash"))
	}

	// Window expiry cancels cleanly.
	a.OnKeyDown(keyEv("d", "KeyD"))
	a.Step()
	a.OnKeyUp(keyEv("d", "KeyD"))
	a.Step() // waitSteps = 0
	for range 6 {
		a.Step() // waitSteps = 1..6
		if a.Phase("dash") != input.PhaseOngoing {
			t.Fatalf("within window: phase=%v, want ongoing", a.Phase("dash"))
		}
	}
	a.Step() // waitSteps = 7 > 6 -> canceled
	if a.Phase("dash") != input.PhaseCanceled || a.Pressed("dash") {
		t.Fatalf("window expired: phase=%v pressed=%v, want canceled/false", a.Phase("dash"), a.Pressed("dash"))
	}
}

func TestTriggerChordAndCycleProtection(t *testing.T) {
	a := input.NewActions()
	a.SetStepRate(60)
	a.Bind("shift", input.Key("shift"))
	a.BindAction("heavyAttack", input.ActionBinding{
		Input:   input.MouseButton(core.MouseButtonLeft),
		Trigger: &input.TriggerSpec{Kind: input.TriggerChord, With: "shift"},
	})

	// Click without shift -> started then canceled on release.
	a.OnPressDown(core.PressEvent{Position: core.Point{X: 10, Y: 10}})
	a.Step()
	if a.Phase("heavyAttack") != input.PhaseStarted || a.Pressed("heavyAttack") {
		t.Fatalf("without shift: phase=%v pressed=%v", a.Phase("heavyAttack"), a.Pressed("heavyAttack"))
	}
	a.OnPressUp(core.PressEvent{Position: core.Point{X: 10, Y: 10}})
	a.Step()
	if a.Phase("heavyAttack") != input.PhaseCanceled || a.Pressed("heavyAttack") {
		t.Fatalf("release without shift: phase=%v pressed=%v", a.Phase("heavyAttack"), a.Pressed("heavyAttack"))
	}

	// Shift + click -> triggered; releasing shift completes it.
	a.OnKeyDown(keyEv("shift", "ShiftLeft"))
	a.OnPressDown(core.PressEvent{Position: core.Point{X: 10, Y: 10}})
	a.Step()
	if a.Phase("heavyAttack") != input.PhaseTriggered || !a.Pressed("heavyAttack") || !a.JustPressed("heavyAttack") {
		t.Fatalf("chord active: phase=%v pressed=%v justPressed=%v", a.Phase("heavyAttack"), a.Pressed("heavyAttack"), a.JustPressed("heavyAttack"))
	}
	a.OnKeyUp(keyEv("shift", "ShiftLeft"))
	a.Step()
	if a.Phase("heavyAttack") != input.PhaseCompleted || a.Pressed("heavyAttack") {
		t.Fatalf("shift released: phase=%v pressed=%v, want completed/false", a.Phase("heavyAttack"), a.Pressed("heavyAttack"))
	}
	a.OnPressUp(core.PressEvent{Position: core.Point{X: 10, Y: 10}})
	a.Step()

	// Self-reference and 2-node cycles must never fire or hang.
	a.BindAction("self", input.ActionBinding{
		Input:   input.Key("q"),
		Trigger: &input.TriggerSpec{Kind: input.TriggerChord, With: "self"},
	})
	a.BindAction("cycA", input.ActionBinding{
		Input:   input.Key("a"),
		Trigger: &input.TriggerSpec{Kind: input.TriggerChord, With: "cycB"},
	})
	a.BindAction("cycB", input.ActionBinding{
		Input:   input.Key("b"),
		Trigger: &input.TriggerSpec{Kind: input.TriggerChord, With: "cycA"},
	})
	a.OnKeyDown(keyEv("q", "KeyQ"))
	a.OnKeyDown(keyEv("a", "KeyA"))
	a.OnKeyDown(keyEv("b", "KeyB"))
	a.Step()
	if a.Pressed("self") || a.Pressed("cycA") || a.Pressed("cycB") {
		t.Fatalf("cyclic chords fired: self=%v cycA=%v cycB=%v", a.Pressed("self"), a.Pressed("cycA"), a.Pressed("cycB"))
	}
}

func TestTriggerRepeatIntervalAndInitialDelay(t *testing.T) {
	a := input.NewActions()
	a.SetStepRate(60)
	// Interval 100ms = 6 steps, no initial delay.
	a.BindAction("scroll", input.ActionBinding{
		Input:   input.Key("down"),
		Trigger: &input.TriggerSpec{Kind: input.TriggerRepeat, IntervalMillis: 100},
	})
	// Initial delay 200ms (12 steps), interval 100ms (6 steps).
	a.BindAction("delayedScroll", input.ActionBinding{
		Input:   input.Key("up"),
		Trigger: &input.TriggerSpec{Kind: input.TriggerRepeat, TimeMillis: 200, IntervalMillis: 100},
	})

	a.OnKeyDown(keyEv("down", "ArrowDown"))
	a.OnKeyDown(keyEv("up", "ArrowUp"))
	var scrollSteps, delayedSteps []int
	for step := range 20 {
		a.Step()
		if a.Pressed("scroll") {
			if !a.JustPressed("scroll") {
				t.Fatalf("step %d: repeat pulse should set JustPressed", step)
			}
			if a.Phase("scroll") != input.PhaseTriggered {
				t.Fatalf("step %d: phase=%v, want triggered", step, a.Phase("scroll"))
			}
			scrollSteps = append(scrollSteps, step)
		} else if a.Phase("scroll") != input.PhaseOngoing {
			t.Fatalf("step %d: between pulses phase=%v, want ongoing", step, a.Phase("scroll"))
		}
		if a.Pressed("delayedScroll") {
			delayedSteps = append(delayedSteps, step)
		}
	}
	if !slices.Equal(scrollSteps, []int{0, 6, 12, 18}) {
		t.Fatalf("scrollSteps = %v, want [0 6 12 18]", scrollSteps)
	}
	if !slices.Equal(delayedSteps, []int{0, 12, 18}) {
		t.Fatalf("delayedSteps = %v, want [0 12 18]", delayedSteps)
	}

	a.OnKeyUp(keyEv("down", "ArrowDown"))
	a.OnKeyUp(keyEv("up", "ArrowUp"))
	a.Step()
	if a.Phase("scroll") != input.PhaseCompleted || a.Phase("delayedScroll") != input.PhaseCompleted {
		t.Fatalf("release repeat: scroll=%v delayed=%v, want completed", a.Phase("scroll"), a.Phase("delayedScroll"))
	}
}

func TestContextConsumptionWithTriggersAndReset(t *testing.T) {
	a := input.NewActions()
	a.SetStepRate(60)
	a.PushContext(input.InputContext{
		Name:     "gameplay",
		Priority: 1,
		ActionBindings: map[string][]input.ActionBinding{
			"charge": {{Input: input.Key("space"), Trigger: &input.TriggerSpec{Kind: input.TriggerHold, TimeMillis: 50}}},
		},
	})
	a.PushContext(input.InputContext{
		Name:     "menu",
		Priority: 10,
		Bindings: map[string][]input.Input{
			"confirm": {input.Key("space")},
		},
	})

	// While menu is enabled, space is consumed by confirm and never starts charge.
	a.OnKeyDown(keyEv("space", "Space"))
	for range 4 {
		a.Step()
		if !a.Pressed("confirm") || a.Pressed("charge") || a.Phase("charge") != input.PhaseNone {
			t.Fatalf("menu active: confirm=%v charge=%v phase=%v", a.Pressed("confirm"), a.Pressed("charge"), a.Phase("charge"))
		}
	}

	// Pop menu: charge now owns space and starts fresh, then Reset clears progress.
	a.PopContext("menu")
	a.Step()
	if a.Phase("charge") != input.PhaseStarted {
		t.Fatalf("after pop step 1: phase=%v, want started", a.Phase("charge"))
	}
	a.Reset()
	if a.Phase("charge") != input.PhaseNone {
		t.Fatalf("after Reset: phase=%v, want none", a.Phase("charge"))
	}
}

func TestVectorSpecFourActionsStickAndModifiers(t *testing.T) {
	a := input.NewActions()
	a.Bind("left", input.Key("a"))
	a.Bind("right", input.Key("d"))
	a.Bind("up", input.Key("w"))
	a.Bind("down", input.Key("s"))
	a.BindVectorSpec("move", input.VectorSpec{
		Left: "left", Right: "right", Up: "up", Down: "down",
		Stick: input.GamepadStickLeft,
		Modifiers: []input.Modifier{
			{Kind: input.ModifierScale, Scale: 0.5},
		},
	})

	a.OnKeyDown(keyEv("d", "KeyD"))
	a.OnKeyDown(keyEv("s", "KeyS"))
	a.Step()
	v := a.Vector("move")
	want := float32(math.Sqrt2 / 4) // unit diagonal * 0.5
	if !(math.Abs(float64(v.X-want)) <= 1e-5) || !(math.Abs(float64(v.Y-want)) <= 1e-5) {
		t.Fatalf("Vector(move) = %+v, want {%v %v}", v, want, want)
	}

	// Release keys, drive via gamepad left stick.
	a.OnKeyUp(keyEv("d", "KeyD"))
	a.OnKeyUp(keyEv("s", "KeyS"))
	var pad gamepad.Pad
	pad.ID = 1
	pad.Axes[gamepad.AxisLeftX] = 1
	pad.Axes[gamepad.AxisLeftY] = 0
	a.OnGamepads([]gamepad.Pad{pad})
	a.Step()
	v = a.Vector("move")
	if !(math.Abs(float64(v.X)-0.5) <= 1e-5) || !(math.Abs(float64(v.Y)) <= 1e-5) {
		t.Fatalf("Vector(move) stick = %+v, want {0.5 0}", v)
	}

	// Per-binding modifiers (swizzle + negate) assemble a 2D vector directly.
	a.BindAction("aim",
		input.ActionBinding{Input: input.Key("l")},
		input.ActionBinding{Input: input.Key("j"), Modifiers: []input.Modifier{{Kind: input.ModifierNegate}}},
		input.ActionBinding{Input: input.Key("k"), Modifiers: []input.Modifier{{Kind: input.ModifierSwizzle}}},
		input.ActionBinding{Input: input.Key("i"), Modifiers: []input.Modifier{{Kind: input.ModifierSwizzle}, {Kind: input.ModifierNegate}}},
	)
	a.OnKeyDown(keyEv("i", "KeyI"))
	a.OnKeyDown(keyEv("l", "KeyL"))
	a.Step()
	av := a.Vector("aim")
	u := float32(math.Sqrt2 / 2)
	if !(math.Abs(float64(av.X-u)) <= 1e-5) || !(math.Abs(float64(av.Y+u)) <= 1e-5) {
		t.Fatalf("Vector(aim) = %+v, want {%v %v}", av, u, -u)
	}
}

func TestPerContextRebindingAndStorageRoundTrip(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return core.View{} })
	store := app.Storage()
	a := input.NewActions()
	a.BindAction("charge", input.ActionBinding{
		Input:     input.Key("e"),
		Trigger:   &input.TriggerSpec{Kind: input.TriggerHold, TimeMillis: 400},
		Modifiers: []input.Modifier{{Kind: input.ModifierScale, Scale: 0.75}},
	})
	a.PushContext(input.InputContext{
		Name:     "gameplay",
		Priority: 1,
		Bindings: map[string][]input.Input{
			"jump":   {input.Key("space")},
			"crouch": {input.Key("c")},
		},
	})
	a.PushContext(input.InputContext{
		Name:     "menu",
		Priority: 10,
		Bindings: map[string][]input.Input{
			"confirm": {input.Key("enter")},
		},
	})
	a.SetContextEnabled("menu", false)
	a.BindVectorSpec("move", input.VectorSpec{
		Left: "left", Right: "right", Up: "up", Down: "down",
		Stick:     input.GamepadStickLeft,
		Modifiers: []input.Modifier{{Kind: input.ModifierNegate}},
	})

	// Rebind jump in gameplay context and explicitly unbind crouch in gameplay context.
	if !a.BindInContext("gameplay", "jump", input.Key("w")) {
		t.Fatal("BindInContext returned false")
	}
	if !a.UnbindInContext("gameplay", "crouch") {
		t.Fatal("UnbindInContext returned false")
	}
	if err := a.Save(store, "controls.v1"); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Load (merge) onto a fresh Actions with default contexts (plus a new default action "dodge" in gameplay).
	b := input.NewActions()
	b.PushContext(input.InputContext{
		Name:     "gameplay",
		Priority: 1,
		Bindings: map[string][]input.Input{
			"jump":   {input.Key("space")},
			"crouch": {input.Key("c")},
			"dodge":  {input.Key("shift")},
		},
	})
	b.PushContext(input.InputContext{
		Name:     "menu",
		Priority: 10,
		Bindings: map[string][]input.Input{
			"confirm": {input.Key("enter")},
		},
	})
	// Runtime menu is enabled; merge should preserve existing context enabled state while applying saved bindings.
	found, err := b.Load(store, "controls.v1")
	if !found || err != nil {
		t.Fatalf("Load = (%v, %v), want (true, nil)", found, err)
	}
	if got := b.ContextBindings("gameplay", "jump"); !reflect.DeepEqual(got, []input.Input{input.Key("w")}) {
		t.Fatalf("rebound jump = %+v, want [Key(w)]", got)
	}
	if got := b.ContextBindings("gameplay", "crouch"); got != nil {
		t.Fatalf("explicitly unbound crouch = %+v, want nil", got)
	}
	if got := b.ContextBindings("gameplay", "dodge"); !reflect.DeepEqual(got, []input.Input{input.Key("shift")}) {
		t.Fatalf("new default dodge = %+v, want [Key(shift)]", got)
	}
	if got := b.ActionBindings("charge"); len(got) != 1 || got[0].Trigger == nil || got[0].Trigger.TimeMillis != 400 || len(got[0].Modifiers) != 1 {
		t.Fatalf("loaded charge bindings = %+v", got)
	}
	if vs, ok := b.VectorSpec("move"); !ok || vs.Stick != input.GamepadStickLeft || len(vs.Modifiers) != 1 {
		t.Fatalf("loaded vector = %+v, %v", vs, ok)
	}

	// LoadReplace restores exact saved enabled flags and drops defaults absent from save.
	c := input.NewActions()
	found, err = c.LoadReplace(store, "controls.v1")
	if !found || err != nil {
		t.Fatalf("LoadReplace = (%v, %v)", found, err)
	}
	if got := c.Contexts(); !slices.Equal(got, []string{"gameplay"}) {
		t.Fatalf("LoadReplace enabled contexts = %v, want [gameplay]", got)
	}
	if got := c.AllContexts(); !slices.Equal(got, []string{"menu", "gameplay"}) {
		t.Fatalf("LoadReplace all contexts = %v, want [menu gameplay]", got)
	}

	// Corrupt trigger in storage returns a *loaderr.Error without mutating state.
	_ = store.SetItem("bad.v1", `{"version":1,"actions":{"x":[{"kind":"key","key":"a","trigger":{"kind":"repeat"}}]}}`)
	if ok, err := c.Load(store, "bad.v1"); ok || err == nil {
		t.Fatalf("corrupt Load = (%v, %v), want error", ok, err)
	} else if _, isLE := loaderr.As(err); !isLE {
		t.Fatalf("corrupt Load error is not *loaderr.Error: %T %v", err, err)
	}
}

func TestPlayerContextsVectorAndPhaseIsolation(t *testing.T) {
	players := input.NewPlayers(2)
	p0, p1 := players.Player(0), players.Player(1)
	players.AssignKeyboard(0)
	p0.PushContext(input.InputContext{
		Name:     "play",
		Priority: 1,
		ActionBindings: map[string][]input.ActionBinding{
			"hold": {{Input: input.Key("e"), Trigger: &input.TriggerSpec{Kind: input.TriggerHold, TimeMillis: 50}}},
		},
	})
	p0.Actions().Bind("left", input.Key("a"))
	p0.Actions().Bind("right", input.Key("d"))
	p0.Actions().Bind("up", input.Key("w"))
	p0.Actions().Bind("down", input.Key("s"))
	p0.Actions().BindVectorSpec("move", input.VectorSpec{Left: "left", Right: "right", Up: "up", Down: "down"})

	players.OnKeyDown(keyEv("e", "KeyE"))
	players.OnKeyDown(keyEv("d", "KeyD"))
	players.OnKeyDown(keyEv("s", "KeyS"))
	players.Step()

	if p0.Phase("hold") != input.PhaseStarted || p1.Phase("hold") != input.PhaseNone {
		t.Fatalf("phases: p0=%v p1=%v", p0.Phase("hold"), p1.Phase("hold"))
	}
	if v0, v1 := p0.Vector("move"), p1.Vector("move"); !(v0.X > 0) || v1.X != 0 {
		t.Fatalf("vectors: p0=%+v p1=%+v", v0, v1)
	}
	if !slices.Equal(p0.Contexts(), []string{"play"}) || len(p1.Contexts()) != 0 {
		t.Fatalf("contexts: p0=%v p1=%v", p0.Contexts(), p1.Contexts())
	}
	if !p0.SetContextEnabled("play", false) || !p0.PopContext("play") {
		t.Fatal("SetContextEnabled / PopContext on player failed")
	}
}

func TestStepZeroAllocsWithContextsTriggersAndVectors(t *testing.T) {
	a := input.NewActions()
	a.SetStepRate(60)
	a.Bind("shift", input.Key("shift"))
	a.Bind("left", input.Key("a"))
	a.Bind("right", input.Key("d"))
	a.Bind("up", input.Key("w"))
	a.Bind("down", input.Key("s"))
	a.PushContext(input.InputContext{
		Name:     "play",
		Priority: 1,
		ActionBindings: map[string][]input.ActionBinding{
			"hold":      {{Input: input.Key("e"), Trigger: &input.TriggerSpec{Kind: input.TriggerHold, TimeMillis: 100}}},
			"tap":       {{Input: input.Key("f"), Trigger: &input.TriggerSpec{Kind: input.TriggerTap, TimeMillis: 100}}},
			"doubleTap": {{Input: input.Key("g"), Trigger: &input.TriggerSpec{Kind: input.TriggerDoubleTap, TimeMillis: 100, IntervalMillis: 200}}},
			"chord":     {{Input: input.Key("h"), Trigger: &input.TriggerSpec{Kind: input.TriggerChord, With: "shift"}}},
			"repeat":    {{Input: input.Key("r"), Trigger: &input.TriggerSpec{Kind: input.TriggerRepeat, IntervalMillis: 100}}},
		},
	})
	a.BindVectorSpec("move", input.VectorSpec{Left: "left", Right: "right", Up: "up", Down: "down", Stick: input.GamepadStickLeft})
	a.OnKeyDown(keyEv("e", "KeyE"))
	a.OnKeyDown(keyEv("r", "KeyR"))
	a.OnKeyDown(keyEv("d", "KeyD"))
	a.OnKeyDown(keyEv("s", "KeyS"))
	// Warm up maps on first step.
	a.Step()

	allocs := testing.AllocsPerRun(50, func() {
		a.Step()
		_ = a.Phase("hold")
		_ = a.Pressed("repeat")
		_ = a.Vector("move")
	})
	if !(allocs <= 0) {
		t.Fatalf("steady-state Step() + Phase + Vector allocated %v times per run, want 0", allocs)
	}
}

func TestTriggerRepeatHugeDurationDoesNotOverflow(t *testing.T) {
	a := input.NewActions()
	a.SetStepRate(60)
	a.BindAction("hugeDelay", input.ActionBinding{
		Input:   input.Key("a"),
		Trigger: &input.TriggerSpec{Kind: input.TriggerRepeat, TimeMillis: math.MaxInt, IntervalMillis: 100},
	})
	a.BindAction("hugeInterval", input.ActionBinding{
		Input:   input.Key("b"),
		Trigger: &input.TriggerSpec{Kind: input.TriggerRepeat, IntervalMillis: math.MaxInt},
	})
	a.OnKeyDown(keyEv("a", "KeyA"))
	a.OnKeyDown(keyEv("b", "KeyB"))
	a.Step() // step 1: initial pulse
	if !a.Pressed("hugeDelay") || !a.Pressed("hugeInterval") {
		t.Fatalf("step 1: hugeDelay=%v hugeInterval=%v, want true/true", a.Pressed("hugeDelay"), a.Pressed("hugeInterval"))
	}
	for step := 2; step <= 10; step++ {
		a.Step()
		if a.Pressed("hugeDelay") || a.Phase("hugeDelay") != input.PhaseOngoing {
			t.Fatalf("step %d: hugeDelay pressed=%v phase=%v, want false/ongoing", step, a.Pressed("hugeDelay"), a.Phase("hugeDelay"))
		}
		if a.Pressed("hugeInterval") || a.Phase("hugeInterval") != input.PhaseOngoing {
			t.Fatalf("step %d: hugeInterval pressed=%v phase=%v, want false/ongoing", step, a.Pressed("hugeInterval"), a.Phase("hugeInterval"))
		}
	}
}

func TestVectorSpecStickSnapshotsOnStep(t *testing.T) {
	a := input.NewActions()
	a.BindVectorSpec("move", input.VectorSpec{Stick: input.GamepadStickLeft})
	var pad gamepad.Pad
	pad.ID = 1
	pad.Axes[gamepad.AxisLeftX] = 1
	// Before Step(), stick vector must remain zero.
	a.OnGamepads([]gamepad.Pad{pad})
	if v := a.Vector("move"); v != (math2d.Vec2{}) {
		t.Fatalf("Vector before Step() = %+v, want {0 0}", v)
	}
	a.Step()
	if v := a.Vector("move"); !(math.Abs(float64(v.X)-1) <= 1e-5) || v.Y != 0 {
		t.Fatalf("Vector after Step() = %+v, want {1 0}", v)
	}
	// Mid-step OnGamepads update must not mutate current step's snapshot.
	a.OnGamepads(nil)
	if v := a.Vector("move"); !(math.Abs(float64(v.X)-1) <= 1e-5) || v.Y != 0 {
		t.Fatalf("Vector mid-step after OnGamepads(nil) = %+v, want {1 0}", v)
	}
	a.Step()
	if v := a.Vector("move"); v != (math2d.Vec2{}) {
		t.Fatalf("Vector next Step() = %+v, want {0 0}", v)
	}
}

func TestTriggerChordWithUnboundInjectedTarget(t *testing.T) {
	a := input.NewActions()
	a.SetStepRate(60)
	a.BindAction("heavy", input.ActionBinding{
		Input:   input.Key("f"),
		Trigger: &input.TriggerSpec{Kind: input.TriggerChord, With: "mod"},
	})
	a.Press("mod")
	a.OnKeyDown(keyEv("f", "KeyF"))
	a.Step()
	if !a.Pressed("heavy") || a.Phase("heavy") != input.PhaseTriggered {
		t.Fatalf("chord with unbound Press(mod): pressed=%v phase=%v, want true/triggered", a.Pressed("heavy"), a.Phase("heavy"))
	}
	a.Release("mod")
	a.Step()
	if a.Pressed("heavy") || a.Phase("heavy") != input.PhaseCompleted {
		t.Fatalf("chord after Release(mod): pressed=%v phase=%v, want false/completed", a.Pressed("heavy"), a.Phase("heavy"))
	}
}
