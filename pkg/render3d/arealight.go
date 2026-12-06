package render3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
)

// AreaLight is a one-sided rectangular emitter centered on Position, emitting along Direction
// with width along Right and height along Right x Direction (matching local +X, +Y, -Z).
// Intensity is the same total luminous quantity as a [PointLight]'s, spread uniformly over
// the rectangle (radiance = Intensity / (Width * Height)), so a small area light seen from far
// away along its normal matches a point light of the same Intensity multiplied by the emitter's
// cosine.
//
// Convert an AreaLight into a clustered light with [ClusterLightFromArea].
type AreaLight struct {
	Position  math3d.Vec3
	Direction math3d.Vec3
	Right     math3d.Vec3
	Width     float32
	Height    float32
	Color     math3d.Vec3
	Intensity float32
	Range     float32
	// LightMask selects which object render layers ([DrawItem.Layer], [scene3d.Node.Layer])
	// this light illuminates. Zero defaults to [scene3d.LayerAll].
	LightMask uint32
}

// EffectiveLightMask returns l.LightMask, defaulting zero to [scene3d.LayerAll].
func (l AreaLight) EffectiveLightMask() uint32 { return EffectiveLightMask(l.LightMask) }

// Validate reports whether l has a finite position, finite non-zero direction, finite right axis
// not collinear with direction, finite positive width and height, and finite non-negative color,
// intensity and range. Every error wraps [ErrInvalidLight].
func (l AreaLight) Validate() error {
	if !finite3(l.Position) {
		return fmt.Errorf("%w: area light position must be finite", ErrInvalidLight)
	}
	if !finite3(l.Direction) || l.Direction.LenSq() <= minLightDirLenSq {
		return fmt.Errorf("%w: area light direction must be finite and non-zero", ErrInvalidLight)
	}
	if !finite3(l.Right) || l.Right.LenSq() <= minLightDirLenSq {
		return fmt.Errorf("%w: area light right axis must be finite and non-zero", ErrInvalidLight)
	}
	dir := l.Direction.Norm()
	rightUnit := l.Right.Norm()
	perp := rightUnit.Sub(dir.Scale(rightUnit.Dot(dir)))
	if perp.LenSq() <= minLightDirLenSq {
		return fmt.Errorf("%w: area light right axis must not be collinear with direction", ErrInvalidLight)
	}
	if !finite(l.Width) || l.Width <= 0 || !finite(l.Height) || l.Height <= 0 {
		return fmt.Errorf("%w: area light size (%v, %v) must be finite and positive", ErrInvalidLight, l.Width, l.Height)
	}
	if !validLinearColor(l.Color) {
		return fmt.Errorf("%w: area light color must be finite and non-negative", ErrInvalidLight)
	}
	if !finite(l.Intensity) || l.Intensity < 0 {
		return fmt.Errorf("%w: area light intensity must be finite and non-negative", ErrInvalidLight)
	}
	if !finite(l.Range) || l.Range < 0 {
		return fmt.Errorf("%w: area light range must be finite and non-negative", ErrInvalidLight)
	}
	return nil
}

// areaOrthonormalAxes normalizes dir (defaulting zero to (0, -1, 0)) and orthonormalizes right
// against it, falling back to a deterministic perpendicular axis if right is zero or collinear.
func areaOrthonormalAxes(dir, right math3d.Vec3) (unitDir, unitRight math3d.Vec3) {
	if dir.LenSq() < minLightDirLenSq {
		unitDir = math3d.Vec3{Y: -1}
	} else {
		unitDir = dir.Norm()
	}
	var perp math3d.Vec3
	if right.LenSq() >= minLightDirLenSq {
		rUnit := right.Norm()
		perp = rUnit.Sub(unitDir.Scale(rUnit.Dot(unitDir)))
	}
	if perp.LenSq() < minLightDirLenSq {
		ref := math3d.Vec3{Y: 1}
		if math.Abs(float64(unitDir.Y)) > 0.9 {
			ref = math3d.Vec3{Z: -1}
		}
		perp = ref.Cross(unitDir)
	}
	return unitDir, perp.Norm()
}
