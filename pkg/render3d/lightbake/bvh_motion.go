package lightbake

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// movingMesh is what rays need of a mesh that moves while the shutter is open: a BVH over its triangles in object space, whose boxes follow the vertices from step to step, so a ray taken to object space at its moment sees boxes as tight as a still mesh's.
type movingMesh struct {
	// first is the index of the mesh's first triangle in rayTracer.tris, which holds the triangle's material and flags and, as its area, the mean over the steps.
	first   int
	corners [][3]uint32
	// frames holds the mesh's transform at each of its steps, or one while it stands still.
	frames []affineFrame
	// nodes is the tree, and order lists its triangles leaf by leaf. boxes replaces the nodes' bounds at each step of the mesh, or at all of them while the vertices do not move.
	nodes []bvhNode
	order []uint32
	boxes [][]math3d.AABB
	// extent is the largest coordinate in boxes.
	extent float32
	// sweep bounds the mesh in world space through the whole shutter.
	sweep math3d.AABB
}

// affineFrame is an affine transform as a rotation after a scale and shear, which interpolates without shrinking what turns.
type affineFrame struct {
	matrix math3d.Mat4
	pos    math3d.Vec3
	rot    math3d.Quat
	shape  math3d.Mat3
}

// at returns the transform between f and b at t.
func (f *affineFrame) at(b *affineFrame, t float32) math3d.Mat4 {
	if f.matrix == b.matrix {
		return f.matrix
	}
	var shape math3d.Mat3
	for i := range shape {
		shape[i] = math3d.Lerp(f.shape[i], b.shape[i], t)
	}
	m := f.rot.Slerp(b.rot, t).ToMat3().Mul(shape)
	p := f.pos.Lerp(b.pos, t)
	return math3d.Mat4{m[0], m[1], m[2], 0, m[3], m[4], m[5], 0, m[6], m[7], m[8], 0, p.X, p.Y, p.Z, 1}
}

// newAffineFrames splits the transforms of poses, which none may mirror against the others. One that flattens the mesh has no rotation of its own and takes its neighbor's.
func newAffineFrames(poses []meshPose) []affineFrame {
	out := make([]affineFrame, len(poses))
	known := make([]bool, len(poses))
	turns := false
	for i := range poses {
		m := poses[i].world
		out[i] = affineFrame{matrix: m, pos: math3d.Vec3{X: m[12], Y: m[13], Z: m[14]}, rot: math3d.QuatIdentity()}
		out[i].rot, known[i] = polarRotation(m.Mat3())
		turns = turns || known[i]
	}
	for i := range out {
		if !known[i] && turns {
			out[i].rot = out[nearestStep(known, i)].rot
		}
		out[i].shape = out[i].rot.ToMat3().Transpose().Mul(out[i].matrix.Mat3())
	}
	return out
}

// polarRotation returns the rotation of m's polar decomposition, that of -m where m mirrors, by Higham's iteration. It reports false for a singular m.
func polarRotation(m math3d.Mat3) (math3d.Quat, bool) {
	var a [9]float64
	var size float64
	for i, v := range m {
		a[i] = float64(v)
		size = max(size, math.Abs(a[i]))
	}
	if !(size > 0) || math.IsInf(size, 0) {
		return math3d.QuatIdentity(), false
	}
	for i := range a {
		a[i] /= size
	}
	for range 64 {
		cof, det := cofactors(&a)
		if !(math.Abs(det) > 1e-18) {
			return math3d.QuatIdentity(), false
		}
		var change float64
		for i := range a {
			v := 0.5 * (a[i] + cof[i]/det)
			change = max(change, math.Abs(v-a[i]))
			a[i] = v
		}
		if change < 1e-12 {
			break
		}
	}
	sign := 1.0
	if _, det := cofactors(&a); det < 0 {
		sign = -1
	}
	var r math3d.Mat3
	for i := range r {
		r[i] = float32(sign * a[i])
	}
	return math3d.QuatFromMat3(r), true
}

// cofactors returns the cofactor matrix of column-major a, which over the determinant is the transpose of its inverse, and the determinant.
func cofactors(a *[9]float64) (c [9]float64, det float64) {
	c = [9]float64{
		a[4]*a[8] - a[5]*a[7], a[5]*a[6] - a[3]*a[8], a[3]*a[7] - a[4]*a[6],
		a[2]*a[7] - a[1]*a[8], a[0]*a[8] - a[2]*a[6], a[1]*a[6] - a[0]*a[7],
		a[1]*a[5] - a[2]*a[4], a[2]*a[3] - a[0]*a[5], a[0]*a[4] - a[1]*a[3],
	}
	return c, a[0]*c[0] + a[1]*c[1] + a[2]*c[2]
}

// invertAffine returns the inverse of affine m and the matrix that takes its normals to world space, in double precision so small scales survive. It reports false for a singular m.
func invertAffine(m *math3d.Mat4) (inv math3d.Mat4, normals math3d.Mat3, ok bool) {
	a := [9]float64{float64(m[0]), float64(m[1]), float64(m[2]), float64(m[4]), float64(m[5]), float64(m[6]), float64(m[8]), float64(m[9]), float64(m[10])}
	c, det := cofactors(&a)
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return inv, normals, false
	}
	for i := range c {
		c[i] /= det
		normals[i] = float32(c[i])
		if !isFinite32(normals[i]) {
			return inv, normals, false
		}
	}
	x, y, z := float64(m[12]), float64(m[13]), float64(m[14])
	return math3d.Mat4{
		normals[0], normals[3], normals[6], 0,
		normals[1], normals[4], normals[7], 0,
		normals[2], normals[5], normals[8], 0,
		float32(-(c[0]*x + c[1]*y + c[2]*z)), float32(-(c[3]*x + c[4]*y + c[5]*z)), float32(-(c[6]*x + c[7]*y + c[8]*z)), 1,
	}, normals, true
}

// build prepares mm to be traced as m, whose first triangle is first, and calls emit for each of its triangles as forEachWorldTriangle does, degenerate ones included, since they may open up later.
func (mm *meshMotion) build(first int, m render3d.Mesh, mirrored bool, emit func(t int, idx [3]uint32, tri bvhTriangle)) {
	mm.movingMesh = movingMesh{first: first}
	count := len(m.Positions) / 3
	if len(m.Indices) > 0 {
		count = len(m.Indices) / 3
	}
	mm.corners = make([][3]uint32, count)
	for t := range mm.corners {
		idx := [3]uint32{uint32(t * 3), uint32(t*3 + 1), uint32(t*3 + 2)}
		if len(m.Indices) > 0 {
			idx = [3]uint32(m.Indices[t*3 : t*3+3])
		}
		if mirrored {
			idx[1], idx[2] = idx[2], idx[1]
		}
		mm.corners[t] = idx
	}

	still, deforms := true, false
	for k := range mm.poses {
		still = still && mm.poses[k].world == mm.poses[0].world
		deforms = deforms || (len(m.Positions) > 0 && &mm.poses[k].positions[0] != &mm.poses[0].positions[0])
	}
	if still {
		mm.frames = newAffineFrames(mm.poses[:1])
	} else {
		mm.frames = newAffineFrames(mm.poses)
	}
	mm.buildTree(deforms)
	mm.sweep = mm.sweptBounds()

	areas := make([]float32, count)
	for k := range mm.poses {
		p := &mm.poses[k]
		for t, idx := range mm.corners {
			p0 := p.world.TransformPoint(p.positions[idx[0]])
			e1 := p.world.TransformPoint(p.positions[idx[1]]).Sub(p0)
			e2 := p.world.TransformPoint(p.positions[idx[2]]).Sub(p0)
			if a := 0.5 * e1.Cross(e2).Len(); isFinite32(a) {
				areas[t] += a / float32(len(mm.poses))
			}
		}
	}
	hasUV0 := len(m.UVs) == len(m.Positions)
	for t, idx := range mm.corners {
		tri := bvhTriangle{area: areas[t], bounds: mm.sweep}
		if hasUV0 {
			tri.uv0, tri.uv1, tri.uv2 = m.UVs[idx[0]], m.UVs[idx[1]], m.UVs[idx[2]]
		}
		emit(t, idx, tri)
	}
}

// fit returns the bounds of mm's nodes with its vertices at positions.
func (mm *movingMesh) fit(positions []math3d.Vec3) []math3d.AABB {
	boxes := make([]math3d.AABB, len(mm.nodes))
	// Children come after their parent.
	for i := len(mm.nodes) - 1; i >= 0; i-- {
		n := &mm.nodes[i]
		box := math3d.AABBEmpty()
		if n.triCount == 0 {
			box = boxes[n.leftFirst].Union(boxes[n.leftFirst+1])
		}
		for j := range n.triCount {
			for _, v := range mm.corners[mm.order[n.leftFirst+j]] {
				box = box.ExpandPoint(positions[v])
			}
		}
		boxes[i] = box
	}
	return boxes
}

// buildTree builds the object-space tree over the middle pose and fits its boxes to every pose of a mesh that deforms.
func (mm *meshMotion) buildTree(deforms bool) {
	positions := mm.poses[len(mm.poses)/2].positions
	tris := make([]bvhTriangle, len(mm.corners))
	for t, idx := range mm.corners {
		p0, p1, p2 := positions[idx[0]], positions[idx[1]], positions[idx[2]]
		tris[t] = bvhTriangle{bounds: math3d.AABBEmpty().ExpandPoint(p0).ExpandPoint(p1).ExpandPoint(p2), centroid: p0.Add(p1).Add(p2).Scale(1.0 / 3.0), origIdx: t}
	}
	tree := buildBVH(tris)
	mm.nodes = tree.nodes
	mm.order = make([]uint32, len(tris))
	for i := range tree.leafTris {
		mm.order[i] = uint32(tree.leafTris[i].origIdx)
	}
	if len(mm.nodes) == 0 {
		return
	}
	poses := mm.poses[:1]
	if deforms {
		poses = mm.poses
	}
	for k := range poses {
		boxes := mm.fit(poses[k].positions)
		mm.boxes = append(mm.boxes, boxes)
		for _, p := range [2]math3d.Vec3{boxes[0].Min, boxes[0].Max} {
			mm.extent = max(mm.extent, maxAbs(p))
		}
	}
}

func maxAbs(v math3d.Vec3) float32 {
	return max(abs32(v.X), abs32(v.Y), abs32(v.Z))
}

// sweptBounds bounds in world space everywhere the mesh goes. Between two steps a corner of its box moves on a curve that strays from the straight line between its ends by at most an eighth of its largest acceleration. With R the rotation, turning by an angle a, and y the corner after the scale and shear, whose speed and acceleration come from the linear changes of the corner and of the shape, that is at most a²|y| + 2a·speed(y) + acceleration(y).
func (mm *movingMesh) sweptBounds() math3d.AABB {
	out := math3d.AABBEmpty()
	if len(mm.nodes) == 0 {
		return out
	}
	at := func(k int) (*affineFrame, [8]math3d.Vec3) {
		b := mm.boxes[min(k, len(mm.boxes)-1)][0]
		var c [8]math3d.Vec3
		for i := range c {
			c[i] = b.Min
			if i&1 != 0 {
				c[i].X = b.Max.X
			}
			if i&2 != 0 {
				c[i].Y = b.Max.Y
			}
			if i&4 != 0 {
				c[i].Z = b.Max.Z
			}
		}
		return &mm.frames[min(k, len(mm.frames)-1)], c
	}
	steps := max(len(mm.frames), len(mm.boxes))
	a, ca := at(0)
	for k := range steps {
		b, cb := at(k)
		angle := float64(a.rot.AngleTo(b.rot))
		var change math3d.Mat3
		for i := range change {
			change[i] = b.shape[i] - a.shape[i]
		}
		var stray float64
		box := math3d.AABBEmpty()
		for i := range ca {
			box = box.ExpandPoint(a.matrix.TransformPoint(ca[i])).ExpandPoint(b.matrix.TransformPoint(cb[i]))
			move := cb[i].Sub(ca[i])
			// y is bilinear in the shape and the corner, so it stays among the four products of their ends.
			reach := max(a.shape.MulVec3(ca[i]).Len(), a.shape.MulVec3(cb[i]).Len(), b.shape.MulVec3(ca[i]).Len(), b.shape.MulVec3(cb[i]).Len())
			speed := max(change.MulVec3(ca[i]).Len(), change.MulVec3(cb[i]).Len()) + max(a.shape.MulVec3(move).Len(), b.shape.MulVec3(move).Len())
			stray = max(stray, angle*angle*float64(reach)+2*angle*float64(speed)+2*float64(change.MulVec3(move).Len()))
		}
		pad := float32(stray/8*1.01) + 1e-5*max(maxAbs(box.Min), maxAbs(box.Max))
		p := math3d.Vec3{X: pad, Y: pad, Z: pad}
		out = out.Union(math3d.AABB{Min: box.Min.Sub(p), Max: box.Max.Add(p)})
		a, ca = b, cb
	}
	return out
}

// tracerMotion lets a rayTracer see its scene at one moment of the shutter at a time. The fields above now are shared by the workers' copies, each of which has its own moment.
type tracerMotion struct {
	*sceneMotion
	tris []bvhTriangle
	// moving holds the meshes that move, and byMesh each mesh's index in it, or -1.
	moving []*meshMotion
	byMesh []int
	// still holds the triangles of the other meshes, and top the swept bounds of the moving ones.
	still, top *BVH

	now   float32
	stamp uint64
	poses []momentPose
	// decalsNow holds the decals that change, at now.
	decalsNow []cameraDecal
	lens      cameraLens
	// last is the triangle made last, which a hit usually needs again, as of lastStamp.
	last      *bvhTriangle
	lastStamp uint64
}

// momentPose is a moving mesh at the moment its stamp stands for.
type momentPose struct {
	stamp   uint64
	present bool
	// flat marks a transform without an inverse, such as a scale of 0 along one axis, whose rays stay in world space and see the boxes transformed instead.
	flat bool
	// a and b are the mesh's poses before and after the moment, and f how far it is from a to b.
	a, b       *meshPose
	boxA, boxB []math3d.AABB
	f          float32
	world, inv math3d.Mat4
	normals    math3d.Mat3
	// reach is the largest coordinate that goes into taking a ray to object space, but for its origin.
	reach float32
	// normalMatrix is where the shading of a triplanar material reads normals, nil for others.
	normalMatrix *[9]float32
}

// newTracerMotion returns the motion of the scene whose triangles are tris and whose tree over all that stands still is still, or nil without any.
func newTracerMotion(m *sceneMotion, tris []bvhTriangle, still *BVH) *tracerMotion {
	if m == nil {
		return nil
	}
	tm := &tracerMotion{sceneMotion: m, tris: tris, still: still, byMesh: make([]int, len(m.meshes))}
	var bounds []bvhTriangle
	for i, mm := range m.meshes {
		tm.byMesh[i] = -1
		if mm == nil || len(mm.nodes) == 0 {
			continue
		}
		tm.byMesh[i] = len(tm.moving)
		bounds = append(bounds, bvhTriangle{bounds: mm.sweep, centroid: mm.sweep.Center(), origIdx: len(tm.moving)})
		tm.moving = append(tm.moving, mm)
		first := &tris[mm.first]
		still.shadowFlagged = still.shadowFlagged || first.noShadow || first.shadowOnly || first.hidden != 0
	}
	tm.top = buildBVH(bounds)
	return tm
}

// mesh returns the motion of mesh i, or nil when it stands still.
func (m *sceneMotion) mesh(i int) *meshMotion {
	if m == nil || i >= len(m.meshes) {
		return nil
	}
	return m.meshes[i]
}

// stillTriangles returns those of tris whose mesh stands still.
func (m *sceneMotion) stillTriangles(tris []bvhTriangle) []bvhTriangle {
	if m == nil {
		return tris
	}
	out := make([]bvhTriangle, 0, len(tris))
	for i := range tris {
		if m.meshes[tris[i].matIdx] == nil {
			out = append(out, tris[i])
		}
	}
	return out
}

// forWorker returns the tracer one goroutine renders with: rt itself, or a copy with a moment of its own for a scene that moves.
func (rt *rayTracer) forWorker() *rayTracer {
	if rt.motion == nil {
		return rt
	}
	w := *rt
	tm := *rt.motion
	w.motion = &tm
	tm.poses = make([]momentPose, len(tm.moving))
	bvh := *rt.bvh
	bvh.motion = &tm
	w.bvh = &bvh
	if tm.cams != nil && bvh.alpha != nil {
		// Shader graphs may cut holes by where the camera is.
		alpha, still := *bvh.alpha, *tm.still
		bvh.alpha, still.alpha = &alpha, &alpha
		tm.still = &still
	}
	w.lights = append([]StaticLight(nil), rt.lights...)
	w.spotCookies = append([]*spotCookie(nil), rt.spotCookies...)
	for _, l := range tm.lights {
		if l.light < len(w.spotCookies) && w.spotCookies[l.light] != nil {
			sc := *w.spotCookies[l.light]
			w.spotCookies[l.light] = &sc
		}
	}
	w.environment = rt.environment.forWorker()
	tm.decalsNow = make([]cameraDecal, len(tm.decals))
	now := make(map[*cameraDecal]*cameraDecal, len(tm.decals))
	for i := range tm.decals {
		now[tm.decals[i].decal] = &tm.decalsNow[i]
	}
	w.maps = append([]*cameraMaps(nil), rt.maps...)
	for i, cm := range w.maps {
		if cm == nil {
			continue
		}
		moving := tm.byMesh[i]
		turns := moving >= 0 && cm.triplanar
		if !turns && (len(cm.decals) == 0 || len(now) == 0) {
			continue
		}
		own := *cm
		own.decals = append([]*cameraDecal(nil), cm.decals...)
		for j, d := range own.decals {
			if n := now[d]; n != nil {
				own.decals[j] = n
			}
		}
		w.maps[i] = &own
		if turns {
			tm.poses[moving].normalMatrix = &own.normalMatrix
		}
	}
	if rt.vis != nil && rt.vis.with != nil {
		// The two renders of a shadow catcher see the same moment.
		vis := *rt.vis
		vis.with, vis.without = rt.vis.with.forWorker(), rt.vis.without.forWorker()
		alone := *vis.without.vis
		alone.whole = w.bvh
		vis.without.vis, w.vis = &alone, &vis
	}
	return &w
}

// lightTree builds the tree of the lights that stay as they are. The bounds of one that moves would hold for a single moment, so it goes beside the distant lights, which every shaded point samples.
func (tm *tracerMotion) lightTree(lights []StaticLight, links *lightLinks) *lightTree {
	if tm == nil || len(tm.lights) == 0 {
		return buildLightTree(lights, links)
	}
	still := slices.Clone(lights)
	for _, l := range tm.lights {
		// The tree leaves out dark lights.
		still[l.light].Intensity = 0
	}
	tree := buildLightTree(still, links)
	if tree == nil {
		return nil
	}
	for _, l := range tm.lights {
		if lights[l.light].Kind == LightDirectional {
			continue
		}
		tree.distant = append(tree.distant, l.light)
		tree.hasExtentLights = tree.hasExtentLights || slices.ContainsFunc(l.steps, func(s posedLight) bool { return s.hasExtent() })
	}
	return tree
}

// sceneBounds returns the box of every triangle, through the whole shutter for those that move, and false when there are none.
func (rt *rayTracer) sceneBounds() (math3d.AABB, bool) {
	box, ok := math3d.AABBEmpty(), false
	if len(rt.bvh.nodes) > 0 {
		box, ok = rt.bvh.nodes[0].bounds, true
	}
	if rt.motion != nil && len(rt.motion.top.nodes) > 0 {
		box, ok = box.Union(rt.motion.top.nodes[0].bounds), true
	}
	return box, ok
}

// movesLight reports whether light i changes while the shutter is open.
func (tm *tracerMotion) movesLight(i int) bool {
	return tm != nil && slices.ContainsFunc(tm.lights, func(l lightMotion) bool { return l.light == i })
}

// growsLights reports whether some point or spot light has a Radius at any step.
func (tm *tracerMotion) growsLights() bool {
	if tm == nil {
		return false
	}
	return slices.ContainsFunc(tm.lights, func(l lightMotion) bool {
		return slices.ContainsFunc(l.steps, func(at posedLight) bool { return at.isSphere() })
	})
}

// segment returns the steps around now among n, and how far now is from the first to the second.
func (tm *tracerMotion) segment(now float32, n int) (a, b int, f float32) {
	a = min(int(now), n-2)
	if a < 0 {
		return 0, 0, 0
	}
	return a, a + 1, min(now-float32(a), 1)
}

// moveTo is tracerMotion.moveTo for rt and the tracers its ray flags add.
func (rt *rayTracer) moveTo(time float32, inv math3d.Mat4, lens *cameraLens, opts *CameraRenderOptions) (math3d.Mat4, *cameraLens) {
	if rt.vis != nil && rt.vis.with != nil {
		for _, c := range [2]*rayTracer{rt.vis.with, rt.vis.without} {
			c.motion.moveTo(c, time, inv, lens, opts)
		}
	}
	return rt.motion.moveTo(rt, time, inv, lens, opts)
}

// moveTo moves everything rt sees to time, in [0, 1) through the shutter, and returns the primary rays' matrix and lens then, which are inv and lens while the camera stands still.
func (tm *tracerMotion) moveTo(rt *rayTracer, time float32, inv math3d.Mat4, lens *cameraLens, opts *CameraRenderOptions) (math3d.Mat4, *cameraLens) {
	tm.stamp++
	tm.now = time * float32(tm.steps-1)
	a, b, f := tm.segment(tm.now, tm.steps)
	for i := range tm.lights {
		l := &tm.lights[i]
		at := lerpLight(&l.steps[a], &l.steps[b], f)
		rt.lights[l.light] = at
		rt.environment.movePortal(rt.lights, l.light)
		if l.light < len(rt.spotCookies) && rt.spotCookies[l.light] != nil {
			rt.spotCookies[l.light].vp = render3d.SpotCookieViewProj(render3d.SpotLight{Position: at.Position, Direction: at.Direction, Up: at.Up, OuterConeAngle: at.OuterConeAngle, Range: at.Range})
			rt.spotCookies[l.light].pos, rt.spotCookies[l.light].invRot = at.Position, pointCookieInvRot(at.Rotation)
		}
	}
	for i := range tm.decals {
		d := &tm.decals[i]
		tm.decalsNow[i] = lerpDecal(d.steps[a], d.steps[b], f)
	}
	if tm.cams == nil {
		return inv, lens
	}
	cam := tm.cams[a].Lerp(&tm.cams[b], f)
	if m, ok := cam.ViewProj().Inverse(); ok {
		inv = m
	}
	tm.lens = newCameraLens(&cam, inv, *opts)
	rt.cameraPos, rt.viewMatrix = cam.Pos, cam.ViewMatrix()
	if a := rt.bvh.alpha; a != nil {
		a.camPos, a.viewMat = rt.cameraPos, rt.viewMatrix
	}
	if rt.rec != nil {
		rt.rec.moved, rt.rec.eye, rt.rec.forward = true, cam.Pos, cam.Forward()
	}
	return inv, &tm.lens
}

// pose returns moving mesh i at the current moment.
func (tm *tracerMotion) pose(i int) *momentPose {
	p := &tm.poses[i]
	if p.stamp == tm.stamp {
		return p
	}
	p.stamp = tm.stamp
	mm := tm.moving[i]
	// A mesh that some steps lack comes and goes halfway to the first of them.
	p.present = (mm.from == 0 || tm.now >= float32(mm.from)-0.5) && (mm.to == tm.steps-1 || tm.now < float32(mm.to)+0.5)
	if !p.present {
		return p
	}
	a, b, f := tm.segment(math3d.Clamp(tm.now-float32(mm.from), 0, float32(mm.to-mm.from)), len(mm.poses))
	p.a, p.b, p.f = &mm.poses[a], &mm.poses[b], f
	if p.a.sharesVertices(p.b) {
		// Between equal vertices interpolation would only round.
		p.f = 0
	}
	p.boxA, p.boxB = mm.boxes[min(a, len(mm.boxes)-1)], mm.boxes[min(b, len(mm.boxes)-1)]
	p.world = mm.frames[min(a, len(mm.frames)-1)].at(&mm.frames[min(b, len(mm.frames)-1)], f)
	var ok bool
	if p.inv, p.normals, ok = invertAffine(&p.world); !ok {
		p.inv, p.normals = math3d.Mat4{}, math3d.Mat3Identity()
	}
	p.flat = !ok
	p.reach = mm.extent + maxAbs(math3d.Vec3{X: p.inv[12], Y: p.inv[13], Z: p.inv[14]})
	if p.flat {
		p.reach = max(maxAbs(mm.sweep.Min), maxAbs(mm.sweep.Max))
	}
	if p.normalMatrix != nil {
		*p.normalMatrix = p.normals
	}
	return p
}

// sharesVertices reports whether p and q hold the same arrays, as the poses of a mesh that does not deform do.
func (p *meshPose) sharesVertices(q *meshPose) bool {
	return sameArray(p.positions, q.positions) && sameArray(p.normals, q.normals) && sameArray(p.tangents, q.tangents)
}

func sameArray[T any](a, b []T) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// rayView says which triangles a ray sees.
type rayView uint8

const (
	// viewCamera is that of BVH.Intersect.
	viewCamera rayView = iota
	// viewShadow is that of BVH.intersectShadow.
	viewShadow
	// viewAny is viewShadow, content with any triangle.
	viewAny
	// viewInside is that of BVH.intersectMat.
	viewInside
)

// sees reports whether view stops at triangle t, all triangles of a mesh being alike in this.
func (view rayView) sees(t *bvhTriangle, throughEffects bool) bool {
	switch view {
	case viewCamera:
		return !t.shadowOnly && !(t.effect && throughEffects)
	case viewInside:
		return !t.effect && !t.shadowOnly
	default:
		return !t.effect && !t.noShadow
	}
}

// movingHit is where a ray meets triangle tri, an index into tracerMotion.tris, of moving mesh i.
type movingHit struct {
	t, u, v float32
	i, tri  int
	back    bool
}

// trace finds the closest triangle of the moving meshes view sees along ray within [tMin, tMax], or any for viewAny.
func (tm *tracerMotion) trace(ray Ray, tMin, tMax float32, view rayView) (best movingHit, found bool) {
	if len(tm.top.nodes) == 0 {
		return best, false
	}
	invDir := invRayDir(ray.Dir)
	var stack [64]int
	sp := 1
	for sp > 0 {
		sp--
		n := &tm.top.nodes[stack[sp]]
		if _, ok := intersectAABB(n.bounds, ray.Origin, invDir, tMin, tMax); !ok {
			continue
		}
		if n.triCount == 0 {
			stack[sp], stack[sp+1] = int(n.leftFirst)+1, int(n.leftFirst)
			sp += 2
			continue
		}
		for j := range n.triCount {
			i := tm.top.leafTris[n.leftFirst+j].origIdx
			if !view.sees(&tm.tris[tm.moving[i].first], tm.still.seeThroughEffects) {
				continue
			}
			if hit, ok := tm.traceMesh(i, ray, tMin, tMax, view, -1, 0, nil); ok {
				if view == viewAny {
					return hit, true
				}
				best, found, tMax = hit, true, hit.t
			}
		}
	}
	return best, found
}

// visit calls visit for every triangle of the moving meshes wanted, which gets a mesh's first triangle, that ray meets within [tMin, tMax], those it passes through by their alpha included. Each call returns the distance to go on to. bothSides also meets the back faces of single-sided triangles.
func (tm *tracerMotion) visit(ray Ray, tMin, tMax float32, bothSides bool, wanted func(t *bvhTriangle) bool, visit func(t *bvhTriangle, d, u, v float32) float32) {
	if len(tm.top.nodes) == 0 {
		return
	}
	view := viewCamera
	if bothSides {
		view = viewInside
	}
	on := func(t *bvhTriangle, d, u, v float32) float32 {
		tMax = visit(t, d, u, v)
		return tMax
	}
	invDir := invRayDir(ray.Dir)
	var stack [64]int
	sp := 1
	for sp > 0 {
		sp--
		n := &tm.top.nodes[stack[sp]]
		if _, ok := intersectAABB(n.bounds, ray.Origin, invDir, tMin, tMax); !ok {
			continue
		}
		if n.triCount == 0 {
			stack[sp], stack[sp+1] = int(n.leftFirst)+1, int(n.leftFirst)
			sp += 2
			continue
		}
		for j := range n.triCount {
			i := tm.top.leafTris[n.leftFirst+j].origIdx
			if wanted == nil || wanted(&tm.tris[tm.moving[i].first]) {
				tm.traceMesh(i, ray, tMin, tMax, view, -1, -1, on)
			}
		}
	}
}

// traceMesh is trace for moving mesh i alone. For viewInside it tests both faces of every triangle but skip, and passes front ones nearer than frontSkip. With visit set it finds none, but calls it for every triangle ray meets, alpha aside, and goes on to the distance it returns.
func (tm *tracerMotion) traceMesh(i int, ray Ray, tMin, tMax float32, view rayView, skip int, frontSkip float32, visit func(t *bvhTriangle, d, u, v float32) float32) (best movingHit, found bool) {
	p := tm.pose(i)
	if !p.present {
		return best, false
	}
	mm := tm.moving[i]
	alpha := tm.still.alpha
	if !tm.tris[mm.first].alphaTested {
		alpha = nil
	}
	origin, dir := ray.Origin, ray.Dir
	if !p.flat {
		origin, dir = p.inv.TransformPoint(origin), p.inv.TransformDir(dir)
	}
	invDir := invRayDir(dir)
	// The boxes grow by what rounding may move the ray in object space, or it would slip through at their edges.
	e := 4e-6 * (p.reach + maxAbs(origin))
	pad := math3d.Vec3{X: e, Y: e, Z: e}
	enter := func(n int) (float32, bool) {
		box := p.boxA[n]
		if b := &p.boxB[n]; &p.boxA[0] != &p.boxB[0] {
			box.Min, box.Max = box.Min.Lerp(b.Min, p.f), box.Max.Lerp(b.Max, p.f)
		}
		if p.flat {
			box = box.Transform(p.world)
		}
		box.Min, box.Max = box.Min.Sub(pad), box.Max.Add(pad)
		return intersectAABB(box, origin, invDir, tMin, tMax)
	}
	if _, ok := enter(0); !ok {
		return best, false
	}
	var tri bvhTriangle
	tri.doubleSided = tm.tris[mm.first].doubleSided
	var stack [64]int
	sp := 1
	for sp > 0 {
		sp--
		n := &mm.nodes[stack[sp]]
		if n.triCount == 0 {
			l, r := int(n.leftFirst), int(n.leftFirst)+1
			tl, okL := enter(l)
			tr, okR := enter(r)
			if okL && okR && tl < tr {
				l, r = r, l
			}
			if okL && okR {
				stack[sp], stack[sp+1] = l, r
				sp += 2
			} else if okL || okR {
				if okR {
					l = r
				}
				stack[sp] = l
				sp++
			}
			continue
		}
		for j := range n.triCount {
			t := int(mm.order[n.leftFirst+j])
			at := mm.first + t
			if at == skip {
				continue
			}
			p.corners(mm.corners[t], &tri)
			var hit movingHit
			var ok bool
			if view == viewInside {
				var det float32
				hit.t, hit.u, hit.v, det, ok = intersectTriangleDoubleSided(&tri, ray, tMin, tMax)
				hit.back = det < 0
				ok = ok && !(det > 0 && hit.t <= frontSkip)
			} else {
				hit.t, hit.u, hit.v, ok = intersectTriangle(&tri, ray, tMin, tMax)
			}
			// A still mesh leaves out triangles this small.
			if !ok || degenerate(tri.e1, tri.e2, tri.e1.Cross(tri.e2).Len()) {
				continue
			}
			if visit != nil {
				tMax = visit(tm.triangle(at), hit.t, hit.u, hit.v)
				continue
			}
			if alpha != nil {
				t := &tm.tris[at]
				if cm := alpha.maps[t.matIdx]; cm != nil && cm.shaderGraph != nil {
					// Only shader graphs read where the triangle is.
					t = tm.triangle(at)
				}
				if alpha.passes(t, ray, hit.u, hit.v) {
					continue
				}
			}
			hit.i, hit.tri = i, at
			best, found, tMax = hit, true, hit.t
			if view == viewAny {
				return best, true
			}
		}
	}
	return best, found
}

// vertex returns vertex i of the mesh in world space.
func (p *momentPose) vertex(i uint32) math3d.Vec3 {
	v := p.a.positions[i]
	if p.f != 0 {
		v = v.Lerp(p.b.positions[i], p.f)
	}
	return p.world.TransformPoint(v)
}

// corners sets t's vertices to those of idx.
func (p *momentPose) corners(idx [3]uint32, t *bvhTriangle) {
	t.v0 = p.vertex(idx[0])
	t.e1, t.e2 = p.vertex(idx[1]).Sub(t.v0), p.vertex(idx[2]).Sub(t.v0)
	t.minDet = leastDet(t.e1, t.e2)
}

// triangle returns tris[i] as it is now. It is never written again, so it outlives the moment.
func (tm *tracerMotion) triangle(i int) *bvhTriangle {
	t := &tm.tris[i]
	m := tm.byMesh[t.matIdx]
	if m < 0 {
		return t
	}
	if tm.last != nil && tm.lastStamp == tm.stamp && tm.last.origIdx == i {
		return tm.last
	}
	out := *t
	out.area, out.faceNormal = 0, math3d.Vec3{}
	mm, p := tm.moving[m], tm.pose(m)
	if p.present {
		idx := mm.corners[i-mm.first]
		p.corners(idx, &out)
		cross := out.e1.Cross(out.e2)
		if l := cross.Len(); !degenerate(out.e1, out.e2, l) && isFinite32(l) {
			out.area, out.faceNormal = 0.5*l, cross.Scale(1/l)
		}
		out.n0, out.n1, out.n2 = out.faceNormal, out.faceNormal, out.faceNormal
		if len(p.a.normals) == len(p.a.positions) {
			out.n0, out.n1, out.n2 = p.normal(idx[0]), p.normal(idx[1]), p.normal(idx[2])
		}
	}
	tm.last, tm.lastStamp = &out, tm.stamp
	return &out
}

// normal returns the world normal of vertex i, as forEachWorldTriangle makes it.
func (p *momentPose) normal(i uint32) math3d.Vec3 {
	n := p.a.normals[i]
	if p.f != 0 {
		n = n.Lerp(p.b.normals[i], p.f)
	}
	n = p.normals.MulVec3(n)
	if l := n.Len(); l > 1e-8 {
		return n.Scale(1 / l)
	}
	return math3d.Vec3{Y: 1}
}

// triangle returns triangle i of the scene, where it is at the moment the path sees.
func (rt *rayTracer) triangle(i int) *bvhTriangle {
	if rt.motion == nil {
		return &rt.tris[i]
	}
	return rt.motion.triangle(i)
}

// cornerTangents returns the world tangents of triangle i's corners, which there must be, at the moment the path sees.
func (rt *rayTracer) cornerTangents(i int) *[3]math3d.Vec4 {
	if rt.motion == nil {
		return &rt.triData.tangents[i]
	}
	return rt.motion.tangents(i, &rt.triData.tangents[i], rt.mapsFor(rt.tris[i].matIdx))
}

// tangents returns first, the tangents of tris[i]'s corners at the mesh's first step, as they are now. Their handedness stays, since a moving mesh never turns inside out.
func (tm *tracerMotion) tangents(i int, first *[3]math3d.Vec4, cm *cameraMaps) *[3]math3d.Vec4 {
	m := tm.byMesh[tm.tris[i].matIdx]
	if m < 0 {
		return first
	}
	mm, p := tm.moving[m], tm.pose(m)
	if !p.present || cm == nil || len(p.a.tangents) != len(p.a.positions) {
		return first
	}
	sign := float32(1)
	if cm.flipsU {
		sign = -1
	}
	var out [3]math3d.Vec4
	for k, v := range mm.corners[i-mm.first] {
		a, b := p.a.tangents[v], p.b.tangents[v]
		d := p.world.TransformDir(a.XYZ().Lerp(b.XYZ(), p.f).Scale(sign))
		out[k] = math3d.Vec4{X: d.X, Y: d.Y, Z: d.Z, W: first[k].W}
	}
	return &out
}

// emitterScale returns what the density of light sampling's points on emissive triangle tri gains from its size now: the triangles are chosen by their mean areas, and the points spread over the current one. It is 0 for a triangle light sampling never picks.
func (tm *tracerMotion) emitterScale(tri *bvhTriangle) float32 {
	mean := tm.tris[tri.origIdx].area
	if !(mean > 1e-8) {
		return 0
	}
	return mean / tri.area
}

// intersect is BVH.intersect for a scene that moves.
func (tm *tracerMotion) intersect(ray Ray, tMin, tMax float32, view rayView) (Hit, bool) {
	hit, ok := tm.still.intersect(ray, tMin, tMax, view == viewShadow)
	if ok {
		tMax = hit.T
	}
	if h, found := tm.trace(ray, tMin, tMax, view); found {
		return tm.triangle(h.tri).surfaceHit(ray, h.t, h.u, h.v), true
	}
	return hit, ok
}

// intersectMesh is BVH.intersectMat for a scene that moves.
func (tm *tracerMotion) intersectMesh(ray Ray, tMin, tMax float32, mesh, skip int, frontSkip float32) (Hit, bool, bool) {
	i := tm.byMesh[mesh]
	if i < 0 {
		return tm.still.intersectMat(ray, tMin, tMax, mesh, skip, frontSkip)
	}
	if !viewInside.sees(&tm.tris[tm.moving[i].first], true) {
		return Hit{}, false, false
	}
	h, ok := tm.traceMesh(i, ray, tMin, tMax, viewInside, skip, frontSkip, nil)
	if !ok {
		return Hit{}, false, false
	}
	// The hit keeps its outward normals, which surfaceHit turns toward a ray that hits a double-sided triangle.
	t := *tm.triangle(h.tri)
	t.doubleSided = false
	return t.surfaceHit(ray, h.t, h.u, h.v), h.back, true
}

// occluded is BVH.Occluded for a scene that moves.
func (tm *tracerMotion) occluded(ray Ray, tMin, tMax float32) bool {
	if tm.still.Occluded(ray, tMin, tMax) {
		return true
	}
	_, found := tm.trace(ray, tMin, tMax, viewAny)
	return found
}
