package resource

import (
	"fmt"
	"io/fs"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

// ShaderParams holds typed values passed to a custom material shader. Maps are keyed by the shader uniform name, and a name is used by one map only.
type ShaderParams struct {
	// Scalars holds float uniforms.
	Scalars map[string]float32 `yaml:"float,omitempty"`
	// Vec2 holds vec2 uniforms.
	Vec2 map[string][2]float32 `yaml:"vec2,omitempty"`
	// Vec3 holds vec3 uniforms.
	Vec3 map[string][3]float32 `yaml:"vec3,omitempty"`
	// Vec4 holds vec4 uniforms.
	Vec4 map[string][4]float32 `yaml:"vec4,omitempty"`
	// Colors holds color uniforms as CSS colors parsed with core.ParseColor.
	Colors map[string]string `yaml:"color,omitempty"`
	// Bools holds boolean uniforms for declarative shader graph materials (requires shaderGraph).
	Bools map[string]bool `yaml:"bool,omitempty"`
	// Textures holds texture uniforms: each an image path relative to the project root, or a mapping with path and colorSpace (srgb to sample the image decoded to linear light).
	Textures map[string]ShaderTexture `yaml:"texture,omitempty"`
	// TexturePrecision keeps more than 8 bits per channel for the texture parameters it names, so a 16-bit PNG or an OpenEXR data texture reaches the shader unquantised: half (TexturePrecisionHalf) or float (TexturePrecisionFloat). A texture it does not name is uploaded as 8-bit RGBA.
	TexturePrecision map[string]string `yaml:"texturePrecision,omitempty"`
}

// Texture precisions a material's params.texturePrecision may name.
const (
	// TexturePrecisionHalf uploads a 16-bit or float image as half floats (11 significant bits, values up to 65504 in magnitude) on every backend.
	TexturePrecisionHalf = "half"
	// TexturePrecisionFloat uploads a 16-bit or float image as 32-bit floats where the device has them, and as half floats elsewhere.
	TexturePrecisionFloat = "float"
)

// TextureMap names an optional image map and its scalar control.
type TextureMap struct {
	// Texture is the slash-separated path to the map's image, relative to the project root.
	Texture string `yaml:"texture"`
	// Scale scales a normal map's effect, 0 or more; nil is 1.
	Scale *float32 `yaml:"scale,omitempty"`
	// Strength scales an emission map's output, 0 or more; nil is 1.
	Strength *float32 `yaml:"strength,omitempty"`
	// Repeat wraps this map's texture coordinates outside [0, 1] when true and clamps them when false, so a tiling detail map and a clamped decal can share a material; nil takes the material's repeat.
	Repeat *bool `yaml:"repeat,omitempty"`
	// UVSet is the mesh UV set the map is sampled at, 0 (glTF TEXCOORD_0) or 1 (TEXCOORD_1); only normalMap and emissiveMap take it.
	UVSet int `yaml:"uvSet,omitempty" schema:"minimum=0,maximum=1"`
	// UV is the map's own scale, offset and rotation, replacing the material's uv for this map; only normalMap and emissiveMap take it.
	UV *UVTransform `yaml:"uv,omitempty"`
}

// UVTransform scales, rotates and offsets one map's texture coordinates, as glTF's KHR_texture_transform. One that changes nothing takes the material's uv.
type UVTransform struct {
	// Scale multiplies texture coordinates; [0, 0] is unset, which is [1, 1].
	Scale [2]float32 `yaml:"scale,flow,omitempty"`
	// Offset is added to texture coordinates after Scale and Rotation.
	Offset [2]float32 `yaml:"offset,flow,omitempty"`
	// Rotation turns the texture coordinates about their origin, in radians, as KHR_texture_transform's rotation.
	Rotation float32 `yaml:"rotation,omitempty"`
}

// TextureUV selects the UV set and transform of a map the material names by its path alone, such as texture.
type TextureUV struct {
	// UVSet is the mesh UV set the map is sampled at, 0 (glTF TEXCOORD_0) or 1 (TEXCOORD_1).
	UVSet int `yaml:"uvSet,omitempty" schema:"minimum=0,maximum=1"`
	// UVTransform is the map's own scale, offset and rotation.
	UVTransform `yaml:",inline"`
}

// Parallax layer counts a HeightMap takes when it leaves them unset, and the most it may ask for.
const (
	DefaultHeightMinLayers = 8
	DefaultHeightMaxLayers = 32
	MaxHeightLayers        = 128
)

// DefaultHeightScale is the relief depth a HeightMap without a scale carves, in texture repeats.
const DefaultHeightScale float32 = 0.05

// HeightMap names a parallax height map, red channel white for raised and black for deepest, and how deep and finely lit 3D shading carves it.
type HeightMap struct {
	// Texture is the slash-separated path to the map's image, relative to the project root.
	Texture string `yaml:"texture"`
	// Scale is the depth of the relief, 0 or more, in repeats of the textures it shifts (after uv.scale): 0.05 carves a twentieth of a tile deep; nil is DefaultHeightScale.
	Scale *float32 `yaml:"scale,omitempty"`
	// MinLayers is how many depth steps the relief is marched in when seen head on, from 1 through MaxHeightLayers; 0 is DefaultHeightMinLayers.
	MinLayers int `yaml:"minLayers,omitempty"`
	// MaxLayers is how many depth steps the relief is marched in at grazing angles, from MinLayers through MaxHeightLayers; 0 is DefaultHeightMaxLayers, or MinLayers when that is larger.
	MaxLayers int `yaml:"maxLayers,omitempty"`
}

// EffectiveScale returns Scale, DefaultHeightScale when it is nil.
func (h *HeightMap) EffectiveScale() float32 {
	if h == nil || h.Scale == nil {
		return DefaultHeightScale
	}
	return *h.Scale
}

// EffectiveLayers returns MinLayers and MaxLayers with their defaults filled in.
func (h *HeightMap) EffectiveLayers() (minLayers, maxLayers int) {
	minLayers, maxLayers = DefaultHeightMinLayers, DefaultHeightMaxLayers
	if h == nil {
		return minLayers, maxLayers
	}
	if h.MinLayers != 0 {
		minLayers = h.MinLayers
	}
	if h.MaxLayers != 0 {
		maxLayers = h.MaxLayers
	} else if minLayers > maxLayers {
		maxLayers = minLayers
	}
	return minLayers, maxLayers
}

// MaxTintColors is the most colours a TintMask takes, one per channel of its mask.
const MaxTintColors = 4

// TintMask recolours regions of a lit 3D surface's base color: each channel of the mask image (red, green, blue, alpha) weights how much the matching color tints a texel, so one greyscale base texture serves every team color, dye or paint.
type TintMask struct {
	// Texture is the slash-separated path, relative to the project root, to the RGBA mask image, read as linear data. A mask without an alpha channel reads alpha 1, so the fourth color then tints every texel.
	Texture string `yaml:"texture"`
	// Colors are up to MaxTintColors CSS colors parsed with core.ParseColor, sRGB converted to linear light, for the mask's red, green, blue and alpha regions in that order; a region without a color is left white (untinted), and the colors' alpha is ignored.
	Colors []string `yaml:"colors,omitempty,flow" schema:"maxItems=4"`
}

// ParsedColors returns the colors of the mask's four regions, opaque white for a region without a valid color.
func (t *TintMask) ParsedColors() [MaxTintColors]core.Color {
	var out [MaxTintColors]core.Color
	for i := range out {
		out[i] = core.RGB(0xffffff)
		if t == nil || i >= len(t.Colors) {
			continue
		}
		if c, err := core.ParseColor(t.Colors[i]); err == nil {
			out[i] = c
		}
	}
	return out
}

// DefaultDisplacementScale is the object-space height a DisplacementMap without a scale moves the surface between black and white.
const DefaultDisplacementScale float32 = 0.1

// DefaultDisplacementMidlevel is the map value at which a DisplacementMap without a midlevel leaves the surface where it is.
const DefaultDisplacementMidlevel float32 = 0.5

// DisplacementMap names a map that moves the surface itself, silhouette and shadows included, where a HeightMap only shifts its textures. The path tracer (pkg/render3d/lightbake) dices the mesh finely and displaces it; real-time rendering draws the surface undisplaced.
type DisplacementMap struct {
	// Texture is the slash-separated path to the map's image, relative to the project root; a 16-bit PNG avoids the terraces of an 8-bit one. Its red channel is the height along the smooth normal, unless Vector is set.
	Texture string `yaml:"texture"`
	// Scale is how far, in object-space units, the surface moves from map value 0 to 1; negative turns the relief inside out, and nil is DefaultDisplacementScale.
	Scale *float32 `yaml:"scale,omitempty"`
	// Midlevel is the map value that leaves the surface where it is; nil is DefaultDisplacementMidlevel.
	Midlevel *float32 `yaml:"midlevel,omitempty"`
	// Vector reads red, green and blue as movement along the tangent, bitangent and normal, the axes of a normal map, instead of a height. It cannot be combined with uv.triplanar.
	Vector bool `yaml:"vector,omitempty"`
}

// EffectiveScale returns Scale, DefaultDisplacementScale when it is nil.
func (d *DisplacementMap) EffectiveScale() float32 {
	if d == nil || d.Scale == nil {
		return DefaultDisplacementScale
	}
	return *d.Scale
}

// EffectiveMidlevel returns Midlevel, DefaultDisplacementMidlevel when it is nil.
func (d *DisplacementMap) EffectiveMidlevel() float32 {
	if d == nil || d.Midlevel == nil {
		return DefaultDisplacementMidlevel
	}
	return *d.Midlevel
}

// AlphaSettings controls alpha interpretation for a 3D material.
type AlphaSettings struct {
	// Mode is opaque, cutout, hash or blend. When omitted, 3D materials stay opaque unless baseColor alpha times opacity is below 1, in which case they blend.
	Mode string `yaml:"mode,omitempty"`
	// Cutoff is the alpha below which a cutout surface is discarded, from 0 to 1; nil is 0.5. Ignored when Mode is not cutout.
	Cutoff *float32 `yaml:"cutoff,omitempty"`
}

// DepthSettings controls depth testing and writes.
type DepthSettings struct {
	// Write is auto, on or off; empty is auto.
	Write string `yaml:"write,omitempty"`
	// Test turns depth testing on or off; nil is on.
	Test *bool `yaml:"test,omitempty"`
}

// ProceduralTexture describes a base color texture that is generated from the spec when the scene is built, instead of being read from an image file.
type ProceduralTexture struct {
	// Kind is checker, gradient or noise.
	Kind string `yaml:"kind"`
	// Size is the texture's width and height in pixels, a power of two from 16 through 2048; 0 is 256.
	Size int `yaml:"size,omitempty"`
	// Scale is the number of cells per side for checker, which must divide Size, or the base frequency per texture for noise; 0 is 8 for checker and 4 for noise. Gradient takes no scale.
	Scale float64 `yaml:"scale,omitempty"`
	// Colors are CSS colors in sRGB: exactly two for checker, two through eight evenly spaced ramp stops for gradient and noise.
	Colors []string `yaml:"colors"`
	// Seed selects the noise pattern; noise only.
	Seed uint64 `yaml:"seed,omitempty"`
	// Octaves is the number of noise layers, 1 through 8; 0 is 4. Noise only.
	Octaves int `yaml:"octaves,omitempty"`
	// Direction is horizontal, vertical or radial; empty is horizontal. Gradient only.
	Direction string `yaml:"direction,omitempty"`
}

// Resolved returns p with every unset field that has a default for p's kind filled in.
func (p ProceduralTexture) Resolved() ProceduralTexture {
	if p.Size == 0 {
		p.Size = 256
	}
	switch p.Kind {
	case "checker":
		if p.Scale == 0 {
			p.Scale = 8
		}
	case "noise":
		if p.Scale == 0 {
			p.Scale = 4
		}
		if p.Octaves == 0 {
			p.Octaves = 4
		}
	case "gradient":
		if p.Scale == 0 {
			p.Scale = 0 // normalize -0 to +0 for canonical cache keys
		}
		if p.Direction == "" {
			p.Direction = "horizontal"
		}
	}
	return p
}

// Validate checks the kind, the ranges, the color count for the kind and that each set field applies to the kind.
func (p *ProceduralTexture) Validate() error {
	if p == nil {
		return loaderr.Errorf("procedural", "pass a non-nil *resource.ProceduralTexture to Validate", "resource: nil procedural texture")
	}
	if p.Kind != "checker" && p.Kind != "gradient" && p.Kind != "noise" {
		return loaderr.Errorf("procedural.kind", "set kind to checker, gradient or noise", "resource: material procedural kind %q is unknown", p.Kind)
	}
	r := p.Resolved()
	if r.Size < 16 || r.Size > 2048 || r.Size&(r.Size-1) != 0 {
		return loaderr.Errorf("procedural.size", "set size to a power of two from 16 through 2048", "resource: material procedural size %d is not a power of two from 16 through 2048", r.Size)
	}
	switch p.Kind {
	case "checker":
		if r.Scale != math.Trunc(r.Scale) || r.Scale < 1 || r.Scale > float64(r.Size) || r.Size%int(r.Scale) != 0 {
			return loaderr.Errorf("procedural.scale", "set scale to a whole number of checker cells that divides size", "resource: material procedural checker scale %g does not divide size %d", r.Scale, r.Size)
		}
	case "noise":
		if math.IsNaN(r.Scale) || math.IsInf(r.Scale, 0) || r.Scale <= 0 {
			return loaderr.Errorf("procedural.scale", "set scale to a finite number above 0", "resource: material procedural noise scale %g must be finite and above 0", r.Scale)
		}
	case "gradient":
		if p.Scale != 0 {
			return loaderr.Errorf("procedural.scale", "remove scale: it applies only to checker and noise", "resource: material procedural scale applies only to checker and noise")
		}
	}
	if p.Kind == "checker" && len(p.Colors) != 2 {
		return loaderr.Errorf("procedural.colors", "set exactly two colors for a checker", "resource: material procedural checker has %d colors, want 2", len(p.Colors))
	}
	if p.Kind != "checker" && (len(p.Colors) < 2 || len(p.Colors) > 8) {
		return loaderr.Errorf("procedural.colors", "set two through eight colors", "resource: material procedural %s has %d colors, want 2 through 8", p.Kind, len(p.Colors))
	}
	for i, c := range p.Colors {
		if _, err := csscolor.Parse(c); err != nil {
			field := fmt.Sprintf("procedural.colors[%d]", i)
			return loaderr.Errorf(field, "set "+field+" to a valid CSS color such as #3a3a3a", "resource: material %s %q: %w", field, c, err)
		}
	}
	if p.Kind != "noise" {
		if p.Seed != 0 {
			return loaderr.Errorf("procedural.seed", "remove seed: it applies only to noise", "resource: material procedural seed applies only to noise")
		}
		if p.Octaves != 0 {
			return loaderr.Errorf("procedural.octaves", "remove octaves: they apply only to noise", "resource: material procedural octaves apply only to noise")
		}
	} else if r.Octaves < 1 || r.Octaves > 8 {
		return loaderr.Errorf("procedural.octaves", "set octaves from 1 through 8", "resource: material procedural octaves %d is not from 1 through 8", r.Octaves)
	}
	if p.Kind != "gradient" && p.Direction != "" {
		return loaderr.Errorf("procedural.direction", "remove direction: it applies only to gradient", "resource: material procedural direction applies only to gradient")
	}
	if p.Kind == "gradient" && !contains([]string{"horizontal", "vertical", "radial"}, r.Direction) {
		return loaderr.Errorf("procedural.direction", "set direction to horizontal, vertical or radial", "resource: material procedural direction %q is unknown", p.Direction)
	}
	return nil
}

// UVSettings controls texture coordinate scale, offset and triplanar sampling.
type UVSettings struct {
	// Scale multiplies texture coordinates; [0, 0] is unset.
	Scale [2]float32 `yaml:"scale,omitempty"`
	// Offset is added to texture coordinates after Scale.
	Offset [2]float32 `yaml:"offset,omitempty"`
	// Triplanar projects textures along the three object-space axes instead of reading texture coordinates.
	Triplanar bool `yaml:"triplanar,omitempty"`
}

// IsZero reports whether u sets nothing, so a material without UV settings writes no uv block. yaml.v3's omitempty never omits arrays such as Scale and Offset by itself.
func (u UVSettings) IsZero() bool { return u == UVSettings{} }

// The toon rim's edge a material file's toon block draws when it leaves rimThreshold and rimSmoothness unset: the 1 - N·V it is centered on and its softness on each side.
const (
	DefaultToonRimThreshold  float32 = 0.65
	DefaultToonRimSmoothness float32 = 0.04
)

// ToonSettings contains the optional toon shading controls.
type ToonSettings struct {
	// Bands is the number of lighting bands, 0 or more; 0 is unset.
	Bands float32 `yaml:"bands,omitempty"`
	// Rim is the rim light amount from 0 to 1.
	Rim float32 `yaml:"rim,omitempty"`
	// RimColor is a CSS color the rim light takes, times Rim; empty is white.
	RimColor string `yaml:"rimColor,omitempty"`
	// RimThreshold is the 1 - N·V the rim's edge is centered on, from 0 (the whole surface facing away from the view) to 1 (only the silhouette); nil is DefaultToonRimThreshold.
	RimThreshold *float32 `yaml:"rimThreshold,omitempty"`
	// RimSmoothness softens the rim's edge, in 1 - N·V on each side of RimThreshold, from 0 (hard) to 0.5; nil is DefaultToonRimSmoothness.
	RimSmoothness *float32 `yaml:"rimSmoothness,omitempty"`
	// RimLightingMix is how far the rim follows the scene's lighting, from 0, the same on every side, to 1, multiplied by the ambient light and the directional lights that reach the surface, so it goes dark where none does.
	RimLightingMix float32 `yaml:"rimLightingMix,omitempty"`
	// Ramp is the slash-separated path, relative to the project root, of an sRGB ramp image, such as a 256x1 gradient, that each light's share is read from instead of the bands: the color of its middle row at U = clamp(N·L, 0, 1), from its left end where the light grazes or misses the surface to its right end facing the light, always clamped. A cast shadow moves the lookup to the left end (softened by smoothness) and a face shadow map's lit share takes the place of N·L, so bands, threshold, shadowColor and shadowColorKeyOnly do not apply; empty draws bands.
	Ramp string `yaml:"ramp,omitempty"`
	// RampRange is the part of N·L Ramp covers: "lit", or empty, reads it at U = clamp(N·L, 0, 1), so every surface facing away from a light takes its left end; "full" reads it at U = N·L * 0.5 + 0.5, half-Lambert, so its left half shades the side facing away, from the opposite of the light to the terminator. Each light then adds its share there too.
	RampRange string `yaml:"rampRange,omitempty" schema:"enum=lit|full"`
	// Smoothness softens each edge between two bands, and the edge of a cast shadow, from 0 (hard steps) to 0.5 (a blend as wide as a band), measured in bands on each side of the edge.
	Smoothness float32 `yaml:"smoothness,omitempty"`
	// Threshold is the N·L at which the darkest band ends, from -1 up to but not including 1, the brighter bands sharing the rest of the range evenly; unset spaces every edge evenly, the first at 1/bands. 0 puts it on the terminator, where a light stops reaching the surface.
	Threshold *float32 `yaml:"threshold,omitempty"`
	// ShadowColor is a CSS color: the share of each light the darkest band, and a cast shadow, still receives, so shadows take a hue instead of only the ambient light; empty is black, no light.
	ShadowColor string `yaml:"shadowColor,omitempty"`
	// ShadowColorKeyOnly gives the ShadowColor share to the key light alone, the first directional light, so other lights, such as a back rim light, add nothing to a surface they do not reach; false gives it to every light.
	ShadowColorKeyOnly bool `yaml:"shadowColorKeyOnly,omitempty"`
	// Specular is a CSS color: a stepped highlight that moves with the view, times each light's color; empty draws none.
	Specular string `yaml:"specular,omitempty"`
	// SpecularSize is the highlight's size from 0 to 1; 0 is unset, drawing 0.5.
	SpecularSize float32 `yaml:"specularSize,omitempty"`
	// SpecularSmoothness softens the highlight's edge, from 0 (hard) to 0.5.
	SpecularSmoothness float32 `yaml:"specularSmoothness,omitempty"`
	// SpecularStrands draws the highlight as a band across hair strands that run along the object's local Y axis, an anime angel ring, instead of a spot.
	SpecularStrands bool `yaml:"specularStrands,omitempty"`
	// FaceShadow shades a face from an authored shadow threshold map instead of its normals; nil leaves the bands to N·L.
	FaceShadow *ToonFaceShadowSettings `yaml:"faceShadow,omitempty"`
}

// ToonFaceShadowSettings draws a toon face's shadow from a threshold map, as anime faces are, so the nose, lips and cheeks do not break the shadow into fragments as the light moves.
type ToonFaceShadowSettings struct {
	// Texture is the slash-separated path, relative to the project root, of the threshold map, read from its red channel as linear data: each texel holds the light's angle around the head's up axis, from 0 straight ahead to 1 straight behind, at which the point falls into shadow for a light on the head's right; a light on its left reads the map mirrored in U.
	Texture string `yaml:"texture"`
	// Forward is the direction the head faces, in the space of Node, or of the object's own node when Node is empty; unset, a glTF character's +Z.
	Forward *[3]float32 `yaml:"forward,omitempty"`
	// Right is the head's right-hand direction, in the same space as Forward and not parallel to it; unset, a glTF character's -X.
	Right *[3]float32 `yaml:"right,omitempty"`
	// Node names the node whose axes Forward and Right are given in, such as a skinned face's head bone: the nearest node of that name, searched below the node that draws the face, then below each of its ancestors.
	Node string `yaml:"node,omitempty"`
	// Smoothness softens the shadow's edge, in the map's units on each side of it, from 0 (hard) to 0.5.
	Smoothness float32 `yaml:"smoothness,omitempty"`
}

// isZero reports whether t sets nothing.
func (t ToonSettings) isZero() bool {
	return t.Threshold == nil && t.FaceShadow == nil && t.RimThreshold == nil && t.RimSmoothness == nil && t == ToonSettings{}
}

// EffectiveRimThreshold returns RimThreshold, DefaultToonRimThreshold when it is nil.
func (t ToonSettings) EffectiveRimThreshold() float32 {
	if t.RimThreshold == nil {
		return DefaultToonRimThreshold
	}
	return *t.RimThreshold
}

// EffectiveRimSmoothness returns RimSmoothness, DefaultToonRimSmoothness when it is nil.
func (t ToonSettings) EffectiveRimSmoothness() float32 {
	if t.RimSmoothness == nil {
		return DefaultToonRimSmoothness
	}
	return *t.RimSmoothness
}

// OutlineSettings controls the optional inverted-hull silhouette outline drawn around a 3D surface.
type OutlineSettings struct {
	// Color is a CSS color parsed with core.ParseColor (sRGB); empty is opaque black (#000000), and alpha 0 disables the outline.
	Color string `yaml:"color,omitempty"`
	// Width is the outline thickness, finite and greater than 0: in pixels at the render target's height when Space is "screen" (the default), or in world units when Space is "world".
	Width float32 `yaml:"width"`
	// Space selects "screen" (width in pixels at the render target's height, default when empty) or "world" (width in world units).
	Space string `yaml:"space,omitempty"`
	// WidthVertexChannel scales Width at each vertex by one channel of the mesh's vertex colors (a glTF model's COLOR_0): "r", "g", "b" or "a"; empty is none. Where it is 0 the surface draws no outline, which hides lines along seams and creases.
	WidthVertexChannel string `yaml:"widthVertexChannel,omitempty"`
	// WidthMap scales Width at each vertex by one channel of an image sampled at the vertex's texture coordinates.
	WidthMap OutlineWidthMap `yaml:"widthMap,omitempty"`
}

// OutlineWidthMap names the image an outline's width is scaled by, such as MToon's outlineWidthMultiplyTexture.
type OutlineWidthMap struct {
	// Texture is the slash-separated path to the image, relative to the project root, read as linear data; empty is none.
	Texture string `yaml:"texture,omitempty"`
	// Channel is the image channel read: "r" (the default when empty), "g", "b" or "a".
	Channel string `yaml:"channel,omitempty"`
}

// EffectiveChannel returns Channel, or "r" when it is empty.
func (w OutlineWidthMap) EffectiveChannel() string {
	if w.Channel == "" {
		return "r"
	}
	return w.Channel
}

// EffectiveColor returns the parsed outline color, opaque black when Color is empty or invalid.
func (o *OutlineSettings) EffectiveColor() core.Color {
	if o == nil || o.Color == "" {
		return core.RGB(0x000000)
	}
	c, err := csscolor.Parse(o.Color)
	if err != nil {
		return core.RGB(0x000000)
	}
	return c
}

// EffectiveSpace returns Space, or "screen" when it is empty.
func (o *OutlineSettings) EffectiveSpace() string {
	if o == nil || o.Space == "" {
		return "screen"
	}
	return o.Space
}

// RimSettings contains the optional view-edge rim lighting controls for a lit 3D material.
type RimSettings struct {
	// Amount is the rim light intensity from 0 to 1.
	Amount float32 `yaml:"amount,omitempty"`
	// Tint blends the rim color from white (0) to the surface's base color (1), from 0 to 1.
	Tint float32 `yaml:"tint,omitempty"`
}

// BacklightSettings contains the optional thin-surface back-face lighting controls for a lit 3D material.
type BacklightSettings struct {
	// Color is a CSS color parsed with core.ParseColor (sRGB converted to linear light); empty is none.
	Color string `yaml:"color,omitempty"`
	// Strength scales the backlight color, 0 or more; nil is 1.
	Strength *float32 `yaml:"strength,omitempty"`
}

// EffectiveStrength returns Strength, 1 when it is nil.
func (b *BacklightSettings) EffectiveStrength() float32 {
	if b == nil || b.Strength == nil {
		return 1
	}
	return *b.Strength
}

// ParsedColor returns the parsed backlight color and whether one is set.
func (b *BacklightSettings) ParsedColor() (core.Color, bool) {
	if b == nil || b.Color == "" {
		return 0, false
	}
	c, err := csscolor.Parse(b.Color)
	if err != nil {
		return 0, false
	}
	return c, true
}

// AnisotropySettings contains the optional anisotropic specular highlight controls for a lit 3D material.
type AnisotropySettings struct {
	// Strength controls specular elongation along the surface tangent (-1 to 1); 0 is isotropic.
	Strength float32 `yaml:"strength,omitempty"`
	// Rotation rotates the tangent direction in the surface plane, in radians, as KHR_materials_anisotropy's anisotropyRotation.
	Rotation float32 `yaml:"rotation,omitempty"`
	// Map is an optional linear image whose red and green hold the highlight direction in tangent space and whose blue multiplies Strength, as glTF's anisotropyTexture.
	Map *TextureMap `yaml:"map,omitempty"`
}

// SpecularSettings contains the optional dielectric specular control of a lit 3D material, as glTF's KHR_materials_specular.
type SpecularSettings struct {
	// Factor is the strength of the dielectric specular reflection, from 0 to 1; nil is 1.
	Factor *float32 `yaml:"factor,omitempty" schema:"minimum=0,maximum=1"`
	// Color is a CSS color (sRGB converted to linear light) that tints the dielectric reflection seen head-on; empty is white.
	Color string `yaml:"color,omitempty"`
	// Map is an optional linear image whose alpha multiplies Factor, as glTF's specularTexture.
	Map *TextureMap `yaml:"map,omitempty"`
	// ColorMap is an optional sRGB image whose RGB multiplies Color, as glTF's specularColorTexture.
	ColorMap *TextureMap `yaml:"colorMap,omitempty"`
}

// EffectiveFactor returns Factor, 1 when it is nil.
func (s *SpecularSettings) EffectiveFactor() float32 {
	if s == nil || s.Factor == nil {
		return 1
	}
	return *s.Factor
}

// ParsedColor returns the parsed specular color, white when it is empty or invalid.
func (s *SpecularSettings) ParsedColor() core.Color {
	if s == nil {
		return core.RGB(0xFFFFFF)
	}
	return parsedColorOrWhite(s.Color)
}

// VolumeSettings contains the optional interior of a transmissive 3D material, as glTF's KHR_materials_volume.
type VolumeSettings struct {
	// Thickness is the depth of the volume beneath the surface, in mesh units, 0 or more; 0 is a thin surface.
	Thickness float32 `yaml:"thickness,omitempty" schema:"minimum=0"`
	// ThicknessMap is an optional linear image whose green channel multiplies Thickness, as glTF's thicknessTexture.
	ThicknessMap *TextureMap `yaml:"thicknessMap,omitempty"`
	// AttenuationColor is the CSS color (sRGB converted to linear light) white light turns after AttenuationDistance; empty is white.
	AttenuationColor string `yaml:"attenuationColor,omitempty"`
	// AttenuationDistance is how far light travels inside before it takes AttenuationColor, in world units, more than 0; nil absorbs nothing.
	AttenuationDistance *float32 `yaml:"attenuationDistance,omitempty" schema:"exclusiveMinimum=0"`
}

// ParsedAttenuationColor returns the parsed attenuation color, white when it is empty or invalid.
func (v *VolumeSettings) ParsedAttenuationColor() core.Color {
	if v == nil {
		return core.RGB(0xFFFFFF)
	}
	return parsedColorOrWhite(v.AttenuationColor)
}

func parsedColorOrWhite(s string) core.Color {
	if s == "" {
		return core.RGB(0xFFFFFF)
	}
	c, err := csscolor.Parse(s)
	if err != nil {
		return core.RGB(0xFFFFFF)
	}
	return c
}

// DefaultSheenRoughness is the roughness of a sheen block that leaves it unset.
const DefaultSheenRoughness float32 = 0.5

// SheenSettings contains the optional sheen layer of a lit 3D material: the soft glow at grazing angles of velvet, felt, feathers and fur, shaded as glTF's KHR_materials_sheen.
type SheenSettings struct {
	// Color is a CSS color parsed with core.ParseColor (sRGB converted to linear light); empty is white.
	Color string `yaml:"color,omitempty"`
	// Strength scales the sheen color, from 0 to 1; nil is 1.
	Strength *float32 `yaml:"strength,omitempty"`
	// Roughness is the sheen roughness from 0 to 1, from a tight rim (0) to a broad haze (1); nil is DefaultSheenRoughness.
	Roughness *float32 `yaml:"roughness,omitempty"`
	// ColorMap is an optional sRGB image whose RGB multiplies the sheen color, as glTF's sheenColorTexture, such as a fabric's woven pattern.
	ColorMap *TextureMap `yaml:"colorMap,omitempty"`
	// RoughnessMap is an optional linear image whose alpha multiplies the sheen roughness, as glTF's sheenRoughnessTexture.
	RoughnessMap *TextureMap `yaml:"roughnessMap,omitempty"`
}

// EffectiveStrength returns Strength, 1 when it is nil.
func (s *SheenSettings) EffectiveStrength() float32 {
	if s == nil || s.Strength == nil {
		return 1
	}
	return *s.Strength
}

// EffectiveRoughness returns Roughness, DefaultSheenRoughness when it is nil.
func (s *SheenSettings) EffectiveRoughness() float32 {
	if s == nil || s.Roughness == nil {
		return DefaultSheenRoughness
	}
	return *s.Roughness
}

// SubsurfaceSettings contains the optional subsurface scattering of a lit 3D material, for skin, wax, fruit and leaves: a fraction of the diffuse light enters the surface and comes back tinted and spread, imported and exported as glTF's KHR_materials_diffuse_transmission and KHR_materials_volume.
type SubsurfaceSettings struct {
	// Amount is the fraction of diffuse light that scatters, from 0 to 1.
	Amount float32 `yaml:"amount,omitempty"`
	// Color is a CSS color tinting the scattered light, parsed with core.ParseColor (sRGB converted to linear light); empty is white.
	Color string `yaml:"color,omitempty"`
	// Radius is how far light travels under the surface, in scene units, 0 or more, kept as glTF's KHR_materials_volume attenuationDistance: 0 is a thin surface such as a leaf or paper, which passes the scattered light to its other side, and above 0 a solid one, whose scattered light wraps past the edge of the lit side.
	Radius float32 `yaml:"radius,omitempty"`
}

// MaxMaterialProbeSamples is the largest samples value of a bevel or ambientOcclusion block.
const MaxMaterialProbeSamples = 128

// BevelSettings contains the optional bevel of a 3D material: path-traced renders (lightbake.RenderCamera) round the shading normal near the object's edges, as Cycles' Bevel node does, without changing the geometry or its silhouette. Rasterized rendering ignores it.
type BevelSettings struct {
	// Radius is how far from an edge the rounding reaches, in scene units, 0 or more; 0 disables it.
	Radius float32 `yaml:"radius,omitempty"`
	// Samples is the number of probe rays per shaded point, up to MaxMaterialProbeSamples; 0 uses the renderer's default.
	Samples int `yaml:"samples,omitempty"`
}

// AmbientOcclusionSettings contains the optional ambient occlusion input of a 3D material: path-traced renders (lightbake.RenderCamera) mix the base color toward Color where geometry is near, to darken creases or mask them with another color. Rasterized rendering ignores it.
type AmbientOcclusionSettings struct {
	// Radius is how far away geometry still occludes a point, in scene units, 0 or more; 0 disables it.
	Radius float32 `yaml:"radius,omitempty"`
	// Strength is how much of the base color a fully occluded point loses to Color, from 0 to 1; nil is 1.
	Strength *float32 `yaml:"strength,omitempty"`
	// Color is a CSS color parsed with core.ParseColor (sRGB converted to linear light) that occluded points take; empty is black, which darkens them.
	Color string `yaml:"color,omitempty"`
	// Samples is the number of occlusion rays per shaded point, up to MaxMaterialProbeSamples; 0 uses the renderer's default.
	Samples int `yaml:"samples,omitempty"`
}

// EffectiveStrength returns Strength, 1 when it is nil.
func (a *AmbientOcclusionSettings) EffectiveStrength() float32 {
	if a == nil || a.Strength == nil {
		return 1
	}
	return *a.Strength
}

// ParsedColor returns the parsed color of occluded points, black when Color is empty or invalid.
func (a *AmbientOcclusionSettings) ParsedColor() core.Color {
	if a != nil && a.Color != "" {
		if c, err := core.ParseColor(a.Color); err == nil {
			return c
		}
	}
	return core.RGB(0x000000)
}

// parsedOrWhite returns the parsed CSS color c, opaque white when c is empty or invalid.
func parsedOrWhite(c string) core.Color {
	if c == "" {
		return core.RGB(0xffffff)
	}
	parsed, err := csscolor.Parse(c)
	if err != nil {
		return core.RGB(0xffffff)
	}
	return parsed
}

// ParsedColor returns the parsed sheen color, white when Color is empty.
func (s *SheenSettings) ParsedColor() core.Color {
	if s == nil {
		return core.RGB(0xffffff)
	}
	return parsedOrWhite(s.Color)
}

// ParsedColor returns the parsed subsurface color, white when Color is empty.
func (s *SubsurfaceSettings) ParsedColor() core.Color {
	if s == nil {
		return core.RGB(0xffffff)
	}
	return parsedOrWhite(s.Color)
}

// LayerMap is one of a material's optional layer maps and the YAML path of its block.
type LayerMap struct {
	// Path is the map's YAML keys, such as sheen, colorMap.
	Path []string
	Map  *TextureMap
}

// LayerMaps lists the maps m sets on its clearcoat, transmission, sheen, anisotropy, specular and volume layers.
func (m *Material) LayerMaps() []LayerMap {
	all := []LayerMap{{[]string{"clearcoatMap"}, m.ClearcoatMap}, {[]string{"clearcoatRoughnessMap"}, m.ClearcoatRoughnessMap}, {[]string{"clearcoatNormalMap"}, m.ClearcoatNormalMap}, {[]string{"transmissionMap"}, m.TransmissionMap}}
	if s := m.Sheen; s != nil {
		all = append(all, LayerMap{[]string{"sheen", "colorMap"}, s.ColorMap}, LayerMap{[]string{"sheen", "roughnessMap"}, s.RoughnessMap})
	}
	if a := m.Anisotropy; a != nil {
		all = append(all, LayerMap{[]string{"anisotropy", "map"}, a.Map})
	}
	if s := m.Specular; s != nil {
		all = append(all, LayerMap{[]string{"specular", "map"}, s.Map}, LayerMap{[]string{"specular", "colorMap"}, s.ColorMap})
	}
	if v := m.Volume; v != nil {
		all = append(all, LayerMap{[]string{"volume", "thicknessMap"}, v.ThicknessMap})
	}
	return slices.DeleteFunc(all, func(l LayerMap) bool { return l.Map == nil })
}

// maxDepthLayer is the largest magnitude Material.DepthLayer takes, render3d.MaxDepthLayer.
const maxDepthLayer = 16

// Material describes how a surface draws: its color and texture, how opaque it is and how it blends with what is beneath. 2D sprites use Opacity and Blend; 3D renderers also read the PBR fields.
type Material struct {
	Header `yaml:",inline"`
	// Name is an optional human-readable name.
	Name string `yaml:"name,omitempty"`
	// BaseColor is a CSS color parsed with core.ParseColor; empty is opaque white.
	BaseColor string `yaml:"baseColor,omitempty"`
	// Texture is an optional slash-separated path to the surface's image, relative to the project root.
	Texture string `yaml:"texture,omitempty"`
	// TextureUV optionally gives Texture or Procedural its own UV set, scale, offset and rotation in place of UV's; a 3D renderer reads it.
	TextureUV *TextureUV `yaml:"textureUV,omitempty"`
	// Procedural optionally generates the base color texture from a spec instead of reading an image; it may not be combined with Texture or Shader.
	Procedural *ProceduralTexture `yaml:"procedural,omitempty"`
	// Opacity multiplies the alpha of everything drawn with the material, from 0 to 1; nil is 1.
	Opacity *float32 `yaml:"opacity,omitempty"`
	// Blend is how the surface mixes with what is beneath (see BlendModes); empty is "sourceOver". 2D sprites draw every mode; in 3D, scenemodel draws "lighter", "multiply" and "screen" in the transparent pass and every other mode as alpha blending.
	Blend string `yaml:"blend,omitempty"`
	// Metallic is the PBR metalness from 0 to 1.
	Metallic float32 `yaml:"metallic,omitempty"`
	// Clearcoat is the clearcoat layer strength from 0 to 1.
	Clearcoat float32 `yaml:"clearcoat,omitempty"`
	// ClearcoatRoughness is the clearcoat layer roughness from 0 to 1.
	ClearcoatRoughness float32 `yaml:"clearcoatRoughness,omitempty"`
	// ClearcoatMap is an optional linear image whose red channel multiplies Clearcoat, as glTF's clearcoatTexture, such as a car paint's flake or wear mask.
	ClearcoatMap *TextureMap `yaml:"clearcoatMap,omitempty"`
	// ClearcoatRoughnessMap is an optional linear image whose green channel multiplies ClearcoatRoughness, as glTF's clearcoatRoughnessTexture.
	ClearcoatRoughnessMap *TextureMap `yaml:"clearcoatRoughnessMap,omitempty"`
	// ClearcoatNormalMap is an optional tangent-space normal map that bends only the clearcoat layer, as glTF's clearcoatNormalTexture; its scale is the normal scale.
	ClearcoatNormalMap *TextureMap `yaml:"clearcoatNormalMap,omitempty"`
	// Roughness is the PBR roughness from 0 to 1; nil is 1.
	Roughness *float32 `yaml:"roughness,omitempty"`
	// Transmission is the fraction of light transmitted through the surface, from 0 to 1.
	Transmission float32 `yaml:"transmission,omitempty"`
	// TransmissionMap is an optional linear image whose red channel multiplies Transmission, as glTF's transmissionTexture.
	TransmissionMap *TextureMap `yaml:"transmissionMap,omitempty"`
	// IOR is the index of refraction; zero uses the renderer default (1.5), otherwise it must be at least 1.
	IOR float32 `yaml:"ior,omitempty"`
	// Emissive is an optional CSS color the surface gives off; empty is none.
	Emissive string `yaml:"emissive,omitempty"`
	// EmissiveStrength multiplies Emissive and the emission map's output, 0 or more, as glTF's KHR_materials_emissive_strength does, so a surface can glow brighter than 1 per channel without a texture; nil is 1.
	EmissiveStrength *float32 `yaml:"emissiveStrength,omitempty" schema:"minimum=0"`
	// DoubleSided draws a 3D surface's back faces too.
	DoubleSided bool `yaml:"doubleSided,omitempty"`
	// Unlit draws a 3D surface in its base color without lighting.
	Unlit bool `yaml:"unlit,omitempty"`
	// Shader is an optional slash-separated path, relative to the project root, to a custom .wgsl or .kage shader; a material that sets it may not set ShaderGraph or the built-in PBR fields (texture, procedural, metallic, clearcoat, clearcoatRoughness, clearcoatMap, clearcoatRoughnessMap, clearcoatNormalMap, roughness, transmission, transmissionMap, ior, emissive, emissiveStrength, unlit, the maps, heightMap, displacement, tintMask, shading, toon, outline, rim, backlight, anisotropy, specular, volume, sheen, subsurface, bevel, ambientOcclusion, vertexColors and depthLayer).
	Shader string `yaml:"shader,omitempty"`
	// ShaderGraph is an optional slash-separated path, relative to the project root, to a declarative *.shadergraph.yaml file; a material that sets it may not set Shader or the built-in PBR fields listed on Shader, and may pass parameter overrides through Params.
	ShaderGraph string `yaml:"shaderGraph,omitempty"`
	// Params contains typed values for Shader or ShaderGraph uniforms; it requires Shader or ShaderGraph.
	Params ShaderParams `yaml:"params,omitempty"`
	// VertexInputs lists the extra mesh vertex attributes a .wgsl Shader reads, in order, at @location(3) onward after position, normal and UV0: uv1 (vec2<f32>, glTF TEXCOORD_1), color0 (vec4<f32>, linear COLOR_0), joints0 (vec4<u32>), weights0 (vec4<f32>) or custom:_NAME (vec4<f32>, a glTF custom attribute); at most 8, each once, and it requires a .wgsl Shader.
	VertexInputs []string `yaml:"vertexInputs,omitempty"`
	// NormalMap is an optional tangent-space normal map.
	NormalMap *TextureMap `yaml:"normalMap,omitempty"`
	// ORMMap is an optional occlusion-roughness-metallic map.
	ORMMap string `yaml:"ormMap,omitempty"`
	// ORMMapUV optionally gives ORMMap its own UV set, scale, offset and rotation in place of UV's.
	ORMMapUV *TextureUV `yaml:"ormMapUV,omitempty"`
	// MetallicMap is an optional separate metallic map.
	MetallicMap string `yaml:"metallicMap,omitempty"`
	// RoughnessMap is an optional separate roughness map.
	RoughnessMap string `yaml:"roughnessMap,omitempty"`
	// EmissiveMap is an optional emission map and strength.
	EmissiveMap *TextureMap `yaml:"emissiveMap,omitempty"`
	// HeightMap is an optional parallax height map that lit 3D shading shifts every texture lookup by, so bricks, cobbles and planks show depth at grazing angles.
	HeightMap *HeightMap `yaml:"heightMap,omitempty"`
	// TintMask optionally recolours regions of a lit 3D surface's base color by a channel-packed mask and up to four colors.
	TintMask *TintMask `yaml:"tintMask,omitempty"`
	// Displacement is an optional map that moves the surface itself in path-traced renders.
	Displacement *DisplacementMap `yaml:"displacement,omitempty"`
	// Alpha selects opaque, cutout, hash or blend alpha handling.
	Alpha AlphaSettings `yaml:"alpha,omitempty"`
	// Cull selects back, front or no face culling.
	Cull string `yaml:"cull,omitempty"`
	// Depth controls depth writes and testing.
	Depth DepthSettings `yaml:"depth,omitempty"`
	// DepthLayer draws a 3D surface that lies on another one, such as a decal, road marking or rug, above it without z-fighting at any camera distance: a positive layer pulls the surface's depth toward the camera by a step that stays a few depth-buffer units at every distance, a negative one pushes it away, and 0 leaves it unchanged. It is a finite number in [-16, 16]; a glTF material's extras.depthLayer sets the same layer on a model.
	DepthLayer float32 `yaml:"depthLayer,omitempty" schema:"minimum=-16,maximum=16"`
	// UV controls scale, offset and triplanar projection.
	UV UVSettings `yaml:"uv,omitempty"`
	// Filter is the texture filter: nearest, linear, nearestMipmap or linearMipmap.
	Filter string `yaml:"filter,omitempty"`
	// Repeat wraps texture coordinates outside [0, 1] when true and clamps them when false; nil keeps the renderer's default.
	Repeat *bool `yaml:"repeat,omitempty"`
	// VertexColors multiplies vertex colors into the base color.
	VertexColors bool `yaml:"vertexColors,omitempty"`
	// Shading selects pbr, unlit or toon shading.
	Shading string `yaml:"shading,omitempty"`
	// Toon holds the toon shading controls.
	Toon ToonSettings `yaml:"toon,omitempty"`
	// Outline configures an optional inverted-hull silhouette outline drawn around 3D surfaces.
	Outline *OutlineSettings `yaml:"outline,omitempty"`
	// Rim holds optional view-edge rim lighting controls for lit 3D surfaces.
	Rim *RimSettings `yaml:"rim,omitempty"`
	// Backlight holds optional thin-surface back-face lighting controls for lit 3D surfaces.
	Backlight *BacklightSettings `yaml:"backlight,omitempty"`
	// Anisotropy holds optional anisotropic specular highlight controls for lit 3D surfaces.
	Anisotropy *AnisotropySettings `yaml:"anisotropy,omitempty"`
	// Specular holds optional dielectric specular strength and tint for lit 3D surfaces.
	Specular *SpecularSettings `yaml:"specular,omitempty"`
	// Volume holds the optional thickness and absorption of a transmissive 3D surface.
	Volume *VolumeSettings `yaml:"volume,omitempty"`
	// Sheen holds an optional sheen layer for lit 3D surfaces.
	Sheen *SheenSettings `yaml:"sheen,omitempty"`
	// Subsurface holds optional subsurface scattering for lit 3D surfaces.
	Subsurface *SubsurfaceSettings `yaml:"subsurface,omitempty"`
	// Bevel holds optional rounded edges for path-traced 3D surfaces.
	Bevel *BevelSettings `yaml:"bevel,omitempty"`
	// AmbientOcclusion holds an optional ray-traced occlusion tint of the base color for path-traced 3D surfaces.
	AmbientOcclusion *AmbientOcclusionSettings `yaml:"ambientOcclusion,omitempty"`
	// NoFog skips scene fog attenuation on this material.
	NoFog bool `yaml:"noFog,omitempty"`
	// NoToneMap skips tone mapping on this material while preserving sRGB/linear encoding.
	NoToneMap bool `yaml:"noToneMap,omitempty"`
	// FlatShading computes geometric face normals per fragment instead of interpolated vertex normals.
	FlatShading bool `yaml:"flatShading,omitempty"`
	// Dithering applies 8-bit output debanding before final quantization.
	Dithering bool `yaml:"dithering,omitempty"`
}

var blendModes = map[string]core.CompositeOp{
	"sourceOver":      core.CompositeSourceOver,
	"sourceIn":        core.CompositeSourceIn,
	"sourceOut":       core.CompositeSourceOut,
	"sourceAtop":      core.CompositeSourceAtop,
	"destinationOver": core.CompositeDestinationOver,
	"destinationIn":   core.CompositeDestinationIn,
	"destinationOut":  core.CompositeDestinationOut,
	"destinationAtop": core.CompositeDestinationAtop,
	"lighter":         core.CompositeLighter,
	"copy":            core.CompositeCopy,
	"xor":             core.CompositeXor,
	"multiply":        core.CompositeMultiply,
	"screen":          core.CompositeScreen,
	"overlay":         core.CompositeOverlay,
	"darken":          core.CompositeDarken,
	"lighten":         core.CompositeLighten,
	"colorDodge":      core.CompositeColorDodge,
	"colorBurn":       core.CompositeColorBurn,
	"hardLight":       core.CompositeHardLight,
	"softLight":       core.CompositeSoftLight,
	"difference":      core.CompositeDifference,
	"exclusion":       core.CompositeExclusion,
	"hue":             core.CompositeHue,
	"saturation":      core.CompositeSaturation,
	"color":           core.CompositeColor,
	"luminosity":      core.CompositeLuminosity,
}

// BlendModes returns the names Material.Blend accepts, sorted: the canvas composite operations in camel case, such as "sourceOver", "multiply" and "lighter".
func BlendModes() []string {
	names := make([]string, 0, len(blendModes))
	for name := range blendModes {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Kind returns KindMaterial.
func (m *Material) Kind() Kind { return KindMaterial }

// Validate checks the header, colors, ranges and blend mode.
func (m *Material) Validate() error {
	if m == nil {
		return loaderr.Errorf("", "pass a non-nil *resource.Material to Validate", "resource: nil material")
	}
	if err := m.Header.validate(KindMaterial); err != nil {
		return err
	}
	if m.Procedural != nil {
		if m.Texture != "" {
			return loaderr.Errorf("procedural", "remove texture or procedural: a material takes its base color texture from one of them", "resource: material procedural cannot be combined with texture")
		}
		if err := m.Procedural.Validate(); err != nil {
			return err
		}
	}
	if m.Shader != "" && m.ShaderGraph != "" {
		return loaderr.Errorf("shaderGraph", "remove shader or shaderGraph: a material uses one custom shader source", "resource: material shader and shaderGraph cannot both be set")
	}
	if m.Shader != "" || m.ShaderGraph != "" {
		if m.Shader != "" {
			if !fs.ValidPath(m.Shader) || m.Shader == "." || filepath.Ext(m.Shader) != ".wgsl" && filepath.Ext(m.Shader) != ".kage" {
				return loaderr.Errorf("shader", "set shader to a project-relative .wgsl or .kage path", "resource: material shader %q is invalid", m.Shader)
			}
			if len(m.Params.Bools) > 0 {
				return loaderr.Errorf("params.bool", "remove params.bool or use shaderGraph: bool parameters are only supported by shaderGraph materials", "resource: material params.bool requires shaderGraph")
			}
		} else {
			if !fs.ValidPath(m.ShaderGraph) || m.ShaderGraph == "." || (!strings.HasSuffix(m.ShaderGraph, ".shadergraph.yaml") && !strings.HasSuffix(m.ShaderGraph, ".shadergraph.yml")) {
				return loaderr.Errorf("shaderGraph", "set shaderGraph to a project-relative *.shadergraph.yaml path", "resource: material shaderGraph %q is invalid", m.ShaderGraph)
			}
		}
		shaderField := "shader"
		if m.ShaderGraph != "" {
			shaderField = "shaderGraph"
		}
		for _, f := range []struct {
			name string
			set  bool
		}{
			{"texture", m.Texture != ""}, {"procedural", m.Procedural != nil}, {"metallic", m.Metallic != 0}, {"clearcoat", m.Clearcoat != 0}, {"clearcoatRoughness", m.ClearcoatRoughness != 0}, {"roughness", m.Roughness != nil}, {"transmission", m.Transmission != 0}, {"ior", m.IOR != 0}, {"emissive", m.Emissive != ""}, {"emissiveStrength", m.EmissiveStrength != nil}, {"unlit", m.Unlit},
			{"clearcoatMap", m.ClearcoatMap != nil}, {"clearcoatRoughnessMap", m.ClearcoatRoughnessMap != nil}, {"clearcoatNormalMap", m.ClearcoatNormalMap != nil}, {"textureUV", m.TextureUV != nil}, {"ormMapUV", m.ORMMapUV != nil}, {"transmissionMap", m.TransmissionMap != nil},
			{"normalMap", m.NormalMap != nil}, {"ormMap", m.ORMMap != ""}, {"metallicMap", m.MetallicMap != ""}, {"roughnessMap", m.RoughnessMap != ""}, {"emissiveMap", m.EmissiveMap != nil}, {"heightMap", m.HeightMap != nil}, {"displacement", m.Displacement != nil}, {"tintMask", m.TintMask != nil},
			{"vertexColors", m.VertexColors}, {"depthLayer", m.DepthLayer != 0}, {"shading", m.Shading != ""}, {"toon", !m.Toon.isZero()}, {"outline", m.Outline != nil},
			{"rim", m.Rim != nil}, {"backlight", m.Backlight != nil}, {"anisotropy", m.Anisotropy != nil}, {"specular", m.Specular != nil}, {"volume", m.Volume != nil}, {"sheen", m.Sheen != nil}, {"subsurface", m.Subsurface != nil},
			{"bevel", m.Bevel != nil}, {"ambientOcclusion", m.AmbientOcclusion != nil},
		} {
			if f.set {
				return loaderr.Errorf(f.name, "remove "+f.name+" or "+shaderField+": a "+shaderField+" material passes its values through params", "resource: material %s cannot be combined with the built-in field %s", shaderField, f.name)
			}
		}
		if len(m.VertexInputs) > 0 && filepath.Ext(m.Shader) != ".wgsl" {
			return loaderr.Errorf("vertexInputs", "remove vertexInputs or use a .wgsl shader: only WGSL vertex stages can declare extra vertex inputs", "resource: material vertexInputs require a .wgsl shader")
		}
	} else if !m.Params.isZero() {
		return loaderr.Errorf("params", "set shader or shaderGraph to the shader the params are for, or remove params", "resource: material params require shader or shaderGraph")
	} else if len(m.VertexInputs) > 0 {
		return loaderr.Errorf("vertexInputs", "set shader to the .wgsl shader that reads the inputs, or remove vertexInputs", "resource: material vertexInputs require shader")
	}
	if err := validateVertexInputs(m.VertexInputs); err != nil {
		return err
	}
	if m.BaseColor != "" {
		if _, err := csscolor.Parse(m.BaseColor); err != nil {
			return loaderr.Errorf("baseColor", "set baseColor to a valid CSS color such as #ffffff or rgba(255, 255, 255, 1)", "resource: material baseColor %q: %w", m.BaseColor, err)
		}
	}
	if m.Emissive != "" {
		if _, err := csscolor.Parse(m.Emissive); err != nil {
			return loaderr.Errorf("emissive", "set emissive to a valid CSS color such as #ff4400", "resource: material emissive %q: %w", m.Emissive, err)
		}
	}
	if m.EmissiveStrength != nil {
		if err := checkNonNegative("emissiveStrength", "material emissive strength", *m.EmissiveStrength); err != nil {
			return err
		}
	}
	if m.Texture != "" && (!fs.ValidPath(m.Texture) || m.Texture == ".") {
		return loaderr.Errorf("texture", "set texture to a slash-separated path relative to the project root", "resource: material texture %q must be a slash-separated path relative to the project root", m.Texture)
	}
	if m.Opacity != nil {
		if err := checkUnit("opacity", "material opacity", *m.Opacity); err != nil {
			return err
		}
	}
	if m.Blend != "" {
		if _, ok := blendModes[m.Blend]; !ok {
			return loaderr.Errorf("blend", "set blend to a known blend mode such as sourceOver, multiply, screen, or lighter", "resource: material blend %q is not one of %v", m.Blend, BlendModes())
		}
	}
	if err := checkUnit("metallic", "material metallic", m.Metallic); err != nil {
		return err
	}
	if err := checkUnit("clearcoat", "material clearcoat", m.Clearcoat); err != nil {
		return err
	}
	if err := checkUnit("clearcoatRoughness", "material clearcoat roughness", m.ClearcoatRoughness); err != nil {
		return err
	}
	if err := checkUnit("transmission", "material transmission", m.Transmission); err != nil {
		return err
	}
	if m.IOR != 0 && (m.IOR < 1 || !isFinite(m.IOR)) {
		return loaderr.Errorf("ior", "set material ior to 0 (the default) or a finite number at least 1", "resource: material ior %v must be 0 or at least 1", m.IOR)
	}
	if m.Roughness != nil {
		if err := checkUnit("roughness", "material roughness", *m.Roughness); err != nil {
			return err
		}
	}
	if err := m.Params.validate(); err != nil {
		return err
	}
	for _, f := range []struct{ field, path string }{{"ormMap", m.ORMMap}, {"metallicMap", m.MetallicMap}, {"roughnessMap", m.RoughnessMap}} {
		if f.path != "" && (!fs.ValidPath(f.path) || f.path == ".") {
			return loaderr.Errorf(f.field, "set a slash-separated texture path relative to the project root", "resource: material %s %q must be a slash-separated path", f.field, f.path)
		}
	}
	if m.ORMMap != "" {
		for _, f := range []struct{ field, path string }{{"metallicMap", m.MetallicMap}, {"roughnessMap", m.RoughnessMap}} {
			if f.path != "" {
				return loaderr.Errorf(f.field, "remove "+f.field+", or remove ormMap and give metallicMap and roughnessMap instead; ormMap already holds roughness in green and metallic in blue", "resource: material %s cannot be combined with ormMap", f.field)
			}
		}
	}
	if m.TextureUV != nil {
		if err := validateTextureUV("textureUV", "textureUV", m.TextureUV.UVSet, m.TextureUV.UVTransform); err != nil {
			return err
		}
	}
	if m.ORMMapUV != nil {
		if err := validateTextureUV("ormMapUV", "ormMapUV", m.ORMMapUV.UVSet, m.ORMMapUV.UVTransform); err != nil {
			return err
		}
	}
	if m.UV.Triplanar {
		for _, f := range []struct {
			field string
			set   bool
		}{{"textureUV", m.TextureUV != nil}, {"ormMapUV", m.ORMMapUV != nil}, {"normalMap.uvSet", m.NormalMap != nil && m.NormalMap.UVSet != 0}, {"normalMap.uv", m.NormalMap != nil && m.NormalMap.UV != nil}, {"emissiveMap.uvSet", m.EmissiveMap != nil && m.EmissiveMap.UVSet != 0}, {"emissiveMap.uv", m.EmissiveMap != nil && m.EmissiveMap.UV != nil}} {
			if f.set {
				return loaderr.Errorf(f.field, "remove "+f.field+" or uv.triplanar: triplanar projection reads no mesh UVs", "resource: material %s cannot be combined with uv.triplanar", f.field)
			}
		}
	}
	if m.NormalMap != nil {
		if err := validateTextureMap("normalMap", m.NormalMap); err != nil {
			return err
		}
	}
	if m.EmissiveMap != nil {
		if err := validateTextureMap("emissiveMap", m.EmissiveMap); err != nil {
			return err
		}
	}
	for _, f := range []struct {
		field string
		m     *TextureMap
	}{{"clearcoatMap", m.ClearcoatMap}, {"clearcoatRoughnessMap", m.ClearcoatRoughnessMap}, {"transmissionMap", m.TransmissionMap}} {
		if err := validateLayerMap(f.field, f.m); err != nil {
			return err
		}
	}
	if m.ClearcoatNormalMap != nil {
		if err := validateNoMapUV("clearcoatNormalMap", m.ClearcoatNormalMap); err != nil {
			return err
		}
		if m.ClearcoatNormalMap.Strength != nil {
			return loaderr.Errorf("clearcoatNormalMap.strength", "remove clearcoatNormalMap.strength: use scale for a normal map", "resource: material clearcoatNormalMap takes no strength")
		}
		if err := validateTextureMap("clearcoatNormalMap", m.ClearcoatNormalMap); err != nil {
			return err
		}
	}
	if m.HeightMap != nil {
		if err := validateHeightMap(m.HeightMap); err != nil {
			return err
		}
	}
	if m.TintMask != nil {
		if err := validateTintMask(m.TintMask); err != nil {
			return err
		}
	}
	if m.Displacement != nil {
		if err := validateDisplacementMap(m.Displacement, m.UV.Triplanar); err != nil {
			return err
		}
	}
	if m.Alpha.Mode != "" && !contains([]string{"opaque", "cutout", "hash", "blend"}, m.Alpha.Mode) {
		return loaderr.Errorf("alpha.mode", "set alpha mode to opaque, cutout, hash or blend", "resource: material alpha mode %q is unknown", m.Alpha.Mode)
	}
	if m.Alpha.Cutoff != nil {
		if err := checkUnit("alpha.cutoff", "material alpha cutoff", *m.Alpha.Cutoff); err != nil {
			return err
		}
	}
	if m.Cull != "" && !contains([]string{"back", "front", "none"}, m.Cull) {
		return loaderr.Errorf("cull", "set cull to back, front or none", "resource: material cull %q is unknown", m.Cull)
	}
	if m.Depth.Write != "" && !contains([]string{"auto", "on", "off"}, m.Depth.Write) {
		return loaderr.Errorf("depth.write", "set depth.write to auto, on or off", "resource: material depth write %q is unknown", m.Depth.Write)
	}
	if !isFinite(m.DepthLayer) || m.DepthLayer < -maxDepthLayer || m.DepthLayer > maxDepthLayer {
		return loaderr.Errorf("depthLayer", "set depthLayer to a finite number in [-16, 16], such as 1 for an overlay that lies on another surface", "resource: material depthLayer %v must be in [-16, 16]", m.DepthLayer)
	}
	if m.Filter != "" && !contains([]string{"nearest", "linear", "nearestMipmap", "linearMipmap"}, m.Filter) {
		return loaderr.Errorf("filter", "set filter to nearest, linear, nearestMipmap or linearMipmap", "resource: material filter %q is unknown", m.Filter)
	}
	if m.Shading != "" && !contains([]string{"pbr", "unlit", "toon"}, m.Shading) {
		return loaderr.Errorf("shading", "set shading to pbr, unlit or toon", "resource: material shading %q is unknown", m.Shading)
	}
	if err := checkNonNegative("toon.bands", "material toon bands", m.Toon.Bands); err != nil {
		return err
	}
	if err := checkUnit("toon.rim", "material toon rim", m.Toon.Rim); err != nil {
		return err
	}
	if !isFinite(m.Toon.Smoothness) || m.Toon.Smoothness < 0 || m.Toon.Smoothness > 0.5 {
		return loaderr.Errorf("toon.smoothness", "set toon.smoothness to a finite number in [0, 0.5]", "resource: material toon smoothness %v must be in [0, 0.5]", m.Toon.Smoothness)
	}
	if t := m.Toon.Threshold; t != nil && (!isFinite(*t) || *t < -1 || *t >= 1) {
		return loaderr.Errorf("toon.threshold", "set toon.threshold to a finite number from -1 up to but not including 1, or remove it", "resource: material toon threshold %v must be in [-1, 1)", *t)
	}
	if m.Toon.ShadowColor != "" {
		if _, err := csscolor.Parse(m.Toon.ShadowColor); err != nil {
			return loaderr.Errorf("toon.shadowColor", "set toon.shadowColor to a valid CSS color such as #6a7fb0", "resource: material toon shadowColor %q: %w", m.Toon.ShadowColor, err)
		}
	}
	if m.Toon.Specular != "" {
		if _, err := csscolor.Parse(m.Toon.Specular); err != nil {
			return loaderr.Errorf("toon.specular", "set toon.specular to a valid CSS color such as #ffffff", "resource: material toon specular %q: %w", m.Toon.Specular, err)
		}
	}
	if err := checkUnit("toon.specularSize", "material toon specularSize", m.Toon.SpecularSize); err != nil {
		return err
	}
	if !isFinite(m.Toon.SpecularSmoothness) || m.Toon.SpecularSmoothness < 0 || m.Toon.SpecularSmoothness > 0.5 {
		return loaderr.Errorf("toon.specularSmoothness", "set toon.specularSmoothness to a finite number in [0, 0.5]", "resource: material toon specularSmoothness %v must be in [0, 0.5]", m.Toon.SpecularSmoothness)
	}
	if m.Toon.FaceShadow != nil {
		if err := validateToonFaceShadow(m.Toon.FaceShadow); err != nil {
			return err
		}
	}
	if err := validateToonRim(&m.Toon); err != nil {
		return err
	}
	if r := m.Toon.Ramp; r != "" && (!fs.ValidPath(r) || r == ".") {
		return loaderr.Errorf("toon.ramp", "set toon.ramp to a slash-separated image path relative to the project root", "resource: material toon ramp %q is invalid", r)
	}
	if m.Outline != nil {
		if err := validateOutline(m.Outline); err != nil {
			return err
		}
	}
	if m.Rim != nil {
		if err := checkUnit("rim.amount", "material rim amount", m.Rim.Amount); err != nil {
			return err
		}
		if err := checkUnit("rim.tint", "material rim tint", m.Rim.Tint); err != nil {
			return err
		}
	}
	if m.Backlight != nil {
		if m.Backlight.Color != "" {
			if _, err := csscolor.Parse(m.Backlight.Color); err != nil {
				return loaderr.Errorf("backlight.color", "set backlight.color to a valid CSS color such as #ff9966", "resource: material backlight color %q: %w", m.Backlight.Color, err)
			}
		}
		if m.Backlight.Strength != nil {
			if err := checkNonNegative("backlight.strength", "material backlight strength", *m.Backlight.Strength); err != nil {
				return err
			}
		}
	}
	if m.Anisotropy != nil {
		if !isFinite(m.Anisotropy.Strength) || m.Anisotropy.Strength < -1 || m.Anisotropy.Strength > 1 {
			return loaderr.Errorf("anisotropy.strength", "set anisotropy.strength to a finite number in [-1, 1]", "resource: material anisotropy strength %v must be in [-1, 1]", m.Anisotropy.Strength)
		}
		if !isFinite(m.Anisotropy.Rotation) {
			return loaderr.Errorf("anisotropy.rotation", "set anisotropy.rotation to a finite angle in radians", "resource: material anisotropy rotation %v must be finite", m.Anisotropy.Rotation)
		}
		if err := validateLayerMap("anisotropy.map", m.Anisotropy.Map); err != nil {
			return err
		}
	}
	if err := validateSpecular(m.Specular); err != nil {
		return err
	}
	if err := validateVolume(m.Volume); err != nil {
		return err
	}
	if m.Sheen != nil {
		if m.Sheen.Color != "" {
			if _, err := csscolor.Parse(m.Sheen.Color); err != nil {
				return loaderr.Errorf("sheen.color", "set sheen.color to a valid CSS color such as #ffffff", "resource: material sheen color %q: %w", m.Sheen.Color, err)
			}
		}
		if m.Sheen.Strength != nil {
			if err := checkUnit("sheen.strength", "material sheen strength", *m.Sheen.Strength); err != nil {
				return err
			}
		}
		if m.Sheen.Roughness != nil {
			if err := checkUnit("sheen.roughness", "material sheen roughness", *m.Sheen.Roughness); err != nil {
				return err
			}
		}
		if err := validateLayerMap("sheen.colorMap", m.Sheen.ColorMap); err != nil {
			return err
		}
		if err := validateLayerMap("sheen.roughnessMap", m.Sheen.RoughnessMap); err != nil {
			return err
		}
	}
	if m.Subsurface != nil {
		if err := checkUnit("subsurface.amount", "material subsurface amount", m.Subsurface.Amount); err != nil {
			return err
		}
		if m.Subsurface.Color != "" {
			if _, err := csscolor.Parse(m.Subsurface.Color); err != nil {
				return loaderr.Errorf("subsurface.color", "set subsurface.color to a valid CSS color such as #ff8866", "resource: material subsurface color %q: %w", m.Subsurface.Color, err)
			}
		}
		if err := checkNonNegative("subsurface.radius", "material subsurface radius", m.Subsurface.Radius); err != nil {
			return err
		}
	}
	if m.Bevel != nil {
		if err := checkNonNegative("bevel.radius", "material bevel radius", m.Bevel.Radius); err != nil {
			return err
		}
		if err := checkProbeSamples("bevel.samples", "material bevel samples", m.Bevel.Samples); err != nil {
			return err
		}
	}
	if m.AmbientOcclusion != nil {
		if err := checkNonNegative("ambientOcclusion.radius", "material ambient occlusion radius", m.AmbientOcclusion.Radius); err != nil {
			return err
		}
		if err := checkUnit("ambientOcclusion.strength", "material ambient occlusion strength", m.AmbientOcclusion.EffectiveStrength()); err != nil {
			return err
		}
		if m.AmbientOcclusion.Color != "" {
			if _, err := core.ParseColor(m.AmbientOcclusion.Color); err != nil {
				return loaderr.Errorf("ambientOcclusion.color", "set ambientOcclusion.color to a valid CSS color such as #000000", "resource: material ambient occlusion color %q: %w", m.AmbientOcclusion.Color, err)
			}
		}
		if err := checkProbeSamples("ambientOcclusion.samples", "material ambient occlusion samples", m.AmbientOcclusion.Samples); err != nil {
			return err
		}
	}
	for i, v := range append(m.UV.Scale[:], m.UV.Offset[:]...) {
		if !isFinite(v) {
			field := fmt.Sprintf("uv.scale[%d]", i)
			if i >= 2 {
				field = fmt.Sprintf("uv.offset[%d]", i-2)
			}
			return loaderr.Errorf(field, "set "+field+" to a finite number", "resource: material %s %v must be finite", field, v)
		}
	}
	return nil
}

func checkProbeSamples(field, name string, v int) error {
	if v < 0 || v > MaxMaterialProbeSamples {
		return loaderr.Errorf(field, fmt.Sprintf("set %s to an integer from 1 to %d, or remove it for the default", field, MaxMaterialProbeSamples), "resource: %s %d must be in [0, %d]", name, v, MaxMaterialProbeSamples)
	}
	return nil
}

// maxMaterialVertexInputs mirrors render3d.MaxVertexInputs; resource cannot import render3d, which imports it.
const maxMaterialVertexInputs = 8

// validateVertexInputs checks a material's vertexInputs with the same rules as render3d.ParseVertexInput and render3d.ValidateVertexInputs.
func validateVertexInputs(inputs []string) error {
	if len(inputs) > maxMaterialVertexInputs {
		return loaderr.Errorf("vertexInputs", fmt.Sprintf("list at most %d vertex inputs", maxMaterialVertexInputs), "resource: material declares %d vertexInputs, more than %d", len(inputs), maxMaterialVertexInputs)
	}
	for i, in := range inputs {
		if !validVertexInput(in) {
			return loaderr.Errorf(fmt.Sprintf("vertexInputs[%d]", i), "use uv1, color0, joints0, weights0 or custom:_NAME, where _NAME is an underscore followed by letters, digits or underscores", "resource: material vertex input %q is not recognized", in)
		}
		if slices.Contains(inputs[:i], in) {
			return loaderr.Errorf(fmt.Sprintf("vertexInputs[%d]", i), "list each vertex input once", "resource: material vertex input %q is repeated", in)
		}
	}
	return nil
}

// validVertexInput reports whether s names a vertex input render3d.ParseVertexInput accepts.
func validVertexInput(s string) bool {
	switch s {
	case "uv1", "color0", "joints0", "weights0":
		return true
	}
	name, ok := strings.CutPrefix(s, "custom:")
	if !ok || len(name) < 2 || name[0] != '_' {
		return false
	}
	for _, r := range name[1:] {
		if r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}

func (p *ShaderParams) isZero() bool {
	return len(p.Scalars) == 0 && len(p.Vec2) == 0 && len(p.Vec3) == 0 && len(p.Vec4) == 0 && len(p.Colors) == 0 && len(p.Bools) == 0 && len(p.Textures) == 0 && len(p.TexturePrecision) == 0
}

// validate checks that every parameter has a name used by one map only, numbers are finite, colors parse, texture paths stay inside the project with a known color space and every texture precision names a texture parameter that is not srgb and a known precision. Names are checked in sorted order so the error is the same on every run.
func (p *ShaderParams) validate() error {
	owner := map[string]string{}
	check := func(kind string, names []string, value func(string) error) error {
		for _, name := range names {
			field := "params." + kind + "." + name
			if strings.TrimSpace(name) == "" || strings.ContainsAny(name, ". \t\n") {
				return loaderr.Errorf("params."+kind, "name each shader parameter after its uniform, without spaces or dots", "resource: material shader %s parameter %q has an invalid name", kind, name)
			}
			if prior, dup := owner[name]; dup {
				return loaderr.Errorf(field, "give each shader parameter one type", "resource: material shader parameter %q is set in both params.%s and params.%s", name, prior, kind)
			}
			owner[name] = kind
			if err := value(name); err != nil {
				return err
			}
		}
		return nil
	}
	finite := func(kind, name string, vs ...float32) error {
		for _, v := range vs {
			if !isFinite(v) {
				return loaderr.Errorf("params."+kind+"."+name, "set the parameter to finite numbers", "resource: material shader %s parameter %q has a value that is not finite", kind, name)
			}
		}
		return nil
	}
	if err := check("float", slices.Sorted(maps.Keys(p.Scalars)), func(n string) error { return finite("float", n, p.Scalars[n]) }); err != nil {
		return err
	}
	if err := check("vec2", slices.Sorted(maps.Keys(p.Vec2)), func(n string) error { v := p.Vec2[n]; return finite("vec2", n, v[:]...) }); err != nil {
		return err
	}
	if err := check("vec3", slices.Sorted(maps.Keys(p.Vec3)), func(n string) error { v := p.Vec3[n]; return finite("vec3", n, v[:]...) }); err != nil {
		return err
	}
	if err := check("vec4", slices.Sorted(maps.Keys(p.Vec4)), func(n string) error { v := p.Vec4[n]; return finite("vec4", n, v[:]...) }); err != nil {
		return err
	}
	if err := check("color", slices.Sorted(maps.Keys(p.Colors)), func(n string) error {
		if _, err := csscolor.Parse(p.Colors[n]); err != nil {
			return loaderr.Errorf("params.color."+n, "set a valid CSS color", "resource: material shader color parameter %q: %w", n, err)
		}
		return nil
	}); err != nil {
		return err
	}
	if err := check("bool", slices.Sorted(maps.Keys(p.Bools)), func(string) error { return nil }); err != nil {
		return err
	}
	if err := check("texture", slices.Sorted(maps.Keys(p.Textures)), func(n string) error {
		tex := p.Textures[n]
		if path := tex.Path; !fs.ValidPath(path) || path == "." {
			return loaderr.Errorf("params.texture."+n, "set each texture parameter to a slash-separated path relative to the project root", "resource: material shader texture parameter %q has invalid path %q", n, path)
		}
		if !tex.ColorSpace.valid() {
			return loaderr.Errorf("params.texture."+n+".colorSpace", "set colorSpace to srgb or linear", "resource: material shader texture parameter %q has unknown color space %q", n, tex.ColorSpace)
		}
		return nil
	}); err != nil {
		return err
	}
	for _, n := range slices.Sorted(maps.Keys(p.TexturePrecision)) {
		field := "params.texturePrecision." + n
		if _, ok := p.Textures[n]; !ok {
			return loaderr.Errorf(field, "name a parameter set in params.texture", "resource: material shader texture precision %q names no texture parameter", n)
		}
		if v := p.TexturePrecision[n]; v != TexturePrecisionHalf && v != TexturePrecisionFloat {
			return loaderr.Errorf(field, "set "+TexturePrecisionHalf+" or "+TexturePrecisionFloat, "resource: material shader texture precision %q is %q, want %s or %s", n, v, TexturePrecisionHalf, TexturePrecisionFloat)
		}
		// Only 8-bit textures decode sRGB on the GPU; render3d refuses an sRGB upload at a higher precision.
		if p.Textures[n].ColorSpace == TextureColorSpaceSRGB {
			return loaderr.Errorf(field, "remove texturePrecision or colorSpace: srgb, since only 8-bit textures decode sRGB", "resource: material shader texture %q sets both colorSpace srgb and texture precision %q", n, p.TexturePrecision[n])
		}
	}
	return nil
}

// Color returns the parsed base color, opaque white when BaseColor is empty or invalid.
func (m *Material) Color() core.Color {
	if m == nil || m.BaseColor == "" {
		return core.RGB(0xffffff)
	}
	c, err := csscolor.Parse(m.BaseColor)
	if err != nil {
		return core.RGB(0xffffff)
	}
	return c
}

// EmissiveColor returns the parsed emissive color and whether the material has one.
func (m *Material) EmissiveColor() (core.Color, bool) {
	if m == nil || m.Emissive == "" {
		return 0, false
	}
	c, err := csscolor.Parse(m.Emissive)
	if err != nil {
		return 0, false
	}
	return c, true
}

// EffectiveEmissiveStrength returns EmissiveStrength, 1 when it is nil.
func (m *Material) EffectiveEmissiveStrength() float32 {
	if m == nil || m.EmissiveStrength == nil {
		return 1
	}
	return *m.EmissiveStrength
}

// EffectiveOpacity returns Opacity, 1 when it is nil.
func (m *Material) EffectiveOpacity() float32 {
	if m == nil || m.Opacity == nil {
		return 1
	}
	return *m.Opacity
}

// EffectiveRoughness returns Roughness, 1 when it is nil.
func (m *Material) EffectiveRoughness() float32 {
	if m == nil || m.Roughness == nil {
		return 1
	}
	return *m.Roughness
}

// BlendOp returns the composite operation Blend names, core.CompositeSourceOver when it is empty or unknown.
func (m *Material) BlendOp() core.CompositeOp {
	if m == nil {
		return core.CompositeSourceOver
	}
	if op, ok := blendModes[m.Blend]; ok {
		return op
	}
	return core.CompositeSourceOver
}

func contains(values []string, value string) bool { return slices.Contains(values, value) }

// validateToonFaceShadow checks toon.faceShadow: a texture path, finite non-zero axes that are not parallel, and a smoothness in [0, 0.5].
func validateToonFaceShadow(f *ToonFaceShadowSettings) error {
	if f.Texture == "" || !fs.ValidPath(f.Texture) || f.Texture == "." {
		return loaderr.Errorf("toon.faceShadow.texture", "set a slash-separated texture path relative to the project root", "resource: material toon faceShadow texture %q is invalid", f.Texture)
	}
	axes := [2][3]float32{{0, 0, 1}, {-1, 0, 0}}
	for i, a := range []struct {
		field string
		v     *[3]float32
	}{{"toon.faceShadow.forward", f.Forward}, {"toon.faceShadow.right", f.Right}} {
		if a.v == nil {
			continue
		}
		v := *a.v
		if !isFinite(v[0]) || !isFinite(v[1]) || !isFinite(v[2]) || v[0]*v[0]+v[1]*v[1]+v[2]*v[2] < 1e-12 {
			return loaderr.Errorf(a.field, "set "+a.field+" to a finite, non-zero direction such as [0, 0, 1]", "resource: material %s %v must be a finite, non-zero direction", a.field, v)
		}
		axes[i] = v
	}
	fw, rt := axes[0], axes[1]
	cx, cy, cz := fw[1]*rt[2]-fw[2]*rt[1], fw[2]*rt[0]-fw[0]*rt[2], fw[0]*rt[1]-fw[1]*rt[0]
	fl := fw[0]*fw[0] + fw[1]*fw[1] + fw[2]*fw[2]
	rl := rt[0]*rt[0] + rt[1]*rt[1] + rt[2]*rt[2]
	if cx*cx+cy*cy+cz*cz <= 1e-6*fl*rl {
		return loaderr.Errorf("toon.faceShadow.right", "set toon.faceShadow.right to a direction across toon.faceShadow.forward, such as [-1, 0, 0] for forward [0, 0, 1]", "resource: material toon faceShadow right %v is parallel to forward %v", rt, fw)
	}
	if !isFinite(f.Smoothness) || f.Smoothness < 0 || f.Smoothness > 0.5 {
		return loaderr.Errorf("toon.faceShadow.smoothness", "set toon.faceShadow.smoothness to a finite number in [0, 0.5]", "resource: material toon faceShadow smoothness %v must be in [0, 0.5]", f.Smoothness)
	}
	return nil
}

func validateSpecular(s *SpecularSettings) error {
	if s == nil {
		return nil
	}
	if s.Factor != nil {
		if err := checkUnit("specular.factor", "material specular factor", *s.Factor); err != nil {
			return err
		}
	}
	if s.Color != "" {
		if _, err := csscolor.Parse(s.Color); err != nil {
			return loaderr.Errorf("specular.color", "set specular.color to a valid CSS color such as #ffffff", "resource: material specular color %q: %w", s.Color, err)
		}
	}
	if err := validateLayerMap("specular.map", s.Map); err != nil {
		return err
	}
	return validateLayerMap("specular.colorMap", s.ColorMap)
}

func validateVolume(v *VolumeSettings) error {
	if v == nil {
		return nil
	}
	if err := checkNonNegative("volume.thickness", "material volume thickness", v.Thickness); err != nil {
		return err
	}
	if v.AttenuationColor != "" {
		if _, err := csscolor.Parse(v.AttenuationColor); err != nil {
			return loaderr.Errorf("volume.attenuationColor", "set volume.attenuationColor to a valid CSS color such as #ffffff", "resource: material volume attenuationColor %q: %w", v.AttenuationColor, err)
		}
	}
	if d := v.AttenuationDistance; d != nil && (!isFinite(*d) || *d <= 0) {
		return loaderr.Errorf("volume.attenuationDistance", "set volume.attenuationDistance to a finite number above 0, or remove it to absorb nothing", "resource: material volume attenuationDistance %v must be above 0", *d)
	}
	return validateLayerMap("volume.thicknessMap", v.ThicknessMap)
}

// validateTextureUV checks a map's UV set, reported at set.uvSet, and its transform, reported at transform's fields.
func validateTextureUV(set, transform string, uvSet int, u UVTransform) error {
	if uvSet != 0 && uvSet != 1 {
		return loaderr.Errorf(set+".uvSet", "set "+set+".uvSet to 0 or 1", "resource: material %s uvSet %d must be 0 or 1", set, uvSet)
	}
	for _, f := range []struct {
		name string
		v    float32
	}{{"scale[0]", u.Scale[0]}, {"scale[1]", u.Scale[1]}, {"offset[0]", u.Offset[0]}, {"offset[1]", u.Offset[1]}, {"rotation", u.Rotation}} {
		if field := transform + "." + f.name; !isFinite(f.v) {
			return loaderr.Errorf(field, "set "+field+" to a finite number", "resource: material %s %v must be finite", field, f.v)
		}
	}
	return nil
}

// validateNoMapUV refuses a UV set or transform on a map the renderer samples at the material's UVs.
func validateNoMapUV(field string, m *TextureMap) error {
	name := ""
	switch {
	case m.UVSet != 0:
		name = field + ".uvSet"
	case m.UV != nil:
		name = field + ".uv"
	default:
		return nil
	}
	return loaderr.Errorf(name, "remove "+name+": only normalMap and emissiveMap take their own UVs, and texture and ormMap through textureUV and ormMapUV", "resource: material %s is not supported", name)
}

func validateTextureMap(field string, m *TextureMap) error {
	var uv UVTransform
	if m.UV != nil {
		uv = *m.UV
	}
	if err := validateTextureUV(field, field+".uv", m.UVSet, uv); err != nil {
		return err
	}
	if m.Texture == "" || !fs.ValidPath(m.Texture) || m.Texture == "." {
		return loaderr.Errorf(field+".texture", "set a slash-separated texture path relative to the project root", "resource: material %s texture %q is invalid", field, m.Texture)
	}
	if m.Scale != nil {
		if err := checkNonNegative(field+".scale", "material "+field+" scale", *m.Scale); err != nil {
			return err
		}
	}
	if m.Strength != nil {
		if err := checkNonNegative(field+".strength", "material "+field+" strength", *m.Strength); err != nil {
			return err
		}
	}
	return nil
}

func validateTintMask(t *TintMask) error {
	if t.Texture == "" || !fs.ValidPath(t.Texture) || t.Texture == "." {
		return loaderr.Errorf("tintMask.texture", "set a slash-separated texture path relative to the project root", "resource: material tintMask texture %q is invalid", t.Texture)
	}
	if len(t.Colors) > MaxTintColors {
		return loaderr.Errorf("tintMask.colors", fmt.Sprintf("list at most %d colors, one per mask channel (red, green, blue, alpha)", MaxTintColors), "resource: material tintMask has %d colors, more than %d", len(t.Colors), MaxTintColors)
	}
	for i, c := range t.Colors {
		if _, err := core.ParseColor(c); err != nil {
			return loaderr.Errorf(fmt.Sprintf("tintMask.colors[%d]", i), "set each tint color to a valid CSS color such as #c03030, or #ffffff to leave its region untinted", "resource: material tintMask color %d %q: %w", i, c, err)
		}
	}
	return nil
}

// validateLayerMap checks an optional map of a clearcoat, transmission or sheen layer: a valid texture path and no scale or strength, which only normal and emission maps take.
func validateLayerMap(field string, m *TextureMap) error {
	if m == nil {
		return nil
	}
	if m.Scale != nil {
		return loaderr.Errorf(field+".scale", "remove "+field+".scale: only normalMap and clearcoatNormalMap take a scale", "resource: material %s takes no scale", field)
	}
	if m.Strength != nil {
		return loaderr.Errorf(field+".strength", "remove "+field+".strength: only emissiveMap takes a strength", "resource: material %s takes no strength", field)
	}
	if err := validateNoMapUV(field, m); err != nil {
		return err
	}
	return validateTextureMap(field, m)
}

// validateToonRim checks toon.rampRange, toon.rimColor, toon.rimThreshold and toon.rimLightingMix in [0, 1] and toon.rimSmoothness in [0, 0.5].
func validateToonRim(t *ToonSettings) error {
	if t.RampRange != "" && !contains([]string{"lit", "full"}, t.RampRange) {
		return loaderr.Errorf("toon.rampRange", "set toon.rampRange to lit or full", "resource: material toon rampRange %q is unknown", t.RampRange)
	}
	if err := checkUnit("toon.rimLightingMix", "material toon rimLightingMix", t.RimLightingMix); err != nil {
		return err
	}
	if t.RimColor != "" {
		if _, err := csscolor.Parse(t.RimColor); err != nil {
			return loaderr.Errorf("toon.rimColor", "set toon.rimColor to a valid CSS color such as #ff4040", "resource: material toon rimColor %q: %w", t.RimColor, err)
		}
	}
	if v := t.RimThreshold; v != nil {
		if err := checkUnit("toon.rimThreshold", "material toon rimThreshold", *v); err != nil {
			return err
		}
	}
	if v := t.RimSmoothness; v != nil && (!isFinite(*v) || *v < 0 || *v > 0.5) {
		return loaderr.Errorf("toon.rimSmoothness", "set toon.rimSmoothness to a finite number in [0, 0.5], or remove it", "resource: material toon rimSmoothness %v must be in [0, 0.5]", *v)
	}
	return nil
}

func validateHeightMap(h *HeightMap) error {
	if h.Texture == "" || !fs.ValidPath(h.Texture) || h.Texture == "." {
		return loaderr.Errorf("heightMap.texture", "set a slash-separated texture path relative to the project root", "resource: material heightMap texture %q is invalid", h.Texture)
	}
	if h.Scale != nil {
		if err := checkNonNegative("heightMap.scale", "material heightMap scale", *h.Scale); err != nil {
			return err
		}
	}
	if h.MinLayers < 0 || h.MinLayers > MaxHeightLayers {
		return loaderr.Errorf("heightMap.minLayers", fmt.Sprintf("set heightMap.minLayers from 1 through %d, or 0 for %d", MaxHeightLayers, DefaultHeightMinLayers), "resource: material heightMap minLayers %d is not from 0 through %d", h.MinLayers, MaxHeightLayers)
	}
	if minLayers, maxLayers := h.EffectiveLayers(); h.MaxLayers < 0 || maxLayers > MaxHeightLayers || maxLayers < minLayers {
		return loaderr.Errorf("heightMap.maxLayers", fmt.Sprintf("set heightMap.maxLayers from minLayers through %d, or 0 for %d", MaxHeightLayers, DefaultHeightMaxLayers), "resource: material heightMap maxLayers %d is not from minLayers (%d) through %d", h.MaxLayers, minLayers, MaxHeightLayers)
	}
	return nil
}

func validateDisplacementMap(d *DisplacementMap, triplanar bool) error {
	if d.Texture == "" || !fs.ValidPath(d.Texture) || d.Texture == "." {
		return loaderr.Errorf("displacement.texture", "set a slash-separated texture path relative to the project root", "resource: material displacement texture %q is invalid", d.Texture)
	}
	if d.Scale != nil && !isFinite(*d.Scale) {
		return loaderr.Errorf("displacement.scale", "set displacement.scale to a finite number", "resource: material displacement scale %v must be finite", *d.Scale)
	}
	if d.Midlevel != nil && !isFinite(*d.Midlevel) {
		return loaderr.Errorf("displacement.midlevel", "set displacement.midlevel to a finite number", "resource: material displacement midlevel %v must be finite", *d.Midlevel)
	}
	if d.Vector && triplanar {
		return loaderr.Errorf("displacement.vector", "remove displacement.vector or uv.triplanar: vector displacement needs the tangent space of mesh UVs", "resource: material vector displacement cannot be combined with uv.triplanar")
	}
	return nil
}

func validateOutline(o *OutlineSettings) error {
	if !isFinite(o.Width) || o.Width <= 0 {
		return loaderr.Errorf("outline.width", "set outline.width to a finite number greater than 0", "resource: material outline width %v must be greater than 0", o.Width)
	}
	if o.Color != "" {
		if _, err := csscolor.Parse(o.Color); err != nil {
			return loaderr.Errorf("outline.color", "set outline.color to a valid CSS color such as #101018 or rgba(16, 16, 24, 1)", "resource: material outline color %q: %w", o.Color, err)
		}
	}
	if o.Space != "" && !contains([]string{"screen", "world"}, o.Space) {
		return loaderr.Errorf("outline.space", "set outline.space to screen or world", "resource: material outline space %q is unknown", o.Space)
	}
	channels := []string{"r", "g", "b", "a"}
	if o.WidthVertexChannel != "" && !contains(channels, o.WidthVertexChannel) {
		return loaderr.Errorf("outline.widthVertexChannel", "set outline.widthVertexChannel to r, g, b or a", "resource: material outline widthVertexChannel %q is unknown", o.WidthVertexChannel)
	}
	if o.WidthMap.Channel != "" && !contains(channels, o.WidthMap.Channel) {
		return loaderr.Errorf("outline.widthMap.channel", "set outline.widthMap.channel to r, g, b or a", "resource: material outline widthMap channel %q is unknown", o.WidthMap.Channel)
	}
	if o.WidthMap.Channel != "" && o.WidthMap.Texture == "" {
		return loaderr.Errorf("outline.widthMap.texture", "set outline.widthMap.texture to the image whose channel scales the outline width", "resource: material outline widthMap sets a channel without a texture")
	}
	return nil
}
