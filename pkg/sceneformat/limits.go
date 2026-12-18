package sceneformat

import (
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
)

// TransformLimit is an optional [Min, Max] range clamp on one transform property of an ObjectDoc (ObjectDoc.Limits, ObjectOverride.Limits). Values use the same units and coordinate space as the property: the parent's local space, and radians for rotations. Leaving Min or Max nil leaves that side unbounded.
type TransformLimit struct {
	// Min is the optional lower bound on the transform property, in the property's units and parent local space.
	Min *float32 `yaml:"min,omitempty"`
	// Max is the optional upper bound on the transform property, in the property's units and parent local space.
	Max *float32 `yaml:"max,omitempty"`
}

// Clamp returns v clamped to [Min, Max], leaving unbounded sides unchanged.
func (l TransformLimit) Clamp(v float32) float32 {
	if l.Min != nil && v < *l.Min {
		v = *l.Min
	}
	if l.Max != nil && v > *l.Max {
		v = *l.Max
	}
	return v
}

// Clone returns a deep copy of l with independent Min and Max pointers.
func (l TransformLimit) Clone() TransformLimit {
	return TransformLimit{
		Min: clonePtr(l.Min),
		Max: clonePtr(l.Max),
	}
}

// transformLimitProps lists the scene transform property names accepted in ObjectDoc.Limits and ObjectOverride.Limits, with short schema descriptions.
var transformLimitProps = []struct {
	name string
	desc string
}{
	{"x", "Local X position limit, in the parent's coordinate space."},
	{"y", "Local Y position limit, in the parent's coordinate space."},
	{"posZ", "Local 3D Z position limit, in the parent's coordinate space."},
	{"rotation", "Local 2D clockwise rotation limit, in radians."},
	{"rotX", "Local 3D Euler X rotation limit, in radians."},
	{"rotY", "Local 3D Euler Y rotation limit, in radians."},
	{"rotZ", "Local 3D Euler Z rotation limit, in radians."},
	{"scaleX", "Local X scale limit."},
	{"scaleY", "Local Y scale limit."},
	{"scaleZ", "Local 3D Z scale limit."},
}

// ValidTransformLimitProperty reports whether name is one of the transform properties supported by ObjectDoc.Limits and ObjectOverride.Limits.
func ValidTransformLimitProperty(name string) bool {
	switch name {
	case "x", "y", "posZ", "rotation", "rotX", "rotY", "rotZ", "scaleX", "scaleY", "scaleZ":
		return true
	}
	return false
}

// validateTransformLimits checks that every key of limits names a supported transform property, every bound is finite, and no entry has Min > Max.
func validateTransformLimits(path []string, where string, limits map[string]TransformLimit) error {
	for _, key := range slices.Sorted(maps.Keys(limits)) {
		if !ValidTransformLimitProperty(key) {
			return fieldErr(at(path, key), "sceneformat: %s limits has unknown property %q (want x, y, posZ, rotation, rotX, rotY, rotZ, scaleX, scaleY or scaleZ)", where, key)
		}
		lim := limits[key]
		if lim.Min != nil && !isFinite(*lim.Min) {
			return fieldErr(at(path, key, "min"), "sceneformat: %s limits %q min must be finite", where, key)
		}
		if lim.Max != nil && !isFinite(*lim.Max) {
			return fieldErr(at(path, key, "max"), "sceneformat: %s limits %q max must be finite", where, key)
		}
		if lim.Min != nil && lim.Max != nil && *lim.Min > *lim.Max {
			return fieldErr(at(path, key), "sceneformat: %s limits %q min (%v) exceeds max (%v)", where, key, *lim.Min, *lim.Max)
		}
	}
	return nil
}

// cloneTransformLimits returns a deep copy of src, or nil when src is nil.
func cloneTransformLimits(src map[string]TransformLimit) map[string]TransformLimit {
	if src == nil {
		return nil
	}
	out := make(map[string]TransformLimit, len(src))
	for k, v := range src {
		out[k] = v.Clone()
	}
	return out
}

// mergeTransformLimitsOverride merges src's limit entries over dst key by key, cloning each entry, and keeping dst's untouched keys.
func mergeTransformLimitsOverride(dst, src map[string]TransformLimit) map[string]TransformLimit {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]TransformLimit, len(src))
	}
	for k, v := range src {
		dst[k] = v.Clone()
	}
	return dst
}

// clampLimit clamps v using limits[key] when present.
func clampLimit(limits map[string]TransformLimit, key string, v float32) float32 {
	if lim, ok := limits[key]; ok {
		return lim.Clamp(v)
	}
	return v
}

// clampedTransform2D returns o's local 2D transform components clamped to o.Limits without mutating o.
func (o *ObjectDoc) clampedTransform2D() (x, y, rot, sx, sy float32) {
	x, y, rot = o.X, o.Y, o.Rotation
	sx, sy = o.EffectiveScaleX(), o.EffectiveScaleY()
	if len(o.Limits) == 0 {
		return x, y, rot, sx, sy
	}
	x = clampLimit(o.Limits, "x", x)
	y = clampLimit(o.Limits, "y", y)
	rot = clampLimit(o.Limits, "rotation", rot)
	sx = clampLimit(o.Limits, "scaleX", sx)
	sy = clampLimit(o.Limits, "scaleY", sy)
	return x, y, rot, sx, sy
}

// clampedTransform3D returns o's local 3D transform components clamped to o.Limits without mutating o.
func (o *ObjectDoc) clampedTransform3D() (x, y, z, rx, ry, rz, sx, sy, sz float32) {
	x, y, z = o.X, o.Y, o.PosZ
	rx, ry, rz = o.RotX, o.RotY, o.RotZ
	sx, sy, sz = o.EffectiveScaleX(), o.EffectiveScaleY(), o.EffectiveScaleZ()
	if len(o.Limits) == 0 {
		return x, y, z, rx, ry, rz, sx, sy, sz
	}
	x = clampLimit(o.Limits, "x", x)
	y = clampLimit(o.Limits, "y", y)
	z = clampLimit(o.Limits, "posZ", z)
	rx = clampLimit(o.Limits, "rotX", rx)
	ry = clampLimit(o.Limits, "rotY", ry)
	rz = clampLimit(o.Limits, "rotZ", rz)
	sx = clampLimit(o.Limits, "scaleX", sx)
	sy = clampLimit(o.Limits, "scaleY", sy)
	sz = clampLimit(o.Limits, "scaleZ", sz)
	return x, y, z, rx, ry, rz, sx, sy, sz
}

// ClampLimits clamps o's local transform fields in place to o.Limits and reports whether any field changed. When ScaleX, ScaleY or ScaleZ is nil (defaulting to 1) and its limit clamps 1 to another value, ClampLimits allocates and sets that pointer.
func (o *ObjectDoc) ClampLimits() bool {
	if o == nil || len(o.Limits) == 0 {
		return false
	}
	changed := false
	if lim, ok := o.Limits["x"]; ok {
		if v := lim.Clamp(o.X); v != o.X {
			o.X = v
			changed = true
		}
	}
	if lim, ok := o.Limits["y"]; ok {
		if v := lim.Clamp(o.Y); v != o.Y {
			o.Y = v
			changed = true
		}
	}
	if lim, ok := o.Limits["posZ"]; ok {
		if v := lim.Clamp(o.PosZ); v != o.PosZ {
			o.PosZ = v
			changed = true
		}
	}
	if lim, ok := o.Limits["rotation"]; ok {
		if v := lim.Clamp(o.Rotation); v != o.Rotation {
			o.Rotation = v
			changed = true
		}
	}
	if lim, ok := o.Limits["rotX"]; ok {
		if v := lim.Clamp(o.RotX); v != o.RotX {
			o.RotX = v
			changed = true
		}
	}
	if lim, ok := o.Limits["rotY"]; ok {
		if v := lim.Clamp(o.RotY); v != o.RotY {
			o.RotY = v
			changed = true
		}
	}
	if lim, ok := o.Limits["rotZ"]; ok {
		if v := lim.Clamp(o.RotZ); v != o.RotZ {
			o.RotZ = v
			changed = true
		}
	}
	if lim, ok := o.Limits["scaleX"]; ok {
		cur := o.EffectiveScaleX()
		if v := lim.Clamp(cur); v != cur {
			o.ScaleX = &v
			changed = true
		}
	}
	if lim, ok := o.Limits["scaleY"]; ok {
		cur := o.EffectiveScaleY()
		if v := lim.Clamp(cur); v != cur {
			o.ScaleY = &v
			changed = true
		}
	}
	if lim, ok := o.Limits["scaleZ"]; ok {
		cur := o.EffectiveScaleZ()
		if v := lim.Clamp(cur); v != cur {
			o.ScaleZ = &v
			changed = true
		}
	}
	return changed
}

// TransformLimitsSchema returns the JSON Schema for an ObjectDoc.Limits or ObjectOverride.Limits mapping whose entries reference limitRef (such as "#/definitions/TransformLimit") and refuse unknown property keys.
func TransformLimitsSchema(description, limitRef string) *jsonschema.Schema {
	props := make([]jsonschema.Property, 0, len(transformLimitProps))
	for _, tp := range transformLimitProps {
		props = append(props, jsonschema.Property{
			Name: tp.name,
			Schema: &jsonschema.Schema{
				Description: tp.desc,
				AllOf:       []*jsonschema.Schema{{Ref: limitRef}},
			},
		})
	}
	return &jsonschema.Schema{
		Description:          description,
		Types:                []jsonschema.Type{jsonschema.TypeObject},
		Properties:           props,
		AdditionalProperties: jsonschema.False(),
	}
}
