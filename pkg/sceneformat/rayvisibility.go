package sceneformat

// RayVisibilityDoc selects which kinds of rays of the path tracer see a 3D object (ObjectDoc.RayVisibility). Every field is optional and defaults to true. A ray passes through an object it does not see as if the object were not there. Version 4.
type RayVisibilityDoc struct {
	// Camera is whether the object appears directly in the image, also through alpha-blended surfaces and cutout holes.
	Camera *bool `yaml:"camera,omitempty"`
	// Diffuse is whether the object lights and colors other surfaces through their diffuse reflection.
	Diffuse *bool `yaml:"diffuse,omitempty"`
	// Glossy is whether the object appears in mirrors and glossy reflections.
	Glossy *bool `yaml:"glossy,omitempty"`
	// Transmission is whether the object appears through refracting surfaces such as glass.
	Transmission *bool `yaml:"transmission,omitempty"`
	// Shadow is whether the object blocks light, as castShadow "off" also turns off.
	Shadow *bool `yaml:"shadow,omitempty"`
}

// Clone returns a deep copy of v, or nil when v is nil.
func (v *RayVisibilityDoc) Clone() *RayVisibilityDoc {
	if v == nil {
		return nil
	}
	return &RayVisibilityDoc{
		Camera:       clonePtr(v.Camera),
		Diffuse:      clonePtr(v.Diffuse),
		Glossy:       clonePtr(v.Glossy),
		Transmission: clonePtr(v.Transmission),
		Shadow:       clonePtr(v.Shadow),
	}
}

func rayVisibilityEqual(a, b *RayVisibilityDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptrEqual(a.Camera, b.Camera) &&
		ptrEqual(a.Diffuse, b.Diffuse) &&
		ptrEqual(a.Glossy, b.Glossy) &&
		ptrEqual(a.Transmission, b.Transmission) &&
		ptrEqual(a.Shadow, b.Shadow)
}

// validateObjectRays checks the version 4 per-object path-tracer fields.
func validateObjectRays(version int, p []string, where string, o *ObjectDoc) error {
	if version < 4 {
		for _, f := range []struct {
			name string
			set  bool
		}{
			{"rayVisibility", o.RayVisibility != nil},
			{"holdout", o.Holdout},
			{"shadowCatcher", o.ShadowCatcher},
		} {
			if f.set {
				return fieldErr(at(p, f.name), "sceneformat: %s: %s needs version 4, not %d", where, f.name, version)
			}
		}
	}
	if o.Holdout && o.ShadowCatcher {
		return fieldErr(at(p, "shadowCatcher"), "sceneformat: %s: shadowCatcher cannot be combined with holdout", where)
	}
	return nil
}

func (m *sceneMerger) mergeRayVisibility(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *RayVisibilityDoc) *RayVisibilityDoc {
	if rayVisibilityEqual(ours, theirs) {
		if !rayVisibilityEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if rayVisibilityEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if rayVisibilityEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if ours == nil || theirs == nil {
		st.mark(true, true)
		m.addConflict(MergeConflict{
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: "rayVisibility added/removed on one side and edited on the other",
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &RayVisibilityDoc{}
	}
	return &RayVisibilityDoc{
		Camera:       mergePtr(m, st, ctx, prefix+".camera", b.Camera, ours.Camera, theirs.Camera),
		Diffuse:      mergePtr(m, st, ctx, prefix+".diffuse", b.Diffuse, ours.Diffuse, theirs.Diffuse),
		Glossy:       mergePtr(m, st, ctx, prefix+".glossy", b.Glossy, ours.Glossy, theirs.Glossy),
		Transmission: mergePtr(m, st, ctx, prefix+".transmission", b.Transmission, ours.Transmission, theirs.Transmission),
		Shadow:       mergePtr(m, st, ctx, prefix+".shadow", b.Shadow, ours.Shadow, theirs.Shadow),
	}
}
