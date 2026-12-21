package sceneformat

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// Schema versions of the built-in 2D mesh sprite components (line2d and polygon2d).
const (
	// Line2DComponentVersion is the schema version of the built-in "line2d" component.
	Line2DComponentVersion = 1
	// Polygon2DComponentVersion is the schema version of the built-in "polygon2d" component.
	Polygon2DComponentVersion = 1
)

// Built-in 2D mesh sprite component type names in scene YAML files.
const (
	// Line2DComponentName is the built-in textured/gradient polyline component rendered by sprite.Line.
	Line2DComponentName = "line2d"
	// Polygon2DComponentName is the built-in textured/colored polygon component rendered by sprite.Polygon.
	Polygon2DComponentName = "polygon2d"
)

var (
	line2DTextureModes = []string{"none", "tile", "stretch"}
	line2DJointModes   = []string{"sharp", "bevel", "round"}
	line2DCapModes     = []string{"none", "box", "round"}
)

// Mesh2DComponentNames returns the names of the built-in 2D mesh sprite components in canonical order.
func Mesh2DComponentNames() []string {
	return []string{Line2DComponentName, Polygon2DComponentName}
}

// IsLine2DComponent reports whether name is the built-in "line2d" component type.
func IsLine2DComponent(name string) bool { return name == Line2DComponentName }

// IsPolygon2DComponent reports whether name is the built-in "polygon2d" component type.
func IsPolygon2DComponent(name string) bool { return name == Polygon2DComponentName }

// IsMesh2DComponent reports whether name is either "line2d" or "polygon2d".
func IsMesh2DComponent(name string) bool {
	return name == Line2DComponentName || name == Polygon2DComponentName
}

// Line2DComponent returns the ComponentType schema for the built-in "line2d" component.
func Line2DComponent() ComponentType {
	return ComponentType{
		Name: Line2DComponentName,
		Doc:  "2D thick polyline with optional width curve, gradient, texture, joints, and caps rendered by sprite.Line.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: Line2DComponentVersion, Min: Float64(Line2DComponentVersion), Max: Float64(Line2DComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "points", Kind: FieldPointList, Doc: "Local [x, y] vertices of the polyline."},
			{Name: "width", Kind: FieldFloat, Default: 10.0, Min: Float64(0), Step: 1, Doc: "Base stroke width in local points (>= 0)."},
			{Name: "widthCurve", Kind: FieldPointList, Doc: "Optional [t, value] width-multiplier stops with t in [0, 1] and value >= 0."},
			{Name: "color", Kind: FieldString, Default: "#ffffff", Doc: "Uniform CSS color parsed by core.ParseColor (used when gradient is empty)."},
			{Name: "gradient", Kind: FieldStringList, Doc: `Optional "t:color" stops (e.g. "0:#ff6600", "1:#ffee44") interpolating color along the line.`},
			{Name: "texture", Kind: FieldString, Default: "", Doc: "Optional project-relative image path mapped onto the line."},
			{Name: "textureMode", Kind: FieldString, Default: "none", Enum: line2DTextureModes, Doc: `Texture mapping mode: "none", "tile", or "stretch".`},
			{Name: "joint", Kind: FieldString, Default: "sharp", Enum: line2DJointModes, Doc: `Corner joint mode: "sharp", "bevel", or "round".`},
			{Name: "beginCap", Kind: FieldString, Default: "none", Enum: line2DCapModes, Doc: `Start cap shape for open lines: "none", "box", or "round".`},
			{Name: "endCap", Kind: FieldString, Default: "none", Enum: line2DCapModes, Doc: `End cap shape for open lines: "none", "box", or "round".`},
			{Name: "closed", Kind: FieldBool, Default: false, Doc: "Connects the last point back to the first into a closed loop and omits caps when true."},
			{Name: "miterLimit", Kind: FieldFloat, Default: 2.0, Min: Float64(1), Step: 0.25, Doc: "Maximum miter-to-half-width ratio for sharp joints before falling back to bevel."},
			{Name: "roundPrecision", Kind: FieldInt, Default: 8, Min: Float64(1), Max: Float64(64), Step: 1, Doc: "Arc segment count used for round joints and caps (1..64)."},
			{Name: "dash", Kind: FieldFloatList, Doc: "Optional alternating dash and gap lengths in local points (all >= 0, at least one > 0 when non-empty)."},
			{Name: "dashOffset", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Shifts where the dash pattern starts along the line's arc length in local points."},
			{Name: "textureOffset", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Shifts texture U coordinates along the line's arc length in local points."},
			{Name: "antialiased", Kind: FieldBool, Default: false, Doc: "Appends a 1-point alpha-0 outer feather strip around stroke edges, joints, and caps when true."},
			{Name: "blend", Kind: FieldString, Default: "sourceOver", Enum: resource.BlendModes(), Doc: `Canvas composite blend mode (default "sourceOver").`},
		},
	}
}

// Polygon2DComponent returns the ComponentType schema for the built-in "polygon2d" component.
func Polygon2DComponent() ComponentType {
	return ComponentType{
		Name: Polygon2DComponentName,
		Doc:  "2D filled polygon with solid color, vertex colors, optional cutout holes, or textured UVs (and optional inverted fill) rendered by sprite.Polygon.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: Polygon2DComponentVersion, Min: Float64(Polygon2DComponentVersion), Max: Float64(Polygon2DComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "points", Kind: FieldPointList, Doc: "Local [x, y] vertices of the polygon outline."},
			{Name: "holes", Kind: FieldPointRings, Doc: "Optional inner cutout hole rings (each a list of >= 3 local [x, y] vertices)."},
			{Name: "color", Kind: FieldString, Default: "#ffffff", Doc: "Uniform CSS color parsed by core.ParseColor (fills untextured polygons or tints texture and vertexColors)."},
			{Name: "vertexColors", Kind: FieldStringList, Doc: "Optional per-vertex CSS colors matching points order (empty uses color)."},
			{Name: "texture", Kind: FieldString, Default: "", Doc: "Optional project-relative image path mapped onto the polygon."},
			{Name: "uv", Kind: FieldPointList, Doc: "Optional explicit [u, v] texture coordinates in image points per vertex (empty derives from textureOffset/Rotation/Scale)."},
			{Name: "textureOffsetX", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Horizontal offset in texture points when deriving UVs."},
			{Name: "textureOffsetY", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Vertical offset in texture points when deriving UVs."},
			{Name: "textureRotation", Kind: FieldFloat, Default: 0.0, Step: 0.05, Doc: "Clockwise texture rotation in radians when deriving UVs."},
			{Name: "textureScale", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.1, Doc: "Texture scale multiplier when deriving UVs (0 defaults to 1)."},
			{Name: "invert", Kind: FieldBool, Default: false, Doc: "Fills the area outside the polygon up to invertBorder instead of inside when true."},
			{Name: "invertBorder", Kind: FieldFloat, Default: 100.0, Min: Float64(0), Step: 4, Doc: "Border padding around the polygon bounds when invert is true (0 defaults to 100)."},
			{Name: "blend", Kind: FieldString, Default: "sourceOver", Enum: resource.BlendModes(), Doc: `Canvas composite blend mode (default "sourceOver").`},
		},
	}
}

// RegisterLine2DComponent registers the built-in "line2d" component type on reg.
func RegisterLine2DComponent(reg *ComponentRegistry) error {
	return reg.Register(Line2DComponent())
}

// RegisterPolygon2DComponent registers the built-in "polygon2d" component type on reg.
func RegisterPolygon2DComponent(reg *ComponentRegistry) error {
	return reg.Register(Polygon2DComponent())
}

// RegisterMesh2DComponents registers both "line2d" and "polygon2d" component types on reg.
func RegisterMesh2DComponents(reg *ComponentRegistry) error {
	if err := reg.Register(Line2DComponent()); err != nil {
		return err
	}
	return reg.Register(Polygon2DComponent())
}

// Mesh2DComponentRegistry returns a new ComponentRegistry pre-populated with "line2d" and "polygon2d".
func Mesh2DComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterMesh2DComponents(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinMesh2DOnce sync.Once
	builtinMesh2DReg  *ComponentRegistry
)

func getBuiltinMesh2DReg() *ComponentRegistry {
	builtinMesh2DOnce.Do(func() {
		builtinMesh2DReg = Mesh2DComponentRegistry()
	})
	return builtinMesh2DReg
}

func resolveMesh2DComponent(objID, compName string, raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, &ComponentError{
			Object:    objID,
			Component: compName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	res, err := getBuiltinMesh2DReg().Resolve(compName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = objID
		}
		return nil, err
	}
	if tex, _ := res["texture"].(string); tex != "" && !validFilePath(tex) {
		return nil, fmt.Errorf("sceneformat: object %q component %q field \"texture\" %q must be a slash-separated path relative to the project root", objID, compName, tex)
	}
	if err := validateMesh2DResolvedFields(objID, compName, res); err != nil {
		return nil, err
	}
	return res, nil
}

const (
	maxLine2DDashEntries    = 128
	maxPolygon2DTotalPoints = 16384
)

func checkMesh2DCrossFields(objID, compName string, raw any) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	res, err := getBuiltinMesh2DReg().Resolve(compName, m)
	if err != nil {
		return nil // field-level errors already reported by CheckComponent
	}
	return validateMesh2DResolvedFields(objID, compName, res)
}

func validateMesh2DResolvedFields(objID, compName string, res map[string]any) error {
	switch compName {
	case Line2DComponentName:
		ptsRaw, _ := res["points"].([][2]float64)
		curveRaw, _ := res["widthCurve"].([][2]float64)
		gradRaw, _ := res["gradient"].([]string)
		if err := meshListLimitErr(objID, compName, "points", len(ptsRaw), sprite.MaxMeshPoints); err != nil {
			return err
		}
		if err := meshListLimitErr(objID, compName, "widthCurve", len(curveRaw), sprite.MaxLineStops); err != nil {
			return err
		}
		if err := meshListLimitErr(objID, compName, "gradient", len(gradRaw), sprite.MaxLineStops); err != nil {
			return err
		}
		dashRaw, _ := res["dash"].([]float64)
		if len(dashRaw) > maxLine2DDashEntries {
			return &ComponentError{
				Object:    objID,
				Component: compName,
				Field:     "dash",
				Msg:       fmt.Sprintf("has %d entries, at most %d allowed", len(dashRaw), maxLine2DDashEntries),
			}
		}
		if len(dashRaw) > 0 {
			hasPositive := false
			for i, v := range dashRaw {
				if !isFinite64(v) || v < 0 || !isFinite64(float64(float32(v))) {
					return &ComponentError{
						Object:    objID,
						Component: compName,
						Field:     "dash",
						Msg:       fmt.Sprintf("dash[%d] = %v must be finite and >= 0", i, v),
					}
				}
				if v > 0 {
					hasPositive = true
				}
			}
			if !hasPositive {
				return &ComponentError{
					Object:    objID,
					Component: compName,
					Field:     "dash",
					Msg:       "must contain at least one positive dash length",
				}
			}
		}
		if dashOff, ok := res["dashOffset"].(float64); ok && !isFinite64(float64(float32(dashOff))) {
			return &ComponentError{Object: objID, Component: compName, Field: "dashOffset", Msg: "overflows float32"}
		}
		if texOff, ok := res["textureOffset"].(float64); ok && !isFinite64(float64(float32(texOff))) {
			return &ComponentError{Object: objID, Component: compName, Field: "textureOffset", Msg: "overflows float32"}
		}
	case Polygon2DComponentName:
		ptsRaw, _ := res["points"].([][2]float64)
		uvRaw, _ := res["uv"].([][2]float64)
		vColsRaw, _ := res["vertexColors"].([]string)
		if err := meshListLimitErr(objID, compName, "points", len(ptsRaw), sprite.MaxMeshPoints); err != nil {
			return err
		}
		if err := meshListLimitErr(objID, compName, "uv", len(uvRaw), sprite.MaxMeshPoints); err != nil {
			return err
		}
		if err := meshListLimitErr(objID, compName, "vertexColors", len(vColsRaw), sprite.MaxMeshPoints); err != nil {
			return err
		}
		holesRaw, _ := res["holes"].([][][2]float64)
		total := len(ptsRaw)
		for i, ring := range holesRaw {
			if len(ring) < 3 {
				return &ComponentError{
					Object:    objID,
					Component: compName,
					Field:     "holes",
					Msg:       fmt.Sprintf("holes[%d] has %d vertices, want at least 3", i, len(ring)),
				}
			}
			total += len(ring)
			if total > maxPolygon2DTotalPoints {
				return &ComponentError{
					Object:    objID,
					Component: compName,
					Field:     "holes",
					Msg:       fmt.Sprintf("total polygon and hole vertices %d exceeds %d", total, maxPolygon2DTotalPoints),
				}
			}
		}
	}
	return nil
}

func parseLineTextureMode(s string) sprite.LineTextureMode {
	switch s {
	case "tile":
		return sprite.LineTextureTile
	case "stretch":
		return sprite.LineTextureStretch
	default:
		return sprite.LineTextureNone
	}
}

func parseLineJoint(s string) sprite.LineJoint {
	switch s {
	case "bevel":
		return sprite.LineJointBevel
	case "round":
		return sprite.LineJointRound
	default:
		return sprite.LineJointSharp
	}
}

func parseLineCap(s string) sprite.LineCap {
	switch s {
	case "box":
		return sprite.LineCapBox
	case "round":
		return sprite.LineCapRound
	default:
		return sprite.LineCapNone
	}
}

// meshListLimitErr reports a line2d or polygon2d list field holding more than limit entries, which sprite.Line and sprite.Polygon would silently not draw, or nil.
func meshListLimitErr(objID, compName, field string, n, limit int) error {
	if n <= limit {
		return nil
	}
	return &ComponentError{Object: objID, Component: compName, Field: field, Msg: fmt.Sprintf("has %d entries, more than the %d it can draw", n, limit)}
}

// parseMeshColor parses a line2d or polygon2d color, keeping an explicit transparent black such as "#00000000" transparent: sprite.Line and sprite.Polygon draw the zero color as opaque white, so it becomes core.Transparent.
func parseMeshColor(s string) (core.Color, error) {
	c, err := csscolor.Parse(s)
	if err != nil {
		return 0, err
	}
	return core.SetColor(c), nil
}

func parseGradientStops(objID string, raw []string) ([]sprite.ColorStop, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]sprite.ColorStop, len(raw))
	for i, entry := range raw {
		tStr, colStr, ok := strings.Cut(entry, ":")
		if !ok {
			return nil, fmt.Errorf("sceneformat: object %q component %q field \"gradient\"[%d] %q: want \"t:color\" (e.g. \"0:#ff6600\")", objID, Line2DComponentName, i, entry)
		}
		tVal, err := strconv.ParseFloat(strings.TrimSpace(tStr), 64)
		if err != nil || !isFinite64(tVal) || tVal < 0 || tVal > 1 {
			return nil, fmt.Errorf("sceneformat: object %q component %q field \"gradient\"[%d] %q: stop t must be a finite number in [0, 1]", objID, Line2DComponentName, i, entry)
		}
		col, err := parseMeshColor(strings.TrimSpace(colStr))
		if err != nil {
			return nil, fmt.Errorf("sceneformat: object %q component %q field \"gradient\"[%d] %q: %w", objID, Line2DComponentName, i, entry, err)
		}
		out[i] = sprite.ColorStop{T: float32(tVal), Color: col}
	}
	return out, nil
}

func parseWidthCurveStops(objID string, raw [][2]float64) ([]sprite.CurveStop, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]sprite.CurveStop, len(raw))
	for i, pair := range raw {
		t, val := pair[0], pair[1]
		if !isFinite64(t) || t < 0 || t > 1 {
			return nil, fmt.Errorf("sceneformat: object %q component %q field \"widthCurve\"[%d]: t %v must be in [0, 1]", objID, Line2DComponentName, i, t)
		}
		if !isFinite64(val) || val < 0 || math.IsInf(float64(float32(val)), 0) {
			return nil, fmt.Errorf("sceneformat: object %q component %q field \"widthCurve\"[%d]: value %v must be finite and >= 0", objID, Line2DComponentName, i, val)
		}
		out[i] = sprite.CurveStop{T: float32(t), Value: float32(val)}
	}
	return out, nil
}

func pointListToVec2(objID, compName, fieldName string, raw [][2]float64) ([]math2d.Vec2, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]math2d.Vec2, len(raw))
	for i, p := range raw {
		x, y := float32(p[0]), float32(p[1])
		if !isFinite64(float64(x)) || !isFinite64(float64(y)) {
			return nil, fmt.Errorf("sceneformat: object %q component %q field %q[%d] overflows float32", objID, compName, fieldName, i)
		}
		out[i] = math2d.Vec2{X: x, Y: y}
	}
	return out, nil
}

func resolveMeshImage(resolver ImageResolver, p string) (core.ImageSource, error) {
	if p == "" {
		return core.ImageSource{}, nil
	}
	if resolver != nil {
		return resolver.Image(p)
	}
	return core.ImageSource{URI: p}, nil
}

// ExtractLine2D resolves a built-in "line2d" component from o into a ready-to-draw *sprite.Line.
// It returns (nil, false, nil) when o has no "line2d" component.
func ExtractLine2D(o *ObjectDoc, resolver ImageResolver) (*sprite.Line, bool, error) {
	if o == nil || len(o.Components) == 0 {
		return nil, false, nil
	}
	raw, ok := o.Components[Line2DComponentName]
	if !ok {
		return nil, false, nil
	}
	res, err := resolveMesh2DComponent(o.ID, Line2DComponentName, raw)
	if err != nil {
		return nil, false, err
	}
	ptsRaw, _ := res["points"].([][2]float64)
	pts, err := pointListToVec2(o.ID, Line2DComponentName, "points", ptsRaw)
	if err != nil {
		return nil, false, err
	}
	curveRaw, _ := res["widthCurve"].([][2]float64)
	widthCurve, err := parseWidthCurveStops(o.ID, curveRaw)
	if err != nil {
		return nil, false, err
	}
	colorStr := res["color"].(string)
	col, err := parseMeshColor(colorStr)
	if err != nil {
		return nil, false, fmt.Errorf("sceneformat: object %q component %q field \"color\" %q: %w", o.ID, Line2DComponentName, colorStr, err)
	}
	gradRaw, _ := res["gradient"].([]string)
	grad, err := parseGradientStops(o.ID, gradRaw)
	if err != nil {
		return nil, false, err
	}
	texPath := res["texture"].(string)
	if texPath != "" && !validFilePath(texPath) {
		return nil, false, fmt.Errorf("sceneformat: object %q component %q field \"texture\" %q must be a slash-separated path relative to the project root", o.ID, Line2DComponentName, texPath)
	}
	texSrc, err := resolveMeshImage(resolver, texPath)
	if err != nil {
		return nil, false, fmt.Errorf("sceneformat: object %q component %q texture %q: %w", o.ID, Line2DComponentName, texPath, err)
	}
	width := float32(res["width"].(float64))
	miterLimit := float32(res["miterLimit"].(float64))
	dashOffset := float32(res["dashOffset"].(float64))
	textureOffset := float32(res["textureOffset"].(float64))
	if !isFinite64(float64(width)) || !isFinite64(float64(miterLimit)) ||
		!isFinite64(float64(dashOffset)) || !isFinite64(float64(textureOffset)) {
		return nil, false, fmt.Errorf("sceneformat: object %q component %q numeric field overflows float32", o.ID, Line2DComponentName)
	}
	var dash []float32
	if dashRaw, _ := res["dash"].([]float64); len(dashRaw) > 0 {
		dash = make([]float32, len(dashRaw))
		for i, v := range dashRaw {
			dash[i] = float32(v)
		}
	}
	return &sprite.Line{
		Points:         pts,
		Width:          width,
		WidthCurve:     widthCurve,
		Color:          col,
		Gradient:       grad,
		Texture:        texSrc,
		TextureMode:    parseLineTextureMode(res["textureMode"].(string)),
		Joint:          parseLineJoint(res["joint"].(string)),
		BeginCap:       parseLineCap(res["beginCap"].(string)),
		EndCap:         parseLineCap(res["endCap"].(string)),
		Closed:         res["closed"].(bool),
		MiterLimit:     miterLimit,
		RoundPrecision: res["roundPrecision"].(int),
		Dash:           dash,
		DashOffset:     dashOffset,
		TextureOffset:  textureOffset,
		Antialiased:    res["antialiased"].(bool),
		Blend:          parseBlendOp(res["blend"].(string)),
	}, true, nil
}

// ExtractPolygon2D resolves a built-in "polygon2d" component from o into a ready-to-draw *sprite.Polygon.
// It returns (nil, false, nil) when o has no "polygon2d" component.
func ExtractPolygon2D(o *ObjectDoc, resolver ImageResolver) (*sprite.Polygon, bool, error) {
	if o == nil || len(o.Components) == 0 {
		return nil, false, nil
	}
	raw, ok := o.Components[Polygon2DComponentName]
	if !ok {
		return nil, false, nil
	}
	res, err := resolveMesh2DComponent(o.ID, Polygon2DComponentName, raw)
	if err != nil {
		return nil, false, err
	}
	ptsRaw, _ := res["points"].([][2]float64)
	pts, err := pointListToVec2(o.ID, Polygon2DComponentName, "points", ptsRaw)
	if err != nil {
		return nil, false, err
	}
	var holes [][]math2d.Vec2
	if holesRaw, _ := res["holes"].([][][2]float64); len(holesRaw) > 0 {
		holes = make([][]math2d.Vec2, len(holesRaw))
		for i, ringRaw := range holesRaw {
			ring, err := pointListToVec2(o.ID, Polygon2DComponentName, fmt.Sprintf("holes[%d]", i), ringRaw)
			if err != nil {
				return nil, false, err
			}
			holes[i] = ring
		}
	}
	colorStr := res["color"].(string)
	col, err := parseMeshColor(colorStr)
	if err != nil {
		return nil, false, fmt.Errorf("sceneformat: object %q component %q field \"color\" %q: %w", o.ID, Polygon2DComponentName, colorStr, err)
	}
	vColsRaw, _ := res["vertexColors"].([]string)
	var vCols []core.Color
	if len(vColsRaw) > 0 {
		vCols = make([]core.Color, len(vColsRaw))
		for i, cs := range vColsRaw {
			vc, err := parseMeshColor(strings.TrimSpace(cs))
			if err != nil {
				return nil, false, fmt.Errorf("sceneformat: object %q component %q field \"vertexColors\"[%d] %q: %w", o.ID, Polygon2DComponentName, i, cs, err)
			}
			vCols[i] = vc
		}
	}
	uvRaw, _ := res["uv"].([][2]float64)
	uv, err := pointListToVec2(o.ID, Polygon2DComponentName, "uv", uvRaw)
	if err != nil {
		return nil, false, err
	}
	if len(uv) > 0 && len(uv) != len(pts) {
		return nil, false, fmt.Errorf("sceneformat: object %q component %q field \"uv\" has %d entries, want 0 or %d (matching points)", o.ID, Polygon2DComponentName, len(uv), len(pts))
	}
	texPath := res["texture"].(string)
	if texPath != "" && !validFilePath(texPath) {
		return nil, false, fmt.Errorf("sceneformat: object %q component %q field \"texture\" %q must be a slash-separated path relative to the project root", o.ID, Polygon2DComponentName, texPath)
	}
	texSrc, err := resolveMeshImage(resolver, texPath)
	if err != nil {
		return nil, false, fmt.Errorf("sceneformat: object %q component %q texture %q: %w", o.ID, Polygon2DComponentName, texPath, err)
	}
	ox := float32(res["textureOffsetX"].(float64))
	oy := float32(res["textureOffsetY"].(float64))
	rot := float32(res["textureRotation"].(float64))
	scale := float32(res["textureScale"].(float64))
	invBorder := float32(res["invertBorder"].(float64))
	if !isFinite64(float64(ox)) || !isFinite64(float64(oy)) || !isFinite64(float64(rot)) || !isFinite64(float64(scale)) || !isFinite64(float64(invBorder)) {
		return nil, false, fmt.Errorf("sceneformat: object %q component %q numeric field overflows float32", o.ID, Polygon2DComponentName)
	}
	return &sprite.Polygon{
		Points:          pts,
		Holes:           holes,
		Color:           col,
		VertexColors:    vCols,
		Texture:         texSrc,
		UV:              uv,
		TextureOffset:   math2d.Vec2{X: ox, Y: oy},
		TextureRotation: rot,
		TextureScale:    scale,
		Invert:          res["invert"].(bool),
		InvertBorder:    invBorder,
		Blend:           parseBlendOp(res["blend"].(string)),
	}, true, nil
}

func buildObjectMesh2D(bl *BuiltLayer, bo *BuiltObject, resolver AssetResolver) error {
	if bo == nil || bo.Doc == nil || len(bo.Doc.Components) == 0 {
		return nil
	}
	ir, _ := resolver.(ImageResolver)
	if _, hasLine := bo.Doc.Components[Line2DComponentName]; hasLine {
		l, ok, err := ExtractLine2D(bo.Doc, ir)
		if err != nil {
			return objectErr(bl.Name, bo.ID, err)
		}
		if ok {
			bo.Line = l
			bo.lineBaseBlend = l.Blend
		}
	}
	if _, hasPoly := bo.Doc.Components[Polygon2DComponentName]; hasPoly {
		p, ok, err := ExtractPolygon2D(bo.Doc, ir)
		if err != nil {
			return objectErr(bl.Name, bo.ID, err)
		}
		if ok {
			bo.Polygon = p
			bo.polyBaseBlend = p.Blend
		}
	}
	bo.syncMesh2DMaterial()
	return nil
}

func (bo *BuiltObject) syncMesh2DMaterial() {
	if bo == nil {
		return
	}
	if bo.Line != nil {
		if bo.Material != nil && bo.Material.Blend != "" {
			bo.Line.Blend = bo.Material.BlendOp()
		} else {
			bo.Line.Blend = bo.lineBaseBlend
		}
	}
	if bo.Polygon != nil {
		if bo.Material != nil && bo.Material.Blend != "" {
			bo.Polygon.Blend = bo.Material.BlendOp()
		} else {
			bo.Polygon.Blend = bo.polyBaseBlend
		}
	}
}

// meshModulate composes the alpha and vertex tint a line2d or polygon2d object draws with, as sprites compose theirs: the object's world alpha and modulate, its material opacity, the layer's alpha and, when tinted, its RGB tint, on top of the mesh's own Tint. An alpha of 0 draws nothing.
func meshModulate(bo *BuiltObject, own, tintRGB core.Color, layerAlpha float32, tinted bool) (alpha float32, tint core.Color) {
	if own != 0 && own&0xff == 0 {
		return 0, own
	}
	alpha = bo.WorldAlpha * layerAlpha * float32(bo.WorldModulate&0xff) / 255
	if bo.Material != nil {
		alpha *= bo.Material.EffectiveOpacity()
	}
	if !(alpha > 0) {
		return 0, own
	}
	tint = own
	mul := func(rgb core.Color) {
		if rgb == opaqueWhite {
			return
		}
		if tint == 0 {
			tint = rgb
		} else {
			tint = multiplyColor(tint, rgb)
		}
	}
	mul(bo.WorldModulate | 0xff)
	if tinted {
		mul(tintRGB | 0xff)
	}
	if tint == opaqueWhite {
		tint = 0
	}
	return alpha, tint
}

// drawMesh2DObject draws a line2d or polygon2d object's mesh with drawFn under its world transform, setting *meshTint, the mesh's Tint, for the draw to the composed tint from meshModulate and restoring it afterwards.
func drawMesh2DObject(d *core.Drawing, bo *BuiltObject, meshTint *core.Color, drawFn func(*core.Drawing), tintRGB core.Color, layerAlpha float32, tinted bool) {
	if d == nil || bo == nil || drawFn == nil {
		return
	}
	own := *meshTint
	alpha, tint := meshModulate(bo, own, tintRGB, layerAlpha, tinted)
	if !(alpha > 0) {
		return
	}
	*meshTint = tint
	defer func() { *meshTint = own }()
	m := bo.World
	identity := m.A == 1 && m.B == 0 && m.C == 0 && m.D == 1 && m.Tx == 0 && m.Ty == 0
	if identity && alpha >= 1 {
		drawFn(d)
		return
	}
	d.Save()
	if !identity {
		d.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
	}
	if alpha < 1 {
		d.SetAlpha(alpha)
	}
	drawFn(d)
	d.Restore()
}
