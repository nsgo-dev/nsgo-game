package sceneformat

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"go.yaml.in/yaml/v3"
)

var (
	physicsJoint3DKinds = []string{"hinge", "ball", "slider", "fixed", "distance", "swingTwist", "sixDof"}
	jointAxisModes      = []string{"free", "locked", "limited"}
	jointAxisDrives     = []string{"none", "position", "velocity"}
)

// JointAxisDoc is one authored linear or angular axis entry inside a "joint3d" component's
// sixDof "linear" or "angular" list, mirroring physics3d.AxisConfig.
type JointAxisDoc struct {
	// Mode controls whether the axis is "free" (default), "locked", or "limited".
	Mode string `yaml:"mode,omitempty"`
	// Min is the lower limit in units (linear) or radians (angular) when Mode is "limited".
	Min float64 `yaml:"min,omitempty"`
	// Max is the upper limit in units (linear) or radians (angular) when Mode is "limited".
	Max float64 `yaml:"max,omitempty"`
	// Drive selects how the axis drive operates: "none" (default), "position", or "velocity".
	Drive string `yaml:"drive,omitempty"`
	// Stiffness is the spring stiffness (N/m for linear, N*m/rad for angular; >= 0).
	Stiffness float64 `yaml:"stiffness,omitempty"`
	// Damping is the damping coefficient (N*s/m for linear, N*m*s/rad for angular; >= 0).
	Damping float64 `yaml:"damping,omitempty"`
	// TargetPos is the target position (units) or angle (radians) for spring or position drives.
	TargetPos float64 `yaml:"targetPos,omitempty"`
	// TargetVel is the target velocity (units/s) or angular velocity (rad/s) for velocity drives.
	TargetVel float64 `yaml:"targetVel,omitempty"`
	// MaxForce is the maximum drive force (N) or torque (N*m); 0 means unlimited (>= 0).
	MaxForce float64 `yaml:"maxForce,omitempty"`
}

// ParseJointAxes validates and decodes a raw component field value into a []JointAxisDoc.
func ParseJointAxes(v any) ([]JointAxisDoc, error) {
	axes, msg := checkJointAxes(v)
	if msg != "" {
		return nil, fmt.Errorf("sceneformat: joint3d axis list: %s", msg)
	}
	return axes, nil
}

// Joint3DComponent returns the ComponentType schema for the built-in "joint3d" component.
func Joint3DComponent() ComponentType {
	return ComponentType{
		Name: Joint3DComponentName,
		Doc:  "3D physics joint connecting two 3D bodies (hinge, ball, slider, fixed, distance, swingTwist, or sixDof).",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "kind", Kind: FieldString, Default: "hinge", Enum: physicsJoint3DKinds, Doc: `Joint kind: "hinge", "ball", "slider", "fixed", "distance", "swingTwist", or "sixDof".`},
			{Name: "bodyA", Kind: FieldObject, Default: "", Doc: "Object ID of the first 3D body; empty uses this object."},
			{Name: "bodyB", Kind: FieldObject, Default: "", Doc: "Object ID of the second 3D body (required)."},
			{Name: "anchorX", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Joint anchor X coordinate in this object's local space."},
			{Name: "anchorY", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Joint anchor Y coordinate in this object's local space."},
			{Name: "anchorZ", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Joint anchor Z coordinate in this object's local space."},
			{Name: "axisX", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local joint axis X component (normalized; defaults to +Y for hinge and swingTwist, +X for slider when axisX/Y/Z are omitted)."},
			{Name: "axisY", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local joint axis Y component (normalized; defaults to +Y for hinge and swingTwist, +X for slider when axisX/Y/Z are omitted)."},
			{Name: "axisZ", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local joint axis Z component (normalized; defaults to +Y for hinge and swingTwist, +X for slider when axisX/Y/Z are omitted)."},
			{Name: "limits", Kind: FieldBool, Default: false, Doc: "Enable angular (hinge, ball cone, swingTwist) or linear (slider) limits."},
			{Name: "min", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Lower limit: radians for hinge, units for slider."},
			{Name: "max", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Upper limit: radians for hinge (or cone half-angle for ball), units for slider."},
			{Name: "minDistance", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.25, Doc: "Minimum allowed distance for a distance joint (>= 0)."},
			{Name: "maxDistance", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.25, Doc: "Maximum allowed distance for a distance joint (>= minDistance)."},
			{Name: "stiffness", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Spring stiffness for a distance joint (0 = rigid, > 0 = soft spring)."},
			{Name: "damping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Damping coefficient for a distance joint (>= 0)."},
			{Name: "motorTargetVel", Kind: FieldFloat, Default: 0.0, Step: 0.5, Doc: "Motor target velocity (rad/s for hinge, units/s for slider)."},
			{Name: "motorMax", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Maximum motor torque (hinge, N*m) or force (slider, N); active when > 0."},
			{Name: "driveTarget", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Position drive target (radians for hinge, units for slider)."},
			{Name: "driveStiffness", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Position drive spring stiffness (>= 0)."},
			{Name: "driveDamping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Position drive damping coefficient (>= 0)."},
			{Name: "driveMax", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Maximum drive torque (hinge, N*m) or force (slider, N); 0 means unlimited."},
			{Name: "swingMin1", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Lower swing limit around PlaneAxisA in radians (swingTwist)."},
			{Name: "swingMax1", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Upper swing limit around PlaneAxisA in radians (swingTwist)."},
			{Name: "swingMin2", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Lower swing limit around TwistAxisA x PlaneAxisA in radians (swingTwist)."},
			{Name: "swingMax2", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Upper swing limit around TwistAxisA x PlaneAxisA in radians (swingTwist)."},
			{Name: "minTwist", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Lower twist limit in radians (swingTwist)."},
			{Name: "maxTwist", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Upper twist limit in radians (swingTwist)."},
			{Name: "linear", Kind: FieldJointAxes, Doc: "Three linear axis configurations (X, Y, Z) for a sixDof joint."},
			{Name: "angular", Kind: FieldJointAxes, Doc: "Three angular axis configurations (X, Y, Z) for a sixDof joint."},
			{Name: "breakForce", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10.0, Doc: "Maximum reaction force in Newtons before the joint breaks (0 disables)."},
			{Name: "breakTorque", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10.0, Doc: "Maximum reaction torque in N*m before the joint breaks (0 disables)."},
			{Name: "collideConnected", Kind: FieldBool, Default: false, Doc: "When true, the two connected bodies continue to collide with each other."},
		},
		Events: []Event{
			{Name: "break", Doc: "Emitted when the joint's reaction force or torque exceeds breakForce or breakTorque."},
		},
	}
}

func checkJointAxes(v any) ([]JointAxisDoc, string) {
	if v == nil {
		return nil, ""
	}
	switch xs := v.(type) {
	case []JointAxisDoc:
		if len(xs) == 0 {
			return nil, ""
		}
		if len(xs) != 3 {
			return nil, fmt.Sprintf("must have 3 entries (X, Y, Z), got %d", len(xs))
		}
		out := make([]JointAxisDoc, 3)
		for i, ax := range xs {
			norm, msg := normalizeJointAxisDoc(ax, i)
			if msg != "" {
				return nil, msg
			}
			out[i] = norm
		}
		return out, ""
	case []any:
		if len(xs) == 0 {
			return nil, ""
		}
		if len(xs) != 3 {
			return nil, fmt.Sprintf("must have 3 entries (X, Y, Z), got %d", len(xs))
		}
		out := make([]JointAxisDoc, 3)
		for i, elem := range xs {
			ax, msg := decodeJointAxisAny(elem, i)
			if msg != "" {
				return nil, msg
			}
			norm, msg := normalizeJointAxisDoc(ax, i)
			if msg != "" {
				return nil, msg
			}
			out[i] = norm
		}
		return out, ""
	default:
		return nil, "want list of 3 axis configs, got " + describeValue(v)
	}
}

func decodeJointAxisAny(elem any, idx int) (JointAxisDoc, string) {
	if ax, ok := elem.(JointAxisDoc); ok {
		return ax, ""
	}
	m, ok := elem.(map[string]any)
	if !ok {
		return JointAxisDoc{}, fmt.Sprintf("axis %d must be a mapping, got %s", idx, describeValue(elem))
	}
	var ax JointAxisDoc
	for _, k := range slices.Sorted(maps.Keys(m)) {
		v := m[k]
		switch k {
		case "mode":
			s, ok := v.(string)
			if !ok {
				return JointAxisDoc{}, fmt.Sprintf("axis %d mode: want string, got %s", idx, describeValue(v))
			}
			ax.Mode = s
		case "min":
			x, ok := toFloat(v)
			if !ok {
				return JointAxisDoc{}, fmt.Sprintf("axis %d min: want float, got %s", idx, describeValue(v))
			}
			ax.Min = x
		case "max":
			x, ok := toFloat(v)
			if !ok {
				return JointAxisDoc{}, fmt.Sprintf("axis %d max: want float, got %s", idx, describeValue(v))
			}
			ax.Max = x
		case "drive":
			s, ok := v.(string)
			if !ok {
				return JointAxisDoc{}, fmt.Sprintf("axis %d drive: want string, got %s", idx, describeValue(v))
			}
			ax.Drive = s
		case "stiffness":
			x, ok := toFloat(v)
			if !ok {
				return JointAxisDoc{}, fmt.Sprintf("axis %d stiffness: want float, got %s", idx, describeValue(v))
			}
			ax.Stiffness = x
		case "damping":
			x, ok := toFloat(v)
			if !ok {
				return JointAxisDoc{}, fmt.Sprintf("axis %d damping: want float, got %s", idx, describeValue(v))
			}
			ax.Damping = x
		case "targetPos":
			x, ok := toFloat(v)
			if !ok {
				return JointAxisDoc{}, fmt.Sprintf("axis %d targetPos: want float, got %s", idx, describeValue(v))
			}
			ax.TargetPos = x
		case "targetVel":
			x, ok := toFloat(v)
			if !ok {
				return JointAxisDoc{}, fmt.Sprintf("axis %d targetVel: want float, got %s", idx, describeValue(v))
			}
			ax.TargetVel = x
		case "maxForce":
			x, ok := toFloat(v)
			if !ok {
				return JointAxisDoc{}, fmt.Sprintf("axis %d maxForce: want float, got %s", idx, describeValue(v))
			}
			ax.MaxForce = x
		default:
			return JointAxisDoc{}, fmt.Sprintf("axis %d: unknown field %q (allowed: mode, min, max, drive, stiffness, damping, targetPos, targetVel, maxForce)", idx, k)
		}
	}
	return ax, ""
}

func normalizeJointAxisDoc(ax JointAxisDoc, idx int) (JointAxisDoc, string) {
	if ax.Mode == "" {
		ax.Mode = "free"
	}
	if !slices.Contains(jointAxisModes, ax.Mode) {
		return JointAxisDoc{}, fmt.Sprintf("axis %d mode: must be one of %s, got %q", idx, strings.Join(jointAxisModes, ", "), ax.Mode)
	}
	if ax.Drive == "" || ax.Drive == "none" {
		ax.Drive = ""
	} else if !slices.Contains(jointAxisDrives, ax.Drive) {
		return JointAxisDoc{}, fmt.Sprintf("axis %d drive: must be one of %s, got %q", idx, strings.Join(jointAxisDrives, ", "), ax.Drive)
	}
	checkFinite := func(name string, x float64) string {
		if !isFinite64(x) || !isFinite64(float64(float32(x))) {
			return fmt.Sprintf("axis %d %s: value %v must be finite", idx, name, x)
		}
		return ""
	}
	for _, nf := range []struct {
		name string
		val  float64
	}{
		{"min", ax.Min},
		{"max", ax.Max},
		{"stiffness", ax.Stiffness},
		{"damping", ax.Damping},
		{"targetPos", ax.TargetPos},
		{"targetVel", ax.TargetVel},
		{"maxForce", ax.MaxForce},
	} {
		if msg := checkFinite(nf.name, nf.val); msg != "" {
			return JointAxisDoc{}, msg
		}
	}
	if ax.Stiffness < 0 {
		return JointAxisDoc{}, fmt.Sprintf("axis %d stiffness: value %v must be non-negative", idx, ax.Stiffness)
	}
	if ax.Damping < 0 {
		return JointAxisDoc{}, fmt.Sprintf("axis %d damping: value %v must be non-negative", idx, ax.Damping)
	}
	if ax.MaxForce < 0 {
		return JointAxisDoc{}, fmt.Sprintf("axis %d maxForce: value %v must be non-negative", idx, ax.MaxForce)
	}
	if ax.Min > ax.Max {
		return JointAxisDoc{}, fmt.Sprintf("axis %d min (%v) must not exceed max (%v)", idx, ax.Min, ax.Max)
	}
	return JointAxisDoc{
		Mode:      ax.Mode,
		Min:       normZero64(ax.Min),
		Max:       normZero64(ax.Max),
		Drive:     ax.Drive,
		Stiffness: normZero64(ax.Stiffness),
		Damping:   normZero64(ax.Damping),
		TargetPos: normZero64(ax.TargetPos),
		TargetVel: normZero64(ax.TargetVel),
		MaxForce:  normZero64(ax.MaxForce),
	}, ""
}

func cloneJointAxisDocs(xs []JointAxisDoc) []JointAxisDoc {
	if xs == nil {
		return nil
	}
	return slices.Clone(xs)
}

func jointAxisSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Types: []jsonschema.Type{jsonschema.TypeObject},
		Properties: []jsonschema.Property{
			{Name: "mode", Schema: &jsonschema.Schema{
				Types:       []jsonschema.Type{jsonschema.TypeString},
				Enum:        []any{"free", "locked", "limited"},
				Default:     "free",
				Description: `Axis constraint mode: "free", "locked", or "limited".`,
			}},
			{Name: "min", Schema: &jsonschema.Schema{
				Types:       []jsonschema.Type{jsonschema.TypeNumber},
				Description: "Lower limit in units (linear) or radians (angular) when mode is limited.",
			}},
			{Name: "max", Schema: &jsonschema.Schema{
				Types:       []jsonschema.Type{jsonschema.TypeNumber},
				Description: "Upper limit in units (linear) or radians (angular) when mode is limited.",
			}},
			{Name: "drive", Schema: &jsonschema.Schema{
				Types:       []jsonschema.Type{jsonschema.TypeString},
				Enum:        []any{"none", "position", "velocity"},
				Default:     "none",
				Description: `Axis drive mode: "none", "position", or "velocity".`,
			}},
			{Name: "stiffness", Schema: &jsonschema.Schema{
				Types:       []jsonschema.Type{jsonschema.TypeNumber},
				Minimum:     Float64(0),
				Description: "Spring stiffness (N/m for linear, N*m/rad for angular; >= 0).",
			}},
			{Name: "damping", Schema: &jsonschema.Schema{
				Types:       []jsonschema.Type{jsonschema.TypeNumber},
				Minimum:     Float64(0),
				Description: "Damping coefficient (N*s/m for linear, N*m*s/rad for angular; >= 0).",
			}},
			{Name: "targetPos", Schema: &jsonschema.Schema{
				Types:       []jsonschema.Type{jsonschema.TypeNumber},
				Description: "Target position (units) or angle (radians) for spring or position drives.",
			}},
			{Name: "targetVel", Schema: &jsonschema.Schema{
				Types:       []jsonschema.Type{jsonschema.TypeNumber},
				Description: "Target velocity (units/s) or angular velocity (rad/s) for velocity drives.",
			}},
			{Name: "maxForce", Schema: &jsonschema.Schema{
				Types:       []jsonschema.Type{jsonschema.TypeNumber},
				Minimum:     Float64(0),
				Description: "Maximum drive force (N) or torque (N*m); 0 means unlimited.",
			}},
		},
		AdditionalProperties: jsonschema.False(),
	}
}

// canonicalJointAxisList marshals []JointAxisDoc with deterministic key order
// so load/save round-trips produce identical bytes.
type canonicalJointAxisList []JointAxisDoc

func (axes canonicalJointAxisList) MarshalYAML() (any, error) {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, ax := range axes {
		m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		addKV := func(k string, v *yaml.Node) {
			m.Content = append(m.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
				v,
			)
		}
		mode := ax.Mode
		if mode == "" {
			mode = "free"
		}
		addKV("mode", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: mode})
		if ax.Min != 0 {
			addKV("min", pointScalarNode(ax.Min))
		}
		if ax.Max != 0 {
			addKV("max", pointScalarNode(ax.Max))
		}
		if ax.Drive != "" && ax.Drive != "none" {
			addKV("drive", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: ax.Drive})
		}
		if ax.Stiffness != 0 {
			addKV("stiffness", pointScalarNode(ax.Stiffness))
		}
		if ax.Damping != 0 {
			addKV("damping", pointScalarNode(ax.Damping))
		}
		if ax.TargetPos != 0 {
			addKV("targetPos", pointScalarNode(ax.TargetPos))
		}
		if ax.TargetVel != 0 {
			addKV("targetVel", pointScalarNode(ax.TargetVel))
		}
		if ax.MaxForce != 0 {
			addKV("maxForce", pointScalarNode(ax.MaxForce))
		}
		seq.Content = append(seq.Content, m)
	}
	return seq, nil
}

func jointAxisConfig(ax JointAxisDoc) physics3d.AxisConfig {
	var mode physics3d.AxisMode
	switch ax.Mode {
	case "locked":
		mode = physics3d.AxisLocked
	case "limited":
		mode = physics3d.AxisLimited
	default:
		mode = physics3d.AxisFree
	}
	var drive physics3d.DriveMode
	switch ax.Drive {
	case "position":
		drive = physics3d.DrivePosition
	case "velocity":
		drive = physics3d.DriveVelocity
	default:
		drive = physics3d.DriveNone
	}
	return physics3d.AxisConfig{
		Mode:      mode,
		Min:       float32(ax.Min),
		Max:       float32(ax.Max),
		Drive:     drive,
		Stiffness: float32(ax.Stiffness),
		Damping:   float32(ax.Damping),
		TargetPos: float32(ax.TargetPos),
		TargetVel: float32(ax.TargetVel),
		MaxForce:  float32(ax.MaxForce),
	}
}

type pendingJoint3D struct {
	bo      *BuiltObject
	world3D math3d.Transform
}

type physicsJointBinding3D struct {
	bo       *BuiltObject
	objectID string
	bodyAID  string
	bodyBID  string
	joint    physics3d.Joint3D
	broken   bool
}

func isDynamicBody3D(b *physics3d.Body) bool {
	return b != nil && !b.Static && !b.Kinematic && b.InvMass > 0
}

func resolveJoint3DComponent(objID string, raw any) (resolved map[string]any, rawMap map[string]any, bodyAID, bodyBID string, err error) {
	resolved, err = resolvePhysicsComponent(objID, Joint3DComponentName, raw)
	if err != nil {
		return nil, nil, "", "", err
	}
	rawMap, _ = raw.(map[string]any)

	for _, f := range Joint3DComponent().Fields {
		if f.Kind != FieldFloat {
			continue
		}
		v := resolved[f.Name].(float64)
		if !isFinite64(v) || !isFinite64(float64(float32(v))) {
			return nil, nil, "", "", &ComponentError{
				Object:    objID,
				Component: Joint3DComponentName,
				Field:     f.Name,
				Msg:       fmt.Sprintf("value %v must be finite", v),
			}
		}
	}

	bodyARef, _ := resolved["bodyA"].(ObjectRef)
	bodyBRef, _ := resolved["bodyB"].(ObjectRef)
	bodyBID = bodyBRef.ID
	if bodyBID == "" {
		return nil, nil, "", "", &ComponentError{
			Object:    objID,
			Component: Joint3DComponentName,
			Field:     "bodyB",
			Msg:       "bodyB is required",
		}
	}
	bodyAID = bodyARef.ID
	if bodyAID == "" {
		bodyAID = objID
	}
	if bodyAID == bodyBID {
		return nil, nil, "", "", &ComponentError{
			Object:    objID,
			Component: Joint3DComponentName,
			Field:     "bodyB",
			Msg:       fmt.Sprintf("bodyA and bodyB must name different objects (both resolve to %q)", bodyBID),
		}
	}

	minV := resolved["min"].(float64)
	maxV := resolved["max"].(float64)
	if minV > maxV {
		return nil, nil, "", "", &ComponentError{
			Object:    objID,
			Component: Joint3DComponentName,
			Field:     "min",
			Msg:       fmt.Sprintf("min (%v) must not exceed max (%v)", minV, maxV),
		}
	}

	minDist := resolved["minDistance"].(float64)
	maxDist := resolved["maxDistance"].(float64)
	if minDist > maxDist {
		return nil, nil, "", "", &ComponentError{
			Object:    objID,
			Component: Joint3DComponentName,
			Field:     "minDistance",
			Msg:       fmt.Sprintf("minDistance (%v) must not exceed maxDistance (%v)", minDist, maxDist),
		}
	}

	if sMin1, sMax1 := resolved["swingMin1"].(float64), resolved["swingMax1"].(float64); sMin1 > sMax1 {
		return nil, nil, "", "", &ComponentError{
			Object:    objID,
			Component: Joint3DComponentName,
			Field:     "swingMin1",
			Msg:       fmt.Sprintf("swingMin1 (%v) must not exceed swingMax1 (%v)", sMin1, sMax1),
		}
	}
	if sMin2, sMax2 := resolved["swingMin2"].(float64), resolved["swingMax2"].(float64); sMin2 > sMax2 {
		return nil, nil, "", "", &ComponentError{
			Object:    objID,
			Component: Joint3DComponentName,
			Field:     "swingMin2",
			Msg:       fmt.Sprintf("swingMin2 (%v) must not exceed swingMax2 (%v)", sMin2, sMax2),
		}
	}
	if tMin, tMax := resolved["minTwist"].(float64), resolved["maxTwist"].(float64); tMin > tMax {
		return nil, nil, "", "", &ComponentError{
			Object:    objID,
			Component: Joint3DComponentName,
			Field:     "minTwist",
			Msg:       fmt.Sprintf("minTwist (%v) must not exceed maxTwist (%v)", tMin, tMax),
		}
	}

	hasAxis := hasKey(rawMap, "axisX") || hasKey(rawMap, "axisY") || hasKey(rawMap, "axisZ")
	if hasAxis {
		ax := resolved["axisX"].(float64)
		ay := resolved["axisY"].(float64)
		az := resolved["axisZ"].(float64)
		if ax*ax+ay*ay+az*az <= 1e-12 {
			return nil, nil, "", "", &ComponentError{
				Object:    objID,
				Component: Joint3DComponentName,
				Field:     "axisX",
				Msg:       "axis must have non-zero length",
			}
		}
	}

	if resolved["kind"].(string) == "ball" && resolved["limits"].(bool) && maxV < 0 {
		return nil, nil, "", "", &ComponentError{
			Object:    objID,
			Component: Joint3DComponentName,
			Field:     "max",
			Msg:       fmt.Sprintf("max cone limit (%v) must be non-negative for ball joint", maxV),
		}
	}

	return resolved, rawMap, bodyAID, bodyBID, nil
}

func (ps *PhysicsScene) buildJoint3D(bo *BuiltObject, world3D math3d.Transform) (physics3d.Joint3D, string, string, error) {
	if bo == nil || bo.Doc == nil {
		return nil, "", "", nil
	}
	return buildJoint3DFromBodies(ps.Bodies3D, bo.Doc, world3D)
}

func buildJoint3DFromBodies(bodies map[string]*physics3d.Body, o *ObjectDoc, world3D math3d.Transform) (physics3d.Joint3D, string, string, error) {
	if o == nil {
		return nil, "", "", nil
	}
	raw, ok := o.Components[Joint3DComponentName]
	if !ok {
		return nil, "", "", nil
	}
	resolved, rawMap, bodyAID, bodyBID, err := resolveJoint3DComponent(o.ID, raw)
	if err != nil {
		return nil, "", "", err
	}

	bodyA := bodies[bodyAID]
	if bodyA == nil {
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint3DComponentName,
			Field:     "bodyA",
			Msg:       fmt.Sprintf("unknown 3D body %q", bodyAID),
		}
	}
	bodyB := bodies[bodyBID]
	if bodyB == nil {
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint3DComponentName,
			Field:     "bodyB",
			Msg:       fmt.Sprintf("unknown 3D body %q", bodyBID),
		}
	}
	if bodyA.IsTrigger {
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint3DComponentName,
			Field:     "bodyA",
			Msg:       fmt.Sprintf("body %q is a trigger and cannot be jointed", bodyAID),
		}
	}
	if bodyB.IsTrigger {
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint3DComponentName,
			Field:     "bodyB",
			Msg:       fmt.Sprintf("body %q is a trigger and cannot be jointed", bodyBID),
		}
	}
	if !isDynamicBody3D(bodyA) && !isDynamicBody3D(bodyB) {
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint3DComponentName,
			Field:     "bodyB",
			Msg:       fmt.Sprintf("at least one of bodyA (%q) or bodyB (%q) must be dynamic", bodyAID, bodyBID),
		}
	}

	localAnchor := math3d.Vec3{
		X: float32(resolved["anchorX"].(float64)),
		Y: float32(resolved["anchorY"].(float64)),
		Z: float32(resolved["anchorZ"].(float64)),
	}
	wAnchor := world3D.TransformPoint(localAnchor)
	worldAnchor := physics3d.Vec3{X: wAnchor.X, Y: wAnchor.Y, Z: wAnchor.Z}

	rotA := normalizedQuat3D(bodyA.Rot)
	rotB := normalizedQuat3D(bodyB.Rot)
	jointRot := normalizedQuat3D(physics3d.Quat{X: world3D.Rot.X, Y: world3D.Rot.Y, Z: world3D.Rot.Z, W: world3D.Rot.W})

	localAnchorA := rotA.Conjugate().RotateVec(worldAnchor.Sub(bodyA.Pos))
	localAnchorB := rotB.Conjugate().RotateVec(worldAnchor.Sub(bodyB.Pos))

	kind := resolved["kind"].(string)
	hasAxis := hasKey(rawMap, "axisX") || hasKey(rawMap, "axisY") || hasKey(rawMap, "axisZ")
	resolveLocalAxes := func(defaultAxis physics3d.Vec3) (physics3d.Vec3, physics3d.Vec3) {
		localAxis := defaultAxis
		if hasAxis {
			ax := resolved["axisX"].(float64)
			ay := resolved["axisY"].(float64)
			az := resolved["axisZ"].(float64)
			invLen := 1 / math.Sqrt(ax*ax+ay*ay+az*az)
			localAxis = physics3d.Vec3{
				X: float32(ax * invLen),
				Y: float32(ay * invLen),
				Z: float32(az * invLen),
			}
		}
		worldAxis := jointRot.RotateVec(localAxis).Norm()
		return rotA.Conjugate().RotateVec(worldAxis).Norm(), rotB.Conjugate().RotateVec(worldAxis).Norm()
	}

	breakForce := float32(resolved["breakForce"].(float64))
	breakTorque := float32(resolved["breakTorque"].(float64))
	collideConnected := resolved["collideConnected"].(bool)

	switch kind {
	case "hinge":
		axA, axB := resolveLocalAxes(physics3d.Vec3{Y: 1})
		var j *physics3d.HingeJoint
		if axA == axB {
			j = physics3d.NewHingeJoint(bodyA, bodyB, localAnchorA, localAnchorB, axA)
		} else {
			j = &physics3d.HingeJoint{
				BodyA:        bodyA,
				BodyB:        bodyB,
				LocalAnchorA: localAnchorA,
				LocalAnchorB: localAnchorB,
				LocalAxisA:   axA,
				LocalAxisB:   axB,
			}
			_ = j.Angle()
		}
		j.EnableLimits = resolved["limits"].(bool)
		j.MinAngle = float32(resolved["min"].(float64))
		j.MaxAngle = float32(resolved["max"].(float64))
		j.MotorTargetVel = float32(resolved["motorTargetVel"].(float64))
		j.MotorMaxTorque = float32(resolved["motorMax"].(float64))
		j.DriveTargetAngle = float32(resolved["driveTarget"].(float64))
		j.DriveStiffness = float32(resolved["driveStiffness"].(float64))
		j.DriveDamping = float32(resolved["driveDamping"].(float64))
		j.DriveMaxTorque = float32(resolved["driveMax"].(float64))
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "ball":
		j := physics3d.NewBallJoint(bodyA, bodyB, localAnchorA, localAnchorB)
		j.LocalAxisA, j.LocalAxisB = resolveLocalAxes(physics3d.Vec3{Y: 1})
		if resolved["limits"].(bool) {
			j.ConeLimit = float32(resolved["max"].(float64))
		}
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "slider":
		axA, _ := resolveLocalAxes(physics3d.Vec3{X: 1})
		j := physics3d.NewSliderJoint(bodyA, bodyB, localAnchorA, localAnchorB, axA)
		j.EnableLimits = resolved["limits"].(bool)
		j.MinTranslation = float32(resolved["min"].(float64))
		j.MaxTranslation = float32(resolved["max"].(float64))
		j.MotorTargetVel = float32(resolved["motorTargetVel"].(float64))
		j.MotorMaxForce = float32(resolved["motorMax"].(float64))
		j.DriveTargetPos = float32(resolved["driveTarget"].(float64))
		j.DriveStiffness = float32(resolved["driveStiffness"].(float64))
		j.DriveDamping = float32(resolved["driveDamping"].(float64))
		j.DriveMaxForce = float32(resolved["driveMax"].(float64))
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "fixed":
		j := physics3d.NewFixedJoint(bodyA, bodyB, localAnchorA, localAnchorB)
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "distance":
		minD := float32(resolved["minDistance"].(float64))
		maxD := float32(resolved["maxDistance"].(float64))
		j := physics3d.NewDistanceJoint(bodyA, bodyB, localAnchorA, localAnchorB, minD, maxD)
		j.Stiffness = float32(resolved["stiffness"].(float64))
		j.Damping = float32(resolved["damping"].(float64))
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "swingTwist":
		axA, _ := resolveLocalAxes(physics3d.Vec3{Y: 1})
		j := physics3d.NewSwingTwistJoint(bodyA, bodyB, localAnchorA, localAnchorB, axA)
		j.SwingMin1 = float32(resolved["swingMin1"].(float64))
		j.SwingMax1 = float32(resolved["swingMax1"].(float64))
		j.SwingMin2 = float32(resolved["swingMin2"].(float64))
		j.SwingMax2 = float32(resolved["swingMax2"].(float64))
		j.MinTwist = float32(resolved["minTwist"].(float64))
		j.MaxTwist = float32(resolved["maxTwist"].(float64))
		hasSwing := hasKey(rawMap, "swingMin1") || hasKey(rawMap, "swingMax1") || hasKey(rawMap, "swingMin2") || hasKey(rawMap, "swingMax2")
		hasTwist := hasKey(rawMap, "minTwist") || hasKey(rawMap, "maxTwist")
		if hasKey(rawMap, "limits") {
			if resolved["limits"].(bool) {
				if hasSwing || hasTwist {
					j.EnableSwingLimits = hasSwing
					j.EnableTwistLimits = hasTwist
				} else {
					j.EnableSwingLimits = true
					j.EnableTwistLimits = true
				}
			}
		} else {
			j.EnableSwingLimits = hasSwing
			j.EnableTwistLimits = hasTwist
		}
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "sixDof":
		j := physics3d.NewSixDOFJoint(bodyA, bodyB, localAnchorA, localAnchorB)
		localFrameA := rotA.Conjugate().Mul(jointRot).Norm()
		localFrameB := rotB.Conjugate().Mul(jointRot).Norm()
		if localFrameA != j.LocalFrameA || localFrameB != j.LocalFrameB {
			j.LocalFrameA = localFrameA
			j.LocalFrameB = localFrameB
		}
		if linAxes, _ := resolved["linear"].([]JointAxisDoc); len(linAxes) == 3 {
			for i, ax := range linAxes {
				j.Linear[i] = jointAxisConfig(ax)
			}
		}
		if angAxes, _ := resolved["angular"].([]JointAxisDoc); len(angAxes) == 3 {
			for i, ax := range angAxes {
				j.Angular[i] = jointAxisConfig(ax)
			}
		}
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	default:
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint3DComponentName,
			Field:     "kind",
			Msg:       fmt.Sprintf("unsupported joint3d kind %q", kind),
		}
	}
}

func normalizedQuat3D(q physics3d.Quat) physics3d.Quat {
	if q.LenSq() <= 1e-12 {
		return physics3d.QuatIdentity()
	}
	return q.Norm()
}

func (ps *PhysicsScene) attachJoint3D(jb *physicsJointBinding3D, j physics3d.Joint3D) {
	if ps.Joints3D == nil {
		ps.Joints3D = make(map[string]physics3d.Joint3D)
	}
	if ps.jointID3D == nil {
		ps.jointID3D = make(map[physics3d.Joint3D]string)
	}
	ps.World3D.AddJoint(j)
	ps.Joints3D[jb.objectID] = j
	ps.jointID3D[j] = jb.objectID
	jb.joint = j
	jb.broken = false
}

func (ps *PhysicsScene) registerJoint3D(bo *BuiltObject, world3D math3d.Transform) error {
	j, bodyAID, bodyBID, err := ps.buildJoint3D(bo, world3D)
	if err != nil {
		return err
	}
	if j == nil {
		return nil
	}
	jb := &physicsJointBinding3D{
		bo:       bo,
		objectID: bo.ID,
		bodyAID:  bodyAID,
		bodyBID:  bodyBID,
	}
	ps.attachJoint3D(jb, j)
	ps.joints3D = append(ps.joints3D, jb)
	return nil
}

// registerSingleJoint3D registers bo's joint3d component during object-by-object activation
// (such as data layer activation). If a referenced body belongs to an inactive scene object
// not yet activated in the same pass, the joint is recorded detached and built once both bodies exist.
func (ps *PhysicsScene) registerSingleJoint3D(bo *BuiltObject, world3D math3d.Transform) error {
	raw, ok := bo.Doc.Components[Joint3DComponentName]
	if !ok {
		return nil
	}
	_, _, bodyAID, bodyBID, err := resolveJoint3DComponent(bo.ID, raw)
	if err != nil {
		return err
	}
	hasA := ps.Bodies3D[bodyAID] != nil
	hasB := ps.Bodies3D[bodyBID] != nil
	if hasA && hasB {
		return ps.registerJoint3D(bo, world3D)
	}
	// If the missing body exists in the scene as an inactive object (for example, being activated
	// later in the same data-layer pass), keep the binding detached until that body is added.
	missingIsInactive := func(id string) bool {
		if ps.Scene == nil {
			return false
		}
		target := ps.Scene.Objects[id]
		return target != nil && !target.isDead() && !target.Active()
	}
	if (!hasA && !missingIsInactive(bodyAID)) || (!hasB && !missingIsInactive(bodyBID)) {
		return ps.registerJoint3D(bo, world3D)
	}
	ps.joints3D = append(ps.joints3D, &physicsJointBinding3D{
		bo:       bo,
		objectID: bo.ID,
		bodyAID:  bodyAID,
		bodyBID:  bodyBID,
	})
	return nil
}

func (ps *PhysicsScene) removeJointsForObject3D(objectID string) {
	if ps == nil || objectID == "" || len(ps.joints3D) == 0 {
		return
	}
	kept := ps.joints3D[:0]
	for _, jb := range ps.joints3D {
		if jb.objectID == objectID {
			if jb.joint != nil {
				if ps.World3D != nil {
					ps.World3D.RemoveJoint(jb.joint)
				}
				delete(ps.Joints3D, jb.objectID)
				delete(ps.jointID3D, jb.joint)
				jb.joint = nil
			}
			continue
		}
		if jb.bodyAID == objectID || jb.bodyBID == objectID {
			if jb.joint != nil {
				if ps.World3D != nil {
					ps.World3D.RemoveJoint(jb.joint)
				}
				delete(ps.Joints3D, jb.objectID)
				delete(ps.jointID3D, jb.joint)
				jb.joint = nil
			}
			jb.broken = false
		}
		kept = append(kept, jb)
	}
	clear(ps.joints3D[len(kept):])
	ps.joints3D = kept
}

func (ps *PhysicsScene) rebuildDetachedJoints3D(addedBodyID string) error {
	if ps == nil || addedBodyID == "" || len(ps.joints3D) == 0 {
		return nil
	}
	for _, jb := range ps.joints3D {
		if jb.joint != nil || jb.broken {
			continue
		}
		if jb.bodyAID != addedBodyID && jb.bodyBID != addedBodyID {
			continue
		}
		if jb.bo == nil || jb.bo.Doc == nil || jb.bo.isDead() || !jb.bo.Active() {
			continue
		}
		if ps.Bodies3D[jb.bodyAID] == nil || ps.Bodies3D[jb.bodyBID] == nil {
			continue
		}
		j, _, _, err := ps.buildJoint3D(jb.bo, builtObjectWorldTransform3D(jb.bo))
		if err != nil {
			return err
		}
		if j != nil {
			ps.attachJoint3D(jb, j)
		}
	}
	return nil
}

func (ps *PhysicsScene) handleJointBreakEvents3D() {
	if ps == nil || ps.World3D == nil {
		return
	}
	events := ps.World3D.JointBreakEvents()
	if len(events) == 0 {
		return
	}
	for _, ev := range events {
		objID, ok := ps.jointID3D[ev.Joint]
		if !ok {
			continue
		}
		delete(ps.Joints3D, objID)
		delete(ps.jointID3D, ev.Joint)
		for _, jb := range ps.joints3D {
			if jb.objectID == objID && jb.joint == ev.Joint {
				jb.joint = nil
				jb.broken = true
				break
			}
		}
		if ps.Signals != nil {
			if ps.Scene == nil {
				_ = ps.Signals.Emit(objID, Joint3DComponentName+".break", ev)
			} else if obj := ps.Scene.Objects[objID]; obj != nil && !obj.isDead() {
				_ = ps.Signals.Emit(objID, Joint3DComponentName+".break", ev)
			}
		}
	}
}
