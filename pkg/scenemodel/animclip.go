package scenemodel

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

const minAnimOuterCone float32 = 0.001

type boundRotState struct {
	rotX, rotY, rotZ float32
}

type boundPartMatState struct {
	// mat is a part's Material or the own material of one of its coarser LOD levels (PartLOD.Material).
	mat              *Material
	init             Material
	baseRGB          math3d.Vec3
	tintRGB          math3d.Vec3
	baseColorAlpha   float32
	opacity          float32
	alpha            float32
	emissiveRGB      math3d.Vec3
	emissiveStrength float32
	uvScale          [2]float32
	uvOffset         [2]float32
	uvRotation       float32
}

type boundLightState struct {
	light    *Light
	docObj   *sceneformat.ObjectDoc
	innerDeg float32
	outerDeg float32
}

type boundCameraState struct {
	cam    *Camera
	docObj *sceneformat.ObjectDoc
	near   float32
	far    float32
}

// BindAnimClip returns an animclip.Binder that drives a built 3D scene's live
// nodes, materials (including UV transforms), lights, cameras, morph targets,
// and object components.
//
// A track's target may be any scene object ID in built.Objects, a model camera
// ID in built.Cameras, or a glTF model node path ("<objectID>/<nodeName>" or
// "<objectID>/#<nodeIndex>" resolved by Built.Node); an empty target addresses
// self.
//
// Supported properties match cutscene.TimelinePlayer:
//   - 3D transforms and visibility: x, y, posZ, rotX, rotY, rotZ, rotation,
//     scaleX, scaleY, scaleZ, visible, tint, alpha
//   - 3D materials: material.baseColor, material.opacity, material.metallic,
//     material.roughness, material.emissive, material.emissiveStrength,
//     material.uvOffsetX, material.uvOffsetY, material.uvScaleX,
//     material.uvScaleY, material.uvRotation
//   - 3D lights: light.color, light.intensity, light.range, light.innerCone,
//     light.outerCone
//   - 3D cameras: camera.fov, camera.orthoHeight, camera.near, camera.far
//   - 3D morph targets: morph.<targetName> (or morph.<index>)
//   - Registered component fields on objects carrying a *sceneformat.ObjectDoc
//
// Live readers and baseline snapshots are registered automatically on every
// bound property so resource.Track.Capture, animclip.Player.CaptureBaseline,
// and animclip.Player.RestoreBaseline work out of the box.
//
// Binding fails up front for a missing target, a material/light/camera/morph
// track whose target lacks that capability or projection/light kind, or an
// unsupported 2D-only property such as sprite.frame.
func BindAnimClip(built *Built, self string) animclip.Binder {
	rotStates := make(map[*scene3d.Node]*boundRotState)
	matStates := make(map[string][]*boundPartMatState)
	lightStates := make(map[string]*boundLightState)
	camStates := make(map[string]*boundCameraState)

	getRotState := func(n *scene3d.Node, docObj *sceneformat.ObjectDoc) *boundRotState {
		if st, ok := rotStates[n]; ok {
			return st
		}
		var rx, ry, rz float32
		if docObj != nil {
			rx, ry, rz = docObj.RotX, docObj.RotY, docObj.RotZ
		} else {
			rx, ry, rz = eulerFromQuatZYX(n.Local.Rot)
		}
		st := &boundRotState{rotX: rx, rotY: ry, rotZ: rz}
		rotStates[n] = st
		return st
	}

	getMatStates := func(id string, n *scene3d.Node) []*boundPartMatState {
		if states, ok := matStates[id]; ok {
			return states
		}
		mats := collectMaterialsForTarget(built, id, n)
		if len(mats) == 0 {
			return nil
		}
		states := make([]*boundPartMatState, len(mats))
		for i, m := range mats {
			uvt := m.UVTransform.Normalized()
			states[i] = &boundPartMatState{
				mat:              m,
				init:             *m,
				baseRGB:          m.BaseColor.XYZ(),
				tintRGB:          math3d.Vec3One(),
				baseColorAlpha:   1,
				opacity:          1,
				alpha:            1,
				emissiveRGB:      m.Emissive,
				emissiveStrength: 1,
				uvScale:          uvt.Scale,
				uvOffset:         uvt.Offset,
				uvRotation:       m.UVRotation,
			}
		}
		matStates[id] = states
		return states
	}

	getLightState := func(id string, l *Light, docObj *sceneformat.ObjectDoc) *boundLightState {
		if st, ok := lightStates[id]; ok {
			return st
		}
		st := &boundLightState{
			light:    l,
			docObj:   docObj,
			innerDeg: l.Doc.InnerCone,
			outerDeg: l.Doc.EffectiveOuterCone(),
		}
		lightStates[id] = st
		return st
	}

	getCameraState := func(id string, c *Camera, docObj *sceneformat.ObjectDoc) *boundCameraState {
		if st, ok := camStates[id]; ok {
			return st
		}
		st := &boundCameraState{
			cam:    c,
			docObj: docObj,
			near:   c.Doc.EffectiveNear(),
			far:    c.Doc.EffectiveFar(),
		}
		camStates[id] = st
		return st
	}

	return func(target string, p animclip.Property) (func(float64), error) {
		if built == nil {
			return nil, errors.New("scenemodel: nil built scene")
		}
		id := target
		if id == "" {
			id = self
		}
		if id == "" {
			return nil, errors.New("scenemodel: animation track requires a target object ID")
		}

		node := built.Node(id)
		cam := findBuiltCamera(built, id, node)
		light := findBuiltLight(built, id, node)
		if node == nil && cam != nil {
			node = cam.Node
		}
		if node == nil && light != nil {
			node = light.Node
		}
		if node == nil && cam == nil && light == nil {
			return nil, fmt.Errorf("scenemodel: 3D scene has no object %q", id)
		}

		var docObj *sceneformat.ObjectDoc
		if node != nil {
			if o, ok := node.UserData.(*sceneformat.ObjectDoc); ok {
				docObj = o
			}
		}

		// Component fields write into the underlying ObjectDoc.
		if p.IsComponent() {
			if docObj == nil {
				return nil, fmt.Errorf("scenemodel: target %q has no scene object document for component property %q", id, p.Name)
			}
			reg := p.BindRegistry()
			prop := p
			p.SetBindReader(
				self,
				makeBoundComponentReader(docObj, prop, reg),
				makeBoundComponentSnapshot(docObj, prop),
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				prop.Set(docObj, v)
			}, nil
		}

		// Morph targets: morph.<targetName> or morph.<index>.
		if p.IsMorph() {
			targetName := strings.TrimPrefix(p.Name, animclip.PropertyMorphPrefix)
			drawables := collectDrawablesForTarget(built, id, node)
			type morphBinding struct {
				drawable *Drawable
				index    int
			}
			var bindings []morphBinding
			var avail []string
			seenAvail := make(map[string]bool)
			for _, d := range drawables {
				for _, name := range d.MorphTargetNames() {
					if !seenAvail[name] {
						seenAvail[name] = true
						avail = append(avail, name)
					}
				}
				if idx := d.MorphTargetIndex(targetName); idx >= 0 {
					bindings = append(bindings, morphBinding{drawable: d, index: idx})
				}
			}
			if len(bindings) == 0 {
				if len(avail) == 0 {
					return nil, fmt.Errorf("scenemodel: object %q has no morph targets", id)
				}
				return nil, fmt.Errorf("scenemodel: object %q has no morph target %q (available: %s)", id, targetName, strings.Join(avail, ", "))
			}
			p.SetBindReader(
				self,
				func() (float64, bool) {
					w := bindings[0].drawable.MorphWeights()
					if bindings[0].index >= len(w) {
						return 0, false
					}
					return float64(w[bindings[0].index]), true
				},
				func() (func(), bool) {
					origWeights := make([][]float32, len(bindings))
					for i, b := range bindings {
						origWeights[i] = slices.Clone(b.drawable.MorphWeights())
					}
					hadDocMap := docObj != nil && docObj.MorphWeights != nil
					var origDocVal float32
					var hadDocVal bool
					if hadDocMap {
						origDocVal, hadDocVal = docObj.MorphWeights[targetName]
					}
					return func() {
						for i, b := range bindings {
							if len(origWeights[i]) > 0 {
								_ = b.drawable.SetMorphWeights(origWeights[i])
							}
						}
						if docObj != nil && docObj.MorphWeights != nil {
							if hadDocVal {
								docObj.MorphWeights[targetName] = origDocVal
							} else {
								delete(docObj.MorphWeights, targetName)
								if !hadDocMap && len(docObj.MorphWeights) == 0 {
									docObj.MorphWeights = nil
								}
							}
						}
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				fv := float32(v)
				for _, b := range bindings {
					w := b.drawable.MorphWeights()
					if b.index < len(w) {
						w[b.index] = fv
						_ = b.drawable.SetMorphWeights(w)
					}
				}
				if docObj != nil {
					if docObj.MorphWeights == nil {
						docObj.MorphWeights = make(map[string]float32)
					}
					docObj.MorphWeights[targetName] = fv
				}
			}, nil
		}

		// Light properties: light.*
		if p.IsLight() {
			if light == nil {
				return nil, fmt.Errorf("scenemodel: object %q has no 3D light", id)
			}
			switch p.Name {
			case animclip.PropertyLightRange:
				if light.Doc.Kind == sceneformat.LightDirectional {
					return nil, fmt.Errorf("scenemodel: directional light %q has no range", id)
				}
			case animclip.PropertyLightInnerCone, animclip.PropertyLightOuterCone:
				if light.Doc.Kind != sceneformat.LightSpot {
					return nil, fmt.Errorf("scenemodel: %s light %q has no cone angles; only spot lights do", light.Doc.Kind, id)
				}
			}
			st := getLightState(id, light, docObj)
			prop := p
			p.SetBindReader(
				self,
				makeBoundLightReader(st, prop),
				makeBoundLightSnapshot(st, prop),
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				applyBoundLight(st, prop, v)
			}, nil
		}

		// Camera properties: camera.*
		if p.IsCamera() {
			if cam == nil {
				return nil, fmt.Errorf("scenemodel: object %q has no 3D camera", id)
			}
			ortho := cam.Doc.EffectiveProjection() == sceneformat.ProjectionOrthographic
			if p.Name == animclip.PropertyCameraFOV && ortho {
				return nil, fmt.Errorf("scenemodel: camera.fov cannot bind to orthographic camera %q", id)
			}
			if p.Name == animclip.PropertyCameraOrthoHeight && !ortho {
				return nil, fmt.Errorf("scenemodel: camera.orthoHeight cannot bind to perspective camera %q", id)
			}
			st := getCameraState(id, cam, docObj)
			prop := p
			p.SetBindReader(
				self,
				makeBoundCameraReader(st, prop),
				makeBoundCameraSnapshot(st, prop),
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				applyBoundCamera(st, prop, v)
			}, nil
		}

		// Material properties: material.*
		if p.IsMaterial() {
			states := getMatStates(id, node)
			if len(states) == 0 {
				return nil, fmt.Errorf("scenemodel: object %q has no mesh parts for %q", id, p.Name)
			}
			prop := p
			p.SetBindReader(
				self,
				makeBoundMaterialReader(states, prop),
				makeBoundMaterialSnapshot(states, prop),
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				applyBoundMaterial(states, prop, v)
			}, nil
		}

		if node == nil {
			return nil, fmt.Errorf("scenemodel: target %q has no 3D node for %q", id, p.Name)
		}

		// 3D node transform, visibility, tint, and alpha.
		switch p.Name {
		case "x":
			p.SetBindReader(
				self,
				func() (float64, bool) { return float64(node.Local.Pos.X), true },
				func() (func(), bool) {
					origX := node.Local.Pos.X
					var origDocX float32
					if docObj != nil {
						origDocX = docObj.X
					}
					return func() {
						tr := node.Local
						tr.Pos.X = origX
						node.SetLocal(tr)
						if docObj != nil {
							docObj.X = origDocX
						}
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				fv := float32(v)
				tr := node.Local
				tr.Pos.X = fv
				node.SetLocal(tr)
				if docObj != nil {
					docObj.X = fv
				}
			}, nil
		case "y":
			p.SetBindReader(
				self,
				func() (float64, bool) { return float64(node.Local.Pos.Y), true },
				func() (func(), bool) {
					origY := node.Local.Pos.Y
					var origDocY float32
					if docObj != nil {
						origDocY = docObj.Y
					}
					return func() {
						tr := node.Local
						tr.Pos.Y = origY
						node.SetLocal(tr)
						if docObj != nil {
							docObj.Y = origDocY
						}
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				fv := float32(v)
				tr := node.Local
				tr.Pos.Y = fv
				node.SetLocal(tr)
				if docObj != nil {
					docObj.Y = fv
				}
			}, nil
		case "posZ":
			p.SetBindReader(
				self,
				func() (float64, bool) { return float64(node.Local.Pos.Z), true },
				func() (func(), bool) {
					origZ := node.Local.Pos.Z
					var origDocZ float32
					if docObj != nil {
						origDocZ = docObj.PosZ
					}
					return func() {
						tr := node.Local
						tr.Pos.Z = origZ
						node.SetLocal(tr)
						if docObj != nil {
							docObj.PosZ = origDocZ
						}
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				fv := float32(v)
				tr := node.Local
				tr.Pos.Z = fv
				node.SetLocal(tr)
				if docObj != nil {
					docObj.PosZ = fv
				}
			}, nil
		case "rotX":
			rst := getRotState(node, docObj)
			p.SetBindReader(
				self,
				func() (float64, bool) { return float64(rst.rotX), true },
				func() (func(), bool) {
					orig := rst.rotX
					return func() {
						rst.rotX = orig
						applyBoundRotation(node, docObj, rst)
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				rst.rotX = float32(v)
				applyBoundRotation(node, docObj, rst)
			}, nil
		case "rotY":
			rst := getRotState(node, docObj)
			p.SetBindReader(
				self,
				func() (float64, bool) { return float64(rst.rotY), true },
				func() (func(), bool) {
					orig := rst.rotY
					return func() {
						rst.rotY = orig
						applyBoundRotation(node, docObj, rst)
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				rst.rotY = float32(v)
				applyBoundRotation(node, docObj, rst)
			}, nil
		case "rotZ", "rotation":
			rst := getRotState(node, docObj)
			p.SetBindReader(
				self,
				func() (float64, bool) { return float64(rst.rotZ), true },
				func() (func(), bool) {
					orig := rst.rotZ
					return func() {
						rst.rotZ = orig
						applyBoundRotation(node, docObj, rst)
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				rst.rotZ = float32(v)
				applyBoundRotation(node, docObj, rst)
			}, nil
		case "scaleX":
			p.SetBindReader(
				self,
				func() (float64, bool) { return float64(node.Local.Scale.X), true },
				func() (func(), bool) {
					orig := node.Local.Scale.X
					var origDoc *float32
					if docObj != nil && docObj.ScaleX != nil {
						v := *docObj.ScaleX
						origDoc = &v
					}
					return func() {
						tr := node.Local
						tr.Scale.X = orig
						node.SetLocal(tr)
						if docObj != nil {
							docObj.ScaleX = origDoc
						}
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				fv := float32(v)
				tr := node.Local
				tr.Scale.X = fv
				node.SetLocal(tr)
				if docObj != nil {
					val := fv
					docObj.ScaleX = &val
				}
			}, nil
		case "scaleY":
			p.SetBindReader(
				self,
				func() (float64, bool) { return float64(node.Local.Scale.Y), true },
				func() (func(), bool) {
					orig := node.Local.Scale.Y
					var origDoc *float32
					if docObj != nil && docObj.ScaleY != nil {
						v := *docObj.ScaleY
						origDoc = &v
					}
					return func() {
						tr := node.Local
						tr.Scale.Y = orig
						node.SetLocal(tr)
						if docObj != nil {
							docObj.ScaleY = origDoc
						}
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				fv := float32(v)
				tr := node.Local
				tr.Scale.Y = fv
				node.SetLocal(tr)
				if docObj != nil {
					val := fv
					docObj.ScaleY = &val
				}
			}, nil
		case "scaleZ":
			p.SetBindReader(
				self,
				func() (float64, bool) { return float64(node.Local.Scale.Z), true },
				func() (func(), bool) {
					orig := node.Local.Scale.Z
					var origDoc *float32
					if docObj != nil && docObj.ScaleZ != nil {
						v := *docObj.ScaleZ
						origDoc = &v
					}
					return func() {
						tr := node.Local
						tr.Scale.Z = orig
						node.SetLocal(tr)
						if docObj != nil {
							docObj.ScaleZ = origDoc
						}
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				fv := float32(v)
				tr := node.Local
				tr.Scale.Z = fv
				node.SetLocal(tr)
				if docObj != nil {
					val := fv
					docObj.ScaleZ = &val
				}
			}, nil
		case animclip.PropertyVisible:
			p.SetBindReader(
				self,
				func() (float64, bool) {
					if node.Visible {
						return 1, true
					}
					return 0, true
				},
				func() (func(), bool) {
					origVis := node.Visible
					var origDocVis *bool
					if docObj != nil && docObj.Visible != nil {
						v := *docObj.Visible
						origDocVis = &v
					}
					return func() {
						node.Visible = origVis
						if docObj != nil {
							docObj.Visible = origDocVis
						}
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				vis := v >= 0.5
				node.Visible = vis
				if docObj != nil {
					docObj.Visible = sceneformat.Bool(vis)
				}
			}, nil
		case animclip.PropertyTint:
			prop := p
			// For scene objects carrying an ObjectDoc, Renderer.Prepare multiplies
			// u.BaseColor by objectColor(d.Node) which reads docObj.Tint directly
			// (matching cutscene.TimelinePlayer without double-multiplying). For
			// glTF sub-nodes without their own ObjectDoc, compose tintRGB directly
			// into each bound part's Material.BaseColor.XYZ.
			var subStates []*boundPartMatState
			if docObj == nil {
				subStates = getMatStates(id, node)
			}
			p.SetBindReader(
				self,
				func() (float64, bool) {
					if docObj != nil {
						if docObj.Tint == "" {
							return animclip.ColorValue(core.Color(0xffffffff)), true
						}
						c, err := csscolor.Parse(docObj.Tint)
						if err != nil {
							return animclip.ColorValue(core.Color(0xffffffff)), true
						}
						return animclip.ColorValue(c), true
					}
					if len(subStates) > 0 {
						return animclip.ColorValue(linearRGBAlphaToColor(subStates[0].tintRGB, 1)), true
					}
					return animclip.ColorValue(core.Color(0xffffffff)), true
				},
				func() (func(), bool) {
					if docObj != nil {
						origTint := docObj.Tint
						return func() {
							docObj.Tint = origTint
						}, true
					}
					origRGB := make([]math3d.Vec3, len(subStates))
					for i, st := range subStates {
						origRGB[i] = st.tintRGB
					}
					return func() {
						for i, st := range subStates {
							st.tintRGB = origRGB[i]
							flushBoundPartBaseColor(st)
						}
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				col := prop.Color(v)
				if docObj != nil {
					docObj.Tint = animclip.FormatColor(col)
					return
				}
				rgb, _ := colorToLinearRGBAlpha(col)
				for _, st := range subStates {
					st.tintRGB = rgb
					flushBoundPartBaseColor(st)
				}
			}, nil
		case "alpha":
			states := getMatStates(id, node)
			p.SetBindReader(
				self,
				func() (float64, bool) {
					if docObj != nil {
						return float64(docObj.EffectiveAlpha()), true
					}
					if len(states) > 0 {
						return float64(states[0].alpha), true
					}
					return 1, true
				},
				func() (func(), bool) {
					var origDocAlpha *float32
					if docObj != nil && docObj.Alpha != nil {
						v := *docObj.Alpha
						origDocAlpha = &v
					}
					origAlphas := make([]float32, len(states))
					for i, st := range states {
						origAlphas[i] = st.alpha
					}
					return func() {
						if docObj != nil {
							docObj.Alpha = origDocAlpha
						}
						for i, st := range states {
							st.alpha = origAlphas[i]
							flushBoundPartAlpha(st)
						}
					}, true
				},
			)
			return func(v float64) {
				if !isFinite64(v) {
					return
				}
				fv := clampUnitF32(float32(v))
				if docObj != nil {
					val := fv
					docObj.Alpha = &val
				}
				for _, st := range states {
					st.alpha = fv
					flushBoundPartAlpha(st)
				}
			}, nil
		default:
			return nil, fmt.Errorf("scenemodel: property %q is not supported by BindAnimClip", p.Name)
		}
	}
}

func isFinite64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func makeBoundComponentReader(o *sceneformat.ObjectDoc, prop animclip.Property, reg *sceneformat.ComponentRegistry) func() (float64, bool) {
	if prop.Kind == animclip.KindColor {
		return func() (float64, bool) {
			cs, err := prop.GetColor(o, reg)
			if err != nil || cs == "" {
				return 0, false
			}
			c, err := csscolor.Parse(cs)
			if err != nil {
				return 0, false
			}
			return animclip.ColorValue(c), true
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

func makeBoundComponentSnapshot(o *sceneformat.ObjectDoc, prop animclip.Property) func() (func(), bool) {
	return func() (func(), bool) {
		hadComps := o.Components != nil
		var origVal any
		var hadComp, hadField bool
		if hadComps {
			if m, ok := o.Components[prop.Component].(map[string]any); ok {
				hadComp = true
				origVal, hadField = m[prop.Field]
			}
		}
		return func() {
			if !hadComp {
				if o.Components != nil {
					delete(o.Components, prop.Component)
					if !hadComps && len(o.Components) == 0 {
						o.Components = nil
					}
				}
				return
			}
			m, ok := o.Components[prop.Component].(map[string]any)
			if !ok {
				return
			}
			if hadField {
				m[prop.Field] = origVal
			} else {
				delete(m, prop.Field)
			}
		}, true
	}
}

func makeBoundMaterialReader(states []*boundPartMatState, p animclip.Property) func() (float64, bool) {
	st := states[0]
	switch p.Name {
	case animclip.PropertyMaterialBaseColor:
		return func() (float64, bool) {
			return animclip.ColorValue(linearRGBAlphaToColor(st.baseRGB, clampUnitF32(st.init.BaseColor.W*st.baseColorAlpha))), true
		}
	case animclip.PropertyMaterialOpacity:
		return func() (float64, bool) { return float64(st.opacity), true }
	case animclip.PropertyMaterialMetallic:
		return func() (float64, bool) { return float64(st.mat.Metallic), true }
	case animclip.PropertyMaterialRoughness:
		return func() (float64, bool) { return float64(st.mat.Roughness), true }
	case animclip.PropertyMaterialEmissive:
		return func() (float64, bool) {
			return animclip.ColorValue(linearRGBAlphaToColor(st.emissiveRGB, 1)), true
		}
	case animclip.PropertyMaterialEmissiveStrength:
		return func() (float64, bool) { return float64(st.emissiveStrength), true }
	case animclip.PropertyMaterialUVOffsetX:
		return func() (float64, bool) { return float64(st.uvOffset[0]), true }
	case animclip.PropertyMaterialUVOffsetY:
		return func() (float64, bool) { return float64(st.uvOffset[1]), true }
	case animclip.PropertyMaterialUVScaleX:
		return func() (float64, bool) { return float64(st.uvScale[0]), true }
	case animclip.PropertyMaterialUVScaleY:
		return func() (float64, bool) { return float64(st.uvScale[1]), true }
	case animclip.PropertyMaterialUVRotation:
		return func() (float64, bool) { return float64(st.uvRotation), true }
	default:
		return nil
	}
}

func makeBoundMaterialSnapshot(states []*boundPartMatState, p animclip.Property) func() (func(), bool) {
	return func() (func(), bool) {
		switch p.Name {
		case animclip.PropertyMaterialBaseColor:
			origRGB := make([]math3d.Vec3, len(states))
			origA := make([]float32, len(states))
			for i, st := range states {
				origRGB[i] = st.baseRGB
				origA[i] = st.baseColorAlpha
			}
			return func() {
				for i, st := range states {
					st.baseRGB = origRGB[i]
					st.baseColorAlpha = origA[i]
					flushBoundPartBaseColor(st)
					flushBoundPartAlpha(st)
				}
			}, true
		case animclip.PropertyMaterialOpacity:
			orig := make([]float32, len(states))
			for i, st := range states {
				orig[i] = st.opacity
			}
			return func() {
				for i, st := range states {
					st.opacity = orig[i]
					flushBoundPartAlpha(st)
				}
			}, true
		case animclip.PropertyMaterialMetallic:
			orig := make([]float32, len(states))
			for i, st := range states {
				orig[i] = st.mat.Metallic
			}
			return func() {
				for i, st := range states {
					st.mat.Metallic = orig[i]
				}
			}, true
		case animclip.PropertyMaterialRoughness:
			orig := make([]float32, len(states))
			for i, st := range states {
				orig[i] = st.mat.Roughness
			}
			return func() {
				for i, st := range states {
					st.mat.Roughness = orig[i]
				}
			}, true
		case animclip.PropertyMaterialEmissive:
			orig := make([]math3d.Vec3, len(states))
			for i, st := range states {
				orig[i] = st.emissiveRGB
			}
			return func() {
				for i, st := range states {
					st.emissiveRGB = orig[i]
					flushBoundPartEmissive(st)
				}
			}, true
		case animclip.PropertyMaterialEmissiveStrength:
			orig := make([]float32, len(states))
			for i, st := range states {
				orig[i] = st.emissiveStrength
			}
			return func() {
				for i, st := range states {
					st.emissiveStrength = orig[i]
					flushBoundPartEmissive(st)
				}
			}, true
		case animclip.PropertyMaterialUVOffsetX:
			orig := make([]float32, len(states))
			for i, st := range states {
				orig[i] = st.uvOffset[0]
			}
			return func() {
				for i, st := range states {
					st.uvOffset[0] = orig[i]
					st.mat.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
				}
			}, true
		case animclip.PropertyMaterialUVOffsetY:
			orig := make([]float32, len(states))
			for i, st := range states {
				orig[i] = st.uvOffset[1]
			}
			return func() {
				for i, st := range states {
					st.uvOffset[1] = orig[i]
					st.mat.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
				}
			}, true
		case animclip.PropertyMaterialUVScaleX:
			orig := make([]float32, len(states))
			for i, st := range states {
				orig[i] = st.uvScale[0]
			}
			return func() {
				for i, st := range states {
					st.uvScale[0] = orig[i]
					st.mat.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
				}
			}, true
		case animclip.PropertyMaterialUVScaleY:
			orig := make([]float32, len(states))
			for i, st := range states {
				orig[i] = st.uvScale[1]
			}
			return func() {
				for i, st := range states {
					st.uvScale[1] = orig[i]
					st.mat.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
				}
			}, true
		case animclip.PropertyMaterialUVRotation:
			orig := make([]float32, len(states))
			for i, st := range states {
				orig[i] = st.uvRotation
			}
			return func() {
				for i, st := range states {
					st.uvRotation = orig[i]
					st.mat.UVRotation = orig[i]
				}
			}, true
		default:
			return nil, false
		}
	}
}

func makeBoundLightReader(st *boundLightState, p animclip.Property) func() (float64, bool) {
	switch p.Name {
	case animclip.PropertyLightColor:
		return func() (float64, bool) {
			if st.light.Doc.Color == "" {
				return animclip.ColorValue(core.Color(0xffffffff)), true
			}
			c, err := csscolor.Parse(st.light.Doc.Color)
			if err != nil {
				return animclip.ColorValue(core.Color(0xffffffff)), true
			}
			return animclip.ColorValue(c), true
		}
	case animclip.PropertyLightIntensity:
		return func() (float64, bool) { return float64(st.light.Doc.EffectiveIntensity()), true }
	case animclip.PropertyLightRange:
		return func() (float64, bool) { return float64(st.light.Doc.Range), true }
	case animclip.PropertyLightInnerCone:
		return func() (float64, bool) { return float64(st.innerDeg), true }
	case animclip.PropertyLightOuterCone:
		return func() (float64, bool) { return float64(st.outerDeg), true }
	default:
		return nil
	}
}

func makeBoundLightSnapshot(st *boundLightState, p animclip.Property) func() (func(), bool) {
	syncDoc := func() {
		if st.docObj != nil && st.docObj.Light != nil {
			*st.docObj.Light = *st.light.Doc.Clone()
		}
	}
	return func() (func(), bool) {
		switch p.Name {
		case animclip.PropertyLightColor:
			orig := st.light.Doc.Color
			origLinear := clonePtrVec3(st.light.Doc.ColorLinear)
			return func() {
				st.light.Doc.Color = orig
				st.light.Doc.ColorLinear = origLinear
				syncDoc()
			}, true
		case animclip.PropertyLightIntensity:
			var orig *float32
			if st.light.Doc.Intensity != nil {
				v := *st.light.Doc.Intensity
				orig = &v
			}
			return func() {
				st.light.Doc.Intensity = orig
				syncDoc()
			}, true
		case animclip.PropertyLightRange:
			orig := st.light.Doc.Range
			return func() {
				st.light.Doc.Range = orig
				syncDoc()
			}, true
		case animclip.PropertyLightInnerCone:
			origInner := st.innerDeg
			origDocInner := st.light.Doc.InnerCone
			return func() {
				st.innerDeg = origInner
				st.light.Doc.InnerCone = origDocInner
				syncDoc()
			}, true
		case animclip.PropertyLightOuterCone:
			origOuter := st.outerDeg
			var origDocOuter *float32
			if st.light.Doc.OuterCone != nil {
				v := *st.light.Doc.OuterCone
				origDocOuter = &v
			}
			return func() {
				st.outerDeg = origOuter
				st.light.Doc.OuterCone = origDocOuter
				syncDoc()
			}, true
		default:
			return nil, false
		}
	}
}

func makeBoundCameraReader(st *boundCameraState, p animclip.Property) func() (float64, bool) {
	switch p.Name {
	case animclip.PropertyCameraFOV:
		return func() (float64, bool) { return float64(st.cam.Doc.EffectiveFOV()), true }
	case animclip.PropertyCameraOrthoHeight:
		return func() (float64, bool) { return float64(st.cam.Doc.EffectiveOrthoHeight()), true }
	case animclip.PropertyCameraNear:
		return func() (float64, bool) { return float64(st.near), true }
	case animclip.PropertyCameraFar:
		return func() (float64, bool) { return float64(st.far), true }
	default:
		return nil
	}
}

func makeBoundCameraSnapshot(st *boundCameraState, p animclip.Property) func() (func(), bool) {
	syncDoc := func() {
		if st.docObj != nil && st.docObj.Camera != nil {
			*st.docObj.Camera = *st.cam.Doc.Clone()
		}
	}
	return func() (func(), bool) {
		switch p.Name {
		case animclip.PropertyCameraFOV:
			orig := st.cam.Doc.Clone()
			return func() {
				st.cam.Doc.FOV = orig.FOV
				st.cam.Doc.FocalLength = orig.FocalLength
				st.cam.Doc.SensorWidth = orig.SensorWidth
				st.cam.Doc.SensorHeight = orig.SensorHeight
				st.cam.Doc.SensorFit = orig.SensorFit
				syncDoc()
			}, true
		case animclip.PropertyCameraOrthoHeight:
			var orig *float32
			if st.cam.Doc.OrthoHeight != nil {
				v := *st.cam.Doc.OrthoHeight
				orig = &v
			}
			return func() {
				st.cam.Doc.OrthoHeight = orig
				syncDoc()
			}, true
		case animclip.PropertyCameraNear:
			origNear := st.near
			var origDocNear *float32
			if st.cam.Doc.Near != nil {
				v := *st.cam.Doc.Near
				origDocNear = &v
			}
			return func() {
				st.near = origNear
				st.cam.Doc.Near = origDocNear
				syncDoc()
			}, true
		case animclip.PropertyCameraFar:
			origFar := st.far
			var origDocFar *float32
			if st.cam.Doc.Far != nil {
				v := *st.cam.Doc.Far
				origDocFar = &v
			}
			return func() {
				st.far = origFar
				st.cam.Doc.Far = origDocFar
				syncDoc()
			}, true
		default:
			return nil, false
		}
	}
}

func linearRGBAlphaToColor(rgb math3d.Vec3, alpha float32) core.Color {
	r := linearChannelToSRGBByte(rgb.X)
	g := linearChannelToSRGBByte(rgb.Y)
	b := linearChannelToSRGBByte(rgb.Z)
	a := uint8(math.Round(float64(clampUnitF32(alpha)) * 255))
	return core.Color(uint32(r)<<24 | uint32(g)<<16 | uint32(b)<<8 | uint32(a))
}

func applyBoundRotation(node *scene3d.Node, docObj *sceneformat.ObjectDoc, rst *boundRotState) {
	rx := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, rst.rotX)
	ry := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, rst.rotY)
	rz := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, rst.rotZ)
	tr := node.Local
	tr.Rot = rz.Mul(ry).Mul(rx).Norm()
	node.SetLocal(tr)
	if docObj != nil {
		docObj.RotX = rst.rotX
		docObj.RotY = rst.rotY
		docObj.RotZ = rst.rotZ
	}
}

func eulerFromQuatZYX(q math3d.Quat) (x, y, z float32) {
	nx, ny, nz := q.Norm().Conj().ToEulerXYZ()
	return -nx, -ny, -nz
}

func applyBoundMaterial(states []*boundPartMatState, p animclip.Property, v float64) {
	switch p.Name {
	case animclip.PropertyMaterialBaseColor:
		rgb, a := colorToLinearRGBAlpha(p.Color(v))
		for _, st := range states {
			st.baseRGB = rgb
			st.baseColorAlpha = float32(a)
			flushBoundPartBaseColor(st)
			flushBoundPartAlpha(st)
		}
	case animclip.PropertyMaterialOpacity:
		op := clampUnitF32(float32(v))
		for _, st := range states {
			st.opacity = op
			flushBoundPartAlpha(st)
		}
	case animclip.PropertyMaterialMetallic:
		f := clampUnitF32(float32(v))
		for _, st := range states {
			st.mat.Metallic = f
		}
	case animclip.PropertyMaterialRoughness:
		f := clampUnitF32(float32(v))
		for _, st := range states {
			st.mat.Roughness = f
		}
	case animclip.PropertyMaterialEmissive:
		rgb, _ := colorToLinearRGBAlpha(p.Color(v))
		for _, st := range states {
			st.emissiveRGB = rgb
			flushBoundPartEmissive(st)
		}
	case animclip.PropertyMaterialEmissiveStrength:
		s := max(float32(v), 0)
		for _, st := range states {
			st.emissiveStrength = s
			flushBoundPartEmissive(st)
		}
	case animclip.PropertyMaterialUVOffsetX:
		f := float32(v)
		for _, st := range states {
			st.uvOffset[0] = f
			st.mat.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
		}
	case animclip.PropertyMaterialUVOffsetY:
		f := float32(v)
		for _, st := range states {
			st.uvOffset[1] = f
			st.mat.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
		}
	case animclip.PropertyMaterialUVScaleX:
		f := float32(v)
		for _, st := range states {
			st.uvScale[0] = f
			st.mat.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
		}
	case animclip.PropertyMaterialUVScaleY:
		f := float32(v)
		for _, st := range states {
			st.uvScale[1] = f
			st.mat.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
		}
	case animclip.PropertyMaterialUVRotation:
		f := float32(v)
		for _, st := range states {
			st.uvRotation = f
			st.mat.UVRotation = f
		}
	}
}

func flushBoundPartBaseColor(st *boundPartMatState) {
	st.mat.BaseColor.X = clampUnitF32(st.baseRGB.X * st.tintRGB.X)
	st.mat.BaseColor.Y = clampUnitF32(st.baseRGB.Y * st.tintRGB.Y)
	st.mat.BaseColor.Z = clampUnitF32(st.baseRGB.Z * st.tintRGB.Z)
}

func flushBoundPartAlpha(st *boundPartMatState) {
	w := clampUnitF32(st.init.BaseColor.W * clampUnitF32(st.baseColorAlpha) * clampUnitF32(st.opacity) * clampUnitF32(st.alpha))
	st.mat.BaseColor.W = w
	if w < 1 {
		st.mat.AlphaMode = render3d.AlphaBlend
	} else {
		st.mat.AlphaMode = st.init.AlphaMode
	}
}

func flushBoundPartEmissive(st *boundPartMatState) {
	str := max(st.emissiveStrength, 0)
	st.mat.Emissive = math3d.Vec3{
		X: max(st.emissiveRGB.X, 0) * str,
		Y: max(st.emissiveRGB.Y, 0) * str,
		Z: max(st.emissiveRGB.Z, 0) * str,
	}
}

func colorToLinearRGBAlpha(c core.Color) (math3d.Vec3, float64) {
	r, g, b, a := c.Components()
	return math3d.Vec3{
		X: render3d.SRGBToLinearChannel(float32(r)),
		Y: render3d.SRGBToLinearChannel(float32(g)),
		Z: render3d.SRGBToLinearChannel(float32(b)),
	}, a
}

func applyBoundLight(st *boundLightState, p animclip.Property, v float64) {
	l := st.light
	switch p.Name {
	case animclip.PropertyLightColor:
		// The animated CSS color replaces a full-precision ColorLinear, which would otherwise take precedence and hide the animation.
		l.Doc.Color = animclip.FormatColor(p.Color(v))
		l.Doc.ColorLinear = nil
	case animclip.PropertyLightIntensity:
		val := max(float32(v), 0)
		l.Doc.Intensity = &val
	case animclip.PropertyLightRange:
		l.Doc.Range = max(float32(v), 0)
	case animclip.PropertyLightInnerCone:
		st.innerDeg = float32(v)
		flushBoundSpotCones(st)
	case animclip.PropertyLightOuterCone:
		st.outerDeg = float32(v)
		flushBoundSpotCones(st)
	}
	if st.docObj != nil && st.docObj.Light != nil {
		*st.docObj.Light = *l.Doc.Clone()
	}
}

func flushBoundSpotCones(st *boundLightState) {
	if st.light.Doc.Kind != sceneformat.LightSpot {
		return
	}
	outer := min(max(st.outerDeg, minAnimOuterCone), 90)
	inner := max(st.innerDeg, 0)
	if inner >= outer {
		inner = math.Nextafter32(outer, 0)
	}
	o := outer
	st.light.Doc.OuterCone = &o
	st.light.Doc.InnerCone = inner
}

func applyBoundCamera(st *boundCameraState, p animclip.Property, v float64) {
	c := st.cam
	switch p.Name {
	case animclip.PropertyCameraFOV:
		fv := min(max(float32(v), 0.001), 179.999)
		c.Doc.FOV = &fv
		c.Doc.FocalLength = nil
		c.Doc.SensorWidth = nil
		c.Doc.SensorHeight = nil
		c.Doc.SensorFit = ""
	case animclip.PropertyCameraOrthoHeight:
		fv := max(float32(v), 0.001)
		c.Doc.OrthoHeight = &fv
	case animclip.PropertyCameraNear:
		st.near = float32(v)
		flushBoundCameraPlanes(st)
	case animclip.PropertyCameraFar:
		st.far = float32(v)
		flushBoundCameraPlanes(st)
	}
	if st.docObj != nil && st.docObj.Camera != nil {
		*st.docObj.Camera = *c.Doc.Clone()
	}
}

func flushBoundCameraPlanes(st *boundCameraState) {
	near := st.near
	if st.cam.Doc.EffectiveProjection() == sceneformat.ProjectionPerspective {
		near = max(near, 0.001)
	}
	far := max(st.far, near+0.001)
	nCopy, fCopy := near, far
	st.cam.Doc.Near = &nCopy
	st.cam.Doc.Far = &fCopy
}

func findBuiltLight(built *Built, id string, node *scene3d.Node) *Light {
	for _, l := range built.Lights {
		if l != nil && l.Object == id && l.ModelNode == "" {
			return l
		}
	}
	if node != nil {
		for _, l := range built.Lights {
			if l != nil && l.Node == node {
				return l
			}
		}
	}
	return nil
}

func findBuiltCamera(built *Built, id string, node *scene3d.Node) *Camera {
	for _, c := range built.Cameras {
		if c != nil && c.Object == id {
			return c
		}
	}
	if node != nil {
		for _, c := range built.Cameras {
			if c != nil && c.Node == node {
				return c
			}
		}
	}
	return nil
}

func collectDrawablesForTarget(built *Built, id string, node *scene3d.Node) []*Drawable {
	if built.Objects[id] != nil {
		var out []*Drawable
		for _, d := range built.Drawables {
			if d != nil && d.Object == id {
				out = append(out, d)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if node == nil {
		return nil
	}
	var out []*Drawable
	var walk func(cur *scene3d.Node)
	walk = func(cur *scene3d.Node) {
		if d, ok := scene3d.AttachmentAs[*Drawable](cur, AttachmentKey); ok && d != nil {
			out = append(out, d)
		}
		for _, ch := range cur.Children() {
			walk(ch)
		}
	}
	walk(node)
	return out
}

// collectMaterialsForTarget returns the Material of each part of the drawables under the target and the own material of each of their coarser LOD levels (PartLOD.Material), which material and alpha tracks animate alike, as cutscene.TimelinePlayer's do.
func collectMaterialsForTarget(built *Built, id string, node *scene3d.Node) []*Material {
	drawables := collectDrawablesForTarget(built, id, node)
	if len(drawables) == 0 {
		return nil
	}
	var out []*Material
	for _, d := range drawables {
		for pi := range d.Parts {
			p := &d.Parts[pi]
			out = append(out, &p.Material)
			for k := 1; k < len(p.LODs); k++ {
				if m := p.LODs[k].Material; m != nil {
					out = append(out, m)
				}
			}
		}
	}
	return out
}

func clonePtrVec3(v *[3]float32) *[3]float32 {
	if v == nil {
		return nil
	}
	out := *v
	return &out
}
