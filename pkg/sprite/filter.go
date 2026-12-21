package sprite

import (
	"image"
	"math"
	"reflect"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// spriteFilterOffscreenIDBase places sprite/layer FilterStack offscreen canvas IDs
	// in a disjoint upper bit prefix from core.OffscreenImage (starting at 1),
	// postfx (1 << 61), lights2d (1 << 62), scene.DrawLit ((1<<62)|(1<<60)),
	// sceneformat ((1<<62)|(1<<61)), and scene.Transition ((1<<62)|(1<<61)|(1<<60)).
	spriteFilterOffscreenIDBase uint64 = 1 << 60

	maxFilterRadius    = 64.0
	maxFilterOffset    = 256.0
	maxFilterPadding   = 256.0
	maxFilterPasses    = 8
	maxFilterDim       = 8192
	maxFilterNestDepth = 8
)

var (
	nextSpriteFilterOffscreenID  atomic.Uint64
	nextSpriteFilterOffscreenVer atomic.Uint64
)

// FilterPadding describes extra transparent margin in points added on each side
// of a filtered Sprite, Batch, or scene.Layer so drop shadows, outer glows, and
// blurs never clip at source bounds.
type FilterPadding struct {
	Left, Top, Right, Bottom float32
}

// UniformFilterPadding returns a FilterPadding with margin r on all four sides.
// Non-positive or non-finite values clamp to 0; values above 256 clamp to 256.
func UniformFilterPadding(r float32) FilterPadding {
	v := sanitizePadSide(r)
	return FilterPadding{Left: v, Top: v, Right: v, Bottom: v}
}

// Add returns the component-wise sum of p and other, sanitized and clamped to safe limits.
func (p FilterPadding) Add(other FilterPadding) FilterPadding {
	return FilterPadding{
		Left:   sanitizePadSide(sanitizePadSide(p.Left) + sanitizePadSide(other.Left)),
		Top:    sanitizePadSide(sanitizePadSide(p.Top) + sanitizePadSide(other.Top)),
		Right:  sanitizePadSide(sanitizePadSide(p.Right) + sanitizePadSide(other.Right)),
		Bottom: sanitizePadSide(sanitizePadSide(p.Bottom) + sanitizePadSide(other.Bottom)),
	}
}

func sanitizePadSide(v float32) float32 {
	f := float64(v)
	if !(f > 0) || math.IsInf(f, 0) {
		return 0
	}
	if f > maxFilterPadding {
		return maxFilterPadding
	}
	return v
}

func sanitizeFilterPadding(p FilterPadding) FilterPadding {
	return FilterPadding{
		Left:   sanitizePadSide(p.Left),
		Top:    sanitizePadSide(p.Top),
		Right:  sanitizePadSide(p.Right),
		Bottom: sanitizePadSide(p.Bottom),
	}
}

func sanitizeFilterRadius(r float32) float32 {
	f := float64(r)
	if !(f > 0) || math.IsInf(f, 0) {
		return 0
	}
	if f > maxFilterRadius {
		return maxFilterRadius
	}
	return r
}

func sanitizeFilterOffset(v float32) float32 {
	f := float64(v)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	if f > maxFilterOffset {
		return maxFilterOffset
	}
	if f < -maxFilterOffset {
		return -maxFilterOffset
	}
	return v
}

func sanitizeFilterPasses(n int) int {
	if n <= 0 {
		return 1
	}
	if n > maxFilterPasses {
		return maxFilterPasses
	}
	return n
}

// Filter is one composable 2D filter pass executed inside a FilterStack over
// a padded offscreen capture of a Sprite, Batch, or scene.Layer.
type Filter interface {
	// Padding returns the extra transparent margin (in points) required on each
	// side of the filter's input so its output never clips.
	Padding() FilterPadding
	// Active reports whether the filter modifies its input. Inactive filters
	// are skipped without allocating intermediate offscreen passes.
	Active() bool
	// Apply renders src (covering w x h points) through this filter into d at
	// rectangle (x, y, w, h). It returns true if it recorded output into d, or
	// false to signal pass-through (caller draws src unchanged).
	Apply(d *core.Drawing, src core.ImageSource, x, y, w, h float32) bool
}

type filterDisposer interface {
	Dispose()
}

type filterStackSlot struct {
	captureID uint64
	passIDs   []uint64
	lastW     int
	lastH     int
}

// FilterStack executes an ordered list of 2D Filters over a reusable padded
// core.OffscreenCanvas capture of a Sprite, Batch, or scene.Layer.
//
// Overflow padding is automatically summed across all active filters so drop
// shadows, outer glows, and blurs never clip at sprite or layer edges.
// Offscreen canvas IDs are reused across frames and across resizes (bumping
// Version in place) so platform offscreen caches never leak bitmaps. Distinct
// filtered targets should normally own separate FilterStack instances; if the
// same FilterStack is accidentally reused across nested targets (such as both
// a parent Layer/Batch and a child Sprite), each nesting depth uses a distinct
// offscreen slot so platform cycle detection never drops the inner draw (falling
// back to unfiltered pass-through beyond max nesting depth). Call Dispose when
// the stack is no longer needed.
type FilterStack struct {
	// Filters are applied in slice order. Nil or inactive filters are skipped.
	Filters []Filter

	slots       []filterStackSlot
	depth       int
	resizeCount int
	disposed    bool
}

// NewFilterStack constructs a FilterStack with filters.
func NewFilterStack(filters ...Filter) *FilterStack {
	return &FilterStack{Filters: filters}
}

// Active reports whether fs is non-nil, not disposed, and contains at least one
// active filter.
func (fs *FilterStack) Active() bool {
	if fs == nil || fs.disposed {
		return false
	}
	for _, f := range fs.Filters {
		if f != nil && f.Active() {
			return true
		}
	}
	return false
}

// Padding returns the total overflow padding required across all active filters
// in fs.
func (fs *FilterStack) Padding() FilterPadding {
	var total FilterPadding
	if fs == nil || fs.disposed {
		return total
	}
	for _, f := range fs.Filters {
		if f != nil && f.Active() {
			total = total.Add(f.Padding())
		}
	}
	return total
}

// Disposed reports whether Dispose has been called on fs.
func (fs *FilterStack) Disposed() bool {
	return fs == nil || fs.disposed
}

// ResizeCount reports how many times fs resized its padded capture dimensions
// after initial sizing (while reusing the same offscreen slot IDs).
func (fs *FilterStack) ResizeCount() int {
	if fs == nil {
		return 0
	}
	return fs.resizeCount
}

// Dispose releases cached offscreen slot metadata and disposes any owned child
// filter pipelines. Calling Dispose more than once is safe and idempotent.
func (fs *FilterStack) Dispose() {
	if fs == nil || fs.disposed {
		return
	}
	fs.disposed = true
	fs.slots = nil
	for _, f := range fs.Filters {
		if d, ok := f.(filterDisposer); ok {
			d.Dispose()
		}
	}
}

func (fs *FilterStack) ensureSlots(depth, w, h, passCount int) {
	for len(fs.slots) <= depth {
		fs.slots = append(fs.slots, filterStackSlot{})
	}
	slot := &fs.slots[depth]
	resized := slot.lastW != 0 && slot.lastH != 0 && (slot.lastW != w || slot.lastH != h)
	if resized && depth == 0 {
		fs.resizeCount++
	}
	slot.lastW, slot.lastH = w, h

	// Keep captureID and existing passIDs across resizes: bumping Version updates
	// the platform offscreen bitmap in place without leaking orphaned IDs.
	if slot.captureID == 0 {
		slot.captureID = spriteFilterOffscreenIDBase | nextSpriteFilterOffscreenID.Add(1)
	}
	need := max(0, passCount-1)
	for len(slot.passIDs) < need {
		slot.passIDs = append(slot.passIDs, spriteFilterOffscreenIDBase|nextSpriteFilterOffscreenID.Add(1))
	}
}

// Draw captures drawContent within bounds (expanded automatically by Padding())
// into a reusable offscreen canvas, applies every active filter in order, and
// composites the filtered result into d at the padded coordinates.
//
// Guards: nil d, nil drawContent, non-positive or non-finite bounds are safe
// no-ops. If fs is nil or has no active filters, drawContent runs directly into
// d without offscreen allocation. If fs has been disposed, Draw is a safe no-op
// that allocates no offscreen canvases. If fs is re-entered while already
// capturing an outer target, each nesting level uses its own offscreen slots
// (falling back to unfiltered pass-through beyond max nesting depth) so cyclic
// offscreen IDs are never emitted.
func (fs *FilterStack) Draw(d *core.Drawing, bounds math2d.Rect, drawContent func(d *core.Drawing)) {
	if d == nil || drawContent == nil {
		return
	}
	if fs == nil {
		drawContent(d)
		return
	}
	if fs.disposed {
		return
	}
	var activeStack [8]Filter
	active := activeStack[:0]
	for _, f := range fs.Filters {
		if f != nil && f.Active() {
			active = append(active, f)
		}
	}
	if len(active) == 0 {
		drawContent(d)
		return
	}
	if !finite(bounds.X) || !finite(bounds.Y) || !finite(bounds.W) || !finite(bounds.H) || !(bounds.W > 0) || !(bounds.H > 0) {
		return
	}

	depth := fs.depth
	if depth >= maxFilterNestDepth {
		drawContent(d)
		return
	}
	fs.depth = depth + 1
	defer func() { fs.depth = depth }()

	pad := fs.Padding()
	x0 := float32(math.Floor(float64(bounds.X) - float64(pad.Left)))
	y0 := float32(math.Floor(float64(bounds.Y) - float64(pad.Top)))
	x1 := float32(math.Ceil(float64(bounds.X) + float64(bounds.W) + float64(pad.Right)))
	y1 := float32(math.Ceil(float64(bounds.Y) + float64(bounds.H) + float64(pad.Bottom)))
	w := x1 - x0
	h := y1 - y0
	if !finite(w) || !finite(h) || !(w > 0) || !(h > 0) {
		return
	}
	fw := math.Ceil(float64(w))
	fh := math.Ceil(float64(h))
	if !(fw > 0) || !(fh > 0) || math.IsInf(fw, 0) || math.IsInf(fh, 0) {
		return
	}
	if fw > maxFilterDim {
		fw = maxFilterDim
		w = maxFilterDim
	}
	if fh > maxFilterDim {
		fh = maxFilterDim
		h = maxFilterDim
	}
	iw := int(fw)
	ih := int(fh)

	fs.ensureSlots(depth, iw, ih, len(active))
	// Allocate ver before drawContent so any nested FilterStack or shared
	// BlurFilter executed inside drawContent receives a strictly higher version,
	// allowing shared filters to detect and avoid cyclic offscreen ID reuse.
	ver := nextSpriteFilterOffscreenVer.Add(1)
	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}

	capDraw := core.NewDrawing(nil)
	if x0 != 0 || y0 != 0 {
		capDraw.Translate(-x0, -y0)
	}
	drawContent(capDraw)

	capOff := &core.OffscreenCanvas{
		ID:      fs.slots[depth].captureID,
		Version: ver,
		Size:    capSize,
		Scale:   1,
		Drawing: capDraw,
	}
	curSrc := core.ImageSource{
		Offscreen: capOff,
		Size:      capSize,
		Version:   ver,
	}

	lastIdx := len(active) - 1
	for i, f := range active {
		if i == lastIdx {
			if !f.Apply(d, curSrc, x0, y0, w, h) {
				d.DrawImageIn(curSrc, x0, y0, w, h)
			}
			return
		}
		passDraw := core.NewDrawing(nil)
		if !f.Apply(passDraw, curSrc, 0, 0, w, h) {
			continue
		}
		passOff := &core.OffscreenCanvas{
			ID:      fs.slots[depth].passIDs[i],
			Version: ver,
			Size:    capSize,
			Scale:   1,
			Drawing: passDraw,
		}
		curSrc = core.ImageSource{
			Offscreen: passOff,
			Size:      capSize,
			Version:   ver,
		}
	}
}

// --- Built-in Filter 1: DropShadowFilter ---

// DropShadowFilter renders an offset, optionally blurred shadow behind its
// source pixels. Automatic overflow padding covers OffsetX/OffsetY plus Blur
// so the shadow never clips at sprite or layer edges.
type DropShadowFilter struct {
	// OffsetX and OffsetY shift the shadow in points (positive right/down).
	OffsetX, OffsetY float32
	// Blur is the Gaussian blur radius in points (clamped to [0, 64]; <= 0 is crisp).
	Blur float32
	// Color sets the shadow RGB color (and optional alpha multiplier). Zero defaults to black.
	Color core.Color
	// Alpha sets the shadow opacity in [0, 1]. Values <= 0 or NaN disable the shadow.
	Alpha float32
}

func (f *DropShadowFilter) effectiveAlpha() float64 {
	if f == nil || !finite(f.Alpha) || !(f.Alpha > 0) {
		return 0
	}
	a := clampUnit(float64(f.Alpha))
	if f.Color != 0 {
		_, _, _, ca := f.Color.Components()
		a *= ca
	}
	return clampUnit(a)
}

// Active reports whether f draws a visible drop shadow.
func (f *DropShadowFilter) Active() bool {
	return f.effectiveAlpha() > 0
}

// Padding returns the asymmetric margin covering OffsetX/OffsetY and Blur.
func (f *DropShadowFilter) Padding() FilterPadding {
	if !f.Active() {
		return FilterPadding{}
	}
	ox := sanitizeFilterOffset(f.OffsetX)
	oy := sanitizeFilterOffset(f.OffsetY)
	blur := float32(math.Ceil(float64(sanitizeFilterRadius(f.Blur))))
	var p FilterPadding
	if ox < 0 {
		p.Left = -ox
	} else {
		p.Right = ox
	}
	if oy < 0 {
		p.Top = -oy
	} else {
		p.Bottom = oy
	}
	p.Left = sanitizePadSide(p.Left + blur)
	p.Right = sanitizePadSide(p.Right + blur)
	p.Top = sanitizePadSide(p.Top + blur)
	p.Bottom = sanitizePadSide(p.Bottom + blur)
	return p
}

// Apply renders the drop shadow behind src into d at (x, y, w, h).
func (f *DropShadowFilter) Apply(d *core.Drawing, src core.ImageSource, x, y, w, h float32) bool {
	effA := f.effectiveAlpha()
	if effA <= 0 {
		return false
	}
	ox := sanitizeFilterOffset(f.OffsetX)
	oy := sanitizeFilterOffset(f.OffsetY)
	blur := sanitizeFilterRadius(f.Blur)
	sr, sg, sb, _ := f.Color.Components()

	if prog, err := dropShadowProgram(); err == nil && prog != nil {
		u := core.Uniforms{
			"Offset":      []float64{float64(ox), float64(oy)},
			"Blur":        float64(blur),
			"ShadowColor": []float64{sr, sg, sb, effA},
		}
		d.DrawShader(prog.Paint(u, src), x, y, w, h)
		return true
	}
	// Graceful -tags nsgo_noshader fallback: offset tinted shadow behind original src.
	shadowCol := core.RGBA(uint32(toByte8(sr))<<16|uint32(toByte8(sg))<<8|uint32(toByte8(sb)), float32(effA))
	if shadowCol == 0 {
		shadowCol = core.Color(toByte8(effA))
	}
	d.DrawTintedImageIn(src, shadowCol, x+ox, y+oy, w, h)
	d.DrawImageIn(src, x, y, w, h)
	return true
}

const dropShadowShaderSource = `package main

var Offset vec2
var Blur float
var ShadowColor vec4

func sampleAlpha(p vec2, sz vec2) float {
	if p.x < 0.0 || p.y < 0.0 || p.x >= sz.x || p.y >= sz.y {
		return 0.0
	}
	return image0At(p).a
}

func Fragment(dst vec4, pos vec2) vec4 {
	rSize := max(rectSize(), vec2(1.0))
	iSize := image0Size()
	scale := iSize / rSize
	p := pos * scale
	fg := image0At(p)

	sp := (pos - Offset) * scale
	var sa float
	if Blur <= 0.0 {
		sa = sampleAlpha(sp, iSize)
	} else {
		r := min(Blur, 64.0) * max(scale.x, scale.y)
		step := max(1.0, r/4.0)
		sigma := max(r*0.5, 0.25)
		invTwoS2 := 0.5 / (sigma * sigma)
		acc := 0.0
		wSum := 0.0
		for iy := 0; iy < 9; iy++ {
			dy := (float(iy) - 4.0) * step
			wy := exp(-dy * dy * invTwoS2)
			for ix := 0; ix < 9; ix++ {
				dx := (float(ix) - 4.0) * step
				w := wy * exp(-dx*dx*invTwoS2)
				acc += sampleAlpha(sp+vec2(dx, dy), iSize) * w
				wSum += w
			}
		}
		if wSum > 0.0 {
			sa = acc / wSum
		}
	}

	shA := clamp(sa*ShadowColor.a, 0.0, 1.0)
	shadow := vec4(ShadowColor.rgb*shA, shA)
	return fg + shadow*(1.0-fg.a)
}
`

var (
	dropShadowProgMu   sync.Mutex
	dropShadowProg     *core.ShaderProgram
	dropShadowProgErr  error
	dropShadowProgDone bool
)

func dropShadowProgram() (*core.ShaderProgram, error) {
	dropShadowProgMu.Lock()
	defer dropShadowProgMu.Unlock()
	if !dropShadowProgDone {
		dropShadowProg, dropShadowProgErr = core.CompileShader(dropShadowShaderSource)
		dropShadowProgDone = true
	}
	return dropShadowProg, dropShadowProgErr
}

// --- Built-in Filter 2: GlowFilter ---

// GlowFilter renders a soft outer glow (or inner glow when Inner is true)
// around the silhouette of its source pixels. Outer glows automatically pad
// bounds by ceil(Radius) so the halo never clips.
type GlowFilter struct {
	// Radius is the glow reach in points, clamped to [0, 64]. Values <= 0 or NaN disable the glow.
	Radius float32
	// Color is the glow color (RGB; alpha multiplies Intensity when Color != 0).
	Color core.Color
	// Intensity scales the glow opacity (clamped to [0, 10]). Values <= 0 or NaN disable the glow.
	Intensity float32
	// Inner switches from outer halo glow (false, default) to inward edge glow (true).
	Inner bool
}

func (f *GlowFilter) effectiveIntensity() float64 {
	if f == nil || !finite(f.Intensity) || !(f.Intensity > 0) {
		return 0
	}
	v := float64(f.Intensity)
	if v > 10 {
		v = 10
	}
	if f.Color != 0 {
		_, _, _, ca := f.Color.Components()
		v *= ca
	}
	return v
}

// Active reports whether f renders a visible glow.
func (f *GlowFilter) Active() bool {
	if f == nil {
		return false
	}
	return sanitizeFilterRadius(f.Radius) > 0 && f.effectiveIntensity() > 0
}

// Padding returns ceil(Radius) on every side for outer glows, and zero for inner glows.
func (f *GlowFilter) Padding() FilterPadding {
	if !f.Active() || f.Inner {
		return FilterPadding{}
	}
	return UniformFilterPadding(float32(math.Ceil(float64(sanitizeFilterRadius(f.Radius)))))
}

// Apply renders the glow around src into d at (x, y, w, h).
func (f *GlowFilter) Apply(d *core.Drawing, src core.ImageSource, x, y, w, h float32) bool {
	if !f.Active() {
		return false
	}
	prog, err := glowProgram()
	if err != nil || prog == nil {
		return false
	}
	gr, gg, gb, _ := f.Color.Components()
	inner := 0.0
	if f.Inner {
		inner = 1.0
	}
	u := core.Uniforms{
		"Radius":    float64(sanitizeFilterRadius(f.Radius)),
		"GlowColor": []float64{gr, gg, gb, 1.0},
		"Intensity": f.effectiveIntensity(),
		"Inner":     inner,
	}
	d.DrawShader(prog.Paint(u, src), x, y, w, h)
	return true
}

const glowShaderSource = `package main

var Radius float
var GlowColor vec4
var Intensity float
var Inner float

func sampleAlpha(p vec2, sz vec2) float {
	if p.x < 0.0 || p.y < 0.0 || p.x >= sz.x || p.y >= sz.y {
		return 0.0
	}
	return image0At(p).a
}

func Fragment(dst vec4, pos vec2) vec4 {
	rSize := max(rectSize(), vec2(1.0))
	iSize := image0Size()
	scale := iSize / rSize
	p := pos * scale
	fg := image0At(p)

	r := min(max(Radius, 0.0), 64.0) * max(scale.x, scale.y)
	if !(r > 0.0) || !(Intensity > 0.0) {
		return fg
	}
	step := max(1.0, r/4.0)
	sigma := max(r*0.5, 0.25)
	invTwoS2 := 0.5 / (sigma * sigma)
	acc := 0.0
	wSum := 0.0
	for iy := 0; iy < 9; iy++ {
		dy := (float(iy) - 4.0) * step
		wy := exp(-dy * dy * invTwoS2)
		for ix := 0; ix < 9; ix++ {
			dx := (float(ix) - 4.0) * step
			w := wy * exp(-dx*dx*invTwoS2)
			acc += sampleAlpha(p+vec2(dx, dy), iSize) * w
			wSum += w
		}
	}
	ga := 0.0
	if wSum > 0.0 {
		ga = acc / wSum
	}
	if Inner > 0.5 {
		if fg.a <= 0.0 {
			return vec4(0.0)
		}
		edge := clamp((1.0-ga)*Intensity, 0.0, 1.0)
		return vec4(mix(fg.rgb, GlowColor.rgb*fg.a, edge), fg.a)
	}
	strength := clamp(ga*Intensity, 0.0, 1.0)
	glow := vec4(GlowColor.rgb*strength, strength)
	return fg + glow*(1.0-fg.a)
}
`

var (
	glowProgMu   sync.Mutex
	glowProg     *core.ShaderProgram
	glowProgErr  error
	glowProgDone bool
)

func glowProgram() (*core.ShaderProgram, error) {
	glowProgMu.Lock()
	defer glowProgMu.Unlock()
	if !glowProgDone {
		glowProg, glowProgErr = core.CompileShader(glowShaderSource)
		glowProgDone = true
	}
	return glowProg, glowProgErr
}

// --- Built-in Filter 3: BlurFilter ---

// BlurFilter runs a separable multi-pass 1D horizontal + vertical Gaussian blur
// over its input using reusable offscreen canvases. Automatic overflow padding
type blurFilterSlot struct {
	ids     []uint64
	lastVer uint64
}

// BlurFilter runs a separable two-pass Gaussian blur (horizontal then vertical,
// repeated Passes times) over its input. Automatic overflow padding expands
// bounds so blurred edges never clip. Distinct filtered targets should normally
// own separate BlurFilter instances; if the same BlurFilter is shared across
// nested targets or repeated in one FilterStack, each conflicting pass uses a
// distinct offscreen slot to avoid cyclic offscreen IDs.
type BlurFilter struct {
	// Radius is the blur reach in points, clamped to [0, 64]. Values <= 0 or NaN disable the blur.
	Radius float32
	// Passes is the number of horizontal+vertical blur iterations (<= 0 defaults to 1, capped at 8).
	Passes int

	slots []blurFilterSlot
	depth int
}

// Active reports whether f blurs its input.
func (f *BlurFilter) Active() bool {
	return f != nil && sanitizeFilterRadius(f.Radius) > 0
}

// Padding returns ceil(Radius * Passes) capped at 256 points on every side.
func (f *BlurFilter) Padding() FilterPadding {
	if !f.Active() {
		return FilterPadding{}
	}
	r := sanitizeFilterRadius(f.Radius)
	p := sanitizeFilterPasses(f.Passes)
	return UniformFilterPadding(float32(math.Ceil(float64(r) * float64(p))))
}

// Dispose releases cached offscreen slot IDs held by f.
func (f *BlurFilter) Dispose() {
	if f == nil {
		return
	}
	f.slots = nil
}

func (f *BlurFilter) ensureSlots(slotIdx, n int, ver uint64) []uint64 {
	for len(f.slots) <= slotIdx {
		f.slots = append(f.slots, blurFilterSlot{})
	}
	slot := &f.slots[slotIdx]
	for len(slot.ids) < n {
		slot.ids = append(slot.ids, spriteFilterOffscreenIDBase|nextSpriteFilterOffscreenID.Add(1))
	}
	slot.lastVer = ver
	return slot.ids
}

// Apply runs the separable Gaussian blur passes over src into d at (x, y, w, h).
func (f *BlurFilter) Apply(d *core.Drawing, src core.ImageSource, x, y, w, h float32) bool {
	if !f.Active() {
		return false
	}
	prog, err := blur1DProgram()
	if err != nil || prog == nil {
		return false
	}
	depth := f.depth
	if depth >= maxFilterNestDepth {
		return false
	}
	f.depth = depth + 1
	defer func() { f.depth = depth }()

	var srcVer uint64
	if src.Offscreen != nil {
		srcVer = src.Offscreen.Version
	}
	slotIdx := depth
	for slotIdx < maxFilterNestDepth {
		if slotIdx >= len(f.slots) || srcVer == 0 || f.slots[slotIdx].lastVer <= srcVer {
			break
		}
		slotIdx++
	}
	if slotIdx >= maxFilterNestDepth {
		return false
	}

	r := float64(sanitizeFilterRadius(f.Radius))
	passes := sanitizeFilterPasses(f.Passes)
	totalSteps := passes * 2
	ver := nextSpriteFilterOffscreenVer.Add(1)
	slotIDs := f.ensureSlots(slotIdx, totalSteps-1, ver)
	sz := core.Size{Width: core.Points(w), Height: core.Points(h)}

	cur := src
	for step := range totalSteps {
		dir := []float64{1, 0}
		if step%2 == 1 {
			dir = []float64{0, 1}
		}
		u := core.Uniforms{
			"Radius":    r,
			"Direction": dir,
		}
		paint := prog.Paint(u, cur)
		if step == totalSteps-1 {
			d.DrawShader(paint, x, y, w, h)
			return true
		}
		sub := core.NewDrawing(nil)
		sub.DrawShader(paint, 0, 0, w, h)
		off := &core.OffscreenCanvas{
			ID:      slotIDs[step],
			Version: ver,
			Size:    sz,
			Scale:   1,
			Drawing: sub,
		}
		cur = core.ImageSource{Offscreen: off, Size: sz, Version: ver}
	}
	return true
}

const blur1DShaderSource = `package main

var Radius float
var Direction vec2

func Fragment(dst vec4, pos vec2) vec4 {
	rSize := max(rectSize(), vec2(1.0))
	iSize := image0Size()
	scale := iSize / rSize
	p := pos * scale
	c := image0At(p)
	r := min(max(Radius, 0.0), 64.0) * max(scale.x, scale.y)
	if !(r > 0.0) {
		return c
	}
	step := 1.0
	if r > 6.0 {
		step = r / 6.0
	}
	sigma := max(r*0.5, 0.25)
	invTwoS2 := 0.5 / (sigma * sigma)
	lo := vec2(0.5, 0.5)
	hi := max(iSize-vec2(0.5, 0.5), lo)
	acc := vec4(0.0)
	wSum := 0.0
	for i := 0; i < 13; i++ {
		k := float(i) - 6.0
		d := k * step
		wt := exp(-d * d * invTwoS2)
		sp := clamp(p+Direction*d, lo, hi)
		acc += image0At(sp) * wt
		wSum += wt
	}
	if !(wSum > 0.0) {
		return c
	}
	out := acc / wSum
	a := clamp(out.a, 0.0, 1.0)
	return vec4(clamp(out.rgb, vec3(0.0), vec3(a)), a)
}
`

var (
	blur1DProgMu   sync.Mutex
	blur1DProg     *core.ShaderProgram
	blur1DProgErr  error
	blur1DProgDone bool
)

func blur1DProgram() (*core.ShaderProgram, error) {
	blur1DProgMu.Lock()
	defer blur1DProgMu.Unlock()
	if !blur1DProgDone {
		blur1DProg, blur1DProgErr = core.CompileShader(blur1DShaderSource)
		blur1DProgDone = true
	}
	return blur1DProg, blur1DProgErr
}

// --- Built-in Filter 4: ColorMatrixFilter ---

// ColorMatrixFilter applies a 4x5 straight-alpha ColorMatrix to its input
// (unpremultiplying before applying the matrix and re-premultiplying afterward).
type ColorMatrixFilter struct {
	// Matrix is the 4x5 straight-alpha RGBA color transform.
	Matrix ColorMatrix

	cpuImg *image.RGBA
	cpuVer uint64
}

// Active reports whether f transforms colors (non-identity matrix).
func (f *ColorMatrixFilter) Active() bool {
	if f == nil {
		return false
	}
	return !isIdentityColorMatrix(sanitizeColorMatrix(f.Matrix))
}

// Padding returns zero padding because ColorMatrixFilter is a per-pixel filter.
func (f *ColorMatrixFilter) Padding() FilterPadding {
	return FilterPadding{}
}

// Dispose releases any cached CPU fallback buffer.
func (f *ColorMatrixFilter) Dispose() {
	if f == nil {
		return
	}
	f.cpuImg = nil
}

// Apply transforms src through Matrix into d at (x, y, w, h).
func (f *ColorMatrixFilter) Apply(d *core.Drawing, src core.ImageSource, x, y, w, h float32) bool {
	if !f.Active() {
		return false
	}
	if prog, err := colorMatrixDrawProgram(); err == nil && prog != nil {
		d.DrawShader(prog.Paint(colorMatrixUniforms(f.Matrix), src), x, y, w, h)
		return true
	}
	// Graceful -tags nsgo_noshader CPU fallback when pixels are directly available.
	if src.Pixels != nil && !src.Pixels.Rect.Empty() {
		b := src.Pixels.Rect
		bw, bh := b.Dx(), b.Dy()
		if f.cpuImg == nil || f.cpuImg.Rect.Dx() != bw || f.cpuImg.Rect.Dy() != bh {
			f.cpuImg = image.NewRGBA(image.Rect(0, 0, bw, bh))
		}
		scm := sanitizeColorMatrix(f.Matrix)
		hasAlphaOffset := scm[19] != 0
		for py := range bh {
			sRow := (b.Min.Y + py - src.Pixels.Rect.Min.Y) * src.Pixels.Stride
			dRow := py * f.cpuImg.Stride
			for px := range bw {
				si := sRow + px*4
				di := dRow + px*4
				pa := src.Pixels.Pix[si+3]
				if pa == 0 && !hasAlphaOffset {
					f.cpuImg.Pix[di+0] = 0
					f.cpuImg.Pix[di+1] = 0
					f.cpuImg.Pix[di+2] = 0
					f.cpuImg.Pix[di+3] = 0
					continue
				}
				nr, ng, nb, na := applyColorMatrixPremul(
					float64(src.Pixels.Pix[si+0])/255,
					float64(src.Pixels.Pix[si+1])/255,
					float64(src.Pixels.Pix[si+2])/255,
					float64(pa)/255,
					scm,
				)
				f.cpuImg.Pix[di+0] = toByte8(nr)
				f.cpuImg.Pix[di+1] = toByte8(ng)
				f.cpuImg.Pix[di+2] = toByte8(nb)
				f.cpuImg.Pix[di+3] = toByte8(na)
			}
		}
		f.cpuVer = nextEffectVersion.Add(1)
		d.DrawImageIn(core.ImageSource{
			Pixels:  f.cpuImg,
			Size:    core.Size{Width: core.Points(w), Height: core.Points(h)},
			Version: f.cpuVer,
		}, x, y, w, h)
		return true
	}
	return false
}

// --- Built-in Filter 5: ChainFilter ---

// FilterChain is the structural interface satisfied by *postfx.Chain (and custom
// compiled fragment chains), keeping stable pkg/sprite decoupled from experimental
// pkg/postfx while accepting *postfx.Chain directly.
type FilterChain interface {
	Len() int
	Program() *core.ShaderProgram
	Uniforms(perEffect []core.Uniforms) core.Uniforms
	Images(frame core.ImageSource, perEffect []core.ImageSource) []core.ImageSource
	MaxSampleOffset(perEffect []core.Uniforms) float64
}

// FilterPipeline is the structural interface satisfied by *postfx.Pipeline for
// executing multi-pass postfx chains inside ChainFilter.
type FilterPipeline interface {
	Len() int
	Disposed() bool
	Draw(d *core.Drawing, src core.ImageSource, bounds core.Bounds, perEffect []core.Uniforms, textures []core.ImageSource)
	Dispose()
}

func isNilInterface(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map, reflect.Func, reflect.Chan:
		return rv.IsNil()
	}
	return false
}

func isZeroImageSource(s core.ImageSource) bool {
	return s.URI == "" && len(s.Data) == 0 && s.Pixels == nil && s.Offscreen == nil && len(s.Variants) == 0
}

// ChainFilter wraps any compiled FilterChain (such as *postfx.Chain) or
// FilterPipeline (such as *postfx.Pipeline for multi-pass chains) as a
// composable 2D Filter with optional per-effect uniforms and auxiliary textures.
// Overflow padding is derived automatically from Chain.MaxSampleOffset(Uniforms)
// plus ExtraPadding.
type ChainFilter struct {
	// Chain is the compiled FilterChain (such as *postfx.Chain) to execute.
	Chain FilterChain
	// Pipeline is an optional FilterPipeline (such as *postfx.Pipeline) for multi-pass chains.
	// When set, Pipeline.Draw executes instead of Chain.Program().
	Pipeline FilterPipeline
	// Uniforms holds optional per-effect uniforms in Chain/Pipeline order.
	Uniforms []core.Uniforms
	// Textures holds optional per-effect auxiliary textures in Chain/Pipeline order.
	Textures []core.ImageSource
	// ExtraPadding adds optional extra margin beyond Chain.MaxSampleOffset (for example when an AnimatedNode drives sample reach or when using Pipeline directly).
	ExtraPadding FilterPadding
}

// NewChainFilter returns a ChainFilter executing chain (such as *postfx.Chain)
// with optional per-effect uniforms and auxiliary textures.
func NewChainFilter(chain FilterChain, uniforms []core.Uniforms, textures []core.ImageSource) *ChainFilter {
	return &ChainFilter{
		Chain:    chain,
		Uniforms: uniforms,
		Textures: textures,
	}
}

// NewPipelineFilter returns a ChainFilter executing a multi-pass FilterPipeline
// (such as *postfx.Pipeline) with explicit overflow padding, uniforms, and textures.
func NewPipelineFilter(pipeline FilterPipeline, padding FilterPadding, uniforms []core.Uniforms, textures []core.ImageSource) *ChainFilter {
	return &ChainFilter{
		Pipeline:     pipeline,
		Uniforms:     uniforms,
		Textures:     textures,
		ExtraPadding: padding,
	}
}

func (f *ChainFilter) activePipeline() FilterPipeline {
	if f == nil || isNilInterface(f.Pipeline) || f.Pipeline.Disposed() || f.Pipeline.Len() <= 0 {
		return nil
	}
	return f.Pipeline
}

func (f *ChainFilter) activeChain() FilterChain {
	if f == nil || isNilInterface(f.Chain) || f.Chain.Len() <= 0 {
		return nil
	}
	return f.Chain
}

// Active reports whether f has an active, non-disposed Pipeline or a non-empty Chain.
func (f *ChainFilter) Active() bool {
	return f.activePipeline() != nil || f.activeChain() != nil
}

// Padding returns Chain.MaxSampleOffset(Uniforms) plus ExtraPadding.
func (f *ChainFilter) Padding() FilterPadding {
	if !f.Active() {
		return FilterPadding{}
	}
	var base FilterPadding
	if ch := f.activeChain(); ch != nil {
		reach := float32(math.Ceil(ch.MaxSampleOffset(f.Uniforms)))
		base = UniformFilterPadding(reach)
	}
	return base.Add(sanitizeFilterPadding(f.ExtraPadding))
}

// Dispose disposes f.Pipeline if set.
func (f *ChainFilter) Dispose() {
	if f == nil {
		return
	}
	if !isNilInterface(f.Pipeline) {
		f.Pipeline.Dispose()
	}
}

// Apply runs f.Pipeline (when set, non-disposed, and non-empty) or
// f.Chain.Program() over src into d at (x, y, w, h). On builds without shader
// compilation (-tags nsgo_noshader), Chain.Program() is nil and Apply degrades
// gracefully by returning false (pass-through).
func (f *ChainFilter) Apply(d *core.Drawing, src core.ImageSource, x, y, w, h float32) bool {
	if p := f.activePipeline(); p != nil {
		p.Draw(d, src, core.Bounds{
			Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
			Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
		}, f.Uniforms, f.Textures)
		return true
	}
	ch := f.activeChain()
	if ch == nil {
		return false
	}
	prog := ch.Program()
	if prog == nil {
		return false
	}
	u := ch.Uniforms(f.Uniforms)
	imgs := ch.Images(src, f.Textures)
	end := len(imgs)
	for end > 1 && isZeroImageSource(imgs[end-1]) {
		end--
	}
	d.DrawShader(prog.Paint(u, imgs[:end]...), x, y, w, h)
	return true
}
