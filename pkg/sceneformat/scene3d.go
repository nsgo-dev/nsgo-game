package sceneformat

import (
	"fmt"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// LightKind selects the kind of 3D light an object emits (LightDoc.Kind).
type LightKind string

const (
	// LightDirectional is an infinitely distant light whose parallel rays travel along the object's local -Z axis.
	LightDirectional LightKind = "directional"
	// LightPoint is an omnidirectional punctual light shining from the object's position.
	LightPoint LightKind = "point"
	// LightSpot is a cone-shaped punctual light at the object's position shining along its local -Z axis.
	LightSpot LightKind = "spot"
	// LightArea is a rectangular, elliptical, tubular or spherical (LightDoc.Shape) area light centered on the object's origin in its local XY plane, emitting along its local -Z axis (or both faces when TwoSided is set).
	LightArea LightKind = "area"
	// LightHemisphere is a two-color sky/ground ambient fill light oriented along the object's local +Y axis (SkyColor from Color, GroundColor from GroundColor).
	LightHemisphere LightKind = "hemisphere"
)

// AreaShape selects an area light's outline within its size (LightDoc.Shape).
type AreaShape string

const (
	// AreaRect fills the whole size rectangle; it is the default.
	AreaRect AreaShape = "rect"
	// AreaDisk is the ellipse inscribed in the size rectangle, a disk when its width and height are equal.
	AreaDisk AreaShape = "disk"
	// AreaTube is a cylindrical/capsule segment emitter of length Size[0] along local X and diameter Size[1].
	AreaTube AreaShape = "tube"
	// AreaSphere is an omnidirectional spherical emitter of diameter Size[0].
	AreaSphere AreaShape = "sphere"
)

// namedFloat is one named value a validator checks, kept in a slice so that the first bad value is reported in field order.
type namedFloat struct {
	name  string
	value float32
}

// ShadowFilter selects a light's shadow map filtering mode (ShadowSettings.Filter).
type ShadowFilter string

const (
	// ShadowFilterHard samples a single depth texel with hard edges.
	ShadowFilterHard ShadowFilter = "hard"
	// ShadowFilterPCF3x3 samples a 3x3 hardware-filtered comparison grid (the empty default).
	ShadowFilterPCF3x3 ShadowFilter = "pcf3x3"
	// ShadowFilterPCFSoft samples a 16-tap rotated Vogel disk with interleaved gradient noise for banding-free wide Softness.
	ShadowFilterPCFSoft ShadowFilter = "pcfSoft"
	// ShadowFilterPCSS performs contact-hardening percentage-closer soft shadows driven by LightDoc.Angle (directional) or ShadowSettings.Radius (spot/point).
	ShadowFilterPCSS ShadowFilter = "pcss"
	// ShadowFilterVSM uses Variance Shadow Mapping with separable Gaussian blur and Chebyshev light-bleed reduction (directional lights).
	ShadowFilterVSM ShadowFilter = "vsm"
)

// ShadowSettings configures per-light shadow quality and bias (LightDoc.Shadow). scenemodel.Renderer reads every field. A zero value leaves the field to the renderer.
type ShadowSettings struct {
	// Bias is the depth bias that keeps a surface from shadowing itself; must be finite and non-negative, and 0 leaves it to the renderer.
	Bias float32 `yaml:"bias,omitempty" schema:"minimum=0"`
	// NormalBias offsets the shadow lookup along the surface normal; must be finite and non-negative, and 0 leaves it to the renderer.
	NormalBias float32 `yaml:"normalBias,omitempty" schema:"minimum=0"`
	// Opacity is how dark the shadow is, in [0, 1]; 0 leaves it to the renderer.
	Opacity float32 `yaml:"opacity,omitempty" schema:"minimum=0,maximum=1"`
	// Softness widens the shadow's edge: it scales the filter spacing in shadow map texels (or VSM blur radius). 0 leaves the renderer default, a value below 1 sharpens the edge, and a value above 1 widens the filter and scales bias; use filter: pcfSoft for banding-free wide softness above 2. Must be finite and non-negative.
	Softness float32 `yaml:"softness,omitempty" schema:"minimum=0"`
	// Filter selects the shadow filtering mode: "hard", "pcf3x3" (default when empty), "pcfSoft" (16-tap rotated Vogel PCF), "pcss" (contact-hardening penumbra), or "vsm" (Variance Shadow Map on directional lights).
	Filter ShadowFilter `yaml:"filter,omitempty" schema:"enum=hard|pcf3x3|pcfSoft|pcss|vsm"`
	// Radius is the world-space emitter radius for local light PCSS (spot and point lights); 0 uses the renderer default. Must be finite and non-negative.
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Colored enables an RGB transmittance shadow pass for transmissive and colored transparent casters so direct light is tinted through stained glass or colored bottles.
	Colored bool `yaml:"colored,omitempty"`
	// Cascades is the number of shadow cascades of a directional light, in [0, 4]: each cascade is a shadow map tile fitted to one slice of the camera's view out to MaxDistance (or the camera's far plane when MaxDistance is 0), so shadows near the camera are sharper than one map covering the same distance. 0 keeps one shadow map. The renderer reads it from the first shadow-casting directional light in document order when it is created, and ignores it on other kinds.
	Cascades int `yaml:"cascades,omitempty" schema:"minimum=0,maximum=4"`
	// MaxDistance is the distance from the camera beyond which a directional light casts no shadow; the renderer fits the light's shadow map, or splits its cascades, within it. Must be finite and non-negative, and 0 shadows the whole visible scene.
	MaxDistance float32 `yaml:"maxDistance,omitempty" schema:"minimum=0"`
}

// FadeSettings controls distance-based light and shadow fading (LightDoc.Fade). Point and spot lights fade with camera distance using a smoothstep curve. A zero length cuts off at the begin distance, and shadow zero follows Begin.
type FadeSettings struct {
	// Begin is the distance from the camera at which the light starts to fade; must be finite and non-negative.
	Begin float32 `yaml:"begin,omitempty" schema:"minimum=0"`
	// Length is the distance over which the light fades out after Begin; must be finite and non-negative.
	Length float32 `yaml:"length,omitempty" schema:"minimum=0"`
	// Shadow is the distance from the camera at which the light's shadow starts to fade; must be finite and non-negative.
	Shadow float32 `yaml:"shadow,omitempty" schema:"minimum=0"`
}

// Light bake mode values for [LightDoc.Bake].
const (
	// LightBakeStatic bakes direct and indirect lighting from this light into lightmaps and skips it at runtime on lightmapped surfaces.
	LightBakeStatic = "static"
	// LightBakeMixed bakes indirect bounce into lightmaps and static occlusion into a shadowmask while keeping the light active for real-time direct lighting, dynamic shadows, and specular highlights.
	LightBakeMixed = "mixed"
	// LightBakeDynamic leaves this light fully real-time and excludes it from lightmap bakes.
	LightBakeDynamic = "dynamic"
	// LightBakeOff excludes this light from lightmap bakes.
	LightBakeOff = "off"
)

// LightDoc configures a 3D light attached to an object (ObjectDoc.Light). Its world position and forward direction (local -Z) come from the object's 3D transform. Version 4.
type LightDoc struct {
	// Kind selects LightDirectional ("directional"), LightPoint ("point"), LightSpot ("spot"), LightArea ("area") or LightHemisphere ("hemisphere").
	Kind LightKind `yaml:"kind" schema:"required,enum=directional|point|spot|area|hemisphere"`
	// Color is an optional CSS color string (sRGB converted to linear light when shaded, or color(srgb-linear r g b) for float32 linear precision); empty defaults to white. Mutually exclusive with ColorLinear. On LightHemisphere it is the sky color.
	Color string `yaml:"color,omitempty"`
	// ColorLinear is an optional full-precision linear RGB light color [r, g, b], each channel finite and non-negative; mutually exclusive with Color. On LightHemisphere it is the sky color.
	ColorLinear *[3]float32 `yaml:"colorLinear,omitempty,flow"`
	// GroundColor is an optional CSS color string for the lower hemisphere of a LightHemisphere light (sRGB or color(srgb-linear r g b)); empty defaults to "#2b2b2e". Mutually exclusive with GroundColorLinear and refused on other kinds.
	GroundColor string `yaml:"groundColor,omitempty"`
	// GroundColorLinear is an optional full-precision linear RGB lower-hemisphere color [r, g, b] for a LightHemisphere light, each channel finite and non-negative; mutually exclusive with GroundColor and refused on other kinds.
	GroundColorLinear *[3]float32 `yaml:"groundColorLinear,omitempty,flow"`
	// Temperature is an optional blackbody color temperature in Kelvin, from 1000 to 40000, whose linear tint (render3d.BlackbodyColor, largest channel 1) multiplies Color; nil leaves the light untinted. Must be finite.
	Temperature *float32 `yaml:"temperature,omitempty" schema:"minimum=1000,maximum=40000"`
	// Intensity scales the light's color; nil defaults to 1. Must be finite and non-negative. On area lights, intensity is the same total quantity as a point light's spread over the shape (radiance = intensity / area).
	Intensity *float32 `yaml:"intensity,omitempty" schema:"minimum=0"`
	// Range is the smooth distance falloff cutoff in world units for point, spot and area lights; 0 derives a range from intensity on clustered lights or gives unbounded inverse-square falloff on rig lights. Must be finite and non-negative; refused on directional and hemisphere lights when non-zero.
	Range float32 `yaml:"range,omitempty" schema:"minimum=0"`
	// Size is an area light's width along local X and height along local Y in world units (for AreaTube, length and diameter; for AreaSphere, diameter in X), multiplied by the object's world scale X and Y. Required, finite and positive on area lights; refused on other kinds.
	Size [2]float32 `yaml:"size,omitempty"`
	// Shape is an area light's outline within Size: AreaRect ("rect"), the default when empty, AreaDisk ("disk"), AreaTube ("tube") or AreaSphere ("sphere"). Refused on other kinds.
	Shape AreaShape `yaml:"shape,omitempty" schema:"enum=rect|disk|tube|sphere"`
	// TwoSided makes a planar area light (AreaRect or AreaDisk) emit from both front and back faces instead of culling back-facing points. Refused on non-area lights.
	TwoSided bool `yaml:"twoSided,omitempty"`
	// Angle is a directional light's angular diameter in degrees, in [0, 180] (the real sun is about 0.53): lightmap bakes, path-traced renders, and PCSS shadow maps soften its shadows with distance from the occluder, about distance * tan(angle) wide. 0 keeps a single direction and sharp shadows. Refused on other kinds when non-zero.
	Angle float32 `yaml:"angle,omitempty" schema:"minimum=0,maximum=180"`
	// Specular scales what the light adds to specular and clear coat reflections, in [0, 1]; nil defaults to 1. At 0 it lights surfaces and casts shadows without a highlight, for a light inside a lamp whose glowing mesh is reflected already. Refused on hemisphere lights.
	Specular *float32 `yaml:"specular,omitempty" schema:"minimum=0,maximum=1"`
	// Radius is a point or spot light's radius in world units, not multiplied by the object's scale: lightmap bakes and path-traced renders treat the light as a glowing sphere, so its shadows soften with distance from the occluder, while intensity, range and the spot cone keep their meaning, measured from the sphere's center. 0 keeps an infinitesimal light and sharp traced shadows. Rasterized lights and shadows ignore it. Must be finite and non-negative; refused on other kinds when non-zero.
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Spread is the full angle in degrees, in (0, 180], of the cone around an area light's normal that each point of it emits into in lightmap bakes and path-traced renders, like a grid on a softbox; nil defaults to 180, the whole half-space in front of the light. The light inside the cone keeps its brightness, so a narrower spread shrinks the lit area and lowers the total power. Rasterized lights ignore it. Refused on other kinds.
	Spread *float32 `yaml:"spread,omitempty" schema:"exclusiveMinimum=0,maximum=180"`
	// Portal makes an area light emit nothing, whatever its intensity, and mark instead an opening, such as a window, the sky comes in through toward the light's front (local -Z). Path-traced renders with environment sampling look for the sky through the portals a surface is in front of, which lowers the noise of rooms lit from outside without changing their light. Rasterized renders and lightmap bakes ignore it. Refused on other kinds and on the tube and sphere shapes.
	Portal bool `yaml:"portal,omitempty"`
	// InnerCone is a spot light's inner cone half-angle in degrees, in [0, outerCone); defaults to 0. Refused on non-spot lights when non-zero.
	InnerCone float32 `yaml:"innerCone,omitempty" schema:"minimum=0,maximum=90"`
	// OuterCone is a spot light's outer cone half-angle in degrees, in (0, 90]; nil defaults to 45 for spot lights. On an area light with shadows it is instead the half-angle of the cone its shadow covers (nil defaults to 60), and surfaces outside it are lit unshadowed. Refused on other lights.
	OuterCone *float32 `yaml:"outerCone,omitempty" schema:"exclusiveMinimum=0,maximum=90"`
	// Shadows enables shadow casting for this light; refused on area lights until area shadows are supported.
	Shadows bool `yaml:"shadows,omitempty"`
	// LightMask is the 32-bit bitmask of 3D render layers this light illuminates; 0 illuminates all layers.
	LightMask uint32 `yaml:"lightMask,omitempty"`
	// ShadowMask is the 32-bit bitmask of 3D render layers that cast shadows for this light; 0 includes all layers.
	ShadowMask uint32 `yaml:"shadowMask,omitempty"`
	// Bake selects how lightmap baking treats this light: "static" bakes direct and indirect lighting, "mixed" bakes indirect bounce into lightmaps and static occlusion into a shadowmask while keeping the light active in real time, "dynamic" leaves it real-time, "off" excludes it from bakes; empty leaves the renderer default.
	Bake string `yaml:"bake,omitempty" schema:"enum=static|mixed|dynamic|off"`

	// Shadow contains optional bias, opacity, softness, cascade and distance settings (ShadowSettings says which ones the renderer reads).
	Shadow ShadowSettings `yaml:"shadow,omitempty"`
	// Fade contains optional light and shadow distance fade settings for point and spot lights. Directional lights cannot set fade.
	Fade FadeSettings `yaml:"fade,omitempty"`
	// Projector is the slash-separated path from the project root to an sRGB cookie texture: a 2D texture projected across a spot light's cone or an area light's emitter surface, or a cubemap texture (6x1 or 1x6 strip, 4x3 or 3x4 cross) or .ies photometric profile projected omnidirectionally by a point light. Refused on directional and hemisphere lights.
	Projector string `yaml:"projector,omitempty"`
}

// MarshalYAML omits Size when zero (yaml/v3's omitempty does not omit fixed-length arrays)
// and writes a non-zero Size in flow style ([w, h]) so directional, point and spot lights
// keep byte-identical YAML output.
func (l LightDoc) MarshalYAML() (any, error) {
	type lightDocYAML struct {
		Kind              LightKind      `yaml:"kind"`
		Color             string         `yaml:"color,omitempty"`
		ColorLinear       *[3]float32    `yaml:"colorLinear,omitempty,flow"`
		GroundColor       string         `yaml:"groundColor,omitempty"`
		GroundColorLinear *[3]float32    `yaml:"groundColorLinear,omitempty,flow"`
		Temperature       *float32       `yaml:"temperature,omitempty"`
		Intensity         *float32       `yaml:"intensity,omitempty"`
		Range             float32        `yaml:"range,omitempty"`
		Size              *[2]float32    `yaml:"size,omitempty,flow"`
		Shape             AreaShape      `yaml:"shape,omitempty"`
		TwoSided          bool           `yaml:"twoSided,omitempty"`
		Angle             float32        `yaml:"angle,omitempty"`
		Specular          *float32       `yaml:"specular,omitempty"`
		Radius            float32        `yaml:"radius,omitempty"`
		Spread            *float32       `yaml:"spread,omitempty"`
		Portal            bool           `yaml:"portal,omitempty"`
		InnerCone         float32        `yaml:"innerCone,omitempty"`
		OuterCone         *float32       `yaml:"outerCone,omitempty"`
		Shadows           bool           `yaml:"shadows,omitempty"`
		LightMask         uint32         `yaml:"lightMask,omitempty"`
		ShadowMask        uint32         `yaml:"shadowMask,omitempty"`
		Bake              string         `yaml:"bake,omitempty"`
		Shadow            ShadowSettings `yaml:"shadow,omitempty"`
		Fade              FadeSettings   `yaml:"fade,omitempty"`
		Projector         string         `yaml:"projector,omitempty"`
	}
	out := lightDocYAML{
		Kind:              l.Kind,
		Color:             l.Color,
		ColorLinear:       l.ColorLinear,
		GroundColor:       l.GroundColor,
		GroundColorLinear: l.GroundColorLinear,
		Temperature:       l.Temperature,
		Intensity:         l.Intensity,
		Range:             l.Range,
		Shape:             l.Shape,
		TwoSided:          l.TwoSided,
		Angle:             l.Angle,
		Specular:          l.Specular,
		Radius:            l.Radius,
		Spread:            l.Spread,
		Portal:            l.Portal,
		InnerCone:         l.InnerCone,
		OuterCone:         l.OuterCone,
		Shadows:           l.Shadows,
		LightMask:         l.LightMask,
		ShadowMask:        l.ShadowMask,
		Bake:              l.Bake,
		Shadow:            l.Shadow,
		Fade:              l.Fade,
		Projector:         l.Projector,
	}
	if l.Size != ([2]float32{}) {
		sz := l.Size
		out.Size = &sz
	}
	return out, nil
}

// EffectiveIntensity returns l.Intensity, defaulting to 1 when nil.
func (l *LightDoc) EffectiveIntensity() float32 {
	if l == nil || l.Intensity == nil {
		return 1
	}
	return *l.Intensity
}

// EffectiveOuterCone returns a spot light's outer cone half-angle in degrees, defaulting to 45 when nil.
func (l *LightDoc) EffectiveOuterCone() float32 {
	if l == nil || l.OuterCone == nil {
		return 45
	}
	return *l.OuterCone
}

// SpecularCut returns the share of its reflections the light leaves out, 1 - Specular (render3d.PointLight.SpecularCut), 0 when Specular is nil.
func (l *LightDoc) SpecularCut() float32 {
	if l == nil || l.Specular == nil {
		return 0
	}
	return 1 - *l.Specular
}

// EffectiveSpread returns l.Spread in degrees, defaulting to 180, an area light's whole half-space, when nil.
func (l *LightDoc) EffectiveSpread() float32 {
	if l == nil || l.Spread == nil {
		return 180
	}
	return *l.Spread
}

// EffectiveColor returns l.Color, defaulting to "#ffffff" when empty.
func (l *LightDoc) EffectiveColor() string {
	if l == nil || l.Color == "" {
		return "#ffffff"
	}
	return l.Color
}

// EffectiveGroundColor returns l.GroundColor, defaulting to "#2b2b2e" when empty.
func (l *LightDoc) EffectiveGroundColor() string {
	if l == nil || l.GroundColor == "" {
		return "#2b2b2e"
	}
	return l.GroundColor
}

// EffectiveLightMask returns l.LightMask, defaulting zero to all 32 render layers (^uint32(0)).
func (l *LightDoc) EffectiveLightMask() uint32 {
	if l == nil || l.LightMask == 0 {
		return ^uint32(0)
	}
	return l.LightMask
}

// EffectiveShadowMask returns l.ShadowMask, defaulting zero to all 32 render layers (^uint32(0)).
func (l *LightDoc) EffectiveShadowMask() uint32 {
	if l == nil || l.ShadowMask == 0 {
		return ^uint32(0)
	}
	return l.ShadowMask
}

// CastShadowMode selects whether a 3D object casts shadows and draws in the main pass (ObjectDoc.CastShadow).
type CastShadowMode string

const (
	// CastShadowOn draws the object in both the main pass and shadow passes (the empty default).
	CastShadowOn CastShadowMode = "on"
	// CastShadowOff draws the object in the main pass and excludes it from shadow passes.
	CastShadowOff CastShadowMode = "off"
	// CastShadowDoubleSided draws the object in the main pass and renders both faces in shadow passes.
	CastShadowDoubleSided CastShadowMode = "doubleSided"
	// CastShadowOnly skips the object in the main pass and renders it only in shadow passes.
	CastShadowOnly CastShadowMode = "only"
)

// VisibilityFadeMode selects how a 3D object transitions across its visibility range margins (VisibilityRangeDoc.Fade).
type VisibilityFadeMode string

const (
	// VisibilityFadeDisabled hard-culls at Begin and End using BeginMargin and EndMargin as hysteresis deadbands.
	VisibilityFadeDisabled VisibilityFadeMode = "disabled"
	// VisibilityFadeSelf fades the object smoothly via screen-door dithering across its margins.
	VisibilityFadeSelf VisibilityFadeMode = "self"
	// VisibilityFadeDependencies fades the object across its margins for HLOD hand-offs: fading in over its begin band it dithers the pixels an object fading out over the same band drops, and an object naming an HLOD parent (VisibilityRangeDoc.Parent) switches with that parent.
	VisibilityFadeDependencies VisibilityFadeMode = "dependencies"
)

// VisibilityRangeDoc configures camera-distance culling and screen-door dither fading for a 3D object (ObjectDoc.VisibilityRange). Version 4.
type VisibilityRangeDoc struct {
	// Begin is the minimum camera distance in world units at which the object becomes visible; 0 disables the near cutoff.
	Begin float32 `yaml:"begin,omitempty" schema:"minimum=0"`
	// End is the maximum camera distance in world units beyond which the object is culled; 0 disables the far cutoff.
	End float32 `yaml:"end,omitempty" schema:"minimum=0"`
	// BeginMargin is the hysteresis deadband (for fade "disabled") or fade-in width (for "self"/"dependencies") around Begin.
	BeginMargin float32 `yaml:"beginMargin,omitempty" schema:"minimum=0"`
	// EndMargin is the hysteresis deadband (for fade "disabled") or fade-out width (for "self"/"dependencies") around End.
	EndMargin float32 `yaml:"endMargin,omitempty" schema:"minimum=0"`
	// Fade selects "disabled" (default, hard cull with hysteresis), "self" (dithered fade), or "dependencies" (HLOD dithered fade).
	Fade VisibilityFadeMode `yaml:"fade,omitempty" schema:"enum=disabled|self|dependencies"`
	// Parent names the HLOD proxy object that replaces this object when far away, which needs fade "dependencies" here and on the parent and a parent begin above 0, and excludes end and endMargin: both are measured from the centre of the parent's bounds, and the object's end band is the parent's begin band, so the object is drawn exactly while the parent is not and fades out as the parent fades in (#4086).
	Parent string `yaml:"parent,omitempty"`
}

// EffectiveFade returns v.Fade, defaulting empty to VisibilityFadeDisabled.
func (v *VisibilityRangeDoc) EffectiveFade() VisibilityFadeMode {
	if v == nil || v.Fade == "" {
		return VisibilityFadeDisabled
	}
	return v.Fade
}

// Clone returns a deep copy of v, or nil when v is nil.
func (v *VisibilityRangeDoc) Clone() *VisibilityRangeDoc {
	if v == nil {
		return nil
	}
	out := *v
	return &out
}

// Clone returns a deep copy of l, or nil when l is nil.
func (l *LightDoc) Clone() *LightDoc {
	if l == nil {
		return nil
	}
	out := *l
	out.ColorLinear = clonePtr(l.ColorLinear)
	out.GroundColorLinear = clonePtr(l.GroundColorLinear)
	out.Temperature = clonePtr(l.Temperature)
	out.Intensity = clonePtr(l.Intensity)
	out.OuterCone = clonePtr(l.OuterCone)
	out.Spread = clonePtr(l.Spread)
	out.Specular = clonePtr(l.Specular)
	return &out
}

// ProjectionKind selects a 3D camera's projection (Camera3DDoc.Projection).
type ProjectionKind string

const (
	// ProjectionPerspective projects a perspective view frustum.
	ProjectionPerspective ProjectionKind = "perspective"
	// ProjectionOrthographic projects a parallel orthographic view volume.
	ProjectionOrthographic ProjectionKind = "orthographic"
)

// GlowDoc configures bloom/glow extraction and compositing (EnvironmentDoc.Glow). Omitted intensity, threshold and softKnee take render3d.DefaultBloomConfig's values, while an explicit 0 is kept; omitted radius (0) uses the default radius. A material file's emissive color is at most 1.0 per channel, so a plain emissive surface needs threshold <= 1; HDR emission above 1.0 comes from emissiveStrength > 1, emissiveMap.strength > 1 or glTF KHR_materials_emissive_strength.
type GlowDoc struct {
	// Intensity scales the bloom added back to the image; nil defaults to render3d.DefaultBloomConfig().Intensity (0.6). Must be finite and non-negative.
	Intensity *float32 `yaml:"intensity,omitempty" schema:"minimum=0"`
	// Threshold is the brightness above which a pixel blooms; nil defaults to render3d.DefaultBloomConfig().Threshold (0.8). Must be finite and non-negative.
	Threshold *float32 `yaml:"threshold,omitempty" schema:"minimum=0"`
	// SoftKnee softens the threshold's cutoff, in [0, 1]; nil defaults to render3d.DefaultBloomConfig().SoftKnee (0.5).
	SoftKnee *float32 `yaml:"softKnee,omitempty" schema:"minimum=0,maximum=1"`
	// Radius is the blur radius in pixels; must be non-negative, and 0 uses render3d.DefaultBloomConfig().Radius (1.5).
	Radius int `yaml:"radius,omitempty" schema:"minimum=0"`
	// HalfRes computes the bloom at half resolution.
	HalfRes bool `yaml:"halfRes,omitempty"`
}

// Clone returns a deep copy of g, or nil when g is nil.
func (g *GlowDoc) Clone() *GlowDoc {
	if g == nil {
		return nil
	}
	out := *g
	out.Intensity = clonePtr(g.Intensity)
	out.Threshold = clonePtr(g.Threshold)
	out.SoftKnee = clonePtr(g.SoftKnee)
	return &out
}

// SSAODoc configures screen-space ambient occlusion (EnvironmentDoc.SSAO), darkening ambient light and image-based lighting in corners and crevices. Its presence turns SSAO on, and each zero field keeps render3d.DefaultSSAOConfig's value; omit the whole block to leave SSAO off.
type SSAODoc struct {
	// Radius is the world-space sampling radius; must be finite and non-negative. Zero uses render3d's default (0.6).
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Intensity scales the occlusion darkening strength in [0, 4]; must be finite. Zero uses render3d's default (1.2).
	Intensity float32 `yaml:"intensity,omitempty" schema:"minimum=0,maximum=4"`
	// Samples is the number of hemisphere samples per pixel; must be 0 or in [4, 16], and 0 uses render3d's default (12).
	Samples int `yaml:"samples,omitempty" schema:"minimum=0,maximum=16"`
}

// DOFDoc configures depth of field (Camera3DDoc.DOF). The practical model ramps blur over focusRange up to maxBlur output pixels; fStop instead derives the blur from a thin lens with the camera's focal length and frame, as Blender does. focusObject replaces focusDistance with the distance to an object, read each frame. Omitted focusDistance and focusRange use render3d's defaults.
type DOFDoc struct {
	// FocusDistance is the distance from the camera that is in focus; must be finite and non-negative.
	FocusDistance float32 `yaml:"focusDistance,omitempty" schema:"minimum=0"`
	// FocusRange is the depth around FocusDistance that stays sharp; must be finite and non-negative.
	FocusRange float32 `yaml:"focusRange,omitempty" schema:"minimum=0"`
	// MaxBlur is the largest blur radius out of focus in output pixels; must be finite and non-negative. Zero disables depth of field.
	MaxBlur float32 `yaml:"maxBlur,omitempty" schema:"minimum=0"`
	// FStop is the lens f-number of a perspective camera; it must be finite and positive, and it excludes focusRange and maxBlur. Scene units are metres and the focal length is focalLength, or for a camera authored with fov the one a 24 mm tall frame gives.
	FStop float32 `yaml:"fStop,omitempty" schema:"exclusiveMinimum=0"`
	// FocusObject names a scene object whose world position, measured along the view direction, is the focus distance; it excludes focusDistance.
	FocusObject string `yaml:"focusObject,omitempty"`
	// Blades is the number of sides of a polygonal lens opening, at least 3; 0 leaves it round. Only the path tracer (lightbake) shapes the bokeh with it.
	Blades int `yaml:"blades,omitempty" schema:"minimum=0"`
	// BladeRotation turns the polygon counterclockwise in the image, in degrees; at 0 the middle of one side faces right, as in Blender. It needs blades.
	BladeRotation float32 `yaml:"bladeRotation,omitempty"`
}

// Camera3DDoc configures a 3D camera attached to an object (ObjectDoc.Camera). Its world position and orientation (looking down local -Z with +Y up) come from the object's 3D transform. Version 4.
type Camera3DDoc struct {
	// Projection selects ProjectionPerspective ("perspective") or ProjectionOrthographic ("orthographic"); empty defaults to perspective.
	Projection ProjectionKind `yaml:"projection,omitempty" schema:"enum=perspective|orthographic"`
	// FOV is a perspective camera's vertical field of view in degrees, in (0, 180); nil defaults to 60. Refused on orthographic cameras.
	FOV *float32 `yaml:"fov,omitempty" schema:"exclusiveMinimum=0,exclusiveMaximum=180"`
	// FocalLength is a perspective lens focal length in millimetres. It is mutually exclusive with FOV.
	FocalLength *float32 `yaml:"focalLength,omitempty" schema:"exclusiveMinimum=0"`
	// SensorWidth and SensorHeight are the physical sensor dimensions in millimetres. They default to 36 and 24 when focalLength is set.
	SensorWidth  *float32 `yaml:"sensorWidth,omitempty" schema:"exclusiveMinimum=0"`
	SensorHeight *float32 `yaml:"sensorHeight,omitempty" schema:"exclusiveMinimum=0"`
	// SensorFit selects horizontal, vertical or Blender-compatible automatic sensor fitting; empty defaults to auto.
	SensorFit scene3d.SensorFit `yaml:"sensorFit,omitempty" schema:"enum=auto|horizontal|vertical"`
	// OrthoHeight is an orthographic camera's full vertical world height; nil defaults to 10. Must be finite and positive; mutually exclusive with orthoLeft/orthoRight/orthoBottom/orthoTop and refused on perspective cameras.
	OrthoHeight *float32 `yaml:"orthoHeight,omitempty" schema:"exclusiveMinimum=0"`
	// OrthoLeft is the left view-space bound of an asymmetric orthographic camera. All four of orthoLeft, orthoRight, orthoBottom and orthoTop must be set together with orthoLeft < orthoRight and orthoBottom < orthoTop; mutually exclusive with orthoHeight and refused on perspective cameras.
	OrthoLeft *float32 `yaml:"orthoLeft,omitempty"`
	// OrthoRight is the right view-space bound of an asymmetric orthographic camera.
	OrthoRight *float32 `yaml:"orthoRight,omitempty"`
	// OrthoBottom is the bottom view-space bound of an asymmetric orthographic camera.
	OrthoBottom *float32 `yaml:"orthoBottom,omitempty"`
	// OrthoTop is the top view-space bound of an asymmetric orthographic camera.
	OrthoTop *float32 `yaml:"orthoTop,omitempty"`
	// Near is the near clip plane distance; nil defaults to 0.1. Must be finite and positive for perspective cameras, and finite for orthographic cameras.
	Near *float32 `yaml:"near,omitempty"`
	// Far is the far clip plane distance; nil defaults to 1000. Must be finite and greater than near.
	Far *float32 `yaml:"far,omitempty"`
	// Zoom is the camera's optical zoom multiplier; nil defaults to 1. Values above 1 zoom in by dividing the projection frustum's half-extents by Zoom. Must be finite and positive.
	Zoom *float32 `yaml:"zoom,omitempty" schema:"exclusiveMinimum=0"`
	// ShiftX shifts the projection window horizontally as a fraction of the larger frame dimension (positive moves the frame right, moving subjects left); nil defaults to 0. Must be finite.
	ShiftX *float32 `yaml:"shiftX,omitempty"`
	// ShiftY shifts the projection window vertically as a fraction of the larger frame dimension (positive moves the frame up, moving subjects down); nil defaults to 0. Must be finite.
	ShiftY *float32 `yaml:"shiftY,omitempty"`
	// LayerMask is the 32-bit bitmask of 3D render layers this camera sees; 0 sees all layers (scene3d.LayerAll).
	LayerMask uint32 `yaml:"layerMask,omitempty"`
	// Current marks this camera as the scene's active 3D camera. At most one camera in a scene may be current; when none is marked, the first 3D camera in document order is used.
	Current bool `yaml:"current,omitempty"`
	// DOF optionally configures depth of field for this camera; nil leaves it disabled.
	DOF *DOFDoc `yaml:"dof,omitempty"`
	// Panorama replaces a perspective camera's projection with a panoramic one in path-traced renders; the rasterizer's image renders refuse the camera.
	Panorama *PanoramaDoc `yaml:"panorama,omitempty"`
	// MotionBlur blurs what moves while the shutter is open in path-traced renders of a moving scene; the rasterizer ignores it.
	MotionBlur *MotionBlurDoc `yaml:"motionBlur,omitempty"`
}

// EffectiveProjection returns c.Projection, defaulting to ProjectionPerspective when empty.
func (c *Camera3DDoc) EffectiveProjection() ProjectionKind {
	if c == nil || c.Projection == "" {
		return ProjectionPerspective
	}
	return c.Projection
}

// EffectiveFOV returns a perspective camera's vertical field of view in degrees, defaulting to 60 when nil.
func (c *Camera3DDoc) EffectiveFOV() float32 {
	if c == nil || c.FOV == nil {
		return 60
	}
	return *c.FOV
}

// FOVYDegrees resolves the authored perspective lens against a viewport aspect ratio.
func (c *Camera3DDoc) FOVYDegrees(aspect float32) float32 {
	if c == nil || c.FocalLength == nil {
		return c.EffectiveFOV()
	}
	sw, sh := float32(36), float32(24)
	if c.SensorWidth != nil {
		sw = *c.SensorWidth
	}
	if c.SensorHeight != nil {
		sh = *c.SensorHeight
	}
	return math3d.RadToDeg(scene3d.FOVYFromFocalLength(*c.FocalLength, sw, sh, c.SensorFit, aspect))
}

// EffectiveOrthoHeight returns an orthographic camera's full vertical world height, defaulting to 10 when nil.
func (c *Camera3DDoc) EffectiveOrthoHeight() float32 {
	if c == nil || c.OrthoHeight == nil {
		return 10
	}
	return *c.OrthoHeight
}

// EffectiveNear returns the near clip plane distance, defaulting to 0.1 when nil.
func (c *Camera3DDoc) EffectiveNear() float32 {
	if c == nil || c.Near == nil {
		return 0.1
	}
	return *c.Near
}

// EffectiveFar returns the far clip plane distance, defaulting to 1000 when nil.
func (c *Camera3DDoc) EffectiveFar() float32 {
	if c == nil || c.Far == nil {
		return 1000
	}
	return *c.Far
}

// EffectiveShiftX returns the horizontal lens shift as a fraction of the larger frame dimension, defaulting to 0 when nil.
func (c *Camera3DDoc) EffectiveShiftX() float32 {
	if c == nil || c.ShiftX == nil {
		return 0
	}
	return *c.ShiftX
}

// EffectiveShiftY returns the vertical lens shift as a fraction of the larger frame dimension, defaulting to 0 when nil.
func (c *Camera3DDoc) EffectiveShiftY() float32 {
	if c == nil || c.ShiftY == nil {
		return 0
	}
	return *c.ShiftY
}

// EffectiveZoom returns the camera's optical zoom multiplier, defaulting to 1 when nil.
func (c *Camera3DDoc) EffectiveZoom() float32 {
	if c == nil || c.Zoom == nil {
		return 1
	}
	return *c.Zoom
}

// EffectiveLayerMask returns c.LayerMask, defaulting zero (or nil) to all 32 render layers (scene3d.LayerAll).
func (c *Camera3DDoc) EffectiveLayerMask() uint32 {
	if c == nil || c.LayerMask == 0 {
		return scene3d.LayerAll
	}
	return c.LayerMask
}

// HasAsymmetricOrtho reports whether c specifies all four explicit asymmetric orthographic bounds (OrthoLeft, OrthoRight, OrthoBottom, and OrthoTop).
func (c *Camera3DDoc) HasAsymmetricOrtho() bool {
	return c != nil && c.OrthoLeft != nil && c.OrthoRight != nil && c.OrthoBottom != nil && c.OrthoTop != nil
}

// Clone returns a deep copy of c, or nil when c is nil.
func (c *Camera3DDoc) Clone() *Camera3DDoc {
	if c == nil {
		return nil
	}
	out := *c
	out.FOV = clonePtr(c.FOV)
	out.FocalLength = clonePtr(c.FocalLength)
	out.SensorWidth = clonePtr(c.SensorWidth)
	out.SensorHeight = clonePtr(c.SensorHeight)
	out.OrthoHeight = clonePtr(c.OrthoHeight)
	out.OrthoLeft = clonePtr(c.OrthoLeft)
	out.OrthoRight = clonePtr(c.OrthoRight)
	out.OrthoBottom = clonePtr(c.OrthoBottom)
	out.OrthoTop = clonePtr(c.OrthoTop)
	out.Near = clonePtr(c.Near)
	out.Far = clonePtr(c.Far)
	out.Zoom = clonePtr(c.Zoom)
	out.ShiftX = clonePtr(c.ShiftX)
	out.ShiftY = clonePtr(c.ShiftY)
	if c.DOF != nil {
		dof := *c.DOF
		out.DOF = &dof
	}
	out.Panorama = clonePtr(c.Panorama)
	out.MotionBlur = clonePtr(c.MotionBlur)
	return &out
}

// SkyKind selects how the 3D scene sky background and environment map are generated (SkyDoc.Kind).
type SkyKind string

const (
	// SkyColor fills the sky background with a single solid color (SkyDoc.Color).
	SkyColor SkyKind = "color"
	// SkyGradient draws a procedural three-band gradient sky from Zenith through Horizon to Ground.
	SkyGradient SkyKind = "gradient"
	// SkyHDR loads an equirectangular Radiance .hdr or OpenEXR .exr panorama from SkyDoc.HDR into an HDR cubemap for both skybox rendering and image-based lighting.
	SkyHDR SkyKind = "hdr"
	// SkyProcedural draws a baked linear HDR procedural sky blending from Horizon toward Top and Ground along HorizonCurve, optionally rotated by Rotation, with an additive sun disk aligned to the scene's first visible directional light (scaled by SunDiskScale).
	SkyProcedural SkyKind = "procedural"
	// SkyPhysical describes a physically based atmospheric sky lit by the scene's first directional light. scenemodel bakes it once at build time into the skybox cubemap and image-based lighting (SkyDoc.Rotation, RadianceSize, SunDiskScale and Atmosphere); a sun moved after the build does not re-bake it.
	SkyPhysical SkyKind = "physical"
	// SkyStudio draws a procedural asset-free studio softbox environment (render3d.StudioEnvironmentHDRCubemap) with neutral room bounce and HDR softboxes for PBR look-dev without external .hdr files.
	SkyStudio SkyKind = "studio"
)

// GroundProjectionDoc configures ground-projected skybox dome rendering (SkyDoc.GroundProjection).
// Lower-hemisphere rays intersect the virtual floor plane y = Center[1] relative to virtual capture Height
// and re-project onto a dome of Radius centered at (Center[0], Center[1] + Height, Center[2]).
type GroundProjectionDoc struct {
	// Height is the virtual panorama capture height above the floor plane in world units; must be finite and positive.
	Height float32 `yaml:"height" schema:"required,exclusiveMinimum=0"`
	// Radius is the skybox dome radius in world units; must be finite and positive.
	Radius float32 `yaml:"radius" schema:"required,exclusiveMinimum=0"`
	// Center is the world-space ground anchor [x, y, z] on the virtual floor plane; zero defaults to [0, 0, 0].
	Center [3]float32 `yaml:"center,omitempty"`
}

// MarshalYAML omits Center when zero and writes a non-zero Center in compact flow style ([x, y, z]).
func (g GroundProjectionDoc) MarshalYAML() (any, error) {
	type groundProjectionDocYAML struct {
		Height float32     `yaml:"height"`
		Radius float32     `yaml:"radius"`
		Center *[3]float32 `yaml:"center,omitempty,flow"`
	}
	out := groundProjectionDocYAML{
		Height: g.Height,
		Radius: g.Radius,
	}
	if g.Center != ([3]float32{}) {
		c := g.Center
		out.Center = &c
	}
	return out, nil
}

// Clone returns a deep copy of g, or nil when g is nil.
func (g *GroundProjectionDoc) Clone() *GroundProjectionDoc {
	if g == nil {
		return nil
	}
	out := *g
	return &out
}

// SkyDoc configures the 3D scene sky and IBL source (EnvironmentDoc.Sky). Version 4.
type SkyDoc struct {
	// Kind selects SkyColor ("color"), SkyGradient ("gradient"), SkyHDR ("hdr"), SkyProcedural ("procedural"), SkyPhysical ("physical") or SkyStudio ("studio").
	Kind SkyKind `yaml:"kind" schema:"required,enum=color|gradient|hdr|procedural|physical|studio"`
	// Color is the CSS color of a SkyColor sky; empty defaults to "#141824". Refused on other sky kinds.
	Color string `yaml:"color,omitempty"`
	// Zenith is the upper-hemisphere CSS color of a SkyGradient sky; empty defaults to "#3d6194". Refused on other sky kinds.
	Zenith string `yaml:"zenith,omitempty"`
	// Horizon is the horizon-band CSS color of a SkyGradient or SkyProcedural sky; empty defaults to "#a8b8c7". Refused on other sky kinds.
	Horizon string `yaml:"horizon,omitempty"`
	// Ground is the lower-hemisphere CSS color of a SkyGradient or SkyProcedural sky; empty defaults to "#2b2b2e". Refused on other sky kinds.
	Ground string `yaml:"ground,omitempty"`
	// HDR is the slash-separated path from the project root to an equirectangular Radiance .hdr or .pic, or scanline OpenEXR .exr, panorama for a SkyHDR sky, such as "env/studio.hdr". Required for SkyHDR and refused on other sky kinds.
	HDR string `yaml:"hdr,omitempty"`
	// Top is the zenith CSS color of a SkyProcedural sky; empty defaults to "#3d6194". Accepted on SkyProcedural and SkyPhysical (the physical sky bake ignores it) and refused on other sky kinds.
	Top string `yaml:"top,omitempty"`
	// HorizonCurve shapes how a SkyProcedural sky blends from Horizon toward Top and Ground; must be finite and non-negative, and zero defaults to 0.15. Accepted on SkyProcedural and SkyPhysical (the physical sky bake ignores it).
	HorizonCurve float32 `yaml:"horizonCurve,omitempty" schema:"minimum=0"`
	// Rotation rotates gradient, HDR, procedural, physical and studio skies about fixed X, Y and Z axes in radians. The renderer composes them as Rz * Ry * Rx (matching an object's rotX, rotY and rotZ), and applies the inverse when sampling the source so the skybox and image-based lighting turn together (including the procedural and physical sun disks). Color skies are direction-invariant.
	Rotation [3]float32 `yaml:"rotation,omitempty"`
	// Update selects when the sky's radiance is recomputed: "automatic", "incremental" or "everyFrame"; empty leaves it to the renderer.
	Update string `yaml:"update,omitempty" schema:"enum=automatic|incremental|everyFrame"`
	// RadianceSize is the edge length in pixels of a SkyHDR, SkyProcedural, SkyPhysical or SkyStudio sky's visible radiance cubemap, in [16, 2048]. When zero, SkyHDR derives the size from one quarter of the panorama width (clamped to [16, 1024]), SkyProcedural uses 128, SkyPhysical uses 32, and SkyStudio uses 64.
	RadianceSize uint32 `yaml:"radianceSize,omitempty" schema:"maximum=2048"`
	// SunDiskScale scales the sun disk drawn in a SkyProcedural or SkyPhysical sky: 0 hides it, while 1 draws a 1.5 degree angular radius disk for SkyProcedural or the real ~0.53 degree disk for SkyPhysical, aligned to the first visible directional light at build time. Must be finite and non-negative.
	SunDiskScale float32 `yaml:"sunDiskScale,omitempty" schema:"minimum=0"`
	// Atmosphere sets the planet, the atmosphere and the observer's altitude of a SkyPhysical sky; nil keeps Earth's, seen from 1 m above the ground. Refused on other sky kinds.
	Atmosphere *SkyAtmosphereDoc `yaml:"atmosphere,omitempty"`
	// GroundProjection optionally projects lower-hemisphere skybox rays onto a virtual ground plane for parallax-consistent backdrop grounding; nil keeps an infinite skybox.
	GroundProjection *GroundProjectionDoc `yaml:"groundProjection,omitempty"`
}

// SkyAtmosphereDoc sets the planet, the atmosphere and the observer's altitude of a SkyPhysical sky (SkyDoc.Atmosphere). Lengths are in meters and coefficients per meter, and an omitted field keeps Earth's value. Version 4.
type SkyAtmosphereDoc struct {
	// PlanetRadius is the radius of the planet's ground; nil defaults to 6360000. Must be finite and positive.
	PlanetRadius *float32 `yaml:"planetRadius,omitempty" schema:"exclusiveMinimum=0"`
	// AtmosphereHeight is the thickness of the atmosphere above the ground, beyond which lies empty space; nil defaults to 60000. Must be finite and positive.
	AtmosphereHeight *float32 `yaml:"atmosphereHeight,omitempty" schema:"exclusiveMinimum=0"`
	// ObserverAltitude is the height above the ground the sky is seen from; nil defaults to 1. Must be finite and positive, and above AtmosphereHeight the sky shows the planet and the lit limb of its atmosphere against black space.
	ObserverAltitude *float32 `yaml:"observerAltitude,omitempty" schema:"exclusiveMinimum=0"`
	// RayleighScattering is the Rayleigh scattering coefficient at ground level for linear red, green and blue; nil defaults to Earth's [5.802e-6, 13.558e-6, 33.1e-6]. Each must be finite and non-negative.
	RayleighScattering *[3]float32 `yaml:"rayleighScattering,omitempty,flow"`
	// RayleighScaleHeight is the height over which the density of the Rayleigh-scattering gas falls by a factor of e; nil defaults to 8000. Must be finite and positive.
	RayleighScaleHeight *float32 `yaml:"rayleighScaleHeight,omitempty" schema:"exclusiveMinimum=0"`
	// MieScattering is the haze (Mie) scattering coefficient at ground level, the same for every channel; nil defaults to 21e-6. Must be finite and non-negative.
	MieScattering *float32 `yaml:"mieScattering,omitempty" schema:"minimum=0"`
	// MieScaleHeight is the height over which the haze density falls by a factor of e; nil defaults to 1200. Must be finite and positive.
	MieScaleHeight *float32 `yaml:"mieScaleHeight,omitempty" schema:"exclusiveMinimum=0"`
	// MieG is the haze's Henyey-Greenstein anisotropy, how strongly it scatters forward into a glow around the sun; nil defaults to 0.76, and 0 scatters evenly. Must be in (-1, 1).
	MieG *float32 `yaml:"mieG,omitempty" schema:"exclusiveMinimum=-1,exclusiveMaximum=1"`
	// OzoneAbsorption is the absorption coefficient for linear red, green and blue at the peak of an ozone layer centered at 5/12 of AtmosphereHeight and falling to zero AtmosphereHeight/4 above and below it; nil leaves the layer out. Earth's is about [0.65e-6, 1.881e-6, 0.085e-6]. Each must be finite and non-negative.
	OzoneAbsorption *[3]float32 `yaml:"ozoneAbsorption,omitempty,flow"`
}

// Clone returns a deep copy of a, or nil when a is nil.
func (a *SkyAtmosphereDoc) Clone() *SkyAtmosphereDoc {
	if a == nil {
		return nil
	}
	return &SkyAtmosphereDoc{
		PlanetRadius:        clonePtr(a.PlanetRadius),
		AtmosphereHeight:    clonePtr(a.AtmosphereHeight),
		ObserverAltitude:    clonePtr(a.ObserverAltitude),
		RayleighScattering:  clonePtr(a.RayleighScattering),
		RayleighScaleHeight: clonePtr(a.RayleighScaleHeight),
		MieScattering:       clonePtr(a.MieScattering),
		MieScaleHeight:      clonePtr(a.MieScaleHeight),
		MieG:                clonePtr(a.MieG),
		OzoneAbsorption:     clonePtr(a.OzoneAbsorption),
	}
}

// EffectiveColor returns s.Color, defaulting to "#141824" when empty.
func (s *SkyDoc) EffectiveColor() string {
	if s == nil || s.Color == "" {
		return "#141824"
	}
	return s.Color
}

// EffectiveZenith returns s.Zenith, defaulting to "#3d6194" when empty.
func (s *SkyDoc) EffectiveZenith() string {
	if s == nil || s.Zenith == "" {
		return "#3d6194"
	}
	return s.Zenith
}

// EffectiveHorizon returns s.Horizon, defaulting to "#a8b8c7" when empty (used by both SkyGradient and SkyProcedural).
func (s *SkyDoc) EffectiveHorizon() string {
	if s == nil || s.Horizon == "" {
		return "#a8b8c7"
	}
	return s.Horizon
}

// EffectiveGround returns s.Ground, defaulting to "#2b2b2e" when empty (used by both SkyGradient and SkyProcedural).
func (s *SkyDoc) EffectiveGround() string {
	if s == nil || s.Ground == "" {
		return "#2b2b2e"
	}
	return s.Ground
}

// EffectiveTop returns s.Top, defaulting to "#3d6194" when empty (used by SkyProcedural).
func (s *SkyDoc) EffectiveTop() string {
	if s == nil || s.Top == "" {
		return "#3d6194"
	}
	return s.Top
}

// EffectiveHorizonCurve returns s.HorizonCurve, defaulting to 0.15 when zero or nil.
func (s *SkyDoc) EffectiveHorizonCurve() float32 {
	if s == nil || s.HorizonCurve == 0 {
		return 0.15
	}
	return s.HorizonCurve
}

// Clone returns a deep copy of s, or nil when s is nil.
func (s *SkyDoc) Clone() *SkyDoc {
	if s == nil {
		return nil
	}
	out := *s
	out.Atmosphere = s.Atmosphere.Clone()
	out.GroundProjection = s.GroundProjection.Clone()
	return &out
}

// hdrExtensions are the Radiance HDR file extensions, compared without case.
var hdrExtensions = []string{".hdr", ".pic"}

// IsHDRPath reports whether p names a Radiance HDR image by its extension, .hdr or .pic in any case.
func IsHDRPath(p string) bool {
	return slices.Contains(hdrExtensions, strings.ToLower(path.Ext(p)))
}

// IsKTX2Path reports whether p names a KTX2 file by its extension, .ktx2 in any case.
func IsKTX2Path(p string) bool {
	return strings.EqualFold(path.Ext(p), ".ktx2")
}

// IsReflectionProbeCubemapPath reports whether p names a file ReflectionProbeDoc.Cubemap accepts by its extension, in any case: a Radiance .hdr or .pic image or a .ktx2 cubemap.
func IsReflectionProbeCubemapPath(p string) bool {
	return IsHDRPath(p) || IsKTX2Path(p)
}

// IsSkyHDRPath reports whether p names a panorama SkyDoc.HDR accepts by its extension, in any case: a Radiance .hdr or .pic image or an OpenEXR .exr image.
func IsSkyHDRPath(p string) bool {
	return IsHDRPath(p) || strings.EqualFold(path.Ext(p), ".exr")
}

// FogMode selects how 3D distance fog attenuates visibility (FogDoc.Mode).
type FogMode string

const (
	// FogOff disables distance fog (analytical height fog may still apply when HeightEnabled is true).
	FogOff FogMode = "off"
	// FogLinear ramps distance fog linearly from Start to End.
	FogLinear FogMode = "linear"
	// FogExp applies exponential distance fog using Density.
	FogExp FogMode = "exp"
	// FogExp2 applies exponential-squared distance fog using Density.
	FogExp2 FogMode = "exp2"
)

// FogDoc configures 3D distance and analytical exponential height fog (EnvironmentDoc.Fog). Version 4.
type FogDoc struct {
	// Mode selects FogOff ("off"), FogLinear ("linear"), FogExp ("exp") or FogExp2 ("exp2"); empty defaults to off.
	Mode FogMode `yaml:"mode,omitempty" schema:"enum=off|linear|exp|exp2"`
	// Color is the CSS color of the fog (sRGB, converted to linear light when shaded); empty defaults to "#8090a8".
	Color string `yaml:"color,omitempty"`
	// Start is the world distance where FogLinear fog begins; must be finite and non-negative.
	Start float32 `yaml:"start,omitempty" schema:"minimum=0"`
	// End is the world distance where FogLinear fog reaches full density; must be finite and greater than Start when Mode is FogLinear.
	End float32 `yaml:"end,omitempty" schema:"minimum=0"`
	// Density is the extinction density for FogExp and FogExp2; must be finite and non-negative.
	Density float32 `yaml:"density,omitempty" schema:"minimum=0"`
	// MaxOpacity caps the combined fog factor in (0, 1]; nil defaults to 1.
	MaxOpacity *float32 `yaml:"maxOpacity,omitempty" schema:"exclusiveMinimum=0,maximum=1"`
	// HeightEnabled enables analytical exponential height fog along the view ray.
	HeightEnabled bool `yaml:"heightEnabled,omitempty"`
	// HeightBase is the world Y reference height where height fog has full HeightDensity.
	HeightBase float32 `yaml:"heightBase,omitempty"`
	// HeightFalloff is the vertical exponential decay rate above HeightBase; must be finite and non-negative.
	HeightFalloff float32 `yaml:"heightFalloff,omitempty" schema:"minimum=0"`
	// HeightDensity is the base extinction density of height fog at HeightBase; must be finite and non-negative.
	HeightDensity float32 `yaml:"heightDensity,omitempty" schema:"minimum=0"`
}

// EffectiveMode returns f.Mode, defaulting to FogOff when empty.
func (f *FogDoc) EffectiveMode() FogMode {
	if f == nil || f.Mode == "" {
		return FogOff
	}
	return f.Mode
}

// EffectiveColor returns f.Color, defaulting to "#8090a8" when empty.
func (f *FogDoc) EffectiveColor() string {
	if f == nil || f.Color == "" {
		return "#8090a8"
	}
	return f.Color
}

// EffectiveMaxOpacity returns f.MaxOpacity, defaulting to 1 when nil.
func (f *FogDoc) EffectiveMaxOpacity() float32 {
	if f == nil || f.MaxOpacity == nil {
		return 1
	}
	return *f.MaxOpacity
}

// Clone returns a deep copy of f, or nil when f is nil.
func (f *FogDoc) Clone() *FogDoc {
	if f == nil {
		return nil
	}
	out := *f
	out.MaxOpacity = clonePtr(f.MaxOpacity)
	return &out
}

// TonemapMode selects the HDR-to-LDR tone mapping operator (EnvironmentDoc.Tonemapping).
type TonemapMode string

const (
	// TonemapNone clamps exposed linear radiance to [0, 1] without highlight roll-off.
	TonemapNone TonemapMode = "none"
	// TonemapReinhard applies per-channel Reinhard compression.
	TonemapReinhard TonemapMode = "reinhard"
	// TonemapACES applies the fitted ACES filmic curve.
	TonemapACES TonemapMode = "aces"
	// TonemapNeutral applies the Khronos PBR Neutral tone mapper.
	TonemapNeutral TonemapMode = "neutral"
	// TonemapAgX applies the AgX filmic tone mapper.
	TonemapAgX TonemapMode = "agx"
)

// ColorAdjustDoc configures linear-space white balance, post-tone-map brightness, contrast,
// 3-way lift/gamma/gain color balance, hue shift, saturation, and an optional LUT path
// (EnvironmentDoc.Adjustments).
type ColorAdjustDoc struct {
	// Brightness scales the image's brightness; must be finite and non-negative. 0 defaults to 1.
	Brightness float32 `yaml:"brightness,omitempty" schema:"minimum=0"`
	// Contrast scales the image's contrast; must be finite and non-negative. 0 defaults to 1.
	Contrast float32 `yaml:"contrast,omitempty" schema:"minimum=0"`
	// Saturation scales the image's color saturation; must be finite and non-negative. 0 defaults to 1.
	Saturation float32 `yaml:"saturation,omitempty" schema:"minimum=0"`
	// Temperature shifts linear-space white balance in [-1, 1] before tone mapping (0 = neutral D65, > 0 warmer, < 0 cooler).
	Temperature float32 `yaml:"temperature,omitempty" schema:"minimum=-1,maximum=1"`
	// Tint shifts linear-space white balance along the green-magenta axis in [-1, 1] before tone mapping (0 = neutral, > 0 magenta, < 0 green).
	Tint float32 `yaml:"tint,omitempty" schema:"minimum=-1,maximum=1"`
	// Lift adds a per-channel shadow offset in [-1, 1] during post-tone-map 3-way color balance ([0, 0, 0] = neutral).
	Lift [3]float32 `yaml:"lift,omitempty"`
	// Gamma adjusts per-channel midtones in [-1, 1] during post-tone-map 3-way color balance ([0, 0, 0] = neutral).
	Gamma [3]float32 `yaml:"gamma,omitempty"`
	// Gain adjusts per-channel highlight multiplier offset in [-1, 4] during post-tone-map 3-way color balance ([0, 0, 0] = neutral; multiplier is 1 + gain).
	Gain [3]float32 `yaml:"gain,omitempty"`
	// HueShift rotates display-space hue in degrees in [-180, 180] (0 = no shift).
	HueShift float32 `yaml:"hueShift,omitempty" schema:"minimum=-180,maximum=180"`
	// LUT is the slash-separated path from the project root to a color lookup table (.cube, .3dl, or 2D horizontal strip image); empty applies none.
	LUT string `yaml:"lut,omitempty"`
	// LUTStrength blends between the adjusted color (0) and the LUT output (1) in [0, 1]; nil defaults to 1 when LUT is set.
	LUTStrength *float32 `yaml:"lutStrength,omitempty" schema:"minimum=0,maximum=1"`
}

// MarshalYAML omits zero Lift, Gamma, and Gain arrays (yaml/v3's omitempty does not omit
// fixed-length arrays) and writes non-zero triples in compact flow style ([r, g, b]) so
// existing scene YAML without 3-way balance keeps byte-identical output.
func (c ColorAdjustDoc) MarshalYAML() (any, error) {
	type colorAdjustDocYAML struct {
		Brightness  float32     `yaml:"brightness,omitempty"`
		Contrast    float32     `yaml:"contrast,omitempty"`
		Saturation  float32     `yaml:"saturation,omitempty"`
		Temperature float32     `yaml:"temperature,omitempty"`
		Tint        float32     `yaml:"tint,omitempty"`
		Lift        *[3]float32 `yaml:"lift,omitempty,flow"`
		Gamma       *[3]float32 `yaml:"gamma,omitempty,flow"`
		Gain        *[3]float32 `yaml:"gain,omitempty,flow"`
		HueShift    float32     `yaml:"hueShift,omitempty"`
		LUT         string      `yaml:"lut,omitempty"`
		LUTStrength *float32    `yaml:"lutStrength,omitempty"`
	}
	out := colorAdjustDocYAML{
		Brightness:  c.Brightness,
		Contrast:    c.Contrast,
		Saturation:  c.Saturation,
		Temperature: c.Temperature,
		Tint:        c.Tint,
		HueShift:    c.HueShift,
		LUT:         c.LUT,
		LUTStrength: c.LUTStrength,
	}
	if c.Lift != ([3]float32{}) {
		v := c.Lift
		out.Lift = &v
	}
	if c.Gamma != ([3]float32{}) {
		v := c.Gamma
		out.Gamma = &v
	}
	if c.Gain != ([3]float32{}) {
		v := c.Gain
		out.Gain = &v
	}
	return out, nil
}

// EffectiveBrightness returns c.Brightness, defaulting to 1 when zero or nil.
func (c *ColorAdjustDoc) EffectiveBrightness() float32 {
	if c == nil || c.Brightness == 0 {
		return 1
	}
	return c.Brightness
}

// EffectiveContrast returns c.Contrast, defaulting to 1 when zero or nil.
func (c *ColorAdjustDoc) EffectiveContrast() float32 {
	if c == nil || c.Contrast == 0 {
		return 1
	}
	return c.Contrast
}

// EffectiveSaturation returns c.Saturation, defaulting to 1 when zero or nil.
func (c *ColorAdjustDoc) EffectiveSaturation() float32 {
	if c == nil || c.Saturation == 0 {
		return 1
	}
	return c.Saturation
}

// EffectiveLUTStrength returns c.LUTStrength when set, 1 when LUT is non-empty and LUTStrength is nil, and 0 otherwise.
func (c *ColorAdjustDoc) EffectiveLUTStrength() float32 {
	if c == nil || c.LUT == "" {
		return 0
	}
	if c.LUTStrength == nil {
		return 1
	}
	return *c.LUTStrength
}

// Clone returns a deep copy of c, or nil when c is nil.
func (c *ColorAdjustDoc) Clone() *ColorAdjustDoc {
	if c == nil {
		return nil
	}
	out := *c
	out.LUTStrength = clonePtr(c.LUTStrength)
	return &out
}

// AutoExposureDoc configures adapted exposure limits and response speed (EnvironmentDoc.AutoExposure).
type AutoExposureDoc struct {
	// Enabled turns automatic exposure on or off; nil defaults to true when AutoExposure is present.
	Enabled *bool `yaml:"enabled,omitempty"`
	// MinEV is the lowest exposure value the adaptation reaches; must be finite and at most MaxEV. When MinEV and MaxEV are both 0 (or omitted), the range defaults to [-4, 4].
	MinEV float32 `yaml:"minEV,omitempty"`
	// MaxEV is the highest exposure value the adaptation reaches; must be finite and at least MinEV. When MinEV and MaxEV are both 0 (or omitted), the range defaults to [-4, 4].
	MaxEV float32 `yaml:"maxEV,omitempty"`
	// Speed is how fast exposure adapts to a change in brightness; must be finite and non-negative. 0 defaults to 2.
	Speed float32 `yaml:"speed,omitempty" schema:"minimum=0"`
	// Scale multiplies the adapted exposure target; must be finite and non-negative. 0 defaults to 1.
	Scale float32 `yaml:"scale,omitempty" schema:"minimum=0"`
}

// EffectiveEnabled reports whether auto exposure is active (true when a is non-nil and Enabled is nil or true).
func (a *AutoExposureDoc) EffectiveEnabled() bool {
	if a == nil {
		return false
	}
	if a.Enabled == nil {
		return true
	}
	return *a.Enabled
}

// EffectiveEVRange returns a.MinEV and a.MaxEV, defaulting to [-4, 4] when a is nil or both are zero, since a [0, 0] range would pin exposure at 0 EV and never adapt.
func (a *AutoExposureDoc) EffectiveEVRange() (minEV, maxEV float32) {
	if a == nil || (a.MinEV == 0 && a.MaxEV == 0) {
		return -4, 4
	}
	return a.MinEV, a.MaxEV
}

// EffectiveSpeed returns a.Speed, defaulting to 2 when zero or nil.
func (a *AutoExposureDoc) EffectiveSpeed() float32 {
	if a == nil || a.Speed == 0 {
		return 2
	}
	return a.Speed
}

// EffectiveScale returns a.Scale, defaulting to 1 when zero or nil.
func (a *AutoExposureDoc) EffectiveScale() float32 {
	if a == nil || a.Scale == 0 {
		return 1
	}
	return a.Scale
}

// Clone returns a deep copy of a, or nil when a is nil.
func (a *AutoExposureDoc) Clone() *AutoExposureDoc {
	if a == nil {
		return nil
	}
	out := *a
	out.Enabled = clonePtr(a.Enabled)
	return &out
}

// SSRDoc configures screen-space reflection ray marching (EnvironmentDoc.SSR).
type SSRDoc struct {
	// Enabled turns screen-space reflections on or off; nil defaults to true when SSR is present.
	Enabled *bool `yaml:"enabled,omitempty"`
	// MaxSteps is the most ray-march steps per pixel; must be 0 or in [4, 128], and 0 leaves it to the renderer (default 32).
	MaxSteps int `yaml:"maxSteps,omitempty" schema:"minimum=0,maximum=128"`
	// FadeIn fades reflections in near the ray origin; must be finite and non-negative.
	FadeIn float32 `yaml:"fadeIn,omitempty" schema:"minimum=0"`
	// FadeOut fades reflections out toward the ray's end and screen edges; must be finite and non-negative.
	FadeOut float32 `yaml:"fadeOut,omitempty" schema:"minimum=0"`
	// DepthTolerance is how far behind a surface a ray may pass and still hit it; must be finite and non-negative.
	DepthTolerance float32 `yaml:"depthTolerance,omitempty" schema:"minimum=0"`
	// RoughnessCutoff is the maximum surface roughness in [0, 1] that receives SSR; nil defaults to 0.5.
	RoughnessCutoff *float32 `yaml:"roughnessCutoff,omitempty" schema:"minimum=0,maximum=1"`
}

// EffectiveEnabled reports whether SSR is active (true when s is non-nil and Enabled is nil or true).
func (s *SSRDoc) EffectiveEnabled() bool {
	if s == nil {
		return false
	}
	if s.Enabled == nil {
		return true
	}
	return *s.Enabled
}

// EffectiveMaxSteps returns s.MaxSteps, defaulting to 32 when zero or nil.
func (s *SSRDoc) EffectiveMaxSteps() int {
	if s == nil || s.MaxSteps == 0 {
		return 32
	}
	return s.MaxSteps
}

// EffectiveDepthTolerance returns s.DepthTolerance, defaulting to 0.15 when zero or nil.
func (s *SSRDoc) EffectiveDepthTolerance() float32 {
	if s == nil || s.DepthTolerance == 0 {
		return 0.15
	}
	return s.DepthTolerance
}

// EffectiveRoughnessCutoff returns s.RoughnessCutoff, defaulting to 0.5 when nil.
func (s *SSRDoc) EffectiveRoughnessCutoff() float32 {
	if s == nil || s.RoughnessCutoff == nil {
		return 0.5
	}
	return *s.RoughnessCutoff
}

// Clone returns a deep copy of s, or nil when s is nil.
func (s *SSRDoc) Clone() *SSRDoc {
	if s == nil {
		return nil
	}
	out := *s
	out.Enabled = clonePtr(s.Enabled)
	out.RoughnessCutoff = clonePtr(s.RoughnessCutoff)
	return &out
}

// ScreenEffectDoc configures one post-tone-map CPU screen effect in EnvironmentDoc.ScreenEffects.
type ScreenEffectDoc struct {
	// Effect names the built-in screen effect, currently "vignette".
	Effect string `yaml:"effect" schema:"required,enum=vignette"`
	// Uniforms contains the effect's lower-camel-case uniform values.
	Uniforms map[string]any `yaml:"uniforms,omitempty"`
}

// HemisphereDoc configures a two-color sky/ground ambient fill light (EnvironmentDoc.Hemisphere).
type HemisphereDoc struct {
	// SkyColor is the CSS color for surfaces facing +Up (sRGB converted to linear light when shaded, or color(srgb-linear r g b) for float32 linear precision); empty defaults to "#ffffff". Mutually exclusive with SkyColorLinear.
	SkyColor string `yaml:"skyColor,omitempty"`
	// SkyColorLinear is an optional full-precision linear RGB sky color [r, g, b], each channel finite and non-negative; mutually exclusive with SkyColor.
	SkyColorLinear *[3]float32 `yaml:"skyColorLinear,omitempty,flow"`
	// GroundColor is the CSS color for surfaces facing -Up (sRGB converted to linear light when shaded, or color(srgb-linear r g b) for float32 linear precision); empty defaults to "#2b2b2e". Mutually exclusive with GroundColorLinear.
	GroundColor string `yaml:"groundColor,omitempty"`
	// GroundColorLinear is an optional full-precision linear RGB ground color [r, g, b], each channel finite and non-negative; mutually exclusive with GroundColor.
	GroundColorLinear *[3]float32 `yaml:"groundColorLinear,omitempty,flow"`
	// Intensity scales the hemisphere fill light; nil defaults to 1 when the hemisphere block is present. Must be finite and non-negative.
	Intensity *float32 `yaml:"intensity,omitempty" schema:"minimum=0"`
	// Up is the hemisphere sky axis; zero defaults to [0, 1, 0]. All components must be finite.
	Up [3]float32 `yaml:"up,omitempty"`
}

// MarshalYAML omits Up when zero and writes a non-zero Up in compact flow style ([x, y, z]).
func (h HemisphereDoc) MarshalYAML() (any, error) {
	type hemisphereDocYAML struct {
		SkyColor          string      `yaml:"skyColor,omitempty"`
		SkyColorLinear    *[3]float32 `yaml:"skyColorLinear,omitempty,flow"`
		GroundColor       string      `yaml:"groundColor,omitempty"`
		GroundColorLinear *[3]float32 `yaml:"groundColorLinear,omitempty,flow"`
		Intensity         *float32    `yaml:"intensity,omitempty"`
		Up                *[3]float32 `yaml:"up,omitempty,flow"`
	}
	out := hemisphereDocYAML{
		SkyColor:          h.SkyColor,
		SkyColorLinear:    h.SkyColorLinear,
		GroundColor:       h.GroundColor,
		GroundColorLinear: h.GroundColorLinear,
		Intensity:         h.Intensity,
	}
	if h.Up != ([3]float32{}) {
		v := h.Up
		out.Up = &v
	}
	return out, nil
}

// EffectiveSkyColor returns h.SkyColor, defaulting to "#ffffff" when empty.
func (h *HemisphereDoc) EffectiveSkyColor() string {
	if h == nil || h.SkyColor == "" {
		return "#ffffff"
	}
	return h.SkyColor
}

// EffectiveGroundColor returns h.GroundColor, defaulting to "#2b2b2e" when empty.
func (h *HemisphereDoc) EffectiveGroundColor() string {
	if h == nil || h.GroundColor == "" {
		return "#2b2b2e"
	}
	return h.GroundColor
}

// EffectiveIntensity returns h.Intensity, defaulting to 1 when nil on a non-nil doc and 0 when h is nil.
func (h *HemisphereDoc) EffectiveIntensity() float32 {
	if h == nil {
		return 0
	}
	if h.Intensity == nil {
		return 1
	}
	return *h.Intensity
}

// EffectiveUp returns h.Up, defaulting to [0, 1, 0] when h is nil or h.Up is zero.
func (h *HemisphereDoc) EffectiveUp() [3]float32 {
	if h == nil || h.Up == ([3]float32{}) {
		return [3]float32{0, 1, 0}
	}
	return h.Up
}

// Clone returns a deep copy of h, or nil when h is nil.
func (h *HemisphereDoc) Clone() *HemisphereDoc {
	if h == nil {
		return nil
	}
	out := *h
	out.SkyColorLinear = clonePtr(h.SkyColorLinear)
	out.GroundColorLinear = clonePtr(h.GroundColorLinear)
	out.Intensity = clonePtr(h.Intensity)
	return &out
}

// EnvironmentDoc configures a 3D scene's sky, ambient fill, image-based lighting, fog, tone mapping and exposure (SceneDoc.Environment). Version 4.
type EnvironmentDoc struct {
	// Sky configures the background sky and IBL environment map; nil leaves the scene without a skybox.
	Sky *SkyDoc `yaml:"sky,omitempty"`
	// AmbientColor is the CSS color of the uniform ambient fill light (sRGB, converted to linear light); empty defaults to "#ffffff".
	AmbientColor string `yaml:"ambientColor,omitempty"`
	// AmbientIntensity scales the uniform ambient fill light; nil defaults to 0.25. Must be finite and non-negative.
	AmbientIntensity *float32 `yaml:"ambientIntensity,omitempty" schema:"minimum=0"`
	// Hemisphere optionally adds a two-color sky/ground ambient fill light; nil leaves hemisphere fill disabled.
	Hemisphere *HemisphereDoc `yaml:"hemisphere,omitempty"`
	// IBLIntensity scales diffuse spherical-harmonic and specular prefiltered image-based lighting derived from Sky; nil defaults to 1 for SkyHDR, SkyPhysical and SkyStudio and 0 otherwise. Must be finite and non-negative.
	IBLIntensity *float32 `yaml:"iblIntensity,omitempty" schema:"minimum=0"`
	// BackgroundBlurriness blurs the rendered skybox backdrop in [0, 1] by sampling higher cubemap mip levels without affecting IBL lighting; 0 keeps mip 0 sharp.
	BackgroundBlurriness float32 `yaml:"backgroundBlurriness,omitempty" schema:"minimum=0,maximum=1"`
	// BackgroundIntensity scales the rendered skybox backdrop radiance independently of IBL lighting and scene exposure; nil defaults to 1. Must be finite and non-negative.
	BackgroundIntensity *float32 `yaml:"backgroundIntensity,omitempty" schema:"minimum=0"`
	// Fog configures 3D distance and analytical height fog; nil leaves fog disabled.
	Fog *FogDoc `yaml:"fog,omitempty"`
	// Tonemapping selects TonemapNone ("none"), TonemapReinhard ("reinhard"), TonemapACES ("aces"), TonemapNeutral ("neutral") or TonemapAgX ("agx"); empty defaults to none.
	Tonemapping TonemapMode `yaml:"tonemapping,omitempty" schema:"enum=none|reinhard|aces|neutral|agx"`
	// Exposure is the linear exposure multiplier applied before tone mapping; nil defaults to 1. Must be finite and non-negative.
	Exposure *float32 `yaml:"exposure,omitempty" schema:"minimum=0"`
	// Adjustments optionally applies brightness, contrast, saturation and a color lookup table; nil leaves color unadjusted.
	Adjustments *ColorAdjustDoc `yaml:"adjustments,omitempty"`
	// AutoExposure optionally adapts exposure to the scene's brightness; nil keeps Exposure fixed.
	AutoExposure *AutoExposureDoc `yaml:"autoExposure,omitempty"`
	// SSR optionally enables screen-space reflections; nil leaves them disabled.
	SSR *SSRDoc `yaml:"ssr,omitempty"`
	// Glow optionally enables bloom on bright pixels; nil leaves it disabled.
	Glow *GlowDoc `yaml:"glow,omitempty"`
	// SSAO optionally enables screen-space ambient occlusion; nil leaves it disabled.
	SSAO *SSAODoc `yaml:"ssao,omitempty"`
	// Antialiasing selects "none", "fxaa", "msaa2x", "msaa4x", "smaa" or "taa"; empty leaves the renderer default.
	Antialiasing string `yaml:"antialiasing,omitempty" schema:"enum=none|fxaa|msaa2x|msaa4x|smaa|taa"`
	// Lens optionally configures radial lens distortion, chromatic aberration, vignette and seeded film grain; nil leaves them disabled.
	Lens *LensDoc `yaml:"lens,omitempty"`
	// ScreenEffects applies ordered post-tone-map effects to rendered frames.
	ScreenEffects []ScreenEffectDoc `yaml:"screenEffects,omitempty"`
}

// LensDistortionDoc configures radial Brown-Conrady lens distortion (LensDoc.Distortion).
type LensDistortionDoc struct {
	// K1 is the quadratic radial distortion coefficient (positive for barrel, negative for pincushion); must be finite.
	K1 float32 `yaml:"k1,omitempty"`
	// K2 is the quartic radial distortion coefficient (positive for barrel, negative for pincushion); must be finite.
	K2 float32 `yaml:"k2,omitempty"`
	// Scale zooms the sampled image so an author can hide edges pulled in by barrel distortion (above 1 zooms in, below 1 zooms out); nil defaults to 1. Must be in [1/16, 16], the range postfx.LensDistortionEffect clamps to.
	Scale *float32 `yaml:"scale,omitempty" schema:"minimum=0.0625,maximum=16"`
}

// EffectiveScale returns d.Scale, defaulting to 1 when nil.
func (d *LensDistortionDoc) EffectiveScale() float32 {
	if d == nil || d.Scale == nil {
		return 1
	}
	return *d.Scale
}

// Clone returns a deep copy of d, or nil when d is nil.
func (d *LensDistortionDoc) Clone() *LensDistortionDoc {
	if d == nil {
		return nil
	}
	out := *d
	out.Scale = clonePtr(d.Scale)
	return &out
}

// LensVignetteDoc configures radial edge darkening toward a color (LensDoc.Vignette).
type LensVignetteDoc struct {
	// Strength is how far the corners turn toward Color, in [0, 1]; must be finite. 0 leaves the vignette inactive.
	Strength float32 `yaml:"strength,omitempty" schema:"minimum=0,maximum=1"`
	// Radius is the normalized distance from the frame center (0) to the corners (1) where the edges start to turn; nil defaults to 0.5. Must be finite and non-negative.
	Radius *float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Softness is the normalized distance over which the edges ease all the way to Color; nil defaults to 0.5, and 0 draws a hard edge. Must be finite and non-negative.
	Softness *float32 `yaml:"softness,omitempty" schema:"minimum=0"`
	// Color is the CSS color the corners turn toward; empty defaults to "#000000".
	Color string `yaml:"color,omitempty"`
}

// EffectiveRadius returns v.Radius, defaulting to 0.5 when nil.
func (v *LensVignetteDoc) EffectiveRadius() float32 {
	if v == nil || v.Radius == nil {
		return 0.5
	}
	return *v.Radius
}

// EffectiveSoftness returns v.Softness, defaulting to 0.5 when nil.
func (v *LensVignetteDoc) EffectiveSoftness() float32 {
	if v == nil || v.Softness == nil {
		return 0.5
	}
	return *v.Softness
}

// EffectiveColor returns v.Color, defaulting to "#000000" when empty.
func (v *LensVignetteDoc) EffectiveColor() string {
	if v == nil || v.Color == "" {
		return "#000000"
	}
	return v.Color
}

// Clone returns a deep copy of v, or nil when v is nil.
func (v *LensVignetteDoc) Clone() *LensVignetteDoc {
	if v == nil {
		return nil
	}
	out := *v
	out.Radius = clonePtr(v.Radius)
	out.Softness = clonePtr(v.Softness)
	return &out
}

// MaxFilmGrainSeed is the largest FilmGrainDoc.Seed, 2^24 - 1: the largest integer a float32 uniform holds exactly, and the last seed postfx.FilmGrainEffect hashes rather than resetting to 0.
const MaxFilmGrainSeed = 1<<24 - 1

// Lens distortion Scale bounds, matching the range postfx.LensDistortionEffect clamps Scale to.
const (
	MinLensDistortionScale = 1.0 / 16
	MaxLensDistortionScale = 16
)

// FilmGrainDoc configures deterministic, zero-mean luminance film grain (LensDoc.Grain).
type FilmGrainDoc struct {
	// Strength scales the noise amplitude added to unpremultiplied RGB, in [0, 1]; must be finite. 0 disables grain.
	Strength float32 `yaml:"strength,omitempty" schema:"minimum=0,maximum=1"`
	// Size is the grain cell size in frame pixels; nil defaults to 1. Must be finite and positive.
	Size *float32 `yaml:"size,omitempty" schema:"exclusiveMinimum=0"`
	// Seed selects the deterministic noise pattern; must be in [0, 16777215] (MaxFilmGrainSeed, 2^24 - 1). postfx.FilmGrainEffect carries the seed as a float32 uniform and treats 2^24 and above as 0, so a larger seed would silently draw seed 0's pattern.
	Seed int `yaml:"seed,omitempty" schema:"minimum=0,maximum=16777215"`
}

// EffectiveSize returns g.Size, defaulting to 1 when nil.
func (g *FilmGrainDoc) EffectiveSize() float32 {
	if g == nil || g.Size == nil {
		return 1
	}
	return *g.Size
}

// Clone returns a deep copy of g, or nil when g is nil.
func (g *FilmGrainDoc) Clone() *FilmGrainDoc {
	if g == nil {
		return nil
	}
	out := *g
	out.Size = clonePtr(g.Size)
	return &out
}

// LensDoc configures camera lens and film-response post-processing passes (EnvironmentDoc.Lens).
type LensDoc struct {
	// Distortion configures radial Brown-Conrady lens distortion; nil leaves distortion disabled.
	Distortion *LensDistortionDoc `yaml:"distortion,omitempty"`
	// ChromaticAberration is the radial RGB channel offset as a fraction of the frame's half-diagonal at the corners; must be finite. 0 disables the pass.
	ChromaticAberration float32 `yaml:"chromaticAberration,omitempty"`
	// Vignette configures edge darkening toward a color; nil leaves vignette disabled.
	Vignette *LensVignetteDoc `yaml:"vignette,omitempty"`
	// Grain configures seeded, zero-mean luminance film grain; nil leaves grain disabled.
	Grain *FilmGrainDoc `yaml:"grain,omitempty"`
}

// Clone returns a deep copy of l, or nil when l is nil.
func (l *LensDoc) Clone() *LensDoc {
	if l == nil {
		return nil
	}
	out := *l
	out.Distortion = l.Distortion.Clone()
	out.Vignette = l.Vignette.Clone()
	out.Grain = l.Grain.Clone()
	return &out
}

// EffectiveAmbientColor returns e.AmbientColor, defaulting to "#ffffff" when empty.
func (e *EnvironmentDoc) EffectiveAmbientColor() string {
	if e == nil || e.AmbientColor == "" {
		return "#ffffff"
	}
	return e.AmbientColor
}

// EffectiveAmbientIntensity returns e.AmbientIntensity, defaulting to 0.25 when nil.
func (e *EnvironmentDoc) EffectiveAmbientIntensity() float32 {
	if e == nil || e.AmbientIntensity == nil {
		return 0.25
	}
	return *e.AmbientIntensity
}

// EffectiveIBLIntensity returns e.IBLIntensity when set, 1 when Sky is SkyHDR, SkyPhysical or SkyStudio, and 0 otherwise.
func (e *EnvironmentDoc) EffectiveIBLIntensity() float32 {
	if e == nil {
		return 0
	}
	if e.IBLIntensity != nil {
		return *e.IBLIntensity
	}
	if e.Sky != nil && (e.Sky.Kind == SkyHDR || e.Sky.Kind == SkyPhysical || e.Sky.Kind == SkyStudio) {
		return 1
	}
	return 0
}

// EffectiveBackgroundIntensity returns e.BackgroundIntensity, defaulting to 1 when nil.
func (e *EnvironmentDoc) EffectiveBackgroundIntensity() float32 {
	if e == nil || e.BackgroundIntensity == nil {
		return 1
	}
	return *e.BackgroundIntensity
}

// EffectiveTonemapping returns e.Tonemapping, defaulting to TonemapNone when empty.
func (e *EnvironmentDoc) EffectiveTonemapping() TonemapMode {
	if e == nil || e.Tonemapping == "" {
		return TonemapNone
	}
	return e.Tonemapping
}

// EffectiveExposure returns e.Exposure, defaulting to 1 when nil.
func (e *EnvironmentDoc) EffectiveExposure() float32 {
	if e == nil || e.Exposure == nil {
		return 1
	}
	return *e.Exposure
}

// Clone returns a deep copy of e, or nil when e is nil.
func (e *EnvironmentDoc) Clone() *EnvironmentDoc {
	if e == nil {
		return nil
	}
	out := *e
	out.Sky = e.Sky.Clone()
	out.AmbientIntensity = clonePtr(e.AmbientIntensity)
	out.Hemisphere = e.Hemisphere.Clone()
	out.IBLIntensity = clonePtr(e.IBLIntensity)
	out.BackgroundIntensity = clonePtr(e.BackgroundIntensity)
	out.Fog = e.Fog.Clone()
	out.Exposure = clonePtr(e.Exposure)
	out.Adjustments = e.Adjustments.Clone()
	out.AutoExposure = e.AutoExposure.Clone()
	out.SSR = e.SSR.Clone()
	out.Glow = e.Glow.Clone()
	if e.SSAO != nil {
		ssao := *e.SSAO
		out.SSAO = &ssao
	}
	out.Lens = e.Lens.Clone()
	out.ScreenEffects = cloneScreenEffects(e.ScreenEffects)
	return &out
}

func cloneScreenEffects(src []ScreenEffectDoc) []ScreenEffectDoc {
	if src == nil {
		return nil
	}
	out := make([]ScreenEffectDoc, len(src))
	for i, effect := range src {
		out[i] = ScreenEffectDoc{
			Effect:   effect.Effect,
			Uniforms: cloneAnyMap(effect.Uniforms),
		}
	}
	return out
}

func finiteAny(v any) bool {
	switch n := v.(type) {
	case float32:
		return isFinite(n)
	case float64:
		return !math.IsNaN(n) && !math.IsInf(n, 0)
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	default:
		return false
	}
}

// validateEnvironment checks doc.Environment at path ["environment"].
func validateEnvironment(version int, env *EnvironmentDoc) error {
	if env == nil {
		return nil
	}
	ep := []string{"environment"}
	if version < 4 {
		return fieldErr(ep, "sceneformat: environment needs version 4, not %d", version)
	}
	if env.Sky != nil {
		if err := validateSky(at(ep, "sky"), env.Sky); err != nil {
			return err
		}
	}
	if env.AmbientColor != "" {
		if _, err := csscolor.Parse(env.AmbientColor); err != nil {
			return fieldErr(at(ep, "ambientColor"), "sceneformat: environment ambientColor %q: %w", env.AmbientColor, err)
		}
	}
	if env.AmbientIntensity != nil && (!isFinite(*env.AmbientIntensity) || *env.AmbientIntensity < 0) {
		return fieldErr(at(ep, "ambientIntensity"), "sceneformat: environment ambientIntensity %v must be finite and non-negative", *env.AmbientIntensity)
	}
	if env.Hemisphere != nil {
		hp := at(ep, "hemisphere")
		if env.Hemisphere.SkyColor != "" && env.Hemisphere.SkyColorLinear != nil {
			return fieldErr(at(hp, "skyColorLinear"), "sceneformat: environment hemisphere cannot set both skyColor and skyColorLinear")
		}
		if env.Hemisphere.SkyColor != "" {
			if _, err := csscolor.ParseLinearRGB(env.Hemisphere.SkyColor); err != nil {
				return fieldErr(at(hp, "skyColor"), "sceneformat: environment hemisphere skyColor %q: %w", env.Hemisphere.SkyColor, err)
			}
		}
		if env.Hemisphere.SkyColorLinear != nil {
			for i, v := range env.Hemisphere.SkyColorLinear {
				if !isFinite(v) || v < 0 {
					return fieldErr(at(hp, "skyColorLinear", strconv.Itoa(i)), "sceneformat: environment hemisphere skyColorLinear[%d] %v must be finite and non-negative", i, v)
				}
			}
		}
		if env.Hemisphere.GroundColor != "" && env.Hemisphere.GroundColorLinear != nil {
			return fieldErr(at(hp, "groundColorLinear"), "sceneformat: environment hemisphere cannot set both groundColor and groundColorLinear")
		}
		if env.Hemisphere.GroundColor != "" {
			if _, err := csscolor.ParseLinearRGB(env.Hemisphere.GroundColor); err != nil {
				return fieldErr(at(hp, "groundColor"), "sceneformat: environment hemisphere groundColor %q: %w", env.Hemisphere.GroundColor, err)
			}
		}
		if env.Hemisphere.GroundColorLinear != nil {
			for i, v := range env.Hemisphere.GroundColorLinear {
				if !isFinite(v) || v < 0 {
					return fieldErr(at(hp, "groundColorLinear", strconv.Itoa(i)), "sceneformat: environment hemisphere groundColorLinear[%d] %v must be finite and non-negative", i, v)
				}
			}
		}
		if env.Hemisphere.Intensity != nil && (!isFinite(*env.Hemisphere.Intensity) || *env.Hemisphere.Intensity < 0) {
			return fieldErr(at(hp, "intensity"), "sceneformat: environment hemisphere intensity %v must be finite and non-negative", *env.Hemisphere.Intensity)
		}
		for i, v := range env.Hemisphere.Up {
			if !isFinite(v) {
				return fieldErr(at(hp, "up", strconv.Itoa(i)), "sceneformat: environment hemisphere up[%d] must be finite", i)
			}
		}
	}
	if env.IBLIntensity != nil && (!isFinite(*env.IBLIntensity) || *env.IBLIntensity < 0) {
		return fieldErr(at(ep, "iblIntensity"), "sceneformat: environment iblIntensity %v must be finite and non-negative", *env.IBLIntensity)
	}
	if !isFinite(env.BackgroundBlurriness) || env.BackgroundBlurriness < 0 || env.BackgroundBlurriness > 1 {
		return fieldErr(at(ep, "backgroundBlurriness"), "sceneformat: environment backgroundBlurriness %v must be finite and in [0, 1]", env.BackgroundBlurriness)
	}
	if env.BackgroundIntensity != nil && (!isFinite(*env.BackgroundIntensity) || *env.BackgroundIntensity < 0) {
		return fieldErr(at(ep, "backgroundIntensity"), "sceneformat: environment backgroundIntensity %v must be finite and non-negative", *env.BackgroundIntensity)
	}
	if env.Fog != nil {
		if err := validateFog(at(ep, "fog"), env.Fog); err != nil {
			return err
		}
	}
	for i, effect := range env.ScreenEffects {
		sep := at(ep, "screenEffects", strconv.Itoa(i))
		if effect.Effect != "vignette" {
			return fieldErr(at(sep, "effect"), "sceneformat: environment screen effect %q is invalid (want vignette)", effect.Effect)
		}
		for _, name := range slices.Sorted(maps.Keys(effect.Uniforms)) {
			value := effect.Uniforms[name]
			up := at(sep, "uniforms", name)
			switch name {
			case "strength", "radius", "softness":
				if !finiteAny(value) {
					return fieldErr(up, "sceneformat: screen effect uniform %s must be a finite number", name)
				}
			case "color":
				color, ok := value.(string)
				if !ok {
					return fieldErr(up, "sceneformat: screen effect color must be a CSS color string")
				}
				if _, err := csscolor.Parse(color); err != nil {
					return fieldErr(up, "sceneformat: screen effect color %q: %w", color, err)
				}
			default:
				return fieldErr(up, "sceneformat: unknown vignette uniform %q", name)
			}
		}
	}
	switch env.Tonemapping {
	case "", TonemapNone, TonemapReinhard, TonemapACES, TonemapNeutral, TonemapAgX:
	default:
		return fieldErr(at(ep, "tonemapping"), "sceneformat: environment tonemapping %q is invalid (want none, reinhard, aces, neutral or agx)", env.Tonemapping)
	}
	if env.Exposure != nil && (!isFinite(*env.Exposure) || *env.Exposure < 0) {
		return fieldErr(at(ep, "exposure"), "sceneformat: environment exposure %v must be finite and non-negative", *env.Exposure)
	}
	if env.Adjustments != nil {
		for _, nv := range []namedFloat{{"brightness", env.Adjustments.Brightness}, {"contrast", env.Adjustments.Contrast}, {"saturation", env.Adjustments.Saturation}} {
			name, value := nv.name, nv.value
			if !isFinite(value) || value < 0 {
				return fieldErr(at(ep, "adjustments", name), "sceneformat: environment adjustment %s %v must be finite and non-negative", name, value)
			}
		}
		for _, nv := range []namedFloat{{"temperature", env.Adjustments.Temperature}, {"tint", env.Adjustments.Tint}} {
			name, value := nv.name, nv.value
			if !isFinite(value) || value < -1 || value > 1 {
				return fieldErr(at(ep, "adjustments", name), "sceneformat: environment adjustment %s %v must be finite and in [-1, 1]", name, value)
			}
		}
		for i, v := range env.Adjustments.Lift {
			if !isFinite(v) || v < -1 || v > 1 {
				return fieldErr(at(ep, "adjustments", "lift", strconv.Itoa(i)), "sceneformat: environment adjustment lift[%d] %v must be finite and in [-1, 1]", i, v)
			}
		}
		for i, v := range env.Adjustments.Gamma {
			if !isFinite(v) || v < -1 || v > 1 {
				return fieldErr(at(ep, "adjustments", "gamma", strconv.Itoa(i)), "sceneformat: environment adjustment gamma[%d] %v must be finite and in [-1, 1]", i, v)
			}
		}
		for i, v := range env.Adjustments.Gain {
			if !isFinite(v) || v < -1 || v > 4 {
				return fieldErr(at(ep, "adjustments", "gain", strconv.Itoa(i)), "sceneformat: environment adjustment gain[%d] %v must be finite and in [-1, 4]", i, v)
			}
		}
		if !isFinite(env.Adjustments.HueShift) || env.Adjustments.HueShift < -180 || env.Adjustments.HueShift > 180 {
			return fieldErr(at(ep, "adjustments", "hueShift"), "sceneformat: environment adjustment hueShift %v must be finite and in [-180, 180]", env.Adjustments.HueShift)
		}
		if env.Adjustments.LUT != "" && !validFilePath(env.Adjustments.LUT) {
			return fieldErr(at(ep, "adjustments", "lut"), "sceneformat: environment adjustment lut %q must be a slash-separated project-relative path", env.Adjustments.LUT)
		}
		if env.Adjustments.LUTStrength != nil && (!isFinite(*env.Adjustments.LUTStrength) || *env.Adjustments.LUTStrength < 0 || *env.Adjustments.LUTStrength > 1) {
			return fieldErr(at(ep, "adjustments", "lutStrength"), "sceneformat: environment adjustment lutStrength %v must be finite and in [0, 1]", *env.Adjustments.LUTStrength)
		}
	}
	if env.AutoExposure != nil {
		for _, nv := range []namedFloat{{"minEV", env.AutoExposure.MinEV}, {"maxEV", env.AutoExposure.MaxEV}} {
			name, value := nv.name, nv.value
			if !isFinite(value) {
				return fieldErr(at(ep, "autoExposure", name), "sceneformat: environment auto exposure %s %v must be finite", name, value)
			}
		}
		for _, nv := range []namedFloat{{"speed", env.AutoExposure.Speed}, {"scale", env.AutoExposure.Scale}} {
			name, value := nv.name, nv.value
			if !isFinite(value) || value < 0 {
				return fieldErr(at(ep, "autoExposure", name), "sceneformat: environment auto exposure %s %v must be finite and non-negative", name, value)
			}
		}
		if env.AutoExposure.MinEV > env.AutoExposure.MaxEV {
			return fieldErr(at(ep, "autoExposure", "maxEV"), "sceneformat: environment auto exposure maxEV %v must be >= minEV %v", env.AutoExposure.MaxEV, env.AutoExposure.MinEV)
		}
	}
	if env.SSR != nil {
		if env.SSR.MaxSteps != 0 && (env.SSR.MaxSteps < 4 || env.SSR.MaxSteps > 128) {
			return fieldErr(at(ep, "ssr", "maxSteps"), "sceneformat: environment SSR maxSteps %d must be 0 or in [4, 128]", env.SSR.MaxSteps)
		}
		for _, nv := range []namedFloat{{"fadeIn", env.SSR.FadeIn}, {"fadeOut", env.SSR.FadeOut}, {"depthTolerance", env.SSR.DepthTolerance}} {
			name, value := nv.name, nv.value
			if !isFinite(value) || value < 0 {
				return fieldErr(at(ep, "ssr", name), "sceneformat: environment SSR %s %v must be finite and non-negative", name, value)
			}
		}
		if env.SSR.RoughnessCutoff != nil && (!isFinite(*env.SSR.RoughnessCutoff) || *env.SSR.RoughnessCutoff < 0 || *env.SSR.RoughnessCutoff > 1) {
			return fieldErr(at(ep, "ssr", "roughnessCutoff"), "sceneformat: environment SSR roughnessCutoff %v must be finite and in [0, 1]", *env.SSR.RoughnessCutoff)
		}
	}

	if env.Glow != nil {
		if env.Glow.Intensity != nil && (!isFinite(*env.Glow.Intensity) || *env.Glow.Intensity < 0) {
			return fieldErr(at(ep, "glow", "intensity"), "sceneformat: glow intensity %v must be finite and non-negative", *env.Glow.Intensity)
		}
		if env.Glow.Threshold != nil && (!isFinite(*env.Glow.Threshold) || *env.Glow.Threshold < 0) {
			return fieldErr(at(ep, "glow", "threshold"), "sceneformat: glow threshold %v must be finite and non-negative", *env.Glow.Threshold)
		}
		if env.Glow.SoftKnee != nil && (!isFinite(*env.Glow.SoftKnee) || *env.Glow.SoftKnee < 0 || *env.Glow.SoftKnee > 1) {
			return fieldErr(at(ep, "glow", "softKnee"), "sceneformat: glow softKnee %v must be finite and in [0, 1]", *env.Glow.SoftKnee)
		}
		if env.Glow.Radius < 0 {
			return fieldErr(at(ep, "glow", "radius"), "sceneformat: glow radius must be non-negative")
		}
	}
	if env.SSAO != nil {
		if !isFinite(env.SSAO.Radius) || env.SSAO.Radius < 0 {
			return fieldErr(at(ep, "ssao", "radius"), "sceneformat: ssao radius %v must be finite and non-negative", env.SSAO.Radius)
		}
		if !isFinite(env.SSAO.Intensity) || env.SSAO.Intensity < 0 || env.SSAO.Intensity > 4 {
			return fieldErr(at(ep, "ssao", "intensity"), "sceneformat: ssao intensity %v must be finite and in [0, 4]", env.SSAO.Intensity)
		}
		if env.SSAO.Samples != 0 && (env.SSAO.Samples < 4 || env.SSAO.Samples > 16) {
			return fieldErr(at(ep, "ssao", "samples"), "sceneformat: ssao samples %d must be 0 or in [4, 16]", env.SSAO.Samples)
		}
	}
	if env.Antialiasing != "" && !slices.Contains([]string{"none", "fxaa", "msaa2x", "msaa4x", "smaa", "taa"}, env.Antialiasing) {
		return fieldErr(at(ep, "antialiasing"), "sceneformat: unknown antialiasing mode %q (want none, fxaa, msaa2x, msaa4x, smaa or taa)", env.Antialiasing)
	}
	if env.Lens != nil {
		if err := validateLens(at(ep, "lens"), env.Lens); err != nil {
			return err
		}
	}
	return nil
}

func validateLens(lp []string, lens *LensDoc) error {
	if lens.Distortion != nil {
		dp := at(lp, "distortion")
		for _, nv := range []namedFloat{{"k1", lens.Distortion.K1}, {"k2", lens.Distortion.K2}} {
			if !isFinite(nv.value) {
				return fieldErr(at(dp, nv.name), "sceneformat: environment lens distortion %s %v must be finite", nv.name, nv.value)
			}
		}
		if sc := lens.Distortion.Scale; sc != nil && !(*sc >= MinLensDistortionScale && *sc <= MaxLensDistortionScale) {
			return fieldErr(at(dp, "scale"), "sceneformat: environment lens distortion scale %v must be in [%v, %v]", *sc, MinLensDistortionScale, MaxLensDistortionScale)
		}
	}
	if !isFinite(lens.ChromaticAberration) {
		return fieldErr(at(lp, "chromaticAberration"), "sceneformat: environment lens chromaticAberration %v must be finite", lens.ChromaticAberration)
	}
	if lens.Vignette != nil {
		vp := at(lp, "vignette")
		if !isFinite(lens.Vignette.Strength) || lens.Vignette.Strength < 0 || lens.Vignette.Strength > 1 {
			return fieldErr(at(vp, "strength"), "sceneformat: environment lens vignette strength %v must be finite and in [0, 1]", lens.Vignette.Strength)
		}
		if lens.Vignette.Radius != nil && (!isFinite(*lens.Vignette.Radius) || *lens.Vignette.Radius < 0) {
			return fieldErr(at(vp, "radius"), "sceneformat: environment lens vignette radius %v must be finite and non-negative", *lens.Vignette.Radius)
		}
		if lens.Vignette.Softness != nil && (!isFinite(*lens.Vignette.Softness) || *lens.Vignette.Softness < 0) {
			return fieldErr(at(vp, "softness"), "sceneformat: environment lens vignette softness %v must be finite and non-negative", *lens.Vignette.Softness)
		}
		if lens.Vignette.Color != "" {
			if _, err := csscolor.Parse(lens.Vignette.Color); err != nil {
				return fieldErr(at(vp, "color"), "sceneformat: environment lens vignette color %q: %w", lens.Vignette.Color, err)
			}
		}
	}
	if lens.Grain != nil {
		gp := at(lp, "grain")
		if !isFinite(lens.Grain.Strength) || lens.Grain.Strength < 0 || lens.Grain.Strength > 1 {
			return fieldErr(at(gp, "strength"), "sceneformat: environment lens grain strength %v must be finite and in [0, 1]", lens.Grain.Strength)
		}
		if lens.Grain.Size != nil && (!isFinite(*lens.Grain.Size) || *lens.Grain.Size <= 0) {
			return fieldErr(at(gp, "size"), "sceneformat: environment lens grain size %v must be finite and positive", *lens.Grain.Size)
		}
		if lens.Grain.Seed < 0 || lens.Grain.Seed > MaxFilmGrainSeed {
			return fieldErr(at(gp, "seed"), "sceneformat: environment lens grain seed %d must be in [0, %d]", lens.Grain.Seed, MaxFilmGrainSeed)
		}
	}
	return nil
}

func validateSky(p []string, s *SkyDoc) error {
	switch s.Kind {
	case SkyColor, SkyGradient, SkyHDR, SkyProcedural, SkyPhysical, SkyStudio:
	default:
		return fieldErr(at(p, "kind"), "sceneformat: environment sky kind %q is invalid (want color, gradient, hdr, procedural, physical or studio)", s.Kind)
	}
	if s.Color != "" {
		if s.Kind != SkyColor {
			return fieldErr(at(p, "color"), "sceneformat: environment sky color is only valid for kind %q, not %q", SkyColor, s.Kind)
		}
		if _, err := csscolor.Parse(s.Color); err != nil {
			return fieldErr(at(p, "color"), "sceneformat: environment sky color %q: %w", s.Color, err)
		}
	}
	if s.Zenith != "" {
		if s.Kind != SkyGradient {
			return fieldErr(at(p, "zenith"), "sceneformat: environment sky zenith is only valid for kind %q, not %q", SkyGradient, s.Kind)
		}
		if _, err := csscolor.Parse(s.Zenith); err != nil {
			return fieldErr(at(p, "zenith"), "sceneformat: environment sky zenith %q: %w", s.Zenith, err)
		}
	}
	for _, f := range []struct {
		name string
		val  string
	}{
		{"horizon", s.Horizon},
		{"ground", s.Ground},
	} {
		if f.val == "" {
			continue
		}
		if s.Kind != SkyGradient && s.Kind != SkyProcedural {
			return fieldErr(at(p, f.name), "sceneformat: environment sky %s is only valid for kinds %q and %q, not %q", f.name, SkyGradient, SkyProcedural, s.Kind)
		}
		if _, err := csscolor.Parse(f.val); err != nil {
			return fieldErr(at(p, f.name), "sceneformat: environment sky %s %q: %w", f.name, f.val, err)
		}
	}
	if s.Kind == SkyHDR {
		if s.HDR == "" {
			return fieldErr(at(p, "hdr"), "sceneformat: environment sky kind %q requires hdr path", SkyHDR)
		}
		if !validFilePath(s.HDR) {
			return fieldErr(at(p, "hdr"), "sceneformat: environment sky hdr %q must be a slash-separated path relative to the project root", s.HDR)
		}
		if !IsSkyHDRPath(s.HDR) {
			return fieldErr(at(p, "hdr"), "sceneformat: environment sky hdr %q must be a Radiance HDR or OpenEXR image ending in .hdr, .pic or .exr", s.HDR)
		}
	} else if s.HDR != "" {
		return fieldErr(at(p, "hdr"), "sceneformat: environment sky hdr is only valid for kind %q, not %q", SkyHDR, s.Kind)
	}
	if s.Top != "" {
		if s.Kind != SkyProcedural && s.Kind != SkyPhysical {
			return fieldErr(at(p, "top"), "sceneformat: environment sky top is only valid for kinds %q and %q, not %q", SkyProcedural, SkyPhysical, s.Kind)
		}
		if _, err := csscolor.Parse(s.Top); err != nil {
			return fieldErr(at(p, "top"), "sceneformat: environment sky top %q: %w", s.Top, err)
		}
	}
	for i, v := range s.Rotation {
		if !isFinite(v) {
			return fieldErr(at(p, "rotation", strconv.Itoa(i)), "sceneformat: environment sky rotation must be finite")
		}
	}
	if s.Update != "" && !slices.Contains([]string{"automatic", "incremental", "everyFrame"}, s.Update) {
		return fieldErr(at(p, "update"), "sceneformat: sky update mode %q is unknown (want automatic, incremental or everyFrame)", s.Update)
	}
	if s.RadianceSize != 0 && (s.RadianceSize < 16 || s.RadianceSize > 2048) {
		return fieldErr(at(p, "radianceSize"), "sceneformat: sky radianceSize %d must be between 16 and 2048", s.RadianceSize)
	}
	for _, nv := range []namedFloat{{"horizonCurve", s.HorizonCurve}, {"sunDiskScale", s.SunDiskScale}} {
		if !isFinite(nv.value) || nv.value < 0 {
			return fieldErr(at(p, nv.name), "sceneformat: sky %s %v must be finite and non-negative", nv.name, nv.value)
		}
	}
	if s.Atmosphere != nil {
		if s.Kind != SkyPhysical {
			return fieldErr(at(p, "atmosphere"), "sceneformat: environment sky atmosphere is only valid for kind %q, not %q", SkyPhysical, s.Kind)
		}
		if err := validateSkyAtmosphere(at(p, "atmosphere"), s.Atmosphere); err != nil {
			return err
		}
	}
	if s.GroundProjection != nil {
		gp := at(p, "groundProjection")
		if !isFinite(s.GroundProjection.Height) || s.GroundProjection.Height <= 0 {
			return fieldErr(at(gp, "height"), "sceneformat: sky groundProjection height %v must be finite and positive", s.GroundProjection.Height)
		}
		if !isFinite(s.GroundProjection.Radius) || s.GroundProjection.Radius <= 0 {
			return fieldErr(at(gp, "radius"), "sceneformat: sky groundProjection radius %v must be finite and positive", s.GroundProjection.Radius)
		}
		for i, v := range s.GroundProjection.Center {
			if !isFinite(v) {
				return fieldErr(at(gp, "center", strconv.Itoa(i)), "sceneformat: sky groundProjection center[%d] must be finite", i)
			}
		}
	}
	return nil
}

// validateSkyAtmosphere checks a physical sky's atmosphere at path p.
func validateSkyAtmosphere(p []string, a *SkyAtmosphereDoc) error {
	for _, f := range []struct {
		name  string
		value *float32
	}{
		{"planetRadius", a.PlanetRadius},
		{"atmosphereHeight", a.AtmosphereHeight},
		{"observerAltitude", a.ObserverAltitude},
		{"rayleighScaleHeight", a.RayleighScaleHeight},
		{"mieScaleHeight", a.MieScaleHeight},
	} {
		if f.value != nil && (!isFinite(*f.value) || *f.value <= 0) {
			return fieldErr(at(p, f.name), "sceneformat: sky atmosphere %s %v must be finite and positive", f.name, *f.value)
		}
	}
	for _, f := range []struct {
		name  string
		value *[3]float32
	}{
		{"rayleighScattering", a.RayleighScattering},
		{"ozoneAbsorption", a.OzoneAbsorption},
	} {
		if f.value == nil {
			continue
		}
		for i, v := range f.value {
			if !isFinite(v) || v < 0 {
				return fieldErr(at(p, f.name, strconv.Itoa(i)), "sceneformat: sky atmosphere %s %v must be finite and non-negative", f.name, v)
			}
		}
	}
	if a.MieScattering != nil && (!isFinite(*a.MieScattering) || *a.MieScattering < 0) {
		return fieldErr(at(p, "mieScattering"), "sceneformat: sky atmosphere mieScattering %v must be finite and non-negative", *a.MieScattering)
	}
	if a.MieG != nil && (!isFinite(*a.MieG) || *a.MieG <= -1 || *a.MieG >= 1) {
		return fieldErr(at(p, "mieG"), "sceneformat: sky atmosphere mieG %v must be in (-1, 1)", *a.MieG)
	}
	return nil
}

func validateFog(p []string, f *FogDoc) error {
	switch f.Mode {
	case "", FogOff, FogLinear, FogExp, FogExp2:
	default:
		return fieldErr(at(p, "mode"), "sceneformat: environment fog mode %q is invalid (want off, linear, exp or exp2)", f.Mode)
	}
	if f.Color != "" {
		if _, err := csscolor.Parse(f.Color); err != nil {
			return fieldErr(at(p, "color"), "sceneformat: environment fog color %q: %w", f.Color, err)
		}
	}
	if !isFinite(f.Start) || f.Start < 0 {
		return fieldErr(at(p, "start"), "sceneformat: environment fog start %v must be finite and non-negative", f.Start)
	}
	if !isFinite(f.End) || f.End < 0 {
		return fieldErr(at(p, "end"), "sceneformat: environment fog end %v must be finite and non-negative", f.End)
	}
	if f.Mode == FogLinear && f.End <= f.Start {
		return fieldErr(at(p, "end"), "sceneformat: environment linear fog end %v must be greater than start %v", f.End, f.Start)
	}
	if !isFinite(f.Density) || f.Density < 0 {
		return fieldErr(at(p, "density"), "sceneformat: environment fog density %v must be finite and non-negative", f.Density)
	}
	if f.MaxOpacity != nil && (!isFinite(*f.MaxOpacity) || *f.MaxOpacity <= 0 || *f.MaxOpacity > 1) {
		return fieldErr(at(p, "maxOpacity"), "sceneformat: environment fog maxOpacity %v must be finite and in (0, 1]", *f.MaxOpacity)
	}
	if !isFinite(f.HeightBase) {
		return fieldErr(at(p, "heightBase"), "sceneformat: environment fog heightBase must be finite")
	}
	if !isFinite(f.HeightFalloff) || f.HeightFalloff < 0 {
		return fieldErr(at(p, "heightFalloff"), "sceneformat: environment fog heightFalloff %v must be finite and non-negative", f.HeightFalloff)
	}
	if !isFinite(f.HeightDensity) || f.HeightDensity < 0 {
		return fieldErr(at(p, "heightDensity"), "sceneformat: environment fog heightDensity %v must be finite and non-negative", f.HeightDensity)
	}
	return nil
}

// validateLight checks an object's Light field at path p (pointing to the object or override).
func validateLight(version int, p []string, where string, l *LightDoc) error {
	if l == nil {
		return nil
	}
	lp := at(p, "light")
	if version < 4 {
		return fieldErr(lp, "sceneformat: %s: light needs version 4, not %d", where, version)
	}
	switch l.Kind {
	case LightDirectional, LightPoint, LightSpot, LightArea, LightHemisphere:
	default:
		return fieldErr(at(lp, "kind"), "sceneformat: %s light kind %q is invalid (want directional, point, spot, area or hemisphere)", where, l.Kind)
	}
	if l.Color != "" && l.ColorLinear != nil {
		return fieldErr(at(lp, "colorLinear"), "sceneformat: %s light cannot set both color and colorLinear", where)
	}
	if l.Color != "" {
		if _, err := csscolor.ParseLinearRGB(l.Color); err != nil {
			return fieldErr(at(lp, "color"), "sceneformat: %s light color %q: %w", where, l.Color, err)
		}
	}
	if l.ColorLinear != nil {
		for i, v := range l.ColorLinear {
			if !isFinite(v) || v < 0 {
				return fieldErr(at(lp, "colorLinear", strconv.Itoa(i)), "sceneformat: %s light colorLinear[%d] %v must be finite and non-negative", where, i, v)
			}
		}
	}
	if l.GroundColor != "" && l.GroundColorLinear != nil {
		return fieldErr(at(lp, "groundColorLinear"), "sceneformat: %s light cannot set both groundColor and groundColorLinear", where)
	}
	if l.GroundColor != "" {
		if l.Kind != LightHemisphere {
			return fieldErr(at(lp, "groundColor"), "sceneformat: %s %s light cannot set groundColor", where, l.Kind)
		}
		if _, err := csscolor.ParseLinearRGB(l.GroundColor); err != nil {
			return fieldErr(at(lp, "groundColor"), "sceneformat: %s light groundColor %q: %w", where, l.GroundColor, err)
		}
	}
	if l.GroundColorLinear != nil {
		if l.Kind != LightHemisphere {
			return fieldErr(at(lp, "groundColorLinear"), "sceneformat: %s %s light cannot set groundColorLinear", where, l.Kind)
		}
		for i, v := range l.GroundColorLinear {
			if !isFinite(v) || v < 0 {
				return fieldErr(at(lp, "groundColorLinear", strconv.Itoa(i)), "sceneformat: %s light groundColorLinear[%d] %v must be finite and non-negative", where, i, v)
			}
		}
	}
	if l.Temperature != nil && (!isFinite(*l.Temperature) || *l.Temperature < 1000 || *l.Temperature > 40000) {
		return fieldErr(at(lp, "temperature"), "sceneformat: %s light temperature %v must be finite and in [1000, 40000]", where, *l.Temperature)
	}
	if l.Intensity != nil && (!isFinite(*l.Intensity) || *l.Intensity < 0) {
		return fieldErr(at(lp, "intensity"), "sceneformat: %s light intensity %v must be finite and non-negative", where, *l.Intensity)
	}
	if !isFinite(l.Range) || l.Range < 0 {
		return fieldErr(at(lp, "range"), "sceneformat: %s light range %v must be finite and non-negative", where, l.Range)
	}
	if (l.Kind == LightDirectional || l.Kind == LightHemisphere) && l.Range != 0 {
		return fieldErr(at(lp, "range"), "sceneformat: %s %s light cannot set range", where, l.Kind)
	}
	if l.Kind == LightArea {
		if !isFinite(l.Size[0]) || !isFinite(l.Size[1]) || l.Size[0] <= 0 || l.Size[1] <= 0 {
			return fieldErr(at(lp, "size"), "sceneformat: %s area light size %v must be finite and positive", where, l.Size)
		}
	} else if !isFinite(l.Size[0]) || !isFinite(l.Size[1]) || l.Size[0] != 0 || l.Size[1] != 0 {
		return fieldErr(at(lp, "size"), "sceneformat: %s %s light cannot set size", where, l.Kind)
	}
	switch {
	case l.Shape != "" && l.Kind != LightArea:
		return fieldErr(at(lp, "shape"), "sceneformat: %s %s light cannot set shape", where, l.Kind)
	case l.Shape != "" && l.Shape != AreaRect && l.Shape != AreaDisk && l.Shape != AreaTube && l.Shape != AreaSphere:
		return fieldErr(at(lp, "shape"), "sceneformat: %s area light shape %q is invalid (want rect, disk, tube or sphere)", where, l.Shape)
	}
	if l.TwoSided && l.Kind != LightArea {
		return fieldErr(at(lp, "twoSided"), "sceneformat: %s %s light cannot set twoSided", where, l.Kind)
	}
	if !isFinite(l.Angle) || l.Angle < 0 || l.Angle > 180 {
		return fieldErr(at(lp, "angle"), "sceneformat: %s light angle %v must be finite and in [0, 180]", where, l.Angle)
	}
	if l.Kind != LightDirectional && l.Angle != 0 {
		return fieldErr(at(lp, "angle"), "sceneformat: %s %s light cannot set angle", where, l.Kind)
	}
	if l.Kind == LightHemisphere && l.Shadows {
		return fieldErr(at(lp, "shadows"), "sceneformat: %s hemisphere light cannot cast shadows", where)
	}
	if l.Specular != nil && !(*l.Specular >= 0 && *l.Specular <= 1) {
		return fieldErr(at(lp, "specular"), "sceneformat: %s light specular %v must be in [0, 1]", where, *l.Specular)
	}
	if l.Kind == LightHemisphere && l.Specular != nil {
		return fieldErr(at(lp, "specular"), "sceneformat: %s %s light cannot set specular", where, l.Kind)
	}
	if !isFinite(l.Radius) || l.Radius < 0 {
		return fieldErr(at(lp, "radius"), "sceneformat: %s light radius %v must be finite and non-negative", where, l.Radius)
	}
	if l.Kind != LightPoint && l.Kind != LightSpot && l.Radius != 0 {
		return fieldErr(at(lp, "radius"), "sceneformat: %s %s light cannot set radius", where, l.Kind)
	}
	if l.Spread != nil && (!isFinite(*l.Spread) || *l.Spread <= 0 || *l.Spread > 180) {
		return fieldErr(at(lp, "spread"), "sceneformat: %s light spread %v must be finite and in (0, 180]", where, *l.Spread)
	}
	if l.Kind != LightArea && l.Spread != nil {
		return fieldErr(at(lp, "spread"), "sceneformat: %s %s light cannot set spread", where, l.Kind)
	}
	if l.Kind != LightArea && l.Portal {
		return fieldErr(at(lp, "portal"), "sceneformat: %s %s light cannot set portal", where, l.Kind)
	}
	if l.Portal && (l.Shape == AreaTube || l.Shape == AreaSphere) {
		return fieldErr(at(lp, "portal"), "sceneformat: %s area light of shape %s cannot set portal, which marks a flat opening", where, l.Shape)
	}
	if !isFinite(l.InnerCone) || l.InnerCone < 0 || l.InnerCone > 90 {
		return fieldErr(at(lp, "innerCone"), "sceneformat: %s light innerCone %v must be finite and in [0, 90]", where, l.InnerCone)
	}
	for _, nv := range []namedFloat{{"bias", l.Shadow.Bias}, {"normalBias", l.Shadow.NormalBias}, {"opacity", l.Shadow.Opacity}, {"softness", l.Shadow.Softness}, {"radius", l.Shadow.Radius}, {"maxDistance", l.Shadow.MaxDistance}} {
		if !isFinite(nv.value) || nv.value < 0 {
			return fieldErr(at(lp, "shadow", nv.name), "sceneformat: %s light shadow %s %v must be finite and non-negative", where, nv.name, nv.value)
		}
	}
	switch l.Shadow.Filter {
	case "", ShadowFilterHard, ShadowFilterPCF3x3, ShadowFilterPCFSoft, ShadowFilterPCSS, ShadowFilterVSM:
	default:
		return fieldErr(at(lp, "shadow", "filter"), "sceneformat: %s light shadow filter %q is invalid (want hard, pcf3x3, pcfSoft, pcss, or vsm)", where, l.Shadow.Filter)
	}
	if l.Shadow.Opacity > 1 {
		return fieldErr(at(lp, "shadow", "opacity"), "sceneformat: %s light shadow opacity %v must be in [0, 1]", where, l.Shadow.Opacity)
	}
	if l.Shadow.Cascades < 0 || l.Shadow.Cascades > 4 {
		return fieldErr(at(lp, "shadow", "cascades"), "sceneformat: %s light shadow cascades %d must be in [0, 4]", where, l.Shadow.Cascades)
	}
	for _, nv := range []namedFloat{{"begin", l.Fade.Begin}, {"length", l.Fade.Length}, {"shadow", l.Fade.Shadow}} {
		if !isFinite(nv.value) || nv.value < 0 {
			return fieldErr(at(lp, "fade", nv.name), "sceneformat: %s light fade %s %v must be finite and non-negative", where, nv.name, nv.value)
		}
	}
	if (l.Kind == LightDirectional || l.Kind == LightHemisphere) && (l.Fade.Begin != 0 || l.Fade.Length != 0 || l.Fade.Shadow != 0) {
		return fieldErr(at(lp, "fade"), "sceneformat: %s %s light cannot set fade", where, l.Kind)
	}
	if l.Projector != "" && !validFilePath(l.Projector) {
		return fieldErr(at(lp, "projector"), "sceneformat: %s light projector %q must be a slash-separated path relative to the project root", where, l.Projector)
	}
	if l.Projector != "" && l.Kind != LightSpot && l.Kind != LightPoint && l.Kind != LightArea {
		return fieldErr(at(lp, "projector"), "sceneformat: %s %s light cannot set projector", where, l.Kind)
	}
	if l.OuterCone != nil && (!isFinite(*l.OuterCone) || *l.OuterCone <= 0 || *l.OuterCone > 90) {
		return fieldErr(at(lp, "outerCone"), "sceneformat: %s light outerCone %v must be finite and in (0, 90]", where, *l.OuterCone)
	}
	if l.Kind != LightSpot {
		if l.InnerCone != 0 {
			return fieldErr(at(lp, "innerCone"), "sceneformat: %s %s light cannot set innerCone", where, l.Kind)
		}
		if l.OuterCone != nil && l.Kind != LightArea {
			return fieldErr(at(lp, "outerCone"), "sceneformat: %s %s light cannot set outerCone", where, l.Kind)
		}
		if l.OuterCone != nil && !l.Shadows {
			return fieldErr(at(lp, "outerCone"), "sceneformat: %s area light outerCone only shapes its shadow; set shadows: true or remove outerCone", where)
		}
	} else if l.InnerCone >= l.EffectiveOuterCone() {
		return fieldErr(at(lp, "innerCone"), "sceneformat: %s spot light innerCone %v must be less than outerCone %v", where, l.InnerCone, l.EffectiveOuterCone())
	}
	if l.Bake != "" && !slices.Contains([]string{LightBakeStatic, LightBakeMixed, LightBakeDynamic, LightBakeOff}, l.Bake) {
		return fieldErr(at(lp, "bake"), "sceneformat: light bake mode %q is unknown", l.Bake)
	}
	return nil
}

// validateCamera3D checks an object's Camera field at path p (pointing to the object or override).
func validateCamera3D(version int, p []string, where string, c *Camera3DDoc) error {
	if c == nil {
		return nil
	}
	cp := at(p, "camera")
	if version < 4 {
		return fieldErr(cp, "sceneformat: %s: camera needs version 4, not %d", where, version)
	}
	switch c.Projection {
	case "", ProjectionPerspective, ProjectionOrthographic:
	default:
		return fieldErr(at(cp, "projection"), "sceneformat: %s camera projection %q is invalid (want perspective or orthographic)", where, c.Projection)
	}
	proj := c.EffectiveProjection()
	if proj == ProjectionPerspective {
		if c.FOV != nil && (!isFinite(*c.FOV) || *c.FOV <= 0 || *c.FOV >= 180) {
			return fieldErr(at(cp, "fov"), "sceneformat: %s camera fov %v must be finite and in (0, 180)", where, *c.FOV)
		}
		if c.FOV != nil && c.FocalLength != nil {
			return fieldErr(at(cp, "focalLength"), "sceneformat: %s camera cannot set both fov and focalLength", where)
		}
		if c.FocalLength != nil && (!isFinite(*c.FocalLength) || *c.FocalLength <= 0) {
			return fieldErr(at(cp, "focalLength"), "sceneformat: %s camera focalLength %v must be finite and positive", where, *c.FocalLength)
		}
		switch c.SensorFit {
		case "", scene3d.SensorFitAuto, scene3d.SensorFitHorizontal, scene3d.SensorFitVertical:
		default:
			return fieldErr(at(cp, "sensorFit"), "sceneformat: %s camera sensorFit %q is invalid (want auto, horizontal or vertical)", where, c.SensorFit)
		}
		for _, sensor := range []struct {
			name  string
			value *float32
		}{{"sensorWidth", c.SensorWidth}, {"sensorHeight", c.SensorHeight}} {
			if sensor.value == nil {
				continue
			}
			if !isFinite(*sensor.value) || *sensor.value <= 0 {
				return fieldErr(at(cp, sensor.name), "sceneformat: %s camera %s %v must be finite and positive", where, sensor.name, *sensor.value)
			}
			if c.FocalLength == nil {
				return fieldErr(at(cp, sensor.name), "sceneformat: %s camera %s requires focalLength", where, sensor.name)
			}
		}
		if c.SensorFit != "" && c.FocalLength == nil {
			return fieldErr(at(cp, "sensorFit"), "sceneformat: %s camera sensorFit requires focalLength", where)
		}
		if c.OrthoHeight != nil {
			return fieldErr(at(cp, "orthoHeight"), "sceneformat: %s perspective camera cannot set orthoHeight", where)
		}
		for _, ob := range []struct {
			name  string
			value *float32
		}{{"orthoLeft", c.OrthoLeft}, {"orthoRight", c.OrthoRight}, {"orthoBottom", c.OrthoBottom}, {"orthoTop", c.OrthoTop}} {
			if ob.value != nil {
				return fieldErr(at(cp, ob.name), "sceneformat: %s perspective camera cannot set %s", where, ob.name)
			}
		}
		if c.Near != nil && (!isFinite(*c.Near) || *c.Near <= 0) {
			return fieldErr(at(cp, "near"), "sceneformat: %s perspective camera near %v must be finite and positive", where, *c.Near)
		}
	} else {
		if c.OrthoHeight != nil && (!isFinite(*c.OrthoHeight) || *c.OrthoHeight <= 0) {
			return fieldErr(at(cp, "orthoHeight"), "sceneformat: %s camera orthoHeight %v must be finite and positive", where, *c.OrthoHeight)
		}
		orthoBounds := []struct {
			name  string
			value *float32
		}{{"orthoLeft", c.OrthoLeft}, {"orthoRight", c.OrthoRight}, {"orthoBottom", c.OrthoBottom}, {"orthoTop", c.OrthoTop}}
		orthoSet := 0
		firstMissing := ""
		for _, ob := range orthoBounds {
			if ob.value != nil {
				orthoSet++
				if !isFinite(*ob.value) {
					return fieldErr(at(cp, ob.name), "sceneformat: %s camera %s must be finite", where, ob.name)
				}
			} else if firstMissing == "" {
				firstMissing = ob.name
			}
		}
		if orthoSet > 0 && orthoSet < 4 {
			return fieldErr(at(cp, firstMissing), "sceneformat: %s camera asymmetric orthographic bounds require orthoLeft, orthoRight, orthoBottom and orthoTop together", where)
		}
		if orthoSet == 4 {
			if c.OrthoHeight != nil {
				return fieldErr(at(cp, "orthoHeight"), "sceneformat: %s camera cannot set both orthoHeight and asymmetric orthographic bounds", where)
			}
			if *c.OrthoLeft >= *c.OrthoRight {
				return fieldErr(at(cp, "orthoRight"), "sceneformat: %s camera orthoRight %v must be greater than orthoLeft %v", where, *c.OrthoRight, *c.OrthoLeft)
			}
			if *c.OrthoBottom >= *c.OrthoTop {
				return fieldErr(at(cp, "orthoTop"), "sceneformat: %s camera orthoTop %v must be greater than orthoBottom %v", where, *c.OrthoTop, *c.OrthoBottom)
			}
		}
		if c.FOV != nil {
			return fieldErr(at(cp, "fov"), "sceneformat: %s orthographic camera cannot set fov", where)
		}
		if c.FocalLength != nil {
			return fieldErr(at(cp, "focalLength"), "sceneformat: %s orthographic camera cannot set focalLength", where)
		}
		if c.SensorWidth != nil {
			return fieldErr(at(cp, "sensorWidth"), "sceneformat: %s orthographic camera cannot set sensorWidth", where)
		}
		if c.SensorHeight != nil {
			return fieldErr(at(cp, "sensorHeight"), "sceneformat: %s orthographic camera cannot set sensorHeight", where)
		}
		if c.SensorFit != "" {
			return fieldErr(at(cp, "sensorFit"), "sceneformat: %s orthographic camera cannot set sensorFit", where)
		}
		if c.Near != nil && !isFinite(*c.Near) {
			return fieldErr(at(cp, "near"), "sceneformat: %s camera near must be finite", where)
		}
	}
	if c.Far != nil && !isFinite(*c.Far) {
		return fieldErr(at(cp, "far"), "sceneformat: %s camera far must be finite", where)
	}
	if c.EffectiveFar() <= c.EffectiveNear() {
		return fieldErr(at(cp, "far"), "sceneformat: %s camera far %v must be greater than near %v", where, c.EffectiveFar(), c.EffectiveNear())
	}
	if c.Zoom != nil && (!isFinite(*c.Zoom) || *c.Zoom <= 0) {
		return fieldErr(at(cp, "zoom"), "sceneformat: %s camera zoom %v must be finite and positive", where, *c.Zoom)
	}
	if c.ShiftX != nil && !isFinite(*c.ShiftX) {
		return fieldErr(at(cp, "shiftX"), "sceneformat: %s camera shiftX must be finite", where)
	}
	if c.ShiftY != nil && !isFinite(*c.ShiftY) {
		return fieldErr(at(cp, "shiftY"), "sceneformat: %s camera shiftY must be finite", where)
	}
	if c.DOF != nil {
		for _, nv := range []namedFloat{{"focusDistance", c.DOF.FocusDistance}, {"focusRange", c.DOF.FocusRange}, {"maxBlur", c.DOF.MaxBlur}, {"fStop", c.DOF.FStop}} {
			name, value := nv.name, nv.value
			if !isFinite(value) || value < 0 {
				return fieldErr(at(cp, "dof", name), "sceneformat: %s camera depth-of-field %s %v must be finite and non-negative", where, name, value)
			}
		}
		if c.DOF.FStop > 0 {
			if c.EffectiveProjection() == ProjectionOrthographic {
				return fieldErr(at(cp, "dof", "fStop"), "sceneformat: %s orthographic camera cannot set depth-of-field fStop", where)
			}
			if c.DOF.FocusRange > 0 {
				return fieldErr(at(cp, "dof", "focusRange"), "sceneformat: %s camera depth-of-field fStop and focusRange are mutually exclusive", where)
			}
			if c.DOF.MaxBlur > 0 {
				return fieldErr(at(cp, "dof", "maxBlur"), "sceneformat: %s camera depth-of-field fStop and maxBlur are mutually exclusive", where)
			}
		}
		if c.DOF.FocusObject != "" && c.DOF.FocusDistance > 0 {
			return fieldErr(at(cp, "dof", "focusDistance"), "sceneformat: %s camera depth-of-field focusObject and focusDistance are mutually exclusive", where)
		}
		if c.DOF.Blades < 0 || c.DOF.Blades == 1 || c.DOF.Blades == 2 {
			return fieldErr(at(cp, "dof", "blades"), "sceneformat: %s camera depth-of-field blades %d must be 0 or at least 3", where, c.DOF.Blades)
		}
		if !isFinite(c.DOF.BladeRotation) {
			return fieldErr(at(cp, "dof", "bladeRotation"), "sceneformat: %s camera depth-of-field bladeRotation must be finite", where)
		}
		if c.DOF.BladeRotation != 0 && c.DOF.Blades == 0 {
			return fieldErr(at(cp, "dof", "bladeRotation"), "sceneformat: %s camera depth-of-field bladeRotation needs blades", where)
		}
	}
	if err := validatePanorama(at(cp, "panorama"), where, c); err != nil {
		return err
	}
	return validateMotionBlur(at(cp, "motionBlur"), where, c.MotionBlur)
}

// CheckObjectLight checks o.Light as Validate checks it in a version 4 scene.
func CheckObjectLight(o *ObjectDoc) error {
	if o == nil {
		return nil
	}
	return validateLight(CurrentVersion, nil, fmt.Sprintf("object %q", o.ID), o.Light)
}

// validateCameraFocusRefs checks that every camera depth-of-field focusObject names an object of doc; a scene that instances others is checked once Resolve has expanded it.
func validateCameraFocusRefs(doc *SceneDoc, ids map[string]struct{}) error {
	if doc == nil || doc.RefersToScenes() {
		return nil
	}
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if err := validateCameraFocusRefsInList(l.Objects, []string{"layers", strconv.Itoa(li), "objects"}, l.Name, ids); err != nil {
			return err
		}
	}
	return nil
}

func validateCameraFocusRefsInList(objs []ObjectDoc, listPath []string, layer string, ids map[string]struct{}) error {
	for i := range objs {
		o := &objs[i]
		hasFocus := o.Camera != nil && o.Camera.DOF != nil && o.Camera.DOF.FocusObject != ""
		if !hasFocus && len(o.Children) == 0 {
			continue
		}
		op := append(listPath, smallItoa(i))
		if hasFocus {
			if _, ok := ids[o.Camera.DOF.FocusObject]; !ok {
				return fieldErr(at(op, "camera", "dof", "focusObject"), "sceneformat: layer %q object %q camera depth-of-field focusObject %q names no object of the scene", layer, o.ID, o.Camera.DOF.FocusObject)
			}
		}
		if len(o.Children) > 0 {
			if err := validateCameraFocusRefsInList(o.Children, append(op, "children"), layer, ids); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateParticlesAttachRefs checks that every 2D particles.attach.object and 3D particles3d.attach target names an object of doc; a scene that instances others is checked once Resolve has expanded it.
func validateParticlesAttachRefs(doc *SceneDoc, ids map[string]struct{}) error {
	if doc == nil || doc.RefersToScenes() {
		return nil
	}
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if err := validateParticlesAttachRefsInList(l.Objects, []string{"layers", strconv.Itoa(li), "objects"}, l.Name, ids); err != nil {
			return err
		}
	}
	return nil
}

func attachPathMatchesObject(attach string, ids map[string]struct{}) bool {
	nodePart := attach
	if idx := strings.LastIndexByte(nodePart, '@'); idx >= 0 {
		nodePart = nodePart[:idx]
	}
	if _, ok := ids[nodePart]; ok {
		return true
	}
	for i := len(nodePart) - 1; i > 0; i-- {
		if nodePart[i] != '/' {
			continue
		}
		if _, ok := ids[nodePart[:i]]; ok {
			return true
		}
	}
	return false
}

func validateParticlesAttachRefsInList(objs []ObjectDoc, listPath []string, layer string, ids map[string]struct{}) error {
	for i := range objs {
		o := &objs[i]
		has2D := o.Particles != nil && o.Particles.Attach != nil && o.Particles.Attach.Object != ""
		has3D := o.Particles3D != nil && o.Particles3D.Attach != ""
		if !has2D && !has3D && len(o.Children) == 0 {
			continue
		}
		op := append(listPath, smallItoa(i))
		if has2D {
			if _, ok := ids[o.Particles.Attach.Object]; !ok {
				return fieldErr(at(op, "particles", "attach", "object"), "sceneformat: layer %q object %q particles attach object %q names no object of the scene", layer, o.ID, o.Particles.Attach.Object)
			}
		}
		if has3D {
			if !attachPathMatchesObject(o.Particles3D.Attach, ids) {
				return fieldErr(at(op, "particles3d", "attach"), "sceneformat: layer %q object %q particles3d attach %q names no object of the scene", layer, o.ID, o.Particles3D.Attach)
			}
		}
		if len(o.Children) > 0 {
			if err := validateParticlesAttachRefsInList(o.Children, append(op, "children"), layer, ids); err != nil {
				return err
			}
		}
	}
	return nil
}

// prefixParticlesAttachRefs prefixes particle attach target object IDs that name objects of an instanced scene when Resolve expands it.
func prefixParticlesAttachRefs(objs []ObjectDoc, prefix string, instIDs map[string]struct{}) {
	WalkObjects(objs, func(o, _ *ObjectDoc) bool {
		if o.Particles != nil && o.Particles.Attach != nil {
			if _, ok := instIDs[o.Particles.Attach.Object]; ok {
				o.Particles.Attach.Object = prefix + "/" + o.Particles.Attach.Object
			}
		}
		if o.Particles3D != nil && o.Particles3D.Attach != "" {
			if attachPathMatchesObject(o.Particles3D.Attach, instIDs) {
				o.Particles3D.Attach = prefix + "/" + o.Particles3D.Attach
			}
		}
		return true
	})
}

// prefixCameraFocusRefs prefixes camera focusObject IDs that name objects of an instanced scene when Resolve expands it.
func prefixCameraFocusRefs(objs []ObjectDoc, prefix string, instIDs map[string]struct{}) {
	WalkObjects(objs, func(o, _ *ObjectDoc) bool {
		if o.Camera == nil || o.Camera.DOF == nil {
			return true
		}
		if _, ok := instIDs[o.Camera.DOF.FocusObject]; ok {
			o.Camera.DOF.FocusObject = prefix + "/" + o.Camera.DOF.FocusObject
		}
		return true
	})
}

// CheckObjectCamera3D checks o.Camera as Validate checks it in a version 4 scene.
func CheckObjectCamera3D(o *ObjectDoc) error {
	if o == nil {
		return nil
	}
	return validateCamera3D(CurrentVersion, nil, fmt.Sprintf("object %q", o.ID), o.Camera)
}

// validateObjectVisibility checks the version 4 per-object shadow casting, render
// layer, visibility range, occlusion skip, and extra cull margin fields.
func validateObjectVisibility(version int, p []string, where string, o *ObjectDoc) error {
	if o.CastShadow != "" {
		if version < 4 {
			return fieldErr(at(p, "castShadow"), "sceneformat: %s: castShadow needs version 4, not %d", where, version)
		}
		switch o.CastShadow {
		case CastShadowOn, CastShadowOff, CastShadowDoubleSided, CastShadowOnly:
		default:
			return fieldErr(at(p, "castShadow"), "sceneformat: %s castShadow %q is invalid (want on, off, doubleSided or only)", where, o.CastShadow)
		}
	}
	if err := validateObjectRays(version, p, where, o); err != nil {
		return err
	}
	if o.ReceiveShadow != nil && version < 4 {
		return fieldErr(at(p, "receiveShadow"), "sceneformat: %s: receiveShadow needs version 4, not %d", where, version)
	}
	if o.Layers != 0 && version < 4 {
		return fieldErr(at(p, "layers"), "sceneformat: %s: layers needs version 4, not %d", where, version)
	}
	if o.LightMask != nil && version < 4 {
		return fieldErr(at(p, "lightMask"), "sceneformat: %s: lightMask needs version 4, not %d", where, version)
	}
	if o.SkipOcclusion && version < 4 {
		return fieldErr(at(p, "skipOcclusion"), "sceneformat: %s: skipOcclusion needs version 4, not %d", where, version)
	}
	if !isFinite(o.ExtraCullMargin) || o.ExtraCullMargin < 0 {
		return fieldErr(at(p, "extraCullMargin"), "sceneformat: %s extraCullMargin %v must be finite and non-negative", where, o.ExtraCullMargin)
	}
	if o.ExtraCullMargin != 0 && version < 4 {
		return fieldErr(at(p, "extraCullMargin"), "sceneformat: %s: extraCullMargin needs version 4, not %d", where, version)
	}
	if vr := o.VisibilityRange; vr != nil {
		vp := at(p, "visibilityRange")
		if version < 4 {
			return fieldErr(vp, "sceneformat: %s: visibilityRange needs version 4, not %d", where, version)
		}
		if err := validateVisibilityRange(vp, where, vr); err != nil {
			return err
		}
		if vr.Parent != "" {
			if vr.Fade != VisibilityFadeDependencies {
				return fieldErr(at(vp, "parent"), "sceneformat: %s visibilityRange parent %q needs fade %q", where, vr.Parent, VisibilityFadeDependencies)
			}
			if vr.Parent == o.ID {
				return fieldErr(at(vp, "parent"), "sceneformat: %s visibilityRange parent cannot be the object itself", where)
			}
			if vr.End != 0 {
				return fieldErr(at(vp, "end"), "sceneformat: %s visibilityRange end cannot be set with parent %q, whose begin band it takes", where, vr.Parent)
			}
			if vr.EndMargin != 0 {
				return fieldErr(at(vp, "endMargin"), "sceneformat: %s visibilityRange endMargin cannot be set with parent %q, whose beginMargin it takes", where, vr.Parent)
			}
		}
	}
	return nil
}

// validateVisibilityRange checks the distances and fade mode of vr at path vp.
func validateVisibilityRange(vp []string, where string, vr *VisibilityRangeDoc) error {
	for _, nv := range []namedFloat{
		{"begin", vr.Begin},
		{"end", vr.End},
		{"beginMargin", vr.BeginMargin},
		{"endMargin", vr.EndMargin},
	} {
		if !isFinite(nv.value) || nv.value < 0 {
			return fieldErr(at(vp, nv.name), "sceneformat: %s visibilityRange %s %v must be finite and non-negative", where, nv.name, nv.value)
		}
	}
	if vr.End > 0 && vr.End < vr.Begin {
		return fieldErr(at(vp, "end"), "sceneformat: %s visibilityRange end %v must be >= begin %v", where, vr.End, vr.Begin)
	}
	switch vr.Fade {
	case "", VisibilityFadeDisabled, VisibilityFadeSelf, VisibilityFadeDependencies:
	default:
		return fieldErr(at(vp, "fade"), "sceneformat: %s visibilityRange fade %q is invalid (want disabled, self or dependencies)", where, vr.Fade)
	}
	return nil
}

// SoftBody3DMode selects the XPBD soft-body simulation model (SoftBody3DDoc.Mode).
type SoftBody3DMode string

const (
	// SoftBody3DPressure simulates a closed triangle mesh with internal gas pressure and stretch/bending constraints (default).
	SoftBody3DPressure SoftBody3DMode = "pressure"
	// SoftBody3DShapeMatching simulates a deformable rubber or jelly body using polar-decomposed rest-shape matching.
	SoftBody3DShapeMatching SoftBody3DMode = "shapeMatching"
	// SoftBody3DTetMesh simulates a volumetric tetrahedral mesh with edge and signed-volume constraints.
	SoftBody3DTetMesh SoftBody3DMode = "tetMesh"
	// SoftBody3DCloth simulates an optionally tearable 3D cloth grid with structural, shear, and dihedral bending constraints.
	SoftBody3DCloth SoftBody3DMode = "cloth"
)

// SoftBody3DDoc configures a deterministic 3D XPBD soft body attached to an object (ObjectDoc.SoftBody3D). Version 4.
type SoftBody3DDoc struct {
	// Mode selects SoftBody3DPressure ("pressure", default), SoftBody3DShapeMatching ("shapeMatching"), SoftBody3DTetMesh ("tetMesh"), or SoftBody3DCloth ("cloth").
	Mode SoftBody3DMode `yaml:"mode,omitempty" schema:"enum=pressure|shapeMatching|tetMesh|cloth"`
	// Mass is the total soft-body mass in kilograms; nil defaults to 1. Must be finite and positive.
	Mass *float32 `yaml:"mass,omitempty" schema:"exclusiveMinimum=0"`
	// ParticleRadius is the collision radius of each simulated particle in meters; 0 defaults to 0.04. Must be finite and non-negative.
	ParticleRadius float32 `yaml:"particleRadius,omitempty" schema:"minimum=0"`
	// Pressure is the target volume multiplier for SoftBody3DPressure (1.0 preserves rest volume, > 1 inflates); nil defaults to 1. Must be finite and positive; refused on other modes.
	Pressure *float32 `yaml:"pressure,omitempty" schema:"exclusiveMinimum=0"`
	// PressureCompliance is the XPBD compliance of the global pressure constraint for SoftBody3DPressure; must be finite and non-negative, refused on other modes when non-zero.
	PressureCompliance float32 `yaml:"pressureCompliance,omitempty" schema:"minimum=0"`
	// Stiffness is the shape-matching blend stiffness in (0, 1] for SoftBody3DShapeMatching; nil defaults to 0.5. Refused on other modes.
	Stiffness *float32 `yaml:"stiffness,omitempty" schema:"exclusiveMinimum=0,maximum=1"`
	// ShapeCompliance is the optional XPBD compliance for SoftBody3DShapeMatching; must be finite and non-negative, refused on other modes when non-zero.
	ShapeCompliance float32 `yaml:"shapeCompliance,omitempty" schema:"minimum=0"`
	// StretchCompliance is the XPBD distance-constraint compliance for edges; must be finite and non-negative.
	StretchCompliance float32 `yaml:"stretchCompliance,omitempty" schema:"minimum=0"`
	// VolumeCompliance is the XPBD tetrahedral volume-constraint compliance for SoftBody3DTetMesh; must be finite and non-negative, refused on other modes when non-zero.
	VolumeCompliance float32 `yaml:"volumeCompliance,omitempty" schema:"minimum=0"`
	// BendCompliance is the XPBD dihedral bending compliance for pressure meshes and cloth; nil defaults to 0.01. Must be finite and non-negative.
	BendCompliance *float32 `yaml:"bendCompliance,omitempty" schema:"minimum=0"`
	// DisableBending omits dihedral bending constraints when true.
	DisableBending bool `yaml:"disableBending,omitempty"`
	// BreakStretch is the relative edge stretch ratio above which distance constraints break (0 disables tearing; when positive, must be > 1).
	BreakStretch float32 `yaml:"breakStretch,omitempty" schema:"minimum=0"`
	// MaxForce is the optional XPBD tension force threshold above which distance constraints break (0 disables force tearing).
	MaxForce float32 `yaml:"maxForce,omitempty" schema:"minimum=0"`
	// Friction is the Coulomb surface friction coefficient; nil defaults to 0.4. Must be finite and non-negative.
	Friction *float32 `yaml:"friction,omitempty" schema:"minimum=0"`
	// Restitution is the surface bounciness in [0, 1].
	Restitution float32 `yaml:"restitution,omitempty" schema:"minimum=0,maximum=1"`
	// SelfContact separates non-neighbor particles using ParticleRadius when true.
	SelfContact bool `yaml:"selfContact,omitempty"`
	// MeshSelfContact enables continuous surface vertex-face and edge-edge contact when true.
	MeshSelfContact bool `yaml:"meshSelfContact,omitempty"`
	// Cols is the quad column count for SoftBody3DCloth (0 defaults to 8, max 128); refused on other modes when non-zero.
	Cols int `yaml:"cols,omitempty" schema:"minimum=0,maximum=128"`
	// Rows is the quad row count for SoftBody3DCloth (0 defaults to 8, max 128); refused on other modes when non-zero.
	Rows int `yaml:"rows,omitempty" schema:"minimum=0,maximum=128"`
	// Pins lists pinned corners or edges for SoftBody3DCloth ("topLeft", "topRight", "bottomLeft", "bottomRight", "top", "bottom", "left", "right"); refused on other modes.
	Pins []string `yaml:"pins,omitempty,flow"`
	// Substeps overrides SoftWorld.Substeps when positive (0 defaults to 8, max 64).
	Substeps int `yaml:"substeps,omitempty" schema:"minimum=0,maximum=64"`
	// Iterations overrides SoftWorld.Iterations when positive (0 defaults to 6, max 64).
	Iterations int `yaml:"iterations,omitempty" schema:"minimum=0,maximum=64"`
}

// EffectiveMode returns s.Mode, defaulting to SoftBody3DPressure when empty.
func (s *SoftBody3DDoc) EffectiveMode() SoftBody3DMode {
	if s == nil || s.Mode == "" {
		return SoftBody3DPressure
	}
	return s.Mode
}

// EffectiveMass returns s.Mass, defaulting to 1 when nil.
func (s *SoftBody3DDoc) EffectiveMass() float32 {
	if s == nil || s.Mass == nil {
		return 1
	}
	return *s.Mass
}

// EffectiveParticleRadius returns s.ParticleRadius, defaulting to 0.04 when 0.
func (s *SoftBody3DDoc) EffectiveParticleRadius() float32 {
	if s == nil || s.ParticleRadius == 0 {
		return DefaultCloth3DParticleRadius
	}
	return s.ParticleRadius
}

// EffectivePressure returns s.Pressure, defaulting to 1 when nil.
func (s *SoftBody3DDoc) EffectivePressure() float32 {
	if s == nil || s.Pressure == nil {
		return 1
	}
	return *s.Pressure
}

// EffectiveStiffness returns s.Stiffness, defaulting to 0.5 when nil.
func (s *SoftBody3DDoc) EffectiveStiffness() float32 {
	if s == nil || s.Stiffness == nil {
		return 0.5
	}
	return *s.Stiffness
}

// EffectiveBendCompliance returns s.BendCompliance, defaulting to 0.01 when nil.
func (s *SoftBody3DDoc) EffectiveBendCompliance() float32 {
	if s == nil || s.BendCompliance == nil {
		return DefaultCloth3DBendCompliance
	}
	return *s.BendCompliance
}

// EffectiveFriction returns s.Friction, defaulting to 0.4 when nil.
func (s *SoftBody3DDoc) EffectiveFriction() float32 {
	if s == nil || s.Friction == nil {
		return DefaultCloth3DFriction
	}
	return *s.Friction
}

// EffectiveCols returns s.Cols, defaulting to 8 when 0.
func (s *SoftBody3DDoc) EffectiveCols() int {
	if s == nil || s.Cols == 0 {
		return 8
	}
	return s.Cols
}

// EffectiveRows returns s.Rows, defaulting to 8 when 0.
func (s *SoftBody3DDoc) EffectiveRows() int {
	if s == nil || s.Rows == 0 {
		return 8
	}
	return s.Rows
}

// EffectiveSubsteps returns s.Substeps, defaulting to 8 when 0.
func (s *SoftBody3DDoc) EffectiveSubsteps() int {
	if s == nil || s.Substeps == 0 {
		return 8
	}
	return s.Substeps
}

// EffectiveIterations returns s.Iterations, defaulting to 6 when 0.
func (s *SoftBody3DDoc) EffectiveIterations() int {
	if s == nil || s.Iterations == 0 {
		return 6
	}
	return s.Iterations
}

// Clone returns a deep copy of s, or nil when s is nil.
func (s *SoftBody3DDoc) Clone() *SoftBody3DDoc {
	if s == nil {
		return nil
	}
	out := *s
	out.Mass = clonePtr(s.Mass)
	out.Pressure = clonePtr(s.Pressure)
	out.Stiffness = clonePtr(s.Stiffness)
	out.BendCompliance = clonePtr(s.BendCompliance)
	out.Friction = clonePtr(s.Friction)
	out.Pins = slices.Clone(s.Pins)
	return &out
}

// validateSoftBody3D checks an object's SoftBody3D field at path p (pointing to the object or override).
func validateSoftBody3D(version int, p []string, where string, sb *SoftBody3DDoc) error {
	if sb == nil {
		return nil
	}
	sp := at(p, "softBody3d")
	if version < 4 {
		return fieldErr(sp, "sceneformat: %s: softBody3d needs version 4, not %d", where, version)
	}
	switch sb.Mode {
	case "", SoftBody3DPressure, SoftBody3DShapeMatching, SoftBody3DTetMesh, SoftBody3DCloth:
	default:
		return fieldErr(at(sp, "mode"), "sceneformat: %s softBody3d mode %q is invalid (want pressure, shapeMatching, tetMesh or cloth)", where, sb.Mode)
	}
	mode := sb.EffectiveMode()
	if sb.Mass != nil && (!isFinite(*sb.Mass) || *sb.Mass <= 0) {
		return fieldErr(at(sp, "mass"), "sceneformat: %s softBody3d mass %v must be finite and positive", where, *sb.Mass)
	}
	for _, nv := range []namedFloat{
		{"particleRadius", sb.ParticleRadius},
		{"pressureCompliance", sb.PressureCompliance},
		{"shapeCompliance", sb.ShapeCompliance},
		{"stretchCompliance", sb.StretchCompliance},
		{"volumeCompliance", sb.VolumeCompliance},
		{"maxForce", sb.MaxForce},
	} {
		if !isFinite(nv.value) || nv.value < 0 {
			return fieldErr(at(sp, nv.name), "sceneformat: %s softBody3d %s %v must be finite and non-negative", where, nv.name, nv.value)
		}
	}
	if sb.Pressure != nil {
		if !isFinite(*sb.Pressure) || *sb.Pressure <= 0 {
			return fieldErr(at(sp, "pressure"), "sceneformat: %s softBody3d pressure %v must be finite and positive", where, *sb.Pressure)
		}
		if mode != SoftBody3DPressure {
			return fieldErr(at(sp, "pressure"), "sceneformat: %s softBody3d pressure is only valid for mode %q, not %q", where, SoftBody3DPressure, mode)
		}
	}
	if sb.PressureCompliance > 0 && mode != SoftBody3DPressure {
		return fieldErr(at(sp, "pressureCompliance"), "sceneformat: %s softBody3d pressureCompliance is only valid for mode %q, not %q", where, SoftBody3DPressure, mode)
	}
	if sb.Stiffness != nil {
		if !isFinite(*sb.Stiffness) || *sb.Stiffness <= 0 || *sb.Stiffness > 1 {
			return fieldErr(at(sp, "stiffness"), "sceneformat: %s softBody3d stiffness %v must be finite and in (0, 1]", where, *sb.Stiffness)
		}
		if mode != SoftBody3DShapeMatching {
			return fieldErr(at(sp, "stiffness"), "sceneformat: %s softBody3d stiffness is only valid for mode %q, not %q", where, SoftBody3DShapeMatching, mode)
		}
	}
	if sb.ShapeCompliance > 0 && mode != SoftBody3DShapeMatching {
		return fieldErr(at(sp, "shapeCompliance"), "sceneformat: %s softBody3d shapeCompliance is only valid for mode %q, not %q", where, SoftBody3DShapeMatching, mode)
	}
	if sb.VolumeCompliance > 0 && mode != SoftBody3DTetMesh {
		return fieldErr(at(sp, "volumeCompliance"), "sceneformat: %s softBody3d volumeCompliance is only valid for mode %q, not %q", where, SoftBody3DTetMesh, mode)
	}
	if sb.BendCompliance != nil {
		if !isFinite(*sb.BendCompliance) || *sb.BendCompliance < 0 {
			return fieldErr(at(sp, "bendCompliance"), "sceneformat: %s softBody3d bendCompliance %v must be finite and non-negative", where, *sb.BendCompliance)
		}
		if mode != SoftBody3DPressure && mode != SoftBody3DCloth {
			return fieldErr(at(sp, "bendCompliance"), "sceneformat: %s softBody3d bendCompliance is only valid for modes %q and %q, not %q", where, SoftBody3DPressure, SoftBody3DCloth, mode)
		}
	}
	if sb.DisableBending && mode != SoftBody3DPressure && mode != SoftBody3DCloth {
		return fieldErr(at(sp, "disableBending"), "sceneformat: %s softBody3d disableBending is only valid for modes %q and %q, not %q", where, SoftBody3DPressure, SoftBody3DCloth, mode)
	}
	if !isFinite(sb.BreakStretch) || sb.BreakStretch < 0 || (sb.BreakStretch > 0 && sb.BreakStretch <= 1) {
		return fieldErr(at(sp, "breakStretch"), "sceneformat: %s softBody3d breakStretch %v must be 0 or > 1", where, sb.BreakStretch)
	}
	if sb.Friction != nil && (!isFinite(*sb.Friction) || *sb.Friction < 0) {
		return fieldErr(at(sp, "friction"), "sceneformat: %s softBody3d friction %v must be finite and non-negative", where, *sb.Friction)
	}
	if !isFinite(sb.Restitution) || sb.Restitution < 0 || sb.Restitution > 1 {
		return fieldErr(at(sp, "restitution"), "sceneformat: %s softBody3d restitution %v must be finite and in [0, 1]", where, sb.Restitution)
	}
	if sb.Cols < 0 || sb.Cols > MaxCloth3DSubdivisions {
		return fieldErr(at(sp, "cols"), "sceneformat: %s softBody3d cols %d must be in [0, %d]", where, sb.Cols, MaxCloth3DSubdivisions)
	}
	if sb.Rows < 0 || sb.Rows > MaxCloth3DSubdivisions {
		return fieldErr(at(sp, "rows"), "sceneformat: %s softBody3d rows %d must be in [0, %d]", where, sb.Rows, MaxCloth3DSubdivisions)
	}
	if mode != SoftBody3DCloth {
		if sb.Cols != 0 {
			return fieldErr(at(sp, "cols"), "sceneformat: %s softBody3d cols is only valid for mode %q, not %q", where, SoftBody3DCloth, mode)
		}
		if sb.Rows != 0 {
			return fieldErr(at(sp, "rows"), "sceneformat: %s softBody3d rows is only valid for mode %q, not %q", where, SoftBody3DCloth, mode)
		}
		if len(sb.Pins) > 0 {
			return fieldErr(at(sp, "pins"), "sceneformat: %s softBody3d pins is only valid for mode %q, not %q", where, SoftBody3DCloth, mode)
		}
	}
	for i, pin := range sb.Pins {
		if !slices.Contains(cloth3DPinNames, pin) {
			return fieldErr(at(sp, "pins", strconv.Itoa(i)), "sceneformat: %s softBody3d pins[%d] %q is invalid (must be one of %s)", where, i, pin, strings.Join(cloth3DPinNames, ", "))
		}
	}
	if sb.Substeps < 0 || sb.Substeps > 64 {
		return fieldErr(at(sp, "substeps"), "sceneformat: %s softBody3d substeps %d must be in [0, 64]", where, sb.Substeps)
	}
	if sb.Iterations < 0 || sb.Iterations > 64 {
		return fieldErr(at(sp, "iterations"), "sceneformat: %s softBody3d iterations %d must be in [0, 64]", where, sb.Iterations)
	}
	return nil
}

// CheckObjectSoftBody3D checks o.SoftBody3D as Validate checks it in a version 4 scene.
func CheckObjectSoftBody3D(o *ObjectDoc) error {
	if o == nil {
		return nil
	}
	return validateSoftBody3D(CurrentVersion, nil, fmt.Sprintf("object %q", o.ID), o.SoftBody3D)
}

// validateVisibilityParents checks every visibilityRange parent across the layers of a self-contained scene: it names an object of the scene whose visibilityRange has fade "dependencies" and a begin above 0 at or past the child's begin, and following parents never returns to an object already passed. A scene that instances others is checked once Resolve has expanded it.
func validateVisibilityParents(doc *SceneDoc) error {
	if doc == nil || doc.RefersToScenes() {
		return nil
	}
	var byID map[string]*ObjectDoc
	for li := range doc.Layers {
		WalkObjects(doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			if byID == nil && o.VisibilityRange != nil && o.VisibilityRange.Parent != "" {
				byID = make(map[string]*ObjectDoc)
			}
			return byID == nil
		})
	}
	if byID == nil {
		return nil
	}
	for li := range doc.Layers {
		WalkObjects(doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			byID[o.ID] = o
			return true
		})
	}
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if err := validateVisibilityParentsInList(l.Objects, []string{"layers", strconv.Itoa(li), "objects"}, l.Name, byID); err != nil {
			return err
		}
	}
	return nil
}

func validateVisibilityParentsInList(objs []ObjectDoc, listPath []string, layer string, byID map[string]*ObjectDoc) error {
	for i := range objs {
		o := &objs[i]
		op := append(slices.Clip(listPath), strconv.Itoa(i))
		if vr := o.VisibilityRange; vr != nil && vr.Parent != "" {
			pp := at(op, "visibilityRange", "parent")
			where := fmt.Sprintf("layer %q object %q", layer, o.ID)
			parent, ok := byID[vr.Parent]
			if !ok {
				return fieldErr(pp, "sceneformat: %s visibilityRange parent %q names no object of the scene", where, vr.Parent)
			}
			pr := parent.VisibilityRange
			if pr == nil || pr.Fade != VisibilityFadeDependencies || !(pr.Begin > 0) {
				return fieldErr(pp, "sceneformat: %s visibilityRange parent %q needs a visibilityRange with fade %q and begin above 0", where, vr.Parent, VisibilityFadeDependencies)
			}
			if end := pr.Begin + pr.BeginMargin; end < vr.Begin {
				return fieldErr(at(op, "visibilityRange", "begin"), "sceneformat: %s visibilityRange begin %v must be <= %v, the end of parent %q's begin band", where, vr.Begin, end, vr.Parent)
			}
			seen := map[string]struct{}{o.ID: {}}
			for cur := parent; cur.VisibilityRange != nil && cur.VisibilityRange.Parent != ""; {
				if _, loop := seen[cur.ID]; loop {
					return fieldErr(pp, "sceneformat: %s visibilityRange parent %q leads back to %q", where, vr.Parent, cur.ID)
				}
				seen[cur.ID] = struct{}{}
				next, ok := byID[cur.VisibilityRange.Parent]
				if !ok {
					break
				}
				cur = next
			}
		}
		if err := validateVisibilityParentsInList(o.Children, append(op, "children"), layer, byID); err != nil {
			return err
		}
	}
	return nil
}

// prefixVisibilityParentRefs prefixes visibilityRange parent IDs that name objects of an instanced scene when Resolve expands it.
func prefixVisibilityParentRefs(objs []ObjectDoc, prefix string, instIDs map[string]struct{}) {
	WalkObjects(objs, func(o, _ *ObjectDoc) bool {
		if o.VisibilityRange == nil || o.VisibilityRange.Parent == "" {
			return true
		}
		if _, ok := instIDs[o.VisibilityRange.Parent]; ok {
			o.VisibilityRange.Parent = prefix + "/" + o.VisibilityRange.Parent
		}
		return true
	})
}
