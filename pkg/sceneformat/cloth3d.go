package sceneformat

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

const (
	// Cloth3DComponentName is the built-in 3D XPBD cloth component.
	Cloth3DComponentName = "cloth3d"
	// MaxCloth3DSubdivisions is the inclusive upper bound on cloth3d cols and rows.
	MaxCloth3DSubdivisions = 128
	// DefaultCloth3DRate is the default fixed simulation rate in Hz for cloth3d.
	DefaultCloth3DRate = 60.0
	// DefaultCloth3DParticleRadius is the default collision particle radius in meters for cloth3d.
	DefaultCloth3DParticleRadius = 0.04
	// DefaultCloth3DBendCompliance is the default dihedral bending compliance for cloth3d.
	DefaultCloth3DBendCompliance = 0.01
	// DefaultCloth3DFriction is the default Coulomb friction coefficient for cloth3d.
	DefaultCloth3DFriction = 0.4
	// DefaultCloth3DDamping is the default linear velocity damping per second for cloth3d, matching physics3d.NewSoftWorld.
	DefaultCloth3DDamping = 0.02
	// DefaultCloth3DTurbulenceFrequency is the default cloth3d gust frequency in Hz.
	DefaultCloth3DTurbulenceFrequency = 1.0
)

var cloth3DPinNames = []string{
	"topLeft",
	"topRight",
	"bottomLeft",
	"bottomRight",
	"top",
	"bottom",
	"left",
	"right",
}

// Cloth3DPinNames returns the valid pin identifiers accepted by cloth3d.pins in canonical order.
func Cloth3DPinNames() []string {
	return slices.Clone(cloth3DPinNames)
}

// Cloth3DComponent returns the ComponentType schema for the built-in "cloth3d" component.
func Cloth3DComponent() ComponentType {
	return ComponentType{
		Name: Cloth3DComponentName,
		Doc:  "3D XPBD cloth that simulates deterministically and draws as a double-sided deforming mesh: a grid centered in the object's local XZ plane (row 0 on -Z, column 0 on -X), or with mesh, the mesh of a drawing node, which follows its skin through per-vertex max distances and backstops.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "width", Kind: FieldFloat, Default: 1.0, ExclusiveMin: Float64(0), Step: 0.1, Doc: "Cloth extent along local X in meters (> 0)."},
			{Name: "height", Kind: FieldFloat, Default: 1.0, ExclusiveMin: Float64(0), Step: 0.1, Doc: "Cloth extent along local Z in meters (> 0)."},
			{Name: "cols", Kind: FieldInt, Default: 8, Min: Float64(1), Max: Float64(MaxCloth3DSubdivisions), Step: 1, Doc: "Number of quad columns along local X (1..128; creates cols+1 vertices)."},
			{Name: "rows", Kind: FieldInt, Default: 8, Min: Float64(1), Max: Float64(MaxCloth3DSubdivisions), Step: 1, Doc: "Number of quad rows along local Z (1..128; creates rows+1 vertices)."},
			{Name: "mass", Kind: FieldFloat, Default: 1.0, ExclusiveMin: Float64(0), Step: 0.1, Doc: "Total cloth mass in kilograms (> 0)."},
			{Name: "particleRadius", Kind: FieldFloat, Default: DefaultCloth3DParticleRadius, ExclusiveMin: Float64(0), Step: 0.01, Doc: "Particle collision radius in meters (> 0)."},
			{Name: "stretchCompliance", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.001, Doc: "Structural and shear distance-constraint compliance (>= 0)."},
			{Name: "bendCompliance", Kind: FieldFloat, Default: DefaultCloth3DBendCompliance, Min: Float64(0), Step: 0.005, Doc: "Dihedral bending constraint compliance (>= 0)."},
			{Name: "selfContact", Kind: FieldBool, Default: false, Doc: "Separate non-neighbor cloth particles using particleRadius."},
			{Name: "sweptSelfContact", Kind: FieldBool, Default: false, Doc: "Enable self-contact along particle paths within each substep."},
			{Name: "contactGroup", Kind: FieldString, Default: "", Doc: "Share a mesh-contact solver with cloths of the same nonempty name, using the highest rate, substeps and iterations."},
			{Name: "meshSelfContact", Kind: FieldBool, Default: false, Doc: "Enable swept particles and continuous vertex-face and edge-edge contact on the cloth grid."},
			{Name: "disableBending", Kind: FieldBool, Default: false, Doc: "When true, omits dihedral bending constraints."},
			{Name: "pins", Kind: FieldStringList, Enum: cloth3DPinNames, Doc: `Pinned corners or edges: "topLeft", "topRight", "bottomLeft", "bottomRight", "top", "bottom", "left", "right".`},
			{Name: "mesh", Kind: FieldString, Default: "", Doc: `Drawing node whose one triangle primitive the cloth simulates instead of a grid: a scene object ID or "<objectID>/<glTF node name>". Vertices at the same rest position share a particle; width, height, cols, rows and pins do not apply.`},
			{Name: "maxDistanceAttribute", Kind: FieldString, Default: "", Doc: `Mesh cloth vertex attribute giving each vertex's max distance from its skinned position: "COLOR_0.r" (or .g, .b, .a), or an underscore attribute such as "_MAX_DISTANCE" with an optional .x, .y, .z or .w component. 0 keeps a vertex skinned; empty leaves every vertex free.`},
			{Name: "maxDistanceScale", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.01, Doc: "Meters of max distance per unit of maxDistanceAttribute (>= 0)."},
			{Name: "backstopAttribute", Kind: FieldString, Default: "", Doc: "Mesh cloth vertex attribute, written like maxDistanceAttribute, giving how far behind its skinned position, against the skinned normal, a vertex may move; empty disables the backstop."},
			{Name: "backstopScale", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.01, Doc: "Meters of backstop distance per unit of backstopAttribute (>= 0)."},
			{Name: "friction", Kind: FieldFloat, Default: DefaultCloth3DFriction, Min: Float64(0), Step: 0.05, Doc: "Coulomb friction coefficient against static colliders (>= 0)."},
			{Name: "layer", Kind: FieldString, Default: "", Doc: "Named collision layer declared in game.yaml physics.layers (empty matches all)."},
			{Name: "mask", Kind: FieldStringList, Doc: "Named collision layers this cloth collides with (empty matches all)."},
			{Name: "substeps", Kind: FieldInt, Default: physics3d.DefaultSoftSubsteps, Min: Float64(1), Step: 1, Doc: "XPBD substeps per simulation step (>= 1)."},
			{Name: "iterations", Kind: FieldInt, Default: physics3d.DefaultSoftIterations, Min: Float64(1), Step: 1, Doc: "XPBD constraint solver iterations per substep (>= 1)."},
			{Name: "wind", Kind: FieldVec3, Default: [3]float64{0, 0, 0}, Doc: "World-space wind [x, y, z]: a constant acceleration in meters per second squared, or the air velocity in meters per second when drag or lift is positive."},
			{Name: "drag", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Aerodynamic drag coefficient (>= 0). When drag or lift is positive, each triangle is pushed along its normal by the wind relative to its own velocity, so a sheet facing the wind gets more force than one edge-on to it."},
			{Name: "lift", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Aerodynamic lift coefficient (>= 0) for the force across the relative wind."},
			{Name: "turbulence", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Largest per-axis gust added to wind, in wind's units (>= 0; 0 disables gusts)."},
			{Name: "turbulenceFrequency", Kind: FieldFloat, Default: DefaultCloth3DTurbulenceFrequency, ExclusiveMin: Float64(0), Step: 0.1, Doc: "Typical gust frequency in Hz (> 0)."},
			{Name: "seed", Kind: FieldInt, Default: 0, Min: Float64(0), Step: 1, Doc: "Gust pattern seed (>= 0)."},
			{Name: "damping", Kind: FieldFloat, Default: DefaultCloth3DDamping, Min: Float64(0), Step: 0.01, Doc: "Linear velocity damping per second for this sheet (>= 0)."},
			{Name: "rate", Kind: FieldFloat, Default: DefaultCloth3DRate, ExclusiveMin: Float64(0), Step: 1, Doc: "Fixed simulation step rate in Hz (> 0)."},
		},
	}
}

// Cloth3DConfig is the resolved runtime configuration of a cloth3d component.
type Cloth3DConfig struct {
	Width, Height     float32
	Cols, Rows        int
	Mass              float32
	ParticleRadius    float32
	StretchCompliance float32
	BendCompliance    float32
	SelfContact       bool
	SweptSelfContact  bool
	MeshSelfContact   bool
	ContactGroup      string
	DisableBending    bool
	Pins              []string
	Friction          float32
	Layer             physics3d.LayerMask
	Mask              physics3d.LayerMask
	Substeps          int
	Iterations        int
	// Wind is an acceleration in m/s², or the air velocity in m/s when drag or lift is positive.
	Wind                physics3d.Vec3
	Drag                float32
	Lift                float32
	Turbulence          float32
	TurbulenceFrequency float32
	Seed                uint64
	Damping             float32
	Rate                float64
	// Mesh is the node path of the drawing node a mesh cloth simulates, or empty for a grid cloth.
	Mesh string
	// MaxDistanceAttribute and BackstopAttribute are the vertex attribute selectors of a mesh cloth (see ParseCloth3DVertexAttribute), empty when unused.
	MaxDistanceAttribute string
	BackstopAttribute    string
	// MaxDistanceScale and BackstopScale convert attribute values to meters.
	MaxDistanceScale float32
	BackstopScale    float32
}

// cloth3DGridFields are the fields that shape a grid cloth and so cannot be written with mesh.
var cloth3DGridFields = []string{"width", "height", "cols", "rows", "pins"}

// cloth3DMeshFields are the fields that read a mesh cloth's vertices and so need mesh.
var cloth3DMeshFields = []string{"maxDistanceAttribute", "maxDistanceScale", "backstopAttribute", "backstopScale"}

// cloth3DFieldConflict returns the first field of m that does not apply to the kind of cloth m declares, with the reason, or "" when every field applies. A field left at its default is no conflict: the editor writes every field at its default when it adds the component.
func cloth3DFieldConflict(m map[string]any) (string, string) {
	ct := Cloth3DComponent()
	mesh, _ := m["mesh"].(string)
	if mesh != "" {
		for _, k := range cloth3DGridFields {
			if cloth3DFieldSet(&ct, m, k) {
				return k, fmt.Sprintf("shapes a grid cloth and does not apply with mesh %q; remove it", mesh)
			}
		}
		return "", ""
	}
	for _, k := range cloth3DMeshFields {
		if cloth3DFieldSet(&ct, m, k) {
			return k, "reads the vertices of a mesh cloth and needs mesh"
		}
	}
	return "", ""
}

// cloth3DFieldSet reports whether m gives field k of ct a value other than its default; an empty pins list counts as the default.
func cloth3DFieldSet(ct *ComponentType, m map[string]any, k string) bool {
	v, has := m[k]
	if !has || v == nil {
		return false
	}
	if k == "pins" {
		switch xs := v.(type) {
		case []string:
			return len(xs) > 0
		case []any:
			return len(xs) > 0
		}
		return true
	}
	f, _ := ct.Field(k)
	norm, msg := f.check(v)
	if msg != "" {
		return true
	}
	def, _ := f.check(f.Default)
	return norm != def
}

// prefixClothMeshRefs prefixes cloth3d mesh references that name an object of an instanced scene, as a scene object ID or "<objectID>/<glTF node name>", when the scene is expanded under prefix. A reference whose object part is not in instIDs names an outer object and stays as written.
func prefixClothMeshRefs(objs []ObjectDoc, prefix string, instIDs map[string]struct{}) {
	if prefix == "" || len(instIDs) == 0 {
		return
	}
	WalkObjects(objs, func(o, _ *ObjectDoc) bool {
		m, ok := o.Components[Cloth3DComponentName].(map[string]any)
		if !ok {
			return true
		}
		mesh, _ := m["mesh"].(string)
		if mesh != "" && clothMeshNamesObjectIn(mesh, instIDs) {
			m["mesh"] = prefix + "/" + mesh
		}
		return true
	})
}

// clothMeshNamesObjectIn reports whether mesh is an ID in ids or starts with "<id>/" for an ID in ids. Object IDs of nested instances contain '/' themselves, so every '/' is tried as the end of the object part.
func clothMeshNamesObjectIn(mesh string, ids map[string]struct{}) bool {
	if _, ok := ids[mesh]; ok {
		return true
	}
	for i := len(mesh) - 1; i > 0; i-- {
		if mesh[i] != '/' {
			continue
		}
		if _, ok := ids[mesh[:i]]; ok {
			return true
		}
	}
	return false
}

// ParseCloth3DVertexAttribute splits a cloth3d maxDistanceAttribute or backstopAttribute selector into the glTF vertex attribute it names, "COLOR_0" or an application-specific attribute starting with an underscore, and the component it reads (0 to 3). COLOR_0 needs a channel (.r, .g, .b or .a); an underscore attribute reads .x, .y, .z or .w, or its first component without one.
func ParseCloth3DVertexAttribute(sel string) (name string, component int, err error) {
	name, suffix := sel, ""
	if i := strings.LastIndexByte(sel, '.'); i >= 0 {
		name, suffix = sel[:i], sel[i+1:]
	}
	switch {
	case name == "COLOR_0":
		component = strings.Index("rgba", suffix)
		if len(suffix) != 1 || component < 0 {
			return "", 0, fmt.Errorf("vertex attribute %q must name a COLOR_0 channel: COLOR_0.r, COLOR_0.g, COLOR_0.b or COLOR_0.a", sel)
		}
		return name, component, nil
	case len(name) > 1 && name[0] == '_':
		if !strings.Contains(sel, ".") {
			return name, 0, nil
		}
		component = strings.Index("xyzw", suffix)
		if len(suffix) != 1 || component < 0 {
			return "", 0, fmt.Errorf("vertex attribute %q must end in .x, .y, .z or .w, or name no component", sel)
		}
		return name, component, nil
	default:
		return "", 0, fmt.Errorf("vertex attribute %q must be COLOR_0.<r|g|b|a> or an underscore attribute such as _MAX_DISTANCE", sel)
	}
}

// ResolveCloth3D validates and resolves raw (the map stored under ObjectDoc.Components["cloth3d"])
// into a typed Cloth3DConfig with all defaults applied and named layer/mask resolved against layers.
func ResolveCloth3D(objID string, raw any, layers *PhysicsLayerTable) (Cloth3DConfig, error) {
	resolved, err := resolvePhysicsComponent(objID, Cloth3DComponentName, raw)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	layerMask, maskBits, err := resolveLayerMask3D(objID, Cloth3DComponentName, resolved, layers)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	wind := resolved["wind"].([3]float64)
	pins, _ := resolved["pins"].([]string)
	for i, w := range wind {
		if msg := checkClothFloat32(w, false); msg != "" {
			return Cloth3DConfig{}, fmt.Errorf("sceneformat: object %q component %q field %q element %d: %s", objID, Cloth3DComponentName, "wind", i, msg)
		}
	}
	width, err := clothFloat32Field(objID, "width", resolved["width"].(float64), true)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	height, err := clothFloat32Field(objID, "height", resolved["height"].(float64), true)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	mass, err := clothFloat32Field(objID, "mass", resolved["mass"].(float64), true)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	particleRadius, err := clothFloat32Field(objID, "particleRadius", resolved["particleRadius"].(float64), true)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	stretchCompliance, err := clothFloat32Field(objID, "stretchCompliance", resolved["stretchCompliance"].(float64), false)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	bendCompliance, err := clothFloat32Field(objID, "bendCompliance", resolved["bendCompliance"].(float64), false)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	friction, err := clothFloat32Field(objID, "friction", resolved["friction"].(float64), false)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	drag, err := clothFloat32Field(objID, "drag", resolved["drag"].(float64), false)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	lift, err := clothFloat32Field(objID, "lift", resolved["lift"].(float64), false)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	turbulence, err := clothFloat32Field(objID, "turbulence", resolved["turbulence"].(float64), false)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	turbulenceFrequency, err := clothFloat32Field(objID, "turbulenceFrequency", resolved["turbulenceFrequency"].(float64), true)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	damping, err := clothFloat32Field(objID, "damping", resolved["damping"].(float64), false)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	if m, ok := raw.(map[string]any); ok {
		if k, msg := cloth3DFieldConflict(m); k != "" {
			return Cloth3DConfig{}, fmt.Errorf("sceneformat: object %q component %q field %q: %s", objID, Cloth3DComponentName, k, msg)
		}
	}
	maxDistanceAttr := resolved["maxDistanceAttribute"].(string)
	backstopAttr := resolved["backstopAttribute"].(string)
	for _, f := range []struct{ name, sel string }{{"maxDistanceAttribute", maxDistanceAttr}, {"backstopAttribute", backstopAttr}} {
		if f.sel == "" {
			continue
		}
		if _, _, err := ParseCloth3DVertexAttribute(f.sel); err != nil {
			return Cloth3DConfig{}, fmt.Errorf("sceneformat: object %q component %q field %q: %w", objID, Cloth3DComponentName, f.name, err)
		}
	}
	maxDistanceScale, err := clothFloat32Field(objID, "maxDistanceScale", resolved["maxDistanceScale"].(float64), false)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	backstopScale, err := clothFloat32Field(objID, "backstopScale", resolved["backstopScale"].(float64), false)
	if err != nil {
		return Cloth3DConfig{}, err
	}
	cfg := Cloth3DConfig{
		Width:             width,
		Height:            height,
		Cols:              resolved["cols"].(int),
		Rows:              resolved["rows"].(int),
		Mass:              mass,
		ParticleRadius:    particleRadius,
		StretchCompliance: stretchCompliance,
		BendCompliance:    bendCompliance,
		SelfContact:       resolved["selfContact"].(bool),
		SweptSelfContact:  resolved["sweptSelfContact"].(bool),
		ContactGroup:      resolved["contactGroup"].(string),
		MeshSelfContact:   resolved["meshSelfContact"].(bool),
		DisableBending:    resolved["disableBending"].(bool),
		Pins:              slices.Clone(pins),
		Friction:          friction,
		Layer:             layerMask,
		Mask:              maskBits,
		Substeps:          resolved["substeps"].(int),
		Iterations:        resolved["iterations"].(int),
		Wind: physics3d.Vec3{
			X: float32(wind[0]),
			Y: float32(wind[1]),
			Z: float32(wind[2]),
		},
		Drag:                drag,
		Lift:                lift,
		Turbulence:          turbulence,
		TurbulenceFrequency: turbulenceFrequency,
		Seed:                uint64(resolved["seed"].(int)),
		Damping:             damping,
		Rate:                resolved["rate"].(float64),
	}
	cfg.Mesh = resolved["mesh"].(string)
	cfg.MaxDistanceAttribute, cfg.MaxDistanceScale = maxDistanceAttr, maxDistanceScale
	cfg.BackstopAttribute, cfg.BackstopScale = backstopAttr, backstopScale
	return cfg, nil
}

func checkClothFloat32(v float64, strictPositive bool) string {
	f32 := float32(v)
	if math.IsNaN(float64(f32)) || math.IsInf(float64(f32), 0) {
		return fmt.Sprintf("value %v overflows float32", v)
	}
	if strictPositive && f32 <= 0 {
		return fmt.Sprintf("value %v underflows float32 to zero", v)
	}
	return ""
}

func clothFloat32Field(objID, field string, v float64, strictPositive bool) (float32, error) {
	if msg := checkClothFloat32(v, strictPositive); msg != "" {
		return 0, fmt.Errorf("sceneformat: object %q component %q field %q: %s", objID, Cloth3DComponentName, field, msg)
	}
	return float32(v), nil
}

// validateCloth3D validates every cloth3d component in doc's objects, children, and overrides.
// Errors are *FieldError values so ParseWith locates them into *loaderr.Error with file, line, and column.
func validateCloth3D(doc *SceneDoc) error {
	if doc == nil {
		return nil
	}
	var ct *ComponentType
	getCT := func() *ComponentType {
		if ct == nil {
			ct = getBuiltinPhysicsReg().lookup(Cloth3DComponentName)
		}
		return ct
	}
	if len(doc.Overrides) > 0 {
		for _, id := range slices.Sorted(maps.Keys(doc.Overrides)) {
			comps := doc.Overrides[id].Components
			if _, has := comps[Cloth3DComponentName]; !has {
				continue
			}
			if err := validateCloth3DMap(comps, []string{"overrides", id, "components"}, fmt.Sprintf("override %q", id), getCT()); err != nil {
				return err
			}
		}
	}
	var pathBuf [16]string
	for li := range doc.Layers {
		objs := doc.Layers[li].Objects
		if len(objs) == 0 {
			continue
		}
		path := append(pathBuf[:0], "layers", smallItoa(li), "objects")
		if err := validateCloth3DObjects(objs, path, &ct); err != nil {
			return err
		}
	}
	return nil
}

func validateCloth3DObjects(objs []ObjectDoc, base []string, ctPtr **ComponentType) error {
	for oi := range objs {
		o := &objs[oi]
		hasComp := false
		if len(o.Components) > 0 {
			_, hasComp = o.Components[Cloth3DComponentName]
		}
		if hasComp || len(o.Overrides) > 0 || len(o.Children) > 0 {
			op := append(base, smallItoa(oi))
			if hasComp {
				if *ctPtr == nil {
					*ctPtr = getBuiltinPhysicsReg().lookup(Cloth3DComponentName)
				}
				where := fmt.Sprintf("object %q", o.ID)
				if err := validateCloth3DMap(o.Components, append(op, "components"), where, *ctPtr); err != nil {
					return err
				}
			}
			if len(o.Overrides) > 0 {
				for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
					comps := o.Overrides[id].Components
					if _, has := comps[Cloth3DComponentName]; !has {
						continue
					}
					if *ctPtr == nil {
						*ctPtr = getBuiltinPhysicsReg().lookup(Cloth3DComponentName)
					}
					if err := validateCloth3DMap(comps, at(op, "overrides", id, "components"), fmt.Sprintf("object %q override %q", o.ID, id), *ctPtr); err != nil {
						return err
					}
				}
			}
			if len(o.Children) > 0 {
				if err := validateCloth3DObjects(o.Children, append(op, "children"), ctPtr); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateCloth3DMap(comps map[string]any, base []string, where string, ct *ComponentType) error {
	raw, has := comps[Cloth3DComponentName]
	if !has {
		return nil
	}
	cp := at(base, Cloth3DComponentName)
	m, ok := raw.(map[string]any)
	if !ok {
		return fieldErr(cp, "sceneformat: %s component %q must be a mapping of fields, got %s", where, Cloth3DComponentName, describeValue(raw))
	}
	if k, msg := cloth3DFieldConflict(m); k != "" {
		return fieldErr(at(cp, k), "sceneformat: %s component %q field %q: %s", where, Cloth3DComponentName, k, msg)
	}
	for _, k := range sortedKeys(m) {
		f, found := ct.Field(k)
		if !found {
			return fieldErr(at(cp, k), "sceneformat: %s component %q field %q: %s", where, Cloth3DComponentName, k, unknownFieldMsg(ct, k))
		}
		val := m[k]
		if k == "pins" {
			if err := validateCloth3DPinsField(at(cp, k), where, f, val); err != nil {
				return err
			}
			continue
		}
		if k == "wind" {
			if err := validateCloth3DWindField(at(cp, k), where, val); err != nil {
				return err
			}
			continue
		}
		norm, msg := f.check(val)
		if msg != "" {
			return fieldErr(at(cp, k), "sceneformat: %s component %q field %q: %s", where, Cloth3DComponentName, k, msg)
		}
		if sel, ok := norm.(string); ok && sel != "" && (k == "maxDistanceAttribute" || k == "backstopAttribute") {
			if _, _, err := ParseCloth3DVertexAttribute(sel); err != nil {
				return fieldErr(at(cp, k), "sceneformat: %s component %q field %q: %v", where, Cloth3DComponentName, k, err)
			}
		}
		if f.Kind == FieldFloat && k != "rate" {
			if n, ok := norm.(float64); ok {
				if msg := checkClothFloat32(n, f.ExclusiveMin != nil); msg != "" {
					return fieldErr(at(cp, k), "sceneformat: %s component %q field %q: %s", where, Cloth3DComponentName, k, msg)
				}
			}
		}
	}
	return nil
}

func validateCloth3DPinsField(p []string, where string, f Field, val any) error {
	if val == nil {
		return nil
	}
	switch xs := val.(type) {
	case []string:
		for i, s := range xs {
			if !slices.Contains(f.Enum, s) {
				return fieldErr(at(p, strconv.Itoa(i)), "sceneformat: %s component %q field %q element %d: unknown pin %q (must be one of %s)", where, Cloth3DComponentName, f.Name, i, s, strings.Join(f.Enum, ", "))
			}
		}
		return nil
	case []any:
		for i, elem := range xs {
			s, ok := elem.(string)
			if !ok {
				return fieldErr(at(p, strconv.Itoa(i)), "sceneformat: %s component %q field %q element %d: want string, got %s", where, Cloth3DComponentName, f.Name, i, describeValue(elem))
			}
			if !slices.Contains(f.Enum, s) {
				return fieldErr(at(p, strconv.Itoa(i)), "sceneformat: %s component %q field %q element %d: unknown pin %q (must be one of %s)", where, Cloth3DComponentName, f.Name, i, s, strings.Join(f.Enum, ", "))
			}
		}
		return nil
	default:
		return fieldErr(p, "sceneformat: %s component %q field %q: want list of strings, got %s", where, Cloth3DComponentName, f.Name, describeValue(val))
	}
}

func validateCloth3DWindField(p []string, where string, val any) error {
	if val == nil {
		return nil
	}
	if xs, ok := val.([]any); ok && len(xs) == 3 {
		for i, elem := range xs {
			n, ok := toFloat(elem)
			if !ok {
				return fieldErr(at(p, strconv.Itoa(i)), "sceneformat: %s component %q field %q element %d: want number, got %s", where, Cloth3DComponentName, "wind", i, describeValue(elem))
			}
			if !isFinite64(n) {
				return fieldErr(at(p, strconv.Itoa(i)), "sceneformat: %s component %q field %q element %d: value %v must be finite", where, Cloth3DComponentName, "wind", i, n)
			}
			if msg := checkClothFloat32(n, false); msg != "" {
				return fieldErr(at(p, strconv.Itoa(i)), "sceneformat: %s component %q field %q element %d: %s", where, Cloth3DComponentName, "wind", i, msg)
			}
		}
		return nil
	}
	vec, msg := checkVec3(val)
	if msg != "" {
		return fieldErr(p, "sceneformat: %s component %q field %q: %s", where, Cloth3DComponentName, "wind", msg)
	}
	for i, n := range vec {
		if msg := checkClothFloat32(n, false); msg != "" {
			return fieldErr(at(p, strconv.Itoa(i)), "sceneformat: %s component %q field %q element %d: %s", where, Cloth3DComponentName, "wind", i, msg)
		}
	}
	return nil
}

// StaticColliders3D holds static 3D physics bodies, triangle meshes, and heightfields built from
// a scene's collider3d components (objects without body3d or with body3d.kind: static, excluding triggers).
// Dynamic and kinematic bodies are omitted.
type StaticColliders3D struct {
	Bodies       []physics3d.Body
	TriMeshes    []*physics3d.TriMeshCollider
	Heightfields []*physics3d.HeightfieldCollider
}

// AddToWorld registers all static colliders in sc into w in deterministic document order.
func (sc *StaticColliders3D) AddToWorld(w *physics3d.World) {
	if sc == nil || w == nil {
		return
	}
	for _, b := range sc.Bodies {
		w.AddBody(b)
	}
	for _, tm := range sc.TriMeshes {
		if tm != nil {
			w.AddTriMesh(tm)
		}
	}
	for _, hf := range sc.Heightfields {
		if hf != nil {
			w.AddHeightfield(hf)
		}
	}
}

// BuildStaticColliders3D extracts static 3D colliders from doc at the world transforms returned by worldOf.
// It includes every object carrying collider3d that has no body3d or has body3d.kind == "static" (skipping triggers),
// reusing the same shape construction as BuildPhysics. When worldOf is nil, transforms are composed from doc.
// resolver may be nil or any value implementing ModelResolver, TerrainResolver, FileResolver, or PhysicsMaterialResolver.
func BuildStaticColliders3D(
	doc *SceneDoc,
	worldOf func(objectID string) math3d.Transform,
	layers *PhysicsLayerTable,
	resolver any,
) (*StaticColliders3D, error) {
	sc := &StaticColliders3D{}
	if doc == nil {
		return sc, nil
	}
	assetCache := newPhysics3DAssetCacheAny(resolver)
	pmCache := make(map[string]*resource.PhysicsMaterial)
	getPhysicsMat := func(matPath string) (*resource.PhysicsMaterial, error) {
		if m, ok := pmCache[matPath]; ok {
			return m, nil
		}
		pmr, ok := resolver.(PhysicsMaterialResolver)
		if !ok {
			return nil, fmt.Errorf("sceneformat: physics material %q requires a PhysicsMaterialResolver", matPath)
		}
		m, err := pmr.PhysicsMaterial(matPath)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: resolve physics material %q: %w", matPath, err)
		}
		if m == nil {
			return nil, fmt.Errorf("sceneformat: resolver returned nil physics material for %q", matPath)
		}
		pmCache[matPath] = m
		return m, nil
	}

	var walk func(objs []ObjectDoc, parentWorld math3d.Transform) error
	walk = func(objs []ObjectDoc, parentWorld math3d.Transform) error {
		for oi := range objs {
			o := &objs[oi]
			var world math3d.Transform
			if worldOf != nil {
				world = worldOf(o.ID)
			} else {
				world = composeTransform3D(parentWorld, ObjectLocalTransform3D(o))
			}

			rawCol, hasCol := o.Components[Collider3DComponentName]
			if hasCol {
				if err := sc.addObjectCollider3D(o, rawCol, world, layers, getPhysicsMat, assetCache); err != nil {
					return err
				}
			}
			if len(o.Children) > 0 {
				if err := walk(o.Children, world); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for li := range doc.Layers {
		if err := walk(doc.Layers[li].Objects, math3d.TransformIdentity()); err != nil {
			return nil, err
		}
	}
	return sc, nil
}

func (sc *StaticColliders3D) addObjectCollider3D(
	o *ObjectDoc,
	rawCol any,
	world math3d.Transform,
	layers *PhysicsLayerTable,
	getPhysicsMat func(string) (*resource.PhysicsMaterial, error),
	assetCache *physics3DAssetCache,
) error {
	rawBody, hasBody := o.Components[Body3DComponentName]
	kind := "static"
	var bodyResolved map[string]any
	var rawBodyMap map[string]any
	if hasBody {
		var err error
		bodyResolved, err = resolvePhysicsComponent(o.ID, Body3DComponentName, rawBody)
		if err != nil {
			return err
		}
		rawBodyMap, _ = rawBody.(map[string]any)
		kind = bodyResolved["kind"].(string)
		if kind != "static" {
			return nil
		}
	} else {
		bodyResolved, _ = getBuiltinPhysicsReg().Resolve(Body3DComponentName, map[string]any{"kind": "static"})
	}

	colResolved, err := resolvePhysicsComponent(o.ID, Collider3DComponentName, rawCol)
	if err != nil {
		return err
	}
	if colResolved["isTrigger"].(bool) {
		return nil
	}

	matPath, err := body3DMaterialPath(o.ID, bodyResolved)
	if err != nil {
		return err
	}
	var physMat *resource.PhysicsMaterial
	if matPath != "" {
		physMat, err = getPhysicsMat(matPath)
		if err != nil {
			return fmt.Errorf("sceneformat: object %q component %q: %w", o.ID, Body3DComponentName, err)
		}
	}

	layerMask, maskBits, err := resolveBodyAndColliderLayerMask3D(o.ID, colResolved, bodyResolved, layers)
	if err != nil {
		return err
	}

	shapeKind := colResolved["shape"].(string)
	if shapeKind == "trimesh" || shapeKind == "heightfield" {
		friction := float32(bodyResolved["friction"].(float64))
		restitution := float32(bodyResolved["restitution"].(float64))
		if physMat != nil {
			if !hasKey(rawBodyMap, "friction") && physMat.Friction != nil {
				friction = *physMat.Friction
			}
			if !hasKey(rawBodyMap, "restitution") && physMat.Restitution != nil {
				restitution = *physMat.Restitution
			}
		}
		if shapeKind == "trimesh" {
			tm, err := buildTriMesh3D(o, Collider3DComponentName, colResolved, world, assetCache)
			if err != nil {
				return err
			}
			tm.Layer = layerMask
			tm.Mask = maskBits
			tm.Friction = friction
			tm.Restitution = restitution
			tm.SurfaceVel, tm.SurfaceAngularVel = body3DSurfaceVel(bodyResolved)
			sc.TriMeshes = append(sc.TriMeshes, tm)
			return nil
		}
		hf, err := buildHeightfield3D(o, Collider3DComponentName, colResolved, world, assetCache)
		if err != nil {
			return err
		}
		hf.Layer = layerMask
		hf.Mask = maskBits
		hf.Friction = friction
		hf.Restitution = restitution
		sc.Heightfields = append(sc.Heightfields, hf)
		return nil
	}

	pos := physics3d.Vec3{X: world.Pos.X, Y: world.Pos.Y, Z: world.Pos.Z}
	rot := physics3d.Quat{X: world.Rot.X, Y: world.Rot.Y, Z: world.Rot.Z, W: world.Rot.W}
	sx := float32(math.Abs(float64(world.Scale.X)))
	sy := float32(math.Abs(float64(world.Scale.Y)))
	sz := float32(math.Abs(float64(world.Scale.Z)))
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	if sz == 0 {
		sz = 1
	}

	shape, err := buildShape3D(o, Collider3DComponentName, colResolved, sx, sy, sz, assetCache)
	if err != nil {
		return err
	}
	b := physics3d.NewStaticBody(shape, pos)
	b.Tag = o.ID
	b.Rot = rot
	b.Layer = layerMask
	b.Mask = maskBits
	if physMat != nil {
		physMat.ApplyTo3D(&b)
	}
	applyBody3DMaterialFields(&b, bodyResolved, rawBodyMap, physMat != nil)
	b.SurfaceVel, b.SurfaceAngularVel = body3DSurfaceVel(bodyResolved)
	sc.Bodies = append(sc.Bodies, b)
	return nil
}
