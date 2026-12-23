package sceneformat

import (
	"maps"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
)

// ShaderParamsDoc holds an object's own values for the uniform parameters of the custom shader materials it draws (ObjectDoc.ShaderParams), keyed by parameter name and grouped by kind as a material file's params block groups them. Textures belong to the material and cannot be set per object. Version 4.
type ShaderParamsDoc struct {
	// Float holds float parameter values.
	Float map[string]float32 `yaml:"float,omitempty"`
	// Vec2 holds vec2 parameter values.
	Vec2 map[string][2]float32 `yaml:"vec2,omitempty"`
	// Vec3 holds vec3 parameter values.
	Vec3 map[string][3]float32 `yaml:"vec3,omitempty"`
	// Vec4 holds vec4 parameter values.
	Vec4 map[string][4]float32 `yaml:"vec4,omitempty"`
	// Color holds color parameter values as CSS colors parsed with core.ParseColor, such as "#ff4040".
	Color map[string]string `yaml:"color,omitempty"`
	// Bool holds boolean parameter values for declarative shader graph materials.
	Bool map[string]bool `yaml:"bool,omitempty"`
}

// IsEmpty reports whether p is nil or sets no value.
func (p *ShaderParamsDoc) IsEmpty() bool {
	return p == nil || len(p.Float)+len(p.Vec2)+len(p.Vec3)+len(p.Vec4)+len(p.Color)+len(p.Bool) == 0
}

// Clone returns a deep copy of p, or nil for nil.
func (p *ShaderParamsDoc) Clone() *ShaderParamsDoc {
	if p == nil {
		return nil
	}
	return &ShaderParamsDoc{
		Float: maps.Clone(p.Float),
		Vec2:  maps.Clone(p.Vec2),
		Vec3:  maps.Clone(p.Vec3),
		Vec4:  maps.Clone(p.Vec4),
		Color: maps.Clone(p.Color),
		Bool:  maps.Clone(p.Bool),
	}
}

// Equal reports whether p and q are both nil or set the same values; a nil map and an empty one are equal.
func (p *ShaderParamsDoc) Equal(q *ShaderParamsDoc) bool {
	if p == nil || q == nil {
		return p == q
	}
	return maps.Equal(p.Float, q.Float) &&
		maps.Equal(p.Vec2, q.Vec2) &&
		maps.Equal(p.Vec3, q.Vec3) &&
		maps.Equal(p.Vec4, q.Vec4) &&
		maps.Equal(p.Color, q.Color) &&
		maps.Equal(p.Bool, q.Bool)
}

// Delete removes the value named name from every kind of p.
func (p *ShaderParamsDoc) Delete(name string) {
	if p == nil {
		return
	}
	delete(p.Float, name)
	delete(p.Vec2, name)
	delete(p.Vec3, name)
	delete(p.Vec4, name)
	delete(p.Color, name)
	delete(p.Bool, name)
}

// validateShaderParams checks an object's or override's shaderParams, found at path p: version 4, non-empty names that no two kinds share, finite numbers and concrete CSS colors (csscolor.Parse: core.ParseColor without currentColor). Whether a name is a parameter of the object's materials is checked by package scenemodel, which loads them.
func validateShaderParams(version int, p []string, where string, sp *ShaderParamsDoc) error {
	if sp == nil {
		return nil
	}
	sp0 := at(p, "shaderParams")
	if version < 4 {
		return fieldErr(sp0, "sceneformat: %s: shaderParams needs version 4, not %d", where, version)
	}
	owner := make(map[string]string)
	claim := func(kind, name string) error {
		kp := at(sp0, kind, name)
		if name == "" {
			return fieldErr(at(sp0, kind), "sceneformat: %s shaderParams.%s contains an empty parameter name", where, kind)
		}
		if prev, dup := owner[name]; dup {
			return fieldErr(kp, "sceneformat: %s shaderParams.%s.%s: parameter already set in shaderParams.%s", where, kind, name, prev)
		}
		owner[name] = kind
		return nil
	}
	finite := func(kind, name string, vs ...float32) error {
		if err := claim(kind, name); err != nil {
			return err
		}
		for _, v := range vs {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return fieldErr(at(sp0, kind, name), "sceneformat: %s shaderParams.%s.%s must be finite", where, kind, name)
			}
		}
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Float)) {
		if err := finite("float", name, sp.Float[name]); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Vec2)) {
		v := sp.Vec2[name]
		if err := finite("vec2", name, v[:]...); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Vec3)) {
		v := sp.Vec3[name]
		if err := finite("vec3", name, v[:]...); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Vec4)) {
		v := sp.Vec4[name]
		if err := finite("vec4", name, v[:]...); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Color)) {
		if err := claim("color", name); err != nil {
			return err
		}
		if _, err := csscolor.Parse(sp.Color[name]); err != nil {
			return fieldErr(at(sp0, "color", name), "sceneformat: %s shaderParams.color.%s %q: %w", where, name, sp.Color[name], err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Bool)) {
		if err := claim("bool", name); err != nil {
			return err
		}
	}
	return nil
}

// mergeShaderParams merges an object's or override's shaderParams as one value: a side that left it as base takes the other's, and two different changes conflict and keep ours.
func mergeShaderParams(m *sceneMerger, st *sideTracker, ctx conflictCtx, field string, base, ours, theirs *ShaderParamsDoc) *ShaderParamsDoc {
	if ours.Equal(theirs) {
		if !ours.Equal(base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if ours.Equal(base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if theirs.Equal(base) {
		st.mark(true, false)
		return ours.Clone()
	}
	var baseVal, oursVal, theirsVal any
	if m.hasBase && base != nil {
		baseVal = *base
	}
	if ours != nil {
		oursVal = *ours
	}
	if theirs != nil {
		theirsVal = *theirs
	}
	m.addConflict(MergeConflict{Kind: ConflictField, Scope: ctx.scope, Layer: ctx.layer, Object: ctx.object, Target: ctx.target, Field: field, Base: toYAMLValue(baseVal), Ours: toYAMLValue(oursVal), Theirs: toYAMLValue(theirsVal)})
	return ours.Clone()
}
