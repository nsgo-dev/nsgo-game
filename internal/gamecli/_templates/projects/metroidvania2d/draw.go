package main

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/worldmap"
	"github.com/nsgo-dev/nsgo/core"
)

// mapStyle draws the minimap and the world map: dark rooms, brighter ones the player has been in, save points in teal and the goal in gold.
var mapStyle = func() worldmap.Style {
	s := worldmap.DefaultStyle()
	s.Background = core.RGBA(0x060912, 0.8)
	s.Visited = core.RGB(0x2f4a6e)
	s.Revealed = core.RGB(0x1a2638)
	s.Current = core.RGB(0x5d8fd6)
	s.Border = core.RGB(0x9fb4d6)
	s.Link = core.RGB(0x9fb4d6)
	s.LinkWidth = 1
	s.MarkerKinds = map[string]core.Color{kindSave: core.RGB(0x5eead4), kindGoal: core.RGB(0xfbbf24)}
	s.MarkerSize = 3
	s.PlayerSize = 3
	s.Padding = 6
	return s
}()

// minimapScale is how many virtual points the minimap draws a world point as.
const minimapScale = 0.08

// minimapRect is where the minimap sits on the virtual screen: the top right corner.
func minimapRect(size core.Size) core.Bounds {
	return core.Bounds{Origin: core.Point{X: size.Width - 74, Y: 6}, Size: core.Size{Width: 68, Height: 38}}
}

// worldMapRects are where the pause screen draws each area's map on the virtual screen, side by side in the upper part, above the native menu.
func worldMapRects(size core.Size, areas int) []core.Bounds {
	if areas == 0 {
		return nil
	}
	gap := core.Points(8)
	w := (size.Width - 24 - gap*core.Points(areas-1)) / core.Points(areas)
	out := make([]core.Bounds, areas)
	for i := range out {
		out[i] = core.Bounds{Origin: core.Point{X: 12 + core.Points(i)*(w+gap), Y: 10}, Size: core.Size{Width: w, Height: size.Height * 0.5}}
	}
	return out
}

// painter draws a run: the cave, the tiles through the camera, the pickups, save points, gates, walls and goal, the player's sprite, the room fade and the minimap, and the world map while the game is paused.
type painter struct {
	tiles *tilemap.Tilemap
	atlas *sprite.Atlas
	run   sprite.Animation
	hero  sprite.Sprite
	batch *sprite.Batch
}

// newPainter returns a painter for w's world.
func newPainter(w *world) *painter {
	atlas := newPlayerAtlas()
	p := &painter{
		tiles: w.level.terrain,
		atlas: atlas,
		run:   atlas.Animations["run"],
		hero:  sprite.NewSprite(atlas.Frames["stand"]),
	}
	p.batch = &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&p.hero}}
	return p
}

// update picks the player's frame for the step w just played: dashing, in the air, running or standing.
func (p *painter) update(w *world, dt time.Duration) {
	b := w.body
	switch {
	case w.mover.dashing():
		p.hero.Frame = p.atlas.Frames["dash"]
	case !b.Grounded:
		p.hero.Frame = p.atlas.Frames["jump"]
	case b.VX > 5 || b.VX < -5:
		p.run.Update(dt)
		p.hero.Frame = p.run.Frame()
	default:
		p.run.Reset()
		p.hero.Frame = p.atlas.Frames["stand"]
	}
	p.hero.FlipX = w.mover.facing < 0
}

// draw draws w on the virtual screen of size; with worldMap it draws the world map over it instead of the minimap.
func (p *painter) draw(d *core.Drawing, w *world, size core.Size, worldMap, reduceMotion bool) {
	vw, vh := float32(size.Width), float32(size.Height)
	cam := &w.camera

	// The cave: a dark wash and two rows of stalactites that scroll slower than the world, nearer ones faster.
	d.SetFillColor(core.RGB(firstFrameBackground)).FillRect(0, 0, vw, vh)
	d.SetFillColor(core.RGB(0x141b33)).FillRect(0, vh*0.5, vw, vh*0.5)
	drawStalactites(d, vw, cam.X*0.2, 0, 22, core.RGB(0x161f3b))
	drawStalactites(d, vw, cam.X*0.45, 0, 34, core.RGB(0x1b2547))

	d.Save()
	cam.Apply(d)
	if p.tiles != nil {
		p.tiles.Draw(d, cam)
	}
	t := float32(w.steps) / 60
	if reduceMotion {
		t = 0
	}
	tile := w.tile
	for _, b := range w.barriers {
		box := w.barrierBox(b.obj)
		switch {
		case b.obj.Kind == kindGate:
			drawGate(d, box, b.open)
		case !b.open:
			drawCrack(d, box)
		}
	}
	for _, s := range w.saves {
		drawSavePoint(d, float32(s.Col)*tile, float32(s.Row+1)*tile, tile, s.ID == w.savePoint)
	}
	for _, pk := range w.pickups {
		if pk.taken {
			continue
		}
		x := (float32(pk.obj.Col) + 0.5) * tile
		y := (float32(pk.obj.Row)+0.5)*tile + float32(math.Sin(float64(t*3+float32(pk.obj.Col))))*1.5
		switch pk.obj.Kind {
		case kindSpark:
			d.SetFillColor(core.RGBA(0xffd14d, 0.25)).BeginPath().Ellipse(x, y, 6, 6).Fill()
			d.SetFillColor(core.RGB(0xffe58a)).BeginPath().
				MoveTo(x, y-4).LineTo(x+3, y).LineTo(x, y+4).LineTo(x-3, y).ClosePath().Fill()
		case kindAbility:
			d.SetFillColor(core.RGBA(0xa78bfa, 0.3)).BeginPath().Ellipse(x, y, 9, 9).Fill()
			d.SetFillColor(core.RGB(0xc4b5fd)).BeginPath().Ellipse(x, y, 4.5, 4.5).Fill()
			d.SetFillColor(core.RGB(0xf5f3ff)).BeginPath().Ellipse(x-1.2, y-1.2, 1.6, 1.6).Fill()
		case kindMap:
			d.SetFillColor(core.RGB(0xe7d7b1)).BeginPath().RoundRect(x-5, y-4, 10, 8, 1.5).Fill()
			d.SetStrokeColor(core.RGB(0x8a6d3b)).SetLineWidth(1).BeginPath().MoveTo(x-2, y-4).LineTo(x-2, y+4).MoveTo(x+2, y-4).LineTo(x+2, y+4).Stroke()
		}
	}
	drawLantern(d, float32(w.goal.Col)*tile, float32(w.goal.Row+1)*tile, tile, t, w.state == won)

	b := w.body.Bounds()
	if w.mover.dashing() {
		d.SetFillColor(core.RGBA(0xa78bfa, 0.35)).FillRect(b.X-float32(w.mover.dashDir)*10, b.Y+3, b.W, b.H-6)
	}
	p.hero.X = b.X + b.W/2
	p.hero.Y = b.Bottom()
	p.batch.Draw(d)
	d.Restore()

	w.director.DrawFade(d)

	if worldMap {
		d.SetFillColor(core.RGBA(0x020617, 0.6)).FillRect(0, 0, vw, vh)
		player := w.centerVec()
		areas := w.areas()
		rects := worldMapRects(size, len(areas))
		for i, area := range areas {
			r := rects[i]
			w.wmap.DrawWorldMap(d, r, area, &player, &mapStyle)
		}
		return
	}
	w.wmap.DrawMinimap(d, minimapRect(size), w.centerVec(), minimapScale, &mapStyle)
}

// drawStalactites draws a row of hanging rock points across the top of the screen, offset by scroll.
func drawStalactites(d *core.Drawing, width, scroll, top, length float32, c core.Color) {
	d.SetFillColor(c).BeginPath()
	span := length * 1.4
	start := -float32(math.Mod(float64(scroll), float64(span))) - span
	for x := start; x < width+span; x += span {
		d.MoveTo(x, top).LineTo(x+span/2, top+length).LineTo(x+span, top)
	}
	d.Fill()
}

// drawGate draws a gate over box: a sealed stone door with a feather rune, or an empty arch once open.
func drawGate(d *core.Drawing, box physics.Box, open bool) {
	if open {
		d.SetStrokeColor(core.RGBA(0x94a3b8, 0.6)).SetLineWidth(1).BeginPath().
			MoveTo(box.X+1, box.Bottom()).LineTo(box.X+1, box.Y+1).LineTo(box.Right()-1, box.Y+1).LineTo(box.Right()-1, box.Bottom()).Stroke()
		return
	}
	d.SetFillColor(core.RGB(0x475569)).FillRect(box.X, box.Y, box.W, box.H)
	d.SetFillColor(core.RGB(0x334155)).FillRect(box.X+2, box.Y+2, box.W-4, box.H-4)
	cx, cy := box.X+box.W/2, box.Y+box.H/2
	d.SetFillColor(core.RGB(0xc4b5fd)).BeginPath().
		MoveTo(cx, cy-6).QuadTo(cx+5, cy, cx, cy+6).QuadTo(cx-2, cy, cx, cy-6).Fill()
}

// drawCrack draws a cracked wall over box, which a dash breaks.
func drawCrack(d *core.Drawing, box physics.Box) {
	d.SetFillColor(core.RGB(0x6b4f3a)).FillRect(box.X, box.Y, box.W, box.H)
	d.SetStrokeColor(core.RGB(0x2b1d14)).SetLineWidth(1).BeginPath()
	for y := box.Y; y < box.Bottom(); y += 16 {
		d.MoveTo(box.X+3, y+2).LineTo(box.X+8, y+7).LineTo(box.X+5, y+11).LineTo(box.X+12, y+15)
	}
	d.Stroke()
}

// drawSavePoint draws a save point standing on bottom: a stone seat under a lamp, its flame teal once the player has rested there.
func drawSavePoint(d *core.Drawing, x, bottom, tile float32, current bool) {
	cx := x + tile/2
	d.SetFillColor(core.RGB(0x64748b)).FillRect(cx-7, bottom-5, 14, 5)
	d.SetFillColor(core.RGB(0x475569)).FillRect(cx-1, bottom-tile*1.5, 2, tile*1.5-5)
	flame := core.RGB(0x94a3b8)
	if current {
		d.SetFillColor(core.RGBA(0x5eead4, 0.3)).BeginPath().Ellipse(cx, bottom-tile*1.6, 9, 9).Fill()
		flame = core.RGB(0x5eead4)
	}
	d.SetFillColor(flame).BeginPath().Ellipse(cx, bottom-tile*1.6, 3.5, 4.5).Fill()
}

// drawLantern draws the goal, the heart lantern, on bottom: a cage around a red heart that swells once the run is won.
func drawLantern(d *core.Drawing, x, bottom, tile, t float32, lit bool) {
	cx := x + tile/2
	d.SetFillColor(core.RGB(0x94a3b8)).FillRect(cx-6, bottom-6, 12, 6)
	r := float32(5 + math.Sin(float64(t*4))*0.6)
	if lit {
		r = 9
	}
	cy := bottom - 15
	d.SetFillColor(core.RGBA(0xf87171, 0.3)).BeginPath().Ellipse(cx, cy, r*2, r*2).Fill()
	d.SetFillColor(core.RGB(0xef4444)).BeginPath().Ellipse(cx, cy, r, r).Fill()
	d.SetStrokeColor(core.RGB(0xcbd5e1)).SetLineWidth(1).BeginPath().
		MoveTo(cx-7, bottom-6).LineTo(cx-7, cy-8).LineTo(cx+7, cy-8).LineTo(cx+7, bottom-6).Stroke()
}
