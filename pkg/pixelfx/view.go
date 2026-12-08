package pixelfx

import (
	"image"
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// Image holds a frame's picture as an NSGo image source: Set composites a frame over transparency into its pixels, premultiplied as core.ImageSource.Pixels wants them, and steps its version, so a core.Image, a canvas or a shader shows each new frame in place. The zero Image is ready to use.
type Image struct {
	img     *image.RGBA
	version uint64
}

// Set composites f into the image and returns its source.
func (im *Image) Set(f *Frame) core.ImageSource {
	if im.img == nil || im.img.Rect.Dx() != f.W || im.img.Rect.Dy() != f.H {
		im.img = image.NewRGBA(image.Rect(0, 0, f.W, f.H))
	}
	n := f.W * f.H
	if n > 0 {
		colors := f.Color[:n]
		lights := f.Light[:n]
		pix := im.img.Pix[:n*4]
		for i := range n {
			c := colors[i]
			l := lights[i] & 0xffffff
			j := i * 4
			if c == 0 && l == 0 {
				pix[j], pix[j+1], pix[j+2], pix[j+3] = 0, 0, 0, 0
				continue
			}
			ca := c >> 24
			if l == 0 {
				switch ca {
				case 0:
					pix[j], pix[j+1], pix[j+2], pix[j+3] = 0, 0, 0, 0
				case 255:
					pix[j], pix[j+1], pix[j+2], pix[j+3] = byte(c), byte(c>>8), byte(c>>16), 255
				default:
					pix[j] = uint8(((c&255)*ca + 127) / 255)
					pix[j+1] = uint8((((c>>8)&255)*ca + 127) / 255)
					pix[j+2] = uint8((((c>>16)&255)*ca + 127) / 255)
					pix[j+3] = byte(ca)
				}
				continue
			}
			if ca == 255 {
				r := (c & 255) + (l & 255)
				if r > 255 {
					r = 255
				}
				g := ((c >> 8) & 255) + ((l >> 8) & 255)
				if g > 255 {
					g = 255
				}
				b := ((c >> 16) & 255) + ((l >> 16) & 255)
				if b > 255 {
					b = 255
				}
				pix[j], pix[j+1], pix[j+2], pix[j+3] = byte(r), byte(g), byte(b), 255
				continue
			}
			r, g, b, a := float64(c&255), float64((c>>8)&255), float64((c>>16)&255), float64(ca)
			lr, lg, lb := float64(l&255), float64((l>>8)&255), float64((l>>16)&255)
			pa := a / 255
			pr, pg, pb := r*pa+lr, g*pa+lg, b*pa+lb
			na := math.Min(1, math.Max(pa, math.Max(lr, math.Max(lg, lb))/255))
			if na > 0 {
				r, g, b, a = math.Min(255, pr/na), math.Min(255, pg/na), math.Min(255, pb/na), na*255
			}
			ab := uint32(clampByte(a))
			switch ab {
			case 0:
				pix[j], pix[j+1], pix[j+2], pix[j+3] = 0, 0, 0, 0
			case 255:
				pix[j], pix[j+1], pix[j+2], pix[j+3] = clampByte(r), clampByte(g), clampByte(b), 255
			default:
				pix[j] = uint8((uint32(clampByte(r))*ab + 127) / 255)
				pix[j+1] = uint8((uint32(clampByte(g))*ab + 127) / 255)
				pix[j+2] = uint8((uint32(clampByte(b))*ab + 127) / 255)
				pix[j+3] = uint8(ab)
			}
		}
	}
	im.version++
	return im.Source()
}

// Source returns the image's source as last Set, the zero source before then.
func (im *Image) Source() core.ImageSource {
	if im.img == nil {
		return core.ImageSource{}
	}
	b := im.img.Rect
	return core.ImageSource{Pixels: im.img, Version: im.version, Size: core.Size{Width: core.Points(b.Dx()), Height: core.Points(b.Dy())}}
}

// DrawScaled draws src at (x, y) scaled by scale with smoothing off, so pixel art stays crisp; src must say its Size.
func DrawScaled(d *core.Drawing, src core.ImageSource, x, y, scale float32) {
	w, h := float32(src.Size.Width)*scale, float32(src.Size.Height)*scale
	d.Save().SetImageSmoothing(false).DrawImageIn(src, x, y, w, h).Restore()
}

// View is a canvas that draws an effect's frames scaled up without smoothing: Source returns the picture to show (an Image's, usually), read again whenever a signal it reads changes, and Scale is how many points each pixel takes (1 when 0): any scale works, and a whole number keeps every pixel the same size.
type View struct {
	Source func() core.ImageSource
	Scale  float32
	// Class is Tailwind CSS classes and Style the style, as core.Canvas's.
	Class string
	Style core.Style
	// Label names what the view shows for assistive technology.
	Label string
}

// Render implements core.Node.
func (v View) Render(*core.Scope) core.Node {
	scale := v.Scale
	if scale == 0 {
		scale = 1
	}
	src := v.Source
	return core.Canvas{
		Class: v.Class,
		Style: v.Style,
		Label: v.Label,
		Draw: func(d *core.Drawing, _ core.Size) {
			if src == nil {
				return
			}
			s := src()
			if s.Pixels == nil && s.URI == "" && len(s.Data) == 0 {
				return
			}
			DrawScaled(d, s, 0, 0, scale)
		},
	}
}
