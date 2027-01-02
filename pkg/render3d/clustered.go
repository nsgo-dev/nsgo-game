package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Defaults and buffer layout constants for clustered forward lighting.
const (
	// DefaultClusterTilesX is the default number of horizontal screen-space tiles.
	DefaultClusterTilesX = 16
	// DefaultClusterTilesY is the default number of vertical screen-space tiles.
	DefaultClusterTilesY = 9
	// DefaultClusterSlicesZ is the default number of logarithmic view-space depth slices.
	DefaultClusterSlicesZ = 24
	// DefaultClusterMaxLights is the default storage-buffer light capacity in clustered mode.
	DefaultClusterMaxLights = 512
	// DefaultMaxLightsPerCluster is the default maximum number of lights recorded per cluster cell.
	DefaultMaxLightsPerCluster = 64
	// DefaultFallbackMaxLights is the default uniform-buffer light cap for mobile / WebGL 2 / GLES 3.0 fallback.
	DefaultFallbackMaxLights = 16

	// MaxClusterSlicesZ is the maximum depth slice count supported by the uniform split-depth table (65 slice boundaries packed into 17 vec4<f32> entries).
	MaxClusterSlicesZ = 64
	// MaxFallbackLights is the uniform-buffer array capacity of [ClusteredFallbackWGSL].
	MaxFallbackLights = 16

	// MaxClusterLights is the largest [ClusterConfig.MaxLights] accepted.
	MaxClusterLights = 1 << 16
	// MaxClusterIndexEntries bounds TilesX * TilesY * SlicesZ * MaxLightsPerCluster, the number of light-index slots [ClusterGrid] preallocates (64 MiB of uint32 indices).
	MaxClusterIndexEntries = 1 << 24

	// ClusterLightGPUSize is the byte size of one GPU light record (4 vec4<f32> + 1 vec4<u32> + 1 mat4x4<f32> + 1 vec4<f32>, 16-byte aligned in both std140 and std430).
	ClusterLightGPUSize = 160
	// clusterParamsHeaderSize is the dynamic per-frame prefix of ClusterParams: grid_info (16) + viewport_depth (16) + 17*vec4 slice_depths (272) = 304 bytes.
	clusterParamsHeaderSize = 304
	// ClusterParamsUniformSize is the total byte size of the clustered-path ClusterParams uniform block at [LightGroup] binding 3: 304-byte header + 6144-byte static 16x16 LTC lookup table = 6448 bytes.
	ClusterParamsUniformSize = clusterParamsHeaderSize + ltcUniformByteSize
	// ClusterCellGPUSize is the byte size of one cluster cell offset/count entry (vec4<u32>, 16-byte aligned across all backends).
	ClusterCellGPUSize = 16
	// clusterFallbackHeaderSize is the dynamic per-frame prefix of FallbackLightUniform: info (16) + 16*ClusterLightGPUSize (2560) = 2576 bytes.
	clusterFallbackHeaderSize = 16 + MaxFallbackLights*ClusterLightGPUSize
	// ClusteredFallbackUniformSize is the total byte size of the fallback uniform block at [LightGroup] binding 3: 2576-byte header + 6144-byte static 16x16 LTC lookup table = 8720 bytes.
	ClusteredFallbackUniformSize = clusterFallbackHeaderSize + ltcUniformByteSize

	// ClusterRangeCutoff is the radiance below which [ClusterLightFromPoint] and [ClusterLightFromSpot] treat a light with Range 0 (unbounded, the glTF default) as finished: the derived range is sqrt(Intensity * max(Color) / ClusterRangeCutoff).
	ClusterRangeCutoff = 1.0 / 256

	clusterMinStorageBindingBytes = 64 * 1024
	minClusterLightRange          = 1e-3
)

// Sentinel errors returned for invalid clustered lighting configuration or light data.
var (
	// ErrInvalidClusterConfig is wrapped by every error [ClusterConfig.Validate], [NewClusterGrid], and [NewClusteredLightSystem] return for malformed cluster settings.
	ErrInvalidClusterConfig = errors.New("render3d: invalid cluster config")
	// ErrInvalidClusterLight is wrapped by every error [ClusterLight.Validate] returns for malformed light data.
	ErrInvalidClusterLight = errors.New("render3d: invalid cluster light")
)

// ClusterLightKind selects the emission geometry of a [ClusterLight].
type ClusterLightKind uint32

const (
	// ClusterLightPoint radiates isotropically within Range.
	ClusterLightPoint ClusterLightKind = 0
	// ClusterLightSpot radiates within a cone around Direction with smooth inner-to-outer angular attenuation.
	ClusterLightSpot ClusterLightKind = 1
	// ClusterLightArea is an area light (rectangle, disk/ellipse, tube, or sphere selected by Shape) centered on Position, oriented along Direction with half-extents HalfWidth along Right and HalfHeight along Right x Direction.
	ClusterLightArea ClusterLightKind = 2
)

// ClusterLight is the record [ClusterGrid] bins and [ClusteredLightSystem] uploads for one local point, spot or area light in world space. Build it from a [PointLight], [SpotLight] or [AreaLight] with [ClusterLightFromPoint], [ClusterLightFromSpot] or [ClusterLightFromArea], or directly with [NewPointClusterLight], [NewSpotClusterLight] and [NewAreaClusterLight].
//
// Distance falloff for point and spot lights is [PointLightAttenuation] with Range, and spot lights also multiply by [SpotConeAttenuation], so they shade identically to the [PointLight] or [SpotLight] they came from. Rectangular and disk area lights use horizon-clipped Lambertian diffuse and Heitz et al. Linearly Transformed Cosines (LTC) specular; tube and sphere area lights use analytical diffuse and representative-point specular with roughness energy normalization, all multiplied by the smooth range window evaluated from the closest point on the emitter. Unlike [PointLight], [SpotLight] and [AreaLight], Range must be positive: clustering needs a bounding sphere, so a light with Range 0 (unbounded) is refused by [ClusterLight.Validate] and [ClusteredLightSystem.Update]; the converters derive a range for it from [ClusterRangeCutoff].
type ClusterLight struct {
	Kind      ClusterLightKind
	Position  math3d.Vec3
	Range     float32
	Color     math3d.Vec3
	Intensity float32
	// Direction is the world-space emission axis for [ClusterLightSpot] and [ClusterLightArea]. Normalized automatically; zero defaults to (0, -1, 0).
	Direction math3d.Vec3
	// Up is the optional world-space up axis orienting a [ClusterLightSpot] projector cookie around Direction (right is Direction x Up, top follows Up projected perpendicular to Direction). Zero, non-finite, or collinear values fall back to (0, 1, 0), or (0, 0, 1) when |unitDir.Y| > 0.99.
	Up math3d.Vec3
	// InnerConeCos and OuterConeCos are cos(innerHalfAngle) and cos(outerHalfAngle) for [ClusterLightSpot] with 1 >= InnerConeCos >= OuterConeCos >= -1.
	InnerConeCos float32
	OuterConeCos float32
	// Right is the world-space width axis (or tube length axis) for [ClusterLightArea], orthonormalized against Direction; the height axis is Right x Direction.
	Right math3d.Vec3
	// HalfWidth and HalfHeight are the half-extents of a [ClusterLightArea] (half-width and half-height for rect/disk, half-length and radius for tube, radius for sphere).
	HalfWidth  float32
	HalfHeight float32
	// Shape selects the emitter geometry of a [ClusterLightArea] (zero is [AreaShapeRect]).
	Shape AreaShape
	// TwoSided makes planar [ClusterLightArea] emitters ([AreaShapeRect], [AreaShapeDisk]) emit from both front and back faces instead of culling back-facing points.
	TwoSided bool
	// LightMask selects which object render layers ([DrawItem.Layer], [scene3d.Node.Layer])
	// this local light illuminates. Zero defaults to [scene3d.LayerAll] (#1370).
	LightMask uint32
	// SpecularCut is the share of its specular and clear coat reflections the light leaves out, in [0, 1]: 0 reflects it as its intensity gives, and 1 lights surfaces without a highlight, as a light inside a lamp whose glowing mesh is reflected already. It changes neither the diffuse light nor shadows.
	SpecularCut float32
	// ShadowTile selects which [SpotShadowAtlas] tile (0..MaxShadowedSpotLights-1) shadows this [ClusterLightSpot] or [ClusterLightArea], or which [PointShadowAtlas] tile (0..MaxShadowedPointLights-1) shadows this [ClusterLightPoint], or -1 for unshadowed; an area light's tile comes from [NewAreaShadowAtlasTile]. The constructors and converters initialize it to -1.
	ShadowTile int32
	// Rotation is the optional world-space orientation of a [ClusterLightPoint] (unit quaternion; zero defaults to identity), orienting a point light's cubemap [ClusterLight.Projector].
	Rotation math3d.Quat
	// Projector is an optional sRGB cookie texture: a 2D texture for [ClusterLightSpot] or [ClusterLightArea], or a cubemap strip/cross (6x1, 1x6, 4x3, or 3x4) for [ClusterLightPoint]. Nil leaves the light unprojected.
	Projector *GPUTexture
}

// EffectiveLightMask returns l.LightMask, defaulting zero to [scene3d.LayerAll].
func (l ClusterLight) EffectiveLightMask() uint32 { return EffectiveLightMask(l.LightMask) }

// ClusterLightFromPoint validates l and converts it to a [ClusterLightPoint]. When l.Range is 0 (unbounded), the range is derived as sqrt(Intensity * max(Color) / [ClusterRangeCutoff]), where the light's unwindowed radiance falls to the cutoff; the windowed falloff then reaches exactly zero there instead of trailing off forever. Errors wrap [ErrInvalidLight].
func ClusterLightFromPoint(l PointLight) (ClusterLight, error) {
	if err := l.Validate(); err != nil {
		return ClusterLight{}, err
	}
	cl := NewPointClusterLight(l.Position, l.Color, l.Intensity, clusterRange(l.Range, l.Color, l.Intensity))
	cl.LightMask, cl.SpecularCut = l.LightMask, l.SpecularCut
	cl.Rotation = l.Rotation
	cl.Projector = l.Projector
	return cl, nil
}

// ClusterLightFromSpot validates l and converts it to a [ClusterLightSpot] with the same cone, deriving a range for Range 0 as [ClusterLightFromPoint] does. Errors wrap [ErrInvalidLight].
func ClusterLightFromSpot(l SpotLight) (ClusterLight, error) {
	if err := l.Validate(); err != nil {
		return ClusterLight{}, err
	}
	dir, _ := spotUnitDirection(l)
	return ClusterLight{
		Kind:         ClusterLightSpot,
		Position:     l.Position,
		Range:        clusterRange(l.Range, l.Color, l.Intensity),
		Color:        l.Color,
		Intensity:    l.Intensity,
		Direction:    dir,
		Up:           l.Up,
		InnerConeCos: float32(math.Cos(float64(l.InnerConeAngle))),
		OuterConeCos: float32(math.Cos(float64(l.OuterConeAngle))),
		LightMask:    l.LightMask,
		SpecularCut:  l.SpecularCut,
		ShadowTile:   -1,
		Projector:    l.Projector,
	}, nil
}

// ClusterLightFromArea validates l and converts it to a [ClusterLightArea], preserving its Shape, TwoSided flag, and Projector texture, and deriving a range for Range 0 as [ClusterLightFromPoint] does. Errors wrap [ErrInvalidLight].
func ClusterLightFromArea(l AreaLight) (ClusterLight, error) {
	if err := l.Validate(); err != nil {
		return ClusterLight{}, err
	}
	var dir, right math3d.Vec3
	if l.Shape == AreaShapeTube {
		dir, right = tubeOrthonormalAxes(l.Direction, l.Right)
	} else {
		dir, right = areaOrthonormalAxes(l.Direction, l.Right)
	}
	w, h := l.shadedSize()
	return ClusterLight{
		Kind:        ClusterLightArea,
		Position:    l.Position,
		Range:       clusterRange(l.Range, l.Color, l.Intensity),
		Color:       l.Color,
		Intensity:   l.Intensity,
		Direction:   dir,
		Right:       right,
		HalfWidth:   w * 0.5,
		HalfHeight:  h * 0.5,
		Shape:       l.Shape,
		TwoSided:    l.TwoSided,
		LightMask:   l.LightMask,
		SpecularCut: l.SpecularCut,
		ShadowTile:  -1,
		Projector:   l.Projector,
	}, nil
}

// tubeOrthonormalAxes normalizes right (the tube's primary axis, defaulting zero to (1, 0, 0))
// and orthonormalizes dir perpendicular to right.
func tubeOrthonormalAxes(dir, right math3d.Vec3) (unitDir, unitRight math3d.Vec3) {
	if right.LenSq() < minLightDirLenSq {
		unitRight = math3d.Vec3{X: 1}
	} else {
		unitRight = right.Norm()
	}
	var perp math3d.Vec3
	if dir.LenSq() >= minLightDirLenSq {
		dUnit := dir.Norm()
		perp = dUnit.Sub(unitRight.Scale(dUnit.Dot(unitRight)))
	}
	if perp.LenSq() < minLightDirLenSq {
		ref := math3d.Vec3{Y: -1}
		if math.Abs(float64(unitRight.Y)) > 0.9 {
			ref = math3d.Vec3{Z: -1}
		}
		perp = ref.Sub(unitRight.Scale(ref.Dot(unitRight)))
	}
	return perp.Norm(), unitRight
}

// clusterRange returns lightRange when it is positive, and otherwise the distance at which intensity * max(color) / d^2 falls to [ClusterRangeCutoff], at least minClusterLightRange.
func clusterRange(lightRange float32, color math3d.Vec3, intensity float32) float32 {
	if lightRange > 0 {
		return lightRange
	}
	power := float64(intensity) * float64(max(color.X, color.Y, color.Z))
	return max(float32(math.Sqrt(power/ClusterRangeCutoff)), minClusterLightRange)
}

// NewPointClusterLight returns a [ClusterLightPoint] with finite range and linear RGB color.
func NewPointClusterLight(pos, color math3d.Vec3, intensity, lightRange float32) ClusterLight {
	return ClusterLight{
		Kind:       ClusterLightPoint,
		Position:   pos,
		Range:      lightRange,
		Color:      color,
		Intensity:  intensity,
		ShadowTile: -1,
	}
}

// NewSpotClusterLight returns a [ClusterLightSpot] aiming along dir with inner and outer cone half-angles in radians (clamped so 0 <= inner <= outer <= pi).
func NewSpotClusterLight(pos, dir, color math3d.Vec3, intensity, lightRange, innerConeRad, outerConeRad float32) ClusterLight {
	if dir.LenSq() < 1e-12 {
		dir = math3d.Vec3{Y: -1}
	} else {
		dir = dir.Norm()
	}
	if innerConeRad < 0 {
		innerConeRad = 0
	}
	if outerConeRad < innerConeRad {
		outerConeRad = innerConeRad
	}
	if outerConeRad > math.Pi {
		outerConeRad = math.Pi
	}
	return ClusterLight{
		Kind:         ClusterLightSpot,
		Position:     pos,
		Range:        lightRange,
		Color:        color,
		Intensity:    intensity,
		Direction:    dir,
		InnerConeCos: float32(math.Cos(float64(innerConeRad))),
		OuterConeCos: float32(math.Cos(float64(outerConeRad))),
		ShadowTile:   -1,
	}
}

// NewAreaClusterLight returns a [ClusterLightArea] centered at pos emitting along dir with full rectangle dimensions width (along right) and height (along right x dir).
func NewAreaClusterLight(pos, dir, right, color math3d.Vec3, intensity, lightRange, width, height float32) ClusterLight {
	unitDir, unitRight := areaOrthonormalAxes(dir, right)
	return ClusterLight{
		Kind:       ClusterLightArea,
		Position:   pos,
		Range:      lightRange,
		Color:      color,
		Intensity:  intensity,
		Direction:  unitDir,
		Right:      unitRight,
		HalfWidth:  width * 0.5,
		HalfHeight: height * 0.5,
		ShadowTile: -1,
	}
}

// Validate checks that l has finite parameters, a known kind, positive Range, non-negative Color and Intensity, valid cone cosines for spot lights, and valid axes and positive half-extents for area lights. Every error wraps [ErrInvalidClusterLight].
func (l ClusterLight) Validate() error {
	if l.Kind != ClusterLightPoint && l.Kind != ClusterLightSpot && l.Kind != ClusterLightArea {
		return fmt.Errorf("%w: unknown light kind %d", ErrInvalidClusterLight, l.Kind)
	}
	if !finite3(l.Position) {
		return fmt.Errorf("%w: position is not finite", ErrInvalidClusterLight)
	}
	if !finite(l.Range) || l.Range <= 0 {
		return fmt.Errorf("%w: range %v must be finite and positive (ClusterLightFromPoint, ClusterLightFromSpot and ClusterLightFromArea derive one for an unbounded light)", ErrInvalidClusterLight, l.Range)
	}
	if !finite3(l.Color) || l.Color.X < 0 || l.Color.Y < 0 || l.Color.Z < 0 {
		return fmt.Errorf("%w: color %v must be finite and non-negative", ErrInvalidClusterLight, l.Color)
	}
	if !finite(l.Intensity) || l.Intensity < 0 {
		return fmt.Errorf("%w: intensity %v must be finite and non-negative", ErrInvalidClusterLight, l.Intensity)
	}
	if l.Kind != ClusterLightSpot && l.Kind != ClusterLightPoint && l.Kind != ClusterLightArea && l.Projector != nil {
		return fmt.Errorf("%w: only a spot, point, or area cluster light can set Projector", ErrInvalidClusterLight)
	}
	if l.Kind == ClusterLightPoint {
		if err := validatePointRotation(l.Rotation); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidClusterLight, err)
		}
		if l.Projector != nil {
			if !l.Projector.Valid() {
				return fmt.Errorf("%w: point projector texture is not valid", ErrInvalidClusterLight)
			}
			if !l.Projector.hasCookiePixels() {
				return fmt.Errorf("%w: point projector texture has no CPU pixels; upload it with TextureUpload.Projector", ErrInvalidClusterLight)
			}
			if err := ValidatePointCookieDimensions(int(l.Projector.width), int(l.Projector.height)); err != nil {
				return fmt.Errorf("%w: %v", ErrInvalidClusterLight, err)
			}
		}
	}
	if l.Kind == ClusterLightSpot {
		if !finite3(l.Direction) {
			return fmt.Errorf("%w: spot direction is not finite", ErrInvalidClusterLight)
		}
		if !finite(l.InnerConeCos) || !finite(l.OuterConeCos) {
			return fmt.Errorf("%w: spot cone cosines must be finite", ErrInvalidClusterLight)
		}
		if l.InnerConeCos < -1 || l.InnerConeCos > 1 || l.OuterConeCos < -1 || l.OuterConeCos > 1 {
			return fmt.Errorf("%w: spot cone cosines (%v, %v) out of [-1, 1]", ErrInvalidClusterLight, l.InnerConeCos, l.OuterConeCos)
		}
		if l.OuterConeCos > l.InnerConeCos {
			return fmt.Errorf("%w: OuterConeCos (%v) exceeds InnerConeCos (%v)", ErrInvalidClusterLight, l.OuterConeCos, l.InnerConeCos)
		}
		if l.Projector != nil && !l.Projector.Valid() {
			return fmt.Errorf("%w: spot projector texture is not valid", ErrInvalidClusterLight)
		}
		if l.Projector != nil && !l.Projector.hasCookiePixels() {
			return fmt.Errorf("%w: spot projector texture has no CPU pixels; upload it with TextureUpload.Projector", ErrInvalidClusterLight)
		}
	}
	if l.ShadowTile < -1 || l.ShadowTile >= MaxShadowedSpotLights {
		return fmt.Errorf("%w: shadow tile %d must be in [-1, %d]", ErrInvalidClusterLight, l.ShadowTile, MaxShadowedSpotLights-1)
	}
	if l.Kind == ClusterLightArea {
		if l.Shape > AreaShapeSphere {
			return fmt.Errorf("%w: unknown area light shape %d", ErrInvalidClusterLight, l.Shape)
		}
		if !finite3(l.Direction) {
			return fmt.Errorf("%w: area direction is not finite", ErrInvalidClusterLight)
		}
		if !finite3(l.Right) {
			return fmt.Errorf("%w: area right axis is not finite", ErrInvalidClusterLight)
		}
		if l.Shape == AreaShapeSphere {
			if !finite(l.HalfWidth) || l.HalfWidth <= 0 || !finite(l.HalfHeight) || l.HalfHeight < 0 {
				return fmt.Errorf("%w: sphere area half extents (%v, %v) must have finite positive HalfWidth and non-negative HalfHeight", ErrInvalidClusterLight, l.HalfWidth, l.HalfHeight)
			}
		} else if !finite(l.HalfWidth) || l.HalfWidth <= 0 || !finite(l.HalfHeight) || l.HalfHeight <= 0 {
			return fmt.Errorf("%w: area half extents (%v, %v) must be finite and positive", ErrInvalidClusterLight, l.HalfWidth, l.HalfHeight)
		}
		if l.Projector != nil && !l.Projector.Valid() {
			return fmt.Errorf("%w: area projector texture is not valid", ErrInvalidClusterLight)
		}
		if l.Projector != nil && !l.Projector.hasCookiePixels() {
			return fmt.Errorf("%w: area projector texture has no CPU pixels; upload it with TextureUpload.Projector", ErrInvalidClusterLight)
		}
	}
	return nil
}

func (l ClusterLight) normalizedDir() math3d.Vec3 {
	if l.Direction.LenSq() < 1e-12 {
		return math3d.Vec3{Y: -1}
	}
	return l.Direction.Norm()
}

func (l ClusterLight) normalizedAreaAxes() (dir, right math3d.Vec3) {
	if l.Shape == AreaShapeTube {
		return tubeOrthonormalAxes(l.Direction, l.Right)
	}
	return areaOrthonormalAxes(l.Direction, l.Right)
}

func (l ClusterLight) areaHalfDiagonal() float32 {
	if l.Kind != ClusterLightArea {
		return 0
	}
	switch l.Shape {
	case AreaShapeSphere:
		return l.HalfWidth
	case AreaShapeTube:
		return l.HalfWidth + l.HalfHeight
	default:
		return float32(math.Sqrt(float64(l.HalfWidth)*float64(l.HalfWidth) + float64(l.HalfHeight)*float64(l.HalfHeight)))
	}
}

func (l ClusterLight) spotScaleOffset() (scale, offset float32) {
	if l.Kind != ClusterLightSpot {
		return 0, 1
	}
	inner := math3d.Clamp(l.InnerConeCos, -1, 1)
	outer := math3d.Clamp(l.OuterConeCos, -1, inner)
	denom := max(inner-outer, minSpotConeCosDelta)
	scale = 1.0 / denom
	offset = -outer * scale
	return scale, offset
}

func (l ClusterLight) isActive() bool {
	if l.Kind != ClusterLightPoint && l.Kind != ClusterLightSpot && l.Kind != ClusterLightArea {
		return false
	}
	if !finite3(l.Position) || !finite(l.Range) || l.Range <= 0 {
		return false
	}
	if !finite(l.Intensity) || l.Intensity <= 0 || !finite3(l.Color) {
		return false
	}
	if l.Color.X <= 0 && l.Color.Y <= 0 && l.Color.Z <= 0 {
		return false
	}
	if l.Kind == ClusterLightArea {
		if l.Shape > AreaShapeSphere || !finite3(l.Direction) || !finite3(l.Right) || !finite(l.HalfWidth) || l.HalfWidth <= 0 || !finite(l.HalfHeight) {
			return false
		}
		if l.Shape != AreaShapeSphere && l.HalfHeight <= 0 {
			return false
		}
		if l.Shape == AreaShapeSphere && l.HalfHeight < 0 {
			return false
		}
	}
	return true
}

// ClusterConfig configures the 3D frustum-cluster grid and its mobile uniform-buffer fallback. Zero fields use defaults from [DefaultClusterConfig].
type ClusterConfig struct {
	// TilesX is the number of screen-space horizontal tiles (default 16).
	TilesX int
	// TilesY is the number of screen-space vertical tiles (default 9).
	TilesY int
	// SlicesZ is the number of logarithmic view-space depth slices (default 24, max 64).
	SlicesZ int
	// MaxLights is the maximum number of visible local lights stored in clustered mode (default 512).
	MaxLights int
	// MaxLightsPerCluster caps how many lights can be assigned to one cluster cell (default 64).
	MaxLightsPerCluster int
	// FallbackMaxLights caps how many prioritized lights are uploaded in uniform-buffer fallback mode (default 16, max 16).
	FallbackMaxLights int
	// ForceFallback forces the uniform-buffer fallback path even on devices that support storage buffers and compute.
	ForceFallback bool
	// Retained keeps CPU copies of GPU buffers so NSGo recreates them after a device loss.
	Retained bool
	// Label prefixes GPU resource debug labels.
	Label string
	// CookieTileSize sets the width and height in texels of each tile in the spot light projector cookie atlas (0 uses [DefaultCookieTileSize], 256, allocated lazily on the first projector). Non-zero values preallocate the atlas and must be a power of two in [MinCookieTileSize, MaxCookieTileSize].
	CookieTileSize uint32
}

// DefaultClusterConfig returns the standard 16x9x24 frustum-cluster grid supporting 512 lights (64 per cluster) and a 16-light mobile/WebGL 2 fallback.
func DefaultClusterConfig() ClusterConfig {
	return ClusterConfig{
		TilesX:              DefaultClusterTilesX,
		TilesY:              DefaultClusterTilesY,
		SlicesZ:             DefaultClusterSlicesZ,
		MaxLights:           DefaultClusterMaxLights,
		MaxLightsPerCluster: DefaultMaxLightsPerCluster,
		FallbackMaxLights:   DefaultFallbackMaxLights,
	}
}

func (c ClusterConfig) withDefaults() ClusterConfig {
	if c.TilesX == 0 {
		c.TilesX = DefaultClusterTilesX
	}
	if c.TilesY == 0 {
		c.TilesY = DefaultClusterTilesY
	}
	if c.SlicesZ == 0 {
		c.SlicesZ = DefaultClusterSlicesZ
	}
	if c.MaxLights == 0 {
		c.MaxLights = DefaultClusterMaxLights
	}
	if c.MaxLightsPerCluster == 0 {
		c.MaxLightsPerCluster = DefaultMaxLightsPerCluster
	}
	if c.FallbackMaxLights == 0 {
		c.FallbackMaxLights = DefaultFallbackMaxLights
	}
	return c
}

// Validate checks that every field (after applying defaults to zero fields) is within supported limits. Every error wraps [ErrInvalidClusterConfig].
func (c ClusterConfig) Validate() error {
	c = c.withDefaults()
	if c.TilesX < 1 || c.TilesY < 1 {
		return fmt.Errorf("%w: tile grid %dx%d must be positive", ErrInvalidClusterConfig, c.TilesX, c.TilesY)
	}
	if c.SlicesZ < 1 || c.SlicesZ > MaxClusterSlicesZ {
		return fmt.Errorf("%w: SlicesZ %d must be in [1, %d]", ErrInvalidClusterConfig, c.SlicesZ, MaxClusterSlicesZ)
	}
	if c.MaxLights < 1 || c.MaxLights > MaxClusterLights {
		return fmt.Errorf("%w: MaxLights %d must be in [1, %d]", ErrInvalidClusterConfig, c.MaxLights, MaxClusterLights)
	}
	if c.MaxLightsPerCluster < 1 || c.MaxLightsPerCluster > c.MaxLights {
		return fmt.Errorf("%w: MaxLightsPerCluster %d must be in [1, MaxLights %d]", ErrInvalidClusterConfig, c.MaxLightsPerCluster, c.MaxLights)
	}
	if c.FallbackMaxLights < 1 || c.FallbackMaxLights > MaxFallbackLights {
		return fmt.Errorf("%w: FallbackMaxLights %d must be in [1, %d]", ErrInvalidClusterConfig, c.FallbackMaxLights, MaxFallbackLights)
	}
	totalClusters := uint64(c.TilesX) * uint64(c.TilesY) * uint64(c.SlicesZ)
	if totalClusters == 0 || totalClusters > 1<<20 {
		return fmt.Errorf("%w: cluster count %d out of range", ErrInvalidClusterConfig, totalClusters)
	}
	if entries := totalClusters * uint64(c.MaxLightsPerCluster); entries > MaxClusterIndexEntries {
		return fmt.Errorf("%w: %d clusters x %d lights per cluster = %d index slots exceed MaxClusterIndexEntries (%d)", ErrInvalidClusterConfig, totalClusters, c.MaxLightsPerCluster, entries, MaxClusterIndexEntries)
	}
	if !validCookieTileSize(c.CookieTileSize) {
		return fmt.Errorf("%w: CookieTileSize %d must be 0 or a power of two in [%d, %d]", ErrInvalidClusterConfig, c.CookieTileSize, MinCookieTileSize, MaxCookieTileSize)
	}
	return nil
}

// ClusterCount returns the total number of 3D frustum clusters (TilesX * TilesY * SlicesZ) after applying defaults.
func (c ClusterConfig) ClusterCount() int {
	c = c.withDefaults()
	return c.TilesX * c.TilesY * c.SlicesZ
}

// ClusterOffsetCount identifies the contiguous slice of [ClusterGrid.LightIndices] assigned to one cluster cell: indices[Offset : Offset+Count].
type ClusterOffsetCount struct {
	Offset uint32
	Count  uint32
}

// ClusterStats reports per-frame light culling and cluster packing metrics.
type ClusterStats struct {
	InputLights        int
	VisibleLights      int
	CulledLights       int
	ActiveClusters     int
	TotalAssignments   int
	MaxClusterLights   int
	AvgLightsPerActive float32
	TruncatedClusters  int
	TruncatedLights    int
}

// ClusterGrid builds a 3D view-space frustum cluster grid and assigns local point and spot lights to intersecting cells with zero steady-state allocations.
//
// Cluster AABBs are cached by (proj, near, far) so camera rotation/translation frames reuse the frustum cells without recomputing them.
type ClusterGrid struct {
	cfg ClusterConfig

	// Cached frustum AABB parameters.
	hasGrid     bool
	separable   bool
	cachedProj  math3d.Mat4
	cachedNear  float32
	cachedFar   float32
	sliceDepths [MaxClusterSlicesZ + 1]float32
	aabbs       []math3d.AABB
	spheres     []clusterSphere
	// Compact separable tables populated when every tile column shares X bounds
	// and every tile row shares Y bounds within a depth slice (all standard
	// perspective/ortho and off-center projections).
	sliceColMinX    []float32
	sliceColMaxX    []float32
	sliceRowMinY    []float32
	sliceRowMaxY    []float32
	sliceColCenterX []float32
	sliceRowCenterY []float32
	sliceCenterZ    [MaxClusterSlicesZ]float32
	sphereRadii     []float32

	// Preallocated per-frame assignment scratch and packed outputs.
	activeLights   []ClusterLight
	clusterCounts  []uint32
	dxSqScratch    []float32
	scratchIndices []uint32
	offsets        []ClusterOffsetCount
	lightIndices   []uint32
	lastStats      ClusterStats
	assignSeq      uint64
}

type clusterSphere struct {
	center math3d.Vec3
	radius float32
}

// NewClusterGrid validates cfg and allocates reusable storage for frustum clusters and light assignment.
func NewClusterGrid(cfg ClusterConfig) (*ClusterGrid, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	cfg = cfg.withDefaults()
	numClusters := cfg.ClusterCount()
	return &ClusterGrid{
		cfg:             cfg,
		aabbs:           make([]math3d.AABB, numClusters),
		spheres:         make([]clusterSphere, numClusters),
		sliceColMinX:    make([]float32, cfg.SlicesZ*cfg.TilesX),
		sliceColMaxX:    make([]float32, cfg.SlicesZ*cfg.TilesX),
		sliceRowMinY:    make([]float32, cfg.SlicesZ*cfg.TilesY),
		sliceRowMaxY:    make([]float32, cfg.SlicesZ*cfg.TilesY),
		sliceColCenterX: make([]float32, cfg.SlicesZ*cfg.TilesX),
		sliceRowCenterY: make([]float32, cfg.SlicesZ*cfg.TilesY),
		sphereRadii:     make([]float32, numClusters),
		activeLights:    make([]ClusterLight, 0, cfg.MaxLights),
		clusterCounts:   make([]uint32, numClusters),
		dxSqScratch:     make([]float32, cfg.TilesX),
		scratchIndices:  make([]uint32, numClusters*cfg.MaxLightsPerCluster),
		offsets:         make([]ClusterOffsetCount, numClusters),
		lightIndices:    make([]uint32, 0, numClusters*min(cfg.MaxLightsPerCluster, 16)),
	}, nil
}

// Config returns the normalized [ClusterConfig] of g.
func (g *ClusterGrid) Config() ClusterConfig { return g.cfg }

// ClusterCount returns the total number of frustum cells (TilesX * TilesY * SlicesZ).
func (g *ClusterGrid) ClusterCount() int { return len(g.aabbs) }

// SliceDepths returns the positive view-space depth boundaries [near .. far] of length SlicesZ+1 computed on the most recent [ClusterGrid.AssignLights] or [ClusterGrid.BuildFrustum].
func (g *ClusterGrid) SliceDepths() []float32 { return g.sliceDepths[:g.cfg.SlicesZ+1] }

// ClusterAABB returns the cached view-space AABB of cluster (tileX, tileY, sliceZ).
func (g *ClusterGrid) ClusterAABB(tileX, tileY, sliceZ int) math3d.AABB {
	idx := g.ClusterIndex(tileX, tileY, sliceZ)
	if idx < 0 || idx >= len(g.aabbs) {
		return math3d.AABBEmpty()
	}
	return g.aabbs[idx]
}

// ClusterIndex returns the flat linear index for cluster coordinates (tileX, tileY, sliceZ).
func (g *ClusterGrid) ClusterIndex(tileX, tileY, sliceZ int) int {
	return (sliceZ*g.cfg.TilesY+tileY)*g.cfg.TilesX + tileX
}

// ActiveLights returns the frustum-visible lights packed by the most recent [ClusterGrid.AssignLights] call (indices in [ClusterGrid.LightIndices] reference this slice).
func (g *ClusterGrid) ActiveLights() []ClusterLight { return g.activeLights }

// Offsets returns the per-cluster offset/count table packed by the most recent [ClusterGrid.AssignLights] call.
func (g *ClusterGrid) Offsets() []ClusterOffsetCount { return g.offsets }

// LightIndices returns the flat packed light-index list referenced by [ClusterGrid.Offsets].
func (g *ClusterGrid) LightIndices() []uint32 { return g.lightIndices }

// ClusterLightIndices returns the light indices assigned to cluster (tileX, tileY, sliceZ) on the last [ClusterGrid.AssignLights] call.
func (g *ClusterGrid) ClusterLightIndices(tileX, tileY, sliceZ int) []uint32 {
	idx := g.ClusterIndex(tileX, tileY, sliceZ)
	if idx < 0 || idx >= len(g.offsets) {
		return nil
	}
	oc := g.offsets[idx]
	end := uint64(oc.Offset) + uint64(oc.Count)
	if end > uint64(len(g.lightIndices)) {
		return nil
	}
	return g.lightIndices[oc.Offset:end]
}

// LastStats returns the [ClusterStats] from the most recent [ClusterGrid.AssignLights] call.
func (g *ClusterGrid) LastStats() ClusterStats { return g.lastStats }

// SliceForDepth maps a positive view-space depth viewZ to its depth slice index in [0, SlicesZ-1] using the exact same binary search over [ClusterGrid.SliceDepths] as the GPU fragment shader.
func (g *ClusterGrid) SliceForDepth(viewZ float32) int {
	n := g.cfg.SlicesZ
	if n <= 1 {
		return 0
	}
	lo, hi := 0, n-1
	for lo < hi {
		mid := (lo + hi) >> 1
		if viewZ >= g.sliceDepths[mid+1] {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// BuildFrustum computes view-space depth slice boundaries and per-cluster view-space AABBs for (proj, near, far), caching the result until any of those inputs change.
func (g *ClusterGrid) BuildFrustum(proj math3d.Mat4, near, far float32) bool {
	if !finite(near) || !finite(far) || far <= near {
		return false
	}
	if g.hasGrid && g.cachedProj == proj && g.cachedNear == near && g.cachedFar == far {
		return true
	}
	invProj, ok := proj.Inverse()
	if !ok {
		return false
	}

	slices := g.cfg.SlicesZ
	useLog := near > 0 && proj[11] != 0
	if useLog {
		ratio := float64(far) / float64(near)
		invSlices := 1.0 / float64(slices)
		g.sliceDepths[0] = near
		for s := 1; s < slices; s++ {
			g.sliceDepths[s] = float32(float64(near) * math.Pow(ratio, float64(s)*invSlices))
		}
		g.sliceDepths[slices] = far
	} else {
		span := float64(far - near)
		invSlices := 1.0 / float64(slices)
		for s := 0; s <= slices; s++ {
			g.sliceDepths[s] = float32(float64(near) + span*float64(s)*invSlices)
		}
	}

	txN := g.cfg.TilesX
	tyN := g.cfg.TilesY
	invTX := 2.0 / float32(txN)
	invTY := 2.0 / float32(tyN)

	for s := range slices {
		z0 := g.sliceDepths[s]
		z1 := g.sliceDepths[s+1]
		negZ0 := -z0
		negZ1 := -z1
		w0 := proj[11]*negZ0 + proj[15]
		w1 := proj[11]*negZ1 + proj[15]
		hasW0 := w0 != 0
		hasW1 := w1 != 0
		var ndcZ0, ndcZ1 float32
		if hasW0 {
			ndcZ0 = (proj[10]*negZ0 + proj[14]) / w0
		}
		if hasW1 {
			ndcZ1 = (proj[10]*negZ1 + proj[14]) / w1
		}
		sliceBase := s * tyN * txN
		for ty := range tyN {
			ndcYTop := 1.0 - float32(ty)*invTY
			ndcYBot := 1.0 - float32(ty+1)*invTY
			rowBase := sliceBase + ty*txN
			for tx := range txN {
				ndcXL := -1.0 + float32(tx)*invTX
				ndcXR := -1.0 + float32(tx+1)*invTX

				var c0, c1, c2, c3, c4, c5, c6, c7 math3d.Vec3
				if hasW0 {
					c0 = invProj.TransformPoint(math3d.Vec3{X: ndcXL, Y: ndcYBot, Z: ndcZ0})
					c1 = invProj.TransformPoint(math3d.Vec3{X: ndcXR, Y: ndcYBot, Z: ndcZ0})
					c2 = invProj.TransformPoint(math3d.Vec3{X: ndcXL, Y: ndcYTop, Z: ndcZ0})
					c3 = invProj.TransformPoint(math3d.Vec3{X: ndcXR, Y: ndcYTop, Z: ndcZ0})
				}
				c0.Z, c1.Z, c2.Z, c3.Z = negZ0, negZ0, negZ0, negZ0
				if hasW1 {
					c4 = invProj.TransformPoint(math3d.Vec3{X: ndcXL, Y: ndcYBot, Z: ndcZ1})
					c5 = invProj.TransformPoint(math3d.Vec3{X: ndcXR, Y: ndcYBot, Z: ndcZ1})
					c6 = invProj.TransformPoint(math3d.Vec3{X: ndcXL, Y: ndcYTop, Z: ndcZ1})
					c7 = invProj.TransformPoint(math3d.Vec3{X: ndcXR, Y: ndcYTop, Z: ndcZ1})
				}
				c4.Z, c5.Z, c6.Z, c7.Z = negZ1, negZ1, negZ1, negZ1

				minV := c0.Min(c1).Min(c2).Min(c3).Min(c4).Min(c5).Min(c6).Min(c7)
				maxV := c0.Max(c1).Max(c2).Max(c3).Max(c4).Max(c5).Max(c6).Max(c7)
				box := math3d.AABB{Min: minV, Max: maxV}
				g.aabbs[rowBase+tx] = box
				rad := box.HalfExtents().Len()
				g.spheres[rowBase+tx] = clusterSphere{
					center: box.Center(),
					radius: rad,
				}
				g.sphereRadii[rowBase+tx] = rad
			}
		}
	}

	// Verify exact X/Y separability directly on the built grid so the fast path
	// in AssignLights is guaranteed bit-exact for every axis-aligned projection
	// (standard perspective/ortho and off-center frusta).
	separable := true
	for s := range slices {
		sliceBase := s * tyN * txN
		colOff := s * txN
		rowOff := s * tyN
		g.sliceCenterZ[s] = g.spheres[sliceBase].center.Z
		for tx := range txN {
			b0 := g.aabbs[sliceBase+tx]
			g.sliceColMinX[colOff+tx] = b0.Min.X
			g.sliceColMaxX[colOff+tx] = b0.Max.X
			g.sliceColCenterX[colOff+tx] = g.spheres[sliceBase+tx].center.X
		}
		for ty := range tyN {
			rowBase := sliceBase + ty*txN
			b0 := g.aabbs[rowBase]
			g.sliceRowMinY[rowOff+ty] = b0.Min.Y
			g.sliceRowMaxY[rowOff+ty] = b0.Max.Y
			g.sliceRowCenterY[rowOff+ty] = g.spheres[rowBase].center.Y
			if !separable {
				continue
			}
			for tx := range txN {
				b := g.aabbs[rowBase+tx]
				sp := g.spheres[rowBase+tx]
				if b.Min.X != g.sliceColMinX[colOff+tx] || b.Max.X != g.sliceColMaxX[colOff+tx] ||
					b.Min.Y != g.sliceRowMinY[rowOff+ty] || b.Max.Y != g.sliceRowMaxY[rowOff+ty] ||
					sp.center.X != g.sliceColCenterX[colOff+tx] || sp.center.Y != g.sliceRowCenterY[rowOff+ty] ||
					sp.center.Z != g.sliceCenterZ[s] {
					separable = false
					break
				}
			}
		}
	}

	g.separable = separable
	g.hasGrid = true
	g.cachedProj = proj
	g.cachedNear = near
	g.cachedFar = far
	g.assignSeq++
	return true
}

// AssignLights transforms lights into view space, culls lights outside the camera frustum, tests each visible light against its candidate frustum clusters (sphere-vs-AABB for all lights plus exact cone-vs-AABB rejection for spot lights), and packs compact offset/count and index arrays.
//
// Lights that fail [ClusterLight.Validate] or have no power are skipped and counted in CulledLights; [ClusteredLightSystem.Update] validates first and reports them as errors. Once MaxLights lights are visible, further lights are dropped in input order (TruncatedLights), and once a cell holds MaxLightsPerCluster lights it drops the rest in input order (TruncatedClusters), so put the most important lights first when a scene can exceed either cap. Steady-state calls perform zero heap allocations.
func (g *ClusterGrid) AssignLights(view, proj math3d.Mat4, near, far float32, lights []ClusterLight) ClusterStats {
	g.assignSeq++
	stats := ClusterStats{InputLights: len(lights)}
	g.activeLights = g.activeLights[:0]
	clear(g.clusterCounts)
	g.lightIndices = g.lightIndices[:0]

	numClusters := len(g.aabbs)
	if !g.BuildFrustum(proj, near, far) || len(lights) == 0 {
		clear(g.offsets)
		stats.CulledLights = len(lights)
		g.lastStats = stats
		return stats
	}

	tilesX := g.cfg.TilesX
	tilesY := g.cfg.TilesY
	slicesZ := g.cfg.SlicesZ
	maxPerCluster := g.cfg.MaxLightsPerCluster
	isPersp := proj[11] != 0
	separable := g.separable
	dxSqBuf := g.dxSqScratch
	colMinXAll := g.sliceColMinX
	colMaxXAll := g.sliceColMaxX
	rowMinYAll := g.sliceRowMinY
	rowMaxYAll := g.sliceRowMaxY
	colCenterXAll := g.sliceColCenterX
	rowCenterYAll := g.sliceRowCenterY
	radiiAll := g.sphereRadii
	aabbs := g.aabbs
	spheres := g.spheres
	counts := g.clusterCounts
	scratch := g.scratchIndices

	for i := range lights {
		l := lights[i]
		if !l.isActive() {
			stats.CulledLights++
			continue
		}

		posV := view.TransformPoint(l.Position)
		sphereCenter := posV
		sphereRadius := l.Range + l.areaHalfDiagonal()

		var dirV math3d.Vec3
		var cosOuter, sinOuter float32
		isSpot := l.Kind == ClusterLightSpot
		if isSpot {
			dirW := l.normalizedDir()
			dirV = view.TransformDir(dirW)
			if dirV.LenSq() < 1e-12 {
				dirV = math3d.Vec3{Y: -1}
			} else {
				dirV = dirV.Norm()
			}
			cosOuter = math3d.Clamp(l.OuterConeCos, -1, 1)
			sinSq := 1.0 - cosOuter*cosOuter
			if sinSq < 0 {
				sinSq = 0
			}
			sinOuter = float32(math.Sqrt(float64(sinSq)))
			sphereCenter, sphereRadius = spotBoundingSphere(posV, dirV, l.Range, cosOuter, sinOuter)
		}

		// Quick view-space depth rejection (camera looks down -Z, positive depth = -z).
		minDepth := -sphereCenter.Z - sphereRadius
		maxDepth := -sphereCenter.Z + sphereRadius
		if maxDepth < near || minDepth > far {
			stats.CulledLights++
			continue
		}

		// Tight screen-tile rectangle in [0, tilesX-1] x [0, tilesY-1].
		txMin, txMax, tyMin, tyMax, visible := projectSphereTiles(proj, isPersp, near, far, sphereCenter, sphereRadius, tilesX, tilesY)
		if !visible {
			stats.CulledLights++
			continue
		}

		if len(g.activeLights) >= g.cfg.MaxLights {
			stats.TruncatedLights++
			continue
		}

		lightIdx := uint32(len(g.activeLights))
		g.activeLights = append(g.activeLights, l)

		// Tight Z-slice range via binary search on cached depth splits.
		sliceMin := 0
		if minDepth > near {
			sliceMin = g.SliceForDepth(minDepth)
		}
		sliceMax := slicesZ - 1
		if maxDepth < far {
			sliceMax = g.SliceForDepth(maxDepth)
		}
		if sliceMax < sliceMin {
			sliceMax = sliceMin
		}

		rSq := sphereRadius * sphereRadius
		cosOuterSq := cosOuter * cosOuter
		sinOuterSq := sinOuter * sinOuter
		checkCone := isSpot && cosOuter > 0
		scX, scY, scZ := sphereCenter.X, sphereCenter.Y, sphereCenter.Z
		anyCell := false

		if separable {
			for s := sliceMin; s <= sliceMax; s++ {
				minZ := -g.sliceDepths[s+1]
				maxZ := -g.sliceDepths[s]
				var dz float32
				if scZ < minZ {
					dz = scZ - minZ
				} else if scZ > maxZ {
					dz = scZ - maxZ
				}
				dzSq := dz * dz
				if dzSq > rSq {
					continue
				}

				colOff := s * tilesX
				colMinX := colMinXAll[colOff : colOff+tilesX]
				colMaxX := colMaxXAll[colOff : colOff+tilesX]
				sTxMin := tilesX
				sTxMax := -1
				for tx := txMin; tx <= txMax; tx++ {
					var dx float32
					if scX < colMinX[tx] {
						dx = scX - colMinX[tx]
					} else if scX > colMaxX[tx] {
						dx = scX - colMaxX[tx]
					}
					d2 := dx * dx
					dxSqBuf[tx] = d2
					if d2+dzSq <= rSq {
						if tx < sTxMin {
							sTxMin = tx
						}
						sTxMax = tx
					}
				}
				if sTxMax < sTxMin {
					continue
				}

				rowOff := s * tilesY
				rowMinY := rowMinYAll[rowOff : rowOff+tilesY]
				rowMaxY := rowMaxYAll[rowOff : rowOff+tilesY]
				sliceBase := s * tilesY * tilesX

				if !checkCone {
					for ty := tyMin; ty <= tyMax; ty++ {
						var dy float32
						if scY < rowMinY[ty] {
							dy = scY - rowMinY[ty]
						} else if scY > rowMaxY[ty] {
							dy = scY - rowMaxY[ty]
						}
						dySq := dy * dy
						if dySq+dzSq > rSq {
							continue
						}
						rowBase := sliceBase + ty*tilesX
						for tx := sTxMin; tx <= sTxMax; tx++ {
							if dxSqBuf[tx]+dySq+dzSq > rSq {
								continue
							}
							cIdx := rowBase + tx
							anyCell = true
							cnt := counts[cIdx]
							if int(cnt) < maxPerCluster {
								scratch[cIdx*maxPerCluster+int(cnt)] = lightIdx
							}
							counts[cIdx] = cnt + 1
						}
					}
				} else {
					colCenterX := colCenterXAll[colOff : colOff+tilesX]
					rowCenterY := rowCenterYAll[rowOff : rowOff+tilesY]
					vz := g.sliceCenterZ[s] - posV.Z
					vzSq := vz * vz
					v1Z := vz * dirV.Z
					lightRange := l.Range
					for ty := tyMin; ty <= tyMax; ty++ {
						var dy float32
						if scY < rowMinY[ty] {
							dy = scY - rowMinY[ty]
						} else if scY > rowMaxY[ty] {
							dy = scY - rowMaxY[ty]
						}
						dySq := dy * dy
						if dySq+dzSq > rSq {
							continue
						}
						vy := rowCenterY[ty] - posV.Y
						vyzSq := vy*vy + vzSq
						v1YZ := vy*dirV.Y + v1Z
						rowBase := sliceBase + ty*tilesX
						for tx := sTxMin; tx <= sTxMax; tx++ {
							if dxSqBuf[tx]+dySq+dzSq > rSq {
								continue
							}
							cIdx := rowBase + tx
							radius := radiiAll[cIdx]
							vx := colCenterX[tx] - posV.X
							vLenSq := vx*vx + vyzSq
							v1Len := vx*dirV.X + v1YZ
							if v1Len < -radius || v1Len > lightRange+radius {
								continue
							}
							if perpSq := vLenSq - v1Len*v1Len; perpSq > 0 {
								if v1Len < 0 {
									v1Cos := -v1Len * cosOuter
									if perpSq*sinOuterSq <= v1Cos*v1Cos {
										if vLenSq > radius*radius {
											continue
										}
									} else {
										rhs := radius + v1Len*sinOuter
										if rhs < 0 || perpSq*cosOuterSq > rhs*rhs {
											continue
										}
									}
								} else {
									rhs := radius + v1Len*sinOuter
									if perpSq*cosOuterSq > rhs*rhs {
										continue
									}
								}
							}
							anyCell = true
							cnt := counts[cIdx]
							if int(cnt) < maxPerCluster {
								scratch[cIdx*maxPerCluster+int(cnt)] = lightIdx
							}
							counts[cIdx] = cnt + 1
						}
					}
				}
			}
		} else {
			for s := sliceMin; s <= sliceMax; s++ {
				// Every cell in depth slice s shares exact Z bounds [-sliceDepths[s+1], -sliceDepths[s]].
				minZ := -g.sliceDepths[s+1]
				maxZ := -g.sliceDepths[s]
				var dz float32
				if scZ < minZ {
					dz = scZ - minZ
				} else if scZ > maxZ {
					dz = scZ - maxZ
				}
				dzSq := dz * dz
				if dzSq > rSq {
					continue
				}
				sliceBase := s * tilesY * tilesX
				for ty := tyMin; ty <= tyMax; ty++ {
					rowBase := sliceBase + ty*tilesX
					for tx := txMin; tx <= txMax; tx++ {
						cIdx := rowBase + tx
						box := aabbs[cIdx]
						var dx, dy float32
						if scX < box.Min.X {
							dx = scX - box.Min.X
						} else if scX > box.Max.X {
							dx = scX - box.Max.X
						}
						if scY < box.Min.Y {
							dy = scY - box.Min.Y
						} else if scY > box.Max.Y {
							dy = scY - box.Max.Y
						}
						if dx*dx+dy*dy+dzSq > rSq {
							continue
						}
						if checkCone {
							sp := spheres[cIdx]
							if !spotConeIntersectsSpherePre(posV, dirV, l.Range, cosOuter, sinOuter, cosOuterSq, sinOuterSq, sp.center, sp.radius) {
								continue
							}
						}
						anyCell = true
						cnt := counts[cIdx]
						if int(cnt) < maxPerCluster {
							scratch[cIdx*maxPerCluster+int(cnt)] = lightIdx
						}
						counts[cIdx] = cnt + 1
					}
				}
			}
		}

		if !anyCell {
			// Light passed coarse screen-rect test but touched no cluster AABB.
			g.activeLights = g.activeLights[:len(g.activeLights)-1]
			stats.CulledLights++
			continue
		}
	}

	stats.VisibleLights = len(g.activeLights)

	// Single-pass compaction into contiguous lightIndices + offsets table.
	lightIndices := g.lightIndices[:0]
	offsets := g.offsets
	for cIdx := range numClusters {
		cnt := int(counts[cIdx])
		if cnt == 0 {
			offsets[cIdx] = ClusterOffsetCount{}
			continue
		}
		if cnt > maxPerCluster {
			stats.TruncatedClusters++
			cnt = maxPerCluster
		}
		stats.ActiveClusters++
		if cnt > stats.MaxClusterLights {
			stats.MaxClusterLights = cnt
		}
		off := len(lightIndices)
		offsets[cIdx] = ClusterOffsetCount{
			Offset: uint32(off),
			Count:  uint32(cnt),
		}
		srcOff := cIdx * maxPerCluster
		lightIndices = append(lightIndices, scratch[srcOff:srcOff+cnt]...)
	}
	g.lightIndices = lightIndices
	total := len(lightIndices)

	stats.TotalAssignments = total
	if stats.ActiveClusters > 0 {
		stats.AvgLightsPerActive = float32(total) / float32(stats.ActiveClusters)
	}
	g.lastStats = stats
	return stats
}

// spotBoundingSphere computes the minimal bounding sphere enclosing a spotlight cone (Bart Wronski / Frostbite formulation).
func spotBoundingSphere(apex, dir math3d.Vec3, lightRange, cosOuter, sinOuter float32) (math3d.Vec3, float32) {
	if cosOuter <= 0 {
		return apex, lightRange
	}
	const cos45 = 0.70710678
	if cosOuter < cos45 {
		return apex.Add(dir.Scale(lightRange * cosOuter)), lightRange * sinOuter
	}
	r := lightRange / (2.0 * cosOuter)
	return apex.Add(dir.Scale(r)), r
}

func sphereIntersectsAABBSq(center math3d.Vec3, radiusSq float32, b math3d.AABB) bool {
	cx := math3d.Clamp(center.X, b.Min.X, b.Max.X)
	cy := math3d.Clamp(center.Y, b.Min.Y, b.Max.Y)
	cz := math3d.Clamp(center.Z, b.Min.Z, b.Max.Z)
	dx := center.X - cx
	dy := center.Y - cy
	dz := center.Z - cz
	return dx*dx+dy*dy+dz*dz <= radiusSq
}

// spotConeIntersectsAABB conservatively tests whether a spotlight cone (cosOuter > 0) intersects box b by testing the cone against b's bounding sphere. Guaranteed zero false negatives.
func spotConeIntersectsAABB(apex, dir math3d.Vec3, lightRange, cosOuter, sinOuter float32, b math3d.AABB) bool {
	return spotConeIntersectsSphere(apex, dir, lightRange, cosOuter, sinOuter, b.Center(), b.HalfExtents().Len())
}

// spotConeIntersectsSphere conservatively tests whether a spotlight cone (cosOuter > 0) intersects a sphere (center, radius) without any square roots. Guaranteed zero false negatives.
func spotConeIntersectsSphere(apex, dir math3d.Vec3, lightRange, cosOuter, sinOuter float32, center math3d.Vec3, radius float32) bool {
	return spotConeIntersectsSpherePre(apex, dir, lightRange, cosOuter, sinOuter, cosOuter*cosOuter, sinOuter*sinOuter, center, radius)
}

func spotConeIntersectsSpherePre(apex, dir math3d.Vec3, lightRange, cosOuter, sinOuter, cosOuterSq, sinOuterSq float32, center math3d.Vec3, radius float32) bool {
	vx := center.X - apex.X
	vy := center.Y - apex.Y
	vz := center.Z - apex.Z
	vLenSq := vx*vx + vy*vy + vz*vz
	v1Len := vx*dir.X + vy*dir.Y + vz*dir.Z

	if v1Len < -radius || v1Len > lightRange+radius {
		return false
	}

	perpSq := vLenSq - v1Len*v1Len
	if perpSq <= 0 {
		return true
	}

	if v1Len < 0 {
		v1Cos := -v1Len * cosOuter
		if perpSq*sinOuterSq <= v1Cos*v1Cos {
			return vLenSq <= radius*radius
		}
		rhs := radius + v1Len*sinOuter
		if rhs < 0 {
			return false
		}
		return perpSq*cosOuterSq <= rhs*rhs
	}
	rhs := radius + v1Len*sinOuter
	return perpSq*cosOuterSq <= rhs*rhs
}

// projectSphereTiles computes a conservative [txMin..txMax] x [tyMin..tyMax] screen-tile rectangle for a view-space bounding sphere.
func projectSphereTiles(proj math3d.Mat4, isPersp bool, near, far float32, center math3d.Vec3, radius float32, tilesX, tilesY int) (txMin, txMax, tyMin, tyMax int, visible bool) {
	zMax := center.Z + radius
	zMin := center.Z - radius
	if isPersp && zMax >= -near*1.001 {
		// Sphere crosses or touches the near plane: conservatively span the full screen so near-plane clipping never produces a false negative.
		return 0, tilesX - 1, 0, tilesY - 1, true
	}
	if zMin < -far {
		zMin = -far
	}
	if zMax > -near {
		zMax = -near
	}

	x0, y0 := center.X-radius, center.Y-radius
	diam := radius * 2
	dzSpan := zMax - zMin
	base := math3d.Vec4{
		X: proj[0]*x0 + proj[4]*y0 + proj[8]*zMin + proj[12],
		Y: proj[1]*x0 + proj[5]*y0 + proj[9]*zMin + proj[13],
		W: proj[3]*x0 + proj[7]*y0 + proj[11]*zMin + proj[15],
	}
	dxX, dxY, dxW := proj[0]*diam, proj[1]*diam, proj[3]*diam
	dyX, dyY, dyW := proj[4]*diam, proj[5]*diam, proj[7]*diam
	dzX, dzY, dzW := proj[8]*dzSpan, proj[9]*dzSpan, proj[11]*dzSpan

	c0X, c0Y, c0W := base.X, base.Y, base.W
	c1X, c1Y, c1W := c0X+dxX, c0Y+dxY, c0W+dxW
	c2X, c2Y, c2W := c0X+dyX, c0Y+dyY, c0W+dyW
	c3X, c3Y, c3W := c1X+dyX, c1Y+dyY, c1W+dyW
	c4X, c4Y, c4W := c0X+dzX, c0Y+dzY, c0W+dzW
	c5X, c5Y, c5W := c1X+dzX, c1Y+dzY, c1W+dzW
	c6X, c6Y, c6W := c2X+dzX, c2Y+dzY, c2W+dzW
	c7X, c7Y, c7W := c3X+dzX, c3Y+dzY, c3W+dzW

	if c0W <= 1e-6 || c1W <= 1e-6 || c2W <= 1e-6 || c3W <= 1e-6 ||
		c4W <= 1e-6 || c5W <= 1e-6 || c6W <= 1e-6 || c7W <= 1e-6 {
		return 0, tilesX - 1, 0, tilesY - 1, true
	}

	invW := 1.0 / c0W
	minX := c0X * invW
	maxX := minX
	minY := c0Y * invW
	maxY := minY

	update := func(cx, cy, cw float32) {
		iw := 1.0 / cw
		nx := cx * iw
		ny := cy * iw
		if nx < minX {
			minX = nx
		} else if nx > maxX {
			maxX = nx
		}
		if ny < minY {
			minY = ny
		} else if ny > maxY {
			maxY = ny
		}
	}
	update(c1X, c1Y, c1W)
	update(c2X, c2Y, c2W)
	update(c3X, c3Y, c3W)
	update(c4X, c4Y, c4W)
	update(c5X, c5Y, c5W)
	update(c6X, c6Y, c6W)
	update(c7X, c7Y, c7W)

	if maxX < -1 || minX > 1 || maxY < -1 || minY > 1 {
		return 0, 0, 0, 0, false
	}

	if minX < -1 {
		minX = -1
	}
	if maxX > 1 {
		maxX = 1
	}
	if minY < -1 {
		minY = -1
	}
	if maxY > 1 {
		maxY = 1
	}

	txMin = min(int((minX+1)*0.5*float32(tilesX)), tilesX-1)
	txMax = min(int((maxX+1)*0.5*float32(tilesX)), tilesX-1)
	tyMin = min(int((1-maxY)*0.5*float32(tilesY)), tilesY-1)
	tyMax = min(int((1-minY)*0.5*float32(tilesY)), tilesY-1)
	return txMin, txMax, tyMin, tyMax, true
}

func clusterClampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

type scoredClusterLight struct {
	index int
	score float32
}

// SelectFallbackLights chooses up to maxLights local lights for the uniform-buffer fallback path (mobile, WebGL 2, OpenGL ES 3.0) and appends them to dst[:0].
//
// Lights whose bounding sphere lies outside the view frustum of proj * view, or that fail [ClusterLight.Validate] or have no power, are dropped first, so off-screen lights never take a slot from visible ones. The rest are ranked deterministically by luminous power, range, and distance to the camera, breaking ties by input order. Calls with up to 256 lights use stack scratch (zero allocations); [ClusteredLightSystem.Update] reuses a scratch slice for larger lists.
func SelectFallbackLights(dst []ClusterLight, view, proj math3d.Mat4, lights []ClusterLight, maxLights int) []ClusterLight {
	dst = dst[:0]
	if maxLights <= 0 || len(lights) == 0 {
		return dst
	}
	var stackScored [256]scoredClusterLight
	var scored []scoredClusterLight
	if len(lights) <= len(stackScored) {
		scored = stackScored[:0]
	} else {
		scored = make([]scoredClusterLight, 0, len(lights))
	}
	dst, _ = selectFallbackLightsBuf(dst, scored, view, proj, lights, maxLights)
	return dst
}

// clusterLightBounds returns a world-space sphere enclosing everything l can light.
func clusterLightBounds(l ClusterLight) math3d.Sphere {
	if l.Kind != ClusterLightSpot {
		return math3d.Sphere{Center: l.Position, Radius: l.Range + l.areaHalfDiagonal()}
	}
	cosOuter := math3d.Clamp(l.OuterConeCos, -1, 1)
	sinOuter := float32(math.Sqrt(float64(max(1-cosOuter*cosOuter, 0))))
	c, r := spotBoundingSphere(l.Position, l.normalizedDir(), l.Range, cosOuter, sinOuter)
	return math3d.Sphere{Center: c, Radius: r}
}

func selectFallbackLightsWithScratch(dst []ClusterLight, scratch *[]scoredClusterLight, view, proj math3d.Mat4, lights []ClusterLight, maxLights int) []ClusterLight {
	var scored []scoredClusterLight
	dst, scored = selectFallbackLightsBuf(dst, (*scratch)[:0], view, proj, lights, maxLights)
	*scratch = scored
	return dst
}

func selectFallbackLightsBuf(dst []ClusterLight, scored []scoredClusterLight, view, proj math3d.Mat4, lights []ClusterLight, maxLights int) ([]ClusterLight, []scoredClusterLight) {
	dst = dst[:0]
	scored = scored[:0]
	if maxLights <= 0 || len(lights) == 0 {
		return dst, scored
	}
	frustum := math3d.FrustumFromMat4(proj.Mul(view))
	cameraPos, _ := cameraPoseFromView(view)

	for i := range lights {
		l := lights[i]
		if !l.isActive() || !frustum.IntersectsSphere(clusterLightBounds(l)) {
			continue
		}
		lum := 0.2126*l.Color.X + 0.7152*l.Color.Y + 0.0722*l.Color.Z
		if lum <= 0 {
			lum = max(l.Color.X, l.Color.Y, l.Color.Z)
		}
		distSq := l.Position.Sub(cameraPos).LenSq()
		dist := float32(math.Sqrt(float64(distSq)))
		effRange := l.Range + l.areaHalfDiagonal()
		// Smooth importance combining power, range coverage, and camera distance.
		score := l.Intensity * lum * (effRange * effRange) / ((distSq + 0.25) * (1.0 + dist/max(effRange, minClusterLightRange)))
		scored = append(scored, scoredClusterLight{index: i, score: score})
	}

	slices.SortFunc(scored, compareScoredClusterLights)
	keep := min(len(scored), maxLights)
	for i := range keep {
		dst = append(dst, lights[scored[i].index])
	}
	return dst, scored
}

// compareScoredClusterLights orders by descending score, then ascending input index.
func compareScoredClusterLights(a, b scoredClusterLight) int {
	switch {
	case a.score > b.score:
		return -1
	case a.score < b.score:
		return 1
	}
	return a.index - b.index
}

// EvaluateLightAttenuation returns the unit direction from worldPos toward light and the light's attenuation times its Intensity: [PointLightAttenuation] with Range, times [SpotConeAttenuation] for a [ClusterLightSpot]. It returns zeros for a light with no power, an area light, an invalid record, or when worldPos coincides with the light.
func EvaluateLightAttenuation(light ClusterLight, worldPos math3d.Vec3) (dirToLight math3d.Vec3, attenuation float32) {
	if !light.isActive() || light.Kind == ClusterLightArea {
		return math3d.Vec3{}, 0
	}
	toLight := light.Position.Sub(worldPos)
	distSq := toLight.LenSq()
	if distSq <= minLightDirLenSq {
		return math3d.Vec3{}, 0
	}
	dirToLight = toLight.Scale(float32(1.0 / math.Sqrt(float64(distSq))))
	atten := PointLightAttenuation(distSq, light.Range)
	if light.Kind == ClusterLightSpot {
		scale, offset := light.spotScaleOffset()
		atten *= SpotConeAttenuation(light.normalizedDir(), dirToLight, scale, offset)
	}
	return dirToLight, atten * light.Intensity
}

// ShadeClusteredPoint is [ShadePoint] for rig plus every light in lights, shaded with the same Cook-Torrance BRDF ([EvaluatePBR]). It is the brute-force reference for shade_pbr_clustered in [ClusteredBindingsWGSL] and [ClusteredFallbackBindingsWGSL] when no light is culled or truncated; call [LinearToSRGB] on the result to compare it with what [ClusteredLitWGSL] writes.
func ShadeClusteredPoint(worldPos, normal, viewDir math3d.Vec3, mat PBRMaterial, rig LightRig, lights []ClusterLight) math3d.Vec3 {
	return ShadeClusteredPointLayered(worldPos, normal, viewDir, mat, rig, lights, scene3d.LayerDefault)
}

// ShadeClusteredPointLayered is [ShadeClusteredPoint] restricted to rig and local
// lights whose LightMask intersects layer (0 defaults to [scene3d.LayerDefault]),
// matching shade_pbr_clustered_layered in [ClusteredBindingsWGSL] and
// [ClusteredFallbackBindingsWGSL].
func ShadeClusteredPointLayered(worldPos, normal, viewDir math3d.Vec3, mat PBRMaterial, rig LightRig, lights []ClusterLight, layer uint32) math3d.Vec3 {
	return ShadeClusteredPointVisibility(worldPos, normal, viewDir, mat, rig, lights, LightVisibility{Directional0: 1, Point0: 1, Spot0: 1}, layer)
}

// ShadeClusteredPointVisibility is [ShadeClusteredPointLayered] applying vis to rig and to every [ClusterLightSpot] and [ClusterLightArea] in lights whose ShadowTile is in [0, MaxShadowedSpotLights-1], matching shade_pbr_clustered_layered_spots in [ClusteredBindingsWGSL] and [ClusteredFallbackBindingsWGSL].
func ShadeClusteredPointVisibility(worldPos, normal, viewDir math3d.Vec3, mat PBRMaterial, rig LightRig, lights []ClusterLight, vis LightVisibility, layer uint32) math3d.Vec3 {
	effLayer := EffectiveLayer(layer)
	lo := ShadePointLayered(worldPos, normal, viewDir, mat, rig, vis, effLayer)
	n, v, ok := clusterUnitNormalView(normal, viewDir)
	if !ok {
		return lo
	}
	for i := range lights {
		if lights[i].EffectiveLightMask()&effLayer == 0 {
			continue
		}
		svis := float32(1)
		if lights[i].Kind == ClusterLightSpot || lights[i].Kind == ClusterLightArea {
			svis = vis.spotVisibility(lights[i].ShadowTile)
		} else if lights[i].Kind == ClusterLightPoint {
			svis = vis.pointVisibility(lights[i].ShadowTile)
		}
		lo = lo.Add(clusterLightRadiance(lights[i], worldPos, n, v, mat).Scale(svis))
	}
	return lo
}

// ShadeClusteredGridPoint is [ShadeClusteredPoint] restricted to the lights grid assigned, on its last [ClusterGrid.AssignLights], to the cluster that holds worldPos in a viewportW x viewportH viewport, looked up exactly as shade_pbr_clustered in [ClusteredBindingsWGSL] looks it up.
func ShadeClusteredGridPoint(worldPos, normal, viewDir math3d.Vec3, mat PBRMaterial, rig LightRig, grid *ClusterGrid, view, proj math3d.Mat4, viewportW, viewportH float32) math3d.Vec3 {
	lo := ShadePoint(worldPos, normal, viewDir, mat, rig)
	n, v, ok := clusterUnitNormalView(normal, viewDir)
	if grid == nil || !ok {
		return lo
	}
	viewPos := view.TransformPoint(worldPos)
	clip := proj.MulVec4(viewPos.Vec4(1))
	if clip.W <= 1e-6 {
		return lo
	}
	fragX := (clip.X/clip.W + 1.0) * 0.5 * viewportW
	fragY := (1.0 - clip.Y/clip.W) * 0.5 * viewportH
	tx := clusterClampInt(int(max(fragX, 0)/max(viewportW, 1)*float32(grid.cfg.TilesX)), 0, grid.cfg.TilesX-1)
	ty := clusterClampInt(int(max(fragY, 0)/max(viewportH, 1)*float32(grid.cfg.TilesY)), 0, grid.cfg.TilesY-1)
	sz := grid.SliceForDepth(-viewPos.Z)
	for _, lightIdx := range grid.ClusterLightIndices(tx, ty, sz) {
		l := grid.activeLights[lightIdx]
		if l.EffectiveLightMask()&scene3d.LayerDefault == 0 {
			continue
		}
		lo = lo.Add(clusterLightRadiance(l, worldPos, n, v, mat))
	}
	return lo
}

func clusterUnitNormalView(normal, viewDir math3d.Vec3) (n, v math3d.Vec3, ok bool) {
	nLenSq := normal.LenSq()
	vLenSq := viewDir.LenSq()
	if nLenSq <= minLightDirLenSq || vLenSq <= minLightDirLenSq {
		return math3d.Vec3{}, math3d.Vec3{}, false
	}
	return normal.Scale(float32(1.0 / math.Sqrt(float64(nLenSq)))), viewDir.Scale(float32(1.0 / math.Sqrt(float64(vLenSq)))), true
}

// clusterLightRadiance is the outgoing radiance one local light adds at worldPos for unit n and v, matching cluster_light_radiance in the clustered WGSL, and for a material with sheen or subsurface cluster_light_radiance_features_lobes_shadowed in [ClusteredFeaturesWGSL].
func clusterLightRadiance(l ClusterLight, worldPos, n, v math3d.Vec3, mat PBRMaterial) math3d.Vec3 {
	if l.Kind == ClusterLightArea {
		return areaLightRadianceLobes(l, worldPos, n, v, mat)
	}
	lDir, atten := EvaluateLightAttenuation(l, worldPos)
	if atten <= 0 {
		return math3d.Vec3{}
	}
	var lo math3d.Vec3
	ndotl := n.Dot(lDir)
	if ndotl > 0 {
		mat.specularCut = l.SpecularCut
		brdf := EvaluatePBR(n, v, lDir, mat)
		rad := l.Color.Scale(atten * ndotl)
		if l.Projector != nil {
			var cookie math3d.Vec3
			if l.Kind == ClusterLightSpot {
				cookie = evaluateClusterSpotCookie(l, worldPos)
			} else if l.Kind == ClusterLightPoint {
				cookie = evaluateClusterPointCookie(l, worldPos)
			} else {
				cookie = math3d.Vec3{X: 1, Y: 1, Z: 1}
			}
			rad = math3d.Vec3{X: rad.X * cookie.X, Y: rad.Y * cookie.Y, Z: rad.Z * cookie.Z}
		}
		lo = math3d.Vec3{X: brdf.X * rad.X, Y: brdf.Y * rad.Y, Z: brdf.Z * rad.Z}
	} else if ndotl < 0 {
		blX := sanitizeNonNegativeFinite(mat.Backlight.Color[0])
		blY := sanitizeNonNegativeFinite(mat.Backlight.Color[1])
		blZ := sanitizeNonNegativeFinite(mat.Backlight.Color[2])
		if blX > 0 || blY > 0 || blZ > 0 {
			const invPi = float32(1.0 / 3.14159265)
			rad := l.Color.Scale(atten * (-ndotl) * invPi)
			if l.Projector != nil {
				var cookie math3d.Vec3
				if l.Kind == ClusterLightSpot {
					cookie = evaluateClusterSpotCookie(l, worldPos)
				} else if l.Kind == ClusterLightPoint {
					cookie = evaluateClusterPointCookie(l, worldPos)
				} else {
					cookie = math3d.Vec3{X: 1, Y: 1, Z: 1}
				}
				rad = math3d.Vec3{X: rad.X * cookie.X, Y: rad.Y * cookie.Y, Z: rad.Z * cookie.Z}
			}
			lo = math3d.Vec3{X: blX * rad.X, Y: blY * rad.Y, Z: blZ * rad.Z}
		}
	}
	if ss := subsurfaceLightColor(mat); ss != (math3d.Vec3{}) {
		rad := l.Color.Scale(atten * subsurfaceTerm(ndotl, SubsurfaceWrap(mat.Subsurface.Radius, mat.Curvature)))
		if l.Projector != nil {
			var cookie math3d.Vec3
			if l.Kind == ClusterLightSpot {
				cookie = evaluateClusterSpotCookie(l, worldPos)
			} else if l.Kind == ClusterLightPoint {
				cookie = evaluateClusterPointCookie(l, worldPos)
			} else {
				cookie = math3d.Vec3{X: 1, Y: 1, Z: 1}
			}
			rad = math3d.Vec3{X: rad.X * cookie.X, Y: rad.Y * cookie.Y, Z: rad.Z * cookie.Z}
		}
		lo = lo.Add(math3d.Vec3{X: ss.X * rad.X, Y: ss.Y * rad.Y, Z: ss.Z * rad.Z})
	}
	return lo
}

func areaClipHorizon(a math3d.Vec3, za float32, b math3d.Vec3, zb float32) math3d.Vec3 {
	t := za / (za - zb)
	return a.Add(b.Sub(a).Scale(t))
}

func areaEdgeVector(a, b math3d.Vec3) math3d.Vec3 {
	la := a.Len()
	lb := b.Len()
	if la <= 1e-6 || lb <= 1e-6 {
		return math3d.Vec3{}
	}
	invProd := 1.0 / (la * lb)
	crossAB := a.Cross(b.Sub(a)).Scale(invProd)
	sinTheta := crossAB.Len()
	cosTheta := a.Dot(b) * invProd
	if sinTheta <= 1e-4 && cosTheta > 0 {
		return crossAB.Scale(1.0 + sinTheta*sinTheta/6.0)
	}
	if sinTheta <= 1e-7 {
		return math3d.Vec3{}
	}
	theta := float32(math.Atan2(float64(sinTheta), float64(cosTheta)))
	return crossAB.Scale(theta / sinTheta)
}

func ltcIntegrateQuadCPU(q0, q1, q2, q3 math3d.Vec3) float32 {
	z0, z1, z2, z3 := q0.Z, q1.Z, q2.Z, q3.Z
	var config uint32
	if z0 > 0 {
		config |= 1
	}
	if z1 > 0 {
		config |= 2
	}
	if z2 > 0 {
		config |= 4
	}
	if z3 > 0 {
		config |= 8
	}
	var v0, v1, v2, v3, v4 math3d.Vec3
	var nv uint32
	switch config {
	case 1:
		nv, v0, v1, v2 = 3, q0, areaClipHorizon(q0, z0, q1, z1), areaClipHorizon(q3, z3, q0, z0)
	case 2:
		nv, v0, v1, v2 = 3, q1, areaClipHorizon(q1, z1, q2, z2), areaClipHorizon(q0, z0, q1, z1)
	case 3:
		nv, v0, v1, v2, v3 = 4, q0, q1, areaClipHorizon(q1, z1, q2, z2), areaClipHorizon(q3, z3, q0, z0)
	case 4:
		nv, v0, v1, v2 = 3, q2, areaClipHorizon(q2, z2, q3, z3), areaClipHorizon(q1, z1, q2, z2)
	case 6:
		nv, v0, v1, v2, v3 = 4, q1, q2, areaClipHorizon(q2, z2, q3, z3), areaClipHorizon(q0, z0, q1, z1)
	case 7:
		nv, v0, v1, v2, v3, v4 = 5, q0, q1, q2, areaClipHorizon(q2, z2, q3, z3), areaClipHorizon(q3, z3, q0, z0)
	case 8:
		nv, v0, v1, v2 = 3, q3, areaClipHorizon(q3, z3, q0, z0), areaClipHorizon(q2, z2, q3, z3)
	case 9:
		nv, v0, v1, v2, v3 = 4, q3, q0, areaClipHorizon(q0, z0, q1, z1), areaClipHorizon(q2, z2, q3, z3)
	case 11:
		nv, v0, v1, v2, v3, v4 = 5, q3, q0, q1, areaClipHorizon(q1, z1, q2, z2), areaClipHorizon(q2, z2, q3, z3)
	case 12:
		nv, v0, v1, v2, v3 = 4, q2, q3, areaClipHorizon(q3, z3, q0, z0), areaClipHorizon(q1, z1, q2, z2)
	case 13:
		nv, v0, v1, v2, v3, v4 = 5, q2, q3, q0, areaClipHorizon(q0, z0, q1, z1), areaClipHorizon(q1, z1, q2, z2)
	case 14:
		nv, v0, v1, v2, v3, v4 = 5, q1, q2, q3, areaClipHorizon(q3, z3, q0, z0), areaClipHorizon(q0, z0, q1, z1)
	case 15:
		nv, v0, v1, v2, v3 = 4, q0, q1, q2, q3
	default:
		return 0
	}
	flux := areaEdgeVector(v0, v1).Add(areaEdgeVector(v1, v2))
	switch nv {
	case 3:
		flux = flux.Add(areaEdgeVector(v2, v0))
	case 4:
		flux = flux.Add(areaEdgeVector(v2, v3)).Add(areaEdgeVector(v3, v0))
	default:
		flux = flux.Add(areaEdgeVector(v2, v3)).Add(areaEdgeVector(v3, v4)).Add(areaEdgeVector(v4, v0))
	}
	const invTwoPi = float32(1.0 / (2.0 * 3.14159265))
	return max(flux.Z*invTwoPi, 0)
}

func areaGGXRepPointCPU(n, v, lSpec, f0 math3d.Vec3, ndotv, a2, specNorm, invD2 float32) math3d.Vec3 {
	ndotlSpec := n.Dot(lSpec)
	if ndotlSpec <= 0 {
		return math3d.Vec3{}
	}
	hsRaw := v.Add(lSpec)
	hsLen2 := hsRaw.LenSq()
	if hsLen2 <= 1e-8 {
		return math3d.Vec3{}
	}
	hs := hsRaw.Scale(float32(1.0 / math.Sqrt(float64(hsLen2))))
	ndoth := max(n.Dot(hs), 0)
	vdoth := max(v.Dot(hs), 0)
	const pi = float32(3.14159265)
	denom := ndoth*ndoth*(a2-1.0) + 1.0
	dGGX := a2 / (pi * denom * denom)
	gv := ndotlSpec * float32(math.Sqrt(float64(ndotv*ndotv*(1.0-a2)+a2)))
	gl := ndotv * float32(math.Sqrt(float64(ndotlSpec*ndotlSpec*(1.0-a2)+a2)))
	vis := 0.5 / max(gv+gl, 1e-6)
	ts := math3d.Clamp(1.0-vdoth, 0, 1)
	ts5 := ts * ts * ts * ts * ts
	fSpec := math3d.Vec3{
		X: f0.X + (1-f0.X)*ts5,
		Y: f0.Y + (1-f0.Y)*ts5,
		Z: f0.Z + (1-f0.Z)*ts5,
	}
	return fSpec.Scale(dGGX * vis * specNorm * invD2 * ndotlSpec)
}

func areaDiffuseFresnelCPU(v, lDir, f0 math3d.Vec3) math3d.Vec3 {
	hdRaw := v.Add(lDir)
	hdLen2 := hdRaw.LenSq()
	if hdLen2 <= 1e-8 {
		return f0
	}
	hd := hdRaw.Scale(float32(1.0 / math.Sqrt(float64(hdLen2))))
	vdoth := max(v.Dot(hd), 0)
	td := math3d.Clamp(1.0-vdoth, 0, 1)
	td5 := td * td * td * td * td
	return math3d.Vec3{
		X: f0.X + (1-f0.X)*td5,
		Y: f0.Y + (1-f0.Y)*td5,
		Z: f0.Z + (1-f0.Z)*td5,
	}
}

func areaRangeWindowCPU(closestDist, lightRange float32) float32 {
	if lightRange <= 0 {
		return 1
	}
	ratio := closestDist / lightRange
	ratio2 := ratio * ratio
	w := math3d.Clamp(1.0-ratio2*ratio2, 0, 1)
	return w * w
}

func areaCookieLODCPU(tex *GPUTexture, blurFrac float32) float32 {
	if tex == nil {
		return 0
	}
	dim := float32(max(tex.width, tex.height))
	if dim <= 1 {
		return 0
	}
	return float32(math.Log2(math.Max(float64(blurFrac*dim*0.5), 1.0)))
}

// areaLightRadiance evaluates outgoing radiance from a [ClusterLightArea] (rect, disk, tube, or
// sphere, optionally two-sided and/or textured via Projector) at worldPos for unit surface normal n
// and unit view direction v, matching area_light_radiance in WGSL.
func areaLightRadiance(l ClusterLight, worldPos, n, v math3d.Vec3, mat PBRMaterial) math3d.Vec3 {
	if !l.isActive() {
		return math3d.Vec3{}
	}
	halfW := l.HalfWidth
	halfH := l.HalfHeight
	if l.Shape == AreaShapeSphere && halfH <= 0 {
		halfH = halfW
	}
	if halfW <= 0 || halfH <= 0 {
		return math3d.Vec3{}
	}

	lightN, right := l.normalizedAreaAxes()
	toCenter := l.Position.Sub(worldPos)
	// A normal facing away from v shades with n·v clamped, as EvaluatePBR does.
	ndotv := max(n.Dot(v), 1e-4)
	m := math3d.Clamp(mat.Metallic, 0, 1)
	r := math3d.Clamp(mat.Roughness, minPerceptualRoughness, 1)
	a := r * r
	a2 := a * a
	const pi = float32(3.14159265)
	baseColor := mat.BaseColor
	f0 := math3d.Vec3{
		X: dielectricF0*(1-m) + baseColor.X*m,
		Y: dielectricF0*(1-m) + baseColor.Y*m,
		Z: dielectricF0*(1-m) + baseColor.Z*m,
	}

	// Sphere area light: exact horizon-clipped spherical cap diffuse + Karis sphere representative-point specular.
	if l.Shape == AreaShapeSphere {
		radius := halfW
		distSq := toCenter.LenSq()
		dist := float32(math.Sqrt(float64(max(distSq, 1e-8))))
		rangeWindow := areaRangeWindowCPU(max(dist-radius, 0), l.Range)
		if rangeWindow <= 0 {
			return math3d.Vec3{}
		}
		lDir := toCenter.Scale(1.0 / max(dist, 1e-4))
		h := math3d.Clamp(radius/max(dist, radius), 0, 1)
		iSph := clippedDiskIrradiance(n.Dot(lDir), h)
		var diffRad math3d.Vec3
		if iSph > 0 {
			fDiff := areaDiffuseFresnelCPU(v, lDir, f0)
			scale := (1.0 - m) * iSph / (pi * radius * radius)
			diffRad = math3d.Vec3{
				X: (1 - fDiff.X) * baseColor.X * scale,
				Y: (1 - fDiff.Y) * baseColor.Y * scale,
				Z: (1 - fDiff.Z) * baseColor.Z * scale,
			}
		}
		rDir := n.Scale(2.0 * n.Dot(v)).Sub(v)
		centerToRay := rDir.Scale(toCenter.Dot(rDir)).Sub(toCenter)
		c2rLen := centerToRay.Len()
		toRep := toCenter.Add(centerToRay.Scale(math3d.Clamp(radius/max(c2rLen, 1e-6), 0, 1)))
		var specRad math3d.Vec3
		if repDistSq := toRep.LenSq(); repDistSq > minLightDirLenSq {
			repDist := float32(math.Sqrt(float64(repDistSq)))
			lSpec := toRep.Scale(1.0 / repDist)
			aPrime := math3d.Clamp(a+radius/(2.0*max(dist, radius)), 0, 1)
			specNorm := (a / aPrime) * (a / aPrime)
			invD2 := 1.0 / max(repDistSq, minPointLightDistSq)
			specRad = areaGGXRepPointCPU(n, v, lSpec, f0, ndotv, a2, specNorm, invD2)
		}
		if l.Projector != nil {
			up := right.Cross(lightN)
			sampleSph := func(dir math3d.Vec3, blur float32) math3d.Vec3 {
				lx := dir.Dot(right)
				ly := dir.Dot(up)
				lz := dir.Dot(lightN)
				var phi float32
				if math.Abs(float64(lx))+math.Abs(float64(lz)) > 1e-8 {
					phi = float32(math.Atan2(float64(lx), float64(lz)))
				}
				u := phi/(2*pi) + 0.5
				vv := 0.5 - float32(math.Asin(float64(clampRange(ly, -1, 1))))/pi
				return l.Projector.sampleLinearRGBMip(u, vv, areaCookieLODCPU(l.Projector, blur))
			}
			cd := sampleSph(lDir.Scale(-1), clamp01(dist/max(radius, 1e-4)*0.5))
			sNeg := math3d.Vec3{Z: -1}
			if repDistSq := toRep.LenSq(); repDistSq > 1e-12 {
				sNeg = toRep.Scale(-1.0 / float32(math.Sqrt(float64(repDistSq))))
			}
			cs := sampleSph(sNeg, clamp01(r*dist/max(radius, 1e-4)))
			diffRad = math3d.Vec3{X: diffRad.X * cd.X, Y: diffRad.Y * cd.Y, Z: diffRad.Z * cd.Z}
			specRad = math3d.Vec3{X: specRad.X * cs.X, Y: specRad.Y * cs.Y, Z: specRad.Z * cs.Z}
		}
		rad := l.Color.Scale(l.Intensity * rangeWindow)
		total := diffRad.Add(specRad.Scale(1 - l.SpecularCut))
		return math3d.Vec3{X: total.X * rad.X, Y: total.Y * rad.Y, Z: total.Z * rad.Z}
	}

	// Tube area light: horizon-clipped Picott/Karis segment diffuse + Karis capsule-tube specular.
	if l.Shape == AreaShapeTube {
		radius := halfH
		segHalf := right.Scale(halfW)
		p0 := toCenter.Sub(segHalf)
		p1 := toCenter.Add(segHalf)
		segLen := 2.0 * halfW
		tClose := math3d.Clamp(-p0.Dot(right)/max(segLen, 1e-6), 0, 1)
		closestSeg := p0.Add(right.Scale(segLen * tClose))
		rangeWindow := areaRangeWindowCPU(max(closestSeg.Len()-radius, 0), l.Range)
		if rangeWindow <= 0 {
			return math3d.Vec3{}
		}

		// Diffuse: horizon-clipped segment integral.
		var diffRad math3d.Vec3
		z0 := p0.Dot(n)
		z1 := p1.Dot(n)
		if z0 > 0 || z1 > 0 {
			aPt, bPt := p0, p1
			if z0 <= 0 {
				aPt = areaClipHorizon(p1, z1, p0, z0)
			} else if z1 <= 0 {
				bPt = areaClipHorizon(p0, z0, p1, z1)
			}
			frac := clamp01(bPt.Sub(aPt).Len() / max(segLen, 1e-6))
			la := max(aPt.Len(), max(radius, 1e-4))
			lb := max(bPt.Len(), max(radius, 1e-4))
			num := max(aPt.Dot(n)/la, 0) + max(bPt.Dot(n)/lb, 0)
			den := max(la*lb+aPt.Dot(bPt), max(radius*radius, 1e-4))
			irrad := frac * num / den
			if irrad > 0 {
				lDiff := closestSeg.Norm()
				fDiff := areaDiffuseFresnelCPU(v, lDiff, f0)
				scale := (1.0 - m) * irrad / pi
				diffRad = math3d.Vec3{
					X: (1 - fDiff.X) * baseColor.X * scale,
					Y: (1 - fDiff.Y) * baseColor.Y * scale,
					Z: (1 - fDiff.Z) * baseColor.Z * scale,
				}
			}
		}

		// Specular: Karis closest point on segment to reflection ray + capsule radius offset.
		rDir := n.Scale(2.0 * n.Dot(v)).Sub(v)
		ld := p1.Sub(p0)
		rDotL0 := rDir.Dot(p0)
		rDotLd := rDir.Dot(ld)
		l0DotLd := p0.Dot(ld)
		ldLen2 := ld.LenSq()
		tSeg := math3d.Clamp((rDotL0*rDotLd-l0DotLd)/max(ldLen2-rDotLd*rDotLd, 1e-6), 0, 1)
		toSeg := p0.Add(ld.Scale(tSeg))
		c2r := rDir.Scale(toSeg.Dot(rDir)).Sub(toSeg)
		toRep := toSeg.Add(c2r.Scale(math3d.Clamp(radius/max(c2r.Len(), 1e-6), 0, 1)))
		var specRad math3d.Vec3
		if repDistSq := toRep.LenSq(); repDistSq > minLightDirLenSq {
			repDist := float32(math.Sqrt(float64(repDistSq)))
			lSpec := toRep.Scale(1.0 / repDist)
			aRad := math3d.Clamp(a+radius/(2.0*max(repDist, radius)), 0, 1)
			aLen := math3d.Clamp(a+halfW/(2.0*max(repDist, 1e-2)), 0, 1)
			specNorm := (a / aRad) * (a / aLen)
			invD2 := 1.0 / max(repDistSq, minPointLightDistSq)
			specRad = areaGGXRepPointCPU(n, v, lSpec, f0, ndotv, a2, specNorm, invD2)
		}
		if l.Projector != nil {
			dClose := closestSeg.Len()
			cd := l.Projector.sampleLinearRGBMip(tClose, 0.5, areaCookieLODCPU(l.Projector, clamp01(dClose/max(halfW, 1e-4)*0.5)))
			cs := l.Projector.sampleLinearRGBMip(tSeg, 0.5, areaCookieLODCPU(l.Projector, clamp01(r*toRep.Len()/max(halfW, 1e-4))))
			diffRad = math3d.Vec3{X: diffRad.X * cd.X, Y: diffRad.Y * cd.Y, Z: diffRad.Z * cd.Z}
			specRad = math3d.Vec3{X: specRad.X * cs.X, Y: specRad.Y * cs.Y, Z: specRad.Z * cs.Z}
		}
		rad := l.Color.Scale(l.Intensity * rangeWindow)
		total := diffRad.Add(specRad.Scale(1 - l.SpecularCut))
		return math3d.Vec3{X: total.X * rad.X, Y: total.Y * rad.Y, Z: total.Z * rad.Z}
	}

	// Planar emitters: AreaShapeRect and AreaShapeDisk.
	rel := worldPos.Sub(l.Position)
	origUp := right.Cross(lightN)
	dPlane := rel.Dot(lightN)
	if dPlane <= 0 {
		if !l.TwoSided || dPlane >= -1e-6 {
			return math3d.Vec3{}
		}
		lightN = lightN.Scale(-1)
		dPlane = -dPlane
	}
	up := right.Cross(lightN)

	// Closest point on rectangle or inscribed ellipse for smooth range windowing.
	localU := rel.Dot(right)
	localV := rel.Dot(up)
	var clU, clV float32
	if l.Shape == AreaShapeDisk {
		nu := localU / halfW
		nv := localV / halfH
		r2 := nu*nu + nv*nv
		if r2 > 1 {
			invR := float32(1.0 / math.Sqrt(float64(r2)))
			nu *= invR
			nv *= invR
		}
		clU = nu * halfW
		clV = nv * halfH
	} else {
		clU = math3d.Clamp(localU, -halfW, halfW)
		clV = math3d.Clamp(localV, -halfH, halfH)
	}
	toClosest := toCenter.Add(right.Scale(clU)).Add(up.Scale(clV))
	closestDist := float32(math.Sqrt(float64(max(toClosest.LenSq(), 0))))
	rangeWindow := areaRangeWindowCPU(closestDist, l.Range)
	if rangeWindow <= 0 {
		return math3d.Vec3{}
	}

	// Orthonormal shading frame (t1, t2, n) aligned with view projection onto tangent plane.
	t1Raw := v.Sub(n.Scale(v.Dot(n)))
	var t1 math3d.Vec3
	if t1Len2 := t1Raw.LenSq(); t1Len2 > 1e-10 {
		t1 = t1Raw.Scale(float32(1.0 / math.Sqrt(float64(t1Len2))))
	} else {
		ref := math3d.Vec3{Y: 1}
		if math.Abs(float64(n.Y)) > 0.9 {
			ref = math3d.Vec3{X: 1}
		}
		t1 = ref.Cross(n).Norm()
	}
	t2 := n.Cross(t1)
	toLocal := func(w math3d.Vec3) math3d.Vec3 {
		return math3d.Vec3{X: w.Dot(t1), Y: w.Dot(t2), Z: w.Dot(n)}
	}
	m00, m02, m20, m22, fScale, fBias := ltcSampleCPU(r, ndotv)
	applyMinv := func(p math3d.Vec3) math3d.Vec3 {
		return math3d.Vec3{X: m00*p.X + m02*p.Z, Y: p.Y, Z: m20*p.X + m22*p.Z}
	}
	specFresnel := math3d.Vec3{
		X: f0.X*fScale + fBias,
		Y: f0.Y*fScale + fBias,
		Z: f0.Z*fScale + fBias,
	}

	ex := right.Scale(halfW)
	ey := up.Scale(halfH)
	var iDiff, iSpec, area float32
	if l.Shape == AreaShapeDisk {
		area = pi * halfW * halfH
		lc := toLocal(toCenter)
		lv1 := toLocal(ex)
		lv2 := toLocal(ey)
		iDiff = ltcEvaluateDisk(lc, lv1, lv2)
		iSpec = ltcEvaluateDisk(applyMinv(lc), applyMinv(lv1), applyMinv(lv2))
	} else {
		area = 4.0 * halfW * halfH
		l0 := toLocal(toCenter.Sub(ex).Sub(ey))
		l1 := toLocal(toCenter.Add(ex).Sub(ey))
		l2 := toLocal(toCenter.Add(ex).Add(ey))
		l3 := toLocal(toCenter.Sub(ex).Add(ey))
		iDiff = ltcIntegrateQuadCPU(l0, l1, l2, l3)
		iSpec = ltcIntegrateQuadCPU(applyMinv(l0), applyMinv(l1), applyMinv(l2), applyMinv(l3))
	}

	var diffRad, specRad math3d.Vec3
	if area > 0 {
		if iDiff > 0 {
			lDiff := toCenter
			if lLen := lDiff.Len(); lLen > 1e-8 {
				lDiff = lDiff.Scale(1.0 / lLen)
			}
			fDiff := areaDiffuseFresnelCPU(v, lDiff, f0)
			scale := (1.0 - m) * iDiff / area
			diffRad = math3d.Vec3{
				X: (1 - fDiff.X) * baseColor.X * scale,
				Y: (1 - fDiff.Y) * baseColor.Y * scale,
				Z: (1 - fDiff.Z) * baseColor.Z * scale,
			}
		}
		if iSpec > 0 {
			specRad = specFresnel.Scale(iSpec / area)
		}
	}

	if l.Projector != nil {
		minHalf := max(min(halfW, halfH), 1e-4)
		// Diffuse cookie UV from closest point on the emitter plane.
		du := math3d.Clamp(rel.Dot(right)/max(2.0*halfW, 1e-6)+0.5, 0, 1)
		dv := math3d.Clamp(0.5-rel.Dot(origUp)/max(2.0*halfH, 1e-6), 0, 1)
		cd := l.Projector.sampleLinearRGBMip(du, dv, areaCookieLODCPU(l.Projector, clamp01(dPlane/minHalf*0.5)))

		// Specular cookie UV from reflection ray intersection with emitter plane.
		// Fall back to (du, dv) at max mip blur when the reflection points away from the emitter plane.
		rDir := n.Scale(2.0 * n.Dot(v)).Sub(v)
		negRDotN := -rDir.Dot(lightN)
		var cs math3d.Vec3
		if negRDotN > 1e-4 {
			tPlane := min(dPlane/negRDotN, (dPlane+halfW+halfH)*1000.0)
			planeHit := rDir.Scale(tPlane).Sub(toCenter)
			su := math3d.Clamp(planeHit.Dot(right)/max(2.0*halfW, 1e-6)+0.5, 0, 1)
			sv := math3d.Clamp(0.5-planeHit.Dot(origUp)/max(2.0*halfH, 1e-6), 0, 1)
			cs = l.Projector.sampleLinearRGBMip(su, sv, areaCookieLODCPU(l.Projector, clamp01(r*tPlane/minHalf)))
		} else {
			cs = l.Projector.sampleLinearRGBMip(du, dv, areaCookieLODCPU(l.Projector, 1.0))
		}

		diffRad = math3d.Vec3{X: diffRad.X * cd.X, Y: diffRad.Y * cd.Y, Z: diffRad.Z * cd.Z}
		specRad = math3d.Vec3{X: specRad.X * cs.X, Y: specRad.Y * cs.Y, Z: specRad.Z * cs.Z}
	}

	rad := l.Color.Scale(l.Intensity * rangeWindow)
	total := diffRad.Add(specRad.Scale(1 - l.SpecularCut))
	return math3d.Vec3{X: total.X * rad.X, Y: total.Y * rad.Y, Z: total.Z * rad.Z}
}

// DeviceSupportsClusteredLighting reports whether dev exposes the fragment storage-buffer capability and binding size needed for the clustered forward shading path. Because cluster assignment runs on the CPU, compute shaders are not required (so Apple Metal devices exposing StorageBuffers without Compute use the full clustered path). Devices without storage buffers (such as WebGL 2, OpenGL ES 3.0, Linux GtkGLArea, or headless tests under nsgotest.NoGPUCompute) fall back to the uniform-buffer path automatically.
func DeviceSupportsClusteredLighting(dev *gpu.Device) bool {
	if dev == nil {
		return false
	}
	caps := dev.Capabilities()
	return caps.Features.StorageBuffers &&
		caps.Limits.MaxStorageBufferBindingSize >= clusterMinStorageBindingBytes
}

// ClusteredBindingsWGSL is [LightWGSL] (the [LightRig] block at [LightGroup] binding 0 and its PBR helpers) plus the clustered forward bindings at bindings 1 to 4 of the same group and these helpers:
//
//   - shade_pbr_clustered(world_pos, normal, view_dir, base_color, metallic, roughness, frag_pos) -> vec3<f32>
//   - shade_pbr_clustered_visibility(world_pos, normal, view_dir, base_color, metallic, roughness, directional0_vis, point0_vis, spot0_vis, frag_pos) -> vec3<f32>
//
// They return shade_pbr / shade_pbr_visibility for the rig plus every local light binned into the cluster that holds the fragment, each shaded with pbr_brdf, point_light_attenuation and spot_cone_attenuation, so it matches [ShadeClusteredGridPoint]. frag_pos is the fragment's @builtin(position). Prepend [CameraWGSL], which supplies camera.view for the depth slice, and pair it with a [ClusteredLightSystem] in clustered mode; [ClusteredFallbackBindingsWGSL] declares the same helpers for the fallback path.
//
// Depth slicing is a 6-step binary search over the uniform split-depth table, the same search [ClusterGrid.SliceForDepth] runs on the CPU, so a fragment lands in the slice the CPU binned its lights for.
const ClusteredBindingsWGSL = LightWGSL + clusteredStorageWGSL

// ClusteredFallbackBindingsWGSL is [LightWGSL] plus the fallback uniform block at [LightGroup] binding 1 and shade_pbr_clustered / shade_pbr_clustered_visibility with the same signatures as in [ClusteredBindingsWGSL], using no storage buffers or compute, for WebGL 2 and OpenGL ES 3.0 targets. frag_pos is ignored: every uploaded light is evaluated for every fragment.
const ClusteredFallbackBindingsWGSL = LightWGSL + clusteredFallbackWGSL

// ClusteredLocalBindingsWGSL returns the clustered local-light WGSL declarations (after [LightWGSL]) with bindings placed at @group(group) starting at baseBinding (params at baseBinding, lights at baseBinding+1, cells at baseBinding+2, indices at baseBinding+3), declaring shade_pbr_clustered and shade_pbr_clustered_visibility.
func ClusteredLocalBindingsWGSL(group, baseBinding uint32) string {
	return strings.NewReplacer(
		"@group(1) @binding(3)", fmt.Sprintf("@group(%d) @binding(%d)", group, baseBinding),
		"@group(1) @binding(4)", fmt.Sprintf("@group(%d) @binding(%d)", group, baseBinding+1),
		"@group(1) @binding(5)", fmt.Sprintf("@group(%d) @binding(%d)", group, baseBinding+2),
		"@group(1) @binding(6)", fmt.Sprintf("@group(%d) @binding(%d)", group, baseBinding+3),
	).Replace(clusteredStorageWGSL)
}

// ClusteredFallbackLocalBindingsWGSL returns the fallback local-light WGSL declarations (after [LightWGSL]) with the fallback uniform block placed at @group(group) @binding(baseBinding), declaring shade_pbr_clustered and shade_pbr_clustered_visibility.
func ClusteredFallbackLocalBindingsWGSL(group, baseBinding uint32) string {
	return strings.NewReplacer(
		"@group(1) @binding(3)", fmt.Sprintf("@group(%d) @binding(%d)", group, baseBinding),
	).Replace(clusteredFallbackWGSL)
}

// clusterLightStructWGSL declares the local-light GPU record shared by clustered and fallback paths.
const clusterLightStructWGSL = `
struct ClusterLightGPU {
	pos_range: vec4<f32>,
	color_intensity: vec4<f32>,
	dir_kind: vec4<f32>,
	spot_params: vec4<f32>,
	mask_pad: vec4<u32>,
	cookie_view_proj: mat4x4<f32>,
	cookie_uv_rect: vec4<f32>,
}
`

// clusterLightRadianceWGSL declares LTC sampling and cluster_light_radiance / cluster_light_radiance_shadowed,
// matching clusterLightRadiance. Placed after the uniform buffer declaration and ltc_read_mat / ltc_read_amp
// helpers so zero extra GPU texture bindings are required and every helper is declared before its callers.
const clusterLightRadianceWGSL = `
fn ltc_sample_mat(u: f32, v: f32) -> vec4<f32> {
	let fx = clamp(u, 0.0, 1.0) * 15.0;
	let fy = clamp(v, 0.0, 1.0) * 15.0;
	let x0 = min(u32(floor(fx)), 15u);
	let y0 = min(u32(floor(fy)), 15u);
	let x1 = min(x0 + 1u, 15u);
	let y1 = min(y0 + 1u, 15u);
	let tx = fx - f32(x0);
	let ty = fy - f32(y0);
	let r0 = y0 * 16u;
	let r1 = y1 * 16u;
	let top = mix(ltc_read_mat(r0 + x0), ltc_read_mat(r0 + x1), tx);
	let bot = mix(ltc_read_mat(r1 + x0), ltc_read_mat(r1 + x1), tx);
	return mix(top, bot, ty);
}

fn ltc_sample_amp(u: f32, v: f32) -> vec2<f32> {
	let fx = clamp(u, 0.0, 1.0) * 15.0;
	let fy = clamp(v, 0.0, 1.0) * 15.0;
	let x0 = min(u32(floor(fx)), 15u);
	let y0 = min(u32(floor(fy)), 15u);
	let x1 = min(x0 + 1u, 15u);
	let y1 = min(y0 + 1u, 15u);
	let tx = fx - f32(x0);
	let ty = fy - f32(y0);
	let r0 = y0 * 16u;
	let r1 = y1 * 16u;
	let top = mix(ltc_read_amp(r0 + x0), ltc_read_amp(r0 + x1), tx);
	let bot = mix(ltc_read_amp(r1 + x0), ltc_read_amp(r1 + x1), tx);
	return mix(top, bot, ty);
}

fn area_clip_horizon(a: vec3<f32>, za: f32, b: vec3<f32>, zb: f32) -> vec3<f32> {
	let t = za / (za - zb);
	return a + (b - a) * t;
}

fn area_edge_vector(a: vec3<f32>, b: vec3<f32>) -> vec3<f32> {
	let la = length(a);
	let lb = length(b);
	if (la <= 1e-6 || lb <= 1e-6) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let inv_prod = 1.0 / (la * lb);
	let cross_ab = cross(a, b - a) * inv_prod;
	let sin_theta = length(cross_ab);
	let cos_theta = dot(a, b) * inv_prod;
	if (sin_theta <= 1e-4 && cos_theta > 0.0) {
		return cross_ab * (1.0 + sin_theta * sin_theta / 6.0);
	}
	if (sin_theta <= 1e-7) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let theta = atan2(sin_theta, cos_theta);
	return cross_ab * (theta / sin_theta);
}

fn ltc_integrate_quad(q0: vec3<f32>, q1: vec3<f32>, q2: vec3<f32>, q3: vec3<f32>) -> f32 {
	let z0 = q0.z;
	let z1 = q1.z;
	let z2 = q2.z;
	let z3 = q3.z;
	var config: u32 = 0u;
	if (z0 > 0.0) { config = config + 1u; }
	if (z1 > 0.0) { config = config + 2u; }
	if (z2 > 0.0) { config = config + 4u; }
	if (z3 > 0.0) { config = config + 8u; }
	var v0 = q0;
	var v1 = q1;
	var v2 = q2;
	var v3 = q3;
	var v4 = q0;
	var nv: u32 = 0u;
	if (config == 1u) {
		nv = 3u; v0 = q0; v1 = area_clip_horizon(q0, z0, q1, z1); v2 = area_clip_horizon(q3, z3, q0, z0);
	} else if (config == 2u) {
		nv = 3u; v0 = q1; v1 = area_clip_horizon(q1, z1, q2, z2); v2 = area_clip_horizon(q0, z0, q1, z1);
	} else if (config == 3u) {
		nv = 4u; v0 = q0; v1 = q1; v2 = area_clip_horizon(q1, z1, q2, z2); v3 = area_clip_horizon(q3, z3, q0, z0);
	} else if (config == 4u) {
		nv = 3u; v0 = q2; v1 = area_clip_horizon(q2, z2, q3, z3); v2 = area_clip_horizon(q1, z1, q2, z2);
	} else if (config == 6u) {
		nv = 4u; v0 = q1; v1 = q2; v2 = area_clip_horizon(q2, z2, q3, z3); v3 = area_clip_horizon(q0, z0, q1, z1);
	} else if (config == 7u) {
		nv = 5u; v0 = q0; v1 = q1; v2 = q2; v3 = area_clip_horizon(q2, z2, q3, z3); v4 = area_clip_horizon(q3, z3, q0, z0);
	} else if (config == 8u) {
		nv = 3u; v0 = q3; v1 = area_clip_horizon(q3, z3, q0, z0); v2 = area_clip_horizon(q2, z2, q3, z3);
	} else if (config == 9u) {
		nv = 4u; v0 = q3; v1 = q0; v2 = area_clip_horizon(q0, z0, q1, z1); v3 = area_clip_horizon(q2, z2, q3, z3);
	} else if (config == 11u) {
		nv = 5u; v0 = q3; v1 = q0; v2 = q1; v3 = area_clip_horizon(q1, z1, q2, z2); v4 = area_clip_horizon(q2, z2, q3, z3);
	} else if (config == 12u) {
		nv = 4u; v0 = q2; v1 = q3; v2 = area_clip_horizon(q3, z3, q0, z0); v3 = area_clip_horizon(q1, z1, q2, z2);
	} else if (config == 13u) {
		nv = 5u; v0 = q2; v1 = q3; v2 = q0; v3 = area_clip_horizon(q0, z0, q1, z1); v4 = area_clip_horizon(q1, z1, q2, z2);
	} else if (config == 14u) {
		nv = 5u; v0 = q1; v1 = q2; v2 = q3; v3 = area_clip_horizon(q3, z3, q0, z0); v4 = area_clip_horizon(q0, z0, q1, z1);
	} else if (config == 15u) {
		nv = 4u; v0 = q0; v1 = q1; v2 = q2; v3 = q3;
	}
	if (nv < 3u) {
		return 0.0;
	}
	var flux = area_edge_vector(v0, v1) + area_edge_vector(v1, v2);
	if (nv == 3u) {
		flux = flux + area_edge_vector(v2, v0);
	} else if (nv == 4u) {
		flux = flux + area_edge_vector(v2, v3) + area_edge_vector(v3, v0);
	} else {
		flux = flux + area_edge_vector(v2, v3) + area_edge_vector(v3, v4) + area_edge_vector(v4, v0);
	}
	return max(flux.z * 0.15915494, 0.0);
}

fn clipped_disk_irradiance(z_in: f32, h_in: f32) -> f32 {
	let h = clamp(h_in, 0.0, 1.0);
	if (h <= 0.0) {
		return 0.0;
	}
	let z = clamp(z_in, -1.0, 1.0);
	if (z >= h) {
		return z * h * h;
	}
	if (z <= -h) {
		return 0.0;
	}
	let cos_alpha = sqrt(max(1.0 - h * h, 0.0));
	let sin_theta = sqrt(max(1.0 - z * z, 1e-8));
	let phi0 = acos(clamp(-z * cos_alpha / max(sin_theta * h, 1e-6), -1.0, 1.0));
	let psi0 = acos(clamp(cos_alpha / max(sin_theta, 1e-6), -1.0, 1.0));
	let rad = sqrt(max(h * h - z * z, 0.0));
	return max((z * h * h * phi0 + psi0 - cos_alpha * rad) * 0.31830989, 0.0);
}

fn ltc_evaluate_disk(c: vec3<f32>, v1: vec3<f32>, v2: vec3<f32>) -> f32 {
	let scale = max(length(c), max(length(v1), length(v2)));
	if (scale <= 1e-8) {
		return 0.0;
	}
	let inv_s = 1.0 / scale;
	let cs = c * inv_s;
	let u1 = v1 * inv_s;
	let u2 = v2 * inv_s;
	let cs_len = length(cs);
	let cr = cross(u1, u2);
	let cr_len = length(cr);
	if (cr_len <= 1e-12) {
		return 0.0;
	}
	if (cs_len > 1e-4 && (dot(u1, u1) + dot(u2, u2)) < 1e-4 * cs_len * cs_len) {
		let l_sm = abs(dot(cs, cr)) / max(cs_len * cs_len * cs_len, 1e-8);
		return clipped_disk_irradiance(cs.z / cs_len, sqrt(max(clamp(l_sm, 0.0, 1.0), 0.0)));
	}
	let s00 = cs.x * cs.x - u1.x * u1.x - u2.x * u2.x;
	let s11 = cs.y * cs.y - u1.y * u1.y - u2.y * u2.y;
	let s22 = cs.z * cs.z - u1.z * u1.z - u2.z * u2.z;
	let s01 = cs.x * cs.y - u1.x * u1.y - u2.x * u2.y;
	let s02 = cs.x * cs.z - u1.x * u1.z - u2.x * u2.z;
	let s12 = cs.y * cs.z - u1.y * u1.z - u2.y * u2.z;

	let p1 = s01 * s01 + s02 * s02 + s12 * s12;
	let q = (s00 + s11 + s22) / 3.0;
	let d0 = s00 - q;
	let d1 = s11 - q;
	let d2 = s22 - q;
	let p2 = d0 * d0 + d1 * d1 + d2 * d2 + 2.0 * p1;
	let p = sqrt(max(p2 / 6.0, 0.0));
	if (p <= 1e-8) {
		return 0.0;
	}
	var lam_max: f32 = 0.0;
	var lam_mid: f32 = 0.0;
	var lam_min: f32 = 0.0;
	if (p1 <= 1e-12 * p2) {
		lam_max = max(s00, max(s11, s22));
		lam_min = min(s00, min(s11, s22));
		lam_mid = (s00 + s11 + s22) - lam_max - lam_min;
	} else {
		let inv_p = 1.0 / p;
		let b00 = d0 * inv_p;
		let b11 = d1 * inv_p;
		let b22 = d2 * inv_p;
		let b01 = s01 * inv_p;
		let b02 = s02 * inv_p;
		let b12 = s12 * inv_p;
		let det_b = b00 * (b11 * b22 - b12 * b12) - b01 * (b01 * b22 - b12 * b02) + b02 * (b01 * b12 - b11 * b02);
		let phi = acos(clamp(det_b * 0.5, -1.0, 1.0)) / 3.0;
		lam_max = q + 2.0 * p * cos(phi);
		lam_min = q + 2.0 * p * cos(phi + 2.09439510);
		lam_mid = 3.0 * q - lam_max - lam_min;
	}
	if (lam_max <= 1e-12) {
		if (lam_min < -1e-6 && lam_mid < -1e-6) {
			var plane_n = cr / cr_len;
			if (dot(plane_n, cs) < 0.0) {
				plane_n = -plane_n;
			}
			return clipped_disk_irradiance(plane_n.z, 1.0);
		}
		return 0.0;
	}
	let r0 = vec3<f32>(s00 - lam_max, s01, s02);
	let r1 = vec3<f32>(s01, s11 - lam_max, s12);
	let r2 = vec3<f32>(s02, s12, s22 - lam_max);
	var best = cross(r0, r1);
	var best_l2 = dot(best, best);
	let c12 = cross(r1, r2);
	let c12_l2 = dot(c12, c12);
	if (c12_l2 > best_l2) {
		best = c12;
		best_l2 = c12_l2;
	}
	let c20 = cross(r2, r0);
	let c20_l2 = dot(c20, c20);
	if (c20_l2 > best_l2) {
		best = c20;
		best_l2 = c20_l2;
	}
	if (best_l2 <= 1e-16) {
		if (cs_len > 1e-8) {
			best = cs / cs_len;
		} else {
			return 0.0;
		}
	} else {
		best = best / sqrt(best_l2);
	}
	if (dot(best, cs) < 0.0) {
		best = -best;
	}
	let a2 = max(-lam_min / lam_max, 0.0);
	let b2 = max(-lam_mid / lam_max, 0.0);
	let fa = a2 / (1.0 + a2);
	let fb = b2 / (1.0 + b2);
	let l_val = sqrt(max(fa * fb, 0.0));
	return clipped_disk_irradiance(best.z, sqrt(max(clamp(l_val, 0.0, 1.0), 0.0)));
}

fn sample_area_cookie(uv: vec2<f32>, cookie_uv_rect: vec4<f32>, blur_frac: f32) -> vec3<f32> {
	let atlas_dims = max(vec2<f32>(textureDimensions(spot_cookie_atlas)), vec2<f32>(1.0, 1.0));
	let inv_atlas = vec2<f32>(1.0, 1.0) / atlas_dims;
	let tile_origin = cookie_uv_rect.xy - 0.5 * inv_atlas;
	let tile_span = cookie_uv_rect.zw + inv_atlas;
	let tile_px = max(tile_span.x * atlas_dims.x, 1.0);
	let max_lod = max(log2(tile_px), 0.0);
	let lod = clamp(log2(max(blur_frac * tile_px * 0.5, 1.0)), 0.0, max_lod);
	let inset = min(0.5 * exp2(lod) * inv_atlas, 0.5 * tile_span);
	let span_eff = max(tile_span - 2.0 * inset, vec2<f32>(0.0, 0.0));
	let atlas_uv = tile_origin + inset + clamp(uv, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0)) * span_eff;
	return textureSampleLevel(spot_cookie_atlas, spot_cookie_sampler, atlas_uv, lod).rgb;
}

fn area_diffuse_fresnel(v: vec3<f32>, l_dir: vec3<f32>, f0: vec3<f32>) -> vec3<f32> {
	let hd_raw = v + l_dir;
	let hd_len2 = dot(hd_raw, hd_raw);
	if (hd_len2 <= 1e-8) {
		return f0;
	}
	let hd = hd_raw / sqrt(hd_len2);
	let td = clamp(1.0 - max(dot(v, hd), 0.0), 0.0, 1.0);
	let td2 = td * td;
	return f0 + (vec3<f32>(1.0, 1.0, 1.0) - f0) * (td2 * td2 * td);
}

fn area_range_window(closest_dist: f32, light_range: f32) -> f32 {
	if (light_range <= 0.0) {
		return 1.0;
	}
	let ratio = closest_dist / light_range;
	let ratio2 = ratio * ratio;
	let w = clamp(1.0 - ratio2 * ratio2, 0.0, 1.0);
	return w * w;
}

fn area_ggx_rep_point(n: vec3<f32>, v: vec3<f32>, l_spec: vec3<f32>, f0: vec3<f32>, ndotv: f32, a2: f32, spec_norm: f32, inv_d2: f32) -> vec3<f32> {
	let ndotl_spec = dot(n, l_spec);
	if (ndotl_spec <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let hs_raw = v + l_spec;
	let hs_len2 = dot(hs_raw, hs_raw);
	if (hs_len2 <= 1e-8) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let hs = hs_raw / sqrt(hs_len2);
	let ndoth = max(dot(n, hs), 0.0);
	let vdoth = max(dot(v, hs), 0.0);
	let pi = 3.14159265;
	let denom = ndoth * ndoth * (a2 - 1.0) + 1.0;
	let d_ggx = a2 / (pi * denom * denom);
	let gv = ndotl_spec * sqrt(ndotv * ndotv * (1.0 - a2) + a2);
	let gl = ndotv * sqrt(ndotl_spec * ndotl_spec * (1.0 - a2) + a2);
	let vis = 0.5 / max(gv + gl, 1e-6);
	let ts = clamp(1.0 - vdoth, 0.0, 1.0);
	let ts2 = ts * ts;
	let f_spec = f0 + (vec3<f32>(1.0, 1.0, 1.0) - f0) * (ts2 * ts2 * ts);
	return f_spec * (d_ggx * vis * spec_norm * inv_d2 * ndotl_spec);
}

fn area_light_radiance(light: ClusterLightGPU, world_pos: vec3<f32>, n: vec3<f32>, v: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32) -> vec3<f32> {
	let half_w = light.spot_params.w;
	let half_h = bitcast<f32>(light.mask_pad.y);
	if (half_w <= 0.0 || half_h <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let flags = light.mask_pad.w;
	let shape = flags & 7u;
	let two_sided = (flags & 8u) != 0u;
	let has_cookie = light.cookie_uv_rect.z > 0.0;

	let light_pos = light.pos_range.xyz;
	var light_n = light.dir_kind.xyz;
	let right = light.spot_params.xyz;
	let to_center = light_pos - world_pos;

	// A normal facing away from v shades with dot(n, v) clamped, as pbr_brdf does.
	let ndotv = max(dot(n, v), 1e-4);
	let m = clamp(metallic, 0.0, 1.0);
	let r = clamp(roughness, 0.045, 1.0);
	let a = r * r;
	let a2 = a * a;
	let pi = 3.14159265;
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, m);

	if (shape == 3u) {
		let radius = half_w;
		let dist_sq = dot(to_center, to_center);
		let dist = sqrt(max(dist_sq, 1e-8));
		let range_window = area_range_window(max(dist - radius, 0.0), light.pos_range.w);
		if (range_window <= 0.0) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
		let l_dir = to_center / max(dist, 1e-4);
		let h = clamp(radius / max(dist, radius), 0.0, 1.0);
		let i_sph = clipped_disk_irradiance(dot(n, l_dir), h);
		var diff_rad = vec3<f32>(0.0, 0.0, 0.0);
		if (i_sph > 0.0) {
			let f_diff = area_diffuse_fresnel(v, l_dir, f0);
			diff_rad = (vec3<f32>(1.0, 1.0, 1.0) - f_diff) * (1.0 - m) * base_color * (i_sph / (pi * radius * radius));
		}
		let r_dir = reflect(-v, n);
		let c2r = r_dir * dot(to_center, r_dir) - to_center;
		let to_rep = to_center + c2r * clamp(radius / max(length(c2r), 1e-6), 0.0, 1.0);
		var spec_rad = vec3<f32>(0.0, 0.0, 0.0);
		let rep_dist_sq = dot(to_rep, to_rep);
		if (rep_dist_sq > 1e-12) {
			let rep_dist = sqrt(rep_dist_sq);
			let l_spec = to_rep / rep_dist;
			let a_prime = clamp(a + radius / (2.0 * max(dist, radius)), 0.0, 1.0);
			let spec_norm = (a / a_prime) * (a / a_prime);
			let inv_d2 = 1.0 / max(rep_dist_sq, 1e-4);
			spec_rad = area_ggx_rep_point(n, v, l_spec, f0, ndotv, a2, spec_norm, inv_d2);
		}
		if (has_cookie) {
			let up_s = cross(right, light_n);
			let d_neg = -l_dir;
			let d_lx = dot(d_neg, right);
			let d_lz = dot(d_neg, light_n);
			let d_phi = select(0.0, atan2(d_lx, d_lz), abs(d_lx) + abs(d_lz) > 1e-8);
			let u_d = d_phi * 0.15915494 + 0.5;
			let v_d = 0.5 - asin(clamp(dot(d_neg, up_s), -1.0, 1.0)) * 0.31830989;
			let cd = sample_area_cookie(vec2<f32>(u_d, v_d), light.cookie_uv_rect, clamp(dist / max(radius, 1e-4) * 0.5, 0.0, 1.0));
			var s_neg = vec3<f32>(0.0, 0.0, -1.0);
			if (rep_dist_sq > 1e-12) {
				s_neg = -to_rep / sqrt(rep_dist_sq);
			}
			let s_lx = dot(s_neg, right);
			let s_lz = dot(s_neg, light_n);
			let s_phi = select(0.0, atan2(s_lx, s_lz), abs(s_lx) + abs(s_lz) > 1e-8);
			let u_s = s_phi * 0.15915494 + 0.5;
			let v_s = 0.5 - asin(clamp(dot(s_neg, up_s), -1.0, 1.0)) * 0.31830989;
			let cs = sample_area_cookie(vec2<f32>(u_s, v_s), light.cookie_uv_rect, clamp(r * dist / max(radius, 1e-4), 0.0, 1.0));
			diff_rad = diff_rad * cd;
			spec_rad = spec_rad * cs;
		}
		return (diff_rad + spec_rad * (1.0 - light_specular_cut)) * (light.color_intensity.rgb * (light.color_intensity.w * range_window));
	}

	if (shape == 2u) {
		let radius = half_h;
		let seg_half = right * half_w;
		let p0 = to_center - seg_half;
		let p1 = to_center + seg_half;
		let seg_len = 2.0 * half_w;
		let t_close = clamp(-dot(p0, right) / max(seg_len, 1e-6), 0.0, 1.0);
		let closest_seg = p0 + right * (seg_len * t_close);
		let range_window = area_range_window(max(length(closest_seg) - radius, 0.0), light.pos_range.w);
		if (range_window <= 0.0) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
		var diff_rad = vec3<f32>(0.0, 0.0, 0.0);
		let z0 = dot(p0, n);
		let z1 = dot(p1, n);
		if (z0 > 0.0 || z1 > 0.0) {
			var a_pt = p0;
			var b_pt = p1;
			if (z0 <= 0.0) {
				a_pt = area_clip_horizon(p1, z1, p0, z0);
			} else if (z1 <= 0.0) {
				b_pt = area_clip_horizon(p0, z0, p1, z1);
			}
			let frac = clamp(length(b_pt - a_pt) / max(seg_len, 1e-6), 0.0, 1.0);
			let la = max(length(a_pt), max(radius, 1e-4));
			let lb = max(length(b_pt), max(radius, 1e-4));
			let num = max(dot(a_pt, n) / la, 0.0) + max(dot(b_pt, n) / lb, 0.0);
			let den = max(la * lb + dot(a_pt, b_pt), max(radius * radius, 1e-4));
			let irrad = frac * num / den;
			if (irrad > 0.0) {
				let cs_len = max(length(closest_seg), 1e-6);
				let f_diff = area_diffuse_fresnel(v, closest_seg / cs_len, f0);
				diff_rad = (vec3<f32>(1.0, 1.0, 1.0) - f_diff) * (1.0 - m) * base_color * (irrad / pi);
			}
		}
		let r_dir = reflect(-v, n);
		let ld = p1 - p0;
		let r_dot_l0 = dot(r_dir, p0);
		let r_dot_ld = dot(r_dir, ld);
		let l0_dot_ld = dot(p0, ld);
		let ld_len2 = dot(ld, ld);
		let t_seg = clamp((r_dot_l0 * r_dot_ld - l0_dot_ld) / max(ld_len2 - r_dot_ld * r_dot_ld, 1e-6), 0.0, 1.0);
		let to_seg = p0 + ld * t_seg;
		let c2r = r_dir * dot(to_seg, r_dir) - to_seg;
		let to_rep = to_seg + c2r * clamp(radius / max(length(c2r), 1e-6), 0.0, 1.0);
		var spec_rad = vec3<f32>(0.0, 0.0, 0.0);
		let rep_dist_sq = dot(to_rep, to_rep);
		if (rep_dist_sq > 1e-12) {
			let rep_dist = sqrt(rep_dist_sq);
			let l_spec = to_rep / rep_dist;
			let a_rad = clamp(a + radius / (2.0 * max(rep_dist, radius)), 0.0, 1.0);
			let a_len = clamp(a + half_w / (2.0 * max(rep_dist, 1e-2)), 0.0, 1.0);
			let spec_norm = (a / a_rad) * (a / a_len);
			let inv_d2 = 1.0 / max(rep_dist_sq, 1e-4);
			spec_rad = area_ggx_rep_point(n, v, l_spec, f0, ndotv, a2, spec_norm, inv_d2);
		}
		if (has_cookie) {
			let cd = sample_area_cookie(vec2<f32>(t_close, 0.5), light.cookie_uv_rect, clamp(length(closest_seg) / max(half_w, 1e-4) * 0.5, 0.0, 1.0));
			let cs = sample_area_cookie(vec2<f32>(t_seg, 0.5), light.cookie_uv_rect, clamp(r * length(to_rep) / max(half_w, 1e-4), 0.0, 1.0));
			diff_rad = diff_rad * cd;
			spec_rad = spec_rad * cs;
		}
		return (diff_rad + spec_rad * (1.0 - light_specular_cut)) * (light.color_intensity.rgb * (light.color_intensity.w * range_window));
	}

	let rel = world_pos - light_pos;
	let orig_up = cross(right, light_n);
	var d_plane = dot(rel, light_n);
	if (d_plane <= 0.0) {
		if (!two_sided || d_plane >= -1e-6) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
		light_n = -light_n;
		d_plane = -d_plane;
	}
	let up = cross(right, light_n);

	let local_u = dot(rel, right);
	let local_v = dot(rel, up);
	var cl_u = clamp(local_u, -half_w, half_w);
	var cl_v = clamp(local_v, -half_h, half_h);
	if (shape == 1u) {
		var nu = local_u / half_w;
		var nv = local_v / half_h;
		let r2 = nu * nu + nv * nv;
		if (r2 > 1.0) {
			let inv_r = 1.0 / sqrt(r2);
			nu = nu * inv_r;
			nv = nv * inv_r;
		}
		cl_u = nu * half_w;
		cl_v = nv * half_h;
	}
	let to_closest = to_center + right * cl_u + up * cl_v;
	let closest_dist = sqrt(max(dot(to_closest, to_closest), 0.0));
	let range_window = area_range_window(closest_dist, light.pos_range.w);
	if (range_window <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}

	let t1_raw = v - n * dot(v, n);
	let t1_l2 = dot(t1_raw, t1_raw);
	var t1 = vec3<f32>(1.0, 0.0, 0.0);
	if (t1_l2 > 1e-10) {
		t1 = t1_raw / sqrt(t1_l2);
	} else {
		var ref_v = vec3<f32>(0.0, 1.0, 0.0);
		if (abs(n.y) > 0.9) {
			ref_v = vec3<f32>(1.0, 0.0, 0.0);
		}
		t1 = normalize(cross(ref_v, n));
	}
	let t2 = cross(n, t1);

	let ltc_u = (r - 0.045) / (1.0 - 0.045);
	let ltc_v = sqrt(max(1.0 - clamp(ndotv, 0.0, 1.0), 0.0));
	let t1_ltc = ltc_sample_mat(ltc_u, ltc_v);
	let t2_ltc = ltc_sample_amp(ltc_u, ltc_v);
	let spec_fresnel = f0 * t2_ltc.x + vec3<f32>(t2_ltc.y, t2_ltc.y, t2_ltc.y);

	let ex = right * half_w;
	let ey = up * half_h;
	var i_diff: f32 = 0.0;
	var i_spec: f32 = 0.0;
	var area: f32 = 4.0 * half_w * half_h;
	if (shape == 1u) {
		area = pi * half_w * half_h;
		let lc = vec3<f32>(dot(to_center, t1), dot(to_center, t2), dot(to_center, n));
		let lv1 = vec3<f32>(dot(ex, t1), dot(ex, t2), dot(ex, n));
		let lv2 = vec3<f32>(dot(ey, t1), dot(ey, t2), dot(ey, n));
		i_diff = ltc_evaluate_disk(lc, lv1, lv2);
		let mc = vec3<f32>(t1_ltc.x * lc.x + t1_ltc.y * lc.z, lc.y, t1_ltc.z * lc.x + t1_ltc.w * lc.z);
		let mv1 = vec3<f32>(t1_ltc.x * lv1.x + t1_ltc.y * lv1.z, lv1.y, t1_ltc.z * lv1.x + t1_ltc.w * lv1.z);
		let mv2 = vec3<f32>(t1_ltc.x * lv2.x + t1_ltc.y * lv2.z, lv2.y, t1_ltc.z * lv2.x + t1_ltc.w * lv2.z);
		i_spec = ltc_evaluate_disk(mc, mv1, mv2);
	} else {
		let q0 = to_center - ex - ey;
		let q1 = to_center + ex - ey;
		let q2 = to_center + ex + ey;
		let q3 = to_center - ex + ey;
		let l0 = vec3<f32>(dot(q0, t1), dot(q0, t2), dot(q0, n));
		let l1 = vec3<f32>(dot(q1, t1), dot(q1, t2), dot(q1, n));
		let l2 = vec3<f32>(dot(q2, t1), dot(q2, t2), dot(q2, n));
		let l3 = vec3<f32>(dot(q3, t1), dot(q3, t2), dot(q3, n));
		i_diff = ltc_integrate_quad(l0, l1, l2, l3);
		let m0 = vec3<f32>(t1_ltc.x * l0.x + t1_ltc.y * l0.z, l0.y, t1_ltc.z * l0.x + t1_ltc.w * l0.z);
		let m1 = vec3<f32>(t1_ltc.x * l1.x + t1_ltc.y * l1.z, l1.y, t1_ltc.z * l1.x + t1_ltc.w * l1.z);
		let m2 = vec3<f32>(t1_ltc.x * l2.x + t1_ltc.y * l2.z, l2.y, t1_ltc.z * l2.x + t1_ltc.w * l2.z);
		let m3 = vec3<f32>(t1_ltc.x * l3.x + t1_ltc.y * l3.z, l3.y, t1_ltc.z * l3.x + t1_ltc.w * l3.z);
		i_spec = ltc_integrate_quad(m0, m1, m2, m3);
	}

	var diff_rad = vec3<f32>(0.0, 0.0, 0.0);
	var spec_rad = vec3<f32>(0.0, 0.0, 0.0);
	if (area > 0.0) {
		if (i_diff > 0.0) {
			let tc_len = length(to_center);
			var l_diff = to_center;
			if (tc_len > 1e-8) {
				l_diff = to_center / tc_len;
			}
			let f_diff = area_diffuse_fresnel(v, l_diff, f0);
			diff_rad = (vec3<f32>(1.0, 1.0, 1.0) - f_diff) * (1.0 - m) * base_color * (i_diff / area);
		}
		if (i_spec > 0.0) {
			spec_rad = spec_fresnel * (i_spec / area);
		}
	}

	if (has_cookie) {
		let min_half = max(min(half_w, half_h), 1e-4);
		let du = clamp(dot(rel, right) / max(2.0 * half_w, 1e-6) + 0.5, 0.0, 1.0);
		let dv = clamp(0.5 - dot(rel, orig_up) / max(2.0 * half_h, 1e-6), 0.0, 1.0);
		let cd = sample_area_cookie(vec2<f32>(du, dv), light.cookie_uv_rect, clamp(d_plane / min_half * 0.5, 0.0, 1.0));

		let r_dir = reflect(-v, n);
		let neg_r_dot_n = -dot(r_dir, light_n);
		var cs = vec3<f32>(1.0, 1.0, 1.0);
		if (neg_r_dot_n > 1e-4) {
			let t_plane = min(d_plane / neg_r_dot_n, (d_plane + half_w + half_h) * 1000.0);
			let plane_hit = r_dir * t_plane - to_center;
			let su = clamp(dot(plane_hit, right) / max(2.0 * half_w, 1e-6) + 0.5, 0.0, 1.0);
			let sv = clamp(0.5 - dot(plane_hit, orig_up) / max(2.0 * half_h, 1e-6), 0.0, 1.0);
			cs = sample_area_cookie(vec2<f32>(su, sv), light.cookie_uv_rect, clamp(r * t_plane / min_half, 0.0, 1.0));
		} else {
			cs = sample_area_cookie(vec2<f32>(du, dv), light.cookie_uv_rect, 1.0);
		}
		diff_rad = diff_rad * cd;
		spec_rad = spec_rad * cs;
	}

	return (diff_rad + spec_rad * (1.0 - light_specular_cut)) * (light.color_intensity.rgb * (light.color_intensity.w * range_window));
}

// cluster_light_shadow_vis returns the spot shadow atlas visibility of a spot or area light's tile from spot_vis, or 1 for an unshadowed light. A spot light keeps its tile code in mask_pad.y and an area light, whose mask_pad.y holds its half height, in mask_pad.z.
fn cluster_light_shadow_vis(light: ClusterLightGPU, spot_vis: vec4<f32>) -> f32 {
	var code = light.mask_pad.y;
	if (light.dir_kind.w > 1.5) {
		code = light.mask_pad.z;
	}
	if (code > 0u && code <= 4u) {
		return spot_vis_for_tile(spot_vis, i32(code - 1u));
	}
	return 1.0;
}

fn cluster_light_radiance_shadows(light: ClusterLightGPU, world_pos: vec3<f32>, n: vec3<f32>, v: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, draw_layer: u32, point_vis: vec4<f32>, spot_vis: vec4<f32>) -> vec3<f32> {
	if (!light_mask_matches(light.mask_pad.x, draw_layer)) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let intensity = light.color_intensity.w;
	if (light.pos_range.w <= 0.0 || intensity <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	light_specular_cut = f32(light.mask_pad.w >> 16u) / 65535.0;
	if (light.dir_kind.w > 1.5) {
		let area_vis = cluster_light_shadow_vis(light, spot_vis);
		if (area_vis <= 0.0) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
		return area_light_radiance(light, world_pos, n, v, base_color, metallic, roughness) * area_vis;
	}
	let to_light = light.pos_range.xyz - world_pos;
	let dist_sq = dot(to_light, to_light);
	if (dist_sq <= 1e-12) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let l = to_light / sqrt(dist_sq);
	var atten = point_light_attenuation(dist_sq, light.pos_range.w);
	var svis: f32 = 1.0;
	var cookie = vec3<f32>(1.0, 1.0, 1.0);
	if (light.dir_kind.w > 0.5) {
		atten = atten * spot_cone_attenuation(light.dir_kind.xyz, l, light.spot_params.x, light.spot_params.y);
		if (light.mask_pad.y > 0u && light.mask_pad.y <= 4u) {
			svis = spot_vis_for_tile(spot_vis, i32(light.mask_pad.y - 1u));
		}
		if (atten > 0.0) {
			cookie = sample_spot_cookie(world_pos, light.cookie_view_proj, light.cookie_uv_rect);
		}
	} else {
		if (light.mask_pad.y > 0u && light.mask_pad.y <= 4u) {
			svis = point_vis_for_tile(point_vis, i32(light.mask_pad.y - 1u));
		}
		if (atten > 0.0 && light.cookie_uv_rect.z > 0.0) {
			cookie = sample_point_cookie(-l, light.cookie_view_proj[0], light.cookie_uv_rect);
		}
	}
	let ndotl = dot(n, l);
	if (atten <= 0.0 || ndotl <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	return pbr_brdf(n, v, l, base_color, metallic, roughness) * (light.color_intensity.rgb * cookie * (intensity * atten * ndotl * svis));
}

fn cluster_light_radiance_shadowed(light: ClusterLightGPU, world_pos: vec3<f32>, n: vec3<f32>, v: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, draw_layer: u32, spot_vis: vec4<f32>) -> vec3<f32> {
	return cluster_light_radiance_shadows(light, world_pos, n, v, base_color, metallic, roughness, draw_layer, vec4<f32>(1.0, 1.0, 1.0, 1.0), spot_vis);
}

fn cluster_light_radiance(light: ClusterLightGPU, world_pos: vec3<f32>, n: vec3<f32>, v: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, draw_layer: u32) -> vec3<f32> {
	return cluster_light_radiance_shadowed(light, world_pos, n, v, base_color, metallic, roughness, draw_layer, vec4<f32>(1.0, 1.0, 1.0, 1.0));
}

fn cluster_light_radiance_clearcoat_shadows(light: ClusterLightGPU, world_pos: vec3<f32>, n: vec3<f32>, nc: vec3<f32>, v: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32, draw_layer: u32, point_vis: vec4<f32>, spot_vis: vec4<f32>) -> vec3<f32> {
	if (!light_mask_matches(light.mask_pad.x, draw_layer)) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let intensity = light.color_intensity.w;
	if (light.pos_range.w <= 0.0 || intensity <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	light_specular_cut = f32(light.mask_pad.w >> 16u) / 65535.0;
	if (light.dir_kind.w > 1.5) {
		let area_vis = cluster_light_shadow_vis(light, spot_vis);
		if (area_vis <= 0.0) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
		let base_area = area_light_radiance(light, world_pos, n, v, base_color, metallic, roughness) * area_vis;
		let cc = clamp(clearcoat, 0.0, 1.0);
		if (cc <= 0.0) {
			return base_area;
		}
		let tv_cc = clamp(1.0 - max(dot(nc, v), 1e-4), 0.0, 1.0);
		let tv_cc2 = tv_cc * tv_cc;
		let f_cc = 0.04 + (1.0 - 0.04) * (tv_cc2 * tv_cc2 * tv_cc);
		// The coat is a GGX lobe with F0 = 0.04 and no diffuse, which is area_light_radiance for a black dielectric at the coat roughness on the coat normal.
		return base_area * (1.0 - cc * f_cc) + area_light_radiance(light, world_pos, nc, v, vec3<f32>(0.0, 0.0, 0.0), 0.0, clearcoat_roughness) * (cc * area_vis);
	}
	let to_light = light.pos_range.xyz - world_pos;
	let dist_sq = dot(to_light, to_light);
	if (dist_sq <= 1e-12) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let l = to_light / sqrt(dist_sq);
	var atten = point_light_attenuation(dist_sq, light.pos_range.w);
	var svis: f32 = 1.0;
	var cookie = vec3<f32>(1.0, 1.0, 1.0);
	if (light.dir_kind.w > 0.5) {
		atten = atten * spot_cone_attenuation(light.dir_kind.xyz, l, light.spot_params.x, light.spot_params.y);
		if (light.mask_pad.y > 0u && light.mask_pad.y <= 4u) {
			svis = spot_vis_for_tile(spot_vis, i32(light.mask_pad.y - 1u));
		}
		if (atten > 0.0) {
			cookie = sample_spot_cookie(world_pos, light.cookie_view_proj, light.cookie_uv_rect);
		}
	} else {
		if (light.mask_pad.y > 0u && light.mask_pad.y <= 4u) {
			svis = point_vis_for_tile(point_vis, i32(light.mask_pad.y - 1u));
		}
		if (atten > 0.0 && light.cookie_uv_rect.z > 0.0) {
			cookie = sample_point_cookie(-l, light.cookie_view_proj[0], light.cookie_uv_rect);
		}
	}
	let ndotl = dot(n, l);
	if (atten <= 0.0 || ndotl <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	return pbr_brdf_clearcoat(n, nc, v, l, base_color, metallic, roughness, clearcoat, clearcoat_roughness) * (light.color_intensity.rgb * cookie * (intensity * atten * ndotl * svis));
}

fn cluster_light_radiance_clearcoat_shadowed(light: ClusterLightGPU, world_pos: vec3<f32>, n: vec3<f32>, nc: vec3<f32>, v: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32, draw_layer: u32, spot_vis: vec4<f32>) -> vec3<f32> {
	return cluster_light_radiance_clearcoat_shadows(light, world_pos, n, nc, v, base_color, metallic, roughness, clearcoat, clearcoat_roughness, draw_layer, vec4<f32>(1.0, 1.0, 1.0, 1.0), spot_vis);
}

fn cluster_light_radiance_clearcoat(light: ClusterLightGPU, world_pos: vec3<f32>, n: vec3<f32>, v: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32, draw_layer: u32) -> vec3<f32> {
	return cluster_light_radiance_clearcoat_shadowed(light, world_pos, n, n, v, base_color, metallic, roughness, clearcoat, clearcoat_roughness, draw_layer, vec4<f32>(1.0, 1.0, 1.0, 1.0));
}
`

// clusteredStorageWGSL is the storage-buffer half of [ClusteredBindingsWGSL], after [LightWGSL].
const clusteredStorageWGSL = clusterLightStructWGSL + `
struct ClusterParams {
	grid_info: vec4<u32>,
	viewport_depth: vec4<f32>,
	slice_depths: array<vec4<f32>, 17>,
	ltc1: array<vec4<f32>, 256>,
	ltc2: array<vec4<f32>, 128>,
}

@group(1) @binding(3) var<uniform> cluster_params: ClusterParams;
@group(1) @binding(4) var<storage, read> cluster_lights: array<ClusterLightGPU>;
@group(1) @binding(5) var<storage, read> cluster_cells: array<vec4<u32>>;
@group(1) @binding(6) var<storage, read> cluster_indices: array<u32>;

fn ltc_read_mat(idx: u32) -> vec4<f32> {
	return cluster_params.ltc1[idx];
}

fn ltc_read_amp(idx: u32) -> vec2<f32> {
	let p = cluster_params.ltc2[idx >> 1u];
	return select(p.xy, p.zw, (idx & 1u) != 0u);
}
` + clusterLightRadianceWGSL + `

fn cluster_slice_depth(idx: u32) -> f32 {
	let v = cluster_params.slice_depths[idx / 4u];
	let lane = idx % 4u;
	if (lane == 0u) { return v.x; }
	if (lane == 1u) { return v.y; }
	if (lane == 2u) { return v.z; }
	return v.w;
}

fn cluster_find_slice(view_z: f32) -> u32 {
	let slices = cluster_params.grid_info.z;
	if (slices <= 1u) {
		return 0u;
	}
	var lo: u32 = 0u;
	var hi: u32 = slices - 1u;
	for (var step: u32 = 0u; step < 6u; step = step + 1u) {
		if (lo < hi) {
			let mid = (lo + hi) / 2u;
			if (view_z >= cluster_slice_depth(mid + 1u)) {
				lo = mid + 1u;
			} else {
				hi = mid;
			}
		}
	}
	return min(lo, slices - 1u);
}

fn shade_pbr_clustered_layered_shadows_ao(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: vec3<f32>, point_vis: vec4<f32>, spot_vis: vec4<f32>, frag_pos: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	var lo = shade_pbr_layered_shadows_ao(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point_vis, spot_vis, draw_layer, ao);
	let tiles_x = cluster_params.grid_info.x;
	let tiles_y = cluster_params.grid_info.y;
	if (tiles_x == 0u || tiles_y == 0u) {
		return lo;
	}
	let n = normalize(normal);
	let v = normalize(view_dir);
	let vp_w = max(cluster_params.viewport_depth.x, 1.0);
	let vp_h = max(cluster_params.viewport_depth.y, 1.0);
	let tx = min(u32(max(frag_pos.x, 0.0) / vp_w * f32(tiles_x)), tiles_x - 1u);
	let ty = min(u32(max(frag_pos.y, 0.0) / vp_h * f32(tiles_y)), tiles_y - 1u);
	let view_pos = camera.view * vec4<f32>(world_pos, 1.0);
	let slice_z = cluster_find_slice(-view_pos.z);
	let cell = cluster_cells[(slice_z * tiles_y + ty) * tiles_x + tx];
	for (var i: u32 = 0u; i < cell.y; i = i + 1u) {
		let light_idx = cluster_indices[cell.x + i];
		lo = lo + cluster_light_radiance_shadows(cluster_lights[light_idx], world_pos, n, v, base_color, metallic, roughness, draw_layer, point_vis, spot_vis);
	}
	return lo;
}

fn shade_pbr_clustered_layered_spots_ao(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot_vis: vec4<f32>, frag_pos: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	return shade_pbr_clustered_layered_shadows_ao(world_pos, normal, view_dir, base_color, metallic, roughness, vec3<f32>(shadow_vis), vec4<f32>(point0_vis, 1.0, 1.0, 1.0), spot_vis, frag_pos, draw_layer, ao);
}

fn shade_pbr_clustered_layered_spots(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot_vis: vec4<f32>, frag_pos: vec4<f32>, draw_layer: u32) -> vec3<f32> {
	return shade_pbr_clustered_layered_spots_ao(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, spot_vis, frag_pos, draw_layer, 1.0);
}

fn shade_pbr_clustered_layered_ao(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot0_vis: f32, frag_pos: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	return shade_pbr_clustered_layered_spots_ao(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, vec4<f32>(spot0_vis, 1.0, 1.0, 1.0), frag_pos, draw_layer, ao);
}

fn shade_pbr_clustered_layered(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot0_vis: f32, frag_pos: vec4<f32>, draw_layer: u32) -> vec3<f32> {
	return shade_pbr_clustered_layered_spots(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, vec4<f32>(spot0_vis, 1.0, 1.0, 1.0), frag_pos, draw_layer);
}

fn shade_pbr_clustered_clearcoat_layered_shadows(world_pos: vec3<f32>, normal: vec3<f32>, coat_normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32, shadow_vis: vec3<f32>, point_vis: vec4<f32>, spot_vis: vec4<f32>, frag_pos: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	let cc = clamp(clearcoat, 0.0, 1.0);
	if (cc <= 0.0) {
		return shade_pbr_clustered_layered_shadows_ao(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point_vis, spot_vis, frag_pos, draw_layer, ao);
	}
	var lo = shade_pbr_clearcoat_layered_shadows(world_pos, normal, coat_normal, view_dir, base_color, metallic, roughness, cc, clearcoat_roughness, shadow_vis, point_vis, spot_vis, draw_layer, ao);
	let tiles_x = cluster_params.grid_info.x;
	let tiles_y = cluster_params.grid_info.y;
	if (tiles_x == 0u || tiles_y == 0u) {
		return lo;
	}
	let n = normalize(normal);
	let nc = normalize(coat_normal);
	let v = normalize(view_dir);
	let vp_w = max(cluster_params.viewport_depth.x, 1.0);
	let vp_h = max(cluster_params.viewport_depth.y, 1.0);
	let tx = min(u32(max(frag_pos.x, 0.0) / vp_w * f32(tiles_x)), tiles_x - 1u);
	let ty = min(u32(max(frag_pos.y, 0.0) / vp_h * f32(tiles_y)), tiles_y - 1u);
	let view_pos = camera.view * vec4<f32>(world_pos, 1.0);
	let slice_z = cluster_find_slice(-view_pos.z);
	let cell = cluster_cells[(slice_z * tiles_y + ty) * tiles_x + tx];
	for (var i: u32 = 0u; i < cell.y; i = i + 1u) {
		let light_idx = cluster_indices[cell.x + i];
		lo = lo + cluster_light_radiance_clearcoat_shadows(cluster_lights[light_idx], world_pos, n, nc, v, base_color, metallic, roughness, cc, clearcoat_roughness, draw_layer, point_vis, spot_vis);
	}
	return lo;
}

fn shade_pbr_clustered_clearcoat_layered_spots(world_pos: vec3<f32>, normal: vec3<f32>, coat_normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32, shadow_vis: f32, point0_vis: f32, spot_vis: vec4<f32>, frag_pos: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	return shade_pbr_clustered_clearcoat_layered_shadows(world_pos, normal, coat_normal, view_dir, base_color, metallic, roughness, clearcoat, clearcoat_roughness, vec3<f32>(shadow_vis), vec4<f32>(point0_vis, 1.0, 1.0, 1.0), spot_vis, frag_pos, draw_layer, ao);
}

fn shade_pbr_clustered_clearcoat_layered(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32, shadow_vis: f32, point0_vis: f32, spot0_vis: f32, frag_pos: vec4<f32>, draw_layer: u32) -> vec3<f32> {
	return shade_pbr_clustered_clearcoat_layered_spots(world_pos, normal, normal, view_dir, base_color, metallic, roughness, clearcoat, clearcoat_roughness, shadow_vis, point0_vis, vec4<f32>(spot0_vis, 1.0, 1.0, 1.0), frag_pos, draw_layer, 1.0);
}

fn shade_pbr_clustered_visibility_spots(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot_vis: vec4<f32>, frag_pos: vec4<f32>) -> vec3<f32> {
	return shade_pbr_clustered_layered_spots(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, spot_vis, frag_pos, 1u);
}
fn shade_pbr_clustered_visibility(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot0_vis: f32, frag_pos: vec4<f32>) -> vec3<f32> {
	return shade_pbr_clustered_layered(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, spot0_vis, frag_pos, 1u);
}

fn shade_pbr_clustered(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, frag_pos: vec4<f32>) -> vec3<f32> {
	return shade_pbr_clustered_visibility(world_pos, normal, view_dir, base_color, metallic, roughness, 1.0, 1.0, 1.0, frag_pos);
}
`

// clusteredFallbackWGSL is the uniform-buffer half of [ClusteredFallbackBindingsWGSL], after [LightWGSL].
const clusteredFallbackWGSL = clusterLightStructWGSL + `
struct FallbackLightUniform {
	info: vec4<u32>,
	local: array<ClusterLightGPU, 16>,
	ltc1: array<vec4<f32>, 256>,
	ltc2: array<vec4<f32>, 128>,
}

@group(1) @binding(3) var<uniform> fallback_lights: FallbackLightUniform;

fn ltc_read_mat(idx: u32) -> vec4<f32> {
	return fallback_lights.ltc1[idx];
}

fn ltc_read_amp(idx: u32) -> vec2<f32> {
	let p = fallback_lights.ltc2[idx >> 1u];
	return select(p.xy, p.zw, (idx & 1u) != 0u);
}
` + clusterLightRadianceWGSL + `

fn shade_pbr_clustered_layered_shadows_ao(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: vec3<f32>, point_vis: vec4<f32>, spot_vis: vec4<f32>, frag_pos: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	var lo = shade_pbr_layered_shadows_ao(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point_vis, spot_vis, draw_layer, ao);
	let n = normalize(normal);
	let v = normalize(view_dir);
	let count = min(fallback_lights.info.x, 16u);
	for (var i: u32 = 0u; i < count; i = i + 1u) {
		lo = lo + cluster_light_radiance_shadows(fallback_lights.local[i], world_pos, n, v, base_color, metallic, roughness, draw_layer, point_vis, spot_vis);
	}
	return lo;
}

fn shade_pbr_clustered_layered_spots_ao(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot_vis: vec4<f32>, frag_pos: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	return shade_pbr_clustered_layered_shadows_ao(world_pos, normal, view_dir, base_color, metallic, roughness, vec3<f32>(shadow_vis), vec4<f32>(point0_vis, 1.0, 1.0, 1.0), spot_vis, frag_pos, draw_layer, ao);
}

fn shade_pbr_clustered_layered_spots(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot_vis: vec4<f32>, frag_pos: vec4<f32>, draw_layer: u32) -> vec3<f32> {
	return shade_pbr_clustered_layered_spots_ao(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, spot_vis, frag_pos, draw_layer, 1.0);
}

fn shade_pbr_clustered_layered_ao(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot0_vis: f32, frag_pos: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	return shade_pbr_clustered_layered_spots_ao(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, vec4<f32>(spot0_vis, 1.0, 1.0, 1.0), frag_pos, draw_layer, ao);
}

fn shade_pbr_clustered_layered(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot0_vis: f32, frag_pos: vec4<f32>, draw_layer: u32) -> vec3<f32> {
	return shade_pbr_clustered_layered_spots(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, vec4<f32>(spot0_vis, 1.0, 1.0, 1.0), frag_pos, draw_layer);
}

fn shade_pbr_clustered_clearcoat_layered_shadows(world_pos: vec3<f32>, normal: vec3<f32>, coat_normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32, shadow_vis: vec3<f32>, point_vis: vec4<f32>, spot_vis: vec4<f32>, frag_pos: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	let cc = clamp(clearcoat, 0.0, 1.0);
	if (cc <= 0.0) {
		return shade_pbr_clustered_layered_shadows_ao(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point_vis, spot_vis, frag_pos, draw_layer, ao);
	}
	var lo = shade_pbr_clearcoat_layered_shadows(world_pos, normal, coat_normal, view_dir, base_color, metallic, roughness, cc, clearcoat_roughness, shadow_vis, point_vis, spot_vis, draw_layer, ao);
	let n = normalize(normal);
	let nc = normalize(coat_normal);
	let v = normalize(view_dir);
	let count = min(fallback_lights.info.x, 16u);
	for (var i: u32 = 0u; i < count; i = i + 1u) {
		lo = lo + cluster_light_radiance_clearcoat_shadows(fallback_lights.local[i], world_pos, n, nc, v, base_color, metallic, roughness, cc, clearcoat_roughness, draw_layer, point_vis, spot_vis);
	}
	return lo;
}

fn shade_pbr_clustered_clearcoat_layered_spots(world_pos: vec3<f32>, normal: vec3<f32>, coat_normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32, shadow_vis: f32, point0_vis: f32, spot_vis: vec4<f32>, frag_pos: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	return shade_pbr_clustered_clearcoat_layered_shadows(world_pos, normal, coat_normal, view_dir, base_color, metallic, roughness, clearcoat, clearcoat_roughness, vec3<f32>(shadow_vis), vec4<f32>(point0_vis, 1.0, 1.0, 1.0), spot_vis, frag_pos, draw_layer, ao);
}

fn shade_pbr_clustered_clearcoat_layered(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32, shadow_vis: f32, point0_vis: f32, spot0_vis: f32, frag_pos: vec4<f32>, draw_layer: u32) -> vec3<f32> {
	return shade_pbr_clustered_clearcoat_layered_spots(world_pos, normal, normal, view_dir, base_color, metallic, roughness, clearcoat, clearcoat_roughness, shadow_vis, point0_vis, vec4<f32>(spot0_vis, 1.0, 1.0, 1.0), frag_pos, draw_layer, 1.0);
}

fn shade_pbr_clustered_visibility_spots(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot_vis: vec4<f32>, frag_pos: vec4<f32>) -> vec3<f32> {
	return shade_pbr_clustered_layered_spots(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, spot_vis, frag_pos, 1u);
}
fn shade_pbr_clustered_visibility(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot0_vis: f32, frag_pos: vec4<f32>) -> vec3<f32> {
	return shade_pbr_clustered_layered(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, spot0_vis, frag_pos, 1u);
}

fn shade_pbr_clustered(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, frag_pos: vec4<f32>) -> vec3<f32> {
	return shade_pbr_clustered_visibility(world_pos, normal, view_dir, base_color, metallic, roughness, 1.0, 1.0, 1.0, frag_pos);
}
`

// clusteredLitFragmentWGSL is the fragment stage of [ClusteredLitWGSL] and [ClusteredFallbackWGSL]: [LitPBRWGSL]'s, with shade_pbr_clustered_clearcoat_layered in place of shade_pbr_clearcoat_layered.
const clusteredLitFragmentWGSL = litPBRFragmentPreambleWGSL + `	let lit = shade_pbr_clustered_clearcoat_layered(
		in.world_pos,
		shade_n,
		view_dir,
		pbr_draw.base_color.rgb,
		pbr_draw.pbr_params.x,
		pbr_draw.pbr_params.y,
		pbr_draw.ext_params.x,
		pbr_draw.ext_params.y,
		1.0,
		1.0,
		1.0,
		in.clip,
		pbr_draw.visibility.x,
	) + pbr_draw.emissive.rgb;
` + litPBRSRGBEndingWGSL

// ClusteredLitWGSL is [LitPBRWGSL] with clustered local lights: the same metallic-roughness module on [CameraWGSL], [MeshVertexLayout] and a per-draw [PBRDrawUniform] at [PBRDrawGroup], whose fragment stage shades with shade_pbr_clustered from [ClusteredBindingsWGSL] and writes sRGB. [NewClusteredLitPBRPipeline] creates a pipeline from it.
const ClusteredLitWGSL = litPBRPreludeWGSL + clusteredStorageWGSL + clusteredLitFragmentWGSL

// ClusteredFallbackWGSL is [ClusteredLitWGSL] built on [ClusteredFallbackBindingsWGSL], for devices without storage buffers or compute.
const ClusteredFallbackWGSL = litPBRPreludeWGSL + clusteredFallbackWGSL + clusteredLitFragmentWGSL

// NewClusteredLitPBRPipeline compiles sys's ready-made shader ([ClusteredLitWGSL] or [ClusteredFallbackWGSL]) and creates the same back-face-culled pipeline as [NewLitPBRPipeline], with sys's layout at [LightGroup] in place of a [GPULightBuffer]'s. Pass depthFormat = [gpu.FormatUndefined] when rendering without a depth attachment.
func NewClusteredLitPBRPipeline(cx *core.Scope, dev *gpu.Device, camLayout *gpu.BindGroupLayout, sys *ClusteredLightSystem, drawLayout *gpu.BindGroupLayout, depthFormat gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: disposed scope"}
	}
	if sys == nil {
		return nil, fmt.Errorf("%w: nil ClusteredLightSystem", ErrInvalidClusterConfig)
	}
	layouts := make([]*gpu.BindGroupLayout, PBRDrawGroup+1)
	layouts[CameraGroup] = camLayout
	layouts[LightGroup] = sys.Layout()
	layouts[PBRDrawGroup] = drawLayout
	return newLitPBRPipeline(cx, dev, "render3d.clustered_lit_pbr", sys.WGSL(), layouts, MeshVertexLayout(), dev.SurfaceFormat(), depthFormat, 1)
}

// ClusteredLightSystem owns the whole [LightGroup] bind group for clustered forward shading: the [LightRig] uniform [LightWGSL] reads at binding 0 (ambient, directional, and the rig's own point and spot lights) and the local-light buffers at bindings 1 to 4. On devices without storage buffers or compute (WebGL 2, OpenGL ES 3.0, nsgotest.NoGPUCompute) it falls back to one uniform buffer at binding 1 holding the [ClusterConfig.FallbackMaxLights] most important visible lights.
//
// Create it once the device is ready, call [ClusteredLightSystem.Update] or [ClusteredLightSystem.UpdateCamera] each frame, and draw with [NewClusteredLitPBRPipeline] or a custom shader that prepends [CameraWGSL] and [ClusteredLightSystem.BindingsWGSL], binding the system with [ClusteredLightSystem.Bind] in place of a [GPULightBuffer].
type ClusteredLightSystem struct {
	cx       *core.Scope
	label    string
	cfg      ClusterConfig
	fallback bool
	grid     *ClusterGrid

	// GPU resources (owned by the core.Scope passed to NewClusteredLightSystem).
	layout        *gpu.BindGroupLayout
	group         *gpu.BindGroup
	groupScope    *core.Scope
	groupEpoch    uint64
	retiredGroups []retiredCookieGroup
	rigBuf        *gpu.Buffer // binding 0: LightRig uniform
	cookies       *spotCookieAtlas
	paramsBuf     *gpu.Buffer // binding 3: clustered ClusterParams uniform, or fallback FallbackLightUniform
	lightsBuf     *gpu.Buffer // clustered only, binding 4: storage array<ClusterLightGPU>
	cellsBuf      *gpu.Buffer // clustered only, binding 5: storage array<vec4<u32>>
	indicesBuf    *gpu.Buffer // clustered only, binding 6: storage array<u32>
	fallbackDst   []ClusterLight
	fallbackTmp   []scoredClusterLight
	lastStats     ClusterStats

	// Reusable CPU upload scratch buffers (zero steady-state allocations).
	rigBytes          [LightUniformSize]byte
	paramsBytes       [ClusterParamsUniformSize]byte
	fallbackData      [ClusteredFallbackUniformSize]byte
	lightsBytes       []byte
	cellsBytes        []byte
	indicesBytes      []byte
	tracked           trackedResourceSet
	cache             clusterUpdateCache
	cellsZeroUploaded bool
}

// clusterUpdateCache remembers the exact bit-level camera, viewport, rig and local light inputs of the last valid ClusteredLightSystem.Update so stationary frames skip redundant cluster binning and GPU buffer uploads.
type clusterUpdateCache struct {
	valid         bool
	uploaded      bool
	dev           *gpu.Device
	devEpoch      uint32
	rigBufEpoch   uint32
	cellsBufEpoch uint32
	gridAssignSeq uint64
	viewBits      [16]uint32
	projBits      [16]uint32
	nearBits      uint32
	farBits       uint32
	vpWBits       uint32
	vpHBits       uint32
	ambient       AmbientLight
	hemisphere    HemisphereLight
	directional   []DirectionalLight
	point         []PointLight
	spot          []SpotLight
	spotTilesNil  bool
	spotTiles     []int32
	pointTilesNil bool
	pointTiles    []int32
	lights        []ClusterLight
	hasProjectors bool
	pointProjGen  []uint64
	spotProjGen   []uint64
	lightProjGen  []uint64
}

func mat4FloatBits(m math3d.Mat4) [16]uint32 {
	var b [16]uint32
	for i := range 16 {
		b[i] = math.Float32bits(m[i])
	}
	return b
}

func vec3BitEqual(a, b math3d.Vec3) bool {
	return math.Float32bits(a.X) == math.Float32bits(b.X) &&
		math.Float32bits(a.Y) == math.Float32bits(b.Y) &&
		math.Float32bits(a.Z) == math.Float32bits(b.Z)
}

func quatBitEqual(a, b math3d.Quat) bool {
	return math.Float32bits(a.X) == math.Float32bits(b.X) &&
		math.Float32bits(a.Y) == math.Float32bits(b.Y) &&
		math.Float32bits(a.Z) == math.Float32bits(b.Z) &&
		math.Float32bits(a.W) == math.Float32bits(b.W)
}

func projectorValidAndUnchanged(t, cached *GPUTexture, savedGen uint64) bool {
	if t != cached {
		return false
	}
	if t == nil {
		return true
	}
	return t.Valid() && t.hasCookiePixels() && t.cpuGen == savedGen
}

func (c *clusterUpdateCache) matches(s *ClusteredLightSystem, viewBits, projBits [16]uint32, nearBits, farBits, vpWBits, vpHBits uint32, rig LightRig, lights []ClusterLight) bool {
	if !c.valid {
		return false
	}
	if !s.fallback && (s.grid == nil || c.gridAssignSeq != s.grid.assignSeq) {
		return false
	}
	if c.nearBits != nearBits || c.farBits != farBits || c.vpWBits != vpWBits || c.vpHBits != vpHBits || c.viewBits != viewBits || c.projBits != projBits {
		return false
	}
	if !vec3BitEqual(c.ambient.Color, rig.Ambient.Color) || math.Float32bits(c.ambient.Intensity) != math.Float32bits(rig.Ambient.Intensity) {
		return false
	}
	if !vec3BitEqual(c.hemisphere.SkyColor, rig.Hemisphere.SkyColor) ||
		!vec3BitEqual(c.hemisphere.GroundColor, rig.Hemisphere.GroundColor) ||
		!vec3BitEqual(c.hemisphere.Up, rig.Hemisphere.Up) ||
		math.Float32bits(c.hemisphere.Intensity) != math.Float32bits(rig.Hemisphere.Intensity) {
		return false
	}
	if len(c.directional) != len(rig.Directional) ||
		len(c.point) != len(rig.Point) ||
		len(c.spot) != len(rig.Spot) ||
		len(c.lights) != len(lights) ||
		c.spotTilesNil != (rig.SpotShadowTiles == nil) ||
		c.pointTilesNil != (rig.PointShadowTiles == nil) ||
		!slices.Equal(c.spotTiles, rig.SpotShadowTiles) ||
		!slices.Equal(c.pointTiles, rig.PointShadowTiles) {
		return false
	}
	for i := range rig.Directional {
		a, b := &c.directional[i], &rig.Directional[i]
		if !vec3BitEqual(a.Direction, b.Direction) ||
			!vec3BitEqual(a.Color, b.Color) ||
			math.Float32bits(a.Intensity) != math.Float32bits(b.Intensity) ||
			a.LightMask != b.LightMask ||
			math.Float32bits(a.SpecularCut) != math.Float32bits(b.SpecularCut) ||
			a.ShadowMask != b.ShadowMask ||
			math.Float32bits(a.Angle) != math.Float32bits(b.Angle) {
			return false
		}
	}
	for i := range rig.Point {
		a, b := &c.point[i], &rig.Point[i]
		if !vec3BitEqual(a.Position, b.Position) ||
			!vec3BitEqual(a.Color, b.Color) ||
			math.Float32bits(a.Intensity) != math.Float32bits(b.Intensity) ||
			math.Float32bits(a.Range) != math.Float32bits(b.Range) ||
			a.LightMask != b.LightMask ||
			math.Float32bits(a.SpecularCut) != math.Float32bits(b.SpecularCut) ||
			a.ShadowMask != b.ShadowMask ||
			!quatBitEqual(a.Rotation, b.Rotation) {
			return false
		}
		var savedGen uint64
		if c.hasProjectors && i < len(c.pointProjGen) {
			savedGen = c.pointProjGen[i]
		}
		if !projectorValidAndUnchanged(b.Projector, a.Projector, savedGen) {
			return false
		}
	}
	for i := range rig.Spot {
		a, b := &c.spot[i], &rig.Spot[i]
		if !vec3BitEqual(a.Position, b.Position) ||
			!vec3BitEqual(a.Direction, b.Direction) ||
			!vec3BitEqual(a.Up, b.Up) ||
			!vec3BitEqual(a.Color, b.Color) ||
			math.Float32bits(a.Intensity) != math.Float32bits(b.Intensity) ||
			math.Float32bits(a.Range) != math.Float32bits(b.Range) ||
			math.Float32bits(a.InnerConeAngle) != math.Float32bits(b.InnerConeAngle) ||
			math.Float32bits(a.OuterConeAngle) != math.Float32bits(b.OuterConeAngle) ||
			a.LightMask != b.LightMask ||
			math.Float32bits(a.SpecularCut) != math.Float32bits(b.SpecularCut) ||
			a.ShadowMask != b.ShadowMask {
			return false
		}
		var savedGen uint64
		if c.hasProjectors && i < len(c.spotProjGen) {
			savedGen = c.spotProjGen[i]
		}
		if !projectorValidAndUnchanged(b.Projector, a.Projector, savedGen) {
			return false
		}
	}
	for i := range lights {
		a, b := &c.lights[i], &lights[i]
		if a.Kind != b.Kind ||
			!vec3BitEqual(a.Position, b.Position) ||
			math.Float32bits(a.Range) != math.Float32bits(b.Range) ||
			!vec3BitEqual(a.Color, b.Color) ||
			math.Float32bits(a.Intensity) != math.Float32bits(b.Intensity) ||
			!vec3BitEqual(a.Direction, b.Direction) ||
			!vec3BitEqual(a.Up, b.Up) ||
			math.Float32bits(a.InnerConeCos) != math.Float32bits(b.InnerConeCos) ||
			math.Float32bits(a.OuterConeCos) != math.Float32bits(b.OuterConeCos) ||
			!vec3BitEqual(a.Right, b.Right) ||
			math.Float32bits(a.HalfWidth) != math.Float32bits(b.HalfWidth) ||
			math.Float32bits(a.HalfHeight) != math.Float32bits(b.HalfHeight) ||
			a.Shape != b.Shape ||
			a.TwoSided != b.TwoSided ||
			a.LightMask != b.LightMask ||
			math.Float32bits(a.SpecularCut) != math.Float32bits(b.SpecularCut) ||
			a.ShadowTile != b.ShadowTile ||
			!quatBitEqual(a.Rotation, b.Rotation) {
			return false
		}
		var savedGen uint64
		if c.hasProjectors && i < len(c.lightProjGen) {
			savedGen = c.lightProjGen[i]
		}
		if !projectorValidAndUnchanged(b.Projector, a.Projector, savedGen) {
			return false
		}
	}
	return true
}

func (c *clusterUpdateCache) store(s *ClusteredLightSystem, dev *gpu.Device, uploaded bool, viewBits, projBits [16]uint32, nearBits, farBits, vpWBits, vpHBits uint32, rig LightRig, lights []ClusterLight) {
	c.valid = true
	c.uploaded = uploaded
	if uploaded && dev != nil {
		c.dev = dev
		c.devEpoch = dev.Epoch()
		c.rigBufEpoch = s.rigBuf.Epoch()
		if s.cellsBuf != nil {
			c.cellsBufEpoch = s.cellsBuf.Epoch()
		}
	} else if !uploaded {
		c.dev = nil
		c.devEpoch = 0
		c.rigBufEpoch = 0
		c.cellsBufEpoch = 0
	}
	if !s.fallback && s.grid != nil {
		c.gridAssignSeq = s.grid.assignSeq
	}
	c.viewBits = viewBits
	c.projBits = projBits
	c.nearBits = nearBits
	c.farBits = farBits
	c.vpWBits = vpWBits
	c.vpHBits = vpHBits
	c.ambient = rig.Ambient
	c.hemisphere = rig.Hemisphere
	c.directional = append(c.directional[:0], rig.Directional...)
	c.point = append(c.point[:0], rig.Point...)
	c.spot = append(c.spot[:0], rig.Spot...)
	c.spotTilesNil = rig.SpotShadowTiles == nil
	c.spotTiles = append(c.spotTiles[:0], rig.SpotShadowTiles...)
	c.pointTilesNil = rig.PointShadowTiles == nil
	c.pointTiles = append(c.pointTiles[:0], rig.PointShadowTiles...)
	c.lights = append(c.lights[:0], lights...)

	hasProj := false
	for i := range rig.Point {
		if rig.Point[i].Projector != nil {
			hasProj = true
			break
		}
	}
	if !hasProj {
		for i := range rig.Spot {
			if rig.Spot[i].Projector != nil {
				hasProj = true
				break
			}
		}
	}
	if !hasProj {
		for i := range lights {
			if lights[i].Projector != nil {
				hasProj = true
				break
			}
		}
	}
	c.hasProjectors = hasProj
	if hasProj {
		c.pointProjGen = c.pointProjGen[:0]
		for i := range rig.Point {
			var gen uint64
			if rig.Point[i].Projector != nil {
				gen = rig.Point[i].Projector.cpuGen
			}
			c.pointProjGen = append(c.pointProjGen, gen)
		}
		c.spotProjGen = c.spotProjGen[:0]
		for i := range rig.Spot {
			var gen uint64
			if rig.Spot[i].Projector != nil {
				gen = rig.Spot[i].Projector.cpuGen
			}
			c.spotProjGen = append(c.spotProjGen, gen)
		}
		c.lightProjGen = c.lightProjGen[:0]
		for i := range lights {
			var gen uint64
			if lights[i].Projector != nil {
				gen = lights[i].Projector.cpuGen
			}
			c.lightProjGen = append(c.lightProjGen, gen)
		}
	}
}

// NewClusteredLightSystem validates cfg, inspects dev's GPU capabilities, and allocates either the storage-buffer clustered lighting path or the uniform-buffer fallback path scoped to cx. In clustered mode it returns an error wrapping [ErrInvalidClusterConfig] when the light or index storage buffer cfg needs exceeds dev's MaxStorageBufferBindingSize.
func NewClusteredLightSystem(cx *core.Scope, dev *gpu.Device, cfg ClusterConfig) (*ClusteredLightSystem, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: disposed scope"}
	}
	cfg = cfg.withDefaults()

	label := cfg.Label
	if label == "" {
		label = "render3d.clustered"
	}
	if cfg.ForceFallback || !DeviceSupportsClusteredLighting(dev) {
		return newClusteredSystem(cx, dev, cfg, label, true)
	}
	return newClusteredSystem(cx, dev, cfg, label, false)
}

func newClusteredSystem(cx *core.Scope, dev *gpu.Device, cfg ClusterConfig, label string, fallback bool) (*ClusteredLightSystem, error) {
	s := &ClusteredLightSystem{cx: cx, label: label, cfg: cfg, fallback: fallback}
	var lightsSize, cellsSize, indicesSize uint64
	if fallback {
		s.fallbackDst = make([]ClusterLight, 0, cfg.FallbackMaxLights)
		s.fallbackTmp = make([]scoredClusterLight, 0, cfg.MaxLights)
	} else {
		grid, err := NewClusterGrid(cfg)
		if err != nil {
			return nil, err
		}
		s.grid = grid
		numClusters := uint64(cfg.ClusterCount())
		lightsSize = uint64(cfg.MaxLights) * ClusterLightGPUSize
		cellsSize = numClusters * ClusterCellGPUSize
		indicesSize = numClusters * uint64(cfg.MaxLightsPerCluster) * 4
		if maxBind := dev.Capabilities().Limits.MaxStorageBufferBindingSize; maxBind > 0 {
			for _, b := range []struct {
				name string
				size uint64
			}{{"lights", lightsSize}, {"cells", cellsSize}, {"indices", indicesSize}} {
				if b.size > maxBind {
					return nil, fmt.Errorf("%w: %s storage buffer of %d bytes exceeds the device's MaxStorageBufferBindingSize (%d); lower MaxLights, MaxLightsPerCluster or the grid size", ErrInvalidClusterConfig, b.name, b.size, maxBind)
				}
			}
		}
	}

	var toClose []interface{ Close() error }
	fail := func(err error) (*ClusteredLightSystem, error) {
		s.tracked.release()
		if s.cookies != nil {
			_ = s.cookies.close()
		}
		for i := len(toClose) - 1; i >= 0; i-- {
			_ = toClose[i].Close()
		}
		return nil, err
	}
	newBuffer := func(name string, size uint64, usage gpu.BufferUsage) (*gpu.Buffer, error) {
		var (
			buf *gpu.Buffer
			err error
		)
		runInScope(cx, func() {
			buf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
				Label:    label + " " + name,
				Size:     size,
				Usage:    usage | gpu.UsageCopyDst,
				Retained: cfg.Retained,
			})
		})
		if err == nil {
			toClose = append(toClose, buf)
			s.tracked.add(cx, GPUResource{
				Label: label + " " + name,
				Kind:  GPUResourceBuffer,
				Bytes: buf.Size(),
				Owner: "lighting",
			})
		}
		return buf, err
	}

	var err error
	if s.cookies, err = newSpotCookieAtlas(cx, dev, cfg.CookieTileSize, cfg.CookieTileSize > 0, false, true, cfg.Retained, label+" cookies"); err != nil {
		return fail(err)
	}
	if s.rigBuf, err = newBuffer("rig", LightUniformSize, gpu.UsageUniform); err != nil {
		return fail(err)
	}
	paramsSize := uint64(ClusterParamsUniformSize)
	if fallback {
		paramsSize = ClusteredFallbackUniformSize
	}
	if s.paramsBuf, err = newBuffer("params", paramsSize, gpu.UsageUniform); err != nil {
		return fail(err)
	}
	if fallback {
		encodeLTCUniformBytes(s.fallbackData[clusterFallbackHeaderSize:])
		dev.WriteBuffer(s.paramsBuf, 0, s.fallbackData[:])
	} else {
		encodeLTCUniformBytes(s.paramsBytes[clusterParamsHeaderSize:])
		dev.WriteBuffer(s.paramsBuf, 0, s.paramsBytes[:])
	}
	layoutEntries := []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
		{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
	}
	if !fallback {
		if s.lightsBuf, err = newBuffer("lights", lightsSize, gpu.UsageStorage); err != nil {
			return fail(err)
		}
		if s.cellsBuf, err = newBuffer("cells", cellsSize, gpu.UsageStorage); err != nil {
			return fail(err)
		}
		if s.indicesBuf, err = newBuffer("indices", indicesSize, gpu.UsageStorage); err != nil {
			return fail(err)
		}
		layoutEntries = append(layoutEntries,
			gpu.BindGroupLayoutEntry{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
			gpu.BindGroupLayoutEntry{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
			gpu.BindGroupLayoutEntry{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
		)
		s.lightsBytes = make([]byte, lightsSize)
		s.cellsBytes = make([]byte, cellsSize)
		s.indicesBytes = make([]byte, indicesSize)
	}

	runInScope(cx, func() {
		s.layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{Label: label + " layout", Entries: layoutEntries, Retained: cfg.Retained})
	})
	if err != nil {
		return fail(err)
	}
	toClose = append(toClose, s.layout)
	if err = s.rebuildGroup(dev); err != nil {
		return fail(err)
	}
	return s, nil
}

func (s *ClusteredLightSystem) rebuildGroup(dev *gpu.Device) error {
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if s.cx != nil && s.cx.Disposed() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: disposed scope"}
	}
	paramsSize := uint64(ClusterParamsUniformSize)
	if s.fallback {
		paramsSize = ClusteredFallbackUniformSize
	}
	groupEntries := []gpu.BindGroupEntry{
		{Binding: 0, Buffer: s.rigBuf, Size: LightUniformSize},
		{Binding: 1, Texture: s.cookies.texture()},
		{Binding: 2, Sampler: s.cookies.samplerHandle()},
		{Binding: 3, Buffer: s.paramsBuf, Size: paramsSize},
	}
	if !s.fallback {
		groupEntries = append(groupEntries,
			gpu.BindGroupEntry{Binding: 4, Buffer: s.lightsBuf, Size: s.lightsBuf.Size()},
			gpu.BindGroupEntry{Binding: 5, Buffer: s.cellsBuf, Size: s.cellsBuf.Size()},
			gpu.BindGroupEntry{Binding: 6, Buffer: s.indicesBuf, Size: s.indicesBuf.Size()},
		)
	}
	newScope := ownedChildScope(s.cx)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(newScope, func() {
		bg, err = dev.CreateBindGroupDesc(newScope, gpu.BindGroupDesc{Label: s.label + " group", Layout: s.layout, Entries: groupEntries})
	})
	if err != nil {
		if newScope != nil {
			newScope.Dispose()
		}
		return err
	}
	if s.group != nil {
		s.retiredGroups = append(s.retiredGroups, retiredCookieGroup{group: s.group, scope: s.groupScope})
	}
	s.group = bg
	s.groupScope = newScope
	s.groupEpoch = s.cookies.epoch
	return nil
}

// BeginFrame releases any retired cookie atlas textures and bind groups from earlier frames so in-flight passes recorded in the previous encoder never reference destroyed GPU handles.
func (s *ClusteredLightSystem) BeginFrame() {
	if s == nil {
		return
	}
	_ = flushRetiredCookieGroups(&s.retiredGroups)
	if s.cookies != nil {
		_ = s.cookies.flushRetired()
	}
}

// IsClustered reports whether s is running the storage-buffer clustered forward shading path.
func (s *ClusteredLightSystem) IsClustered() bool { return s != nil && !s.fallback }

// IsFallback reports whether s is running the uniform-buffer mobile / WebGL 2 / GLES 3.0 fallback path.
func (s *ClusteredLightSystem) IsFallback() bool { return s != nil && s.fallback }

// Config returns the normalized [ClusterConfig] used to construct s.
func (s *ClusteredLightSystem) Config() ClusterConfig {
	if s == nil {
		return ClusterConfig{}
	}
	return s.cfg
}

// Grid returns the underlying [ClusterGrid] in clustered mode, or nil in fallback mode.
func (s *ClusteredLightSystem) Grid() *ClusterGrid {
	if s == nil {
		return nil
	}
	return s.grid
}

// Layout returns the bind group layout a pipeline lists at [LightGroup].
func (s *ClusteredLightSystem) Layout() *gpu.BindGroupLayout {
	if s == nil {
		return nil
	}
	return s.layout
}

// BindGroup returns the bind group a render pass sets at [LightGroup].
func (s *ClusteredLightSystem) BindGroup() *gpu.BindGroup {
	if s == nil {
		return nil
	}
	return s.group
}

// WGSL returns the ready-made shader matching s's active path ([ClusteredLitWGSL] or [ClusteredFallbackWGSL]).
func (s *ClusteredLightSystem) WGSL() string {
	if s.IsFallback() {
		return ClusteredFallbackWGSL
	}
	return ClusteredLitWGSL
}

// BindingsWGSL returns the [LightGroup] declarations and shade_pbr_clustered helper matching s's active path ([ClusteredBindingsWGSL] or [ClusteredFallbackBindingsWGSL]).
func (s *ClusteredLightSystem) BindingsWGSL() string {
	if s.IsFallback() {
		return ClusteredFallbackBindingsWGSL
	}
	return ClusteredBindingsWGSL
}

// LocalBindingsWGSL returns the local-light WGSL declarations matching s's active path ([ClusteredLocalBindingsWGSL] or [ClusteredFallbackLocalBindingsWGSL]) placed at @group(group) starting at baseBinding, for composite bind groups that already include [LightWGSL] alongside fog, shadows or other scene uniforms.
func (s *ClusteredLightSystem) LocalBindingsWGSL(group, baseBinding uint32) string {
	if s.IsFallback() {
		return ClusteredFallbackLocalBindingsWGSL(group, baseBinding)
	}
	return ClusteredLocalBindingsWGSL(group, baseBinding)
}

// RigBuffer returns the uniform buffer holding the [LightRig] block (size [LightUniformSize]), so a composite scene bind group can share s's rig upload at binding 0.
func (s *ClusteredLightSystem) RigBuffer() *gpu.Buffer {
	if s == nil {
		return nil
	}
	return s.rigBuf
}

// CookieAtlasTexture returns the 2D sRGB projector cookie atlas texture owned by s, for composite scene bind groups that bind [LightWGSL] alongside other scene resources.
func (s *ClusteredLightSystem) CookieAtlasTexture() *gpu.Texture {
	if s == nil {
		return nil
	}
	return s.cookies.texture()
}

// CookieAtlasSampler returns the linear clamp-to-edge sampler for [ClusteredLightSystem.CookieAtlasTexture].
func (s *ClusteredLightSystem) CookieAtlasSampler() *gpu.Sampler {
	if s == nil {
		return nil
	}
	return s.cookies.samplerHandle()
}

// CookieAtlasEpoch increments whenever [ClusteredLightSystem.CookieAtlasTexture] changes (such as lazy promotion from its 1x1 placeholder to the full or cubemap atlas on the first projector), so a composite bind group knows when to rebind.
func (s *ClusteredLightSystem) CookieAtlasEpoch() uint64 {
	if s == nil || s.cookies == nil {
		return 0
	}
	return s.cookies.epoch
}

// CookieAtlasByteSize returns the GPU memory held by s's projector cookie atlas texture.
func (s *ClusteredLightSystem) CookieAtlasByteSize() uint64 {
	if s == nil {
		return 0
	}
	return s.cookies.byteSize()
}

// CookieAtlasUploads returns the cumulative number of projector cookie uploads (spot tiles and point cubemap strips) into s's cookie atlas.
func (s *ClusteredLightSystem) CookieAtlasUploads() uint64 {
	if s == nil || s.cookies == nil {
		return 0
	}
	return s.cookies.uploads
}

// AppendLocalLayoutEntries appends the bind group layout entries for s's local-light buffers starting at baseBinding (1 uniform buffer in fallback mode; 1 uniform buffer plus 3 read-only storage buffers in clustered mode), matching [ClusteredLightSystem.LocalBindingsWGSL].
func (s *ClusteredLightSystem) AppendLocalLayoutEntries(dst []gpu.BindGroupLayoutEntry, baseBinding uint32) []gpu.BindGroupLayoutEntry {
	if s == nil {
		return dst
	}
	dst = append(dst, gpu.BindGroupLayoutEntry{Binding: baseBinding, Visibility: gpu.StageFragment, Type: gpu.BindingUniform})
	if !s.fallback {
		dst = append(dst,
			gpu.BindGroupLayoutEntry{Binding: baseBinding + 1, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
			gpu.BindGroupLayoutEntry{Binding: baseBinding + 2, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
			gpu.BindGroupLayoutEntry{Binding: baseBinding + 3, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
		)
	}
	return dst
}

// AppendLocalBindGroupEntries appends the bind group entries for s's local-light buffers starting at baseBinding, matching [ClusteredLightSystem.AppendLocalLayoutEntries].
func (s *ClusteredLightSystem) AppendLocalBindGroupEntries(dst []gpu.BindGroupEntry, baseBinding uint32) []gpu.BindGroupEntry {
	if s == nil {
		return dst
	}
	paramsSize := uint64(ClusterParamsUniformSize)
	if s.fallback {
		paramsSize = ClusteredFallbackUniformSize
	}
	dst = append(dst, gpu.BindGroupEntry{Binding: baseBinding, Buffer: s.paramsBuf, Size: paramsSize})
	if !s.fallback {
		dst = append(dst,
			gpu.BindGroupEntry{Binding: baseBinding + 1, Buffer: s.lightsBuf, Size: s.lightsBuf.Size()},
			gpu.BindGroupEntry{Binding: baseBinding + 2, Buffer: s.cellsBuf, Size: s.cellsBuf.Size()},
			gpu.BindGroupEntry{Binding: baseBinding + 3, Buffer: s.indicesBuf, Size: s.indicesBuf.Size()},
		)
	}
	return dst
}

// FallbackLights returns the prioritized lights uploaded on the most recent update in fallback mode (nil in clustered mode).
func (s *ClusteredLightSystem) FallbackLights() []ClusterLight {
	if s == nil || !s.fallback {
		return nil
	}
	return s.fallbackDst
}

// LastStats returns the [ClusterStats] from the most recent [ClusteredLightSystem.Update] or [ClusteredLightSystem.UpdateCamera] call.
func (s *ClusteredLightSystem) LastStats() ClusterStats {
	if s == nil {
		return ClusterStats{}
	}
	return s.lastStats
}

// ByteSize returns the total GPU buffer memory owned by s, for [RenderStats] and [Budget] accounting.
func (s *ClusteredLightSystem) ByteSize() uint64 {
	if s == nil {
		return 0
	}
	var total uint64
	for _, b := range []*gpu.Buffer{s.rigBuf, s.paramsBuf, s.lightsBuf, s.cellsBuf, s.indicesBuf} {
		if b != nil {
			total += b.Size()
		}
	}
	return total
}

// Valid reports whether s's GPU resources are open and belong to a live device.
func (s *ClusteredLightSystem) Valid() bool {
	if s == nil || !s.rigBuf.Valid() || !s.cookies.valid() || !s.paramsBuf.Valid() || !s.layout.Valid() || !s.group.Valid() {
		return false
	}
	if s.fallback {
		return true
	}
	return s.lightsBuf.Valid() && s.cellsBuf.Valid() && s.indicesBuf.Valid()
}

// Bind sets s's bind group at [LightGroup] on pass, like [GPULightBuffer.Bind]. It records nothing when s is not [ClusteredLightSystem.Valid].
func (s *ClusteredLightSystem) Bind(pass *gpu.RenderPass) {
	if !s.Valid() || pass == nil {
		return
	}
	pass.SetBindGroup(LightGroup, s.group)
}

// Update validates rig and lights, assigns lights for the frame, and uploads the rig and the resulting light buffers to dev. viewportW and viewportH are the size of the rendered area the fragment shader's @builtin(position) covers, starting at its origin: under a [DynamicResolutionTarget] pass [DynamicResolutionTarget.ScaledSize], not the native size.
//
// It returns an error wrapping [ErrInvalidLight] for a malformed rig, or [ErrInvalidClusterLight] for a light that fails [ClusterLight.Validate] (including Range 0; see [ClusterLightFromPoint]), and uploads nothing in that case. Lights with zero intensity or color are culled.
//
// In clustered mode, lights are binned into view-space frustum clusters via [ClusterGrid.AssignLights]. In fallback mode, the top [ClusterConfig.FallbackMaxLights] visible lights are selected as [SelectFallbackLights] does; CulledLights counts lights outside the frustum or without power and TruncatedLights those dropped by the cap. Steady-state calls allocate nothing beyond the copies gpu.Device.WriteBuffer queues.
func (s *ClusteredLightSystem) Update(dev *gpu.Device, view, proj math3d.Mat4, near, far, viewportW, viewportH float32, rig LightRig, lights []ClusterLight) (ClusterStats, error) {
	if s == nil {
		return ClusterStats{}, nil
	}
	upload := dev != nil && s.Valid()
	viewBits := mat4FloatBits(view)
	projBits := mat4FloatBits(proj)
	nearBits := math.Float32bits(near)
	farBits := math.Float32bits(far)
	vpWBits := math.Float32bits(viewportW)
	vpHBits := math.Float32bits(viewportH)

	if s.cache.matches(s, viewBits, projBits, nearBits, farBits, vpWBits, vpHBits, rig, lights) {
		if !upload {
			return s.lastStats, nil
		}
		if s.cache.uploaded &&
			s.cache.dev == dev &&
			s.cache.devEpoch == dev.Epoch() &&
			s.cache.rigBufEpoch == s.rigBuf.Epoch() &&
			(s.fallback || s.cache.cellsBufEpoch == s.cellsBuf.Epoch()) &&
			s.groupEpoch == s.cookies.epoch {
			return s.lastStats, nil
		}
	}

	if err := rig.Validate(); err != nil {
		return ClusterStats{}, err
	}
	for i := range lights {
		if err := lights[i].Validate(); err != nil {
			return ClusterStats{}, fmt.Errorf("lights[%d]: %w", i, err)
		}
	}

	if s.fallback {
		s.fallbackDst = selectFallbackLightsWithScratch(s.fallbackDst, &s.fallbackTmp, view, proj, lights, s.cfg.FallbackMaxLights)
		stats := ClusterStats{
			InputLights:     len(lights),
			VisibleLights:   len(s.fallbackDst),
			CulledLights:    len(lights) - len(s.fallbackTmp),
			TruncatedLights: len(s.fallbackTmp) - len(s.fallbackDst),
		}
		s.lastStats = stats
		if upload {
			pointUVs, spotUVs, _, err := s.cookies.pack(dev, rig.Point, rig.Spot, s.fallbackDst)
			if err != nil {
				return stats, err
			}
			if s.groupEpoch != s.cookies.epoch {
				if err := s.rebuildGroup(dev); err != nil {
					return stats, err
				}
			}
			u := packLightUniforms(rig)
			u.PointCookieUV = pointUVs
			u.SpotCookieUV = spotUVs
			u.Encode(s.rigBytes[:])
			dev.WriteBuffer(s.rigBuf, 0, s.rigBytes[:])

			encodeFallbackUniform(&s.fallbackData, s.fallbackDst, s.cookies)
			dev.WriteBuffer(s.paramsBuf, 0, s.fallbackData[:clusterFallbackHeaderSize])
		}
		s.cache.store(s, dev, upload, viewBits, projBits, nearBits, farBits, vpWBits, vpHBits, rig, lights)
		return stats, nil
	}

	stats := s.grid.AssignLights(view, proj, near, far, lights)
	s.lastStats = stats
	if !upload {
		s.cache.store(s, nil, false, viewBits, projBits, nearBits, farBits, vpWBits, vpHBits, rig, lights)
		return stats, nil
	}

	active := s.grid.activeLights
	pointUVs, spotUVs, _, err := s.cookies.pack(dev, rig.Point, rig.Spot, active)
	if err != nil {
		return stats, err
	}
	if s.groupEpoch != s.cookies.epoch {
		if err := s.rebuildGroup(dev); err != nil {
			return stats, err
		}
	}
	u := packLightUniforms(rig)
	u.PointCookieUV = pointUVs
	u.SpotCookieUV = spotUVs
	u.Encode(s.rigBytes[:])
	dev.WriteBuffer(s.rigBuf, 0, s.rigBytes[:])

	encodeClusterParams(&s.paramsBytes, s.cfg, uint32(len(active)), viewportW, viewportH, near, far, s.grid.SliceDepths())
	dev.WriteBuffer(s.paramsBuf, 0, s.paramsBytes[:clusterParamsHeaderSize])

	if len(active) > 0 {
		for i := range active {
			encodeClusterLightGPU(s.lightsBytes[i*ClusterLightGPUSize:], active[i], s.cookies)
		}
		dev.WriteBuffer(s.lightsBuf, 0, s.lightsBytes[:len(active)*ClusterLightGPUSize])
		// Every cell holds at most MaxLightsPerCluster indices, so the packed list always fits the indices buffer.
		for i, oc := range s.grid.offsets {
			base := i * ClusterCellGPUSize
			binary.LittleEndian.PutUint32(s.cellsBytes[base+0:], oc.Offset)
			binary.LittleEndian.PutUint32(s.cellsBytes[base+4:], oc.Count)
			binary.LittleEndian.PutUint32(s.cellsBytes[base+8:], 0)
			binary.LittleEndian.PutUint32(s.cellsBytes[base+12:], 0)
		}
		dev.WriteBuffer(s.cellsBuf, 0, s.cellsBytes)
		s.cellsZeroUploaded = false
	} else if !s.cellsZeroUploaded || s.cache.dev != dev || s.cache.devEpoch != dev.Epoch() || s.cache.cellsBufEpoch != s.cellsBuf.Epoch() {
		clear(s.cellsBytes)
		dev.WriteBuffer(s.cellsBuf, 0, s.cellsBytes)
		s.cellsZeroUploaded = true
	}

	if indices := s.grid.lightIndices; len(indices) > 0 {
		for i, idx := range indices {
			binary.LittleEndian.PutUint32(s.indicesBytes[i*4:], idx)
		}
		dev.WriteBuffer(s.indicesBuf, 0, s.indicesBytes[:len(indices)*4])
	}
	s.cache.store(s, dev, true, viewBits, projBits, nearBits, farBits, vpWBits, vpHBits, rig, lights)
	return stats, nil
}

// UpdateCamera is [ClusteredLightSystem.Update] with view, projection, near, and far taken from cam.
func (s *ClusteredLightSystem) UpdateCamera(dev *gpu.Device, cam *scene3d.Camera, viewportW, viewportH float32, rig LightRig, lights []ClusterLight) (ClusterStats, error) {
	if cam == nil {
		return ClusterStats{}, nil
	}
	near := cam.Projection.Near
	far := cam.Projection.Far
	if near <= 0 && cam.Projection.Kind != scene3d.ProjectionOrthographic {
		near = 0.1
	}
	if near == 0 && far == 0 {
		near, far = 0.1, 1000
	} else if far <= near {
		far = near + 1000
	}
	return s.Update(dev, cam.ViewMatrix(), cam.ProjMatrix(), near, far, viewportW, viewportH, rig, lights)
}

// Close releases all GPU resources owned by s now instead of when their scope is disposed. Safe to call on nil or more than once.
func (s *ClusteredLightSystem) Close() error {
	if s == nil {
		return nil
	}
	s.cache = clusterUpdateCache{}
	s.cellsZeroUploaded = false
	s.tracked.release()
	err := flushRetiredCookieGroups(&s.retiredGroups)
	for _, c := range []interface{ Close() error }{s.group, s.layout, s.indicesBuf, s.cellsBuf, s.lightsBuf, s.paramsBuf, s.rigBuf} {
		if c == nil {
			continue
		}
		err = errors.Join(err, c.Close())
	}
	if s.groupScope != nil {
		s.groupScope.Dispose()
		s.groupScope = nil
	}
	if s.cookies != nil {
		err = errors.Join(err, s.cookies.close())
	}
	return err
}

func cameraPoseFromView(view math3d.Mat4) (pos, forward math3d.Vec3) {
	// Camera forward in world space is -row(2) of an orthonormal view matrix; camera position is -R^T * t.
	if inv, ok := view.Inverse(); ok {
		pos = math3d.Vec3{X: inv[12], Y: inv[13], Z: inv[14]}
		forward = math3d.Vec3{X: -inv[8], Y: -inv[9], Z: -inv[10]}
		if forward.LenSq() > 1e-12 {
			forward = forward.Norm()
		} else {
			forward = math3d.Vec3Forward()
		}
		return pos, forward
	}
	return math3d.Vec3Zero(), math3d.Vec3Forward()
}

// clusterSpecularCutBits returns c as the 16-bit fixed-point number the upper half of a light record's mask_pad.w holds.
func clusterSpecularCutBits(c float32) uint32 {
	return uint32(clamp01(c)*65535+0.5) << 16
}

func encodeClusterLightGPU(dst []byte, l ClusterLight, cookies *spotCookieAtlas) {
	// vec4 pos_range
	clusterPutFloat32LE(dst[0:], l.Position.X)
	clusterPutFloat32LE(dst[4:], l.Position.Y)
	clusterPutFloat32LE(dst[8:], l.Position.Z)
	clusterPutFloat32LE(dst[12:], l.Range)
	// vec4 color_intensity
	clusterPutFloat32LE(dst[16:], l.Color.X)
	clusterPutFloat32LE(dst[20:], l.Color.Y)
	clusterPutFloat32LE(dst[24:], l.Color.Z)
	clusterPutFloat32LE(dst[28:], l.Intensity)
	if l.Kind == ClusterLightArea {
		dir, right := l.normalizedAreaAxes()
		halfH := l.HalfHeight
		if l.Shape == AreaShapeSphere && halfH <= 0 {
			halfH = l.HalfWidth
		}
		// vec4 dir_kind
		clusterPutFloat32LE(dst[32:], dir.X)
		clusterPutFloat32LE(dst[36:], dir.Y)
		clusterPutFloat32LE(dst[40:], dir.Z)
		clusterPutFloat32LE(dst[44:], 2)
		// vec4 spot_params reused as (right.xyz, half_width)
		clusterPutFloat32LE(dst[48:], right.X)
		clusterPutFloat32LE(dst[52:], right.Y)
		clusterPutFloat32LE(dst[56:], right.Z)
		clusterPutFloat32LE(dst[60:], l.HalfWidth)
		// vec4 mask_pad: x = light mask, y = float32 bits of half_height, z = shadow tile + 1 or 0, w = shape (bits 0..2) | twoSided (bit 3) | specular cut (bits 16..31)
		var tileCode uint32
		if l.ShadowTile >= 0 && l.ShadowTile < MaxShadowedSpotLights {
			tileCode = uint32(l.ShadowTile) + 1
		}
		flags := uint32(l.Shape) & 0x7
		if l.TwoSided {
			flags |= 8
		}
		binary.LittleEndian.PutUint32(dst[64:], l.EffectiveLightMask())
		binary.LittleEndian.PutUint32(dst[68:], math.Float32bits(halfH))
		binary.LittleEndian.PutUint32(dst[72:], tileCode)
		binary.LittleEndian.PutUint32(dst[76:], flags|clusterSpecularCutBits(l.SpecularCut))
		clear(dst[80:144])
		var cookieUV math3d.Vec4
		if l.Projector != nil && cookies != nil {
			cookieUV = cookies.uvRectFor(l.Projector)
		}
		putVec4(dst[144:], cookieUV)
		return
	}
	dir := l.normalizedDir()
	scale, offset := l.spotScaleOffset()
	kind := float32(0)
	if l.Kind == ClusterLightSpot {
		kind = 1
	}
	// vec4 dir_kind
	clusterPutFloat32LE(dst[32:], dir.X)
	clusterPutFloat32LE(dst[36:], dir.Y)
	clusterPutFloat32LE(dst[40:], dir.Z)
	clusterPutFloat32LE(dst[44:], kind)
	// vec4 spot_params
	clusterPutFloat32LE(dst[48:], scale)
	clusterPutFloat32LE(dst[52:], offset)
	clusterPutFloat32LE(dst[56:], l.OuterConeCos)
	clusterPutFloat32LE(dst[60:], l.InnerConeCos)
	// vec4 mask_pad (x=light_mask, y=shadow_tile+1 or 0 for spot and point lights, w=specular cut in bits 16..31)
	var tileCode uint32
	if (l.Kind == ClusterLightSpot && l.ShadowTile >= 0 && l.ShadowTile < MaxShadowedSpotLights) ||
		(l.Kind == ClusterLightPoint && l.ShadowTile >= 0 && l.ShadowTile < MaxShadowedPointLights) {
		tileCode = uint32(l.ShadowTile) + 1
	}
	binary.LittleEndian.PutUint32(dst[64:], l.EffectiveLightMask())
	binary.LittleEndian.PutUint32(dst[68:], tileCode)
	binary.LittleEndian.PutUint32(dst[72:], 0)
	binary.LittleEndian.PutUint32(dst[76:], clusterSpecularCutBits(l.SpecularCut))
	// mat4 cookie_view_proj + vec4 cookie_uv_rect
	var cookieVP math3d.Mat4
	var cookieUV math3d.Vec4
	if l.Kind == ClusterLightSpot && l.Projector != nil {
		cookieVP = clusterSpotCookieViewProj(l)
		cookieUV = cookies.uvRectFor(l.Projector)
	} else if l.Kind == ClusterLightPoint && l.Projector != nil {
		inv := pointCookieInvRot(l.Rotation)
		cookieVP[0] = inv.X
		cookieVP[1] = inv.Y
		cookieVP[2] = inv.Z
		cookieVP[3] = inv.W
		cookieUV = cookies.pointUVRectFor(l.Projector)
	}
	putMat4(dst[80:], &cookieVP)
	putVec4(dst[144:], cookieUV)
}

func encodeClusterParams(dst *[ClusterParamsUniformSize]byte, cfg ClusterConfig, lightCount uint32, viewportW, viewportH, near, far float32, sliceDepths []float32) {
	clear(dst[:clusterParamsHeaderSize])
	// grid_info: vec4<u32>
	binary.LittleEndian.PutUint32(dst[0:], uint32(cfg.TilesX))
	binary.LittleEndian.PutUint32(dst[4:], uint32(cfg.TilesY))
	binary.LittleEndian.PutUint32(dst[8:], uint32(cfg.SlicesZ))
	binary.LittleEndian.PutUint32(dst[12:], lightCount)
	// viewport_depth: vec4<f32>
	clusterPutFloat32LE(dst[16:], viewportW)
	clusterPutFloat32LE(dst[20:], viewportH)
	clusterPutFloat32LE(dst[24:], near)
	clusterPutFloat32LE(dst[28:], far)
	// slice_depths: array<vec4<f32>, 17> (68 float32 slots starting at byte 32)
	n := min(len(sliceDepths), MaxClusterSlicesZ+1)
	for i := range n {
		clusterPutFloat32LE(dst[32+i*4:], sliceDepths[i])
	}
}

func encodeFallbackUniform(dst *[ClusteredFallbackUniformSize]byte, lights []ClusterLight, cookies *spotCookieAtlas) {
	clear(dst[:clusterFallbackHeaderSize])
	n := min(len(lights), MaxFallbackLights)
	binary.LittleEndian.PutUint32(dst[0:], uint32(n))
	for i := range n {
		encodeClusterLightGPU(dst[16+i*ClusterLightGPUSize:], lights[i], cookies)
	}
}

func clusterPutFloat32LE(dst []byte, v float32) {
	binary.LittleEndian.PutUint32(dst, math.Float32bits(v))
}
