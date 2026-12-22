package gltf

import (
	"encoding/json"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

const (
	// ExtVRMCVRM is the VRM 1.0 glTF root extension name for humanoid avatars.
	ExtVRMCVRM = "VRMC_vrm"

	// VRMCVRMSpecVersion is the VRMC_vrm specification version supported by this package.
	VRMCVRMSpecVersion = "1.0"

	// Safety limits guarding against adversarial JSON payloads with huge maps or arrays.
	maxVRMHumanBones      = 256
	maxVRMExpressions     = 512
	maxVRMExpressionBinds = 4096
	maxVRMMeshAnnotations = 4096
	maxVRMMetaListEntries = 256
)

const fixVRMCVRM = `export a valid VRMC_vrm 1.0 extension with specVersion "1.0" and in-range node, material, image, and morph target indices`

// VRM1 holds the parsed root VRMC_vrm (specVersion "1.0") extension of a glTF/VRM document.
type VRM1 struct {
	SpecVersion string
	Meta        VRMMeta
	Humanoid    VRMHumanoid
	Expressions VRMExpressions
	LookAt      *VRMLookAt
	FirstPerson *VRMFirstPerson
}

// VRMMeta holds VRM 1.0 avatar metadata and license terms from VRMC_vrm.meta.
type VRMMeta struct {
	Name                           string
	Version                        string
	Authors                        []string
	CopyrightInformation           string
	ContactInformation             string
	References                     []string
	ThirdPartyLicenses             string
	ThumbnailImage                 *int
	LicenseURL                     string
	AvatarPermission               string
	AllowExcessivelyViolentUsage   bool
	AllowExcessivelySexualUsage    bool
	CommercialUsage                string
	AllowPoliticalOrReligiousUsage bool
	AllowAntisocialOrHateUsage     bool
	CreditNotation                 string
	AllowRedistribution            bool
	Modification                   string
	OtherLicenseURL                string
}

// VRMHumanBone maps one VRM 1.0 standard humanoid bone role to a glTF node index.
type VRMHumanBone struct {
	Node int
}

// VRMHumanoid holds the standardized VRM 1.0 humanoid bone mapping.
type VRMHumanoid struct {
	HumanBones map[string]VRMHumanBone
}

// VRMExpressionOverrideType selects how an expression overrides blink, lookAt, or mouth expressions.
type VRMExpressionOverrideType string

const (
	VRMExpressionOverrideNone  VRMExpressionOverrideType = "none"
	VRMExpressionOverrideBlock VRMExpressionOverrideType = "block"
	VRMExpressionOverrideBlend VRMExpressionOverrideType = "blend"
)

// VRMMaterialColorType selects which material color property a VRMMaterialColorBind modifies.
type VRMMaterialColorType string

const (
	VRMMaterialColorBase     VRMMaterialColorType = "color"
	VRMMaterialColorEmission VRMMaterialColorType = "emissionColor"
	VRMMaterialColorShade    VRMMaterialColorType = "shadeColor"
	VRMMaterialColorMatcap   VRMMaterialColorType = "matcapColor"
	VRMMaterialColorRim      VRMMaterialColorType = "rimColor"
	VRMMaterialColorOutline  VRMMaterialColorType = "outlineColor"
)

// VRMMorphTargetBind drives a single morph target index on a mesh node.
type VRMMorphTargetBind struct {
	Node   int
	Index  int
	Weight float32
}

// VRMMaterialColorBind interpolates a material's color property toward TargetValue.
type VRMMaterialColorBind struct {
	Material    int
	Type        VRMMaterialColorType
	TargetValue [4]float32
}

// VRMTextureTransformBind interpolates a material's KHR_texture_transform scale and offset.
type VRMTextureTransformBind struct {
	Material int
	Scale    [2]float32
	Offset   [2]float32
}

// VRMExpression defines one preset or custom VRM 1.0 facial expression.
type VRMExpression struct {
	IsBinary              bool
	OverrideBlink         VRMExpressionOverrideType
	OverrideLookAt        VRMExpressionOverrideType
	OverrideMouth         VRMExpressionOverrideType
	MorphTargetBinds      []VRMMorphTargetBind
	MaterialColorBinds    []VRMMaterialColorBind
	TextureTransformBinds []VRMTextureTransformBind
}

// VRMExpressions holds the preset and custom expressions from VRMC_vrm.expressions.
type VRMExpressions struct {
	Preset map[string]*VRMExpression
	Custom map[string]*VRMExpression
}

// VRMLookAtType selects whether eye gaze rotates eye bones or drives look* expressions.
type VRMLookAtType string

const (
	VRMLookAtBone       VRMLookAtType = "bone"
	VRMLookAtExpression VRMLookAtType = "expression"
)

// VRMLookAtRangeMap maps a non-negative gaze input angle (degrees) up to InputMaxValue onto OutputScale.
type VRMLookAtRangeMap struct {
	InputMaxValue float32
	OutputScale   float32
}

// VRMLookAt holds eye gaze configuration from VRMC_vrm.lookAt.
type VRMLookAt struct {
	OffsetFromHeadBone      [3]float32
	Type                    VRMLookAtType
	RangeMapHorizontalInner VRMLookAtRangeMap
	RangeMapHorizontalOuter VRMLookAtRangeMap
	RangeMapVerticalDown    VRMLookAtRangeMap
	RangeMapVerticalUp      VRMLookAtRangeMap
}

// VRMFirstPersonType selects how a mesh node behaves in first-person vs third-person views.
type VRMFirstPersonType string

const (
	VRMFirstPersonAuto            VRMFirstPersonType = "auto"
	VRMFirstPersonBoth            VRMFirstPersonType = "both"
	VRMFirstPersonThirdPersonOnly VRMFirstPersonType = "thirdPersonOnly"
	VRMFirstPersonFirstPersonOnly VRMFirstPersonType = "firstPersonOnly"
)

// VRMMeshAnnotation annotates a mesh node's first-person visibility behavior.
type VRMMeshAnnotation struct {
	Node int
	Type VRMFirstPersonType
}

// VRMFirstPerson holds first-person mesh visibility annotations from VRMC_vrm.firstPerson.
type VRMFirstPerson struct {
	MeshAnnotations []VRMMeshAnnotation
}

var validVRMHumanBones = map[string]bool{
	"hips": true, "spine": true, "chest": true, "upperChest": true, "neck": true,
	"head": true, "leftEye": true, "rightEye": true, "jaw": true,
	"leftUpperLeg": true, "leftLowerLeg": true, "leftFoot": true, "leftToes": true,
	"rightUpperLeg": true, "rightLowerLeg": true, "rightFoot": true, "rightToes": true,
	"leftShoulder": true, "leftUpperArm": true, "leftLowerArm": true, "leftHand": true,
	"rightShoulder": true, "rightUpperArm": true, "rightLowerArm": true, "rightHand": true,
	"leftThumbMetacarpal": true, "leftThumbProximal": true, "leftThumbDistal": true,
	"leftIndexProximal": true, "leftIndexIntermediate": true, "leftIndexDistal": true,
	"leftMiddleProximal": true, "leftMiddleIntermediate": true, "leftMiddleDistal": true,
	"leftRingProximal": true, "leftRingIntermediate": true, "leftRingDistal": true,
	"leftLittleProximal": true, "leftLittleIntermediate": true, "leftLittleDistal": true,
	"rightThumbMetacarpal": true, "rightThumbProximal": true, "rightThumbDistal": true,
	"rightIndexProximal": true, "rightIndexIntermediate": true, "rightIndexDistal": true,
	"rightMiddleProximal": true, "rightMiddleIntermediate": true, "rightMiddleDistal": true,
	"rightRingProximal": true, "rightRingIntermediate": true, "rightRingDistal": true,
	"rightLittleProximal": true, "rightLittleIntermediate": true, "rightLittleDistal": true,
}

var validVRMPresetExpressions = map[string]bool{
	"happy": true, "angry": true, "sad": true, "relaxed": true, "surprised": true,
	"aa": true, "ih": true, "ou": true, "ee": true, "oh": true,
	"blink": true, "blinkLeft": true, "blinkRight": true,
	"lookUp": true, "lookDown": true, "lookLeft": true, "lookRight": true,
	"neutral": true,
}

// IsValidVRMHumanBone reports whether name is one of the 55 standardized VRM 1.0 humanoid bone names.
func IsValidVRMHumanBone(name string) bool {
	return validVRMHumanBones[name]
}

// IsValidVRMPresetExpression reports whether name is one of the 18 standardized VRM 1.0 preset expression names.
func IsValidVRMPresetExpression(name string) bool {
	return validVRMPresetExpressions[name]
}

type rawVRMCVRM struct {
	SpecVersion json.RawMessage `json:"specVersion"`
	Meta        json.RawMessage `json:"meta"`
	Humanoid    json.RawMessage `json:"humanoid"`
	Expressions json.RawMessage `json:"expressions"`
	LookAt      json.RawMessage `json:"lookAt"`
	FirstPerson json.RawMessage `json:"firstPerson"`
}

type rawVRMMeta struct {
	Name                           json.RawMessage `json:"name"`
	Version                        json.RawMessage `json:"version"`
	Authors                        json.RawMessage `json:"authors"`
	CopyrightInformation           json.RawMessage `json:"copyrightInformation"`
	ContactInformation             json.RawMessage `json:"contactInformation"`
	References                     json.RawMessage `json:"references"`
	ThirdPartyLicenses             json.RawMessage `json:"thirdPartyLicenses"`
	ThumbnailImage                 json.RawMessage `json:"thumbnailImage"`
	LicenseURL                     json.RawMessage `json:"licenseUrl"`
	AvatarPermission               json.RawMessage `json:"avatarPermission"`
	AllowExcessivelyViolentUsage   json.RawMessage `json:"allowExcessivelyViolentUsage"`
	AllowExcessivelySexualUsage    json.RawMessage `json:"allowExcessivelySexualUsage"`
	CommercialUsage                json.RawMessage `json:"commercialUsage"`
	AllowPoliticalOrReligiousUsage json.RawMessage `json:"allowPoliticalOrReligiousUsage"`
	AllowAntisocialOrHateUsage     json.RawMessage `json:"allowAntisocialOrHateUsage"`
	CreditNotation                 json.RawMessage `json:"creditNotation"`
	AllowRedistribution            json.RawMessage `json:"allowRedistribution"`
	Modification                   json.RawMessage `json:"modification"`
	OtherLicenseURL                json.RawMessage `json:"otherLicenseUrl"`
}

type rawVRMHumanoid struct {
	HumanBones json.RawMessage `json:"humanBones"`
}

type rawVRMHumanBone struct {
	Node *int `json:"node"`
}

type rawVRMExpressions struct {
	Preset json.RawMessage `json:"preset"`
	Custom json.RawMessage `json:"custom"`
}

type rawVRMExpression struct {
	IsBinary              json.RawMessage   `json:"isBinary"`
	OverrideBlink         json.RawMessage   `json:"overrideBlink"`
	OverrideLookAt        json.RawMessage   `json:"overrideLookAt"`
	OverrideMouth         json.RawMessage   `json:"overrideMouth"`
	MorphTargetBinds      []json.RawMessage `json:"morphTargetBinds"`
	MaterialColorBinds    []json.RawMessage `json:"materialColorBinds"`
	TextureTransformBinds []json.RawMessage `json:"textureTransformBinds"`
}

type rawVRMMorphTargetBind struct {
	Node   *int     `json:"node"`
	Index  *int     `json:"index"`
	Weight *float32 `json:"weight"`
}

type rawVRMMaterialColorBind struct {
	Material    *int            `json:"material"`
	Type        json.RawMessage `json:"type"`
	TargetValue json.RawMessage `json:"targetValue"`
}

type rawVRMTextureTransformBind struct {
	Material *int            `json:"material"`
	Scale    json.RawMessage `json:"scale"`
	Offset   json.RawMessage `json:"offset"`
}

type rawVRMLookAt struct {
	OffsetFromHeadBone      json.RawMessage `json:"offsetFromHeadBone"`
	Type                    json.RawMessage `json:"type"`
	RangeMapHorizontalInner json.RawMessage `json:"rangeMapHorizontalInner"`
	RangeMapHorizontalOuter json.RawMessage `json:"rangeMapHorizontalOuter"`
	RangeMapVerticalDown    json.RawMessage `json:"rangeMapVerticalDown"`
	RangeMapVerticalUp      json.RawMessage `json:"rangeMapVerticalUp"`
}

type rawVRMLookAtRangeMap struct {
	InputMaxValue json.RawMessage `json:"inputMaxValue"`
	OutputScale   json.RawMessage `json:"outputScale"`
}

type rawVRMFirstPerson struct {
	MeshAnnotations []json.RawMessage `json:"meshAnnotations"`
}

type rawVRMMeshAnnotation struct {
	Node *int            `json:"node"`
	Type json.RawMessage `json:"type"`
}

// loadVRM parses and validates the root VRMC_vrm extension when present on d.
func (d *Document) loadVRM() error {
	rawExt, ok := d.Extensions[ExtVRMCVRM]
	if !ok {
		return nil
	}
	vrm, err := d.parseVRM(rawExt)
	if err != nil {
		return err
	}
	d.VRM = vrm
	return nil
}

func (d *Document) parseVRM(rawExt json.RawMessage) (*VRM1, error) {
	base := loaderr.Path("extensions", ExtVRMCVRM)
	if !isJSONObject(rawExt) {
		return nil, loaderr.Errorf(base, fixVRMCVRM, "gltf: %s must be a JSON object", ExtVRMCVRM)
	}
	var raw rawVRMCVRM
	if err := json.Unmarshal(rawExt, &raw); err != nil {
		return nil, loaderr.Errorf(base, fixVRMCVRM, "gltf: parse %s: %w", ExtVRMCVRM, err)
	}
	if len(raw.SpecVersion) == 0 || isJSONNull(raw.SpecVersion) {
		return nil, loaderr.Errorf(loaderr.Path(base, "specVersion"), fixVRMCVRM, "gltf: %s missing required specVersion", ExtVRMCVRM)
	}
	var specVersion string
	if err := json.Unmarshal(raw.SpecVersion, &specVersion); err != nil {
		return nil, loaderr.Errorf(loaderr.Path(base, "specVersion"), fixVRMCVRM, "gltf: parse %s specVersion: %w", ExtVRMCVRM, err)
	}
	if specVersion == "" {
		return nil, loaderr.Errorf(loaderr.Path(base, "specVersion"), fixVRMCVRM, "gltf: %s missing required specVersion", ExtVRMCVRM)
	}
	if specVersion != VRMCVRMSpecVersion {
		return nil, loaderr.Errorf(
			loaderr.Path(base, "specVersion"),
			fixVRMCVRM,
			"gltf: unsupported %s specVersion %q (supported: %q)",
			ExtVRMCVRM,
			specVersion,
			VRMCVRMSpecVersion,
		)
	}

	out := &VRM1{
		SpecVersion: specVersion,
	}

	if len(raw.Meta) == 0 || isJSONNull(raw.Meta) {
		return nil, loaderr.Errorf(loaderr.Path(base, "meta"), fixVRMCVRM, "gltf: %s missing required meta", ExtVRMCVRM)
	}
	meta, err := d.parseVRMMeta(raw.Meta, loaderr.Path(base, "meta"))
	if err != nil {
		return nil, err
	}
	out.Meta = meta

	if len(raw.Humanoid) == 0 || isJSONNull(raw.Humanoid) {
		return nil, loaderr.Errorf(loaderr.Path(base, "humanoid"), fixVRMCVRM, "gltf: %s missing required humanoid", ExtVRMCVRM)
	}
	humanoid, err := d.parseVRMHumanoid(raw.Humanoid, loaderr.Path(base, "humanoid"))
	if err != nil {
		return nil, err
	}
	out.Humanoid = humanoid

	if len(raw.Expressions) > 0 && !isJSONNull(raw.Expressions) {
		exprs, err := d.parseVRMExpressions(raw.Expressions, loaderr.Path(base, "expressions"))
		if err != nil {
			return nil, err
		}
		out.Expressions = exprs
	}

	if len(raw.LookAt) > 0 && !isJSONNull(raw.LookAt) {
		la, err := parseVRMLookAt(raw.LookAt, loaderr.Path(base, "lookAt"))
		if err != nil {
			return nil, err
		}
		out.LookAt = la
	}

	if len(raw.FirstPerson) > 0 && !isJSONNull(raw.FirstPerson) {
		fp, err := d.parseVRMFirstPerson(raw.FirstPerson, loaderr.Path(base, "firstPerson"))
		if err != nil {
			return nil, err
		}
		out.FirstPerson = fp
	}

	return out, nil
}

func (d *Document) parseVRMMeta(rawMeta json.RawMessage, metaPath string) (VRMMeta, error) {
	if !isJSONObject(rawMeta) {
		return VRMMeta{}, loaderr.Errorf(metaPath, fixVRMCVRM, "gltf: %s meta must be a JSON object", ExtVRMCVRM)
	}
	var rm rawVRMMeta
	if err := json.Unmarshal(rawMeta, &rm); err != nil {
		return VRMMeta{}, loaderr.Errorf(metaPath, fixVRMCVRM, "gltf: parse %s meta: %w", ExtVRMCVRM, err)
	}

	var out VRMMeta
	var err error

	if out.Name, err = parseVRMString(rm.Name, loaderr.Path(metaPath, "name"), true); err != nil {
		return VRMMeta{}, err
	}
	if out.Version, err = parseVRMString(rm.Version, loaderr.Path(metaPath, "version"), false); err != nil {
		return VRMMeta{}, err
	}
	if out.Authors, err = parseVRMStringSlice(rm.Authors, loaderr.Path(metaPath, "authors")); err != nil {
		return VRMMeta{}, err
	}
	if len(out.Authors) == 0 {
		return VRMMeta{}, loaderr.Errorf(loaderr.Path(metaPath, "authors"), fixVRMCVRM, "gltf: %s meta.authors must contain at least one author", ExtVRMCVRM)
	}
	if out.CopyrightInformation, err = parseVRMString(rm.CopyrightInformation, loaderr.Path(metaPath, "copyrightInformation"), false); err != nil {
		return VRMMeta{}, err
	}
	if out.ContactInformation, err = parseVRMString(rm.ContactInformation, loaderr.Path(metaPath, "contactInformation"), false); err != nil {
		return VRMMeta{}, err
	}
	if out.References, err = parseVRMStringSlice(rm.References, loaderr.Path(metaPath, "references")); err != nil {
		return VRMMeta{}, err
	}
	if out.ThirdPartyLicenses, err = parseVRMString(rm.ThirdPartyLicenses, loaderr.Path(metaPath, "thirdPartyLicenses"), false); err != nil {
		return VRMMeta{}, err
	}
	if len(rm.ThumbnailImage) > 0 && !isJSONNull(rm.ThumbnailImage) {
		var imgIdx int
		if err := json.Unmarshal(rm.ThumbnailImage, &imgIdx); err != nil {
			return VRMMeta{}, loaderr.Errorf(loaderr.Path(metaPath, "thumbnailImage"), fixVRMCVRM, "gltf: parse %s thumbnailImage: %w", ExtVRMCVRM, err)
		}
		if imgIdx < 0 || imgIdx >= len(d.Images) {
			return VRMMeta{}, loaderr.Errorf(loaderr.Path(metaPath, "thumbnailImage"), fixVRMCVRM, "gltf: %s thumbnailImage %d out of range [0, %d)", ExtVRMCVRM, imgIdx, len(d.Images))
		}
		out.ThumbnailImage = &imgIdx
	}
	if out.LicenseURL, err = parseVRMString(rm.LicenseURL, loaderr.Path(metaPath, "licenseUrl"), true); err != nil {
		return VRMMeta{}, err
	}
	if out.AvatarPermission, err = parseVRMEnumString(rm.AvatarPermission, loaderr.Path(metaPath, "avatarPermission"), "onlyAuthor", "onlySeparatelyLicensedPerson", "everyone"); err != nil {
		return VRMMeta{}, err
	}
	if out.AllowExcessivelyViolentUsage, err = parseVRMBool(rm.AllowExcessivelyViolentUsage, loaderr.Path(metaPath, "allowExcessivelyViolentUsage")); err != nil {
		return VRMMeta{}, err
	}
	if out.AllowExcessivelySexualUsage, err = parseVRMBool(rm.AllowExcessivelySexualUsage, loaderr.Path(metaPath, "allowExcessivelySexualUsage")); err != nil {
		return VRMMeta{}, err
	}
	if out.CommercialUsage, err = parseVRMEnumString(rm.CommercialUsage, loaderr.Path(metaPath, "commercialUsage"), "personalNonProfit", "personalProfit", "corporation"); err != nil {
		return VRMMeta{}, err
	}
	if out.AllowPoliticalOrReligiousUsage, err = parseVRMBool(rm.AllowPoliticalOrReligiousUsage, loaderr.Path(metaPath, "allowPoliticalOrReligiousUsage")); err != nil {
		return VRMMeta{}, err
	}
	if out.AllowAntisocialOrHateUsage, err = parseVRMBool(rm.AllowAntisocialOrHateUsage, loaderr.Path(metaPath, "allowAntisocialOrHateUsage")); err != nil {
		return VRMMeta{}, err
	}
	if out.CreditNotation, err = parseVRMEnumString(rm.CreditNotation, loaderr.Path(metaPath, "creditNotation"), "required", "unnecessary"); err != nil {
		return VRMMeta{}, err
	}
	if out.AllowRedistribution, err = parseVRMBool(rm.AllowRedistribution, loaderr.Path(metaPath, "allowRedistribution")); err != nil {
		return VRMMeta{}, err
	}
	if out.Modification, err = parseVRMEnumString(rm.Modification, loaderr.Path(metaPath, "modification"), "prohibited", "allowModification", "allowModificationRedistribution"); err != nil {
		return VRMMeta{}, err
	}
	if out.OtherLicenseURL, err = parseVRMString(rm.OtherLicenseURL, loaderr.Path(metaPath, "otherLicenseUrl"), false); err != nil {
		return VRMMeta{}, err
	}
	return out, nil
}

func (d *Document) parseVRMHumanoid(rawHum json.RawMessage, humPath string) (VRMHumanoid, error) {
	if !isJSONObject(rawHum) {
		return VRMHumanoid{}, loaderr.Errorf(humPath, fixVRMCVRM, "gltf: %s humanoid must be a JSON object", ExtVRMCVRM)
	}
	var rh rawVRMHumanoid
	if err := json.Unmarshal(rawHum, &rh); err != nil {
		return VRMHumanoid{}, loaderr.Errorf(humPath, fixVRMCVRM, "gltf: parse %s humanoid: %w", ExtVRMCVRM, err)
	}
	hbPath := loaderr.Path(humPath, "humanBones")
	if len(rh.HumanBones) == 0 || !isJSONObject(rh.HumanBones) {
		return VRMHumanoid{}, loaderr.Errorf(hbPath, fixVRMCVRM, "gltf: %s humanoid.humanBones must be a JSON object", ExtVRMCVRM)
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(rh.HumanBones, &rawMap); err != nil {
		return VRMHumanoid{}, loaderr.Errorf(hbPath, fixVRMCVRM, "gltf: parse %s humanBones: %w", ExtVRMCVRM, err)
	}
	if len(rawMap) == 0 {
		return VRMHumanoid{}, loaderr.Errorf(hbPath, fixVRMCVRM, "gltf: %s humanoid.humanBones must not be empty", ExtVRMCVRM)
	}
	if len(rawMap) > maxVRMHumanBones {
		return VRMHumanoid{}, loaderr.Errorf(hbPath, fixVRMCVRM, "gltf: %s humanBones has %d entries (limit %d)", ExtVRMCVRM, len(rawMap), maxVRMHumanBones)
	}
	// Every supplied bone name is validated against the 55-bone VRM 1.0 set and must
	// reference a unique valid node. Partial subsets of the 17 spec-required bones are
	// intentionally accepted so minimal avatars and focused unit fixtures load cleanly.

	keys := make([]string, 0, len(rawMap))
	for k := range rawMap {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	bones := make(map[string]VRMHumanBone, len(rawMap))
	usedNodes := make(map[int]string, len(rawMap))
	for _, boneName := range keys {
		bPath := loaderr.Path(hbPath, boneName)
		if !validVRMHumanBones[boneName] {
			return VRMHumanoid{}, loaderr.Errorf(bPath, fixVRMCVRM, "gltf: %s unknown humanoid bone %q", ExtVRMCVRM, boneName)
		}
		rawBone := rawMap[boneName]
		if !isJSONObject(rawBone) {
			return VRMHumanoid{}, loaderr.Errorf(bPath, fixVRMCVRM, "gltf: %s humanBone %q must be a JSON object", ExtVRMCVRM, boneName)
		}
		var rb rawVRMHumanBone
		if err := json.Unmarshal(rawBone, &rb); err != nil {
			return VRMHumanoid{}, loaderr.Errorf(bPath, fixVRMCVRM, "gltf: parse %s humanBone %q: %w", ExtVRMCVRM, boneName, err)
		}
		if rb.Node == nil {
			return VRMHumanoid{}, loaderr.Errorf(loaderr.Path(bPath, "node"), fixVRMCVRM, "gltf: %s humanBone %q missing required node", ExtVRMCVRM, boneName)
		}
		nodeIdx := *rb.Node
		if nodeIdx < 0 || nodeIdx >= len(d.Nodes) {
			return VRMHumanoid{}, loaderr.Errorf(loaderr.Path(bPath, "node"), fixVRMCVRM, "gltf: %s humanBone %q node %d out of range [0, %d)", ExtVRMCVRM, boneName, nodeIdx, len(d.Nodes))
		}
		if prev, dup := usedNodes[nodeIdx]; dup {
			return VRMHumanoid{}, loaderr.Errorf(loaderr.Path(bPath, "node"), fixVRMCVRM, "gltf: %s humanBone %q duplicates node %d already assigned to %q", ExtVRMCVRM, boneName, nodeIdx, prev)
		}
		usedNodes[nodeIdx] = boneName
		bones[boneName] = VRMHumanBone{Node: nodeIdx}
	}

	return VRMHumanoid{HumanBones: bones}, nil
}

func (d *Document) parseVRMExpressions(rawExprs json.RawMessage, exprsPath string) (VRMExpressions, error) {
	if !isJSONObject(rawExprs) {
		return VRMExpressions{}, loaderr.Errorf(exprsPath, fixVRMCVRM, "gltf: %s expressions must be a JSON object", ExtVRMCVRM)
	}
	var re rawVRMExpressions
	if err := json.Unmarshal(rawExprs, &re); err != nil {
		return VRMExpressions{}, loaderr.Errorf(exprsPath, fixVRMCVRM, "gltf: parse %s expressions: %w", ExtVRMCVRM, err)
	}
	var out VRMExpressions
	if len(re.Preset) > 0 && !isJSONNull(re.Preset) {
		preset, err := d.parseVRMExpressionMap(re.Preset, loaderr.Path(exprsPath, "preset"), true)
		if err != nil {
			return VRMExpressions{}, err
		}
		out.Preset = preset
	}
	if len(re.Custom) > 0 && !isJSONNull(re.Custom) {
		custom, err := d.parseVRMExpressionMap(re.Custom, loaderr.Path(exprsPath, "custom"), false)
		if err != nil {
			return VRMExpressions{}, err
		}
		out.Custom = custom
	}
	return out, nil
}

func (d *Document) parseVRMExpressionMap(rawMapData json.RawMessage, mapPath string, presetOnly bool) (map[string]*VRMExpression, error) {
	if !isJSONObject(rawMapData) {
		return nil, loaderr.Errorf(mapPath, fixVRMCVRM, "gltf: %s expressions group must be a JSON object", ExtVRMCVRM)
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(rawMapData, &rawMap); err != nil {
		return nil, loaderr.Errorf(mapPath, fixVRMCVRM, "gltf: parse %s expressions group: %w", ExtVRMCVRM, err)
	}
	if len(rawMap) > maxVRMExpressions {
		return nil, loaderr.Errorf(mapPath, fixVRMCVRM, "gltf: %s expressions group has %d entries (limit %d)", ExtVRMCVRM, len(rawMap), maxVRMExpressions)
	}
	keys := make([]string, 0, len(rawMap))
	for k := range rawMap {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	out := make(map[string]*VRMExpression, len(rawMap))
	for _, name := range keys {
		ePath := loaderr.Path(mapPath, name)
		if name == "" {
			return nil, loaderr.Errorf(ePath, fixVRMCVRM, "gltf: %s expression name must be non-empty", ExtVRMCVRM)
		}
		if presetOnly && !validVRMPresetExpressions[name] {
			return nil, loaderr.Errorf(ePath, fixVRMCVRM, "gltf: %s unknown preset expression %q", ExtVRMCVRM, name)
		}
		if !presetOnly && validVRMPresetExpressions[name] {
			return nil, loaderr.Errorf(ePath, fixVRMCVRM, "gltf: %s custom expression %q collides with a VRM 1.0 preset name", ExtVRMCVRM, name)
		}
		expr, err := d.parseVRMExpression(rawMap[name], ePath)
		if err != nil {
			return nil, err
		}
		out[name] = expr
	}
	return out, nil
}

func (d *Document) parseVRMExpression(rawExpr json.RawMessage, ePath string) (*VRMExpression, error) {
	if !isJSONObject(rawExpr) {
		return nil, loaderr.Errorf(ePath, fixVRMCVRM, "gltf: %s expression must be a JSON object", ExtVRMCVRM)
	}
	var re rawVRMExpression
	if err := json.Unmarshal(rawExpr, &re); err != nil {
		return nil, loaderr.Errorf(ePath, fixVRMCVRM, "gltf: parse %s expression: %w", ExtVRMCVRM, err)
	}
	out := &VRMExpression{
		OverrideBlink:  VRMExpressionOverrideNone,
		OverrideLookAt: VRMExpressionOverrideNone,
		OverrideMouth:  VRMExpressionOverrideNone,
	}
	var err error
	if out.IsBinary, err = parseVRMBool(re.IsBinary, loaderr.Path(ePath, "isBinary")); err != nil {
		return nil, err
	}
	if out.OverrideBlink, err = parseVRMOverrideType(re.OverrideBlink, loaderr.Path(ePath, "overrideBlink")); err != nil {
		return nil, err
	}
	if out.OverrideLookAt, err = parseVRMOverrideType(re.OverrideLookAt, loaderr.Path(ePath, "overrideLookAt")); err != nil {
		return nil, err
	}
	if out.OverrideMouth, err = parseVRMOverrideType(re.OverrideMouth, loaderr.Path(ePath, "overrideMouth")); err != nil {
		return nil, err
	}

	if len(re.MorphTargetBinds) > maxVRMExpressionBinds {
		return nil, loaderr.Errorf(loaderr.Path(ePath, "morphTargetBinds"), fixVRMCVRM, "gltf: %s morphTargetBinds has %d entries (limit %d)", ExtVRMCVRM, len(re.MorphTargetBinds), maxVRMExpressionBinds)
	}
	if len(re.MorphTargetBinds) > 0 {
		out.MorphTargetBinds = make([]VRMMorphTargetBind, len(re.MorphTargetBinds))
		for i, rawBind := range re.MorphTargetBinds {
			bPath := loaderr.Path(ePath, "morphTargetBinds", i)
			if !isJSONObject(rawBind) {
				return nil, loaderr.Errorf(bPath, fixVRMCVRM, "gltf: %s morphTargetBind %d must be a JSON object", ExtVRMCVRM, i)
			}
			var rb rawVRMMorphTargetBind
			if err := json.Unmarshal(rawBind, &rb); err != nil {
				return nil, loaderr.Errorf(bPath, fixVRMCVRM, "gltf: parse %s morphTargetBind %d: %w", ExtVRMCVRM, i, err)
			}
			if rb.Node == nil {
				return nil, loaderr.Errorf(loaderr.Path(bPath, "node"), fixVRMCVRM, "gltf: %s morphTargetBind %d missing required node", ExtVRMCVRM, i)
			}
			nodeIdx := *rb.Node
			if nodeIdx < 0 || nodeIdx >= len(d.Nodes) {
				return nil, loaderr.Errorf(loaderr.Path(bPath, "node"), fixVRMCVRM, "gltf: %s morphTargetBind %d node %d out of range [0, %d)", ExtVRMCVRM, i, nodeIdx, len(d.Nodes))
			}
			meshIdx := d.Nodes[nodeIdx].Mesh
			if meshIdx < 0 || meshIdx >= len(d.Meshes) {
				return nil, loaderr.Errorf(loaderr.Path(bPath, "node"), fixVRMCVRM, "gltf: %s morphTargetBind %d node %d has no mesh", ExtVRMCVRM, i, nodeIdx)
			}
			morphCount := meshMorphTargetCount(&d.Meshes[meshIdx])
			if rb.Index == nil {
				return nil, loaderr.Errorf(loaderr.Path(bPath, "index"), fixVRMCVRM, "gltf: %s morphTargetBind %d missing required index", ExtVRMCVRM, i)
			}
			morphIdx := *rb.Index
			if morphIdx < 0 || morphIdx >= morphCount {
				return nil, loaderr.Errorf(loaderr.Path(bPath, "index"), fixVRMCVRM, "gltf: %s morphTargetBind %d index %d out of range [0, %d)", ExtVRMCVRM, i, morphIdx, morphCount)
			}
			if rb.Weight == nil {
				return nil, loaderr.Errorf(loaderr.Path(bPath, "weight"), fixVRMCVRM, "gltf: %s morphTargetBind %d missing required weight", ExtVRMCVRM, i)
			}
			if !isFiniteF32(*rb.Weight) {
				return nil, loaderr.Errorf(loaderr.Path(bPath, "weight"), fixVRMCVRM, "gltf: %s morphTargetBind %d weight must be finite", ExtVRMCVRM, i)
			}
			out.MorphTargetBinds[i] = VRMMorphTargetBind{
				Node:   nodeIdx,
				Index:  morphIdx,
				Weight: *rb.Weight,
			}
		}
	}

	if len(re.MaterialColorBinds) > maxVRMExpressionBinds {
		return nil, loaderr.Errorf(loaderr.Path(ePath, "materialColorBinds"), fixVRMCVRM, "gltf: %s materialColorBinds has %d entries (limit %d)", ExtVRMCVRM, len(re.MaterialColorBinds), maxVRMExpressionBinds)
	}
	if len(re.MaterialColorBinds) > 0 {
		out.MaterialColorBinds = make([]VRMMaterialColorBind, len(re.MaterialColorBinds))
		for i, rawBind := range re.MaterialColorBinds {
			bPath := loaderr.Path(ePath, "materialColorBinds", i)
			if !isJSONObject(rawBind) {
				return nil, loaderr.Errorf(bPath, fixVRMCVRM, "gltf: %s materialColorBind %d must be a JSON object", ExtVRMCVRM, i)
			}
			var rb rawVRMMaterialColorBind
			if err := json.Unmarshal(rawBind, &rb); err != nil {
				return nil, loaderr.Errorf(bPath, fixVRMCVRM, "gltf: parse %s materialColorBind %d: %w", ExtVRMCVRM, i, err)
			}
			if rb.Material == nil {
				return nil, loaderr.Errorf(loaderr.Path(bPath, "material"), fixVRMCVRM, "gltf: %s materialColorBind %d missing required material", ExtVRMCVRM, i)
			}
			matIdx := *rb.Material
			if matIdx < 0 || matIdx >= len(d.Materials) {
				return nil, loaderr.Errorf(loaderr.Path(bPath, "material"), fixVRMCVRM, "gltf: %s materialColorBind %d material %d out of range [0, %d)", ExtVRMCVRM, i, matIdx, len(d.Materials))
			}
			typeStr, err := parseVRMString(rb.Type, loaderr.Path(bPath, "type"), true)
			if err != nil {
				return nil, err
			}
			colorType := VRMMaterialColorType(typeStr)
			switch colorType {
			case VRMMaterialColorBase, VRMMaterialColorEmission, VRMMaterialColorShade,
				VRMMaterialColorMatcap, VRMMaterialColorRim, VRMMaterialColorOutline:
			default:
				return nil, loaderr.Errorf(loaderr.Path(bPath, "type"), fixVRMCVRM, "gltf: %s materialColorBind %d unknown type %q", ExtVRMCVRM, i, typeStr)
			}
			tv, err := parseVRMFloat4(rb.TargetValue, loaderr.Path(bPath, "targetValue"))
			if err != nil {
				return nil, err
			}
			out.MaterialColorBinds[i] = VRMMaterialColorBind{
				Material:    matIdx,
				Type:        colorType,
				TargetValue: tv,
			}
		}
	}

	if len(re.TextureTransformBinds) > maxVRMExpressionBinds {
		return nil, loaderr.Errorf(loaderr.Path(ePath, "textureTransformBinds"), fixVRMCVRM, "gltf: %s textureTransformBinds has %d entries (limit %d)", ExtVRMCVRM, len(re.TextureTransformBinds), maxVRMExpressionBinds)
	}
	if len(re.TextureTransformBinds) > 0 {
		out.TextureTransformBinds = make([]VRMTextureTransformBind, len(re.TextureTransformBinds))
		for i, rawBind := range re.TextureTransformBinds {
			bPath := loaderr.Path(ePath, "textureTransformBinds", i)
			if !isJSONObject(rawBind) {
				return nil, loaderr.Errorf(bPath, fixVRMCVRM, "gltf: %s textureTransformBind %d must be a JSON object", ExtVRMCVRM, i)
			}
			var rb rawVRMTextureTransformBind
			if err := json.Unmarshal(rawBind, &rb); err != nil {
				return nil, loaderr.Errorf(bPath, fixVRMCVRM, "gltf: parse %s textureTransformBind %d: %w", ExtVRMCVRM, i, err)
			}
			if rb.Material == nil {
				return nil, loaderr.Errorf(loaderr.Path(bPath, "material"), fixVRMCVRM, "gltf: %s textureTransformBind %d missing required material", ExtVRMCVRM, i)
			}
			matIdx := *rb.Material
			if matIdx < 0 || matIdx >= len(d.Materials) {
				return nil, loaderr.Errorf(loaderr.Path(bPath, "material"), fixVRMCVRM, "gltf: %s textureTransformBind %d material %d out of range [0, %d)", ExtVRMCVRM, i, matIdx, len(d.Materials))
			}
			scale := [2]float32{1, 1}
			if len(rb.Scale) > 0 {
				scale, err = parseVRMFloat2(rb.Scale, loaderr.Path(bPath, "scale"))
				if err != nil {
					return nil, err
				}
			}
			offset := [2]float32{0, 0}
			if len(rb.Offset) > 0 {
				offset, err = parseVRMFloat2(rb.Offset, loaderr.Path(bPath, "offset"))
				if err != nil {
					return nil, err
				}
			}
			out.TextureTransformBinds[i] = VRMTextureTransformBind{
				Material: matIdx,
				Scale:    scale,
				Offset:   offset,
			}
		}
	}

	return out, nil
}

func parseVRMLookAt(rawLA json.RawMessage, laPath string) (*VRMLookAt, error) {
	if !isJSONObject(rawLA) {
		return nil, loaderr.Errorf(laPath, fixVRMCVRM, "gltf: %s lookAt must be a JSON object", ExtVRMCVRM)
	}
	var rl rawVRMLookAt
	if err := json.Unmarshal(rawLA, &rl); err != nil {
		return nil, loaderr.Errorf(laPath, fixVRMCVRM, "gltf: parse %s lookAt: %w", ExtVRMCVRM, err)
	}
	out := &VRMLookAt{
		Type: VRMLookAtBone,
	}
	if len(rl.OffsetFromHeadBone) > 0 {
		off, err := parseVRMFloat3(rl.OffsetFromHeadBone, loaderr.Path(laPath, "offsetFromHeadBone"))
		if err != nil {
			return nil, err
		}
		out.OffsetFromHeadBone = off
	}
	if len(rl.Type) > 0 {
		tStr, err := parseVRMString(rl.Type, loaderr.Path(laPath, "type"), true)
		if err != nil {
			return nil, err
		}
		switch VRMLookAtType(tStr) {
		case VRMLookAtBone, VRMLookAtExpression:
			out.Type = VRMLookAtType(tStr)
		default:
			return nil, loaderr.Errorf(loaderr.Path(laPath, "type"), fixVRMCVRM, "gltf: %s lookAt unknown type %q", ExtVRMCVRM, tStr)
		}
	}
	defScale := float32(10)
	if out.Type == VRMLookAtExpression {
		defScale = 1
	}
	var err error
	if out.RangeMapHorizontalInner, err = parseVRMLookAtRangeMap(rl.RangeMapHorizontalInner, loaderr.Path(laPath, "rangeMapHorizontalInner"), defScale); err != nil {
		return nil, err
	}
	if out.RangeMapHorizontalOuter, err = parseVRMLookAtRangeMap(rl.RangeMapHorizontalOuter, loaderr.Path(laPath, "rangeMapHorizontalOuter"), defScale); err != nil {
		return nil, err
	}
	if out.RangeMapVerticalDown, err = parseVRMLookAtRangeMap(rl.RangeMapVerticalDown, loaderr.Path(laPath, "rangeMapVerticalDown"), defScale); err != nil {
		return nil, err
	}
	if out.RangeMapVerticalUp, err = parseVRMLookAtRangeMap(rl.RangeMapVerticalUp, loaderr.Path(laPath, "rangeMapVerticalUp"), defScale); err != nil {
		return nil, err
	}
	return out, nil
}

func parseVRMLookAtRangeMap(rawRM json.RawMessage, rmPath string, defOutputScale float32) (VRMLookAtRangeMap, error) {
	out := VRMLookAtRangeMap{
		InputMaxValue: 90,
		OutputScale:   defOutputScale,
	}
	if len(rawRM) == 0 {
		return out, nil
	}
	if !isJSONObject(rawRM) {
		return VRMLookAtRangeMap{}, loaderr.Errorf(rmPath, fixVRMCVRM, "gltf: %s lookAt rangeMap must be a JSON object", ExtVRMCVRM)
	}
	var r rawVRMLookAtRangeMap
	if err := json.Unmarshal(rawRM, &r); err != nil {
		return VRMLookAtRangeMap{}, loaderr.Errorf(rmPath, fixVRMCVRM, "gltf: parse %s lookAt rangeMap: %w", ExtVRMCVRM, err)
	}
	if len(r.InputMaxValue) > 0 {
		v, err := parseVRMFloat(r.InputMaxValue, loaderr.Path(rmPath, "inputMaxValue"))
		if err != nil {
			return VRMLookAtRangeMap{}, err
		}
		if v < 0 {
			return VRMLookAtRangeMap{}, loaderr.Errorf(loaderr.Path(rmPath, "inputMaxValue"), fixVRMCVRM, "gltf: %s inputMaxValue %g must be >= 0", ExtVRMCVRM, v)
		}
		out.InputMaxValue = v
	}
	if len(r.OutputScale) > 0 {
		v, err := parseVRMFloat(r.OutputScale, loaderr.Path(rmPath, "outputScale"))
		if err != nil {
			return VRMLookAtRangeMap{}, err
		}
		out.OutputScale = v
	}
	return out, nil
}

func (d *Document) parseVRMFirstPerson(rawFP json.RawMessage, fpPath string) (*VRMFirstPerson, error) {
	if !isJSONObject(rawFP) {
		return nil, loaderr.Errorf(fpPath, fixVRMCVRM, "gltf: %s firstPerson must be a JSON object", ExtVRMCVRM)
	}
	var rf rawVRMFirstPerson
	if err := json.Unmarshal(rawFP, &rf); err != nil {
		return nil, loaderr.Errorf(fpPath, fixVRMCVRM, "gltf: parse %s firstPerson: %w", ExtVRMCVRM, err)
	}
	if len(rf.MeshAnnotations) > maxVRMMeshAnnotations {
		return nil, loaderr.Errorf(loaderr.Path(fpPath, "meshAnnotations"), fixVRMCVRM, "gltf: %s firstPerson meshAnnotations has %d entries (limit %d)", ExtVRMCVRM, len(rf.MeshAnnotations), maxVRMMeshAnnotations)
	}
	out := &VRMFirstPerson{}
	if len(rf.MeshAnnotations) > 0 {
		out.MeshAnnotations = make([]VRMMeshAnnotation, len(rf.MeshAnnotations))
		for i, rawAnn := range rf.MeshAnnotations {
			aPath := loaderr.Path(fpPath, "meshAnnotations", i)
			if !isJSONObject(rawAnn) {
				return nil, loaderr.Errorf(aPath, fixVRMCVRM, "gltf: %s meshAnnotation %d must be a JSON object", ExtVRMCVRM, i)
			}
			var ra rawVRMMeshAnnotation
			if err := json.Unmarshal(rawAnn, &ra); err != nil {
				return nil, loaderr.Errorf(aPath, fixVRMCVRM, "gltf: parse %s meshAnnotation %d: %w", ExtVRMCVRM, i, err)
			}
			if ra.Node == nil {
				return nil, loaderr.Errorf(loaderr.Path(aPath, "node"), fixVRMCVRM, "gltf: %s meshAnnotation %d missing required node", ExtVRMCVRM, i)
			}
			nodeIdx := *ra.Node
			if nodeIdx < 0 || nodeIdx >= len(d.Nodes) {
				return nil, loaderr.Errorf(loaderr.Path(aPath, "node"), fixVRMCVRM, "gltf: %s meshAnnotation %d node %d out of range [0, %d)", ExtVRMCVRM, i, nodeIdx, len(d.Nodes))
			}
			tStr, err := parseVRMString(ra.Type, loaderr.Path(aPath, "type"), true)
			if err != nil {
				return nil, err
			}
			fpType := VRMFirstPersonType(tStr)
			switch fpType {
			case VRMFirstPersonAuto, VRMFirstPersonBoth, VRMFirstPersonThirdPersonOnly, VRMFirstPersonFirstPersonOnly:
			default:
				return nil, loaderr.Errorf(loaderr.Path(aPath, "type"), fixVRMCVRM, "gltf: %s meshAnnotation %d unknown type %q", ExtVRMCVRM, i, tStr)
			}
			out.MeshAnnotations[i] = VRMMeshAnnotation{
				Node: nodeIdx,
				Type: fpType,
			}
		}
	}
	return out, nil
}

func meshMorphTargetCount(m *Mesh) int {
	n := len(m.Weights)
	for i := range m.Primitives {
		if len(m.Primitives[i].Targets) > n {
			n = len(m.Primitives[i].Targets)
		}
	}
	return n
}

func parseVRMString(raw json.RawMessage, fieldPath string, required bool) (string, error) {
	if len(raw) == 0 {
		if required {
			return "", loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s missing required string", fieldPath)
		}
		return "", nil
	}
	if isJSONNull(raw) {
		return "", loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s must be a string, not null", fieldPath)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: parse %s: %w", fieldPath, err)
	}
	if required && s == "" {
		return "", loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s must be a non-empty string", fieldPath)
	}
	return s, nil
}

func parseVRMEnumString(raw json.RawMessage, fieldPath string, allowed ...string) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	s, err := parseVRMString(raw, fieldPath, true)
	if err != nil {
		return "", err
	}
	if !slices.Contains(allowed, s) {
		return "", loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s unknown value %q", fieldPath, s)
	}
	return s, nil
}

func parseVRMStringSlice(raw json.RawMessage, fieldPath string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if isJSONNull(raw) {
		return nil, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s must be an array of strings", fieldPath)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: parse %s: %w", fieldPath, err)
	}
	if len(items) > maxVRMMetaListEntries {
		return nil, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s has %d entries (limit %d)", fieldPath, len(items), maxVRMMetaListEntries)
	}
	out := make([]string, len(items))
	for i, item := range items {
		s, err := parseVRMString(item, loaderr.Path(fieldPath, i), false)
		if err != nil {
			return nil, err
		}
		out[i] = s
	}
	return out, nil
}

func parseVRMBool(raw json.RawMessage, fieldPath string) (bool, error) {
	if len(raw) == 0 {
		return false, nil
	}
	if isJSONNull(raw) {
		return false, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s must be a boolean, not null", fieldPath)
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: parse %s: %w", fieldPath, err)
	}
	return b, nil
}

func parseVRMOverrideType(raw json.RawMessage, fieldPath string) (VRMExpressionOverrideType, error) {
	if len(raw) == 0 {
		return VRMExpressionOverrideNone, nil
	}
	s, err := parseVRMString(raw, fieldPath, true)
	if err != nil {
		return "", err
	}
	switch VRMExpressionOverrideType(s) {
	case VRMExpressionOverrideNone, VRMExpressionOverrideBlock, VRMExpressionOverrideBlend:
		return VRMExpressionOverrideType(s), nil
	default:
		return "", loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s unknown override type %q", fieldPath, s)
	}
}

func parseVRMFloat(raw json.RawMessage, fieldPath string) (float32, error) {
	if isJSONNull(raw) {
		return 0, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s must be a finite number", fieldPath)
	}
	var v float32
	if err := json.Unmarshal(raw, &v); err != nil {
		return 0, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: parse %s: %w", fieldPath, err)
	}
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return 0, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s must be finite", fieldPath)
	}
	return v, nil
}

func parseVRMFloat2(raw json.RawMessage, fieldPath string) ([2]float32, error) {
	var vals []*float32
	if isJSONNull(raw) || json.Unmarshal(raw, &vals) != nil || len(vals) != 2 {
		return [2]float32{}, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s must be a 2-element numeric array", fieldPath)
	}
	var out [2]float32
	for i, v := range vals {
		if v == nil || !isFiniteF32(*v) {
			return [2]float32{}, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s[%d] must be a finite number", fieldPath, i)
		}
		out[i] = *v
	}
	return out, nil
}

func parseVRMFloat3(raw json.RawMessage, fieldPath string) ([3]float32, error) {
	var vals []*float32
	if isJSONNull(raw) || json.Unmarshal(raw, &vals) != nil || len(vals) != 3 {
		return [3]float32{}, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s must be a 3-element numeric array", fieldPath)
	}
	var out [3]float32
	for i, v := range vals {
		if v == nil || !isFiniteF32(*v) {
			return [3]float32{}, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s[%d] must be a finite number", fieldPath, i)
		}
		out[i] = *v
	}
	return out, nil
}

func parseVRMFloat4(raw json.RawMessage, fieldPath string) ([4]float32, error) {
	var vals []*float32
	if isJSONNull(raw) || json.Unmarshal(raw, &vals) != nil || len(vals) != 4 {
		return [4]float32{}, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s must be a 4-element numeric array", fieldPath)
	}
	var out [4]float32
	for i, v := range vals {
		if v == nil || !isFiniteF32(*v) {
			return [4]float32{}, loaderr.Errorf(fieldPath, fixVRMCVRM, "gltf: %s[%d] must be a finite number", fieldPath, i)
		}
		out[i] = *v
	}
	return out, nil
}
