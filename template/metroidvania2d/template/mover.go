package main

import (
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
)

// moveInput is one fixed step's input: the controller's, and whether the dash button went down.
type moveInput struct {
	platformer.Input
	// DashPressed reports that the dash button went down during this step.
	DashPressed bool
}

// moveResult reports what one mover step did.
type moveResult struct {
	// Jump is the ground jump the controller started, if any.
	Jump platformer.JumpKind
	// AirJump reports that the step started an air jump.
	AirJump bool
	// DashStarted reports that the step started a dash; Dashing that the step was part of one.
	DashStarted, Dashing bool
}

// mover adds the moves abilities enable, air jumps and a dash, to a platformer.Controller, which has neither. Air jumps and the air dash come back on landing and on touching a wall. A dash moves the body straight along the way the player faces, without gravity or the controller, until its time runs out or it hits a wall.
//
// The controller's own Config has no fields for these, so the template keeps them here.
type mover struct {
	ctrl  *platformer.Controller
	moves moves

	// facing is -1 after the player last moved left and 1 after they moved right.
	facing int
	// airJumpsLeft is how many air jumps the player has before landing or touching a wall again.
	airJumpsLeft int
	// airRising reports that the body rises from an air jump whose height letting go of jump may still cut.
	airRising bool
	// airDashed reports that the player dashed since they last stood on the ground or touched a wall.
	airDashed bool
	// dashDir is the direction of the dash in progress, and dashLeft how long it has left.
	dashDir  int
	dashLeft time.Duration
	// cooldown is how long before the next dash may start.
	cooldown time.Duration
}

// moverState is everything a mover keeps between steps, for the determinism tests.
type moverState struct {
	Facing, AirJumpsLeft, DashDir int
	AirRising, AirDashed          bool
	DashLeft, Cooldown            time.Duration
}

// newMover returns a mover driving ctrl, facing right with no moves.
func newMover(ctrl *platformer.Controller) *mover {
	return &mover{ctrl: ctrl, facing: 1}
}

// setMoves changes the moves the mover may use, such as after an ability is found. Air jumps refill at once.
func (m *mover) setMoves(mv moves) {
	m.moves = mv
	m.airJumpsLeft = mv.AirJumps
}

// reset forgets the dash, the air jumps used and the controller's timers, such as after the player is placed somewhere new.
func (m *mover) reset() {
	m.ctrl.Reset()
	m.airJumpsLeft = m.moves.AirJumps
	m.airRising, m.airDashed = false, false
	m.dashDir, m.dashLeft, m.cooldown = 0, 0, 0
}

// dashing reports whether a dash is in progress.
func (m *mover) dashing() bool { return m.dashLeft > 0 }

// state returns the mover's state.
func (m *mover) state() moverState {
	return moverState{
		Facing: m.facing, AirJumpsLeft: m.airJumpsLeft, DashDir: m.dashDir,
		AirRising: m.airRising, AirDashed: m.airDashed,
		DashLeft: m.dashLeft, Cooldown: m.cooldown,
	}
}

// step runs one fixed step of dt with in, moving the body against grid. During a dash, sweep is called before the body moves with the box it is about to cross, so the world can break what the dash hits.
func (m *mover) step(in moveInput, grid physics.TileGrid, dt time.Duration, sweep func(physics.Box)) moveResult {
	body := m.ctrl.Body
	b := body.Body
	var res moveResult
	switch {
	case in.Move < -0.1:
		m.facing = -1
	case in.Move > 0.1:
		m.facing = 1
	}
	m.cooldown = max(m.cooldown-dt, 0)

	// Contacts from the previous step give the air moves back.
	grounded := body.Grounded
	if grounded || b.OnLeftWall || b.OnRightWall {
		m.airJumpsLeft = m.moves.AirJumps
		m.airDashed = false
	}

	if in.DashPressed && !m.dashing() && m.moves.DashSpeed > 0 && m.cooldown == 0 && (grounded || !m.airDashed) {
		m.dashDir = m.facing
		m.dashLeft = time.Duration(m.moves.DashTime)
		m.cooldown = time.Duration(m.moves.DashCooldown)
		m.airDashed = !grounded
		m.airRising = false
		// A jump buffered before the dash would fire when it ends; the dash replaces it.
		m.ctrl.Reset()
		res.DashStarted = true
	}
	if m.dashing() {
		res.Dashing = true
		b.VX = float32(m.dashDir) * m.moves.DashSpeed
		b.VY = 0
		if sweep != nil {
			box := b.Bounds()
			reach := m.moves.DashSpeed*float32(dt.Seconds()) + 1
			if m.dashDir < 0 {
				box.X -= reach
			}
			box.W += reach
			sweep(box)
		}
		mr := body.Move(grid, nil, nil, dt)
		m.dashLeft = max(m.dashLeft-dt, 0)
		if (m.dashDir < 0 && mr.OnLeftWall) || (m.dashDir > 0 && mr.OnRightWall) {
			m.dashLeft = 0
		}
		if !m.dashing() {
			// Leave the dash at running speed rather than stopping dead.
			b.VX = float32(m.dashDir) * m.ctrl.Config().RunSpeed
		}
		return res
	}

	// Letting go of jump cuts an air jump short, as the controller cuts a ground jump.
	if m.airRising {
		cfg := m.ctrl.Config()
		switch {
		case b.VY >= 0:
			m.airRising = false
		case !in.JumpHeld:
			if -b.VY > cfg.JumpCutMinSpeed {
				b.VY *= cfg.JumpCut
			}
			m.airRising = false
		}
	}

	r := m.ctrl.Step(in.Input, grid, nil, nil, dt)
	res.Jump = r.Jump
	if r.Jump != platformer.JumpNone {
		m.airRising = false
		return res
	}
	// A press the controller could not use, in the air with no coyote time left, is an air jump when one is left. Resetting the controller makes its jump buffer forget the press, so it does not also jump on landing; the reset also drops its coyote time, which is already over in the air, and its wall-jump window, which matters only with wall jumps, which data/player.yaml turns off.
	if in.JumpPressed && !body.Grounded && m.airJumpsLeft > 0 {
		m.airJumpsLeft--
		m.ctrl.Reset()
		b.VY = -m.moves.AirJumpSpeed
		m.airRising = true
		res.AirJump = true
	}
	return res
}
