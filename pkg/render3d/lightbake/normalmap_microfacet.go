package lightbake

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// maxMicrosurfaceBounces bounds how many times a path scatters off the perturbed facet inside the microsurface before it leaves.
const maxMicrosurfaceBounces = 16

// minMicrosurfaceCos is the smallest cosine between a normal-mapped normal and the unperturbed one that microfacet-based normal mapping models; a steeper normal falls back to ensureValidReflection, since the tangent facet's projected area grows without bound as the cosine reaches 0.
const minMicrosurfaceCos = 0.02

// microsurface shades a normal-mapped camera path vertex. Its glossy lobes (GGX specular, clearcoat and transmission) go through microfacet-based normal mapping (Schüssler et al. 2017, "Microfacet-based Normal Mapping for Robust Monte Carlo Path Tracing"): the surface under the unperturbed normal ng is a microsurface of two facets, the perturbed facet wp, which carries those lobes, and the tangent facet wt, a perfect mirror standing perpendicular to the surface. The view direction v reaches wp directly with probability lambdaP and by way of wt otherwise. What wp reflects upward leaves the surface or, with probability 1 - G1, reflects off wt once and then leaves; what it reflects downward reflects off wt back onto wp, which scatters it again, a random walk the paper truncates and this one follows. Mirroring in wt keeps a direction's height above the surface, so every direction the microsurface returns lies above ng and no energy is lost below the triangle, as it is with a bent normal whose GGX lobe still straddles it.
//
// The diffuse lobe shades with nd, wp bent by ensureValidReflection, lit from above nd and from outside the triangle, as before. On the microsurface the tangent facets mirror onto each perturbed facet the light it does not catch itself, so a diffuse wp sees the same irradiance whichever way it leans and the normal map's relief disappears, or inverts under a grazing light; normal-mapped diffuse shading stays the rasterizer's, and still loses the part of its cosine lobe around nd that falls below the triangle, a few percent of a rough dielectric's brightness where the map tilts steeply.
//
// evalCos and pdf cover the diffuse lobe and the glossy paths whose first reflection off wp goes upward, which have closed forms. The glossy paths that reflect downward first have none: sample follows them as a random walk and marks them with a density of 0, so the emitters they hit count in full, and walk draws the same kind of walk for walkEvalCos, which estimates the light its later vertices reflect from a given direction. Light sampling therefore adds walkEvalCos for the lights a continued path cannot reach, punctual lights always and every light at a path's last vertex, and leaves the rest to sample; weighted that way, the two estimate the whole surface without bias.
type microsurface struct {
	ng, fn, wp, wt math3d.Vec3
	// edge tells which side of the triangle reflects light.
	edge terminator
	// tanP is tan of the angle between wp and ng; cosP its cosine.
	cosP, tanP float32
	// bias is how far off the surface rays leave it (see rayBias).
	bias float32
	// v is the view direction, and vt v mirrored in the tangent facet's plane: the direction wp is lit from by the path that reaches it by way of wt.
	v, vt math3d.Vec3
	// lambdaP is the share of the microsurface area visible from v that is the perturbed facet.
	lambdaP float32
	// nd is the normal the diffuse lobe shades with, and pDiffuse the probability that sample picks the diffuse lobe.
	nd       math3d.Vec3
	pDiffuse float32
	// sp and st are wp's lobes seen from v and from vt.
	sp, st surface
	// mat and base are the material, for wp's lobes seen from the directions a random walk reaches it from.
	mat  *Material
	base math3d.Vec3
}

// newMicrosurface builds the microsurface of material m with base color base, unperturbed normal ng, face normal fn and normal-mapped normal wp, seen from v. It reports false when wp is within float precision of ng, more than acos(minMicrosurfaceCos) away from it, or v does not see the front of ng, and for a material with sheen or subsurface, whose lobes it does not split between the facets, so the caller shades it with the bent normal.
func newMicrosurface(m *Material, base, ng, fn, wp, v math3d.Vec3) (microsurface, bool) {
	if m.Sheen.Color != [3]float32{} || m.Subsurface.Amount > 0 {
		return microsurface{}, false
	}
	cosP := wp.Dot(ng)
	if !(cosP > minMicrosurfaceCos) || !(v.Dot(ng) > 0) {
		return microsurface{}, false
	}
	x := wp.Sub(ng.Scale(cosP))
	sinP := x.Len()
	if !(sinP > 1e-6) {
		return microsurface{}, false
	}
	ms := microsurface{ng: ng, fn: fn, wp: wp, wt: x.Scale(-1 / sinP), cosP: cosP, tanP: sinP / cosP, v: v, mat: m, base: base}
	ms.vt = ms.mirror(v)
	ms.lambdaP = ms.perturbedShare(v)
	ms.nd = ensureValidReflection(fn, v, wp)
	sd := newSurface(m, base, ms.nd.Dot(v))
	ms.pDiffuse = sd.pDiffuse
	ms.sp = newSurface(m, base, wp.Dot(v))
	ms.st = newSurface(m, base, wp.Dot(ms.vt))
	return ms, true
}

// mirror reflects w in the tangent facet's plane; its component along ng is unchanged.
func (ms *microsurface) mirror(w math3d.Vec3) math3d.Vec3 {
	return w.Sub(ms.wt.Scale(2 * w.Dot(ms.wt)))
}

// projectedAreas returns the areas of the perturbed and tangent facets per unit of geometric surface, projected onto direction w and clamped at 0 for a facet facing away from it.
func (ms *microsurface) projectedAreas(w math3d.Vec3) (ap, at float32) {
	return max(w.Dot(ms.wp), 0) / ms.cosP, max(w.Dot(ms.wt), 0) * ms.tanP
}

// perturbedShare returns the share of the microsurface area visible from w that is the perturbed facet.
func (ms *microsurface) perturbedShare(w math3d.Vec3) float32 {
	ap, at := ms.projectedAreas(w)
	if !(ap+at > 0) {
		return 0
	}
	return ap / (ap + at)
}

// escapes returns G1(w, wp), the probability that a ray leaving the perturbed facet in direction w leaves the surface rather than hitting the tangent facet.
func (ms *microsurface) escapes(w math3d.Vec3) float32 {
	z := w.Dot(ms.ng)
	if w.Dot(ms.wp) <= 0 || z <= 0 {
		return 0
	}
	ap, at := ms.projectedAreas(w)
	return min(1, z/(ap+at))
}

// microPath is a way the microsurface can send light from l to v after one reflection off wp: the lobes that reflect it (sp or st), the direction wp is lit from (v or vt), the direction wp reflects toward (l, or l mirrored when the light reaches l by way of wt), and the probability of the path's facet choice and escape.
type microPath struct {
	s      *surface
	vi, lo math3d.Vec3
	p      float32
}

// paths returns the ways from l to v and how many there are, without those whose probability is 0. They come back in an array, since a function called for each of them would be handed ms's lobes through a func value and so move every microsurface to the heap.
func (ms *microsurface) paths(l math3d.Vec3) (out [4]microPath, n int) {
	esc, lt, trapped := ms.exits(l)
	for i, share := range [2]float32{ms.lambdaP, 1 - ms.lambdaP} {
		if !(share > 0) {
			continue
		}
		s, vi := &ms.sp, ms.v
		if i == 1 {
			s, vi = &ms.st, ms.vt
		}
		if esc > 0 {
			out[n] = microPath{s, vi, l, share * esc}
			n++
		}
		if trapped > 0 {
			out[n] = microPath{s, vi, lt, share * trapped}
			n++
		}
	}
	return out, n
}

// exits returns how light from l reaches wp: directly with probability esc, G1(l, wp), and by way of the tangent facet, from lt, with probability trapped (0 when l does not see wt).
func (ms *microsurface) exits(l math3d.Vec3) (esc float32, lt math3d.Vec3, trapped float32) {
	esc = ms.escapes(l)
	if l.Dot(ms.wt) > 0 {
		lt = ms.mirror(l)
		trapped = 1 - ms.escapes(lt)
	}
	return esc, lt, trapped
}

// diffuseCos returns the diffuse lobe's cosine to nd for l, or 0 when l is below nd or not outside the triangle. On a smooth-shaded mesh the interpolated normal tells that side, so the light ends along the terminator of the rounded surface however coarse the mesh is, and a mapped normal leaning toward a light beyond it stays dark, as it does on a mesh fine enough for the two normals to agree.
func (ms *microsurface) diffuseCos(l math3d.Vec3) float32 {
	if c := ms.nd.Dot(l); c > 0 && ms.edge.over(ms.ng, ms.fn, l) {
		return c
	}
	return 0
}

// evalCos returns the surface's BSDF for v and l times l's cosine: what light arriving from l with unit radiance reflects toward v. It is render3d.EvaluatePBR's diffuse term on nd, plus its glossy terms on wp along each path weighted by the path's probability.
func (ms *microsurface) evalCos(l math3d.Vec3) math3d.Vec3 {
	var out math3d.Vec3
	if c := ms.diffuseCos(l); c > 0 {
		d, _ := ms.sp.lobes(ms.nd, ms.v, l)
		out = d.Scale(c)
	}
	paths, n := ms.paths(l)
	for i := range paths[:n] {
		p := &paths[i]
		if c := ms.wp.Dot(p.lo); c > 0 {
			_, g := p.s.lobes(ms.wp, p.vi, p.lo)
			out = out.Add(g.Scale(c * p.p))
		}
	}
	return out
}

// pdf returns the solid-angle density with which sample picks the diffuse lobe and reflects toward l, plus that with which it picks the glossy lobes and they reflect toward l after one reflection off wp.
func (ms *microsurface) pdf(l math3d.Vec3) float32 {
	var glossy float32
	paths, n := ms.paths(l)
	for i := range paths[:n] {
		p := &paths[i]
		glossy += p.p * p.s.glossyPdf(ms.wp, p.vi, p.lo)
	}
	return ms.pDiffuse*ms.diffuseCos(l)*invPi + (1-ms.pDiffuse)*glossy
}

// sample draws the direction a path leaves the surface at pos in, fn being the triangle's face normal. With probability pDiffuse it samples the diffuse lobe around nd; otherwise it picks the facet v reaches and one of wp's glossy lobes, refracting through a GGX microfacet normal around wp or reflecting. A reflection heading up leaves, by way of the tangent facet if it does not escape; one heading down reflects off the tangent facet back onto wp, which scatters it again. It returns the ray, the throughput weight (occlusion scales reflected light), the solid-angle density pdf reports for a reflected direction it covers, for weighting the emitters the ray reaches against light sampling (0 for a refraction or a longer walk, whose emitters count in full), and whether the lobe was diffuse; it reports false when the path ends on the microsurface or the direction does not leave the surface on the sampled side.
func (ms *microsurface) sample(pos, fn math3d.Vec3, ior, occlusion float32, rng *texelRNG) (Ray, math3d.Vec3, float32, bool, bool) {
	fail := func() (Ray, math3d.Vec3, float32, bool, bool) { return Ray{}, math3d.Vec3{}, 0, false, false }
	if rng.float32() < ms.pDiffuse {
		u1, u2 := rng.float32(), rng.float32()
		l := sampleCosineHemisphere(ms.nd, u1, u2)
		if ms.diffuseCos(l) <= 0 {
			return fail()
		}
		d, _ := ms.sp.lobes(ms.nd, ms.v, l)
		return Ray{Origin: pos.Add(fn.Scale(ms.bias)), Dir: l, start: closeBias(ms.bias)}, d.Scale(math.Pi / ms.pDiffuse * occlusion), ms.pdf(l), true, true
	}
	s, vi := &ms.sp, ms.v
	if rng.float32() >= ms.lambdaP {
		s, vi = &ms.st, ms.vt
	}
	rng.open(setGlossy, 3)
	w := math3d.Vec3One().Scale(1 / (1 - ms.pDiffuse))
	var walk surface
	for bounce := 0; ; bounce++ {
		g := s.glossyShare()
		if !(g > 0) {
			return fail()
		}
		u := rng.float32() * g
		u1, u2 := rng.float32(), rng.float32()
		if u < s.pTrans {
			h := sampleGGXVisibleNormal(ms.wp, vi, s.alpha, u1, u2)
			t, ok := refractDir(vi, h, 1/effectiveIOR(ior))
			if !ok || t.Dot(fn) >= 0 || t.Dot(ms.ng) >= 0 {
				return fail()
			}
			w = mulVec3(w, s.transmissionWeight(vi, h).Scale(smithG1(-ms.wp.Dot(t), s.alpha)*g/s.pTrans))
			return Ray{Origin: pos.Sub(fn.Scale(ms.bias)), Dir: t, start: closeBias(ms.bias)}, w, 0, false, true
		}
		l, _ := s.sampleReflect(ms.wp, vi, s.pDiffuse+(u-s.pTrans), u1, u2)
		c := ms.wp.Dot(l)
		if c <= 0 {
			return fail()
		}
		pdf := s.glossyPdf(ms.wp, vi, l)
		if !(pdf > 0) {
			return fail()
		}
		_, gl := s.lobes(ms.wp, vi, l)
		w = mulVec3(w, gl.Scale(c/pdf))
		// Leaving wp, l heads into the tangent facet when l.wt < 0, and always does when it heads down.
		if l.Dot(ms.ng) > 0 {
			if rng.float32() >= ms.escapes(l) {
				if l.Dot(ms.wt) >= 0 {
					return fail()
				}
				l = ms.mirror(l)
			}
			if !ms.edge.over(ms.ng, fn, l) {
				return fail()
			}
			var full float32
			if bounce == 0 {
				full = ms.pdf(l)
				if !(full > 0) || math.IsInf(float64(full), 0) {
					return fail()
				}
			}
			return Ray{Origin: pos.Add(fn.Scale(ms.bias)), Dir: l, start: closeBias(ms.bias)}, w.Scale(occlusion), full, false, true
		}
		if bounce+1 >= maxMicrosurfaceBounces || l.Dot(ms.wt) >= 0 || (w.X < 1e-4 && w.Y < 1e-4 && w.Z < 1e-4) {
			return fail()
		}
		// Off the tangent facet the ray keeps heading down, so it lands on wp again, lit from the mirrored direction.
		vi = ms.mirror(l).Scale(-1)
		if !(ms.wp.Dot(vi) > 0) {
			return fail()
		}
		walk = newSurface(ms.mat, ms.base, ms.wp.Dot(vi))
		s = &walk
	}
}

// walkVertex is a vertex of a random walk inside the microsurface after the path's first reflection off wp went down: wp lit again from vi, reached with throughput w.
type walkVertex struct {
	vi, w math3d.Vec3
}

// walk draws one random walk of the glossy paths that reflect downward off wp first, as sample's glossy branch does: it picks the facet v reaches, then reflects off wp and, while the reflection heads down, off wt back onto wp. It stores in buf the vertices where the walk lands on wp again and returns how many. The walk ends where a reflection heads up, since evalCos covers the first such reflection in closed form and walkEvalCos the later ones, and where it picks transmission, which reflects nothing. A vertex's throughput divides by the density its directions were drawn with, not by the probability of picking the glossy lobes, so walkEvalCos estimates the reflected light itself.
func (ms *microsurface) walk(rng *texelRNG, buf *[maxMicrosurfaceBounces]walkVertex) int {
	s, vi := &ms.sp, ms.v
	if rng.float32() >= ms.lambdaP {
		s, vi = &ms.st, ms.vt
	}
	w := math3d.Vec3One()
	var cur surface
	n := 0
	for n+1 < maxMicrosurfaceBounces {
		g := s.glossyShare()
		if !(g > 0) {
			break
		}
		u := rng.float32() * g
		u1, u2 := rng.float32(), rng.float32()
		if u < s.pTrans {
			break
		}
		l, _ := s.sampleReflect(ms.wp, vi, s.pDiffuse+(u-s.pTrans), u1, u2)
		c := ms.wp.Dot(l)
		if c <= 0 || l.Dot(ms.ng) > 0 || l.Dot(ms.wt) >= 0 {
			break
		}
		pdf := s.glossyPdf(ms.wp, vi, l)
		if !(pdf > 0) {
			break
		}
		_, gl := s.lobes(ms.wp, vi, l)
		w = mulVec3(w, gl.Scale(c/pdf))
		if w.X < 1e-4 && w.Y < 1e-4 && w.Z < 1e-4 {
			break
		}
		// Off the tangent facet the ray keeps heading down, so it lands on wp again, lit from the mirrored direction.
		vi = ms.mirror(l).Scale(-1)
		if !(ms.wp.Dot(vi) > 0) {
			break
		}
		buf[n] = walkVertex{vi: vi, w: w}
		n++
		cur = newSurface(ms.mat, ms.base, ms.wp.Dot(vi))
		s = &cur
	}
	return n
}

// walkEvalCos estimates, from the vertices of one walk, what light arriving from l with unit radiance reflects toward v along the glossy paths that reflect downward off wp first: at each vertex wp reflects it, reached from l directly or by way of wt, toward the vertex's vi, weighted by the walk's throughput there. Added to evalCos it estimates the whole surface's BSDF times l's cosine.
func (ms *microsurface) walkEvalCos(verts []walkVertex, l math3d.Vec3) math3d.Vec3 {
	var out math3d.Vec3
	if len(verts) == 0 {
		return out
	}
	esc, lt, trapped := ms.exits(l)
	for i := range verts {
		wv := &verts[i]
		if c := ms.wp.Dot(l); esc > 0 && c > 0 {
			_, g := ms.sp.lobes(ms.wp, wv.vi, l)
			out = out.Add(mulVec3(wv.w, g.Scale(c*esc)))
		}
		if c := ms.wp.Dot(lt); trapped > 0 && c > 0 {
			_, g := ms.sp.lobes(ms.wp, wv.vi, lt)
			out = out.Add(mulVec3(wv.w, g.Scale(c*trapped)))
		}
	}
	return out
}

// glossyShare returns the probability that s samples a lobe other than the diffuse one.
func (s *surface) glossyShare() float32 {
	return s.pSpec + s.pCoat + s.pTrans
}

// glossyPdf returns the solid-angle density with which s reflects toward l through its specular and clearcoat lobes, given that it samples a lobe other than the diffuse one.
func (s *surface) glossyPdf(n, v, l math3d.Vec3) float32 {
	g := s.glossyShare()
	ndotl, ndotv := n.Dot(l), n.Dot(v)
	if !(g > 0) || ndotl <= 0 || ndotv <= 0 {
		return 0
	}
	h := v.Add(l)
	hl := h.Len()
	if hl <= 1e-8 {
		return 0
	}
	ndoth := max(n.Dot(h.Scale(1/hl)), 0)
	var pdf float32
	if s.pSpec > 0 {
		pdf += s.pSpec * ggxReflectPdf(ndoth, ndotv, s.alpha)
	}
	if s.pCoat > 0 {
		pdf += s.pCoat * ggxReflectPdf(ndoth, ndotv, s.ccAlpha)
	}
	return pdf / g
}

// pbrLobes returns render3d.EvaluatePBR(n, v, l, *m) split into its diffuse term and its glossy terms, GGX specular and clearcoat, for the isotropic materials without rim lighting that the tracer shades; the two add up to surface.evalReflect's result, which is zero for a normal facing away from v.
func pbrLobes(n, v, l math3d.Vec3, m *render3d.PBRMaterial) (diffuse, glossy math3d.Vec3) {
	ndotl := n.Dot(l)
	ndotvRaw := n.Dot(v)
	if ndotl <= 0 || ndotvRaw <= 0 {
		return math3d.Vec3{}, math3d.Vec3{}
	}
	ndotv := max(ndotvRaw, 1e-4)
	metal := math3d.Clamp(m.Metallic, 0, 1)
	r := math3d.Clamp(m.Roughness, minPerceptualRoughness, 1)
	a2 := r * r * r * r
	const pi = float32(3.14159265)
	f0d := dielectricF0(m.IOR)
	f0 := math3d.Vec3{X: f0d + (m.BaseColor.X-f0d)*metal, Y: f0d + (m.BaseColor.Y-f0d)*metal, Z: f0d + (m.BaseColor.Z-f0d)*metal}
	kd := (1 - metal) * (1 - math3d.Clamp(m.Transmission, 0, 1)) / pi
	cc := math3d.Clamp(m.Clearcoat, 0, 1)
	atten := float32(1)
	if cc > 0 {
		atten = 1 - cc*schlickScalar(0.04, math3d.Clamp(ndotv, 0, 1))
	}
	hRaw := v.Add(l)
	hLen2 := hRaw.LenSq()
	if hLen2 <= 1e-8 {
		diffuse = math3d.Vec3{X: (1 - f0.X) * m.BaseColor.X * kd, Y: (1 - f0.Y) * m.BaseColor.Y * kd, Z: (1 - f0.Z) * m.BaseColor.Z * kd}
		return diffuse.Scale(atten), math3d.Vec3{}
	}
	h := hRaw.Scale(float32(1 / math.Sqrt(float64(hLen2))))
	ndoth := max(n.Dot(h), 0)
	vdoth := max(v.Dot(h), 0)
	denom := ndoth*ndoth*(a2-1) + 1
	d := a2 / (pi * denom * denom)
	gv := ndotl * float32(math.Sqrt(float64(ndotv*ndotv*(1-a2)+a2)))
	gl := ndotv * float32(math.Sqrt(float64(ndotl*ndotl*(1-a2)+a2)))
	dv := d * 0.5 / max(gv+gl, 1e-6)
	f := schlick(f0, math3d.Clamp(vdoth, 0, 1))
	diffuse = math3d.Vec3{X: (1 - f.X) * m.BaseColor.X * kd, Y: (1 - f.Y) * m.BaseColor.Y * kd, Z: (1 - f.Z) * m.BaseColor.Z * kd}.Scale(atten)
	glossy = f.Scale(dv * atten)
	if cc > 0 {
		ccR := math3d.Clamp(m.ClearcoatRoughness, minPerceptualRoughness, 1)
		ccA2 := ccR * ccR * ccR * ccR
		ccDenom := ndoth*ndoth*(ccA2-1) + 1
		ccD := ccA2 / (pi * ccDenom * ccDenom)
		ccGv := ndotl * float32(math.Sqrt(float64(ndotv*ndotv*(1-ccA2)+ccA2)))
		ccGl := ndotv * float32(math.Sqrt(float64(ndotl*ndotl*(1-ccA2)+ccA2)))
		ccSpec := cc * schlickScalar(0.04, math3d.Clamp(vdoth, 0, 1)) * ccD * 0.5 / max(ccGv+ccGl, 1e-6)
		glossy = glossy.Add(math3d.Vec3{X: ccSpec, Y: ccSpec, Z: ccSpec})
	}
	return diffuse, glossy
}
