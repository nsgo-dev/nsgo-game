package main

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
)

// Controller binds WorldScene to NSGo's view tree and fixed-step gameloop.Loop.
type Controller struct {
	World  *WorldScene
	Loop   *gameloop.Loop
	frame  *core.Signal[uint64]
	status *core.Signal[string]
}

// Root is Streamworld's NSGo root view.
func Root(cx *core.Scope) core.Node {
	_, node := NewView(cx)
	return node
}

// NewView constructs the partitioned world streamer, starts the loop, and returns the view.
func NewView(cx *core.Scope) (*Controller, core.Node) {
	ws, err := NewWorldScene(0)
	if err != nil {
		panic(err)
	}
	cx.Cleanup(ws.Streamer.Close)

	c := &Controller{
		World:  ws,
		frame:  core.NewSignal(cx, uint64(0)),
		status: core.NewSignal(cx, ""),
	}
	c.Loop = &gameloop.Loop{
		Rate: StepHz,
		Update: func(dt time.Duration) {
			c.World.Step(dt)
		},
		Draw: func(float64) {
			c.frame.Set(c.frame.GetUntracked() + 1)
			c.syncStatus()
		},
	}
	c.Loop.Run(cx)
	c.syncStatus()

	opts := core.KeyOptions{When: core.KeyAlways}
	cx.OnKeyWith("a", opts, func() { c.World.MoveX = -1 })
	cx.OnKeyWith("d", opts, func() { c.World.MoveX = 1 })
	cx.OnKeyWith("w", opts, func() { c.World.MoveY = -1 })
	cx.OnKeyWith("s", opts, func() { c.World.MoveY = 1 })
	cx.OnKeyWith("space", opts, func() { c.World.MoveX, c.World.MoveY = 0, 0 })
	cx.OnKeyWith("n", opts, func() { _ = c.World.CycleNightLayer() })
	cx.OnKeyWith("e", opts, func() { _ = c.World.OpenNearestChest() })
	cx.OnKeyWith("t", opts, c.World.TeleportFar)

	return c, c.view(cx)
}

func (c *Controller) syncStatus() {
	waitTag := ""
	if c.World.Streamer.Waiting() {
		waitTag = " [LOADING]"
	}
	next := fmt.Sprintf("live:%d/%d | cells:%d | night:%s | chests:%d%s  (WASD move, E chest, N night, T teleport)",
		len(c.World.Streamer.Scene().Objects),
		c.World.TotalAuthored,
		len(c.World.Streamer.LoadedCells()),
		c.World.NightState,
		c.World.OpenedChests,
		waitTag,
	)
	if next != c.status.GetUntracked() {
		c.status.Set(next)
	}
}

func (c *Controller) view(cx *core.Scope) core.Node {
	return core.View{
		TestID: "streamworld-root",
		Style: core.Style{
			Width:      core.Pct(100),
			Height:     core.Pct(100),
			Background: core.RGB(0x020617),
			Overflow:   core.Hidden,
		},
		Children: []core.Node{
			core.Canvas{
				TestID: "streamworld-canvas",
				Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw: func(d *core.Drawing, _ core.Size) {
					_ = c.frame.Get()
					c.World.Draw(d)
				},
			},
			core.View{
				PointerEvents: core.PointerEventsNone,
				Style: core.Style{
					Position:     core.Absolute,
					Top:          core.Pt(10),
					Left:         core.Pt(12),
					Padding:      core.Edges{Top: 6, Right: 10, Bottom: 6, Left: 10},
					Background:   core.RGBA(0x0f172a, 0.88),
					CornerRadius: 6,
				},
				Children: []core.Node{
					core.Text{
						TestID:      "hud-status",
						ContentFunc: c.status.Get,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   12,
							Color:      core.RGB(0xe2e8f0),
						},
					},
				},
			},
		},
	}
}
