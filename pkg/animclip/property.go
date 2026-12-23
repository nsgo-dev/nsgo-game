package animclip

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

// PropertySpriteFrame is the discrete object property that steps a sprite's atlas frame name without interpolation.
const PropertySpriteFrame = "sprite.frame"

// PropertyTint is the object color property that multiplies a sprite's RGBA channels and, in 3D, the RGB base color of every part the object draws.
const PropertyTint = "tint"

// PropertyVisible is the boolean object visibility property (1 visible, 0 hidden).
const PropertyVisible = "visible"

// Built-in 3D material properties keyed per object in animation tracks.
const (
	// PropertyMaterialBaseColor is the sRGB CSS base color of a 3D object's material; its alpha multiplies the material's base alpha.
	PropertyMaterialBaseColor = "material.baseColor"
	// PropertyMaterialOpacity is the 0..1 opacity multiplier of a 3D object's material.
	PropertyMaterialOpacity = "material.opacity"
	// PropertyMaterialMetallic is the 0..1 metallic factor of a 3D object's material.
	PropertyMaterialMetallic = "material.metallic"
	// PropertyMaterialRoughness is the 0..1 perceptual roughness factor of a 3D object's material.
	PropertyMaterialRoughness = "material.roughness"
	// PropertyMaterialEmissive is the sRGB CSS emissive color of a 3D object's material.
	PropertyMaterialEmissive = "material.emissive"
	// PropertyMaterialEmissiveStrength is the non-negative multiplier applied to a 3D object's emissive color.
	PropertyMaterialEmissiveStrength = "material.emissiveStrength"
	// PropertyMaterialUVOffsetX is the horizontal UV offset of a 3D object's material texture coordinates.
	PropertyMaterialUVOffsetX = "material.uvOffsetX"
	// PropertyMaterialUVOffsetY is the vertical UV offset of a 3D object's material texture coordinates.
	PropertyMaterialUVOffsetY = "material.uvOffsetY"
	// PropertyMaterialUVScaleX is the horizontal UV scale of a 3D object's material texture coordinates.
	PropertyMaterialUVScaleX = "material.uvScaleX"
	// PropertyMaterialUVScaleY is the vertical UV scale of a 3D object's material texture coordinates.
	PropertyMaterialUVScaleY = "material.uvScaleY"
	// PropertyMaterialUVRotation is the counter-clockwise UV rotation in radians of a 3D object's material.
	PropertyMaterialUVRotation = "material.uvRotation"
)

// Built-in 3D light properties keyed per object in animation tracks.
const (
	// PropertyLightColor is the sRGB CSS color of a 3D light.
	PropertyLightColor = "light.color"
	// PropertyLightIntensity is the non-negative intensity multiplier of a 3D light.
	PropertyLightIntensity = "light.intensity"
	// PropertyLightRange is the non-negative attenuation range in world units of a point, spot, or area 3D light.
	PropertyLightRange = "light.range"
	// PropertyLightInnerCone is the inner cone half-angle in degrees of a 3D spot light.
	PropertyLightInnerCone = "light.innerCone"
	// PropertyLightOuterCone is the outer cone half-angle in degrees of a 3D spot light.
	PropertyLightOuterCone = "light.outerCone"
)

// Built-in 3D camera lens properties keyed per object in animation tracks.
const (
	// PropertyCameraFOV is the vertical field of view in degrees of a perspective 3D camera.
	PropertyCameraFOV = "camera.fov"
	// PropertyCameraOrthoHeight is the full vertical world height of an orthographic 3D camera.
	PropertyCameraOrthoHeight = "camera.orthoHeight"
	// PropertyCameraNear is the near clip plane distance of a 3D camera.
	PropertyCameraNear = "camera.near"
	// PropertyCameraFar is the far clip plane distance of a 3D camera.
	PropertyCameraFar = "camera.far"
)

// PropertyMorphPrefix is the reserved property prefix for 3D morph target weights ("morph.<targetName>" or "morph.<index>").
const PropertyMorphPrefix = "morph."

// MaxNestedClipDepth caps nested clip recursion depth to prevent runaway nesting chains.
const MaxNestedClipDepth = 16

// Kind is how a keyed value is written to its property.
type Kind uint8

const (
	// KindFloat writes the number as it is, clamped to the property's range.
	KindFloat Kind = iota + 1
	// KindInt rounds the number to the nearest whole number (halves away from zero), clamped to the property's range.
	KindInt
	// KindBool writes true from 0.5 up and false below it; its keys must be 0 or 1.
	KindBool
	// KindFrame writes a discrete atlas frame name onto the object's sprite without interpolation.
	KindFrame
	// KindColor writes an interpolated RGBA color onto an object's tint or a registered FieldColor component field.
	KindColor
)

// String returns the kind's name: "float", "int", "bool", "frame" or "color".
func (k Kind) String() string {
	switch k {
	case KindFloat:
		return "float"
	case KindInt:
		return "int"
	case KindBool:
		return "bool"
	case KindFrame:
		return "frame"
	case KindColor:
		return "color"
	default:
		return "Kind(" + strconv.Itoa(int(k)) + ")"
	}
}

// Property is one property a clip track can key.
type Property struct {
	// Name is the property as a track writes it: an object field such as "x" or "sprite.frame", or "component.field" for a registered component field.
	Name string
	// Component and Field name the registered component field the property is; both are empty for an object field.
	Component, Field string
	// Kind is how a keyed value is written to the property.
	Kind Kind
	// Min and Max are the property's optional inclusive bounds; nil leaves that side open.
	Min, Max *float64
	// Doc is a one-line description for tools such as the editor.
	Doc string
	// Frames lists the atlas frame names of a KindFrame track in key order while NewPlayer binds a clip, so a Binder can validate them up front and map each keyed index through Property.Frame. It is nil on properties returned by Lookup or Properties.
	Frames []string
	// bindMeta is populated transiently by NewPlayer while calling Binder so built-in binders (BindDoc, BindScene, BindScreen) can provide live property readers and self-target identity without changing the Binder signature.
	bindMeta *bindMetadata
}

type bindMetadata struct {
	reg      *sceneformat.ComponentRegistry
	selfID   string
	read     func() (float64, bool)
	snapshot func() (restore func(), ok bool)
}

// IsComponent reports whether the property is a registered component field rather than an object field.
func (p Property) IsComponent() bool { return p.Component != "" }

// IsFrame reports whether the property keys discrete atlas frame names rather than numbers.
func (p Property) IsFrame() bool { return p.Kind == KindFrame }

// IsColor reports whether the property keys RGBA colors rather than numbers or frames.
func (p Property) IsColor() bool { return p.Kind == KindColor }

// IsMaterial reports whether the property is one of the built-in 3D material properties ("material.*").
func (p Property) IsMaterial() bool {
	return !p.IsComponent() && strings.HasPrefix(p.Name, "material.")
}

// IsLight reports whether the property is one of the built-in 3D light properties ("light.*").
func (p Property) IsLight() bool {
	return !p.IsComponent() && strings.HasPrefix(p.Name, "light.")
}

// IsCamera reports whether the property is one of the built-in 3D camera properties ("camera.*").
func (p Property) IsCamera() bool {
	return !p.IsComponent() && strings.HasPrefix(p.Name, "camera.")
}

// IsMorph reports whether the property targets a 3D morph target weight ("morph.*").
func (p Property) IsMorph() bool {
	return !p.IsComponent() && strings.HasPrefix(p.Name, PropertyMorphPrefix)
}

// SetBindReader registers live read and baseline-snapshot hooks on p while
// NewPlayer is invoking a Binder (when p carries binding metadata). Outside
// binding it is a no-op. Binders in external packages (such as
// scenemodel.BindAnimClip) call this so resource.Track.Capture,
// Player.CaptureBaseline, and Player.RestoreBaseline work automatically without
// changing the Binder signature.
func (p Property) SetBindReader(selfID string, read func() (float64, bool), snapshot func() (func(), bool)) {
	if p.bindMeta == nil {
		return
	}
	if selfID != "" {
		p.bindMeta.selfID = selfID
	}
	p.bindMeta.read = read
	p.bindMeta.snapshot = snapshot
}

// BindRegistry returns the *sceneformat.ComponentRegistry active while
// NewPlayer is invoking a Binder, or nil outside binding.
func (p Property) BindRegistry() *sceneformat.ComponentRegistry {
	if p.bindMeta == nil {
		return nil
	}
	return p.bindMeta.reg
}

// ColorValue packs a 32-bit RGBA core.Color into a lossless float64 for Binder callbacks.
func ColorValue(c core.Color) float64 { return float64(uint32(c)) }

// FormatColor formats a core.Color canonically as "#rrggbb" when opaque or "#rrggbbaa" otherwise.
func FormatColor(c core.Color) string {
	r := uint8((c >> 24) & 0xff)
	g := uint8((c >> 16) & 0xff)
	b := uint8((c >> 8) & 0xff)
	a := uint8(c & 0xff)
	if a == 0xff {
		return fmt.Sprintf("#%02x%02x%02x", r, g, b)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", r, g, b, a)
}

// Color unpacks a float64 value delivered by NewPlayer on a KindColor track back to its core.Color, or 0 when p is not KindColor or v is NaN.
func (p Property) Color(v float64) core.Color {
	if p.Kind != KindColor || math.IsNaN(v) || v <= 0 {
		return 0
	}
	if v >= float64(math.MaxUint32) {
		return core.Color(math.MaxUint32)
	}
	return core.Color(uint32(math.Round(v)))
}

// Frame maps a keyed index value from NewPlayer to its frame name in p.Frames, or "" when p is not a KindFrame track or v is out of range.
func (p Property) Frame(v float64) string {
	if p.Kind != KindFrame || len(p.Frames) == 0 || math.IsNaN(v) {
		return ""
	}
	idx := int(p.Convert(v))
	if idx < 0 || idx >= len(p.Frames) {
		return ""
	}
	return p.Frames[idx]
}

// objectProperties are the ObjectDoc fields a clip can key, in the order tools list them. Z is left out: it orders the sprite batches Build groups, which playback does not regroup.
var objectProperties = []Property{
	{Name: "x", Kind: KindFloat, Doc: "Horizontal position in the layer's space."},
	{Name: "y", Kind: KindFloat, Doc: "Vertical position in the layer's space."},
	{Name: "rotation", Kind: KindFloat, Doc: "Clockwise rotation in radians about the origin."},
	{Name: "scaleX", Kind: KindFloat, Doc: "Horizontal scale about the origin; negative mirrors."},
	{Name: "scaleY", Kind: KindFloat, Doc: "Vertical scale about the origin; negative mirrors."},
	{Name: "alpha", Kind: KindFloat, Min: ptr(0), Max: ptr(1), Doc: "Opacity from 0 to 1."},
	{Name: PropertyTint, Kind: KindColor, Doc: "Tint color multiplying a sprite's RGBA channels, or a 3D object's base color (RGB only); empty is untinted."},
	{Name: "originX", Kind: KindFloat, Doc: "Pivot's horizontal offset inside the sprite's frame."},
	{Name: "originY", Kind: KindFloat, Doc: "Pivot's vertical offset inside the sprite's frame."},
	{Name: "flipX", Kind: KindBool, Doc: "Mirrors the sprite horizontally."},
	{Name: "flipY", Kind: KindBool, Doc: "Mirrors the sprite vertically."},
	{Name: PropertyVisible, Kind: KindBool, Doc: "Whether the object and its subtree are visible (1) or hidden (0)."},
	{Name: PropertySpriteFrame, Kind: KindFrame, Doc: "Atlas frame name the object's sprite draws, stepping discretely without interpolation."},
	{Name: "posZ", Kind: KindFloat, Doc: "3D depth position."},
	{Name: "rotX", Kind: KindFloat, Doc: "3D rotation in radians about the X axis."},
	{Name: "rotY", Kind: KindFloat, Doc: "3D rotation in radians about the Y axis."},
	{Name: "rotZ", Kind: KindFloat, Doc: "3D rotation in radians about the Z axis."},
	{Name: "scaleZ", Kind: KindFloat, Doc: "3D scale along the Z axis."},
	{Name: PropertyMaterialBaseColor, Kind: KindColor, Doc: "3D material base color (sRGB CSS color); its alpha multiplies the base alpha."},
	{Name: PropertyMaterialOpacity, Kind: KindFloat, Min: ptr(0), Max: ptr(1), Doc: "3D material opacity multiplier from 0 to 1."},
	{Name: PropertyMaterialMetallic, Kind: KindFloat, Min: ptr(0), Max: ptr(1), Doc: "3D material metallic factor from 0 to 1."},
	{Name: PropertyMaterialRoughness, Kind: KindFloat, Min: ptr(0), Max: ptr(1), Doc: "3D material perceptual roughness from 0 to 1."},
	{Name: PropertyMaterialEmissive, Kind: KindColor, Doc: "3D material emissive color (sRGB CSS color)."},
	{Name: PropertyMaterialEmissiveStrength, Kind: KindFloat, Min: ptr(0), Doc: "3D material emissive strength multiplier, 0 or more."},
	{Name: PropertyMaterialUVOffsetX, Kind: KindFloat, Doc: "3D material horizontal UV offset."},
	{Name: PropertyMaterialUVOffsetY, Kind: KindFloat, Doc: "3D material vertical UV offset."},
	{Name: PropertyMaterialUVScaleX, Kind: KindFloat, Doc: "3D material horizontal UV scale."},
	{Name: PropertyMaterialUVScaleY, Kind: KindFloat, Doc: "3D material vertical UV scale."},
	{Name: PropertyMaterialUVRotation, Kind: KindFloat, Doc: "3D material counter-clockwise UV rotation in radians."},
	{Name: PropertyLightColor, Kind: KindColor, Doc: "3D light color (sRGB CSS color)."},
	{Name: PropertyLightIntensity, Kind: KindFloat, Min: ptr(0), Doc: "3D light intensity multiplier, 0 or more."},
	{Name: PropertyLightRange, Kind: KindFloat, Min: ptr(0), Doc: "3D point, spot, or area light attenuation range in world units, 0 or more."},
	{Name: PropertyLightInnerCone, Kind: KindFloat, Min: ptr(0), Max: ptr(90), Doc: "3D spot light inner cone half-angle in degrees, 0 to 90."},
	{Name: PropertyLightOuterCone, Kind: KindFloat, Min: ptr(0.001), Max: ptr(90), Doc: "3D spot light outer cone half-angle in degrees, above 0 up to 90."},
	{Name: PropertyCameraFOV, Kind: KindFloat, Min: ptr(0.001), Max: ptr(179.999), Doc: "3D perspective camera vertical field of view in degrees, between 0 and 180."},
	{Name: PropertyCameraOrthoHeight, Kind: KindFloat, Min: ptr(0.001), Doc: "3D orthographic camera full vertical world height, above 0."},
	{Name: PropertyCameraNear, Kind: KindFloat, Doc: "3D camera near clip plane distance."},
	{Name: PropertyCameraFar, Kind: KindFloat, Doc: "3D camera far clip plane distance."},
}

func ptr(v float64) *float64 { return &v }

// ObjectProperties returns the object fields a clip can key, in the order tools list them.
func ObjectProperties() []Property {
	out := make([]Property, len(objectProperties))
	for i, p := range objectProperties {
		out[i] = cloneProperty(p)
	}
	return out
}

// Properties returns every property a clip can key with reg: the object fields, then each registered component's numeric and bool fields, components by name and fields in declaration order. A nil reg returns the object fields only.
func Properties(reg *sceneformat.ComponentRegistry) []Property {
	out := ObjectProperties()
	for _, t := range reg.Types() {
		for _, f := range t.Fields {
			if p, ok := componentProperty(t.Name, f); ok {
				out = append(out, p)
			}
		}
	}
	return out
}

// Lookup resolves the property name a track writes. Built-in object properties (including "sprite.frame" and the "material.*" 3D surface properties) resolve without a registry, except that a built-in "light.*" or "camera.*" name resolves to the field of a component registered in reg as "light" or "camera" when that component has the field; any other "component.field" is a field of a component registered in reg, split at the first dot. It fails for an unknown object field, a component property without a registry, an unregistered component or field, and a string component field.
func Lookup(reg *sceneformat.ComponentRegistry, name string) (Property, error) {
	for _, p := range objectProperties {
		if p.Name != name {
			continue
		}
		// The 3D light and camera properties came after component fields could already be named light.<field> and camera.<field>, so a registered light or camera component with that field keeps its tracks.
		if p.IsLight() || p.IsCamera() {
			if cp, ok := registeredComponentProperty(reg, name); ok {
				return cp, nil
			}
		}
		return cloneProperty(p), nil
	}
	if target, ok := strings.CutPrefix(name, PropertyMorphPrefix); ok {
		if strings.TrimSpace(target) == "" {
			return Property{}, fmt.Errorf("animclip: property %q must name a morph target after %q", name, PropertyMorphPrefix)
		}
		if reg != nil {
			if _, collides := reg.Lookup("morph"); collides {
				return Property{}, fmt.Errorf("animclip: property %q collides with registered component %q; the %q prefix is reserved for morph targets", name, "morph", PropertyMorphPrefix)
			}
		}
		return Property{Name: name, Kind: KindFloat, Doc: "Morph target weight."}, nil
	}
	comp, field, isComp := strings.Cut(name, ".")
	if !isComp {
		names := make([]string, len(objectProperties))
		for i, p := range objectProperties {
			names[i] = p.Name
		}
		return Property{}, fmt.Errorf("animclip: property %q is not an object property (%s) or a component field written component.field", name, strings.Join(names, ", "))
	}
	if reg == nil {
		return Property{}, fmt.Errorf("animclip: property %q is a component field, which needs a component registry", name)
	}
	t, ok := reg.Lookup(comp)
	if !ok {
		return Property{}, fmt.Errorf("animclip: property %q: component type %q is not registered", name, comp)
	}
	f, ok := t.Field(field)
	if !ok {
		return Property{}, fmt.Errorf("animclip: property %q: component %q has no field %q (registered: %s)", name, comp, field, strings.Join(t.FieldNames(), ", "))
	}
	p, ok := componentProperty(comp, f)
	if !ok {
		return Property{}, fmt.Errorf("animclip: property %q is a %v field, which cannot be keyed", name, f.Kind)
	}
	return p, nil
}

// registeredComponentProperty resolves name as a component.field property when reg registers that component with that keyable field.
func registeredComponentProperty(reg *sceneformat.ComponentRegistry, name string) (Property, bool) {
	comp, field, ok := strings.Cut(name, ".")
	if !ok || reg == nil {
		return Property{}, false
	}
	t, ok := reg.Lookup(comp)
	if !ok {
		return Property{}, false
	}
	f, ok := t.Field(field)
	if !ok {
		return Property{}, false
	}
	return componentProperty(comp, f)
}

func componentProperty(component string, f sceneformat.Field) (Property, bool) {
	var k Kind
	switch f.Kind {
	case sceneformat.FieldFloat:
		k = KindFloat
	case sceneformat.FieldInt:
		k = KindInt
	case sceneformat.FieldBool:
		k = KindBool
	case sceneformat.FieldColor:
		k = KindColor
	default:
		return Property{}, false
	}
	p := Property{Name: component + "." + f.Name, Component: component, Field: f.Name, Kind: k, Doc: f.Doc}
	if f.Min != nil {
		p.Min = ptr(*f.Min)
	}
	if f.Max != nil {
		p.Max = ptr(*f.Max)
	}
	return p, true
}

func cloneProperty(p Property) Property {
	if p.Min != nil {
		p.Min = ptr(*p.Min)
	}
	if p.Max != nil {
		p.Max = ptr(*p.Max)
	}
	if p.Frames != nil {
		p.Frames = slices.Clone(p.Frames)
	}
	p.bindMeta = nil
	return p
}

// Convert returns v as the property takes it: rounded for KindInt, 0 or 1 for KindBool, clamped index for KindFrame, and clamped to the range. NaN is returned unchanged.
func (p Property) Convert(v float64) float64 {
	if math.IsNaN(v) {
		return v
	}
	switch p.Kind {
	case KindInt:
		v = math.Round(v)
	case KindBool:
		if v >= 0.5 {
			return 1
		}
		return 0
	case KindFrame:
		if len(p.Frames) == 0 {
			return 0
		}
		v = math.Round(v)
		if v < 0 {
			return 0
		}
		if last := float64(len(p.Frames) - 1); v > last {
			return last
		}
		return v
	case KindColor:
		v = math.Round(v)
		if v < 0 {
			return 0
		}
		if v > float64(math.MaxUint32) {
			return float64(math.MaxUint32)
		}
		return v
	}
	if p.Min != nil && v < *p.Min {
		v = *p.Min
	}
	if p.Max != nil && v > *p.Max {
		v = *p.Max
	}
	return v
}

// CheckValue reports why v cannot be a key of the property: it is not finite, a frame or color property keyed with a number, a bool key other than 0 or 1, a fractional int key or one a Go int cannot hold, or outside the range.
func (p Property) CheckValue(v float64) error {
	if p.Kind == KindFrame {
		return fmt.Errorf("animclip: property %q takes frame names, not numbers", p.Name)
	}
	if p.Kind == KindColor {
		return fmt.Errorf("animclip: property %q takes colors, not numbers", p.Name)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("animclip: property %q key %v must be finite", p.Name, v)
	}
	switch p.Kind {
	case KindBool:
		if v != 0 && v != 1 {
			return fmt.Errorf("animclip: property %q is a bool and its keys must be 0 or 1, got %v", p.Name, v)
		}
	case KindInt:
		if v != math.Trunc(v) {
			return fmt.Errorf("animclip: property %q is an int and its keys must be whole numbers, got %v", p.Name, v)
		}
		// float64(math.MinInt) is exact, and -float64(math.MinInt) is the first whole number past math.MaxInt, so the key converts to a Go int the same way on every platform.
		if v < float64(math.MinInt) || v >= -float64(math.MinInt) {
			return fmt.Errorf("animclip: property %q is an int and its key %v is outside the range a Go int holds", p.Name, v)
		}
	}
	if p.Min != nil && v < *p.Min {
		return fmt.Errorf("animclip: property %q key %v is below the minimum %v", p.Name, v, *p.Min)
	}
	if p.Max != nil && v > *p.Max {
		return fmt.Errorf("animclip: property %q key %v is above the maximum %v", p.Name, v, *p.Max)
	}
	return nil
}

// CheckFrame reports why frame cannot be a key of a KindFrame property.
func (p Property) CheckFrame(frame string) error {
	if p.Kind != KindFrame {
		return fmt.Errorf("animclip: property %q takes numbers, not frame names", p.Name)
	}
	if frame == "" {
		return fmt.Errorf("animclip: property %q frame name must not be empty", p.Name)
	}
	return nil
}

// GetFrame returns the sprite frame name on o for a KindFrame property.
func (p Property) GetFrame(o *sceneformat.ObjectDoc) (string, error) {
	if o == nil {
		return "", errors.New("animclip: nil object")
	}
	if p.Kind != KindFrame {
		return "", fmt.Errorf("animclip: property %q is not a sprite frame property", p.Name)
	}
	if o.Sprite == nil {
		return "", fmt.Errorf("animclip: object %q has no sprite", o.ID)
	}
	return o.Sprite.Frame, nil
}

// SetFrame writes frame onto o's sprite when p is a KindFrame property and o has a sprite.
func (p Property) SetFrame(o *sceneformat.ObjectDoc, frame string) {
	if o == nil || p.Kind != KindFrame || o.Sprite == nil || frame == "" {
		return
	}
	o.Sprite.Frame = frame
}

// CheckColor reports why color cannot be a key of a KindColor property.
func (p Property) CheckColor(color string) error {
	if p.Kind != KindColor {
		return fmt.Errorf("animclip: property %q takes numbers, not colors", p.Name)
	}
	if _, err := csscolor.Parse(color); err != nil {
		return fmt.Errorf("animclip: property %q color %q: %w", p.Name, color, err)
	}
	return nil
}

// GetColor returns the CSS color string on o for a KindColor property (object tint or a registered FieldColor component field).
func (p Property) GetColor(o *sceneformat.ObjectDoc, reg *sceneformat.ComponentRegistry) (string, error) {
	if o == nil {
		return "", errors.New("animclip: nil object")
	}
	if p.Kind != KindColor {
		return "", fmt.Errorf("animclip: property %q is not a color property", p.Name)
	}
	if p.IsComponent() {
		var data map[string]any
		if raw, ok := o.Components[p.Component]; ok {
			m, ok := raw.(map[string]any)
			if !ok {
				return "", fmt.Errorf("animclip: object %q component %q is not a mapping of fields", o.ID, p.Component)
			}
			data = m
		}
		if reg == nil {
			return "", fmt.Errorf("animclip: property %q is a component field, which needs a component registry", p.Name)
		}
		resolved, err := reg.Resolve(p.Component, data)
		if err != nil {
			return "", err
		}
		s, ok := resolved[p.Field].(string)
		if !ok {
			return "", fmt.Errorf("animclip: property %q holds %T, not a color string", p.Name, resolved[p.Field])
		}
		return s, nil
	}
	if p.Name == PropertyTint {
		return o.Tint, nil
	}
	if p.Name == PropertyLightColor {
		if o.Light == nil {
			return "", fmt.Errorf("animclip: property %q: object %q has no 3D light", p.Name, o.ID)
		}
		return o.Light.EffectiveColor(), nil
	}
	if p.IsMaterial() {
		return "", fmt.Errorf("animclip: property %q is a 3D material property and cannot be read from a scene object document", p.Name)
	}
	return "", fmt.Errorf("animclip: unknown color property %q", p.Name)
}

// SetColor writes c onto o's tint, 3D light color, or FieldColor component field when p is a KindColor property.
func (p Property) SetColor(o *sceneformat.ObjectDoc, c core.Color) {
	if o == nil || p.Kind != KindColor {
		return
	}
	formatted := FormatColor(c)
	if p.IsComponent() {
		if o.Components == nil {
			o.Components = make(map[string]any)
		}
		m, ok := o.Components[p.Component].(map[string]any)
		if !ok {
			m = make(map[string]any)
			o.Components[p.Component] = m
		}
		m[p.Field] = formatted
		return
	}
	switch p.Name {
	case PropertyTint:
		o.Tint = formatted
	case PropertyLightColor:
		if o.Light != nil {
			// The animated CSS color replaces a full-precision ColorLinear, which would otherwise take precedence and hide the animation.
			o.Light.Color = formatted
			o.Light.ColorLinear = nil
		}
	}
}

// Get returns the property's value on o as a number: an object field's value (1 for an unset scale or alpha), or a component field's value with reg's default when o leaves it unset. A bool reads as 0 or 1.
func (p Property) Get(o *sceneformat.ObjectDoc, reg *sceneformat.ComponentRegistry) (float64, error) {
	if o == nil {
		return 0, errors.New("animclip: nil object")
	}
	if p.Kind == KindFrame {
		return 0, fmt.Errorf("animclip: property %q holds a frame name, not a number", p.Name)
	}
	if p.Kind == KindColor {
		return 0, fmt.Errorf("animclip: property %q holds a color, not a number", p.Name)
	}
	if p.IsComponent() {
		var data map[string]any
		if raw, ok := o.Components[p.Component]; ok {
			m, ok := raw.(map[string]any)
			if !ok {
				return 0, fmt.Errorf("animclip: object %q component %q is not a mapping of fields", o.ID, p.Component)
			}
			data = m
		}
		if reg == nil {
			return 0, fmt.Errorf("animclip: property %q is a component field, which needs a component registry", p.Name)
		}
		resolved, err := reg.Resolve(p.Component, data)
		if err != nil {
			return 0, err
		}
		switch v := resolved[p.Field].(type) {
		case float64:
			return v, nil
		case int:
			return float64(v), nil
		case bool:
			return boolNumber(v), nil
		default:
			return 0, fmt.Errorf("animclip: property %q holds %T, not a number", p.Name, v)
		}
	}
	if target, ok := strings.CutPrefix(p.Name, PropertyMorphPrefix); ok {
		return float64(o.MorphWeights[target]), nil
	}
	switch p.Name {
	case "x":
		return float64(o.X), nil
	case "y":
		return float64(o.Y), nil
	case "rotation":
		return float64(o.Rotation), nil
	case "scaleX":
		return float64(o.EffectiveScaleX()), nil
	case "scaleY":
		return float64(o.EffectiveScaleY()), nil
	case "alpha":
		return float64(o.EffectiveAlpha()), nil
	case "originX":
		return float64(o.OriginX), nil
	case "originY":
		return float64(o.OriginY), nil
	case "flipX":
		return boolNumber(o.FlipX), nil
	case "flipY":
		return boolNumber(o.FlipY), nil
	case PropertyVisible:
		return boolNumber(o.IsVisible()), nil
	case "posZ":
		return float64(o.PosZ), nil
	case "rotX":
		return float64(o.RotX), nil
	case "rotY":
		return float64(o.RotY), nil
	case "rotZ":
		return float64(o.RotZ), nil
	case "scaleZ":
		return float64(o.EffectiveScaleZ()), nil
	case PropertyLightIntensity:
		if o.Light == nil {
			return 0, fmt.Errorf("animclip: property %q: object %q has no 3D light", p.Name, o.ID)
		}
		return float64(o.Light.EffectiveIntensity()), nil
	case PropertyLightRange:
		if o.Light == nil {
			return 0, fmt.Errorf("animclip: property %q: object %q has no 3D light", p.Name, o.ID)
		}
		return float64(o.Light.Range), nil
	case PropertyLightInnerCone:
		if o.Light == nil {
			return 0, fmt.Errorf("animclip: property %q: object %q has no 3D light", p.Name, o.ID)
		}
		return float64(o.Light.InnerCone), nil
	case PropertyLightOuterCone:
		if o.Light == nil {
			return 0, fmt.Errorf("animclip: property %q: object %q has no 3D light", p.Name, o.ID)
		}
		return float64(o.Light.EffectiveOuterCone()), nil
	case PropertyCameraFOV:
		if o.Camera == nil {
			return 0, fmt.Errorf("animclip: property %q: object %q has no 3D camera", p.Name, o.ID)
		}
		return float64(o.Camera.EffectiveFOV()), nil
	case PropertyCameraOrthoHeight:
		if o.Camera == nil {
			return 0, fmt.Errorf("animclip: property %q: object %q has no 3D camera", p.Name, o.ID)
		}
		return float64(o.Camera.EffectiveOrthoHeight()), nil
	case PropertyCameraNear:
		if o.Camera == nil {
			return 0, fmt.Errorf("animclip: property %q: object %q has no 3D camera", p.Name, o.ID)
		}
		return float64(o.Camera.EffectiveNear()), nil
	case PropertyCameraFar:
		if o.Camera == nil {
			return 0, fmt.Errorf("animclip: property %q: object %q has no 3D camera", p.Name, o.ID)
		}
		return float64(o.Camera.EffectiveFar()), nil
	}
	if p.IsMaterial() {
		return 0, fmt.Errorf("animclip: property %q is a 3D material property and cannot be read from a scene object document", p.Name)
	}
	return 0, fmt.Errorf("animclip: unknown object property %q", p.Name)
}

// Set writes v to the property on o after Convert: a float32 object field, a bool flip, or a component field stored as float64, int or bool, creating the component's mapping when o has none. A NaN v writes nothing.
func (p Property) Set(o *sceneformat.ObjectDoc, v float64) {
	if o == nil || math.IsNaN(v) {
		return
	}
	if p.Kind == KindFrame {
		p.SetFrame(o, p.Frame(v))
		return
	}
	if p.Kind == KindColor {
		p.SetColor(o, p.Color(v))
		return
	}
	v = p.Convert(v)
	if p.IsComponent() {
		if o.Components == nil {
			o.Components = make(map[string]any)
		}
		m, ok := o.Components[p.Component].(map[string]any)
		if !ok {
			m = make(map[string]any)
			o.Components[p.Component] = m
		}
		switch p.Kind {
		case KindInt:
			m[p.Field] = int(v)
		case KindBool:
			m[p.Field] = v == 1
		default:
			m[p.Field] = v
		}
		return
	}
	if target, ok := strings.CutPrefix(p.Name, PropertyMorphPrefix); ok {
		if o.MorphWeights == nil {
			o.MorphWeights = make(map[string]float32)
		}
		o.MorphWeights[target] = float32(v)
		return
	}
	f := float32(v)
	switch p.Name {
	case "x":
		o.X = f
	case "y":
		o.Y = f
	case "rotation":
		o.Rotation = f
	case "scaleX":
		o.ScaleX = &f
	case "scaleY":
		o.ScaleY = &f
	case "alpha":
		o.Alpha = &f
	case "originX":
		o.OriginX = f
	case "originY":
		o.OriginY = f
	case "flipX":
		o.FlipX = v == 1
	case "flipY":
		o.FlipY = v == 1
	case PropertyVisible:
		b := v == 1
		o.Visible = &b
	case "posZ":
		o.PosZ = f
	case "rotX":
		o.RotX = f
	case "rotY":
		o.RotY = f
	case "rotZ":
		o.RotZ = f
	case "scaleZ":
		o.ScaleZ = &f
	case PropertyLightIntensity:
		if o.Light != nil {
			val := max(f, 0)
			o.Light.Intensity = &val
		}
	case PropertyLightRange:
		if o.Light != nil && o.Light.Kind != sceneformat.LightDirectional {
			o.Light.Range = max(f, 0)
		}
	case PropertyLightInnerCone:
		if o.Light != nil && o.Light.Kind == sceneformat.LightSpot {
			o.Light.InnerCone = min(max(f, 0), math.Nextafter32(90, 0))
		}
	case PropertyLightOuterCone:
		if o.Light != nil && o.Light.Kind == sceneformat.LightSpot {
			val := min(max(f, 0.001), 90)
			o.Light.OuterCone = &val
		}
	case PropertyCameraFOV:
		if o.Camera != nil && o.Camera.EffectiveProjection() == sceneformat.ProjectionPerspective {
			val := min(max(f, 0.001), 179.999)
			o.Camera.FOV = &val
			o.Camera.FocalLength = nil
			o.Camera.SensorWidth = nil
			o.Camera.SensorHeight = nil
			o.Camera.SensorFit = ""
		}
	case PropertyCameraOrthoHeight:
		if o.Camera != nil && o.Camera.EffectiveProjection() == sceneformat.ProjectionOrthographic {
			val := max(f, 0.001)
			o.Camera.OrthoHeight = &val
		}
	case PropertyCameraNear:
		if o.Camera != nil {
			val := f
			if o.Camera.EffectiveProjection() == sceneformat.ProjectionPerspective {
				val = max(val, 0.001)
			}
			o.Camera.Near = &val
		}
	case PropertyCameraFar:
		if o.Camera != nil {
			val := f
			o.Camera.Far = &val
		}
	}
}

func boolNumber(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// LookupProp resolves name from an explicit property slice such as ScreenProperties.
func LookupProp(props []Property, name string) (Property, error) {
	names := make([]string, len(props))
	for i, p := range props {
		if p.Name == name {
			return cloneProperty(p), nil
		}
		names[i] = p.Name
	}
	return Property{}, fmt.Errorf("animclip: property %q is not in property set (%s)", name, strings.Join(names, ", "))
}

// Check checks clip against reg: every track's property must resolve with Lookup, KindFrame tracks must hold valid frame keys, and numeric tracks must hold keys whose values their property can take (CheckValue). The error names the track's target and property.
func Check(clip *resource.Animation, reg *sceneformat.ComponentRegistry) error {
	return checkWith(clip, func(name string) (Property, error) {
		return Lookup(reg, name)
	})
}

// CheckProps checks clip against an explicit property set (such as ScreenProperties): every track's property must exist in props, KindFrame tracks must hold valid frame keys, and numeric tracks must hold keys whose values their property can take (CheckValue).
func CheckProps(clip *resource.Animation, props []Property) error {
	return checkWith(clip, func(name string) (Property, error) {
		return LookupProp(props, name)
	})
}

// CheckClips checks clip (at clipPath, which may be empty for an anonymous root clip) against reg and recursively resolves every nested clip in clip.Clips through clips, refusing missing or invalid clips, cycles (such as A -> A or A -> B -> A), and nesting deeper than MaxNestedClipDepth.
func CheckClips(clip *resource.Animation, clipPath string, reg *sceneformat.ComponentRegistry, clips ClipResolver) error {
	return checkClipsWith(clip, clipPath, func(name string) (Property, error) {
		return Lookup(reg, name)
	}, clips)
}

// CheckClipsProps checks clip (at clipPath) against an explicit property set props and recursively validates nested clips in clip.Clips through clips, refusing cycles and nesting deeper than MaxNestedClipDepth.
func CheckClipsProps(clip *resource.Animation, clipPath string, props []Property, clips ClipResolver) error {
	return checkClipsWith(clip, clipPath, func(name string) (Property, error) {
		return LookupProp(props, name)
	}, clips)
}

func checkClipsWith(clip *resource.Animation, clipPath string, lookup func(name string) (Property, error), clips ClipResolver) error {
	if err := checkWith(clip, lookup); err != nil {
		return err
	}
	if len(clip.Clips) == 0 {
		return nil
	}
	if clips == nil {
		return errors.New("animclip: clip has nested clips, which requires a ClipResolver")
	}
	visiting := make(map[string]bool)
	maxSubDepth := make(map[string]int)
	var stack []string
	if clipPath != "" {
		visiting[clipPath] = true
		stack = append(stack, clipPath)
	}
	var walk func(cur *resource.Animation, depth int) (int, error)
	walk = func(cur *resource.Animation, depth int) (int, error) {
		subMax := 0
		for i, ck := range cur.Clips {
			if visiting[ck.Clip] {
				chain := append(slices.Clone(stack), ck.Clip)
				return 0, fmt.Errorf("animclip: nested clip %d: cycle detected (%s)", i, strings.Join(chain, " -> "))
			}
			if depth+1 > MaxNestedClipDepth {
				return 0, fmt.Errorf("animclip: nested clip %d (%q): nesting depth exceeds maximum %d", i, ck.Clip, MaxNestedClipDepth)
			}
			if h, ok := maxSubDepth[ck.Clip]; ok {
				if depth+1+h > MaxNestedClipDepth {
					return 0, fmt.Errorf("animclip: nested clip %d (%q): nesting depth exceeds maximum %d", i, ck.Clip, MaxNestedClipDepth)
				}
				if h+1 > subMax {
					subMax = h + 1
				}
				continue
			}
			sub, err := clips.Animation(ck.Clip)
			if err != nil {
				return 0, fmt.Errorf("animclip: nested clip %d (%q): %w", i, ck.Clip, err)
			}
			if err := checkWith(sub, lookup); err != nil {
				return 0, fmt.Errorf("animclip: nested clip %d (%q): %w", i, ck.Clip, err)
			}
			visiting[ck.Clip] = true
			stack = append(stack, ck.Clip)
			h, err := walk(sub, depth+1)
			if err != nil {
				return 0, err
			}
			stack = stack[:len(stack)-1]
			delete(visiting, ck.Clip)
			maxSubDepth[ck.Clip] = h
			if h+1 > subMax {
				subMax = h + 1
			}
		}
		return subMax, nil
	}
	_, err := walk(clip, 0)
	return err
}

func checkWith(clip *resource.Animation, lookup func(name string) (Property, error)) error {
	if clip == nil {
		return errors.New("animclip: nil clip")
	}
	if err := clip.Validate(); err != nil {
		return err
	}
	for i := range clip.Tracks {
		tr := &clip.Tracks[i]
		p, err := lookup(tr.Property)
		if err != nil {
			return fmt.Errorf("animclip: track %d (target %q): %s", i, tr.Target, strings.TrimPrefix(err.Error(), "animclip: "))
		}
		switch p.Kind {
		case KindFrame:
			if len(tr.Frames) == 0 {
				return fmt.Errorf("animclip: track %d (target %q): property %q requires frame keys, not numeric keys", i, tr.Target, tr.Property)
			}
			for j, fk := range tr.Frames {
				if err := p.CheckFrame(fk.Frame); err != nil {
					return fmt.Errorf("animclip: track %d (target %q) frame %d: %s", i, tr.Target, j, strings.TrimPrefix(err.Error(), "animclip: "))
				}
			}
		case KindColor:
			if len(tr.Colors) == 0 {
				return fmt.Errorf("animclip: track %d (target %q): property %q requires color keys", i, tr.Target, tr.Property)
			}
			for j, ck := range tr.Colors {
				if err := p.CheckColor(ck.Color); err != nil {
					return fmt.Errorf("animclip: track %d (target %q) color %d: %s", i, tr.Target, j, strings.TrimPrefix(err.Error(), "animclip: "))
				}
			}
		default:
			if len(tr.Frames) > 0 {
				return fmt.Errorf("animclip: track %d (target %q): property %q requires numeric keys, not frame keys", i, tr.Target, tr.Property)
			}
			if len(tr.Colors) > 0 {
				return fmt.Errorf("animclip: track %d (target %q): property %q requires numeric keys, not color keys", i, tr.Target, tr.Property)
			}
			for j, k := range tr.Keys {
				if err := p.CheckValue(KeyValue(k.Value)); err != nil {
					return fmt.Errorf("animclip: track %d (target %q) key %d: %s", i, tr.Target, j, strings.TrimPrefix(err.Error(), "animclip: "))
				}
			}
		}
	}
	return nil
}

// KeyValue widens a key's float32 value or time to float64 by its shortest decimal form, so a key written 0.1 plays as 0.1 rather than 0.10000000149011612.
func KeyValue(v float32) float64 {
	f, err := strconv.ParseFloat(strconv.FormatFloat(float64(v), 'g', -1, 32), 64)
	if err != nil {
		return float64(v)
	}
	return f
}
