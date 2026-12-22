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
	physicsJoint3DKinds = []string{"hinge", "ball", "slider", "fixed", "distance", "swingTwist", "sixDof", "gear", "rackAndPinion", "pulley", "path"}
	jointAxisModes      = []string{"free", "locked", "limited"}
	jointAxisDrives     = []string{"none", "position", "velocity"}
	jointPathRotations  = []string{"free", "tangent", "full"}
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
	// LimitRestitution is the limit bounce coefficient in [0, 1] when LimitStiffness is 0.
	LimitRestitution float64 `yaml:"limitRestitution,omitempty"`
	// LimitStiffness is the soft limit spring stiffness (> 0 enables soft limits; >= 0).
	LimitStiffness float64 `yaml:"limitStiffness,omitempty"`
	// LimitDamping is the soft limit damping coefficient (>= 0).
	LimitDamping float64 `yaml:"limitDamping,omitempty"`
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
		Doc:  "3D physics joint connecting two 3D bodies (hinge, ball, slider, fixed, distance, swingTwist, sixDof, gear, rackAndPinion, pulley, or path).",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "kind", Kind: FieldString, Default: "hinge", Enum: physicsJoint3DKinds, Doc: `Joint kind: "hinge", "ball", "slider", "fixed", "distance", "swingTwist", "sixDof", "gear", "rackAndPinion", "pulley", or "path".`},
			{Name: "bodyA", Kind: FieldObject, Default: "", Doc: "Object ID of the first 3D body; empty uses this object."},
			{Name: "bodyB", Kind: FieldObject, Default: "", Doc: "Object ID of the second 3D body, or of a static trimesh or heightfield collider object to anchor to (such as a door frame); empty anchors bodyA to the world at the joint's frame. gear, rackAndPinion, pulley, and path joints need a body here."},
			{Name: "anchorX", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Joint anchor X coordinate in this object's local space."},
			{Name: "anchorY", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Joint anchor Y coordinate in this object's local space."},
			{Name: "anchorZ", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Joint anchor Z coordinate in this object's local space."},
			{Name: "axisX", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local joint axis X component (normalized; defaults to +Y for hinge, swingTwist, gear, and rackAndPinion pinion, +X for slider when axisX/Y/Z are omitted)."},
			{Name: "axisY", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local joint axis Y component (normalized; defaults to +Y for hinge, swingTwist, gear, and rackAndPinion pinion, +X for slider when axisX/Y/Z are omitted)."},
			{Name: "axisZ", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local joint axis Z component (normalized; defaults to +Y for hinge, swingTwist, gear, and rackAndPinion pinion, +X for slider when axisX/Y/Z are omitted)."},
			{Name: "axisB", Kind: FieldVec3, Default: [3]float64{0, 0, 0}, Doc: "Local secondary axis [x, y, z] for gear (BodyB hinge axis) or rackAndPinion (BodyB slide axis); zero defaults to primary axis for gear and +X for rackAndPinion."},
			{Name: "ratio", Kind: FieldFloat, Default: 1.0, Step: 0.1, Doc: "Kinematic coupling ratio for gear (non-zero), rackAndPinion (meters per radian, non-zero), or pulley (> 0)."},
			{Name: "limits", Kind: FieldBool, Default: false, Doc: "Enable angular (hinge, ball cone, swingTwist) or linear (slider, path) limits."},
			{Name: "min", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Lower limit: radians for hinge, units for slider or path."},
			{Name: "max", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Upper limit: radians for hinge (or cone half-angle for ball), units for slider or path."},
			{Name: "limitRestitution", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "Joint limit bounce restitution in [0, 1] for hinge, ball, slider, swingTwist, pulley, or path (used when limitStiffness is 0)."},
			{Name: "limitStiffness", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Soft joint limit spring stiffness (> 0 enables soft limits) for hinge, ball, slider, swingTwist, pulley, or path."},
			{Name: "limitDamping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Soft joint limit damping coefficient (>= 0) for hinge, ball, slider, swingTwist, pulley, or path."},
			{Name: "minDistance", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.25, Doc: "Minimum allowed distance for a distance joint (>= 0)."},
			{Name: "maxDistance", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.25, Doc: "Maximum allowed distance for a distance joint (>= minDistance)."},
			{Name: "stiffness", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Spring stiffness for a distance joint (0 = rigid, > 0 = soft spring)."},
			{Name: "damping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Damping coefficient for a distance joint (>= 0)."},
			{Name: "anchorB", Kind: FieldVec3, Default: [3]float64{0, 0, 0}, Doc: "Optional attachment anchor [x, y, z] on bodyB in this object's local space for a pulley joint (zero or omitted attaches at bodyB's origin)."},
			{Name: "pulleyAnchorA", Kind: FieldVec3, Default: [3]float64{0, 0, 0}, Doc: "First pulley sheave position [x, y, z] in this object's local space for a pulley joint."},
			{Name: "pulleyAnchorB", Kind: FieldVec3, Default: [3]float64{0, 0, 0}, Doc: "Second pulley sheave position [x, y, z] in this object's local space for a pulley joint."},
			{Name: "minLength", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.25, Doc: "Minimum weighted rope length (lengthA + ratio*lengthB) for a pulley joint (>= 0)."},
			{Name: "maxLength", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.25, Doc: "Maximum weighted rope length (lengthA + ratio*lengthB) for a pulley joint (>= minLength; 0 or omitted uses the initial weighted length)."},
			{Name: "pathPoints", Kind: FieldVec3List, Doc: "Ordered 3D waypoints [[x, y, z], ...] in this object's local space for a path joint (at least 2 points with positive total length)."},
			{Name: "pathClosed", Kind: FieldBool, Default: false, Doc: "When true, closes a path joint into a continuous loop."},
			{Name: "pathRotation", Kind: FieldString, Default: "free", Enum: jointPathRotations, Doc: `Orientation constraint along a path joint: "free", "tangent", or "full".`},
			{Name: "localForward", Kind: FieldVec3, Default: [3]float64{0, 0, -1}, Doc: "BodyB local forward axis [x, y, z] aligned with the path tangent for pathRotation tangent or full."},
			{Name: "localUp", Kind: FieldVec3, Default: [3]float64{0, 1, 0}, Doc: "BodyB local up axis [x, y, z] aligned with the path frame up vector for pathRotation full."},
			{Name: "motorTargetVel", Kind: FieldFloat, Default: 0.0, Step: 0.5, Doc: "Motor target velocity (rad/s for hinge, units/s for slider or path)."},
			{Name: "motorTargetVelVec", Kind: FieldVec3, Default: [3]float64{0, 0, 0}, Doc: "3D angular velocity motor target [wx, wy, wz] in rad/s for a swingTwist joint."},
			{Name: "motorMax", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Maximum motor torque (hinge or swingTwist, N*m) or force (slider or path, N); active when > 0."},
			{Name: "driveTarget", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Position drive target (radians for hinge, units for slider or path)."},
			{Name: "driveTargetRot", Kind: FieldVec3, Default: [3]float64{0, 0, 0}, Doc: "Target relative Euler rotation [rx, ry, rz] in radians (Rz * Ry * Rx) for a swingTwist orientation drive."},
			{Name: "driveStiffness", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Position/orientation drive spring stiffness (>= 0)."},
			{Name: "driveDamping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Position/orientation drive damping coefficient (>= 0)."},
			{Name: "driveMax", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Maximum drive torque (hinge or swingTwist, N*m) or force (slider or path, N); 0 means unlimited."},
			{Name: "planeX", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local swing plane axis X component (swingTwist), the axis swingMin1/swingMax1 limit rotation around; orthogonalised against the twist axis, derived from it when planeX/Y/Z are omitted or all 0."},
			{Name: "planeY", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local swing plane axis Y component (swingTwist), the axis swingMin1/swingMax1 limit rotation around; orthogonalised against the twist axis, derived from it when planeX/Y/Z are omitted or all 0."},
			{Name: "planeZ", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local swing plane axis Z component (swingTwist), the axis swingMin1/swingMax1 limit rotation around; orthogonalised against the twist axis, derived from it when planeX/Y/Z are omitted or all 0."},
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
			{Name: "collideConnected", Kind: FieldBool, Default: false, Doc: "When true, the two connected bodies, or bodyA and the static trimesh or heightfield collider bodyB names, continue to collide with each other."},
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
		case "limitRestitution":
			x, ok := toFloat(v)
			if !ok {
				return JointAxisDoc{}, fmt.Sprintf("axis %d limitRestitution: want float, got %s", idx, describeValue(v))
			}
			ax.LimitRestitution = x
		case "limitStiffness":
			x, ok := toFloat(v)
			if !ok {
				return JointAxisDoc{}, fmt.Sprintf("axis %d limitStiffness: want float, got %s", idx, describeValue(v))
			}
			ax.LimitStiffness = x
		case "limitDamping":
			x, ok := toFloat(v)
			if !ok {
				return JointAxisDoc{}, fmt.Sprintf("axis %d limitDamping: want float, got %s", idx, describeValue(v))
			}
			ax.LimitDamping = x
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
			return JointAxisDoc{}, fmt.Sprintf("axis %d: unknown field %q (allowed: mode, min, max, limitRestitution, limitStiffness, limitDamping, drive, stiffness, damping, targetPos, targetVel, maxForce)", idx, k)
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
		{"limitRestitution", ax.LimitRestitution},
		{"limitStiffness", ax.LimitStiffness},
		{"limitDamping", ax.LimitDamping},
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
	if ax.LimitRestitution < 0 || ax.LimitRestitution > 1 {
		return JointAxisDoc{}, fmt.Sprintf("axis %d limitRestitution: value %v must be in [0, 1]", idx, ax.LimitRestitution)
	}
	if ax.LimitStiffness < 0 {
		return JointAxisDoc{}, fmt.Sprintf("axis %d limitStiffness: value %v must be non-negative", idx, ax.LimitStiffness)
	}
	if ax.LimitDamping < 0 {
		return JointAxisDoc{}, fmt.Sprintf("axis %d limitDamping: value %v must be non-negative", idx, ax.LimitDamping)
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
		Mode:             ax.Mode,
		Min:              normZero64(ax.Min),
		Max:              normZero64(ax.Max),
		LimitRestitution: normZero64(ax.LimitRestitution),
		LimitStiffness:   normZero64(ax.LimitStiffness),
		LimitDamping:     normZero64(ax.LimitDamping),
		Drive:            ax.Drive,
		Stiffness:        normZero64(ax.Stiffness),
		Damping:          normZero64(ax.Damping),
		TargetPos:        normZero64(ax.TargetPos),
		TargetVel:        normZero64(ax.TargetVel),
		MaxForce:         normZero64(ax.MaxForce),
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
			{Name: "limitRestitution", Schema: &jsonschema.Schema{
				Types:       []jsonschema.Type{jsonschema.TypeNumber},
				Minimum:     Float64(0),
				Maximum:     Float64(1),
				Description: "Limit bounce restitution in [0, 1] when limitStiffness is 0.",
			}},
			{Name: "limitStiffness", Schema: &jsonschema.Schema{
				Types:       []jsonschema.Type{jsonschema.TypeNumber},
				Minimum:     Float64(0),
				Description: "Soft limit spring stiffness (> 0 enables soft limits; >= 0).",
			}},
			{Name: "limitDamping", Schema: &jsonschema.Schema{
				Types:       []jsonschema.Type{jsonschema.TypeNumber},
				Minimum:     Float64(0),
				Description: "Soft limit damping coefficient (>= 0).",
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
		if ax.LimitRestitution != 0 {
			addKV("limitRestitution", pointScalarNode(ax.LimitRestitution))
		}
		if ax.LimitStiffness != 0 {
			addKV("limitStiffness", pointScalarNode(ax.LimitStiffness))
		}
		if ax.LimitDamping != 0 {
			addKV("limitDamping", pointScalarNode(ax.LimitDamping))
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
		Mode:             mode,
		Min:              float32(ax.Min),
		Max:              float32(ax.Max),
		LimitRestitution: float32(ax.LimitRestitution),
		LimitStiffness:   float32(ax.LimitStiffness),
		LimitDamping:     float32(ax.LimitDamping),
		Drive:            drive,
		Stiffness:        float32(ax.Stiffness),
		Damping:          float32(ax.Damping),
		TargetPos:        float32(ax.TargetPos),
		TargetVel:        float32(ax.TargetVel),
		MaxForce:         float32(ax.MaxForce),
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
	// ignored holds the static colliders of bodyB's object whose collision with bodyA the attached joint disabled.
	ignored ignoredStatic3D
}

// ignoredStatic3D is a joint's bodyA and the static trimesh and heightfield collider IDs of bodyB's object that it must not collide with while the joint holds.
type ignoredStatic3D struct {
	body *physics3d.Body
	ids  []int
}

// jointTargets3D resolves the object IDs a joint3d names: to a body, or for bodyB also to the static trimesh and heightfield colliders of an object that has no body.
type jointTargets3D struct {
	bodies       map[string]*physics3d.Body
	triMeshes    map[string]*physics3d.TriMeshCollider
	heightfields map[string]*physics3d.HeightfieldCollider
}

// staticIDs returns the IDs of the static colliders the object id owns.
func (t jointTargets3D) staticIDs(id string) []int {
	var ids []int
	if tm := t.triMeshes[id]; tm != nil {
		ids = append(ids, tm.ID)
	}
	if hf := t.heightfields[id]; hf != nil {
		ids = append(ids, hf.ID)
	}
	return ids
}

// has reports whether id names a body or a static collider object a joint can anchor to.
func (t jointTargets3D) has(id string) bool {
	return t.bodies[id] != nil || t.triMeshes[id] != nil || t.heightfields[id] != nil
}

// jointKindNeedsBodyB reports whether a joint kind couples two bodies and so cannot anchor to the world, as physics3d requires for these joints.
func jointKindNeedsBodyB(kind string) bool {
	switch kind {
	case "gear", "rackAndPinion", "pulley", "path":
		return true
	default:
		return false
	}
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
		switch f.Kind {
		case FieldFloat:
			v := resolved[f.Name].(float64)
			if !isFinite64(v) || !isFinite64(float64(float32(v))) {
				return nil, nil, "", "", &ComponentError{
					Object:    objID,
					Component: Joint3DComponentName,
					Field:     f.Name,
					Msg:       fmt.Sprintf("value %v must be finite", v),
				}
			}
		case FieldVec3:
			v := resolved[f.Name].([3]float64)
			for i, c := range v {
				if !isFinite64(c) || !isFinite64(float64(float32(c))) {
					return nil, nil, "", "", &ComponentError{
						Object:    objID,
						Component: Joint3DComponentName,
						Field:     f.Name,
						Msg:       fmt.Sprintf("element %d value %v must be finite", i, c),
					}
				}
			}
		case FieldVec3List:
			pts, _ := resolved[f.Name].([][3]float64)
			for pi, pt := range pts {
				for ci, c := range pt {
					if !isFinite64(c) || !isFinite64(float64(float32(c))) {
						return nil, nil, "", "", &ComponentError{
							Object:    objID,
							Component: Joint3DComponentName,
							Field:     f.Name,
							Msg:       fmt.Sprintf("point %d element %d value %v must be finite", pi, ci, c),
						}
					}
				}
			}
		}
	}

	bodyARef, _ := resolved["bodyA"].(ObjectRef)
	bodyBRef, _ := resolved["bodyB"].(ObjectRef)
	bodyBID = bodyBRef.ID
	if kind := resolved["kind"].(string); bodyBID == "" && jointKindNeedsBodyB(kind) {
		return nil, nil, "", "", &ComponentError{
			Object:    objID,
			Component: Joint3DComponentName,
			Field:     "bodyB",
			Msg:       fmt.Sprintf("bodyB is required for a %s joint", kind),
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

	kind := resolved["kind"].(string)
	if hasPlaneAxis(resolved) {
		if kind != "swingTwist" {
			return nil, nil, "", "", &ComponentError{
				Object:    objID,
				Component: Joint3DComponentName,
				Field:     "planeX",
				Msg:       fmt.Sprintf("planeX/planeY/planeZ apply only to swingTwist joints, not %q (a sixDof frame follows the joint object's rotation)", kind),
			}
		}
		if _, ok := swingPlaneAxis(resolved, hasAxis); !ok {
			return nil, nil, "", "", &ComponentError{
				Object:    objID,
				Component: Joint3DComponentName,
				Field:     "planeX",
				Msg:       "plane axis must be longer than 1e-6 and must not be parallel to the twist axis",
			}
		}
	}

	if kind == "ball" && resolved["limits"].(bool) && maxV < 0 {
		return nil, nil, "", "", &ComponentError{
			Object:    objID,
			Component: Joint3DComponentName,
			Field:     "max",
			Msg:       fmt.Sprintf("max cone limit (%v) must be non-negative for ball joint", maxV),
		}
	}

	fieldErr := func(field, msg string) (map[string]any, map[string]any, string, string, error) {
		return nil, nil, "", "", &ComponentError{
			Object:    objID,
			Component: Joint3DComponentName,
			Field:     field,
			Msg:       msg,
		}
	}
	// Fields that only some kinds read are refused on the other kinds only when they hold a non-default value: the editor's Add Component fills every field with its default and the inspector cannot delete keys, so a default must never block a build. Fields that existed before the gear, rackAndPinion, pulley, and path kinds were added are not refused at all, because older scenes may carry them on kinds that ignore them.
	defaults := make(map[string]any, len(Joint3DComponent().Fields))
	for _, f := range Joint3DComponent().Fields {
		defaults[f.Name] = f.Default
	}
	disallowUnless := func(field string, allowed ...string) error {
		if slices.Contains(allowed, kind) || isJoint3DFieldDefault(resolved[field], defaults[field]) {
			return nil
		}
		return &ComponentError{
			Object:    objID,
			Component: Joint3DComponentName,
			Field:     field,
			Msg:       fmt.Sprintf("%s is not valid for joint3d kind %q; remove it or reset it to its default", field, kind),
		}
	}

	for _, check := range []struct {
		field   string
		allowed []string
	}{
		{"ratio", []string{"gear", "rackAndPinion", "pulley"}},
		{"axisB", []string{"gear", "rackAndPinion"}},
		{"anchorB", []string{"pulley"}},
		{"pulleyAnchorA", []string{"pulley"}},
		{"pulleyAnchorB", []string{"pulley"}},
		{"minLength", []string{"pulley"}},
		{"maxLength", []string{"pulley"}},
		{"pathPoints", []string{"path"}},
		{"pathClosed", []string{"path"}},
		{"pathRotation", []string{"path"}},
		{"localForward", []string{"path"}},
		{"localUp", []string{"path"}},
		{"driveTargetRot", []string{"swingTwist"}},
		{"motorTargetVelVec", []string{"swingTwist"}},
		{"limitRestitution", []string{"hinge", "ball", "slider", "swingTwist", "pulley", "path"}},
		{"limitStiffness", []string{"hinge", "ball", "slider", "swingTwist", "pulley", "path"}},
		{"limitDamping", []string{"hinge", "ball", "slider", "swingTwist", "pulley", "path"}},
	} {
		if err := disallowUnless(check.field, check.allowed...); err != nil {
			return nil, nil, "", "", err
		}
	}

	switch kind {
	case "gear", "rackAndPinion":
		ratio := resolved["ratio"].(float64)
		if math.Abs(ratio) <= 1e-8 {
			return fieldErr("ratio", fmt.Sprintf("ratio (%v) must be non-zero for %s joint", ratio, kind))
		}
		// A zero axisB, the default the editor fills in, selects the kind's default secondary axis.
		if ab := resolved["axisB"].([3]float64); ab != ([3]float64{}) && ab[0]*ab[0]+ab[1]*ab[1]+ab[2]*ab[2] <= 1e-12 {
			return fieldErr("axisB", "axisB must be zero (default axis) or have non-zero length")
		}
	case "pulley":
		ratio := resolved["ratio"].(float64)
		if ratio <= 1e-8 {
			return fieldErr("ratio", fmt.Sprintf("ratio (%v) must be positive for pulley joint", ratio))
		}
		minL := resolved["minLength"].(float64)
		maxL := resolved["maxLength"].(float64)
		// A zero maxLength, the default the editor fills in, uses the initial weighted rope length.
		if maxL > 0 {
			if minL > maxL {
				return fieldErr("minLength", fmt.Sprintf("minLength (%v) must not exceed maxLength (%v)", minL, maxL))
			}
		}
	case "path":
		pts, _ := resolved["pathPoints"].([][3]float64)
		if len(pts) < 2 {
			return fieldErr("pathPoints", fmt.Sprintf("path joint requires at least 2 pathPoints, got %d", len(pts)))
		}
		closed := resolved["pathClosed"].(bool)
		numSegs := len(pts) - 1
		if closed {
			numSegs = len(pts)
		}
		var total float64
		for i := range numSegs {
			a := pts[i]
			b := pts[(i+1)%len(pts)]
			dx, dy, dz := b[0]-a[0], b[1]-a[1], b[2]-a[2]
			total += math.Sqrt(dx*dx + dy*dy + dz*dz)
		}
		if total <= 1e-6 {
			return fieldErr("pathPoints", "pathPoints must have positive total length")
		}
		fwd := resolved["localForward"].([3]float64)
		fwdLenSq := fwd[0]*fwd[0] + fwd[1]*fwd[1] + fwd[2]*fwd[2]
		if fwdLenSq <= 1e-12 {
			return fieldErr("localForward", "localForward must have non-zero length")
		}
		up := resolved["localUp"].([3]float64)
		upLenSq := up[0]*up[0] + up[1]*up[1] + up[2]*up[2]
		if upLenSq <= 1e-12 {
			return fieldErr("localUp", "localUp must have non-zero length")
		}
		if resolved["pathRotation"].(string) == "full" {
			cx := fwd[1]*up[2] - fwd[2]*up[1]
			cy := fwd[2]*up[0] - fwd[0]*up[2]
			cz := fwd[0]*up[1] - fwd[1]*up[0]
			if (cx*cx+cy*cy+cz*cz)/(fwdLenSq*upLenSq) <= 1e-10 {
				return fieldErr("localUp", "localForward and localUp must not be parallel when pathRotation is full")
			}
		}
	}

	return resolved, rawMap, bodyAID, bodyBID, nil
}

// isJoint3DFieldDefault reports whether a resolved joint3d field value equals the field's default; an empty point list counts as the nil default.
func isJoint3DFieldDefault(v, def any) bool {
	if pts, ok := v.([][3]float64); ok {
		return len(pts) == 0
	}
	return v == def
}

// minSwingPlaneSin is the smallest sine of the angle between an authored swingTwist plane axis and its twist axis; anything closer to parallel leaves too little perpendicular component to orient the swing limits reliably in float32.
const minSwingPlaneSin = 1e-3

// hasPlaneAxis reports whether planeX/Y/Z author a swing plane axis. All three at their default 0 mean the derived axis, not a zero-length one, because Editor.AddComponent writes every registered field at its default and a scene holding those zeros must build like one that omits them.
func hasPlaneAxis(resolved map[string]any) bool {
	return resolved["planeX"].(float64) != 0 || resolved["planeY"].(float64) != 0 || resolved["planeZ"].(float64) != 0
}

// swingPlaneAxis returns the authored planeX/Y/Z orthogonalised against the twist axis (axisX/Y/Z, or +Y when hasAxis is false) and normalised, both in the joint object's local space. It reports false when the plane axis is too short or parallel to the twist axis.
func swingPlaneAxis(resolved map[string]any, hasAxis bool) (physics3d.Vec3, bool) {
	tx, ty, tz := 0.0, 1.0, 0.0
	if hasAxis {
		tx, ty, tz = resolved["axisX"].(float64), resolved["axisY"].(float64), resolved["axisZ"].(float64)
		invLen := 1 / math.Sqrt(tx*tx+ty*ty+tz*tz)
		tx, ty, tz = tx*invLen, ty*invLen, tz*invLen
	}
	px, py, pz := resolved["planeX"].(float64), resolved["planeY"].(float64), resolved["planeZ"].(float64)
	pLen := math.Sqrt(px*px + py*py + pz*pz)
	if pLen <= 1e-6 {
		return physics3d.Vec3{}, false
	}
	d := px*tx + py*ty + pz*tz
	px, py, pz = px-d*tx, py-d*ty, pz-d*tz
	perpLen := math.Sqrt(px*px + py*py + pz*pz)
	if perpLen <= minSwingPlaneSin*pLen {
		return physics3d.Vec3{}, false
	}
	return physics3d.Vec3{X: float32(px / perpLen), Y: float32(py / perpLen), Z: float32(pz / perpLen)}, true
}

func (ps *PhysicsScene) jointTargets() jointTargets3D {
	return jointTargets3D{bodies: ps.Bodies3D, triMeshes: ps.TriMeshes3D, heightfields: ps.Heightfields3D}
}

func (ps *PhysicsScene) buildJoint3D(bo *BuiltObject, world3D math3d.Transform) (physics3d.Joint3D, string, string, ignoredStatic3D, error) {
	if bo == nil || bo.Doc == nil {
		return nil, "", "", ignoredStatic3D{}, nil
	}
	return buildJoint3DFromTargets(ps.jointTargets(), bo.Doc, world3D)
}

// buildJoint3DFromTargets builds o's joint3d. Besides the joint and its object IDs it returns the static colliders of bodyB's object that bodyA must stop colliding with, which is empty when collideConnected is true.
func buildJoint3DFromTargets(targets jointTargets3D, o *ObjectDoc, world3D math3d.Transform) (physics3d.Joint3D, string, string, ignoredStatic3D, error) {
	j, bodyAID, bodyBID, err := buildJoint3DConstraint(targets, o, world3D)
	if err != nil || j == nil {
		return j, bodyAID, bodyBID, ignoredStatic3D{}, err
	}
	var ignored ignoredStatic3D
	// The component already resolved, so collideConnected is either absent (false) or a bool.
	rawMap, _ := o.Components[Joint3DComponentName].(map[string]any)
	if collide, _ := rawMap["collideConnected"].(bool); !collide && bodyBID != "" {
		if ids := targets.staticIDs(bodyBID); len(ids) > 0 {
			ignored = ignoredStatic3D{body: targets.bodies[bodyAID], ids: ids}
		}
	}
	return j, bodyAID, bodyBID, ignored, nil
}

func buildJoint3DConstraint(targets jointTargets3D, o *ObjectDoc, world3D math3d.Transform) (physics3d.Joint3D, string, string, error) {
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

	bodyA := targets.bodies[bodyAID]
	if bodyA == nil {
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint3DComponentName,
			Field:     "bodyA",
			Msg:       fmt.Sprintf("unknown 3D body %q", bodyAID),
		}
	}
	// A nil bodyB anchors bodyA to the world: an omitted bodyB, or an object that has only static trimesh or heightfield colliders, which never move.
	var bodyB *physics3d.Body
	if bodyBID != "" {
		bodyB = targets.bodies[bodyBID]
		if bodyB == nil && !targets.has(bodyBID) {
			return nil, "", "", &ComponentError{
				Object:    o.ID,
				Component: Joint3DComponentName,
				Field:     "bodyB",
				Msg:       fmt.Sprintf("unknown 3D body %q", bodyBID),
			}
		}
	}
	kind := resolved["kind"].(string)
	if bodyB == nil && jointKindNeedsBodyB(kind) {
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint3DComponentName,
			Field:     "bodyB",
			Msg:       fmt.Sprintf("bodyB must name a 3D body for a %s joint, not a static collider", kind),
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
	if bodyB != nil && bodyB.IsTrigger {
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint3DComponentName,
			Field:     "bodyB",
			Msg:       fmt.Sprintf("body %q is a trigger and cannot be jointed", bodyBID),
		}
	}
	if bodyB == nil && !isDynamicBody3D(bodyA) {
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint3DComponentName,
			Field:     "bodyA",
			Msg:       fmt.Sprintf("bodyA (%q) must be dynamic when the joint anchors to the world", bodyAID),
		}
	}
	if bodyB != nil && !isDynamicBody3D(bodyA) && !isDynamicBody3D(bodyB) {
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
	// The world frame of a nil bodyB sits at the origin with no rotation, as physics3d treats a nil joint body.
	rotB, posB := physics3d.QuatIdentity(), physics3d.Vec3{}
	if bodyB != nil {
		rotB, posB = normalizedQuat3D(bodyB.Rot), bodyB.Pos
	}
	jointRot := normalizedQuat3D(physics3d.Quat{X: world3D.Rot.X, Y: world3D.Rot.Y, Z: world3D.Rot.Z, W: world3D.Rot.W})

	localAnchorA := rotA.Conjugate().RotateVec(worldAnchor.Sub(bodyA.Pos))
	localAnchorB := rotB.Conjugate().RotateVec(worldAnchor.Sub(posB))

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
	limitRestitution := float32(resolved["limitRestitution"].(float64))
	limitStiffness := float32(resolved["limitStiffness"].(float64))
	limitDamping := float32(resolved["limitDamping"].(float64))
	hasAnchor := hasKey(rawMap, "anchorX") || hasKey(rawMap, "anchorY") || hasKey(rawMap, "anchorZ")

	resolveAxisB := func(defaultAxis physics3d.Vec3) physics3d.Vec3 {
		localAxis := defaultAxis
		if ab := resolved["axisB"].([3]float64); ab != ([3]float64{}) {
			invLen := 1 / math.Sqrt(ab[0]*ab[0]+ab[1]*ab[1]+ab[2]*ab[2])
			localAxis = physics3d.Vec3{
				X: float32(ab[0] * invLen),
				Y: float32(ab[1] * invLen),
				Z: float32(ab[2] * invLen),
			}
		}
		worldAxis := jointRot.RotateVec(localAxis).Norm()
		return rotB.Conjugate().RotateVec(worldAxis).Norm()
	}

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
		j.LimitRestitution = limitRestitution
		j.LimitStiffness = limitStiffness
		j.LimitDamping = limitDamping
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
		j.LimitRestitution = limitRestitution
		j.LimitStiffness = limitStiffness
		j.LimitDamping = limitDamping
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
		j.LimitRestitution = limitRestitution
		j.LimitStiffness = limitStiffness
		j.LimitDamping = limitDamping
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
		var j *physics3d.SwingTwistJoint
		if hasPlaneAxis(resolved) {
			// resolveJoint3DComponent has already rejected a too-short or twist-parallel plane axis.
			planeLocal, _ := swingPlaneAxis(resolved, hasAxis)
			planeA := rotA.Conjugate().RotateVec(jointRot.RotateVec(planeLocal)).Norm()
			j = &physics3d.SwingTwistJoint{
				BodyA:        bodyA,
				BodyB:        bodyB,
				LocalAnchorA: localAnchorA,
				LocalAnchorB: localAnchorB,
				TwistAxisA:   axA,
				PlaneAxisA:   planeA,
			}
			// TwistAngle aligns TwistAxisB and PlaneAxisB to the bodies' current poses, as NewSwingTwistJoint does, so the joint starts at zero swing and twist.
			_ = j.TwistAngle()
		} else {
			j = physics3d.NewSwingTwistJoint(bodyA, bodyB, localAnchorA, localAnchorB, axA)
		}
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
		j.LimitRestitution = limitRestitution
		j.LimitStiffness = limitStiffness
		j.LimitDamping = limitDamping
		if hasKey(rawMap, "motorTargetVelVec") {
			mv := resolved["motorTargetVelVec"].([3]float64)
			worldMV := jointRot.RotateVec(physics3d.Vec3{X: float32(mv[0]), Y: float32(mv[1]), Z: float32(mv[2])})
			j.MotorTargetVel = rotA.Conjugate().RotateVec(worldMV)
		}
		j.MotorMaxTorque = float32(resolved["motorMax"].(float64))
		if hasKey(rawMap, "driveTargetRot") {
			dr := resolved["driveTargetRot"].([3]float64)
			qEuler := eulerXYZToQuat3D(float32(dr[0]), float32(dr[1]), float32(dr[2]))
			if rotA == jointRot {
				j.DriveTargetRot = qEuler
			} else {
				relFrame := rotA.Conjugate().Mul(jointRot).Norm()
				j.DriveTargetRot = relFrame.Mul(qEuler).Mul(relFrame.Conjugate()).Norm()
			}
		}
		j.DriveStiffness = float32(resolved["driveStiffness"].(float64))
		j.DriveDamping = float32(resolved["driveDamping"].(float64))
		j.DriveMaxTorque = float32(resolved["driveMax"].(float64))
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

	case "gear":
		axA, defaultB := resolveLocalAxes(physics3d.Vec3{Y: 1})
		axB := defaultB
		if resolved["axisB"].([3]float64) != ([3]float64{}) {
			axB = resolveAxisB(physics3d.Vec3{Y: 1})
		}
		ratio := float32(resolved["ratio"].(float64))
		j, err := physics3d.NewGearJoint(bodyA, bodyB, axA, axB, ratio)
		if err != nil {
			return nil, "", "", &ComponentError{
				Object:    o.ID,
				Component: Joint3DComponentName,
				Field:     "ratio",
				Msg:       err.Error(),
			}
		}
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "rackAndPinion":
		axA, _ := resolveLocalAxes(physics3d.Vec3{Y: 1})
		axB := resolveAxisB(physics3d.Vec3{X: 1})
		ratio := float32(resolved["ratio"].(float64))
		j, err := physics3d.NewRackAndPinionJoint(bodyA, bodyB, axA, axB, ratio)
		if err != nil {
			return nil, "", "", &ComponentError{
				Object:    o.ID,
				Component: Joint3DComponentName,
				Field:     "ratio",
				Msg:       err.Error(),
			}
		}
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "pulley":
		pa := resolved["pulleyAnchorA"].([3]float64)
		pb := resolved["pulleyAnchorB"].([3]float64)
		wPA := world3D.TransformPoint(math3d.Vec3{X: float32(pa[0]), Y: float32(pa[1]), Z: float32(pa[2])})
		wPB := world3D.TransformPoint(math3d.Vec3{X: float32(pb[0]), Y: float32(pb[1]), Z: float32(pb[2])})
		worldAnchorA := physics3d.Vec3{X: wPA.X, Y: wPA.Y, Z: wPA.Z}
		worldAnchorB := physics3d.Vec3{X: wPB.X, Y: wPB.Y, Z: wPB.Z}
		var locA, locB physics3d.Vec3
		if hasAnchor {
			locA = localAnchorA
		}
		// A zero anchorB, the default the editor fills in, attaches rope B at bodyB's origin.
		if ab := resolved["anchorB"].([3]float64); ab != ([3]float64{}) {
			wAB := world3D.TransformPoint(math3d.Vec3{X: float32(ab[0]), Y: float32(ab[1]), Z: float32(ab[2])})
			locB = rotB.Conjugate().RotateVec(physics3d.Vec3{X: wAB.X, Y: wAB.Y, Z: wAB.Z}.Sub(posB))
		}
		ratio := float32(resolved["ratio"].(float64))
		minLen := float32(resolved["minLength"].(float64))
		maxLen := float32(resolved["maxLength"].(float64))
		if maxLen <= 0 {
			attachA := bodyA.Pos.Add(rotA.RotateVec(locA))
			attachB := posB.Add(rotB.RotateVec(locB))
			initLen := attachA.Dist(worldAnchorA) + ratio*attachB.Dist(worldAnchorB)
			if initLen <= 1e-6 {
				return nil, "", "", &ComponentError{
					Object:    o.ID,
					Component: Joint3DComponentName,
					Field:     "maxLength",
					Msg:       "initial pulley rope length is zero; set maxLength or separate bodies from pulley anchors",
				}
			}
			if initLen < minLen {
				return nil, "", "", &ComponentError{
					Object:    o.ID,
					Component: Joint3DComponentName,
					Field:     "minLength",
					Msg:       fmt.Sprintf("minLength (%v) exceeds initial pulley rope length (%v)", minLen, initLen),
				}
			}
			maxLen = initLen
		}
		j, err := physics3d.NewPulleyJoint(bodyA, bodyB, locA, locB, worldAnchorA, worldAnchorB, ratio, minLen, maxLen)
		if err != nil {
			return nil, "", "", &ComponentError{
				Object:    o.ID,
				Component: Joint3DComponentName,
				Field:     "maxLength",
				Msg:       err.Error(),
			}
		}
		j.LimitRestitution = limitRestitution
		j.LimitStiffness = limitStiffness
		j.LimitDamping = limitDamping
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "path":
		rawPts, _ := resolved["pathPoints"].([][3]float64)
		pts := make([]physics3d.Vec3, len(rawPts))
		for i, pt := range rawPts {
			wp := world3D.TransformPoint(math3d.Vec3{X: float32(pt[0]), Y: float32(pt[1]), Z: float32(pt[2])})
			pts[i] = rotA.Conjugate().RotateVec(physics3d.Vec3{X: wp.X, Y: wp.Y, Z: wp.Z}.Sub(bodyA.Pos))
		}
		var locB physics3d.Vec3
		if hasAnchor {
			locB = localAnchorB
		}
		closed := resolved["pathClosed"].(bool)
		j, err := physics3d.NewPathJoint(bodyA, bodyB, locB, pts, closed)
		if err != nil {
			return nil, "", "", &ComponentError{
				Object:    o.ID,
				Component: Joint3DComponentName,
				Field:     "pathPoints",
				Msg:       err.Error(),
			}
		}
		switch resolved["pathRotation"].(string) {
		case "tangent":
			j.RotationMode = physics3d.PathRotationTangent
		case "full":
			j.RotationMode = physics3d.PathRotationFull
		default:
			j.RotationMode = physics3d.PathRotationFree
		}
		fwd := resolved["localForward"].([3]float64)
		j.LocalForwardB = physics3d.Vec3{X: float32(fwd[0]), Y: float32(fwd[1]), Z: float32(fwd[2])}.Norm()
		up := resolved["localUp"].([3]float64)
		j.LocalUpB = physics3d.Vec3{X: float32(up[0]), Y: float32(up[1]), Z: float32(up[2])}.Norm()
		j.EnableLimits = resolved["limits"].(bool)
		j.MinDistance = float32(resolved["min"].(float64))
		j.MaxDistance = float32(resolved["max"].(float64))
		j.LimitRestitution = limitRestitution
		j.LimitStiffness = limitStiffness
		j.LimitDamping = limitDamping
		j.MotorTargetVel = float32(resolved["motorTargetVel"].(float64))
		j.MotorMaxForce = float32(resolved["motorMax"].(float64))
		j.DriveTargetPos = float32(resolved["driveTarget"].(float64))
		j.DriveStiffness = float32(resolved["driveStiffness"].(float64))
		j.DriveDamping = float32(resolved["driveDamping"].(float64))
		j.DriveMaxForce = float32(resolved["driveMax"].(float64))
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		if err := j.Validate(); err != nil {
			return nil, "", "", &ComponentError{
				Object:    o.ID,
				Component: Joint3DComponentName,
				Field:     "pathPoints",
				Msg:       err.Error(),
			}
		}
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

func (ps *PhysicsScene) attachJoint3D(jb *physicsJointBinding3D, j physics3d.Joint3D, ignored ignoredStatic3D) {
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
	jb.ignored = ignored
	for _, id := range ignored.ids {
		ps.World3D.IgnoreStaticCollision(ignored.body, id)
	}
}

// releaseIgnored3D re-enables the static collisions jb's joint disabled, except those another attached joint still disables.
func (ps *PhysicsScene) releaseIgnored3D(jb *physicsJointBinding3D) {
	ignored := jb.ignored
	jb.ignored = ignoredStatic3D{}
	if ps.World3D == nil || ignored.body == nil {
		return
	}
	for _, id := range ignored.ids {
		held := false
		for _, other := range ps.joints3D {
			if other != jb && other.joint != nil && other.ignored.body == ignored.body && slices.Contains(other.ignored.ids, id) {
				held = true
				break
			}
		}
		if !held {
			ps.World3D.AllowStaticCollision(ignored.body, id)
		}
	}
}

func (ps *PhysicsScene) registerJoint3D(bo *BuiltObject, world3D math3d.Transform) error {
	j, bodyAID, bodyBID, ignored, err := ps.buildJoint3D(bo, world3D)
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
	ps.attachJoint3D(jb, j, ignored)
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
	targets := ps.jointTargets()
	hasA := ps.Bodies3D[bodyAID] != nil
	hasB := bodyBID == "" || targets.has(bodyBID)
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
			ps.detachJoint3D(jb)
			continue
		}
		if jb.bodyAID == objectID || jb.bodyBID == objectID {
			ps.detachJoint3D(jb)
			jb.broken = false
		}
		kept = append(kept, jb)
	}
	clear(ps.joints3D[len(kept):])
	ps.joints3D = kept
}

// detachJoint3D removes jb's joint from the world, if attached, and re-enables the static collisions it disabled.
func (ps *PhysicsScene) detachJoint3D(jb *physicsJointBinding3D) {
	if jb.joint == nil {
		return
	}
	if ps.World3D != nil {
		ps.World3D.RemoveJoint(jb.joint)
	}
	delete(ps.Joints3D, jb.objectID)
	delete(ps.jointID3D, jb.joint)
	jb.joint = nil
	ps.releaseIgnored3D(jb)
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
		if ps.Bodies3D[jb.bodyAID] == nil || (jb.bodyBID != "" && !ps.jointTargets().has(jb.bodyBID)) {
			continue
		}
		j, _, _, ignored, err := ps.buildJoint3D(jb.bo, builtObjectWorldTransform3D(jb.bo))
		if err != nil {
			return err
		}
		if j != nil {
			ps.attachJoint3D(jb, j, ignored)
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
				ps.releaseIgnored3D(jb)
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
