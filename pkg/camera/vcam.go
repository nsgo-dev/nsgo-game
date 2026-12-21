package camera

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
)

// Kind identifies the behavior of a VirtualCamera.
type Kind uint8

const (
	// KindFixed holds a fixed pose (or tracks a single node/callback directly).
	KindFixed Kind = iota
	// KindOrbit wraps a scene3d.OrbitController (3D).
	KindOrbit
	// KindFPS wraps a scene3d.FPSController (3D).
	KindFPS
	// KindThirdPerson wraps a scene3d.ThirdPersonController (3D).
	KindThirdPerson
	// KindFollow2D wraps a tilemap.CameraRig (2D).
	KindFollow2D
	// KindLookAt positions the camera and aims it at a target (3D).
	KindLookAt
	// KindDolly moves the camera along a 3D math3d.Curve3D or 2D tween.BezierPath.
	KindDolly
	// KindGroup frames weighted targets by adjusting distance, FOV, or 2D zoom with padding.
	KindGroup
	// KindCustom evaluates a user-supplied callback each step.
	KindCustom
)

// String returns the canonical name of k.
func (k Kind) String() string {
	switch k {
	case KindFixed:
		return "fixed"
	case KindOrbit:
		return "orbit"
	case KindFPS:
		return "fps"
	case KindThirdPerson:
		return "third_person"
	case KindFollow2D:
		return "follow2d"
	case KindLookAt:
		return "look_at"
	case KindDolly:
		return "dolly"
	case KindGroup:
		return "group"
	case KindCustom:
		return "custom"
	default:
		return "unknown"
	}
}

// DollyOrient selects how a 3D Dolly virtual camera orients itself along its path.
type DollyOrient uint8

const (
	// DollyOrientTangent orients the camera along the curve's Rotation-Minimizing Frame tangent.
	DollyOrientTangent DollyOrient = iota
	// DollyOrientLookAt aims the camera at AimTarget / AimNode / AimFunc.
	DollyOrientLookAt
	// DollyOrientFixed keeps FixedRot unchanged along the path.
	DollyOrientFixed
)

// GroupFramingMode selects how a 3D Group virtual camera fits its targets in view.
type GroupFramingMode uint8

const (
	// GroupFrameDistance adjusts camera distance within [MinDistance, MaxDistance].
	GroupFrameDistance GroupFramingMode = iota
	// GroupFrameFOV adjusts perspective FOVY within [MinFOV, MaxFOV] (or OrthoHeight for orthographic cameras).
	GroupFrameFOV
	// GroupFrameBoth adjusts distance up to MaxDistance first, then widens FOV up to MaxFOV if targets spread further.
	GroupFrameBoth
)

// GroupTarget3D is one weighted target framed by a 3D KindGroup virtual camera.
type GroupTarget3D struct {
	Node     *scene3d.Node
	Pos      math3d.Vec3
	PosFunc  func() math3d.Vec3
	Weight   float32 // Default 1 when 0; negative or Disabled excludes the target.
	Radius   float32 // Bounding radius around the target in world units.
	Disabled bool
}

// GroupTarget2D is one weighted target framed by a 2D KindGroup virtual camera.
type GroupTarget2D struct {
	Pos      core.Point
	PosFunc  func() core.Point
	Weight   float32 // Default 1 when 0; negative or Disabled excludes the target.
	Radius   float32 // Bounding radius around the target in world points.
	Disabled bool
}

// Fixed3DConfig configures a 3D KindFixed virtual camera.
type Fixed3DConfig struct {
	Pos  math3d.Vec3
	Rot  math3d.Quat
	Node *scene3d.Node // Optional node synced every step when non-nil.
}

// LookAt3DConfig configures a 3D KindLookAt virtual camera.
type LookAt3DConfig struct {
	Pos             math3d.Vec3
	FollowNode      *scene3d.Node
	FollowFunc      func() math3d.Vec3
	FollowOffset    math3d.Vec3
	FollowSmoothing float32
	AimTarget       math3d.Vec3
	AimNode         *scene3d.Node
	AimFunc         func() math3d.Vec3
	AimOffset       math3d.Vec3
	AimSmoothing    float32
	Up              math3d.Vec3

	initialized bool
	curPos      math3d.Vec3
	curAim      math3d.Vec3
}

// Dolly3DConfig configures a 3D KindDolly virtual camera moving along Path.
type Dolly3DConfig struct {
	Path             math3d.Curve3D
	Speed            float32 // Arc-length speed in world units/s when FollowNode/FollowFunc are nil.
	Loop             bool
	PingPong         bool
	Distance         float32 // Current arc-length distance along Path.
	PathOffset       float32 // Arc-length offset added when tracking FollowNode/FollowFunc.
	Orient           DollyOrient
	FollowNode       *scene3d.Node
	FollowFunc       func() math3d.Vec3
	AimTarget        math3d.Vec3
	AimNode          *scene3d.Node
	AimFunc          func() math3d.Vec3
	FixedRot         math3d.Quat
	Up               math3d.Vec3
	Smoothing        float32 // Exponential smoothing rate (1/s) when tracking a target.
	StepWhenInactive bool
	ResetOnActivate  bool

	dir         float32
	initialized bool
}

// Group3DConfig configures a 3D KindGroup virtual camera framing weighted targets.
type Group3DConfig struct {
	Targets           []GroupTarget3D
	Mode              GroupFramingMode
	Padding           float32
	Distance          float32
	MinDistance       float32
	MaxDistance       float32 // <= 0 means unbounded.
	MinFOV            float32 // Radians; defaults to 25° when <= 0.
	MaxFOV            float32 // Radians; defaults to 100° when <= 0.
	MinOrthoHeight    float32
	MaxOrthoHeight    float32 // <= 0 means unbounded.
	Yaw               float32 // Radians around +Y when UseRot is false.
	Pitch             float32 // Radians elevation above centroid when UseRot is false.
	Rot               math3d.Quat
	UseRot            bool
	LookAtCentroid    bool
	PositionSmoothing float32
	ZoomSmoothing     float32

	initialized    bool
	curCentroid    math3d.Vec3
	curDistance    float32
	curFOV         float32
	curOrthoHeight float32
}

// Dolly2DConfig configures a 2D KindDolly virtual camera moving along Path.
type Dolly2DConfig struct {
	Path             *tween.BezierPath
	Speed            float32 // Arc-length speed in world points/s when FollowFunc is nil.
	Loop             bool
	PingPong         bool
	Distance         float32
	PathOffset       float32
	Rotates          bool
	RotationOffset   float32
	Zoom             float32
	FollowFunc       func() core.Point
	Smoothing        float32
	Bounds           *core.Bounds
	StepWhenInactive bool
	ResetOnActivate  bool

	dir         float32
	initialized bool
	curPos      core.Point
	curRot      float32
}

// Group2DConfig configures a 2D KindGroup virtual camera framing weighted targets.
type Group2DConfig struct {
	Targets       []GroupTarget2D
	Padding       float32
	MinZoom       float32
	MaxZoom       float32
	PositionSpeed float32
	ZoomSpeed     float32
	Bounds        *core.Bounds

	initialized bool
	curX        float32
	curY        float32
	curZoom     float32
}

// VirtualCamera represents one virtual camera configuration and live state managed by a Director.
type VirtualCamera struct {
	Name       string
	Dimension  Dimension
	Kind       Kind
	Projection scene3d.Projection
	MotionBlur bool
	// Confiner optionally confines this virtual camera's 3D pose before blending.
	Confiner *Confiner3D

	Fixed3D Fixed3DConfig

	// Orbit controller state and optional live target tracking (KindOrbit).
	Orbit              *scene3d.OrbitController
	OrbitTargetNode    *scene3d.Node
	OrbitTargetFunc    func() math3d.Vec3
	OrbitTargetOffset  math3d.Vec3
	ObstructionCheck   func(from, to math3d.Vec3) (float32, bool)
	ObstructionPadding float32
	OrbitMinDistance   float32

	// FPS controller (KindFPS).
	FPS *scene3d.FPSController

	// ThirdPerson controller and live target tracking (KindThirdPerson).
	ThirdPerson        *scene3d.ThirdPersonController
	ThirdTargetNode    *scene3d.Node
	ThirdTargetFunc    func() (pos, forward math3d.Vec3)
	manualThirdPos     math3d.Vec3
	manualThirdForward math3d.Vec3
	hasManualThird     bool

	LookAt3D LookAt3DConfig
	Dolly3D  Dolly3DConfig
	Group3D  Group3DConfig

	// 2D settings.
	Fixed2D    Pose2D
	Fixed2DFn  func() core.Point
	Rig2D      *tilemap.CameraRig
	Rig2DFunc  func() (pos, vel core.Point, rot float32)
	Rig2DPosFn func() core.Point
	Bounds2D   *core.Bounds
	Dolly2D    Dolly2DConfig
	Group2D    Group2DConfig
	// Confiner2D optionally keeps this virtual camera's whole 2D view inside a rectangle or convex polygon before blending.
	Confiner2D *Confiner2D

	Custom3D func(dt time.Duration) scene3d.Camera
	Custom2D func(dt time.Duration) Pose2D

	disabled bool
	pose3D   scene3d.Camera
	pose2D   Pose2D
	// rawPose2D is the last 2D pose before Confiner2D, which Snap confines again without smoothing.
	rawPose2D Pose2D
	// viewW2D and viewH2D are the last 2D view size the Director stepped v with, which Confiner2D confines the view to.
	viewW2D  float32
	viewH2D  float32
	rigCam2D tilemap.Camera
	rigPrev  core.Point
	hasRigP  bool
	stepped  bool
}

// Enabled reports whether v participates in Director priority arbitration.
func (v *VirtualCamera) Enabled() bool {
	return v != nil && !v.disabled
}

// SetEnabled enables or disables v for Director priority arbitration.
func (v *VirtualCamera) SetEnabled(enabled bool) {
	if v != nil {
		v.disabled = !enabled
	}
}

// Pose3D returns the last evaluated 3D camera pose of v.
func (v *VirtualCamera) Pose3D() scene3d.Camera {
	if v == nil {
		return scene3d.Camera{}
	}
	if !v.stepped {
		v.step(0, false, 0, 0, 0)
	}
	return v.pose3D
}

// Pose2D returns the last evaluated 2D camera pose of v.
func (v *VirtualCamera) Pose2D() Pose2D {
	if v == nil {
		return Pose2D{Zoom: 1}
	}
	if !v.stepped {
		v.step(0, false, 0, 0, 0)
	}
	return v.pose2D
}

// SetTarget3D updates the manual target position and forward direction for a KindThirdPerson or KindOrbit virtual camera.
func (v *VirtualCamera) SetTarget3D(pos, forward math3d.Vec3) {
	if v == nil || !isFiniteVec3(pos) {
		return
	}
	if !isFiniteVec3(forward) || forward.LenSq() < 1e-12 {
		forward = math3d.Vec3Forward()
	}
	v.manualThirdPos = pos
	v.manualThirdForward = forward
	v.hasManualThird = true
	if v.Orbit != nil {
		v.Orbit.SetTarget(pos.Add(finiteVec3OrZero(v.OrbitTargetOffset)))
	}
}

// SetTarget2D forwards a manual target step to a KindFollow2D rig (or sets Fixed2D position when Rig2D is nil).
func (v *VirtualCamera) SetTarget2D(pos, vel core.Point, rot float32, dt time.Duration) {
	if v == nil || !isFinite32(float32(pos.X)) || !isFinite32(float32(pos.Y)) {
		return
	}
	if !isFinite32(float32(vel.X)) || !isFinite32(float32(vel.Y)) {
		vel = core.Point{}
	}
	rot = finiteOrZero32(rot)
	if v.Kind == KindFollow2D && v.Rig2D != nil {
		v.ensureRigCam(0, 0)
		v.Rig2D.Step(pos, vel, rot, dt)
		v.setPose2D(pose2DFromCamera(v.Rig2D.Camera), dt)
		v.stepped = true
		return
	}
	v.Fixed2D.X = float32(pos.X)
	v.Fixed2D.Y = float32(pos.Y)
	v.Fixed2D.Rotation = rot
	v.setPose2D(v.Fixed2D, dt)
	v.stepped = true
}

// SetDollyProgress seeks a KindDolly virtual camera (2D or 3D) to normalized progress t in [0, 1].
func (v *VirtualCamera) SetDollyProgress(t float32) {
	if v == nil {
		return
	}
	if v.Dimension == Dim2D {
		if v.Dolly2D.Path != nil {
			u := wrapUnitT(t, v.Dolly2D.Path.Closed())
			v.Dolly2D.Distance = u * v.Dolly2D.Path.Length()
			v.Dolly2D.initialized = false
			v.step(0, true, 0, 0, 0)
		}
		return
	}
	if v.Dolly3D.Path != nil {
		u := wrapUnitT(t, v.Dolly3D.Path.Closed())
		v.Dolly3D.Distance = u * v.Dolly3D.Path.Length()
		v.Dolly3D.initialized = false
		v.step(0, true, 0, 0, 0)
	}
}

// DollyProgress returns the current normalized progress along a KindDolly path in [0, 1].
func (v *VirtualCamera) DollyProgress() float32 {
	if v == nil {
		return 0
	}
	if v.Dimension == Dim2D {
		if v.Dolly2D.Path == nil || v.Dolly2D.Path.Length() <= 0 {
			return 0
		}
		return wrapUnitT(v.Dolly2D.Distance/v.Dolly2D.Path.Length(), v.Dolly2D.Path.Closed())
	}
	if v.Dolly3D.Path == nil || v.Dolly3D.Path.Length() <= 0 {
		return 0
	}
	return v.Dolly3D.Path.DistanceToT(v.Dolly3D.Distance)
}

// Snap immediately settles smoothing on v to its current target pose.
func (v *VirtualCamera) Snap() {
	if v == nil {
		return
	}
	switch v.Kind {
	case KindOrbit:
		if v.Orbit != nil {
			if target, ok := v.resolveOrbitTarget(); ok {
				v.Orbit.SetTarget(target)
			}
			v.Orbit.Snap()
		}
	case KindThirdPerson:
		if v.ThirdPerson != nil {
			if pos, fwd, ok := v.resolveThirdPersonTarget(); ok {
				v.ThirdPerson.Snap(pos, fwd)
			}
		}
	case KindLookAt:
		v.LookAt3D.initialized = false
	case KindDolly:
		v.Dolly3D.initialized = false
		v.Dolly2D.initialized = false
	case KindGroup:
		v.Group3D.initialized = false
		v.Group2D.initialized = false
	case KindFollow2D:
		if v.Rig2D != nil {
			v.ensureRigCam(0, 0)
			if pos, _, rot, ok := v.resolveRig2DTarget(0); ok {
				v.Rig2D.Snap(pos, rot)
			}
		}
	}
	v.step(0, true, 0, 0, 0)
	if v.Confiner != nil && v.Dimension == Dim3D {
		v.pose3D.Pos = v.Confiner.Snap(v.pose3D.Pos)
	}
	if v.Confiner2D != nil && v.Dimension == Dim2D {
		v.pose2D = v.Confiner2D.Snap(v.rawPose2D, v.viewW2D, v.viewH2D)
	}
}

// NewFixed3D returns a 3D KindFixed virtual camera at pos with rotation rot.
func NewFixed3D(name string, pos math3d.Vec3, rot math3d.Quat) *VirtualCamera {
	return &VirtualCamera{
		Name:       name,
		Dimension:  Dim3D,
		Kind:       KindFixed,
		Projection: defaultProjection3D(),
		Fixed3D: Fixed3DConfig{
			Pos: finiteVec3OrZero(pos),
			Rot: finiteQuatOrIdentity(rot),
		},
	}
}

// NewOrbit3D returns a 3D KindOrbit virtual camera wrapping orbit (creating one if nil).
func NewOrbit3D(name string, orbit *scene3d.OrbitController) *VirtualCamera {
	if orbit == nil {
		orbit = scene3d.NewOrbitController(math3d.Vec3Zero(), 6)
	}
	return &VirtualCamera{
		Name:       name,
		Dimension:  Dim3D,
		Kind:       KindOrbit,
		Projection: defaultProjection3D(),
		Orbit:      orbit,
	}
}

// NewFPS3D returns a 3D KindFPS virtual camera wrapping fps (creating one if nil).
func NewFPS3D(name string, fps *scene3d.FPSController) *VirtualCamera {
	if fps == nil {
		fps = scene3d.NewFPSController(math3d.Vec3Zero())
	}
	return &VirtualCamera{
		Name:       name,
		Dimension:  Dim3D,
		Kind:       KindFPS,
		Projection: defaultProjection3D(),
		FPS:        fps,
	}
}

// NewThirdPerson3D returns a 3D KindThirdPerson virtual camera wrapping tp (creating one if nil).
func NewThirdPerson3D(name string, tp *scene3d.ThirdPersonController) *VirtualCamera {
	if tp == nil {
		tp = scene3d.NewThirdPersonController()
	}
	return &VirtualCamera{
		Name:        name,
		Dimension:   Dim3D,
		Kind:        KindThirdPerson,
		Projection:  defaultProjection3D(),
		ThirdPerson: tp,
	}
}

// NewLookAt3D returns a 3D KindLookAt virtual camera at pos aimed at target.
func NewLookAt3D(name string, pos, target math3d.Vec3) *VirtualCamera {
	return &VirtualCamera{
		Name:       name,
		Dimension:  Dim3D,
		Kind:       KindLookAt,
		Projection: defaultProjection3D(),
		LookAt3D: LookAt3DConfig{
			Pos:       pos,
			AimTarget: target,
			Up:        math3d.Vec3Up(),
		},
	}
}

// NewDolly3D returns a 3D KindDolly virtual camera moving along path.
func NewDolly3D(name string, path math3d.Curve3D) *VirtualCamera {
	return &VirtualCamera{
		Name:       name,
		Dimension:  Dim3D,
		Kind:       KindDolly,
		Projection: defaultProjection3D(),
		Dolly3D: Dolly3DConfig{
			Path: path,
			Up:   math3d.Vec3Up(),
			dir:  1,
		},
	}
}

// NewGroup3D returns a 3D KindGroup virtual camera framing targets.
func NewGroup3D(name string, targets ...GroupTarget3D) *VirtualCamera {
	return &VirtualCamera{
		Name:       name,
		Dimension:  Dim3D,
		Kind:       KindGroup,
		Projection: defaultProjection3D(),
		Group3D: Group3DConfig{
			Targets:           targets,
			Mode:              GroupFrameDistance,
			Padding:           1,
			Distance:          8,
			MinDistance:       2,
			MaxDistance:       40,
			MinFOV:            math3d.DegToRad(25),
			MaxFOV:            math3d.DegToRad(100),
			MinOrthoHeight:    2,
			MaxOrthoHeight:    100,
			Pitch:             0.35,
			PositionSmoothing: 8,
			ZoomSmoothing:     6,
		},
	}
}

// NewFunc3D returns a 3D KindCustom virtual camera driven by fn.
func NewFunc3D(name string, fn func(dt time.Duration) scene3d.Camera) *VirtualCamera {
	return &VirtualCamera{
		Name:       name,
		Dimension:  Dim3D,
		Kind:       KindCustom,
		Projection: defaultProjection3D(),
		Custom3D:   fn,
	}
}

// NewFixed2D returns a 2D KindFixed virtual camera centered at (x, y) with zoom.
func NewFixed2D(name string, x, y, zoom float32) *VirtualCamera {
	if !isFinite32(zoom) || zoom <= 0 {
		zoom = 1
	}
	return &VirtualCamera{
		Name:      name,
		Dimension: Dim2D,
		Kind:      KindFixed,
		Fixed2D: Pose2D{
			X:    finiteOrZero32(x),
			Y:    finiteOrZero32(y),
			Zoom: zoom,
		},
	}
}

// NewRig2D returns a 2D KindFollow2D virtual camera wrapping a tilemap.CameraRig.
func NewRig2D(name string, rig *tilemap.CameraRig) *VirtualCamera {
	if rig == nil {
		rig = &tilemap.CameraRig{}
	}
	return &VirtualCamera{
		Name:      name,
		Dimension: Dim2D,
		Kind:      KindFollow2D,
		Rig2D:     rig,
	}
}

// NewDolly2D returns a 2D KindDolly virtual camera moving along path.
func NewDolly2D(name string, path *tween.BezierPath) *VirtualCamera {
	return &VirtualCamera{
		Name:      name,
		Dimension: Dim2D,
		Kind:      KindDolly,
		Dolly2D: Dolly2DConfig{
			Path: path,
			Zoom: 1,
			dir:  1,
		},
	}
}

// NewGroup2D returns a 2D KindGroup virtual camera framing targets.
func NewGroup2D(name string, targets ...GroupTarget2D) *VirtualCamera {
	return &VirtualCamera{
		Name:      name,
		Dimension: Dim2D,
		Kind:      KindGroup,
		Group2D: Group2DConfig{
			Targets:       targets,
			Padding:       24,
			MinZoom:       0.25,
			MaxZoom:       2,
			PositionSpeed: 8,
			ZoomSpeed:     6,
		},
	}
}

// NewFunc2D returns a 2D KindCustom virtual camera driven by fn.
func NewFunc2D(name string, fn func(dt time.Duration) Pose2D) *VirtualCamera {
	return &VirtualCamera{
		Name:      name,
		Dimension: Dim2D,
		Kind:      KindCustom,
		Custom2D:  fn,
	}
}

func defaultProjection3D() scene3d.Projection {
	return scene3d.PerspectiveProjection(math3d.DegToRad(60), 16.0/9.0, 0.1, 1000)
}

func (v *VirtualCamera) onActivate() {
	if v == nil {
		return
	}
	if v.Kind == KindDolly {
		if v.Dimension == Dim2D && v.Dolly2D.ResetOnActivate {
			v.Dolly2D.Distance = 0
			v.Dolly2D.dir = 1
			v.Dolly2D.initialized = false
		}
		if v.Dimension == Dim3D && v.Dolly3D.ResetOnActivate {
			v.Dolly3D.Distance = 0
			v.Dolly3D.dir = 1
			v.Dolly3D.initialized = false
		}
	}
}

func (v *VirtualCamera) step(dt time.Duration, isActive bool, defaultAspect, viewW, viewH float32) {
	if v == nil {
		return
	}
	if v.Dimension == Dim2D {
		v.step2D(dt, isActive, viewW, viewH)
	} else {
		v.step3D(dt, isActive, defaultAspect)
	}
	v.stepped = true
}

func (v *VirtualCamera) step3D(dt time.Duration, isActive bool, defaultAspect float32) {
	proj := v.Projection
	if proj.Aspect <= 0 && defaultAspect > 0 {
		proj.Aspect = defaultAspect
	}
	cam := scene3d.Camera{
		Pos:        finiteVec3OrZero(v.Fixed3D.Pos),
		Rot:        finiteQuatOrIdentity(v.Fixed3D.Rot),
		Projection: proj,
		MotionBlur: v.MotionBlur,
	}

	switch v.Kind {
	case KindFixed:
		if v.Fixed3D.Node != nil {
			cam.SyncFromNode(v.Fixed3D.Node)
		}
	case KindOrbit:
		if v.Orbit != nil {
			if target, ok := v.resolveOrbitTarget(); ok {
				v.Orbit.SetTarget(target)
			}
			v.Orbit.Step(dt)
			v.Orbit.Apply(&cam)
			if v.ObstructionCheck != nil {
				pivot := v.Orbit.Target
				arm := cam.Pos.Sub(pivot)
				armLen := arm.Len()
				if armLen > 1e-5 {
					if hitT, blocked := v.ObstructionCheck(pivot, cam.Pos); blocked {
						pad := max(float32(0), v.ObstructionPadding)
						minDist := max(float32(0.05), v.OrbitMinDistance)
						hitDist := clampUnit32(hitT) * armLen
						pull := max(min(minDist, hitDist), hitDist-pad)
						cam.Pos = pivot.Add(arm.Scale(pull / armLen))
					}
				}
			}
		}
	case KindFPS:
		if v.FPS != nil {
			v.FPS.Apply(&cam)
		}
	case KindThirdPerson:
		if v.ThirdPerson != nil {
			if pos, fwd, ok := v.resolveThirdPersonTarget(); ok {
				v.ThirdPerson.Step(pos, fwd, dt)
			}
			v.ThirdPerson.Apply(&cam)
		}
	case KindLookAt:
		v.stepLookAt3D(dt, &cam)
	case KindDolly:
		v.stepDolly3D(dt, isActive, &cam)
	case KindGroup:
		v.stepGroup3D(dt, &cam)
	case KindCustom:
		if v.Custom3D != nil {
			cam = v.Custom3D(dt)
			cam.Pos = finiteVec3OrZero(cam.Pos)
			cam.Rot = finiteQuatOrIdentity(cam.Rot)
			if cam.Projection.Aspect <= 0 && defaultAspect > 0 {
				cam.Projection.Aspect = defaultAspect
			}
		}
	}

	if v.Confiner != nil {
		cam.Pos = v.Confiner.Step(cam.Pos, dt)
	}
	v.pose3D = cam
}

func (v *VirtualCamera) resolveOrbitTarget() (math3d.Vec3, bool) {
	if v.OrbitTargetFunc != nil {
		return v.OrbitTargetFunc().Add(v.OrbitTargetOffset), true
	}
	if v.OrbitTargetNode != nil {
		return v.OrbitTargetNode.WorldTransform().Pos.Add(v.OrbitTargetOffset), true
	}
	if v.hasManualThird {
		return v.manualThirdPos.Add(v.OrbitTargetOffset), true
	}
	return math3d.Vec3{}, false
}

func (v *VirtualCamera) resolveThirdPersonTarget() (math3d.Vec3, math3d.Vec3, bool) {
	if v.ThirdTargetFunc != nil {
		p, f := v.ThirdTargetFunc()
		return p, f, true
	}
	if v.ThirdTargetNode != nil {
		wt := v.ThirdTargetNode.WorldTransform()
		return wt.Pos, wt.Rot.RotateVec3(math3d.Vec3Forward()), true
	}
	if v.hasManualThird {
		return v.manualThirdPos, v.manualThirdForward, true
	}
	return math3d.Vec3{}, math3d.Vec3{}, false
}

func (v *VirtualCamera) stepLookAt3D(dt time.Duration, cam *scene3d.Camera) {
	la := &v.LookAt3D
	desiredPos := la.Pos
	if la.FollowFunc != nil {
		desiredPos = la.FollowFunc().Add(la.FollowOffset)
	} else if la.FollowNode != nil {
		desiredPos = la.FollowNode.WorldTransform().Pos.Add(la.FollowOffset)
	}
	if !isFiniteVec3(desiredPos) {
		if la.initialized {
			desiredPos = la.curPos
		} else {
			desiredPos = finiteVec3OrZero(la.Pos)
		}
	}

	desiredAim := la.AimTarget.Add(la.AimOffset)
	if la.AimFunc != nil {
		desiredAim = la.AimFunc().Add(la.AimOffset)
	} else if la.AimNode != nil {
		desiredAim = la.AimNode.WorldTransform().Pos.Add(la.AimOffset)
	}
	if !isFiniteVec3(desiredAim) {
		if la.initialized {
			desiredAim = la.curAim
		} else {
			desiredAim = desiredPos.Add(math3d.Vec3Forward())
		}
	}

	if !la.initialized || !isFinite32(la.FollowSmoothing) || la.FollowSmoothing <= 0 || dt <= 0 {
		la.curPos = desiredPos
	} else {
		la.curPos = la.curPos.Lerp(desiredPos, expAlpha(la.FollowSmoothing, dt))
	}
	if !la.initialized || !isFinite32(la.AimSmoothing) || la.AimSmoothing <= 0 || dt <= 0 {
		la.curAim = desiredAim
	} else {
		la.curAim = la.curAim.Lerp(desiredAim, expAlpha(la.AimSmoothing, dt))
	}
	la.initialized = true

	up := la.Up
	if !isFiniteVec3(up) || up.LenSq() < 1e-12 {
		up = math3d.Vec3Up()
	}
	cam.Pos = la.curPos
	cam.Rot = math3d.LookRotation(la.curAim.Sub(la.curPos), up)
}

func (v *VirtualCamera) stepDolly3D(dt time.Duration, isActive bool, cam *scene3d.Camera) {
	d := &v.Dolly3D
	if d.Path == nil {
		return
	}
	total := d.Path.Length()
	if d.dir == 0 {
		d.dir = 1
	}
	if !isFinite32(d.Distance) {
		d.Distance = 0
	}

	if d.FollowFunc != nil || d.FollowNode != nil {
		var targetPos math3d.Vec3
		if d.FollowFunc != nil {
			targetPos = d.FollowFunc()
		} else {
			targetPos = d.FollowNode.WorldTransform().Pos
		}
		if isFiniteVec3(targetPos) {
			t := ClosestT3D(d.Path, targetPos)
			desired := t*total + finiteOrZero32(d.PathOffset)
			if !d.initialized || !isFinite32(d.Smoothing) || d.Smoothing <= 0 || dt <= 0 {
				d.Distance = desired
			} else if d.Path.Closed() && total > 0 {
				diff := float32(math.Remainder(float64(desired-d.Distance), float64(total)))
				d.Distance += diff * expAlpha(d.Smoothing, dt)
			} else {
				d.Distance += (desired - d.Distance) * expAlpha(d.Smoothing, dt)
			}
		}
	} else if (isActive || d.StepWhenInactive) && dt > 0 && isFinite32(d.Speed) && d.Speed != 0 {
		d.Distance = advanceDollyDistance(d.Distance, d.Speed*d.dir*float32(dt.Seconds()), total, d.Loop, d.PingPong, &d.dir)
	}
	d.initialized = true

	if d.Path.Closed() && total > 0 {
		d.Distance = float32(math.Mod(float64(d.Distance), float64(total)))
		if d.Distance < 0 {
			d.Distance += total
		}
	} else {
		d.Distance = math3d.Clamp(d.Distance, 0, total)
	}

	pos := d.Path.PointAtDistance(d.Distance)
	cam.Pos = pos
	up := d.Up
	if !isFiniteVec3(up) || up.LenSq() < 1e-12 {
		up = math3d.Vec3Up()
	}
	switch d.Orient {
	case DollyOrientLookAt:
		aim := d.AimTarget
		if d.AimFunc != nil {
			aim = d.AimFunc()
		} else if d.AimNode != nil {
			aim = d.AimNode.WorldTransform().Pos
		}
		if isFiniteVec3(aim) {
			cam.Rot = math3d.LookRotation(aim.Sub(pos), up)
		}
	case DollyOrientFixed:
		cam.Rot = finiteQuatOrIdentity(d.FixedRot)
	default:
		t := d.Path.DistanceToT(d.Distance)
		cam.Rot = d.Path.FrameAt(t, up).Rotation()
	}
}

func (v *VirtualCamera) stepGroup3D(dt time.Duration, cam *scene3d.Camera) {
	g := &v.Group3D
	var sumW float64
	var weightedPos math3d.Vec3
	activeCount := 0

	// Stack buffer for typical target counts, falling back when > 16.
	var stackPos [16]math3d.Vec3
	var stackRad [16]float32
	positions := stackPos[:0]
	radii := stackRad[:0]

	for i := range g.Targets {
		t := &g.Targets[i]
		if t.Disabled || !isFinite32(t.Weight) || t.Weight < 0 {
			continue
		}
		w := t.Weight
		if w == 0 {
			w = 1
		}
		var pos math3d.Vec3
		switch {
		case t.PosFunc != nil:
			pos = t.PosFunc()
		case t.Node != nil:
			pos = t.Node.WorldTransform().Pos
		default:
			pos = t.Pos
		}
		if !isFiniteVec3(pos) {
			continue
		}
		r := max(float32(0), finiteOrZero32(t.Radius))
		weightedPos = weightedPos.Add(pos.Scale(w))
		sumW += float64(w)
		positions = append(positions, pos)
		radii = append(radii, r)
		activeCount++
	}
	if activeCount == 0 || sumW <= 0 {
		return
	}
	centroid := weightedPos.Scale(float32(1 / sumW))

	var rot math3d.Quat
	if g.UseRot {
		rot = finiteQuatOrIdentity(g.Rot)
	} else {
		dirToCam := orbitOffset3D(finiteOrZero32(g.Yaw), finiteOrZero32(g.Pitch), 1)
		rot = math3d.LookRotation(dirToCam.Neg(), math3d.Vec3Up())
	}
	right := rot.RotateVec3(math3d.Vec3Right())
	up := rot.RotateVec3(math3d.Vec3Up())
	fwd := rot.RotateVec3(math3d.Vec3Forward())

	pad := max(float32(0), finiteOrZero32(g.Padding))
	var maxW, maxH, maxD float32
	for i := range positions {
		rel := positions[i].Sub(centroid)
		r := radii[i]
		maxW = max(maxW, float32(math.Abs(float64(rel.Dot(right))))+r)
		maxH = max(maxH, float32(math.Abs(float64(rel.Dot(up))))+r)
		maxD = max(maxD, float32(math.Abs(float64(rel.Dot(fwd))))+r)
	}
	halfW := maxW + pad
	halfH := maxH + pad

	aspect := cam.Projection.Aspect
	if aspect <= 0 {
		aspect = 16.0 / 9.0
	}
	near := cam.Projection.Near
	if near <= 0 {
		near = 0.1
	}

	minDist := max(float32(0.1), finiteOrZero32(g.MinDistance))
	maxDist := finiteOrZero32(g.MaxDistance)
	baseDist := max(minDist, finiteOrZero32(g.Distance))
	if maxDist > 0 {
		baseDist = min(baseDist, maxDist)
	}

	minFOV := finiteOrZero32(g.MinFOV)
	if minFOV <= 0 {
		minFOV = math3d.DegToRad(25)
	}
	maxFOV := finiteOrZero32(g.MaxFOV)
	if maxFOV <= 0 {
		maxFOV = math3d.DegToRad(100)
	}
	if minFOV > maxFOV {
		minFOV, maxFOV = maxFOV, minFOV
	}

	baseFOV := cam.Projection.FOVY
	if baseFOV <= 0 {
		baseFOV = math3d.DegToRad(60)
	}
	desiredDist := baseDist
	desiredFOV := baseFOV
	desiredOrthoH := cam.Projection.OrthoHeight
	if desiredOrthoH <= 0 {
		desiredOrthoH = 10
	}

	if cam.Projection.Kind == scene3d.ProjectionOrthographic {
		needH := max(2*halfH, 2*halfW/aspect)
		minH := max(float32(0.1), g.MinOrthoHeight)
		needH = max(minH, needH)
		if g.MaxOrthoHeight > 0 {
			needH = min(needH, g.MaxOrthoHeight)
		}
		desiredOrthoH = needH
		desiredDist = max(baseDist, maxD+near+1)
	} else {
		fovForDist := baseFOV
		tanY := float32(math.Tan(float64(fovForDist) * 0.5))
		tanX := tanY * aspect
		unclampedDist := max(halfH/max(tanY, 1e-4), halfW/max(tanX, 1e-4)) + maxD
		switch g.Mode {
		case GroupFrameFOV:
			desiredDist = max(baseDist, maxD+near+0.1)
			effDepth := max(desiredDist-maxD, near+0.1)
			needTanY := max(halfH/effDepth, halfW/(effDepth*aspect))
			desiredFOV = math3d.Clamp(float32(2*math.Atan(float64(needTanY))), minFOV, maxFOV)
		case GroupFrameBoth:
			desiredDist = max(minDist, unclampedDist)
			if maxDist > 0 && unclampedDist > maxDist {
				desiredDist = maxDist
				effDepth := max(desiredDist-maxD, near+0.1)
				needTanY := max(halfH/effDepth, halfW/(effDepth*aspect))
				desiredFOV = math3d.Clamp(float32(2*math.Atan(float64(needTanY))), minFOV, maxFOV)
			}
		default: // GroupFrameDistance
			desiredDist = max(minDist, unclampedDist)
			if maxDist > 0 {
				desiredDist = min(desiredDist, maxDist)
			}
		}
	}

	if !g.initialized || !isFinite32(g.PositionSmoothing) || g.PositionSmoothing <= 0 || dt <= 0 {
		g.curCentroid = centroid
	} else {
		g.curCentroid = g.curCentroid.Lerp(centroid, expAlpha(g.PositionSmoothing, dt))
	}
	if !g.initialized || !isFinite32(g.ZoomSmoothing) || g.ZoomSmoothing <= 0 || dt <= 0 {
		g.curDistance = desiredDist
		g.curFOV = desiredFOV
		g.curOrthoHeight = desiredOrthoH
	} else {
		za := expAlpha(g.ZoomSmoothing, dt)
		g.curDistance += (desiredDist - g.curDistance) * za
		g.curFOV += (desiredFOV - g.curFOV) * za
		g.curOrthoHeight += (desiredOrthoH - g.curOrthoHeight) * za
	}
	g.initialized = true

	cam.Pos = g.curCentroid.Sub(fwd.Scale(g.curDistance))
	if g.LookAtCentroid {
		cam.Rot = math3d.LookRotation(g.curCentroid.Sub(cam.Pos), math3d.Vec3Up())
	} else {
		cam.Rot = rot
	}
	if cam.Projection.Kind == scene3d.ProjectionOrthographic {
		cam.Projection.OrthoHeight = g.curOrthoHeight
	} else {
		cam.Projection.FOVY = g.curFOV
	}
}

func orbitOffset3D(yaw, pitch, distance float32) math3d.Vec3 {
	sp, cp := math.Sincos(float64(pitch))
	sy, cy := math.Sincos(float64(yaw))
	horiz := float64(distance) * cp
	return math3d.Vec3{
		X: float32(horiz * sy),
		Y: float32(float64(distance) * sp),
		Z: float32(horiz * cy),
	}
}

func (v *VirtualCamera) step2D(dt time.Duration, isActive bool, viewW, viewH float32) {
	pose := v.Fixed2D
	if pose.Zoom <= 0 {
		pose.Zoom = 1
	}
	switch v.Kind {
	case KindFixed:
		if v.Fixed2DFn != nil {
			pt := v.Fixed2DFn()
			pose.X, pose.Y = float32(pt.X), float32(pt.Y)
		}
		if v.Bounds2D != nil && pose.Bounds == nil {
			pose.Bounds = v.Bounds2D
		}
	case KindFollow2D:
		if v.Rig2D != nil {
			v.ensureRigCam(viewW, viewH)
			if pos, vel, rot, ok := v.resolveRig2DTarget(dt); ok {
				v.Rig2D.Step(pos, vel, rot, dt)
			}
			pose = pose2DFromCamera(v.Rig2D.Camera)
		}
	case KindDolly:
		v.stepDolly2D(dt, isActive, &pose)
	case KindGroup:
		v.stepGroup2D(dt, viewW, viewH, &pose)
	case KindCustom:
		if v.Custom2D != nil {
			pose = v.Custom2D(dt)
			pose.X = finiteOrZero32(pose.X)
			pose.Y = finiteOrZero32(pose.Y)
			pose.Zoom = pose.effectiveZoom()
			pose.Rotation = finiteOrZero32(pose.Rotation)
		}
	}
	if v.Bounds2D != nil && pose.Bounds == nil {
		pose.Bounds = v.Bounds2D
	}
	v.noteView2D(viewW, viewH)
	v.setPose2D(pose, dt)
}

// noteView2D records a positive 2D view size for Confiner2D.
func (v *VirtualCamera) noteView2D(viewW, viewH float32) {
	if isFinite32(viewW) && viewW > 0 {
		v.viewW2D = viewW
	}
	if isFinite32(viewH) && viewH > 0 {
		v.viewH2D = viewH
	}
}

// setPose2D stores pose as v's 2D pose after Confiner2D, if any, confines it over dt.
func (v *VirtualCamera) setPose2D(pose Pose2D, dt time.Duration) {
	v.rawPose2D = pose
	if v.Confiner2D != nil {
		pose = v.Confiner2D.Step(pose, v.viewW2D, v.viewH2D, dt)
	}
	v.pose2D = pose
}

func (v *VirtualCamera) ensureRigCam(viewW, viewH float32) {
	if v.Rig2D.Camera == nil {
		v.rigCam2D = tilemap.Camera{
			X:      v.Fixed2D.X,
			Y:      v.Fixed2D.Y,
			Zoom:   v.Fixed2D.effectiveZoom(),
			Bounds: v.Bounds2D,
		}
		v.Rig2D.Camera = &v.rigCam2D
	}
	if viewW > 0 {
		v.Rig2D.Camera.Width = viewW
	}
	if viewH > 0 {
		v.Rig2D.Camera.Height = viewH
	}
	if v.Rig2D.Camera.Bounds == nil && v.Bounds2D != nil {
		v.Rig2D.Camera.Bounds = v.Bounds2D
	}
}

func (v *VirtualCamera) resolveRig2DTarget(dt time.Duration) (pos, vel core.Point, rot float32, ok bool) {
	if v.Rig2DFunc != nil {
		pos, vel, rot = v.Rig2DFunc()
		return pos, vel, rot, true
	}
	if v.Rig2DPosFn != nil {
		pos = v.Rig2DPosFn()
		if v.hasRigP && dt > 0 {
			sec := float32(dt.Seconds())
			if sec > 0 {
				vel = core.Point{
					X: (pos.X - v.rigPrev.X) / core.Points(sec),
					Y: (pos.Y - v.rigPrev.Y) / core.Points(sec),
				}
			}
		}
		v.rigPrev = pos
		v.hasRigP = true
		return pos, vel, 0, true
	}
	return core.Point{}, core.Point{}, 0, false
}

func (v *VirtualCamera) stepDolly2D(dt time.Duration, isActive bool, pose *Pose2D) {
	d := &v.Dolly2D
	if d.Path == nil {
		return
	}
	total := d.Path.Length()
	if d.dir == 0 {
		d.dir = 1
	}
	if !isFinite32(d.Distance) {
		d.Distance = 0
	}
	if d.FollowFunc != nil {
		pt := d.FollowFunc()
		if isFinite32(float32(pt.X)) && isFinite32(float32(pt.Y)) {
			desired := d.Path.ClosestDistance(pt) + finiteOrZero32(d.PathOffset)
			if !d.initialized || !isFinite32(d.Smoothing) || d.Smoothing <= 0 || dt <= 0 {
				d.Distance = desired
			} else if d.Path.Closed() && total > 0 {
				diff := float32(math.Remainder(float64(desired-d.Distance), float64(total)))
				d.Distance += diff * expAlpha(d.Smoothing, dt)
			} else {
				d.Distance += (desired - d.Distance) * expAlpha(d.Smoothing, dt)
			}
		}
	} else if (isActive || d.StepWhenInactive) && dt > 0 && isFinite32(d.Speed) && d.Speed != 0 {
		d.Distance = advanceDollyDistance(d.Distance, d.Speed*d.dir*float32(dt.Seconds()), total, d.Loop, d.PingPong, &d.dir)
	}
	d.initialized = true

	if d.Path.Closed() && total > 0 {
		d.Distance = float32(math.Mod(float64(d.Distance), float64(total)))
		if d.Distance < 0 {
			d.Distance += total
		}
	} else {
		d.Distance = math3d.Clamp(d.Distance, 0, total)
	}

	pt := d.Path.PointAtDistance(d.Distance)
	pose.X = float32(pt.X)
	pose.Y = float32(pt.Y)
	if isFinite32(d.Zoom) && d.Zoom > 0 {
		pose.Zoom = d.Zoom
	}
	if d.Rotates {
		tan := d.Path.TangentAtDistance(d.Distance)
		pose.Rotation = float32(math.Atan2(float64(tan.Y), float64(tan.X))) + finiteOrZero32(d.RotationOffset)
	}
	if d.Bounds != nil {
		pose.Bounds = d.Bounds
	}
}

func (v *VirtualCamera) stepGroup2D(dt time.Duration, viewW, viewH float32, pose *Pose2D) {
	g := &v.Group2D
	var sumW float64
	var sumX, sumY float64
	var stackPos [16]core.Point
	var stackRad [16]float32
	positions := stackPos[:0]
	radii := stackRad[:0]

	for i := range g.Targets {
		t := &g.Targets[i]
		if t.Disabled || !isFinite32(t.Weight) || t.Weight < 0 {
			continue
		}
		w := t.Weight
		if w == 0 {
			w = 1
		}
		pos := t.Pos
		if t.PosFunc != nil {
			pos = t.PosFunc()
		}
		if !isFinite32(float32(pos.X)) || !isFinite32(float32(pos.Y)) {
			continue
		}
		r := max(float32(0), finiteOrZero32(t.Radius))
		sumX += float64(pos.X) * float64(w)
		sumY += float64(pos.Y) * float64(w)
		sumW += float64(w)
		positions = append(positions, pos)
		radii = append(radii, r)
	}
	if len(positions) == 0 || sumW <= 0 {
		return
	}

	cx := float32(sumX / sumW)
	cy := float32(sumY / sumW)
	pad := max(float32(0), finiteOrZero32(g.Padding))

	var halfW, halfH float32
	for i := range positions {
		r := radii[i]
		halfW = max(halfW, float32(math.Abs(float64(positions[i].X)-float64(cx)))+r)
		halfH = max(halfH, float32(math.Abs(float64(positions[i].Y)-float64(cy)))+r)
	}
	halfW += pad
	halfH += pad

	minZ := finiteOrZero32(g.MinZoom)
	if minZ <= 0 {
		minZ = 0.25
	}
	maxZ := finiteOrZero32(g.MaxZoom)
	if maxZ <= 0 {
		maxZ = 2
	}
	if minZ > maxZ {
		minZ, maxZ = maxZ, minZ
	}

	desiredZoom := maxZ
	if viewW > 0 && viewH > 0 {
		zx := maxZ
		zy := maxZ
		if halfW > 1e-4 {
			zx = viewW / (2 * halfW)
		}
		if halfH > 1e-4 {
			zy = viewH / (2 * halfH)
		}
		desiredZoom = math3d.Clamp(min(zx, zy), minZ, maxZ)
	}

	if !g.initialized || !isFinite32(g.PositionSpeed) || g.PositionSpeed <= 0 || dt <= 0 {
		g.curX, g.curY = cx, cy
	} else {
		pa := expAlpha(g.PositionSpeed, dt)
		g.curX += (cx - g.curX) * pa
		g.curY += (cy - g.curY) * pa
	}
	if !g.initialized || !isFinite32(g.ZoomSpeed) || g.ZoomSpeed <= 0 || dt <= 0 {
		g.curZoom = desiredZoom
	} else {
		za := expAlpha(g.ZoomSpeed, dt)
		g.curZoom += (desiredZoom - g.curZoom) * za
	}
	g.initialized = true

	pose.X = g.curX
	pose.Y = g.curY
	pose.Zoom = g.curZoom
	if g.Bounds != nil {
		pose.Bounds = g.Bounds
	}
}

func advanceDollyDistance(dist, delta, total float32, loop, pingPong bool, dir *float32) float32 {
	if !isFinite32(total) || total <= 0 {
		return 0
	}
	if !isFinite32(dist) {
		dist = 0
	}
	if !isFinite32(delta) {
		return math3d.Clamp(dist, 0, total)
	}
	next := dist + delta
	if !loop {
		return math3d.Clamp(next, 0, total)
	}
	if !pingPong {
		m := float32(math.Mod(float64(next), float64(total)))
		if m < 0 {
			m += total
		}
		return m
	}
	// Ping-pong reflection inside [0, total] in O(1) time.
	period := float64(total) * 2
	m := math.Mod(float64(next), period)
	if m < 0 {
		m += period
	}
	if m > float64(total) {
		*dir = -1
		return float32(period - m)
	}
	*dir = 1
	return float32(m)
}
