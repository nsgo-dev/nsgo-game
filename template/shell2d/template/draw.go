package main

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/placeholder"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// Colors of the arena, and the brighter ones high contrast draws with.
const (
	skyColor         = 0x0b1020
	skyContrastColor = 0x000000
	dustColor        = 0x334155
	dustContrast     = 0xffffff
	starTint         = 0xfde047
	cometTint        = 0xf87171
)

// spriteScale is how much larger than their 16-point frames the sprites draw.
const spriteScale = 2.5

// animSteps is how many steps each frame of an animation shows.
const animSteps = 8

// painter draws a run with the placeholder pack's sprite sheets: the player as the ship, coins as the stars and bats as the comets. It keeps its sprites and batches between frames, so drawing allocates nothing once warm. Replace the sheets with your own atlases (sprite.LoadAtlas), keeping the frame names, when you add art.
type painter struct {
	ship, stars, comets       sprite.Batch
	shipFrame                 sprite.Frame
	starFrames, cometFrames   []sprite.Frame
	shipSprite                sprite.Sprite
	sprites                   []sprite.Sprite
	shipList, starList, comet []*sprite.Sprite
}

func newPainter() *painter {
	sheet := func(name string) *sprite.Atlas { return must(placeholder.Sheet(name)) }
	frames := func(a *sprite.Atlas, name string, n int) []sprite.Frame {
		out := make([]sprite.Frame, n)
		for i := range out {
			f, ok := a.Frames[fmt.Sprintf("%s_%d", name, i)]
			if !ok {
				panic(fmt.Sprintf("placeholder sheet %s has no frame %s_%d", name, name, i))
			}
			out[i] = f
		}
		return out
	}
	p := &painter{}
	p.ship.Atlas, p.stars.Atlas, p.comets.Atlas = sheet("player"), sheet("coin"), sheet("bat")
	p.shipFrame = frames(p.ship.Atlas, "player", 1)[0]
	p.starFrames = frames(p.stars.Atlas, "coin", 4)
	p.cometFrames = frames(p.comets.Atlas, "bat", 4)
	return p
}

// place sets s to draw f centered at (x, y).
func place(s *sprite.Sprite, f sprite.Frame, x, y float64) {
	*s = sprite.NewSprite(f)
	s.OriginX, s.OriginY = f.Width/2, f.Height/2
	s.X, s.Y = float32(x), float32(y)
	s.ScaleX, s.ScaleY = spriteScale, spriteScale
}

// draw draws r into an arena of size points. High contrast draws on black with white dust and bright tints; still keeps the dust and the sprites' animations from moving.
func (p *painter) draw(d *core.Drawing, r *run, size core.Size, contrast, still bool) {
	w, h := float32(size.Width), float32(size.Height)
	sky, dust := core.RGB(skyColor), core.RGB(dustColor)
	if contrast {
		sky, dust = core.RGB(skyContrastColor), core.RGB(dustContrast)
	}
	d.SetFillColor(sky).FillRect(0, 0, w, h)
	drift := float32(r.Steps%int64(h)) * 0.5
	if still {
		drift = 0
	}
	d.SetFillColor(dust)
	for i := range 24 {
		x := float32((i*97)%int(w)) + 0.5
		y := float32(i*53%int(h)) + drift
		for y > h {
			y -= h
		}
		d.FillRect(x, y, 2, 2)
	}

	frame := int(r.Steps / animSteps)
	if still {
		frame = 0
	}
	if n := len(r.Items); cap(p.sprites) < n {
		p.sprites = make([]sprite.Sprite, n, n*2)
	}
	p.sprites = p.sprites[:len(r.Items)]
	p.starList, p.comet = p.starList[:0], p.comet[:0]
	for i, it := range r.Items {
		s := &p.sprites[i]
		if it.Star {
			place(s, p.starFrames[frame%len(p.starFrames)], it.X, it.Y)
			if contrast {
				s.Tint = core.RGB(starTint)
			}
			p.starList = append(p.starList, s)
			continue
		}
		place(s, p.cometFrames[frame%len(p.cometFrames)], it.X, it.Y)
		if contrast {
			s.Tint = core.RGB(cometTint)
		}
		p.comet = append(p.comet, s)
	}
	p.stars.Sprites, p.comets.Sprites = p.starList, p.comet
	p.stars.Draw(d)
	p.comets.Draw(d)

	place(&p.shipSprite, p.shipFrame, r.ShipX, gameTuning.Ship.Line)
	if r.Over {
		p.shipSprite.Alpha = 0.4
	}
	p.shipList = append(p.shipList[:0], &p.shipSprite)
	p.ship.Sprites = p.shipList
	p.ship.Draw(d)
}
