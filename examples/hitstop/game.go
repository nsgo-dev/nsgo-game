package main

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
)

// Controller connects Scene to NSGo's view tree through gameloop.Loop with Update,
// PausedUpdate, and RealUpdate wired to Scheduler and dual-clock Timers.
type Controller struct {
	Scene *Scene
	Loop  *gameloop.Loop

	alpha  *core.Signal[float64]
	frame  *core.Signal[uint64]
	status *core.Signal[string]
}

// Root is Hitstop's NSGo root view.
func Root(cx *core.Scope) core.Node {
	_, node := NewView(cx)
	return node
}

// NewView builds the scene, starts its loop, and returns the controller and view.
func NewView(cx *core.Scope) (*Controller, core.Node) {
	c := &Controller{
		Scene:  NewScene(),
		alpha:  core.NewSignal(cx, 0.0),
		frame:  core.NewSignal(cx, uint64(0)),
		status: core.NewSignal(cx, ""),
	}
	c.Scene.World.Attach(cx)

	c.Loop = &gameloop.Loop{
		Rate:    StepRate,
		OnPause: c.Scene.Timers.SetPaused,
		Update: func(dt time.Duration) {
			c.Scene.StepGame(dt)
		},
		PausedUpdate: func(dt time.Duration) {
			c.Scene.StepPaused(dt)
		},
		RealUpdate: func(dt time.Duration) {
			c.Scene.StepReal(dt)
		},
		Draw: func(a float64) {
			c.alpha.Set(a)
			c.frame.Set(c.frame.GetUntracked() + 1)
			c.syncStatus()
		},
	}
	c.Loop.Run(cx)
	c.syncStatus()

	opts := core.KeyOptions{When: core.KeyAlways}
	cx.OnKeyWith("space", opts, func() { c.Scene.TriggerHitStop(c.Loop) })
	cx.OnKeyWith("h", opts, func() { c.Scene.TriggerHitStop(c.Loop) })
	cx.OnKeyWith("p", opts, func() { c.Scene.TogglePause(c.Loop) })
	cx.OnKeyWith("escape", opts, func() { c.Scene.TogglePause(c.Loop) })
	cx.OnKeyWith("s", opts, func() { c.Scene.ToggleSlowMo(c.Loop) })
	cx.OnKeyWith("m", opts, c.Scene.ToggleMovement)

	return c, c.view(cx)
}

func (c *Controller) syncStatus() {
	state := "PLAYING"
	switch {
	case c.Scene.MenuPaused:
		state = "PAUSED"
	case c.Scene.HitStopActive:
		state = "HIT-STOP"
	case c.Scene.SlowMo:
		state = "SLOW-MO 0.25x"
	}
	moveState := "ON"
	if !c.Scene.Scheduler.Enabled("move") {
		moveState = "OFF"
	}
	next := fmt.Sprintf("%s | steps:%d | game:%d real:%d | move:%s",
		state, c.Loop.Steps(), c.Scene.GameBeats, c.Scene.RealPulses, moveState)
	if next != c.status.GetUntracked() {
		c.status.Set(next)
	}
}

func (c *Controller) view(cx *core.Scope) core.Node {
	return core.View{
		TestID: "hitstop-root",
		Style: core.Style{
			Width:      core.Pct(100),
			Height:     core.Pct(100),
			Background: core.RGB(0x020617),
			Overflow:   core.Hidden,
		},
		Children: []core.Node{
			core.Canvas{
				TestID: "hitstop-canvas",
				Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw: func(d *core.Drawing, size core.Size) {
					_ = c.frame.Get()
					c.Scene.Draw(d, size, c.alpha.Get())
				},
			},
			core.View{
				PointerEvents: core.PointerEventsNone,
				StyleFunc: func() core.Style {
					safe := cx.Env().SafeArea()
					return core.Style{
						Position:     core.Absolute,
						Top:          core.Pt(max(core.Points(12), safe.Top+8)),
						Left:         core.Pt(max(core.Points(12), safe.Left+8)),
						Padding:      core.Edges{Top: 6, Right: 10, Bottom: 6, Left: 10},
						Background:   core.RGBA(0x0B1221, 0.88),
						CornerRadius: 6,
					}
				},
				Children: []core.Node{
					core.Text{
						TestID:      "hud-status",
						ContentFunc: c.status.Get,
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    12,
							FontWeight:  core.FontWeightSemibold,
							FontVariant: core.FontTabularNums,
							Color:       core.RGB(0xE2E8F0),
						},
					},
				},
			},
		},
	}
}
