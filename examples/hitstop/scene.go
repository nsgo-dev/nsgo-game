package main

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// VirtualWidth and VirtualHeight are the logical arena dimensions in points.
	VirtualWidth  = 800
	VirtualHeight = 480
	// StepRate is the fixed update rate in Hz.
	StepRate = 60
	// HitStopDuration is how long an impact freezes gameplay on the real clock.
	HitStopDuration = 150 * time.Millisecond
	// SlowMoScale is the TimeScale used when slow-motion is active.
	SlowMoScale = 0.25
)

// Position holds an entity's previous and current arena coordinates for draw interpolation.
type Position struct {
	X, Y         float32
	LastX, LastY float32
}

// Velocity holds an entity's movement velocity in points per second.
type Velocity struct {
	DX, DY float32
}

// Disc describes how an arena entity is drawn.
type Disc struct {
	Radius float32
	Color  core.Color
}

// Scene holds the ECS world, scheduler, dual-clock timers, hit-stop camera shake,
// and pause-overlay animation state.
type Scene struct {
	World     *entities.World
	Scheduler *entities.Scheduler
	Timers    flow.Timers

	MenuPaused    bool
	HitStopActive bool
	SlowMo        bool

	ShakeAmplitude float32
	ShakePhase     float32
	ShakeOffsetX   float32
	ShakeOffsetY   float32
	ShakeSteps     int

	PausePulsePhase float32
	PauseSteps      int

	GameBeats  int
	RealPulses int
	Hits       int

	hitStopTimer *flow.Timer
}

// NewScene builds the arena entities, scheduler systems across all three ProcessMode
// values, and dual-clock repeating timers.
func NewScene() *Scene {
	s := &Scene{
		World:     entities.NewWorld(),
		Scheduler: entities.NewScheduler(),
	}

	// Spawn a few bouncing arena orbs.
	specs := []struct {
		x, y, dx, dy, r float32
		col             core.Color
	}{
		{180, 160, 170, 120, 22, core.RGB(0x38BDF8)},
		{420, 240, -150, 145, 26, core.RGB(0xF97316)},
		{610, 310, -190, -135, 20, core.RGB(0xA78BFA)},
		{300, 350, 140, -160, 18, core.RGB(0x34D399)},
	}
	for _, sp := range specs {
		e := s.World.Spawn()
		entities.Set(s.World, e, Position{X: sp.x, Y: sp.y, LastX: sp.x, LastY: sp.y})
		entities.Set(s.World, e, Velocity{DX: sp.dx, DY: sp.dy})
		entities.Set(s.World, e, Disc{Radius: sp.r, Color: sp.col})
	}

	// "move" uses the default ProcessPausable mode: stops during hit-stop or pause
	// and can be switched off directly with Scheduler.SetEnabled.
	_ = s.Scheduler.AddSystem("move", func(w *entities.World, dt time.Duration) {
		sec := float32(dt.Seconds())
		entities.Each3[Position, Velocity, Disc](w, func(_ entities.Entity, p *Position, v *Velocity, d *Disc) bool {
			p.LastX, p.LastY = p.X, p.Y
			p.X += v.DX * sec
			p.Y += v.DY * sec
			if p.X-d.Radius < 24 {
				p.X = 24 + d.Radius
				v.DX = -v.DX
			} else if p.X+d.Radius > VirtualWidth-24 {
				p.X = VirtualWidth - 24 - d.Radius
				v.DX = -v.DX
			}
			if p.Y-d.Radius < 24 {
				p.Y = 24 + d.Radius
				v.DY = -v.DY
			} else if p.Y+d.Radius > VirtualHeight-24 {
				p.Y = VirtualHeight - 24 - d.Radius
				v.DY = -v.DY
			}
			return true
		})
	})

	// "camera_shake" uses ProcessAlways: decays smoothly both during normal play
	// and during hit-stop freeze frames or pause.
	_ = s.Scheduler.AddSystem("camera_shake", func(_ *entities.World, dt time.Duration) {
		s.ShakeSteps++
		if s.ShakeAmplitude <= 0.1 {
			s.ShakeAmplitude = 0
			s.ShakeOffsetX = 0
			s.ShakeOffsetY = 0
			return
		}
		s.ShakePhase += float32(dt.Seconds()) * 75
		s.ShakeOffsetX = float32(math.Sin(float64(s.ShakePhase))) * s.ShakeAmplitude
		s.ShakeOffsetY = float32(math.Cos(float64(s.ShakePhase*1.3))) * s.ShakeAmplitude * 0.7
		s.ShakeAmplitude *= float32(math.Exp(-14 * dt.Seconds()))
	}, entities.Mode(entities.ProcessAlways), entities.After("move"))

	// "pause_overlay" uses ProcessWhenPaused: animates the pause prompt over the
	// frozen live scene only while paused.
	_ = s.Scheduler.AddSystem("pause_overlay", func(_ *entities.World, dt time.Duration) {
		s.PauseSteps++
		s.PausePulsePhase += float32(dt.Seconds()) * 4
	}, entities.Mode(entities.ProcessWhenPaused), entities.After("camera_shake"))

	// Dual-clock repeating timers: ClockGame slows with TimeScale and stops while paused;
	// ClockReal ticks steadily on display time.
	s.Timers.EveryOn(flow.ClockGame, 500*time.Millisecond, func() {
		s.GameBeats++
	})
	s.Timers.EveryOn(flow.ClockReal, 500*time.Millisecond, func() {
		s.RealPulses++
	})

	return s
}

// StepGame runs scaled, unpaused simulation systems and ClockGame timers.
func (s *Scene) StepGame(dt time.Duration) {
	_ = s.Scheduler.Step(s.World, dt)
	s.Timers.Update(dt)
}

// StepPaused runs ProcessWhenPaused and ProcessAlways systems while the loop is paused.
func (s *Scene) StepPaused(dt time.Duration) {
	_ = s.Scheduler.StepPaused(s.World, dt)
}

// StepReal runs ClockReal timers on unscaled display time regardless of pause or TimeScale.
func (s *Scene) StepReal(dt time.Duration) {
	s.Timers.UpdateReal(dt)
}

// TriggerHitStop pauses gameplay for HitStopDuration on ClockReal and starts camera shake.
// If the pause overlay is opened before the hit-stop ends, the loop stays paused until resumed.
func (s *Scene) TriggerHitStop(loop *gameloop.Loop) {
	s.Hits++
	s.HitStopActive = true
	s.ShakeAmplitude = 12
	s.ShakePhase = 0
	if s.hitStopTimer != nil {
		s.hitStopTimer.Cancel()
	}
	if loop != nil {
		loop.SetPaused(true)
	}
	s.hitStopTimer = s.Timers.AfterOn(flow.ClockReal, HitStopDuration, func() {
		s.HitStopActive = false
		s.hitStopTimer = nil
		if loop != nil && !s.MenuPaused {
			loop.SetPaused(false)
		}
	})
}

// TogglePause switches the pause overlay drawn over the live scene.
func (s *Scene) TogglePause(loop *gameloop.Loop) {
	s.MenuPaused = !s.MenuPaused
	if loop != nil {
		loop.SetPaused(s.MenuPaused || s.HitStopActive)
	}
}

// ToggleSlowMo switches between 0.25x slow-motion and 1.0x normal speed.
func (s *Scene) ToggleSlowMo(loop *gameloop.Loop) {
	s.SlowMo = !s.SlowMo
	if loop != nil {
		if s.SlowMo {
			loop.SetTimeScale(SlowMoScale)
		} else {
			loop.SetTimeScale(1)
		}
	}
}

// ToggleMovement switches the "move" system on or off via Scheduler.SetEnabled.
func (s *Scene) ToggleMovement() {
	_ = s.Scheduler.SetEnabled("move", !s.Scheduler.Enabled("move"))
}

// Draw renders the live arena scene (with camera shake and alpha interpolation)
// and, when paused, draws the animated pause overlay directly over the live scene.
func (s *Scene) Draw(d *core.Drawing, size core.Size, alpha float64) {
	w := float32(size.Width)
	h := float32(size.Height)
	scaleX := w / VirtualWidth
	scaleY := h / VirtualHeight
	scale := min(scaleX, scaleY)
	if scale <= 0 {
		scale = 1
	}
	ox := (w-VirtualWidth*scale)/2 + s.ShakeOffsetX*scale
	oy := (h-VirtualHeight*scale)/2 + s.ShakeOffsetY*scale

	// Arena frame.
	d.SetFillColor(core.RGB(0x0F172A)).FillRect(ox, oy, VirtualWidth*scale, VirtualHeight*scale)
	d.SetStrokeColor(core.RGB(0x334155)).SetLineWidth(2*scale).
		StrokeRect(ox+24*scale, oy+24*scale, (VirtualWidth-48)*scale, (VirtualHeight-48)*scale)

	// Interpolated arena entities.
	a := float32(alpha)
	entities.Each2[Position, Disc](s.World, func(_ entities.Entity, p *Position, disc *Disc) bool {
		x := ox + (p.LastX+(p.X-p.LastX)*a)*scale
		y := oy + (p.LastY+(p.Y-p.LastY)*a)*scale
		r := disc.Radius * scale
		col := disc.Color
		if s.HitStopActive {
			col = core.RGB(0xFEF08A)
		}
		d.SetFillColor(col).BeginPath().Arc(x, y, r, 0, 2*math.Pi, false).Fill()
		return true
	})

	// Hit-stop impact flash border drawn over the frozen world.
	if s.HitStopActive {
		d.SetStrokeColor(core.RGBA(0xFACC15, 0.85)).SetLineWidth(6*scale).
			StrokeRect(ox+6*scale, oy+6*scale, (VirtualWidth-12)*scale, (VirtualHeight-12)*scale)
	}

	// Pause overlay drawn directly over the live scene, animated by ProcessWhenPaused.
	if s.MenuPaused {
		d.SetFillColor(core.RGBA(0x020617, 0.58)).FillRect(0, 0, w, h)
		pulse := float32(0.5 + 0.5*math.Sin(float64(s.PausePulsePhase)))
		cardW := 260 * scale
		cardH := 110 * scale
		cx := (w - cardW) / 2
		cy := (h - cardH) / 2
		d.SetFillColor(core.RGBA(0x0F172A, 0.92)).FillRect(cx, cy, cardW, cardH)
		d.SetStrokeColor(core.RGBA(0x38BDF8, 0.45+0.55*pulse)).SetLineWidth((2+2*pulse)*scale).
			StrokeRect(cx, cy, cardW, cardH)
		// Animated progress bar driven by PausePulsePhase.
		barW := (cardW - 48*scale) * (0.25 + 0.75*pulse)
		d.SetFillColor(core.RGB(0x38BDF8)).FillRect(cx+24*scale, cy+cardH-26*scale, barW, 8*scale)
	}
}
