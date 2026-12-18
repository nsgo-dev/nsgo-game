package playtest

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
)

type fixedBot struct{}

func (fixedBot) Decide(_ int, _ time.Duration, _ any, _ *random.Stream) InputState {
	return InputState{Actions: map[string]bool{"jump": true}}
}

func TestDegradedBotDeterministicallyDropsActions(t *testing.T) {
	b := WrapDegraded(fixedBot{}, 2, 0.5)
	a := b.Decide(0, time.Second/60, nil, random.NewStreams(7).Stream("bot"))
	b2 := b.Decide(0, time.Second/60, nil, random.NewStreams(7).Stream("bot"))
	if a.Actions["jump"] != b2.Actions["jump"] {
		t.Fatal("same seed produced different degraded actions")
	}
}

func TestRunExecutesDeclaredBaselines(t *testing.T) {
	cfg := &Config{Version: CurrentVersion, Scope: Scope{Scene: "level"}, Runs: Runs{Count: 2, SeedStart: 1, Rate: 60, MaxDuration: time.Second}, Bot: BotConfig{Profile: "fixed-test"}, Baselines: &Baselines{
		Idle: &IdleBaseline{Outcome: IdleOutcomeStall, Within: time.Second}, Reference: &ReferenceBaseline{WinRate: 1}, Degraded: &DegradedBaseline{ReactionScale: 2, MaxWinRate: Float64(1)},
	}}
	RegisterBot("fixed-test", func(BotConfig) (Bot, error) { return fixedBot{}, nil })
	res, err := Run(cfg, func(_ uint64, src replay.ActionSource, m *Collector) (Sim, error) {
		return Sim{Step: func(time.Duration) {
			src.Step()
			if src.Pressed("jump") {
				m.Win()
			}
		}}, nil
	}, RunOptions{Actions: []string{"jump"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Report.Baselines) != 3 {
		t.Fatalf("baselines=%+v", res.Report.Baselines)
	}
}
