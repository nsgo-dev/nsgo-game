package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/playtest"
)

// botAims are the shots the playtest bot chooses from: five angles at three powers. Every level must be clearable with them, so a player has many ways to win and the bot's search stays small.
func botAims() []Aim {
	var out []Aim
	for _, angle := range []int{20, 30, 40, 50, 60} {
		for _, power := range []int{60, 80, 100} {
			out = append(out, Aim{Angle: angle, Power: power})
		}
	}
	return out
}

// parseAim reads a move named as Aim.String names it.
func parseAim(mv playtest.PuzzleMove) (Aim, bool) {
	var a Aim
	if _, err := fmt.Sscanf(string(mv), "a%dp%d", &a.Angle, &a.Power); err != nil || a != a.clamped() {
		return Aim{}, false
	}
	return a, true
}

// shotCache keeps the level each sequence of launches leads to, keyed by launchState.Key, so the bot's search and the tests play each sequence once.
var shotCache sync.Map

// launchState adapts a level after a sequence of launches to playtest.PuzzleState and playtest.PuzzleScorer: a move is a launch at one of botAims, played until the shot is over.
type launchState struct {
	level int
	aims  []Aim
	sim   *Sim
}

// startState returns the level at index i, loaded and settled.
func startState(i int) launchState {
	return launchState{level: i, sim: playShots(i, nil)}
}

// playShots returns level i after launching at each of aims in turn, from the cache when it played them before.
func playShots(i int, aims []Aim) *Sim {
	key := shotKey(i, aims)
	if s, ok := shotCache.Load(key); ok {
		return s.(*Sim)
	}
	s := NewSim(&Levels.Levels[i], Physics)
	for _, a := range aims {
		s.Play(a)
	}
	shotCache.Store(key, s)
	return s
}

func shotKey(i int, aims []Aim) string {
	var b strings.Builder
	b.WriteString(Levels.Levels[i].ID)
	for _, a := range aims {
		b.WriteByte(' ')
		b.WriteString(a.String())
	}
	return b.String()
}

func (s launchState) Key() string { return shotKey(s.level, s.aims) }

func (s launchState) Solved() bool { return s.sim.Status() == Won }

func (s launchState) Dead() bool { return s.sim.Status() == Lost }

func (s launchState) ProgressScore() float64 {
	total := s.sim.Level.Targets()
	return float64(total-s.sim.TargetsLeft) / float64(total)
}

func (s launchState) Moves() []playtest.PuzzleMove {
	if !s.sim.CanLaunch() {
		return nil
	}
	aims := botAims()
	out := make([]playtest.PuzzleMove, len(aims))
	for i, a := range aims {
		out[i] = playtest.PuzzleMove(a.String())
	}
	return out
}

func (s launchState) Apply(mv playtest.PuzzleMove) (playtest.PuzzleState, bool) {
	a, ok := parseAim(mv)
	if !ok || !s.sim.CanLaunch() {
		return nil, false
	}
	aims := append(append([]Aim(nil), s.aims...), a)
	return launchState{level: s.level, aims: aims, sim: playShots(s.level, aims)}, true
}

// solveLevel returns the fewest launches from botAims that clear level i, as the playtest bot finds them.
func solveLevel(t testing.TB, i int) []Aim {
	t.Helper()
	res := playtest.SolvePuzzleBFS(startState(i), 0)
	if !res.Solved {
		t.Fatalf("%s: no win within %d launches of the bot's aims", Levels.Levels[i].ID, Levels.Levels[i].Launches)
	}
	out := make([]Aim, len(res.Solution))
	for k, mv := range res.Solution {
		out[k], _ = parseAim(mv)
	}
	return out
}

// settleAfterLaunches replays aims on level i and returns the most steps the world took to come to rest after the load and after each launch, stepping on past a win until it rests. A world still moving after the tuning's settle steps counts one step more than them, so a goal of at most the settle steps fails for it.
func settleAfterLaunches(i int, aims []Aim) int {
	s := NewSim(&Levels.Levels[i], Physics)
	bound := s.Tuning.World.SettleSteps
	took := func(steps int) int {
		if !s.Resting() {
			return bound + 1
		}
		return steps
	}
	most := took(s.settleSteps)
	for _, a := range aims {
		if !s.Launch(a) {
			break
		}
		for !s.Resting() && s.Steps < bound {
			s.Step()
		}
		most = max(most, took(s.Steps))
	}
	return most
}

// launchPackSim plays every level with the puzzle-solver bot, its moves being launches at botAims, and reports on m whether each level can be won within its launches, whether its par can be reached, and the most steps any load or launch took to come to rest.
func launchPackSim(botCfg playtest.BotConfig) playtest.SimFactory {
	return func(_ uint64, src replay.ActionSource, m *playtest.Collector) (playtest.Sim, error) {
		limit := 0
		switch v := botCfg.Params["stateLimit"].(type) {
		case int:
			limit = v
		case float64:
			limit = int(v)
		}
		n := len(Levels.Levels)
		solved, par, settle := 0, 0, 0
		m.ConfigureSeries("launches_to_clear", "Fewest launches to clear", "launches", playtest.AggMax, nil)
		for i := range n {
			l := &Levels.Levels[i]
			res := playtest.SolvePuzzleBFS(startState(i), limit)
			if !res.Solved {
				m.FlagSeries("launches_to_clear", l.ID, playtest.FlagProblem, "no win within the level's launches")
				continue
			}
			solved++
			m.SetSeries("launches_to_clear", l.ID, float64(res.Moves))
			if res.Moves <= l.Stars.Three {
				par++
			}
			aims := make([]Aim, len(res.Solution))
			for k, mv := range res.Solution {
				aims[k], _ = parseAim(mv)
			}
			settle = max(settle, settleAfterLaunches(i, aims))
		}
		m.SetCounter("levels_total", float64(n))
		m.SetCounter("levels_won", float64(solved))
		m.SetCounter("levels_at_par", float64(par))
		m.SetCounter("settle_steps", float64(settle))

		level := 0
		var cur launchState
		if n > 0 {
			cur = startState(0)
		}
		finish := func() {
			if solved == n {
				m.Finish()
			} else {
				m.Fail(fmt.Sprintf("%d of %d levels cannot be won", n-solved, n))
			}
		}
		next := func() {
			level++
			if level >= n {
				finish()
				return
			}
			cur = startState(level)
		}
		step := func(time.Duration) {
			src.Step()
			if level >= n {
				return
			}
			for _, mv := range cur.Moves() {
				if src.JustPressed(string(mv)) {
					if st, ok := cur.Apply(mv); ok {
						cur = st.(launchState)
						m.Inc("launches")
					}
					break
				}
			}
			if cur.Solved() || cur.Dead() {
				next()
			}
		}
		observe := func() any {
			if level >= n {
				return nil
			}
			return playtest.PuzzleObservation{
				LevelID:       Levels.Levels[level].ID,
				State:         cur,
				ParMoves:      Levels.Levels[level].Stars.Three,
				IntendedMoves: Levels.Levels[level].Stars.Three,
			}
		}
		if n == 0 {
			finish()
		}
		return playtest.Sim{Step: step, Observe: observe}, nil
	}
}

// launchActions are the action names the bot presses, one per aim, which each run's recording keeps.
func launchActions() []string {
	var out []string
	for _, a := range botAims() {
		out = append(out, a.String())
	}
	return out
}

func loadPlaytestConfig(t testing.TB) *playtest.Config {
	t.Helper()
	path := os.Getenv(playtest.EnvConfig)
	if path == "" {
		path = playtest.FileName
	}
	cfg, err := playtest.LoadConfigFile(path)
	if err != nil {
		t.Fatalf("load %s: %v", path, err)
	}
	return cfg
}

// TestPlaytest runs playtest.yaml's bot through every level in levels.yaml.
func TestPlaytest(t *testing.T) {
	cfg := loadPlaytestConfig(t)
	playtest.RunTest(t, playtest.FileName, launchPackSim(cfg.Bot), playtest.RunOptions{Actions: launchActions()})
}

// TestBotReportCanonicalAndDeterministic checks that playtest.yaml is canonical and that two runs on the same seeds write byte-identical reports.
func TestBotReportCanonicalAndDeterministic(t *testing.T) {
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
	var reports [2][]byte
	for i := range reports {
		// A fresh cache each run, so the second run plays every shot again rather than reading the first run's results.
		shotCache.Clear()
		r, err := playtest.Run(cfg, launchPackSim(cfg.Bot), playtest.RunOptions{Actions: launchActions()})
		if err != nil {
			t.Fatal(err)
		}
		if !r.Report.Passed {
			t.Fatalf("playtest goals missed:\n%s", r.Report.Summary())
		}
		if reports[i], err = playtest.EncodeReport(r.Report); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(reports[0], reports[1]) {
		t.Fatalf("reports differ for identical seeds:\n--- 1 ---\n%s\n--- 2 ---\n%s", reports[0], reports[1])
	}
}
