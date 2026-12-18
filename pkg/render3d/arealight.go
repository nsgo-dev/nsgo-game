package render3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// AreaShape selects the outline of an [AreaLight] within its Width by Height bounds.
type AreaShape uint8

const (
	// AreaShapeRect is the full Width by Height rectangle.
	AreaShapeRect AreaShape = iota
	// AreaShapeDisk is the ellipse inscribed in the Width by Height rectangle: a disk when they are equal.
	AreaShapeDisk
)

// Area returns the emitting area of shape s with full extents width and height: width * height for [AreaShapeRect] and pi * width * height / 4 for [AreaShapeDisk].
func (s AreaShape) Area(width, height float32) float32 {
	if s == AreaShapeDisk {
		return math.Pi / 4 * width * height
	}
	return width * height
}

// AreaLight is a one-sided emitter centered on Position, emitting along Direction with width
// along Right and height along Right x Direction (matching local +X, +Y, -Z), shaped as Shape.
// Intensity is the same total luminous quantity as a [PointLight]'s, spread uniformly over
// the shape (radiance = Intensity / Shape.Area(Width, Height)), so a small area light seen from
// far away along its normal matches a point light of the same Intensity multiplied by the
// emitter's cosine.
//
// Convert an AreaLight into a clustered light with [ClusterLightFromArea].
type AreaLight struct {
	Position  math3d.Vec3
	Direction math3d.Vec3
	Right     math3d.Vec3
	Width     float32
	Height    float32
	// Shape is the emitter's outline; the zero value is [AreaShapeRect]. The rasterized paths ([ClusterLightFromArea], [NewAreaShadowAtlasTile]) shade an [AreaShapeDisk] as the rectangle of the same area and aspect ratio, which keeps its total power and footprint but squares its highlight; the lightmap tracer in render3d/lightbake samples the exact ellipse.
	Shape     AreaShape
	Color     math3d.Vec3
	Intensity float32
	Range     float32
	// LightMask selects which object render layers ([DrawItem.Layer], [scene3d.Node.Layer])
	// this light illuminates. Zero defaults to [scene3d.LayerAll].
	LightMask uint32
	// ShadowConeAngle is the half-angle in radians of the frustum a [SpotShadowAtlas] tile shadows this light through (see [NewAreaShadowAtlasTile]); surfaces outside it are lit unshadowed. Zero defaults to [DefaultAreaShadowConeAngle], and values above [MaxSpotShadowConeAngle] are clamped to it.
	ShadowConeAngle float32
}

// DefaultAreaShadowConeAngle is the shadow frustum half-angle (60 degrees) of an [AreaLight] whose ShadowConeAngle is zero: wide enough for the bright center of its cosine lobe while keeping shadow map texels small.
const DefaultAreaShadowConeAngle float32 = math.Pi / 3

// areaShadowCone returns l's shadow frustum half-angle in (0, MaxSpotShadowConeAngle].
func (l AreaLight) areaShadowCone() float32 {
	c := l.ShadowConeAngle
	if !finite(c) || c <= 0 {
		c = DefaultAreaShadowConeAngle
	}
	return min(c, MaxSpotShadowConeAngle)
}

// AreaShadowViewProj returns the [0, 1]-depth perspective view-projection matrix a [SpotShadowAtlas] tile renders area light light with: from the rectangle's center along its Direction, with a square field of view of twice its shadow cone angle (see [AreaLight.ShadowConeAngle]), from near to far, and tile U along Right and V along the rectangle's height so a [NewAreaShadowAtlasTile] kernel follows the rectangle's sides.
func AreaShadowViewProj(light AreaLight, near, far float32) math3d.Mat4 {
	dir, right := areaOrthonormalAxes(light.Direction, light.Right)
	view := math3d.LookAt(light.Position, light.Position.Add(dir), right.Cross(dir))
	return math3d.Perspective(2*light.areaShadowCone(), 1.0, near, far).Mul(view)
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
	if l.Shape > AreaShapeDisk {
		return fmt.Errorf("%w: area light shape %d is unknown", ErrInvalidLight, l.Shape)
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

// shadedSize returns the full extents of the rectangle the rasterized paths shade l as: Width and Height for a rectangle, and both scaled by sqrt(pi) / 2 for a disk so the rectangle keeps the ellipse's area and aspect ratio.
func (l AreaLight) shadedSize() (width, height float32) {
	if l.Shape == AreaShapeDisk {
		const k = 0.88622692545275801 // sqrt(pi) / 2
		return l.Width * k, l.Height * k
	}
	return l.Width, l.Height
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
