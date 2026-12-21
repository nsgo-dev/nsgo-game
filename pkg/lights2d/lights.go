// Package lights2d is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package lights2d implements 2D lighting for NSGo games: a darkness overlay (the default) or an opt-in multiplied offscreen light buffer, point, spot, textured, and directional lights with add/subtract/mix blend modes, per-layer light and shadow masks, exact and soft visibility-polygon shadows with shadow tinting, and GPU/CPU tangent-space normal-mapped sprite shading.
package lights2d

import (
	"math"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	defaultFalloff = 2.0
	twoPi          = 2 * math.Pi
	// spotlightBands is the number of equal-step smoothstep bands used to
	// approximate angular cone falloff in Scene.Draw (max angular error <= 1/(2*spotlightBands)).
	spotlightBands = 16
	opaqueWhite    = core.Color(0xffffffff)
	opaqueBlack    = core.Color(0x000000ff)
	// lightBufferIDBase places lights2d offscreen buffer IDs in the upper half of
	// the uint64 space so they never collide with core.Scope.NewOffscreenImage IDs.
	lightBufferIDBase uint64 = 1 << 62
)

var (
	// spotlightAdditiveFractions holds the normalized half-angle u in (0, 1)
	// for each concentric wedge, solving smoothstepCone(u) = (i+0.5)/N.
	spotlightAdditiveFractionsOnce sync.Once
	spotlightAdditiveFractions     [spotlightBands]float32
	nextLightBufferID              atomic.Uint64
)

func ensureSpotlightAdditiveFractions() {
	spotlightAdditiveFractionsOnce.Do(func() {
		for i := range spotlightBands {
			w := (float64(i) + 0.5) / float64(spotlightBands)
			spotlightAdditiveFractions[i] = float32(invSmoothstepCone(w))
		}
	})
}

// Mode selects how Scene.Draw composites lighting onto a drawing.
type Mode uint8

const (
	// Overlay draws ambient darkness with source-over followed by each light directly onto the canvas (defaulting to core.CompositeLighter), without an offscreen light buffer. This is the zero value and default mode, so scenes keep the darkness-overlay look they had before Multiply existed.
	Overlay Mode = iota
	// Multiply renders ambient illumination and every active light into an offscreen light buffer and composites it over the lit layers using core.CompositeMultiply. Opt in by setting Scene.Mode; Ambient then means the baseline light color (RGB scaled by alpha), so a zero Ambient leaves everything outside the lights black.
	Multiply
)

// String returns "overlay" or "multiply".
func (m Mode) String() string {
	switch m {
	case Multiply:
		return "multiply"
	default:
		return "overlay"
	}
}

// BlendMode selects how a Light or DirectionalLight combines with the light
// buffer (or directly with the canvas in Overlay mode).
type BlendMode uint8

const (
	// BlendAdd adds the light's RGB contribution (default).
	BlendAdd BlendMode = iota
	// BlendSubtract subtracts the light's RGB contribution, darkening lit areas.
	BlendSubtract
	// BlendMix alpha-blends the light's color over the buffer using source-over.
	BlendMix
)

// String returns "add", "subtract", or "mix".
func (b BlendMode) String() string {
	switch b {
	case BlendAdd:
		return "add"
	case BlendSubtract:
		return "subtract"
	case BlendMix:
		return "mix"
	default:
		return "add"
	}
}

// smoothstepCone returns the spotlight angular falloff factor in [0, 1] for
// normalized off-axis angle u = |angle - ConeAngle| / (ConeSpread / 2).
func smoothstepCone(u float64) float64 {
	if u <= 0 {
		return 1
	}
	if u >= 1 {
		return 0
	}
	return 1 - u*u*(3-2*u)
}

// invSmoothstepCone returns u in [0, 1] satisfying smoothstepCone(u) == w.
// Writing u = 0.5 - sin(theta) turns 1 - u^2*(3 - 2*u) into (1 + sin(3*theta))/2.
func invSmoothstepCone(w float64) float64 {
	if w <= 0 {
		return 1
	}
	if w >= 1 {
		return 0
	}
	return 0.5 - math.Sin(math.Asin(2*w-1)/3)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func u8(v float64) uint32 {
	return uint32(clamp01(v)*255 + 0.5)
}

// Light is a 2D point light, directional spotlight, or textured (cookie) light.
type Light struct {
	// X and Y are the light's position in world coordinates.
	X, Y float32
	// Radius is the maximum reach of the light. Non-positive values emit nothing
	// unless Texture is set with explicit dimensions.
	Radius float32
	// Color is the light's color (its alpha further scales brightness).
	Color core.Color
	// Intensity scales the light's brightness. Non-positive values emit nothing.
	Intensity float32
	// Falloff is the distance attenuation exponent in (1 - d/Radius)^Falloff.
	// Values <= 0 default to 2 (smooth quadratic falloff).
	Falloff float32
	// ConeAngle is the spotlight direction (or Texture rotation) in radians
	// (0 = +X, pi/2 = +Y).
	ConeAngle float32
	// ConeSpread is the total angular width of the spotlight cone in radians.
	// When ConeSpread <= 0 or >= 2*pi, the light is omnidirectional.
	ConeSpread float32
	// CastShadows clips the light against occluders matching ShadowMask.
	CastShadows bool
	// Enabled turns the light on or off.
	Enabled bool

	// Texture optionally shapes the light using an image cookie centered at
	// (X, Y) plus TextureOffset (in light-local coordinates), rotated by
	// ConeAngle, and scaled by TextureScale.
	Texture core.ImageSource
	// TextureScale uniformly scales Texture around its center.
	// Values <= 0 default to 1.
	TextureScale float32
	// TextureOffset shifts Texture in light-local coordinates (rotated by
	// ConeAngle into world space) independently of the shadow-casting origin
	// (X, Y). Non-finite components are treated as 0.
	TextureOffset core.Point
	// Blend selects how the light combines with the light buffer: BlendAdd
	// (default), BlendSubtract, or BlendMix.
	Blend BlendMode
	// ShadowColor tints regions occluded from this light inside its reach.
	// A color with alpha 0 (including the zero value) leaves occluded regions
	// untouched (ambient only).
	ShadowColor core.Color
	// ShadowSoftness sets the virtual emitter radius in world points used to
	// soften shadow edges (penumbra) by sampling visibility polygons from offset
	// origins. Values <= 0 cast crisp hard shadows.
	ShadowSoftness float32
	// ShadowFilter selects GPU 1D shadow-map filtering (ShadowFilterNone,
	// ShadowFilterPCF5, or ShadowFilterPCF13) for smooth penumbra edges without
	// multi-pass visibility-polygon banding.
	ShadowFilter ShadowFilter
	// ShadowFilterSmooth controls the PCF filter spread (in 1D polar shadow-map
	// texels per tap) when ShadowFilter is ShadowFilterPCF5 or
	// ShadowFilterPCF13. Values <= 0 default to 1.
	ShadowFilterSmooth float32
	// Height is the light's virtual elevation above the 2D plane for normal-map
	// shading. Values <= 0 fall back to the caller's default lightZ.
	Height float32
	// ItemMask is a 32-bit bitmask of layers/objects this light illuminates.
	// Zero illuminates every lit layer and object.
	ItemMask uint32
	// ShadowMask is a 32-bit bitmask of occluders that cast shadows from this
	// light. Zero tests against every occluder.
	ShadowMask uint32
	// RangeLayerMin, when non-nil, restricts this light to scene layers with
	// Order >= *RangeLayerMin. Nil leaves the lower layer bound open (-∞).
	RangeLayerMin *int
	// RangeLayerMax, when non-nil, restricts this light to scene layers with
	// Order <= *RangeLayerMax. Nil leaves the upper layer bound open (+∞).
	RangeLayerMax *int
	// RangeZMin, when non-nil, restricts this light to items/objects with
	// Z >= *RangeZMin. Nil leaves the lower Z bound open (-∞).
	RangeZMin *int
	// RangeZMax, when non-nil, restricts this light to items/objects with
	// Z <= *RangeZMax. Nil leaves the upper Z bound open (+∞).
	RangeZMax *int
}

// NewLight returns an enabled omnidirectional light with Intensity 1 and
// quadratic Falloff (2).
func NewLight(x, y, radius float32, color core.Color) *Light {
	return &Light{
		X:         x,
		Y:         y,
		Radius:    radius,
		Color:     color,
		Intensity: 1,
		Falloff:   defaultFalloff,
		Enabled:   true,
	}
}

// DirectionalLight is a parallel infinite-distance 2D light (such as sun or
// moonlight) traveling in direction Angle (radians: 0 = +X, pi/2 = +Y).
//
// Its zero-value Disabled field is false so struct literals such as
// DirectionalLight{Angle: a, Color: c, Energy: 0.8, MaxDistance: 400} are active
// immediately.
type DirectionalLight struct {
	// Angle is the direction light travels in radians (0 = +X, pi/2 = +Y).
	Angle float32
	// Color is the light's color (its alpha further scales brightness).
	Color core.Color
	// Energy scales the light's brightness. Non-positive values emit nothing.
	Energy float32
	// MaxDistance limits how far shadows extend behind occluders in world points.
	// Values <= 0 extend across the full view diagonal.
	MaxDistance float32
	// Blend selects how the light combines with the light buffer: BlendAdd
	// (default), BlendSubtract, or BlendMix.
	Blend BlendMode
	// CastShadows projects parallel shadows behind occluders matching ShadowMask.
	CastShadows bool
	// ShadowColor tints regions occluded from this directional light.
	// A color with alpha 0 (including the zero value) leaves occluded regions
	// unlit by this light.
	ShadowColor core.Color
	// ShadowSoftness sets the angular penumbra spread in radians used to soften
	// directional shadows by sampling offset directions. Values <= 0 cast hard
	// shadows.
	ShadowSoftness float32
	// ShadowFilter selects GPU 1D shadow-map filtering (ShadowFilterNone,
	// ShadowFilterPCF5, or ShadowFilterPCF13) for smooth directional penumbras
	// in a single pass without full-viewport offscreen canvases.
	//
	// When ShadowFilter is enabled with MaxDistance > 0, each 1D column stores
	// a single [fStart, fEnd + MaxDistance] shadow span covering all upwind
	// occluders in that column (exact for single or overlapping walls; multiple
	// widely separated walls along the same ray merge into one span).
	ShadowFilter ShadowFilter
	// ShadowFilterSmooth controls the PCF filter spread (in world points per
	// tap) when ShadowFilter is ShadowFilterPCF5 or ShadowFilterPCF13.
	// Values <= 0 default to 1.
	ShadowFilterSmooth float32
	// Height is the virtual elevation component (Z) for normal-map shading.
	// Values <= 0 default to 0.5.
	Height float32
	// ItemMask is a 32-bit bitmask of layers/objects this light illuminates.
	// Zero illuminates every lit layer and object.
	ItemMask uint32
	// ShadowMask is a 32-bit bitmask of occluders that cast shadows from this
	// light. Zero tests against every occluder.
	ShadowMask uint32
	// RangeLayerMin, when non-nil, restricts this light to scene layers with
	// Order >= *RangeLayerMin. Nil leaves the lower layer bound open (-∞).
	RangeLayerMin *int
	// RangeLayerMax, when non-nil, restricts this light to scene layers with
	// Order <= *RangeLayerMax. Nil leaves the upper layer bound open (+∞).
	RangeLayerMax *int
	// RangeZMin, when non-nil, restricts this light to items/objects with
	// Z >= *RangeZMin. Nil leaves the lower Z bound open (-∞).
	RangeZMin *int
	// RangeZMax, when non-nil, restricts this light to items/objects with
	// Z <= *RangeZMax. Nil leaves the upper Z bound open (+∞).
	RangeZMax *int
	// Disabled turns the directional light off when true.
	Disabled bool
}

// RangeFilter restricts a lighting pass or CPU query to lights whose optional
// layer-order and Z bounds include Layer and Z.
//
// Zero-valued RangeFilter disables range filtering so standalone calls such as
// Scene.Draw and Scene.DrawMask include every light regardless of range bounds.
type RangeFilter struct {
	// HasLayer enables matching Light/DirectionalLight RangeLayerMin and
	// RangeLayerMax against Layer.
	HasLayer bool
	// Layer is the scene layer order being lit (0 is a valid layer order).
	Layer int
	// HasZ enables matching Light/DirectionalLight RangeZMin and RangeZMax
	// against Z.
	HasZ bool
	// Z is the draw Z value being lit (0 and negative values are valid).
	Z int
}

func matchesIntRange(v int, minV, maxV *int) bool {
	if minV != nil && v < *minV {
		return false
	}
	if maxV != nil && v > *maxV {
		return false
	}
	return true
}

func matchesRangeBounds(rf RangeFilter, layerMin, layerMax, zMin, zMax *int) bool {
	if rf.HasLayer && !matchesIntRange(rf.Layer, layerMin, layerMax) {
		return false
	}
	if rf.HasZ && !matchesIntRange(rf.Z, zMin, zMax) {
		return false
	}
	return true
}

// MatchesLayer reports whether l illuminates a layer at order.
func (l *Light) MatchesLayer(order int) bool {
	if l == nil {
		return false
	}
	return matchesIntRange(order, l.RangeLayerMin, l.RangeLayerMax)
}

// MatchesZ reports whether l illuminates an item or object at draw order z.
func (l *Light) MatchesZ(z int) bool {
	if l == nil {
		return false
	}
	return matchesIntRange(z, l.RangeZMin, l.RangeZMax)
}

// MatchesRange reports whether l satisfies rf's active layer and Z bounds.
func (l *Light) MatchesRange(rf RangeFilter) bool {
	if l == nil {
		return false
	}
	return matchesRangeBounds(rf, l.RangeLayerMin, l.RangeLayerMax, l.RangeZMin, l.RangeZMax)
}

// SetLayerRange sets inclusive [minOrder, maxOrder] layer bounds on l and returns l.
func (l *Light) SetLayerRange(minOrder, maxOrder int) *Light {
	if l == nil {
		return nil
	}
	lo, hi := minOrder, maxOrder
	l.RangeLayerMin = &lo
	l.RangeLayerMax = &hi
	return l
}

// SetZRange sets inclusive [minZ, maxZ] Z bounds on l and returns l.
func (l *Light) SetZRange(minZ, maxZ int) *Light {
	if l == nil {
		return nil
	}
	lo, hi := minZ, maxZ
	l.RangeZMin = &lo
	l.RangeZMax = &hi
	return l
}

// MatchesLayer reports whether dl illuminates a layer at order.
func (dl *DirectionalLight) MatchesLayer(order int) bool {
	if dl == nil {
		return false
	}
	return matchesIntRange(order, dl.RangeLayerMin, dl.RangeLayerMax)
}

// MatchesZ reports whether dl illuminates an item or object at draw order z.
func (dl *DirectionalLight) MatchesZ(z int) bool {
	if dl == nil {
		return false
	}
	return matchesIntRange(z, dl.RangeZMin, dl.RangeZMax)
}

// MatchesRange reports whether dl satisfies rf's active layer and Z bounds.
func (dl *DirectionalLight) MatchesRange(rf RangeFilter) bool {
	if dl == nil {
		return false
	}
	return matchesRangeBounds(rf, dl.RangeLayerMin, dl.RangeLayerMax, dl.RangeZMin, dl.RangeZMax)
}

// SetLayerRange sets inclusive [minOrder, maxOrder] layer bounds on dl and returns dl.
func (dl *DirectionalLight) SetLayerRange(minOrder, maxOrder int) *DirectionalLight {
	if dl == nil {
		return nil
	}
	lo, hi := minOrder, maxOrder
	dl.RangeLayerMin = &lo
	dl.RangeLayerMax = &hi
	return dl
}

// SetZRange sets inclusive [minZ, maxZ] Z bounds on dl and returns dl.
func (dl *DirectionalLight) SetZRange(minZ, maxZ int) *DirectionalLight {
	if dl == nil {
		return nil
	}
	lo, hi := minZ, maxZ
	dl.RangeZMin = &lo
	dl.RangeZMax = &hi
	return dl
}

// NewDirectionalLight returns an active DirectionalLight with CastShadows enabled.
func NewDirectionalLight(angle float32, color core.Color, energy float32) *DirectionalLight {
	return &DirectionalLight{
		Angle:       angle,
		Color:       color,
		Energy:      energy,
		CastShadows: true,
	}
}

func (l *Light) isSpotlight() bool {
	return isFinite32(l.ConeSpread) && l.ConeSpread > 0 && l.ConeSpread < twoPi && isFinite32(l.ConeAngle)
}

func (l *Light) effectiveFalloff() float64 {
	if isFinite32(l.Falloff) && l.Falloff > 0 {
		return float64(l.Falloff)
	}
	return defaultFalloff
}

func (l *Light) effectiveTextureScale() float32 {
	if isFinite32(l.TextureScale) && l.TextureScale > 0 {
		return l.TextureScale
	}
	return 1
}

func (l *Light) effectiveTextureOffset() (float32, float32) {
	tx := float32(l.TextureOffset.X)
	ty := float32(l.TextureOffset.Y)
	if !isFinite32(tx) {
		tx = 0
	}
	if !isFinite32(ty) {
		ty = 0
	}
	return tx, ty
}

// textureDimensions returns the world width and height of l.Texture after
// applying TextureScale.
func (l *Light) textureDimensions() (w, h float32) {
	scale := l.effectiveTextureScale()
	if l.Texture.Size.Width > 0 && l.Texture.Size.Height > 0 {
		return float32(l.Texture.Size.Width) * scale, float32(l.Texture.Size.Height) * scale
	}
	if l.Texture.Pixels != nil && !l.Texture.Pixels.Rect.Empty() {
		return float32(l.Texture.Pixels.Rect.Dx()) * scale, float32(l.Texture.Pixels.Rect.Dy()) * scale
	}
	if isFinite32(l.Radius) && l.Radius > 0 {
		d := 2 * l.Radius * scale
		return d, d
	}
	return 0, 0
}

// effectiveReach returns the bounding radius of the light for culling and
// visibility-polygon clipping.
func (l *Light) effectiveReach() float32 {
	var r float32
	if isFinite32(l.Radius) && l.Radius > 0 {
		r = l.Radius
	}
	if !l.Texture.Empty() {
		w, h := l.textureDimensions()
		if isFinite32(w) && isFinite32(h) && w > 0 && h > 0 {
			tx, ty := l.effectiveTextureOffset()
			maxX := math.Abs(float64(tx)) + float64(w)*0.5
			maxY := math.Abs(float64(ty)) + float64(h)*0.5
			halfDiag := float32(math.Hypot(maxX, maxY))
			if isFinite32(halfDiag) && halfDiag > r {
				r = halfDiag
			}
		}
	}
	return r
}

// AttenuationAt returns the combined distance and spotlight-cone attenuation
// factor in [0, 1] at world point (x, y). It returns 0 when the light is
// disabled, has non-positive Radius or Intensity, or any coordinate is
// non-finite, or (x, y) lies outside the light's radius or spotlight cone.
func (l *Light) AttenuationAt(x, y float32) float32 {
	if l == nil || !l.Enabled || !isFinite32(x) || !isFinite32(y) ||
		!isFinite32(l.X) || !isFinite32(l.Y) || !isFinite32(l.Radius) || !isFinite32(l.Intensity) ||
		l.Radius <= 0 || l.Intensity <= 0 {
		return 0
	}
	dx := float64(x - l.X)
	dy := float64(y - l.Y)
	r := float64(l.Radius)
	distSq := dx*dx + dy*dy
	if distSq >= r*r {
		return 0
	}
	dist := math.Sqrt(distSq)
	t := dist / r
	atten := math.Pow(1-t, l.effectiveFalloff())

	if l.isSpotlight() && dist > 1e-6 {
		half := float64(l.ConeSpread) * 0.5
		angle := math.Atan2(dy, dx)
		diff := math.Abs(wrapAngle64(angle - float64(l.ConeAngle)))
		if diff >= half {
			return 0
		}
		u := diff / half
		// Smoothstep angular falloff: 1 at center of beam, 0 at cone edge.
		atten *= smoothstepCone(u)
	}
	return float32(atten)
}

// Scene holds the ambient illumination, point/spot/textured lights, directional
// lights, and shadow-casting occluders for a 2D lighting pass.
type Scene struct {
	// Ambient is the baseline ambient light color in Multiply mode (with RGB
	// scaled by alpha), the darkness overlay tint in Overlay mode, and the
	// baseline illumination in EvaluateAt and normal-map shading.
	Ambient core.Color
	// Lights are the point, spot, and textured lights in the scene.
	Lights []*Light
	// DirectionalLights are parallel infinite-distance lights (such as sun or
	// moonlight) shining across the entire view.
	DirectionalLights []*DirectionalLight
	// Occluders block light from lights with CastShadows enabled.
	Occluders []Occluder
	// Mode selects how Draw composites lighting: Overlay (default, draws ambient darkness and lights directly onto the canvas) or Multiply (renders into an offscreen light buffer and composites with core.CompositeMultiply).
	Mode Mode
	// BufferScale optionally sets the backing pixel scale of the offscreen light
	// buffer in Multiply mode (for example 0.5 for half-resolution lighting on
	// mobile). Values <= 0 default to 1.
	BufferScale float32
	// LightComposite sets how additive light glows composite onto the drawing in
	// Overlay mode. Zero defaults to core.CompositeLighter (additive) unless set
	// explicitly with SetLightComposite. Assign core.CompositeScreen for softer
	// screen-blended lights, or call SetLightComposite(core.CompositeSourceOver)
	// for alpha-over glows.
	LightComposite core.CompositeOp
	// DisableShadows skips occlusion for every light, as though none had CastShadows,
	// without changing the lights; a low quality preset sets it (quality.Preset.Shadows false).
	DisableShadows bool

	lightCompositeSet bool
	offscreenBaseID   uint64
	activeRange       *RangeFilter
}

// HasLayerRangeBounds reports whether any light or directional light in s sets
// RangeLayerMin or RangeLayerMax.
func (s *Scene) HasLayerRangeBounds() bool {
	if s == nil {
		return false
	}
	for _, l := range s.Lights {
		if l != nil && (l.RangeLayerMin != nil || l.RangeLayerMax != nil) {
			return true
		}
	}
	for _, dl := range s.DirectionalLights {
		if dl != nil && (dl.RangeLayerMin != nil || dl.RangeLayerMax != nil) {
			return true
		}
	}
	return false
}

// HasZRangeBounds reports whether any light or directional light in s sets
// RangeZMin or RangeZMax.
func (s *Scene) HasZRangeBounds() bool {
	if s == nil {
		return false
	}
	for _, l := range s.Lights {
		if l != nil && (l.RangeZMin != nil || l.RangeZMax != nil) {
			return true
		}
	}
	for _, dl := range s.DirectionalLights {
		if dl != nil && (dl.RangeZMin != nil || dl.RangeZMax != nil) {
			return true
		}
	}
	return false
}

// HasRangeBounds reports whether any light or directional light in s sets
// layer or Z range bounds.
func (s *Scene) HasRangeBounds() bool {
	return s.HasLayerRangeBounds() || s.HasZRangeBounds()
}

// WithRange scopes Draw, DrawMask, EvaluateAt, EvaluateAtMask, and NormalSprite
// calls made inside fn to rf, restoring the previous scoped range when fn
// returns. Use DrawMaskRange or EvaluateAtRange directly when the caller
// invokes the lighting pass itself.
func (s *Scene) WithRange(rf RangeFilter, fn func()) {
	if fn == nil {
		return
	}
	if s == nil {
		fn()
		return
	}
	prev := s.activeRange
	r := rf
	s.activeRange = &r
	defer func() { s.activeRange = prev }()
	fn()
}

func (s *Scene) currentRange() RangeFilter {
	if s != nil && s.activeRange != nil {
		return *s.activeRange
	}
	return RangeFilter{}
}

// SetLightComposite sets how additive light glows composite onto the drawing in
// Overlay mode, including core.CompositeSourceOver (whose zero value is
// otherwise treated as unset and defaults to core.CompositeLighter).
func (s *Scene) SetLightComposite(op core.CompositeOp) {
	if s == nil {
		return
	}
	s.LightComposite = op
	s.lightCompositeSet = true
}

// EffectiveLightComposite returns the composite operation Overlay mode uses for
// additive light glows: s.LightComposite when non-zero or set with
// SetLightComposite, and core.CompositeLighter otherwise.
func (s *Scene) EffectiveLightComposite() core.CompositeOp {
	if s == nil {
		return core.CompositeLighter
	}
	if s.LightComposite == 0 && !s.lightCompositeSet {
		return core.CompositeLighter
	}
	return s.LightComposite
}

func (s *Scene) effectiveBufferScale() float32 {
	if s == nil || !(s.BufferScale > 0) || math.IsInf(float64(s.BufferScale), 0) || math.IsNaN(float64(s.BufferScale)) {
		return 1
	}
	return s.BufferScale
}

// shadowOccluders returns the occluders shadow-casting lights test against: none when DisableShadows is set.
func (s *Scene) shadowOccluders() []Occluder {
	if s.DisableShadows {
		return nil
	}
	return s.Occluders
}

func (s *Scene) ensureOffscreenBaseID() uint64 {
	if s.offscreenBaseID == 0 {
		s.offscreenBaseID = lightBufferIDBase | nextLightBufferID.Add(1)
	}
	return s.offscreenBaseID
}

// Draw renders lighting into d clipped to bounds for all active lights and
// directional lights.
//
// In Overlay mode (default), Draw draws ambient darkness and light glows directly onto d without an offscreen buffer. In Multiply mode, Draw renders ambient illumination and every active light into an offscreen light buffer and composites that buffer over d using core.CompositeMultiply.
//
// Draw leaves d's graphics state as it found it.
func (s *Scene) Draw(d *core.Drawing, bounds core.Bounds) {
	s.drawForMaskRange(d, bounds, ^uint32(0), s.currentRange())
}

// DrawMask renders lighting into d clipped to bounds using only lights and
// directional lights whose ItemMask matches itemMask. When itemMask is 0
// (an unlit layer), DrawMask does nothing.
//
// DrawMask leaves d's graphics state as it found it.
func (s *Scene) DrawMask(d *core.Drawing, bounds core.Bounds, itemMask uint32) {
	if itemMask == 0 {
		return
	}
	s.drawForMaskRange(d, bounds, itemMask, s.currentRange())
}

// DrawMaskRange renders lighting into d clipped to bounds using only lights
// and directional lights whose ItemMask matches itemMask and whose optional
// layer/Z range bounds include rf. When itemMask is 0 (an unlit layer),
// DrawMaskRange does nothing.
//
// DrawMaskRange leaves d's graphics state as it found it.
func (s *Scene) DrawMaskRange(d *core.Drawing, bounds core.Bounds, itemMask uint32, rf RangeFilter) {
	if itemMask == 0 {
		return
	}
	s.drawForMaskRange(d, bounds, itemMask, rf)
}

func rangeIDKey(itemMask uint32, rf RangeFilter) uint64 {
	key := uint64(itemMask)
	if !rf.HasLayer && !rf.HasZ {
		return key
	}
	const fnvPrime = 1099511628211
	key ^= 0x9e3779b97f4a7c15
	key *= fnvPrime
	if rf.HasLayer {
		key ^= 1
		key *= fnvPrime
		key ^= uint64(rf.Layer)
		key *= fnvPrime
	}
	if rf.HasZ {
		key ^= 2
		key *= fnvPrime
		key ^= uint64(rf.Z)
		key *= fnvPrime
	}
	return key
}

func (s *Scene) drawForMaskRange(d *core.Drawing, bounds core.Bounds, itemMask uint32, rf RangeFilter) {
	if s == nil || d == nil {
		return
	}
	if !isFinite32(float32(bounds.Origin.X)) || !isFinite32(float32(bounds.Origin.Y)) ||
		!isFinite32(float32(bounds.Size.Width)) || !isFinite32(float32(bounds.Size.Height)) ||
		bounds.Size.Width <= 0 || bounds.Size.Height <= 0 {
		return
	}

	if s.Mode == Overlay {
		s.drawOverlay(d, bounds, itemMask, rf)
		return
	}
	s.drawMultiply(d, bounds, itemMask, rf)
}

func (s *Scene) drawMultiply(d *core.Drawing, bounds core.Bounds, itemMask uint32, rf RangeFilter) {
	bx := float32(bounds.Origin.X)
	by := float32(bounds.Origin.Y)
	bw := float32(bounds.Size.Width)
	bh := float32(bounds.Size.Height)

	baseID := s.ensureOffscreenBaseID()
	bufID := deriveOffscreenID(baseID, rangeIDKey(itemMask, rf), 0)
	version := s.bufferHash(bounds, itemMask, rf)

	buf := core.NewDrawing(nil)
	if bx != 0 || by != 0 {
		buf.Translate(-bx, -by)
	}

	// Fill opaque ambient baseline so CompositeMultiply modulates every lit pixel.
	ar, ag, ab, aa := s.Ambient.Components()
	// Ambient is authored as a darkness/tint overlay. A fully transparent
	// ambient color means no darkness, so the multiply buffer starts white.
	// For authored alpha, preserve the existing alpha-scaled tint semantics.
	ambColor := opaqueWhite
	if aa > 0 {
		ambColor = core.Color(u8(ar*aa)<<24 | u8(ag*aa)<<16 | u8(ab*aa)<<8 | 0xff)
	}
	buf.SetComposite(core.CompositeSourceOver)
	buf.SetFillColor(ambColor)
	buf.FillRect(bx, by, bw, bh)

	s.drawLightsInto(buf, bounds, itemMask, rf, true, bufID, version)

	off := &core.OffscreenCanvas{
		ID:      bufID,
		Version: version,
		Size:    bounds.Size,
		Scale:   s.effectiveBufferScale(),
		Drawing: buf,
	}
	src := core.ImageSource{
		Offscreen: off,
		Size:      bounds.Size,
		Version:   version,
	}

	d.Save()
	d.BeginPath()
	d.Rect(bx, by, bw, bh)
	d.Clip()
	d.SetComposite(core.CompositeMultiply)
	d.DrawImageIn(src, bx, by, bw, bh)
	d.Restore()
}

func (s *Scene) drawOverlay(d *core.Drawing, bounds core.Bounds, itemMask uint32, rf RangeFilter) {
	bx := float32(bounds.Origin.X)
	by := float32(bounds.Origin.Y)
	bw := float32(bounds.Size.Width)
	bh := float32(bounds.Size.Height)

	baseID := s.ensureOffscreenBaseID()
	bufID := deriveOffscreenID(baseID, rangeIDKey(itemMask, rf), 1)
	version := s.bufferHash(bounds, itemMask, rf)

	d.Save()
	d.BeginPath()
	d.Rect(bx, by, bw, bh)
	d.Clip()

	if _, _, _, aa := s.Ambient.Components(); aa > 0 {
		d.SetComposite(core.CompositeSourceOver)
		d.SetFillColor(s.Ambient)
		d.FillRect(bx, by, bw, bh)
	}

	s.drawLightsInto(d, bounds, itemMask, rf, false, bufID, version)

	d.Restore()
}

func (s *Scene) drawLightsInto(d *core.Drawing, bounds core.Bounds, itemMask uint32, rf RangeFilter, inBuffer bool, parentID, version uint64) {
	bx := float32(bounds.Origin.X)
	by := float32(bounds.Origin.Y)
	bw := float32(bounds.Size.Width)
	bh := float32(bounds.Size.Height)
	bMaxX := bx + bw
	bMaxY := by + bh

	addComp := core.CompositeLighter
	if !inBuffer {
		addComp = s.EffectiveLightComposite()
	}

	allOccs := s.shadowOccluders()

	for li, l := range s.Lights {
		if l == nil || !l.Enabled || !isFinite32(l.Intensity) || l.Intensity <= 0 ||
			!isFinite32(l.X) || !isFinite32(l.Y) {
			continue
		}
		if !itemMatchesMask(itemMask, l.ItemMask) || !l.MatchesRange(rf) {
			continue
		}
		reach := l.effectiveReach()
		if !isFinite32(reach) || reach <= 0 {
			continue
		}
		// Cull lights whose bounding box does not overlap bounds.
		if l.X+reach < bx || l.X-reach > bMaxX || l.Y+reach < by || l.Y-reach > bMaxY {
			continue
		}
		_, _, _, la := l.Color.Components()
		if la <= 0 {
			continue
		}

		var occs []Occluder
		if l.CastShadows && len(allOccs) > 0 {
			occs = filterOccludersByMask(allOccs, l.ShadowMask)
		}
		lightVer := deriveOffscreenID(parentID, uint64(li), 5) ^ version
		drawSingleLight(d, l, reach, bounds, occs, addComp, lightVer)
	}

	// Draw directional lights.
	for di, dl := range s.DirectionalLights {
		if dl == nil || dl.Disabled || !isFinite32(dl.Energy) || dl.Energy <= 0 || !isFinite32(dl.Angle) {
			continue
		}
		if !itemMatchesMask(itemMask, dl.ItemMask) || !dl.MatchesRange(rf) {
			continue
		}
		_, _, _, la := dl.Color.Components()
		if la <= 0 {
			continue
		}
		var occs []Occluder
		if dl.CastShadows && len(allOccs) > 0 {
			occs = filterOccludersByMask(allOccs, dl.ShadowMask)
		}
		drawDirectionalLight(d, dl, bounds, occs, addComp, s.effectiveBufferScale(), parentID, version, di)
	}
}

func drawSingleLight(d *core.Drawing, l *Light, reach float32, bounds core.Bounds, occs []Occluder, addComp core.CompositeOp, version uint64) {
	bx := float32(bounds.Origin.X)
	by := float32(bounds.Origin.Y)
	bw := float32(bounds.Size.Width)
	bh := float32(bounds.Size.Height)

	// Clamp light bounding rect to bounds for subtract invert passes.
	lx0 := max(bx, l.X-reach)
	ly0 := max(by, l.Y-reach)
	lx1 := min(bx+bw, l.X+reach)
	ly1 := min(by+bh, l.Y+reach)
	if lx1 <= lx0 || ly1 <= ly0 {
		return
	}

	hasShadows := len(occs) > 0
	if hasShadows && effectiveShadowFilter(l.ShadowFilter) != ShadowFilterNone {
		if drawPointLightFiltered(d, l, reach, lx0, ly0, lx1, ly1, occs, addComp, version) {
			return
		}
	}
	samples := 1
	var origins [7]core.Point
	if hasShadows {
		samples = softPointSampleCount(l.ShadowSoftness)
		origins = softPointOffsets(l.X, l.Y, l.ShadowSoftness)
	}

	soft := float32(0)
	if isFinite32(l.ShadowSoftness) && l.ShadowSoftness > 0 {
		soft = l.ShadowSoftness
	}

	// Precompute visibility polygons when casting shadows.
	var polys [7][]core.Point
	if hasShadows {
		polyRadius := reach + soft
		for i := range samples {
			polys[i] = VisibilityPolygon(origins[i], polyRadius, occs)
		}
	}

	invSamples := 1.0 / float64(samples)

	switch l.Blend {
	case BlendSubtract:
		// Exact channel-wise subtraction max(0, D - S):
		// invert clipped rect with Difference(#ffffff), add S with Lighter, invert back.
		d.Save()
		d.BeginPath()
		d.Rect(lx0, ly0, lx1-lx0, ly1-ly0)
		d.Clip()
		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(lx0, ly0, lx1-lx0, ly1-ly0)

		for i := range samples {
			d.Save()
			d.SetComposite(core.CompositeLighter)
			if hasShadows {
				if len(polys[i]) < 3 {
					d.Restore()
					continue
				}
				clipPolygon(d, polys[i])
			}
			drawLightShape(d, l, core.CompositeLighter, invSamples)
			d.Restore()
		}

		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(lx0, ly0, lx1-lx0, ly1-ly0)
		d.Restore()

	case BlendMix:
		for i := range samples {
			d.Save()
			d.SetComposite(core.CompositeSourceOver)
			if hasShadows {
				if len(polys[i]) < 3 {
					d.Restore()
					continue
				}
				clipPolygon(d, polys[i])
			}
			scale := invSamples
			if samples > 1 {
				// Step alpha so stacking `samples` layers approaches target opacity smoothly.
				scale = mixStepScale(l, samples)
			}
			drawLightShape(d, l, core.CompositeSourceOver, scale)
			d.Restore()
		}

	default: // BlendAdd
		for i := range samples {
			d.Save()
			d.SetComposite(addComp)
			if hasShadows {
				if len(polys[i]) < 3 {
					d.Restore()
					continue
				}
				clipPolygon(d, polys[i])
			}
			drawLightShape(d, l, addComp, invSamples)
			d.Restore()
		}
	}

	// Draw colored shadow tint inside the light's reach outside each visibility polygon.
	if hasShadows {
		_, _, _, sa := l.ShadowColor.Components()
		if sa > 0 {
			stepAlpha := sa
			if samples > 1 {
				stepAlpha = 1.0 - math.Pow(1.0-min(sa, 0.98), invSamples)
			}
			shadLight := *l
			shadLight.Color = core.RGBA(uint32(l.ShadowColor)>>8, float32(stepAlpha))
			shadLight.Intensity = 1
			shadLight.Texture = core.ImageSource{}
			if !isFinite32(shadLight.Radius) || shadLight.Radius <= 0 {
				shadLight.Radius = reach
			}
			outerX := l.X - reach - soft - 2
			outerY := l.Y - reach - soft - 2
			outerS := 2*(reach+soft) + 4
			for i := range samples {
				d.Save()
				d.SetComposite(core.CompositeSourceOver)
				d.BeginPath()
				d.Rect(outerX, outerY, outerS, outerS)
				if len(polys[i]) >= 3 {
					d.MoveTo(float32(polys[i][0].X), float32(polys[i][0].Y))
					for _, pt := range polys[i][1:] {
						d.LineTo(float32(pt.X), float32(pt.Y))
					}
					d.ClosePath()
				}
				d.ClipEvenOdd()
				drawLightShape(d, &shadLight, core.CompositeSourceOver, 1)
				d.Restore()
			}
		}
	}
}

func mixStepScale(l *Light, samples int) float64 {
	_, _, _, la := l.Color.Components()
	base := clamp01(la * float64(l.Intensity))
	if base <= 0 || samples <= 1 {
		return 1
	}
	stepA := 1.0 - math.Pow(1.0-min(base, 0.98), 1.0/float64(samples))
	return stepA / base
}

func clipPolygon(d *core.Drawing, poly []core.Point) {
	d.BeginPath()
	d.MoveTo(float32(poly[0].X), float32(poly[0].Y))
	for _, pt := range poly[1:] {
		d.LineTo(float32(pt.X), float32(pt.Y))
	}
	d.ClosePath()
	d.Clip()
}

func drawLightShape(d *core.Drawing, l *Light, comp core.CompositeOp, scale float64) {
	if !l.Texture.Empty() {
		drawTexturedLight(d, l, comp, scale)
		return
	}
	if l.Radius <= 0 {
		return
	}
	if l.isSpotlight() {
		drawSpotlightScaled(d, l, comp, scale)
		return
	}
	if grad := lightGradientScaled(l, scale); grad != nil {
		d.SetFillGradient(grad)
		d.BeginPath()
		d.Arc(l.X, l.Y, l.Radius, 0, twoPi, false)
		d.ClosePath()
		d.Fill()
	}
}

func drawTexturedLight(d *core.Drawing, l *Light, comp core.CompositeOp, scale float64) {
	w, h := l.textureDimensions()
	if w <= 0 || h <= 0 {
		return
	}
	_, _, _, la := l.Color.Components()
	eff := la * float64(l.Intensity) * scale
	if eff <= 0 {
		return
	}
	ensureSpotlightAdditiveFractions()
	rgb := uint32(l.Color) >> 8

	d.Save()
	d.Translate(l.X, l.Y)
	if isFinite32(l.ConeAngle) && l.ConeAngle != 0 {
		d.Rotate(l.ConeAngle)
	}
	tx, ty := l.effectiveTextureOffset()
	drawPass := func(a float64) {
		if a <= 0 {
			return
		}
		d.DrawImageIn(l.Texture, tx-w*0.5, ty-h*0.5, w, h)
		if len(d.Ops) > 0 {
			op := &d.Ops[len(d.Ops)-1]
			op.Tinted = true
			op.Color = core.RGBA(rgb, float32(clamp01(a)))
		}
	}
	if comp == core.CompositeLighter && eff > 1 {
		rem := min(eff, 4.0)
		for rem > 1e-4 {
			step := min(rem, 1.0)
			drawPass(step)
			rem -= step
		}
	} else {
		drawPass(min(eff, 1.0))
	}
	d.Restore()
}

func drawDirectionalLight(d *core.Drawing, dl *DirectionalLight, bounds core.Bounds, occs []Occluder, addComp core.CompositeOp, bufScale float32, parentID, version uint64, dlIdx int) {
	bx := float32(bounds.Origin.X)
	by := float32(bounds.Origin.Y)
	bw := float32(bounds.Size.Width)
	bh := float32(bounds.Size.Height)

	_, _, _, la := dl.Color.Components()
	eff := la * float64(dl.Energy)
	if eff <= 0 {
		return
	}
	rgb := uint32(dl.Color) >> 8

	if len(occs) == 0 {
		drawUnshadowedDirectional(d, dl.Blend, rgb, eff, bx, by, bw, bh, addComp)
		return
	}

	segs := appendOccluderSegments(nil, occs)
	if len(segs) == 0 {
		drawUnshadowedDirectional(d, dl.Blend, rgb, eff, bx, by, bw, bh, addComp)
		return
	}

	if effectiveShadowFilter(dl.ShadowFilter) != ShadowFilterNone {
		dirVer := deriveOffscreenID(parentID, uint64(dlIdx), 6) ^ version
		drawDirectionalLightFiltered(d, dl, bounds, segs, addComp, dirVer)
		return
	}

	dist := float64(dl.MaxDistance)
	if !isFinite64(dist) || dist <= 0 {
		dist = math.Hypot(float64(bw), float64(bh))
	}

	angles, count := softDirectionalAngles(dl.Angle, dl.ShadowSoftness)
	invCount := 1.0 / float64(count)

	buildLitMask := func(sampleIdx int, ang float64, sampleAlpha float64) core.ImageSource {
		sinA, cosA := math.Sincos(ang)

		sub := core.NewDrawing(nil)
		if bx != 0 || by != 0 {
			sub.Translate(-bx, -by)
		}
		sub.SetComposite(core.CompositeSourceOver)
		sub.SetFillColor(core.RGBA(rgb, float32(clamp01(sampleAlpha))))
		sub.FillRect(bx, by, bw, bh)

		sub.SetComposite(core.CompositeDestinationOut)
		sub.SetFillColor(opaqueBlack)
		drawShadowQuads(sub, segs, cosA, sinA, dist)

		id := deriveOffscreenID(parentID, uint64(dlIdx)*32+uint64(sampleIdx)*2, 2)
		off := &core.OffscreenCanvas{
			ID:      id,
			Version: version,
			Size:    bounds.Size,
			Scale:   bufScale,
			Drawing: sub,
		}
		return core.ImageSource{Offscreen: off, Size: bounds.Size, Version: version}
	}

	switch dl.Blend {
	case BlendSubtract:
		d.Save()
		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(bx, by, bw, bh)

		d.SetComposite(core.CompositeLighter)
		for i := range count {
			src := buildLitMask(i, angles[i], min(eff*invCount, 1.0))
			d.DrawImageIn(src, bx, by, bw, bh)
		}

		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(bx, by, bw, bh)
		d.Restore()

	case BlendMix:
		d.Save()
		d.SetComposite(core.CompositeSourceOver)
		stepA := clamp01(eff)
		if count > 1 {
			stepA = 1.0 - math.Pow(1.0-min(stepA, 0.98), invCount)
		}
		for i := range count {
			src := buildLitMask(i, angles[i], stepA)
			d.DrawImageIn(src, bx, by, bw, bh)
		}
		d.Restore()

	default: // BlendAdd
		d.Save()
		d.SetComposite(addComp)
		perSample := eff * invCount
		for i := range count {
			rem := min(perSample, 4.0)
			if rem <= 1.0 {
				src := buildLitMask(i, angles[i], rem)
				d.DrawImageIn(src, bx, by, bw, bh)
			} else {
				full := buildLitMask(i, angles[i], 1.0)
				for rem >= 1.0-1e-4 {
					d.DrawImageIn(full, bx, by, bw, bh)
					rem -= 1.0
				}
				if rem > 1e-4 {
					// Reuse separate ID slot for fractional tail pass.
					sinA, cosA := math.Sincos(angles[i])
					sub := core.NewDrawing(nil)
					if bx != 0 || by != 0 {
						sub.Translate(-bx, -by)
					}
					sub.SetComposite(core.CompositeSourceOver)
					sub.SetFillColor(core.RGBA(rgb, float32(clamp01(rem))))
					sub.FillRect(bx, by, bw, bh)
					sub.SetComposite(core.CompositeDestinationOut)
					sub.SetFillColor(opaqueBlack)
					drawShadowQuads(sub, segs, cosA, sinA, dist)
					id := deriveOffscreenID(parentID, uint64(dlIdx)*32+uint64(i)*2+16, 2)
					off := &core.OffscreenCanvas{ID: id, Version: version, Size: bounds.Size, Scale: bufScale, Drawing: sub}
					d.DrawImageIn(core.ImageSource{Offscreen: off, Size: bounds.Size, Version: version}, bx, by, bw, bh)
				}
			}
		}
		d.Restore()
	}

	// Optional colored shadows for directional light.
	if _, _, _, sa := dl.ShadowColor.Components(); sa > 0 {
		stepA := sa
		if count > 1 {
			stepA = 1.0 - math.Pow(1.0-min(sa, 0.98), invCount)
		}
		shadCol := core.RGBA(uint32(dl.ShadowColor)>>8, float32(stepA))
		d.Save()
		d.SetComposite(core.CompositeSourceOver)
		for i := range count {
			sinA, cosA := math.Sincos(angles[i])

			sub := core.NewDrawing(nil)
			if bx != 0 || by != 0 {
				sub.Translate(-bx, -by)
			}
			sub.SetComposite(core.CompositeSourceOver)
			sub.SetFillColor(opaqueWhite)
			drawShadowQuads(sub, segs, cosA, sinA, dist)

			sub.SetComposite(core.CompositeSourceIn)
			sub.SetFillColor(shadCol)
			sub.FillRect(bx, by, bw, bh)

			id := deriveOffscreenID(parentID, uint64(dlIdx)*32+uint64(i)*2+1, 3)
			off := &core.OffscreenCanvas{
				ID:      id,
				Version: version,
				Size:    bounds.Size,
				Scale:   bufScale,
				Drawing: sub,
			}
			d.DrawImageIn(core.ImageSource{Offscreen: off, Size: bounds.Size, Version: version}, bx, by, bw, bh)
		}
		d.Restore()
	}
}

func drawShadowQuads(d *core.Drawing, segs []seg64, cosA, sinA, dist float64) {
	ex, ey := cosA*dist, sinA*dist
	for _, s := range segs {
		if !s.blocksDirection(cosA, sinA) {
			continue
		}
		d.BeginPath()
		d.MoveTo(float32(s.ax), float32(s.ay))
		d.LineTo(float32(s.bx), float32(s.by))
		d.LineTo(float32(s.bx+ex), float32(s.by+ey))
		d.LineTo(float32(s.ax+ex), float32(s.ay+ey))
		d.ClosePath()
		d.Fill()
	}
}

func drawUnshadowedDirectional(d *core.Drawing, blend BlendMode, rgb uint32, eff float64, bx, by, bw, bh float32, addComp core.CompositeOp) {
	d.Save()
	switch blend {
	case BlendSubtract:
		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(bx, by, bw, bh)

		d.SetComposite(core.CompositeLighter)
		d.SetFillColor(core.RGBA(rgb, float32(clamp01(eff))))
		d.FillRect(bx, by, bw, bh)

		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(bx, by, bw, bh)
	case BlendMix:
		d.SetComposite(core.CompositeSourceOver)
		d.SetFillColor(core.RGBA(rgb, float32(clamp01(eff))))
		d.FillRect(bx, by, bw, bh)
	default:
		d.SetComposite(addComp)
		if addComp == core.CompositeLighter && eff > 1 {
			rem := min(eff, 4.0)
			for rem > 1e-4 {
				step := min(rem, 1.0)
				d.SetFillColor(core.RGBA(rgb, float32(step)))
				d.FillRect(bx, by, bw, bh)
				rem -= step
			}
		} else {
			d.SetFillColor(core.RGBA(rgb, float32(clamp01(eff))))
			d.FillRect(bx, by, bw, bh)
		}
	}
	d.Restore()
}

// EvaluateAt computes the lit RGB intensity at world point (x, y), combining
// ambient illumination with every active light's and directional light's color,
// intensity/energy, distance falloff, spotlight cone, blend mode, soft shadow
// occlusion, and shadow tint.
func (s *Scene) EvaluateAt(x, y float32) (r, g, b float32) {
	return s.EvaluateAtMask(x, y, ^uint32(0))
}

// EvaluateAtMask computes the lit RGB intensity at world point (x, y) for a
// layer or object with light mask itemMask. An unlit itemMask of 0 returns
// (1, 1, 1) (full unlit brightness).
func (s *Scene) EvaluateAtMask(x, y float32, itemMask uint32) (r, g, b float32) {
	return s.EvaluateAtRange(x, y, itemMask, s.currentRange())
}

// EvaluateAtRange computes the lit RGB intensity at world point (x, y) for a
// layer or object matching itemMask and rf's optional layer/Z bounds. An unlit
// itemMask of 0 returns (1, 1, 1).
func (s *Scene) EvaluateAtRange(x, y float32, itemMask uint32, rf RangeFilter) (r, g, b float32) {
	if s == nil {
		return 0, 0, 0
	}
	if itemMask == 0 {
		return 1, 1, 1
	}
	ar, ag, ab, aa := s.Ambient.Components()
	rfR := ar * aa
	rfG := ag * aa
	rfB := ab * aa
	if !isFinite32(x) || !isFinite32(y) {
		return float32(rfR), float32(rfG), float32(rfB)
	}

	allOccs := s.shadowOccluders()

	for _, l := range s.Lights {
		if l == nil || !l.Enabled || l.Radius <= 0 || l.Intensity <= 0 {
			continue
		}
		if !itemMatchesMask(itemMask, l.ItemMask) || !l.MatchesRange(rf) {
			continue
		}
		atten := float64(l.AttenuationAt(x, y))
		if atten <= 0 {
			continue
		}
		lr, lg, lb, la := l.Color.Components()
		if la <= 0 {
			continue
		}

		vis := 1.0
		if l.CastShadows && len(allOccs) > 0 {
			segs := appendOccluderSegmentsForMask(nil, allOccs, l.ShadowMask)
			if len(segs) > 0 {
				if effectiveShadowFilter(l.ShadowFilter) != ShadowFilterNone {
					row := buildPolarShadowRow(float64(l.X), float64(l.Y), float64(l.effectiveReach()), segs)
					vis = samplePolarShadowCPU(&row, float64(x)-float64(l.X), float64(y)-float64(l.Y), l.ShadowFilter, l.ShadowFilterSmooth)
				} else {
					samples := softPointSampleCount(l.ShadowSoftness)
					origins := softPointOffsets(l.X, l.Y, l.ShadowSoftness)
					hits := 0
					for i := range samples {
						if visibleSegments(float64(origins[i].X), float64(origins[i].Y), float64(x), float64(y), segs) {
							hits++
						}
					}
					vis = float64(hits) / float64(samples)
				}
			}
		}

		if vis > 0 {
			scale := la * float64(l.Intensity) * atten * vis
			switch l.Blend {
			case BlendSubtract:
				rfR = max(0, rfR-lr*scale)
				rfG = max(0, rfG-lg*scale)
				rfB = max(0, rfB-lb*scale)
			case BlendMix:
				a := clamp01(scale)
				rfR = rfR*(1-a) + lr*a
				rfG = rfG*(1-a) + lg*a
				rfB = rfB*(1-a) + lb*a
			default:
				rfR += lr * scale
				rfG += lg * scale
				rfB += lb * scale
			}
		}

		if vis < 1 {
			sr, sg, sb, sa := l.ShadowColor.Components()
			if sa > 0 {
				sf := clamp01((1 - vis) * atten * sa)
				rfR = rfR*(1-sf) + sr*sf
				rfG = rfG*(1-sf) + sg*sf
				rfB = rfB*(1-sf) + sb*sf
			}
		}
	}

	for _, dl := range s.DirectionalLights {
		if dl == nil || dl.Disabled || !isFinite32(dl.Energy) || dl.Energy <= 0 || !isFinite32(dl.Angle) {
			continue
		}
		if !itemMatchesMask(itemMask, dl.ItemMask) || !dl.MatchesRange(rf) {
			continue
		}
		lr, lg, lb, la := dl.Color.Components()
		if la <= 0 {
			continue
		}

		maxDist := float64(dl.MaxDistance)
		if !isFinite64(maxDist) {
			maxDist = 0
		}
		vis := 1.0
		if dl.CastShadows && len(allOccs) > 0 {
			segs := appendOccluderSegmentsForMask(nil, allOccs, dl.ShadowMask)
			if len(segs) > 0 {
				if effectiveShadowFilter(dl.ShadowFilter) != ShadowFilterNone {
					pad := math.Max(128, 8*float64(effectiveShadowFilterSmooth(dl.ShadowFilterSmooth)))
					data := buildDirectionalShadowData(float64(dl.Angle), maxDist, float64(x)-pad, float64(y)-pad, float64(x)+pad, float64(y)+pad, segs, true)
					vis = sampleDirectionalShadowCPU(&data, float64(x), float64(y), dl.ShadowFilter, dl.ShadowFilterSmooth)
				} else {
					angles, count := softDirectionalAngles(dl.Angle, dl.ShadowSoftness)
					hits := 0
					for i := range count {
						sinA, cosA := math.Sincos(angles[i])
						if directionalVisible(float64(x), float64(y), cosA, sinA, maxDist, segs) {
							hits++
						}
					}
					vis = float64(hits) / float64(count)
				}
			}
		}

		if vis > 0 {
			scale := la * float64(dl.Energy) * vis
			switch dl.Blend {
			case BlendSubtract:
				rfR = max(0, rfR-lr*scale)
				rfG = max(0, rfG-lg*scale)
				rfB = max(0, rfB-lb*scale)
			case BlendMix:
				a := clamp01(scale)
				rfR = rfR*(1-a) + lr*a
				rfG = rfG*(1-a) + lg*a
				rfB = rfB*(1-a) + lb*a
			default:
				rfR += lr * scale
				rfG += lg * scale
				rfB += lb * scale
			}
		}

		if vis < 1 {
			sr, sg, sb, sa := dl.ShadowColor.Components()
			if sa > 0 {
				sf := clamp01((1 - vis) * sa)
				rfR = rfR*(1-sf) + sr*sf
				rfG = rfG*(1-sf) + sg*sf
				rfB = rfB*(1-sf) + sb*sf
			}
		}
	}

	return float32(rfR), float32(rfG), float32(rfB)
}

func deriveOffscreenID(base, sub, kind uint64) uint64 {
	const fnvPrime = 1099511628211
	h := base ^ (sub * fnvPrime) ^ (kind * 0x9e3779b97f4a7c15)
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	return lightBufferIDBase | (h &^ lightBufferIDBase) | 1
}

// bufferHash computes a deterministic 64-bit content hash for the light buffer
// so identical frames reuse the platform's cached offscreen surface without
// re-rendering it.
func (s *Scene) bufferHash(bounds core.Bounds, itemMask uint32, rf RangeFilter) uint64 {
	const (
		fnvOffset = 14695981039346656037
		fnvPrime  = 1099511628211
	)
	h := uint64(fnvOffset)
	mix64 := func(v uint64) {
		h ^= v
		h *= fnvPrime
	}
	mix32 := func(v uint32) { mix64(uint64(v)) }
	mixF32 := func(v float32) {
		if v == 0 {
			v = 0
		}
		mix32(math.Float32bits(v))
	}
	mixBool := func(b bool) {
		if b {
			mix32(1)
		} else {
			mix32(0)
		}
	}
	mixOptInt := func(p *int) {
		if p == nil {
			mix32(0)
			return
		}
		mix32(1)
		mix64(uint64(*p))
	}
	mixStr := func(str string) {
		mix32(uint32(len(str)))
		for i := range len(str) {
			mix32(uint32(str[i]))
		}
	}

	mixF32(float32(bounds.Origin.X))
	mixF32(float32(bounds.Origin.Y))
	mixF32(float32(bounds.Size.Width))
	mixF32(float32(bounds.Size.Height))
	mix32(itemMask)
	mixBool(rf.HasLayer)
	if rf.HasLayer {
		mix64(uint64(rf.Layer))
	}
	mixBool(rf.HasZ)
	if rf.HasZ {
		mix64(uint64(rf.Z))
	}
	mix32(uint32(s.Ambient))
	mix32(uint32(s.Mode))
	mixF32(s.effectiveBufferScale())
	mix32(uint32(s.EffectiveLightComposite()))
	mixBool(s.DisableShadows)

	mix32(uint32(len(s.Lights)))
	for _, l := range s.Lights {
		if l == nil {
			mix32(0)
			continue
		}
		mix32(1)
		mixF32(l.X)
		mixF32(l.Y)
		mixF32(l.Radius)
		mix32(uint32(l.Color))
		mixF32(l.Intensity)
		mixF32(l.Falloff)
		mixF32(l.ConeAngle)
		mixF32(l.ConeSpread)
		mixBool(l.CastShadows)
		mixBool(l.Enabled)
		mixF32(l.TextureScale)
		tx, ty := l.effectiveTextureOffset()
		mixF32(tx)
		mixF32(ty)
		mix32(uint32(l.Blend))
		mix32(uint32(l.ShadowColor))
		mixF32(l.ShadowSoftness)
		mix32(uint32(l.ShadowFilter))
		mixF32(l.ShadowFilterSmooth)
		mix32(l.ItemMask)
		mix32(l.ShadowMask)
		mixOptInt(l.RangeLayerMin)
		mixOptInt(l.RangeLayerMax)
		mixOptInt(l.RangeZMin)
		mixOptInt(l.RangeZMax)
		mixBool(!l.Texture.Empty())
		if !l.Texture.Empty() {
			mixStr(l.Texture.URI)
			mix64(l.Texture.Version)
			mix32(uint32(len(l.Texture.Data)))
			mixF32(float32(l.Texture.Size.Width))
			mixF32(float32(l.Texture.Size.Height))
			if l.Texture.Pixels != nil {
				mix32(uint32(l.Texture.Pixels.Rect.Dx()))
				mix32(uint32(l.Texture.Pixels.Rect.Dy()))
			}
			if l.Texture.Offscreen != nil {
				mix64(l.Texture.Offscreen.ID)
				mix64(l.Texture.Offscreen.Version)
			}
		}
	}

	mix32(uint32(len(s.DirectionalLights)))
	for _, dl := range s.DirectionalLights {
		if dl == nil {
			mix32(0)
			continue
		}
		mix32(1)
		mixF32(dl.Angle)
		mix32(uint32(dl.Color))
		mixF32(dl.Energy)
		mixF32(dl.MaxDistance)
		mix32(uint32(dl.Blend))
		mixBool(dl.CastShadows)
		mix32(uint32(dl.ShadowColor))
		mixF32(dl.ShadowSoftness)
		mix32(uint32(dl.ShadowFilter))
		mixF32(dl.ShadowFilterSmooth)
		mix32(dl.ItemMask)
		mix32(dl.ShadowMask)
		mixOptInt(dl.RangeLayerMin)
		mixOptInt(dl.RangeLayerMax)
		mixOptInt(dl.RangeZMin)
		mixOptInt(dl.RangeZMax)
		mixBool(dl.Disabled)
	}

	occs := s.shadowOccluders()
	mix32(uint32(len(occs)))
	for _, occ := range occs {
		mix32(occ.LightMask)
		mix32(uint32(effectiveCullMode(occ.CullMode)))
		mixBool(occ.Open)
		mix32(uint32(len(occ.Vertices)))
		for _, pt := range occ.Vertices {
			mixF32(float32(pt.X))
			mixF32(float32(pt.Y))
		}
		mix32(uint32(len(occ.Segments)))
		for _, seg := range occ.Segments {
			mixF32(float32(seg.A.X))
			mixF32(float32(seg.A.Y))
			mixF32(float32(seg.B.X))
			mixF32(float32(seg.B.Y))
		}
	}

	return h | 1
}

var (
	gradientOffsets        = [6]float32{0.0, 0.2, 0.4, 0.6, 0.8, 1.0}
	spotlightRadialOffsets = [9]float32{0.0, 0.05, 0.1, 0.2, 0.35, 0.5, 0.65, 0.8, 1.0}
)

func lightGradientScaled(l *Light, scale float64) *core.CanvasGradient {
	_, _, _, la := l.Color.Components()
	if la <= 0 || scale <= 0 {
		return nil
	}
	ensureSpotlightAdditiveFractions()
	rgb := uint32(l.Color) >> 8
	falloff := l.effectiveFalloff()
	stops := make([]core.GradientStop, len(gradientOffsets))
	for i, off := range gradientOffsets {
		var alpha float64
		if off < 1.0 {
			atten := math.Pow(1-float64(off), falloff)
			alpha = clamp01(la * float64(l.Intensity) * scale * atten)
		}
		stops[i] = core.GradientStop{
			Offset: off,
			Color:  core.RGBA(rgb, float32(alpha)),
		}
	}
	return core.CanvasRadial(l.X, l.Y, 0, l.X, l.Y, l.Radius, stops...)
}

// spotlightDeltaGradient builds the radial gradient for one concentric additive
// spotlight wedge transitioning the cumulative angular weight from wPrev to wNext.
// Stop alphas are quantized cumulatively to 8-bit steps so summing any prefix of
// wedges stays within 0.5/255 of the target smoothstep intensity without losing
// dim tails or prematurely clamping intensities above 1.
func spotlightRadialValues(la, intensity, scale, falloff float64) [len(spotlightRadialOffsets)]float64 {
	var rad [len(spotlightRadialOffsets)]float64
	base := la * intensity * scale
	for i, off := range spotlightRadialOffsets {
		if off < 1.0 {
			u := 1.0 - float64(off)
			switch falloff {
			case 2.0:
				rad[i] = base * u * u
			case 1.0:
				rad[i] = base * u
			default:
				rad[i] = base * math.Pow(u, falloff)
			}
		}
	}
	return rad
}

func spotlightDeltaGradient(l *Light, rad *[len(spotlightRadialOffsets)]float64, rgb uint32, wPrev, wNext float64) *core.CanvasGradient {
	if wNext <= wPrev {
		return nil
	}
	var stopsArr [len(spotlightRadialOffsets)]core.GradientStop
	anyNonZero := false
	for i, off := range spotlightRadialOffsets {
		var qDelta uint32
		if off < 1.0 {
			radial := rad[i]
			qPrev := uint32(clamp01(radial*wPrev)*255 + 0.5)
			qNext := uint32(clamp01(radial*wNext)*255 + 0.5)
			if qNext > qPrev {
				qDelta = qNext - qPrev
				anyNonZero = true
			}
		}
		stopsArr[i] = core.GradientStop{
			Offset: off,
			Color:  core.Color(rgb<<8 | qDelta),
		}
	}
	if !anyNonZero {
		return nil
	}
	return core.CanvasRadial(l.X, l.Y, 0, l.X, l.Y, l.Radius, stopsArr[:]...)
}

// spotlightOverGradient builds one concentric wedge gradient whose telescoping
// source-over composition transitions cumulative alpha from T(wPrev) to T(wNext):
// a = (T_next - T_prev) / (1 - T_prev).
func spotlightOverGradient(l *Light, rad *[len(spotlightRadialOffsets)]float64, rgb uint32, wPrev, wNext float64) *core.CanvasGradient {
	if wNext <= wPrev {
		return nil
	}
	var stopsArr [len(spotlightRadialOffsets)]core.GradientStop
	anyNonZero := false
	for i, off := range spotlightRadialOffsets {
		var alpha float64
		if off < 1.0 {
			radial := rad[i]
			tPrev := clamp01(radial * wPrev)
			tNext := clamp01(radial * wNext)
			if tNext > tPrev && tPrev < 1.0 {
				alpha = clamp01((tNext - tPrev) / (1.0 - tPrev))
			}
		}
		c := core.RGBA(rgb, float32(alpha))
		if c&0xff != 0 {
			anyNonZero = true
		}
		stopsArr[i] = core.GradientStop{
			Offset: off,
			Color:  c,
		}
	}
	if !anyNonZero {
		return nil
	}
	return core.CanvasRadial(l.X, l.Y, 0, l.X, l.Y, l.Radius, stopsArr[:]...)
}

// spotlightScreenGradient builds one concentric wedge gradient whose telescoping
// screen composition transitions each channel from L_c*T(wPrev) to L_c*T(wNext):
// src_c = L_c*(T_next - T_prev) / (1 - L_c*T_prev).
func spotlightScreenGradient(l *Light, rad *[len(spotlightRadialOffsets)]float64, lr, lg, lb float64, wPrev, wNext float64) *core.CanvasGradient {
	if wNext <= wPrev {
		return nil
	}
	var stopsArr [len(spotlightRadialOffsets)]core.GradientStop
	anyNonZero := false
	baseColor := core.Color(uint32(l.Color) &^ 0xff)
	for i, off := range spotlightRadialOffsets {
		c := baseColor
		if off < 1.0 {
			radial := rad[i]
			tPrev := clamp01(radial * wPrev)
			tNext := clamp01(radial * wNext)
			if tNext > tPrev {
				step := func(ch float64) float64 {
					p := clamp01(ch * tPrev)
					n := clamp01(ch * tNext)
					if n <= p || p >= 1.0 {
						return 0
					}
					return clamp01((n - p) / (1.0 - p))
				}
				sr, sg, sb := step(lr), step(lg), step(lb)
				alpha := max(sr, max(sg, sb))
				if alpha > 0 {
					ur := uint32(clamp01(sr/alpha)*255 + 0.5)
					ug := uint32(clamp01(sg/alpha)*255 + 0.5)
					ub := uint32(clamp01(sb/alpha)*255 + 0.5)
					ua := uint32(clamp01(alpha)*255 + 0.5)
					if ua > 0 {
						anyNonZero = true
					}
					c = core.Color(ur<<24 | ug<<16 | ub<<8 | ua)
				}
			}
		}
		stopsArr[i] = core.GradientStop{
			Offset: off,
			Color:  c,
		}
	}
	if !anyNonZero {
		return nil
	}
	return core.CanvasRadial(l.X, l.Y, 0, l.X, l.Y, l.Radius, stopsArr[:]...)
}

// drawSpotlightScaled renders a directional spotlight as spotlightBands concentric
// nested wedges whose angular widths invert smoothstepCone into equal-height
// steps. Concentric wedges avoid radial anti-aliasing seams, and each composite
// mode uses its telescoping per-wedge gradient so the combined result matches
// a single smoothstep-modulated light pass.
func drawSpotlightScaled(d *core.Drawing, l *Light, comp core.CompositeOp, scale float64) {
	lr, lg, lb, la := l.Color.Components()
	if la <= 0 || scale <= 0 {
		return
	}
	ensureSpotlightAdditiveFractions()
	rgb := uint32(l.Color) >> 8
	rad := spotlightRadialValues(la, float64(l.Intensity), scale, l.effectiveFalloff())
	half := l.ConeSpread * 0.5
	invN := 1.0 / float64(spotlightBands)
	for i := range spotlightBands {
		wPrev := float64(i) * invN
		wNext := float64(i+1) * invN
		var grad *core.CanvasGradient
		switch comp {
		case core.CompositeLighter:
			grad = spotlightDeltaGradient(l, &rad, rgb, wPrev, wNext)
		case core.CompositeScreen:
			grad = spotlightScreenGradient(l, &rad, lr, lg, lb, wPrev, wNext)
		default:
			grad = spotlightOverGradient(l, &rad, rgb, wPrev, wNext)
		}
		if grad == nil {
			continue
		}
		halfW := half * spotlightAdditiveFractions[i]
		d.SetFillGradient(grad)
		d.BeginPath()
		d.MoveTo(l.X, l.Y)
		d.Arc(l.X, l.Y, l.Radius, l.ConeAngle-halfW, l.ConeAngle+halfW, false)
		d.ClosePath()
		d.Fill()
	}
}
