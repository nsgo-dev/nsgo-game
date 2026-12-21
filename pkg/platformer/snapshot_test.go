package platformer_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"go.yaml.in/yaml/v3"
)

func TestControllerSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := platformer.DefaultConfig()
	floor := &physics.Body{Shape: physics.BoxShape(physics.Box{X: 0, Y: 64, W: 200, H: 16})}
	world := &physics.World{}
	world.Add(floor)

	makeCtrl := func() (*physics.CharacterBody, *platformer.Controller) {
		b := &physics.Body{Shape: physics.BoxShape(physics.Box{X: 16, Y: 48, W: 12, H: 16})}
		cb := physics.NewCharacterBody(b)
		ctl, err := platformer.NewController(cb, cfg)
		if err != nil {
			t.Fatalf("NewController: %v", err)
		}
		return cb, ctl
	}

	cbA, ctlA := makeCtrl()
	dt := time.Second / 60

	// Land, run, jump, and release mid-jump so timers and jumping state are active.
	for i := range 20 {
		in := platformer.Input{Move: 1}
		if i == 5 {
			in.JumpPressed = true
			in.JumpHeld = true
		} else if i > 5 && i < 12 {
			in.JumpHeld = true
		}
		ctlA.StepWorld(in, world, nil, nil, dt)
	}

	snap := ctlA.Snapshot()
	rawYAML, err := yaml.Marshal(snap)
	if err != nil {
		t.Fatalf("yaml.Marshal: %v", err)
	}
	var fromYAML platformer.ControllerSnapshot
	if err := yaml.Unmarshal(rawYAML, &fromYAML); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	rawJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var fromJSON platformer.ControllerSnapshot
	if err := json.Unmarshal(rawJSON, &fromJSON); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if fromYAML != snap || fromJSON != snap {
		t.Fatalf("round-trip mismatch:\norig=%+v\nyaml=%+v\njson=%+v", snap, fromYAML, fromJSON)
	}

	cbB, ctlB := makeCtrl()
	cbB.Body.Shape = cbA.Body.Shape
	cbB.Body.VX, cbB.Body.VY = cbA.Body.VX, cbA.Body.VY
	cbB.Body.Grounded, cbB.Body.OnCeiling, cbB.Body.OnLeftWall, cbB.Body.OnRightWall = cbA.Body.Grounded, cbA.Body.OnCeiling, cbA.Body.OnLeftWall, cbA.Body.OnRightWall
	cbB.Grounded = cbA.Grounded
	if err := ctlB.Restore(fromYAML); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	for i := range 30 {
		in := platformer.Input{Move: 0.5, JumpHeld: i < 5}
		rA := ctlA.StepWorld(in, world, nil, nil, dt)
		rB := ctlB.StepWorld(in, world, nil, nil, dt)
		if rA.Jump != rB.Jump || rA.JumpCut != rB.JumpCut || cbA.Body.Shape != cbB.Body.Shape || cbA.Body.VX != cbB.Body.VX || cbA.Body.VY != cbB.Body.VY {
			t.Fatalf("step %d diverged:\nA=%+v body=%+v\nB=%+v body=%+v", i, rA, cbA.Body, rB, cbB.Body)
		}
	}
}

func TestControllerSnapshotRestoreValidation(t *testing.T) {
	b := &physics.Body{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 12, H: 16})}
	ctl, err := platformer.NewController(physics.NewCharacterBody(b), platformer.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if err := (*platformer.Controller)(nil).Restore(platformer.ControllerSnapshot{Version: 1}); err == nil {
		t.Error("expected error restoring nil controller")
	}
	before := ctl.Snapshot()
	bad := []platformer.ControllerSnapshot{
		{Version: 2},
		{Version: 1, Coyote: platformer.WindowSnapshot{Age: -time.Millisecond}},
		{Version: 1, Buffer: platformer.WindowSnapshot{Steps: -1}},
		{Version: 1, WallSide: 2},
		{Version: 1, LeftVY: float32(math.NaN())},
		{Version: 1, LeftVY: float32(math.Inf(1))},
		{Version: 1, Facing: 2},
		{Version: 1, Facing: -2},
		{Version: 1, AirJumpsLeft: -1},
		{Version: 1, AirJumpsLeft: 1},
		{Version: 1, Dash: platformer.WindowSnapshot{Age: -time.Millisecond}},
		{Version: 1, Dash: platformer.WindowSnapshot{Steps: -1}},
		{Version: 1, DashCooldown: platformer.WindowSnapshot{Age: -time.Millisecond}},
		{Version: 1, DashCooldown: platformer.WindowSnapshot{Steps: -1}},
		{Version: 1, DashDir: 2},
		{Version: 1, Dash: platformer.WindowSnapshot{On: true}, DashDir: 0},
		{Version: 1, Dash: platformer.WindowSnapshot{On: true}, DashDir: 1},
		{Version: 1, Dash: platformer.WindowSnapshot{On: false}, DashDir: 1},
	}
	for i, s := range bad {
		if err := ctl.Restore(s); err == nil {
			t.Errorf("case %d: expected error for invalid snapshot %+v", i, s)
		}
		if got := ctl.Snapshot(); got != before {
			t.Errorf("case %d: failed restore mutated state from %+v to %+v", i, before, got)
		}
	}

	// Older v1 snapshots that omit facing restore cleanly facing right.
	if err := ctl.Restore(platformer.ControllerSnapshot{Version: 1}); err != nil {
		t.Fatalf("Restore minimal v1 snapshot: %v", err)
	}
	if got := ctl.Snapshot(); got.Facing != 1 {
		t.Errorf("minimal v1 snapshot restored Facing=%d, want 1", got.Facing)
	}
}

func TestControllerSnapshotAirJumpsAndDashRoundTrip(t *testing.T) {
	cfg := platformer.DefaultConfig()
	cfg.AirJumps = 2
	cfg.AirJumpSpeed = 270
	cfg.DashSpeed = 340
	cfg.DashTime = 180 * time.Millisecond
	cfg.DashCooldown = 450 * time.Millisecond

	floor := &physics.Body{Shape: physics.BoxShape(physics.Box{X: 0, Y: 160, W: 800, H: 16})}
	world := &physics.World{}
	world.Add(floor)

	makeCtrl := func() (*physics.CharacterBody, *platformer.Controller) {
		b := &physics.Body{Shape: physics.BoxShape(physics.Box{X: 40, Y: 144, W: 12, H: 16})}
		cb := physics.NewCharacterBody(b)
		ctl, err := platformer.NewController(cb, cfg)
		if err != nil {
			t.Fatalf("NewController: %v", err)
		}
		return cb, ctl
	}

	dt := time.Second / 60
	cbA, ctlA := makeCtrl()

	// Settle, jump, spend one air jump, then start an air dash left and capture mid-dash.
	ctlA.StepWorld(platformer.Input{}, world, nil, nil, dt)
	if r := ctlA.StepWorld(platformer.Input{Move: 1, JumpPressed: true, JumpHeld: true}, world, nil, nil, dt); r.Jump != platformer.JumpGround {
		t.Fatalf("ground jump: %+v", r)
	}
	for range 4 {
		ctlA.StepWorld(platformer.Input{Move: 1, JumpHeld: true}, world, nil, nil, dt)
	}
	if r := ctlA.StepWorld(platformer.Input{Move: -1, JumpPressed: true, JumpHeld: true}, world, nil, nil, dt); r.Jump != platformer.JumpAir {
		t.Fatalf("air jump: %+v", r)
	}
	ctlA.StepWorld(platformer.Input{Move: -1, JumpHeld: true}, world, nil, nil, dt)
	if r := ctlA.StepWorld(platformer.Input{Move: -1, DashPressed: true}, world, nil, nil, dt); !r.DashStarted || !r.Dashing || r.DashDir != dashLeft {
		t.Fatalf("air dash start: %+v", r)
	}
	for range 3 {
		if r := ctlA.StepWorld(platformer.Input{}, world, nil, nil, dt); !r.Dashing {
			t.Fatalf("expected still dashing: %+v", r)
		}
	}

	snap := ctlA.Snapshot()
	if snap.Facing != -1 || snap.AirJumpsLeft != 1 || !snap.AirDashed || !snap.Dash.On || snap.DashDir != -1 || !snap.DashCooldown.On {
		t.Fatalf("unexpected mid-dash snapshot: %+v", snap)
	}

	rawYAML, err := yaml.Marshal(snap)
	if err != nil {
		t.Fatalf("yaml.Marshal: %v", err)
	}
	var fromYAML platformer.ControllerSnapshot
	if err := yaml.Unmarshal(rawYAML, &fromYAML); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	rawJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var fromJSON platformer.ControllerSnapshot
	if err := json.Unmarshal(rawJSON, &fromJSON); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if fromYAML != snap || fromJSON != snap {
		t.Fatalf("round-trip mismatch:\norig=%+v\nyaml=%+v\njson=%+v", snap, fromYAML, fromJSON)
	}

	cbB, ctlB := makeCtrl()
	cbB.Body.Shape = cbA.Body.Shape
	cbB.Body.VX, cbB.Body.VY = cbA.Body.VX, cbA.Body.VY
	cbB.Body.Grounded, cbB.Body.OnCeiling, cbB.Body.OnLeftWall, cbB.Body.OnRightWall = cbA.Body.Grounded, cbA.Body.OnCeiling, cbA.Body.OnLeftWall, cbA.Body.OnRightWall
	cbB.Grounded = cbA.Grounded
	if err := ctlB.Restore(fromYAML); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	// Continue through dash end, remaining air jump, landing, and cooldown expiry; both controllers must stay identical.
	for i := range 60 {
		in := platformer.Input{
			Move:        1,
			JumpPressed: i == 10 || i == 14,
			JumpHeld:    i >= 10 && i < 16,
			DashPressed: i == 12 || i == 30 || i == 45,
		}
		rA := ctlA.StepWorld(in, world, nil, nil, dt)
		rB := ctlB.StepWorld(in, world, nil, nil, dt)
		if rA.Jump != rB.Jump || rA.JumpCut != rB.JumpCut || rA.DashStarted != rB.DashStarted || rA.Dashing != rB.Dashing || rA.DashDir != rB.DashDir ||
			cbA.Body.Shape != cbB.Body.Shape || cbA.Body.VX != cbB.Body.VX || cbA.Body.VY != cbB.Body.VY ||
			ctlA.Snapshot() != ctlB.Snapshot() {
			t.Fatalf("step %d diverged:\nA=%+v body=%+v snap=%+v\nB=%+v body=%+v snap=%+v", i, rA, cbA.Body, ctlA.Snapshot(), rB, cbB.Body, ctlB.Snapshot())
		}
	}
}
