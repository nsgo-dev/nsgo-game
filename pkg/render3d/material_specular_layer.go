package render3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// SpecularLayer holds the KHR_materials_specular and KHR_materials_iridescence inputs of one shaded point, its textures already applied. They replace the Fresnel term the IOR alone gives: SpecularFactor scales the dielectric reflection at every angle, SpecularColor tints the dielectric reflectance at normal incidence (the product clamped to 1), and a thin film of IridescenceThickness nanometers over IridescenceFactor of the surface interferes as Belcour and Barla (2017) model it, as glTF's sample viewer and lightbake's path tracer evaluate it. The specular lobe takes from the diffuse light the largest channel of what it reflects, so a tinted highlight does not color the base with its complement. [DefaultSpecularLayer] shades exactly as the IOR alone does.
type SpecularLayer struct {
	// SpecularFactor is specularFactor in [0, 1]; 0 leaves only the diffuse light.
	SpecularFactor float32
	// SpecularColor is specularColorFactor in linear RGB, each channel 0 or more.
	SpecularColor [3]float32
	// IridescenceFactor is iridescenceFactor in [0, 1], the share of the surface the film covers; 0 disables the film.
	IridescenceFactor float32
	// IridescenceIOR is the film's index of refraction, 1 or more; 0 uses [DefaultIridescenceIOR].
	IridescenceIOR float32
	// IridescenceThickness is the film's thickness in nanometers, 0 or more; 0 disables the film.
	IridescenceThickness float32
}

// DefaultSpecularLayer returns the layer glTF gives a material without either extension: factor 1, a white color and no film.
func DefaultSpecularLayer() SpecularLayer {
	return SpecularLayer{SpecularFactor: 1, SpecularColor: [3]float32{1, 1, 1}}
}

// sanitized returns l with its inputs clamped as [SpecularLayerUniform.Encode] clamps them.
func (l SpecularLayer) sanitized() SpecularLayer {
	l.SpecularFactor = sanitizeUnit(l.SpecularFactor)
	for i, c := range l.SpecularColor {
		l.SpecularColor[i] = sanitizeNonNegativeFinite(c)
	}
	l.IridescenceFactor = sanitizeUnit(l.IridescenceFactor)
	if !finite(l.IridescenceIOR) || l.IridescenceIOR <= 0 {
		l.IridescenceIOR = DefaultIridescenceIOR
	} else if l.IridescenceIOR < 1 {
		l.IridescenceIOR = 1
	}
	l.IridescenceThickness = sanitizeNonNegativeFinite(l.IridescenceThickness)
	return l
}

// SpecularLayerUniformSize is the byte size of [SpecularLayerUniform] (48 bytes, three 16-byte vec4 blocks).
const SpecularLayerUniformSize = 48

// SpecularLayerUniform is a material's specular layer as the SpecularLayerUniform struct of [SpecularLayerWGSL] declares it: Layer with its untextured factors, Layer.IridescenceThickness being the thickness without a thickness map (iridescenceThicknessMaximum), ThicknessMin the thickness a thickness map's 0 picks (iridescenceThicknessMinimum), and IOR the base's index of refraction (0 uses [DefaultMaterialIOR]).
type SpecularLayerUniform struct {
	Layer        SpecularLayer
	ThicknessMin float32
	IOR          float32
}

// Encode writes u into dst as the 48-byte little-endian uniform block [SpecularLayerWGSL] declares (specular color and factor; film factor, IOR and thickness range; dielectric F0 of the IOR) and returns dst[:SpecularLayerUniformSize] without allocating. Out-of-range and non-finite inputs are clamped or zeroed so NaN and Inf never reach the GPU, a ThicknessMin above the thickness is kept, since KHR_materials_iridescence lets an inverted range invert the thickness map, and the last three floats of the third block are left zero for the caller. It panics if len(dst) < SpecularLayerUniformSize.
func (u SpecularLayerUniform) Encode(dst []byte) []byte {
	if len(dst) < SpecularLayerUniformSize {
		panic("render3d: SpecularLayerUniform.Encode: dst shorter than SpecularLayerUniformSize")
	}
	dst = dst[:SpecularLayerUniformSize]
	l := u.Layer.sanitized()
	tMax := l.IridescenceThickness
	tMin := sanitizeNonNegativeFinite(u.ThicknessMin)
	ior := u.IOR
	if !finite(ior) || ior <= 0 {
		ior = DefaultMaterialIOR
	} else if ior < 1 {
		ior = 1
	}
	putVec4(dst[0:], math3d.Vec4{X: l.SpecularColor[0], Y: l.SpecularColor[1], Z: l.SpecularColor[2], W: l.SpecularFactor})
	putVec4(dst[16:], math3d.Vec4{X: l.IridescenceFactor, Y: l.IridescenceIOR, Z: tMin, W: tMax})
	putVec4(dst[32:], math3d.Vec4{X: dielectricF0FromIOR(ior)})
	return dst
}

// specularFilm is what light meeting a thin film at one angle does whatever lies below it, matching SpecularFilm in [SpecularLayerWGSL].
type specularFilm struct {
	ior       float64       // of the film, faded in from air's over its first 0.03 nm
	reflected float64       // Schlick reflectance of the film's upper face
	grazing   float64       // Schlick's (1 - cos)^5 at its lower face
	order     [2][3]float64 // specularFilmSensitivity of the first two orders of interference
}

// specularFilmAt returns how light arriving from air at cosine cosTheta interferes in a film of index ior and thickness nanometers, matching specular_film_at in [SpecularLayerWGSL].
func specularFilmAt(cosTheta, ior, thickness float32) specularFilm {
	th := float64(thickness)
	t := min(th/0.03, 1)
	n := 1 + (float64(ior)-1)*t*t*(3-2*t)
	c := float64(clamp01(cosTheta))
	inside := math.Sqrt(max(1-(1-c*c)/(n*n), 0))
	r0 := (n - 1) / (n + 1)
	r0 *= r0
	w := specularFilm{ior: n, reflected: r0 + (1-r0)*pow5F64(1-c), grazing: pow5F64(1 - inside)}
	path := 2 * n * th * inside
	w.order[0], w.order[1] = specularFilmSensitivity(path), specularFilmSensitivity(2*path)
	return w
}

// reflectance returns the linear RGB Airy reflectance of the film over a base reflecting f0 at normal incidence, clamped to [0, 1], matching specular_film_reflectance in [SpecularLayerWGSL].
func (w *specularFilm) reflectance(f0 math3d.Vec3) math3d.Vec3 {
	channel := func(f0 float32, i int) float32 {
		root := math.Sqrt(min(max(float64(f0), 0), 0.9999))
		base := (1 + root) / (1 - root)
		r := (base - w.ior) / (base + w.ior)
		r *= r
		below := r + (1-r)*w.grazing
		through := 1 - w.reflected
		loop := min(w.reflected*below, 0.9999)
		back := through * through * below / (1 - loop)
		// Reflection off a denser medium turns the phase by half a wave: always at the upper face, and at the lower one when the base is denser than the film.
		first := (through - back) * math.Sqrt(loop)
		if base < w.ior {
			first = -first
		}
		second := (back - through) * loop
		return float32(min(max(w.reflected+back+2*(first*w.order[0][i]+second*w.order[1][i]), 0), 1))
	}
	return math3d.Vec3{X: channel(f0.X, 0), Y: channel(f0.Y, 1), Z: channel(f0.Z, 2)}
}

func pow5F64(x float64) float64 {
	x2 := x * x
	return x2 * x2 * x
}

// specularFilmSensitivity returns the linear Rec. 709 response to light whose spectrum an optical path difference of path nanometers modulates by its cosine: the Fourier transform of the CIE 1931 color matching functions, which Belcour and Barla fit with Gaussians. It matches specular_film_sensitivity in [SpecularLayerWGSL].
func specularFilmSensitivity(path float64) [3]float64 {
	phase := 2 * math.Pi * path * 1e-9
	gauss := func(value, position, variance float64) float64 {
		return value * math.Sqrt(2*math.Pi*variance) * math.Cos(position*phase) * math.Exp(-min(variance*phase*phase, 80)) / 1.0685e-7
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

func maxChannel3(c math3d.Vec3) float32 { return max(c.X, c.Y, c.Z) }

// specularLayerState is a SpecularLayer resolved for one shaded point, matching SpecularLayer in [SpecularLayerWGSL].
type specularLayerState struct {
	f0       math3d.Vec3 // dielectric reflectance at normal incidence: min(F0(IOR) * color, 1) * factor
	f90      float32     // dielectric reflectance at grazing incidence: factor
	film     float32     // film factor, 0 without a film
	filmIOR  float32
	thick    float32
	viewFilm float32 // largest channel of the film's reflectance over f0 seen at n.v
}

// resolveSpecularLayer resolves l over a base of index ior seen at n.v = ndotv, matching specular_layer in [SpecularLayerWGSL].
func resolveSpecularLayer(l SpecularLayer, ior, ndotv float32) specularLayerState {
	l = l.sanitized()
	f0IOR := dielectricF0FromIOR(ior)
	s := specularLayerState{
		f0: math3d.Vec3{
			X: min(f0IOR*l.SpecularColor[0], 1) * l.SpecularFactor,
			Y: min(f0IOR*l.SpecularColor[1], 1) * l.SpecularFactor,
			Z: min(f0IOR*l.SpecularColor[2], 1) * l.SpecularFactor,
		},
		f90: l.SpecularFactor,
	}
	if l.IridescenceFactor > 0 && l.IridescenceThickness > 0 {
		s.film, s.filmIOR, s.thick = l.IridescenceFactor, l.IridescenceIOR, l.IridescenceThickness
		w := specularFilmAt(ndotv, s.filmIOR, s.thick)
		s.viewFilm = maxChannel3(w.reflectance(s.f0))
	}
	return s
}

// EvaluatePBRSpecularLayer is [EvaluatePBR] with layer's Fresnel term in place of the one mat.IOR alone gives, matching pbr_brdf_specular_layer in [SpecularLayerWGSL]: for the microfacet at v·h the specular lobe reflects Schlick's term from mix(F0, BaseColor, Metallic) to mix(SpecularFactor, 1, Metallic), F0 being min(F0(IOR) * SpecularColor, 1) * SpecularFactor, and the diffuse lobe keeps 1 minus the same term from the largest channel of F0. A film blends both by IridescenceFactor toward its Airy reflectance over F0 (and over BaseColor for the metal), the diffuse light losing the largest channel of the film's reflectance at v·h, or at n·v where that is more, since diffuse light also arrives past microfacets the film lets more through. Rim, anisotropy, sheen, subsurface and the clearcoat (on n) layer over it as in EvaluatePBR; Transmission is ignored. [DefaultSpecularLayer] gives EvaluatePBR's result up to rounding.
func EvaluatePBRSpecularLayer(n, v, l math3d.Vec3, mat PBRMaterial, layer SpecularLayer) math3d.Vec3 {
	ndotl := n.Dot(l)
	if ndotl <= 0 {
		return math3d.Vec3Zero()
	}
	ndotvRaw := n.Dot(v)
	ndotv := max(ndotvRaw, float32(1e-4))
	m := clamp01(mat.Metallic)
	r := clampRange(mat.Roughness, minPerceptualRoughness, 1)
	a := r * r
	a2 := a * a
	const pi = float32(3.14159265)
	s := resolveSpecularLayer(layer, mat.IOR, ndotv)
	base := mat.BaseColor
	f0 := mixVec3(s.f0, base, m)
	dm := maxChannel3(s.f0)
	f0Taken := mixVec3(math3d.Vec3{X: dm, Y: dm, Z: dm}, base, m)
	f90 := s.f90 + (1-s.f90)*m

	var rim math3d.Vec3
	if rimA := sanitizeUnit(mat.Rim.Amount); rimA > 0 {
		rimTint := sanitizeUnit(mat.Rim.Tint)
		rimT := clamp01(1 - clamp01(ndotvRaw))
		rimScale := rimA * rimT * rimT * rimT / pi
		rim = math3d.Vec3{
			X: (1 + (base.X-1)*rimTint) * rimScale,
			Y: (1 + (base.Y-1)*rimTint) * rimScale,
			Z: (1 + (base.Z-1)*rimTint) * rimScale,
		}
	}

	vdoth, ndoth := float32(1), float32(0)
	var dv float32
	hRaw := v.Add(l)
	hLen2 := hRaw.LenSq()
	if hLen2 > 1e-8 {
		h := hRaw.Scale(float32(1.0 / math.Sqrt(float64(hLen2))))
		ndoth = max(n.Dot(h), 0)
		vdoth = max(v.Dot(h), 0)
		if anisoS := sanitizeAnisoStrength(mat.Anisotropy.Strength); anisoS != 0 {
			at, ab := anisotropyAlphas(mat.Roughness, anisoS)
			tVec := AnisotropyTangent(n, mat.Tangent, mat.Anisotropy.Rotation)
			bVec := n.Cross(tVec)
			tdoth, bdoth := tVec.Dot(h), bVec.Dot(h)
			a2Aniso := at * ab
			fx, fy, fz := ab*tdoth, at*bdoth, a2Aniso*ndoth
			w2 := a2Aniso / max(fx*fx+fy*fy+fz*fz, float32(1e-12))
			d := a2Aniso * w2 * w2 / pi
			tdotv, bdotv, tdotl, bdotl := tVec.Dot(v), bVec.Dot(v), tVec.Dot(l), bVec.Dot(l)
			gv := ndotl * float32(math.Sqrt(float64(at*tdotv*at*tdotv+ab*bdotv*ab*bdotv+ndotv*ndotv)))
			gl := ndotv * float32(math.Sqrt(float64(at*tdotl*at*tdotl+ab*bdotl*ab*bdotl+ndotl*ndotl)))
			dv = d * (0.5 / max(gv+gl, float32(1e-6)))
		} else {
			denom := ndoth*ndoth*(a2-1) + 1
			d := a2 / (pi * denom * denom)
			gv := ndotl * float32(math.Sqrt(float64(ndotv*ndotv*(1-a2)+a2)))
			gl := ndotv * float32(math.Sqrt(float64(ndotl*ndotl*(1-a2)+a2)))
			dv = d * (0.5 / max(gv+gl, float32(1e-6)))
		}
	}
	dv *= 1 - mat.specularCut
	t5 := pow5F32(1 - vdoth)
	reflected := math3d.Vec3{X: f0.X + (f90-f0.X)*t5, Y: f0.Y + (f90-f0.Y)*t5, Z: f0.Z + (f90-f0.Z)*t5}
	taken := math3d.Vec3{X: f0Taken.X + (f90-f0Taken.X)*t5, Y: f0Taken.Y + (f90-f0Taken.Y)*t5, Z: f0Taken.Z + (f90-f0Taken.Z)*t5}
	if s.film > 0 {
		w := specularFilmAt(vdoth, s.filmIOR, s.thick)
		dIr := w.reflectance(s.f0)
		mIr := dIr
		if m > 0 {
			mIr = w.reflectance(base)
		}
		under := maxChannel3(dIr)
		reflected = mixVec3(reflected, mixVec3(dIr, mIr, m), s.film)
		more := max(s.viewFilm-under, 0) * s.film
		taken = mixVec3(taken, math3d.Vec3{X: under, Y: under, Z: under}, s.film).Add(math3d.Vec3{X: more, Y: more, Z: more})
	}
	kd := (1 - m) / pi
	if ssA := sanitizeUnit(mat.Subsurface.Amount); ssA > 0 {
		kd *= 1 - ssA
	}
	res := math3d.Vec3{
		X: (1-taken.X)*base.X*kd + dv*reflected.X,
		Y: (1-taken.Y)*base.Y*kd + dv*reflected.Y,
		Z: (1-taken.Z)*base.Z*kd + dv*reflected.Z,
	}
	if hLen2 > 1e-8 && sheenActive(mat.Sheen) {
		sr := sanitizeUnit(mat.Sheen.Roughness)
		scale := 1 - sheenMax(mat.Sheen)*max(sheenAlbedo(ndotv, sr), sheenAlbedo(ndotl, sr))
		lobe := sheenCharlie(ndoth, ndotv, ndotl, sr)
		res = math3d.Vec3{
			X: res.X*scale + sanitizeNonNegativeFinite(mat.Sheen.Color[0])*lobe,
			Y: res.Y*scale + sanitizeNonNegativeFinite(mat.Sheen.Color[1])*lobe,
			Z: res.Z*scale + sanitizeNonNegativeFinite(mat.Sheen.Color[2])*lobe,
		}
	}
	res = res.Add(rim)
	if cc := clamp01(mat.Clearcoat); cc > 0 {
		fCCView := float32(dielectricF0) + (1-dielectricF0)*pow5F32(1-ndotv)
		atten := 1 - cc*fCCView
		var ccSpec float32
		if hLen2 > 1e-8 {
			ccR := clampRange(mat.ClearcoatRoughness, minPerceptualRoughness, 1)
			ccA := ccR * ccR
			ccA2 := ccA * ccA
			ccDenom := ndoth*ndoth*(ccA2-1) + 1
			ccD := ccA2 / (pi * ccDenom * ccDenom)
			ccGv := ndotl * float32(math.Sqrt(float64(ndotv*ndotv*(1-ccA2)+ccA2)))
			ccGl := ndotv * float32(math.Sqrt(float64(ndotl*ndotl*(1-ccA2)+ccA2)))
			ccSpec = cc * (float32(dielectricF0) + (1-dielectricF0)*t5) * ccD * (0.5 / max(ccGv+ccGl, float32(1e-6))) * (1 - mat.specularCut)
		}
		res = math3d.Vec3{X: res.X*atten + ccSpec, Y: res.Y*atten + ccSpec, Z: res.Z*atten + ccSpec}
	}
	return res
}

// EvaluateProbeIBLSpecularLayer is [EvaluateProbeIBLLobes] for mat with layer's Fresnel term, matching evaluate_probe_ibl_specular_layer in [ProbeIBLSpecularLayerWGSL]. The dielectric's split-sum reflection is F0 times the scale and SpecularFactor times the bias of [EnvBRDFApprox], the diffuse light keeps 1 minus the roughness-aware Schlick term of the largest channel of F0, and a film blends the reflection toward its Airy reflectance at n·v times the white albedo (scale plus bias) and the diffuse share toward the largest channel of that reflectance, as the glTF sample viewer does. The sheen and subsurface of mat (with the wrap mat.Curvature gives) follow EvaluateProbeIBLLobes, and mat.Clearcoat lays a coat over the result on normal. [DefaultSpecularLayer] without sheen, subsurface or clearcoat gives [EvaluateProbeIBL]'s result up to rounding.
func EvaluateProbeIBLSpecularLayer(
	sh IrradianceSH,
	blend ProbeBlendResult,
	skyPrefilter *Cubemap,
	intensity float32,
	worldPos, normal, viewDir math3d.Vec3,
	mat PBRMaterial,
	ao float32,
	layer SpecularLayer,
) [3]float32 {
	if !finite3(normal) || !finite3(viewDir) || normal.LenSq() < 1e-12 || viewDir.LenSq() < 1e-12 {
		return [3]float32{}
	}
	ao, intensity = finiteOrZero(ao), max(finiteOrZero(intensity), 0)
	n := normal.Norm()
	v := viewDir.Norm()
	base := mat.BaseColor
	m := clamp01(finiteOrZero(mat.Metallic))
	rough := clamp01(finiteOrZero(mat.Roughness))
	nDotV := max(n.Dot(v), 0)
	s := resolveSpecularLayer(layer, mat.IOR, nDotV)
	p5 := float32(math.Pow(clamp64(1.0-float64(nDotV), 0, 1), 5.0))
	abY := EnvBRDFApprox([3]float32{}, rough, nDotV)[0]
	abX := EnvBRDFApprox([3]float32{1, 1, 1}, rough, nDotV)[0] - abY
	f90 := s.f90 + (1-s.f90)*m
	dm := maxChannel3(s.f0)
	fb := mixVec3(math3d.Vec3{X: dm, Y: dm, Z: dm}, base, m)
	fr := func(f float32) float32 { return f + (max((1-rough)*f90, f)-f)*p5 }
	taken := math3d.Vec3{X: fr(fb.X), Y: fr(fb.Y), Z: fr(fb.Z)}
	diel := s.f0.Scale(abX).Add(math3d.Vec3{X: s.f90 * abY, Y: s.f90 * abY, Z: s.f90 * abY})
	metal := base.Scale(abX).Add(math3d.Vec3{X: abY, Y: abY, Z: abY})
	if s.film > 0 {
		w := specularFilmAt(nDotV, s.filmIOR, s.thick)
		dIr := w.reflectance(s.f0)
		mIr := w.reflectance(base)
		diel = mixVec3(diel, dIr.Scale(abX+abY), s.film)
		metal = mixVec3(metal, mIr.Scale(abX+abY), s.film)
		u := maxChannel3(dIr)
		taken = mixVec3(taken, math3d.Vec3{X: u, Y: u, Z: u}, s.film)
	}
	brdf := mixVec3(diel, metal, m)
	irr := sh.Evaluate(n)
	rDir := n.Scale(2 * n.Dot(v)).Sub(v)
	prefiltered := blend.EvaluateSpecular(worldPos, rDir, rough, skyPrefilter)
	const invPi = float32(1.0 / math.Pi)
	k := ao * intensity
	var out [3]float32
	takenA := [3]float32{taken.X, taken.Y, taken.Z}
	baseA := [3]float32{base.X, base.Y, base.Z}
	brdfA := [3]float32{brdf.X, brdf.Y, brdf.Z}
	for i := range out {
		out[i] = ((1-takenA[i])*(1-m)*baseA[i]*irr[i]*invPi + prefiltered[i]*brdfA[i]) * k
	}
	scale := k * invPi
	irrS := irr
	for i := range irrS {
		irrS[i] *= scale
	}
	if ssA := sanitizeUnit(mat.Subsurface.Amount); ssA > 0 {
		src := irrS
		if SubsurfaceWrap(mat.Subsurface.Radius, mat.Curvature) < 0 {
			src = sh.Evaluate(n.Scale(-1))
			for i := range src {
				src[i] *= scale
			}
		}
		for i := range out {
			out[i] += (1 - takenA[i]) * (1 - m) * baseA[i] * ssA * (sanitizeNonNegativeFinite(mat.Subsurface.Color[i])*src[i] - irrS[i])
		}
	}
	if sheenActive(mat.Sheen) {
		e := sheenAlbedo(n.Dot(v), sanitizeUnit(mat.Sheen.Roughness))
		ks := 1 - sheenMax(mat.Sheen)*e
		for i := range out {
			out[i] = out[i]*ks + sanitizeNonNegativeFinite(mat.Sheen.Color[i])*e*irrS[i]
		}
	}
	if cc := clamp01(mat.Clearcoat); cc > 0 {
		ndv := max(n.Dot(v), 1e-4)
		fCCView := float32(dielectricF0) + (1-dielectricF0)*pow5F32(1-ndv)
		ccRough := clampRange(mat.ClearcoatRoughness, minPerceptualRoughness, 1)
		ccPre := blend.EvaluateSpecular(worldPos, rDir, ccRough, skyPrefilter)
		ccBRDF := EnvBRDFApprox([3]float32{dielectricF0, dielectricF0, dielectricF0}, ccRough, ndv)
		for i := range out {
			out[i] = out[i]*(1-cc*fCCView) + ccPre[i]*ccBRDF[i]*cc*k
		}
	}
	return out
}

// SpecularLayerWGSL declares the SpecularLayerUniform struct ([SpecularLayerUniform]), the per-point SpecularLayer struct that specular_layer resolves from it (with the clearcoat, its roughness and its normal), the thin-film functions specular_film_at and specular_film_reflectance, and pbr_brdf_specular_layer(n, t_vec, v, l, base_color, metallic, roughness, rim_amount, rim_tint, aniso_strength, sheen, ss_amount, layer), pbr_brdf_features_lobes of [MaterialFeaturesWGSL] with the layer's Fresnel term and its clearcoat ([EvaluatePBRSpecularLayer] is its CPU reference). Include it after [LightWGSL] and [MaterialFeaturesWGSL]'s MaterialBRDFWGSL part.
const SpecularLayerWGSL = `
struct SpecularLayerUniform {
	specular: vec4<f32>,
	film: vec4<f32>,
	params: vec4<f32>,
}

struct SpecularLayer {
	f0: vec3<f32>,
	f90: f32,
	film: vec3<f32>,
	view_film: f32,
	coat_n: vec3<f32>,
	coat: f32,
	coat_roughness: f32,
}

struct SpecularFilm {
	ior: f32,
	reflected: f32,
	grazing: f32,
	order1: vec3<f32>,
	order2: vec3<f32>,
}

fn specular_film_sensitivity(path: f32) -> vec3<f32> {
	let phase = 6.28318531e-9 * path;
	let p2 = phase * phase;
	let x = 0.84659 * cos(1.6810e6 * phase) * exp(-min(4.3278e9 * p2, 80.0)) + 0.153868 * cos(2.2399e6 * phase) * exp(-min(4.5282e9 * p2, 80.0));
	let y = 1.000222 * cos(1.7953e6 * phase) * exp(-min(9.3046e9 * p2, 80.0));
	let z = 1.001122 * cos(2.2084e6 * phase) * exp(-min(6.6121e9 * p2, 80.0));
	return vec3<f32>(
		3.2404542 * x - 1.5371385 * y - 0.4985314 * z,
		-0.9692660 * x + 1.8760108 * y + 0.0415560 * z,
		0.0556434 * x - 0.2040259 * y + 1.0572252 * z,
	);
}

fn specular_film_at(cos_theta: f32, film_ior: f32, thickness: f32) -> SpecularFilm {
	let t = min(thickness / 0.03, 1.0);
	let ior = 1.0 + (film_ior - 1.0) * t * t * (3.0 - 2.0 * t);
	let c = clamp(cos_theta, 0.0, 1.0);
	let inside = sqrt(max(1.0 - (1.0 - c * c) / (ior * ior), 0.0));
	var r0 = (ior - 1.0) / (ior + 1.0);
	r0 = r0 * r0;
	let tc = 1.0 - c;
	let ti = 1.0 - inside;
	let path = 2.0 * ior * thickness * inside;
	var w: SpecularFilm;
	w.ior = ior;
	w.reflected = r0 + (1.0 - r0) * (tc * tc * tc * tc * tc);
	w.grazing = ti * ti * ti * ti * ti;
	w.order1 = specular_film_sensitivity(path);
	w.order2 = specular_film_sensitivity(2.0 * path);
	return w;
}

fn specular_film_reflectance(w: SpecularFilm, f0: vec3<f32>) -> vec3<f32> {
	let root = sqrt(clamp(f0, vec3<f32>(0.0), vec3<f32>(0.9999)));
	let base = (vec3<f32>(1.0) + root) / (vec3<f32>(1.0) - root);
	var r = (base - vec3<f32>(w.ior)) / (base + vec3<f32>(w.ior));
	r = r * r;
	let below = r + (vec3<f32>(1.0) - r) * w.grazing;
	let through = 1.0 - w.reflected;
	let lp = min(w.reflected * below, vec3<f32>(0.9999));
	let back = through * through * below / (vec3<f32>(1.0) - lp);
	// Reflection off a denser medium turns the phase by half a wave: always at the upper face, and at the lower one when the base is denser than the film.
	let phase_sign = 2.0 * step(vec3<f32>(w.ior), base) - vec3<f32>(1.0);
	let first = (vec3<f32>(through) - back) * sqrt(lp) * phase_sign;
	let second = (back - vec3<f32>(through)) * lp;
	return clamp(vec3<f32>(w.reflected) + back + 2.0 * (first * w.order1 + second * w.order2), vec3<f32>(0.0), vec3<f32>(1.0));
}

fn specular_layer(color: vec3<f32>, factor: f32, f0_ior: f32, film_factor: f32, film_ior: f32, thickness: f32, ndotv: f32, coat_n: vec3<f32>, coat: f32, coat_roughness: f32) -> SpecularLayer {
	var s: SpecularLayer;
	s.f0 = min(vec3<f32>(f0_ior) * max(color, vec3<f32>(0.0)), vec3<f32>(1.0)) * clamp(factor, 0.0, 1.0);
	s.f90 = clamp(factor, 0.0, 1.0);
	s.film = vec3<f32>(0.0, film_ior, thickness);
	s.view_film = 0.0;
	if (film_factor > 0.0 && thickness > 0.0) {
		s.film.x = min(film_factor, 1.0);
		let rv = specular_film_reflectance(specular_film_at(ndotv, film_ior, thickness), s.f0);
		s.view_film = max(rv.x, max(rv.y, rv.z));
	}
	s.coat_n = coat_n;
	s.coat = coat;
	s.coat_roughness = coat_roughness;
	return s;
}

fn pbr_brdf_specular_layer(
	n: vec3<f32>,
	t_vec: vec3<f32>,
	v: vec3<f32>,
	l: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	rim_amount: f32,
	rim_tint: f32,
	aniso_strength: f32,
	sheen: vec4<f32>,
	ss_amount: f32,
	layer: SpecularLayer,
) -> vec3<f32> {
	let ndotl = dot(n, l);
	if (ndotl <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndotv_raw = dot(n, v);
	let ndotv = max(ndotv_raw, 1e-4);
	let m = clamp(metallic, 0.0, 1.0);
	let r = clamp(roughness, 0.045, 1.0);
	let a = r * r;
	let pi = 3.14159265;
	let f0 = mix(layer.f0, base_color, m);
	let f0_taken = mix(vec3<f32>(max(layer.f0.x, max(layer.f0.y, layer.f0.z))), base_color, m);
	let f90 = mix(layer.f90, 1.0, m);

	var rim = vec3<f32>(0.0, 0.0, 0.0);
	if (rim_amount > 0.0) {
		let rim_t = clamp(1.0 - clamp(ndotv_raw, 0.0, 1.0), 0.0, 1.0);
		rim = mix(vec3<f32>(1.0, 1.0, 1.0), base_color, clamp(rim_tint, 0.0, 1.0)) * (clamp(rim_amount, 0.0, 1.0) * rim_t * rim_t * rim_t / pi);
	}

	var vdoth = 1.0;
	var ndoth = 0.0;
	var dv = 0.0;
	let h_raw = v + l;
	let h_len2 = dot(h_raw, h_raw);
	if (h_len2 > 1e-8) {
		let h = h_raw / sqrt(h_len2);
		ndoth = max(dot(n, h), 0.0);
		vdoth = max(dot(v, h), 0.0);
		let s = clamp(aniso_strength, -1.0, 1.0);
		if (abs(s) > 0.0) {
			let k = abs(s);
			let aniso_a = mix(a, 1.0, k * k);
			var at = a;
			var ab = a;
			if (s >= 0.0) {
				at = aniso_a;
			} else {
				ab = aniso_a;
			}
			let b_vec = cross(n, t_vec);
			let a2 = at * ab;
			let f_vec = vec3<f32>(ab * dot(t_vec, h), at * dot(b_vec, h), a2 * ndoth);
			let w2 = a2 / max(dot(f_vec, f_vec), 1e-12);
			let gv = ndotl * length(vec3<f32>(at * dot(t_vec, v), ab * dot(b_vec, v), ndotv));
			let gl = ndotv * length(vec3<f32>(at * dot(t_vec, l), ab * dot(b_vec, l), ndotl));
			dv = (a2 * w2 * w2 / pi) * (0.5 / max(gv + gl, 1e-6));
		} else {
			let a2 = a * a;
			let denom = ndoth * ndoth * (a2 - 1.0) + 1.0;
			let gv = ndotl * sqrt(ndotv * ndotv * (1.0 - a2) + a2);
			let gl = ndotv * sqrt(ndotl * ndotl * (1.0 - a2) + a2);
			dv = (a2 / (pi * denom * denom)) * (0.5 / max(gv + gl, 1e-6));
		}
	}

	let t = clamp(1.0 - vdoth, 0.0, 1.0);
	let t2 = t * t;
	let t5 = t2 * t2 * t;
	var reflected = f0 + (vec3<f32>(f90) - f0) * t5;
	var taken = f0_taken + (vec3<f32>(f90) - f0_taken) * t5;
	if (layer.film.x > 0.0) {
		let w = specular_film_at(vdoth, layer.film.y, layer.film.z);
		let d_ir = specular_film_reflectance(w, layer.f0);
		var m_ir = d_ir;
		if (m > 0.0) {
			m_ir = specular_film_reflectance(w, base_color);
		}
		let under = max(d_ir.x, max(d_ir.y, d_ir.z));
		reflected = mix(reflected, mix(d_ir, m_ir, m), layer.film.x);
		taken = mix(taken, vec3<f32>(under), layer.film.x) + vec3<f32>(max(layer.view_film - under, 0.0) * layer.film.x);
	}
	var kd = (1.0 - m) / pi;
	if (ss_amount > 0.0) {
		kd = kd * (1.0 - ss_amount);
	}
	var layered = (vec3<f32>(1.0) - taken) * base_color * kd + reflected * (dv * (1.0 - light_specular_cut));
	if (h_len2 > 1e-8 && (sheen.x > 0.0 || sheen.y > 0.0 || sheen.z > 0.0)) {
		let sheen_max = max(sheen.x, max(sheen.y, sheen.z));
		let scale = 1.0 - sheen_max * max(material_sheen_albedo(ndotv, sheen.w), material_sheen_albedo(ndotl, sheen.w));
		layered = layered * scale + sheen.xyz * material_sheen_charlie(ndoth, ndotv, ndotl, sheen.w);
	}
	return pbr_apply_clearcoat(layered + rim, layer.coat_n, v, l, layer.coat, layer.coat_roughness);
}
`

// ProbeIBLSpecularLayerWGSL declares evaluate_probe_ibl_specular_layer(world_pos, normal, view_dir, base_color, metallic, roughness, ao, sheen, subsurface, ss_wrap, layer), evaluate_probe_ibl_lobes of [ProbeIBLLobesWGSL] with the Fresnel term and clearcoat of a SpecularLayer; [EvaluateProbeIBLSpecularLayer] is its CPU reference. Include it after [ProbeIBLWGSL] (or [ProbeIBLWGSLForGroup]), [MaterialFeaturesWGSL] and [SpecularLayerWGSL].
const ProbeIBLSpecularLayerWGSL = `
fn evaluate_probe_ibl_specular_layer(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, ao: f32, sheen: vec4<f32>, subsurface: vec4<f32>, ss_wrap: f32, layer: SpecularLayer) -> vec3<f32> {
	let n = normalize(normal);
	let v = normalize(view_dir);
	let m = clamp(metallic, 0.0, 1.0);
	let rough = clamp(roughness, 0.0, 1.0);
	let n_dot_v = max(dot(n, v), 0.0);
	let p5 = pow(clamp(1.0 - n_dot_v, 0.0, 1.0), 5.0);
	let ab_y = probe_env_brdf_approx(vec3<f32>(0.0), rough, n_dot_v).x;
	let ab_x = probe_env_brdf_approx(vec3<f32>(1.0), rough, n_dot_v).x - ab_y;
	let f90 = mix(layer.f90, 1.0, m);
	let fb = mix(vec3<f32>(max(layer.f0.x, max(layer.f0.y, layer.f0.z))), base_color, m);
	var taken = fb + (max(vec3<f32>((1.0 - rough) * f90), fb) - fb) * p5;
	var diel = layer.f0 * ab_x + vec3<f32>(layer.f90 * ab_y);
	var metal = base_color * ab_x + vec3<f32>(ab_y);
	if (layer.film.x > 0.0) {
		let w = specular_film_at(n_dot_v, layer.film.y, layer.film.z);
		let d_ir = specular_film_reflectance(w, layer.f0);
		diel = mix(diel, d_ir * (ab_x + ab_y), layer.film.x);
		metal = mix(metal, specular_film_reflectance(w, base_color) * (ab_x + ab_y), layer.film.x);
		taken = mix(taken, vec3<f32>(max(d_ir.x, max(d_ir.y, d_ir.z))), layer.film.x);
	}
	let irr_raw = evaluate_probe_irradiance_sh(n);
	let r = reflect(-v, n);
	let k = ao * probe_ibl.params.x;
	var ibl = ((vec3<f32>(1.0) - taken) * (1.0 - m) * base_color * (irr_raw * 0.31830989) + sample_probe_specular(world_pos, r, rough) * mix(diel, metal, m)) * k;
	let irr = irr_raw * (k * 0.31830989);
	if (subsurface.w > 0.0) {
		var src = irr;
		if (ss_wrap < 0.0) {
			src = evaluate_probe_irradiance_sh(-n) * (k * 0.31830989);
		}
		ibl = ibl + (vec3<f32>(1.0) - taken) * (1.0 - m) * base_color * subsurface.w * (subsurface.xyz * src - irr);
	}
	if (sheen.x > 0.0 || sheen.y > 0.0 || sheen.z > 0.0) {
		let e = material_sheen_albedo(dot(n, v), sheen.w);
		ibl = ibl * (1.0 - max(sheen.x, max(sheen.y, sheen.z)) * e) + sheen.xyz * (e * irr);
	}
	let cc = clamp(layer.coat, 0.0, 1.0);
	if (cc > 0.0) {
		let nc = normalize(layer.coat_n);
		let ndv = max(dot(nc, v), 1e-4);
		let tv = clamp(1.0 - ndv, 0.0, 1.0);
		let tv2 = tv * tv;
		let f_cc_view = 0.04 + (1.0 - 0.04) * (tv2 * tv2 * tv);
		let cc_rough = clamp(layer.coat_roughness, 0.045, 1.0);
		let cc_spec = sample_probe_specular(world_pos, reflect(-v, nc), cc_rough) * probe_env_brdf_approx(vec3<f32>(0.04, 0.04, 0.04), cc_rough, ndv) * (cc * k);
		ibl = ibl * (1.0 - cc * f_cc_view) + cc_spec;
	}
	return ibl;
}
`
