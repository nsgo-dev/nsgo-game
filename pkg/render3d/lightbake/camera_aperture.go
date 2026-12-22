package lightbake

import (
	"fmt"
	"math"
)

const (
	// MinApertureRatio is the smallest non-zero CameraAperture.Ratio RenderCamera accepts.
	MinApertureRatio = 0.01
	// MaxApertureRatio is the largest CameraAperture.Ratio RenderCamera accepts.
	MaxApertureRatio = 100
)

// CameraAperture is the shape of the lens opening [CameraRenderOptions.DepthOfField] blurs with. A small highlight behind the focal plane takes this shape, and one in front of it takes the shape turned by half a turn. The zero value is a round opening.
type CameraAperture struct {
	// Blades is the number of sides of a regular polygonal opening, 0 for a round one or at least 3. The polygon has the area of the round opening it replaces, so the depth of field's blur radius is that of the circle of equal area and the corners reach slightly beyond it.
	Blades int
	// BladeRotation turns the polygon counterclockwise in the image, in radians. At 0 the middle of one side faces right, as in Cycles. A round opening looks the same at any rotation.
	BladeRotation float64
	// Ratio is the height of the opening over its width, within MinApertureRatio..MaxApertureRatio; 0 uses 1. It divides the width and keeps the height, after BladeRotation, so 2 gives the bokeh of a 2x anamorphic lens, twice as tall as wide.
	Ratio float64
}

func (o *CameraRenderOptions) validateAperture() error {
	a := o.Aperture
	if a.Blades < 0 || a.Blades == 1 || a.Blades == 2 {
		return fmt.Errorf("lightbake: aperture blades %d must be 0 or at least 3", a.Blades)
	}
	if math.IsNaN(a.BladeRotation) || math.IsInf(a.BladeRotation, 0) {
		return fmt.Errorf("lightbake: aperture blade rotation %v must be finite", a.BladeRotation)
	}
	if a.Ratio != 0 && !(a.Ratio >= MinApertureRatio && a.Ratio <= MaxApertureRatio) {
		return fmt.Errorf("lightbake: aperture ratio %v must be within %v..%v (0 uses 1)", a.Ratio, MinApertureRatio, MaxApertureRatio)
	}
	if o.DepthOfField == nil && (a.Blades != 0 || (a.Ratio != 0 && a.Ratio != 1)) {
		return fmt.Errorf("lightbake: an aperture with %d blades and ratio %v needs DepthOfField", a.Blades, a.Ratio)
	}
	return nil
}

// apply shapes the round lens l.
func (a CameraAperture) apply(l *cameraLens) {
	if a.Ratio != 0 && a.Ratio != 1 {
		l.dx = l.dx.Scale(float32(1 / a.Ratio))
	}
	if a.Blades >= 3 {
		l.polygon = newLensPolygon(a.Blades, a.BladeRotation)
	}
}

// lensPolygon is a regular polygon with the area of the unit disk. The zero value stands for the unit disk itself.
type lensPolygon struct {
	sides, rotation float64
	// apothem is the distance from the center to a side and half is half a side's length.
	apothem, half float64
}

func newLensPolygon(blades int, rotation float64) lensPolygon {
	n := float64(blades)
	s, c := math.Sincos(math.Pi / n)
	// The circumradius that gives n triangles of area r*r*s*c the area pi.
	r := math.Sqrt(math.Pi / (n * s * c))
	return lensPolygon{sides: n, rotation: math.Mod(rotation, 2*math.Pi), apothem: r * c, half: r * s}
}

// rim returns the y and x coordinates of the point a fraction t in [0, 1) of the way around the rim. For uniform t, scaling the point by the square root of a second uniform number spreads it evenly over the opening: on a polygon t picks one of the equal triangles between the center and a side, and what is left of t a point on that side.
func (p *lensPolygon) rim(t float64) (y, x float64) {
	if p.sides == 0 {
		return math.Sincos(2 * math.Pi * t)
	}
	side, along := math.Modf(t * p.sides)
	s, c := math.Sincos(p.rotation + 2*math.Pi*side/p.sides)
	e := p.half * (2*along - 1)
	return p.apothem*s + e*c, p.apothem*c - e*s
}
