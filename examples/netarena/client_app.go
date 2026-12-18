package main

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/examples/netarena/arena"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	windowWidth  = 720
	windowHeight = 460
)

type clientOptions struct {
	wsURL   string
	roomTag string
	// transport, when non-nil, overrides wsURL and the local loopback host (used by tests).
	transport  netplay.Transport
	serverPeer netplay.PeerID
}

type clientApp struct {
	actions  *input.Actions
	client   *arena.Client
	stageRef core.Ref
	frame    *core.Signal[uint64]
	status   *core.Signal[string]
	mode     string
}

func newClientApp(cx *core.Scope, opts clientOptions) (*clientApp, core.Node) {
	actions := input.NewActions()
	actions.Bind("left", input.Key("a"), input.Key("left"))
	actions.Bind("right", input.Key("d"), input.Key("right"))
	actions.Bind("up", input.Key("w"), input.Key("up"))
	actions.Bind("down", input.Key("s"), input.Key("down"))
	actions.BindAxis("move_x", "left", "right")
	actions.BindAxis("move_y", "up", "down")
	stopWatch := actions.WatchKeys(cx)

	app := &clientApp{
		actions: actions,
		frame:   core.NewSignal(cx, uint64(0)),
		status:  core.NewSignal(cx, "Connecting..."),
	}

	var tr netplay.Transport
	var serverPeer netplay.PeerID
	var err error
	var cancelLocal context.CancelFunc
	var localDone chan error

	switch {
	case opts.transport != nil:
		tr = opts.transport
		serverPeer = opts.serverPeer
		app.mode = "custom"
	case opts.wsURL != "":
		tr, err = netplay.DialWebSocket(opts.wsURL, nil)
		app.mode = opts.wsURL
	default:
		// Embedded loopback Host so `go tool nsgo dev` is playable without launching cmd/server first.
		lb := arena.NewLoopbackServerTransport(netplay.LoopbackConfig{})
		srv := arena.NewServer(lb, arena.ServerConfig{
			RoomCapacity: 4,
			TickRate:     arena.DefaultTickRate,
			HostStep:     2 * time.Millisecond,
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancelLocal = cancel
		localDone = make(chan error, 1)
		go func() { localDone <- srv.Run(ctx) }()
		tr = lb.Dial()
		serverPeer = lb.LocalID()
		app.mode = "local loopback Host"
	}

	if err != nil {
		app.status.Set(fmt.Sprintf("Connect failed: %v", err))
	} else {
		app.client = arena.NewClient(tr, serverPeer, opts.roomTag)
	}

	cx.Cleanup(func() {
		stopWatch()
		if app.client != nil {
			_ = app.client.Close()
		}
		if cancelLocal != nil {
			cancelLocal()
			<-localDone
		}
	})

	loop := &gameloop.Loop{
		Rate: arena.DefaultTickRate,
		Update: func(time.Duration) {
			app.step()
		},
		Draw: func(float64) {
			app.frame.Update(func(n uint64) uint64 { return n + 1 })
		},
	}
	loop.Run(cx)

	return app, app.tree()
}

func (a *clientApp) step() {
	a.actions.Step()
	if a.client == nil {
		return
	}
	mx := axisSign(a.actions.Axis("move_x"))
	my := axisSign(a.actions.Axis("move_y"))
	if err := a.client.Step(mx, my); err != nil {
		a.status.Set(fmt.Sprintf("Send error: %v", err))
		return
	}
	if snap, ok := a.client.Snapshot(); ok {
		a.status.Set(fmt.Sprintf("Room %d · Peer %d · Tick %d · Players %d (%s)",
			snap.RoomID, a.client.PeerID(), snap.Tick, len(snap.Players), a.mode))
	} else if rid := a.client.RoomID(); rid != 0 {
		a.status.Set(fmt.Sprintf("Room %d · Peer %d · Waiting for snapshot (%s)", rid, a.client.PeerID(), a.mode))
	}
}

func (a *clientApp) tree() core.Node {
	stage := core.View{
		TestID:    "stage",
		Ref:       &a.stageRef,
		Focusable: func() bool { return true },
		OnLayout: func(core.Bounds) {
			a.stageRef.Focus()
		},
		OnPress: func(core.PressEvent) {
			a.stageRef.Focus()
		},
		Style: core.Style{
			Width:      core.Pct(100),
			Height:     core.Pct(100),
			Background: core.RGB(0x141926),
		},
		Children: []core.Node{
			core.Canvas{
				TestID: "arena-canvas",
				Label:  "NetArena playfield",
				Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw:   a.draw,
			},
			core.View{
				Style: core.Style{
					Position:     core.Absolute,
					Top:          core.Pt(10),
					Left:         core.Pt(14),
					Background:   core.RGBA(0x0b0f1a, 0.82),
					Padding:      core.Symmetric(6, 10),
					CornerRadius: 6,
				},
				Children: []core.Node{
					core.Text{
						TestID: "hud-status",
						ContentFunc: func() string {
							return a.status.Get()
						},
						Style: core.Style{Color: core.RGB(0xe2e8f0), FontSize: 13},
					},
				},
			},
		},
	}
	a.actions.Attach(&stage)
	return stage
}

var peerPalette = []core.Color{
	core.RGB(0x38bdf8),
	core.RGB(0xf97316),
	core.RGB(0x4ade80),
	core.RGB(0xf472b6),
	core.RGB(0xa78bfa),
	core.RGB(0xfacc15),
}

func (a *clientApp) draw(d *core.Drawing, size core.Size) {
	_ = a.frame.Get()
	if size.Width <= 0 || size.Height <= 0 {
		return
	}
	w, h := float32(size.Width), float32(size.Height)
	d.Save().SetFillColor(core.RGB(0x141926)).FillRect(0, 0, w, h)

	// Center the authoritative 640x400 arena inside the window.
	scale := float32(math.Min(float64((w-32)/arena.Width), float64((h-64)/arena.Height)))
	if scale <= 0 {
		scale = 1
	}
	ox := (w - arena.Width*scale) / 2
	oy := (h-arena.Height*scale)/2 + 16

	d.SetFillColor(core.RGB(0x1e293b)).FillRect(ox, oy, arena.Width*scale, arena.Height*scale)
	d.SetStrokeColor(core.RGB(0x475569)).SetLineWidth(2).StrokeRect(ox, oy, arena.Width*scale, arena.Height*scale)

	if a.client == nil {
		d.Restore()
		return
	}
	snap, ok := a.client.Snapshot()
	if !ok {
		d.SetFillColor(core.RGB(0x94a3b8)).SetTextAlign(core.TextAlignCenter).
			FillText("Joining room...", w/2, h/2, core.Font{Size: 18})
		d.Restore()
		return
	}

	// Collectible energy orb.
	orbR := arena.OrbRadius * scale
	d.SetFillColor(core.RGB(0xfacc15)).
		FillRect(ox+snap.OrbX*scale-orbR, oy+snap.OrbY*scale-orbR, orbR*2, orbR*2)

	// Players in this room.
	localPeer := a.client.PeerID()
	pR := arena.PlayerRadius * scale
	for _, p := range snap.Players {
		c := peerPalette[int(p.Peer)%len(peerPalette)]
		px := ox + p.X*scale
		py := oy + p.Y*scale
		d.SetFillColor(c).FillRect(px-pR, py-pR, pR*2, pR*2)
		if p.Peer == localPeer {
			d.SetStrokeColor(core.RGB(0xffffff)).SetLineWidth(2).
				StrokeRect(px-pR-2, py-pR-2, pR*2+4, pR*2+4)
		}
		d.SetFillColor(core.RGB(0xf8fafc)).SetTextAlign(core.TextAlignCenter).
			FillText(fmt.Sprintf("P%d:%d", p.Peer, p.Score), px, py-pR-6, core.Font{Size: 12})
	}
	d.Restore()
}

func axisSign(v float64) int8 {
	if v < -0.25 {
		return -1
	}
	if v > 0.25 {
		return 1
	}
	return 0
}
