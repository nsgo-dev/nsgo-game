package lightbake

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// lightLinks resolves the lights' LightMask and ShadowMask against the meshes' render layers for RenderCamera. It is nil when no mask leaves out any mesh, and every method then answers as for a scene without masks.
//
// A light reaches a surface when its light mask holds the surface's layer, whether light sampling, a caustic photon or a sampled ray connects the two; for a ray, the surface is the one it last scattered from. Between a light and such a surface only meshes in the light's shadow mask block it.
type lightLinks struct {
	// layers is each mesh's effective light-linking render layer, by material index.
	layers []uint32
	// shadowLayers is each mesh's effective shadow-linking render layer, by material index.
	shadowLayers []uint32
	lights       []lightLink
	// shadows reports whether any light has blockers.
	shadows bool
}

type lightLink struct {
	// lit is the effective light mask.
	lit uint32
	// blockers is the shadow mask when it leaves out some mesh, and 0 when every shadow caster blocks the light.
	blockers uint32
}

func newLightLinks(scene *Scene) *lightLinks {
	k := &lightLinks{
		layers:       make([]uint32, len(scene.Meshes)),
		shadowLayers: make([]uint32, len(scene.Meshes)),
		lights:       make([]lightLink, len(scene.Lights)),
	}
	for i := range scene.Meshes {
		base := render3d.EffectiveLayer(scene.Meshes[i].Layer)
		if m := scene.Meshes[i].LightMask; m != 0 {
			k.layers[i] = m
		} else {
			k.layers[i] = base
		}
		if m := scene.Meshes[i].ShadowMask; m != 0 {
			k.shadowLayers[i] = m
		} else {
			k.shadowLayers[i] = base
		}
	}
	linked := false
	for i := range scene.Lights {
		l := &scene.Lights[i]
		k.lights[i].lit = render3d.EffectiveLightMask(l.LightMask)
		for _, layer := range k.layers {
			linked = linked || !render3d.LightMatchesLayer(l.LightMask, layer)
		}
		for _, layer := range k.shadowLayers {
			if !render3d.LightMatchesLayer(l.ShadowMask, layer) {
				k.lights[i].blockers = l.ShadowMask
				k.shadows = true
			}
		}
		for f := range scene.furs {
			// Furs traced as fibers are lit and cast shadows by their layer too.
			layer := scene.furs[f].layer
			linked = linked || !render3d.LightMatchesLayer(l.LightMask, layer)
			if !render3d.LightMatchesLayer(l.ShadowMask, layer) {
				k.lights[i].blockers = l.ShadowMask
				k.shadows = true
			}
		}
	}
	if !linked && !k.shadows {
		return nil
	}
	return k
}

// rqLightClasses is how many classes of surfaces the camera shader tells apart by the layers that light them, and as many by those that they cast shadows on: a light carries a bit for each, and one more.
const rqLightClasses = 31

// rqLinks are the distinct entries of a lightLinks' layers and shadowLayers, each of which is a class to the camera shader.
type rqLinks struct{ lit, shadow []uint32 }

// classes returns k's classes, or nil when there are more than rqLightClasses of a kind.
func (k *lightLinks) classes() *rqLinks {
	c := &rqLinks{}
	for _, of := range []struct {
		to   *[]uint32
		from []uint32
	}{{&c.lit, k.layers}, {&c.shadow, k.shadowLayers}} {
		for _, l := range of.from {
			if slices.Contains(*of.to, l) {
				continue
			}
			if len(*of.to) == rqLightClasses {
				return nil
			}
			*of.to = append(*of.to, l)
		}
	}
	return c
}

// surface returns the bits of mesh i's two classes.
func (c *rqLinks) surface(k *lightLinks, i int) (lit, shadow uint32) {
	return 1 << slices.Index(c.lit, k.layers[i]), 1 << slices.Index(c.shadow, k.shadowLayers[i])
}

// light returns the bits of the classes that light i lights and, if it does not have every shadow caster block it, of those that do.
func (c *rqLinks) light(k *lightLinks, i int) (lit, blockers uint32) {
	for n, l := range c.lit {
		if k.illuminates(i, l) {
			lit |= 1 << n
		}
	}
	b := k.blockers(i)
	if b == 0 {
		return lit, 0
	}
	// A light that nothing blocks has the bit of no class.
	blockers = 1 << rqLightClasses
	for n, l := range c.shadow {
		if b&l != 0 {
			blockers |= 1 << n
		}
	}
	return lit, blockers
}

// layer returns the effective light-linking render layer of the mesh with material index mat, or 0 without links.
func (k *lightLinks) layer(mat int) uint32 {
	if k == nil {
		return 0
	}
	return k.layers[mat]
}

// shadowLayer returns the effective shadow-linking render layer of the mesh with material index mat, or 0 without links.
func (k *lightLinks) shadowLayer(mat int) uint32 {
	if k == nil {
		return 0
	}
	return k.shadowLayers[mat]
}

// illuminates reports whether light i lights surfaces on layer.
func (k *lightLinks) illuminates(i int, layer uint32) bool {
	return k == nil || k.lights[i].lit&layer != 0
}

// blockers returns the layers whose meshes block light i, or 0 when every shadow caster does, as for an emissive surface, which passes i = -1.
func (k *lightLinks) blockers(i int) uint32 {
	if k == nil || i < 0 {
		return 0
	}
	return k.lights[i].blockers
}

func (k *lightLinks) masksShadows() bool { return k != nil && k.shadows }

// carries reports whether light i's shadow rays from a surface on layer receiver pass, as if it were not there, all the glass whose layers are united in glass, so that light refracted through that glass onto the surface would count the light twice.
func (k *lightLinks) carries(i int, glass, receiver uint32) bool {
	b := k.blockers(i)
	return b != 0 && glass&b == 0 && k.illuminates(i, receiver)
}

// nearestBlocker returns the closest triangle within [tMin, tMax] that blocks light i.
func (rt *rayTracer) nearestBlocker(i int, r Ray, tMin, tMax float32) (Hit, bool) {
	if b := rt.links.blockers(i); b != 0 {
		return rt.bvh.intersectLayers(r, tMin, tMax, rt.links.shadowLayers, b, -1, false)
	}
	return rt.bvh.intersectShadow(r, tMin, tMax)
}

// lightOccluded reports whether any triangle within [tMin, tMax] blocks light i.
func (rt *rayTracer) lightOccluded(i int, r Ray, tMin, tMax float32) bool {
	if b := rt.links.blockers(i); b != 0 {
		_, ok := rt.bvh.intersectLayers(r, tMin, tMax, rt.links.shadowLayers, b, -1, true)
		return ok
	}
	return rt.bvh.Occluded(r, tMin, tMax)
}

// causticFirstHit returns what a photon light i sends toward the mesh with material index target hits first: that mesh, or a mesh that blocks the light.
func (rt *rayTracer) causticFirstHit(i, target int, r Ray, tMin, tMax float32) (Hit, bool) {
	if b := rt.links.blockers(i); b != 0 {
		return rt.bvh.intersectLayers(r, tMin, tMax, rt.links.shadowLayers, b, target, false)
	}
	return rt.bvh.intersectShadow(r, tMin, tMax)
}

// causticCarried reports whether a photon of light i sent toward the mesh with material index target needs no following past hit, the next surface it reaches: a photon that has gone straight, only refracting through glass (see carries), brings another mesh light that shadow rays or that mesh's own photons, which pass this glass as if it were not there, already bring it.
func (rt *rayTracer) causticCarried(i, target int, hit *Hit, straight bool, glass uint32) bool {
	return straight && hit.MatIdx != target && rt.links.carries(i, glass, rt.links.layer(hit.MatIdx))
}

// intersectLayers is intersectShadow restricted to the meshes whose entry in layers, indexed by material, shares a bit with mask, and to the mesh with material index also (-1 for none). With first set it returns the first triangle it finds instead of the closest.
func (b *BVH) intersectLayers(ray Ray, tMin, tMax float32, layers []uint32, mask uint32, also int, first bool) (Hit, bool) {
	if b != nil && b.motion != nil {
		hit, ok := b.motion.still.intersectLayers(ray, tMin, tMax, layers, mask, also, first)
		if ok && first {
			return hit, true
		}
		if ok {
			tMax = hit.T
		}
		blocks := func(t *bvhTriangle) bool {
			return !t.effect && !t.noShadow && (t.matIdx == also || layers[t.matIdx]&mask != 0)
		}
		b.motion.visit(ray, tMin, tMax, false, blocks, func(t *bvhTriangle, d, u, v float32) float32 {
			if !b.passes(t, ray, u, v) {
				hit, ok, tMax = t.surfaceHit(ray, d, u, v), true, d
			}
			return tMax
		})
		return hit, ok
	}
	if b == nil || len(b.nodes) == 0 && b.curves == nil {
		return Hit{}, false
	}
	invDir := invRayDir(ray.Dir)
	// The builder stops at bvhMaxDepth, and each level leaves at most one node waiting.
	var stack [64]int
	sp := min(len(b.nodes), 1)
	bestT, bestTri := tMax, -1
	var bestU, bestV float32
	for sp > 0 {
		sp--
		n := &b.nodes[stack[sp]]
		if _, ok := intersectAABB(n.bounds, ray.Origin, invDir, tMin, bestT); !ok {
			continue
		}
		if n.triCount == 0 {
			left := int(n.leftFirst)
			stack[sp], stack[sp+1] = left+1, left
			sp += 2
			continue
		}
		for i := n.leftFirst; i < n.leftFirst+n.triCount; i++ {
			t := &b.leafTris[i]
			if t.effect || t.noShadow || (t.matIdx != also && layers[t.matIdx]&mask == 0) {
				continue
			}
			d, u, v, ok := intersectTriangle(t, ray, tMin, bestT)
			if !ok || t.alphaTested && b.alpha != nil && b.alpha.passes(t, ray, u, v) {
				continue
			}
			bestT, bestTri, bestU, bestV = d, int(i), u, v
			if first {
				sp = 0
				break
			}
		}
	}
	if b.curves != nil && !(first && bestTri >= 0) {
		// Furs traced as fibers block the light when their layer is in mask, as meshes do.
		if i, t := b.curves.trace(ray, tMin, bestT, scenemodel.RayShadow, first, mask); i >= 0 {
			return b.curves.hit(ray, i, t), true
		}
	}
	if bestTri < 0 {
		return Hit{}, false
	}
	return b.leafTris[bestTri].surfaceHit(ray, bestT, bestU, bestV), true
}

// linkPath follows a camera path for light linking: which surface the emitters its current ray reaches would light, and which of them that ray must leave to another estimator.
type linkPath struct {
	links *lightLinks
	// layer is the light layer of the surface the path last scattered from, shadowLayer its shadow layer, out its face normal on the side the path came from, and inside whether it came from inside a transmissive solid.
	layer       uint32
	shadowLayer uint32
	out         math3d.Vec3
	inside      bool
	// refracted marks a current ray that refracted. source is the layer of the surface that sampled the last ray that did not, and past whether lightsPast sought that ray's lights. glass unites the shadow layers of what the path has refracted through since.
	refracted, past bool
	source, glass   uint32
	// straight marks a path the lights with an extent were already sought for straight through the same glass (see cameraRadiance's shadowed).
	straight bool
	// cuts marks a scene with a light that has a SpecularCut, and diffuse is then how much of the light the current ray brings the lobes other than the specular ones scatter at the surface that sampled it, or the one before the glass it refracted through. Nothing does for a ray from the camera.
	cuts    bool
	diffuse math3d.Vec3
}

// scatter records the surface at hit, which the path is about to leave.
func (p *linkPath) scatter(hit *Hit, inside bool) {
	p.layer, p.shadowLayer, p.out, p.inside = p.links.layer(hit.MatIdx), p.links.shadowLayer(hit.MatIdx), hit.FaceNormal, inside
}

// scatterFiber records a hair fiber on layer, which the path is about to leave, out being the side of it the path came from.
func (p *linkPath) scatterFiber(layer uint32, out math3d.Vec3) {
	p.layer, p.out, p.inside = layer, out, false
}

// leave records the direction dir the path left that surface in, sampled at density pdf, or 0 when light sampling could not have produced it.
func (p *linkPath) leave(dir math3d.Vec3, pdf float32, straight bool) {
	p.straight = straight
	p.refracted = pdf == 0 && dir.Dot(p.out) < 0
	if p.refracted {
		p.glass |= p.shadowLayer
		return
	}
	// Inside a solid no light sampling is done, and a light sought past the solid's own far side would be found again when the path leaves it.
	p.past = pdf > 0 || !p.inside
	p.source, p.glass = p.layer, 0
}

// bounce records in which share the lobes of surface s, or of microsurface ms when it is not nil, scatter the light that the path's next ray, toward dir, brings: fn is the face normal on that side, and diffuse tells whether a diffuse lobe sampled dir, at density pdf. A refraction changes nothing: the light is still seen by the surface before the glass.
func (p *linkPath) bounce(s *surface, ms *microsurface, n, fn, v, dir math3d.Vec3, pdf float32, diffuse bool) {
	switch {
	case !p.cuts || pdf == 0 && dir.Dot(fn) < 0:
	case ms != nil && diffuse:
		p.diffuse = math3d.Vec3One()
	case ms != nil:
		// A microsurface's sample carries the light of the lobe it picked alone.
		p.diffuse = math3d.Vec3{}
	default:
		p.diffuse = s.diffuseShare(n, fn, v, dir)
	}
}

// scattersWhole records a surface or particle without specular lobes, or a hair fiber, whose highlights are the color of the fur.
func (p *linkPath) scattersWhole() { p.diffuse = math3d.Vec3One() }

// cut returns what the surface the current ray lights takes of c, the radiance of light l. A nil p takes all.
func (p *linkPath) cut(c math3d.Vec3, l *StaticLight) math3d.Vec3 {
	if p == nil || l.SpecularCut == 0 {
		return c
	}
	return mulVec3(c, uncutShare(l.SpecularCut, p.diffuse))
}

// uncutShare returns how much of a light with SpecularCut cut a surface still reflects where diffuse is the share its lobes other than the specular ones have.
func uncutShare(cut float32, diffuse math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3One().Sub(math3d.Vec3One().Sub(diffuse).Scale(cut))
}

// cutsSpecular reports whether one of lights has a SpecularCut.
func cutsSpecular(lights []StaticLight) bool {
	for i := range lights {
		if lights[i].SpecularCut != 0 {
			return true
		}
	}
	return false
}

// skips reports whether the current ray must not add light i, l, where the ray itself reaches it. A nil p skips nothing.
func (p *linkPath) skips(i int, l *StaticLight) bool {
	return p != nil && p.links != nil && p.excludes(i, l)
}

func (p *linkPath) excludes(i int, l *StaticLight) bool {
	if !p.links.illuminates(i, p.layer) {
		return true
	}
	if !p.refracted {
		return p.past && p.links.blockers(i) != 0
	}
	return p.past && p.links.carries(i, p.glass, p.source) || p.straight && l.hasExtent() && p.links.illuminates(i, p.source)
}

// lightsPast returns the radiance of the lights with blockers that ray r reaches before far, seen past the meshes that do not block them, as light sampling sees them: weighing r against it by the power heuristic with bsdfPdf, the density r was sampled with, stays unbiased only if both agree on what is visible. A refracted ray, which light sampling has no counterpart for, sees the scene as it is instead (see skips), or each sheet of glass it crosses would show it the same light again.
func (rt *rayTracer) lightsPast(r Ray, far, bsdfPdf float32, p *linkPath, lightCtx *lightTreeContext) math3d.Vec3 {
	var out math3d.Vec3
	if !rt.links.masksShadows() || p.refracted || !p.past {
		return out
	}
	for i := range rt.lights {
		l := &rt.lights[i]
		if rt.links.blockers(i) == 0 || !l.hasExtent() || !rt.links.illuminates(i, p.layer) {
			continue
		}
		var c math3d.Vec3
		var t float32
		if l.isSphere() {
			c = rt.sphereLightAlong(i, r, 0, far, bsdfPdf, lightCtx)
			t, _ = l.sphereDistance(r.Origin, r.Dir, false)
		} else {
			area := *l
			if !l.narrowed() {
				// The widest cone that is one: spreadLightAlong takes the tangent of half of it.
				area.Spread = math.Nextafter32(math.Pi, 0)
			}
			pmf := float32(1)
			if bsdfPdf > 0 {
				pmf = rt.lightTreePMF(i, lightCtx)
			}
			c = area.spreadLightAlong(r, 0, far, bsdfPdf, pmf)
			dir, _ := areaLightAxes(l.Direction, l.Right)
			t = l.Position.Sub(r.Origin).Dot(dir) / dir.Dot(r.Dir)
		}
		c = p.cut(c, l)
		if c != (math3d.Vec3{}) && !rt.lightOccluded(i, r, r.start, shadowReach(t, rayBias(maxAbs(r.Origin)))) {
			out = out.Add(c)
			rt.rec.reaches(i, c, 1)
		}
	}
	return out
}
