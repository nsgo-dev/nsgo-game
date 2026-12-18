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
	// Color is the uniform color used when Gradient is empty. Zero draws opaque white.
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

	cache lineMeshCache
}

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

	// Scratch buffers reused across rebuilds.
	curveScratch []CurveStop
	colorScratch []ColorStop
	cleanPts     []math2d.Vec2
	cumDist      []float64
	splitScratch []float64

	// Cached mesh outputs.
	drawImg  core.ImageSource
	vertices []core.CanvasVertex
	bounds   core.Bounds
}

// Draw draws the polyline into d using Drawing.DrawVertices.
// A nil receiver, nil drawing, fewer than two distinct finite points, or non-positive width draws nothing.
func (l *Line) Draw(d *core.Drawing) {
	if l == nil || d == nil {
		return
	}
	l.ensureMesh()
	if len(l.cache.vertices) < 3 {
		return
	}
	d.DrawVertices(l.cache.drawImg, l.cache.vertices)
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

// Bounds returns the axis-aligned bounding box of l's cached triangle mesh.
func (l *Line) Bounds() core.Bounds {
	if l == nil {
		return core.Bounds{}
	}
	l.ensureMesh()
	return l.cache.bounds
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
		c.tex.Same(l.Texture) &&
		slices.Equal(c.points, l.Points) &&
		slices.Equal(c.widthCurve, l.WidthCurve) &&
		slices.Equal(c.gradient, l.Gradient)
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
	c.bounds = core.Bounds{}
	if len(l.Points) > maxMeshPoints || len(l.WidthCurve) > maxMeshStops || len(l.Gradient) > maxMeshStops {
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
	c.valid = true

	if !(l.Width > 0) || !finite(l.Width) || len(l.Points) < 2 {
		return
	}
	for _, p := range l.Points {
		if !finite(p.X) || !finite(p.Y) {
			return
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

	halfWAt := func(dist float64) float32 {
		t := float32(dist / totalLen)
		return 0.5 * l.Width * sampleCurveStops(curve, t)
	}
	colorAt := func(dist float64) core.Color {
		t := float32(dist / totalLen)
		return sampleColorStops(grad, l.Color, t)
	}
	uStretch := func(dist float64) float32 {
		if !useTex {
			return 0.5
		}
		return float32(dist/totalLen) * texW
	}
	uTile := func(dist float64) float32 {
		if !useTex {
			return 0.5
		}
		rem := math.Mod(dist, tileLen)
		if rem < 0 {
			rem += tileLen
		}
		return float32(rem/tileLen) * texW
	}
	vTop := float32(0)
	vBot := texH
	vMid := texH * 0.5
	if !useTex {
		vTop, vMid, vBot = 0.5, 0.5, 0.5
	}

	verts := c.vertices[:0]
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
	makeV := func(x, y, u, v float32, col core.Color) core.CanvasVertex {
		return core.CanvasVertex{
			Position: core.Point{X: core.Points(x), Y: core.Points(y)},
			TexCoord: core.Point{X: core.Points(u), Y: core.Points(v)},
			Color:    col,
		}
	}

	segDir := func(i int) (dirX, dirY, segLen float64) {
		a := pts[i]
		b := pts[(i+1)%len(pts)]
		dx := float64(b.X) - float64(a.X)
		dy := float64(b.Y) - float64(a.Y)
		segLen = math.Hypot(dx, dy)
		if segLen <= 0 || math.IsInf(segLen, 0) || math.IsNaN(segLen) {
			return 1, 0, 0
		}
		return dx / segLen, dy / segLen, segLen
	}

	// 1. Emit segment ribbons, subdividing at curve/gradient stops and (for Tile)
	// at every texture tile boundary so TexCoord stays in [0, texW] on every platform.
	splits := c.splitScratch[:0]
	curveCursor := 0
	gradCursor := 0
	for i := 0; i < segCount && len(verts) < maxMeshVertices; i++ {
		d0 := cumDist[i]
		d1 := cumDist[i+1]
		segLen := d1 - d0
		if segLen <= 0 {
			continue
		}
		a := pts[i]
		dirX, dirY, _ := segDir(i)
		// Top normal in Y-down space: (dirY, -dirX) points upward for rightward segments.
		nTopX, nTopY := dirY, -dirX

		splits = splits[:0]
		splits = append(splits, d0, d1)

		// Include interior width-curve and gradient stop distances so even a 2-point
		// line reflects multi-stop curves and gradients faithfully.
		// Because curve and grad are sorted and cumDist is monotonically non-decreasing,
		// advancing cursors visits each stop O(1) times across the entire polyline.
		for curveCursor < len(curve) && float64(curve[curveCursor].T)*totalLen <= d0+1e-6 {
			curveCursor++
		}
		for idx := curveCursor; idx < len(curve); idx++ {
			sd := float64(curve[idx].T) * totalLen
			if sd >= d1-1e-6 {
				break
			}
			splits = append(splits, sd)
		}
		for gradCursor < len(grad) && float64(grad[gradCursor].T)*totalLen <= d0+1e-6 {
			gradCursor++
		}
		for idx := gradCursor; idx < len(grad); idx++ {
			sd := float64(grad[idx].T) * totalLen
			if sd >= d1-1e-6 {
				break
			}
			splits = append(splits, sd)
		}
		if useTex && l.TextureMode == LineTextureTile {
			firstTile := math.Floor(d0/tileLen) + 1
			lastTile := math.Ceil(d1/tileLen) - 1
			span := lastTile - firstTile + 1
			if span > 0 && !math.IsInf(span, 0) && !math.IsNaN(span) && math.Abs(firstTile) < (1<<50) {
				nSplits := maxLineTileSplits
				if span < float64(nSplits) {
					nSplits = int(span)
				}
				for j := 0; j < nSplits; j++ {
					td := (firstTile + float64(j)) * tileLen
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
			f0 := s0 - d0
			f1 := s1 - d0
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
			case l.TextureMode == LineTextureStretch:
				u0, u1 = uStretch(s0), uStretch(s1)
			case l.TextureMode == LineTextureTile:
				tileIdx := math.Floor((s0 + min(tileLen, s1-s0)*0.5) / tileLen)
				base := tileIdx * tileLen
				u0 = float32((s0-base)/tileLen) * texW
				u1 = float32((s1-base)/tileLen) * texW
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
			}

			t0 := makeV(float32(p0x+nTopX*hw0), float32(p0y+nTopY*hw0), u0, vTop, col0)
			b0 := makeV(float32(p0x-nTopX*hw0), float32(p0y-nTopY*hw0), u0, vBot, col0)
			t1 := makeV(float32(p1x+nTopX*hw1), float32(p1y+nTopY*hw1), u1, vTop, col1)
			b1 := makeV(float32(p1x-nTopX*hw1), float32(p1y-nTopY*hw1), u1, vBot, col1)
			addTri(t0, t1, b1)
			addTri(t0, b1, b0)
		}
	}
	c.splitScratch = splits

	// 2. Emit interior joints (and vertex 0 joint for closed loops).
	jointStart := 1
	jointEnd := len(pts) - 1
	if l.Closed {
		jointStart = 0
		jointEnd = len(pts)
	}
	for i := jointStart; i < jointEnd && len(verts) < maxMeshVertices; i++ {
		prevSeg := (i - 1 + segCount) % segCount
		nextSeg := i % segCount
		d0x, d0y, l0 := segDir(prevSeg)
		d1x, d1y, l1 := segDir(nextSeg)
		if l0 <= 0 || l1 <= 0 {
			continue
		}
		dist := cumDist[i]
		if l.Closed && i == 0 {
			dist = 0
		}
		hw := float64(halfWAt(dist))
		if hw <= 0 {
			continue
		}
		col := colorAt(dist)
		var u float32
		switch {
		case !useTex:
			u = 0.5
		case l.TextureMode == LineTextureStretch:
			u = uStretch(dist)
		case l.TextureMode == LineTextureTile:
			u = uTile(dist)
		}

		cross := d0x*d1y - d0y*d1x
		dot := d0x*d1x + d0y*d1y
		p := pts[i]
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
					v0 := makeV(float32(px+math.Cos(a0)*hw), float32(py+math.Sin(a0)*hw), u, vTop, col)
					v1 := makeV(float32(px+math.Cos(a1)*hw), float32(py+math.Sin(a1)*hw), u, vTop, col)
					addTri(centerV, v0, v1)
				}
			}
			continue
		}

		// Determine outer normals and outer V coordinate for the bend.
		var n0x, n0y, n1x, n1y float64
		var vOuter float32
		if cross > 0 {
			// Turning CW in Y-down: top edge (+nTop) is on the outside.
			n0x, n0y = d0y, -d0x
			n1x, n1y = d1y, -d1x
			vOuter = vTop
		} else {
			// Turning CCW in Y-down: bottom edge (-nTop) is on the outside.
			n0x, n0y = -d0y, d0x
			n1x, n1y = -d1y, d1x
			vOuter = vBot
		}

		outer0 := makeV(float32(px+n0x*hw), float32(py+n0y*hw), u, vOuter, col)
		outer1 := makeV(float32(px+n1x*hw), float32(py+n1y*hw), u, vOuter, col)

		switch l.Joint {
		case LineJointBevel:
			addTri(centerV, outer0, outer1)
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
					continue
				}
			}
			// Fallback to bevel when miter exceeds MiterLimit.
			addTri(centerV, outer0, outer1)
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
			for s := 1; s <= steps; s++ {
				var nextV core.CanvasVertex
				if s == steps {
					nextV = outer1
				} else {
					ang := a0 + sweep*float64(s)/float64(steps)
					nextV = makeV(float32(px+math.Cos(ang)*hw), float32(py+math.Sin(ang)*hw), u, vOuter, col)
				}
				addTri(centerV, prevV, nextV)
				prevV = nextV
			}
		}
	}

	// 3. Emit open-line begin and end caps.
	if !l.Closed {
		emitCap := func(capKind LineCap, p math2d.Vec2, outX, outY, nTopX, nTopY, hw float64, u float32, col core.Color) {
			if capKind == LineCapNone || hw <= 0 {
				return
			}
			px, py := float64(p.X), float64(p.Y)
			switch capKind {
			case LineCapBox:
				t0 := makeV(float32(px+nTopX*hw), float32(py+nTopY*hw), u, vTop, col)
				b0 := makeV(float32(px-nTopX*hw), float32(py-nTopY*hw), u, vBot, col)
				t1 := makeV(float32(px+outX*hw+nTopX*hw), float32(py+outY*hw+nTopY*hw), u, vTop, col)
				b1 := makeV(float32(px+outX*hw-nTopX*hw), float32(py+outY*hw-nTopY*hw), u, vBot, col)
				addTri(t0, t1, b1)
				addTri(t0, b1, b0)
			case LineCapRound:
				centerV := makeV(float32(px), float32(py), u, vMid, col)
				// Sweep a semicircle from +nTop through +out to -nTop.
				aTop := math.Atan2(nTopY, nTopX)
				// Determine sweep sign so midpoint aligns with (outX, outY).
				crossSign := nTopX*outY - nTopY*outX
				sweep := math.Pi
				if crossSign < 0 {
					sweep = -math.Pi
				}
				prevV := makeV(float32(px+nTopX*hw), float32(py+nTopY*hw), u, vTop, col)
				for s := 1; s <= roundPrec; s++ {
					frac := float64(s) / float64(roundPrec)
					ang := aTop + sweep*frac
					vx := px + math.Cos(ang)*hw
					vy := py + math.Sin(ang)*hw
					vCoord := vTop + (vBot-vTop)*float32(frac)
					nextV := makeV(float32(vx), float32(vy), u, vCoord, col)
					addTri(centerV, prevV, nextV)
					prevV = nextV
				}
			}
		}

		if l.BeginCap != LineCapNone {
			dx, dy, sl := segDir(0)
			if sl > 0 {
				var u0 float32 = 0.5
				if useTex {
					u0 = 0
				}
				emitCap(l.BeginCap, pts[0], -dx, -dy, dy, -dx, float64(halfWAt(0)), u0, colorAt(0))
			}
		}
		if l.EndCap != LineCapNone {
			dx, dy, sl := segDir(segCount - 1)
			if sl > 0 {
				var uEnd float32 = 0.5
				if useTex {
					if l.TextureMode == LineTextureStretch {
						uEnd = texW
					} else {
						uEnd = uTile(totalLen)
						if uEnd == 0 {
							uEnd = texW
						}
					}
				}
				emitCap(l.EndCap, pts[len(pts)-1], dx, dy, dy, -dx, float64(halfWAt(totalLen)), uEnd, colorAt(totalLen))
			}
		}
	}

	c.vertices = verts
	c.bounds = meshBounds(verts)
}
