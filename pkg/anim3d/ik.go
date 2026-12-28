package anim3d

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// SplineIKCurve is the arc-length part of math3d.Curve3D that SolveSplineIK needs, so math3d curves satisfy it directly. PointAtDistance and TangentAtDistance take an arc length in [0, Length()].
type SplineIKCurve interface {
	Length() float32
	PointAtDistance(dist float32) math3d.Vec3
	TangentAtDistance(dist float32) math3d.Vec3
	Closed() bool
}

// SolveSplineIK lays a chain of joints along curve, root first, and returns the fitted positions; joints is not modified.
//
// Joint 0 is placed at arc length distance. Each next joint is placed on the curve further along than the previous one, at the first arc length where its straight-line distance from the previous joint equals the bone's rest length |joints[i] - joints[i-1]| (the chord fit Blender's Spline IK uses), so bone lengths never change. Before the start or past the end of an open curve the curve continues as a straight line along its tangent there; a closed curve wraps. On a closed curve too small for a bone (no point of one loop is a bone length away from the previous joint) the joint is placed a bone length from the previous joint towards the farthest point of that loop, off the curve.
//
// A nil or zero-length curve, a non-finite distance or a chain of fewer than two joints returns a copy of joints.
func SolveSplineIK(joints []math3d.Vec3, curve SplineIKCurve, distance float32) []math3d.Vec3 {
	out := slices.Clone(joints)
	if len(out) < 2 || curve == nil || !isFiniteFloat32(distance) {
		return out
	}
	length := curve.Length()
	if !isFiniteFloat32(length) || length <= 1e-7 {
		return out
	}
	closed := curve.Closed()
	point := func(d float32) math3d.Vec3 {
		switch {
		case closed:
			d = float32(math.Mod(float64(d), float64(length)))
			if d < 0 {
				d += length
			}
			return curve.PointAtDistance(d)
		case d < 0:
			return curve.PointAtDistance(0).Add(curve.TangentAtDistance(0).Norm().Scale(d))
		case d > length:
			return curve.PointAtDistance(length).Add(curve.TangentAtDistance(length).Norm().Scale(d - length))
		}
		return curve.PointAtDistance(d)
	}
	out[0] = point(distance)
	for i := 1; i < len(out); i++ {
		bone := joints[i].Sub(joints[i-1]).Len()
		if !isFiniteFloat32(bone) || bone <= 1e-7 {
			out[i] = out[i-1]
			continue
		}
		distance, out[i] = splineIKNextJoint(point, out[i-1], distance, bone, length, closed)
	}
	return out
}

// splineIKNextJoint finds the first arc length past from at which point is bone away from prev, and returns it with the joint position.
//
// A chord is never longer than its arc, so the first such arc length is at least from+bone. The search marches forward from there in steps of at most a quarter bone (and at least 1/256 of the curve, to bound the work) until the chord reaches bone, then bisects the last step. An open curve's straight extension always gets there; on a closed curve the march stops after one loop.
func splineIKNextJoint(point func(float32) math3d.Vec3, prev math3d.Vec3, from, bone, length float32, closed bool) (float32, math3d.Vec3) {
	chord := func(d float32) float32 { return point(d).Sub(prev).Len() }
	step := max(bone/4, length/256)
	lo := from + bone
	if chord(lo) >= bone {
		return lo, point(lo)
	}
	maxSteps := int(math.Ceil(float64((2*length+bone)/step))) + 4
	if closed {
		maxSteps = int(math.Ceil(float64(length/step))) + 1
	}
	best, bestChord := lo, chord(lo)
	for range maxSteps {
		hi := lo + step
		if c := chord(hi); c >= bone {
			for range 32 {
				mid := lo + (hi-lo)*0.5
				if mid <= lo || mid >= hi {
					break
				}
				if chord(mid) < bone {
					lo = mid
				} else {
					hi = mid
				}
			}
			return hi, point(hi)
		} else if c > bestChord {
			best, bestChord = hi, c
		}
		lo = hi
	}
	dir := point(best).Sub(prev)
	if dir.LenSq() < 1e-12 {
		dir = point(best + step).Sub(point(best))
	}
	return best, prev.Add(dir.Norm().Scale(bone))
}

// SolveTwoBoneIK analytically solves a two-bone inverse kinematics chain
// (root -> mid -> end) to place the end effector as close as possible to target
// while bending the hinge joint toward the pole target position in the
// root-target-pole plane.
//
// Bone lengths |mid - root| and |end - mid| are preserved exactly. Unreachable
// targets (farther than l1+l2 or closer than |l1-l2|) are clamped cleanly along
// the root-to-target axis without NaN or stretching, and one within float32 rounding of
// full stretch counts as there, so a straight limb stays straight. When one bone has zero length the other bone alone is aimed at the target; when both do, the chain is returned unchanged.
//
// Returned delta rotations satisfy:
//   - root.Add(rootRot.RotateVec3(mid.Sub(root))) == newMid
//   - newMid.Add(midRot.Mul(rootRot).RotateVec3(end.Sub(mid))) == newEnd
func SolveTwoBoneIK(root, mid, end, target, pole math3d.Vec3) (newMid, newEnd math3d.Vec3, rootRot, midRot math3d.Quat) {
	const eps = 1e-6

	if !root.IsFinite() || !mid.IsFinite() || !end.IsFinite() || !target.IsFinite() {
		return mid, end, math3d.QuatIdentity(), math3d.QuatIdentity()
	}
	if !pole.IsFinite() {
		pole = mid
	}

	upperVec := mid.Sub(root)
	lowerVec := end.Sub(mid)
	l1 := upperVec.Len()
	l2 := lowerVec.Len()
	toTarget := target.Sub(root)
	dist := toTarget.Len()

	// A zero-length bone leaves a one-bone chain, which still aims at the target instead of ignoring it (#546).
	switch {
	case l1 < eps && l2 < eps:
		return mid, end, math3d.QuatIdentity(), math3d.QuatIdentity()
	case l1 < eps:
		toT := target.Sub(mid)
		if toT.Len() < eps {
			return mid, end, math3d.QuatIdentity(), math3d.QuatIdentity()
		}
		midRot = quatFromTo(lowerVec, toT, arbitraryPerpendicular(lowerVec.Scale(1/l2)))
		return mid, mid.Add(midRot.RotateVec3(lowerVec)), math3d.QuatIdentity(), midRot
	case l2 < eps:
		if dist < eps {
			return mid, end, math3d.QuatIdentity(), math3d.QuatIdentity()
		}
		rootRot = quatFromTo(upperVec, toTarget, arbitraryPerpendicular(upperVec.Scale(1/l1)))
		newMid = root.Add(rootRot.RotateVec3(upperVec))
		return newMid, newMid.Add(rootRot.RotateVec3(lowerVec)), rootRot, math3d.QuatIdentity()
	}

	var dir math3d.Vec3
	if dist < eps {
		dir = upperVec.Scale(1 / l1)
	} else {
		dir = toTarget.Scale(1 / dist)
	}

	// Build unit bend direction perpendicular to dir, pointing toward pole.
	bendDir := orthogonalToward(pole.Sub(root), dir)
	if bendDir.LenSq() < eps*eps {
		bendDir = orthogonalToward(upperVec, dir)
	}
	if bendDir.LenSq() < eps*eps {
		bendDir = arbitraryPerpendicular(dir)
	}
	hingeAxis := dir.Cross(bendDir).Norm()

	// A bend grows with the square root of what the target lacks to full stretch or fold, so there the last bit of a coordinate or of a float32 cosine bends the limb by a tenth of a millimetre. The angle is worked out in float64, and a target within the rounding of the coordinates of full stretch or fold counts as there.
	a, b := float64(l1), float64(l2)
	reach, fold := a+b, math.Abs(a-b)
	tol := reach
	for _, x := range [...]float32{root.X, root.Y, root.Z, target.X, target.Y, target.Z} {
		tol = max(tol, math.Abs(float64(x)))
	}
	tol *= 0x1p-22 // a few units in the last place
	d := float64(dist)
	switch {
	case d > reach-tol:
		d = reach
	case d < fold+tol:
		d = fold
	}

	if d < eps {
		// l1 ≈ l2 and target ≈ root: fold completely toward pole.
		newMid = root.Add(bendDir.Scale(l1))
		newEnd = newMid.Sub(bendDir.Scale(l2))
	} else {
		// Law of cosines for angle at root between dir and upper bone.
		cosA := min(max((a*a+d*d-b*b)/(2*a*d), -1), 1)
		sinA := math.Sqrt((1 - cosA) * (1 + cosA))

		newMid = root.Add(dir.Scale(float32(a * cosA))).Add(bendDir.Scale(float32(a * sinA)))
		newEnd = root.Add(dir.Scale(float32(d)))
	}

	newUpper := newMid.Sub(root)
	newLower := newEnd.Sub(newMid)

	rootRot = quatFromTo(upperVec, newUpper, hingeAxis)
	rotatedLower := rootRot.RotateVec3(lowerVec)
	midRot = quatFromTo(rotatedLower, newLower, hingeAxis)
	return newMid, newEnd, rootRot, midRot
}

// SolveFABRIK solves a multi-joint inverse kinematics chain using the iterative
// FABRIK (Forward And Backward Reaching Inverse Kinematics) algorithm.
//
// The root joint joints[0] stays fixed and every bone segment length
// |joints[i+1] - joints[i]| is preserved exactly. The input slice is not mutated.
// If iterations <= 0 it defaults to 10; if tolerance <= 0 it defaults to 1e-4.
func SolveFABRIK(joints []math3d.Vec3, target math3d.Vec3, iterations int, tolerance float32) []math3d.Vec3 {
	n := len(joints)
	if n == 0 {
		return nil
	}
	out := make([]math3d.Vec3, n)
	copy(out, joints)
	if n == 1 {
		return out
	}

	if iterations <= 0 {
		iterations = 10
	}
	if tolerance <= 0 {
		tolerance = 1e-4
	}

	lengths := make([]float32, n-1)
	fallbackDirs := make([]math3d.Vec3, n-1)
	solveFABRIKInto(out, lengths, fallbackDirs, target, iterations, tolerance)
	return out
}

// solveFABRIKInto runs FABRIK in-place on out using caller-owned scratch slices
// lengths and fallbackDirs (both of length len(out)-1), performing zero allocations.
func solveFABRIKInto(out []math3d.Vec3, lengths []float32, fallbackDirs []math3d.Vec3, target math3d.Vec3, iterations int, tolerance float32) {
	n := len(out)
	if n <= 1 || !target.IsFinite() {
		return
	}
	for i := range n {
		if !out[i].IsFinite() {
			return
		}
	}
	if iterations <= 0 {
		iterations = 10
	}
	if tolerance <= 0 || !isFiniteFloat32(tolerance) {
		tolerance = 1e-4
	}

	var totalLen float32
	for i := range n - 1 {
		seg := out[i+1].Sub(out[i])
		l := seg.Len()
		lengths[i] = l
		totalLen += l
		if l > 1e-7 {
			fallbackDirs[i] = seg.Scale(1 / l)
		} else {
			fallbackDirs[i] = math3d.Vec3Up()
		}
	}

	origin := out[0]
	toTarget := target.Sub(origin)
	distToTarget := toTarget.Len()

	// Unreachable target: stretch straight toward target preserving exact bone lengths.
	if distToTarget >= totalLen {
		var dir math3d.Vec3
		if distToTarget > 1e-7 {
			dir = toTarget.Scale(1 / distToTarget)
		} else {
			dir = fallbackDirs[0]
		}
		out[0] = origin
		for i := range n - 1 {
			out[i+1] = out[i].Add(dir.Scale(lengths[i]))
		}
		return
	}

	// Break collinearity singularity if the initial chain is straight along the
	// origin-to-target line and target lies inside reach.
	if n >= 3 && out[n-1].Dist(target) > tolerance && isChainCollinear(out, target) {
		var axis math3d.Vec3
		if distToTarget > 1e-7 {
			axis = toTarget.Scale(1 / distToTarget)
		} else {
			axis = fallbackDirs[0]
		}
		perp := arbitraryPerpendicular(axis)
		nudge := totalLen * 0.05
		for i := 1; i < n-1; i++ {
			out[i] = out[i].Add(perp.Scale(nudge))
		}
	}

	for range iterations {
		if out[n-1].Dist(target) <= tolerance {
			break
		}

		// Backward pass: pull end effector to target and propagate to root.
		out[n-1] = target
		for i := n - 2; i >= 0; i-- {
			d := out[i].Dist(out[i+1])
			if d < 1e-7 {
				out[i] = out[i+1].Sub(fallbackDirs[i].Scale(lengths[i]))
			} else {
				lambda := lengths[i] / d
				out[i] = out[i+1].Add(out[i].Sub(out[i+1]).Scale(lambda))
			}
		}

		// Forward pass: re-anchor root and propagate to end effector.
		out[0] = origin
		for i := range n - 1 {
			d := out[i+1].Dist(out[i])
			if d < 1e-7 {
				out[i+1] = out[i].Add(fallbackDirs[i].Scale(lengths[i]))
			} else {
				lambda := lengths[i] / d
				out[i+1] = out[i].Add(out[i+1].Sub(out[i]).Scale(lambda))
			}
		}
	}
}

// SolveCCD solves a multi-joint inverse kinematics chain using Cyclic Coordinate
// Descent (CCD), sweeping from the joint closest to the end effector back to the
// root on each iteration.
//
// The root joint joints[0] stays fixed and every bone segment length
// |joints[i+1] - joints[i]| is preserved. The input slice is not mutated.
// If iterations <= 0 it defaults to 10; if tolerance <= 0 it defaults to 1e-4.
func SolveCCD(joints []math3d.Vec3, target math3d.Vec3, iterations int, tolerance float32) []math3d.Vec3 {
	n := len(joints)
	if n == 0 {
		return nil
	}
	out := make([]math3d.Vec3, n)
	copy(out, joints)
	if n == 1 || !target.IsFinite() {
		return out
	}
	for i := range n {
		if !out[i].IsFinite() {
			return out
		}
	}

	if iterations <= 0 {
		iterations = 10
	}
	if tolerance <= 0 || !isFiniteFloat32(tolerance) {
		tolerance = 1e-4
	}

	var totalLen float32
	for i := range n - 1 {
		totalLen += out[i+1].Dist(out[i])
	}
	if totalLen < 1e-7 {
		return out
	}

	// Break collinearity singularity if target lies strictly inside reach along
	// the straight chain line so CCD can bend out of the line.
	if n >= 3 && out[0].Dist(target) < totalLen-1e-6 && out[n-1].Dist(target) > tolerance && isChainCollinear(out, target) {
		axis := out[n-1].Sub(out[0])
		if axis.LenSq() < 1e-12 {
			axis = math3d.Vec3Up()
		} else {
			axis = axis.Norm()
		}
		rot := math3d.QuatFromAxisAngle(arbitraryPerpendicular(axis), 0.1)
		pivot := out[1]
		for j := 2; j < n; j++ {
			out[j] = pivot.Add(rot.RotateVec3(out[j].Sub(pivot)))
		}
	}

	for range iterations {
		if out[n-1].Dist(target) <= tolerance {
			break
		}
		for i := n - 2; i >= 0; i-- {
			pivot := out[i]
			toEnd := out[n-1].Sub(pivot)
			toTarget := target.Sub(pivot)
			if toEnd.LenSq() < 1e-12 || toTarget.LenSq() < 1e-12 {
				continue
			}
			fallback := arbitraryPerpendicular(toEnd.Norm())
			rot := quatFromTo(toEnd, toTarget, fallback)
			for j := i + 1; j < n; j++ {
				out[j] = pivot.Add(rot.RotateVec3(out[j].Sub(pivot)))
			}
			if out[n-1].Dist(target) <= tolerance {
				return out
			}
		}
	}

	return out
}

// SolveChainRotations converts solved chain positions into new local joint rotations, the step ChainIK's FABRIK solve takes after it moves the points.
//
// local holds the chain's local transforms from root to tip, and solved holds the solved positions in the space of the root's parent, one per joint. Going from the root, each joint but the tip is turned by the shortest arc that points its bone from where its child now is to the child's solved position, which keeps the joint's twist, and the joints below it are carried along before the next one is turned. The tip's rotation is returned unchanged. The positions are rebuilt with math3d.Transform.Mul, so every joint but the last two must scale its axes alike for them to match a drawn world matrix. Input slices are not mutated; nil is returned when the lengths differ or are zero.
func SolveChainRotations(local []math3d.Transform, solved []math3d.Vec3) []math3d.Quat {
	n := len(local)
	if n == 0 || n != len(solved) {
		return nil
	}
	chain := make([]math3d.Transform, n)
	copy(chain, local)
	rotations := make([]math3d.Quat, n)
	for i := range chain {
		rotations[i] = chain[i].Rot
	}
	world := make([]math3d.Transform, n)
	fk := func(from int) {
		parent := math3d.TransformIdentity()
		if from > 0 {
			parent = world[from-1]
		}
		for j := from; j < n; j++ {
			parent = parent.Mul(chain[j])
			world[j] = parent
		}
	}
	fk(0)
	for i := range world {
		if !world[i].Pos.IsFinite() || !isQuatFinite(world[i].Rot) {
			return rotations
		}
	}
	for i := range n - 1 {
		curDir := world[i+1].Pos.Sub(world[i].Pos)
		wantDir := solved[i+1].Sub(world[i].Pos)
		if curDir.LenSq() < 1e-12 || wantDir.LenSq() < 1e-12 || !wantDir.IsFinite() {
			continue
		}
		parentRot := math3d.QuatIdentity()
		if i > 0 {
			parentRot = world[i-1].Rot
		}
		chain[i].Rot = aimJointLocal(parentRot, chain[i].Rot, curDir, wantDir, arbitraryPerpendicular(curDir.Norm()))
		rotations[i] = chain[i].Rot
		fk(i)
	}
	return rotations
}

// aimJointLocal returns the local rotation that turns a joint, whose parent has world rotation parentRot and whose local rotation is localRot, by the shortest arc from curDir to wantDir in world space (fallback is the half-turn axis when they are opposite). SolveChainRotations and ChainIK's FABRIK and CCD solves share it.
func aimJointLocal(parentRot, localRot math3d.Quat, curDir, wantDir, fallback math3d.Vec3) math3d.Quat {
	deltaWorld := quatFromTo(curDir, wantDir, fallback)
	return parentRot.Inverse().Mul(deltaWorld).Mul(parentRot).Mul(localRot).Norm()
}

func orthogonalToward(v, unitAxis math3d.Vec3) math3d.Vec3 {
	perp := v.Sub(unitAxis.Scale(v.Dot(unitAxis)))
	l := perp.Len()
	if l < 1e-6 {
		return math3d.Vec3{}
	}
	return perp.Scale(1 / l)
}

func arbitraryPerpendicular(unitAxis math3d.Vec3) math3d.Vec3 {
	ref := math3d.Vec3Up()
	if math.Abs(float64(unitAxis.Dot(ref))) > 0.9 {
		ref = math3d.Vec3Right()
	}
	return unitAxis.Cross(ref).Norm()
}

func quatFromTo(from, to, fallbackAxis math3d.Vec3) math3d.Quat {
	a := from.Norm()
	b := to.Norm()
	if a.LenSq() < 1e-12 || b.LenSq() < 1e-12 {
		return math3d.QuatIdentity()
	}
	dot := a.Dot(b)
	c := a.Cross(b)
	if c.LenSq() < 1e-14 {
		if dot >= 0 {
			return math3d.QuatIdentity()
		}
		axis := fallbackAxis
		if axis.LenSq() < 1e-12 || math.Abs(float64(axis.Norm().Dot(a))) > 0.99 {
			axis = arbitraryPerpendicular(a)
		}
		return math3d.QuatFromAxisAngle(axis, math.Pi)
	}
	return math3d.Quat{
		X: c.X,
		Y: c.Y,
		Z: c.Z,
		W: 1 + dot,
	}.Norm()
}

func isChainCollinear(joints []math3d.Vec3, target math3d.Vec3) bool {
	origin := joints[0]
	var axis math3d.Vec3
	for i := 1; i < len(joints); i++ {
		if d := joints[i].Sub(origin); d.LenSq() > 1e-10 {
			axis = d.Norm()
			break
		}
	}
	if axis.LenSq() < 1e-10 {
		return false
	}
	check := func(p math3d.Vec3) bool {
		v := p.Sub(origin)
		perp := v.Sub(axis.Scale(v.Dot(axis)))
		return perp.LenSq() <= 1e-6
	}
	if !check(target) {
		return false
	}
	for i := 1; i < len(joints); i++ {
		if !check(joints[i]) {
			return false
		}
	}
	return true
}
