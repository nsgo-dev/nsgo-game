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

// MToon represents the VRM 1.0 VRMC_materials_mtoon material extension for cel shading.
// Unsupported MToon properties (shade textures, matcap, rim multiply textures, lighting mix factors, render queue offsets, and UV animation) are ignored when loading so files carrying them still import cleanly.
type MToon struct {
	// SpecVersion is specVersion, always VRMCMaterialsMToonSpecVersion ("1.0").
	SpecVersion string
	// TransparentWithZWrite is transparentWithZWrite (default false), requesting depth writes when alphaMode is BLEND.
	TransparentWithZWrite bool
	// ShadeColorFactor is shadeColorFactor, linear RGB each in [0, 1] (default 0, 0, 0).
	ShadeColorFactor math3d.Vec3
	// ShadingShiftFactor is shadingShiftFactor (default 0), offsetting N·L before the toon transition.
	ShadingShiftFactor float32
	// ShadingToonyFactor is shadingToonyFactor in [0, 1] (default 0.9): 1 is a hard step, 0 is the widest linear blend.
	ShadingToonyFactor float32
	// ParametricRimColorFactor is parametricRimColorFactor, linear RGB each in [0, 1] (default 0, 0, 0).
	ParametricRimColorFactor math3d.Vec3
	// ParametricRimFresnelPowerFactor is parametricRimFresnelPowerFactor, 0 or more (default 5.0).
	ParametricRimFresnelPowerFactor float32
	// ParametricRimLiftFactor is parametricRimLiftFactor (default 0), shifting the Fresnel term before exponentiation.
	ParametricRimLiftFactor float32
	// OutlineWidthMode is outlineWidthMode ("none", "worldCoordinates", or "screenCoordinates"; default "none").
	OutlineWidthMode MToonOutlineWidthMode
	// OutlineWidthFactor is outlineWidthFactor, 0 or more (default 0): meters for worldCoordinates, viewport-height ratio for screenCoordinates.
	OutlineWidthFactor float32
	// OutlineWidthMultiplyTexture is outlineWidthMultiplyTexture (optional, linear; green channel modulates OutlineWidthFactor).
	OutlineWidthMultiplyTexture *TextureRef
	// OutlineColorFactor is outlineColorFactor, linear RGB each in [0, 1] (default 0, 0, 0).
	OutlineColorFactor math3d.Vec3
}

type rawMToonExt struct {
	SpecVersion                     json.RawMessage `json:"specVersion"`
	TransparentWithZWrite           json.RawMessage `json:"transparentWithZWrite"`
	ShadeColorFactor                json.RawMessage `json:"shadeColorFactor"`
	ShadingShiftFactor              json.RawMessage `json:"shadingShiftFactor"`
	ShadingToonyFactor              json.RawMessage `json:"shadingToonyFactor"`
	ParametricRimColorFactor        json.RawMessage `json:"parametricRimColorFactor"`
	ParametricRimFresnelPowerFactor json.RawMessage `json:"parametricRimFresnelPowerFactor"`
	ParametricRimLiftFactor         json.RawMessage `json:"parametricRimLiftFactor"`
	OutlineWidthMode                json.RawMessage `json:"outlineWidthMode"`
	OutlineWidthFactor              json.RawMessage `json:"outlineWidthFactor"`
	OutlineWidthMultiplyTexture     json.RawMessage `json:"outlineWidthMultiplyTexture"`
	OutlineColorFactor              json.RawMessage `json:"outlineColorFactor"`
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
		ParametricRimFresnelPowerFactor: 5.0,
		OutlineWidthMode:                MToonOutlineNone,
	}

	if len(raw.TransparentWithZWrite) > 0 {
		if isJSONNull(raw.TransparentWithZWrite) {
			return nil, fmt.Errorf("%s transparentWithZWrite must be a boolean", name)
		}
		if err := json.Unmarshal(raw.TransparentWithZWrite, &mt.TransparentWithZWrite); err != nil {
			return nil, fmt.Errorf("parse %s transparentWithZWrite: %w", name, err)
		}
	}

	var err error
	if mt.ShadeColorFactor, err = parseExtColor(name, "shadeColorFactor", raw.ShadeColorFactor, math3d.Vec3{}); err != nil {
		return nil, err
	}
	if len(raw.ShadingShiftFactor) > 0 {
		if mt.ShadingShiftFactor, err = parseExtScalar(name, "shadingShiftFactor", raw.ShadingShiftFactor); err != nil {
			return nil, err
		}
	}
	if mt.ShadingToonyFactor, err = parseExtUnit(name, "shadingToonyFactor", raw.ShadingToonyFactor, 0.9); err != nil {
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
	return &mt, nil
}
