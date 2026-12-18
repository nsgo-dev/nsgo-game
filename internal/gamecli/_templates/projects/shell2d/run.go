package main

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// item is one thing falling down the arena: a star to catch or a comet to dodge.
type item struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Speed float64 `json:"speed"`
	Star  bool    `json:"star"`
}

// event is what a step did that the game plays a sound for and captions.
type event uint8

const (
	eventNone event = iota
	// eventStar is a star caught.
	eventStar
	// eventCrash is a comet hit, which ends the run.
	eventCrash
)

// run is one run of the arcade game: the ship, what falls, the score and the seeded stream that decides what falls where. It moves only in fixed steps from its seed and the player's steering, so the same seed and input play the same run on every device: its products are rounded with explicit float64 conversions before they are added, which keeps arm64 from fusing them into a multiply-add that amd64 does not do, and it is what a save slot keeps of a run left in progress.
type run struct {
	Seed  uint64       `json:"seed"`
	RNG   random.State `json:"rng"`
	Steps int64        `json:"steps"`
	ShipX float64      `json:"shipX"`
	Items []item       `json:"items"`
	Score int          `json:"score"`
	// NextSpawn is the time in seconds until the next thing falls.
	NextSpawn float64 `json:"nextSpawn"`
	Over      bool    `json:"over"`

	tuning *tuning
	rng    *random.Stream
}

// newRun starts a run of t from seed, with the ship in the middle.
func newRun(t *tuning, seed uint64) *run {
	r := &run{Seed: seed, ShipX: t.Arena.Width / 2, NextSpawn: t.Spawn.Interval, tuning: t, rng: random.New(seed)}
	r.RNG = r.rng.State()
	return r
}

// resume continues r, a run read from a save slot, with t's tuning.
func (r *run) resume(t *tuning) {
	r.tuning = t
	r.rng = random.New(r.Seed)
	r.rng.SetState(r.RNG)
}

// elapsed is how long the run has been played, its fixed steps at rate a second.
func (r *run) elapsed(rate int) time.Duration {
	return time.Duration(r.Steps) * time.Second / time.Duration(rate)
}

// step moves the run on by dt with the ship steered by steer, from -1 (full left) to 1 (full right), and returns what happened.
func (r *run) step(dt time.Duration, steer float64) []event {
	if r.Over {
		return nil
	}
	t := r.tuning
	s := dt.Seconds()
	r.Steps++
	played := float64(r.Steps) * s

	r.ShipX += float64(math.Max(-1, math.Min(1, steer)) * t.Ship.Speed * s)
	r.ShipX = math.Max(t.Ship.Radius, math.Min(t.Arena.Width-t.Ship.Radius, r.ShipX))

	r.NextSpawn -= s
	if r.NextSpawn <= 0 {
		r.Items = append(r.Items, item{
			X:     r.rng.Range(t.Spawn.Radius, t.Arena.Width-t.Spawn.Radius),
			Y:     -t.Spawn.Radius,
			Speed: t.Spawn.FallSpeed + float64(t.Spawn.FallRamp*played),
			Star:  r.rng.Chance(t.Spawn.StarChance),
		})
		r.NextSpawn += math.Max(t.Spawn.MinInterval, t.Spawn.Interval-float64(t.Spawn.IntervalRamp*played))
	}

	var events []event
	reach := t.Ship.Radius + t.Spawn.Radius
	kept := r.Items[:0]
	for _, it := range r.Items {
		it.Y += float64(it.Speed * s)
		if dx, dy := it.X-r.ShipX, it.Y-t.Ship.Line; float64(dx*dx)+float64(dy*dy) <= float64(reach*reach) {
			if !it.Star {
				r.Over = true
				events = append(events, eventCrash)
				continue
			}
			r.Score += t.Score.Star
			events = append(events, eventStar)
			continue
		}
		if it.Y-t.Spawn.Radius < t.Arena.Height {
			kept = append(kept, it)
		}
	}
	r.Items = kept
	r.RNG = r.rng.State()
	return events
}
