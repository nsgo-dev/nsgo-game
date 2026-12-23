package editor

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// ObjectOrigin identifies where an object in the active scene originates.
type ObjectOrigin int

const (
	// ObjectLocal is an object defined directly in Editor.Doc.
	ObjectLocal ObjectOrigin = iota
	// ObjectInstanced is an object brought in by a local scene instance (ObjectDoc.Scene) in Editor.Doc.
	ObjectInstanced
	// ObjectInherited is an object brought in by the scene's base scene (SceneDoc.Inherits), including any instanced objects inside that base scene.
	ObjectInherited
)

// String returns a human-readable label for the object origin.
func (o ObjectOrigin) String() string {
	switch o {
	case ObjectInstanced:
		return "instanced"
	case ObjectInherited:
		return "inherited"
	default:
		return "local"
	}
}

// ObjectOverrideInfo describes an object's origin and where edits to it record overrides.
type ObjectOverrideInfo struct {
	// ID is the object's full ID in the resolved scene (for example "enemy_1/body" or "hero").
	ID string
	// Origin is ObjectLocal, ObjectInstanced, or ObjectInherited.
	Origin ObjectOrigin
	// Layer is the name of the layer holding the object in the resolved scene.
	Layer string
	// InstanceID is the ID of the owning local scene-instancing object in Editor.Doc when Origin is ObjectInstanced, or "" otherwise.
	InstanceID string
	// Key is the override map key: the object's ID inside the instanced scene when Origin is ObjectInstanced, or the full ID when Origin is ObjectInherited.
	Key string
	// SourceScene is the slash-separated path of the scene file that defines this object (instance.Scene or Editor.Doc.Inherits).
	SourceScene string
}

// baseSceneCache caches resolved un-overridden source scenes for one revision of the editor.
type baseSceneCache struct {
	rev       uint64
	scenesRev uint64
	doc       *sceneformat.SceneDoc
	resolved  map[string]*sceneformat.SceneDoc
}

// instanceCountCache caches per-file scene instance counts scanned from disk for one (ProjectPath, filesRev, scenesRev).
type instanceCountCache struct {
	projectPath string
	filesRev    uint64
	scenesRev   uint64
	// perFile maps clean project scene path -> map[referencedScenePath]count.
	perFile   map[string]map[string]int
	diskScans uint64
}

// resolvedDoc returns the scene document as resolved (Built.Doc when valid), falling back to e.Doc.
func (e *Editor) resolvedDoc() *sceneformat.SceneDoc {
	if e == nil {
		return nil
	}
	if e.Built != nil && e.BuildErr == nil && e.Built.Doc != nil {
		return e.Built.Doc
	}
	return e.Doc
}

// FindResolvedObject locates object id in Editor.Doc or, for instanced and inherited objects,
// in the resolved BuiltScene document, returning the ObjectDoc and its layer name.
func (e *Editor) FindResolvedObject(id string) (*sceneformat.ObjectDoc, string) {
	if e == nil || id == "" {
		return nil, ""
	}
	if obj, lname := e.findObjectWithLayer(id); obj != nil {
		return obj, lname
	}
	if e.Built != nil && e.Built.Doc != nil && e.Built.Doc != e.Doc {
		if loc := locateObject(e.Built.Doc, id); loc.obj != nil {
			return loc.obj, e.Built.Doc.Layers[loc.layer].Name
		}
	}
	return nil, ""
}

// ObjectParentID returns the resolved parent object ID for id, or an empty string when id is top-level or absent.
func (e *Editor) ObjectParentID(id string) string {
	path := e.resolvedObjectPath(id)
	if len(path) < 2 {
		return ""
	}
	return path[len(path)-2].ID
}

// resolvedObjectPath returns the ancestor chain from top-level object down to id in the resolved scene,
// falling back to e.Doc.
func (e *Editor) resolvedObjectPath(id string) []*sceneformat.ObjectDoc {
	if e == nil || id == "" {
		return nil
	}
	if doc := e.resolvedDoc(); doc != nil {
		if path := objectPath(doc, id); path != nil {
			return path
		}
	}
	return objectPath(e.Doc, id)
}

// ObjectOverrideInfo returns origin and override routing metadata for object id.
// If id does not exist in either Editor.Doc or the resolved scene, the returned info has an empty ID.
func (e *Editor) ObjectOverrideInfo(id string) ObjectOverrideInfo {
	if e == nil || e.Doc == nil || id == "" {
		return ObjectOverrideInfo{}
	}
	if obj, lname := e.findObjectWithLayer(id); obj != nil {
		return ObjectOverrideInfo{
			ID:          id,
			Origin:      ObjectLocal,
			Layer:       lname,
			SourceScene: obj.Scene,
		}
	}
	if e.Built == nil || e.Built.Doc == nil {
		return ObjectOverrideInfo{}
	}
	loc := locateObject(e.Built.Doc, id)
	if loc.obj == nil {
		return ObjectOverrideInfo{}
	}
	layerName := e.Built.Doc.Layers[loc.layer].Name
	path := objectPath(e.Built.Doc, id)
	for i := len(path) - 2; i >= 0; i-- {
		ancID := path[i].ID
		if localAnc, _, _ := e.FindObject(ancID); localAnc != nil && localAnc.Scene != "" && strings.HasPrefix(id, ancID+"/") {
			return ObjectOverrideInfo{
				ID:          id,
				Origin:      ObjectInstanced,
				Layer:       layerName,
				InstanceID:  ancID,
				Key:         strings.TrimPrefix(id, ancID+"/"),
				SourceScene: localAnc.Scene,
			}
		}
	}
	if e.Doc.Inherits != "" {
		return ObjectOverrideInfo{
			ID:          id,
			Origin:      ObjectInherited,
			Layer:       layerName,
			Key:         id,
			SourceScene: e.Doc.Inherits,
		}
	}
	return ObjectOverrideInfo{}
}

// ObjectOrigin returns whether id is a local, instanced, or inherited object.
func (e *Editor) ObjectOrigin(id string) ObjectOrigin {
	return e.ObjectOverrideInfo(id).Origin
}

// resolveSourceScene loads and resolves scenePath through e.Resolver, cached per editor revision.
func (e *Editor) resolveSourceScene(scenePath string) (*sceneformat.SceneDoc, error) {
	if e == nil || scenePath == "" {
		return nil, errors.New("editor: empty source scene path")
	}
	c := &e.baseScenes
	if c.resolved == nil || c.rev != e.revision || c.scenesRev != e.scenesRev || c.doc != e.Doc {
		*c = baseSceneCache{
			rev:       e.revision,
			scenesRev: e.scenesRev,
			doc:       e.Doc,
			resolved:  make(map[string]*sceneformat.SceneDoc),
		}
	}
	if doc, ok := c.resolved[scenePath]; ok {
		return doc, nil
	}
	scenes, ok := e.Resolver.(sceneformat.SceneResolver)
	if !ok {
		return nil, errNoSceneResolver
	}
	raw, err := scenes.Scene(scenePath)
	if err != nil {
		return nil, err
	}
	res, err := sceneformat.ResolveWith(raw, scenes, sceneformat.ResolveOptions{Components: e.components})
	if _, isComp := errors.AsType[*sceneformat.ComponentError](err); isComp && e.components != nil {
		res, err = sceneformat.Resolve(raw, scenes)
	}
	if err != nil {
		return nil, err
	}
	c.resolved[scenePath] = res
	return res, nil
}

// baseObjectFor returns the un-overridden ObjectDoc from the source scene for an instanced or inherited object.
func (e *Editor) baseObjectFor(info ObjectOverrideInfo) (*sceneformat.ObjectDoc, error) {
	if info.Origin == ObjectLocal || info.SourceScene == "" {
		return nil, nil
	}
	src, err := e.resolveSourceScene(info.SourceScene)
	if err != nil {
		return nil, err
	}
	loc := locateObject(src, info.Key)
	if loc.obj == nil {
		return nil, fmt.Errorf("editor: source scene %q has no object %q", info.SourceScene, info.Key)
	}
	return loc.obj, nil
}

// baseLayerFor returns the un-overridden LayerDoc from the base scene for an inherited layer.
func (e *Editor) baseLayerFor(layerName string) (*sceneformat.LayerDoc, error) {
	if e == nil || e.Doc == nil || e.Doc.Inherits == "" {
		return nil, nil
	}
	src, err := e.resolveSourceScene(e.Doc.Inherits)
	if err != nil {
		return nil, err
	}
	for i := range src.Layers {
		if src.Layers[i].Name == layerName {
			return &src.Layers[i], nil
		}
	}
	return nil, fmt.Errorf("editor: base scene %q has no layer %q", e.Doc.Inherits, layerName)
}

// checkCandidateScene validates candidate and, if it references other scenes, resolves it
// (serving candidate for e.ScenePath when set so cycles are caught) and validates components,
// physics layers, and connections on the resolved scene as well.
func (e *Editor) checkCandidateScene(candidate *sceneformat.SceneDoc) (*sceneformat.SceneDoc, error) {
	if err := sceneformat.Validate(candidate); err != nil {
		return nil, err
	}
	if e.components != nil {
		if err := sceneformat.ValidateComponents(candidate, e.components); err != nil {
			return nil, err
		}
	}
	layers := e.PhysicsLayers()
	if layers != nil {
		if err := sceneformat.ValidatePhysicsLayers(candidate, layers); err != nil {
			return nil, err
		}
	}
	if !candidate.RefersToScenes() {
		if e.components != nil && len(candidate.Connections) > 0 {
			if err := sceneformat.ValidateConnections(candidate, e.components); err != nil {
				return nil, err
			}
		}
		return candidate, nil
	}
	scenes, ok := e.Resolver.(sceneformat.SceneResolver)
	if !ok {
		return nil, errNoSceneResolver
	}
	var (
		res *sceneformat.SceneDoc
		err error
	)
	if e.ScenePath == "" {
		res, err = sceneformat.ResolveWith(candidate, scenes, sceneformat.ResolveOptions{Components: e.components})
	} else {
		probe := &sceneformat.SceneDoc{Version: max(candidate.Version, sceneformat.CurrentVersion), Inherits: e.ScenePath}
		res, err = sceneformat.ResolveWith(probe, editedScene{SceneResolver: scenes, path: e.ScenePath, doc: candidate}, sceneformat.ResolveOptions{Components: e.components})
	}
	if err != nil {
		return nil, err
	}
	if err := sceneformat.Validate(res); err != nil {
		return nil, err
	}
	if e.components != nil {
		if err := sceneformat.ValidateComponents(res, e.components); err != nil {
			return nil, err
		}
	}
	if layers != nil {
		if err := sceneformat.ValidatePhysicsLayers(res, layers); err != nil {
			return nil, err
		}
	}
	if e.components != nil && len(res.Connections) > 0 {
		if err := sceneformat.ValidateConnections(res, e.components); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// currentOverrideFor returns a deep copy of the existing ObjectOverride for info, whether it existed, and whether its map was nil.
func (e *Editor) currentOverrideFor(doc *sceneformat.SceneDoc, info ObjectOverrideInfo) (ov sceneformat.ObjectOverride, existed, wasNilMap bool, ok bool) {
	switch info.Origin {
	case ObjectInstanced:
		loc := locateObject(doc, info.InstanceID)
		if loc.obj == nil || loc.obj.Scene == "" {
			return sceneformat.ObjectOverride{}, false, false, false
		}
		wasNilMap = loc.obj.Overrides == nil
		if existing, has := loc.obj.Overrides[info.Key]; has {
			return cloneResolvedObjectOverride(existing), true, wasNilMap, true
		}
		return sceneformat.ObjectOverride{}, false, wasNilMap, true
	case ObjectInherited:
		if doc.Inherits == "" {
			return sceneformat.ObjectOverride{}, false, false, false
		}
		wasNilMap = doc.Overrides == nil
		if existing, has := doc.Overrides[info.Key]; has {
			return cloneResolvedObjectOverride(existing), true, wasNilMap, true
		}
		return sceneformat.ObjectOverride{}, false, wasNilMap, true
	default:
		return sceneformat.ObjectOverride{}, false, false, false
	}
}

// setOverrideOnDoc writes or removes ov for info in doc, pruning empty maps.
func setOverrideOnDoc(doc *sceneformat.SceneDoc, info ObjectOverrideInfo, ov sceneformat.ObjectOverride, existed bool, wasNilMap bool) bool {
	var target *map[string]sceneformat.ObjectOverride
	switch info.Origin {
	case ObjectInstanced:
		loc := locateObject(doc, info.InstanceID)
		if loc.obj == nil {
			return false
		}
		target = &loc.obj.Overrides
	case ObjectInherited:
		target = &doc.Overrides
	default:
		return false
	}
	normalizeObjectOverride(&ov)
	if !existed || isEmptyObjectOverride(ov) {
		if *target != nil {
			delete(*target, info.Key)
			if len(*target) == 0 {
				*target = nil
			}
		}
		if len(*target) == 0 && wasNilMap {
			*target = nil
		}
		return true
	}
	if *target == nil {
		*target = make(map[string]sceneformat.ObjectOverride)
	}
	(*target)[info.Key] = cloneResolvedObjectOverride(ov)
	return true
}

// editObjectOverride applies mutate to the ObjectOverride of an instanced or inherited object,
// verifies that the resulting document validates and resolves cleanly, and executes one undoable command.
func (e *Editor) editObjectOverride(id, label string, minVersion int, mutate func(ov *sceneformat.ObjectOverride, resolved, base *sceneformat.ObjectDoc) error) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: nil scene document")
	}
	if e.playing {
		return ErrPlaying
	}
	info := e.ObjectOverrideInfo(id)
	if info.Origin == ObjectLocal || info.ID == "" {
		return fmt.Errorf("editor: object %q not found", id)
	}
	if e.BuildErr != nil {
		return fmt.Errorf("editor: cannot override %q while scene fails to resolve: %w", id, e.BuildErr)
	}
	resolved, _ := e.FindResolvedObject(id)
	if resolved == nil {
		return fmt.Errorf("editor: object %q not found", id)
	}
	base, err := e.baseObjectFor(info)
	if err != nil {
		return err
	}
	oldOv, hadOld, wasNilMap, ok := e.currentOverrideFor(e.Doc, info)
	if !ok {
		return fmt.Errorf("editor: cannot locate override owner for %q", id)
	}
	nextOv := cloneResolvedObjectOverride(oldOv)
	if err := mutate(&nextOv, resolved, base); err != nil {
		return err
	}
	normalizeObjectOverride(&nextOv)
	hasNext := !isEmptyObjectOverride(nextOv)
	if hadOld == hasNext && reflect.DeepEqual(oldOv, nextOv) {
		return nil
	}
	reqVersion := max(2, minVersion)
	if nextOv.Light != nil || nextOv.Camera != nil {
		reqVersion = max(reqVersion, sceneformat.CurrentVersion)
	}
	candidate := e.Doc.Clone()
	if candidate.Version < reqVersion && hasNext {
		candidate.Version = reqVersion
	}
	setOverrideOnDoc(candidate, info, nextOv, hasNext, wasNilMap)
	if _, err := e.checkCandidateScene(candidate); err != nil {
		return err
	}
	e.History.Execute(&objectOverrideCmd{
		ed:          e,
		info:        info,
		label:       label,
		oldOv:       oldOv,
		hadOld:      hadOld,
		wasNilMap:   wasNilMap,
		newOv:       nextOv,
		hasNew:      hasNext,
		prevVersion: e.Doc.Version,
		nextVersion: candidate.Version,
	})
	return nil
}

type objectOverrideCmd struct {
	ed          *Editor
	info        ObjectOverrideInfo
	label       string
	oldOv       sceneformat.ObjectOverride
	hadOld      bool
	wasNilMap   bool
	newOv       sceneformat.ObjectOverride
	hasNew      bool
	prevVersion int
	nextVersion int
}

func (c *objectOverrideCmd) Label() string { return c.label }

func (c *objectOverrideCmd) Do() {
	if c.ed.Doc == nil {
		return
	}
	if c.hasNew && c.ed.Doc.Version < c.nextVersion {
		c.ed.Doc.Version = c.nextVersion
	}
	setOverrideOnDoc(c.ed.Doc, c.info, c.newOv, c.hasNew, c.wasNilMap)
	c.ed.Status = c.label
}

func (c *objectOverrideCmd) Undo() {
	if c.ed.Doc == nil {
		return
	}
	setOverrideOnDoc(c.ed.Doc, c.info, c.oldOv, c.hadOld, c.wasNilMap)
	c.ed.Doc.Version = c.prevVersion
}

// --- Override Inspection & Revert APIs ---

// ObjectOverrideFields returns the sorted list of overridden field keys on objectID
// (such as "x", "y", "name", "sprite", "castShadow", "property:speed", "parameter:hp", "component:health.hp").
// When objectID is a local scene instance root, it returns all override target keys ("body", ...).
func (e *Editor) ObjectOverrideFields(objectID string) []string {
	if e == nil || e.Doc == nil || objectID == "" {
		return nil
	}
	info := e.ObjectOverrideInfo(objectID)
	if info.Origin == ObjectLocal {
		obj, _, _ := e.FindObject(objectID)
		if obj == nil || len(obj.Overrides) == 0 {
			return nil
		}
		return slices.Sorted(maps.Keys(obj.Overrides))
	}
	ov, existed, _, ok := e.currentOverrideFor(e.Doc, info)
	if !ok || !existed {
		return nil
	}
	base, _ := e.baseObjectFor(info)
	return objectOverrideFieldKeys(ov, base)
}

// objectOverrideFieldKeys returns the sorted keys of the fields ov sets: a field's YAML name, "property:<key>" and "parameter:<key>" for each property and parameter entry, and "component:<name>" or "component:<name>.<field>" for component entries, compared against base's components.
func objectOverrideFieldKeys(ov sceneformat.ObjectOverride, base *sceneformat.ObjectDoc) []string {
	var fields []string
	if ov.Name != nil {
		fields = append(fields, "name")
	}
	if ov.Prefab != nil {
		fields = append(fields, "prefab")
	}
	if ov.Groups != nil {
		fields = append(fields, "groups")
	}
	if ov.X != nil {
		fields = append(fields, "x")
	}
	if ov.Y != nil {
		fields = append(fields, "y")
	}
	if ov.Z != nil {
		fields = append(fields, "z")
	}
	if ov.PosZ != nil {
		fields = append(fields, "posZ")
	}
	if ov.OriginX != nil {
		fields = append(fields, "originX")
	}
	if ov.OriginY != nil {
		fields = append(fields, "originY")
	}
	if ov.Rotation != nil {
		fields = append(fields, "rotation")
	}
	if ov.RotX != nil {
		fields = append(fields, "rotX")
	}
	if ov.RotY != nil {
		fields = append(fields, "rotY")
	}
	if ov.RotZ != nil {
		fields = append(fields, "rotZ")
	}
	if ov.ScaleX != nil {
		fields = append(fields, "scaleX")
	}
	if ov.ScaleY != nil {
		fields = append(fields, "scaleY")
	}
	if ov.ScaleZ != nil {
		fields = append(fields, "scaleZ")
	}
	if ov.SkewX != nil {
		fields = append(fields, "skewX")
	}
	if ov.SkewY != nil {
		fields = append(fields, "skewY")
	}
	if ov.TopLevel != nil {
		fields = append(fields, "topLevel")
	}
	if ov.Depth != nil {
		fields = append(fields, "depth")
	}
	if ov.Mesh != nil {
		fields = append(fields, "mesh")
	}
	if ov.Subdivide != nil {
		fields = append(fields, "subdivide")
	}
	if ov.Model != nil {
		fields = append(fields, "model")
	}
	if ov.ModelNode != nil {
		fields = append(fields, "modelNode")
	}
	if ov.ModelMesh != nil {
		fields = append(fields, "modelMesh")
	}
	if ov.Array != nil {
		fields = append(fields, "array")
	}
	if ov.MorphWeights != nil {
		fields = append(fields, "morphWeights")
	}
	if ov.NodeMasks != nil {
		fields = append(fields, "nodeMasks")
	}
	if ov.ModelLights != nil {
		fields = append(fields, "modelLights")
	}
	if ov.ModelLightIntensity != nil {
		fields = append(fields, "modelLightIntensity")
	}
	if ov.GridMap != nil {
		fields = append(fields, "gridMap")
	}
	if ov.GridMapColliders != nil {
		fields = append(fields, "gridMapColliders")
	}
	if ov.Terrain != nil {
		fields = append(fields, "terrain")
	}
	if ov.Occluder != nil {
		fields = append(fields, "occluder")
	}
	if ov.CastShadow != nil {
		fields = append(fields, "castShadow")
	}
	if ov.RayVisibility != nil {
		fields = append(fields, "rayVisibility")
	}
	if ov.Holdout != nil {
		fields = append(fields, "holdout")
	}
	if ov.ShadowCatcher != nil {
		fields = append(fields, "shadowCatcher")
	}
	if ov.ReceiveShadow != nil {
		fields = append(fields, "receiveShadow")
	}
	if ov.Layers != nil {
		fields = append(fields, "layers")
	}
	if ov.VisibilityRange != nil {
		fields = append(fields, "visibilityRange")
	}
	if ov.SkipOcclusion != nil {
		fields = append(fields, "skipOcclusion")
	}
	if ov.Deform != nil {
		fields = append(fields, "deform")
	}
	if ov.ExtraCullMargin != nil {
		fields = append(fields, "extraCullMargin")
	}
	if ov.FlipX != nil {
		fields = append(fields, "flipX")
	}
	if ov.FlipY != nil {
		fields = append(fields, "flipY")
	}
	if ov.Alpha != nil {
		fields = append(fields, "alpha")
	}
	if ov.Modulate != nil {
		fields = append(fields, "modulate")
	}
	if ov.SelfModulate != nil {
		fields = append(fields, "selfModulate")
	}
	if ov.Visible != nil {
		fields = append(fields, "visible")
	}
	if ov.VisibilityLayers != nil {
		fields = append(fields, "visibilityLayers")
	}
	if ov.Tint != nil {
		fields = append(fields, "tint")
	}
	if ov.LightMask != nil {
		fields = append(fields, "lightMask")
	}
	if ov.ClipChildren != nil {
		fields = append(fields, "clipChildren")
	}
	if ov.CanvasGroup != nil {
		fields = append(fields, "canvasGroup")
	}
	if ov.BackBufferCopy != nil {
		fields = append(fields, "backBufferCopy")
	}
	if ov.Graphics2D != nil {
		fields = append(fields, "graphics2d")
	}
	if ov.ZAsRelative != nil {
		fields = append(fields, "zAsRelative")
	}
	if ov.YSort != nil {
		fields = append(fields, "ySort")
	}
	if ov.YSortOrigin != nil {
		fields = append(fields, "ySortOrigin")
	}
	if ov.Sprite != nil {
		fields = append(fields, "sprite")
	}
	if ov.Material != nil {
		fields = append(fields, "material")
	}
	if ov.LocalMaterial != nil {
		fields = append(fields, "localMaterial")
	}
	if ov.MaterialOverlay != nil {
		fields = append(fields, "materialOverlay")
	}
	if ov.ShaderParams != nil {
		fields = append(fields, "shaderParams")
	}
	if ov.Particles != nil {
		fields = append(fields, "particles")
	}
	if ov.Light != nil {
		fields = append(fields, "light")
	}
	if ov.Camera != nil {
		fields = append(fields, "camera")
	}
	if ov.ReflectionProbe != nil {
		fields = append(fields, "reflectionProbe")
	}
	if ov.PlanarReflectionProbe != nil {
		fields = append(fields, "planarReflectionProbe")
	}
	if ov.LightProbeGrid != nil {
		fields = append(fields, "lightProbeGrid")
	}
	if ov.FogVolume != nil {
		fields = append(fields, "fogVolume")
	}
	if ov.SmokeDomain != nil {
		fields = append(fields, "smokeDomain")
	}
	if ov.LiquidDomain != nil {
		fields = append(fields, "liquidDomain")
	}
	if ov.SoftBody3D != nil {
		fields = append(fields, "softBody3d")
	}
	if ov.CSG != nil {
		fields = append(fields, "csg")
	}
	if ov.Skin != nil {
		fields = append(fields, "skin")
	}
	if ov.Sound != nil {
		fields = append(fields, "sound")
	}
	if ov.SoundZone != nil {
		fields = append(fields, "soundZone")
	}
	if ov.SoundPortal != nil {
		fields = append(fields, "soundPortal")
	}
	if ov.AcousticMaterial != nil {
		fields = append(fields, "acousticMaterial")
	}
	if ov.Lightmap != nil {
		fields = append(fields, "lightmap")
	}
	if ov.Decal != nil {
		fields = append(fields, "decal")
	}
	if ov.Fur != nil {
		fields = append(fields, "fur")
	}
	if ov.Particles3D != nil {
		fields = append(fields, "particles3d")
	}
	if ov.Label3D != nil {
		fields = append(fields, "label3d")
	}
	if ov.Sprite3D != nil {
		fields = append(fields, "sprite3d")
	}
	if ov.Path3D != nil {
		fields = append(fields, "path3d")
	}
	if ov.Script != nil {
		fields = append(fields, "script")
	}
	if ov.AlwaysLoaded != nil {
		fields = append(fields, "alwaysLoaded")
	}
	if ov.Grid != nil {
		fields = append(fields, "grid")
	}
	if len(ov.Limits) > 0 {
		fields = append(fields, "limits")
	}
	if ov.DataLayers != nil {
		fields = append(fields, "dataLayers")
	}
	for _, k := range sortedMapKeys(ov.Properties) {
		fields = append(fields, "property:"+k)
	}
	for _, k := range sortedMapKeys(ov.Parameters) {
		fields = append(fields, "parameter:"+k)
	}
	for _, cn := range sortedMapKeys(ov.Components) {
		var baseMap map[string]any
		baseHasComp := false
		if base != nil && base.Components != nil {
			if raw, ok := base.Components[cn]; ok {
				baseHasComp = true
				baseMap, _ = raw.(map[string]any)
			}
		}
		if !baseHasComp {
			fields = append(fields, "component:"+cn)
		}
		ovMap, ok := ov.Components[cn].(map[string]any)
		if !ok {
			if baseHasComp {
				fields = append(fields, "component:"+cn)
			}
			continue
		}
		seen := make(map[string]bool)
		for _, fk := range sortedMapKeys(ovMap) {
			seen[fk] = true
			bv, hasBase := baseMap[fk]
			if !baseHasComp || !hasBase || !reflect.DeepEqual(ovMap[fk], bv) {
				fields = append(fields, "component:"+cn+"."+fk)
			}
		}
		for _, fk := range sortedMapKeys(baseMap) {
			if !seen[fk] {
				fields = append(fields, "component:"+cn+"."+fk)
			}
		}
	}
	slices.Sort(fields)
	return fields
}

// HasObjectOverride reports whether fieldKey is currently overridden on objectID.
func (e *Editor) HasObjectOverride(objectID, fieldKey string) bool {
	if e == nil || e.Doc == nil || objectID == "" || fieldKey == "" {
		return false
	}
	info := e.ObjectOverrideInfo(objectID)
	if info.Origin == ObjectLocal {
		return false
	}
	return slices.Contains(e.ObjectOverrideFields(objectID), fieldKey)
}

// ObjectHasAnyOverride reports whether objectID (an instanced/inherited object, or a local scene instance root) has any overrides recorded.
func (e *Editor) ObjectHasAnyOverride(objectID string) bool {
	return len(e.ObjectOverrideFields(objectID)) > 0
}

// InstanceOverrideCount returns the total number of overridden fields across all targets of a local scene instance root (or on the owning instance of an instanced child).
func (e *Editor) InstanceOverrideCount(objectID string) int {
	if e == nil || e.Doc == nil || objectID == "" {
		return 0
	}
	info := e.ObjectOverrideInfo(objectID)
	switch info.Origin {
	case ObjectLocal:
		obj, _, _ := e.FindObject(objectID)
		if obj == nil || obj.Scene == "" {
			return 0
		}
		total := 0
		for key := range obj.Overrides {
			total += len(e.ObjectOverrideFields(obj.ID + "/" + key))
		}
		return total
	case ObjectInstanced:
		return len(e.ObjectOverrideFields(objectID))
	case ObjectInherited:
		return len(e.ObjectOverrideFields(objectID))
	default:
		return 0
	}
}

// ObjectBaseValue returns a short human-readable string of the un-overridden source value for fieldKey on objectID.
func (e *Editor) ObjectBaseValue(objectID, fieldKey string) string {
	info := e.ObjectOverrideInfo(objectID)
	if info.Origin == ObjectLocal {
		return ""
	}
	base, err := e.baseObjectFor(info)
	if err != nil || base == nil {
		return ""
	}
	fmtF32 := func(v float32) string { return strconv.FormatFloat(float64(v), 'g', -1, 32) }
	switch fieldKey {
	case "name":
		if base.Name == "" {
			return `""`
		}
		return fmt.Sprintf("%q", base.Name)
	case "prefab":
		return fmt.Sprintf("%q", base.Prefab)
	case "groups":
		if len(base.Groups) == 0 {
			return "none"
		}
		return strings.Join(base.Groups, ", ")
	case "x":
		return fmtF32(base.X)
	case "y":
		return fmtF32(base.Y)
	case "posZ":
		return fmtF32(base.PosZ)
	case "originX":
		return fmtF32(base.OriginX)
	case "originY":
		return fmtF32(base.OriginY)
	case "rotation":
		return fmtF32(base.Rotation)
	case "rotX":
		return fmtF32(base.RotX)
	case "rotY":
		return fmtF32(base.RotY)
	case "rotZ":
		return fmtF32(base.RotZ)
	case "scaleX":
		return fmtF32(base.EffectiveScaleX())
	case "scaleY":
		return fmtF32(base.EffectiveScaleY())
	case "scaleZ":
		return fmtF32(base.EffectiveScaleZ())
	case "depth":
		return fmtF32(base.Depth)
	case "mesh":
		if base.Mesh == "" {
			return "none"
		}
		return base.Mesh
	case "model":
		if base.Model == "" {
			return "none"
		}
		return base.Model
	case "gridMap":
		if base.GridMap == "" {
			return "none"
		}
		return base.GridMap
	case "occluder":
		if base.Occluder == nil {
			return "none"
		}
		return string(base.Occluder.Mode)
	case "flipX":
		return strconv.FormatBool(base.FlipX)
	case "flipY":
		return strconv.FormatBool(base.FlipY)
	case "alpha":
		return fmtF32(base.EffectiveAlpha())
	case "modulate":
		return base.Modulate
	case "selfModulate":
		return base.SelfModulate
	case "visible":
		return strconv.FormatBool(base.IsVisible())
	case "visibilityLayers":
		return strings.Join(base.VisibilityLayers, ", ")
	case "lightMask":
		if base.LightMask == nil {
			return "inherit"
		}
		return strconv.FormatUint(uint64(*base.LightMask), 10)
	case "z":
		return strconv.Itoa(base.Z)
	case "sprite":
		if base.Sprite == nil {
			return "none"
		}
		return base.Sprite.Atlas + "/" + base.Sprite.Frame
	case "material":
		if base.Material == "" {
			return "none"
		}
		return base.Material
	case "particles":
		if base.Particles == nil {
			return "none"
		}
		return base.Particles.File
	case "light":
		if base.Light == nil {
			return "none"
		}
		return string(base.Light.Kind)
	case "camera":
		if base.Camera == nil {
			return "none"
		}
		return string(base.Camera.EffectiveProjection())
	case "script":
		if base.Script == nil {
			return "none"
		}
		return base.Script.Path
	}
	if propKey, ok := strings.CutPrefix(fieldKey, "property:"); ok {
		if base.Properties != nil {
			if v, exists := base.Properties[propKey]; exists {
				return formatFieldValue(v)
			}
		}
		return "unset"
	}
	if compSpec, ok := strings.CutPrefix(fieldKey, "component:"); ok {
		cn, fk, hasField := strings.Cut(compSpec, ".")
		if !hasField {
			if base.Components != nil {
				if _, exists := base.Components[cn]; exists {
					return cn
				}
			}
			return "unset"
		}
		if base.Components != nil {
			if cm, ok := base.Components[cn].(map[string]any); ok {
				if v, exists := cm[fk]; exists {
					return formatFieldValue(v)
				}
			}
		}
		if ct, ok := e.lookupComponentType(cn); ok {
			for _, f := range ct.Fields {
				if f.Name == fk {
					return formatFieldValue(f.Default)
				}
			}
		}
		return "unset"
	}
	return ""
}

// RevertObjectOverrideField removes one overridden field from objectID's override entry as one undoable step,
// pruning empty maps so the saved YAML stays clean.
func (e *Editor) RevertObjectOverrideField(objectID, fieldKey string) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: nil scene document")
	}
	if e.playing {
		return ErrPlaying
	}
	info := e.ObjectOverrideInfo(objectID)
	if info.Origin == ObjectLocal {
		return fmt.Errorf("editor: object %q is not an instanced or inherited object", objectID)
	}
	return e.editObjectOverride(objectID, "Revert "+fieldKey+" on "+objectID, 2, func(ov *sceneformat.ObjectOverride, _, base *sceneformat.ObjectDoc) error {
		return revertObjectOverrideField(ov, base, fieldKey)
	})
}

// revertObjectOverrideField clears the part of ov that fieldKey, a key objectOverrideFieldKeys returns, names; reverting a component field restores base's value inside an override that replaces the whole component.
func revertObjectOverrideField(ov *sceneformat.ObjectOverride, base *sceneformat.ObjectDoc, fieldKey string) error {
	switch fieldKey {
	case "name":
		ov.Name = nil
	case "prefab":
		ov.Prefab = nil
	case "groups":
		ov.Groups = nil
	case "x":
		ov.X = nil
	case "y":
		ov.Y = nil
	case "z":
		ov.Z = nil
	case "posZ":
		ov.PosZ = nil
	case "originX":
		ov.OriginX = nil
	case "originY":
		ov.OriginY = nil
	case "rotation":
		ov.Rotation = nil
	case "rotX":
		ov.RotX = nil
	case "rotY":
		ov.RotY = nil
	case "rotZ":
		ov.RotZ = nil
	case "scaleX":
		ov.ScaleX = nil
	case "scaleY":
		ov.ScaleY = nil
	case "scaleZ":
		ov.ScaleZ = nil
	case "skewX":
		ov.SkewX = nil
	case "skewY":
		ov.SkewY = nil
	case "topLevel":
		ov.TopLevel = nil
	case "depth":
		ov.Depth = nil
	case "mesh":
		ov.Mesh = nil
	case "subdivide":
		ov.Subdivide = nil
	case "model":
		ov.Model = nil
		ov.ModelNode = nil
		ov.ModelMesh = nil
	case "modelNode":
		ov.ModelNode = nil
	case "modelMesh":
		ov.ModelMesh = nil
	case "array":
		ov.Array = nil
	case "morphWeights":
		ov.MorphWeights = nil
	case "nodeMasks":
		ov.NodeMasks = nil
	case "modelLights":
		ov.ModelLights = nil
	case "modelLightIntensity":
		ov.ModelLightIntensity = nil
	case "gridMap":
		ov.GridMap = nil
	case "gridMapColliders":
		ov.GridMapColliders = nil
	case "terrain":
		ov.Terrain = nil
	case "occluder":
		ov.Occluder = nil
	case "castShadow":
		ov.CastShadow = nil
	case "rayVisibility":
		ov.RayVisibility = nil
	case "holdout":
		ov.Holdout = nil
	case "shadowCatcher":
		ov.ShadowCatcher = nil
	case "receiveShadow":
		ov.ReceiveShadow = nil
	case "layers":
		ov.Layers = nil
	case "visibilityRange":
		ov.VisibilityRange = nil
	case "skipOcclusion":
		ov.SkipOcclusion = nil
	case "deform":
		ov.Deform = nil
	case "extraCullMargin":
		ov.ExtraCullMargin = nil
	case "flipX":
		ov.FlipX = nil
	case "flipY":
		ov.FlipY = nil
	case "alpha":
		ov.Alpha = nil
	case "modulate":
		ov.Modulate = nil
	case "selfModulate":
		ov.SelfModulate = nil
	case "visible":
		ov.Visible = nil
	case "visibilityLayers":
		ov.VisibilityLayers = nil
	case "tint":
		ov.Tint = nil
	case "lightMask":
		ov.LightMask = nil
	case "clipChildren":
		ov.ClipChildren = nil
	case "canvasGroup":
		ov.CanvasGroup = nil
	case "backBufferCopy":
		ov.BackBufferCopy = nil
	case "graphics2d":
		ov.Graphics2D = nil
	case "zAsRelative":
		ov.ZAsRelative = nil
	case "ySort":
		ov.YSort = nil
	case "ySortOrigin":
		ov.YSortOrigin = nil
	case "sprite":
		ov.Sprite = nil
	case "material":
		ov.Material = nil
	case "localMaterial":
		ov.LocalMaterial = nil
	case "materialOverlay":
		ov.MaterialOverlay = nil
	case "shaderParams":
		ov.ShaderParams = nil
	case "particles":
		ov.Particles = nil
	case "light":
		ov.Light = nil
	case "camera":
		ov.Camera = nil
	case "reflectionProbe":
		ov.ReflectionProbe = nil
	case "planarReflectionProbe":
		ov.PlanarReflectionProbe = nil
	case "lightProbeGrid":
		ov.LightProbeGrid = nil
	case "fogVolume":
		ov.FogVolume = nil
	case "smokeDomain":
		ov.SmokeDomain = nil
	case "liquidDomain":
		ov.LiquidDomain = nil
	case "softBody3d":
		ov.SoftBody3D = nil
	case "csg":
		ov.CSG = nil
	case "skin":
		ov.Skin = nil
	case "sound":
		ov.Sound = nil
	case "soundZone":
		ov.SoundZone = nil
	case "soundPortal":
		ov.SoundPortal = nil
	case "acousticMaterial":
		ov.AcousticMaterial = nil
	case "lightmap":
		ov.Lightmap = nil
	case "decal":
		ov.Decal = nil
	case "fur":
		ov.Fur = nil
	case "particles3d":
		ov.Particles3D = nil
	case "label3d":
		ov.Label3D = nil
	case "sprite3d":
		ov.Sprite3D = nil
	case "path3d":
		ov.Path3D = nil
	case "script":
		ov.Script = nil
	case "alwaysLoaded":
		ov.AlwaysLoaded = nil
	case "grid":
		ov.Grid = nil
	case "limits":
		ov.Limits = nil
	case "dataLayers":
		ov.DataLayers = nil
	default:
		if paramKey, ok := strings.CutPrefix(fieldKey, "parameter:"); ok {
			delete(ov.Parameters, paramKey)
			if len(ov.Parameters) == 0 {
				ov.Parameters = nil
			}
			return nil
		}
		if propKey, ok := strings.CutPrefix(fieldKey, "property:"); ok {
			if ov.Properties != nil {
				delete(ov.Properties, propKey)
			}
			return nil
		}
		if compSpec, ok := strings.CutPrefix(fieldKey, "component:"); ok {
			if ov.Components == nil {
				return nil
			}
			cn, fk, hasField := strings.Cut(compSpec, ".")
			if !hasField {
				delete(ov.Components, cn)
				return nil
			}
			ovMap, ok := ov.Components[cn].(map[string]any)
			if !ok {
				delete(ov.Components, cn)
				return nil
			}
			var baseMap map[string]any
			baseHasComp := false
			if base != nil && base.Components != nil {
				if raw, ok := base.Components[cn]; ok {
					baseHasComp = true
					baseMap, _ = raw.(map[string]any)
				}
			}
			if baseHasComp {
				if bv, exists := baseMap[fk]; exists {
					ovMap[fk] = cloneAny(bv)
				} else {
					delete(ovMap, fk)
				}
				if reflect.DeepEqual(ovMap, baseMap) {
					delete(ov.Components, cn)
				}
			} else {
				delete(ovMap, fk)
				if len(ovMap) == 0 {
					delete(ov.Components, cn)
				}
			}
			return nil
		}
		return fmt.Errorf("editor: unknown override field %q", fieldKey)
	}
	return nil
}

// RevertObjectOverrides removes all overrides for objectID as one undoable step.
// When objectID is a local scene instance root, it removes all entries in its Overrides map.
// When objectID is an instanced child or inherited object, it removes that object's override entry
// (and clears the owning Overrides map when it becomes empty).
func (e *Editor) RevertObjectOverrides(objectID string) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: nil scene document")
	}
	if e.playing {
		return ErrPlaying
	}
	if objectID == "" {
		objectID = e.SelectedID
	}
	info := e.ObjectOverrideInfo(objectID)
	if info.Origin == ObjectLocal {
		obj, _, _ := e.FindObject(objectID)
		if obj == nil {
			return fmt.Errorf("editor: object %q not found", objectID)
		}
		if obj.Scene == "" {
			return fmt.Errorf("editor: object %q does not instance a scene", objectID)
		}
		if len(obj.Overrides) == 0 {
			return nil
		}
		candidate := e.Doc.Clone()
		loc := locateObject(candidate, objectID)
		loc.obj.Overrides = nil
		if _, err := e.checkCandidateScene(candidate); err != nil {
			return err
		}
		e.History.Execute(&revertInstanceOverridesCmd{
			ed:           e,
			instanceID:   objectID,
			oldOverrides: cloneResolvedObjectOverridesMap(obj.Overrides),
		})
		return nil
	}
	return e.editObjectOverride(objectID, "Revert all overrides on "+objectID, 2, func(ov *sceneformat.ObjectOverride, _, _ *sceneformat.ObjectDoc) error {
		*ov = sceneformat.ObjectOverride{}
		return nil
	})
}

type revertInstanceOverridesCmd struct {
	ed           *Editor
	instanceID   string
	oldOverrides map[string]sceneformat.ObjectOverride
}

func (c *revertInstanceOverridesCmd) Label() string {
	return "Revert all overrides on " + c.instanceID
}

func (c *revertInstanceOverridesCmd) Do() {
	if obj, _, _ := c.ed.FindObject(c.instanceID); obj != nil {
		obj.Overrides = nil
		c.ed.Status = "Reverted overrides on " + c.instanceID
	}
}

func (c *revertInstanceOverridesCmd) Undo() {
	if obj, _, _ := c.ed.FindObject(c.instanceID); obj != nil {
		obj.Overrides = cloneResolvedObjectOverridesMap(c.oldOverrides)
	}
}

// --- Layer Override APIs ---

func (e *Editor) editLayerOverride(layerName, label string, minVersion int, mutate func(lo *sceneformat.LayerOverride, effective, base *sceneformat.LayerDoc) error) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: nil scene document")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.Doc.Inherits == "" || !e.inheritedLayers()[layerName] {
		return fmt.Errorf("editor: layer %q is not inherited", layerName)
	}
	if e.BuildErr != nil {
		return fmt.Errorf("editor: cannot override layer %q while scene fails to resolve: %w", layerName, e.BuildErr)
	}
	base, err := e.baseLayerFor(layerName)
	if err != nil {
		return err
	}
	var eff *sceneformat.LayerDoc
	for _, l := range e.effectiveLayers() {
		if l.Name == layerName {
			c := l
			eff = &c
			break
		}
	}
	if eff == nil {
		eff = base
	}
	wasNilMap := e.Doc.LayerOverrides == nil
	oldLo, hadOld := e.Doc.LayerOverrides[layerName]
	oldLo = cloneLayerOverride(oldLo)
	nextLo := cloneLayerOverride(oldLo)
	if err := mutate(&nextLo, eff, base); err != nil {
		return err
	}
	hasNext := !isEmptyLayerOverride(nextLo)
	if hadOld == hasNext && reflect.DeepEqual(oldLo, nextLo) {
		return nil
	}
	reqVersion := max(2, minVersion)
	if nextLo.ParallaxX != nil || nextLo.ParallaxY != nil || nextLo.RepeatX != nil || nextLo.RepeatY != nil || nextLo.RepeatWidth != nil || nextLo.RepeatHeight != nil {
		reqVersion = max(reqVersion, 3)
	}
	candidate := e.Doc.Clone()
	if candidate.Version < reqVersion && hasNext {
		candidate.Version = max(reqVersion, sceneformat.CurrentVersion)
	}
	setLayerOverrideOnDoc(candidate, layerName, nextLo, hasNext, wasNilMap)
	if _, err := e.checkCandidateScene(candidate); err != nil {
		return err
	}
	e.History.Execute(&layerOverrideCmd{
		ed:          e,
		layerName:   layerName,
		label:       label,
		oldLo:       oldLo,
		hadOld:      hadOld,
		wasNilMap:   wasNilMap,
		newLo:       nextLo,
		hasNew:      hasNext,
		prevVersion: e.Doc.Version,
		nextVersion: candidate.Version,
	})
	return nil
}

func setLayerOverrideOnDoc(doc *sceneformat.SceneDoc, layerName string, lo sceneformat.LayerOverride, existed, wasNilMap bool) {
	if !existed || isEmptyLayerOverride(lo) {
		if doc.LayerOverrides != nil {
			delete(doc.LayerOverrides, layerName)
			if len(doc.LayerOverrides) == 0 {
				doc.LayerOverrides = nil
			}
		}
		if len(doc.LayerOverrides) == 0 && wasNilMap {
			doc.LayerOverrides = nil
		}
		return
	}
	if doc.LayerOverrides == nil {
		doc.LayerOverrides = make(map[string]sceneformat.LayerOverride)
	}
	doc.LayerOverrides[layerName] = cloneLayerOverride(lo)
}

type layerOverrideCmd struct {
	ed          *Editor
	layerName   string
	label       string
	oldLo       sceneformat.LayerOverride
	hadOld      bool
	wasNilMap   bool
	newLo       sceneformat.LayerOverride
	hasNew      bool
	prevVersion int
	nextVersion int
}

func (c *layerOverrideCmd) Label() string { return c.label }

func (c *layerOverrideCmd) Do() {
	if c.ed.Doc == nil {
		return
	}
	if c.hasNew && c.ed.Doc.Version < c.nextVersion {
		c.ed.Doc.Version = c.nextVersion
	}
	setLayerOverrideOnDoc(c.ed.Doc, c.layerName, c.newLo, c.hasNew, c.wasNilMap)
	c.ed.Status = c.label
}

func (c *layerOverrideCmd) Undo() {
	if c.ed.Doc == nil {
		return
	}
	setLayerOverrideOnDoc(c.ed.Doc, c.layerName, c.oldLo, c.hadOld, c.wasNilMap)
	c.ed.Doc.Version = c.prevVersion
}

// LayerOverrideFields returns the sorted list of overridden fields in SceneDoc.LayerOverrides[layerName].
func (e *Editor) LayerOverrideFields(layerName string) []string {
	if e == nil || e.Doc == nil || layerName == "" {
		return nil
	}
	lo, ok := e.Doc.LayerOverrides[layerName]
	if !ok {
		return nil
	}
	return layerOverrideFieldKeys(lo)
}

// layerOverrideFieldKeys returns the sorted YAML names of the fields lo sets.
func layerOverrideFieldKeys(lo sceneformat.LayerOverride) []string {
	var fields []string
	if lo.Space != "" {
		fields = append(fields, "space")
	}
	if lo.Order != nil {
		fields = append(fields, "order")
	}
	if lo.Visible != nil {
		fields = append(fields, "visible")
	}
	if lo.Tint != nil {
		fields = append(fields, "tint")
	}
	if lo.Opacity != nil {
		fields = append(fields, "opacity")
	}
	if lo.ParallaxX != nil {
		fields = append(fields, "parallaxX")
	}
	if lo.ParallaxY != nil {
		fields = append(fields, "parallaxY")
	}
	if lo.AutoscrollX != nil {
		fields = append(fields, "autoscrollX")
	}
	if lo.AutoscrollY != nil {
		fields = append(fields, "autoscrollY")
	}
	if lo.Scale != nil {
		fields = append(fields, "scale")
	}
	if lo.Rotation != nil {
		fields = append(fields, "rotation")
	}
	if lo.VisibilityLayers != nil {
		fields = append(fields, "visibilityLayers")
	}
	if lo.LightMask != nil {
		fields = append(fields, "lightMask")
	}
	if lo.RepeatX != nil {
		fields = append(fields, "repeatX")
	}
	if lo.RepeatY != nil {
		fields = append(fields, "repeatY")
	}
	if lo.RepeatWidth != nil {
		fields = append(fields, "repeatWidth")
	}
	if lo.RepeatHeight != nil {
		fields = append(fields, "repeatHeight")
	}
	if lo.IgnoreCameraZoom != nil {
		fields = append(fields, "ignoreCameraZoom")
	}
	if lo.IgnoreCameraRotation != nil {
		fields = append(fields, "ignoreCameraRotation")
	}
	if lo.LimitBeginX != nil {
		fields = append(fields, "limitBeginX")
	}
	if lo.LimitBeginY != nil {
		fields = append(fields, "limitBeginY")
	}
	if lo.LimitEndX != nil {
		fields = append(fields, "limitEndX")
	}
	if lo.LimitEndY != nil {
		fields = append(fields, "limitEndY")
	}
	if lo.FollowViewport != nil {
		fields = append(fields, "followViewport")
	}
	if lo.FollowViewportScale != nil {
		fields = append(fields, "followViewportScale")
	}
	if lo.Isolate != nil {
		fields = append(fields, "isolate")
	}
	if lo.CacheAsTexture != nil {
		fields = append(fields, "cacheAsTexture")
	}
	if lo.YSort != nil {
		fields = append(fields, "ySort")
	}
	if lo.YSortOrigin != nil {
		fields = append(fields, "ySortOrigin")
	}
	if lo.Tilemap != nil {
		fields = append(fields, "tilemap")
	}
	slices.Sort(fields)
	return fields
}

// HasLayerOverride reports whether fieldKey is overridden on inherited layerName.
func (e *Editor) HasLayerOverride(layerName, fieldKey string) bool {
	return slices.Contains(e.LayerOverrideFields(layerName), fieldKey)
}

// LayerBaseValue returns a short human-readable summary of the un-overridden base value of fieldKey on layerName.
func (e *Editor) LayerBaseValue(layerName, fieldKey string) string {
	base, err := e.baseLayerFor(layerName)
	if err != nil || base == nil {
		return ""
	}
	fmtF32 := func(v float32) string { return strconv.FormatFloat(float64(v), 'g', -1, 32) }
	switch fieldKey {
	case "space":
		return string(base.EffectiveSpace())
	case "order":
		return strconv.Itoa(base.Order)
	case "visible":
		return strconv.FormatBool(base.IsVisible())
	case "tint":
		return base.Tint
	case "opacity":
		return fmtF32(base.EffectiveOpacity())
	case "parallaxX":
		return fmtF32(base.EffectiveParallaxX())
	case "parallaxY":
		return fmtF32(base.EffectiveParallaxY())
	case "autoscrollX":
		return fmtF32(base.AutoscrollX)
	case "autoscrollY":
		return fmtF32(base.AutoscrollY)
	case "scale":
		return fmtF32(base.EffectiveScale())
	case "rotation":
		return fmtF32(base.Rotation)
	case "visibilityLayers":
		return strings.Join(base.VisibilityLayers, ", ")
	case "lightMask":
		return strconv.FormatUint(uint64(base.EffectiveLightMask()), 10)
	case "repeatX":
		return strconv.FormatBool(base.RepeatX)
	case "repeatY":
		return strconv.FormatBool(base.RepeatY)
	case "repeatWidth":
		return fmtF32(base.RepeatWidth)
	case "repeatHeight":
		return fmtF32(base.RepeatHeight)
	case "tilemap":
		return e.describeTilemap(base.Tilemap)
	default:
		return ""
	}
}

// RevertLayerOverrideField removes one overridden field from SceneDoc.LayerOverrides[layerName] as one undoable step.
func (e *Editor) RevertLayerOverrideField(layerName, fieldKey string) error {
	return e.editLayerOverride(layerName, "Revert "+fieldKey+" on layer "+layerName, 2, func(lo *sceneformat.LayerOverride, _, _ *sceneformat.LayerDoc) error {
		return revertLayerOverrideField(lo, fieldKey)
	})
}

// revertLayerOverrideField clears the field of lo that fieldKey, a key layerOverrideFieldKeys returns, names.
func revertLayerOverrideField(lo *sceneformat.LayerOverride, fieldKey string) error {
	switch fieldKey {
	case "space":
		lo.Space = ""
	case "order":
		lo.Order = nil
	case "visible":
		lo.Visible = nil
	case "tint":
		lo.Tint = nil
	case "opacity":
		lo.Opacity = nil
	case "parallaxX":
		lo.ParallaxX = nil
	case "parallaxY":
		lo.ParallaxY = nil
	case "autoscrollX":
		lo.AutoscrollX = nil
	case "autoscrollY":
		lo.AutoscrollY = nil
	case "scale":
		lo.Scale = nil
	case "rotation":
		lo.Rotation = nil
	case "visibilityLayers":
		lo.VisibilityLayers = nil
	case "lightMask":
		lo.LightMask = nil
	case "repeatX":
		lo.RepeatX = nil
	case "repeatY":
		lo.RepeatY = nil
	case "repeatWidth":
		lo.RepeatWidth = nil
	case "repeatHeight":
		lo.RepeatHeight = nil
	case "ignoreCameraZoom":
		lo.IgnoreCameraZoom = nil
	case "ignoreCameraRotation":
		lo.IgnoreCameraRotation = nil
	case "limitBeginX":
		lo.LimitBeginX = nil
	case "limitBeginY":
		lo.LimitBeginY = nil
	case "limitEndX":
		lo.LimitEndX = nil
	case "limitEndY":
		lo.LimitEndY = nil
	case "followViewport":
		lo.FollowViewport = nil
	case "followViewportScale":
		lo.FollowViewportScale = nil
	case "isolate":
		lo.Isolate = nil
	case "cacheAsTexture":
		lo.CacheAsTexture = nil
	case "ySort":
		lo.YSort = nil
	case "ySortOrigin":
		lo.YSortOrigin = nil
	case "tilemap":
		lo.Tilemap = nil
	default:
		return fmt.Errorf("editor: unknown layer override field %q", fieldKey)
	}
	return nil
}

// RevertLayerOverrides removes all overrides for layerName from SceneDoc.LayerOverrides as one undoable step.
func (e *Editor) RevertLayerOverrides(layerName string) error {
	return e.editLayerOverride(layerName, "Revert all overrides on layer "+layerName, 2, func(lo *sceneformat.LayerOverride, _, _ *sceneformat.LayerDoc) error {
		*lo = sceneformat.LayerOverride{}
		return nil
	})
}

// --- Make Local ---

// MakeInstanceLocal replaces a scene instance object (objectID, its owning instance if objectID is an instanced child,
// or SelectedID when empty) with a local copy of its resolved objects and connections in one undoable step.
func (e *Editor) MakeInstanceLocal(objectID string) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: nil scene document")
	}
	if e.playing {
		return ErrPlaying
	}
	if objectID == "" {
		objectID = e.SelectedID
	}
	if objectID == "" {
		return errors.New("editor: no object selected")
	}
	targetID := objectID
	if info := e.ObjectOverrideInfo(objectID); info.Origin == ObjectInstanced {
		targetID = info.InstanceID
	}
	loc := locateObject(e.Doc, targetID)
	if loc.obj == nil {
		return fmt.Errorf("editor: object %q not found", targetID)
	}
	if loc.obj.Scene == "" {
		return fmt.Errorf("editor: object %q does not instance a scene", targetID)
	}
	scenes, ok := e.Resolver.(sceneformat.SceneResolver)
	if !ok {
		return errNoSceneResolver
	}

	// Expand only this object's Scene (keeping its local Children unflattened).
	probeObj := loc.obj.Clone()
	ownChildren := probeObj.Children
	probeObj.Children = nil
	probe := &sceneformat.SceneDoc{
		Version: max(e.Doc.Version, sceneformat.CurrentVersion),
		Layers:  []sceneformat.LayerDoc{{Name: "probe", Objects: []sceneformat.ObjectDoc{probeObj}}},
	}
	expanded, err := sceneformat.Resolve(probe, scenes)
	if err != nil {
		return err
	}
	localObj := expanded.Layers[0].Objects[0].Clone()
	localObj.Children = append(localObj.Children, ownChildren...)
	var addedConns []sceneformat.ConnectionDoc
	if len(expanded.Connections) > 0 {
		addedConns = make([]sceneformat.ConnectionDoc, len(expanded.Connections))
		for i, conn := range expanded.Connections {
			addedConns[i] = cloneConnectionDoc(conn)
		}
	}

	candidate := e.Doc.Clone()
	candLoc := locateObject(candidate, targetID)
	if candLoc.obj == nil {
		return fmt.Errorf("editor: object %q not found", targetID)
	}
	*candLoc.obj = localObj.Clone()
	for _, conn := range addedConns {
		candidate.Connections = append(candidate.Connections, cloneConnectionDoc(conn))
	}
	if candidate.Version < sceneformat.CurrentVersion && (drawsModel(&localObj) || hasOccluder(&localObj) || hasFur(&localObj) || hasParticles(&localObj) || usesScene3DFeatures(&localObj)) {
		candidate.Version = sceneformat.CurrentVersion
	}
	if _, err := e.checkCandidateScene(candidate); err != nil {
		return err
	}

	e.CancelDrag2D()
	e.CancelGuideDrag2D()
	e.cancelActive3DInteractions()
	e.History.Execute(&makeInstanceLocalCmd{
		ed:              e,
		targetID:        targetID,
		before:          loc.obj.Clone(),
		after:           localObj,
		addedConns:      addedConns,
		wasNilConns:     e.Doc.Connections == nil,
		prevVersion:     e.Doc.Version,
		nextVersion:     candidate.Version,
		prevSelected:    e.SelectedID,
		prevSelectedIDs: slices.Clone(e.SelectedIDs()),
	})
	return nil
}

type makeInstanceLocalCmd struct {
	ed              *Editor
	targetID        string
	before          sceneformat.ObjectDoc
	after           sceneformat.ObjectDoc
	addedConns      []sceneformat.ConnectionDoc
	wasNilConns     bool
	prevVersion     int
	nextVersion     int
	prevSelected    string
	prevSelectedIDs []string
}

func (c *makeInstanceLocalCmd) Label() string { return "Make " + c.targetID + " local" }

func (c *makeInstanceLocalCmd) Do() {
	loc := locateObject(c.ed.Doc, c.targetID)
	if loc.obj == nil {
		return
	}
	*loc.obj = c.after.Clone()
	for _, conn := range c.addedConns {
		c.ed.Doc.Connections = append(c.ed.Doc.Connections, cloneConnectionDoc(conn))
	}
	if c.ed.Doc.Version < c.nextVersion {
		c.ed.Doc.Version = c.nextVersion
	}
	c.ed.Status = "Made " + c.targetID + " local"
}

func (c *makeInstanceLocalCmd) Undo() {
	loc := locateObject(c.ed.Doc, c.targetID)
	if loc.obj == nil {
		return
	}
	*loc.obj = c.before.Clone()
	if n := len(c.addedConns); n > 0 && len(c.ed.Doc.Connections) >= n {
		c.ed.Doc.Connections = c.ed.Doc.Connections[:len(c.ed.Doc.Connections)-n]
		if len(c.ed.Doc.Connections) == 0 && c.wasNilConns {
			c.ed.Doc.Connections = nil
		}
	}
	c.ed.Doc.Version = c.prevVersion
	c.ed.SelectedID = c.prevSelected
	c.ed.selectedIDs = slices.Clone(c.prevSelectedIDs)
}

// --- Apply Overrides to Source ---

// ApplyOverridesToSource writes the overrides of a scene instance (objectID, its owning instance if objectID is an
// instanced child, or SelectedID when empty) into its source scene file on disk and clears those overrides on the
// instance as one undoable step. Undo restores both the source file on disk and the instance's overrides.
func (e *Editor) ApplyOverridesToSource(objectID string) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: nil scene document")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.Project == nil || e.ProjectPath == "" {
		return ErrNoProject
	}
	if objectID == "" {
		objectID = e.SelectedID
	}
	if objectID == "" {
		return errors.New("editor: no object selected")
	}
	targetID := objectID
	if info := e.ObjectOverrideInfo(objectID); info.Origin == ObjectInstanced {
		targetID = info.InstanceID
	}
	inst, _, _ := e.FindObject(targetID)
	if inst == nil {
		return fmt.Errorf("editor: object %q not found", targetID)
	}
	if inst.Scene == "" {
		return fmt.Errorf("editor: object %q does not instance a scene", targetID)
	}
	if len(inst.Overrides) == 0 {
		return fmt.Errorf("editor: instance %q has no overrides to apply", targetID)
	}

	sourceRel, err := normalizeProjectAssetPath(inst.Scene)
	if err != nil {
		return fmt.Errorf("editor: invalid source scene %q: %w", inst.Scene, err)
	}
	if e.ScenePath != "" && sourceRel == e.ScenePath {
		return fmt.Errorf("editor: cannot apply overrides onto the active scene %q", sourceRel)
	}
	rootDir := filepath.Dir(e.ProjectPath)
	sourceDisk := filepath.Join(rootDir, filepath.FromSlash(sourceRel))
	if err := verifyFileWithinRoot(rootDir, sourceDisk, sourceRel); err != nil {
		return err
	}
	if idx := e.findTabByPath(sourceRel, sourceDisk); idx >= 0 && e.TabDirty(idx) {
		return fmt.Errorf("editor: save or discard unsaved edits in %q before applying overrides", sourceRel)
	}

	beforeBytes, err := os.ReadFile(sourceDisk)
	if err != nil {
		return fmt.Errorf("editor: read source scene %q: %w", sourceRel, err)
	}
	sourceDoc, err := sceneformat.ParseWith(beforeBytes, sceneformat.ParseOptions{
		File:          sourceDisk,
		Components:    e.components,
		PhysicsLayers: e.PhysicsLayers(),
	})
	if err != nil {
		return fmt.Errorf("editor: parse source scene %q: %w", sourceRel, err)
	}
	afterDoc := sourceDoc.Clone()
	for _, key := range slices.Sorted(maps.Keys(inst.Overrides)) {
		ov := inst.Overrides[key]
		if err := applyOverrideIntoSourceDoc(afterDoc, key, ov); err != nil {
			return fmt.Errorf("editor: apply override %q to %q: %w", key, sourceRel, err)
		}
	}
	if err := sceneformat.Validate(afterDoc); err != nil {
		return fmt.Errorf("editor: updated source scene %q invalid: %w", sourceRel, err)
	}
	if e.components != nil {
		if err := sceneformat.ValidateComponents(afterDoc, e.components); err != nil {
			return fmt.Errorf("editor: updated source scene %q components invalid: %w", sourceRel, err)
		}
	}
	layers := e.PhysicsLayers()
	if layers != nil {
		if err := sceneformat.ValidatePhysicsLayers(afterDoc, layers); err != nil {
			return fmt.Errorf("editor: updated source scene %q physics layers invalid: %w", sourceRel, err)
		}
	}
	afterBytes, err := sceneformat.Encode(afterDoc)
	if err != nil {
		return fmt.Errorf("editor: encode source scene %q: %w", sourceRel, err)
	}

	// Verify that clearing overrides on the instance resolves cleanly against the updated source scene.
	scenes, ok := e.Resolver.(sceneformat.SceneResolver)
	if !ok {
		return errNoSceneResolver
	}
	candidate := e.Doc.Clone()
	candLoc := locateObject(candidate, targetID)
	candLoc.obj.Overrides = nil
	resWithUpdated := editedScene{SceneResolver: scenes, path: sourceRel, doc: afterDoc}
	var resolved *sceneformat.SceneDoc
	if e.ScenePath != "" {
		probe := &sceneformat.SceneDoc{Version: max(candidate.Version, sceneformat.CurrentVersion), Inherits: e.ScenePath}
		resolved, err = sceneformat.ResolveWith(probe, editedScene{SceneResolver: resWithUpdated, path: e.ScenePath, doc: candidate}, sceneformat.ResolveOptions{Components: e.components})
	} else {
		resolved, err = sceneformat.ResolveWith(candidate, resWithUpdated, sceneformat.ResolveOptions{Components: e.components})
	}
	if err != nil {
		return err
	}
	if err := sceneformat.Validate(resolved); err != nil {
		return err
	}
	if e.components != nil {
		if err := sceneformat.ValidateComponents(resolved, e.components); err != nil {
			return err
		}
	}
	if layers != nil {
		if err := sceneformat.ValidatePhysicsLayers(resolved, layers); err != nil {
			return err
		}
	}
	if e.components != nil && len(resolved.Connections) > 0 {
		if err := sceneformat.ValidateConnections(resolved, e.components); err != nil {
			return err
		}
	}

	instCount, sceneCount := e.CountSceneInstances(sourceRel)
	cmd := &applyOverridesToSourceCmd{
		ed:           e,
		instanceID:   targetID,
		rootDir:      rootDir,
		sourceRel:    sourceRel,
		sourceDisk:   sourceDisk,
		beforeBytes:  beforeBytes,
		afterBytes:   afterBytes,
		oldOverrides: cloneResolvedObjectOverridesMap(inst.Overrides),
		instCount:    instCount,
		sceneCount:   sceneCount,
	}
	return e.History.execute(cmd)
}

type applyOverridesToSourceCmd struct {
	ed           *Editor
	instanceID   string
	rootDir      string
	sourceRel    string
	sourceDisk   string
	beforeBytes  []byte
	afterBytes   []byte
	oldOverrides map[string]sceneformat.ObjectOverride
	instCount    int
	sceneCount   int
}

func (c *applyOverridesToSourceCmd) Label() string {
	return "Apply overrides from " + c.instanceID + " to " + c.sourceRel
}

func (c *applyOverridesToSourceCmd) Do() {
	if err := c.do(); err != nil {
		c.ed.report(err)
	}
}

func (c *applyOverridesToSourceCmd) Undo() {
	if err := c.undo(); err != nil {
		c.ed.report(err)
	}
}

func (c *applyOverridesToSourceCmd) do() error {
	if c.ed.ScenePath != "" && c.sourceRel == c.ed.ScenePath {
		return fmt.Errorf("editor: cannot apply overrides onto the active scene %q", c.sourceRel)
	}
	if err := verifyFileWithinRoot(c.rootDir, c.sourceDisk, c.sourceRel); err != nil {
		return err
	}
	if idx := c.ed.findTabByPath(c.sourceRel, c.sourceDisk); idx >= 0 && c.ed.TabDirty(idx) {
		return fmt.Errorf("editor: save or discard unsaved edits in %q before applying overrides", c.sourceRel)
	}
	if err := writeFileAtomic(c.sourceDisk, c.afterBytes); err != nil {
		return err
	}
	if obj, _, _ := c.ed.FindObject(c.instanceID); obj != nil {
		obj.Overrides = nil
	}
	c.syncSourceTabs(c.afterBytes)
	c.ed.Status = fmt.Sprintf("Applied overrides to %s (affects %d instances in %d scenes)", c.sourceRel, c.instCount, c.sceneCount)
	return nil
}

func (c *applyOverridesToSourceCmd) undo() error {
	if c.ed.ScenePath != "" && c.sourceRel == c.ed.ScenePath {
		return fmt.Errorf("editor: cannot revert applied overrides on the active scene %q", c.sourceRel)
	}
	if err := verifyFileWithinRoot(c.rootDir, c.sourceDisk, c.sourceRel); err != nil {
		return err
	}
	if idx := c.ed.findTabByPath(c.sourceRel, c.sourceDisk); idx >= 0 && c.ed.TabDirty(idx) {
		return fmt.Errorf("editor: save or discard unsaved edits in %q before reverting applied overrides", c.sourceRel)
	}
	if err := writeFileAtomic(c.sourceDisk, c.beforeBytes); err != nil {
		return err
	}
	if obj, _, _ := c.ed.FindObject(c.instanceID); obj != nil {
		obj.Overrides = cloneResolvedObjectOverridesMap(c.oldOverrides)
	}
	c.syncSourceTabs(c.beforeBytes)
	c.ed.Status = "Reverted applied overrides on " + c.sourceRel
	return nil
}

func (c *applyOverridesToSourceCmd) syncSourceTabs(data []byte) {
	e := c.ed
	if idx := e.findTabByPath(c.sourceRel, c.sourceDisk); idx >= 0 && idx != e.activeTab {
		if doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{
			File:          c.sourceDisk,
			Components:    e.components,
			PhysicsLayers: e.PhysicsLayers(),
		}); err == nil {
			t := e.tabs[idx]
			t.doc = doc
			t.history = e.newTabHistory()
			if encoded, err := sceneformat.Encode(doc); err == nil {
				t.sceneSaved = encoded
			} else {
				t.sceneSaved = append([]byte(nil), data...)
			}
			diskPath := t.filePath
			if diskPath == "" {
				diskPath = c.sourceDisk
			}
			t.sceneDisk = makeDiskSnapshot(diskPath, data)
			if e.disk.saveConflict != nil && e.disk.saveConflictTabID == t.id {
				e.disk.saveConflict = nil
				e.disk.saveConflictTabID = 0
			}
			if built, err := sceneformat.Build(doc, e.resolverForScene(t.scenePath)); err == nil {
				built.DrawAllTiles = true
				t.built = built
				t.buildErr = nil
			} else {
				t.buildErr = err
			}
		}
	}
	e.scenesRev++
	e.baseLayers = baseLayerCache{}
	e.baseScenes = baseSceneCache{}
	e.invalidateProjectIndex()
	e.snapshotProjectTree()
	e.rebuildDependentTabs(e.activeTabID())
}

// applyOverrideIntoSourceDoc merges ov for key into sourceDoc (direct object, nested instance override, or inherited override).
func applyOverrideIntoSourceDoc(sourceDoc *sceneformat.SceneDoc, key string, ov sceneformat.ObjectOverride) error {
	if loc := locateObject(sourceDoc, key); loc.obj != nil {
		applyObjectOverrideToDoc(loc.obj, ov)
		bumpVersionForOverride(sourceDoc, ov)
		return nil
	}
	// Check if key belongs to a nested scene instance inside sourceDoc.
	var bestInst *sceneformat.ObjectDoc
	var bestPrefix string
	for li := range sourceDoc.Layers {
		sceneformat.WalkObjects(sourceDoc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.Scene != "" && strings.HasPrefix(key, o.ID+"/") && len(o.ID) > len(bestPrefix) {
				bestInst = o
				bestPrefix = o.ID
			}
			return true
		})
	}
	if bestInst != nil {
		subKey := strings.TrimPrefix(key, bestPrefix+"/")
		if bestInst.Overrides == nil {
			bestInst.Overrides = make(map[string]sceneformat.ObjectOverride)
		}
		merged := mergeObjectOverride(bestInst.Overrides[subKey], ov)
		bestInst.Overrides[subKey] = merged
		bumpVersionForOverride(sourceDoc, ov)
		return nil
	}
	if sourceDoc.Inherits != "" {
		if sourceDoc.Overrides == nil {
			sourceDoc.Overrides = make(map[string]sceneformat.ObjectOverride)
		}
		sourceDoc.Overrides[key] = mergeObjectOverride(sourceDoc.Overrides[key], ov)
		bumpVersionForOverride(sourceDoc, ov)
		return nil
	}
	return fmt.Errorf("object %q not found", key)
}

func bumpVersionForOverride(doc *sceneformat.SceneDoc, ov sceneformat.ObjectOverride) {
	if doc.Version < 2 && (ov.Model != nil || ov.ModelNode != nil || ov.ModelMesh != nil || ov.GridMap != nil || ov.Occluder != nil || ov.Particles != nil) {
		doc.Version = 2
	}
	if doc.Version < sceneformat.CurrentVersion && overrideNeedsCurrentVersion(ov) {
		doc.Version = sceneformat.CurrentVersion
	}
}

// overrideNeedsCurrentVersion reports whether ov sets a field sceneformat accepts only from version 4 on, either in an override or on the object the override changes.
func overrideNeedsCurrentVersion(ov sceneformat.ObjectOverride) bool {
	if ov.CastShadow != nil || ov.RayVisibility != nil || ov.Holdout != nil || ov.ShadowCatcher != nil ||
		ov.ReceiveShadow != nil || ov.LightMask != nil || ov.Layers != nil || ov.VisibilityRange != nil ||
		ov.SkipOcclusion != nil || ov.ExtraCullMargin != nil || ov.Array != nil || ov.MorphWeights != nil ||
		ov.NodeMasks != nil || ov.Deform != nil || ov.Subdivide != nil || ov.ModelLights != nil ||
		ov.ModelLightIntensity != nil || ov.Skin != nil || ov.MaterialOverlay != nil || ov.ShaderParams != nil ||
		ov.GridMapColliders != nil {
		return true
	}
	var probe sceneformat.ObjectDoc
	applyObjectOverrideToDoc(&probe, ov)
	return usesScene3DFeatures(&probe)
}

// applyObjectOverrideToDoc sets every field of o that ov sets, as sceneformat does when it resolves an override: maps of components, properties and parameters and transform limits replace key by key, an empty groups, visibilityLayers, morphWeights or nodeMasks clears the field, subdivide levels 0 and an empty shaderParams remove them. o shares no memory with ov afterwards.
func applyObjectOverrideToDoc(o *sceneformat.ObjectDoc, ov sceneformat.ObjectOverride) {
	c := cloneResolvedObjectOverride(ov)
	setOverrideValue(&o.Name, c.Name)
	setOverrideValue(&o.Prefab, c.Prefab)
	if c.Groups != nil {
		if len(*c.Groups) == 0 {
			o.Groups = nil
		} else {
			o.Groups = *c.Groups
		}
	}
	setOverrideValue(&o.X, c.X)
	setOverrideValue(&o.Y, c.Y)
	setOverrideValue(&o.PosZ, c.PosZ)
	setOverrideValue(&o.OriginX, c.OriginX)
	setOverrideValue(&o.OriginY, c.OriginY)
	setOverrideValue(&o.Rotation, c.Rotation)
	setOverrideValue(&o.RotX, c.RotX)
	setOverrideValue(&o.RotY, c.RotY)
	setOverrideValue(&o.RotZ, c.RotZ)
	setOverridePointer(&o.ScaleX, c.ScaleX)
	setOverridePointer(&o.ScaleY, c.ScaleY)
	setOverridePointer(&o.ScaleZ, c.ScaleZ)
	setOverrideValue(&o.SkewX, c.SkewX)
	setOverrideValue(&o.SkewY, c.SkewY)
	setOverrideValue(&o.TopLevel, c.TopLevel)
	if len(c.Limits) > 0 {
		if o.Limits == nil {
			o.Limits = make(map[string]sceneformat.TransformLimit, len(c.Limits))
		}
		maps.Copy(o.Limits, c.Limits)
	}
	setOverrideValue(&o.Depth, c.Depth)
	setOverrideValue(&o.Mesh, c.Mesh)
	if c.Subdivide != nil {
		if c.Subdivide.Levels == 0 {
			o.Subdivide = nil
		} else {
			o.Subdivide = &sceneformat.SubdivideDoc{Levels: c.Subdivide.Levels}
		}
	}
	setOverrideValue(&o.Model, c.Model)
	setOverrideValue(&o.ModelNode, c.ModelNode)
	setOverrideValue(&o.ModelMesh, c.ModelMesh)
	setOverridePointer(&o.Array, c.Array)
	if c.MorphWeights != nil {
		if len(*c.MorphWeights) == 0 {
			o.MorphWeights = nil
		} else {
			o.MorphWeights = *c.MorphWeights
		}
	}
	if c.NodeMasks != nil {
		if len(*c.NodeMasks) == 0 {
			o.NodeMasks = nil
		} else {
			o.NodeMasks = *c.NodeMasks
		}
	}
	setOverrideValue(&o.ModelLights, c.ModelLights)
	setOverridePointer(&o.ModelLightIntensity, c.ModelLightIntensity)
	setOverrideValue(&o.GridMap, c.GridMap)
	setOverrideValue(&o.GridMapColliders, c.GridMapColliders)
	setOverrideValue(&o.Terrain, c.Terrain)
	setOverridePointer(&o.Occluder, c.Occluder)
	setOverrideValue(&o.CastShadow, c.CastShadow)
	setOverridePointer(&o.RayVisibility, c.RayVisibility)
	setOverrideValue(&o.Holdout, c.Holdout)
	setOverrideValue(&o.ShadowCatcher, c.ShadowCatcher)
	setOverridePointer(&o.ReceiveShadow, c.ReceiveShadow)
	setOverrideValue(&o.Layers, c.Layers)
	setOverridePointer(&o.VisibilityRange, c.VisibilityRange)
	setOverrideValue(&o.SkipOcclusion, c.SkipOcclusion)
	setOverrideValue(&o.Deform, c.Deform)
	setOverrideValue(&o.ExtraCullMargin, c.ExtraCullMargin)
	setOverrideValue(&o.FlipX, c.FlipX)
	setOverrideValue(&o.FlipY, c.FlipY)
	setOverridePointer(&o.Alpha, c.Alpha)
	setOverrideValue(&o.Modulate, c.Modulate)
	setOverrideValue(&o.SelfModulate, c.SelfModulate)
	setOverridePointer(&o.Visible, c.Visible)
	if c.VisibilityLayers != nil {
		if len(*c.VisibilityLayers) == 0 {
			o.VisibilityLayers = nil
		} else {
			o.VisibilityLayers = *c.VisibilityLayers
		}
	}
	setOverrideValue(&o.Tint, c.Tint)
	setOverridePointer(&o.LightMask, c.LightMask)
	setOverrideValue(&o.ClipChildren, c.ClipChildren)
	setOverridePointer(&o.CanvasGroup, c.CanvasGroup)
	setOverridePointer(&o.BackBufferCopy, c.BackBufferCopy)
	setOverridePointer(&o.Graphics2D, c.Graphics2D)
	setOverrideValue(&o.Z, c.Z)
	setOverrideValue(&o.ZAsRelative, c.ZAsRelative)
	setOverrideValue(&o.YSort, c.YSort)
	setOverrideValue(&o.YSortOrigin, c.YSortOrigin)
	setOverridePointer(&o.Sprite, c.Sprite)
	setOverrideValue(&o.Material, c.Material)
	setOverrideValue(&o.LocalMaterial, c.LocalMaterial)
	setOverrideValue(&o.MaterialOverlay, c.MaterialOverlay)
	if c.ShaderParams != nil {
		if c.ShaderParams.IsEmpty() {
			o.ShaderParams = nil
		} else {
			o.ShaderParams = c.ShaderParams
		}
	}
	setOverridePointer(&o.Particles, c.Particles)
	setOverridePointer(&o.Light, c.Light)
	setOverridePointer(&o.Camera, c.Camera)
	setOverridePointer(&o.ReflectionProbe, c.ReflectionProbe)
	setOverridePointer(&o.PlanarReflectionProbe, c.PlanarReflectionProbe)
	setOverridePointer(&o.LightProbeGrid, c.LightProbeGrid)
	setOverridePointer(&o.FogVolume, c.FogVolume)
	setOverridePointer(&o.SmokeDomain, c.SmokeDomain)
	setOverridePointer(&o.LiquidDomain, c.LiquidDomain)
	setOverridePointer(&o.SoftBody3D, c.SoftBody3D)
	setOverridePointer(&o.CSG, c.CSG)
	setOverridePointer(&o.Skin, c.Skin)
	setOverridePointer(&o.Sound, c.Sound)
	setOverridePointer(&o.SoundZone, c.SoundZone)
	setOverridePointer(&o.SoundPortal, c.SoundPortal)
	setOverridePointer(&o.AcousticMaterial, c.AcousticMaterial)
	setOverridePointer(&o.Lightmap, c.Lightmap)
	setOverridePointer(&o.Decal, c.Decal)
	setOverridePointer(&o.Fur, c.Fur)
	setOverridePointer(&o.Particles3D, c.Particles3D)
	setOverridePointer(&o.Label3D, c.Label3D)
	setOverridePointer(&o.Sprite3D, c.Sprite3D)
	setOverridePointer(&o.Path3D, c.Path3D)
	setOverridePointer(&o.Script, c.Script)
	o.Components = mergeOverrideAnyMap(o.Components, c.Components)
	o.Properties = mergeOverrideAnyMap(o.Properties, c.Properties)
	o.Parameters = mergeOverrideAnyMap(o.Parameters, c.Parameters)
	setOverrideValue(&o.AlwaysLoaded, c.AlwaysLoaded)
	setOverrideValue(&o.Grid, c.Grid)
	if c.DataLayers != nil {
		o.DataLayers = c.DataLayers
	}
}

// mergeObjectOverride returns dst with every field src sets laid over it, so applying the result equals applying dst and then src: a field src sets replaces dst's, and components, properties, parameters and transform limits merge key by key. The result shares no memory with dst or src.
func mergeObjectOverride(dst, src sceneformat.ObjectOverride) sceneformat.ObjectOverride {
	out := cloneResolvedObjectOverride(dst)
	c := cloneResolvedObjectOverride(src)
	setOverridePointer(&out.Name, c.Name)
	setOverridePointer(&out.Prefab, c.Prefab)
	setOverridePointer(&out.Groups, c.Groups)
	setOverridePointer(&out.X, c.X)
	setOverridePointer(&out.Y, c.Y)
	setOverridePointer(&out.PosZ, c.PosZ)
	setOverridePointer(&out.OriginX, c.OriginX)
	setOverridePointer(&out.OriginY, c.OriginY)
	setOverridePointer(&out.Rotation, c.Rotation)
	setOverridePointer(&out.RotX, c.RotX)
	setOverridePointer(&out.RotY, c.RotY)
	setOverridePointer(&out.RotZ, c.RotZ)
	setOverridePointer(&out.ScaleX, c.ScaleX)
	setOverridePointer(&out.ScaleY, c.ScaleY)
	setOverridePointer(&out.ScaleZ, c.ScaleZ)
	setOverridePointer(&out.SkewX, c.SkewX)
	setOverridePointer(&out.SkewY, c.SkewY)
	setOverridePointer(&out.TopLevel, c.TopLevel)
	if len(c.Limits) > 0 {
		if out.Limits == nil {
			out.Limits = make(map[string]sceneformat.TransformLimit, len(c.Limits))
		}
		maps.Copy(out.Limits, c.Limits)
	}
	setOverridePointer(&out.Depth, c.Depth)
	setOverridePointer(&out.Mesh, c.Mesh)
	setOverridePointer(&out.Subdivide, c.Subdivide)
	setOverridePointer(&out.Model, c.Model)
	setOverridePointer(&out.ModelNode, c.ModelNode)
	setOverridePointer(&out.ModelMesh, c.ModelMesh)
	setOverridePointer(&out.Array, c.Array)
	setOverridePointer(&out.MorphWeights, c.MorphWeights)
	setOverridePointer(&out.NodeMasks, c.NodeMasks)
	setOverridePointer(&out.ModelLights, c.ModelLights)
	setOverridePointer(&out.ModelLightIntensity, c.ModelLightIntensity)
	setOverridePointer(&out.GridMap, c.GridMap)
	setOverridePointer(&out.GridMapColliders, c.GridMapColliders)
	setOverridePointer(&out.Terrain, c.Terrain)
	setOverridePointer(&out.Occluder, c.Occluder)
	setOverridePointer(&out.CastShadow, c.CastShadow)
	setOverridePointer(&out.RayVisibility, c.RayVisibility)
	setOverridePointer(&out.Holdout, c.Holdout)
	setOverridePointer(&out.ShadowCatcher, c.ShadowCatcher)
	setOverridePointer(&out.ReceiveShadow, c.ReceiveShadow)
	setOverridePointer(&out.Layers, c.Layers)
	setOverridePointer(&out.VisibilityRange, c.VisibilityRange)
	setOverridePointer(&out.SkipOcclusion, c.SkipOcclusion)
	setOverridePointer(&out.Deform, c.Deform)
	setOverridePointer(&out.ExtraCullMargin, c.ExtraCullMargin)
	setOverridePointer(&out.FlipX, c.FlipX)
	setOverridePointer(&out.FlipY, c.FlipY)
	setOverridePointer(&out.Alpha, c.Alpha)
	setOverridePointer(&out.Modulate, c.Modulate)
	setOverridePointer(&out.SelfModulate, c.SelfModulate)
	setOverridePointer(&out.Visible, c.Visible)
	setOverridePointer(&out.VisibilityLayers, c.VisibilityLayers)
	setOverridePointer(&out.Tint, c.Tint)
	setOverridePointer(&out.LightMask, c.LightMask)
	setOverridePointer(&out.ClipChildren, c.ClipChildren)
	setOverridePointer(&out.CanvasGroup, c.CanvasGroup)
	setOverridePointer(&out.BackBufferCopy, c.BackBufferCopy)
	setOverridePointer(&out.Graphics2D, c.Graphics2D)
	setOverridePointer(&out.Z, c.Z)
	setOverridePointer(&out.ZAsRelative, c.ZAsRelative)
	setOverridePointer(&out.YSort, c.YSort)
	setOverridePointer(&out.YSortOrigin, c.YSortOrigin)
	setOverridePointer(&out.Sprite, c.Sprite)
	setOverridePointer(&out.Material, c.Material)
	setOverridePointer(&out.LocalMaterial, c.LocalMaterial)
	setOverridePointer(&out.MaterialOverlay, c.MaterialOverlay)
	setOverridePointer(&out.ShaderParams, c.ShaderParams)
	setOverridePointer(&out.Particles, c.Particles)
	setOverridePointer(&out.Light, c.Light)
	setOverridePointer(&out.Camera, c.Camera)
	setOverridePointer(&out.ReflectionProbe, c.ReflectionProbe)
	setOverridePointer(&out.PlanarReflectionProbe, c.PlanarReflectionProbe)
	setOverridePointer(&out.LightProbeGrid, c.LightProbeGrid)
	setOverridePointer(&out.FogVolume, c.FogVolume)
	setOverridePointer(&out.SmokeDomain, c.SmokeDomain)
	setOverridePointer(&out.LiquidDomain, c.LiquidDomain)
	setOverridePointer(&out.SoftBody3D, c.SoftBody3D)
	setOverridePointer(&out.CSG, c.CSG)
	setOverridePointer(&out.Skin, c.Skin)
	setOverridePointer(&out.Sound, c.Sound)
	setOverridePointer(&out.SoundZone, c.SoundZone)
	setOverridePointer(&out.SoundPortal, c.SoundPortal)
	setOverridePointer(&out.AcousticMaterial, c.AcousticMaterial)
	setOverridePointer(&out.Lightmap, c.Lightmap)
	setOverridePointer(&out.Decal, c.Decal)
	setOverridePointer(&out.Fur, c.Fur)
	setOverridePointer(&out.Particles3D, c.Particles3D)
	setOverridePointer(&out.Label3D, c.Label3D)
	setOverridePointer(&out.Sprite3D, c.Sprite3D)
	setOverridePointer(&out.Path3D, c.Path3D)
	setOverridePointer(&out.Script, c.Script)
	out.Components = mergeOverrideAnyMap(out.Components, c.Components)
	out.Properties = mergeOverrideAnyMap(out.Properties, c.Properties)
	out.Parameters = mergeOverrideAnyMap(out.Parameters, c.Parameters)
	setOverridePointer(&out.AlwaysLoaded, c.AlwaysLoaded)
	setOverridePointer(&out.Grid, c.Grid)
	if c.DataLayers != nil {
		out.DataLayers = c.DataLayers
	}
	return out
}

// setOverrideValue sets *dst to *v when v is set.
func setOverrideValue[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

// setOverridePointer points *dst at v when v is set; callers pass values they own.
func setOverridePointer[T any](dst **T, v *T) {
	if v != nil {
		*dst = v
	}
}

// mergeOverrideAnyMap sets src's entries over dst's, allocating dst when it is nil and src is not empty; callers pass src values they own.
func mergeOverrideAnyMap(dst, src map[string]any) map[string]any {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]any, len(src))
	}
	maps.Copy(dst, src)
	return dst
}

// --- Instance Counting, Discovery, and Source Navigation ---

// SceneInstances returns the IDs of all local objects in the active scene that instance scenePath, in document order.
func (e *Editor) SceneInstances(scenePath string) []string {
	if e == nil || e.Doc == nil || scenePath == "" {
		return nil
	}
	var ids []string
	for li := range e.Doc.Layers {
		sceneformat.WalkObjects(e.Doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.Scene == scenePath {
				ids = append(ids, o.ID)
			}
			return true
		})
	}
	return ids
}

// CountSceneInstances counts how many objects across the open project (or open tabs when no project is open)
// instance scenePath, returning (totalInstances, affectedScenes).
// Disk-backed scene files are scanned once per (ProjectPath, filesRev, scenesRev) and overlaid with all open tabs' live in-memory documents.
func (e *Editor) CountSceneInstances(scenePath string) (instances, scenes int) {
	if e == nil || scenePath == "" {
		return 0, 0
	}
	countDoc := func(doc *sceneformat.SceneDoc) int {
		if doc == nil {
			return 0
		}
		n := 0
		for li := range doc.Layers {
			sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
				if o.Scene == scenePath {
					n++
				}
				return true
			})
		}
		return n
	}
	if e.Project == nil || e.ProjectPath == "" {
		if len(e.tabs) > 0 {
			for i, t := range e.tabs {
				doc := t.doc
				if i == e.activeTab {
					doc = e.Doc
				}
				if n := countDoc(doc); n > 0 {
					instances += n
					scenes++
				}
			}
			return instances, scenes
		}
		if n := countDoc(e.Doc); n > 0 {
			return n, 1
		}
		return 0, 0
	}

	// Rebuild per-file disk cache only when project/files/scenes revisions change.
	c := &e.instanceCounts
	if c.perFile == nil || c.projectPath != e.ProjectPath || c.filesRev != e.filesRev || c.scenesRev != e.scenesRev {
		perFile := make(map[string]map[string]int)
		if files, err := e.ProjectFiles(); err == nil {
			root := filepath.Dir(e.ProjectPath)
			for _, f := range files {
				if f.Dir || !isProjectScene(e.Project, f.Path) {
					continue
				}
				data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
				if err != nil || !bytes.Contains(data, []byte("scene:")) {
					perFile[f.Path] = nil
					continue
				}
				doc, err := sceneformat.Parse(data)
				if err != nil {
					perFile[f.Path] = nil
					continue
				}
				counts := make(map[string]int)
				for li := range doc.Layers {
					sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
						if o.Scene != "" {
							counts[o.Scene]++
						}
						return true
					})
				}
				perFile[f.Path] = counts
			}
		}
		c.projectPath = e.ProjectPath
		c.filesRev = e.filesRev
		c.scenesRev = e.scenesRev
		c.perFile = perFile
		c.diskScans++
	}

	// Overlay live in-memory docs from all open tabs (active and inactive).
	openDocs := make(map[string]*sceneformat.SceneDoc)
	var untitledDocs []*sceneformat.SceneDoc
	if len(e.tabs) > 0 {
		for i, t := range e.tabs {
			doc := t.doc
			sp := t.scenePath
			if i == e.activeTab {
				doc = e.Doc
				sp = e.ScenePath
			}
			if doc == nil {
				continue
			}
			if sp != "" {
				openDocs[sp] = doc
			} else {
				untitledDocs = append(untitledDocs, doc)
			}
		}
	} else if e.Doc != nil {
		if e.ScenePath != "" {
			openDocs[e.ScenePath] = e.Doc
		} else {
			untitledDocs = append(untitledDocs, e.Doc)
		}
	}

	seen := make(map[string]bool, len(openDocs))
	for sp, doc := range openDocs {
		seen[sp] = true
		if n := countDoc(doc); n > 0 {
			instances += n
			scenes++
		}
	}
	for _, doc := range untitledDocs {
		if n := countDoc(doc); n > 0 {
			instances += n
			scenes++
		}
	}
	for filePath, counts := range c.perFile {
		if seen[filePath] {
			continue
		}
		if n := counts[scenePath]; n > 0 {
			instances += n
			scenes++
		}
	}
	return instances, scenes
}

// OpenSourceScene opens the source scene file of objectID (or SelectedID when empty) in a tab:
// for a scene instance root or instanced child it opens the instanced scene, and for an inherited object it opens the base scene.
func (e *Editor) OpenSourceScene(objectID string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.Project == nil || e.ProjectPath == "" {
		return ErrNoProject
	}
	id := objectID
	if id == "" {
		id = e.SelectedID
	}
	if id == "" {
		if e.Doc != nil && e.Doc.Inherits != "" {
			return e.OpenBaseScene()
		}
		return errors.New("editor: no object selected")
	}
	info := e.ObjectOverrideInfo(id)
	switch info.Origin {
	case ObjectLocal:
		if info.SourceScene != "" {
			return e.OpenScene(info.SourceScene)
		}
		return fmt.Errorf("editor: object %q does not instance a scene", id)
	case ObjectInstanced:
		return e.OpenScene(info.SourceScene)
	case ObjectInherited:
		return e.OpenBaseScene()
	default:
		return fmt.Errorf("editor: object %q not found", id)
	}
}

// --- Registered Prefab selection helpers for Asset Browser ---

// PrefabNames returns the names of all registered prefabs in Editor.Prefabs, sorted alphabetically.
func (e *Editor) PrefabNames() []string {
	if e == nil || len(e.Prefabs) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(e.Prefabs))
}

// SelectPrefab marks the named registered prefab as selected in the Asset Browser (clearing SelectedAsset),
// or clears it when name is empty.
func (e *Editor) SelectPrefab(name string) bool {
	if e == nil {
		return false
	}
	if name == "" {
		if e.SelectedPrefab != "" {
			e.SelectedPrefab = ""
			e.notify()
		}
		return true
	}
	if _, ok := e.Prefabs[name]; !ok {
		return false
	}
	e.SelectedPrefab = name
	e.SelectedAsset = nil
	e.Status = "Selected prefab " + name
	e.notify()
	return true
}

// --- Override cloning, normalization, and emptiness helpers ---

func normalizeObjectOverride(ov *sceneformat.ObjectOverride) {
	if ov == nil {
		return
	}
	if len(ov.Components) == 0 {
		ov.Components = nil
	}
	if len(ov.Properties) == 0 {
		ov.Properties = nil
	}
}

func isEmptyObjectOverride(ov sceneformat.ObjectOverride) bool {
	return ov.Name == nil &&
		ov.Prefab == nil &&
		ov.Groups == nil &&
		ov.X == nil &&
		ov.Y == nil &&
		ov.PosZ == nil &&
		ov.OriginX == nil &&
		ov.OriginY == nil &&
		ov.Rotation == nil &&
		ov.RotX == nil &&
		ov.RotY == nil &&
		ov.RotZ == nil &&
		ov.ScaleX == nil &&
		ov.ScaleY == nil &&
		ov.ScaleZ == nil &&
		ov.SkewX == nil &&
		ov.SkewY == nil &&
		ov.TopLevel == nil &&
		len(ov.Limits) == 0 &&
		ov.Depth == nil &&
		ov.Mesh == nil &&
		ov.Subdivide == nil &&
		ov.Model == nil &&
		ov.ModelNode == nil &&
		ov.ModelMesh == nil &&
		ov.Array == nil &&
		ov.MorphWeights == nil &&
		ov.NodeMasks == nil &&
		ov.ModelLights == nil &&
		ov.ModelLightIntensity == nil &&
		ov.GridMap == nil &&
		ov.Terrain == nil &&
		ov.Occluder == nil &&
		ov.CastShadow == nil &&
		ov.ReceiveShadow == nil &&
		ov.RayVisibility == nil &&
		ov.Holdout == nil &&
		ov.ShadowCatcher == nil &&
		ov.Layers == nil &&
		ov.VisibilityRange == nil &&
		ov.SkipOcclusion == nil &&
		ov.Deform == nil &&
		ov.ExtraCullMargin == nil &&
		ov.FlipX == nil &&
		ov.FlipY == nil &&
		ov.Alpha == nil &&
		ov.Modulate == nil &&
		ov.SelfModulate == nil &&
		ov.Visible == nil &&
		ov.VisibilityLayers == nil &&
		ov.Tint == nil &&
		ov.LightMask == nil &&
		ov.Z == nil &&
		ov.ZAsRelative == nil &&
		ov.YSort == nil &&
		ov.YSortOrigin == nil &&
		ov.ClipChildren == nil &&
		ov.CanvasGroup == nil &&
		ov.BackBufferCopy == nil &&
		ov.Graphics2D == nil &&
		ov.Sprite == nil &&
		ov.Material == nil &&
		ov.LocalMaterial == nil &&
		ov.MaterialOverlay == nil &&
		ov.ShaderParams == nil &&
		ov.GridMapColliders == nil &&
		ov.Particles == nil &&
		ov.Light == nil &&
		ov.Camera == nil &&
		ov.ReflectionProbe == nil &&
		ov.PlanarReflectionProbe == nil &&
		ov.LightProbeGrid == nil &&
		ov.FogVolume == nil &&
		ov.SmokeDomain == nil &&
		ov.LiquidDomain == nil &&
		ov.SoftBody3D == nil &&
		ov.CSG == nil &&
		ov.Skin == nil &&
		ov.Sound == nil &&
		ov.SoundZone == nil &&
		ov.SoundPortal == nil &&
		ov.AcousticMaterial == nil &&
		ov.Lightmap == nil &&
		ov.Decal == nil &&
		ov.Fur == nil &&
		ov.Particles3D == nil &&
		ov.Label3D == nil &&
		ov.Sprite3D == nil &&
		ov.Path3D == nil &&
		ov.Script == nil &&
		len(ov.Components) == 0 &&
		len(ov.Properties) == 0 &&
		len(ov.Parameters) == 0 &&
		ov.AlwaysLoaded == nil &&
		ov.Grid == nil &&
		ov.DataLayers == nil
}

func isEmptyLayerOverride(lo sceneformat.LayerOverride) bool {
	return lo.Space == "" &&
		lo.Order == nil &&
		lo.Visible == nil &&
		lo.Tint == nil &&
		lo.Opacity == nil &&
		lo.ParallaxX == nil &&
		lo.ParallaxY == nil &&
		lo.AutoscrollX == nil &&
		lo.AutoscrollY == nil &&
		lo.Scale == nil &&
		lo.Rotation == nil &&
		lo.VisibilityLayers == nil &&
		lo.LightMask == nil &&
		lo.RepeatX == nil &&
		lo.RepeatY == nil &&
		lo.RepeatWidth == nil &&
		lo.RepeatHeight == nil &&
		lo.IgnoreCameraZoom == nil &&
		lo.IgnoreCameraRotation == nil &&
		lo.LimitBeginX == nil &&
		lo.LimitBeginY == nil &&
		lo.LimitEndX == nil &&
		lo.LimitEndY == nil &&
		lo.FollowViewport == nil &&
		lo.FollowViewportScale == nil &&
		lo.Isolate == nil &&
		lo.CacheAsTexture == nil &&
		lo.YSort == nil &&
		lo.YSortOrigin == nil &&
		lo.Tilemap == nil
}

func cloneResolvedObjectOverride(ov sceneformat.ObjectOverride) sceneformat.ObjectOverride {
	tmp := (&sceneformat.ObjectDoc{
		Overrides: map[string]sceneformat.ObjectOverride{"_": ov},
	}).Clone()
	return tmp.Overrides["_"]
}

func cloneResolvedObjectOverridesMap(ovs map[string]sceneformat.ObjectOverride) map[string]sceneformat.ObjectOverride {
	if ovs == nil {
		return nil
	}
	out := make(map[string]sceneformat.ObjectOverride, len(ovs))
	for k, ov := range ovs {
		out[k] = cloneResolvedObjectOverride(ov)
	}
	return out
}

// cloneLayerOverride returns a deep copy of lo, cloned the way SceneDoc.Clone clones layer overrides.
func cloneLayerOverride(lo sceneformat.LayerOverride) sceneformat.LayerOverride {
	tmp := (&sceneformat.SceneDoc{
		LayerOverrides: map[string]sceneformat.LayerOverride{"_": lo},
	}).Clone()
	return tmp.LayerOverrides["_"]
}
