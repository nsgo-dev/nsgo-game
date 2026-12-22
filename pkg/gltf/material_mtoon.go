package gltf

import (
	"encoding/json"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// ExtVRMCMaterialsMToon is the VRM 1.0 glTF material extension name for MToon cel shading.
	ExtVRMCMaterialsMToon = "VRMC_materials_mtoon"

	// VRMCMaterialsMToonSpecVersion is the VRMC_materials_mtoon specification version supported by this package.
	VRMCMaterialsMToonSpecVersion = "1.0"
)

// MToonOutlineWidthMode selects how a VRMC_materials_mtoon outline's width is measured.
type MToonOutlineWidthMode string

const (
	// MToonOutlineNone disables the outline (the default).
	MToonOutlineNone MToonOutlineWidthMode = "none"
	// MToonOutlineWorldCoordinates measures OutlineWidthFactor in meters (world units).
	MToonOutlineWorldCoordinates MToonOutlineWidthMode = "worldCoordinates"
	// MToonOutlineScreenCoordinates measures OutlineWidthFactor as a ratio to viewport height.
	MToonOutlineScreenCoordinates MToonOutlineWidthMode = "screenCoordinates"
)

// MToonShadingShiftTexture holds shadingShiftTexture from VRMC_materials_mtoon:
// a TextureRef plus a Scale multiplier (default 1.0) applied to the red channel
// before offsetting N·L.
type MToonShadingShiftTexture struct {
	TextureRef
	Scale float32
}

// MToon represents the VRM 1.0 VRMC_materials_mtoon material extension for cel shading.
type MToon struct {
	// SpecVersion is specVersion, always VRMCMaterialsMToonSpecVersion ("1.0").
	SpecVersion string
	// TransparentWithZWrite is transparentWithZWrite (default false), requesting depth writes when alphaMode is BLEND.
	TransparentWithZWrite bool
	// RenderQueueOffsetNumber is renderQueueOffsetNumber in [-9, 9] (default 0), adjusting relative draw order.
	RenderQueueOffsetNumber int
	// ShadeColorFactor is shadeColorFactor, linear RGB each in [0, 1] (default 0, 0, 0).
	ShadeColorFactor math3d.Vec3
	// ShadeMultiplyTexture is shadeMultiplyTexture (optional, sRGB; RGB modulates ShadeColorFactor).
	ShadeMultiplyTexture *TextureRef
	// ShadingShiftFactor is shadingShiftFactor (default 0), offsetting N·L before the toon transition.
	ShadingShiftFactor float32
	// ShadingShiftTexture is shadingShiftTexture (optional, linear; red channel * Scale offsets ShadingShiftFactor).
	ShadingShiftTexture *MToonShadingShiftTexture
	// ShadingToonyFactor is shadingToonyFactor in [0, 1] (default 0.9): 1 is a hard step, 0 is the widest linear blend.
	ShadingToonyFactor float32
	// GIEqualizationFactor is giEqualizationFactor in [0, 1] (default 0.9), interpolating directional ambient toward uniform GI.
	GIEqualizationFactor float32
	// MatcapFactor is matcapFactor, linear RGB each in [0, 1] (default 1, 1, 1).
	MatcapFactor [3]float32
	// MatcapTexture is matcapTexture (optional, sRGB; sampled via view-space spherical normal).
	MatcapTexture *TextureRef
	// ParametricRimColorFactor is parametricRimColorFactor, linear RGB each in [0, 1] (default 0, 0, 0).
	ParametricRimColorFactor math3d.Vec3
	// ParametricRimFresnelPowerFactor is parametricRimFresnelPowerFactor, 0 or more (default 5.0).
	ParametricRimFresnelPowerFactor float32
	// ParametricRimLiftFactor is parametricRimLiftFactor (default 0), shifting the Fresnel term before exponentiation.
	ParametricRimLiftFactor float32
	// RimMultiplyTexture is rimMultiplyTexture (optional, sRGB; RGB modulates rim lighting).
	RimMultiplyTexture *TextureRef
	// RimLightingMixFactor is rimLightingMixFactor in [0, 1] (default 1.0).
	RimLightingMixFactor float32
	// OutlineWidthMode is outlineWidthMode ("none", "worldCoordinates", or "screenCoordinates"; default "none").
	OutlineWidthMode MToonOutlineWidthMode
	// OutlineWidthFactor is outlineWidthFactor, 0 or more (default 0): meters for worldCoordinates, viewport-height ratio for screenCoordinates.
	OutlineWidthFactor float32
	// OutlineWidthMultiplyTexture is outlineWidthMultiplyTexture (optional, linear; green channel modulates OutlineWidthFactor).
	OutlineWidthMultiplyTexture *TextureRef
	// OutlineColorFactor is outlineColorFactor, linear RGB each in [0, 1] (default 0, 0, 0).
	OutlineColorFactor math3d.Vec3
	// OutlineLightingMixFactor is outlineLightingMixFactor in [0, 1] (default 1.0).
	OutlineLightingMixFactor float32
	// UVAnimationMaskTexture is uvAnimationMaskTexture (optional, linear; blue channel modulates UV animation speed).
	UVAnimationMaskTexture *TextureRef
	// UVAnimationScrollXSpeedFactor is uvAnimationScrollXSpeedFactor (default 0), UV units per second along U.
	UVAnimationScrollXSpeedFactor float32
	// UVAnimationScrollYSpeedFactor is uvAnimationScrollYSpeedFactor (default 0), UV units per second along V.
	UVAnimationScrollYSpeedFactor float32
	// UVAnimationRotationSpeedFactor is uvAnimationRotationSpeedFactor (default 0), radians per second around (0.5, 0.5).
	UVAnimationRotationSpeedFactor float32
}

type rawMToonExt struct {
	SpecVersion                     json.RawMessage `json:"specVersion"`
	TransparentWithZWrite           json.RawMessage `json:"transparentWithZWrite"`
	RenderQueueOffsetNumber         json.RawMessage `json:"renderQueueOffsetNumber"`
	ShadeColorFactor                json.RawMessage `json:"shadeColorFactor"`
	ShadeMultiplyTexture            json.RawMessage `json:"shadeMultiplyTexture"`
	ShadingShiftFactor              json.RawMessage `json:"shadingShiftFactor"`
	ShadingShiftTexture             json.RawMessage `json:"shadingShiftTexture"`
	ShadingToonyFactor              json.RawMessage `json:"shadingToonyFactor"`
	GIEqualizationFactor            json.RawMessage `json:"giEqualizationFactor"`
	MatcapFactor                    json.RawMessage `json:"matcapFactor"`
	MatcapTexture                   json.RawMessage `json:"matcapTexture"`
	ParametricRimColorFactor        json.RawMessage `json:"parametricRimColorFactor"`
	ParametricRimFresnelPowerFactor json.RawMessage `json:"parametricRimFresnelPowerFactor"`
	ParametricRimLiftFactor         json.RawMessage `json:"parametricRimLiftFactor"`
	RimMultiplyTexture              json.RawMessage `json:"rimMultiplyTexture"`
	RimLightingMixFactor            json.RawMessage `json:"rimLightingMixFactor"`
	OutlineWidthMode                json.RawMessage `json:"outlineWidthMode"`
	OutlineWidthFactor              json.RawMessage `json:"outlineWidthFactor"`
	OutlineWidthMultiplyTexture     json.RawMessage `json:"outlineWidthMultiplyTexture"`
	OutlineColorFactor              json.RawMessage `json:"outlineColorFactor"`
	OutlineLightingMixFactor        json.RawMessage `json:"outlineLightingMixFactor"`
	UVAnimationMaskTexture          json.RawMessage `json:"uvAnimationMaskTexture"`
	UVAnimationScrollXSpeedFactor   json.RawMessage `json:"uvAnimationScrollXSpeedFactor"`
	UVAnimationScrollYSpeedFactor   json.RawMessage `json:"uvAnimationScrollYSpeedFactor"`
	UVAnimationRotationSpeedFactor  json.RawMessage `json:"uvAnimationRotationSpeedFactor"`
}

func (d *Document) parseMToonExt(extData json.RawMessage) (*MToon, error) {
	const name = ExtVRMCMaterialsMToon
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("%s must be a JSON object", name)
	}
	var raw rawMToonExt
	if err := json.Unmarshal(extData, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	if len(raw.SpecVersion) == 0 || isJSONNull(raw.SpecVersion) {
		return nil, fmt.Errorf("%s missing required specVersion", name)
	}
	var specVersion string
	if err := json.Unmarshal(raw.SpecVersion, &specVersion); err != nil {
		return nil, fmt.Errorf("parse %s specVersion: %w", name, err)
	}
	if specVersion == "" {
		return nil, fmt.Errorf("%s missing required specVersion", name)
	}
	if specVersion != VRMCMaterialsMToonSpecVersion {
		return nil, fmt.Errorf("unsupported %s specVersion %q (supported: %q)", name, specVersion, VRMCMaterialsMToonSpecVersion)
	}

	mt := MToon{
		SpecVersion:                     specVersion,
		ShadingToonyFactor:              0.9,
		GIEqualizationFactor:            0.9,
		MatcapFactor:                    [3]float32{1, 1, 1},
		ParametricRimFresnelPowerFactor: 5.0,
		RimLightingMixFactor:            1.0,
		OutlineWidthMode:                MToonOutlineNone,
		OutlineLightingMixFactor:        1.0,
	}

	if len(raw.TransparentWithZWrite) > 0 {
		if isJSONNull(raw.TransparentWithZWrite) {
			return nil, fmt.Errorf("%s transparentWithZWrite must be a boolean", name)
		}
		if err := json.Unmarshal(raw.TransparentWithZWrite, &mt.TransparentWithZWrite); err != nil {
			return nil, fmt.Errorf("parse %s transparentWithZWrite: %w", name, err)
		}
	}

	if len(raw.RenderQueueOffsetNumber) > 0 {
		if isJSONNull(raw.RenderQueueOffsetNumber) {
			return nil, fmt.Errorf("%s renderQueueOffsetNumber must be an integer in [-9, 9]", name)
		}
		var q int
		if err := json.Unmarshal(raw.RenderQueueOffsetNumber, &q); err != nil {
			return nil, fmt.Errorf("parse %s renderQueueOffsetNumber: %w", name, err)
		}
		if q < -9 || q > 9 {
			return nil, fmt.Errorf("%s renderQueueOffsetNumber %d must be in [-9, 9]", name, q)
		}
		mt.RenderQueueOffsetNumber = q
	}

	var err error
	if mt.ShadeColorFactor, err = parseExtColor(name, "shadeColorFactor", raw.ShadeColorFactor, math3d.Vec3{}); err != nil {
		return nil, err
	}
	if mt.ShadeMultiplyTexture, err = d.parseExtTextureRef(name, "shadeMultiplyTexture", raw.ShadeMultiplyTexture, false); err != nil {
		return nil, err
	}
	if len(raw.ShadingShiftFactor) > 0 {
		if mt.ShadingShiftFactor, err = parseExtScalar(name, "shadingShiftFactor", raw.ShadingShiftFactor); err != nil {
			return nil, err
		}
	}
	if len(raw.ShadingShiftTexture) > 0 {
		ref, err := d.parseExtTextureRef(name, "shadingShiftTexture", raw.ShadingShiftTexture, true)
		if err != nil {
			return nil, err
		}
		mt.ShadingShiftTexture = &MToonShadingShiftTexture{
			TextureRef: *ref,
			Scale:      ref.Scale,
		}
	}
	if mt.ShadingToonyFactor, err = parseExtUnit(name, "shadingToonyFactor", raw.ShadingToonyFactor, 0.9); err != nil {
		return nil, err
	}
	if mt.GIEqualizationFactor, err = parseExtUnit(name, "giEqualizationFactor", raw.GIEqualizationFactor, 0.9); err != nil {
		return nil, err
	}
	if matcapCol, err := parseExtColor(name, "matcapFactor", raw.MatcapFactor, math3d.Vec3{X: 1, Y: 1, Z: 1}); err != nil {
		return nil, err
	} else {
		mt.MatcapFactor = [3]float32{matcapCol.X, matcapCol.Y, matcapCol.Z}
	}
	if mt.MatcapTexture, err = d.parseExtTextureRef(name, "matcapTexture", raw.MatcapTexture, false); err != nil {
		return nil, err
	}
	if mt.ParametricRimColorFactor, err = parseExtColor(name, "parametricRimColorFactor", raw.ParametricRimColorFactor, math3d.Vec3{}); err != nil {
		return nil, err
	}
	if len(raw.ParametricRimFresnelPowerFactor) > 0 {
		v, err := parseExtScalar(name, "parametricRimFresnelPowerFactor", raw.ParametricRimFresnelPowerFactor)
		if err != nil {
			return nil, err
		}
		if v < 0 {
			return nil, fmt.Errorf("%s parametricRimFresnelPowerFactor %g must be 0 or more", name, v)
		}
		mt.ParametricRimFresnelPowerFactor = v
	}
	if len(raw.ParametricRimLiftFactor) > 0 {
		if mt.ParametricRimLiftFactor, err = parseExtScalar(name, "parametricRimLiftFactor", raw.ParametricRimLiftFactor); err != nil {
			return nil, err
		}
	}
	if mt.RimMultiplyTexture, err = d.parseExtTextureRef(name, "rimMultiplyTexture", raw.RimMultiplyTexture, false); err != nil {
		return nil, err
	}
	if mt.RimLightingMixFactor, err = parseExtUnit(name, "rimLightingMixFactor", raw.RimLightingMixFactor, 1.0); err != nil {
		return nil, err
	}
	if len(raw.OutlineWidthMode) > 0 {
		if isJSONNull(raw.OutlineWidthMode) {
			return nil, fmt.Errorf("%s outlineWidthMode must be a string", name)
		}
		var mode string
		if err := json.Unmarshal(raw.OutlineWidthMode, &mode); err != nil {
			return nil, fmt.Errorf("parse %s outlineWidthMode: %w", name, err)
		}
		switch MToonOutlineWidthMode(mode) {
		case MToonOutlineNone, MToonOutlineWorldCoordinates, MToonOutlineScreenCoordinates:
			mt.OutlineWidthMode = MToonOutlineWidthMode(mode)
		default:
			return nil, fmt.Errorf("%s unknown outlineWidthMode %q", name, mode)
		}
	}
	if len(raw.OutlineWidthFactor) > 0 {
		v, err := parseExtScalar(name, "outlineWidthFactor", raw.OutlineWidthFactor)
		if err != nil {
			return nil, err
		}
		if v < 0 {
			return nil, fmt.Errorf("%s outlineWidthFactor %g must be 0 or more", name, v)
		}
		mt.OutlineWidthFactor = v
	}
	if mt.OutlineWidthMultiplyTexture, err = d.parseExtTextureRef(name, "outlineWidthMultiplyTexture", raw.OutlineWidthMultiplyTexture, false); err != nil {
		return nil, err
	}
	if mt.OutlineColorFactor, err = parseExtColor(name, "outlineColorFactor", raw.OutlineColorFactor, math3d.Vec3{}); err != nil {
		return nil, err
	}
	if mt.OutlineLightingMixFactor, err = parseExtUnit(name, "outlineLightingMixFactor", raw.OutlineLightingMixFactor, 1.0); err != nil {
		return nil, err
	}
	if mt.UVAnimationMaskTexture, err = d.parseExtTextureRef(name, "uvAnimationMaskTexture", raw.UVAnimationMaskTexture, false); err != nil {
		return nil, err
	}
	if len(raw.UVAnimationScrollXSpeedFactor) > 0 {
		if mt.UVAnimationScrollXSpeedFactor, err = parseExtScalar(name, "uvAnimationScrollXSpeedFactor", raw.UVAnimationScrollXSpeedFactor); err != nil {
			return nil, err
		}
	}
	if len(raw.UVAnimationScrollYSpeedFactor) > 0 {
		if mt.UVAnimationScrollYSpeedFactor, err = parseExtScalar(name, "uvAnimationScrollYSpeedFactor", raw.UVAnimationScrollYSpeedFactor); err != nil {
			return nil, err
		}
	}
	if len(raw.UVAnimationRotationSpeedFactor) > 0 {
		if mt.UVAnimationRotationSpeedFactor, err = parseExtScalar(name, "uvAnimationRotationSpeedFactor", raw.UVAnimationRotationSpeedFactor); err != nil {
			return nil, err
		}
	}
	return &mt, nil
}
