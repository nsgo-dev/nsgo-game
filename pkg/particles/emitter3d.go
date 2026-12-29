package particles

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/flashcolor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	colorModeNone uint8 = iota
	colorModeMultiply
	colorModeOverride
)

func particleWorkers(n, minPerWorker int) int {
	if n < minPerWorker*2 {
		return 1
	}
	w := runtime.GOMAXPROCS(0)
	if w <= 1 {
		return 1
	}
	if maxW := n / minPerWorker; maxW < w {
		w = maxW
	}
	return w
}

type fastFloatCurve struct {
	mode    uint8 // 0 = fallback, 1 = constant, 2 = 2-stop linear [0,1], 3 = small linear (2..4 stops)
	segs    uint8
	v0, v1  float32
	dv      float32
	t0      float32
	tLast   float32
	vLast   float32
	stopT   [3]float32 // upper T of each segment (up to 3 segments = 4 stops)
	segBase [3]float32 // start value of each segment
	segT0   [3]float32 // start T of each segment
	segGrad [3]float32 // (v1 - v0) / (t1 - t0)
	curve   FloatCurve
}

func prepFloatCurve(c FloatCurve) fastFloatCurve {
	if len(c) == 1 {
		return fastFloatCurve{
			mode:  1,
			v0:    c[0].Value,
			curve: c,
		}
	}
	if len(c) == 2 && c[0].T == 0 && c[1].T == 1 && c[0].Ease == EaseLinear && !isBadFloat(c[0].Value) && !isBadFloat(c[1].Value) {
		return fastFloatCurve{
			mode:  2,
			v0:    c[0].Value,
			v1:    c[1].Value,
			dv:    c[1].Value - c[0].Value,
			curve: c,
		}
	}
	if len(c) >= 2 && len(c) <= 4 {
		allLin := true
		for i := range len(c) - 1 {
			if c[i].Ease != EaseLinear || c[i+1].T <= c[i].T || isBadFloat(c[i].Value) || isBadFloat(c[i+1].Value) {
				allLin = false
				break
			}
		}
		if allLin {
			fc := fastFloatCurve{
				mode:  3,
				segs:  uint8(len(c) - 1),
				t0:    c[0].T,
				v0:    c[0].Value,
				tLast: c[len(c)-1].T,
				vLast: c[len(c)-1].Value,
				curve: c,
			}
			for i := range len(c) - 1 {
				fc.segT0[i] = c[i].T
				fc.stopT[i] = c[i+1].T
				fc.segBase[i] = c[i].Value
				fc.segGrad[i] = (c[i+1].Value - c[i].Value) / (c[i+1].T - c[i].T)
			}
			return fc
		}
	}
	return fastFloatCurve{curve: c}
}

func (f *fastFloatCurve) eval(t float32) float32 {
	switch f.mode {
	case 1:
		return f.v0
	case 2:
		if t <= 0 {
			return f.v0
		}
		if t >= 1 {
			return f.v1
		}
		return f.v0 + f.dv*t
	case 3:
		if t <= f.t0 {
			return f.v0
		}
		if t >= f.tLast {
			return f.vLast
		}
		if t <= f.stopT[0] {
			return f.segBase[0] + (t-f.segT0[0])*f.segGrad[0]
		}
		if f.segs == 2 || t <= f.stopT[1] {
			return f.segBase[1] + (t-f.segT0[1])*f.segGrad[1]
		}
		return f.segBase[2] + (t-f.segT0[2])*f.segGrad[2]
	default:
		return f.curve.At(t)
	}
}

type fastColorCurve struct {
	linear01       bool
	c0, c1         core.Color
	ar, ag, ab, aa float32
	dr, dg, db, da float32
	curve          ColorCurve
}

func prepColorCurve(c ColorCurve) fastColorCurve {
	if len(c) == 2 && c[0].T == 0 && c[1].T == 1 && c[0].Ease == EaseLinear {
		ar, ag, ab, aa := unpackColor(c[0].Color)
		br, bg, bb, ba := unpackColor(c[1].Color)
		return fastColorCurve{
			linear01: true,
			c0:       c[0].Color,
			c1:       c[1].Color,
			ar:       ar,
			ag:       ag,
			ab:       ab,
			aa:       aa,
			dr:       br - ar,
			dg:       bg - ag,
			db:       bb - ab,
			da:       ba - aa,
			curve:    c,
		}
	}
	return fastColorCurve{curve: c}
}

func (f fastColorCurve) eval(t float32) core.Color {
	if f.linear01 {
		if t <= 0 {
			return f.c0
		}
		if t >= 1 {
			return f.c1
		}
		r := clampByte(f.ar + f.dr*t)
		g := clampByte(f.ag + f.dg*t)
		b := clampByte(f.ab + f.db*t)
		a := clampByte(f.aa + f.da*t)
		return core.Color(r<<24 | g<<16 | b<<8 | a)
	}
	return f.curve.At(t)
}

type step3DParams struct {
	dtSec                 float32
	gx, gy, gz            float32
	worldGX               float32
	worldGY               float32
	worldGZ               float32
	damp                  float32
	dragRate              float32
	dragQuad              float32
	limitDampen           float32
	hasGravity            bool
	hasGravityScaleCurve  bool
	hasDrag               bool
	hasDragQuad           bool
	dragBySize            bool
	hasRadial             bool
	hasTangential         bool
	hasDamping            bool
	hasOrbit              bool
	hasVOL                bool
	volRotateLocalToWorld bool
	volRotateWorldToLocal bool
	hasSpeedModifier      bool
	hasLimitVel           bool
	hasAttractors         bool
	hasTightFields        bool
	hasTurbulence         bool
	hasSizeCurve          bool
	hasSizeCurveMax       bool
	hasAlphaCurve         bool
	hasAlphaCurveMax      bool
	hasColorCurve         bool
	hasRotCurve           bool
	hasRotCurveMax        bool
	hasPerParticleColor   bool
	hasOrientTrack        bool
	alignVel              bool
	hasFlipbook           bool
	reduceFlashes         bool
	isLocal               bool
	hasLocalRot           bool
	baseColor             core.Color
	baseColorAlpha        float32
	localMat              math3d.Mat3
	invLocalMat           math3d.Mat3
	curveOrigin           math3d.Vec3
	curveAxis             math3d.Vec3
	sizeC                 fastFloatCurve
	sizeCMax              fastFloatCurve
	alphaC                fastFloatCurve
	alphaCMax             fastFloatCurve
	colorC                fastColorCurve
	rotC                  fastFloatCurve
	rotCMax               fastFloatCurve
	radialC               fastFloatCurve
	tangentialC           fastFloatCurve
	dampingC              fastFloatCurve
	orbitC                fastFloatCurve
	speedModC             fastFloatCurve
	limitSpeedC           fastFloatCurve
	volXC                 fastFloatCurve
	volYC                 fastFloatCurve
	volZC                 fastFloatCurve
	attractors            []preppedAttractor3D
	turbulence            preppedTurbulence3D
	hasSizeScale          bool
	stretched             bool
	stretchFactor         float32
	stretchMin            float32
	stretchMax            float32
	boundsLocal           bool
}

const invSqrt2 = float32(0.70710678)

func (e *Emitter3D) effectiveStretchFactor() float32 {
	if e.StretchFactor > 0 && !isBadFloat(e.StretchFactor) {
		return e.StretchFactor
	}
	return defaultStretchFactor
}

func (e *Emitter3D) effectiveStretchClamps() (float32, float32) {
	lo, hi := e.StretchMin, e.StretchMax
	if !(lo > 0) || isBadFloat(lo) {
		lo = 0
	}
	if !(hi > 0) || isBadFloat(hi) {
		hi = 0
	}
	return lo, hi
}

func (e *Emitter3D) effectiveScale() math3d.Vec3 {
	s := e.Scale
	if !s.IsFinite() || (s.X == 0 && s.Y == 0 && s.Z == 0) {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	return s
}

func particleBoundRadius(sz float32, v math3d.Vec3, hasSizeScale bool, ss math3d.Vec3, stretched bool, stretchFactor, stretchMin, stretchMax float32) float32 {
	if !(sz > 0) || isBadFloat(sz) {
		return 0
	}
	if !hasSizeScale && !stretched {
		return sz * invSqrt2
	}
	sx, sy := sz, sz
	var szZ float32
	if hasSizeScale {
		ax := float32(math.Abs(float64(ss.X)))
		ay := float32(math.Abs(float64(ss.Y)))
		az := float32(math.Abs(float64(ss.Z)))
		if !isBadFloat(ax) {
			sx = sz * ax
		}
		if !isBadFloat(ay) {
			sy = sz * ay
		}
		if !isBadFloat(az) {
			szZ = sz * az
		}
	}
	if stretched {
		lenSq := v.X*v.X + v.Y*v.Y + v.Z*v.Z
		if lenSq > degenerateVec3LenSq && !isBadFloat(lenSq) {
			baseY := sy
			sy += float32(math.Sqrt(float64(lenSq))) * stretchFactor
			if stretchMin > 0 {
				if minLen := baseY * stretchMin; sy < minLen {
					sy = minLen
				}
			}
			if stretchMax > 0 {
				maxLen := baseY * stretchMax
				if stretchMin > 0 {
					if minLen := baseY * stretchMin; maxLen < minLen {
						maxLen = minLen
					}
				}
				if sy > maxLen {
					sy = maxLen
				}
			}
		}
	}
	return 0.5 * (sx + sy + szZ)
}

func expandAABB(b math3d.AABB, p math3d.Vec3, r float32) math3d.AABB {
	if !p.IsFinite() {
		return b
	}
	if !(r >= 0) || isBadFloat(r) {
		r = 0
	}
	lo := math3d.Vec3{X: p.X - r, Y: p.Y - r, Z: p.Z - r}
	hi := math3d.Vec3{X: p.X + r, Y: p.Y + r, Z: p.Z + r}
	if b.Empty() {
		return math3d.AABB{Min: lo, Max: hi}
	}
	return math3d.AABB{Min: b.Min.Min(lo), Max: b.Max.Max(hi)}
}

func (e *Emitter3D) trailHalfWidth() float32 {
	if e.Trail == nil {
		return zeroTrail3DConfig.halfWidth()
	}
	return e.Trail.halfWidth()
}

// halfWidth returns the largest half width a trail drawn with c reaches, for bounds.
func (c Trail3DConfig) halfWidth() float32 {
	w := c.Width
	if !(w > 0) || isBadFloat(w) {
		w = defaultTrail3DWidth
	}
	maxMul := float32(1)
	if len(c.WidthCurve) > 0 {
		maxMul = 0
		for _, s := range c.WidthCurve {
			if !isBadFloat(s.Value) && s.Value > maxMul {
				maxMul = s.Value
			}
		}
	}
	return 0.5 * w * maxMul
}

func expandTrailAABB(b, tb math3d.AABB, halfW float32) math3d.AABB {
	if tb.Empty() {
		return b
	}
	if !(halfW >= 0) || isBadFloat(halfW) {
		halfW = 0
	}
	pad := math3d.Vec3{X: halfW, Y: halfW, Z: halfW}
	return b.Union(math3d.AABB{Min: tb.Min.Sub(pad), Max: tb.Max.Add(pad)})
}

func (e *Emitter3D) stepFastRange(start, end int, sp *step3DParams) math3d.AABB {
	pos := e.pos
	vel := e.vel
	age := e.age
	invLife := e.invLife
	baseSize := e.baseSize
	initRot := e.initRot
	rotSpeed := e.rotSpeed
	size := e.size
	sizeScale := e.sizeScale
	rot := e.rot
	alpha := e.alpha
	col := e.color

	dtSec := sp.dtSec
	gx, gy, gz := sp.gx, sp.gy, sp.gz
	damp := sp.damp
	hasGravity := sp.hasGravity
	hasDrag := sp.hasDrag
	hasSizeCurve := sp.hasSizeCurve
	hasAlphaCurve := sp.hasAlphaCurve
	hasColorCurve := sp.hasColorCurve
	hasRotCurve := sp.hasRotCurve
	baseColor := sp.baseColor
	baseColorAlpha := sp.baseColorAlpha
	sizeC := sp.sizeC
	alphaC := sp.alphaC
	colorC := sp.colorC
	rotC := sp.rotC
	hasSizeScale := sp.hasSizeScale
	stretched := sp.stretched
	stretchFactor := sp.stretchFactor
	needWorld := sp.isLocal && !sp.boundsLocal
	localMat := sp.localMat
	hasLocalRot := sp.hasLocalRot

	simpleBounds := !hasSizeScale && !stretched && !needWorld
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))
	bMinX, bMinY, bMinZ := posInf, posInf, posInf
	bMaxX, bMaxY, bMaxZ := negInf, negInf, negInf

	for i := start; i < end; i++ {
		a := age[i]
		t := a * invLife[i]
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
		v := vel[i]
		if hasGravity {
			v.X += gx
			v.Y += gy
			v.Z += gz
		}
		if hasDrag {
			v.X *= damp
			v.Y *= damp
			v.Z *= damp
		}
		vel[i] = v
		p := pos[i]
		p.X += v.X * dtSec
		p.Y += v.Y * dtSec
		p.Z += v.Z * dtSec
		pos[i] = p

		sz := baseSize[i]
		if hasSizeCurve {
			sz *= sizeC.eval(t)
		}
		size[i] = sz

		if simpleBounds {
			if (p.X+p.Y+p.Z)*0 == 0 {
				var r float32
				if sz > 0 && sz*0 == 0 {
					r = sz * invSqrt2
				}
				loX, hiX := p.X-r, p.X+r
				loY, hiY := p.Y-r, p.Y+r
				loZ, hiZ := p.Z-r, p.Z+r
				if loX < bMinX {
					bMinX = loX
				}
				if loY < bMinY {
					bMinY = loY
				}
				if loZ < bMinZ {
					bMinZ = loZ
				}
				if hiX > bMaxX {
					bMaxX = hiX
				}
				if hiY > bMaxY {
					bMaxY = hiY
				}
				if hiZ > bMaxZ {
					bMaxZ = hiZ
				}
			}
		} else {
			bp := p
			if needWorld {
				bp = e.particleWorldPosAt(i, localMat, hasLocalRot)
			}
			var ss math3d.Vec3
			if hasSizeScale && i < len(sizeScale) {
				ss = sizeScale[i]
			}
			r := particleBoundRadius(sz, v, hasSizeScale, ss, stretched, stretchFactor, sp.stretchMin, sp.stretchMax)
			if bp.IsFinite() {
				if !(r >= 0) || isBadFloat(r) {
					r = 0
				}
				bMinX = min(bMinX, bp.X-r)
				bMinY = min(bMinY, bp.Y-r)
				bMinZ = min(bMinZ, bp.Z-r)
				bMaxX = max(bMaxX, bp.X+r)
				bMaxY = max(bMaxY, bp.Y+r)
				bMaxZ = max(bMaxZ, bp.Z+r)
			}
		}

		al := float32(1)
		if hasAlphaCurve {
			al = alphaC.eval(t)
		}
		c := baseColor
		if hasColorCurve {
			c = colorC.eval(t)
			al *= float32(c&0xff) * (1.0 / 255.0)
		} else {
			al *= baseColorAlpha
		}
		col[i] = c
		if al < 0 {
			al = 0
		} else if al > 1 {
			al = 1
		}
		alpha[i] = al

		r := initRot[i] + rotSpeed[i]*a
		if hasRotCurve {
			r += rotC.eval(t)
		}
		rot[i] = r
	}
	return math3d.AABB{
		Min: math3d.Vec3{X: bMinX, Y: bMinY, Z: bMinZ},
		Max: math3d.Vec3{X: bMaxX, Y: bMaxY, Z: bMaxZ},
	}
}

func (e *Emitter3D) stepGeneralRange(start, end int, sp *step3DParams) math3d.AABB {
	pos := e.pos
	vel := e.vel
	age := e.age
	invLife := e.invLife
	baseSize := e.baseSize
	initRot := e.initRot
	rotSpeed := e.rotSpeed
	size := e.size
	sizeScale := e.sizeScale
	rot := e.rot
	alpha := e.alpha
	col := e.color
	orient := e.orient
	angVel := e.angVel
	frameStart := e.frameStart
	frameIdx := e.frameIdx

	dtSec := sp.dtSec
	gx, gy, gz := sp.gx, sp.gy, sp.gz
	damp := sp.damp
	needWorld := sp.isLocal && !sp.boundsLocal
	bounds := math3d.AABBEmpty()

	for i := start; i < end; i++ {
		a := age[i]
		t := clamp01(a * invLife[i])
		v := vel[i]
		p := pos[i]

		if sp.hasGravity {
			v.X += gx
			v.Y += gy
			v.Z += gz
		}
		if sp.hasGravityScaleCurve {
			gs := e.GravityScaleCurve.At(t)
			if gs != 0 && !isBadFloat(gs) {
				v.X += sp.worldGX * gs
				v.Y += sp.worldGY * gs
				v.Z += sp.worldGZ * gs
			}
		}

		if sp.hasRadial || sp.hasTangential {
			off := p.Sub(sp.curveOrigin)
			if sp.hasRadial {
				if rDir, ok := unitVec3(off); ok {
					ra := sp.radialC.eval(t)
					if !isBadFloat(ra) {
						s := ra * dtSec
						v.X += rDir.X * s
						v.Y += rDir.Y * s
						v.Z += rDir.Z * s
					}
				}
			}
			if sp.hasTangential {
				perp := off.Sub(sp.curveAxis.Scale(off.Dot(sp.curveAxis)))
				if tDir, ok := unitVec3(sp.curveAxis.Cross(perp)); ok {
					ta := sp.tangentialC.eval(t)
					if !isBadFloat(ta) {
						s := ta * dtSec
						v.X += tDir.X * s
						v.Y += tDir.Y * s
						v.Z += tDir.Z * s
					}
				}
			}
		}

		var wp math3d.Vec3
		if sp.hasAttractors || sp.hasTurbulence {
			wp = p
			if sp.isLocal {
				wp = e.particleWorldPosAt(i, sp.localMat, sp.hasLocalRot)
			}
			var extAcc math3d.Vec3
			if sp.hasAttractors {
				for ai := range sp.attractors {
					a := sp.attractors[ai].accel(wp)
					extAcc.X += a.X
					extAcc.Y += a.Y
					extAcc.Z += a.Z
				}
			}
			if sp.hasTurbulence {
				ta := sp.turbulence.accel(wp)
				extAcc.X += ta.X
				extAcc.Y += ta.Y
				extAcc.Z += ta.Z
			}
			if sp.isLocal && sp.hasLocalRot {
				extAcc = sp.invLocalMat.MulVec3(extAcc)
			}
			if extAcc.IsFinite() {
				v.X += extAcc.X * dtSec
				v.Y += extAcc.Y * dtSec
				v.Z += extAcc.Z * dtSec
			}
		}

		if sp.hasDrag {
			if sp.dragBySize {
				sz := size[i]
				if sz > 0 && !isBadFloat(sz) {
					d := float32(math.Exp(float64(-sp.dragRate * sz * dtSec)))
					v.X *= d
					v.Y *= d
					v.Z *= d
				}
			} else {
				v.X *= damp
				v.Y *= damp
				v.Z *= damp
			}
		}

		if sp.hasDragQuad {
			k := sp.dragQuad
			if sp.dragBySize {
				sz := size[i]
				if sz > 0 && !isBadFloat(sz) {
					k *= sz
				} else {
					k = 0
				}
			}
			if k > 0 {
				spdSq := v.X*v.X + v.Y*v.Y + v.Z*v.Z
				if spdSq > 0 && !isBadFloat(spdSq) {
					spd := float32(math.Sqrt(float64(spdSq)))
					factor := 1 / (1 + k*spd*dtSec)
					v.X *= factor
					v.Y *= factor
					v.Z *= factor
				}
			}
		}

		if sp.hasDamping {
			dVal := sp.dampingC.eval(t)
			if sp.dragBySize {
				sz := size[i]
				if sz > 0 && !isBadFloat(sz) {
					dVal *= sz
				} else {
					dVal = 0
				}
			}
			if dVal > 0 && !isBadFloat(dVal) {
				spdSq := v.X*v.X + v.Y*v.Y + v.Z*v.Z
				if spdSq > 0 && !isBadFloat(spdSq) {
					spd := float32(math.Sqrt(float64(spdSq)))
					newSpd := spd - dVal*dtSec
					if newSpd <= 0 {
						v = math3d.Vec3{}
					} else {
						scale := newSpd / spd
						v.X *= scale
						v.Y *= scale
						v.Z *= scale
					}
				}
			}
		}

		if sp.hasTightFields {
			v = e.applyFieldTightness(v, wp, sp.invLocalMat, sp.isLocal && sp.hasLocalRot)
		}

		if sp.hasLimitVel {
			limit := sp.limitSpeedC.eval(t)
			if limit >= 0 && !isBadFloat(limit) {
				spdSq := v.X*v.X + v.Y*v.Y + v.Z*v.Z
				if spdSq > limit*limit && !isBadFloat(spdSq) {
					spd := float32(math.Sqrt(float64(spdSq)))
					newSpd := spd - (spd-limit)*sp.limitDampen
					if newSpd <= 0 {
						v = math3d.Vec3{}
					} else {
						scale := newSpd / spd
						v.X *= scale
						v.Y *= scale
						v.Z *= scale
					}
				}
			}
		}

		moveV := v
		if sp.hasVOL {
			var vol math3d.Vec3
			if len(e.VelocityOverLifetime.X) > 0 {
				if val := sp.volXC.eval(t); !isBadFloat(val) {
					vol.X = val
				}
			}
			if len(e.VelocityOverLifetime.Y) > 0 {
				if val := sp.volYC.eval(t); !isBadFloat(val) {
					vol.Y = val
				}
			}
			if len(e.VelocityOverLifetime.Z) > 0 {
				if val := sp.volZC.eval(t); !isBadFloat(val) {
					vol.Z = val
				}
			}
			if vol != (math3d.Vec3{}) {
				if sp.volRotateLocalToWorld {
					vol = sp.localMat.MulVec3(vol)
				} else if sp.volRotateWorldToLocal {
					vol = sp.invLocalMat.MulVec3(vol)
				}
				moveV.X += vol.X
				moveV.Y += vol.Y
				moveV.Z += vol.Z
			}
		}
		if sp.hasSpeedModifier {
			if sm := sp.speedModC.eval(t); !isBadFloat(sm) {
				moveV.X *= sm
				moveV.Y *= sm
				moveV.Z *= sm
			}
		}

		p.X += moveV.X * dtSec
		p.Y += moveV.Y * dtSec
		p.Z += moveV.Z * dtSec

		if sp.hasOrbit {
			omega := sp.orbitC.eval(t)
			angle := omega * dtSec
			if angle != 0 && !isBadFloat(angle) {
				off := p.Sub(sp.curveOrigin)
				along := sp.curveAxis.Scale(off.Dot(sp.curveAxis))
				perp := off.Sub(along)
				if perp.LenSq() > degenerateVec3LenSq {
					sn, cs := math.Sincos(float64(angle))
					axP := sp.curveAxis.Cross(perp)
					rotPerp := perp.Scale(float32(cs)).Add(axP.Scale(float32(sn)))
					p = sp.curveOrigin.Add(along).Add(rotPerp)
				}
			}
		}

		vel[i] = v
		pos[i] = p

		var cf float32
		if len(e.curveFactor) > i {
			cf = e.curveFactor[i]
		}
		var sz float32
		if sp.hasSizeCurve || sp.hasSizeCurveMax {
			szLo := float32(1)
			if sp.hasSizeCurve {
				szLo = sp.sizeC.eval(t)
			}
			if sp.hasSizeCurveMax {
				szHi := sp.sizeCMax.eval(t)
				szLo += (szHi - szLo) * cf
			}
			sz = baseSize[i] * szLo
		} else {
			sz = baseSize[i]
		}
		size[i] = sz

		bp := p
		if needWorld {
			bp = e.particleWorldPosAt(i, sp.localMat, sp.hasLocalRot)
		}
		var ss math3d.Vec3
		if sp.hasSizeScale && i < len(sizeScale) {
			ss = sizeScale[i]
		}
		bounds = expandAABB(bounds, bp, particleBoundRadius(sz, v, sp.hasSizeScale, ss, sp.stretched, sp.stretchFactor, sp.stretchMin, sp.stretchMax))

		al := float32(1)
		if sp.hasAlphaCurve {
			al = sp.alphaC.eval(t)
		}
		if sp.hasAlphaCurveMax {
			alHi := sp.alphaCMax.eval(t)
			al += (alHi - al) * cf
		}
		c := sp.baseColor
		var cm uint8
		if sp.hasPerParticleColor && len(e.colorMode) > i {
			cm = e.colorMode[i]
		}
		if cm == colorModeOverride {
			c = e.startColor[i]
			al *= float32(c&0xff) / 255
		} else {
			if sp.hasColorCurve {
				c = sp.colorC.eval(t)
				if cm == colorModeMultiply {
					c = multiplyColorRGBA(c, e.startColor[i])
				}
				al *= float32(c&0xff) / 255
			} else if cm == colorModeMultiply {
				c = multiplyColorRGBA(c, e.startColor[i])
				al *= float32(c&0xff) / 255
			} else {
				al *= sp.baseColorAlpha
			}
		}
		if sp.reduceFlashes {
			c = flashcolor.DesaturateRed(c)
			al = min(al, ReducedFlashAlpha)
		}
		col[i] = c
		alpha[i] = clamp01(al)

		r := initRot[i] + rotSpeed[i]*a
		if sp.hasRotCurve || sp.hasRotCurveMax {
			var rLo float32
			if sp.hasRotCurve {
				rLo = sp.rotC.eval(t)
			}
			if sp.hasRotCurveMax {
				rHi := sp.rotCMax.eval(t)
				r += rLo + (rHi-rLo)*cf
			} else {
				r += rLo
			}
		}
		rot[i] = r

		if sp.hasOrientTrack {
			if sp.alignVel {
				if vDir, ok := unitVec3(vel[i]); ok {
					q := quatFromToUp(vDir)
					if r != 0 {
						q = math3d.QuatFromAxisAngle(vDir, r).Mul(q)
					}
					orient[i] = q.Norm()
				}
			} else if av := angVel[i]; av != (math3d.Vec3{}) {
				lenSq := av.X*av.X + av.Y*av.Y + av.Z*av.Z
				if lenSq > degenerateVec3LenSq && !isBadFloat(lenSq) {
					l := float32(math.Sqrt(float64(lenSq)))
					ang := l * dtSec
					if !isBadFloat(ang) {
						sn, cs := math.Sincos(float64(ang) * 0.5)
						scale := float32(sn) / l
						dq := math3d.Quat{X: av.X * scale, Y: av.Y * scale, Z: av.Z * scale, W: float32(cs)}
						orient[i] = dq.Mul(orient[i]).Norm()
					}
				}
			}
		}

		if sp.hasFlipbook {
			frameIdx[i] = int32(e.Flipbook.FrameIndex(a, t, int(frameStart[i])))
		}
	}
	return bounds
}

func stepFastWorker(e *Emitter3D, start, end int, sp *step3DParams, out *math3d.AABB, wg *sync.WaitGroup) {
	defer wg.Done()
	*out = e.stepFastRange(start, end, sp)
}

func stepGeneralWorker(e *Emitter3D, start, end int, sp *step3DParams, out *math3d.AABB, wg *sync.WaitGroup) {
	defer wg.Done()
	*out = e.stepGeneralRange(start, end, sp)
}

type packQuadParams struct {
	cRight, cUp, cBack math3d.Vec3
	cylRight, cylUp    math3d.Vec3
	planeRight         math3d.Vec3
	planeUp            math3d.Vec3
	localMat           math3d.Mat3
	epos               math3d.Vec3
	stretchFactor      float32
	stretchMin         float32
	stretchMax         float32
	baseIntensity      float32
	intensityCurve     fastFloatCurve
	stride             int
	isLocal            bool
	hasLocalRot        bool
	useAnchors         bool
	useOrder           bool
	withFlipbook       bool
	withHDR            bool
	hasFlipbook        bool
	hasSizeScale       bool
	hasIntensityCurve  bool
}

func (e *Emitter3D) packQuadRange(out []byte, startK, endK int, pp *packQuadParams) {
	order := e.sortOrder
	pos := e.pos
	vel := e.vel
	size := e.size
	sizeScale := e.sizeScale
	rot := e.rot
	alpha := e.alpha
	col := e.color
	frameIdx := e.frameIdx
	age := e.age
	invLife := e.invLife

	cRight, cUp, cBack := pp.cRight, pp.cUp, pp.cBack
	useOrder := pp.useOrder

	if !pp.withFlipbook && !pp.withHDR && !pp.isLocal && !pp.hasSizeScale && e.Billboard == BillboardSpherical {
		for k := startK; k < endK; k++ {
			idx := k
			if useOrder {
				idx = int(order[k])
			}
			p := pos[idx]
			sz := size[idx]
			if !(sz > 0) {
				sz = 0
			}
			var qRight, qUp math3d.Vec3
			r := rot[idx]
			if r != 0 {
				sn, cs := math.Sincos(float64(r))
				sf, cf := float32(sn)*sz, float32(cs)*sz
				qRight = math3d.Vec3{
					X: cRight.X*cf + cUp.X*sf,
					Y: cRight.Y*cf + cUp.Y*sf,
					Z: cRight.Z*cf + cUp.Z*sf,
				}
				qUp = math3d.Vec3{
					X: cUp.X*cf - cRight.X*sf,
					Y: cUp.Y*cf - cRight.Y*sf,
					Z: cUp.Z*cf - cRight.Z*sf,
				}
			} else {
				qRight = math3d.Vec3{X: cRight.X * sz, Y: cRight.Y * sz, Z: cRight.Z * sz}
				qUp = math3d.Vec3{X: cUp.X * sz, Y: cUp.Y * sz, Z: cUp.Z * sz}
			}
			c := col[idx]
			aByte := byte(clampByte(alpha[idx] * 255))
			base := k * ParticleInstanceStride
			slot := out[base : base+ParticleInstanceStride : base+ParticleInstanceStride]
			_ = slot[39]
			binary.LittleEndian.PutUint32(slot[0:], math.Float32bits(p.X))
			binary.LittleEndian.PutUint32(slot[4:], math.Float32bits(p.Y))
			binary.LittleEndian.PutUint32(slot[8:], math.Float32bits(p.Z))
			binary.LittleEndian.PutUint32(slot[12:], math.Float32bits(qRight.X))
			binary.LittleEndian.PutUint32(slot[16:], math.Float32bits(qRight.Y))
			binary.LittleEndian.PutUint32(slot[20:], math.Float32bits(qRight.Z))
			binary.LittleEndian.PutUint32(slot[24:], math.Float32bits(qUp.X))
			binary.LittleEndian.PutUint32(slot[28:], math.Float32bits(qUp.Y))
			binary.LittleEndian.PutUint32(slot[32:], math.Float32bits(qUp.Z))
			slot[36] = byte(c >> 24)
			slot[37] = byte(c >> 16)
			slot[38] = byte(c >> 8)
			slot[39] = aByte
		}
		return
	}

	stride := pp.stride
	for k := startK; k < endK; k++ {
		idx := k
		if useOrder {
			idx = int(order[k])
		}
		p := pos[idx]
		if pp.isLocal {
			if pp.hasLocalRot {
				p = pp.localMat.MulVec3(p)
			}
			orig := pp.epos
			if pp.useAnchors && e.hasAnchor[idx] {
				orig = e.anchorPos[idx]
			}
			p.X += orig.X
			p.Y += orig.Y
			p.Z += orig.Z
		}

		sz := size[idx]
		if !(sz > 0) {
			sz = 0
		}
		sx, sy := sz, sz
		if pp.hasSizeScale && idx < len(sizeScale) {
			ss := sizeScale[idx]
			sx = sz * ss.X
			sy = sz * ss.Y
		}

		var qRight, qUp math3d.Vec3
		switch e.Billboard {
		case BillboardCylindrical:
			qRight = math3d.Vec3{X: pp.cylRight.X * sx, Y: pp.cylRight.Y * sx, Z: pp.cylRight.Z * sx}
			qUp = math3d.Vec3{X: pp.cylUp.X * sy, Y: pp.cylUp.Y * sy, Z: pp.cylUp.Z * sy}
		case BillboardHorizontal, BillboardFixed:
			pRight, pUp := pp.planeRight, pp.planeUp
			r := rot[idx]
			if r != 0 {
				sn, cs := math.Sincos(float64(r))
				s, c := float32(sn), float32(cs)
				qRight = math3d.Vec3{
					X: (pRight.X*c + pUp.X*s) * sx,
					Y: (pRight.Y*c + pUp.Y*s) * sx,
					Z: (pRight.Z*c + pUp.Z*s) * sx,
				}
				qUp = math3d.Vec3{
					X: (pUp.X*c - pRight.X*s) * sy,
					Y: (pUp.Y*c - pRight.Y*s) * sy,
					Z: (pUp.Z*c - pRight.Z*s) * sy,
				}
			} else {
				qRight = math3d.Vec3{X: pRight.X * sx, Y: pRight.Y * sx, Z: pRight.Z * sx}
				qUp = math3d.Vec3{X: pUp.X * sy, Y: pUp.Y * sy, Z: pUp.Z * sy}
			}
		case BillboardVelocity:
			v := vel[idx]
			if pp.isLocal && pp.hasLocalRot {
				v = pp.localMat.MulVec3(v)
			}
			lenSq := v.X*v.X + v.Y*v.Y + v.Z*v.Z
			if lenSq > degenerateVec3LenSq {
				invSpd := 1 / float32(math.Sqrt(float64(lenSq)))
				vDir := math3d.Vec3{X: v.X * invSpd, Y: v.Y * invSpd, Z: v.Z * invSpd}
				side, ok := unitVec3(vDir.Cross(cBack))
				if !ok {
					side = cRight
				}
				qRight = math3d.Vec3{X: side.X * sx, Y: side.Y * sx, Z: side.Z * sx}
				qUp = math3d.Vec3{X: vDir.X * sy, Y: vDir.Y * sy, Z: vDir.Z * sy}
			} else {
				qRight = math3d.Vec3{X: cRight.X * sx, Y: cRight.Y * sx, Z: cRight.Z * sx}
				qUp = math3d.Vec3{X: cUp.X * sy, Y: cUp.Y * sy, Z: cUp.Z * sy}
			}
		case BillboardStretched:
			v := vel[idx]
			if pp.isLocal && pp.hasLocalRot {
				v = pp.localMat.MulVec3(v)
			}
			lenSq := v.X*v.X + v.Y*v.Y + v.Z*v.Z
			if lenSq > degenerateVec3LenSq {
				spd := float32(math.Sqrt(float64(lenSq)))
				invSpd := 1 / spd
				vDir := math3d.Vec3{X: v.X * invSpd, Y: v.Y * invSpd, Z: v.Z * invSpd}
				side, ok := unitVec3(vDir.Cross(cBack))
				if !ok {
					side = cRight
				}
				length := sy + spd*pp.stretchFactor
				if pp.stretchMin > 0 {
					if minLen := sy * pp.stretchMin; length < minLen {
						length = minLen
					}
				}
				if pp.stretchMax > 0 {
					maxLen := sy * pp.stretchMax
					if pp.stretchMin > 0 {
						if minLen := sy * pp.stretchMin; maxLen < minLen {
							maxLen = minLen
						}
					}
					if length > maxLen {
						length = maxLen
					}
				}
				qRight = math3d.Vec3{X: side.X * sx, Y: side.Y * sx, Z: side.Z * sx}
				qUp = math3d.Vec3{X: vDir.X * length, Y: vDir.Y * length, Z: vDir.Z * length}
			} else {
				qRight = math3d.Vec3{X: cRight.X * sx, Y: cRight.Y * sx, Z: cRight.Z * sx}
				qUp = math3d.Vec3{X: cUp.X * sy, Y: cUp.Y * sy, Z: cUp.Z * sy}
			}
		default:
			r := rot[idx]
			if r != 0 {
				sn, cs := math.Sincos(float64(r))
				s, c := float32(sn), float32(cs)
				qRight = math3d.Vec3{
					X: (cRight.X*c + cUp.X*s) * sx,
					Y: (cRight.Y*c + cUp.Y*s) * sx,
					Z: (cRight.Z*c + cUp.Z*s) * sx,
				}
				qUp = math3d.Vec3{
					X: (cUp.X*c - cRight.X*s) * sy,
					Y: (cUp.Y*c - cRight.Y*s) * sy,
					Z: (cUp.Z*c - cRight.Z*s) * sy,
				}
			} else {
				qRight = math3d.Vec3{X: cRight.X * sx, Y: cRight.Y * sx, Z: cRight.Z * sx}
				qUp = math3d.Vec3{X: cUp.X * sy, Y: cUp.Y * sy, Z: cUp.Z * sy}
			}
		}

		c := col[idx]
		aByte := byte(clampByte(alpha[idx] * 255))

		base := k * stride
		slot := out[base : base+stride : base+stride]
		_ = slot[39]
		binary.LittleEndian.PutUint32(slot[0:], math.Float32bits(p.X))
		binary.LittleEndian.PutUint32(slot[4:], math.Float32bits(p.Y))
		binary.LittleEndian.PutUint32(slot[8:], math.Float32bits(p.Z))
		binary.LittleEndian.PutUint32(slot[12:], math.Float32bits(qRight.X))
		binary.LittleEndian.PutUint32(slot[16:], math.Float32bits(qRight.Y))
		binary.LittleEndian.PutUint32(slot[20:], math.Float32bits(qRight.Z))
		binary.LittleEndian.PutUint32(slot[24:], math.Float32bits(qUp.X))
		binary.LittleEndian.PutUint32(slot[28:], math.Float32bits(qUp.Y))
		binary.LittleEndian.PutUint32(slot[32:], math.Float32bits(qUp.Z))
		slot[36] = byte(c >> 24)
		slot[37] = byte(c >> 16)
		slot[38] = byte(c >> 8)
		slot[39] = aByte

		if pp.withFlipbook {
			uv := [4]float32{0, 0, 1, 1}
			if pp.hasFlipbook {
				uv = e.Flipbook.UVRect(int(frameIdx[idx]))
			}
			binary.LittleEndian.PutUint32(slot[40:], math.Float32bits(uv[0]))
			binary.LittleEndian.PutUint32(slot[44:], math.Float32bits(uv[1]))
			binary.LittleEndian.PutUint32(slot[48:], math.Float32bits(uv[2]))
			binary.LittleEndian.PutUint32(slot[52:], math.Float32bits(uv[3]))
		}
		if pp.withHDR {
			inten := pp.baseIntensity
			if pp.hasIntensityCurve {
				t := clamp01(age[idx] * invLife[idx])
				inten *= pp.intensityCurve.eval(t)
				if inten < 0 || isBadFloat(inten) {
					inten = 0
				}
			}
			off := ParticleInstanceIntensityOffset
			if pp.withFlipbook {
				off = ParticleFlipbookIntensityOffset
			}
			binary.LittleEndian.PutUint32(slot[off:], math.Float32bits(inten))
		}
	}
}

func packQuadWorker(e *Emitter3D, out []byte, startK, endK int, pp *packQuadParams, wg *sync.WaitGroup) {
	defer wg.Done()
	e.packQuadRange(out, startK, endK, pp)
}

const (
	defaultStretchFactor = float32(0.05)
	degenerateVec3LenSq  = float32(1e-12)
)

// Shape3DKind identifies the emission geometry of a [Shape3D].
type Shape3DKind uint8

const (
	// Shape3DPoint emits at the emitter's Position; built by [Point3D] and the zero [Shape3D] ("point").
	Shape3DPoint Shape3DKind = iota
	// Shape3DSphere emits within a sphere; built by [Sphere] ("sphere").
	Shape3DSphere
	// Shape3DHemisphere emits within the half of a sphere along Direction; built by [Hemisphere] ("hemisphere").
	Shape3DHemisphere
	// Shape3DBox emits within a box aligned with the emitter's basis; built by [Box] ("box").
	Shape3DBox
	// Shape3DCone emits from a disk and directs particles within a cone; built by [Cone] ("cone").
	Shape3DCone
	// Shape3DRing emits on a circle or annulus perpendicular to Direction; built by [Ring3D] and [RingThick3D] ("ring").
	Shape3DRing
	// Shape3DPoints picks from an explicit point set; built by [Points3D], [PointsWithNormals3D], [PointCloud3D] and [PointCacheShape3D] ("points").
	Shape3DPoints
	// Shape3DMesh emits across a triangle surface; built by [MeshSurface], [EmitFromTriangles] and [MeshShape3D] ("mesh").
	Shape3DMesh
)

// String returns the canonical name of k, as written in the "kind" field of a serialized shape.
func (k Shape3DKind) String() string {
	switch k {
	case Shape3DSphere:
		return "sphere"
	case Shape3DHemisphere:
		return "hemisphere"
	case Shape3DBox:
		return "box"
	case Shape3DCone:
		return "cone"
	case Shape3DRing:
		return "ring"
	case Shape3DPoints:
		return "points"
	case Shape3DMesh:
		return "mesh"
	default:
		return "point"
	}
}

// DirectionMode selects how [Emitter3D] chooses each particle's initial velocity direction before Spherize, Spread and RandomizeDirection.
type DirectionMode uint8

const (
	// DirectionModeFixed emits along Emitter3D.Direction (or built-in shape direction for Cone, PointsWithNormals3D and MeshSurface), matching the default behavior ("fixed").
	DirectionModeFixed DirectionMode = iota
	// DirectionModeShapeNormal emits along the shape's outward normal or radial direction for Sphere, Hemisphere, Box, Ring3D, Cone, Points3D and MeshSurface ("shapeNormal").
	DirectionModeShapeNormal
)

// String returns the canonical string name of m: "fixed" or "shapeNormal".
func (m DirectionMode) String() string {
	switch m {
	case DirectionModeShapeNormal:
		return "shapeNormal"
	default:
		return "fixed"
	}
}

func parseDirectionMode(s string) (DirectionMode, error) {
	switch s {
	case "", "fixed":
		return DirectionModeFixed, nil
	case "shapeNormal":
		return DirectionModeShapeNormal, nil
	default:
		return DirectionModeFixed, fmt.Errorf("particles: unknown 3D direction mode %q", s)
	}
}

// Shape3D describes where an [Emitter3D] places each new particle relative to its Position.
// Its zero value is [Point3D], which emits at Position.
type Shape3D struct {
	// EmitFrom selects which region of the shape spawns particles (e.g. EmitFromShell on Sphere/Hemisphere, EmitFromSurface/EmitFromEdges on Box, EmitFromBase/EmitFromVolume/EmitFromSurface on Cone).
	EmitFrom EmitFrom
	// Offset shifts spawn positions in emitter-local coordinates before Emitter3D.Rotation and Emitter3D.Position.
	Offset math3d.Vec3
	// Rotation rotates spawn positions and shape outward directions before Offset and the emitter's own transform; zero means identity.
	Rotation math3d.Quat
	// Scale scales spawn positions and shape outward directions before Rotation and Offset; zero means (1, 1, 1).
	Scale math3d.Vec3

	kind       Shape3DKind
	radius     float32
	angle      float32
	coneLength float32
	// innerRadius is a ring's inner radius, used only when hasInnerRadius is set; a ring without it emits on its circumference.
	innerRadius          float32
	hasInnerRadius       bool
	width, height, depth float32
	thickness            float32
	hasThickness         bool
	arc                  float32
	points               *shape3DPointsData
	mesh                 *shape3DMeshData
}

// Point3D returns a 3D shape that emits particles at the emitter's Position.
func Point3D() Shape3D { return Shape3D{kind: Shape3DPoint} }

// Sphere returns a 3D shape that emits particles uniformly throughout a sphere of radius centered on Position.
func Sphere(radius float32) Shape3D { return Shape3D{kind: Shape3DSphere, radius: radius} }

// Hemisphere returns a 3D shape that emits particles uniformly throughout the upper hemisphere (along the emitter's Direction) of radius centered on Position.
func Hemisphere(radius float32) Shape3D { return Shape3D{kind: Shape3DHemisphere, radius: radius} }

// Box returns a 3D shape that emits particles uniformly inside a width × height × depth box centered on Position, aligned with the emitter's basis (width along side, height along Direction, depth along forward).
func Box(width, height, depth float32) Shape3D {
	return Shape3D{kind: Shape3DBox, width: width, height: height, depth: depth}
}

// Cone returns a 3D shape that emits particles from a disk of radius perpendicular to Direction and directs them outward within a cone of half-angle angle (in radians, clamped to [0, pi/2]).
func Cone(radius, angle float32) Shape3D {
	return Shape3D{kind: Shape3DCone, radius: radius, angle: angle}
}

// Ring3D returns a 3D shape that emits particles uniformly on the circumference of a circle of radius in the plane perpendicular to Direction.
func Ring3D(radius float32) Shape3D { return Shape3D{kind: Shape3DRing, radius: radius} }

// Shell returns a copy of s configured to emit on its outer shell (Sphere, Hemisphere).
func (s Shape3D) Shell() Shape3D {
	s.EmitFrom = EmitFromShell
	s.hasThickness = false
	s.thickness = 0
	return s
}

// Volume returns a copy of s configured to emit throughout its interior volume (Sphere, Hemisphere, Box, Cone).
func (s Shape3D) Volume() Shape3D {
	s.EmitFrom = EmitFromVolume
	return s
}

// EmitSurface returns a copy of s configured to emit on its outer surface (Box faces, Cone lateral surface).
// Named EmitSurface because [Shape3D.Surface] returns the precomputed [*MeshSurface3D] of a mesh shape.
func (s Shape3D) EmitSurface() Shape3D {
	s.EmitFrom = EmitFromSurface
	return s
}

// Edges returns a copy of s configured to emit uniformly along its edges (Box).
func (s Shape3D) Edges() Shape3D {
	s.EmitFrom = EmitFromEdges
	return s
}

// Base returns a copy of s configured to emit on its base disk (Cone).
func (s Shape3D) Base() Shape3D {
	s.EmitFrom = EmitFromBase
	return s
}

// Thickness returns a copy of s configured with a radial thickness fraction in [0, 1] (Sphere, Hemisphere):
// 0 emits on the outer surface shell, 1 emits throughout the full volume, and intermediate values emit uniformly by volume between (1-fraction)*radius and radius.
func (s Shape3D) Thickness(fraction float32) Shape3D {
	s.thickness = fraction
	s.hasThickness = true
	if s.EmitFrom == EmitFromShell {
		s.EmitFrom = EmitFromDefault
	}
	return s
}

// Length returns a copy of s with its frustum length set along Direction (Cone).
// Length applies to Volume() and EmitSurface() emission modes and is ignored by Base().
func (s Shape3D) Length(length float32) Shape3D {
	s.coneLength = length
	return s
}

// Arc returns a copy of s limited to an angular sector of radians in (0, 2π] measured around Direction from local +X (Sphere, Hemisphere, Cone, Ring3D).
// Passing 0 restores the full 2π sweep.
func (s Shape3D) Arc(radians float32) Shape3D {
	s.arc = radians
	return s
}

// WithEmitFrom returns a copy of s with EmitFrom set to mode.
func (s Shape3D) WithEmitFrom(mode EmitFrom) Shape3D {
	s.EmitFrom = mode
	return s
}

// WithOffset returns a copy of s with its local Offset set to offset.
func (s Shape3D) WithOffset(offset math3d.Vec3) Shape3D {
	s.Offset = offset
	return s
}

// WithRotation returns a copy of s with its local Rotation set to rotation.
func (s Shape3D) WithRotation(rotation math3d.Quat) Shape3D {
	s.Rotation = rotation
	return s
}

// WithScale returns a copy of s with its local Scale set to scale.
func (s Shape3D) WithScale(scale math3d.Vec3) Shape3D {
	s.Scale = scale
	return s
}

// Radius returns the radius of a sphere, hemisphere, cone or ring shape, or 0 for other kinds.
func (s Shape3D) Radius() float32 { return s.radius }

// Angle returns the cone half-angle in radians, or 0 for other kinds.
func (s Shape3D) Angle() float32 { return s.angle }

// Width returns the X extent of a box shape, or 0 for other kinds.
func (s Shape3D) Width() float32 { return s.width }

// Height returns the Y extent of a box shape, or 0 for other kinds.
func (s Shape3D) Height() float32 { return s.height }

// Depth returns the Z extent of a box shape, or 0 for other kinds.
func (s Shape3D) Depth() float32 { return s.depth }

// ConeLength returns the length of a cone frustum along Direction, or 0 when unset.
func (s Shape3D) ConeLength() float32 { return s.coneLength }

// ArcAngle returns the angular sector limit in radians (0 when unset, meaning full 2π).
func (s Shape3D) ArcAngle() float32 { return s.arc }

// HasThickness reports whether an explicit Thickness fraction was configured on s.
func (s Shape3D) HasThickness() bool { return s.hasThickness }

// ThicknessValue returns the configured thickness fraction in [0, 1] (or 1 when unset).
func (s Shape3D) ThicknessValue() float32 {
	if !s.hasThickness {
		if s.EmitFrom == EmitFromShell {
			return 0
		}
		return 1
	}
	return s.thickness
}

// RingThick3D returns a 3D ring shape that emits particles uniformly over the annulus between inner and radius in the plane perpendicular to Direction: inner 0 fills a disc, and inner equal to radius emits on the circumference as [Ring3D] does. An inner radius at or above radius emits on the circumference, and a negative one is treated as 0; a definition file refuses both.
func RingThick3D(radius, inner float32) Shape3D {
	return Shape3D{kind: Shape3DRing, radius: radius, innerRadius: inner, hasInnerRadius: true}
}

// InnerRadius returns the inner radius of a ring built by [RingThick3D] as passed, before emission clamps it to [0, radius], and true; it returns 0 and false for a [Ring3D] circumference ring and for other kinds.
func (s Shape3D) InnerRadius() (inner float32, ok bool) {
	if s.kind != Shape3DRing || !s.hasInnerRadius {
		return 0, false
	}
	return s.innerRadius, true
}

// String returns the canonical string name of the 3D shape kind.
func (s Shape3D) String() string { return s.kind.String() }

// Kind returns the emission geometry of s.
func (s Shape3D) Kind() Shape3DKind { return s.kind }

// BillboardMode3D selects how [Emitter3D] orients each particle quad toward the camera when packing GPU instances.
type BillboardMode3D uint8

const (
	// BillboardSpherical aligns every particle quad with the camera's view plane (right and up axes), applying per-particle roll rotation. This is the zero value and fastest mode.
	BillboardSpherical BillboardMode3D = iota
	// BillboardCylindrical locks each quad's up axis to [Emitter3D.Axis] (defaulting to +Y) and rotates only around that axis to face the camera.
	BillboardCylindrical
	// BillboardStretched aligns each quad's height axis with the particle's velocity vector and stretches its length proportionally to speed while facing the camera across the velocity axis.
	BillboardStretched
	// BillboardHorizontal lies in the world plane normal to [Emitter3D.Axis] (defaulting to +Y, i.e. the world XZ plane), applying per-particle roll around that normal regardless of camera angle.
	BillboardHorizontal
	// BillboardFixed faces the configured [Emitter3D.Axis] normal (defaulting to +Z; transformed by [Emitter3D.Rotation] in SpaceLocal), applying per-particle roll around that normal.
	BillboardFixed
	// BillboardVelocity aligns each quad's height axis with the particle's velocity vector while facing the camera across the velocity axis, without stretching its length.
	BillboardVelocity
)

// String returns the canonical string name of the billboard mode.
func (m BillboardMode3D) String() string {
	switch m {
	case BillboardCylindrical:
		return "cylindrical"
	case BillboardStretched:
		return "stretched"
	case BillboardHorizontal:
		return "horizontal"
	case BillboardFixed:
		return "fixed"
	case BillboardVelocity:
		return "velocity"
	default:
		return "spherical"
	}
}

// ParticleBlendMode selects how 3D particles blend into the color target in a GPU pipeline.
type ParticleBlendMode uint8

const (
	// BlendAlpha uses standard non-premultiplied alpha blending (srcAlpha, 1-srcAlpha). Call [Emitter3D.SortByDepth] before packing for correct transparency order.
	BlendAlpha ParticleBlendMode = iota
	// BlendAdditive uses additive blending (srcAlpha, 1). Order-independent, so depth sorting is unnecessary for fire, sparks and glow effects.
	BlendAdditive
	// BlendPremultiplied uses premultiplied alpha blending (1, 1-srcAlpha). Color, ColorCurve and AlphaCurve stay straight-alpha inputs as for the other modes: the pipelines from [NewParticlePipeline], [NewMeshParticlePipeline] and [NewTrail3DPipeline] multiply RGB by alpha in the fragment shader, so a particle fading to alpha 0 fades out. Call [Emitter3D.SortByDepth] before packing.
	BlendPremultiplied
	// BlendMultiply multiplies the destination color by the source color (dst, 0).
	BlendMultiply
	// BlendOpaque replaces the destination color with no blending and draws in the opaque stage by default.
	BlendOpaque
)

// String returns the canonical string name of the blend mode.
func (m ParticleBlendMode) String() string {
	switch m {
	case BlendAdditive:
		return "additive"
	case BlendPremultiplied:
		return "premultiplied"
	case BlendMultiply:
		return "multiply"
	case BlendOpaque:
		return "opaque"
	default:
		return "alpha"
	}
}

// ParticleSortMode selects how an [Emitter3D] orders its live particles before packing GPU instances.
type ParticleSortMode uint8

const (
	// SortDefault uses SortDepth for alpha, premultiplied, and multiply blends, and SortNone for additive and opaque blends.
	SortDefault ParticleSortMode = iota
	// SortDepth sorts live particles back-to-front along camera forward.
	SortDepth
	// SortOldestFirst draws particles in ascending spawn order (oldest first, newest on top), preserved across swap-removals.
	SortOldestFirst
	// SortYoungestFirst draws particles in descending spawn order (newest first, oldest on top), preserved across swap-removals.
	SortYoungestFirst
	// SortNone skips per-particle sorting and packs live particles in storage order.
	SortNone
)

// String returns the canonical string name of the sort mode ("" for SortDefault).
func (m ParticleSortMode) String() string {
	switch m {
	case SortDepth:
		return "depth"
	case SortOldestFirst:
		return "oldestFirst"
	case SortYoungestFirst:
		return "youngestFirst"
	case SortNone:
		return "none"
	default:
		return ""
	}
}

// Particle3D is a read-only snapshot of one live particle in an [Emitter3D].
type Particle3D struct {
	// Position is the particle's position in world space (or emitter-local space when Space is SpaceLocal).
	Position math3d.Vec3
	// Velocity is the particle's velocity in world units per second.
	Velocity math3d.Vec3
	// Age is how long the particle has lived so far.
	Age time.Duration
	// Lifetime is how long the particle lives before expiring.
	Lifetime time.Duration
	// Size is the particle's world-space quad size after applying SizeCurve.
	Size float32
	// SizeScale is the per-axis scale multiplier applied to billboards (X, Y) and mesh instances (X, Y, Z); (1, 1, 1) when isotropic.
	SizeScale math3d.Vec3
	// Alpha is the particle's opacity in [0, 1] after applying AlphaCurve and ColorCurve.
	Alpha float32
	// Rotation is the particle's roll angle in radians.
	Rotation float32
	// Color is the particle's RGB color evaluated from ColorCurve (or Emitter3D.Color when empty) with alpha in the low byte.
	Color core.Color
	// Intensity is the particle's HDR/emissive RGB multiplier evaluated from Emitter3D.Intensity and IntensityCurve (1 by default).
	Intensity float32
	// Orientation is the particle's 3D orientation quaternion used for mesh particle instances.
	Orientation math3d.Quat
	// Frame is the current flipbook frame index (0 when Flipbook is inactive).
	Frame int
	// UVRect is the flipbook texture sub-rectangle (uOffset, vOffset, uScale, vScale); (0, 0, 1, 1) when Flipbook is inactive.
	UVRect [4]float32
	// PointUV is the UV of the shape point the particle spawned at, for a points shape with UVs ([PointCloud3D]); zero otherwise.
	PointUV [2]float32
}

// EmitParams3D overrides individual spawn properties for one [Emitter3D.Emit], [GPUEmitter3D.Emit], or [SimulatedEmitter3D.Emit] call.
// Position and velocity require HasPosition / HasVelocity because zero is a valid value; other unset fields fall back to the emitter's configuration.
type EmitParams3D struct {
	// HasPosition enables the Position override (subject to Shape offset) without moving the emitter.
	HasPosition bool
	Position    math3d.Vec3
	// HasVelocity enables the Velocity override, replacing SpeedMin/SpeedMax and direction sampling.
	HasVelocity bool
	Velocity    math3d.Vec3
	// Color, when non-zero, overrides the particle's color (its alpha multiplies AlphaCurve).
	Color core.Color
	// Size, when positive, overrides SizeMin/SizeMax (multiplied by SizeCurve and any per-axis SizeScale).
	Size float32
	// Lifetime, when positive, overrides LifetimeMin/LifetimeMax.
	Lifetime time.Duration
}

// Bounds3D is an emitter-local visibility bounding box defined by its center and full size (width, height, depth).
// When set on Emitter3DConfig or Emitter3D.FixedBounds, Emitter3D.Bounds transforms this box instead of computing dynamic bounds over live particles.
type Bounds3D struct {
	Center math3d.Vec3
	Size   math3d.Vec3
}

// Emitter3DConfig is a serializable, reloadable snapshot of an [Emitter3D]'s configuration.
type Emitter3DConfig struct {
	// Simulation selects the simulator [NewSimulatedEmitter3D] runs: empty and "cpu" an [Emitter3D], "gpu" a [GPUEmitter3D] on devices with compute shaders.
	Simulation string
	// FallbackMaxParticles, when positive, replaces MaxParticles whenever a "gpu" definition simulates on the CPU: on devices without compute shaders and in scenes, effects and cutscene timelines (see [CPUConfig3D]).
	FallbackMaxParticles int
	Position             math3d.Vec3
	Direction            math3d.Vec3
	DirectionMode        DirectionMode
	Spherize             float32
	RandomizeDirection   float32
	Up                   math3d.Vec3
	Rotation             math3d.Quat
	Space                SimulationSpace
	Shape                Shape3D
	Billboard            BillboardMode3D
	Blend                ParticleBlendMode
	AlphaCutoff          float32
	DepthWrite           *bool
	Sort                 ParticleSortMode
	SortPriority         int
	StretchFactor        float32
	StretchMin           float32
	StretchMax           float32
	Axis                 math3d.Vec3
	Rate                 float32
	RateCurve            FloatCurve
	RateCurveDuration    time.Duration
	// Bursts schedules automatic bursts of particles at elapsed emitter times during Step, as [Emitter.Bursts] does in 2D.
	Bursts  []Burst
	Prewarm time.Duration
	// MaxParticles caps how many particles may be live at once, 256 when 0 or less.
	MaxParticles int
	Overflow     OverflowPolicy
	// MaxTotalParticles caps total live particles across this emitter and all nested sub-emitters (0 uses a safe default hierarchy budget).
	MaxTotalParticles    int
	LifetimeMin          time.Duration
	LifetimeMax          time.Duration
	SpeedMin             float32
	SpeedMax             float32
	Spread               float32
	Drag                 float32
	DragQuadratic        float32
	DragMultipliedBySize bool
	// Gravity is constant world-space acceleration applied to live particles in world units per second squared; a SpaceLocal emitter's Rotation does not turn it.
	Gravity              math3d.Vec3
	GravityScale         float32
	GravityScaleCurve    FloatCurve
	VelocityOverLifetime VelocityOverLifetime3D
	SpeedModifier        FloatCurve
	LimitVelocity        LimitVelocity
	OrbitVelocity        FloatCurve
	RadialAccel          FloatCurve
	TangentialAccel      FloatCurve
	Damping              FloatCurve
	SizeMin              float32
	SizeMax              float32
	SizeScaleMin         math3d.Vec3
	SizeScaleMax         math3d.Vec3
	InitialRotationMin   float32
	InitialRotationMax   float32
	RotationSpeedMin     float32
	RotationSpeedMax     float32
	AngularVelocityMin   math3d.Vec3
	AngularVelocityMax   math3d.Vec3
	AlignToVelocity      bool
	SizeCurve            FloatCurve
	SizeCurveMax         FloatCurve
	AlphaCurve           FloatCurve
	AlphaCurveMax        FloatCurve
	RotationCurve        FloatCurve
	RotationCurveMax     FloatCurve
	ColorCurve           ColorCurve
	StartColor           ColorCurve
	Color                core.Color
	Intensity            float32
	IntensityCurve       FloatCurve
	Flipbook             Flipbook3D
	CollisionRadius      float32
	Colliders            []Collider3D
	Attractors           []Attractor3D
	Turbulence           Turbulence3D
	Trail                *Trail3DConfig
	SubEmitters          []SubEmitterRule3D
	DrawPasses           []DrawPass3D
	// Bounds optionally specifies fixed emitter-local visibility bounds used instead of dynamic particle bounds.
	Bounds *Bounds3D
	Seed   uint64
}

func (c Emitter3DConfig) clone() Emitter3DConfig {
	return c.cloneWithDepth(0)
}

func (c Emitter3DConfig) cloneWithDepth(depth int) Emitter3DConfig {
	out := c
	out.Shape = c.Shape.clone()
	if len(c.RateCurve) > 0 {
		out.RateCurve = append(FloatCurve(nil), c.RateCurve...)
	}
	if len(c.Bursts) > 0 {
		out.Bursts = append([]Burst(nil), c.Bursts...)
	}
	if len(c.GravityScaleCurve) > 0 {
		out.GravityScaleCurve = append(FloatCurve(nil), c.GravityScaleCurve...)
	}
	out.VelocityOverLifetime = c.VelocityOverLifetime.clone()
	if len(c.SpeedModifier) > 0 {
		out.SpeedModifier = append(FloatCurve(nil), c.SpeedModifier...)
	}
	out.LimitVelocity = c.LimitVelocity.clone()
	if len(c.OrbitVelocity) > 0 {
		out.OrbitVelocity = append(FloatCurve(nil), c.OrbitVelocity...)
	}
	if len(c.RadialAccel) > 0 {
		out.RadialAccel = append(FloatCurve(nil), c.RadialAccel...)
	}
	if len(c.TangentialAccel) > 0 {
		out.TangentialAccel = append(FloatCurve(nil), c.TangentialAccel...)
	}
	if len(c.Damping) > 0 {
		out.Damping = append(FloatCurve(nil), c.Damping...)
	}
	if len(c.SizeCurve) > 0 {
		out.SizeCurve = append(FloatCurve(nil), c.SizeCurve...)
	}
	if len(c.SizeCurveMax) > 0 {
		out.SizeCurveMax = append(FloatCurve(nil), c.SizeCurveMax...)
	}
	if len(c.AlphaCurve) > 0 {
		out.AlphaCurve = append(FloatCurve(nil), c.AlphaCurve...)
	}
	if len(c.AlphaCurveMax) > 0 {
		out.AlphaCurveMax = append(FloatCurve(nil), c.AlphaCurveMax...)
	}
	if len(c.RotationCurve) > 0 {
		out.RotationCurve = append(FloatCurve(nil), c.RotationCurve...)
	}
	if len(c.RotationCurveMax) > 0 {
		out.RotationCurveMax = append(FloatCurve(nil), c.RotationCurveMax...)
	}
	if len(c.ColorCurve) > 0 {
		out.ColorCurve = append(ColorCurve(nil), c.ColorCurve...)
	}
	if len(c.StartColor) > 0 {
		out.StartColor = append(ColorCurve(nil), c.StartColor...)
	}
	if len(c.IntensityCurve) > 0 {
		out.IntensityCurve = append(FloatCurve(nil), c.IntensityCurve...)
	}
	if c.DepthWrite != nil {
		dw := *c.DepthWrite
		out.DepthWrite = &dw
	}
	if len(c.Colliders) > 0 {
		out.Colliders = make([]Collider3D, len(c.Colliders))
		for i := range c.Colliders {
			out.Colliders[i] = c.Colliders[i].clone()
		}
	}
	if len(c.Attractors) > 0 {
		out.Attractors = make([]Attractor3D, len(c.Attractors))
		for i := range c.Attractors {
			out.Attractors[i] = c.Attractors[i].clone()
		}
	}
	if c.Trail != nil {
		tc := c.Trail.clone()
		out.Trail = &tc
	}
	if len(c.SubEmitters) > 0 && depth < maxSubEmitterDepth3D {
		out.SubEmitters = make([]SubEmitterRule3D, len(c.SubEmitters))
		for i := range c.SubEmitters {
			out.SubEmitters[i] = c.SubEmitters[i].cloneWithDepth(depth + 1)
		}
	} else {
		out.SubEmitters = nil
	}
	if len(c.DrawPasses) > 0 {
		out.DrawPasses = make([]DrawPass3D, len(c.DrawPasses))
		for i, dp := range c.DrawPasses {
			if len(dp.MeshPaths) > 0 {
				dp.MeshPaths = append([]string(nil), dp.MeshPaths...)
			}
			if len(dp.MeshWeights) > 0 {
				dp.MeshWeights = append([]float32(nil), dp.MeshWeights...)
			}
			out.DrawPasses[i] = dp
		}
	}
	if c.Bounds != nil {
		b := *c.Bounds
		out.Bounds = &b
	}
	return out
}

// Emitter3D spawns, updates and packs 3D particles deterministically from a seeded PRNG for instanced GPU rendering.
//
// It shares the emitter model of 2D [Emitter] (Rate, MaxParticles, LifetimeMin/Max, SpeedMin/Max, curves, SimulationSpace, Seed, Burst, Clear, Reset) and stores live particles in dense structure-of-arrays slices with swap-remove expiration so stepping and packing 10,000 particles allocates zero memory in steady state.
//
// Two emitters configured with the same fields and Seed and stepped identically produce bit-for-bit identical particles and packed GPU instance bytes.
type Emitter3D struct {
	// Simulation records which simulator the definition asks for; an Emitter3D always simulates on the CPU, and [NewSimulatedEmitter3D] reads it to choose.
	Simulation string
	// FallbackMaxParticles records the definition's CPU fallback cap; see [Emitter3DConfig.FallbackMaxParticles].
	FallbackMaxParticles int
	// Position is the emitter's world-space origin.
	Position math3d.Vec3
	// Direction is the primary emission axis; zero defaults to +Y (0, 1, 0).
	Direction math3d.Vec3
	// DirectionMode selects whether initial velocity uses Direction (DirectionModeFixed, default) or the shape's outward normal/radial direction (DirectionModeShapeNormal).
	DirectionMode DirectionMode
	// Spherize blends each particle's emission direction toward the outward spherical direction from the shape center, in [0, 1]. Zero leaves the direction unchanged bit-for-bit.
	Spherize float32
	// RandomizeDirection blends each particle's emission direction with a uniform random 3D unit direction, in [0, 1]. Zero disables randomization.
	RandomizeDirection float32
	// Up is the reference up axis used to build the emitter's local frame; zero picks a deterministic perpendicular axis.
	Up math3d.Vec3
	// Rotation is an optional emitter orientation quaternion; zero is treated as identity. In SpaceLocal it rotates all live particles when packing; in SpaceWorld it rotates spawned offsets and velocities.
	Rotation math3d.Quat
	// Scale is an optional runtime emitter scale multiplier applied to emission shape offsets, spawned particle sizes, and FixedBounds; zero means (1, 1, 1).
	Scale math3d.Vec3
	// Space controls whether particles simulate in world coordinates (SpaceWorld, default) or emitter-local coordinates (SpaceLocal).
	Space SimulationSpace
	// Shape controls where new particles spawn relative to Position; its zero value is Point3D.
	Shape Shape3D
	// Billboard selects how quads face the camera when AppendInstances packs GPU data.
	Billboard BillboardMode3D
	// Blend records the preferred GPU blend mode for pipelines built for this emitter.
	Blend ParticleBlendMode
	// AlphaCutoff discards fragments whose final alpha is below this threshold in (0, 1]; 0 disables alpha clipping.
	AlphaCutoff float32
	// DepthWrite overrides whether the emitter writes to the depth buffer. When nil, defaults to true for BlendOpaque or AlphaCutoff > 0 and false otherwise.
	DepthWrite *bool
	// Sort selects how live particles are ordered before packing (SortDefault uses SortDepth for alpha/premultiplied/multiply and SortNone for additive/opaque).
	Sort ParticleSortMode
	// SortPriority biases emitter draw order in scenemodel before origin depth (higher draws later / on top).
	SortPriority int
	// StretchFactor scales velocity elongation in seconds for BillboardStretched (length = size + speed * StretchFactor); <= 0 defaults to 0.05.
	StretchFactor float32
	// StretchMin clamps the velocity-stretch length from below as a multiple of quad size when > 0.
	StretchMin float32
	// StretchMax clamps the velocity-stretch length from above as a multiple of quad size when > 0.
	StretchMax float32
	// Axis is the locked world up axis for BillboardCylindrical (default +Y), plane normal for BillboardHorizontal (default +Y), or facing normal for BillboardFixed (default +Z).
	Axis math3d.Vec3
	// Rate is how many particles emit per second during Step/Update; 0 or less disables continuous emission.
	Rate float32
	// RateCurve optionally scales Rate over RateCurveDuration; empty leaves Rate constant.
	RateCurve FloatCurve
	// RateCurveDuration is the elapsed duration over which RateCurve is evaluated; values after the end hold the last stop.
	RateCurveDuration time.Duration
	// Bursts schedules automatic bursts during Step: each fires Count particles (or a random count up to CountMax, with chance Probability) when the emitter's elapsed time reaches Time, and again every Interval for Cycles firings in all, respecting MaxParticles and Overflow. Clear, Reset and RestartBursts restart the schedule, and while ReduceFlashes reports true the firings share the MaxReducedBurstsPerSecond limit with Burst. Advance fires none.
	Bursts []Burst
	// Prewarm is how long the emitter simulates in fixed steps before the first draw when constructed or started; zero disables prewarm.
	Prewarm time.Duration
	// MaxParticles caps how many particles may be live at once, 256 when 0 or less.
	MaxParticles int
	// Overflow controls what happens when emission reaches MaxParticles (OverflowDrop by default, or OverflowKillOldest).
	Overflow OverflowPolicy
	// MaxTotalParticles caps total live particles across this emitter and all nested sub-emitters (0 uses a safe default hierarchy budget).
	MaxTotalParticles int
	// LifetimeMin and LifetimeMax give how long each particle lives; both 0 defaults to one second, and a LifetimeMax below LifetimeMin matches LifetimeMin.
	LifetimeMin, LifetimeMax time.Duration
	// SpeedMin and SpeedMax give each particle's initial speed in world units per second.
	SpeedMin, SpeedMax float32
	// Spread is the emission cone half-angle in radians around Direction, clamped to [0, pi]. Zero emits straight along Direction; pi emits uniformly in all directions.
	Spread float32
	// Drag is exponential linear velocity damping in 1/s (>= 0); zero disables drag.
	Drag float32
	// DragQuadratic applies quadratic velocity drag dv/dt = -DragQuadratic * v^2 (>= 0); zero disables quadratic drag.
	DragQuadratic float32
	// DragMultipliedBySize scales linear Drag, Damping, and DragQuadratic by each particle's current size when true.
	DragMultipliedBySize bool
	// Gravity is constant world-space acceleration applied to live particles in world units per second squared; a SpaceLocal emitter's Rotation does not turn it.
	Gravity math3d.Vec3
	// GravityScale multiplies the external world gravity set via SetWorldGravity and adds it to Gravity; 0 leaves world gravity unused unless GravityScaleCurve is set.
	GravityScale float32
	// GravityScaleCurve optionally scales the external world gravity over normalized age t in [0, 1] (multiplying GravityScale when non-zero, or used directly when GravityScale is 0).
	GravityScaleCurve FloatCurve
	// VelocityOverLifetime adds a per-axis velocity offset evaluated over normalized age t in [0, 1].
	VelocityOverLifetime VelocityOverLifetime3D
	// SpeedModifier optionally multiplies each particle's effective movement speed over normalized age t in [0, 1].
	SpeedModifier FloatCurve
	// LimitVelocity caps particle speed over normalized age t in [0, 1] with configurable dampen in [0, 1].
	LimitVelocity LimitVelocity
	// OrbitVelocity rotates particles around the emitter's Direction axis at angular velocity (rad/s) evaluated over normalized age t.
	OrbitVelocity FloatCurve
	// RadialAccel accelerates particles away from the emitter origin (world units/s²) evaluated over normalized age t.
	RadialAccel FloatCurve
	// TangentialAccel accelerates particles perpendicular to the radial direction and emitter axis (world units/s²) over normalized age t.
	TangentialAccel FloatCurve
	// Damping lowers particle speed linearly (world units/s²) over normalized age t, stopping at zero without reversing.
	Damping FloatCurve
	// SizeMin and SizeMax give each particle's base world-space quad size before SizeCurve; both <= 0 defaults to 1.
	SizeMin, SizeMax float32
	// SizeScaleMin and SizeScaleMax optionally scale particles per axis (billboard width/height and mesh X/Y/Z); zero leaves particles isotropic.
	SizeScaleMin, SizeScaleMax math3d.Vec3
	// InitialRotationMin and InitialRotationMax give each particle's starting roll angle in radians.
	InitialRotationMin, InitialRotationMax float32
	// RotationSpeedMin and RotationSpeedMax give each particle's roll angular velocity in radians per second.
	RotationSpeedMin, RotationSpeedMax float32
	// AngularVelocityMin and AngularVelocityMax give each mesh particle's 3D angular velocity in radians per second around X, Y, Z.
	AngularVelocityMin, AngularVelocityMax math3d.Vec3
	// AlignToVelocity aligns each mesh particle's orientation along its velocity vector during Step.
	AlignToVelocity bool
	// SizeCurve scales each particle's base size over its normalized age in [0, 1]; empty scales by 1.
	SizeCurve FloatCurve
	// SizeCurveMax, when non-empty, interpolates with SizeCurve using a per-particle random factor drawn at spawn.
	SizeCurveMax FloatCurve
	// AlphaCurve fades each particle over its normalized age in [0, 1]; empty keeps opacity at 1.
	AlphaCurve FloatCurve
	// AlphaCurveMax, when non-empty, interpolates with AlphaCurve using a per-particle random factor drawn at spawn.
	AlphaCurveMax FloatCurve
	// RotationCurve adds roll rotation in radians over a particle's normalized age in [0, 1]; empty adds 0.
	RotationCurve FloatCurve
	// RotationCurveMax, when non-empty, interpolates with RotationCurve using a per-particle random factor drawn at spawn.
	RotationCurveMax FloatCurve
	// ColorCurve evaluates a color over each particle's normalized age in [0, 1]; empty uses Color (or opaque white when Color is 0).
	ColorCurve ColorCurve
	// StartColor, when non-empty, samples a random gradient color once per particle at spawn and multiplies it component-wise with Color or ColorCurve.
	StartColor ColorCurve
	// Color is the base particle color used when ColorCurve is empty; zero means opaque white (0xffffffff).
	Color core.Color
	// Intensity scales particle RGB in the shader for HDR/emissive rendering while keeping packed color 8-bit; <= 0 defaults to 1.
	Intensity float32
	// IntensityCurve optionally scales Intensity over normalized particle age in [0, 1]; empty multiplies by 1.
	IntensityCurve FloatCurve
	// Flipbook configures animated grid-atlas UV playback for 3D particles.
	Flipbook Flipbook3D
	// CollisionRadius is each particle's collision sphere radius in world units (>= 0).
	CollisionRadius float32
	// Colliders lists 3D obstacles (planes, boxes, spheres, SDFs, height fields, raycast callbacks) that particles collide against.
	Colliders []Collider3D
	// Attractors lists sphere, box, and vector-field attractors applied during Step.
	Attractors []Attractor3D
	// Turbulence configures seeded 3D curl-of-value-noise turbulence applied during Step.
	Turbulence Turbulence3D
	// Trail configures optional per-particle 3D ribbon or tube trails.
	Trail *Trail3DConfig
	// SubEmitters configures child emitters triggered on particle start, end, collision, or constantly while alive.
	SubEmitters []SubEmitterRule3D
	// DrawPasses optionally declares one or more quad, mesh, or trail draw passes for serialized 3D particle definitions.
	DrawPasses []DrawPass3D
	// FixedBounds optionally specifies emitter-local visibility bounds returned (transformed by the emitter) by Bounds instead of dynamic per-particle bounds.
	FixedBounds *Bounds3D
	// Seed seeds the emitter's PCG PRNG for deterministic emission and motion.
	Seed uint64
	// ReduceFlashes, when set, is asked during Step and Burst; while it reports true, Burst calls are rate-limited to at most MaxReducedBurstsPerSecond (3) per simulated second, particle and trail opacity is capped at ReducedFlashAlpha (0.25), and saturated-red particle and trail colors are desaturated. Child sub-emitters that set no ReduceFlashes of their own follow it, nested children included. Pass an a11y.Assist's ReduceFlashes.
	ReduceFlashes func() bool

	// Dense structure-of-arrays particle storage (0..count-1 are live).
	count      int
	pos        []math3d.Vec3
	vel        []math3d.Vec3
	age        []float32
	life       []float32
	invLife    []float32
	baseSize   []float32
	initRot    []float32
	rotSpeed   []float32
	size       []float32
	rot        []float32
	alpha      []float32
	color      []core.Color
	orient     []math3d.Quat
	angVel     []math3d.Vec3
	frameStart []int32
	frameIdx   []int32

	// Optional per-particle contact-entry flag (populated when Colliders are used).
	inContact []bool
	// Optional per-particle stuck flag (allocated only when a CollideStick collider is used).
	stuck []bool

	// Optional per-particle emission control storage (allocated only when the corresponding feature is used).
	spawnSeq    []uint64
	nextSeq     uint64
	sizeScale   []math3d.Vec3
	startColor  []core.Color
	colorMode   []uint8
	curveFactor []float32
	// meshRoll holds a deterministic [0, 1) draw per particle when any mesh draw pass lists multiple meshPaths.
	meshRoll []float32
	// pointUV is the UV of the shape point each particle spawned at, allocated once a points shape with UVs spawns.
	pointUV [][2]float32

	// Per-attractor velocity blend of tight vector fields for the current step (0 for every other attractor), refilled by Step.
	fieldBlend []float32

	// Optional per-particle anchor for SpaceLocal sub-emitters (prevents trigger-to-trigger teleportation).
	anchorPos []math3d.Vec3
	hasAnchor []bool

	// Optional per-particle constant sub-emitter accumulators: stride = constSubStride.
	subAcc         []float32
	constSubStride int

	// External world gravity acceleration (e.g. from game.yaml physics.gravity3D), scaled by GravityScale / GravityScaleCurve.
	worldGravity math3d.Vec3

	// Per-particle 3D trails and pool (only populated when Trail != nil).
	particleTrails []*particleTrail3D
	fadingTrails   []*particleTrail3D
	trailPool      []*particleTrail3D
	// trailStyle is an immutable snapshot of Trail shared by the trails that fade out under it; it is replaced only when Trail's content changes.
	trailStyle *Trail3DConfig

	// Managed child sub-emitters and recursion depth.
	children []*Emitter3D
	subDepth int
	// inheritedReduceFlashes is the parent's effective ReduceFlashes, used by a child sub-emitter whose own ReduceFlashes is nil.
	inheritedReduceFlashes func() bool

	// Deterministic PRNG, simulated time, and continuous emission state.
	rng     *rand.Rand
	seeded  bool
	emitAcc float64
	simTime float32

	// Simulated time, recent burst times for ReduceFlashes burst rate limiting, the elapsed time the burst schedule counts from, and how many times each scheduled burst has fired.
	elapsed    time.Duration
	burstTimes []time.Duration
	burstStart time.Duration
	burstFired []int64

	// Reusable scratch buffers for zero-allocation depth sorting (4-pass LSB radix sort).
	sortKeys  []uint32
	sortOrder []int32
	sortTmpK  []uint32
	sortTmpO  []int32
	sorted    bool

	// Reusable scratch for parallel workers and frame-invariant attractor/collider state.
	workerBounds   []math3d.AABB
	stepParams     step3DParams
	packParams     packQuadParams
	prepAttractors []preppedAttractor3D
	prepColliders  []preppedCollider3D

	paused        bool
	speedScale    float64
	speedScaleSet bool

	// Conservative visibility bounds updated during Step/Advance/Emit without a second pass.
	dynBounds      math3d.AABB
	dynBoundsLocal bool
	trailBounds    math3d.AABB
}

// NewEmitter3D constructs an [Emitter3D] initialized from cfg. If cfg.Prewarm > 0, it prewarms the emitter deterministically in DefaultPrewarmStep increments before returning.
func NewEmitter3D(cfg Emitter3DConfig) *Emitter3D {
	e := &Emitter3D{
		dynBounds:   math3d.AABBEmpty(),
		trailBounds: math3d.AABBEmpty(),
	}
	e.ReloadConfig(cfg)
	if cfg.Prewarm > 0 {
		e.simulateSilent(cfg.Prewarm, DefaultPrewarmStep)
	}
	return e
}

// SetWorldGravity sets the external world gravity acceleration (for example from game.yaml physics.gravity3D) scaled by GravityScale and GravityScaleCurve.
// It also updates existing child sub-emitters.
func (e *Emitter3D) SetWorldGravity(g math3d.Vec3) {
	if e == nil {
		return
	}
	e.worldGravity = g
	for _, ch := range e.children {
		if ch != nil {
			ch.SetWorldGravity(g)
		}
	}
}

// WorldGravity returns the external world gravity acceleration last set with SetWorldGravity.
func (e *Emitter3D) WorldGravity() math3d.Vec3 {
	if e == nil {
		return math3d.Vec3{}
	}
	return e.worldGravity
}

// Config returns a deep-copied [Emitter3DConfig] reflecting the emitter's current settings.
func (e *Emitter3D) Config() Emitter3DConfig {
	return Emitter3DConfig{
		Simulation:           e.Simulation,
		FallbackMaxParticles: e.FallbackMaxParticles,
		Position:             e.Position,
		Direction:            e.Direction,
		DirectionMode:        e.DirectionMode,
		Spherize:             e.Spherize,
		RandomizeDirection:   e.RandomizeDirection,
		Up:                   e.Up,
		Rotation:             e.Rotation,
		Space:                e.Space,
		Shape:                e.Shape,
		Billboard:            e.Billboard,
		Blend:                e.Blend,
		AlphaCutoff:          e.AlphaCutoff,
		DepthWrite:           e.DepthWrite,
		Sort:                 e.Sort,
		SortPriority:         e.SortPriority,
		StretchFactor:        e.StretchFactor,
		StretchMin:           e.StretchMin,
		StretchMax:           e.StretchMax,
		Axis:                 e.Axis,
		Rate:                 e.Rate,
		RateCurve:            e.RateCurve,
		RateCurveDuration:    e.RateCurveDuration,
		Bursts:               e.Bursts,
		Prewarm:              e.Prewarm,
		MaxParticles:         e.MaxParticles,
		Overflow:             e.Overflow,
		MaxTotalParticles:    e.MaxTotalParticles,
		LifetimeMin:          e.LifetimeMin,
		LifetimeMax:          e.LifetimeMax,
		SpeedMin:             e.SpeedMin,
		SpeedMax:             e.SpeedMax,
		Spread:               e.Spread,
		Drag:                 e.Drag,
		DragQuadratic:        e.DragQuadratic,
		DragMultipliedBySize: e.DragMultipliedBySize,
		Gravity:              e.Gravity,
		GravityScale:         e.GravityScale,
		GravityScaleCurve:    e.GravityScaleCurve,
		VelocityOverLifetime: e.VelocityOverLifetime,
		SpeedModifier:        e.SpeedModifier,
		LimitVelocity:        e.LimitVelocity,
		OrbitVelocity:        e.OrbitVelocity,
		RadialAccel:          e.RadialAccel,
		TangentialAccel:      e.TangentialAccel,
		Damping:              e.Damping,
		SizeMin:              e.SizeMin,
		SizeMax:              e.SizeMax,
		SizeScaleMin:         e.SizeScaleMin,
		SizeScaleMax:         e.SizeScaleMax,
		InitialRotationMin:   e.InitialRotationMin,
		InitialRotationMax:   e.InitialRotationMax,
		RotationSpeedMin:     e.RotationSpeedMin,
		RotationSpeedMax:     e.RotationSpeedMax,
		AngularVelocityMin:   e.AngularVelocityMin,
		AngularVelocityMax:   e.AngularVelocityMax,
		AlignToVelocity:      e.AlignToVelocity,
		SizeCurve:            e.SizeCurve,
		SizeCurveMax:         e.SizeCurveMax,
		AlphaCurve:           e.AlphaCurve,
		AlphaCurveMax:        e.AlphaCurveMax,
		RotationCurve:        e.RotationCurve,
		RotationCurveMax:     e.RotationCurveMax,
		ColorCurve:           e.ColorCurve,
		StartColor:           e.StartColor,
		Color:                e.Color,
		Intensity:            e.Intensity,
		IntensityCurve:       e.IntensityCurve,
		Flipbook:             e.Flipbook,
		CollisionRadius:      e.CollisionRadius,
		Colliders:            e.Colliders,
		Attractors:           e.Attractors,
		Turbulence:           e.Turbulence,
		Trail:                e.Trail,
		SubEmitters:          e.SubEmitters,
		DrawPasses:           e.DrawPasses,
		Bounds:               e.FixedBounds,
		Seed:                 e.Seed,
	}.clone()
}

// ReloadConfig applies cfg to e without clearing live particles or resetting the PRNG. If the new MaxParticles is smaller than the live particle count, excess particles are dropped.
//
// A definition cannot carry runtime callbacks, so ReloadConfig keeps e's: a [Collider3D]'s SDFFunc, HeightField and Raycast, an [Attractor3D]'s VectorFieldFn, and the [MeshSurface3D] of a mesh Shape stay when the entry of cfg at the same index (the Shape, for the surface) has the same kind and no callback of its own, and a mesh Shape also names the same mesh path. Sub-emitter rules keep theirs the same way.
func (e *Emitter3D) ReloadConfig(cfg Emitter3DConfig) {
	c := cfg.clone()
	c.keepRuntimeCallbacks(e.Shape, e.Colliders, e.Attractors, e.SubEmitters)
	fadeStyle := e.trailStyle
	if c.Trail == nil && e.Trail != nil {
		fadeStyle = e.currentTrailStyle()
	}
	e.Simulation = c.Simulation
	e.FallbackMaxParticles = c.FallbackMaxParticles
	e.Position = c.Position
	e.Direction = c.Direction
	e.DirectionMode = c.DirectionMode
	e.Spherize = c.Spherize
	e.RandomizeDirection = c.RandomizeDirection
	e.Up = c.Up
	e.Rotation = c.Rotation
	e.Space = c.Space
	e.Shape = c.Shape
	e.Billboard = c.Billboard
	e.Blend = c.Blend
	e.AlphaCutoff = c.AlphaCutoff
	e.DepthWrite = c.DepthWrite
	e.Sort = c.Sort
	e.SortPriority = c.SortPriority
	e.StretchFactor = c.StretchFactor
	e.StretchMin = c.StretchMin
	e.StretchMax = c.StretchMax
	e.Axis = c.Axis
	e.Rate = c.Rate
	e.RateCurve = c.RateCurve
	e.RateCurveDuration = c.RateCurveDuration
	e.Bursts = c.Bursts
	e.Prewarm = c.Prewarm
	e.burstFired = resizeBurstFired(e.burstFired, len(e.Bursts))
	e.MaxParticles = c.MaxParticles
	e.Overflow = c.Overflow
	e.MaxTotalParticles = c.MaxTotalParticles
	e.LifetimeMin = c.LifetimeMin
	e.LifetimeMax = c.LifetimeMax
	e.SpeedMin = c.SpeedMin
	e.SpeedMax = c.SpeedMax
	e.Spread = c.Spread
	e.Drag = c.Drag
	e.DragQuadratic = c.DragQuadratic
	e.DragMultipliedBySize = c.DragMultipliedBySize
	e.Gravity = c.Gravity
	e.GravityScale = c.GravityScale
	e.GravityScaleCurve = c.GravityScaleCurve
	e.VelocityOverLifetime = c.VelocityOverLifetime
	e.SpeedModifier = c.SpeedModifier
	e.LimitVelocity = c.LimitVelocity
	e.OrbitVelocity = c.OrbitVelocity
	e.RadialAccel = c.RadialAccel
	e.TangentialAccel = c.TangentialAccel
	e.Damping = c.Damping
	e.SizeMin = c.SizeMin
	e.SizeMax = c.SizeMax
	e.SizeScaleMin = c.SizeScaleMin
	e.SizeScaleMax = c.SizeScaleMax
	e.InitialRotationMin = c.InitialRotationMin
	e.InitialRotationMax = c.InitialRotationMax
	e.RotationSpeedMin = c.RotationSpeedMin
	e.RotationSpeedMax = c.RotationSpeedMax
	e.AngularVelocityMin = c.AngularVelocityMin
	e.AngularVelocityMax = c.AngularVelocityMax
	e.AlignToVelocity = c.AlignToVelocity
	e.SizeCurve = c.SizeCurve
	e.SizeCurveMax = c.SizeCurveMax
	e.AlphaCurve = c.AlphaCurve
	e.AlphaCurveMax = c.AlphaCurveMax
	e.RotationCurve = c.RotationCurve
	e.RotationCurveMax = c.RotationCurveMax
	e.ColorCurve = c.ColorCurve
	e.StartColor = c.StartColor
	e.Color = c.Color
	e.Intensity = c.Intensity
	e.IntensityCurve = c.IntensityCurve
	e.Flipbook = c.Flipbook
	e.CollisionRadius = c.CollisionRadius
	e.Colliders = c.Colliders
	e.Attractors = c.Attractors
	e.Turbulence = c.Turbulence
	e.Trail = c.Trail
	e.SubEmitters = c.SubEmitters
	e.DrawPasses = c.DrawPasses
	e.FixedBounds = c.Bounds
	e.Seed = c.Seed

	if capMax := e.maxParticles(); e.count > capMax {
		for i := capMax; i < e.count; i++ {
			if i < len(e.particleTrails) && e.particleTrails[i] != nil {
				e.releaseTrail3D(e.particleTrails[i])
				e.particleTrails[i] = nil
			}
		}
		if len(e.inContact) > capMax {
			clear(e.inContact[capMax:min(e.count, len(e.inContact))])
		}
		if len(e.stuck) > capMax {
			clear(e.stuck[capMax:min(e.count, len(e.stuck))])
		}
		e.count = capMax
		e.sorted = false
	}

	if len(e.Colliders) > 0 && e.count > 0 {
		e.ensureInContact(max(cap(e.pos), e.count))
	}
	if e.needsSpawnSeq() && e.count > 0 && len(e.spawnSeq) < e.count {
		e.ensureSpawnSeq(max(cap(e.pos), e.count))
	}

	if e.Trail != nil {
		if e.count > 0 {
			e.ensureParticleTrails(max(cap(e.pos), e.count))
		}
		maxPts := e.Trail.maxPoints()
		for i := 0; i < e.count && i < len(e.particleTrails); i++ {
			if tr := e.particleTrails[i]; tr != nil {
				tr.trimMax(maxPts)
			}
		}
	} else {
		e.fadeLiveTrails3D(fadeStyle)
	}

	if len(e.children) > len(e.SubEmitters) {
		clear(e.children[len(e.SubEmitters):])
		e.children = e.children[:len(e.SubEmitters)]
	}
	for i := range e.children {
		if ch := e.children[i]; ch != nil {
			childCfg := e.SubEmitters[i].Config.clone()
			if childCfg.Seed == 0 {
				childCfg.Seed = ch.Seed
			}
			ch.ReloadConfig(childCfg)
		}
	}
}

// keepRuntimeCallbacks copies into c, a private clone, the runtime callbacks of the old shape, colliders, attractors and sub-emitter rules that c's entries at the same index lack, when the kinds match; see [Emitter3D.ReloadConfig].
func (c *Emitter3DConfig) keepRuntimeCallbacks(shape Shape3D, colliders []Collider3D, attractors []Attractor3D, subs []SubEmitterRule3D) {
	if c.Shape.kind == Shape3DMesh && shape.kind == Shape3DMesh && c.Shape.Surface() == nil && shape.Surface() != nil && c.Shape.MeshPath() == shape.MeshPath() {
		// Replace only the mesh data so the reloaded EmitFrom, Offset, Rotation, and Scale stay.
		c.Shape.mesh = &shape3DMeshData{meshPath: shape.MeshPath(), surface: shape.Surface()}
	}
	for i := range min(len(c.Colliders), len(colliders)) {
		dst, old := &c.Colliders[i], &colliders[i]
		if dst.Kind != old.Kind {
			continue
		}
		if dst.SDFFunc == nil {
			dst.SDFFunc = old.SDFFunc
		}
		if dst.HeightField == nil {
			dst.HeightField = old.HeightField
		}
		if dst.Raycast == nil {
			dst.Raycast = old.Raycast
		}
	}
	for i := range min(len(c.Attractors), len(attractors)) {
		if dst, old := &c.Attractors[i], &attractors[i]; dst.Kind == old.Kind && dst.VectorFieldFn == nil {
			dst.VectorFieldFn = old.VectorFieldFn
		}
	}
	for i := range min(len(c.SubEmitters), len(subs)) {
		old := &subs[i].Config
		c.SubEmitters[i].Config.keepRuntimeCallbacks(old.Shape, old.Colliders, old.Attractors, old.SubEmitters)
	}
}

// Update advances live particles by dt, expires dead ones, and emits new particles at Rate.
// It is equivalent to [Emitter3D.Step] and matches 2D [Emitter.Update] for use in gameloop.Loop.
func (e *Emitter3D) Update(dt time.Duration) {
	e.Step(dt)
}

// Step advances live particles by dt, removes expired ones via dense swap-remove, evaluates lifetime curves, forces, collisions, trails, and sub-emitters, and emits new particles at Rate.
// Non-positive dt does nothing.
func (e *Emitter3D) Step(dt time.Duration) {
	e.step(dt, true)
}

// Advance advances live particles by dt as Step does but emits none, so a stopped effect's trailing 3D particles age out and expire.
func (e *Emitter3D) Advance(dt time.Duration) {
	e.step(dt, false)
}

func (e *Emitter3D) step(dt time.Duration, emit bool) {
	if dt <= 0 || e.paused {
		return
	}
	if scale := e.SpeedScale(); scale == 0 {
		return
	} else if scale != 1 {
		dt = scaleDuration(dt, scale)
		if dt <= 0 {
			return
		}
	}
	var budget *subEmitterBudget
	var b subEmitterBudget
	if len(e.SubEmitters) > 0 || len(e.children) > 0 || e.MaxTotalParticles > 0 {
		b = subEmitterBudget{
			limit: e.totalParticleBudget(),
			total: e.TotalCount(),
		}
		budget = &b
	}
	e.stepWithBudget(dt, budget, emit)
}

func (e *Emitter3D) totalParticleBudget() int {
	if e.MaxTotalParticles > 0 {
		return e.MaxTotalParticles
	}
	return max(e.maxParticles()*4, defaultSubEmitterTotalBudget)
}

func (e *Emitter3D) stepWithBudget(dt time.Duration, budget *subEmitterBudget, emit bool) {
	if dt <= 0 {
		return
	}
	dtSec := float32(dt.Seconds())
	if !(dtSec > 0) || isBadFloat(dtSec) {
		return
	}
	e.sorted = false

	// Advance existing child sub-emitters before triggering new bursts from this step's events. Children emit only what their parent triggers, so their own Rate and Bursts stay off.
	for _, ch := range e.children {
		if ch != nil {
			ch.inheritedReduceFlashes = e.reduceFlashesFunc()
			ch.stepWithBudget(dt, budget, false)
		}
	}

	e.simTime += dtSec

	// Trails left behind by a Trail set to nil without DetachTrail3D fade under the last style the emitter used.
	if e.Trail == nil && len(e.particleTrails) > 0 {
		e.fadeLiveTrails3D(e.trailStyle)
	}

	// Update fading 3D trails from previously expired particles; each ages with the lifetime of the style it faded under and widens the bounds by that style's width.
	trailHalfW := e.trailHalfWidth()
	trailBounds := math3d.AABBEmpty()
	if len(e.fadingTrails) > 0 {
		fw := 0
		for _, tr := range e.fadingTrails {
			style := tr.fadeStyle()
			tr.update(dtSec, style.lifetimeSec())
			if len(tr.points) > 0 {
				e.fadingTrails[fw] = tr
				fw++
				trailBounds = expandTrailAABB(trailBounds, tr.bounds, style.halfWidth())
			} else {
				e.releaseTrail3D(tr)
			}
		}
		clear(e.fadingTrails[fw:])
		e.fadingTrails = e.fadingTrails[:fw]
	}

	hasDrag := e.Drag > 0 && !isBadFloat(e.Drag)
	var damp float32 = 1
	if hasDrag {
		damp = float32(math.Exp(float64(-e.Drag * dtSec)))
	}
	hasDragQuad := e.DragQuadratic > 0 && !isBadFloat(e.DragQuadratic)
	dragBySize := e.DragMultipliedBySize && (hasDrag || hasDragQuad || len(e.Damping) > 0)

	hasOrbit := len(e.OrbitVelocity) > 0
	hasRadial := len(e.RadialAccel) > 0
	hasTangential := len(e.TangentialAccel) > 0
	hasDamping := len(e.Damping) > 0
	hasVelCurves := hasOrbit || hasRadial || hasTangential || hasDamping
	hasVOL := e.VelocityOverLifetime.active()
	hasSpeedModifier := len(e.SpeedModifier) > 0
	hasLimitVel := e.LimitVelocity.active()
	limitDampen := clamp01(e.LimitVelocity.Dampen)

	hasAttractors := len(e.Attractors) > 0
	hasTightFields := e.prepareFieldBlend(dtSec)
	hasTurbulence := e.Turbulence.active()
	hasColliders := len(e.Colliders) > 0
	hasStickCollider := false
	for ci := range e.Colliders {
		if e.Colliders[ci].effectiveMode() == CollideStick {
			hasStickCollider = true
			break
		}
	}
	collRadius := e.CollisionRadius
	if isBadFloat(collRadius) || collRadius < 0 {
		collRadius = 0
	}
	if hasColliders && e.count > 0 && len(e.inContact) < cap(e.pos) {
		e.ensureInContact(max(cap(e.pos), e.count))
	}
	if hasStickCollider && e.count > 0 && len(e.stuck) < cap(e.pos) {
		e.ensureStuck(max(cap(e.pos), e.count))
	}

	hasSizeCurve := len(e.SizeCurve) > 0
	hasSizeCurveMax := len(e.SizeCurveMax) > 0
	hasAlphaCurve := len(e.AlphaCurve) > 0
	hasAlphaCurveMax := len(e.AlphaCurveMax) > 0
	hasColorCurve := len(e.ColorCurve) > 0
	hasRotCurve := len(e.RotationCurve) > 0
	hasRotCurveMax := len(e.RotationCurveMax) > 0
	hasMaxCurves := hasSizeCurveMax || hasAlphaCurveMax || hasRotCurveMax
	hasPerParticleColor := len(e.colorMode) > 0
	hasFlipbook := e.Flipbook.Active()
	hasTrails := e.Trail != nil
	var trailMaxPts int
	trailLifeSec := float32(defaultTrail3DLifetime.Seconds())
	var trailMinDist float32
	var trailStyle *Trail3DConfig
	if hasTrails {
		trailStyle = e.currentTrailStyle()
		trailMaxPts = e.Trail.maxPoints()
		trailLifeSec = e.Trail.lifetimeSec()
		trailMinDist = e.Trail.MinDistance
		if isBadFloat(trailMinDist) || trailMinDist < 0 {
			trailMinDist = 0
		}
		if e.count > 0 && len(e.particleTrails) < e.count {
			e.ensureParticleTrails(max(cap(e.pos), e.count))
		}
	}

	hasSubs := len(e.SubEmitters) > 0 && e.subDepth < maxSubEmitterDepth3D
	constCount := 0
	if hasSubs {
		for i := range e.SubEmitters {
			if e.SubEmitters[i].Mode == SubEmitterConstant {
				constCount++
			}
		}
		if constCount > 0 {
			e.ensureConstSubAcc(constCount)
		} else if e.constSubStride > 0 {
			e.constSubStride = 0
		}
	} else if e.constSubStride > 0 {
		e.constSubStride = 0
	}

	isLocal := e.Space == SpaceLocal
	var localMat, invLocalMat math3d.Mat3
	hasLocalRot := false
	if isLocal || hasVelCurves || hasVOL {
		localMat, hasLocalRot = quatRotationMatrix(e.Rotation)
		if hasLocalRot {
			invLocalMat = localMat.Transpose()
		}
	}

	// Gravity is a world-space acceleration; SpaceLocal velocities live in the emitter's rotated frame, so turn it into that frame like attractor and turbulence acceleration.
	var gx, gy, gz float32
	if g := e.Gravity; g.IsFinite() {
		if isLocal && hasLocalRot {
			g = invLocalMat.MulVec3(g)
		}
		gx = g.X * dtSec
		gy = g.Y * dtSec
		gz = g.Z * dtSec
	}
	worldGrav := e.worldGravity
	hasWorldGrav := worldGrav.IsFinite() && worldGrav != (math3d.Vec3{})
	if hasWorldGrav && isLocal && hasLocalRot {
		worldGrav = invLocalMat.MulVec3(worldGrav)
	}
	hasGravityScaleCurve := len(e.GravityScaleCurve) > 0 && hasWorldGrav && !isBadFloat(e.GravityScale)
	var worldGX, worldGY, worldGZ float32
	if hasGravityScaleCurve {
		baseScale := e.GravityScale
		if baseScale == 0 {
			baseScale = 1
		}
		worldGX = worldGrav.X * baseScale * dtSec
		worldGY = worldGrav.Y * baseScale * dtSec
		worldGZ = worldGrav.Z * baseScale * dtSec
	} else if e.GravityScale != 0 && !isBadFloat(e.GravityScale) && hasWorldGrav {
		gx += worldGrav.X * e.GravityScale * dtSec
		gy += worldGrav.Y * e.GravityScale * dtSec
		gz += worldGrav.Z * e.GravityScale * dtSec
	}
	hasGravity := gx != 0 || gy != 0 || gz != 0
	volRotateLocalToWorld := hasVOL && hasLocalRot && !isLocal && e.VelocityOverLifetime.Space == SpaceLocal
	volRotateWorldToLocal := hasVOL && hasLocalRot && isLocal && e.VelocityOverLifetime.Space == SpaceWorld

	// Axis and origin for radial, tangential, and orbit velocity curves.
	var curveOrigin, curveAxis math3d.Vec3
	if hasVelCurves {
		_, dir, _ := emitterBasis(e.Direction, e.Up)
		if isLocal {
			curveOrigin = math3d.Vec3{}
			curveAxis = dir
		} else {
			curveOrigin = e.Position
			if hasLocalRot {
				curveAxis = localMat.MulVec3(dir)
			} else {
				curveAxis = dir
			}
		}
	}

	baseColor := e.baseColor()
	baseColorAlpha := float32(baseColor&0xff) / 255
	reduceFlashes := e.reducingFlashes()
	alignVel := e.AlignToVelocity
	hasAngVel := e.hasAngularVelocity()
	hasOrientTrack := alignVel || hasAngVel

	pos := e.pos
	vel := e.vel
	age := e.age
	life := e.life
	invLife := e.invLife
	baseSize := e.baseSize
	initRot := e.initRot
	rotSpeed := e.rotSpeed
	size := e.size
	rot := e.rot
	alpha := e.alpha
	col := e.color
	orient := e.orient
	angVel := e.angVel
	frameStart := e.frameStart
	frameIdx := e.frameIdx
	inContact := e.inContact
	stuck := e.stuck
	hasStick := len(stuck) > 0

	n := e.count
	hasSizeScale := len(e.sizeScale) > 0
	stretched := e.Billboard == BillboardStretched
	stretchFactor := e.effectiveStretchFactor()
	stretchMin, stretchMax := e.effectiveStretchClamps()
	boundsLocal := isLocal && len(e.anchorPos) == 0
	dynBounds := math3d.AABBEmpty()
	if !hasTrails && !hasSubs && !hasColliders && !hasStick {
		// Phase 1: compact expired particles in identical swap-remove order and advance ages.
		hasAnchors := len(e.anchorPos) > 0
		for i := 0; i < n; {
			a := age[i] + dtSec
			if a >= life[i] {
				n--
				if i != n {
					pos[i] = pos[n]
					vel[i] = vel[n]
					age[i] = age[n]
					life[i] = life[n]
					invLife[i] = invLife[n]
					baseSize[i] = baseSize[n]
					initRot[i] = initRot[n]
					rotSpeed[i] = rotSpeed[n]
					size[i] = size[n]
					rot[i] = rot[n]
					alpha[i] = alpha[n]
					col[i] = col[n]
					orient[i] = orient[n]
					angVel[i] = angVel[n]
					frameStart[i] = frameStart[n]
					frameIdx[i] = frameIdx[n]
					if hasAnchors && len(e.anchorPos) > n {
						e.anchorPos[i] = e.anchorPos[n]
						e.hasAnchor[i] = e.hasAnchor[n]
					}
					if len(e.spawnSeq) > n {
						e.spawnSeq[i] = e.spawnSeq[n]
					}
					if len(e.sizeScale) > n {
						e.sizeScale[i] = e.sizeScale[n]
					}
					if len(e.startColor) > n {
						e.startColor[i] = e.startColor[n]
						e.colorMode[i] = e.colorMode[n]
					}
					if len(e.curveFactor) > n {
						e.curveFactor[i] = e.curveFactor[n]
					}
					if len(e.meshRoll) > n {
						e.meshRoll[i] = e.meshRoll[n]
					}
					if len(e.pointUV) > n {
						e.pointUV[i] = e.pointUV[n]
					}
				}
				if budget != nil && budget.total > 0 {
					budget.total--
				}
				continue
			}
			age[i] = a
			i++
		}
		if len(e.inContact) > 0 {
			clear(e.inContact[:min(e.count, len(e.inContact))])
		}
		e.count = n

		// Phase 2: every surviving particle is independent; run fast specialized or parallel update.
		if n > 0 {
			var prepAtts []preppedAttractor3D
			if hasAttractors {
				if cap(e.prepAttractors) < len(e.Attractors) {
					e.prepAttractors = make([]preppedAttractor3D, len(e.Attractors))
				} else {
					e.prepAttractors = e.prepAttractors[:len(e.Attractors)]
				}
				for ai := range e.Attractors {
					e.prepAttractors[ai] = prepAttractor3D(&e.Attractors[ai])
				}
				prepAtts = e.prepAttractors
			}
			var prepTurb preppedTurbulence3D
			if hasTurbulence {
				prepTurb = prepTurbulence3D(e.Turbulence, e.simTime, e.Seed)
			}

			sp := step3DParams{
				dtSec:                 dtSec,
				gx:                    gx,
				gy:                    gy,
				gz:                    gz,
				worldGX:               worldGX,
				worldGY:               worldGY,
				worldGZ:               worldGZ,
				damp:                  damp,
				dragRate:              e.Drag,
				dragQuad:              e.DragQuadratic,
				limitDampen:           limitDampen,
				hasGravity:            hasGravity,
				hasGravityScaleCurve:  hasGravityScaleCurve,
				hasDrag:               hasDrag,
				hasDragQuad:           hasDragQuad,
				dragBySize:            dragBySize,
				hasRadial:             hasRadial,
				hasTangential:         hasTangential,
				hasDamping:            hasDamping,
				hasOrbit:              hasOrbit,
				hasVOL:                hasVOL,
				volRotateLocalToWorld: volRotateLocalToWorld,
				volRotateWorldToLocal: volRotateWorldToLocal,
				hasSpeedModifier:      hasSpeedModifier,
				hasLimitVel:           hasLimitVel,
				hasAttractors:         hasAttractors,
				hasTightFields:        hasTightFields,
				hasTurbulence:         hasTurbulence,
				hasSizeCurve:          hasSizeCurve,
				hasSizeCurveMax:       hasSizeCurveMax,
				hasAlphaCurve:         hasAlphaCurve,
				hasAlphaCurveMax:      hasAlphaCurveMax,
				hasColorCurve:         hasColorCurve,
				hasRotCurve:           hasRotCurve,
				hasRotCurveMax:        hasRotCurveMax,
				hasPerParticleColor:   hasPerParticleColor,
				hasOrientTrack:        hasOrientTrack,
				alignVel:              alignVel,
				hasFlipbook:           hasFlipbook,
				reduceFlashes:         reduceFlashes,
				isLocal:               isLocal,
				hasLocalRot:           hasLocalRot,
				baseColor:             baseColor,
				baseColorAlpha:        baseColorAlpha,
				localMat:              localMat,
				invLocalMat:           invLocalMat,
				curveOrigin:           curveOrigin,
				curveAxis:             curveAxis,
				sizeC:                 prepFloatCurve(e.SizeCurve),
				sizeCMax:              prepFloatCurve(e.SizeCurveMax),
				alphaC:                prepFloatCurve(e.AlphaCurve),
				alphaCMax:             prepFloatCurve(e.AlphaCurveMax),
				colorC:                prepColorCurve(e.ColorCurve),
				rotC:                  prepFloatCurve(e.RotationCurve),
				rotCMax:               prepFloatCurve(e.RotationCurveMax),
				radialC:               prepFloatCurve(e.RadialAccel),
				tangentialC:           prepFloatCurve(e.TangentialAccel),
				dampingC:              prepFloatCurve(e.Damping),
				orbitC:                prepFloatCurve(e.OrbitVelocity),
				speedModC:             prepFloatCurve(e.SpeedModifier),
				limitSpeedC:           prepFloatCurve(e.LimitVelocity.Speed),
				volXC:                 prepFloatCurve(e.VelocityOverLifetime.X),
				volYC:                 prepFloatCurve(e.VelocityOverLifetime.Y),
				volZC:                 prepFloatCurve(e.VelocityOverLifetime.Z),
				attractors:            prepAtts,
				turbulence:            prepTurb,
				hasSizeScale:          hasSizeScale,
				stretched:             stretched,
				stretchFactor:         stretchFactor,
				stretchMin:            stretchMin,
				stretchMax:            stretchMax,
				boundsLocal:           boundsLocal,
			}
			if !hasVelCurves && !hasAttractors && !hasTurbulence && !hasOrientTrack && !hasFlipbook && !reduceFlashes && !hasMaxCurves && !hasPerParticleColor &&
				!hasGravityScaleCurve && !hasVOL && !hasSpeedModifier && !hasLimitVel && !hasDragQuad && !dragBySize {
				if workers := particleWorkers(n, 16384); workers > 1 {
					e.stepParams = sp
					if cap(e.workerBounds) < workers {
						e.workerBounds = make([]math3d.AABB, workers)
					}
					wb := e.workerBounds[:workers]
					var wg sync.WaitGroup
					wg.Add(workers)
					for wi := range workers {
						go stepFastWorker(e, (wi*n)/workers, ((wi+1)*n)/workers, &e.stepParams, &wb[wi], &wg)
					}
					wg.Wait()
					for wi := range workers {
						dynBounds = dynBounds.Union(wb[wi])
					}
				} else {
					dynBounds = e.stepFastRange(0, n, &sp)
				}
			} else {
				if workers := particleWorkers(n, 16384); workers > 1 {
					e.stepParams = sp
					if cap(e.workerBounds) < workers {
						e.workerBounds = make([]math3d.AABB, workers)
					}
					wb := e.workerBounds[:workers]
					var wg sync.WaitGroup
					wg.Add(workers)
					for wi := range workers {
						go stepGeneralWorker(e, (wi*n)/workers, ((wi+1)*n)/workers, &e.stepParams, &wb[wi], &wg)
					}
					wg.Wait()
					for wi := range workers {
						dynBounds = dynBounds.Union(wb[wi])
					}
				} else {
					dynBounds = e.stepGeneralRange(0, n, &sp)
				}
			}
		}
	} else {
		var prepCols []preppedCollider3D
		if hasColliders {
			if cap(e.prepColliders) < len(e.Colliders) {
				e.prepColliders = make([]preppedCollider3D, len(e.Colliders))
			} else {
				e.prepColliders = e.prepColliders[:len(e.Colliders)]
			}
			for ci := range e.Colliders {
				e.prepColliders[ci] = prepCollider3D(&e.Colliders[ci], collRadius)
			}
			prepCols = e.prepColliders
		}
		var prepAtts []preppedAttractor3D
		if hasAttractors {
			if cap(e.prepAttractors) < len(e.Attractors) {
				e.prepAttractors = make([]preppedAttractor3D, len(e.Attractors))
			} else {
				e.prepAttractors = e.prepAttractors[:len(e.Attractors)]
			}
			for ai := range e.Attractors {
				e.prepAttractors[ai] = prepAttractor3D(&e.Attractors[ai])
			}
			prepAtts = e.prepAttractors
		}
		var prepTurb preppedTurbulence3D
		if hasTurbulence {
			prepTurb = prepTurbulence3D(e.Turbulence, e.simTime, e.Seed)
		}
		for i := 0; i < n; {
			a := age[i] + dtSec
			if a >= life[i] {
				// Detach trail cleanly into fadingTrails.
				if hasTrails && i < len(e.particleTrails) {
					if tr := e.particleTrails[i]; tr != nil {
						tr.update(dtSec, trailLifeSec)
						if e.fadeTrail3D(tr, trailStyle) {
							trailBounds = expandTrailAABB(trailBounds, tr.bounds, trailHalfW)
						}
						e.particleTrails[i] = nil
					}
				}
				var deadPos, deadVel math3d.Vec3
				if hasSubs {
					deadPos = e.particleWorldPosAt(i, localMat, hasLocalRot)
					deadVel = e.particleWorldVelAt(i, localMat, hasLocalRot)
				}
				n--
				e.swapRemoveAt(i, n, constCount)
				e.count = n
				if budget != nil && budget.total > 0 {
					budget.total--
				}
				if hasSubs {
					e.triggerSubEmitters3D(SubEmitterAtEnd, deadPos, deadVel, budget)
				}
				continue
			}
			age[i] = a

			t := clamp01(a * invLife[i])
			v := vel[i]
			p := pos[i]
			prevP := p

			if !(hasStick && stuck[i]) {
				if hasGravity {
					v.X += gx
					v.Y += gy
					v.Z += gz
				}
				if hasGravityScaleCurve {
					gs := e.GravityScaleCurve.At(t)
					if gs != 0 && !isBadFloat(gs) {
						v.X += worldGX * gs
						v.Y += worldGY * gs
						v.Z += worldGZ * gs
					}
				}

				if hasRadial || hasTangential {
					off := p.Sub(curveOrigin)
					if hasRadial {
						if rDir, ok := unitVec3(off); ok {
							ra := e.RadialAccel.At(t)
							if !isBadFloat(ra) {
								s := ra * dtSec
								v.X += rDir.X * s
								v.Y += rDir.Y * s
								v.Z += rDir.Z * s
							}
						}
					}
					if hasTangential {
						perp := off.Sub(curveAxis.Scale(off.Dot(curveAxis)))
						if tDir, ok := unitVec3(curveAxis.Cross(perp)); ok {
							ta := e.TangentialAccel.At(t)
							if !isBadFloat(ta) {
								s := ta * dtSec
								v.X += tDir.X * s
								v.Y += tDir.Y * s
								v.Z += tDir.Z * s
							}
						}
					}
				}

				var wp math3d.Vec3
				if hasAttractors || hasTurbulence {
					wp = p
					if isLocal {
						wp = e.particleWorldPosAt(i, localMat, hasLocalRot)
					}
					var extAcc math3d.Vec3
					if hasAttractors {
						for ai := range prepAtts {
							a := prepAtts[ai].accel(wp)
							extAcc.X += a.X
							extAcc.Y += a.Y
							extAcc.Z += a.Z
						}
					}
					if hasTurbulence {
						ta := prepTurb.accel(wp)
						extAcc.X += ta.X
						extAcc.Y += ta.Y
						extAcc.Z += ta.Z
					}
					if isLocal && hasLocalRot {
						extAcc = invLocalMat.MulVec3(extAcc)
					}
					if extAcc.IsFinite() {
						v.X += extAcc.X * dtSec
						v.Y += extAcc.Y * dtSec
						v.Z += extAcc.Z * dtSec
					}
				}

				if hasDrag {
					if dragBySize {
						sz := size[i]
						if sz > 0 && !isBadFloat(sz) {
							d := float32(math.Exp(float64(-e.Drag * sz * dtSec)))
							v.X *= d
							v.Y *= d
							v.Z *= d
						}
					} else {
						v.X *= damp
						v.Y *= damp
						v.Z *= damp
					}
				}

				if hasDragQuad {
					k := e.DragQuadratic
					if dragBySize {
						sz := size[i]
						if sz > 0 && !isBadFloat(sz) {
							k *= sz
						} else {
							k = 0
						}
					}
					if k > 0 {
						spdSq := v.X*v.X + v.Y*v.Y + v.Z*v.Z
						if spdSq > 0 && !isBadFloat(spdSq) {
							spd := float32(math.Sqrt(float64(spdSq)))
							factor := 1 / (1 + k*spd*dtSec)
							v.X *= factor
							v.Y *= factor
							v.Z *= factor
						}
					}
				}

				if hasDamping {
					dVal := e.Damping.At(t)
					if dragBySize {
						sz := size[i]
						if sz > 0 && !isBadFloat(sz) {
							dVal *= sz
						} else {
							dVal = 0
						}
					}
					if dVal > 0 && !isBadFloat(dVal) {
						spdSq := v.X*v.X + v.Y*v.Y + v.Z*v.Z
						if spdSq > 0 && !isBadFloat(spdSq) {
							spd := float32(math.Sqrt(float64(spdSq)))
							newSpd := spd - dVal*dtSec
							if newSpd <= 0 {
								v = math3d.Vec3{}
							} else {
								scale := newSpd / spd
								v.X *= scale
								v.Y *= scale
								v.Z *= scale
							}
						}
					}
				}

				if hasTightFields {
					v = e.applyFieldTightness(v, wp, invLocalMat, isLocal && hasLocalRot)
				}

				if hasLimitVel {
					limit := e.LimitVelocity.Speed.At(t)
					if limit >= 0 && !isBadFloat(limit) {
						spdSq := v.X*v.X + v.Y*v.Y + v.Z*v.Z
						if spdSq > limit*limit && !isBadFloat(spdSq) {
							spd := float32(math.Sqrt(float64(spdSq)))
							newSpd := spd - (spd-limit)*limitDampen
							if newSpd <= 0 {
								v = math3d.Vec3{}
							} else {
								scale := newSpd / spd
								v.X *= scale
								v.Y *= scale
								v.Z *= scale
							}
						}
					}
				}

				moveV := v
				if hasVOL {
					var vol math3d.Vec3
					if len(e.VelocityOverLifetime.X) > 0 {
						if val := e.VelocityOverLifetime.X.At(t); !isBadFloat(val) {
							vol.X = val
						}
					}
					if len(e.VelocityOverLifetime.Y) > 0 {
						if val := e.VelocityOverLifetime.Y.At(t); !isBadFloat(val) {
							vol.Y = val
						}
					}
					if len(e.VelocityOverLifetime.Z) > 0 {
						if val := e.VelocityOverLifetime.Z.At(t); !isBadFloat(val) {
							vol.Z = val
						}
					}
					if vol != (math3d.Vec3{}) {
						if volRotateLocalToWorld {
							vol = localMat.MulVec3(vol)
						} else if volRotateWorldToLocal {
							vol = invLocalMat.MulVec3(vol)
						}
						moveV.X += vol.X
						moveV.Y += vol.Y
						moveV.Z += vol.Z
					}
				}
				if hasSpeedModifier {
					if sm := e.SpeedModifier.At(t); !isBadFloat(sm) {
						moveV.X *= sm
						moveV.Y *= sm
						moveV.Z *= sm
					}
				}

				p.X += moveV.X * dtSec
				p.Y += moveV.Y * dtSec
				p.Z += moveV.Z * dtSec

				if hasOrbit {
					omega := e.OrbitVelocity.At(t)
					angle := omega * dtSec
					if angle != 0 && !isBadFloat(angle) {
						off := p.Sub(curveOrigin)
						along := curveAxis.Scale(off.Dot(curveAxis))
						perp := off.Sub(along)
						if perp.LenSq() > degenerateVec3LenSq {
							sn, cs := math.Sincos(float64(angle))
							axP := curveAxis.Cross(perp)
							rotPerp := perp.Scale(float32(cs)).Add(axP.Scale(float32(sn)))
							p = curveOrigin.Add(along).Add(rotPerp)
						}
					}
				}

				vel[i] = v
				pos[i] = p

				if hasColliders {
					wPrev := prevP
					wCur := p
					if isLocal {
						wPrev = e.localPointToWorldAt(i, prevP, localMat, hasLocalRot)
						wCur = e.localPointToWorldAt(i, p, localMat, hasLocalRot)
					}
					hitAny := false
					bestDistSq := float32(math.MaxFloat32)
					var bestPos, bestNorm math3d.Vec3
					var bestCol *Collider3D
					for ci := range prepCols {
						h, hp, hn := prepCols[ci].resolve(wPrev, wCur)
						if !h {
							continue
						}
						dSq := hp.Sub(wPrev).LenSq()
						if !hitAny || dSq < bestDistSq {
							hitAny = true
							bestDistSq = dSq
							bestPos = hp
							bestNorm = hn
							bestCol = prepCols[ci].orig
						}
					}
					if hitAny {
						mode := bestCol.effectiveMode()
						if mode == CollideKill {
							var hitWorldVel math3d.Vec3
							if hasSubs {
								hitWorldVel = e.particleWorldVelAt(i, localMat, hasLocalRot)
							}
							if hasTrails && i < len(e.particleTrails) {
								if tr := e.particleTrails[i]; tr != nil {
									tr.update(dtSec, trailLifeSec)
									if e.fadeTrail3D(tr, trailStyle) {
										trailBounds = expandTrailAABB(trailBounds, tr.bounds, trailHalfW)
									}
									e.particleTrails[i] = nil
								}
							}
							n--
							e.swapRemoveAt(i, n, constCount)
							e.count = n
							if budget != nil && budget.total > 0 {
								budget.total--
							}
							if hasSubs {
								e.triggerSubEmitters3D(SubEmitterAtCollision, bestPos, hitWorldVel, budget)
								e.triggerSubEmitters3D(SubEmitterAtEnd, bestPos, hitWorldVel, budget)
							}
							continue
						}

						wasInContact := inContact[i]
						inContact[i] = true

						switch mode {
						case CollideStop:
							if isLocal {
								pos[i] = e.worldPointToLocalAt(i, bestPos, invLocalMat, hasLocalRot)
							} else {
								pos[i] = bestPos
							}
							v = math3d.Vec3{}
							vel[i] = v
						case CollideStick:
							if isLocal {
								pos[i] = e.worldPointToLocalAt(i, bestPos, invLocalMat, hasLocalRot)
							} else {
								pos[i] = bestPos
							}
							v = math3d.Vec3{}
							vel[i] = v
							stuck[i] = true
						default:
							// CollideBounce: resolve position and velocity bounce + friction.
							ln := bestNorm
							if isLocal {
								pos[i] = e.worldPointToLocalAt(i, bestPos, invLocalMat, hasLocalRot)
								if hasLocalRot {
									ln = invLocalMat.MulVec3(bestNorm)
								}
							} else {
								pos[i] = bestPos
							}
							vn := v.Dot(ln)
							if vn < 0 {
								rest := bestCol.Bounce
								if isBadFloat(rest) || rest < 0 {
									rest = 0
								}
								fric := clamp01(bestCol.Friction)
								if isBadFloat(bestCol.Friction) {
									fric = 0
								}
								vTan := v.Sub(ln.Scale(vn)).Scale(1 - fric)
								v = vTan.Add(ln.Scale(-vn * rest))
								vel[i] = v
							}
						}

						killed := false
						if !wasInContact && bestCol.LifetimeLoss > 0 && !isBadFloat(bestCol.LifetimeLoss) {
							loss := clamp01(bestCol.LifetimeLoss)
							a += life[i] * loss
							age[i] = a
							if a >= life[i] {
								killed = true
							} else {
								t = clamp01(a * invLife[i])
							}
						}
						if !killed && bestCol.MinKillSpeed > 0 && !isBadFloat(bestCol.MinKillSpeed) {
							minSpd := bestCol.MinKillSpeed
							if v.LenSq() < minSpd*minSpd {
								killed = true
							}
						}
						if killed {
							var wVelAfter math3d.Vec3
							if hasSubs {
								wVelAfter = e.particleWorldVelAt(i, localMat, hasLocalRot)
							}
							if hasTrails && i < len(e.particleTrails) {
								if tr := e.particleTrails[i]; tr != nil {
									tr.update(dtSec, trailLifeSec)
									if e.fadeTrail3D(tr, trailStyle) {
										trailBounds = expandTrailAABB(trailBounds, tr.bounds, trailHalfW)
									}
									e.particleTrails[i] = nil
								}
							}
							n--
							e.swapRemoveAt(i, n, constCount)
							e.count = n
							if budget != nil && budget.total > 0 {
								budget.total--
							}
							if hasSubs {
								if !wasInContact {
									e.triggerSubEmitters3D(SubEmitterAtCollision, bestPos, wVelAfter, budget)
								}
								e.triggerSubEmitters3D(SubEmitterAtEnd, bestPos, wVelAfter, budget)
							}
							continue
						}
						if hasSubs && !wasInContact {
							wVelAfter := e.particleWorldVelAt(i, localMat, hasLocalRot)
							e.triggerSubEmitters3D(SubEmitterAtCollision, bestPos, wVelAfter, budget)
						}
					} else {
						inContact[i] = false
					}
				}
			}

			var cf float32
			if len(e.curveFactor) > i {
				cf = e.curveFactor[i]
			}
			var sz float32
			if hasSizeCurve || hasSizeCurveMax {
				szLo := float32(1)
				if hasSizeCurve {
					szLo = e.SizeCurve.At(t)
				}
				if hasSizeCurveMax {
					szHi := e.SizeCurveMax.At(t)
					szLo += (szHi - szLo) * cf
				}
				sz = baseSize[i] * szLo
			} else {
				sz = baseSize[i]
			}
			size[i] = sz

			bp := pos[i]
			if isLocal && !boundsLocal {
				bp = e.particleWorldPosAt(i, localMat, hasLocalRot)
			}
			var ss math3d.Vec3
			if hasSizeScale && i < len(e.sizeScale) {
				ss = e.sizeScale[i]
			}
			dynBounds = expandAABB(dynBounds, bp, particleBoundRadius(sz, vel[i], hasSizeScale, ss, stretched, stretchFactor, stretchMin, stretchMax))

			al := float32(1)
			if hasAlphaCurve {
				al = e.AlphaCurve.At(t)
			}
			if hasAlphaCurveMax {
				alHi := e.AlphaCurveMax.At(t)
				al += (alHi - al) * cf
			}
			c := baseColor
			var cm uint8
			if hasPerParticleColor && len(e.colorMode) > i {
				cm = e.colorMode[i]
			}
			if cm == colorModeOverride {
				c = e.startColor[i]
				al *= float32(c&0xff) / 255
			} else {
				if hasColorCurve {
					c = e.ColorCurve.At(t)
					if cm == colorModeMultiply {
						c = multiplyColorRGBA(c, e.startColor[i])
					}
					al *= float32(c&0xff) / 255
				} else if cm == colorModeMultiply {
					c = multiplyColorRGBA(c, e.startColor[i])
					al *= float32(c&0xff) / 255
				} else {
					al *= baseColorAlpha
				}
			}
			if reduceFlashes {
				c = flashcolor.DesaturateRed(c)
				al = min(al, ReducedFlashAlpha)
			}
			col[i] = c
			alpha[i] = clamp01(al)

			r := initRot[i] + rotSpeed[i]*a
			if hasRotCurve || hasRotCurveMax {
				var rLo float32
				if hasRotCurve {
					rLo = e.RotationCurve.At(t)
				}
				if hasRotCurveMax {
					rHi := e.RotationCurveMax.At(t)
					r += rLo + (rHi-rLo)*cf
				} else {
					r += rLo
				}
			}
			rot[i] = r

			if hasOrientTrack {
				if alignVel {
					if vDir, ok := unitVec3(vel[i]); ok {
						q := quatFromToUp(vDir)
						if r != 0 {
							q = math3d.QuatFromAxisAngle(vDir, r).Mul(q)
						}
						orient[i] = q.Norm()
					}
				} else if av := angVel[i]; av != (math3d.Vec3{}) {
					if axis, ok := unitVec3(av); ok {
						ang := av.Len() * dtSec
						if !isBadFloat(ang) {
							orient[i] = math3d.QuatFromAxisAngle(axis, ang).Mul(orient[i]).Norm()
						}
					}
				}
			}

			if hasFlipbook {
				frameIdx[i] = int32(e.Flipbook.FrameIndex(a, t, int(frameStart[i])))
			}

			if hasTrails {
				tr := e.particleTrails[i]
				wp := e.particleWorldPosAt(i, localMat, hasLocalRot)
				if tr == nil {
					tr = e.acquireTrail3D(trailMaxPts)
					tr.addPoint(e.localPointToWorldAt(i, prevP, localMat, hasLocalRot), trailMaxPts, trailMinDist)
					e.particleTrails[i] = tr
				}
				tr.update(dtSec, trailLifeSec)
				tr.addPoint(wp, trailMaxPts, trailMinDist)
				trailBounds = expandTrailAABB(trailBounds, tr.bounds, trailHalfW)
			}

			if constCount > 0 {
				wp := e.particleWorldPosAt(i, localMat, hasLocalRot)
				wv := e.particleWorldVelAt(i, localMat, hasLocalRot)
				k := 0
				base := i * e.constSubStride
				for ri := range e.SubEmitters {
					rule := e.SubEmitters[ri]
					if rule.Mode != SubEmitterConstant {
						continue
					}
					acc := e.subAcc[base+k] + rule.frequency()*dtSec
					if acc >= 1 {
						ticks := int(acc)
						acc -= float32(ticks)
						// Cap per-step ticks to avoid huge bursts on large dt.
						if ticks > 16 {
							ticks = 16
						}
						amt := rule.amount()
						if amt > math.MaxInt/ticks {
							amt = math.MaxInt
						} else {
							amt *= ticks
						}
						e.triggerOneSubEmitter3D(ri, rule, amt, wp, wv, budget)
					}
					e.subAcc[base+k] = acc
					k++
				}
			}

			i++
		}
		e.count = n
		if !hasColliders && len(e.inContact) > 0 {
			clear(e.inContact[:min(n, len(e.inContact))])
		}
	}
	e.dynBounds = dynBounds
	e.dynBoundsLocal = boundsLocal
	e.trailBounds = trailBounds

	if emit {
		if rate := effectiveRate(e.Rate, e.RateCurve, e.RateCurveDuration, e.elapsed, dt); rate > 0 {
			e.emitAcc += rate * dt.Seconds()
			if e.emitAcc >= 1 {
				emitN := int(e.emitAcc)
				e.emitAcc -= float64(emitN)
				emitN = e.prepareEmitSlots(emitN, constCount, budget)
				if emitN > 0 {
					e.emitBatchWithParams(emitN, math3d.Vec3{}, false, math3d.Vec3{}, budget, EmitParams3D{})
				}
			}
		}
	}
	if math.MaxInt64-e.elapsed < dt {
		e.elapsed = math.MaxInt64
	} else {
		e.elapsed += dt
	}
	if emit && len(e.Bursts) > 0 {
		e.fireScheduledBursts(budget, constCount)
	}
}

// fireScheduledBursts emits the particles of every scheduled burst firing that has come due by the emitter's elapsed time, as [Emitter] does in 2D, within MaxParticles, Overflow and the hierarchy budget.
func (e *Emitter3D) fireScheduledBursts(budget *subEmitterBudget, constCount int) {
	e.burstFired = resizeBurstFired(e.burstFired, len(e.Bursts))
	reduce := e.reducingFlashes()
	for i, b := range e.Bursts {
		due := takeDueBurstFirings(b, e.elapsed-e.burstStart, &e.burstFired[i])
		if due == 0 || e.burstRoom(budget) <= 0 {
			continue
		}
		prob := burstProbability(b)
		hasProb := prob > 0 && prob < 1
		hasRange := b.CountMax > b.Count
		if !reduce && !hasProb && !hasRange {
			e.emitScheduledBurst(burstSpawnCount(due, b.Count, e.maxParticles()), budget, constCount)
			continue
		}
		for range min(due, maxBurstDueIters) {
			if e.burstRoom(budget) <= 0 {
				break
			}
			if hasProb {
				e.initRNG()
				if e.rng.Float32() >= prob {
					continue
				}
			}
			n := b.Count
			if hasRange {
				e.initRNG()
				n = burstRangeCount(b, e.rng)
			}
			if n <= 0 {
				continue
			}
			if reduce && !allowReducedBurst(&e.burstTimes, e.elapsed) {
				break
			}
			e.emitScheduledBurst(n, budget, constCount)
		}
	}
}

// emitScheduledBurst emits up to n particles of a scheduled burst firing, evicting the oldest under OverflowKillOldest.
func (e *Emitter3D) emitScheduledBurst(n int, budget *subEmitterBudget, constCount int) {
	n = e.prepareEmitSlots(n, constCount, budget)
	if n <= 0 {
		return
	}
	e.sorted = false
	e.emitBatchWithParams(n, math3d.Vec3{}, false, math3d.Vec3{}, budget, EmitParams3D{})
}

// burstRoom returns how many particles e may emit now under MaxParticles and Overflow and, for a capped hierarchy or a child emitter, the shared budget.
func (e *Emitter3D) burstRoom(budget *subEmitterBudget) int {
	capped := budget != nil && (e.MaxTotalParticles > 0 || e.subDepth > 0)
	if e.Overflow == OverflowKillOldest {
		room := e.maxParticles()
		if capped {
			room = min(room, e.count+max(0, budget.limit-budget.total))
		}
		return room
	}
	room := e.maxParticles() - e.count
	if capped {
		room = min(room, budget.limit-budget.total)
	}
	return room
}

func (e *Emitter3D) swapRemoveAt(i, last, constCount int) {
	if i == last {
		if len(e.particleTrails) > last {
			e.particleTrails[last] = nil
		}
		if len(e.inContact) > last {
			e.inContact[last] = false
		}
		if len(e.stuck) > last {
			e.stuck[last] = false
		}
		return
	}
	e.pos[i] = e.pos[last]
	e.vel[i] = e.vel[last]
	e.age[i] = e.age[last]
	e.life[i] = e.life[last]
	e.invLife[i] = e.invLife[last]
	e.baseSize[i] = e.baseSize[last]
	e.initRot[i] = e.initRot[last]
	e.rotSpeed[i] = e.rotSpeed[last]
	e.size[i] = e.size[last]
	e.rot[i] = e.rot[last]
	e.alpha[i] = e.alpha[last]
	e.color[i] = e.color[last]
	e.orient[i] = e.orient[last]
	e.angVel[i] = e.angVel[last]
	e.frameStart[i] = e.frameStart[last]
	e.frameIdx[i] = e.frameIdx[last]
	if len(e.inContact) > last {
		e.inContact[i] = e.inContact[last]
		e.inContact[last] = false
	}
	if len(e.stuck) > last {
		e.stuck[i] = e.stuck[last]
		e.stuck[last] = false
	}
	if len(e.anchorPos) > last {
		e.anchorPos[i] = e.anchorPos[last]
		e.hasAnchor[i] = e.hasAnchor[last]
	}
	if len(e.particleTrails) > last {
		e.particleTrails[i] = e.particleTrails[last]
		e.particleTrails[last] = nil
	}
	if len(e.spawnSeq) > last {
		e.spawnSeq[i] = e.spawnSeq[last]
	}
	if len(e.sizeScale) > last {
		e.sizeScale[i] = e.sizeScale[last]
	}
	if len(e.startColor) > last {
		e.startColor[i] = e.startColor[last]
		e.colorMode[i] = e.colorMode[last]
	}
	if len(e.curveFactor) > last {
		e.curveFactor[i] = e.curveFactor[last]
	}
	if len(e.meshRoll) > last {
		e.meshRoll[i] = e.meshRoll[last]
	}
	if len(e.pointUV) > last {
		e.pointUV[i] = e.pointUV[last]
	}
	if constCount > 0 && e.constSubStride > 0 {
		dstBase := i * e.constSubStride
		srcBase := last * e.constSubStride
		for k := range e.constSubStride {
			e.subAcc[dstBase+k] = e.subAcc[srcBase+k]
		}
	}
}

func (e *Emitter3D) prepareEmitSlots(want, constCount int, budget *subEmitterBudget) int {
	if want <= 0 {
		return 0
	}
	maxP := e.maxParticles()
	if e.Overflow == OverflowKillOldest {
		maxAllowed := maxP
		if budget != nil && (e.MaxTotalParticles > 0 || e.subDepth > 0) {
			bAvail := e.count + max(0, budget.limit-budget.total)
			if bAvail < maxAllowed {
				maxAllowed = bAvail
			}
		}
		if want > maxAllowed {
			want = maxAllowed
		}
		if want <= 0 {
			return 0
		}
		if needEvict := e.count + want - maxAllowed; needEvict > 0 {
			e.evictOldest(needEvict, constCount, budget)
		}
		return want
	}
	room := maxP - e.count
	if want > room {
		want = room
	}
	if budget != nil && (e.MaxTotalParticles > 0 || e.subDepth > 0) {
		bRoom := budget.limit - budget.total
		if want > bRoom {
			want = bRoom
		}
	}
	if want <= 0 {
		return 0
	}
	return want
}

func (e *Emitter3D) evictOldest(needEvict, constCount int, budget *subEmitterBudget) {
	if needEvict <= 0 || e.count <= 0 {
		return
	}
	if needEvict >= e.count {
		for i := 0; i < e.count && i < len(e.particleTrails); i++ {
			if tr := e.particleTrails[i]; tr != nil {
				e.releaseTrail3D(tr)
				e.particleTrails[i] = nil
			}
		}
		if len(e.inContact) > 0 {
			clear(e.inContact[:min(e.count, len(e.inContact))])
		}
		if len(e.stuck) > 0 {
			clear(e.stuck[:min(e.count, len(e.stuck))])
		}
		if budget != nil {
			budget.total = max(0, budget.total-e.count)
		}
		e.count = 0
		e.sorted = false
		return
	}
	if len(e.spawnSeq) < e.count {
		e.ensureSpawnSeq(max(cap(e.pos), e.count))
	}
	e.sorted = false
	older := func(a, b int) bool {
		if e.age[a] != e.age[b] {
			return e.age[a] > e.age[b]
		}
		return e.spawnSeq[a] < e.spawnSeq[b]
	}
	if needEvict <= 32 || e.count <= 64 {
		for range needEvict {
			best := 0
			for i := 1; i < e.count; i++ {
				if older(i, best) {
					best = i
				}
			}
			if best < len(e.particleTrails) && e.particleTrails[best] != nil {
				e.releaseTrail3D(e.particleTrails[best])
				e.particleTrails[best] = nil
			}
			e.count--
			e.swapRemoveAt(best, e.count, constCount)
			if budget != nil && budget.total > 0 {
				budget.total--
			}
		}
		return
	}
	n := e.count
	e.ensureSortScratch(n)
	order := e.sortOrder[:n]
	for i := range n {
		order[i] = int32(i)
	}
	slices.SortFunc(order, func(a, b int32) int {
		ia, ib := int(a), int(b)
		if e.age[ia] != e.age[ib] {
			if e.age[ia] > e.age[ib] {
				return -1
			}
			return 1
		}
		if e.spawnSeq[ia] < e.spawnSeq[ib] {
			return -1
		}
		if e.spawnSeq[ia] > e.spawnSeq[ib] {
			return 1
		}
		return 0
	})
	cutIdx := int(order[needEvict-1])
	cutAge := e.age[cutIdx]
	cutSeq := e.spawnSeq[cutIdx]
	removed := 0
	for i := 0; i < e.count && removed < needEvict; {
		if e.age[i] > cutAge || (e.age[i] == cutAge && e.spawnSeq[i] <= cutSeq) {
			if i < len(e.particleTrails) && e.particleTrails[i] != nil {
				e.releaseTrail3D(e.particleTrails[i])
				e.particleTrails[i] = nil
			}
			e.count--
			e.swapRemoveAt(i, e.count, constCount)
			if budget != nil && budget.total > 0 {
				budget.total--
			}
			removed++
			continue
		}
		i++
	}
}

// Burst immediately emits up to count particles without waiting for Step or requiring Rate > 0, respecting MaxParticles and Overflow. When ReduceFlashes reports true, bursts are rate-limited to at most MaxReducedBurstsPerSecond per simulated second.
func (e *Emitter3D) Burst(count int) {
	e.Emit(count, EmitParams3D{})
}

// Emit immediately emits up to count particles with per-call overrides in p while leaving the emitter's own Position and configuration unchanged.
// It respects MaxParticles, Overflow, the hierarchy budget, and ReduceFlashes identically to Burst.
func (e *Emitter3D) Emit(count int, p EmitParams3D) {
	if count <= 0 {
		return
	}
	var budget *subEmitterBudget
	var b subEmitterBudget
	if len(e.SubEmitters) > 0 || len(e.children) > 0 || e.MaxTotalParticles > 0 {
		b = subEmitterBudget{
			limit: e.totalParticleBudget(),
			total: e.TotalCount(),
		}
		budget = &b
	}
	// Check capacity availability before consuming a ReduceFlashes burst slot.
	maxP := e.maxParticles()
	if e.Overflow == OverflowKillOldest {
		maxAllowed := maxP
		if budget != nil && (e.MaxTotalParticles > 0 || e.subDepth > 0) {
			bAvail := e.count + max(0, budget.limit-budget.total)
			if bAvail < maxAllowed {
				maxAllowed = bAvail
			}
		}
		if count > maxAllowed {
			count = maxAllowed
		}
	} else {
		room := maxP - e.count
		if count > room {
			count = room
		}
		if budget != nil && (e.MaxTotalParticles > 0 || e.subDepth > 0) {
			bRoom := budget.limit - budget.total
			if count > bRoom {
				count = bRoom
			}
		}
	}
	if count <= 0 {
		return
	}
	if e.reducingFlashes() && !allowReducedBurst(&e.burstTimes, e.elapsed) {
		return
	}
	count = e.prepareEmitSlots(count, e.constSubStride, budget)
	if count <= 0 {
		return
	}
	e.sorted = false
	e.emitBatchWithParams(count, math3d.Vec3{}, false, math3d.Vec3{}, budget, p)
}

// Count returns the number of currently live particles owned directly by e.
func (e *Emitter3D) Count() int { return e.count }

// TotalCount returns the number of live particles in e plus all managed child sub-emitters recursively.
func (e *Emitter3D) TotalCount() int {
	total := e.count
	for _, ch := range e.children {
		if ch != nil {
			total += ch.TotalCount()
		}
	}
	return total
}

// Children returns the managed child emitters created for [Emitter3D.SubEmitters].
func (e *Emitter3D) Children() []*Emitter3D {
	return e.children
}

// Active reports whether the emitter or any of its child sub-emitters currently has at least one live particle or fading trail.
func (e *Emitter3D) Active() bool {
	if e == nil {
		return false
	}
	if e.count > 0 || len(e.fadingTrails) > 0 {
		return true
	}
	for _, ch := range e.children {
		if ch != nil && ch.Active() {
			return true
		}
	}
	return false
}

// Bounds returns a conservative world-space AABB enclosing all live particles
// (including quad size and stretch), trails, and child sub-emitter particles,
// or (AABBEmpty, false) when nothing is alive. When FixedBounds is set, it
// returns that emitter-local box transformed by the emitter's Position,
// Rotation, and Scale instead of dynamic particle bounds.
func (e *Emitter3D) Bounds() (math3d.AABB, bool) {
	if e == nil {
		return math3d.AABBEmpty(), false
	}
	if e.FixedBounds != nil {
		fb := *e.FixedBounds
		if !e.Position.IsFinite() || !fb.Center.IsFinite() || !fb.Size.IsFinite() {
			return math3d.AABBEmpty(), false
		}
		if isBadFloat(e.Rotation.X) || isBadFloat(e.Rotation.Y) || isBadFloat(e.Rotation.Z) || isBadFloat(e.Rotation.W) {
			return math3d.AABBEmpty(), false
		}
		half := math3d.Vec3{
			X: max(fb.Size.X, 0) * 0.5,
			Y: max(fb.Size.Y, 0) * 0.5,
			Z: max(fb.Size.Z, 0) * 0.5,
		}
		local := math3d.AABB{
			Min: fb.Center.Sub(half),
			Max: fb.Center.Add(half),
		}
		rot := e.Rotation
		if rot == (math3d.Quat{}) || rot.LenSq() < degenerateVec3LenSq {
			rot = math3d.QuatIdentity()
		} else {
			rot = rot.Norm()
		}
		if isBadFloat(rot.X) || isBadFloat(rot.Y) || isBadFloat(rot.Z) || isBadFloat(rot.W) {
			return math3d.AABBEmpty(), false
		}
		tr := math3d.Transform{
			Pos:   e.Position,
			Rot:   rot,
			Scale: e.effectiveScale(),
		}
		out := local.Transform(tr.ToMat4())
		if !out.Min.IsFinite() || !out.Max.IsFinite() {
			return math3d.AABBEmpty(), false
		}
		return out, true
	}
	out := math3d.AABBEmpty()
	if e.count > 0 && !e.dynBounds.Empty() {
		b := e.dynBounds
		if e.dynBoundsLocal {
			rot := e.Rotation
			if rot == (math3d.Quat{}) || rot.LenSq() < degenerateVec3LenSq {
				rot = math3d.QuatIdentity()
			}
			tr := math3d.Transform{
				Pos:   e.Position,
				Rot:   rot.Norm(),
				Scale: math3d.Vec3{X: 1, Y: 1, Z: 1},
			}
			b = b.Transform(tr.ToMat4())
		}
		out = out.Union(b)
	}
	if (len(e.fadingTrails) > 0 || (e.count > 0 && len(e.particleTrails) > 0)) && !e.trailBounds.Empty() {
		out = out.Union(e.trailBounds)
	}
	for _, ch := range e.children {
		if ch == nil {
			continue
		}
		if cb, ok := ch.Bounds(); ok {
			out = out.Union(cb)
		}
	}
	if out.Empty() {
		return math3d.AABBEmpty(), false
	}
	return out, true
}

// IsEmitting reports whether the emitter is unpaused with a positive speed scale and still has continuous emission or pending scheduled bursts.
func (e *Emitter3D) IsEmitting() bool {
	if e == nil || e.paused || e.SpeedScale() == 0 {
		return false
	}
	if e.Rate > 0 && !isBadFloat(e.Rate) {
		return true
	}
	for i, b := range e.Bursts {
		if b.Count < 0 || (b.Count == 0 && b.CountMax <= 0) || b.Time < 0 {
			continue
		}
		if b.Cycles < 0 {
			return true
		}
		cycles := int64(b.Cycles)
		if cycles == 0 {
			cycles = 1
		}
		var fired int64
		if i < len(e.burstFired) {
			fired = e.burstFired[i]
		}
		if fired < cycles {
			return true
		}
	}
	return false
}

// SetPaused pauses or resumes simulation for e. While paused, Step, Update and Advance do not move particles or advance elapsed time.
func (e *Emitter3D) SetPaused(paused bool) {
	if e == nil {
		return
	}
	e.paused = paused
}

// Paused reports whether simulation for e is currently paused.
func (e *Emitter3D) Paused() bool {
	return e != nil && e.paused
}

// SetSpeedScale scales the dt passed to Step, Update and Advance. Values <= 0 or non-finite clamp to 0, freezing simulation time.
func (e *Emitter3D) SetSpeedScale(scale float64) {
	if e == nil {
		return
	}
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale < 0 {
		scale = 0
	}
	e.speedScale = scale
	e.speedScaleSet = true
}

// SpeedScale returns e's current simulation speed scale (1 by default).
func (e *Emitter3D) SpeedScale() float64 {
	if e == nil || !e.speedScaleSet {
		return 1
	}
	return e.speedScale
}

// Seek resets e and replays fixed steps of size step (defaulting to DefaultPrewarmStep when step <= 0) up to t.
func (e *Emitter3D) Seek(t, step time.Duration) {
	if e == nil || t < 0 {
		return
	}
	e.Reset()
	if t > 0 {
		e.simulateSilent(t, step)
	}
}

// Simulate advances e from its current state by d in fixed steps of size step (defaulting to DefaultPrewarmStep when step <= 0).
func (e *Emitter3D) Simulate(d, step time.Duration) {
	if e == nil || d <= 0 {
		return
	}
	e.simulateSilent(d, step)
}

func (e *Emitter3D) simulateSilent(d, step time.Duration) {
	if d <= 0 {
		return
	}
	if step <= 0 {
		step = DefaultPrewarmStep
	}
	prevPaused := e.paused
	prevScale := e.speedScale
	prevScaleSet := e.speedScaleSet
	e.paused = false
	e.speedScale = 1
	e.speedScaleSet = true
	defer func() {
		e.paused = prevPaused
		e.speedScale = prevScale
		e.speedScaleSet = prevScaleSet
	}()
	for rem := d; rem > 0; {
		dt := step
		if rem < dt {
			dt = rem
		}
		e.Step(dt)
		rem -= dt
	}
}

// restartCycle resets emission timing, scheduled bursts, and the PRNG for a new loop cycle while keeping existing live particles and trails alive.
// simTime is intentionally left continuous so noise/turbulence fields acting on overlapping particles from the previous cycle do not jump at the cycle boundary.
func (e *Emitter3D) restartCycle() {
	e.rng = nil
	e.seeded = false
	e.emitAcc = 0
	e.elapsed = 0
	e.burstStart = 0
	clear(e.burstFired)
	e.burstTimes = e.burstTimes[:0]
}

// TrailCount returns the total number of active and fading 3D trails owned by e.
func (e *Emitter3D) TrailCount() int {
	n := len(e.fadingTrails)
	for i := 0; i < e.count && i < len(e.particleTrails); i++ {
		if e.particleTrails[i] != nil {
			n++
		}
	}
	return n
}

// AttachTrail3D enables automatic per-particle 3D ribbon or tube trails on e using cfg.
func (e *Emitter3D) AttachTrail3D(cfg Trail3DConfig) {
	copied := cfg.clone()
	e.Trail = &copied
	if e.count > 0 {
		e.ensureParticleTrails(max(cap(e.pos), e.count))
	}
	maxPts := copied.maxPoints()
	for i := 0; i < e.count && i < len(e.particleTrails); i++ {
		if tr := e.particleTrails[i]; tr != nil {
			tr.trimMax(maxPts)
		}
	}
}

// DetachTrail3D disables automatic per-particle 3D trails on e; existing trails fade out cleanly as their points expire.
func (e *Emitter3D) DetachTrail3D() {
	style := e.trailStyle
	if e.Trail != nil {
		style = e.currentTrailStyle()
	}
	e.Trail = nil
	e.fadeLiveTrails3D(style)
}

// currentTrailStyle returns an immutable snapshot of e.Trail, which must be non-nil, reusing the previous snapshot while Trail's content is unchanged.
func (e *Emitter3D) currentTrailStyle() *Trail3DConfig {
	if e.trailStyle == nil || !e.trailStyle.equal(*e.Trail) {
		s := e.Trail.clone()
		e.trailStyle = &s
	}
	return e.trailStyle
}

// fadeTrail3D moves tr, which has left its particle, to the fading trails under style and reports true, or returns it to the pool and reports false when it is too short to draw.
func (e *Emitter3D) fadeTrail3D(tr *particleTrail3D, style *Trail3DConfig) bool {
	if len(tr.points) < 2 {
		e.releaseTrail3D(tr)
		return false
	}
	tr.style = style
	e.fadingTrails = append(e.fadingTrails, tr)
	return true
}

// fadeLiveTrails3D moves every live particle trail to the fading trails under style and drops the per-particle trail slots, so steps without a Trail take the trail-free kernels again.
func (e *Emitter3D) fadeLiveTrails3D(style *Trail3DConfig) {
	if len(e.particleTrails) == 0 {
		return
	}
	for i := 0; i < e.count && i < len(e.particleTrails); i++ {
		if tr := e.particleTrails[i]; tr != nil {
			e.fadeTrail3D(tr, style)
		}
	}
	e.particleTrails = nil
}

// FrameUV returns the flipbook UV sub-rectangle (uOffset, vOffset, uScale, vScale) for live particle i.
func (e *Emitter3D) FrameUV(i int) (u0, v0, uScale, vScale float32) {
	if !e.Flipbook.Active() {
		return 0, 0, 1, 1
	}
	r := e.Flipbook.UVRect(int(e.frameIdx[i]))
	return r[0], r[1], r[2], r[3]
}

// Particle returns a snapshot of the live particle at index i (0 <= i < Count()).
func (e *Emitter3D) Particle(i int) Particle3D {
	c := e.color[i]
	aByte := clampByte(e.alpha[i] * 255)
	fIdx := int(e.frameIdx[i])
	uv := [4]float32{0, 0, 1, 1}
	if e.Flipbook.Active() {
		uv = e.Flipbook.UVRect(fIdx)
	}
	q := e.particleOrientationAt(i)
	var pointUV [2]float32
	if i < len(e.pointUV) {
		pointUV = e.pointUV[i]
	}
	return Particle3D{
		Position:    e.pos[i],
		Velocity:    e.vel[i],
		Age:         time.Duration(float64(e.age[i]) * float64(time.Second)),
		Lifetime:    time.Duration(float64(e.life[i]) * float64(time.Second)),
		Size:        e.size[i],
		SizeScale:   e.sizeScaleAt(i),
		Alpha:       e.alpha[i],
		Rotation:    e.rot[i],
		Color:       (c & 0xffffff00) | core.Color(aByte),
		Intensity:   e.particleIntensityAt(i),
		Orientation: q,
		Frame:       fIdx,
		UVRect:      uv,
		PointUV:     pointUV,
	}
}

func (e *Emitter3D) sizeScaleAt(i int) math3d.Vec3 {
	if i < len(e.sizeScale) {
		return e.sizeScale[i]
	}
	return math3d.Vec3{X: 1, Y: 1, Z: 1}
}

func (e *Emitter3D) particleOrientationAt(i int) math3d.Quat {
	if e.AlignToVelocity || e.hasAngularVelocity() {
		q := e.orient[i]
		if q != (math3d.Quat{}) {
			return q
		}
	}
	if e.rot[i] != 0 {
		return math3d.QuatFromAxisAngle(math3d.Vec3Up(), e.rot[i])
	}
	return math3d.QuatIdentity()
}

// ParticleWorldPos returns the world-space position of particle i.
// For SpaceWorld emitters this returns the stored position directly; for SpaceLocal emitters it applies the emitter's Rotation and trigger anchor (or Position).
func (e *Emitter3D) ParticleWorldPos(i int) math3d.Vec3 {
	if e.Space != SpaceLocal {
		return e.pos[i]
	}
	rotM, hasRot := quatRotationMatrix(e.Rotation)
	return e.particleWorldPosAt(i, rotM, hasRot)
}

func (e *Emitter3D) particleOriginAt(i int) math3d.Vec3 {
	if i < len(e.hasAnchor) && e.hasAnchor[i] {
		return e.anchorPos[i]
	}
	return e.Position
}

func (e *Emitter3D) particleWorldPosAt(i int, rotM math3d.Mat3, hasRot bool) math3d.Vec3 {
	p := e.pos[i]
	if e.Space != SpaceLocal {
		return p
	}
	if hasRot {
		p = rotM.MulVec3(p)
	}
	return p.Add(e.particleOriginAt(i))
}

func (e *Emitter3D) localPointToWorldAt(i int, p math3d.Vec3, rotM math3d.Mat3, hasRot bool) math3d.Vec3 {
	if e.Space != SpaceLocal {
		return p
	}
	if hasRot {
		p = rotM.MulVec3(p)
	}
	return p.Add(e.particleOriginAt(i))
}

func (e *Emitter3D) worldPointToLocalAt(i int, wp math3d.Vec3, invRotM math3d.Mat3, hasRot bool) math3d.Vec3 {
	if e.Space != SpaceLocal {
		return wp
	}
	d := wp.Sub(e.particleOriginAt(i))
	if hasRot {
		d = invRotM.MulVec3(d)
	}
	return d
}

func (e *Emitter3D) particleWorldVelAt(i int, rotM math3d.Mat3, hasRot bool) math3d.Vec3 {
	v := e.vel[i]
	if e.Space == SpaceLocal && hasRot {
		return rotM.MulVec3(v)
	}
	return v
}

// AppendParticles appends snapshots of all live particles to dst and returns the extended slice.
func (e *Emitter3D) AppendParticles(dst []Particle3D) []Particle3D {
	if e.count == 0 {
		return dst
	}
	for i := range e.count {
		dst = append(dst, e.Particle(i))
	}
	return dst
}

// Particles returns a slice containing snapshots of all live particles.
func (e *Emitter3D) Particles() []Particle3D {
	if e.count == 0 {
		return nil
	}
	return e.AppendParticles(make([]Particle3D, 0, e.count))
}

// Clear removes all live particles, child sub-emitter particles, and trails, and resets the fractional emission accumulator without resetting the PRNG.
func (e *Emitter3D) Clear() {
	for i := 0; i < e.count && i < len(e.particleTrails); i++ {
		if tr := e.particleTrails[i]; tr != nil {
			e.releaseTrail3D(tr)
			e.particleTrails[i] = nil
		}
	}
	for _, tr := range e.fadingTrails {
		e.releaseTrail3D(tr)
	}
	clear(e.fadingTrails)
	e.fadingTrails = e.fadingTrails[:0]
	if len(e.inContact) > 0 {
		clear(e.inContact[:min(e.count, len(e.inContact))])
	}
	if len(e.stuck) > 0 {
		hasStickCollider := false
		for ci := range e.Colliders {
			if e.Colliders[ci].effectiveMode() == CollideStick {
				hasStickCollider = true
				break
			}
		}
		if hasStickCollider {
			clear(e.stuck[:min(e.count, len(e.stuck))])
		} else {
			e.stuck = nil
		}
	}
	e.count = 0
	e.nextSeq = 0
	e.emitAcc = 0
	e.elapsed = 0
	e.burstTimes = e.burstTimes[:0]
	e.burstStart = 0
	clear(e.burstFired)
	e.sorted = false
	e.dynBounds = math3d.AABBEmpty()
	e.dynBoundsLocal = false
	e.trailBounds = math3d.AABBEmpty()
	for _, ch := range e.children {
		if ch != nil {
			ch.Clear()
		}
	}
}

// RestartBursts restarts the Bursts schedule from the current elapsed time without touching live particles: each burst fires again Time after this call, and firings that came due earlier, including those that came due while only Advance ran, are dropped. Call it when a stopped emitter starts emitting again, so the schedule counts from the start instead of releasing every overdue firing on the next Step.
func (e *Emitter3D) RestartBursts() {
	e.burstStart = e.elapsed
	clear(e.burstFired)
}

// Reset clears all live particles, child sub-emitters, trails, and elapsed time, and re-seeds the PRNG from Seed so subsequent steps replay identically.
func (e *Emitter3D) Reset() {
	e.Clear()
	e.rng = nil
	e.seeded = false
	e.simTime = 0
	for _, ch := range e.children {
		if ch != nil {
			ch.Reset()
		}
	}
}

// EffectiveSort returns the resolved [ParticleSortMode] for c.
func (c Emitter3DConfig) EffectiveSort() ParticleSortMode {
	if c.Sort != SortDefault {
		return c.Sort
	}
	if c.Blend == BlendAdditive || c.Blend == BlendOpaque {
		return SortNone
	}
	return SortDepth
}

// EffectiveIntensity returns the emitter's base HDR/emissive intensity multiplier, defaulting to 1 when <= 0 or non-finite.
func (e *Emitter3D) EffectiveIntensity() float32 {
	if e == nil || !(e.Intensity > 0) || isBadFloat(e.Intensity) {
		return 1
	}
	return e.Intensity
}

// HasHDRIntensity reports whether e (or any child sub-emitter) uses a non-unit intensity or intensity curve.
func (e *Emitter3D) HasHDRIntensity() bool {
	if e == nil {
		return false
	}
	if e.EffectiveIntensity() != 1 || len(e.IntensityCurve) > 0 {
		return true
	}
	for _, ch := range e.children {
		if ch != nil && ch.HasHDRIntensity() {
			return true
		}
	}
	return false
}

// EffectiveDepthWrite reports whether e should write depth, honoring DepthWrite when set and defaulting to true for BlendOpaque or AlphaCutoff > 0.
func (e *Emitter3D) EffectiveDepthWrite() bool {
	if e == nil {
		return false
	}
	if e.DepthWrite != nil {
		return *e.DepthWrite
	}
	return e.Blend == BlendOpaque || (e.AlphaCutoff > 0 && !isBadFloat(e.AlphaCutoff))
}

// IsOpaqueStage reports whether e draws in the opaque stage (BlendOpaque or AlphaCutoff > 0) rather than the transparent stage.
func (e *Emitter3D) IsOpaqueStage() bool {
	if e == nil {
		return false
	}
	return e.Blend == BlendOpaque || (e.AlphaCutoff > 0 && !isBadFloat(e.AlphaCutoff))
}

// EffectiveSort returns the resolved [ParticleSortMode] for e (never SortDefault).
func (e *Emitter3D) EffectiveSort() ParticleSortMode {
	if e == nil {
		return SortDepth
	}
	if e.Sort != SortDefault {
		return e.Sort
	}
	if e.Blend == BlendAdditive || e.Blend == BlendOpaque {
		return SortNone
	}
	return SortDepth
}

func (e *Emitter3D) needsSpawnSeq() bool {
	return e.Overflow == OverflowKillOldest || e.Sort == SortOldestFirst || e.Sort == SortYoungestFirst
}

func (e *Emitter3D) particleIntensityAt(i int) float32 {
	base := e.EffectiveIntensity()
	if len(e.IntensityCurve) == 0 {
		return base
	}
	t := clamp01(e.age[i] * e.invLife[i])
	v := base * e.IntensityCurve.At(t)
	if v < 0 || isBadFloat(v) {
		return 0
	}
	return v
}

// SortParticles orders live particles (and child sub-emitters) according to each emitter's [Emitter3D.EffectiveSort] mode.
func (e *Emitter3D) SortParticles(camPos, camForward math3d.Vec3) {
	if e == nil {
		return
	}
	for _, ch := range e.children {
		if ch != nil {
			ch.SortParticles(camPos, camForward)
		}
	}
	switch e.EffectiveSort() {
	case SortDepth:
		e.SortOwnByDepth(camPos, camForward)
	case SortOldestFirst:
		e.sortOwnBySpawnOrder(false)
	case SortYoungestFirst:
		e.sortOwnBySpawnOrder(true)
	default:
		e.sorted = false
	}
}

// SortBySpawnOrder orders live particles (and child sub-emitters) by their monotonic spawn sequence, preserved across swap-removals.
// When youngestFirst is false, oldest particles pack first (newest on top); when true, youngest pack first (oldest on top).
func (e *Emitter3D) SortBySpawnOrder(youngestFirst bool) {
	if e == nil {
		return
	}
	for _, ch := range e.children {
		if ch != nil {
			ch.SortBySpawnOrder(youngestFirst)
		}
	}
	e.sortOwnBySpawnOrder(youngestFirst)
}

func (e *Emitter3D) sortOwnBySpawnOrder(youngestFirst bool) {
	n := e.count
	if n == 0 {
		e.sorted = false
		return
	}
	if len(e.spawnSeq) < n {
		e.ensureSpawnSeq(max(cap(e.pos), n))
	}
	e.ensureSortScratch(n)
	order := e.sortOrder[:n]
	for i := range n {
		order[i] = int32(i)
	}
	seq := e.spawnSeq
	if n > 1 {
		if youngestFirst {
			slices.SortFunc(order, func(a, b int32) int {
				return cmp.Compare(seq[b], seq[a])
			})
		} else {
			slices.SortFunc(order, func(a, b int32) int {
				return cmp.Compare(seq[a], seq[b])
			})
		}
	}
	e.sorted = true
}

// SortByDepth orders the live particles of e and of each child sub-emitter back-to-front along camForward from camPos so alpha-blended particles pack farthest first in subsequent [Emitter3D.AppendInstances] calls.
//
// The order holds within one emitter: AppendInstances still writes e's particles before each child's, so a child particle is packed after every particle of e whatever its depth. Draw each emitter of a hierarchy on its own, with [Emitter3D.SortOwnByDepth] and [Emitter3D.AppendOwnInstances], to give each its own blend and flipbook layout.
//
// It uses a deterministic, zero-allocation 4-pass radix sort over IEEE-754 depth keys. The sorted order remains active until the next Step, Burst, Clear, or Reset.
func (e *Emitter3D) SortByDepth(camPos, camForward math3d.Vec3) {
	for _, ch := range e.children {
		if ch != nil {
			ch.SortByDepth(camPos, camForward)
		}
	}
	e.SortOwnByDepth(camPos, camForward)
}

// SortOwnByDepth orders e's own live particles back-to-front along camForward from camPos, as [Emitter3D.SortByDepth] does, without sorting its child sub-emitters.
func (e *Emitter3D) SortOwnByDepth(camPos, camForward math3d.Vec3) {
	n := e.count
	if n == 0 {
		e.sorted = false
		return
	}
	fwd, ok := unitVec3(camForward)
	if !ok {
		fwd = math3d.Vec3Forward()
	}

	e.ensureSortScratch(n)
	keys := e.sortKeys[:n]
	order := e.sortOrder[:n]
	tmpK := e.sortTmpK[:n]
	tmpO := e.sortTmpO[:n]
	pos := e.pos[:n]

	if e.Space == SpaceLocal {
		// (origin + R*localPos - camPos) · fwd = (origin - camPos)·fwd + localPos · (R^T * fwd)
		localFwd := fwd
		if rotM, hasRot := quatRotationMatrix(e.Rotation); hasRot {
			localFwd = rotM.Transpose().MulVec3(fwd)
		}
		if len(e.hasAnchor) >= n {
			for i := range n {
				orig := e.particleOriginAt(i)
				p := pos[i]
				depth := orig.Sub(camPos).Dot(fwd) + p.X*localFwd.X + p.Y*localFwd.Y + p.Z*localFwd.Z
				keys[i] = float32SortKeyDesc(depth)
				order[i] = int32(i)
			}
		} else {
			baseDepth := e.Position.Sub(camPos).Dot(fwd)
			for i := range n {
				p := pos[i]
				depth := baseDepth + p.X*localFwd.X + p.Y*localFwd.Y + p.Z*localFwd.Z
				keys[i] = float32SortKeyDesc(depth)
				order[i] = int32(i)
			}
		}
	} else {
		cx, cy, cz := camPos.X, camPos.Y, camPos.Z
		fx, fy, fz := fwd.X, fwd.Y, fwd.Z
		for i := range n {
			p := pos[i]
			depth := (p.X-cx)*fx + (p.Y-cy)*fy + (p.Z-cz)*fz
			keys[i] = float32SortKeyDesc(depth)
			order[i] = int32(i)
		}
	}

	if n > 1 {
		radixSortKeys(keys, order, tmpK, tmpO)
	}
	e.sorted = true
}

// AppendInstances packs all live particles (including child sub-emitters) into dst in the little-endian 40-byte [ParticleInstanceStride] GPU layout facing (camRight, camUp) and returns the extended slice.
//
// If [Emitter3D.SortByDepth] was called since the last mutation, instances are written in back-to-front sorted order. It allocates only when dst lacks capacity for TotalCount() * ParticleInstanceStride more bytes.
//
// Every particle is packed for one draw with e's Blend and layout; a child whose Blend or Flipbook differs from e's needs its own draw with [Emitter3D.AppendOwnInstances] or [Emitter3D.AppendOwnFlipbookInstances].
func (e *Emitter3D) AppendInstances(dst []byte, camRight, camUp math3d.Vec3) []byte {
	dst = e.appendQuadInstances(dst, camRight, camUp, false, false)
	for _, ch := range e.children {
		if ch != nil {
			dst = ch.AppendInstances(dst, camRight, camUp)
		}
	}
	return dst
}

// AppendHDRInstances packs all live particles (including child sub-emitters) into dst in the little-endian 44-byte [ParticleHDRInstanceStride] GPU layout (40-byte quad instance + float32 intensity) facing (camRight, camUp).
func (e *Emitter3D) AppendHDRInstances(dst []byte, camRight, camUp math3d.Vec3) []byte {
	dst = e.appendQuadInstances(dst, camRight, camUp, false, true)
	for _, ch := range e.children {
		if ch != nil {
			dst = ch.AppendHDRInstances(dst, camRight, camUp)
		}
	}
	return dst
}

// AppendFlipbookInstances packs all live particles (including child sub-emitters) into dst in the little-endian 56-byte [ParticleFlipbookInstanceStride] GPU layout (40-byte quad instance + 16-byte UV sub-rect) facing (camRight, camUp).
func (e *Emitter3D) AppendFlipbookInstances(dst []byte, camRight, camUp math3d.Vec3) []byte {
	dst = e.appendQuadInstances(dst, camRight, camUp, true, false)
	for _, ch := range e.children {
		if ch != nil {
			dst = ch.AppendFlipbookInstances(dst, camRight, camUp)
		}
	}
	return dst
}

// AppendFlipbookHDRInstances packs all live particles (including child sub-emitters) into dst in the little-endian 60-byte [ParticleFlipbookHDRInstanceStride] GPU layout (56-byte flipbook instance + float32 intensity) facing (camRight, camUp).
func (e *Emitter3D) AppendFlipbookHDRInstances(dst []byte, camRight, camUp math3d.Vec3) []byte {
	dst = e.appendQuadInstances(dst, camRight, camUp, true, true)
	for _, ch := range e.children {
		if ch != nil {
			dst = ch.AppendFlipbookHDRInstances(dst, camRight, camUp)
		}
	}
	return dst
}

// AppendOwnInstances packs e's own live particles, without its child sub-emitters, into dst in the [ParticleInstanceStride] layout [Emitter3D.AppendInstances] writes.
func (e *Emitter3D) AppendOwnInstances(dst []byte, camRight, camUp math3d.Vec3) []byte {
	return e.appendQuadInstances(dst, camRight, camUp, false, false)
}

// AppendOwnHDRInstances packs e's own live particles, without its child sub-emitters, into dst in the [ParticleHDRInstanceStride] layout [Emitter3D.AppendHDRInstances] writes.
func (e *Emitter3D) AppendOwnHDRInstances(dst []byte, camRight, camUp math3d.Vec3) []byte {
	return e.appendQuadInstances(dst, camRight, camUp, false, true)
}

// AppendOwnFlipbookInstances packs e's own live particles, without its child sub-emitters, into dst in the [ParticleFlipbookInstanceStride] layout [Emitter3D.AppendFlipbookInstances] writes.
func (e *Emitter3D) AppendOwnFlipbookInstances(dst []byte, camRight, camUp math3d.Vec3) []byte {
	return e.appendQuadInstances(dst, camRight, camUp, true, false)
}

// AppendOwnFlipbookHDRInstances packs e's own live particles, without its child sub-emitters, into dst in the [ParticleFlipbookHDRInstanceStride] layout [Emitter3D.AppendFlipbookHDRInstances] writes.
func (e *Emitter3D) AppendOwnFlipbookHDRInstances(dst []byte, camRight, camUp math3d.Vec3) []byte {
	return e.appendQuadInstances(dst, camRight, camUp, true, true)
}

func planeBasis(normal math3d.Vec3) (right, up math3d.Vec3) {
	ref := math3d.Vec3Right()
	if math.Abs(float64(normal.Dot(ref))) > 0.9 {
		ref = math3d.Vec3{X: 0, Y: 0, Z: 1}
	}
	up, _ = unitVec3(normal.Cross(ref))
	right, _ = unitVec3(up.Cross(normal))
	return right, up
}

func (e *Emitter3D) appendQuadInstances(dst []byte, camRight, camUp math3d.Vec3, withFlipbook, withHDR bool) []byte {
	n := e.count
	if n == 0 {
		return dst
	}
	stride := ParticleInstanceStride
	switch {
	case withFlipbook && withHDR:
		stride = ParticleFlipbookHDRInstanceStride
	case withFlipbook:
		stride = ParticleFlipbookInstanceStride
	case withHDR:
		stride = ParticleHDRInstanceStride
	}
	need := n * stride
	start := len(dst)
	dst = slices.Grow(dst, need)[:start+need]
	out := dst[start:]

	cRight, cUp, cBack := orthonormalCameraAxes(camRight, camUp)

	isLocal := e.Space == SpaceLocal
	var localMat math3d.Mat3
	hasLocalRot := false
	if isLocal {
		localMat, hasLocalRot = quatRotationMatrix(e.Rotation)
	}
	epos := e.Position
	useAnchors := isLocal && len(e.hasAnchor) >= n

	var cylRight, cylUp math3d.Vec3
	var planeRight, planeUp math3d.Vec3
	switch e.Billboard {
	case BillboardCylindrical:
		cylRight, cylUp = cylindricalAxes(e.Axis, cRight, cBack)
	case BillboardHorizontal:
		normal, ok := unitVec3(e.Axis)
		if !ok {
			normal = math3d.Vec3Up()
		}
		planeRight, planeUp = planeBasis(normal)
	case BillboardFixed:
		normal, ok := unitVec3(e.Axis)
		if !ok {
			normal = math3d.Vec3{X: 0, Y: 0, Z: 1}
		}
		if isLocal && hasLocalRot {
			if rn, okR := unitVec3(localMat.MulVec3(normal)); okR {
				normal = rn
			}
		}
		planeRight, planeUp = planeBasis(normal)
	}
	stretchFactor := e.StretchFactor
	if stretchFactor <= 0 || isBadFloat(stretchFactor) {
		stretchFactor = defaultStretchFactor
	}
	stretchMin := e.StretchMin
	if !(stretchMin > 0) || isBadFloat(stretchMin) {
		stretchMin = 0
	}
	stretchMax := e.StretchMax
	if !(stretchMax > 0) || isBadFloat(stretchMax) {
		stretchMax = 0
	}

	useOrder := e.sorted && len(e.sortOrder) >= n
	hasFlipbook := withFlipbook && e.Flipbook.Active()
	hasSizeScale := len(e.sizeScale) >= n
	var intenCurve fastFloatCurve
	hasIntenCurve := withHDR && len(e.IntensityCurve) > 0
	if hasIntenCurve {
		intenCurve = prepFloatCurve(e.IntensityCurve)
	}

	pp := packQuadParams{
		cRight:            cRight,
		cUp:               cUp,
		cBack:             cBack,
		cylRight:          cylRight,
		cylUp:             cylUp,
		planeRight:        planeRight,
		planeUp:           planeUp,
		localMat:          localMat,
		epos:              epos,
		stretchFactor:     stretchFactor,
		stretchMin:        stretchMin,
		stretchMax:        stretchMax,
		baseIntensity:     e.EffectiveIntensity(),
		intensityCurve:    intenCurve,
		stride:            stride,
		isLocal:           isLocal,
		hasLocalRot:       hasLocalRot,
		useAnchors:        useAnchors,
		useOrder:          useOrder,
		withFlipbook:      withFlipbook,
		withHDR:           withHDR,
		hasFlipbook:       hasFlipbook,
		hasSizeScale:      hasSizeScale,
		hasIntensityCurve: hasIntenCurve,
	}
	if workers := particleWorkers(n, 16384); workers > 1 {
		e.packParams = pp
		var wg sync.WaitGroup
		wg.Add(workers)
		for wi := range workers {
			go packQuadWorker(e, out, (wi*n)/workers, ((wi+1)*n)/workers, &e.packParams, &wg)
		}
		wg.Wait()
	} else {
		e.packQuadRange(out, 0, n, &pp)
	}

	return dst
}

// AppendMeshInstanceIndices appends the deterministic mesh variant index in [0, len(pass.EffectiveMeshPaths())-1]
// for every live particle (including child sub-emitters) in the exact same order as [Emitter3D.AppendMeshInstances].
func (e *Emitter3D) AppendMeshInstanceIndices(dst []int, pass DrawPass3D) []int {
	dst = e.appendOwnMeshInstanceIndices(dst, pass)
	for _, ch := range e.children {
		if ch != nil {
			dst = ch.AppendMeshInstanceIndices(dst, pass)
		}
	}
	return dst
}

func (e *Emitter3D) appendOwnMeshInstanceIndices(dst []int, pass DrawPass3D) []int {
	n := e.count
	if n == 0 {
		return dst
	}
	useOrder := e.sorted && len(e.sortOrder) >= n
	order := e.sortOrder
	hasRolls := len(e.meshRoll) >= n
	for k := range n {
		idx := k
		if useOrder {
			idx = int(order[k])
		}
		var roll float32
		if hasRolls {
			roll = e.meshRoll[idx]
		}
		dst = append(dst, pass.SelectMeshIndex(roll))
	}
	return dst
}

// AppendMeshInstancesByVariant packs live particles (including child sub-emitters) into per-variant 84-byte
// [ParticleMeshInstanceStride] instance slices matching pass.EffectiveMeshPaths(). dst is grown if needed
// to hold len(pass.EffectiveMeshPaths()) buckets (or 1 bucket when pass names no mesh paths).
func (e *Emitter3D) AppendMeshInstancesByVariant(dst [][]byte, pass DrawPass3D) [][]byte {
	numVariants := len(pass.EffectiveMeshPaths())
	if numVariants <= 1 {
		if len(dst) < 1 {
			dst = append(dst, nil)
		}
		dst[0] = e.AppendMeshInstances(dst[0])
		return dst[:1]
	}
	for len(dst) < numVariants {
		dst = append(dst, nil)
	}
	dst = e.appendOwnMeshInstancesByVariant(dst, pass, numVariants)
	for _, ch := range e.children {
		if ch != nil {
			dst = ch.AppendMeshInstancesByVariant(dst, pass)
		}
	}
	return dst[:numVariants]
}

func (e *Emitter3D) appendOwnMeshInstancesByVariant(dst [][]byte, pass DrawPass3D, numVariants int) [][]byte {
	n := e.count
	if n == 0 {
		return dst
	}
	isLocal := e.Space == SpaceLocal
	var localMat math3d.Mat3
	hasLocalRot := false
	var localQuat math3d.Quat
	if isLocal {
		localMat, hasLocalRot = quatRotationMatrix(e.Rotation)
		if hasLocalRot {
			localQuat = e.Rotation.Norm()
		}
	}
	epos := e.Position
	useAnchors := isLocal && len(e.hasAnchor) >= n
	useOrder := e.sorted && len(e.sortOrder) >= n
	order := e.sortOrder
	hasFlipbook := e.Flipbook.Active()
	hasRolls := len(e.meshRoll) >= n

	var slot [ParticleMeshInstanceStride]byte
	for k := range n {
		idx := k
		if useOrder {
			idx = int(order[k])
		}
		var roll float32
		if hasRolls {
			roll = e.meshRoll[idx]
		}
		vi := pass.SelectMeshIndex(roll)
		if vi < 0 || vi >= numVariants {
			vi = 0
		}
		p := e.pos[idx]
		if isLocal {
			if hasLocalRot {
				p = localMat.MulVec3(p)
			}
			orig := epos
			if useAnchors && e.hasAnchor[idx] {
				orig = e.anchorPos[idx]
			}
			p.X += orig.X
			p.Y += orig.Y
			p.Z += orig.Z
		}
		sz := e.size[idx]
		if !(sz > 0) {
			sz = 0
		}
		scaleVec := math3d.Vec3{X: sz, Y: sz, Z: sz}
		if idx < len(e.sizeScale) {
			ss := e.sizeScale[idx]
			scaleVec = math3d.Vec3{X: sz * ss.X, Y: sz * ss.Y, Z: sz * ss.Z}
		}
		q := e.particleOrientationAt(idx)
		if isLocal && hasLocalRot {
			q = localQuat.Mul(q).Norm()
		}
		m := math3d.Transform{
			Pos:   p,
			Rot:   q,
			Scale: scaleVec,
		}.ToMat4()

		c := e.color[idx]
		aByte := byte(clampByte(e.alpha[idx] * 255))
		uv := [4]float32{0, 0, 1, 1}
		if hasFlipbook {
			uv = e.Flipbook.UVRect(int(e.frameIdx[idx]))
		}
		for j, f := range m {
			binary.LittleEndian.PutUint32(slot[j*4:], math.Float32bits(f))
		}
		slot[64] = byte(c >> 24)
		slot[65] = byte(c >> 16)
		slot[66] = byte(c >> 8)
		slot[67] = aByte
		binary.LittleEndian.PutUint32(slot[68:], math.Float32bits(uv[0]))
		binary.LittleEndian.PutUint32(slot[72:], math.Float32bits(uv[1]))
		binary.LittleEndian.PutUint32(slot[76:], math.Float32bits(uv[2]))
		binary.LittleEndian.PutUint32(slot[80:], math.Float32bits(uv[3]))
		dst[vi] = append(dst[vi], slot[:]...)
	}
	return dst
}

// AppendMeshInstances packs all live particles (including child sub-emitters) into dst in the little-endian 84-byte [ParticleMeshInstanceStride] layout matching render3d.InstanceStride:
// column-major Mat4 model transform (64B) + RGBA8 color (4B) + Vec4 custom flipbook UV rect (16B).
func (e *Emitter3D) AppendMeshInstances(dst []byte) []byte {
	dst = e.appendOwnMeshInstances(dst, false)
	for _, ch := range e.children {
		if ch != nil {
			dst = ch.AppendMeshInstances(dst)
		}
	}
	return dst
}

// AppendMeshHDRInstances packs all live particles (including child sub-emitters) into dst in the little-endian 88-byte [ParticleMeshHDRInstanceStride] layout (84-byte mesh instance + float32 intensity).
func (e *Emitter3D) AppendMeshHDRInstances(dst []byte) []byte {
	dst = e.appendOwnMeshInstances(dst, true)
	for _, ch := range e.children {
		if ch != nil {
			dst = ch.AppendMeshHDRInstances(dst)
		}
	}
	return dst
}

func (e *Emitter3D) appendOwnMeshInstances(dst []byte, withHDR bool) []byte {
	n := e.count
	if n == 0 {
		return dst
	}
	stride := ParticleMeshInstanceStride
	if withHDR {
		stride = ParticleMeshHDRInstanceStride
	}
	need := n * stride
	start := len(dst)
	dst = slices.Grow(dst, need)[:start+need]
	out := dst[start:]

	isLocal := e.Space == SpaceLocal
	var localMat math3d.Mat3
	hasLocalRot := false
	var localQuat math3d.Quat
	if isLocal {
		localMat, hasLocalRot = quatRotationMatrix(e.Rotation)
		if hasLocalRot {
			localQuat = e.Rotation.Norm()
		}
	}
	epos := e.Position
	useAnchors := isLocal && len(e.hasAnchor) >= n
	useOrder := e.sorted && len(e.sortOrder) >= n
	order := e.sortOrder
	hasFlipbook := e.Flipbook.Active()
	var flipCols, flipTotal int
	var flipUScale, flipVScale float32
	if hasFlipbook {
		flipCols = e.Flipbook.cols()
		flipRows := e.Flipbook.rows()
		flipTotal = e.Flipbook.TotalFrames()
		flipUScale = 1 / float32(flipCols)
		flipVScale = 1 / float32(flipRows)
	}
	useOrient := e.AlignToVelocity || e.hasAngularVelocity()
	hasSizeScale := len(e.sizeScale) > 0
	baseIntensity := e.EffectiveIntensity()
	var intenCurve fastFloatCurve
	hasIntenCurve := withHDR && len(e.IntensityCurve) > 0
	if hasIntenCurve {
		intenCurve = prepFloatCurve(e.IntensityCurve)
	}

	posArr := e.pos
	sizeArr := e.size
	sizeScaleArr := e.sizeScale
	orientArr := e.orient
	rotArr := e.rot
	colorArr := e.color
	alphaArr := e.alpha
	frameIdxArr := e.frameIdx

	for k := range n {
		idx := k
		if useOrder {
			idx = int(order[k])
		}
		p := posArr[idx]
		if isLocal {
			if hasLocalRot {
				p = localMat.MulVec3(p)
			}
			orig := epos
			if useAnchors && e.hasAnchor[idx] {
				orig = e.anchorPos[idx]
			}
			p.X += orig.X
			p.Y += orig.Y
			p.Z += orig.Z
		}
		sz := sizeArr[idx]
		if !(sz > 0) {
			sz = 0
		}
		scaleVec := math3d.Vec3{X: sz, Y: sz, Z: sz}
		if hasSizeScale && idx < len(sizeScaleArr) {
			ss := sizeScaleArr[idx]
			scaleVec = math3d.Vec3{X: sz * ss.X, Y: sz * ss.Y, Z: sz * ss.Z}
		}
		var q math3d.Quat
		if useOrient {
			q = orientArr[idx]
			if q == (math3d.Quat{}) {
				if r := rotArr[idx]; r != 0 {
					q = math3d.QuatFromAxisAngle(math3d.Vec3Up(), r)
				} else {
					q = math3d.QuatIdentity()
				}
			}
		} else if r := rotArr[idx]; r != 0 {
			q = math3d.QuatFromAxisAngle(math3d.Vec3Up(), r)
		} else {
			q = math3d.QuatIdentity()
		}
		if isLocal && hasLocalRot {
			q = localQuat.Mul(q).Norm()
		}
		m := math3d.TRS(p, q, scaleVec)

		c := colorArr[idx]
		aByte := byte(clampByte(alphaArr[idx] * 255))
		var u0, v0, uS, vS float32 = 0, 0, 1, 1
		if hasFlipbook && flipTotal > 1 {
			fi := int(frameIdxArr[idx])
			if fi < 0 {
				fi = 0
			} else if fi >= flipTotal {
				fi = flipTotal - 1
			}
			u0 = float32(fi%flipCols) * flipUScale
			v0 = float32(fi/flipCols) * flipVScale
			uS = flipUScale
			vS = flipVScale
		}

		base := k * stride
		slot := out[base : base+stride : base+stride]
		_ = slot[83]
		binary.LittleEndian.PutUint32(slot[0:], math.Float32bits(m[0]))
		binary.LittleEndian.PutUint32(slot[4:], math.Float32bits(m[1]))
		binary.LittleEndian.PutUint32(slot[8:], math.Float32bits(m[2]))
		binary.LittleEndian.PutUint32(slot[12:], math.Float32bits(m[3]))
		binary.LittleEndian.PutUint32(slot[16:], math.Float32bits(m[4]))
		binary.LittleEndian.PutUint32(slot[20:], math.Float32bits(m[5]))
		binary.LittleEndian.PutUint32(slot[24:], math.Float32bits(m[6]))
		binary.LittleEndian.PutUint32(slot[28:], math.Float32bits(m[7]))
		binary.LittleEndian.PutUint32(slot[32:], math.Float32bits(m[8]))
		binary.LittleEndian.PutUint32(slot[36:], math.Float32bits(m[9]))
		binary.LittleEndian.PutUint32(slot[40:], math.Float32bits(m[10]))
		binary.LittleEndian.PutUint32(slot[44:], math.Float32bits(m[11]))
		binary.LittleEndian.PutUint32(slot[48:], math.Float32bits(m[12]))
		binary.LittleEndian.PutUint32(slot[52:], math.Float32bits(m[13]))
		binary.LittleEndian.PutUint32(slot[56:], math.Float32bits(m[14]))
		binary.LittleEndian.PutUint32(slot[60:], math.Float32bits(m[15]))
		slot[64] = byte(c >> 24)
		slot[65] = byte(c >> 16)
		slot[66] = byte(c >> 8)
		slot[67] = aByte
		binary.LittleEndian.PutUint32(slot[68:], math.Float32bits(u0))
		binary.LittleEndian.PutUint32(slot[72:], math.Float32bits(v0))
		binary.LittleEndian.PutUint32(slot[76:], math.Float32bits(uS))
		binary.LittleEndian.PutUint32(slot[80:], math.Float32bits(vS))
		if withHDR {
			inten := baseIntensity
			if hasIntenCurve {
				t := clamp01(e.age[idx] * e.invLife[idx])
				inten *= intenCurve.eval(t)
				if inten < 0 || isBadFloat(inten) {
					inten = 0
				}
			}
			binary.LittleEndian.PutUint32(slot[84:], math.Float32bits(inten))
		}
	}
	return dst
}

// AppendTrailVertices builds triangle-list vertices of [Trail3DVertexStride] bytes for all active and fading 3D trails on e and its child sub-emitters.
func (e *Emitter3D) AppendTrailVertices(dst []byte, camPos, camRight, camUp math3d.Vec3) []byte {
	return e.appendTrailVertices(dst, camPos, camRight, camUp, false)
}

// AppendTrailHDRVertices builds triangle-list vertices of [Trail3DHDRVertexStride] bytes (36-byte trail vertex + float32 intensity) for all active and fading 3D trails on e and its child sub-emitters.
func (e *Emitter3D) AppendTrailHDRVertices(dst []byte, camPos, camRight, camUp math3d.Vec3) []byte {
	return e.appendTrailVertices(dst, camPos, camRight, camUp, true)
}

func (e *Emitter3D) appendTrailVertices(dst []byte, camPos, camRight, camUp math3d.Vec3, withHDR bool) []byte {
	var reduceFlashes bool
	if len(e.fadingTrails) > 0 || len(e.particleTrails) > 0 {
		reduceFlashes = e.reducingFlashes()
	}
	emitTrail := func(tr *particleTrail3D, cfg *Trail3DConfig) {
		if tr == nil || len(tr.points) < 2 {
			return
		}
		if cfg.Mode == Trail3DTube {
			dst = tr.appendTube(dst, *cfg, reduceFlashes, withHDR)
		} else {
			dst = tr.appendRibbon(dst, *cfg, reduceFlashes, camPos, camRight, camUp, withHDR)
		}
	}
	for _, tr := range e.fadingTrails {
		emitTrail(tr, tr.fadeStyle())
	}
	if len(e.particleTrails) > 0 {
		// Live trails left behind by a Trail set to nil since the last Step draw with the style they will fade under.
		live := e.Trail
		if live == nil {
			live = e.trailStyle
		}
		if live == nil {
			live = &zeroTrail3DConfig
		}
		for i := 0; i < e.count && i < len(e.particleTrails); i++ {
			emitTrail(e.particleTrails[i], live)
		}
	}
	for _, ch := range e.children {
		if ch != nil {
			ch.inheritedReduceFlashes = e.reduceFlashesFunc()
			dst = ch.appendTrailVertices(dst, camPos, camRight, camUp, withHDR)
		}
	}
	return dst
}

func (e *Emitter3D) maxParticles() int {
	if e.MaxParticles > 0 {
		return e.MaxParticles
	}
	return defaultMaxParticles
}

func (e *Emitter3D) baseColor() core.Color {
	if e.Color != 0 {
		return e.Color
	}
	return core.RGB(0xffffff)
}

func (e *Emitter3D) hasAngularVelocity() bool {
	return e.AngularVelocityMin != (math3d.Vec3{}) || e.AngularVelocityMax != (math3d.Vec3{})
}

func (e *Emitter3D) initRNG() {
	if !e.seeded {
		e.rng = rand.New(rand.NewPCG(e.Seed, pcgStream))
		e.seeded = true
	}
}

func (e *Emitter3D) hasSizeScale() bool {
	return e.SizeScaleMin != (math3d.Vec3{}) || e.SizeScaleMax != (math3d.Vec3{})
}

func (e *Emitter3D) hasMaxCurves() bool {
	return len(e.SizeCurveMax) > 0 || len(e.AlphaCurveMax) > 0 || len(e.RotationCurveMax) > 0
}

func (e *Emitter3D) hasMultiMeshPass() bool {
	for _, dp := range e.DrawPasses {
		if dp.Kind == DrawPass3DMesh && len(dp.MeshPaths) > 1 {
			return true
		}
	}
	return false
}

func (e *Emitter3D) ensureSpawnSeq(want int) {
	if want <= 0 || len(e.spawnSeq) >= want {
		return
	}
	next := make([]uint64, want)
	copy(next, e.spawnSeq[:min(e.count, len(e.spawnSeq))])
	for i := range e.count {
		if next[i] == 0 {
			e.nextSeq++
			next[i] = e.nextSeq
		}
	}
	e.spawnSeq = next
}

func (e *Emitter3D) ensureSizeScale(want int) {
	if want <= 0 || len(e.sizeScale) >= want {
		return
	}
	next := make([]math3d.Vec3, want)
	nCopy := min(e.count, len(e.sizeScale))
	copy(next, e.sizeScale[:nCopy])
	for i := nCopy; i < e.count; i++ {
		next[i] = math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	e.sizeScale = next
}

func (e *Emitter3D) ensureStartColor(want int) {
	if want <= 0 || len(e.startColor) >= want {
		return
	}
	nextCol := make([]core.Color, want)
	nextMode := make([]uint8, want)
	copy(nextCol, e.startColor[:min(e.count, len(e.startColor))])
	copy(nextMode, e.colorMode[:min(e.count, len(e.colorMode))])
	e.startColor = nextCol
	e.colorMode = nextMode
}

func (e *Emitter3D) ensureCurveFactor(want int) {
	if want <= 0 || len(e.curveFactor) >= want {
		return
	}
	next := make([]float32, want)
	copy(next, e.curveFactor[:min(e.count, len(e.curveFactor))])
	e.curveFactor = next
}

func (e *Emitter3D) ensurePointUV(want int) {
	if want <= 0 || len(e.pointUV) >= want {
		return
	}
	next := make([][2]float32, want)
	copy(next, e.pointUV[:min(e.count, len(e.pointUV))])
	e.pointUV = next
}

func (e *Emitter3D) ensureInContact(want int) {
	if want <= 0 || len(e.inContact) >= want {
		return
	}
	next := make([]bool, want)
	copy(next, e.inContact[:min(e.count, len(e.inContact))])
	e.inContact = next
}

func (e *Emitter3D) ensureStuck(want int) {
	if want <= 0 || len(e.stuck) >= want {
		return
	}
	next := make([]bool, want)
	copy(next, e.stuck[:min(e.count, len(e.stuck))])
	e.stuck = next
}

func (e *Emitter3D) ensureParticleTrails(want int) {
	if want <= 0 || len(e.particleTrails) >= want {
		return
	}
	next := make([]*particleTrail3D, want)
	copy(next, e.particleTrails[:min(e.count, len(e.particleTrails))])
	e.particleTrails = next
}

func (e *Emitter3D) ensureCap(want int) {
	if cap(e.pos) >= want {
		if e.Trail != nil && len(e.particleTrails) < cap(e.pos) {
			e.ensureParticleTrails(cap(e.pos))
		}
		if len(e.Colliders) > 0 && len(e.inContact) < cap(e.pos) {
			e.ensureInContact(cap(e.pos))
		}
		if e.needsSpawnSeq() && len(e.spawnSeq) < cap(e.pos) {
			e.ensureSpawnSeq(cap(e.pos))
		}
		if e.hasSizeScale() && len(e.sizeScale) < cap(e.pos) {
			e.ensureSizeScale(cap(e.pos))
		}
		if (len(e.StartColor) > 0 || e.Shape.pointColors() != nil) && len(e.startColor) < cap(e.pos) {
			e.ensureStartColor(cap(e.pos))
		}
		if e.Shape.pointUVs() != nil && len(e.pointUV) < cap(e.pos) {
			e.ensurePointUV(cap(e.pos))
		}
		if e.hasMaxCurves() && len(e.curveFactor) < cap(e.pos) {
			e.ensureCurveFactor(cap(e.pos))
		}
		if e.subDepth > 0 && e.Space == SpaceLocal && len(e.anchorPos) < cap(e.pos) {
			nextPos := make([]math3d.Vec3, cap(e.pos))
			nextHas := make([]bool, cap(e.pos))
			copy(nextPos, e.anchorPos[:min(e.count, len(e.anchorPos))])
			copy(nextHas, e.hasAnchor[:min(e.count, len(e.hasAnchor))])
			e.anchorPos = nextPos
			e.hasAnchor = nextHas
		}
		return
	}
	newCap := grownParticleCap(cap(e.pos), want, e.maxParticles())
	growVec3 := func(s []math3d.Vec3) []math3d.Vec3 {
		next := make([]math3d.Vec3, newCap)
		copy(next, s[:min(e.count, len(s))])
		return next
	}
	growF32 := func(s []float32) []float32 {
		next := make([]float32, newCap)
		copy(next, s[:min(e.count, len(s))])
		return next
	}
	growCol := func(s []core.Color) []core.Color {
		next := make([]core.Color, newCap)
		copy(next, s[:min(e.count, len(s))])
		return next
	}
	growQuat := func(s []math3d.Quat) []math3d.Quat {
		next := make([]math3d.Quat, newCap)
		copy(next, s[:min(e.count, len(s))])
		return next
	}
	growI32 := func(s []int32) []int32 {
		next := make([]int32, newCap)
		copy(next, s[:min(e.count, len(s))])
		return next
	}
	e.pos = growVec3(e.pos)
	e.vel = growVec3(e.vel)
	e.age = growF32(e.age)
	e.life = growF32(e.life)
	e.invLife = growF32(e.invLife)
	e.baseSize = growF32(e.baseSize)
	e.initRot = growF32(e.initRot)
	e.rotSpeed = growF32(e.rotSpeed)
	e.size = growF32(e.size)
	e.rot = growF32(e.rot)
	e.alpha = growF32(e.alpha)
	e.color = growCol(e.color)
	e.orient = growQuat(e.orient)
	e.angVel = growVec3(e.angVel)
	e.frameStart = growI32(e.frameStart)
	e.frameIdx = growI32(e.frameIdx)

	if e.Trail != nil || len(e.particleTrails) > 0 {
		next := make([]*particleTrail3D, newCap)
		copy(next, e.particleTrails[:min(e.count, len(e.particleTrails))])
		e.particleTrails = next
	}
	if len(e.Colliders) > 0 || len(e.inContact) > 0 {
		next := make([]bool, newCap)
		copy(next, e.inContact[:min(e.count, len(e.inContact))])
		e.inContact = next
	}
	if len(e.stuck) > 0 {
		next := make([]bool, newCap)
		copy(next, e.stuck[:min(e.count, len(e.stuck))])
		e.stuck = next
	}
	if e.needsSpawnSeq() || len(e.spawnSeq) > 0 {
		e.ensureSpawnSeq(newCap)
	}
	if e.hasSizeScale() || len(e.sizeScale) > 0 {
		next := make([]math3d.Vec3, newCap)
		nCopy := min(e.count, len(e.sizeScale))
		copy(next, e.sizeScale[:nCopy])
		for i := nCopy; i < e.count; i++ {
			next[i] = math3d.Vec3{X: 1, Y: 1, Z: 1}
		}
		e.sizeScale = next
	}
	if len(e.StartColor) > 0 || len(e.startColor) > 0 || e.Shape.pointColors() != nil {
		e.startColor = growCol(e.startColor)
		nextMode := make([]uint8, newCap)
		copy(nextMode, e.colorMode[:min(e.count, len(e.colorMode))])
		e.colorMode = nextMode
	}
	if e.hasMaxCurves() || len(e.curveFactor) > 0 {
		e.curveFactor = growF32(e.curveFactor)
	}
	if e.hasMultiMeshPass() || len(e.meshRoll) > 0 {
		e.meshRoll = growF32(e.meshRoll)
	}
	if e.Shape.pointUVs() != nil || len(e.pointUV) > 0 {
		next := make([][2]float32, newCap)
		copy(next, e.pointUV[:min(e.count, len(e.pointUV))])
		e.pointUV = next
	}
	if (e.subDepth > 0 && e.Space == SpaceLocal) || len(e.anchorPos) > 0 {
		e.anchorPos = growVec3(e.anchorPos)
		nextHas := make([]bool, newCap)
		copy(nextHas, e.hasAnchor[:min(e.count, len(e.hasAnchor))])
		e.hasAnchor = nextHas
	}
	if e.constSubStride > 0 {
		need := newCap * e.constSubStride
		next := make([]float32, need)
		copy(next, e.subAcc[:min(e.count*e.constSubStride, len(e.subAcc))])
		e.subAcc = next
	}
}

func (e *Emitter3D) ensureConstSubAcc(constCount int) {
	if constCount <= 0 {
		return
	}
	needCap := max(cap(e.pos), e.count)
	need := needCap * constCount
	if e.constSubStride == constCount && len(e.subAcc) >= need {
		return
	}
	next := make([]float32, need)
	if e.constSubStride > 0 {
		copyStride := min(e.constSubStride, constCount)
		for i := range e.count {
			for k := range copyStride {
				next[i*constCount+k] = e.subAcc[i*e.constSubStride+k]
			}
		}
	}
	e.constSubStride = constCount
	e.subAcc = next
}

func (e *Emitter3D) ensureSortScratch(n int) {
	if cap(e.sortKeys) < n {
		newCap := grownParticleCap(cap(e.sortKeys), n, e.maxParticles())
		e.sortKeys = make([]uint32, newCap)
		e.sortOrder = make([]int32, newCap)
		e.sortTmpK = make([]uint32, newCap)
		e.sortTmpO = make([]int32, newCap)
	}
}

func (e *Emitter3D) acquireTrail3D(maxPts int) *particleTrail3D {
	if n := len(e.trailPool); n > 0 {
		tr := e.trailPool[n-1]
		e.trailPool[n-1] = nil
		e.trailPool = e.trailPool[:n-1]
		tr.reset(maxPts)
		return tr
	}
	tr := &particleTrail3D{}
	tr.reset(maxPts)
	return tr
}

func (e *Emitter3D) releaseTrail3D(tr *particleTrail3D) {
	if tr == nil {
		return
	}
	tr.points = tr.points[:0]
	tr.style = nil
	if len(e.trailPool) < e.maxParticles()*2 {
		e.trailPool = append(e.trailPool, tr)
	}
}

func (e *Emitter3D) ensureChildEmitter3D(idx int, rule SubEmitterRule3D) *Emitter3D {
	if len(e.children) < len(e.SubEmitters) {
		next := make([]*Emitter3D, len(e.SubEmitters))
		copy(next, e.children)
		e.children = next
	}
	ch := e.children[idx]
	if ch == nil {
		cfg := rule.Config.clone()
		if cfg.Seed == 0 {
			cfg.Seed = e.Seed ^ (uint64(idx+1) * pcgStream)
		}
		ch = NewEmitter3D(cfg)
		ch.subDepth = e.subDepth + 1
		e.children[idx] = ch
	}
	ch.inheritedReduceFlashes = e.reduceFlashesFunc()
	return ch
}

// reduceFlashesFunc returns e's own ReduceFlashes, or the one a child sub-emitter that sets none inherits from its parent.
func (e *Emitter3D) reduceFlashesFunc() func() bool {
	if e.ReduceFlashes != nil {
		return e.ReduceFlashes
	}
	return e.inheritedReduceFlashes
}

// reducingFlashes reports whether e's effective ReduceFlashes currently reports true.
func (e *Emitter3D) reducingFlashes() bool {
	fn := e.reduceFlashesFunc()
	return fn != nil && fn()
}

func (e *Emitter3D) triggerSubEmitters3D(mode SubEmitterMode3D, worldPos, worldVel math3d.Vec3, budget *subEmitterBudget) {
	if len(e.SubEmitters) == 0 || e.subDepth >= maxSubEmitterDepth3D {
		return
	}
	for i := range e.SubEmitters {
		rule := e.SubEmitters[i]
		if rule.Mode != mode {
			continue
		}
		e.triggerOneSubEmitter3D(i, rule, rule.amount(), worldPos, worldVel, budget)
	}
}

func (e *Emitter3D) triggerOneSubEmitter3D(idx int, rule SubEmitterRule3D, amount int, worldPos, worldVel math3d.Vec3, budget *subEmitterBudget) {
	if amount <= 0 || e.subDepth >= maxSubEmitterDepth3D {
		return
	}
	ch := e.ensureChildEmitter3D(idx, rule)
	ch.worldGravity = e.worldGravity
	amount = ch.prepareEmitSlots(amount, ch.constSubStride, budget)
	if amount <= 0 {
		return
	}
	ch.Position = worldPos
	ch.sorted = false
	inherit := rule.InheritVelocity
	if isBadFloat(inherit) {
		inherit = 0
	}
	iv := worldVel.Scale(inherit)
	ch.emitBatchWithParams(amount, iv, ch.Space == SpaceLocal, worldPos, budget, EmitParams3D{})
}

func nextAxisScale3D(rng *rand.Rand, lo, hi float32) float32 {
	if isBadFloat(lo) || lo < 0 {
		lo = 0
	}
	if isBadFloat(hi) || hi < 0 {
		hi = 0
	}
	if lo == 0 && hi == 0 {
		return 1
	}
	if hi <= lo {
		return lo
	}
	return randFloat32(rng, lo, hi)
}

func (e *Emitter3D) emitBatchWithParams(n int, inheritWorldVel math3d.Vec3, anchorLocal bool, anchorOrigin math3d.Vec3, budget *subEmitterBudget, params EmitParams3D) {
	e.initRNG()
	e.ensureCap(e.count + n)
	if params.Color != 0 && len(e.startColor) < cap(e.pos) {
		e.ensureStartColor(cap(e.pos))
	}

	constCount := 0
	hasSubs := len(e.SubEmitters) > 0 && e.subDepth < maxSubEmitterDepth3D
	if hasSubs {
		for i := range e.SubEmitters {
			if e.SubEmitters[i].Mode == SubEmitterConstant {
				constCount++
			}
		}
		if constCount > 0 {
			e.ensureConstSubAcc(constCount)
		}
	}

	side, dir, fwd := emitterBasis(e.Direction, e.Up)
	isLocal := e.Space == SpaceLocal
	rotM, hasRot := quatRotationMatrix(e.Rotation)
	var invRotM math3d.Mat3
	if isLocal && hasRot {
		invRotM = rotM.Transpose()
	}
	localInheritVel := inheritWorldVel
	if isLocal && hasRot && inheritWorldVel != (math3d.Vec3{}) {
		localInheritVel = invRotM.MulVec3(inheritWorldVel)
	}

	spread := e.Spread
	if !(spread > 0) || isBadFloat(spread) {
		spread = 0
	} else if spread > math.Pi {
		spread = math.Pi
	}
	oneMinusCosSpread := float64(1 - math.Cos(float64(spread)))

	hasSizeCurve := len(e.SizeCurve) > 0
	hasSizeCurveMax := len(e.SizeCurveMax) > 0
	sizeAt0 := float32(1)
	if hasSizeCurve {
		sizeAt0 = e.SizeCurve.At(0)
	}
	sizeMaxAt0 := float32(1)
	if hasSizeCurveMax {
		sizeMaxAt0 = e.SizeCurveMax.At(0)
	}
	hasAlphaCurve := len(e.AlphaCurve) > 0
	hasAlphaCurveMax := len(e.AlphaCurveMax) > 0
	alphaCurveAt0 := float32(1)
	if hasAlphaCurve {
		alphaCurveAt0 = e.AlphaCurve.At(0)
	}
	alphaCurveMaxAt0 := float32(1)
	if hasAlphaCurveMax {
		alphaCurveMaxAt0 = e.AlphaCurveMax.At(0)
	}
	baseColAt0 := e.baseColor()
	if len(e.ColorCurve) > 0 {
		baseColAt0 = e.ColorCurve.At(0)
	}
	reduceFlashes := e.reducingFlashes()

	hasRotCurve := len(e.RotationCurve) > 0
	hasRotCurveMax := len(e.RotationCurveMax) > 0
	rotAt0 := float32(0)
	if hasRotCurve {
		rotAt0 = e.RotationCurve.At(0)
	}
	rotMaxAt0 := float32(0)
	if hasRotCurveMax {
		rotMaxAt0 = e.RotationCurveMax.At(0)
	}

	sizeLo, sizeHi := e.SizeMin, e.SizeMax
	if sizeLo <= 0 && sizeHi <= 0 {
		sizeLo, sizeHi = 1, 1
	} else if sizeHi < sizeLo {
		sizeHi = sizeLo
	}

	hasPosOverride := params.HasPosition && params.Position.IsFinite()
	hasVelOverride := params.HasVelocity && params.Velocity.IsFinite()
	hasSizeOverride := params.Size > 0 && !isBadFloat(params.Size)
	hasLifeOverride := params.Lifetime > 0 && float32(params.Lifetime.Seconds()) > 0 && !isBadFloat(float32(params.Lifetime.Seconds()))
	hasColorOverride := params.Color != 0
	hasStartColor := len(e.StartColor) > 0
	pointColors := e.Shape.pointColors()
	pointUVs := e.Shape.pointUVs()
	hasSizeScale := e.hasSizeScale()
	hasMaxCurves := hasSizeCurveMax || hasAlphaCurveMax || hasRotCurveMax
	hasMultiMesh := e.hasMultiMeshPass()
	if hasMultiMesh && len(e.meshRoll) < cap(e.pos) {
		next := make([]float32, len(e.pos))
		copy(next, e.meshRoll[:min(e.count, len(e.meshRoll))])
		e.meshRoll = next
	}

	hasAngVel := e.hasAngularVelocity()
	hasFlipbook := e.Flipbook.Active()
	totalFrames := e.Flipbook.TotalFrames()
	hasTrail := e.Trail != nil
	var trailMaxPts int
	var trailMinDist float32
	if hasTrail {
		trailMaxPts = e.Trail.maxPoints()
		trailMinDist = e.Trail.MinDistance
		if isBadFloat(trailMinDist) || trailMinDist < 0 {
			trailMinDist = 0
		}
	}

	useShapeNormal := e.DirectionMode == DirectionModeShapeNormal
	spherize := e.Spherize
	if !(spherize > 0) || isBadFloat(spherize) {
		spherize = 0
	} else if spherize > 1 {
		spherize = 1
	}
	randDirAmt := e.RandomizeDirection
	if !(randDirAmt > 0) || isBadFloat(randDirAmt) {
		randDirAmt = 0
	} else if randDirAmt > 1 {
		randDirAmt = 1
	}

	spawnOrigin := e.Position
	if hasPosOverride {
		spawnOrigin = params.Position
	}

	emScale := e.effectiveScale()
	hasEmScale := emScale != (math3d.Vec3{X: 1, Y: 1, Z: 1})
	uniformScale := (float32(math.Abs(float64(emScale.X))) + float32(math.Abs(float64(emScale.Y))) + float32(math.Abs(float64(emScale.Z)))) / 3
	stretched := e.Billboard == BillboardStretched
	stretchFactor := e.effectiveStretchFactor()
	stretchMin, stretchMax := e.effectiveStretchClamps()
	trailHalfW := e.trailHalfWidth()
	if e.count == 0 {
		e.dynBounds = math3d.AABBEmpty()
		e.dynBoundsLocal = isLocal && !anchorLocal && len(e.anchorPos) == 0
		if len(e.fadingTrails) == 0 {
			e.trailBounds = math3d.AABBEmpty()
		}
	} else if isLocal && e.dynBoundsLocal && (anchorLocal || len(e.anchorPos) > 0) {
		// Transition from pure-local bounds to world bounds when an anchored particle is added.
		rot := e.Rotation
		if rot == (math3d.Quat{}) || rot.LenSq() < degenerateVec3LenSq {
			rot = math3d.QuatIdentity()
		}
		tr := math3d.Transform{Pos: e.Position, Rot: rot.Norm(), Scale: math3d.Vec3{X: 1, Y: 1, Z: 1}}
		e.dynBounds = e.dynBounds.Transform(tr.ToMat4())
		e.dynBoundsLocal = false
	}

	startIdx := e.count
	for range n {
		localOffset, shapeDir, radialDir, hasShapeDir, hasRadialDir, point := e.Shape.sampleWithPoint(e.rng, side, dir, fwd, useShapeNormal)
		if hasEmScale {
			localOffset.X *= emScale.X
			localOffset.Y *= emScale.Y
			localOffset.Z *= emScale.Z
		}

		var vel math3d.Vec3
		if !hasVelOverride {
			var velDir math3d.Vec3
			if spherize == 0 {
				if hasShapeDir {
					if spread > 0 {
						sSide, sDir, sFwd := emitterBasis(shapeDir, dir)
						velDir = sampleConeDirection(e.rng, sSide, sDir, sFwd, oneMinusCosSpread)
					} else {
						velDir = shapeDir
					}
				} else if spread > 0 {
					velDir = sampleConeDirection(e.rng, side, dir, fwd, oneMinusCosSpread)
				} else {
					velDir = dir
				}
			} else {
				baseDir := dir
				if hasShapeDir {
					baseDir = shapeDir
				}
				if hasRadialDir {
					if spherize >= 1 {
						baseDir = radialDir
					} else if u, ok := unitVec3(baseDir.Scale(1 - spherize).Add(radialDir.Scale(spherize))); ok {
						baseDir = u
					} else {
						baseDir = radialDir
					}
				}
				if spread > 0 {
					sSide, sDir, sFwd := emitterBasis(baseDir, dir)
					velDir = sampleConeDirection(e.rng, sSide, sDir, sFwd, oneMinusCosSpread)
				} else {
					velDir = baseDir
				}
			}
			if randDirAmt > 0 {
				randDir := sampleUnitSphereDirection(e.rng)
				if randDirAmt >= 1 {
					velDir = randDir
				} else if u, ok := unitVec3(velDir.Scale(1 - randDirAmt).Add(randDir.Scale(randDirAmt))); ok {
					velDir = u
				} else {
					velDir = randDir
				}
			}

			speed := randFloat32(e.rng, e.SpeedMin, e.SpeedMax)
			vel = velDir.Scale(speed)
		}

		var pos math3d.Vec3
		if isLocal {
			if hasPosOverride {
				pos = params.Position.Add(localOffset)
			} else {
				pos = localOffset
			}
			if hasVelOverride {
				vel = params.Velocity
			} else {
				vel = vel.Add(localInheritVel)
			}
		} else {
			if hasRot {
				localOffset = rotM.MulVec3(localOffset)
				if !hasVelOverride {
					vel = rotM.MulVec3(vel)
				}
			}
			pos = spawnOrigin.Add(localOffset)
			if hasVelOverride {
				vel = params.Velocity
			} else {
				vel = vel.Add(inheritWorldVel)
			}
		}

		var lifeSec float32
		if hasLifeOverride {
			lifeSec = float32(params.Lifetime.Seconds())
		} else {
			lifeSec = e.nextLifetimeSec()
		}
		var bSize float32
		if hasSizeOverride {
			bSize = params.Size
		} else {
			bSize = randFloat32(e.rng, sizeLo, sizeHi)
			if hasEmScale {
				bSize *= uniformScale
			}
		}
		iRot := randFloat32(e.rng, e.InitialRotationMin, e.InitialRotationMax)
		rSpd := randFloat32(e.rng, e.RotationSpeedMin, e.RotationSpeedMax)

		var av math3d.Vec3
		if hasAngVel {
			av = math3d.Vec3{
				X: randFloat32(e.rng, e.AngularVelocityMin.X, e.AngularVelocityMax.X),
				Y: randFloat32(e.rng, e.AngularVelocityMin.Y, e.AngularVelocityMax.Y),
				Z: randFloat32(e.rng, e.AngularVelocityMin.Z, e.AngularVelocityMax.Z),
			}
		}

		var fStart, fCur int32
		if hasFlipbook {
			if e.Flipbook.RandomStart && totalFrames > 1 {
				fStart = int32(e.rng.IntN(totalFrames))
			}
			fCur = int32(e.Flipbook.FrameIndex(0, 0, int(fStart)))
		}

		ss := math3d.Vec3{X: 1, Y: 1, Z: 1}
		if hasSizeScale {
			ss = math3d.Vec3{
				X: nextAxisScale3D(e.rng, e.SizeScaleMin.X, e.SizeScaleMax.X),
				Y: nextAxisScale3D(e.rng, e.SizeScaleMin.Y, e.SizeScaleMax.Y),
				Z: nextAxisScale3D(e.rng, e.SizeScaleMin.Z, e.SizeScaleMax.Z),
			}
		}

		var pStartCol core.Color
		pColMode := colorModeNone
		if hasColorOverride {
			pStartCol = params.Color
			pColMode = colorModeOverride
		} else if hasStartColor {
			pStartCol = e.StartColor.At(e.rng.Float32())
			pColMode = colorModeMultiply
		}
		// A point color multiplies like a StartColor sample (an Emit color override still replaces both).
		if pointColors != nil && point >= 0 && pColMode != colorModeOverride {
			if pColMode == colorModeMultiply {
				pStartCol = multiplyColorRGBA(pStartCol, pointColors[point])
			} else {
				pStartCol = pointColors[point]
				pColMode = colorModeMultiply
			}
		}

		var cf float32
		if hasMaxCurves {
			cf = e.rng.Float32()
		}
		var mr float32
		if hasMultiMesh {
			mr = e.rng.Float32()
		}

		szMult := sizeAt0
		if hasSizeCurveMax {
			szMult += (sizeMaxAt0 - szMult) * cf
		}
		al0 := alphaCurveAt0
		if hasAlphaCurveMax {
			al0 += (alphaCurveMaxAt0 - al0) * cf
		}
		c0 := baseColAt0
		if pColMode == colorModeOverride {
			c0 = pStartCol
		} else if pColMode == colorModeMultiply {
			c0 = multiplyColorRGBA(c0, pStartCol)
		}
		al0 = clamp01(al0 * float32(c0&0xff) / 255)
		if reduceFlashes {
			c0 = flashcolor.DesaturateRed(c0)
			al0 = min(al0, ReducedFlashAlpha)
		}
		r0 := rotAt0
		if hasRotCurveMax {
			r0 += (rotMaxAt0 - r0) * cf
		}

		q := math3d.QuatIdentity()
		if e.AlignToVelocity {
			if vDir, ok := unitVec3(vel); ok {
				q = quatFromToUp(vDir)
				if iRot+r0 != 0 {
					q = math3d.QuatFromAxisAngle(vDir, iRot+r0).Mul(q).Norm()
				}
			}
		} else if iRot+r0 != 0 {
			q = math3d.QuatFromAxisAngle(math3d.Vec3Up(), iRot+r0)
		}

		idx := e.count
		e.count++
		if budget != nil {
			budget.total++
		}
		e.pos[idx] = pos
		e.vel[idx] = vel
		e.age[idx] = 0
		e.life[idx] = lifeSec
		e.invLife[idx] = 1 / lifeSec
		e.baseSize[idx] = bSize
		e.initRot[idx] = iRot
		e.rotSpeed[idx] = rSpd
		e.size[idx] = bSize * szMult
		e.rot[idx] = iRot + r0
		e.alpha[idx] = al0
		e.color[idx] = c0
		e.orient[idx] = q
		e.angVel[idx] = av
		e.frameStart[idx] = fStart
		e.frameIdx[idx] = fCur
		if len(e.inContact) > idx {
			e.inContact[idx] = false
		}
		if len(e.stuck) > idx {
			e.stuck[idx] = false
		}
		if len(e.spawnSeq) > idx {
			e.nextSeq++
			e.spawnSeq[idx] = e.nextSeq
		}
		if len(e.sizeScale) > idx {
			e.sizeScale[idx] = ss
		}
		if len(e.startColor) > idx {
			e.startColor[idx] = pStartCol
			e.colorMode[idx] = pColMode
		}
		if len(e.pointUV) > idx {
			var uv [2]float32
			if pointUVs != nil && point >= 0 {
				uv = pointUVs[point]
			}
			e.pointUV[idx] = uv
		}
		if len(e.curveFactor) > idx {
			e.curveFactor[idx] = cf
		}
		if len(e.meshRoll) > idx {
			e.meshRoll[idx] = mr
		}

		if len(e.anchorPos) > idx {
			e.anchorPos[idx] = anchorOrigin
			e.hasAnchor[idx] = anchorLocal
		}
		if e.constSubStride > 0 {
			base := idx * e.constSubStride
			for k := range e.constSubStride {
				e.subAcc[base+k] = 0
			}
		}
		if hasTrail {
			tr := e.acquireTrail3D(trailMaxPts)
			tr.addPoint(e.particleWorldPosAt(idx, rotM, hasRot), trailMaxPts, trailMinDist)
			e.particleTrails[idx] = tr
			e.trailBounds = expandTrailAABB(e.trailBounds, tr.bounds, trailHalfW)
		}
		bp := pos
		if isLocal && !e.dynBoundsLocal {
			bp = e.particleWorldPosAt(idx, rotM, hasRot)
		}
		e.dynBounds = expandAABB(e.dynBounds, bp, particleBoundRadius(e.size[idx], vel, hasSizeScale, ss, stretched, stretchFactor, stretchMin, stretchMax))
	}

	if hasSubs {
		hasStartRule := false
		for i := range e.SubEmitters {
			if e.SubEmitters[i].Mode == SubEmitterAtStart {
				hasStartRule = true
				break
			}
		}
		if hasStartRule {
			for idx := startIdx; idx < startIdx+n; idx++ {
				wp := e.particleWorldPosAt(idx, rotM, hasRot)
				wv := e.particleWorldVelAt(idx, rotM, hasRot)
				e.triggerSubEmitters3D(SubEmitterAtStart, wp, wv, budget)
			}
		}
	}
}

func (e *Emitter3D) nextLifetimeSec() float32 {
	lo, hi := e.LifetimeMin, e.LifetimeMax
	if lo <= 0 && hi <= 0 {
		return 1
	}
	if hi <= lo {
		if lo <= 0 {
			return 1
		}
		return float32(lo.Seconds())
	}
	if lo < 1 {
		lo = 1
	}
	d := lo + time.Duration(e.rng.Int64N(int64(hi-lo)+1))
	return float32(d.Seconds())
}

func (s Shape3D) hasTransform() bool {
	return s.Scale != (math3d.Vec3{}) || s.Rotation != (math3d.Quat{}) || s.Offset != (math3d.Vec3{})
}

// transformNormal3D transforms a 3D surface normal (covector) by S^{-T} while handling
// zero scale components via cofactor limits and preserving outward sign on reflections.
func transformNormal3D(n math3d.Vec3, sx, sy, sz float32) (math3d.Vec3, bool) {
	if !n.IsFinite() || isBadFloat(sx) || isBadFloat(sy) || isBadFloat(sz) {
		return math3d.Vec3{}, false
	}
	zx, zy, zz := sx == 0, sy == 0, sz == 0
	zeros := 0
	if zx {
		zeros++
	}
	if zy {
		zeros++
	}
	if zz {
		zeros++
	}
	var nx, ny, nz float64
	switch zeros {
	case 0:
		nx = float64(n.X) / float64(sx)
		ny = float64(n.Y) / float64(sy)
		nz = float64(n.Z) / float64(sz)
	case 1:
		switch {
		case zx:
			nx = float64(n.X)
		case zy:
			ny = float64(n.Y)
		default:
			nz = float64(n.Z)
		}
	default:
		return math3d.Vec3{}, false
	}
	lSq := nx*nx + ny*ny + nz*nz
	if !(lSq > 1e-24) || math.IsInf(lSq, 0) || math.IsNaN(lSq) {
		return math3d.Vec3{}, false
	}
	inv := 1 / math.Sqrt(lSq)
	return math3d.Vec3{X: float32(nx * inv), Y: float32(ny * inv), Z: float32(nz * inv)}, true
}

func (s Shape3D) applyTransform(offset, outDir, radialDir math3d.Vec3, hasDir, hasRadial, outDirIsNormal bool) (math3d.Vec3, math3d.Vec3, math3d.Vec3, bool, bool) {
	if !s.hasTransform() {
		return offset, outDir, radialDir, hasDir, hasRadial
	}
	if s.Scale != (math3d.Vec3{}) && s.Scale.IsFinite() {
		sx, sy, sz := s.Scale.X, s.Scale.Y, s.Scale.Z
		offset = math3d.Vec3{X: offset.X * sx, Y: offset.Y * sy, Z: offset.Z * sz}
		if hasDir {
			if outDirIsNormal {
				outDir, hasDir = transformNormal3D(outDir, sx, sy, sz)
			} else {
				outDir, hasDir = unitVec3(math3d.Vec3{X: outDir.X * sx, Y: outDir.Y * sy, Z: outDir.Z * sz})
			}
		}
		if hasRadial {
			radialDir, hasRadial = unitVec3(math3d.Vec3{X: radialDir.X * sx, Y: radialDir.Y * sy, Z: radialDir.Z * sz})
		}
	}
	if rm, ok := quatRotationMatrix(s.Rotation); ok {
		offset = rm.MulVec3(offset)
		if hasDir {
			outDir = rm.MulVec3(outDir)
		}
		if hasRadial {
			radialDir = rm.MulVec3(radialDir)
		}
	}
	if s.Offset.IsFinite() {
		offset = offset.Add(s.Offset)
	}
	return offset, outDir, radialDir, hasDir, hasRadial
}

func (s Shape3D) samplePhi(rng *rand.Rand) float64 {
	if s.arc > 0 && !isBadFloat(s.arc) {
		a := float64(s.arc)
		if a < 2*math.Pi {
			return rng.Float64() * a
		}
	}
	return rng.Float64() * 2 * math.Pi
}

func (s Shape3D) spherePhi(w float64) float64 {
	if s.arc > 0 && !isBadFloat(s.arc) {
		a := float64(s.arc)
		if a < 2*math.Pi {
			return a * w
		}
	}
	return 2 * math.Pi * w
}

func (s Shape3D) sampleSphereRadius(rng *rand.Rand) float64 {
	rMax := float64(s.radius)
	if s.EmitFrom == EmitFromShell {
		return rMax
	}
	if s.hasThickness && !isBadFloat(s.thickness) {
		f := float64(clamp01(s.thickness))
		if f <= 0 {
			return rMax
		}
		u := rng.Float64()
		if f >= 1 {
			return rMax * math.Cbrt(u)
		}
		rMin := (1 - f) * rMax
		rMin3 := rMin * rMin * rMin
		rMax3 := rMax * rMax * rMax
		return math.Cbrt(rMin3 + u*(rMax3-rMin3))
	}
	return rMax * math.Cbrt(rng.Float64())
}

func boxNearestFaceNormal(lx, ly, lz, hx, hy, hz float32) (nx, ny, nz float32, ok bool) {
	best := float32(-1)
	axis := -1
	if hx > 0 {
		r := float32(math.Abs(float64(lx))) / hx
		if r > best {
			best = r
			axis = 0
		}
	}
	if hy > 0 {
		r := float32(math.Abs(float64(ly))) / hy
		if r > best {
			best = r
			axis = 1
		}
	}
	if hz > 0 {
		r := float32(math.Abs(float64(lz))) / hz
		if r > best {
			best = r
			axis = 2
		}
	}
	switch axis {
	case 0:
		if lx < 0 {
			return -1, 0, 0, true
		}
		return 1, 0, 0, true
	case 1:
		if ly < 0 {
			return 0, -1, 0, true
		}
		return 0, 1, 0, true
	case 2:
		if lz < 0 {
			return 0, 0, -1, true
		}
		return 0, 0, 1, true
	default:
		return 0, 0, 0, false
	}
}

func sampleUnitSphereDirection(rng *rand.Rand) math3d.Vec3 {
	cosTheta := 2*rng.Float64() - 1
	sinTheta := math.Sqrt(max(0, 1-cosTheta*cosTheta))
	sinPhi, cosPhi := math.Sincos(2 * math.Pi * rng.Float64())
	return math3d.Vec3{
		X: float32(sinTheta * cosPhi),
		Y: float32(cosTheta),
		Z: float32(sinTheta * sinPhi),
	}
}

func (s Shape3D) sample(rng *rand.Rand, side, dir, fwd math3d.Vec3, useShapeNormal bool) (offset, outDir, radialDir math3d.Vec3, hasDir, hasRadial bool) {
	switch s.kind {
	case Shape3DSphere:
		if !isPositiveFinite(s.radius) {
			return s.applyTransform(math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{}, false, false, false)
		}
		r := s.sampleSphereRadius(rng)
		v := rng.Float64()
		w := rng.Float64()
		cosTheta := 2*v - 1
		sinTheta := math.Sqrt(max(0, 1-cosTheta*cosTheta))
		sinPhi, cosPhi := math.Sincos(s.spherePhi(w))
		lx := float32(r * sinTheta * cosPhi)
		ly := float32(r * cosTheta)
		lz := float32(r * sinTheta * sinPhi)
		pos := combineBasis(side, dir, fwd, lx, ly, lz)
		radial := combineBasis(side, dir, fwd, float32(sinTheta*cosPhi), float32(cosTheta), float32(sinTheta*sinPhi))
		if useShapeNormal {
			outDir = radial
			hasDir = true
		}
		return s.applyTransform(pos, outDir, radial, hasDir, true, true)

	case Shape3DHemisphere:
		if !isPositiveFinite(s.radius) {
			return s.applyTransform(math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{}, false, false, false)
		}
		r := s.sampleSphereRadius(rng)
		v := rng.Float64()
		w := rng.Float64()
		cosTheta := v // [0, 1] -> upper hemisphere along dir
		sinTheta := math.Sqrt(max(0, 1-cosTheta*cosTheta))
		sinPhi, cosPhi := math.Sincos(s.spherePhi(w))
		lx := float32(r * sinTheta * cosPhi)
		ly := float32(r * cosTheta)
		lz := float32(r * sinTheta * sinPhi)
		pos := combineBasis(side, dir, fwd, lx, ly, lz)
		radial := combineBasis(side, dir, fwd, float32(sinTheta*cosPhi), float32(cosTheta), float32(sinTheta*sinPhi))
		if useShapeNormal {
			outDir = radial
			hasDir = true
		}
		return s.applyTransform(pos, outDir, radial, hasDir, true, true)

	case Shape3DBox:
		var bw, bh, bd float32
		if isPositiveFinite(s.width) {
			bw = s.width
		}
		if isPositiveFinite(s.height) {
			bh = s.height
		}
		if isPositiveFinite(s.depth) {
			bd = s.depth
		}
		hx, hy, hz := bw*0.5, bh*0.5, bd*0.5
		switch s.EmitFrom {
		case EmitFromSurface:
			aX := float64(bh) * float64(bd)
			aY := float64(bw) * float64(bd)
			aZ := float64(bw) * float64(bh)
			total := aX + aY + aZ
			var lx, ly, lz, nx, ny, nz float32
			hasNormal := false
			if total > 0 {
				u := rng.Float64() * total
				sgn := float32(1)
				if rng.IntN(2) == 0 {
					sgn = -1
				}
				switch {
				case aX > 0 && u < aX:
					lx = sgn * hx
					ly = (rng.Float32() - 0.5) * bh
					lz = (rng.Float32() - 0.5) * bd
					nx, hasNormal = sgn, true
				case aY > 0 && u < aX+aY:
					lx = (rng.Float32() - 0.5) * bw
					ly = sgn * hy
					lz = (rng.Float32() - 0.5) * bd
					ny, hasNormal = sgn, true
				default:
					lx = (rng.Float32() - 0.5) * bw
					ly = (rng.Float32() - 0.5) * bh
					lz = sgn * hz
					nz, hasNormal = sgn, true
				}
			} else {
				if bw > 0 {
					lx = (rng.Float32() - 0.5) * bw
				}
				if bh > 0 {
					ly = (rng.Float32() - 0.5) * bh
				}
				if bd > 0 {
					lz = (rng.Float32() - 0.5) * bd
				}
				nx, ny, nz, hasNormal = boxNearestFaceNormal(lx, ly, lz, hx, hy, hz)
			}
			pos := combineBasis(side, dir, fwd, lx, ly, lz)
			radial, okR := unitVec3(pos)
			if useShapeNormal && hasNormal {
				outDir = combineBasis(side, dir, fwd, nx, ny, nz)
				hasDir = true
			}
			return s.applyTransform(pos, outDir, radial, hasDir, okR, true)

		case EmitFromEdges:
			total := float64(bw) + float64(bh) + float64(bd)
			var lx, ly, lz, nx, ny, nz float32
			if total > 0 {
				u := rng.Float64() * total
				bits := rng.IntN(4)
				s1 := float32(1)
				if bits&1 == 0 {
					s1 = -1
				}
				s2 := float32(1)
				if bits&2 == 0 {
					s2 = -1
				}
				switch {
				case bw > 0 && u < float64(bw):
					lx = (rng.Float32() - 0.5) * bw
					ly = s1 * hy
					lz = s2 * hz
					if bh > 0 {
						ny = s1
					}
					if bd > 0 {
						nz = s2
					}
				case bh > 0 && u < float64(bw)+float64(bh):
					lx = s1 * hx
					ly = (rng.Float32() - 0.5) * bh
					lz = s2 * hz
					if bw > 0 {
						nx = s1
					}
					if bd > 0 {
						nz = s2
					}
				default:
					lx = s1 * hx
					ly = s2 * hy
					lz = (rng.Float32() - 0.5) * bd
					if bw > 0 {
						nx = s1
					}
					if bh > 0 {
						ny = s2
					}
				}
			}
			pos := combineBasis(side, dir, fwd, lx, ly, lz)
			radial, okR := unitVec3(pos)
			outIsNormal := false
			if useShapeNormal {
				if nVec, ok := unitVec3(combineBasis(side, dir, fwd, nx, ny, nz)); ok {
					outDir = nVec
					hasDir = true
					outIsNormal = true
				} else if okR {
					outDir = radial
					hasDir = true
				}
			}
			return s.applyTransform(pos, outDir, radial, hasDir, okR, outIsNormal)

		default:
			var lx, ly, lz float32
			if bw > 0 {
				lx = (rng.Float32() - 0.5) * bw
			}
			if bh > 0 {
				ly = (rng.Float32() - 0.5) * bh
			}
			if bd > 0 {
				lz = (rng.Float32() - 0.5) * bd
			}
			pos := combineBasis(side, dir, fwd, lx, ly, lz)
			radial, okR := unitVec3(pos)
			if useShapeNormal {
				if nx, ny, nz, ok := boxNearestFaceNormal(lx, ly, lz, hx, hy, hz); ok {
					outDir = combineBasis(side, dir, fwd, nx, ny, nz)
					hasDir = true
				}
			}
			return s.applyTransform(pos, outDir, radial, hasDir, okR, true)
		}

	case Shape3DCone:
		halfAngle := float64(0)
		if isPositiveFinite(s.angle) {
			halfAngle = min(float64(s.angle), math.Pi*0.5)
		}
		r0 := float64(0)
		if isPositiveFinite(s.radius) {
			r0 = float64(s.radius)
		}
		L := float64(0)
		if isPositiveFinite(s.coneLength) {
			L = float64(s.coneLength)
		}
		phi := s.samplePhi(rng)
		sinPhi, cosPhi := math.Sincos(phi)

		if s.EmitFrom == EmitFromSurface {
			var dist, h float64
			if L > 0 {
				tanA := math.Tan(min(halfAngle, math.Pi*0.5-1e-4))
				if tanA <= 1e-6 {
					h = L * rng.Float64()
					dist = r0
				} else {
					r1 := r0 + L*tanA
					dist = math.Sqrt(r0*r0 + rng.Float64()*(r1*r1-r0*r0))
					h = clampFloat64((dist-r0)/tanA, 0, L)
				}
			} else {
				dist = r0
			}
			pos := combineBasis(side, dir, fwd, float32(dist*cosPhi), float32(h), float32(dist*sinPhi))
			sinA, cosA := math.Sincos(halfAngle)
			coneDir := combineBasis(side, dir, fwd, float32(sinA*cosPhi), float32(cosA), float32(sinA*sinPhi))
			radial, okR := unitVec3(pos)
			if !okR {
				radial, okR = coneDir, true
			}
			if useShapeNormal {
				wallNormal := combineBasis(side, dir, fwd, float32(cosA*cosPhi), float32(-sinA), float32(cosA*sinPhi))
				return s.applyTransform(pos, wallNormal, radial, true, okR, true)
			}
			return s.applyTransform(pos, coneDir, radial, true, okR, false)
		}

		if s.EmitFrom == EmitFromVolume {
			var rAtH, h float64
			if L > 0 {
				tanA := math.Tan(min(halfAngle, math.Pi*0.5-1e-4))
				if tanA <= 1e-6 {
					h = L * rng.Float64()
					rAtH = r0
				} else {
					r1 := r0 + L*tanA
					r03 := r0 * r0 * r0
					r13 := r1 * r1 * r1
					rAtH = math.Cbrt(r03 + rng.Float64()*(r13-r03))
					h = clampFloat64((rAtH-r0)/tanA, 0, L)
				}
			} else {
				rAtH = r0
			}
			radialFrac := math.Sqrt(rng.Float64())
			dist := rAtH * radialFrac
			pos := combineBasis(side, dir, fwd, float32(dist*cosPhi), float32(h), float32(dist*sinPhi))
			tilt := halfAngle * radialFrac
			sinT, cosT := math.Sincos(tilt)
			coneDir := combineBasis(side, dir, fwd, float32(sinT*cosPhi), float32(cosT), float32(sinT*sinPhi))
			radial, okR := unitVec3(pos)
			if !okR {
				radial, okR = coneDir, true
			}
			if useShapeNormal {
				sinA, cosA := math.Sincos(halfAngle)
				wallNormal := combineBasis(side, dir, fwd, float32(cosA*cosPhi), float32(-sinA), float32(cosA*sinPhi))
				return s.applyTransform(pos, wallNormal, radial, true, okR, true)
			}
			return s.applyTransform(pos, coneDir, radial, true, okR, false)
		}

		var radialFrac float64
		if r0 > 0 {
			radialFrac = math.Sqrt(rng.Float64())
			dist := r0 * radialFrac
			pos := combineBasis(side, dir, fwd, float32(dist*cosPhi), 0, float32(dist*sinPhi))
			tilt := halfAngle * radialFrac
			sinT, cosT := math.Sincos(tilt)
			coneDir := combineBasis(side, dir, fwd, float32(sinT*cosPhi), float32(cosT), float32(sinT*sinPhi))
			radial, okR := unitVec3(pos)
			if !okR {
				radial, okR = coneDir, true
			}
			if useShapeNormal {
				// Outward surface normal of the cone's base disk is -dir (opposite the frustum interior).
				return s.applyTransform(pos, dir.Scale(-1), radial, true, okR, true)
			}
			return s.applyTransform(pos, coneDir, radial, true, okR, false)
		}
		if halfAngle > 0 {
			oneMinusCos := 1 - math.Cos(halfAngle)
			cosT := 1 - rng.Float64()*oneMinusCos
			sinT := math.Sqrt(max(0, 1-cosT*cosT))
			coneDir := combineBasis(side, dir, fwd, float32(sinT*cosPhi), float32(cosT), float32(sinT*sinPhi))
			return s.applyTransform(math3d.Vec3{}, coneDir, coneDir, true, true, false)
		}
		return s.applyTransform(math3d.Vec3{}, dir, dir, true, true, false)

	case Shape3DRing:
		if !isPositiveFinite(s.radius) {
			return s.applyTransform(math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{}, false, false, false)
		}
		phi := s.samplePhi(rng)
		sinPhi, cosPhi := math.Sincos(phi)
		r := float64(s.radius)
		if inner := float64(s.innerRadius); s.hasInnerRadius && inner < r {
			// Uniform over the annulus area: the squared radius is uniform between inner² and radius².
			inner = max(inner, 0)
			r = math.Sqrt(inner*inner + rng.Float64()*(r*r-inner*inner))
		}
		pos := combineBasis(side, dir, fwd, float32(r*cosPhi), 0, float32(r*sinPhi))
		radial := combineBasis(side, dir, fwd, float32(cosPhi), 0, float32(sinPhi))
		if useShapeNormal {
			outDir = radial
			hasDir = true
		}
		return s.applyTransform(pos, outDir, radial, hasDir, true, false)

	case Shape3DPoints:
		if s.points == nil || len(s.points.points) == 0 {
			return s.applyTransform(math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{}, false, false, false)
		}
		return s.samplePointAt(rng.IntN(len(s.points.points)), useShapeNormal)

	case Shape3DMesh:
		if s.mesh == nil || s.mesh.surface == nil {
			return s.applyTransform(math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{}, false, false, false)
		}
		pt, n, ok := s.mesh.surface.sample(rng)
		radial, okR := unitVec3(pt)
		return s.applyTransform(pt, n, radial, ok, okR, true)

	default:
		return s.applyTransform(math3d.Vec3{}, math3d.Vec3{}, math3d.Vec3{}, false, false, false)
	}
}

// sampleWithPoint draws like sample and also reports the index of the chosen point for a non-empty points shape, or -1 for any other shape; it consumes the same random numbers as sample.
func (s Shape3D) sampleWithPoint(rng *rand.Rand, side, dir, fwd math3d.Vec3, useShapeNormal bool) (offset, outDir, radialDir math3d.Vec3, hasDir, hasRadial bool, point int) {
	if s.kind == Shape3DPoints && s.points != nil && len(s.points.points) > 0 {
		point = rng.IntN(len(s.points.points))
		offset, outDir, radialDir, hasDir, hasRadial = s.samplePointAt(point, useShapeNormal)
		return offset, outDir, radialDir, hasDir, hasRadial, point
	}
	offset, outDir, radialDir, hasDir, hasRadial = s.sample(rng, side, dir, fwd, useShapeNormal)
	return offset, outDir, radialDir, hasDir, hasRadial, -1
}

// samplePointAt returns the spawn offset and directions for point idx of a non-empty points shape.
func (s Shape3D) samplePointAt(idx int, useShapeNormal bool) (offset, outDir, radialDir math3d.Vec3, hasDir, hasRadial bool) {
	pt := s.points.points[idx]
	radial, okR := unitVec3(pt)
	if idx < len(s.points.normals) {
		if n, ok := unitVec3(s.points.normals[idx]); ok {
			return s.applyTransform(pt, n, radial, true, okR, true)
		}
	}
	if useShapeNormal && okR {
		return s.applyTransform(pt, radial, radial, true, true, false)
	}
	return s.applyTransform(pt, math3d.Vec3{}, radial, false, okR, false)
}

func clampFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func quatFromToUp(dir math3d.Vec3) math3d.Quat {
	up := math3d.Vec3Up()
	dot := up.Dot(dir)
	if dot > 0.99999 {
		return math3d.QuatIdentity()
	}
	if dot < -0.99999 {
		return math3d.QuatFromAxisAngle(math3d.Vec3Right(), math.Pi)
	}
	axis := up.Cross(dir)
	return math3d.Quat{X: axis.X, Y: axis.Y, Z: axis.Z, W: 1 + dot}.Norm()
}

func combineBasis(side, dir, fwd math3d.Vec3, lx, ly, lz float32) math3d.Vec3 {
	return math3d.Vec3{
		X: side.X*lx + dir.X*ly + fwd.X*lz,
		Y: side.Y*lx + dir.Y*ly + fwd.Y*lz,
		Z: side.Z*lx + dir.Z*ly + fwd.Z*lz,
	}
}

func sampleConeDirection(rng *rand.Rand, side, dir, fwd math3d.Vec3, oneMinusCos float64) math3d.Vec3 {
	cosTheta := 1 - rng.Float64()*oneMinusCos
	sinTheta := math.Sqrt(max(0, 1-cosTheta*cosTheta))
	sinPhi, cosPhi := math.Sincos(rng.Float64() * 2 * math.Pi)
	return combineBasis(side, dir, fwd, float32(sinTheta*cosPhi), float32(cosTheta), float32(sinTheta*sinPhi))
}

func randFloat32(rng *rand.Rand, lo, hi float32) float32 {
	if hi <= lo {
		return lo
	}
	return lo + rng.Float32()*(hi-lo)
}

func unitVec3(v math3d.Vec3) (math3d.Vec3, bool) {
	l := v.LenSq()
	if !(l > degenerateVec3LenSq) || math.IsInf(float64(l), 0) {
		return math3d.Vec3{}, false
	}
	inv := 1 / float32(math.Sqrt(float64(l)))
	return math3d.Vec3{X: v.X * inv, Y: v.Y * inv, Z: v.Z * inv}, true
}

// emitterBasis constructs a right-handed orthonormal frame (side, dir, fwd) with dir along the emitter's Direction (default +Y).
func emitterBasis(direction, up math3d.Vec3) (side, dir, fwd math3d.Vec3) {
	var ok bool
	dir, ok = unitVec3(direction)
	if !ok {
		dir = math3d.Vec3Up()
	}
	if ref, ok := unitVec3(up); ok {
		if s, ok := unitVec3(dir.Cross(ref)); ok {
			return s, dir, s.Cross(dir)
		}
	}
	ref := math3d.Vec3UnitZ()
	if math.Abs(float64(dir.Z)) > 0.9 {
		ref = math3d.Vec3UnitX()
	}
	side, _ = unitVec3(dir.Cross(ref))
	fwd = side.Cross(dir)
	return side, dir, fwd
}

// prepareFieldBlend fills e.fieldBlend with each attractor's tight vector-field blend over dtSec and reports whether any is positive.
func (e *Emitter3D) prepareFieldBlend(dtSec float32) bool {
	e.fieldBlend = e.fieldBlend[:0]
	tight := false
	for ai := range e.Attractors {
		b := e.Attractors[ai].tightBlend(dtSec)
		if b > 0 {
			tight = true
		}
		e.fieldBlend = append(e.fieldBlend, b)
	}
	if !tight {
		e.fieldBlend = e.fieldBlend[:0]
	}
	return tight
}

// applyFieldTightness blends velocity v of the particle at world position wp toward the field velocity of every tight vector-field attractor that contains it, in attractor order. toLocal rotates the world-space field velocity into a SpaceLocal emitter's frame with invLocalMat.
func (e *Emitter3D) applyFieldTightness(v, wp math3d.Vec3, invLocalMat math3d.Mat3, toLocal bool) math3d.Vec3 {
	for ai, blend := range e.fieldBlend {
		if blend == 0 {
			continue
		}
		target, weight, ok := e.Attractors[ai].fieldVelocity(wp)
		if !ok || weight <= 0 {
			continue
		}
		if toLocal {
			target = invLocalMat.MulVec3(target)
		}
		if k := blend * weight; k >= 1 {
			v = target
		} else {
			v = v.Add(target.Sub(v).Scale(k))
		}
	}
	return v
}

func quatRotationMatrix(q math3d.Quat) (math3d.Mat3, bool) {
	lSq := q.X*q.X + q.Y*q.Y + q.Z*q.Z + q.W*q.W
	if !(lSq > degenerateVec3LenSq) || math.IsInf(float64(lSq), 0) {
		return math3d.Mat3{}, false
	}
	// Identity quaternion fast path.
	if q.X == 0 && q.Y == 0 && q.Z == 0 {
		return math3d.Mat3{}, false
	}
	return q.Norm().ToMat3(), true
}

func orthonormalCameraAxes(camRight, camUp math3d.Vec3) (right, up, back math3d.Vec3) {
	r, okR := unitVec3(camRight)
	u, okU := unitVec3(camUp)
	if !okR && !okU {
		return math3d.Vec3Right(), math3d.Vec3Up(), math3d.Vec3UnitZ()
	}
	if !okR {
		ref := math3d.Vec3UnitZ()
		if math.Abs(float64(u.Z)) > 0.9 {
			ref = math3d.Vec3UnitX()
		}
		r, _ = unitVec3(u.Cross(ref))
		return r, u, r.Cross(u)
	}
	if !okU {
		ref := math3d.Vec3UnitZ()
		if math.Abs(float64(r.Z)) > 0.9 {
			ref = math3d.Vec3UnitY()
		}
		u, _ = unitVec3(ref.Cross(r))
		return r, u, r.Cross(u)
	}
	b, okB := unitVec3(r.Cross(u))
	if !okB {
		ref := math3d.Vec3UnitZ()
		if math.Abs(float64(r.Z)) > 0.9 {
			ref = math3d.Vec3UnitY()
		}
		b, _ = unitVec3(r.Cross(ref))
	}
	u = b.Cross(r)
	return r, u, b
}

func cylindricalAxes(axis, camRight, camBack math3d.Vec3) (right, up math3d.Vec3) {
	u, ok := unitVec3(axis)
	if !ok {
		u = math3d.Vec3Up()
	}
	if n, ok := unitVec3(camBack.Sub(u.Scale(camBack.Dot(u)))); ok {
		return u.Cross(n), u
	}
	if r, ok := unitVec3(camRight.Sub(u.Scale(camRight.Dot(u)))); ok {
		return r, u
	}
	ref := math3d.Vec3UnitX()
	if math.Abs(float64(u.X)) > 0.9 {
		ref = math3d.Vec3UnitZ()
	}
	r, _ := unitVec3(ref.Sub(u.Scale(ref.Dot(u))))
	return r, u
}

// float32SortKeyDesc maps float32 f to a uint32 such that larger f values yield smaller uint32 keys (descending / back-to-front order). NaNs sort last.
func float32SortKeyDesc(f float32) uint32 {
	if f != f {
		return ^uint32(0)
	}
	u := math.Float32bits(f)
	if u>>31 != 0 {
		u = ^u
	} else {
		u ^= 0x80000000
	}
	return ^u
}

// radixSortKeys performs a stable 4-pass 8-bit LSB radix sort on keys, permuting order in lockstep.
func radixSortKeys(keys []uint32, order []int32, tmpK []uint32, tmpO []int32) {
	n := len(keys)
	srcK, dstK := keys, tmpK
	srcO, dstO := order, tmpO

	for shift := uint(0); shift < 32; shift += 8 {
		var counts [256]uint32
		for i := range n {
			counts[(srcK[i]>>shift)&0xff]++
		}
		// Skip pass if all keys share the same byte.
		var sum uint32
		singleBucket := false
		for b := range 256 {
			c := counts[b]
			if int(c) == n {
				singleBucket = true
				break
			}
			counts[b] = sum
			sum += c
		}
		if singleBucket {
			continue
		}
		for i := range n {
			k := srcK[i]
			bucket := (k >> shift) & 0xff
			pos := counts[bucket]
			counts[bucket] = pos + 1
			dstK[pos] = k
			dstO[pos] = srcO[i]
		}
		srcK, dstK = dstK, srcK
		srcO, dstO = dstO, srcO
	}

	if &srcO[0] != &order[0] {
		copy(order, srcO)
		copy(keys, srcK)
	}
}
