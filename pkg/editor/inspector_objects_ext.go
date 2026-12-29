package editor

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// EditObjectDoc applies fn to a clone of object id's SceneDoc entry (or records a typed sceneformat.ObjectOverride when id is inherited/instanced) as a single undoable History command, auto-upgrading Doc.Version to sceneformat.CurrentVersion when the updated object introduces version 4 features. It refuses an edit that leaves the scene invalid, so free-form inspector input cannot make the scene unsaveable.
func (e *Editor) EditObjectDoc(id, label string, fn func(*sceneformat.ObjectDoc)) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: no scene open")
	}
	if e.playing {
		return ErrPlaying
	}
	if err := e.checkAgentTouchLock(id); err != nil {
		return err
	}
	if err := e.checkSubLevelLock(id); err != nil {
		return err
	}
	if fn == nil {
		return nil
	}
	obj, _, _ := e.FindObject(id)
	if obj == nil {
		if info := e.ObjectOverrideInfo(id); info.Origin != ObjectLocal {
			return e.editObjectOverride(id, label, sceneformat.CurrentVersion, func(ov *sceneformat.ObjectOverride, resolved, _ *sceneformat.ObjectDoc) error {
				before := resolved.Clone()
				after := resolved.Clone()
				fn(&after)
				applyObjectDocDiffToOverride(ov, &before, &after)
				return nil
			})
		}
		return fmt.Errorf("editor: object %q not found in scene", id)
	}
	before := obj.Clone()
	after := obj.Clone()
	fn(&after)
	if reflect.DeepEqual(before, after) {
		return nil
	}
	ownerDoc := e.findObjectOwnerDoc(id)
	if ownerDoc == nil {
		ownerDoc = e.Doc
	}
	prevVersion := ownerDoc.Version
	nextVersion := prevVersion
	if nextVersion < sceneformat.CurrentVersion && (usesScene3DFeatures(&after) || hasFur(&after) || hasParticles(&after) || drawsModel(&after) || hasOccluder(&after)) {
		nextVersion = sceneformat.CurrentVersion
	}
	candidate := ownerDoc.Clone()
	if loc := locateObject(candidate, id); loc.obj != nil {
		*loc.obj = after.Clone()
	}
	candidate.Version = nextVersion
	if ownerDoc == e.Doc {
		if _, err := e.checkCandidateScene(candidate); err != nil {
			return fmt.Errorf("editor: %s: %w", label, err)
		}
	} else {
		if err := sceneformat.Validate(candidate); err != nil {
			return fmt.Errorf("editor: %s: %w", label, err)
		}
	}
	cmd := &editObjectDocCmd{
		ed:          e,
		id:          id,
		label:       label,
		before:      before,
		after:       after,
		prevVersion: prevVersion,
		nextVersion: nextVersion,
	}
	e.History.Execute(cmd)
	return nil
}

func applyObjectDocDiffToOverride(ov *sceneformat.ObjectOverride, before, after *sceneformat.ObjectDoc) {
	cloned := after.Clone()
	if !reflect.DeepEqual(before.Visible, after.Visible) {
		v := cloned.Visible == nil || *cloned.Visible
		ov.Visible = sceneformat.Bool(v)
	}
	if before.Modulate != after.Modulate {
		s := cloned.Modulate
		ov.Modulate = &s
	}
	if before.SelfModulate != after.SelfModulate {
		s := cloned.SelfModulate
		ov.SelfModulate = &s
	}
	if before.CastShadow != after.CastShadow {
		m := cloned.CastShadow
		ov.CastShadow = &m
	}
	if !reflect.DeepEqual(before.RayVisibility, after.RayVisibility) {
		ov.RayVisibility = cloned.RayVisibility
		if ov.RayVisibility == nil {
			// An override cannot remove the mapping, but an empty one means the same: every kind of ray sees the object.
			ov.RayVisibility = &sceneformat.RayVisibilityDoc{}
		}
	}
	if before.Holdout != after.Holdout {
		ov.Holdout = sceneformat.Bool(cloned.Holdout)
	}
	if before.ShadowCatcher != after.ShadowCatcher {
		ov.ShadowCatcher = sceneformat.Bool(cloned.ShadowCatcher)
	}
	if before.SkipOcclusion != after.SkipOcclusion {
		ov.SkipOcclusion = sceneformat.Bool(cloned.SkipOcclusion)
	}
	if before.ModelLights != after.ModelLights {
		ov.ModelLights = sceneformat.Bool(cloned.ModelLights)
	}
	if before.Terrain != after.Terrain {
		s := cloned.Terrain
		ov.Terrain = &s
	}
	if before.Layers != after.Layers {
		v := cloned.Layers
		ov.Layers = &v
	}
	if before.ExtraCullMargin != after.ExtraCullMargin {
		ov.ExtraCullMargin = sceneformat.Float32(cloned.ExtraCullMargin)
	}
	if !reflect.DeepEqual(before.VisibilityRange, after.VisibilityRange) {
		ov.VisibilityRange = cloned.VisibilityRange
	}
	if !reflect.DeepEqual(before.MorphWeights, after.MorphWeights) {
		cp := make(map[string]float32, len(cloned.MorphWeights))
		for k, v := range cloned.MorphWeights {
			cp[k] = v
		}
		ov.MorphWeights = &cp
	}
	if !reflect.DeepEqual(before.NodeMasks, after.NodeMasks) {
		// An empty map clears the object's node masks, so a removed map is recorded as one.
		cp := make(map[string]sceneformat.NodeMasksDoc, len(cloned.NodeMasks))
		for k, v := range cloned.NodeMasks {
			cp[k] = v.Clone()
		}
		ov.NodeMasks = &cp
	}
	if !reflect.DeepEqual(before.Lightmap, after.Lightmap) {
		ov.Lightmap = cloned.Lightmap
	}
	if !reflect.DeepEqual(before.Subdivide, after.Subdivide) {
		if cloned.Subdivide == nil {
			ov.Subdivide = &sceneformat.SubdivideOverride{Levels: 0}
		} else {
			ov.Subdivide = &sceneformat.SubdivideOverride{Levels: cloned.Subdivide.Levels}
		}
	}
	if !reflect.DeepEqual(before.Array, after.Array) {
		ov.Array = cloned.Array
	}
	if !reflect.DeepEqual(before.CSG, after.CSG) {
		ov.CSG = cloned.CSG
	}
	if !reflect.DeepEqual(before.FogVolume, after.FogVolume) {
		ov.FogVolume = cloned.FogVolume
	}
	if !reflect.DeepEqual(before.SmokeDomain, after.SmokeDomain) {
		ov.SmokeDomain = cloned.SmokeDomain
	}
	if !reflect.DeepEqual(before.Decal, after.Decal) {
		ov.Decal = cloned.Decal
	}
	if !reflect.DeepEqual(before.Label3D, after.Label3D) {
		ov.Label3D = cloned.Label3D
	}
	if !reflect.DeepEqual(before.Sprite3D, after.Sprite3D) {
		ov.Sprite3D = cloned.Sprite3D
	}
	if !reflect.DeepEqual(before.Particles3D, after.Particles3D) {
		ov.Particles3D = cloned.Particles3D
	}
	if !reflect.DeepEqual(before.Fur, after.Fur) {
		ov.Fur = cloned.Fur
	}
	if !reflect.DeepEqual(before.Path3D, after.Path3D) {
		ov.Path3D = cloned.Path3D
	}
	if !reflect.DeepEqual(before.Sound, after.Sound) {
		ov.Sound = cloned.Sound
	}
	if !reflect.DeepEqual(before.SoundZone, after.SoundZone) {
		ov.SoundZone = cloned.SoundZone
	}
}

type editObjectDocCmd struct {
	ed          *Editor
	id          string
	label       string
	before      sceneformat.ObjectDoc
	after       sceneformat.ObjectDoc
	prevVersion int
	nextVersion int
}

func (c *editObjectDocCmd) Label() string { return c.label }

func (c *editObjectDocCmd) Do() {
	if obj, _, _ := c.ed.FindObject(c.id); obj != nil {
		*obj = c.after.Clone()
		if owner := c.ed.findObjectOwnerDoc(c.id); owner != nil {
			owner.Version = c.nextVersion
		}
		c.ed.Status = c.label
	}
}

func (c *editObjectDocCmd) Undo() {
	if obj, _, _ := c.ed.FindObject(c.id); obj != nil {
		*obj = c.before.Clone()
		if owner := c.ed.findObjectOwnerDoc(c.id); owner != nil {
			owner.Version = c.prevVersion
		}
		c.ed.Status = "Undo " + c.label
	}
}

// inspectorExtendedObjectSections returns collapsible inspector sections covering sceneformat v4 object rendering, visibility, 3D modifiers, volumes, decals, fur, 3D particles/labels/sprites/paths, and spatial audio.
func inspectorExtendedObjectSections(
	cx *core.Scope,
	ed *Editor,
	rev *core.Signal[uint64],
	objID string,
	q string,
	filtering bool,
	disabled func() bool,
	fieldRow func(string, core.Node) core.Node,
) []core.Node {
	obj, _ := ed.FindResolvedObject(objID)
	if obj == nil {
		return nil
	}
	editDisabled := disabled
	fmtF := func(v float64) string { return strconv.FormatFloat(v, 'g', 6, 32) }
	fmtI := func(v float64) string { return strconv.Itoa(int(math.Round(v))) }

	var sections []core.Node

	// 1. Visibility & Rendering section (always available; shows relevant 2D/3D rendering controls).
	visTitle := ed.T("inspectorExt.section.rendering")
	if !filtering || matchesInspectorFilter(q, visTitle, "", "visible", "modulate", "tint", "shadow", "castShadow", "lightmap", "terrain", "layers", "occlusion", "cull") {
		visRows := []core.Node{
			fieldRow(ed.T("inspectorExt.visible"), SpecSwitch{
				TestID:   "inspector-obj-visible",
				Label:    ed.T("inspectorExt.visible"),
				Disabled: editDisabled,
				Checked: func() bool {
					_ = rev.Get()
					o, _ := ed.FindResolvedObject(objID)
					return o == nil || o.Visible == nil || *o.Visible
				},
				OnChange: func(on bool) {
					ed.report(ed.EditObjectDoc(objID, "Set visibility", func(o *sceneformat.ObjectDoc) {
						if on {
							o.Visible = nil
						} else {
							f := false
							o.Visible = &f
						}
					}))
				},
			}),
			fieldRow(ed.T("inspectorExt.modulate"), ui.Input{
				TestID:      "inspector-obj-modulate",
				Label:       ed.T("inspectorExt.modulate"),
				Placeholder: "#ffffff",
				Disabled:    editDisabled,
				Value: func() string {
					_ = rev.Get()
					if o, _ := ed.FindResolvedObject(objID); o != nil {
						return o.Modulate
					}
					return ""
				},
				OnSubmit: func(v string) {
					ed.report(ed.EditObjectDoc(objID, "Set modulate", func(o *sceneformat.ObjectDoc) {
						o.Modulate = strings.TrimSpace(v)
					}))
				},
			}),
			fieldRow(ed.T("inspectorExt.selfModulate"), ui.Input{
				TestID:      "inspector-obj-self-modulate",
				Label:       ed.T("inspectorExt.selfModulate"),
				Placeholder: "#ffffff",
				Disabled:    editDisabled,
				Value: func() string {
					_ = rev.Get()
					if o, _ := ed.FindResolvedObject(objID); o != nil {
						return o.SelfModulate
					}
					return ""
				},
				OnSubmit: func(v string) {
					ed.report(ed.EditObjectDoc(objID, "Set self-modulate", func(o *sceneformat.ObjectDoc) {
						o.SelfModulate = strings.TrimSpace(v)
					}))
				},
			}),
		}
		if ed.ViewMode == ViewMode3D || obj.Mesh != "" || obj.Model != "" || obj.CSG != nil || obj.Terrain != "" || obj.Lightmap != nil {
			visRows = append(visRows,
				fieldRow(ed.T("inspectorExt.castShadow"), ui.Select[string]{
					TestID:   "inspector-obj-cast-shadow",
					Label:    ed.T("inspectorExt.castShadow"),
					Disabled: editDisabled,
					Options: []ui.Option[string]{
						{Value: "", Label: "on"},
						{Value: string(sceneformat.CastShadowOff), Label: "off"},
						{Value: string(sceneformat.CastShadowDoubleSided), Label: "doubleSided"},
						{Value: string(sceneformat.CastShadowOnly), Label: "only"},
					},
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil {
							return string(o.CastShadow)
						}
						return ""
					},
					OnChange: func(v string) {
						ed.report(ed.EditObjectDoc(objID, "Set cast shadow", func(o *sceneformat.ObjectDoc) {
							o.CastShadow = sceneformat.CastShadowMode(v)
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.skipOcclusion"), SpecSwitch{
					TestID:   "inspector-obj-skip-occlusion",
					Label:    ed.T("inspectorExt.skipOcclusion"),
					Disabled: editDisabled,
					Checked: func() bool {
						_ = rev.Get()
						o, _ := ed.FindResolvedObject(objID)
						return o != nil && o.SkipOcclusion
					},
					OnChange: func(on bool) {
						ed.report(ed.EditObjectDoc(objID, "Set skip occlusion", func(o *sceneformat.ObjectDoc) {
							o.SkipOcclusion = on
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.lightmapStatic"), SpecSwitch{
					TestID:   "inspector-obj-lightmap-static",
					Label:    ed.T("inspectorExt.lightmapStatic"),
					Disabled: editDisabled,
					Checked: func() bool {
						_ = rev.Get()
						o, _ := ed.FindResolvedObject(objID)
						return o != nil && o.Lightmap != nil && o.Lightmap.Static
					},
					OnChange: func(on bool) {
						ed.report(ed.EditObjectDoc(objID, "Set lightmap static", func(o *sceneformat.ObjectDoc) {
							if on {
								if o.Lightmap == nil {
									o.Lightmap = &sceneformat.LightmapDoc{Static: true, TexelScale: 1}
								} else {
									o.Lightmap.Static = true
								}
							} else {
								o.Lightmap = nil
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.lightmapTexelScale"), ui.NumberInput{
					TestID:   "inspector-obj-lightmap-texel-scale",
					Label:    ed.T("inspectorExt.lightmapTexelScale"),
					Min:      0.1,
					Max:      16,
					Step:     0.25,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Lightmap != nil {
							return float64(o.Lightmap.EffectiveTexelScale())
						}
						return 1
					},
					OnChange: func(v float64) {
						if v <= 0 {
							v = 1
						}
						ed.report(ed.EditObjectDoc(objID, "Set lightmap texel scale", func(o *sceneformat.ObjectDoc) {
							if o.Lightmap == nil {
								o.Lightmap = &sceneformat.LightmapDoc{Static: true, TexelScale: float32(v)}
							} else {
								o.Lightmap.TexelScale = float32(v)
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.extraCullMargin"), ui.NumberInput{
					TestID:   "inspector-obj-extra-cull-margin",
					Label:    ed.T("inspectorExt.extraCullMargin"),
					Min:      0,
					Step:     0.5,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil {
							return float64(o.ExtraCullMargin)
						}
						return 0
					},
					OnChange: func(v float64) {
						ed.report(ed.EditObjectDoc(objID, "Set extra cull margin", func(o *sceneformat.ObjectDoc) {
							o.ExtraCullMargin = float32(max(0, v))
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.renderLayers"), ui.NumberInput{
					TestID:   "inspector-obj-render-layers",
					Label:    ed.T("inspectorExt.renderLayers"),
					Min:      0,
					Max:      1048575,
					Step:     1,
					Format:   fmtI,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil {
							return float64(o.Layers)
						}
						return 0
					},
					OnChange: func(v float64) {
						ed.report(ed.EditObjectDoc(objID, "Set 3D render layers", func(o *sceneformat.ObjectDoc) {
							o.Layers = uint32(max(0, int(math.Round(v))))
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.terrainPath"), ui.Input{
					TestID:      "inspector-obj-terrain",
					Label:       ed.T("inspectorExt.terrainPath"),
					Placeholder: "terrains/island.terrain.yaml",
					Disabled:    editDisabled,
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil {
							return o.Terrain
						}
						return ""
					},
					OnSubmit: func(v string) {
						v = strings.TrimSpace(v)
						ed.report(ed.EditObjectDoc(objID, "Set terrain", func(o *sceneformat.ObjectDoc) {
							o.Terrain = v
							if v != "" {
								o.Mesh = ""
								o.Model = ""
								o.GridMap = ""
							}
						}))
					},
				}),
			)
		}
		if obj.Model != "" {
			visRows = append(visRows,
				fieldRow(ed.T("inspectorExt.modelLights"), SpecSwitch{
					TestID:   "inspector-obj-model-lights",
					Label:    ed.T("inspectorExt.modelLights"),
					Disabled: editDisabled,
					Checked: func() bool {
						_ = rev.Get()
						o, _ := ed.FindResolvedObject(objID)
						return o != nil && o.ModelLights
					},
					OnChange: func(on bool) {
						ed.report(ed.EditObjectDoc(objID, "Set model lights", func(o *sceneformat.ObjectDoc) {
							o.ModelLights = on
						}))
					},
				}),
			)
		}
		sections = append(sections, inspectorTitledSection(
			cx, ed, rev, "rendering-ext", "", visTitle, "", len(visRows), nil, nil, nil, filtering, visRows,
		))
	}

	// 2. 3D Modifiers (Subdivide & Array) when object draws a mesh, model, or CSG.
	if obj.Mesh != "" || obj.Model != "" || obj.CSG != nil || obj.Subdivide != nil || obj.Array != nil {
		modTitle := ed.T("inspectorExt.section.modifiers")
		if !filtering || matchesInspectorFilter(q, modTitle, "", "subdivide", "array", "modifier", "morph") {
			modRows := []core.Node{
				fieldRow(ed.T("inspectorExt.subdivide"), ui.NumberInput{
					TestID:   "inspector-obj-subdivide",
					Label:    ed.T("inspectorExt.subdivide"),
					Min:      0,
					Max:      3,
					Step:     1,
					Format:   fmtI,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Subdivide != nil {
							return float64(o.Subdivide.Levels)
						}
						return 0
					},
					OnChange: func(v float64) {
						n := int(math.Round(v))
						if n < 0 {
							n = 0
						}
						if n > 3 {
							n = 3
						}
						ed.report(ed.EditObjectDoc(objID, "Set subdivide", func(o *sceneformat.ObjectDoc) {
							if n == 0 {
								o.Subdivide = nil
							} else {
								o.Subdivide = &sceneformat.SubdivideDoc{Levels: n}
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.arrayCount"), ui.NumberInput{
					TestID:   "inspector-obj-array-count",
					Label:    ed.T("inspectorExt.arrayCount"),
					Min:      0,
					Max:      128,
					Step:     1,
					Format:   fmtI,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Array != nil {
							return float64(o.Array.Count)
						}
						return 0
					},
					OnChange: func(v float64) {
						n := int(math.Round(v))
						if n < 0 {
							n = 0
						}
						ed.report(ed.EditObjectDoc(objID, "Set array count", func(o *sceneformat.ObjectDoc) {
							if n <= 1 {
								o.Array = nil
								return
							}
							if o.Array == nil {
								o.Array = &sceneformat.ArrayDoc{Count: n, Offset: [3]float32{2, 0, 0}}
							} else {
								o.Array.Count = n
							}
						}))
					},
				}),
			}
			if obj.Array != nil {
				modRows = append(modRows, fieldRow(ed.T("inspectorExt.arrayOffsetX"), ui.NumberInput{
					TestID:   "inspector-obj-array-offset-x",
					Label:    ed.T("inspectorExt.arrayOffsetX"),
					Step:     0.5,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Array != nil {
							return float64(o.Array.Offset[0])
						}
						return 0
					},
					OnChange: func(v float64) {
						ed.report(ed.EditObjectDoc(objID, "Set array offset X", func(o *sceneformat.ObjectDoc) {
							if o.Array != nil {
								o.Array.Offset[0] = float32(v)
							}
						}))
					},
				}), fieldRow(ed.T("inspectorExt.arrayOffsetY"), ui.NumberInput{
					TestID:   "inspector-array-offset-y",
					Label:    ed.T("inspectorExt.arrayOffsetY"),
					Step:     0.25,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Array != nil {
							return float64(o.Array.Offset[1])
						}
						return 0
					},
					OnChange: func(v float64) {
						ed.report(ed.EditObjectDoc(objID, "Set array offset Y", func(o *sceneformat.ObjectDoc) {
							if o.Array != nil {
								o.Array.Offset[1] = float32(v)
							}
						}))
					},
				}), fieldRow(ed.T("inspectorExt.arrayOffsetZ"), ui.NumberInput{
					TestID:   "inspector-array-offset-z",
					Label:    ed.T("inspectorExt.arrayOffsetZ"),
					Step:     0.25,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Array != nil {
							return float64(o.Array.Offset[2])
						}
						return 0
					},
					OnChange: func(v float64) {
						ed.report(ed.EditObjectDoc(objID, "Set array offset Z", func(o *sceneformat.ObjectDoc) {
							if o.Array != nil {
								o.Array.Offset[2] = float32(v)
							}
						}))
					},
				}))
			}
			sections = append(sections, inspectorTitledSection(
				cx, ed, rev, "modifiers3d", "", modTitle, "", len(modRows), nil, nil, nil, filtering, modRows,
			))
		}
	}

	// 2b. Morph Target Weights section (when the object carries morphWeights).
	if len(obj.MorphWeights) > 0 {
		mtTitle := ed.T("inspectorExt.section.morphWeights")
		if !filtering || matchesInspectorFilter(q, mtTitle, "", "morph", "blendshape", "weight") {
			keys := make([]string, 0, len(obj.MorphWeights))
			for k := range obj.MorphWeights {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			mtRows := make([]core.Node, 0, len(keys))
			for _, k := range keys {
				keyCopy := k
				mtRows = append(mtRows, fieldRow(keyCopy, ui.NumberInput{
					TestID:   "inspector-morph-" + keyCopy,
					Label:    keyCopy,
					Min:      0,
					Max:      1,
					Step:     0.05,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.MorphWeights != nil {
							return float64(o.MorphWeights[keyCopy])
						}
						return 0
					},
					OnChange: func(v float64) {
						ed.report(ed.EditObjectDoc(objID, "Set morph weight "+keyCopy, func(o *sceneformat.ObjectDoc) {
							if o.MorphWeights == nil {
								o.MorphWeights = map[string]float32{}
							}
							o.MorphWeights[keyCopy] = float32(max(0, min(1, v)))
						}))
					},
				}))
			}
			sections = append(sections, inspectorTitledSection(cx, ed, rev, "morphWeights", "", mtTitle, "", len(mtRows), nil, nil, nil, filtering, mtRows))
		}
	}

	// 3. CSG section
	if obj.CSG != nil {
		t := ed.T("inspectorExt.section.csg")
		if !filtering || matchesInspectorFilter(q, t, "", "csg", "boolean", "shape", "bevel") {
			csgRows := []core.Node{
				fieldRow(ed.T("inspectorExt.csgOp"), ui.Select[string]{
					TestID:   "inspector-csg-op",
					Label:    ed.T("inspectorExt.csgOp"),
					Disabled: editDisabled,
					Options: []ui.Option[string]{
						{Value: "", Label: "union"},
						{Value: "subtract", Label: "subtract"},
						{Value: "intersection", Label: "intersection"},
					},
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.CSG != nil {
							return o.CSG.Op
						}
						return ""
					},
					OnChange: func(v string) {
						ed.report(ed.EditObjectDoc(objID, "Set CSG op", func(o *sceneformat.ObjectDoc) {
							if o.CSG != nil {
								o.CSG.Op = v
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.csgShape"), ui.Select[string]{
					TestID:   "inspector-csg-shape",
					Label:    ed.T("inspectorExt.csgShape"),
					Disabled: editDisabled,
					Options: []ui.Option[string]{
						{Value: "", Label: "combiner"},
						{Value: "box", Label: "box"},
						{Value: "sphere", Label: "sphere"},
						{Value: "cylinder", Label: "cylinder"},
						{Value: "cone", Label: "cone"},
						{Value: "capsule", Label: "capsule"},
						{Value: "plane", Label: "plane"},
						{Value: "torus", Label: "torus"},
						{Value: "polygon", Label: "polygon"},
						{Value: "tube", Label: "tube"},
						{Value: "mesh", Label: "mesh"},
						{Value: "text", Label: "text"},
					},
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.CSG != nil {
							return o.CSG.Shape
						}
						return ""
					},
					OnChange: func(v string) {
						ed.report(ed.EditObjectDoc(objID, "Set CSG shape", func(o *sceneformat.ObjectDoc) {
							if o.CSG != nil {
								o.CSG.Shape = v
								if v == "box" && o.CSG.Size == ([3]float32{}) {
									o.CSG.Size = [3]float32{2, 2, 2}
								}
								if (v == "sphere" || v == "cylinder" || v == "cone" || v == "capsule" || v == "torus") && o.CSG.Radius <= 0 {
									o.CSG.Radius = 1
								}
								if (v == "cylinder" || v == "cone" || v == "capsule") && o.CSG.Height <= 0 {
									o.CSG.Height = 2
								}
								if v == "torus" && o.CSG.TubeRadius <= 0 {
									o.CSG.TubeRadius = 0.25
								}
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.csgBevel"), ui.NumberInput{
					TestID:   "inspector-csg-bevel",
					Label:    ed.T("inspectorExt.csgBevel"),
					Min:      0,
					Step:     0.05,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.CSG != nil {
							return float64(o.CSG.Bevel)
						}
						return 0
					},
					OnChange: func(v float64) {
						if v < 0 {
							v = 0
						}
						ed.report(ed.EditObjectDoc(objID, "Set CSG bevel", func(o *sceneformat.ObjectDoc) {
							if o.CSG != nil {
								o.CSG.Bevel = float32(v)
							}
						}))
					},
				}),
			}
			sections = append(sections, inspectorTitledSection(cx, ed, rev, "csg3d", "", t, "", len(csgRows), nil, nil, nil, filtering, csgRows))
		}
	}

	// 4. FogVolume section
	if obj.FogVolume != nil {
		t := ed.T("inspectorExt.section.fogVolume")
		if !filtering || matchesInspectorFilter(q, t, "", "fog", "volume", "density", "anisotropy") {
			fvRows := []core.Node{
				fieldRow(ed.T("inspectorExt.shape"), ui.Select[string]{
					TestID:   "inspector-fogvol-shape",
					Label:    ed.T("inspectorExt.shape"),
					Disabled: editDisabled,
					Options: []ui.Option[string]{
						{Value: string(sceneformat.FogVolumeBox), Label: "box"},
						{Value: string(sceneformat.FogVolumeEllipsoid), Label: "ellipsoid"},
						{Value: string(sceneformat.FogVolumeCylinder), Label: "cylinder"},
					},
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.FogVolume != nil {
							return string(o.FogVolume.EffectiveShape())
						}
						return string(sceneformat.FogVolumeBox)
					},
					OnChange: func(v string) {
						ed.report(ed.EditObjectDoc(objID, "Set fog volume shape", func(o *sceneformat.ObjectDoc) {
							if o.FogVolume != nil {
								o.FogVolume.Shape = sceneformat.FogVolumeShape(v)
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.density"), ui.NumberInput{
					TestID:   "inspector-fogvol-density",
					Label:    ed.T("inspectorExt.density"),
					Min:      0,
					Step:     0.05,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.FogVolume != nil && o.FogVolume.Density != nil {
							return float64(*o.FogVolume.Density)
						}
						return 0.3
					},
					OnChange: func(v float64) {
						if v < 0 {
							v = 0
						}
						ed.report(ed.EditObjectDoc(objID, "Set fog volume density", func(o *sceneformat.ObjectDoc) {
							if o.FogVolume != nil {
								o.FogVolume.Density = sceneformat.Float32(float32(v))
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.color"), ui.Input{
					TestID:      "inspector-fogvol-color",
					Label:       ed.T("inspectorExt.color"),
					Placeholder: "#ffffff",
					Disabled:    editDisabled,
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.FogVolume != nil {
							return o.FogVolume.Color
						}
						return ""
					},
					OnSubmit: func(v string) {
						ed.report(ed.EditObjectDoc(objID, "Set fog volume color", func(o *sceneformat.ObjectDoc) {
							if o.FogVolume != nil {
								o.FogVolume.Color = strings.TrimSpace(v)
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.anisotropy"), ui.NumberInput{
					TestID:   "inspector-fogvol-aniso",
					Label:    ed.T("inspectorExt.anisotropy"),
					Min:      -1,
					Max:      1,
					Step:     0.05,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.FogVolume != nil {
							return float64(o.FogVolume.Anisotropy)
						}
						return 0
					},
					OnChange: func(v float64) {
						if v < -1 {
							v = -1
						}
						if v > 1 {
							v = 1
						}
						ed.report(ed.EditObjectDoc(objID, "Set fog anisotropy", func(o *sceneformat.ObjectDoc) {
							if o.FogVolume != nil {
								o.FogVolume.Anisotropy = float32(v)
							}
						}))
					},
				}),
			}
			sections = append(sections, inspectorTitledSection(cx, ed, rev, "fogvol3d", "", t, "", len(fvRows), nil, nil, nil, filtering, fvRows))
		}
	}

	// 5. SmokeDomain section
	if obj.SmokeDomain != nil {
		t := ed.T("inspectorExt.section.smokeDomain")
		if !filtering || matchesInspectorFilter(q, t, "", "smoke", "fluid", "fire", "buoyancy", "vorticity") {
			smRows := []core.Node{
				fieldRow(ed.T("inspectorExt.resolution"), ui.NumberInput{
					TestID:   "inspector-smoke-res",
					Label:    ed.T("inspectorExt.resolution"),
					Min:      4,
					Max:      128,
					Step:     4,
					Format:   fmtI,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.SmokeDomain != nil && o.SmokeDomain.Resolution > 0 {
							return float64(o.SmokeDomain.Resolution)
						}
						return 32
					},
					OnChange: func(v float64) {
						n := int(math.Round(v))
						if n < 4 {
							n = 4
						}
						if n > 128 {
							n = 128
						}
						ed.report(ed.EditObjectDoc(objID, "Set smoke resolution", func(o *sceneformat.ObjectDoc) {
							if o.SmokeDomain != nil {
								o.SmokeDomain.Resolution = n
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.buoyancy"), ui.NumberInput{
					TestID:   "inspector-smoke-buoyancy",
					Label:    ed.T("inspectorExt.buoyancy"),
					Step:     0.1,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.SmokeDomain != nil {
							return float64(o.SmokeDomain.Buoyancy)
						}
						return 0
					},
					OnChange: func(v float64) {
						ed.report(ed.EditObjectDoc(objID, "Set smoke buoyancy", func(o *sceneformat.ObjectDoc) {
							if o.SmokeDomain != nil {
								o.SmokeDomain.Buoyancy = float32(v)
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.dissipation"), ui.NumberInput{
					TestID:   "inspector-smoke-dissipation",
					Label:    ed.T("inspectorExt.dissipation"),
					Min:      0,
					Step:     0.05,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.SmokeDomain != nil {
							return float64(o.SmokeDomain.Dissipation)
						}
						return 0
					},
					OnChange: func(v float64) {
						if v < 0 {
							v = 0
						}
						ed.report(ed.EditObjectDoc(objID, "Set smoke dissipation", func(o *sceneformat.ObjectDoc) {
							if o.SmokeDomain != nil {
								o.SmokeDomain.Dissipation = float32(v)
							}
						}))
					},
				}),
			}
			sections = append(sections, inspectorTitledSection(cx, ed, rev, "smoke3d", "", t, "", len(smRows), nil, nil, nil, filtering, smRows))
		}
	}

	// 6. Decal section
	if obj.Decal != nil {
		t := ed.T("inspectorExt.section.decal")
		if !filtering || matchesInspectorFilter(q, t, "", "decal", "texture", "normal", "unlit") {
			decRows := []core.Node{
				fieldRow(ed.T("material.field.texture"), ui.Input{
					TestID:      "inspector-decal-texture",
					Label:       ed.T("material.field.texture"),
					Placeholder: "textures/decal.png",
					Disabled:    editDisabled,
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Decal != nil {
							return o.Decal.Texture
						}
						return ""
					},
					OnSubmit: func(v string) {
						ed.report(ed.EditObjectDoc(objID, "Set decal texture", func(o *sceneformat.ObjectDoc) {
							if o.Decal != nil {
								o.Decal.Texture = strings.TrimSpace(v)
							}
						}))
					},
				}),
				fieldRow(ed.T("material.field.normalMap"), ui.Input{
					TestID:      "inspector-decal-normal",
					Label:       ed.T("material.field.normalMap"),
					Placeholder: "textures/decal_normal.png",
					Disabled:    editDisabled,
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Decal != nil {
							return o.Decal.Normal
						}
						return ""
					},
					OnSubmit: func(v string) {
						ed.report(ed.EditObjectDoc(objID, "Set decal normal map", func(o *sceneformat.ObjectDoc) {
							if o.Decal != nil {
								o.Decal.Normal = strings.TrimSpace(v)
							}
						}))
					},
				}),
				fieldRow(ed.T("material.field.unlit"), SpecSwitch{
					TestID:   "inspector-decal-unlit",
					Label:    ed.T("material.field.unlit"),
					Disabled: editDisabled,
					Checked: func() bool {
						_ = rev.Get()
						o, _ := ed.FindResolvedObject(objID)
						return o != nil && o.Decal != nil && o.Decal.Unlit
					},
					OnChange: func(on bool) {
						ed.report(ed.EditObjectDoc(objID, "Set decal unlit", func(o *sceneformat.ObjectDoc) {
							if o.Decal != nil {
								o.Decal.Unlit = on
							}
						}))
					},
				}),
			}
			sections = append(sections, inspectorTitledSection(cx, ed, rev, "decal3d", "", t, "", len(decRows), nil, nil, nil, filtering, decRows))
		}
	}

	// 7. Label3D section
	if obj.Label3D != nil {
		t := ed.T("inspectorExt.section.label3d")
		if !filtering || matchesInspectorFilter(q, t, "", "label", "text", "font", "billboard") {
			lRows := []core.Node{
				fieldRow(ed.T("inspectorExt.text"), ui.Input{
					TestID:   "inspector-label3d-text",
					Label:    ed.T("inspectorExt.text"),
					Disabled: editDisabled,
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Label3D != nil {
							return o.Label3D.Text
						}
						return ""
					},
					OnSubmit: func(v string) {
						ed.report(ed.EditObjectDoc(objID, "Set label3d text", func(o *sceneformat.ObjectDoc) {
							if o.Label3D != nil {
								o.Label3D.Text = v
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.size"), ui.NumberInput{
					TestID:   "inspector-label3d-size",
					Label:    ed.T("inspectorExt.size"),
					Min:      0.01,
					Step:     0.1,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Label3D != nil && o.Label3D.Size > 0 {
							return float64(o.Label3D.Size)
						}
						return 0.25
					},
					OnChange: func(v float64) {
						if v < 0.01 {
							v = 0.01
						}
						ed.report(ed.EditObjectDoc(objID, "Set label3d size", func(o *sceneformat.ObjectDoc) {
							if o.Label3D != nil {
								o.Label3D.Size = float32(v)
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.billboard"), SpecSwitch{
					TestID:   "inspector-label3d-billboard",
					Label:    ed.T("inspectorExt.billboard"),
					Disabled: editDisabled,
					Checked: func() bool {
						_ = rev.Get()
						o, _ := ed.FindResolvedObject(objID)
						return o != nil && o.Label3D != nil && o.Label3D.Billboard
					},
					OnChange: func(on bool) {
						ed.report(ed.EditObjectDoc(objID, "Set label3d billboard", func(o *sceneformat.ObjectDoc) {
							if o.Label3D != nil {
								o.Label3D.Billboard = on
							}
						}))
					},
				}),
			}
			sections = append(sections, inspectorTitledSection(cx, ed, rev, "label3d", "", t, "", len(lRows), nil, nil, nil, filtering, lRows))
		}
	}

	// 8. Sprite3D & Particles3D & Fur sections
	if obj.Sprite3D != nil {
		t := ed.T("inspectorExt.section.sprite3d")
		if !filtering || matchesInspectorFilter(q, t, "", "sprite3d", "billboard", "texture") {
			s3Rows := []core.Node{
				fieldRow(ed.T("material.field.texture"), ui.Input{
					TestID:   "inspector-sprite3d-tex",
					Label:    ed.T("material.field.texture"),
					Disabled: editDisabled,
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Sprite3D != nil {
							return o.Sprite3D.Texture
						}
						return ""
					},
					OnSubmit: func(v string) {
						ed.report(ed.EditObjectDoc(objID, "Set sprite3d texture", func(o *sceneformat.ObjectDoc) {
							if o.Sprite3D != nil {
								o.Sprite3D.Texture = strings.TrimSpace(v)
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.billboard"), ui.Select[string]{
					TestID:   "inspector-sprite3d-billboard",
					Label:    ed.T("inspectorExt.billboard"),
					Disabled: editDisabled,
					Options: []ui.Option[string]{
						{Value: "", Label: "enabled"},
						{Value: "axial", Label: "axial"},
						{Value: "fixed", Label: "fixed"},
					},
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Sprite3D != nil {
							return o.Sprite3D.Billboard
						}
						return ""
					},
					OnChange: func(v string) {
						ed.report(ed.EditObjectDoc(objID, "Set sprite3d billboard", func(o *sceneformat.ObjectDoc) {
							if o.Sprite3D != nil {
								o.Sprite3D.Billboard = v
							}
						}))
					},
				}),
			}
			sections = append(sections, inspectorTitledSection(cx, ed, rev, "sprite3d", "", t, "", len(s3Rows), nil, nil, nil, filtering, s3Rows))
		}
	}

	if obj.Particles3D != nil {
		t := ed.T("inspectorExt.section.particles3d")
		if !filtering || matchesInspectorFilter(q, t, "", "particles3d", "emitter", "effect", "vfx") {
			var effects3DKey string
			var effect3DFiles []string
			currentEffect3D := func() string {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Particles3D != nil {
					return o.Particles3D.Effect
				}
				return ""
			}
			p3Rows := []core.Node{
				fieldRow(ed.T("inspectorExt.file"), ui.Input{
					TestID:      "inspector-particles3d-file",
					Label:       ed.T("inspectorExt.file"),
					Placeholder: "vfx/sparks.particles3d.yaml",
					Disabled:    editDisabled,
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Particles3D != nil {
							return o.Particles3D.File
						}
						return ""
					},
					OnSubmit: func(v string) {
						trimmed := strings.TrimSpace(v)
						ed.report(ed.EditObjectDoc(objID, "Set particles3d file", func(o *sceneformat.ObjectDoc) {
							if o.Particles3D == nil {
								return
							}
							if trimmed == "" {
								o.Particles3D.File = ""
								if o.Particles3D.Effect == "" {
									o.Particles3D = nil
								}
								return
							}
							o.Particles3D.File = trimmed
							o.Particles3D.Effect = ""
							o.Particles3D.Params = nil
						}))
					},
				}),
				fieldRow(ed.T("inspectorEditExtra.effect"), ui.Select[string]{
					TestID:      "inspector-particles3d-effect",
					Label:       ed.T("inspectorEditExtra.particleEffect"),
					Placeholder: ed.T("inspectorEditExtra.none"),
					Searchable:  true,
					Disabled: func() bool {
						return editDisabled() || (!ed.canLoadEffects() && currentEffect3D() == "")
					},
					Style: core.Style{Width: core.Pct(100)},
					OptionsFunc: func() []ui.Option[string] {
						cur := currentEffect3D()
						if key := ed.ProjectPath + "\x00" + strconv.FormatUint(ed.filesRev, 10); key != effects3DKey {
							effects3DKey, effect3DFiles = key, ed.projectEffects()
						}
						var offered []string
						if ed.canLoadEffects() {
							offered = effect3DFiles
						}
						opts := make([]ui.Option[string], 0, len(offered)+1)
						listed := false
						for _, f := range offered {
							listed = listed || f == cur
							opts = append(opts, ui.Option[string]{Value: f, Label: f})
						}
						if cur != "" && !listed {
							opts = append([]ui.Option[string]{{Value: cur, Label: cur}}, opts...)
						}
						return opts
					},
					Value: currentEffect3D,
					OnChange: func(effect string) {
						ed.report(ed.EditObjectDoc(objID, "Set particles3d effect", func(o *sceneformat.ObjectDoc) {
							if o.Particles3D == nil {
								return
							}
							if effect == "" {
								o.Particles3D.Effect = ""
								o.Particles3D.Params = nil
								if o.Particles3D.File == "" {
									o.Particles3D = nil
								}
								return
							}
							if o.Particles3D.Effect != effect {
								o.Particles3D.Params = nil
							}
							o.Particles3D.Effect = effect
							o.Particles3D.File = ""
						}))
					},
					OnClear: func() {
						ed.report(ed.EditObjectDoc(objID, "Clear particles3d effect", func(o *sceneformat.ObjectDoc) {
							if o.Particles3D == nil {
								return
							}
							o.Particles3D.Effect = ""
							o.Particles3D.Params = nil
							if o.Particles3D.File == "" {
								o.Particles3D = nil
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.autostart"), SpecSwitch{
					TestID:   "inspector-particles3d-autostart",
					Label:    ed.T("inspectorExt.autostart"),
					Disabled: editDisabled,
					Checked: func() bool {
						_ = rev.Get()
						o, _ := ed.FindResolvedObject(objID)
						return o != nil && o.Particles3D != nil && o.Particles3D.Autostart
					},
					OnChange: func(on bool) {
						ed.report(ed.EditObjectDoc(objID, "Set particles3d autostart", func(o *sceneformat.ObjectDoc) {
							if o.Particles3D != nil {
								o.Particles3D.Autostart = on
							}
						}))
					},
				}),
			}
			// Read the effect without rev for the reason particlesFields gives: inspectorSchemaKey carries it.
			effPath := ""
			if o, _ := ed.FindResolvedObject(objID); o != nil && o.Particles3D != nil {
				effPath = o.Particles3D.Effect
			}
			if effPath != "" {
				p3Rows = append(p3Rows, effectParamsRows(
					ed, rev, "inspector-particles3d", effPath,
					func() map[string]any {
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Particles3D != nil {
							return o.Particles3D.Params
						}
						return nil
					},
					func(name string, val any) {
						ed.report(ed.EditObjectDoc(objID, "Set particles3d param "+name, func(o *sceneformat.ObjectDoc) {
							if o.Particles3D != nil && o.Particles3D.Effect != "" {
								if o.Particles3D.Params == nil {
									o.Particles3D.Params = make(map[string]any)
								}
								o.Particles3D.Params[name] = val
							}
						}))
					},
					func(name string) {
						ed.report(ed.EditObjectDoc(objID, "Reset particles3d param "+name, func(o *sceneformat.ObjectDoc) {
							if o.Particles3D != nil && len(o.Particles3D.Params) > 0 {
								delete(o.Particles3D.Params, name)
								if len(o.Particles3D.Params) == 0 {
									o.Particles3D.Params = nil
								}
							}
						}))
					},
					editDisabled,
					func(_ string, label string, control core.Node) core.Node {
						return fieldRow(label, control)
					},
				)...)
			}
			p3Rows = append(p3Rows, ui.Button{
				TestID:   "inspector-particles3d-edit-vfx",
				Text:     ed.T("particles3d.editVFX"),
				Label:    ed.T("particles3d.editVFXLabel"),
				Size:     ui.SizeSmall,
				Variant:  ui.ButtonSecondary,
				Disabled: editDisabled,
				OnPress: func() {
					o, _ := ed.FindResolvedObject(objID)
					if o != nil && o.Particles3D != nil && strings.TrimSpace(o.Particles3D.File) != "" {
						ed.report(ed.OpenParticles3DProjectFile(strings.TrimSpace(o.Particles3D.File)))
						return
					}
					ed.report(ed.NewParticles3D())
				},
			})
			sections = append(sections, inspectorTitledSection(cx, ed, rev, "particles3d", "", t, "", len(p3Rows), nil, nil, nil, filtering, p3Rows))
		}
	}

	if obj.Fur != nil {
		t := ed.T("inspectorExt.section.fur")
		if !filtering || matchesInspectorFilter(q, t, "", "fur", "hair", "strands") {
			fRows := []core.Node{
				fieldRow(ed.T("inspectorExt.count"), ui.NumberInput{
					TestID:   "inspector-fur-count",
					Label:    ed.T("inspectorExt.count"),
					Min:      1,
					Max:      200000,
					Step:     100,
					Format:   fmtI,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Fur != nil {
							return float64(o.Fur.Count)
						}
						return 100
					},
					OnChange: func(v float64) {
						n := int(math.Round(v))
						if n < 1 {
							n = 1
						}
						ed.report(ed.EditObjectDoc(objID, "Set fur count", func(o *sceneformat.ObjectDoc) {
							if o.Fur != nil {
								o.Fur.Count = n
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.length"), ui.NumberInput{
					TestID:   "inspector-fur-length",
					Label:    ed.T("inspectorExt.length"),
					Min:      0.005,
					Step:     0.02,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Fur != nil {
							return float64(o.Fur.Length)
						}
						return 0.1
					},
					OnChange: func(v float64) {
						if v < 0.005 {
							v = 0.005
						}
						ed.report(ed.EditObjectDoc(objID, "Set fur length", func(o *sceneformat.ObjectDoc) {
							if o.Fur != nil {
								o.Fur.Length = float32(v)
							}
						}))
					},
				}),
			}
			sections = append(sections, inspectorTitledSection(cx, ed, rev, "fur3d", "", t, "", len(fRows), nil, nil, nil, filtering, fRows))
		}
	}

	// 9. Path3D section
	if obj.Path3D != nil {
		t := ed.T("inspectorExt.section.path3d")
		if !filtering || matchesInspectorFilter(q, t, "", "path", "spline", "curve", "closed", "knot", "point", "tangent", "tilt", "bezier") {
			activeKnotIndex := func(ptsLen int) int {
				return ed.inspectedPath3DPoint(objID, ptsLen)
			}
			currentPoint := func() (sceneformat.Path3DPoint, int, bool) {
				o, _ := ed.FindResolvedObject(objID)
				if o == nil || o.Path3D == nil || len(o.Path3D.Points) == 0 {
					return sceneformat.Path3DPoint{}, 0, false
				}
				idx := activeKnotIndex(len(o.Path3D.Points))
				return o.Path3D.Points[idx], idx, true
			}
			vec3Field := func(prefix, label string, get func(sceneformat.Path3DPoint) [3]float32, set func(*sceneformat.Path3DPoint, int, float32)) core.Node {
				axes := [3]struct {
					name string
					tag  string
				}{
					{"X", "x"},
					{"Y", "y"},
					{"Z", "z"},
				}
				cells := make([]core.Node, 3)
				for axisIdx, ax := range axes {
					ai := axisIdx
					cells[ai] = core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        3,
							FlexGrow:   1,
							FlexBasis:  core.Pt(0),
							MinWidth:   core.Pt(0),
						},
						Children: []core.Node{
							core.Text{
								Content:  ax.name,
								MaxLines: 1,
								StyleFunc: func() core.Style {
									dynSpec := ed.Palette(cx)
									var col core.Color
									switch ai {
									case 0:
										col = dynSpec.AxisX
									case 1:
										col = dynSpec.AxisY
									default:
										col = dynSpec.AxisZ
									}
									return core.Style{
										FontSize:   10.5,
										FontWeight: core.FontWeightSemibold,
										Color:      col,
										FlexShrink: core.NoShrink,
									}
								},
							},
							ui.NumberInput{
								TestID:   prefix + "-" + ax.tag,
								Label:    label + " " + ax.name,
								Step:     0.25,
								Format:   fmtF,
								Disabled: editDisabled,
								Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Value: func() float64 {
									_ = rev.Get()
									pt, _, ok := currentPoint()
									if !ok {
										return 0
									}
									return float64(get(pt)[ai])
								},
								OnChange: func(v float64) {
									if math.IsNaN(v) || math.IsInf(v, 0) {
										return
									}
									pt, idx, ok := currentPoint()
									if !ok {
										return
									}
									set(&pt, ai, float32(v))
									ed.report(ed.SetPath3DPoint(objID, idx, pt))
								},
							},
						},
					}
				}
				return fieldRow(label, core.View{
					Style: core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        4,
						FlexGrow:   1,
					},
					Children: cells,
				})
			}

			knotChips := make([]core.Node, len(obj.Path3D.Points))
			for i := range obj.Path3D.Points {
				idx := i
				isActive := func() bool {
					_ = rev.Get()
					o, _ := ed.FindResolvedObject(objID)
					if o == nil || o.Path3D == nil {
						return false
					}
					return activeKnotIndex(len(o.Path3D.Points)) == idx
				}
				knotChips[i] = base.Button{
					TestID:   fmt.Sprintf("inspector-path3d-knot-%d", idx),
					Label:    fmt.Sprintf("%s #%d", ed.T("inspectorExt.path3dPoint"), idx),
					Selected: isActive,
					StyleFunc: func() core.Style {
						dynSpec := ed.Palette(cx)
						on := isActive()
						bg := dynSpec.Raised
						border := dynSpec.Line
						if on {
							bg = dynSpec.Accent.Fill
							border = dynSpec.Accent.Edge
						}
						return core.Style{
							Height:         core.Pt(24),
							Padding:        core.Symmetric(0, 8),
							CornerRadius:   5,
							Background:     bg,
							BorderWidth:    1,
							BorderColor:    border,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							FocusVisible:   dynSpec.FocusRing(2),
						}
					},
					OnPress: func(core.PressEvent) {
						ed.setInspectedPath3DPoint(objID, idx)
						ed.SelectPath3DPoint(objID, idx)
					},
					Children: []core.Node{
						core.Text{
							Content:  fmt.Sprintf("#%d", idx),
							MaxLines: 1,
							StyleFunc: func() core.Style {
								dynSpec := ed.Palette(cx)
								col := dynSpec.TextSecondary
								if isActive() {
									col = dynSpec.Accent.Fg
								}
								return core.Style{
									FontSize:   11,
									FontWeight: core.FontWeightSemibold,
									Color:      col,
								}
							},
						},
					},
				}
			}

			pathRows := []core.Node{
				fieldRow(ed.T("inspectorExt.closed"), SpecSwitch{
					TestID:   "inspector-path3d-closed",
					Label:    ed.T("inspectorExt.closed"),
					Disabled: editDisabled,
					Checked: func() bool {
						_ = rev.Get()
						o, _ := ed.FindResolvedObject(objID)
						return o != nil && o.Path3D != nil && o.Path3D.Closed
					},
					OnChange: func(on bool) {
						ed.report(ed.SetPath3DClosed(objID, on))
					},
				}),
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						ui.Button{
							TestID:   "inspector-path3d-add-pt",
							Text:     ed.T("inspectorExt.addPoint"),
							Size:     ui.SizeSmall,
							Variant:  ui.ButtonOutline,
							Disabled: editDisabled,
							OnPress: func() {
								_, err := ed.AddPath3DPoint(objID)
								ed.report(err)
							},
						},
						ui.Button{
							TestID:   "inspector-path3d-insert-pt",
							Text:     ed.T("inspectorExt.path3dInsert"),
							Size:     ui.SizeSmall,
							Variant:  ui.ButtonOutline,
							Disabled: editDisabled,
							OnPress: func() {
								o, _ := ed.FindResolvedObject(objID)
								if o == nil || o.Path3D == nil || len(o.Path3D.Points) < 2 {
									return
								}
								seg := activeKnotIndex(len(o.Path3D.Points))
								maxSeg := path3DSegmentCount(len(o.Path3D.Points), o.Path3D.Closed) - 1
								if seg > maxSeg {
									seg = maxSeg
								}
								ed.report(ed.InsertPath3DPoint(objID, seg, 0.5))
							},
						},
						ui.Button{
							TestID:  countedID("inspector-path3d-remove-pt", len(obj.Path3D.Points)),
							Text:    ed.T("inspectorExt.removePoint"),
							Size:    ui.SizeSmall,
							Variant: ui.ButtonGhost,
							Disabled: func() bool {
								_ = rev.Get()
								o, _ := ed.FindResolvedObject(objID)
								return editDisabled() || o == nil || o.Path3D == nil || len(o.Path3D.Points) <= 2
							},
							OnPress: func() {
								o, _ := ed.FindResolvedObject(objID)
								if o == nil || o.Path3D == nil || len(o.Path3D.Points) <= 2 {
									return
								}
								idx := activeKnotIndex(len(o.Path3D.Points))
								ed.report(ed.RemovePath3DPoint(objID, idx))
							},
						},
					},
				},
				fieldRow(ed.T("inspectorExt.path3dPoint"), ui.Wrap{
					Children: knotChips,
				}),
				vec3Field(
					"inspector-path3d-pt-p",
					ed.T("inspectorExt.path3dPos"),
					func(pt sceneformat.Path3DPoint) [3]float32 { return pt.P },
					func(pt *sceneformat.Path3DPoint, axis int, v float32) { pt.P[axis] = v },
				),
				vec3Field(
					"inspector-path3d-pt-in",
					ed.T("inspectorExt.path3dIn"),
					func(pt sceneformat.Path3DPoint) [3]float32 { return pt.In },
					func(pt *sceneformat.Path3DPoint, axis int, v float32) { pt.In[axis] = v },
				),
				vec3Field(
					"inspector-path3d-pt-out",
					ed.T("inspectorExt.path3dOut"),
					func(pt sceneformat.Path3DPoint) [3]float32 { return pt.Out },
					func(pt *sceneformat.Path3DPoint, axis int, v float32) { pt.Out[axis] = v },
				),
				fieldRow(ed.T("inspectorExt.path3dTilt"), ui.NumberInput{
					TestID:   "inspector-path3d-pt-tilt",
					Label:    ed.T("inspectorExt.path3dTilt"),
					Step:     5,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						pt, _, ok := currentPoint()
						if !ok {
							return 0
						}
						return float64(pt.Tilt)
					},
					OnChange: func(v float64) {
						if math.IsNaN(v) || math.IsInf(v, 0) {
							return
						}
						pt, idx, ok := currentPoint()
						if !ok {
							return
						}
						pt.Tilt = float32(v)
						ed.report(ed.SetPath3DPoint(objID, idx, pt))
					},
				}),
			}
			sections = append(sections, inspectorTitledSection(cx, ed, rev, "path3d", "", t, "", len(pathRows), nil, nil, nil, filtering, pathRows))
		}
	}

	// 10. Sound & SoundZone sections
	if obj.Sound != nil {
		t := ed.T("inspectorExt.section.sound")
		if !filtering || matchesInspectorFilter(q, t, "", "sound", "audio", "volume", "loop", "bus") {
			sndRows := []core.Node{
				fieldRow(ed.T("inspectorExt.file"), ui.Input{
					TestID:      "inspector-sound-file",
					Label:       ed.T("inspectorExt.file"),
					Placeholder: "audio/sfx.sound.yaml",
					Disabled:    editDisabled,
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Sound != nil {
							return o.Sound.Sound
						}
						return ""
					},
					OnSubmit: func(v string) {
						ed.report(ed.EditObjectDoc(objID, "Set sound file", func(o *sceneformat.ObjectDoc) {
							if o.Sound != nil {
								o.Sound.Sound = strings.TrimSpace(v)
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.volume"), ui.NumberInput{
					TestID:   "inspector-sound-volume",
					Label:    ed.T("inspectorExt.volume"),
					Min:      0,
					Max:      1,
					Step:     0.05,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Sound != nil && o.Sound.Volume > 0 {
							return float64(o.Sound.Volume)
						}
						return 1
					},
					OnChange: func(v float64) {
						if v < 0 {
							v = 0
						}
						if v > 1 {
							v = 1
						}
						ed.report(ed.EditObjectDoc(objID, "Set sound volume", func(o *sceneformat.ObjectDoc) {
							if o.Sound != nil {
								o.Sound.Volume = float32(v)
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.loop"), SpecSwitch{
					TestID:   "inspector-sound-loop",
					Label:    ed.T("inspectorExt.loop"),
					Disabled: editDisabled,
					Checked: func() bool {
						_ = rev.Get()
						o, _ := ed.FindResolvedObject(objID)
						return o != nil && o.Sound != nil && o.Sound.Loop
					},
					OnChange: func(on bool) {
						ed.report(ed.EditObjectDoc(objID, "Set sound loop", func(o *sceneformat.ObjectDoc) {
							if o.Sound != nil {
								o.Sound.Loop = on
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.autoplay"), SpecSwitch{
					TestID:   "inspector-sound-autoplay",
					Label:    ed.T("inspectorExt.autoplay"),
					Disabled: editDisabled,
					Checked: func() bool {
						_ = rev.Get()
						o, _ := ed.FindResolvedObject(objID)
						return o != nil && o.Sound != nil && o.Sound.Autoplay
					},
					OnChange: func(on bool) {
						ed.report(ed.EditObjectDoc(objID, "Set sound autoplay", func(o *sceneformat.ObjectDoc) {
							if o.Sound != nil {
								o.Sound.Autoplay = on
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.soundRange"), core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						ui.NumberInput{
							TestID:   "inspector-sound-near",
							Label:    ed.T("inspectorExt.soundNear"),
							Min:      0,
							Step:     0.5,
							Format:   fmtF,
							Disabled: editDisabled,
							Value: func() float64 {
								_ = rev.Get()
								if o, _ := ed.FindResolvedObject(objID); o != nil && o.Sound != nil {
									return float64(o.Sound.Near)
								}
								return 0
							},
							OnChange: func(v float64) {
								ed.report(ed.EditObjectDoc(objID, "Set sound near", func(o *sceneformat.ObjectDoc) {
									if o.Sound != nil {
										o.Sound.Near = float32(max(0, v))
									}
								}))
							},
						},
						ui.NumberInput{
							TestID:   "inspector-sound-far",
							Label:    ed.T("inspectorExt.soundFar"),
							Min:      0,
							Step:     1,
							Format:   fmtF,
							Disabled: editDisabled,
							Value: func() float64 {
								_ = rev.Get()
								if o, _ := ed.FindResolvedObject(objID); o != nil && o.Sound != nil {
									return float64(o.Sound.Far)
								}
								return 0
							},
							OnChange: func(v float64) {
								ed.report(ed.EditObjectDoc(objID, "Set sound far", func(o *sceneformat.ObjectDoc) {
									if o.Sound != nil {
										o.Sound.Far = float32(max(0, v))
									}
								}))
							},
						},
					},
				}),
			}
			sections = append(sections, inspectorTitledSection(cx, ed, rev, "sound-emitter", "", t, "", len(sndRows), nil, nil, nil, filtering, sndRows))
		}
	}

	if obj.SoundZone != nil {
		t := ed.T("inspectorExt.section.soundZone")
		if !filtering || matchesInspectorFilter(q, t, "", "sound", "zone", "reverb", "bus") {
			szRows := []core.Node{
				fieldRow(ed.T("inspectorExt.bus"), ui.Input{
					TestID:      "inspector-soundzone-bus",
					Label:       ed.T("inspectorExt.bus"),
					Placeholder: ed.T("inspectorExt.soundZoneBusPlaceholder"),
					Disabled:    editDisabled,
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.SoundZone != nil {
							return o.SoundZone.Bus
						}
						return ""
					},
					OnSubmit: func(v string) {
						ed.report(ed.EditObjectDoc(objID, "Set sound zone bus", func(o *sceneformat.ObjectDoc) {
							if o.SoundZone != nil {
								o.SoundZone.Bus = strings.TrimSpace(v)
							}
						}))
					},
				}),
				fieldRow(ed.T("inspectorExt.reverbSend"), ui.NumberInput{
					TestID:   "inspector-soundzone-reverb",
					Label:    ed.T("inspectorExt.reverbSend"),
					Min:      0,
					Max:      1,
					Step:     0.05,
					Format:   fmtF,
					Disabled: editDisabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.SoundZone != nil {
							return float64(o.SoundZone.ReverbSend)
						}
						return 0
					},
					OnChange: func(v float64) {
						if v < 0 {
							v = 0
						}
						if v > 1 {
							v = 1
						}
						ed.report(ed.EditObjectDoc(objID, "Set sound zone reverb", func(o *sceneformat.ObjectDoc) {
							if o.SoundZone != nil {
								o.SoundZone.ReverbSend = float32(v)
							}
						}))
					},
				}),
			}
			sections = append(sections, inspectorTitledSection(cx, ed, rev, "sound-zone", "", t, "", len(szRows), nil, nil, nil, filtering, szRows))
		}
	}

	return sections
}
