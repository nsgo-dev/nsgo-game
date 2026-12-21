package tween

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	defaultSpringStiffness   = 144.0 // omega0 = 12 rad/s (~1.91 Hz) with Mass = 1
	defaultSpringMass        = 1.0
	defaultSpringFreqHz      = 2.0
	defaultSpringRestEpsilon = 1e-4
	defaultSpringVelEpsilon  = 1e-4
)

// SpringConfig holds physical parameters and settle thresholds for an analytical
// damped harmonic oscillator spring.
//
// Non-positive or non-finite Stiffness defaults to 144, Mass defaults to 1, and
// RestEpsilon and VelEpsilon default to 1e-4. Damping defaults to critical damping
// (2*sqrt(Stiffness*Mass)) when negative, non-finite, or when Stiffness is also
// unspecified (such as a zero-valued SpringConfig{}). An explicit positive Stiffness
// with Damping == 0 creates an undamped harmonic oscillator.
type SpringConfig struct {
	Stiffness   float64
	Damping     float64
	Mass        float64
	RestEpsilon float64
	VelEpsilon  float64
}

// SpringByFreq returns a SpringConfig parameterized by natural frequency freqHz
// (cycles per second) and damping ratio dampingRatio (0 = undamped, <1 = underdamped,
// 1 = critically damped, >1 = overdamped), with Mass = 1.
//
// Non-positive or non-finite freqHz defaults to 2 Hz; negative or non-finite
// dampingRatio defaults to 1 (critically damped).
func SpringByFreq(freqHz, dampingRatio float64) SpringConfig {
	if !isFinite(freqHz) || freqHz <= 0 {
		freqHz = defaultSpringFreqHz
	}
	if !isFinite(dampingRatio) || dampingRatio < 0 {
		dampingRatio = 1
	}
	w := 2 * math.Pi * freqHz
	k := w * w
	c := 2 * dampingRatio * w
	if !isFinite(k) || !isFinite(c) || k <= 0 {
		w = 2 * math.Pi * defaultSpringFreqHz
		k = w * w
		c = 2 * dampingRatio * w
		if !isFinite(c) {
			c = 2 * w
		}
	}
	return SpringConfig{
		Stiffness:   k,
		Damping:     c,
		Mass:        defaultSpringMass,
		RestEpsilon: defaultSpringRestEpsilon,
		VelEpsilon:  defaultSpringVelEpsilon,
	}
}

// SpringStepper is implemented by Spring, Spring2D, and SpringAngle so a Group
// can step all spring types together alongside tweens and timelines.
type SpringStepper interface {
	Update(dt time.Duration) bool
	Done() bool
}

type springParams struct {
	omega0  float64
	omega02 float64
	zeta    float64
	alpha   float64
	omegaD  float64
	gamma   float64
	r1      float64
	r2      float64
	restEps float64
	velEps  float64
}

var defaultSpringParams = resolveSpringConfig(SpringConfig{})

func resolveSpringConfig(cfg SpringConfig) springParams {
	mass := cfg.Mass
	if !isFinite(mass) || mass <= 0 {
		mass = defaultSpringMass
	}
	stiffnessDefaulted := !isFinite(cfg.Stiffness) || cfg.Stiffness <= 0
	k := cfg.Stiffness
	if stiffnessDefaulted {
		k = defaultSpringStiffness
	}
	c := cfg.Damping
	if !isFinite(c) || c < 0 || (stiffnessDefaulted && c == 0) {
		c = 2 * math.Sqrt(k) * math.Sqrt(mass)
	}
	restEps := cfg.RestEpsilon
	if !isFinite(restEps) || restEps <= 0 {
		restEps = defaultSpringRestEpsilon
	}
	velEps := cfg.VelEpsilon
	if !isFinite(velEps) || velEps <= 0 {
		velEps = defaultSpringVelEpsilon
	}

	omega02 := k / mass
	omega0 := math.Sqrt(omega02)
	if !isFinite(omega02) || !isFinite(omega0) || omega0 <= 0 {
		k = defaultSpringStiffness
		mass = defaultSpringMass
		c = 2 * math.Sqrt(k*mass)
		omega02 = k / mass
		omega0 = math.Sqrt(omega02)
	}

	denom := 2 * math.Sqrt(k) * math.Sqrt(mass)
	var zeta float64
	if denom > 0 && isFinite(denom) {
		zeta = c / denom
	} else {
		zeta = c / (2 * mass * omega0)
	}
	if !isFinite(zeta) || zeta < 0 {
		zeta = 1
	}
	alpha := zeta * omega0
	if !isFinite(alpha) {
		zeta = 1
		alpha = omega0
	}

	p := springParams{
		omega0:  omega0,
		omega02: omega02,
		zeta:    zeta,
		alpha:   alpha,
		restEps: restEps,
		velEps:  velEps,
	}

	switch {
	case zeta == 0:
		p.omegaD = omega0
	case zeta < 1:
		// Factor (1 - zeta^2) = (1 - zeta)*(1 + zeta) to preserve precision near zeta == 1.
		p.omegaD = omega0 * math.Sqrt((1-zeta)*(1+zeta))
	case zeta > 1:
		s := math.Sqrt((zeta - 1) * (zeta + 1))
		sum := zeta + s
		gamma := omega0 * s
		r1 := -omega0 / sum
		r2 := -omega0 * sum
		if !isFinite(gamma) || !isFinite(r1) || !isFinite(r2) {
			// Extreme damping ratio fallback: keep critically damped finite params.
			p.zeta = 1
			p.alpha = omega0
		} else {
			p.gamma = gamma
			p.r1 = r1
			p.r2 = r2
		}
	}

	return p
}

// step advances displacement d0 = x - target and velocity v0 by dtSec > 0 using
// the exact closed-form damped harmonic oscillator solution.
func (p *springParams) step(d0, v0, dtSec float64) (d, v float64) {
	switch {
	case p.zeta == 0:
		u := p.omega0 * dtSec
		if !isFinite(u) {
			return d0, v0
		}
		cosU := math.Cos(u)
		s := dtSec * sinc(u)
		d = d0*cosU + v0*s
		v = v0*cosU - p.omega02*d0*s

	case p.zeta < 1:
		e := math.Exp(-p.alpha * dtSec)
		if e == 0 {
			return 0, 0
		}
		u := p.omegaD * dtSec
		if !isFinite(u) {
			return 0, 0
		}
		c := e * math.Cos(u)
		s := e * dtSec * sinc(u)
		d = d0*c + (v0+p.alpha*d0)*s
		v = v0*c - (p.omega02*d0+p.alpha*v0)*s

	case p.zeta == 1:
		e := math.Exp(-p.omega0 * dtSec)
		if e == 0 {
			return 0, 0
		}
		s := e * dtSec
		d = d0*e + (v0+p.omega0*d0)*s
		v = v0*e - p.omega0*(v0+p.omega0*d0)*s

	default: // p.zeta > 1 (overdamped)
		e1 := math.Exp(p.r1 * dtSec)
		if e1 == 0 {
			return 0, 0
		}
		e2 := math.Exp(p.r2 * dtSec)
		if p.zeta >= 1.01 && p.gamma > 0 {
			// Eigenmode form avoids fast/slow mode cancellation at high damping ratios.
			inv2g := 0.5 / p.gamma
			c1 := (v0 - p.r2*d0) * inv2g
			c2 := (p.r1*d0 - v0) * inv2g
			d = c1*e1 + c2*e2
			v = c1*p.r1*e1 + c2*p.r2*e2
		} else {
			// Near-critical (C, S) form avoids 0/0 cancellation as zeta -> 1+.
			c := 0.5 * (e1 + e2)
			w := 2 * p.gamma * dtSec
			var s float64
			if w < 1e-4 {
				s = e1 * dtSec * (1 - w*(0.5-w*(1.0/6.0-w*(1.0/24.0-w/120.0))))
			} else {
				s = -e1 * math.Expm1(-w) / (2 * p.gamma)
			}
			d = d0*c + (v0+p.alpha*d0)*s
			v = v0*c - (p.omega02*d0+p.alpha*v0)*s
		}
	}

	if !isFinite(d) || !isFinite(v) {
		return 0, 0
	}
	return d, v
}

func sinc(u float64) float64 {
	if math.Abs(u) < 1e-4 {
		u2 := u * u
		return 1 - u2*(1.0/6.0-u2/120.0)
	}
	return math.Sin(u) / u
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// wrapPi wraps a finite angle in radians into [-math.Pi, math.Pi], preserving
// the sign of exact ±math.Pi. Non-finite inputs return 0.
func wrapPi(a float64) float64 {
	if !isFinite(a) {
		return 0
	}
	const twoPi = 2 * math.Pi
	a = math.Mod(a, twoPi)
	if a < -math.Pi {
		a += twoPi
	} else if a > math.Pi {
		a -= twoPi
	}
	return a
}

func lerpAngle(a, b float32, t float64) float32 {
	if t == 0 {
		return a
	}
	if t == 1 {
		return b
	}
	// float32(math.Pi) rounds slightly above float64(math.Pi) (~8.7e-8), so compare
	// against float64(float32(math.Pi)) to keep exact float32 ±π deltas from flipping sign.
	const pi32 = float64(float32(math.Pi))
	const twoPi = 2 * math.Pi
	d := float64(b) - float64(a)
	if !isFinite(d) {
		return a
	}
	d = math.Mod(d, twoPi)
	if d < -pi32 {
		d += twoPi
	} else if d > pi32 {
		d -= twoPi
	}
	return float32(float64(a) + d*t)
}

// Spring animates a scalar float64 value with an unconditionally stable, step-rate
// independent closed-form damped harmonic oscillator. Retargeting mid-motion via
// SetTarget preserves instantaneous velocity without C1 discontinuity.
type Spring struct {
	params   springParams
	val      float64
	target   float64
	vel      float64
	settled  bool
	set      func(float64)
	onSettle []func()
}

// NewSpring returns a 1D spring starting at rest at initial with cfg.
// If set is non-nil, it is invoked with the updated value on each active Update and on Snap.
// Non-finite initial values default to 0.
func NewSpring(initial float64, cfg SpringConfig, set func(float64)) *Spring {
	if !isFinite(initial) {
		initial = 0
	}
	return &Spring{
		params:  resolveSpringConfig(cfg),
		val:     initial,
		target:  initial,
		settled: true,
		set:     set,
	}
}

// NewSpring32 returns a 1D spring starting at rest at initial that converts updated
// values to float32 before invoking set.
func NewSpring32(initial float32, cfg SpringConfig, set func(float32)) *Spring {
	var set64 func(float64)
	if set != nil {
		set64 = func(v float64) { set(float32(v)) }
	}
	return NewSpring(float64(initial), cfg, set64)
}

func (s *Spring) ensureParams() {
	if s.params.omega0 == 0 {
		s.params = defaultSpringParams
	}
}

// SetTarget sets the spring's target value while preserving instantaneous velocity.
// If the spring was settled at a different value, it wakes up and re-arms OnSettle.
// Non-finite targets are ignored.
func (s *Spring) SetTarget(target float64) {
	if s == nil || !isFinite(target) {
		return
	}
	s.ensureParams()
	s.target = target
	if s.val != s.target || s.vel != 0 {
		s.settled = false
	}
}

// Target returns the spring's current target value.
func (s *Spring) Target() float64 {
	if s == nil {
		return 0
	}
	return s.target
}

// Value returns the spring's current value.
func (s *Spring) Value() float64 {
	if s == nil {
		return 0
	}
	return s.val
}

// Velocity returns the spring's current velocity in units per second.
func (s *Spring) Velocity() float64 {
	if s == nil {
		return 0
	}
	return s.vel
}

// Impulse adds deltaVel (units per second) to the spring's instantaneous velocity,
// waking a settled spring and re-arming OnSettle. Zero or non-finite impulses are ignored.
func (s *Spring) Impulse(deltaVel float64) {
	if s == nil || !isFinite(deltaVel) || deltaVel == 0 {
		return
	}
	s.ensureParams()
	next := s.vel + deltaVel
	if !isFinite(next) {
		return
	}
	s.vel = next
	s.settled = false
}

// Snap immediately moves the spring to rest at value (setting Value and Target to value
// and Velocity to 0), invokes the setter if present, and marks the spring settled
// without firing OnSettle. Non-finite values are ignored.
func (s *Spring) Snap(value float64) {
	if s == nil || !isFinite(value) {
		return
	}
	s.ensureParams()
	s.val = value
	s.target = value
	s.vel = 0
	s.settled = true
	if s.set != nil {
		s.set(s.val)
	}
}

// Done reports whether the spring has settled at its target.
func (s *Spring) Done() bool {
	if s == nil {
		return true
	}
	return s.settled
}

// OnSettle registers fn to run once each time Update transitions the spring from active
// to settled. Calling SetTarget or Impulse to wake the spring re-arms OnSettle for the
// next settle cycle. Multiple callbacks run in registration order.
func (s *Spring) OnSettle(fn func()) *Spring {
	if s == nil {
		return nil
	}
	if fn != nil {
		s.onSettle = append(s.onSettle, fn)
	}
	return s
}

// Update advances the spring analytically by dt, invokes the setter if active, fires
// OnSettle on the transition from active to settled, and reports whether the spring
// is currently settled. Non-positive dt is a no-op.
func (s *Spring) Update(dt time.Duration) bool {
	if s == nil {
		return true
	}
	s.ensureParams()
	if s.settled || dt <= 0 {
		return s.settled
	}
	d, v := s.params.step(s.val-s.target, s.vel, dt.Seconds())
	justSettled := false
	if s.params.zeta > 0 && math.Abs(d) <= s.params.restEps && math.Abs(v) <= s.params.velEps {
		s.val = s.target
		s.vel = 0
		s.settled = true
		justSettled = true
	} else {
		s.val = s.target + d
		s.vel = v
	}
	if s.set != nil {
		s.set(s.val)
	}
	if justSettled && s.settled {
		s.fireSettle()
	}
	return s.settled
}

func (s *Spring) fireSettle() {
	fns := s.onSettle
	for _, fn := range fns {
		fn()
	}
}

// Spring2D animates a 2D core.Point with two coupled analytical damped harmonic
// oscillators sharing cfg. Internal state is integrated in float64 for step-rate
// independence and converted to core.Point at the API boundary.
type Spring2D struct {
	params   springParams
	valX     float64
	valY     float64
	targetX  float64
	targetY  float64
	velX     float64
	velY     float64
	settled  bool
	set      func(core.Point)
	onSettle []func()
}

// NewSpring2D returns a 2D spring starting at rest at initial with cfg.
// If set is non-nil, it is invoked with the updated point on each active Update and on Snap.
// Non-finite coordinates default to 0.
func NewSpring2D(initial core.Point, cfg SpringConfig, set func(core.Point)) *Spring2D {
	x, y := float64(initial.X), float64(initial.Y)
	if !isFinite(x) {
		x = 0
	}
	if !isFinite(y) {
		y = 0
	}
	return &Spring2D{
		params:  resolveSpringConfig(cfg),
		valX:    x,
		valY:    y,
		targetX: x,
		targetY: y,
		settled: true,
		set:     set,
	}
}

func (s *Spring2D) ensureParams() {
	if s.params.omega0 == 0 {
		s.params = defaultSpringParams
	}
}

// SetTarget sets the spring's 2D target position while preserving instantaneous velocity.
// Non-finite targets are ignored.
func (s *Spring2D) SetTarget(target core.Point) {
	if s == nil {
		return
	}
	tx, ty := float64(target.X), float64(target.Y)
	if !isFinite(tx) || !isFinite(ty) {
		return
	}
	s.ensureParams()
	s.targetX = tx
	s.targetY = ty
	if s.valX != tx || s.valY != ty || s.velX != 0 || s.velY != 0 {
		s.settled = false
	}
}

// Target returns the spring's current target position.
func (s *Spring2D) Target() core.Point {
	if s == nil {
		return core.Point{}
	}
	return core.Point{X: core.Points(s.targetX), Y: core.Points(s.targetY)}
}

// Value returns the spring's current position.
func (s *Spring2D) Value() core.Point {
	if s == nil {
		return core.Point{}
	}
	return core.Point{X: core.Points(s.valX), Y: core.Points(s.valY)}
}

// Velocity returns the spring's current velocity in points per second.
func (s *Spring2D) Velocity() core.Point {
	if s == nil {
		return core.Point{}
	}
	return core.Point{X: core.Points(s.velX), Y: core.Points(s.velY)}
}

// Impulse adds deltaVel (points per second) to the spring's instantaneous velocity,
// waking a settled spring and re-arming OnSettle. Zero or non-finite impulses are ignored.
func (s *Spring2D) Impulse(deltaVel core.Point) {
	if s == nil {
		return
	}
	dvx, dvy := float64(deltaVel.X), float64(deltaVel.Y)
	if !isFinite(dvx) || !isFinite(dvy) || (dvx == 0 && dvy == 0) {
		return
	}
	s.ensureParams()
	nx, ny := s.velX+dvx, s.velY+dvy
	if !isFinite(nx) || !isFinite(ny) {
		return
	}
	s.velX = nx
	s.velY = ny
	s.settled = false
}

// Snap immediately moves the spring to rest at value, invokes the setter if present,
// and marks the spring settled without firing OnSettle. Non-finite values are ignored.
func (s *Spring2D) Snap(value core.Point) {
	if s == nil {
		return
	}
	x, y := float64(value.X), float64(value.Y)
	if !isFinite(x) || !isFinite(y) {
		return
	}
	s.ensureParams()
	s.valX, s.valY = x, y
	s.targetX, s.targetY = x, y
	s.velX, s.velY = 0, 0
	s.settled = true
	if s.set != nil {
		s.set(s.Value())
	}
}

// Done reports whether the spring has settled at its target.
func (s *Spring2D) Done() bool {
	if s == nil {
		return true
	}
	return s.settled
}

// OnSettle registers fn to run once each time Update transitions the spring from active
// to settled. Multiple callbacks run in registration order.
func (s *Spring2D) OnSettle(fn func()) *Spring2D {
	if s == nil {
		return nil
	}
	if fn != nil {
		s.onSettle = append(s.onSettle, fn)
	}
	return s
}

// Update advances both axes analytically by dt, invokes the setter if active, fires
// OnSettle on the transition from active to settled, and reports whether the spring
// is currently settled. Non-positive dt is a no-op.
func (s *Spring2D) Update(dt time.Duration) bool {
	if s == nil {
		return true
	}
	s.ensureParams()
	if s.settled || dt <= 0 {
		return s.settled
	}
	dtSec := dt.Seconds()
	dx, vx := s.params.step(s.valX-s.targetX, s.velX, dtSec)
	dy, vy := s.params.step(s.valY-s.targetY, s.velY, dtSec)

	justSettled := false
	if s.params.zeta > 0 &&
		math.Abs(dx) <= s.params.restEps && math.Abs(dy) <= s.params.restEps &&
		math.Abs(vx) <= s.params.velEps && math.Abs(vy) <= s.params.velEps &&
		dx*dx+dy*dy <= s.params.restEps*s.params.restEps &&
		vx*vx+vy*vy <= s.params.velEps*s.params.velEps {
		s.valX = s.targetX
		s.valY = s.targetY
		s.velX = 0
		s.velY = 0
		s.settled = true
		justSettled = true
	} else {
		s.valX = s.targetX + dx
		s.valY = s.targetY + dy
		s.velX = vx
		s.velY = vy
	}
	if s.set != nil {
		s.set(s.Value())
	}
	if justSettled && s.settled {
		s.fireSettle()
	}
	return s.settled
}

func (s *Spring2D) fireSettle() {
	fns := s.onSettle
	for _, fn := range fns {
		fn()
	}
}

// SpringAngle animates an angle in radians with an analytical damped harmonic oscillator
// along the shortest arc across ±π. Calling SetTarget wraps the angular displacement into
// [-π, π] while preserving instantaneous angular velocity.
type SpringAngle struct {
	params   springParams
	target   float64 // wrapped target in [-pi, pi]
	disp     float64 // signed displacement from target; wrapped on SetTarget, continuous during Update
	vel      float64 // angular velocity in rad/s
	settled  bool
	set      func(float64)
	onSettle []func()
}

// NewSpringAngle returns an angular spring starting at rest at initial (wrapped to [-π, π])
// with cfg. If set is non-nil, it is invoked with the wrapped angle on each active Update
// and on Snap. Non-finite initial values default to 0.
func NewSpringAngle(initial float64, cfg SpringConfig, set func(float64)) *SpringAngle {
	a := wrapPi(initial)
	return &SpringAngle{
		params:  resolveSpringConfig(cfg),
		target:  a,
		disp:    0,
		settled: true,
		set:     set,
	}
}

// NewSpringAngle32 returns an angular spring starting at rest at initial that converts
// updated angles to float32 before invoking set.
func NewSpringAngle32(initial float32, cfg SpringConfig, set func(float32)) *SpringAngle {
	var set64 func(float64)
	if set != nil {
		set64 = func(v float64) { set(float32(v)) }
	}
	return NewSpringAngle(float64(initial), cfg, set64)
}

func (s *SpringAngle) ensureParams() {
	if s.params.omega0 == 0 {
		s.params = defaultSpringParams
	}
}

func (s *SpringAngle) currentAngle() float64 {
	if s.disp == 0 {
		return s.target
	}
	return wrapPi(s.target + s.disp)
}

// SetTarget sets the spring's target angle (in radians) along the shortest arc across ±π,
// preserving instantaneous angular velocity. Non-finite targets are ignored.
func (s *SpringAngle) SetTarget(target float64) {
	if s == nil || !isFinite(target) {
		return
	}
	s.ensureParams()
	cur := s.currentAngle()
	newTarget := wrapPi(target)
	disp := wrapPi(cur - newTarget)
	s.target = newTarget
	s.disp = disp
	if s.disp != 0 || s.vel != 0 {
		s.settled = false
	}
}

// Target returns the spring's current target angle wrapped into [-π, π].
func (s *SpringAngle) Target() float64 {
	if s == nil {
		return 0
	}
	return s.target
}

// Value returns the spring's current angle wrapped into [-π, π].
func (s *SpringAngle) Value() float64 {
	if s == nil {
		return 0
	}
	return s.currentAngle()
}

// Velocity returns the spring's current angular velocity in radians per second.
func (s *SpringAngle) Velocity() float64 {
	if s == nil {
		return 0
	}
	return s.vel
}

// Impulse adds deltaVel (radians per second) to the spring's instantaneous angular
// velocity, waking a settled spring and re-arming OnSettle. Zero or non-finite impulses
// are ignored.
func (s *SpringAngle) Impulse(deltaVel float64) {
	if s == nil || !isFinite(deltaVel) || deltaVel == 0 {
		return
	}
	s.ensureParams()
	next := s.vel + deltaVel
	if !isFinite(next) {
		return
	}
	s.vel = next
	s.settled = false
}

// Snap immediately moves the spring to rest at value (wrapped to [-π, π]), invokes the
// setter if present, and marks the spring settled without firing OnSettle. Non-finite
// values are ignored.
func (s *SpringAngle) Snap(value float64) {
	if s == nil || !isFinite(value) {
		return
	}
	s.ensureParams()
	a := wrapPi(value)
	s.target = a
	s.disp = 0
	s.vel = 0
	s.settled = true
	if s.set != nil {
		s.set(a)
	}
}

// Done reports whether the spring has settled at its target angle.
func (s *SpringAngle) Done() bool {
	if s == nil {
		return true
	}
	return s.settled
}

// OnSettle registers fn to run once each time Update transitions the spring from active
// to settled. Multiple callbacks run in registration order.
func (s *SpringAngle) OnSettle(fn func()) *SpringAngle {
	if s == nil {
		return nil
	}
	if fn != nil {
		s.onSettle = append(s.onSettle, fn)
	}
	return s
}

// Update advances the angular spring analytically by dt, invokes the setter with the
// wrapped angle if active, fires OnSettle on the transition from active to settled,
// and reports whether the spring is currently settled. Non-positive dt is a no-op.
func (s *SpringAngle) Update(dt time.Duration) bool {
	if s == nil {
		return true
	}
	s.ensureParams()
	if s.settled || dt <= 0 {
		return s.settled
	}
	d, v := s.params.step(s.disp, s.vel, dt.Seconds())
	justSettled := false
	if s.params.zeta > 0 && math.Abs(d) <= s.params.restEps && math.Abs(v) <= s.params.velEps {
		s.disp = 0
		s.vel = 0
		s.settled = true
		justSettled = true
	} else {
		s.disp = d
		s.vel = v
	}
	if s.set != nil {
		s.set(s.currentAngle())
	}
	if justSettled && s.settled {
		s.fireSettle()
	}
	return s.settled
}

func (s *SpringAngle) fireSettle() {
	fns := s.onSettle
	for _, fn := range fns {
		fn()
	}
}
