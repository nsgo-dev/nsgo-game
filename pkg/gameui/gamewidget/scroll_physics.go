package gamewidget

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	scrollDragSlop         float32 = 6
	scrollBounceResistance float32 = 0.35
	scrollFriction         float32 = 5.5
	scrollMinVelocity      float32 = 8
	scrollMaxVelocity      float32 = 6000
	scrollBounceStiffness  float32 = 180
	scrollBounceDamping    float32 = 28.0
	scrollMaxOvershoot     float32 = 160
	scrollBounceEpsilon    float32 = 0.25
	scrollHoldResetSec     float32 = 0.12
	scrollMaxStepSec       float32 = 1.0 / 60.0
	scrollMaxFrameSec      float32 = 0.1
)

// scrollAxisPhysics stores the offset and velocity of one scrollable axis.
type scrollAxisPhysics struct {
	offset   float32
	velocity float32
}

// applyDragDelta advances offset by delta with rubber-band resistance past [0, maxScroll]
// (when loop is false), and updates the filtered drag velocity when inertia is enabled.
func (a *scrollAxisPhysics) applyDragDelta(delta, dt, maxScroll float32, loop, inertia bool) {
	if !isFinite32(delta) || delta == 0 {
		return
	}
	if inertia {
		if dt <= 0 {
			dt = scrollMaxStepSec
		}
		instVel := clampf(delta/dt, -scrollMaxVelocity, scrollMaxVelocity)
		if a.velocity == 0 {
			a.velocity = instVel
		} else {
			a.velocity = clampf(float32(a.velocity*0.35)+float32(instVel*0.65), -scrollMaxVelocity, scrollMaxVelocity)
		}
	} else {
		a.velocity = 0
	}

	if loop {
		a.offset += delta
		return
	}
	next := a.offset + delta
	switch {
	case delta < 0 && next < 0:
		if a.offset > 0 {
			next = next * scrollBounceResistance
		} else {
			next = a.offset + float32(delta*scrollBounceResistance)
		}
	case delta > 0 && next > maxScroll:
		if a.offset < maxScroll {
			next = maxScroll + float32((next-maxScroll)*scrollBounceResistance)
		} else {
			next = a.offset + float32(delta*scrollBounceResistance)
		}
	}
	a.offset = clampf(next, -scrollMaxOvershoot, maxScroll+scrollMaxOvershoot)
}

// step advances inertia decay and edge-bounce spring physics by dtSec.
// When loop is true, wrapFn (if non-nil) normalizes offset modulo the loop span after each substep.
func (a *scrollAxisPhysics) step(dtSec, maxScroll float32, loop bool, wrapFn func()) bool {
	outOfBounds := !loop && (a.offset < 0 || a.offset > maxScroll)
	if a.velocity == 0 && !outOfBounds {
		return false
	}

	prevOffset := a.offset
	rem := dtSec
	for rem > 0 {
		step := rem
		if step > scrollMaxStepSec {
			step = scrollMaxStepSec
		}
		rem -= step

		if loop {
			a.offset += float32(a.velocity * step)
			a.velocity *= float32(math.Exp(float64(-scrollFriction * step)))
			if wrapFn != nil {
				wrapFn()
			}
			if math.Abs(float64(a.velocity)) < float64(scrollMinVelocity) {
				a.velocity = 0
				break
			}
			continue
		}

		var target, over float32
		if a.offset < 0 {
			target = 0
			over = a.offset
		} else if a.offset > maxScroll {
			target = maxScroll
			over = a.offset - maxScroll
		}

		if over != 0 {
			accel := -float32(scrollBounceStiffness*over) - float32(scrollBounceDamping*a.velocity)
			a.velocity += float32(accel * step)
			nextOffset := a.offset + float32(a.velocity*step)
			nextOffset = clampf(nextOffset, -scrollMaxOvershoot, maxScroll+scrollMaxOvershoot)
			// Snap cleanly when returning across the boundary to prevent rebounding into the interior.
			if (over < 0 && nextOffset >= target) || (over > 0 && nextOffset <= target) {
				a.offset = target
				a.velocity = 0
				break
			}
			a.offset = nextOffset
			if math.Abs(float64(a.offset-target)) < float64(scrollBounceEpsilon) &&
				math.Abs(float64(a.velocity)) < float64(scrollMinVelocity) {
				a.offset = target
				a.velocity = 0
				break
			}
		} else {
			a.offset += float32(a.velocity * step)
			a.velocity *= float32(math.Exp(float64(-scrollFriction * step)))
			if math.Abs(float64(a.velocity)) < float64(scrollMinVelocity) {
				a.velocity = 0
				break
			}
		}
	}

	if !isFinite32(a.offset) {
		a.offset = 0
		a.velocity = 0
	}
	if !isFinite32(a.velocity) {
		a.velocity = 0
	}
	return a.offset != prevOffset
}

func isFinitePoint(p core.Point) bool {
	return isFinite32(float32(p.X)) && isFinite32(float32(p.Y))
}
