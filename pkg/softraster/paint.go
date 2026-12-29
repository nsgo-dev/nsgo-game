package softraster

import (
	"image"
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// paint is what RenderOps fills or strokes with at the global alpha: one color, or a gradient.
type paint struct {
	r, g, b, a float64 // premultiplied, unless grad is set
	grad       *gradient
}

// gradient is a canvas gradient over the pixels of the image it is drawn into.
type gradient struct {
	*core.CanvasGradient
	alpha float64
	inv   affine // from pixels to gradient space
}

func solidPaint(c core.Color, alpha float64) paint {
	r, g, b, a := premulFromColor(c, alpha)
	return paint{r: r, g: g, b: b, a: a}
}

// newPaint returns the paint of g, or of c when g is nil, for a shape drawn under the transform m. A gradient without a direction, such as one between two equal points, paints nothing, as on the web's canvas.
func newPaint(c core.Color, g *core.CanvasGradient, alpha float64, m affine) paint {
	if g == nil {
		return solidPaint(c, alpha)
	}
	visible := false
	for _, s := range g.Stops {
		visible = visible || s.Color&0xff != 0
	}
	switch {
	case g.Conic:
	case g.Radial:
		if g.R1 == g.R2 && (g.R1 == 0 || g.X1 == g.X2 && g.Y1 == g.Y2) {
			visible = false
		}
	case g.X1 == g.X2 && g.Y1 == g.Y2:
		visible = false
	}
	if !visible || alpha <= 0 {
		return paint{}
	}
	t := g.Matrix()
	inv, ok := m.mul(affine{a: float64(t[0]), b: float64(t[1]), c: float64(t[2]), d: float64(t[3]), e: float64(t[4]), f: float64(t[5])}).invert()
	if !ok {
		return paint{}
	}
	return paint{grad: &gradient{CanvasGradient: g, alpha: alpha, inv: inv}}
}

func (p paint) visible() bool {
	return p.grad != nil || p.a > 0
}

// shifted returns p for an image whose pixels are translated by shift.
func (p paint) shifted(shift affine) paint {
	if p.grad == nil {
		return p
	}
	g := *p.grad
	g.inv = g.inv.mul(affine{a: 1, d: 1, e: -shift.e, f: -shift.f})
	return paint{grad: &g}
}

// blend composites p onto the pixel (x, y) of dst as much as coverage, from 0 to 1, says.
func (p paint) blend(dst *image.RGBA, clip *clipMask, x, y int, coverage float64, composite core.CompositeOp) {
	r, g, b, a := p.r, p.g, p.b, p.a
	if p.grad != nil {
		r, g, b, a = premulFromColor(p.grad.at(x, y), p.grad.alpha)
	}
	blend(dst, clip, x, y, r*coverage, g*coverage, b*coverage, a*coverage, composite)
}

// at returns the color of the pixel (x, y), transparent where the gradient does not reach. Products are rounded before they are added, so no platform fuses them and the pixels are the same everywhere.
func (g *gradient) at(x, y int) core.Color {
	px, py := float64(x)+0.5, float64(y)+0.5
	qx := float64(g.inv.a*px) + float64(g.inv.c*py) + g.inv.e - float64(g.X1)
	qy := float64(g.inv.b*px) + float64(g.inv.d*py) + g.inv.f - float64(g.Y1)
	dx, dy := float64(g.X2)-float64(g.X1), float64(g.Y2)-float64(g.Y1)
	var t float64
	switch {
	case g.Conic:
		t = (math.Atan2(qy, qx) - float64(g.Angle)) / (2 * math.Pi)
		t -= math.Floor(t)
	case g.Radial:
		var ok bool
		if t, ok = radialOffset(qx, qy, dx, dy, float64(g.R1), float64(g.R2)-float64(g.R1)); !ok {
			return core.Transparent
		}
	default:
		t = (float64(qx*dx) + float64(qy*dy)) / (float64(dx*dx) + float64(dy*dy))
	}
	if math.IsNaN(t) {
		return core.Transparent
	}
	return g.At(t)
}

// radialOffset returns the largest t whose circle, centered at t*(dx, dy) with the radius r0 + t*dr, passes through (x, y) without a negative radius, as the web's createRadialGradient has it.
func radialOffset(x, y, dx, dy, r0, dr float64) (float64, bool) {
	a := float64(dx*dx) + float64(dy*dy) - float64(dr*dr)
	b := float64(x*dx) + float64(y*dy) + float64(r0*dr)
	c := float64(x*x) + float64(y*y) - float64(r0*r0)
	if a == 0 {
		if b == 0 {
			return 0, false
		}
		t := c / (2 * b)
		return t, r0+float64(t*dr) >= 0
	}
	disc := float64(b*b) - float64(a*c)
	if disc < 0 {
		return 0, false
	}
	root := math.Sqrt(disc)
	t, u := (b+root)/a, (b-root)/a
	if t < u {
		t, u = u, t
	}
	if r0+float64(t*dr) >= 0 {
		return t, true
	}
	return u, r0+float64(u*dr) >= 0
}
