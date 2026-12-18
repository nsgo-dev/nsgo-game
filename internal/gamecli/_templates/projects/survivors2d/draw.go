package main

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// Colors of the arena.
const (
	groundColor = 0x0b1020
	tuftColor   = 0x1e293b
)

// animFrame is how long each frame of a walk or flight animation shows.
const animFrame = 120 * time.Millisecond

// painter draws a run. It keeps one sprite per thing on screen and one batch per sprite sheet, reused every frame, so drawing a thousand enemies allocates nothing once warm.
type painter struct {
	art                                      *art
	hero, bats, slimes, items, effects       sprite.Batch
	heroSprite                               sprite.Sprite
	sprites                                  []sprite.Sprite
	heroList, batList, slimeList, itemList   []*sprite.Sprite
	fxList                                   []*sprite.Sprite
	batFrames, slimeFrames, heroRun, heroIdl []sprite.Frame
	gemFrame, chestFrame, bladeFrame         sprite.Frame
}

// newPainter looks up the frames the game draws.
func newPainter(a *art) (*painter, error) {
	p := &painter{art: a}
	frames := func(atlas *sprite.Atlas, name string, from, to int) ([]sprite.Frame, error) {
		var out []sprite.Frame
		for i := from; i <= to; i++ {
			f, ok := atlas.Frames[fmt.Sprintf("%s_%d", name, i)]
			if !ok {
				return nil, fmt.Errorf("sheet %s has no frame %s_%d", name, name, i)
			}
			out = append(out, f)
		}
		return out, nil
	}
	var err error
	if p.batFrames, err = frames(a.bat, "bat", 0, 3); err != nil {
		return nil, err
	}
	if p.slimeFrames, err = frames(a.slime, "slime", 0, 3); err != nil {
		return nil, err
	}
	if p.heroIdl, err = frames(a.hero, "player", 0, 1); err != nil {
		return nil, err
	}
	if p.heroRun, err = frames(a.hero, "player", 2, 5); err != nil {
		return nil, err
	}
	one := func(atlas *sprite.Atlas, name string, i int) (sprite.Frame, error) {
		f, err := frames(atlas, name, i, i)
		if err != nil {
			return sprite.Frame{}, err
		}
		return f[0], nil
	}
	if p.gemFrame, err = one(a.items, "items", 0); err != nil {
		return nil, err
	}
	if p.chestFrame, err = one(a.items, "items", 3); err != nil {
		return nil, err
	}
	if p.bladeFrame, err = one(a.effects, "effects", 5); err != nil {
		return nil, err
	}
	p.hero.Atlas, p.bats.Atlas, p.slimes.Atlas, p.items.Atlas, p.effects.Atlas = a.hero, a.bat, a.slime, a.items, a.effects
	return p, nil
}

// place sets s to draw f centered at (x, y), scale times its size.
func place(s *sprite.Sprite, f sprite.Frame, x, y, scale float32) {
	*s = sprite.NewSprite(f)
	s.OriginX, s.OriginY = f.Width/2, f.Height/2
	s.X, s.Y = x, y
	s.ScaleX, s.ScaleY = scale, scale
}

// next returns the next of the painter's reusable sprites.
func (p *painter) next(i *int) *sprite.Sprite {
	s := &p.sprites[*i]
	*i++
	return s
}

// draw records the arena into d, which is size points of the arena centered on the hero, with what moves placed alpha of the way from the last step to this one.
func (p *painter) draw(d *core.Drawing, w *world, size core.Size, alpha float32) {
	h := &w.hero
	hx, hy := lerp(h.prevX, h.x, alpha), lerp(h.prevY, h.y, alpha)
	width, height := float32(size.Width), float32(size.Height)
	left, top := hx-width/2, hy-height/2
	d.SetFillColor(core.RGB(groundColor)).FillRect(0, 0, width, height)
	drawGround(d, left, top, width, height)

	d.Save().Translate(-left, -top)
	defer d.Restore()
	// Something is on screen when its center is within this margin of the view, which covers the largest sprite.
	const margin = 48
	visible := func(x, y float32) bool {
		return x > left-margin && x < left+width+margin && y > top-margin && y < top+height+margin
	}

	// Pulsing auras under everything.
	for _, s := range w.slots {
		if s.def.Kind != kindAura {
			continue
		}
		glow := float32(0.12)
		if since := w.elapsed - s.pulse; since < 150*time.Millisecond {
			glow += 0.18 * float32(1-since.Seconds()/0.15)
		}
		d.SetFillColor(core.RGBA(0xf97316, glow)).BeginPath().Arc(hx, hy, s.stats().Radius, 0, 2*math.Pi, false).Fill()
	}

	// The batches keep pointers into sprites, so it grows only here, before any is handed out.
	if want := len(w.gems) + len(w.chests) + len(w.enemies) + maxBlades*len(w.slots); len(p.sprites) < want {
		p.sprites = make([]sprite.Sprite, want+want/4)
	}
	n := 0
	p.batList, p.slimeList, p.itemList, p.fxList, p.heroList = p.batList[:0], p.slimeList[:0], p.itemList[:0], p.fxList[:0], p.heroList[:0]
	for i := range w.gems {
		g := &w.gems[i]
		if !visible(g.x, g.y) {
			continue
		}
		s := p.next(&n)
		scale, tint := float32(0.75), core.RGB(0x60a5fa)
		switch {
		case g.value >= w.data.stage.Gems.Large:
			scale, tint = 1.25, core.RGB(0xf43f5e)
		case g.value > 1:
			scale, tint = 0.9, core.RGB(0x4ade80)
		}
		place(s, p.gemFrame, g.x, g.y, scale)
		s.Tint = tint
		p.itemList = append(p.itemList, s)
	}
	for _, c := range w.chests {
		s := p.next(&n)
		place(s, p.chestFrame, c.x, c.y, 1.5+0.15*float32(math.Sin(w.elapsed.Seconds()*6)))
		s.Tint = core.RGB(0xfacc15)
		p.itemList = append(p.itemList, s)
	}
	frame := int(w.elapsed / animFrame)
	for _, e := range w.enemies {
		x, y := lerp(e.prevX, e.x, alpha), lerp(e.prevY, e.y, alpha)
		if !visible(x, y) {
			continue
		}
		s := p.next(&n)
		frames, list := p.batFrames, &p.batList
		if e.kind.Sheet == sheetSlime {
			frames, list = p.slimeFrames, &p.slimeList
		}
		place(s, frames[(frame+int(e.serial))%len(frames)], x, y, e.kind.Scale)
		s.Tint = e.kind.tint
		s.FlipX = x > hx
		s.Z = int(e.kind.Scale * 4)
		if e.flashUntil > w.elapsed {
			if w.reduceFlashes {
				s.Effect = &reducedHitFlash
			} else {
				s.Effect = &hitFlash
			}
		}
		*list = append(*list, s)
	}
	for _, sl := range w.slots {
		if sl.def.Kind != kindOrbit {
			continue
		}
		for i := range sl.stats().Count {
			bx, by := sl.blade(h, i)
			s := p.next(&n)
			place(s, p.bladeFrame, bx-h.x+hx, by-h.y+hy, sl.stats().Size/6)
			s.Rotation = sl.angle * 3
			s.Tint = core.RGB(0x93c5fd)
			p.fxList = append(p.fxList, s)
		}
	}
	p.items.Sprites = p.itemList
	p.items.Draw(d)
	p.slimes.Sprites = p.slimeList
	p.slimes.Draw(d)
	p.bats.Sprites = p.batList
	p.bats.Draw(d)

	if h.hp > 0 || w.outcome != lost {
		frames := p.heroIdl
		if h.moving {
			frames = p.heroRun
		}
		place(&p.heroSprite, frames[frame%len(frames)], hx, hy, 1.5)
		p.heroSprite.FlipX = h.facing < 0
		if h.invulnerable > 0 && (h.invulnerable/(80*time.Millisecond))%2 == 0 {
			p.heroSprite.Alpha = 0.4
		}
		p.heroList = append(p.heroList, &p.heroSprite)
		p.hero.Sprites = p.heroList
		p.hero.Draw(d)
		// The health bar under the hero.
		const barW, barH = 24, 3
		d.SetFillColor(core.RGBA(0x0f172a, 0.8)).FillRect(hx-barW/2, hy+15, barW, barH)
		d.SetFillColor(core.RGB(0xef4444)).FillRect(hx-barW/2, hy+15, barW*h.hp/h.maxHP, barH)
	}
	for _, sl := range w.slots {
		if sl.field != nil {
			sl.field.Draw(d)
		}
	}
	p.effects.Sprites = p.fxList
	p.effects.Draw(d)
}

// drawGround scatters tufts over the ground at fixed places in the arena, each placed by a hash of its cell, so walking shows movement without any state.
func drawGround(d *core.Drawing, left, top, width, height float32) {
	const cell = 48
	d.SetFillColor(core.RGB(tuftColor))
	x0, y0 := int(math.Floor(float64(left/cell))), int(math.Floor(float64(top/cell)))
	for cy := y0; float32(cy)*cell < top+height; cy++ {
		for cx := x0; float32(cx)*cell < left+width; cx++ {
			h := hash(uint32(int32(cx))*73856093 ^ uint32(int32(cy))*19349663)
			x := float32(cx)*cell + float32(h%cell) - left
			y := float32(cy)*cell + float32((h/cell)%cell) - top
			d.FillRect(x, y, 2+float32(h%3), 2)
		}
	}
}

// hitFlash turns an enemy that was just hit halfway to white for a moment; reducedHitFlash caps it when Reduce Flashes is on.
var (
	hitFlash        = sprite.Effect{Flash: sprite.Flash{Color: core.RGB(0xffffff), Strength: 0.6}}
	reducedHitFlash = sprite.Effect{Flash: sprite.Flash{Color: core.RGB(0xffffff), Strength: 0.6}, ReduceFlashes: func() bool { return true }}
)

func lerp(a, b, t float32) float32 { return a + (b-a)*t }

// hash is a small integer hash, which places the ground's tufts.
func hash(x uint32) uint32 {
	x ^= x >> 16
	x *= 0x7feb352d
	x ^= x >> 15
	x *= 0x846ca68b
	x ^= x >> 16
	return x
}
