package main

import (
	"bytes"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/playtest"
)

const coopBotProfile = "coop-runner"

var coopPlaytestActions = []string{actionLeft, actionRight, actionUp, actionDown}

func init() {
	playtest.RegisterBot(coopBotProfile, func(playtest.BotConfig) (playtest.Bot, error) {
		return coopRunnerBot{}, nil
	})
}

// coopObservation is what the playtest bot reads: only the player's own View and the public arena tuning from coop.yaml, never hidden server state.
type coopObservation struct {
	View View
	Cfg  CoopConfig
}

// coopRunnerBot steers toward any downed teammate until they are within reviveRadius, waits for the revive to finish, and then walks into the shared objective and holds it until cleared. It emits at most one cardinal direction per step so DegradedBot's per-action drop draws stay deterministic.
type coopRunnerBot struct{}

func (coopRunnerBot) Channels() (actions, axes []string) {
	return coopPlaytestActions, nil
}

func (coopRunnerBot) Decide(_ int, _ time.Duration, raw any, _ *random.Stream) playtest.InputState {
	obs, ok := raw.(coopObservation)
	if !ok {
		return playtest.InputState{}
	}
	me, ok := obs.View.Me()
	if !ok || !me.Connected || me.Downed {
		return playtest.InputState{}
	}
	targetX, targetY := obs.Cfg.Objective.At.X, obs.Cfg.Objective.At.Y
	reach := max(obs.Cfg.Objective.Radius-2, 0)
	for _, p := range obs.View.Players {
		if p.ID != obs.View.You && p.Connected && p.Downed {
			targetX, targetY = float64(p.X), float64(p.Y)
			reach = max(obs.Cfg.ReviveRadius-2, 0)
			break
		}
	}
	dx, dy := targetX-float64(me.X), targetY-float64(me.Y)
	if dx*dx+dy*dy <= reach*reach {
		return playtest.InputState{}
	}
	var act string
	if math.Abs(dx) >= math.Abs(dy) {
		if dx > 0 {
			act = actionRight
		} else {
			act = actionLeft
		}
	} else {
		if dy > 0 {
			act = actionDown
		} else {
			act = actionUp
		}
	}
	return playtest.InputState{Actions: map[string]bool{act: true}}
}

// makeCoopPlaytestSim runs a two-player room on the authoritative Server at Coop.TickRate: player 1 is driven by src, and player 2 starts downed out of revive reach at spawn 1, so the reference policy revives player 2 and clears the shared objective, a degraded policy misses the match window, and an idle policy stalls without progress.
func makeCoopPlaytestSim(_ uint64, src replay.ActionSource, metrics *playtest.Collector) (playtest.Sim, error) {
	const (
		roomCode = "PLAY01"
		heroPeer = netplay.PeerID(1)
		allyPeer = netplay.PeerID(2)
	)
	heroID, allyID := PlayerID(heroPeer), PlayerID(allyPeer)
	srv, err := NewServer(Coop)
	if err != nil {
		return playtest.Sim{}, err
	}
	if err := srv.CreateRoom(roomCode); err != nil {
		return playtest.Sim{}, err
	}
	if err := srv.Join(roomCode, heroID); err != nil {
		return playtest.Sim{}, err
	}
	if err := srv.Join(roomCode, allyID); err != nil {
		return playtest.Sim{}, err
	}
	if err := srv.Down(roomCode, allyID); err != nil {
		return playtest.Sim{}, err
	}

	allyWasDowned := true
	metrics.StartTimer("clear_time")

	observe := func() any {
		st, ok := srv.Room(roomCode)
		if !ok {
			return nil
		}
		v := View{Tick: st.Tick, You: heroPeer, Charge: st.Charge, Cleared: st.Cleared, Players: make([]ViewPlayer, len(st.Players))}
		for i, p := range st.Players {
			v.Players[i] = ViewPlayer{
				ID:              peerOf(p.ID),
				Connected:       p.Connected,
				Downed:          p.Downed,
				X:               float32(p.Pos.X),
				Y:               float32(p.Pos.Y),
				ReviveProgress:  p.ReviveProgress,
				RespawnProgress: p.RespawnProgress,
			}
		}
		return coopObservation{View: v, Cfg: Coop}
	}

	stepFn := func(time.Duration) {
		src.Step()
		var in Input
		for _, m := range moveActions {
			if src.Pressed(m.action) {
				in |= m.dir
			}
		}
		_ = srv.SetInput(roomCode, heroID, in)
		_, _ = srv.Tick(roomCode)
		st, ok := srv.Room(roomCode)
		if !ok {
			metrics.Fail("room closed")
			return
		}
		if ally, found := st.Player(allyID); found && allyWasDowned && !ally.Downed {
			allyWasDowned = false
			metrics.Event("revive", ally.Pos.X, ally.Pos.Y)
		}
		if st.Cleared {
			metrics.StopTimer("clear_time")
			metrics.Finish()
		}
	}

	return playtest.Sim{Step: stepFn, Observe: observe}, nil
}

// TestPlaytest runs playtest.yaml's coop-runner bot and its reference, degraded and idle baselines.
func TestPlaytest(t *testing.T) {
	playtest.RunTest(t, playtest.FileName, makeCoopPlaytestSim, playtest.RunOptions{Actions: coopPlaytestActions})
}

// TestPlaytestYAMLCanonicalAndDeterministic checks that playtest.yaml round-trips byte for byte, refuses unknown fields, passes all three baselines (reference, idle, degraded), and writes byte-identical reports across repeated runs.
func TestPlaytestYAMLCanonicalAndDeterministic(t *testing.T) {
	raw, err := os.ReadFile(playtest.FileName)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := playtest.ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := playtest.EncodeConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, encoded) {
		t.Fatalf("playtest.yaml is not canonical;\n%s", encoded)
	}
	if _, err := playtest.ParseConfig(append(bytes.Clone(raw), []byte("extraField: true\n")...)); err == nil || !strings.Contains(err.Error(), "extraField") {
		t.Fatalf("unknown field error = %v, want rejection naming extraField", err)
	}

	var reports [2][]byte
	for i := range reports {
		res, err := playtest.Run(cfg, makeCoopPlaytestSim, playtest.RunOptions{Actions: coopPlaytestActions})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Report.Passed {
			t.Fatalf("playtest goals or baselines missed:\n%s", res.Report.Summary())
		}
		if len(res.Report.Baselines) != 3 {
			t.Fatalf("baselines = %+v, want 3 (reference, idle, degraded)", res.Report.Baselines)
		}
		for _, b := range res.Report.Baselines {
			if !b.Passed {
				t.Fatalf("baseline %s failed: %s", b.Name, b.Note)
			}
		}
		if reports[i], err = playtest.EncodeReport(res.Report); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(reports[0], reports[1]) {
		t.Fatalf("reports differ for identical seeds:\n--- 1 ---\n%s\n--- 2 ---\n%s", reports[0], reports[1])
	}
}
