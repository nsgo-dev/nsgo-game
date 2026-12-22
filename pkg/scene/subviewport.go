package scene

import (
	"math"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// Top-4-bit offscreen ID prefix 0xC reserved for pkg/scene SubViewport
	// (and SplitViewport per-viewport shader isolation), strictly disjoint from
	// core.OffscreenImage (0x0), pkg/sprite (0x1), pkg/postfx (0x2), pkg/lights2d (0x4),
	// pkg/scene DrawLit (0x5), pkg/sceneformat lit (0x6), pkg/scene Transition (0x7),
	// pkg/scene CanvasGroup/Isolate/CachedGroup (0x8), pkg/scene BackBufferCopy (0x9),
	// pkg/sceneformat CanvasGroup/Isolate/CacheAsTexture (0xA),
	// pkg/sceneformat BackBufferCopy (0xB), and pkg/screen StretchViewport (0xD).
	sceneSubViewportOffscreenIDBase uint64 = uint64(0xC) << 60

	maxSubViewportDim    = maxCompositingDim
	maxSubViewportPixels = maxCompositingPixels
)

var (
	nextSceneSubViewportOffscreenID  atomic.Uint64
	nextSceneSubViewportOffscreenVer atomic.Uint64
)

// SubViewportFilter selects how SubViewport.Draw samples the offscreen surface
// when blitting it onto a parent drawing.
type SubViewportFilter uint8

const (
	// SubViewportFilterLinear enables smooth image filtering (Drawing.SetImageSmoothing(true), default).
	SubViewportFilterLinear SubViewportFilter = iota
	// SubViewportFilterNearest uses crisp nearest-neighbor filtering (Drawing.SetImageSmoothing(false)).
	SubViewportFilterNearest
)

// String returns the filter's name.
func (f SubViewportFilter) String() string {
	switch f {
	case SubViewportFilterLinear:
		return "linear"
	case SubViewportFilterNearest:
		return "nearest"
	default:
		return "unknown"
	}
}

// SubViewportUpdateMode controls when Render, RenderScene, and RenderSceneLit
// re-record the offscreen drawing.
type SubViewportUpdateMode uint8

const (
	// SubViewportUpdateAlways re-renders on every Render call (default).
	SubViewportUpdateAlways SubViewportUpdateMode = iota
	// SubViewportUpdateWhenDirty renders once initially and again only after MarkDirty, Resize, or configuration changes.
	SubViewportUpdateWhenDirty
	// SubViewportUpdateOnce renders once (and once after MarkDirty, Resize, or switching back into SubViewportUpdateOnce), then skips subsequent calls.
	SubViewportUpdateOnce
	// SubViewportUpdateDisabled skips all rendering calls while retaining any previously rendered image.
	SubViewportUpdateDisabled
)

// String returns the update mode's name.
func (m SubViewportUpdateMode) String() string {
	switch m {
	case SubViewportUpdateAlways:
		return "always"
	case SubViewportUpdateWhenDirty:
		return "when_dirty"
	case SubViewportUpdateOnce:
		return "once"
	case SubViewportUpdateDisabled:
		return "disabled"
	default:
		return "unknown"
	}
}

// SubViewport renders an independent 2D drawing, Scene, or 2D-lit Scene into an
// offscreen texture (*core.OffscreenImage when Scope is set, or a standalone
// *core.OffscreenCanvas with offscreen ID prefix 0xC when Scope is nil) that can
// be displayed inside another Scene, sprite, UI element, or shader via
// ImageSource and Draw.
//
// Call Close to release retained resources early; Close is idempotent. When
// bound to a *core.Scope, SubViewport registers cleanup on a dedicated child
// scope so resizing or recreating the offscreen image never accumulates
// cleanups on the parent scope and disposal releases resources automatically.
type SubViewport struct {
	// Scope optionally owns a retained *core.OffscreenImage whose lifetime is tied to Scope.
	// When nil, SubViewport manages a standalone *core.OffscreenCanvas.
	Scope *core.Scope
	// Width and Height are the logical viewport dimensions in points (must be finite and > 0).
	Width, Height float32
	// Scale sets the backing pixel scale (supersampling / DPI multiplier). Zero defaults to 1;
	// non-zero values must be finite and positive.
	Scale float32
	// ClearColor fills the offscreen surface before each render when its alpha channel is non-zero.
	// Zero (or core.Transparent / alpha 0) leaves the offscreen surface transparent.
	ClearColor core.Color
	// Filter selects linear (SubViewportFilterLinear, default) or nearest-neighbor
	// (SubViewportFilterNearest) sampling when Draw blits the viewport onto a parent canvas.
	Filter SubViewportFilter
	// UpdateMode controls when Render, RenderScene, and RenderSceneLit re-record the offscreen drawing.
	// Its zero value is SubViewportUpdateAlways.
	UpdateMode SubViewportUpdateMode
	// Shader optionally shades the viewport image via Drawing.SetShader when Draw blits it onto a parent canvas.
	Shader core.ShaderPaint

	dirty          bool
	hasRendered    bool
	closed         bool
	renderCount    uint64
	offID          uint64
	cachedOff      *core.OffscreenCanvas
	cachedSrc      core.ImageSource
	offImg         *core.OffscreenImage
	ownerScope     *core.Scope
	imgScope       *core.Scope
	boundScope     *core.Scope
	lastW, lastH   float32
	lastScale      float32
	lastClearColor core.Color
	lastUpdateMode SubViewportUpdateMode
	pendingDraw    func(*core.Drawing)
}

// NewSubViewport returns a SubViewport with the given logical dimensions, Scale 1,
// SubViewportFilterLinear, and SubViewportUpdateAlways.
func NewSubViewport(width, height float32) *SubViewport {
	return &SubViewport{
		Width:  width,
		Height: height,
		Scale:  1,
		dirty:  true,
	}
}

// NewSubViewportWithScope returns a SubViewport backed by a retained *core.OffscreenImage
// owned by a child scope of cx. When cx is disposed, the viewport closes automatically.
// If cx is already disposed, the returned viewport starts closed.
func NewSubViewportWithScope(cx *core.Scope, width, height float32) *SubViewport {
	sv := &SubViewport{
		Scope:  cx,
		Width:  width,
		Height: height,
		Scale:  1,
		dirty:  true,
	}
	if cx != nil {
		if cx.Disposed() {
			sv.closed = true
			return sv
		}
		sv.ensureOwnerScope()
	}
	return sv
}

// Resize updates the logical viewport dimensions and marks the viewport dirty
// when the dimensions change. Non-positive or non-finite dimensions are ignored.
func (v *SubViewport) Resize(width, height float32) {
	if v == nil || v.isClosed() {
		return
	}
	if !isFinite32(width) || !isFinite32(height) || !(width > 0) || !(height > 0) {
		return
	}
	if v.Width == width && v.Height == height {
		return
	}
	v.Width = width
	v.Height = height
	v.dirty = true
}

// MarkDirty marks the viewport dirty so the next Render, RenderScene, or
// RenderSceneLit re-records under SubViewportUpdateWhenDirty or SubViewportUpdateOnce.
func (v *SubViewport) MarkDirty() {
	if v == nil || v.isClosed() {
		return
	}
	v.dirty = true
}

// Dirty reports whether the viewport needs rendering before its cached image reflects
// the latest configuration or MarkDirty call. Returns false if nil or closed.
func (v *SubViewport) Dirty() bool {
	if v == nil || v.isClosed() {
		return false
	}
	if v.dirty || !v.hasRendered {
		return true
	}
	if v.Scope != nil && (v.offImg == nil || v.offImg.Released()) {
		return true
	}
	if v.Scope == nil && v.cachedOff == nil {
		return true
	}
	w, h, scale, ok := v.resolvedDimensions()
	if !ok {
		return false
	}
	return w != v.lastW || h != v.lastH || scale != v.lastScale || v.ClearColor != v.lastClearColor || v.Scope != v.boundScope
}

// RenderCount returns the total number of times the viewport has recorded its offscreen drawing.
func (v *SubViewport) RenderCount() uint64 {
	if v == nil {
		return 0
	}
	return v.renderCount
}

// Closed reports whether Close has been called or the owning Scope has been disposed.
func (v *SubViewport) Closed() bool {
	return v.isClosed()
}

// OffscreenImage returns the underlying *core.OffscreenImage when Scope-backed and active, or nil.
func (v *SubViewport) OffscreenImage() *core.OffscreenImage {
	if v == nil || v.isClosed() {
		return nil
	}
	if v.offImg != nil && v.offImg.Released() {
		return nil
	}
	return v.offImg
}

// Close releases the offscreen image and disposes the viewport's child scope if any.
// Close is idempotent; calling Render, Draw, or ImageSource afterwards is a safe no-op.
func (v *SubViewport) Close() {
	if v == nil || v.closed {
		return
	}
	v.closed = true
	owner := v.ownerScope
	img := v.offImg
	v.ownerScope = nil
	v.imgScope = nil
	v.boundScope = nil
	v.offImg = nil
	v.cachedOff = nil
	v.cachedSrc = core.ImageSource{}
	v.pendingDraw = nil
	if owner != nil && !owner.Disposed() {
		owner.Dispose()
	} else if img != nil && !img.Released() {
		img.Release()
	}
}

func (v *SubViewport) closeFromOwner(owner *core.Scope) {
	if v == nil || v.ownerScope != owner {
		return
	}
	v.closeFromScope()
}

func (v *SubViewport) closeFromScope() {
	if v == nil {
		return
	}
	v.closed = true
	v.ownerScope = nil
	v.imgScope = nil
	v.boundScope = nil
	v.offImg = nil
	v.cachedOff = nil
	v.cachedSrc = core.ImageSource{}
	v.pendingDraw = nil
}

func (v *SubViewport) isClosed() bool {
	if v == nil || v.closed {
		return true
	}
	if v.Scope != nil && v.Scope.Disposed() {
		v.closeFromScope()
		return true
	}
	return false
}

func (v *SubViewport) ensureOwnerScope() bool {
	if v.Scope == nil || v.Scope.Disposed() {
		return false
	}
	if v.ownerScope != nil && !v.ownerScope.Disposed() && v.boundScope == v.Scope {
		return true
	}
	// Release any previous child scope before binding to a new parent Scope.
	// Clear ownerScope before Dispose so closeFromOwner treats the detach as a rebind, not a Close.
	if prev := v.ownerScope; prev != nil && !prev.Disposed() {
		v.ownerScope = nil
		v.imgScope = nil
		v.offImg = nil
		v.boundScope = nil
		v.cachedSrc = core.ImageSource{}
		prev.Dispose()
	}
	var child *core.Scope
	v.Scope.Run(func() {
		child = v.Scope.Child()
	})
	if child == nil || child.Disposed() {
		return false
	}
	v.ownerScope = child
	v.boundScope = v.Scope
	// Register cleanup inside child.Run so Cleanup attaches to child (not parent v.Scope).
	child.Run(func() {
		child.Cleanup(func() {
			v.closeFromOwner(child)
		})
	})
	return !child.Disposed()
}

func (v *SubViewport) resolvedDimensions() (w, h, effScale float32, ok bool) {
	if v == nil {
		return 0, 0, 0, false
	}
	if !isFinite32(v.Width) || !isFinite32(v.Height) || !(v.Width > 0) || !(v.Height > 0) {
		return 0, 0, 0, false
	}
	reqScale := v.Scale
	if reqScale == 0 {
		reqScale = 1
	} else if !isFinite32(reqScale) || !(reqScale > 0) {
		return 0, 0, 0, false
	}

	fw := float64(v.Width)
	fh := float64(v.Height)
	if fw > maxSubViewportDim {
		fw = maxSubViewportDim
	}
	if fh > maxSubViewportDim {
		fh = maxSubViewportDim
	}

	s := float64(reqScale)
	if s < minCompositingScale {
		s = minCompositingScale
	}
	if s > maxCompositingScale {
		s = maxCompositingScale
	}
	pw := math.Ceil(fw * s)
	ph := math.Ceil(fh * s)
	if pw*ph > maxSubViewportPixels {
		ratio := math.Sqrt(float64(maxSubViewportPixels) / (pw * ph))
		s *= ratio
		if s < minCompositingScale {
			s = minCompositingScale
		}
		for math.Ceil(fw*s)*math.Ceil(fh*s) > maxSubViewportPixels && s > 1e-4 {
			s *= 0.9
		}
	}
	if math.Ceil(fw*s) < 1 || math.Ceil(fh*s) < 1 {
		return 0, 0, 0, false
	}
	w, h, effScale = float32(fw), float32(fh), float32(s)
	if !isFinite32(w) || !isFinite32(h) || !isFinite32(effScale) || !(w > 0) || !(h > 0) || !(effScale > 0) {
		return 0, 0, 0, false
	}
	return w, h, effScale, true
}

func (v *SubViewport) shouldRender(w, h, scale float32) bool {
	if v.UpdateMode == SubViewportUpdateDisabled {
		return false
	}
	if v.UpdateMode == SubViewportUpdateAlways {
		return true
	}
	dimsChanged := v.hasRendered && (w != v.lastW || h != v.lastH || scale != v.lastScale || v.ClearColor != v.lastClearColor || v.Scope != v.boundScope)
	if v.Scope != nil && (v.offImg == nil || v.offImg.Released()) {
		dimsChanged = true
	}
	if v.Scope == nil && v.cachedOff == nil {
		dimsChanged = true
	}
	switch v.UpdateMode {
	case SubViewportUpdateWhenDirty:
		return !v.hasRendered || v.dirty || dimsChanged
	case SubViewportUpdateOnce:
		return !v.hasRendered || v.dirty || dimsChanged || v.lastUpdateMode != SubViewportUpdateOnce
	default:
		return true
	}
}

func (v *SubViewport) recordInto(offDraw *core.Drawing, w, h float32) {
	if v.ClearColor != 0 && v.ClearColor&0xff != 0 {
		offDraw.Save()
		offDraw.SetFillColor(v.ClearColor)
		offDraw.FillRect(0, 0, w, h)
		offDraw.Restore()
	}
	if v.pendingDraw != nil {
		v.pendingDraw(offDraw)
	}
}

// Render records fn into the SubViewport's offscreen surface and returns true if
// rendering occurred on this call. It returns false (skipping fn) when the viewport
// is nil, closed, has invalid dimensions/scale, is in SubViewportUpdateDisabled, or
// is clean under SubViewportUpdateWhenDirty / SubViewportUpdateOnce.
func (v *SubViewport) Render(fn func(d *core.Drawing)) bool {
	if v == nil || v.isClosed() {
		return false
	}
	if v.UpdateMode == SubViewportUpdateDisabled {
		v.lastUpdateMode = SubViewportUpdateDisabled
		return false
	}
	w, h, effScale, ok := v.resolvedDimensions()
	if !ok {
		return false
	}
	if !v.shouldRender(w, h, effScale) {
		return false
	}

	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}

	if v.Scope != nil {
		if !v.ensureOwnerScope() {
			return false
		}
		v.cachedOff = nil
		sizeChanged := v.offImg != nil && (v.offImg.Size() != capSize || float32(v.offImg.Scale()) != effScale)
		if v.offImg == nil || v.offImg.Released() || sizeChanged {
			// Dispose any prior image child scope before allocating a fresh OffscreenImage
			// so resizing or recreation never accumulates cleanups on Scope or ownerScope.
			if v.imgScope != nil && !v.imgScope.Disposed() {
				v.imgScope.Dispose()
			}
			v.imgScope = nil
			v.offImg = nil
			var img *core.OffscreenImage
			var imgScope *core.Scope
			v.ownerScope.Run(func() {
				imgScope = v.ownerScope.Child()
				imgScope.Run(func() {
					img = imgScope.NewOffscreenImage(capSize, float64(effScale), func(offDraw *core.Drawing) {
						v.recordInto(offDraw, w, h)
					})
				})
			})
			v.imgScope = imgScope
			v.offImg = img
		} else {
			v.offImg.Invalidate()
		}
		if v.offImg == nil {
			return false
		}
		v.pendingDraw = fn
		defer func() { v.pendingDraw = nil }()
		// Trigger synchronous untracked recording so fn executes inside Render,
		// callers do not subscribe to offImg.rev inside Render, and subsequent
		// external invalidations (e.g. FontsChanged) cannot blank cachedSrc.
		v.cachedSrc = core.Untracked(v.ownerScope, func() core.ImageSource {
			return v.offImg.Source()
		})
	} else {
		if prev := v.ownerScope; prev != nil && !prev.Disposed() {
			v.ownerScope = nil
			v.imgScope = nil
			v.offImg = nil
			v.boundScope = nil
			v.cachedSrc = core.ImageSource{}
			prev.Dispose()
		}
		v.pendingDraw = fn
		defer func() { v.pendingDraw = nil }()
		if v.offID == 0 {
			v.offID = allocSceneOffscreenID(sceneSubViewportOffscreenIDBase, &nextSceneSubViewportOffscreenID)
		}
		ver := nextSceneSubViewportOffscreenVer.Add(1)
		offDraw := core.NewDrawing(nil)
		v.recordInto(offDraw, w, h)
		v.cachedOff = &core.OffscreenCanvas{
			ID:      v.offID,
			Version: ver,
			Size:    capSize,
			Scale:   effScale,
			Drawing: offDraw,
		}
		v.cachedSrc = core.ImageSource{
			Offscreen: v.cachedOff,
			Size:      v.cachedOff.Size,
			Version:   v.cachedOff.Version,
		}
	}

	v.renderCount++
	v.hasRendered = true
	v.dirty = false
	v.lastW, v.lastH = w, h
	v.lastScale = effScale
	v.lastClearColor = v.ClearColor
	v.lastUpdateMode = v.UpdateMode
	return true
}

// RenderScene renders s into the SubViewport without permanently mutating
// s.Camera.Width or s.Camera.Height, returning true if rendering occurred.
func (v *SubViewport) RenderScene(s *Scene) bool {
	if v == nil || s == nil {
		return false
	}
	w, h, _, ok := v.resolvedDimensions()
	if !ok {
		return false
	}
	return v.Render(func(d *core.Drawing) {
		if s.Camera != nil {
			origW, origH := s.Camera.Width, s.Camera.Height
			s.Camera.Width = w
			s.Camera.Height = h
			defer func() {
				s.Camera.Width = origW
				s.Camera.Height = origH
			}()
		}
		s.Draw(d)
	})
}

// RenderSceneLit renders a 2D-lit scene (via s.DrawLit) into the SubViewport
// without permanently mutating s.Camera.Width or s.Camera.Height, returning
// true if rendering occurred.
func (v *SubViewport) RenderSceneLit(s *Scene, drawLight func(d *core.Drawing, mask uint32)) bool {
	if v == nil || s == nil {
		return false
	}
	w, h, _, ok := v.resolvedDimensions()
	if !ok {
		return false
	}
	return v.Render(func(d *core.Drawing) {
		if s.Camera != nil {
			origW, origH := s.Camera.Width, s.Camera.Height
			s.Camera.Width = w
			s.Camera.Height = h
			defer func() {
				s.Camera.Width = origW
				s.Camera.Height = origH
			}()
		}
		s.DrawLit(d, drawLight)
	})
}

// ImageSource returns the backed offscreen core.ImageSource for binding onto
// sprites, UI elements, shaders, or another Scene. Returns an empty ImageSource
// if the viewport has never been rendered or has been closed.
func (v *SubViewport) ImageSource() core.ImageSource {
	if v == nil || v.isClosed() || !v.hasRendered {
		return core.ImageSource{}
	}
	if v.offImg != nil {
		if v.offImg.Released() {
			return core.ImageSource{}
		}
		return v.cachedSrc
	}
	if v.cachedOff != nil {
		return core.ImageSource{
			Offscreen: v.cachedOff,
			Size:      v.cachedOff.Size,
			Version:   v.cachedOff.Version,
		}
	}
	return core.ImageSource{}
}

// Draw blits the SubViewport's rendered offscreen surface into dstBounds on d,
// applying Filter (via SetImageSmoothing) and optional Shader with clean
// Save/Restore state isolation.
func (v *SubViewport) Draw(d *core.Drawing, dstBounds core.Bounds) {
	if v == nil || d == nil || v.isClosed() {
		return
	}
	x, y := float32(dstBounds.Origin.X), float32(dstBounds.Origin.Y)
	w, h := float32(dstBounds.Size.Width), float32(dstBounds.Size.Height)
	if !isFinite32(x) || !isFinite32(y) || !isFinite32(w) || !isFinite32(h) || !(w > 0) || !(h > 0) {
		return
	}
	src := v.ImageSource()
	if src.Empty() {
		return
	}
	d.Save()
	d.SetImageSmoothing(v.Filter != SubViewportFilterNearest)
	if v.Shader != (core.ShaderPaint{}) {
		d.SetShader(v.Shader)
	}
	d.DrawImageIn(src, x, y, w, h)
	d.Restore()
}

// ToLocal maps parentPoint (in the parent canvas's coordinate space where the
// viewport was drawn at dstBounds) into the SubViewport's logical [0..Width, 0..Height]
// coordinates. Returns (zero, false) when the viewport is closed/invalid, dstBounds
// is empty or degenerate, parentPoint lies outside dstBounds, or any input is non-finite.
func (v *SubViewport) ToLocal(dstBounds core.Bounds, parentPoint core.Point) (core.Point, bool) {
	if v == nil || v.isClosed() {
		return core.Point{}, false
	}
	vw, vh, _, ok := v.resolvedDimensions()
	if !ok {
		return core.Point{}, false
	}
	ox, oy := float64(dstBounds.Origin.X), float64(dstBounds.Origin.Y)
	dw, dh := float64(dstBounds.Size.Width), float64(dstBounds.Size.Height)
	px, py := float64(parentPoint.X), float64(parentPoint.Y)
	if math.IsNaN(ox) || math.IsInf(ox, 0) ||
		math.IsNaN(oy) || math.IsInf(oy, 0) ||
		math.IsNaN(dw) || math.IsInf(dw, 0) ||
		math.IsNaN(dh) || math.IsInf(dh, 0) ||
		math.IsNaN(px) || math.IsInf(px, 0) ||
		math.IsNaN(py) || math.IsInf(py, 0) {
		return core.Point{}, false
	}
	if !(dw > 0) || !(dh > 0) {
		return core.Point{}, false
	}
	if px < ox || px > ox+dw || py < oy || py > oy+dh {
		return core.Point{}, false
	}
	lx := ((px - ox) / dw) * float64(vw)
	ly := ((py - oy) / dh) * float64(vh)
	return core.Point{X: core.Points(lx), Y: core.Points(ly)}, true
}

// ToWorld maps parentPoint (in the parent canvas where the viewport was drawn at
// dstBounds) into world coordinates through cam sized to this SubViewport without
// mutating cam. When cam is nil, it returns the SubViewport-local coordinates.
func (v *SubViewport) ToWorld(dstBounds core.Bounds, parentPoint core.Point, cam *tilemap.Camera) (core.Point, bool) {
	local, ok := v.ToLocal(dstBounds, parentPoint)
	if !ok {
		return core.Point{}, false
	}
	if cam == nil {
		return local, true
	}
	vw, vh, _, ok := v.resolvedDimensions()
	if !ok {
		return core.Point{}, false
	}
	c := *cam
	c.Width = vw
	c.Height = vh
	return c.ViewToWorld(local), true
}
