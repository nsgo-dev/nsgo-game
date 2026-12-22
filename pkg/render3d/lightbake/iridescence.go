package lightbake

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// defaultFilmIOR is iridescenceIor's default in KHR_materials_iridescence.
const defaultFilmIOR = 1.3

// minBaseShare is the least share of the light by which the diffuse and transmitted lobes under a thin film are weighed when sampling: a film that reflects everything at the view angle lets light through at others.
const minBaseShare = 0.05

// MaterialIridescence is a transparent film a few hundred nanometers thick over the surface, whose two faces reflect light that interferes, in the terms of glTF's KHR_materials_iridescence. The zero value means no film.
type MaterialIridescence struct {
	// Factor is iridescenceFactor, in [0, 1]: the share of the surface the film covers. 0 disables it.
	Factor float32
	// IOR is iridescenceIor, the film's index of refraction, 1 or more; 0 uses glTF's default, 1.3.
	IOR float32
	// ThicknessMinimum and ThicknessMaximum are iridescenceThicknessMinimum and iridescenceThicknessMaximum in nanometers, each 0 or more. The film is ThicknessMaximum thick unless Material.IridescenceThicknessTexture varies it, and a film 0 thick changes nothing.
	ThicknessMinimum, ThicknessMaximum float32
}

// hasFilm reports whether m has a thin film anywhere its textures may leave one.
func (m *Material) hasFilm() bool {
	ir := m.Iridescence
	return ir.Factor > 0 && (ir.ThicknessMaximum > 0 || (m.IridescenceThicknessTexture != nil && ir.ThicknessMinimum > 0))
}

// normalizeIridescence checks m's thin film, fills in its default IOR and clears all of it when it shows nowhere.
func (m *Material) normalizeIridescence() error {
	ir := &m.Iridescence
	if !(ir.Factor >= 0 && ir.Factor <= 1) {
		return fmt.Errorf("iridescence factor %v must be within 0..1", ir.Factor)
	}
	if ir.IOR != 0 && !(ir.IOR >= 1 && isFinite32(ir.IOR)) {
		return fmt.Errorf("iridescence IOR %v must be 0 or a finite number at least 1", ir.IOR)
	}
	for _, t := range [...]float32{ir.ThicknessMinimum, ir.ThicknessMaximum} {
		if !(t >= 0) || !isFinite32(t) {
			return fmt.Errorf("iridescence thickness %v must be finite and at least 0", t)
		}
	}
	if !m.hasFilm() {
		m.Iridescence, m.IridescenceTexture, m.IridescenceThicknessTexture = MaterialIridescence{}, nil, nil
		return nil
	}
	if ir.IOR == 0 {
		ir.IOR = defaultFilmIOR
	}
	return nil
}

// active reports whether a film ThicknessMaximum thick covers the surface. A surface without one goes through the code that knows no films, so it renders the same bits as if they did not exist.
func (ir MaterialIridescence) active() bool {
	return ir.Factor > 0 && ir.ThicknessMaximum > 0
}

// scaleIridescence returns ir as cm's iridescence textures at tc leave it, the thickness they pick in ThicknessMaximum.
func (cm *cameraMaps) scaleIridescence(ir MaterialIridescence, tc *texCoord) MaterialIridescence {
	if cm.film != nil {
		ir.Factor *= tc.sample(cm.film).X
	}
	if cm.filmThickness != nil {
		ir.ThicknessMaximum = ir.ThicknessMinimum + (ir.ThicknessMaximum-ir.ThicknessMinimum)*tc.sample(cm.filmThickness).Y
	}
	return ir
}

// specularLayer is what decides how a surface reflects besides its IOR and color: its specular inputs and the thin film over them.
type specularLayer struct {
	MaterialSpecular
	film MaterialIridescence
}

// specularLayerAt returns the textured specular layer of hit on triangle tri, for the places that read it without shading the hit.
func (rt *rayTracer) specularLayerAt(hit *Hit, tri *bvhTriangle) specularLayer {
	l := specularLayer{MaterialSpecular: rt.specularAt(hit, tri), film: rt.materials[hit.MatIdx].Iridescence}
	if cm := rt.mapsFor(hit.MatIdx); cm != nil && (cm.film != nil || cm.filmThickness != nil) {
		tc := rt.hitTexCoord(hit, tri)
		l.film = cm.scaleIridescence(l.film, &tc)
	}
	return l
}

// active reports whether l changes the reflection IOR alone gives.
func (l specularLayer) active() bool {
	return l.MaterialSpecular.active() || l.film.active()
}

// orDefault returns s, or the defaults it stands for when Enabled is off.
func (s MaterialSpecular) orDefault() MaterialSpecular {
	if !s.Enabled {
		return MaterialSpecular{Enabled: true, Factor: 1, Color: math3d.Vec3One()}
	}
	return s
}

// boundary is MaterialSpecular.boundary with the film over the boundary, for light entering (eta = ior) or leaving (any other eta) the dielectric. A lossless stack of layers reflects the same share of the light from both sides along one refracted path, so a ray on its way out meets the reflectance its direction outside would.
func (l specularLayer) boundary(cosI, eta, ior float32) (float32, math3d.Vec3) {
	if !l.film.active() {
		return l.MaterialSpecular.boundary(cosI, eta, ior)
	}
	f := fresnelDielectric(cosI, eta)
	if f >= 1 {
		return 1, math3d.Vec3One()
	}
	outside := cosI
	if eta != ior {
		outside = float32(math.Sqrt(float64(max(1-(1-cosI*cosI)/(eta*eta), 0))))
	}
	s, f0 := l.orDefault(), dielectricF0(ior)
	r := l.film.over(s.reflectance(f, f0), s.reflectance(0, f0), outside)
	p := maxChannel(r)
	if !(p > 0) {
		return 0, math3d.Vec3One()
	}
	return p, r.Scale(1 / p)
}

// over returns the reflectance at cosine cosTheta of a surface that reflects bare without the film and f0 at normal incidence.
func (ir MaterialIridescence) over(bare, f0 math3d.Vec3, cosTheta float32) math3d.Vec3 {
	if !ir.active() {
		return bare
	}
	w := ir.interference(cosTheta)
	return lerpVec3(bare, w.reflectance(f0), ir.Factor)
}

func lerpVec3(a, b math3d.Vec3, t float32) math3d.Vec3 {
	return a.Scale(1 - t).Add(b.Scale(t))
}

// filmInterference is what light meeting a thin film at one angle does whatever lies below the film.
type filmInterference struct {
	ior       float64       // of the film
	reflected float64       // reflectance of the film's upper face
	grazing   float64       // Schlick's (1 - cos)^5 at its lower face
	order     [2][3]float64 // filmSensitivity of the first two orders of interference
}

// interference returns how light arriving from air at cosine cosTheta interferes in the film.
func (ir MaterialIridescence) interference(cosTheta float32) filmInterference {
	thickness := float64(ir.ThicknessMaximum)
	// The extension fades the film's IOR in from air's over its first 0.03 nm, so a vanishing film leaves the base as it is seen head-on.
	t := min(thickness/0.03, 1)
	ior := 1 + (float64(ir.IOR)-1)*t*t*(3-2*t)
	c := float64(math3d.Clamp(cosTheta, 0, 1))
	inside := math.Sqrt(max(1-(1-c*c)/(ior*ior), 0))
	r0 := (ior - 1) / (ior + 1)
	r0 *= r0
	w := filmInterference{ior: ior, reflected: r0 + (1-r0)*pow5(1-c), grazing: pow5(1 - inside)}
	path := 2 * ior * thickness * inside
	w.order[0], w.order[1] = filmSensitivity(path), filmSensitivity(2*path)
	return w
}

// reflectance returns the linear RGB Airy reflectance of the film over a base with reflectance f0 at normal incidence, as KHR_materials_iridescence evaluates Belcour and Barla's model: Schlick's approximation at both faces, the infinite series of internal reflections, and the first two orders of their interference integrated over the eye's sensitivity curves. Interference leaves the RGB gamut at times, so the result is clamped to [0, 1], which keeps a film from reflecting more than arrives.
func (w *filmInterference) reflectance(f0 math3d.Vec3) math3d.Vec3 {
	channel := func(f0 float32, i int) float32 {
		root := math.Sqrt(min(max(float64(f0), 0), 0.9999))
		base := (1 + root) / (1 - root)
		r := (base - w.ior) / (base + w.ior)
		r *= r
		below := r + (1-r)*w.grazing
		through := 1 - w.reflected
		loop := min(w.reflected*below, 0.9999)
		amplitude := math.Sqrt(loop)
		back := through * through * below / (1 - loop)
		// Reflection off a denser medium turns the phase by half a wave: always at the upper face, and at the lower one when the base is denser than the film.
		first := (through - back) * amplitude
		if base < w.ior {
			first = -first
		}
		second := (back - through) * loop
		return float32(min(max(w.reflected+back+2*(first*w.order[0][i]+second*w.order[1][i]), 0), 1))
	}
	return math3d.Vec3{X: channel(f0.X, 0), Y: channel(f0.Y, 1), Z: channel(f0.Z, 2)}
}

func pow5(x float64) float64 {
	x2 := x * x
	return x2 * x2 * x
}

// filmSensitivity returns the linear Rec. 709 response to light whose spectrum is the cosine an optical path difference of path nanometers modulates it with: the Fourier transform of the CIE 1931 color matching functions, fitted by Belcour and Barla with Gaussians.
func filmSensitivity(path float64) [3]float64 {
	phase := 2 * math.Pi * path * 1e-9
	gauss := func(value, position, variance float64) float64 {
		return value * math.Sqrt(2*math.Pi*variance) * math.Cos(position*phase) * math.Exp(-variance*phase*phase) / 1.0685e-7
	}
	x := gauss(5.4856e-13, 1.6810e6, 4.3278e9) + gauss(9.7470e-14, 2.2399e6, 4.5282e9)
	y := gauss(4.4201e-13, 1.7953e6, 9.3046e9)
	z := gauss(5.2481e-13, 2.2084e6, 6.6121e9)
	return [3]float64{
		3.2404542*x - 1.5371385*y - 0.4985314*z,
		-0.9692660*x + 1.8760108*y + 0.0415560*z,
		0.0556434*x - 0.2040259*y + 1.0572252*z,
	}
}

// layerSpecular replaces s's Fresnel term by the one m's specular inputs and thin film give, seen at n.v = ndotv. It returns the luminance of what the specular lobe reflects, for weighing the lobe, the luminance of what it takes from the base, and the latter as the base's lobes are to be weighed by: a film's reflectance rises and falls with the angle, so the view's own angle alone must not starve a lobe that matters at others.
func (s *surface) layerSpecular(m *Material, ndotv float32) (reflected, taken, weighed float32) {
	spec := m.Specular.orDefault()
	reflected, taken = s.tintSpecular(spec, m.IOR, ndotv)
	if !m.Iridescence.active() {
		return reflected, taken, taken
	}
	s.spec.film, s.spec.filmBase = m.Iridescence, spec.reflectance(0, dielectricF0(m.IOR))
	bare := taken
	f, t, _ := s.fresnel(ndotv)
	taken = luminance(t)
	return max(reflected, luminance(f), minSpecularShare*m.Iridescence.Factor), taken, min(bare, taken, 1-minBaseShare)
}

// fresnel returns the share of light at cosine cosTheta to the microfacet that the specular lobe of a surface with an active specular layer reflects, the share it keeps from the base below it, and the part of the latter due to the film alone, before Factor.
func (s *surface) fresnel(cosTheta float32) (reflected, taken math3d.Vec3, underFilm float32) {
	reflected = schlick90(s.f0, s.spec.f90, cosTheta)
	taken = schlick90(s.spec.base, s.spec.f90, cosTheta)
	film := s.spec.film
	if !film.active() {
		return reflected, taken, 0
	}
	w := film.interference(cosTheta)
	d := w.reflectance(s.spec.filmBase)
	m, metal := d, s.pbr.Metallic
	if metal > 0 {
		m = w.reflectance(s.pbr.BaseColor)
	}
	underFilm = maxChannel(d)
	reflected = lerpVec3(reflected, lerpVec3(d, m, metal), film.Factor)
	taken = lerpVec3(taken, math3d.Vec3{X: underFilm, Y: underFilm, Z: underFilm}, film.Factor)
	return reflected, taken, underFilm
}

// takenDiffusely corrects taken and underFilm, as fresnel returns them for a microfacet, for the diffuse light under a film seen at n.v = ndotv. Diffuse light arrives from everywhere, past microfacets the film may let far more through at than at the angle whose reflection the viewer sees, so taking each one's own share alone, as glTF's layering does, returns more light than arrives. The base also loses at least what the film reflects at the view angle, as below a clearcoat.
func (s *surface) takenDiffusely(taken math3d.Vec3, underFilm, ndotv float32) math3d.Vec3 {
	film := s.spec.film
	if !film.active() {
		return taken
	}
	w := film.interference(ndotv)
	more := max(maxChannel(w.reflectance(s.spec.filmBase))-underFilm, 0) * film.Factor
	return taken.Add(math3d.Vec3{X: more, Y: more, Z: more})
}
