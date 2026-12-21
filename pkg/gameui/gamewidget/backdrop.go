package gamewidget

import (
	"math"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
)

// BackdropEffect configures real-time backdrop blur and frosted-glass rendering
// behind a HUD widget, StyleBox, or modal Layer.
type BackdropEffect struct {
	// BlurRadius is the Gaussian backdrop blur radius in points (>= 0).
	BlurRadius float32
	// Saturation scales backdrop color saturation. Zero or 1 leaves saturation unchanged;
	// positive values other than 1 apply core.Saturate(Saturation) (for example 1.4 for vibrant glass).
	Saturation float32
	// Tint overlays a translucent color tint over the frosted backdrop and acts as the fallback fill
	// when native backdrop blur is unavailable or disabled.
	Tint core.Color
	// Material selects the system backdrop material on Apple platforms (core.BackdropUltraThin .. core.BackdropChrome).
	Material core.BackdropMaterial
	// GlassEffect enables native glass styling (core.GlassRegular) on supported platforms
	// (iOS/macOS 26+ and Android 13+), keeping BlurRadius as fallback.
	GlassEffect bool
	// Disabled turns off the backdrop effect without clearing its parameters.
	Disabled bool
}

// Active reports whether e enables any visible backdrop blur, glass, material, saturation, or tint.
func (e *BackdropEffect) Active() bool {
	if e == nil || e.Disabled {
		return false
	}
	return isPositiveFinite32(e.BlurRadius) ||
		e.GlassEffect ||
		e.Material != 0 ||
		visibleColor(e.Tint) ||
		(isPositiveFinite32(e.Saturation) && e.Saturation != 1)
}

// HasBlur reports whether e requests blur, system backdrop material, or native glass.
func (e *BackdropEffect) HasBlur() bool {
	if e == nil || e.Disabled {
		return false
	}
	return isPositiveFinite32(e.BlurRadius) || e.GlassEffect || e.Material != 0
}

// Clone returns a shallow copy of e, or nil when e is nil.
func (e *BackdropEffect) Clone() *BackdropEffect {
	if e == nil {
		return nil
	}
	cp := *e
	return &cp
}

// Normalized returns a copy of e with non-finite or negative BlurRadius and Saturation clamped to zero.
func (e BackdropEffect) Normalized() BackdropEffect {
	if !isPositiveFinite32(e.BlurRadius) {
		e.BlurRadius = 0
	}
	if !isPositiveFinite32(e.Saturation) {
		e.Saturation = 0
	}
	return e
}

// Scaled returns a copy of e whose blur radius and saturation delta are scaled by factor clamped to [0, 1].
// Tint is preserved unscaled so callers can pair it with BackdropRegion.Opacity without double-attenuating alpha.
func (e BackdropEffect) Scaled(factor float32) BackdropEffect {
	out := e.Normalized()
	if !isFinite32(factor) {
		factor = 1
	}
	factor = clampf(factor, 0, 1)
	out.BlurRadius *= factor
	if out.Saturation > 0 && out.Saturation != 1 {
		out.Saturation = 1 + float32((out.Saturation-1)*factor)
	}
	if factor <= 0 {
		out.GlassEffect = false
		out.Material = 0
	}
	return out
}

// ParseBackdropMaterial maps a screen-file material name ("ultra_thin", "thin", "regular", "thick", or "chrome")
// to its core.BackdropMaterial value.
func ParseBackdropMaterial(s string) (core.BackdropMaterial, bool) {
	switch s {
	case "ultra_thin":
		return core.BackdropUltraThin, true
	case "thin":
		return core.BackdropThin, true
	case "regular":
		return core.BackdropRegular, true
	case "thick":
		return core.BackdropThick, true
	case "chrome":
		return core.BackdropChrome, true
	default:
		return 0, false
	}
}

// FormatBackdropMaterial returns the canonical screen-file name for m.
func FormatBackdropMaterial(m core.BackdropMaterial) string {
	switch m {
	case core.BackdropThin:
		return "thin"
	case core.BackdropRegular:
		return "regular"
	case core.BackdropThick:
		return "thick"
	case core.BackdropChrome:
		return "chrome"
	default:
		return "ultra_thin"
	}
}

// BackdropRegion describes one visible frosted-glass region collected from a Root or Layers stack
// in physical window coordinates, ready to sync into a BackdropOverlay or software blur fallback.
type BackdropRegion struct {
	// ID uniquely identifies the region across frames for stable native view reconciliation.
	ID string
	// Bounds is the region's rectangle in physical window coordinates (points).
	Bounds core.Bounds
	// Clip is an optional ancestor clip rectangle in window coordinates when HasClip is true.
	Clip core.Bounds
	// HasClip reports whether Clip constrains this region.
	HasClip bool
	// Radius holds per-corner radii in window coordinates (points).
	Radius CornerRadii
	// Rotation is the clockwise rotation in radians when the widget or an ancestor is rotated.
	Rotation float32
	// Opacity is the effective opacity in [0, 1] after combining ancestor Transforms and layer transitions.
	Opacity float32
	// Effect holds the resolved BackdropEffect parameters for this region.
	Effect BackdropEffect
}

type backdropWidget interface {
	widgetBackdrop() *BackdropEffect
}

// WidgetBackdrop returns the BackdropEffect attached directly to w, or nil when w has none or does not support one.
func WidgetBackdrop(w Widget) *BackdropEffect {
	if bw, ok := w.(backdropWidget); ok {
		return bw.widgetBackdrop()
	}
	return nil
}

type backdropEntry struct {
	id     string
	region *core.Signal[BackdropRegion]
	last   BackdropRegion
}

// BackdropOverlay mounts native NSGo core.View nodes with BackdropFilters, BackdropMaterial, and GlassEffect
// behind a gameui core.Canvas (and above a 2D game canvas or 3D gpu.View via scene.Overlay3D).
// Every view sets core.PointerEventsNone so pointer and touch input passes straight through.
// Call Sync (or attach to Root.BackdropOverlay / Layers.BackdropOverlay) each frame; unchanged geometry
// performs zero allocations and zero signal writes.
type BackdropOverlay struct {
	// TestID optionally sets the TestID on the overlay container view.
	TestID string
	// Disabled hides all native backdrop views when true (for example under reduced-transparency settings),
	// letting widgets degrade cleanly to BackdropEffect.Tint on the canvas.
	Disabled bool

	cx      *core.Scope
	order   *core.Signal[[]string]
	ids     []string
	anon    []bool
	entries map[string]*backdropEntry
	last    []BackdropRegion
	lastDis bool
	scratch []BackdropRegion
}

// NewBackdropOverlay creates a signal-driven BackdropOverlay bound to cx.
func NewBackdropOverlay(cx *core.Scope) *BackdropOverlay {
	return &BackdropOverlay{
		cx:      cx,
		order:   core.NewSignalFunc(cx, []string(nil), slices.Equal),
		entries: make(map[string]*backdropEntry),
	}
}

// Regions returns a copy of the last synced BackdropRegion slice.
func (o *BackdropOverlay) Regions() []BackdropRegion {
	if o == nil || len(o.last) == 0 {
		return nil
	}
	return slices.Clone(o.last)
}

// Sync reconciles native backdrop views with regions. When regions and Disabled are identical
// to the previous sync, Sync returns immediately with zero allocations.
func (o *BackdropOverlay) Sync(regions []BackdropRegion) {
	if o == nil {
		return
	}
	if o.Disabled {
		regions = nil
	}
	if o.lastDis == o.Disabled && len(regions) == len(o.last) {
		same := true
		for i := range regions {
			if regions[i] != o.last[i] {
				same = false
				break
			}
		}
		if same {
			return
		}
	}
	o.lastDis = o.Disabled
	o.last = append(o.last[:0], regions...)

	sameIDs := len(regions) == len(o.ids)
	if sameIDs {
		for i := range regions {
			if regions[i].ID == "" {
				if i >= len(o.anon) || !o.anon[i] {
					sameIDs = false
					break
				}
			} else if regions[i].ID != o.ids[i] {
				sameIDs = false
				break
			}
		}
	}

	if sameIDs {
		// Fast path: ID list unchanged; update only changed entries with zero slice allocations.
		changed := 0
		for i := range regions {
			reg := regions[i]
			id := o.ids[i]
			reg.ID = id
			if entry := o.entries[id]; entry != nil && entry.last != reg {
				changed++
			}
		}
		if changed == 0 {
			return
		}
		if changed == 1 || o.cx == nil {
			for i := range regions {
				reg := regions[i]
				id := o.ids[i]
				reg.ID = id
				if entry := o.entries[id]; entry != nil && entry.last != reg {
					entry.last = reg
					entry.region.Set(reg)
				}
			}
			return
		}
		o.cx.Batch(func() {
			for i := range regions {
				reg := regions[i]
				id := o.ids[i]
				reg.ID = id
				if entry := o.entries[id]; entry != nil && entry.last != reg {
					entry.last = reg
					entry.region.Set(reg)
				}
			}
		})
		return
	}

	apply := func() {
		// Track which existing entries are still active.
		keep := make(map[string]bool, len(regions))
		o.ids = o.ids[:0]
		o.anon = o.anon[:0]
		for i := range regions {
			reg := regions[i]
			id := reg.ID
			isAnon := false
			if id == "" {
				id = "backdrop-" + strconv.Itoa(i)
				reg.ID = id
				isAnon = true
			}
			if keep[id] {
				continue
			}
			keep[id] = true
			o.ids = append(o.ids, id)
			o.anon = append(o.anon, isAnon)
			if entry, ok := o.entries[id]; ok {
				if entry.last != reg {
					entry.last = reg
					entry.region.Set(reg)
				}
			} else {
				o.entries[id] = &backdropEntry{
					id:     id,
					region: core.NewSignal(o.cx, reg),
					last:   reg,
				}
			}
		}
		for id := range o.entries {
			if !keep[id] {
				delete(o.entries, id)
			}
		}
		o.order.Set(slices.Clone(o.ids))
	}

	if o.cx != nil {
		o.cx.Batch(apply)
	} else {
		apply()
	}
}

// SyncRoot collects visible BackdropRegions from root and syncs them to o without allocating when geometry is unchanged.
func (o *BackdropOverlay) SyncRoot(root *Root) {
	if o == nil {
		return
	}
	if root == nil {
		o.Sync(nil)
		return
	}
	o.scratch = root.AppendBackdrops(o.scratch[:0])
	o.Sync(o.scratch)
}

// SyncLayers collects visible BackdropRegions from layers and syncs them to o without allocating when geometry is unchanged.
func (o *BackdropOverlay) SyncLayers(layers *Layers) {
	if o == nil {
		return
	}
	if layers == nil {
		o.Sync(nil)
		return
	}
	o.scratch = layers.AppendBackdrops(o.scratch[:0])
	o.Sync(o.scratch)
}

// Node returns o.View(cx) as a core.Node, matching scene.Overlay3D.Backdrop directly.
func (o *BackdropOverlay) Node(cx *core.Scope) core.Node {
	return o.View(cx)
}

// View returns the non-blocking absolute overlay core.View rendering all currently visible backdrop regions.
// Mount it behind the gameui core.Canvas and above the 2D game canvas or 3D gpu.View (via scene.Overlay3D.Backdrop).
func (o *BackdropOverlay) View(_ *core.Scope) core.View {
	if o == nil {
		return core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{
				Position:      core.Absolute,
				Top:           core.Pt(0),
				Left:          core.Pt(0),
				Right:         core.Pt(0),
				Bottom:        core.Pt(0),
				PointerEvents: core.PointerEventsNone,
			},
		}
	}
	return core.View{
		TestID:        o.TestID,
		PointerEvents: core.PointerEventsNone,
		Style: core.Style{
			Position:      core.Absolute,
			Top:           core.Pt(0),
			Left:          core.Pt(0),
			Right:         core.Pt(0),
			Bottom:        core.Pt(0),
			PointerEvents: core.PointerEventsNone,
		},
		Children: []core.Node{
			core.Each(
				func() []string { return o.order.Get() },
				func(id string) string { return id },
				func(_ *core.Scope, item func() string, _ func() int) core.Node {
					id := item()
					entry := o.entries[id]
					if entry == nil {
						return nil
					}
					return core.View{
						TestID:        "backdrop-clip:" + id,
						PointerEvents: core.PointerEventsNone,
						StyleFunc: func() core.Style {
							reg := entry.region.Get()
							if reg.HasClip {
								return core.Style{
									Position:      core.Absolute,
									Left:          core.Pt(reg.Clip.Origin.X),
									Top:           core.Pt(reg.Clip.Origin.Y),
									Width:         core.Pt(reg.Clip.Size.Width),
									Height:        core.Pt(reg.Clip.Size.Height),
									Overflow:      core.Hidden,
									PointerEvents: core.PointerEventsNone,
								}
							}
							return core.Style{
								Position:      core.Absolute,
								Left:          core.Pt(0),
								Top:           core.Pt(0),
								Right:         core.Pt(0),
								Bottom:        core.Pt(0),
								PointerEvents: core.PointerEventsNone,
							}
						},
						Children: []core.Node{
							core.View{
								TestID:        "backdrop:" + id,
								PointerEvents: core.PointerEventsNone,
								StyleFunc: func() core.Style {
									return backdropRegionStyle(entry.region.Get())
								},
							},
						},
					}
				},
			),
		},
	}
}

func backdropRegionStyle(reg BackdropRegion) core.Style {
	x := reg.Bounds.Origin.X
	y := reg.Bounds.Origin.Y
	if reg.HasClip {
		x -= reg.Clip.Origin.X
		y -= reg.Clip.Origin.Y
	}
	st := core.Style{
		Position:      core.Absolute,
		Left:          core.Pt(x),
		Top:           core.Pt(y),
		Width:         core.Pt(reg.Bounds.Size.Width),
		Height:        core.Pt(reg.Bounds.Size.Height),
		PointerEvents: core.PointerEventsNone,
	}

	r := sanitizeCornerRadii(reg.Radius)
	if hasNonZeroCornerRadii(r) {
		if r.TopLeft == r.TopRight && r.TopLeft == r.BottomRight && r.TopLeft == r.BottomLeft {
			st.CornerRadius = core.Points(r.TopLeft)
		} else {
			st.CornerRadii = core.Corners{
				TopLeft:     core.Points(r.TopLeft),
				TopRight:    core.Points(r.TopRight),
				BottomRight: core.Points(r.BottomRight),
				BottomLeft:  core.Points(r.BottomLeft),
			}
		}
	}

	eff := reg.Effect.Normalized()
	if visibleColor(eff.Tint) {
		st.Background = eff.Tint
	}
	var filters []core.Filter
	blurRadius := eff.BlurRadius
	if blurRadius <= 0 && (eff.Material != 0 || eff.GlassEffect) {
		blurRadius = defaultMaterialBlur
	}
	if blurRadius > 0 {
		filters = append(filters, core.Blur(core.Points(blurRadius)))
	}
	if eff.Saturation > 0 && eff.Saturation != 1 {
		filters = append(filters, core.Saturate(eff.Saturation))
	}
	if len(filters) > 0 {
		st.BackdropFilters = filters
	}
	if eff.Material != 0 {
		st.BackdropMaterial = eff.Material
	}
	if eff.GlassEffect {
		st.GlassEffect = core.GlassRegular
	}
	if isFinite32(reg.Opacity) && reg.Opacity < 1 {
		st.Opacity = core.Alpha(clampf(reg.Opacity, 0, 1))
	}
	if isFinite32(reg.Rotation) && reg.Rotation != 0 {
		st.Transform = core.Transform{Rotate: reg.Rotation * 180 / math.Pi}
	}
	return st
}

// --- 2D Affine Transform & Backdrop Region Collection ---

type backdropAff2D struct {
	a, b float64 // x' = a*x + c*y + tx
	c, d float64 // y' = b*x + d*y + ty
	tx   float64
	ty   float64
}

func identityAff2D() backdropAff2D {
	return backdropAff2D{a: 1, d: 1}
}

func (m backdropAff2D) mul(n backdropAff2D) backdropAff2D {
	return backdropAff2D{
		a:  float64(m.a*n.a) + float64(m.c*n.b),
		b:  float64(m.b*n.a) + float64(m.d*n.b),
		c:  float64(m.a*n.c) + float64(m.c*n.d),
		d:  float64(m.b*n.c) + float64(m.d*n.d),
		tx: float64(m.a*n.tx) + float64(m.c*n.ty) + m.tx,
		ty: float64(m.b*n.tx) + float64(m.d*n.ty) + m.ty,
	}
}

func (m backdropAff2D) point(x, y float64) (float64, float64) {
	return float64(m.a*x) + float64(m.c*y) + m.tx, float64(m.b*x) + float64(m.d*y) + m.ty
}

func (m backdropAff2D) applyWidgetTransform(t *Transform, bounds core.Bounds) backdropAff2D {
	if t == nil || !t.HasSpatialTransform() {
		return m
	}
	tx, ty, rot := float64(finiteOrZero(t.X)), float64(finiteOrZero(t.Y)), float64(finiteOrZero(t.Rotation))
	px, py := t.PivotPoint(bounds)
	fpx, fpy := float64(px), float64(py)
	sx, sy := float64(t.EffectiveScaleX()), float64(t.EffectiveScaleY())
	if rot == 0 && sx == 1 && sy == 1 {
		return m.mul(backdropAff2D{a: 1, d: 1, tx: tx, ty: ty})
	}
	var cosR, sinR float64 = 1, 0
	if rot != 0 {
		sinR, cosR = math.Sincos(rot)
	}
	// T(px+tx, py+ty) * R(rot) * S(sx, sy) * T(-px, -py)
	a := cosR * sx
	b := sinR * sx
	c := -sinR * sy
	d := cosR * sy
	local := backdropAff2D{
		a:  a,
		b:  b,
		c:  c,
		d:  d,
		tx: fpx + tx - (float64(a*fpx) + float64(c*fpy)),
		ty: fpy + ty - (float64(b*fpx) + float64(d*fpy)),
	}
	return m.mul(local)
}

func (m backdropAff2D) mapRect(b core.Bounds) (out core.Bounds, rot float32, scaleX, scaleY float32) {
	x := float64(b.Origin.X)
	y := float64(b.Origin.Y)
	w := float64(b.Size.Width)
	h := float64(b.Size.Height)
	// Basis vectors of transformed rectangle edges.
	ux, uy := m.a*w, m.b*w
	vx, vy := m.c*h, m.d*h
	rw := math.Hypot(ux, uy)
	rh := math.Hypot(vx, vy)
	if w > 0 {
		scaleX = float32(rw / w)
	}
	if h > 0 {
		scaleY = float32(rh / h)
	}
	cx, cy := m.point(x+float64(w*0.5), y+float64(h*0.5))
	if math.Abs(m.b) > 1e-6 || math.Abs(m.c) > 1e-6 {
		rot = float32(math.Atan2(m.b, m.a))
	}
	out = core.Bounds{
		Origin: core.Point{
			X: core.Points(cx - float64(rw*0.5)),
			Y: core.Points(cy - float64(rh*0.5)),
		},
		Size: core.Size{
			Width:  core.Points(rw),
			Height: core.Points(rh),
		},
	}
	return out, rot, scaleX, scaleY
}

func (m backdropAff2D) mapAABB(b core.Bounds) core.Bounds {
	x0 := float64(b.Origin.X)
	y0 := float64(b.Origin.Y)
	x1 := x0 + float64(b.Size.Width)
	y1 := y0 + float64(b.Size.Height)
	px0, py0 := m.point(x0, y0)
	px1, py1 := m.point(x1, y0)
	px2, py2 := m.point(x1, y1)
	px3, py3 := m.point(x0, y1)
	minX := min(min(px0, px1), min(px2, px3))
	minY := min(min(py0, py1), min(py2, py3))
	maxX := max(max(px0, px1), max(px2, px3))
	maxY := max(max(py0, py1), max(py2, py3))
	return core.Bounds{
		Origin: core.Point{X: core.Points(minX), Y: core.Points(minY)},
		Size: core.Size{
			Width:  core.Points(max(0, maxX-minX)),
			Height: core.Points(max(0, maxY-minY)),
		},
	}
}

func intersectBounds(a, b core.Bounds) (core.Bounds, bool) {
	ax0, ay0 := float32(a.Origin.X), float32(a.Origin.Y)
	ax1, ay1 := ax0+float32(a.Size.Width), ay0+float32(a.Size.Height)
	bx0, by0 := float32(b.Origin.X), float32(b.Origin.Y)
	bx1, by1 := bx0+float32(b.Size.Width), by0+float32(b.Size.Height)
	x0 := max(ax0, bx0)
	y0 := max(ay0, by0)
	x1 := min(ax1, bx1)
	y1 := min(ay1, by1)
	if x1 <= x0 || y1 <= y0 {
		return core.Bounds{}, false
	}
	return core.Bounds{
		Origin: core.Point{X: core.Points(x0), Y: core.Points(y0)},
		Size:   core.Size{Width: core.Points(x1 - x0), Height: core.Points(y1 - y0)},
	}, true
}

func scaleCornerRadii(r CornerRadii, scale float32) CornerRadii {
	if scale <= 0 || !isFinite32(scale) {
		return CornerRadii{}
	}
	r = sanitizeCornerRadii(r)
	return CornerRadii{
		TopLeft:     r.TopLeft * scale,
		TopRight:    r.TopRight * scale,
		BottomRight: r.BottomRight * scale,
		BottomLeft:  r.BottomLeft * scale,
	}
}

func (r *Root) backdropTheme() Theme {
	th := resolveTheme(r.Theme)
	th.source = nil
	if r.TextScale > 0 {
		th.TextScale = clampTextScale(r.TextScale)
	}
	return th
}

func (r *Root) backdropWidgetID(w Widget) string {
	if r.backdropIDs == nil {
		r.backdropIDs = make(map[Widget]string)
	}
	if id, ok := r.backdropIDs[w]; ok {
		return id
	}
	id := "w" + strconv.Itoa(r.backdropSeq)
	r.backdropSeq++
	r.backdropIDs[w] = id
	return id
}

// BackdropRegions collects all visible BackdropRegions from r in physical window coordinates.
// To avoid slice allocations across frames, reuse a buffer with AppendBackdrops instead.
func (r *Root) BackdropRegions() []BackdropRegion {
	if r == nil {
		return nil
	}
	return r.AppendBackdrops(nil)
}

// SyncBackdrops collects visible BackdropRegions from r into an internal scratch buffer and syncs
// them to r.BackdropOverlay when set, with zero allocations when geometry is unchanged.
func (r *Root) SyncBackdrops() {
	if r == nil || r.BackdropOverlay == nil {
		return
	}
	r.backdropBuf = r.AppendBackdrops(r.backdropBuf[:0])
	r.BackdropOverlay.Sync(r.backdropBuf)
}

// AppendBackdrops appends every visible BackdropRegion in r in physical window coordinates
// (honoring Viewport scaling, KeyboardOffset, Transform, child clipping, and Hidden) to dst.
func (r *Root) AppendBackdrops(dst []BackdropRegion) []BackdropRegion {
	return r.appendBackdropsForLayer(dst, nil, nil)
}

func (r *Root) appendBackdropsForLayer(dst []BackdropRegion, layers *Layers, layer *Layer) []BackdropRegion {
	if r == nil || r.Child == nil || r.Child.spec().Hidden {
		return dst
	}
	mat := identityAff2D()
	var clip core.Bounds
	hasClip := false

	shiftY := float64(r.KeyboardOffset())
	if r.Viewport != nil {
		sx, sy := r.Viewport.ScaleXY()
		if sx <= 0 || sy <= 0 {
			return dst
		}
		vr := r.Viewport.Rect()
		vis := r.Viewport.VisibleBounds()
		if vis.Size.Width <= 0 || vis.Size.Height <= 0 {
			return dst
		}
		ox := float64(r.bounds.Origin.X)
		oy := float64(r.bounds.Origin.Y)
		clip = core.Bounds{
			Origin: core.Point{
				X: core.Points(ox + float64(vis.Origin.X)),
				Y: core.Points(oy + float64(vis.Origin.Y) - shiftY),
			},
			Size: vis.Size,
		}
		hasClip = true
		mat = backdropAff2D{
			a:  float64(sx),
			d:  float64(sy),
			tx: ox + float64(vr.Origin.X),
			ty: oy + float64(vr.Origin.Y) - shiftY,
		}
	} else if shiftY > 0 {
		mat.ty = -shiftY
	}

	th := r.backdropTheme()
	return r.collectWidgetBackdrops(dst, r.Child, &th, mat, 1, clip, hasClip, layers, layer)
}

func (r *Root) collectWidgetBackdrops(
	dst []BackdropRegion,
	w Widget,
	theme *Theme,
	mat backdropAff2D,
	parentAlpha float32,
	clip core.Bounds,
	hasClip bool,
	layers *Layers,
	layer *Layer,
) []BackdropRegion {
	if w == nil || w.spec().Hidden || parentAlpha <= 0 {
		return dst
	}
	alpha := parentAlpha
	if tr := WidgetTransform(w); tr != nil && !tr.IsIdentity() {
		localAlpha := tr.EffectiveAlpha()
		alpha = parentAlpha * localAlpha
		if alpha <= 0 {
			return dst
		}
		if tr.EffectiveScaleX() == 0 || tr.EffectiveScaleY() == 0 {
			return dst
		}
		if tr.HasSpatialTransform() {
			mat = mat.applyWidgetTransform(tr, w.Bounds())
		}
	}

	var scoped Theme
	if p, ok := w.(*Panel); ok && p.Theme != nil {
		scoped = resolveTheme(p.Theme)
		scoped.source = nil
		scoped.TextScale = theme.TextScale
		theme = &scoped
	}

	state := r.StateOf(w)
	if eff, localRect, localRadius, ok := resolveWidgetBackdrop(w, theme, state); ok {
		if localRect.Size.Width > 0 && localRect.Size.Height > 0 {
			winRect, rot, sx, sy := mat.mapRect(localRect)
			if winRect.Size.Width > 0 && winRect.Size.Height > 0 {
				visible := true
				if hasClip {
					aabb := mat.mapAABB(localRect)
					if _, inter := intersectBounds(aabb, clip); !inter {
						visible = false
					}
				}
				if visible {
					radiusScale := min(sx, sy)
					norm := eff.Normalized()
					if radiusScale > 0 && norm.BlurRadius > 0 {
						norm.BlurRadius *= radiusScale
					}
					var id string
					if layers != nil && layer != nil {
						id = layers.backdropIDForWidget(layer, w)
					} else {
						id = r.backdropWidgetID(w)
					}
					dst = append(dst, BackdropRegion{
						ID:       id,
						Bounds:   winRect,
						Clip:     clip,
						HasClip:  hasClip,
						Radius:   scaleCornerRadii(localRadius, radiusScale),
						Rotation: rot,
						Opacity:  alpha,
						Effect:   norm,
					})
				}
			}
		}
	}

	childClip := clip
	childHasClip := hasClip
	if cl, ok := w.(childClipper); ok {
		if cb, _, want := cl.childClipBounds(); want {
			if cb.Size.Width <= 0 || cb.Size.Height <= 0 {
				return dst
			}
			mapped := mat.mapAABB(cb)
			if childHasClip {
				inter, ok := intersectBounds(childClip, mapped)
				if !ok {
					return dst
				}
				childClip = inter
			} else {
				if mapped.Size.Width <= 0 || mapped.Size.Height <= 0 {
					return dst
				}
				childClip = mapped
				childHasClip = true
			}
		}
	}

	// Iterate concrete containers directly to avoid slice allocations from ChildWidgets().
	switch c := w.(type) {
	case *Panel:
		if c.Child != nil {
			dst = r.collectWidgetBackdrops(dst, c.Child, theme, mat, alpha, childClip, childHasClip, layers, layer)
		}
	case *VBox:
		for _, ch := range c.Children {
			dst = r.collectWidgetBackdrops(dst, ch, theme, mat, alpha, childClip, childHasClip, layers, layer)
		}
	case *HBox:
		for _, ch := range c.Children {
			dst = r.collectWidgetBackdrops(dst, ch, theme, mat, alpha, childClip, childHasClip, layers, layer)
		}
	case *Grid:
		for _, ch := range c.Children {
			dst = r.collectWidgetBackdrops(dst, ch, theme, mat, alpha, childClip, childHasClip, layers, layer)
		}
	case *Flow:
		for _, ch := range c.Children {
			dst = r.collectWidgetBackdrops(dst, ch, theme, mat, alpha, childClip, childHasClip, layers, layer)
		}
	case *AspectBox:
		if c.Child != nil {
			dst = r.collectWidgetBackdrops(dst, c.Child, theme, mat, alpha, childClip, childHasClip, layers, layer)
		}
	case *Scroll:
		if c.Child != nil {
			dst = r.collectWidgetBackdrops(dst, c.Child, theme, mat, alpha, childClip, childHasClip, layers, layer)
		}
	case *Tabs:
		for i := range c.buttons {
			dst = r.collectWidgetBackdrops(dst, c.buttons[i], theme, mat, alpha, childClip, childHasClip, layers, layer)
		}
		if sel := c.effectiveSelected(); sel >= 0 && sel < len(c.Tabs) {
			if c.Tabs[sel].Child != nil {
				dst = r.collectWidgetBackdrops(dst, c.Tabs[sel].Child, theme, mat, alpha, childClip, childHasClip, layers, layer)
			}
		}
	case *ScreenCanvas:
		for i := range c.Items {
			if c.Items[i].Widget != nil {
				dst = r.collectWidgetBackdrops(dst, c.Items[i].Widget, theme, mat, alpha, childClip, childHasClip, layers, layer)
			}
		}
	case *CustomContainer:
		for _, ch := range c.Children {
			dst = r.collectWidgetBackdrops(dst, ch, theme, mat, alpha, childClip, childHasClip, layers, layer)
		}
	default:
		for _, ch := range w.childWidgets() {
			dst = r.collectWidgetBackdrops(dst, ch, theme, mat, alpha, childClip, childHasClip, layers, layer)
		}
	}
	return dst
}

func styleBoxBackdropRect(b *StyleBox, bounds core.Bounds) core.Bounds {
	x := float32(bounds.Origin.X) - float32(b.Expand.Left)
	y := float32(bounds.Origin.Y) - float32(b.Expand.Top)
	w := float32(bounds.Size.Width) + float32(b.Expand.Left+b.Expand.Right)
	h := float32(bounds.Size.Height) + float32(b.Expand.Top+b.Expand.Bottom)
	return core.Bounds{
		Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
		Size:   core.Size{Width: core.Points(max(0, w)), Height: core.Points(max(0, h))},
	}
}

func resolveWidgetBackdrop(w Widget, theme *Theme, state WidgetState) (BackdropEffect, core.Bounds, CornerRadii, bool) {
	var baseRadius float32
	if theme != nil {
		baseRadius = theme.CornerRadius
	}
	switch v := w.(type) {
	case *Panel:
		if v.DrawBackground != nil || v.FrameDrawer != nil {
			return BackdropEffect{}, core.Bounds{}, CornerRadii{}, false
		}
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(resolveRadius(v.CornerRadius, baseRadius)), true
		}
		if v.NineSlice == nil && v.Background == 0 && v.Border == 0 && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *VBox:
		if v.DrawBackground != nil || v.FrameDrawer != nil {
			return BackdropEffect{}, core.Bounds{}, CornerRadii{}, false
		}
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(max(0, v.screenCornerRadius)), true
		}
		if v.NineSlice == nil && v.screenBG == 0 && v.Variation != "" && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *HBox:
		if v.DrawBackground != nil || v.FrameDrawer != nil {
			return BackdropEffect{}, core.Bounds{}, CornerRadii{}, false
		}
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(max(0, v.screenCornerRadius)), true
		}
		if v.NineSlice == nil && v.screenBG == 0 && v.Variation != "" && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *Grid:
		if v.DrawBackground != nil || v.FrameDrawer != nil || v.NineSlice != nil {
			return BackdropEffect{}, core.Bounds{}, CornerRadii{}, false
		}
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(resolveRadius(v.CornerRadius, baseRadius)), true
		}
		if v.Background == 0 && v.Border == 0 && v.Variation != "" && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *Flow:
		if v.DrawBackground != nil || v.FrameDrawer != nil || v.NineSlice != nil {
			return BackdropEffect{}, core.Bounds{}, CornerRadii{}, false
		}
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(resolveRadius(v.CornerRadius, baseRadius)), true
		}
		if v.Background == 0 && v.Border == 0 && v.Variation != "" && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *AspectBox:
		if v.DrawBackground != nil || v.FrameDrawer != nil || v.NineSlice != nil {
			return BackdropEffect{}, core.Bounds{}, CornerRadii{}, false
		}
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(resolveRadius(v.CornerRadius, baseRadius)), true
		}
		if v.Background == 0 && v.Border == 0 && v.Variation != "" && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *Scroll:
		if v.DrawBackground != nil || v.FrameDrawer != nil || v.NineSlice != nil {
			return BackdropEffect{}, core.Bounds{}, CornerRadii{}, false
		}
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(resolveRadius(v.CornerRadius, baseRadius)), true
		}
		if v.Background == 0 && v.Border == 0 && v.Variation != "" && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *Tabs:
		if v.DrawBackground != nil || v.FrameDrawer != nil || v.NineSlice != nil {
			return BackdropEffect{}, core.Bounds{}, CornerRadii{}, false
		}
		if v.Backdrop.Active() {
			return *v.Backdrop, v.contentBounds, UniformCorners(resolveRadius(v.CornerRadius, baseRadius)), true
		}
		if v.Background == 0 && v.Border == 0 && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.contentBounds), box.Radius, true
			}
		}
	case *ScreenCanvas:
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(max(0, v.CornerRadius)), true
		}
		if v.Background == 0 && v.Variation != "" && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *ColorRect:
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(max(0, v.CornerRadius)), true
		}
	case *Button:
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(resolveRadius(v.CornerRadius, baseRadius)), true
		}
		if v.DrawBackground == nil && v.FrameDrawer == nil && v.NineSlice == nil && v.Background == 0 && theme != nil {
			if box := theme.widgetStyle(StyleTypeButton, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *Label:
		if v.DrawBackground == nil && v.FrameDrawer == nil && v.NineSlice == nil && v.Background == 0 && theme != nil {
			if box := theme.widgetStyle(StyleTypeLabel, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *Toggle:
		if v.DrawBackground == nil && v.FrameDrawer == nil && v.NineSlice == nil && v.Background == 0 && theme != nil {
			if box := theme.widgetStyle(StyleTypeToggle, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *Slider:
		if v.DrawBackground == nil && v.FrameDrawer == nil && v.NineSlice == nil && v.Background == 0 && theme != nil {
			if box := theme.widgetStyle(StyleTypeSlider, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *ProgressBar:
		if v.DrawBackground == nil && v.FrameDrawer == nil && v.NineSlice == nil && v.TrackColor == 0 && theme != nil {
			if box := theme.widgetStyle(StyleTypeProgressBar, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *TextField:
		if v.DrawBackground == nil && v.FrameDrawer == nil && v.NineSlice == nil && v.Background == 0 && theme != nil {
			if box := theme.widgetStyle(StyleTypeTextField, v.Variation, state).box; box != nil && box.Backdrop.Active() {
				return *box.Backdrop, styleBoxBackdropRect(box, v.bounds), box.Radius, true
			}
		}
	case *SplitContainer:
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(resolveRadius(v.CornerRadius, baseRadius)), true
		}
	case *Tree:
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(resolveRadius(v.CornerRadius, baseRadius)), true
		}
	case *SpinBox:
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(resolveRadius(v.CornerRadius, baseRadius)), true
		}
	case *ColorPicker:
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(resolveRadius(v.CornerRadius, baseRadius)), true
		}
	case *ColorButton:
		if v.Backdrop.Active() {
			return *v.Backdrop, v.bounds, UniformCorners(resolveRadius(v.CornerRadius, baseRadius)), true
		}
	}
	return BackdropEffect{}, core.Bounds{}, CornerRadii{}, false
}
