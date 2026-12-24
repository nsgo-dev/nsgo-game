package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
)

// The moves the tests give a mover: one air jump and a dash, as data/abilities.yaml's two abilities enable together.
var testMoves = moves{AirJumps: 1, AirJumpSpeed: 270, DashSpeed: 340, DashTime: duration(180 * time.Millisecond), DashCooldown: duration(450 * time.Millisecond)}

// arena is a 30 by 12 tile box with a floor at row 10 and a wall at column 20, for the mover's tests.
func arena(t *testing.T, mv moves) (*mover, *physics.Grid) {
	t.Helper()
	g := physics.NewGrid(30, 12, 16, 16)
	g.FillRect(0, 10, 30, 2, physics.TileSolid)
	g.FillRect(20, 0, 1, 10, physics.TileSolid)
	body := physics.NewBoxBody(48, 160-playerH, playerW, playerH)
	ctrl, err := platformer.NewController(physics.NewCharacterBody(body), mustLoadData().player)
	if err != nil {
		t.Fatal(err)
	}
	m := newMover(ctrl)
	m.setMoves(mv)
	// One step to settle on the floor.
	m.step(moveInput{}, g, frame, nil)
	return m, g
}

func steps(m *mover, g *physics.Grid, in moveInput, n int) {
	for range n {
		m.step(in, g, frame, nil)
	}
}

func TestAirJumpOnlyWithTheAbility(t *testing.T) {
	for _, c := range []struct {
		name string
		mv   moves
		want bool
	}{{"without", moves{}, false}, {"with", testMoves, true}} {
		t.Run(c.name, func(t *testing.T) {
			m, g := arena(t, c.mv)
			jump := moveInput{Input: platformer.Input{JumpPressed: true, JumpHeld: true}}
			hold := moveInput{Input: platformer.Input{JumpHeld: true}}
			if r := m.step(jump, g, frame, nil); r.Jump != platformer.JumpGround {
				t.Fatalf("the first press did %+v, want a ground jump", r)
			}
			steps(m, g, hold, 20)
			r := m.step(jump, g, frame, nil)
			if r.AirJump != c.want {
				t.Fatalf("a press in the air did %+v, want an air jump %v", r, c.want)
			}
			if c.want && m.ctrl.Body.Body.VY != -c.mv.AirJumpSpeed {
				t.Errorf("VY after the air jump = %v, want %v", m.ctrl.Body.Body.VY, -c.mv.AirJumpSpeed)
			}
			// The single air jump is spent: another press in the air does nothing.
			steps(m, g, hold, 5)
			if r := m.step(jump, g, frame, nil); r.AirJump || r.Jump != platformer.JumpNone {
				t.Errorf("a second press in the air did %+v", r)
			}
		})
	}
}

func TestAirJumpsComeBackOnLandingAndOnAWall(t *testing.T) {
	m, g := arena(t, testMoves)
	jump := moveInput{Input: platformer.Input{JumpPressed: true, JumpHeld: true}}
	m.step(jump, g, frame, nil)
	steps(m, g, moveInput{}, 15)
	m.step(jump, g, frame, nil)
	if m.airJumpsLeft != 0 {
		t.Fatalf("%d air jumps left after using one", m.airJumpsLeft)
	}
	steps(m, g, moveInput{}, 120)
	if !m.ctrl.Body.Grounded || m.airJumpsLeft != 1 {
		t.Fatalf("after landing: grounded %v, %d air jumps, want 1", m.ctrl.Body.Grounded, m.airJumpsLeft)
	}

	// Jump toward the wall, spend the air jump and touch the wall: it comes back.
	m.ctrl.Body.Body.Shape = physics.BoxShape(physics.Box{X: 250, Y: 160 - playerH, W: playerW, H: playerH})
	m.reset()
	steps(m, g, moveInput{}, 2)
	right := moveInput{Input: platformer.Input{Move: 1}}
	m.step(moveInput{Input: platformer.Input{Move: 1, JumpPressed: true, JumpHeld: true}}, g, frame, nil)
	m.step(moveInput{Input: platformer.Input{Move: 1, JumpPressed: true, JumpHeld: true}}, g, frame, nil)
	if m.airJumpsLeft != 0 {
		t.Fatalf("%d air jumps left after the air jump", m.airJumpsLeft)
	}
	for range 30 {
		m.step(right, g, frame, nil)
		if m.ctrl.Body.Body.OnRightWall && !m.ctrl.Body.Grounded {
			break
		}
	}
	m.step(right, g, frame, nil)
	if m.airJumpsLeft != 1 {
		t.Errorf("%d air jumps after touching the wall in the air, want 1", m.airJumpsLeft)
	}
}

func TestDash(t *testing.T) {
	m, g := arena(t, testMoves)
	x0 := m.ctrl.Body.Body.Bounds().X
	dash := moveInput{DashPressed: true}
	if r := m.step(dash, g, frame, nil); !r.DashStarted || !r.Dashing {
		t.Fatalf("a dash press did %+v", r)
	}
	n := 1
	for m.dashing() {
		m.step(moveInput{}, g, frame, nil)
		n++
	}
	if want := int(time.Duration(testMoves.DashTime) / frame); n < want || n > want+1 {
		t.Errorf("the dash lasted %d steps, want about %d", n, want)
	}
	if got, want := m.ctrl.Body.Body.Bounds().X-x0, float32(testMoves.DashSpeed)*float32(time.Duration(testMoves.DashTime).Seconds()); !(got >= want*0.9) || !(got <= want*1.1) {
		t.Errorf("the dash covered %v points, want about %v", got, want)
	}

	// The cooldown keeps the next press from dashing until it has passed since the last dash started.
	if r := m.step(dash, g, frame, nil); r.DashStarted {
		t.Error("a press during the cooldown dashed")
	}
	steps(m, g, moveInput{}, int(time.Duration(testMoves.DashCooldown)/frame))
	if r := m.step(dash, g, frame, nil); !r.DashStarted {
		t.Error("a press after the cooldown did not dash")
	}
}

func TestDashStopsAtAWallAndCallsSweep(t *testing.T) {
	m, g := arena(t, testMoves)
	m.ctrl.Body.Body.Shape = physics.BoxShape(physics.Box{X: 290, Y: 160 - playerH, W: playerW, H: playerH})
	m.reset()
	swept := 0
	m.step(moveInput{DashPressed: true}, g, frame, func(box physics.Box) {
		swept++
		if !(box.Right() > m.ctrl.Body.Body.Bounds().Right()) {
			t.Errorf("the swept box %+v does not reach ahead of the body", box)
		}
	})
	for range 3 {
		m.step(moveInput{}, g, frame, nil)
	}
	if m.dashing() {
		t.Error("the dash went on into the wall")
	}
	if swept != 1 {
		t.Errorf("sweep called %d times on the dash's first step, want 1", swept)
	}
	if b := m.ctrl.Body.Body.Bounds(); !(b.Right() <= 320) {
		t.Errorf("the dash went through the wall to %+v", b)
	}
}

func TestOneAirDashUntilLanding(t *testing.T) {
	m, g := arena(t, moves{DashSpeed: 300, DashTime: duration(100 * time.Millisecond)})
	m.step(moveInput{Input: platformer.Input{JumpPressed: true, JumpHeld: true}}, g, frame, nil)
	steps(m, g, moveInput{Input: platformer.Input{JumpHeld: true}}, 3)
	if r := m.step(moveInput{DashPressed: true}, g, frame, nil); !r.DashStarted {
		t.Fatal("no dash in the air")
	}
	for m.dashing() {
		m.step(moveInput{}, g, frame, nil)
	}
	if m.ctrl.Body.Grounded {
		t.Fatal("landed during the test's air dash; raise the jump")
	}
	if r := m.step(moveInput{DashPressed: true}, g, frame, nil); r.DashStarted {
		t.Error("a second air dash before landing")
	}
}

// TestNoMovesBehavesAsTheController checks that a mover with no moves moves the body exactly as the bare controller does, so the template's movement is platformer2d's until an ability is found.
func TestNoMovesBehavesAsTheController(t *testing.T) {
	m, g := arena(t, moves{})
	body := physics.NewBoxBody(48, 160-playerH, playerW, playerH)
	ctrl, err := platformer.NewController(physics.NewCharacterBody(body), mustLoadData().player)
	if err != nil {
		t.Fatal(err)
	}
	ctrl.Step(platformer.Input{}, g, nil, nil, frame)
	for i := range 240 {
		in := platformer.Input{Move: float32(i/40%3) - 1, JumpPressed: i%50 == 0, JumpHeld: i%50 < 12}
		m.step(moveInput{Input: in, DashPressed: i%33 == 0}, g, frame, nil)
		ctrl.Step(in, g, nil, nil, frame)
		if a, b := m.ctrl.Body.Body.Bounds(), body.Bounds(); a != b {
			t.Fatalf("step %d: the mover's body is at %+v, the controller's at %+v", i, a, b)
		}
	}
}
