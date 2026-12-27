package sceneformat

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"sync"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap/tileshape"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// Lights2DComponentVersion is the current schema version of the built-in 2D lighting components (light2d and occluder2d).
// Version 1 components remain loadable for backward compatibility; version 2 adds directional lights, light textures, blend modes, shadow color/softness, normal-map height, and light/shadow masks.
const Lights2DComponentVersion = 2

const lights2DComponentMinVersion = 1

// Built-in 2D lighting component type names in scene YAML files.
const (
	// Light2DComponentName is the built-in 2D point, spotlight, textured, or directional light component.
	Light2DComponentName = "light2d"
	// Occluder2DComponentName is the built-in 2D shadow-casting occluder component (rect, polygon, or tilemap collision).
	Occluder2DComponentName = "occluder2d"
)

var (
	light2DKinds        = []string{"point", "spot", "directional"}
	light2DBlends       = []string{"add", "subtract", "mix"}
	occluder2DShapes    = []string{"rect", "polygon", "polyline", "tilemap"}
	occluder2DCullModes = []string{"disabled", "clockwise", "counterClockwise"}
	light2DV2Fields     = []string{"energy", "maxDistance", "texture", "textureScale", "textureOffsetX", "textureOffsetY", "blend", "shadowColor", "shadowSoftness", "height", "itemMask", "shadowMask", "rangeLayerMin", "rangeLayerMax", "rangeZMin", "rangeZMax"}
	occluder2DV2Fields  = []string{"lightMask", "cullMode", "closed", "physicsLayer"}
)

// Lights2DComponentNames returns the names of all built-in 2D lighting component types in canonical order.
func Lights2DComponentNames() []string {
	return []string{
		Light2DComponentName,
		Occluder2DComponentName,
	}
}

// IsLights2DComponent reports whether name is one of the built-in 2D lighting component types.
func IsLights2DComponent(name string) bool {
	return name == Light2DComponentName || name == Occluder2DComponentName
}

// Light2DComponent returns the ComponentType schema for the built-in "light2d" component.
func Light2DComponent() ComponentType {
	return ComponentType{
		Name: Light2DComponentName,
		Doc:  "2D point, spotlight, textured cookie, or directional light rendered by lights2d.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: Lights2DComponentVersion, Min: Float64(lights2DComponentMinVersion), Max: Float64(Lights2DComponentVersion), Step: 1, Doc: "Component schema version (1 or 2; version 2 adds directional lights, textures, blend modes, shadow color/softness, height, and masks)."},
			{Name: "kind", Kind: FieldString, Default: "point", Enum: light2DKinds, Doc: `Light type: "point" (omnidirectional), "spot" (directional cone), or "directional" (parallel sun/moonlight; version 2).`},
			{Name: "color", Kind: FieldString, Default: "#ffffff", Editor: "color", Doc: "CSS color string parsed by core.ParseColor (alpha further scales brightness)."},
			{Name: "radius", Kind: FieldFloat, Default: 128.0, Min: Float64(0), Step: 4, Doc: "Maximum reach of a point or spot light in local points."},
			{Name: "intensity", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.1, Doc: "Brightness multiplier (>= 0)."},
			{Name: "energy", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Brightness multiplier for directional lights (version 2; 0 falls back to intensity)."},
			{Name: "maxDistance", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 16, Doc: "Maximum shadow extrusion distance in world points for directional lights (version 2; 0 extends across the viewport)."},
			{Name: "falloff", Kind: FieldFloat, Default: 2.0, Min: Float64(0), Step: 0.25, Doc: "Distance attenuation exponent in (1 - d/radius)^falloff (0 defaults to 2)."},
			{Name: "direction", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local aim or travel angle in radians (0 = +X, pi/2 = +Y), added to the object's rotation."},
			{Name: "angle", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Max: Float64(2 * math.Pi), Step: 0.05, Doc: "Total angular width of a spotlight cone in radians (ignored for point and directional lights)."},
			{Name: "texture", Kind: FieldString, Default: "", Editor: "asset:.png,.jpg,.jpeg,.webp", Doc: "Optional cookie texture asset path shaping a point/spot light (version 2)."},
			{Name: "textureScale", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.1, Doc: "Uniform scale applied to texture around the light center (version 2; 0 defaults to 1)."},
			{Name: "textureOffsetX", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local horizontal offset of the cookie texture relative to the shadow-casting origin (version 2)."},
			{Name: "textureOffsetY", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local vertical offset of the cookie texture relative to the shadow-casting origin (version 2)."},
			{Name: "blend", Kind: FieldString, Default: "add", Enum: light2DBlends, Doc: `Light buffer blend mode: "add", "subtract", or "mix" (version 2).`},
			{Name: "castShadows", Kind: FieldBool, Default: true, Doc: "Clips or shadows the light against scene occluders when true."},
			{Name: "shadowColor", Kind: FieldString, Default: "", Editor: "color", Doc: "Optional CSS color string tinting shadowed regions inside this light's reach (version 2; empty leaves shadows untinted)."},
			{Name: "shadowSoftness", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Shadow penumbra softness (emitter radius in world points for point/spot, angular spread in radians for directional; version 2)."},
			{Name: "height", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 4, Doc: "Virtual elevation above the 2D plane for normal-map shading (version 2; 0 uses default)."},
			{Name: "itemMask", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(math.MaxUint32), Step: 1, Doc: "32-bit bitmask of layers/objects this light illuminates (version 2; 0 illuminates all lit layers)."},
			{Name: "shadowMask", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(math.MaxUint32), Step: 1, Doc: "32-bit bitmask of occluders that cast shadows from this light (version 2; 0 tests all occluders)."},
			{Name: "rangeLayerMin", Kind: FieldInt, Step: 1, Doc: "Optional minimum layer order illuminated by this light (version 2; omitted leaves the lower bound open)."},
			{Name: "rangeLayerMax", Kind: FieldInt, Step: 1, Doc: "Optional maximum layer order illuminated by this light (version 2; omitted leaves the upper bound open)."},
			{Name: "rangeZMin", Kind: FieldInt, Step: 1, Doc: "Optional minimum item/object Z order illuminated by this light (version 2; omitted leaves the lower bound open)."},
			{Name: "rangeZMax", Kind: FieldInt, Step: 1, Doc: "Optional maximum item/object Z order illuminated by this light (version 2; omitted leaves the upper bound open)."},
			{Name: "enabled", Kind: FieldBool, Default: true, Doc: "Turns the light on or off."},
			{Name: "offsetX", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local horizontal offset from the object origin."},
			{Name: "offsetY", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local vertical offset from the object origin."},
		},
	}
}

// Occluder2DComponent returns the ComponentType schema for the built-in "occluder2d" component.
func Occluder2DComponent() ComponentType {
	return ComponentType{
		Name: Occluder2DComponentName,
		Doc:  "2D shadow-casting occluder: a local rectangle, closed polygon, open polyline, or tilemap collision geometry.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: Lights2DComponentVersion, Min: Float64(lights2DComponentMinVersion), Max: Float64(Lights2DComponentVersion), Step: 1, Doc: "Component schema version (1 or 2)."},
			{Name: "shape", Kind: FieldString, Default: "rect", Enum: occluder2DShapes, Doc: `Occluder geometry: "rect", "polygon", "polyline" (version 2), or "tilemap" (taken from tile collision via tileshape).`},
			{Name: "width", Kind: FieldFloat, Default: 32.0, Min: Float64(0), Step: 1, Doc: "Local rectangle width in points (shape: rect)."},
			{Name: "height", Kind: FieldFloat, Default: 32.0, Min: Float64(0), Step: 1, Doc: "Local rectangle height in points (shape: rect)."},
			{Name: "offsetX", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local horizontal offset from the object origin (rect, polygon, and polyline)."},
			{Name: "offsetY", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local vertical offset from the object origin (rect, polygon, and polyline)."},
			{Name: "points", Kind: FieldPointList, Doc: "Local [x, y] vertices of a polygon or open polyline (shape: polygon or polyline)."},
			{Name: "closed", Kind: FieldBool, Default: true, Doc: "Closes the edge from the last polygon vertex back to the first when true; false leaves an open polyline (version 2; shape: polygon)."},
			{Name: "cullMode", Kind: FieldString, Default: "disabled", Enum: occluder2DCullModes, Doc: `One-sided shadow face culling in Y-down 2D coordinates: "disabled" (double-sided), "clockwise", or "counterClockwise" (version 2).`},
			{Name: "layer", Kind: FieldString, Default: "", Doc: "Scene layer whose tilemap provides collision occluders (shape: tilemap; empty uses this object's layer or all visible tilemap layers)."},
			{Name: "tileLayers", Kind: FieldStringList, Doc: "Optional tile layer names inside the tilemap (shape: tilemap; empty uses all tile layers)."},
			{Name: "physicsLayer", Kind: FieldString, Default: "", Doc: "Tileset physics layer whose collision shapes cast shadows (shape: tilemap; version 2; empty uses the default collision shapes and solid flags)."},
			{Name: "lightMask", Kind: FieldInt, Default: int(lights2d.DefaultLightMask), Min: Float64(0), Max: Float64(math.MaxUint32), Step: 1, Doc: "32-bit light mask bitmask matched against Light.ShadowMask (default 1; 0 casts no shadows)."},
			{Name: "enabled", Kind: FieldBool, Default: true, Doc: "Turns shadow casting for this occluder on or off."},
		},
	}
}

// RegisterLights2DComponents registers the built-in light2d and occluder2d component types on reg.
func RegisterLights2DComponents(reg *ComponentRegistry) error {
	for _, ct := range []ComponentType{
		Light2DComponent(),
		Occluder2DComponent(),
	} {
		if err := reg.Register(ct); err != nil {
			return err
		}
	}
	return nil
}

// Lights2DComponentRegistry returns a new ComponentRegistry pre-populated with the built-in 2D lighting components.
func Lights2DComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterLights2DComponents(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinLights2DOnce sync.Once
	builtinLights2DReg  *ComponentRegistry
)

func getBuiltinLights2DReg() *ComponentRegistry {
	builtinLights2DOnce.Do(func() {
		builtinLights2DReg = Lights2DComponentRegistry()
	})
	return builtinLights2DReg
}

func checkPointList(v any) ([][2]float64, string) {
	if v == nil {
		return nil, ""
	}
	switch xs := v.(type) {
	case [][2]float64:
		out := make([][2]float64, len(xs))
		for i, p := range xs {
			if !isFinite64(p[0]) || !isFinite64(p[1]) {
				return nil, fmt.Sprintf("point %d must have finite coordinates", i)
			}
			out[i] = p
		}
		return out, ""
	case [][2]float32:
		out := make([][2]float64, len(xs))
		for i, p := range xs {
			x, y := float64(p[0]), float64(p[1])
			if !isFinite64(x) || !isFinite64(y) {
				return nil, fmt.Sprintf("point %d must have finite coordinates", i)
			}
			out[i] = [2]float64{x, y}
		}
		return out, ""
	case [][]float64:
		out := make([][2]float64, len(xs))
		for i, p := range xs {
			if len(p) != 2 || !isFinite64(p[0]) || !isFinite64(p[1]) {
				return nil, fmt.Sprintf("point %d must be a finite [x, y] pair", i)
			}
			out[i] = [2]float64{p[0], p[1]}
		}
		return out, ""
	case [][]float32:
		out := make([][2]float64, len(xs))
		for i, p := range xs {
			if len(p) != 2 {
				return nil, fmt.Sprintf("point %d must be a finite [x, y] pair", i)
			}
			x, y := float64(p[0]), float64(p[1])
			if !isFinite64(x) || !isFinite64(y) {
				return nil, fmt.Sprintf("point %d must be a finite [x, y] pair", i)
			}
			out[i] = [2]float64{x, y}
		}
		return out, ""
	case []any:
		out := make([][2]float64, len(xs))
		for i, elem := range xs {
			pt, ok := parsePointPair(elem)
			if !ok {
				return nil, fmt.Sprintf("point %d must be a finite [x, y] pair, got %s", i, describeValue(elem))
			}
			out[i] = pt
		}
		return out, ""
	default:
		return nil, "want list of [x, y] points, got " + describeValue(v)
	}
}

func parsePointPair(v any) ([2]float64, bool) {
	switch p := v.(type) {
	case [2]float64:
		if !isFinite64(p[0]) || !isFinite64(p[1]) {
			return [2]float64{}, false
		}
		return p, true
	case [2]float32:
		x, y := float64(p[0]), float64(p[1])
		if !isFinite64(x) || !isFinite64(y) {
			return [2]float64{}, false
		}
		return [2]float64{x, y}, true
	case []float64:
		if len(p) != 2 || !isFinite64(p[0]) || !isFinite64(p[1]) {
			return [2]float64{}, false
		}
		return [2]float64{p[0], p[1]}, true
	case []float32:
		if len(p) != 2 {
			return [2]float64{}, false
		}
		x, y := float64(p[0]), float64(p[1])
		if !isFinite64(x) || !isFinite64(y) {
			return [2]float64{}, false
		}
		return [2]float64{x, y}, true
	case []any:
		if len(p) != 2 {
			return [2]float64{}, false
		}
		x, okX := toFloat(p[0])
		y, okY := toFloat(p[1])
		if !okX || !okY || !isFinite64(x) || !isFinite64(y) {
			return [2]float64{}, false
		}
		return [2]float64{x, y}, true
	default:
		return [2]float64{}, false
	}
}

// canonicalComponents returns a copy of doc with point-list component fields (such as occluder2d.points and any [][2]float64 value) wrapped in flowPointList so YAML round-trips deterministically in compact flow form [[x, y], ...]. When nothing needs wrapping, doc is returned unchanged.
func canonicalComponents(doc *SceneDoc) *SceneDoc {
	ovs, ovsChanged := canonicalComponentOverridesCOW(doc.Overrides)
	layers, layersChanged := canonicalComponentLayersCOW(doc.Layers)
	if !ovsChanged && !layersChanged {
		return doc
	}
	out := *doc
	out.Overrides = ovs
	out.Layers = layers
	return &out
}

func canonicalComponentLayersCOW(layers []LayerDoc) ([]LayerDoc, bool) {
	if layers == nil {
		return nil, false
	}
	var out []LayerDoc
	for i := range layers {
		objs, ch := canonicalComponentObjectsCOW(layers[i].Objects)
		if ch {
			if out == nil {
				out = make([]LayerDoc, len(layers))
				copy(out, layers)
			}
			out[i].Objects = objs
		}
	}
	if out == nil {
		return layers, false
	}
	return out, true
}

func canonicalComponentObjectsCOW(objs []ObjectDoc) ([]ObjectDoc, bool) {
	if objs == nil {
		return nil, false
	}
	var out []ObjectDoc
	for i := range objs {
		o := &objs[i]
		comps, compsChanged := canonicalComponentMapCOW(o.Components)
		ovs, ovsChanged := canonicalComponentOverridesCOW(o.Overrides)
		children, childrenChanged := canonicalComponentObjectsCOW(o.Children)
		if compsChanged || ovsChanged || childrenChanged {
			if out == nil {
				out = make([]ObjectDoc, len(objs))
				copy(out, objs)
			}
			cp := *o
			cp.Components = comps
			cp.Overrides = ovs
			cp.Children = children
			out[i] = cp
		}
	}
	if out == nil {
		return objs, false
	}
	return out, true
}

func canonicalComponentOverridesCOW(m map[string]ObjectOverride) (map[string]ObjectOverride, bool) {
	if len(m) == 0 {
		return m, false
	}
	var out map[string]ObjectOverride
	for k, ov := range m {
		comps, ch := canonicalComponentMapCOW(ov.Components)
		if ch {
			if out == nil {
				out = make(map[string]ObjectOverride, len(m))
				for ek, ev := range m {
					out[ek] = ev
				}
			}
			ov.Components = comps
			out[k] = ov
		}
	}
	if out == nil {
		return m, false
	}
	return out, true
}

func canonicalComponentMapCOW(comps map[string]any) (map[string]any, bool) {
	if len(comps) == 0 {
		return comps, false
	}
	var out map[string]any
	for cn, raw := range comps {
		cm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		var cmOut map[string]any
		for fk, fv := range cm {
			var wrapped any
			if pts, ok := fv.([][2]float64); ok {
				wrapped = flowPointList(pts)
			} else if rings, ok := fv.([][][2]float64); ok {
				wrapped = flowPointRings(rings)
			} else if xs, ok := fv.([]float64); ok {
				wrapped = flowFloatList(xs)
			} else if pts, ok := fv.([][3]float64); ok {
				wrapped = flowVec3List(pts)
			} else if pts, ok := fv.([]PathPoint2D); ok {
				wrapped = flowPathPoint2DList(pts)
			} else if isFlowPointListField(cn, fk) && fv != nil {
				if pts, msg := checkPointList(fv); msg == "" {
					wrapped = flowPointList(pts)
				}
			} else if cn == Polygon2DComponentName && fk == "holes" && fv != nil {
				if rings, msg := checkPointRings(fv); msg == "" {
					wrapped = flowPointRings(rings)
				}
			} else if cn == Line2DComponentName && fk == "dash" && fv != nil {
				if xs, msg := checkFloatList(fv); msg == "" {
					wrapped = flowFloatList(xs)
				}
			} else if cn == Joint3DComponentName && fk == "pathPoints" && fv != nil {
				if pts, msg := checkVec3List(fv); msg == "" {
					wrapped = flowVec3List(pts)
				}
			} else if slots, ok := fv.([]SmartSlotDoc); ok {
				wrapped = canonicalSmartSlotList(slots)
			} else if cn == SmartObjectComponentName && fk == "slots" && fv != nil {
				if slots, msg := checkSmartSlots(fv); msg == "" {
					wrapped = canonicalSmartSlotList(slots)
				}
			} else if cn == Path2DComponentName && fk == "points" && fv != nil {
				if pts, msg := checkPathPoint2DList(fv); msg == "" {
					wrapped = flowPathPoint2DList(pts)
				}
			} else if axes, ok := fv.([]JointAxisDoc); ok {
				wrapped = canonicalJointAxisList(axes)
			} else if cn == Joint3DComponentName && (fk == "linear" || fk == "angular") && fv != nil {
				if axes, msg := checkJointAxes(fv); msg == "" && len(axes) > 0 {
					wrapped = canonicalJointAxisList(axes)
				}
			}
			if wrapped != nil {
				if cmOut == nil {
					cmOut = make(map[string]any, len(cm))
					for k2, v2 := range cm {
						cmOut[k2] = v2
					}
				}
				cmOut[fk] = wrapped
			}
		}
		if cmOut != nil {
			if out == nil {
				out = make(map[string]any, len(comps))
				for k2, v2 := range comps {
					out[k2] = v2
				}
			}
			out[cn] = cmOut
		}
	}
	if out == nil {
		return comps, false
	}
	return out, true
}

func isFlowPointListField(compName, fieldName string) bool {
	switch compName {
	case Occluder2DComponentName, NavRegion2DComponentName, NavObstacle2DComponentName, Collider2DComponentName, Trigger2DComponentName:
		return fieldName == "points"
	case Line2DComponentName:
		return fieldName == "points" || fieldName == "widthCurve"
	case Polygon2DComponentName:
		return fieldName == "points" || fieldName == "uv"
	default:
		return false
	}
}

// flowPointList marshals a slice of 2D [x, y] points as a compact deterministic YAML flow sequence [[x, y], ...].
type flowPointList [][2]float64

func (pts flowPointList) MarshalYAML() (any, error) {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	seq.Content = make([]*yaml.Node, len(pts))
	for i, p := range pts {
		pair := &yaml.Node{
			Kind:  yaml.SequenceNode,
			Tag:   "!!seq",
			Style: yaml.FlowStyle,
			Content: []*yaml.Node{
				pointScalarNode(p[0]),
				pointScalarNode(p[1]),
			},
		}
		seq.Content[i] = pair
	}
	return seq, nil
}

// flowVec3List marshals a slice of 3D [x, y, z] points as a compact deterministic YAML flow sequence [[x, y, z], ...].
type flowVec3List [][3]float64

func (pts flowVec3List) MarshalYAML() (any, error) {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	seq.Content = make([]*yaml.Node, len(pts))
	for i, p := range pts {
		triple := &yaml.Node{
			Kind:  yaml.SequenceNode,
			Tag:   "!!seq",
			Style: yaml.FlowStyle,
			Content: []*yaml.Node{
				pointScalarNode(p[0]),
				pointScalarNode(p[1]),
				pointScalarNode(p[2]),
			},
		}
		seq.Content[i] = triple
	}
	return seq, nil
}

// flowFloatList marshals a slice of finite numbers as a compact deterministic YAML flow sequence [a, b, ...].
type flowFloatList []float64

func (xs flowFloatList) MarshalYAML() (any, error) {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	seq.Content = make([]*yaml.Node, len(xs))
	for i, x := range xs {
		seq.Content[i] = pointScalarNode(x)
	}
	return seq, nil
}

// flowPointRings marshals a list of 2D point rings with one compact flow sequence per ring.
type flowPointRings [][][2]float64

func (rings flowPointRings) MarshalYAML() (any, error) {
	outer := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	outer.Content = make([]*yaml.Node, len(rings))
	for i, ring := range rings {
		rSeq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
		rSeq.Content = make([]*yaml.Node, len(ring))
		for j, p := range ring {
			rSeq.Content[j] = &yaml.Node{
				Kind:  yaml.SequenceNode,
				Tag:   "!!seq",
				Style: yaml.FlowStyle,
				Content: []*yaml.Node{
					pointScalarNode(p[0]),
					pointScalarNode(p[1]),
				},
			}
		}
		outer.Content[i] = rSeq
	}
	return outer, nil
}

func pointScalarNode(v float64) *yaml.Node {
	if v == 0 {
		v = 0 // normalize -0 to 0
	}
	s := strconv.FormatFloat(v, 'g', -1, 64)
	tag := "!!float"
	if isWholeNumber(s) {
		tag = "!!int"
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: s}
}

func resolveLights2DComponent(objID, compName string, raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("sceneformat: object %q component %q must be a mapping", objID, compName)
	}
	res, err := getBuiltinLights2DReg().Resolve(compName, m)
	if err != nil {
		return nil, fmt.Errorf("sceneformat: object %q %w", objID, err)
	}
	if err := validateLights2DCrossFields(objID, compName, m, res); err != nil {
		return nil, err
	}
	return res, nil
}

func checkLights2DCrossFields(objID, compName string, raw any) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	res, err := getBuiltinLights2DReg().Resolve(compName, m)
	if err != nil {
		return nil
	}
	return validateLights2DCrossFields(objID, compName, m, res)
}

func optionalIntField(raw, res map[string]any, name string) *int {
	if raw == nil {
		return nil
	}
	rv, present := raw[name]
	if !present || rv == nil {
		return nil
	}
	v, ok := res[name]
	if !ok || v == nil {
		return nil
	}
	iv, ok := v.(int)
	if !ok {
		return nil
	}
	return &iv
}

func validateLights2DCrossFields(objID, compName string, raw map[string]any, res map[string]any) error {
	ver := res["version"].(int)
	if compName == Light2DComponentName {
		if ver < Lights2DComponentVersion {
			if res["kind"].(string) == "directional" {
				return fmt.Errorf("sceneformat: object %q component %q kind %q requires version %d", objID, compName, "directional", Lights2DComponentVersion)
			}
			for _, f := range light2DV2Fields {
				if _, present := raw[f]; present {
					return fmt.Errorf("sceneformat: object %q component %q field %q requires version %d", objID, compName, f, Lights2DComponentVersion)
				}
			}
		}
		if lo, hi := optionalIntField(raw, res, "rangeLayerMin"), optionalIntField(raw, res, "rangeLayerMax"); lo != nil && hi != nil && *lo > *hi {
			return fmt.Errorf("sceneformat: object %q component %q rangeLayerMin (%d) must be <= rangeLayerMax (%d)", objID, compName, *lo, *hi)
		}
		if lo, hi := optionalIntField(raw, res, "rangeZMin"), optionalIntField(raw, res, "rangeZMax"); lo != nil && hi != nil && *lo > *hi {
			return fmt.Errorf("sceneformat: object %q component %q rangeZMin (%d) must be <= rangeZMax (%d)", objID, compName, *lo, *hi)
		}
		return nil
	}
	if compName == Occluder2DComponentName {
		shape := res["shape"].(string)
		if ver < Lights2DComponentVersion {
			if shape == "polyline" {
				return fmt.Errorf("sceneformat: object %q component %q shape %q requires version %d", objID, compName, "polyline", Lights2DComponentVersion)
			}
			for _, f := range occluder2DV2Fields {
				if _, present := raw[f]; present {
					return fmt.Errorf("sceneformat: object %q component %q field %q requires version %d", objID, compName, f, Lights2DComponentVersion)
				}
			}
		}
		if _, hasClosed := raw["closed"]; hasClosed {
			closed := res["closed"].(bool)
			if shape == "polyline" && closed {
				return fmt.Errorf("sceneformat: object %q component %q closed cannot be true when shape is %q", objID, compName, "polyline")
			}
			if !closed && shape != "polygon" && shape != "polyline" {
				return fmt.Errorf("sceneformat: object %q component %q closed: false is only valid for shape \"polygon\" or \"polyline\" (got %q)", objID, compName, shape)
			}
		}
	}
	return nil
}

func parseLightBlend(s string) lights2d.BlendMode {
	switch s {
	case "subtract":
		return lights2d.BlendSubtract
	case "mix":
		return lights2d.BlendMix
	default:
		return lights2d.BlendAdd
	}
}

func parseOccluderCullMode(s string) lights2d.CullMode {
	switch s {
	case "clockwise":
		return lights2d.CullClockwise
	case "counterClockwise":
		return lights2d.CullCounterClockwise
	default:
		return lights2d.CullDisabled
	}
}

func flipOccluderCullMode(c lights2d.CullMode) lights2d.CullMode {
	switch c {
	case lights2d.CullClockwise:
		return lights2d.CullCounterClockwise
	case lights2d.CullCounterClockwise:
		return lights2d.CullClockwise
	default:
		return c
	}
}

func applyLighting2DDoc(ls *lights2d.Scene, cfg *Lighting2DDoc) {
	if ls == nil || cfg == nil {
		return
	}
	ls.Mode = cfg.EffectiveMode()
	if cfg.BufferScale != nil {
		ls.BufferScale = *cfg.BufferScale
	}
	if op, ok := cfg.EffectiveLightComposite(); ok {
		ls.SetLightComposite(op)
	}
}

// Light2DDebug describes a resolved light2d component in local and world space for editor overlays and handles.
type Light2DDebug struct {
	Version        int
	Kind           string
	Color          core.Color
	Radius         float32
	WorldRadius    float32
	Intensity      float32
	Energy         float32
	MaxDistance    float32
	Falloff        float32
	Direction      float32
	Angle          float32
	Texture        string
	TextureScale   float32
	TextureOffsetX float32
	TextureOffsetY float32
	Blend          lights2d.BlendMode
	CastShadows    bool
	ShadowColor    core.Color
	ShadowSoftness float32
	Height         float32
	ItemMask       uint32
	ShadowMask     uint32
	RangeLayerMin  *int
	RangeLayerMax  *int
	RangeZMin      *int
	RangeZMax      *int
	Enabled        bool
	OffsetX        float32
	OffsetY        float32
	WorldX         float32
	WorldY         float32
	WorldAngle     float32
}

// Occluder2DDebug describes a resolved occluder2d component in local and world space for editor overlays and shape handles.
type Occluder2DDebug struct {
	Version    int
	Shape      string
	Width      float32
	Height     float32
	OffsetX    float32
	OffsetY    float32
	Points     [][2]float64
	Closed     bool
	CullMode   lights2d.CullMode
	Layer      string
	TileLayers []string
	// PhysicsLayer names the tileset physics layer whose collision shapes a tilemap occluder casts shadows from; empty uses the default collision shapes.
	PhysicsLayer string
	LightMask    uint32
	Enabled      bool
	// WorldVertices are the transformed polygon or polyline vertices in world space (for rect, polygon, and polyline shapes).
	WorldVertices []core.Point
	// mirrored records whether the world transform had negative determinant so
	// occludersFromDebug flips one-sided CullMode to keep the authored lit face.
	mirrored bool
}

// ExtractLight2D resolves a light2d component from o at world (or o's local transform when world is nil), returning the built *lights2d.Light (nil for kind: "directional") and debug metadata.
func ExtractLight2D(o *ObjectDoc, world *math2d.Affine) (*lights2d.Light, Light2DDebug, error) {
	l, _, dbg, err := ExtractLight2DWithResolver(o, world, nil)
	return l, dbg, err
}

// ExtractLight2DWithResolver resolves a light2d component from o at world (or o's local transform when world is nil), resolving optional cookie textures through resolver.
// For point and spot lights it returns (*lights2d.Light, nil, dbg, nil); for directional lights it returns (nil, *lights2d.DirectionalLight, dbg, nil).
func ExtractLight2DWithResolver(o *ObjectDoc, world *math2d.Affine, resolver ImageResolver) (*lights2d.Light, *lights2d.DirectionalLight, Light2DDebug, error) {
	if o == nil || len(o.Components) == 0 {
		return nil, nil, Light2DDebug{}, nil
	}
	raw, ok := o.Components[Light2DComponentName]
	if !ok {
		return nil, nil, Light2DDebug{}, nil
	}
	res, err := resolveLights2DComponent(o.ID, Light2DComponentName, raw)
	if err != nil {
		return nil, nil, Light2DDebug{}, err
	}
	colorStr := res["color"].(string)
	col, err := csscolor.Parse(colorStr)
	if err != nil {
		return nil, nil, Light2DDebug{}, fmt.Errorf("sceneformat: object %q component %q field \"color\" %q: %w", o.ID, Light2DComponentName, colorStr, err)
	}
	var shadowCol core.Color
	if scStr := res["shadowColor"].(string); scStr != "" {
		shadowCol, err = csscolor.Parse(scStr)
		if err != nil {
			return nil, nil, Light2DDebug{}, fmt.Errorf("sceneformat: object %q component %q field \"shadowColor\" %q: %w", o.ID, Light2DComponentName, scStr, err)
		}
	}

	m := o.LocalTransform()
	if world != nil {
		m = *world
	}
	ver := res["version"].(int)
	ox := float32(res["offsetX"].(float64))
	oy := float32(res["offsetY"].(float64))
	radius := float32(res["radius"].(float64))
	intensity := float32(res["intensity"].(float64))
	energy := float32(res["energy"].(float64))
	maxDistance := float32(res["maxDistance"].(float64))
	falloff := float32(res["falloff"].(float64))
	dir := float32(res["direction"].(float64))
	angle := float32(res["angle"].(float64))
	kind := res["kind"].(string)
	texPath := res["texture"].(string)
	texScale := float32(res["textureScale"].(float64))
	texOffX := float32(res["textureOffsetX"].(float64))
	texOffY := float32(res["textureOffsetY"].(float64))
	blend := parseLightBlend(res["blend"].(string))
	castShadows := res["castShadows"].(bool)
	shadowSoftness := float32(res["shadowSoftness"].(float64))
	height := float32(res["height"].(float64))
	itemMask := uint32(res["itemMask"].(int))
	shadowMask := uint32(res["shadowMask"].(int))
	rawMap, _ := raw.(map[string]any)
	rangeLayerMin := optionalIntField(rawMap, res, "rangeLayerMin")
	rangeLayerMax := optionalIntField(rawMap, res, "rangeLayerMax")
	rangeZMin := optionalIntField(rawMap, res, "rangeZMin")
	rangeZMax := optionalIntField(rawMap, res, "rangeZMax")
	enabled := res["enabled"].(bool)

	pos := m.TransformPoint(math2d.Vec2{X: ox, Y: oy})
	scaleX := math.Hypot(float64(m.A), float64(m.B))
	scaleY := math.Hypot(float64(m.C), float64(m.D))
	worldScale := float32(math.Max(scaleX, scaleY))
	if worldScale == 0 {
		worldScale = 1
	}
	worldRadius := radius * worldScale
	if math.IsNaN(float64(worldRadius)) || math.IsInf(float64(worldRadius), 0) {
		return nil, nil, Light2DDebug{}, fmt.Errorf("sceneformat: object %q component %q world radius overflows float32", o.ID, Light2DComponentName)
	}
	worldTexOffX := texOffX * worldScale
	worldTexOffY := texOffY * worldScale
	if !isFinite(worldTexOffX) || !isFinite(worldTexOffY) {
		return nil, nil, Light2DDebug{}, fmt.Errorf("sceneformat: object %q component %q textureOffset overflows float32", o.ID, Light2DComponentName)
	}

	sinD, cosD := math.Sincos(float64(dir))
	dirVec := m.TransformVector(math2d.Vec2{X: float32(cosD), Y: float32(sinD)})
	worldAngle := float32(math.Atan2(float64(dirVec.Y), float64(dirVec.X)))

	dbg := Light2DDebug{
		Version:        ver,
		Kind:           kind,
		Color:          col,
		Radius:         radius,
		WorldRadius:    worldRadius,
		Intensity:      intensity,
		Energy:         energy,
		MaxDistance:    maxDistance,
		Falloff:        falloff,
		Direction:      dir,
		Angle:          angle,
		Texture:        texPath,
		TextureScale:   texScale,
		TextureOffsetX: texOffX,
		TextureOffsetY: texOffY,
		Blend:          blend,
		CastShadows:    castShadows,
		ShadowColor:    shadowCol,
		ShadowSoftness: shadowSoftness,
		Height:         height,
		ItemMask:       itemMask,
		ShadowMask:     shadowMask,
		RangeLayerMin:  clonePtr(rangeLayerMin),
		RangeLayerMax:  clonePtr(rangeLayerMax),
		RangeZMin:      clonePtr(rangeZMin),
		RangeZMax:      clonePtr(rangeZMax),
		Enabled:        enabled,
		OffsetX:        ox,
		OffsetY:        oy,
		WorldX:         pos.X,
		WorldY:         pos.Y,
		WorldAngle:     worldAngle,
	}

	if kind == "directional" {
		effEnergy := energy
		if effEnergy <= 0 {
			effEnergy = intensity
		}
		dl := &lights2d.DirectionalLight{
			Angle:          worldAngle,
			Color:          col,
			Energy:         effEnergy,
			MaxDistance:    maxDistance,
			Blend:          blend,
			CastShadows:    castShadows,
			ShadowColor:    shadowCol,
			ShadowSoftness: shadowSoftness,
			Height:         height,
			ItemMask:       itemMask,
			ShadowMask:     shadowMask,
			RangeLayerMin:  clonePtr(rangeLayerMin),
			RangeLayerMax:  clonePtr(rangeLayerMax),
			RangeZMin:      clonePtr(rangeZMin),
			RangeZMax:      clonePtr(rangeZMax),
			Disabled:       !enabled,
		}
		return nil, dl, dbg, nil
	}

	var texSrc core.ImageSource
	if texPath != "" {
		texSrc, err = resolveMeshImage(resolver, texPath)
		if err != nil {
			return nil, nil, Light2DDebug{}, fmt.Errorf("sceneformat: object %q component %q texture %q: %w", o.ID, Light2DComponentName, texPath, err)
		}
	}

	l := &lights2d.Light{
		X:              pos.X,
		Y:              pos.Y,
		Radius:         worldRadius,
		Color:          col,
		Intensity:      intensity,
		Falloff:        falloff,
		CastShadows:    castShadows,
		Enabled:        enabled,
		Texture:        texSrc,
		TextureScale:   texScale * worldScale,
		TextureOffset:  core.Point{X: core.Points(worldTexOffX), Y: core.Points(worldTexOffY)},
		Blend:          blend,
		ShadowColor:    shadowCol,
		ShadowSoftness: shadowSoftness * worldScale,
		Height:         height,
		ItemMask:       itemMask,
		ShadowMask:     shadowMask,
		RangeLayerMin:  clonePtr(rangeLayerMin),
		RangeLayerMax:  clonePtr(rangeLayerMax),
		RangeZMin:      clonePtr(rangeZMin),
		RangeZMax:      clonePtr(rangeZMax),
	}
	if kind == "spot" {
		l.ConeAngle = worldAngle
		l.ConeSpread = angle
	} else if texPath != "" {
		l.ConeAngle = worldAngle
	}
	return l, nil, dbg, nil
}

// ExtractOccluder2D resolves an occluder2d component from o at world (or o's local transform when world is nil).
func ExtractOccluder2D(o *ObjectDoc, world *math2d.Affine) (Occluder2DDebug, bool, error) {
	if o == nil || len(o.Components) == 0 {
		return Occluder2DDebug{}, false, nil
	}
	raw, ok := o.Components[Occluder2DComponentName]
	if !ok {
		return Occluder2DDebug{}, false, nil
	}
	res, err := resolveLights2DComponent(o.ID, Occluder2DComponentName, raw)
	if err != nil {
		return Occluder2DDebug{}, false, err
	}
	m := o.LocalTransform()
	if world != nil {
		m = *world
	}
	ver := res["version"].(int)
	shape := res["shape"].(string)
	w := float32(res["width"].(float64))
	h := float32(res["height"].(float64))
	ox := float32(res["offsetX"].(float64))
	oy := float32(res["offsetY"].(float64))
	pts, _ := res["points"].([][2]float64)
	closed := res["closed"].(bool)
	if shape == "polyline" {
		closed = false
	}
	cullMode := parseOccluderCullMode(res["cullMode"].(string))
	layer := res["layer"].(string)
	tileLayers, _ := res["tileLayers"].([]string)
	physicsLayer := res["physicsLayer"].(string)
	lightMask := uint32(res["lightMask"].(int))
	enabled := res["enabled"].(bool)

	dbg := Occluder2DDebug{
		Version:      ver,
		Shape:        shape,
		Width:        w,
		Height:       h,
		OffsetX:      ox,
		OffsetY:      oy,
		Points:       slices.Clone(pts),
		Closed:       closed,
		CullMode:     cullMode,
		Layer:        layer,
		TileLayers:   slices.Clone(tileLayers),
		PhysicsLayer: physicsLayer,
		LightMask:    lightMask,
		Enabled:      enabled,
		mirrored:     shape != "tilemap" && (m.A*m.D-m.B*m.C < 0),
	}
	switch shape {
	case "rect":
		if w > 0 && h > 0 {
			hw, hh := w*0.5, h*0.5
			local := [4]math2d.Vec2{
				{X: ox - hw, Y: oy - hh},
				{X: ox + hw, Y: oy - hh},
				{X: ox + hw, Y: oy + hh},
				{X: ox - hw, Y: oy + hh},
			}
			dbg.WorldVertices = make([]core.Point, 4)
			for i, lp := range local {
				wp := m.TransformPoint(lp)
				dbg.WorldVertices[i] = core.Point{X: core.Points(wp.X), Y: core.Points(wp.Y)}
			}
		}
	case "polygon", "polyline":
		if len(pts) > 0 {
			dbg.WorldVertices = make([]core.Point, len(pts))
			for i, lp := range pts {
				wp := m.TransformPoint(math2d.Vec2{X: ox + float32(lp[0]), Y: oy + float32(lp[1])})
				dbg.WorldVertices[i] = core.Point{X: core.Points(wp.X), Y: core.Points(wp.Y)}
			}
		}
	}
	return dbg, true, nil
}

func occludersFromDebug(occ Occluder2DDebug, scene *BuiltScene, layer *BuiltLayer) []lights2d.Occluder {
	switch occ.Shape {
	case "rect", "polygon", "polyline":
		if len(occ.WorldVertices) < 2 {
			return nil
		}
		var po lights2d.Occluder
		if occ.Shape == "polyline" || !occ.Closed {
			po = lights2d.PolylineOccluder(occ.WorldVertices...)
		} else {
			po = lights2d.PolygonOccluder(occ.WorldVertices...)
		}
		po.LightMask = occ.LightMask
		if occ.mirrored {
			po.CullMode = flipOccluderCullMode(occ.CullMode)
		} else {
			po.CullMode = occ.CullMode
		}
		return []lights2d.Occluder{po}
	case "tilemap":
		return appendTilemapOccluders(nil, scene, layer, occ.Layer, occ.TileLayers, occ.PhysicsLayer, occ.LightMask, occ.CullMode)
	default:
		return nil
	}
}

// BuildLights2D constructs a *lights2d.Scene from a BuiltScene's AmbientColor, lighting2d configuration, built-in light2d and occluder2d components on visible world-space layers, and any tilemap collision occluders referenced by occluder2d (shape: "tilemap").
// It returns (nil, nil) when the scene declares no ambientColor, no lighting2d, no light2d components, and no occluder2d components.
func BuildLights2D(scene *BuiltScene) (*lights2d.Scene, error) {
	ls, _, _, _, err := buildLights2DTracked(scene, nil)
	return ls, err
}

func buildLights2DTracked(scene *BuiltScene, resolver AssetResolver) (*lights2d.Scene, map[string]*lights2d.Light, map[string]*lights2d.DirectionalLight, []string, error) {
	if scene == nil {
		return nil, nil, nil, nil, nil
	}
	if resolver == nil {
		resolver = scene.lightResolver
	}
	ir, _ := resolver.(ImageResolver)

	ls := &lights2d.Scene{}
	var lightByObj map[string]*lights2d.Light
	var dirLightByObj map[string]*lights2d.DirectionalLight
	var occluderOwner []string
	hasAny := false
	if scene.HasAmbient {
		ls.Ambient = scene.AmbientColor
		hasAny = true
	}
	if scene.Doc != nil && scene.Doc.Lighting2D != nil {
		applyLighting2DDoc(ls, scene.Doc.Lighting2D)
		hasAny = true
	}

	var walk func(layer *BuiltLayer, objs []*BuiltObject) error
	walk = func(layer *BuiltLayer, objs []*BuiltObject) error {
		for _, bo := range objs {
			if !bo.Active() || bo.Doc == nil {
				continue
			}
			if _, hasLight := bo.Doc.Components[Light2DComponentName]; hasLight {
				l, dl, _, err := ExtractLight2DWithResolver(bo.Doc, &bo.World, ir)
				if err != nil {
					return err
				}
				if l != nil {
					ls.Lights = append(ls.Lights, l)
					if lightByObj == nil {
						lightByObj = make(map[string]*lights2d.Light)
					}
					lightByObj[bo.ID] = l
					hasAny = true
				}
				if dl != nil {
					ls.DirectionalLights = append(ls.DirectionalLights, dl)
					if dirLightByObj == nil {
						dirLightByObj = make(map[string]*lights2d.DirectionalLight)
					}
					dirLightByObj[bo.ID] = dl
					hasAny = true
				}
			}
			if _, hasOcc := bo.Doc.Components[Occluder2DComponentName]; hasOcc {
				occ, ok, err := ExtractOccluder2D(bo.Doc, &bo.World)
				if err != nil {
					return err
				}
				if ok {
					hasAny = true
					if occ.Enabled && occ.LightMask != 0 {
						before := len(ls.Occluders)
						if builtOccs := occludersFromDebug(occ, scene, layer); len(builtOccs) > 0 {
							ls.Occluders = append(ls.Occluders, builtOccs...)
						}
						for k := before; k < len(ls.Occluders); k++ {
							occluderOwner = append(occluderOwner, bo.ID)
						}
					}
				}
			}
			if len(bo.Children) > 0 {
				if err := walk(layer, bo.Children); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for _, layer := range scene.Layers {
		if !layer.Visible || layer.Space != SpaceWorld {
			continue
		}
		if err := walk(layer, layer.Objects); err != nil {
			return nil, nil, nil, nil, err
		}
	}

	if !hasAny {
		return nil, nil, nil, nil, nil
	}
	return ls, lightByObj, dirLightByObj, occluderOwner, nil
}

func (s *BuiltScene) ensureLights2D() *lights2d.Scene {
	if s.Lights2D != nil {
		return s.Lights2D
	}
	if s.lights2DSpare != nil {
		ls := s.lights2DSpare
		s.lights2DSpare = nil
		lights := ls.Lights[:0]
		dirs := ls.DirectionalLights[:0]
		occs := ls.Occluders[:0]
		*ls = lights2d.Scene{
			Lights:            lights,
			DirectionalLights: dirs,
			Occluders:         occs,
		}
		if s.HasAmbient {
			ls.Ambient = s.AmbientColor
		}
		if s.Doc != nil && s.Doc.Lighting2D != nil {
			applyLighting2DDoc(ls, s.Doc.Lighting2D)
			s.appliedLighting2D = s.Doc.Lighting2D.Clone()
		} else {
			s.appliedLighting2D = nil
		}
		s.Lights2D = ls
		return ls
	}
	ls := &lights2d.Scene{}
	if s.HasAmbient {
		ls.Ambient = s.AmbientColor
	}
	if s.Doc != nil && s.Doc.Lighting2D != nil {
		applyLighting2DDoc(ls, s.Doc.Lighting2D)
		s.appliedLighting2D = s.Doc.Lighting2D.Clone()
	}
	s.Lights2D = ls
	return ls
}

func (s *BuiltScene) registerLight2D(objID string, l *lights2d.Light) {
	if l == nil {
		return
	}
	ls := s.ensureLights2D()
	ls.Lights = append(ls.Lights, l)
	if s.lightByObj == nil {
		s.lightByObj = make(map[string]*lights2d.Light)
	}
	s.lightByObj[objID] = l
}

func (s *BuiltScene) registerDirectionalLight2D(objID string, dl *lights2d.DirectionalLight) {
	if dl == nil {
		return
	}
	ls := s.ensureLights2D()
	ls.DirectionalLights = append(ls.DirectionalLights, dl)
	if s.dirLightByObj == nil {
		s.dirLightByObj = make(map[string]*lights2d.DirectionalLight)
	}
	s.dirLightByObj[objID] = dl
}

func (s *BuiltScene) registerOccluders2D(objID string, occs []lights2d.Occluder) {
	if len(occs) == 0 {
		return
	}
	ls := s.ensureLights2D()
	// Keep occluderOwner aligned if caller mutated Lights2D.Occluders directly.
	if len(s.occluderOwner) != len(ls.Occluders) {
		s.occluderOwner = make([]string, len(ls.Occluders))
	}
	ls.Occluders = append(ls.Occluders, occs...)
	for range occs {
		s.occluderOwner = append(s.occluderOwner, objID)
	}
}

func (s *BuiltScene) removeObjectLights2D(objID string) {
	if s == nil || s.Lights2D == nil {
		return
	}
	changed := false
	if l, ok := s.lightByObj[objID]; ok {
		delete(s.lightByObj, objID)
		lights := s.Lights2D.Lights
		for i, existing := range lights {
			if existing == l {
				copy(lights[i:], lights[i+1:])
				lights[len(lights)-1] = nil
				s.Lights2D.Lights = lights[:len(lights)-1]
				changed = true
				break
			}
		}
	}
	if dl, ok := s.dirLightByObj[objID]; ok {
		delete(s.dirLightByObj, objID)
		dls := s.Lights2D.DirectionalLights
		for i, existing := range dls {
			if existing == dl {
				copy(dls[i:], dls[i+1:])
				dls[len(dls)-1] = nil
				s.Lights2D.DirectionalLights = dls[:len(dls)-1]
				changed = true
				break
			}
		}
	}
	if len(s.occluderOwner) > 0 && len(s.occluderOwner) == len(s.Lights2D.Occluders) {
		occs := s.Lights2D.Occluders
		owners := s.occluderOwner
		dst := 0
		for i, owner := range owners {
			if owner == objID {
				changed = true
				continue
			}
			if dst != i {
				occs[dst] = occs[i]
				owners[dst] = owners[i]
			}
			dst++
		}
		if dst < len(occs) {
			clear(occs[dst:])
			clear(owners[dst:])
			s.Lights2D.Occluders = occs[:dst]
			s.occluderOwner = owners[:dst]
		}
	}
	hasDocLighting := s.Doc != nil && s.Doc.Lighting2D != nil
	if changed && !s.HasAmbient && !hasDocLighting && len(s.Lights2D.Lights) == 0 && len(s.Lights2D.DirectionalLights) == 0 && len(s.Lights2D.Occluders) == 0 {
		// Recycle the empty scene struct so subsequent pooled spawns incur 0 allocations.
		s.lights2DSpare = s.Lights2D
		s.Lights2D = nil
	}
}

func appendTilemapOccluders(dst []lights2d.Occluder, scene *BuiltScene, currentLayer *BuiltLayer, layerName string, tileLayers []string, physicsLayer string, lightMask uint32, cullMode lights2d.CullMode) []lights2d.Occluder {
	opts := tileshape.Options{LayerNames: tileLayers, PhysicsLayer: physicsLayer}
	before := len(dst)
	if layerName != "" {
		if target := scene.Layer(layerName); target != nil && target.Map != nil {
			v := tileshape.New(target.Map, opts)
			dst = append(dst, v.Occluders()...)
		}
	} else if currentLayer != nil && currentLayer.Map != nil {
		v := tileshape.New(currentLayer.Map, opts)
		dst = append(dst, v.Occluders()...)
	} else {
		for _, l := range scene.Layers {
			if l.Visible && l.Space == SpaceWorld && l.Map != nil {
				v := tileshape.New(l.Map, opts)
				dst = append(dst, v.Occluders()...)
			}
		}
	}
	for i := before; i < len(dst); i++ {
		if lightMask != 0 {
			dst[i].LightMask = lightMask
		}
		dst[i].CullMode = cullMode
	}
	return dst
}

// SyncLights2D rebuilds s.Lights2D from the scene's current object transforms, component values, ambient color, lighting2d config, and tilemaps.
// When SceneDoc.Lighting2D is unchanged since the last build/sync, SyncLights2D preserves any runtime Go overrides to Mode, BufferScale, LightComposite, and DisableShadows; when SceneDoc.Lighting2D changed, it applies the updated document settings while still preserving DisableShadows.
func (s *BuiltScene) SyncLights2D() error {
	if s == nil {
		return nil
	}
	var prevMode lights2d.Mode
	var prevBufScale float32
	var prevComp core.CompositeOp
	var prevCompExplicit bool
	var prevDisable bool
	hadPrev := s.Lights2D != nil
	if hadPrev {
		prevMode = s.Lights2D.Mode
		prevBufScale = s.Lights2D.BufferScale
		prevComp = s.Lights2D.LightComposite
		prevCompExplicit = prevComp == 0 && s.Lights2D.EffectiveLightComposite() == core.CompositeSourceOver
		prevDisable = s.Lights2D.DisableShadows
	}
	var docCfg *Lighting2DDoc
	if s.Doc != nil {
		docCfg = s.Doc.Lighting2D
	}
	docCfgChanged := !lighting2DEqual(docCfg, s.appliedLighting2D)
	next, lightByObj, dirLightByObj, occluderOwner, err := buildLights2DTracked(s, s.lightResolver)
	if err != nil {
		return err
	}
	if next != nil {
		if hadPrev && !docCfgChanged {
			next.Mode = prevMode
			next.BufferScale = prevBufScale
			if prevCompExplicit {
				next.SetLightComposite(core.CompositeSourceOver)
			} else {
				next.LightComposite = prevComp
			}
		}
		if hadPrev {
			next.DisableShadows = prevDisable
		}
	}
	s.Lights2D = next
	s.appliedLighting2D = docCfg.Clone()
	s.lightByObj = lightByObj
	s.dirLightByObj = dirLightByObj
	s.occluderOwner = occluderOwner
	return nil
}

func (s *BuiltScene) drawLights2D(d *core.Drawing, vw, vh float32) {
	s.drawLights2DMaskRange(d, vw, vh, ^uint32(0), lights2d.RangeFilter{})
}

func (s *BuiltScene) drawLights2DMask(d *core.Drawing, vw, vh float32, itemMask uint32) {
	s.drawLights2DMaskRange(d, vw, vh, itemMask, lights2d.RangeFilter{})
}

func (s *BuiltScene) drawLights2DMaskRange(d *core.Drawing, vw, vh float32, itemMask uint32, rf lights2d.RangeFilter) {
	if s == nil || s.Lights2D == nil || d == nil || itemMask == 0 {
		return
	}
	bounds, ok := s.lights2DWorldBounds(vw, vh)
	if !ok {
		return
	}
	hasRange := rf.HasLayer || rf.HasZ
	drawPass := func() {
		if hasRange {
			s.Lights2D.DrawMaskRange(d, bounds, itemMask, rf)
		} else if itemMask == ^uint32(0) {
			s.Lights2D.Draw(d, bounds)
		} else {
			s.Lights2D.DrawMask(d, bounds, itemMask)
		}
	}
	if s.Camera == nil {
		drawPass()
		return
	}
	cam := s.Camera
	zoom := cam.EffectiveZoom()
	cx, cy := vw/2, vh/2
	camX, camY := clampCamera(cam.X, cam.Y, vw, vh, zoom, cam.Bounds)
	if zoom == 1 && cam.Rotation == 0 && cx-camX == 0 && cy-camY == 0 {
		drawPass()
		return
	}
	d.Save()
	if zoom == 1 && cam.Rotation == 0 {
		d.Translate(cx-camX, cy-camY)
	} else {
		if cx != 0 || cy != 0 {
			d.Translate(cx, cy)
		}
		if zoom != 1 {
			d.Scale(zoom, zoom)
		}
		if cam.Rotation != 0 {
			d.Rotate(-cam.Rotation)
		}
		if camX != 0 || camY != 0 {
			d.Translate(-camX, -camY)
		}
	}
	drawPass()
	d.Restore()
}

func (s *BuiltScene) lights2DWorldBounds(vw, vh float32) (core.Bounds, bool) {
	if s.Lights2DBounds != nil {
		b := *s.Lights2DBounds
		return b, b.Size.Width > 0 && b.Size.Height > 0
	}
	if vw > 0 && vh > 0 {
		if s.Camera == nil {
			return core.Bounds{
				Size: core.Size{Width: core.Points(vw), Height: core.Points(vh)},
			}, true
		}
		cam := s.Camera
		zoom := cam.EffectiveZoom()
		if zoom <= 0 {
			zoom = 1
		}
		cx, cy := vw/2, vh/2
		camX, camY := clampCamera(cam.X, cam.Y, vw, vh, zoom, cam.Bounds)
		sinR, cosR := math.Sincos(float64(cam.Rotation))
		toWorld := func(sx, sy float32) (float32, float32) {
			rx := (sx - cx) / zoom
			ry := (sy - cy) / zoom
			if cam.Rotation == 0 {
				return camX + rx, camY + ry
			}
			wx := camX + float32(float64(rx)*cosR-float64(ry)*sinR)
			wy := camY + float32(float64(rx)*sinR+float64(ry)*cosR)
			return wx, wy
		}
		corners := [4][2]float32{{0, 0}, {vw, 0}, {vw, vh}, {0, vh}}
		minX, minY := toWorld(corners[0][0], corners[0][1])
		maxX, maxY := minX, minY
		for _, c := range corners[1:] {
			wx, wy := toWorld(c[0], c[1])
			minX, maxX = min(minX, wx), max(maxX, wx)
			minY, maxY = min(minY, wy), max(maxY, wy)
		}
		return core.Bounds{
			Origin: core.Point{X: core.Points(minX), Y: core.Points(minY)},
			Size:   core.Size{Width: core.Points(maxX - minX), Height: core.Points(maxY - minY)},
		}, maxX > minX && maxY > minY
	}
	// Fallback when virtual viewport size is 0: bound by all lights and occluder vertices.
	have := false
	var minX, minY, maxX, maxY float32
	addPt := func(x, y float32) {
		if !have {
			minX, maxX, minY, maxY = x, x, y, y
			have = true
			return
		}
		minX, maxX = min(minX, x), max(maxX, x)
		minY, maxY = min(minY, y), max(maxY, y)
	}
	for _, l := range s.Lights2D.Lights {
		if l == nil {
			continue
		}
		reach := l.Radius
		if !l.Texture.Empty() {
			scale := l.TextureScale
			if !isFinite(scale) || scale <= 0 {
				scale = 1
			}
			var tw, th float32
			if l.Texture.Size.Width > 0 && l.Texture.Size.Height > 0 {
				tw, th = float32(l.Texture.Size.Width)*scale, float32(l.Texture.Size.Height)*scale
			} else if l.Texture.Pixels != nil && !l.Texture.Pixels.Rect.Empty() {
				tw, th = float32(l.Texture.Pixels.Rect.Dx())*scale, float32(l.Texture.Pixels.Rect.Dy())*scale
			}
			if tw > 0 && th > 0 {
				tx, ty := float32(l.TextureOffset.X), float32(l.TextureOffset.Y)
				if !isFinite(tx) {
					tx = 0
				}
				if !isFinite(ty) {
					ty = 0
				}
				hd := float32(math.Hypot(math.Abs(float64(tx))+float64(tw)*0.5, math.Abs(float64(ty))+float64(th)*0.5))
				if isFinite(hd) && hd > reach {
					reach = hd
				}
			}
		}
		addPt(l.X-reach, l.Y-reach)
		addPt(l.X+reach, l.Y+reach)
	}
	for _, occ := range s.Lights2D.Occluders {
		for _, p := range occ.Vertices {
			addPt(float32(p.X), float32(p.Y))
		}
		for _, seg := range occ.Segments {
			addPt(float32(seg.A.X), float32(seg.A.Y))
			addPt(float32(seg.B.X), float32(seg.B.Y))
		}
	}
	if !have || maxX <= minX || maxY <= minY {
		return core.Bounds{}, false
	}
	return core.Bounds{
		Origin: core.Point{X: core.Points(minX), Y: core.Points(minY)},
		Size:   core.Size{Width: core.Points(maxX - minX), Height: core.Points(maxY - minY)},
	}, true
}
