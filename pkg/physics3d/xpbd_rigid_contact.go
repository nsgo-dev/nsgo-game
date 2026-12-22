package physics3d

import "math"

// mulVec3d multiplies a float64 symmetric 3x3 matrix by a vec3d without FMA contraction.
func (m sym3d) mulVec3d(v vec3d) vec3d {
	return vec3d{
		x: float64(float64(m.xx*v.x)+float64(m.xy*v.y)) + float64(m.xz*v.z),
		y: float64(float64(m.xy*v.x)+float64(m.yy*v.y)) + float64(m.yz*v.z),
		z: float64(float64(m.xz*v.x)+float64(m.yz*v.y)) + float64(m.zz*v.z),
	}
}

func symMat3ToSym3d(m SymMat3) sym3d {
	return sym3d{
		xx: float64(m.XX),
		yy: float64(m.YY),
		zz: float64(m.ZZ),
		xy: float64(m.XY),
		xz: float64(m.XZ),
		yz: float64(m.YZ),
	}
}

func bodyWorldInvInertiaAt(b *Body, rot quatd, locks AllowedDOFs) sym3d {
	if b == nil || b.Static || b.Kinematic || b.allAngularLocked() {
		return sym3d{}
	}
	angLocks := locks & LockAngularAll
	if !b.InvInertiaTensor.IsZero() {
		world := b.InvInertiaTensor.Rotated(rot.toQuat())
		if angLocks != 0 {
			world = maskWorldInvInertia(world, angLocks)
		}
		return symMat3ToSym3d(world)
	}
	if b.InvInertia > 0 {
		m := SymMat3{XX: b.InvInertia, YY: b.InvInertia, ZZ: b.InvInertia}
		if angLocks != 0 {
			m = maskWorldInvInertia(m, angLocks)
		}
		return symMat3ToSym3d(m)
	}
	return sym3d{}
}

func dynGenInvMass(invMass float64, invI sym3d, locks AllowedDOFs, r, dir vec3d) float64 {
	var wLin float64
	if invMass > 0 {
		if locks&LockLinearAll == 0 {
			wLin = invMass
		} else {
			mn := maskVec3dLinear(dir, locks)
			wLin = float64(invMass * mn.lenSq())
		}
	}
	rxn := maskVec3dAngular(r.cross(dir), locks)
	invIRxn := invI.mulVec3d(rxn)
	wAng := rxn.dot(invIRxn)
	if wAng < 0 || math.IsNaN(wAng) || math.IsInf(wAng, 0) {
		wAng = 0
	}
	return wLin + wAng
}

// dynCollisionBody tracks substep pose and accumulated two-way XPBD collision
// reaction impulses for a dynamic rigid Body in SoftWorld.World.
type dynCollisionBody struct {
	active     bool
	trackedIdx int // >= 0 when this body is also tracked by RigidAttachment
	body       *Body
	locks      AllowedDOFs
	invMass    float64
	invIWorld  sym3d
	localCOM   vec3d
	curPos     vec3d
	curRot     quatd
	stepDPos   vec3d
	stepDRot   vec3d
	corrPos    vec3d
	corrAng    vec3d
	initVel    vec3d
	initAngVel vec3d
	touched    bool
}

type dynRestitutionHit struct {
	hit       bool
	bodyIdx   int
	normal    vec3d
	contactPt vec3d
	preRelVN  float64
	rest      float64
}

func isDynamicCollisionBody(b *Body) bool {
	if b == nil || b.Static || b.Kinematic || b.IsTrigger {
		return false
	}
	if b.InvMass > 0 {
		return true
	}
	return !b.allAngularLocked() && (!b.InvInertiaTensor.IsZero() || b.InvInertia > 0)
}

func (db *dynCollisionBody) worldCOM() vec3d {
	if db.localCOM == (vec3d{}) {
		return db.curPos
	}
	return db.curPos.add(db.curRot.rotate(db.localCOM))
}

func (db *dynCollisionBody) generalizedInvMass(r, dir vec3d) float64 {
	if !db.active {
		return 0
	}
	return dynGenInvMass(db.invMass, db.invIWorld, db.locks, r, dir)
}

func (db *dynCollisionBody) applyPosImpulse(imp, r vec3d, tracked []trackedBody3D) bool {
	if !db.active {
		return false
	}
	dp := maskVec3dLinear(imp, db.locks).scale(db.invMass)
	da := db.invIWorld.mulVec3d(maskVec3dAngular(r.cross(imp), db.locks))
	if !isFiniteVec3d(dp) || !isFiniteVec3d(da) {
		return false
	}
	if dp.lenSq() == 0 && da.lenSq() == 0 {
		return false
	}
	if db.localCOM == (vec3d{}) {
		db.curPos = db.curPos.add(dp)
		if da.lenSq() > 0 {
			db.curRot = integrateQuatd(db.curRot, da)
			db.invIWorld = bodyWorldInvInertiaAt(db.body, db.curRot, db.locks)
		}
	} else {
		comWorld := db.curPos.add(db.curRot.rotate(db.localCOM)).add(dp)
		if da.lenSq() > 0 {
			db.curRot = integrateQuatd(db.curRot, da)
			db.invIWorld = bodyWorldInvInertiaAt(db.body, db.curRot, db.locks)
		}
		db.curPos = comWorld.sub(db.curRot.rotate(db.localCOM))
	}
	db.corrPos = db.corrPos.add(dp)
	db.corrAng = db.corrAng.add(da)
	db.touched = true

	if db.trackedIdx >= 0 && db.trackedIdx < len(tracked) {
		tb := &tracked[db.trackedIdx]
		tb.curPos = db.curPos
		tb.curRot = db.curRot
		tb.corrPos = tb.corrPos.add(dp)
		tb.corrAng = tb.corrAng.add(da)
	}
	return true
}

func isFiniteVec3d(v vec3d) bool {
	return !math.IsNaN(v.x) && !math.IsInf(v.x, 0) &&
		!math.IsNaN(v.y) && !math.IsInf(v.y, 0) &&
		!math.IsNaN(v.z) && !math.IsInf(v.z, 0)
}

func initDynCollisionBodies(
	sw *SoftWorld,
	worldBodies []*Body,
	tracked []trackedBody3D,
	dtSec float64,
	substeps int,
) ([]dynCollisionBody, bool) {
	if len(worldBodies) == 0 {
		return nil, false
	}
	hasDyn := false
	for _, b := range worldBodies {
		if isDynamicCollisionBody(b) {
			hasDyn = true
			break
		}
	}
	if !hasDyn {
		return nil, false
	}
	out := make([]dynCollisionBody, len(worldBodies))
	invSub := 1.0 / float64(substeps)
	for bi, b := range worldBodies {
		if !isDynamicCollisionBody(b) {
			out[bi].trackedIdx = -1
			continue
		}
		ti := -1
		for k := range tracked {
			if tracked[k].body == b {
				ti = k
				break
			}
		}
		locks := b.effectiveDOFLocks()
		invM := float64(b.InvMass)
		if invM < 0 || math.IsNaN(invM) || math.IsInf(invM, 0) {
			invM = 0
		}
		var sPos, stepDPos, stepDRot vec3d
		var sRot quatd
		if ti >= 0 {
			sPos = tracked[ti].curPos
			sRot = tracked[ti].curRot
			stepDPos = tracked[ti].stepDPos
			stepDRot = tracked[ti].stepDRot
		} else {
			tPos := toVec3d(b.Pos)
			tRot := toQuatd(b.Rot)
			sPos = tPos
			sRot = tRot
			if !b.Sleeping {
				if hist, ok := sw.findBodyHistory(b); ok {
					sPos = hist.pos
					sRot = hist.rot
				} else {
					sPos = tPos.sub(toVec3d(b.Vel).scale(dtSec))
					sRot = integrateQuatd(tRot, toVec3d(b.AngVel).scale(-dtSec))
				}
			}
			stepDPos = tPos.sub(sPos).scale(invSub)
			stepDRot = shortestArcStepRot(sRot, tRot, invSub)
		}
		out[bi] = dynCollisionBody{
			active:     true,
			trackedIdx: ti,
			body:       b,
			locks:      locks,
			invMass:    invM,
			invIWorld:  bodyWorldInvInertiaAt(b, sRot, locks),
			localCOM:   toVec3d(b.CenterOfMass),
			curPos:     sPos,
			curRot:     sRot,
			stepDPos:   stepDPos,
			stepDRot:   stepDRot,
			initVel:    toVec3d(b.Vel),
			initAngVel: toVec3d(b.AngVel),
		}
	}
	return out, true
}

func shortestArcStepRot(sRot, tRot quatd, invSub float64) vec3d {
	dQ := tRot.mul(quatd{-sRot.x, -sRot.y, -sRot.z, sRot.w}).norm()
	if dQ.w < 0 {
		dQ = quatd{-dQ.x, -dQ.y, -dQ.z, -dQ.w}
	}
	sinHalf := math.Sqrt(float64(dQ.x*dQ.x) + float64(dQ.y*dQ.y) + float64(dQ.z*dQ.z))
	if sinHalf <= 1e-12 {
		return vec3d{}
	}
	ang := 2.0 * detmathAtan2(sinHalf, dQ.w)
	scale := float64(ang*invSub) / sinHalf
	return vec3d{dQ.x * scale, dQ.y * scale, dQ.z * scale}
}

func (db *dynCollisionBody) refreshBodyShape(shape *Shape, bounds *Box) {
	pos := db.curPos.toVec3()
	rot := db.curRot.toQuat()
	*shape = db.body.Shape.Transformed(pos, rot)
	*bounds = shape.Bounds()
}

func applyDynBodyWriteback(
	sw *SoftWorld,
	dynBodies []dynCollisionBody,
	dynRestHits []dynRestitutionHit,
	extAccel vec3d,
	h, invDt float64,
) {
	// 1. Write back position/rotation/velocity deltas for non-attached dynamic bodies
	// that actually collided with particles. Attached bodies are written back by the
	// trackedBody3D loop (whose corrPos/corrAng already include collision corrections).
	for bi := range dynBodies {
		db := &dynBodies[bi]
		if !db.active {
			continue
		}
		b := db.body
		if db.trackedIdx < 0 {
			if db.touched {
				b.Pos = db.curPos.toVec3()
				b.Rot = db.curRot.toQuat()
				if db.corrPos.lenSq() > 0 || db.corrAng.lenSq() > 0 {
					b.Wake()
					dv := maskVec3dLinear(db.corrPos.scale(invDt), db.locks)
					if isFiniteVec3d(dv) {
						b.Vel = toVec3d(b.Vel).add(dv).toVec3()
					}
					if !b.allAngularLocked() {
						dw := maskVec3dAngular(db.corrAng.scale(invDt), db.locks)
						if isFiniteVec3d(dw) {
							b.AngVel = toVec3d(b.AngVel).add(dw).toVec3()
						}
					}
				}
				b.refreshInvICache()
			}
			sw.saveBodyHistory(b, toVec3d(b.Pos), toQuatd(b.Rot))
		}
	}

	// 2. Apply once-per-step two-way velocity restitution impulses for dynamic collisions.
	for i := range dynRestHits {
		rh := &dynRestHits[i]
		if !rh.hit || rh.rest <= 0 || rh.bodyIdx < 0 || rh.bodyIdx >= len(dynBodies) {
			continue
		}
		db := &dynBodies[rh.bodyIdx]
		if !db.active {
			continue
		}
		b := db.body
		p := &sw.Particles[i]
		restThresh := max(0.5, 2.0*extAccel.add(toVec3d(p.Wind)).len()*h)
		if -rh.preRelVN <= restThresh {
			continue
		}
		r := rh.contactPt.sub(toVec3d(b.WorldCenterOfMass()))
		curBVelPt := toVec3d(b.Vel).add(toVec3d(b.AngVel).cross(r))
		curPVel := toVec3d(p.Vel)
		curRelVN := curPVel.sub(curBVelPt).dot(rh.normal)
		targetVN := float64(-rh.rest * rh.preRelVN)
		if targetVN <= curRelVN {
			continue
		}
		wP := p.effectiveInvMass()
		locks := b.effectiveDOFLocks()
		invI := bodyWorldInvInertiaAt(b, toQuatd(b.Rot), locks)
		wB := dynGenInvMass(float64(b.InvMass), invI, locks, r, rh.normal)
		wSum := wP + wB
		if wSum <= 1e-12 {
			continue
		}
		j := (targetVN - curRelVN) / wSum
		if math.IsNaN(j) || math.IsInf(j, 0) || j <= 0 {
			continue
		}
		if wP > 0 {
			nextP := curPVel.add(rh.normal.scale(j * wP))
			if isFiniteVec3d(nextP) {
				p.Vel = nextP.toVec3()
			}
		}
		if wB > 0 {
			dv := maskVec3dLinear(rh.normal.scale(-j), locks).scale(float64(b.InvMass))
			dw := invI.mulVec3d(maskVec3dAngular(r.cross(rh.normal.scale(-j)), locks))
			if isFiniteVec3d(dv) && isFiniteVec3d(dw) {
				b.Wake()
				b.Vel = toVec3d(b.Vel).add(dv).toVec3()
				if !b.allAngularLocked() {
					b.AngVel = toVec3d(b.AngVel).add(dw).toVec3()
				}
			}
		}
	}
}
