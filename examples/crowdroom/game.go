package main

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
)

// Controller wires the Crowd Room scene to gameloop.Loop and NSGo's view tree.
type Controller struct {
	Scene  *Scene
	Loop   *gameloop.Loop
	frame  *core.Signal[uint64]
	status *core.Signal[string]
}

// Root is Crowd Room's NSGo root view.
func Root(cx *core.Scope) core.Node {
	_, node := NewView(cx)
	return node
}

// NewView initializes the scene, loop, keyboard controls, and HUD view.
func NewView(cx *core.Scope) (*Controller, core.Node) {
	c := &Controller{
		Scene:  NewScene(),
		frame:  core.NewSignal(cx, uint64(0)),
		status: core.NewSignal(cx, ""),
	}
	cx.Cleanup(func() {
		if c.Scene != nil && c.Scene.Crowd != nil {
			c.Scene.Crowd.Close()
		}
	})

	c.Loop = &gameloop.Loop{
		Rate: StepRate,
		Update: func(dt time.Duration) {
			c.Scene.Step(dt)
		},
		Draw: func(float64) {
			c.frame.Set(c.frame.GetUntracked() + 1)
			c.syncStatus()
		},
	}
	c.Loop.Run(cx)
	c.syncStatus()

	opts := core.KeyOptions{When: core.KeyAlways}
	cx.OnKeyWith("space", opts, func() { c.Scene.SwapTargets(); c.syncStatus() })
	cx.OnKeyWith("o", opts, func() { c.Scene.ToggleObstacle(); c.syncStatus() })
	cx.OnKeyWith("r", opts, func() { c.Scene.Reset(); c.syncStatus() })

	return c, c.view(cx)
}

func (c *Controller) syncStatus() {
	obs := "OFF"
	if c.Scene.Obstacle {
		obs = "ON"
	}
	next := fmt.Sprintf("NavCrowd 2D | agents:%d arrived:%d/%d | obstacle:%s | [Space] Swap [O] Obstacle [R] Reset",
		c.Scene.Crowd.Len(), c.Scene.ArrivedCount(), len(c.Scene.Units), obs)
	if next != c.status.GetUntracked() {
		c.status.Set(next)
	}
}

func (c *Controller) view(cx *core.Scope) core.Node {
	return core.View{
		TestID: "crowdroom-root",
		Style: core.Style{
			Width:      core.Pct(100),
			Height:     core.Pct(100),
			Background: core.RGB(0x020617),
			Overflow:   core.Hidden,
		},
		Children: []core.Node{
			core.Canvas{
				TestID: "crowdroom-canvas",
				Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw: func(d *core.Drawing, size core.Size) {
					_ = c.frame.Get()
					c.Scene.Draw(d, size)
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
						TestID: "hud-status",
						ContentFunc: func() string {
							return c.status.Get()
						},
						Style: core.Style{
							Color:    core.RGB(0xE2E8F0),
							FontSize: 13,
						},
					},
				},
			},
		},
	}
}
