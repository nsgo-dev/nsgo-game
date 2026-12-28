package physics3d

import (
	"math"
	"runtime"

	"github.com/nsgo-dev/nsgo-game/internal/workpool"
)

type manifoldSpan3D struct {
	start, end int
	blockIdx   int32
}

// manifoldBlockEntry caches the pose-dependent Delassus mass matrix A and its
// full-active Cholesky factor L for a multi-point contact manifold across all
// velocity solver iterations of one substep (body poses and contact levers do
// not change during velocity iterations).
type manifoldBlockEntry struct {
	invA, invB     float32
	invIA, invIB   float32
	locksA, locksB AllowedDOFs
	invTA          SymMat3
	invTB          SymMat3
	a              [maxManifoldPoints][maxManifoldPoints]float64
	fullL          [maxManifoldPoints][maxManifoldPoints]float64
	m              int
	hasTA, hasTB   bool
	trivial        bool
	hasFullL       bool
	valid          bool
}

type islandSpan3D struct {
	spanStart, spanEnd   int
	jointStart, jointEnd int
}

// parallelSolverScratch3D holds reusable buffers for partitioning active 3D
// contacts and joints into independent islands and solving them concurrently
// with bit-identical results to single-worker execution.
type parallelSolverScratch3D struct {
	spans        []manifoldSpan3D
	blocks       []manifoldBlockEntry
	spanRoots    []int
	jointRoots   []int
	rootToIsland []int
	spanCounts   []int
	jointCounts  []int
	spanPool     []manifoldSpan3D
	jointPool    []int
	islands      []islandSpan3D
	workerRanges []islandRange3D
	dispatch     worldWorkerDispatch3D
	velocityPass bool
	contacts     []solverContact
	iters        int
	dtSec        float32
}

type islandRange3D struct {
	lo, hi int
}

type worldWorkerDispatch3D struct {
	w *World
}

func (d *worldWorkerDispatch3D) RunTask(wid int) {
	ps := &d.w.parallel
	r := ps.workerRanges[wid]
	if ps.velocityPass {
		d.w.runVelocityIslandRange(r.lo, r.hi)
	} else {
		d.w.runPositionIslandRange(r.lo, r.hi)
	}
}

func (w *World) prepareManifoldBlocks(contacts []solverContact) []manifoldSpan3D {
	ps := &w.parallel
	spans := ps.spans[:0]
	blocks := ps.blocks[:0]
	for start := 0; start < len(contacts); {
		end := manifoldGroupEnd(contacts, start)
		count := end - start
		blockIdx := int32(-1)
		if count >= 2 && count <= maxManifoldPoints {
			blockIdx = int32(len(blocks))
			blocks = append(blocks, buildManifoldBlockEntry(contacts[start:end]))
		}
		spans = append(spans, manifoldSpan3D{start: start, end: end, blockIdx: blockIdx})
		start = end
	}
	ps.spans = spans
	ps.blocks = blocks
	return spans
}

func buildManifoldBlockEntry(group []solverContact) manifoldBlockEntry {
	m := len(group)
	first := &group[0]
	invA := activeInvMass(first.a)
	invIA := activeInvInertia(first.a)
	locksA := first.a.AllowedDOFs & LockLinearAll
	invTA, hasTA := activeWorldInvInertia(first.a)
	invTAMat := invTA
	if !hasTA && invIA > 0 {
		invTAMat = SymMat3{XX: invIA, YY: invIA, ZZ: invIA}
	}
	var invB, invIB float32
	var locksB AllowedDOFs
	var invTB, invTBMat SymMat3
	var hasTB bool
	if first.b != nil {
		invB = activeInvMass(first.b)
		invIB = activeInvInertia(first.b)
		locksB = first.b.AllowedDOFs & LockLinearAll
		invTB, hasTB = activeWorldInvInertia(first.b)
		invTBMat = invTB
		if !hasTB && invIB > 0 {
			invTBMat = SymMat3{XX: invIB, YY: invIB, ZZ: invIB}
		}
	}
	entry := manifoldBlockEntry{
		invA:   invA,
		invB:   invB,
		invIA:  invIA,
		invIB:  invIB,
		locksA: locksA,
		locksB: locksB,
		invTA:  invTAMat,
		invTB:  invTBMat,
		hasTA:  hasTA,
		hasTB:  hasTB,
		m:      m,
		valid:  true,
	}
	invTA = invTAMat
	invTB = invTBMat
	hasLinLock := locksA != 0 || locksB != 0
	var invM float64
	var invMX, invMY, invMZ float64
	if !hasLinLock {
		invM = float64(invA) + float64(invB)
	} else {
		av := maskLinearVec(Vec3{X: invA, Y: invA, Z: invA}, locksA)
		bv := maskLinearVec(Vec3{X: invB, Y: invB, Z: invB}, locksB)
		invMX = float64(av.X) + float64(bv.X)
		invMY = float64(av.Y) + float64(bv.Y)
		invMZ = float64(av.Z) + float64(bv.Z)
		invM = invMX + invMY + invMZ
	}
	if invM == 0 && invTA.IsZero() && invTB.IsZero() {
		entry.trivial = true
		return entry
	}
	var rAxN, rBxN [maxManifoldPoints]Vec3
	var iArAxN, iBrBxN [maxManifoldPoints]Vec3
	hasB := invB > 0 || !invTB.IsZero()
	for i := range m {
		c := &group[i]
		rAxN[i] = c.rA.Cross(c.normal)
		iArAxN[i] = invTA.MulVec(rAxN[i])
		if hasB {
			rBxN[i] = c.rB.Cross(c.normal)
			iBrBxN[i] = invTB.MulVec(rBxN[i])
		}
	}
	var diagSum float64
	for i := range m {
		ni := group[i].normal
		for j := i; j < m; j++ {
			nj := group[j].normal
			var linTerm float64
			if !hasLinLock {
				linTerm = float64(invM * float64(ni.Dot(nj)))
			} else {
				px := float64(float64(ni.X) * float64(nj.X))
				py := float64(float64(ni.Y) * float64(nj.Y))
				pz := float64(float64(ni.Z) * float64(nj.Z))
				linTerm = float64(float64(invMX*px)+float64(invMY*py)) + float64(invMZ*pz)
			}
			v := linTerm + float64(rAxN[i].Dot(iArAxN[j])) + float64(rBxN[i].Dot(iBrBxN[j]))
			entry.a[i][j] = v
			entry.a[j][i] = v
		}
		diagSum += entry.a[i][i]
	}
	if diagSum <= 1e-18 {
		entry.trivial = true
		return entry
	}
	reg := float64(1e-4 * (diagSum / float64(m)))
	for i := range m {
		entry.a[i][i] = entry.a[i][i] + reg
	}
	// Precompute full-active Cholesky factor L once per substep (exact same
	// FMA-free float64 loop as choleskySolveSub for activeIdx = [0..m-1]).
	okL := true
	for i := range m {
		for j := 0; j <= i; j++ {
			s := entry.a[i][j]
			for p := 0; p < j; p++ {
				s = s - float64(entry.fullL[i][p]*entry.fullL[j][p])
			}
			if i == j {
				if s <= 1e-18 || math.IsNaN(s) {
					okL = false
					break
				}
				entry.fullL[i][j] = math.Sqrt(s)
			} else {
				entry.fullL[i][j] = s / entry.fullL[j][j]
			}
		}
		if !okL {
			break
		}
	}
	entry.hasFullL = okL
	return entry
}

func choleskyBackSub(l *[maxManifoldPoints][maxManifoldPoints]float64, b *[maxManifoldPoints]float64, k int, xSub []float64) bool {
	var y [maxManifoldPoints]float64
	for i := range k {
		s := b[i]
		for p := 0; p < i; p++ {
			s = s - float64(l[i][p]*y[p])
		}
		y[i] = s / l[i][i]
	}
	for i := k - 1; i >= 0; i-- {
		s := y[i]
		for p := i + 1; p < k; p++ {
			s = s - float64(l[p][i]*xSub[p])
		}
		xSub[i] = s / l[i][i]
		if math.IsNaN(xSub[i]) || math.IsInf(xSub[i], 0) {
			return false
		}
	}
	return true
}

func solveBlockLCPCached(entry *manifoldBlockEntry, rhs, oldX, out []float64) bool {
	m := entry.m
	if entry.trivial {
		for i := range m {
			out[i] = oldX[i]
		}
		return true
	}
	var b [maxManifoldPoints]float64
	for i := range m {
		s := rhs[i]
		for j := range m {
			s = s + float64(entry.a[i][j]*oldX[j])
		}
		b[i] = s
	}

	var active [maxManifoldPoints]bool
	for i := range m {
		active[i] = true
	}
	var x [maxManifoldPoints]float64
	for iter := 0; iter < 8; iter++ {
		var idxBuf [maxManifoldPoints]int
		idx := idxBuf[:0]
		for i := range m {
			if active[i] {
				idx = append(idx, i)
			}
		}
		for i := range m {
			x[i] = 0
		}
		if len(idx) > 0 {
			var xSub [maxManifoldPoints]float64
			if len(idx) == m {
				if !entry.hasFullL || !choleskyBackSub(&entry.fullL, &b, m, xSub[:m]) {
					return false
				}
			} else if !choleskySolveSub(&entry.a, &b, idx, xSub[:len(idx)]) {
				return false
			}
			removed := false
			for p, i := range idx {
				if xSub[p] < 0 {
					active[i] = false
					removed = true
				} else {
					x[i] = xSub[p]
				}
			}
			if removed {
				continue
			}
		}
		minW := -1e-9
		var viol [maxManifoldPoints]float64
		for i := range m {
			if active[i] {
				continue
			}
			ax := 0.0
			for j := range m {
				if active[j] {
					ax = ax + float64(entry.a[i][j]*x[j])
				}
			}
			w := ax - b[i]
			viol[i] = w
			if w < minW {
				minW = w
			}
		}
		added := false
		if minW < -1e-9 {
			tol := minW * 0.999999
			for i := range m {
				if !active[i] && viol[i] <= tol {
					active[i] = true
					added = true
				}
			}
		}
		if !added {
			for i := range m {
				out[i] = x[i]
			}
			return true
		}
	}
	return false
}

func solveManifoldBlockNormalCached(group []solverContact, entry *manifoldBlockEntry) bool {
	m := entry.m
	if entry.trivial {
		return true
	}
	first := &group[0]
	var rhs, oldJ, newJD [maxManifoldPoints]float64
	for i := range m {
		c := &group[i]
		rv := pointVel(c.a, c.rA).Sub(pointVel(c.b, c.rB))
		vn := rv.Dot(c.normal)
		rhs[i] = -float64(vn - c.bias)
		oldJ[i] = float64(c.normalImpulse)
	}
	if !solveBlockLCPCached(entry, rhs[:m], oldJ[:m], newJD[:m]) {
		return false
	}

	var newJ [maxManifoldPoints]float32
	for i := range m {
		nj := float32(newJD[i])
		if !isFinite32(nj) || nj < 0 {
			return false
		}
		newJ[i] = nj
	}

	var totalLin Vec3
	var totalAngA, totalAngB Vec3
	for i := range m {
		c := &group[i]
		applied := newJ[i] - c.normalImpulse
		c.normalImpulse = newJ[i]
		if applied == 0 {
			continue
		}
		imp := c.normal.Scale(applied)
		totalLin = totalLin.Add(imp)
		totalAngA = totalAngA.Add(c.rA.Cross(imp))
		if c.b != nil {
			totalAngB = totalAngB.Add(c.rB.Cross(imp))
		}
	}
	if entry.invA > 0 {
		first.a.Vel = first.a.Vel.Add(maskLinearVec(totalLin, entry.locksA).Scale(entry.invA))
	}
	if !entry.invTA.IsZero() {
		first.a.AngVel = first.a.AngVel.Add(entry.invTA.MulVec(totalAngA))
	}
	if first.b != nil {
		if entry.invB > 0 {
			first.b.Vel = first.b.Vel.Sub(maskLinearVec(totalLin, entry.locksB).Scale(entry.invB))
		}
		if !entry.invTB.IsZero() {
			first.b.AngVel = first.b.AngVel.Sub(entry.invTB.MulVec(totalAngB))
		}
	}
	return true
}

// solveManifoldGroupVelocityCached solves one contiguous manifold group
// contacts[start:end] for velocity iteration iter using its precomputed block
// cache entry when available, matching the sequential solver's exact order.
func solveManifoldGroupVelocityCached(contacts []solverContact, start, end int, entry *manifoldBlockEntry, iter int) {
	if entry != nil && solveManifoldBlockNormalCached(contacts[start:end], entry) {
		if iter%2 == 0 {
			for i := start; i < end; i++ {
				solveSingleFrictionCached(&contacts[i], entry)
			}
		} else {
			for i := end - 1; i >= start; i-- {
				solveSingleFrictionCached(&contacts[i], entry)
			}
		}
		return
	}
	if iter%2 == 0 {
		for i := start; i < end; i++ {
			solveSingleNormal(&contacts[i])
		}
		for i := start; i < end; i++ {
			solveSingleFriction(&contacts[i])
		}
	} else {
		for i := end - 1; i >= start; i-- {
			solveSingleNormal(&contacts[i])
		}
		for i := end - 1; i >= start; i-- {
			solveSingleFriction(&contacts[i])
		}
	}
}

func solveSingleFrictionCached(c *solverContact, entry *manifoldBlockEntry) {
	if (c.friction <= 0 && c.staticFriction <= 0) || c.normalImpulse <= 0 {
		return
	}
	rv := contactRelativeFrictionVel(c)
	vt := rv.Sub(c.normal.Scale(rv.Dot(c.normal)))
	vtLen := vt.Len()
	if !c.stickDecided {
		c.stickDecided = true
		c.sticking = c.staticFriction > c.friction && vtLen < staticFrictionSlipSpeed
	}
	if vtLen <= 1e-9 {
		return
	}
	invA, invIA := entry.invA, entry.invIA
	invB, invIB := entry.invB, entry.invIB
	hasTA, hasTB := entry.hasTA, entry.hasTB
	if invA+invB+invIA+invIB == 0 && !hasTA && !hasTB {
		return
	}
	tdir := vt.Scale(1 / vtLen)
	var invLin float32
	if entry.locksA == 0 && entry.locksB == 0 {
		invLin = invA + invB
	} else {
		invLin = activeLinearInvMassPairAlong(c.a, c.b, tdir)
	}
	var kt float32
	if hasTA || hasTB {
		var tA, tB float32
		if hasTA {
			tA = entry.invTA.QuadForm(c.rA.Cross(tdir))
		} else if invIA > 0 {
			tA = float32(invIA * c.rA.Cross(tdir).LenSq())
		}
		if hasTB {
			tB = entry.invTB.QuadForm(c.rB.Cross(tdir))
		} else if invIB > 0 {
			tB = float32(invIB * c.rB.Cross(tdir).LenSq())
		}
		kt = float32(invLin+tA) + tB
	} else {
		tA := float32(invIA * c.rA.Cross(tdir).LenSq())
		tB := float32(invIB * c.rB.Cross(tdir).LenSq())
		kt = float32(invLin+tA) + tB
	}
	if kt <= 0 {
		return
	}
	newT := c.tangentImpulse.Add(tdir.Scale(-vtLen / kt))
	newT = newT.Sub(c.normal.Scale(newT.Dot(c.normal)))
	maxF := c.friction * c.normalImpulse
	if c.sticking {
		maxF = c.staticFriction * c.normalImpulse
	}
	if tLen := newT.Len(); tLen > maxF && tLen > 0 {
		newT = newT.Scale(maxF / tLen)
	}
	appliedT := newT.Sub(c.tangentImpulse)
	c.tangentImpulse = newT
	if invA > 0 {
		c.a.Vel = c.a.Vel.Add(maskLinearVec(appliedT, entry.locksA).Scale(invA))
	}
	if hasTA {
		c.a.AngVel = c.a.AngVel.Add(entry.invTA.MulVec(c.rA.Cross(appliedT)))
	} else if invIA > 0 {
		c.a.AngVel = c.a.AngVel.Add(c.rA.Cross(appliedT).Scale(invIA))
	}
	if c.b != nil {
		negT := appliedT.Neg()
		if invB > 0 {
			c.b.Vel = c.b.Vel.Add(maskLinearVec(negT, entry.locksB).Scale(invB))
		}
		if hasTB {
			c.b.AngVel = c.b.AngVel.Add(entry.invTB.MulVec(c.rB.Cross(negT)))
		} else if invIB > 0 {
			c.b.AngVel = c.b.AngVel.Add(c.rB.Cross(negT).Scale(invIB))
		}
	}
}

func solveSingleNormal(c *solverContact) {
	invA, invIA := activeInvMass(c.a), activeInvInertia(c.a)
	var invB, invIB float32
	if c.b != nil {
		invB, invIB = activeInvMass(c.b), activeInvInertia(c.b)
	}
	invTA, hasTA := activeWorldInvInertia(c.a)
	invTB, hasTB := activeWorldInvInertia(c.b)
	if invA+invB+invIA+invIB == 0 && !hasTA && !hasTB {
		return
	}
	invLin := activeLinearInvMassPairAlong(c.a, c.b, c.normal)
	var kn float32
	if hasTA || hasTB {
		var tA, tB float32
		if hasTA {
			tA = invTA.QuadForm(c.rA.Cross(c.normal))
		} else if invIA > 0 {
			tA = float32(invIA * c.rA.Cross(c.normal).LenSq())
		}
		if hasTB {
			tB = invTB.QuadForm(c.rB.Cross(c.normal))
		} else if invIB > 0 {
			tB = float32(invIB * c.rB.Cross(c.normal).LenSq())
		}
		kn = float32(invLin+tA) + tB
	} else {
		tA := float32(invIA * c.rA.Cross(c.normal).LenSq())
		tB := float32(invIB * c.rB.Cross(c.normal).LenSq())
		kn = float32(invLin+tA) + tB
	}
	if kn <= 0 {
		return
	}
	rv := pointVel(c.a, c.rA).Sub(pointVel(c.b, c.rB))
	vn := rv.Dot(c.normal)
	dj := -(vn - c.bias) / kn
	newJ := c.normalImpulse + dj
	if newJ < 0 {
		newJ = 0
	}
	appliedJ := newJ - c.normalImpulse
	c.normalImpulse = newJ
	if appliedJ != 0 {
		impN := c.normal.Scale(appliedJ)
		if invA > 0 {
			c.a.Vel = c.a.Vel.Add(maskLinearVec(impN, c.a.AllowedDOFs).Scale(invA))
		}
		if hasTA {
			c.a.AngVel = c.a.AngVel.Add(invTA.MulVec(c.rA.Cross(impN)))
		} else if invIA > 0 {
			c.a.AngVel = c.a.AngVel.Add(c.rA.Cross(impN).Scale(invIA))
		}
		if c.b != nil {
			negImp := impN.Neg()
			if invB > 0 {
				c.b.Vel = c.b.Vel.Add(maskLinearVec(negImp, c.b.AllowedDOFs).Scale(invB))
			}
			if hasTB {
				c.b.AngVel = c.b.AngVel.Add(invTB.MulVec(c.rB.Cross(negImp)))
			} else if invIB > 0 {
				c.b.AngVel = c.b.AngVel.Add(c.rB.Cross(negImp).Scale(invIB))
			}
		}
	}
}

// staticFrictionSlipSpeed is the relative tangential speed in units per second below which a contact counts as resting when its friction solve starts, so it holds up to its static friction coefficient for the step. Warm starting applies the previous step's friction impulse first, so a held body starts each solve almost at rest, and a body that breaks loose passes this speed within a few hundredths of a second.
const staticFrictionSlipSpeed = 0.02

func solveSingleFriction(c *solverContact) {
	if (c.friction <= 0 && c.staticFriction <= 0) || c.normalImpulse <= 0 {
		return
	}
	rv := contactRelativeFrictionVel(c)
	vt := rv.Sub(c.normal.Scale(rv.Dot(c.normal)))
	vtLen := vt.Len()
	if !c.stickDecided {
		c.stickDecided = true
		c.sticking = c.staticFriction > c.friction && vtLen < staticFrictionSlipSpeed
	}
	if vtLen <= 1e-9 {
		return
	}
	invA, invIA := activeInvMass(c.a), activeInvInertia(c.a)
	var invB, invIB float32
	if c.b != nil {
		invB, invIB = activeInvMass(c.b), activeInvInertia(c.b)
	}
	invTA, hasTA := activeWorldInvInertia(c.a)
	invTB, hasTB := activeWorldInvInertia(c.b)
	if invA+invB+invIA+invIB == 0 && !hasTA && !hasTB {
		return
	}
	tdir := vt.Scale(1 / vtLen)
	invLin := activeLinearInvMassPairAlong(c.a, c.b, tdir)
	var kt float32
	if hasTA || hasTB {
		var tA, tB float32
		if hasTA {
			tA = invTA.QuadForm(c.rA.Cross(tdir))
		} else if invIA > 0 {
			tA = float32(invIA * c.rA.Cross(tdir).LenSq())
		}
		if hasTB {
			tB = invTB.QuadForm(c.rB.Cross(tdir))
		} else if invIB > 0 {
			tB = float32(invIB * c.rB.Cross(tdir).LenSq())
		}
		kt = float32(invLin+tA) + tB
	} else {
		tA := float32(invIA * c.rA.Cross(tdir).LenSq())
		tB := float32(invIB * c.rB.Cross(tdir).LenSq())
		kt = float32(invLin+tA) + tB
	}
	if kt <= 0 {
		return
	}
	newT := c.tangentImpulse.Add(tdir.Scale(-vtLen / kt))
	newT = newT.Sub(c.normal.Scale(newT.Dot(c.normal)))
	maxF := c.friction * c.normalImpulse
	if c.sticking {
		maxF = c.staticFriction * c.normalImpulse
	}
	if tLen := newT.Len(); tLen > maxF && tLen > 0 {
		newT = newT.Scale(maxF / tLen)
	}
	appliedT := newT.Sub(c.tangentImpulse)
	c.tangentImpulse = newT
	if invA > 0 {
		c.a.Vel = c.a.Vel.Add(maskLinearVec(appliedT, c.a.AllowedDOFs).Scale(invA))
	}
	if hasTA {
		c.a.AngVel = c.a.AngVel.Add(invTA.MulVec(c.rA.Cross(appliedT)))
	} else if invIA > 0 {
		c.a.AngVel = c.a.AngVel.Add(c.rA.Cross(appliedT).Scale(invIA))
	}
	if c.b != nil {
		negT := appliedT.Neg()
		if invB > 0 {
			c.b.Vel = c.b.Vel.Add(maskLinearVec(negT, c.b.AllowedDOFs).Scale(invB))
		}
		if hasTB {
			c.b.AngVel = c.b.AngVel.Add(invTB.MulVec(c.rB.Cross(negT)))
		} else if invIB > 0 {
			c.b.AngVel = c.b.AngVel.Add(c.rB.Cross(negT).Scale(invIB))
		}
	}
}

// solveManifoldGroupPosition applies one non-linear Gauss-Seidel positional
// and angular correction step to contacts[start:end].
func solveManifoldGroupPosition(contacts []solverContact, start, end int) {
	first := &contacts[start]
	invA := activeInvMass(first.a)
	invTA := activeWorldInvInertiaMatrix(first.a)
	invB := float32(0)
	var invTB SymMat3
	if first.b != nil {
		invB = activeInvMass(first.b)
		invTB = activeWorldInvInertiaMatrix(first.b)
	}
	if invA+invB == 0 && invTA.IsZero() && invTB.IsZero() {
		return
	}

	if first.hasPlane {
		var activeN [maxManifoldPoints]Vec3
		var activeRA, activeRB [maxManifoldPoints]Vec3
		var activeRHS [maxManifoldPoints]float64
		active := 0
		comA := first.a.WorldCenterOfMass()
		rotA := normalizedQuat(first.a.Rot)
		var comB Vec3
		var rotB Quat
		if first.b != nil {
			comB = first.b.WorldCenterOfMass()
			rotB = normalizedQuat(first.b.Rot)
		}
		for i := start; i < end && active < maxManifoldPoints; i++ {
			c := &contacts[i]
			if !c.hasPlane {
				continue
			}
			n, depth, pt := c.currentPlaneWithRots(rotA, rotB)
			if depth <= positionSlop {
				continue
			}
			activeN[active] = n
			activeRA[active] = pt.Sub(comA)
			if c.b != nil {
				activeRB[active] = pt.Sub(comB)
			}
			activeRHS[active] = float64(min(float32((depth-positionSlop)*manifoldPositionPercent), maxPositionCorrection))
			active++
		}
		if active > 0 {
			var lam [maxManifoldPoints]float64
			solved := false
			if active == 1 {
				invLin := float64(activeLinearInvMassAlong(first.a, activeN[0])) + float64(activeLinearInvMassAlong(first.b, activeN[0]))
				k := invLin + float64(invTA.QuadForm(activeRA[0].Cross(activeN[0]))) + float64(invTB.QuadForm(activeRB[0].Cross(activeN[0])))
				if k > 1e-12 {
					lam[0] = activeRHS[0] / k
					solved = true
				}
			} else {
				solved = solveBlockLCPMasked(active, invA, first.a.AllowedDOFs, invTA, invB, locksOf(first.b), invTB, activeN[:active], activeRA[:active], activeRB[:active], activeRHS[:active], nil, lam[:active])
			}
			var linA, angA, linB, angB Vec3
			if solved {
				for k := range active {
					imp := activeN[k].Scale(float32(lam[k]))
					linA = linA.Add(maskLinearVec(imp, first.a.AllowedDOFs).Scale(invA))
					if !invTA.IsZero() {
						angA = angA.Add(invTA.MulVec(activeRA[k].Cross(imp)))
					}
					if first.b != nil {
						linB = linB.Sub(maskLinearVec(imp, first.b.AllowedDOFs).Scale(invB))
						if !invTB.IsZero() {
							angB = angB.Sub(invTB.MulVec(activeRB[k].Cross(imp)))
						}
					}
				}
			} else {
				scale := 1 / float32(active)
				for k := range active {
					invLin := activeLinearInvMassPairAlong(first.a, first.b, activeN[k])
					effK := float32(invLin+invTA.QuadForm(activeRA[k].Cross(activeN[k]))) + invTB.QuadForm(activeRB[k].Cross(activeN[k]))
					if effK <= 1e-12 {
						continue
					}
					imp := activeN[k].Scale(float32(activeRHS[k]) * scale / effK)
					linA = linA.Add(maskLinearVec(imp, first.a.AllowedDOFs).Scale(invA))
					if !invTA.IsZero() {
						angA = angA.Add(invTA.MulVec(activeRA[k].Cross(imp)))
					}
					if first.b != nil {
						linB = linB.Sub(maskLinearVec(imp, first.b.AllowedDOFs).Scale(invB))
						if !invTB.IsZero() {
							angB = angB.Sub(invTB.MulVec(activeRB[k].Cross(imp)))
						}
					}
				}
			}
			if invA > 0 || !invTA.IsZero() {
				applyBodyPositionCorrection(first.a, linA, angA)
			}
			if first.b != nil && (invB > 0 || !invTB.IsZero()) {
				applyBodyPositionCorrection(first.b, linB, angB)
			}
		}
		return
	}

	if invA+invB > 0 {
		cur := first.current()
		if cur.Hit && cur.Depth > positionSlop {
			invSum := activeLinearInvMassPairAlong(first.a, first.b, cur.Normal)
			if invSum > 0 {
				corr := (cur.Depth - positionSlop) * positionPercent / invSum
				if invA > 0 {
					first.a.Pos = first.a.Pos.Add(maskLinearVec(cur.Normal, first.a.AllowedDOFs).Scale(corr * invA))
				}
				if invB > 0 {
					first.b.Pos = first.b.Pos.Sub(maskLinearVec(cur.Normal, first.b.AllowedDOFs).Scale(corr * invB))
				}
			}
		}
	}
}

func (w *World) dynamicIslandBody(b *Body) bool {
	return w.inWorld(b) && b.awakeDynamic()
}

func (w *World) buildSolverIslands3D(contacts []solverContact) int {
	if w.Workers <= 1 || runtime.GOARCH == "wasm" || (len(contacts) == 0 && len(w.joints) == 0) {
		return 0
	}
	w.stampBodies()
	parent := w.resetIslandParent()
	ps := &w.parallel

	spans := ps.spans
	for _, sp := range spans {
		c := &contacts[sp.start]
		if w.dynamicIslandBody(c.a) && w.dynamicIslandBody(c.b) {
			ra := islandFindRoot(parent, c.a.islandIdx)
			rb := islandFindRoot(parent, c.b.islandIdx)
			if ra < rb {
				parent[rb] = ra
			} else if rb < ra {
				parent[ra] = rb
			}
		}
	}

	for _, j := range w.joints {
		if j == nil {
			continue
		}
		a, b := j.Bodies()
		if w.dynamicIslandBody(a) && w.dynamicIslandBody(b) {
			ra := islandFindRoot(parent, a.islandIdx)
			rb := islandFindRoot(parent, b.islandIdx)
			if ra < rb {
				parent[rb] = ra
			} else if rb < ra {
				parent[ra] = rb
			}
		}
	}

	nBodies := len(w.bodies)
	rootToIsl := ps.rootToIsland
	if cap(rootToIsl) < nBodies {
		rootToIsl = make([]int, nBodies)
	} else {
		rootToIsl = rootToIsl[:nBodies]
	}
	for i := range rootToIsl {
		rootToIsl[i] = -1
	}

	spanRoots := ps.spanRoots
	if cap(spanRoots) < len(spans) {
		spanRoots = make([]int, len(spans))
	} else {
		spanRoots = spanRoots[:len(spans)]
	}
	numIslands := 0
	for si, sp := range spans {
		c := &contacts[sp.start]
		r := -1
		if w.dynamicIslandBody(c.a) {
			r = islandFindRoot(parent, c.a.islandIdx)
		} else if w.dynamicIslandBody(c.b) {
			r = islandFindRoot(parent, c.b.islandIdx)
		}
		if r >= 0 {
			if rootToIsl[r] < 0 {
				rootToIsl[r] = numIslands
				numIslands++
			}
			spanRoots[si] = rootToIsl[r]
		} else {
			spanRoots[si] = -1
		}
	}

	jointRoots := ps.jointRoots
	if cap(jointRoots) < len(w.joints) {
		jointRoots = make([]int, len(w.joints))
	} else {
		jointRoots = jointRoots[:len(w.joints)]
	}
	for ji, j := range w.joints {
		if j == nil {
			jointRoots[ji] = -1
			continue
		}
		a, b := j.Bodies()
		r := -1
		if w.dynamicIslandBody(a) {
			r = islandFindRoot(parent, a.islandIdx)
		} else if w.dynamicIslandBody(b) {
			r = islandFindRoot(parent, b.islandIdx)
		}
		if r >= 0 {
			if rootToIsl[r] < 0 {
				rootToIsl[r] = numIslands
				numIslands++
			}
			jointRoots[ji] = rootToIsl[r]
		} else {
			jointRoots[ji] = -1
		}
	}

	ps.rootToIsland = rootToIsl
	ps.spanRoots = spanRoots
	ps.jointRoots = jointRoots
	if numIslands <= 1 {
		return numIslands
	}

	spanCounts := ps.spanCounts
	if cap(spanCounts) < numIslands {
		spanCounts = make([]int, numIslands)
	} else {
		spanCounts = spanCounts[:numIslands]
		clear(spanCounts)
	}
	jointCounts := ps.jointCounts
	if cap(jointCounts) < numIslands {
		jointCounts = make([]int, numIslands)
	} else {
		jointCounts = jointCounts[:numIslands]
		clear(jointCounts)
	}

	totalSpans := 0
	for _, isl := range spanRoots {
		if isl >= 0 {
			spanCounts[isl]++
			totalSpans++
		}
	}
	totalJoints := 0
	for _, isl := range jointRoots {
		if isl >= 0 {
			jointCounts[isl]++
			totalJoints++
		}
	}

	if cap(ps.islands) < numIslands {
		ps.islands = make([]islandSpan3D, numIslands)
	} else {
		ps.islands = ps.islands[:numIslands]
	}
	sOff, jOff := 0, 0
	for k := range numIslands {
		ps.islands[k] = islandSpan3D{
			spanStart:  sOff,
			spanEnd:    sOff,
			jointStart: jOff,
			jointEnd:   jOff,
		}
		sOff += spanCounts[k]
		jOff += jointCounts[k]
	}

	if cap(ps.spanPool) < totalSpans {
		ps.spanPool = make([]manifoldSpan3D, totalSpans)
	} else {
		ps.spanPool = ps.spanPool[:totalSpans]
	}
	if cap(ps.jointPool) < totalJoints {
		ps.jointPool = make([]int, totalJoints)
	} else {
		ps.jointPool = ps.jointPool[:totalJoints]
	}

	for si, isl := range spanRoots {
		if isl < 0 {
			continue
		}
		is := &ps.islands[isl]
		ps.spanPool[is.spanEnd] = spans[si]
		is.spanEnd++
	}
	for ji, isl := range jointRoots {
		if isl < 0 {
			continue
		}
		is := &ps.islands[isl]
		ps.jointPool[is.jointEnd] = ji
		is.jointEnd++
	}

	ps.spanCounts = spanCounts
	ps.jointCounts = jointCounts
	return numIslands
}

func (w *World) runVelocityIslandRange(lo, hi int) {
	ps := &w.parallel
	contacts := ps.contacts
	blocks := ps.blocks
	iters := ps.iters
	dtSec := ps.dtSec
	for k := lo; k < hi; k++ {
		isl := &ps.islands[k]
		spans := ps.spanPool[isl.spanStart:isl.spanEnd]
		joints := ps.jointPool[isl.jointStart:isl.jointEnd]
		for iter := range iters {
			for _, sp := range spans {
				var entry *manifoldBlockEntry
				if sp.blockIdx >= 0 {
					entry = &blocks[sp.blockIdx]
				}
				solveManifoldGroupVelocityCached(contacts, sp.start, sp.end, entry, iter)
			}
			for _, ji := range joints {
				w.joints[ji].SolveVelocity(dtSec)
			}
		}
	}
}

func (w *World) runPositionIslandRange(lo, hi int) {
	ps := &w.parallel
	contacts := ps.contacts
	iters := ps.iters
	dtSec := ps.dtSec
	for k := lo; k < hi; k++ {
		isl := &ps.islands[k]
		spans := ps.spanPool[isl.spanStart:isl.spanEnd]
		joints := ps.jointPool[isl.jointStart:isl.jointEnd]
		for range iters {
			for _, sp := range spans {
				solveManifoldGroupPosition(contacts, sp.start, sp.end)
			}
			for _, ji := range joints {
				w.joints[ji].SolvePosition(dtSec)
			}
		}
	}
}

func (w *World) dispatchIslands3D(numIslands int, velocity bool) {
	ps := &w.parallel
	maxWorkers := max(64, runtime.GOMAXPROCS(0)*2)
	numWorkers := min(w.Workers, min(numIslands, maxWorkers))
	// Partition islands into contiguous balanced ranges so adjacent bodies in
	// memory stay on the same worker and avoid cross-core cache-line sharing.
	totalWeight := 0
	for k := range numIslands {
		is := &ps.islands[k]
		totalWeight += max(1, (is.spanEnd-is.spanStart)+(is.jointEnd-is.jointStart))
	}
	if cap(ps.workerRanges) < numWorkers {
		ps.workerRanges = make([]islandRange3D, numWorkers)
	} else {
		ps.workerRanges = ps.workerRanges[:numWorkers]
	}
	start := 0
	for wid := range numWorkers {
		end := numIslands
		if wid < numWorkers-1 {
			remWorkers := numWorkers - wid
			target := max(1, totalWeight/remWorkers)
			acc := 0
			end = start
			for end < numIslands-(remWorkers-1) && acc < target {
				is := &ps.islands[end]
				acc += max(1, (is.spanEnd-is.spanStart)+(is.jointEnd-is.jointStart))
				end++
			}
			totalWeight -= acc
		}
		ps.workerRanges[wid] = islandRange3D{lo: start, hi: end}
		start = end
	}
	ps.velocityPass = velocity
	ps.dispatch.w = w
	workpool.Run(numWorkers, numWorkers, &ps.dispatch)
}

func (w *World) solveVelocityParallel(numIslands int, contacts []solverContact, iters int, dtSec float32) {
	w.parallel.contacts = contacts
	w.parallel.iters = iters
	w.parallel.dtSec = dtSec
	w.dispatchIslands3D(numIslands, true)
	w.parallel.contacts = nil
}

func (w *World) solvePositionParallel(numIslands int, contacts []solverContact, iters int, dtSec float32) {
	w.parallel.contacts = contacts
	w.parallel.iters = iters
	w.parallel.dtSec = dtSec
	w.dispatchIslands3D(numIslands, false)
	w.parallel.contacts = nil
}
