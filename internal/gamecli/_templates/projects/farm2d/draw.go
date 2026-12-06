package main

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// The farm map's layout on the stage: square tiles under the HUD's bar.
const (
	tileSize = 16
	mapTop   = 30
)

// stageSize is the game's virtual canvas, game.yaml's display: everything is drawn at this size and scaled to the window.
var stageSize = core.Size{Width: core.Points(Project.Display.Width), Height: core.Points(Project.Display.Height)}

// tileColors are the placeholder colors of the map's tiles; replace draw.go's shapes with the game's art.
var tileColors = map[byte]uint32{
	tileGrass:   0x5b8c3a,
	tilePath:    0xc8a96a,
	tileSoil:    0x8a6a43,
	tileFloor:   0xb08a5a,
	tileFence:   0x4d7a32,
	tileWall:    0x7c5b3b,
	tileWater:   0x3b82c4,
	tileTree:    0x5b8c3a,
	tileBed:     0xb08a5a,
	tileBin:     0x5b8c3a,
	tileBench:   0x5b8c3a,
	tileCounter: 0xa16207,
}

// produceColors are the colors of ripe crops, by crop ID.
var produceColors = map[string]uint32{"turnip": 0xe9d5ff, "potato": 0xd6b370, "melon": 0x84cc16}

// villagerColors are the villagers' colors, in the order of schedules.yaml.
var villagerColors = []uint32{0xc084fc, 0xf97316, 0x22d3ee, 0xf43f5e}

// cellOrigin returns the top-left corner of c on the stage.
func cellOrigin(c Cell) (x, y float32) {
	return float32(c.X() * tileSize), float32(mapTop + c.Y()*tileSize)
}

// stageCell returns the tile under p, a point on the stage, and false when p is off the map.
func (m *FarmMap) stageCell(p core.Point) (Cell, bool) {
	x := int(math.Floor(float64(p.X) / tileSize))
	y := int(math.Floor((float64(p.Y) - mapTop) / tileSize))
	if x < 0 || y < 0 || x >= m.width() || y >= m.height() {
		return Cell{}, false
	}
	return Cell{x, y}, true
}

// walkPoint returns the top-left corner of a figure walking from one cell to another with left of step still to go.
func walkPoint(from, to Cell, left, step time.Duration) (float32, float32) {
	fx, fy := cellOrigin(from)
	tx, ty := cellOrigin(to)
	t := float32(1)
	if step > 0 {
		t = 1 - float32(left)/float32(step)
	}
	return fx + (tx-fx)*t, fy + (ty-fy)*t
}

// draw draws the farm: the map, the tilled soil and crops, the villagers, the player with the tile they face outlined, and the light of the hour.
func (g *Game) draw(d *core.Drawing) {
	w, h := float32(stageSize.Width), float32(stageSize.Height)
	d.SetFillColor(core.RGB(firstFrameBackground)).FillRect(0, 0, w, h)
	if g.c.farm.terrain != nil {
		d.Save().Translate(0, mapTop)
		g.c.farm.terrain.Draw(d, nil)
		d.Restore()
	} else {
		for y, row := range g.c.farm.Rows {
			for x := 0; x < len(row); x++ {
				drawTile(d, Cell{x, y}, row[x])
			}
		}
	}
	for c, p := range g.plots {
		g.drawPlot(d, c, p)
	}
	for i, v := range g.people {
		x, y := walkPoint(v.from, v.at, v.walk, villagerStep)
		d.SetFillColor(core.RGB(villagerColors[i%len(villagerColors)])).BeginPath().RoundRect(x+3, y+2, tileSize-6, tileSize-3, 4).Fill()
		d.SetFillColor(core.RGB(0xfde7c8)).BeginPath().Ellipse(x+tileSize/2, y+5, 3.5, 3.5).Fill()
	}
	if g.mode == modeField {
		fx, fy := cellOrigin(g.facingCell())
		d.SetStrokeColor(core.RGBA(0xffffff, 0.7)).SetLineWidth(1).BeginPath().RoundRect(fx+0.5, fy+0.5, tileSize-1, tileSize-1, 2).Stroke()
	}
	px, py := walkPoint(g.from, g.pos, g.walk, stepTime)
	d.SetFillColor(core.RGB(0x2563eb)).BeginPath().RoundRect(px+3, py+2, tileSize-6, tileSize-3, 4).Fill()
	d.SetFillColor(core.RGB(0xfde7c8)).BeginPath().Ellipse(px+tileSize/2, py+5, 3.5, 3.5).Fill()
	dx, dy := g.facing.delta()
	d.SetFillColor(core.RGB(0x1e293b)).BeginPath().Ellipse(px+tileSize/2+float32(dx)*3, py+5+float32(dy)*2, 1.2, 1.2).Fill()
	if a := nightShade(g.clock.Minute); a > 0 {
		d.SetFillColor(core.RGBA(0x0b1030, a)).FillRect(0, mapTop, w, h-mapTop)
	}
}

// drawTile draws one tile of the map.
func drawTile(d *core.Drawing, c Cell, t byte) {
	x, y := cellOrigin(c)
	d.SetFillColor(core.RGB(tileColors[t])).FillRect(x, y, tileSize, tileSize)
	switch t {
	case tileFence:
		d.SetFillColor(core.RGB(0x8b6b43)).FillRect(x+6, y+2, 4, 12).FillRect(x, y+6, tileSize, 3)
	case tileTree:
		d.SetFillColor(core.RGB(0x6b4f2e)).FillRect(x+6, y+9, 4, 7)
		d.SetFillColor(core.RGB(0x2f6b2a)).BeginPath().Ellipse(x+8, y+7, 7, 6).Fill()
	case tileBed:
		d.SetFillColor(core.RGB(0xdc2626)).BeginPath().RoundRect(x+1, y+2, tileSize-2, tileSize-3, 3).Fill()
		d.SetFillColor(core.RGB(0xf8fafc)).BeginPath().RoundRect(x+3, y+3, tileSize-6, 4, 2).Fill()
	case tileBin:
		d.SetFillColor(core.RGB(0x9c6b30)).BeginPath().RoundRect(x+1, y+3, tileSize-2, tileSize-4, 2).Fill()
		d.SetFillColor(core.RGB(0x6b4423)).FillRect(x+1, y+3, tileSize-2, 3)
	case tileBench:
		d.SetFillColor(core.RGB(0x8b5e34)).FillRect(x+1, y+4, tileSize-2, 5).FillRect(x+2, y+9, 2, 6).FillRect(x+tileSize-4, y+9, 2, 6)
	case tileWater:
		d.SetFillColor(core.RGBA(0xffffff, 0.25)).FillRect(x+3, y+5, 6, 1).FillRect(x+8, y+11, 5, 1)
	}
}

// drawPlot draws tilled soil at c, darker when watered, with its crop.
func (g *Game) drawPlot(d *core.Drawing, c Cell, p *plot) {
	x, y := cellOrigin(c)
	soil := uint32(0x5e4027)
	if p.watered {
		soil = 0x3a2616
	}
	d.SetFillColor(core.RGB(soil)).FillRect(x+1, y+1, tileSize-2, tileSize-2)
	switch {
	case p.dead:
		d.SetFillColor(core.RGB(0x78716c)).FillRect(x+7, y+5, 2, 8)
	case p.crop != nil:
		def := g.c.crop(p.crop.Kind)
		if ripe(p.crop, def) {
			d.SetFillColor(core.RGB(0x3f8f2f)).FillRect(x+7, y+3, 2, 5)
			d.SetFillColor(core.RGB(produceColors[def.ID])).BeginPath().Ellipse(x+8, y+10, 5, 4).Fill()
			return
		}
		r := 1.5 + 4.5*float32(p.crop.Stage)/float32(def.Stages-1)
		d.SetFillColor(core.RGB(0x4ade80)).BeginPath().Ellipse(x+8, y+11-r/2, r, r).Fill()
	}
}

// nightShade returns how dark the farm is at minute of the day: clear by day, darkening through the evening and darkest at night.
func nightShade(minute int) float32 {
	const dusk, night, dawn = 17 * 60, 20 * 60, 6 * 60
	switch {
	case minute < dawn || minute >= night:
		return 0.5
	case minute < dusk:
		return 0
	}
	return 0.5 * float32(minute-dusk) / float32(night-dusk)
}
