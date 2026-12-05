package sceneformat

// physicsJoint3DKinds are the joint3d kinds the schema accepts. physics3d's SixDOFJoint is left out until the format can describe its per-axis linear and angular configuration.
var physicsJoint3DKinds = []string{"hinge", "ball", "slider", "fixed", "distance", "swingTwist"}

// Joint3DComponent returns the ComponentType schema for the built-in "joint3d" component: a constraint between two body3d objects, mirroring the physics3d joint types.
func Joint3DComponent() ComponentType {
	return ComponentType{
		Name: Joint3DComponentName,
		Doc:  "3D rigid-body joint (hinge, ball, slider, fixed, distance, or swingTwist) connecting two body3d objects.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "kind", Kind: FieldString, Default: "fixed", Enum: physicsJoint3DKinds, Doc: `Joint type: "hinge", "ball", "slider", "fixed", "distance", or "swingTwist".`},
			{Name: "bodyA", Kind: FieldObject, Doc: "ID of the object carrying the first body3d (empty uses the object this joint is on)."},
			{Name: "bodyB", Kind: FieldObject, Doc: "ID of the object carrying the second body3d."},
			{Name: "anchorX", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Anchor X in the joint object's local space."},
			{Name: "anchorY", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Anchor Y in the joint object's local space."},
			{Name: "anchorZ", Kind: FieldFloat, Default: 0.0, Step: 0.25, Doc: "Anchor Z in the joint object's local space."},
			{Name: "axisX", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Hinge, slider, or swingTwist axis X in the joint object's local space (an axis left unset uses +Y for hinge and swingTwist and +X for slider)."},
			{Name: "axisY", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Hinge, slider, or swingTwist axis Y in the joint object's local space (an axis left unset uses +Y for hinge and swingTwist and +X for slider)."},
			{Name: "axisZ", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Hinge, slider, or swingTwist axis Z in the joint object's local space (an axis left unset uses +Y for hinge and swingTwist and +X for slider)."},
			{Name: "limits", Kind: FieldBool, Default: false, Doc: "Enables min/max on hinge and slider, and the swing and twist limits on swingTwist."},
			{Name: "min", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Lower limit: radians for hinge, units for slider."},
			{Name: "max", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Upper limit: radians for hinge, units for slider."},
			{Name: "minDistance", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.25, Doc: "Distance joint minimum anchor separation in units."},
			{Name: "maxDistance", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.25, Doc: "Distance joint maximum anchor separation in units."},
			{Name: "stiffness", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Distance joint spring stiffness (0 is a rigid constraint)."},
			{Name: "damping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Distance joint spring damping (>= 0)."},
			{Name: "motorTargetVel", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Hinge or slider velocity motor target: radians per second or units per second."},
			{Name: "motorMax", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Maximum motor torque or force (0 disables the motor)."},
			{Name: "driveTarget", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "Hinge or slider position drive target: radians or units."},
			{Name: "driveStiffness", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Position drive spring stiffness (0 disables the drive)."},
			{Name: "driveDamping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Position drive damping (>= 0)."},
			{Name: "driveMax", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Maximum drive torque or force (0 is unlimited)."},
			{Name: "swingMin1", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "swingTwist lower swing limit around the first swing axis, in radians."},
			{Name: "swingMax1", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "swingTwist upper swing limit around the first swing axis, in radians."},
			{Name: "swingMin2", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "swingTwist lower swing limit around the second swing axis, in radians."},
			{Name: "swingMax2", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "swingTwist upper swing limit around the second swing axis, in radians."},
			{Name: "minTwist", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "swingTwist lower twist limit in radians, within [-pi, pi]."},
			{Name: "maxTwist", Kind: FieldFloat, Default: 0.0, Step: 0.1, Doc: "swingTwist upper twist limit in radians, within [-pi, pi]."},
			{Name: "breakForce", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10, Doc: "Reaction force in newtons above which the joint breaks (0 never breaks)."},
			{Name: "breakTorque", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10, Doc: "Reaction torque in newton-meters above which the joint breaks (0 never breaks)."},
			{Name: "collideConnected", Kind: FieldBool, Default: false, Doc: "When true, the two connected bodies still collide with each other."},
		},
	}
}
