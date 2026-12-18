package main

import (
	"image"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// Projectiles are drawn in code into one sprite sheet at startup, while the map tiles live in tilesets/ground.png. Replace makeAtlas with sprite.LoadAtlas when you add projectile art.

// projectileSize is the edge of a projectile frame in pixels.
const projectileSize = 12

// makeAtlas draws one projectile frame for each tower's pattern, in the tower's color, into one sprite sheet.
func makeAtlas(d *Data) *sprite.Atlas {
	var shots []string
	shotColor := map[string]color.NRGBA{}
	for _, t := range d.Towers.Towers {
		// LoadData checked that every tower's pattern exists and names a frame.
		p, _ := d.Projectiles.Pattern(t.Pattern)
		if _, ok := shotColor[p.Frame]; !ok {
			shots = append(shots, p.Frame)
			shotColor[p.Frame] = nrgba(t.Color)
		}
	}
	width := max(projectileSize, projectileSize*len(shots))
	sheet := image.NewRGBA(image.Rect(0, 0, width, projectileSize))
	atlas := &sprite.Atlas{Frames: map[string]sprite.Frame{}}
	for i, name := range shots {
		x := i * projectileSize
		drawProjectile(sheet, x, shotColor[name])
		atlas.Frames[name] = sprite.Frame{Name: name, X: float32(x), W: projectileSize, H: projectileSize, Width: float32(projectileSize), Height: float32(projectileSize)}
	}
	atlas.Image = core.ImageSource{Pixels: sheet}
	return atlas
}

// drawProjectile paints a glowing orb in c into dst at column x.
func drawProjectile(dst *image.RGBA, x int, c color.NRGBA) {
	center := float64(projectileSize-1) / 2
	radius := float64(projectileSize) / 2
	for py := range projectileSize {
		for px := range projectileSize {
			d := math.Hypot(float64(px)-center, float64(py)-center) / radius
			if d > 1 {
				continue
			}
			p := c
			if d < 0.4 {
				p = color.NRGBA{0xff, 0xff, 0xff, 0xff}
			} else {
				p.A = uint8(255 * min(1, (1-d)*2.2))
			}
			dst.Set(x+px, py, p)
		}
	}
}

// nrgba returns the CSS color s, which Validate accepted, as a color.NRGBA.
func nrgba(s string) color.NRGBA {
	c, _ := core.ParseColor(s)
	// A core.Color holds red, green, blue and alpha from the high byte down.
	return color.NRGBA{R: uint8(c >> 24), G: uint8(c >> 16), B: uint8(c >> 8), A: uint8(c)}
}
