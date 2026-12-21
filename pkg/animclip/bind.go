package animclip

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// BindDoc returns a Binder that writes into the objects of doc. A track's target is an object ID anywhere in the scene, and an empty target is self, the object the clip plays on. Binding fails for an object the scene does not have, for a sprite.frame track on an object without a sprite, or for a 3D material.* property which has no scene document field to write to.
func BindDoc(doc *sceneformat.SceneDoc, self string) Binder {
	return func(target string, p Property) (func(float64), error) {
		if p.IsMaterial() {
			return nil, fmt.Errorf("property %q drives a 3D material and cannot be bound to a 2D scene document", p.Name)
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
		return func(v float64) { p.Set(o, v) }, nil
	}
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
					return func() {
						if bo.Doc != nil && bo.Doc.Sprite != nil {
							bo.Doc.Sprite.Frame = origName
						}
						if bo.Sprite != nil {
							bo.Sprite.Frame = origSpriteFrame
						}
					}, true
				}
			}
			return func(v float64) {
				idx := int(v)
				if idx < 0 || idx >= len(frames) {
					return
				}
				bo.Doc.Sprite.Frame = frames[idx].Name
				bo.Sprite.Frame = frames[idx]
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
			c, err := core.ParseColor(cs)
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
