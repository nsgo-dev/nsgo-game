package render3d

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// ErrInvalidVisibilityRange is wrapped by errors returned from [VisibilityRange.Validate].
var ErrInvalidVisibilityRange = errors.New("render3d: invalid visibility range")

// ShadowMode controls whether a [DrawItem] casts shadows and whether it is
// rendered in the main color pass (#1370).
type ShadowMode uint8

const (
	// ShadowOn draws the object in the main pass and casts shadows (the zero default).
	ShadowOn ShadowMode = iota
	// ShadowOff draws the object in the main pass and excludes it from shadow passes.
	ShadowOff
	// ShadowDoubleSided draws the object in the main pass and renders both faces
	// (no face culling) in shadow passes.
	ShadowDoubleSided
	// ShadowOnly skips the object in the main pass and renders it only in shadow passes.
	ShadowOnly
)

// String returns a human-readable shadow mode name.
func (m ShadowMode) String() string {
	switch m {
	case ShadowOn:
		return "on"
	case ShadowOff:
		return "off"
	case ShadowDoubleSided:
		return "double_sided"
	case ShadowOnly:
		return "only"
	default:
		return "unknown"
	}
}

// CastsShadow reports whether an item with mode m is submitted to shadow passes.
func (m ShadowMode) CastsShadow() bool {
	return m == ShadowOn || m == ShadowDoubleSided || m == ShadowOnly
}

// DrawsMain reports whether an item with mode m is drawn in the main color pass.
func (m ShadowMode) DrawsMain() bool {
	return m != ShadowOnly
}

// DoubleSided reports whether an item with mode m disables face culling in shadow passes.
func (m ShadowMode) DoubleSided() bool {
	return m == ShadowDoubleSided
}

// VisibilityFadeMode selects how [VisibilityRange] transitions an object across
// its Begin and End distance boundaries (#1370).
type VisibilityFadeMode uint8

const (
	// VisibilityFadeDisabled hard-culls at Begin and End using BeginMargin and
	// EndMargin as hysteresis deadbands when DrawItem.ID != 0 (the zero default).
	VisibilityFadeDisabled VisibilityFadeMode = iota
	// VisibilityFadeSelf fades the object smoothly via screen-door dithering across
	// [Begin, Begin+BeginMargin] and [End-EndMargin, End].
	VisibilityFadeSelf
	// VisibilityFadeDependencies fades the object across the same bands as VisibilityFadeSelf for HLOD hand-offs: over its Begin band it dithers the inverted pattern ([ResolvedDraw].InvertDither, [VisibilityDitherKeepInverted]), so an object fading in keeps exactly the pixels one fading out over the same band drops. [VisibilityRange.LinkedTo] derives the End band of an object an HLOD parent replaces, and [VisibilityOrigins] measures both from one point (#4086).
	VisibilityFadeDependencies
)

// String returns a human-readable visibility fade mode name.
func (m VisibilityFadeMode) String() string {
	switch m {
	case VisibilityFadeDisabled:
		return "disabled"
	case VisibilityFadeSelf:
		return "self"
	case VisibilityFadeDependencies:
		return "dependencies"
	default:
		return "unknown"
	}
}

func validVisibilityFadeMode(m VisibilityFadeMode) bool {
	return m == VisibilityFadeDisabled || m == VisibilityFadeSelf || m == VisibilityFadeDependencies
}

// VisibilityRange configures distance-based culling and optional screen-door
// dithered fading for a [DrawItem] (#1370).
//
// The zero value imposes no distance restrictions (always visible with fade 1).
// When Begin > 0, objects closer than Begin are culled; when End > 0, objects
// farther than End are culled.
//
// When Fade is [VisibilityFadeDisabled], BeginMargin and EndMargin act as
// hysteresis deadbands for items with a non-zero [DrawItem.ID]: an already
// visible item stays visible down to Begin-BeginMargin and up to End+EndMargin,
// preventing popping at distance thresholds.
//
// When Fade is [VisibilityFadeSelf] or [VisibilityFadeDependencies], the item
// smoothly ramps its screen-door dither fade factor from 0 to 1 over
// [Begin, Begin+BeginMargin] and from 1 to 0 over [End-EndMargin, End], keeping
// opaque sorting and depth writes intact.
type VisibilityRange struct {
	Begin       float32
	End         float32
	BeginMargin float32
	EndMargin   float32
	Fade        VisibilityFadeMode
}

// Active reports whether r restricts visibility by camera distance.
func (r VisibilityRange) Active() bool {
	return r.Begin != 0 || r.End != 0 || !finite(r.Begin) || !finite(r.End) || !finite(r.BeginMargin) || !finite(r.EndMargin)
}

// Validate checks that every distance and margin is finite and non-negative,
// that End (when positive) is at least Begin, and that Fade is a recognized mode.
// Every error wraps [ErrInvalidVisibilityRange].
func (r VisibilityRange) Validate() error {
	if !finite(r.Begin) || r.Begin < 0 {
		return fmt.Errorf("%w: Begin %v must be finite and non-negative", ErrInvalidVisibilityRange, r.Begin)
	}
	if !finite(r.End) || r.End < 0 {
		return fmt.Errorf("%w: End %v must be finite and non-negative", ErrInvalidVisibilityRange, r.End)
	}
	if !finite(r.BeginMargin) || r.BeginMargin < 0 {
		return fmt.Errorf("%w: BeginMargin %v must be finite and non-negative", ErrInvalidVisibilityRange, r.BeginMargin)
	}
	if !finite(r.EndMargin) || r.EndMargin < 0 {
		return fmt.Errorf("%w: EndMargin %v must be finite and non-negative", ErrInvalidVisibilityRange, r.EndMargin)
	}
	if r.End > 0 && r.End < r.Begin {
		return fmt.Errorf("%w: End %v must be >= Begin %v", ErrInvalidVisibilityRange, r.End, r.Begin)
	}
	if !validVisibilityFadeMode(r.Fade) {
		return fmt.Errorf("%w: unknown Fade mode %d", ErrInvalidVisibilityRange, r.Fade)
	}
	return nil
}

// Evaluate tests camera distance dist against r and returns whether the object
// is visible along with its screen-door fade factor in (0, 1] (or 0 when culled).
//
// Non-finite distances or non-finite/inverted bounds safely cull (false, 0).
// Negative distances are clamped to 0; negative fields are clamped to 0.
func (r VisibilityRange) Evaluate(dist float32, wasVisible bool) (visible bool, fade float32) {
	visible, fade, _ = r.EvaluateBands(dist, dist, wasVisible)
	return visible, fade
}

// EvaluateBands is [VisibilityRange.Evaluate] with the Begin band tested at camera distance beginDist and the End band at endDist, as [Queue.Build] measures them from [VisibilityOrigins] (#4086). inverted reports that fade comes from the Begin band of a [VisibilityFadeDependencies] range, whose fragments keep the inverted dither pattern ([VisibilityDitherKeepInverted] with invert true), which [Queue.Build] passes on as [ResolvedDraw].InvertDither.
func (r VisibilityRange) EvaluateBands(beginDist, endDist float32, wasVisible bool) (visible bool, fade float32, inverted bool) {
	if !finite(beginDist) || !finite(endDist) || !finite(r.Begin) || !finite(r.End) || !finite(r.BeginMargin) || !finite(r.EndMargin) {
		return false, 0, false
	}
	beginDist = max(beginDist, 0)
	endDist = max(endDist, 0)
	begin := max(r.Begin, 0)
	end := max(r.End, 0)
	beginMargin := max(r.BeginMargin, 0)
	endMargin := max(r.EndMargin, 0)

	if begin == 0 && end == 0 {
		return true, 1, false
	}
	if end > 0 && end < begin {
		return false, 0, false
	}

	if r.Fade == VisibilityFadeSelf || r.Fade == VisibilityFadeDependencies {
		nearFade := float32(1)
		if begin > 0 {
			if beginMargin > 0 {
				if beginDist <= begin {
					return false, 0, false
				}
				if beginDist < begin+beginMargin {
					nearFade = (beginDist - begin) / beginMargin
				}
			} else if beginDist < begin {
				return false, 0, false
			}
		}
		farFade := float32(1)
		if end > 0 {
			if endMargin > 0 {
				if endDist >= end {
					return false, 0, false
				}
				if endDist > end-endMargin {
					farFade = (end - endDist) / endMargin
				}
			} else if endDist > end {
				return false, 0, false
			}
		}
		f := clamp01(min(nearFade, farFade))
		if f <= 0 {
			return false, 0, false
		}
		return true, f, r.Fade == VisibilityFadeDependencies && f < 1 && nearFade < farFade
	}

	// Hard cull with optional Schmitt-trigger hysteresis deadband.
	effBegin := begin
	effEnd := end
	if wasVisible {
		if effBegin > 0 && beginMargin > 0 {
			effBegin = max(effBegin-beginMargin, 0)
		}
		if effEnd > 0 && endMargin > 0 {
			effEnd += endMargin
		}
	}
	if effBegin > 0 && beginDist < effBegin {
		return false, 0, false
	}
	if effEnd > 0 && endDist > effEnd {
		return false, 0, false
	}
	return true, 1, false
}

// LinkedTo returns r for an object that an HLOD parent drawn with range parent replaces (#4086): End becomes parent.Begin+parent.BeginMargin, EndMargin becomes parent.BeginMargin and Fade becomes [VisibilityFadeDependencies], so with both distances measured from the parent's bounds ([VisibilityOrigins].End) the object is drawn exactly while the parent is not, and fades out over the band the parent fades in over, in the complementary dither pattern when the parent's Fade is VisibilityFadeDependencies too. r keeps its own Begin and BeginMargin.
//
// ok is false when parent.Begin is not positive or parent's Begin band is not finite: such a parent is drawn at every distance up to its End, so the object is never drawn.
func (r VisibilityRange) LinkedTo(parent VisibilityRange) (linked VisibilityRange, ok bool) {
	if !finite(parent.Begin) || !finite(parent.BeginMargin) || parent.Begin <= 0 {
		return r, false
	}
	r.End = parent.Begin + max(parent.BeginMargin, 0)
	r.EndMargin = max(parent.BeginMargin, 0)
	r.Fade = VisibilityFadeDependencies
	return r, true
}

// VisibilityOrigins replaces the centre of [DrawItem.WorldBounds] as the points [Queue.Build] measures the camera distance of a [VisibilityRange]'s bands from (#4086). The zero value measures both from the centre of the item's own bounds.
type VisibilityOrigins struct {
	// Begin is the point the Begin band is measured from, such as the centre of the whole object's bounds, so every part of an object, and an HLOD parent and the objects linked to it, switch at one distance.
	Begin math3d.Vec3
	// End is the point the End band is measured from: for an object linked to an HLOD parent ([VisibilityRange.LinkedTo]), the centre of the parent's bounds, so every object the parent replaces switches at the distance the parent does.
	End math3d.Vec3
	// Set makes Begin and End take effect.
	Set bool
}

// EffectiveLayer returns layer, defaulting zero to [scene3d.LayerDefault] (1).
func EffectiveLayer(layer uint32) uint32 {
	if layer == 0 {
		return scene3d.LayerDefault
	}
	return layer
}

// EffectiveLightMask returns mask, defaulting zero to [scene3d.LayerAll] so
// struct literals illuminate or shadow every layer unless restricted.
func EffectiveLightMask(mask uint32) uint32 {
	if mask == 0 {
		return scene3d.LayerAll
	}
	return mask
}

// LightMatchesLayer reports whether a light with cull mask lightMask (0 meaning
// [scene3d.LayerAll]) illuminates an object on layer (0 meaning [scene3d.LayerDefault]).
func LightMatchesLayer(lightMask, layer uint32) bool {
	return EffectiveLightMask(lightMask)&EffectiveLayer(layer) != 0
}

// ShouldCastShadow reports whether item should be rendered into a shadow map whose light has caster mask shadowMask (0 meaning [scene3d.LayerAll]). Shadow maps draw an item's finest level, so an item whose first LOD level is [LODLevel.Hidden] casts none.
func ShouldCastShadow(item DrawItem, shadowMask uint32) bool {
	if !item.Shadow.CastsShadow() || len(item.LODs) > 0 && item.LODs[0].Hidden {
		return false
	}
	return LightMatchesLayer(shadowMask, item.EffectiveShadowLayer())
}

// bayer4x4 holds the 4x4 ordered Bayer matrix values in [0, 15], matching
// visibility_dither_threshold in [LightWGSL], [MaterialBindingsWGSL] and
// [ExtendedMaterialBindingsWGSL].
var bayer4x4 = [4][4]float32{
	{0, 8, 2, 10},
	{12, 4, 14, 6},
	{3, 11, 1, 9},
	{15, 7, 13, 5},
}

// VisibilityDitherThreshold returns the 4x4 ordered Bayer screen-door dither
// threshold in (0, 1) for integer pixel coordinates (x, y), matching the WGSL
// shaders byte-for-byte. Negative coordinates are clamped to 0.
func VisibilityDitherThreshold(x, y int) float32 {
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	return (bayer4x4[y&3][x&3] + 0.5) / 16.0
}

// VisibilityDitherKeep reports whether a fragment at pixel (x, y) survives
// screen-door dithering for fade factor fade in [0, 1] (0 or >= 1 in a uniform
// default means fully visible; pass explicit fade values from [VisibilityRange.Evaluate]).
func VisibilityDitherKeep(fade float32, x, y int) bool {
	return VisibilityDitherKeepInverted(fade, false, x, y)
}

// VisibilityDitherKeepInverted reports whether a fragment at pixel (x, y)
// survives 4x4 Bayer screen-door dithering for fade factor fade in [0, 1],
// optionally inverting the threshold test when invert is true (#4290).
//
// For any weight t in (0, 1), VisibilityDitherKeepInverted(1-t, false, x, y)
// and VisibilityDitherKeepInverted(t, true, x, y) accept disjoint complementary
// subsets of every 4x4 pixel cell with zero background holes and zero overlap.
func VisibilityDitherKeepInverted(fade float32, invert bool, x, y int) bool {
	if !finite(fade) || fade <= 0 {
		return false
	}
	if fade >= 1 {
		return true
	}
	thresh := VisibilityDitherThreshold(x, y)
	if invert {
		return thresh >= 1-fade
	}
	return fade > thresh
}

// visibilityDitherInvertBit is bit 31 (0x80000000) of visibility.y in
// [PBRDrawUniform] and [MaterialUniforms], inverting the 4x4 Bayer screen-door
// threshold test for complementary LOD cross-fading (#4290).
const visibilityDitherInvertBit uint32 = 1 << 31

// VisibilityDitherWGSL declares the screen-door dither the built-in 3D shaders discard fading fragments with, for custom shaders that apply a draw's visibility fade themselves (#4086):
//
//   - visibility_dither_threshold(frag_xy) -> f32: the 4x4 Bayer threshold in (0, 1) at framebuffer position frag_xy, matching [VisibilityDitherThreshold].
//   - visibility_dither_discard(vis_dissolve, vis_y, frag_xy) -> bool: whether a fragment at frag_xy of a draw whose visibility.y word is vis_y, and vis_dissolve its low 16 bits, is dithered away; it reads the inverted pattern from bit 31 ([PBRDrawUniform].InvertDither), matching [VisibilityDitherKeepInverted].
//
// [LightWGSL] includes it. A [CustomMaterial] whose WGSL source calls either function without declaring one of them gets it prepended, so a fragment stage applies the fade with
//
//	if (visibility_dither_discard(pbr_draw.visibility.y & 65535u, pbr_draw.visibility.y, in.clip.xy)) { discard; }
const VisibilityDitherWGSL = `fn visibility_dither_threshold(frag_xy: vec2<f32>) -> f32 {
	let p = vec2<u32>(u32(max(floor(frag_xy.x), 0.0)), u32(max(floor(frag_xy.y), 0.0)));
	let x = p.x & 3u;
	let y = p.y & 3u;
	var row = vec4<f32>(0.0, 8.0, 2.0, 10.0);
	if (y == 1u) {
		row = vec4<f32>(12.0, 4.0, 14.0, 6.0);
	} else if (y == 2u) {
		row = vec4<f32>(3.0, 11.0, 1.0, 9.0);
	} else if (y == 3u) {
		row = vec4<f32>(15.0, 7.0, 13.0, 5.0);
	}
	var b: f32 = row.x;
	if (x == 1u) {
		b = row.y;
	} else if (x == 2u) {
		b = row.z;
	} else if (x == 3u) {
		b = row.w;
	}
	return (b + 0.5) / 16.0;
}

fn visibility_dither_discard(vis_dissolve: u32, vis_y: u32, frag_xy: vec2<f32>) -> bool {
	if (vis_dissolve == 0u) {
		return false;
	}
	let threshold = visibility_dither_threshold(frag_xy);
	if ((vis_y & 0x80000000u) != 0u) {
		return threshold < 1.0 - f32(65535u - vis_dissolve) / 65535.0;
	}
	let vis_fade = 1.0 - f32(vis_dissolve) / 65535.0;
	return vis_fade <= threshold;
}
`

// VisibilityNoReceiveShadowBit is bit 18 (0x40000 = 262144u) of visibility.y in
// [PBRDrawUniform] and [MaterialUniforms], skipping shadow-map evaluation when
// set while keeping direct lighting, IBL, and shadow casting independent (#4269).
const VisibilityNoReceiveShadowBit uint32 = 1 << 18

// encodeDissolveU16 encodes a visibility fade factor into the uint32 dissolve
// lane written to PBRDrawUniform / MaterialUniforms (0 = fully visible, no
// dither; 65535 = fully discarded). Zero and values >= 1 encode as 0 so
// zero-initialized uniforms always render fully opaque.
func encodeDissolveU16(fade float32) uint32 {
	if !finite(fade) || fade <= 0 || fade >= 1 {
		return 0
	}
	d := math.Round(float64(1-fade) * 65535.0)
	if d <= 0 {
		return 0
	}
	if d >= 65535 {
		return 65535
	}
	return uint32(d)
}

// encodeDissolveU16Inverted encodes a fade factor for inverted Bayer dithering
// directly from encodeDissolveU16(1 - fade) so that for any float32 t in (0, 1)
// with primary fade 1-t and secondary fade t, dissolve(1-t, false) +
// dissolve(t, true) == 65535 identically across every single float32 value
// (zero rounding gaps, zero background holes, zero overlap) (#4290).
func encodeDissolveU16Inverted(fade float32) uint32 {
	if !finite(fade) || fade <= 0 || fade >= 1 {
		return 0
	}
	comp := float32(1) - fade
	if comp >= 1 {
		return 65535
	}
	return 65535 - encodeDissolveU16(comp)
}

// encodeVisibilityDither packs the low 16-bit dissolve value and bit 31 invert
// flag for visibility.y in [PBRDrawUniform] and [MaterialUniforms]. Bit 31 is
// only set when the dissolve value is non-zero; when invert is false, the
// output is bit-identical to encodeDissolveU16(fade).
func encodeVisibilityDither(fade float32, invert bool) uint32 {
	if invert {
		d := encodeDissolveU16Inverted(fade)
		if d == 0 {
			return 0
		}
		return d | visibilityDitherInvertBit
	}
	return encodeDissolveU16(fade)
}

// VisibilityTracker diffs per-frame visible object ID sets produced by
// [Queue.Build] (or custom visibility sources) and reports which non-zero IDs
// entered or exited the view without allocating in steady state (#1370).
//
// Entered and Exited slices are sorted ascending for deterministic order across
// runs and alias internal storage valid until the next Update call.
// [VisibilityTracker.Dispatch] snapshots the diff before invoking callbacks so
// re-entrant mutations inside onEnter or onExit cannot corrupt iteration.
type VisibilityTracker struct {
	prev    map[uint64]struct{}
	curr    map[uint64]struct{}
	entered []uint64
	exited  []uint64

	dispatchEntered []uint64
	dispatchExited  []uint64
	dispatching     bool
}

// UpdatePlan diffs the visible non-zero draw IDs in plan (both Opaque and
// Transparent draws) against the previous frame.
func (t *VisibilityTracker) UpdatePlan(plan RenderPlan) {
	if t == nil {
		return
	}
	t.beginUpdate()
	for i := range plan.Opaque {
		t.markVisible(plan.Opaque[i].ID)
	}
	for i := range plan.Transparent {
		t.markVisible(plan.Transparent[i].ID)
	}
	t.endUpdate()
}

// UpdateIDs diffs the non-zero IDs in visibleIDs against the previous frame.
// Duplicate IDs in visibleIDs are deduplicated without extra allocations.
func (t *VisibilityTracker) UpdateIDs(visibleIDs []uint64) {
	if t == nil {
		return
	}
	t.beginUpdate()
	for _, id := range visibleIDs {
		t.markVisible(id)
	}
	t.endUpdate()
}

// MergeIDs unions non-zero IDs from an additional view of the same frame (such
// as the second eye of a stereoscopic render) into the current frame's visible
// set and recomputes Entered and Exited against the frozen prior frame without
// advancing frame history. Steady-state calls perform zero heap allocations.
func (t *VisibilityTracker) MergeIDs(visibleIDs []uint64) {
	if t == nil {
		return
	}
	if t.prev == nil {
		t.prev = make(map[uint64]struct{})
	}
	if t.curr == nil {
		t.curr = make(map[uint64]struct{})
	}
	for _, id := range visibleIDs {
		if id == 0 {
			continue
		}
		t.prev[id] = struct{}{}
	}
	t.entered = t.entered[:0]
	for id := range t.prev {
		if _, was := t.curr[id]; !was {
			t.entered = append(t.entered, id)
		}
	}
	t.exited = t.exited[:0]
	for id := range t.curr {
		if _, now := t.prev[id]; !now {
			t.exited = append(t.exited, id)
		}
	}
	slices.Sort(t.entered)
	slices.Sort(t.exited)
}

func (t *VisibilityTracker) beginUpdate() {
	if t.prev == nil {
		t.prev = make(map[uint64]struct{})
	}
	if t.curr == nil {
		t.curr = make(map[uint64]struct{})
	} else {
		clear(t.curr)
	}
	t.entered = t.entered[:0]
	t.exited = t.exited[:0]
}

func (t *VisibilityTracker) markVisible(id uint64) {
	if id == 0 {
		return
	}
	if _, dup := t.curr[id]; dup {
		return
	}
	t.curr[id] = struct{}{}
	if _, was := t.prev[id]; !was {
		t.entered = append(t.entered, id)
	}
}

func (t *VisibilityTracker) endUpdate() {
	for id := range t.prev {
		if _, now := t.curr[id]; !now {
			t.exited = append(t.exited, id)
		}
	}
	slices.Sort(t.entered)
	slices.Sort(t.exited)
	t.prev, t.curr = t.curr, t.prev
}

// Entered returns the sorted slice of IDs that became visible on the most
// recent Update call. The slice aliases internal storage and remains valid
// until the next Update or Reset call.
func (t *VisibilityTracker) Entered() []uint64 {
	if t == nil {
		return nil
	}
	return t.entered
}

// Exited returns the sorted slice of IDs that stopped being visible on the
// most recent Update call. The slice aliases internal storage and remains valid
// until the next Update or Reset call.
func (t *VisibilityTracker) Exited() []uint64 {
	if t == nil {
		return nil
	}
	return t.exited
}

// Visible reports whether id was visible on the most recent Update call.
func (t *VisibilityTracker) Visible(id uint64) bool {
	if t == nil || id == 0 || t.prev == nil {
		return false
	}
	_, ok := t.prev[id]
	return ok
}

// VisibleCount returns the number of distinct IDs currently visible.
func (t *VisibilityTracker) VisibleCount() int {
	if t == nil {
		return 0
	}
	return len(t.prev)
}

// Reset clears all tracked visibility state while retaining internal storage
// for zero-allocation reuse.
func (t *VisibilityTracker) Reset() {
	if t == nil {
		return
	}
	clear(t.prev)
	clear(t.curr)
	t.entered = t.entered[:0]
	t.exited = t.exited[:0]
}

// Dispatch invokes onEnter for each entered ID and onExit for each exited ID
// from the most recent Update call in deterministic ascending order.
//
// Dispatch snapshots the diff slices before firing callbacks so re-entrant
// calls to UpdatePlan, UpdateIDs, or Reset inside a callback never corrupt the
// active iteration, and ignores nested re-entrant Dispatch calls to prevent
// accidental infinite recursion. Steady-state calls allocate zero bytes.
func (t *VisibilityTracker) Dispatch(onEnter, onExit func(id uint64)) {
	if t == nil || t.dispatching || (onEnter == nil && onExit == nil) {
		return
	}
	t.dispatching = true
	defer func() { t.dispatching = false }()
	t.dispatchEntered = append(t.dispatchEntered[:0], t.entered...)
	t.dispatchExited = append(t.dispatchExited[:0], t.exited...)
	if onEnter != nil {
		for _, id := range t.dispatchEntered {
			onEnter(id)
		}
	}
	if onExit != nil {
		for _, id := range t.dispatchExited {
			onExit(id)
		}
	}
}
