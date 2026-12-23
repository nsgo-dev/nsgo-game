package assetcheck

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
	"go.yaml.in/yaml/v3"
	"golang.org/x/image/font/sfnt"
)

// collectSubLevelFiles marks every scene path referenced via dataLayers[*].file so standalone scene checks defer cross-sublevel FieldObject validation to their composing host scene.
func (c *checker) collectSubLevelFiles(scenes []string) {
	for _, p := range scenes {
		data, err := fs.ReadFile(c.fsys, p)
		if err != nil {
			continue
		}
		doc, err := sceneformat.Parse(data)
		if err != nil {
			continue
		}
		proj := c.projectRoot(path.Dir(p))
		for _, dl := range doc.DataLayers {
			if dl.File == "" {
				continue
			}
			target := path.Clean(dl.File)
			if proj != "." {
				target = path.Join(proj, target)
			}
			c.subLevelFiles[target] = true
		}
	}
}

// checkSubLevelObjectFieldRefs validates FieldObject component fields on every file-backed sub-level composed by doc against objIDs, reporting diagnostics at each sub-level's own file, line and column.
func (s *sceneCheck) checkSubLevelObjectFieldRefs(doc *sceneformat.SceneDoc, reg *sceneformat.ComponentRegistry, objIDs map[string]bool, visited map[string]bool) {
	if reg == nil || objIDs == nil {
		return
	}
	for _, dl := range doc.DataLayers {
		if dl.File == "" {
			continue
		}
		subPath := path.Clean(dl.File)
		if s.project != "." {
			subPath = path.Join(s.project, subPath)
		}
		if visited[subPath] {
			continue
		}
		visited[subPath] = true
		data, err := fs.ReadFile(s.fsys, subPath)
		if err != nil {
			continue
		}
		subDoc, err := sceneformat.Parse(data)
		if err != nil {
			continue
		}
		var subRoot yaml.Node
		if err := yaml.Unmarshal(data, &subRoot); err != nil {
			continue
		}
		subCheck := &sceneCheck{
			checker: s.checker,
			path:    subPath,
			root:    &subRoot,
			lines:   yamlLineCount(data),
			project: s.project,
			doc:     subDoc,
		}
		subCheck.checkSceneObjectFieldRefs(subDoc, reg, objIDs)
		subCheck.checkSubLevelObjectFieldRefs(subDoc, reg, objIDs, visited)
	}
}

// checkScene checks the scene file at p: that sceneformat parses and validates it, and that what it refers to exists and loads.
func (c *checker) checkScene(p string) {
	if c.checked[p] {
		return
	}
	c.checked[p] = true
	c.report.Scenes++
	data, ok := c.readFile(p)
	if !ok {
		return
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		c.report.Connections += yamlConnectionsCount(data)
		c.yamlError(p, data, err)
		return
	}
	c.report.Connections += len(doc.Connections)
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		c.yamlError(p, data, err) // Parse read it, so this does not happen.
		return
	}
	s := &sceneCheck{checker: c, path: p, root: &root, lines: yamlLineCount(data), project: c.projectRoot(path.Dir(p)), doc: doc}
	if !doc.RefersToScenes() {
		s.path3DObjects = make(map[string]bool)
		for i := range doc.Layers {
			sceneformat.WalkObjects(doc.Layers[i].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
				if o.Path3D != nil {
					s.path3DObjects[o.ID] = true
				}
				return true
			})
		}
	}
	if doc.Environment != nil && doc.Environment.Sky != nil && doc.Environment.Sky.HDR != "" {
		s.skyHDR(doc.Environment.Sky.HDR, "environment", "sky", "hdr")
	}
	for i := range doc.Parameters {
		p := &doc.Parameters[i]
		if p.Type == sceneformat.ParameterAsset {
			if ref, ok := p.Default.(string); ok && ref != "" {
				s.checkParameterAsset(p, ref, "parameters", strconv.Itoa(i), "default")
			}
		}
	}
	if doc.Environment != nil && doc.Environment.Adjustments != nil && doc.Environment.Adjustments.LUT != "" {
		s.colorLUT(doc.Environment.Adjustments.LUT, "environment", "adjustments", "lut")
	}
	for _, name := range slices.Sorted(maps.Keys(doc.Tilemaps)) {
		s.tilemap(doc.Tilemaps[name], "tilemaps", name)
	}
	for i := range doc.Layers {
		l := &doc.Layers[i]
		li := strconv.Itoa(i)
		if l.Tilemap != nil && !l.Tilemap.IsRef() {
			s.tilemap(l.Tilemap, "layers", li, "tilemap")
		}
		s.objects(l.Objects, "layers", li, "objects")
	}
	ownLocalWarn, ownDirWarn, ownSpotShadowWarn := s.checkSceneLights(doc)
	ownDecalWarn := s.checkSceneDecals(doc)
	var varsDoc *flow.VarsDoc
	if pv := c.varsByRoot[s.project]; pv != nil {
		varsDoc = pv.doc
	}
	registry := c.components
	if registry != nil || varsDoc != nil {
		// Parse has accepted the file, so what the registry or vars add can only be a component or connection error, which names its line. Its connections are not checked against components that break their types.
		if _, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{Components: registry, Vars: varsDoc}); err != nil {
			// Typed field errors (FieldObject/FieldScene/FieldResource/FieldColor) are reported below across every object and field without duplicating the first one.
			if !isTypedComponentFieldError(err, c.components) {
				s.located(err)
			}
			registry = nil
		}
		var ownIDs map[string]bool
		if !doc.RefersToScenes() && !c.subLevelFiles[p] {
			ownIDs = make(map[string]bool)
			for i := range doc.Layers {
				sceneformat.WalkObjects(doc.Layers[i].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
					ownIDs[o.ID] = true
					return true
				})
			}
		}
		s.checkSceneTypedComponentFields(doc, c.components, ownIDs)
	}
	hasRagdollReg := false
	if registry != nil {
		_, hasRagdollReg = registry.Lookup(sceneformat.Ragdoll3DComponentName)
	}
	if !hasRagdollReg {
		if !doc.RefersToScenes() {
			for _, d := range sceneformat.CheckRagdoll3DNodes(&root, doc, registry == nil) {
				s.problemOnObject(s.path, min(d.Line, s.lines), d.Column, d.Object, "%s", d.Message)
			}
		}
	}
	if physLayers := c.projectPhysicsLayers(s.project); physLayers != nil {
		if _, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{PhysicsLayers: physLayers}); err != nil {
			c.yamlError(p, data, err)
		}
	}
	if visLayers := c.projectVisibilityLayers(s.project); visLayers != nil {
		if _, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{VisibilityLayers: visLayers}); err != nil {
			c.yamlError(p, data, err)
		}
	}
	if doc.RefersToScenes() {
		s.sceneRefs(doc, registry, varsDoc, ownLocalWarn, ownDirWarn, ownSpotShadowWarn, ownDecalWarn)
	} else {
		s.checkSceneLightmapSidecar(doc)
	}
	if !doc.RefersToScenes() && doc.Partition != nil {
		s.checkPartition(doc, 0)
	}
}

func (c *checker) projectPhysicsLayers(root string) *sceneformat.PhysicsLayerTable {
	if c.physLayersByRoot == nil {
		c.physLayersByRoot = make(map[string]*sceneformat.PhysicsLayerTable)
	}
	if tbl, ok := c.physLayersByRoot[root]; ok {
		return tbl
	}
	var tbl *sceneformat.PhysicsLayerTable
	p := project.FileName
	if root != "." {
		p = path.Join(root, project.FileName)
	}
	if data, err := fs.ReadFile(c.fsys, p); err == nil {
		if f, err := project.Parse(data); err == nil {
			tbl = f.PhysicsLayerTable()
			if tbl == nil {
				// Project exists without physics.layers: reject any named physics layer reference.
				tbl = sceneformat.MustPhysicsLayerTable(nil)
			}
		}
	}
	c.physLayersByRoot[root] = tbl
	return tbl
}

func (c *checker) projectVisibilityLayers(root string) *sceneformat.VisibilityLayerTable {
	if c.visLayersByRoot == nil {
		c.visLayersByRoot = make(map[string]*sceneformat.VisibilityLayerTable)
	}
	if tbl, ok := c.visLayersByRoot[root]; ok {
		return tbl
	}
	var tbl *sceneformat.VisibilityLayerTable
	p := project.FileName
	if root != "." {
		p = path.Join(root, project.FileName)
	}
	if data, err := fs.ReadFile(c.fsys, p); err == nil {
		if f, err := project.Parse(data); err == nil {
			tbl = f.VisibilityLayerTable()
		}
	}
	c.visLayersByRoot[root] = tbl
	return tbl
}

// located records err, a *sceneformat.ComponentError or *sceneformat.ConnectionError that names its line and column in the scene, at that position.
func (s *sceneCheck) located(err error) {
	if ce, ok := errors.AsType[*sceneformat.ComponentError](err); ok {
		e := *ce
		e.File, e.Line, e.Column = "", 0, 0
		s.problemOnObject(s.path, min(ce.Line, s.lines), ce.Column, ce.Object, "%v", &e)
		return
	}
	if ce, ok := errors.AsType[*sceneformat.ConnectionError](err); ok {
		e := *ce
		e.File, e.Line, e.Column = "", 0, 0
		obj := connectionErrorObject(ce)
		s.problemOnObject(s.path, min(ce.Line, s.lines), ce.Column, obj, "%v", &e)
		return
	}
	if le, ok := loaderr.As(err); ok {
		msg := (&loaderr.Error{Field: le.Field, Problem: le.Problem, Expected: le.Expected, Err: le.Err}).Error()
		s.problemAt(s.path, min(le.Line, s.lines), le.Column, "%s", msg)
		return
	}
	s.problem(s.path, 0, "%v", err)
}

func isTypedComponentFieldKind(k sceneformat.FieldKind) bool {
	switch k {
	case sceneformat.FieldObject, sceneformat.FieldScene, sceneformat.FieldResource, sceneformat.FieldColor:
		return true
	default:
		return false
	}
}

func isTypedComponentFieldError(err error, reg *sceneformat.ComponentRegistry) bool {
	if reg == nil {
		return false
	}
	ce, ok := errors.AsType[*sceneformat.ComponentError](err)
	if !ok || ce.Component == "" || ce.Field == "" {
		return false
	}
	ct, ok := reg.Lookup(ce.Component)
	if !ok {
		return false
	}
	f, ok := ct.Field(ce.Field)
	return ok && isTypedComponentFieldKind(f.Kind)
}

// checkSceneTypedComponentFields validates FieldObject (when objIDs is non-nil), FieldScene, FieldResource and FieldColor component fields across every object of doc with exact file, line and column diagnostics.
func (s *sceneCheck) checkSceneTypedComponentFields(doc *sceneformat.SceneDoc, reg *sceneformat.ComponentRegistry, objIDs map[string]bool) {
	if reg == nil {
		return
	}
	var walk func(objs []sceneformat.ObjectDoc, steps []string)
	walk = func(objs []sceneformat.ObjectDoc, steps []string) {
		for j := range objs {
			o := &objs[j]
			op := append(slices.Clip(steps), strconv.Itoa(j))
			if len(o.Components) > 0 {
				s.checkComponentMapTypedFields(o.ID, o.Components, reg, objIDs, append(slices.Clip(op), "components"))
			}
			walk(o.Children, append(slices.Clip(op), "children"))
		}
	}
	for li := range doc.Layers {
		walk(doc.Layers[li].Objects, []string{"layers", strconv.Itoa(li), "objects"})
	}
}

// checkSceneObjectFieldRefs validates FieldObject component fields on doc's own objects against objIDs (the resolved scene's full object set).
func (s *sceneCheck) checkSceneObjectFieldRefs(doc *sceneformat.SceneDoc, reg *sceneformat.ComponentRegistry, objIDs map[string]bool) {
	if reg == nil || objIDs == nil {
		return
	}
	var walk func(objs []sceneformat.ObjectDoc, steps []string)
	walk = func(objs []sceneformat.ObjectDoc, steps []string) {
		for j := range objs {
			o := &objs[j]
			op := append(slices.Clip(steps), strconv.Itoa(j))
			if len(o.Components) > 0 {
				s.checkComponentMapObjectFields(o.ID, o.Components, reg, objIDs, append(slices.Clip(op), "components"))
			}
			walk(o.Children, append(slices.Clip(op), "children"))
		}
	}
	for li := range doc.Layers {
		walk(doc.Layers[li].Objects, []string{"layers", strconv.Itoa(li), "objects"})
	}
}

func (s *sceneCheck) checkComponentMapObjectFields(objID string, comps map[string]any, reg *sceneformat.ComponentRegistry, objIDs map[string]bool, compSteps []string) {
	for _, compName := range slices.Sorted(maps.Keys(comps)) {
		ct, ok := reg.Lookup(compName)
		if !ok {
			continue
		}
		m, ok := comps[compName].(map[string]any)
		if !ok {
			continue
		}
		for _, f := range ct.Fields {
			if f.Kind != sceneformat.FieldObject {
				continue
			}
			raw, present := m[f.Name]
			var target string
			steps := append(slices.Clip(compSteps), compName)
			if present {
				norm, err := reg.CheckField(compName, f.Name, raw)
				if err != nil {
					continue
				}
				target, _ = norm.(string)
				steps = append(steps, f.Name)
			} else {
				target, _ = f.Default.(string)
			}
			if target != "" && !objIDs[target] {
				line, col := s.pos(steps...)
				s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: unknown object %q in scene", objID, compName, f.Name, target)
			}
		}
	}
}

func (s *sceneCheck) checkComponentMapTypedFields(objID string, comps map[string]any, reg *sceneformat.ComponentRegistry, objIDs map[string]bool, compSteps []string) {
	for _, compName := range slices.Sorted(maps.Keys(comps)) {
		ct, ok := reg.Lookup(compName)
		if !ok {
			continue
		}
		m, ok := comps[compName].(map[string]any)
		if !ok {
			continue
		}
		for _, f := range ct.Fields {
			switch f.Kind {
			case sceneformat.FieldObject, sceneformat.FieldScene, sceneformat.FieldResource, sceneformat.FieldColor:
			default:
				continue
			}
			raw, present := m[f.Name]
			var val string
			steps := append(slices.Clip(compSteps), compName)
			if present {
				steps = append(steps, f.Name)
				norm, err := reg.CheckField(compName, f.Name, raw)
				if err != nil {
					line, col := s.pos(steps...)
					if ce, ok := errors.AsType[*sceneformat.ComponentError](err); ok {
						e := *ce
						e.File, e.Line, e.Column, e.Object = "", 0, 0, objID
						s.problemOnObject(s.path, line, col, objID, "%v", &e)
					} else {
						s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: %v", objID, compName, f.Name, err)
					}
					continue
				}
				val, _ = norm.(string)
			} else {
				val, _ = f.Default.(string)
			}
			if val == "" {
				continue
			}
			switch f.Kind {
			case sceneformat.FieldObject:
				if objIDs != nil && !objIDs[val] {
					line, col := s.pos(steps...)
					s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: unknown object %q in scene", objID, compName, f.Name, val)
				}
			case sceneformat.FieldScene:
				s.componentSceneField(objID, compName, f.Name, val, steps...)
			case sceneformat.FieldResource:
				s.componentResourceField(objID, compName, f.Name, f.ResourceKind, val, steps...)
			}
		}
	}
}

func (s *sceneCheck) componentSceneField(objID, compName, fieldName, ref string, steps ...string) {
	line, col := s.pos(steps...)
	p, err := resolve(s.project, ref)
	if err != nil {
		s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: scene %v", objID, compName, fieldName, err)
		return
	}
	if err := s.fileMissing(p); err != nil {
		s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: scene %q: %v%s", objID, compName, fieldName, ref, err, s.movedHint(s.project, p, err))
		return
	}
	data, err := fs.ReadFile(s.fsys, p)
	if err != nil {
		s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: scene %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
		return
	}
	if _, err := sceneformat.Parse(data); err != nil {
		s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: scene %q does not parse as a scene: %v", objID, compName, fieldName, ref, err)
	}
}

func (s *sceneCheck) componentResourceField(objID, compName, fieldName, resourceKind, ref string, steps ...string) {
	line, col := s.pos(steps...)
	p, err := resolve(s.project, ref)
	if err != nil {
		s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %v", objID, compName, fieldName, err)
		return
	}
	if err := s.fileMissing(p); err != nil {
		s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v%s", objID, compName, fieldName, ref, err, s.movedHint(s.project, p, err))
		return
	}
	switch resourceKind {
	case "":
		lower := strings.ToLower(p)
		switch {
		case strings.HasSuffix(lower, ".png"), strings.HasSuffix(lower, ".jpg"), strings.HasSuffix(lower, ".jpeg"), strings.HasSuffix(lower, ".gif"):
			if img := s.image(p); img.err != nil {
				s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, img.err)
			}
		case strings.HasSuffix(lower, ".yaml"), strings.HasSuffix(lower, ".yml"):
			if isNonResourceYAMLFile(lower) {
				return
			}
			data, err := fs.ReadFile(s.fsys, p)
			if err != nil {
				s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
				return
			}
			if _, err := resource.Parse(data); err != nil {
				s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, err)
			}
		}
	case "image":
		ext := strings.ToLower(path.Ext(p))
		switch ext {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".hdr", ".svg", ".bmp", ".tga", ".ktx2", ".dds", ".exr":
			if img := s.image(p); img.err != nil {
				s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, img.err)
			}
		default:
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q is not an image (want image)", objID, compName, fieldName, ref)
		}
	case "atlas":
		if _, ok := s.atlases[p]; !ok {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q is not a sprite atlas (want atlas)", objID, compName, fieldName, ref)
		}
	case "particles":
		s.checked[p] = true
		data, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
			return
		}
		if _, err := particles.UnmarshalConfigYAML(data); err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q does not parse as particles: %v", objID, compName, fieldName, ref, loaderr.WithFile(err, p))
		}
	case "effect":
		s.checked[p] = true
		data, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
			return
		}
		if _, err := particles.UnmarshalEffectYAML(data); err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q does not parse as effect: %v", objID, compName, fieldName, ref, loaderr.WithFile(err, p))
		}
	case "skeleton":
		data, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
			return
		}
		if _, err := skeletal.Load(data); err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q does not parse as skeleton: %v", objID, compName, fieldName, ref, err)
		}
	case "model":
		if !sceneformat.IsModelPath(p) {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q is not a model file (.gltf, .glb, .obj or .stl)", objID, compName, fieldName, ref)
			return
		}
		if _, err := gltf.LoadModelFS(s.fsys, p); err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q does not parse as model: %v", objID, compName, fieldName, ref, err)
		}
	case "tileset":
		data, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
			return
		}
		if _, err := tilemap.ParseTileset(data); err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q does not parse as tileset: %v", objID, compName, fieldName, ref, err)
		}
	case "tilemap":
		ext := strings.ToLower(path.Ext(p))
		if ext != ".tmj" && ext != ".tmx" && ext != ".ldtk" {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q is not a tilemap (.tmj, .tmx, .ldtk)", objID, compName, fieldName, ref)
		}
	case "states":
		data, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
			return
		}
		if _, err := animclip.ParseStateMachine(data); err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q does not parse as states: %v", objID, compName, fieldName, ref, err)
		}
	case "cutscene":
		data, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
			return
		}
		if _, err := cutscene.Parse(data); err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q does not parse as cutscene: %v", objID, compName, fieldName, ref, err)
		}
	case "screen":
		data, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
			return
		}
		if _, err := gameui.ParseScreen(data); err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q does not parse as screen: %v", objID, compName, fieldName, ref, err)
		}
	case "gridmap":
		data, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
			return
		}
		if _, err := world3d.ParseGridMap(data); err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q does not parse as gridmap: %v", objID, compName, fieldName, ref, err)
		}
	case "terrain":
		data, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
			return
		}
		if _, err := world3d.ParseTerrain(data); err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q does not parse as terrain: %v", objID, compName, fieldName, ref, err)
		}
	case "foliage":
		data, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
			return
		}
		if _, err := world3d.ParseFoliage(data); err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q does not parse as foliage: %v", objID, compName, fieldName, ref, err)
		}
	default:
		data, err := fs.ReadFile(s.fsys, p)
		if err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q: %v", objID, compName, fieldName, ref, unwrapPathError(err))
			return
		}
		r, err := resource.Parse(data)
		if err != nil {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q does not parse as %s: %v", objID, compName, fieldName, ref, resourceKind, err)
			return
		}
		if r.Kind() != resource.Kind(resourceKind) {
			s.problemOnObject(s.path, line, col, objID, "sceneformat: object %q component %q field %q: resource %q is a %s, want %s", objID, compName, fieldName, ref, r.Kind(), resourceKind)
		}
	}
}

func isNonResourceYAMLFile(lower string) bool {
	for _, suf := range []string{
		".scene.yaml", ".scene.yml",
		".particles.yaml", ".particles.yml",
		".particles3d.yaml", ".particles3d.yml",
		".effect.yaml", ".effect.yml",
		".states.yaml", ".states.yml",
		".tileset.yaml", ".tileset.yml",
		".cutscene.yaml", ".cutscene.yml",
		".screen.yaml", ".screen.yml",
		".gridmap.yaml", ".gridmap.yml",
		".terrain.yaml", ".terrain.yml",
		".foliage.yaml", ".foliage.yml",
		".skel.yaml", ".skel.yml",
		".prefab.yaml", ".prefab.yml",
	} {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}

func connectionErrorObject(ce *sceneformat.ConnectionError) string {
	if ce == nil {
		return ""
	}
	switch ce.Field {
	case "handler", "args":
		if ce.To != "" && ce.To != sceneformat.GameTargetID {
			return ce.To
		}
		return ce.From
	case "event":
		if ce.From != "" {
			return ce.From
		}
		return ce.To
	case "to":
		// "to" errors report a missing target object; attach the Problem to the live source endpoint.
		if ce.From != "" {
			return ce.From
		}
		return ce.To
	case "from":
		// "from" errors report a missing source object; attach the Problem to the live target endpoint.
		if ce.To != "" {
			return ce.To
		}
		return ce.From
	default:
		if ce.Arg != "" && ce.To != "" {
			return ce.To
		}
		if ce.From != "" {
			return ce.From
		}
		return ce.To
	}
}

// sceneRefs checks doc, a scene that instances or inherits other scenes: that it resolves, that its own connections name objects of the resolved scene and, given component types reg, that the components its overrides change keep their types and that every connection of the resolved scene, its own and those the scenes it instances and inherits bring, names events, handlers and arguments its objects declare. A fault a scene brings unchanged from a file it instances or inherits is reported on that file, which is checked on its own; one this scene's overrides cause is reported at the override, so each fault is reported once.
func (s *sceneCheck) sceneRefs(doc *sceneformat.SceneDoc, reg *sceneformat.ComponentRegistry, varsDoc *flow.VarsDoc, ownLocalWarn, ownDirWarn, ownSpotShadowWarn, ownDecalWarn bool) {
	projectFS := s.fsys
	if s.project != "." {
		sub, err := fs.Sub(s.fsys, s.project)
		if err != nil {
			s.problem(s.path, 0, "%v", err)
			return
		}
		projectFS = sub
	}
	files := &sceneFiles{fsys: projectFS}
	own := doc.Clone()
	conns := own.Connections
	own.Connections = nil
	resolved, err := sceneformat.ResolveWith(own, files, sceneformat.ResolveOptions{Components: s.components})
	compErrInResolved := false
	if _, isComp := errors.AsType[*sceneformat.ComponentError](err); isComp && s.components != nil {
		// Fall back to resolving without component validation so own objects' FieldObject values and every override are still diagnosed at their exact file, line and column.
		compErrInResolved = true
		resolved, err = sceneformat.Resolve(own, files)
	}
	if err != nil {
		// A scene file that is missing or does not load is reported on its reference or on the file itself.
		if !files.failed {
			s.unresolved(own, files, err)
		}
		return
	}
	if len(resolved.Connections) > 0 && s.report.Connections == 0 {
		s.report.Connections += len(resolved.Connections)
	}
	byID := make(map[string]*sceneformat.ObjectDoc)
	for li := range resolved.Layers {
		sceneformat.WalkObjects(resolved.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			byID[o.ID] = o
			return true
		})
	}
	overrides := s.overrides(doc)
	for _, ov := range overrides {
		s.withObject(s.path, ov.id, func() {
			if o := byID[ov.id]; o != nil && o.Model != "" && (ov.model != nil || ov.modelNode != nil || ov.modelMesh != nil || ov.skin != nil) {
				s.overrideModel(o, ov)
			}
			if o := byID[ov.id]; o != nil && o.GridMap != "" && ov.gridMap != nil {
				s.gridMap(o.GridMap, s.line(append(slices.Clip(ov.steps), "gridMap")...))
			}
			if o := byID[ov.id]; o != nil && o.Terrain != "" && ov.terrain != nil {
				s.terrain(o.Terrain, s.line(append(slices.Clip(ov.steps), "terrain")...))
			}
			if ov.reflectionProbe != nil && ov.reflectionProbe.Cubemap != "" {
				s.reflectionProbeCubemap(ov.reflectionProbe.Cubemap, append(slices.Clip(ov.steps), "reflectionProbe", "cubemap")...)
			}
			if ov.lightProbeGrid != nil && ov.lightProbeGrid.Data != "" {
				s.lightProbeGridData(ov.lightProbeGrid.Data, append(slices.Clip(ov.steps), "lightProbeGrid", "data")...)
			}
			if ov.light != nil && ov.light.Projector != "" {
				s.lightProjector(ov.light, append(slices.Clip(ov.steps), "light", "projector")...)
			}
			if ov.fogVolume != nil && ov.fogVolume.DensityGrid != nil {
				s.fogVolumeGrids(ov.fogVolume, append(slices.Clip(ov.steps), "fogVolume")...)
			}
			if ov.particles3D != nil && ov.particles3D.File != "" {
				s.particles3DRef(ov.particles3D, append(slices.Clip(ov.steps), "particles3d")...)
			}
		})
	}
	s.checkSceneParameterValues(doc, files)
	if !ownLocalWarn || !ownDirWarn || !ownSpotShadowWarn {
		s.checkResolvedSceneLights(doc, resolved, ownLocalWarn, ownDirWarn, ownSpotShadowWarn)
	}
	if !ownDecalWarn {
		s.checkResolvedSceneDecals(doc, resolved)
	}
	s.checkSceneLightmapSidecar(resolved)
	missing := false
	for i, c := range conns {
		for _, end := range []struct{ field, id, other string }{{"from", c.From, c.To}, {"to", c.To, c.From}} {
			if end.field == "to" && end.id == sceneformat.GameTargetID {
				continue
			}
			if byID[end.id] == nil {
				missing = true
				line, col := s.pos("connections", strconv.Itoa(i), end.field)
				liveObj := ""
				if byID[end.other] != nil {
					liveObj = end.other
				}
				s.problemOnObject(s.path, line, col, liveObj, "sceneformat: connection %d (%q %s -> %q %s): the scene has no object %q, counting those of the scenes it instances and inherits", i, c.From, c.Event, c.To, c.Handler, end.id)
			}
		}
	}
	if s.components != nil {
		resolvedIDs := make(map[string]bool, len(byID))
		for id := range byID {
			resolvedIDs[id] = true
		}
		// Check own objects' FieldObject values against the resolved scene's full object set.
		s.checkSceneObjectFieldRefs(doc, s.components, resolvedIDs)
		// Check composed sub-level objects' FieldObject values against the same resolved world object set.
		s.checkSubLevelObjectFieldRefs(doc, s.components, resolvedIDs, make(map[string]bool))
		// Check every override's FieldObject, FieldScene, FieldResource, and FieldColor fields at the override's line.
		for _, ov := range overrides {
			s.checkComponentMapTypedFields(ov.id, ov.components, s.components, resolvedIDs, append(slices.Clip(ov.steps), "components"))
		}
	}
	if missing {
		return
	}
	if resolved.Partition != nil {
		checkDoc := resolved.Clone()
		mergedCount := len(checkDoc.Connections)
		checkDoc.Connections = append(checkDoc.Connections, conns...)
		s.checkPartition(checkDoc, mergedCount)
	}
	if reg == nil && varsDoc == nil {
		return
	}
	if reg != nil {
		for _, ov := range overrides {
			o := byID[ov.id]
			if o == nil {
				continue // Resolve refuses an override that names no object.
			}
			for _, name := range slices.Sorted(maps.Keys(ov.components)) {
				ct, hasType := reg.Lookup(name)
				m, isMap := o.Components[name].(map[string]any)
				if !hasType || !isMap {
					err := reg.CheckComponent(name, o.Components[name])
					if err == nil {
						continue
					}
					ce, ok := errors.AsType[*sceneformat.ComponentError](err)
					if !ok {
						line, col := s.pos(append(slices.Clip(ov.steps), "components", name)...)
						s.problemOnObject(s.path, line, col, ov.id, "sceneformat: object %q component %q: %v", ov.id, name, err)
						continue
					}
					e := *ce
					e.File, e.Line, e.Column, e.Object = "", 0, 0, ov.id
					line, col := s.pos(append(slices.Clip(ov.steps), "components", name, ce.Field)...)
					s.problemOnObject(s.path, line, col, ov.id, "%v", &e)
					continue
				}
				for _, fieldName := range slices.Sorted(maps.Keys(m)) {
					if f, ok := ct.Field(fieldName); ok && isTypedComponentFieldKind(f.Kind) {
						continue // Already checked with file/line diagnostics by checkComponentMapTypedFields above.
					}
					if _, err := reg.CheckField(name, fieldName, m[fieldName]); err != nil {
						ce, ok := errors.AsType[*sceneformat.ComponentError](err)
						if !ok {
							line, col := s.pos(append(slices.Clip(ov.steps), "components", name, fieldName)...)
							s.problemOnObject(s.path, line, col, ov.id, "sceneformat: object %q component %q field %q: %v", ov.id, name, fieldName, err)
							continue
						}
						e := *ce
						e.File, e.Line, e.Column, e.Object = "", 0, 0, ov.id
						line, col := s.pos(append(slices.Clip(ov.steps), "components", name, ce.Field)...)
						s.problemOnObject(s.path, line, col, ov.id, "%v", &e)
					}
				}
			}
		}
	}
	if !compErrInResolved {
		s.resolvedConnections(resolved, len(resolved.Connections), conns, overrides, reg, varsDoc)
	}
}

// resolvedConnections checks every connection of resolved, a scene that holds merged connections brought by the scenes it instances and inherits followed by own, its own connections, against reg. A fault in an own connection is reported at the line that names it; one in a brought connection only when an override of this scene changes the object at fault, at that override, since the file the connection comes from reports the others.
func (s *sceneCheck) resolvedConnections(resolved *sceneformat.SceneDoc, merged int, own []sceneformat.ConnectionDoc, overrides []objectOverride, reg *sceneformat.ComponentRegistry, varsDoc *flow.VarsDoc) {
	resolved.Connections = append(resolved.Connections, own...)
	// index maps a connection of resolved.Connections to its index before faulty ones were taken out.
	index := make([]int, len(resolved.Connections))
	for i := range index {
		index[i] = i
	}
	// Each pass reports the first fault and takes its connection out, so every faulty connection is reported and the others are still checked against each other.
	for len(resolved.Connections) > 0 {
		err := sceneformat.ValidateConnectionsWith(resolved, reg, sceneformat.ConnectOptions{VarsDoc: varsDoc})
		if err == nil {
			return
		}
		ce, ok := errors.AsType[*sceneformat.ConnectionError](err)
		if !ok {
			s.problem(s.path, 0, "%v", err)
			return
		}
		e := *ce
		e.File, e.Line, e.Column = "", 0, 0
		e.Index = index[ce.Index]
		if rest, ok := strings.CutPrefix(e.Msg, duplicatePrefix); ok {
			if j, err := strconv.Atoi(rest); err == nil && j >= 0 && j < len(index) {
				if index[j] >= merged {
					e.Msg = duplicatePrefix + strconv.Itoa(index[j]-merged)
				} else {
					e.Msg = "connects the same event and handler as a connection that a scene it instances or inherits brings"
				}
			}
		}
		if e.Index >= merged {
			e.Index -= merged
			steps := []string{"connections", strconv.Itoa(e.Index), e.Field}
			if e.Arg != "" {
				steps = append(steps, e.Arg)
			}
			line, col := s.pos(steps...)
			s.problemOnObject(s.path, line, col, connectionErrorObject(&e), "%v", &e)
		} else {
			at := e.To
			if e.Field == "from" || e.Field == "event" {
				at = e.From
			}
			if i := slices.IndexFunc(overrides, func(ov objectOverride) bool { return ov.id == at }); i >= 0 {
				arg := ""
				if e.Arg != "" {
					arg = fmt.Sprintf(" argument %q", e.Arg)
				}
				line, col := s.pos(overrides[i].steps...)
				s.problemOnObject(s.path, line, col, at, "sceneformat: the override of object %q breaks connection (%q %s -> %q %s)%s, which a scene it instances or inherits brings: %s", at, e.From, e.Event, e.To, e.Handler, arg, e.Msg)
			}
		}
		resolved.Connections = slices.Delete(resolved.Connections, ce.Index, ce.Index+1)
		index = slices.Delete(index, ce.Index, ce.Index+1)
	}
}

// duplicatePrefix starts the message of a sceneformat.ConnectionError for a connection that repeats an earlier one, which ends with the earlier one's index.
const duplicatePrefix = "connects the same event and handler as connection "

// objectOverride is an override a scene applies to an object of a scene it instances or inherits: the object's ID in the resolved scene, the components it changes, the model, node, mesh, gridMap and terrain it sets, nil when it leaves them, and the steps to it in the scene file.
type objectOverride struct {
	id                                            string
	components                                    map[string]any
	model, modelNode, modelMesh, gridMap, terrain *string
	skin                                          *sceneformat.SkinDoc
	reflectionProbe                               *sceneformat.ReflectionProbeDoc
	lightProbeGrid                                *sceneformat.LightProbeGridDoc
	light                                         *sceneformat.LightDoc
	fogVolume                                     *sceneformat.FogVolumeDoc
	particles3D                                   *sceneformat.Particles3DRef
	steps                                         []string
}

// newObjectOverride returns the objectOverride for ov, which changes the object id of the resolved scene and is found at steps in the scene file.
func newObjectOverride(id string, ov *sceneformat.ObjectOverride, steps []string) objectOverride {
	return objectOverride{
		id:              id,
		components:      ov.Components,
		model:           ov.Model,
		modelNode:       ov.ModelNode,
		modelMesh:       ov.ModelMesh,
		gridMap:         ov.GridMap,
		terrain:         ov.Terrain,
		skin:            ov.Skin,
		reflectionProbe: ov.ReflectionProbe,
		lightProbeGrid:  ov.LightProbeGrid,
		light:           ov.Light,
		fogVolume:       ov.FogVolume,
		particles3D:     ov.Particles3D,
		steps:           steps,
	}
}

// overrides returns the overrides doc applies, those of SceneDoc.Overrides first and then those of its instances in document order, each sorted by ID.
func (s *sceneCheck) overrides(doc *sceneformat.SceneDoc) []objectOverride {
	var out []objectOverride
	for _, id := range slices.Sorted(maps.Keys(doc.Overrides)) {
		ov := doc.Overrides[id]
		out = append(out, newObjectOverride(id, &ov, []string{"overrides", id}))
	}
	walkInstances(doc, func(o *sceneformat.ObjectDoc, steps []string) {
		for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
			ov := o.Overrides[id]
			out = append(out, newObjectOverride(o.ID+"/"+id, &ov, append(slices.Clip(steps), "overrides", id)))
		}
	})
	return out
}

// unresolved reports err, why own (doc without its connections) does not resolve, at the instance that causes it when resolving each instance alone finds one, and otherwise at the FieldError path or inherits line, or at line 0 for a scene that inherits nothing.
func (s *sceneCheck) unresolved(own *sceneformat.SceneDoc, files *sceneFiles, err error) {
	found := false
	walkInstances(own, func(o *sceneformat.ObjectDoc, steps []string) {
		alone := o.Clone()
		alone.Children = nil
		one := &sceneformat.SceneDoc{Version: own.Version, Layers: []sceneformat.LayerDoc{{Name: "instance", Objects: []sceneformat.ObjectDoc{alone}}}}
		_, ierr := sceneformat.Resolve(one, files)
		if ierr == nil {
			return
		}
		found = true
		if fe, ok := errors.AsType[*sceneformat.FieldError](ierr); ok && len(fe.Path) >= 4 && fe.Path[0] == "layers" && fe.Path[2] == "objects" {
			line, col := s.pos(append(slices.Clip(steps), fe.Path[4:]...)...)
			s.problemOnObject(s.path, line, col, o.ID, "%v", ierr)
			return
		}
		field := "scene"
		if len(o.Overrides) > 0 && strings.Contains(ierr.Error(), " overrides ") {
			field = "overrides"
		}
		s.problemOnObject(s.path, s.line(append(slices.Clip(steps), field)...), 0, o.ID, "%v", ierr)
	})
	if found {
		return
	}
	if fe, ok := errors.AsType[*sceneformat.FieldError](err); ok && len(fe.Path) > 0 {
		ownErr := own.Inherits == ""
		if !ownErr {
			if baseDoc, berr := files.Scene(own.Inherits); berr == nil {
				if _, rerr := sceneformat.Resolve(baseDoc, files); rerr == nil {
					ownErr = true
				}
			}
		}
		if ownErr {
			if line, col := s.pos(fe.Path...); line > 0 {
				s.problemAt(s.path, line, col, "%v", err)
				return
			}
		}
	}
	line := 0
	if own.Inherits != "" {
		line = s.line("inherits")
	}
	if line == 0 {
		for i := range own.DataLayers {
			if own.DataLayers[i].File != "" {
				if l := s.line("dataLayers", strconv.Itoa(i), "file"); l > 0 {
					line = l
					break
				}
			}
		}
	}
	s.problem(s.path, line, "%v", err)
}

func (s *sceneCheck) checkParameterAsset(p *sceneformat.SceneParameter, ref string, steps ...string) {
	checkedKind := false
	for _, b := range p.Bind {
		if b.Component != "" || b.Property != "" {
			continue
		}
		switch b.Field {
		case "material":
			s.material(ref, steps...)
			checkedKind = true
		case "gridMap":
			s.gridMap(ref, s.line(steps...))
			checkedKind = true
		}
	}
	if !checkedKind {
		s.fileRef(s.path, s.line(steps...), s.project, ref, "parameter asset")
	}
}

func (s *sceneCheck) checkSceneParameterValues(doc *sceneformat.SceneDoc, files *sceneFiles) {
	checkMap := func(scenePath string, values map[string]any, objID string, baseSteps []string) {
		if len(values) == 0 || scenePath == "" {
			return
		}
		raw, err := files.Scene(scenePath)
		if err != nil {
			return
		}
		res, err := sceneformat.Resolve(raw, files)
		if err != nil {
			res = raw
		}
		byName := make(map[string]*sceneformat.SceneParameter, len(res.Parameters))
		for i := range res.Parameters {
			byName[res.Parameters[i].Name] = &res.Parameters[i]
		}
		for _, name := range slices.Sorted(maps.Keys(values)) {
			p := byName[name]
			if p == nil || p.Type != sceneformat.ParameterAsset {
				continue
			}
			ref, ok := values[name].(string)
			if !ok || ref == "" {
				continue
			}
			steps := append(slices.Clip(baseSteps), name)
			if objID != "" {
				s.withObject(s.path, objID, func() {
					s.checkParameterAsset(p, ref, steps...)
				})
			} else {
				s.checkParameterAsset(p, ref, steps...)
			}
		}
	}
	if doc.Inherits != "" && len(doc.ParameterValues) > 0 {
		checkMap(doc.Inherits, doc.ParameterValues, "", []string{"parameterValues"})
	}
	walkInstances(doc, func(o *sceneformat.ObjectDoc, steps []string) {
		if len(o.Parameters) > 0 {
			checkMap(o.Scene, o.Parameters, o.ID, append(slices.Clip(steps), "parameters"))
		}
	})
}

// walkInstances calls fn for every object of doc's own layers, at any depth, that instances a scene file, with the steps to it in the scene file, in document order.
func walkInstances(doc *sceneformat.SceneDoc, fn func(o *sceneformat.ObjectDoc, steps []string)) {
	var walk func(objs []sceneformat.ObjectDoc, steps []string)
	walk = func(objs []sceneformat.ObjectDoc, steps []string) {
		for j := range objs {
			o := &objs[j]
			op := append(slices.Clip(steps), strconv.Itoa(j))
			if o.Scene != "" {
				fn(o, op)
			}
			walk(o.Children, append(slices.Clip(op), "children"))
		}
	}
	for li := range doc.Layers {
		walk(doc.Layers[li].Objects, []string{"layers", strconv.Itoa(li), "objects"})
	}
}

// sceneFiles loads the scenes a scene instances and inherits from a project's files, and records whether one failed to load.
type sceneFiles struct {
	fsys   fs.FS
	failed bool
}

// Scene loads the scene file at p, a path from the project root.
func (r *sceneFiles) Scene(p string) (*sceneformat.SceneDoc, error) {
	doc, err := sceneformat.FSScenes{FS: r.fsys}.Scene(p)
	if err != nil {
		r.failed = true
	}
	return doc, err
}

// sceneLightSummary counts directional, shadowed spot and area, and unshadowed local (point/spot/area) lights in visible layers of a scene, matching scenemodel.Built.SceneLights (at most one shadow-casting point light and up to render3d.MaxShadowedSpotLights shadow-casting spot lights live in rig slots, and every other point and spot light and every area light, shadowed or not, goes through render3d.ClusteredLightSystem).
type sceneLightSummary struct {
	directional     int
	firstExcessDir  []string
	firstExcessDirO string
	local           int
	firstExcessLoc  []string
	firstExcessLocO string
	// shadowSpots counts shadowed spot and area lights, which share the spot shadow atlas; shadowAreas counts the area lights among them.
	shadowSpots            int
	shadowAreas            int
	firstExcessShadowSpot  []string
	firstExcessShadowSpotO string
}

func countSceneLights(doc *sceneformat.SceneDoc) sceneLightSummary {
	var sum sceneLightSummary
	hasShadowPt := false
	var walk func(objs []sceneformat.ObjectDoc, steps []string)
	walk = func(objs []sceneformat.ObjectDoc, steps []string) {
		for j := range objs {
			o := &objs[j]
			op := append(slices.Clip(steps), strconv.Itoa(j))
			if o.Light != nil {
				switch o.Light.Kind {
				case sceneformat.LightDirectional:
					sum.directional++
					if sum.directional == render3d.MaxDirectionalLights+1 {
						sum.firstExcessDir = append(slices.Clip(op), "light")
						sum.firstExcessDirO = o.ID
					}
				case sceneformat.LightPoint:
					if o.Light.Shadows && !hasShadowPt {
						hasShadowPt = true
					} else {
						sum.local++
						if sum.local == render3d.DefaultFallbackMaxLights+1 {
							sum.firstExcessLoc = append(slices.Clip(op), "light")
							sum.firstExcessLocO = o.ID
						}
					}
				case sceneformat.LightSpot:
					if o.Light.Shadows {
						sum.shadowSpots++
						if sum.shadowSpots <= render3d.MaxShadowedSpotLights {
							break
						}
						if sum.shadowSpots == render3d.MaxShadowedSpotLights+1 {
							sum.firstExcessShadowSpot = append(slices.Clip(op), "light")
							sum.firstExcessShadowSpotO = o.ID
						}
					}
					sum.local++
					if sum.local == render3d.DefaultFallbackMaxLights+1 {
						sum.firstExcessLoc = append(slices.Clip(op), "light")
						sum.firstExcessLocO = o.ID
					}
				case sceneformat.LightArea:
					if o.Light.Portal {
						// It emits nothing, so the renderer gives it neither a light slot nor a shadow tile.
						break
					}
					if o.Light.Shadows {
						sum.shadowSpots++
						sum.shadowAreas++
						if sum.shadowSpots == render3d.MaxShadowedSpotLights+1 {
							sum.firstExcessShadowSpot = append(slices.Clip(op), "light")
							sum.firstExcessShadowSpotO = o.ID
						}
					}
					sum.local++
					if sum.local == render3d.DefaultFallbackMaxLights+1 {
						sum.firstExcessLoc = append(slices.Clip(op), "light")
						sum.firstExcessLocO = o.ID
					}
				}
			}
			walk(o.Children, append(slices.Clip(op), "children"))
		}
	}
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if l.Visible != nil && !*l.Visible {
			continue
		}
		walk(l.Objects, []string{"layers", strconv.Itoa(li), "objects"})
	}
	return sum
}

func (s *sceneCheck) reportLightCapWarnings(sum sceneLightSummary, locSteps, dirSteps, spotShadowSteps []string, locObj, dirObj, spotShadowObj string, reportLocal, reportDir, reportSpotShadow bool) (warnedLocal, warnedDir, warnedSpotShadow bool) {
	if reportLocal && sum.local > render3d.DefaultFallbackMaxLights {
		warnedLocal = true
		line, col := 1, 0
		if len(locSteps) > 0 {
			line, col = s.pos(locSteps...)
		}
		fallbackDrop := sum.local - render3d.DefaultFallbackMaxLights
		if sum.local > render3d.DefaultClusterMaxLights {
			clusterDrop := sum.local - render3d.DefaultClusterMaxLights
			s.problemOnObject(s.path, line, col, locObj, "warning: scene has %d local lights (point/spot/area), exceeding the %d-light fallback cap (%d dropped on targets without storage buffers) and the %d-light clustered cap (%d dropped on clustered targets)", sum.local, render3d.DefaultFallbackMaxLights, fallbackDrop, render3d.DefaultClusterMaxLights, clusterDrop)
		} else {
			s.problemOnObject(s.path, line, col, locObj, "warning: scene has %d local lights (point/spot/area), exceeding the %d-light fallback cap on targets without storage buffers (%d dropped per frame on WebGL 2 / OpenGL ES 3.0; clustered targets support up to %d)", sum.local, render3d.DefaultFallbackMaxLights, fallbackDrop, render3d.DefaultClusterMaxLights)
		}
	}
	if reportDir && sum.directional > render3d.MaxDirectionalLights {
		warnedDir = true
		line, col := 1, 0
		if len(dirSteps) > 0 {
			line, col = s.pos(dirSteps...)
		}
		dropped := sum.directional - render3d.MaxDirectionalLights
		s.problemOnObject(s.path, line, col, dirObj, "warning: scene has %d directional lights, exceeding the %d-light cap (%d dropped)", sum.directional, render3d.MaxDirectionalLights, dropped)
	}
	if reportSpotShadow && sum.shadowSpots > render3d.MaxShadowedSpotLights {
		warnedSpotShadow = true
		line, col := 1, 0
		if len(spotShadowSteps) > 0 {
			line, col = s.pos(spotShadowSteps...)
		}
		dropped := sum.shadowSpots - render3d.MaxShadowedSpotLights
		kind := "spot"
		if sum.shadowAreas > 0 {
			kind = "spot and area"
		}
		s.problemOnObject(s.path, line, col, spotShadowObj, "warning: scene has %d shadow-casting %s lights, exceeding the %d-tile spot shadow atlas limit (%d lit without shadows)", sum.shadowSpots, kind, render3d.MaxShadowedSpotLights, dropped)
	}
	return warnedLocal, warnedDir, warnedSpotShadow
}

// checkSceneDecals warns when the visible objects of a scene's visible layers hold more lit decals (DecalDoc.Unlit false) than scenemodel.MaxLitDecals, the decals a renderer lights in their receivers' shaders, at the first decal past the limit: it and the later ones are drawn unlit. It reports whether it warned.
func (s *sceneCheck) checkSceneDecals(doc *sceneformat.SceneDoc) bool {
	sum := countLitDecals(doc)
	if sum.lit <= scenemodel.MaxLitDecals {
		return false
	}
	line, col := s.pos(sum.excessSteps...)
	s.reportLitDecals(line, col, sum)
	return true
}

// checkResolvedSceneDecals is checkSceneDecals for doc, a scene that instances or inherits other scenes, counting the decals of resolved, the scene Build makes of it, so that decals its instances and base bring count too. It reports at what in doc brings the first decal past the limit: the override that names it, the decal of doc's own object, the instance whose scene holds it, or the inherits line.
func (s *sceneCheck) checkResolvedSceneDecals(doc, resolved *sceneformat.SceneDoc) {
	sum := countLitDecals(resolved)
	if sum.lit <= scenemodel.MaxLitDecals {
		return
	}
	steps, obj := s.resolvedDecalSteps(doc, sum.excessObj)
	line, col := 0, 0
	if len(steps) > 0 {
		line, col = s.pos(steps...)
	}
	s.reportLitDecals(line, col, litDecalSummary{lit: sum.lit, excessObj: obj})
}

// resolvedDecalSteps returns where in doc, and on which of its objects, to report the resolved object id that holds the first lit decal past the limit.
func (s *sceneCheck) resolvedDecalSteps(doc *sceneformat.SceneDoc, id string) ([]string, string) {
	for _, ov := range s.overrides(doc) {
		if ov.id == id {
			return ov.steps, id
		}
	}
	var own []string
	var ownDecal bool
	var inst []string
	var instObj string
	var walk func(objs []sceneformat.ObjectDoc, steps []string)
	walk = func(objs []sceneformat.ObjectDoc, steps []string) {
		for j := range objs {
			o := &objs[j]
			op := append(slices.Clip(steps), strconv.Itoa(j))
			if o.ID == id {
				own, ownDecal = op, o.Decal != nil
			}
			// The deepest instance whose ID prefixes id is the one whose scene holds it.
			if o.Scene != "" && strings.HasPrefix(id, o.ID+"/") && len(o.ID) > len(instObj) {
				inst, instObj = append(slices.Clip(op), "scene"), o.ID
			}
			walk(o.Children, append(slices.Clip(op), "children"))
		}
	}
	for li := range doc.Layers {
		walk(doc.Layers[li].Objects, []string{"layers", strconv.Itoa(li), "objects"})
	}
	switch {
	case own != nil && ownDecal:
		return append(slices.Clip(own), "decal"), id
	case own != nil:
		return own, id
	case inst != nil:
		return inst, instObj
	case doc.Inherits != "":
		return []string{"inherits"}, ""
	}
	return nil, ""
}

func (s *sceneCheck) reportLitDecals(line, col int, sum litDecalSummary) {
	s.problemOnObject(s.path, line, col, sum.excessObj, "warning: scene has %d lit decals, exceeding the %d-decal limit of lit shading (%d drawn unlit; set unlit: true on the decals that may be)", sum.lit, scenemodel.MaxLitDecals, sum.lit-scenemodel.MaxLitDecals)
}

// litDecalSummary is what countLitDecals finds: the number of lit decals and, past scenemodel.MaxLitDecals, the path to and ID of the object holding the first decal past the limit.
type litDecalSummary struct {
	lit         int
	excessSteps []string
	excessObj   string
}

// countLitDecals counts the lit decals of the visible objects of doc's visible layers in document order, the order Build collects them in.
func countLitDecals(doc *sceneformat.SceneDoc) litDecalSummary {
	var sum litDecalSummary
	var walk func(objs []sceneformat.ObjectDoc, steps []string)
	walk = func(objs []sceneformat.ObjectDoc, steps []string) {
		for j := range objs {
			o := &objs[j]
			if o.Visible != nil && !*o.Visible {
				continue
			}
			op := append(slices.Clip(steps), strconv.Itoa(j))
			if o.Decal != nil && !o.Decal.Unlit {
				sum.lit++
				if sum.lit == scenemodel.MaxLitDecals+1 {
					sum.excessSteps = append(slices.Clip(op), "decal")
					sum.excessObj = o.ID
				}
			}
			walk(o.Children, append(slices.Clip(op), "children"))
		}
	}
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if l.Visible != nil && !*l.Visible {
			continue
		}
		walk(l.Objects, []string{"layers", strconv.Itoa(li), "objects"})
	}
	return sum
}

func (s *sceneCheck) checkSceneLights(doc *sceneformat.SceneDoc) (warnedLocal, warnedDir, warnedSpotShadow bool) {
	sum := countSceneLights(doc)
	return s.reportLightCapWarnings(sum, sum.firstExcessLoc, sum.firstExcessDir, sum.firstExcessShadowSpot, sum.firstExcessLocO, sum.firstExcessDirO, sum.firstExcessShadowSpotO, true, true, true)
}

func (s *sceneCheck) checkResolvedSceneLights(doc, resolved *sceneformat.SceneDoc, ownLocalWarn, ownDirWarn, ownSpotShadowWarn bool) {
	sum := countSceneLights(resolved)
	var refSteps []string
	var refObj string
	walkInstances(doc, func(o *sceneformat.ObjectDoc, steps []string) {
		if len(refSteps) == 0 {
			refSteps = append(slices.Clip(steps), "scene")
			refObj = o.ID
		}
	})
	if len(refSteps) == 0 && doc.Inherits != "" {
		refSteps = []string{"inherits"}
	}
	s.reportLightCapWarnings(sum, refSteps, refSteps, refSteps, refObj, refObj, refObj, !ownLocalWarn, !ownDirWarn, !ownSpotShadowWarn)
}

// objects checks the sprites and materials of objs, found at steps in the scene, and of their descendants.
func (s *sceneCheck) objects(objs []sceneformat.ObjectDoc, steps ...string) {
	s.objectsInCSG(objs, false, steps...)
}

// objectsInCSG is objects for objs whose parent is a CSG combiner when inCSGCombiner is set, so csgOp can tell which ops Build ignores.
func (s *sceneCheck) objectsInCSG(objs []sceneformat.ObjectDoc, inCSGCombiner bool, steps ...string) {
	firstCSG := true
	for j := range objs {
		o := &objs[j]
		op := append(slices.Clip(steps), strconv.Itoa(j))
		s.withObject(s.path, o.ID, func() {
			if o.Sprite != nil {
				s.sprite(o.Sprite, append(slices.Clip(op), "sprite")...)
			}
			if o.Material != "" {
				s.material(o.Material, append(slices.Clip(op), "material")...)
			}
			if o.Particles != nil {
				s.particlesRef(o.Particles, append(slices.Clip(op), "particles")...)
			}
			if o.Particles3D != nil {
				s.particles3DRef(o.Particles3D, append(slices.Clip(op), "particles3d")...)
			}
			if o.Model != "" {
				at := func(key string) int { return s.line(append(slices.Clip(op), key)...) }
				doc := s.model(o.Model, o.ModelNode, o.ModelMesh, at("model"), at("modelNode"), at("modelMesh"), true)
				if o.Skin != nil && doc != nil {
					s.checkModelSkin(doc, o.Model, o.ModelNode, o.ModelMesh, at("skin"))
				}
			}
			if o.Occluder != nil && o.Occluder.Mode == sceneformat.OccluderMesh {
				s.meshOccluder(o, op)
			}
			if o.GridMap != "" {
				s.gridMap(o.GridMap, s.line(append(slices.Clip(op), "gridMap")...))
			}
			if o.Terrain != "" {
				s.terrain(o.Terrain, s.line(append(slices.Clip(op), "terrain")...))
			}
			if o.ReflectionProbe != nil && o.ReflectionProbe.Cubemap != "" {
				s.reflectionProbeCubemap(o.ReflectionProbe.Cubemap, append(slices.Clip(op), "reflectionProbe", "cubemap")...)
			}
			if o.LightProbeGrid != nil && o.LightProbeGrid.Data != "" {
				s.lightProbeGridData(o.LightProbeGrid.Data, append(slices.Clip(op), "lightProbeGrid", "data")...)
			}
			if o.Light != nil && o.Light.Projector != "" {
				s.lightProjector(o.Light, append(slices.Clip(op), "light", "projector")...)
			}
			if o.FogVolume != nil && o.FogVolume.DensityGrid != nil {
				s.fogVolumeGrids(o.FogVolume, append(slices.Clip(op), "fogVolume")...)
			}
			if o.CSG != nil {
				s.csgObject(o, op)
				s.csgOp(o, inCSGCombiner, firstCSG, op)
				firstCSG = false
			}
			_, hasSoundComp := o.Components[sceneformat.SoundComponentName]
			if o.Sound != nil || hasSoundComp {
				s.soundEmitter(o, op...)
			}
			if o.Components != nil {
				s.animator(o, op...)
				s.mapEvent(o, op)
			}
		})
		childInCombiner := o.CSG != nil && o.CSG.Shape == ""
		s.objectsInCSG(o.Children, childInCombiner, append(slices.Clip(op), "children")...)
	}
}

// meshOccluder checks that the model file o's "mesh" occluder names loads and that the node it names is a node of that file or, without one, of the model o draws, which scenemodel.Build would otherwise refuse. A model o draws is reported at its own line by the object's model check.
func (s *sceneCheck) meshOccluder(o *sceneformat.ObjectDoc, op []string) {
	occ := o.Occluder
	at := func(key string) int { return s.line(append(slices.Clip(op), "occluder", key)...) }
	ref, own := occ.Model, occ.Model != ""
	if !own {
		ref = o.Model
	}
	if ref == "" {
		return
	}
	doc := s.model(ref, "", "", at("model"), 0, 0, own)
	if doc != nil && occ.Node != "" && !slices.ContainsFunc(doc.Nodes, func(n gltf.Node) bool { return n.Name == occ.Node }) {
		s.problem(s.path, at("node"), "occluder node %q is not a node of model %q", occ.Node, ref)
	}
}

// csgObject checks the files, Path3D references and text of o's CSG node. A primitive outside a combiner is valid: scenemodel.Build evaluates it on its own, as sceneformat.Validate allows.
func (s *sceneCheck) csgObject(o *sceneformat.ObjectDoc, op []string) {
	c := o.CSG
	if c.Shape == "mesh" && c.Mesh != "" {
		s.model(c.Mesh, "", "", s.line(append(slices.Clip(op), "csg", "mesh")...), 0, 0, true)
	}
	if c.Shape == "text" {
		s.csgText(o, op)
	}
	if (c.Shape == "polygon" && c.Mode == "path" || c.Shape == "tube") && c.Path != "" && s.path3DObjects != nil {
		if !s.path3DObjects[c.Path] {
			line, col := s.pos(append(slices.Clip(op), "csg", "path")...)
			s.problemOnObject(s.path, line, col, o.ID, "CSG %s path %q does not name a Path3D object in this scene", c.Shape, c.Path)
		}
	}
}

// csgText checks that the font file a CSG text shape names exists in the project and parses as a TrueType or OpenType font, and that this font, or Go Regular when the shape names none, has a glyph for every rune of the text, which scenemodel.Build would otherwise refuse.
func (s *sceneCheck) csgText(o *sceneformat.ObjectDoc, op []string) {
	c := o.CSG
	f := csg.DefaultFont()
	if c.Font != "" {
		p, ok := s.fileRef(s.path, s.line(append(slices.Clip(op), "csg", "font")...), s.project, c.Font, "CSG text font")
		if !ok {
			return
		}
		data, ok := s.readFile(p)
		if !ok {
			return
		}
		// A Git LFS pointer is not a broken font: its content was not fetched, and the fix names the command that fetches it.
		if err := lfs.ContentError(data); err != nil {
			s.problem(p, 0, "%v", err)
			return
		}
		parsed, err := sfnt.Parse(data)
		if err != nil {
			s.problem(p, 0, "%v", err)
			return
		}
		f = parsed
	}
	if err := csg.CheckTextRunes(f, c.Text); err != nil {
		line, col := s.pos(append(slices.Clip(op), "csg", "text")...)
		s.problemOnObject(s.path, line, col, o.ID, "CSG text: %v", err)
	}
}

// csgOp reports an op on o, a CSG node found at op, that scenemodel.Build ignores: a combiner starts its result from its first CSG child and applies only the later ones with their op, so a value other than union on a node outside a combiner or on a combiner's first CSG child would silently do nothing.
func (s *sceneCheck) csgOp(o *sceneformat.ObjectDoc, inCSGCombiner, firstCSG bool, op []string) {
	if o.CSG.Op == "" || o.CSG.Op == "union" {
		return
	}
	var msg string
	switch {
	case !inCSGCombiner:
		msg = "CSG op %q has no effect on a CSG node outside a combiner, which is not combined with anything; remove it"
	case firstCSG:
		msg = "CSG op %q has no effect on the first CSG child of a combiner, which starts the result; move this child after the one it applies to, or remove the op"
	default:
		return
	}
	line, col := s.pos(append(slices.Clip(op), "csg", "op")...)
	s.problemOnObject(s.path, line, col, o.ID, msg, o.CSG.Op)
}

// gridMap checks that ref, a 3D grid map file named from the project root, exists and checks it if not already checked.
func (s *sceneCheck) gridMap(ref string, line int) {
	if p, ok := s.fileRef(s.path, line, s.project, ref, "grid map"); ok && !s.checked[p] {
		s.checkGridMap(p)
	}
}

// terrain checks that ref, a 3D terrain file named from the project root, exists and checks it if not already checked.
func (s *sceneCheck) terrain(ref string, line int) {
	if p, ok := s.fileRef(s.path, line, s.project, ref, "terrain"); ok && !s.checked[p] {
		s.checkTerrain(p)
	}
}

func (s *sceneCheck) mapEvent(o *sceneformat.ObjectDoc, op []string) {
	raw, has := o.Components[sceneformat.MapEventComponentName]
	if !has {
		return
	}
	line, col := s.pos(append(slices.Clip(op), "components", sceneformat.MapEventComponentName)...)
	m, ok := raw.(map[string]any)
	if !ok {
		s.problemOnObject(s.path, line, col, o.ID, "map_event must be a mapping of fields")
		return
	}
	resolved, err := sceneformat.MapEventComponentRegistry().Resolve(sceneformat.MapEventComponentName, m)
	if err != nil {
		s.problemOnObject(s.path, line, col, o.ID, "%v", err)
		return
	}
	source, _ := resolved["source"].(string)
	pages, _ := resolved["pages"].([]flow.EventPage)
	if source != "" && len(pages) > 0 {
		s.problemOnObject(s.path, line, col, o.ID, "map_event cannot set both source and inline pages")
		return
	}
	if source != "" {
		srcLine, _ := s.pos(append(slices.Clip(op), "components", sceneformat.MapEventComponentName, "source")...)
		if srcLine == 0 {
			srcLine = line
		}
		if p, ok := s.fileRef(s.path, srcLine, s.project, source, "map event"); ok && !s.checked[p] {
			s.checkMapEventFile(p)
		}
		return
	}
	if len(pages) == 0 {
		s.problemOnObject(s.path, line, col, o.ID, "map_event must define at least one page or a source file")
		return
	}
	s.checkMapEventVars(s.path, o.ID, s.project, flow.MapEventDoc{Version: flow.MapEventVersion, Pages: pages}, line)
}

// overrideModel checks the model that o, an object of the resolved scene, draws after ov, an override of this scene that sets its model, node or mesh, changed it. An override that sets the model is checked like an object that names it, a node or mesh it keeps from the object it overrides reported at the model line; one that sets only the node or mesh is checked against the model the overridden object names, whose own faults its scene reports.
func (s *sceneCheck) overrideModel(o *sceneformat.ObjectDoc, ov objectOverride) {
	at := func(key string) int { return s.line(append(slices.Clip(ov.steps), key)...) }
	skinLine := at("skin")
	if skinLine == 0 {
		skinLine = at("model")
		if ov.modelMesh != nil {
			skinLine = at("modelMesh")
		} else if ov.modelNode != nil {
			skinLine = at("modelNode")
		}
	}
	if ov.model != nil {
		ref, node, mesh := at("model"), at("model"), at("model")
		if ov.modelNode != nil {
			node = at("modelNode")
		}
		if ov.modelMesh != nil {
			mesh = at("modelMesh")
		}
		doc := s.model(o.Model, o.ModelNode, o.ModelMesh, ref, node, mesh, true)
		if o.Skin != nil && doc != nil {
			s.checkModelSkin(doc, o.Model, o.ModelNode, o.ModelMesh, skinLine)
		}
		return
	}
	var node, mesh string
	if ov.modelNode != nil {
		node = o.ModelNode
	}
	if ov.modelMesh != nil {
		mesh = o.ModelMesh
	}
	doc := s.model(o.Model, node, mesh, 0, at("modelNode"), at("modelMesh"), false)
	if o.Skin != nil && doc != nil {
		s.checkModelSkin(doc, o.Model, o.ModelNode, o.ModelMesh, skinLine)
	}
}

// model checks that ref, a glTF model file named from the project root, loads, and that node and mesh, when not "", are a node and a mesh of it, reporting them at refLine, nodeLine and meshLine of the scene. When own is true the scene names ref, and a ref that is not a usable path or names no file is reported at refLine; otherwise the scene that names it reports that and model checks nothing more. A model that does not load is reported against the model file itself.
func (s *sceneCheck) model(ref, node, mesh string, refLine, nodeLine, meshLine int, own bool) *gltf.Document {
	var p string
	if own {
		var ok bool
		if p, ok = s.fileRef(s.path, refLine, s.project, ref, "model"); !ok {
			return nil
		}
	} else {
		var err error
		if p, err = resolve(s.project, ref); err != nil || s.fileMissing(p) != nil {
			return nil
		}
	}
	doc := s.loadModel(p)
	if doc == nil {
		return nil
	}
	if node != "" && !slices.ContainsFunc(doc.Nodes, func(n gltf.Node) bool { return n.Name == node }) {
		s.problem(s.path, nodeLine, "modelNode %q is not a node of model %q (%s)", node, ref, p)
	}
	if mesh != "" && !slices.ContainsFunc(doc.Meshes, func(m gltf.Mesh) bool { return m.Name == mesh }) {
		s.problem(s.path, meshLine, "modelMesh %q is not a mesh of model %q (%s)", mesh, ref, p)
	}
	return doc
}

func (s *sceneCheck) checkModelSkin(doc *gltf.Document, ref, node, mesh string, skinLine int) {
	meshHasSkin := func(mi int) bool {
		if mi < 0 || mi >= len(doc.Meshes) {
			return false
		}
		for i := range doc.Meshes[mi].Primitives {
			p := &doc.Meshes[mi].Primitives[i]
			if len(p.Joints0) > 0 || len(p.Weights0) > 0 {
				return true
			}
		}
		for i := range doc.Nodes {
			gn := &doc.Nodes[i]
			if gn.Mesh == mi && gn.Skin >= 0 && gn.Skin < len(doc.Skins) {
				return true
			}
		}
		return false
	}
	subtreeHasSkin := func(root int) bool {
		visited := make(map[int]bool)
		var walk func(ni int) bool
		walk = func(ni int) bool {
			if ni < 0 || ni >= len(doc.Nodes) || visited[ni] {
				return false
			}
			visited[ni] = true
			gn := &doc.Nodes[ni]
			if gn.Skin >= 0 && gn.Skin < len(doc.Skins) {
				return true
			}
			if gn.Mesh >= 0 && gn.Mesh < len(doc.Meshes) {
				for i := range doc.Meshes[gn.Mesh].Primitives {
					p := &doc.Meshes[gn.Mesh].Primitives[i]
					if len(p.Joints0) > 0 || len(p.Weights0) > 0 {
						return true
					}
				}
			}
			for _, c := range gn.Children {
				if walk(c) {
					return true
				}
			}
			return false
		}
		return walk(root)
	}

	switch {
	case mesh != "":
		mi := slices.IndexFunc(doc.Meshes, func(m gltf.Mesh) bool { return m.Name == mesh })
		if mi >= 0 && meshHasSkin(mi) {
			s.problem(s.path, skinLine, "skin cannot be combined with model %q mesh %q because it already defines a glTF skin", ref, mesh)
		}
	case node != "":
		ni := slices.IndexFunc(doc.Nodes, func(n gltf.Node) bool { return n.Name == node })
		if ni >= 0 && subtreeHasSkin(ni) {
			s.problem(s.path, skinLine, "skin cannot be combined with model %q node %q because it already defines a glTF skin", ref, node)
		}
	default:
		if len(doc.Skins) > 0 {
			s.problem(s.path, skinLine, "skin cannot be combined with model %q because it already defines a glTF skin", ref)
			return
		}
		si := doc.Scene
		if si < 0 || si >= len(doc.Scenes) {
			si = 0
		}
		var roots []int
		if si < len(doc.Scenes) {
			roots = doc.Scenes[si].Roots
		} else {
			for i := range doc.Nodes {
				if doc.Nodes[i].Parent < 0 {
					roots = append(roots, i)
				}
			}
		}
		for _, root := range roots {
			if subtreeHasSkin(root) {
				s.problem(s.path, skinLine, "skin cannot be combined with model %q because it already defines a glTF skin", ref)
				return
			}
		}
	}
}

// loadModel loads the glTF model at p once, recording a problem against it and returning nil when it does not load.
func (c *checker) loadModel(p string) *gltf.Document {
	if doc, ok := c.models[p]; ok {
		return doc
	}
	// A Git LFS pointer is not a broken model: its content was not fetched, and the fix names the command that fetches it.
	if err := lfs.ContentError(c.lfsPointerPrefix(p)); err != nil {
		c.problem(p, 0, "%v", err)
		c.models[p] = nil
		return nil
	}
	doc, err := gltf.LoadModelFS(c.fsys, p)
	if err != nil && c.modelFileUnusable(p) {
		// checkRefs reports the missing or unfetched buffer or image at the line of the .gltf file that names it, which says more than the load error.
		err = nil
		doc = nil
	}
	if err != nil {
		line := 0
		if e, ok := loaderr.As(err); ok {
			// A line counts the JSON of a .gltf file; a .glb is binary and has none.
			if strings.EqualFold(path.Ext(p), ".gltf") {
				line = e.Line
			}
			err = &loaderr.Error{Field: e.Field, Problem: e.Problem, Expected: e.Expected, Fix: e.Fix, Err: e.Err}
		}
		c.problem(p, line, "%v", err)
		doc = nil
	}
	if doc != nil {
		c.checkSkinInfluences(p, doc)
		c.checkSkinnedLODs(p, doc)
	}
	c.models[p] = doc
	return doc
}

// checkSkinInfluences warns when skinned vertices of the glTF model at p have more than four non-zero joint influences across their JOINTS_n / WEIGHTS_n sets, which scenemodel reduces to the four largest (render3d.GLTFSkinInfluences), so the model deforms differently from its authoring tool. Each mesh drawn by a skinned node counts once.
func (c *checker) checkSkinInfluences(p string, doc *gltf.Document) {
	var loss render3d.SkinInfluenceLoss
	seen := make(map[int]bool)
	for i := range doc.Nodes {
		gn := &doc.Nodes[i]
		if gn.Skin < 0 || gn.Skin >= len(doc.Skins) || gn.Mesh < 0 || gn.Mesh >= len(doc.Meshes) || seen[gn.Mesh] {
			continue
		}
		seen[gn.Mesh] = true
		for pi := range doc.Meshes[gn.Mesh].Primitives {
			loss.Merge(render3d.GLTFSkinInfluenceLoss(&doc.Meshes[gn.Mesh].Primitives[pi]))
		}
	}
	if loss.Vertices > 0 {
		c.warning(p, 0, "%d skinned vertices have more than four joint influences; each keeps its four largest, dropping up to %.1f%% of a vertex's weight", loss.Vertices, 100*loss.MaxDropped)
	}
}

// checkSkinnedLODs warns about each coarser _LOD<n> sibling or MSFT_lod alternate of a skinned mesh node in the glTF model at p that scenemodel does not draw: one without a skin, or skinned to a joint its finest level's skin does not have, would not follow the skeleton, so the finest level is drawn at every distance.
func (c *checker) checkSkinnedLODs(p string, doc *gltf.Document) {
	checkChain := func(finest *gltf.Node, coarse []int) {
		if finest.Skin < 0 || finest.Skin >= len(doc.Skins) {
			return
		}
		joints := make(map[int]bool, len(doc.Skins[finest.Skin].Joints))
		for _, j := range doc.Skins[finest.Skin].Joints {
			joints[j] = true
		}
		for _, cni := range coarse {
			if cni < 0 || cni >= len(doc.Nodes) {
				continue
			}
			cn := &doc.Nodes[cni]
			if cn.Mesh < 0 || cn.Mesh >= len(doc.Meshes) {
				continue
			}
			if cn.Skin < 0 || cn.Skin >= len(doc.Skins) {
				c.warning(p, 0, "node %q is a coarser LOD of skinned node %q but has no skin, so it would not follow the joints and is not drawn; skin it to %q's joints", cn.Name, finest.Name, finest.Name)
				continue
			}
			for _, j := range doc.Skins[cn.Skin].Joints {
				if !joints[j] {
					c.warning(p, 0, "node %q is a coarser LOD of skinned node %q but is skinned to joint node %d, which %q's skin does not have, so it is not drawn; skin it to %q's joints", cn.Name, finest.Name, j, finest.Name, finest.Name)
					break
				}
			}
		}
	}

	msftConsumed := make(map[int]bool)
	for i := range doc.Nodes {
		gn := &doc.Nodes[i]
		if len(gn.LODs) == 0 {
			continue
		}
		for _, id := range gn.LODs {
			if id >= 0 && id < len(doc.Nodes) && id != i {
				msftConsumed[id] = true
			}
		}
		if gn.Mesh >= 0 && gn.Mesh < len(doc.Meshes) {
			checkChain(gn, gn.LODs)
		}
	}

	hasParent := make([]bool, len(doc.Nodes))
	for i := range doc.Nodes {
		for _, ch := range doc.Nodes[i].Children {
			if ch >= 0 && ch < len(doc.Nodes) {
				hasParent[ch] = true
			}
		}
	}
	var roots []int
	for i, hp := range hasParent {
		if !hp {
			roots = append(roots, i)
		}
	}
	check := func(siblings []int) {
		type cand struct{ node, level int }
		groups := make(map[string][]cand)
		var order []string
		for _, ni := range siblings {
			if ni < 0 || ni >= len(doc.Nodes) || msftConsumed[ni] {
				continue
			}
			gn := &doc.Nodes[ni]
			if len(gn.LODs) > 0 || gn.Name == "" || gn.Mesh < 0 || gn.Mesh >= len(doc.Meshes) {
				continue
			}
			base, level, ok := gltf.ParseLODNodeName(gn.Name)
			if !ok {
				base, level = gn.Name, 0
			}
			if _, seen := groups[base]; !seen {
				order = append(order, base)
			}
			groups[base] = append(groups[base], cand{ni, level})
		}
		for _, base := range order {
			g := groups[base]
			slices.SortStableFunc(g, func(a, b cand) int { return a.level - b.level })
			if len(g) < 2 || g[0].level == g[len(g)-1].level {
				continue
			}
			var coarse []int
			for _, cd := range g[1:] {
				if cd.level == g[0].level {
					continue
				}
				coarse = append(coarse, cd.node)
			}
			checkChain(&doc.Nodes[g[0].node], coarse)
		}
	}
	check(roots)
	for i := range doc.Nodes {
		check(doc.Nodes[i].Children)
	}
}

// modelFileUnusable reports whether a buffer or image file the glTF model at p names (refs.FieldModelBuffer, refs.FieldModelImage) cannot be used: it cannot be read, or it is a Git LFS pointer whose content was not fetched.
func (c *checker) modelFileUnusable(p string) bool {
	for _, r := range c.refs.Refs {
		if r.File != p || r.Target == "" || (r.Field != refs.FieldModelBuffer && r.Field != refs.FieldModelImage) {
			continue
		}
		if c.fileMissing(r.Target) != nil || lfs.ContentError(c.lfsPointerPrefix(r.Target)) != nil {
			return true
		}
	}
	return false
}

// sceneCheck checks the references of one valid scene.
type sceneCheck struct {
	*checker
	path          string
	root          *yaml.Node
	lines         int
	project       string
	doc           *sceneformat.SceneDoc
	path3DObjects map[string]bool
}

// line returns the line of the field at steps in the scene.
func (s *sceneCheck) line(steps ...string) int { return min(yamlLine(s.root, steps), s.lines) }

// pos returns the 1-based line and column of the field at steps in the scene.
func (s *sceneCheck) pos(steps ...string) (int, int) {
	line, col := yamlPos(s.root, steps)
	if line > s.lines {
		line = s.lines
	}
	return line, col
}

// tilemap checks a tilemap definition at steps: an external source must be a Tiled map or LDtk project that checks, with the level it names, an inline grid's tileset atlas must have a frame for every tile ID it uses, a layered grid's YAML tileset must check and hold every tile its cells place, and a streamed grid's chunk files must check (sceneCheck.chunks).
func (s *sceneCheck) tilemap(tm *sceneformat.TilemapDoc, steps ...string) {
	switch {
	case tm.IsExternal():
		line := s.line(append(steps, "source")...)
		ext := strings.ToLower(path.Ext(tm.Source))
		if ext != ".tmj" && ext != ".tmx" && ext != ".ldtk" {
			s.problem(s.path, line, "tilemap source %q is not a Tiled map (.tmj, .tmx) or LDtk project (.ldtk)", tm.Source)
			return
		}
		p, ok := s.fileRef(s.path, line, s.project, tm.Source, "tilemap source")
		if !ok {
			return
		}
		switch ext {
		case ".tmj":
			s.checkTiledMap(p)
		case ".tmx":
			s.checkTMXMap(p)
		case ".ldtk":
			s.checkLDtk(p)
			if tm.Level != "" && !s.broken[p] {
				if data, ok := s.readFile(p); ok {
					if _, err := tilemap.LoadLDtkWith(data, tm.Level, s.ldtkOptions(path.Dir(p))); err != nil {
						// Only a level the project lacks is the level field's fault; any other failure is in the project the source names.
						field := "source"
						if errors.Is(err, tilemap.ErrLevelNotFound) {
							field = "level"
						}
						s.problem(s.path, s.line(append(steps, field)...), "tilemap level %q: %v", tm.Level, err)
					}
				}
			}
		}
	case tm.HasTilesetFile() || tm.IsLayered():
		p, ok := s.fileRef(s.path, s.line(append(steps, "tilesetFile")...), s.project, tm.TilesetFile, "tileset file")
		if !ok {
			return
		}
		doc := s.checkYAMLTileset(p)
		if doc == nil {
			return
		}
		if tm.IsStreamed() {
			s.chunks(tm, doc, p, steps...)
			return
		}
		count := doc.Count()
		if len(tm.TileLayers) > 0 {
			for i := range tm.TileLayers {
				l := &tm.TileLayers[i]
				for r, row := range l.Rows {
					// The scene validates, so every row parses.
					cells, _ := sceneformat.ParseTileRowCells(row)
					for col, cell := range cells {
						id := cell.GID & tilemap.TileIDMask
						if id == 0 {
							continue
						}
						localID := int(id - 1)
						if !doc.HasTile(localID) {
							s.problem(s.path, s.line(append(steps, "tileLayers", strconv.Itoa(i), "rows", strconv.Itoa(r))...), "tile layer %q row %d column %d places tile %d, but tileset %q (%s) has %d tiles", l.Name, r, col, localID, tm.TilesetFile, p, count)
							break
						}
						if cell.Alt > 0 && !doc.HasAlternative(localID, cell.Alt) {
							s.problem(s.path, s.line(append(steps, "tileLayers", strconv.Itoa(i), "rows", strconv.Itoa(r))...), "tile layer %q row %d column %d places tile %d alternative %d, which tileset %q (%s) does not define", l.Name, r, col, localID, cell.Alt, tm.TilesetFile, p)
							break
						}
					}
				}
			}
			return
		}
		reported := make(map[int]bool)
		for i, gid := range tm.Data {
			if gid <= 0 || doc.HasTile(gid-1) || reported[gid] {
				continue
			}
			reported[gid] = true
			s.problem(s.path, s.line(append(steps, "data", strconv.Itoa(i))...), "tile %d is outside tileset %q (%s), which has %d tiles", gid, tm.TilesetFile, p, count)
		}
	case tm.IsInline():
		atlas := s.findAtlas(s.path, s.line(append(steps, "tileset")...), s.project, tm.Tileset, "tileset atlas")
		if atlas == nil || atlas.frames == nil {
			return
		}
		reported := make(map[int]bool)
		for i, gid := range tm.Data {
			if gid == 0 || reported[gid] || atlas.frames[strconv.Itoa(gid)] {
				continue
			}
			reported[gid] = true
			s.problem(s.path, s.line(append(steps, "data", strconv.Itoa(i))...), "tile %d has no frame %q in tileset atlas %q (%s)", gid, strconv.Itoa(gid), tm.Tileset, atlas.path)
		}
	}
}

// checkYAMLTileset checks the YAML tileset at p once, as the package comment describes, and returns it, or nil when it does not parse.
func (c *checker) checkYAMLTileset(p string) *tilemap.TilesetDoc {
	if doc, ok := c.tilesetDocs[p]; ok {
		return doc
	}
	c.tilesetDocs[p] = nil
	c.report.Tilesets++
	data, ok := c.readFile(p)
	if !ok {
		return nil
	}
	doc, err := tilemap.ParseTileset(data)
	if err != nil {
		c.yamlError(p, data, err)
		return nil
	}
	c.tilesetDocs[p] = doc
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		c.yamlError(p, data, err) // ParseTileset read it, so this does not happen.
		return doc
	}
	lines := yamlLineCount(data)
	line := func(steps ...string) int { return min(yamlLine(&root, steps), lines) }
	proj := c.projectRoot(path.Dir(p))
	var atlas *atlasInfo
	if doc.Image != "" {
		img := c.imageRef(p, line("image"), proj, doc.Image, "tileset image")
		if img != nil && img.sized {
			rows := (doc.TileCount + doc.Columns - 1) / doc.Columns
			needW := 2*doc.Margin + doc.Columns*doc.TileWidth + (doc.Columns-1)*doc.Spacing
			needH := 2*doc.Margin + rows*doc.TileHeight + (rows-1)*doc.Spacing
			if img.width < needW || img.height < needH {
				c.problem(p, line("image"), "tileset image %q is %dx%d, smaller than the %dx%d that %d columns of %d tiles of %dx%d need", doc.Image, img.width, img.height, needW, needH, doc.Columns, doc.TileCount, doc.TileWidth, doc.TileHeight)
			}
		}
	} else if doc.Atlas != "" {
		atlas = c.findAtlas(p, line("atlas"), proj, doc.Atlas, "tileset atlas")
		if atlas != nil && atlas.frames != nil {
			for i, name := range doc.Frames {
				if !atlas.frames[name] {
					c.problem(p, line("frames", strconv.Itoa(i)), "frame %q is not in tileset atlas %q (%s)", name, doc.Atlas, atlas.path)
				}
			}
		}
	}
	for i, st := range doc.Scenes {
		if sp, ok := c.fileRef(p, line("scenes", strconv.Itoa(i), "scene"), proj, st.Scene, "scene tile"); ok {
			c.checkScene(sp)
		}
		if st.DisplayFrame != "" && atlas != nil && atlas.frames != nil && !atlas.frames[st.DisplayFrame] {
			c.problem(p, line("scenes", strconv.Itoa(i), "displayFrame"), "displayFrame %q is not in tileset atlas %q (%s)", st.DisplayFrame, doc.Atlas, atlas.path)
		}
	}
	return doc
}

// sprite checks that a sprite's atlas exists and has its frame.
func (s *sceneCheck) sprite(ref *sceneformat.SpriteRef, steps ...string) {
	atlas := s.findAtlas(s.path, s.line(append(steps, "atlas")...), s.project, ref.Atlas, "atlas")
	if atlas == nil || atlas.frames == nil {
		return
	}
	if !atlas.frames[ref.Frame] {
		line, col := s.pos(append(steps, "frame")...)
		s.problemAt(s.path, line, col, "frame %q is not in atlas %q (%s)", ref.Frame, ref.Atlas, atlas.path)
	}
}

// skyHDR checks that an HDR sky panorama exists in the project and decodes as a Radiance .hdr image, reporting a decode error against the HDR file itself.
func (s *sceneCheck) skyHDR(ref string, steps ...string) {
	line := s.line(steps...)
	p, ok := s.fileRef(s.path, line, s.project, ref, "sky hdr")
	if !ok || s.hdrs[p] {
		return
	}
	s.hdrs[p] = true
	data, ok := s.readFile(p)
	if !ok {
		return
	}
	// A Git LFS pointer is not a broken image: its content was not fetched, and the fix names the command that fetches it.
	if err := lfs.ContentError(data); err != nil {
		s.problem(p, 0, "%v", err)
		return
	}
	if _, err := render3d.DecodeHDR(bytes.NewReader(data)); err != nil {
		s.problem(p, 0, "%v", err)
	}
}

// colorLUT checks that an environment color lookup table exists in the project and either parses as an Adobe .cube or Autodesk .3dl 3D LUT or decodes as an N*N × N 2D horizontal strip image.
func (s *sceneCheck) colorLUT(ref string, steps ...string) {
	line := s.line(steps...)
	ext := path.Ext(ref)
	if strings.EqualFold(ext, ".cube") || strings.EqualFold(ext, ".3dl") {
		p, ok := s.fileRef(s.path, line, s.project, ref, "color lut")
		if !ok || s.luts[p] {
			return
		}
		s.luts[p] = true
		data, ok := s.readFile(p)
		if !ok {
			return
		}
		var err error
		if strings.EqualFold(ext, ".3dl") {
			_, err = render3d.Parse3DLLUT(data)
		} else {
			_, err = render3d.ParseCubeLUT(data)
		}
		if err != nil {
			s.problem(p, 0, "%v", err)
		}
		return
	}
	img := s.imageRef(s.path, line, s.project, ref, "color lut")
	if img == nil || !img.sized {
		return
	}
	p, err := resolve(s.project, ref)
	if err != nil || s.luts[p] {
		return
	}
	s.luts[p] = true
	if _, err := render3d.ValidateLUTStripDimensions(img.width, img.height); err != nil {
		s.problem(p, 0, "%v", err)
	}
}

// reflectionProbeCubemap checks that a reflection probe's baked cubemap exists and decodes: a Radiance cubemap strip or equirectangular image, or a prefiltered float KTX2 cubemap.
func (s *sceneCheck) reflectionProbeCubemap(ref string, steps ...string) {
	line := s.line(steps...)
	p, ok := s.fileRef(s.path, line, s.project, ref, "reflection probe cubemap")
	if !ok || s.reflProbes[p] {
		return
	}
	s.reflProbes[p] = true
	data, ok := s.readFile(p)
	if !ok {
		return
	}
	// A Git LFS pointer is not a broken image: its content was not fetched, and the fix names the command that fetches it.
	if err := lfs.ContentError(data); err != nil {
		s.problem(p, 0, "%v", err)
		return
	}
	var err error
	if sceneformat.IsKTX2Path(p) {
		_, err = render3d.DecodeCubemapKTX2(data)
	} else {
		_, err = render3d.DecodeCubemapHDR(bytes.NewReader(data))
	}
	if err != nil {
		s.problem(p, 0, "%v", err)
	}
}

// lightProbeGridData checks that a light probe grid's baked YAML file exists and parses cleanly with render3d.ParseLightProbeGrid.
func (s *sceneCheck) lightProbeGridData(ref string, steps ...string) {
	line := s.line(steps...)
	p, ok := s.fileRef(s.path, line, s.project, ref, "light probe grid")
	if !ok || s.probeGrids[p] {
		return
	}
	s.probeGrids[p] = true
	data, ok := s.readFile(p)
	if !ok {
		return
	}
	if _, err := render3d.ParseLightProbeGrid(data); err != nil {
		s.yamlError(p, data, err)
	}
}

// lightProjector checks that a spot or point light's projector cookie asset exists and decodes cleanly: .ies files must be used on point lights and parse with render3d.ParseIES, while image projectors must decode and, on point lights, match a supported cubemap strip or cross aspect ratio.
func (s *sceneCheck) lightProjector(light *sceneformat.LightDoc, steps ...string) {
	ref := light.Projector
	line := s.line(steps...)
	if strings.EqualFold(path.Ext(ref), ".ies") {
		if light.Kind != sceneformat.LightPoint {
			s.problem(s.path, line, "light projector %q: IES photometric profiles are only supported on point lights", ref)
			return
		}
		p, ok := s.fileRef(s.path, line, s.project, ref, "light projector")
		if !ok {
			return
		}
		data, ok := s.readFile(p)
		if !ok {
			return
		}
		if err := lfs.ContentError(data); err != nil {
			s.problem(p, 0, "%v", err)
			return
		}
		if _, err := render3d.ParseIES(data); err != nil {
			s.problem(p, 0, "light projector %q: %v", ref, err)
		}
		return
	}
	img := s.imageRef(s.path, line, s.project, ref, "light projector")
	if img == nil {
		return
	}
	if light.Kind == sceneformat.LightPoint && img.sized {
		if err := render3d.ValidatePointCookieDimensions(img.width, img.height); err != nil {
			s.problem(s.path, line, "light projector %q: %v", ref, err)
		}
	}
}

// fogVolumeGrids checks that every 3D voxel grid referenced by fv exists in the project and decodes cleanly into a render3d.FogVolumeDensityGrid.
func (s *sceneCheck) fogVolumeGrids(fv *sceneformat.FogVolumeDoc, steps ...string) {
	if fv == nil || fv.DensityGrid == nil {
		return
	}
	type gridEntry struct {
		field string
		spec  *sceneformat.FogVolumeGridDoc
	}
	entries := []gridEntry{
		{"densityGrid", fv.DensityGrid},
		{"temperatureGrid", fv.TemperatureGrid},
		{"flameGrid", fv.FlameGrid},
	}
	loaded := make(map[string][]byte, 3)
	allOK := true
	for _, e := range entries {
		if e.spec == nil || e.spec.Path == "" {
			continue
		}
		line := s.line(append(slices.Clip(steps), e.field, "path")...)
		p, ok := s.fileRef(s.path, line, s.project, e.spec.Path, "fog volume "+e.field)
		if !ok {
			allOK = false
			continue
		}
		if _, seen := loaded[e.spec.Path]; seen {
			continue
		}
		data, ok := s.readFile(p)
		if !ok {
			allOK = false
			continue
		}
		if err := lfs.ContentError(data); err != nil {
			s.problem(p, 0, "%v", err)
			allOK = false
			continue
		}
		loaded[e.spec.Path] = data
	}
	if !allOK {
		return
	}
	if _, err := scenemodel.LoadFogVolumeDensityGrid(fv, func(ref string) ([]byte, error) {
		data, ok := loaded[ref]
		if !ok {
			return nil, fmt.Errorf("missing file %q", ref)
		}
		return data, nil
	}); err != nil {
		field := "densityGrid"
		var gridErr *scenemodel.FogVolumeGridError
		if errors.As(err, &gridErr) && gridErr.Field != "" {
			field = gridErr.Field
		}
		line := s.line(append(slices.Clip(steps), field, "path")...)
		s.problem(s.path, line, "%v", err)
	}
}

// material checks that a material file exists in the project and holds a valid material, reporting a fault inside the file against the file itself.
func (s *sceneCheck) material(ref string, steps ...string) {
	line := s.line(steps...)
	p, ok := s.fileRef(s.path, line, s.project, ref, "material")
	if !ok {
		return
	}
	s.materialFile(p)
}

// materialFile checks, once, that the material file at p holds a valid material whose textures, relative to s.project, exist and decode, reporting a fault inside the file against the file itself.
func (s *sceneCheck) materialFile(p string) {
	if s.materials[p] {
		return
	}
	s.materials[p] = true
	data, ok := s.readFile(p)
	if !ok {
		return
	}
	mat, err := resource.ParseAs[*resource.Material](data)
	if err != nil {
		s.yamlError(p, data, err)
		return
	}
	type layerMap struct {
		path []string
		m    *resource.TextureMap
	}
	layerMaps := []layerMap{{[]string{"clearcoatMap", "texture"}, mat.ClearcoatMap}, {[]string{"clearcoatRoughnessMap", "texture"}, mat.ClearcoatRoughnessMap}, {[]string{"transmissionMap", "texture"}, mat.TransmissionMap}}
	if mat.Sheen != nil {
		layerMaps = append(layerMaps, layerMap{[]string{"sheen", "colorMap", "texture"}, mat.Sheen.ColorMap}, layerMap{[]string{"sheen", "roughnessMap", "texture"}, mat.Sheen.RoughnessMap})
	}
	hasLayerMap := slices.ContainsFunc(layerMaps, func(l layerMap) bool { return l.m != nil })
	if mat.ShaderGraph != "" || mat.Texture != "" || mat.NormalMap != nil || mat.ORMMap != "" || mat.MetallicMap != "" || mat.RoughnessMap != "" || mat.EmissiveMap != nil || mat.HeightMap != nil || mat.TintMask != nil || mat.Displacement != nil || mat.Outline != nil && mat.Outline.WidthMap.Texture != "" || mat.Toon.FaceShadow != nil || mat.Toon.Ramp != "" || hasLayerMap {
		var root yaml.Node
		if err := yaml.Unmarshal(data, &root); err != nil {
			s.yamlError(p, data, err) // ParseAs read it, so this does not happen.
			return
		}
		if mat.ShaderGraph != "" {
			s.fileRef(p, yamlLine(&root, []string{"shaderGraph"}), s.project, mat.ShaderGraph, "shaderGraph")
		}
		if mat.Texture != "" {
			s.imageRef(p, yamlLine(&root, []string{"texture"}), s.project, mat.Texture, "texture")
		}
		if mat.NormalMap != nil {
			s.imageRef(p, yamlLine(&root, []string{"normalMap", "texture"}), s.project, mat.NormalMap.Texture, "normalMap texture")
		}
		if mat.ORMMap != "" {
			s.imageRef(p, yamlLine(&root, []string{"ormMap"}), s.project, mat.ORMMap, "ormMap")
		}
		s.metallicRoughnessMaps(p, &root, mat)
		if mat.EmissiveMap != nil {
			s.imageRef(p, yamlLine(&root, []string{"emissiveMap", "texture"}), s.project, mat.EmissiveMap.Texture, "emissiveMap texture")
		}
		if mat.HeightMap != nil {
			s.imageRef(p, yamlLine(&root, []string{"heightMap", "texture"}), s.project, mat.HeightMap.Texture, "heightMap texture")
		}
		if mat.TintMask != nil {
			s.imageRef(p, yamlLine(&root, []string{"tintMask", "texture"}), s.project, mat.TintMask.Texture, "tintMask texture")
		}
		if mat.Displacement != nil {
			s.imageRef(p, yamlLine(&root, []string{"displacement", "texture"}), s.project, mat.Displacement.Texture, "displacement texture")
		}
		if mat.Outline != nil && mat.Outline.WidthMap.Texture != "" {
			s.imageRef(p, yamlLine(&root, []string{"outline", "widthMap", "texture"}), s.project, mat.Outline.WidthMap.Texture, "outline widthMap texture")
		}
		if mat.Toon.FaceShadow != nil {
			s.imageRef(p, yamlLine(&root, []string{"toon", "faceShadow", "texture"}), s.project, mat.Toon.FaceShadow.Texture, "toon faceShadow texture")
		}
		if mat.Toon.Ramp != "" {
			s.imageRef(p, yamlLine(&root, []string{"toon", "ramp"}), s.project, mat.Toon.Ramp, "toon ramp")
		}
		for _, l := range layerMaps {
			if l.m != nil {
				s.imageRef(p, yamlLine(&root, l.path), s.project, l.m.Texture, strings.Join(l.path[:len(l.path)-1], ".")+" texture")
			}
		}
	}
}

// metallicRoughnessMaps checks a material file's metallicMap and roughnessMap the way scenemodel.Build composes them into one metallic-roughness texture: each must be an image that decodes, neither may be a KTX2 container, and the two must have the same size.
func (s *sceneCheck) metallicRoughnessMaps(p string, root *yaml.Node, mat *resource.Material) {
	var sized *imageInfo
	var sizedField, sizedRef string
	for _, m := range []struct{ field, ref string }{{"metallicMap", mat.MetallicMap}, {"roughnessMap", mat.RoughnessMap}} {
		if m.ref == "" {
			continue
		}
		line := yamlLine(root, []string{m.field})
		img := s.imageRef(p, line, s.project, m.ref, m.field)
		if img == nil {
			continue
		}
		if strings.EqualFold(path.Ext(m.ref), ".ktx2") {
			s.problem(p, line, "%s %q must be a PNG or JPEG image, because it is composed with the other map into one metallic-roughness texture; use ormMap for a KTX2 texture", m.field, m.ref)
			continue
		}
		if !img.sized {
			continue
		}
		if sized == nil {
			sized, sizedField, sizedRef = img, m.field, m.ref
		} else if img.width != sized.width || img.height != sized.height {
			s.problem(p, line, "%s %q is %dx%d but %s %q is %dx%d; give both maps the same size", m.field, m.ref, img.width, img.height, sizedField, sizedRef, sized.width, sized.height)
		}
	}
}

type particles3DCacheEntry struct {
	err error
}

// particles3DRef checks that an object's 3D particle emitter file exists and loads with [checker.parseParticles3D], its mesh shapes and point caches included, reporting errors at the scene's particles3d.file field.
func (s *sceneCheck) particles3DRef(ref *sceneformat.Particles3DRef, steps ...string) {
	if ref == nil || ref.File == "" {
		return
	}
	fileSteps := append(slices.Clip(steps), "file")
	fileLine, fileCol := s.pos(fileSteps...)
	p, ok := s.fileRef(s.path, fileLine, s.project, ref.File, "particles3d")
	if !ok {
		return
	}
	if err := s.loadParticles3D(p); err != nil {
		s.problemAt(s.path, fileLine, fileCol, "particles3d file %q: %v", ref.File, err)
	}
}

func (c *checker) loadParticles3D(p string) error {
	if entry, ok := c.particles3D[p]; ok {
		return entry.err
	}
	data, ok := c.readFile(p)
	if !ok {
		c.particles3D[p] = particles3DCacheEntry{}
		return nil
	}
	err := c.parseParticles3D(p, data)
	if err != nil {
		err = loaderr.WithFile(err, p)
	}
	c.particles3D[p] = particles3DCacheEntry{err: err}
	return err
}

// parseParticles3D decodes the 3D emitter definition at p, loading the models its mesh shapes name, the point caches its points shapes name and the binary field files its vector fields and SDF grids name from the project, as the game's loaders do, so a missing or malformed model, .pcache or field file is reported at the definition's shape line.
func (c *checker) parseParticles3D(p string, data []byte) error {
	cfg, err := particles.UnmarshalConfig3DYAMLWith(data, c.particles3DOptions(p))
	if err != nil {
		return err
	}
	if err := particles.ResolvePointCaches3D(&cfg, func(name string) ([]byte, error) { return fs.ReadFile(c.fsys, name) }); err != nil {
		return loaderr.Locate(err, "", data, "")
	}
	return loaderr.Locate(particles.LoadFieldFiles3D(c.fsys, &cfg), "", data, "")
}

func (c *checker) checkParticles3DFile(p string) {
	if _, ok := c.particles3D[p]; ok {
		return
	}
	data, ok := c.readFile(p)
	if !ok {
		c.particles3D[p] = particles3DCacheEntry{}
		return
	}
	err := c.parseParticles3D(p, data)
	c.particles3D[p] = particles3DCacheEntry{err: err}
	if err != nil {
		c.yamlError(p, data, err)
	}
}

// particles3DOptions returns the options that load the 3D emitter definition at p, whose mesh shapes name a model by its path from p's project root: the model must exist, load, and hold triangles.
func (c *checker) particles3DOptions(p string) particles.Config3DOptions {
	root := c.projectRoot(path.Dir(p))
	return particles.Config3DOptions{ResolveMeshSurface: func(meshPath string) (*particles.MeshSurface3D, error) {
		q, err := resolve(root, meshPath)
		if err != nil {
			return nil, err
		}
		if err := c.fileMissing(q); err != nil {
			return nil, err
		}
		doc := c.loadModel(q)
		if doc == nil {
			return nil, errors.New("the model does not load")
		}
		return particles.NewMeshSurface3D(doc.DrawableTriangles()), nil
	}}
}

// particlesRef checks that an object's particle emitter or effect file exists and parses, that an atlas named for it exists and contains every frame its emitter definitions name, and that an effect's per-object params name declared parameters of the right type.
func (s *sceneCheck) particlesRef(ref *sceneformat.ParticlesRef, steps ...string) {
	if ref.Effect != "" {
		s.effectRef(ref, steps...)
		return
	}
	fileLine := s.line(append(slices.Clip(steps), "file")...)
	p, ok := s.fileRef(s.path, fileLine, s.project, ref.File, "particles")
	if !ok {
		return
	}
	cfg := s.loadParticles(p)
	if cfg == nil || ref.Atlas == "" {
		return
	}
	atlasLine := s.line(append(slices.Clip(steps), "atlas")...)
	atlas := s.findAtlas(s.path, atlasLine, s.project, ref.Atlas, "particles atlas")
	if atlas == nil || atlas.frames == nil {
		return
	}
	s.checkParticleFramesOn(s.path, atlasLine, ref.File, ref.Atlas, atlas, *cfg)
}

// effectRef checks that an object's particle effect file exists and parses, that its file-backed emitters exist and that an atlas named for it holds their frames, and that the object's params match the effect's declared parameters.
func (s *sceneCheck) effectRef(ref *sceneformat.ParticlesRef, steps ...string) {
	effectLine := s.line(append(slices.Clip(steps), "effect")...)
	p, ok := s.fileRef(s.path, effectLine, s.project, ref.Effect, "particles effect")
	if !ok {
		return
	}
	eff := s.loadEffect(p)
	if eff == nil {
		return
	}
	if len(ref.Params) > 0 {
		paramsLine := s.line(append(slices.Clip(steps), "params")...)
		check := *eff
		check.Params = maps.Clone(eff.Params)
		for _, name := range slices.Sorted(maps.Keys(ref.Params)) {
			if err := check.SetParamValue(name, ref.Params[name]); err != nil {
				s.problem(s.path, paramsLine, "%v", err)
			}
		}
	}
	if ref.Atlas == "" {
		return
	}
	atlasLine := s.line(append(slices.Clip(steps), "atlas")...)
	atlas := s.findAtlas(s.path, atlasLine, s.project, ref.Atlas, "particles atlas")
	if atlas == nil || atlas.frames == nil {
		return
	}
	for _, em := range eff.Emitters {
		var cfg *particles.Config
		if em.File != "" {
			if q := s.joinEffectFile(p, em.File); q != "" {
				cfg = s.loadParticles(q)
			}
		} else if em.Config != nil {
			cfg = em.Config
		}
		if cfg != nil {
			s.checkParticleFramesOn(s.path, atlasLine, ref.Effect, ref.Atlas, atlas, *cfg)
		}
	}
}

// joinEffectFile resolves a file-backed emitter path, written relative to the asset root, for an effect at path p.
func (s *sceneCheck) joinEffectFile(p, file string) string {
	root := s.projectRoot(path.Dir(p))
	q, err := resolve(root, file)
	if err != nil {
		s.problem(p, 0, "particles %v", err)
		return ""
	}
	return q
}

func (s *sceneCheck) checkParticleFramesOn(problemFile string, line int, ref, atlasName string, atlas *atlasInfo, cfg particles.Config) {
	var checkFrames func(c particles.Config)
	checkFrames = func(c particles.Config) {
		for _, fn := range c.FrameNames {
			if !atlas.frames[fn] {
				s.problem(problemFile, line, "frame %q of particles %q is not in atlas %q (%s)", fn, ref, atlasName, atlas.path)
			}
		}
		for _, fn := range c.Flipbook.FrameNames {
			if !atlas.frames[fn] {
				s.problem(problemFile, line, "flipbook frame %q of particles %q is not in atlas %q (%s)", fn, ref, atlasName, atlas.path)
			}
		}
		for _, sub := range c.SubEmitters {
			checkFrames(sub.Config)
		}
	}
	checkFrames(cfg)
}

func (c *checker) loadParticles(p string) *particles.Config {
	if cfg, ok := c.particles[p]; ok {
		return cfg
	}
	c.particles[p] = nil
	data, ok := c.readFile(p)
	if !ok {
		return nil
	}
	cfg, err := particles.UnmarshalConfigYAML(data)
	if err != nil {
		c.yamlError(p, data, err)
		return nil
	}
	c.particles[p] = &cfg
	return &cfg
}

// loadEffect parses and caches an effect file, checks that its file-backed emitters exist, and reports parse errors, unknown parameter bindings and missing emitter files on the effect file itself.
func (c *checker) loadEffect(p string) *particles.Effect {
	if eff, ok := c.effects[p]; ok {
		return eff
	}
	c.effects[p] = nil
	data, ok := c.readFile(p)
	if !ok {
		return nil
	}
	eff, err := particles.UnmarshalEffectYAML(data)
	if err != nil {
		c.yamlError(p, data, err)
		return nil
	}
	var rootNode yaml.Node
	if err := yaml.Unmarshal(data, &rootNode); err != nil {
		c.yamlError(p, data, err)
		return nil
	}
	root := c.projectRoot(path.Dir(p))
	for i, em := range eff.Emitters {
		if em.File == "" {
			continue
		}
		q, ok := c.fileRef(p, yamlLine(&rootNode, []string{"emitters", strconv.Itoa(i), "file"}), root, em.File, "effect emitter")
		if ok {
			c.loadParticles(q)
		}
	}
	for i, em := range eff.Emitters3D {
		if em.File == "" {
			continue
		}
		q, ok := c.fileRef(p, yamlLine(&rootNode, []string{"emitters3d", strconv.Itoa(i), "file"}), root, em.File, "effect 3D emitter")
		if ok {
			c.checked[q] = true
			if data3D, ok := c.readFile(q); ok {
				if err := c.parseParticles3D(q, data3D); err != nil {
					c.yamlError(q, data3D, err)
				}
			}
		}
	}
	c.effects[p] = &eff
	return &eff
}

// yamlConnectionsCount returns the number of items in a scene's top-level connections sequence, or 0 when data is not valid YAML or has none.
func yamlConnectionsCount(data []byte) int {
	var root yaml.Node
	if yaml.Unmarshal(data, &root) != nil || len(root.Content) == 0 {
		return 0
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return 0
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value == "connections" && doc.Content[i+1].Kind == yaml.SequenceNode {
			return len(doc.Content[i+1].Content)
		}
	}
	return 0
}

// yamlError records err, from parsing the YAML file at p, at the line and column it is about: the field a sceneformat.FieldError names, each line a yaml.TypeError lists, the line a syntax error states, or the line and column a *loaderr.Error gives.
func (c *checker) yamlError(p string, data []byte, err error) {
	if fe, ok := errors.AsType[*sceneformat.FieldError](err); ok {
		var root yaml.Node
		line, col := 0, 0
		obj := ""
		if yaml.Unmarshal(data, &root) == nil {
			line, col = yamlPos(&root, fe.Path)
			line = min(line, yamlLineCount(data))
			obj = yamlFieldErrorObject(&root, fe.Path)
		}
		c.problemOnObject(p, line, col, obj, "%v", fe)
		return
	}
	if te, ok := errors.AsType[*yaml.TypeError](err); ok {
		for _, msg := range te.Errors {
			line, rest := splitYAMLLine(msg)
			c.problem(p, min(line, yamlLineCount(data)), "%s", rest)
		}
		return
	}
	line, rest := splitYAMLLine(err.Error())
	col := 0
	if e, ok := loaderr.As(err); ok {
		if line == 0 && e.Line > 0 {
			// A loader that reports a *loaderr.Error has already found the line; its message without the location is the problem.
			line, rest = e.Line, (&loaderr.Error{Field: e.Field, Problem: e.Problem, Expected: e.Expected, Err: e.Err}).Error()
		}
		if e.Column > 0 {
			col = e.Column
		}
	}
	c.problemAt(p, min(line, yamlLineCount(data)), col, "%s", rest)
}

// yamlLineCount returns how many lines YAML counts in data, breaking them at LF, CR, CRLF, NEL and the Unicode line and paragraph separators. YAML numbers the end of a document that stops without a final line break as the line after it, which a problem must not point past.
func yamlLineCount(data []byte) int {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	return 1 + strings.Count(s, "\n") + strings.Count(s, "\r") + strings.Count(s, "\u0085") + strings.Count(s, "\u2028") + strings.Count(s, "\u2029")
}

// splitYAMLLine takes the first "line N: " out of a yaml message and returns N and the rest, or 0 and msg when it names no line.
func splitYAMLLine(msg string) (int, string) {
	const prefix = "line "
	for off := 0; ; {
		idx := strings.Index(msg[off:], prefix)
		if idx < 0 {
			return 0, msg
		}
		start := off + idx
		digStart := start + len(prefix)
		p := digStart
		for p < len(msg) && msg[p] >= '0' && msg[p] <= '9' {
			p++
		}
		if p > digStart && p+1 < len(msg) && msg[p] == ':' && msg[p+1] == ' ' {
			n, err := strconv.Atoi(msg[digStart:p])
			if err != nil {
				return 0, msg
			}
			return n, msg[:start] + msg[p+2:]
		}
		off = digStart
	}
}

// yamlLine returns the line of the field that steps lead to from root, one mapping key or decimal sequence index per step: the line of a mapping key, or of a sequence item. When a step is not in the document, such as a required field left out, it returns the line of the nearest field above it.
func yamlLine(root *yaml.Node, steps []string) int {
	line, _ := yamlPos(root, steps)
	return line
}

// yamlPos returns the 1-based line and column of the field that steps lead to from root, one mapping key or decimal sequence index per step. When a step is not in the document, it returns the position of the nearest field above it.
func yamlPos(root *yaml.Node, steps []string) (int, int) {
	n := root
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	line, col := n.Line, n.Column
	for si, step := range steps {
		for n.Kind == yaml.AliasNode && n.Alias != nil {
			n = n.Alias
		}
		switch n.Kind {
		case yaml.MappingNode:
			var next *yaml.Node
			for i := 0; i+1 < len(n.Content); i += 2 {
				if n.Content[i].Value == step {
					key, val := n.Content[i], n.Content[i+1]
					line, col, next = key.Line, key.Column, val
					if si == len(steps)-1 && val != nil && val.Line == key.Line && val.Column > 0 {
						col = val.Column
					}
				}
			}
			if next == nil {
				return line, col
			}
			n = next
		case yaml.SequenceNode:
			i, err := strconv.Atoi(step)
			if err != nil || i < 0 || i >= len(n.Content) {
				return line, col
			}
			n = n.Content[i]
			line, col = n.Line, n.Column
		default:
			return line, col
		}
	}
	return line, col
}

// yamlFieldErrorObject resolves the scene object ID associated with a sceneformat.FieldError
// path (under layers[*].objects[*]..., overrides.<id>..., or connections[*].from/to) when present in root.
func yamlFieldErrorObject(root *yaml.Node, steps []string) string {
	if root == nil || len(steps) < 2 {
		return ""
	}
	doc := root
	if doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 {
		doc = doc.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return ""
	}
	lookup := func(n *yaml.Node, key string) *yaml.Node {
		if n == nil || n.Kind != yaml.MappingNode {
			return nil
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				return n.Content[i+1]
			}
		}
		return nil
	}
	// Collect existing object IDs in the scene so connection errors attach to a live endpoint.
	liveIDs := make(map[string]bool)
	var collectIDs func(seq *yaml.Node)
	collectIDs = func(seq *yaml.Node) {
		if seq == nil || seq.Kind != yaml.SequenceNode {
			return
		}
		for _, item := range seq.Content {
			if idNode := lookup(item, "id"); idNode != nil && idNode.Value != "" {
				liveIDs[idNode.Value] = true
			}
			collectIDs(lookup(item, "children"))
		}
	}
	if layers := lookup(doc, "layers"); layers != nil && layers.Kind == yaml.SequenceNode {
		for _, layer := range layers.Content {
			collectIDs(lookup(layer, "objects"))
		}
	}

	switch steps[0] {
	case "layers":
		// Walk down layers[i].objects[j](.children[k])* and remember the innermost object ID.
		cur := doc
		lastID := ""
		for i := 0; i < len(steps); i++ {
			step := steps[i]
			switch cur.Kind {
			case yaml.MappingNode:
				next := lookup(cur, step)
				if next == nil {
					return lastID
				}
				cur = next
			case yaml.SequenceNode:
				idx, err := strconv.Atoi(step)
				if err != nil || idx < 0 || idx >= len(cur.Content) {
					return lastID
				}
				cur = cur.Content[idx]
				if i >= 3 && (steps[i-1] == "objects" || steps[i-1] == "children") {
					if idNode := lookup(cur, "id"); idNode != nil && idNode.Value != "" {
						lastID = idNode.Value
					}
				}
			default:
				return lastID
			}
		}
		return lastID
	case "overrides":
		return steps[1]
	case "connections":
		conns := lookup(doc, "connections")
		idx, err := strconv.Atoi(steps[1])
		if conns == nil || conns.Kind != yaml.SequenceNode || err != nil || idx < 0 || idx >= len(conns.Content) {
			return ""
		}
		conn := conns.Content[idx]
		fromID := ""
		toID := ""
		if n := lookup(conn, "from"); n != nil {
			fromID = n.Value
		}
		if n := lookup(conn, "to"); n != nil {
			toID = n.Value
		}
		field := ""
		if len(steps) >= 3 {
			field = steps[2]
		}
		// Attach to the live object endpoint.
		if field == "from" {
			if liveIDs[toID] {
				return toID
			}
			if liveIDs[fromID] {
				return fromID
			}
		} else {
			if liveIDs[fromID] {
				return fromID
			}
			if liveIDs[toID] {
				return toID
			}
		}
	}
	return ""
}

// partitionModels loads the models a partitioned scene's objects name, through the checker's model cache, so checkPartition sizes model objects by their geometry as `game release` does. A model that does not resolve or load yields an empty document, which places its object by its pivot: the object's own model check reports that model.
type partitionModels struct{ s *sceneCheck }

// Model implements sceneformat.ModelResolver.
func (m partitionModels) Model(ref string) (*gltf.Document, error) {
	if p, err := resolve(m.s.project, ref); err == nil && m.s.fileMissing(p) == nil {
		if doc := m.s.loadModel(p); doc != nil {
			return doc, nil
		}
	}
	return &gltf.Document{}, nil
}

// checkPartition validates partition budgets (maxObjectsPerCell) and refuses cross-cell connections whose target is not alwaysLoaded, reporting exact file and line diagnostics in s.path.
func (s *sceneCheck) checkPartition(doc *sceneformat.SceneDoc, ownConnOffset int) {
	report, err := sceneformat.CheckPartition(doc, sceneformat.PartitionOptions{Source: s.path, Resolver: partitionModels{s}})
	if err != nil {
		// A model object whose modelNode or modelMesh its model lacks (or whose model did not load, leaving an empty document) cannot be measured. Its own model check, in this file or in the instanced scene's, already reports that, so the budgets and connections are still checked with every model object placed by its pivot instead of failing the whole partition a second time.
		if pivots, perr := sceneformat.CheckPartition(doc, sceneformat.PartitionOptions{Source: s.path}); perr == nil {
			report, err = pivots, nil
		}
	}
	if err != nil {
		line, col := s.pos("partition")
		s.problemAt(s.path, line, col, "%v", err)
		return
	}
	for _, cell := range report.OverBudgetCells {
		var line, col int
		gridLabel := cell.Grid
		if gridLabel == "" {
			gridLabel = "default"
			line, col = s.pos("partition", "maxObjectsPerCell")
		} else if s.doc != nil && s.doc.Partition != nil {
			idx := slices.IndexFunc(s.doc.Partition.Grids, func(g sceneformat.PartitionGrid) bool { return g.Name == cell.Grid })
			if idx >= 0 {
				line, col = s.pos("partition", "grids", strconv.Itoa(idx), "maxObjectsPerCell")
				if line == 0 {
					line, col = s.pos("partition", "grids", strconv.Itoa(idx))
				}
			}
		}
		if line == 0 {
			line, col = s.pos("partition", "maxObjectsPerCell")
		}
		if line == 0 {
			line, col = s.pos("partition")
		}
		s.problemAt(s.path, line, col, "sceneformat: partition grid %q cell (%d, %d) has %d objects, exceeding maxObjectsPerCell budget of %d", gridLabel, cell.Coord.X, cell.Coord.Y, cell.ObjectCount, cell.Budget)
	}
	for _, cc := range report.CrossCellConnections {
		ownIdx := cc.Index - ownConnOffset
		if ownIdx < 0 {
			continue // The connection came from an instanced or inherited scene, which is checked on its own file.
		}
		line, col := s.pos("connections", strconv.Itoa(ownIdx), "to")
		if line == 0 {
			line, col = s.pos("connections", strconv.Itoa(ownIdx))
		}
		s.problemOnObject(
			s.path,
			line,
			col,
			cc.Connection.From,
			"sceneformat: connection %d (%q %s -> %q %s) crosses partition cells (%s -> %s); mark target %q alwaysLoaded or place both objects in the same cell",
			ownIdx,
			cc.Connection.From,
			cc.Connection.Event,
			cc.Connection.To,
			cc.Connection.Handler,
			formatCellAssignment(cc.From),
			formatCellAssignment(cc.To),
			cc.Connection.To,
		)
	}
}

func formatCellAssignment(a sceneformat.CellAssignment) string {
	if a.AlwaysLoaded {
		return "alwaysLoaded"
	}
	grid := a.Grid
	if grid == "" {
		grid = "default"
	}
	return fmt.Sprintf("%s(%d,%d)", grid, a.Coord.X, a.Coord.Y)
}
