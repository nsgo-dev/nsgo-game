package lightbake

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// MaxCameraTransparentBounces is the largest alpha pass-through count RenderCamera accepts.
const MaxCameraTransparentBounces = 1024

// bounceKind is what a sampled direction did at a surface, as the per-type limits count it.
type bounceKind uint8

const (
	diffuseBounce      bounceKind = iota // the diffuse, sheen or subsurface lobe
	glossyBounce                         // a specular or clearcoat reflection, inside a solid as well
	transmissionBounce                   // a refraction through a transmissive surface
	bounceKinds
)

// validateLightPaths checks the light-path settings of o, whose Bounces already has its default.
func (o *CameraRenderOptions) validateLightPaths() error {
	for _, l := range [...]struct {
		name string
		n    int
	}{{"diffuse", o.DiffuseBounces}, {"glossy", o.GlossyBounces}, {"transmission", o.TransmissionBounces}} {
		if l.n < 0 || l.n > MaxCameraBounces {
			return fmt.Errorf("lightbake: camera %s bounces %d must be within 0..%d (0 uses Bounces)", l.name, l.n, MaxCameraBounces)
		}
		if l.n == 0 {
			continue
		}
		if o.DirectOnly {
			return fmt.Errorf("lightbake: camera %s bounces cannot be combined with DirectOnly, which traces none", l.name)
		}
		if l.n > o.Bounces {
			return fmt.Errorf("lightbake: camera %s bounces %d exceed Bounces %d, which caps the whole path", l.name, l.n, o.Bounces)
		}
	}
	if o.TransparentBounces < 0 || o.TransparentBounces > MaxCameraTransparentBounces {
		return fmt.Errorf("lightbake: camera transparent bounces %d must be within 0..%d (0 is unlimited)", o.TransparentBounces, MaxCameraTransparentBounces)
	}
	// Written so that NaN fails; +Inf is a valid clamp, meaning none.
	if !(o.ClampDirect >= 0) || !(o.ClampIndirect >= 0) {
		return errors.New("lightbake: camera light clamps must not be negative")
	}
	if !(o.FilterGlossy >= 0) || !isFinite32(o.FilterGlossy) {
		return fmt.Errorf("lightbake: camera glossy filter %v must be finite and not negative", o.FilterGlossy)
	}
	return nil
}

// lightPaths holds the light-path settings of a render that differ from the defaults. A tracer has none (nil) when they all keep them, so such a render runs the code it always did.
type lightPaths struct {
	limits                     [bounceKinds]int
	limited                    bool // some limit is below Bounces
	clampDirect, clampIndirect float32
	filterGlossy               float32
	noReflective, noRefractive bool
	// sampledEmitters reports whether the scene has area lights, point or spot lights with a Radius, or emissive surfaces, whose light directLight shares with the directions sampled from a surface.
	sampledEmitters bool
}

// newLightPaths returns the settings of normalized options o for rt's scene, or nil when they change nothing.
func (rt *rayTracer) newLightPaths(o *CameraRenderOptions) *lightPaths {
	p := &lightPaths{
		limits:      [bounceKinds]int{o.DiffuseBounces, o.GlossyBounces, o.TransmissionBounces},
		clampDirect: o.ClampDirect, clampIndirect: o.ClampIndirect, filterGlossy: o.FilterGlossy,
		noReflective: o.DisableReflectiveCaustics, noRefractive: o.DisableRefractiveCaustics,
	}
	for i, n := range p.limits {
		if n == 0 {
			p.limits[i] = o.Bounces
		} else if n < o.Bounces {
			p.limited = true
		}
	}
	if !p.limited && p.clampDirect == 0 && p.clampIndirect == 0 && p.filterGlossy == 0 && !p.noReflective && !p.noRefractive {
		return nil
	}
	p.sampledEmitters = len(rt.emissives) > 0 || slices.ContainsFunc(rt.lights, func(l StaticLight) bool { return l.hasExtent() }) || rt.motion.growsLights()
	return p
}

// clamp limits c, one contribution to a sample. Interreflected light answers to ClampIndirect and the rest to ClampDirect; a term whose setting is 0 keeps the fixed per-channel limit after a diffuse bounce.
//
//go:noinline
func (p *lightPaths) clamp(c math3d.Vec3, interreflected, diffused bool) math3d.Vec3 {
	limit := p.clampDirect
	if interreflected {
		limit = p.clampIndirect
	}
	if limit > 0 {
		return clampLuminance(c, limit)
	}
	if diffused {
		return clampRadianceMax(c, maxIndirectClamp)
	}
	return c
}

// clampLuminance scales c down to luminance limit when it is brighter, keeping its hue.
func clampLuminance(c math3d.Vec3, limit float32) math3d.Vec3 {
	l := luminance(c)
	if !(l > limit) {
		return c
	}
	if !isFinite32(l) {
		return clampRadianceMax(c, limit)
	}
	return c.Scale(limit / l)
}

// pathState is what the light-path settings track along one camera path.
type pathState struct {
	*lightPaths
	counts [bounceKinds]int
	// minPdf is the smallest solid-angle density any direction of the path was sampled with, and alphaFloor the GGX alpha FilterGlossy widens later glossy lobes to.
	minPdf, alphaFloor float32
	// wide is the buffer widen returns, reused at each vertex.
	wide Material
}

// available reports whether the path may continue with a bounce of kind k; diffused tells whether it has scattered diffusely.
func (ps *pathState) available(k bounceKind, diffused bool) bool {
	if diffused && ((k == glossyBounce && ps.noReflective) || (k == transmissionBounce && ps.noRefractive)) {
		return false
	}
	return ps.counts[k] < ps.limits[k]
}

// exhausted reports whether no lobe of s may continue the path, so light sampling at this vertex must carry the whole estimate, as it does at depth Bounces.
//
//go:noinline
func (ps *pathState) exhausted(s *surface, diffused bool) bool {
	return !((s.pDiffuse > 0 || s.pSub > 0) && ps.available(diffuseBounce, diffused)) &&
		!((s.pSpec > 0 || s.pCoat > 0) && ps.available(glossyBounce, diffused)) &&
		!(s.pTrans > 0 && ps.available(transmissionBounce, diffused))
}

// advance counts a bounce of kind k in a direction sampled with density pdf and updates the glossy filter. It reports false when the path must end instead.
//
//go:noinline
func (ps *pathState) advance(k bounceKind, diffused bool, pdf float32) bool {
	if !ps.available(k, diffused) {
		return false
	}
	ps.counts[k]++
	if ps.filterGlossy > 0 {
		// Cycles' Filter Glossy: the broader the broadest lobe the path was sampled from, the wider every later one, up to an alpha of 0.5.
		ps.minPdf = min(ps.minPdf, pdf)
		if blur := ps.minPdf / ps.filterGlossy; blur < 1 {
			ps.alphaFloor = 0.5 * float32(math.Sqrt(float64(1-blur)))
		}
	}
	return true
}

// leaveSolid is advance for direction l sampled at a back face of a transmissive solid, with GGX alpha and index of refraction ior.
//
// It is not inlined: sharing a product with the caller would change how the compiler fuses cameraRadiance's arithmetic, and so the bits of default renders.
//
//go:noinline
func (ps *pathState) leaveSolid(n, v, l math3d.Vec3, alpha, ior float32, diffused bool) bool {
	if n.Dot(l) > 0 {
		h := v.Add(l).Norm()
		return ps.advance(glossyBounce, diffused, fresnelDielectric(v.Dot(h), 1/ior)*ggxReflectPdf(max(n.Dot(h), 0), n.Dot(v), alpha))
	}
	pdf, cosH := refractionPdf(n, v, l, alpha, 1/ior)
	return ps.advance(transmissionBounce, diffused, (1-fresnelDielectric(cosH, 1/ior))*pdf)
}

// widen returns m with its glossy lobes at least as rough as FilterGlossy asks for after the bounces so far. The result is valid until the next call.
//
//go:noinline
func (ps *pathState) widen(m *Material) *Material {
	if !(ps.alphaFloor > 0) {
		return m
	}
	r := float32(math.Sqrt(float64(ps.alphaFloor)))
	ps.wide = *m
	ps.wide.Roughness = max(m.Roughness, r)
	ps.wide.ClearcoatRoughness = max(m.ClearcoatRoughness, r)
	return &ps.wide
}

// scatterKind classifies a direction sampled at a front-face hit with face normal fn, given whether its lobe was a diffuse one.
//
// It is not inlined: sharing a product with the caller would change how the compiler fuses cameraRadiance's arithmetic, and so the bits of default renders.
//
//go:noinline
func scatterKind(diffuse bool, dir, fn math3d.Vec3) bounceKind {
	switch {
	case diffuse:
		return diffuseBounce
	case dir.Dot(fn) < 0:
		return transmissionBounce
	default:
		return glossyBounce
	}
}

// scatterPdf returns the solid-angle density direction l was sampled with at a front-face hit, for FilterGlossy. bsdfPdf is the density the integrator tracks, which is 0 for the directions light sampling cannot produce: refractions, whose density is computed here, and longer walks inside microsurface ms, which stand in with their closed-form part.
//
// It is not inlined: sharing a product with the caller would change how the compiler fuses cameraRadiance's arithmetic, and so the bits of default renders.
//
//go:noinline
func scatterPdf(kind bounceKind, s *surface, ms *microsurface, n, v, l math3d.Vec3, ior, bsdfPdf float32) float32 {
	if bsdfPdf > 0 {
		return bsdfPdf
	}
	if kind == transmissionBounce {
		if ms != nil {
			n = ms.wp
		}
		pdf, _ := refractionPdf(n, v, l, s.alpha, effectiveIOR(ior))
		return s.pTrans * pdf
	}
	if ms != nil {
		if pdf := ms.pdf(l); pdf > 0 {
			return pdf
		}
	}
	return float32(math.Inf(1))
}

// refractionPdf returns the solid-angle density of refracting from v to l through a GGX normal visible from v on a boundary with eta = n_transmitted / n_incident (Walter et al. 2007), and the cosine of v to that normal. A boundary that does not bend light has infinite density.
func refractionPdf(n, v, l math3d.Vec3, alpha, eta float32) (pdf, cosH float32) {
	h := v.Add(l.Scale(eta))
	hl := h.Len()
	if !(hl > 1e-5) {
		return float32(math.Inf(1)), 1
	}
	h = h.Scale(1 / hl)
	if h.Dot(n) < 0 {
		h = h.Scale(-1)
	}
	vh, lh, nv := v.Dot(h), l.Dot(h), n.Dot(v)
	if !(vh > 0) || !(nv > 0) || !(lh < 0) {
		return float32(math.Inf(1)), 1
	}
	visible := ggxD(n.Dot(h), alpha) * smithG1(nv, alpha) * vh / nv
	return visible * eta * eta * -lh / (hl * hl), vh
}

// dropGlossy removes s's specular and clearcoat reflections, for a path whose caustics are not wanted. The coat still attenuates what lies beneath it.
//
//go:noinline
func (s *surface) dropGlossy() {
	s.matte = true
	s.pbr.Roughness, s.pbr.ClearcoatRoughness, s.pbr.Anisotropy = 1, 1, render3d.AnisotropyFeature{}
	rest := s.pDiffuse + s.pTrans + s.pSub
	s.pSpec, s.pCoat = 0, 0
	if !(rest > 0) {
		s.pDiffuse, s.pTrans, s.pSub = 0, 0, 0
		return
	}
	s.pDiffuse, s.pTrans, s.pSub = s.pDiffuse/rest, s.pTrans/rest, s.pSub/rest
}

// evalMatte is evalReflect for a surface without its glossy reflections: render3d.EvaluatePBR less itself without the diffuse lobe, plus the sheen lobe isolated the same way. dropGlossy made what cancels small, so the differences are accurate.
func (s *surface) evalMatte(n, v, l math3d.Vec3) math3d.Vec3 {
	m := s.pbr
	out := render3d.EvaluatePBR(n, v, l, m)
	m.Transmission = 1
	out = out.Sub(render3d.EvaluatePBR(n, v, l, m))
	if m.Sheen.Color != ([3]float32{}) {
		m.BaseColor, m.Metallic = math3d.Vec3{}, 1
		out = out.Add(render3d.EvaluatePBR(n, v, l, m))
		m.Sheen = render3d.SheenFeature{}
		out = out.Sub(render3d.EvaluatePBR(n, v, l, m))
	}
	return math3d.Vec3{X: max(out.X, 0), Y: max(out.Y, 0), Z: max(out.Z, 0)}
}

// exhaustedEmitters returns the radiance of the area lights, the point and spot lights with a Radius and the emissive surface that r reaches, r being a reflection sampled with density bsdfPdf whose type has no bounces left, lighting the surface link last scattered from. directLight gave up part of their light to such directions, so the path collects it before it ends; it takes nothing else, as at depth Bounces. The volumes r crosses dim what it reaches, which draws random numbers from rng.
func (rt *rayTracer) exhaustedEmitters(r Ray, bsdfPdf float32, query *rayQuery, link *linkPath, lightCtx *lightTreeContext, rng *texelRNG) (area, emitted math3d.Vec3) {
	if !rt.paths.sampledEmitters {
		return area, emitted
	}
	if !rt.transmissiveShadows || !rt.hasTransmissive {
		if !(bsdfPdf > 0) {
			// Light sampling leaves such a direction's emitters to it entirely.
			bsdfPdf = float32(math.Inf(1))
		}
		// A particle of a volume stops the ray where it meets one, which on average dims what lies beyond by the volumes' transmittance, as shadowVisibility dims light sampling.
		far := float32(math.Inf(1))
		if rt.media != nil {
			far, _ = rt.media.collide(r, far, rng)
		}
		area, emitted = rt.emittersAlong(r, far, bsdfPdf, query, link, lightCtx)
		return area.Add(rt.lightsPast(r, far, bsdfPdf, link, lightCtx)), emitted
	}
	return rt.emittersThroughGlass(r, bsdfPdf, query, link, lightCtx, rng)
}

// emittersThroughGlass is emittersAlong with TransmissiveShadows: shadow rays go straight through glass, so r does too, with their transmittance, that of volumes included. It sees past the meshes a light's shadow mask leaves out, as lightsPast does.
func (rt *rayTracer) emittersThroughGlass(r Ray, bsdfPdf float32, query *rayQuery, link *linkPath, lightCtx *lightTreeContext, rng *texelRNG) (area, emitted math3d.Vec3) {
	if !(bsdfPdf > 0) {
		// Light sampling leaves such a direction's emitters to it entirely.
		bsdfPdf = float32(math.Inf(1))
	}
	// Each light's shadow mask picks the meshes that block it, as for directLight's shadow rays.
	seen := func(i int, t float32) math3d.Vec3 {
		vis, _ := rt.shadowVisibility(query, r, r.start, max(t-2*endBias(t, rayBias(maxAbs(r.Origin))), 0), false, i, rng)
		return vis
	}
	inf := float32(math.Inf(1))
	for i := range rt.lights {
		l := &rt.lights[i]
		if !rt.links.illuminates(i, link.layer) {
			continue
		}
		if l.isSphere() {
			// areaLightsAlong leaves sphere and narrowed area lights to shapedLightsAlong, which emittersAlong adds on the other branch.
			if t, ok := l.sphereDistance(r.Origin, r.Dir, false); ok {
				if c := link.cut(rt.sphereLightAlong(i, r, 0, inf, bsdfPdf, lightCtx), l); c != (math3d.Vec3{}) {
					vis := seen(i, t)
					area = area.Add(mulVec3(c, vis))
					rt.rec.reachesThrough(i, c, vis)
				}
			}
			continue
		}
		if l.Kind != LightArea {
			continue
		}
		pmf := float32(1)
		if bsdfPdf > 0 {
			pmf = rt.lightTreePMF(i, lightCtx)
		}
		var c math3d.Vec3
		if l.narrowed() {
			c = l.spreadLightAlong(r, 0, inf, bsdfPdf, pmf)
		} else {
			c, _ = areaLightAlong(l, r, inf, bsdfPdf, pmf)
		}
		c = link.cut(c, l)
		if c != (math3d.Vec3{}) {
			dir, _ := areaLightAxes(l.Direction, l.Right)
			vis := seen(i, l.Position.Sub(r.Origin).Dot(dir)/dir.Dot(r.Dir))
			area = area.Add(mulVec3(c, vis))
			rt.rec.reachesThrough(i, c, vis)
		}
	}
	tMin := float32(0)
	for range maxShadowTransmissiveCrossings {
		hit, ok := rt.bvh.intersectShadow(r, tMin, inf)
		if !ok || hit.curve != 0 {
			// Fibers emit nothing and let nothing through.
			break
		}
		mat := &rt.materials[hit.MatIdx]
		tri := rt.triangle(hit.TriIdx)
		if tri.hidden&query.seen() == 0 && !mat.Unlit && mat.Emissive != (math3d.Vec3{}) && (tri.faceNormal.Dot(r.Dir) <= 0 || mat.DoubleSided) {
			tc := rt.hitTexCoord(&hit, tri)
			e := rt.emission(hit.MatIdx, &tc).Scale(powerHeuristic(bsdfPdf, rt.emissiveHitPdf(tri, mat, r.Dir, hit.T)))
			vis := seen(-1, hit.T)
			emitted = emitted.Add(mulVec3(e, vis))
			rt.rec.reachesEmitter(hit.MatIdx, e, vis)
		}
		if mat.Unlit || !(mat.Transmission > 0) {
			break
		}
		tMin = math.Nextafter32(hit.T+max(closeBias(hit.bias), hit.T*1e-5), inf)
	}
	emitted = emitted.Add(rt.strayEmitters(r, inf, bsdfPdf, query.seen(), func(t float32) math3d.Vec3 { return seen(-1, t) }))
	return area, emitted
}

// alphaBudget counts the alpha-masked and blended surfaces a camera path passes through against TransparentBounces. A shadow ray may cross what the path has left at the vertex it leaves, as a continued path may, so light sampling and BSDF sampling see the same scene.
type alphaBudget struct {
	bvh         *BVH
	limit, used int
	// view tells which triangles the path's current ray sees, nil when all of them do.
	view *cameraView
	// stopped marks that the last path or emitter ray ended at a surface it had no pass-through left for.
	stopped bool
	// path is the last path ray and crossed what it was charged, which an emitter ray along the same segment does not pay again.
	path      Ray
	crossed   int
	distances []float32
}

// left returns how many alpha surfaces ray r may still pass through.
func (b *alphaBudget) left(r Ray, kind rayKind) int {
	n := b.limit - b.used
	if kind == emitterRay && r == b.path {
		n += b.crossed
	}
	return n
}

// budgetQuery returns the ray query that enforces limit alpha pass-throughs over query, which traces the path's rays, and shadows, which traces its light visibility; either may be nil for the host's BVH.
func (rt *rayTracer) budgetQuery(query, shadows *rayQuery, limit int) *rayQuery {
	b := &alphaBudget{bvh: rt.bvh, limit: limit}
	q := &rayQuery{alpha: b}
	if query != nil {
		b.view, q.view = query.view, query.view
	}
	q.trace = func(r Ray, minT, maxT float32, kind rayKind) (hit Hit, ok bool) {
		switch {
		case kind == visibilityRay:
			return Hit{}, shadows.occluded(rt.bvh, r, minT, maxT) || b.exceeded(r, minT, maxT)
		case kind == pathRay && query != nil:
			hit, ok = query.trace(r, minT, maxT, kind)
		case kind == pathRay:
			hit, ok = rt.bvh.Intersect(r, minT, maxT)
		case shadows != nil:
			hit, ok = shadows.trace(r, minT, maxT, kind)
		default:
			hit, ok = rt.bvh.intersectShadow(r, minT, maxT)
		}
		end := maxT
		if ok {
			end = hit.T
		}
		left := b.left(r, kind)
		n, t := b.cross(r, minT, end, left, kind != pathRay)
		if b.stopped = n > left; kind == pathRay {
			b.path, b.crossed = r, 0
			if !b.stopped {
				b.crossed = n
				b.used += n
			}
		}
		if b.stopped {
			return Hit{T: t}, true
		}
		return hit, ok
	}
	return q
}

// restart begins a new camera path.
func (q *rayQuery) restart() {
	if q == nil {
		return
	}
	if q.alpha != nil {
		q.alpha.used = 0
	}
	if q.view != nil {
		q.view.kind = scenemodel.RayCamera
	}
}

// stopped reports whether the last path or emitter ray ran out of alpha pass-throughs; its hit then holds only the distance.
func (q *rayQuery) stopped() bool {
	return q != nil && q.alpha != nil && q.alpha.stopped
}

// overBudget reports whether shadow ray r crosses more alpha surfaces than the path has left.
func (q *rayQuery) overBudget(r Ray, tMin, tMax float32) bool {
	return q != nil && q.alpha != nil && q.alpha.exceeded(r, tMin, tMax)
}

func (b *alphaBudget) exceeded(r Ray, tMin, tMax float32) bool {
	left := b.left(r, visibilityRay)
	n, _ := b.cross(r, tMin, tMax, left, true)
	return n > left
}

// cross returns how many alpha surfaces r passes through within [tMin, tMax], and the distance of the first one beyond the left it may, if any. With shadowView set it counts the surfaces shadow rays test, otherwise those camera rays do.
func (b *alphaBudget) cross(r Ray, tMin, tMax float32, left int, shadowView bool) (n int, t float32) {
	var kind scenemodel.RayKinds
	if b.view != nil && !shadowView {
		kind = b.view.kind
	}
	b.distances = b.bvh.alphaCrossings(r, tMin, tMax, shadowView, kind, b.distances[:0])
	n = len(b.distances)
	if n > left {
		slices.Sort(b.distances)
		t = b.distances[left]
	}
	return n, t
}

// alphaCrossings appends to out the distances within [tMin, tMax] at which ray passes through an alpha-masked or blended triangle, unordered. With shadowView set it looks at the triangles intersectShadow tests, otherwise at those Intersect does, less those hidden from the given kind of path ray.
func (b *BVH) alphaCrossings(ray Ray, tMin, tMax float32, shadowView bool, kind scenemodel.RayKinds, out []float32) []float32 {
	if b == nil || b.alpha == nil {
		return out
	}
	sees := func(t *bvhTriangle) bool {
		return t.alphaTested && !t.effect && !(shadowView && t.noShadow) && !(!shadowView && t.shadowOnly) && !t.hides(kind, ray.Dir)
	}
	if b.motion != nil {
		out = b.motion.still.alphaCrossings(ray, tMin, tMax, shadowView, kind, out)
		b.motion.visit(ray, tMin, tMax, false, sees, func(t *bvhTriangle, d, u, v float32) float32 {
			if b.alpha.passes(t, ray, u, v) {
				out = append(out, d)
			}
			return tMax
		})
		return out
	}
	if len(b.nodes) == 0 {
		return out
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
			stack[sp], stack[sp+1] = int(n.leftFirst), int(n.leftFirst)+1
			sp += 2
			continue
		}
		for i := n.leftFirst; i < n.leftFirst+n.triCount; i++ {
			t := &b.leafTris[i]
			if !sees(t) {
				continue
			}
			if d, u, v, ok := intersectTriangle(t, ray, tMin, tMax); ok && b.alpha.passes(t, ray, u, v) {
				out = append(out, d)
			}
		}
	}
	return out
}
