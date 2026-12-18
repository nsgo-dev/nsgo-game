package camera

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// Dimension identifies whether a VirtualCamera or Director operates in 2D or 3D.
type Dimension uint8

const (
	// Dim3D drives a scene3d.Camera pose (Pos, Rot, Projection).
	Dim3D Dimension = iota
	// Dim2D drives a 2D Pose2D / tilemap.Camera (X, Y, Zoom, Rotation, Bounds).
	Dim2D
)

// String returns "3d" or "2d".
func (d Dimension) String() string {
	if d == Dim2D {
		return "2d"
	}
	return "3d"
}

// Pose2D is one evaluated 2D camera pose written into a tilemap.Camera.
type Pose2D struct {
	X        float32
	Y        float32
	Zoom     float32
	Rotation float32
	Bounds   *core.Bounds
}

// effectiveZoom returns p.Zoom, or 1 when non-positive or non-finite.
func (p Pose2D) effectiveZoom() float32 {
	if !isFinite32(p.Zoom) || p.Zoom <= 0 {
		return 1
	}
	return p.Zoom
}

// Lerp interpolates from p (t=0) to b (t=1): X, Y and Zoom interpolate linearly, Rotation turns along the shortest arc across ±π, and Bounds takes b's bounds once t >= 1 (holding p's for t < 1 when bounds differ, or clamping smoothly when both share bounds).
func (p Pose2D) Lerp(b Pose2D, t float32) Pose2D {
	u := float64(clampUnit32(t))
	za := float64(p.effectiveZoom())
	zb := float64(b.effectiveZoom())
	rotA := float64(finiteOrZero32(p.Rotation))
	rotB := float64(finiteOrZero32(b.Rotation))
	diff := math.Remainder(rotB-rotA, 2*math.Pi)
	bounds := p.Bounds
	if t >= 1 || bounds == nil {
		bounds = b.Bounds
	}
	return Pose2D{
		X:        float32(float64(finiteOrZero32(p.X)) + (float64(finiteOrZero32(b.X))-float64(finiteOrZero32(p.X)))*u),
		Y:        float32(float64(finiteOrZero32(p.Y)) + (float64(finiteOrZero32(b.Y))-float64(finiteOrZero32(p.Y)))*u),
		Zoom:     float32(za + (zb-za)*u),
		Rotation: float32(math.Remainder(rotA+diff*u, 2*math.Pi)),
		Bounds:   bounds,
	}
}

// Apply writes p into cam when cam is non-nil.
func (p Pose2D) Apply(cam *tilemap.Camera) {
	if cam == nil {
		return
	}
	cam.X = finiteOrZero32(p.X)
	cam.Y = finiteOrZero32(p.Y)
	cam.Zoom = p.effectiveZoom()
	cam.Rotation = finiteOrZero32(p.Rotation)
	if p.Bounds != nil {
		b := *p.Bounds
		cam.Bounds = &b
	}
}

func pose2DFromCamera(cam *tilemap.Camera) Pose2D {
	if cam == nil {
		return Pose2D{Zoom: 1}
	}
	z := cam.Zoom
	if !isFinite32(z) || z <= 0 {
		z = 1
	}
	var b *core.Bounds
	if cam.Bounds != nil {
		cp := *cam.Bounds
		b = &cp
	}
	return Pose2D{
		X:        finiteOrZero32(cam.X),
		Y:        finiteOrZero32(cam.Y),
		Zoom:     z,
		Rotation: finiteOrZero32(cam.Rotation),
		Bounds:   b,
	}
}

func isFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func isFinite64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFiniteVec3(v math3d.Vec3) bool {
	return isFinite32(v.X) && isFinite32(v.Y) && isFinite32(v.Z)
}

func isFiniteQuat(q math3d.Quat) bool {
	return isFinite32(q.X) && isFinite32(q.Y) && isFinite32(q.Z) && isFinite32(q.W)
}

func finiteQuatOrIdentity(q math3d.Quat) math3d.Quat {
	if !isFiniteQuat(q) || q.LenSq() < 1e-12 {
		return math3d.QuatIdentity()
	}
	return q.Norm()
}

func finiteOrZero32(v float32) float32 {
	if !isFinite32(v) {
		return 0
	}
	return v
}

func finiteVec3OrZero(v math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: finiteOrZero32(v.X),
		Y: finiteOrZero32(v.Y),
		Z: finiteOrZero32(v.Z),
	}
}

func clampUnit32(t float32) float32 {
	if !isFinite32(t) || t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t
}

func expAlpha(rate float32, dt time.Duration) float32 {
	if dt <= 0 {
		return 0
	}
	dtSec := dt.Seconds()
	if !isFinite64(dtSec) || dtSec <= 0 {
		return 0
	}
	r := float64(rate)
	if math.IsNaN(r) || math.IsInf(r, -1) {
		return 0
	}
	if r <= 0 || math.IsInf(r, 1) {
		return 1
	}
	arg := -r * dtSec
	if arg < -700 {
		return 1
	}
	return float32(1 - math.Exp(arg))
}
