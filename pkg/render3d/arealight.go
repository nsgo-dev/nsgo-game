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
	// AreaShapeTube is a cylindrical/capsule segment emitter of length Width along Right and diameter Height (radius = Height * 0.5), radiating around its axis.
	AreaShapeTube
	// AreaShapeSphere is an omnidirectional spherical emitter of diameter Width (radius = Width * 0.5).
	AreaShapeSphere
)

// Area returns the emitting surface area of shape s with full extents width and height:
// width * height for [AreaShapeRect], pi * width * height / 4 for [AreaShapeDisk],
// pi * height * (width + height) for [AreaShapeTube] (capsule surface area), and
// pi * width * width for [AreaShapeSphere] (sphere surface area).
func (s AreaShape) Area(width, height float32) float32 {
	switch s {
	case AreaShapeDisk:
		return math.Pi / 4 * width * height
	case AreaShapeTube:
		return math.Pi * height * (width + height)
	case AreaShapeSphere:
		return math.Pi * width * width
	default:
		return width * height
	}
}

// AreaLight is an area emitter centered on Position, oriented along Direction with width
// along Right and height along Right x Direction (matching local +X, +Y, -Z), shaped as Shape.
// Intensity is the same total luminous quantity as a [PointLight]'s, spread uniformly over
// the shape, so a small area light seen from far away along its normal matches a point light
// of the same Intensity multiplied by the emitter's cosine (or matching the point light
// isotropically for [AreaShapeSphere]).
//
// Convert an AreaLight into a clustered light with [ClusterLightFromArea].
type AreaLight struct {
	Position  math3d.Vec3
	Direction math3d.Vec3
	Right     math3d.Vec3
	Width     float32
	Height    float32
	// Shape is the emitter's outline; the zero value is [AreaShapeRect].
	Shape AreaShape
	// TwoSided makes planar emitters ([AreaShapeRect], [AreaShapeDisk]) emit from both front and back faces instead of culling back-facing points. Ignored for omnidirectional shapes ([AreaShapeTube], [AreaShapeSphere]).
	TwoSided  bool
	Color     math3d.Vec3
	Intensity float32
	Range     float32
	// LightMask selects which object render layers ([DrawItem.Layer], [scene3d.Node.Layer])
	// this light illuminates. Zero defaults to [scene3d.LayerAll].
	LightMask uint32
	// SpecularCut is the share of its specular and clear coat reflections the light leaves out, in [0, 1]: 0 reflects it as its intensity gives, and 1 lights surfaces without a highlight, as a light inside a lamp whose glowing mesh is reflected already. It changes neither the diffuse light nor shadows.
	SpecularCut float32
	// ShadowConeAngle is the half-angle in radians of the frustum a [SpotShadowAtlas] tile shadows this light through (see [NewAreaShadowAtlasTile]); surfaces outside it are lit unshadowed. Zero defaults to [DefaultAreaShadowConeAngle], and values above [MaxSpotShadowConeAngle] are clamped to it.
	ShadowConeAngle float32
	// Projector is an optional 2D sRGB cookie texture uploaded with [TextureUpload.Projector] whose linear RGB modulates the area light's emitted radiance across its local (u, v) coordinates. Nil leaves the light unprojected.
	Projector *GPUTexture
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

// Validate reports whether l has valid finite position, axes, shape, positive size,
// non-negative color, intensity and range, and valid Projector when set. Every error wraps [ErrInvalidLight].
func (l AreaLight) Validate() error {
	if !finite3(l.Position) {
		return fmt.Errorf("%w: area light position must be finite", ErrInvalidLight)
	}
	if l.Shape > AreaShapeSphere {
		return fmt.Errorf("%w: area light shape %d is unknown", ErrInvalidLight, l.Shape)
	}
	if !validSpecularCut(l.SpecularCut) {
		return fmt.Errorf("%w: area light specular cut %v must be in [0, 1]", ErrInvalidLight, l.SpecularCut)
	}
	if !finite3(l.Direction) {
		return fmt.Errorf("%w: area light direction must be finite", ErrInvalidLight)
	}
	if !finite3(l.Right) {
		return fmt.Errorf("%w: area light right axis must be finite", ErrInvalidLight)
	}
	switch l.Shape {
	case AreaShapeSphere:
		if !finite(l.Width) || l.Width <= 0 || !finite(l.Height) || l.Height < 0 {
			return fmt.Errorf("%w: sphere area light size (%v, %v) must have finite positive width and non-negative height", ErrInvalidLight, l.Width, l.Height)
		}
	case AreaShapeTube:
		if l.Right.LenSq() <= minLightDirLenSq {
			return fmt.Errorf("%w: tube area light right axis must be finite and non-zero", ErrInvalidLight)
		}
		if !finite(l.Width) || l.Width <= 0 || !finite(l.Height) || l.Height <= 0 {
			return fmt.Errorf("%w: tube area light size (%v, %v) must be finite and positive", ErrInvalidLight, l.Width, l.Height)
		}
	default:
		if l.Direction.LenSq() <= minLightDirLenSq {
			return fmt.Errorf("%w: area light direction must be finite and non-zero", ErrInvalidLight)
		}
		if l.Right.LenSq() <= minLightDirLenSq {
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
	if l.Projector != nil {
		if !l.Projector.Valid() {
			return fmt.Errorf("%w: area light projector texture is not valid", ErrInvalidLight)
		}
		if !l.Projector.hasCookiePixels() {
			return fmt.Errorf("%w: area light projector texture has no CPU pixels; upload it with TextureUpload.Projector", ErrInvalidLight)
		}
	}
	return nil
}

// shadedSize returns the full extents used by [NewAreaShadowAtlasTile] and area-light packing:
// Width and Height for planar and tube emitters, and (Width, Width) for a sphere whose Height is zero.
func (l AreaLight) shadedSize() (width, height float32) {
	if l.Shape == AreaShapeSphere && l.Height <= 0 {
		return l.Width, l.Width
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
