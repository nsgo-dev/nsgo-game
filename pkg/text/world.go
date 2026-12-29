package text

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// Facing is how text placed in a 3D world turns.
type Facing uint8

const (
	// FacingBillboard turns the text to face the camera, upright on the screen, as name labels and damage numbers do. This is the zero value.
	FacingBillboard Facing = iota
	// FacingFixed lays the text in a plane of the world that WorldText.Rot sets, as a sign on a wall is: seen from the side it is foreshortened, seen from behind it is mirrored unless CullBackFace is set.
	FacingFixed
)

// WorldView is the camera data world-space text is projected through, so that text does not depend on a 3D scene package; render3d.TextView builds one from a scene3d.Camera. The zero WorldView is no camera: LayoutWorld and DrawWorld show nothing through it, and AppendWorldQuads culls no back faces.
type WorldView struct {
	// ViewProj maps world positions to clip space, as a camera's view-projection matrix does.
	ViewProj math3d.Mat4
	// Proj is the camera's projection matrix; its Proj[5] (the vertical scale) sizes world-sized billboards.
	Proj math3d.Mat4
	// Pos is the camera's position in the world.
	Pos math3d.Vec3
	// Forward is the unit direction the camera looks along.
	Forward math3d.Vec3
	// Orthographic reports a parallel projection, so CullBackFace tests a face against Forward rather than against the direction to Pos.
	Orthographic bool
}

// facesAway reports whether a face at pos with the given normal is seen from behind through v.
func (v WorldView) facesAway(pos, normal math3d.Vec3) bool {
	toCam := v.Pos.Sub(pos)
	if v.Orthographic {
		toCam = v.Forward.Scale(-1)
	}
	return normal.Dot(toCam) <= 0
}

// WorldText is text placed in a 3D world, drawn by SDFFont.DrawWorld.
type WorldText struct {
	// Text is the text, with "\n" between lines.
	Text string
	// Pos is the anchor's position in the world.
	Pos math3d.Vec3
	// Facing is how the text turns.
	Facing Facing
	// Rot orients FacingFixed text: its lines run along Rot's +X, its glyphs stand along +Y, and it reads from the +Z side. The zero Quat means the identity, text in the XY plane read from +Z.
	Rot math3d.Quat
	// Size is the em size in world units, so the text shrinks with distance under a perspective camera.
	Size float32
	// ScreenSize, when > 0, makes FacingBillboard text keep an em of ScreenSize points at any distance, in place of Size; Options.MaxWidth is then in points.
	ScreenSize float32
	// AnchorX and AnchorY are the point of the text's box that sits at Pos, as fractions of its width and height from its top left: (0, 0) is the top left, (0.5, 0.5) the center and (0.5, 1) the bottom middle. The box is [0, MaxWidth] wide when Options.MaxWidth > 0, else the widest line's, placed as Options.Align places a line at x.
	AnchorX, AnchorY float32
	// CullBackFace draws nothing of FacingFixed text seen from behind.
	CullBackFace bool
	// Options sets the color, outline, alignment, wrapping, opacity and pixel density; its Size is ignored and its MaxWidth is in world units.
	Options SDFOptions
}

// WorldGlyph is one glyph of world-space text projected onto the screen.
type WorldGlyph struct {
	// Glyph is the font's glyph.
	Glyph Glyph
	// Transform maps the glyph's atlas rectangle, in atlas pixels from its top left, into the drawing's points. For FacingFixed text it is the affine transform closest to the perspective at the glyph's center, which, for glyphs small on the screen, the perspective across one glyph cannot tell apart.
	Transform math2d.Affine
}

// WorldLayout is world-space text projected onto the screen by SDFFont.LayoutWorld, ready for SDFFont.DrawLayout.
type WorldLayout struct {
	// Depth is the anchor's depth from the camera's near plane (0) to its far plane (1), for drawing labels back to front: sort by Depth, highest first. For FacingFixed text whose anchor is behind the camera or past the far plane, it is the mean depth of the visible glyphs' centers.
	Depth float32
	// Glyphs are the glyphs that reach the viewport, in the text's order.
	Glyphs []WorldGlyph
	// Options are the WorldText's options the glyphs draw with.
	Options SDFOptions

	emSize float32
}

// minClipW is the smallest homogeneous w a projected point may have: nearer to the camera's plane than this, it is behind the camera.
const minClipW = 1e-5

// LayoutWorld projects t through view onto viewport, the camera's view in the drawing's points (as render3d.ProjectSegment's), and reports whether any of it is visible.
//
// FacingBillboard text is hidden as a whole when its anchor is outside the camera's near and far planes. FacingFixed text is hidden glyph by glyph: a glyph reaching behind the near plane or past the far plane is left out. Glyphs wholly outside the viewport are left out of both.
func (f *SDFFont) LayoutWorld(view WorldView, viewport core.Bounds, t WorldText) (WorldLayout, bool) {
	if f == nil {
		return WorldLayout{Options: t.Options}, false
	}
	if f.dyn != nil {
		return f.dyn.LayoutWorld(view, viewport, t)
	}
	return f.layoutWorldUnlocked(view, viewport, t)
}

func (f *SDFFont) layoutWorldUnlocked(view WorldView, viewport core.Bounds, t WorldText) (WorldLayout, bool) {
	sc, owned := f.acquireDrawScratch()
	defer f.releaseDrawScratch(owned)
	return f.layoutWorldInto(sc, view, viewport, t, false)
}

func (f *SDFFont) layoutWorldInto(sc *sdfDrawScratch, view WorldView, viewport core.Bounds, t WorldText, reuseGlyphs bool) (WorldLayout, bool) {
	out := WorldLayout{Options: t.Options}
	if f == nil || view == (WorldView{}) || t.Text == "" || !finite32(t.Options.Alpha) || t.Options.Alpha < 0 || viewport.Size.Width <= 0 || viewport.Size.Height <= 0 {
		return out, false
	}
	screenSized := t.Facing == FacingBillboard && t.ScreenSize > 0
	em := t.Size
	if screenSized {
		em = t.ScreenSize
	}
	if !(em > 0) || !finite32(em) {
		return out, false
	}
	out.emSize = em
	// unit is the world units (or, screen sized, points) an atlas pixel spans.
	unit := em / f.Size
	opts := scaleWorldSDFOptions(t.Options, unit)
	lo := f.layoutOptions(opts, 1)
	lf := f.layoutFontInto(&sc.lf)

	var ox, oy float32
	c := &sc.bitmap
	if lo.WritingMode == WritingVerticalRL {
		size := lf.Measure(t.Text, lo)
		boxW := float32(size.Width)
		boxLeft := alignedX(0, boxW, 0, resolveAlign(opts.Align, resolveBaseDirection(opts.Direction, l10n.TextDirection(t.Text))))
		if opts.MaxWidth > 0 {
			boxW, boxLeft = opts.MaxWidth, 0
		}
		ox = -(boxLeft + t.AnchorX*boxW)
		oy = -t.AnchorY * float32(size.Height)
		effScale, effSpacing, effTC, maxW, maxH := lf.resolveFontLayoutOptions(t.Text, lo)
		lf.layoutIntoCacheResolved(c, t.Text, ox, oy, lo, effScale, effSpacing, effTC, maxW, maxH)
		ox, oy = 0, 0
	} else {
		effScale, effSpacing, effTC, maxW, maxH := lf.resolveFontLayoutOptions(t.Text, lo)
		lf.layoutIntoCacheResolved(c, t.Text, 0, 0, lo, effScale, effSpacing, effTC, maxW, maxH)
		if len(c.placements) == 0 {
			return out, false
		}
		var widest float32
		for _, sp := range c.lineSpans {
			if sp.width > widest {
				widest = sp.width
			}
		}
		var h float32
		if n := len(c.lines); n > 0 {
			h = float32(n)*lf.LineHeight*effScale + float32(n-1)*effSpacing
		}
		boxW := widest
		boxLeft := alignedX(0, boxW, 0, resolveAlign(opts.Align, resolveBaseDirection(opts.Direction, l10n.TextDirection(t.Text))))
		if opts.MaxWidth > 0 {
			boxW, boxLeft = opts.MaxWidth, 0
		}
		ox = -(boxLeft + t.AnchorX*boxW)
		oy = -t.AnchorY * h
	}
	placements := c.placements
	if len(placements) == 0 {
		return out, false
	}

	if reuseGlyphs && cap(sc.worldGlyphs) >= len(placements) {
		out.Glyphs = sc.worldGlyphs[:0]
	} else {
		out.Glyphs = make([]WorldGlyph, 0, len(placements))
	}

	vp := view.ViewProj
	screen := viewRect{x: float32(viewport.Origin.X), y: float32(viewport.Origin.Y), w: float32(viewport.Size.Width), h: float32(viewport.Size.Height)}
	anchor := vp.MulVec4(t.Pos.Vec4(1))
	anchorIn := anchor.W > minClipW && anchor.Z >= 0 && anchor.Z <= anchor.W
	if anchorIn {
		out.Depth = anchor.Z / anchor.W
	}

	switch t.Facing {
	case FacingFixed:
		rot := t.Rot
		if rot == (math3d.Quat{}) {
			rot = math3d.QuatIdentity()
		}
		rot = rot.Norm()
		var depthSum float32
		right := rot.RotateVec3(math3d.Vec3Right())
		up := rot.RotateVec3(math3d.Vec3Up())
		if t.CullBackFace && view.facesAway(t.Pos, rot.RotateVec3(math3d.Vec3UnitZ())) {
			out.Glyphs = nil
			return out, false
		}
		// world returns the world position of the text's atlas point (x, y), y down its lines.
		world := func(x, y float32) math3d.Vec3 {
			return t.Pos.Add(right.Scale(x * unit)).Sub(up.Scale(y * unit))
		}
		for _, p := range placements {
			px, py := p.X+ox, p.Y+oy
			w, h := p.W, p.H
			c := world(px+w/2, py+h/2)
			cs, depth, ok := screen.project(vp, c, true)
			if !ok {
				continue
			}
			rx := right.Scale(w / 2 * unit)
			uy := up.Scale(h / 2 * unit)
			r0, _, ok0 := screen.project(vp, c.Sub(rx), false)
			r1, _, ok1 := screen.project(vp, c.Add(rx), false)
			d0, _, ok2 := screen.project(vp, c.Add(uy), false)
			d1, _, ok3 := screen.project(vp, c.Sub(uy), false)
			if !ok0 || !ok1 || !ok2 || !ok3 {
				continue
			}
			jx := r1.Sub(r0).Scale(1 / w)
			jy := d1.Sub(d0).Scale(1 / h)
			if p.Rotated {
				// 90° clockwise rotation around glyph center in screen space:
				// local +x maps to screen +jy, local +y maps to screen -jx.
				jx, jy = jy, jx.Scale(-1)
			}
			m := math2d.Affine{
				A: jx.X, B: jx.Y, C: jy.X, D: jy.Y,
				Tx: cs.X - jx.X*w/2 - jy.X*h/2,
				Ty: cs.Y - jx.Y*w/2 - jy.Y*h/2,
			}
			if screen.overlaps(m, p.Glyph) {
				out.Glyphs = append(out.Glyphs, WorldGlyph{Glyph: p.Glyph, Transform: m})
				depthSum += depth
			}
		}
		if !anchorIn && len(out.Glyphs) > 0 {
			out.Depth = depthSum / float32(len(out.Glyphs))
		}
	default:
		if !anchorIn {
			out.Glyphs = nil
			return out, false
		}
		s, _, _ := screen.project(vp, t.Pos, false)
		k := unit
		if !screenSized {
			// An offset along the camera's up keeps the anchor's w, so it moves proj[5]/w in NDC per world unit.
			k = unit * view.Proj[5] * 0.5 * screen.h / anchor.W
		}
		for _, p := range placements {
			px, py := p.X+ox, p.Y+oy
			var m math2d.Affine
			if p.Rotated {
				cx := s.X + k*(px+p.W*0.5)
				cy := s.Y + k*(py+p.H*0.5)
				m = math2d.Affine{A: 0, B: k, C: -k, D: 0, Tx: cx + k*p.H*0.5, Ty: cy - k*p.W*0.5}
			} else {
				m = math2d.Affine{A: k, D: k, Tx: s.X + k*px, Ty: s.Y + k*py}
			}
			if screen.overlaps(m, p.Glyph) {
				out.Glyphs = append(out.Glyphs, WorldGlyph{Glyph: p.Glyph, Transform: m})
			}
		}
	}
	if len(out.Glyphs) == 0 {
		out.Glyphs = nil
		return out, false
	}
	return out, true
}

// DrawLayout draws world-space text that LayoutWorld projected into d.
func (f *SDFFont) DrawLayout(d *core.Drawing, l WorldLayout) {
	if f == nil {
		return
	}
	if f.dyn != nil {
		f.dyn.DrawLayout(d, l)
		return
	}
	f.drawLayoutUnlocked(d, l)
}

func (f *SDFFont) drawLayoutUnlocked(d *core.Drawing, l WorldLayout) {
	if f == nil || d == nil || len(l.Glyphs) == 0 || !finite32(l.Options.Alpha) || l.Options.Alpha < 0 {
		return
	}
	emSize := l.emSize
	if emSize <= 0 {
		emSize = f.Size
	}
	st, ps := l.Options.styleForEm(emSize), l.Options.pixelScale()
	f.beginAlpha(d, l.Options.Alpha)
	if fx := l.Options.Effects; fx.hasShadow() {
		sdx, sdy := float32(fx.Shadow.X), float32(fx.Shadow.Y)
		shadowStyle := sdfStyle{color: fx.ShadowColor}
		if st.outline > 0 {
			shadowStyle.outline = st.outline
			shadowStyle.outlineColor = fx.ShadowColor
		}
		for _, g := range l.Glyphs {
			m := g.Transform
			m.Tx += sdx
			m.Ty += sdy
			f.drawGlyph(d, g.Glyph, m, ps, shadowStyle)
		}
	}
	for _, g := range l.Glyphs {
		f.drawGlyph(d, g.Glyph, g.Transform, ps, st)
	}
	f.endAlpha(d, l.Options.Alpha)
}

// DrawWorld projects t through view onto viewport, as LayoutWorld does, and draws it into d. To draw overlapping labels back to front, lay them out with LayoutWorld, sort them by Depth and draw them with DrawLayout instead.
func (f *SDFFont) DrawWorld(d *core.Drawing, view WorldView, viewport core.Bounds, t WorldText) {
	if f == nil {
		return
	}
	if f.dyn != nil {
		f.dyn.DrawWorld(d, view, viewport, t)
		return
	}
	sc, owned := f.acquireDrawScratch()
	defer f.releaseDrawScratch(owned)
	if l, ok := f.layoutWorldInto(sc, view, viewport, t, true); ok {
		if cap(l.Glyphs) > cap(sc.worldGlyphs) {
			sc.worldGlyphs = l.Glyphs[:0]
		}
		f.drawLayoutUnlocked(d, l)
	}
}

// WorldQuad is one SDF glyph quad in 3D space emitted by [SDFFont.AppendWorldQuads]
// for depth-tested GPU SDF text batching.
type WorldQuad struct {
	// Center is the text anchor's world-space position.
	Center math3d.Vec3
	// Size is the glyph quad's width and height: in world units when FixedSize is false,
	// or in screen points when FixedSize is true (from WorldText.ScreenSize).
	Size math2d.Vec2
	// Pivot is the quad-relative pivot placing this glyph relative to Center:
	// quadCenter = Center - right*(Size.X*Pivot.X) - up*(Size.Y*Pivot.Y).
	Pivot math2d.Vec2
	// UVRect is the normalized [u0, v0, u1, v1] rectangle in the font's SDF atlas page (top-left origin).
	UVRect [4]float32
	// Page is the SDF atlas texture page index.
	Page int
	// Facing selects billboard or fixed-plane orientation.
	Facing Facing
	// Rot is the normalized world orientation when Facing is FacingFixed.
	Rot math3d.Quat
	// Color is the glyph fill color (with Options.Alpha applied).
	Color core.Color
	// OutlineColor is the outline color (with Options.Alpha applied), or 0 when no outline is drawn.
	OutlineColor core.Color
	// Outline is the outline width in normalized distance-field units (atlas outline pixels / DistanceRange),
	// clamped to the font's outer distance band.
	Outline float32
	// FixedSize is true when the text uses WorldText.ScreenSize (constant screen size in points).
	FixedSize bool
	// CullBackFace is true when FacingFixed text should cull back faces.
	CullBackFace bool
}

// AppendWorldQuads lays out t and appends one [WorldQuad] per visible glyph (plus drop-shadow quads when Options.Effects.Shadow is set) to dst for depth-tested GPU SDF rendering, returning the extended slice.
//
// FacingFixed text with CullBackFace set is skipped, unless view is the zero WorldView, when seen from behind, matching [SDFFont.LayoutWorld].
// The existing [SDFFont.DrawWorld] remains available for 2D overlays.
func (f *SDFFont) AppendWorldQuads(dst []WorldQuad, view WorldView, t WorldText) []WorldQuad {
	if f == nil {
		return dst
	}
	if f.dyn != nil {
		return f.dyn.AppendWorldQuads(dst, view, t)
	}
	return f.appendWorldQuadsUnlocked(dst, view, t)
}

func (f *SDFFont) appendWorldQuadsUnlocked(dst []WorldQuad, view WorldView, t WorldText) []WorldQuad {
	if f == nil || t.Text == "" || !finite32(t.Options.Alpha) || t.Options.Alpha < 0 ||
		!finite32(t.AnchorX) || !finite32(t.AnchorY) || !finite32(t.Options.MaxWidth) ||
		!(f.Size > 0) || !finite32(f.Size) || !(f.DistanceRange > 0) || !finite32(f.DistanceRange) ||
		!finite32(f.DistanceRangeMiddle) || !t.Pos.IsFinite() {
		return dst
	}
	screenSized := t.Facing == FacingBillboard && t.ScreenSize > 0
	em := t.Size
	if screenSized {
		em = t.ScreenSize
	}
	if !(em > 0) || !finite32(em) {
		return dst
	}
	rot := math3d.QuatIdentity()
	if t.Facing == FacingFixed {
		if !finite32(t.Rot.X) || !finite32(t.Rot.Y) || !finite32(t.Rot.Z) || !finite32(t.Rot.W) {
			return dst
		}
		if t.Rot != (math3d.Quat{}) {
			rot = t.Rot.Norm()
		}
		if t.CullBackFace && view != (WorldView{}) && view.facesAway(t.Pos, rot.RotateVec3(math3d.Vec3UnitZ())) {
			return dst
		}
	}

	unit := em / f.Size
	opts := scaleWorldSDFOptions(t.Options, unit)
	lo := f.layoutOptions(opts, 1)
	lf := f.layoutFont()
	size := lf.Measure(t.Text, lo)
	boxW := float32(size.Width)
	boxLeft := alignedX(0, boxW, 0, resolveAlign(opts.Align, resolveBaseDirection(opts.Direction, l10n.TextDirection(t.Text))))
	if opts.MaxWidth > 0 {
		boxW, boxLeft = opts.MaxWidth, 0
	}
	ox := -(boxLeft + t.AnchorX*boxW)
	oy := -t.AnchorY * float32(size.Height)
	placements := lf.Layout(t.Text, ox, oy, lo)
	if len(placements) == 0 {
		return dst
	}

	st := t.Options.styleForEm(em)
	alpha := t.Options.Alpha
	if alpha == 0 {
		alpha = 1
	} else if alpha > 1 {
		alpha = 1
	}
	fillCol := scaleColorAlpha(st.color, alpha)
	outlineCol := scaleColorAlpha(st.outlineColor, alpha)
	var outlineField float32
	if st.outline > 0 && outlineCol&0xff != 0 {
		on := float32(0.5) - f.DistanceRangeMiddle/f.DistanceRange
		if on > 0 {
			outlineField = min(st.outline*f.Size/f.DistanceRange, on)
		}
	}

	appendPass := func(dxUnits, dyUnits float32, col, olCol core.Color, ol float32) {
		for _, p := range placements {
			if !(p.W > 0) || !(p.H > 0) {
				continue
			}
			g := p.Glyph
			if f.dyn != nil {
				cur, ok := f.Glyphs[g.ID]
				if !ok {
					continue
				}
				g = cur
			}
			fp := f.pages[g.Page]
			if fp == nil || fp.w <= 0 || fp.h <= 0 {
				continue
			}
			gw := p.W * unit
			gh := p.H * unit
			if !(gw > 0) || !(gh > 0) {
				continue
			}
			// Layout coordinates have +Y downward; world quad axes have +Y upward.
			cx := (p.X+p.W*0.5)*unit + dxUnits
			cy := -(p.Y+p.H*0.5)*unit - dyUnits
			quadRot := rot
			quadPivot := math2d.Vec2{X: -cx / gw, Y: -cy / gh}
			if p.Rotated {
				// 90° clockwise around +Z (looking from +Z toward origin) is -π/2.
				quadRot = rot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), -math.Pi/2))
				// Pivot is in the quad's rotated local frame: rotated +X is world -Y, rotated +Y is world +X.
				quadPivot = math2d.Vec2{X: cy / gw, Y: -cx / gh}
			}
			invW := 1 / float32(fp.w)
			invH := 1 / float32(fp.h)
			dst = append(dst, WorldQuad{
				Center: t.Pos,
				Size:   math2d.Vec2{X: gw, Y: gh},
				Pivot:  quadPivot,
				UVRect: [4]float32{
					g.Frame.X * invW,
					g.Frame.Y * invH,
					(g.Frame.X + g.Frame.W) * invW,
					(g.Frame.Y + g.Frame.H) * invH,
				},
				Page:         g.Page,
				Facing:       t.Facing,
				Rot:          quadRot,
				Color:        col,
				OutlineColor: olCol,
				Outline:      ol,
				FixedSize:    screenSized,
				CullBackFace: t.Facing == FacingFixed && t.CullBackFace,
			})
		}
	}

	if fx := t.Options.Effects; fx.hasShadow() {
		shadowCol := scaleColorAlpha(fx.ShadowColor, alpha)
		var shadowOlCol core.Color
		var shadowOl float32
		if outlineField > 0 {
			shadowOlCol = shadowCol
			shadowOl = outlineField
		}
		sdx, sdy := float32(fx.Shadow.X), float32(fx.Shadow.Y)
		if !screenSized {
			// For world-sized text, interpret shadow offset in the same em-scaled space as layout points.
			sdx *= unit
			sdy *= unit
		}
		appendPass(sdx, sdy, shadowCol, shadowOlCol, shadowOl)
	}
	appendPass(0, 0, fillCol, outlineCol, outlineField)
	return dst
}

func scaleWorldSDFOptions(o SDFOptions, unit float32) SDFOptions {
	out := o
	out.MaxWidth = o.MaxWidth / unit
	out.MaxHeight = o.MaxHeight / unit
	out.TabWidth = o.TabWidth / unit
	if len(o.TabStops) > 0 {
		stops := make([]float32, len(o.TabStops))
		for i, s := range o.TabStops {
			stops[i] = s / unit
		}
		out.TabStops = stops
	}
	return out
}

func scaleColorAlpha(c core.Color, alpha float32) core.Color {
	if c == 0 || alpha >= 1 {
		return c
	}
	if alpha <= 0 {
		return c & 0xffffff00
	}
	a := uint32(float32(c&0xff)*alpha + 0.5)
	if a > 0xff {
		a = 0xff
	}
	return (c & 0xffffff00) | core.Color(a)
}

type viewRect struct{ x, y, w, h float32 }

// project returns where p falls in the viewport and its depth from the near plane (0) to the far plane (1), and false when it is behind the near plane or, if far is set, past the far plane.
func (v viewRect) project(vp math3d.Mat4, p math3d.Vec3, far bool) (math2d.Vec2, float32, bool) {
	c := vp.MulVec4(p.Vec4(1))
	if c.W <= minClipW || c.Z < 0 || far && c.Z > c.W {
		return math2d.Vec2{}, 0, false
	}
	inv := 1 / c.W
	return math2d.Vec2{
		X: v.x + (c.X*inv*0.5+0.5)*v.w,
		Y: v.y + (0.5-c.Y*inv*0.5)*v.h,
	}, c.Z * inv, true
}

// overlaps reports whether g's rectangle under m reaches the viewport.
func (v viewRect) overlaps(m math2d.Affine, g Glyph) bool {
	b := m.TransformRect(math2d.Rect{W: g.Frame.W, H: g.Frame.H})
	return b.X < v.x+v.w && b.X+b.W > v.x && b.Y < v.y+v.h && b.Y+b.H > v.y
}
