package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

// InstanceOptions configures BuiltScene.Instantiate and BuiltScene.NewInstancePool.
type InstanceOptions struct {
	// Layer is the name of the layer in BuiltScene to add the instance to; required.
	Layer string
	// Parent is the object ID to parent the instance under; empty adds the instance root to Layer directly.
	// When set, Parent must name a live object on Layer.
	Parent string
	// X and Y are the local position of the instance root (relative to Parent, or Layer when Parent is empty).
	X, Y float32
	// Prefix is the ID prefix for the instance root and its children ("<Prefix>/<childID>").
	// When empty, Instantiate picks "<base>#<n>" unique in the scene, deriving <base> from Source (file base name without .scene.yaml / .yaml), then doc.Name, then "instance".
	Prefix string
	// Source optionally names the source scene file path (such as "prefabs/enemy.scene.yaml"), used to derive the default Prefix base and for cycle detection when resolving nested or recursive instances.
	Source string
	// World optionally spawns ECS entities for the instance root and its descendants into World, parented under Parent's entity when Parent has a live entity in World.
	// When Signals was created by SpawnConnected and World is nil, Signals' world is used automatically.
	World *entities.World
	// Signals optionally registers the instance's objects and wires its connections into Signals in place, keeping pending queued events and once-connection state for other objects intact.
	Signals *Signals
	// Components optionally validates object components and invokes registered ComponentType.Spawn factories when spawning entities into World. When nil and Signals is non-nil, Signals' ComponentRegistry is used.
	Components *ComponentRegistry
	// Scripts optionally binds gameplay script controllers (from ObjectDoc.Script or components.script) to entities spawned into World.
	Scripts ScriptBinder
}

// Instance is one scene instance added to a running BuiltScene by Instantiate or InstancePool.Spawn.
type Instance struct {
	// Prefix is the unique ID prefix assigned to this instance (also equal to Root.ID).
	Prefix string
	// Root is the root BuiltObject of the instance, holding all instanced top-level objects as Children.
	Root *BuiltObject
	// Entities maps each instanced object ID (Root and its descendants) to its spawned entities.Entity when a World was provided, or nil otherwise.
	Entities map[string]entities.Entity
}

// Freed reports whether bo has been removed from its BuiltScene via BuiltScene.Free.
func (bo *BuiltObject) Freed() bool {
	return bo == nil || bo.freed
}

func (s *BuiltScene) beginStep() {
	if s == nil {
		return
	}
	s.stepping++
}

func (s *BuiltScene) endStep() {
	if s == nil || s.stepping <= 0 {
		return
	}
	s.stepping--
	if s.stepping == 0 {
		s.flushPendingFrees()
		s.flushPendingSceneTiles()
		s.compactBehaviors()
		s.compactControllers()
		s.compactMapEvents()
	}
}

func (s *BuiltScene) compactControllers() {
	if s == nil || len(s.controllers) == 0 {
		return
	}
	kept := s.controllers[:0]
	for _, oc := range s.controllers {
		if oc == nil || oc.bo.isDead() {
			continue
		}
		kept = append(kept, oc)
	}
	if len(kept) < len(s.controllers) {
		clear(s.controllers[len(kept):])
		s.controllers = kept
	}
}

func (s *BuiltScene) compactBehaviors() {
	if s == nil || len(s.behaviors) == 0 {
		return
	}
	kept := s.behaviors[:0]
	for _, ob := range s.behaviors {
		if ob == nil || ob.bo.isDead() {
			continue
		}
		kept = append(kept, ob)
	}
	if len(kept) < len(s.behaviors) {
		clear(s.behaviors[len(kept):])
		s.behaviors = kept
	}
}

// Instantiate resolves and validates doc, builds its objects under opts.Layer (optionally parented under opts.Parent) at local position (opts.X, opts.Y), appends them and their prefixed connections to BuiltScene.Doc, and registers them with all active runtime systems (sprites/batches in Z order, emitters, skeletons, materials, 2D/3D physics, 2D lighting, 2D navigation, on-screen notifiers, motion behaviors, optional ECS World entities and ComponentType.Spawn factories, and optional Signals connections).
//
// Nothing in s, s.Doc, opts.World, or opts.Signals changes if validation, resolution, asset loading, component spawning, or connection wiring fails. Cyclic scene references (static or recursive runtime instancing) and nesting deeper than MaxSceneNesting are refused.
func (s *BuiltScene) Instantiate(doc *SceneDoc, resolver AssetResolver, opts InstanceOptions) (*Instance, error) {
	return s.instantiateWithRootTransform(doc, resolver, opts, nil)
}

func (s *BuiltScene) instantiateWithRootTransform(doc *SceneDoc, resolver AssetResolver, opts InstanceOptions, configureRoot func(*ObjectDoc)) (*Instance, error) {
	if s == nil || s.Doc == nil {
		return nil, errors.New("sceneformat: instantiate on nil BuiltScene")
	}
	if doc == nil {
		return nil, errors.New("sceneformat: instantiate nil scene document")
	}
	if opts.Layer == "" {
		return nil, errors.New("sceneformat: instantiate requires a layer name")
	}
	bl := s.Layer(opts.Layer)
	if bl == nil {
		return nil, fmt.Errorf("sceneformat: layer %q not found", opts.Layer)
	}
	if !isFinite(opts.X) || !isFinite(opts.Y) {
		return nil, fmt.Errorf("sceneformat: instantiate position (%v, %v) must be finite", opts.X, opts.Y)
	}

	var parent *BuiltObject
	if opts.Parent != "" {
		parent = s.Objects[opts.Parent]
		if parent.isDead() {
			return nil, fmt.Errorf("sceneformat: parent object %q not found", opts.Parent)
		}
		if parent.Layer != opts.Layer {
			return nil, fmt.Errorf("sceneformat: parent object %q belongs to layer %q, not %q", opts.Parent, parent.Layer, opts.Layer)
		}
		depth := 0
		for cur := parent; cur != nil; cur = cur.Parent {
			depth++
			if depth >= MaxSceneNesting {
				return nil, fmt.Errorf("sceneformat: runtime scene instancing under %q exceeds maximum nesting depth of %d", opts.Parent, MaxSceneNesting)
			}
		}
	}

	world := opts.World
	if opts.Signals != nil && opts.Signals.world != nil {
		if world != nil && world != opts.Signals.world {
			return nil, errors.New("sceneformat: InstanceOptions.World does not match InstanceOptions.Signals' world")
		}
		if world == nil {
			world = opts.Signals.world
		}
	}
	if world != nil && world.Disposed() {
		return nil, fmt.Errorf("sceneformat: instantiate: %w", entities.ErrWorldDisposed)
	}

	// Guard against cyclic or overly deep recursive runtime instancing (for example from ComponentType.Spawn or OnSpawn hooks).
	if s.instantiateDepth >= MaxSceneNesting {
		return nil, fmt.Errorf("sceneformat: runtime scene instancing nests deeper than %d levels", MaxSceneNesting)
	}
	if opts.Source != "" {
		if idx := slices.Index(s.instantiateStack, opts.Source); idx >= 0 {
			chain := append(slices.Clone(s.instantiateStack[idx:]), opts.Source)
			return nil, fmt.Errorf("sceneformat: cyclic runtime scene instancing %s", strings.Join(quoteAll(chain), " -> "))
		}
	}
	if slices.Contains(s.instantiateDocs, doc) {
		name := opts.Source
		if name == "" {
			name = doc.Name
		}
		if name == "" {
			name = "<scene>"
		}
		return nil, fmt.Errorf("sceneformat: cyclic runtime scene instancing of %q", name)
	}

	s.instantiateDepth++
	s.instantiateDocs = append(s.instantiateDocs, doc)
	if opts.Source != "" {
		s.instantiateStack = append(s.instantiateStack, opts.Source)
	}
	defer func() {
		s.instantiateDepth--
		s.instantiateDocs[len(s.instantiateDocs)-1] = nil
		s.instantiateDocs = s.instantiateDocs[:len(s.instantiateDocs)-1]
		if opts.Source != "" {
			s.instantiateStack[len(s.instantiateStack)-1] = ""
			s.instantiateStack = s.instantiateStack[:len(s.instantiateStack)-1]
		}
	}()

	compReg := opts.Components
	if compReg == nil && opts.Signals != nil {
		compReg = opts.Signals.reg
	}

	resolved, err := resolveInstancedDoc(doc, resolver, opts.Source, compReg)
	if err != nil {
		return nil, err
	}

	origIDs := collectDocObjectIDs(resolved)
	if len(s.Objects)+1+len(origIDs) > MaxResolvedObjects {
		return nil, fmt.Errorf("sceneformat: instancing exceeds maximum of %d objects", MaxResolvedObjects)
	}

	prefix, base, counterNext, err := s.chooseInstancePrefix(opts.Prefix, opts.Source, resolved, origIDs, opts.Signals)
	if err != nil {
		return nil, err
	}

	rootDoc, conns := buildPrefixedInstanceDoc(resolved, prefix, opts.X, opts.Y, origIDs, compReg)
	if configureRoot != nil {
		configureRoot(&rootDoc)
	}

	// Build and validate every runtime piece into temporary state before mutating s.
	getters := makeAssetGetters(resolver)
	localObjs := make(map[string]*BuiltObject, 1+len(origIDs))
	var drawables []layerDrawable
	var emitters []*BuiltObject
	var effects []*BuiltObject
	var materialed []*BuiltObject

	rootBO, err := buildSubtreeObject(s, s.visTable, bl, parent, &rootDoc, resolver, getters, localObjs, &drawables, &emitters, &effects, &materialed)
	if err != nil {
		return nil, locateObjectField(err, func(id string) []string {
			orig, ok := strings.CutPrefix(id, prefix+"/")
			if !ok {
				return nil
			}
			return docObjectPath(resolved, -1, orig)
		})
	}

	// Validate and pre-extract 2D lights & occluders (visible world-space layers only).
	type stagedLight struct {
		id    string
		light *lights2d.Light
	}
	type stagedDirLight struct {
		id    string
		light *lights2d.DirectionalLight
	}
	type stagedOcc struct {
		id   string
		occs []lights2d.Occluder
	}
	var stagedLights []stagedLight
	var stagedDirLights []stagedDirLight
	var stagedOccs []stagedOcc
	var stagedNavObs []stagedNavObstacle2D
	ir, _ := resolver.(ImageResolver)
	if ir == nil {
		ir, _ = s.lightResolver.(ImageResolver)
	}
	hasNav := false
	if bl.Visible && bl.Space == SpaceWorld {
		var checkVis func(bo *BuiltObject) error
		checkVis = func(bo *BuiltObject) error {
			if _, hasLight := bo.Doc.Components[Light2DComponentName]; hasLight {
				l, dl, _, err := ExtractLight2DWithResolver(bo.Doc, &bo.World, ir)
				if err != nil {
					return err
				}
				if l != nil {
					stagedLights = append(stagedLights, stagedLight{id: bo.ID, light: l})
				}
				if dl != nil {
					stagedDirLights = append(stagedDirLights, stagedDirLight{id: bo.ID, light: dl})
				}
			}
			if _, hasOcc := bo.Doc.Components[Occluder2DComponentName]; hasOcc {
				occ, ok, err := ExtractOccluder2D(bo.Doc, &bo.World)
				if err != nil {
					return err
				}
				if ok && occ.Enabled && occ.LightMask != 0 {
					if occs := occludersFromDebug(occ, s, bl); len(occs) > 0 {
						stagedOccs = append(stagedOccs, stagedOcc{id: bo.ID, occs: occs})
					}
				}
			}
			if _, hasNavReg := bo.Doc.Components[NavRegion2DComponentName]; hasNavReg {
				if _, ok, err := ExtractNavRegion2D(bo.Doc, &bo.World); err != nil {
					return err
				} else if ok {
					hasNav = true
				}
			}
			if rawLink, hasLink := bo.Doc.Components[NavLinkComponentName]; hasLink {
				if _, err := decodeNavLink(bo.ID, rawLink); err != nil {
					return err
				}
				hasNav = true
			}
			if _, hasObs := bo.Doc.Components[NavObstacle2DComponentName]; hasObs {
				obsDbg, ok, err := ExtractNavObstacle2D(bo.Doc, &bo.World)
				if err != nil {
					return err
				}
				if ok && obsDbg.Enabled && bo.Active() && obsDbg.ValidObstacle {
					stagedNavObs = append(stagedNavObs, stagedNavObstacle2D{id: bo.ID, obs: obsDbg.Obstacle})
				}
			}
			for _, c := range bo.Children {
				if err := checkVis(c); err != nil {
					return err
				}
			}
			return nil
		}
		if err := checkVis(rootBO); err != nil {
			return nil, err
		}
	}

	// Validate and pre-build on_screen notifiers.
	var notifiers []*ScreenNotifier
	var buildNotifiers func(bo *BuiltObject) error
	buildNotifiers = func(bo *BuiltObject) error {
		if raw, has := bo.Doc.Components[OnScreenComponentName]; has {
			d, err := decodeOnScreen(bo.ID, raw)
			if err != nil {
				return err
			}
			notifiers = append(notifiers, newScreenNotifier(s, bo, d))
		}
		for _, c := range bo.Children {
			if err := buildNotifiers(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := buildNotifiers(rootBO); err != nil {
		return nil, err
	}

	// Validate and pre-build remote_transform2d components.
	remoteTransforms, err := extractSubtreeRemoteTransforms2D(rootBO)
	if err != nil {
		return nil, err
	}

	// Validate and pre-build motion behaviors.
	var behaviors []*objectBehaviors
	var buildBehaviors func(bo *BuiltObject) error
	buildBehaviors = func(bo *BuiltObject) error {
		ob, err := extractObjectBehaviors(bo)
		if err != nil {
			return err
		}
		if ob != nil {
			behaviors = append(behaviors, ob)
		}
		for _, c := range bo.Children {
			if err := buildBehaviors(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := buildBehaviors(rootBO); err != nil {
		return nil, err
	}

	// Validate and pre-build 2D sound emitters and audio listeners.
	soundEmitters, err := extractSubtreeSoundEmitters2D(bl.Name, []*BuiltObject{rootBO}, resolver, false)
	if err != nil {
		return nil, err
	}
	audioListeners2D, err := extractSubtreeAudioListeners2D(bl.Name, []*BuiltObject{rootBO}, false)
	if err != nil {
		return nil, err
	}

	// Validate and pre-build input-driven controllers.
	var controllers []*objectControllers
	var buildControllers func(bo *BuiltObject) error
	buildControllers = func(bo *BuiltObject) error {
		oc, err := extractObjectControllers(s, bo, resolver)
		if err != nil {
			return err
		}
		if oc != nil {
			controllers = append(controllers, oc)
		}
		for _, c := range bo.Children {
			if err := buildControllers(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := buildControllers(rootBO); err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) && ce.Object != "" {
			if orig, ok := strings.CutPrefix(ce.Object, prefix+"/"); ok {
				if p := docObjectPath(resolved, -1, orig); len(p) > 0 {
					p = append(p, "components")
					if ce.Component != "" {
						p = append(p, ce.Component)
					}
					if ce.Field != "" {
						p = append(p, ce.Field)
					}
					return nil, &FieldError{Path: p, Err: err}
				}
			}
		}
		return nil, err
	}
	// Validate and pre-build map_event components.
	var mapEvents []*mapEventRuntime
	var buildMapEvents func(bo *BuiltObject) error
	buildMapEvents = func(bo *BuiltObject) error {
		me, has, err := buildMapEventForObject(s, bo, resolver)
		if err != nil {
			return err
		}
		if has {
			mapEvents = append(mapEvents, me)
		}
		for _, c := range bo.Children {
			if err := buildMapEvents(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := buildMapEvents(rootBO); err != nil {
		return nil, err
	}
	// Pre-plan ECS component spawns.
	var compPlan map[string][]resolvedSpawn
	if world != nil && compReg != nil {
		validIDs := make(map[string]struct{}, len(s.Objects)+len(localObjs))
		for id := range s.Objects {
			validIDs[id] = struct{}{}
		}
		for id := range localObjs {
			validIDs[id] = struct{}{}
		}
		compPlan, err = planObjectComponentSpawns(&rootDoc, compReg, validIDs)
		if err != nil {
			return nil, err
		}
	}

	// Pre-plan Signals additions without mutating opts.Signals.
	var sigPlan *signalsAddPlan
	if opts.Signals != nil {
		sigPlan, err = opts.Signals.planAdd([]*ObjectDoc{&rootDoc}, conns)
		if err != nil {
			return nil, err
		}
	}

	// Register physics (rolls itself back cleanly on error before anything else mutates).
	var parentWorld3D math3d.Transform
	if parent != nil {
		parentWorld3D = builtObjectWorldTransform3D(parent)
	} else {
		parentWorld3D = math3d.TransformIdentity()
	}
	if s.Physics != nil {
		if err := s.Physics.addSubtree(rootBO, parentWorld3D, resolver); err != nil {
			return nil, err
		}
	}

	rollbackPhysics := func() {
		if s.Physics == nil {
			return
		}
		for id := range localObjs {
			s.Physics.removeObject2D(id)
			s.Physics.removeObject3D(id)
		}
	}

	// Spawn ECS entities (rolls back created entities and physics on error).
	var spawned map[string]entities.Entity
	if world != nil {
		parentEntity := entities.Zero
		if parent != nil {
			parentEntity = s.findEntity(parent.ID, world, opts.Signals)
		}
		fallbackEntity := func(id string) (entities.Entity, string) {
			e := s.findEntity(id, world, opts.Signals)
			if e == entities.Zero {
				return entities.Zero, ""
			}
			layer := ""
			if bo := s.Objects[id]; bo != nil {
				layer = bo.Layer
			}
			return e, layer
		}
		spawned, err = spawnSubtreeEntities(rootBO, bl, world, parentEntity, compPlan, fallbackEntity, opts.Scripts)
		if err != nil {
			rollbackPhysics()
			return nil, err
		}
	}

	// Commit everything to BuiltScene.Doc and BuiltScene runtime tables.
	// Track opts.Signals BEFORE appending/rebinding so sibling *ObjectDoc pointers inside opts.Signals are updated if backing slices reallocate.
	if opts.Signals != nil {
		s.trackSignals(opts.Signals)
	}
	if opts.Prefix == "" {
		if s.prefixCounters == nil {
			s.prefixCounters = make(map[string]int)
		}
		s.prefixCounters[base] = counterNext
	}

	if parent != nil {
		parent.Doc.Children = append(parent.Doc.Children, rootDoc)
		parent.Children = append(parent.Children, rootBO)
		s.rebindSliceDocs(parent.Children, parent.Doc.Children)
	} else {
		bl.Doc.Objects = append(bl.Doc.Objects, rootDoc)
		bl.Objects = append(bl.Objects, rootBO)
		s.rebindSliceDocs(bl.Objects, bl.Doc.Objects)
	}
	if len(conns) > 0 {
		s.Doc.Connections = append(s.Doc.Connections, conns...)
	}

	for id, bo := range localObjs {
		s.Objects[id] = bo
		if world != nil {
			e := spawned[id]
			bo.world = world
			bo.entity = e
			if s.entityByObj == nil {
				s.entityByObj = make(map[string]entities.Entity)
			}
			s.entityByObj[id] = e
		}
		if opts.Signals != nil {
			bo.signals = opts.Signals
		}
	}
	var addGroupsWalk func(bo *BuiltObject)
	addGroupsWalk = func(bo *BuiltObject) {
		s.addObjectGroups(bo)
		for _, ch := range bo.Children {
			addGroupsWalk(ch)
		}
	}
	addGroupsWalk(rootBO)

	if len(emitters) > 0 {
		bl.Emitters = append(bl.Emitters, emitters...)
	}
	s.registerEffects(bl, effects)
	if len(materialed) > 0 {
		s.materialed = append(s.materialed, materialed...)
	}
	if clipOwner := parent.enclosingClipChildren(); clipOwner != nil {
		for _, dr := range drawables {
			clipOwner.insertClipChildDrawable(dr)
		}
		if cgOwner := parent.enclosingCanvasGroup(); cgOwner != nil {
			cgOwner.InvalidateCache()
		}
		bl.InvalidateCache()
	} else if cgOwner := parent.enclosingCanvasGroup(); cgOwner != nil {
		for _, dr := range drawables {
			cgOwner.insertCanvasGroupDrawable(dr)
		}
		cgOwner.InvalidateCache()
	} else {
		for _, dr := range drawables {
			bl.insertDrawable(dr)
		}
		bl.InvalidateCache()
	}
	bl.appendSubtreeSkeletons(rootBO)

	if len(notifiers) > 0 {
		if s.notifierByObject == nil {
			s.notifierByObject = make(map[*BuiltObject]*ScreenNotifier, len(notifiers))
		}
		for _, n := range notifiers {
			s.Notifiers = append(s.Notifiers, n)
			s.notifierByObject[n.Object] = n
		}
	}
	if len(remoteTransforms) > 0 {
		if s.remoteTransformByObject == nil {
			s.remoteTransformByObject = make(map[*BuiltObject]*BuiltRemoteTransform2D, len(remoteTransforms))
		}
		for _, rt := range remoteTransforms {
			s.RemoteTransforms2D = append(s.RemoteTransforms2D, rt)
			s.remoteTransformByObject[rt.Object] = rt
		}
		s.syncSubtreeRemoteTransforms2D(rootBO)
	}

	if len(behaviors) > 0 {
		if s.behaviorByID == nil {
			s.behaviorByID = make(map[string]*objectBehaviors, len(behaviors))
		}
		for _, ob := range behaviors {
			s.behaviors = append(s.behaviors, ob)
			s.behaviorByID[ob.bo.ID] = ob
		}
	}

	if len(soundEmitters) > 0 {
		for _, em := range soundEmitters {
			em.Object.SoundEmitter = em
		}
		s.SoundEmitters = append(s.SoundEmitters, soundEmitters...)
	}
	if len(audioListeners2D) > 0 {
		for _, al := range audioListeners2D {
			al.Object.AudioListener2D = al
		}
		s.AudioListeners2D = append(s.AudioListeners2D, audioListeners2D...)
	}

	if len(controllers) > 0 {
		if s.controllerByID == nil {
			s.controllerByID = make(map[string]*objectControllers, len(controllers))
		}
		for _, oc := range controllers {
			s.controllers = append(s.controllers, oc)
			s.controllerByID[oc.bo.ID] = oc
		}
	}
	if len(mapEvents) > 0 {
		if s.mapEventByID == nil {
			s.mapEventByID = make(map[string]*mapEventRuntime, len(mapEvents))
		}
		for _, me := range mapEvents {
			s.mapEvents = append(s.mapEvents, me)
			s.mapEventByID[me.bo.ID] = me
		}
	}
	for _, sl := range stagedLights {
		s.registerLight2D(sl.id, sl.light)
	}
	for _, sdl := range stagedDirLights {
		s.registerDirectionalLight2D(sdl.id, sdl.light)
	}
	for _, so := range stagedOccs {
		s.registerOccluders2D(so.id, so.occs)
	}
	if hasNav {
		_ = s.SyncNavMesh2D()
	} else if len(stagedNavObs) > 0 {
		s.registerNavObstacles2D(stagedNavObs)
	}

	if opts.Signals != nil {
		// Rebind plan object pointers to the live ObjectDocs inside s.Doc before committing.
		for i, o := range sigPlan.objects {
			if bo := localObjs[o.ID]; bo != nil {
				sigPlan.objects[i] = bo.Doc
			}
		}
		for _, b := range sigPlan.bindings {
			if bo := localObjs[b.source.ID]; bo != nil {
				b.source = bo.Doc
			}
			if b.target != nil {
				if bo := localObjs[b.target.ID]; bo != nil {
					b.target = bo.Doc
				}
			}
		}
		opts.Signals.commitAdd(sigPlan, spawned)
	}

	return &Instance{
		Prefix:   prefix,
		Root:     rootBO,
		Entities: spawned,
	}, nil
}

// Free removes the built object with ID id and all of its descendants from s (and from s.Doc) so they are no longer drawn, updated, stepped, lit, navigated, or queried in physics, unwires their connections from Signals, and destroys any live ECS entities spawned for them.
//
// When called during BuiltScene.Update, BuiltScene.Step, or PhysicsScene.Step, Free marks the object and its descendants as pending-free so they stop stepping immediately and defers structural teardown to the end of the step. Free is idempotent and returns false when s is nil or has no live object with ID id.
func (s *BuiltScene) Free(id string) bool {
	if s == nil || id == "" {
		return false
	}
	bo := s.Objects[id]
	if bo.isDead() {
		return false
	}
	if s.stepping > 0 {
		markPendingFree(bo)
		s.pendingFrees = append(s.pendingFrees, id)
		return true
	}
	return s.freeNow(id)
}

// QueueFree marks object id and its descendants as pending-free and schedules them for teardown on the next FlushFree (or at the end of the current/next Update, Step, or PhysicsScene.Step). It is idempotent and returns false when s has no live object with ID id.
func (s *BuiltScene) QueueFree(id string) bool {
	if s == nil || id == "" {
		return false
	}
	bo := s.Objects[id]
	if bo.isDead() {
		return false
	}
	markPendingFree(bo)
	s.pendingFrees = append(s.pendingFrees, id)
	return true
}

// FlushFree tears down every object queued by QueueFree or deferred Free calls and returns how many queued roots were freed. Calling FlushFree while an Update, Step, or PhysicsScene.Step is active returns 0; those frees flush automatically when the step finishes.
func (s *BuiltScene) FlushFree() int {
	if s == nil || s.stepping > 0 || s.flushingFrees || len(s.pendingFrees) == 0 {
		return 0
	}
	return s.flushPendingFrees()
}

func markPendingFree(bo *BuiltObject) {
	if bo == nil || bo.pendingFree {
		return
	}
	bo.pendingFree = true
	for _, c := range bo.Children {
		markPendingFree(c)
	}
}

func markFreeing(bo *BuiltObject) {
	if bo == nil || bo.freeing {
		return
	}
	bo.freeing = true
	for _, c := range bo.Children {
		markFreeing(c)
	}
}

func (s *BuiltScene) flushPendingFrees() int {
	if s == nil || s.flushingFrees || len(s.pendingFrees) == 0 {
		return 0
	}
	s.flushingFrees = true
	defer func() {
		clear(s.pendingFrees)
		s.pendingFrees = s.pendingFrees[:0]
		s.flushingFrees = false
	}()
	freed := 0
	for head := 0; head < len(s.pendingFrees); head++ {
		id := s.pendingFrees[head]
		s.pendingFrees[head] = ""
		if s.freeNow(id) {
			freed++
		}
	}
	return freed
}

func (s *BuiltScene) freeNow(id string) bool {
	bo := s.Objects[id]
	if bo == nil || bo.freed || bo.freeing {
		return false
	}
	markFreeing(bo)
	layer := s.Layer(bo.Layer)
	poolSlot := bo.poolSlot
	parent := bo.Parent

	// Check whether any object in the subtree carries navregion2d or nav_link on a visible world layer.
	hasNav := false
	if layer != nil && layer.Visible && layer.Space == SpaceWorld {
		hasNav = subtreeHasNav2D(bo)
	}

	// Detach top-level root from parent/layer objects & Doc slice FIRST (before recursive teardown clears Children).
	if parent != nil {
		idx := indexOfBuiltObject(parent.Children, bo)
		if idx >= 0 {
			copy(parent.Children[idx:], parent.Children[idx+1:])
			parent.Children[len(parent.Children)-1] = nil
			parent.Children = parent.Children[:len(parent.Children)-1]
			if parent.Doc != nil && idx < len(parent.Doc.Children) {
				copy(parent.Doc.Children[idx:], parent.Doc.Children[idx+1:])
				parent.Doc.Children[len(parent.Doc.Children)-1] = ObjectDoc{}
				parent.Doc.Children = parent.Doc.Children[:len(parent.Doc.Children)-1]
				s.rebindSliceDocs(parent.Children[idx:], parent.Doc.Children[idx:])
			}
		}
		bo.Parent = nil
	} else if layer != nil {
		idx := indexOfBuiltObject(layer.Objects, bo)
		if idx >= 0 {
			copy(layer.Objects[idx:], layer.Objects[idx+1:])
			layer.Objects[len(layer.Objects)-1] = nil
			layer.Objects = layer.Objects[:len(layer.Objects)-1]
			if layer.Doc != nil && idx < len(layer.Doc.Objects) {
				copy(layer.Doc.Objects[idx:], layer.Doc.Objects[idx+1:])
				layer.Doc.Objects[len(layer.Doc.Objects)-1] = ObjectDoc{}
				layer.Doc.Objects = layer.Doc.Objects[:len(layer.Doc.Objects)-1]
				s.rebindSliceDocs(layer.Objects[idx:], layer.Doc.Objects[idx:])
			}
		}
	}

	// Tear down descendants bottom-up (children before parent) so entity destruction hooks run child-first.
	if !hasNav && s.TiledNavMesh2D != nil && len(s.navObstacles2D) > 0 && s.hasTrackedOrAuthoredNavObstacle2D(bo) {
		s.TiledNavMesh2D.Batch(func() {
			s.teardownSubtree(bo, layer, poolSlot != nil)
		})
	} else {
		s.teardownSubtree(bo, layer, poolSlot != nil)
	}

	if hasNav {
		_ = s.SyncNavMesh2D()
	}
	if poolSlot != nil {
		poolSlot.pool.returnSlot(poolSlot)
	}
	return true
}

func subtreeHasNav2D(bo *BuiltObject) bool {
	if bo == nil {
		return false
	}
	if bo.Doc != nil && len(bo.Doc.Components) > 0 {
		if _, ok := bo.Doc.Components[NavRegion2DComponentName]; ok {
			return true
		}
		if _, ok := bo.Doc.Components[NavLinkComponentName]; ok {
			return true
		}
	}
	for _, c := range bo.Children {
		if subtreeHasNav2D(c) {
			return true
		}
	}
	return false
}

func (s *BuiltScene) teardownSubtree(bo *BuiltObject, layer *BuiltLayer, keepChildrenSlice bool) {
	if bo == nil || bo.freed {
		return
	}
	// Children first (reverse order for deterministic bottom-up cleanup).
	for i := len(bo.Children) - 1; i >= 0; i-- {
		child := bo.Children[i]
		s.teardownSubtree(child, layer, keepChildrenSlice)
		if !keepChildrenSlice {
			bo.Children[i] = nil
		}
	}
	if !keepChildrenSlice {
		bo.Children = bo.Children[:0]
	}

	id := bo.ID
	bo.freed = true
	bo.pendingFree = false
	bo.freeing = false
	delete(s.Objects, id)
	s.removeObjectGroups(bo)

	if layer != nil {
		layer.removeObjectDrawables(bo)
	}

	s.materialed = removeBuiltObjectCompact(s.materialed, bo)

	s.clearOnScreenPhysicsForObject(bo)
	if n := s.notifierByObject[bo]; n != nil {
		delete(s.notifierByObject, bo)
		s.Notifiers = removeNotifierCompact(s.Notifiers, n)
		if n.PausePhysics {
			s.syncOnScreenPhysics()
		}
	}
	if rt := s.remoteTransformByObject[bo]; rt != nil {
		delete(s.remoteTransformByObject, bo)
		s.RemoteTransforms2D = removeRemoteTransformCompact(s.RemoteTransforms2D, rt)
	}

	if ob := s.behaviorByID[id]; ob != nil {
		delete(s.behaviorByID, id)
		if s.stepping == 0 {
			s.behaviors = removeBehaviorCompact(s.behaviors, ob)
		}
	}

	if oc := s.controllerByID[id]; oc != nil {
		if oc.hasPathAgent {
			s.detachPathAgentFromCrowd(&oc.pathAgent)
			if oc.pathAgent.agent != nil {
				oc.pathAgent.agent.Close()
				oc.pathAgent.agent = nil
			}
			if oc.pathAgent.agent3D != nil {
				oc.pathAgent.agent3D.Close()
				oc.pathAgent.agent3D = nil
			}
		}
		delete(s.controllerByID, id)
		if s.stepping == 0 {
			s.controllers = removeControllerCompact(s.controllers, oc)
		}
	}
	s.removeMapEventObject(id)

	delete(s.animators, id)
	delete(s.Paths2D, id)
	delete(s.pathFollowerByID, id)

	if s.Physics != nil {
		s.Physics.removeObject2D(id)
		s.Physics.removeObject3D(id)
	}

	s.removeObjectLights2D(id)
	s.removeNavObstacle2D(id)
	s.removeSoundEmitter(bo)
	s.removeAudioListener2D(bo)

	// Remove any connections referencing id from s.Doc.Connections in place.
	if s.Doc != nil && len(s.Doc.Connections) > 0 {
		conns := s.Doc.Connections
		kept := conns[:0]
		for i := range conns {
			if conns[i].From == id || conns[i].To == id {
				continue
			}
			kept = append(kept, conns[i])
		}
		if len(kept) < len(conns) {
			clear(conns[len(kept):])
			s.Doc.Connections = kept
		}
	}

	// Destroy ECS entity (capture before Signals.Remove clears entityOf).
	entWorld := bo.world
	ent := bo.entity
	if ent == entities.Zero {
		if sig := s.Signals; sig != nil && sig.world != nil {
			if e, ok := sig.Entity(id); ok {
				entWorld = sig.world
				ent = e
			}
		}
		if ent == entities.Zero {
			if sig := s.ScreenSignals; sig != nil && sig.world != nil {
				if e, ok := sig.Entity(id); ok {
					entWorld = sig.world
					ent = e
				}
			}
		}
		if ent == entities.Zero {
			for _, sig := range s.boundSignals {
				if sig != nil && sig.world != nil {
					if e, ok := sig.Entity(id); ok {
						entWorld = sig.world
						ent = e
						break
					}
				}
			}
		}
	}

	// Unwire from all Signals instances tracking this object.
	if bo.signals != nil {
		bo.signals.Remove(id)
	}
	if s.Signals != nil && s.Signals != bo.signals {
		s.Signals.Remove(id)
	}
	if s.ScreenSignals != nil && s.ScreenSignals != bo.signals && s.ScreenSignals != s.Signals {
		s.ScreenSignals.Remove(id)
	}
	for _, sig := range s.boundSignals {
		if sig != nil && sig != bo.signals && sig != s.Signals && sig != s.ScreenSignals {
			sig.Remove(id)
		}
	}

	delete(s.entityByObj, id)
	entScripts := bo.scripts
	bo.scripts = nil
	bo.entity = entities.Zero
	if !keepChildrenSlice {
		bo.world = nil
		bo.signals = nil
	}

	if entScripts != nil && entWorld != nil && ent != entities.Zero {
		entScripts.UnbindEntityScript(entWorld, ent)
	}
	if entWorld != nil && ent != entities.Zero && entWorld.Alive(ent) {
		entWorld.Destroy(ent)
	}
}

func (s *BuiltScene) trackSignals(sig *Signals) {
	if s == nil || sig == nil {
		return
	}
	if sig == s.Signals || sig == s.ScreenSignals {
		return
	}
	if slices.Contains(s.boundSignals, sig) {
		return
	}
	s.boundSignals = append(s.boundSignals, sig)
}

func (s *BuiltScene) rebindSliceDocs(bos []*BuiltObject, docs []ObjectDoc) {
	n := min(len(bos), len(docs))
	for i := 0; i < n; i++ {
		s.rebindSubtreeDoc(bos[i], &docs[i])
	}
}

func (s *BuiltScene) rebindSubtreeDoc(bo *BuiltObject, doc *ObjectDoc) {
	if bo == nil || doc == nil {
		return
	}
	if bo.Doc != doc {
		bo.Doc = doc
		s.rebindSignalDoc(bo.ID, doc)
	}
	if len(bo.Children) > 0 && len(doc.Children) == len(bo.Children) {
		for i, child := range bo.Children {
			s.rebindSubtreeDoc(child, &doc.Children[i])
		}
	}
}

func (s *BuiltScene) rebindSignalDoc(id string, doc *ObjectDoc) {
	if s.Signals != nil {
		s.Signals.rebindDoc(id, doc)
	}
	if s.ScreenSignals != nil && s.ScreenSignals != s.Signals {
		s.ScreenSignals.rebindDoc(id, doc)
	}
	for _, sig := range s.boundSignals {
		if sig != nil && sig != s.Signals && sig != s.ScreenSignals {
			sig.rebindDoc(id, doc)
		}
	}
}

func (s *BuiltScene) findEntity(objectID string, world *entities.World, sig *Signals) entities.Entity {
	if world == nil || objectID == "" {
		return entities.Zero
	}
	if s.entityByObj != nil {
		if e, ok := s.entityByObj[objectID]; ok && world.Alive(e) {
			return e
		}
	}
	for _, candidate := range []*Signals{sig, s.Signals, s.ScreenSignals} {
		if candidate != nil && candidate.world == world {
			if e, ok := candidate.Entity(objectID); ok && world.Alive(e) {
				return e
			}
		}
	}
	// Fallback: look up by ObjectRef component in world (e.g. when SpawnEntities was called directly).
	var found entities.Entity
	entities.Each1(world, func(e entities.Entity, ref *ObjectRef) bool {
		if ref.ID == objectID {
			found = e
			return false
		}
		return true
	})
	if found != entities.Zero {
		if s.entityByObj == nil {
			s.entityByObj = make(map[string]entities.Entity)
		}
		s.entityByObj[objectID] = found
	}
	return found
}

// --- BuiltLayer Z-order drawable insertion, removal, and batch pooling ---

func (l *BuiltLayer) popBatch(atlas *sprite.Atlas) *sprite.Batch {
	if n := len(l.batchPool); n > 0 {
		b := l.batchPool[n-1]
		l.batchPool[n-1] = nil
		l.batchPool = l.batchPool[:n-1]
		b.Atlas = atlas
		b.Sprites = b.Sprites[:0]
		return b
	}
	return &sprite.Batch{Atlas: atlas}
}

func (l *BuiltLayer) putBatch(b *sprite.Batch) {
	if b == nil {
		return
	}
	clear(b.Sprites)
	b.Sprites = b.Sprites[:0]
	b.Atlas = nil
	l.batchPool = append(l.batchPool, b)
}

func (l *BuiltLayer) insertDrawable(dr layerDrawable) {
	n := len(l.drawables)
	if n == 0 || dr.z >= l.drawables[n-1].z {
		l.drawables = append(l.drawables, dr)
		if !dr.owner().Active() {
			return
		}
		if dr.emitter != nil {
			l.drawItems = append(l.drawItems, layerDrawItem{emitter: dr.emitter})
			return
		}
		if dr.effect != nil {
			l.drawItems = append(l.drawItems, layerDrawItem{effect: dr.effect, effectSlot: dr.effectSlot})
			return
		}
		if dr.skel != nil {
			l.Skeletons = append(l.Skeletons, dr.skel)
			l.drawItems = append(l.drawItems, layerDrawItem{skel: dr.skel})
			return
		}
		if dr.poly != nil {
			l.Polygons = append(l.Polygons, dr.poly)
			l.drawItems = append(l.drawItems, layerDrawItem{poly: dr.poly})
			return
		}
		if dr.line != nil {
			l.Lines = append(l.Lines, dr.line)
			l.drawItems = append(l.drawItems, layerDrawItem{line: dr.line})
			return
		}
		if dr.tiling != nil {
			l.TilingSprites = append(l.TilingSprites, dr.tiling)
			l.drawItems = append(l.drawItems, layerDrawItem{tiling: dr.tiling})
			return
		}
		if dr.nineSlice != nil {
			l.NineSlices = append(l.NineSlices, dr.nineSlice)
			l.drawItems = append(l.drawItems, layerDrawItem{nineSlice: dr.nineSlice})
			return
		}
		if dr.graphics != nil {
			l.Graphics = append(l.Graphics, dr.graphics)
			l.drawItems = append(l.drawItems, layerDrawItem{graphics: dr.graphics})
			return
		}
		if dr.clipChildren != nil {
			l.drawItems = append(l.drawItems, layerDrawItem{clipChildren: dr.clipChildren})
			return
		}
		if dr.canvasGroup != nil {
			l.drawItems = append(l.drawItems, layerDrawItem{canvasGroup: dr.canvasGroup})
			return
		}
		if dr.backBuffer != nil {
			l.drawItems = append(l.drawItems, layerDrawItem{backBuffer: dr.backBuffer})
			return
		}
		if dr.customDraw != nil {
			l.drawItems = append(l.drawItems, layerDrawItem{customDraw: dr.customDraw})
			return
		}
		bo := dr.sprite
		if m := len(l.drawItems); m > 0 && l.drawItems[m-1].batch != nil && l.drawItems[m-1].batch.Atlas == bo.Atlas {
			l.drawItems[m-1].batch.Sprites = append(l.drawItems[m-1].batch.Sprites, bo.Sprite)
			return
		}
		b := l.popBatch(bo.Atlas)
		b.Sprites = append(b.Sprites, bo.Sprite)
		l.Batches = append(l.Batches, b)
		l.drawItems = append(l.drawItems, layerDrawItem{batch: b})
		return
	}

	// Insert into exact ascending Z position (after equal Z to preserve document order).
	idx := n
	for i := 0; i < n; i++ {
		if l.drawables[i].z > dr.z {
			idx = i
			break
		}
	}
	l.drawables = append(l.drawables, layerDrawable{})
	copy(l.drawables[idx+1:], l.drawables[idx:])
	l.drawables[idx] = dr
	if dr.owner().Active() {
		l.rebuildDrawablesFromSlice()
	}
}

func (l *BuiltLayer) rebuildDrawablesFromSlice() {
	for _, b := range l.Batches {
		l.putBatch(b)
	}
	clear(l.Batches)
	l.Batches = l.Batches[:0]
	clear(l.Skeletons)
	l.Skeletons = l.Skeletons[:0]
	clear(l.Lines)
	l.Lines = l.Lines[:0]
	clear(l.Polygons)
	l.Polygons = l.Polygons[:0]
	clear(l.TilingSprites)
	l.TilingSprites = l.TilingSprites[:0]
	clear(l.NineSlices)
	l.NineSlices = l.NineSlices[:0]
	clear(l.Graphics)
	l.Graphics = l.Graphics[:0]
	clear(l.drawItems)
	l.drawItems = l.drawItems[:0]

	for _, dr := range l.drawables {
		if !dr.owner().Active() {
			continue
		}
		if dr.emitter != nil {
			l.drawItems = append(l.drawItems, layerDrawItem{emitter: dr.emitter})
			continue
		}
		if dr.effect != nil {
			l.drawItems = append(l.drawItems, layerDrawItem{effect: dr.effect, effectSlot: dr.effectSlot})
			continue
		}
		if dr.skel != nil {
			l.Skeletons = append(l.Skeletons, dr.skel)
			l.drawItems = append(l.drawItems, layerDrawItem{skel: dr.skel})
			continue
		}
		if dr.poly != nil {
			l.Polygons = append(l.Polygons, dr.poly)
			l.drawItems = append(l.drawItems, layerDrawItem{poly: dr.poly})
			continue
		}
		if dr.line != nil {
			l.Lines = append(l.Lines, dr.line)
			l.drawItems = append(l.drawItems, layerDrawItem{line: dr.line})
			continue
		}
		if dr.tiling != nil {
			l.TilingSprites = append(l.TilingSprites, dr.tiling)
			l.drawItems = append(l.drawItems, layerDrawItem{tiling: dr.tiling})
			continue
		}
		if dr.nineSlice != nil {
			l.NineSlices = append(l.NineSlices, dr.nineSlice)
			l.drawItems = append(l.drawItems, layerDrawItem{nineSlice: dr.nineSlice})
			continue
		}
		if dr.graphics != nil {
			l.Graphics = append(l.Graphics, dr.graphics)
			l.drawItems = append(l.drawItems, layerDrawItem{graphics: dr.graphics})
			continue
		}
		if dr.clipChildren != nil {
			l.drawItems = append(l.drawItems, layerDrawItem{clipChildren: dr.clipChildren})
			l.appendSubtreeSkeletons(dr.clipChildren)
			continue
		}
		if dr.canvasGroup != nil {
			l.drawItems = append(l.drawItems, layerDrawItem{canvasGroup: dr.canvasGroup})
			l.appendSubtreeSkeletons(dr.canvasGroup)
			continue
		}
		if dr.backBuffer != nil {
			l.drawItems = append(l.drawItems, layerDrawItem{backBuffer: dr.backBuffer})
			continue
		}
		if dr.customDraw != nil {
			l.drawItems = append(l.drawItems, layerDrawItem{customDraw: dr.customDraw})
			continue
		}
		bo := dr.sprite
		if m := len(l.drawItems); m > 0 && l.drawItems[m-1].batch != nil && l.drawItems[m-1].batch.Atlas == bo.Atlas {
			l.drawItems[m-1].batch.Sprites = append(l.drawItems[m-1].batch.Sprites, bo.Sprite)
			continue
		}
		b := l.popBatch(bo.Atlas)
		b.Sprites = append(b.Sprites, bo.Sprite)
		l.Batches = append(l.Batches, b)
		l.drawItems = append(l.drawItems, layerDrawItem{batch: b})
	}
}

// registerEffects adds objects whose effect players were built after Build to bl.Effects, starting each player at the scene's particle quality.
func (s *BuiltScene) registerEffects(bl *BuiltLayer, effects []*BuiltObject) {
	if len(effects) == 0 {
		return
	}
	level := s.particleQuality()
	for _, bo := range effects {
		bo.Effect.SetQuality(level)
	}
	bl.Effects = append(bl.Effects, effects...)
}

func (l *BuiltLayer) removeObjectDrawables(bo *BuiltObject) {
	bo.ReleaseCache()
	if bo.Sprite == nil && bo.Emitter == nil && bo.Effect == nil && bo.Skeleton == nil && bo.Line == nil && bo.Polygon == nil && bo.TilingSprite == nil && bo.NineSlice == nil && bo.Graphics == nil && !bo.clipActiveBuilt && bo.CanvasGroup == nil && bo.BackBufferCopy == nil && bo.customDraw == nil {
		return
	}
	if len(l.drawables) > 0 {
		kept := l.drawables[:0]
		for _, dr := range l.drawables {
			if dr.sprite == bo || dr.emitter == bo || dr.effect == bo || dr.skel == bo || dr.line == bo || dr.poly == bo || dr.tiling == bo || dr.nineSlice == bo || dr.graphics == bo || dr.clipChildren == bo || dr.canvasGroup == bo || dr.backBuffer == bo || dr.customDraw == bo {
				continue
			}
			kept = append(kept, dr)
		}
		if len(kept) < len(l.drawables) {
			clear(l.drawables[len(kept):])
			l.drawables = kept
		}
	}
	if bo.Sprite != nil {
		removedEmpty := false
		for i := 0; i < len(l.Batches); i++ {
			b := l.Batches[i]
			for j, sp := range b.Sprites {
				if sp == bo.Sprite {
					copy(b.Sprites[j:], b.Sprites[j+1:])
					b.Sprites[len(b.Sprites)-1] = nil
					b.Sprites = b.Sprites[:len(b.Sprites)-1]
					break
				}
			}
			if len(b.Sprites) == 0 {
				copy(l.Batches[i:], l.Batches[i+1:])
				l.Batches[len(l.Batches)-1] = nil
				l.Batches = l.Batches[:len(l.Batches)-1]
				for k, it := range l.drawItems {
					if it.batch == b {
						copy(l.drawItems[k:], l.drawItems[k+1:])
						l.drawItems[len(l.drawItems)-1] = layerDrawItem{}
						l.drawItems = l.drawItems[:len(l.drawItems)-1]
						break
					}
				}
				l.putBatch(b)
				removedEmpty = true
				i--
			}
		}
		_ = removedEmpty
	}
	if bo.Emitter != nil {
		l.Emitters = removeBuiltObjectCompact(l.Emitters, bo)
	}
	if bo.Effect != nil {
		l.Effects = removeBuiltObjectCompact(l.Effects, bo)
	}
	if bo.Skeleton != nil {
		l.Skeletons = removeBuiltObjectCompact(l.Skeletons, bo)
	}
	if bo.Line != nil {
		l.Lines = removeBuiltObjectCompact(l.Lines, bo)
	}
	if bo.Polygon != nil {
		l.Polygons = removeBuiltObjectCompact(l.Polygons, bo)
	}
	if bo.TilingSprite != nil {
		l.TilingSprites = removeBuiltObjectCompact(l.TilingSprites, bo)
	}
	if bo.NineSlice != nil {
		l.NineSlices = removeBuiltObjectCompact(l.NineSlices, bo)
	}
	if bo.Graphics != nil {
		l.Graphics = removeBuiltObjectCompact(l.Graphics, bo)
	}
	if bo.Emitter != nil || bo.Effect != nil || bo.Skeleton != nil || bo.Line != nil || bo.Polygon != nil || bo.TilingSprite != nil || bo.NineSlice != nil || bo.Graphics != nil || bo.clipActiveBuilt || bo.CanvasGroup != nil || bo.BackBufferCopy != nil || bo.customDraw != nil {
		kept := l.drawItems[:0]
		for _, it := range l.drawItems {
			if it.emitter == bo || it.effect == bo || it.skel == bo || it.line == bo || it.poly == bo || it.tiling == bo || it.nineSlice == bo || it.graphics == bo || it.clipChildren == bo || it.canvasGroup == bo || it.backBuffer == bo || it.customDraw == bo {
				continue
			}
			kept = append(kept, it)
		}
		if len(kept) < len(l.drawItems) {
			clear(l.drawItems[len(kept):])
			l.drawItems = kept
		}
	}
	if clipOwner := bo.clipOwner; clipOwner != nil && clipOwner != bo {
		clipOwner.removeClipChildDrawable(bo)
		bo.clipOwner = nil
	}
	if cgOwner := bo.cgOwner; cgOwner != nil && cgOwner != bo {
		cgOwner.removeCanvasGroupDrawable(bo)
		cgOwner.InvalidateCache()
		bo.cgOwner = nil
	}
	l.InvalidateCache()
}

// --- Shared helpers for Instantiate & InstancePool ---

func resolveInstancedDoc(doc *SceneDoc, resolver AssetResolver, source string, reg *ComponentRegistry) (*SceneDoc, error) {
	if err := Validate(doc); err != nil {
		return nil, err
	}
	resolved := doc
	if doc.RefersToScenes() {
		scenes, _ := resolver.(SceneResolver)
		var err error
		resolved, err = resolveWithSource(doc, scenes, source, ResolveOptions{Components: reg})
		if err != nil {
			return nil, err
		}
	}
	for li := range resolved.Layers {
		if resolved.Layers[li].Tilemap != nil {
			return nil, fmt.Errorf("sceneformat: cannot instantiate scene whose layer %q holds a tilemap", resolved.Layers[li].Name)
		}
	}
	return resolved, nil
}

func collectDocObjectIDs(doc *SceneDoc) []string {
	var ids []string
	for li := range doc.Layers {
		WalkObjects(doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			ids = append(ids, o.ID)
			return true
		})
	}
	return ids
}

func instancePrefixBase(source string, doc *SceneDoc) string {
	if source != "" {
		base := path.Base(strings.ReplaceAll(source, "\\", "/"))
		lower := strings.ToLower(base)
		for _, suf := range []string{".scene.yaml", ".scene.yml", ".prefab.yaml", ".prefab.yml", ".yaml", ".yml"} {
			if strings.HasSuffix(lower, suf) {
				base = base[:len(base)-len(suf)]
				break
			}
		}
		base = strings.TrimSpace(base)
		if base != "" && base != "." && base != "/" {
			return base
		}
	}
	if doc != nil {
		if name := strings.TrimSpace(doc.Name); name != "" {
			return name
		}
	}
	return "instance"
}

func (s *BuiltScene) idTaken(id string, sig *Signals) bool {
	if _, ok := s.Objects[id]; ok {
		return true
	}
	if sig != nil {
		if _, ok := sig.objects[id]; ok {
			return true
		}
	}
	return false
}

func (s *BuiltScene) chooseInstancePrefix(explicit, source string, doc *SceneDoc, origIDs []string, sig *Signals) (prefix, base string, next int, err error) {
	if explicit != "" {
		if s.idTaken(explicit, sig) {
			return "", "", 0, fmt.Errorf("sceneformat: instance prefix %q collides with an existing object", explicit)
		}
		for _, oid := range origIDs {
			pid := explicit + "/" + oid
			if s.idTaken(pid, sig) {
				return "", "", 0, fmt.Errorf("sceneformat: instanced object id %q collides with an existing object", pid)
			}
		}
		return explicit, "", 0, nil
	}
	base = instancePrefixBase(source, doc)
	n := 0
	if s.prefixCounters != nil {
		n = s.prefixCounters[base]
	}
	for {
		n++
		cand := base + "#" + strconv.Itoa(n)
		if s.idTaken(cand, sig) {
			continue
		}
		collision := false
		for _, oid := range origIDs {
			if s.idTaken(cand+"/"+oid, sig) {
				collision = true
				break
			}
		}
		if !collision {
			return cand, base, n, nil
		}
	}
}

func buildPrefixedInstanceDoc(doc *SceneDoc, prefix string, x, y float32, origIDs []string, reg *ComponentRegistry) (ObjectDoc, []ConnectionDoc) {
	var origSet map[string]struct{}
	if len(origIDs) > 0 {
		origSet = make(map[string]struct{}, len(origIDs))
		for _, id := range origIDs {
			origSet[id] = struct{}{}
		}
	}
	var kids []ObjectDoc
	for li := range doc.Layers {
		for j := range doc.Layers[li].Objects {
			kids = append(kids, doc.Layers[li].Objects[j].Clone())
		}
	}
	prefixObjectFieldRefs(kids, prefix, reg, origSet)
	prefixClothMeshRefs(kids, prefix, origSet)
	WalkObjects(kids, func(c, _ *ObjectDoc) bool {
		c.ID = prefix + "/" + c.ID
		// If an orbit behavior targets another object inside the same instanced scene, prefix the target ID too.
		if raw, ok := c.Components[OrbitComponentName]; ok {
			if m, ok := raw.(map[string]any); ok {
				if tgt, ok := m["target"].(string); ok && tgt != "" {
					if _, internal := origSet[tgt]; internal {
						m["target"] = prefix + "/" + tgt
					}
				}
			}
		}
		return true
	})
	var conns []ConnectionDoc
	if len(doc.Connections) > 0 {
		_, hasOrigGame := origSet[GameTargetID]
		conns = cloneConnections(doc.Connections)
		for i := range conns {
			conns[i].From = prefix + "/" + conns[i].From
			if conns[i].To != GameTargetID || hasOrigGame {
				conns[i].To = prefix + "/" + conns[i].To
			}
		}
	}
	root := ObjectDoc{
		ID:          prefix,
		X:           x,
		Y:           y,
		ZAsRelative: true,
		Children:    kids,
	}
	return root, conns
}

type assetGetters struct {
	getAtlas       func(string) (*sprite.Atlas, error)
	getMaterial    func(string) (*resource.Material, error)
	getParticles   func(string) (particles.Config, error)
	getParticles3D func(string) (particles.Emitter3DConfig, error)
	getMeshSurface func(string) (*particles.MeshSurface3D, error)
	getEffect      func(string) (*particles.Effect, error)
	getSkeleton    func(string) (*skeletal.SkeletonData, error)
}

func makeAssetGetters(resolver AssetResolver) assetGetters {
	atlases := make(map[string]*sprite.Atlas)
	getAtlas := func(name string) (*sprite.Atlas, error) {
		if a, ok := atlases[name]; ok {
			return a, nil
		}
		if resolver == nil {
			return nil, fmt.Errorf("sceneformat: cannot resolve atlas %q with nil resolver", name)
		}
		a, err := resolver.Atlas(name)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: resolve atlas %q: %w", name, err)
		}
		if a == nil {
			return nil, fmt.Errorf("sceneformat: resolver returned nil atlas for %q", name)
		}
		atlases[name] = a
		return a, nil
	}

	materials := make(map[string]*resource.Material)
	getMaterial := func(p string) (*resource.Material, error) {
		if m, ok := materials[p]; ok {
			return m, nil
		}
		mr, ok := resolver.(MaterialResolver)
		if !ok {
			return nil, fmt.Errorf("sceneformat: material %q requires a MaterialResolver", p)
		}
		m, err := mr.Material(p)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: resolve material %q: %w", p, err)
		}
		if m == nil {
			return nil, fmt.Errorf("sceneformat: resolver returned nil material for %q", p)
		}
		materials[p] = m
		return m, nil
	}

	particleConfigs := make(map[string]particles.Config)
	getParticles := func(file string) (particles.Config, error) {
		if cfg, ok := particleConfigs[file]; ok {
			return cfg, nil
		}
		if pr, ok := resolver.(ParticlesResolver); ok {
			cfg, err := pr.Particles(file)
			if err != nil {
				return particles.Config{}, fmt.Errorf("sceneformat: resolve particles %q: %w", file, err)
			}
			particleConfigs[file] = cfg
			return cfg, nil
		}
		fr, ok := resolver.(FileResolver)
		if !ok {
			return particles.Config{}, fmt.Errorf("sceneformat: particles %q requires a ParticlesResolver or FileResolver (such as FSAssets)", file)
		}
		data, err := fr.ReadFile(file)
		if err != nil {
			return particles.Config{}, fmt.Errorf("sceneformat: read particles %q: %w", file, err)
		}
		cfg, err := particles.UnmarshalConfigYAML(data)
		if err != nil {
			return particles.Config{}, fmt.Errorf("sceneformat: parse particles %q: %w", file, loaderr.WithFile(err, file))
		}
		particleConfigs[file] = cfg
		return cfg, nil
	}

	getMeshSurface := makeMeshSurfaceLoader(resolver)
	return assetGetters{
		getAtlas:       getAtlas,
		getMaterial:    getMaterial,
		getParticles:   getParticles,
		getParticles3D: makeParticles3DLoader(resolver, getMeshSurface),
		getMeshSurface: getMeshSurface,
		getEffect:      makeEffectLoader(resolver),
		getSkeleton:    makeSkeletonLoader(resolver),
	}
}

func buildSubtreeObject(
	scene *BuiltScene,
	visTable *VisibilityLayerTable,
	bl *BuiltLayer,
	parent *BuiltObject,
	od *ObjectDoc,
	resolver AssetResolver,
	g assetGetters,
	localObjs map[string]*BuiltObject,
	drawables *[]layerDrawable,
	emitters *[]*BuiltObject,
	effects *[]*BuiltObject,
	materialed *[]*BuiltObject,
) (*BuiltObject, error) {
	bo := &BuiltObject{
		Doc:            od,
		ID:             od.ID,
		Layer:          bl.Name,
		scene:          scene,
		Parent:         parent,
		World:          od.LocalTransform(),
		LightMask:      bl.LightMask,
		ClipChildren:   od.ClipChildren,
		CanvasGroup:    od.CanvasGroup.Clone(),
		BackBufferCopy: od.BackBufferCopy.Clone(),
	}
	if parent != nil && !od.TopLevel {
		bo.World = parent.World.Mul(bo.World)
	}
	z := bo.computeWorldZ()
	if err := bo.computeAppearance(parent, od, visTable); err != nil {
		return nil, objectErr(bl.Name, od.ID, err)
	}
	targetDrawables := drawables
	var cgDrawables []layerDrawable
	if bo.CanvasGroup != nil {
		targetDrawables = &cgDrawables
	}
	var clipSelfDrawables []layerDrawable
	var clipChildDrawables []layerDrawable
	ownDrawables := targetDrawables
	childDrawables := targetDrawables
	if m := od.EffectiveClipChildren(); m == ClipChildrenOnly || m == ClipChildrenAndDraw {
		bo.clipActiveBuilt = true
		ownDrawables = &clipSelfDrawables
		childDrawables = &clipChildDrawables
	}
	if od.Material != "" {
		mat, err := g.getMaterial(od.Material)
		if err != nil {
			return nil, objectErr(bl.Name, od.ID, err)
		}
		bo.Material = mat
		*materialed = append(*materialed, bo)
	}
	if od.Sprite != nil {
		atlas, err := g.getAtlas(od.Sprite.Atlas)
		if err != nil {
			return nil, objectFieldErr(bl.Name, od.ID, err, "sprite", "atlas")
		}
		frame, ok := atlas.Frames[od.Sprite.Frame]
		if !ok {
			return nil, objectFieldErr(bl.Name, od.ID, &missingFrameError{atlas: od.Sprite.Atlas, frame: od.Sprite.Frame}, "sprite", "frame")
		}
		sp := sprite.NewSprite(frame)
		if parent == nil || od.TopLevel {
			sp.X, sp.Y, sp.Rotation, sp.ScaleX, sp.ScaleY = od.clampedTransform2D()
			sp.SkewX, sp.SkewY = od.SkewX, od.SkewY
		} else {
			sp.X, sp.Y, sp.Rotation, sp.ScaleX, sp.ScaleY, sp.SkewX, sp.SkewY = decomposeSpriteTransform(bo.World)
		}
		sp.OriginX, sp.OriginY = od.SpriteOrigin(frame)
		sp.FlipX = od.FlipX
		sp.FlipY = od.FlipY
		sp.Z = z
		bo.Atlas = atlas
		bo.Sprite = &sp
		bo.syncSpriteAppearance()
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, sprite: bo})
	}
	if err := buildObjectParticles(bl.Name, parent, bo, od, resolver, g.getAtlas, g.getParticles, g.getParticles3D, g.getMeshSurface, g.getEffect, false); err != nil {
		return nil, err
	}
	if bo.Effect != nil || bo.Emitter != nil {
		if err := bindOneParticleTilemapCollider(scene, bl, bo, nil); err != nil {
			return nil, err
		}
	}
	if bo.Effect != nil {
		*effects = append(*effects, bo)
		*ownDrawables = appendEffectDrawables(*ownDrawables, bo)
	} else if bo.Emitter != nil {
		*emitters = append(*emitters, bo)
		*ownDrawables = append(*ownDrawables, layerDrawable{z: bo.emitterZ, emitter: bo})
	}
	if err := buildObjectSkeleton(bl, bo, resolver, g.getAtlas, g.getSkeleton); err != nil {
		return nil, err
	}
	if bo.Skeleton != nil {
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, skel: bo})
	}
	if err := buildObjectMesh2D(bl, bo, resolver); err != nil {
		return nil, err
	}
	if bo.Polygon != nil {
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, poly: bo})
	}
	if bo.Line != nil {
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, line: bo})
	}
	if err := buildObjectTilingAndNineSlice(bl, bo, resolver, g.getAtlas); err != nil {
		return nil, err
	}
	if bo.TilingSprite != nil {
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, tiling: bo})
	}
	if bo.NineSlice != nil {
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, nineSlice: bo})
	}
	if err := buildObjectGraphics2D(bl, bo); err != nil {
		return nil, err
	}
	if bo.Graphics != nil {
		*ownDrawables = append(*ownDrawables, layerDrawable{z: z, graphics: bo})
	}
	if bo.Material != nil {
		bo.syncMaterial()
	}
	if bo.BackBufferCopy != nil {
		*targetDrawables = append(*targetDrawables, layerDrawable{z: z, backBuffer: bo})
	}
	localObjs[od.ID] = bo
	for i := range od.Children {
		child, err := buildSubtreeObject(scene, visTable, bl, bo, &od.Children[i], resolver, g, localObjs, childDrawables, emitters, effects, materialed)
		if err != nil {
			return nil, err
		}
		bo.Children = append(bo.Children, child)
	}
	if bo.clipActiveBuilt {
		_, _, _, _, _, _, _, bo.clipSelfItems = groupLayerDrawables(clipSelfDrawables)
		_, _, _, _, _, _, _, bo.clipChildItems = groupLayerDrawables(clipChildDrawables)
		bo.clipSelfDrawables = clipSelfDrawables
		bo.clipChildDrawables = clipChildDrawables
		for _, dr := range clipChildDrawables {
			if owner := dr.owner(); owner != nil && owner != bo {
				owner.clipOwner = bo
			}
		}
		*targetDrawables = append(*targetDrawables, layerDrawable{z: z, clipChildren: bo})
	}
	if bo.CanvasGroup != nil {
		_, _, _, _, _, _, _, bo.cgDrawItems = groupLayerDrawables(cgDrawables)
		bo.cgDrawables = cgDrawables
		for _, dr := range cgDrawables {
			if owner := dr.owner(); owner != nil && owner != bo {
				owner.cgOwner = bo
			}
		}
		*drawables = append(*drawables, layerDrawable{z: z, canvasGroup: bo})
	}
	return bo, nil
}

func planObjectComponentSpawns(root *ObjectDoc, reg *ComponentRegistry, validIDs map[string]struct{}) (map[string][]resolvedSpawn, error) {
	var plan map[string][]resolvedSpawn
	var firstErr error
	var visit func(o *ObjectDoc) bool
	visit = func(o *ObjectDoc) bool {
		if len(o.Components) > 0 {
			for _, name := range slices.Sorted(maps.Keys(o.Components)) {
				raw := o.Components[name]
				if err := reg.CheckComponent(name, raw); err != nil {
					var ce *ComponentError
					if errors.As(err, &ce) {
						ce.Object = o.ID
					}
					firstErr = err
					return false
				}
				if validIDs != nil {
					if err := validateComponentObjectRefs(o.ID, name, raw, reg, validIDs); err != nil {
						firstErr = err
						return false
					}
				}
				ct := reg.lookup(name)
				if ct == nil || ct.Spawn == nil {
					continue
				}
				data, _ := raw.(map[string]any)
				fields, err := reg.Resolve(name, data)
				if err != nil {
					var ce *ComponentError
					if errors.As(err, &ce) {
						ce.Object = o.ID
					}
					firstErr = err
					return false
				}
				if plan == nil {
					plan = make(map[string][]resolvedSpawn)
				}
				plan[o.ID] = append(plan[o.ID], resolvedSpawn{
					name:      name,
					spawn:     ct.Spawn,
					fields:    fields,
					objFields: objectFieldNames(ct),
				})
			}
		}
		for i := range o.Children {
			if !visit(&o.Children[i]) {
				return false
			}
		}
		return true
	}
	visit(root)
	if firstErr != nil {
		return nil, firstErr
	}
	return plan, nil
}

func createSubtreeEntities(
	root *BuiltObject,
	bl *BuiltLayer,
	w *entities.World,
	parentEntity entities.Entity,
	spawned map[string]entities.Entity,
	layerByID map[string]string,
	created *[]entities.Entity,
) error {
	h := w.Hierarchy2D()
	refs := entities.Component[ObjectRef](w)
	hidden := !bl.Visible
	var spawnErr error
	var walkCreate func(bo *BuiltObject, pEnt entities.Entity) bool
	walkCreate = func(bo *BuiltObject, pEnt entities.Entity) bool {
		o := bo.Doc
		e := w.Spawn()
		if e == entities.Zero {
			spawnErr = objectErr(bl.Name, o.ID, entities.ErrWorldDisposed)
			return false
		}
		spawned[o.ID] = e
		layerByID[o.ID] = bl.Name
		*created = append(*created, e)
		h.SetLocal(e, entities.Transform2D{
			X:        o.X,
			Y:        o.Y,
			Rotation: o.Rotation,
			ScaleX:   o.EffectiveScaleX(),
			ScaleY:   o.EffectiveScaleY(),
			SkewX:    o.SkewX,
			SkewY:    o.SkewY,
			Hidden:   (hidden && bo == root && pEnt == entities.Zero) || !o.IsVisible(),
			TopLevel: o.TopLevel,
		})
		refs.Set(e, ObjectRef{ID: o.ID, Layer: bl.Name, Entity: e})
		if len(o.Groups) > 0 {
			entities.Set(w, e, entities.Groups{Names: o.Groups})
		}
		if pEnt != entities.Zero {
			if err := h.SetParent(e, pEnt, false); err != nil {
				spawnErr = objectErr(bl.Name, o.ID, fmt.Errorf("parent entity: %w", err))
				return false
			}
		}
		for _, child := range bo.Children {
			if !walkCreate(child, e) {
				return false
			}
		}
		return true
	}
	if !walkCreate(root, parentEntity) {
		return spawnErr
	}
	return nil
}

func runSubtreeComponentSpawns(
	root *BuiltObject,
	bl *BuiltLayer,
	w *entities.World,
	plan map[string][]resolvedSpawn,
	spawned map[string]entities.Entity,
	layerByID map[string]string,
	fallback func(id string) (entities.Entity, string),
) error {
	if len(plan) == 0 {
		return nil
	}
	var spawnErr error
	var walkSpawn func(bo *BuiltObject) bool
	walkSpawn = func(bo *BuiltObject) bool {
		o := bo.Doc
		e := spawned[o.ID]
		for _, task := range plan[o.ID] {
			bindObjectRefFields(task.fields, task.objFields, spawned, layerByID, fallback)
			if err := task.spawn(w, e, task.fields); err != nil {
				spawnErr = fmt.Errorf("sceneformat: layer %q object %q component %q: %w", bl.Name, o.ID, task.name, err)
				return false
			}
		}
		for _, child := range bo.Children {
			if !walkSpawn(child) {
				return false
			}
		}
		return true
	}
	if !walkSpawn(root) {
		return spawnErr
	}
	return nil
}

func spawnSubtreeEntities(
	root *BuiltObject,
	bl *BuiltLayer,
	w *entities.World,
	parentEntity entities.Entity,
	plan map[string][]resolvedSpawn,
	fallback func(id string) (entities.Entity, string),
	scripts ScriptBinder,
) (map[string]entities.Entity, error) {
	spawned := make(map[string]entities.Entity)
	layerByID := make(map[string]string)
	var created []entities.Entity
	var boundScripts []boundScript
	rollback := func() {
		unbindSubtreeScripts(scripts, w, boundScripts)
		for i := len(created) - 1; i >= 0; i-- {
			w.Destroy(created[i])
		}
	}
	// Pass 1: spawn all subtree entities and link Hierarchy2D so FieldObject references resolve forward references.
	if err := createSubtreeEntities(root, bl, w, parentEntity, spawned, layerByID, &created); err != nil {
		rollback()
		return nil, err
	}
	// Pass 2: bind FieldObject entities and run ComponentType.Spawn in depth-first order.
	if err := runSubtreeComponentSpawns(root, bl, w, plan, spawned, layerByID, fallback); err != nil {
		rollback()
		return nil, err
	}
	// Pass 3: bind gameplay script controllers in depth-first order.
	if err := bindSubtreeScripts(root, bl, w, spawned, scripts, &boundScripts); err != nil {
		rollback()
		return nil, err
	}
	return spawned, nil
}

// boundScript records an object whose entity a ScriptBinder bound during a spawn, so a failed spawn can unbind it.
type boundScript struct {
	bo *BuiltObject
	e  entities.Entity
}

// bindSubtreeScripts binds the gameplay script of every object under root to its entity in spawned, in depth-first order, recording each binding in bound and on BuiltObject.scripts so Free unbinds it. It does nothing when scripts is nil.
func bindSubtreeScripts(root *BuiltObject, bl *BuiltLayer, w *entities.World, spawned map[string]entities.Entity, scripts ScriptBinder, bound *[]boundScript) error {
	if scripts == nil {
		return nil
	}
	var bindErr error
	var walk func(bo *BuiltObject) bool
	walk = func(bo *BuiltObject) bool {
		o := bo.Doc
		spec, hasScript, err := ExtractScript(o)
		if err != nil {
			bindErr = fmt.Errorf("sceneformat: layer %q object %q script: %w", bl.Name, o.ID, err)
			return false
		}
		if hasScript {
			e := spawned[o.ID]
			if err := scripts.BindEntityScript(w, e, o.ID, bl.Name, spec.Path, spec.EffectiveEnabled(), spec.Props); err != nil {
				bindErr = fmt.Errorf("sceneformat: layer %q object %q script %q: %w", bl.Name, o.ID, spec.Path, err)
				return false
			}
			bo.scripts = scripts
			*bound = append(*bound, boundScript{bo: bo, e: e})
		}
		for _, child := range bo.Children {
			if !walk(child) {
				return false
			}
		}
		return true
	}
	walk(root)
	return bindErr
}

// unbindSubtreeScripts undoes the bindings bindSubtreeScripts recorded, newest first.
func unbindSubtreeScripts(scripts ScriptBinder, w *entities.World, bound []boundScript) {
	if scripts == nil {
		return
	}
	for i := len(bound) - 1; i >= 0; i-- {
		scripts.UnbindEntityScript(w, bound[i].e)
		bound[i].bo.scripts = nil
	}
}

func indexOfBuiltObject(slice []*BuiltObject, target *BuiltObject) int {
	for i, item := range slice {
		if item == target {
			return i
		}
	}
	return -1
}

func removeBuiltObjectCompact(slice []*BuiltObject, target *BuiltObject) []*BuiltObject {
	for i, item := range slice {
		if item == target {
			copy(slice[i:], slice[i+1:])
			slice[len(slice)-1] = nil
			return slice[:len(slice)-1]
		}
	}
	return slice
}

func removeNotifierCompact(slice []*ScreenNotifier, target *ScreenNotifier) []*ScreenNotifier {
	for i, item := range slice {
		if item == target {
			copy(slice[i:], slice[i+1:])
			slice[len(slice)-1] = nil
			return slice[:len(slice)-1]
		}
	}
	return slice
}

func removeBehaviorCompact(slice []*objectBehaviors, target *objectBehaviors) []*objectBehaviors {
	for i, item := range slice {
		if item == target {
			copy(slice[i:], slice[i+1:])
			slice[len(slice)-1] = nil
			return slice[:len(slice)-1]
		}
	}
	return slice
}

func removeControllerCompact(slice []*objectControllers, target *objectControllers) []*objectControllers {
	for i, item := range slice {
		if item == target {
			copy(slice[i:], slice[i+1:])
			slice[len(slice)-1] = nil
			return slice[:len(slice)-1]
		}
	}
	return slice
}

// --- Zero-allocation steady-state InstancePool ---

// InstancePool pre-compiles a scene document for repeated runtime spawning and freeing on one BuiltScene layer with zero steady-state heap allocations after warm-up.
// Calling BuiltScene.Free(inst.Root.ID) or pool.Free(inst) tears down every subsystem (sprites, physics, 2D lights, signals, ECS entities) in the same step and recycles the slot back into the pool.
type InstancePool struct {
	scene    *BuiltScene
	layer    *BuiltLayer
	parentID string
	base     string
	resolver AssetResolver
	world    *entities.World
	signals  *Signals
	compReg  *ComponentRegistry
	scripts  ScriptBinder

	// Pre-compiled template nodes in depth-first order (index 0 is the root container).
	nodes            []poolNodeTemplate
	conns            []poolConnTemplate
	origIDs          []string
	hasNavObstacle2D bool
	hasPathAgent     bool

	free   []*instancePoolSlot
	active int
	nextID int
}

type poolNodeTemplate struct {
	parentIdx        int // -1 for root
	origID           string
	template         ObjectDoc // cloned template fields (without children)
	atlas            *sprite.Atlas
	frame            sprite.Frame
	hasSprite        bool
	material         *resource.Material
	hasLight2D       bool
	hasNavObstacle2D bool
	hasPathAgent     bool
	pathAgentSpec    pathAgentSpec
	lightTpl         lights2d.Light
	lightOffX        float32
	lightOffY        float32
	lightDir         float32
	// 2D physics templates (non-sprite simple shapes).
	hasPhysBody2D    bool
	physKind         string
	physShapeTpl     physics.Shape
	physRigidTpl     physics.RigidBody
	physOffX         float32
	physOffY         float32
	physLayer        physics.LayerMask
	physMask         physics.LayerMask
	physOneWay       bool
	physVX           float32
	physVY           float32
	hasPhysTrig2D    bool
	trigComp         string
	trigShapeTpl     physics.Shape
	trigArea         physics.AreaSettings
	trigHasPointGrav bool
	trigLocalGravX   float32
	trigLocalGravY   float32
	trigBaseUnitDist float32
	trigOffX         float32
	trigOffY         float32
	trigLayer        physics.LayerMask
	trigMask         physics.LayerMask
	// Pre-resolved ECS component spawns.
	spawns []resolvedSpawn
	// Pre-resolved gameplay script descriptor, if configured on the template object.
	script *ScriptDoc
	// Pre-resolved Signals event names map (read-only after init).
	evNames map[string]memberRef
	// Pre-resolved built-in timer config.
	hasTimer       bool
	timerSeconds   float64
	timerOneShot   bool
	timerAutostart bool
}

type poolConnTemplate struct {
	srcIdx    int // index into nodes
	dstIdx    int // index into nodes, or -1 for built-in "game" target
	targetID  string
	doc       ConnectionDoc
	ev        memberRef
	hm        memberRef
	fn        HandlerFunc
	builtinFn builtinHandlerFunc
	args      map[string]any
	argExprs  map[string]*argExpr
	once      bool
	when      *whenExpr
	dedupKey  string
}

type instancePoolSlot struct {
	pool        *InstancePool
	prefix      string
	instance    Instance
	ids         []string       // pre-formatted ID per node (0 = prefix, i = prefix+"/"+origID)
	docs        []ObjectDoc    // working ObjectDoc per node (for re-seeding rootDoc & children slices)
	childBufs   [][]ObjectDoc  // per-node pre-allocated Children slice backing arrays
	bos         []*BuiltObject // pre-allocated BuiltObject per node
	boChildBuf  [][]*BuiltObject
	sprites     []*sprite.Sprite
	lights      []*lights2d.Light
	controllers []*objectControllers
	physBodies  []*physicsBinding2D
	physTrigs   []*physicsBinding2D
	conns       []ConnectionDoc
	bindings    []*binding
	timers      []*sceneTimer
	evNames     []map[string]memberRef
	entityVals  []entities.Entity
	allDocs     []*ObjectDoc
}

// NewInstancePool validates and pre-compiles doc for repeated steady-state spawning on s under opts.Layer (and optional opts.Parent, opts.World, opts.Signals, opts.Components).
// Nothing in s changes if doc, assets, components, physics, lights, or connections are invalid.
func (s *BuiltScene) NewInstancePool(doc *SceneDoc, resolver AssetResolver, opts InstanceOptions) (*InstancePool, error) {
	if s == nil || s.Doc == nil {
		return nil, errors.New("sceneformat: NewInstancePool on nil BuiltScene")
	}
	if doc == nil {
		return nil, errors.New("sceneformat: NewInstancePool with nil scene document")
	}
	if opts.Layer == "" {
		return nil, errors.New("sceneformat: NewInstancePool requires a layer name")
	}
	bl := s.Layer(opts.Layer)
	if bl == nil {
		return nil, fmt.Errorf("sceneformat: layer %q not found", opts.Layer)
	}
	if opts.Parent != "" {
		parent := s.Objects[opts.Parent]
		if parent.isDead() {
			return nil, fmt.Errorf("sceneformat: parent object %q not found", opts.Parent)
		}
		if parent.Layer != opts.Layer {
			return nil, fmt.Errorf("sceneformat: parent object %q belongs to layer %q, not %q", opts.Parent, parent.Layer, opts.Layer)
		}
		depth := 0
		for cur := parent; cur != nil; cur = cur.Parent {
			depth++
			if depth >= MaxSceneNesting {
				return nil, fmt.Errorf("sceneformat: runtime scene instancing under %q exceeds maximum nesting depth of %d", opts.Parent, MaxSceneNesting)
			}
		}
	}

	if opts.Signals != nil && opts.Signals.reg == nil {
		return nil, errors.New("sceneformat: Signals has no component registry (create it with Connect or SpawnConnected)")
	}

	world := opts.World
	if opts.Signals != nil && opts.Signals.world != nil {
		if world != nil && world != opts.Signals.world {
			return nil, errors.New("sceneformat: InstanceOptions.World does not match InstanceOptions.Signals' world")
		}
		if world == nil {
			world = opts.Signals.world
		}
	}
	if world != nil && world.Disposed() {
		return nil, fmt.Errorf("sceneformat: NewInstancePool: %w", entities.ErrWorldDisposed)
	}

	compReg := opts.Components
	if compReg == nil && opts.Signals != nil {
		compReg = opts.Signals.reg
	}

	resolved, err := resolveInstancedDoc(doc, resolver, opts.Source, compReg)
	if err != nil {
		return nil, err
	}

	base := opts.Prefix
	if base == "" {
		base = instancePrefixBase(opts.Source, resolved)
	}
	origIDs := collectDocObjectIDs(resolved)

	getters := makeAssetGetters(resolver)

	p := &InstancePool{
		scene:    s,
		layer:    bl,
		parentID: opts.Parent,
		base:     base,
		resolver: resolver,
		world:    world,
		signals:  opts.Signals,
		compReg:  compReg,
		scripts:  opts.Scripts,
		origIDs:  origIDs,
	}

	var validPoolIDs map[string]struct{}
	if compReg != nil {
		validPoolIDs = make(map[string]struct{}, len(s.Objects)+len(origIDs))
		for id := range s.Objects {
			validPoolIDs[id] = struct{}{}
		}
		for _, id := range origIDs {
			validPoolIDs[id] = struct{}{}
		}
	}

	// Node 0 is the instance root container.
	p.nodes = append(p.nodes, poolNodeTemplate{parentIdx: -1})
	origToIdx := make(map[string]int, len(origIDs))

	var compileNode func(od *ObjectDoc, parentIdx int) error
	compileNode = func(od *ObjectDoc, parentIdx int) error {
		idx := len(p.nodes)
		origToIdx[od.ID] = idx

		tpl := cloneObjectFields(od)
		node := poolNodeTemplate{
			parentIdx: parentIdx,
			origID:    od.ID,
			template:  tpl,
		}
		if od.Material != "" {
			mat, err := getters.getMaterial(od.Material)
			if err != nil {
				return objectErr(bl.Name, od.ID, err)
			}
			node.material = mat
		}
		if od.Sprite != nil {
			atlas, err := getters.getAtlas(od.Sprite.Atlas)
			if err != nil {
				return objectFieldErr(bl.Name, od.ID, err, "sprite", "atlas")
			}
			frame, ok := atlas.Frames[od.Sprite.Frame]
			if !ok {
				return objectFieldErr(bl.Name, od.ID, &missingFrameError{atlas: od.Sprite.Atlas, frame: od.Sprite.Frame}, "sprite", "frame")
			}
			node.atlas = atlas
			node.frame = frame
			node.hasSprite = true
		}
		if bl.Visible && bl.Space == SpaceWorld {
			if _, hasLight := od.Components[Light2DComponentName]; hasLight {
				idAffine := math2d.Identity()
				l, dbg, err := ExtractLight2D(od, &idAffine)
				if err != nil {
					return err
				}
				if l != nil {
					node.hasLight2D = true
					node.lightTpl = *l
					node.lightOffX = dbg.OffsetX
					node.lightOffY = dbg.OffsetY
					node.lightDir = dbg.Direction
				}
			}
			if _, hasObs := od.Components[NavObstacle2DComponentName]; hasObs {
				idAffine := math2d.Identity()
				if _, ok, err := ExtractNavObstacle2D(od, &idAffine); err != nil {
					return err
				} else if ok {
					node.hasNavObstacle2D = true
					p.hasNavObstacle2D = true
				}
			}
		}
		if rawPA, hasPA := od.Components[PathAgentComponentName]; hasPA {
			spec, err := decodePathAgentComponent(od.ID, rawPA)
			if err != nil {
				return wrapControllerComponentFieldErr(err, resolved)
			}
			node.hasPathAgent = true
			node.pathAgentSpec = spec
			p.hasPathAgent = true
		}
		if s.Physics != nil {
			if err := compilePoolPhysics2D(&node, od, s.Physics, resolver); err != nil {
				return err
			}
		}
		if compReg != nil && len(od.Components) > 0 {
			for _, name := range slices.Sorted(maps.Keys(od.Components)) {
				raw := od.Components[name]
				if err := compReg.CheckComponent(name, raw); err != nil {
					var ce *ComponentError
					if errors.As(err, &ce) {
						ce.Object = od.ID
					}
					return err
				}
				if err := validateComponentObjectRefs(od.ID, name, raw, compReg, validPoolIDs); err != nil {
					return err
				}
				ct := compReg.lookup(name)
				if ct != nil && ct.Spawn != nil {
					data, _ := raw.(map[string]any)
					fields, err := compReg.Resolve(name, data)
					if err != nil {
						var ce *ComponentError
						if errors.As(err, &ce) {
							ce.Object = od.ID
						}
						return err
					}
					node.spawns = append(node.spawns, resolvedSpawn{
						name:      name,
						spawn:     ct.Spawn,
						fields:    fields,
						objFields: objectFieldNames(ct),
					})
				}
			}
		}
		if opts.Scripts != nil {
			spec, hasScript, err := ExtractScript(od)
			if err != nil {
				return objectErr(bl.Name, od.ID, err)
			}
			if hasScript {
				node.script = spec
			}
		}
		if opts.Signals != nil && opts.Signals.reg != nil {
			node.evNames = eventNames(od, opts.Signals.reg)
			if t := makeSceneTimer(od); t != nil {
				node.hasTimer = true
				node.timerSeconds = t.seconds
				node.timerOneShot = t.oneShot
				node.timerAutostart = t.running
			}
		}

		p.nodes = append(p.nodes, node)
		for i := range od.Children {
			if err := compileNode(&od.Children[i], idx); err != nil {
				return err
			}
		}
		return nil
	}

	for li := range resolved.Layers {
		for j := range resolved.Layers[li].Objects {
			if err := compileNode(&resolved.Layers[li].Objects[j], 0); err != nil {
				return nil, locateObjectField(err, func(id string) []string { return docObjectPath(resolved, li, id) })
			}
		}
	}

	// Pre-compile internal connections for Signals.
	if opts.Signals != nil && len(resolved.Connections) > 0 {
		if opts.Signals.reg == nil {
			return nil, errors.New("sceneformat: Signals has no component registry (create it with Connect or SpawnConnected)")
		}
		byOrig := make(map[string]*ObjectDoc, len(p.nodes))
		for i := 1; i < len(p.nodes); i++ {
			byOrig[p.nodes[i].origID] = &p.nodes[i].template
		}
		vs := makeVarSchema(opts.Signals.rules.Vars, opts.Signals.varsDoc)
		bs, err := bindConnectionSlice(resolved.Connections, func(id string) (*ObjectDoc, bool) {
			o, ok := byOrig[id]
			return o, ok
		}, opts.Signals.reg, nil, true, opts.Signals.layerNames, vs, opts.Signals.rules.Funcs)
		if err != nil {
			return nil, err
		}
		for i, b := range bs {
			dstIdx := -1
			if b.target != nil {
				dstIdx = origToIdx[b.target.ID]
			}
			p.conns = append(p.conns, poolConnTemplate{
				srcIdx:    origToIdx[b.source.ID],
				dstIdx:    dstIdx,
				targetID:  b.targetID,
				doc:       resolved.Connections[i],
				ev:        b.event,
				hm:        b.handler,
				fn:        b.fn,
				builtinFn: b.builtinFn,
				args:      b.args,
				argExprs:  b.argExprs,
				once:      b.once,
				when:      b.when,
				dedupKey:  b.dedupKey,
			})
		}
	}

	if opts.Signals != nil {
		s.trackSignals(opts.Signals)
	}

	return p, nil
}

func compilePoolPhysics2D(node *poolNodeTemplate, od *ObjectDoc, ps *PhysicsScene, resolver AssetResolver) error {
	if _, hasJoint2D := od.Components[Joint2DComponentName]; hasJoint2D {
		return &ComponentError{
			Object:    od.ID,
			Component: Joint2DComponentName,
			Msg:       "joint2d is not supported inside InstancePool prefabs; use BuiltScene.Instantiate instead",
		}
	}
	rawBody, hasBody := od.Components[Body2DComponentName]
	rawCol, hasCol := od.Components[Collider2DComponentName]
	rawTrig, hasTrig := od.Components[Trigger2DComponentName]
	if !hasBody && !hasCol && !hasTrig {
		return nil
	}
	asx := float32(math.Abs(float64(od.EffectiveScaleX())))
	asy := float32(math.Abs(float64(od.EffectiveScaleY())))
	if asx == 0 {
		asx = 1
	}
	if asy == 0 {
		asy = 1
	}
	if hasTrig {
		resolved, err := resolvePhysicsComponent(od.ID, Trigger2DComponentName, rawTrig)
		if err != nil {
			return err
		}
		layerMask, maskBits, err := resolveLayerMask2D(od.ID, Trigger2DComponentName, resolved, ps.layers)
		if err != nil {
			return err
		}
		shape, offX, offY, err := buildPooledShape2D(od.ID, Trigger2DComponentName, resolved, asx, asy)
		if err != nil {
			return err
		}
		node.hasPhysTrig2D = true
		node.trigComp = Trigger2DComponentName
		node.trigShapeTpl = shape
		node.trigArea = areaSettings2D(resolved, math2d.Identity(), asx, asy)
		node.trigHasPointGrav = resolved["pointGravity"].(bool)
		node.trigLocalGravX = float32(resolved["gravityPointX"].(float64))
		node.trigLocalGravY = float32(resolved["gravityPointY"].(float64))
		node.trigBaseUnitDist = float32(resolved["gravityUnitDistance"].(float64))
		node.trigOffX = offX
		node.trigOffY = offY
		node.trigLayer = layerMask
		node.trigMask = maskBits
	}
	if !hasBody && !hasCol {
		return nil
	}
	var colResolved map[string]any
	if hasCol {
		var err error
		colResolved, err = resolvePhysicsComponent(od.ID, Collider2DComponentName, rawCol)
		if err != nil {
			return err
		}
	} else {
		colResolved, _ = getBuiltinPhysicsReg().Resolve(Collider2DComponentName, nil)
	}
	layerMask, maskBits, err := resolveLayerMask2D(od.ID, Collider2DComponentName, colResolved, ps.layers)
	if err != nil {
		return err
	}
	shape, offX, offY, err := buildPooledShape2D(od.ID, Collider2DComponentName, colResolved, asx, asy)
	if err != nil {
		return err
	}
	isTrigger := hasCol && colResolved["isTrigger"].(bool)
	if isTrigger && shape.Kind == physics.ShapeChain {
		return &ComponentError{Object: od.ID, Component: Collider2DComponentName, Field: "isTrigger", Msg: `shape "chain" is a solid level edge and cannot be a trigger; use "polygon" or "segment"`}
	}
	if isTrigger && !hasBody {
		node.hasPhysTrig2D = true
		node.trigComp = Collider2DComponentName
		node.trigShapeTpl = shape
		node.trigOffX = offX
		node.trigOffY = offY
		node.trigLayer = layerMask
		node.trigMask = maskBits
		return nil
	}
	kind := "static"
	var bodyResolved map[string]any
	var rawBodyMap map[string]any
	if hasBody {
		var err error
		bodyResolved, err = resolvePhysicsComponent(od.ID, Body2DComponentName, rawBody)
		if err != nil {
			return err
		}
		rawBodyMap, _ = rawBody.(map[string]any)
		kind = bodyResolved["kind"].(string)
	} else {
		bodyResolved, _ = getBuiltinPhysicsReg().Resolve(Body2DComponentName, map[string]any{"kind": "static"})
	}

	mass := float32(bodyResolved["mass"].(float64))
	if kind != "dynamic" {
		mass = 0
	}
	var rb *physics.RigidBody
	switch shape.Kind {
	case physics.ShapeCircle:
		rb = physics.NewRigidCircle(offX, offY, shape.Circle.R, mass)
	case physics.ShapeBox:
		rb = physics.NewRigidBox(offX, offY, shape.Box.W, shape.Box.H, mass)
	default:
		if err := checkShape2DOnBody(od.ID, shape, nil, kind, false); err != nil {
			return err
		}
		rb = physics.NewRigidBody(shape, mass)
	}
	rb.Layer = layerMask
	rb.Mask = maskBits
	rb.Bullet = bodyResolved["bullet"].(bool)
	rb.SurfaceVX = float32(bodyResolved["surfaceVX"].(float64))
	rb.SurfaceVY = float32(bodyResolved["surfaceVY"].(float64))
	rb.SurfaceAngularVel = float32(bodyResolved["surfaceAngularVel"].(float64))
	oneWay := colResolved["oneWay"].(bool)
	rb.OneWay = oneWay
	if matPath, _ := bodyResolved["material"].(string); matPath != "" {
		getMat := ps.physicsMaterialGetter(resolver)
		pm, err := getMat(matPath)
		if err != nil {
			return fmt.Errorf("sceneformat: object %q component %q: %w", od.ID, Body2DComponentName, err)
		}
		pm.ApplyTo(rb)
	}
	applyBody2DMaterialFields(rb, bodyResolved, rawBodyMap)
	if kind == "dynamic" {
		rb.VX = float32(bodyResolved["vx"].(float64))
		rb.VY = float32(bodyResolved["vy"].(float64))
		rb.SetGravityScale(float32(bodyResolved["gravityScale"].(float64)))
	}
	if kind == "kinematic" || kind == "dynamic" {
		node.physVX = float32(bodyResolved["vx"].(float64))
		node.physVY = float32(bodyResolved["vy"].(float64))
	}

	node.hasPhysBody2D = true
	node.physKind = kind
	node.physShapeTpl = shape
	node.physRigidTpl = *rb
	node.physOffX = offX
	node.physOffY = offY
	node.physLayer = layerMask
	node.physMask = maskBits
	node.physOneWay = oneWay
	return nil
}

// buildPooledShape2D builds the one shape a pooled object's collider2d or trigger2d holds, relative to the object's origin, refusing a polygon that splits into several convex pieces.
func buildPooledShape2D(objID, compName string, resolved map[string]any, asx, asy float32) (physics.Shape, float32, float32, error) {
	shapes, offX, offY, err := buildShapes2D(objID, compName, resolved, 0, 0, asx, asy)
	if err != nil {
		return physics.Shape{}, 0, 0, err
	}
	if len(shapes) > 1 {
		return physics.Shape{}, 0, 0, &ComponentError{Object: objID, Component: compName, Field: "points", Msg: fmt.Sprintf("polygon splits into %d convex pieces, but an InstancePool object holds one shape; give it a convex outline of at most %d points", len(shapes), physics.MaxPolygonVertices)}
	}
	return shapes[0], offX, offY, nil
}

// Prewarm ensures at least n recycled slots are ready in p so subsequent Spawn calls perform zero heap allocations.
func (p *InstancePool) Prewarm(n int) error {
	if p == nil {
		return errors.New("sceneformat: Prewarm on nil InstancePool")
	}
	if n < 0 {
		return fmt.Errorf("sceneformat: Prewarm count %d must be non-negative", n)
	}
	maxSlots := MaxResolvedObjects / max(1, len(p.nodes))
	if n > maxSlots {
		return fmt.Errorf("sceneformat: Prewarm count %d exceeds maximum of %d slots", n, maxSlots)
	}
	for len(p.free) < n {
		slot := p.newSlot()
		p.free = append(p.free, slot)
	}
	return nil
}

// Active returns how many instances from p are currently live in its BuiltScene.
func (p *InstancePool) Active() int {
	if p == nil {
		return 0
	}
	return p.active
}

// Available returns how many pre-allocated recycled slots are waiting in p.
func (p *InstancePool) Available() int {
	if p == nil {
		return 0
	}
	return len(p.free)
}

// Free removes inst from p's BuiltScene and returns its slot to p. It returns false if inst is nil, already freed, or does not belong to p.
func (p *InstancePool) Free(inst *Instance) bool {
	if p == nil || p.scene == nil || inst == nil || inst.Root == nil {
		return false
	}
	if inst.Root.poolSlot == nil || inst.Root.poolSlot.pool != p {
		return false
	}
	return p.scene.Free(inst.Root.ID)
}

func (p *InstancePool) newSlot() *instancePoolSlot {
	nNodes := len(p.nodes)
	// Pick a unique prefix for this slot.
	var prefix string
	for {
		p.nextID++
		cand := p.base + "#" + strconv.Itoa(p.nextID)
		if p.scene.idTaken(cand, p.signals) {
			continue
		}
		taken := false
		for _, oid := range p.origIDs {
			if p.scene.idTaken(cand+"/"+oid, p.signals) {
				taken = true
				break
			}
		}
		if !taken {
			prefix = cand
			break
		}
	}
	if p.scene.prefixCounters == nil {
		p.scene.prefixCounters = make(map[string]int)
	}
	if p.nextID > p.scene.prefixCounters[p.base] {
		p.scene.prefixCounters[p.base] = p.nextID
	}

	slot := &instancePoolSlot{
		pool:       p,
		prefix:     prefix,
		ids:        make([]string, nNodes),
		docs:       make([]ObjectDoc, nNodes),
		childBufs:  make([][]ObjectDoc, nNodes),
		bos:        make([]*BuiltObject, nNodes),
		boChildBuf: make([][]*BuiltObject, nNodes),
		sprites:    make([]*sprite.Sprite, nNodes),
		lights:     make([]*lights2d.Light, nNodes),
		physBodies: make([]*physicsBinding2D, nNodes),
		physTrigs:  make([]*physicsBinding2D, nNodes),
		evNames:    make([]map[string]memberRef, nNodes),
		allDocs:    make([]*ObjectDoc, nNodes),
	}
	if p.hasPathAgent {
		slot.controllers = make([]*objectControllers, nNodes)
	}
	if p.world != nil {
		slot.instance.Entities = make(map[string]entities.Entity, nNodes)
		slot.entityVals = make([]entities.Entity, nNodes)
	}

	// Count children per node so each node's child slice has exact capacity.
	childCounts := make([]int, nNodes)
	for i := 1; i < nNodes; i++ {
		childCounts[p.nodes[i].parentIdx]++
	}
	for i := 0; i < nNodes; i++ {
		if i == 0 {
			slot.ids[i] = prefix
		} else {
			slot.ids[i] = prefix + "/" + p.nodes[i].origID
		}
		if childCounts[i] > 0 {
			slot.childBufs[i] = make([]ObjectDoc, childCounts[i])
			slot.boChildBuf[i] = make([]*BuiltObject, 0, childCounts[i])
		}
		node := &p.nodes[i]
		slot.docs[i] = cloneObjectFields(&node.template)
		slot.docs[i].ID = slot.ids[i]
		slot.evNames[i] = node.evNames

		bo := &BuiltObject{
			ID:       slot.ids[i],
			Layer:    p.layer.Name,
			scene:    p.scene,
			Atlas:    node.atlas,
			Material: node.material,
			world:    p.world,
			signals:  p.signals,
			freed:    true,
		}
		if i == 0 {
			bo.poolSlot = slot
		}
		if node.hasSprite {
			sp := sprite.NewSprite(node.frame)
			slot.sprites[i] = &sp
			bo.Sprite = &sp
		}
		if node.hasLight2D {
			l := node.lightTpl
			slot.lights[i] = &l
		}
		if node.hasPathAgent {
			slot.controllers[i] = &objectControllers{
				bo:           bo,
				hasPathAgent: true,
			}
		}
		slot.bos[i] = bo
		if i > 0 {
			pIdx := node.parentIdx
			bo.Parent = slot.bos[pIdx]
			slot.boChildBuf[pIdx] = append(slot.boChildBuf[pIdx], bo)
		}
	}
	for i := 0; i < nNodes; i++ {
		slot.bos[i].Children = slot.boChildBuf[i]
	}

	// Pre-allocate 2D physics bindings for pooled nodes.
	if p.scene.Physics != nil {
		for i := 1; i < nNodes; i++ {
			node := &p.nodes[i]
			bo := slot.bos[i]
			if node.hasPhysTrig2D {
				tr := p.scene.Physics.makeTrigger2D(bo.ID, node.trigComp, node.trigShapeTpl, node.trigLayer, node.trigMask)
				tr.Area = node.trigArea
				slot.physTrigs[i] = &physicsBinding2D{
					bo:                bo,
					offsetX:           node.trigOffX,
					offsetY:           node.trigOffY,
					isTrigger:         true,
					trigger:           tr,
					triggerComp:       node.trigComp,
					hasPointGravity:   node.trigHasPointGrav,
					localGravPointX:   node.trigLocalGravX,
					localGravPointY:   node.trigLocalGravY,
					localGravUnitDist: node.trigBaseUnitDist,
				}
			}
			if node.hasPhysBody2D {
				body := &physics.Body{
					Tag:      bo.ID,
					Shape:    node.physShapeTpl,
					Layer:    node.physLayer,
					Mask:     node.physMask,
					OneWay:   node.physOneWay,
					VX:       node.physVX,
					VY:       node.physVY,
					UserData: bo,
				}
				rb := new(physics.RigidBody)
				*rb = node.physRigidTpl
				rb.Tag = bo.ID
				rb.UserData = bo
				slot.physBodies[i] = &physicsBinding2D{
					bo:      bo,
					kind:    node.physKind,
					body:    body,
					rigid:   rb,
					offsetX: node.physOffX,
					offsetY: node.physOffY,
				}
			}
		}
	}

	// Pre-allocate Signals bindings, timers, and ConnectionDocs.
	if len(p.conns) > 0 {
		slot.conns = make([]ConnectionDoc, len(p.conns))
		slot.bindings = make([]*binding, len(p.conns))
		for i, ct := range p.conns {
			cd := ct.doc
			cd.From = slot.ids[ct.srcIdx]
			targetID := ct.targetID
			if ct.dstIdx >= 0 {
				cd.To = slot.ids[ct.dstIdx]
				targetID = cd.To
			}
			slot.conns[i] = cd
			slot.bindings[i] = &binding{
				index:     i,
				targetID:  targetID,
				event:     ct.ev,
				handler:   ct.hm,
				fn:        ct.fn,
				builtinFn: ct.builtinFn,
				args:      ct.args,
				argExprs:  ct.argExprs,
				once:      ct.once,
				when:      ct.when,
				dedupKey:  connDedupKey(cd.From, ct.ev.key(), cd.To, ct.hm.key(), cd.Args, cd.When),
			}
		}
	}
	for i := 1; i < nNodes; i++ {
		if p.nodes[i].hasTimer {
			slot.timers = append(slot.timers, &sceneTimer{
				id:      slot.ids[i],
				seconds: p.nodes[i].timerSeconds,
				oneShot: p.nodes[i].timerOneShot,
			})
		}
	}

	slot.instance.Prefix = prefix
	slot.instance.Root = slot.bos[0]
	return slot
}

func (p *InstancePool) returnSlot(slot *instancePoolSlot) {
	if p == nil || slot == nil {
		return
	}
	if p.active > 0 {
		p.active--
	}
	for i, bo := range slot.bos {
		bo.Parent = nil
		if len(bo.Children) > 0 {
			clear(bo.Children)
		}
		if len(slot.boChildBuf[i]) > 0 {
			clear(slot.boChildBuf[i])
			slot.boChildBuf[i] = slot.boChildBuf[i][:0]
		}
		bo.Children = slot.boChildBuf[i]
	}
	if slot.instance.Entities != nil {
		clear(slot.instance.Entities)
	}
	for i := range slot.entityVals {
		slot.entityVals[i] = entities.Zero
	}
	p.free = append(p.free, slot)
}

// Spawn activates one instance from p at local position (x, y) on p's layer (and optional parent) with zero steady-state heap allocations once p is warmed up.
func (p *InstancePool) Spawn(x, y float32) (*Instance, error) {
	if p == nil || p.scene == nil || p.scene.Doc == nil {
		return nil, errors.New("sceneformat: Spawn on nil InstancePool")
	}
	if !isFinite(x) || !isFinite(y) {
		return nil, fmt.Errorf("sceneformat: spawn position (%v, %v) must be finite", x, y)
	}
	if len(p.scene.Objects)+len(p.nodes) > MaxResolvedObjects {
		return nil, fmt.Errorf("sceneformat: spawn exceeds maximum of %d objects", MaxResolvedObjects)
	}
	var parent *BuiltObject
	if p.parentID != "" {
		parent = p.scene.Objects[p.parentID]
		if parent.isDead() {
			return nil, fmt.Errorf("sceneformat: parent object %q not found", p.parentID)
		}
	}
	if p.world != nil && p.world.Disposed() {
		return nil, fmt.Errorf("sceneformat: spawn: %w", entities.ErrWorldDisposed)
	}

	var slot *instancePoolSlot
	if n := len(p.free); n > 0 {
		slot = p.free[n-1]
		p.free[n-1] = nil
		p.free = p.free[:n-1]
	} else {
		slot = p.newSlot()
	}

	s := p.scene
	bl := p.layer
	nNodes := len(p.nodes)

	// Re-seed ObjectDocs from compiled templates into slot.docs & slot.childBufs (0 allocs).
	slot.docs[0].ID = slot.ids[0]
	slot.docs[0].X = x
	slot.docs[0].Y = y
	slot.docs[0].ZAsRelative = true
	slot.docs[0].Children = slot.childBufs[0]

	childPos := [64]int{}
	var childPosSlice []int
	if nNodes <= len(childPos) {
		childPosSlice = childPos[:nNodes]
	} else {
		childPosSlice = make([]int, nNodes)
	}
	for i := 0; i < nNodes; i++ {
		slot.boChildBuf[i] = slot.boChildBuf[i][:0]
	}
	for i := 1; i < nNodes; i++ {
		tpl := &p.nodes[i].template
		d := &slot.docs[i]
		d.X, d.Y, d.PosZ = tpl.X, tpl.Y, tpl.PosZ
		d.OriginX, d.OriginY = tpl.OriginX, tpl.OriginY
		d.Rotation, d.RotX, d.RotY, d.RotZ = tpl.Rotation, tpl.RotX, tpl.RotY, tpl.RotZ
		d.ScaleX, d.ScaleY, d.ScaleZ = tpl.ScaleX, tpl.ScaleY, tpl.ScaleZ
		d.SkewX, d.SkewY = tpl.SkewX, tpl.SkewY
		d.FlipX, d.FlipY = tpl.FlipX, tpl.FlipY
		d.Alpha = tpl.Alpha
		d.Z = tpl.Z
		d.TopLevel = tpl.TopLevel
		d.ZAsRelative = tpl.ZAsRelative
		d.YSort = tpl.YSort
		d.YSortOrigin = tpl.YSortOrigin
		d.Children = slot.childBufs[i]
		pIdx := p.nodes[i].parentIdx
		slot.bos[i].Parent = slot.bos[pIdx]
		slot.boChildBuf[pIdx] = append(slot.boChildBuf[pIdx], slot.bos[i])
	}
	for i := 0; i < nNodes; i++ {
		slot.bos[i].Children = slot.boChildBuf[i]
	}
	for i := 1; i < nNodes; i++ {
		pIdx := p.nodes[i].parentIdx
		slot.childBufs[pIdx][childPosSlice[pIdx]] = slot.docs[i]
		childPosSlice[pIdx]++
	}
	slot.docs[0].Children = slot.childBufs[0]

	// Append rootDoc to parent.Doc.Children or bl.Doc.Objects and rebind all Doc pointers.
	rootBO := slot.bos[0]
	rootBO.Parent = parent
	if parent != nil {
		parent.Doc.Children = append(parent.Doc.Children, slot.docs[0])
		parent.Children = append(parent.Children, rootBO)
		s.rebindSliceDocs(parent.Children, parent.Doc.Children)
	} else {
		bl.Doc.Objects = append(bl.Doc.Objects, slot.docs[0])
		bl.Objects = append(bl.Objects, rootBO)
		s.rebindSliceDocs(bl.Objects, bl.Doc.Objects)
	}

	// Reset BuiltObjects, transforms, sprites, lights, physics, and register into BuiltScene.
	for i := 0; i < nNodes; i++ {
		bo := slot.bos[i]
		bo.freed = false
		bo.pendingFree = false
		bo.freeing = false
		bo.world = p.world
		bo.signals = p.signals
		od := bo.Doc
		slot.allDocs[i] = od
		bo.World = od.LocalTransform()
		if bo.Parent != nil && !od.TopLevel {
			bo.World = bo.Parent.World.Mul(bo.World)
		}
		z := bo.computeWorldZ()
		_ = bo.computeAppearance(bo.Parent, od, s.visTable)
		if bo.Sprite != nil {
			sp := bo.Sprite
			node := &p.nodes[i]
			sp.Frame = node.frame
			if bo.Parent == nil || od.TopLevel {
				sp.X, sp.Y, sp.Rotation, sp.ScaleX, sp.ScaleY = od.clampedTransform2D()
				sp.SkewX, sp.SkewY = od.SkewX, od.SkewY
			} else {
				sp.X, sp.Y, sp.Rotation, sp.ScaleX, sp.ScaleY, sp.SkewX, sp.SkewY = decomposeSpriteTransform(bo.World)
			}
			sp.OriginX, sp.OriginY = od.SpriteOrigin(sp.Frame)
			sp.FlipX, sp.FlipY = od.FlipX, od.FlipY
			sp.Z = z
			bo.syncSpriteAppearance()
			if bo.Material != nil {
				s.materialed = append(s.materialed, bo)
			}
			bl.insertDrawable(layerDrawable{z: z, sprite: bo})
		}
		if l := slot.lights[i]; l != nil {
			node := &p.nodes[i]
			*l = node.lightTpl
			wp := bo.World.TransformPoint(math2d.V2(node.lightOffX, node.lightOffY))
			l.X = wp.X
			l.Y = wp.Y
			if l.ConeSpread != 0 {
				sinD, cosD := math.Sincos(float64(node.lightDir))
				dirVec := bo.World.TransformVector(math2d.Vec2{X: float32(cosD), Y: float32(sinD)})
				l.ConeAngle = float32(math.Atan2(float64(dirVec.Y), float64(dirVec.X)))
			}
			s.registerLight2D(bo.ID, l)
		}
		if s.Physics != nil {
			wx, wy, wrot := bo.World.Tx, bo.World.Ty, od.Rotation
			if pos, rot, _, _, ok := bo.World.Decompose(); ok {
				wx, wy, wrot = pos.X, pos.Y, rot
			}
			if b2 := slot.physTrigs[i]; b2 != nil {
				node := &p.nodes[i]
				b2.trigger.Shape = node.trigShapeTpl.Translated(wx, wy)
				b2.trigger.Area = node.trigArea
				b2.syncTriggerAreaPoint()
				s.Physics.addPooled2D(b2)
			}
			if b2 := slot.physBodies[i]; b2 != nil {
				node := &p.nodes[i]
				b2.body.Shape = node.physShapeTpl.Translated(wx, wy)
				b2.body.OneWay = node.physOneWay
				b2.body.VX = node.physVX
				b2.body.VY = node.physVY
				b2.body.UserData = bo
				if b2.rigid != nil {
					*b2.rigid = node.physRigidTpl
					b2.rigid.Tag = bo.ID
					b2.rigid.UserData = bo
					b2.rigid.X = wx + node.physOffX
					b2.rigid.Y = wy + node.physOffY
					b2.rigid.Angle = wrot
					b2.rigid.Shape = node.physShapeTpl.Translated(wx, wy)
				}
				s.Physics.addPooled2D(b2)
			}
		}
		s.Objects[bo.ID] = bo
		s.addObjectGroups(bo)
	}
	if p.hasNavObstacle2D && bl.Visible && bl.Space == SpaceWorld {
		if tm := s.ensureTiledNavMesh2D(); tm != nil {
			tm.Batch(func() {
				for i := 0; i < nNodes; i++ {
					if p.nodes[i].hasNavObstacle2D {
						s.syncNavObstacle2DObject(slot.bos[i])
					}
				}
			})
		}
	}
	if p.hasPathAgent {
		if s.controllerByID == nil {
			s.controllerByID = make(map[string]*objectControllers)
		}
		for i := 1; i < nNodes; i++ {
			if !p.nodes[i].hasPathAgent {
				continue
			}
			oc := slot.controllers[i]
			oc.bo = slot.bos[i]
			oc.hasPathAgent = true
			oc.pathAgent = newPathAgentRuntimeFromSpec(p.nodes[i].pathAgentSpec)
			s.controllers = append(s.controllers, oc)
			s.controllerByID[oc.bo.ID] = oc
			if s.TiledNavMesh2D != nil || s.NavMesh2D != nil {
				oc.pathAgent.ensureAgent(s, oc.bo)
			}
		}
	}

	// Spawn ECS entities if configured (0 allocs once World is warmed up).
	if p.world != nil {
		h := p.world.Hierarchy2D()
		refs := entities.Component[ObjectRef](p.world)
		parentEntity := entities.Zero
		if parent != nil {
			parentEntity = s.findEntity(parent.ID, p.world, p.signals)
		}
		hidden := !bl.Visible
		for i := 0; i < nNodes; i++ {
			bo := slot.bos[i]
			o := bo.Doc
			e := p.world.Spawn()
			if e == entities.Zero {
				p.active++
				s.freeNow(rootBO.ID)
				return nil, objectErr(bl.Name, o.ID, entities.ErrWorldDisposed)
			}
			slot.entityVals[i] = e
			slot.instance.Entities[o.ID] = e
			bo.entity = e
			if s.entityByObj == nil {
				s.entityByObj = make(map[string]entities.Entity)
			}
			s.entityByObj[o.ID] = e
			pEnt := parentEntity
			if i > 0 {
				pEnt = slot.entityVals[p.nodes[i].parentIdx]
			}
			h.SetLocal(e, entities.Transform2D{
				X:        o.X,
				Y:        o.Y,
				Rotation: o.Rotation,
				ScaleX:   o.EffectiveScaleX(),
				ScaleY:   o.EffectiveScaleY(),
				SkewX:    o.SkewX,
				SkewY:    o.SkewY,
				Hidden:   hidden && i == 0 && pEnt == entities.Zero,
				TopLevel: o.TopLevel,
			})
			refs.Set(e, ObjectRef{ID: o.ID, Layer: bl.Name, Entity: e})
			if len(o.Groups) > 0 {
				entities.Set(p.world, e, entities.Groups{Names: o.Groups})
			}
			if pEnt != entities.Zero {
				if err := h.SetParent(e, pEnt, false); err != nil {
					p.active++
					s.freeNow(rootBO.ID)
					return nil, objectErr(bl.Name, o.ID, fmt.Errorf("parent entity: %w", err))
				}
			}
		}
		for i := 0; i < nNodes; i++ {
			if len(p.nodes[i].spawns) == 0 {
				continue
			}
			bo := slot.bos[i]
			o := bo.Doc
			e := slot.entityVals[i]
			for _, task := range p.nodes[i].spawns {
				fields := task.fields
				if len(task.objFields) > 0 {
					fields = maps.Clone(task.fields)
					for _, fname := range task.objFields {
						ref, ok := fields[fname].(ObjectRef)
						if !ok || ref.ID == "" {
							continue
						}
						prefixedID := slot.prefix + "/" + ref.ID
						if target, exists := slot.instance.Entities[prefixedID]; exists {
							fields[fname] = ObjectRef{ID: prefixedID, Layer: bl.Name, Entity: target}
						} else if target := s.findEntity(ref.ID, p.world, p.signals); target != entities.Zero {
							layer := ""
							if tbo := s.Objects[ref.ID]; tbo != nil {
								layer = tbo.Layer
							}
							fields[fname] = ObjectRef{ID: ref.ID, Layer: layer, Entity: target}
						}
					}
				}
				if err := task.spawn(p.world, e, fields); err != nil {
					p.active++
					s.freeNow(rootBO.ID)
					return nil, fmt.Errorf("sceneformat: layer %q object %q component %q: %w", bl.Name, o.ID, task.name, err)
				}
			}
		}
		if p.scripts != nil {
			for i := 0; i < nNodes; i++ {
				sc := p.nodes[i].script
				if sc == nil {
					continue
				}
				bo := slot.bos[i]
				e := slot.entityVals[i]
				if err := p.scripts.BindEntityScript(p.world, e, bo.ID, bl.Name, sc.Path, sc.EffectiveEnabled(), sc.Props); err != nil {
					p.active++
					s.freeNow(rootBO.ID)
					return nil, fmt.Errorf("sceneformat: layer %q object %q script %q: %w", bl.Name, bo.ID, sc.Path, err)
				}
				bo.scripts = p.scripts
			}
		}
	}

	if len(slot.conns) > 0 {
		s.Doc.Connections = append(s.Doc.Connections, slot.conns...)
	}

	if p.signals != nil {
		for i, ct := range p.conns {
			slot.bindings[i].source = slot.allDocs[ct.srcIdx]
			if ct.dstIdx >= 0 {
				slot.bindings[i].target = slot.allDocs[ct.dstIdx]
			} else {
				slot.bindings[i].target = nil
			}
		}
		ti := 0
		for i := 1; i < nNodes; i++ {
			if p.nodes[i].hasTimer {
				slot.timers[ti].remaining = p.nodes[i].timerSeconds
				slot.timers[ti].running = p.nodes[i].timerAutostart
				ti++
			}
		}
		p.signals.addPooled(slot.allDocs, slot.evNames, slot.bindings, slot.timers, slot.ids, slot.entityVals)
	}

	p.active++
	return &slot.instance, nil
}
