package lightbake

import (
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
)

// minPerceptualRoughness is the smallest roughness render3d.EvaluatePBR shades with, so the narrowest GGX lobe the tracer samples is the one the rasterizer draws.
const minPerceptualRoughness = 0.045

// surface is a camera path vertex's material: the render3d.PBRMaterial render3d.EvaluatePBR shades for the reflection lobes, the GGX alphas, and the probability of sampling each lobe.
type surface struct {
	pbr     render3d.PBRMaterial
	alpha   float32 // base GGX alpha, roughness squared as in render3d.EvaluatePBR
	ccAlpha float32 // clearcoat GGX alpha
	f0      math3d.Vec3
	ccAtten float32 // 1 - clearcoat * F_coat(n.v): the share of light the coat lets through to the base
	// Lobe sampling probabilities; they sum to 1, or are all 0 for a surface that reflects and transmits nothing.
	pDiffuse, pSpec, pCoat, pTrans float32
}

// newSurface builds the vertex material from m with base color base (texture applied) for n.v = ndotv. Each lobe is sampled in proportion to the luminance of the energy it carries at that view angle.
func newSurface(m *Material, base math3d.Vec3, ndotv float32) surface {
	s := surface{pbr: render3d.PBRMaterial{
		BaseColor:          base,
		Metallic:           math3d.Clamp(m.Metallic, 0, 1),
		Roughness:          m.Roughness,
		Clearcoat:          math3d.Clamp(m.Clearcoat, 0, 1),
		ClearcoatRoughness: m.ClearcoatRoughness,
		Transmission:       math3d.Clamp(m.Transmission, 0, 1),
		IOR:                m.IOR,
	}}
	s.alpha = ggxAlpha(m.Roughness)
	s.ccAlpha = ggxAlpha(m.ClearcoatRoughness)
	metal, tr, cc := s.pbr.Metallic, s.pbr.Transmission, s.pbr.Clearcoat
	f0d := dielectricF0(m.IOR)
	s.f0 = math3d.Vec3{X: f0d + (base.X-f0d)*metal, Y: f0d + (base.Y-f0d)*metal, Z: f0d + (base.Z-f0d)*metal}
	ndotv = math3d.Clamp(ndotv, 1e-4, 1)
	fv := luminance(schlick(s.f0, ndotv))
	ccF := cc * schlickScalar(0.04, ndotv)
	s.ccAtten = 1 - ccF
	baseLum := max(luminance(base), 0)
	wSpec := fv * s.ccAtten
	wDiff := (1 - metal) * (1 - tr) * baseLum * (1 - fv) * s.ccAtten
	wTrans := (1 - metal) * tr * baseLum * (1 - fv) * s.ccAtten
	wCoat := ccF
	sum := wSpec + wDiff + wTrans + wCoat
	if !(sum > 1e-8) || math.IsInf(float64(sum), 0) {
		return s
	}
	s.pDiffuse, s.pSpec, s.pTrans, s.pCoat = wDiff/sum, wSpec/sum, wTrans/sum, wCoat/sum
	return s
}

// evalReflect returns render3d.EvaluatePBR for n, v and l: the diffuse, GGX specular and clearcoat reflection the rasterizer shades a light with, before radiance and n.l.
func (s *surface) evalReflect(n, v, l math3d.Vec3) math3d.Vec3 {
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
				pdf += s.pSpec * ggxReflectPdf(ndoth, ndotv, s.alpha)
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
		h := sampleGGXVisibleNormal(n, v, s.alpha, u1, u2)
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
	b := s.pbr.BaseColor
	return math3d.Vec3{X: (1 - f.X) * k * b.X, Y: (1 - f.Y) * k * b.Y, Z: (1 - f.Z) * k * b.Z}
}

// ggxAlpha returns the GGX alpha for perceptual roughness r, clamped as render3d.EvaluatePBR clamps it.
func ggxAlpha(r float32) float32 {
	r = math3d.Clamp(r, minPerceptualRoughness, 1)
	return r * r
}

// dielectricF0 returns the normal-incidence reflectance of a dielectric with index of refraction ior against air, 0.04 for ior <= 0 as render3d does.
func dielectricF0(ior float32) float32 {
	if ior <= 0 {
		return 0.04
	}
	r := (ior - 1) / (ior + 1)
	return r * r
}

// effectiveIOR returns ior, or render3d.DefaultMaterialIOR when it is 0 or below, as render3d reads an unset IOR.
func effectiveIOR(ior float32) float32 {
	if ior <= 0 {
		return render3d.DefaultMaterialIOR
	}
	return ior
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
	cosI = math3d.Clamp(cosI, 0, 1)
	sin2T := (1 - cosI*cosI) / (eta * eta)
	if sin2T >= 1 {
		return 1
	}
	cosT := float32(math.Sqrt(float64(1 - sin2T)))
	rs := (cosI - eta*cosT) / (cosI + eta*cosT)
	rp := (eta*cosI - cosT) / (eta*cosI + cosT)
	return 0.5 * (rs*rs + rp*rp)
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

// ggxReflectPdf is the solid-angle density of a reflected direction whose half vector makes cosine ndoth with the normal, when the half vector is drawn from the GGX visible normals seen from a direction at cosine ndotv.
func ggxReflectPdf(ndoth, ndotv, alpha float32) float32 {
	return ggxD(ndoth, alpha) * smithG1(ndotv, alpha) / (4 * max(ndotv, 1e-4))
}

// sampleGGXVisibleNormal draws a microfacet normal around n from the isotropic GGX distribution of normals visible from v (Heitz 2018).
func sampleGGXVisibleNormal(n, v math3d.Vec3, alpha, u1, u2 float32) math3d.Vec3 {
	t, b := orthonormalBasis(n)
	lv := math3d.Vec3{X: v.Dot(t), Y: v.Dot(b), Z: v.Dot(n)}
	vh := math3d.Vec3{X: alpha * lv.X, Y: alpha * lv.Y, Z: lv.Z}.Norm()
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
	ne := math3d.Vec3{X: alpha * nh.X, Y: alpha * nh.Y, Z: max(nh.Z, 1e-6)}.Norm()
	return t.Scale(ne.X).Add(b.Scale(ne.Y)).Add(n.Scale(ne.Z)).Norm()
}

// reflectDir mirrors v, which points away from the surface, about h.
func reflectDir(v, h math3d.Vec3) math3d.Vec3 {
	return h.Scale(2 * v.Dot(h)).Sub(v)
}

// refractDir bends v, which points away from the surface on h's side, through a boundary with eta = n_incident / n_transmitted; it reports false under total internal reflection.
func refractDir(v, h math3d.Vec3, eta float32) (math3d.Vec3, bool) {
	cosI := v.Dot(h)
	sin2T := eta * eta * max(1-cosI*cosI, 0)
	if sin2T >= 1 {
		return math3d.Vec3{}, false
	}
	cosT := float32(math.Sqrt(float64(1 - sin2T)))
	return v.Scale(-eta).Add(h.Scale(eta*cosI - cosT)).Norm(), true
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
