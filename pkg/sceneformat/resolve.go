package sceneformat

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// SceneResolver loads the scene files that a scene instances (ObjectDoc.Scene) or inherits (SceneDoc.Inherits). An AssetResolver passed to Build may implement it, and FSScenes reads scene files from a file system.
type SceneResolver interface {
	// Scene returns the scene document at path, a slash-separated path from the project root. Resolve validates what it returns and never modifies it, so a resolver may return the same document for every request of one path.
	Scene(path string) (*SceneDoc, error)
}

// FSScenes is a SceneResolver that reads scene files from FS and parses them with Parse.
type FSScenes struct {
	// FS holds the project's files, with paths relative to the project root.
	FS fs.FS
}

// Scene reads the file at path from s.FS and parses it.
func (s FSScenes) Scene(path string) (*SceneDoc, error) {
	if s.FS == nil {
		return nil, errors.New("sceneformat: FSScenes has a nil file system")
	}
	data, err := fs.ReadFile(s.FS, path)
	if err != nil {
		return nil, err
	}
	return ParseWith(data, ParseOptions{File: path})
}

// MaxSceneNesting is how many scene files deep Resolve follows instancing and inheritance: a scene that instances or inherits another is one level, and a scene that one instances in turn is two. Resolve refuses a deeper chain.
const MaxSceneNesting = 64

// MaxResolvedObjects is the most objects Resolve creates for one scene, counting each copy of an instanced or inherited object. It stops scenes that instance each other many times over from growing without bound.
const MaxResolvedObjects = 1 << 17

// RefersToScenes reports whether doc instances, inherits, or composes file-backed sub-levels (DataLayerDoc.File) from another scene file, so that Resolve must load them before doc can be spawned (SpawnEntities) or built into 3D nodes (BuildNodes3D). Build resolves such a scene itself.
func (doc *SceneDoc) RefersToScenes() bool {
	if doc == nil {
		return false
	}
	if doc.Inherits != "" {
		return true
	}
	for i := range doc.DataLayers {
		if doc.DataLayers[i].File != "" {
			return true
		}
	}
	for li := range doc.Layers {
		found := false
		WalkObjects(doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			found = o.Scene != ""
			return !found
		})
		if found {
			return true
		}
	}
	return false
}

// ResolveOptions configures ResolveWith.
type ResolveOptions struct {
	// Components, when non-nil, identifies FieldObject fields so that relative object IDs inside instanced scenes are rewritten with the instance's ID prefix (before any instance overrides are applied), and validates every component of the resolved scene (including checking that every non-empty FieldObject names an object of the resolved scene).
	Components *ComponentRegistry
}

// Resolve validates doc and returns a copy of it with every scene it instances or inherits loaded through scenes and merged in, so that the copy refers to no other scene file. An instance object gets the instanced scene's objects, with its overrides applied, as its first children, their IDs prefixed by its own ID and a slash ("enemy_1/body"). A scene that inherits another becomes a copy of its base with its own fields, overrides, layer overrides and layers applied, as SceneDoc.Inherits describes. Connections come along: an instanced scene's connections, with the objects they name prefixed like its objects' IDs, in the order the instances appear, then the scene's own; an inheriting scene keeps its base's connections and adds its own after them. Scenes referred to in turn are resolved the same way, each file loaded once per call.
//
// Resolve refuses a cycle of scenes that instance or inherit each other, a chain deeper than MaxSceneNesting files, a result of more than MaxResolvedObjects objects, a scene file that fails to load or validate, an instanced scene with a tilemap, an override that names no object or layer of the scene it changes, a layer that extends a base layer and sets more than its objects, and a result that does not validate, such as one whose instanced IDs collide with others. It never modifies doc or the documents scenes returns, and scenes may be nil when doc refers to no other scene. The result has doc's version.
func Resolve(doc *SceneDoc, scenes SceneResolver) (*SceneDoc, error) {
	return resolveWithSource(doc, scenes, "", ResolveOptions{})
}

// ResolveWith is Resolve with options. When opts.Components is non-nil, every non-empty FieldObject field on an instanced scene's objects is rewritten with the instance's ID prefix before instance overrides are applied, and the resolved scene's components are validated with ValidateComponents.
func ResolveWith(doc *SceneDoc, scenes SceneResolver, opts ResolveOptions) (*SceneDoc, error) {
	return resolveWithSource(doc, scenes, "", opts)
}

// resolveWithSource is ResolveWith with an optional source path seeded onto the cycle stack so a scene file that instances or inherits itself is caught immediately.
func resolveWithSource(doc *SceneDoc, scenes SceneResolver, source string, opts ResolveOptions) (*SceneDoc, error) {
	if err := Validate(doc); err != nil {
		return nil, err
	}
	r := &sceneResolver{scenes: scenes, components: opts.Components, done: make(map[string]*SceneDoc)}
	if source != "" {
		r.stack = []string{source}
	}
	out, err := r.resolve(doc, source)
	if err != nil {
		return nil, err
	}
	if opts.Components != nil {
		if err := ValidateComponents(out, opts.Components); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// sceneResolver carries one Resolve call's state: the files resolved so far, the chain of files being resolved, and the objects created.
type sceneResolver struct {
	scenes     SceneResolver
	components *ComponentRegistry
	done       map[string]*SceneDoc
	stack      []string
	objects    int
}

// file returns the resolved scene at path, loading and resolving it on first use. The result is shared by every later use and must be cloned before it is changed.
func (r *sceneResolver) file(path string) (*SceneDoc, error) {
	if d, ok := r.done[path]; ok {
		return d, nil
	}
	if i := slices.Index(r.stack, path); i >= 0 {
		chain := append(slices.Clone(r.stack[i:]), path)
		return nil, fmt.Errorf("sceneformat: scene cycle %s", strings.Join(quoteAll(chain), " -> "))
	}
	if len(r.stack) >= MaxSceneNesting {
		return nil, fmt.Errorf("sceneformat: scene %q nests scene files deeper than %d levels", path, MaxSceneNesting)
	}
	if r.scenes == nil {
		return nil, fmt.Errorf("sceneformat: scene %q requires a SceneResolver", path)
	}
	raw, err := r.scenes.Scene(path)
	if err != nil {
		return nil, fmt.Errorf("sceneformat: load scene %q: %w", path, err)
	}
	if raw == nil {
		return nil, fmt.Errorf("sceneformat: resolver returned nil scene for %q", path)
	}
	if err := Validate(raw); err != nil {
		return nil, fmt.Errorf("sceneformat: scene %q: %w", path, err)
	}
	r.stack = append(r.stack, path)
	res, err := r.resolve(raw, path)
	r.stack = r.stack[:len(r.stack)-1]
	if err != nil {
		return nil, err
	}
	r.done[path] = res
	return res, nil
}

// resolve returns the self-contained copy of the validated doc; path names doc's file in errors, or is empty for the scene passed to Resolve.
func (r *sceneResolver) resolve(doc *SceneDoc, path string) (*SceneDoc, error) {
	own := &SceneDoc{
		Version:             doc.Version,
		Name:                doc.Name,
		NavMesh:             doc.NavMesh,
		Lightmaps:           doc.Lightmaps,
		VirtualWidth:        doc.VirtualWidth,
		VirtualHeight:       doc.VirtualHeight,
		BackgroundColor:     doc.BackgroundColor,
		AmbientColor:        doc.AmbientColor,
		Lighting2D:          doc.Lighting2D.Clone(),
		Modulate:            doc.Modulate,
		SoundZoneDefaultBus: doc.SoundZoneDefaultBus,
		Camera:              cloneCamera(doc.Camera),
		Environment:         doc.Environment.Clone(),
		Render:              doc.Render.Clone(),
		Physics3D:           doc.Physics3D.Clone(),
		Tilemaps:            cloneTilemaps(doc.Tilemaps),
		Parameters:          cloneSceneParameters(doc.Parameters),
		Partition:           doc.Partition.Clone(),
		DataLayers:          cloneDataLayers(doc.DataLayers),
	}
	if doc.Layers != nil {
		own.Layers = make([]LayerDoc, len(doc.Layers))
	}
	var conns []ConnectionDoc
	for i := range doc.Layers {
		l := &doc.Layers[i]
		own.Layers[i] = cloneLayerFields(l)
		objs, err := r.expandObjects(l.Objects, []string{"layers", strconv.Itoa(i), "objects"}, &conns)
		if err != nil {
			return nil, err
		}
		own.Layers[i].Objects = objs
	}
	own.Connections = append(conns, cloneConnections(doc.Connections)...)

	out := own
	if doc.Inherits != "" {
		var err error
		if out, err = r.inherit(doc, own); err != nil {
			return nil, err
		}
	} else if len(out.Parameters) > 0 {
		byID := make(map[string]*ObjectDoc)
		for li := range out.Layers {
			indexObjects(out.Layers[li].Objects, byID)
		}
		if err := applySceneParameters(out.Parameters, nil, nil, path, byID, true); err != nil {
			return nil, err
		}
	}
	if err := r.composeSubLevels(out); err != nil {
		return nil, err
	}
	if err := Validate(out); err != nil {
		if path == "" {
			return nil, fmt.Errorf("sceneformat: resolved scene: %w", err)
		}
		return nil, fmt.Errorf("sceneformat: scene %q resolves to an invalid scene: %w", path, err)
	}
	return out, nil
}

// composeSubLevels loads every file-backed data layer (DataLayerDoc.File) in
// out.DataLayers and composes its layers, objects (assigned to that data layer
// in shared world space without ID prefixing), tilemaps, nested data layers,
// and connections into out, then clears DataLayerDoc.File so the resolved
// scene is self-contained.
func (r *sceneResolver) composeSubLevels(out *SceneDoc) error {
	hasSubLevel := false
	for i := range out.DataLayers {
		if out.DataLayers[i].File != "" {
			hasSubLevel = true
			break
		}
	}
	if !hasSubLevel {
		return nil
	}

	existingIDs := make(map[string]string)
	for li := range out.Layers {
		WalkObjects(out.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			existingIDs[o.ID] = "persistent scene"
			return true
		})
	}
	dlNames := make(map[string]struct{}, len(out.DataLayers))
	for i := range out.DataLayers {
		dlNames[out.DataLayers[i].Name] = struct{}{}
	}

	var extraDataLayers []DataLayerDoc
	for i := range out.DataLayers {
		dl := &out.DataLayers[i]
		if dl.File == "" {
			continue
		}
		filePath := dl.File
		sub, err := r.file(filePath)
		if err != nil {
			return err
		}
		n := 0
		for li := range sub.Layers {
			n += countObjects(sub.Layers[li].Objects)
		}
		if err := r.spend(n); err != nil {
			return err
		}
		subCopy := sub.Clone()
		dp := []string{"dataLayers", strconv.Itoa(i), "file"}
		srcLabel := fmt.Sprintf("sub-level %q (%q)", dl.Name, filePath)

		var dupErr error
		for li := range subCopy.Layers {
			WalkObjects(subCopy.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
				if prev, dup := existingIDs[o.ID]; dup {
					dupErr = fieldErr(dp, "sceneformat: data layer %q (%q) defines duplicate object id %q (already defined in %s)", dl.Name, filePath, o.ID, prev)
					return false
				}
				existingIDs[o.ID] = srcLabel
				return true
			})
			if dupErr != nil {
				return dupErr
			}
			for oi := range subCopy.Layers[li].Objects {
				o := &subCopy.Layers[li].Objects[oi]
				if !slices.Contains(o.DataLayers, dl.Name) {
					o.DataLayers = append(o.DataLayers, dl.Name)
				}
			}
		}

		for _, ndl := range subCopy.DataLayers {
			if ndl.Name == dl.Name {
				continue
			}
			if _, exists := dlNames[ndl.Name]; exists {
				return fieldErr(dp, "sceneformat: data layer %q (%q) declares duplicate data layer name %q", dl.Name, filePath, ndl.Name)
			}
			if ndl.Parent == "" {
				ndl.Parent = dl.Name
			}
			ndl.File = ""
			dlNames[ndl.Name] = struct{}{}
			extraDataLayers = append(extraDataLayers, ndl)
		}

		if len(subCopy.Tilemaps) > 0 {
			if out.Tilemaps == nil {
				out.Tilemaps = make(map[string]*TilemapDoc, len(subCopy.Tilemaps))
			}
			for _, name := range slices.Sorted(maps.Keys(subCopy.Tilemaps)) {
				if _, exists := out.Tilemaps[name]; exists {
					return fieldErr(dp, "sceneformat: data layer %q (%q) defines duplicate tilemap %q", dl.Name, filePath, name)
				}
				out.Tilemaps[name] = subCopy.Tilemaps[name]
			}
		}

		for li := range subCopy.Layers {
			sl := subCopy.Layers[li]
			if existingLI := layerIndex(out.Layers, sl.Name); existingLI >= 0 {
				if sl.Tilemap != nil {
					if out.Layers[existingLI].Tilemap != nil {
						return fieldErr(dp, "sceneformat: data layer %q (%q) layer %q defines a tilemap that collides with existing layer %q", dl.Name, filePath, sl.Name, sl.Name)
					}
					out.Layers[existingLI].Tilemap = sl.Tilemap
				}
				out.Layers[existingLI].Objects = append(out.Layers[existingLI].Objects, sl.Objects...)
			} else {
				out.Layers = append(out.Layers, sl)
			}
		}

		if len(subCopy.Connections) > 0 {
			out.Connections = append(out.Connections, subCopy.Connections...)
		}
		dl.File = ""
	}
	if len(extraDataLayers) > 0 {
		out.DataLayers = append(out.DataLayers, extraDataLayers...)
	}
	return nil
}

// inherit merges doc, whose own layers are already expanded into own, onto a copy of its resolved base scene.
func (r *sceneResolver) inherit(doc, own *SceneDoc) (*SceneDoc, error) {
	base, err := r.file(doc.Inherits)
	if err != nil {
		return nil, err
	}
	n := 0
	for li := range base.Layers {
		n += countObjects(base.Layers[li].Objects)
	}
	if err := r.spend(n); err != nil {
		return nil, err
	}
	out := base.Clone()
	out.Version = doc.Version
	out.UID = doc.UID
	out.ParameterValues = nil
	if own.Name != "" {
		out.Name = own.Name
	}
	if own.NavMesh != "" {
		out.NavMesh = own.NavMesh
	}
	if own.Lightmaps != "" {
		out.Lightmaps = own.Lightmaps
	}
	if own.VirtualWidth != 0 || own.VirtualHeight != 0 {
		out.VirtualWidth, out.VirtualHeight = own.VirtualWidth, own.VirtualHeight
	}
	if own.BackgroundColor != "" {
		out.BackgroundColor = own.BackgroundColor
	}
	if own.AmbientColor != "" {
		out.AmbientColor = own.AmbientColor
	}
	if own.Lighting2D != nil {
		out.Lighting2D = own.Lighting2D
	}
	if own.Modulate != "" {
		out.Modulate = own.Modulate
	}
	if own.SoundZoneDefaultBus != "" {
		out.SoundZoneDefaultBus = own.SoundZoneDefaultBus
	}
	if own.Camera != nil {
		out.Camera = own.Camera
	}
	if own.Environment != nil {
		out.Environment = own.Environment
	}
	if own.Render != nil {
		out.Render = own.Render
	}
	if own.Physics3D != nil {
		out.Physics3D = own.Physics3D
	}
	if len(own.Tilemaps) > 0 {
		if out.Tilemaps == nil {
			out.Tilemaps = make(map[string]*TilemapDoc, len(own.Tilemaps))
		}
		maps.Copy(out.Tilemaps, own.Tilemaps)
	}
	if own.Partition != nil {
		out.Partition = own.Partition.Clone()
	}
	if len(own.DataLayers) > 0 {
		out.DataLayers = mergeInheritedDataLayers(out.DataLayers, own.DataLayers)
	}

	if len(base.Parameters) > 0 || len(doc.ParameterValues) > 0 {
		byID := make(map[string]*ObjectDoc)
		for li := range out.Layers {
			indexObjects(out.Layers[li].Objects, byID)
		}
		if err := applySceneParameters(base.Parameters, doc.ParameterValues, []string{"parameterValues"}, doc.Inherits, byID, false); err != nil {
			return nil, err
		}
	}

	for _, name := range slices.Sorted(maps.Keys(doc.LayerOverrides)) {
		li := layerIndex(out.Layers, name)
		if li < 0 {
			return nil, fmt.Errorf("sceneformat: layerOverrides names layer %q, which base scene %q does not hold", name, doc.Inherits)
		}
		lo := doc.LayerOverrides[name]
		lo.applyTo(&out.Layers[li])
		resolved := &out.Layers[li]
		lp := []string{"layerOverrides", name}
		where := fmt.Sprintf("layerOverrides %q", name)
		if resolved.LimitBeginX != nil && resolved.LimitEndX != nil && *resolved.LimitBeginX > *resolved.LimitEndX {
			field := "limitEndX"
			if lo.LimitBeginX != nil && lo.LimitEndX == nil {
				field = "limitBeginX"
			}
			return nil, fieldErr(at(lp, field), "sceneformat: %s limitBeginX (%v) must be <= limitEndX (%v)", where, *resolved.LimitBeginX, *resolved.LimitEndX)
		}
		if resolved.LimitBeginY != nil && resolved.LimitEndY != nil && *resolved.LimitBeginY > *resolved.LimitEndY {
			field := "limitEndY"
			if lo.LimitBeginY != nil && lo.LimitEndY == nil {
				field = "limitBeginY"
			}
			return nil, fieldErr(at(lp, field), "sceneformat: %s limitBeginY (%v) must be <= limitEndY (%v)", where, *resolved.LimitBeginY, *resolved.LimitEndY)
		}
	}
	if len(doc.Overrides) > 0 {
		byID := make(map[string]*ObjectDoc)
		for li := range out.Layers {
			indexObjects(out.Layers[li].Objects, byID)
		}
		for _, id := range slices.Sorted(maps.Keys(doc.Overrides)) {
			o, ok := byID[id]
			if !ok {
				return nil, fmt.Errorf("sceneformat: overrides names object %q, which base scene %q does not hold", id, doc.Inherits)
			}
			ov := doc.Overrides[id]
			ov.applyTo(o)
		}
	}

	baseLayers := len(out.Layers)
	for i := range own.Layers {
		l := &own.Layers[i]
		li := layerIndex(out.Layers[:baseLayers], l.Name)
		if li < 0 {
			out.Layers = append(out.Layers, *l)
			continue
		}
		if l.Space != "" || l.Order != 0 || l.Visible != nil || l.Tint != "" || l.Opacity != nil || l.ParallaxX != nil || l.ParallaxY != nil || l.AutoscrollX != 0 || l.AutoscrollY != 0 || l.Scale != nil || l.Rotation != 0 || len(l.VisibilityLayers) > 0 || l.LightMask != nil || l.RepeatX || l.RepeatY || l.RepeatWidth != 0 || l.RepeatHeight != 0 || l.IgnoreCameraZoom || l.IgnoreCameraRotation || l.LimitBeginX != nil || l.LimitBeginY != nil || l.LimitEndX != nil || l.LimitEndY != nil || l.FollowViewport || l.FollowViewportScale != 0 || l.Isolate || l.CacheAsTexture || l.YSort || l.YSortOrigin != 0 || l.Tilemap != nil {
			return nil, fmt.Errorf("sceneformat: layer %q extends the layer of base scene %q and may only add objects; change the layer under layerOverrides", l.Name, doc.Inherits)
		}
		out.Layers[li].Objects = append(out.Layers[li].Objects, l.Objects...)
	}
	if len(doc.Parameters) > 0 {
		byID := make(map[string]*ObjectDoc)
		for li := range out.Layers {
			indexObjects(out.Layers[li].Objects, byID)
		}
		if err := applySceneParameters(doc.Parameters, nil, nil, "", byID, true); err != nil {
			return nil, err
		}
	}
	// Carry unshadowed base parameters (with defaults updated by ParameterValues) ahead of own declared parameters.
	if len(base.Parameters) > 0 || len(doc.Parameters) > 0 {
		shadowed := make(map[string]struct{}, len(doc.Parameters))
		for _, p := range doc.Parameters {
			shadowed[p.Name] = struct{}{}
		}
		combined := make([]SceneParameter, 0, len(base.Parameters)+len(doc.Parameters))
		for _, p := range cloneSceneParameters(base.Parameters) {
			if _, ok := shadowed[p.Name]; ok {
				continue
			}
			if v, ok := doc.ParameterValues[p.Name]; ok {
				p.Default = cloneAny(v)
			}
			combined = append(combined, p)
		}
		combined = append(combined, cloneSceneParameters(doc.Parameters)...)
		out.Parameters = combined
	}
	out.Connections = append(out.Connections, own.Connections...)
	return out, nil
}

// expandObjects returns copies of objs with every instance expanded, or nil for no objects, and appends the connections of the scenes they instance to conns.
func (r *sceneResolver) expandObjects(objs []ObjectDoc, listPath []string, conns *[]ConnectionDoc) ([]ObjectDoc, error) {
	if objs == nil {
		return nil, nil
	}
	out := make([]ObjectDoc, len(objs))
	for i := range objs {
		o, err := r.expandObject(&objs[i], at(listPath, strconv.Itoa(i)), conns)
		if err != nil {
			return nil, err
		}
		out[i] = o
	}
	return out, nil
}

// expandObject returns a copy of o that instances nothing: the objects of o's instanced scene, parameterized, overridden and with prefixed IDs, followed by o's own children expanded in turn. It appends the instanced scene's connections, with the same prefix on the objects they name, to conns, followed by those of scenes o's children instance.
func (r *sceneResolver) expandObject(o *ObjectDoc, objPath []string, conns *[]ConnectionDoc) (ObjectDoc, error) {
	if err := r.spend(1); err != nil {
		return ObjectDoc{}, err
	}
	out := cloneObjectFields(o)
	out.Scene = ""
	out.Parameters = nil
	out.Overrides = nil

	var kids []ObjectDoc
	if o.Scene != "" {
		inst, err := r.file(o.Scene)
		if err != nil {
			return ObjectDoc{}, err
		}
		n := 0
		for li := range inst.Layers {
			l := &inst.Layers[li]
			if l.Tilemap != nil {
				return ObjectDoc{}, fmt.Errorf("sceneformat: object %q instances scene %q, whose layer %q holds a tilemap", o.ID, o.Scene, l.Name)
			}
			n += countObjects(l.Objects)
		}
		if err := r.spend(n); err != nil {
			return ObjectDoc{}, err
		}
		for li := range inst.Layers {
			for j := range inst.Layers[li].Objects {
				kids = append(kids, inst.Layers[li].Objects[j].Clone())
			}
		}
		prefixObjectFieldRefs(kids, o.ID, r.components, nil)
		if len(inst.Parameters) > 0 || len(o.Parameters) > 0 || len(o.Overrides) > 0 {
			byID := make(map[string]*ObjectDoc, n)
			indexObjects(kids, byID)
			if len(inst.Parameters) > 0 || len(o.Parameters) > 0 {
				if err := applySceneParameters(inst.Parameters, o.Parameters, at(objPath, "parameters"), o.Scene, byID, false); err != nil {
					return ObjectDoc{}, err
				}
			}
			for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
				t, ok := byID[id]
				if !ok {
					return ObjectDoc{}, fmt.Errorf("sceneformat: object %q overrides %q, which scene %q does not hold", o.ID, id, o.Scene)
				}
				ov := o.Overrides[id]
				ov.applyTo(t)
			}
		}
		instIDs := make(map[string]struct{}, n)
		WalkObjects(kids, func(c, _ *ObjectDoc) bool {
			instIDs[c.ID] = struct{}{}
			c.ID = o.ID + "/" + c.ID
			return true
		})
		prefixSmokeDomainRefs(kids, o.ID, instIDs)
		prefixLiquidDomainRefs(kids, o.ID, instIDs)
		prefixCameraFocusRefs(kids, o.ID, instIDs)
		prefixVisibilityParentRefs(kids, o.ID, instIDs)
		prefixClothMeshRefs(kids, o.ID, instIDs)
		prefixParticlesAttachRefs(kids, o.ID, instIDs)
		WalkObjects(kids, func(c, _ *ObjectDoc) bool {
			if c.Skin != nil {
				for i, jid := range c.Skin.Joints {
					if _, ok := instIDs[jid]; ok {
						c.Skin.Joints[i] = o.ID + "/" + jid
					}
				}
			}
			if c.SoundPortal != nil {
				if _, ok := instIDs[c.SoundPortal.ZoneA]; ok {
					c.SoundPortal.ZoneA = o.ID + "/" + c.SoundPortal.ZoneA
				}
				if _, ok := instIDs[c.SoundPortal.ZoneB]; ok {
					c.SoundPortal.ZoneB = o.ID + "/" + c.SoundPortal.ZoneB
				}
			}
			return true
		})
		_, hasGameObj := instIDs[GameTargetID]
		for _, c := range cloneConnections(inst.Connections) {
			c.From = o.ID + "/" + c.From
			if c.To != GameTargetID || hasGameObj {
				c.To = o.ID + "/" + c.To
			}
			*conns = append(*conns, c)
		}
	}
	for i := range o.Children {
		c, err := r.expandObject(&o.Children[i], at(objPath, "children", strconv.Itoa(i)), conns)
		if err != nil {
			return ObjectDoc{}, err
		}
		kids = append(kids, c)
	}
	out.Children = kids
	return out, nil
}

// spend counts n more created objects against MaxResolvedObjects.
func (r *sceneResolver) spend(n int) error {
	r.objects += n
	if r.objects > MaxResolvedObjects {
		return fmt.Errorf("sceneformat: resolving the scene creates more than %d objects", MaxResolvedObjects)
	}
	return nil
}

// validateSceneRefs checks the scene-level fields version 2 added.
func validateSceneRefs(doc *SceneDoc) error {
	if doc.Version < 2 {
		field := ""
		switch {
		case doc.Inherits != "":
			field = "inherits"
		case len(doc.LayerOverrides) > 0:
			field = "layerOverrides"
		case len(doc.Overrides) > 0:
			field = "overrides"
		case len(doc.ParameterValues) > 0:
			field = "parameterValues"
		}
		if field != "" {
			return fieldErr([]string{field}, "sceneformat: inherits, overrides, layerOverrides and parameterValues need version 2, not %d", doc.Version)
		}
		return nil
	}
	if doc.Inherits != "" && !validFilePath(doc.Inherits) {
		return fieldErr([]string{"inherits"}, "sceneformat: inherits %q must be a slash-separated path relative to the project root", doc.Inherits)
	}
	if doc.Inherits == "" && (len(doc.Overrides) > 0 || len(doc.LayerOverrides) > 0 || len(doc.ParameterValues) > 0) {
		field := "overrides"
		switch {
		case len(doc.LayerOverrides) > 0:
			field = "layerOverrides"
		case len(doc.ParameterValues) > 0:
			field = "parameterValues"
		}
		return fieldErr([]string{field}, "sceneformat: overrides, layerOverrides and parameterValues require inherits")
	}
	if len(doc.ParameterValues) > 0 {
		for _, name := range slices.Sorted(maps.Keys(doc.ParameterValues)) {
			if strings.TrimSpace(name) == "" {
				return fieldErr([]string{"parameterValues"}, "sceneformat: parameterValues contains an empty parameter name")
			}
		}
	}
	if len(doc.LayerOverrides) > 0 {
		for _, name := range slices.Sorted(maps.Keys(doc.LayerOverrides)) {
			if name == "" {
				return fieldErr([]string{"layerOverrides"}, "sceneformat: layerOverrides contains an empty layer name")
			}
			lp := []string{"layerOverrides", name}
			lo := doc.LayerOverrides[name]
			switch lo.Space {
			case "", SpaceWorld, SpaceScreen:
			default:
				return fieldErr(at(lp, "space"), "sceneformat: layerOverrides %q has invalid space %q (want %q or %q)", name, lo.Space, SpaceWorld, SpaceScreen)
			}
			if err := validateLayerOverrideParallax(doc.Version, lp, fmt.Sprintf("layerOverrides %q", name), lo); err != nil {
				return err
			}
			var loFollowScale float32
			if lo.FollowViewportScale != nil {
				loFollowScale = *lo.FollowViewportScale
			}
			if err := validateLayerCameraControls(lp, fmt.Sprintf("layerOverrides %q", name), lo.LimitBeginX, lo.LimitBeginY, lo.LimitEndX, lo.LimitEndY, loFollowScale); err != nil {
				return err
			}
			if lo.LightMask != nil && doc.Version < 4 {
				return fieldErr(at(lp, "lightMask"), "sceneformat: layerOverrides %q: lightMask needs version 4, not %d", name, doc.Version)
			}
			var loTint string
			if lo.Tint != nil {
				loTint = *lo.Tint
			}
			var loAutoX, loAutoY, loRot float32
			if lo.AutoscrollX != nil {
				loAutoX = *lo.AutoscrollX
			}
			if lo.AutoscrollY != nil {
				loAutoY = *lo.AutoscrollY
			}
			if lo.Rotation != nil {
				loRot = *lo.Rotation
			}
			var loVis []string
			if lo.VisibilityLayers != nil {
				loVis = *lo.VisibilityLayers
			}
			if err := validateLayerAppearance(lp, fmt.Sprintf("layerOverrides %q", name), loTint, lo.Opacity, loAutoX, loAutoY, lo.Scale, loRot, loVis); err != nil {
				return err
			}
			if lo.YSortOrigin != nil && !isFinite(*lo.YSortOrigin) {
				return fieldErr(at(lp, "ySortOrigin"), "sceneformat: layerOverrides %q has non-finite ySortOrigin", name)
			}
			if lo.Tilemap != nil {
				if err := validateTilemap(doc.Version, at(lp, "tilemap"), fmt.Sprintf("layerOverrides %q tilemap", name), lo.Tilemap, true, doc.Tilemaps, false); err != nil {
					return err
				}
			}
		}
	}
	if len(doc.Overrides) == 0 {
		return nil
	}
	return validateOverrides(doc.Version, []string{"overrides"}, "overrides", doc.Overrides)
}

// validateInstance checks the instancing fields version 2 added to an object found at path in the document.
func validateInstance(version int, path []string, layer string, o *ObjectDoc) error {
	if o.Scene == "" && len(o.Overrides) == 0 && len(o.Parameters) == 0 {
		return nil
	}
	where := fmt.Sprintf("layer %q object %q", layer, o.ID)
	if version < 2 {
		field := "scene"
		switch {
		case o.Scene == "" && len(o.Parameters) > 0:
			field = "parameters"
		case o.Scene == "":
			field = "overrides"
		}
		return fieldErr(at(path, field), "sceneformat: %s: scene, parameters and overrides need version 2, not %d", where, version)
	}
	if o.Scene == "" {
		if len(o.Parameters) > 0 {
			return fieldErr(at(path, "parameters"), "sceneformat: %s: parameters require scene", where)
		}
		return fieldErr(at(path, "overrides"), "sceneformat: %s: overrides require scene", where)
	}
	if !validFilePath(o.Scene) {
		return fieldErr(at(path, "scene"), "sceneformat: %s scene %q must be a slash-separated path relative to the project root", where, o.Scene)
	}
	if len(o.Parameters) > 0 {
		for _, name := range slices.Sorted(maps.Keys(o.Parameters)) {
			if strings.TrimSpace(name) == "" {
				return fieldErr(at(path, "parameters"), "sceneformat: %s parameters contains an empty parameter name", where)
			}
		}
	}
	if len(o.Overrides) == 0 {
		return nil
	}
	return validateOverrides(version, at(path, "overrides"), where+" overrides", o.Overrides)
}

// validateOverrides checks every override's values; path leads to the map in the document and where names it in errors.
func validateOverrides(version int, path []string, where string, ovs map[string]ObjectOverride) error {
	if len(ovs) == 0 {
		return nil
	}
	for _, id := range slices.Sorted(maps.Keys(ovs)) {
		if id == "" {
			return fieldErr(path, "sceneformat: %s contains an empty object id", where)
		}
		ov := ovs[id]
		if len(ov.Parameters) > 0 {
			for _, name := range slices.Sorted(maps.Keys(ov.Parameters)) {
				if strings.TrimSpace(name) == "" {
					return fieldErr(at(path, id, "parameters"), "sceneformat: %s %q parameters contains an empty parameter name", where, id)
				}
			}
		}
		op := at(path, id)
		owhere := fmt.Sprintf("%s %q", where, id)
		if version < 4 {
			switch {
			case ov.CastShadow != nil:
				return fieldErr(at(op, "castShadow"), "sceneformat: %s: castShadow needs version 4, not %d", owhere, version)
			case ov.RayVisibility != nil:
				return fieldErr(at(op, "rayVisibility"), "sceneformat: %s: rayVisibility needs version 4, not %d", owhere, version)
			case ov.Holdout != nil:
				return fieldErr(at(op, "holdout"), "sceneformat: %s: holdout needs version 4, not %d", owhere, version)
			case ov.ShadowCatcher != nil:
				return fieldErr(at(op, "shadowCatcher"), "sceneformat: %s: shadowCatcher needs version 4, not %d", owhere, version)
			case ov.ReceiveShadow != nil:
				return fieldErr(at(op, "receiveShadow"), "sceneformat: %s: receiveShadow needs version 4, not %d", owhere, version)
			case ov.LightMask != nil:
				return fieldErr(at(op, "lightMask"), "sceneformat: %s: lightMask needs version 4, not %d", owhere, version)
			case ov.Layers != nil:
				return fieldErr(at(op, "layers"), "sceneformat: %s: layers needs version 4, not %d", owhere, version)
			case ov.VisibilityRange != nil:
				return fieldErr(at(op, "visibilityRange"), "sceneformat: %s: visibilityRange needs version 4, not %d", owhere, version)
			case ov.SkipOcclusion != nil:
				return fieldErr(at(op, "skipOcclusion"), "sceneformat: %s: skipOcclusion needs version 4, not %d", owhere, version)
			case ov.ExtraCullMargin != nil:
				return fieldErr(at(op, "extraCullMargin"), "sceneformat: %s: extraCullMargin needs version 4, not %d", owhere, version)
			case ov.Array != nil:
				return fieldErr(at(op, "array"), "sceneformat: %s: array needs version 4, not %d", owhere, version)
			case ov.MorphWeights != nil:
				return fieldErr(at(op, "morphWeights"), "sceneformat: %s: morphWeights needs version 4, not %d", owhere, version)
			case ov.NodeMasks != nil:
				return fieldErr(at(op, "nodeMasks"), "sceneformat: %s: nodeMasks needs version 4, not %d", owhere, version)
			case ov.Deform != nil:
				return fieldErr(at(op, "deform"), "sceneformat: %s: deform needs version 4, not %d", owhere, version)
			case ov.Subdivide != nil:
				return fieldErr(at(op, "subdivide"), "sceneformat: %s: subdivide needs version 4, not %d", owhere, version)
			case ov.ModelLights != nil:
				return fieldErr(at(op, "modelLights"), "sceneformat: %s: modelLights needs version 4, not %d", owhere, version)
			case ov.ModelLightIntensity != nil:
				return fieldErr(at(op, "modelLightIntensity"), "sceneformat: %s: modelLightIntensity needs version 4, not %d", owhere, version)
			case ov.Skin != nil:
				return fieldErr(at(op, "skin"), "sceneformat: %s: skin needs version 4, not %d", owhere, version)
			case ov.MaterialOverlay != nil:
				return fieldErr(at(op, "materialOverlay"), "sceneformat: %s: materialOverlay needs version 4, not %d", owhere, version)
			case ov.ShaderParams != nil:
				return fieldErr(at(op, "shaderParams"), "sceneformat: %s: shaderParams needs version 4, not %d", owhere, version)
			case ov.GridMapColliders != nil:
				return fieldErr(at(op, "gridMapColliders"), "sceneformat: %s: gridMapColliders needs version 4, not %d", owhere, version)
			}
		}
		var probe ObjectDoc
		ov.applyTo(&probe)
		if err := validateObject(version, op, owhere, &probe); err != nil {
			return err
		}
	}
	return nil
}

// applyTo sets every field of o that ov sets.
func (ov *ObjectOverride) applyTo(o *ObjectDoc) {
	setValue(&o.Name, ov.Name)
	setValue(&o.Prefab, ov.Prefab)
	if ov.Groups != nil {
		if len(*ov.Groups) == 0 {
			o.Groups = nil
		} else {
			o.Groups = slices.Clone(*ov.Groups)
		}
	}
	setValue(&o.X, ov.X)
	setValue(&o.Y, ov.Y)
	setValue(&o.PosZ, ov.PosZ)
	setValue(&o.OriginX, ov.OriginX)
	setValue(&o.OriginY, ov.OriginY)
	setValue(&o.Rotation, ov.Rotation)
	setValue(&o.RotX, ov.RotX)
	setValue(&o.RotY, ov.RotY)
	setValue(&o.RotZ, ov.RotZ)
	setPointer(&o.ScaleX, ov.ScaleX)
	setPointer(&o.ScaleY, ov.ScaleY)
	setPointer(&o.ScaleZ, ov.ScaleZ)
	setValue(&o.SkewX, ov.SkewX)
	setValue(&o.SkewY, ov.SkewY)
	setValue(&o.TopLevel, ov.TopLevel)
	o.Limits = mergeTransformLimitsOverride(o.Limits, ov.Limits)
	setValue(&o.Depth, ov.Depth)
	setValue(&o.Mesh, ov.Mesh)
	if ov.Subdivide != nil {
		if ov.Subdivide.Levels == 0 {
			o.Subdivide = nil
		} else {
			o.Subdivide = &SubdivideDoc{Levels: ov.Subdivide.Levels}
		}
	}
	setValue(&o.Model, ov.Model)
	setValue(&o.ModelNode, ov.ModelNode)
	setValue(&o.ModelMesh, ov.ModelMesh)
	if ov.Array != nil {
		o.Array = clonePtr(ov.Array)
	}
	if ov.MorphWeights != nil {
		if len(*ov.MorphWeights) == 0 {
			o.MorphWeights = nil
		} else {
			o.MorphWeights = maps.Clone(*ov.MorphWeights)
		}
	}
	if ov.NodeMasks != nil {
		if len(*ov.NodeMasks) == 0 {
			o.NodeMasks = nil
		} else {
			o.NodeMasks = cloneNodeMasks(*ov.NodeMasks)
		}
	}
	setValue(&o.ModelLights, ov.ModelLights)
	setPointer(&o.ModelLightIntensity, ov.ModelLightIntensity)
	setValue(&o.GridMap, ov.GridMap)
	setValue(&o.GridMapColliders, ov.GridMapColliders)
	setValue(&o.Terrain, ov.Terrain)
	if ov.Occluder != nil {
		o.Occluder = cloneOccluder(ov.Occluder)
	}
	setValue(&o.CastShadow, ov.CastShadow)
	if ov.RayVisibility != nil {
		o.RayVisibility = ov.RayVisibility.Clone()
	}
	setValue(&o.Holdout, ov.Holdout)
	setValue(&o.ShadowCatcher, ov.ShadowCatcher)
	setPointer(&o.ReceiveShadow, ov.ReceiveShadow)
	setValue(&o.Layers, ov.Layers)
	if ov.VisibilityRange != nil {
		o.VisibilityRange = ov.VisibilityRange.Clone()
	}
	setValue(&o.SkipOcclusion, ov.SkipOcclusion)
	if ov.Deform != nil {
		o.Deform = cloneDeforms(*ov.Deform)
	}
	setValue(&o.ExtraCullMargin, ov.ExtraCullMargin)
	setValue(&o.FlipX, ov.FlipX)
	setValue(&o.FlipY, ov.FlipY)
	setPointer(&o.Alpha, ov.Alpha)
	setValue(&o.Modulate, ov.Modulate)
	setValue(&o.SelfModulate, ov.SelfModulate)
	setPointer(&o.Visible, ov.Visible)
	if ov.VisibilityLayers != nil {
		if len(*ov.VisibilityLayers) == 0 {
			o.VisibilityLayers = nil
		} else {
			o.VisibilityLayers = slices.Clone(*ov.VisibilityLayers)
		}
	}
	setValue(&o.Tint, ov.Tint)
	setPointer(&o.LightMask, ov.LightMask)
	setValue(&o.ClipChildren, ov.ClipChildren)
	if ov.CanvasGroup != nil {
		o.CanvasGroup = ov.CanvasGroup.Clone()
	}
	if ov.BackBufferCopy != nil {
		o.BackBufferCopy = ov.BackBufferCopy.Clone()
	}
	if ov.Graphics2D != nil {
		o.Graphics2D = ov.Graphics2D.Clone()
	}

	setValue(&o.Z, ov.Z)
	setValue(&o.ZAsRelative, ov.ZAsRelative)
	setValue(&o.YSort, ov.YSort)
	setValue(&o.YSortOrigin, ov.YSortOrigin)
	setPointer(&o.Sprite, ov.Sprite)
	setValue(&o.Material, ov.Material)
	setValue(&o.LocalMaterial, ov.LocalMaterial)
	setValue(&o.MaterialOverlay, ov.MaterialOverlay)
	if ov.ShaderParams != nil {
		if ov.ShaderParams.IsEmpty() {
			o.ShaderParams = nil
		} else {
			o.ShaderParams = ov.ShaderParams.Clone()
		}
	}
	setPointer(&o.Particles, ov.Particles)
	if ov.Light != nil {
		o.Light = ov.Light.Clone()
	}
	if ov.Camera != nil {
		o.Camera = ov.Camera.Clone()
	}
	if ov.ReflectionProbe != nil {
		o.ReflectionProbe = ov.ReflectionProbe.Clone()
	}
	if ov.PlanarReflectionProbe != nil {
		o.PlanarReflectionProbe = ov.PlanarReflectionProbe.Clone()
	}
	if ov.LightProbeGrid != nil {
		o.LightProbeGrid = ov.LightProbeGrid.Clone()
	}
	if ov.FogVolume != nil {
		o.FogVolume = ov.FogVolume.Clone()
	}
	if ov.SmokeDomain != nil {
		o.SmokeDomain = ov.SmokeDomain.Clone()
	}
	if ov.LiquidDomain != nil {
		o.LiquidDomain = ov.LiquidDomain.Clone()
	}
	if ov.SoftBody3D != nil {
		o.SoftBody3D = ov.SoftBody3D.Clone()
	}
	if ov.CSG != nil {
		o.CSG = cloneScene3D(ov.CSG)
	}
	if ov.Skin != nil {
		o.Skin = ov.Skin.Clone()
	}
	if ov.Sound != nil {
		o.Sound = ov.Sound.Clone()
	}
	setPointer(&o.SoundZone, ov.SoundZone)
	if ov.SoundPortal != nil {
		o.SoundPortal = ov.SoundPortal.Clone()
	}
	if ov.AcousticMaterial != nil {
		o.AcousticMaterial = ov.AcousticMaterial.Clone()
	}
	setPointer(&o.Lightmap, ov.Lightmap)
	if ov.Decal != nil {
		o.Decal = cloneScene3D(ov.Decal)
	}
	setPointer(&o.Fur, ov.Fur)
	if ov.Particles3D != nil {
		o.Particles3D = cloneScene3D(ov.Particles3D)
	}
	if ov.Label3D != nil {
		o.Label3D = cloneScene3D(ov.Label3D)
	}
	if ov.Sprite3D != nil {
		o.Sprite3D = cloneScene3D(ov.Sprite3D)
	}
	if ov.Path3D != nil {
		o.Path3D = cloneScene3D(ov.Path3D)
	}
	if ov.Script != nil {
		o.Script = ov.Script.Clone()
	}
	o.Components = mergeAnyMap(o.Components, ov.Components)
	o.Properties = mergeAnyMap(o.Properties, ov.Properties)
	o.Parameters = mergeAnyMap(o.Parameters, ov.Parameters)
	setValue(&o.AlwaysLoaded, ov.AlwaysLoaded)
	setValue(&o.Grid, ov.Grid)
	if ov.DataLayers != nil {
		o.DataLayers = slices.Clone(ov.DataLayers)
	}
}

// validateLayerOverrideParallax checks the parallax and repeat fields version 3 added on a LayerOverride at path.
func validateLayerOverrideParallax(version int, path []string, where string, lo LayerOverride) error {
	if version < 3 {
		field := ""
		switch {
		case lo.ParallaxX != nil:
			field = "parallaxX"
		case lo.ParallaxY != nil:
			field = "parallaxY"
		case lo.RepeatX != nil:
			field = "repeatX"
		case lo.RepeatY != nil:
			field = "repeatY"
		case lo.RepeatWidth != nil:
			field = "repeatWidth"
		case lo.RepeatHeight != nil:
			field = "repeatHeight"
		}
		if field != "" {
			return fieldErr(at(path, field), "sceneformat: %s: parallaxX, parallaxY, repeatX, repeatY, repeatWidth and repeatHeight need version 3, not %d", where, version)
		}
		return nil
	}
	var rw, rh float32
	if lo.RepeatWidth != nil {
		rw = *lo.RepeatWidth
	}
	if lo.RepeatHeight != nil {
		rh = *lo.RepeatHeight
	}
	return validateLayerParallax(version, path, where, lo.ParallaxX, lo.ParallaxY, false, false, rw, rh)
}

// applyTo sets every field of l that lo sets.
func (lo *LayerOverride) applyTo(l *LayerDoc) {
	if lo.Space != "" {
		l.Space = lo.Space
	}
	setValue(&l.Order, lo.Order)
	setPointer(&l.Visible, lo.Visible)
	setValue(&l.Tint, lo.Tint)
	setPointer(&l.Opacity, lo.Opacity)
	setPointer(&l.ParallaxX, lo.ParallaxX)
	setPointer(&l.ParallaxY, lo.ParallaxY)
	setValue(&l.AutoscrollX, lo.AutoscrollX)
	setValue(&l.AutoscrollY, lo.AutoscrollY)
	setPointer(&l.Scale, lo.Scale)
	setValue(&l.Rotation, lo.Rotation)
	if lo.VisibilityLayers != nil {
		if len(*lo.VisibilityLayers) == 0 {
			l.VisibilityLayers = nil
		} else {
			l.VisibilityLayers = slices.Clone(*lo.VisibilityLayers)
		}
	}
	setPointer(&l.LightMask, lo.LightMask)
	setValue(&l.RepeatX, lo.RepeatX)
	setValue(&l.RepeatY, lo.RepeatY)
	setValue(&l.RepeatWidth, lo.RepeatWidth)
	setValue(&l.RepeatHeight, lo.RepeatHeight)
	setValue(&l.IgnoreCameraZoom, lo.IgnoreCameraZoom)
	setValue(&l.IgnoreCameraRotation, lo.IgnoreCameraRotation)
	setPointer(&l.LimitBeginX, lo.LimitBeginX)
	setPointer(&l.LimitBeginY, lo.LimitBeginY)
	setPointer(&l.LimitEndX, lo.LimitEndX)
	setPointer(&l.LimitEndY, lo.LimitEndY)
	setValue(&l.FollowViewport, lo.FollowViewport)
	setValue(&l.FollowViewportScale, lo.FollowViewportScale)
	setValue(&l.Isolate, lo.Isolate)
	setValue(&l.CacheAsTexture, lo.CacheAsTexture)
	setValue(&l.YSort, lo.YSort)
	setValue(&l.YSortOrigin, lo.YSortOrigin)
	if lo.Tilemap != nil {
		l.Tilemap = cloneTilemap(lo.Tilemap)
	}
}

func setValue[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

func setPointer[T any](dst **T, v *T) {
	if v != nil {
		c := *v
		*dst = &c
	}
}

// mergeAnyMap returns dst with deep copies of src's entries set over its own, allocating dst when it is nil and src is not empty.
func mergeAnyMap(dst, src map[string]any) map[string]any {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]any, len(src))
	}
	for k, v := range src {
		dst[k] = cloneAny(v)
	}
	return dst
}

// indexObjects records every object of objs and its descendants in byID.
func indexObjects(objs []ObjectDoc, byID map[string]*ObjectDoc) {
	WalkObjects(objs, func(o, _ *ObjectDoc) bool {
		byID[o.ID] = o
		return true
	})
}

func countObjects(objs []ObjectDoc) int {
	n := 0
	WalkObjects(objs, func(_, _ *ObjectDoc) bool {
		n++
		return true
	})
	return n
}

func layerIndex(layers []LayerDoc, name string) int {
	return slices.IndexFunc(layers, func(l LayerDoc) bool { return l.Name == name })
}

func quoteAll(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = fmt.Sprintf("%q", s)
	}
	return out
}

type cloneArena struct {
	f32s    []float32
	f32Pos  int
	bools   []bool
	boolPos int
	strs    []string
	strPos  int
}

func (a *cloneArena) cloneF32(p *float32) *float32 {
	if p == nil {
		return nil
	}
	if a.f32Pos < len(a.f32s) {
		idx := a.f32Pos
		a.f32Pos++
		a.f32s[idx] = *p
		return &a.f32s[idx]
	}
	c := *p
	return &c
}

func (a *cloneArena) cloneBool(p *bool) *bool {
	if p == nil {
		return nil
	}
	if a.boolPos < len(a.bools) {
		idx := a.boolPos
		a.boolPos++
		a.bools[idx] = *p
		return &a.bools[idx]
	}
	c := *p
	return &c
}

func (a *cloneArena) cloneStrings(s []string) []string {
	if s == nil {
		return nil
	}
	n := len(s)
	if n == 0 {
		return []string{}
	}
	if a.strPos+n <= len(a.strs) {
		start := a.strPos
		a.strPos += n
		out := a.strs[start : start+n : start+n]
		copy(out, s)
		return out
	}
	return slices.Clone(s)
}

func countObjectCloneSlots(objs []ObjectDoc, nf32, nbool, nstr *int) {
	for i := range objs {
		o := &objs[i]
		if o.ScaleX != nil {
			*nf32++
		}
		if o.ScaleY != nil {
			*nf32++
		}
		if o.ScaleZ != nil {
			*nf32++
		}
		if o.Alpha != nil {
			*nf32++
		}
		if o.ModelLightIntensity != nil {
			*nf32++
		}
		if o.Visible != nil {
			*nbool++
		}
		if o.ReceiveShadow != nil {
			*nbool++
		}
		*nstr += len(o.Groups) + len(o.VisibilityLayers) + len(o.DataLayers)
		if len(o.Children) > 0 {
			countObjectCloneSlots(o.Children, nf32, nbool, nstr)
		}
	}
}

// Clone returns a deep copy of doc: its camera, tilemaps, layers, objects, overrides, connections and maps are all new, so changing the copy never changes doc.
func (doc *SceneDoc) Clone() *SceneDoc {
	if doc == nil {
		return nil
	}
	var nf32, nbool, nstr int
	for i := range doc.Layers {
		countObjectCloneSlots(doc.Layers[i].Objects, &nf32, &nbool, &nstr)
	}
	var arena cloneArena
	if nf32 > 0 {
		arena.f32s = make([]float32, nf32)
	}
	if nbool > 0 {
		arena.bools = make([]bool, nbool)
	}
	if nstr > 0 {
		arena.strs = make([]string, nstr)
	}
	out := *doc
	out.Lighting2D = doc.Lighting2D.Clone()
	out.Camera = cloneCamera(doc.Camera)
	out.Environment = doc.Environment.Clone()
	out.Render = doc.Render.Clone()
	out.Physics3D = doc.Physics3D.Clone()
	out.Tilemaps = cloneTilemaps(doc.Tilemaps)
	out.Partition = doc.Partition.Clone()
	out.DataLayers = cloneDataLayers(doc.DataLayers)
	if doc.LayerOverrides != nil {
		out.LayerOverrides = make(map[string]LayerOverride, len(doc.LayerOverrides))
		for k, lo := range doc.LayerOverrides {
			c := lo
			c.Order = clonePtr(lo.Order)
			c.Visible = clonePtr(lo.Visible)
			c.Tint = clonePtr(lo.Tint)
			c.Opacity = clonePtr(lo.Opacity)
			c.ParallaxX = clonePtr(lo.ParallaxX)
			c.ParallaxY = clonePtr(lo.ParallaxY)
			c.AutoscrollX = clonePtr(lo.AutoscrollX)
			c.AutoscrollY = clonePtr(lo.AutoscrollY)
			c.Scale = clonePtr(lo.Scale)
			c.Rotation = clonePtr(lo.Rotation)
			c.VisibilityLayers = cloneStringSlicePtr(lo.VisibilityLayers)
			c.LightMask = clonePtr(lo.LightMask)
			c.RepeatX = clonePtr(lo.RepeatX)
			c.RepeatY = clonePtr(lo.RepeatY)
			c.RepeatWidth = clonePtr(lo.RepeatWidth)
			c.RepeatHeight = clonePtr(lo.RepeatHeight)
			c.IgnoreCameraZoom = clonePtr(lo.IgnoreCameraZoom)
			c.IgnoreCameraRotation = clonePtr(lo.IgnoreCameraRotation)
			c.LimitBeginX = clonePtr(lo.LimitBeginX)
			c.LimitBeginY = clonePtr(lo.LimitBeginY)
			c.LimitEndX = clonePtr(lo.LimitEndX)
			c.LimitEndY = clonePtr(lo.LimitEndY)
			c.FollowViewport = clonePtr(lo.FollowViewport)
			c.FollowViewportScale = clonePtr(lo.FollowViewportScale)
			c.Isolate = clonePtr(lo.Isolate)
			c.CacheAsTexture = clonePtr(lo.CacheAsTexture)
			c.YSort = clonePtr(lo.YSort)
			c.YSortOrigin = clonePtr(lo.YSortOrigin)
			c.Tilemap = cloneTilemap(lo.Tilemap)
			out.LayerOverrides[k] = c
		}
	}
	out.Overrides = cloneOverrides(doc.Overrides)
	out.ParameterValues = cloneAnyMap(doc.ParameterValues)
	out.Parameters = cloneSceneParameters(doc.Parameters)
	out.Connections = cloneConnections(doc.Connections)
	if doc.Layers != nil {
		out.Layers = make([]LayerDoc, len(doc.Layers))
		for i := range doc.Layers {
			l := &doc.Layers[i]
			out.Layers[i] = cloneLayerFields(l)
			if l.Objects != nil {
				out.Layers[i].Objects = make([]ObjectDoc, len(l.Objects))
				for j := range l.Objects {
					out.Layers[i].Objects[j] = l.Objects[j].cloneWithArena(&arena)
				}
			}
		}
	}
	return &out
}

// Clone returns a deep copy of o: its children, overrides, sprite, optional values and maps are all new, so changing the copy never changes o.
func (o *ObjectDoc) Clone() ObjectDoc {
	out := cloneObjectFields(o)
	if o.Children != nil {
		out.Children = make([]ObjectDoc, len(o.Children))
		for i := range o.Children {
			out.Children[i] = o.Children[i].Clone()
		}
	}
	return out
}

func (o *ObjectDoc) cloneWithArena(a *cloneArena) ObjectDoc {
	out := cloneObjectFieldsWithArena(o, a)
	if o.Children != nil {
		out.Children = make([]ObjectDoc, len(o.Children))
		for i := range o.Children {
			out.Children[i] = o.Children[i].cloneWithArena(a)
		}
	}
	return out
}

// cloneObjectFields deep copies o's own fields, overrides included, and leaves its children nil.
func cloneObjectFields(o *ObjectDoc) ObjectDoc {
	return cloneObjectFieldsWithArena(o, &cloneArena{})
}

func cloneObjectFieldsWithArena(o *ObjectDoc, a *cloneArena) ObjectDoc {
	out := *o
	out.Array = clonePtr(o.Array)
	out.Groups = a.cloneStrings(o.Groups)
	out.Deform = cloneDeforms(o.Deform)
	out.ScaleX = a.cloneF32(o.ScaleX)
	out.ScaleY = a.cloneF32(o.ScaleY)
	out.ScaleZ = a.cloneF32(o.ScaleZ)
	out.ModelLightIntensity = a.cloneF32(o.ModelLightIntensity)
	out.Limits = cloneTransformLimits(o.Limits)
	out.Alpha = a.cloneF32(o.Alpha)
	out.Visible = a.cloneBool(o.Visible)
	out.ReceiveShadow = a.cloneBool(o.ReceiveShadow)
	out.MorphWeights = maps.Clone(o.MorphWeights)
	out.NodeMasks = cloneNodeMasks(o.NodeMasks)
	out.ShaderParams = o.ShaderParams.Clone()
	out.VisibilityLayers = a.cloneStrings(o.VisibilityLayers)
	out.LightMask = clonePtr(o.LightMask)
	out.CanvasGroup = o.CanvasGroup.Clone()
	out.BackBufferCopy = o.BackBufferCopy.Clone()
	out.Graphics2D = o.Graphics2D.Clone()
	out.Subdivide = clonePtr(o.Subdivide)
	out.Sprite = clonePtr(o.Sprite)
	out.Occluder = cloneOccluder(o.Occluder)
	out.VisibilityRange = o.VisibilityRange.Clone()
	out.RayVisibility = o.RayVisibility.Clone()
	out.Particles = cloneParticles(o.Particles)
	out.Light = o.Light.Clone()
	out.Camera = o.Camera.Clone()
	out.ReflectionProbe = o.ReflectionProbe.Clone()
	out.PlanarReflectionProbe = o.PlanarReflectionProbe.Clone()
	out.LightProbeGrid = o.LightProbeGrid.Clone()
	out.FogVolume = o.FogVolume.Clone()
	out.SmokeDomain = o.SmokeDomain.Clone()
	out.LiquidDomain = o.LiquidDomain.Clone()
	out.SoftBody3D = o.SoftBody3D.Clone()
	out.CSG = cloneScene3D(o.CSG)
	out.Skin = o.Skin.Clone()
	out.Sound = o.Sound.Clone()
	out.SoundZone = clonePtr(o.SoundZone)
	out.SoundPortal = o.SoundPortal.Clone()
	out.AcousticMaterial = o.AcousticMaterial.Clone()
	out.Lightmap = clonePtr(o.Lightmap)
	out.Decal = cloneScene3D(o.Decal)
	out.Fur = clonePtr(o.Fur)
	out.Particles3D = cloneScene3D(o.Particles3D)
	out.Label3D = cloneScene3D(o.Label3D)
	out.Sprite3D = cloneScene3D(o.Sprite3D)
	out.Path3D = cloneScene3D(o.Path3D)
	out.Script = o.Script.Clone()
	out.Components = cloneAnyMap(o.Components)
	out.Properties = cloneAnyMap(o.Properties)
	out.Parameters = cloneAnyMap(o.Parameters)
	out.DataLayers = a.cloneStrings(o.DataLayers)
	out.Overrides = cloneOverrides(o.Overrides)
	out.Children = nil
	return out
}

func cloneOverrides(ovs map[string]ObjectOverride) map[string]ObjectOverride {
	if ovs == nil {
		return nil
	}
	out := make(map[string]ObjectOverride, len(ovs))
	for k, ov := range ovs {
		c := ov
		c.Name = clonePtr(ov.Name)
		c.Prefab = clonePtr(ov.Prefab)
		c.Groups = cloneStringSlicePtr(ov.Groups)
		c.X = clonePtr(ov.X)
		c.Y = clonePtr(ov.Y)
		c.PosZ = clonePtr(ov.PosZ)
		c.OriginX = clonePtr(ov.OriginX)
		c.OriginY = clonePtr(ov.OriginY)
		c.Rotation = clonePtr(ov.Rotation)
		c.RotX = clonePtr(ov.RotX)
		c.RotY = clonePtr(ov.RotY)
		c.RotZ = clonePtr(ov.RotZ)
		c.ScaleX = clonePtr(ov.ScaleX)
		c.ScaleY = clonePtr(ov.ScaleY)
		c.ScaleZ = clonePtr(ov.ScaleZ)
		c.SkewX = clonePtr(ov.SkewX)
		c.SkewY = clonePtr(ov.SkewY)
		c.TopLevel = clonePtr(ov.TopLevel)
		c.Limits = cloneTransformLimits(ov.Limits)
		c.Depth = clonePtr(ov.Depth)
		c.Mesh = clonePtr(ov.Mesh)
		c.Subdivide = clonePtr(ov.Subdivide)
		c.Model = clonePtr(ov.Model)
		c.ModelNode = clonePtr(ov.ModelNode)
		c.ModelMesh = clonePtr(ov.ModelMesh)
		c.Array = clonePtr(ov.Array)
		c.MorphWeights = cloneMorphWeightsPtr(ov.MorphWeights)
		c.NodeMasks = cloneNodeMasksPtr(ov.NodeMasks)
		c.ModelLights = clonePtr(ov.ModelLights)
		c.ModelLightIntensity = clonePtr(ov.ModelLightIntensity)
		c.GridMap = clonePtr(ov.GridMap)
		c.GridMapColliders = clonePtr(ov.GridMapColliders)
		c.Terrain = clonePtr(ov.Terrain)
		c.Occluder = cloneOccluder(ov.Occluder)
		c.CastShadow = clonePtr(ov.CastShadow)
		c.RayVisibility = ov.RayVisibility.Clone()
		c.Holdout = clonePtr(ov.Holdout)
		c.ShadowCatcher = clonePtr(ov.ShadowCatcher)
		c.ReceiveShadow = clonePtr(ov.ReceiveShadow)
		c.Layers = clonePtr(ov.Layers)
		c.VisibilityRange = ov.VisibilityRange.Clone()
		c.SkipOcclusion = clonePtr(ov.SkipOcclusion)
		c.Deform = cloneDeformsPtr(ov.Deform)
		c.ExtraCullMargin = clonePtr(ov.ExtraCullMargin)
		c.FlipX = clonePtr(ov.FlipX)
		c.FlipY = clonePtr(ov.FlipY)
		c.Alpha = clonePtr(ov.Alpha)
		c.Modulate = clonePtr(ov.Modulate)
		c.SelfModulate = clonePtr(ov.SelfModulate)
		c.Visible = clonePtr(ov.Visible)
		c.VisibilityLayers = cloneStringSlicePtr(ov.VisibilityLayers)
		c.Tint = clonePtr(ov.Tint)
		c.LightMask = clonePtr(ov.LightMask)
		c.ClipChildren = clonePtr(ov.ClipChildren)
		c.CanvasGroup = ov.CanvasGroup.Clone()
		c.BackBufferCopy = ov.BackBufferCopy.Clone()
		c.Graphics2D = ov.Graphics2D.Clone()

		c.Z = clonePtr(ov.Z)
		c.ZAsRelative = clonePtr(ov.ZAsRelative)
		c.YSort = clonePtr(ov.YSort)
		c.YSortOrigin = clonePtr(ov.YSortOrigin)
		c.Sprite = clonePtr(ov.Sprite)
		c.Material = clonePtr(ov.Material)
		c.LocalMaterial = clonePtr(ov.LocalMaterial)
		c.MaterialOverlay = clonePtr(ov.MaterialOverlay)
		c.ShaderParams = ov.ShaderParams.Clone()
		c.Particles = cloneParticles(ov.Particles)
		c.Light = ov.Light.Clone()
		c.Camera = ov.Camera.Clone()
		c.ReflectionProbe = ov.ReflectionProbe.Clone()
		c.PlanarReflectionProbe = ov.PlanarReflectionProbe.Clone()
		c.LightProbeGrid = ov.LightProbeGrid.Clone()
		c.FogVolume = ov.FogVolume.Clone()
		c.SmokeDomain = ov.SmokeDomain.Clone()
		c.LiquidDomain = ov.LiquidDomain.Clone()
		c.SoftBody3D = ov.SoftBody3D.Clone()
		c.CSG = cloneScene3D(ov.CSG)
		c.Skin = ov.Skin.Clone()
		c.Sound = ov.Sound.Clone()
		c.SoundZone = clonePtr(ov.SoundZone)
		c.SoundPortal = ov.SoundPortal.Clone()
		c.AcousticMaterial = ov.AcousticMaterial.Clone()
		c.Lightmap = clonePtr(ov.Lightmap)
		c.Decal = cloneScene3D(ov.Decal)
		c.Fur = clonePtr(ov.Fur)
		c.Particles3D = cloneScene3D(ov.Particles3D)
		c.Label3D = cloneScene3D(ov.Label3D)
		c.Sprite3D = cloneScene3D(ov.Sprite3D)
		c.Path3D = cloneScene3D(ov.Path3D)
		c.Script = ov.Script.Clone()
		c.Components = cloneAnyMap(ov.Components)
		c.Properties = cloneAnyMap(ov.Properties)
		c.Parameters = cloneAnyMap(ov.Parameters)
		c.AlwaysLoaded = clonePtr(ov.AlwaysLoaded)
		c.Grid = clonePtr(ov.Grid)
		c.DataLayers = slices.Clone(ov.DataLayers)
		out[k] = c
	}
	return out
}

// cloneLayerFields deep copies l's own fields and leaves its objects nil.
func cloneLayerFields(l *LayerDoc) LayerDoc {
	return LayerDoc{
		Name:                 l.Name,
		Space:                l.Space,
		Order:                l.Order,
		Visible:              clonePtr(l.Visible),
		Tint:                 l.Tint,
		Opacity:              clonePtr(l.Opacity),
		ParallaxX:            clonePtr(l.ParallaxX),
		ParallaxY:            clonePtr(l.ParallaxY),
		AutoscrollX:          l.AutoscrollX,
		AutoscrollY:          l.AutoscrollY,
		Scale:                clonePtr(l.Scale),
		Rotation:             l.Rotation,
		VisibilityLayers:     slices.Clone(l.VisibilityLayers),
		LightMask:            clonePtr(l.LightMask),
		RepeatX:              l.RepeatX,
		RepeatY:              l.RepeatY,
		RepeatWidth:          l.RepeatWidth,
		RepeatHeight:         l.RepeatHeight,
		IgnoreCameraZoom:     l.IgnoreCameraZoom,
		IgnoreCameraRotation: l.IgnoreCameraRotation,
		LimitBeginX:          clonePtr(l.LimitBeginX),
		LimitBeginY:          clonePtr(l.LimitBeginY),
		LimitEndX:            clonePtr(l.LimitEndX),
		LimitEndY:            clonePtr(l.LimitEndY),
		FollowViewport:       l.FollowViewport,
		FollowViewportScale:  l.FollowViewportScale,
		Isolate:              l.Isolate,
		CacheAsTexture:       l.CacheAsTexture,
		YSort:                l.YSort,
		YSortOrigin:          l.YSortOrigin,
		Tilemap:              cloneTilemap(l.Tilemap),
	}
}

func cloneCamera(c *CameraDoc) *CameraDoc {
	return c.Clone()
}

func cloneTilemaps(tms map[string]*TilemapDoc) map[string]*TilemapDoc {
	if tms == nil {
		return nil
	}
	out := make(map[string]*TilemapDoc, len(tms))
	for k, tm := range tms {
		out[k] = cloneTilemap(tm)
	}
	return out
}

func cloneTilemap(tm *TilemapDoc) *TilemapDoc {
	if tm == nil {
		return nil
	}
	out := *tm
	out.Data = slices.Clone(tm.Data)
	if tm.Chunks != nil {
		chunks := *tm.Chunks
		out.Chunks = &chunks
	}
	if tm.TileLayers != nil {
		out.TileLayers = make([]TileLayerDoc, len(tm.TileLayers))
		for i, l := range tm.TileLayers {
			l.Visible = clonePtr(l.Visible)
			l.Opacity = clonePtr(l.Opacity)
			l.Rows = slices.Clone(l.Rows)
			out.TileLayers[i] = l
		}
	}
	return &out
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	c := *p
	return &c
}

func cloneOccluder(o *OccluderDoc) *OccluderDoc {
	if o == nil {
		return nil
	}
	c := *o
	c.Center = clonePtr(o.Center)
	c.Size = clonePtr(o.Size)
	return &c
}

func cloneAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneAny(v)
	}
	return out
}

// cloneAny deep copies the maps and lists YAML decodes into, and returns any other value as it is.
func cloneAny(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneAnyMap(x)
	case map[any]any:
		out := make(map[any]any, len(x))
		for k, e := range x {
			out[k] = cloneAny(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = cloneAny(x[i])
		}
		return out
	case []string:
		return slices.Clone(x)
	case []bool:
		return slices.Clone(x)
	case []float64:
		return slices.Clone(x)
	case []float32:
		return slices.Clone(x)
	case []int:
		return slices.Clone(x)
	case []int64:
		return slices.Clone(x)
	case [][2]float64:
		return slices.Clone(x)
	case [][2]float32:
		return slices.Clone(x)
	case [][]float64:
		out := make([][]float64, len(x))
		for i, s := range x {
			out[i] = slices.Clone(s)
		}
		return out
	case [][]float32:
		out := make([][]float32, len(x))
		for i, s := range x {
			out[i] = slices.Clone(s)
		}
		return out
	case [][][2]float64:
		out := make([][][2]float64, len(x))
		for i, ring := range x {
			out[i] = slices.Clone(ring)
		}
		return out
	case [][][2]float32:
		out := make([][][2]float32, len(x))
		for i, ring := range x {
			out[i] = slices.Clone(ring)
		}
		return out
	case [][][]float64:
		out := make([][][]float64, len(x))
		for i, ring := range x {
			r := make([][]float64, len(ring))
			for j, pt := range ring {
				r[j] = slices.Clone(pt)
			}
			out[i] = r
		}
		return out
	case [][][]float32:
		out := make([][][]float32, len(x))
		for i, ring := range x {
			r := make([][]float32, len(ring))
			for j, pt := range ring {
				r[j] = slices.Clone(pt)
			}
			out[i] = r
		}
		return out
	case [][3]float64:
		return slices.Clone(x)
	case []Point:
		return slices.Clone(x)
	case []PathPoint2D:
		return slices.Clone(x)
	default:
		return v
	}
}
