package physics3d

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
)

// SnapshotVersion is the schema version stored in WorldSnapshot.
// Version 2 added WorldSnapshot.Materials and BodySnapshot.MaterialIndex so shared *PhysicsMaterial identity survives Save and Restore.
// Version 3 added WorldSnapshot sleep settings (DisableSleep, SleepLinearThreshold, SleepAngularThreshold, TimeToSleep) and BodySnapshot.AllowSleep / AllowSleepSet.
// Version 4 added BodySnapshot.Bullet for per-body continuous collision against dynamic bodies.
// Version 5 added WorldSnapshot.Substeps and EnablePositionCleanup for the substepped solver, and the per-substep peak impulses in JointReactionSnapshot.
// Version 6 added GearJoint, RackAndPinionJoint, PulleyJoint, and PathJoint snapshots, SwingTwistJoint angular motors and target-orientation drives, and soft/bouncy joint limit fields.
// Version 7 added per-triangle and per-cell material tables (MaterialIndices, TriangleMaterials, CellMaterials) and indexed TriMesh topology (VertexCount, Indices) on TriMeshSnapshot and HeightfieldSnapshot.
// Version 8 added BodySnapshot.AllowedDOFs, SurfaceVel, SurfaceAngularVel, Force, and Torque, plus TriMeshSnapshot.SurfaceVel and SurfaceAngularVel.
// Version 9 added HeightfieldSnapshot.Diagonal and Holes for configurable quad diagonals and per-cell carved terrain holes.
// Version 10 added BodySnapshot.ChildMaterialIndices for per-child CompoundChild.Material.
// Version 11 added NormalImpulse and TangentImpulse to ActiveContactSnapshot and ContactEventSnapshot.
// Version 12 added static friction and friction and restitution combine modes on bodies, materials and static colliders, and WorldSnapshot.IgnoredStaticPairs.
// Version 13 added the static-collider fields (TriMeshID, HeightfieldID, VoxelID, Feature) to ActiveContactSnapshot and ContactEventSnapshot for contacts with triangle meshes, heightfields and voxel colliders.
// Restore still reads version 1 through 12 snapshots and refuses any other version.
const SnapshotVersion = 13

// oldestSnapshotVersion is the oldest snapshot version Restore reads.
const oldestSnapshotVersion = 1

// BodySnapshot captures the complete public and private simulation state of a physics3d.Body.
type BodySnapshot struct {
	ID                 int              `json:"id"`
	Tag                string           `json:"tag,omitempty"`
	Shape              Shape            `json:"shape"`
	Pos                Vec3             `json:"pos"`
	Vel                Vec3             `json:"vel"`
	Rot                Quat             `json:"rot"`
	AngVel             Vec3             `json:"angVel"`
	Mass               float32          `json:"mass"`
	InvMass            float32          `json:"invMass"`
	InvInertia         float32          `json:"invInertia"`
	CenterOfMass       Vec3             `json:"centerOfMass"`
	InvInertiaTensor   SymMat3          `json:"invInertiaTensor"`
	CustomCenterOfMass bool             `json:"customCenterOfMass,omitempty"`
	CustomInertia      bool             `json:"customInertia,omitempty"`
	LockRotation       bool             `json:"lockRotation,omitempty"`
	AllowedDOFs        AllowedDOFs      `json:"allowedDOFs,omitempty"`
	SurfaceVel         Vec3             `json:"surfaceVel,omitzero"`
	SurfaceAngularVel  Vec3             `json:"surfaceAngularVel,omitzero"`
	Force              Vec3             `json:"force,omitzero"`
	Torque             Vec3             `json:"torque,omitzero"`
	Restitution        float32          `json:"restitution"`
	Friction           float32          `json:"friction"`
	StaticFriction     float32          `json:"staticFriction,omitempty"`
	FrictionCombine    CombineMode      `json:"frictionCombine,omitempty"`
	RestitutionCombine CombineMode      `json:"restitutionCombine,omitempty"`
	LinearDamping      float32          `json:"linearDamping"`
	AngularDamping     float32          `json:"angularDamping"`
	Material           *PhysicsMaterial `json:"material,omitempty"`
	MaterialIndex      *int             `json:"materialIndex,omitempty"`
	GravityScale       float32          `json:"gravityScale"`
	GravityScaleSet    bool             `json:"gravityScaleSet,omitempty"`
	Static             bool             `json:"static,omitempty"`
	Kinematic          bool             `json:"kinematic,omitempty"`
	Sleeping           bool             `json:"sleeping,omitempty"`
	AllowSleep         bool             `json:"allowSleep,omitempty"`
	AllowSleepSet      bool             `json:"allowSleepSet,omitempty"`
	Layer              LayerMask        `json:"layer"`
	Mask               LayerMask        `json:"mask"`
	IsTrigger          bool             `json:"isTrigger,omitempty"`
	Bullet             bool             `json:"bullet,omitempty"`
	Area               AreaSettings     `json:"area"`

	SleepTimer        float32     `json:"sleepTimer,omitempty"`
	ResidualDepth     float32     `json:"residualDepth,omitempty"`
	LastPos           Vec3        `json:"lastPos"`
	LastRot           Quat        `json:"lastRot"`
	LastEffectiveDOFs AllowedDOFs `json:"lastEffectiveDOFs,omitempty"`
	HavePose          bool        `json:"havePose,omitempty"`
	RestingOnVoxel    bool        `json:"restingOnVoxel,omitempty"`

	// ChildMaterialIndices maps each top-level compound child of Shape to its CompoundChild.Material in WorldSnapshot.Materials (-1 for none); Shape's children carry no Material of their own. It is empty when no child has a material.
	ChildMaterialIndices []int `json:"childMaterialIndices,omitempty"`
}

// PairKeySnapshot is a JSON-serializable body ID pair.
type PairKeySnapshot struct {
	A int `json:"a"`
	B int `json:"b"`
}

// CachedPointSnapshot captures one warm-start contact point inside a manifold.
type CachedPointSnapshot struct {
	LocalA         Vec3    `json:"localA"`
	LocalB         Vec3    `json:"localB"`
	FeatureID      uint32  `json:"featureID,omitempty"`
	NormalImpulse  float32 `json:"normalImpulse"`
	TangentImpulse Vec3    `json:"tangentImpulse"`
}

// CachedImpulseSnapshot captures one warm-start contact manifold cache entry.
type CachedImpulseSnapshot struct {
	BodyAID        int                   `json:"bodyAID"`
	BodyBID        int                   `json:"bodyBID"`
	ChildA         int                   `json:"childA"`
	ChildB         int                   `json:"childB"`
	Normal         Vec3                  `json:"normal"`
	NormalImpulse  float32               `json:"normalImpulse,omitempty"`
	TangentImpulse Vec3                  `json:"tangentImpulse"`
	Points         []CachedPointSnapshot `json:"points,omitempty"`
}

// UnmarshalJSON defaults ChildA and ChildB to -1 when omitted in pre-compound v1 snapshots.
func (c *CachedImpulseSnapshot) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	type alias CachedImpulseSnapshot
	aux := alias{ChildA: -1, ChildB: -1}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&aux); err != nil {
		return err
	}
	*c = CachedImpulseSnapshot(aux)
	return nil
}

// ActiveContactSnapshot captures one active contact or trigger overlap record.
type ActiveContactSnapshot struct {
	KeyA           int     `json:"keyA"`
	KeyB           int     `json:"keyB"`
	KeyChildA      int     `json:"keyChildA"`
	KeyChildB      int     `json:"keyChildB"`
	BodyAID        int     `json:"bodyAID"`
	BodyBID        int     `json:"bodyBID"`
	ChildIndexA    int     `json:"childIndexA"`
	ChildIndexB    int     `json:"childIndexB"`
	Point          Vec3    `json:"point"`
	Normal         Vec3    `json:"normal"`
	Depth          float32 `json:"depth"`
	NormalImpulse  float32 `json:"normalImpulse,omitzero"`
	TangentImpulse Vec3    `json:"tangentImpulse,omitzero"`
	IsTrigger      bool    `json:"isTrigger,omitempty"`
	// TriMeshID, HeightfieldID or VoxelID names the static collider BodyAID touches (KeyB is then that ID); all are zero for a body pair.
	TriMeshID     int           `json:"triMeshID,omitempty"`
	HeightfieldID int           `json:"heightfieldID,omitempty"`
	VoxelID       int           `json:"voxelID,omitempty"`
	Feature       StaticFeature `json:"feature,omitzero"`
}

// UnmarshalJSON defaults child indices to -1 when omitted in pre-compound v1 snapshots.
func (a *ActiveContactSnapshot) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	type alias ActiveContactSnapshot
	aux := alias{KeyChildA: -1, KeyChildB: -1, ChildIndexA: -1, ChildIndexB: -1}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&aux); err != nil {
		return err
	}
	*a = ActiveContactSnapshot(aux)
	return nil
}

// ContactEventSnapshot captures one ContactEvent produced by the last Step.
type ContactEventSnapshot struct {
	Kind           ContactEventKind `json:"kind"`
	BodyAID        int              `json:"bodyAID"`
	BodyBID        int              `json:"bodyBID"`
	ChildIndexA    int              `json:"childIndexA"`
	ChildIndexB    int              `json:"childIndexB"`
	Point          Vec3             `json:"point"`
	Normal         Vec3             `json:"normal"`
	Depth          float32          `json:"depth"`
	NormalImpulse  float32          `json:"normalImpulse,omitzero"`
	TangentImpulse Vec3             `json:"tangentImpulse,omitzero"`
	IsTrigger      bool             `json:"isTrigger,omitempty"`
	// TriMeshID, HeightfieldID or VoxelID names the static collider BodyAID touches; all are zero for a body pair.
	TriMeshID     int           `json:"triMeshID,omitempty"`
	HeightfieldID int           `json:"heightfieldID,omitempty"`
	VoxelID       int           `json:"voxelID,omitempty"`
	Feature       StaticFeature `json:"feature,omitzero"`
}

// UnmarshalJSON defaults ChildIndexA and ChildIndexB to -1 when omitted in pre-compound v1 snapshots.
func (e *ContactEventSnapshot) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	type alias ContactEventSnapshot
	aux := alias{ChildIndexA: -1, ChildIndexB: -1}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&aux); err != nil {
		return err
	}
	*e = ContactEventSnapshot(aux)
	return nil
}

// JointReactionSnapshot captures the per-step reaction accumulator shared by built-in joints.
type JointReactionSnapshot struct {
	StepLinearImpulse  Vec3    `json:"stepLinearImpulse"`
	StepAngularImpulse Vec3    `json:"stepAngularImpulse"`
	PeakLinearImpulse  Vec3    `json:"peakLinearImpulse,omitzero"`
	PeakAngularImpulse Vec3    `json:"peakAngularImpulse,omitzero"`
	Batched            bool    `json:"batched,omitempty"`
	LastDt             float32 `json:"lastDt,omitempty"`
	Broken             bool    `json:"broken,omitempty"`
}

// SixDOFAxisStateSnapshot captures private per-axis solver state of a SixDOFJoint.
type SixDOFAxisStateSnapshot struct {
	LimitState   int     `json:"limitState,omitempty"`
	LimitImpulse float32 `json:"limitImpulse,omitempty"`
	LimitGamma   float32 `json:"limitGamma,omitempty"`
	LimitBias    float32 `json:"limitBias,omitempty"`
	DriveImpulse float32 `json:"driveImpulse,omitempty"`
	DriveGamma   float32 `json:"driveGamma,omitempty"`
	DriveBias    float32 `json:"driveBias,omitempty"`
	DriveMode    int     `json:"driveMode,omitempty"`
	DriveVel     float32 `json:"driveVel,omitempty"`
}

// JointSnapshot captures the complete public and private solver state of any built-in Joint3D.
type JointSnapshot struct {
	Kind             string                `json:"kind"` // "distance", "ball", "hinge", "slider", "fixed", "swingtwist", "sixdof", "gear", "rackandpinion", "pulley", "path"
	BodyAID          int                   `json:"bodyAID"`
	BodyBID          int                   `json:"bodyBID"`
	LocalAnchorA     Vec3                  `json:"localAnchorA"`
	LocalAnchorB     Vec3                  `json:"localAnchorB"`
	BreakForce       float32               `json:"breakForce,omitempty"`
	BreakTorque      float32               `json:"breakTorque,omitempty"`
	CollideConnected bool                  `json:"collideConnected,omitempty"`
	Reaction         JointReactionSnapshot `json:"reaction"`

	// DistanceJoint fields
	MinDistance float32 `json:"minDistance,omitempty"`
	MaxDistance float32 `json:"maxDistance,omitempty"`
	Stiffness   float32 `json:"stiffness,omitempty"`
	Damping     float32 `json:"damping,omitempty"`
	AccImpulse  float32 `json:"accImpulse,omitempty"`
	Mode        int     `json:"mode,omitempty"`
	TargetDist  float32 `json:"targetDist,omitempty"`
	Gamma       float32 `json:"gamma,omitempty"`
	Bias        float32 `json:"bias,omitempty"`

	// BallJoint / HingeJoint / SliderJoint / PulleyJoint / PathJoint fields
	ConeLimit        float32 `json:"coneLimit,omitempty"`
	LocalAxisA       Vec3    `json:"localAxisA"`
	LocalAxisB       Vec3    `json:"localAxisB"`
	EnableLimits     bool    `json:"enableLimits,omitempty"`
	MinAngle         float32 `json:"minAngle,omitempty"`
	MaxAngle         float32 `json:"maxAngle,omitempty"`
	MinTranslation   float32 `json:"minTranslation,omitempty"`
	MaxTranslation   float32 `json:"maxTranslation,omitempty"`
	LimitRestitution float32 `json:"limitRestitution,omitempty"`
	LimitStiffness   float32 `json:"limitStiffness,omitempty"`
	LimitDamping     float32 `json:"limitDamping,omitempty"`
	MotorTargetVel   float32 `json:"motorTargetVel,omitempty"`
	MotorMaxTorque   float32 `json:"motorMaxTorque,omitempty"`
	MotorMaxForce    float32 `json:"motorMaxForce,omitempty"`
	DriveTargetAngle float32 `json:"driveTargetAngle,omitempty"`
	DriveTargetPos   float32 `json:"driveTargetPos,omitempty"`
	DriveStiffness   float32 `json:"driveStiffness,omitempty"`
	DriveDamping     float32 `json:"driveDamping,omitempty"`
	DriveMaxTorque   float32 `json:"driveMaxTorque,omitempty"`
	DriveMaxForce    float32 `json:"driveMaxForce,omitempty"`

	// Shared private reference/impulse state
	RefInitialized bool    `json:"refInitialized,omitempty"`
	RefPerpA       Vec3    `json:"refPerpA"`
	RefPerpB       Vec3    `json:"refPerpB"`
	RefRelRot      Quat    `json:"refRelRot"`
	MotorImpulse   float32 `json:"motorImpulse,omitempty"`
	DriveImpulse   float32 `json:"driveImpulse,omitempty"`
	DriveGamma     float32 `json:"driveGamma,omitempty"`
	DriveBias      float32 `json:"driveBias,omitempty"`
	DriveActive    bool    `json:"driveActive,omitempty"`
	LimitImpulse   float32 `json:"limitImpulse,omitempty"`
	LimitGamma     float32 `json:"limitGamma,omitempty"`
	LimitBias      float32 `json:"limitBias,omitempty"`
	LimitState     int     `json:"limitState,omitempty"`
	Angle          float32 `json:"angle,omitempty"`
	SwingImpulse   float32 `json:"swingImpulse,omitempty"`

	// SwingTwistJoint fields
	TwistAxisA        Vec3    `json:"twistAxisA"`
	TwistAxisB        Vec3    `json:"twistAxisB"`
	PlaneAxisA        Vec3    `json:"planeAxisA"`
	PlaneAxisB        Vec3    `json:"planeAxisB"`
	EnableSwingLimits bool    `json:"enableSwingLimits,omitempty"`
	SwingMin1         float32 `json:"swingMin1,omitempty"`
	SwingMax1         float32 `json:"swingMax1,omitempty"`
	SwingMin2         float32 `json:"swingMin2,omitempty"`
	SwingMax2         float32 `json:"swingMax2,omitempty"`
	EnableTwistLimits bool    `json:"enableTwistLimits,omitempty"`
	MinTwist          float32 `json:"minTwist,omitempty"`
	MaxTwist          float32 `json:"maxTwist,omitempty"`
	TwistImpulse      float32 `json:"twistImpulse,omitempty"`
	TwistLimitState   int     `json:"twistLimitState,omitempty"`
	SwingLimitGamma   float32 `json:"swingLimitGamma,omitempty"`
	SwingLimitBias    float32 `json:"swingLimitBias,omitempty"`
	TwistLimitGamma   float32 `json:"twistLimitGamma,omitempty"`
	TwistLimitBias    float32 `json:"twistLimitBias,omitempty"`
	MotorTargetVelVec Vec3    `json:"motorTargetVelVec,omitzero"`
	MotorImpulseVec   Vec3    `json:"motorImpulseVec,omitzero"`
	DriveTargetRot    Quat    `json:"driveTargetRot,omitzero"`
	DriveImpulseVec   Vec3    `json:"driveImpulseVec,omitzero"`
	DriveBiasVec      Vec3    `json:"driveBiasVec,omitzero"`

	// SixDOFJoint fields
	LocalFrameA      Quat                       `json:"localFrameA"`
	LocalFrameB      Quat                       `json:"localFrameB"`
	Linear           [3]AxisConfig              `json:"linear"`
	Angular          [3]AxisConfig              `json:"angular"`
	LinState         [3]SixDOFAxisStateSnapshot `json:"linState"`
	AngState         [3]SixDOFAxisStateSnapshot `json:"angState"`
	SingleAxisAngle  float32                    `json:"singleAxisAngle,omitempty"`
	SingleAxisIdx    int                        `json:"singleAxisIdx,omitempty"`
	RagdollRootDrive bool                       `json:"ragdollRootDrive,omitempty"`

	// GearJoint / RackAndPinionJoint / PulleyJoint fields
	Ratio         float32 `json:"ratio,omitempty"`
	RefWorldPerpA Vec3    `json:"refWorldPerpA,omitzero"`
	RefWorldPerpB Vec3    `json:"refWorldPerpB,omitzero"`
	AngleA        float32 `json:"angleA,omitempty"`
	AngleB        float32 `json:"angleB,omitempty"`
	RefPosB       Vec3    `json:"refPosB,omitzero"`
	WorldAnchorA  Vec3    `json:"worldAnchorA,omitzero"`
	WorldAnchorB  Vec3    `json:"worldAnchorB,omitzero"`
	MinLength     float32 `json:"minLength,omitempty"`
	MaxLength     float32 `json:"maxLength,omitempty"`

	// PathJoint fields
	PathPoints      []Vec3           `json:"pathPoints,omitempty"`
	PathClosed      bool             `json:"pathClosed,omitempty"`
	RotationMode    PathRotationMode `json:"rotationMode,omitempty"`
	LocalForwardB   Vec3             `json:"localForwardB,omitzero"`
	LocalUpB        Vec3             `json:"localUpB,omitzero"`
	PathDistance    float32          `json:"pathDistance,omitempty"`
	PathParam       float32          `json:"pathParam,omitempty"`
	PathInitialized bool             `json:"pathInitialized,omitempty"`
}

// JointBreakEventSnapshot captures one JointBreakEvent from the last Step.
type JointBreakEventSnapshot struct {
	Joint   *JointSnapshot `json:"joint,omitempty"`
	BodyAID int            `json:"bodyAID"`
	BodyBID int            `json:"bodyBID"`
	Force   Vec3           `json:"force"`
	Torque  Vec3           `json:"torque"`
}

// TriMeshSnapshot captures a static TriMeshCollider.
type TriMeshSnapshot struct {
	ID                 int         `json:"id"`
	Tag                string      `json:"tag,omitempty"`
	Layer              LayerMask   `json:"layer"`
	Mask               LayerMask   `json:"mask"`
	Friction           float32     `json:"friction"`
	Restitution        float32     `json:"restitution"`
	StaticFriction     float32     `json:"staticFriction,omitempty"`
	FrictionCombine    CombineMode `json:"frictionCombine,omitempty"`
	RestitutionCombine CombineMode `json:"restitutionCombine,omitempty"`
	SurfaceVel         Vec3        `json:"surfaceVel,omitzero"`
	SurfaceAngularVel  Vec3        `json:"surfaceAngularVel,omitzero"`
	MaterialIndices    []int       `json:"materialIndices,omitempty"`
	TriangleMaterials  []uint16    `json:"triangleMaterials,omitempty"`
	VertexCount        int         `json:"vertexCount,omitempty"`
	Indices            []uint32    `json:"indices,omitempty"`
	Triangles          []Triangle  `json:"triangles,omitempty"`
}

// HeightfieldSnapshot captures a static HeightfieldCollider.
type HeightfieldSnapshot struct {
	ID                 int                 `json:"id"`
	Tag                string              `json:"tag,omitempty"`
	Layer              LayerMask           `json:"layer"`
	Mask               LayerMask           `json:"mask"`
	Friction           float32             `json:"friction"`
	Restitution        float32             `json:"restitution"`
	StaticFriction     float32             `json:"staticFriction,omitempty"`
	FrictionCombine    CombineMode         `json:"frictionCombine,omitempty"`
	RestitutionCombine CombineMode         `json:"restitutionCombine,omitempty"`
	MaterialIndices    []int               `json:"materialIndices,omitempty"`
	CellMaterials      []uint16            `json:"cellMaterials,omitempty"`
	Diagonal           HeightfieldDiagonal `json:"diagonal,omitempty"`
	Holes              []byte              `json:"holes,omitempty"`
	Cols               int                 `json:"cols"`
	Rows               int                 `json:"rows"`
	CellSize           float32             `json:"cellSize"`
	Origin             Vec3                `json:"origin"`
	Heights            []float32           `json:"heights,omitempty"`
}

// VoxelColliderSnapshot captures the metadata of a VoxelCollider (its backing
// VoxelGrid interface is matched by ID on Restore).
type VoxelColliderSnapshot struct {
	ID                 int         `json:"id"`
	Tag                string      `json:"tag,omitempty"`
	Layer              LayerMask   `json:"layer"`
	Mask               LayerMask   `json:"mask"`
	Friction           float32     `json:"friction"`
	Restitution        float32     `json:"restitution"`
	StaticFriction     float32     `json:"staticFriction,omitempty"`
	FrictionCombine    CombineMode `json:"frictionCombine,omitempty"`
	RestitutionCombine CombineMode `json:"restitutionCombine,omitempty"`
	Origin             Vec3        `json:"origin"`
}

// WorldSnapshot captures the complete deterministic state of a physics3d.World,
// including all bodies, sleep timers, previous poses, warm-start contact cache,
// active contacts, contact/joint-break events, ignored pairs, joints and their
// private solver state, and static colliders. It marshals cleanly with encoding/json.
type WorldSnapshot struct {
	Version               int                       `json:"version"`
	Gravity               Vec3                      `json:"gravity"`
	SolverIterations      int                       `json:"solverIterations"`
	Substeps              int                       `json:"substeps,omitempty"`
	EnablePositionCleanup bool                      `json:"enablePositionCleanup,omitempty"`
	DisableSleep          bool                      `json:"disableSleep,omitempty"`
	SleepLinearThreshold  float32                   `json:"sleepLinearThreshold,omitempty"`
	SleepAngularThreshold float32                   `json:"sleepAngularThreshold,omitempty"`
	TimeToSleep           float32                   `json:"timeToSleep,omitempty"`
	NextID                int                       `json:"nextID"`
	NextColliderID        int                       `json:"nextColliderID"`
	Materials             []PhysicsMaterial         `json:"materials,omitempty"`
	Bodies                []BodySnapshot            `json:"bodies,omitempty"`
	WarmStartCache        []CachedImpulseSnapshot   `json:"warmStartCache,omitempty"`
	ActiveContacts        []ActiveContactSnapshot   `json:"activeContacts,omitempty"`
	ContactEvents         []ContactEventSnapshot    `json:"contactEvents,omitempty"`
	JointBreakEvents      []JointBreakEventSnapshot `json:"jointBreakEvents,omitempty"`
	IgnoredPairs          []PairKeySnapshot         `json:"ignoredPairs,omitempty"`
	// IgnoredStaticPairs holds the body ID (A) and static collider ID (B) pairs disabled by IgnoreStaticCollision.
	IgnoredStaticPairs []PairKeySnapshot       `json:"ignoredStaticPairs,omitempty"`
	Joints             []JointSnapshot         `json:"joints,omitempty"`
	TriMeshes          []TriMeshSnapshot       `json:"triMeshes,omitempty"`
	Heightfields       []HeightfieldSnapshot   `json:"heightfields,omitempty"`
	Voxels             []VoxelColliderSnapshot `json:"voxels,omitempty"`
}

func bodyIDOrZero(b *Body) int {
	if b == nil {
		return 0
	}
	return b.ID
}

func snapshotBody3D(b *Body, matIdx *int) BodySnapshot {
	return BodySnapshot{
		ID:                 b.ID,
		Tag:                b.Tag,
		Shape:              cloneShape(b.Shape),
		Pos:                b.Pos,
		Vel:                b.Vel,
		Rot:                b.Rot,
		AngVel:             b.AngVel,
		Mass:               b.Mass,
		InvMass:            b.InvMass,
		InvInertia:         b.InvInertia,
		CenterOfMass:       b.CenterOfMass,
		InvInertiaTensor:   b.InvInertiaTensor,
		CustomCenterOfMass: b.customCenterOfMass,
		CustomInertia:      b.customInertia,
		LockRotation:       b.LockRotation,
		AllowedDOFs:        b.AllowedDOFs,
		SurfaceVel:         b.SurfaceVel,
		SurfaceAngularVel:  b.SurfaceAngularVel,
		Force:              b.force,
		Torque:             b.torque,
		Restitution:        b.Restitution,
		Friction:           b.Friction,
		StaticFriction:     b.StaticFriction,
		FrictionCombine:    b.FrictionCombine,
		RestitutionCombine: b.RestitutionCombine,
		LinearDamping:      b.LinearDamping,
		AngularDamping:     b.AngularDamping,
		MaterialIndex:      matIdx,
		GravityScale:       b.GravityScale,
		GravityScaleSet:    b.gravityScaleSet,
		Static:             b.Static,
		Kinematic:          b.Kinematic,
		Sleeping:           b.Sleeping,
		AllowSleep:         b.AllowSleep,
		AllowSleepSet:      b.allowSleepSet,
		Layer:              b.Layer,
		Mask:               b.Mask,
		IsTrigger:          b.IsTrigger,
		Bullet:             b.Bullet,
		Area:               b.Area,
		SleepTimer:         b.sleepTimer,
		ResidualDepth:      b.residualDepth,
		LastPos:            b.lastPos,
		LastRot:            b.lastRot,
		LastEffectiveDOFs:  b.lastEffectiveDOFs,
		HavePose:           b.havePose,
		RestingOnVoxel:     b.restingOnVoxel,
	}
}

func applyBody3DSnapshot(dst *Body, src BodySnapshot, mat *PhysicsMaterial, snapVersion int) {
	ud := dst.UserData
	allowSleep := src.AllowSleep
	allowSleepSet := src.AllowSleepSet
	if snapVersion < 3 || (!allowSleep && !allowSleepSet) {
		allowSleep = true
		allowSleepSet = true
	}
	lastDOFs := src.LastEffectiveDOFs
	if snapVersion < 8 {
		lastDOFs = src.AllowedDOFs & LockAll
		if src.LockRotation {
			lastDOFs |= LockAngularAll
		}
	}
	*dst = Body{
		ID:                 src.ID,
		Tag:                src.Tag,
		Shape:              cloneShape(src.Shape),
		Pos:                src.Pos,
		Vel:                src.Vel,
		Rot:                src.Rot,
		AngVel:             src.AngVel,
		Mass:               src.Mass,
		InvMass:            src.InvMass,
		InvInertia:         src.InvInertia,
		CenterOfMass:       src.CenterOfMass,
		InvInertiaTensor:   src.InvInertiaTensor,
		LockRotation:       src.LockRotation,
		AllowedDOFs:        src.AllowedDOFs,
		SurfaceVel:         src.SurfaceVel,
		SurfaceAngularVel:  src.SurfaceAngularVel,
		Restitution:        src.Restitution,
		Friction:           src.Friction,
		StaticFriction:     src.StaticFriction,
		FrictionCombine:    src.FrictionCombine,
		RestitutionCombine: src.RestitutionCombine,
		LinearDamping:      src.LinearDamping,
		AngularDamping:     src.AngularDamping,
		Material:           mat,
		GravityScale:       src.GravityScale,
		Static:             src.Static,
		Kinematic:          src.Kinematic,
		Sleeping:           src.Sleeping,
		AllowSleep:         allowSleep,
		Layer:              src.Layer,
		Mask:               src.Mask,
		IsTrigger:          src.IsTrigger,
		Bullet:             src.Bullet,
		Area:               src.Area,
		UserData:           ud,
		gravityScaleSet:    src.GravityScaleSet,
		allowSleepSet:      allowSleepSet,
		customCenterOfMass: src.CustomCenterOfMass,
		customInertia:      src.CustomInertia,
		sleepTimer:         src.SleepTimer,
		residualDepth:      src.ResidualDepth,
		lastPos:            src.LastPos,
		lastRot:            src.LastRot,
		lastEffectiveDOFs:  lastDOFs,
		havePose:           src.HavePose,
		restingOnVoxel:     src.RestingOnVoxel,
		force:              src.Force,
		torque:             src.Torque,
	}
}

func snapshotReaction(r jointReaction) JointReactionSnapshot {
	return JointReactionSnapshot{
		StepLinearImpulse:  r.stepLinearImpulse,
		StepAngularImpulse: r.stepAngularImpulse,
		PeakLinearImpulse:  r.peakLinearImpulse,
		PeakAngularImpulse: r.peakAngularImpulse,
		Batched:            r.batched,
		LastDt:             r.lastDt,
		Broken:             r.broken,
	}
}

func restoreReaction(s JointReactionSnapshot) jointReaction {
	return jointReaction{
		stepLinearImpulse:  s.StepLinearImpulse,
		stepAngularImpulse: s.StepAngularImpulse,
		peakLinearImpulse:  s.PeakLinearImpulse,
		peakAngularImpulse: s.PeakAngularImpulse,
		batched:            s.Batched,
		lastDt:             s.LastDt,
		broken:             s.Broken,
	}
}

func snapshotAxisStates(src [3]sixDOFAxisState) [3]SixDOFAxisStateSnapshot {
	var out [3]SixDOFAxisStateSnapshot
	for i := range 3 {
		out[i] = SixDOFAxisStateSnapshot{
			LimitState:   src[i].limitState,
			LimitImpulse: src[i].limitImpulse,
			LimitGamma:   src[i].limitGamma,
			LimitBias:    src[i].limitBias,
			DriveImpulse: src[i].driveImpulse,
			DriveGamma:   src[i].driveGamma,
			DriveBias:    src[i].driveBias,
			DriveMode:    src[i].driveMode,
			DriveVel:     src[i].driveVel,
		}
	}
	return out
}

func restoreAxisStates(src [3]SixDOFAxisStateSnapshot) [3]sixDOFAxisState {
	var out [3]sixDOFAxisState
	for i := range 3 {
		out[i] = sixDOFAxisState{
			limitState:   src[i].LimitState,
			limitImpulse: src[i].LimitImpulse,
			limitGamma:   src[i].LimitGamma,
			limitBias:    src[i].LimitBias,
			driveImpulse: src[i].DriveImpulse,
			driveGamma:   src[i].DriveGamma,
			driveBias:    src[i].DriveBias,
			driveMode:    src[i].DriveMode,
			driveVel:     src[i].DriveVel,
		}
	}
	return out
}

func snapshotJoint3D(j Joint3D) (JointSnapshot, bool) {
	switch jt := j.(type) {
	case *DistanceJoint:
		return JointSnapshot{
			Kind:             "distance",
			BodyAID:          bodyIDOrZero(jt.BodyA),
			BodyBID:          bodyIDOrZero(jt.BodyB),
			LocalAnchorA:     jt.LocalAnchorA,
			LocalAnchorB:     jt.LocalAnchorB,
			MinDistance:      jt.MinDistance,
			MaxDistance:      jt.MaxDistance,
			Stiffness:        jt.Stiffness,
			Damping:          jt.Damping,
			BreakForce:       jt.BreakForce,
			BreakTorque:      jt.BreakTorque,
			CollideConnected: jt.CollideConnected,
			Reaction:         snapshotReaction(jt.jointReaction),
			AccImpulse:       jt.accImpulse,
			Mode:             jt.mode,
			TargetDist:       jt.targetDist,
			Gamma:            jt.gamma,
			Bias:             jt.bias,
		}, true
	case *BallJoint:
		return JointSnapshot{
			Kind:             "ball",
			BodyAID:          bodyIDOrZero(jt.BodyA),
			BodyBID:          bodyIDOrZero(jt.BodyB),
			LocalAnchorA:     jt.LocalAnchorA,
			LocalAnchorB:     jt.LocalAnchorB,
			ConeLimit:        jt.ConeLimit,
			LocalAxisA:       jt.LocalAxisA,
			LocalAxisB:       jt.LocalAxisB,
			LimitRestitution: jt.LimitRestitution,
			LimitStiffness:   jt.LimitStiffness,
			LimitDamping:     jt.LimitDamping,
			BreakForce:       jt.BreakForce,
			BreakTorque:      jt.BreakTorque,
			CollideConnected: jt.CollideConnected,
			Reaction:         snapshotReaction(jt.jointReaction),
			SwingImpulse:     jt.swingImpulse,
			LimitGamma:       jt.limitGamma,
			LimitBias:        jt.limitBias,
		}, true
	case *HingeJoint:
		return JointSnapshot{
			Kind:             "hinge",
			BodyAID:          bodyIDOrZero(jt.BodyA),
			BodyBID:          bodyIDOrZero(jt.BodyB),
			LocalAnchorA:     jt.LocalAnchorA,
			LocalAnchorB:     jt.LocalAnchorB,
			LocalAxisA:       jt.LocalAxisA,
			LocalAxisB:       jt.LocalAxisB,
			EnableLimits:     jt.EnableLimits,
			MinAngle:         jt.MinAngle,
			MaxAngle:         jt.MaxAngle,
			LimitRestitution: jt.LimitRestitution,
			LimitStiffness:   jt.LimitStiffness,
			LimitDamping:     jt.LimitDamping,
			MotorTargetVel:   jt.MotorTargetVel,
			MotorMaxTorque:   jt.MotorMaxTorque,
			DriveTargetAngle: jt.DriveTargetAngle,
			DriveStiffness:   jt.DriveStiffness,
			DriveDamping:     jt.DriveDamping,
			DriveMaxTorque:   jt.DriveMaxTorque,
			BreakForce:       jt.BreakForce,
			BreakTorque:      jt.BreakTorque,
			CollideConnected: jt.CollideConnected,
			Reaction:         snapshotReaction(jt.jointReaction),
			RefInitialized:   jt.refInitialized,
			RefPerpA:         jt.refPerpA,
			RefPerpB:         jt.refPerpB,
			MotorImpulse:     jt.motorImpulse,
			DriveImpulse:     jt.driveImpulse,
			DriveGamma:       jt.driveGamma,
			DriveBias:        jt.driveBias,
			DriveActive:      jt.driveActive,
			LimitImpulse:     jt.limitImpulse,
			LimitGamma:       jt.limitGamma,
			LimitBias:        jt.limitBias,
			LimitState:       jt.limitState,
			Angle:            jt.angle,
		}, true
	case *SliderJoint:
		return JointSnapshot{
			Kind:             "slider",
			BodyAID:          bodyIDOrZero(jt.BodyA),
			BodyBID:          bodyIDOrZero(jt.BodyB),
			LocalAnchorA:     jt.LocalAnchorA,
			LocalAnchorB:     jt.LocalAnchorB,
			LocalAxisA:       jt.LocalAxisA,
			EnableLimits:     jt.EnableLimits,
			MinTranslation:   jt.MinTranslation,
			MaxTranslation:   jt.MaxTranslation,
			LimitRestitution: jt.LimitRestitution,
			LimitStiffness:   jt.LimitStiffness,
			LimitDamping:     jt.LimitDamping,
			MotorTargetVel:   jt.MotorTargetVel,
			MotorMaxForce:    jt.MotorMaxForce,
			DriveTargetPos:   jt.DriveTargetPos,
			DriveStiffness:   jt.DriveStiffness,
			DriveDamping:     jt.DriveDamping,
			DriveMaxForce:    jt.DriveMaxForce,
			BreakForce:       jt.BreakForce,
			BreakTorque:      jt.BreakTorque,
			CollideConnected: jt.CollideConnected,
			Reaction:         snapshotReaction(jt.jointReaction),
			RefRelRot:        jt.refRelRot,
			RefInitialized:   jt.refInitialized,
			MotorImpulse:     jt.motorImpulse,
			DriveImpulse:     jt.driveImpulse,
			DriveGamma:       jt.driveGamma,
			DriveBias:        jt.driveBias,
			DriveActive:      jt.driveActive,
			LimitImpulse:     jt.limitImpulse,
			LimitGamma:       jt.limitGamma,
			LimitBias:        jt.limitBias,
			LimitState:       jt.limitState,
		}, true
	case *FixedJoint:
		return JointSnapshot{
			Kind:             "fixed",
			BodyAID:          bodyIDOrZero(jt.BodyA),
			BodyBID:          bodyIDOrZero(jt.BodyB),
			LocalAnchorA:     jt.LocalAnchorA,
			LocalAnchorB:     jt.LocalAnchorB,
			RefRelRot:        jt.RefRelRot,
			BreakForce:       jt.BreakForce,
			BreakTorque:      jt.BreakTorque,
			CollideConnected: jt.CollideConnected,
			Reaction:         snapshotReaction(jt.jointReaction),
			RefInitialized:   jt.refInitialized,
		}, true
	case *SwingTwistJoint:
		return JointSnapshot{
			Kind:              "swingtwist",
			BodyAID:           bodyIDOrZero(jt.BodyA),
			BodyBID:           bodyIDOrZero(jt.BodyB),
			LocalAnchorA:      jt.LocalAnchorA,
			LocalAnchorB:      jt.LocalAnchorB,
			TwistAxisA:        jt.TwistAxisA,
			TwistAxisB:        jt.TwistAxisB,
			PlaneAxisA:        jt.PlaneAxisA,
			PlaneAxisB:        jt.PlaneAxisB,
			EnableSwingLimits: jt.EnableSwingLimits,
			SwingMin1:         jt.SwingMin1,
			SwingMax1:         jt.SwingMax1,
			SwingMin2:         jt.SwingMin2,
			SwingMax2:         jt.SwingMax2,
			EnableTwistLimits: jt.EnableTwistLimits,
			MinTwist:          jt.MinTwist,
			MaxTwist:          jt.MaxTwist,
			LimitRestitution:  jt.LimitRestitution,
			LimitStiffness:    jt.LimitStiffness,
			LimitDamping:      jt.LimitDamping,
			MotorTargetVelVec: jt.MotorTargetVel,
			MotorMaxTorque:    jt.MotorMaxTorque,
			DriveTargetRot:    jt.DriveTargetRot,
			DriveStiffness:    jt.DriveStiffness,
			DriveDamping:      jt.DriveDamping,
			DriveMaxTorque:    jt.DriveMaxTorque,
			BreakForce:        jt.BreakForce,
			BreakTorque:       jt.BreakTorque,
			CollideConnected:  jt.CollideConnected,
			Reaction:          snapshotReaction(jt.jointReaction),
			RefInitialized:    jt.refInitialized,
			SwingImpulse:      jt.swingImpulse,
			TwistImpulse:      jt.twistImpulse,
			TwistLimitState:   jt.twistLimitState,
			SwingLimitGamma:   jt.swingLimitGamma,
			SwingLimitBias:    jt.swingLimitBias,
			TwistLimitGamma:   jt.twistLimitGamma,
			TwistLimitBias:    jt.twistLimitBias,
			MotorImpulseVec:   jt.motorImpulse,
			DriveImpulseVec:   jt.driveImpulse,
			DriveGamma:        jt.driveGamma,
			DriveBiasVec:      jt.driveBias,
			DriveActive:       jt.driveActive,
		}, true
	case *SixDOFJoint:
		return JointSnapshot{
			Kind:             "sixdof",
			BodyAID:          bodyIDOrZero(jt.BodyA),
			BodyBID:          bodyIDOrZero(jt.BodyB),
			LocalAnchorA:     jt.LocalAnchorA,
			LocalAnchorB:     jt.LocalAnchorB,
			LocalFrameA:      jt.LocalFrameA,
			LocalFrameB:      jt.LocalFrameB,
			Linear:           jt.Linear,
			Angular:          jt.Angular,
			BreakForce:       jt.BreakForce,
			BreakTorque:      jt.BreakTorque,
			CollideConnected: jt.CollideConnected,
			Reaction:         snapshotReaction(jt.jointReaction),
			RefInitialized:   jt.refInitialized,
			LinState:         snapshotAxisStates(jt.linState),
			AngState:         snapshotAxisStates(jt.angState),
			SingleAxisAngle:  jt.singleAxisAngle,
			SingleAxisIdx:    jt.singleAxisIdx,
			RagdollRootDrive: jt.ragdollRootDrive,
		}, true
	case *GearJoint:
		return JointSnapshot{
			Kind:             "gear",
			BodyAID:          bodyIDOrZero(jt.BodyA),
			BodyBID:          bodyIDOrZero(jt.BodyB),
			LocalAxisA:       jt.LocalAxisA,
			LocalAxisB:       jt.LocalAxisB,
			Ratio:            jt.Ratio,
			BreakForce:       jt.BreakForce,
			BreakTorque:      jt.BreakTorque,
			CollideConnected: jt.CollideConnected,
			Reaction:         snapshotReaction(jt.jointReaction),
			RefInitialized:   jt.refInitialized,
			RefPerpA:         jt.refPerpA,
			RefWorldPerpA:    jt.refWorldPerpA,
			RefPerpB:         jt.refPerpB,
			RefWorldPerpB:    jt.refWorldPerpB,
			AngleA:           jt.angleA,
			AngleB:           jt.angleB,
		}, true
	case *RackAndPinionJoint:
		return JointSnapshot{
			Kind:             "rackandpinion",
			BodyAID:          bodyIDOrZero(jt.BodyA),
			BodyBID:          bodyIDOrZero(jt.BodyB),
			LocalAxisA:       jt.LocalAxisA,
			LocalAxisB:       jt.LocalAxisB,
			Ratio:            jt.Ratio,
			BreakForce:       jt.BreakForce,
			BreakTorque:      jt.BreakTorque,
			CollideConnected: jt.CollideConnected,
			Reaction:         snapshotReaction(jt.jointReaction),
			RefInitialized:   jt.refInitialized,
			RefPerpA:         jt.refPerpA,
			RefWorldPerpA:    jt.refWorldPerpA,
			RefPosB:          jt.refPosB,
			AngleA:           jt.angleA,
		}, true
	case *PulleyJoint:
		return JointSnapshot{
			Kind:             "pulley",
			BodyAID:          bodyIDOrZero(jt.BodyA),
			BodyBID:          bodyIDOrZero(jt.BodyB),
			LocalAnchorA:     jt.LocalAnchorA,
			LocalAnchorB:     jt.LocalAnchorB,
			WorldAnchorA:     jt.WorldAnchorA,
			WorldAnchorB:     jt.WorldAnchorB,
			Ratio:            jt.Ratio,
			MinLength:        jt.MinLength,
			MaxLength:        jt.MaxLength,
			LimitRestitution: jt.LimitRestitution,
			LimitStiffness:   jt.LimitStiffness,
			LimitDamping:     jt.LimitDamping,
			BreakForce:       jt.BreakForce,
			BreakTorque:      jt.BreakTorque,
			CollideConnected: jt.CollideConnected,
			Reaction:         snapshotReaction(jt.jointReaction),
			LimitImpulse:     jt.limitImpulse,
			LimitGamma:       jt.limitGamma,
			LimitBias:        jt.limitBias,
			LimitState:       jt.limitState,
		}, true
	case *PathJoint:
		return JointSnapshot{
			Kind:             "path",
			BodyAID:          bodyIDOrZero(jt.BodyA),
			BodyBID:          bodyIDOrZero(jt.BodyB),
			LocalAnchorA:     jt.LocalAnchorA,
			LocalAnchorB:     jt.LocalAnchorB,
			PathPoints:       slices.Clone(jt.Points),
			PathClosed:       jt.Closed,
			RotationMode:     jt.RotationMode,
			LocalForwardB:    jt.LocalForwardB,
			LocalUpB:         jt.LocalUpB,
			EnableLimits:     jt.EnableLimits,
			MinDistance:      jt.MinDistance,
			MaxDistance:      jt.MaxDistance,
			LimitRestitution: jt.LimitRestitution,
			LimitStiffness:   jt.LimitStiffness,
			LimitDamping:     jt.LimitDamping,
			MotorTargetVel:   jt.MotorTargetVel,
			MotorMaxForce:    jt.MotorMaxForce,
			DriveTargetPos:   jt.DriveTargetPos,
			DriveStiffness:   jt.DriveStiffness,
			DriveDamping:     jt.DriveDamping,
			DriveMaxForce:    jt.DriveMaxForce,
			BreakForce:       jt.BreakForce,
			BreakTorque:      jt.BreakTorque,
			CollideConnected: jt.CollideConnected,
			Reaction:         snapshotReaction(jt.jointReaction),
			PathInitialized:  jt.pathInitialized,
			PathParam:        jt.pathParam,
			PathDistance:     jt.pathDistance,
			MotorImpulse:     jt.motorImpulse,
			DriveImpulse:     jt.driveImpulse,
			DriveGamma:       jt.driveGamma,
			DriveBias:        jt.driveBias,
			DriveActive:      jt.driveActive,
			LimitImpulse:     jt.limitImpulse,
			LimitGamma:       jt.limitGamma,
			LimitBias:        jt.limitBias,
			LimitState:       jt.limitState,
		}, true
	default:
		return JointSnapshot{}, false
	}
}

func restoreJoint3D(js JointSnapshot, existing Joint3D, lookup func(int) *Body) (Joint3D, error) {
	bodyA := lookup(js.BodyAID)
	bodyB := lookup(js.BodyBID)
	switch js.Kind {
	case "distance":
		dst, _ := existing.(*DistanceJoint)
		if dst == nil {
			dst = new(DistanceJoint)
		}
		*dst = DistanceJoint{
			BodyA:            bodyA,
			BodyB:            bodyB,
			LocalAnchorA:     js.LocalAnchorA,
			LocalAnchorB:     js.LocalAnchorB,
			MinDistance:      js.MinDistance,
			MaxDistance:      js.MaxDistance,
			Stiffness:        js.Stiffness,
			Damping:          js.Damping,
			BreakForce:       js.BreakForce,
			BreakTorque:      js.BreakTorque,
			CollideConnected: js.CollideConnected,
			jointReaction:    restoreReaction(js.Reaction),
			accImpulse:       js.AccImpulse,
			mode:             js.Mode,
			targetDist:       js.TargetDist,
			gamma:            js.Gamma,
			bias:             js.Bias,
		}
		return dst, nil
	case "ball":
		dst, _ := existing.(*BallJoint)
		if dst == nil {
			dst = new(BallJoint)
		}
		*dst = BallJoint{
			BodyA:            bodyA,
			BodyB:            bodyB,
			LocalAnchorA:     js.LocalAnchorA,
			LocalAnchorB:     js.LocalAnchorB,
			ConeLimit:        js.ConeLimit,
			LocalAxisA:       js.LocalAxisA,
			LocalAxisB:       js.LocalAxisB,
			LimitRestitution: js.LimitRestitution,
			LimitStiffness:   js.LimitStiffness,
			LimitDamping:     js.LimitDamping,
			BreakForce:       js.BreakForce,
			BreakTorque:      js.BreakTorque,
			CollideConnected: js.CollideConnected,
			jointReaction:    restoreReaction(js.Reaction),
			swingImpulse:     js.SwingImpulse,
			limitGamma:       js.LimitGamma,
			limitBias:        js.LimitBias,
		}
		return dst, nil
	case "hinge":
		dst, _ := existing.(*HingeJoint)
		if dst == nil {
			dst = new(HingeJoint)
		}
		*dst = HingeJoint{
			BodyA:            bodyA,
			BodyB:            bodyB,
			LocalAnchorA:     js.LocalAnchorA,
			LocalAnchorB:     js.LocalAnchorB,
			LocalAxisA:       js.LocalAxisA,
			LocalAxisB:       js.LocalAxisB,
			EnableLimits:     js.EnableLimits,
			MinAngle:         js.MinAngle,
			MaxAngle:         js.MaxAngle,
			LimitRestitution: js.LimitRestitution,
			LimitStiffness:   js.LimitStiffness,
			LimitDamping:     js.LimitDamping,
			MotorTargetVel:   js.MotorTargetVel,
			MotorMaxTorque:   js.MotorMaxTorque,
			DriveTargetAngle: js.DriveTargetAngle,
			DriveStiffness:   js.DriveStiffness,
			DriveDamping:     js.DriveDamping,
			DriveMaxTorque:   js.DriveMaxTorque,
			BreakForce:       js.BreakForce,
			BreakTorque:      js.BreakTorque,
			CollideConnected: js.CollideConnected,
			jointReaction:    restoreReaction(js.Reaction),
			refInitialized:   js.RefInitialized,
			refPerpA:         js.RefPerpA,
			refPerpB:         js.RefPerpB,
			motorImpulse:     js.MotorImpulse,
			driveImpulse:     js.DriveImpulse,
			driveGamma:       js.DriveGamma,
			driveBias:        js.DriveBias,
			driveActive:      js.DriveActive,
			limitImpulse:     js.LimitImpulse,
			limitGamma:       js.LimitGamma,
			limitBias:        js.LimitBias,
			limitState:       js.LimitState,
			angle:            js.Angle,
		}
		return dst, nil
	case "slider":
		dst, _ := existing.(*SliderJoint)
		if dst == nil {
			dst = new(SliderJoint)
		}
		*dst = SliderJoint{
			BodyA:            bodyA,
			BodyB:            bodyB,
			LocalAnchorA:     js.LocalAnchorA,
			LocalAnchorB:     js.LocalAnchorB,
			LocalAxisA:       js.LocalAxisA,
			EnableLimits:     js.EnableLimits,
			MinTranslation:   js.MinTranslation,
			MaxTranslation:   js.MaxTranslation,
			LimitRestitution: js.LimitRestitution,
			LimitStiffness:   js.LimitStiffness,
			LimitDamping:     js.LimitDamping,
			MotorTargetVel:   js.MotorTargetVel,
			MotorMaxForce:    js.MotorMaxForce,
			DriveTargetPos:   js.DriveTargetPos,
			DriveStiffness:   js.DriveStiffness,
			DriveDamping:     js.DriveDamping,
			DriveMaxForce:    js.DriveMaxForce,
			BreakForce:       js.BreakForce,
			BreakTorque:      js.BreakTorque,
			CollideConnected: js.CollideConnected,
			jointReaction:    restoreReaction(js.Reaction),
			refRelRot:        js.RefRelRot,
			refInitialized:   js.RefInitialized,
			motorImpulse:     js.MotorImpulse,
			driveImpulse:     js.DriveImpulse,
			driveGamma:       js.DriveGamma,
			driveBias:        js.DriveBias,
			driveActive:      js.DriveActive,
			limitImpulse:     js.LimitImpulse,
			limitGamma:       js.LimitGamma,
			limitBias:        js.LimitBias,
			limitState:       js.LimitState,
		}
		return dst, nil
	case "fixed":
		dst, _ := existing.(*FixedJoint)
		if dst == nil {
			dst = new(FixedJoint)
		}
		*dst = FixedJoint{
			BodyA:            bodyA,
			BodyB:            bodyB,
			LocalAnchorA:     js.LocalAnchorA,
			LocalAnchorB:     js.LocalAnchorB,
			RefRelRot:        js.RefRelRot,
			BreakForce:       js.BreakForce,
			BreakTorque:      js.BreakTorque,
			CollideConnected: js.CollideConnected,
			jointReaction:    restoreReaction(js.Reaction),
			refInitialized:   js.RefInitialized,
		}
		return dst, nil
	case "swingtwist":
		dst, _ := existing.(*SwingTwistJoint)
		if dst == nil {
			dst = new(SwingTwistJoint)
		}
		*dst = SwingTwistJoint{
			BodyA:             bodyA,
			BodyB:             bodyB,
			LocalAnchorA:      js.LocalAnchorA,
			LocalAnchorB:      js.LocalAnchorB,
			TwistAxisA:        js.TwistAxisA,
			TwistAxisB:        js.TwistAxisB,
			PlaneAxisA:        js.PlaneAxisA,
			PlaneAxisB:        js.PlaneAxisB,
			EnableSwingLimits: js.EnableSwingLimits,
			SwingMin1:         js.SwingMin1,
			SwingMax1:         js.SwingMax1,
			SwingMin2:         js.SwingMin2,
			SwingMax2:         js.SwingMax2,
			EnableTwistLimits: js.EnableTwistLimits,
			MinTwist:          js.MinTwist,
			MaxTwist:          js.MaxTwist,
			LimitRestitution:  js.LimitRestitution,
			LimitStiffness:    js.LimitStiffness,
			LimitDamping:      js.LimitDamping,
			MotorTargetVel:    js.MotorTargetVelVec,
			MotorMaxTorque:    js.MotorMaxTorque,
			DriveTargetRot:    js.DriveTargetRot,
			DriveStiffness:    js.DriveStiffness,
			DriveDamping:      js.DriveDamping,
			DriveMaxTorque:    js.DriveMaxTorque,
			BreakForce:        js.BreakForce,
			BreakTorque:       js.BreakTorque,
			CollideConnected:  js.CollideConnected,
			jointReaction:     restoreReaction(js.Reaction),
			refInitialized:    js.RefInitialized,
			swingImpulse:      js.SwingImpulse,
			twistImpulse:      js.TwistImpulse,
			twistLimitState:   js.TwistLimitState,
			swingLimitGamma:   js.SwingLimitGamma,
			swingLimitBias:    js.SwingLimitBias,
			twistLimitGamma:   js.TwistLimitGamma,
			twistLimitBias:    js.TwistLimitBias,
			motorImpulse:      js.MotorImpulseVec,
			driveImpulse:      js.DriveImpulseVec,
			driveGamma:        js.DriveGamma,
			driveBias:         js.DriveBiasVec,
			driveActive:       js.DriveActive,
		}
		return dst, nil
	case "sixdof":
		dst, _ := existing.(*SixDOFJoint)
		if dst == nil {
			dst = new(SixDOFJoint)
		}
		*dst = SixDOFJoint{
			BodyA:            bodyA,
			BodyB:            bodyB,
			LocalAnchorA:     js.LocalAnchorA,
			LocalAnchorB:     js.LocalAnchorB,
			LocalFrameA:      js.LocalFrameA,
			LocalFrameB:      js.LocalFrameB,
			Linear:           js.Linear,
			Angular:          js.Angular,
			BreakForce:       js.BreakForce,
			BreakTorque:      js.BreakTorque,
			CollideConnected: js.CollideConnected,
			jointReaction:    restoreReaction(js.Reaction),
			refInitialized:   js.RefInitialized,
			linState:         restoreAxisStates(js.LinState),
			angState:         restoreAxisStates(js.AngState),
			singleAxisAngle:  js.SingleAxisAngle,
			singleAxisIdx:    js.SingleAxisIdx,
			ragdollRootDrive: js.RagdollRootDrive,
		}
		return dst, nil
	case "gear":
		dst, _ := existing.(*GearJoint)
		if dst == nil {
			dst = new(GearJoint)
		}
		*dst = GearJoint{
			BodyA:            bodyA,
			BodyB:            bodyB,
			LocalAxisA:       js.LocalAxisA,
			LocalAxisB:       js.LocalAxisB,
			Ratio:            js.Ratio,
			BreakForce:       js.BreakForce,
			BreakTorque:      js.BreakTorque,
			CollideConnected: js.CollideConnected,
			jointReaction:    restoreReaction(js.Reaction),
			refInitialized:   js.RefInitialized,
			refPerpA:         js.RefPerpA,
			refWorldPerpA:    js.RefWorldPerpA,
			refPerpB:         js.RefPerpB,
			refWorldPerpB:    js.RefWorldPerpB,
			angleA:           js.AngleA,
			angleB:           js.AngleB,
		}
		return dst, nil
	case "rackandpinion":
		dst, _ := existing.(*RackAndPinionJoint)
		if dst == nil {
			dst = new(RackAndPinionJoint)
		}
		*dst = RackAndPinionJoint{
			BodyA:            bodyA,
			BodyB:            bodyB,
			LocalAxisA:       js.LocalAxisA,
			LocalAxisB:       js.LocalAxisB,
			Ratio:            js.Ratio,
			BreakForce:       js.BreakForce,
			BreakTorque:      js.BreakTorque,
			CollideConnected: js.CollideConnected,
			jointReaction:    restoreReaction(js.Reaction),
			refInitialized:   js.RefInitialized,
			refPerpA:         js.RefPerpA,
			refWorldPerpA:    js.RefWorldPerpA,
			refPosB:          js.RefPosB,
			angleA:           js.AngleA,
		}
		return dst, nil
	case "pulley":
		dst, _ := existing.(*PulleyJoint)
		if dst == nil {
			dst = new(PulleyJoint)
		}
		*dst = PulleyJoint{
			BodyA:            bodyA,
			BodyB:            bodyB,
			LocalAnchorA:     js.LocalAnchorA,
			LocalAnchorB:     js.LocalAnchorB,
			WorldAnchorA:     js.WorldAnchorA,
			WorldAnchorB:     js.WorldAnchorB,
			Ratio:            js.Ratio,
			MinLength:        js.MinLength,
			MaxLength:        js.MaxLength,
			LimitRestitution: js.LimitRestitution,
			LimitStiffness:   js.LimitStiffness,
			LimitDamping:     js.LimitDamping,
			BreakForce:       js.BreakForce,
			BreakTorque:      js.BreakTorque,
			CollideConnected: js.CollideConnected,
			jointReaction:    restoreReaction(js.Reaction),
			limitImpulse:     js.LimitImpulse,
			limitGamma:       js.LimitGamma,
			limitBias:        js.LimitBias,
			limitState:       js.LimitState,
		}
		return dst, nil
	case "path":
		dst, _ := existing.(*PathJoint)
		if dst == nil {
			dst = new(PathJoint)
		}
		*dst = PathJoint{
			BodyA:            bodyA,
			BodyB:            bodyB,
			LocalAnchorA:     js.LocalAnchorA,
			LocalAnchorB:     js.LocalAnchorB,
			Points:           slices.Clone(js.PathPoints),
			Closed:           js.PathClosed,
			RotationMode:     js.RotationMode,
			LocalForwardB:    js.LocalForwardB,
			LocalUpB:         js.LocalUpB,
			EnableLimits:     js.EnableLimits,
			MinDistance:      js.MinDistance,
			MaxDistance:      js.MaxDistance,
			LimitRestitution: js.LimitRestitution,
			LimitStiffness:   js.LimitStiffness,
			LimitDamping:     js.LimitDamping,
			MotorTargetVel:   js.MotorTargetVel,
			MotorMaxForce:    js.MotorMaxForce,
			DriveTargetPos:   js.DriveTargetPos,
			DriveStiffness:   js.DriveStiffness,
			DriveDamping:     js.DriveDamping,
			DriveMaxForce:    js.DriveMaxForce,
			BreakForce:       js.BreakForce,
			BreakTorque:      js.BreakTorque,
			CollideConnected: js.CollideConnected,
			jointReaction:    restoreReaction(js.Reaction),
			pathInitialized:  js.PathInitialized,
			pathParam:        js.PathParam,
			pathDistance:     js.PathDistance,
			motorImpulse:     js.MotorImpulse,
			driveImpulse:     js.DriveImpulse,
			driveGamma:       js.DriveGamma,
			driveBias:        js.DriveBias,
			driveActive:      js.DriveActive,
			limitImpulse:     js.LimitImpulse,
			limitGamma:       js.LimitGamma,
			limitBias:        js.LimitBias,
			limitState:       js.LimitState,
		}
		dst.ensurePathCache()
		return dst, nil
	default:
		return nil, fmt.Errorf("physics3d: unknown joint kind %q", js.Kind)
	}
}

func newTriMeshFromTriangles(tris []Triangle) *TriMeshCollider {
	copied := make([]Triangle, len(tris))
	copy(copied, tris)
	tm := &TriMeshCollider{
		Friction:  0.5,
		Triangles: copied,
	}
	tm.rebuildBVH()
	return tm
}

// Save captures a deep, deterministic, JSON-serializable snapshot of w,
// including all private solver state (warm-start impulse cache, sleep timers,
// previous poses, active contact/trigger pairs, joint state, and colliders).
func (w *World) Save() WorldSnapshot {
	if w == nil {
		return WorldSnapshot{Version: SnapshotVersion}
	}
	snap := WorldSnapshot{
		Version:               SnapshotVersion,
		Gravity:               w.Gravity,
		SolverIterations:      w.SolverIterations,
		Substeps:              w.Substeps,
		EnablePositionCleanup: w.EnablePositionCleanup,
		DisableSleep:          w.DisableSleep,
		SleepLinearThreshold:  w.SleepLinearThreshold,
		SleepAngularThreshold: w.SleepAngularThreshold,
		TimeToSleep:           w.TimeToSleep,
		NextID:                w.nextID,
		NextColliderID:        w.nextColliderID,
	}

	var matIndexByPtr map[*PhysicsMaterial]int
	internMaterial := func(m *PhysicsMaterial) int {
		if m == nil {
			return -1
		}
		if matIndexByPtr == nil {
			matIndexByPtr = make(map[*PhysicsMaterial]int)
		}
		idx, ok := matIndexByPtr[m]
		if !ok {
			idx = len(snap.Materials)
			matIndexByPtr[m] = idx
			snap.Materials = append(snap.Materials, *m)
		}
		return idx
	}

	if len(w.bodies) > 0 {
		snap.Bodies = make([]BodySnapshot, 0, len(w.bodies))
		for _, b := range w.bodies {
			if b == nil {
				continue
			}
			var matIdx *int
			if b.Material != nil {
				idx := internMaterial(b.Material)
				matIdx = &idx
			}
			bs := snapshotBody3D(b, matIdx)
			if bs.Shape.Kind == ShapeCompound {
				// snapshotBody3D cloned the children, so clearing Material here leaves b untouched.
				for ci := range bs.Shape.Children {
					child := &bs.Shape.Children[ci]
					if child.Material == nil {
						continue
					}
					if bs.ChildMaterialIndices == nil {
						bs.ChildMaterialIndices = make([]int, len(bs.Shape.Children))
						for k := range bs.ChildMaterialIndices {
							bs.ChildMaterialIndices[k] = -1
						}
					}
					bs.ChildMaterialIndices[ci] = internMaterial(child.Material)
					child.Material = nil
				}
			}
			snap.Bodies = append(snap.Bodies, bs)
		}
	}

	if len(w.cache) > 0 {
		keys := make([]contactKey, 0, len(w.cache))
		for k := range w.cache {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, compareContactKeys)
		snap.WarmStartCache = make([]CachedImpulseSnapshot, len(keys))
		for i, k := range keys {
			c := w.cache[k]
			pts := make([]CachedPointSnapshot, c.count)
			var totalN float32
			var totalT Vec3
			for p := 0; p < c.count; p++ {
				cp := c.points[p]
				pts[p] = CachedPointSnapshot{
					LocalA:         cp.localA,
					LocalB:         cp.localB,
					FeatureID:      cp.featureID,
					NormalImpulse:  cp.normalImpulse,
					TangentImpulse: cp.tangentImpulse,
				}
				totalN += cp.normalImpulse
				totalT = totalT.Add(cp.tangentImpulse)
			}
			snap.WarmStartCache[i] = CachedImpulseSnapshot{
				BodyAID:        k.a,
				BodyBID:        k.b,
				ChildA:         k.childA,
				ChildB:         k.childB,
				Normal:         c.normal,
				NormalImpulse:  totalN,
				TangentImpulse: totalT,
				Points:         pts,
			}
		}
	}

	if len(w.activeContacts) > 0 {
		keys := make([]contactKey, 0, len(w.activeContacts))
		for k := range w.activeContacts {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, compareContactKeys)
		snap.ActiveContacts = make([]ActiveContactSnapshot, len(keys))
		for i, k := range keys {
			rec := w.activeContacts[k]
			snap.ActiveContacts[i] = ActiveContactSnapshot{
				KeyA:           k.a,
				KeyB:           k.b,
				KeyChildA:      k.childA,
				KeyChildB:      k.childB,
				BodyAID:        bodyIDOrZero(rec.a),
				BodyBID:        bodyIDOrZero(rec.b),
				ChildIndexA:    rec.childA,
				ChildIndexB:    rec.childB,
				Point:          rec.point,
				Normal:         rec.normal,
				Depth:          rec.depth,
				NormalImpulse:  rec.normalImpulse,
				TangentImpulse: rec.tangentImpulse,
				IsTrigger:      rec.isTrigger,
				Feature:        rec.feature,
			}
			switch rec.colliderKind() {
			case staticTriMesh:
				snap.ActiveContacts[i].TriMeshID = rec.colliderID()
			case staticHeightfield:
				snap.ActiveContacts[i].HeightfieldID = rec.colliderID()
			case staticVoxel:
				snap.ActiveContacts[i].VoxelID = rec.colliderID()
			}
		}
	}

	if len(w.contactEvents) > 0 {
		snap.ContactEvents = make([]ContactEventSnapshot, len(w.contactEvents))
		for i, ev := range w.contactEvents {
			snap.ContactEvents[i] = ContactEventSnapshot{
				Kind:           ev.Kind,
				BodyAID:        bodyIDOrZero(ev.BodyA),
				BodyBID:        bodyIDOrZero(ev.BodyB),
				ChildIndexA:    ev.ChildIndexA,
				ChildIndexB:    ev.ChildIndexB,
				Point:          ev.Point,
				Normal:         ev.Normal,
				Depth:          ev.Depth,
				NormalImpulse:  ev.NormalImpulse,
				TangentImpulse: ev.TangentImpulse,
				IsTrigger:      ev.IsTrigger,
				Feature:        ev.Feature,
			}
			switch {
			case ev.TriMesh != nil:
				snap.ContactEvents[i].TriMeshID = ev.TriMesh.ID
			case ev.Heightfield != nil:
				snap.ContactEvents[i].HeightfieldID = ev.Heightfield.ID
			case ev.Voxel != nil:
				snap.ContactEvents[i].VoxelID = ev.Voxel.ID
			}
		}
	}

	if len(w.jointBreakEvents) > 0 {
		snap.JointBreakEvents = make([]JointBreakEventSnapshot, len(w.jointBreakEvents))
		for i, ev := range w.jointBreakEvents {
			var jsPtr *JointSnapshot
			if js, ok := snapshotJoint3D(ev.Joint); ok {
				jsPtr = &js
			}
			snap.JointBreakEvents[i] = JointBreakEventSnapshot{
				Joint:   jsPtr,
				BodyAID: bodyIDOrZero(ev.BodyA),
				BodyBID: bodyIDOrZero(ev.BodyB),
				Force:   ev.Force,
				Torque:  ev.Torque,
			}
		}
	}

	if len(w.ignoredPairs) > 0 {
		keys := make([]pairKey, 0, len(w.ignoredPairs))
		for k := range w.ignoredPairs {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, comparePairKeys)
		snap.IgnoredPairs = make([]PairKeySnapshot, len(keys))
		for i, k := range keys {
			snap.IgnoredPairs[i] = PairKeySnapshot{A: k.a, B: k.b}
		}
	}
	if keys := sortedPairKeys(w.ignoredStatic); len(keys) > 0 {
		snap.IgnoredStaticPairs = make([]PairKeySnapshot, len(keys))
		for i, k := range keys {
			snap.IgnoredStaticPairs[i] = PairKeySnapshot{A: k.a, B: k.b}
		}
	}

	if len(w.joints) > 0 {
		snap.Joints = make([]JointSnapshot, 0, len(w.joints))
		for _, j := range w.joints {
			if js, ok := snapshotJoint3D(j); ok {
				snap.Joints = append(snap.Joints, js)
			}
		}
	}

	if len(w.triMeshes) > 0 {
		snap.TriMeshes = make([]TriMeshSnapshot, 0, len(w.triMeshes))
		for _, tm := range w.triMeshes {
			if tm == nil {
				continue
			}
			tris := make([]Triangle, len(tm.Triangles))
			copy(tris, tm.Triangles)
			var matIndices []int
			if len(tm.Materials) > 0 {
				matIndices = make([]int, len(tm.Materials))
				for i, m := range tm.Materials {
					matIndices[i] = internMaterial(m)
				}
			}
			var triMats []uint16
			if len(tm.TriangleMaterials) > 0 {
				triMats = make([]uint16, len(tm.TriangleMaterials))
				copy(triMats, tm.TriangleMaterials)
			}
			var vertexCount int
			var flatIndices []uint32
			if len(tm.triIndices) == len(tm.Triangles) && (tm.vertexCount > 0 || len(tm.triIndices) > 0) {
				vertexCount = tm.vertexCount
				if len(tm.triIndices) > 0 {
					flatIndices = make([]uint32, 0, 3*len(tm.triIndices))
					for _, triIdx := range tm.triIndices {
						flatIndices = append(flatIndices, triIdx[0], triIdx[1], triIdx[2])
					}
				}
			}
			snap.TriMeshes = append(snap.TriMeshes, TriMeshSnapshot{
				ID:                 tm.ID,
				Tag:                tm.Tag,
				Layer:              tm.Layer,
				Mask:               tm.Mask,
				Friction:           tm.Friction,
				Restitution:        tm.Restitution,
				StaticFriction:     tm.StaticFriction,
				FrictionCombine:    tm.FrictionCombine,
				RestitutionCombine: tm.RestitutionCombine,
				SurfaceVel:         tm.SurfaceVel,
				SurfaceAngularVel:  tm.SurfaceAngularVel,
				MaterialIndices:    matIndices,
				TriangleMaterials:  triMats,
				VertexCount:        vertexCount,
				Indices:            flatIndices,
				Triangles:          tris,
			})
		}
	}

	if len(w.heightfields) > 0 {
		snap.Heightfields = make([]HeightfieldSnapshot, 0, len(w.heightfields))
		for _, hf := range w.heightfields {
			if hf == nil {
				continue
			}
			heights := make([]float32, len(hf.Heights))
			copy(heights, hf.Heights)
			var matIndices []int
			if len(hf.Materials) > 0 {
				matIndices = make([]int, len(hf.Materials))
				for i, m := range hf.Materials {
					matIndices[i] = internMaterial(m)
				}
			}
			var cellMats []uint16
			if len(hf.CellMaterials) > 0 {
				cellMats = make([]uint16, len(hf.CellMaterials))
				copy(cellMats, hf.CellMaterials)
			}
			var holes []byte
			if hf.HasHoles() {
				cellCount := (hf.Cols - 1) * (hf.Rows - 1)
				byteLen := (cellCount + 7) >> 3
				holes = make([]byte, byteLen)
				copy(holes, hf.Holes)
				if rem := cellCount & 7; rem > 0 {
					holes[byteLen-1] &= (1 << uint(rem)) - 1
				}
			}
			snap.Heightfields = append(snap.Heightfields, HeightfieldSnapshot{
				ID:                 hf.ID,
				Tag:                hf.Tag,
				Layer:              hf.Layer,
				Mask:               hf.Mask,
				Friction:           hf.Friction,
				Restitution:        hf.Restitution,
				StaticFriction:     hf.StaticFriction,
				FrictionCombine:    hf.FrictionCombine,
				RestitutionCombine: hf.RestitutionCombine,
				MaterialIndices:    matIndices,
				CellMaterials:      cellMats,
				Diagonal:           hf.Diagonal,
				Holes:              holes,
				Cols:               hf.Cols,
				Rows:               hf.Rows,
				CellSize:           hf.CellSize,
				Origin:             hf.Origin,
				Heights:            heights,
			})
		}
	}

	if len(w.voxels) > 0 {
		snap.Voxels = make([]VoxelColliderSnapshot, 0, len(w.voxels))
		for _, vc := range w.voxels {
			if vc == nil {
				continue
			}
			snap.Voxels = append(snap.Voxels, VoxelColliderSnapshot{
				ID:                 vc.ID,
				Tag:                vc.Tag,
				Layer:              vc.Layer,
				Mask:               vc.Mask,
				Friction:           vc.Friction,
				Restitution:        vc.Restitution,
				StaticFriction:     vc.StaticFriction,
				FrictionCombine:    vc.FrictionCombine,
				RestitutionCombine: vc.RestitutionCombine,
				Origin:             vc.Origin,
			})
		}
	}

	return snap
}

func validateJointSnapshot(where string, js JointSnapshot) error {
	switch js.Kind {
	case "distance", "ball", "hinge", "slider", "fixed", "swingtwist", "sixdof", "gear", "rackandpinion", "pulley", "path":
	default:
		return fmt.Errorf("physics3d: %s has unknown kind %q", where, js.Kind)
	}
	if err := validateLimitSettings(js.LimitRestitution, js.LimitStiffness, js.LimitDamping); err != nil {
		return fmt.Errorf("physics3d: %s: %w", where, err)
	}
	if !isFinite32(js.BreakForce) || !isFinite32(js.BreakTorque) {
		return fmt.Errorf("physics3d: %s has non-finite break threshold", where)
	}
	switch js.Kind {
	case "ball", "hinge", "slider":
		if !isFinite32(js.LimitGamma) || !isFinite32(js.LimitBias) {
			return fmt.Errorf("physics3d: %s has non-finite limit solver state", where)
		}
	case "swingtwist":
		if !isFiniteVec(js.MotorTargetVelVec) || !isFinite32(js.MotorMaxTorque) || js.MotorMaxTorque < 0 {
			return fmt.Errorf("physics3d: %s has invalid swingtwist motor parameters", where)
		}
		if !isFiniteQuat(js.DriveTargetRot) ||
			!isFinite32(js.DriveStiffness) || js.DriveStiffness < 0 ||
			!isFinite32(js.DriveDamping) || js.DriveDamping < 0 ||
			!isFinite32(js.DriveMaxTorque) || js.DriveMaxTorque < 0 {
			return fmt.Errorf("physics3d: %s has invalid swingtwist drive parameters", where)
		}
		if !isFinite32(js.SwingLimitGamma) || !isFinite32(js.SwingLimitBias) ||
			!isFinite32(js.TwistLimitGamma) || !isFinite32(js.TwistLimitBias) ||
			!isFinite32(js.DriveGamma) || !isFiniteVec(js.DriveBiasVec) ||
			!isFiniteVec(js.MotorImpulseVec) || !isFiniteVec(js.DriveImpulseVec) {
			return fmt.Errorf("physics3d: %s has non-finite swingtwist solver state", where)
		}
	case "sixdof":
		for k := range 3 {
			if err := validateLimitSettings(js.Linear[k].LimitRestitution, js.Linear[k].LimitStiffness, js.Linear[k].LimitDamping); err != nil {
				return fmt.Errorf("physics3d: %s linear[%d]: %w", where, k, err)
			}
			if err := validateLimitSettings(js.Angular[k].LimitRestitution, js.Angular[k].LimitStiffness, js.Angular[k].LimitDamping); err != nil {
				return fmt.Errorf("physics3d: %s angular[%d]: %w", where, k, err)
			}
			if !isFinite32(js.LinState[k].LimitGamma) || !isFinite32(js.LinState[k].LimitBias) ||
				!isFinite32(js.AngState[k].LimitGamma) || !isFinite32(js.AngState[k].LimitBias) {
				return fmt.Errorf("physics3d: %s axis[%d] has non-finite limit solver state", where, k)
			}
		}
	case "gear":
		if js.BodyAID == 0 || js.BodyBID == 0 || js.BodyAID == js.BodyBID {
			return fmt.Errorf("physics3d: %s gear requires distinct non-zero body IDs", where)
		}
		if err := validateNonZeroAxis("localAxisA", js.LocalAxisA); err != nil {
			return fmt.Errorf("physics3d: %s: %w", where, err)
		}
		if err := validateNonZeroAxis("localAxisB", js.LocalAxisB); err != nil {
			return fmt.Errorf("physics3d: %s: %w", where, err)
		}
		if !isFinite32(js.Ratio) || abs32(js.Ratio) <= 1e-8 {
			return fmt.Errorf("physics3d: %s gear ratio must be finite and non-zero, got %v", where, js.Ratio)
		}
		if !isFinite32(js.AngleA) || !isFinite32(js.AngleB) {
			return fmt.Errorf("physics3d: %s gear has non-finite angle state", where)
		}
		if js.RefInitialized && (!isFiniteVec(js.RefPerpA) || !isFiniteVec(js.RefWorldPerpA) || !isFiniteVec(js.RefPerpB) || !isFiniteVec(js.RefWorldPerpB)) {
			return fmt.Errorf("physics3d: %s gear has non-finite reference frame", where)
		}
	case "rackandpinion":
		if js.BodyAID == 0 || js.BodyBID == 0 || js.BodyAID == js.BodyBID {
			return fmt.Errorf("physics3d: %s rackandpinion requires distinct non-zero body IDs", where)
		}
		if err := validateNonZeroAxis("localAxisA", js.LocalAxisA); err != nil {
			return fmt.Errorf("physics3d: %s: %w", where, err)
		}
		if err := validateNonZeroAxis("localAxisB", js.LocalAxisB); err != nil {
			return fmt.Errorf("physics3d: %s: %w", where, err)
		}
		if !isFinite32(js.Ratio) || abs32(js.Ratio) <= 1e-8 {
			return fmt.Errorf("physics3d: %s rackandpinion ratio must be finite and non-zero, got %v", where, js.Ratio)
		}
		if !isFinite32(js.AngleA) {
			return fmt.Errorf("physics3d: %s rackandpinion has non-finite angleA", where)
		}
		if js.RefInitialized && (!isFiniteVec(js.RefPerpA) || !isFiniteVec(js.RefWorldPerpA) || !isFiniteVec(js.RefPosB)) {
			return fmt.Errorf("physics3d: %s rackandpinion has non-finite reference state", where)
		}
	case "pulley":
		if js.BodyAID == 0 || js.BodyBID == 0 || js.BodyAID == js.BodyBID {
			return fmt.Errorf("physics3d: %s pulley requires distinct non-zero body IDs", where)
		}
		if !isFiniteVec(js.LocalAnchorA) || !isFiniteVec(js.LocalAnchorB) || !isFiniteVec(js.WorldAnchorA) || !isFiniteVec(js.WorldAnchorB) {
			return fmt.Errorf("physics3d: %s pulley has non-finite anchors", where)
		}
		if !isFinite32(js.Ratio) || js.Ratio <= 1e-8 {
			return fmt.Errorf("physics3d: %s pulley ratio must be finite and positive, got %v", where, js.Ratio)
		}
		if !isFinite32(js.MinLength) || js.MinLength < 0 {
			return fmt.Errorf("physics3d: %s pulley minLength must be finite and >= 0, got %v", where, js.MinLength)
		}
		if !isFinite32(js.MaxLength) || js.MaxLength <= 0 || js.MaxLength < js.MinLength {
			return fmt.Errorf("physics3d: %s pulley maxLength (%v) must be finite, > 0, and >= minLength (%v)", where, js.MaxLength, js.MinLength)
		}
		if !isFinite32(js.LimitImpulse) || !isFinite32(js.LimitGamma) || !isFinite32(js.LimitBias) ||
			js.LimitState < -1 || js.LimitState > 2 {
			return fmt.Errorf("physics3d: %s pulley has invalid limit solver state", where)
		}
	case "path":
		if js.BodyBID == 0 || js.BodyAID == js.BodyBID {
			return fmt.Errorf("physics3d: %s path requires non-zero bodyB distinct from bodyA", where)
		}
		if !isFiniteVec(js.LocalAnchorA) || !isFiniteVec(js.LocalAnchorB) || !isFiniteVec(js.LocalForwardB) || !isFiniteVec(js.LocalUpB) {
			return fmt.Errorf("physics3d: %s path has non-finite anchors or rider axes", where)
		}
		if len(js.PathPoints) < 2 {
			return fmt.Errorf("physics3d: %s path requires at least 2 points, got %d", where, len(js.PathPoints))
		}
		numSegs := len(js.PathPoints) - 1
		if js.PathClosed {
			numSegs = len(js.PathPoints)
		}
		var totalLen float64
		for pi, pt := range js.PathPoints {
			if !isFiniteVec(pt) {
				return fmt.Errorf("physics3d: %s pathPoints[%d] must be finite", where, pi)
			}
		}
		for si := range numSegs {
			p0 := js.PathPoints[si]
			p1 := js.PathPoints[(si+1)%len(js.PathPoints)]
			totalLen += float64(p1.Sub(p0).Len())
		}
		if totalLen <= 1e-6 {
			return fmt.Errorf("physics3d: %s path total length must be positive", where)
		}
		if js.RotationMode < PathRotationFree || js.RotationMode > PathRotationFull {
			return fmt.Errorf("physics3d: %s path has invalid rotationMode %d", where, js.RotationMode)
		}
		if js.RotationMode == PathRotationFull && js.LocalForwardB.LenSq() > 1e-12 && js.LocalUpB.LenSq() > 1e-12 {
			if js.LocalForwardB.Norm().Cross(js.LocalUpB.Norm()).LenSq() <= 1e-8 {
				return fmt.Errorf("physics3d: %s path localForwardB and localUpB must not be parallel for PathRotationFull", where)
			}
		}
		if !isFinite32(js.MinDistance) || !isFinite32(js.MaxDistance) {
			return fmt.Errorf("physics3d: %s path has non-finite distance limits", where)
		}
		if js.EnableLimits && js.MinDistance > js.MaxDistance {
			return fmt.Errorf("physics3d: %s path minDistance (%v) > maxDistance (%v)", where, js.MinDistance, js.MaxDistance)
		}
		if !isFinite32(js.MotorTargetVel) || !isFinite32(js.MotorMaxForce) || js.MotorMaxForce < 0 ||
			!isFinite32(js.DriveTargetPos) || !isFinite32(js.DriveStiffness) || js.DriveStiffness < 0 ||
			!isFinite32(js.DriveDamping) || js.DriveDamping < 0 || !isFinite32(js.DriveMaxForce) || js.DriveMaxForce < 0 {
			return fmt.Errorf("physics3d: %s path has invalid motor/drive parameters", where)
		}
		if !isFinite32(js.PathParam) || !isFinite32(js.PathDistance) ||
			!isFinite32(js.MotorImpulse) || !isFinite32(js.DriveImpulse) ||
			!isFinite32(js.DriveGamma) || !isFinite32(js.DriveBias) ||
			!isFinite32(js.LimitImpulse) || !isFinite32(js.LimitGamma) || !isFinite32(js.LimitBias) ||
			js.LimitState < -1 || js.LimitState > 2 {
			return fmt.Errorf("physics3d: %s path has invalid solver state", where)
		}
	}
	return nil
}

// Restore replaces w's state from snap. Existing *Body, Joint3D, and collider pointers are reused in place by ID/slot when possible so external handles (such as vehicle chassis pointers), Body.UserData, shared *PhysicsMaterial pointers whose values still match snap, and World callbacks stay valid across rollback restores. Shared materials snapshotted in snap.Materials also remain shared when restoring into a fresh World.
func (w *World) Restore(snap WorldSnapshot) error {
	if w == nil {
		return errors.New("physics3d: cannot restore nil World")
	}
	if snap.Version < oldestSnapshotVersion || snap.Version > SnapshotVersion {
		return fmt.Errorf("physics3d: unsupported WorldSnapshot version %d (want %d to %d)", snap.Version, oldestSnapshotVersion, SnapshotVersion)
	}
	for i, bs := range snap.Bodies {
		if bs.MaterialIndex != nil && (*bs.MaterialIndex < 0 || *bs.MaterialIndex >= len(snap.Materials)) {
			return fmt.Errorf("physics3d: bodies[%d] has out-of-range materialIndex %d (materials len %d)", i, *bs.MaterialIndex, len(snap.Materials))
		}
		if len(bs.ChildMaterialIndices) > 0 && (bs.Shape.Kind != ShapeCompound || len(bs.ChildMaterialIndices) != len(bs.Shape.Children)) {
			return fmt.Errorf("physics3d: bodies[%d] has %d childMaterialIndices for %d compound children", i, len(bs.ChildMaterialIndices), len(bs.Shape.Children))
		}
		for j, idx := range bs.ChildMaterialIndices {
			if idx < -1 || idx >= len(snap.Materials) {
				return fmt.Errorf("physics3d: bodies[%d].childMaterialIndices[%d] has out-of-range materialIndex %d (materials len %d)", i, j, idx, len(snap.Materials))
			}
		}
		if bs.AllowedDOFs&^LockAll != 0 || bs.LastEffectiveDOFs&^LockAll != 0 {
			return fmt.Errorf("physics3d: bodies[%d] has invalid allowedDOFs bitmask %#x", i, uint8(bs.AllowedDOFs|bs.LastEffectiveDOFs))
		}
		if !isFiniteVec(bs.SurfaceVel) || !isFiniteVec(bs.SurfaceAngularVel) {
			return fmt.Errorf("physics3d: bodies[%d] has non-finite surface velocity", i)
		}
		if !isFiniteVec(bs.Force) || !isFiniteVec(bs.Torque) {
			return fmt.Errorf("physics3d: bodies[%d] has non-finite accumulated force or torque", i)
		}
	}
	for i, tms := range snap.TriMeshes {
		if !isFiniteVec(tms.SurfaceVel) || !isFiniteVec(tms.SurfaceAngularVel) {
			return fmt.Errorf("physics3d: triMeshes[%d] has non-finite surface velocity", i)
		}
		for j, idx := range tms.MaterialIndices {
			if idx < -1 || idx >= len(snap.Materials) {
				return fmt.Errorf("physics3d: triMeshes[%d].materialIndices[%d] has out-of-range materialIndex %d (materials len %d)", i, j, idx, len(snap.Materials))
			}
		}
		if tms.VertexCount < 0 {
			return fmt.Errorf("physics3d: triMeshes[%d] has negative vertexCount %d", i, tms.VertexCount)
		}
		if len(tms.Indices) > 0 {
			if len(tms.Indices) != 3*len(tms.Triangles) {
				return fmt.Errorf("physics3d: triMeshes[%d].indices length %d does not match 3*len(triangles) (%d)", i, len(tms.Indices), 3*len(tms.Triangles))
			}
			for j, vIdx := range tms.Indices {
				if uint64(vIdx) >= uint64(tms.VertexCount) {
					return fmt.Errorf("physics3d: triMeshes[%d].indices[%d] (%d) out of range for vertexCount %d", i, j, vIdx, tms.VertexCount)
				}
			}
		}
	}
	for i, hfs := range snap.Heightfields {
		if hfs.Diagonal > HeightfieldDiagonalMain {
			return fmt.Errorf("physics3d: heightfields[%d] has invalid diagonal %d", i, hfs.Diagonal)
		}
		for j, idx := range hfs.MaterialIndices {
			if idx < -1 || idx >= len(snap.Materials) {
				return fmt.Errorf("physics3d: heightfields[%d].materialIndices[%d] has out-of-range materialIndex %d (materials len %d)", i, j, idx, len(snap.Materials))
			}
		}
	}
	if err := validateStaticContactRefs(snap); err != nil {
		return err
	}
	for i, js := range snap.Joints {
		if err := validateJointSnapshot(fmt.Sprintf("joints[%d]", i), js); err != nil {
			return err
		}
	}
	for i, ev := range snap.JointBreakEvents {
		if ev.Joint != nil {
			if err := validateJointSnapshot(fmt.Sprintf("jointBreakEvents[%d]", i), *ev.Joint); err != nil {
				return err
			}
		}
	}

	// Reuse existing *Body pointers by ID so external handles and UserData stay valid.
	existingByID := make(map[int]*Body, len(w.bodies))
	for _, b := range w.bodies {
		if b != nil {
			existingByID[b.ID] = b
		}
	}

	// Resolve shared material slots: keep an unclaimed existing *PhysicsMaterial
	// pointer when a matching body still points to it with identical values, and
	// allocate one shared *PhysicsMaterial per remaining slot so shared materials
	// stay shared (including into a fresh World) without mutating caller-owned
	// materials whose values diverged.
	resolvedMaterials := make([]*PhysicsMaterial, len(snap.Materials))
	claimedMaterials := make(map[*PhysicsMaterial]bool, len(snap.Materials))
	for _, bs := range snap.Bodies {
		if bs.MaterialIndex == nil {
			continue
		}
		idx := *bs.MaterialIndex
		if resolvedMaterials[idx] != nil {
			continue
		}
		existing := existingByID[bs.ID]
		if existing != nil && existing.Material != nil && !claimedMaterials[existing.Material] && *existing.Material == snap.Materials[idx] {
			resolvedMaterials[idx] = existing.Material
			claimedMaterials[existing.Material] = true
		}
	}
	for _, bs := range snap.Bodies {
		existing := existingByID[bs.ID]
		if existing == nil {
			continue
		}
		for j, idx := range bs.ChildMaterialIndices {
			if idx < 0 || resolvedMaterials[idx] != nil {
				continue
			}
			if em := existing.ChildMaterial(j); em != nil && !claimedMaterials[em] && *em == snap.Materials[idx] {
				resolvedMaterials[idx] = em
				claimedMaterials[em] = true
			}
		}
	}
	existingTriByID := make(map[int]*TriMeshCollider, len(w.triMeshes))
	for _, tm := range w.triMeshes {
		if tm != nil {
			existingTriByID[tm.ID] = tm
		}
	}
	existingHFByID := make(map[int]*HeightfieldCollider, len(w.heightfields))
	for _, hf := range w.heightfields {
		if hf != nil {
			existingHFByID[hf.ID] = hf
		}
	}
	for _, tms := range snap.TriMeshes {
		existing := existingTriByID[tms.ID]
		if existing == nil {
			continue
		}
		for j, idx := range tms.MaterialIndices {
			if idx < 0 || resolvedMaterials[idx] != nil || j >= len(existing.Materials) {
				continue
			}
			if em := existing.Materials[j]; em != nil && !claimedMaterials[em] && *em == snap.Materials[idx] {
				resolvedMaterials[idx] = em
				claimedMaterials[em] = true
			}
		}
	}
	for _, hfs := range snap.Heightfields {
		existing := existingHFByID[hfs.ID]
		if existing == nil {
			continue
		}
		for j, idx := range hfs.MaterialIndices {
			if idx < 0 || resolvedMaterials[idx] != nil || j >= len(existing.Materials) {
				continue
			}
			if em := existing.Materials[j]; em != nil && !claimedMaterials[em] && *em == snap.Materials[idx] {
				resolvedMaterials[idx] = em
				claimedMaterials[em] = true
			}
		}
	}
	for i := range resolvedMaterials {
		if resolvedMaterials[i] == nil {
			m := snap.Materials[i]
			resolvedMaterials[i] = &m
		}
	}

	restoredBodies := make([]*Body, len(snap.Bodies))
	bodyByID := make(map[int]*Body, len(snap.Bodies))
	for i, bs := range snap.Bodies {
		existing := existingByID[bs.ID]
		dst := existing
		if dst == nil {
			dst = new(Body)
		} else {
			delete(existingByID, bs.ID)
		}
		var mat *PhysicsMaterial
		if bs.MaterialIndex != nil {
			mat = resolvedMaterials[*bs.MaterialIndex]
		} else if bs.Material != nil {
			if existing != nil && existing.Material != nil && !claimedMaterials[existing.Material] && *existing.Material == *bs.Material {
				mat = existing.Material
			} else {
				m := *bs.Material
				mat = &m
			}
		}
		applyBody3DSnapshot(dst, bs, mat, snap.Version)
		for j, idx := range bs.ChildMaterialIndices {
			if idx >= 0 {
				dst.Shape.Children[j].Material = resolvedMaterials[idx]
			}
		}
		restoredBodies[i] = dst
		bodyByID[dst.ID] = dst
	}

	lookupBody := func(id int) *Body {
		if id == 0 {
			return nil
		}
		return bodyByID[id]
	}

	restoredCache := make(map[contactKey]cachedManifold, len(snap.WarmStartCache))
	for _, c := range snap.WarmStartCache {
		cm := cachedManifold{normal: c.Normal}
		if len(c.Points) > 0 {
			n := min(len(c.Points), maxManifoldPoints)
			cm.count = n
			for p := 0; p < n; p++ {
				cp := c.Points[p]
				cm.points[p] = cachedPoint{
					localA:         cp.LocalA,
					localB:         cp.LocalB,
					featureID:      cp.FeatureID,
					normalImpulse:  cp.NormalImpulse,
					tangentImpulse: cp.TangentImpulse,
				}
			}
		} else {
			cm.count = 1
			cm.points[0] = cachedPoint{
				normalImpulse:  c.NormalImpulse,
				tangentImpulse: c.TangentImpulse,
			}
		}
		restoredCache[contactKey{a: c.BodyAID, b: c.BodyBID, childA: c.ChildA, childB: c.ChildB}] = cm
	}

	var restoredBreakEvents []JointBreakEvent
	if len(snap.JointBreakEvents) > 0 {
		restoredBreakEvents = make([]JointBreakEvent, len(snap.JointBreakEvents))
		for i, ev := range snap.JointBreakEvents {
			var j Joint3D
			if ev.Joint != nil {
				var err error
				j, err = restoreJoint3D(*ev.Joint, nil, lookupBody)
				if err != nil {
					return err
				}
			}
			restoredBreakEvents[i] = JointBreakEvent{
				Joint:  j,
				BodyA:  lookupBody(ev.BodyAID),
				BodyB:  lookupBody(ev.BodyBID),
				Force:  ev.Force,
				Torque: ev.Torque,
			}
		}
	}

	var restoredIgnoredStatic map[pairKey]struct{}
	if len(snap.IgnoredStaticPairs) > 0 {
		restoredIgnoredStatic = make(map[pairKey]struct{}, len(snap.IgnoredStaticPairs))
		for _, p := range snap.IgnoredStaticPairs {
			restoredIgnoredStatic[pairKey{a: p.A, b: p.B}] = struct{}{}
		}
	}

	var restoredIgnored map[pairKey]struct{}
	if len(snap.IgnoredPairs) > 0 {
		restoredIgnored = make(map[pairKey]struct{}, len(snap.IgnoredPairs))
		for _, p := range snap.IgnoredPairs {
			restoredIgnored[pairKey{a: p.A, b: p.B}] = struct{}{}
		}
	}

	var restoredJoints []Joint3D
	if len(snap.Joints) > 0 {
		restoredJoints = make([]Joint3D, len(snap.Joints))
		for i, js := range snap.Joints {
			var existing Joint3D
			if i < len(w.joints) {
				existing = w.joints[i]
			}
			j, err := restoreJoint3D(js, existing, lookupBody)
			if err != nil {
				return err
			}
			restoredJoints[i] = j
		}
	}

	restoreMaterialTable := func(indices []int) []*PhysicsMaterial {
		if len(indices) == 0 {
			return nil
		}
		mats := make([]*PhysicsMaterial, len(indices))
		for j, idx := range indices {
			if idx >= 0 {
				mats[j] = resolvedMaterials[idx]
			}
		}
		return mats
	}

	var restoredTriMeshes []*TriMeshCollider
	keptTriMeshes := make(map[*TriMeshCollider]bool, len(snap.TriMeshes))
	if len(snap.TriMeshes) > 0 {
		restoredTriMeshes = make([]*TriMeshCollider, len(snap.TriMeshes))
		for i, tms := range snap.TriMeshes {
			var restoredTriIndices [][3]uint32
			if len(tms.Indices) > 0 {
				restoredTriIndices = make([][3]uint32, len(tms.Triangles))
				for k := range restoredTriIndices {
					restoredTriIndices[k] = [3]uint32{tms.Indices[3*k], tms.Indices[3*k+1], tms.Indices[3*k+2]}
				}
			}
			var tm *TriMeshCollider
			if existing, ok := existingTriByID[tms.ID]; ok {
				delete(existingTriByID, tms.ID)
				tm = existing
				sameTris := slices.Equal(tm.Triangles, tms.Triangles)
				if !sameTris {
					sameCount := len(tm.Triangles) == len(tms.Triangles)
					copied := make([]Triangle, len(tms.Triangles))
					copy(copied, tms.Triangles)
					tm.Triangles = copied
					if len(copied) == 0 {
						tm.nodes = nil
						tm.triOrder = nil
						tm.Bounds = Box{}
					} else if sameCount && len(tm.nodes) > 0 && len(tm.triOrder) == len(copied) {
						tm.refitNodes()
					} else {
						tm.rebuildBVH()
					}
				} else if len(tm.Triangles) > 0 && !tm.hasValidBVH() {
					tm.rebuildBVH()
				}
				if !(snap.Version < 7 && sameTris && tms.VertexCount == 0 && len(tms.Indices) == 0) {
					tm.vertexCount = tms.VertexCount
					tm.triIndices = restoredTriIndices
				}
			} else {
				tm = newTriMeshFromTriangles(tms.Triangles)
				tm.ID = tms.ID
				tm.vertexCount = tms.VertexCount
				tm.triIndices = restoredTriIndices
			}
			tm.Tag = tms.Tag
			tm.Layer = tms.Layer
			tm.Mask = tms.Mask
			tm.Friction = tms.Friction
			tm.Restitution = tms.Restitution
			tm.StaticFriction = tms.StaticFriction
			tm.FrictionCombine = tms.FrictionCombine
			tm.RestitutionCombine = tms.RestitutionCombine
			tm.SurfaceVel = tms.SurfaceVel
			tm.SurfaceAngularVel = tms.SurfaceAngularVel
			tm.Materials = restoreMaterialTable(tms.MaterialIndices)
			if len(tms.TriangleMaterials) > 0 {
				tm.TriangleMaterials = make([]uint16, len(tms.TriangleMaterials))
				copy(tm.TriangleMaterials, tms.TriangleMaterials)
			} else {
				tm.TriangleMaterials = nil
			}
			tm.attachWorld(w)
			keptTriMeshes[tm] = true
			restoredTriMeshes[i] = tm
		}
	}
	for _, tm := range w.triMeshes {
		if tm != nil && !keptTriMeshes[tm] {
			tm.detachWorld(w)
		}
	}

	var restoredHFs []*HeightfieldCollider
	keptHFs := make(map[*HeightfieldCollider]bool, len(snap.Heightfields))
	if len(snap.Heightfields) > 0 {
		restoredHFs = make([]*HeightfieldCollider, len(snap.Heightfields))
		for i, hfs := range snap.Heightfields {
			var hf *HeightfieldCollider
			if existing, ok := existingHFByID[hfs.ID]; ok {
				delete(existingHFByID, hfs.ID)
				if existing.Cols == hfs.Cols &&
					existing.Rows == hfs.Rows &&
					existing.CellSize == hfs.CellSize &&
					existing.Origin == hfs.Origin &&
					slices.Equal(existing.Heights, hfs.Heights) {
					hf = existing
				} else {
					savedWorlds := existing.worlds
					rebuilt := NewHeightfieldCollider(hfs.Cols, hfs.Rows, hfs.CellSize, hfs.Origin, hfs.Heights)
					*existing = *rebuilt
					existing.ID = hfs.ID
					existing.worlds = savedWorlds
					hf = existing
				}
			} else {
				hf = NewHeightfieldCollider(hfs.Cols, hfs.Rows, hfs.CellSize, hfs.Origin, hfs.Heights)
				hf.ID = hfs.ID
			}
			hf.Tag = hfs.Tag
			hf.Layer = hfs.Layer
			hf.Mask = hfs.Mask
			hf.Friction = hfs.Friction
			hf.Restitution = hfs.Restitution
			hf.StaticFriction = hfs.StaticFriction
			hf.FrictionCombine = hfs.FrictionCombine
			hf.RestitutionCombine = hfs.RestitutionCombine
			hf.Diagonal = hfs.Diagonal
			if len(hfs.Holes) > 0 {
				hf.Holes = make([]byte, len(hfs.Holes))
				copy(hf.Holes, hfs.Holes)
			} else {
				hf.Holes = nil
			}
			hf.Materials = restoreMaterialTable(hfs.MaterialIndices)
			if len(hfs.CellMaterials) > 0 {
				hf.CellMaterials = make([]uint16, len(hfs.CellMaterials))
				copy(hf.CellMaterials, hfs.CellMaterials)
			} else {
				hf.CellMaterials = nil
			}
			hf.attachWorld(w)
			keptHFs[hf] = true
			restoredHFs[i] = hf
		}
	}
	for _, hf := range w.heightfields {
		if hf != nil && !keptHFs[hf] {
			hf.detachWorld(w)
		}
	}

	existingVoxelByID := make(map[int]*VoxelCollider, len(w.voxels))
	for _, vc := range w.voxels {
		if vc != nil {
			existingVoxelByID[vc.ID] = vc
		}
	}
	var restoredVoxels []*VoxelCollider
	keptVoxels := make(map[*VoxelCollider]bool, len(snap.Voxels))
	if len(snap.Voxels) > 0 {
		restoredVoxels = make([]*VoxelCollider, 0, len(snap.Voxels))
		for _, vcs := range snap.Voxels {
			vc := existingVoxelByID[vcs.ID]
			if vc == nil {
				vc = &VoxelCollider{}
			} else {
				delete(existingVoxelByID, vcs.ID)
			}
			vc.ID = vcs.ID
			vc.Tag = vcs.Tag
			vc.Layer = vcs.Layer
			vc.Mask = vcs.Mask
			vc.Friction = vcs.Friction
			vc.Restitution = vcs.Restitution
			vc.StaticFriction = vcs.StaticFriction
			vc.FrictionCombine = vcs.FrictionCombine
			vc.RestitutionCombine = vcs.RestitutionCombine
			vc.Origin = vcs.Origin
			vc.attachWorld(w)
			keptVoxels[vc] = true
			restoredVoxels = append(restoredVoxels, vc)
		}
	}
	for _, vc := range w.voxels {
		if vc != nil && !keptVoxels[vc] {
			vc.detachWorld(w)
		}
	}

	// Active contacts and events resolve their static colliders among the restored ones.
	lookupTriMesh := func(id int) *TriMeshCollider {
		if id == 0 {
			return nil
		}
		for _, tm := range restoredTriMeshes {
			if tm.ID == id {
				return tm
			}
		}
		return nil
	}
	lookupHeightfield := func(id int) *HeightfieldCollider {
		if id == 0 {
			return nil
		}
		for _, hf := range restoredHFs {
			if hf.ID == id {
				return hf
			}
		}
		return nil
	}
	lookupVoxel := func(id int) *VoxelCollider {
		if id == 0 {
			return nil
		}
		for _, vc := range restoredVoxels {
			if vc.ID == id {
				return vc
			}
		}
		return nil
	}

	restoredActive := make(map[contactKey]activeContactRecord, len(snap.ActiveContacts))
	for _, ac := range snap.ActiveContacts {
		rec := activeContactRecord{
			a:              lookupBody(ac.BodyAID),
			b:              lookupBody(ac.BodyBID),
			childA:         ac.ChildIndexA,
			childB:         ac.ChildIndexB,
			point:          ac.Point,
			normal:         ac.Normal,
			depth:          ac.Depth,
			normalImpulse:  ac.NormalImpulse,
			tangentImpulse: ac.TangentImpulse,
			isTrigger:      ac.IsTrigger,
			feature:        ac.Feature,
		}
		if tm := lookupTriMesh(ac.TriMeshID); tm != nil {
			rec.collider = tm
		} else if hf := lookupHeightfield(ac.HeightfieldID); hf != nil {
			rec.collider = hf
		} else if vc := lookupVoxel(ac.VoxelID); vc != nil {
			rec.collider = vc
		}
		restoredActive[contactKey{a: ac.KeyA, b: ac.KeyB, childA: ac.KeyChildA, childB: ac.KeyChildB, bKind: rec.colliderKind()}] = rec
	}

	var restoredContactEvents []ContactEvent
	if len(snap.ContactEvents) > 0 {
		restoredContactEvents = make([]ContactEvent, len(snap.ContactEvents))
		for i, ev := range snap.ContactEvents {
			restoredContactEvents[i] = ContactEvent{
				Kind:           ev.Kind,
				BodyA:          lookupBody(ev.BodyAID),
				BodyB:          lookupBody(ev.BodyBID),
				ChildIndexA:    ev.ChildIndexA,
				ChildIndexB:    ev.ChildIndexB,
				Point:          ev.Point,
				Normal:         ev.Normal,
				Depth:          ev.Depth,
				NormalImpulse:  ev.NormalImpulse,
				TangentImpulse: ev.TangentImpulse,
				IsTrigger:      ev.IsTrigger,
				TriMesh:        lookupTriMesh(ev.TriMeshID),
				Heightfield:    lookupHeightfield(ev.HeightfieldID),
				Voxel:          lookupVoxel(ev.VoxelID),
				Feature:        ev.Feature,
			}
		}
	}

	w.Gravity = snap.Gravity
	w.SolverIterations = snap.SolverIterations
	w.Substeps = snap.Substeps
	if w.Substeps <= 0 {
		w.Substeps = DefaultSubsteps
	}
	w.EnablePositionCleanup = snap.EnablePositionCleanup
	w.DisableSleep = snap.DisableSleep
	w.SleepLinearThreshold = snap.SleepLinearThreshold
	w.SleepAngularThreshold = snap.SleepAngularThreshold
	w.TimeToSleep = snap.TimeToSleep
	w.nextID = snap.NextID
	w.nextColliderID = snap.NextColliderID
	w.bodies = restoredBodies
	w.cache = restoredCache
	w.activeContacts = restoredActive
	if w.nextActiveContacts != nil {
		clear(w.nextActiveContacts)
	}
	w.contactEvents = restoredContactEvents
	w.jointBreakEvents = restoredBreakEvents
	w.ignoredPairs = restoredIgnored
	w.ignoredStatic = restoredIgnoredStatic
	w.joints = restoredJoints
	w.triMeshes = restoredTriMeshes
	w.heightfields = restoredHFs
	w.voxels = restoredVoxels
	w.allSleepingStable = false
	w.residualTracked = false
	clear(w.residualDirty)
	w.residualDirty = w.residualDirty[:0]
	w.lastReconcileAllStay = false
	w.bp.rebuild(w)
	return nil
}

// Checksum returns a deterministic 64-bit FNV-1a hash of w's complete state, including private solver caches, sleep timers, previous poses, active contacts, joints, and colliders. The contact impulses reported on ContactEvent and ActiveContacts are excluded: they are outputs of a Step that never feed back into the simulation.
func (w *World) Checksum() uint64 {
	h := detmath.NewHasher()
	h.WriteString("physics3d.World.v1")
	if w == nil {
		return h.Sum64()
	}
	hashVec3(&h, w.Gravity)
	h.WriteInt(w.SolverIterations)
	h.WriteInt(w.Substeps)
	h.WriteBool(w.EnablePositionCleanup)
	h.WriteBool(w.DisableSleep)
	h.WriteFloat32(w.SleepLinearThreshold)
	h.WriteFloat32(w.SleepAngularThreshold)
	h.WriteFloat32(w.TimeToSleep)
	h.WriteInt(w.nextID)
	h.WriteInt(w.nextColliderID)

	h.WriteInt(len(w.bodies))
	for _, b := range w.bodies {
		if b == nil {
			h.WriteBool(false)
			continue
		}
		h.WriteBool(true)
		hashBody3D(&h, b)
	}

	if len(w.cache) > 0 {
		keys := make([]contactKey, 0, len(w.cache))
		for k := range w.cache {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, compareContactKeys)
		h.WriteInt(len(keys))
		for _, k := range keys {
			c := w.cache[k]
			h.WriteInt(k.a)
			h.WriteInt(k.b)
			if k.childA >= 0 || k.childB >= 0 {
				h.WriteInt(k.childA)
				h.WriteInt(k.childB)
			}
			hashVec3(&h, c.normal)
			h.WriteInt(c.count)
			for p := 0; p < c.count; p++ {
				cp := c.points[p]
				hashVec3(&h, cp.localA)
				hashVec3(&h, cp.localB)
				h.WriteUint32(cp.featureID)
				h.WriteFloat32(cp.normalImpulse)
				hashVec3(&h, cp.tangentImpulse)
			}
		}
	} else {
		h.WriteInt(0)
	}

	if len(w.activeContacts) > 0 {
		keys := make([]contactKey, 0, len(w.activeContacts))
		for k := range w.activeContacts {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, compareContactKeys)
		h.WriteInt(len(keys))
		for _, k := range keys {
			rec := w.activeContacts[k]
			h.WriteInt(k.a)
			h.WriteInt(k.b)
			if k.childA >= 0 || k.childB >= 0 {
				h.WriteInt(k.childA)
				h.WriteInt(k.childB)
			}
			h.WriteInt(bodyIDOrZero(rec.a))
			h.WriteInt(bodyIDOrZero(rec.b))
			if rec.childA >= 0 || rec.childB >= 0 {
				h.WriteInt(rec.childA)
				h.WriteInt(rec.childB)
			}
			hashVec3(&h, rec.point)
			hashVec3(&h, rec.normal)
			h.WriteFloat32(rec.depth)
			h.WriteBool(rec.isTrigger)
			if k.bKind != staticNone {
				hashStaticContact(&h, int(k.bKind), rec.feature)
			}
		}
	} else {
		h.WriteInt(0)
	}

	h.WriteInt(len(w.contactEvents))
	for _, ev := range w.contactEvents {
		h.WriteInt(int(ev.Kind))
		h.WriteInt(bodyIDOrZero(ev.BodyA))
		h.WriteInt(bodyIDOrZero(ev.BodyB))
		if ev.ChildIndexA >= 0 || ev.ChildIndexB >= 0 {
			h.WriteInt(ev.ChildIndexA)
			h.WriteInt(ev.ChildIndexB)
		}
		hashVec3(&h, ev.Point)
		hashVec3(&h, ev.Normal)
		h.WriteFloat32(ev.Depth)
		h.WriteBool(ev.IsTrigger)
		if k, ok := eventContactKey(&ev); ok && k.bKind != staticNone {
			h.WriteInt(k.b)
			hashStaticContact(&h, int(k.bKind), ev.Feature)
		}
	}

	h.WriteInt(len(w.jointBreakEvents))
	for _, ev := range w.jointBreakEvents {
		h.WriteInt(bodyIDOrZero(ev.BodyA))
		h.WriteInt(bodyIDOrZero(ev.BodyB))
		hashVec3(&h, ev.Force)
		hashVec3(&h, ev.Torque)
		if js, ok := snapshotJoint3D(ev.Joint); ok {
			h.WriteBool(true)
			hashJointSnapshot(&h, &js)
		} else {
			h.WriteBool(false)
		}
	}

	if len(w.ignoredPairs) > 0 {
		keys := make([]pairKey, 0, len(w.ignoredPairs))
		for k := range w.ignoredPairs {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, comparePairKeys)
		h.WriteInt(len(keys))
		for _, k := range keys {
			h.WriteInt(k.a)
			h.WriteInt(k.b)
		}
	} else {
		h.WriteInt(0)
	}

	h.WriteInt(len(w.joints))
	for _, j := range w.joints {
		if js, ok := snapshotJoint3D(j); ok {
			h.WriteBool(true)
			hashJointSnapshot(&h, &js)
		} else {
			h.WriteBool(false)
		}
	}

	h.WriteInt(len(w.triMeshes))
	for _, tm := range w.triMeshes {
		if tm == nil {
			h.WriteBool(false)
			continue
		}
		h.WriteBool(true)
		h.WriteInt(tm.ID)
		h.WriteString(tm.Tag)
		h.WriteUint32(uint32(tm.Layer))
		h.WriteUint32(uint32(tm.Mask))
		h.WriteFloat32(tm.Friction)
		h.WriteFloat32(tm.Restitution)
		hashSurfaceExtras(&h, tm.StaticFriction, tm.FrictionCombine, tm.RestitutionCombine)
		h.WriteInt(len(tm.Triangles))
		for _, tri := range tm.Triangles {
			hashVec3(&h, tri.A)
			hashVec3(&h, tri.B)
			hashVec3(&h, tri.C)
		}
		if len(tm.Materials) > 0 || len(tm.TriangleMaterials) > 0 {
			h.WriteUint8(1)
			hashMaterialTable(&h, tm.Materials)
			h.WriteInt(len(tm.TriangleMaterials))
			for _, idx := range tm.TriangleMaterials {
				h.WriteInt(int(idx))
			}
		}
		if tm.SurfaceVel != (Vec3{}) || tm.SurfaceAngularVel != (Vec3{}) {
			h.WriteUint8(2)
			hashVec3(&h, tm.SurfaceVel)
			hashVec3(&h, tm.SurfaceAngularVel)
		}
	}

	h.WriteInt(len(w.heightfields))
	for _, hf := range w.heightfields {
		if hf == nil {
			h.WriteBool(false)
			continue
		}
		h.WriteBool(true)
		h.WriteInt(hf.ID)
		h.WriteString(hf.Tag)
		h.WriteUint32(uint32(hf.Layer))
		h.WriteUint32(uint32(hf.Mask))
		h.WriteFloat32(hf.Friction)
		h.WriteFloat32(hf.Restitution)
		hashSurfaceExtras(&h, hf.StaticFriction, hf.FrictionCombine, hf.RestitutionCombine)
		h.WriteInt(hf.Cols)
		h.WriteInt(hf.Rows)
		h.WriteFloat32(hf.CellSize)
		hashVec3(&h, hf.Origin)
		h.WriteInt(len(hf.Heights))
		for _, v := range hf.Heights {
			h.WriteFloat32(v)
		}
		if len(hf.Materials) > 0 || len(hf.CellMaterials) > 0 {
			h.WriteUint8(1)
			hashMaterialTable(&h, hf.Materials)
			h.WriteInt(len(hf.CellMaterials))
			for _, idx := range hf.CellMaterials {
				h.WriteInt(int(idx))
			}
		}
		if hf.Diagonal != 0 || hf.HasHoles() {
			h.WriteUint8(2)
			h.WriteUint8(uint8(hf.Diagonal))
			if hf.HasHoles() {
				cellCount := (hf.Cols - 1) * (hf.Rows - 1)
				byteLen := (cellCount + 7) >> 3
				h.WriteInt(byteLen)
				for i := range byteLen {
					var b byte
					if i < len(hf.Holes) {
						b = hf.Holes[i]
					}
					if i == byteLen-1 && cellCount&7 != 0 {
						b &= (1 << uint(cellCount&7)) - 1
					}
					h.WriteUint8(b)
				}
			} else {
				h.WriteInt(0)
			}
		}
	}

	h.WriteInt(len(w.voxels))
	for _, vc := range w.voxels {
		if vc == nil {
			h.WriteBool(false)
			continue
		}
		h.WriteBool(true)
		h.WriteInt(vc.ID)
		h.WriteString(vc.Tag)
		h.WriteUint32(uint32(vc.Layer))
		h.WriteUint32(uint32(vc.Mask))
		h.WriteFloat32(vc.Friction)
		h.WriteFloat32(vc.Restitution)
		hashVec3(&h, vc.Origin)
		hashSurfaceExtras(&h, vc.StaticFriction, vc.FrictionCombine, vc.RestitutionCombine)
	}

	// Written only when present, so worlds that never ignore a static collider keep the checksums of earlier versions.
	if keys := sortedPairKeys(w.ignoredStatic); len(keys) > 0 {
		h.WriteUint8(1)
		h.WriteInt(len(keys))
		for _, k := range keys {
			h.WriteInt(k.a)
			h.WriteInt(k.b)
		}
	}

	return h.Sum64()
}

// hashSurfaceExtras hashes the static friction and combine modes added in snapshot version 12 only when one is set, so surfaces without them keep the checksums of earlier versions.
func hashSurfaceExtras(h *detmath.Hasher, staticFriction float32, frictionCombine, restitutionCombine CombineMode) {
	if staticFriction == 0 && frictionCombine == CombineDefault && restitutionCombine == CombineDefault {
		return
	}
	h.WriteUint8(3)
	h.WriteFloat32(staticFriction)
	h.WriteUint8(uint8(frictionCombine))
	h.WriteUint8(uint8(restitutionCombine))
}

func sortedPairKeys(m map[pairKey]struct{}) []pairKey {
	if len(m) == 0 {
		return nil
	}
	keys := make([]pairKey, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, comparePairKeys)
	return keys
}

func hashVec3(h *detmath.Hasher, v Vec3) {
	h.WriteFloat32(v.X)
	h.WriteFloat32(v.Y)
	h.WriteFloat32(v.Z)
}

func hashMaterialTable(h *detmath.Hasher, mats []*PhysicsMaterial) {
	h.WriteInt(len(mats))
	for _, m := range mats {
		if m == nil {
			h.WriteBool(false)
			continue
		}
		h.WriteBool(true)
		h.WriteFloat32(m.Friction)
		h.WriteFloat32(m.Restitution)
		h.WriteFloat32(m.LinearDamping)
		h.WriteFloat32(m.AngularDamping)
		hashSurfaceExtras(h, m.StaticFriction, m.FrictionCombine, m.RestitutionCombine)
	}
}

// validateStaticContactRefs reports an error when an active contact or contact event in snap names more than one static collider, or one that snap does not contain, so Restore never mistakes it for a body pair.
func validateStaticContactRefs(snap WorldSnapshot) error {
	triMeshes := make(map[int]bool, len(snap.TriMeshes))
	for _, tms := range snap.TriMeshes {
		triMeshes[tms.ID] = true
	}
	heightfields := make(map[int]bool, len(snap.Heightfields))
	for _, hfs := range snap.Heightfields {
		heightfields[hfs.ID] = true
	}
	voxels := make(map[int]bool, len(snap.Voxels))
	for _, vcs := range snap.Voxels {
		voxels[vcs.ID] = true
	}
	check := func(where string, triMeshID, heightfieldID, voxelID int) error {
		named := 0
		for _, ref := range []struct {
			id    int
			known map[int]bool
			kind  string
		}{{triMeshID, triMeshes, "triMeshID"}, {heightfieldID, heightfields, "heightfieldID"}, {voxelID, voxels, "voxelID"}} {
			if ref.id == 0 {
				continue
			}
			named++
			if !ref.known[ref.id] {
				return fmt.Errorf("physics3d: %s has %s %d with no matching collider", where, ref.kind, ref.id)
			}
		}
		if named > 1 {
			return fmt.Errorf("physics3d: %s names %d static colliders, want at most 1", where, named)
		}
		return nil
	}
	for i, ac := range snap.ActiveContacts {
		if err := check(fmt.Sprintf("activeContacts[%d]", i), ac.TriMeshID, ac.HeightfieldID, ac.VoxelID); err != nil {
			return err
		}
	}
	for i, ev := range snap.ContactEvents {
		if err := check(fmt.Sprintf("contactEvents[%d]", i), ev.TriMeshID, ev.HeightfieldID, ev.VoxelID); err != nil {
			return err
		}
	}
	return nil
}

// hashStaticContact hashes the static collider kind and touched feature of a contact with a static collider; body pairs skip it so their checksums match snapshots from before static contacts were tracked.
func hashStaticContact(h *detmath.Hasher, kind int, f StaticFeature) {
	h.WriteInt(kind)
	h.WriteInt(f.Triangle)
	h.WriteInt(f.X)
	h.WriteInt(f.Y)
	h.WriteInt(f.Z)
}

func hashQuat(h *detmath.Hasher, q Quat) {
	h.WriteFloat32(q.X)
	h.WriteFloat32(q.Y)
	h.WriteFloat32(q.Z)
	h.WriteFloat32(q.W)
}

func hashShape3D(h *detmath.Hasher, s Shape) {
	h.WriteInt(int(s.Kind))
	switch s.Kind {
	case ShapeBox:
		hashVec3(h, s.Box.Center)
		hashVec3(h, s.Box.HalfExtents)
		hashQuat(h, s.Rot)
	case ShapeSphere:
		hashVec3(h, s.Sphere.Center)
		h.WriteFloat32(s.Sphere.Radius)
	case ShapeCapsule:
		hashVec3(h, s.Capsule.A)
		hashVec3(h, s.Capsule.B)
		h.WriteFloat32(s.Capsule.Radius)
	case ShapeConvexHull:
		hashVec3(h, s.Hull.Center)
		hashQuat(h, s.Rot)
		g := s.Hull.geom
		if g == nil {
			h.WriteInt(0)
			return
		}
		h.WriteInt(len(g.v))
		for _, v := range g.v {
			h.WriteFloat64(v.x)
			h.WriteFloat64(v.y)
			h.WriteFloat64(v.z)
		}
		h.WriteInt(len(g.faces))
		for _, f := range g.faces {
			h.WriteInt(len(f.idx))
			for _, ix := range f.idx {
				h.WriteInt(ix)
			}
			h.WriteFloat64(f.d)
		}
	case ShapeCylinder:
		hashVec3(h, s.Cylinder.A)
		hashVec3(h, s.Cylinder.B)
		h.WriteFloat32(s.Cylinder.Radius)
	case ShapeTaperedCapsule:
		hashVec3(h, s.TaperedCapsule.A)
		hashVec3(h, s.TaperedCapsule.B)
		h.WriteFloat32(s.TaperedCapsule.RadiusA)
		h.WriteFloat32(s.TaperedCapsule.RadiusB)
	case ShapeTaperedCylinder:
		hashVec3(h, s.TaperedCylinder.A)
		hashVec3(h, s.TaperedCylinder.B)
		h.WriteFloat32(s.TaperedCylinder.RadiusA)
		h.WriteFloat32(s.TaperedCylinder.RadiusB)
	case ShapeTriMesh:
		hashVec3(h, s.TriMesh.Center)
		hashQuat(h, s.Rot)
		g := s.TriMesh.geom
		if g == nil {
			h.WriteInt(0)
			return
		}
		h.WriteInt(len(g.vertices))
		for _, v := range g.vertices {
			hashVec3(h, v)
		}
		h.WriteInt(len(g.indices))
		for _, ix := range g.indices {
			h.WriteUint32(ix)
		}
	case ShapeCompound:
		h.WriteInt(len(s.Children))
		for _, c := range s.Children {
			hashShape3D(h, c.Shape)
			hashVec3(h, c.Offset)
			hashQuat(h, c.Rot)
			h.WriteFloat32(c.Mass)
			h.WriteFloat32(c.Density)
			h.WriteBool(c.Trigger)
			if c.Material != nil {
				// Hashed only when set so worlds without child materials keep their checksums.
				h.WriteUint8(1)
				h.WriteFloat32(c.Material.Friction)
				h.WriteFloat32(c.Material.Restitution)
			}
			h.WriteUint32(uint32(c.Layer))
			h.WriteUint32(uint32(c.Mask))
		}
	}
}

func hashArea3D(h *detmath.Hasher, a AreaSettings) {
	h.WriteInt(a.Priority)
	h.WriteUint8(uint8(a.GravityMode))
	hashVec3(h, a.Gravity)
	h.WriteBool(a.PointGravity)
	hashVec3(h, a.GravityPoint)
	h.WriteFloat32(a.GravityStrength)
	h.WriteUint8(uint8(a.GravityFalloff))
	h.WriteFloat32(a.GravityUnitDistance)
	h.WriteUint8(uint8(a.LinearDampingMode))
	h.WriteFloat32(a.LinearDamping)
	h.WriteUint8(uint8(a.AngularDampingMode))
	h.WriteFloat32(a.AngularDamping)
	h.WriteFloat32(a.FluidDensity)
	h.WriteFloat32(a.FluidLinearDrag)
	h.WriteFloat32(a.FluidAngularDrag)
	hashVec3(h, a.FluidVelocity)
}

func hashBody3D(h *detmath.Hasher, b *Body) {
	h.WriteInt(b.ID)
	h.WriteString(b.Tag)
	hashShape3D(h, b.Shape)
	hashVec3(h, b.Pos)
	hashVec3(h, b.Vel)
	hashQuat(h, b.Rot)
	hashVec3(h, b.AngVel)
	h.WriteFloat32(b.Mass)
	h.WriteFloat32(b.InvMass)
	h.WriteFloat32(b.InvInertia)
	h.WriteBool(b.LockRotation)
	h.WriteFloat32(b.Restitution)
	h.WriteFloat32(b.Friction)
	h.WriteFloat32(b.LinearDamping)
	h.WriteFloat32(b.AngularDamping)
	if b.Material != nil {
		h.WriteBool(true)
		h.WriteFloat32(b.Material.Friction)
		h.WriteFloat32(b.Material.Restitution)
		h.WriteFloat32(b.Material.LinearDamping)
		h.WriteFloat32(b.Material.AngularDamping)
		hashSurfaceExtras(h, b.Material.StaticFriction, b.Material.FrictionCombine, b.Material.RestitutionCombine)
	}
	hashSurfaceExtras(h, b.StaticFriction, b.FrictionCombine, b.RestitutionCombine)
	h.WriteFloat32(b.GravityScale)
	h.WriteBool(b.gravityScaleSet)
	h.WriteBool(b.Static)
	h.WriteBool(b.Kinematic)
	h.WriteBool(b.Sleeping)
	h.WriteBool(b.AllowSleep)
	h.WriteBool(b.allowSleepSet)
	h.WriteUint32(uint32(b.Layer))
	h.WriteUint32(uint32(b.Mask))
	h.WriteBool(b.IsTrigger)
	hashArea3D(h, b.Area)
	h.WriteFloat32(b.sleepTimer)
	h.WriteFloat32(b.residualDepth)
	hashVec3(h, b.lastPos)
	hashQuat(h, b.lastRot)
	h.WriteBool(b.havePose)
	h.WriteBool(b.restingOnVoxel)
	if b.CenterOfMass != (Vec3{}) {
		h.WriteUint8(1)
		hashVec3(h, b.CenterOfMass)
	}
	if !b.InvInertiaTensor.IsZero() {
		h.WriteUint8(2)
		h.WriteFloat32(b.InvInertiaTensor.XX)
		h.WriteFloat32(b.InvInertiaTensor.YY)
		h.WriteFloat32(b.InvInertiaTensor.ZZ)
		h.WriteFloat32(b.InvInertiaTensor.XY)
		h.WriteFloat32(b.InvInertiaTensor.XZ)
		h.WriteFloat32(b.InvInertiaTensor.YZ)
	}
	if b.customCenterOfMass {
		h.WriteUint8(3)
	}
	if b.customInertia {
		h.WriteUint8(4)
	}
	if b.Bullet {
		h.WriteUint8(5)
	}
	if b.AllowedDOFs != 0 {
		h.WriteUint8(6)
		h.WriteUint8(uint8(b.AllowedDOFs))
	}
	if b.SurfaceVel != (Vec3{}) {
		h.WriteUint8(7)
		hashVec3(h, b.SurfaceVel)
	}
	if b.SurfaceAngularVel != (Vec3{}) {
		h.WriteUint8(8)
		hashVec3(h, b.SurfaceAngularVel)
	}
	if b.force != (Vec3{}) {
		h.WriteUint8(9)
		hashVec3(h, b.force)
	}
	if b.torque != (Vec3{}) {
		h.WriteUint8(10)
		hashVec3(h, b.torque)
	}
	if b.havePose && b.lastEffectiveDOFs != b.effectiveDOFLocks() {
		h.WriteUint8(11)
		h.WriteUint8(uint8(b.lastEffectiveDOFs))
	}
}

func hashAxisConfig(h *detmath.Hasher, c AxisConfig) {
	h.WriteInt(int(c.Mode))
	h.WriteFloat32(c.Min)
	h.WriteFloat32(c.Max)
	h.WriteInt(int(c.Drive))
	h.WriteFloat32(c.Stiffness)
	h.WriteFloat32(c.Damping)
	h.WriteFloat32(c.TargetPos)
	h.WriteFloat32(c.TargetVel)
	h.WriteFloat32(c.MaxForce)
	if c.LimitRestitution != 0 || c.LimitStiffness != 0 || c.LimitDamping != 0 {
		h.WriteUint8(1)
		h.WriteFloat32(c.LimitRestitution)
		h.WriteFloat32(c.LimitStiffness)
		h.WriteFloat32(c.LimitDamping)
	}
}

func hashAxisState(h *detmath.Hasher, s SixDOFAxisStateSnapshot) {
	h.WriteInt(s.LimitState)
	h.WriteFloat32(s.LimitImpulse)
	h.WriteFloat32(s.DriveImpulse)
	h.WriteFloat32(s.DriveGamma)
	h.WriteFloat32(s.DriveBias)
	h.WriteInt(s.DriveMode)
	h.WriteFloat32(s.DriveVel)
	if s.LimitGamma != 0 || s.LimitBias != 0 {
		h.WriteUint8(1)
		h.WriteFloat32(s.LimitGamma)
		h.WriteFloat32(s.LimitBias)
	}
}

func hashJointSnapshot(h *detmath.Hasher, js *JointSnapshot) {
	h.WriteString(js.Kind)
	h.WriteInt(js.BodyAID)
	h.WriteInt(js.BodyBID)
	hashVec3(h, js.LocalAnchorA)
	hashVec3(h, js.LocalAnchorB)
	h.WriteFloat32(js.BreakForce)
	h.WriteFloat32(js.BreakTorque)
	h.WriteBool(js.CollideConnected)
	hashVec3(h, js.Reaction.StepLinearImpulse)
	hashVec3(h, js.Reaction.StepAngularImpulse)
	hashVec3(h, js.Reaction.PeakLinearImpulse)
	hashVec3(h, js.Reaction.PeakAngularImpulse)
	h.WriteBool(js.Reaction.Batched)
	h.WriteFloat32(js.Reaction.LastDt)
	h.WriteBool(js.Reaction.Broken)
	switch js.Kind {
	case "distance":
		h.WriteFloat32(js.MinDistance)
		h.WriteFloat32(js.MaxDistance)
		h.WriteFloat32(js.Stiffness)
		h.WriteFloat32(js.Damping)
		h.WriteFloat32(js.AccImpulse)
		h.WriteInt(js.Mode)
		h.WriteFloat32(js.TargetDist)
		h.WriteFloat32(js.Gamma)
		h.WriteFloat32(js.Bias)
	case "ball":
		h.WriteFloat32(js.ConeLimit)
		hashVec3(h, js.LocalAxisA)
		hashVec3(h, js.LocalAxisB)
		h.WriteFloat32(js.SwingImpulse)
		if js.LimitRestitution != 0 || js.LimitStiffness != 0 || js.LimitDamping != 0 || js.LimitGamma != 0 || js.LimitBias != 0 {
			h.WriteUint8(1)
			h.WriteFloat32(js.LimitRestitution)
			h.WriteFloat32(js.LimitStiffness)
			h.WriteFloat32(js.LimitDamping)
			h.WriteFloat32(js.LimitGamma)
			h.WriteFloat32(js.LimitBias)
		}
	case "hinge":
		hashVec3(h, js.LocalAxisA)
		hashVec3(h, js.LocalAxisB)
		h.WriteBool(js.EnableLimits)
		h.WriteFloat32(js.MinAngle)
		h.WriteFloat32(js.MaxAngle)
		h.WriteFloat32(js.MotorTargetVel)
		h.WriteFloat32(js.MotorMaxTorque)
		h.WriteFloat32(js.DriveTargetAngle)
		h.WriteFloat32(js.DriveStiffness)
		h.WriteFloat32(js.DriveDamping)
		h.WriteFloat32(js.DriveMaxTorque)
		h.WriteBool(js.RefInitialized)
		hashVec3(h, js.RefPerpA)
		hashVec3(h, js.RefPerpB)
		h.WriteFloat32(js.MotorImpulse)
		h.WriteFloat32(js.DriveImpulse)
		h.WriteFloat32(js.DriveGamma)
		h.WriteFloat32(js.DriveBias)
		h.WriteBool(js.DriveActive)
		h.WriteFloat32(js.LimitImpulse)
		h.WriteInt(js.LimitState)
		h.WriteFloat32(js.Angle)
		if js.LimitRestitution != 0 || js.LimitStiffness != 0 || js.LimitDamping != 0 || js.LimitGamma != 0 || js.LimitBias != 0 {
			h.WriteUint8(1)
			h.WriteFloat32(js.LimitRestitution)
			h.WriteFloat32(js.LimitStiffness)
			h.WriteFloat32(js.LimitDamping)
			h.WriteFloat32(js.LimitGamma)
			h.WriteFloat32(js.LimitBias)
		}
	case "slider":
		hashVec3(h, js.LocalAxisA)
		h.WriteBool(js.EnableLimits)
		h.WriteFloat32(js.MinTranslation)
		h.WriteFloat32(js.MaxTranslation)
		h.WriteFloat32(js.MotorTargetVel)
		h.WriteFloat32(js.MotorMaxForce)
		h.WriteFloat32(js.DriveTargetPos)
		h.WriteFloat32(js.DriveStiffness)
		h.WriteFloat32(js.DriveDamping)
		h.WriteFloat32(js.DriveMaxForce)
		hashQuat(h, js.RefRelRot)
		h.WriteBool(js.RefInitialized)
		h.WriteFloat32(js.MotorImpulse)
		h.WriteFloat32(js.DriveImpulse)
		h.WriteFloat32(js.DriveGamma)
		h.WriteFloat32(js.DriveBias)
		h.WriteBool(js.DriveActive)
		h.WriteFloat32(js.LimitImpulse)
		h.WriteInt(js.LimitState)
		if js.LimitRestitution != 0 || js.LimitStiffness != 0 || js.LimitDamping != 0 || js.LimitGamma != 0 || js.LimitBias != 0 {
			h.WriteUint8(1)
			h.WriteFloat32(js.LimitRestitution)
			h.WriteFloat32(js.LimitStiffness)
			h.WriteFloat32(js.LimitDamping)
			h.WriteFloat32(js.LimitGamma)
			h.WriteFloat32(js.LimitBias)
		}
	case "fixed":
		hashQuat(h, js.RefRelRot)
		h.WriteBool(js.RefInitialized)
	case "swingtwist":
		hashVec3(h, js.TwistAxisA)
		hashVec3(h, js.TwistAxisB)
		hashVec3(h, js.PlaneAxisA)
		hashVec3(h, js.PlaneAxisB)
		h.WriteBool(js.EnableSwingLimits)
		h.WriteFloat32(js.SwingMin1)
		h.WriteFloat32(js.SwingMax1)
		h.WriteFloat32(js.SwingMin2)
		h.WriteFloat32(js.SwingMax2)
		h.WriteBool(js.EnableTwistLimits)
		h.WriteFloat32(js.MinTwist)
		h.WriteFloat32(js.MaxTwist)
		h.WriteBool(js.RefInitialized)
		h.WriteFloat32(js.SwingImpulse)
		h.WriteFloat32(js.TwistImpulse)
		h.WriteInt(js.TwistLimitState)
		if js.LimitRestitution != 0 || js.LimitStiffness != 0 || js.LimitDamping != 0 ||
			js.SwingLimitGamma != 0 || js.SwingLimitBias != 0 || js.TwistLimitGamma != 0 || js.TwistLimitBias != 0 {
			h.WriteUint8(1)
			h.WriteFloat32(js.LimitRestitution)
			h.WriteFloat32(js.LimitStiffness)
			h.WriteFloat32(js.LimitDamping)
			h.WriteFloat32(js.SwingLimitGamma)
			h.WriteFloat32(js.SwingLimitBias)
			h.WriteFloat32(js.TwistLimitGamma)
			h.WriteFloat32(js.TwistLimitBias)
		}
		if js.MotorMaxTorque != 0 || js.MotorTargetVelVec != (Vec3{}) || js.MotorImpulseVec != (Vec3{}) ||
			js.DriveStiffness != 0 || js.DriveDamping != 0 || js.DriveMaxTorque != 0 ||
			js.DriveTargetRot != (Quat{}) || js.DriveActive || js.DriveGamma != 0 ||
			js.DriveImpulseVec != (Vec3{}) || js.DriveBiasVec != (Vec3{}) {
			h.WriteUint8(2)
			hashVec3(h, js.MotorTargetVelVec)
			h.WriteFloat32(js.MotorMaxTorque)
			hashVec3(h, js.MotorImpulseVec)
			hashQuat(h, js.DriveTargetRot)
			h.WriteFloat32(js.DriveStiffness)
			h.WriteFloat32(js.DriveDamping)
			h.WriteFloat32(js.DriveMaxTorque)
			hashVec3(h, js.DriveImpulseVec)
			h.WriteFloat32(js.DriveGamma)
			hashVec3(h, js.DriveBiasVec)
			h.WriteBool(js.DriveActive)
		}
	case "sixdof":
		hashQuat(h, js.LocalFrameA)
		hashQuat(h, js.LocalFrameB)
		for i := range 3 {
			hashAxisConfig(h, js.Linear[i])
			hashAxisConfig(h, js.Angular[i])
			hashAxisState(h, js.LinState[i])
			hashAxisState(h, js.AngState[i])
		}
		h.WriteBool(js.RefInitialized)
		h.WriteFloat32(js.SingleAxisAngle)
		h.WriteInt(js.SingleAxisIdx)
		if js.RagdollRootDrive {
			h.WriteUint8(1)
		}
	case "gear":
		hashVec3(h, js.LocalAxisA)
		hashVec3(h, js.LocalAxisB)
		h.WriteFloat32(js.Ratio)
		h.WriteBool(js.RefInitialized)
		hashVec3(h, js.RefPerpA)
		hashVec3(h, js.RefWorldPerpA)
		hashVec3(h, js.RefPerpB)
		hashVec3(h, js.RefWorldPerpB)
		h.WriteFloat32(js.AngleA)
		h.WriteFloat32(js.AngleB)
	case "rackandpinion":
		hashVec3(h, js.LocalAxisA)
		hashVec3(h, js.LocalAxisB)
		h.WriteFloat32(js.Ratio)
		h.WriteBool(js.RefInitialized)
		hashVec3(h, js.RefPerpA)
		hashVec3(h, js.RefWorldPerpA)
		hashVec3(h, js.RefPosB)
		h.WriteFloat32(js.AngleA)
	case "pulley":
		hashVec3(h, js.WorldAnchorA)
		hashVec3(h, js.WorldAnchorB)
		h.WriteFloat32(js.Ratio)
		h.WriteFloat32(js.MinLength)
		h.WriteFloat32(js.MaxLength)
		h.WriteFloat32(js.LimitRestitution)
		h.WriteFloat32(js.LimitStiffness)
		h.WriteFloat32(js.LimitDamping)
		h.WriteFloat32(js.LimitImpulse)
		h.WriteFloat32(js.LimitGamma)
		h.WriteFloat32(js.LimitBias)
		h.WriteInt(js.LimitState)
	case "path":
		h.WriteInt(len(js.PathPoints))
		for _, pt := range js.PathPoints {
			hashVec3(h, pt)
		}
		h.WriteBool(js.PathClosed)
		h.WriteInt(int(js.RotationMode))
		hashVec3(h, js.LocalForwardB)
		hashVec3(h, js.LocalUpB)
		h.WriteBool(js.EnableLimits)
		h.WriteFloat32(js.MinDistance)
		h.WriteFloat32(js.MaxDistance)
		h.WriteFloat32(js.LimitRestitution)
		h.WriteFloat32(js.LimitStiffness)
		h.WriteFloat32(js.LimitDamping)
		h.WriteFloat32(js.MotorTargetVel)
		h.WriteFloat32(js.MotorMaxForce)
		h.WriteFloat32(js.DriveTargetPos)
		h.WriteFloat32(js.DriveStiffness)
		h.WriteFloat32(js.DriveDamping)
		h.WriteFloat32(js.DriveMaxForce)
		h.WriteBool(js.PathInitialized)
		h.WriteFloat32(js.PathParam)
		h.WriteFloat32(js.PathDistance)
		h.WriteFloat32(js.MotorImpulse)
		h.WriteFloat32(js.DriveImpulse)
		h.WriteFloat32(js.DriveGamma)
		h.WriteFloat32(js.DriveBias)
		h.WriteBool(js.DriveActive)
		h.WriteFloat32(js.LimitImpulse)
		h.WriteFloat32(js.LimitGamma)
		h.WriteFloat32(js.LimitBias)
		h.WriteInt(js.LimitState)
	}
}
