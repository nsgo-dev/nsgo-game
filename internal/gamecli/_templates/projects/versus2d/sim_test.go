package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fighting"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// quickRules is the game's rules with short rounds and intros and every fighter at health, so tests reach a knockout in a few hits.
func quickRules(health int32, roundsToWin int) *rules {
	r := *Rules
	r.cfg.RoundsToWin, r.cfg.IntroTicks, r.cfg.OutroTicks = roundsToWin, 10, 10
	r.kits = nil
	for _, k := range Rules.kits {
		c := *k
		c.health = health
		r.kits = append(r.kits, &c)
	}
	return &r
}

// mixBits scrambles x, for inputs that are a pure function of the tick.
func mixBits(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

// randomInput is a player's input on tick from seed: a direction held for eight ticks and buttons pressed now and then, so motions, jumps, throws and specials all happen.
func randomInput(seed uint64, side int, tick uint32) uint64 {
	h := mixBits(seed ^ uint64(side)<<40 ^ uint64(tick/8))
	d := fighting.Direction(h%9 + 1)
	var held uint32
	if b := mixBits(seed ^ uint64(side)<<40 ^ uint64(tick/3) ^ 0x5555); b%5 == 0 {
		held = uint32(b>>8)%3 + 1
	}
	return EncodeInput(d, held)
}

// pressing is an input that holds forward and taps button: down for six ticks, up for six.
func pressing(forward fighting.Direction, button string, tick uint32) uint64 {
	var held uint32
	if tick/6%2 == 0 {
		for i, b := range Rules.buttons {
			if b == button {
				held = 1 << i
			}
		}
	}
	return EncodeInput(forward, held)
}

// aggressor walks player 1 toward player 2 and taps heavy.
func aggressor(tick uint32) uint64 { return pressing(fighting.Forward, moveHeavy, tick) }

// playOffline steps a match from inputs until it ends or limit ticks pass, applying each player's input on the tick it names, and returns the match.
func playOffline(r *rules, limit int, input func(side int, tick uint32) uint64) *Match {
	m := NewMatch(r)
	for t := range uint32(limit) {
		if m.Over() {
			break
		}
		m.Step([]netplay.InputFrame{{Tick: t, Peer: 1, Bits: input(0, t)}, {Tick: t, Peer: 2, Bits: input(1, t)}})
	}
	return m
}

func TestAggressorWinsALocalMatch(t *testing.T) {
	m := playOffline(Rules, 20000, func(side int, t uint32) uint64 {
		if side == 0 {
			return aggressor(t)
		}
		return EncodeInput(fighting.Neutral, 0)
	})
	if !m.Over() || m.Winner != 0 || m.P[0].Wins != int32(Rules.cfg.RoundsToWin) {
		t.Fatalf("match over %v, winner %d, wins %v; want player 1 to win %d rounds", m.Over(), m.Winner, [2]int32{m.P[0].Wins, m.P[1].Wins}, Rules.cfg.RoundsToWin)
	}
}

// TestKnockedOutFighterMovesThroughTheOutro checks that the frame data's fighters follow the knockback after a knockout, so the fighter drawn from their boxes flies and lands rather than hanging where it was hit.
func TestKnockedOutFighterMovesThroughTheOutro(t *testing.T) {
	r := quickRules(1, 2)
	r.cfg.OutroTicks = 60
	m := NewMatch(r)
	var start [2]float32
	moved := false
	for tick := range uint32(2000) {
		if m.Round > 1 || m.Over() {
			break
		}
		bits := aggressor(tick)
		m.Step([]netplay.InputFrame{{Tick: tick, Peer: 1, Bits: bits}, {Tick: tick, Peer: 2}})
		if m.Phase != PhaseRoundOver {
			continue
		}
		for i := range 2 {
			if f := m.Fighter(i); f.X != float32(m.P[i].X)/sub || f.Y != float32(m.P[i].Y)/sub {
				t.Fatalf("tick %d of the outro: fighter %d's boxes at %v,%v, the fighter at %v,%v", m.PhaseTicks, i, f.X, f.Y, float32(m.P[i].X)/sub, float32(m.P[i].Y)/sub)
			}
		}
		f := m.Fighter(1)
		if m.PhaseTicks == 1 {
			start = [2]float32{f.X, f.Y}
		} else if f.X != start[0] || f.Y != start[1] {
			moved = true
		}
	}
	if !moved {
		t.Fatal("the knocked-out fighter never moved during the outro")
	}
}

func TestTimerEndsARoundAtEqualHealthInADraw(t *testing.T) {
	r := quickRules(1000, 1)
	r.cfg.RoundSeconds = 5
	m := playOffline(r, 20000, func(int, uint32) uint64 { return EncodeInput(fighting.Neutral, 0) })
	if !m.Over() || m.Timer > 0 || m.Winner != draw {
		t.Fatalf("over %v with %d ticks left, winner %d; want the timer to end the match in a draw", m.Over(), m.Timer, m.Winner)
	}
}

func TestSpecialMotionThrowAndBlock(t *testing.T) {
	r := quickRules(1000, 1)
	m := NewMatch(r)
	neutral := EncodeInput(fighting.Neutral, 0)
	step := func(a, b uint64) {
		m.Step([]netplay.InputFrame{{Peer: 1, Bits: a}, {Peer: 2, Bits: b}})
	}
	for m.Phase != PhaseFight {
		step(neutral, neutral)
	}
	light := uint32(1)
	both := uint32(3)
	// A quarter circle forward and light is the special.
	for _, d := range []fighting.Direction{fighting.Down, fighting.DownForward, fighting.Forward} {
		step(EncodeInput(d, 0), neutral)
	}
	step(EncodeInput(fighting.Forward, light), neutral)
	if got := m.MoveName(0); got != moveSpecial {
		t.Fatalf("a quarter circle forward and light started %q, want special", got)
	}
	for range 120 {
		step(neutral, neutral)
	}
	// Player 2 holds back, toward the right wall, and blocks player 1's walk-in heavy: chip damage only.
	before := m.P[1].Health
	for range 200 {
		if m.P[1].Health != before {
			break
		}
		step(aggressor(uint32(m.PhaseTicks)), EncodeInput(fighting.Forward, 0))
	}
	if chip := before - m.P[1].Health; chip <= 0 || chip >= 90 {
		t.Fatalf("a blocked heavy took %d health, want chip damage only", chip)
	}
	for range 60 {
		step(neutral, EncodeInput(fighting.Forward, 0))
	}
	// Both buttons together throw, which a block does not stop.
	for range 300 {
		if m.P[1].X-m.P[0].X <= 32*sub && m.MoveName(0) == moveWalk {
			break
		}
		step(EncodeInput(fighting.Forward, 0), EncodeInput(fighting.Forward, 0))
	}
	before = m.P[1].Health
	step(EncodeInput(fighting.Neutral, both), EncodeInput(fighting.Forward, 0))
	for range 30 {
		step(neutral, EncodeInput(fighting.Forward, 0))
	}
	if lost := before - m.P[1].Health; lost < 100 {
		t.Fatalf("a throw into a block took %d health, want its full damage (players at %d and %d, moves %s and %s)", lost, m.P[0].X/sub, m.P[1].X/sub, m.MoveName(0), m.MoveName(1))
	}
}

// TestSimulationIsDeterministic runs the match twice from the same input script and requires identical state on every tick.
func TestSimulationIsDeterministic(t *testing.T) {
	if at, runA, runB, ok := random.CheckSteps(2000, func() func(step int) string {
		m := NewMatch(Rules)
		return func(step int) string {
			t := uint32(step)
			m.Step([]netplay.InputFrame{{Tick: t, Peer: 1, Bits: randomInput(11, 0, t)}, {Tick: t, Peer: 2, Bits: randomInput(11, 1, t)}})
			return fmt.Sprintf("%x", m.Save())
		}
	}, func(a, b string) bool { return a == b }); !ok {
		t.Fatalf("simulation diverged at step %d:\nrun A: %#v\nrun B: %#v", at, runA, runB)
	}
}

// checksumGolden is the checksum every 60 ticks of a match played from randomInput's seed 7. Every architecture the game ships to, amd64, arm64 and wasm alike, must produce it, or players on different machines would desync.
//
//go:embed testdata/checksums.golden
var checksumGolden string

func TestGoldenChecksumTrace(t *testing.T) {
	m := NewMatch(Rules)
	var trace strings.Builder
	for tick := range uint32(3000) {
		m.Step([]netplay.InputFrame{{Tick: tick, Peer: 1, Bits: randomInput(7, 0, tick)}, {Tick: tick, Peer: 2, Bits: randomInput(7, 1, tick)}})
		if (tick+1)%60 == 0 {
			fmt.Fprintf(&trace, "%d %016x\n", tick+1, m.Checksum())
		}
	}
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile("testdata/checksums.golden", []byte(trace.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if got := trace.String(); got != checksumGolden {
		t.Fatalf("checksum trace differs from testdata/checksums.golden; run with UPDATE_GOLDEN=1 only after a deliberate change to the simulation:\n%s", got)
	}
}

// TestSaveLoadRewindsExactly saves mid-match, plays on, loads the snapshot and plays the same inputs again, which must reach the same state, as a rollback does.
func TestSaveLoadRewindsExactly(t *testing.T) {
	m := NewMatch(Rules)
	in := func(tick uint32) []netplay.InputFrame {
		return []netplay.InputFrame{{Peer: 1, Bits: randomInput(3, 0, tick)}, {Peer: 2, Bits: randomInput(3, 1, tick)}}
	}
	for tick := range uint32(400) {
		m.Step(in(tick))
	}
	snap := bytes.Clone(m.Save())
	for tick := uint32(400); tick < 700; tick++ {
		m.Step(in(tick))
	}
	want := bytes.Clone(m.Save())
	// Loading into a fresh match proves the snapshot holds the whole state.
	other := NewMatch(Rules)
	for _, sim := range []*Match{m, other} {
		if err := sim.Load(snap); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(sim.Save(), snap) {
			t.Fatal("Save after Load differs from the snapshot")
		}
		for tick := uint32(400); tick < 700; tick++ {
			sim.Step(in(tick))
		}
		if !bytes.Equal(sim.Save(), want) {
			t.Fatal("replaying from the snapshot reached a different state")
		}
	}
	for _, bad := range [][]byte{nil, {9}, snap[:len(snap)/2], append(bytes.Clone(snap), 0)} {
		if err := NewMatch(Rules).Load(bad); err == nil {
			t.Errorf("Load accepted a malformed snapshot of %d bytes", len(bad))
		}
	}
}

func TestInputBitsRoundTrip(t *testing.T) {
	for d := fighting.Direction(1); d <= 9; d++ {
		for held := range uint32(4) {
			if gd, gh := DecodeInput(EncodeInput(d, held)); gd != d || gh != held {
				t.Fatalf("EncodeInput(%v, %d) decodes to %v, %d", d, held, gd, gh)
			}
		}
	}
	if d, _ := DecodeInput(0); d != fighting.Neutral {
		t.Fatalf("zero bits decode to %v, want neutral", d)
	}
}
