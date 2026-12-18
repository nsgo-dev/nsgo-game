//go:build gallery

package main

import (
	"fmt"
	"image/color"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture/capturetest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestGalleryCover checks that store/capture.yaml's gallery shot, taken from a deterministic three-player co-op room charging the objective while a teammate waits to be revived, reproduces the cover template.yaml declares. Run it with -tags gallery, and add -update-golden to capture the cover again after changing how the game looks.
func TestGalleryCover(t *testing.T) {
	srv, err := NewServer(Coop)
	if err != nil {
		t.Fatal(err)
	}
	const code = "GALLRY"
	if err := srv.CreateRoom(code); err != nil {
		t.Fatal(err)
	}
	ids := []string{"p1", "p2", "p3"}
	peers := map[string]netplay.PeerID{"p1": 1, "p2": 2, "p3": 3}
	for _, id := range ids {
		if err := srv.Join(code, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := srv.SetInput(code, "p1", MoveRight); err != nil {
		t.Fatal(err)
	}
	if err := srv.SetInput(code, "p2", MoveRight|MoveUp); err != nil {
		t.Fatal(err)
	}
	if err := srv.SetInput(code, "p3", MoveRight|MoveDown); err != nil {
		t.Fatal(err)
	}

	// Render through the real roomClient.drawArena with the authoritative server's View at each step.
	sc := &SessionClient{}
	var rc *roomClient
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rc = &roomClient{
			session: &Session{client: sc},
			frame:   core.NewSignal[uint64](cx, 0),
		}
		return core.View{}
	})
	ticksPerStep := 60 / Coop.TickRate
	if ticksPerStep < 1 {
		ticksPerStep = 1
	}

	capturetest.AssertGalleryCover(t, ".", capturetest.GalleryGame{
		Step: func(step int, _ time.Duration, _ replay.ActionSource) error {
			if step%ticksPerStep != 0 {
				return nil
			}
			tickNum := step / ticksPerStep
			switch tickNum {
			case 18:
				_ = srv.SetInput(code, "p2", MoveRight)
			case 22:
				_ = srv.SetInput(code, "p3", 0)
				_ = srv.Down(code, "p3")
			case 55:
				_ = srv.SetInput(code, "p1", 0)
			}
			if _, err := srv.Tick(code); err != nil {
				return err
			}
			st, ok := srv.Room(code)
			if !ok || st.Cleared {
				return fmt.Errorf("step %d: %w", step, storecapture.ErrRunEnded)
			}
			v := View{Tick: st.Tick, You: peers["p1"], Charge: st.Charge, Cleared: st.Cleared, Players: make([]ViewPlayer, len(st.Players))}
			for i, p := range st.Players {
				v.Players[i] = ViewPlayer{
					ID:              peers[p.ID],
					Connected:       p.Connected,
					Downed:          p.Downed,
					ReviveProgress:  p.ReviveProgress,
					RespawnProgress: p.RespawnProgress,
					X:               float32(p.Pos.X),
					Y:               float32(p.Pos.Y),
				}
			}
			sc.mu.Lock()
			sc.view, sc.hasView = v, true
			sc.mu.Unlock()
			return nil
		},
		Draw: func(size storecapture.Size) *core.Drawing {
			var d core.Drawing
			rc.drawArena(&d, core.Size{Width: core.Points(size.Width), Height: core.Points(size.Height)})
			return &d
		},
		Render: gametest.RenderOptions{Background: color.RGBA{R: byte((colorArena >> 16) & 0xff), G: byte((colorArena >> 8) & 0xff), B: byte(colorArena & 0xff), A: 0xff}},
	})
}
