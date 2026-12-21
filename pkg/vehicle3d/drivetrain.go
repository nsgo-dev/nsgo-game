package vehicle3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// AssistState reports which electronic driver assists intervened on the last Vehicle.Step.
type AssistState struct {
	// ABSActive reports whether ABS modulated braking on at least one wheel on the last step.
	ABSActive bool `json:"absActive,omitempty"`
	// TCSActive reports whether TCS reduced drive torque on at least one wheel on the last step.
	TCSActive bool `json:"tcsActive,omitempty"`
	// ESCActive reports whether ESC applied stabilizing differential braking on the last step.
	ESCActive bool `json:"escActive,omitempty"`
	// TCSCut is the peak drive-torque cut fraction in [0, 1] applied by TCS on the last step.
	TCSCut float32 `json:"tcsCut,omitempty"`
	// ESCYawError is the chassis yaw-rate error (actual minus target) in rad/s measured by ESC on the last step.
	ESCYawError float32 `json:"escYawError,omitempty"`
}

func (v *Vehicle) hasDrivetrainFeatures() bool {
	return len(v.cfg.Differentials) > 0 ||
		v.cfg.Transmission != nil ||
		v.cfg.Assists != nil ||
		v.cfg.Track != nil ||
		v.cfg.Motorcycle != nil
}

func (v *Vehicle) hasExtendedFeatures() bool {
	return v.hasDrivetrainFeatures() || v.cfg.TireCurve != nil
}

// Gear returns the current transmission gear (-1 for reverse, 0 for neutral, 1..N for forward gears).
// It returns 0 when Config.Transmission is nil.
func (v *Vehicle) Gear() int { return v.gear }

// EngineRPM returns the current engine speed in revolutions per minute, or 0 when Config.Transmission is nil.
func (v *Vehicle) EngineRPM() float32 { return v.rpm }

// Clutch returns the current clutch engagement in [0, 1] (0 while shifting, 1 when engaged).
func (v *Vehicle) Clutch() float32 { return v.clutch }

// Shifting reports whether the transmission is currently in the middle of a gear change.
func (v *Vehicle) Shifting() bool { return v.shiftTimer > 0 }

// Assists returns the electronic assist activity recorded on the last Step.
func (v *Vehicle) Assists() AssistState { return v.assistState }

// TrackSpeeds returns the coupled left and right track belt angular velocities in rad/s.
// Both are 0 when Config.Track is nil.
func (v *Vehicle) TrackSpeeds() (left, right float32) { return v.leftTrackSpeed, v.rightTrackSpeed }

// LeanAngle returns the motorcycle's current roll/lean angle in radians (positive leans right).
func (v *Vehicle) LeanAngle() float32 { return v.leanAngle }

// TargetLeanAngle returns the motorcycle controller's smoothed target lean angle in radians (positive leans right).
func (v *Vehicle) TargetLeanAngle() float32 { return v.targetLean }

// SetGear selects a gear directly (-1 for reverse, 0 for neutral, 1..len(GearRatios) for forward).
// It returns false when Config.Transmission is nil or gear is out of range.
func (v *Vehicle) SetGear(gear int) bool {
	tr := v.cfg.Transmission
	if tr == nil || gear < -1 || gear > len(tr.GearRatios) {
		return false
	}
	if gear != v.gear {
		v.gear = gear
		v.shiftTimer = tr.ShiftTime
		v.shiftCooldown = tr.ShiftCooldown
		if v.shiftTimer > 0 {
			v.clutch = 0
		} else {
			v.clutch = 1
		}
	}
	return true
}

// ShiftUp advances the transmission by one gear up to the highest forward gear.
// It returns false when Config.Transmission is nil or already in top gear.
func (v *Vehicle) ShiftUp() bool {
	if v.cfg.Transmission == nil || v.gear >= len(v.cfg.Transmission.GearRatios) {
		return false
	}
	return v.SetGear(v.gear + 1)
}

// ShiftDown lowers the transmission by one gear down to reverse (-1).
// It returns false when Config.Transmission is nil or already in reverse.
func (v *Vehicle) ShiftDown() bool {
	if v.cfg.Transmission == nil || v.gear <= -1 {
		return false
	}
	return v.SetGear(v.gear - 1)
}

func (v *Vehicle) initExtended() {
	n := len(v.cfg.Wheels)
	v.wheelCap = make([]float32, n)
	v.wheelVf = make([]float32, n)
	v.wheelVs = make([]float32, n)
	v.wheelF = make([]physics3d.Vec3, n)
	v.wheelSide = make([]physics3d.Vec3, n)
	v.wheelR = make([]physics3d.Vec3, n)
	v.wheelStopJ = make([]float32, n)
	v.wheelSideJ = make([]float32, n)
	v.driveJ = make([]float32, n)
	v.escBrakeJ = make([]float32, n)
	v.wheelTrack = make([]int8, n)
	v.wheelSurfaceScale = make([]float32, n)
	v.wheelRolling = make([]float32, n)
	v.ackermannWheelbase = make([]float32, n)

	var minZ, maxZ float32
	var fricSum float32
	var driveRadiusSum float32
	driveRadiusCount := 0
	var nonSteerZSum, allZSum float32
	nonSteerCount := 0

	if v.cfg.Track != nil {
		for _, idx := range v.cfg.Track.LeftWheels {
			v.wheelTrack[idx] = -1
		}
		for _, idx := range v.cfg.Track.RightWheels {
			v.wheelTrack[idx] = 1
		}
	}

	for i := range v.cfg.Wheels {
		wc := &v.cfg.Wheels[i]
		v.wheelSurfaceScale[i] = 1
		v.wheelRolling[i] = v.cfg.RollingResistance
		z := wc.Anchor[2]
		allZSum += z
		if !wc.Steer {
			nonSteerZSum += z
			nonSteerCount++
		}
		if i == 0 || z < minZ {
			minZ = z
		}
		if i == 0 || z > maxZ {
			maxZ = z
		}
		fricSum += wc.Friction
		if v.isDrivenWheel(i) {
			driveRadiusSum += wc.Radius
			driveRadiusCount++
		}
	}
	v.wheelbase = maxZ - minZ
	if v.wheelbase < 0.25 {
		v.wheelbase = 2.0
	}
	var refZ float32
	if nonSteerCount > 0 {
		refZ = nonSteerZSum / float32(nonSteerCount)
	} else if n > 0 {
		refZ = allZSum / float32(n)
	}
	for i := range v.cfg.Wheels {
		dz := abs32(refZ - v.cfg.Wheels[i].Anchor[2])
		if dz < 0.25 {
			dz = v.wheelbase
		}
		v.ackermannWheelbase[i] = dz
	}
	if n > 0 {
		v.avgFriction = fricSum / float32(n)
	}
	if v.avgFriction <= 0 {
		v.avgFriction = 1.0
	}
	if driveRadiusCount > 0 {
		v.avgDriveRadius = driveRadiusSum / float32(driveRadiusCount)
	} else {
		v.avgDriveRadius = v.cfg.Wheels[0].Radius
	}
	v.resetExtendedState()
}

func (v *Vehicle) resetExtendedState() {
	v.shiftTimer = 0
	v.shiftCooldown = 0
	v.assistState = AssistState{}
	v.leftTrackSpeed = 0
	v.rightTrackSpeed = 0
	v.leanAngle = 0
	v.targetLean = 0
	if tr := v.cfg.Transmission; tr != nil {
		v.gear = 1
		v.rpm = tr.MinRPM
		v.clutch = 1
	} else {
		v.gear = 0
		v.rpm = 0
		v.clutch = 1
	}
}

func abs32(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

// stepTransmission advances shifting, clutch engagement, and engine RPM, returning the total longitudinal drive force (N)
// and an optional auto-brake fraction in [0, 1] when reverse throttle is requested while still moving forward in auto mode.
func (v *Vehicle) stepTransmission(h, speed float32, in Input) (totalDriveForce float32, autoBrake float32) {
	tr := v.cfg.Transmission
	if tr == nil {
		return 0, 0
	}
	if v.shiftCooldown > 0 {
		v.shiftCooldown -= h
		if v.shiftCooldown < 0 {
			v.shiftCooldown = 0
		}
	}
	if v.shiftTimer > 0 {
		v.shiftTimer -= h
		if v.shiftTimer <= 0 {
			v.shiftTimer = 0
			v.clutch = 1
		} else {
			v.clutch = 0
		}
	} else {
		v.clutch = 1
	}

	// Estimate driven wheel angular velocity from grounded driven wheels (or speed/radius fallback).
	var wheelRadSum float32
	wheelRadCount := 0
	for i := range v.Wheels {
		w := &v.Wheels[i]
		if !w.Contact {
			continue
		}
		if v.isDrivenWheel(i) {
			wheelRadSum += v.wheelVf[i] / v.cfg.Wheels[i].Radius
			wheelRadCount++
		}
	}
	var avgWheelRad float32
	if wheelRadCount > 0 {
		avgWheelRad = wheelRadSum / float32(wheelRadCount)
	} else {
		avgWheelRad = speed / v.avgDriveRadius
	}

	autoMode := tr.Mode == "" || tr.Mode == TransmissionAuto
	revRatio := tr.ReverseRatio
	if revRatio == 0 {
		revRatio = tr.GearRatios[0]
	}

	// Compute current gear ratio (negative in reverse, 0 in neutral).
	gearRatio := func(g int) float32 {
		switch {
		case g > 0 && g <= len(tr.GearRatios):
			return tr.GearRatios[g-1] * tr.FinalDrive
		case g == -1:
			return -revRatio * tr.FinalDrive
		default:
			return 0
		}
	}

	ratio := gearRatio(v.gear)
	const radSToRPM = float32(60.0 / (2.0 * math.Pi))
	coupledRPM := float32(avgWheelRad*ratio) * radSToRPM
	if coupledRPM < 0 {
		coupledRPM = 0
	}

	// Update engine RPM.
	thrMag := abs32(in.Throttle)
	rpmSpan := tr.MaxRPM - tr.MinRPM
	var targetRPM float32
	if v.gear == 0 || v.clutch == 0 {
		// Disengaged: free-rev lightly with throttle or settle toward target gear speed.
		if v.gear != 0 && coupledRPM > tr.MinRPM {
			targetRPM = coupledRPM
		} else {
			targetRPM = tr.MinRPM + float32(thrMag*float32(0.5*rpmSpan))
		}
		blend := min(float32(1), h*10)
		v.rpm += float32(blend * (targetRPM - v.rpm))
	} else {
		// Launch clutch slip near idle when throttle is applied from standstill.
		launchRPM := tr.MinRPM + float32(thrMag*float32(0.18*rpmSpan))
		if coupledRPM > launchRPM {
			v.rpm = coupledRPM
		} else {
			blend := min(float32(1), h*12)
			v.rpm += float32(blend * (launchRPM - v.rpm))
		}
	}
	v.rpm = clampAxis(v.rpm, tr.MinRPM, tr.MaxRPM)

	// Auto-brake applies whenever opposing throttle is held at speed in auto mode, even during shift timers/cooldown.
	if autoMode {
		switch {
		case in.Throttle < -0.05 && speed > 0.5 && v.gear > 0:
			autoBrake = clampAxis(-in.Throttle, 0, 1)
		case in.Throttle > 0.05 && speed < -0.5 && v.gear < 0:
			autoBrake = clampAxis(in.Throttle, 0, 1)
		}
	}

	// Automatic shifting with hysteresis and shift cooldown.
	if autoMode && v.shiftTimer == 0 && v.shiftCooldown == 0 {
		upRPM, downRPM := tr.effectiveShiftRPMs()
		nextGear := v.gear

		switch {
		case in.Throttle < -0.05 && speed <= 0.5 && v.gear >= 0:
			nextGear = -1
		case in.Throttle < -0.05 && speed > 0.5 && v.gear > 0:
			// Slow down first before engaging reverse (autoBrake already set above).
		case in.Throttle > 0.05 && speed >= -0.5 && v.gear <= 0:
			nextGear = 1
		case in.Throttle > 0.05 && speed < -0.5 && v.gear < 0:
			// Slow down first before engaging forward (autoBrake already set above).
		case v.gear >= 1:
			// Check upshift first, then downshift.
			shouldUp := false
			if v.gear < len(tr.GearRatios) && in.Throttle > 0.05 {
				if len(tr.ShiftUpSpeed) > 0 {
					shouldUp = speed >= tr.ShiftUpSpeed[v.gear-1]
				} else {
					shouldUp = v.rpm >= upRPM
				}
			}
			shouldDown := false
			if !shouldUp && v.gear > 1 && v.gear <= len(tr.GearRatios) {
				if len(tr.ShiftDownSpeed) > 0 {
					shouldDown = speed <= tr.ShiftDownSpeed[v.gear-2]
				} else {
					shouldDown = v.rpm <= downRPM
				}
			}
			if shouldUp {
				nextGear = v.gear + 1
			} else if shouldDown {
				nextGear = v.gear - 1
			}
		}

		if nextGear != v.gear {
			v.gear = nextGear
			v.shiftTimer = tr.ShiftTime
			v.shiftCooldown = tr.ShiftCooldown
			if v.shiftTimer > 0 {
				v.clutch = 0
			} else {
				v.clutch = 1
			}
			ratio = gearRatio(v.gear)
			// Recompute instantaneous coupled RPM when shift completes immediately (ShiftTime == 0)
			// so both EngineRPM and the rev limiter below use the new gear on this step.
			if v.clutch > 0 && ratio != 0 {
				newCoupled := float32(avgWheelRad*ratio) * radSToRPM
				if newCoupled < 0 {
					newCoupled = 0
				}
				coupledRPM = newCoupled
				v.rpm = clampAxis(max(newCoupled, tr.MinRPM), tr.MinRPM, tr.MaxRPM)
			} else {
				coupledRPM = 0
			}
		}
	}

	// Determine effective throttle for current gear direction.
	var effThrottle float32
	switch {
	case v.gear > 0 && in.Throttle > 0:
		effThrottle = in.Throttle
	case v.gear == -1 && in.Throttle < 0:
		effThrottle = -in.Throttle
	default:
		return 0, autoBrake
	}
	if v.clutch == 0 || ratio == 0 {
		return 0, autoBrake
	}

	// Soft rev limiter near MaxRPM so top gear caps cleanly instead of accelerating without bound.
	limiter := float32(1)
	if coupledRPM >= tr.MaxRPM {
		limiter = 0
	} else if limStart := tr.MinRPM + float32(0.95*rpmSpan); coupledRPM > limStart {
		limiter = clampAxis((tr.MaxRPM-coupledRPM)/(tr.MaxRPM-limStart), 0, 1)
	}

	eff := tr.Efficiency
	if eff == 0 {
		eff = 0.85
	}
	torqueNm := v.torqueAtRPM(tr, v.rpm, eff)
	wheelTorque := torqueNm * effThrottle * v.clutch * eff * limiter * ratio
	return wheelTorque / v.avgDriveRadius, autoBrake
}

func (v *Vehicle) torqueAtRPM(tr *TransmissionConfig, rpm, eff float32) float32 {
	if len(tr.TorqueCurve) >= 2 {
		c := tr.TorqueCurve
		if rpm <= c[0].RPM {
			return c[0].Torque
		}
		last := len(c) - 1
		if rpm >= c[last].RPM {
			return c[last].Torque
		}
		for i := 1; i <= last; i++ {
			if rpm <= c[i].RPM {
				p0, p1 := c[i-1], c[i]
				t := (rpm - p0.RPM) / (p1.RPM - p0.RPM)
				return p0.Torque + float32(t*(p1.Torque-p0.Torque))
			}
		}
		return c[last].Torque
	}
	peak := tr.PeakTorque
	if peak == 0 {
		firstRatio := tr.GearRatios[0] * tr.FinalDrive * eff
		if firstRatio > 0 {
			peak = (v.cfg.EngineForce * v.avgDriveRadius) / firstRatio
		}
	}
	// Smooth synthetic bell curve peaking at 65% of RPM band, 0.72 at idle, 0.85 at redline.
	u := clampAxis((rpm-tr.MinRPM)/(tr.MaxRPM-tr.MinRPM), 0, 1)
	d := u - 0.65
	scale := 1.0 - float32(0.65*float32(d*d))
	return peak * scale
}

func (v *Vehicle) isDrivenWheel(i int) bool {
	if v.cfg.Track != nil {
		return v.wheelTrack[i] != 0
	}
	if len(v.cfg.Differentials) > 0 {
		for j := range v.cfg.Differentials {
			if v.cfg.Differentials[j].LeftWheel == i || v.cfg.Differentials[j].RightWheel == i {
				return true
			}
		}
		return false
	}
	return v.cfg.Wheels[i].Drive
}

func (v *Vehicle) peakLongCap(baseCap float32) float32 {
	if v.cfg.TireCurve == nil {
		return baseCap
	}
	_, peakGrip, _, _ := v.cfg.TireCurve.effectiveLongitudinal()
	return float32(baseCap * peakGrip)
}

// distributeDifferentials splits totalDriveJ across Config.Differentials according to each differential's
// TorqueSplit and open / limited-slip (LSD) / locked locking rule.
func (v *Vehicle) distributeDifferentials(totalDriveJ float32) {
	diffs := v.cfg.Differentials
	for i := range v.driveJ {
		v.driveJ[i] = 0
	}
	if totalDriveJ == 0 {
		return
	}
	var totalSplit float32
	for i := range diffs {
		totalSplit += diffs[i].TorqueSplit
	}
	invN := float32(1) / float32(len(diffs))
	for i := range diffs {
		d := &diffs[i]
		var frac float32
		if totalSplit > 0 {
			frac = d.TorqueSplit / totalSplit
		} else {
			frac = invN
		}
		axleJ := totalDriveJ * frac
		if axleJ == 0 {
			continue
		}
		sign := float32(1)
		absAxle := axleJ
		if axleJ < 0 {
			sign = -1
			absAxle = -axleJ
		}
		capL := v.peakLongCap(v.wheelCap[d.LeftWheel])
		capR := v.peakLongCap(v.wheelCap[d.RightWheel])
		half := absAxle * 0.5

		var jL, jR float32
		switch {
		case d.Locked:
			// Locked spool: torque flows freely to whichever wheel has traction.
			jL, jR = half, half
			if half > capL && half <= capR {
				jL = capL
				jR = absAxle - capL
			} else if half > capR && half <= capL {
				jR = capR
				jL = absAxle - capR
			}
		case d.LimitedSlipRatio > 1:
			// Torque-biasing LSD: high-grip wheel can receive up to LimitedSlipRatio * low-grip capacity.
			bias := d.LimitedSlipRatio
			jL, jR = half, half
			if capL < half && capL < capR {
				jR = min(absAxle-capL, float32(bias*capL))
				// Low-grip wheel still sees half (clamped to capL at contact) so it exhibits partial slip.
				jL = half
			} else if capR < half && capR < capL {
				jL = min(absAxle-capR, float32(bias*capR))
				jR = half
			}
		default:
			// Open differential: spider gears equalize torque, capping the high-grip wheel at the low-grip wheel's reaction.
			jL, jR = half, half
			if capL < half && capL < capR {
				jR = capL
				jL = half
			} else if capR < half && capR < capL {
				jL = capR
				jR = half
			}
		}
		v.driveJ[d.LeftWheel] = sign * jL
		v.driveJ[d.RightWheel] = sign * jR
	}
}

// stepMotorcycleSteering computes speed-limited and counter-steered steering target for a motorcycle,
// and updates leanAngle and targetLean from the chassis orientation and speed.
func (v *Vehicle) stepMotorcycleSteering(b *physics3d.Body, up, fwd, right physics3d.Vec3, h, speed float32, in Input) float32 {
	mc := v.cfg.Motorcycle
	worldUp := physics3d.Vec3{Y: 1}
	// Positive leanAngle means leaned right (chassis right points downward, -right.Dot(worldUp) > 0).
	v.leanAngle = float32(detmath.Atan2(float64(-right.Dot(worldUp)), float64(up.Dot(worldUp))))

	maxLeanDeg := mc.MaxLeanAngle
	if maxLeanDeg == 0 {
		maxLeanDeg = 45
	}
	maxLeanRad := deg2rad(maxLeanDeg)
	csSpeed := mc.CounterSteerSpeed
	if csSpeed == 0 {
		csSpeed = 5.0
	}
	csGain := mc.CounterSteerGain
	if csGain == 0 {
		csGain = 0.25
	}
	minSteerFactor := mc.MinSteerFactor
	if minSteerFactor == 0 {
		minSteerFactor = 0.25
	}
	smoothing := mc.LeanSmoothing
	if smoothing == 0 {
		smoothing = 0.12
	}

	// Speed-attenuated maximum steering angle keeps high-speed turns stable.
	absSpeed := abs32(speed)
	speedAtten := float32(1)
	if absSpeed > csSpeed {
		// Smoothly taper from 1 at csSpeed toward minSteerFactor at high speed.
		t := clampAxis((absSpeed-csSpeed)/(csSpeed*4), 0, 1)
		speedAtten = 1 - float32(t*(1-minSteerFactor))
	}
	maxSteerRad := deg2rad(v.cfg.MaxSteerAngle)
	effMaxSteer := maxSteerRad * speedAtten

	// Desired target lean scales up smoothly from 0 at standstill using centrifugal balance.
	var desiredLean float32
	if speed > 0.5 && in.Steer != 0 {
		// Steady-state balance tan(lean) = v^2 * tan(effSteer) / (g * L).
		turnSteer := abs32(in.Steer) * effMaxSteer
		tanSteer := float32(detmath.Tan(float64(turnSteer)))
		centrifugal := (float32(speed*speed) * tanSteer) / float32(9.81*v.wheelbase)
		leanMag := float32(detmath.Atan(float64(centrifugal)))
		if leanMag > maxLeanRad {
			leanMag = maxLeanRad
		}
		if in.Steer > 0 {
			desiredLean = leanMag
		} else {
			desiredLean = -leanMag
		}
	}
	alpha := min(float32(1), h/max(smoothing, h))
	v.targetLean += float32(alpha * (desiredLean - v.targetLean))

	// Direct steer target (-in.Steer turns right with negative SteerAngle) plus brief outward counter-steer
	// while transitioning into a lean at speed.
	steerCmd := float32(-in.Steer * effMaxSteer)
	if speed >= csSpeed {
		leanErr := v.targetLean - v.leanAngle
		speedBlend := clampAxis((speed-csSpeed)/max(csSpeed, 1), 0, 1)
		counterOffset := clampAxis(float32(float32(leanErr*csGain)*speedBlend), -effMaxSteer*0.5, effMaxSteer*0.5)
		steerCmd = clampAxis(steerCmd+counterOffset, -maxSteerRad, maxSteerRad)
	}
	return steerCmd
}

// applyMotorcycleLeanStabilizer applies a PD roll torque about the chassis forward axis to hold targetLean.
func (v *Vehicle) applyMotorcycleLeanStabilizer(b *physics3d.Body, fwd physics3d.Vec3, h float32, grounded int) {
	if grounded == 0 || b.Static || b.Kinematic || b.Sleeping {
		return
	}
	invT := b.WorldInvInertiaTensor()
	invRollI := invT.QuadForm(fwd)
	if invRollI <= 0 {
		return
	}
	rollI := 1 / invRollI
	mc := v.cfg.Motorcycle
	kP := mc.LeanSpring
	if kP == 0 {
		// Natural frequency ~14 rad/s scales cleanly with any chassis mass/inertia.
		kP = rollI * 196
	}
	kD := mc.LeanDamping
	if kD == 0 {
		// Near-critical damping (zeta ~0.9).
		kD = rollI * 25
	}
	leanRate := b.AngVel.Dot(fwd)
	leanErr := v.targetLean - v.leanAngle
	torque := float32(kP*leanErr) - float32(kD*leanRate)
	angImpulse := fwd.Scale(torque * h)
	dOmega := invT.MulVec(angImpulse)
	// Clamp single-step roll velocity correction for numerical stability on large dt.
	maxDOmega := float32(15.0)
	if dLen := dOmega.Len(); dLen > maxDOmega {
		dOmega = dOmega.Scale(maxDOmega / dLen)
	}
	b.AngVel = b.AngVel.Add(dOmega)
}

// stepExtendedTires runs the extended tire, differential, transmission, assist, and track/motorcycle pipeline.
func (v *Vehicle) stepExtendedTires(b *physics3d.Body, up, fwd, com physics3d.Vec3, h, speed float32, in Input, grounded int) {
	cfg := &v.cfg
	v.assistState = AssistState{}

	// Pass 1: per-wheel contact kinematics and traction capacity.
	for i := range v.Wheels {
		v.tires[i] = tireImpulse{}
		v.wheelF[i] = physics3d.Vec3{}
		v.wheelSide[i] = physics3d.Vec3{}
		v.wheelR[i] = physics3d.Vec3{}
		v.wheelCap[i] = 0
		v.wheelVf[i] = 0
		v.wheelVs[i] = 0
		v.wheelStopJ[i] = 0
		v.wheelSideJ[i] = 0
		v.driveJ[i] = 0
		v.escBrakeJ[i] = 0

		w := &v.Wheels[i]
		wc := &cfg.Wheels[i]
		w.DriveImpulse = 0
		if !w.Contact {
			w.SlipRatio = 0
			w.SlipAngle = 0
			w.SkidIntensity = 0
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

		v.wheelF[i] = f
		v.wheelSide[i] = side
		v.wheelR[i] = r
		v.wheelVf[i] = vf
		v.wheelVs[i] = vs
		surfScale := v.wheelSurfaceScale[i]
		if surfScale == 1 {
			v.wheelCap[i] = wc.Friction * w.SuspensionForce * h
		} else {
			v.wheelCap[i] = float32(wc.Friction*surfScale) * w.SuspensionForce * h
		}
		v.wheelStopJ[i] = -vf * effMass(b, r, f) / float32(grounded)
		v.wheelSideJ[i] = -vs * effMass(b, r, side) / float32(grounded)
		w.SlipAngle = computeSlipAngle(vf, vs)
	}

	// Pass 2: compute total propulsion force from Transmission or legacy ramp.
	var totalDriveForce float32
	var autoBrake float32
	if cfg.Transmission != nil {
		totalDriveForce, autoBrake = v.stepTransmission(h, speed, in)
	} else {
		switch {
		case in.Throttle > 0:
			totalDriveForce = cfg.EngineForce * in.Throttle * max(0, 1-max(speed, 0)/cfg.MaxSpeed)
		case in.Throttle < 0:
			totalDriveForce = cfg.ReverseForce * in.Throttle * max(0, 1-max(-speed, 0)/cfg.MaxReverseSpeed)
		}
	}

	// Tracked vehicle controller takes over drive distribution and coupled belt speed integration.
	if cfg.Track != nil {
		v.stepTrackTires(b, up, fwd, h, speed, in, grounded, totalDriveForce, autoBrake)
		return
	}

	// Pass 3: distribute drive impulse across driven wheels (via Differentials or evenly across Drive wheels).
	if len(cfg.Differentials) > 0 {
		v.distributeDifferentials(totalDriveForce * h)
	} else if v.nDrive > 0 {
		perWheel := (totalDriveForce * h) / float32(v.nDrive)
		for i := range v.Wheels {
			if cfg.Wheels[i].Drive {
				v.driveJ[i] = perWheel
			}
		}
	}

	// Pass 4: ESC yaw-rate intervention (computes corrective per-wheel braking and optional drive cut).
	if cfg.Assists != nil && cfg.Assists.ESC.Enabled && grounded > 0 {
		esc := &cfg.Assists.ESC
		gain := esc.YawRateGain
		if gain == 0 {
			gain = 1.0
		}
		deadzone := esc.Deadzone
		if deadzone == 0 {
			deadzone = 0.15
		}
		maxBrake := esc.MaxBrake
		if maxBrake == 0 {
			maxBrake = 0.8
		}
		minSpeed := esc.MinSpeed
		if minSpeed == 0 {
			minSpeed = 3.0
		}

		actualYaw := b.AngVel.Dot(up)
		planarSpeed := hypot(b.Vel.X, b.Vel.Z)
		var targetYaw float32
		if abs32(speed) > 0.1 {
			tanSteer := float32(detmath.Tan(float64(v.steer)))
			targetYaw = (speed / v.wheelbase) * tanSteer
			maxYaw := float32(v.avgFriction*9.81) / max(abs32(speed), 1.0)
			targetYaw = clampAxis(targetYaw, -maxYaw, maxYaw)
		}
		yawErr := actualYaw - targetYaw
		v.assistState.ESCYawError = yawErr

		if planarSpeed >= minSpeed && abs32(yawErr) > deadzone {
			v.assistState.ESCActive = true
			excess := abs32(yawErr) - deadzone
			escFrac := clampAxis(excess*gain, 0, maxBrake)
			driveScale := 1 - clampAxis(excess*0.5, 0, 0.75)
			for i := range v.Wheels {
				v.driveJ[i] *= driveScale
				if !v.Wheels[i].Contact || v.wheelCap[i] <= 0 {
					continue
				}
				vf := v.wheelVf[i]
				if abs32(vf) < 0.1 {
					continue
				}
				ax := cfg.Wheels[i].Anchor[0]
				// When moving forward (vf > 0), braking pushes rearward (+Z), so right wheels (ax > 0)
				// create -Y torque to oppose positive yawErr; when moving backward (vf < 0), braking
				// pushes forward (-Z), reversing which side opposes yawErr.
				var matchSide bool
				if vf > 0 {
					matchSide = (yawErr > 0 && ax > 0) || (yawErr < 0 && ax < 0)
				} else {
					matchSide = (yawErr > 0 && ax < 0) || (yawErr < 0 && ax > 0)
				}
				if !matchSide {
					continue
				}
				isLeading := (vf > 0 && cfg.Wheels[i].Anchor[2] < 0) || (vf < 0 && cfg.Wheels[i].Anchor[2] > 0)
				if !isLeading {
					continue
				}
				v.escBrakeJ[i] = v.wheelCap[i] * escFrac
			}
		}
	}

	// Pass 5: TCS traction-control drive cut per driven wheel.
	if cfg.Assists != nil && cfg.Assists.TCS.Enabled {
		tcs := &cfg.Assists.TCS
		slipThresh := tcs.SlipThreshold
		if slipThresh == 0 {
			slipThresh = 0.12
		}
		maxCut := tcs.MaxCut
		if maxCut == 0 {
			maxCut = 0.85
		}
		for i := range v.Wheels {
			if !v.Wheels[i].Contact {
				continue
			}
			req := v.driveJ[i]
			if req == 0 {
				continue
			}
			absReq := abs32(req)
			capJ := v.peakLongCap(v.wheelCap[i])
			targetJ := float32(capJ * (1 - float32(0.5*slipThresh)))
			var estSlip float32
			if absReq > capJ && absReq > 0 {
				estSlip = (absReq - capJ) / absReq
			}
			prevSlipMatch := (req > 0 && v.Wheels[i].SlipRatio > slipThresh) || (req < 0 && v.Wheels[i].SlipRatio < -slipThresh)
			if estSlip > slipThresh || (absReq > targetJ && prevSlipMatch) {
				cut := clampAxis((absReq-targetJ)/absReq, 0, maxCut)
				v.driveJ[i] = req * (1 - cut)
				v.assistState.TCSActive = true
				if cut > v.assistState.TCSCut {
					v.assistState.TCSCut = cut
				}
			}
		}
	}

	// Pass 6: per-wheel longitudinal + lateral tire impulses, ABS modulation, slip ratio, and friction circle.
	effBrake := max(in.Brake, autoBrake)
	var brakePerWheel float32
	if v.nBrake > 0 {
		brakePerWheel = cfg.BrakeForce * effBrake / float32(v.nBrake)
	}
	absOn := cfg.Assists != nil && cfg.Assists.ABS.Enabled
	var absSlipThresh, absMinSpeed, absRelFactor float32
	if absOn {
		absSlipThresh = cfg.Assists.ABS.SlipThreshold
		if absSlipThresh == 0 {
			absSlipThresh = 0.15
		}
		absMinSpeed = cfg.Assists.ABS.MinSpeed
		if absMinSpeed == 0 {
			absMinSpeed = 1.5
		}
		absRelFactor = cfg.Assists.ABS.ReleaseFactor
		if absRelFactor == 0 {
			absRelFactor = 0.82
		}
	}

	for i := range v.Wheels {
		w := &v.Wheels[i]
		wc := &cfg.Wheels[i]
		if !w.Contact {
			continue
		}
		f := v.wheelF[i]
		if f.LenSq() == 0 {
			continue
		}
		side := v.wheelSide[i]
		r := v.wheelR[i]
		vf := v.wheelVf[i]
		maxJ := v.wheelCap[i]
		peakLongJ := v.peakLongCap(maxJ)
		stopJ := v.wheelStopJ[i]
		js := v.wheelSideJ[i]
		freeSpin := vf / wc.Radius

		reqDrive := v.driveJ[i]
		locked := in.Handbrake && wc.Handbrake

		var jf float32
		var slipRatio float32
		w.SpinSpeed = freeSpin

		// Compute wheel lockup or wheelspin kinematics and tire friction-circle allocation.
		escActiveOnWheel := v.escBrakeJ[i] > 0
		var wheelBrakeJ float32
		if locked {
			jf = stopJ
			w.SpinSpeed = 0
			if abs32(vf) > 0.5 {
				slipRatio = -1
			}
			js *= cfg.HandbrakeGrip
		} else {
			jf = reqDrive
			resist := float32(float32(v.wheelRolling[i]*w.SuspensionForce) * h)
			if wc.Brake && effBrake > 0 {
				wheelBrakeJ = brakePerWheel * h
			}
			wheelBrakeJ += v.escBrakeJ[i]

			// ABS checks whether impending or measured braking slip exceeds absSlipThresh above absMinSpeed.
			absModulated := false
			if absOn && wc.Brake && effBrake > 0 && abs32(vf) >= absMinSpeed && peakLongJ > 0 {
				reqBrake := min(abs32(stopJ), wheelBrakeJ)
				availLong := peakLongJ
				if absJs := abs32(js); absJs > 0 {
					latReserve := min(absJs, peakLongJ*0.65)
					availSq := max(float32(0), float32(peakLongJ*peakLongJ)-float32(latReserve*latReserve))
					availLong = float32(math.Sqrt(float64(availSq)))
				}
				var estBrakeSlip float32
				if reqBrake > availLong && reqBrake > 0 {
					estBrakeSlip = (reqBrake - availLong) / reqBrake
				}
				absLimit := min(peakLongJ*absRelFactor, availLong)
				if (estBrakeSlip > absSlipThresh || w.SlipRatio < -absSlipThresh) && reqBrake > absLimit {
					wheelBrakeJ = absLimit
					absModulated = true
					v.assistState.ABSActive = true
				}
			}

			jf += towardZero(stopJ, resist+wheelBrakeJ)

			if absModulated {
				// ABS holds wheel near optimal braking slip without locking, preserving lateral steering grip.
				slipRatio = float32(-absSlipThresh * 0.5)
				w.SpinSpeed = freeSpin * (1 + slipRatio)
			} else if wheelBrakeJ > peakLongJ && abs32(vf) > 0.5 && peakLongJ > 0 && !escActiveOnWheel {
				// Braking exceeds tire grip without ABS: wheel approaches full lock and skids opposite
				// to its contact velocity vector instead of steering along the wheel heading.
				lockFrac := clampAxis((wheelBrakeJ-peakLongJ)/(float32(0.5*peakLongJ)+1e-4), 0, 1)
				slipRatio = -lockFrac
				w.SpinSpeed = freeSpin * (1 - lockFrac)
				if vMag := hypot(vf, v.wheelVs[i]); vMag > 1e-4 {
					lockedJf := -(vf / vMag) * peakLongJ
					lockedJs := -(v.wheelVs[i] / vMag) * peakLongJ
					jf = float32(jf*(1-lockFrac)) + float32(lockedJf*lockFrac)
					js = float32(js*(1-lockFrac)) + float32(lockedJs*lockFrac)
				}
			} else if abs32(reqDrive) > peakLongJ && peakLongJ > 0 {
				// Driven wheel exceeds traction limit: wheelspin.
				absReq := abs32(reqDrive)
				excess := clampAxis((absReq-peakLongJ)/absReq, 0, 1)
				sign := float32(1)
				if reqDrive < 0 {
					sign = -1
				}
				slipRatio = sign * excess
				spinBase := max(abs32(freeSpin), 10.0/wc.Radius)
				w.SpinSpeed = freeSpin + float32(sign*float32(excess*spinBase))
			} else if peakLongJ <= 0 {
				// Zero-friction contact: braking locks immediately and drive torque spins freely.
				switch {
				case wheelBrakeJ > 0 && abs32(vf) > 0.5:
					slipRatio = -1
					w.SpinSpeed = 0
				case reqDrive > 0:
					slipRatio = 1
					spinBase := max(abs32(freeSpin), 10.0/wc.Radius)
					w.SpinSpeed = freeSpin + spinBase
				case reqDrive < 0:
					slipRatio = -1
					spinBase := max(abs32(freeSpin), 10.0/wc.Radius)
					w.SpinSpeed = freeSpin - spinBase
				}
			}
		}

		// Friction circle or slip-curve friction ellipse clamp.
		preJf := jf
		preMag := hypot(jf, js)
		effLongCap := maxJ
		effTelCap := maxJ
		if cfg.TireCurve != nil {
			curveLongSlip := abs32(slipRatio)
			if curveLongSlip == 0 && abs32(jf) > peakLongJ {
				if peakLongJ > 0 {
					curveLongSlip = clampAxis((abs32(jf)-peakLongJ)/abs32(jf), 0, 1)
				} else {
					curveLongSlip = 1
				}
			}
			longScale, latScale := v.evalTireCurve(curveLongSlip, abs32(w.SlipAngle))
			maxLongJ := float32(maxJ * longScale)
			maxLatJ := float32(maxJ * latScale)
			effLongCap = maxLongJ
			effTelCap = max(maxLongJ, maxLatJ)
			if escActiveOnWheel {
				if abs32(jf) > maxLongJ {
					jf = clampAxis(jf, -maxLongJ, maxLongJ)
					w.Sliding = true
				}
				var availLat float32
				if maxLatJ > 0 {
					var u float32
					if maxLongJ > 0 {
						u = jf / maxLongJ
					}
					rem := max(float32(0), 1-float32(u*u))
					availLat = float32(maxLatJ * float32(math.Sqrt(float64(rem))))
				}
				if abs32(js) > availLat {
					js = clampAxis(js, -availLat, availLat)
					w.Sliding = true
				}
			} else if maxLongJ > 0 && maxLatJ > 0 {
				if emag := hypot(jf/maxLongJ, js/maxLatJ); emag > 1 {
					s := 1 / emag
					jf *= s
					js *= s
					w.Sliding = true
				}
			} else {
				if maxLongJ <= 0 {
					if jf != 0 {
						jf = 0
						w.Sliding = true
					}
				} else if abs32(jf) > maxLongJ {
					jf = clampAxis(jf, -maxLongJ, maxLongJ)
					w.Sliding = true
				}
				if maxLatJ <= 0 {
					if js != 0 {
						js = 0
						w.Sliding = true
					}
				} else if abs32(js) > maxLatJ {
					js = clampAxis(js, -maxLatJ, maxLatJ)
					w.Sliding = true
				}
			}
		} else if escActiveOnWheel && maxJ > 0 {
			// ESC prioritizes its stabilizing longitudinal brake impulse on the outer wheel and
			// limits lateral force to the remaining friction circle so heavy lateral slip cannot
			// drown out the corrective yaw moment.
			if abs32(jf) > maxJ {
				jf = clampAxis(jf, -maxJ, maxJ)
				w.Sliding = true
			}
			remSq := max(float32(0), float32(maxJ*maxJ)-float32(jf*jf))
			maxLat := float32(math.Sqrt(float64(remSq)))
			if abs32(js) > maxLat {
				js = clampAxis(js, -maxLat, maxLat)
				w.Sliding = true
			}
		} else if preMag > maxJ {
			if preMag > 0 {
				s := maxJ / preMag
				jf *= s
				js *= s
			}
			w.Sliding = true
		}

		// Record delivered longitudinal drive impulse (excluding active braking, scaled by friction limit and capped at effLongCap).
		if !locked && reqDrive != 0 && abs32(preJf) > 0 {
			netDrive := reqDrive + towardZero(stopJ, wheelBrakeJ)
			if (reqDrive > 0 && jf > 0 && netDrive > 0) || (reqDrive < 0 && jf < 0 && netDrive < 0) {
				scale := jf / preJf
				w.DriveImpulse = clampAxis(netDrive*scale, -effLongCap, effLongCap)
			}
		}
		w.SlipRatio = slipRatio
		w.SkidIntensity = computeSkidIntensity(vf, v.wheelVs[i], w.SpinSpeed, wc.Radius, slipRatio, w.SlipAngle, effTelCap, preMag, w.Sliding)

		v.tires[i] = tireImpulse{
			long:   f.Scale(jf),
			side:   side.Scale(js),
			r:      r,
			rSide:  r.Sub(up.Scale(r.Dot(up) * (1 - cfg.RollInfluence))),
			active: true,
		}
	}

	v.applyTireImpulses(b)
}

// stepTrackTires simulates coupled left/right caterpillar track belts with differential steering
// and in-place neutral-steer pivot turns.
func (v *Vehicle) stepTrackTires(b *physics3d.Body, up, fwd physics3d.Vec3, h, speed float32, in Input, grounded int, transForce, autoBrake float32) {
	cfg := &v.cfg
	tc := cfg.Track

	turnScale := tc.TurnTorqueScale
	if turnScale == 0 {
		turnScale = 1.0
	}
	pivotSpeed := tc.PivotSpeedThreshold
	if pivotSpeed == 0 {
		pivotSpeed = 1.5
	}
	inertia := tc.TrackInertia
	if inertia == 0 {
		inertia = 20.0
	}
	latScale := tc.LateralGripScale
	if latScale == 0 {
		latScale = 0.5
	}

	// Mix throttle and steering into per-track commands in [-1, 1].
	// Positive Steer turns right: left track pushes forward (+), right track slows or reverses (-).
	thr := in.Throttle
	st := in.Steer
	var leftCmd, rightCmd float32
	pivoting := abs32(thr) < 0.05 && abs32(st) > 0 && abs32(speed) <= pivotSpeed
	if pivoting {
		leftCmd = clampAxis(st*turnScale, -1, 1)
		rightCmd = clampAxis(-st*turnScale, -1, 1)
	} else {
		leftCmd = clampAxis(thr+float32(st*turnScale), -1, 1)
		rightCmd = clampAxis(thr-float32(st*turnScale), -1, 1)
	}

	// Base per-track maximum force magnitude (half of total propulsion capacity per track).
	var maxTrackForce float32
	if tr := cfg.Transmission; tr != nil {
		if v.gear != 0 && v.clutch > 0 {
			if abs32(thr) > 0.05 && abs32(transForce) > 0 {
				// Recover full-throttle drivetrain force at current gear/RPM so track commands scale it once.
				maxTrackForce = (abs32(transForce) / abs32(thr)) * 0.5
			} else if abs32(st) > 0 {
				// Neutral-steer pivot or coasting differential turn in gear uses current gear torque capacity.
				eff := tr.Efficiency
				if eff == 0 {
					eff = 0.85
				}
				var ratio float32
				if v.gear > 0 && v.gear <= len(tr.GearRatios) {
					ratio = tr.GearRatios[v.gear-1] * tr.FinalDrive
				} else if v.gear == -1 {
					rev := tr.ReverseRatio
					if rev == 0 {
						rev = tr.GearRatios[0]
					}
					ratio = rev * tr.FinalDrive
				}
				torqueNm := v.torqueAtRPM(tr, v.rpm, eff)
				maxTrackForce = ((torqueNm * v.clutch * eff * ratio) / v.avgDriveRadius) * 0.5
			}
		}
	} else {
		maxTrackForce = cfg.EngineForce * 0.5
	}

	trackForce := func(cmd float32) float32 {
		if cmd == 0 {
			return 0
		}
		if cfg.Transmission != nil {
			return maxTrackForce * cmd
		}
		if cmd > 0 {
			return cfg.EngineForce * 0.5 * cmd * max(0, 1-max(speed, 0)/cfg.MaxSpeed)
		}
		if pivoting {
			return cfg.EngineForce * 0.5 * cmd
		}
		return cfg.ReverseForce * 0.5 * cmd * max(0, 1-max(-speed, 0)/cfg.MaxReverseSpeed)
	}

	leftForce := trackForce(leftCmd)
	rightForce := trackForce(rightCmd)

	// Count grounded road wheels on each belt and average their ground speed & radius.
	var leftGrounded, rightGrounded int
	var leftGroundRadSum, rightGroundRadSum float32
	var leftRadSum, rightRadSum float32
	for _, idx := range tc.LeftWheels {
		leftRadSum += cfg.Wheels[idx].Radius
		if v.Wheels[idx].Contact {
			leftGrounded++
			leftGroundRadSum += v.wheelVf[idx] / cfg.Wheels[idx].Radius
		}
	}
	for _, idx := range tc.RightWheels {
		rightRadSum += cfg.Wheels[idx].Radius
		if v.Wheels[idx].Contact {
			rightGrounded++
			rightGroundRadSum += v.wheelVf[idx] / cfg.Wheels[idx].Radius
		}
	}
	avgLeftRad := leftRadSum / float32(len(tc.LeftWheels))
	avgRightRad := rightRadSum / float32(len(tc.RightWheels))

	effBrake := max(in.Brake, autoBrake)
	if in.Handbrake {
		effBrake = 1
	}

	// Update coupled belt angular speeds (rad/s).
	updateBelt := func(curSpeed, force, avgRad float32, nGround int, groundRadSum float32) float32 {
		if effBrake >= 1 && force == 0 {
			return 0
		}
		if nGround > 0 {
			groundRad := groundRadSum / float32(nGround)
			// Belt couples toward ground speed plus drive torque acceleration scaled by track inertia.
			alpha := (force * avgRad) / inertia
			next := groundRad + float32(alpha*h)
			if effBrake > 0 {
				next *= max(0, 1-float32(effBrake*float32(h*10)))
			}
			// Blend smoothly with prior belt velocity to reflect belt inertia.
			blend := min(float32(1), h*15)
			return curSpeed + float32(blend*(next-curSpeed))
		}
		// Airborne track belt accelerates from drive torque and coasts down gently.
		alpha := (force * avgRad) / inertia
		next := (curSpeed + float32(alpha*h)) / (1 + h)
		if effBrake > 0 {
			next *= max(0, 1-float32(effBrake*float32(h*10)))
		}
		return next
	}

	v.leftTrackSpeed = updateBelt(v.leftTrackSpeed, leftForce, avgLeftRad, leftGrounded, leftGroundRadSum)
	v.rightTrackSpeed = updateBelt(v.rightTrackSpeed, rightForce, avgRightRad, rightGrounded, rightGroundRadSum)

	// Per-wheel tire impulses along each belt.
	var brakePerWheel float32
	if v.nBrake > 0 {
		brakePerWheel = cfg.BrakeForce * effBrake / float32(v.nBrake)
	}
	// When counter-rotating in place, tracks scrub laterally more easily so the tank can pivot crisply.
	effLatScale := latScale
	if leftCmd*rightCmd < 0 {
		effLatScale = latScale * 0.35
	}

	for i := range v.Wheels {
		w := &v.Wheels[i]
		wc := &cfg.Wheels[i]
		sideFlag := v.wheelTrack[i]
		if sideFlag < 0 {
			w.SpinSpeed = v.leftTrackSpeed
		} else if sideFlag > 0 {
			w.SpinSpeed = v.rightTrackSpeed
		}
		if !w.Contact {
			continue
		}
		f := v.wheelF[i]
		if f.LenSq() == 0 {
			continue
		}
		side := v.wheelSide[i]
		r := v.wheelR[i]
		vf := v.wheelVf[i]
		if sideFlag == 0 {
			w.SpinSpeed = vf / wc.Radius
		}
		maxJ := v.wheelCap[i]
		stopJ := v.wheelStopJ[i]
		js := v.wheelSideJ[i] * effLatScale

		var wheelDriveJ float32
		if sideFlag < 0 && leftGrounded > 0 {
			wheelDriveJ = (leftForce * h) / float32(leftGrounded)
		} else if sideFlag > 0 && rightGrounded > 0 {
			wheelDriveJ = (rightForce * h) / float32(rightGrounded)
		}

		jf := wheelDriveJ
		resist := float32(float32(v.wheelRolling[i]*w.SuspensionForce) * h)
		if effBrake > 0 {
			if wc.Brake {
				resist += float32(brakePerWheel * h)
			} else if in.Handbrake {
				resist += float32(cfg.BrakeForce*h) / float32(len(v.Wheels))
			}
		}
		jf += towardZero(stopJ, resist)

		// Longitudinal slip ratio between coupled belt surface speed and ground contact speed.
		beltLinear := float32(w.SpinSpeed * wc.Radius)
		denom := max(abs32(beltLinear), max(abs32(vf), 1.0))
		w.SlipRatio = clampAxis((beltLinear-vf)/denom, -1, 1)

		preMag := hypot(jf, js)
		if preMag > maxJ {
			if preMag > 0 {
				s := maxJ / preMag
				jf *= s
				js *= s
			}
			w.Sliding = true
		}
		w.SkidIntensity = computeSkidIntensity(vf, v.wheelVs[i], w.SpinSpeed, wc.Radius, w.SlipRatio, w.SlipAngle, maxJ, preMag, w.Sliding)
		switch {
		case wheelDriveJ > 0 && jf > 0:
			w.DriveImpulse = min(wheelDriveJ, jf)
		case wheelDriveJ < 0 && jf < 0:
			w.DriveImpulse = max(wheelDriveJ, jf)
		}

		v.tires[i] = tireImpulse{
			long:   f.Scale(jf),
			side:   side.Scale(js),
			r:      r,
			rSide:  r.Sub(up.Scale(r.Dot(up) * (1 - cfg.RollInfluence))),
			active: true,
		}
	}

	v.applyTireImpulses(b)
}

func (v *Vehicle) applyTireImpulses(b *physics3d.Body) {
	for i := range v.Wheels {
		t := &v.tires[i]
		if !t.active {
			continue
		}
		w := &v.Wheels[i]
		applyAt(b, t.long, t.r)
		applyAt(b, t.side, t.rSide)
		pushGround(w.Ground, t.long.Add(t.side).Neg(), w.ContactPoint)
	}
}
