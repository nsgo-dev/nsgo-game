package platformer

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// WindowSnapshot captures one timing window inside a Controller for deterministic save/restore.
type WindowSnapshot struct {
	Age   time.Duration `yaml:"age,omitempty" json:"age,omitempty"`
	Steps time.Duration `yaml:"steps,omitempty" json:"steps,omitempty"`
	On    bool          `yaml:"on,omitempty" json:"on,omitempty"`
}

func (w window) snapshot() WindowSnapshot {
	return WindowSnapshot{Age: w.age, Steps: w.steps, On: w.on}
}

func (w WindowSnapshot) validate(name string) error {
	if w.Age < 0 {
		return fmt.Errorf("platformer: snapshot %s age is negative (%v)", name, w.Age)
	}
	if w.Steps < 0 {
		return fmt.Errorf("platformer: snapshot %s steps is negative (%v)", name, w.Steps)
	}
	return nil
}

func (w WindowSnapshot) restore() window {
	return window{age: w.Age, steps: w.Steps, on: w.On}
}

// ControllerSnapshot captures all internal timing, jump, air-move and dash state of a Controller as a plain-text YAML/JSON-serializable value for deterministic Snapshot/Restore.
type ControllerSnapshot struct {
	Version      int            `yaml:"version" json:"version"`
	Coyote       WindowSnapshot `yaml:"coyote,omitempty" json:"coyote,omitempty"`
	Buffer       WindowSnapshot `yaml:"buffer,omitempty" json:"buffer,omitempty"`
	Wall         WindowSnapshot `yaml:"wall,omitempty" json:"wall,omitempty"`
	Lock         WindowSnapshot `yaml:"lock,omitempty" json:"lock,omitempty"`
	WallSide     int            `yaml:"wallSide,omitempty" json:"wallSide,omitempty"`
	Jumping      bool           `yaml:"jumping,omitempty" json:"jumping,omitempty"`
	LeftVY       float32        `yaml:"leftVY,omitempty" json:"leftVY,omitempty"`
	Facing       int            `yaml:"facing,omitempty" json:"facing,omitempty"`
	AirJumpsLeft int            `yaml:"airJumpsLeft,omitempty" json:"airJumpsLeft,omitempty"`
	AirDashed    bool           `yaml:"airDashed,omitempty" json:"airDashed,omitempty"`
	Dash         WindowSnapshot `yaml:"dash,omitempty" json:"dash,omitempty"`
	DashCooldown WindowSnapshot `yaml:"dashCooldown,omitempty" json:"dashCooldown,omitempty"`
	DashDir      int            `yaml:"dashDir,omitempty" json:"dashDir,omitempty"`
}

// Snapshot returns a versioned snapshot of c's internal controller timers, jump state, air moves and dash state.
func (c *Controller) Snapshot() ControllerSnapshot {
	if c == nil {
		return ControllerSnapshot{Version: CurrentVersion}
	}
	facing := c.facing
	if facing == 0 {
		facing = 1
	}
	return ControllerSnapshot{
		Version:      CurrentVersion,
		Coyote:       c.coyote.snapshot(),
		Buffer:       c.buffer.snapshot(),
		Wall:         c.wall.snapshot(),
		Lock:         c.lock.snapshot(),
		WallSide:     c.wallSide,
		Jumping:      c.jumping,
		LeftVY:       c.leftVY,
		Facing:       facing,
		AirJumpsLeft: c.airJumpsLeft,
		AirDashed:    c.airDashed,
		Dash:         c.dash.snapshot(),
		DashCooldown: c.dashCooldown.snapshot(),
		DashDir:      c.dashDir,
	}
}

// Restore validates snap and restores c's internal controller timers, jump state, air moves and dash state atomically. It leaves c unchanged if snap is invalid.
func (c *Controller) Restore(snap ControllerSnapshot) error {
	if c == nil {
		return errors.New("platformer: cannot restore nil Controller")
	}
	if snap.Version != CurrentVersion {
		return fmt.Errorf("platformer: unsupported controller snapshot version %d (want %d)", snap.Version, CurrentVersion)
	}
	if err := snap.Coyote.validate("coyote"); err != nil {
		return err
	}
	if err := snap.Buffer.validate("buffer"); err != nil {
		return err
	}
	if err := snap.Wall.validate("wall"); err != nil {
		return err
	}
	if err := snap.Lock.validate("lock"); err != nil {
		return err
	}
	if snap.WallSide < -1 || snap.WallSide > 1 {
		return fmt.Errorf("platformer: snapshot wallSide %d must be -1, 0, or 1", snap.WallSide)
	}
	if math.IsNaN(float64(snap.LeftVY)) || math.IsInf(float64(snap.LeftVY), 0) {
		return errors.New("platformer: snapshot leftVY is not finite")
	}
	if snap.Facing < -1 || snap.Facing > 1 {
		return fmt.Errorf("platformer: snapshot facing %d must be -1, 0, or 1", snap.Facing)
	}
	if snap.AirJumpsLeft < 0 {
		return fmt.Errorf("platformer: snapshot airJumpsLeft is negative (%d)", snap.AirJumpsLeft)
	}
	if snap.AirJumpsLeft > c.cfg.AirJumps {
		return fmt.Errorf("platformer: snapshot airJumpsLeft %d exceeds configured air_jumps %d", snap.AirJumpsLeft, c.cfg.AirJumps)
	}
	if err := snap.Dash.validate("dash"); err != nil {
		return err
	}
	if err := snap.DashCooldown.validate("dashCooldown"); err != nil {
		return err
	}
	if snap.DashDir < -1 || snap.DashDir > 1 {
		return fmt.Errorf("platformer: snapshot dashDir %d must be -1, 0, or 1", snap.DashDir)
	}
	if snap.Dash.On && snap.DashDir == 0 {
		return errors.New("platformer: snapshot active dash must have dashDir -1 or 1")
	}
	if snap.Dash.On && (c.cfg.DashSpeed == 0 || c.cfg.DashTime == 0) {
		return errors.New("platformer: snapshot active dash requires configured dash_speed and dash_time")
	}
	if !snap.Dash.On && snap.DashDir != 0 {
		return fmt.Errorf("platformer: snapshot inactive dash has non-zero dashDir %d", snap.DashDir)
	}
	facing := snap.Facing
	if facing == 0 {
		facing = 1
	}
	c.coyote = snap.Coyote.restore()
	c.buffer = snap.Buffer.restore()
	c.wall = snap.Wall.restore()
	c.lock = snap.Lock.restore()
	c.wallSide = snap.WallSide
	c.jumping = snap.Jumping
	c.leftVY = snap.LeftVY
	c.facing = facing
	c.airJumpsLeft = snap.AirJumpsLeft
	c.airDashed = snap.AirDashed
	c.dash = snap.Dash.restore()
	c.dashCooldown = snap.DashCooldown.restore()
	c.dashDir = snap.DashDir
	return nil
}
