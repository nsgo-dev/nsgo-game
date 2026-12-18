//go:build !js

// Command loadtest runs headless network load-test bots against the netarena
// dedicated server over WebSocket or UDP using pkg/online/gameserver/loadtest.
//
//	go tool game loadtest run loadtest.yaml
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/nsgo-dev/nsgo-game/examples/netarena/arena"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver/loadtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func main() {
	prefix := os.Getenv("NETARENA_TOKEN_PREFIX")
	if prefix == "" {
		prefix = "netarena-bot"
	}
	loadtest.Main(scripts(), loadtest.Options{
		Token: func(i int) []byte {
			return fmt.Appendf(nil, "%s-%d", prefix, i)
		},
	})
}

func scripts() map[string]func(int) loadtest.Client {
	return map[string]func(int) loadtest.Client{
		"arena": newArenaBot,
	}
}

type arenaBot struct {
	index    int
	client   *arena.Client
	welcomed bool
	joinedAt time.Time
}

func newArenaBot(i int) loadtest.Client {
	return &arenaBot{index: i}
}

func (b *arenaBot) Step(_ context.Context, tx netplay.Transport, now time.Time) error {
	if b.client == nil {
		b.client = arena.NewClient(tx, 0, "")
		b.joinedAt = now
	}
	moveX, moveY := b.steer()
	if err := b.client.Step(moveX, moveY); err != nil {
		return err
	}
	if !b.welcomed && b.client.RoomID() != 0 {
		b.welcomed = true
		loadtest.RecordRTT(tx, now.Sub(b.joinedAt))
	}
	return nil
}

func (b *arenaBot) steer() (int8, int8) {
	snap, ok := b.client.Snapshot()
	if !ok {
		if b.index%2 == 0 {
			return 1, 0
		}
		return -1, 0
	}
	meID := b.client.PeerID()
	for _, p := range snap.Players {
		if p.Peer != meID {
			continue
		}
		var mx, my int8
		if snap.OrbX > p.X+4 {
			mx = 1
		} else if snap.OrbX < p.X-4 {
			mx = -1
		}
		if snap.OrbY > p.Y+4 {
			my = 1
		} else if snap.OrbY < p.Y-4 {
			my = -1
		}
		return mx, my
	}
	return 0, 0
}
