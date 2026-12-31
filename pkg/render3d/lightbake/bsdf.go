package lightbake

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// minPerceptualRoughness is the smallest roughness render3d.EvaluatePBR shades with, so the narrowest GGX lobe the tracer samples is the one the rasterizer draws.
const minPerceptualRoughness = 0.045

// surface is a camera path vertex's material: the render3d.PBRMaterial render3d.EvaluatePBR shades for the reflection lobes, the GGX alphas, and the probability of sampling each lobe.
type surface struct {
	pbr     render3d.PBRMaterial
	alpha   float32 // base GGX alpha, roughness squared as in render3d.EvaluatePBR
	ccAlpha float32 // clearcoat GGX alpha
	f0      math3d.Vec3
	spec    specularFresnel // set when Material.Specular or Material.Iridescence changes the Fresnel term f0 and f90 = 1 describe
	ccAtten float32         // 1 - clearcoat * F_coat(n.v): the share of light the coat lets through to the base
	// ss is the subsurface lobe's albedo, Subsurface.Amount of the base color the rasterizer leaves to diffuse light, tinted by Subsurface.Color; ssWrap is its wrap width, or -1 for a thin surface, as render3d.SubsurfaceWrap returns it for the curvature at the hit. When randomWalkSub is true, ss holds the clamped target diffuse albedo and ssEntry is the entry transmission share (1 - F) * ccAtten * amount * (1 - metal) * (1 - tr).
	ss            math3d.Vec3
	ssWrap        float32
	ssEntry       float32
	randomWalkSub bool
	// lambertExit marks a unit-albedo Lambertian exit vertex for random-walk subsurface scattering (f = 1/pi, no Fresnel or specular).
	lambertExit bool
	// matte marks a surface dropGlossy left without specular and clearcoat reflections.
	matte bool
	// layer is the surface's render layer for light linking, 0 when no light is linked.
	layer uint32
	// bias is how far off the surface rays leave it (see rayBias).
	bias float32
	// edge tells which side of the vertex reflects light and where rays that skim it start.
	edge terminator
	// Lobe sampling probabilities; they sum to 1, or are all 0 for a surface that reflects and transmits nothing.
	pDiffuse, pSpec, pCoat, pTrans, pSub float32
}

// newSurface builds the vertex material from m with base color base (texture applied) for n.v = ndotv. Each lobe is sampled in proportion to the luminance of the energy it carries at that view angle.
func newSurface(m *Material, base math3d.Vec3, ndotv float32) surface {
	return newSurfaceWithSubsurface(m, base, ndotv, false)
}

func newSurfaceWithSubsurface(m *Material, base math3d.Vec3, ndotv float32, randomWalkSub bool) surface {
	ior := m.IOR
	if !(ior > 0) || !isFinite32(ior) {
		ior = 0
	}
	base = math3d.Vec3{X: nonNegativeOrZero(base.X), Y: nonNegativeOrZero(base.Y), Z: nonNegativeOrZero(base.Z)}
	s := surface{pbr: render3d.PBRMaterial{
		BaseColor:          base,
		Metallic:           unitOrZero(m.Metallic),
		Roughness:          m.Roughness,
		Clearcoat:          unitOrZero(m.Clearcoat),
		ClearcoatRoughness: m.ClearcoatRoughness,
		Transmission:       unitOrZero(m.Transmission),
		IOR:                ior,
		Sheen:              m.Sheen,
		Anisotropy:         m.Anisotropy, Tangent: m.tangent,
		Subsurface: m.Subsurface, Curvature: m.curvature,
	}}
	s.alpha = ggxAlpha(m.Roughness)
	s.ccAlpha = ggxAlpha(m.ClearcoatRoughness)
	metal, tr, cc := s.pbr.Metallic, s.pbr.Transmission, s.pbr.Clearcoat
	f0d := dielectricF0(m.IOR)
	s.f0 = math3d.Vec3{X: f0d + (base.X-f0d)*metal, Y: f0d + (base.Y-f0d)*metal, Z: f0d + (base.Z-f0d)*metal}
	ndotv = math3d.Clamp(ndotv, 1e-4, 1)
	fv := luminance(schlick(s.f0, ndotv))
	taken, weighed := fv, fv // what the specular lobe keeps from the base, and the same as the weights of the base's lobes take it
	if m.Specular.active() || m.Iridescence.active() {
		fv, taken, weighed = s.layerSpecular(m, ndotv)
	}
	ccF := cc * schlickScalar(0.04, ndotv)
	s.ccAtten = 1 - ccF
	baseLum := max(luminance(base), 0)
	wSpec := fv * s.ccAtten
	wDiff := (1 - metal) * (1 - tr) * baseLum * (1 - weighed) * s.ccAtten
	wTrans := (1 - metal) * tr * baseLum * (1 - weighed) * s.ccAtten
	wCoat := ccF
	var wSub float32
	if a := unitOrZero(m.Subsurface.Amount); a > 0 {
		if randomWalkSub {
			s.randomWalkSub = true
			s.ss = math3d.Vec3{X: unitOrZero(base.X), Y: unitOrZero(base.Y), Z: unitOrZero(base.Z)}
			s.ssEntry = a * (1 - metal) * (1 - tr) * (1 - taken) * s.ccAtten
			wDiff *= 1 - a
			wSub = s.ssEntry * max(luminance(s.ss), 0)
		} else {
			// render3d.EvaluatePBR keeps 1 - amount of the diffuse lobe; the rest scatters through the subsurface lobe, which the rasterizer neither attenuates by the coat nor scales by Fresnel.
			k := a * (1 - metal) * (1 - tr)
			c := m.Subsurface.Color
			s.ss = math3d.Vec3{X: base.X * nonNegativeOrZero(c[0]) * k, Y: base.Y * nonNegativeOrZero(c[1]) * k, Z: base.Z * nonNegativeOrZero(c[2]) * k}
			s.ssWrap = render3d.SubsurfaceWrap(m.Subsurface.Radius, m.curvature)
			wDiff *= 1 - a
			wSub = max(luminance(s.ss), 0)
		}
	}
	if c := m.Sheen.Color; nonNegativeOrZero(c[0]) > 0 || nonNegativeOrZero(c[1]) > 0 || nonNegativeOrZero(c[2]) > 0 {
		// The sheen lobe is broad, so the diffuse lobe's cosine sampling covers it.
		wDiff += max(nonNegativeOrZero(c[0]), nonNegativeOrZero(c[1]), nonNegativeOrZero(c[2])) * s.ccAtten
	}
	sum := wSpec + wDiff + wTrans + wCoat + wSub
	if !(sum > 1e-8) || math.IsInf(float64(sum), 0) {
		return s
	}
	s.pDiffuse, s.pSpec, s.pTrans, s.pCoat = wDiff/sum, wSpec/sum, wTrans/sum, wCoat/sum
	if wSub > 0 {
		s.pSub = wSub / sum
	}
	return s
}

// unitOrZero clamps v to [0, 1], reading NaN as 0, as render3d reads a lobe's amount.
func unitOrZero(v float32) float32 {
	if !(v > 0) {
		return 0
	}
	return min(v, 1)
}

// nonNegativeOrZero returns v, or 0 when it is negative, NaN or infinite, as render3d reads a lobe's color and radius.
func nonNegativeOrZero(v float32) float32 {
	if !(v > 0) || math.IsInf(float64(v), 1) {
		return 0
	}
	return v
}

// subsurfaceTerm is render3d's per-light subsurface weight for a light at ndotl: the back-face cosine for a thin surface (wrap < 0), otherwise the energy-conserving wrapped cosine max(ndotl + wrap, 0) / (1 + wrap)^2. Divided by pi it integrates to 1 over the sphere, so it is also the density sampleSub draws directions with.
func subsurfaceTerm(ndotl, wrap float32) float32 {
	if wrap < 0 {
		return max(-ndotl, 0)
	}
	return max(ndotl+wrap, 0) / ((1 + wrap) * (1 + wrap))
}

// subEvalCos returns the light the subsurface lobe scatters toward the viewer per unit radiance arriving from l, cosine included, as the rasterizer adds it per light.
func (s *surface) subEvalCos(n, l math3d.Vec3) math3d.Vec3 {
	return s.ss.Scale(subsurfaceTerm(n.Dot(l), s.ssWrap) * invPi)
}

// sampleSub draws a direction from the subsurface lobe with density subsurfaceTerm / pi: cosine-weighted around -n for a thin surface, and for a solid one with its cosine to n spread over [-wrap, 1] in proportion to cosine + wrap.
func (s *surface) sampleSub(n math3d.Vec3, u1, u2 float32) math3d.Vec3 {
	if s.ssWrap < 0 {
		return sampleCosineHemisphere(n.Scale(-1), u1, u2)
	}
	w := s.ssWrap
	mu := (1+w)*float32(math.Sqrt(float64(max(u1, 0)))) - w
	sinT := float32(math.Sqrt(float64(max(1-mu*mu, 0))))
	phi := 2 * math.Pi * float64(u2)
	t, b := orthonormalBasis(n)
	return t.Scale(sinT * float32(math.Cos(phi))).Add(b.Scale(sinT * float32(math.Sin(phi)))).Add(n.Scale(mu)).Norm()
}

// evalCos returns all the light s sends toward v per unit radiance arriving from l, cosine included: the reflection lobes when l is above n and outside the surface (see terminator.over), and the subsurface lobe, through the back of a thin surface (l below n and fn) or around the terminator of a solid one.
func (s *surface) evalCos(n, fn, v, l math3d.Vec3) math3d.Vec3 {
	var f math3d.Vec3
	ndotl, side := n.Dot(l), l.Dot(fn)
	if ndotl > 0 && s.edge.over(n, fn, l) {
		f = s.evalReflect(n, v, l).Scale(ndotl)
	}
	if s.ssWrap >= 0 || (ndotl < 0 && side < 0) {
		f = f.Add(s.subEvalCos(n, l))
	}
	return f
}

// pdf returns the solid-angle density with which sampleAll picks l.
func (s *surface) pdf(n, v, l math3d.Vec3) float32 {
	return s.pdfReflect(n, v, l) + s.pSub*subsurfaceTerm(n.Dot(l), s.ssWrap)*invPi
}

// sampleAll picks the subsurface lobe or a reflection lobe with u0 (already scaled to [0, pSub + pDiffuse + pSpec + pCoat)) and a direction from it with u1 and u2. It reports whether the lobe was a diffuse one.
func (s *surface) sampleAll(n, v math3d.Vec3, u0, u1, u2 float32) (math3d.Vec3, bool) {
	if u0 < s.pSub {
		return s.sampleSub(n, u1, u2), true
	}
	return s.sampleReflect(n, v, u0-s.pSub, u1, u2)
}

// scatterSub samples the direction a path leaves a surface with a subsurface lobe in, given u0 already scaled as sampleAll takes it: reflected above the surface, or below it through a thin surface's back or past a solid one's terminator. Every lobe that could have drawn the direction weighs it, since a solid surface's subsurface lobe overlaps the reflection lobes. It returns the ray, its throughput weight with occlusion applied, its density and whether the lobe was diffuse; it reports false when nothing scatters that way.
func (s *surface) scatterSub(pos, n, fn, v math3d.Vec3, occlusion, u0, u1, u2 float32) (Ray, math3d.Vec3, float32, bool, bool) {
	l, diffuse := s.sampleAll(n, v, u0, u1, u2)
	f := s.evalCos(n, fn, v, l)
	pdf := s.pdf(n, v, l)
	if f == (math3d.Vec3{}) || !(pdf > 0) {
		return Ray{}, math3d.Vec3{}, 0, false, false
	}
	return Ray{Origin: offsetToward(pos, fn, l, s.bias), Dir: l, start: closeBias(s.bias)}, f.Scale(occlusion / pdf), pdf, diffuse, true
}

// offsetToward returns pos moved by bias off the surface with face normal fn to the side direction l leaves on.
func offsetToward(pos, fn, l math3d.Vec3, bias float32) math3d.Vec3 {
	if l.Dot(fn) < 0 {
		return pos.Sub(fn.Scale(bias))
	}
	return pos.Add(fn.Scale(bias))
}

// evalReflect returns render3d.EvaluatePBR for n, v and l: the diffuse, GGX specular and clearcoat reflection the rasterizer shades a light with, before radiance and n.l. A shading normal facing away from v reflects nothing, as pdfReflect samples nothing there: the rasterizer clamps n.v for such a normal instead (#4121), while the tracer bends normal-mapped normals until they face v (ensureValidReflection, microsurface) and keeps light sampling and BSDF sampling on the same support.
func (s *surface) evalReflect(n, v, l math3d.Vec3) math3d.Vec3 {
	if s.lambertExit {
		if n.Dot(l) <= 0 {
			return math3d.Vec3{}
		}
		return math3d.Vec3{X: invPi, Y: invPi, Z: invPi}
	}
	if n.Dot(v) <= 0 {
		return math3d.Vec3{}
	}
	if s.matte {
		if s.spec.on {
			return s.evalSpecular(n, v, l, false)
		}
		return s.evalMatte(n, v, l)
	}
	if s.spec.on {
		return s.evalSpecular(n, v, l, true)
	}
	return render3d.EvaluatePBR(n, v, l, s.pbr)
}

// pdfReflect returns the solid-angle density with which sampleReflect picks l, summed over the reflection lobes.
func (s *surface) pdfReflect(n, v, l math3d.Vec3) float32 {
	ndotl := n.Dot(l)
	ndotv := n.Dot(v)
	if ndotl <= 0 || ndotv <= 0 {
		return 0
	}
	pdf := s.pDiffuse * ndotl * invPi
	if s.pSpec > 0 || s.pCoat > 0 {
		h := v.Add(l)
		if hl := h.Len(); hl > 1e-8 {
			ndoth := max(n.Dot(h.Scale(1/hl)), 0)
			if s.pSpec > 0 {
				if s.pbr.Anisotropy.Strength == 0 {
					pdf += s.pSpec * ggxReflectPdf(ndoth, ndotv, s.alpha)
				} else {
					t, b, at, ab := s.specularFrame(n)
					half := h.Scale(1 / hl)
					x, y := half.Dot(t)/at, half.Dot(b)/ab
					q := x*x + y*y + ndoth*ndoth
					d := 1 / (math.Pi * at * ab * q * q)
					tx, ty := v.Dot(t)*at, v.Dot(b)*ab
					lenV := float32(math.Sqrt(float64(tx*tx + ty*ty + ndotv*ndotv)))
					pdf += s.pSpec * d / (2 * (ndotv + lenV))
				}
			}
			if s.pCoat > 0 {
				pdf += s.pCoat * ggxReflectPdf(ndoth, ndotv, s.ccAlpha)
			}
		}
	}
	return pdf
}

// sampleReflect picks a reflection lobe with u0 (already scaled to [0, pDiffuse + pSpec + pCoat)) and a direction from it with u1 and u2: cosine-weighted for diffuse, GGX visible normals for specular and clearcoat. It reports whether the lobe was the diffuse one.
func (s *surface) sampleReflect(n, v math3d.Vec3, u0, u1, u2 float32) (l math3d.Vec3, diffuse bool) {
	switch {
	case u0 < s.pDiffuse:
		return sampleCosineHemisphere(n, u1, u2), true
	case u0 < s.pDiffuse+s.pSpec:
		t, b, at, ab := s.specularFrame(n)
		h := sampleVisibleFrame(n, v, t, b, at, ab, u1, u2)
		return reflectDir(v, h), false
	default:
		h := sampleGGXVisibleNormal(n, v, s.ccAlpha, u1, u2)
		return reflectDir(v, h), false
	}
}

// transmissionWeight returns the share of light a front-face hit refracts into the surface through microfacet normal h, the rasterizer's (1 - metallic) * transmission * coat attenuation * (1 - F) * baseColor, with F the Fresnel term at v.h.
func (s *surface) transmissionWeight(v, h math3d.Vec3) math3d.Vec3 {
	k := (1 - s.pbr.Metallic) * s.pbr.Transmission * s.ccAtten
	f := schlick(s.f0, math3d.Clamp(v.Dot(h), 0, 1))
	if s.spec.on {
		f = s.takenFresnel(math3d.Clamp(v.Dot(h), 0, 1))
	}
	b := s.pbr.BaseColor
	return math3d.Vec3{X: (1 - f.X) * k * b.X, Y: (1 - f.Y) * k * b.Y, Z: (1 - f.Z) * k * b.Z}
}

// ggxAlpha returns the GGX alpha for perceptual roughness r, clamped as render3d.EvaluatePBR clamps it.
func ggxAlpha(r float32) float32 {
	r = math3d.Clamp(r, minPerceptualRoughness, 1)
	return r * r
}

// dielectricF0 returns the normal-incidence reflectance of a dielectric with index of refraction ior against air, 0.04 for ior <= 0 or non-finite as render3d does.
func dielectricF0(ior float32) float32 {
	if !(ior > 0) || !isFinite32(ior) {
		return 0.04
	}
	e := float64(ior)
	r := (e - 1) / (e + 1)
	return float32(r * r)
}

// effectiveIOR returns ior, or render3d.DefaultMaterialIOR when it is 0, negative or non-finite, as render3d reads an unset IOR.
func effectiveIOR(ior float32) float32 {
	if !(ior > 0) || !isFinite32(ior) {
		return render3d.DefaultMaterialIOR
	}
	return ior
}

// volumeAbsorption returns the Beer-Lambert transmittance across distance dist inside a transmissive solid with m's AttenuationDistance and AttenuationColor. Zero or non-finite AttenuationDistance, zero AttenuationColor, or non-positive dist returns white (no absorption).
func volumeAbsorption(m *Material, dist float32) math3d.Vec3 {
	if !(dist > 0) || !isFinite32(dist) || !(m.AttenuationDistance > 0) || !isFinite32(m.AttenuationDistance) {
		return math3d.Vec3One()
	}
	c := m.AttenuationColor
	if c == (math3d.Vec3{}) {
		return math3d.Vec3One()
	}
	expScale := float64(dist) / float64(m.AttenuationDistance)
	atten := func(ch float32) float32 {
		if !isFinite32(ch) || ch >= 1 {
			return 1
		}
		if ch <= 0 {
			return 0
		}
		return float32(math.Pow(float64(max(ch, 1e-6)), expScale))
	}
	return math3d.Vec3{X: atten(c.X), Y: atten(c.Y), Z: atten(c.Z)}
}

func schlickScalar(f0, cosTheta float32) float32 {
	t := 1 - cosTheta
	t2 := t * t
	return f0 + (1-f0)*t2*t2*t
}

func schlick(f0 math3d.Vec3, cosTheta float32) math3d.Vec3 {
	t := 1 - cosTheta
	t2 := t * t
	t5 := t2 * t2 * t
	return math3d.Vec3{X: f0.X + (1-f0.X)*t5, Y: f0.Y + (1-f0.Y)*t5, Z: f0.Z + (1-f0.Z)*t5}
}

// fresnelDielectric is the exact unpolarized Fresnel reflectance for light arriving at cosI to the normal on a boundary where eta = n_transmitted / n_incident; it is 1 under total internal reflection.
func fresnelDielectric(cosI, eta float32) float32 {
	if !isFinite32(eta) || !(eta > 0) {
		return 1
	}
	c := float64(cosI)
	if math.IsNaN(c) || c <= 0 {
		c = 0
	} else if c > 1 {
		c = 1
	}
	e := float64(eta)
	sinI := math.Sqrt(math.Max(1-c*c, 0))
	sinT := sinI / e
	if math.IsNaN(sinT) || sinT >= 1 {
		return 1
	}
	cosT := math.Sqrt(math.Max(1-sinT*sinT, 0))
	denS := c + e*cosT
	denP := e*c + cosT
	if !(denS > 0) || !(denP > 0) || math.IsInf(denS, 0) || math.IsInf(denP, 0) {
		return 1
	}
	rs := (c - e*cosT) / denS
	rp := (e*c - cosT) / denP
	f := 0.5 * (rs*rs + rp*rp)
	if math.IsNaN(f) || f >= 1 {
		return 1
	}
	if f <= 0 {
		return 0
	}
	return float32(f)
}

// ggxD is the Trowbridge-Reitz distribution render3d.EvaluatePBR uses.
func ggxD(ndoth, alpha float32) float32 {
	a2 := alpha * alpha
	d := ndoth*ndoth*(a2-1) + 1
	return a2 / (math.Pi * d * d)
}

// smithG1 is the GGX Smith masking term for a direction at cosine ndotx to the normal.
func smithG1(ndotx, alpha float32) float32 {
	ndotx = max(ndotx, 1e-6)
	a2 := alpha * alpha
	return 2 * ndotx / (ndotx + float32(math.Sqrt(float64(a2+(1-a2)*ndotx*ndotx))))
}

// smithG1Rounded and dotRounded are smithG1 and math3d.Vec3.Dot with the first product of the sum rounded explicitly. On processors that fuse multiplications with additions the compiler otherwise picks which product to round, and an unrelated edit to cameraRadiance changes its pick and so the last bits of its renders.
func smithG1Rounded(ndotx, alpha float32) float32 {
	ndotx = max(ndotx, 1e-6)
	a2 := alpha * alpha
	return 2 * ndotx / (ndotx + float32(math.Sqrt(float64(float32(a2)+(1-a2)*ndotx*ndotx))))
}

// dotRounded returns the dot product of a and b; see smithG1Rounded.
func dotRounded(a, b math3d.Vec3) float32 {
	return float32(a.X*b.X) + a.Y*b.Y + a.Z*b.Z
}

// ggxReflectPdf is the solid-angle density of a reflected direction whose half vector makes cosine ndoth with the normal, when the half vector is drawn from the GGX visible normals seen from a direction at cosine ndotv.
func ggxReflectPdf(ndoth, ndotv, alpha float32) float32 {
	return ggxD(ndoth, alpha) * smithG1(ndotv, alpha) / (4 * max(ndotv, 1e-4))
}

// sampleGGXVisibleNormal draws a microfacet normal around n from the isotropic GGX distribution of normals visible from v (Heitz 2018).
func sampleGGXVisibleNormal(n, v math3d.Vec3, alpha, u1, u2 float32) math3d.Vec3 {
	t, b := orthonormalBasis(n)
	return sampleVisibleFrame(n, v, t, b, alpha, alpha, u1, u2)
}

func (s *surface) specularFrame(n math3d.Vec3) (math3d.Vec3, math3d.Vec3, float32, float32) {
	a := s.pbr.Anisotropy
	if a.Strength == 0 {
		t, b := orthonormalBasis(n)
		return t, b, s.alpha, s.alpha
	}
	t := render3d.AnisotropyTangent(n, s.pbr.Tangent, a.Rotation)
	at, ab := a.Alphas(s.pbr.Roughness)
	return t, n.Cross(t), at, ab
}

func sampleVisibleFrame(n, v, t, b math3d.Vec3, at, ab, u1, u2 float32) math3d.Vec3 {
	lv := math3d.Vec3{X: v.Dot(t), Y: v.Dot(b), Z: v.Dot(n)}
	vh := math3d.Vec3{X: at * lv.X, Y: ab * lv.Y, Z: lv.Z}.Norm()
	lensq := vh.X*vh.X + vh.Y*vh.Y
	t1 := math3d.Vec3{X: 1}
	if lensq > 1e-12 {
		inv := float32(1 / math.Sqrt(float64(lensq)))
		t1 = math3d.Vec3{X: -vh.Y * inv, Y: vh.X * inv}
	}
	t2 := vh.Cross(t1)
	r := float32(math.Sqrt(float64(u1)))
	phi := 2 * math.Pi * float64(u2)
	p1 := r * float32(math.Cos(phi))
	p2 := r * float32(math.Sin(phi))
	s := 0.5 * (1 + vh.Z)
	p2 = (1-s)*float32(math.Sqrt(float64(max(1-p1*p1, 0)))) + s*p2
	nh := t1.Scale(p1).Add(t2.Scale(p2)).Add(vh.Scale(float32(math.Sqrt(float64(max(1-p1*p1-p2*p2, 0))))))
	ne := math3d.Vec3{X: at * nh.X, Y: ab * nh.Y, Z: max(nh.Z, 1e-6)}.Norm()
	return t.Scale(ne.X).Add(b.Scale(ne.Y)).Add(n.Scale(ne.Z)).Norm()
}

// reflectDir mirrors v, which points away from the surface, about h.
func reflectDir(v, h math3d.Vec3) math3d.Vec3 {
	return h.Scale(2 * v.Dot(h)).Sub(v)
}

// refractDir bends v, which points away from the surface on h's side, through a boundary with eta = n_incident / n_transmitted; it reports false under total internal reflection or degenerate inputs.
func refractDir(v, h math3d.Vec3, eta float32) (math3d.Vec3, bool) {
	if !isFinite32(eta) || !(eta > 0) {
		return math3d.Vec3{}, false
	}
	cosI := float64(v.Dot(h))
	if math.IsNaN(cosI) {
		return math3d.Vec3{}, false
	}
	e := float64(eta)
	sinI := math.Sqrt(math.Max(1-cosI*cosI, 0))
	sinT := e * sinI
	if math.IsNaN(sinT) || sinT >= 1 {
		return math3d.Vec3{}, false
	}
	cosT := math.Sqrt(math.Max(1-sinT*sinT, 0))
	k := e*cosI - cosT
	dx := -e*float64(v.X) + k*float64(h.X)
	dy := -e*float64(v.Y) + k*float64(h.Y)
	dz := -e*float64(v.Z) + k*float64(h.Z)
	l := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if !(l > 1e-12) || math.IsNaN(l) || math.IsInf(l, 0) {
		return math3d.Vec3{}, false
	}
	out := math3d.Vec3{X: float32(dx / l), Y: float32(dy / l), Z: float32(dz / l)}
	if !isFiniteVec3(out) {
		return math3d.Vec3{}, false
	}
	return out, true
}

// powerHeuristic is Veach's power heuristic (beta = 2) weight of a strategy with density pa against one with density pb.
func powerHeuristic(pa, pb float32) float32 {
	a2 := pa * pa
	d := a2 + pb*pb
	if !(d > 0) || math.IsInf(float64(d), 0) {
		if math.IsInf(float64(pa), 0) {
			return 1
		}
		return 0
	}
	return a2 / d
}
