package lightbake

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// MaterialSpecular scales and tints a dielectric's specular reflection in the terms of glTF's KHR_materials_specular. The extension draws a material without it as Factor 1 and a white Color, so the zero value, with Enabled false, means the same as those defaults.
type MaterialSpecular struct {
	// Enabled turns Factor and Color on; without it both are ignored.
	Enabled bool
	// Factor is specularFactor, in [0, 1]: the strength of the reflection at every angle. 0 leaves only the diffuse or transmitted light.
	Factor float32
	// Color is specularColorFactor, linear RGB each 0 or more, multiplying the reflectance at normal incidence that IOR gives; the product is clamped to 1, and grazing reflections stay white.
	Color math3d.Vec3
}

// minSpecularShare is the least share of the grazing reflectance by which the specular lobe is weighed when sampling, so a black Color, which reflects nothing seen head-on, still samples the light its microfacets reflect at an angle.
const minSpecularShare = 0.01

// normalizeSpecular checks m's specular inputs and clears the ones Enabled leaves unused.
func (m *Material) normalizeSpecular() error {
	s := m.Specular
	if !s.Enabled {
		if m.SpecularTexture != nil || m.SpecularColorTexture != nil {
			return errors.New("specular texture needs Specular.Enabled")
		}
		m.Specular = MaterialSpecular{}
		return nil
	}
	if !(s.Factor >= 0 && s.Factor <= 1) {
		return fmt.Errorf("specular factor %v must be within 0..1", s.Factor)
	}
	if c := s.Color; !isFiniteVec3(c) || c.X < 0 || c.Y < 0 || c.Z < 0 {
		return fmt.Errorf("specular color %v must be finite and at least 0", c)
	}
	return nil
}

// active reports whether s changes the reflection IOR alone gives. A surface it does not change goes through the code that knows no specular inputs, so spelled-out defaults render the same bits as none.
func (s MaterialSpecular) active() bool {
	return s.Enabled && (s.Factor != 1 || s.Color != math3d.Vec3One())
}

// hasSpecular reports whether some lit material may shade with an active specularLayer, which the GPU lighting pass does not know.
func (rt *rayTracer) hasSpecular() bool {
	for i := range rt.materials {
		m := &rt.materials[i]
		if !m.Unlit && (m.Specular.active() || m.SpecularTexture != nil || m.SpecularColorTexture != nil || m.hasFilm()) {
			return true
		}
	}
	return false
}

// scaleSpecular returns s multiplied by cm's specular textures at tc.
func (cm *cameraMaps) scaleSpecular(s MaterialSpecular, tc *texCoord) MaterialSpecular {
	if cm.specular != nil {
		s.Factor *= tc.sample(cm.specular).W
	}
	if cm.specularColor != nil {
		c := tc.sample(cm.specularColor)
		s.Color = math3d.Vec3{X: s.Color.X * c.X, Y: s.Color.Y * c.Y, Z: s.Color.Z * c.Z}
	}
	return s
}

// specularAt returns the textured specular inputs of hit on triangle tri, for the places that read them without shading the hit.
func (rt *rayTracer) specularAt(hit *Hit, tri *bvhTriangle) MaterialSpecular {
	s := rt.materials[hit.MatIdx].Specular
	if cm := rt.mapsFor(hit.MatIdx); s.Enabled && cm != nil && (cm.specular != nil || cm.specularColor != nil) {
		tc := rt.hitTexCoord(hit, tri)
		s = cm.scaleSpecular(s, &tc)
	}
	return s
}

func maxChannel(c math3d.Vec3) float32 {
	return max(c.X, c.Y, c.Z)
}

// reflectance returns what a dielectric with s reflects per channel where its IOR alone, with reflectance f0 at normal incidence, reflects f by the exact Fresnel equations: f's way from f0 to 1 taken from the tinted f0 instead, times Factor, so Schlick's approximation of f gives KHR_materials_specular's formula.
func (s MaterialSpecular) reflectance(f, f0 float32) math3d.Vec3 {
	t := float32(1)
	if f0 < 1 {
		t = math3d.Clamp((f-f0)/(1-f0), 0, 1)
	}
	ch := func(c float32) float32 {
		c = min(f0*c, 1)
		return (c + (1-c)*t) * s.Factor
	}
	return math3d.Vec3{X: ch(s.Color.X), Y: ch(s.Color.Y), Z: ch(s.Color.Z)}
}

// boundary returns the probability with which light meeting a dielectric boundary at cosine cosI, with eta = n_transmitted / n_incident, reflects, and the color of what reflects; the rest crosses untinted. The probability is the largest channel's reflectance, the share KHR_materials_specular takes from the layer below, so reflection and transmission never add up to more than arrives. Total internal reflection stays total whatever s says, since no direction is left to refract into.
func (s MaterialSpecular) boundary(cosI, eta, ior float32) (float32, math3d.Vec3) {
	f := fresnelDielectric(cosI, eta)
	if f >= 1 || !s.active() {
		return f, math3d.Vec3One()
	}
	r := s.reflectance(f, dielectricF0(ior))
	p := maxChannel(r)
	if !(p > 0) {
		return 0, math3d.Vec3One()
	}
	return p, r.Scale(1 / p)
}

// specularFresnel is the Schlick Fresnel term of a surface with an active specularLayer beside surface.f0, which then holds the tinted reflectance at normal incidence. The zero value marks a surface without one.
type specularFresnel struct {
	on bool
	// base is the F0 of what the specular lobe takes from the diffuse and transmitted light: the dielectric share uses its largest channel, so a tinted highlight does not color the base with its complement.
	base math3d.Vec3
	// f90 is the reflectance at grazing incidence: Factor for a dielectric, 1 for a metal.
	f90 float32
	// film is the thin film over the surface and filmBase the reflectance at normal incidence of the dielectric below it.
	film     MaterialIridescence
	filmBase math3d.Vec3
}

// tintSpecular replaces s's Fresnel term by the one spec gives a base with index of refraction ior, and returns the luminance of what the specular lobe reflects at n.v = ndotv, for weighing the lobe, and of what it takes from the base.
func (s *surface) tintSpecular(spec MaterialSpecular, ior, ndotv float32) (reflected, taken float32) {
	d := spec.reflectance(0, dielectricF0(ior))
	dm := maxChannel(d)
	base, metal := s.pbr.BaseColor, s.pbr.Metallic
	s.f0 = math3d.Vec3{X: d.X + (base.X-d.X)*metal, Y: d.Y + (base.Y-d.Y)*metal, Z: d.Z + (base.Z-d.Z)*metal}
	s.spec = specularFresnel{
		on:   true,
		base: math3d.Vec3{X: dm + (base.X-dm)*metal, Y: dm + (base.Y-dm)*metal, Z: dm + (base.Z-dm)*metal},
		f90:  spec.Factor + (1-spec.Factor)*metal,
	}
	return max(luminance(schlick90(s.f0, s.spec.f90, ndotv)), minSpecularShare*s.spec.f90), luminance(s.takenFresnel(ndotv))
}

// takenFresnel returns the share of light at cosine cosTheta to the microfacet that the specular lobe keeps from the base below it.
func (s *surface) takenFresnel(cosTheta float32) math3d.Vec3 {
	_, taken, _ := s.fresnel(cosTheta)
	return taken
}

// schlick90 is schlick with reflectance f90 instead of 1 at grazing incidence.
func schlick90(f0 math3d.Vec3, f90, cosTheta float32) math3d.Vec3 {
	t := 1 - cosTheta
	t2 := t * t
	t5 := t2 * t2 * t
	return math3d.Vec3{X: f0.X + (f90-f0.X)*t5, Y: f0.Y + (f90-f0.Y)*t5, Z: f0.Z + (f90-f0.Z)*t5}
}

// lobes returns s's reflection split into its diffuse and its glossy terms, as pbrLobes does, for a surface with or without an active specularLayer.
func (s *surface) lobes(n, v, l math3d.Vec3) (diffuse, glossy math3d.Vec3) {
	if !s.spec.on {
		return pbrLobes(n, v, l, &s.pbr)
	}
	diffuse, glossy, coat, atten := s.specularTerms(n, v, l)
	return diffuse.Scale(atten), glossy.Scale(atten).Add(coat)
}

// evalSpecular is render3d.EvaluatePBR for a surface with an active specularLayer: the same diffuse, GGX, sheen and clearcoat terms with s's Fresnel term in place of the one PBRMaterial.IOR gives. Without glossy it leaves out the GGX and clearcoat reflections, as evalMatte does for a surface dropGlossy made matte.
func (s *surface) evalSpecular(n, v, l math3d.Vec3, glossy bool) math3d.Vec3 {
	diffuse, spec, coat, atten := s.specularTerms(n, v, l)
	if !glossy {
		spec, coat = math3d.Vec3{}, math3d.Vec3{}
	}
	f := diffuse.Add(spec)
	if c := sanitizeColor(math3d.Vec3{X: s.pbr.Sheen.Color[0], Y: s.pbr.Sheen.Color[1], Z: s.pbr.Sheen.Color[2]}); c != (math3d.Vec3{}) {
		scale, lobe := sheenLayer(n, v, l, maxChannel(c), s.pbr.Sheen.Roughness)
		f = f.Scale(scale).Add(c.Scale(lobe))
	}
	return f.Scale(atten).Add(coat)
}

// specularTerms returns the diffuse and GGX terms of s before the sheen and clearcoat layers over them, the clearcoat's own reflection, and the share of light the coat lets through.
func (s *surface) specularTerms(n, v, l math3d.Vec3) (diffuse, glossy, coat math3d.Vec3, atten float32) {
	ndotl, ndotv := n.Dot(l), n.Dot(v)
	if ndotl <= 0 || ndotv <= 0 {
		return
	}
	m := &s.pbr
	vdoth := float32(1)
	if h := v.Add(l); h.LenSq() > 1e-8 {
		vdoth = math3d.Clamp(v.Dot(h.Norm()), 0, 1)
	}
	kd := (1 - m.Metallic) * (1 - m.Transmission) * (1 - unitOrZero(m.Subsurface.Amount)) * invPi
	reflected, taken, underFilm := s.fresnel(vdoth)
	if kd > 0 {
		taken = s.takenDiffusely(taken, underFilm, ndotv)
	}
	diffuse = math3d.Vec3{X: (1 - taken.X) * m.BaseColor.X * kd, Y: (1 - taken.Y) * m.BaseColor.Y * kd, Z: (1 - taken.Z) * m.BaseColor.Z * kd}
	glossy = reflected.Scale(whiteGGX(n, v, l, render3d.PBRMaterial{Roughness: m.Roughness, Anisotropy: m.Anisotropy, Tangent: m.Tangent}))
	atten = 1
	if cc := m.Clearcoat; cc > 0 {
		atten = 1 - cc*schlickScalar(0.04, math3d.Clamp(ndotv, 1e-4, 1))
		k := cc * schlickScalar(0.04, vdoth) * whiteGGX(n, v, l, render3d.PBRMaterial{Roughness: m.ClearcoatRoughness})
		coat = math3d.Vec3{X: k, Y: k, Z: k}
	}
	return diffuse, glossy, coat, atten
}

// whiteGGX returns the GGX distribution times visibility render3d.EvaluatePBR gives lobe's roughness and anisotropy, read off a white metal, whose Fresnel term is 1 and which has no diffuse one.
func whiteGGX(n, v, l math3d.Vec3, lobe render3d.PBRMaterial) float32 {
	lobe.BaseColor, lobe.Metallic = math3d.Vec3One(), 1
	return render3d.EvaluatePBR(n, v, l, lobe).X
}

// sheenLayer returns how render3d.EvaluatePBR lays a sheen whose largest channel is strength over a surface: it scales what is below by scale and adds the sheen color times lobe. Both are read off a fully rough white metal under a red sheen, since only the red channel receives the lobe while every channel is scaled.
func sheenLayer(n, v, l math3d.Vec3, strength, roughness float32) (scale, lobe float32) {
	white := render3d.PBRMaterial{Roughness: 1}
	below := whiteGGX(n, v, l, white)
	if !(below > 0) {
		return 1, 0
	}
	white.BaseColor, white.Metallic = math3d.Vec3One(), 1
	white.Sheen = render3d.SheenFeature{Color: [3]float32{strength, 0, 0}, Roughness: roughness}
	c := render3d.EvaluatePBR(n, v, l, white)
	return c.Y / below, (c.X - c.Y) / strength
}
