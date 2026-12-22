package scene3d

import "github.com/nsgo-dev/nsgo-game/pkg/math3d"

const (
	// DefaultStereoEyeSeparation is the default interpupillary distance in world units (64 mm).
	DefaultStereoEyeSeparation float32 = 0.064
	// DefaultStereoFocus is the default zero-parallax convergence distance in world units (10 m).
	DefaultStereoFocus float32 = 10.0
)

// StereoCamera derives converging off-axis left and right eye Cameras from a center Camera using parallel optical axes and asymmetric frustum shifts so the zero-parallax plane lies at Focus.
type StereoCamera struct {
	// EyeSeparation is the interpupillary distance between Left and Right eyes in world units. NewStereoCamera initializes it to DefaultStereoEyeSeparation (0.064); zero produces monoscopic eyes at the center pose, and negative or non-finite values are treated as 0.
	EyeSeparation float32
	// Focus is the distance along the center camera's forward axis where left and right projections coincide with zero horizontal parallax. Non-positive or non-finite values default to DefaultStereoFocus (10.0).
	Focus float32
	// Left is the derived left-eye camera populated by Update or UpdateFromNode.
	Left *Camera
	// Right is the derived right-eye camera populated by Update or UpdateFromNode.
	Right *Camera
}

// NewStereoCamera creates a StereoCamera initialized with DefaultStereoEyeSeparation (0.064 m), DefaultStereoFocus (10 m), and allocated Left and Right cameras.
func NewStereoCamera() *StereoCamera {
	return &StereoCamera{
		EyeSeparation: DefaultStereoEyeSeparation,
		Focus:         DefaultStereoFocus,
		Left:          &Camera{},
		Right:         &Camera{},
	}
}

// Update computes the left and right eye poses and off-axis converging projections from center. Left and Right are allocated lazily if nil. Both eyes share center's orientation (parallel axes, no toe-in distortion) and are translated by -EyeSeparation/2 and +EyeSeparation/2 along center.Right(). For perspective projections, each eye's horizontal frustum tangents shift by ±(EyeSeparation/2)/Focus so points on the plane at distance Focus project to identical screen coordinates in both eyes. Orthographic center cameras shift eye positions while preserving center's projection.
func (s *StereoCamera) Update(center *Camera) {
	if s == nil || center == nil {
		return
	}
	if s.Left == nil {
		s.Left = &Camera{}
	}
	if s.Right == nil {
		s.Right = &Camera{}
	}

	eyeSep := s.EyeSeparation
	if !finite32(eyeSep) || eyeSep < 0 {
		eyeSep = 0
	}
	focus := s.Focus
	if !isFinitePos32(focus) {
		focus = DefaultStereoFocus
	}

	rot := center.Rot.Norm()
	right := rot.RotateVec3(math3d.Vec3Right())
	halfSep := eyeSep * 0.5
	offset := right.Scale(halfSep)

	s.Left.Pos = center.Pos.Sub(offset)
	s.Left.Rot = rot
	s.Left.LayerMask = center.LayerMask
	s.Left.MotionBlur = center.MotionBlur

	s.Right.Pos = center.Pos.Add(offset)
	s.Right.Rot = rot
	s.Right.LayerMask = center.LayerMask
	s.Right.MotionBlur = center.MotionBlur

	leftProj, rightProj := stereoEyeProjections(center.Projection, halfSep, focus)
	s.Left.Projection = leftProj
	s.Right.Projection = rightProj
}

// UpdateFromNode updates s using node's world-space pose (extracting translation and an orthonormal right/up/forward basis from node.WorldMatrix so parented or scaled camera nodes produce exact world-space eye separation) combined with center's projection and MotionBlur settings. If center is nil, a default perspective projection is used.
func (s *StereoCamera) UpdateFromNode(node *Node, center *Camera) {
	if s == nil || node == nil {
		return
	}
	var base Camera
	if center != nil {
		base = *center
	} else {
		base.Projection = PerspectiveProjection(math3d.DegToRad(60), 1, 0.1, 1000)
	}
	m := node.WorldMatrix()
	base.Pos = math3d.Vec3{X: m[12], Y: m[13], Z: m[14]}
	base.Rot = worldMatrixRotation(m, node.WorldTransform().Rot)
	s.Update(&base)
}

func worldMatrixRotation(m math3d.Mat4, fallback math3d.Quat) math3d.Quat {
	forward := math3d.Vec3{X: -m[8], Y: -m[9], Z: -m[10]}
	up := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	if !(forward.LenSq() > 1e-12) || !(up.LenSq() > 1e-12) {
		return fallback.Norm()
	}
	forward = forward.Norm()
	right := forward.Cross(up)
	if !(right.LenSq() > 1e-12) {
		return fallback.Norm()
	}
	right = right.Norm()
	// Preserve chirality when an ancestor applies a negative scale along X so stereo eyes stay aligned with the node's world +X axis.
	colX := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	if !(colX.Dot(right) >= 0) {
		return fallback.Norm()
	}
	orthoUp := right.Cross(forward)
	return math3d.LookRotation(forward, orthoUp).Norm()
}

func stereoEyeProjections(center Projection, halfSep, focus float32) (left, right Projection) {
	if center.HasCustomMatrix && validCustomProjectionMatrix(center.CustomMatrix) {
		left, right = center, center
		// For perspective override matrices (col2.w == -1, col3.w == 0), shifting horizontal frustum tangents by ±shift modifies col2.x by ±shift*col0.x.
		if center.CustomMatrix[11] == -1 && center.CustomMatrix[15] == 0 {
			shift := halfSep / focus
			left.CustomMatrix[8] += shift * center.CustomMatrix[0]
			right.CustomMatrix[8] -= shift * center.CustomMatrix[0]
		}
		return left, right
	}

	e := center.effective()
	if e.Kind == ProjectionOrthographic {
		return center, center
	}

	tanL, tanR, tanB, tanT := e.effectiveTangents()
	if e.ShiftX != 0 || e.ShiftY != 0 {
		s := max(tanR-tanL, tanT-tanB)
		dx, dy := e.ShiftX*s, e.ShiftY*s
		tanL += dx
		tanR += dx
		tanB += dy
		tanT += dy
	}

	shift := halfSep / focus
	base := Projection{
		Kind:       ProjectionPerspective,
		FOVY:       e.FOVY,
		Aspect:     e.Aspect,
		Near:       e.Near,
		Far:        e.Far,
		Region:     center.Region,
		Jitter:     e.Jitter,
		ReversedZ:  e.ReversedZ,
		Asymmetric: true,
		TanBottom:  tanB,
		TanTop:     tanT,
	}

	left = base
	left.TanLeft = tanL + shift
	left.TanRight = tanR + shift

	right = base
	right.TanLeft = tanL - shift
	right.TanRight = tanR - shift
	return left, right
}
