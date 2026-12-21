package vehicle3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// defaultColliderFriction matches physics3d's default friction on bodies,
// triangle meshes, heightfields, and voxel colliders so neutral ground yields
// a friction scale of exactly 1.0.
const defaultColliderFriction = 0.5

// SurfaceHit describes a grounded wheel contact passed to Vehicle.SurfaceResolver.
type SurfaceHit struct {
	// WheelIndex is the index into Config.Wheels.
	WheelIndex int
	// Point is the world-space contact point.
	Point physics3d.Vec3
	// Normal is the outward unit surface normal at Point.
	Normal physics3d.Vec3
	// Body is the hit rigid body, or nil for static mesh, heightfield, or voxel colliders.
	Body *physics3d.Body
	// ChildIndex is the struck compound child index on Body, or -1 for non-compound shapes and static colliders.
	ChildIndex int
	// TriMesh is the hit static triangle-mesh collider, or nil.
	TriMesh *physics3d.TriMeshCollider
	// Heightfield is the hit static heightfield collider, or nil.
	Heightfield *physics3d.HeightfieldCollider
	// Voxel is the hit static voxel collider, or nil.
	Voxel *physics3d.VoxelCollider
	// ColliderFriction is the raw friction coefficient read from the hit body, material, or static collider.
	ColliderFriction float32
}

// SurfaceProperties holds per-contact surface overrides returned by Vehicle.SurfaceResolver.
type SurfaceProperties struct {
	// FrictionScale multiplies the wheel's configured tire friction (>= 0; negative or non-finite values are clamped to 0).
	FrictionScale float32
	// RollingResistance overrides Config.RollingResistance for this contact when > 0 (0 keeps Config.RollingResistance).
	RollingResistance float32
	// MaterialIndex is copied onto Wheel.MaterialIndex for surface effects such as skidmarks, tire smoke, or audio.
	MaterialIndex int
}

// SurfaceResolver resolves per-contact grip, rolling resistance, and surface material index for a grounded wheel.
type SurfaceResolver func(hit SurfaceHit) SurfaceProperties

// DefaultSurfaceProperties returns the default surface properties derived from
// hit.ColliderFriction (scaled relative to physics3d's 0.5 default so 0.5 maps
// to FrictionScale 1.0, 0.05 maps to 0.1, and 0 maps to 0).
func DefaultSurfaceProperties(hit SurfaceHit) SurfaceProperties {
	return SurfaceProperties{
		FrictionScale: normalizedColliderFriction(hit.ColliderFriction),
	}
}

func normalizedColliderFriction(f float32) float32 {
	if !finite(f) || f <= 0 {
		return 0
	}
	return f / defaultColliderFriction
}

func rawHitFriction(hit physics3d.RaycastHit) float32 {
	var f float32 = defaultColliderFriction
	switch {
	case hit.Body != nil:
		if hit.Body.Material != nil {
			f = hit.Body.Material.Friction
		} else {
			f = hit.Body.Friction
		}
	case hit.TriMesh != nil:
		f = hit.TriMesh.Friction
	case hit.Heightfield != nil:
		f = hit.Heightfield.Friction
	case hit.Voxel != nil:
		f = hit.Voxel.Friction
	}
	if !finite(f) || f < 0 {
		return 0
	}
	return f
}

func (v *Vehicle) hasExtendedDynamics() bool {
	return (v.cfg.WheelCast != "" && v.cfg.WheelCast != WheelCastRay) ||
		len(v.cfg.AntiRollBars) > 0 ||
		v.cfg.Ackermann > 0 ||
		v.cfg.HighSpeedSteerFactor > 0 ||
		len(v.cfg.SteerCurve) > 0 ||
		v.cfg.TireCurve != nil ||
		v.cfg.Downforce > 0 ||
		v.SurfaceResolver != nil
}

// castWheel tests one wheel against world using Config.WheelCast (ray, sphere, or cylinder).
// It returns the hit, the resulting suspension length in [0, wc.RestLength], and whether ground was struck.
func (v *Vehicle) castWheel(world *physics3d.World, wc *WheelConfig, anchor, suspUp, suspDown physics3d.Vec3, chassisRot physics3d.Quat, steerAngle float32) (physics3d.RaycastHit, float32, bool) {
	switch v.cfg.WheelCast {
	case "", WheelCastRay:
		rayLen := wc.RestLength + wc.Radius
		hit, ok := v.castRay(world, anchor, anchor.Add(suspDown.Scale(rayLen)))
		if !ok {
			return physics3d.RaycastHit{}, wc.RestLength, false
		}
		return hit, clampAxis(hit.Distance-wc.Radius, 0, wc.RestLength), true

	case WheelCastSphere:
		mask := v.RayMask
		if mask == 0 {
			mask = physics3d.LayerAll
		}
		// Start slightly above the anchor (inside the ignored chassis wheel well) so
		// climbable curbs below wheel-radius height are swept from above rather than
		// triggering a T=0 vertical-face overlap at the anchor.
		startOffset := float32(wc.Radius * 0.5)
		castOrigin := anchor.Add(suspUp.Scale(startOffset))
		shape := physics3d.SphereShape(physics3d.Sphere{Radius: wc.Radius})
		delta := suspDown.Scale(wc.RestLength + startOffset)
		hit, ok := shapeCastGround(world, shape, castOrigin, physics3d.QuatIdentity(), delta, suspUp, physics3d.ShapeCastOptions{
			LayerMask:      mask,
			IgnoreBody:     v.Body,
			IgnoreTriggers: true,
		})
		if !ok {
			return physics3d.RaycastHit{}, wc.RestLength, false
		}
		return hit, clampAxis(hit.Distance-startOffset, 0, wc.RestLength), true

	case WheelCastCylinder:
		mask := v.RayMask
		if mask == 0 {
			mask = physics3d.LayerAll
		}
		width := wc.Width
		if width == 0 {
			width = max(float32(wc.Radius*0.6), float32(minWheelWidth))
		}
		halfW := float32(width * 0.5)
		startOffset := float32(wc.Radius * 0.5)
		castOrigin := anchor.Add(suspUp.Scale(startOffset))
		shape := physics3d.CylinderShape(physics3d.Cylinder{
			A:      physics3d.Vec3{X: -halfW},
			B:      physics3d.Vec3{X: halfW},
			Radius: wc.Radius,
		})
		wheelRot := chassisRot
		if steerAngle != 0 {
			wheelRot = chassisRot.Mul(physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, steerAngle)).Norm()
		}
		delta := suspDown.Scale(wc.RestLength + startOffset)
		hit, ok := shapeCastGround(world, shape, castOrigin, wheelRot, delta, suspUp, physics3d.ShapeCastOptions{
			LayerMask:      mask,
			IgnoreBody:     v.Body,
			IgnoreTriggers: true,
		})
		if !ok {
			return physics3d.RaycastHit{}, wc.RestLength, false
		}
		return hit, clampAxis(hit.Distance-startOffset, 0, wc.RestLength), true
	}
	return physics3d.RaycastHit{}, wc.RestLength, false
}

// shapeCastGround finds the earliest swept hit with an upward-facing ground normal
// (Normal · suspUp > 0.05). It uses zero-allocation ShapeCastWith on the fast path
// and falls back to ShapeCastAllWith only when a vertical side wall or overhang
// overlaps earlier than the road beneath the wheel.
func shapeCastGround(world *physics3d.World, shape physics3d.Shape, origin physics3d.Vec3, rot physics3d.Quat, delta, suspUp physics3d.Vec3, opts physics3d.ShapeCastOptions) (physics3d.RaycastHit, bool) {
	hit, ok := world.ShapeCastWith(shape, origin, rot, delta, opts)
	if !ok {
		return physics3d.RaycastHit{}, false
	}
	if hit.Normal.Dot(suspUp) > 0.05 {
		return hit, true
	}
	hits := world.ShapeCastAllWith(shape, origin, rot, delta, opts)
	for i := range hits {
		if hits[i].Normal.Dot(suspUp) > 0.05 {
			return hits[i], true
		}
	}
	return physics3d.RaycastHit{}, false
}

// resolveWheelSurface returns the effective friction multiplier, rolling resistance coefficient, and material index for a grounded wheel hit.
//
// Ground collider friction only affects tire grip when Vehicle.SurfaceResolver is set (DefaultSurfaceProperties opts in to the normalized collider friction). Without a resolver the scale stays 1, so collider friction that a scene tunes for chassis contacts (or a frictionless floor) never silently changes tire grip.
func (v *Vehicle) resolveWheelSurface(wheelIdx int, hit physics3d.RaycastHit) (frictionScale, rollingRes float32, matIndex int) {
	rollingRes = v.cfg.RollingResistance
	if v.SurfaceResolver == nil {
		return 1, rollingRes, 0
	}
	rawF := rawHitFriction(hit)
	props := v.SurfaceResolver(SurfaceHit{
		WheelIndex:       wheelIdx,
		Point:            hit.Point,
		Normal:           hit.Normal,
		Body:             hit.Body,
		ChildIndex:       hit.ChildIndex,
		TriMesh:          hit.TriMesh,
		Heightfield:      hit.Heightfield,
		Voxel:            hit.Voxel,
		ColliderFriction: rawF,
	})
	frictionScale = props.FrictionScale
	if !finite(frictionScale) || frictionScale < 0 {
		frictionScale = 0
	}
	if finite(props.RollingResistance) && props.RollingResistance > 0 {
		rollingRes = props.RollingResistance
	}
	return frictionScale, rollingRes, props.MaterialIndex
}

// applyAntiRollBars transfers roll-resisting load across each paired axle based on
// the left-right suspension compression difference, leaving symmetric bumps unaffected.
func (v *Vehicle) applyAntiRollBars() {
	bars := v.cfg.AntiRollBars
	if len(bars) == 0 {
		return
	}
	for i := range bars {
		bar := &bars[i]
		if bar.Stiffness <= 0 {
			continue
		}
		wL := &v.Wheels[bar.LeftWheel]
		wR := &v.Wheels[bar.RightWheel]
		if !wL.Contact && !wR.Contact {
			continue
		}
		wcL := &v.cfg.Wheels[bar.LeftWheel]
		wcR := &v.cfg.Wheels[bar.RightWheel]
		compL := wcL.RestLength - wL.SuspensionLength
		compR := wcR.RestLength - wR.SuspensionLength
		diff := compL - compR
		if diff == 0 {
			continue
		}
		arbForce := float32(bar.Stiffness * diff)
		if wL.Contact {
			f := wL.SuspensionForce + arbForce
			if f < 0 {
				f = 0
			}
			if wcL.MaxForce > 0 && f > wcL.MaxForce {
				f = wcL.MaxForce
			}
			wL.SuspensionForce = f
		}
		if wR.Contact {
			f := wR.SuspensionForce - arbForce
			if f < 0 {
				f = 0
			}
			if wcR.MaxForce > 0 && f > wcR.MaxForce {
				f = wcR.MaxForce
			}
			wR.SuspensionForce = f
		}
	}
}

// steerSpeedScale returns the steering angle multiplier in [0, 1] at absSpeed (m/s)
// from Config.SteerCurve or Config.HighSpeedSteerFactor.
func (v *Vehicle) steerSpeedScale(absSpeed float32) float32 {
	if curve := v.cfg.SteerCurve; len(curve) >= 2 {
		if absSpeed <= curve[0].Speed {
			return curve[0].Scale
		}
		last := len(curve) - 1
		if absSpeed >= curve[last].Speed {
			return curve[last].Scale
		}
		for i := 1; i <= last; i++ {
			if absSpeed <= curve[i].Speed {
				p0, p1 := curve[i-1], curve[i]
				t := (absSpeed - p0.Speed) / (p1.Speed - p0.Speed)
				return p0.Scale + float32(t*(p1.Scale-p0.Scale))
			}
		}
		return curve[last].Scale
	}
	if f := v.cfg.HighSpeedSteerFactor; f > 0 {
		t := clampAxis(absSpeed/v.cfg.MaxSpeed, 0, 1)
		return 1 - float32(t*(1-f))
	}
	return 1
}

// ackermannAngle computes wheel i's steering angle from the centerline steering angle steer (radians;
// positive turns left) using wheel anchor geometry blended by Config.Ackermann in [0, 1].
func (v *Vehicle) ackermannAngle(wheelIdx int, steer float32) float32 {
	strength := v.cfg.Ackermann
	if strength <= 0 || steer == 0 {
		return steer
	}
	x := v.cfg.Wheels[wheelIdx].Anchor[0]
	if x == 0 {
		return steer
	}
	absSteer := abs32(steer)
	tanSteer := float32(detmath.Tan(float64(absSteer)))
	if tanSteer <= 1e-6 {
		return steer
	}
	wheelbase := v.ackermannWheelbase[wheelIdx]
	radius := wheelbase / tanSteer
	// Positive steer turns left (turn center at -X): left wheel (x < 0) is inner (radius + x < radius).
	// Negative steer turns right (turn center at +X): right wheel (x > 0) is inner (radius - x < radius).
	var wheelRadius float32
	if steer > 0 {
		wheelRadius = radius + x
	} else {
		wheelRadius = radius - x
	}
	if wheelRadius < 0.25 {
		wheelRadius = 0.25
	}
	ackMag := float32(detmath.Atan2(float64(wheelbase), float64(wheelRadius)))
	maxAck := deg2rad(85)
	if ackMag > maxAck {
		ackMag = maxAck
	}
	ack := ackMag
	if steer < 0 {
		ack = -ackMag
	}
	return steer + float32(strength*(ack-steer))
}

// computeSlipAngle returns the wheel's lateral slip angle in radians in (-pi/2, pi/2),
// tapering smoothly to 0 below 0.25 m/s so a stationary car reports 0.
func computeSlipAngle(vf, vs float32) float32 {
	speed := hypot(vf, vs)
	if speed <= 0.05 {
		return 0
	}
	denom := max(abs32(vf), float32(0.25))
	angle := float32(detmath.Atan2(float64(vs), float64(denom)))
	if speed < 0.25 {
		angle *= (speed - 0.05) / 0.20
	}
	return angle
}

// computeSkidIntensity returns a normalized [0, 1] tire skid intensity combining
// friction-circle overload, longitudinal slip ratio, and lateral slip angle, gated by wheel motion.
func computeSkidIntensity(vf, vs, spinSpeed, radius, slipRatio, slipAngle, maxJ, preMag float32, sliding bool) float32 {
	motion := max(hypot(vf, vs), abs32(float32(spinSpeed*radius)))
	if motion <= 0.5 {
		return 0
	}
	speedGate := clampAxis((motion-0.5)/2.0, 0, 1)

	slipLong := abs32(slipRatio)
	absAngle := abs32(slipAngle)
	var slipLat float32
	if absAngle > 0.12 {
		slipLat = clampAxis((absAngle-0.12)/0.35, 0, 1)
	}
	combined := clampAxis(hypot(slipLong, slipLat), 0, 1)

	var intensity float32
	if sliding {
		var overload float32
		if maxJ > 0 && preMag > maxJ {
			overload = clampAxis((preMag-maxJ)/maxJ, 0, 1)
		} else if maxJ <= 0 && preMag > 0 {
			overload = 1
		}
		slideFloor := float32(0.25) + float32(0.75*overload)
		intensity = max(combined, slideFloor)
	} else if combined > 0.15 {
		intensity = clampAxis((combined-0.15)/0.85, 0, 1)
	}
	return clampAxis(float32(intensity*speedGate), 0, 1)
}

// evalTireCurve evaluates longitudinal and lateral grip multipliers from Config.TireCurve.
func (v *Vehicle) evalTireCurve(absLongSlip, absLatSlipRad float32) (longScale, latScale float32) {
	tc := v.cfg.TireCurve
	if tc == nil {
		return 1, 1
	}
	lPeakSlip, lPeakGrip, lSlideSlip, lSlideGrip := tc.effectiveLongitudinal()
	if absLongSlip <= lPeakSlip {
		longScale = lPeakGrip
	} else {
		u := clampAxis((absLongSlip-lPeakSlip)/(lSlideSlip-lPeakSlip), 0, 1)
		s := float32(u*u) * (3 - float32(2*u))
		longScale = lPeakGrip + float32(s*(lSlideGrip-lPeakGrip))
	}

	latPeakDeg, latPeakGrip, latSlideDeg, latSlideGrip := tc.effectiveLateral()
	latPeakRad := float32(latPeakDeg * (math.Pi / 180))
	latSlideRad := float32(latSlideDeg * (math.Pi / 180))
	if absLatSlipRad <= latPeakRad {
		latScale = latPeakGrip
	} else {
		num := absLatSlipRad - latPeakRad
		den := latSlideRad - latPeakRad
		u := clampAxis(num/den, 0, 1)
		s := float32(u*u) * (3 - float32(2*u))
		latScale = latPeakGrip + float32(s*(latSlideGrip-latPeakGrip))
	}
	return longScale, latScale
}

// applyAeroDownforce pushes the chassis along its down axis proportionally to forward speed squared.
func (v *Vehicle) applyAeroDownforce(b *physics3d.Body, fwd, down physics3d.Vec3, h float32) {
	if v.cfg.Downforce <= 0 {
		return
	}
	fwdSpeed := b.Vel.Dot(fwd)
	if fwdSpeed <= 0 {
		return
	}
	df := float32(v.cfg.Downforce * float32(fwdSpeed*fwdSpeed))
	applyAt(b, down.Scale(df*h), physics3d.Vec3{})
}
