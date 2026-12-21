package sprite

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

// LineTextureMode controls how Line.Texture maps onto a Line's triangle mesh.
type LineTextureMode uint8

const (
	// LineTextureNone ignores Texture and draws a solid or gradient-colored line.
	LineTextureNone LineTextureMode = iota
	// LineTextureTile repeats Texture along the line's arc length.
	LineTextureTile
	// LineTextureStretch stretches Texture once from the start of the line to its end.
	LineTextureStretch
)

// String returns "none", "tile", or "stretch".
func (m LineTextureMode) String() string {
	switch m {
	case LineTextureNone:
		return "none"
	case LineTextureTile:
		return "tile"
	case LineTextureStretch:
		return "stretch"
	default:
		return "none"
	}
}

// LineJoint controls how consecutive segments of a Line meet at interior corners.
type LineJoint uint8

const (
	// LineJointSharp joins corners with a miter, falling back to bevel beyond MiterLimit.
	LineJointSharp LineJoint = iota
	// LineJointBevel connects the outer corners of consecutive segments with a flat bevel.
	LineJointBevel
	// LineJointRound connects the outer corners of consecutive segments with a circular arc.
	LineJointRound
)

// String returns "sharp", "bevel", or "round".
func (j LineJoint) String() string {
	switch j {
	case LineJointSharp:
		return "sharp"
	case LineJointBevel:
		return "bevel"
	case LineJointRound:
		return "round"
	default:
		return "sharp"
	}
}

// LineCap controls the shape drawn at the open start and end of a Line.
type LineCap uint8

const (
	// LineCapNone ends the line flat at its endpoint.
	LineCapNone LineCap = iota
	// LineCapBox extends the line past its endpoint by half the endpoint's width.
	LineCapBox
	// LineCapRound caps the endpoint with a semicircle of radius half the endpoint's width.
	LineCapRound
)

// String returns "none", "box", or "round".
func (c LineCap) String() string {
	switch c {
	case LineCapNone:
		return "none"
	case LineCapBox:
		return "box"
	case LineCapRound:
		return "round"
	default:
		return "none"
	}
}

// Line draws a thick, optionally textured and gradient-colored polyline as a cached
// triangle mesh through Drawing.DrawVertices.
//
// The mesh is rebuilt lazily only when points or styling fields change. Mutating
// Points, WidthCurve, or Gradient in place is detected automatically on the next
// Draw, Vertices, or Bounds call; when nothing changes, Vertices and Bounds allocate
// nothing and Draw submits the cached triangle list in one DrawVertices call.
type Line struct {
	// Points are the polyline vertices in drawing coordinates.
	Points []math2d.Vec2
	// Width is the base stroke width in points. A non-positive or non-finite Width draws nothing.
	Width float32
	// WidthCurve optionally scales Width along normalized arc length [0, 1]. Empty keeps 1.
	WidthCurve []CurveStop
	// Color is the uniform color used when Gradient is empty. Zero draws opaque white; use core.Transparent for transparent black.
	Color core.Color
	// Gradient optionally interpolates vertex colors along normalized arc length [0, 1].
	// When non-empty, Gradient overrides Color.
	Gradient []ColorStop
	// Texture is the image mapped onto the line when TextureMode is LineTextureTile or LineTextureStretch.
	Texture core.ImageSource
	// TextureMode controls whether Texture is ignored (LineTextureNone), tiled (LineTextureTile), or stretched (LineTextureStretch).
	TextureMode LineTextureMode
	// Joint controls how interior corners connect (LineJointSharp, LineJointBevel, or LineJointRound).
	Joint LineJoint
	// BeginCap and EndCap control the start and end caps when Closed is false.
	BeginCap, EndCap LineCap
	// Closed connects the last point back to the first into a closed loop and omits caps.
	Closed bool
	// MiterLimit caps the miter-to-half-width ratio for LineJointSharp before falling back to bevel. Non-positive defaults to 2.
	MiterLimit float32
	// RoundPrecision is the segment count per quarter-turn (or semicircle cap) for round joints and caps. Non-positive defaults to 8 (clamped to [1, 64]).
	RoundPrecision int
	// Dash optionally splits the stroke into alternating dash and gap lengths in local points.
	// Odd-length patterns are doubled automatically. Empty draws a solid line.
	Dash []float32
	// DashOffset shifts where the Dash pattern starts along the line's arc length in local points.
	DashOffset float32
	// TextureOffset shifts texture U coordinates along the line's arc length in local points.
	TextureOffset float32
	// Antialiased appends a 1-point outer alpha-0 feather strip around stroke edges, joints,
	// and caps in the same DrawVertices call to smooth diagonal edges.
	Antialiased bool
	// Blend selects how the line mixes with what is already in the drawing; zero is CompositeSourceOver.
	Blend core.CompositeOp
	// Mask, if set, clips or alpha-masks the line in drawing coordinates before drawing it.
	Mask *Mask
	// Tint multiplies each vertex color's channels, alpha included, when the line draws, without rebuilding the mesh, so it can change every frame; Vertices returns the colors untinted. The zero value, like opaque white, leaves the colors as they are, and any other tint with alpha 0 draws nothing.
	Tint core.Color

	cache lineMeshCache
}

const (
	// maxLineDashEntries caps Dash slice length on Line.
	maxLineDashEntries = 128
	// maxLineDashes caps dash segments generated for a single Line to prevent OOM/hang on tiny dashes.
	maxLineDashes = 4096
)

type lineMeshCache struct {
	valid          bool
	rebuilds       int
	points         []math2d.Vec2
	width          float32
	widthCurve     []CurveStop
	color          core.Color
	gradient       []ColorStop
	tex            core.ImageSource
	texMode        LineTextureMode
	joint          LineJoint
	beginCap       LineCap
	endCap         LineCap
	closed         bool
	miterLimit     float32
	roundPrecision int
	dash           []float32
	dashOffset     float32
	textureOffset  float32
	antialiased    bool

	// Scratch buffers reused across rebuilds.
	curveScratch []CurveStop
	colorScratch []ColorStop
	cleanPts     []math2d.Vec2
	cumDist      []float64
	splitScratch []float64
	aaScratch    []core.CanvasVertex

	// Cached mesh outputs.
	drawImg   core.ImageSource
	vertices  []core.CanvasVertex
	coreVerts int
	bounds    core.Bounds

	// tinted holds vertices with Tint applied for Draw.
	tinted []core.CanvasVertex
}

// Draw draws the polyline into d using Drawing.DrawVertices.
// A nil receiver, nil drawing, fewer than two distinct finite points, empty mask, non-positive width, more than MaxMeshPoints points, or more than MaxLineStops WidthCurve or Gradient stops draws nothing.
func (l *Line) Draw(d *core.Drawing) {
	if l == nil || d == nil {
		return
	}
	if l.Mask != nil && l.Mask.state() == maskEmpty {
		return
	}
	l.ensureMesh()
	verts := tintMeshVertices(&l.cache.tinted, l.cache.vertices, l.Tint)
	if len(verts) < 3 {
		return
	}
	masked := l.Mask != nil && l.Mask.state() == maskActive
	blended := l.Blend != core.CompositeSourceOver
	if !masked && !blended {
		d.DrawVertices(l.cache.drawImg, verts)
		return
	}
	if masked && l.Mask.needsOffscreen() {
		if blended {
			d.Save()
			d.SetComposite(l.Blend)
		}
		l.Mask.drawOffscreen(d, func(md *core.Drawing) {
			md.DrawVertices(l.cache.drawImg, verts)
		})
		if blended {
			d.Restore()
		}
		return
	}
	d.Save()
	if masked {
		l.Mask.clip(d)
	}
	if blended {
		d.SetComposite(l.Blend)
	}
	d.DrawVertices(l.cache.drawImg, verts)
	d.Restore()
}

// Vertices returns the cached triangle list for l, rebuilding only when inputs changed.
// The returned slice aliases the cache and must not be modified by the caller.
func (l *Line) Vertices() []core.CanvasVertex {
	if l == nil {
		return nil
	}
	l.ensureMesh()
	return l.cache.vertices
}

// Bounds returns the axis-aligned bounding box of l's core stroke triangle mesh
// (excluding any alpha-0 Antialiased outer feather strip).
func (l *Line) Bounds() core.Bounds {
	if l == nil {
		return core.Bounds{}
	}
	l.ensureMesh()
	return l.cache.bounds
}

// Contains reports whether drawing-space point p lies inside l's core stroke mesh
// (respecting joints, caps, width curves, closed loops, and dash gaps, while excluding
// any alpha-0 Antialiased outer feather strip).
func (l *Line) Contains(p math2d.Vec2) bool {
	if l == nil || !finite(l.Width) || !(l.Width > 0) || len(l.Points) < 2 || !finite(p.X) || !finite(p.Y) {
		return false
	}
	if l.Mask != nil && !l.Mask.Contains(p) {
		return false
	}
	l.ensureMesh()
	if l.cache.coreVerts < 3 {
		return false
	}
	b := l.cache.bounds
	if b.Size.Width <= 0 || b.Size.Height <= 0 {
		return false
	}
	const eps = 1e-4
	px, py := float64(p.X), float64(p.Y)
	bx0, by0 := float64(b.Origin.X), float64(b.Origin.Y)
	bx1, by1 := bx0+float64(b.Size.Width), by0+float64(b.Size.Height)
	if px < bx0-eps || px > bx1+eps || py < by0-eps || py > by1+eps {
		return false
	}
	verts := l.cache.vertices[:l.cache.coreVerts]
	for i := 0; i+2 < len(verts); i += 3 {
		if linePointInTri(px, py, verts[i].Position, verts[i+1].Position, verts[i+2].Position) {
			return true
		}
	}
	return false
}

func linePointInTri(px, py float64, a, b, c core.Point) bool {
	ax, ay := float64(a.X), float64(a.Y)
	bx, by := float64(b.X), float64(b.Y)
	cx, cy := float64(c.X), float64(c.Y)
	area := (bx-ax)*(cy-ay) - (by-ay)*(cx-ax)
	if math.Abs(area) <= 1e-12 {
		return false
	}
	d1 := (px-bx)*(ay-by) - (ax-bx)*(py-by)
	d2 := (px-cx)*(by-cy) - (bx-cx)*(py-cy)
	d3 := (px-ax)*(cy-ay) - (cx-ax)*(py-ay)
	const eps = 1e-5
	e1 := eps * math.Hypot(ax-bx, ay-by)
	e2 := eps * math.Hypot(bx-cx, by-cy)
	e3 := eps * math.Hypot(cx-ax, cy-ay)
	if area > 0 {
		return d1 >= -e1 && d2 >= -e2 && d3 >= -e3
	}
	return d1 <= e1 && d2 <= e2 && d3 <= e3
}

func (l *Line) cacheMatches() bool {
	c := &l.cache
	return c.valid &&
		c.width == l.Width &&
		c.color == l.Color &&
		c.texMode == l.TextureMode &&
		c.joint == l.Joint &&
		c.beginCap == l.BeginCap &&
		c.endCap == l.EndCap &&
		c.closed == l.Closed &&
		c.miterLimit == l.MiterLimit &&
		c.roundPrecision == l.RoundPrecision &&
		c.dashOffset == l.DashOffset &&
		c.textureOffset == l.TextureOffset &&
		c.antialiased == l.Antialiased &&
		c.tex.Same(l.Texture) &&
		slices.Equal(c.points, l.Points) &&
		slices.Equal(c.widthCurve, l.WidthCurve) &&
		slices.Equal(c.gradient, l.Gradient) &&
		slices.Equal(c.dash, l.Dash)
}

func (l *Line) ensureMesh() {
	if l.cacheMatches() {
		return
	}
	l.rebuildMesh()
}

func (l *Line) rebuildMesh() {
	c := &l.cache
	c.rebuilds++
	c.vertices = c.vertices[:0]
	c.coreVerts = 0
	c.bounds = core.Bounds{}
	if len(l.Points) > maxMeshPoints || len(l.WidthCurve) > maxMeshStops || len(l.Gradient) > maxMeshStops || len(l.Dash) > maxLineDashEntries {
		c.valid = false
		return
	}
	c.points = append(c.points[:0], l.Points...)
	c.width = l.Width
	c.widthCurve = append(c.widthCurve[:0], l.WidthCurve...)
	c.color = l.Color
	c.gradient = append(c.gradient[:0], l.Gradient...)
	c.tex = l.Texture
	c.texMode = l.TextureMode
	c.joint = l.Joint
	c.beginCap = l.BeginCap
	c.endCap = l.EndCap
	c.closed = l.Closed
	c.miterLimit = l.MiterLimit
	c.roundPrecision = l.RoundPrecision
	c.dash = append(c.dash[:0], l.Dash...)
	c.dashOffset = l.DashOffset
	c.textureOffset = l.TextureOffset
	c.antialiased = l.Antialiased
	c.valid = true

	if !(l.Width > 0) || !finite(l.Width) || !finite(l.DashOffset) || !finite(l.TextureOffset) || len(l.Points) < 2 {
		return
	}
	for _, p := range l.Points {
		if !finite(p.X) || !finite(p.Y) {
			return
		}
	}

	// Validate and prepare optional Dash pattern.
	var dashPat []float64
	var dashPeriod float64
	if len(l.Dash) > 0 {
		hasPositive := false
		for _, dv := range l.Dash {
			if !finite(dv) || dv < 0 {
				return
			}
			if dv > 0 {
				hasPositive = true
			}
		}
		if hasPositive {
			n := len(l.Dash)
			if n%2 == 1 {
				dashPat = make([]float64, n*2)
				for i, dv := range l.Dash {
					dashPat[i] = float64(dv)
					dashPat[n+i] = float64(dv)
					dashPeriod += 2 * float64(dv)
				}
			} else {
				dashPat = make([]float64, n)
				for i, dv := range l.Dash {
					dashPat[i] = float64(dv)
					dashPeriod += float64(dv)
				}
			}
			if !math.IsInf(dashPeriod, 0) && !math.IsNaN(dashPeriod) && dashPeriod > 0 {
				// valid dash pattern
			} else {
				dashPat = nil
				dashPeriod = 0
			}
		}
	}

	// Collapse consecutive near-duplicate points.
	pts := c.cleanPts[:0]
	const dupEps2 = 1e-10
	for _, p := range l.Points {
		if len(pts) > 0 {
			dx := float64(p.X) - float64(pts[len(pts)-1].X)
			dy := float64(p.Y) - float64(pts[len(pts)-1].Y)
			if dx*dx+dy*dy <= dupEps2 {
				continue
			}
		}
		pts = append(pts, p)
	}
	if l.Closed && len(pts) >= 2 {
		dx := float64(pts[0].X) - float64(pts[len(pts)-1].X)
		dy := float64(pts[0].Y) - float64(pts[len(pts)-1].Y)
		if dx*dx+dy*dy <= dupEps2 {
			pts = pts[:len(pts)-1]
		}
	}
	c.cleanPts = pts
	if len(pts) < 2 {
		return
	}

	segCount := len(pts) - 1
	if l.Closed {
		segCount = len(pts)
	}

	cumDist := c.cumDist[:0]
	cumDist = append(cumDist, 0)
	totalLen := 0.0
	for i := 0; i < segCount; i++ {
		a := pts[i]
		b := pts[(i+1)%len(pts)]
		segLen := math.Hypot(float64(b.X)-float64(a.X), float64(b.Y)-float64(a.Y))
		if !math.IsNaN(segLen) && !math.IsInf(segLen, 0) && segLen > 0 {
			totalLen += segLen
		}
		cumDist = append(cumDist, totalLen)
	}
	c.cumDist = cumDist
	if !(totalLen > 0) || math.IsInf(totalLen, 0) {
		return
	}

	curve := prepareCurveStops(l.WidthCurve, c.curveScratch)
	c.curveScratch = curve
	grad := prepareColorStops(l.Gradient, c.colorScratch)
	c.colorScratch = grad

	useTex := l.TextureMode != LineTextureNone && !l.Texture.Empty()
	var texW, texH float32 = 1, 1
	if useTex {
		c.drawImg = l.Texture
		if tw, th, ok := meshTextureSize(l.Texture); ok {
			texW, texH = tw, th
		} else {
			texW, texH = l.Width, l.Width
		}
	} else {
		c.drawImg = whiteMeshTexture()
	}

	tileLen := float64(l.Width) * float64(texW) / float64(texH)
	if !(tileLen > 1e-4) || math.IsInf(tileLen, 0) {
		tileLen = float64(l.Width)
	}

	miterLimit := float64(l.MiterLimit)
	if !(miterLimit >= 1) || math.IsInf(miterLimit, 0) {
		miterLimit = 2.0
	}
	roundPrec := l.RoundPrecision
	if roundPrec <= 0 {
		roundPrec = 8
	}
	if roundPrec > 64 {
		roundPrec = 64
	}

	texOff := float64(l.TextureOffset)
	stretchWrapped := useTex && l.TextureMode == LineTextureStretch && texOff != 0
	var tilePeriod, offMod float64
	if useTex {
		if l.TextureMode == LineTextureTile {
			tilePeriod = tileLen
		} else if stretchWrapped {
			tilePeriod = totalLen
		}
		if tilePeriod > 0 {
			offMod = math.Mod(texOff, tilePeriod)
			if offMod < 0 {
				offMod += tilePeriod
			}
		}
	}

	halfWAt := func(dist float64) float32 {
		t := float32(dist / totalLen)
		return 0.5 * l.Width * sampleCurveStops(curve, t)
	}
	colorAt := func(dist float64) core.Color {
		t := float32(dist / totalLen)
		return sampleColorStops(grad, l.Color, t)
	}
	uAt := func(dist float64, atEnd bool) float32 {
		if !useTex {
			return 0.5
		}
		if tilePeriod > 0 {
			rem := math.Mod(dist+offMod, tilePeriod)
			if rem < 0 {
				rem += tilePeriod
			}
			u := float32(rem/tilePeriod) * texW
			if atEnd && u == 0 && (dist > 0 || offMod == 0) {
				return texW
			}
			return u
		}
		return float32(dist/totalLen) * texW
	}
	vTop := float32(0)
	vBot := texH
	vMid := texH * 0.5
	if !useTex {
		vTop, vMid, vBot = 0.5, 0.5, 0.5
	}

	verts := c.vertices[:0]
	aaVerts := c.aaScratch[:0]
	addTri := func(a, b, cv core.CanvasVertex) {
		if len(verts)+3 > maxMeshVertices {
			return
		}
		if !finite(float32(a.Position.X)) || !finite(float32(a.Position.Y)) ||
			!finite(float32(b.Position.X)) || !finite(float32(b.Position.Y)) ||
			!finite(float32(cv.Position.X)) || !finite(float32(cv.Position.Y)) {
			return
		}
		verts = append(verts, a, b, cv)
	}
	addAATri := func(a, b, cv core.CanvasVertex) {
		if len(verts)+len(aaVerts)+3 > maxMeshVertices {
			return
		}
		if !finite(float32(a.Position.X)) || !finite(float32(a.Position.Y)) ||
			!finite(float32(b.Position.X)) || !finite(float32(b.Position.Y)) ||
			!finite(float32(cv.Position.X)) || !finite(float32(cv.Position.Y)) {
			return
		}
		aaVerts = append(aaVerts, a, b, cv)
	}
	makeV := func(x, y, u, v float32, col core.Color) core.CanvasVertex {
		return core.CanvasVertex{
			Position: core.Point{X: core.Points(x), Y: core.Points(y)},
			TexCoord: core.Point{X: core.Points(u), Y: core.Points(v)},
			Color:    col,
		}
	}

	// Build stroke runs: one run for a solid line, or arc-length dash sub-polylines when Dash is active.
	var runs []lineRun
	var dots []lineDot
	if len(dashPat) > 0 && dashPeriod > 0 {
		runs, dots = splitLineDashRuns(pts, cumDist, segCount, totalLen, l.Closed, dashPat, dashPeriod, float64(l.DashOffset))
	} else {
		segD0 := make([]float64, segCount)
		segD1 := make([]float64, segCount)
		for i := 0; i < segCount; i++ {
			segD0[i] = cumDist[i]
			segD1[i] = cumDist[i+1]
		}
		runs = []lineRun{{pts: pts, segD0: segD0, segD1: segD1, closed: l.Closed}}
	}

	const aaWidth = 1.0
	emitCap := func(capKind LineCap, p math2d.Vec2, outX, outY, nTopX, nTopY, hw float64, u float32, col core.Color) {
		if hw <= 0 {
			return
		}
		px, py := float64(p.X), float64(p.Y)
		cOut := transparentEdgeColor(col)
		switch capKind {
		case LineCapNone:
			if !l.Antialiased {
				return
			}
			t0 := makeV(float32(px+nTopX*hw), float32(py+nTopY*hw), u, vTop, col)
			b0 := makeV(float32(px-nTopX*hw), float32(py-nTopY*hw), u, vBot, col)
			t0Out := makeV(float32(px+nTopX*(hw+aaWidth)), float32(py+nTopY*(hw+aaWidth)), u, vTop, cOut)
			b0Out := makeV(float32(px-nTopX*(hw+aaWidth)), float32(py-nTopY*(hw+aaWidth)), u, vBot, cOut)
			tCapOut := makeV(float32(px+outX*aaWidth+nTopX*(hw+aaWidth)), float32(py+outY*aaWidth+nTopY*(hw+aaWidth)), u, vTop, cOut)
			bCapOut := makeV(float32(px+outX*aaWidth-nTopX*(hw+aaWidth)), float32(py+outY*aaWidth-nTopY*(hw+aaWidth)), u, vBot, cOut)
			addAATri(t0, t0Out, tCapOut)
			addAATri(t0, tCapOut, bCapOut)
			addAATri(t0, bCapOut, b0)
			addAATri(b0, bCapOut, b0Out)
		case LineCapBox:
			t0 := makeV(float32(px+nTopX*hw), float32(py+nTopY*hw), u, vTop, col)
			b0 := makeV(float32(px-nTopX*hw), float32(py-nTopY*hw), u, vBot, col)
			t1 := makeV(float32(px+outX*hw+nTopX*hw), float32(py+outY*hw+nTopY*hw), u, vTop, col)
			b1 := makeV(float32(px+outX*hw-nTopX*hw), float32(py+outY*hw-nTopY*hw), u, vBot, col)
			addTri(t0, t1, b1)
			addTri(t0, b1, b0)
			if l.Antialiased {
				t0Out := makeV(float32(px+nTopX*(hw+aaWidth)), float32(py+nTopY*(hw+aaWidth)), u, vTop, cOut)
				b0Out := makeV(float32(px-nTopX*(hw+aaWidth)), float32(py-nTopY*(hw+aaWidth)), u, vBot, cOut)
				t1Out := makeV(float32(px+outX*(hw+aaWidth)+nTopX*(hw+aaWidth)), float32(py+outY*(hw+aaWidth)+nTopY*(hw+aaWidth)), u, vTop, cOut)
				b1Out := makeV(float32(px+outX*(hw+aaWidth)-nTopX*(hw+aaWidth)), float32(py+outY*(hw+aaWidth)-nTopY*(hw+aaWidth)), u, vBot, cOut)
				addAATri(t0, t0Out, t1Out)
				addAATri(t0, t1Out, t1)
				addAATri(t1, t1Out, b1Out)
				addAATri(t1, b1Out, b1)
				addAATri(b1, b1Out, b0Out)
				addAATri(b1, b0Out, b0)
			}
		case LineCapRound:
			centerV := makeV(float32(px), float32(py), u, vMid, col)
			aTop := math.Atan2(nTopY, nTopX)
			crossSign := nTopX*outY - nTopY*outX
			sweep := math.Pi
			if crossSign < 0 {
				sweep = -math.Pi
			}
			prevV := makeV(float32(px+nTopX*hw), float32(py+nTopY*hw), u, vTop, col)
			prevOut := makeV(float32(px+nTopX*(hw+aaWidth)), float32(py+nTopY*(hw+aaWidth)), u, vTop, cOut)
			for s := 1; s <= roundPrec; s++ {
				frac := float64(s) / float64(roundPrec)
				ang := aTop + sweep*frac
				ca, sa := math.Cos(ang), math.Sin(ang)
				vCoord := vTop + (vBot-vTop)*float32(frac)
				nextV := makeV(float32(px+ca*hw), float32(py+sa*hw), u, vCoord, col)
				nextOut := makeV(float32(px+ca*(hw+aaWidth)), float32(py+sa*(hw+aaWidth)), u, vCoord, cOut)
				addTri(centerV, prevV, nextV)
				if l.Antialiased {
					addAATri(prevV, prevOut, nextOut)
					addAATri(prevV, nextOut, nextV)
				}
				prevV = nextV
				prevOut = nextOut
			}
		}
	}

	splits := c.splitScratch[:0]

	for _, run := range runs {
		rPts := run.pts
		rSegCount := len(run.segD0)
		if len(rPts) < 2 || rSegCount == 0 {
			continue
		}
		runSegDir := func(i int) (dirX, dirY, segLen float64) {
			a := rPts[i]
			b := rPts[(i+1)%len(rPts)]
			dx := float64(b.X) - float64(a.X)
			dy := float64(b.Y) - float64(a.Y)
			segLen = math.Hypot(dx, dy)
			if segLen <= 0 || math.IsInf(segLen, 0) || math.IsNaN(segLen) {
				return 1, 0, 0
			}
			return dx / segLen, dy / segLen, segLen
		}

		// 1. Emit segment ribbons, subdividing at curve/gradient stops and texture tile boundaries.
		for i := 0; i < rSegCount && len(verts) < maxMeshVertices; i++ {
			d0 := run.segD0[i]
			d1 := run.segD1[i]
			segLen := d1 - d0
			if segLen <= 0 {
				continue
			}
			a := rPts[i]
			dirX, dirY, geomLen := runSegDir(i)
			if geomLen <= 0 {
				continue
			}
			nTopX, nTopY := dirY, -dirX

			splits = splits[:0]
			splits = append(splits, d0, d1)

			// Include interior width-curve and gradient stop distances.
			for idx := range curve {
				sd := float64(curve[idx].T) * totalLen
				if sd <= d0+1e-6 {
					continue
				}
				if sd >= d1-1e-6 {
					break
				}
				splits = append(splits, sd)
			}
			for idx := range grad {
				sd := float64(grad[idx].T) * totalLen
				if sd <= d0+1e-6 {
					continue
				}
				if sd >= d1-1e-6 {
					break
				}
				splits = append(splits, sd)
			}
			if tilePeriod > 0 {
				firstTile := math.Floor((d0+offMod)/tilePeriod) + 1
				lastTile := math.Ceil((d1+offMod)/tilePeriod) - 1
				span := lastTile - firstTile + 1
				if span > 0 && !math.IsInf(span, 0) && !math.IsNaN(span) && math.Abs(firstTile) < (1<<50) {
					nSplits := maxLineTileSplits
					if span < float64(nSplits) {
						nSplits = int(span)
					}
					for j := 0; j < nSplits; j++ {
						td := (firstTile+float64(j))*tilePeriod - offMod
						if td > d0+1e-6 && td < d1-1e-6 {
							splits = append(splits, td)
						}
					}
				}
			}
			slices.Sort(splits)

			// Deduplicate sorted split points.
			write := 1
			for k := 1; k < len(splits); k++ {
				if splits[k]-splits[write-1] > 1e-6 {
					splits[write] = splits[k]
					write++
				}
			}
			splits = splits[:write]
			if len(splits) < 2 {
				continue
			}

			for k := 0; k+1 < len(splits) && len(verts) < maxMeshVertices; k++ {
				s0, s1 := splits[k], splits[k+1]
				if s1-s0 <= 1e-7 {
					continue
				}
				f0 := (s0 - d0) / segLen * geomLen
				f1 := (s1 - d0) / segLen * geomLen
				p0x := float64(a.X) + dirX*f0
				p0y := float64(a.Y) + dirY*f0
				p1x := float64(a.X) + dirX*f1
				p1y := float64(a.Y) + dirY*f1

				hw0 := float64(halfWAt(s0))
				hw1 := float64(halfWAt(s1))
				if hw0 <= 0 && hw1 <= 0 {
					continue
				}
				col0 := colorAt(s0)
				col1 := colorAt(s1)

				var u0, u1 float32
				switch {
				case !useTex:
					u0, u1 = 0.5, 0.5
				case tilePeriod > 0:
					tileIdx := math.Floor((s0 + offMod + min(tilePeriod, s1-s0)*0.5) / tilePeriod)
					base := tileIdx * tilePeriod
					u0 = float32((s0+offMod-base)/tilePeriod) * texW
					u1 = float32((s1+offMod-base)/tilePeriod) * texW
					if !finite(u0) || u0 < 0 {
						u0 = 0
					} else if u0 > texW {
						u0 = texW
					}
					if !finite(u1) || u1 < 0 {
						u1 = 0
					} else if u1 > texW {
						u1 = texW
					}
				default:
					u0 = float32(s0/totalLen) * texW
					u1 = float32(s1/totalLen) * texW
				}

				t0 := makeV(float32(p0x+nTopX*hw0), float32(p0y+nTopY*hw0), u0, vTop, col0)
				b0 := makeV(float32(p0x-nTopX*hw0), float32(p0y-nTopY*hw0), u0, vBot, col0)
				t1 := makeV(float32(p1x+nTopX*hw1), float32(p1y+nTopY*hw1), u1, vTop, col1)
				b1 := makeV(float32(p1x-nTopX*hw1), float32(p1y-nTopY*hw1), u1, vBot, col1)
				addTri(t0, t1, b1)
				addTri(t0, b1, b0)

				if l.Antialiased {
					c0Out := transparentEdgeColor(col0)
					c1Out := transparentEdgeColor(col1)
					t0Out := makeV(float32(p0x+nTopX*(hw0+aaWidth)), float32(p0y+nTopY*(hw0+aaWidth)), u0, vTop, c0Out)
					t1Out := makeV(float32(p1x+nTopX*(hw1+aaWidth)), float32(p1y+nTopY*(hw1+aaWidth)), u1, vTop, c1Out)
					addAATri(t0, t0Out, t1Out)
					addAATri(t0, t1Out, t1)

					b0Out := makeV(float32(p0x-nTopX*(hw0+aaWidth)), float32(p0y-nTopY*(hw0+aaWidth)), u0, vBot, c0Out)
					b1Out := makeV(float32(p1x-nTopX*(hw1+aaWidth)), float32(p1y-nTopY*(hw1+aaWidth)), u1, vBot, c1Out)
					addAATri(b0, b1, b1Out)
					addAATri(b0, b1Out, b0Out)
				}
			}
		}

		// 2. Emit interior joints (and vertex 0 joint for closed loops).
		jointStart := 1
		jointEnd := len(rPts) - 1
		if run.closed {
			jointStart = 0
			jointEnd = len(rPts)
		}
		for i := jointStart; i < jointEnd && len(verts) < maxMeshVertices; i++ {
			prevSeg := (i - 1 + rSegCount) % rSegCount
			nextSeg := i % rSegCount
			d0x, d0y, l0 := runSegDir(prevSeg)
			d1x, d1y, l1 := runSegDir(nextSeg)
			if l0 <= 0 || l1 <= 0 {
				continue
			}
			dist := run.segD0[nextSeg]
			hw := float64(halfWAt(dist))
			if hw <= 0 {
				continue
			}
			col := colorAt(dist)
			cOut := transparentEdgeColor(col)
			u := uAt(dist, false)

			cross := d0x*d1y - d0y*d1x
			dot := d0x*d1x + d0y*d1y
			p := rPts[i]
			px, py := float64(p.X), float64(p.Y)
			centerV := makeV(float32(px), float32(py), u, vMid, col)

			if math.Abs(cross) < 1e-5 {
				if dot >= 0 {
					continue // Straight corner, no gap.
				}
				// 180-degree foldback: round joint draws a semicircle cap on the outward side.
				if l.Joint == LineJointRound {
					n0x, n0y := d0y, -d0x
					startAng := math.Atan2(n0y, n0x)
					for s := 0; s < roundPrec; s++ {
						a0 := startAng + math.Pi*float64(s)/float64(roundPrec)
						a1 := startAng + math.Pi*float64(s+1)/float64(roundPrec)
						c0, s0 := math.Cos(a0), math.Sin(a0)
						c1, s1 := math.Cos(a1), math.Sin(a1)
						v0 := makeV(float32(px+c0*hw), float32(py+s0*hw), u, vTop, col)
						v1 := makeV(float32(px+c1*hw), float32(py+s1*hw), u, vTop, col)
						addTri(centerV, v0, v1)
						if l.Antialiased {
							v0Out := makeV(float32(px+c0*(hw+aaWidth)), float32(py+s0*(hw+aaWidth)), u, vTop, cOut)
							v1Out := makeV(float32(px+c1*(hw+aaWidth)), float32(py+s1*(hw+aaWidth)), u, vTop, cOut)
							addAATri(v0, v0Out, v1Out)
							addAATri(v0, v1Out, v1)
						}
					}
				}
				continue
			}

			// Determine outer normals and outer V coordinate for the bend.
			var n0x, n0y, n1x, n1y float64
			var vOuter float32
			if cross > 0 {
				n0x, n0y = d0y, -d0x
				n1x, n1y = d1y, -d1x
				vOuter = vTop
			} else {
				n0x, n0y = -d0y, d0x
				n1x, n1y = -d1y, d1x
				vOuter = vBot
			}

			outer0 := makeV(float32(px+n0x*hw), float32(py+n0y*hw), u, vOuter, col)
			outer1 := makeV(float32(px+n1x*hw), float32(py+n1y*hw), u, vOuter, col)

			emitBevelAA := func() {
				if !l.Antialiased {
					return
				}
				outer0Out := makeV(float32(px+n0x*(hw+aaWidth)), float32(py+n0y*(hw+aaWidth)), u, vOuter, cOut)
				outer1Out := makeV(float32(px+n1x*(hw+aaWidth)), float32(py+n1y*(hw+aaWidth)), u, vOuter, cOut)
				addAATri(outer0, outer0Out, outer1Out)
				addAATri(outer0, outer1Out, outer1)
			}

			switch l.Joint {
			case LineJointBevel:
				addTri(centerV, outer0, outer1)
				emitBevelAA()
			case LineJointSharp:
				bx, by := n0x+n1x, n0y+n1y
				blen := math.Hypot(bx, by)
				if blen > 1e-6 {
					bx /= blen
					by /= blen
					cosHalf := bx*n0x + by*n0y
					if cosHalf > 1e-4 && 1.0/cosHalf <= miterLimit {
						miterLen := hw / cosHalf
						miterV := makeV(float32(px+bx*miterLen), float32(py+by*miterLen), u, vOuter, col)
						addTri(centerV, outer0, miterV)
						addTri(centerV, miterV, outer1)
						if l.Antialiased {
							miterOutLen := (hw + aaWidth) / cosHalf
							outer0Out := makeV(float32(px+n0x*(hw+aaWidth)), float32(py+n0y*(hw+aaWidth)), u, vOuter, cOut)
							outer1Out := makeV(float32(px+n1x*(hw+aaWidth)), float32(py+n1y*(hw+aaWidth)), u, vOuter, cOut)
							miterOut := makeV(float32(px+bx*miterOutLen), float32(py+by*miterOutLen), u, vOuter, cOut)
							addAATri(outer0, outer0Out, miterOut)
							addAATri(outer0, miterOut, miterV)
							addAATri(miterV, miterOut, outer1Out)
							addAATri(miterV, outer1Out, outer1)
						}
						continue
					}
				}
				addTri(centerV, outer0, outer1)
				emitBevelAA()
			case LineJointRound:
				a0 := math.Atan2(n0y, n0x)
				a1 := math.Atan2(n1y, n1x)
				sweep := a1 - a0
				for sweep > math.Pi {
					sweep -= 2 * math.Pi
				}
				for sweep < -math.Pi {
					sweep += 2 * math.Pi
				}
				steps := max(1, int(math.Ceil(math.Abs(sweep)/(math.Pi*0.5)*float64(roundPrec))))
				if steps > 64 {
					steps = 64
				}
				prevV := outer0
				prevOut := makeV(float32(px+n0x*(hw+aaWidth)), float32(py+n0y*(hw+aaWidth)), u, vOuter, cOut)
				for s := 1; s <= steps; s++ {
					var nextV, nextOut core.CanvasVertex
					if s == steps {
						nextV = outer1
						nextOut = makeV(float32(px+n1x*(hw+aaWidth)), float32(py+n1y*(hw+aaWidth)), u, vOuter, cOut)
					} else {
						ang := a0 + sweep*float64(s)/float64(steps)
						ca, sa := math.Cos(ang), math.Sin(ang)
						nextV = makeV(float32(px+ca*hw), float32(py+sa*hw), u, vOuter, col)
						nextOut = makeV(float32(px+ca*(hw+aaWidth)), float32(py+sa*(hw+aaWidth)), u, vOuter, cOut)
					}
					addTri(centerV, prevV, nextV)
					if l.Antialiased {
						addAATri(prevV, prevOut, nextOut)
						addAATri(prevV, nextOut, nextV)
					}
					prevV = nextV
					prevOut = nextOut
				}
			}
		}

		// 3. Emit open-run begin and end caps (and AA end edges).
		if !run.closed {
			if l.BeginCap != LineCapNone || l.Antialiased {
				dx, dy, sl := runSegDir(0)
				if sl > 0 {
					dStart := run.segD0[0]
					emitCap(l.BeginCap, rPts[0], -dx, -dy, dy, -dx, float64(halfWAt(dStart)), uAt(dStart, false), colorAt(dStart))
				}
			}
			if l.EndCap != LineCapNone || l.Antialiased {
				dx, dy, sl := runSegDir(rSegCount - 1)
				if sl > 0 {
					dEnd := run.segD1[rSegCount-1]
					emitCap(l.EndCap, rPts[len(rPts)-1], dx, dy, dy, -dx, float64(halfWAt(dEnd)), uAt(dEnd, true), colorAt(dEnd))
				}
			}
		}
	}

	// Emit zero-length dash dots (e.g. Dash: [0, 10] with round or box caps).
	if len(dots) > 0 && (l.BeginCap != LineCapNone || l.EndCap != LineCapNone) {
		for _, dot := range dots {
			if len(verts) >= maxMeshVertices {
				break
			}
			hw := float64(halfWAt(dot.dist))
			if hw <= 0 {
				continue
			}
			col := colorAt(dot.dist)
			u := uAt(dot.dist, false)
			if l.BeginCap != LineCapNone {
				emitCap(l.BeginCap, dot.pos, -dot.dirX, -dot.dirY, dot.dirY, -dot.dirX, hw, u, col)
			}
			if l.EndCap != LineCapNone {
				emitCap(l.EndCap, dot.pos, dot.dirX, dot.dirY, dot.dirY, -dot.dirX, hw, u, col)
			}
		}
	}

	c.splitScratch = splits
	c.coreVerts = len(verts)
	c.bounds = meshBounds(verts)
	if l.Antialiased && len(aaVerts) > 0 {
		room := maxMeshVertices - len(verts)
		room -= room % 3
		if len(aaVerts) > room {
			aaVerts = aaVerts[:room]
		}
		verts = append(verts, aaVerts...)
	}
	c.aaScratch = aaVerts[:0]
	c.vertices = verts
}

func transparentEdgeColor(c core.Color) core.Color {
	rgb := c & 0xffffff00
	if rgb == 0 {
		// Avoid core.Color(0) (which DrawVertices interprets as opaque white) without
		// flipping black to transparent white, which causes a bright gray AA halo.
		return core.Transparent
	}
	return rgb
}

type lineRun struct {
	pts    []math2d.Vec2
	segD0  []float64
	segD1  []float64
	closed bool
}

type lineDot struct {
	pos        math2d.Vec2
	dirX, dirY float64
	dist       float64
}

type dashRunBuilder struct {
	pts   []math2d.Vec2
	segD0 []float64
	segD1 []float64
}

func splitLineDashRuns(pts []math2d.Vec2, cumDist []float64, segCount int, totalLen float64, closed bool, dash []float64, period, offset float64) ([]lineRun, []lineDot) {
	solidRun := func() ([]lineRun, []lineDot) {
		segD0 := make([]float64, segCount)
		segD1 := make([]float64, segCount)
		for i := 0; i < segCount; i++ {
			segD0[i] = cumDist[i]
			segD1[i] = cumDist[i+1]
		}
		return []lineRun{{pts: pts, segD0: segD0, segD1: segD1, closed: closed}}, nil
	}

	// If every gap entry in dash is zero (e.g. [20, 0]), the stroke has no gaps at all.
	hasGap := false
	for i := 1; i < len(dash); i += 2 {
		if dash[i] > 1e-9 {
			hasGap = true
			break
		}
	}
	if !hasGap {
		return solidRun()
	}

	// Guard against pathological tiny dash lengths producing millions of sub-segments.
	estDashes := (totalLen / period) * float64(len(dash)/2)
	if math.IsNaN(estDashes) || math.IsInf(estDashes, 0) || estDashes > float64(maxLineDashes) {
		return solidRun()
	}

	off := math.Mod(offset, period)
	if off < 0 {
		off += period
	}
	dashIdx := 0
	drawing := true
	rem := dash[0]
	// Preserve a leading zero-length dash dot at distance 0 (e.g. [0, 10] with offset 0).
	for steps := 0; steps < len(dash) && off > 1e-9 && off >= rem-1e-9; steps++ {
		off -= rem
		if off < 0 {
			off = 0
		}
		dashIdx = (dashIdx + 1) % len(dash)
		drawing = !drawing
		rem = dash[dashIdx]
	}
	rem -= off
	if rem < 0 {
		rem = 0
	}

	var runs []lineRun
	var dots []lineDot
	var active dashRunBuilder
	flush := func() bool {
		if len(active.segD0) > 0 {
			if len(runs) >= maxLineDashes {
				return false
			}
			runs = append(runs, lineRun{
				pts:   active.pts,
				segD0: active.segD0,
				segD1: active.segD1,
			})
		}
		active = dashRunBuilder{}
		return true
	}

	// advancePastZeros moves past zero-length entries while merging adjacent dashes
	// separated by a zero-length gap (never flushing active across a 0-length gap).
	// If we cross an isolated zero-length dash while not extending an active run,
	// it records a dot at (dotPos, dirX, dirY, dotDist).
	advancePastZeros := func(dotPos math2d.Vec2, dirX, dirY, dotDist float64) bool {
		for z := 0; z < len(dash) && rem <= 1e-9; z++ {
			if drawing && len(active.segD0) == 0 {
				if len(dots) < maxLineDashes {
					dots = append(dots, lineDot{pos: dotPos, dirX: dirX, dirY: dirY, dist: dotDist})
				}
			}
			dashIdx = (dashIdx + 1) % len(dash)
			drawing = !drawing
			rem = dash[dashIdx]
		}
		if !drawing && len(active.segD0) > 0 {
			return flush()
		}
		return true
	}

	nPts := len(pts)
	var lastEndPt math2d.Vec2
	var lastDirX, lastDirY float64
	hasLastSeg := false
	for i := 0; i < segCount; i++ {
		d0 := cumDist[i]
		d1 := cumDist[i+1]
		segLen := d1 - d0
		if segLen <= 1e-9 {
			continue
		}
		p0 := pts[i]
		p1 := pts[(i+1)%nPts]
		dx := float64(p1.X) - float64(p0.X)
		dy := float64(p1.Y) - float64(p0.Y)
		ux, uy := dx/segLen, dy/segLen
		lastEndPt = p1
		lastDirX, lastDirY = ux, uy
		hasLastSeg = true

		pos := 0.0
		for pos < segLen-1e-9 {
			if rem <= 1e-9 {
				tCur := pos / segLen
				curPt := math2d.Vec2{X: float32(float64(p0.X) + dx*tCur), Y: float32(float64(p0.Y) + dy*tCur)}
				if !advancePastZeros(curPt, ux, uy, d0+pos) {
					return runs, dots
				}
				if rem <= 1e-9 {
					break
				}
			}
			step := min(rem, segLen-pos)
			if step <= 1e-9 {
				break
			}
			t0 := pos / segLen
			t1 := (pos + step) / segLen
			a := math2d.Vec2{X: float32(float64(p0.X) + dx*t0), Y: float32(float64(p0.Y) + dy*t0)}
			b := math2d.Vec2{X: float32(float64(p0.X) + dx*t1), Y: float32(float64(p0.Y) + dy*t1)}
			if drawing {
				if len(active.pts) == 0 {
					active.pts = append(active.pts, a)
				}
				active.pts = append(active.pts, b)
				active.segD0 = append(active.segD0, d0+pos)
				active.segD1 = append(active.segD1, d0+pos+step)
			}
			pos += step
			rem -= step
			if rem <= 1e-9 {
				dashIdx = (dashIdx + 1) % len(dash)
				drawing = !drawing
				rem = dash[dashIdx]
				// Only skip zero-length entries here; flush only if we actually land in a non-zero gap.
				// Avoid emitting a dot at the exact open polyline endpoint until after the loop.
				if pos < segLen-1e-9 || i+1 < segCount {
					if !advancePastZeros(b, ux, uy, d0+pos) {
						return runs, dots
					}
				} else if !drawing && rem > 1e-9 {
					if !flush() {
						return runs, dots
					}
				}
			}
		}
	}
	if !closed && hasLastSeg && drawing && rem <= 1e-9 && len(active.segD0) == 0 && len(dots) < maxLineDashes {
		dots = append(dots, lineDot{pos: lastEndPt, dirX: lastDirX, dirY: lastDirY, dist: totalLen})
	}
	if !flush() {
		return runs, dots
	}

	// For closed loops: if a single dash spans the entire loop continuously, keep it closed;
	// if two runs meet seamlessly at distance 0 / totalLen, merge the trailing run onto the first
	// so pts[0] gets a smooth corner joint instead of colliding end caps.
	if closed && len(runs) == 1 {
		r := &runs[0]
		if len(r.segD0) > 0 && r.segD0[0] <= 1e-6 && totalLen-r.segD1[len(r.segD1)-1] <= 1e-6 {
			return solidRun()
		}
	} else if closed && len(runs) >= 2 {
		first := runs[0]
		last := runs[len(runs)-1]
		if len(first.segD0) > 0 && len(last.segD1) > 0 &&
			first.segD0[0] <= 1e-6 && totalLen-last.segD1[len(last.segD1)-1] <= 1e-6 {
			merged := lineRun{
				pts:   append(append([]math2d.Vec2(nil), last.pts...), first.pts[1:]...),
				segD0: append(append([]float64(nil), last.segD0...), first.segD0...),
				segD1: append(append([]float64(nil), last.segD1...), first.segD1...),
			}
			runs[0] = merged
			runs = runs[:len(runs)-1]
		}
	}
	return runs, dots
}
