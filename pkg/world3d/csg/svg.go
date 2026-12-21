package csg

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

const (
	defaultSVGCurveTolerance = 0.01
	maxSVGInputBytes         = 4 << 20 // 4 MiB
	maxSVGDepth              = 64
	maxSVGElements           = 4096
	maxSVGPathCommands       = 32768
	maxSVGSubpaths           = 4096
	maxSVGTotalPoints        = 1 << 16 // 65,536 points, matching maxTextPoints
	maxBezierSubdivDepth     = 12
	maxSVGCoord              = 1e9
)

// SVGFillRule selects how nested SVG subpaths determine filled regions and holes.
type SVGFillRule int

const (
	// SVGFillNonZero fills regions with a non-zero winding number (SVG default).
	SVGFillNonZero SVGFillRule = iota
	// SVGFillEvenOdd fills regions with an odd ray-crossing count.
	SVGFillEvenOdd
)

// String returns the canonical SVG spelling of r ("nonzero" or "evenodd").
func (r SVGFillRule) String() string {
	switch r {
	case SVGFillNonZero:
		return "nonzero"
	case SVGFillEvenOdd:
		return "evenodd"
	default:
		return fmt.Sprintf("SVGFillRule(%d)", int(r))
	}
}

// SVGOptions configures [LoadSVG], [LoadSVGBytes], [LoadSVGFS], and [ParseSVGPath].
type SVGOptions struct {
	// Scale multiplies all SVG coordinates into output 2D units.
	// Zero defaults to 1.0. Must be finite and non-negative.
	Scale float32
	// CurveTolerance is the maximum chord error in output units (after Scale)
	// used when adaptively flattening Bézier curves and elliptical arcs.
	// Zero defaults to 0.01. Must be finite and non-negative.
	CurveTolerance float32
	// KeepYDown preserves SVG's native Y-down axis instead of flipping Y to
	// 3D Y-up. By default (false), Y is negated so SVG artwork stands right-side
	// up in 3D XY space.
	KeepYDown bool
	// DefaultFillRule selects the inherited fill-rule when an element or path
	// does not specify one (default SVGFillNonZero).
	DefaultFillRule SVGFillRule
}

type resolvedSVGOptions struct {
	scale           float64
	tol             float64
	tolSq16         float64
	keepYDown       bool
	defaultFillRule SVGFillRule
}

func resolveSVGOptions(opts SVGOptions) (resolvedSVGOptions, error) {
	if !isFinite32(opts.Scale) || opts.Scale < 0 {
		return resolvedSVGOptions{}, fmt.Errorf("%w: SVG scale %v must be finite and non-negative", ErrInvalidInput, opts.Scale)
	}
	if !isFinite32(opts.CurveTolerance) || opts.CurveTolerance < 0 {
		return resolvedSVGOptions{}, fmt.Errorf("%w: SVG curve tolerance %v must be finite and non-negative", ErrInvalidInput, opts.CurveTolerance)
	}
	if opts.DefaultFillRule != SVGFillNonZero && opts.DefaultFillRule != SVGFillEvenOdd {
		return resolvedSVGOptions{}, fmt.Errorf("%w: unsupported SVG fill rule %d", ErrInvalidInput, int(opts.DefaultFillRule))
	}
	scale := float64(opts.Scale)
	if scale == 0 {
		scale = 1
	}
	tol := float64(opts.CurveTolerance)
	if tol == 0 {
		tol = defaultSVGCurveTolerance
	}
	return resolvedSVGOptions{
		scale:           scale,
		tol:             tol,
		tolSq16:         16 * tol * tol,
		keepYDown:       opts.KeepYDown,
		defaultFillRule: opts.DefaultFillRule,
	}, nil
}

// SVGContour is one closed 2D filled region extracted from an SVG element: a
// counter-clockwise outer outline with optional clockwise inner holes, ready to
// feed directly into [Polygon] extrusion or [mesh3d.ShapeMesh].
type SVGContour struct {
	// Outer is the counter-clockwise outer boundary in the XY plane.
	Outer []math3d.Vec2
	// Holes are clockwise inner cutout loops lying strictly inside Outer.
	Holes [][]math3d.Vec2
}

// Polygon returns a [Polygon] populated with c.Outer and c.Holes ready for
// extrusion. Set Mode, Depth, SpinDegrees, Path, or bevel fields on the
// returned Polygon before calling Build.
func (c SVGContour) Polygon() Polygon {
	var holes [][]math3d.Vec2
	if len(c.Holes) > 0 {
		holes = make([][]math3d.Vec2, len(c.Holes))
		for i, h := range c.Holes {
			holes[i] = slices.Clone(h)
		}
	}
	return Polygon{
		Points: slices.Clone(c.Outer),
		Holes:  holes,
		Mode:   PolygonDepth,
	}
}

// Extrude builds a watertight [Solid] by depth-extruding c along Z from
// -depth/2 to +depth/2.
func (c SVGContour) Extrude(depth float32) (*Solid, error) {
	p := c.Polygon()
	p.Mode = PolygonDepth
	p.Depth = depth
	return p.Build()
}

// ShapeMesh triangulates c into a flat [mesh3d.Mesh] in the XY plane facing +Z
// with bounding-box UVs in [0, 1].
func (c SVGContour) ShapeMesh() (mesh3d.Mesh, error) {
	m, err := mesh3d.ShapeMesh(c.Outer, c.Holes)
	if err != nil {
		return mesh3d.Mesh{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	return m, nil
}

// SVGShape is one rendered SVG shape element (<path>, <rect>, <circle>,
// <ellipse>, <polygon>, or <polyline>) resolved into 2D contours with holes and
// inherited fill style metadata.
type SVGShape struct {
	// ID is the element's optional "id" attribute.
	ID string
	// Contours holds each filled outer contour and its direct inner holes,
	// classified according to FillRule (including multi-level islands inside
	// holes).
	Contours []SVGContour
	// FillColor is the resolved sRGB RGBA fill color with each channel in [0, 1],
	// where W is the effective fill alpha (color alpha * fill-opacity * inherited
	// opacity).
	FillColor math3d.Vec4
	// FillOpacity is the effective fill opacity in [0, 1] (fill-opacity *
	// inherited group opacity).
	FillOpacity float32
	// FillRule is the resolved SVG fill-rule ("nonzero" or "evenodd").
	FillRule SVGFillRule
}

// LinearFillColor converts s.FillColor from sRGB into linear RGBA (matching
// [mesh3d.Mesh.LinearColors] and [GLBMaterial.BaseColor]).
func (s SVGShape) LinearFillColor() math3d.Vec4 {
	return math3d.Vec4{
		X: srgbToLinear32(s.FillColor.X),
		Y: srgbToLinear32(s.FillColor.Y),
		Z: srgbToLinear32(s.FillColor.Z),
		W: s.FillColor.W,
	}
}

func srgbToLinear32(c float32) float32 {
	v := float64(c)
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	if v <= 0.04045 {
		return float32(v / 12.92)
	}
	return float32(math.Pow((v+0.055)/1.055, 2.4))
}

// Polygons returns one [Polygon] per contour in s, ready to configure and Build.
func (s SVGShape) Polygons() []Polygon {
	if len(s.Contours) == 0 {
		return nil
	}
	out := make([]Polygon, len(s.Contours))
	for i, c := range s.Contours {
		out[i] = c.Polygon()
	}
	return out
}

// Extrude builds a closed [Solid] by depth-extruding every contour in s along Z
// from -depth/2 to +depth/2. Each contour becomes an independent closed shell
// with outward normals.
func (s SVGShape) Extrude(depth float32) (*Solid, error) {
	if !isFinite32(depth) || depth <= 0 {
		return nil, fmt.Errorf("%w: SVG extrude depth %v must be finite and positive", ErrInvalidInput, depth)
	}
	if len(s.Contours) == 0 {
		return nil, fmt.Errorf("%w: SVG shape has no contours", ErrInvalidInput)
	}
	var polys []*poly
	for _, c := range s.Contours {
		part, err := c.Extrude(depth)
		if err != nil {
			return nil, err
		}
		if len(polys)+len(part.polys) > maxPolygonBudget {
			return nil, ErrComplexityLimit
		}
		polys = append(polys, part.polys...)
	}
	return &Solid{polys: polys}, nil
}

// ShapeMesh triangulates all contours in s into one flat [mesh3d.Mesh] in the
// XY plane facing +Z with unified bounding-box UVs in [0, 1].
func (s SVGShape) ShapeMesh() (mesh3d.Mesh, error) {
	if len(s.Contours) == 0 {
		return mesh3d.Mesh{}, fmt.Errorf("%w: SVG shape has no contours", ErrInvalidInput)
	}
	if len(s.Contours) == 1 {
		return s.Contours[0].ShapeMesh()
	}
	var out mesh3d.Mesh
	for _, c := range s.Contours {
		m, err := c.ShapeMesh()
		if err != nil {
			return mesh3d.Mesh{}, err
		}
		base := uint32(len(out.Positions))
		out.Positions = append(out.Positions, m.Positions...)
		out.Normals = append(out.Normals, m.Normals...)
		out.UVs = append(out.UVs, m.UVs...)
		for _, idx := range m.Indices {
			out.Indices = append(out.Indices, base+idx)
		}
	}
	if len(out.Positions) > 0 {
		minX, maxX := float64(out.Positions[0].X), float64(out.Positions[0].X)
		minY, maxY := float64(out.Positions[0].Y), float64(out.Positions[0].Y)
		for _, p := range out.Positions[1:] {
			minX, maxX = min(minX, float64(p.X)), max(maxX, float64(p.X))
			minY, maxY = min(minY, float64(p.Y)), max(maxY, float64(p.Y))
		}
		var invW, invH float64
		if w := maxX - minX; w > 1e-12 {
			invW = 1.0 / w
		}
		if h := maxY - minY; h > 1e-12 {
			invH = 1.0 / h
		}
		for i, p := range out.Positions {
			out.UVs[i] = math3d.Vec2{
				X: float32((float64(p.X) - minX) * invW),
				Y: float32((float64(p.Y) - minY) * invH),
			}
		}
	}
	return out, nil
}

// ExtrudeSVGShapes depth-extrudes every shape in shapes along Z from -depth/2
// to +depth/2 into a single [Solid], assigning material ID i to shapes[i] so
// [Solid.ToMesh] and [Result.SubMeshes] preserve per-shape materials. Each
// contour is emitted as its own closed shell without boolean merging, matching
// [Text.Build].
func ExtrudeSVGShapes(shapes []SVGShape, depth float32) (*Solid, error) {
	if !isFinite32(depth) || depth <= 0 {
		return nil, fmt.Errorf("%w: SVG extrude depth %v must be finite and positive", ErrInvalidInput, depth)
	}
	if len(shapes) == 0 {
		return nil, fmt.Errorf("%w: no SVG shapes to extrude", ErrInvalidInput)
	}
	var polys []*poly
	for i, sh := range shapes {
		if len(sh.Contours) == 0 {
			continue
		}
		part, err := sh.Extrude(depth)
		if err != nil {
			return nil, err
		}
		if len(polys)+len(part.polys) > maxPolygonBudget {
			return nil, ErrComplexityLimit
		}
		for _, p := range part.polys {
			p.matID = i
			polys = append(polys, p)
		}
	}
	if len(polys) == 0 {
		return nil, fmt.Errorf("%w: no extrudable contours in SVG shapes", ErrInvalidInput)
	}
	return &Solid{polys: polys}, nil
}

// LoadSVG parses an SVG XML document from r into filled 2D shapes with resolved
// transforms, presentation styles, adaptive curve flattening, and outer/hole
// contour nesting.
func LoadSVG(r io.Reader, opts SVGOptions) ([]SVGShape, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: SVG reader is nil", ErrInvalidInput)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxSVGInputBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read SVG: %w", ErrInvalidInput, err)
	}
	if len(data) > maxSVGInputBytes {
		return nil, fmt.Errorf("%w: SVG input exceeds %d bytes", ErrComplexityLimit, maxSVGInputBytes)
	}
	return LoadSVGBytes(data, opts)
}

// LoadSVGBytes parses an SVG XML document from data into filled 2D shapes.
func LoadSVGBytes(data []byte, opts SVGOptions) ([]SVGShape, error) {
	if len(data) > maxSVGInputBytes {
		return nil, fmt.Errorf("%w: SVG input exceeds %d bytes", ErrComplexityLimit, maxSVGInputBytes)
	}
	cfg, err := resolveSVGOptions(opts)
	if err != nil {
		return nil, err
	}
	return parseSVGDocument(data, cfg)
}

// LoadSVGFS opens path from fsys and parses it as an SVG document.
func LoadSVGFS(fsys fs.FS, path string, opts SVGOptions) ([]SVGShape, error) {
	if fsys == nil {
		return nil, fmt.Errorf("%w: SVG filesystem is nil", ErrInvalidInput)
	}
	f, err := fsys.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%w: open SVG %q: %w", ErrInvalidInput, path, err)
	}
	defer f.Close()
	return LoadSVG(f, opts)
}

// ParseSVGPath parses a standalone SVG path "d" attribute into classified
// outer-and-hole contours using opts.
func ParseSVGPath(d string, opts SVGOptions) ([]SVGContour, error) {
	cfg, err := resolveSVGOptions(opts)
	if err != nil {
		return nil, err
	}
	mat := rootSVGMatrix(cfg)
	budget := maxSVGTotalPoints
	loops, err := parsePathData(d, mat, cfg.tolSq16, &budget)
	if err != nil {
		return nil, err
	}
	return classifySVGContours(loops, cfg.defaultFillRule), nil
}

// svgMat2D represents a 2D affine matrix:
//
//	[ a  c  e ] [ x ]   [ a*x + c*y + e ]
//	[ b  d  f ] [ y ] = [ b*x + d*y + f ]
//	[ 0  0  1 ] [ 1 ]   [       1       ]
type svgMat2D struct{ a, b, c, d, e, f float64 }

func svgMatIdentity() svgMat2D { return svgMat2D{1, 0, 0, 1, 0, 0} }

func rootSVGMatrix(cfg resolvedSVGOptions) svgMat2D {
	sy := -cfg.scale
	if cfg.keepYDown {
		sy = cfg.scale
	}
	return svgMat2D{a: cfg.scale, d: sy}
}

func (m svgMat2D) mul(n svgMat2D) svgMat2D {
	return svgMat2D{
		a: m.a*n.a + m.c*n.b,
		b: m.b*n.a + m.d*n.b,
		c: m.a*n.c + m.c*n.d,
		d: m.b*n.c + m.d*n.d,
		e: m.a*n.e + m.c*n.f + m.e,
		f: m.b*n.e + m.d*n.f + m.f,
	}
}

func (m svgMat2D) apply(p v2) v2 {
	return v2{
		x: m.a*p.x + m.c*p.y + m.e,
		y: m.b*p.x + m.d*p.y + m.f,
	}
}

func (m svgMat2D) det() float64 {
	return m.a*m.d - m.b*m.c
}

func (m svgMat2D) finite() bool {
	return isFinite64(m.a) && isFinite64(m.b) && isFinite64(m.c) &&
		isFinite64(m.d) && isFinite64(m.e) && isFinite64(m.f)
}

type svgStyleState struct {
	mat          svgMat2D
	fillColor    math3d.Vec4 // sRGB RGBA; W is color's own alpha
	currentColor math3d.Vec4 // inherited CSS "color" property
	hasFill      bool
	fillOpacity  float64 // inherited fill-opacity in [0, 1]
	groupOpacity float64 // accumulated group opacity product in [0, 1]
	fillRule     SVGFillRule
	visible      bool // visibility != hidden/collapse
	displayNone  bool // display == none (cannot be overridden by descendants)
	skipSubtree  bool // non-rendered container or foreign namespace
}

func isSVGNonRenderedContainer(local string) bool {
	switch local {
	case "defs", "clipPath", "mask", "symbol", "marker", "pattern",
		"linearGradient", "radialGradient", "filter", "style", "script",
		"title", "desc", "metadata", "foreignObject":
		return true
	default:
		return false
	}
}

func isSVGNamespace(space string) bool {
	return space == "" || space == "http://www.w3.org/2000/svg"
}

func parseSVGDocument(data []byte, cfg resolvedSVGOptions) ([]SVGShape, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true

	rootState := svgStyleState{
		mat:          rootSVGMatrix(cfg),
		fillColor:    math3d.Vec4{X: 0, Y: 0, Z: 0, W: 1},
		currentColor: math3d.Vec4{X: 0, Y: 0, Z: 0, W: 1},
		hasFill:      true,
		fillOpacity:  1,
		groupOpacity: 1,
		fillRule:     cfg.defaultFillRule,
		visible:      true,
	}

	var stack []svgStyleState
	var shapes []SVGShape
	sawRoot := false
	elemCount := 0
	pointBudget := maxSVGTotalPoints

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: malformed SVG XML: %w", ErrInvalidInput, err)
		}

		switch t := tok.(type) {
		case xml.Directive:
			if bytes.Contains(bytes.ToUpper(t), []byte("ENTITY")) {
				return nil, fmt.Errorf("%w: XML ENTITY declarations are forbidden in SVG", ErrInvalidInput)
			}

		case xml.StartElement:
			elemCount++
			if elemCount > maxSVGElements {
				return nil, fmt.Errorf("%w: SVG exceeds %d elements", ErrComplexityLimit, maxSVGElements)
			}
			if len(stack)+1 > maxSVGDepth {
				return nil, fmt.Errorf("%w: SVG nesting depth exceeds %d", ErrComplexityLimit, maxSVGDepth)
			}

			if !sawRoot {
				if !isSVGNamespace(t.Name.Space) || t.Name.Local != "svg" {
					return nil, fmt.Errorf("%w: expected <svg> root element, got <%s>", ErrInvalidInput, t.Name.Local)
				}
				sawRoot = true
				st, err := applySVGElementState(rootState, t, true)
				if err != nil {
					return nil, err
				}
				stack = append(stack, st)
				continue
			}
			if len(stack) == 0 {
				return nil, fmt.Errorf("%w: unexpected element <%s> after root </svg>", ErrInvalidInput, t.Name.Local)
			}

			parent := stack[len(stack)-1]
			if parent.skipSubtree || parent.displayNone || !isSVGNamespace(t.Name.Space) || isSVGNonRenderedContainer(t.Name.Local) {
				child := parent
				child.skipSubtree = true
				stack = append(stack, child)
				continue
			}

			st, err := applySVGElementState(parent, t, false)
			if err != nil {
				return nil, err
			}
			stack = append(stack, st)

			if st.displayNone || !st.visible || !st.hasFill {
				continue
			}
			effOpacity := st.fillOpacity * st.groupOpacity
			effAlpha := float64(st.fillColor.W) * effOpacity
			if effAlpha <= 0 {
				continue
			}
			normSq := st.mat.a*st.mat.a + st.mat.b*st.mat.b + st.mat.c*st.mat.c + st.mat.d*st.mat.d
			if normSq == 0 || math.Abs(st.mat.det()) <= 1e-15*normSq {
				// Singular transform (e.g. scale(0)) collapses all area to zero.
				continue
			}

			loops, isShape, err := extractSVGElementLoops(t, st.mat, cfg.tolSq16, &pointBudget)
			if err != nil {
				return nil, err
			}
			if !isShape || len(loops) == 0 {
				continue
			}
			contours := classifySVGContours(loops, st.fillRule)
			if len(contours) == 0 {
				continue
			}
			fc := st.fillColor
			fc.W = float32(clampUnit(effAlpha))
			shapes = append(shapes, SVGShape{
				ID:          svgAttr(t.Attr, "id"),
				Contours:    contours,
				FillColor:   fc,
				FillOpacity: float32(clampUnit(effOpacity)),
				FillRule:    st.fillRule,
			})

		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}

	if !sawRoot {
		return nil, fmt.Errorf("%w: empty SVG document", ErrInvalidInput)
	}
	return shapes, nil
}

func svgAttr(attrs []xml.Attr, name string) string {
	for _, a := range attrs {
		if a.Name.Space == "" && a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func applySVGElementState(parent svgStyleState, elem xml.StartElement, isRoot bool) (svgStyleState, error) {
	st := parent

	// Handle nested <svg x y> translation before transform attribute.
	if !isRoot && elem.Name.Local == "svg" {
		var tx, ty float64
		if v := svgAttr(elem.Attr, "x"); v != "" {
			var err error
			tx, err = parseSVGLength(v)
			if err != nil {
				return st, err
			}
		}
		if v := svgAttr(elem.Attr, "y"); v != "" {
			var err error
			ty, err = parseSVGLength(v)
			if err != nil {
				return st, err
			}
		}
		if tx != 0 || ty != 0 {
			st.mat = st.mat.mul(svgMat2D{1, 0, 0, 1, tx, ty})
		}
	}

	if tf := svgAttr(elem.Attr, "transform"); tf != "" {
		m, err := parseSVGTransform(tf)
		if err != nil {
			return st, err
		}
		st.mat = st.mat.mul(m)
		if !st.mat.finite() {
			return st, fmt.Errorf("%w: SVG transform overflow", ErrInvalidInput)
		}
	}

	// Collect presentation attributes first, then let inline style override them.
	// Apply "color" before "fill" so fill="currentColor" sees the element's own color.
	props := make(map[string]string, 8)
	for _, a := range elem.Attr {
		if a.Name.Space != "" {
			continue
		}
		switch a.Name.Local {
		case "color", "fill", "fill-opacity", "opacity", "fill-rule", "visibility", "display":
			props[a.Name.Local] = strings.TrimSpace(a.Value)
		}
	}
	if styleAttr := svgAttr(elem.Attr, "style"); styleAttr != "" {
		for decl := range strings.SplitSeq(styleAttr, ";") {
			decl = strings.TrimSpace(decl)
			if decl == "" {
				continue
			}
			k, v, ok := strings.Cut(decl, ":")
			if !ok {
				continue
			}
			k = strings.ToLower(strings.TrimSpace(k))
			v = stripCSSImportant(strings.TrimSpace(v))
			switch k {
			case "color", "fill", "fill-opacity", "opacity", "fill-rule", "visibility", "display":
				props[k] = v
			}
		}
	}

	if v, ok := props["display"]; ok && v != "" {
		if strings.EqualFold(v, "none") {
			st.displayNone = true
		}
	}
	if v, ok := props["visibility"]; ok && v != "" && !strings.EqualFold(v, "inherit") {
		switch strings.ToLower(v) {
		case "visible":
			st.visible = true
		case "hidden", "collapse":
			st.visible = false
		}
	}
	if v, ok := props["color"]; ok && v != "" && !strings.EqualFold(v, "inherit") {
		if c, isNone, okColor := parseSVGColor(v, st.currentColor); okColor && !isNone {
			st.currentColor = c
		}
	}
	if v, ok := props["fill"]; ok && v != "" && !strings.EqualFold(v, "inherit") {
		c, isNone, okColor := parseSVGColor(v, st.currentColor)
		if !okColor {
			return st, fmt.Errorf("%w: invalid SVG fill %q", ErrInvalidInput, v)
		}
		if isNone {
			st.hasFill = false
		} else {
			st.hasFill = true
			st.fillColor = c
		}
	}
	if v, ok := props["fill-opacity"]; ok && v != "" && !strings.EqualFold(v, "inherit") {
		op, err := parseSVGOpacity(v)
		if err != nil {
			return st, fmt.Errorf("%w: invalid fill-opacity %q", ErrInvalidInput, v)
		}
		st.fillOpacity = op
	}
	if v, ok := props["opacity"]; ok && v != "" && !strings.EqualFold(v, "inherit") {
		op, err := parseSVGOpacity(v)
		if err != nil {
			return st, fmt.Errorf("%w: invalid opacity %q", ErrInvalidInput, v)
		}
		st.groupOpacity *= op
	}
	if v, ok := props["fill-rule"]; ok && v != "" && !strings.EqualFold(v, "inherit") {
		switch strings.ToLower(v) {
		case "nonzero":
			st.fillRule = SVGFillNonZero
		case "evenodd":
			st.fillRule = SVGFillEvenOdd
		default:
			return st, fmt.Errorf("%w: unknown SVG fill-rule %q", ErrInvalidInput, v)
		}
	}

	return st, nil
}

func stripCSSImportant(v string) string {
	low := strings.ToLower(v)
	if idx := strings.LastIndex(low, "!important"); idx >= 0 && strings.TrimSpace(low[idx+len("!important"):]) == "" {
		return strings.TrimSpace(v[:idx])
	}
	return v
}

func clampUnit(v float64) float64 {
	return max(0, min(1, v))
}

func parseSVGOpacity(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "%") {
		f, err := strconv.ParseFloat(strings.TrimSpace(s[:len(s)-1]), 64)
		if err != nil || !isFinite64(f) {
			return 0, ErrInvalidInput
		}
		return clampUnit(f / 100), nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || !isFinite64(f) {
		return 0, ErrInvalidInput
	}
	return clampUnit(f), nil
}

// parseSVGLength parses an SVG coordinate or length attribute, accepting
// unitless numbers and CSS absolute length units (px, pt, pc, in, cm, mm).
func parseSVGLength(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("%w: empty SVG length", ErrInvalidInput)
	}
	low := strings.ToLower(s)
	mult := 1.0
	switch {
	case strings.HasSuffix(low, "px"):
		s = strings.TrimSpace(s[:len(s)-2])
	case strings.HasSuffix(low, "pt"):
		s = strings.TrimSpace(s[:len(s)-2])
		mult = 96.0 / 72.0
	case strings.HasSuffix(low, "pc"):
		s = strings.TrimSpace(s[:len(s)-2])
		mult = 16.0
	case strings.HasSuffix(low, "in"):
		s = strings.TrimSpace(s[:len(s)-2])
		mult = 96.0
	case strings.HasSuffix(low, "cm"):
		s = strings.TrimSpace(s[:len(s)-2])
		mult = 96.0 / 2.54
	case strings.HasSuffix(low, "mm"):
		s = strings.TrimSpace(s[:len(s)-2])
		mult = 96.0 / 25.4
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !isFinite64(v) {
		return 0, fmt.Errorf("%w: invalid SVG number %q", ErrInvalidInput, s)
	}
	out := v * mult
	if !isFinite64(out) {
		return 0, fmt.Errorf("%w: SVG number overflow %q", ErrInvalidInput, s)
	}
	return out, nil
}

// --- Transform parser ---

func parseSVGTransform(s string) (svgMat2D, error) {
	m := svgMatIdentity()
	sc := svgNumScanner{s: s}
	first := true
	for {
		sc.skipWSP()
		if sc.eof() {
			break
		}
		if !first {
			if sc.s[sc.i] == ',' {
				sc.i++
				sc.skipWSP()
				if sc.eof() {
					return svgMat2D{}, fmt.Errorf("%w: trailing comma in SVG transform %q", ErrInvalidInput, s)
				}
			}
		}
		first = false
		nameStart := sc.i
		for !sc.eof() && ((sc.s[sc.i] >= 'a' && sc.s[sc.i] <= 'z') || (sc.s[sc.i] >= 'A' && sc.s[sc.i] <= 'Z')) {
			sc.i++
		}
		name := sc.s[nameStart:sc.i]
		if name == "" {
			return svgMat2D{}, fmt.Errorf("%w: invalid SVG transform %q", ErrInvalidInput, s)
		}
		sc.skipWSP()
		if sc.eof() || sc.s[sc.i] != '(' {
			return svgMat2D{}, fmt.Errorf("%w: expected '(' after %q in transform", ErrInvalidInput, name)
		}
		sc.i++ // consume '('

		var args [6]float64
		nArgs := 0
		for {
			sc.skipWSP()
			if !sc.eof() && sc.s[sc.i] == ')' {
				sc.i++
				break
			}
			if nArgs > 0 {
				sc.skipOneCommaWSP()
				if sc.eof() || sc.s[sc.i] == ')' {
					return svgMat2D{}, fmt.Errorf("%w: malformed argument list in transform %q", ErrInvalidInput, name)
				}
			}
			if nArgs >= len(args) {
				return svgMat2D{}, fmt.Errorf("%w: too many arguments in transform %q", ErrInvalidInput, name)
			}
			v, err := sc.readNumber()
			if err != nil {
				return svgMat2D{}, fmt.Errorf("%w: invalid number in transform %q", ErrInvalidInput, name)
			}
			args[nArgs] = v
			nArgs++
		}

		var fn svgMat2D
		switch name {
		case "translate":
			if nArgs != 1 && nArgs != 2 {
				return svgMat2D{}, fmt.Errorf("%w: translate expects 1 or 2 args, got %d", ErrInvalidInput, nArgs)
			}
			tx, ty := args[0], 0.0
			if nArgs == 2 {
				ty = args[1]
			}
			fn = svgMat2D{1, 0, 0, 1, tx, ty}
		case "scale":
			if nArgs != 1 && nArgs != 2 {
				return svgMat2D{}, fmt.Errorf("%w: scale expects 1 or 2 args, got %d", ErrInvalidInput, nArgs)
			}
			sx, sy := args[0], args[0]
			if nArgs == 2 {
				sy = args[1]
			}
			fn = svgMat2D{sx, 0, 0, sy, 0, 0}
		case "rotate":
			if nArgs != 1 && nArgs != 3 {
				return svgMat2D{}, fmt.Errorf("%w: rotate expects 1 or 3 args, got %d", ErrInvalidInput, nArgs)
			}
			rad := args[0] * math.Pi / 180
			c, sn := math.Cos(rad), math.Sin(rad)
			rot := svgMat2D{c, sn, -sn, c, 0, 0}
			if nArgs == 3 {
				cx, cy := args[1], args[2]
				fn = svgMat2D{1, 0, 0, 1, cx, cy}.mul(rot).mul(svgMat2D{1, 0, 0, 1, -cx, -cy})
			} else {
				fn = rot
			}
		case "skewX":
			if nArgs != 1 {
				return svgMat2D{}, fmt.Errorf("%w: skewX expects 1 arg, got %d", ErrInvalidInput, nArgs)
			}
			rad := args[0] * math.Pi / 180
			if math.Abs(math.Cos(rad)) < 1e-12 {
				return svgMat2D{}, fmt.Errorf("%w: singular skewX angle %v", ErrInvalidInput, args[0])
			}
			fn = svgMat2D{1, 0, math.Tan(rad), 1, 0, 0}
		case "skewY":
			if nArgs != 1 {
				return svgMat2D{}, fmt.Errorf("%w: skewY expects 1 arg, got %d", ErrInvalidInput, nArgs)
			}
			rad := args[0] * math.Pi / 180
			if math.Abs(math.Cos(rad)) < 1e-12 {
				return svgMat2D{}, fmt.Errorf("%w: singular skewY angle %v", ErrInvalidInput, args[0])
			}
			fn = svgMat2D{1, math.Tan(rad), 0, 1, 0, 0}
		case "matrix":
			if nArgs != 6 {
				return svgMat2D{}, fmt.Errorf("%w: matrix expects 6 args, got %d", ErrInvalidInput, nArgs)
			}
			fn = svgMat2D{args[0], args[1], args[2], args[3], args[4], args[5]}
		default:
			return svgMat2D{}, fmt.Errorf("%w: unknown SVG transform %q", ErrInvalidInput, name)
		}
		m = m.mul(fn)
		if !m.finite() {
			return svgMat2D{}, fmt.Errorf("%w: SVG transform overflow", ErrInvalidInput)
		}
	}
	return m, nil
}

// --- Number / flag scanner (W3C SVG path & points grammar) ---

type svgNumScanner struct {
	s string
	i int
}

func isSVGWSP(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f'
}

func (sc *svgNumScanner) eof() bool { return sc.i >= len(sc.s) }

func (sc *svgNumScanner) skipWSP() {
	for sc.i < len(sc.s) && isSVGWSP(sc.s[sc.i]) {
		sc.i++
	}
}

func (sc *svgNumScanner) skipOneCommaWSP() {
	sc.skipWSP()
	if sc.i < len(sc.s) && sc.s[sc.i] == ',' {
		sc.i++
		sc.skipWSP()
	}
}

// readNumber reads one SVG floating-point number strictly according to SVG
// grammar so packed tokens like "10-20", ".5.5", "1.2.3", and "1e-3-2e+2"
// split cleanly without intervening spaces. Leading whitespace is skipped,
// while an optional comma separator must be consumed by readSepNumber.
func (sc *svgNumScanner) readNumber() (float64, error) {
	sc.skipWSP()
	start := sc.i
	if sc.i < len(sc.s) && (sc.s[sc.i] == '+' || sc.s[sc.i] == '-') {
		sc.i++
	}
	hasDigits := false
	for sc.i < len(sc.s) && sc.s[sc.i] >= '0' && sc.s[sc.i] <= '9' {
		hasDigits = true
		sc.i++
	}
	if sc.i < len(sc.s) && sc.s[sc.i] == '.' {
		sc.i++
		for sc.i < len(sc.s) && sc.s[sc.i] >= '0' && sc.s[sc.i] <= '9' {
			hasDigits = true
			sc.i++
		}
	}
	if !hasDigits {
		return 0, fmt.Errorf("%w: expected number at byte %d", ErrInvalidInput, start)
	}
	if sc.i < len(sc.s) && (sc.s[sc.i] == 'e' || sc.s[sc.i] == 'E') {
		expPos := sc.i
		sc.i++
		if sc.i < len(sc.s) && (sc.s[sc.i] == '+' || sc.s[sc.i] == '-') {
			sc.i++
		}
		expDigits := false
		for sc.i < len(sc.s) && sc.s[sc.i] >= '0' && sc.s[sc.i] <= '9' {
			expDigits = true
			sc.i++
		}
		if !expDigits {
			// Not a valid exponent; roll back before 'e'/'E'.
			sc.i = expPos
		}
	}
	v, err := strconv.ParseFloat(sc.s[start:sc.i], 64)
	if err != nil || !isFinite64(v) {
		return 0, fmt.Errorf("%w: invalid number %q", ErrInvalidInput, sc.s[start:sc.i])
	}
	return v, nil
}

// readSepNumber consumes optional whitespace and at most one comma, then reads
// one SVG number.
func (sc *svgNumScanner) readSepNumber() (float64, error) {
	sc.skipOneCommaWSP()
	return sc.readNumber()
}

// readSepFlag consumes optional whitespace and at most one comma, then reads a
// single '0' or '1' SVG arc flag without requiring a trailing separator
// (e.g. "a10 10 0 0110 10").
func (sc *svgNumScanner) readSepFlag() (bool, error) {
	sc.skipOneCommaWSP()
	if sc.eof() {
		return false, fmt.Errorf("%w: unexpected end of SVG arc flags", ErrInvalidInput)
	}
	switch sc.s[sc.i] {
	case '0':
		sc.i++
		return false, nil
	case '1':
		sc.i++
		return true, nil
	default:
		return false, fmt.Errorf("%w: expected arc flag 0 or 1, got %q", ErrInvalidInput, sc.s[sc.i])
	}
}

// --- Shape element extractors ---

func extractSVGElementLoops(elem xml.StartElement, mat svgMat2D, tolSq16 float64, budget *int) ([][]v2, bool, error) {
	switch elem.Name.Local {
	case "path":
		d := svgAttr(elem.Attr, "d")
		if strings.TrimSpace(d) == "" {
			return nil, true, nil
		}
		loops, err := parsePathData(d, mat, tolSq16, budget)
		return loops, true, err
	case "rect":
		loops, err := extractSVGRect(elem.Attr, mat, tolSq16, budget)
		return loops, true, err
	case "circle":
		loops, err := extractSVGCircle(elem.Attr, mat, tolSq16, budget)
		return loops, true, err
	case "ellipse":
		loops, err := extractSVGEllipse(elem.Attr, mat, tolSq16, budget)
		return loops, true, err
	case "polygon", "polyline":
		loops, err := extractSVGPoly(elem.Attr, mat, budget)
		return loops, true, err
	case "line":
		// A <line> has zero interior area when filled; skip cleanly.
		return nil, false, nil
	default:
		return nil, false, nil
	}
}

func parseOptLength(attrs []xml.Attr, name string) (val float64, present bool, err error) {
	raw := svgAttr(attrs, name)
	if raw == "" {
		return 0, false, nil
	}
	v, err := parseSVGLength(raw)
	return v, true, err
}

func extractSVGRect(attrs []xml.Attr, mat svgMat2D, tolSq16 float64, budget *int) ([][]v2, error) {
	x, _, err := parseOptLength(attrs, "x")
	if err != nil {
		return nil, err
	}
	y, _, err := parseOptLength(attrs, "y")
	if err != nil {
		return nil, err
	}
	w, hasW, err := parseOptLength(attrs, "width")
	if err != nil {
		return nil, err
	}
	h, hasH, err := parseOptLength(attrs, "height")
	if err != nil {
		return nil, err
	}
	rx, hasRX, err := parseOptLength(attrs, "rx")
	if err != nil {
		return nil, err
	}
	ry, hasRY, err := parseOptLength(attrs, "ry")
	if err != nil {
		return nil, err
	}
	if (hasW && w < 0) || (hasH && h < 0) {
		return nil, fmt.Errorf("%w: SVG rect width (%v) and height (%v) must be non-negative", ErrInvalidInput, w, h)
	}
	if (hasRX && rx < 0) || (hasRY && ry < 0) {
		return nil, fmt.Errorf("%w: SVG rect rx (%v) and ry (%v) must be non-negative", ErrInvalidInput, rx, ry)
	}
	if !hasW || !hasH || w == 0 || h == 0 {
		return nil, nil
	}
	if hasRX && !hasRY {
		ry = rx
	} else if hasRY && !hasRX {
		rx = ry
	}
	rx = min(rx, w*0.5)
	ry = min(ry, h*0.5)

	pb := newSVGPathBuilder(mat, tolSq16, budget)
	if rx == 0 || ry == 0 {
		if err := pb.moveTo(v2{x, y}); err != nil {
			return nil, err
		}
		if err := pb.lineTo(v2{x + w, y}); err != nil {
			return nil, err
		}
		if err := pb.lineTo(v2{x + w, y + h}); err != nil {
			return nil, err
		}
		if err := pb.lineTo(v2{x, y + h}); err != nil {
			return nil, err
		}
		pb.closeSubpath()
		return pb.finish(), nil
	}

	// Rounded rectangle: 4 straight sides + 4 quarter-ellipse corners.
	if err := pb.moveTo(v2{x + rx, y}); err != nil {
		return nil, err
	}
	if x+w-rx > x+rx {
		if err := pb.lineTo(v2{x + w - rx, y}); err != nil {
			return nil, err
		}
	}
	if err := pb.ellipseArc(v2{x + w - rx, y + ry}, rx, ry, 0, -math.Pi/2, math.Pi/2, v2{x + w, y + ry}); err != nil {
		return nil, err
	}
	if y+h-ry > y+ry {
		if err := pb.lineTo(v2{x + w, y + h - ry}); err != nil {
			return nil, err
		}
	}
	if err := pb.ellipseArc(v2{x + w - rx, y + h - ry}, rx, ry, 0, 0, math.Pi/2, v2{x + w - rx, y + h}); err != nil {
		return nil, err
	}
	if x+w-rx > x+rx {
		if err := pb.lineTo(v2{x + rx, y + h}); err != nil {
			return nil, err
		}
	}
	if err := pb.ellipseArc(v2{x + rx, y + h - ry}, rx, ry, 0, math.Pi/2, math.Pi/2, v2{x, y + h - ry}); err != nil {
		return nil, err
	}
	if y+h-ry > y+ry {
		if err := pb.lineTo(v2{x, y + ry}); err != nil {
			return nil, err
		}
	}
	if err := pb.ellipseArc(v2{x + rx, y + ry}, rx, ry, 0, math.Pi, math.Pi/2, v2{x + rx, y}); err != nil {
		return nil, err
	}
	pb.closeSubpath()
	return pb.finish(), nil
}

func extractSVGCircle(attrs []xml.Attr, mat svgMat2D, tolSq16 float64, budget *int) ([][]v2, error) {
	cx, _, err := parseOptLength(attrs, "cx")
	if err != nil {
		return nil, err
	}
	cy, _, err := parseOptLength(attrs, "cy")
	if err != nil {
		return nil, err
	}
	r, hasR, err := parseOptLength(attrs, "r")
	if err != nil {
		return nil, err
	}
	if hasR && r < 0 {
		return nil, fmt.Errorf("%w: SVG circle radius %v must be non-negative", ErrInvalidInput, r)
	}
	if !hasR || r == 0 {
		return nil, nil
	}
	return buildSVGEllipseLoop(cx, cy, r, r, mat, tolSq16, budget)
}

func extractSVGEllipse(attrs []xml.Attr, mat svgMat2D, tolSq16 float64, budget *int) ([][]v2, error) {
	cx, _, err := parseOptLength(attrs, "cx")
	if err != nil {
		return nil, err
	}
	cy, _, err := parseOptLength(attrs, "cy")
	if err != nil {
		return nil, err
	}
	rx, hasRX, err := parseOptLength(attrs, "rx")
	if err != nil {
		return nil, err
	}
	ry, hasRY, err := parseOptLength(attrs, "ry")
	if err != nil {
		return nil, err
	}
	if (hasRX && rx < 0) || (hasRY && ry < 0) {
		return nil, fmt.Errorf("%w: SVG ellipse radii (%v, %v) must be non-negative", ErrInvalidInput, rx, ry)
	}
	if !hasRX || !hasRY || rx == 0 || ry == 0 {
		return nil, nil
	}
	return buildSVGEllipseLoop(cx, cy, rx, ry, mat, tolSq16, budget)
}

func buildSVGEllipseLoop(cx, cy, rx, ry float64, mat svgMat2D, tolSq16 float64, budget *int) ([][]v2, error) {
	pb := newSVGPathBuilder(mat, tolSq16, budget)
	start := v2{cx + rx, cy}
	if err := pb.moveTo(start); err != nil {
		return nil, err
	}
	if err := pb.ellipseArc(v2{cx, cy}, rx, ry, 0, 0, 2*math.Pi, start); err != nil {
		return nil, err
	}
	pb.closeSubpath()
	return pb.finish(), nil
}

func extractSVGPoly(attrs []xml.Attr, mat svgMat2D, budget *int) ([][]v2, error) {
	raw := svgAttr(attrs, "points")
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	sc := svgNumScanner{s: raw}
	pb := newSVGPathBuilder(mat, 1, budget)
	first := true
	for {
		sc.skipWSP()
		if sc.eof() {
			break
		}
		if !first {
			sc.skipOneCommaWSP()
			if sc.eof() {
				return nil, fmt.Errorf("%w: trailing comma in SVG points %q", ErrInvalidInput, raw)
			}
		}
		x, err := sc.readNumber()
		if err != nil {
			return nil, fmt.Errorf("%w: invalid SVG points %q: %w", ErrInvalidInput, raw, err)
		}
		y, err := sc.readSepNumber()
		if err != nil {
			return nil, fmt.Errorf("%w: odd coordinate count in SVG points %q", ErrInvalidInput, raw)
		}
		if first {
			if err := pb.moveTo(v2{x, y}); err != nil {
				return nil, err
			}
			first = false
		} else {
			if err := pb.lineTo(v2{x, y}); err != nil {
				return nil, err
			}
		}
	}
	pb.closeSubpath()
	return pb.finish(), nil
}

// --- Path builder and adaptive cubic Bézier flattener ---

type svgPathBuilder struct {
	mat     svgMat2D
	tolSq16 float64
	budget  *int
	loops   [][]v2
	cur     []v2
}

func newSVGPathBuilder(mat svgMat2D, tolSq16 float64, budget *int) *svgPathBuilder {
	return &svgPathBuilder{mat: mat, tolSq16: tolSq16, budget: budget}
}

func (pb *svgPathBuilder) addWorldPoint(p v2) error {
	if !p.finite() || math.Abs(p.x) > maxSVGCoord || math.Abs(p.y) > maxSVGCoord {
		return fmt.Errorf("%w: SVG coordinate (%v, %v) is non-finite or out of range", ErrInvalidInput, p.x, p.y)
	}
	if n := len(pb.cur); n > 0 {
		dx, dy := p.x-pb.cur[n-1].x, p.y-pb.cur[n-1].y
		if dx*dx+dy*dy <= 1e-18 {
			return nil
		}
	}
	if *pb.budget <= 0 {
		return fmt.Errorf("%w: SVG flattens to more than %d outline points", ErrComplexityLimit, maxSVGTotalPoints)
	}
	*pb.budget--
	pb.cur = append(pb.cur, p)
	return nil
}

func (pb *svgPathBuilder) flushSubpath() {
	if len(pb.cur) == 0 {
		return
	}
	cleaned := cleanLoop64(pb.cur)
	if len(cleaned) >= 3 && math.Abs(contourArea(cleaned)) > 1e-12 {
		pb.loops = append(pb.loops, cleaned)
	}
	pb.cur = nil
}

func (pb *svgPathBuilder) moveTo(p v2) error {
	pb.flushSubpath()
	if len(pb.loops) >= maxSVGSubpaths {
		return fmt.Errorf("%w: SVG path exceeds %d subpaths", ErrComplexityLimit, maxSVGSubpaths)
	}
	return pb.addWorldPoint(pb.mat.apply(p))
}

func (pb *svgPathBuilder) lineTo(p v2) error {
	return pb.addWorldPoint(pb.mat.apply(p))
}

func (pb *svgPathBuilder) cubicTo(p0, p1, p2, p3 v2) error {
	// Transform control points into output space: affine transforms preserve
	// cubic Bézier curves exactly, so adaptive flatness operates directly in
	// output units against CurveTolerance.
	w0 := pb.mat.apply(p0)
	w1 := pb.mat.apply(p1)
	w2 := pb.mat.apply(p2)
	w3 := pb.mat.apply(p3)
	if !w0.finite() || !w1.finite() || !w2.finite() || !w3.finite() ||
		math.Abs(w0.x) > maxSVGCoord || math.Abs(w0.y) > maxSVGCoord ||
		math.Abs(w1.x) > maxSVGCoord || math.Abs(w1.y) > maxSVGCoord ||
		math.Abs(w2.x) > maxSVGCoord || math.Abs(w2.y) > maxSVGCoord ||
		math.Abs(w3.x) > maxSVGCoord || math.Abs(w3.y) > maxSVGCoord {
		return fmt.Errorf("%w: SVG cubic control point is non-finite or out of range", ErrInvalidInput)
	}
	return pb.flattenCubic(w0, w1, w2, w3, 0)
}

func (pb *svgPathBuilder) quadTo(p0, p1, p2 v2) error {
	// Exact degree elevation from quadratic to cubic Bézier.
	c1 := v2{p0.x + (2.0/3.0)*(p1.x-p0.x), p0.y + (2.0/3.0)*(p1.y-p0.y)}
	c2 := v2{p2.x + (2.0/3.0)*(p1.x-p2.x), p2.y + (2.0/3.0)*(p1.y-p2.y)}
	return pb.cubicTo(p0, c1, c2, p2)
}

func (pb *svgPathBuilder) flattenCubic(p0, p1, p2, p3 v2, depth int) error {
	// Exact Hain/Wang cubic deviation bound:
	// max_{t in [0,1]} ||B(t) - L(t)||^2 <= (1/16) * max(||u1||^2, ||u2||^2),
	// where u1 = 3*p1 - 2*p0 - p3 and u2 = 3*p2 - p0 - 2*p3.
	u1x := 3*p1.x - 2*p0.x - p3.x
	u1y := 3*p1.y - 2*p0.y - p3.y
	u2x := 3*p2.x - p0.x - 2*p3.x
	u2y := 3*p2.y - p0.y - 2*p3.y
	errSq := max(u1x*u1x+u1y*u1y, u2x*u2x+u2y*u2y)
	if depth >= maxBezierSubdivDepth || errSq <= pb.tolSq16 {
		return pb.addWorldPoint(p3)
	}
	p01 := v2{(p0.x + p1.x) * 0.5, (p0.y + p1.y) * 0.5}
	p12 := v2{(p1.x + p2.x) * 0.5, (p1.y + p2.y) * 0.5}
	p23 := v2{(p2.x + p3.x) * 0.5, (p2.y + p3.y) * 0.5}
	p012 := v2{(p01.x + p12.x) * 0.5, (p01.y + p12.y) * 0.5}
	p123 := v2{(p12.x + p23.x) * 0.5, (p12.y + p23.y) * 0.5}
	mid := v2{(p012.x + p123.x) * 0.5, (p012.y + p123.y) * 0.5}
	if err := pb.flattenCubic(p0, p01, p012, mid, depth+1); err != nil {
		return err
	}
	return pb.flattenCubic(mid, p123, p23, p3, depth+1)
}

// ellipseArc approximates an elliptical arc in local SVG space by cubic Bézier
// segments of at most 45 degrees each (<= 0.0004% radial error), then feeds
// each cubic through cubicTo so arbitrary 2D affine transforms apply exactly.
func (pb *svgPathBuilder) ellipseArc(center v2, rx, ry, phi, theta1, dTheta float64, endPt v2) error {
	if math.Abs(dTheta) <= 1e-12 {
		return pb.lineTo(endPt)
	}
	nSegs := max(1, int(math.Ceil(math.Abs(dTheta)/(math.Pi/4))))
	delta := dTheta / float64(nSegs)
	k := (4.0 / 3.0) * math.Tan(delta*0.25)
	cosPhi, sinPhi := math.Cos(phi), math.Sin(phi)

	mapPt := func(u, v float64) v2 {
		return v2{
			x: center.x + cosPhi*(rx*u) - sinPhi*(ry*v),
			y: center.y + sinPhi*(rx*u) + cosPhi*(ry*v),
		}
	}

	t0 := theta1
	cos0, sin0 := math.Cos(t0), math.Sin(t0)
	p0 := mapPt(cos0, sin0)
	for i := range nSegs {
		t1 := theta1 + delta*float64(i+1)
		cos1, sin1 := math.Cos(t1), math.Sin(t1)
		p1 := mapPt(cos0-k*sin0, sin0+k*cos0)
		p2 := mapPt(cos1+k*sin1, sin1-k*cos1)
		var p3 v2
		if i == nSegs-1 {
			p3 = endPt
		} else {
			p3 = mapPt(cos1, sin1)
		}
		if err := pb.cubicTo(p0, p1, p2, p3); err != nil {
			return err
		}
		cos0, sin0 = cos1, sin1
		p0 = p3
	}
	return nil
}

// arcTo implements W3C SVG 1.1 Appendix F.6.5 and F.6.6 endpoint-to-center arc
// parameterization in dimensionless normalized coordinates so both tiny-scale
// arcs and huge-radius flat arcs remain free of underflow and overflow.
func (pb *svgPathBuilder) arcTo(p1, p2 v2, rx, ry, xAxisRotDeg float64, largeArc, sweep bool) error {
	if p1 == p2 {
		return nil
	}
	rx = math.Abs(rx)
	ry = math.Abs(ry)
	if rx == 0 || ry == 0 {
		// Per SVG F.6.2, zero radius draws a straight line segment.
		return pb.lineTo(p2)
	}
	phi := xAxisRotDeg * math.Pi / 180
	cosPhi, sinPhi := math.Cos(phi), math.Sin(phi)

	dx2 := (p1.x - p2.x) * 0.5
	dy2 := (p1.y - p2.y) * 0.5
	x1p := cosPhi*dx2 + sinPhi*dy2
	y1p := -sinPhi*dx2 + cosPhi*dy2

	// F.6.6.2–F.6.6.3 in normalized coordinates (u1, v1) = (x1p/rx, y1p/ry).
	u1 := x1p / rx
	v1 := y1p / ry
	lambda := u1*u1 + v1*v1
	if !isFinite64(lambda) || lambda <= 1e-30 {
		// Radii vastly larger than endpoint distance (flat chord) or underflow.
		return pb.lineTo(p2)
	}
	if lambda > 1 {
		s := math.Sqrt(lambda)
		rx *= s
		ry *= s
		u1 /= s
		v1 /= s
		lambda = 1
	}

	// F.6.5.2: center in rotated frame using dimensionless coef = sqrt((1-lambda)/lambda).
	coef := 0.0
	if lambda < 1 {
		coef = math.Sqrt((1 - lambda) / lambda)
	}
	if largeArc == sweep {
		coef = -coef
	}
	cxp := coef * rx * v1
	cyp := -coef * ry * u1

	// F.6.5.3: center in SVG user space.
	mx := (p1.x + p2.x) * 0.5
	my := (p1.y + p2.y) * 0.5
	center := v2{
		x: cosPhi*cxp - sinPhi*cyp + mx,
		y: sinPhi*cxp + cosPhi*cyp + my,
	}
	if !center.finite() || !isFinite64(rx) || !isFinite64(ry) {
		return pb.lineTo(p2)
	}

	// F.6.5.4–F.6.5.6: start angle and sweep delta via dimensionless vectors.
	ux := u1 - coef*v1
	uy := v1 + coef*u1
	vx := -u1 - coef*v1
	vy := -v1 + coef*u1
	theta1 := math.Atan2(uy, ux)
	dTheta := math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
	if !sweep && dTheta > 0 {
		dTheta -= 2 * math.Pi
	} else if sweep && dTheta < 0 {
		dTheta += 2 * math.Pi
	}
	return pb.ellipseArc(center, rx, ry, phi, theta1, dTheta, p2)
}

func (pb *svgPathBuilder) closeSubpath() {
	pb.flushSubpath()
}

func (pb *svgPathBuilder) finish() [][]v2 {
	pb.flushSubpath()
	return pb.loops
}

// --- Full SVG path "d" parser ---

func parsePathData(d string, mat svgMat2D, tolSq16 float64, budget *int) ([][]v2, error) {
	sc := svgNumScanner{s: d}
	pb := newSVGPathBuilder(mat, tolSq16, budget)

	var (
		cur        v2
		subStart   v2
		lastCubic  v2
		lastQuad   v2
		hasCubic   bool
		hasQuad    bool
		hasStarted bool
		inSubpath  bool
		cmdCount   int
		cmd        byte
	)

	ensureSubpath := func() error {
		if !inSubpath {
			if err := pb.moveTo(cur); err != nil {
				return err
			}
			subStart = cur
			inSubpath = true
		}
		return nil
	}

	for {
		sc.skipWSP()
		if sc.eof() {
			break
		}
		hadComma := false
		if sc.s[sc.i] == ',' {
			hadComma = true
			sc.i++
			sc.skipWSP()
			if sc.eof() {
				return nil, fmt.Errorf("%w: trailing comma in SVG path", ErrInvalidInput)
			}
		}
		c := sc.s[sc.i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if isLetter {
			if hadComma {
				return nil, fmt.Errorf("%w: unexpected comma before command %q in SVG path", ErrInvalidInput, c)
			}
			cmd = c
			sc.i++
			if !hasStarted && cmd != 'M' && cmd != 'm' {
				return nil, fmt.Errorf("%w: SVG path must start with M/m, got %q", ErrInvalidInput, cmd)
			}
		} else {
			if !hasStarted || cmd == 0 || cmd == 'Z' || cmd == 'z' {
				return nil, fmt.Errorf("%w: unexpected token %q in SVG path", ErrInvalidInput, c)
			}
			// Implicit repetition: M -> L, m -> l; all others repeat themselves.
			switch cmd {
			case 'M':
				cmd = 'L'
			case 'm':
				cmd = 'l'
			}
		}

		cmdCount++
		if cmdCount > maxSVGPathCommands {
			return nil, fmt.Errorf("%w: SVG path exceeds %d commands", ErrComplexityLimit, maxSVGPathCommands)
		}

		switch cmd {
		case 'M', 'm':
			x, err := sc.readNumber()
			if err != nil {
				return nil, err
			}
			y, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			// Per SVG spec, a relative 'm' at the very start of the path is
			// interpreted as absolute coordinates; subsequent implicit pairs are
			// relative 'l'.
			if cmd == 'm' && hasStarted {
				cur = v2{cur.x + x, cur.y + y}
			} else {
				cur = v2{x, y}
			}
			hasStarted = true
			inSubpath = true
			subStart = cur
			hasCubic, hasQuad = false, false
			if err := pb.moveTo(cur); err != nil {
				return nil, err
			}

		case 'L', 'l':
			x, err := sc.readNumber()
			if err != nil {
				return nil, err
			}
			y, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			if err := ensureSubpath(); err != nil {
				return nil, err
			}
			if cmd == 'l' {
				cur = v2{cur.x + x, cur.y + y}
			} else {
				cur = v2{x, y}
			}
			hasCubic, hasQuad = false, false
			if err := pb.lineTo(cur); err != nil {
				return nil, err
			}

		case 'H', 'h':
			x, err := sc.readNumber()
			if err != nil {
				return nil, err
			}
			if err := ensureSubpath(); err != nil {
				return nil, err
			}
			if cmd == 'h' {
				cur.x += x
			} else {
				cur.x = x
			}
			hasCubic, hasQuad = false, false
			if err := pb.lineTo(cur); err != nil {
				return nil, err
			}

		case 'V', 'v':
			y, err := sc.readNumber()
			if err != nil {
				return nil, err
			}
			if err := ensureSubpath(); err != nil {
				return nil, err
			}
			if cmd == 'v' {
				cur.y += y
			} else {
				cur.y = y
			}
			hasCubic, hasQuad = false, false
			if err := pb.lineTo(cur); err != nil {
				return nil, err
			}

		case 'C', 'c':
			x1, err := sc.readNumber()
			if err != nil {
				return nil, err
			}
			y1, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			x2, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			y2, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			x, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			y, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			if err := ensureSubpath(); err != nil {
				return nil, err
			}
			p0 := cur
			var p1, p2, p3 v2
			if cmd == 'c' {
				p1 = v2{p0.x + x1, p0.y + y1}
				p2 = v2{p0.x + x2, p0.y + y2}
				p3 = v2{p0.x + x, p0.y + y}
			} else {
				p1 = v2{x1, y1}
				p2 = v2{x2, y2}
				p3 = v2{x, y}
			}
			if err := pb.cubicTo(p0, p1, p2, p3); err != nil {
				return nil, err
			}
			cur = p3
			lastCubic = p2
			hasCubic = true
			hasQuad = false

		case 'S', 's':
			x2, err := sc.readNumber()
			if err != nil {
				return nil, err
			}
			y2, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			x, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			y, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			if err := ensureSubpath(); err != nil {
				return nil, err
			}
			p0 := cur
			p1 := p0
			if hasCubic {
				p1 = v2{2*p0.x - lastCubic.x, 2*p0.y - lastCubic.y}
			}
			var p2, p3 v2
			if cmd == 's' {
				p2 = v2{p0.x + x2, p0.y + y2}
				p3 = v2{p0.x + x, p0.y + y}
			} else {
				p2 = v2{x2, y2}
				p3 = v2{x, y}
			}
			if err := pb.cubicTo(p0, p1, p2, p3); err != nil {
				return nil, err
			}
			cur = p3
			lastCubic = p2
			hasCubic = true
			hasQuad = false

		case 'Q', 'q':
			x1, err := sc.readNumber()
			if err != nil {
				return nil, err
			}
			y1, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			x, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			y, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			if err := ensureSubpath(); err != nil {
				return nil, err
			}
			p0 := cur
			var p1, p2 v2
			if cmd == 'q' {
				p1 = v2{p0.x + x1, p0.y + y1}
				p2 = v2{p0.x + x, p0.y + y}
			} else {
				p1 = v2{x1, y1}
				p2 = v2{x, y}
			}
			if err := pb.quadTo(p0, p1, p2); err != nil {
				return nil, err
			}
			cur = p2
			lastQuad = p1
			hasQuad = true
			hasCubic = false

		case 'T', 't':
			x, err := sc.readNumber()
			if err != nil {
				return nil, err
			}
			y, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			if err := ensureSubpath(); err != nil {
				return nil, err
			}
			p0 := cur
			p1 := p0
			if hasQuad {
				p1 = v2{2*p0.x - lastQuad.x, 2*p0.y - lastQuad.y}
			}
			var p2 v2
			if cmd == 't' {
				p2 = v2{p0.x + x, p0.y + y}
			} else {
				p2 = v2{x, y}
			}
			if err := pb.quadTo(p0, p1, p2); err != nil {
				return nil, err
			}
			cur = p2
			lastQuad = p1
			hasQuad = true
			hasCubic = false

		case 'A', 'a':
			rx, err := sc.readNumber()
			if err != nil {
				return nil, err
			}
			ry, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			rot, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			largeArc, err := sc.readSepFlag()
			if err != nil {
				return nil, err
			}
			sweep, err := sc.readSepFlag()
			if err != nil {
				return nil, err
			}
			x, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			y, err := sc.readSepNumber()
			if err != nil {
				return nil, err
			}
			if err := ensureSubpath(); err != nil {
				return nil, err
			}
			p0 := cur
			var p1 v2
			if cmd == 'a' {
				p1 = v2{p0.x + x, p0.y + y}
			} else {
				p1 = v2{x, y}
			}
			if err := pb.arcTo(p0, p1, rx, ry, rot, largeArc, sweep); err != nil {
				return nil, err
			}
			cur = p1
			hasCubic, hasQuad = false, false

		case 'Z', 'z':
			pb.closeSubpath()
			cur = subStart
			inSubpath = false
			hasCubic, hasQuad = false, false

		default:
			return nil, fmt.Errorf("%w: unknown SVG path command %q", ErrInvalidInput, cmd)
		}
	}

	return pb.finish(), nil
}

// --- Contour cleanup & outer/hole nesting (nonzero and evenodd) ---

func cleanLoop64(in []v2) []v2 {
	out := make([]v2, 0, len(in))
	for _, p := range in {
		if len(out) > 0 {
			dx, dy := p.x-out[len(out)-1].x, p.y-out[len(out)-1].y
			if dx*dx+dy*dy <= 1e-12 {
				continue
			}
		}
		out = append(out, p)
	}
	for len(out) >= 2 {
		dx, dy := out[0].x-out[len(out)-1].x, out[0].y-out[len(out)-1].y
		if dx*dx+dy*dy <= 1e-12 {
			out = out[:len(out)-1]
		} else {
			break
		}
	}
	return out
}

func cleanLoopVec2(in []v2, wantCCW bool) []math3d.Vec2 {
	out := make([]math3d.Vec2, 0, len(in))
	for _, p := range in {
		q := p.to32()
		if !isFinite32(q.X) || !isFinite32(q.Y) {
			return nil
		}
		if len(out) > 0 {
			dx := float64(q.X) - float64(out[len(out)-1].X)
			dy := float64(q.Y) - float64(out[len(out)-1].Y)
			if dx*dx+dy*dy <= 1e-12 {
				continue
			}
		}
		out = append(out, q)
	}
	for len(out) >= 2 {
		dx := float64(out[0].X) - float64(out[len(out)-1].X)
		dy := float64(out[0].Y) - float64(out[len(out)-1].Y)
		if dx*dx+dy*dy <= 1e-12 {
			out = out[:len(out)-1]
		} else {
			break
		}
	}
	if len(out) < 3 {
		return nil
	}
	var area2 float64
	for i := range out {
		j := (i + 1) % len(out)
		area2 += float64(out[i].X)*float64(out[j].Y) - float64(out[j].X)*float64(out[i].Y)
	}
	if !isFinite64(area2) || math.Abs(area2) <= 1e-10 {
		return nil
	}
	if (wantCCW && area2 < 0) || (!wantCCW && area2 > 0) {
		slices.Reverse(out)
	}
	return out
}

type svgLoopInfo struct {
	pts      []v2
	area     float64
	absArea  float64
	sign     int // +1 CCW, -1 CW
	minX     float64
	minY     float64
	maxX     float64
	maxY     float64
	parent   int
	depth    int
	windOut  int
	windIn   int
	role     uint8 // 0 ignore, 1 outer, 2 hole
	outerIdx int   // for role==2, index of owning role==1 loop
}

const (
	svgLoopIgnore uint8 = iota
	svgLoopOuter
	svgLoopHole
)

func classifySVGContours(rawLoops [][]v2, fillRule SVGFillRule) []SVGContour {
	if len(rawLoops) == 0 {
		return nil
	}
	loops := make([]svgLoopInfo, 0, len(rawLoops))
	for _, pts := range rawLoops {
		if len(pts) < 3 {
			continue
		}
		area := contourArea(pts)
		if !isFinite64(area) || math.Abs(area) <= 1e-10 {
			continue
		}
		minX, maxX := pts[0].x, pts[0].x
		minY, maxY := pts[0].y, pts[0].y
		for _, p := range pts[1:] {
			minX, maxX = min(minX, p.x), max(maxX, p.x)
			minY, maxY = min(minY, p.y), max(maxY, p.y)
		}
		sign := 1
		if area < 0 {
			sign = -1
		}
		loops = append(loops, svgLoopInfo{
			pts:      pts,
			area:     area,
			absArea:  math.Abs(area),
			sign:     sign,
			minX:     minX,
			minY:     minY,
			maxX:     maxX,
			maxY:     maxY,
			parent:   -1,
			outerIdx: -1,
		})
	}
	if len(loops) == 0 {
		return nil
	}

	// Build immediate-parent containment forest.
	for i := range loops {
		best := -1
		for j := range loops {
			if i == j || loops[j].absArea <= loops[i].absArea {
				continue
			}
			if loops[i].minX < loops[j].minX-1e-9 || loops[i].maxX > loops[j].maxX+1e-9 ||
				loops[i].minY < loops[j].minY-1e-9 || loops[i].maxY > loops[j].maxY+1e-9 {
				continue
			}
			if !svgLoopInside(loops[i].pts, loops[j].pts) {
				continue
			}
			if best < 0 || loops[j].absArea < loops[best].absArea {
				best = j
			}
		}
		loops[i].parent = best
	}

	// Compute nesting depth and cumulative ancestor winding number for every loop.
	for i := range loops {
		d := 0
		w := 0
		for p := loops[i].parent; p >= 0; p = loops[p].parent {
			d++
			w += loops[p].sign
		}
		loops[i].depth = d
		loops[i].windOut = w
		loops[i].windIn = w + loops[i].sign
	}

	// Classify each loop according to fillRule.
	for i := range loops {
		switch fillRule {
		case SVGFillEvenOdd:
			if loops[i].depth%2 == 0 {
				loops[i].role = svgLoopOuter
			} else {
				loops[i].role = svgLoopHole
			}
		default: // SVGFillNonZero
			filledOut := loops[i].windOut != 0
			filledIn := loops[i].windIn != 0
			switch {
			case !filledOut && filledIn:
				loops[i].role = svgLoopOuter
			case filledOut && !filledIn:
				loops[i].role = svgLoopHole
			default:
				// Solid-inside-solid boundary (e.g. same-winding nested loop under nonzero):
				// does not carve a hole.
				loops[i].role = svgLoopIgnore
			}
		}
	}

	// Attach every hole to its nearest outer ancestor (skipping any ignored
	// redundant solid-inside-solid loops under nonzero).
	for i := range loops {
		if loops[i].role != svgLoopHole {
			continue
		}
		for p := loops[i].parent; p >= 0; p = loops[p].parent {
			if loops[p].role == svgLoopOuter {
				loops[i].outerIdx = p
				break
			}
		}
	}

	// Emit contours in deterministic subpath order with canonical CCW outer and CW holes.
	contours := make([]SVGContour, 0, len(loops))
	for i := range loops {
		if loops[i].role != svgLoopOuter {
			continue
		}
		outer := cleanLoopVec2(loops[i].pts, true)
		if len(outer) < 3 {
			continue
		}
		var holes [][]math3d.Vec2
		for j := range loops {
			if loops[j].role == svgLoopHole && loops[j].outerIdx == i {
				if h := cleanLoopVec2(loops[j].pts, false); len(h) >= 3 {
					holes = append(holes, h)
				}
			}
		}
		contours = append(contours, SVGContour{
			Outer: outer,
			Holes: holes,
		})
	}
	return contours
}

func svgLoopInside(inner, outer []v2) bool {
	// Pick the first vertex of inner not lying on outer's boundary so touching
	// vertices do not skew ray casting; fall back to edge midpoints if needed.
	for _, p := range inner {
		if !pointOnContourBoundary(p, outer, 1e-9) {
			return pointInContour(p, outer)
		}
	}
	for i := range inner {
		a, b := inner[i], inner[(i+1)%len(inner)]
		mid := v2{(a.x + b.x) * 0.5, (a.y + b.y) * 0.5}
		if !pointOnContourBoundary(mid, outer, 1e-9) {
			return pointInContour(mid, outer)
		}
	}
	return pointInContour(inner[0], outer)
}

func pointOnContourBoundary(p v2, ring []v2, eps float64) bool {
	epsSq := eps * eps
	for i := range ring {
		a, b := ring[i], ring[(i+1)%len(ring)]
		abx, aby := b.x-a.x, b.y-a.y
		apx, apy := p.x-a.x, p.y-a.y
		lenSq := abx*abx + aby*aby
		var dx, dy float64
		if lenSq <= 1e-24 {
			dx, dy = apx, apy
		} else {
			t := max(0, min(1, (apx*abx+apy*aby)/lenSq))
			dx = p.x - (a.x + t*abx)
			dy = p.y - (a.y + t*aby)
		}
		if dx*dx+dy*dy <= epsSq {
			return true
		}
	}
	return false
}

// --- CSS / SVG color parser ---

func parseSVGColor(raw string, currentColor math3d.Vec4) (rgba math3d.Vec4, isNone bool, ok bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return math3d.Vec4{}, false, false
	}
	if s == "none" || s == "transparent" {
		return math3d.Vec4{}, true, true
	}
	if s == "currentcolor" {
		return currentColor, false, true
	}
	if strings.HasPrefix(s, "url(") {
		end := strings.IndexByte(s, ')')
		if end < 0 {
			return math3d.Vec4{}, false, false
		}
		fallback := strings.TrimSpace(s[end+1:])
		if fallback != "" {
			if strings.HasPrefix(fallback, "url(") {
				return math3d.Vec4{}, false, false
			}
			return parseSVGColor(fallback, currentColor)
		}
		// Keep geometry of gradient/pattern-filled shapes with default opaque black.
		return math3d.Vec4{X: 0, Y: 0, Z: 0, W: 1}, false, true
	}
	if strings.HasPrefix(s, "#") {
		return parseHexColor(s[1:])
	}
	if strings.HasPrefix(s, "rgb(") && strings.HasSuffix(s, ")") {
		return parseRGBFunc(s[4 : len(s)-1])
	}
	if strings.HasPrefix(s, "rgba(") && strings.HasSuffix(s, ")") {
		return parseRGBFunc(s[5 : len(s)-1])
	}
	if strings.HasPrefix(s, "hsl(") && strings.HasSuffix(s, ")") {
		return parseHSLFunc(s[4 : len(s)-1])
	}
	if strings.HasPrefix(s, "hsla(") && strings.HasSuffix(s, ")") {
		return parseHSLFunc(s[5 : len(s)-1])
	}
	if rgb, found := svgNamedColors[s]; found {
		return math3d.Vec4{
			X: float32((rgb>>16)&0xff) / 255,
			Y: float32((rgb>>8)&0xff) / 255,
			Z: float32(rgb&0xff) / 255,
			W: 1,
		}, false, true
	}
	return math3d.Vec4{}, false, false
}

func hexNibble(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	default:
		return 0, false
	}
}

func hexByte(hi, lo byte) (byte, bool) {
	a, ok1 := hexNibble(hi)
	b, ok2 := hexNibble(lo)
	if !ok1 || !ok2 {
		return 0, false
	}
	return (a << 4) | b, true
}

func parseHexColor(hex string) (math3d.Vec4, bool, bool) {
	switch len(hex) {
	case 3:
		r, ok1 := hexNibble(hex[0])
		g, ok2 := hexNibble(hex[1])
		b, ok3 := hexNibble(hex[2])
		if !ok1 || !ok2 || !ok3 {
			return math3d.Vec4{}, false, false
		}
		return math3d.Vec4{X: float32(r*17) / 255, Y: float32(g*17) / 255, Z: float32(b*17) / 255, W: 1}, false, true
	case 4:
		r, ok1 := hexNibble(hex[0])
		g, ok2 := hexNibble(hex[1])
		b, ok3 := hexNibble(hex[2])
		a, ok4 := hexNibble(hex[3])
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return math3d.Vec4{}, false, false
		}
		return math3d.Vec4{X: float32(r*17) / 255, Y: float32(g*17) / 255, Z: float32(b*17) / 255, W: float32(a*17) / 255}, false, true
	case 6:
		r, ok1 := hexByte(hex[0], hex[1])
		g, ok2 := hexByte(hex[2], hex[3])
		b, ok3 := hexByte(hex[4], hex[5])
		if !ok1 || !ok2 || !ok3 {
			return math3d.Vec4{}, false, false
		}
		return math3d.Vec4{X: float32(r) / 255, Y: float32(g) / 255, Z: float32(b) / 255, W: 1}, false, true
	case 8:
		r, ok1 := hexByte(hex[0], hex[1])
		g, ok2 := hexByte(hex[2], hex[3])
		b, ok3 := hexByte(hex[4], hex[5])
		a, ok4 := hexByte(hex[6], hex[7])
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return math3d.Vec4{}, false, false
		}
		return math3d.Vec4{X: float32(r) / 255, Y: float32(g) / 255, Z: float32(b) / 255, W: float32(a) / 255}, false, true
	default:
		return math3d.Vec4{}, false, false
	}
}

func splitCSSColorArgs(inner string) ([]string, string, bool) {
	inner = strings.TrimSpace(inner)
	if inner == "" {
		return nil, "", false
	}
	if strings.Contains(inner, ",") {
		parts := strings.Split(inner, ",")
		out := make([]string, len(parts))
		for i, p := range parts {
			out[i] = strings.TrimSpace(p)
			if out[i] == "" {
				return nil, "", false
			}
		}
		if len(out) == 3 {
			return out, "", true
		}
		if len(out) == 4 {
			return out[:3], out[3], true
		}
		return nil, "", false
	}
	// CSS Color 4 space-separated syntax: "r g b" or "r g b / a".
	rgbPart, alphaPart, hasSlash := strings.Cut(inner, "/")
	fields := strings.Fields(rgbPart)
	if len(fields) != 3 {
		return nil, "", false
	}
	if hasSlash {
		alphaPart = strings.TrimSpace(alphaPart)
		if alphaPart == "" {
			return nil, "", false
		}
		return fields, alphaPart, true
	}
	return fields, "", true
}

func parseRGBChannel(s string) (float32, bool) {
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSpace(s[:len(s)-1]), 64)
		if err != nil || !isFinite64(v) {
			return 0, false
		}
		return float32(clampUnit(v / 100)), true
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !isFinite64(v) {
		return 0, false
	}
	return float32(clampUnit(v / 255)), true
}

func parseRGBFunc(inner string) (math3d.Vec4, bool, bool) {
	ch, alphaStr, ok := splitCSSColorArgs(inner)
	if !ok {
		return math3d.Vec4{}, false, false
	}
	r, ok1 := parseRGBChannel(ch[0])
	g, ok2 := parseRGBChannel(ch[1])
	b, ok3 := parseRGBChannel(ch[2])
	if !ok1 || !ok2 || !ok3 {
		return math3d.Vec4{}, false, false
	}
	a := float32(1)
	if alphaStr != "" {
		af, err := parseSVGOpacity(alphaStr)
		if err != nil {
			return math3d.Vec4{}, false, false
		}
		a = float32(af)
	}
	return math3d.Vec4{X: r, Y: g, Z: b, W: a}, false, true
}

func parseHSLFunc(inner string) (math3d.Vec4, bool, bool) {
	ch, alphaStr, ok := splitCSSColorArgs(inner)
	if !ok {
		return math3d.Vec4{}, false, false
	}
	hStr := strings.TrimSuffix(ch[0], "deg")
	h, err := strconv.ParseFloat(strings.TrimSpace(hStr), 64)
	if err != nil || !isFinite64(h) {
		return math3d.Vec4{}, false, false
	}
	if !strings.HasSuffix(ch[1], "%") || !strings.HasSuffix(ch[2], "%") {
		return math3d.Vec4{}, false, false
	}
	sVal, err1 := strconv.ParseFloat(strings.TrimSpace(ch[1][:len(ch[1])-1]), 64)
	lVal, err2 := strconv.ParseFloat(strings.TrimSpace(ch[2][:len(ch[2])-1]), 64)
	if err1 != nil || err2 != nil || !isFinite64(sVal) || !isFinite64(lVal) {
		return math3d.Vec4{}, false, false
	}
	h = math.Mod(math.Mod(h, 360)+360, 360) / 360
	sat := clampUnit(sVal / 100)
	lit := clampUnit(lVal / 100)

	var r, g, b float64
	if sat == 0 {
		r, g, b = lit, lit, lit
	} else {
		var q float64
		if lit < 0.5 {
			q = lit * (1 + sat)
		} else {
			q = lit + sat - lit*sat
		}
		p := 2*lit - q
		hue2rgb := func(t float64) float64 {
			if t < 0 {
				t++
			}
			if t > 1 {
				t--
			}
			switch {
			case t < 1.0/6.0:
				return p + (q-p)*6*t
			case t < 0.5:
				return q
			case t < 2.0/3.0:
				return p + (q-p)*(2.0/3.0-t)*6
			default:
				return p
			}
		}
		r = hue2rgb(h + 1.0/3.0)
		g = hue2rgb(h)
		b = hue2rgb(h - 1.0/3.0)
	}
	a := float32(1)
	if alphaStr != "" {
		af, err := parseSVGOpacity(alphaStr)
		if err != nil {
			return math3d.Vec4{}, false, false
		}
		a = float32(af)
	}
	return math3d.Vec4{X: float32(r), Y: float32(g), Z: float32(b), W: a}, false, true
}

// Standard SVG 1.1 / CSS Color Level 4 named colors.
var svgNamedColors = map[string]uint32{
	"aliceblue":            0xf0f8ff,
	"antiquewhite":         0xfaebd7,
	"aqua":                 0x00ffff,
	"aquamarine":           0x7fffd4,
	"azure":                0xf0ffff,
	"beige":                0xf5f5dc,
	"bisque":               0xffe4c4,
	"black":                0x000000,
	"blanchedalmond":       0xffebcd,
	"blue":                 0x0000ff,
	"blueviolet":           0x8a2be2,
	"brown":                0xa52a2a,
	"burlywood":            0xdeb887,
	"cadetblue":            0x5f9ea0,
	"chartreuse":           0x7fff00,
	"chocolate":            0xd2691e,
	"coral":                0xff7f50,
	"cornflowerblue":       0x6495ed,
	"cornsilk":             0xfff8dc,
	"crimson":              0xdc143c,
	"cyan":                 0x00ffff,
	"darkblue":             0x00008b,
	"darkcyan":             0x008b8b,
	"darkgoldenrod":        0xb8860b,
	"darkgray":             0xa9a9a9,
	"darkgreen":            0x006400,
	"darkgrey":             0xa9a9a9,
	"darkkhaki":            0xbdb76b,
	"darkmagenta":          0x8b008b,
	"darkolivegreen":       0x556b2f,
	"darkorange":           0xff8c00,
	"darkorchid":           0x9932cc,
	"darkred":              0x8b0000,
	"darksalmon":           0xe9967a,
	"darkseagreen":         0x8fbc8f,
	"darkslateblue":        0x483d8b,
	"darkslategray":        0x2f4f4f,
	"darkslategrey":        0x2f4f4f,
	"darkturquoise":        0x00ced1,
	"darkviolet":           0x9400d3,
	"deeppink":             0xff1493,
	"deepskyblue":          0x00bfff,
	"dimgray":              0x696969,
	"dimgrey":              0x696969,
	"dodgerblue":           0x1e90ff,
	"firebrick":            0xb22222,
	"floralwhite":          0xfffaf0,
	"forestgreen":          0x228b22,
	"fuchsia":              0xff00ff,
	"gainsboro":            0xdcdcdc,
	"ghostwhite":           0xf8f8ff,
	"gold":                 0xffd700,
	"goldenrod":            0xdaa520,
	"gray":                 0x808080,
	"green":                0x008000,
	"greenyellow":          0xadff2f,
	"grey":                 0x808080,
	"honeydew":             0xf0fff0,
	"hotpink":              0xff69b4,
	"indianred":            0xcd5c5c,
	"indigo":               0x4b0082,
	"ivory":                0xfffff0,
	"khaki":                0xf0e68c,
	"lavender":             0xe6e6fa,
	"lavenderblush":        0xfff0f5,
	"lawngreen":            0x7cfc00,
	"lemonchiffon":         0xfffacd,
	"lightblue":            0xadd8e6,
	"lightcoral":           0xf08080,
	"lightcyan":            0xe0ffff,
	"lightgoldenrodyellow": 0xfafad2,
	"lightgray":            0xd3d3d3,
	"lightgreen":           0x90ee90,
	"lightgrey":            0xd3d3d3,
	"lightpink":            0xffb6c1,
	"lightsalmon":          0xffa07a,
	"lightseagreen":        0x20b2aa,
	"lightskyblue":         0x87cefa,
	"lightslategray":       0x778899,
	"lightslategrey":       0x778899,
	"lightsteelblue":       0xb0c4de,
	"lightyellow":          0xffffe0,
	"lime":                 0x00ff00,
	"limegreen":            0x32cd32,
	"linen":                0xfaf0e6,
	"magenta":              0xff00ff,
	"maroon":               0x800000,
	"mediumaquamarine":     0x66cdaa,
	"mediumblue":           0x0000cd,
	"mediumorchid":         0xba55d3,
	"mediumpurple":         0x9370db,
	"mediumseagreen":       0x3cb371,
	"mediumslateblue":      0x7b68ee,
	"mediumspringgreen":    0x00fa9a,
	"mediumturquoise":      0x48d1cc,
	"mediumvioletred":      0xc71585,
	"midnightblue":         0x191970,
	"mintcream":            0xf5fffa,
	"mistyrose":            0xffe4e1,
	"moccasin":             0xffe4b5,
	"navajowhite":          0xffdead,
	"navy":                 0x000080,
	"oldlace":              0xfdf5e6,
	"olive":                0x808000,
	"olivedrab":            0x6b8e23,
	"orange":               0xffa500,
	"orangered":            0xff4500,
	"orchid":               0xda70d6,
	"palegoldenrod":        0xeee8aa,
	"palegreen":            0x98fb98,
	"paleturquoise":        0xafeeee,
	"palevioletred":        0xdb7093,
	"papayawhip":           0xffefd5,
	"peachpuff":            0xffdab9,
	"peru":                 0xcd853f,
	"pink":                 0xffc0cb,
	"plum":                 0xdda0dd,
	"powderblue":           0xb0e0e6,
	"purple":               0x800080,
	"rebeccapurple":        0x663399,
	"red":                  0xff0000,
	"rosybrown":            0xbc8f8f,
	"royalblue":            0x4169e1,
	"saddlebrown":          0x8b4513,
	"salmon":               0xfa8072,
	"sandybrown":           0xf4a460,
	"seagreen":             0x2e8b57,
	"seashell":             0xfff5ee,
	"sienna":               0xa0522d,
	"silver":               0xc0c0c0,
	"skyblue":              0x87ceeb,
	"slateblue":            0x6a5acd,
	"slategray":            0x708090,
	"slategrey":            0x708090,
	"snow":                 0xfffafa,
	"springgreen":          0x00ff7f,
	"steelblue":            0x4682b4,
	"tan":                  0xd2b48c,
	"teal":                 0x008080,
	"thistle":              0xd8bfd8,
	"tomato":               0xff6347,
	"turquoise":            0x40e0d0,
	"violet":               0xee82ee,
	"wheat":                0xf5deb3,
	"white":                0xffffff,
	"whitesmoke":           0xf5f5f5,
	"yellow":               0xffff00,
	"yellowgreen":          0x9acd32,
}
