package csg

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// TextAlign selects how each line of a Text is placed horizontally relative to the origin.
type TextAlign int

const (
	// TextAlignLeft starts each line at the origin.
	TextAlignLeft TextAlign = iota
	// TextAlignCenter centers each line on the origin.
	TextAlignCenter
	// TextAlignRight ends each line at the origin.
	TextAlignRight
)

// ParseTextAlign parses a scene-file text alignment ("left", "center", "right"). An empty string defaults to TextAlignLeft.
func ParseTextAlign(s string) (TextAlign, error) {
	switch s {
	case "", "left":
		return TextAlignLeft, nil
	case "center":
		return TextAlignCenter, nil
	case "right":
		return TextAlignRight, nil
	default:
		return 0, fmt.Errorf("%w: unknown text alignment %q", ErrInvalidInput, s)
	}
}

const (
	defaultTextSegments = 4
	maxTextSegments     = 16
	// maxTextPoints bounds the flattened outline points of one Text, so a long string cannot allocate unbounded geometry; the solid it builds has at most about four faces per point, well under maxPolygonBudget.
	maxTextPoints = 1 << 16
	// maxGlyphPoints bounds the points of one glyph after its holes are bridged into its outline, the same limit internal/csgpoly puts on a polygon, because ear clipping is cubic in the point count.
	maxGlyphPoints = 2048
	// textEm is the em size, in pixels, at which glyphs are loaded. Outlines come back in 26.6 fixed point at this size, so an em is textEm*64 = 16384 units: fine enough to keep every font unit distinct, and small enough that sfnt's int32 scaling cannot overflow for any font.
	textEm      = 256
	textEmUnits = textEm * 64
)

// Text describes a string of glyphs from Font extruded along Z into a closed Solid. The origin is on the first line's baseline: X runs along the line, Y is up and the glyphs span Z from -Depth/2 to +Depth/2.
type Text struct {
	// Text is the string to draw; "\n" starts a new line. Every other rune must have an outline or be blank (such as a space) in Font.
	Text string
	// Font is the parsed TrueType (quadratic) or OpenType CFF (cubic) font the glyphs come from; DefaultFont returns Go Regular.
	Font *sfnt.Font
	// Size is the em height in world units.
	Size float32
	// Depth is the extrusion distance along Z.
	Depth float32
	// Segments is the number of straight steps each quadratic or cubic Bézier curve of an outline is flattened into, from 1 to 16; 0 uses 4, and larger values are clamped to 16.
	Segments int
	// Align places each line relative to the origin (default TextAlignLeft).
	Align TextAlign
	// LineSpacing is the distance between baselines in world units; 0 uses the font's line height at Size.
	LineSpacing float32
	// BevelThickness is the axial bevel extension along +Z and -Z on each cap in world units.
	// Both BevelThickness and BevelSize must be positive to enable beveling; zero disables beveling.
	BevelThickness float32
	// BevelSize is the radial XY bevel expansion in world units from each glyph cap outline to its side wall.
	BevelSize float32
	// BevelSegments is the number of bevel steps per cap (0 defaults to 4, clamped to 8; 1 gives a flat chamfer).
	BevelSegments int
	// BevelOffset shifts the starting XY offset of each beveled glyph cap outline in world units.
	BevelOffset float32
}

// DefaultFont returns the Go Regular font (golang.org/x/image/font/gofont/goregular), parsed once and shared. Its methods are safe for concurrent use when each caller passes its own sfnt.Buffer or nil.
var DefaultFont = sync.OnceValue(func() *sfnt.Font {
	f, err := sfnt.Parse(goregular.TTF)
	if err != nil {
		panic(fmt.Sprintf("csg: parse Go Regular: %v", err))
	}
	return f
})

// TextRuneError reports a rune of a Text that its font cannot draw. It wraps ErrInvalidInput.
type TextRuneError struct {
	// Rune is the rune the font has no glyph for.
	Rune rune
	// Offset is the rune's byte offset in Text.Text.
	Offset int
}

// Error returns the error's message.
func (e *TextRuneError) Error() string {
	return fmt.Sprintf("%s: the font has no glyph for %q (U+%04X) at byte %d", ErrInvalidInput, e.Rune, e.Rune, e.Offset)
}

// Unwrap returns ErrInvalidInput.
func (e *TextRuneError) Unwrap() error { return ErrInvalidInput }

// CheckTextRunes reports, as a *TextRuneError, the first rune of text other than "\n" that f has no glyph for. It does not load outlines, so a glyph that exists but is not a monochrome outline (such as a color emoji) is reported by Text.Build instead.
func CheckTextRunes(f *sfnt.Font, text string) error {
	if f == nil {
		return fmt.Errorf("%w: text requires a font", ErrInvalidInput)
	}
	var buf sfnt.Buffer
	for off, r := range text {
		if r == '\n' {
			continue
		}
		gi, err := f.GlyphIndex(&buf, r)
		if err != nil {
			return fmt.Errorf("%w: glyph index of %q: %w", ErrInvalidInput, r, err)
		}
		if gi == 0 {
			return &TextRuneError{Rune: r, Offset: off}
		}
	}
	return nil
}

// textContour is one closed outline of a glyph, in layout units (textEmUnits per em, Y up).
type textContour struct {
	pts  []v2
	area float64
}

// Build lays out t.Text with the font's advances and kerning, flattens each glyph's outline, triangulates every outer contour together with the holes nested in it, and extrudes the result into a closed Solid. Each glyph is its own closed shell; glyphs that touch or overlap are not merged. Outline details finer than about 0.0001 world units, the distance ToMesh welds T-junctions at, are dropped or can leave seams, so very small text loses them (Go Regular stays watertight from a Size of 0.5 up). It returns ErrInvalidInput for a nil font, empty or invisible text, non-finite or non-positive Size or Depth, a negative or non-finite LineSpacing, an unknown Align or a rune the font cannot draw (a *TextRuneError), and ErrComplexityLimit when the text flattens to more than 65,536 outline points or one glyph to more than 2,048.
func (t Text) Build() (*Solid, error) {
	switch {
	case t.Font == nil:
		return nil, fmt.Errorf("%w: text requires a font", ErrInvalidInput)
	case t.Text == "":
		return nil, fmt.Errorf("%w: text is empty", ErrInvalidInput)
	case !isFinite32(t.Size) || t.Size <= 0:
		return nil, fmt.Errorf("%w: text size %v must be finite and positive", ErrInvalidInput, t.Size)
	case !isFinite32(t.Depth) || t.Depth <= 0:
		return nil, fmt.Errorf("%w: text depth %v must be finite and positive", ErrInvalidInput, t.Depth)
	case !isFinite32(t.LineSpacing) || t.LineSpacing < 0:
		return nil, fmt.Errorf("%w: text line spacing %v must be finite and non-negative", ErrInvalidInput, t.LineSpacing)
	case t.Align != TextAlignLeft && t.Align != TextAlignCenter && t.Align != TextAlignRight:
		return nil, fmt.Errorf("%w: unsupported text alignment %d", ErrInvalidInput, int(t.Align))
	}
	if err := CheckTextRunes(t.Font, t.Text); err != nil {
		return nil, err
	}
	bSpec, hasBevel, err := parseBevel(t.BevelThickness, t.BevelSize, t.BevelOffset, t.BevelSegments, "text")
	if err != nil {
		return nil, err
	}
	steps := t.Segments
	if steps <= 0 {
		steps = defaultTextSegments
	}
	steps = min(steps, maxTextSegments)

	var buf sfnt.Buffer
	ppem := fixed.I(textEm)
	scale := float64(t.Size) / textEmUnits
	// Outline points closer than tol to the line through their neighbours are dropped: the slivers they would leave in the caps are finer than ToMesh can weld (tJunctionEps) and would make it split triangles without end.
	tol := 2 * tJunctionEps / scale
	lineHeight := float64(t.LineSpacing) / scale
	if t.LineSpacing == 0 {
		m, err := t.Font.Metrics(&buf, ppem, font.HintingNone)
		if err != nil {
			return nil, fmt.Errorf("%w: font metrics: %w", ErrInvalidInput, err)
		}
		lineHeight = float64(m.Height)
	}

	var glyphs [][]textContour
	total := 0
	for li, line := range splitTextLines(t.Text) {
		pens, width, err := t.layoutLine(&buf, ppem, line)
		if err != nil {
			return nil, err
		}
		var x0 float64
		switch t.Align {
		case TextAlignCenter:
			x0 = -width / 2
		case TextAlignRight:
			x0 = -width
		}
		y0 := -float64(li) * lineHeight
		for i, r := range line {
			gi, _ := t.Font.GlyphIndex(&buf, r)
			segs, err := t.Font.LoadGlyph(&buf, gi, ppem, nil)
			if err != nil {
				return nil, fmt.Errorf("%w: glyph %q: %w", ErrInvalidInput, r, err)
			}
			contours := flattenGlyph(segs, x0+pens[i], y0, steps, tol)
			for _, c := range contours {
				total += len(c.pts)
			}
			if total > maxTextPoints {
				return nil, fmt.Errorf("%w: text flattens to more than %d outline points; shorten it or lower segments", ErrComplexityLimit, maxTextPoints)
			}
			if len(contours) > 0 {
				glyphs = append(glyphs, contours)
			}
		}
	}
	if len(glyphs) == 0 {
		return nil, fmt.Errorf("%w: text %q has no visible glyph", ErrInvalidInput, t.Text)
	}

	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, g := range glyphs {
		for _, c := range g {
			for _, p := range c.pts {
				minX, maxX = min(minX, p.x), max(maxX, p.x)
				minY, maxY = min(minY, p.y), max(maxY, p.y)
			}
		}
	}
	ex := textExtruder{
		scale:    scale,
		tol:      tol,
		h:        float64(t.Depth) * 0.5,
		minX:     minX,
		minY:     minY,
		invW:     1 / max(maxX-minX, 1),
		invH:     1 / max(maxY-minY, 1),
		hasBevel: hasBevel,
		bevel: bevelSpec{
			thickness: bSpec.thickness,
			size:      bSpec.size / scale,
			offset:    bSpec.offset / scale,
			segments:  bSpec.segments,
		},
	}
	for _, g := range glyphs {
		if err := ex.glyph(g); err != nil {
			return nil, err
		}
	}
	if len(ex.polys) == 0 {
		return nil, fmt.Errorf("%w: text %q has no visible glyph", ErrInvalidInput, t.Text)
	}
	return &Solid{polys: ex.polys}, nil
}

// splitTextLines splits s at "\n" into lines of runes.
func splitTextLines(s string) [][]rune {
	lines := [][]rune{nil}
	for _, r := range s {
		if r == '\n' {
			lines = append(lines, nil)
			continue
		}
		lines[len(lines)-1] = append(lines[len(lines)-1], r)
	}
	return lines
}

// layoutLine returns the pen position of each rune of line, in layout units from the line's start, and the line's advance width.
func (t Text) layoutLine(buf *sfnt.Buffer, ppem fixed.Int26_6, line []rune) ([]float64, float64, error) {
	pens := make([]float64, len(line))
	var pen fixed.Int26_6
	var prev sfnt.GlyphIndex
	for i, r := range line {
		gi, _ := t.Font.GlyphIndex(buf, r)
		if i > 0 {
			k, err := t.Font.Kern(buf, prev, gi, ppem, font.HintingNone)
			if err != nil && !errors.Is(err, sfnt.ErrNotFound) {
				return nil, 0, fmt.Errorf("%w: kerning %q: %w", ErrInvalidInput, r, err)
			}
			pen += k
		}
		pens[i] = float64(pen)
		adv, err := t.Font.GlyphAdvance(buf, gi, ppem, font.HintingNone)
		if err != nil {
			return nil, 0, fmt.Errorf("%w: advance of %q: %w", ErrInvalidInput, r, err)
		}
		pen += adv
		prev = gi
	}
	return pens, float64(pen), nil
}

// flattenGlyph turns segs, a glyph loaded at textEm with its Y axis down, into closed contours in layout units with Y up, offset by (ox, oy). Each curve becomes steps straight lines; coincident consecutive points, points within tol of the line through their neighbours (simplifyContour), and contours left with fewer than three points or no area are dropped.
func flattenGlyph(segs sfnt.Segments, ox, oy float64, steps int, tol float64) []textContour {
	var out []textContour
	var cur []v2
	pt := func(p fixed.Point26_6) v2 { return v2{ox + float64(p.X), oy - float64(p.Y)} }
	add := func(p v2) {
		if n := len(cur); n > 0 && cur[n-1] == p {
			return
		}
		cur = append(cur, p)
	}
	closeContour := func() {
		if n := len(cur); n > 1 && cur[n-1] == cur[0] {
			cur = cur[:n-1]
		}
		cur = simplifyContour(cur, tol)
		if len(cur) >= 3 {
			if a := contourArea(cur); a != 0 {
				out = append(out, textContour{pts: cur, area: a})
			}
		}
		cur = nil
	}
	for _, s := range segs {
		switch s.Op {
		case sfnt.SegmentOpMoveTo:
			closeContour()
			add(pt(s.Args[0]))
		case sfnt.SegmentOpLineTo:
			add(pt(s.Args[0]))
		case sfnt.SegmentOpQuadTo:
			if len(cur) == 0 {
				continue
			}
			p0, p1, p2 := cur[len(cur)-1], pt(s.Args[0]), pt(s.Args[1])
			for i := 1; i <= steps; i++ {
				u := float64(i) / float64(steps)
				a, b, c := (1-u)*(1-u), 2*(1-u)*u, u*u
				add(v2{a*p0.x + b*p1.x + c*p2.x, a*p0.y + b*p1.y + c*p2.y})
			}
		case sfnt.SegmentOpCubeTo:
			if len(cur) == 0 {
				continue
			}
			p0, p1, p2, p3 := cur[len(cur)-1], pt(s.Args[0]), pt(s.Args[1]), pt(s.Args[2])
			for i := 1; i <= steps; i++ {
				u := float64(i) / float64(steps)
				w := 1 - u
				a, b, c, d := w*w*w, 3*w*w*u, 3*w*u*u, u*u*u
				add(v2{a*p0.x + b*p1.x + c*p2.x + d*p3.x, a*p0.y + b*p1.y + c*p2.y + d*p3.y})
			}
		}
	}
	closeContour()
	return out
}

// contourArea is the signed area of the closed contour pts: positive when it runs counter-clockwise.
func contourArea(pts []v2) float64 {
	var a float64
	for i, p := range pts {
		q := pts[(i+1)%len(pts)]
		a += p.x*q.y - q.x*p.y
	}
	return a / 2
}

// pointInContour reports whether p is inside the closed contour pts by the even-odd rule.
func pointInContour(p v2, pts []v2) bool {
	in := false
	for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
		a, b := pts[i], pts[j]
		if (a.y > p.y) != (b.y > p.y) && p.x < (b.x-a.x)*(p.y-a.y)/(b.y-a.y)+a.x {
			in = !in
		}
	}
	return in
}

// textExtruder accumulates the faces of extruded glyphs.
type textExtruder struct {
	scale, h, tol          float64
	minX, minY, invW, invH float64
	hasBevel               bool
	bevel                  bevelSpec
	polys                  []*poly
}

// glyph classifies the contours of one glyph by even-odd nesting depth, triangulates each outer contour with the holes directly inside it, and adds its caps and walls.
func (ex *textExtruder) glyph(contours []textContour) error {
	depth := make([]int, len(contours))
	for i, c := range contours {
		for j, o := range contours {
			if i != j && pointInContour(c.pts[0], o.pts) {
				depth[i]++
			}
		}
	}
	// An outer contour runs counter-clockwise and a hole clockwise, whatever direction the font draws them in.
	for i := range contours {
		if (depth[i]%2 == 0) != (contours[i].area > 0) {
			slices.Reverse(contours[i].pts)
			contours[i].area = -contours[i].area
		}
	}
	for i, outer := range contours {
		if depth[i]%2 != 0 {
			continue
		}
		var holes [][]v2
		for j, c := range contours {
			if depth[j] == depth[i]+1 && ex.parent(contours, depth, j) == i {
				holes = append(holes, c.pts)
			}
		}
		if err := ex.region(outer.pts, holes); err != nil {
			return err
		}
	}
	return nil
}

// parent returns the index of the contour that most closely contains contour j: among those that contain it and sit one nesting level up, the one with the smallest area.
func (ex *textExtruder) parent(contours []textContour, depth []int, j int) int {
	best := -1
	for i, o := range contours {
		if i == j || depth[i] != depth[j]-1 || !pointInContour(contours[j].pts[0], o.pts) {
			continue
		}
		if best < 0 || math.Abs(o.area) < math.Abs(contours[best].area) {
			best = i
		}
	}
	return best
}

// region triangulates the counter-clockwise outline outer with its clockwise holes and adds the front and back caps and the side walls of every contour.
func (ex *textExtruder) region(outer []v2, holes [][]v2) error {
	var rings [][][]v2
	capOuter, capHoles := outer, holes
	if ex.hasBevel {
		var err error
		rings, err = buildBevelRings(outer, holes, ex.bevel, 1e-7/ex.scale, "text")
		if err != nil {
			return err
		}
		capOuter = rings[0][0]
		capHoles = rings[0][1:]
	}
	pts := slices.Clone(capOuter)
	ring := make([]int, len(capOuter))
	for i := range ring {
		ring[i] = i
	}
	loops := [][]int{slices.Clone(ring)}
	holeRings := make([][]int, len(capHoles))
	for k, h := range capHoles {
		base := len(pts)
		pts = append(pts, h...)
		holeRings[k] = make([]int, len(h))
		for i := range h {
			holeRings[k][i] = base + i
		}
		loops = append(loops, holeRings[k])
	}
	// Bridge holes from left to right, each from its leftmost point, so the leftward ray from a hole can only meet the outline or a hole already bridged into it.
	slices.SortStableFunc(holeRings, func(a, b []int) int {
		return compareLeftmost(pts, a, b)
	})
	for _, h := range holeRings {
		var err error
		ring, err = bridgeHole(pts, ring, h)
		if err != nil {
			return err
		}
	}
	if len(ring) > maxGlyphPoints {
		return fmt.Errorf("%w: a glyph flattens to %d points, more than %d; lower segments", ErrComplexityLimit, len(ring), maxGlyphPoints)
	}
	tris, err := triangulateRing(pts, ring, ex.tol)
	if err != nil {
		return err
	}

	capUV := func(p v2) v2 { return v2{(p.x - ex.minX) * ex.invW, (p.y - ex.minY) * ex.invH} }
	if ex.hasBevel {
		ex.polys, err = appendBeveledExtrusion(ex.polys, pts, tris, rings, ex.h, ex.bevel, ex.scale, capUV, "text")
		return err
	}
	world := func(p v2, z float64) v3 { return v3{p.x * ex.scale, p.y * ex.scale, z} }
	frontN, backN := v3{0, 0, 1}, v3{0, 0, -1}
	for _, tr := range tris {
		a, b, c := pts[tr[0]], pts[tr[1]], pts[tr[2]]
		ex.add(
			vertex{pos: world(a, ex.h), nrm: frontN, uv: capUV(a)},
			vertex{pos: world(b, ex.h), nrm: frontN, uv: capUV(b)},
			vertex{pos: world(c, ex.h), nrm: frontN, uv: capUV(c)},
		)
		ex.add(
			vertex{pos: world(a, -ex.h), nrm: backN, uv: capUV(a)},
			vertex{pos: world(c, -ex.h), nrm: backN, uv: capUV(c)},
			vertex{pos: world(b, -ex.h), nrm: backN, uv: capUV(b)},
		)
	}
	// Every contour is already wound so that the solid lies on its left, so the right-hand normal of each edge points out of the glyph.
	for _, loop := range loops {
		lp := make([]v2, len(loop))
		for i, idx := range loop {
			lp[i] = pts[idx]
		}
		perim := perimeterCoords(lp)
		for i := range lp {
			pi, pj := lp[i], lp[(i+1)%len(lp)]
			nrm, ok := (v3{pj.y - pi.y, -(pj.x - pi.x), 0}).norm()
			if !ok {
				continue
			}
			ex.add(
				vertex{pos: world(pi, ex.h), nrm: nrm, uv: v2{perim[i], 0}},
				vertex{pos: world(pi, -ex.h), nrm: nrm, uv: v2{perim[i], 1}},
				vertex{pos: world(pj, -ex.h), nrm: nrm, uv: v2{perim[i+1], 1}},
				vertex{pos: world(pj, ex.h), nrm: nrm, uv: v2{perim[i+1], 0}},
			)
		}
	}
	return nil
}

func (ex *textExtruder) add(verts ...vertex) {
	if p, ok := newPoly(verts, 0); ok {
		ex.polys = append(ex.polys, p)
	}
}

// leftmost returns the position in ring of its point with the smallest X, and among those the smallest Y.
func leftmost(pts []v2, ring []int) int {
	best := 0
	for i, idx := range ring {
		p, b := pts[idx], pts[ring[best]]
		if p.x < b.x || (p.x == b.x && p.y < b.y) {
			best = i
		}
	}
	return best
}

func compareLeftmost(pts []v2, a, b []int) int {
	pa, pb := pts[a[leftmost(pts, a)]], pts[b[leftmost(pts, b)]]
	return cmp.Or(cmp.Compare(pa.x, pb.x), cmp.Compare(pa.y, pb.y))
}

// bridgeHole joins the clockwise hole to the counter-clockwise ring with a pair of coincident edges between the hole's leftmost point and a ring point it can see, and returns the combined ring. The bridge's two ends appear twice under the same indices, which triangulateRing expects. It follows the hole elimination of David Eberly's "Triangulation by Ear Clipping" as earcut implements it.
func bridgeHole(pts []v2, ring, hole []int) ([]int, error) {
	hi := leftmost(pts, hole)
	h := pts[hole[hi]]
	n := len(ring)

	// Cast a ray from h to the left and find the nearest ring edge it crosses.
	qx := math.Inf(-1)
	m := -1
	for i := range n {
		a, b := pts[ring[i]], pts[ring[(i+1)%n]]
		// The solid lies on the left of every directed ring edge, so a ray cast left from inside the solid can only exit across a downward edge.
		if a.y <= b.y || h.y > a.y || h.y < b.y {
			continue
		}
		x := a.x + (h.y-a.y)*(b.x-a.x)/(b.y-a.y)
		if x > h.x || x <= qx {
			continue
		}
		qx = x
		if a.x < b.x {
			m = i
		} else {
			m = (i + 1) % n
		}
		if x == h.x {
			break
		}
	}
	if m < 0 {
		return nil, fmt.Errorf("%w: a glyph hole lies outside its outline", ErrInvalidInput)
	}

	// A ring point inside the triangle (h, ray hit, edge end) may hide the edge end from h; take the one closest in angle to the ray that h can reach from inside the ring.
	if qx != h.x {
		mp := pts[ring[m]]
		tanMin := math.Inf(1)
		for i := range n {
			p := pts[ring[i]]
			if p.x > h.x || p.x < mp.x || p.x == h.x || !pointInTriangleAny(p, h, v2{qx, h.y}, mp) {
				continue
			}
			tan := math.Abs(h.y-p.y) / (h.x - p.x)
			if !locallyInside(pts, ring, i, h) {
				continue
			}
			if tan < tanMin || (tan == tanMin && p.x > pts[ring[m]].x) {
				m, tanMin = i, tan
			}
		}
	}

	out := make([]int, 0, n+len(hole)+2)
	out = append(out, ring[:m+1]...)
	for k := range len(hole) + 1 {
		out = append(out, hole[(hi+k)%len(hole)])
	}
	out = append(out, ring[m])
	out = append(out, ring[m+1:]...)
	return out, nil
}

// pointInTriangleAny reports whether p is inside or on the triangle (a, b, c) of either winding.
func pointInTriangleAny(p, a, b, c v2) bool {
	d1, d2, d3 := cross2D(a, b, p), cross2D(b, c, p), cross2D(c, a, p)
	neg := d1 < 0 || d2 < 0 || d3 < 0
	pos := d1 > 0 || d2 > 0 || d3 > 0
	return !(neg && pos)
}

// locallyInside reports whether the direction from the ring point at position i towards p starts inside the counter-clockwise ring.
func locallyInside(pts []v2, ring []int, i int, p v2) bool {
	n := len(ring)
	prev, cur, next := pts[ring[(i+n-1)%n]], pts[ring[i]], pts[ring[(i+1)%n]]
	if cross2D(prev, cur, next) >= 0 {
		return cross2D(cur, next, p) >= 0 && cross2D(cur, prev, p) <= 0
	}
	return cross2D(cur, next, p) >= 0 || cross2D(cur, prev, p) <= 0
}

// simplifyContour removes, until none is left, every point of the closed contour pts that lies within tol of the line through its two neighbours, and returns the rest; fewer than three points means the contour has collapsed.
func simplifyContour(pts []v2, tol float64) []v2 {
	tolSq := tol * tol
	for changed := true; changed && len(pts) >= 3; {
		changed = false
		out := pts[:0:0]
		for i, p := range pts {
			prev := pts[len(pts)-1]
			if len(out) > 0 {
				prev = out[len(out)-1]
			}
			next := pts[(i+1)%len(pts)]
			if i == len(pts)-1 && len(out) > 0 {
				next = out[0]
			}
			dx, dy := next.x-prev.x, next.y-prev.y
			lenSq := dx*dx + dy*dy
			c := cross2D(prev, next, p)
			if lenSq == 0 || c*c <= tolSq*lenSq {
				changed = true
				continue
			}
			out = append(out, p)
		}
		pts = out
	}
	return pts
}
