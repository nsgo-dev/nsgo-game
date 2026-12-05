// Package proctex generates deterministic procedural textures.
package proctex

import (
	"github.com/nsgo-dev/game/pkg/random"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
	"image"
	"image/color"
)

func Generate(p resource.ProceduralTexture) *image.NRGBA {
	size := p.Size
	if size == 0 {
		size = 256
	}
	scale := p.Scale
	if scale == 0 {
		if p.Kind == "noise" {
			scale = 4
		} else {
			scale = 8
		}
	}
	cols := make([]color.NRGBA, len(p.Colors))
	for i, s := range p.Colors {
		c, _ := core.ParseColor(s)
		r, g, b, a := c.RGBA()
		cols[i] = color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
	}
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	n := random.NewNoise(uint64(p.Seed))
	oct := p.Octaves
	if oct == 0 {
		oct = 4
	}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var t float64
			switch p.Kind {
			case "checker":
				t = float64((x/(size/int(scale)) + y/(size/int(scale))) % 2)
			case "gradient":
				if p.Direction == "vertical" {
					t = float64(y) / float64(size-1)
				} else {
					t = float64(x) / float64(size-1)
				}
			case "noise":
				t = (n.FBM2D(float64(x)/float64(size)*scale, float64(y)/float64(size)*scale, random.FractalConfig{Octaves: oct}) + 1) / 2
			}
			pos := t * float64(len(cols)-1)
			i := int(pos)
			if i >= len(cols)-1 {
				i = len(cols) - 2
			}
			f := pos - float64(i)
			a, b := cols[i], cols[i+1]
			out.SetNRGBA(x, y, color.NRGBA{uint8(float64(a.R)*(1-f) + float64(b.R)*f), uint8(float64(a.G)*(1-f) + float64(b.G)*f), uint8(float64(a.B)*(1-f) + float64(b.B)*f), 255})
		}
	}
	return out
}
