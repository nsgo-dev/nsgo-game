package sceneformat

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	maxGraphics2DShapes   = 512
	maxGraphics2DSubpaths = 128
	maxGraphics2DPoints   = 4096
	maxGraphics2DStops    = 64
	maxGraphics2DDashes   = 64
)

// Graphics2DDoc declares a retained 2D vector graphic on an ObjectDoc
// (ObjectDoc.Graphics2D) built into BuiltObject.Graphics (*sprite.Graphics).
type Graphics2DDoc struct {
	// Shapes lists the ordered vector shapes drawn by this object's sprite.Graphics.
	Shapes []Graphics2DShapeDoc `yaml:"shapes"`
	// Alpha is the graphic's opacity multiplier in [0, 1]; nil defaults to 1.
	Alpha *float32 `yaml:"alpha,omitempty" schema:"minimum=0,maximum=1"`
	// Tint is an optional CSS color string multiplying fill and stroke channels.
	Tint string `yaml:"tint,omitempty"`
	// Blend selects how the vector graphic composites with pixels beneath it (default "sourceOver").
	Blend string `yaml:"blend,omitempty" schema:"enum=sourceOver|sourceIn|sourceOut|sourceAtop|destinationOver|destinationIn|destinationOut|destinationAtop|lighter|copy|xor|multiply|screen|overlay|darken|lighten|colorDodge|colorBurn|hardLight|softLight|difference|exclusion|hue|saturation|color|luminosity"`
}

// Graphics2DShapeDoc describes one filled and/or stroked vector shape (with
// optional extra subpaths and cutout holes) inside a Graphics2DDoc.
type Graphics2DShapeDoc struct {
	// Kind selects the shape primitive: "rect", "round_rect", "circle", "ellipse", "regular_poly", "star", "polygon", or "svg_path".
	Kind string `yaml:"kind" schema:"enum=rect|round_rect|circle|ellipse|regular_poly|star|polygon|svg_path"`
	// X and Y set the top-left corner for "rect" and "round_rect".
	X float32 `yaml:"x,omitempty"`
	Y float32 `yaml:"y,omitempty"`
	// Width and Height set the size for "rect" and "round_rect" (> 0).
	Width  float32 `yaml:"width,omitempty" schema:"minimum=0"`
	Height float32 `yaml:"height,omitempty" schema:"minimum=0"`
	// Radius sets the uniform corner radius for "round_rect", radius for "circle", or circumradius for "regular_poly".
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Radii optionally sets per-corner [topLeft, topRight, bottomRight, bottomLeft] radii for "round_rect".
	Radii *[4]float32 `yaml:"radii,omitempty"`
	// CX and CY set the center for "circle", "ellipse", "regular_poly", and "star".
	CX float32 `yaml:"cx,omitempty"`
	CY float32 `yaml:"cy,omitempty"`
	// RX and RY set the horizontal and vertical radii for "ellipse" (> 0).
	RX float32 `yaml:"rx,omitempty" schema:"minimum=0"`
	RY float32 `yaml:"ry,omitempty" schema:"minimum=0"`
	// Sides sets the vertex count for "regular_poly" (>= 3) or spike count for "star" (>= 2).
	Sides int `yaml:"sides,omitempty" schema:"minimum=0,maximum=4096"`
	// OuterRadius and InnerRadius set the outer (> 0) and inner (>= 0) radii for "star".
	OuterRadius float32 `yaml:"outer_radius,omitempty" schema:"minimum=0"`
	InnerRadius float32 `yaml:"inner_radius,omitempty" schema:"minimum=0"`
	// Rotation turns "regular_poly" or "star" clockwise in radians.
	Rotation float32 `yaml:"rotation,omitempty"`
	// Points lists the [x, y] vertices for "polygon" (at least 3 points).
	Points [][2]float32 `yaml:"points,omitempty"`
	// D holds an SVG 1.1 / SVG 2 path data string for "svg_path".
	D string `yaml:"d,omitempty"`
	// Subpaths optionally appends extra subpaths to this compound path before filling or stroking.
	Subpaths []Graphics2DSubpathDoc `yaml:"subpaths,omitempty"`
	// Holes optionally carves cutout hole subpaths out of this shape's fill.
	Holes []Graphics2DSubpathDoc `yaml:"holes,omitempty"`
	// Fill configures the shape's fill paint and fill rule.
	Fill *Graphics2DFillDoc `yaml:"fill,omitempty"`
	// Stroke configures the shape's stroke paint, width, caps, joins, miter limit, and dashes.
	Stroke *Graphics2DStrokeDoc `yaml:"stroke,omitempty"`
}

// Graphics2DSubpathDoc describes one geometry subpath used in Graphics2DShapeDoc.Subpaths or Graphics2DShapeDoc.Holes.
type Graphics2DSubpathDoc struct {
	// Kind selects the subpath primitive: "rect", "round_rect", "circle", "ellipse", "regular_poly", "star", "polygon", or "svg_path".
	Kind string `yaml:"kind" schema:"enum=rect|round_rect|circle|ellipse|regular_poly|star|polygon|svg_path"`
	// X and Y set the top-left corner for "rect" and "round_rect".
	X float32 `yaml:"x,omitempty"`
	Y float32 `yaml:"y,omitempty"`
	// Width and Height set the size for "rect" and "round_rect" (> 0).
	Width  float32 `yaml:"width,omitempty" schema:"minimum=0"`
	Height float32 `yaml:"height,omitempty" schema:"minimum=0"`
	// Radius sets the uniform corner radius for "round_rect", radius for "circle", or circumradius for "regular_poly".
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Radii optionally sets per-corner [topLeft, topRight, bottomRight, bottomLeft] radii for "round_rect".
	Radii *[4]float32 `yaml:"radii,omitempty"`
	// CX and CY set the center for "circle", "ellipse", "regular_poly", and "star".
	CX float32 `yaml:"cx,omitempty"`
	CY float32 `yaml:"cy,omitempty"`
	// RX and RY set the horizontal and vertical radii for "ellipse" (> 0).
	RX float32 `yaml:"rx,omitempty" schema:"minimum=0"`
	RY float32 `yaml:"ry,omitempty" schema:"minimum=0"`
	// Sides sets the vertex count for "regular_poly" (>= 3) or spike count for "star" (>= 2).
	Sides int `yaml:"sides,omitempty" schema:"minimum=0,maximum=4096"`
	// OuterRadius and InnerRadius set the outer (> 0) and inner (>= 0) radii for "star".
	OuterRadius float32 `yaml:"outer_radius,omitempty" schema:"minimum=0"`
	InnerRadius float32 `yaml:"inner_radius,omitempty" schema:"minimum=0"`
	// Rotation turns "regular_poly" or "star" clockwise in radians.
	Rotation float32 `yaml:"rotation,omitempty"`
	// Points lists the [x, y] vertices for "polygon" (at least 3 points).
	Points [][2]float32 `yaml:"points,omitempty"`
	// D holds an SVG 1.1 / SVG 2 path data string for "svg_path".
	D string `yaml:"d,omitempty"`
}

// Graphics2DFillDoc configures the fill paint and fill rule of a Graphics2DShapeDoc.
type Graphics2DFillDoc struct {
	// Color is a CSS color string parsed by core.ParseColor (mutually exclusive with Gradient).
	Color string `yaml:"color,omitempty"`
	// Gradient configures a linear or radial gradient fill (mutually exclusive with Color).
	Gradient *Graphics2DGradientDoc `yaml:"gradient,omitempty"`
	// Alpha multiplies fill opacity in [0, 1]; nil defaults to 1.
	Alpha *float32 `yaml:"alpha,omitempty" schema:"minimum=0,maximum=1"`
	// FillRule selects "nonzero" (default) or "evenodd".
	FillRule string `yaml:"fill_rule,omitempty" schema:"enum=nonzero|evenodd"`
}

// Graphics2DStrokeDoc configures the stroke paint, width, caps, joins, and dash pattern of a Graphics2DShapeDoc.
type Graphics2DStrokeDoc struct {
	// Color is a CSS color string parsed by core.ParseColor (mutually exclusive with Gradient).
	Color string `yaml:"color,omitempty"`
	// Gradient configures a linear or radial gradient stroke (mutually exclusive with Color).
	Gradient *Graphics2DGradientDoc `yaml:"gradient,omitempty"`
	// Width is the stroke thickness in local points (> 0).
	Width float32 `yaml:"width" schema:"exclusiveMinimum=0"`
	// Alpha multiplies stroke opacity in [0, 1]; nil defaults to 1.
	Alpha *float32 `yaml:"alpha,omitempty" schema:"minimum=0,maximum=1"`
	// Cap selects open endpoint cap shape: "butt" (default), "round", or "square".
	Cap string `yaml:"cap,omitempty" schema:"enum=butt|round|square"`
	// Join selects corner join shape: "miter" (default), "round", or "bevel".
	Join string `yaml:"join,omitempty" schema:"enum=miter|round|bevel"`
	// MiterLimit caps miter join length relative to stroke width (0 defaults to 10).
	MiterLimit float32 `yaml:"miter_limit,omitempty" schema:"minimum=0"`
	// Dash lists alternating dash and gap lengths in local points.
	Dash []float32 `yaml:"dash,omitempty,flow"`
	// DashOffset shifts where the dash pattern starts along the path.
	DashOffset float32 `yaml:"dash_offset,omitempty"`
}

// Graphics2DGradientDoc describes a linear or radial gradient for a Graphics2D fill or stroke.
type Graphics2DGradientDoc struct {
	// Kind selects "linear" or "radial".
	Kind string `yaml:"kind" schema:"enum=linear|radial"`
	// X0 and Y0 set the linear start point or radial inner circle center.
	X0 float32 `yaml:"x0,omitempty"`
	Y0 float32 `yaml:"y0,omitempty"`
	// R0 sets the inner circle radius for "radial" gradients (>= 0).
	R0 float32 `yaml:"r0,omitempty" schema:"minimum=0"`
	// X1 and Y1 set the linear end point or radial outer circle center.
	X1 float32 `yaml:"x1,omitempty"`
	Y1 float32 `yaml:"y1,omitempty"`
	// R1 sets the outer circle radius for "radial" gradients (>= 0).
	R1 float32 `yaml:"r1,omitempty" schema:"minimum=0"`
	// Spread selects how the gradient extends beyond [0, 1]: "pad" (default), "reflect", or "repeat".
	Spread string `yaml:"spread,omitempty" schema:"enum=pad|reflect|repeat"`
	// Stops lists at least 2 color stops in non-decreasing offset order.
	Stops []Graphics2DGradientStopDoc `yaml:"stops"`
}

// Graphics2DGradientStopDoc is one offset/color stop of a Graphics2DGradientDoc.
type Graphics2DGradientStopDoc struct {
	// Offset is the stop position in [0, 1].
	Offset float32 `yaml:"offset" schema:"minimum=0,maximum=1"`
	// Color is a CSS color string parsed by core.ParseColor.
	Color string `yaml:"color"`
}

// Clone returns a deep copy of g, or nil when g is nil.
func (g *Graphics2DDoc) Clone() *Graphics2DDoc {
	if g == nil {
		return nil
	}
	out := Graphics2DDoc{
		Alpha: clonePtr(g.Alpha),
		Tint:  g.Tint,
		Blend: g.Blend,
	}
	if g.Shapes != nil {
		out.Shapes = make([]Graphics2DShapeDoc, len(g.Shapes))
		for i := range g.Shapes {
			out.Shapes[i] = g.Shapes[i].Clone()
		}
	}
	return &out
}

// Clone returns a deep copy of s.
func (s Graphics2DShapeDoc) Clone() Graphics2DShapeDoc {
	out := s
	out.Radii = clonePtr(s.Radii)
	out.Points = slices.Clone(s.Points)
	if s.Subpaths != nil {
		out.Subpaths = make([]Graphics2DSubpathDoc, len(s.Subpaths))
		for i := range s.Subpaths {
			out.Subpaths[i] = s.Subpaths[i].Clone()
		}
	}
	if s.Holes != nil {
		out.Holes = make([]Graphics2DSubpathDoc, len(s.Holes))
		for i := range s.Holes {
			out.Holes[i] = s.Holes[i].Clone()
		}
	}
	out.Fill = s.Fill.Clone()
	out.Stroke = s.Stroke.Clone()
	return out
}

// Clone returns a deep copy of s.
func (s Graphics2DSubpathDoc) Clone() Graphics2DSubpathDoc {
	out := s
	out.Radii = clonePtr(s.Radii)
	out.Points = slices.Clone(s.Points)
	return out
}

// Clone returns a deep copy of f, or nil when f is nil.
func (f *Graphics2DFillDoc) Clone() *Graphics2DFillDoc {
	if f == nil {
		return nil
	}
	return &Graphics2DFillDoc{
		Color:    f.Color,
		Gradient: f.Gradient.Clone(),
		Alpha:    clonePtr(f.Alpha),
		FillRule: f.FillRule,
	}
}

// Clone returns a deep copy of s, or nil when s is nil.
func (s *Graphics2DStrokeDoc) Clone() *Graphics2DStrokeDoc {
	if s == nil {
		return nil
	}
	return &Graphics2DStrokeDoc{
		Color:      s.Color,
		Gradient:   s.Gradient.Clone(),
		Width:      s.Width,
		Alpha:      clonePtr(s.Alpha),
		Cap:        s.Cap,
		Join:       s.Join,
		MiterLimit: s.MiterLimit,
		Dash:       slices.Clone(s.Dash),
		DashOffset: s.DashOffset,
	}
}

// Clone returns a deep copy of g, or nil when g is nil.
func (g *Graphics2DGradientDoc) Clone() *Graphics2DGradientDoc {
	if g == nil {
		return nil
	}
	out := *g
	out.Stops = slices.Clone(g.Stops)
	return &out
}

// EffectiveAlpha returns g.Alpha, defaulting to 1 when nil.
func (g *Graphics2DDoc) EffectiveAlpha() float32 {
	if g == nil || g.Alpha == nil {
		return 1
	}
	return *g.Alpha
}

func validateGraphics2DDoc(path []string, where string, g *Graphics2DDoc) error {
	if g == nil {
		return nil
	}
	if g.Alpha != nil {
		if !isFinite(*g.Alpha) || *g.Alpha < 0 || *g.Alpha > 1 {
			return fieldErr(at(path, "alpha"), "sceneformat: %s graphics2d alpha %v must be in [0, 1]", where, *g.Alpha)
		}
	}
	if g.Tint != "" {
		if _, err := csscolor.Parse(g.Tint); err != nil {
			return fieldErr(at(path, "tint"), "sceneformat: %s graphics2d tint %q: %w", where, g.Tint, err)
		}
	}
	if g.Blend != "" && !slices.Contains(resource.BlendModes(), g.Blend) {
		return fieldErr(at(path, "blend"), "sceneformat: %s graphics2d blend %q is invalid", where, g.Blend)
	}
	if len(g.Shapes) == 0 {
		return fieldErr(at(path, "shapes"), "sceneformat: %s graphics2d requires at least one shape", where)
	}
	if len(g.Shapes) > maxGraphics2DShapes {
		return fieldErr(at(path, "shapes"), "sceneformat: %s graphics2d has %d shapes, at most %d allowed", where, len(g.Shapes), maxGraphics2DShapes)
	}
	for i := range g.Shapes {
		sp := at(path, "shapes", strconv.Itoa(i))
		swhere := fmt.Sprintf("%s graphics2d shapes[%d]", where, i)
		sh := &g.Shapes[i]
		if err := validateGraphics2DGeom(sp, swhere, sh.asSubpath()); err != nil {
			return err
		}
		if len(sh.Subpaths) > maxGraphics2DSubpaths {
			return fieldErr(at(sp, "subpaths"), "sceneformat: %s has %d subpaths, at most %d allowed", swhere, len(sh.Subpaths), maxGraphics2DSubpaths)
		}
		for j := range sh.Subpaths {
			subp := at(sp, "subpaths", strconv.Itoa(j))
			if err := validateGraphics2DGeom(subp, fmt.Sprintf("%s subpaths[%d]", swhere, j), sh.Subpaths[j]); err != nil {
				return err
			}
		}
		if len(sh.Holes) > maxGraphics2DSubpaths {
			return fieldErr(at(sp, "holes"), "sceneformat: %s has %d holes, at most %d allowed", swhere, len(sh.Holes), maxGraphics2DSubpaths)
		}
		for j := range sh.Holes {
			hp := at(sp, "holes", strconv.Itoa(j))
			if err := validateGraphics2DGeom(hp, fmt.Sprintf("%s holes[%d]", swhere, j), sh.Holes[j]); err != nil {
				return err
			}
		}
		if sh.Fill == nil && sh.Stroke == nil {
			return fieldErr(sp, "sceneformat: %s requires fill, stroke, or both", swhere)
		}
		if sh.Fill != nil {
			if err := validateGraphics2DFill(at(sp, "fill"), swhere+" fill", sh.Fill); err != nil {
				return err
			}
		}
		if sh.Stroke != nil {
			if err := validateGraphics2DStroke(at(sp, "stroke"), swhere+" stroke", sh.Stroke); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Graphics2DShapeDoc) asSubpath() Graphics2DSubpathDoc {
	return Graphics2DSubpathDoc{
		Kind:        s.Kind,
		X:           s.X,
		Y:           s.Y,
		Width:       s.Width,
		Height:      s.Height,
		Radius:      s.Radius,
		Radii:       s.Radii,
		CX:          s.CX,
		CY:          s.CY,
		RX:          s.RX,
		RY:          s.RY,
		Sides:       s.Sides,
		OuterRadius: s.OuterRadius,
		InnerRadius: s.InnerRadius,
		Rotation:    s.Rotation,
		Points:      s.Points,
		D:           s.D,
	}
}

func validateGraphics2DGeom(path []string, where string, g Graphics2DSubpathDoc) error {
	switch g.Kind {
	case "rect":
		if !isFinite(g.X) || !isFinite(g.Y) {
			return fieldErr(path, "sceneformat: %s rect has non-finite x or y", where)
		}
		if !isFinite(g.Width) || !(g.Width > 0) {
			return fieldErr(at(path, "width"), "sceneformat: %s rect width %v must be positive and finite", where, g.Width)
		}
		if !isFinite(g.Height) || !(g.Height > 0) {
			return fieldErr(at(path, "height"), "sceneformat: %s rect height %v must be positive and finite", where, g.Height)
		}
	case "round_rect":
		if !isFinite(g.X) || !isFinite(g.Y) {
			return fieldErr(path, "sceneformat: %s round_rect has non-finite x or y", where)
		}
		if !isFinite(g.Width) || !(g.Width > 0) {
			return fieldErr(at(path, "width"), "sceneformat: %s round_rect width %v must be positive and finite", where, g.Width)
		}
		if !isFinite(g.Height) || !(g.Height > 0) {
			return fieldErr(at(path, "height"), "sceneformat: %s round_rect height %v must be positive and finite", where, g.Height)
		}
		if !isFinite(g.Radius) || g.Radius < 0 {
			return fieldErr(at(path, "radius"), "sceneformat: %s round_rect radius %v must be finite and >= 0", where, g.Radius)
		}
		if g.Radii != nil {
			if g.Radius > 0 {
				return fieldErr(at(path, "radii"), "sceneformat: %s round_rect cannot combine radius with radii", where)
			}
			for i, r := range *g.Radii {
				if !isFinite(r) || r < 0 {
					return fieldErr(at(path, "radii", strconv.Itoa(i)), "sceneformat: %s round_rect radii[%d] %v must be finite and >= 0", where, i, r)
				}
			}
		}
	case "circle":
		if !isFinite(g.CX) || !isFinite(g.CY) {
			return fieldErr(path, "sceneformat: %s circle has non-finite center", where)
		}
		if !isFinite(g.Radius) || !(g.Radius > 0) {
			return fieldErr(at(path, "radius"), "sceneformat: %s circle radius %v must be positive and finite", where, g.Radius)
		}
	case "ellipse":
		if !isFinite(g.CX) || !isFinite(g.CY) {
			return fieldErr(path, "sceneformat: %s ellipse has non-finite center", where)
		}
		if !isFinite(g.RX) || !(g.RX > 0) {
			return fieldErr(at(path, "rx"), "sceneformat: %s ellipse rx %v must be positive and finite", where, g.RX)
		}
		if !isFinite(g.RY) || !(g.RY > 0) {
			return fieldErr(at(path, "ry"), "sceneformat: %s ellipse ry %v must be positive and finite", where, g.RY)
		}
	case "regular_poly":
		if !isFinite(g.CX) || !isFinite(g.CY) || !isFinite(g.Rotation) {
			return fieldErr(path, "sceneformat: %s regular_poly has non-finite center or rotation", where)
		}
		if !isFinite(g.Radius) || !(g.Radius > 0) {
			return fieldErr(at(path, "radius"), "sceneformat: %s regular_poly radius %v must be positive and finite", where, g.Radius)
		}
		if g.Sides < 3 || g.Sides > 4096 {
			return fieldErr(at(path, "sides"), "sceneformat: %s regular_poly sides %d must be in [3, 4096]", where, g.Sides)
		}
	case "star":
		if !isFinite(g.CX) || !isFinite(g.CY) || !isFinite(g.Rotation) {
			return fieldErr(path, "sceneformat: %s star has non-finite center or rotation", where)
		}
		if !isFinite(g.OuterRadius) || !(g.OuterRadius > 0) {
			return fieldErr(at(path, "outer_radius"), "sceneformat: %s star outer_radius %v must be positive and finite", where, g.OuterRadius)
		}
		if !isFinite(g.InnerRadius) || g.InnerRadius < 0 {
			return fieldErr(at(path, "inner_radius"), "sceneformat: %s star inner_radius %v must be finite and >= 0", where, g.InnerRadius)
		}
		if g.Sides < 2 || g.Sides > 2048 {
			return fieldErr(at(path, "sides"), "sceneformat: %s star sides %d must be in [2, 2048]", where, g.Sides)
		}
	case "polygon":
		if len(g.Points) < 3 {
			return fieldErr(at(path, "points"), "sceneformat: %s polygon requires at least 3 points, got %d", where, len(g.Points))
		}
		if len(g.Points) > maxGraphics2DPoints {
			return fieldErr(at(path, "points"), "sceneformat: %s polygon has %d points, at most %d allowed", where, len(g.Points), maxGraphics2DPoints)
		}
		for i, pt := range g.Points {
			if !isFinite(pt[0]) || !isFinite(pt[1]) {
				return fieldErr(at(path, "points", strconv.Itoa(i)), "sceneformat: %s polygon points[%d] is non-finite", where, i)
			}
		}
	case "svg_path":
		if strings.TrimSpace(g.D) == "" {
			return fieldErr(at(path, "d"), "sceneformat: %s svg_path requires a non-empty d path string", where)
		}
		if err := sprite.ValidateSVGPath(g.D); err != nil {
			return fieldErr(at(path, "d"), "sceneformat: %s svg_path d: %w", where, err)
		}
	default:
		return fieldErr(at(path, "kind"), "sceneformat: %s kind %q is invalid (want rect, round_rect, circle, ellipse, regular_poly, star, polygon, or svg_path)", where, g.Kind)
	}
	return nil
}

func validateGraphics2DFill(path []string, where string, f *Graphics2DFillDoc) error {
	if (f.Color == "") == (f.Gradient == nil) {
		return fieldErr(path, "sceneformat: %s requires exactly one of color or gradient", where)
	}
	if f.Color != "" {
		if _, err := csscolor.Parse(f.Color); err != nil {
			return fieldErr(at(path, "color"), "sceneformat: %s color %q: %w", where, f.Color, err)
		}
	}
	if f.Gradient != nil {
		if err := validateGraphics2DGradient(at(path, "gradient"), where+" gradient", f.Gradient); err != nil {
			return err
		}
	}
	if f.Alpha != nil {
		if !isFinite(*f.Alpha) || *f.Alpha < 0 || *f.Alpha > 1 {
			return fieldErr(at(path, "alpha"), "sceneformat: %s alpha %v must be in [0, 1]", where, *f.Alpha)
		}
	}
	switch f.FillRule {
	case "", "nonzero", "evenodd":
	default:
		return fieldErr(at(path, "fill_rule"), "sceneformat: %s fill_rule %q is invalid (want nonzero or evenodd)", where, f.FillRule)
	}
	return nil
}

func validateGraphics2DStroke(path []string, where string, s *Graphics2DStrokeDoc) error {
	if (s.Color == "") == (s.Gradient == nil) {
		return fieldErr(path, "sceneformat: %s requires exactly one of color or gradient", where)
	}
	if s.Color != "" {
		if _, err := csscolor.Parse(s.Color); err != nil {
			return fieldErr(at(path, "color"), "sceneformat: %s color %q: %w", where, s.Color, err)
		}
	}
	if s.Gradient != nil {
		if err := validateGraphics2DGradient(at(path, "gradient"), where+" gradient", s.Gradient); err != nil {
			return err
		}
	}
	if !isFinite(s.Width) || !(s.Width > 0) {
		return fieldErr(at(path, "width"), "sceneformat: %s width %v must be positive and finite", where, s.Width)
	}
	if s.Alpha != nil {
		if !isFinite(*s.Alpha) || *s.Alpha < 0 || *s.Alpha > 1 {
			return fieldErr(at(path, "alpha"), "sceneformat: %s alpha %v must be in [0, 1]", where, *s.Alpha)
		}
	}
	switch s.Cap {
	case "", "butt", "round", "square":
	default:
		return fieldErr(at(path, "cap"), "sceneformat: %s cap %q is invalid (want butt, round, or square)", where, s.Cap)
	}
	switch s.Join {
	case "", "miter", "round", "bevel":
	default:
		return fieldErr(at(path, "join"), "sceneformat: %s join %q is invalid (want miter, round, or bevel)", where, s.Join)
	}
	if !isFinite(s.MiterLimit) || s.MiterLimit < 0 {
		return fieldErr(at(path, "miter_limit"), "sceneformat: %s miter_limit %v must be finite and >= 0", where, s.MiterLimit)
	}
	if len(s.Dash) > maxGraphics2DDashes {
		return fieldErr(at(path, "dash"), "sceneformat: %s dash has %d entries, at most %d allowed", where, len(s.Dash), maxGraphics2DDashes)
	}
	if len(s.Dash) > 0 {
		hasPos := false
		for i, v := range s.Dash {
			if !isFinite(v) || v < 0 {
				return fieldErr(at(path, "dash", strconv.Itoa(i)), "sceneformat: %s dash[%d] %v must be finite and >= 0", where, i, v)
			}
			if v > 0 {
				hasPos = true
			}
		}
		if !hasPos {
			return fieldErr(at(path, "dash"), "sceneformat: %s dash must contain at least one positive length", where)
		}
	}
	if !isFinite(s.DashOffset) {
		return fieldErr(at(path, "dash_offset"), "sceneformat: %s dash_offset must be finite", where)
	}
	return nil
}

func validateGraphics2DGradient(path []string, where string, g *Graphics2DGradientDoc) error {
	switch g.Kind {
	case "linear":
		if !isFinite(g.X0) || !isFinite(g.Y0) || !isFinite(g.X1) || !isFinite(g.Y1) {
			return fieldErr(path, "sceneformat: %s linear endpoints must be finite", where)
		}
	case "radial":
		if !isFinite(g.X0) || !isFinite(g.Y0) || !isFinite(g.X1) || !isFinite(g.Y1) || !isFinite(g.R0) || !isFinite(g.R1) {
			return fieldErr(path, "sceneformat: %s radial parameters must be finite", where)
		}
		if g.R0 < 0 || g.R1 < 0 || (g.R0 == 0 && g.R1 == 0) {
			return fieldErr(path, "sceneformat: %s radial radii must be >= 0 with at least one positive radius", where)
		}
	default:
		return fieldErr(at(path, "kind"), "sceneformat: %s kind %q is invalid (want linear or radial)", where, g.Kind)
	}
	switch g.Spread {
	case "", "pad", "reflect", "repeat":
	default:
		return fieldErr(at(path, "spread"), "sceneformat: %s spread %q is invalid (want pad, reflect, or repeat)", where, g.Spread)
	}
	if len(g.Stops) < 2 {
		return fieldErr(at(path, "stops"), "sceneformat: %s requires at least 2 color stops, got %d", where, len(g.Stops))
	}
	if len(g.Stops) > maxGraphics2DStops {
		return fieldErr(at(path, "stops"), "sceneformat: %s has %d color stops, at most %d allowed", where, len(g.Stops), maxGraphics2DStops)
	}
	prevOffset := float32(-1)
	for i, st := range g.Stops {
		sp := at(path, "stops", strconv.Itoa(i))
		if !isFinite(st.Offset) || st.Offset < 0 || st.Offset > 1 {
			return fieldErr(at(sp, "offset"), "sceneformat: %s stops[%d] offset %v must be in [0, 1]", where, i, st.Offset)
		}
		if prevOffset >= 0 && st.Offset < prevOffset {
			return fieldErr(at(sp, "offset"), "sceneformat: %s stops[%d] offset %v must be >= previous offset %v", where, i, st.Offset, prevOffset)
		}
		prevOffset = st.Offset
		if st.Color == "" {
			return fieldErr(at(sp, "color"), "sceneformat: %s stops[%d] requires color", where, i)
		}
		if _, err := csscolor.Parse(st.Color); err != nil {
			return fieldErr(at(sp, "color"), "sceneformat: %s stops[%d] color %q: %w", where, i, st.Color, err)
		}
	}
	return nil
}

// BuildGraphics2D constructs a ready-to-draw *sprite.Graphics from doc.
// Returns (nil, nil) when doc is nil.
func BuildGraphics2D(doc *Graphics2DDoc) (*sprite.Graphics, error) {
	if doc == nil {
		return nil, nil
	}
	if err := validateGraphics2DDoc(nil, "graphics2d", doc); err != nil {
		return nil, err
	}
	ctx := sprite.NewGraphicsContext()
	for i := range doc.Shapes {
		sh := &doc.Shapes[i]
		if err := appendGraphics2DGeom(ctx, sh.asSubpath()); err != nil {
			return nil, fmt.Errorf("sceneformat: graphics2d shapes[%d]: %w", i, err)
		}
		for j := range sh.Subpaths {
			if err := appendGraphics2DGeom(ctx, sh.Subpaths[j]); err != nil {
				return nil, fmt.Errorf("sceneformat: graphics2d shapes[%d] subpaths[%d]: %w", i, j, err)
			}
		}
		if len(sh.Holes) > 0 {
			ctx.Hole()
			for j := range sh.Holes {
				if err := appendGraphics2DGeom(ctx, sh.Holes[j]); err != nil {
					return nil, fmt.Errorf("sceneformat: graphics2d shapes[%d] holes[%d]: %w", i, j, err)
				}
			}
		}
		if sh.Fill != nil {
			fill, err := buildGraphics2DFill(sh.Fill)
			if err != nil {
				return nil, fmt.Errorf("sceneformat: graphics2d shapes[%d] fill: %w", i, err)
			}
			ctx.FillStyle(fill)
		}
		if sh.Stroke != nil {
			stroke, err := buildGraphics2DStroke(sh.Stroke)
			if err != nil {
				return nil, fmt.Errorf("sceneformat: graphics2d shapes[%d] stroke: %w", i, err)
			}
			ctx.StrokeStyle(stroke)
		}
	}
	g := sprite.NewGraphicsWithContext(ctx)
	alpha := doc.EffectiveAlpha()
	var tint core.Color
	if doc.Tint != "" {
		c, err := csscolor.Parse(doc.Tint)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: graphics2d tint %q: %w", doc.Tint, err)
		}
		if c&0xff == 0 {
			alpha = 0
		} else {
			tint = c
		}
	}
	g.Alpha = alpha
	g.Tint = tint
	g.Blend = parseBlendOp(doc.Blend)
	return g, nil
}

func appendGraphics2DGeom(ctx *sprite.GraphicsContext, g Graphics2DSubpathDoc) error {
	switch g.Kind {
	case "rect":
		ctx.Rect(g.X, g.Y, g.Width, g.Height)
	case "round_rect":
		if g.Radii != nil {
			r := *g.Radii
			ctx.RoundRectCorners(g.X, g.Y, g.Width, g.Height, r[0], r[1], r[2], r[3])
		} else {
			ctx.RoundRect(g.X, g.Y, g.Width, g.Height, g.Radius)
		}
	case "circle":
		ctx.Circle(g.CX, g.CY, g.Radius)
	case "ellipse":
		ctx.Ellipse(g.CX, g.CY, g.RX, g.RY)
	case "regular_poly":
		ctx.RegularPoly(g.CX, g.CY, g.Radius, g.Sides, g.Rotation)
	case "star":
		ctx.Star(g.CX, g.CY, g.OuterRadius, g.InnerRadius, g.Sides, g.Rotation)
	case "polygon":
		pts := make([]math2d.Vec2, len(g.Points))
		for i, p := range g.Points {
			pts[i] = math2d.Vec2{X: p[0], Y: p[1]}
		}
		ctx.Polygon(pts)
	case "svg_path":
		if err := ctx.SVGPath(g.D); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported shape kind %q", g.Kind)
	}
	return nil
}

func buildGraphics2DGradient(doc *Graphics2DGradientDoc) (*core.CanvasGradient, error) {
	if doc == nil {
		return nil, nil
	}
	stops := make([]core.GradientStop, len(doc.Stops))
	for i, s := range doc.Stops {
		c, err := csscolor.Parse(s.Color)
		if err != nil {
			return nil, err
		}
		stops[i] = core.GradientStop{Offset: s.Offset, Color: c}
	}
	var grad *core.CanvasGradient
	if doc.Kind == "radial" {
		grad = core.CanvasRadial(doc.X0, doc.Y0, doc.R0, doc.X1, doc.Y1, doc.R1, stops...)
	} else {
		grad = core.CanvasLinear(doc.X0, doc.Y0, doc.X1, doc.Y1, stops...)
	}
	switch doc.Spread {
	case "reflect":
		grad.Spread = core.SpreadReflect
	case "repeat":
		grad.Spread = core.SpreadRepeat
	default:
		grad.Spread = core.SpreadPad
	}
	return grad, nil
}

func buildGraphics2DFill(doc *Graphics2DFillDoc) (sprite.GraphicsFill, error) {
	var fill sprite.GraphicsFill
	if doc.Gradient != nil {
		grad, err := buildGraphics2DGradient(doc.Gradient)
		if err != nil {
			return sprite.GraphicsFill{}, err
		}
		fill.Gradient = grad
	} else {
		c, err := csscolor.Parse(doc.Color)
		if err != nil {
			return sprite.GraphicsFill{}, err
		}
		fill.Color = c
	}
	if doc.Alpha != nil {
		if *doc.Alpha <= 0 {
			// Distinguish explicit 0 alpha from zero-value GraphicsFill default of 1.
			fill.Color = core.Transparent
			fill.Gradient = nil
			fill.Alpha = 0
			return fill, nil
		}
		fill.Alpha = *doc.Alpha
	} else {
		fill.Alpha = 1
	}
	if doc.FillRule == "evenodd" {
		fill.Rule = core.EvenOdd
	} else {
		fill.Rule = core.NonZero
	}
	return fill, nil
}

func buildGraphics2DStroke(doc *Graphics2DStrokeDoc) (sprite.GraphicsStroke, error) {
	var st sprite.GraphicsStroke
	if doc.Gradient != nil {
		grad, err := buildGraphics2DGradient(doc.Gradient)
		if err != nil {
			return sprite.GraphicsStroke{}, err
		}
		st.Gradient = grad
	} else {
		c, err := csscolor.Parse(doc.Color)
		if err != nil {
			return sprite.GraphicsStroke{}, err
		}
		st.Color = c
	}
	st.Width = doc.Width
	if doc.Alpha != nil {
		if *doc.Alpha <= 0 {
			st.Color = core.Transparent
			st.Gradient = nil
			st.Alpha = 0
			return st, nil
		}
		st.Alpha = *doc.Alpha
	} else {
		st.Alpha = 1
	}
	switch doc.Cap {
	case "round":
		st.Cap = core.CapRound
	case "square":
		st.Cap = core.CapSquare
	default:
		st.Cap = core.CapButt
	}
	switch doc.Join {
	case "round":
		st.Join = core.JoinRound
	case "bevel":
		st.Join = core.JoinBevel
	default:
		st.Join = core.JoinMiter
	}
	st.MiterLimit = doc.MiterLimit
	if len(doc.Dash) > 0 {
		st.Dash = slices.Clone(doc.Dash)
	}
	st.DashOffset = doc.DashOffset
	return st, nil
}

func buildObjectGraphics2D(bl *BuiltLayer, bo *BuiltObject) error {
	if bo == nil || bo.Doc == nil || bo.Doc.Graphics2D == nil {
		return nil
	}
	g, err := BuildGraphics2D(bo.Doc.Graphics2D)
	if err != nil {
		return objectFieldErr(bl.Name, bo.ID, err, "graphics2d")
	}
	bo.Graphics = g
	bo.graphicsBaseAlpha = g.Alpha
	bo.graphicsBaseTint = g.Tint
	bo.graphicsBaseBlend = g.Blend
	bo.syncGraphics()
	return nil
}

func (bo *BuiltObject) syncGraphics() {
	if bo.Graphics == nil || bo.Doc == nil {
		return
	}
	od := bo.Doc
	g := bo.Graphics
	if (bo.Parent == nil || od.TopLevel) && od.SkewX == 0 && od.SkewY == 0 {
		g.X, g.Y, g.Rotation, g.ScaleX, g.ScaleY = od.clampedTransform2D()
		bo.graphicsSheared = false
	} else if x, y, rot, sx, sy, drawable := decomposeTRS(bo.World); drawable {
		g.X, g.Y, g.Rotation, g.ScaleX, g.ScaleY = x, y, rot, sx, sy
		bo.graphicsSheared = false
	} else {
		g.X, g.Y, g.Rotation, g.ScaleX, g.ScaleY = 0, 0, 0, 1, 1
		bo.graphicsSheared = true
	}
	g.OriginX = od.OriginX
	g.OriginY = od.OriginY
	g.Z = bo.WorldZ
	g.Alpha, g.Tint = composeComponentAppearance(bo.WorldVisible, bo.WorldAlpha, bo.WorldModulate, bo.graphicsBaseAlpha, bo.graphicsBaseTint)
	if bo.Material != nil {
		g.Alpha *= bo.Material.EffectiveOpacity()
		if bo.Material.Blend != "" {
			g.Blend = bo.Material.BlendOp()
		} else {
			g.Blend = bo.graphicsBaseBlend
		}
	} else {
		g.Blend = bo.graphicsBaseBlend
	}
}

func drawGraphicsWithModulate(bo *BuiltObject, d *core.Drawing, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, tinted, modActive bool) {
	if bo == nil || bo.Graphics == nil || !bo.WorldVisible || !visibilityMatches(bo.VisibilityLayers, cullMask) || !objectMatchesLightFilter(bo, lightFilter) {
		return
	}
	drawOne := func(dst *core.Drawing) {
		if !bo.graphicsSheared {
			bo.Graphics.Draw(dst)
			return
		}
		m := bo.World
		dst.Save()
		dst.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
		bo.Graphics.Draw(dst)
		dst.Restore()
	}
	if !modActive {
		drawOne(d)
		return
	}
	prevAlpha, prevTint := bo.Graphics.Alpha, bo.Graphics.Tint
	bo.Graphics.Alpha *= alpha
	if tinted {
		if bo.Graphics.Tint == 0 {
			bo.Graphics.Tint = tintRGB
		} else if bo.Graphics.Tint&0xff == 0 {
			bo.Graphics.Alpha = 0
		} else {
			bo.Graphics.Tint = multiplyColor(bo.Graphics.Tint, tintRGB)
		}
	}
	drawOne(d)
	bo.Graphics.Alpha = prevAlpha
	bo.Graphics.Tint = prevTint
}

func builtGraphicsContains(bo *BuiltObject, lx, ly float32) bool {
	if bo == nil || bo.Graphics == nil || bo.Graphics.Context == nil {
		return false
	}
	g := bo.Graphics
	if g.Alpha <= 0 || !isFinite(g.Alpha) || math.IsNaN(float64(lx)) || math.IsNaN(float64(ly)) {
		return false
	}
	if g.Tint != 0 && g.Tint&0xff == 0 {
		return false
	}
	if bo.graphicsSheared {
		inv, ok := bo.World.Invert()
		if !ok {
			return false
		}
		local := inv.TransformPoint(math2d.Vec2{X: lx, Y: ly})
		if !isFinite(local.X) || !isFinite(local.Y) {
			return false
		}
		if g.Mask != nil && !g.Mask.Contains(local) {
			return false
		}
		if bo.HitMode == HitBounds {
			b := g.Bounds()
			return !b.Empty() && local.X >= b.X && local.X <= b.X+b.W && local.Y >= b.Y && local.Y <= b.Y+b.H
		}
		return g.Contains(local)
	}
	pt := math2d.Vec2{X: lx, Y: ly}
	if g.Mask != nil && !g.Mask.Contains(pt) {
		return false
	}
	if bo.HitMode == HitBounds {
		b := g.Bounds()
		return !b.Empty() && pt.X >= b.X && pt.X <= b.X+b.W && pt.Y >= b.Y && pt.Y <= b.Y+b.H
	}
	return g.Contains(pt)
}
