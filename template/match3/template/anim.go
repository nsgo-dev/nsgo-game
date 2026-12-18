package main

import (
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// swapTime is how long two gems take to trade places, and to trade back after a swap that makes no match.
	swapTime = 140 * time.Millisecond
	// popTime is how long cleared gems take to shrink away.
	popTime = 170 * time.Millisecond
	// fallTime is how long gems take to fall into the gaps and new ones to drop in.
	fallTime = 220 * time.Millisecond
)

// boardAnim plays one swap's Resolution on a copy of the board's cells: the swap, then for each cascade step the cleared gems shrinking, specials appearing, blockers taking hits, and gems falling and dropping in. The board itself already holds the outcome; the copy is only what is drawn until the animation settles.
type boardAnim struct {
	width int
	cells []match3.Cell
	// offset is each cell's piece drawn this many cells from its place, and scale its size, 1 at rest.
	offset []core.Point
	// from is where each falling piece starts, as an offset, which the fall tween shrinks to nothing.
	from  []core.Point
	scale []float32
	// bursts are the cells cleared in the step being played, drawn as rings that grow while popping runs from 0 to 1.
	bursts  []match3.Point
	popping float32
	// combo is the cascade depth of the step being played, which the HUD can show.
	combo int

	res    match3.Resolution
	tweens *tween.Group
	done   func()
}

// newBoardAnim starts animating res from the cells before the swap, and calls done when it ends.
func newBoardAnim(width int, before []match3.Cell, res match3.Resolution, tweens *tween.Group, done func()) *boardAnim {
	a := &boardAnim{
		width:  width,
		cells:  before,
		offset: make([]core.Point, len(before)),
		from:   make([]core.Point, len(before)),
		scale:  make([]float32, len(before)),
		res:    res,
		tweens: tweens,
		done:   done,
	}
	for i := range a.scale {
		a.scale[i] = 1
	}
	a.swap()
	return a
}

func (a *boardAnim) idx(p match3.Point) int { return p.Y*a.width + p.X }

// swap moves the two gems toward each other's cells; a valid swap then trades them and plays the steps, an invalid one moves them back.
func (a *boardAnim) swap() {
	ia, ib := a.idx(a.res.A), a.idx(a.res.B)
	dx, dy := core.Points(a.res.B.X-a.res.A.X), core.Points(a.res.B.Y-a.res.A.Y)
	move := func(v float32) {
		a.offset[ia] = core.Point{X: dx * core.Points(v), Y: dy * core.Points(v)}
		a.offset[ib] = core.Point{X: -dx * core.Points(v), Y: -dy * core.Points(v)}
	}
	t := tween.Float32(0, 1, swapTime, core.EaseInOut, move)
	t.OnComplete(func() {
		if !a.res.Valid {
			a.tweens.Add(tween.Float32(1, 0, swapTime, core.EaseInOut, move).OnComplete(a.done))
			return
		}
		a.cells[ia].Piece, a.cells[ib].Piece = a.cells[ib].Piece, a.cells[ia].Piece
		a.offset[ia], a.offset[ib] = core.Point{}, core.Point{}
		a.step(0)
	})
	a.tweens.Add(t)
}

// step plays cascade step k, then the next, then calls done.
func (a *boardAnim) step(k int) {
	if k >= len(a.res.Steps) {
		a.done()
		return
	}
	s := a.res.Steps[k]
	a.combo = s.Combo
	a.bursts = a.bursts[:0]
	for _, c := range s.Cleared {
		a.bursts = append(a.bursts, c.At)
	}
	pop := tween.Float32(0, 1, popTime, core.EaseIn, func(v float32) {
		a.popping = v
		for _, c := range s.Cleared {
			a.scale[a.idx(c.At)] = 1 - v
		}
	})
	pop.OnComplete(func() {
		a.clear(s)
		a.fall(s)
		a.bursts = a.bursts[:0]
		a.tweens.Add(tween.Float32(1, 0, fallTime, core.EaseIn, func(v float32) {
			for i, f := range a.from {
				a.offset[i] = core.Point{X: f.X * core.Points(v), Y: f.Y * core.Points(v)}
			}
		}).OnComplete(func() {
			for i := range a.offset {
				a.offset[i], a.from[i] = core.Point{}, core.Point{}
			}
			a.step(k + 1)
		}))
	})
	a.tweens.Add(pop)
}

// clear removes the step's cleared gems, places the specials it made and applies its blocker hits.
func (a *boardAnim) clear(s match3.Step) {
	for _, c := range s.Cleared {
		i := a.idx(c.At)
		a.cells[i].Piece = match3.Piece{}
		a.scale[i] = 1
	}
	for _, sp := range s.SpecialsCreated {
		a.cells[a.idx(sp.At)].Piece = sp.Piece
	}
	for _, h := range s.BlockerDamage {
		c := &a.cells[a.idx(h.At)]
		if h.Kind == match3.BlockerJelly {
			c.Jelly = h.RemainingHP
			continue
		}
		c.Blocker.HP = h.RemainingHP
		if h.Destroyed {
			c.Blocker = match3.Blocker{}
		}
	}
	for _, p := range s.ItemsCollected {
		a.cells[a.idx(p)].Piece = match3.Piece{}
	}
}

// fall moves the gems gravity moved and places the new ones, each drawn from where it started.
func (a *boardAnim) fall(s match3.Step) {
	for _, f := range s.Falls {
		a.cells[a.idx(f.From)].Piece = match3.Piece{}
	}
	for _, f := range s.Falls {
		i := a.idx(f.To)
		a.cells[i].Piece = f.Piece
		a.offset[i] = core.Point{X: core.Points(f.From.X - f.To.X), Y: core.Points(f.From.Y - f.To.Y)}
		a.from[i] = a.offset[i]
	}
	for _, sp := range s.Spawns {
		i := a.idx(sp.To)
		a.cells[i].Piece = sp.Piece
		a.offset[i] = core.Point{X: core.Points(sp.From.X - sp.To.X), Y: core.Points(sp.From.Y - sp.To.Y)}
		a.from[i] = a.offset[i]
	}
}
