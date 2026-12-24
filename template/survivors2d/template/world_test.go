package main

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo/core"
)

// runLimit bounds how long a simulated run may take before a test gives up on it; the boss arrives at ten minutes.
const runLimit = 14 * time.Minute

// newTestWorld loads the game's data and starts a run.
func newTestWorld(t testing.TB) *world {
	t.Helper()
	d, err := loadData()
	if err != nil {
		t.Fatal(err)
	}
	w, err := newWorld(d)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// simulate steps w with the bot until the run is over or runLimit passes, and returns the most enemies alive at once. A nil bot stands still and takes the first upgrade it is offered.
func simulate(t testing.TB, w *world, b *bot) (peak int) {
	t.Helper()
	for !w.done() {
		if w.elapsed > runLimit {
			t.Fatalf("the run had not ended after %v: level %d, hp %v, %d enemies, %d kills", runLimit, w.level, w.hero.hp, len(w.enemies), w.kills)
		}
		if w.offering {
			pick := 0
			if b != nil {
				pick = b.pick(w)
			}
			if err := w.choose(pick); err != nil {
				t.Fatal(err)
			}
			continue
		}
		var c controls
		if b != nil {
			c = b.decide(w)
		}
		w.step(step, c)
		peak = max(peak, len(w.enemies))
	}
	return peak
}

// TestBotWinsTheStage plays the whole stage with the bot, which levels up, takes upgrades, earns the evolution and defeats the boss. It plays three runs, the bot drifting a different way in each, so a win does not hang on one lucky path through the horde.
func TestBotWinsTheStage(t *testing.T) {
	for v := range 3 {
		t.Run(fmt.Sprintf("drift-%d", v), func(t *testing.T) {
			t.Parallel()
			w := newTestWorld(t)
			peak := simulate(t, w, &bot{circle: float64(v) * 2.1})
			t.Logf("outcome %d at %v: level %d, hp %.0f, %d kills, peak %d enemies, weapons %v", w.outcome, w.elapsed.Round(time.Second), w.level, w.hero.hp, w.kills, peak, slotIDs(w))
			if w.outcome != won {
				t.Fatalf("the bot lost at %v", w.elapsed.Round(time.Second))
			}
			if w.elapsed < 10*time.Minute {
				t.Errorf("the run was won at %v, before the boss arrives at ten minutes", w.elapsed)
			}
			if !slices.Contains(slotIDs(w), "storm") {
				t.Errorf("the bot never evolved the wand: %v", slotIDs(w))
			}
			if peak < 1000 {
				t.Errorf("at most %d enemies were alive at once; the late game should swarm", peak)
			}
		})
	}
}

// TestIdleHeroLoses never moves the hero, which the horde overwhelms well before the boss.
func TestIdleHeroLoses(t *testing.T) {
	w := newTestWorld(t)
	simulate(t, w, nil)
	if w.outcome != lost || w.hero.hp != 0 {
		t.Fatalf("outcome %d with hp %v, want the run lost", w.outcome, w.hero.hp)
	}
	if w.elapsed >= 10*time.Minute {
		t.Errorf("the idle hero lasted until %v", w.elapsed)
	}
}

func slotIDs(w *world) []string {
	var ids []string
	for _, s := range w.slots {
		ids = append(ids, s.def.ID)
	}
	return ids
}

// snapshot is what TestRunIsDeterministic compares step by step.
type snapshot struct {
	heroX, heroY, hp float32
	enemies, gems    int
	kills, level, xp int
	sumX, sumY       float32
	offer            string
}

func snap(w *world) snapshot {
	s := snapshot{heroX: w.hero.x, heroY: w.hero.y, hp: w.hero.hp, enemies: len(w.enemies), gems: len(w.gems), kills: w.kills, level: w.level, xp: w.xp}
	for _, e := range w.enemies {
		s.sumX += e.x
		s.sumY += e.y
	}
	for _, c := range w.offer.Choices {
		s.offer += c.ID + " "
	}
	return s
}

// TestRunIsDeterministic plays the first three minutes twice from the stage's seed, with the bot steering and picking, and requires every step to match.
func TestRunIsDeterministic(t *testing.T) {
	d, err := loadData()
	if err != nil {
		t.Fatal(err)
	}
	if at, runA, runB, ok := random.CheckSteps(3*60*60, func() func(int) snapshot {
		w, err := newWorld(d)
		if err != nil {
			t.Fatal(err)
		}
		b := &bot{}
		return func(int) snapshot {
			if w.offering {
				if err := w.choose(b.pick(w)); err != nil {
					t.Fatal(err)
				}
			}
			w.step(step, b.decide(w))
			return snap(w)
		}
	}, func(a, b snapshot) bool { return a == b }); !ok {
		t.Fatalf("simulation diverged at step %d:\nrun A: %#v\nrun B: %#v", at, runA, runB)
	}
}

// grant gives w's hero enough experience for one level-up and steps once, which opens the offer.
func grant(t *testing.T, w *world) {
	t.Helper()
	w.xp += w.xpNeeded()
	w.step(step, controls{})
	if !w.offering {
		t.Fatal("a level's experience did not open a level-up offer")
	}
}

func TestLevelUpOffersDistinctUpgradesAndStopsTheWorld(t *testing.T) {
	w := newTestWorld(t)
	grant(t, w)
	if w.level != 2 {
		t.Fatalf("level %d, want 2", w.level)
	}
	ids := map[string]bool{}
	for _, c := range w.offer.Choices {
		if ids[c.ID] {
			t.Fatalf("the offer repeats %q: %+v", c.ID, w.offer.Choices)
		}
		ids[c.ID] = true
		if c.ID == "storm" {
			t.Fatal("the evolution was offered before its weapon reached its last rank")
		}
	}
	if len(ids) != offerSize {
		t.Fatalf("the offer has %d choices, want %d", len(ids), offerSize)
	}
	elapsed := w.elapsed
	w.step(step, controls{MoveX: 1})
	if w.elapsed != elapsed || w.hero.x != 0 {
		t.Fatal("the world moved on while the offer waited for a choice")
	}
	id := w.offer.Choices[1].ID
	before := w.drafter.Rank(id)
	if err := w.choose(1); err != nil {
		t.Fatal(err)
	}
	if w.offering || w.drafter.Rank(id) != before+1 {
		t.Fatalf("choosing %q left offering %v at rank %d", id, w.offering, w.drafter.Rank(id))
	}
	if err := w.choose(0); err == nil {
		t.Fatal("choose with no offer on screen succeeded")
	}
}

// TestTwoLevelsAtOnceOfferTwice collects two levels' experience in one step, which offers twice, one after the other.
func TestTwoLevelsAtOnceOfferTwice(t *testing.T) {
	w := newTestWorld(t)
	w.xp += w.xpNeeded() + w.data.stage.xpFor(2)
	w.step(step, controls{})
	if w.level != 3 || !w.offering {
		t.Fatalf("level %d offering %v, want level 3 with an offer", w.level, w.offering)
	}
	first := w.offers
	if err := w.choose(0); err != nil {
		t.Fatal(err)
	}
	if !w.offering || w.offers != first+1 {
		t.Fatal("the second level-up did not offer after the first was chosen")
	}
	if err := w.choose(0); err != nil {
		t.Fatal(err)
	}
	if w.offering || w.pending != 0 {
		t.Fatalf("offering %v with %d pending after both choices", w.offering, w.pending)
	}
}

// TestEveryUpgradeReachesItsLastRank takes every weapon and passive to its last rank and then the evolution, after which level-ups have nothing to offer and heal instead.
func TestEveryUpgradeReachesItsLastRank(t *testing.T) {
	w := newTestWorld(t)
	for _, o := range w.data.upgrades.Options {
		if o.ID == "storm" {
			continue
		}
		for w.drafter.Rank(o.ID) < o.MaxRank {
			if err := w.take(o.ID); err != nil {
				t.Fatalf("take %s at rank %d: %v", o.ID, w.drafter.Rank(o.ID), err)
			}
		}
	}
	if got := slotIDs(w); !slices.Equal(got, []string{"wand", "ember", "blades"}) {
		t.Fatalf("slots %v", got)
	}
	if w.might != 0.5 || w.swiftness != 0.3 || w.reach != 1.5 {
		t.Fatalf("passives at their last rank give might %v, swiftness %v, reach %v", w.might, w.swiftness, w.reach)
	}
	if err := w.take("storm"); err != nil {
		t.Fatal(err)
	}
	if got := slotIDs(w); !slices.Equal(got, []string{"storm", "ember", "blades"}) {
		t.Fatalf("the evolution did not take the wand's place: %v", got)
	}
	w.hero.hp = 10
	w.xp += w.xpNeeded()
	w.step(step, controls{})
	if w.offering || w.level != 2 || w.hero.hp != 10+w.hero.maxHP*healOnSkip {
		t.Fatalf("a level-up with nothing to offer left offering %v at level %d with hp %v", w.offering, w.level, w.hero.hp)
	}
}

// TestFullGroundMergesTheFarthestGemIntoTheNewOne fills the ground with gems and drops one more: the ground keeps its most, the gem farthest from the hero is gone and the new one carries its value too, so no experience is lost.
func TestFullGroundMergesTheFarthestGemIntoTheNewOne(t *testing.T) {
	w := newTestWorld(t)
	most := w.data.stage.Gems.Max
	total := 0
	for i := range most {
		w.dropGem(float32(100+i), 0, 1)
		total++
	}
	far := w.gems[most-1]
	w.dropGem(5, 5, 3)
	total += 3
	if len(w.gems) != most {
		t.Fatalf("%d gems on the ground, want %d", len(w.gems), most)
	}
	sum := 0
	for _, g := range w.gems {
		sum += g.value
		if g.x == far.x && g.y == far.y {
			t.Fatalf("the farthest gem at (%v, %v) is still on the ground", far.x, far.y)
		}
	}
	if sum != total {
		t.Fatalf("the gems hold %d experience, want %d", sum, total)
	}
	if !slices.Contains(w.gems, gem{x: 5, y: 5, value: 3 + far.value}) {
		t.Fatal("the new gem does not carry the farthest gem's value")
	}
}

// openChestAtHero puts a chest under the hero and steps once, which opens it.
func openChestAtHero(t *testing.T, w *world) {
	t.Helper()
	w.chests = append(w.chests, chest{x: w.hero.x, y: w.hero.y})
	w.step(step, controls{})
	if len(w.chests) != 0 || !w.events.has(eventChest) {
		t.Fatal("the hero did not open the chest under it")
	}
}

// TestChestGrantsTheEvolutionElseAnUpgradeElseHeals opens a chest in each of its three cases: it takes the evolution once it is earned, otherwise one rank of an upgrade the pool draws, and heals once nothing is left to take.
func TestChestGrantsTheEvolutionElseAnUpgradeElseHeals(t *testing.T) {
	ranks := func(w *world) int {
		n := 0
		for _, o := range w.data.upgrades.Options {
			n += w.drafter.Rank(o.ID)
		}
		return n
	}

	t.Run("upgrade", func(t *testing.T) {
		w := newTestWorld(t)
		before := ranks(w)
		openChestAtHero(t, w)
		if got := ranks(w); got != before+1 {
			t.Fatalf("the chest took %d ranks, want 1", got-before)
		}
	})

	t.Run("evolution", func(t *testing.T) {
		w := newTestWorld(t)
		for w.drafter.Rank("wand") < 5 {
			if err := w.take("wand"); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.take("might"); err != nil {
			t.Fatal(err)
		}
		openChestAtHero(t, w)
		if got := slotIDs(w); !slices.Equal(got, []string{"storm"}) {
			t.Fatalf("the chest left the hero holding %v, want the evolution in place of the wand", got)
		}
	})

	t.Run("heal", func(t *testing.T) {
		w := newTestWorld(t)
		// Twice, as the evolution comes before the passive it requires in the pool.
		for range 2 {
			for _, o := range w.data.upgrades.Options {
				for w.drafter.Eligible(o.ID) {
					if err := w.take(o.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		before := ranks(w)
		w.hero.hp = 10
		openChestAtHero(t, w)
		if ranks(w) != before || w.hero.hp != 10+w.hero.maxHP*healOnSkip {
			t.Fatalf("with nothing left to take the chest left hp %v and took %d ranks", w.hero.hp, ranks(w)-before)
		}
	})
}

// TestEnemiesInViewMoveEveryStep checks that the full-rate level of detail covers every point a window the template supports can show, and that an enemy walking in from the spawn ring is back at it before it comes into view.
func TestEnemiesInViewMoveEveryStep(t *testing.T) {
	for _, window := range []core.Size{
		{Width: 390, Height: 844},   // an upright iPhone
		{Width: 360, Height: 800},   // an upright 20:9 Android phone
		{Width: 1280, Height: 720},  // a 16:9 desktop window
		{Width: 2400, Height: 1080}, // a sideways 20:9 phone
	} {
		v := viewport.Layout(window).VirtualSize
		if reach := math.Hypot(float64(v.Width)/2, float64(v.Height)/2); !(reach <= screenReach) {
			t.Errorf("a %vx%v window shows %vx%v, whose corners are %.0f points from the hero, beyond screenReach %v", window.Width, window.Height, v.Width, v.Height, reach, screenReach)
		}
	}
	ring := math.Hypot(arenaHalf, arenaHalf) + spawnMargin
	if !(ring > screenReach) {
		t.Fatalf("the spawn ring at %.0f points is within screenReach %v, so enemies appear in view", ring, screenReach)
	}
	level := 0
	for d := float32(ring); d >= 0; d-- {
		level = entities.ResolveLOD(level, d, lodBands, lodHysteresis)
		if !(d > screenReach) && level != 0 {
			t.Fatalf("an enemy %v points from the hero, in view, is at level of detail %d", d, level)
		}
	}
}
