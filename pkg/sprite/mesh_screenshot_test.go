package sprite_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	_ "github.com/nsgo-dev/nsgo" // link the test host so -target macos captures real screenshots
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const (
	shotWidth  = 1440
	shotHeight = 900
	shotBG     = 0x10141c
)

func shotRopePoints() []math2d.Vec2 {
	points := make([]math2d.Vec2, 0, 10)
	for i := 0; i <= 9; i++ {
		x := 100 + float32(i)*140
		y := 250 + 110*float32(math.Sin(float64(i)*0.7))
		points = append(points, math2d.Vec2{X: x, Y: y})
	}
	return points
}

func shotTerrainPoints() []math2d.Vec2 {
	return []math2d.Vec2{
		{X: 80, Y: 620}, {X: 240, Y: 570}, {X: 400, Y: 610}, {X: 560, Y: 545},
		{X: 720, Y: 600}, {X: 880, Y: 550}, {X: 1040, Y: 610}, {X: 1200, Y: 565},
		{X: 1360, Y: 600}, {X: 1360, Y: 860}, {X: 80, Y: 860},
	}
}

// ropeTexture draws a woven rope: diagonal light and dark strands over a warm base.
func ropeTexture() core.ImageSource {
	const w, h = 96, 32
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			base := uint8(150 + 40*((x+y/4)%3))
			stripe := (x/8 + y/8) % 2
			r := uint8(210)
			g := base
			b := uint8(90 + 40*stripe)
			if (x+y)%6 < 2 {
				r, g, b = 110, 80, 40
			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return core.ImageSource{Pixels: img, Size: core.Size{Width: w, Height: h}}
}

// terrainTexture paints grass with deterministic patches.
func terrainTexture() core.ImageSource {
	const w, h = 256, 256
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			patch := uint8(0)
			if ((x/16)*7+(y/16)*13)%5 < 2 {
				patch = 30
			}
			g := uint8(120 + patch + uint8((x*3+y*5)%17))
			r := uint8(40 + patch/2)
			b := uint8(50 + patch/3)
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return core.ImageSource{Pixels: img, Size: core.Size{Width: w, Height: h}}
}

func shotBackground(d *core.Drawing) {
	d.SetFillColor(core.RGB(shotBG)).FillRect(0, 0, shotWidth, shotHeight)
	// Subtle vignette bands so the screenshot reads as a scene, not a flat swatch.
	for i := 0; i < 6; i++ {
		alpha := float32(0.05)
		d.SetFillColor(core.RGBA(0x304060, alpha))
		d.FillRect(0, float32(600+i*50), shotWidth, 50)
	}
}

// drawRopeBefore draws the rope as a plain canvas stroke, the only thick line
// the engine could draw before this change.
func drawRopeBefore(d *core.Drawing) {
	points := shotRopePoints()
	d.Save()
	d.SetStrokeColor(core.RGB(0xe0a050)).SetLineWidth(28)
	d.BeginPath()
	for i, p := range points {
		if i == 0 {
			d.MoveTo(p.X, p.Y)
		} else {
			d.LineTo(p.X, p.Y)
		}
	}
	d.Stroke()
	d.Restore()
}

func drawTerrainBefore(d *core.Drawing) {
	points := shotTerrainPoints()
	d.Save()
	d.SetFillColor(core.RGB(0x2f6b3a))
	d.BeginPath()
	for i, p := range points {
		if i == 0 {
			d.MoveTo(p.X, p.Y)
		} else {
			d.LineTo(p.X, p.Y)
		}
	}
	d.ClosePath().Fill()
	d.SetStrokeColor(core.RGB(0x1c4424)).SetLineWidth(3).Stroke()
	d.Restore()
}

func ropeLine() *sprite.Line {
	points := shotRopePoints()
	return &sprite.Line{
		Points:      points,
		Width:       30,
		Color:       core.RGB(0xf0c070),
		Gradient:    []sprite.ColorStop{{T: 0, Color: core.RGB(0xfff0b0)}, {T: 1, Color: core.RGB(0xd07030)}},
		Texture:     ropeTexture(),
		TextureMode: sprite.LineTextureTile,
		Joint:       sprite.LineJointRound,
		BeginCap:    sprite.LineCapRound,
		EndCap:      sprite.LineCapRound,
	}
}

func terrainPolygon() *sprite.Polygon {
	points := shotTerrainPoints()
	uv := make([]math2d.Vec2, len(points))
	for i, p := range points {
		uv[i] = math2d.Vec2{X: (p.X - 80) / 5, Y: (p.Y - 545) * 0.8}
	}
	return &sprite.Polygon{
		Points:  points,
		Texture: terrainTexture(),
		UV:      uv,
	}
}

func shotCanvas(draw func(d *core.Drawing)) core.Node {
	return core.Canvas{
		Style: core.Style{Width: core.Pt(shotWidth), Height: core.Pt(shotHeight)},
		Draw: func(d *core.Drawing, _ core.Size) {
			shotBackground(d)
			draw(d)
		},
	}
}

func startShot(t *testing.T, draw func(d *core.Drawing)) *nsgotest.App {
	t.Helper()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shotCanvas(draw)
	}, nsgotest.Size(shotWidth, shotHeight))
	app.Settle()
	return app
}

// TestMesh2DRopeScreenshots captures the textured rope after the change beside
// the same path drawn as a plain canvas stroke before it.
func TestMesh2DRopeScreenshots(t *testing.T) {
	before := startShot(t, drawRopeBefore)
	before.Screenshot("rope-before")
	after := startShot(t, func(d *core.Drawing) {
		ropeLine().Draw(d)
	})
	after.Screenshot("rope-after")
}

// TestMesh2DTerrainScreenshots captures the textured terrain fill after the
// change beside the same outline filled with a flat canvas color before it.
func TestMesh2DTerrainScreenshots(t *testing.T) {
	before := startShot(t, drawTerrainBefore)
	before.Screenshot("terrain-before")
	after := startShot(t, func(d *core.Drawing) {
		terrainPolygon().Draw(d)
	})
	after.Screenshot("terrain-after")
}
