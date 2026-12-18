package main

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

const step = time.Second / stepRate

// snapshot is what a run is at one step, compared across runs from the same seed.
type snapshot struct {
	Steps int64
	ShipX float64
	Items []item
	Score int
	Over  bool
	RNG   random.State
}

func snap(r *run) snapshot {
	return snapshot{r.Steps, r.ShipX, append([]item(nil), r.Items...), r.Score, r.Over, r.RNG}
}

// steering is a fixed input pattern that sweeps the ship from side to side.
func steering(i int) float64 {
	switch (i / 90) % 3 {
	case 0:
		return -1
	case 1:
		return 1
	}
	return 0
}

// TestRunsAreDeterministic checks that two runs from one seed and one input pattern stay the same at every step.
func TestRunsAreDeterministic(t *testing.T) {
	if at, runA, runB, ok := random.CheckSteps(3600, func() func(int) snapshot {
		r := newRun(gameTuning, 42)
		return func(i int) snapshot {
			r.step(step, steering(i))
			return snap(r)
		}
	}, func(a, b snapshot) bool { return reflect.DeepEqual(a, b) }); !ok {
		t.Fatalf("simulation diverged at step %d:\nrun A: %#v\nrun B: %#v", at, runA, runB)
	}
}

// TestAKeptRunPlaysOnAsIfNeverLeft saves a run halfway through as the play page keeps it, reads it back and checks that it plays on step for step as the run that was never saved.
func TestAKeptRunPlaysOnAsIfNeverLeft(t *testing.T) {
	a, b := newRun(gameTuning, 7), newRun(gameTuning, 7)
	for i := range 300 {
		a.step(step, steering(i))
		b.step(step, steering(i))
	}
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	var kept run
	if err := json.Unmarshal(data, &kept); err != nil {
		t.Fatal(err)
	}
	kept.resume(gameTuning)
	for i := 300; i < 1200; i++ {
		a.step(step, steering(i))
		kept.step(step, steering(i))
		if !reflect.DeepEqual(snap(a), snap(&kept)) {
			t.Fatalf("the kept run diverged at step %d:\n%+v\n%+v", i, snap(a), snap(&kept))
		}
	}
}

// TestStarsScoreAndCometsEndTheRun drops a star and then a comet onto the ship.
func TestStarsScoreAndCometsEndTheRun(t *testing.T) {
	r := newRun(gameTuning, 1)
	r.NextSpawn = 1e9
	r.Items = []item{{X: r.ShipX, Y: gameTuning.Ship.Line - 1, Speed: 1, Star: true}}
	if evs := r.step(step, 0); len(evs) != 1 || evs[0] != eventStar || r.Score != gameTuning.Score.Star || len(r.Items) != 0 {
		t.Fatalf("catching a star: events %v, score %d, items %d", evs, r.Score, len(r.Items))
	}
	r.Items = []item{{X: r.ShipX, Y: gameTuning.Ship.Line - 1, Speed: 1}}
	if evs := r.step(step, 0); len(evs) != 1 || evs[0] != eventCrash || !r.Over {
		t.Fatalf("hitting a comet: events %v, over %v", evs, r.Over)
	}
	steps := r.Steps
	if r.step(step, 1); r.Steps != steps {
		t.Fatal("a finished run kept stepping")
	}
}

// TestShipStaysInTheArena steers hard left and right and checks the ship stops at the walls.
func TestShipStaysInTheArena(t *testing.T) {
	r := newRun(gameTuning, 1)
	r.NextSpawn = 1e9
	for range 600 {
		r.step(step, -1)
	}
	if r.ShipX != gameTuning.Ship.Radius {
		t.Fatalf("ship x = %v after steering left, want %v", r.ShipX, gameTuning.Ship.Radius)
	}
	for range 600 {
		r.step(step, 1)
	}
	if want := gameTuning.Arena.Width - gameTuning.Ship.Radius; r.ShipX != want {
		t.Fatalf("ship x = %v after steering right, want %v", r.ShipX, want)
	}
}
