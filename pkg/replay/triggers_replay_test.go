package replay_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo/core"
)

type triggerStepSnap struct {
	pressed      [6]bool
	justPressed  [6]bool
	justReleased [6]bool
	moveX        float64
	moveY        float64
}

func captureTriggerSnap(src replay.ActionSource, names [6]string) triggerStepSnap {
	var snap triggerStepSnap
	for i, name := range names {
		snap.pressed[i] = src.Pressed(name)
		snap.justPressed[i] = src.JustPressed(name)
		snap.justReleased[i] = src.JustReleased(name)
	}
	snap.moveX = src.Axis("move_x")
	snap.moveY = src.Axis("move_y")
	return snap
}

func normalizedFromAxes(x, y float64) math2d.Vec2 {
	if l := math.Hypot(x, y); l > 1 {
		x /= l
		y /= l
	}
	return math2d.Vec2{X: float32(x), Y: float32(y)}
}

func TestReplayReproducesTriggersContextsAndVectorsIdentically(t *testing.T) {
	actionNames := [6]string{"hold", "tap", "doubleTap", "chord", "repeat", "confirm"}

	buildActions := func() *input.Actions {
		a := input.NewActions()
		a.SetStepRate(60)
		a.Bind("shift", input.Key("shift"))
		a.Bind("left", input.Key("a"))
		a.Bind("right", input.Key("d"))
		a.Bind("up", input.Key("w"))
		a.Bind("down", input.Key("s"))
		a.BindAxis("move_x", "left", "right")
		a.BindAxis("move_y", "up", "down")
		a.BindVector("move", input.VectorBinding{X: "move_x", Y: "move_y"})
		a.PushContext(input.InputContext{
			Name:     "gameplay",
			Priority: 1,
			ActionBindings: map[string][]input.ActionBinding{
				"hold":      {{Input: input.Key("e"), Trigger: &input.TriggerSpec{Kind: input.TriggerHold, TimeMillis: 100}}},
				"tap":       {{Input: input.Key("space"), Trigger: &input.TriggerSpec{Kind: input.TriggerTap, TimeMillis: 100}}},
				"doubleTap": {{Input: input.Key("f"), Trigger: &input.TriggerSpec{Kind: input.TriggerDoubleTap, TimeMillis: 100, IntervalMillis: 200}}},
				"chord":     {{Input: input.Key("c"), Trigger: &input.TriggerSpec{Kind: input.TriggerChord, With: "shift"}}},
				"repeat":    {{Input: input.Key("r"), Trigger: &input.TriggerSpec{Kind: input.TriggerRepeat, IntervalMillis: 100}}},
			},
		})
		return a
	}

	runScript := func(a *input.Actions, onStep func()) {
		stepN := func(n int) {
			for range n {
				onStep()
			}
		}
		// 1. Diagonal movement + hold trigger (6 steps to fire, hold 2 more, release).
		a.OnKeyDown(core.KeyEvent{Key: "d", Code: "KeyD"})
		a.OnKeyDown(core.KeyEvent{Key: "s", Code: "KeyS"})
		a.OnKeyDown(core.KeyEvent{Key: "e", Code: "KeyE"})
		stepN(8)
		a.OnKeyUp(core.KeyEvent{Key: "e", Code: "KeyE"})
		a.OnKeyUp(core.KeyEvent{Key: "d", Code: "KeyD"})
		a.OnKeyUp(core.KeyEvent{Key: "s", Code: "KeyS"})
		stepN(2)

		// 2. Tap trigger (2 steps down, then up).
		a.OnKeyDown(core.KeyEvent{Key: "space", Code: "Space"})
		stepN(2)
		a.OnKeyUp(core.KeyEvent{Key: "space", Code: "Space"})
		stepN(2)

		// 3. Double tap trigger.
		a.OnKeyDown(core.KeyEvent{Key: "f", Code: "KeyF"})
		stepN(1)
		a.OnKeyUp(core.KeyEvent{Key: "f", Code: "KeyF"})
		stepN(3)
		a.OnKeyDown(core.KeyEvent{Key: "f", Code: "KeyF"})
		stepN(1)
		a.OnKeyUp(core.KeyEvent{Key: "f", Code: "KeyF"})
		stepN(2)

		// 4. Chord trigger (shift + c).
		a.OnKeyDown(core.KeyEvent{Key: "shift", Code: "ShiftLeft"})
		a.OnKeyDown(core.KeyEvent{Key: "c", Code: "KeyC"})
		stepN(3)
		a.OnKeyUp(core.KeyEvent{Key: "c", Code: "KeyC"})
		a.OnKeyUp(core.KeyEvent{Key: "shift", Code: "ShiftLeft"})
		stepN(2)

		// 5. Repeat trigger (fires at 0, 6, 12).
		a.OnKeyDown(core.KeyEvent{Key: "r", Code: "KeyR"})
		stepN(15)
		a.OnKeyUp(core.KeyEvent{Key: "r", Code: "KeyR"})
		stepN(2)

		// 6. Push high-priority menu context consuming space; confirm fires instead of tap.
		a.PushContext(input.InputContext{
			Name:     "menu",
			Priority: 10,
			Bindings: map[string][]input.Input{"confirm": {input.Key("space")}},
		})
		a.OnKeyDown(core.KeyEvent{Key: "space", Code: "Space"})
		stepN(2)
		a.OnKeyUp(core.KeyEvent{Key: "space", Code: "Space"})
		a.PopContext("menu")
		stepN(2)
	}

	// Run 1: record live play.
	liveActions := buildActions()
	rec := replay.NewRecorder(liveActions, 99, 60, actionNames[:], []string{"move_x", "move_y"})
	var liveSnaps []triggerStepSnap
	var liveVectors []math2d.Vec2
	var livePhases [][6]input.ActionPhase
	runScript(liveActions, func() {
		rec.Step()
		liveSnaps = append(liveSnaps, captureTriggerSnap(rec, actionNames))
		liveVectors = append(liveVectors, liveActions.Vector("move"))
		var ph [6]input.ActionPhase
		for i, name := range actionNames {
			ph[i] = liveActions.Phase(name)
		}
		livePhases = append(livePhases, ph)
	})

	// Run 2: second independent Actions instance produces bit-identical phases, snaps and vectors.
	rerunActions := buildActions()
	stepIdx := 0
	runScript(rerunActions, func() {
		rerunActions.Step()
		gotSnap := captureTriggerSnap(rerunActions, actionNames)
		if gotSnap != liveSnaps[stepIdx] {
			t.Fatalf("rerun step %d snap mismatch:\ngot  %+v\nwant %+v", stepIdx, gotSnap, liveSnaps[stepIdx])
		}
		if gotVec := rerunActions.Vector("move"); gotVec != liveVectors[stepIdx] {
			t.Fatalf("rerun step %d vector mismatch: got %+v want %+v", stepIdx, gotVec, liveVectors[stepIdx])
		}
		for i, name := range actionNames {
			if got := rerunActions.Phase(name); got != livePhases[stepIdx][i] {
				t.Fatalf("rerun step %d action %q phase = %v, want %v", stepIdx, name, got, livePhases[stepIdx][i])
			}
		}
		stepIdx++
	})

	// Round-trip recording through YAML and replay via replay.Player.
	raw, err := rec.Recording().Encode()
	if err != nil {
		t.Fatalf("replay.Encode: %v", err)
	}
	decoded, err := replay.Decode(raw)
	if err != nil {
		t.Fatalf("replay.Decode: %v", err)
	}
	player := replay.NewPlayer(decoded)
	if player.TotalSteps() != len(liveSnaps) {
		t.Fatalf("TotalSteps = %d, want %d", player.TotalSteps(), len(liveSnaps))
	}

	var fired [6]int
	for step, want := range liveSnaps {
		player.Step()
		got := captureTriggerSnap(player, actionNames)
		if got != want {
			t.Fatalf("replay step %d mismatch:\ngot  %+v\nwant %+v", step, got, want)
		}
		if gotVec := normalizedFromAxes(got.moveX, got.moveY); gotVec != liveVectors[step] {
			t.Fatalf("replay step %d vector = %+v, want %+v", step, gotVec, liveVectors[step])
		}
		for i := range actionNames {
			if got.justPressed[i] {
				fired[i]++
			}
		}
	}
	// Verify every trigger kind + menu confirm actually fired during the recording!
	if fired[0] < 1 || fired[1] < 1 || fired[2] < 1 || fired[3] < 1 || fired[4] < 3 || fired[5] < 1 {
		t.Fatalf("expected all 5 triggers + confirm to fire (repeat >= 3), got counts %v", fired)
	}
}
