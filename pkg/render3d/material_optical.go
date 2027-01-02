package render3d

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// OpticalMaterialUniformSize is the byte size of the 16-byte-aligned uniform block [OpticalMaterialUniforms.AppendUniformData] and [OpticalMaterialUniforms.Encode] write (112 bytes of [ExtendedMaterialUniforms] plus 64 bytes of [MaterialOpticalUniform] = 176 bytes).
const OpticalMaterialUniformSize = ExtendedMaterialUniformSize + MaterialOpticalUniformSize

// Binding indices inside [MaterialGroup] (group 1) added by [OpticalMaterialBindGroupLayout] after the 19 bindings (0..18) of [ExtendedMaterialBindGroupLayout].
// Total sampled textures across Camera (0) + OpticalMaterial (14) + Light (1) + TransmissionBackground (1) = 16, staying within WebGPU's 16 sampled textures and 16 samplers per fragment stage limit.
const (
	OpticalMaterialThicknessTextureBinding            uint32 = 19
	OpticalMaterialThicknessSamplerBinding            uint32 = 20
	OpticalMaterialSpecularTextureBinding             uint32 = 21
	OpticalMaterialSpecularSamplerBinding             uint32 = 22
	OpticalMaterialSpecularColorTextureBinding        uint32 = 23
	OpticalMaterialSpecularColorSamplerBinding        uint32 = 24
	OpticalMaterialIridescenceTextureBinding          uint32 = 25
	OpticalMaterialIridescenceSamplerBinding          uint32 = 26
	OpticalMaterialIridescenceThicknessTextureBinding uint32 = 27
	OpticalMaterialIridescenceThicknessSamplerBinding uint32 = 28
)

// BeerLambertAttenuation evaluates exact glTF 2.0 KHR_materials_volume Beer-Lambert transmittance:
//
//	pow(clamp(attenuationColor, 1e-5, 1.0), min(thickness / attenuationDistance, 1e6))
//
// Channels with attenuationColor <= 0 return 0 when thickness > 0 and attenuationDistance is finite positive.
// It returns white (1, 1, 1) when thickness <= 0 or attenuationDistance <= 0 or +Inf/NaN.
// Matches optical_beer_lambert in [OpticalBRDFWGSL].
func BeerLambertAttenuation(attenuationColor math3d.Vec3, attenuationDistance, thickness float32) math3d.Vec3 {
	t := sanitizeNonNegativeFinite(thickness)
	if t <= 0 || !finite(attenuationDistance) || attenuationDistance <= 0 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	invDist := float32(1.0 / float64(attenuationDistance))
	if !finite(invDist) || invDist <= 0 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	expVal := min(float64(t)*float64(invDist), 1.0e6)
	if !(expVal > 0) {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	ch := func(v float32) float32 {
		u := sanitizeUnit(v)
		if !(u > 0) {
			return 0
		}
		c := clampF32(u, 1e-5, 1)
		return float32(math.Pow(float64(c), expVal))
	}
	return math3d.Vec3{
		X: ch(attenuationColor.X),
		Y: ch(attenuationColor.Y),
		Z: ch(attenuationColor.Z),
	}
}

// DispersionIORs computes per-channel RGB indices of refraction for glTF 2.0 KHR_materials_dispersion:
//
//	halfSpread = (ior - 1.0) * 0.025 * dispersion
//	iorR = max(ior - halfSpread, 1.0), iorG = ior, iorB = ior + halfSpread
//
// Matches optical_dispersion_iors in [OpticalBRDFWGSL].
func DispersionIORs(ior, dispersion float32) (iorR, iorG, iorB float32) {
	if !finite(ior) || ior <= 0 {
		ior = DefaultMaterialIOR
	} else if ior < 1 {
		ior = 1
	}
	disp := sanitizeNonNegativeFinite(dispersion)
	halfSpread := (ior - 1.0) * 0.025 * disp
	iorR = max(ior-halfSpread, 1.0)
	iorG = ior
	iorB = ior + halfSpread
	return iorR, iorG, iorB
}

// RefractRay computes the refracted unit ray for unit incident vector incident (pointing into the surface) and unit normal with ratio eta = n1 / n2. On total internal reflection (k < 0), it returns incident unchanged.
// Matches optical_refract in [OpticalBRDFWGSL].
func RefractRay(incident, normal math3d.Vec3, eta float32) math3d.Vec3 {
	nDotI := normal.Dot(incident)
	k := 1.0 - eta*eta*(1.0-nDotI*nDotI)
	if k < 0 {
		return incident
	}
	return incident.Scale(eta).Sub(normal.Scale(eta*nDotI + float32(math.Sqrt(float64(max(k, 0))))))
}

// RefractionUVOffset computes the screen-space UV offset produced by refracting the view ray through a volume of the given thickness and IOR at worldPos with outward unit normal and unit viewDir (from surface to camera).
// Matches optical_refraction_uv_offset in [OpticalBRDFWGSL].
func RefractionUVOffset(worldPos, normal, viewDir math3d.Vec3, ior, thickness float32, viewProj math3d.Mat4) math3d.Vec2 {
	t := sanitizeNonNegativeFinite(thickness)
	if t <= 0 || !finite(ior) || ior <= 1.0 || normal.LenSq() <= 1e-12 || viewDir.LenSq() <= 1e-12 {
		return math3d.Vec2{}
	}
	n := normal.Norm()
	v := viewDir.Norm()
	refr := RefractRay(v.Scale(-1), n, 1.0/ior)
	exitPos := worldPos.Add(refr.Scale(t))
	entryClip := viewProj.MulVec4(math3d.Vec4{X: worldPos.X, Y: worldPos.Y, Z: worldPos.Z, W: 1})
	exitClip := viewProj.MulVec4(math3d.Vec4{X: exitPos.X, Y: exitPos.Y, Z: exitPos.Z, W: 1})
	if !(entryClip.W > 1e-4) || !(exitClip.W > 1e-4) {
		return math3d.Vec2{}
	}
	entryNDCX, entryNDCY := entryClip.X/entryClip.W, entryClip.Y/entryClip.W
	exitNDCX, exitNDCY := exitClip.X/exitClip.W, exitClip.Y/exitClip.W
	return math3d.Vec2{
		X: (exitNDCX - entryNDCX) * 0.5,
		Y: -(exitNDCY - entryNDCY) * 0.5,
	}
}

// DielectricSpecularF0F90 evaluates the glTF 2.0 KHR_materials_specular dielectric F0 and F90:
//
//	f0_ior = ((ior - 1) / (ior + 1))^2
//	dielectricF0 = min(vec3(f0_ior) * specularColor, vec3(1.0)) * specularFactor
//	dielectricF90 = specularFactor
//
// Matches optical_dielectric_f0_f90 in [OpticalBRDFWGSL].
func DielectricSpecularF0F90(ior, specularFactor float32, specularColor math3d.Vec3) (f0 math3d.Vec3, f90 float32) {
	f0IOR := dielectricF0FromIOR(ior)
	sf := sanitizeUnit(specularFactor)
	sc := math3d.Vec3{
		X: sanitizeNonNegativeFinite(specularColor.X),
		Y: sanitizeNonNegativeFinite(specularColor.Y),
		Z: sanitizeNonNegativeFinite(specularColor.Z),
	}
	f0 = math3d.Vec3{
		X: min(f0IOR*sc.X, 1.0) * sf,
		Y: min(f0IOR*sc.Y, 1.0) * sf,
		Z: min(f0IOR*sc.Z, 1.0) * sf,
	}
	return f0, sf
}

func evalIridescenceSensitivity(opd float32, shift math3d.Vec3) math3d.Vec3 {
	if !(math.Abs(float64(opd)) < 1.0e5) {
		return math3d.Vec3{}
	}
	phase := 2.0 * math.Pi * float64(opd) * 1.0e-9
	p2 := phase * phase

	valX, valY, valZ := 5.4856e-13, 4.4201e-13, 5.2481e-13
	posX, posY, posZ := 1.6810e+06, 1.7953e+06, 2.2084e+06
	varX, varY, varZ := 4.3278e+09, 9.3046e+09, 6.6121e+09

	x := valX * math.Sqrt(2.0*math.Pi*varX) * math.Cos(posX*phase+float64(shift.X)) * math.Exp(-min(p2*varX, 80.0))
	y := valY * math.Sqrt(2.0*math.Pi*varY) * math.Cos(posY*phase+float64(shift.Y)) * math.Exp(-min(p2*varY, 80.0))
	z := valZ * math.Sqrt(2.0*math.Pi*varZ) * math.Cos(posZ*phase+float64(shift.Z)) * math.Exp(-min(p2*varZ, 80.0))
	x += 9.7470e-14 * math.Sqrt(2.0*math.Pi*4.5282e+09) * math.Cos(2.2399e+06*phase+float64(shift.X)) * math.Exp(-min(4.5282e+09*p2, 80.0))

	x /= 1.0685e-7
	y /= 1.0685e-7
	z /= 1.0685e-7

	// XYZ_TO_REC709
	return math3d.Vec3{
		X: float32(3.2404542*x - 1.5371385*y - 0.4985314*z),
		Y: float32(-0.9692660*x + 1.8760108*y + 0.0415560*z),
		Z: float32(0.0556434*x - 0.2040259*y + 1.0572252*z),
	}
}

func opticalSmoothstep(edge0, edge1, x float32) float32 {
	t := clampF32((x-edge0)/(edge1-edge0), 0, 1)
	return t * t * (3 - 2*t)
}

// EvalIridescence evaluates Belcour & Barla (2017) / glTF 2.0 KHR_materials_iridescence thin-film interference reflectance for a dielectric layer of index eta2 and thickness thinFilmThickness (in nanometers) sitting between outsideIOR and a substrate of reflectance baseF0, viewed at angle cosine cosTheta1.
// Returns baseF0 unchanged when thinFilmThickness <= 0.
// Matches optical_eval_iridescence in [OpticalBRDFWGSL].
func EvalIridescence(outsideIOR, eta2, cosTheta1, thinFilmThickness float32, baseF0 math3d.Vec3) math3d.Vec3 {
	if !finite(thinFilmThickness) || thinFilmThickness <= 0 {
		return baseF0
	}
	if !finite(outsideIOR) || outsideIOR <= 0 {
		outsideIOR = 1.0
	}
	if !finite(eta2) || eta2 < 1.0 {
		eta2 = DefaultIridescenceIOR
	}
	s := opticalSmoothstep(0, 0.03, thinFilmThickness)
	iridIOR := outsideIOR*(1-s) + eta2*s
	c1 := clampF32(cosTheta1, 0, 1)

	ratio := outsideIOR / max(iridIOR, 1e-4)
	sinTheta2Sq := ratio * ratio * max(1.0-c1*c1, 0)
	cosTheta2Sq := 1.0 - sinTheta2Sq
	if cosTheta2Sq < 0 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	cosTheta2 := float32(math.Sqrt(float64(max(cosTheta2Sq, 0))))

	// First interface: outside -> thin film.
	r0Num := (iridIOR - outsideIOR) / max(iridIOR+outsideIOR, 1e-4)
	r0 := r0Num * r0Num
	r12 := r0 + (1.0-r0)*pow5F32(1.0-c1)
	t121 := 1.0 - r12
	var phi12 float32
	if iridIOR < outsideIOR {
		phi12 = float32(math.Pi)
	}
	phi21 := float32(math.Pi) - phi12

	// Second interface: thin film -> base substrate.
	f0ToIOR := func(v float32) float32 {
		sq := float32(math.Sqrt(float64(clampF32(v, 0, 0.9999))))
		return (1.0 + sq) / max(1.0-sq, 1e-4)
	}
	iorToF0 := func(nT, nI float32) float32 {
		r := (nT - nI) / max(nT+nI, 1e-4)
		return r * r
	}
	baseIOR := math3d.Vec3{
		X: f0ToIOR(baseF0.X),
		Y: f0ToIOR(baseF0.Y),
		Z: f0ToIOR(baseF0.Z),
	}
	r1 := math3d.Vec3{
		X: iorToF0(baseIOR.X, iridIOR),
		Y: iorToF0(baseIOR.Y, iridIOR),
		Z: iorToF0(baseIOR.Z, iridIOR),
	}
	p5c2 := pow5F32(1.0 - cosTheta2)
	r23 := math3d.Vec3{
		X: r1.X + (1.0-r1.X)*p5c2,
		Y: r1.Y + (1.0-r1.Y)*p5c2,
		Z: r1.Z + (1.0-r1.Z)*p5c2,
	}
	var phi23 math3d.Vec3
	if baseIOR.X < iridIOR {
		phi23.X = float32(math.Pi)
	}
	if baseIOR.Y < iridIOR {
		phi23.Y = float32(math.Pi)
	}
	if baseIOR.Z < iridIOR {
		phi23.Z = float32(math.Pi)
	}

	opd := 2.0 * iridIOR * thinFilmThickness * cosTheta2
	phi := math3d.Vec3{X: phi21 + phi23.X, Y: phi21 + phi23.Y, Z: phi21 + phi23.Z}

	r123 := math3d.Vec3{
		X: clampF32(r12*r23.X, 1e-5, 0.9999),
		Y: clampF32(r12*r23.Y, 1e-5, 0.9999),
		Z: clampF32(r12*r23.Z, 1e-5, 0.9999),
	}
	r123Sqrt := math3d.Vec3{
		X: float32(math.Sqrt(float64(r123.X))),
		Y: float32(math.Sqrt(float64(r123.Y))),
		Z: float32(math.Sqrt(float64(r123.Z))),
	}
	t121Sq := t121 * t121
	rs := math3d.Vec3{
		X: t121Sq * r23.X / (1.0 - r123.X),
		Y: t121Sq * r23.Y / (1.0 - r123.Y),
		Z: t121Sq * r23.Z / (1.0 - r123.Z),
	}

	resp := math3d.Vec3{X: r12 + rs.X, Y: r12 + rs.Y, Z: r12 + rs.Z}
	cm := math3d.Vec3{X: rs.X - t121, Y: rs.Y - t121, Z: rs.Z - t121}
	for m := 1; m <= 2; m++ {
		cm = math3d.Vec3{X: cm.X * r123Sqrt.X, Y: cm.Y * r123Sqrt.Y, Z: cm.Z * r123Sqrt.Z}
		fm := float32(m)
		sm := evalIridescenceSensitivity(fm*opd, phi.Scale(fm)).Scale(2.0)
		resp.X += cm.X * sm.X
		resp.Y += cm.Y * sm.Y
		resp.Z += cm.Z * sm.Z
	}
	return math3d.Vec3{
		X: max(resp.X, 0),
		Y: max(resp.Y, 0),
		Z: max(resp.Z, 0),
	}
}

// OpticalEvalInput holds surface parameters for [EvaluateOpticalPBR], matching optical_pbr_direct in [OpticalBRDFWGSL].
type OpticalEvalInput struct {
	BaseColor            math3d.Vec3
	Metallic             float32
	Roughness            float32
	IOR                  float32
	Transmission         float32
	SpecularFactor       float32
	SpecularColor        math3d.Vec3
	IridescenceFactor    float32
	IridescenceIOR       float32
	IridescenceThickness float32
	OutsideIOR           float32
	// specularCut is the SpecularCut of the light being evaluated.
	specularCut float32
}

// EvaluateOpticalPBR evaluates the direct GGX metallic-roughness BRDF with KHR_materials_specular (dielectric F0/F90 + energy-conserving diffuse weight 1 - max(F)) and KHR_materials_iridescence (Belcour & Barla thin-film interference) for unit vectors n, v, l, returning BRDF (without N·L or light radiance multiplication).
// Matches optical_pbr_brdf in [OpticalBRDFWGSL].
func EvaluateOpticalPBR(n, v, l math3d.Vec3, in OpticalEvalInput) math3d.Vec3 {
	if n.LenSq() <= 1e-12 || v.LenSq() <= 1e-12 || l.LenSq() <= 1e-12 {
		return math3d.Vec3{}
	}
	n = n.Norm()
	v = v.Norm()
	l = l.Norm()
	ndl := n.Dot(l)
	ndvRaw := n.Dot(v)
	if ndl <= 0 || ndvRaw <= 0 {
		return math3d.Vec3{}
	}
	ndv := max(ndvRaw, 1e-4)
	m := clampF32(in.Metallic, 0, 1)
	r := clampF32(in.Roughness, minPBRRoughness, 1)
	tr := clampF32(in.Transmission, 0, 1)
	ior := in.IOR
	if ior <= 0 {
		ior = DefaultMaterialIOR
	}
	outsideIOR := in.OutsideIOR
	if outsideIOR <= 0 {
		outsideIOR = 1.0
	}

	dielectricF0, dielectricF90 := DielectricSpecularF0F90(ior, in.SpecularFactor, in.SpecularColor)
	iridFactor := sanitizeUnit(in.IridescenceFactor)
	iridActive := iridFactor > 0 && in.IridescenceThickness > 0
	var iridDielectric, iridMetal math3d.Vec3
	if iridActive {
		iridDielectric = EvalIridescence(outsideIOR, in.IridescenceIOR, ndv, in.IridescenceThickness, dielectricF0)
		iridMetal = EvalIridescence(outsideIOR, in.IridescenceIOR, ndv, in.IridescenceThickness, in.BaseColor)
	}

	invPi := float32(1.0 / math.Pi)
	hRaw := v.Add(l)
	hLen2 := hRaw.LenSq()
	if hLen2 <= 1e-8 {
		fDiel := dielectricF0
		if iridActive {
			fDiel = mixVec3(fDiel, iridDielectric, iridFactor)
		}
		maxFDiel := max(fDiel.X, max(fDiel.Y, fDiel.Z))
		diffScale := max(1.0-maxFDiel, 0) * (1.0 - m) * (1.0 - tr) * invPi
		return in.BaseColor.Scale(diffScale)
	}
	h := hRaw.Scale(1.0 / float32(math.Sqrt(float64(hLen2))))
	ndh := max(n.Dot(h), 0)
	vdh := max(v.Dot(h), 0)

	alpha := r * r
	alpha2 := alpha * alpha
	denom := ndh*ndh*(alpha2-1.0) + 1.0
	dTerm := alpha2 / max(float32(math.Pi)*denom*denom, 1e-7)

	ggxV := ndl * float32(math.Sqrt(float64(max(ndv*ndv*(1.0-alpha2)+alpha2, 0))))
	ggxL := ndv * float32(math.Sqrt(float64(max(ndl*ndl*(1.0-alpha2)+alpha2, 0))))
	vis := 0.5 / max(ggxV+ggxL, 1e-5)

	p5 := pow5F32(1.0 - vdh)
	fDiel := math3d.Vec3{
		X: dielectricF0.X + (dielectricF90-dielectricF0.X)*p5,
		Y: dielectricF0.Y + (dielectricF90-dielectricF0.Y)*p5,
		Z: dielectricF0.Z + (dielectricF90-dielectricF0.Z)*p5,
	}
	fMetal := math3d.Vec3{
		X: in.BaseColor.X + (1.0-in.BaseColor.X)*p5,
		Y: in.BaseColor.Y + (1.0-in.BaseColor.Y)*p5,
		Z: in.BaseColor.Z + (1.0-in.BaseColor.Z)*p5,
	}
	if iridActive {
		fDiel = mixVec3(fDiel, iridDielectric, iridFactor)
		fMetal = mixVec3(fMetal, iridMetal, iridFactor)
	}
	fTerm := mixVec3(fDiel, fMetal, m)
	spec := fTerm.Scale(dTerm * vis * (1 - in.specularCut))

	maxFDiel := max(fDiel.X, max(fDiel.Y, fDiel.Z))
	diffScale := max(1.0-maxFDiel, 0) * (1.0 - m) * (1.0 - tr) * invPi
	diff := in.BaseColor.Scale(diffScale)
	return diff.Add(spec)
}

func evalOpticalAmbient(n, v, skyColor, groundColor math3d.Vec3, occlusion float32, in OpticalEvalInput) math3d.Vec3 {
	ndv := max(n.Dot(v), 1e-4)
	m := clampF32(in.Metallic, 0, 1)
	r := clampF32(in.Roughness, minPBRRoughness, 1)
	tr := clampF32(in.Transmission, 0, 1)
	ior := in.IOR
	if ior <= 0 {
		ior = DefaultMaterialIOR
	}
	outsideIOR := in.OutsideIOR
	if outsideIOR <= 0 {
		outsideIOR = 1.0
	}

	dielectricF0, dielectricF90 := DielectricSpecularF0F90(ior, in.SpecularFactor, in.SpecularColor)
	fMaxDiel := math3d.Vec3{
		X: max((1.0-r)*dielectricF90, dielectricF0.X),
		Y: max((1.0-r)*dielectricF90, dielectricF0.Y),
		Z: max((1.0-r)*dielectricF90, dielectricF0.Z),
	}
	fMaxMetal := math3d.Vec3{
		X: max(1.0-r, in.BaseColor.X),
		Y: max(1.0-r, in.BaseColor.Y),
		Z: max(1.0-r, in.BaseColor.Z),
	}
	p5 := pow5F32(1.0 - ndv)
	fAmbDiel := math3d.Vec3{
		X: dielectricF0.X + (fMaxDiel.X-dielectricF0.X)*p5,
		Y: dielectricF0.Y + (fMaxDiel.Y-dielectricF0.Y)*p5,
		Z: dielectricF0.Z + (fMaxDiel.Z-dielectricF0.Z)*p5,
	}
	fAmbMetal := math3d.Vec3{
		X: in.BaseColor.X + (fMaxMetal.X-in.BaseColor.X)*p5,
		Y: in.BaseColor.Y + (fMaxMetal.Y-in.BaseColor.Y)*p5,
		Z: in.BaseColor.Z + (fMaxMetal.Z-in.BaseColor.Z)*p5,
	}
	iridFactor := sanitizeUnit(in.IridescenceFactor)
	if iridFactor > 0 && in.IridescenceThickness > 0 {
		iridDiel := EvalIridescence(outsideIOR, in.IridescenceIOR, ndv, in.IridescenceThickness, dielectricF0)
		iridMetal := EvalIridescence(outsideIOR, in.IridescenceIOR, ndv, in.IridescenceThickness, in.BaseColor)
		fAmbDiel = mixVec3(fAmbDiel, iridDiel, iridFactor)
		fAmbMetal = mixVec3(fAmbMetal, iridMetal, iridFactor)
	}
	fAmb := mixVec3(fAmbDiel, fAmbMetal, m)
	maxFDiel := max(fAmbDiel.X, max(fAmbDiel.Y, fAmbDiel.Z))

	skyT := clampF32(n.Y*0.5+0.5, 0, 1)
	ambEnv := mixVec3(groundColor, skyColor, skyT)
	diffScale := max(1.0-maxFDiel, 0) * (1.0 - m) * (1.0 - tr)
	ambDiff := math3d.Vec3{
		X: diffScale * in.BaseColor.X * ambEnv.X,
		Y: diffScale * in.BaseColor.Y * ambEnv.Y,
		Z: diffScale * in.BaseColor.Z * ambEnv.Z,
	}

	refl := n.Scale(2 * n.Dot(v)).Sub(v)
	reflT := clampF32(refl.Y*0.5+0.5, 0, 1)
	reflMix := reflT*(1-r*r) + 0.5*(r*r)
	reflEnv := mixVec3(groundColor, skyColor, reflMix)
	specScale := 1.0 - 0.5*r
	ambSpec := math3d.Vec3{
		X: reflEnv.X * fAmb.X * specScale,
		Y: reflEnv.Y * fAmb.Y * specScale,
		Z: reflEnv.Z * fAmb.Z * specScale,
	}
	return ambDiff.Add(ambSpec).Scale(occlusion)
}

// OpticalMaterialEvalInput supplies sampled textures, geometry, lighting, and optional background sampling to [EvaluateOpticalMaterial].
type OpticalMaterialEvalInput struct {
	MaterialEvalInput
	// WorldPos is the shaded fragment's world-space position (used for refraction UV offset and LightRig point/spot lights).
	WorldPos math3d.Vec3
	// ViewProj is the camera view-projection matrix (used for screen-space IOR refraction UV offset).
	ViewProj math3d.Mat4
	// ScreenUV is the fragment's base screen-space UV in [0, 1]^2 (used when SampleBackground is set).
	ScreenUV math3d.Vec2
	// LightRig, when non-nil, shades with the LightRig (matching OpticalMaterialLit*WGSL) instead of MaterialEvalInput.Light (default hemisphere light).
	LightRig *LightRig
	// ThicknessSample is the linear green-channel sample of VolumeFeature.ThicknessTexture; zero defaults to 1.0 when ThicknessSampleSet is false.
	ThicknessSample    float32
	ThicknessSampleSet bool
	// SpecularSample is the linear alpha-channel sample of SpecularFeature.SpecularTexture; defaults to 1.0 when SpecularSampleSet is false.
	SpecularSample    float32
	SpecularSampleSet bool
	// SpecularColorSample is the linear RGB sample of SpecularFeature.SpecularColorTexture; defaults to (1, 1, 1) when SpecularColorSampleSet is false.
	SpecularColorSample    [3]float32
	SpecularColorSampleSet bool
	// IridescenceSample is the linear red-channel sample of IridescenceFeature.IridescenceTexture; defaults to 1.0 when IridescenceSampleSet is false.
	IridescenceSample    float32
	IridescenceSampleSet bool
	// IridescenceThicknessSample is the linear green-channel sample of IridescenceFeature.IridescenceThicknessTexture; defaults to 1.0 (maximum thickness per glTF 2.0 spec) when IridescenceThicknessSampleSet is false.
	IridescenceThicknessSample    float32
	IridescenceThicknessSampleSet bool
	// SampleBackground optionally samples the linear opaque background at a screen UV in [0, 1]^2 (for testing IOR refraction and chromatic dispersion). When nil, MaterialEvalInput.BackgroundColor is used uniformly.
	SampleBackground func(uv math3d.Vec2) [3]float32
}

// EvaluateOpticalMaterial is the pure-Go CPU reference for [GPUOpticalMaterial] / [NewOpticalMaterialPipeline], matching [OpticalMaterialWGSL] and [OpticalMaterialLitTransmissionWGSL] across Beer-Lambert volume absorption, screen-space IOR refraction, chromatic dispersion, dielectric specular F0/F90, and Belcour & Barla thin-film iridescence.
func EvaluateOpticalMaterial(m Material, in OpticalMaterialEvalInput) MaterialEvalResult {
	if m.ClipPlanes != nil {
		pos := in.WorldPos
		if pos == (math3d.Vec3{}) {
			pos = in.MaterialEvalInput.WorldPos
		}
		if m.ClipPlanes.ShouldClip(pos) {
			return MaterialEvalResult{Discarded: true}
		}
	}
	baseSample := in.BaseColorSample
	if !in.HasBaseColorSample {
		baseSample = [4]float32{1, 1, 1, 1}
	}
	baseColor := math3d.Vec3{
		X: m.BaseColorFactor[0] * baseSample[0],
		Y: m.BaseColorFactor[1] * baseSample[1],
		Z: m.BaseColorFactor[2] * baseSample[2],
	}
	baseAlpha := m.BaseColorFactor[3] * baseSample[3]

	if m.AlphaMode == AlphaMask && baseAlpha < m.AlphaCutoff {
		return MaterialEvalResult{Discarded: true}
	}

	geomN := in.Normal
	if geomN.LenSq() < 1e-12 {
		geomN = math3d.Vec3{Z: 1}
	} else {
		geomN = geomN.Norm()
	}
	if m.DoubleSided && !in.FrontFacing {
		geomN = geomN.Scale(-1)
	}
	n := geomN
	if m.NormalTexture != nil || in.HasNormalSample {
		ns := in.NormalSample
		if !in.HasNormalSample {
			ns = [3]float32{0.5, 0.5, 1}
		}
		tVec, bVec := resolveTangentBasis(geomN, in.Tangent, in.Bitangent)
		ux := (ns[0]*2 - 1) * m.NormalScale
		uy := (ns[1]*2 - 1) * m.NormalScale
		uz := ns[2]*2 - 1
		nTS := math3d.Vec3{X: ux, Y: uy, Z: uz}.Norm()
		n = tVec.Scale(nTS.X).Add(bVec.Scale(nTS.Y)).Add(geomN.Scale(nTS.Z)).Norm()
	}

	nc := geomN
	if m.ClearcoatNormalTexture != nil || in.HasClearcoatNormalSample {
		ns := in.ClearcoatNormalSample
		if !in.HasClearcoatNormalSample {
			ns = [3]float32{0.5, 0.5, 1}
		}
		tVec, bVec := resolveTangentBasis(geomN, in.Tangent, in.Bitangent)
		ux := (ns[0]*2 - 1) * m.ClearcoatNormalScale
		uy := (ns[1]*2 - 1) * m.ClearcoatNormalScale
		uz := ns[2]*2 - 1
		nTS := math3d.Vec3{X: ux, Y: uy, Z: uz}.Norm()
		nc = tVec.Scale(nTS.X).Add(bVec.Scale(nTS.Y)).Add(geomN.Scale(nTS.Z)).Norm()
	}

	metSample, roughSample := float32(1), float32(1)
	if in.HasMetallicRoughnessSample {
		metSample = in.MetallicSample
		roughSample = in.RoughnessSample
	}
	metallic := clampF32(m.MetallicFactor*metSample, 0, 1)
	roughness := clampF32(m.RoughnessFactor*roughSample, minPBRRoughness, 1)

	occSample := in.OcclusionSample
	if !in.HasOcclusionSample {
		occSample = 1
	}
	occlusion := 1*(1-m.OcclusionStrength) + occSample*m.OcclusionStrength

	emissive := math3d.Vec3{X: m.EmissiveFactor[0], Y: m.EmissiveFactor[1], Z: m.EmissiveFactor[2]}
	if m.EmissiveTexture != nil || in.HasEmissiveSample {
		es := in.EmissiveSample
		if !in.HasEmissiveSample {
			es = [3]float32{0, 0, 0}
		}
		emissive = math3d.Vec3{X: emissive.X * es[0], Y: emissive.Y * es[1], Z: emissive.Z * es[2]}
	}

	ccSample := in.ClearcoatSample
	if !in.HasClearcoatSample {
		ccSample = 1
	}
	clearcoat := clampF32(m.ClearcoatFactor*ccSample, 0, 1)
	ccRoughSample := in.ClearcoatRoughnessSample
	if !in.HasClearcoatRoughnessSample {
		ccRoughSample = 1
	}
	ccRoughness := clampF32(m.ClearcoatRoughnessFactor*ccRoughSample, minPBRRoughness, 1)

	trSample := in.TransmissionSample
	if !in.HasTransmissionSample {
		trSample = 1
	}
	transmission := clampF32(m.TransmissionFactor*trSample, 0, 1)

	opt := m.OpticalUniform()
	thickSample := float32(1)
	if in.ThicknessSampleSet {
		thickSample = clampF32(in.ThicknessSample, 0, 1)
	}
	thickness := sanitizeNonNegativeFinite(opt.ThicknessFactor * thickSample)

	specSample := float32(1)
	if in.SpecularSampleSet {
		specSample = clampF32(in.SpecularSample, 0, 1)
	}
	specFactor := clampF32(opt.SpecularFactor*specSample, 0, 1)

	specColorSample := math3d.Vec3{X: 1, Y: 1, Z: 1}
	if in.SpecularColorSampleSet {
		specColorSample = math3d.Vec3{
			X: sanitizeNonNegativeFinite(in.SpecularColorSample[0]),
			Y: sanitizeNonNegativeFinite(in.SpecularColorSample[1]),
			Z: sanitizeNonNegativeFinite(in.SpecularColorSample[2]),
		}
	}
	specColor := math3d.Vec3{
		X: opt.SpecularColorFactor.X * specColorSample.X,
		Y: opt.SpecularColorFactor.Y * specColorSample.Y,
		Z: opt.SpecularColorFactor.Z * specColorSample.Z,
	}

	iridSample := float32(1)
	if in.IridescenceSampleSet {
		iridSample = clampF32(in.IridescenceSample, 0, 1)
	}
	iridFactor := clampF32(opt.IridescenceFactor*iridSample, 0, 1)

	iridThickSample := float32(1)
	if in.IridescenceThicknessSampleSet {
		iridThickSample = clampF32(in.IridescenceThicknessSample, 0, 1)
	}
	iridThickness := opt.IridescenceThicknessMin*(1-iridThickSample) + opt.IridescenceThicknessMax*iridThickSample

	vDir := in.ViewDir
	if vDir.LenSq() < 1e-12 {
		vDir = math3d.Vec3{Z: 1}
	} else {
		vDir = vDir.Norm()
	}

	outsideIOR := 1.0 + 0.5*clearcoat
	evalIn := OpticalEvalInput{
		BaseColor:            baseColor,
		Metallic:             metallic,
		Roughness:            roughness,
		IOR:                  opt.IOR,
		Transmission:         transmission,
		SpecularFactor:       specFactor,
		SpecularColor:        specColor,
		IridescenceFactor:    iridFactor,
		IridescenceIOR:       opt.IridescenceIOR,
		IridescenceThickness: iridThickness,
		OutsideIOR:           outsideIOR,
	}

	// Background transmission with Beer-Lambert absorption, screen-space refraction offset, and chromatic dispersion.
	var transmitted math3d.Vec3
	if transmission > 0 {
		sampleBG := func(uv math3d.Vec2) math3d.Vec3 {
			u := clampF32(uv.X, 0, 1)
			v := clampF32(uv.Y, 0, 1)
			if in.SampleBackground != nil {
				c := in.SampleBackground(math3d.Vec2{X: u, Y: v})
				return math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}
			}
			return math3d.Vec3{X: in.BackgroundColor[0], Y: in.BackgroundColor[1], Z: in.BackgroundColor[2]}
		}
		var bgLinear math3d.Vec3
		if thickness > 0 && opt.IOR > 1.0 {
			if opt.Dispersion > 0 {
				iorR, iorG, iorB := DispersionIORs(opt.IOR, opt.Dispersion)
				offR := RefractionUVOffset(in.WorldPos, n, vDir, iorR, thickness, in.ViewProj)
				offG := RefractionUVOffset(in.WorldPos, n, vDir, iorG, thickness, in.ViewProj)
				offB := RefractionUVOffset(in.WorldPos, n, vDir, iorB, thickness, in.ViewProj)
				bgLinear = math3d.Vec3{
					X: sampleBG(in.ScreenUV.Add(offR)).X,
					Y: sampleBG(in.ScreenUV.Add(offG)).Y,
					Z: sampleBG(in.ScreenUV.Add(offB)).Z,
				}
			} else {
				off := RefractionUVOffset(in.WorldPos, n, vDir, opt.IOR, thickness, in.ViewProj)
				bgLinear = sampleBG(in.ScreenUV.Add(off))
			}
		} else {
			bgLinear = sampleBG(in.ScreenUV)
		}

		volAtten := BeerLambertAttenuation(opt.AttenuationColor, opt.AttenuationDistance, thickness)
		ndv := max(n.Dot(vDir), 1e-4)
		dielF0, dielF90 := DielectricSpecularF0F90(opt.IOR, specFactor, specColor)
		p5 := pow5F32(1.0 - ndv)
		fViewDiel := math3d.Vec3{
			X: dielF0.X + (dielF90-dielF0.X)*p5,
			Y: dielF0.Y + (dielF90-dielF0.Y)*p5,
			Z: dielF0.Z + (dielF90-dielF0.Z)*p5,
		}
		if iridFactor > 0 && iridThickness > 0 {
			iridDiel := EvalIridescence(outsideIOR, opt.IridescenceIOR, ndv, iridThickness, dielF0)
			fViewDiel = mixVec3(fViewDiel, iridDiel, iridFactor)
		}
		maxFView := max(fViewDiel.X, max(fViewDiel.Y, fViewDiel.Z))
		trWeight := max(1.0-maxFView, 0) * (1.0 - metallic) * transmission
		transmitted = math3d.Vec3{
			X: trWeight * baseColor.X * volAtten.X * bgLinear.X,
			Y: trWeight * baseColor.Y * volAtten.Y * bgLinear.Y,
			Z: trWeight * baseColor.Z * volAtten.Z * bgLinear.Z,
		}
	}

	var linearRGB math3d.Vec3
	if in.LightRig != nil {
		rig := *in.LightRig
		amb := rig.Ambient.Color.Scale(rig.Ambient.Intensity)
		baseLit := math3d.Vec3{
			X: amb.X * baseColor.X * (1.0 - transmission) * occlusion,
			Y: amb.Y * baseColor.Y * (1.0 - transmission) * occlusion,
			Z: amb.Z * baseColor.Z * (1.0 - transmission) * occlusion,
		}.Add(transmitted)
		var ccLit math3d.Vec3

		for i := 0; i < len(rig.Directional) && i < MaxDirectionalLights; i++ {
			dl := rig.Directional[i]
			evalIn.specularCut = dl.SpecularCut
			if dl.Direction.LenSq() <= 1e-12 {
				continue
			}
			lDir := dl.Direction.Scale(-1).Norm()
			ndl := max(n.Dot(lDir), 0)
			rad := dl.Color.Scale(dl.Intensity)
			if ndl > 0 {
				brdf := EvaluateOpticalPBR(n, vDir, lDir, evalIn)
				baseLit.X += brdf.X * rad.X * ndl
				baseLit.Y += brdf.Y * rad.Y * ndl
				baseLit.Z += brdf.Z * rad.Z * ndl
			}
			if clearcoat > 0 {
				ccLit = ccLit.Add(evalClearcoatDirect(nc, vDir, lDir, rad, ccRoughness).Scale(1 - evalIn.specularCut))
			}
		}
		for i := 0; i < len(rig.Point) && i < MaxPointLights; i++ {
			pl := rig.Point[i]
			evalIn.specularCut = pl.SpecularCut
			toLight := pl.Position.Sub(in.WorldPos)
			distSq := toLight.LenSq()
			atten := PointLightAttenuation(distSq, pl.Range)
			if atten > 0 && distSq > 1e-12 {
				lDir := toLight.Scale(1.0 / float32(math.Sqrt(float64(distSq))))
				ndl := max(n.Dot(lDir), 0)
				rad := pl.Color.Scale(pl.Intensity * atten)
				if ndl > 0 {
					brdf := EvaluateOpticalPBR(n, vDir, lDir, evalIn)
					baseLit.X += brdf.X * rad.X * ndl
					baseLit.Y += brdf.Y * rad.Y * ndl
					baseLit.Z += brdf.Z * rad.Z * ndl
				}
				if clearcoat > 0 {
					ccLit = ccLit.Add(evalClearcoatDirect(nc, vDir, lDir, rad, ccRoughness).Scale(1 - evalIn.specularCut))
				}
			}
		}
		for i := 0; i < len(rig.Spot) && i < MaxSpotLights; i++ {
			sl := rig.Spot[i]
			evalIn.specularCut = sl.SpecularCut
			toLight := sl.Position.Sub(in.WorldPos)
			distSq := toLight.LenSq()
			if distSq <= 1e-12 || sl.Direction.LenSq() <= 1e-12 {
				continue
			}
			lDir := toLight.Scale(1.0 / float32(math.Sqrt(float64(distSq))))
			scale, offset := sl.ConeScaleOffset()
			atten := PointLightAttenuation(distSq, sl.Range) * SpotConeAttenuation(sl.Direction.Norm(), lDir, scale, offset)
			if atten > 0 {
				ndl := max(n.Dot(lDir), 0)
				rad := sl.Color.Scale(sl.Intensity * atten)
				if ndl > 0 {
					brdf := EvaluateOpticalPBR(n, vDir, lDir, evalIn)
					baseLit.X += brdf.X * rad.X * ndl
					baseLit.Y += brdf.Y * rad.Y * ndl
					baseLit.Z += brdf.Z * rad.Z * ndl
				}
				if clearcoat > 0 {
					ccLit = ccLit.Add(evalClearcoatDirect(nc, vDir, lDir, rad, ccRoughness).Scale(1 - evalIn.specularCut))
				}
			}
		}

		linearRGB = baseLit
		if clearcoat > 0 {
			ncdv := max(nc.Dot(vDir), 1e-4)
			fCCView := float32(0.04) + (1-0.04)*pow5F32(1-ncdv)
			ccAmb := amb.Scale(fCCView * occlusion)
			linearRGB = baseLit.Scale(1 - clearcoat*fCCView).Add(ccLit.Add(ccAmb).Scale(clearcoat))
		}
		linearRGB = linearRGB.Add(emissive)
	} else {
		light := in.Light
		if light == (MaterialLight{}) {
			light = DefaultMaterialLight()
		}
		lDir := light.Direction
		if lDir.LenSq() < 1e-12 {
			lDir = DefaultMaterialLight().Direction
		} else {
			lDir = lDir.Norm()
		}
		ndl := max(n.Dot(lDir), 0)
		var direct math3d.Vec3
		if ndl > 0 {
			brdf := EvaluateOpticalPBR(n, vDir, lDir, evalIn)
			direct = math3d.Vec3{
				X: brdf.X * light.Color.X * ndl,
				Y: brdf.Y * light.Color.Y * ndl,
				Z: brdf.Z * light.Color.Z * ndl,
			}
		}
		ambient := evalOpticalAmbient(n, vDir, light.SkyColor, light.GroundColor, occlusion, evalIn)
		linearRGB = direct.Add(ambient).Add(emissive).Add(transmitted)
		if clearcoat > 0 {
			ncdv := max(nc.Dot(vDir), 1e-4)
			fCCView := float32(0.04) + (1-0.04)*pow5F32(1-ncdv)
			ccDirect := evalClearcoatDirect(nc, vDir, lDir, light.Color, ccRoughness)
			ccAmbient := evalClearcoatAmbient(nc, vDir, light.SkyColor, light.GroundColor, ccRoughness, occlusion)
			linearRGB = linearRGB.Scale(1 - clearcoat*fCCView).Add(ccDirect.Add(ccAmbient).Scale(clearcoat))
		}
	}

	var srgbRGB math3d.Vec3
	if in.LightRig != nil {
		srgbRGB = LinearToSRGB(linearRGB)
	} else {
		srgbRGB = evalTonemapSRGB(linearRGB)
	}

	outAlpha := float32(1)
	if m.AlphaMode == AlphaBlend {
		outAlpha = baseAlpha
	}
	return MaterialEvalResult{
		Linear:    math3d.Vec4{X: linearRGB.X, Y: linearRGB.Y, Z: linearRGB.Z, W: outAlpha},
		SRGB:      math3d.Vec4{X: srgbRGB.X, Y: srgbRGB.Y, Z: srgbRGB.Z, W: outAlpha},
		Normal:    n,
		Metallic:  metallic,
		Roughness: roughness,
	}
}

// OpticalMaterialUniforms holds the 176-byte uniform payload encoded for struct OpticalMaterialUniforms in [OpticalMaterialBindingsWGSL].
type OpticalMaterialUniforms struct {
	ExtendedMaterialUniforms
	Optical MaterialOpticalUniform
}

// OpticalUniforms packs m's extended PBR and optical extension parameters into [OpticalMaterialUniforms].
func (m Material) OpticalUniforms() OpticalMaterialUniforms {
	return OpticalMaterialUniforms{
		ExtendedMaterialUniforms: m.ExtendedUniforms(),
		Optical:                  m.OpticalUniform(),
	}
}

// AppendUniformData appends u's 176-byte little-endian uniform block to dst and returns the extended slice without allocating when dst has capacity.
func (u OpticalMaterialUniforms) AppendUniformData(dst []byte) []byte {
	start := len(dst)
	dst = grow(dst, OpticalMaterialUniformSize)
	u.Encode(dst[start : start+OpticalMaterialUniformSize])
	return dst
}

// Encode writes u into dst[:OpticalMaterialUniformSize] in the 16-byte-aligned little-endian layout declared by [OpticalMaterialBindingsWGSL]. It panics if len(dst) < OpticalMaterialUniformSize.
func (u *OpticalMaterialUniforms) Encode(dst []byte) []byte {
	if len(dst) < OpticalMaterialUniformSize {
		panic("render3d: OpticalMaterialUniforms.Encode: dst shorter than OpticalMaterialUniformSize")
	}
	dst = dst[:OpticalMaterialUniformSize]
	u.ExtendedMaterialUniforms.Encode(dst[:ExtendedMaterialUniformSize])
	u.Optical.Encode(dst[ExtendedMaterialUniformSize:OpticalMaterialUniformSize])
	return dst
}

// OpticalMaterialBindGroupLayout creates the [MaterialGroup] bind group layout shared by every [GPUOpticalMaterial]: the 176-byte uniform buffer at binding 0, the nine extended PBR texture/sampler pairs at bindings 1..18, and the five optical extension texture/sampler pairs (thickness, specular, specularColor, iridescence, iridescenceThickness) at bindings 19..28.
func OpticalMaterialBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidMaterial)
	}
	var layout *gpu.BindGroupLayout
	var err error
	runInScope(cx, func() {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: "render3d.material.optical",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: MaterialUniformBinding, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: MaterialBaseColorTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: MaterialBaseColorSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: MaterialMetallicRoughnessTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: MaterialMetallicRoughnessSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: MaterialNormalTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: MaterialNormalSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: MaterialOcclusionTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: MaterialOcclusionSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: MaterialEmissiveTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: MaterialEmissiveSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: ExtendedMaterialClearcoatTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: ExtendedMaterialClearcoatSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: ExtendedMaterialClearcoatRoughnessTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: ExtendedMaterialClearcoatRoughnessSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: ExtendedMaterialClearcoatNormalTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: ExtendedMaterialClearcoatNormalSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: ExtendedMaterialTransmissionTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: ExtendedMaterialTransmissionSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: OpticalMaterialThicknessTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: OpticalMaterialThicknessSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: OpticalMaterialSpecularTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: OpticalMaterialSpecularSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: OpticalMaterialSpecularColorTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: OpticalMaterialSpecularColorSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: OpticalMaterialIridescenceTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: OpticalMaterialIridescenceSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: OpticalMaterialIridescenceThicknessTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: OpticalMaterialIridescenceThicknessSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
	})
	return layout, err
}

// OpticalMaterialDefaults owns the opt-in optical [MaterialGroup] bind group layout (29 entries) and shared 1x1 fallback textures/sampler used by [NewGPUOpticalMaterial], keeping standard [MaterialDefaults] and [ExtendedMaterialDefaults] untouched.
type OpticalMaterialDefaults struct {
	scope     *core.Scope
	base      *MaterialDefaults
	optLayout *gpu.BindGroupLayout
}

// NewOpticalMaterialDefaults allocates an [OpticalMaterialDefaults] on dev owned by cx.
func NewOpticalMaterialDefaults(cx *core.Scope, dev *gpu.Device, opts MaterialDefaultsOptions) (*OpticalMaterialDefaults, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidMaterial)
	}
	child := ownedChildScope(cx)
	var base *MaterialDefaults
	var optLayout *gpu.BindGroupLayout
	var err error
	runInScope(child, func() {
		base, err = NewMaterialDefaults(child, dev, opts)
		if err != nil {
			return
		}
		optLayout, err = OpticalMaterialBindGroupLayout(child, dev)
		if err != nil {
			_ = base.Close()
			base = nil
		}
	})
	if err != nil {
		if child != nil {
			child.Dispose()
		}
		return nil, err
	}
	return &OpticalMaterialDefaults{
		scope:     child,
		base:      base,
		optLayout: optLayout,
	}, nil
}

// Layout returns the optical [MaterialGroup] bind group layout for [NewOpticalMaterialPipeline].
func (d *OpticalMaterialDefaults) Layout() *gpu.BindGroupLayout {
	if d == nil {
		return nil
	}
	return d.optLayout
}

// Base returns the underlying [MaterialDefaults].
func (d *OpticalMaterialDefaults) Base() *MaterialDefaults {
	if d == nil {
		return nil
	}
	return d.base
}

// WhiteSRGB returns the shared 1x1 sRGB white fallback texture.
func (d *OpticalMaterialDefaults) WhiteSRGB() *GPUTexture {
	if d == nil || d.base == nil {
		return nil
	}
	return d.base.WhiteSRGB()
}

// WhiteLinear returns the shared 1x1 linear white fallback texture.
func (d *OpticalMaterialDefaults) WhiteLinear() *GPUTexture {
	if d == nil || d.base == nil {
		return nil
	}
	return d.base.WhiteLinear()
}

// FlatNormal returns the shared 1x1 linear flat tangent-space normal fallback texture.
func (d *OpticalMaterialDefaults) FlatNormal() *GPUTexture {
	if d == nil || d.base == nil {
		return nil
	}
	return d.base.FlatNormal()
}

// Black returns the shared 1x1 sRGB black fallback texture.
func (d *OpticalMaterialDefaults) Black() *GPUTexture {
	if d == nil || d.base == nil {
		return nil
	}
	return d.base.Black()
}

// Sampler returns the shared default linear-repeat sampler.
func (d *OpticalMaterialDefaults) Sampler() *GPUSampler {
	if d == nil || d.base == nil {
		return nil
	}
	return d.base.Sampler()
}

// ByteSize returns the GPU texture memory held by the fallback textures.
func (d *OpticalMaterialDefaults) ByteSize() uint64 {
	if d == nil || d.base == nil {
		return 0
	}
	return d.base.ByteSize()
}

// Valid reports whether the optical layout and fallback textures/sampler are live.
func (d *OpticalMaterialDefaults) Valid() bool {
	return d != nil &&
		d.optLayout != nil && d.optLayout.Valid() &&
		d.base != nil &&
		d.base.WhiteSRGB().Valid() &&
		d.base.WhiteLinear().Valid() &&
		d.base.FlatNormal().Valid() &&
		d.base.Black().Valid() &&
		d.base.Sampler().Valid()
}

// Close releases the optical layout and fallback resources. Safe to call on nil or more than once.
func (d *OpticalMaterialDefaults) Close() error {
	if d == nil {
		return nil
	}
	var err error
	if d.optLayout != nil {
		err = errors.Join(err, d.optLayout.Close())
		d.optLayout = nil
	}
	if d.base != nil {
		err = errors.Join(err, d.base.Close())
		d.base = nil
	}
	if d.scope != nil {
		d.scope.Dispose()
		d.scope = nil
	}
	return err
}

// GPUOpticalMaterial is a scope-owned opt-in PBR material bound at [MaterialGroup] (group 1) supporting base metallic-roughness, clearcoat, transmission, KHR_materials_volume (Beer-Lambert absorption & screen-space IOR refraction), KHR_materials_specular, KHR_materials_iridescence (Belcour & Barla thin-film interference), and KHR_materials_dispersion.
type GPUOpticalMaterial struct {
	scope    *core.Scope
	uniforms *gpu.Buffer
	group    *gpu.BindGroup
	material Material
	scratch  [OpticalMaterialUniformSize]byte
	trackID  uint64
}

func opticalTextureHandles(m Material) (
	thickTex *GPUTexture, thickSamp *GPUSampler,
	specTex *GPUTexture, specSamp *GPUSampler,
	specColorTex *GPUTexture, specColorSamp *GPUSampler,
	iridTex *GPUTexture, iridSamp *GPUSampler,
	iridThickTex *GPUTexture, iridThickSamp *GPUSampler,
) {
	if v := m.Features.Volume; v != nil {
		thickTex, thickSamp = v.ThicknessTexture, v.ThicknessSampler
	}
	if s := m.Features.Specular; s != nil {
		specTex, specSamp = s.SpecularTexture, s.SpecularSampler
		specColorTex, specColorSamp = s.SpecularColorTexture, s.SpecularColorSampler
	}
	if ir := m.Features.Iridescence; ir != nil {
		iridTex, iridSamp = ir.IridescenceTexture, ir.IridescenceSampler
		iridThickTex, iridThickSamp = ir.IridescenceThicknessTexture, ir.IridescenceThicknessSampler
	}
	return
}

func sameOpticalMaterialBindings(a, b Material) bool {
	if !sameExtendedMaterialBindings(a, b) {
		return false
	}
	at1, as1, at2, as2, at3, as3, at4, as4, at5, as5 := opticalTextureHandles(a)
	bt1, bs1, bt2, bs2, bt3, bs3, bt4, bs4, bt5, bs5 := opticalTextureHandles(b)
	return at1 == bt1 && as1 == bs1 &&
		at2 == bt2 && as2 == bs2 &&
		at3 == bt3 && as3 == bs3 &&
		at4 == bt4 && as4 == bs4 &&
		at5 == bt5 && as5 == bs5
}

// NewGPUOpticalMaterial validates m and creates its 176-byte uniform buffer and optical [MaterialGroup] bind group on dev, owned by cx. Omitted textures and samplers fall back to defaults.
func NewGPUOpticalMaterial(cx *core.Scope, dev *gpu.Device, defaults *OpticalMaterialDefaults, m Material, opts MaterialUpload) (*GPUOpticalMaterial, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidMaterial)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if !defaults.Valid() {
		return nil, fmt.Errorf("%w: optical material defaults are not valid", ErrInvalidMaterial)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.material.optical"
	}

	var initBytes [OpticalMaterialUniformSize]byte
	u := m.OpticalUniforms()
	u.Encode(initBytes[:])

	pickTex := func(t, fallback *GPUTexture) *gpu.Texture {
		if t != nil {
			return t.Texture()
		}
		return fallback.Texture()
	}
	pickSamp := func(s *GPUSampler) *gpu.Sampler {
		if s != nil {
			return s.Sampler()
		}
		return defaults.Sampler().Sampler()
	}

	thickTex, thickSamp, specTex, specSamp, specColorTex, specColorSamp, iridTex, iridSamp, iridThickTex, iridThickSamp := opticalTextureHandles(m)

	child := ownedChildScope(cx)
	var buf *gpu.Buffer
	var bg *gpu.BindGroup
	var trackID uint64
	var err error
	runInScope(child, func() {
		buf, err = dev.CreateBuffer(child, gpu.BufferDesc{
			Label:    label + ".uniforms",
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     initBytes[:],
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		bg, err = dev.CreateBindGroupDesc(child, gpu.BindGroupDesc{
			Label:  label,
			Layout: defaults.Layout(),
			Entries: []gpu.BindGroupEntry{
				{Binding: MaterialUniformBinding, Buffer: buf, Size: OpticalMaterialUniformSize},
				{Binding: MaterialBaseColorTextureBinding, Texture: pickTex(m.BaseColorTexture, defaults.WhiteSRGB())},
				{Binding: MaterialBaseColorSamplerBinding, Sampler: pickSamp(m.BaseColorSampler)},
				{Binding: MaterialMetallicRoughnessTextureBinding, Texture: pickTex(m.MetallicRoughnessTexture, defaults.WhiteLinear())},
				{Binding: MaterialMetallicRoughnessSamplerBinding, Sampler: pickSamp(m.MetallicRoughnessSampler)},
				{Binding: MaterialNormalTextureBinding, Texture: pickTex(m.NormalTexture, defaults.FlatNormal())},
				{Binding: MaterialNormalSamplerBinding, Sampler: pickSamp(m.NormalSampler)},
				{Binding: MaterialOcclusionTextureBinding, Texture: pickTex(m.OcclusionTexture, defaults.WhiteLinear())},
				{Binding: MaterialOcclusionSamplerBinding, Sampler: pickSamp(m.OcclusionSampler)},
				{Binding: MaterialEmissiveTextureBinding, Texture: pickTex(m.EmissiveTexture, defaults.Black())},
				{Binding: MaterialEmissiveSamplerBinding, Sampler: pickSamp(m.EmissiveSampler)},
				{Binding: ExtendedMaterialClearcoatTextureBinding, Texture: pickTex(m.ClearcoatTexture, defaults.WhiteLinear())},
				{Binding: ExtendedMaterialClearcoatSamplerBinding, Sampler: pickSamp(m.ClearcoatSampler)},
				{Binding: ExtendedMaterialClearcoatRoughnessTextureBinding, Texture: pickTex(m.ClearcoatRoughnessTexture, defaults.WhiteLinear())},
				{Binding: ExtendedMaterialClearcoatRoughnessSamplerBinding, Sampler: pickSamp(m.ClearcoatRoughnessSampler)},
				{Binding: ExtendedMaterialClearcoatNormalTextureBinding, Texture: pickTex(m.ClearcoatNormalTexture, defaults.FlatNormal())},
				{Binding: ExtendedMaterialClearcoatNormalSamplerBinding, Sampler: pickSamp(m.ClearcoatNormalSampler)},
				{Binding: ExtendedMaterialTransmissionTextureBinding, Texture: pickTex(m.TransmissionTexture, defaults.WhiteLinear())},
				{Binding: ExtendedMaterialTransmissionSamplerBinding, Sampler: pickSamp(m.TransmissionSampler)},
				{Binding: OpticalMaterialThicknessTextureBinding, Texture: pickTex(thickTex, defaults.WhiteLinear())},
				{Binding: OpticalMaterialThicknessSamplerBinding, Sampler: pickSamp(thickSamp)},
				{Binding: OpticalMaterialSpecularTextureBinding, Texture: pickTex(specTex, defaults.WhiteLinear())},
				{Binding: OpticalMaterialSpecularSamplerBinding, Sampler: pickSamp(specSamp)},
				{Binding: OpticalMaterialSpecularColorTextureBinding, Texture: pickTex(specColorTex, defaults.WhiteSRGB())},
				{Binding: OpticalMaterialSpecularColorSamplerBinding, Sampler: pickSamp(specColorSamp)},
				{Binding: OpticalMaterialIridescenceTextureBinding, Texture: pickTex(iridTex, defaults.WhiteLinear())},
				{Binding: OpticalMaterialIridescenceSamplerBinding, Sampler: pickSamp(iridSamp)},
				{Binding: OpticalMaterialIridescenceThicknessTextureBinding, Texture: pickTex(iridThickTex, defaults.WhiteLinear())},
				{Binding: OpticalMaterialIridescenceThicknessSamplerBinding, Sampler: pickSamp(iridThickSamp)},
			},
		})
		if err != nil {
			_ = buf.Close()
			buf = nil
			return
		}
		trackID = trackGPUResource(child, GPUResource{
			Label: label + ".uniforms",
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: "material.optical",
		})
	})
	if err != nil {
		if child != nil {
			child.Dispose()
		}
		return nil, err
	}
	return &GPUOpticalMaterial{
		scope:    child,
		uniforms: buf,
		group:    bg,
		material: m,
		trackID:  trackID,
	}, nil
}

// Update validates m and writes its updated 176-byte uniform parameters into g's uniform buffer without rebuilding the bind group.
func (g *GPUOpticalMaterial) Update(dev *gpu.Device, m Material) error {
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !g.Valid() {
		return fmt.Errorf("%w: optical material is not valid", ErrInvalidMaterial)
	}
	if err := m.Validate(); err != nil {
		return err
	}
	if !sameOpticalMaterialBindings(g.material, m) {
		return fmt.Errorf("%w: Update cannot change texture or sampler bindings; create a new GPUOpticalMaterial", ErrInvalidMaterial)
	}
	u := m.OpticalUniforms()
	dev.WriteBuffer(g.uniforms, 0, u.Encode(g.scratch[:]))
	g.material = m
	return nil
}

// Bind sets g's bind group at [MaterialGroup] (group 1) on pass.
func (g *GPUOpticalMaterial) Bind(pass *gpu.RenderPass) {
	if !g.Valid() || pass == nil {
		return
	}
	pass.SetBindGroup(MaterialGroup, g.group)
}

// BindGroup returns the underlying [gpu.BindGroup], or nil for a nil receiver.
func (g *GPUOpticalMaterial) BindGroup() *gpu.BindGroup {
	if g == nil {
		return nil
	}
	return g.group
}

// UniformBuffer returns the underlying uniform [*gpu.Buffer], or nil for a nil receiver.
func (g *GPUOpticalMaterial) UniformBuffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.uniforms
}

// Material returns the latest [Material] parameters uploaded to g.
func (g *GPUOpticalMaterial) Material() Material {
	if g == nil {
		return Material{}
	}
	return g.material
}

// AlphaMode returns g's current [AlphaMode].
func (g *GPUOpticalMaterial) AlphaMode() AlphaMode {
	if g == nil {
		return AlphaOpaque
	}
	return g.material.AlphaMode
}

// DoubleSided reports whether g renders both front and back faces.
func (g *GPUOpticalMaterial) DoubleSided() bool {
	return g != nil && g.material.DoubleSided
}

// ByteSize returns the GPU buffer memory owned by g's uniform buffer.
func (g *GPUOpticalMaterial) ByteSize() uint64 {
	if g == nil || g.uniforms == nil {
		return 0
	}
	return g.uniforms.Size()
}

// Valid reports whether g's uniform buffer and bind group are live.
func (g *GPUOpticalMaterial) Valid() bool {
	return g != nil && g.uniforms != nil && g.uniforms.Valid() && g.group != nil && g.group.Valid()
}

// Close releases g's bind group, uniform buffer, and resource tracking entry. Safe to call on nil or more than once.
func (g *GPUOpticalMaterial) Close() error {
	if g == nil {
		return nil
	}
	untrackGPUResource(g.trackID)
	g.trackID = 0
	var err error
	if g.group != nil {
		err = errors.Join(err, g.group.Close())
		g.group = nil
	}
	if g.uniforms != nil {
		err = errors.Join(err, g.uniforms.Close())
		g.uniforms = nil
	}
	if g.scope != nil {
		g.scope.Dispose()
		g.scope = nil
	}
	return err
}

// OpticalMaterialPipelineOptions configures [NewOpticalMaterialPipeline].
type OpticalMaterialPipelineOptions struct {
	// Label names the pipeline in GPU capture tools.
	Label string
	// ColorFormat sets the color attachment format; [gpu.FormatUndefined] defaults to dev.SurfaceFormat().
	// Hardware sRGB formats (Format.IsSRGB()) automatically emit linear output so sRGB encoding happens once.
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing (and depth writes for opaque/alpha-mask modes) when non-zero.
	DepthFormat gpu.TextureFormat
	// AlphaMode selects blending and depth-write state.
	AlphaMode AlphaMode
	// DoubleSided disables backface culling ([gpu.CullNone]); when false, back faces are culled ([gpu.CullBack]).
	DoubleSided bool
	// LightLayout, when set, binds a [GPULightBuffer] at [ExtendedLightGroup] (group 2).
	LightLayout *gpu.BindGroupLayout
	// TransmissionLayout, when set, binds [TransmissionBackground] at [TransmissionBackgroundGroup] (group 3 when LightLayout is set) or [MaterialTransmissionBackgroundGroup] (group 2 when LightLayout is nil).
	TransmissionLayout *gpu.BindGroupLayout
	// LinearOutput skips tone mapping and sRGB encoding and writes unclamped linear HDR radiance.
	LinearOutput bool
	// SampleCount sets the MSAA sample count (resolved via [ClampSampleCount]).
	SampleCount int
	// ReversedZ selects [gpu.CompareGreater] depth comparison for reversed [1, 0] NDC depth buffers.
	ReversedZ bool
	// Retained keeps a CPU shadow copy of the pipeline across GPU device loss.
	Retained bool
	// ClipPlanesLayout, when set, binds a [GPUClipPlanes] layout at the next free bind group slot (group 2 or 3; cannot be combined with both LightLayout and TransmissionLayout due to the 4-group limit) and discards world-space clipped fragments. Zero overhead when nil.
	ClipPlanesLayout *gpu.BindGroupLayout
}

// NewOpticalMaterialPipeline lazily compiles the opt-in physical optical PBR shader variant matching opts and creates a render pipeline taking [MeshVertexLayout] at vertex slot 0, camLayout at [CameraGroup] (0), and matLayout ([OpticalMaterialDefaults.Layout]) at [MaterialGroup] (1), with optional [GPULightBuffer] and/or [TransmissionBackground].
func NewOpticalMaterialPipeline(cx *core.Scope, dev *gpu.Device, camLayout, matLayout *gpu.BindGroupLayout, opts OpticalMaterialPipelineOptions) (*gpu.Pipeline, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidMaterial)
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	if matLayout == nil || !matLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid optical material bind group layout"}
	}
	if !validAlphaMode(opts.AlphaMode) {
		return nil, fmt.Errorf("%w: invalid AlphaMode %d", ErrInvalidMaterial, opts.AlphaMode)
	}
	if opts.LightLayout != nil && !opts.LightLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid light bind group layout"}
	}
	if opts.TransmissionLayout != nil && !opts.TransmissionLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid transmission background bind group layout"}
	}

	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	srgbTarget := colorFmt.IsSRGB()

	layouts := []*gpu.BindGroupLayout{CameraGroup: camLayout, MaterialGroup: matLayout}
	if opts.LightLayout != nil {
		layouts = append(layouts, opts.LightLayout)
	}
	if opts.TransmissionLayout != nil {
		layouts = append(layouts, opts.TransmissionLayout)
	}

	src := opticalMaterialShaderWGSL(opts.LightLayout != nil, opts.TransmissionLayout != nil, opts.LinearOutput, srgbTarget)
	if opts.ClipPlanesLayout != nil {
		if !opts.ClipPlanesLayout.Valid() {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid clip planes bind group layout"}
		}
		if len(layouts) >= 4 {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: ClipPlanesLayout cannot be combined with both LightLayout and TransmissionLayout (4 bind group limit)"}
		}
		clipped, err := materialWithClipPlanes(src, uint32(len(layouts)))
		if err != nil {
			return nil, err
		}
		src = clipped
		layouts = append(layouts, opts.ClipPlanesLayout)
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, err
	}

	target := gpu.ColorTargetState{Format: colorFmt, WriteMask: gpu.ColorWriteAll}
	if opts.AlphaMode == AlphaBlend {
		target.Blend = gpu.BlendAlpha()
	}
	cull := gpu.CullBack
	if opts.DoubleSided {
		cull = gpu.CullNone
	}
	label := opts.Label
	if label == "" {
		label = "render3d.material.optical." + opts.AlphaMode.String()
		if opts.LightLayout != nil {
			label += ".lit"
		}
		if opts.TransmissionLayout != nil {
			label += ".transmission"
		}
		if opts.ClipPlanesLayout != nil {
			label += ".clip"
		}
		if opts.LinearOutput {
			label += ".linear"
		}
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       layouts,
		VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
		Targets:       []gpu.ColorTargetState{target},
		SampleCount:   ClampSampleCount(dev, opts.SampleCount),
		Retained:      opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		desc.DepthStencil = DepthStencilState(opts.DepthFormat, opts.AlphaMode != AlphaBlend, opts.ReversedZ)
	}

	var pipe *gpu.Pipeline
	runInScope(cx, func() {
		pipe, err = dev.CreatePipeline(cx, desc)
		if err != nil {
			return
		}
		trackRawGPUPipeline(cx, label, "material.optical")
	})
	if err != nil {
		return nil, err
	}
	return pipe, nil
}

// OpticalBRDFWGSL declares binding-independent, portable WGSL functions for KHR_materials_volume (Beer-Lambert absorption & screen-space IOR refraction offset), KHR_materials_specular (dielectric F0/F90 & energy-conserving diffuse), KHR_materials_iridescence (Belcour & Barla 2017 thin-film interference), and KHR_materials_dispersion (per-channel RGB IOR spread).
const OpticalBRDFWGSL = `struct MaterialOpticalUniform {
	volume_params: vec4<f32>,
	attenuation_specular: vec4<f32>,
	specular_iridescence: vec4<f32>,
	iridescence_params: vec4<f32>,
}

fn optical_pow5(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	let c2 = c * c;
	return c2 * c2 * c;
}

fn optical_dielectric_f0_ior(ior: f32) -> f32 {
	if (ior <= 0.0) {
		return 0.04;
	}
	let r = (ior - 1.0) / max(ior + 1.0, 1e-4);
	return r * r;
}

fn optical_beer_lambert(attenuation_color: vec3<f32>, inv_attenuation_distance: f32, thickness: f32) -> vec3<f32> {
	let exponent = min(thickness * inv_attenuation_distance, 1.0e6);
	if (!(exponent > 0.0)) {
		return vec3<f32>(1.0, 1.0, 1.0);
	}
	let c = clamp(attenuation_color, vec3<f32>(1e-5, 1e-5, 1e-5), vec3<f32>(1.0, 1.0, 1.0));
	let raw = pow(c, vec3<f32>(exponent, exponent, exponent));
	return select(vec3<f32>(0.0, 0.0, 0.0), raw, attenuation_color > vec3<f32>(0.0, 0.0, 0.0));
}

fn optical_dispersion_iors(ior: f32, dispersion: f32) -> vec3<f32> {
	let base_ior = max(select(1.5, ior, ior > 0.0), 1.0);
	let disp = max(dispersion, 0.0);
	let half_spread = (base_ior - 1.0) * 0.025 * disp;
	return vec3<f32>(max(base_ior - half_spread, 1.0), base_ior, base_ior + half_spread);
}

fn optical_refract(incident: vec3<f32>, n: vec3<f32>, eta: f32) -> vec3<f32> {
	let ndoti = dot(n, incident);
	let k = 1.0 - eta * eta * (1.0 - ndoti * ndoti);
	if (k < 0.0) {
		return incident;
	}
	return incident * eta - n * (eta * ndoti + sqrt(max(k, 0.0)));
}

fn optical_refraction_uv_offset(
	world_pos: vec3<f32>,
	n: vec3<f32>,
	v: vec3<f32>,
	ior: f32,
	thickness: f32,
	view_proj: mat4x4<f32>,
) -> vec2<f32> {
	if (!(thickness > 0.0) || !(ior > 1.0)) {
		return vec2<f32>(0.0, 0.0);
	}
	let refr = optical_refract(-v, n, 1.0 / ior);
	let exit_pos = world_pos + refr * thickness;
	let entry_clip = view_proj * vec4<f32>(world_pos, 1.0);
	let exit_clip = view_proj * vec4<f32>(exit_pos, 1.0);
	if (!(entry_clip.w > 1e-4) || !(exit_clip.w > 1e-4)) {
		return vec2<f32>(0.0, 0.0);
	}
	let entry_ndc = entry_clip.xy / entry_clip.w;
	let exit_ndc = exit_clip.xy / exit_clip.w;
	return vec2<f32>((exit_ndc.x - entry_ndc.x) * 0.5, -(exit_ndc.y - entry_ndc.y) * 0.5);
}

fn optical_dielectric_f0_f90(ior: f32, spec_factor: f32, spec_color: vec3<f32>) -> vec4<f32> {
	let f0_ior = optical_dielectric_f0_ior(ior);
	let sf = clamp(spec_factor, 0.0, 1.0);
	let sc = max(spec_color, vec3<f32>(0.0, 0.0, 0.0));
	let f0 = min(vec3<f32>(f0_ior, f0_ior, f0_ior) * sc, vec3<f32>(1.0, 1.0, 1.0)) * sf;
	return vec4<f32>(f0, sf);
}

fn optical_f0_to_ior(fresnel0: vec3<f32>) -> vec3<f32> {
	let sqrt_f0 = sqrt(clamp(fresnel0, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(0.9999, 0.9999, 0.9999)));
	return (vec3<f32>(1.0, 1.0, 1.0) + sqrt_f0) / max(vec3<f32>(1.0, 1.0, 1.0) - sqrt_f0, vec3<f32>(1e-4, 1e-4, 1e-4));
}

fn optical_ior_to_f0(transmitted_ior: vec3<f32>, incident_ior: f32) -> vec3<f32> {
	let n_inc = vec3<f32>(incident_ior, incident_ior, incident_ior);
	let r = (transmitted_ior - n_inc) / max(transmitted_ior + n_inc, vec3<f32>(1e-4, 1e-4, 1e-4));
	return r * r;
}

fn optical_ior_to_f0_scalar(transmitted_ior: f32, incident_ior: f32) -> f32 {
	let r = (transmitted_ior - incident_ior) / max(transmitted_ior + incident_ior, 1e-4);
	return r * r;
}

fn optical_eval_sensitivity(opd: f32, shift: vec3<f32>) -> vec3<f32> {
	if (!(abs(opd) < 1.0e5)) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let phase = 2.0 * 3.14159265359 * opd * 1.0e-9;
	let p2 = phase * phase;
	let val = vec3<f32>(5.4856e-13, 4.4201e-13, 5.2481e-13);
	let pos = vec3<f32>(1.6810e+06, 1.7953e+06, 2.2084e+06);
	let vari = vec3<f32>(4.3278e+09, 9.3046e+09, 6.6121e+09);

	var xyz = val * sqrt(vec3<f32>(2.0 * 3.14159265359) * vari) * cos(pos * phase + shift) * exp(-min(vec3<f32>(p2) * vari, vec3<f32>(80.0)));
	xyz.x = xyz.x + 9.7470e-14 * sqrt(2.0 * 3.14159265359 * 4.5282e+09) * cos(2.2399e+06 * phase + shift.x) * exp(-min(4.5282e+09 * p2, 80.0));
	xyz = xyz / 1.0685e-7;

	let r = 3.2404542 * xyz.x - 1.5371385 * xyz.y - 0.4985314 * xyz.z;
	let g = -0.9692660 * xyz.x + 1.8760108 * xyz.y + 0.0415560 * xyz.z;
	let b = 0.0556434 * xyz.x - 0.2040259 * xyz.y + 1.0572252 * xyz.z;
	return vec3<f32>(r, g, b);
}

fn optical_eval_iridescence(outside_ior: f32, eta2: f32, cos_theta1: f32, thin_film_thickness: f32, base_f0: vec3<f32>) -> vec3<f32> {
	if (!(thin_film_thickness > 0.0)) {
		return base_f0;
	}
	let irid_ior = mix(outside_ior, max(eta2, 1.0), smoothstep(0.0, 0.03, thin_film_thickness));
	let c1 = clamp(cos_theta1, 0.0, 1.0);
	let ratio = outside_ior / max(irid_ior, 1e-4);
	let sin_theta2_sq = ratio * ratio * max(1.0 - c1 * c1, 0.0);
	let cos_theta2_sq = 1.0 - sin_theta2_sq;
	if (cos_theta2_sq < 0.0) {
		return vec3<f32>(1.0, 1.0, 1.0);
	}
	let cos_theta2 = sqrt(max(cos_theta2_sq, 0.0));

	let r0 = optical_ior_to_f0_scalar(irid_ior, outside_ior);
	let r12 = r0 + (1.0 - r0) * optical_pow5(1.0 - c1);
	let t121 = 1.0 - r12;
	var phi12 = 0.0;
	if (irid_ior < outside_ior) {
		phi12 = 3.14159265359;
	}
	let phi21 = 3.14159265359 - phi12;

	let base_ior = optical_f0_to_ior(clamp(base_f0, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(0.9999, 0.9999, 0.9999)));
	let r1 = optical_ior_to_f0(base_ior, irid_ior);
	let r23 = r1 + (vec3<f32>(1.0, 1.0, 1.0) - r1) * optical_pow5(1.0 - cos_theta2);
	var phi23 = vec3<f32>(0.0, 0.0, 0.0);
	if (base_ior.x < irid_ior) {
		phi23.x = 3.14159265359;
	}
	if (base_ior.y < irid_ior) {
		phi23.y = 3.14159265359;
	}
	if (base_ior.z < irid_ior) {
		phi23.z = 3.14159265359;
	}

	let opd = 2.0 * irid_ior * thin_film_thickness * cos_theta2;
	let phi = vec3<f32>(phi21, phi21, phi21) + phi23;

	let r123 = clamp(r12 * r23, vec3<f32>(1e-5, 1e-5, 1e-5), vec3<f32>(0.9999, 0.9999, 0.9999));
	let r123_sqrt = sqrt(r123);
	let rs = (t121 * t121) * r23 / (vec3<f32>(1.0, 1.0, 1.0) - r123);

	var resp = vec3<f32>(r12, r12, r12) + rs;
	var cm = rs - vec3<f32>(t121, t121, t121);
	for (var m: i32 = 1; m <= 2; m = m + 1) {
		cm = cm * r123_sqrt;
		let fm = f32(m);
		let sm = 2.0 * optical_eval_sensitivity(fm * opd, fm * phi);
		resp = resp + cm * sm;
	}
	return max(resp, vec3<f32>(0.0, 0.0, 0.0));
}

// optical_specular_cut is the share of the specular and clear coat reflections to leave out of the light being shaded.
var<private> optical_specular_cut: f32;

fn optical_pbr_brdf(
	n: vec3<f32>,
	v: vec3<f32>,
	l: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	dielectric_f0_f90: vec4<f32>,
	transmission: f32,
	irid_factor: f32,
	irid_diel: vec3<f32>,
	irid_metal: vec3<f32>,
) -> vec3<f32> {
	let ndl = dot(n, l);
	let ndv_raw = dot(n, v);
	if (ndl <= 0.0 || ndv_raw <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndv = max(ndv_raw, 1e-4);
	let m = clamp(metallic, 0.0, 1.0);
	let r = clamp(roughness, 0.045, 1.0);
	let tr = clamp(transmission, 0.0, 1.0);
	let pi = 3.14159265359;
	let diel_f0 = dielectric_f0_f90.xyz;
	let diel_f90 = dielectric_f0_f90.w;

	let h_raw = v + l;
	let h_len2 = dot(h_raw, h_raw);
	if (h_len2 <= 1e-8) {
		let fd = mix(diel_f0, irid_diel, irid_factor);
		let max_fd = max(fd.x, max(fd.y, fd.z));
		return base_color * (max(1.0 - max_fd, 0.0) * (1.0 - m) * (1.0 - tr) / pi);
	}
	let h = h_raw / sqrt(h_len2);
	let ndh = max(dot(n, h), 0.0);
	let vdh = max(dot(v, h), 0.0);

	let alpha = r * r;
	let alpha2 = alpha * alpha;
	let denom = ndh * ndh * (alpha2 - 1.0) + 1.0;
	let d_term = alpha2 / max(pi * denom * denom, 1e-7);

	let ggx_v = ndl * sqrt(max(ndv * ndv * (1.0 - alpha2) + alpha2, 0.0));
	let ggx_l = ndv * sqrt(max(ndl * ndl * (1.0 - alpha2) + alpha2, 0.0));
	let vis = 0.5 / max(ggx_v + ggx_l, 1e-5);

	let p5 = optical_pow5(1.0 - vdh);
	var f_diel = diel_f0 + (vec3<f32>(diel_f90, diel_f90, diel_f90) - diel_f0) * p5;
	var f_metal = base_color + (vec3<f32>(1.0, 1.0, 1.0) - base_color) * p5;
	if (irid_factor > 0.0) {
		f_diel = mix(f_diel, irid_diel, irid_factor);
		f_metal = mix(f_metal, irid_metal, irid_factor);
	}
	let f_term = mix(f_diel, f_metal, m);
	let spec = f_term * (d_term * vis) * (1.0 - optical_specular_cut);
	let max_fd = max(f_diel.x, max(f_diel.y, f_diel.z));
	let diff = base_color * (max(1.0 - max_fd, 0.0) * (1.0 - m) * (1.0 - tr) / pi);
	return diff + spec;
}

fn optical_pbr_direct(
	n: vec3<f32>,
	v: vec3<f32>,
	l: vec3<f32>,
	light_color: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	dielectric_f0_f90: vec4<f32>,
	transmission: f32,
	irid_factor: f32,
	irid_diel: vec3<f32>,
	irid_metal: vec3<f32>,
) -> vec3<f32> {
	let ndl = max(dot(n, l), 0.0);
	if (ndl <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	return optical_pbr_brdf(n, v, l, base_color, metallic, roughness, dielectric_f0_f90, transmission, irid_factor, irid_diel, irid_metal) * (light_color * ndl);
}

fn optical_pbr_ambient(
	n: vec3<f32>,
	v: vec3<f32>,
	sky_color: vec3<f32>,
	ground_color: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	occlusion: f32,
	dielectric_f0_f90: vec4<f32>,
	transmission: f32,
	irid_factor: f32,
	irid_diel: vec3<f32>,
	irid_metal: vec3<f32>,
) -> vec3<f32> {
	let ndv = max(dot(n, v), 1e-4);
	let m = clamp(metallic, 0.0, 1.0);
	let r = clamp(roughness, 0.045, 1.0);
	let tr = clamp(transmission, 0.0, 1.0);
	let diel_f0 = dielectric_f0_f90.xyz;
	let diel_f90 = dielectric_f0_f90.w;
	let f_max_diel = max(vec3<f32>((1.0 - r) * diel_f90), diel_f0);
	let f_max_metal = max(vec3<f32>(1.0 - r), base_color);
	let p5 = optical_pow5(1.0 - ndv);
	var f_amb_diel = diel_f0 + (f_max_diel - diel_f0) * p5;
	var f_amb_metal = base_color + (f_max_metal - base_color) * p5;
	if (irid_factor > 0.0) {
		f_amb_diel = mix(f_amb_diel, irid_diel, irid_factor);
		f_amb_metal = mix(f_amb_metal, irid_metal, irid_factor);
	}
	let f_amb = mix(f_amb_diel, f_amb_metal, m);
	let max_fd = max(f_amb_diel.x, max(f_amb_diel.y, f_amb_diel.z));

	let sky_t = clamp(n.y * 0.5 + 0.5, 0.0, 1.0);
	let amb_env = mix(ground_color, sky_color, sky_t);
	let amb_diff = base_color * amb_env * (max(1.0 - max_fd, 0.0) * (1.0 - m) * (1.0 - tr));

	let refl = reflect(-v, n);
	let refl_t = clamp(refl.y * 0.5 + 0.5, 0.0, 1.0);
	let refl_env = mix(ground_color, sky_color, mix(refl_t, 0.5, r * r));
	let amb_spec = refl_env * f_amb * (1.0 - 0.5 * r);

	return (amb_diff + amb_spec) * occlusion;
}

fn optical_transmission_term(
	n: vec3<f32>,
	v: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	dielectric_f0_f90: vec4<f32>,
	transmission: f32,
	irid_factor: f32,
	irid_diel: vec3<f32>,
	vol_atten: vec3<f32>,
	bg_linear: vec3<f32>,
) -> vec3<f32> {
	if (transmission <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndv = max(dot(n, v), 1e-4);
	let diel_f0 = dielectric_f0_f90.xyz;
	let diel_f90 = dielectric_f0_f90.w;
	var f_view_diel = diel_f0 + (vec3<f32>(diel_f90, diel_f90, diel_f90) - diel_f0) * optical_pow5(1.0 - ndv);
	if (irid_factor > 0.0) {
		f_view_diel = mix(f_view_diel, irid_diel, irid_factor);
	}
	let max_fv = max(f_view_diel.x, max(f_view_diel.y, f_view_diel.z));
	return base_color * vol_atten * bg_linear * (max(1.0 - max_fv, 0.0) * (1.0 - metallic) * transmission);
}

fn optical_tonemap_linear(linear_rgb: vec3<f32>) -> vec3<f32> {
	let c = max(linear_rgb, vec3<f32>(0.0, 0.0, 0.0));
	return clamp(c / (c + vec3<f32>(1.0, 1.0, 1.0)), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
}

fn optical_tonemap_srgb(linear_rgb: vec3<f32>) -> vec3<f32> {
	let mapped = optical_tonemap_linear(linear_rgb);
	let safe_m = max(mapped, vec3<f32>(1e-5, 1e-5, 1e-5));
	let enc = pow(safe_m, vec3<f32>(1.0 / 2.2, 1.0 / 2.2, 1.0 / 2.2));
	return select(vec3<f32>(0.0, 0.0, 0.0), enc, mapped > vec3<f32>(0.0, 0.0, 0.0));
}
`

// OpticalMaterialBindingsWGSL declares [MaterialGroup] (group 1) bindings 0..28 for [GPUOpticalMaterial] together with [OpticalBRDFWGSL] and clearcoat/normal helpers.
const OpticalMaterialBindingsWGSL = OpticalBRDFWGSL + `struct OpticalMaterialUniforms {
	base_color_factor: vec4<f32>,
	emissive_factor: vec4<f32>,
	params: vec4<f32>,
	flags: vec4<f32>,
	visibility: vec4<u32>,
	ext_params: vec4<f32>,
	ext_flags: vec4<f32>,
	optical: MaterialOpticalUniform,
}

@group(1) @binding(0) var<uniform> material: OpticalMaterialUniforms;
@group(1) @binding(1) var base_color_tex: texture_2d<f32>;
@group(1) @binding(2) var base_color_samp: sampler;
@group(1) @binding(3) var metallic_roughness_tex: texture_2d<f32>;
@group(1) @binding(4) var metallic_roughness_samp: sampler;
@group(1) @binding(5) var normal_tex: texture_2d<f32>;
@group(1) @binding(6) var normal_samp: sampler;
@group(1) @binding(7) var occlusion_tex: texture_2d<f32>;
@group(1) @binding(8) var occlusion_samp: sampler;
@group(1) @binding(9) var emissive_tex: texture_2d<f32>;
@group(1) @binding(10) var emissive_samp: sampler;
@group(1) @binding(11) var clearcoat_tex: texture_2d<f32>;
@group(1) @binding(12) var clearcoat_samp: sampler;
@group(1) @binding(13) var clearcoat_roughness_tex: texture_2d<f32>;
@group(1) @binding(14) var clearcoat_roughness_samp: sampler;
@group(1) @binding(15) var clearcoat_normal_tex: texture_2d<f32>;
@group(1) @binding(16) var clearcoat_normal_samp: sampler;
@group(1) @binding(17) var transmission_tex: texture_2d<f32>;
@group(1) @binding(18) var transmission_samp: sampler;
@group(1) @binding(19) var thickness_tex: texture_2d<f32>;
@group(1) @binding(20) var thickness_samp: sampler;
@group(1) @binding(21) var specular_tex: texture_2d<f32>;
@group(1) @binding(22) var specular_samp: sampler;
@group(1) @binding(23) var specular_color_tex: texture_2d<f32>;
@group(1) @binding(24) var specular_color_samp: sampler;
@group(1) @binding(25) var iridescence_tex: texture_2d<f32>;
@group(1) @binding(26) var iridescence_samp: sampler;
@group(1) @binding(27) var iridescence_thickness_tex: texture_2d<f32>;
@group(1) @binding(28) var iridescence_thickness_samp: sampler;

fn mat_apply_depth_layer(clip: vec4<f32>, proj: mat4x4<f32>, layer: f32) -> vec4<f32> {
	if (layer == 0.0 || clip.w <= 0.0 || clip.z < 0.0 || clip.z > clip.w) {
		return clip;
	}
	let clamped = clamp(layer, -16.0, 16.0);
	var dir = -1.0;
	var dz_dd = abs(proj[2][2]);
	if (abs(proj[2][3]) > 0.5) {
		dz_dd = abs(proj[3][2]) / max(clip.w * clip.w, 1e-6);
		if (proj[3][2] > 0.0) {
			dir = 1.0;
		}
	} else if (proj[2][2] > 0.0) {
		dir = 1.0;
	}
	let min_step = select(5.0e-7, max(2.0e-6 * (clip.z / clip.w), 1.0e-9), dir > 0.0);
	let step = min(4.0e-6, max(0.01 * dz_dd, min_step));
	var out = clip;
	out.z = clamp(clip.z + dir * clamped * step * clip.w, 0.0, clip.w);
	return out;
}

fn opt_visibility_dither(frag_xy: vec2<f32>) -> f32 {
	let p = vec2<u32>(u32(max(floor(frag_xy.x), 0.0)), u32(max(floor(frag_xy.y), 0.0)));
	let x = p.x & 3u;
	let y = p.y & 3u;
	var row = vec4<f32>(0.0, 8.0, 2.0, 10.0);
	if (y == 1u) {
		row = vec4<f32>(12.0, 4.0, 14.0, 6.0);
	} else if (y == 2u) {
		row = vec4<f32>(3.0, 11.0, 1.0, 9.0);
	} else if (y == 3u) {
		row = vec4<f32>(15.0, 7.0, 13.0, 5.0);
	}
	var b: f32 = row.x;
	if (x == 1u) {
		b = row.y;
	} else if (x == 2u) {
		b = row.z;
	} else if (x == 3u) {
		b = row.w;
	}
	return (b + 0.5) / 16.0;
}

fn opt_alpha_hash(frag_xy: vec2<f32>) -> f32 {
	let p = floor(frag_xy);
	return fract(52.9829189 * fract(dot(p, vec2<f32>(0.06711056, 0.00583715))));
}

fn opt_safe_normalize(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
	let len2 = dot(v, v);
	if (len2 > 1e-12) {
		return v / sqrt(len2);
	}
	return fallback;
}

fn opt_perturb_normal(
	geom_n: vec3<f32>,
	dp1: vec3<f32>,
	dp2: vec3<f32>,
	duv1: vec2<f32>,
	duv2: vec2<f32>,
	normal_sample: vec3<f32>,
	normal_scale: f32,
) -> vec3<f32> {
	var up_ref = vec3<f32>(0.0, 1.0, 0.0);
	if (geom_n.y > 0.99) {
		up_ref = vec3<f32>(0.0, 0.0, -1.0);
	} else if (geom_n.y < -0.99) {
		up_ref = vec3<f32>(0.0, 0.0, 1.0);
	}
	var t_vec = opt_safe_normalize(cross(up_ref, geom_n), vec3<f32>(1.0, 0.0, 0.0));
	var b_vec = cross(geom_n, t_vec);

	let det = duv1.x * duv2.y - duv1.y * duv2.x;
	if (abs(det) > 1e-10) {
		let inv_det = 1.0 / det;
		let t_raw = (dp1 * duv2.y - dp2 * duv1.y) * inv_det;
		let b_dv = (dp2 * duv1.x - dp1 * duv2.x) * inv_det;
		let t_ortho = t_raw - geom_n * dot(geom_n, t_raw);
		let b_raw = -b_dv;
		let b_ortho = b_raw - geom_n * dot(geom_n, b_raw);
		if (dot(t_ortho, t_ortho) > 1e-10 && dot(b_ortho, b_ortho) > 1e-10) {
			t_vec = normalize(t_ortho);
			b_vec = normalize(b_ortho);
		}
	}

	let n_unpacked = normal_sample * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
	let n_ts = opt_safe_normalize(vec3<f32>(n_unpacked.x * normal_scale, n_unpacked.y * normal_scale, n_unpacked.z), vec3<f32>(0.0, 0.0, 1.0));
	return opt_safe_normalize(t_vec * n_ts.x + b_vec * n_ts.y + geom_n * n_ts.z, geom_n);
}

fn opt_clearcoat_direct(
	nc: vec3<f32>,
	v: vec3<f32>,
	l: vec3<f32>,
	light_color: vec3<f32>,
	cc_roughness: f32,
) -> vec3<f32> {
	let ndl = max(dot(nc, l), 0.0);
	if (ndl <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndv = max(dot(nc, v), 1e-4);
	let h_raw = v + l;
	let h_len2 = dot(h_raw, h_raw);
	if (h_len2 <= 1e-8) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let h = h_raw / sqrt(h_len2);
	let ndh = max(dot(nc, h), 0.0);
	let vdh = max(dot(v, h), 0.0);

	let alpha = cc_roughness * cc_roughness;
	let alpha2 = alpha * alpha;
	let pi = 3.14159265359;
	let denom = ndh * ndh * (alpha2 - 1.0) + 1.0;
	let d_term = alpha2 / max(pi * denom * denom, 1e-7);

	let ggx_v = ndl * sqrt(max(ndv * ndv * (1.0 - alpha2) + alpha2, 0.0));
	let ggx_l = ndv * sqrt(max(ndl * ndl * (1.0 - alpha2) + alpha2, 0.0));
	let vis = 0.5 / max(ggx_v + ggx_l, 1e-5);

	let f_term = 0.04 + (1.0 - 0.04) * optical_pow5(1.0 - vdh);
	return light_color * (f_term * d_term * vis * ndl) * (1.0 - optical_specular_cut);
}

fn opt_clearcoat_ambient(
	nc: vec3<f32>,
	v: vec3<f32>,
	sky_color: vec3<f32>,
	ground_color: vec3<f32>,
	cc_roughness: f32,
	occlusion: f32,
) -> vec3<f32> {
	let ndv = max(dot(nc, v), 1e-4);
	let f0 = 0.04;
	let f_max = max(1.0 - cc_roughness, f0);
	let f_amb = f0 + (f_max - f0) * optical_pow5(1.0 - ndv);

	let refl = reflect(-v, nc);
	let refl_t = clamp(refl.y * 0.5 + 0.5, 0.0, 1.0);
	let refl_env = mix(ground_color, sky_color, mix(refl_t, 0.5, cc_roughness * cc_roughness));
	return refl_env * (f_amb * (1.0 - 0.5 * cc_roughness) * occlusion);
}
`

const optFragmentPreludeWGSL = `
@fragment
fn fs_main(in: MaterialVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	// Sample all material and optical maps and derivatives in uniform control flow before any discard.
	let base_sample = textureSample(base_color_tex, base_color_samp, in.uv);
	let mr_sample = textureSample(metallic_roughness_tex, metallic_roughness_samp, in.uv);
	let norm_sample = textureSample(normal_tex, normal_samp, in.uv);
	let occ_sample = textureSample(occlusion_tex, occlusion_samp, in.uv);
	let emis_sample = textureSample(emissive_tex, emissive_samp, in.uv);
	let cc_sample = textureSample(clearcoat_tex, clearcoat_samp, in.uv);
	let cc_rough_sample = textureSample(clearcoat_roughness_tex, clearcoat_roughness_samp, in.uv);
	let cc_norm_sample = textureSample(clearcoat_normal_tex, clearcoat_normal_samp, in.uv);
	let tr_sample = textureSample(transmission_tex, transmission_samp, in.uv);
	let thick_sample = textureSample(thickness_tex, thickness_samp, in.uv);
	let spec_sample = textureSample(specular_tex, specular_samp, in.uv);
	let spec_color_sample = textureSample(specular_color_tex, specular_color_samp, in.uv);
	let irid_sample = textureSample(iridescence_tex, iridescence_samp, in.uv);
	let irid_thick_sample = textureSample(iridescence_thickness_tex, iridescence_thickness_samp, in.uv);
	let dp1 = dpdx(in.world_pos);
	let dp2 = dpdy(in.world_pos);
	let duv1 = dpdx(in.uv);
	let duv2 = dpdy(in.uv);

	let base_color = material.base_color_factor * base_sample;
	if (material.flags.x > 0.5 && material.flags.x < 1.5 && base_color.a < material.params.w) {
		discard;
	}
	if ((material.visibility.z & 1u) != 0u && base_color.a <= opt_alpha_hash(in.clip_pos.xy)) {
		discard;
	}
	let vis_dissolve = material.visibility.y & 65535u;
	if (vis_dissolve > 0u) {
		let vis_thresh = opt_visibility_dither(in.clip_pos.xy);
		if ((material.visibility.y & 0x80000000u) != 0u) {
			if (vis_thresh < 1.0 - f32(65535u - vis_dissolve) / 65535.0) {
				discard;
			}
		} else if (1.0 - f32(vis_dissolve) / 65535.0 <= vis_thresh) {
			discard;
		}
	}

	var geom_n = opt_safe_normalize(in.world_normal, vec3<f32>(0.0, 0.0, 1.0));
	if (material.flags.y > 0.5 && !front_facing) {
		geom_n = -geom_n;
	}

	var n = geom_n;
	if (material.flags.z > 0.5) {
		n = opt_perturb_normal(geom_n, dp1, dp2, duv1, duv2, norm_sample.xyz, material.emissive_factor.w);
	}

	var nc = geom_n;
	if (material.ext_flags.y > 0.5) {
		nc = opt_perturb_normal(geom_n, dp1, dp2, duv1, duv2, cc_norm_sample.xyz, material.ext_params.z);
	}

	let metallic = clamp(material.params.x * mr_sample.b, 0.0, 1.0);
	let roughness = clamp(material.params.y * mr_sample.g, 0.045, 1.0);
	let occlusion = mix(1.0, occ_sample.r, material.params.z);
	let clearcoat = clamp(material.ext_params.x * cc_sample.r, 0.0, 1.0);
	let cc_roughness = clamp(material.ext_params.y * cc_rough_sample.g, 0.045, 1.0);
	let transmission = clamp(material.ext_params.w * tr_sample.r, 0.0, 1.0);

	let thickness = max(material.optical.volume_params.x * thick_sample.g, 0.0);
	let inv_atten_dist = max(material.optical.volume_params.y, 0.0);
	let ior = max(material.optical.volume_params.z, 1.0);
	let dispersion = max(material.optical.volume_params.w, 0.0);
	let atten_color = material.optical.attenuation_specular.xyz;
	let spec_factor = clamp(material.optical.attenuation_specular.w * spec_sample.a, 0.0, 1.0);
	let spec_color = max(material.optical.specular_iridescence.xyz * spec_color_sample.rgb, vec3<f32>(0.0, 0.0, 0.0));
	let irid_factor_raw = clamp(material.optical.specular_iridescence.w * irid_sample.r, 0.0, 1.0);
	let irid_ior = max(material.optical.iridescence_params.x, 1.0);
	let irid_thickness = mix(material.optical.iridescence_params.y, material.optical.iridescence_params.z, clamp(irid_thick_sample.g, 0.0, 1.0));
	let irid_factor = select(0.0, irid_factor_raw, irid_factor_raw > 0.0 && irid_thickness > 0.0);

	var emissive = material.emissive_factor.rgb;
	if (material.flags.w > 0.5) {
		emissive = emissive * emis_sample.rgb;
	}

	let v = opt_safe_normalize(camera.eye.xyz - in.world_pos * camera.eye.w, vec3<f32>(0.0, 0.0, 1.0));
	let ndv_irid = max(dot(n, v), 1e-4);
	let dielectric_f0_f90 = optical_dielectric_f0_f90(ior, spec_factor, spec_color);
	let outside_ior = 1.0 + 0.5 * clearcoat;
	var irid_diel = dielectric_f0_f90.xyz;
	var irid_metal = base_color.rgb;
	if (irid_factor > 0.0) {
		irid_diel = optical_eval_iridescence(outside_ior, irid_ior, ndv_irid, irid_thickness, dielectric_f0_f90.xyz);
		irid_metal = optical_eval_iridescence(outside_ior, irid_ior, ndv_irid, irid_thickness, base_color.rgb);
	}
`

const optNoBGWGSL = `	let transmitted = vec3<f32>(0.0, 0.0, 0.0);
`

const optWithBGWGSL = `	let bg_dims_u = textureDimensions(transmission_bg_tex);
	let bg_dims = vec2<f32>(max(f32(bg_dims_u.x), 1.0), max(f32(bg_dims_u.y), 1.0));
	let uv_min = transmission_bg.uv_scale_min.zw;
	let uv_max = transmission_bg.uv_max_flags.xy;
	let uv_span = max(uv_max - uv_min, vec2<f32>(0.0, 0.0));
	let base_uv = clamp((in.clip_pos.xy / bg_dims) * transmission_bg.uv_scale_min.xy, uv_min, uv_max);
	var bg_linear = vec3<f32>(0.0, 0.0, 0.0);
	if (transmission > 0.0) {
		if (thickness > 0.0 && ior > 1.0) {
			if (dispersion > 0.0) {
				let iors = optical_dispersion_iors(ior, dispersion);
				let off_r = optical_refraction_uv_offset(in.world_pos, n, v, iors.x, thickness, camera.view_proj) * uv_span;
				let off_g = optical_refraction_uv_offset(in.world_pos, n, v, iors.y, thickness, camera.view_proj) * uv_span;
				let off_b = optical_refraction_uv_offset(in.world_pos, n, v, iors.z, thickness, camera.view_proj) * uv_span;
				let bg_r = ext_sample_transmission_bg_uv(base_uv + off_r, roughness).r;
				let bg_g = ext_sample_transmission_bg_uv(base_uv + off_g, roughness).g;
				let bg_b = ext_sample_transmission_bg_uv(base_uv + off_b, roughness).b;
				bg_linear = vec3<f32>(bg_r, bg_g, bg_b);
			} else {
				let off = optical_refraction_uv_offset(in.world_pos, n, v, ior, thickness, camera.view_proj) * uv_span;
				bg_linear = ext_sample_transmission_bg_uv(base_uv + off, roughness);
			}
		} else {
			bg_linear = ext_sample_transmission_bg_uv(base_uv, roughness);
		}
	}
	let vol_atten = optical_beer_lambert(atten_color, inv_atten_dist, thickness);
	let transmitted = optical_transmission_term(n, v, base_color.rgb, metallic, dielectric_f0_f90, transmission, irid_factor, irid_diel, vol_atten, bg_linear);
`

const optDefaultLightingBodyWGSL = `
	let l = normalize(vec3<f32>(0.45, 0.72, 0.53));
	let light_color = vec3<f32>(2.6, 2.5, 2.35);
	let sky_color = vec3<f32>(0.34, 0.42, 0.54);
	let ground_color = vec3<f32>(0.14, 0.12, 0.10);

	let direct = optical_pbr_direct(n, v, l, light_color, base_color.rgb, metallic, roughness, dielectric_f0_f90, transmission, irid_factor, irid_diel, irid_metal);
	let ambient = optical_pbr_ambient(n, v, sky_color, ground_color, base_color.rgb, metallic, roughness, occlusion, dielectric_f0_f90, transmission, irid_factor, irid_diel, irid_metal);
	var linear_rgb = direct + ambient + emissive + transmitted;
	if (clearcoat > 0.0) {
		let ncdv = max(dot(nc, v), 1e-4);
		let f_cc_view = 0.04 + (1.0 - 0.04) * optical_pow5(1.0 - ncdv);
		let cc_direct = opt_clearcoat_direct(nc, v, l, light_color, cc_roughness);
		let cc_amb = opt_clearcoat_ambient(nc, v, sky_color, ground_color, cc_roughness, occlusion);
		linear_rgb = linear_rgb * (1.0 - clearcoat * f_cc_view) + (cc_direct + cc_amb) * clearcoat;
	}
`

const optRigLightingBodyWGSL = `
	var base_lit = lights.ambient.xyz * base_color.rgb * (1.0 - transmission) * occlusion + transmitted;
	var cc_lit = vec3<f32>(0.0, 0.0, 0.0);

	let draw_layer = material.visibility.x;
	let dir_count = lights.counts.x;
	for (var di: u32 = 0u; di < 4u; di = di + 1u) {
		if (di >= dir_count) {
			break;
		}
		if (!light_mask_matches(light_mask_u32(lights.dir_masks, di), draw_layer)) {
			continue;
		}
		let dl = lights.directional[di];
		optical_specular_cut = light_specular_cut_at(di);
		let l = dl.to_light.xyz;
		base_lit = base_lit + optical_pbr_direct(n, v, l, dl.color.xyz, base_color.rgb, metallic, roughness, dielectric_f0_f90, transmission, irid_factor, irid_diel, irid_metal);
		if (clearcoat > 0.0) {
			cc_lit = cc_lit + opt_clearcoat_direct(nc, v, l, dl.color.xyz, cc_roughness);
		}
	}
	let pt_count = lights.counts.y;
	for (var pi_idx: u32 = 0u; pi_idx < 16u; pi_idx = pi_idx + 1u) {
		if (pi_idx >= pt_count) {
			break;
		}
		let pt_mask = light_mask_u32(lights.point_masks[pi_idx / 4u], pi_idx % 4u);
		if (!light_mask_matches(pt_mask, draw_layer)) {
			continue;
		}
		let pl = lights.point[pi_idx];
		optical_specular_cut = light_specular_cut_at(4u + pi_idx);
		let to_light = pl.position_range.xyz - in.world_pos;
		let dist_sq = dot(to_light, to_light);
		let atten = point_light_attenuation(dist_sq, pl.position_range.w);
		if (atten > 0.0 && dist_sq > 1e-12) {
			let l = to_light / sqrt(dist_sq);
			var rad = pl.color.xyz * atten;
			if (lights.point_cookie_uv[pi_idx].z > 0.0) {
				rad = pl.color.xyz * sample_point_cookie(-l, lights.point_cookie_inv_rot[pi_idx], lights.point_cookie_uv[pi_idx]) * atten;
			}
			base_lit = base_lit + optical_pbr_direct(n, v, l, rad, base_color.rgb, metallic, roughness, dielectric_f0_f90, transmission, irid_factor, irid_diel, irid_metal);
			if (clearcoat > 0.0) {
				cc_lit = cc_lit + opt_clearcoat_direct(nc, v, l, rad, cc_roughness);
			}
		}
	}
	let spot_count = lights.counts.z;
	for (var si: u32 = 0u; si < 8u; si = si + 1u) {
		if (si >= spot_count) {
			break;
		}
		let spot_mask = light_mask_u32(lights.spot_masks[si / 4u], si % 4u);
		if (!light_mask_matches(spot_mask, draw_layer)) {
			continue;
		}
		let sl = lights.spot[si];
		optical_specular_cut = light_specular_cut_at(20u + si);
		let to_light = sl.position_range.xyz - in.world_pos;
		let dist_sq = dot(to_light, to_light);
		if (dist_sq > 1e-12) {
			let l = to_light / sqrt(dist_sq);
			let atten = point_light_attenuation(dist_sq, sl.position_range.w) * spot_cone_attenuation(sl.direction_scale.xyz, l, sl.direction_scale.w, sl.color_offset.w);
			if (atten > 0.0) {
				let cookie = sample_spot_cookie(in.world_pos, lights.spot_cookie_vp[si], lights.spot_cookie_uv[si]);
				let rad = sl.color_offset.xyz * cookie * atten;
				base_lit = base_lit + optical_pbr_direct(n, v, l, rad, base_color.rgb, metallic, roughness, dielectric_f0_f90, transmission, irid_factor, irid_diel, irid_metal);
				if (clearcoat > 0.0) {
					cc_lit = cc_lit + opt_clearcoat_direct(nc, v, l, rad, cc_roughness);
				}
			}
		}
	}

	var linear_rgb = base_lit;
	if (clearcoat > 0.0) {
		let ncdv = max(dot(nc, v), 1e-4);
		let f_cc_view = 0.04 + (1.0 - 0.04) * optical_pow5(1.0 - ncdv);
		let cc_amb = lights.ambient.xyz * (f_cc_view * occlusion);
		linear_rgb = base_lit * (1.0 - clearcoat * f_cc_view) + (cc_lit + cc_amb) * clearcoat;
	}
	linear_rgb = linear_rgb + emissive;
`

var opticalShaderCache sync.Map // map[uint8]string

func opticalMaterialShaderWGSL(lit, transmission, linearOutput, srgbTarget bool) string {
	var key uint8
	if lit {
		key |= 1
	}
	if transmission {
		key |= 2
	}
	if linearOutput {
		key |= 4
	}
	if srgbTarget {
		key |= 8
	}
	if v, ok := opticalShaderCache.Load(key); ok {
		return v.(string)
	}
	var b strings.Builder
	b.WriteString(CameraWGSL)
	b.WriteString(OpticalMaterialBindingsWGSL)
	if lit {
		b.WriteString(LightWGSLForGroup(ExtendedLightGroup))
	}
	if transmission {
		if lit {
			b.WriteString(TransmissionBackgroundWGSL)
		} else {
			b.WriteString(TransmissionBackgroundWGSLForGroup(MaterialTransmissionBackgroundGroup))
		}
	}
	b.WriteString(materialVertexStageWGSL)
	b.WriteString(optFragmentPreludeWGSL)
	if transmission {
		b.WriteString(optWithBGWGSL)
	} else {
		b.WriteString(optNoBGWGSL)
	}
	if lit {
		b.WriteString(optRigLightingBodyWGSL)
	} else {
		b.WriteString(optDefaultLightingBodyWGSL)
	}
	switch {
	case linearOutput:
		b.WriteString("\tlet srgb_rgb = linear_rgb;\n")
	case lit && srgbTarget:
		b.WriteString("\tlet srgb_rgb = max(linear_rgb, vec3<f32>(0.0, 0.0, 0.0));\n")
	case lit:
		b.WriteString("\tlet srgb_rgb = linear_to_srgb(linear_rgb);\n")
	case srgbTarget:
		b.WriteString("\tlet srgb_rgb = optical_tonemap_linear(linear_rgb);\n")
	default:
		b.WriteString("\tlet srgb_rgb = optical_tonemap_srgb(linear_rgb);\n")
	}
	b.WriteString(materialStagesTailWGSL)
	src := b.String()
	actual, _ := opticalShaderCache.LoadOrStore(key, src)
	return actual.(string)
}

// OpticalMaterialShaderWGSL returns the assembled opt-in optical PBR WGSL shader source for the given lighting, transmission, linear HDR output, and hardware sRGB target flags.
func OpticalMaterialShaderWGSL(lit, transmission, linearOutput, srgbTarget bool) string {
	return opticalMaterialShaderWGSL(lit, transmission, linearOutput, srgbTarget)
}
