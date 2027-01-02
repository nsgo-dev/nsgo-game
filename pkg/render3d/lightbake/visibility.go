package lightbake

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// drawableRays returns the ray flags of a drawable, its castShadow mapped onto them: off hides it from shadow rays and only from every other kind.
func drawableRays(d *scenemodel.Drawable) scenemodel.RayFlags {
	f := d.Rays
	if !d.Shadow.CastsShadow() {
		f.Hidden |= scenemodel.RayShadow
	}
	if !d.Shadow.DrawsMain() {
		f.Hidden |= scenemodel.RayPaths
	}
	return f
}

// setRays applies its mesh's ray flags to t. A triangle hidden from every ray that carries light to the camera is a shadowOnly one, which the GPU can skip as well.
func (t *bvhTriangle) setRays(f scenemodel.RayFlags) {
	t.hidden = f.Hidden
	t.noShadow = t.noShadow || f.Hidden&scenemodel.RayShadow != 0
	t.shadowOnly = t.shadowOnly || f.Hidden&scenemodel.RayPaths == scenemodel.RayPaths
}

// hides reports whether path rays of the given kind pass through t when they come along dir.
func (t *bvhTriangle) hides(kind scenemodel.RayKinds, dir math3d.Vec3) bool {
	return t.hidden&kind != 0 || (t.cullCamera && kind == scenemodel.RayCamera && t.faceNormal.Dot(dir) > 0)
}

// visibility holds what RenderCamera's per-object ray flags change. A tracer has none (nil) when no object sets any and the camera sees what every other ray does, so such a render runs the code it always did.
type visibility struct {
	// partial is the kinds of path rays that some triangle other path rays hit is hidden from; those are traced on the host, which alone tests the masks.
	partial scenemodel.RayKinds
	// strays reports whether an emissive surface casts no shadow, so rays that see it as light sampling does must look for it separately.
	strays bool
	// meshes holds the flags of each mesh, indexed like the materials.
	meshes []scenemodel.RayFlags
	// film reports whether some mesh is a holdout or a shadow catcher, and alpha receives the alpha of each pixel then.
	film  bool
	alpha []float32
	// with and without light shadow catchers in the whole scene and in one where only the catchers block or reflect light, both without a film; nil when the scene has no catcher.
	with, without *rayTracer
	// whole is the BVH of the whole scene in the vis of without, nil elsewhere, and scene names the object of each mesh; see ownBody.
	whole *BVH
	scene *Scene
}

// newVisibility returns what the ray flags of scene's meshes change for rt, or nil when none is set.
func (rt *rayTracer) newVisibility(scene *Scene) (*visibility, error) {
	vis := &visibility{meshes: make([]scenemodel.RayFlags, len(scene.Meshes)), scene: scene}
	flagged, catchers := false, false
	for i := range scene.Meshes {
		m := &scene.Meshes[i]
		if m.rays.Holdout && m.rays.ShadowCatcher {
			return nil, fmt.Errorf("lightbake: object %q cannot be both a holdout and a shadow catcher", m.Object)
		}
		vis.meshes[i] = m.rays
		flagged = flagged || m.rays != (scenemodel.RayFlags{})
		vis.film = vis.film || m.rays.Holdout || m.rays.ShadowCatcher
		catchers = catchers || m.rays.ShadowCatcher
	}
	if c := rt.bvh.curves; c != nil {
		for i := range c.furs {
			// cameraBillboards refuses fur that is a shadow catcher when it is traced as fibers.
			f := c.furs[i].rays
			flagged = flagged || f != (scenemodel.RayFlags{})
			vis.film = vis.film || f.Holdout
		}
	}
	flagged = flagged || slices.ContainsFunc(rt.tris, func(t bvhTriangle) bool { return t.cullCamera })
	if !flagged {
		return nil, nil
	}
	vis.scan(rt)
	if catchers {
		with := *rt
		with.vis = &visibility{partial: vis.partial, strays: vis.strays, meshes: vis.meshes}
		vis.with = &with
	}
	return vis, nil
}

// scan sets partial and strays for rt's triangles and hair fibers.
func (vis *visibility) scan(rt *rayTracer) {
	if c := rt.bvh.curves; c != nil {
		for i := range c.furs {
			if f := &c.furs[i]; f.shadow.DrawsMain() {
				vis.partial |= f.rays.Hidden & scenemodel.RayPaths
			}
		}
	}
	for i := range rt.tris {
		t := &rt.tris[i]
		if !t.shadowOnly {
			vis.partial |= t.hidden & scenemodel.RayPaths
			if t.cullCamera {
				vis.partial |= scenemodel.RayCamera
			}
		}
		if m := &rt.materials[t.matIdx]; t.noShadow && !t.effect && !m.Unlit && m.Emissive != (math3d.Vec3{}) {
			vis.strays = true
		}
	}
}

// addCatchersOnly builds vis.without from the finished tracer rt: every triangle but the catchers' stops blocking and reflecting light. Emissive ones still give theirs, so both renders of a catcher are lit alike and draw the same light samples.
func (vis *visibility) addCatchersOnly(rt *rayTracer, opts *CameraRenderOptions) {
	without := *rt
	bvh := *rt.bvh
	hide := func(tris []bvhTriangle) []bvhTriangle {
		out := make([]bvhTriangle, len(tris))
		for i, t := range tris {
			if !vis.meshes[t.matIdx].ShadowCatcher {
				t.noShadow, t.shadowOnly = true, true
			}
			out[i] = t
		}
		return out
	}
	bvh.tris, bvh.leafTris, bvh.shadowFlagged = hide(rt.bvh.tris), hide(rt.bvh.leafTris), true
	// Hair traced as fibers belongs to no catcher, so it neither blocks nor reflects light here either.
	bvh.curves = nil
	without.bvh, without.tris = &bvh, bvh.tris
	if rt.motion != nil {
		// The BVH holds only what stands still.
		without.tris = hide(rt.tris)
		motion := *rt.motion
		motion.tris, motion.still = without.tris, &bvh
		without.motion = &motion
	}
	without.vis = &visibility{meshes: vis.meshes, whole: rt.bvh, scene: vis.scene}
	without.vis.scan(&without)
	if opts.Caustics != nil {
		without.causticMap = without.buildCausticMap(opts.Caustics, opts.Seed, opts.Workers)
	}
	vis.without = &without
	vis.with.causticMap = rt.causticMap
}

// ownBody reports whether, in the scene of the shadow catchers alone, the object of emissive mesh matIdx itself blocks ray r before tMax, as it does in the whole scene. The far side of a closed double-sided lamp, or a bulb inside its shade, is hidden from a catcher without another object's help, so it must be missing from both renders.
func (rt *rayTracer) ownBody(r Ray, tMax float32, matIdx int) bool {
	if rt.vis == nil || rt.vis.whole == nil {
		return false
	}
	b, meshes := rt.vis.whole, rt.vis.scene.Meshes
	blocked := false
	b.each(r, r.start, tMax, func(t *bvhTriangle, d, u, v float32) float32 {
		same := t.matIdx == matIdx || (meshes[matIdx].Object != "" && meshes[t.matIdx].Object == meshes[matIdx].Object)
		if !same || t.noShadow || t.effect || b.passes(t, r, u, v) {
			return tMax
		}
		blocked = true
		return 0
	})
	return blocked
}

// each calls visit for the triangles ray meets within [tMin, tMax], passes through alpha-masked and blended ones included, roughly nearest first. visit returns the distance to go on to.
func (b *BVH) each(ray Ray, tMin, tMax float32, visit func(t *bvhTriangle, d, u, v float32) float32) {
	if b != nil && b.motion != nil {
		b.motion.still.each(ray, tMin, tMax, func(t *bvhTriangle, d, u, v float32) float32 {
			tMax = visit(t, d, u, v)
			return tMax
		})
		b.motion.visit(ray, tMin, tMax, false, nil, visit)
		return
	}
	if b == nil || len(b.nodes) == 0 {
		return
	}
	invDir := invRayDir(ray.Dir)
	var stack [64]int
	sp := 1
	for sp > 0 {
		sp--
		n := &b.nodes[stack[sp]]
		if _, ok := intersectAABB(n.bounds, ray.Origin, invDir, tMin, tMax); !ok {
			continue
		}
		if n.triCount == 0 {
			near, far := int(n.leftFirst), int(n.leftFirst)+1
			tn, _ := intersectAABB(b.nodes[near].bounds, ray.Origin, invDir, tMin, tMax)
			tf, _ := intersectAABB(b.nodes[far].bounds, ray.Origin, invDir, tMin, tMax)
			if tf < tn {
				near, far = far, near
			}
			stack[sp], stack[sp+1] = far, near
			sp += 2
			continue
		}
		for i := n.leftFirst; i < n.leftFirst+n.triCount; i++ {
			t := &b.leafTris[i]
			if d, u, v, ok := intersectTriangle(t, ray, tMin, tMax); ok {
				tMax = visit(t, d, u, v)
			}
		}
	}
}

// passes reports whether ray goes through t at barycentrics (u, v) because of its alpha.
func (b *BVH) passes(t *bvhTriangle, ray Ray, u, v float32) bool {
	return t.alphaTested && b.alpha != nil && b.alpha.passes(t, ray, u, v)
}

// nearestSeen finds the closest intersection of a path ray of the given kind within [tMin, tMax], as Intersect does, among the triangles that kind sees; with solid set it passes through effect surfaces too.
func (b *BVH) nearestSeen(ray Ray, tMin, tMax float32, kind scenemodel.RayKinds, solid bool) (Hit, bool) {
	var best *bvhTriangle
	var bestT, bestU, bestV float32
	end := tMax
	b.each(ray, tMin, tMax, func(t *bvhTriangle, d, u, v float32) float32 {
		if t.shadowOnly || t.hides(kind, ray.Dir) || (t.effect && (solid || b.seeThroughEffects)) || b.passes(t, ray, u, v) {
			return end
		}
		best, bestT, bestU, bestV, end = t, d, u, v, d
		return end
	})
	var hit Hit
	if best != nil {
		hit = best.surfaceHit(ray, bestT, bestU, bestV)
	}
	if b.curves != nil {
		return b.curves.nearest(ray, tMin, tMax, kind, hit, best != nil)
	}
	return hit, best != nil
}

// cameraView is what one pixel tracks for the ray flags.
type cameraView struct {
	rt *rayTracer
	// kind is what the path's current ray is.
	kind scenemodel.RayKinds
	// first, when set, is the hit the next path ray reports without being traced, and lit tells that the path only gathers the light its first surface reflects, not what it emits.
	first *Hit
	lit   bool
	film  filmPixel
	// with and without trace the two renders of a shadow catcher.
	with, without *rayQuery
}

// viewQuery returns the ray query that applies rt's ray flags over query, which traces the path's rays, and shadows, which traces its light visibility; either may be nil for the host's BVH.
func (rt *rayTracer) viewQuery(query, shadows *rayQuery, transparentBounces int) *rayQuery {
	v := &cameraView{rt: rt, kind: scenemodel.RayCamera}
	q := &rayQuery{view: v}
	if shadows != nil {
		q.batch = shadows.batch
	}
	q.trace = func(r Ray, minT, maxT float32, kind rayKind) (Hit, bool) {
		switch {
		case kind == pathRay && v.first != nil:
			hit := *v.first
			v.first = nil
			return hit, true
		case kind == pathRay && rt.vis.partial&v.kind != 0:
			return rt.bvh.nearestSeen(r, minT, maxT, v.kind, false)
		case kind == pathRay && query != nil:
			return query.trace(r, minT, maxT, kind)
		case kind == pathRay:
			return rt.bvh.Intersect(r, minT, maxT)
		case shadows != nil:
			return shadows.trace(r, minT, maxT, kind)
		case kind == visibilityRay:
			return Hit{}, rt.bvh.Occluded(r, minT, maxT)
		default:
			return rt.bvh.intersectShadow(r, minT, maxT)
		}
	}
	if rt.vis.with != nil {
		// Both renders run on the host, since the GPU holds only the whole scene and they must round alike.
		nested := func(rt *rayTracer) *rayQuery {
			q := rt.viewQuery(nil, nil, transparentBounces)
			if transparentBounces > 0 && rt.bvh.alpha != nil {
				q = rt.budgetQuery(q, q, transparentBounces)
			}
			return q
		}
		v.with, v.without = nested(rt.vis.with), nested(rt.vis.without)
	}
	return q
}

// seen returns the kind of the path's current ray, or 0, which every triangle sees, without ray flags.
func (q *rayQuery) seen() scenemodel.RayKinds {
	if q == nil || q.view == nil {
		return 0
	}
	return q.view.kind
}

// leaves records that the path left a surface with face normal fn along dir, diffuse telling whether a diffuse lobe sampled it.
//
// It is not inlined: sharing a product with the caller would change how the compiler fuses cameraRadiance's arithmetic, and so the bits of default renders.
//
//go:noinline
func (q *rayQuery) leaves(diffuse bool, dir, fn math3d.Vec3) {
	if q == nil || q.view == nil {
		return
	}
	q.view.kind = rayKindOf(scatterKind(diffuse, dir, fn))
}

// leavesSolid is leaves for direction dir sampled at a back face of a transmissive solid, fn being the side the path is on.
//
//go:noinline
func (q *rayQuery) leavesSolid(dir, fn math3d.Vec3) { q.leaves(false, dir, fn) }

func rayKindOf(k bounceKind) scenemodel.RayKinds {
	switch k {
	case diffuseBounce:
		return scenemodel.RayDiffuse
	case transmissionBounce:
		return scenemodel.RayTransmission
	default:
		return scenemodel.RayGlossy
	}
}

// lightsOnly reports whether the path starts at a surface whose own emission it leaves out.
func (q *rayQuery) lightsOnly() bool { return q != nil && q.view != nil && q.view.lit }

// hidesSky reports whether ray r, leaving a surface with face normal fn, meets geometry instead of the environment, for DirectOnly's environment sample. With ray flags it is the geometry its own kind of ray sees, as on a path that goes on, and otherwise what blocks shadow rays.
//
//go:noinline
func (q *rayQuery) hidesSky(b *BVH, r Ray, diffuse bool, fn math3d.Vec3) bool {
	inf := float32(math.Inf(1))
	if q == nil || q.view == nil {
		return q.occluded(b, r, r.start, inf)
	}
	q.leaves(diffuse, r.Dir, fn)
	if _, hit := b.nearestSeen(r, r.start, inf, q.view.kind, true); hit {
		return true
	}
	if q.alpha == nil {
		return false
	}
	left := q.alpha.left(r, pathRay)
	n, _ := q.alpha.cross(r, r.start, inf, left, false)
	return n > left
}

// seenEmitters is emittersAlong with ray flags: the emissive surfaces that r's kind of ray sees before far, up to the first one that blocks shadow rays, whether they cast shadows themselves or not. directLight samples the same ones for the lobes that send such rays.
func (rt *rayTracer) seenEmitters(r Ray, far, bsdfPdf float32, query *rayQuery, link *linkPath, lightCtx *lightTreeContext) (area, emitted math3d.Vec3) {
	tMax := far
	hit, ok := query.trace(r, r.start, min(far, math.MaxFloat32), emitterRay)
	if ok {
		tMax = hit.T
		// A strand traced as a fiber blocks the ray and emits nothing.
		if !query.stopped() && hit.curve == 0 {
			emitted = rt.emitterAt(&hit, r, bsdfPdf, query.seen())
			rt.rec.reachesEmitter(hit.MatIdx, emitted, math3d.Vec3One())
		}
	}
	area = rt.areaLightsAlong(r, tMax, bsdfPdf, link, lightCtx).Add(rt.shapedLightsAlong(r, 0, tMax, bsdfPdf, link, lightCtx))
	return area, emitted.Add(rt.strayEmitters(r, tMax, bsdfPdf, query.seen(), nil))
}

// emitterAt returns the emission of the surface at hit toward r, weighted against directLight's sampling of it by the power heuristic, or zero when it emits none to r's kind of ray.
func (rt *rayTracer) emitterAt(hit *Hit, r Ray, bsdfPdf float32, kind scenemodel.RayKinds) math3d.Vec3 {
	mat := &rt.materials[hit.MatIdx]
	tri := rt.triangle(hit.TriIdx)
	if tri.hidden&kind != 0 || mat.Unlit || mat.Emissive == (math3d.Vec3{}) || (tri.faceNormal.Dot(r.Dir) > 0 && !mat.DoubleSided) {
		return math3d.Vec3{}
	}
	tc := rt.hitTexCoord(hit, tri)
	return rt.emission(hit.MatIdx, &tc).Scale(powerHeuristic(bsdfPdf, rt.emissiveHitPdf(tri, mat, r.Dir, hit.T)))
}

// strayEmitters sums emitterAt over the emissive surfaces r meets before tMax that cast no shadow, times through at their distance when it is not nil.
func (rt *rayTracer) strayEmitters(r Ray, tMax, bsdfPdf float32, kind scenemodel.RayKinds, through func(t float32) math3d.Vec3) math3d.Vec3 {
	var out math3d.Vec3
	if rt.vis == nil || !rt.vis.strays {
		return out
	}
	rt.bvh.each(r, r.start, tMax, func(t *bvhTriangle, d, u, v float32) float32 {
		if !t.noShadow || t.effect || rt.bvh.passes(t, r, u, v) {
			return tMax
		}
		hit := t.surfaceHit(r, d, u, v)
		if e := rt.emitterAt(&hit, r, bsdfPdf, kind); e != (math3d.Vec3{}) && !rt.ownBody(r, t.emitterReach(d, 0), t.matIdx) {
			if through != nil {
				e = mulVec3(e, through(d))
			}
			out = out.Add(e)
			rt.rec.reachesEmitter(t.matIdx, e, math3d.Vec3One())
		}
		return tMax
	})
	return out
}

// seenLobes returns the part of f, the light a surface reflects from direction l toward v, that it reflects through lobes whose rays see an emitter with the given hidden mask. Where the lobes overlap the part of each is its share of the density s samples l with, since a path that goes on along l weighs the whole of f whichever lobe drew it. A microsurface weighs its diffuse lobe apart from the glossy ones.
//
//go:noinline
func seenLobes(f math3d.Vec3, hidden scenemodel.RayKinds, n, v, l math3d.Vec3, s *surface, ms *microsurface, sub bool) math3d.Vec3 {
	noDiffuse, noGlossy := hidden&scenemodel.RayDiffuse != 0, hidden&scenemodel.RayGlossy != 0
	if !noDiffuse && !noGlossy {
		return f
	}
	if noDiffuse && noGlossy {
		return math3d.Vec3{}
	}
	var diffuse math3d.Vec3
	if ms != nil {
		if c := ms.diffuseCos(l); c > 0 {
			d, _ := pbrLobes(ms.nd, ms.v, l, &ms.sp.pbr)
			diffuse = d.Scale(c)
		}
	} else {
		pdf := s.pdfReflect(n, v, l)
		lobe := float32(0)
		if pdf > 0 {
			lobe = s.pDiffuse * n.Dot(l) * invPi
		}
		if sub {
			below := s.pSub * subsurfaceTerm(n.Dot(l), s.ssWrap) * invPi
			pdf += below
			lobe += below
		}
		share := float32(1)
		if pdf > 0 {
			share = min(lobe/pdf, 1)
		}
		diffuse = f.Scale(share)
	}
	if noGlossy {
		return diffuse
	}
	return math3d.Vec3{X: max(f.X-diffuse.X, 0), Y: max(f.Y-diffuse.Y, 0), Z: max(f.Z-diffuse.Z, 0)}
}

// depositUnshadowed stores the photon that travels along r with the given flux on the diffuse surfaces it goes through before tMax because they cast no shadow; dist is what it travelled before r, and lightRange the range of its light, 0 for none.
func (rt *rayTracer) depositUnshadowed(out *[]causticPhoton, r Ray, tMax float32, flux math3d.Vec3, dist, lightRange float32) {
	rt.bvh.each(r, r.start, tMax, func(t *bvhTriangle, d, u, v float32) float32 {
		m := &rt.materials[t.matIdx]
		if !t.noShadow || t.shadowOnly || t.effect || m.Unlit || rt.bvh.passes(t, r, u, v) {
			return tMax
		}
		hit := t.surfaceHit(r, d, u, v)
		wi := r.Dir.Scale(-1)
		n := hit.Normal
		if n.Dot(wi) <= 0 {
			n = hit.FaceNormal
		}
		metal, trans := unitOrZero(m.Metallic), unitOrZero(m.Transmission)
		if rt.mapsFor(hit.MatIdx) != nil {
			sp := rt.shade(&hit, &rt.tris[hit.TriIdx], r, n)
			metal, trans = unitOrZero(sp.metallic), unitOrZero(sp.transmission)
		}
		f := flux
		if lightRange > 0 {
			f = f.Scale(pointRangeWindow(dist+d, lightRange))
		}
		if (1-metal)*(1-trans) > 1e-4 && isFiniteVec3(f) && (f.X > 0 || f.Y > 0 || f.Z > 0) {
			*out = append(*out, causticPhoton{pos: hit.Pos, wi: wi, normal: n, flux: f})
		}
		return tMax
	})
}

// filmPixel accumulates a pixel's alpha.
type filmPixel struct {
	// clear is the weight of the samples that reached nothing or a holdout and caught that of those that reached a shadow catcher, whose light with and without the other objects follows.
	clear, caught, with, without float64
	prev                         [3]float64
	variance                     cameraVariance
}

// coverage returns how much of the light behind them the surfaces a path was composited through let pass.
func coverage(throughput math3d.Vec3) float64 {
	if throughput == math3d.Vec3One() {
		return 1
	}
	return float64(math3d.Clamp(luminance(throughput), 0, 1))
}

// opensSky records that a camera ray left the scene, and reports whether the image is transparent there.
//
//go:noinline
func (q *rayQuery) opensSky(throughput math3d.Vec3) bool {
	if q == nil || q.view == nil || !q.view.rt.vis.film {
		return false
	}
	q.view.film.clear += coverage(throughput)
	return true
}

// filmEffect handles an effect surface that a camera ray meets at hit when it is a holdout, which cuts away what lies behind it by its opacity, or a shadow catcher, which such a surface cannot be and so is not seen at all. It reports false for any other.
//
//go:noinline
func (q *rayQuery) filmEffect(hit *Hit, throughput *math3d.Vec3) bool {
	if q == nil || q.view == nil || !q.view.rt.vis.film {
		return false
	}
	rt := q.view.rt
	f := rt.vis.meshes[hit.MatIdx]
	if f.Holdout {
		tri := rt.triangle(hit.TriIdx)
		a := rt.materials[hit.MatIdx].Alpha
		if cm := rt.mapsFor(hit.MatIdx); cm != nil {
			tc := rt.hitTexCoord(hit, tri)
			a = cm.opacity(&tc, cm.vertexColor(&rt.triData, tri.origIdx, 1-hit.U-hit.V, hit.U, hit.V).W)
		}
		a = math3d.Clamp(a, 0, 1)
		q.view.film.clear += coverage(*throughput) * float64(a)
		*throughput = throughput.Scale(1 - a)
	}
	return f.Holdout || f.ShadowCatcher
}

// filmFiber ends a camera ray at hit, on a hair fiber, when its fur is a holdout, and reports whether it is.
//
//go:noinline
func (q *rayQuery) filmFiber(hit *Hit, throughput math3d.Vec3) bool {
	if q == nil || q.view == nil || !q.view.rt.vis.film {
		return false
	}
	c := q.view.rt.bvh.curves
	if !c.furs[c.pieces[hit.curve-1].fur].rays.Holdout {
		return false
	}
	q.view.film.clear += coverage(throughput)
	return true
}

// filmSurface ends a camera ray r at hit when the surface there is a holdout or a shadow catcher, and reports whether it is. A catcher is lit twice with the same random numbers, once in the whole scene and once with nothing but catchers in it.
//
//go:noinline
func (q *rayQuery) filmSurface(hit *Hit, r Ray, throughput math3d.Vec3, bounces int, environment bool, rng *texelRNG) bool {
	if q == nil || q.view == nil || !q.view.rt.vis.film {
		return false
	}
	v := q.view
	f := v.rt.vis.meshes[hit.MatIdx]
	w := coverage(throughput)
	if f.Holdout {
		v.film.clear += w
		return true
	}
	if !f.ShadowCatcher {
		return false
	}
	light := func(rt *rayTracer, nested *rayQuery) float64 {
		nested.restart()
		if nested.alpha != nil {
			// The nested ray passes the surfaces before hit again.
			nested.alpha.used = q.alpha.used - q.alpha.crossed
		}
		first, stream := *hit, *rng
		nested.view.first, nested.view.lit = &first, true
		l := luminance(rt.cameraRadiance(r, bounces, environment, &stream, nested, nested))
		if !isFinite32(l) {
			return 0
		}
		return float64(l)
	}
	v.film.caught += w
	v.film.with += w * light(v.rt.vis.with, v.with)
	v.film.without += w * light(v.rt.vis.without, v.without)
	return true
}

// filmConverged reports whether the alpha of the pixel is known within target after n samples, as cameraVariance judges its color.
func (q *rayQuery) filmConverged(n int, target float64) bool {
	if q == nil || q.view == nil || !q.view.rt.vis.film {
		return true
	}
	f := &q.view.film
	now := [3]float64{float64(n) - f.clear - f.caught, f.with, f.without}
	c := math3d.Vec3{X: float32(now[0] - f.prev[0]), Y: float32(now[1] - f.prev[1]), Z: float32(now[2] - f.prev[2])}
	f.prev = now
	return f.variance.converged(c, n, target)
}

// writeAlpha stores the alpha of a pixel that took n samples: what covers it, a shadow catcher by the share of its light that the other objects take away.
func (q *rayQuery) writeAlpha(pixel, n int) {
	if q == nil || q.view == nil || !q.view.rt.vis.film {
		return
	}
	f := &q.view.film
	lit := 1.0
	if f.without > 0 {
		lit = min(f.with/f.without, 1)
	}
	q.view.rt.vis.alpha[pixel] = float32(min(max(1-(f.clear+f.caught*lit)/float64(n), 0), 1))
}

// toneMapPremultiplied tone-maps premultiplied color c as it looks at full coverage and returns it premultiplied by alpha a again. Light over a transparent pixel is dropped.
func toneMapPremultiplied(c math3d.Vec3, a float32, opts render3d.ToneMapOptions) math3d.Vec3 {
	if !(a > 0) {
		return math3d.Vec3{}
	}
	c = render3d.ApplyToneMap(c.Scale(1/a), opts)
	return math3d.Vec3{X: math3d.Clamp(c.X, 0, 1) * a, Y: math3d.Clamp(c.Y, 0, 1) * a, Z: math3d.Clamp(c.Z, 0, 1) * a}
}
