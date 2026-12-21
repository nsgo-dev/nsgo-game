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

// ControllerSnapshot captures all internal timing, jump, air-move, dash and drop state of a Controller as a plain-text YAML/JSON-serializable value for deterministic Snapshot/Restore. DashDir and DashDirY are the active dash's horizontal and vertical direction, each -1, 0 or 1. Dropping and DropUntilY record a drop in progress and the body bottom edge at which it ends; the body's own Body.OneWayDrop is body state that a physics snapshot keeps.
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
	DashDirY     int            `yaml:"dashDirY,omitempty" json:"dashDirY,omitempty"`
	Dropping     bool           `yaml:"dropping,omitempty" json:"dropping,omitempty"`
	DropUntilY   float32        `yaml:"dropUntilY,omitempty" json:"dropUntilY,omitempty"`
}

// Snapshot returns a versioned snapshot of c's internal controller timers, jump state, air moves, dash state and drop state.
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
		DashDir:      c.dashX,
		DashDirY:     c.dashY,
		Dropping:     c.dropping,
		DropUntilY:   c.dropUntil,
	}
}

// Restore validates snap and restores c's internal controller timers, jump state, air moves, dash state and drop state atomically. It leaves c unchanged if snap is invalid.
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
	if snap.DashDirY < -1 || snap.DashDirY > 1 {
		return fmt.Errorf("platformer: snapshot dashDirY %d must be -1, 0, or 1", snap.DashDirY)
	}
	if snap.Dash.On && snap.DashDir == 0 && snap.DashDirY == 0 {
		return errors.New("platformer: snapshot active dash must have a non-zero dashDir or dashDirY")
	}
	if snap.Dash.On && (c.cfg.DashSpeed == 0 || c.cfg.DashTime == 0) {
		return errors.New("platformer: snapshot active dash requires configured dash_speed and dash_time")
	}
	if !snap.Dash.On && (snap.DashDir != 0 || snap.DashDirY != 0) {
		return fmt.Errorf("platformer: snapshot inactive dash has non-zero direction (%d, %d)", snap.DashDir, snap.DashDirY)
	}
	if math.IsNaN(float64(snap.DropUntilY)) || math.IsInf(float64(snap.DropUntilY), 0) {
		return errors.New("platformer: snapshot dropUntilY is not finite")
	}
	if !snap.Dropping && snap.DropUntilY != 0 {
		return fmt.Errorf("platformer: snapshot without a drop in progress has non-zero dropUntilY %v", snap.DropUntilY)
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
	c.dashX, c.dashY = snap.DashDir, snap.DashDirY
	c.dropping = snap.Dropping
	c.dropUntil = snap.DropUntilY
	return nil
}
