package lightbake

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// hairVertex is a path's vertex on a strand traced as a curve.
type hairVertex struct {
	bsdf hairBSDF
	pos  math3d.Vec3
	// axis is the strand's tangent toward the tip, front the direction to the viewer across it, and side the third axis of the frame.
	axis, front, side vec3d
	// offset runs from the strand's axis to pos, and radius is the strand's there.
	offset vec3d
	radius float64
	strand int32
	// layer is the fur's render layer for light linking, 0 without links (see lightLinks.layer).
	layer uint32
}

// hairAt works out the shading of r's curve hit.
func (rt *rayTracer) hairAt(r Ray, hit *Hit) hairVertex {
	set := rt.bvh.curves
	p := &set.pieces[hit.curve-1]
	pa := toVec3d(p.p0)
	ba := toVec3d(p.p1).sub(pa)
	pos := toVec3d(r.Origin).add(toVec3d(r.Dir).scale(float64(hit.T)))
	k := min(max(pos.sub(pa).dot(ba)/ba.dot(ba), 0), 1)
	hv := hairVertex{pos: hit.Pos, strand: p.strand, radius: float64(p.r0) + (float64(p.r1)-float64(p.r0))*k}
	hv.axis = toVec3d(p.t0).scale(1 - k).add(toVec3d(p.t1).scale(k))
	if l := hv.axis.length(); l > 1e-6 {
		hv.axis = hv.axis.scale(1 / l)
	} else {
		hv.axis = ba.scale(1 / ba.length())
	}
	hv.offset = pos.sub(pa.add(ba.scale(k)))
	hv.offset = hv.offset.sub(hv.axis.scale(hv.offset.dot(hv.axis)))

	v := toVec3d(r.Dir).scale(-1 / toVec3d(r.Dir).length())
	sinO := v.dot(hv.axis)
	h := 0.0
	hv.front = v.sub(hv.axis.scale(sinO))
	if l := hv.front.length(); l > 1e-6 {
		hv.front = hv.front.scale(1 / l)
		hv.side = hv.axis.cross(hv.front)
		if hv.radius > 0 {
			// How far to the side of the axis the ray passes: the sine of the angle from the surface normal to the viewer.
			h = -hv.offset.dot(hv.side) / hv.radius
		}
	} else {
		// Looking along the strand, every side is alike.
		t, b := orthonormalBasis(hv.axis.vec3())
		hv.front, hv.side = toVec3d(t), toVec3d(b)
	}
	f := &set.furs[p.fur]
	if rt.links != nil {
		hv.layer = f.layer
	}
	u := p.u0 + (p.u1-p.u0)*float32(k)
	hv.bsdf = newHairBSDF(&set.model, set.model.absorption(f.root.Add(f.tip.Sub(f.root).Scale(u))), sinO, h)
	return hv
}

// lightContext is where the light tree picks the lights hv samples, and weighs those its sampled rays reach: a fiber takes light from every side, so it has no normal.
func (hv *hairVertex) lightContext() lightTreeContext {
	return lightTreeContext{pos: hv.pos, layer: hv.layer}
}

// ray returns the ray leaving the vertex in direction dir. The BSDF already carried light through the fiber, so the ray passes through the vertex's own strand for as long as it needs to leave it; the margin covers a strand that bends along with the ray.
func (hv *hairVertex) ray(dir math3d.Vec3) Ray {
	r := Ray{Origin: hv.pos, Dir: dir, skipStrand: hv.strand, skipDist: math.MaxFloat32}
	d := toVec3d(dir)
	d = d.sub(hv.axis.scale(d.dot(hv.axis)))
	if a := d.dot(d); a > 1e-12 {
		b := hv.offset.dot(d)
		c := min(hv.offset.dot(hv.offset)-hv.radius*hv.radius, 0)
		r.skipDist = float32(min(2*(math.Sqrt(b*b-a*c)-b)/a+2*hv.radius, math.MaxFloat32))
	}
	return r
}

// eval returns the BSDF times the cosine toward dir, and the density with which sample draws dir.
func (hv *hairVertex) eval(dir math3d.Vec3) (math3d.Vec3, float32) {
	d := toVec3d(dir)
	return hv.bsdf.eval(d.dot(hv.axis), math.Atan2(d.dot(hv.side), d.dot(hv.front)))
}

// sample draws four random numbers and returns the ray a path goes on with, its throughput weight and its density.
func (hv *hairVertex) sample(rng *texelRNG) (Ray, math3d.Vec3, float32, bool) {
	sinI, phi := hv.bsdf.sample(rng.float32(), rng.float32(), rng.float32(), rng.float32())
	cosI := math.Sqrt(max(1-sinI*sinI, 0))
	s, c := math.Sincos(phi)
	dir := hv.axis.scale(sinI).add(hv.front.scale(cosI * c)).add(hv.side.scale(cosI * s)).vec3()
	f, pdf := hv.eval(dir)
	if !(pdf > 0) || !isFinite32(pdf) {
		return Ray{}, math3d.Vec3{}, 0, false
	}
	return hv.ray(dir), f.Scale(1 / pdf), pdf, true
}

// scatterLight returns the radiance toward the viewer that the lights and emissive surfaces scatter at ctx.pos, a point on a strand or in a volume, from every side: directLight for what has no surface. ctx also holds the point's light-linking layer, and picks the lights as the light tree weighs those that rays sampled there reach. eval returns the scattering function times the cosine toward a direction and the density with which it is sampled, and leave the ray that leaves the point in a direction. With mis set the path goes on from the point, so lights with an extent are weighted against sampling that function by the power heuristic.
//
// Neither hair nor a volume gathers caustic photons, whose density is measured on surfaces, so light through glass reaches them straight along the shadow ray (see CameraRenderOptions.TransmissiveShadows) even when caustics carry it to the surfaces around.
func (rt *rayTracer) scatterLight(ctx lightTreeContext, eval func(math3d.Vec3) (math3d.Vec3, float32), leave func(math3d.Vec3) Ray, mis bool, rng *texelRNG, query *rayQuery) math3d.Vec3 {
	var out math3d.Vec3
	// light adds what radiance times solid angle c from light li (-1 for an emissive surface) in direction dir scatters, lightPdf being the density of choosing dir, or 0 for a light no sampled direction meets, and clamp bounds the result as directLight bounds an emissive sample. sphere tells a sphere light, which a sampled direction that refracts in glass this shadow ray crossed no longer counts (see shapedLightsAlong), so this estimate carries it all, as in directLight.
	light := func(li int, dir math3d.Vec3, maxT float32, c math3d.Vec3, lightPdf float32, clamp, sphere bool) {
		f, pdf := eval(dir)
		f = mulVec3(f, c)
		if !(f.X > 0 || f.Y > 0 || f.Z > 0) {
			return
		}
		ray := leave(dir)
		vis, lit := rt.shadowVisibility(query, ray, shadowTMin, maxT, false, li, rng)
		if !lit {
			return
		}
		if mis && lightPdf > 0 && !(sphere && (vis != math3d.Vec3One() || rt.transmissiveShadows && rt.hasTransmissive && rt.bvh.Occluded(ray, shadowTMin, maxT))) {
			f = f.Scale(powerHeuristic(lightPdf, pdf))
		}
		if clamp {
			f = clampRadiance(f)
		}
		out = out.Add(mulVec3(f, vis))
	}
	// evalLight adds light i, chosen with probability pmf, as directLight's evalLight does.
	evalLight := func(i int, pmf float32) {
		if !rt.links.illuminates(i, ctx.layer) {
			return
		}
		l := &rt.lights[i]
		if l.hasExtent() {
			// Area lights, narrowed ones included, and point and spot lights with a Radius, sampled as directLight samples them.
			if as, ok := rt.sampleExtentLight(i, ctx.pos, rng); ok {
				lightPdf := pmf * as.distSq / (as.area * as.cosEmit)
				c := l.Color.Scale(l.Intensity * as.window * as.cosEmit / max(as.distSq, 1e-4) / pmf)
				if as.tinted {
					c = mulVec3(c, as.tint)
				}
				light(i, as.toLight, max(as.dist-rayNormalBias, shadowTMin), c, lightPdf, false, l.isSphere())
			}
			return
		}
		dir, atten, maxT, ok := punctualLight(l, ctx.pos)
		if l.Kind == LightDirectional && l.Angle > 0 {
			dir, ok = sampleSunLight(l, rng)
			atten, maxT = 1, float32(math.Inf(1))
		}
		if !ok {
			return
		}
		c := l.Color.Scale(l.Intensity * atten / pmf)
		if cookie, has := rt.evalSpotCookie(i, ctx.pos); has {
			c = mulVec3(c, cookie)
		}
		light(i, dir, maxT, c, 0, false, false)
	}
	if rt.lightTree != nil {
		for _, i := range rt.lightTree.distant {
			evalLight(i, 1)
		}
		if i, pmf, ok := rt.lightTree.sample(&ctx, rng.float32()); ok {
			evalLight(i, pmf)
		}
	} else {
		for i := range rt.lights {
			evalLight(i, 1)
		}
	}
	if len(rt.emissives) > 0 {
		et, tri, q, b1, b2 := rt.pickEmissive(rng)
		delta := q.Sub(ctx.pos)
		distSq := delta.LenSq()
		if distSq < 1e-6 {
			return out
		}
		dist := float32(math.Sqrt(float64(distSq)))
		dir := delta.Scale(1 / dist)
		cosEmit := -tri.faceNormal.Dot(dir)
		if tri.doubleSided {
			cosEmit = abs32(cosEmit)
		}
		if cosEmit > 0 {
			lightPdf := max(et.pdfA, 1e-12) * distSq / cosEmit
			// Only the last vertex needs the bound: elsewhere the weight keeps samples close to an emitter finite.
			light(-1, dir, dist-rayNormalBias*2, rt.emissionOn(tri, b1, b2).Scale(1/lightPdf), lightPdf, !mis, false)
		}
	}
	return out
}
