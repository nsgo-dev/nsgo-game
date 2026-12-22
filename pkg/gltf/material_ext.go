package gltf

import (
	"encoding/json"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	extMaterialsClearcoat           = "KHR_materials_clearcoat"
	extMaterialsTransmission        = "KHR_materials_transmission"
	extMaterialsSheen               = "KHR_materials_sheen"
	extMaterialsDiffuseTransmission = "KHR_materials_diffuse_transmission"
	extMaterialsVolume              = "KHR_materials_volume"
	extMaterialsSpecular            = "KHR_materials_specular"
	extMaterialsAnisotropy          = "KHR_materials_anisotropy"
	extMaterialsIridescence         = "KHR_materials_iridescence"
	extMaterialsDispersion          = "KHR_materials_dispersion"
	extMaterialsDisplacement        = "KHR_materials_displacement"
)

// Sheen represents the Khronos KHR_materials_sheen material extension, a sheen layer over the base material for cloth-like surfaces.
type Sheen struct {
	// ColorFactor is sheenColorFactor, linear RGB each in [0, 1] (default 0, no sheen). Multiplied by ColorTexture's RGB when present.
	ColorFactor math3d.Vec3
	// ColorTexture is sheenColorTexture (optional, sRGB; RGB modulates ColorFactor).
	ColorTexture *TextureRef
	// RoughnessFactor is sheenRoughnessFactor in [0, 1] (default 0). Multiplied by RoughnessTexture's alpha channel when present.
	RoughnessFactor float32
	// RoughnessTexture is sheenRoughnessTexture (optional, linear; alpha modulates RoughnessFactor).
	RoughnessTexture *TextureRef
}

// DiffuseTransmission represents the Khronos KHR_materials_diffuse_transmission material extension: the fraction of diffuse light that passes through the surface and its tint.
type DiffuseTransmission struct {
	// Factor is diffuseTransmissionFactor in [0, 1] (default 0). Multiplied by Texture's alpha channel when present.
	Factor float32
	// Texture is diffuseTransmissionTexture (optional, linear; alpha modulates Factor).
	Texture *TextureRef
	// ColorFactor is diffuseTransmissionColorFactor, linear RGB each in [0, 1] (default 1, 1, 1). Multiplied by ColorTexture's RGB when present.
	ColorFactor math3d.Vec3
	// ColorTexture is diffuseTransmissionColorTexture (optional, sRGB; RGB modulates ColorFactor).
	ColorTexture *TextureRef
}

// Volume represents the Khronos KHR_materials_volume material extension: the thickness of the volume under the surface and how light attenuates through it.
type Volume struct {
	// ThicknessFactor is thicknessFactor in mesh units, 0 or more (default 0, a thin surface). Multiplied by ThicknessTexture's green channel when present.
	ThicknessFactor float32
	// ThicknessTexture is thicknessTexture (optional, linear; green modulates ThicknessFactor).
	ThicknessTexture *TextureRef
	// AttenuationDistance is attenuationDistance in world units, above 0; +Inf (the default) means light does not attenuate.
	AttenuationDistance float32
	// AttenuationColor is attenuationColor, linear RGB each in [0, 1] (default 1, 1, 1): the color white light turns after travelling AttenuationDistance.
	AttenuationColor math3d.Vec3
}

// Specular represents the Khronos KHR_materials_specular material extension: the strength and color of the specular reflection of the dielectric part of the material.
type Specular struct {
	// Factor is specularFactor in [0, 1] (default 1). Multiplied by Texture's alpha channel when present.
	Factor float32
	// Texture is specularTexture (optional, linear; alpha modulates Factor).
	Texture *TextureRef
	// ColorFactor is specularColorFactor, linear RGB each 0 or more (default 1, 1, 1). Multiplied by ColorTexture's RGB when present.
	ColorFactor math3d.Vec3
	// ColorTexture is specularColorTexture (optional, sRGB; RGB modulates ColorFactor).
	ColorTexture *TextureRef
}

// Anisotropy represents the Khronos KHR_materials_anisotropy material extension: specular highlights stretched along a direction in the surface's tangent plane, as on brushed metal.
type Anisotropy struct {
	// Strength is anisotropyStrength in [0, 1] (default 0, isotropic). Multiplied by Texture's blue channel when present.
	Strength float32
	// Rotation is anisotropyRotation in radians (default 0), rotating the direction counter-clockwise from the tangent towards the bitangent.
	Rotation float32
	// Texture is anisotropyTexture (optional, linear): red and green hold the direction in tangent space, mapped from [0, 1] to [-1, 1], and blue modulates Strength.
	Texture *TextureRef
}

// Iridescence represents the Khronos KHR_materials_iridescence material extension: a thin film over the base material whose interference shifts the reflected hue with the viewing angle, as on soap bubbles.
type Iridescence struct {
	// Factor is iridescenceFactor in [0, 1] (default 0, no film). Multiplied by Texture's red channel when present.
	Factor float32
	// Texture is iridescenceTexture (optional, linear; red modulates Factor).
	Texture *TextureRef
	// IOR is iridescenceIor, the film's index of refraction, 1 or more (default 1.3).
	IOR float32
	// ThicknessMinimum and ThicknessMaximum are iridescenceThicknessMinimum and iridescenceThicknessMaximum in nanometers, each 0 or more (defaults 100 and 400). ThicknessTexture's green channel picks the thickness between them; without it the film is ThicknessMaximum thick.
	ThicknessMinimum, ThicknessMaximum float32
	// ThicknessTexture is iridescenceThicknessTexture (optional, linear; green interpolates from ThicknessMinimum to ThicknessMaximum).
	ThicknessTexture *TextureRef
}

// Dispersion represents the Khronos KHR_materials_dispersion material extension: how much a refracting volume splits light into its colors.
type Dispersion struct {
	// Dispersion is dispersion, 20 divided by the Abbe number, 0 or more (default 0, no dispersion).
	Dispersion float32
}

// Displacement represents the draft KHR_materials_displacement material extension: a height map that moves the surface along its normal by the map's red channel times Factor plus Offset.
type Displacement struct {
	// Factor is displacementGeometryFactor in mesh units (default 1).
	Factor float32
	// Offset is displacementGeometryOffset in mesh units (default 0).
	Offset float32
	// Texture is displacementGeometryTexture (optional, linear; red is the height).
	Texture *TextureRef
}

// Clearcoat represents the Khronos KHR_materials_clearcoat material extension,
// describing a dielectric coating layer (IOR 1.5, F0 = 0.04) on top of the
// base PBR metallic-roughness material.
type Clearcoat struct {
	// Factor is clearcoatFactor in [0, 1] (default 0). Multiplied by Texture's R channel when present.
	Factor float32
	// Texture is clearcoatTexture (optional, linear; R channel modulates Factor).
	Texture *TextureRef
	// RoughnessFactor is clearcoatRoughnessFactor in [0, 1] (default 0). Multiplied by RoughnessTexture's G channel when present.
	RoughnessFactor float32
	// RoughnessTexture is clearcoatRoughnessTexture (optional, linear; G channel modulates RoughnessFactor).
	RoughnessTexture *TextureRef
	// NormalTexture is clearcoatNormalTexture (optional, tangent-space normal map; Scale defaults to 1).
	NormalTexture *TextureRef
}

// Transmission represents the Khronos KHR_materials_transmission material
// extension, describing optical transmission through thin dielectric surfaces.
type Transmission struct {
	// Factor is transmissionFactor in [0, 1] (default 0). Multiplied by Texture's R channel when present.
	Factor float32
	// Texture is transmissionTexture (optional, linear; R channel modulates Factor).
	Texture *TextureRef
}

// IOR returns the KHR_materials_ior dielectric index of refraction for m, defaulting to 1.5 when the extension or its ior property is omitted. A non-object payload or an ior that is not a finite number >= 1.0 (or 0 per spec) returns an error.
func (m Material) IOR() (float32, error) {
	raw, ok := m.Extensions["KHR_materials_ior"]
	if !ok || len(raw) == 0 {
		return 1.5, nil
	}
	if !isJSONObject(raw) {
		return 0, fmt.Errorf("gltf: KHR_materials_ior must be a JSON object")
	}
	var ext struct {
		IOR json.RawMessage `json:"ior"`
	}
	if err := json.Unmarshal(raw, &ext); err != nil {
		return 0, fmt.Errorf("gltf: KHR_materials_ior: %w", err)
	}
	if len(ext.IOR) == 0 {
		return 1.5, nil
	}
	v, err := parseExtScalar("KHR_materials_ior", "ior", ext.IOR)
	if err != nil {
		return 0, fmt.Errorf("gltf: %w", err)
	}
	if v != 0 && v < 1 {
		return 0, fmt.Errorf("gltf: KHR_materials_ior ior %v must be 0 or >= 1", v)
	}
	return v, nil
}

type rawClearcoatExt struct {
	ClearcoatFactor           json.RawMessage `json:"clearcoatFactor"`
	ClearcoatTexture          json.RawMessage `json:"clearcoatTexture"`
	ClearcoatRoughnessFactor  json.RawMessage `json:"clearcoatRoughnessFactor"`
	ClearcoatRoughnessTexture json.RawMessage `json:"clearcoatRoughnessTexture"`
	ClearcoatNormalTexture    json.RawMessage `json:"clearcoatNormalTexture"`
}

type rawSheenExt struct {
	SheenColorFactor      json.RawMessage `json:"sheenColorFactor"`
	SheenColorTexture     json.RawMessage `json:"sheenColorTexture"`
	SheenRoughnessFactor  json.RawMessage `json:"sheenRoughnessFactor"`
	SheenRoughnessTexture json.RawMessage `json:"sheenRoughnessTexture"`
}

type rawDiffuseTransmissionExt struct {
	DiffuseTransmissionFactor       json.RawMessage `json:"diffuseTransmissionFactor"`
	DiffuseTransmissionTexture      json.RawMessage `json:"diffuseTransmissionTexture"`
	DiffuseTransmissionColorFactor  json.RawMessage `json:"diffuseTransmissionColorFactor"`
	DiffuseTransmissionColorTexture json.RawMessage `json:"diffuseTransmissionColorTexture"`
}

type rawVolumeExt struct {
	ThicknessFactor     json.RawMessage `json:"thicknessFactor"`
	ThicknessTexture    json.RawMessage `json:"thicknessTexture"`
	AttenuationDistance json.RawMessage `json:"attenuationDistance"`
	AttenuationColor    json.RawMessage `json:"attenuationColor"`
}

type rawSpecularExt struct {
	SpecularFactor       json.RawMessage `json:"specularFactor"`
	SpecularTexture      json.RawMessage `json:"specularTexture"`
	SpecularColorFactor  json.RawMessage `json:"specularColorFactor"`
	SpecularColorTexture json.RawMessage `json:"specularColorTexture"`
}

type rawAnisotropyExt struct {
	AnisotropyStrength json.RawMessage `json:"anisotropyStrength"`
	AnisotropyRotation json.RawMessage `json:"anisotropyRotation"`
	AnisotropyTexture  json.RawMessage `json:"anisotropyTexture"`
}

type rawIridescenceExt struct {
	IridescenceFactor           json.RawMessage `json:"iridescenceFactor"`
	IridescenceTexture          json.RawMessage `json:"iridescenceTexture"`
	IridescenceIOR              json.RawMessage `json:"iridescenceIor"`
	IridescenceThicknessMinimum json.RawMessage `json:"iridescenceThicknessMinimum"`
	IridescenceThicknessMaximum json.RawMessage `json:"iridescenceThicknessMaximum"`
	IridescenceThicknessTexture json.RawMessage `json:"iridescenceThicknessTexture"`
}

type rawDispersionExt struct {
	Dispersion json.RawMessage `json:"dispersion"`
}

type rawDisplacementExt struct {
	DisplacementGeometryFactor  json.RawMessage `json:"displacementGeometryFactor"`
	DisplacementGeometryOffset  json.RawMessage `json:"displacementGeometryOffset"`
	DisplacementGeometryTexture json.RawMessage `json:"displacementGeometryTexture"`
}

type rawTransmissionExt struct {
	TransmissionFactor  json.RawMessage `json:"transmissionFactor"`
	TransmissionTexture json.RawMessage `json:"transmissionTexture"`
}

func (d *Document) parseMaterialExtensions(mat *Material, matIdx int, exts map[string]json.RawMessage) error {
	if len(exts) == 0 {
		return nil
	}
	if raw, ok := exts[extMaterialsClearcoat]; ok {
		cc, err := d.parseClearcoatExt(raw)
		if err != nil {
			return fmt.Errorf("gltf: material %d %w", matIdx, err)
		}
		mat.Clearcoat = cc
	}
	if raw, ok := exts[extMaterialsTransmission]; ok {
		tr, err := d.parseTransmissionExt(raw)
		if err != nil {
			return fmt.Errorf("gltf: material %d %w", matIdx, err)
		}
		mat.Transmission = tr
	}
	if raw, ok := exts[extMaterialsSheen]; ok {
		sh, err := d.parseSheenExt(raw)
		if err != nil {
			return fmt.Errorf("gltf: material %d %w", matIdx, err)
		}
		mat.Sheen = sh
	}
	if raw, ok := exts[extMaterialsDiffuseTransmission]; ok {
		dt, err := d.parseDiffuseTransmissionExt(raw)
		if err != nil {
			return fmt.Errorf("gltf: material %d %w", matIdx, err)
		}
		mat.DiffuseTransmission = dt
	}
	if raw, ok := exts[extMaterialsVolume]; ok {
		v, err := d.parseVolumeExt(raw)
		if err != nil {
			return fmt.Errorf("gltf: material %d %w", matIdx, err)
		}
		mat.Volume = v
	}
	if raw, ok := exts[extMaterialsSpecular]; ok {
		sp, err := d.parseSpecularExt(raw)
		if err != nil {
			return fmt.Errorf("gltf: material %d %w", matIdx, err)
		}
		mat.Specular = sp
	}
	if raw, ok := exts[extMaterialsAnisotropy]; ok {
		an, err := d.parseAnisotropyExt(raw)
		if err != nil {
			return fmt.Errorf("gltf: material %d %w", matIdx, err)
		}
		mat.Anisotropy = an
	}
	if raw, ok := exts[extMaterialsIridescence]; ok {
		ir, err := d.parseIridescenceExt(raw)
		if err != nil {
			return fmt.Errorf("gltf: material %d %w", matIdx, err)
		}
		mat.Iridescence = ir
	}
	if raw, ok := exts[extMaterialsDispersion]; ok {
		dp, err := parseDispersionExt(raw)
		if err != nil {
			return fmt.Errorf("gltf: material %d %w", matIdx, err)
		}
		mat.Dispersion = dp
	}
	if raw, ok := exts[extMaterialsDisplacement]; ok {
		disp, err := d.parseDisplacementExt(raw)
		if err != nil {
			return fmt.Errorf("gltf: material %d %w", matIdx, err)
		}
		mat.Displacement = disp
	}
	if raw, ok := exts[ExtVRMCMaterialsMToon]; ok {
		mt, err := d.parseMToonExt(raw)
		if err != nil {
			return fmt.Errorf("gltf: material %d %w", matIdx, err)
		}
		mat.MToon = mt
	}
	return nil
}

// parseExtUnit parses an optional scalar that must lie in [0, 1], returning def when it is absent.
func parseExtUnit(extName, field string, raw json.RawMessage, def float32) (float32, error) {
	if len(raw) == 0 {
		return def, nil
	}
	v, err := parseExtScalar(extName, field, raw)
	if err != nil {
		return 0, err
	}
	if v < 0 || v > 1 {
		return 0, fmt.Errorf("%s %s %g must be in [0, 1]", extName, field, v)
	}
	return v, nil
}

// parseExtColor parses an optional linear RGB array whose channels must lie in [0, 1], returning def when it is absent.
func parseExtColor(extName, field string, raw json.RawMessage, def math3d.Vec3) (math3d.Vec3, error) {
	if len(raw) == 0 {
		return def, nil
	}
	var c []float32
	if isJSONNull(raw) || json.Unmarshal(raw, &c) != nil || len(c) != 3 {
		return math3d.Vec3{}, fmt.Errorf("%s %s must be an array of three numbers", extName, field)
	}
	for _, v := range c {
		if !finite32(v) || v < 0 || v > 1 {
			return math3d.Vec3{}, fmt.Errorf("%s %s channels must be in [0, 1]", extName, field)
		}
	}
	return math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}, nil
}

// parseExtMin parses an optional scalar that must be min or more, returning def when it is absent.
func parseExtMin(extName, field string, raw json.RawMessage, def, minimum float32) (float32, error) {
	if len(raw) == 0 {
		return def, nil
	}
	v, err := parseExtScalar(extName, field, raw)
	if err != nil {
		return 0, err
	}
	if v < minimum {
		return 0, fmt.Errorf("%s %s %g must be %g or more", extName, field, v, minimum)
	}
	return v, nil
}

func (d *Document) parseSpecularExt(extData json.RawMessage) (*Specular, error) {
	const name = extMaterialsSpecular
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("%s must be a JSON object", name)
	}
	var raw rawSpecularExt
	if err := json.Unmarshal(extData, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	sp := Specular{Factor: 1, ColorFactor: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	var err error
	if sp.Factor, err = parseExtUnit(name, "specularFactor", raw.SpecularFactor, sp.Factor); err != nil {
		return nil, err
	}
	if len(raw.SpecularColorFactor) > 0 {
		// Unlike the other color factors, specularColorFactor has no upper bound: the extension scales the dielectric F0 by it and clamps the product to 1.
		var c []float32
		if isJSONNull(raw.SpecularColorFactor) || json.Unmarshal(raw.SpecularColorFactor, &c) != nil || len(c) != 3 {
			return nil, fmt.Errorf("%s specularColorFactor must be an array of three numbers", name)
		}
		for _, v := range c {
			if !finite32(v) || v < 0 {
				return nil, fmt.Errorf("%s specularColorFactor channels must be finite and 0 or more", name)
			}
		}
		sp.ColorFactor = math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}
	}
	if sp.Texture, err = d.parseExtTextureRef(name, "specularTexture", raw.SpecularTexture, false); err != nil {
		return nil, err
	}
	if sp.ColorTexture, err = d.parseExtTextureRef(name, "specularColorTexture", raw.SpecularColorTexture, false); err != nil {
		return nil, err
	}
	return &sp, nil
}

func (d *Document) parseAnisotropyExt(extData json.RawMessage) (*Anisotropy, error) {
	const name = extMaterialsAnisotropy
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("%s must be a JSON object", name)
	}
	var raw rawAnisotropyExt
	if err := json.Unmarshal(extData, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	var an Anisotropy
	var err error
	if an.Strength, err = parseExtUnit(name, "anisotropyStrength", raw.AnisotropyStrength, 0); err != nil {
		return nil, err
	}
	if len(raw.AnisotropyRotation) > 0 {
		if an.Rotation, err = parseExtScalar(name, "anisotropyRotation", raw.AnisotropyRotation); err != nil {
			return nil, err
		}
	}
	if an.Texture, err = d.parseExtTextureRef(name, "anisotropyTexture", raw.AnisotropyTexture, false); err != nil {
		return nil, err
	}
	return &an, nil
}

func (d *Document) parseIridescenceExt(extData json.RawMessage) (*Iridescence, error) {
	const name = extMaterialsIridescence
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("%s must be a JSON object", name)
	}
	var raw rawIridescenceExt
	if err := json.Unmarshal(extData, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	var ir Iridescence
	var err error
	if ir.Factor, err = parseExtUnit(name, "iridescenceFactor", raw.IridescenceFactor, 0); err != nil {
		return nil, err
	}
	if ir.IOR, err = parseExtMin(name, "iridescenceIor", raw.IridescenceIOR, 1.3, 1); err != nil {
		return nil, err
	}
	if ir.ThicknessMinimum, err = parseExtMin(name, "iridescenceThicknessMinimum", raw.IridescenceThicknessMinimum, 100, 0); err != nil {
		return nil, err
	}
	if ir.ThicknessMaximum, err = parseExtMin(name, "iridescenceThicknessMaximum", raw.IridescenceThicknessMaximum, 400, 0); err != nil {
		return nil, err
	}
	if ir.Texture, err = d.parseExtTextureRef(name, "iridescenceTexture", raw.IridescenceTexture, false); err != nil {
		return nil, err
	}
	if ir.ThicknessTexture, err = d.parseExtTextureRef(name, "iridescenceThicknessTexture", raw.IridescenceThicknessTexture, false); err != nil {
		return nil, err
	}
	return &ir, nil
}

func parseDispersionExt(extData json.RawMessage) (*Dispersion, error) {
	const name = extMaterialsDispersion
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("%s must be a JSON object", name)
	}
	var raw rawDispersionExt
	if err := json.Unmarshal(extData, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	v, err := parseExtMin(name, "dispersion", raw.Dispersion, 0, 0)
	if err != nil {
		return nil, err
	}
	return &Dispersion{Dispersion: v}, nil
}

func (d *Document) parseSheenExt(extData json.RawMessage) (*Sheen, error) {
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("%s must be a JSON object", extMaterialsSheen)
	}
	var raw rawSheenExt
	if err := json.Unmarshal(extData, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", extMaterialsSheen, err)
	}
	var sh Sheen
	var err error
	if sh.ColorFactor, err = parseExtColor(extMaterialsSheen, "sheenColorFactor", raw.SheenColorFactor, math3d.Vec3{}); err != nil {
		return nil, err
	}
	if sh.RoughnessFactor, err = parseExtUnit(extMaterialsSheen, "sheenRoughnessFactor", raw.SheenRoughnessFactor, 0); err != nil {
		return nil, err
	}
	if sh.ColorTexture, err = d.parseExtTextureRef(extMaterialsSheen, "sheenColorTexture", raw.SheenColorTexture, false); err != nil {
		return nil, err
	}
	if sh.RoughnessTexture, err = d.parseExtTextureRef(extMaterialsSheen, "sheenRoughnessTexture", raw.SheenRoughnessTexture, false); err != nil {
		return nil, err
	}
	return &sh, nil
}

func (d *Document) parseDiffuseTransmissionExt(extData json.RawMessage) (*DiffuseTransmission, error) {
	const name = extMaterialsDiffuseTransmission
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("%s must be a JSON object", name)
	}
	var raw rawDiffuseTransmissionExt
	if err := json.Unmarshal(extData, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	var dt DiffuseTransmission
	var err error
	if dt.Factor, err = parseExtUnit(name, "diffuseTransmissionFactor", raw.DiffuseTransmissionFactor, 0); err != nil {
		return nil, err
	}
	if dt.ColorFactor, err = parseExtColor(name, "diffuseTransmissionColorFactor", raw.DiffuseTransmissionColorFactor, math3d.Vec3{X: 1, Y: 1, Z: 1}); err != nil {
		return nil, err
	}
	if dt.Texture, err = d.parseExtTextureRef(name, "diffuseTransmissionTexture", raw.DiffuseTransmissionTexture, false); err != nil {
		return nil, err
	}
	if dt.ColorTexture, err = d.parseExtTextureRef(name, "diffuseTransmissionColorTexture", raw.DiffuseTransmissionColorTexture, false); err != nil {
		return nil, err
	}
	return &dt, nil
}

func (d *Document) parseVolumeExt(extData json.RawMessage) (*Volume, error) {
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("%s must be a JSON object", extMaterialsVolume)
	}
	var raw rawVolumeExt
	if err := json.Unmarshal(extData, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", extMaterialsVolume, err)
	}
	v := Volume{AttenuationDistance: float32(math.Inf(1)), AttenuationColor: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	if len(raw.ThicknessFactor) > 0 {
		t, err := parseExtScalar(extMaterialsVolume, "thicknessFactor", raw.ThicknessFactor)
		if err != nil {
			return nil, err
		}
		if t < 0 {
			return nil, fmt.Errorf("%s thicknessFactor %g must be 0 or more", extMaterialsVolume, t)
		}
		v.ThicknessFactor = t
	}
	if len(raw.AttenuationDistance) > 0 {
		dist, err := parseExtScalar(extMaterialsVolume, "attenuationDistance", raw.AttenuationDistance)
		if err != nil {
			return nil, err
		}
		if dist <= 0 {
			return nil, fmt.Errorf("%s attenuationDistance %g must be above 0", extMaterialsVolume, dist)
		}
		v.AttenuationDistance = dist
	}
	var err error
	if v.AttenuationColor, err = parseExtColor(extMaterialsVolume, "attenuationColor", raw.AttenuationColor, v.AttenuationColor); err != nil {
		return nil, err
	}
	if v.ThicknessTexture, err = d.parseExtTextureRef(extMaterialsVolume, "thicknessTexture", raw.ThicknessTexture, false); err != nil {
		return nil, err
	}
	return &v, nil
}

func (d *Document) parseDisplacementExt(extData json.RawMessage) (*Displacement, error) {
	const name = extMaterialsDisplacement
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("%s must be a JSON object", name)
	}
	var raw rawDisplacementExt
	if err := json.Unmarshal(extData, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	disp := Displacement{Factor: 1}
	var err error
	if len(raw.DisplacementGeometryFactor) > 0 {
		if disp.Factor, err = parseExtScalar(name, "displacementGeometryFactor", raw.DisplacementGeometryFactor); err != nil {
			return nil, err
		}
	}
	if len(raw.DisplacementGeometryOffset) > 0 {
		if disp.Offset, err = parseExtScalar(name, "displacementGeometryOffset", raw.DisplacementGeometryOffset); err != nil {
			return nil, err
		}
	}
	if disp.Texture, err = d.parseExtTextureRef(name, "displacementGeometryTexture", raw.DisplacementGeometryTexture, false); err != nil {
		return nil, err
	}
	return &disp, nil
}

func parseExtScalar(extName, field string, raw json.RawMessage) (float32, error) {
	if isJSONNull(raw) {
		return 0, fmt.Errorf("%s %s must be a finite number", extName, field)
	}
	var v float32
	if err := json.Unmarshal(raw, &v); err != nil {
		return 0, fmt.Errorf("parse %s %s: %w", extName, field, err)
	}
	if !finite32(v) {
		return 0, fmt.Errorf("%s %s must be finite", extName, field)
	}
	return v, nil
}

func (d *Document) parseExtTextureRef(extName, field string, raw json.RawMessage, normal bool) (*TextureRef, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if !isJSONObject(raw) {
		return nil, fmt.Errorf("%s %s must be a JSON object", extName, field)
	}
	var info rawTextureInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, fmt.Errorf("parse %s %s: %w", extName, field, err)
	}
	if normal && info.Scale != nil && !finite32(*info.Scale) {
		return nil, fmt.Errorf("%s %s scale must be finite", extName, field)
	}
	ref, err := d.parseTextureRef(&info, 1, 1)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", extName, field, err)
	}
	return ref, nil
}

func (d *Document) parseClearcoatExt(extData json.RawMessage) (*Clearcoat, error) {
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("%s must be a JSON object", extMaterialsClearcoat)
	}
	var raw rawClearcoatExt
	if err := json.Unmarshal(extData, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", extMaterialsClearcoat, err)
	}
	var cc Clearcoat
	if len(raw.ClearcoatFactor) > 0 {
		v, err := parseExtScalar(extMaterialsClearcoat, "clearcoatFactor", raw.ClearcoatFactor)
		if err != nil {
			return nil, err
		}
		if v < 0 || v > 1 {
			return nil, fmt.Errorf("%s clearcoatFactor %g must be in [0, 1]", extMaterialsClearcoat, v)
		}
		cc.Factor = v
	}
	if len(raw.ClearcoatRoughnessFactor) > 0 {
		v, err := parseExtScalar(extMaterialsClearcoat, "clearcoatRoughnessFactor", raw.ClearcoatRoughnessFactor)
		if err != nil {
			return nil, err
		}
		if v < 0 || v > 1 {
			return nil, fmt.Errorf("%s clearcoatRoughnessFactor %g must be in [0, 1]", extMaterialsClearcoat, v)
		}
		cc.RoughnessFactor = v
	}
	var err error
	if cc.Texture, err = d.parseExtTextureRef(extMaterialsClearcoat, "clearcoatTexture", raw.ClearcoatTexture, false); err != nil {
		return nil, err
	}
	if cc.RoughnessTexture, err = d.parseExtTextureRef(extMaterialsClearcoat, "clearcoatRoughnessTexture", raw.ClearcoatRoughnessTexture, false); err != nil {
		return nil, err
	}
	if cc.NormalTexture, err = d.parseExtTextureRef(extMaterialsClearcoat, "clearcoatNormalTexture", raw.ClearcoatNormalTexture, true); err != nil {
		return nil, err
	}
	return &cc, nil
}

func (d *Document) parseTransmissionExt(extData json.RawMessage) (*Transmission, error) {
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("%s must be a JSON object", extMaterialsTransmission)
	}
	var raw rawTransmissionExt
	if err := json.Unmarshal(extData, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", extMaterialsTransmission, err)
	}
	var tr Transmission
	if len(raw.TransmissionFactor) > 0 {
		v, err := parseExtScalar(extMaterialsTransmission, "transmissionFactor", raw.TransmissionFactor)
		if err != nil {
			return nil, err
		}
		if v < 0 || v > 1 {
			return nil, fmt.Errorf("%s transmissionFactor %g must be in [0, 1]", extMaterialsTransmission, v)
		}
		tr.Factor = v
	}
	var err error
	if tr.Texture, err = d.parseExtTextureRef(extMaterialsTransmission, "transmissionTexture", raw.TransmissionTexture, false); err != nil {
		return nil, err
	}
	return &tr, nil
}
