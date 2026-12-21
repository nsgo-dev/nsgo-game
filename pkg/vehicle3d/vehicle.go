package vehicle3d

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// Input is one step's driver input.
type Input struct {
	// Throttle in [-1, 1]: positive drives forward with EngineForce, negative drives backward with ReverseForce.
	Throttle float32
	// Brake in [0, 1] scales BrakeForce on brake wheels.
	Brake float32
	// Steer in [-1, 1]: positive steers right, negative left.
	Steer float32
	// Handbrake locks handbrake wheels and lowers their lateral grip to HandbrakeGrip.
	Handbrake bool
}

// clamped returns in with NaN values zeroed and every axis clamped to its documented range.
func (in Input) clamped() Input {
	return Input{
		Throttle:  clampAxis(in.Throttle, -1, 1),
		Brake:     clampAxis(in.Brake, 0, 1),
		Steer:     clampAxis(in.Steer, -1, 1),
		Handbrake: in.Handbrake,
	}
}

func clampAxis(v, lo, hi float32) float32 {
	if v != v {
		return 0
	}
	return min(max(v, lo), hi)
}

// Wheel is one wheel's configuration and the state Vehicle.Step left it in.
type Wheel struct {
	// Config is a copy of the wheel's configuration, for reading; Step uses the Vehicle's own copy, so changing it has no effect.
	Config WheelConfig
	// Contact reports whether the wheel's ray touched ground on the last step.
	Contact bool
	// ContactPoint is the world-space point where the wheel touches the ground.
	ContactPoint physics3d.Vec3
	// ContactNormal is the ground's surface normal at ContactPoint.
	ContactNormal physics3d.Vec3
	// Ground is the body under the wheel, or nil for no contact or a static triangle mesh, heightfield, or voxel collider.
	Ground *physics3d.Body
	// GroundTriMesh is the static triangle-mesh collider under the wheel, or nil.
	GroundTriMesh *physics3d.TriMeshCollider
	// GroundHeightfield is the static heightfield collider under the wheel, or nil.
	GroundHeightfield *physics3d.HeightfieldCollider
	// GroundVoxel is the static voxel collider under the wheel, or nil.
	GroundVoxel *physics3d.VoxelCollider
	// MaterialIndex is the surface material index reported by Vehicle.SurfaceResolver (0 when unset or airborne).
	MaterialIndex int
	// SuspensionLength is the current suspension length, from 0 (fully compressed) to RestLength (fully extended).
	SuspensionLength float32
	// SuspensionForce is the suspension force in newtons pushing the chassis up on the last step.
	SuspensionForce float32
	// SteerAngle is the wheel's steering angle in radians about the chassis' up axis; positive turns left.
	SteerAngle float32
	// SpinSpeed is the wheel's rolling speed in radians per second; positive rolls forward.
	SpinSpeed float32
	// SpinAngle is the accumulated rolling angle in radians, wrapped to [-π, π].
	SpinAngle float32
	// Sliding reports whether the tire force hit its friction limit on the last step, such as for skid marks or tire squeal.
	Sliding bool
	// SlipRatio is the longitudinal slip ratio in [-1, 1] (positive = wheelspin, negative = braking lockup).
	SlipRatio float32
	// SlipAngle is the lateral slip angle in radians in (-π/2, π/2).
	SlipAngle float32
	// SkidIntensity is the normalized tire skid intensity in [0, 1] for skidmarks, tire smoke, and squeal audio.
	SkidIntensity float32
	// DriveImpulse is the longitudinal drive impulse in N·s delivered to the ground by this wheel on the last step.
	// Populated when differentials, transmission, assists, track, motorcycle, or tire-curve modes are configured.
	DriveImpulse float32
}

// Vehicle is a raycast vehicle: a dynamic chassis body in a physics3d.World and the wheels that hold it up.
type Vehicle struct {
	// Body is the chassis; its Pos is the center of mass.
	Body *physics3d.Body
	// Wheels holds each wheel's state, in Config.Wheels order.
	Wheels []Wheel
	// RayMask selects the layers wheel rays hit (0 hits every layer). Trigger bodies and the chassis itself are always skipped.
	RayMask physics3d.LayerMask
	// SurfaceResolver optionally computes per-wheel surface friction scale, rolling resistance, and material index on each grounded contact. When nil, ground collider friction does not affect tire grip (scale 1) and Config.RollingResistance applies; set it to DefaultSurfaceProperties to scale grip by collider friction relative to physics3d's 0.5 default.
	SurfaceResolver SurfaceResolver

	cfg    Config
	input  Input
	steer  float32
	nDrive int
	nBrake int
	tires  []tireImpulse

	// Precomputed geometry & scratch buffers for zero-allocation extended simulation.
	wheelbase          float32
	avgFriction        float32
	avgDriveRadius     float32
	ackermannWheelbase []float32
	wheelSurfaceScale  []float32
	wheelRolling       []float32
	wheelTrack         []int8
	wheelCap           []float32
	wheelVf            []float32
	wheelVs            []float32
	wheelF             []physics3d.Vec3
	wheelSide          []physics3d.Vec3
	wheelR             []physics3d.Vec3
	wheelStopJ         []float32
	wheelSideJ         []float32
	driveJ             []float32
	escBrakeJ          []float32

	// Extended dynamic state (included in Snapshot / Restore / Checksum).
	gear            int
	rpm             float32
	clutch          float32
	shiftTimer      float32
	shiftCooldown   float32
	assistState     AssistState
	leftTrackSpeed  float32
	rightTrackSpeed float32
	leanAngle       float32
	targetLean      float32
}

// tireImpulse is one wheel's tire impulse for the current step, applied after every wheel's is computed.
type tireImpulse struct {
	long, side physics3d.Vec3
	r, rSide   physics3d.Vec3
	active     bool
}

// New validates cfg, adds the chassis to world at pos with orientation rot, and returns the Vehicle. The chassis rests on its suspension once World.Step runs; place pos about RestLength + Radius above the ground below each anchor.
func New(world *physics3d.World, cfg Config, pos physics3d.Vec3, rot physics3d.Quat) (*Vehicle, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	cfg = cloneConfig(cfg)
	body := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{
		Center:      vec(cfg.ChassisOffset),
		HalfExtents: vec(cfg.ChassisHalfExtents),
	}), pos, cfg.Mass)
	body.Rot = rot.Norm()
	body.LinearDamping = 0
	body.AngularDamping = cfg.AngularDamping
	body.Friction = 0.3
	v := &Vehicle{
		Body:   world.AddBody(body),
		cfg:    cfg,
		Wheels: make([]Wheel, len(cfg.Wheels)),
		tires:  make([]tireImpulse, len(cfg.Wheels)),
	}
	for i, wc := range cfg.Wheels {
		v.Wheels[i] = Wheel{Config: wc, SuspensionLength: wc.RestLength}
		if wc.Drive {
			v.nDrive++
		}
		if wc.Brake {
			v.nBrake++
		}
	}
	v.initExtended()
	return v, nil
}

func vec(a [3]float32) physics3d.Vec3 {
	return physics3d.Vec3{X: a[0], Y: a[1], Z: a[2]}
}

// Config returns a copy of the car's tuning, as passed to New. The tuning is fixed for the Vehicle's lifetime; to drive with different tuning, remove the chassis from the world and create a new Vehicle.
func (v *Vehicle) Config() Config {
	return cloneConfig(v.cfg)
}

// SetInput sets the input the next Step applies, clamping each axis to its range and treating NaN as 0. Input stays in effect until it is set again.
func (v *Vehicle) SetInput(in Input) {
	v.input = in.clamped()
	if v.Body.Sleeping && v.input != (Input{}) {
		v.Body.Wake()
	}
}

// Input returns the input the next Step applies.
func (v *Vehicle) Input() Input { return v.input }

// Forward returns the chassis' world-space forward axis (local -Z).
func (v *Vehicle) Forward() physics3d.Vec3 {
	return v.Body.Rot.RotateVec(physics3d.Vec3{Z: -1})
}

// Up returns the chassis' world-space up axis (local +Y).
func (v *Vehicle) Up() physics3d.Vec3 {
	return v.Body.Rot.RotateVec(physics3d.Vec3{Y: 1})
}

// Speed returns the chassis' signed speed along Forward in m/s; negative while reversing.
func (v *Vehicle) Speed() float32 {
	return v.Body.Vel.Dot(v.Forward())
}

// Grounded returns how many wheels touched the ground on the last Step.
func (v *Vehicle) Grounded() int {
	n := 0
	for i := range v.Wheels {
		if v.Wheels[i].Contact {
			n++
		}
	}
	return n
}

// Reset teleports the chassis to pos and rot, stops it, centers the steering and clears every wheel's contact, such as to respawn at a checkpoint.
func (v *Vehicle) Reset(pos physics3d.Vec3, rot physics3d.Quat) {
	b := v.Body
	b.Pos = pos
	b.Rot = rot.Norm()
	b.Vel = physics3d.Vec3{}
	b.AngVel = physics3d.Vec3{}
	b.Wake()
	v.steer = 0
	v.input = Input{}
	for i := range v.Wheels {
		w := &v.Wheels[i]
		wc := &v.cfg.Wheels[i]
		*w = Wheel{Config: *wc, SuspensionLength: wc.RestLength}
	}
	v.resetExtendedState()
}

// WheelTransform returns wheel i's world-space center and orientation, including steering and spin, for drawing its mesh. The mesh's axle is its local X axis.
func (v *Vehicle) WheelTransform(i int) (physics3d.Vec3, physics3d.Quat) {
	w := &v.Wheels[i]
	wc := &v.cfg.Wheels[i]
	rot := v.Body.Rot
	anchor := v.Body.Pos.Add(rot.RotateVec(vec(wc.Anchor)))
	center := anchor.Add(rot.RotateVec(physics3d.Vec3{Y: -w.SuspensionLength}))
	steer := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, w.SteerAngle)
	// Rolling forward (toward -Z) turns the wheel's top toward -Z, a negative rotation about +X.
	spin := physics3d.QuatFromAxisAngle(physics3d.Vec3{X: 1}, -w.SpinAngle)
	return center, rot.Mul(steer).Mul(spin).Norm()
}

// Step advances the car's steering, suspension and tires by dt and applies their impulses to the chassis (and to dynamic bodies under the wheels). Call it once per fixed step, before World.Step.
func (v *Vehicle) Step(world *physics3d.World, dt time.Duration) {
	h := float32(dt.Seconds())
	if h <= 0 {
		return
	}
	b := v.Body
	cfg := &v.cfg
	in := v.input

	rot := b.Rot
	up := rot.RotateVec(physics3d.Vec3{Y: 1})
	fwd := rot.RotateVec(physics3d.Vec3{Z: -1})
	down := up.Neg()

	// Steering eases toward the requested angle at SteerRate.
	var target float32
	switch {
	case cfg.Track != nil:
		target = 0
	case cfg.Motorcycle != nil:
		right := rot.RotateVec(physics3d.Vec3{X: 1})
		target = v.stepMotorcycleSteering(b, up, fwd, right, h, b.Vel.Dot(fwd), in)
	default:
		maxSteerRad := deg2rad(cfg.MaxSteerAngle)
		if len(cfg.SteerCurve) >= 2 || cfg.HighSpeedSteerFactor > 0 {
			maxSteerRad *= v.steerSpeedScale(abs32(b.Vel.Dot(fwd)))
		}
		target = float32(-in.Steer * maxSteerRad)
	}
	maxDelta := float32(deg2rad(cfg.SteerRate) * h)
	v.steer += clampAxis(target-v.steer, -maxDelta, maxDelta)

	// Motorcycle suspension casts along the pitch-only (unleaned) vertical while upright so leaning
	// through corners keeps round motorcycle tires in ground contact.
	suspUp := up
	suspDown := down
	if cfg.Motorcycle != nil && up.Y > 0.25 {
		worldUp := physics3d.Vec3{Y: 1}
		unleaned := worldUp.Sub(fwd.Scale(worldUp.Dot(fwd))).Norm()
		if unleaned.LenSq() > 0 {
			suspUp = unleaned
			suspDown = unleaned.Neg()
		}
	}

	// 1. Wheel casts and suspension forces.
	grounded := 0
	for i := range v.Wheels {
		w := &v.Wheels[i]
		wc := &v.cfg.Wheels[i]
		w.SteerAngle = 0
		if wc.Steer && cfg.Track == nil {
			w.SteerAngle = v.ackermannAngle(i, v.steer)
		}
		w.Sliding = false
		anchor := b.Pos.Add(rot.RotateVec(vec(wc.Anchor)))
		hit, suspLen, ok := v.castWheel(world, wc, anchor, suspUp, suspDown, rot, w.SteerAngle)
		if !ok {
			w.Contact = false
			w.Ground = nil
			w.GroundTriMesh = nil
			w.GroundHeightfield = nil
			w.GroundVoxel = nil
			w.MaterialIndex = 0
			w.ContactPoint = physics3d.Vec3{}
			w.ContactNormal = physics3d.Vec3{}
			w.SuspensionLength = wc.RestLength
			w.SuspensionForce = 0
			w.SlipRatio = 0
			w.SlipAngle = 0
			w.SkidIntensity = 0
			w.DriveImpulse = 0
			v.wheelSurfaceScale[i] = 1
			v.wheelRolling[i] = cfg.RollingResistance
			continue
		}
		grounded++
		w.Contact = true
		w.Ground = hit.Body
		w.GroundTriMesh = hit.TriMesh
		w.GroundHeightfield = hit.Heightfield
		w.GroundVoxel = hit.Voxel
		w.ContactPoint = hit.Point
		w.ContactNormal = hit.Normal
		w.SuspensionLength = suspLen
		surfScale, rollRes, matIdx := v.resolveWheelSurface(i, hit)
		v.wheelSurfaceScale[i] = surfScale
		v.wheelRolling[i] = rollRes
		w.MaterialIndex = matIdx
		compression := wc.RestLength - w.SuspensionLength
		// Positive relative speed means the anchor is moving away from the ground (extending).
		rel := pointVel(b, anchor).Sub(groundVel(w.Ground, hit.Point)).Dot(suspUp)
		force := float32(wc.Stiffness*compression) - float32(wc.Damping*rel)
		if force < 0 {
			force = 0
		}
		if wc.MaxForce > 0 && force > wc.MaxForce {
			force = wc.MaxForce
		}
		w.SuspensionForce = force
	}
	v.applyAntiRollBars()

	// Throttle (or steering on a tracked vehicle) wakes a sleeping chassis; a held brake or handbrake lets it sleep.
	if b.Sleeping && (in.Throttle != 0 || (cfg.Track != nil && in.Steer != 0)) {
		b.Wake()
	}
	if b.Sleeping {
		// A settled car with no input stays asleep; its wheel contacts above remain current for drawing.
		v.spinWheels(h)
		return
	}

	com := b.WorldCenterOfMass()
	for i := range v.Wheels {
		w := &v.Wheels[i]
		wc := &v.cfg.Wheels[i]
		if !w.Contact || w.SuspensionForce == 0 {
			continue
		}
		anchor := b.Pos.Add(rot.RotateVec(vec(wc.Anchor)))
		j := suspUp.Scale(w.SuspensionForce * h)
		applyAt(b, j, anchor.Sub(com))
		pushGround(w.Ground, j.Neg(), w.ContactPoint)
	}

	// 2. Tire forces at each contact, limited by a friction circle of Friction * load.
	speed := b.Vel.Dot(fwd)
	if v.hasExtendedFeatures() {
		v.stepExtendedTires(b, suspUp, fwd, com, h, speed, in, grounded)
		if cfg.Motorcycle != nil {
			v.applyMotorcycleLeanStabilizer(b, fwd, h, grounded)
		}
	} else {
		var drive float32
		switch {
		case in.Throttle > 0 && v.nDrive > 0:
			drive = cfg.EngineForce * in.Throttle * max(0, 1-max(speed, 0)/cfg.MaxSpeed) / float32(v.nDrive)
		case in.Throttle < 0 && v.nDrive > 0:
			drive = cfg.ReverseForce * in.Throttle * max(0, 1-max(-speed, 0)/cfg.MaxReverseSpeed) / float32(v.nDrive)
		}
		var brake float32
		if v.nBrake > 0 {
			brake = cfg.BrakeForce * in.Brake / float32(v.nBrake)
		}

		for i := range v.Wheels {
			v.tires[i] = tireImpulse{}
			w := &v.Wheels[i]
			wc := &v.cfg.Wheels[i]
			if !w.Contact {
				continue
			}
			n := w.ContactNormal
			wheelFwd := fwd
			if w.SteerAngle != 0 {
				wheelFwd = physics3d.QuatFromAxisAngle(up, w.SteerAngle).RotateVec(fwd)
			}
			f := wheelFwd.Sub(n.Scale(wheelFwd.Dot(n))).Norm()
			if f.LenSq() == 0 {
				w.SlipRatio = 0
				w.SlipAngle = 0
				w.SkidIntensity = 0
				continue
			}
			side := f.Cross(n)
			r := w.ContactPoint.Sub(com)
			vel := pointVel(b, w.ContactPoint).Sub(groundVel(w.Ground, w.ContactPoint))
			vf := vel.Dot(f)
			vs := vel.Dot(side)
			w.SpinSpeed = vf / wc.Radius
			surfScale := v.wheelSurfaceScale[i]
			var maxJ float32
			if surfScale == 1 {
				maxJ = wc.Friction * w.SuspensionForce * h
			} else {
				maxJ = float32(wc.Friction*surfScale) * w.SuspensionForce * h
			}

			// Longitudinal: drive, brakes and rolling resistance. Braking can at most stop the wheel's share of the car.
			stopJ := -vf * effMass(b, r, f) / float32(grounded)
			var jf float32
			if wc.Drive {
				jf += float32(drive * h)
			}
			locked := in.Handbrake && wc.Handbrake
			switch {
			case locked:
				jf = stopJ
				w.SpinSpeed = 0
			default:
				resist := float32(float32(v.wheelRolling[i]*w.SuspensionForce) * h)
				if wc.Brake {
					resist += float32(brake * h)
				}
				jf += towardZero(stopJ, resist)
			}

			// Lateral: cancel this wheel's share of the sideways slip.
			js := -vs * effMass(b, r, side) / float32(grounded)
			if locked {
				js *= cfg.HandbrakeGrip
			}

			preJf := jf
			preMag := hypot(jf, js)
			if preMag > maxJ {
				if preMag > 0 {
					s := maxJ / preMag
					jf *= s
					js *= s
				}
				w.Sliding = true
			}

			var slipRatio float32
			switch {
			case locked:
				if abs32(vf) > 0.5 {
					slipRatio = -1
				}
			case maxJ > 0 && abs32(preJf) > maxJ:
				excess := clampAxis((abs32(preJf)-maxJ)/abs32(preJf), 0, 1)
				if preJf > 0 {
					slipRatio = excess
				} else {
					slipRatio = -excess
				}
			case maxJ <= 0 && abs32(preJf) > 0:
				if preJf > 0 {
					slipRatio = 1
				} else {
					slipRatio = -1
				}
			}
			w.SlipRatio = slipRatio
			w.SlipAngle = computeSlipAngle(vf, vs)
			w.SkidIntensity = computeSkidIntensity(vf, vs, w.SpinSpeed, wc.Radius, slipRatio, w.SlipAngle, maxJ, preMag, w.Sliding)

			// Lateral force rolls the chassis only by RollInfluence of the contact's height below the center of mass.
			v.tires[i] = tireImpulse{
				long:   f.Scale(jf),
				side:   side.Scale(js),
				r:      r,
				rSide:  r.Sub(up.Scale(r.Dot(up) * (1 - cfg.RollInfluence))),
				active: true,
			}
		}
		// Every wheel's impulse is computed from the same chassis state and applied afterwards, so the result does not depend on wheel order and a symmetric car drives straight.
		v.applyTireImpulses(b)
	}

	// 3. Aerodynamic drag and downforce.
	if cfg.Drag > 0 {
		vl := b.Vel.Len()
		if vl > 0 {
			// Never reverse the velocity within one step.
			j := min(cfg.Drag*vl*vl*h, vl*cfg.Mass)
			applyAt(b, b.Vel.Scale(-j/vl), physics3d.Vec3{})
		}
	}
	v.applyAeroDownforce(b, fwd, down, h)

	v.spinWheels(h)
}

// spinWheels advances each wheel's rolling angle; airborne wheels keep spinning and slowly coast down.
func (v *Vehicle) spinWheels(h float32) {
	isTrack := v.cfg.Track != nil
	for i := range v.Wheels {
		w := &v.Wheels[i]
		wc := &v.cfg.Wheels[i]
		if !w.Contact && !(isTrack && v.wheelTrack[i] != 0) {
			w.SpinSpeed *= 1 / (1 + h)
		}
		if !isTrack && v.input.Handbrake && wc.Handbrake {
			w.SpinSpeed = 0
		}
		w.SpinAngle = float32(math.Remainder(float64(w.SpinAngle+float32(w.SpinSpeed*h)), 2*math.Pi))
	}
}

// castRay returns the closest hit between from and to, skipping the chassis and trigger bodies.
func (v *Vehicle) castRay(world *physics3d.World, from, to physics3d.Vec3) (physics3d.RaycastHit, bool) {
	mask := v.RayMask
	if mask == 0 {
		mask = physics3d.LayerAll
	}
	chassis := v.Body
	return world.RaycastFirstLayerFilter(from, to, mask, func(hit physics3d.RaycastHit) bool {
		return hit.Body == nil || (hit.Body != chassis && !hit.Body.IsTrigger)
	})
}

// pointVel returns the velocity of the point p fixed to body b.
func pointVel(b *physics3d.Body, p physics3d.Vec3) physics3d.Vec3 {
	return b.Vel.Add(b.AngVel.Cross(p.Sub(b.WorldCenterOfMass())))
}

// groundVel returns the velocity of the ground at p, zero for static colliders.
func groundVel(g *physics3d.Body, p physics3d.Vec3) physics3d.Vec3 {
	if g == nil || g.Static {
		return physics3d.Vec3{}
	}
	return pointVel(g, p)
}

// effMass returns the effective mass of b along unit direction d at offset r from its center of mass.
func effMass(b *physics3d.Body, r, d physics3d.Vec3) float32 {
	if b.Static || b.Kinematic || b.Sleeping {
		return 0
	}
	invT := b.WorldInvInertiaTensor()
	k := b.InvMass + invT.QuadForm(r.Cross(d))
	if k <= 0 {
		return 0
	}
	return 1 / k
}

// applyAt adds impulse j at offset r from b's center of mass. It changes velocities directly instead of calling Body.ApplyImpulse so the suspension does not wake a settled car every step.
func applyAt(b *physics3d.Body, j, r physics3d.Vec3) {
	if b.Static || b.Kinematic || b.Sleeping {
		return
	}
	if b.InvMass > 0 {
		b.Vel = b.Vel.Add(j.Scale(b.InvMass))
	}
	if invT := b.WorldInvInertiaTensor(); !invT.IsZero() {
		b.AngVel = b.AngVel.Add(invT.MulVec(r.Cross(j)))
	}
}

// pushGround applies the reaction impulse j at p to a dynamic ground body, waking it.
func pushGround(g *physics3d.Body, j, p physics3d.Vec3) {
	if g == nil || g.Static || g.Kinematic {
		return
	}
	g.ApplyImpulseAtPoint(j, p)
}

// towardZero returns the impulse that moves toward stop without overshooting it, limited to magnitude limit.
func towardZero(stop, limit float32) float32 {
	if stop > 0 {
		return min(stop, limit)
	}
	return max(stop, -limit)
}

func hypot(a, b float32) float32 {
	return float32(math.Sqrt(float64(float32(a*a) + float32(b*b))))
}

func deg2rad(d float32) float32 {
	return float32(d * (math.Pi / 180))
}
