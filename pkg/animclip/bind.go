package animclip

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

type docConeState struct {
	inner float32
	outer float32
}

type docPlaneState struct {
	near float32
	far  float32
}

// BindDoc returns a Binder that writes into the objects of doc. A track's target is an object ID anywhere in the scene, and an empty target is self, the object the clip plays on. Binding fails for an object the scene does not have, for a sprite.frame track on an object without a sprite, or for a 3D material.* or morph.* property which has no scene document field to write to.
func BindDoc(doc *sceneformat.SceneDoc, self string) Binder {
	cones := make(map[*sceneformat.ObjectDoc]*docConeState)
	planes := make(map[*sceneformat.ObjectDoc]*docPlaneState)
	getCone := func(o *sceneformat.ObjectDoc) *docConeState {
		if st, ok := cones[o]; ok {
			return st
		}
		st := &docConeState{
			inner: o.Light.InnerCone,
			outer: o.Light.EffectiveOuterCone(),
		}
		cones[o] = st
		return st
	}
	getPlane := func(o *sceneformat.ObjectDoc) *docPlaneState {
		if st, ok := planes[o]; ok {
			return st
		}
		st := &docPlaneState{
			near: o.Camera.EffectiveNear(),
			far:  o.Camera.EffectiveFar(),
		}
		planes[o] = st
		return st
	}
	return func(target string, p Property) (func(float64), error) {
		if p.IsMaterial() {
			return nil, fmt.Errorf("property %q drives a 3D material and cannot be bound to a 2D scene document", p.Name)
		}
		if p.IsMorph() {
			return nil, fmt.Errorf("property %q drives a 3D morph target and cannot be bound to a 2D scene document", p.Name)
		}
		id := targetID(target, self)
		o := findObject(doc, id)
		if o == nil {
			return nil, fmt.Errorf("scene has no object %q", id)
		}
		if err := checkObjectLightCameraProp(o, p); err != nil {
			return nil, err
		}
		if p.Kind == KindFrame {
			if o.Sprite == nil {
				return nil, fmt.Errorf("object %q has no sprite", id)
			}
			if p.bindMeta != nil {
				p.bindMeta.selfID = self
				frames := slices.Clone(p.Frames)
				p.bindMeta.read = func() (float64, bool) {
					if o.Sprite == nil {
						return 0, false
					}
					if idx := slices.Index(frames, o.Sprite.Frame); idx >= 0 {
						return float64(idx), true
					}
					return 0, false
				}
				p.bindMeta.snapshot = func() (func(), bool) {
					if o.Sprite == nil {
						return nil, false
					}
					orig := o.Sprite.Frame
					return func() {
						if o.Sprite != nil {
							o.Sprite.Frame = orig
						}
					}, true
				}
			}
			return func(v float64) { p.SetFrame(o, p.Frame(v)) }, nil
		}
		if p.bindMeta != nil {
			p.bindMeta.selfID = self
			reg := p.bindMeta.reg
			prop := cloneProperty(p)
			p.bindMeta.read = makeObjectReader(o, prop, reg)
			p.bindMeta.snapshot = makeObjectSnapshot(o, prop, reg, nil)
		}
		switch p.Name {
		case PropertyLightInnerCone:
			st := getCone(o)
			return func(v float64) {
				st.inner = max(float32(v), 0)
				applyDocCones(o.Light, st)
			}, nil
		case PropertyLightOuterCone:
			st := getCone(o)
			return func(v float64) {
				st.outer = min(max(float32(v), 0.001), 90)
				applyDocCones(o.Light, st)
			}, nil
		case PropertyCameraNear:
			st := getPlane(o)
			return func(v float64) {
				st.near = float32(v)
				applyDocPlanes(o.Camera, st)
			}, nil
		case PropertyCameraFar:
			st := getPlane(o)
			return func(v float64) {
				st.far = float32(v)
				applyDocPlanes(o.Camera, st)
			}, nil
		}
		return func(v float64) { p.Set(o, v) }, nil
	}
}

func applyDocCones(l *sceneformat.LightDoc, st *docConeState) {
	if l == nil || l.Kind != sceneformat.LightSpot {
		return
	}
	outer := min(max(st.outer, 0.001), 90)
	inner := max(st.inner, 0)
	if inner >= outer {
		inner = math.Nextafter32(outer, 0)
	}
	o := outer
	l.OuterCone = &o
	l.InnerCone = inner
}

func applyDocPlanes(c *sceneformat.Camera3DDoc, st *docPlaneState) {
	if c == nil {
		return
	}
	near := st.near
	if c.EffectiveProjection() == sceneformat.ProjectionPerspective {
		near = max(near, 0.001)
	}
	far := max(st.far, near+0.001)
	nCopy, fCopy := near, far
	c.Near = &nCopy
	c.Far = &fCopy
}

// BindScene returns a Binder that writes into the objects of a built scene, as BindDoc does, and syncs each object whose field it writes (sceneformat.BuiltObject.Sync), so the next Draw shows the object and its children at their new world transform, sprite frame and alpha, alpha multiplied by the material's opacity as Build does. For a sprite.frame track, binding checks that the object has a sprite and that its atlas holds every keyed frame name. Binding fails for a 3D material.* property, which has no 3D part in a 2D BuiltScene.
func BindScene(scene *sceneformat.BuiltScene, self string) Binder {
	return func(target string, p Property) (func(float64), error) {
		if p.IsMaterial() {
			return nil, fmt.Errorf("property %q drives a 3D material and cannot be bound to a 2D scene", p.Name)
		}
		if p.IsLight() {
			return nil, fmt.Errorf("property %q drives a 3D light and cannot be bound to a 2D scene", p.Name)
		}
		if p.IsCamera() {
			return nil, fmt.Errorf("property %q drives a 3D camera and cannot be bound to a 2D scene", p.Name)
		}
		if p.IsMorph() {
			return nil, fmt.Errorf("property %q drives a 3D morph target and cannot be bound to a 2D scene", p.Name)
		}
		id := targetID(target, self)
		bo := scene.Object(id)
		if bo == nil || bo.Doc == nil {
			return nil, fmt.Errorf("scene has no object %q", id)
		}
		if p.Kind == KindFrame {
			if bo.Doc.Sprite == nil || bo.Sprite == nil || bo.Atlas == nil {
				return nil, fmt.Errorf("object %q has no sprite", id)
			}
			frames := make([]sprite.Frame, len(p.Frames))
			for i, name := range p.Frames {
				fr, ok := bo.Atlas.Frames[name]
				if !ok {
					return nil, fmt.Errorf("object %q atlas %q has no frame %q", id, bo.Doc.Sprite.Atlas, name)
				}
				frames[i] = fr
			}
			if p.bindMeta != nil {
				p.bindMeta.selfID = self
				frameNames := slices.Clone(p.Frames)
				p.bindMeta.read = func() (float64, bool) {
					if bo.Doc == nil || bo.Doc.Sprite == nil {
						return 0, false
					}
					if idx := slices.Index(frameNames, bo.Doc.Sprite.Frame); idx >= 0 {
						return float64(idx), true
					}
					return 0, false
				}
				p.bindMeta.snapshot = func() (func(), bool) {
					if bo.Doc == nil || bo.Doc.Sprite == nil || bo.Sprite == nil {
						return nil, false
					}
					origName := bo.Doc.Sprite.Frame
					origSpriteFrame := bo.Sprite.Frame
					// The frame track moves the sprite's origin to each frame's pivot (BuiltObject.SetSpriteFrame), so restoring the frame restores the origin it drew about too.
					origOX, origOY := bo.Sprite.OriginX, bo.Sprite.OriginY
					return func() {
						if bo.Doc != nil && bo.Doc.Sprite != nil {
							bo.Doc.Sprite.Frame = origName
						}
						if bo.Sprite != nil {
							bo.Sprite.Frame = origSpriteFrame
							bo.Sprite.OriginX, bo.Sprite.OriginY = origOX, origOY
						}
					}, true
				}
			}
			return func(v float64) {
				idx := int(v)
				if idx < 0 || idx >= len(frames) {
					return
				}
				bo.SetSpriteFrame(frames[idx])
			}, nil
		}
		if p.bindMeta != nil {
			p.bindMeta.selfID = self
			reg := p.bindMeta.reg
			prop := cloneProperty(p)
			var afterSet func()
			if !prop.IsComponent() {
				afterSet = func() { bo.Sync() }
			}
			p.bindMeta.read = makeObjectReader(bo.Doc, prop, reg)
			p.bindMeta.snapshot = makeObjectSnapshot(bo.Doc, prop, reg, afterSet)
		}
		return func(v float64) {
			p.Set(bo.Doc, v)
			if !p.IsComponent() {
				bo.Sync()
			}
		}, nil
	}
}

func checkObjectLightCameraProp(o *sceneformat.ObjectDoc, p Property) error {
	if p.IsLight() {
		if o.Light == nil {
			return fmt.Errorf("object %q has no 3D light", o.ID)
		}
		switch p.Name {
		case PropertyLightRange:
			if o.Light.Kind == sceneformat.LightDirectional {
				return fmt.Errorf("directional light %q has no range", o.ID)
			}
		case PropertyLightInnerCone, PropertyLightOuterCone:
			if o.Light.Kind != sceneformat.LightSpot {
				return fmt.Errorf("%s light %q has no cone angles", o.Light.Kind, o.ID)
			}
		}
		return nil
	}
	if p.IsCamera() {
		if o.Camera == nil {
			return fmt.Errorf("object %q has no 3D camera", o.ID)
		}
		ortho := o.Camera.EffectiveProjection() == sceneformat.ProjectionOrthographic
		if p.Name == PropertyCameraFOV && ortho {
			return fmt.Errorf("orthographic camera %q has no fov", o.ID)
		}
		if p.Name == PropertyCameraOrthoHeight && !ortho {
			return fmt.Errorf("perspective camera %q has no orthoHeight", o.ID)
		}
	}
	return nil
}

func targetID(target, self string) string {
	if target == "" {
		return self
	}
	return target
}

func findObject(doc *sceneformat.SceneDoc, id string) *sceneformat.ObjectDoc {
	if doc == nil || id == "" {
		return nil
	}
	var found *sceneformat.ObjectDoc
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.ID == id {
				found = o
			}
			return found == nil
		})
		if found != nil {
			return found
		}
	}
	return nil
}

func makeObjectReader(o *sceneformat.ObjectDoc, prop Property, reg *sceneformat.ComponentRegistry) func() (float64, bool) {
	if prop.Kind == KindColor {
		return func() (float64, bool) {
			cs, err := prop.GetColor(o, reg)
			if err != nil {
				return 0, false
			}
			if cs == "" {
				if prop.Name == PropertyTint {
					return ColorValue(core.Color(0xffffffff)), true
				}
				return 0, false
			}
			c, err := csscolor.Parse(cs)
			if err != nil {
				return 0, false
			}
			return ColorValue(c), true
		}
	}
	return func() (float64, bool) {
		v, err := prop.Get(o, reg)
		if err != nil {
			return 0, false
		}
		return v, true
	}
}

func makeObjectSnapshot(o *sceneformat.ObjectDoc, prop Property, reg *sceneformat.ComponentRegistry, afterSet func()) func() (func(), bool) {
	if prop.Kind == KindColor {
		return func() (func(), bool) {
			origStr, err := prop.GetColor(o, reg)
			if err != nil {
				return nil, false
			}
			var origLinear *[3]float32
			if prop.Name == PropertyLightColor && o.Light != nil && o.Light.ColorLinear != nil {
				v := *o.Light.ColorLinear
				origLinear = &v
				origStr = o.Light.Color
			}
			return func() {
				if prop.IsComponent() {
					if o.Components == nil {
						o.Components = make(map[string]any)
					}
					m, ok := o.Components[prop.Component].(map[string]any)
					if !ok {
						m = make(map[string]any)
						o.Components[prop.Component] = m
					}
					m[prop.Field] = origStr
				} else if prop.Name == PropertyTint {
					o.Tint = origStr
				} else if prop.Name == PropertyLightColor && o.Light != nil {
					o.Light.Color = origStr
					o.Light.ColorLinear = origLinear
				}
				if afterSet != nil {
					afterSet()
				}
			}, true
		}
	}
	return func() (func(), bool) {
		v, err := prop.Get(o, reg)
		if err != nil {
			return nil, false
		}
		return func() {
			prop.Set(o, v)
			if afterSet != nil {
				afterSet()
			}
		}, true
	}
}
