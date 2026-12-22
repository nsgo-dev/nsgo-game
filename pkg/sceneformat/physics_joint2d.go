package sceneformat

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo/core"
)

var physicsJoint2DKinds = []string{"revolute", "distance", "rope", "spring", "prismatic", "weld", "wheel"}

// Joint2DComponent returns the ComponentType schema for the built-in "joint2d" component.
func Joint2DComponent() ComponentType {
	return ComponentType{
		Name: Joint2DComponentName,
		Doc:  "2D physics joint connecting two 2D rigid bodies (revolute, distance, rope, spring, prismatic, weld, or wheel).",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "kind", Kind: FieldString, Default: "revolute", Enum: physicsJoint2DKinds, Doc: `Joint kind: "revolute", "distance", "rope", "spring", "prismatic", "weld", or "wheel".`},
			{Name: "bodyA", Kind: FieldObject, Default: "", Doc: "Object ID of the first 2D rigid body; empty uses this object."},
			{Name: "bodyB", Kind: FieldObject, Default: "", Doc: "Object ID of the second 2D rigid body (required)."},
			{Name: "anchorAX", Kind: FieldFloat, Default: 0.0, Step: 1.0, Doc: "Local anchor X coordinate on bodyA (when all four anchor fields are 0 on revolute, prismatic, weld, or wheel joints, this object's world position is used as the shared anchor)."},
			{Name: "anchorAY", Kind: FieldFloat, Default: 0.0, Step: 1.0, Doc: "Local anchor Y coordinate on bodyA."},
			{Name: "anchorBX", Kind: FieldFloat, Default: 0.0, Step: 1.0, Doc: "Local anchor X coordinate on bodyB."},
			{Name: "anchorBY", Kind: FieldFloat, Default: 0.0, Step: 1.0, Doc: "Local anchor Y coordinate on bodyB."},
			{Name: "axisX", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local joint axis X component for prismatic (defaults to +X) or wheel (defaults to +Y) when axisX and axisY are omitted."},
			{Name: "axisY", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Local joint axis Y component for prismatic (defaults to +X) or wheel (defaults to +Y) when axisX and axisY are omitted."},
			{Name: "length", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Target length for distance, rest length for spring, or max length for rope (0 initializes from the initial anchor distance)."},
			{Name: "minLength", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Minimum allowed distance for a distance joint (>= 0)."},
			{Name: "maxLength", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Maximum allowed distance for a distance or rope joint (>= minLength; 0 uses length or initial anchor distance)."},
			{Name: "enableLimit", Kind: FieldBool, Default: false, Doc: "Enable angular limits (revolute) or linear travel limits (prismatic, wheel)."},
			{Name: "lowerLimit", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Lower limit: radians for revolute, points for prismatic or wheel."},
			{Name: "upperLimit", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Upper limit: radians for revolute, points for prismatic or wheel."},
			{Name: "enableMotor", Kind: FieldBool, Default: false, Doc: "Enable angular motor (revolute, wheel) or linear motor (prismatic)."},
			{Name: "motorSpeed", Kind: FieldFloat, Default: 0.0, Step: 0.5, Doc: "Target motor speed: rad/s for revolute or wheel, points/s for prismatic."},
			{Name: "maxMotorForce", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10.0, Doc: "Maximum linear motor force for a prismatic joint (>= 0)."},
			{Name: "maxMotorTorque", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10.0, Doc: "Maximum angular motor torque for a revolute or wheel joint (>= 0)."},
			{Name: "frequencyHz", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Harmonic softness or suspension natural frequency in Hz (> 0 enables soft constraint on revolute, distance, rope, weld, or wheel)."},
			{Name: "dampingRatio", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Dimensionless damping ratio paired with frequencyHz (0 = undamped, 1 = critically damped)."},
			{Name: "stiffness", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1.0, Doc: "Direct spring stiffness for spring, weld, or wheel (>= 0), or constraint stiffness in (0, 1] for distance or rope."},
			{Name: "damping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Direct damping coefficient for distance, rope, spring, weld, or wheel (>= 0)."},
			{Name: "compliance", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.01, Doc: "Optional XPBD compliance for distance or rope joints (>= 0; 0 = rigid)."},
			{Name: "breakForce", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10.0, Doc: "Maximum reaction force before the joint breaks (0 disables)."},
			{Name: "breakTorque", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10.0, Doc: "Maximum reaction torque before the joint breaks (0 disables)."},
			{Name: "collideConnected", Kind: FieldBool, Default: false, Doc: "When true, the two connected bodies continue to collide with each other."},
		},
		Events: []Event{
			{Name: "break", Doc: "Emitted when the joint's reaction force or torque exceeds breakForce or breakTorque."},
		},
	}
}

type physicsJointBinding2D struct {
	bo       *BuiltObject
	objectID string
	bodyAID  string
	bodyBID  string
	joint    physics.Joint
	broken   bool
}

func isDynamicBody2D(b *physics.RigidBody) bool {
	return b != nil && !b.Static && !b.Kinematic && b.InvMass > 0
}

// checkJoint2DCrossFields validates kind-specific fields, limit ordering, finite
// float32 ranges, and non-zero axes during ParseWith / ValidateComponents while
// allowing an unset default bodyB so editor AddComponent produces a valid draft.
func checkJoint2DCrossFields(objID string, raw any) error {
	_, _, _, _, err := resolveJoint2DComponent(objID, raw, false)
	return err
}

func resolveJoint2DComponent(objID string, raw any, requireBodyB bool) (resolved map[string]any, rawMap map[string]any, bodyAID, bodyBID string, err error) {
	resolved, err = resolvePhysicsComponent(objID, Joint2DComponentName, raw)
	if err != nil {
		return nil, nil, "", "", err
	}
	rawMap, _ = raw.(map[string]any)

	fieldErr := func(field, msg string) (map[string]any, map[string]any, string, string, error) {
		return nil, nil, "", "", &ComponentError{
			Object:    objID,
			Component: Joint2DComponentName,
			Field:     field,
			Msg:       msg,
		}
	}

	for _, f := range Joint2DComponent().Fields {
		if f.Kind != FieldFloat {
			continue
		}
		v := resolved[f.Name].(float64)
		if !isFinite64(v) || !isFinite64(float64(float32(v))) {
			return fieldErr(f.Name, fmt.Sprintf("value %v must be finite", v))
		}
	}

	bodyARef, _ := resolved["bodyA"].(ObjectRef)
	bodyBRef, _ := resolved["bodyB"].(ObjectRef)
	bodyBID = bodyBRef.ID
	if requireBodyB && bodyBID == "" {
		return fieldErr("bodyB", "bodyB is required")
	}
	bodyAID = bodyARef.ID
	if bodyAID == "" {
		bodyAID = objID
	}
	if bodyBID != "" && bodyAID == bodyBID {
		return fieldErr("bodyB", fmt.Sprintf("bodyA and bodyB must name different objects (both resolve to %q)", bodyBID))
	}

	lowerLim := resolved["lowerLimit"].(float64)
	upperLim := resolved["upperLimit"].(float64)
	if lowerLim > upperLim {
		return fieldErr("lowerLimit", fmt.Sprintf("lowerLimit (%v) must not exceed upperLimit (%v)", lowerLim, upperLim))
	}

	minLen := resolved["minLength"].(float64)
	maxLen := resolved["maxLength"].(float64)
	if maxLen > 0 && minLen > maxLen {
		return fieldErr("minLength", fmt.Sprintf("minLength (%v) must not exceed maxLength (%v)", minLen, maxLen))
	}

	kind := resolved["kind"].(string)

	// Kind-specific fields are refused on unsupported kinds only when set to a
	// non-default value so editor AddComponent defaults never block a build.
	defaults := make(map[string]any, len(Joint2DComponent().Fields))
	for _, f := range Joint2DComponent().Fields {
		defaults[f.Name] = f.Default
	}
	disallowUnless := func(field string, allowed ...string) error {
		if slices.Contains(allowed, kind) || resolved[field] == defaults[field] {
			return nil
		}
		return &ComponentError{
			Object:    objID,
			Component: Joint2DComponentName,
			Field:     field,
			Msg:       fmt.Sprintf("%s is not valid for joint2d kind %q; remove it or reset it to its default", field, kind),
		}
	}

	for _, check := range []struct {
		field   string
		allowed []string
	}{
		{"axisX", []string{"prismatic", "wheel"}},
		{"axisY", []string{"prismatic", "wheel"}},
		{"length", []string{"distance", "rope", "spring"}},
		{"minLength", []string{"distance"}},
		{"maxLength", []string{"distance", "rope"}},
		{"enableLimit", []string{"revolute", "prismatic", "wheel"}},
		{"lowerLimit", []string{"revolute", "prismatic", "wheel"}},
		{"upperLimit", []string{"revolute", "prismatic", "wheel"}},
		{"enableMotor", []string{"revolute", "prismatic", "wheel"}},
		{"motorSpeed", []string{"revolute", "prismatic", "wheel"}},
		{"maxMotorForce", []string{"prismatic"}},
		{"maxMotorTorque", []string{"revolute", "wheel"}},
		{"frequencyHz", []string{"revolute", "distance", "rope", "weld", "wheel"}},
		{"dampingRatio", []string{"revolute", "distance", "rope", "weld", "wheel"}},
		{"stiffness", []string{"distance", "rope", "spring", "weld", "wheel"}},
		{"damping", []string{"distance", "rope", "spring", "weld", "wheel"}},
		{"compliance", []string{"distance", "rope"}},
	} {
		if err := disallowUnless(check.field, check.allowed...); err != nil {
			return nil, nil, "", "", err
		}
	}

	switch kind {
	case "prismatic", "wheel":
		// A zero (axisX, axisY), the default the editor fills in, selects the kind's
		// default axis (+X for prismatic, +Y for wheel). Reject tiny non-zero vectors.
		ax := resolved["axisX"].(float64)
		ay := resolved["axisY"].(float64)
		if (ax != 0 || ay != 0) && ax*ax+ay*ay <= 1e-12 {
			field := "axisX"
			if !hasKey(rawMap, "axisX") {
				field = "axisY"
			}
			return fieldErr(field, "axis must be zero (default axis) or have non-zero length")
		}
	case "distance":
		if stiff := resolved["stiffness"].(float64); stiff > 1 {
			return fieldErr("stiffness", fmt.Sprintf("stiffness (%v) must be in [0, 1] for distance joint", stiff))
		}
		if length := resolved["length"].(float64); length > 0 && maxLen == 0 && minLen > length {
			return fieldErr("minLength", fmt.Sprintf("minLength (%v) must not exceed length (%v)", minLen, length))
		}
	case "rope":
		if stiff := resolved["stiffness"].(float64); stiff > 1 {
			return fieldErr("stiffness", fmt.Sprintf("stiffness (%v) must be in [0, 1] for rope joint", stiff))
		}
		length := resolved["length"].(float64)
		if length > 0 && maxLen > 0 && length != maxLen {
			return fieldErr("maxLength", fmt.Sprintf("cannot set both length (%v) and maxLength (%v) to different values on rope joint", length, maxLen))
		}
	}

	return resolved, rawMap, bodyAID, bodyBID, nil
}

func resolveWorldAxis2D(resolved map[string]any, wrot float32, defX, defY float64) core.Point {
	ax := resolved["axisX"].(float64)
	ay := resolved["axisY"].(float64)
	if ax == 0 && ay == 0 {
		ax, ay = defX, defY
	}
	invLen := 1.0 / math.Hypot(ax, ay)
	lx, ly := ax*invLen, ay*invLen
	s, c := math.Sincos(float64(wrot))
	return core.Point{
		X: core.Points(lx*c - ly*s),
		Y: core.Points(lx*s + ly*c),
	}
}

func resolveJoint2DAnchors(
	resolved, rawMap map[string]any,
	bodyA, bodyB *physics.RigidBody,
) (anchorA, anchorB core.Point, explicit bool) {
	ax := float32(resolved["anchorAX"].(float64))
	ay := float32(resolved["anchorAY"].(float64))
	bx := float32(resolved["anchorBX"].(float64))
	by := float32(resolved["anchorBY"].(float64))
	if ax == 0 && ay == 0 && bx == 0 && by == 0 {
		return core.Point{}, core.Point{}, false
	}
	hasA := hasKey(rawMap, "anchorAX") || hasKey(rawMap, "anchorAY")
	hasB := hasKey(rawMap, "anchorBX") || hasKey(rawMap, "anchorBY")
	pA := core.Point{X: core.Points(ax), Y: core.Points(ay)}
	pB := core.Point{X: core.Points(bx), Y: core.Points(by)}
	if hasA && !hasB {
		return pA, bodyB.WorldToLocal(bodyA.LocalToWorld(pA)), true
	}
	if hasB && !hasA {
		return bodyA.WorldToLocal(bodyB.LocalToWorld(pB)), pB, true
	}
	return pA, pB, true
}

func (ps *PhysicsScene) buildJoint2D(bo *BuiltObject) (physics.Joint, string, string, error) {
	if bo == nil || bo.Doc == nil {
		return nil, "", "", nil
	}
	o := bo.Doc
	raw, ok := o.Components[Joint2DComponentName]
	if !ok {
		return nil, "", "", nil
	}
	resolved, rawMap, bodyAID, bodyBID, err := resolveJoint2DComponent(o.ID, raw, true)
	if err != nil {
		return nil, "", "", err
	}

	bodyA := ps.RigidBodies2D[bodyAID]
	if bodyA == nil {
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint2DComponentName,
			Field:     "bodyA",
			Msg:       fmt.Sprintf("unknown 2D body %q", bodyAID),
		}
	}
	bodyB := ps.RigidBodies2D[bodyBID]
	if bodyB == nil {
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint2DComponentName,
			Field:     "bodyB",
			Msg:       fmt.Sprintf("unknown 2D body %q", bodyBID),
		}
	}
	if !isDynamicBody2D(bodyA) && !isDynamicBody2D(bodyB) {
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint2DComponentName,
			Field:     "bodyB",
			Msg:       fmt.Sprintf("at least one of bodyA (%q) or bodyB (%q) must be dynamic", bodyAID, bodyBID),
		}
	}

	wx, wy, wrot := bo.World.Tx, bo.World.Ty, o.Rotation
	if pos, rot, _, _, ok := bo.World.Decompose(); ok {
		wx, wy, wrot = pos.X, pos.Y, rot
	}
	worldPivot := core.Point{X: core.Points(wx), Y: core.Points(wy)}

	breakForce := float32(resolved["breakForce"].(float64))
	breakTorque := float32(resolved["breakTorque"].(float64))
	collideConnected := resolved["collideConnected"].(bool)
	kind := resolved["kind"].(string)

	switch kind {
	case "revolute":
		j := physics.NewRevoluteJoint(bodyA, bodyB, worldPivot)
		if aA, aB, explicit := resolveJoint2DAnchors(resolved, rawMap, bodyA, bodyB); explicit {
			j.AnchorA = aA
			j.AnchorB = aB
		}
		j.Softness = physics.JointSoftness{
			Hertz:        float32(resolved["frequencyHz"].(float64)),
			DampingRatio: float32(resolved["dampingRatio"].(float64)),
		}
		j.EnableLimit = resolved["enableLimit"].(bool)
		j.LowerAngle = float32(resolved["lowerLimit"].(float64))
		j.UpperAngle = float32(resolved["upperLimit"].(float64))
		j.EnableMotor = resolved["enableMotor"].(bool)
		j.MotorSpeed = float32(resolved["motorSpeed"].(float64))
		j.MaxMotorTorque = float32(resolved["maxMotorTorque"].(float64))
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "distance":
		anchorA := core.Point{X: core.Points(resolved["anchorAX"].(float64)), Y: core.Points(resolved["anchorAY"].(float64))}
		anchorB := core.Point{X: core.Points(resolved["anchorBX"].(float64)), Y: core.Points(resolved["anchorBY"].(float64))}
		j := physics.NewDistanceJoint(bodyA, bodyB, anchorA, anchorB, float32(resolved["length"].(float64)))
		j.MinLength = float32(resolved["minLength"].(float64))
		j.MaxLength = float32(resolved["maxLength"].(float64))
		j.Stiffness = float32(resolved["stiffness"].(float64))
		j.Compliance = float32(resolved["compliance"].(float64))
		j.Damping = float32(resolved["damping"].(float64))
		j.Softness = physics.JointSoftness{
			Hertz:        float32(resolved["frequencyHz"].(float64)),
			DampingRatio: float32(resolved["dampingRatio"].(float64)),
		}
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "rope":
		anchorA := core.Point{X: core.Points(resolved["anchorAX"].(float64)), Y: core.Points(resolved["anchorAY"].(float64))}
		anchorB := core.Point{X: core.Points(resolved["anchorBX"].(float64)), Y: core.Points(resolved["anchorBY"].(float64))}
		maxLen := float32(resolved["maxLength"].(float64))
		if maxLen <= 0 {
			maxLen = float32(resolved["length"].(float64))
		}
		j := physics.NewRopeJoint(bodyA, bodyB, anchorA, anchorB, maxLen)
		if maxLen > 0 {
			j.MaxLength = maxLen
		}
		j.Stiffness = float32(resolved["stiffness"].(float64))
		j.Compliance = float32(resolved["compliance"].(float64))
		j.Damping = float32(resolved["damping"].(float64))
		j.Softness = physics.JointSoftness{
			Hertz:        float32(resolved["frequencyHz"].(float64)),
			DampingRatio: float32(resolved["dampingRatio"].(float64)),
		}
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "spring":
		anchorA := core.Point{X: core.Points(resolved["anchorAX"].(float64)), Y: core.Points(resolved["anchorAY"].(float64))}
		anchorB := core.Point{X: core.Points(resolved["anchorBX"].(float64)), Y: core.Points(resolved["anchorBY"].(float64))}
		j := physics.NewSpringJoint(
			bodyA, bodyB, anchorA, anchorB,
			float32(resolved["length"].(float64)),
			float32(resolved["stiffness"].(float64)),
			float32(resolved["damping"].(float64)),
		)
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "prismatic":
		worldAxis := resolveWorldAxis2D(resolved, wrot, 1, 0)
		j := physics.NewPrismaticJoint(bodyA, bodyB, worldPivot, worldAxis)
		if aA, aB, explicit := resolveJoint2DAnchors(resolved, rawMap, bodyA, bodyB); explicit {
			j.AnchorA = aA
			j.AnchorB = aB
		}
		j.EnableLimit = resolved["enableLimit"].(bool)
		j.LowerTranslation = float32(resolved["lowerLimit"].(float64))
		j.UpperTranslation = float32(resolved["upperLimit"].(float64))
		j.EnableMotor = resolved["enableMotor"].(bool)
		j.MotorSpeed = float32(resolved["motorSpeed"].(float64))
		j.MaxMotorForce = float32(resolved["maxMotorForce"].(float64))
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "weld":
		j := physics.NewWeldJoint(bodyA, bodyB, worldPivot)
		if aA, aB, explicit := resolveJoint2DAnchors(resolved, rawMap, bodyA, bodyB); explicit {
			j.AnchorA = aA
			j.AnchorB = aB
		}
		j.FrequencyHz = float32(resolved["frequencyHz"].(float64))
		j.DampingRatio = float32(resolved["dampingRatio"].(float64))
		j.Stiffness = float32(resolved["stiffness"].(float64))
		j.Damping = float32(resolved["damping"].(float64))
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	case "wheel":
		worldAxis := resolveWorldAxis2D(resolved, wrot, 0, 1)
		j := physics.NewWheelJoint(bodyA, bodyB, worldPivot, worldAxis)
		if aA, aB, explicit := resolveJoint2DAnchors(resolved, rawMap, bodyA, bodyB); explicit {
			j.AnchorA = aA
			j.AnchorB = aB
		}
		j.FrequencyHz = float32(resolved["frequencyHz"].(float64))
		j.DampingRatio = float32(resolved["dampingRatio"].(float64))
		j.Stiffness = float32(resolved["stiffness"].(float64))
		j.Damping = float32(resolved["damping"].(float64))
		j.EnableLimit = resolved["enableLimit"].(bool)
		j.LowerTranslation = float32(resolved["lowerLimit"].(float64))
		j.UpperTranslation = float32(resolved["upperLimit"].(float64))
		j.EnableMotor = resolved["enableMotor"].(bool)
		j.MotorSpeed = float32(resolved["motorSpeed"].(float64))
		j.MaxMotorTorque = float32(resolved["maxMotorTorque"].(float64))
		j.BreakForce = breakForce
		j.BreakTorque = breakTorque
		j.CollideConnected = collideConnected
		return j, bodyAID, bodyBID, nil

	default:
		return nil, "", "", &ComponentError{
			Object:    o.ID,
			Component: Joint2DComponentName,
			Field:     "kind",
			Msg:       fmt.Sprintf("unsupported joint2d kind %q", kind),
		}
	}
}

func (ps *PhysicsScene) attachJoint2D(jb *physicsJointBinding2D, j physics.Joint) {
	if ps.Joints2D == nil {
		ps.Joints2D = make(map[string]physics.Joint)
	}
	if ps.jointID2D == nil {
		ps.jointID2D = make(map[physics.Joint]string)
	}
	ps.Rigid2D.AddJoint(j)
	ps.Joints2D[jb.objectID] = j
	ps.jointID2D[j] = jb.objectID
	jb.joint = j
	jb.broken = false
}

func (ps *PhysicsScene) registerJoint2D(bo *BuiltObject) error {
	j, bodyAID, bodyBID, err := ps.buildJoint2D(bo)
	if err != nil {
		return err
	}
	if j == nil {
		return nil
	}
	jb := &physicsJointBinding2D{
		bo:       bo,
		objectID: bo.ID,
		bodyAID:  bodyAID,
		bodyBID:  bodyBID,
	}
	ps.attachJoint2D(jb, j)
	ps.joints2D = append(ps.joints2D, jb)
	return nil
}

// registerSingleJoint2D registers bo's joint2d component during object-by-object
// activation (such as data layer activation). If a referenced body belongs to an
// inactive scene object not yet activated in the same pass, the binding is kept
// detached and built once both bodies exist.
func (ps *PhysicsScene) registerSingleJoint2D(bo *BuiltObject) error {
	raw, ok := bo.Doc.Components[Joint2DComponentName]
	if !ok {
		return nil
	}
	_, _, bodyAID, bodyBID, err := resolveJoint2DComponent(bo.ID, raw, true)
	if err != nil {
		return err
	}
	hasA := ps.RigidBodies2D[bodyAID] != nil
	hasB := ps.RigidBodies2D[bodyBID] != nil
	if hasA && hasB {
		return ps.registerJoint2D(bo)
	}
	missingIsInactive := func(id string) bool {
		if ps.Scene == nil {
			return false
		}
		target := ps.Scene.Objects[id]
		return target != nil && !target.isDead() && !target.Active()
	}
	if (!hasA && !missingIsInactive(bodyAID)) || (!hasB && !missingIsInactive(bodyBID)) {
		return ps.registerJoint2D(bo)
	}
	ps.joints2D = append(ps.joints2D, &physicsJointBinding2D{
		bo:       bo,
		objectID: bo.ID,
		bodyAID:  bodyAID,
		bodyBID:  bodyBID,
	})
	return nil
}

func (ps *PhysicsScene) removeJointsForObject2D(objectID string) {
	if ps == nil || objectID == "" || len(ps.joints2D) == 0 {
		return
	}
	kept := ps.joints2D[:0]
	for _, jb := range ps.joints2D {
		if jb.objectID == objectID {
			if jb.joint != nil {
				if ps.Rigid2D != nil {
					ps.Rigid2D.RemoveJoint(jb.joint)
				}
				delete(ps.Joints2D, jb.objectID)
				delete(ps.jointID2D, jb.joint)
				jb.joint = nil
			}
			continue
		}
		if jb.bodyAID == objectID || jb.bodyBID == objectID {
			if jb.joint != nil {
				if ps.Rigid2D != nil {
					ps.Rigid2D.RemoveJoint(jb.joint)
				}
				delete(ps.Joints2D, jb.objectID)
				delete(ps.jointID2D, jb.joint)
				jb.joint = nil
			}
			jb.broken = false
		}
		kept = append(kept, jb)
	}
	clear(ps.joints2D[len(kept):])
	ps.joints2D = kept
}

func (ps *PhysicsScene) rebuildDetachedJoints2D(addedBodyID string) error {
	if ps == nil || addedBodyID == "" || len(ps.joints2D) == 0 {
		return nil
	}
	for _, jb := range ps.joints2D {
		if jb.joint != nil || jb.broken {
			continue
		}
		if jb.bodyAID != addedBodyID && jb.bodyBID != addedBodyID {
			continue
		}
		if jb.bo == nil || jb.bo.Doc == nil || jb.bo.isDead() || !jb.bo.Active() {
			continue
		}
		if ps.RigidBodies2D[jb.bodyAID] == nil || ps.RigidBodies2D[jb.bodyBID] == nil {
			continue
		}
		j, _, _, err := ps.buildJoint2D(jb.bo)
		if err != nil {
			return err
		}
		if j != nil {
			ps.attachJoint2D(jb, j)
		}
	}
	return nil
}

func (ps *PhysicsScene) handleJointBreakEvents2D() {
	if ps == nil || ps.Rigid2D == nil {
		return
	}
	events := ps.Rigid2D.JointBreakEvents()
	if len(events) == 0 {
		return
	}
	for _, ev := range events {
		objID, ok := ps.jointID2D[ev.Joint]
		if !ok {
			continue
		}
		delete(ps.Joints2D, objID)
		delete(ps.jointID2D, ev.Joint)
		for _, jb := range ps.joints2D {
			if jb.objectID == objID && jb.joint == ev.Joint {
				jb.joint = nil
				jb.broken = true
				break
			}
		}
		if ps.Signals != nil {
			if ps.Scene == nil {
				_ = ps.Signals.Emit(objID, Joint2DComponentName+".break", ev)
			} else if obj := ps.Scene.Objects[objID]; obj != nil && !obj.isDead() {
				_ = ps.Signals.Emit(objID, Joint2DComponentName+".break", ev)
			}
		}
	}
}
