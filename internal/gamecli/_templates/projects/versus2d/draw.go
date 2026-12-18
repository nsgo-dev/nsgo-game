package main

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/framedata"
	"github.com/nsgo-dev/nsgo/core"
)

// The arena is drawn from the frame data itself: each fighter is its hurtboxes in its color and its active hitboxes are the strikes, so what the players see is what can hit and be hit. Replace it with the game's own sprites, placed at the same positions.

var (
	skyTop     = core.RGB(0x0f172a)
	skyLow     = core.RGB(0x312e81)
	floorColor = core.RGB(0x1e293b)
	lineColor  = core.RGBA(0x94a3b8, 0.3)
	barBack    = core.RGB(0x334155)
	barHealth  = core.RGB(0xfacc15)
	strikeFill = core.RGBA(0xfef2f2, 0.85)
	visorColor = core.RGB(0x0f172a)
	sparkColor = core.RGB(0xfde68a)
)

// draw paints the arena scaled into game.yaml's virtual resolution, then the touch controls in view points inside the safe area.
func (g *versusGame) draw(d *core.Drawing, size core.Size) {
	g.viewport.Draw(d, size, func(d *core.Drawing, vs core.Size) {
		w, h := float32(vs.Width), float32(vs.Height)
		floor := float32(Rules.floor) / sub
		bands := 6
		for i := range bands {
			t := float32(i) / float32(bands)
			d.SetFillColor(mix(skyTop, skyLow, t)).FillRect(0, floor*t, w, floor/float32(bands)+1)
		}
		d.SetFillColor(floorColor).FillRect(0, floor, w, h-floor)
		d.SetFillColor(lineColor).FillRect(0, floor, w, 1)
		m := g.match()
		if m == nil {
			return
		}
		for i := range 2 {
			drawFighter(d, m.Fighter(i), Rules.kits[i].color, m.P[i].Health > 0 || m.Phase == PhaseIntro)
		}
		if m.SparkTick >= 0 && m.Tick-m.SparkTick < 8 && (g.assist == nil || !g.assist.ReduceFlashes()) {
			s := float32(10 - (m.Tick - m.SparkTick))
			d.SetFillColor(sparkColor).FillRect(m.Spark[0]-s/2, m.Spark[1]-s/2, s, s)
		}
		for i := range 2 {
			drawHealth(d, w, i, float32(m.P[i].Health)/float32(Rules.kits[i].health))
		}
	})
	if g.scr == screenFight {
		g.touch[0].Draw(d)
		if g.local != nil {
			g.touch[1].Draw(d)
		}
	}
}

// drawFighter draws a fighter's hurtboxes in its color, faded once knocked out, with a visor on the side it faces, and its active hitboxes as pale strikes.
func drawFighter(d *core.Drawing, f *framedata.Fighter, color core.Color, standing bool) {
	if !standing {
		color = color.Faded(0.4)
	}
	var boxes [8]framedata.WorldBox
	for _, b := range f.Boxes(boxes[:0]) {
		r := b.Rect
		if b.Kind == framedata.KindHurt {
			d.SetFillColor(color).FillRect(r.X, r.Y, r.W, r.H)
			visor := r.X + r.W - 10
			if f.FacingLeft {
				visor = r.X + 2
			}
			d.SetFillColor(visorColor).FillRect(visor, r.Y+8, 8, 4)
			continue
		}
		d.SetFillColor(strikeFill).FillRect(r.X, r.Y, r.W, r.H)
	}
}

// drawHealth draws player i's health bar along the top, player 1's draining toward the left edge and player 2's toward the right.
func drawHealth(d *core.Drawing, w float32, i int, frac float32) {
	const top, height, margin, gap = 12, 8, 16, 40
	width := w/2 - margin - gap/2
	x := float32(margin)
	if i == 1 {
		x = w/2 + gap/2
	}
	d.SetFillColor(barBack).FillRect(x, top, width, height)
	fill := width * max(min(frac, 1), 0)
	if i == 0 {
		x += width - fill
	}
	d.SetFillColor(barHealth).FillRect(x, top, fill, height)
}

// mix blends from a to b by t.
func mix(a, b core.Color, t float32) core.Color {
	ar, ag, ab, _ := a.Components()
	br, bg, bb, _ := b.Components()
	l := func(x, y float64) uint32 { return uint32(math.Round((x + (y-x)*float64(t)) * 255)) }
	return core.RGB(l(ar, br)<<16 | l(ag, bg)<<8 | l(ab, bb))
}
