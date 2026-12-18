package main

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// press is what a press did to the round.
type press int

const (
	// pressIgnored is a press after the round ended.
	pressIgnored press = iota
	// pressStarted is the press that started the round's clock.
	pressStarted
	// pressHit is a press with the marker in the zone.
	pressHit
	// pressMiss is a press with the marker outside the zone.
	pressMiss
)

// round is one timed round: a marker sweeps back and forth along a track, and a press while it is inside the zone scores and moves the zone, which a stream seeded for the round places, so a seed and the same presses always play the same round. It holds no clock of its own and runs without a window.
type round struct {
	cfg roundConfig
	rng *random.Stream
	roundState
}

// roundState is everything a round shows and scores, comparable so the determinism tests can check two runs step by step.
type roundState struct {
	// Started is set by the first press, which starts the clock; until then the marker sweeps without scoring.
	Started bool
	// Over is set once Length has passed since the start.
	Over bool
	// Elapsed is how long the round has run since it started.
	Elapsed time.Duration
	// Marker is the marker's place on the track, from 0 to 1, and Dir the way it moves, 1 or -1.
	Marker, Dir float64
	// Speed is how many track lengths the marker sweeps a second.
	Speed float64
	// ZoneCenter and ZoneWidth place the zone on the track.
	ZoneCenter, ZoneWidth float64
	// Score is the round's score; Hits and Misses count the presses; Combo is the hits in a row, up to the configuration's ComboCap.
	Score, Hits, Misses, Combo int
	// Last is what the latest press did, for the canvas's feedback.
	Last press
}

func newRound(cfg roundConfig, seed uint64) *round {
	r := &round{cfg: cfg, rng: random.New(seed)}
	r.Dir, r.Speed, r.ZoneWidth = 1, cfg.StartSpeed, cfg.StartZone
	r.placeZone()
	return r
}

// placeZone puts the zone at a new place on the track that holds it whole.
func (r *round) placeZone() {
	half := r.ZoneWidth / 2
	r.ZoneCenter = r.rng.Range(half, 1-half)
}

// InZone reports whether the marker is inside the zone.
func (r *round) InZone() bool { return math.Abs(r.Marker-r.ZoneCenter) <= r.ZoneWidth/2 }

// Remaining is how much of the round is left.
func (r *round) Remaining() time.Duration { return r.cfg.Length - r.Elapsed }

// Press plays a press: the first starts the clock, and each later one before the end scores a hit, which speeds the marker up, narrows the zone and moves it, or a miss, which breaks the combo.
func (r *round) Press() press {
	switch {
	case r.Over:
		return pressIgnored
	case !r.Started:
		r.Started = true
		r.Last = pressStarted
	case r.InZone():
		r.Hits++
		r.Combo = min(r.Combo+1, r.cfg.ComboCap)
		r.Score += r.cfg.HitPoints * r.Combo
		r.Speed = min(r.Speed+r.cfg.SpeedStep, r.cfg.MaxSpeed)
		r.ZoneWidth = max(r.ZoneWidth-r.cfg.ZoneStep, r.cfg.MinZone)
		r.placeZone()
		r.Last = pressHit
	default:
		r.Misses++
		r.Combo = 0
		r.Last = pressMiss
	}
	return r.Last
}

// Step moves the marker by dt, bouncing it off the track's ends, and runs the clock once the round has started. The marker stops when the round is over.
func (r *round) Step(dt time.Duration) {
	if r.Over {
		return
	}
	r.Marker += r.Dir * r.Speed * dt.Seconds()
	for r.Marker < 0 || r.Marker > 1 {
		if r.Marker > 1 {
			r.Marker, r.Dir = 2-r.Marker, -1
		} else {
			r.Marker, r.Dir = -r.Marker, 1
		}
	}
	if !r.Started {
		return
	}
	r.Elapsed += dt
	if r.Elapsed >= r.cfg.Length {
		r.Elapsed, r.Over = r.cfg.Length, true
	}
}
