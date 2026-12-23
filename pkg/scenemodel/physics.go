package scenemodel

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// DefaultPhysicsStep is the fixed simulation step duration used by Physics.SeekTo when PhysicsSettings.FixedStep is 0 (1/60 s).
const DefaultPhysicsStep = time.Second / 60

// physicsCheckpointInterval is the number of fixed steps between cached World.Save checkpoints used by SeekTo.
const physicsCheckpointInterval int64 = 60

// Physics simulates the 3D rigid bodies, joints, triggers, CSG colliders, and terrain heightfields of a *Built scene, writing dynamic and kinematic poses back into Built.Objects nodes and their ObjectDocs.
type Physics struct {
	// World is the 3D physics world holding all built rigid bodies, joints, triggers, CSG triangle meshes, model triangle meshes, and terrain heightfields.
	World *physics3d.World
	// Bodies maps each scene object ID with a body3d, collider3d, or trigger3d body to its *physics3d.Body in World.
	Bodies map[string]*physics3d.Body
	// TriMeshes maps each scene object ID with a static trimesh collider or CSG collision mesh to its *physics3d.TriMeshCollider in World.
	TriMeshes map[string]*physics3d.TriMeshCollider
	// Heightfields maps each scene object ID with a static heightfield collider to its *physics3d.HeightfieldCollider in World.
	Heightfields map[string]*physics3d.HeightfieldCollider
	// GridMapBodies maps each grid map object with sceneformat.ObjectDoc.GridMapColliders "boxes" to its static box bodies in World, as world3d.GridMap.AddCollidersToWorld makes them; a "mesh" grid map's collider is in TriMeshes.
	GridMapBodies map[string][]*physics3d.Body
	// Joints maps each scene object ID with an active joint3d component to its physics3d.Joint3D in World.
	Joints map[string]physics3d.Joint3D
	// Hitboxes maps the model node path "<objectID>/<bone>" of each skin joint with glTF collider nodes under it (sceneformat.Physics3DHitbox) to the kinematic trigger body in World that follows the joint. A ray cast or overlap query reports it with that path as the body's Tag.
	Hitboxes map[string]*physics3d.Body
	// BeforeStep, if set, is called before every step (including steps replayed by SeekTo) with the step's target simulation time (step * fixedStep on the fixed grid, or simTime + dt for off-grid Step calls), so the caller can pose animated (kinematic) nodes to where they should be at the end of that step, for example by seeking a cutscene timeline.
	BeforeStep func(t time.Duration)

	built       *Built
	fixedStep   time.Duration
	bindings    []*physicsBodyBinding
	jointOrder  []string
	simTime     time.Duration
	curStep     int64
	onFixedGrid bool
	checkpoints []physicsCheckpoint
	hitboxes    []physicsHitbox

	// jointIgnores holds the static collisions each joint disabled, so pruneBrokenJoints can re-enable them.
	jointIgnores map[string]sceneformat.JointStaticIgnore3D
}

// physicsHitbox binds a hitbox body to the scene3d node of its joint.
type physicsHitbox struct {
	node *scene3d.Node
	body *physics3d.Body
}

type physicsBodyBinding struct {
	id           string
	doc          *sceneformat.ObjectDoc
	node         *scene3d.Node
	kind         string // "static", "kinematic", "dynamic", "trigger"
	body         *physics3d.Body
	isTrigger    bool
	nodeDriven   bool
	lastWorldPos math3d.Vec3
	lastWorldRot math3d.Quat
}

type physicsNodeCheckpoint struct {
	local        math3d.Transform
	hasDoc       bool
	docX         float32
	docY         float32
	docZ         float32
	docRX        float32
	docRY        float32
	docRZ        float32
	nodeDriven   bool
	lastWorldPos math3d.Vec3
	lastWorldRot math3d.Quat
}

type physicsCheckpoint struct {
	step       int64
	world      physics3d.WorldSnapshot
	nodes      []physicsNodeCheckpoint
	jointOrder []string
}

// BuildPhysics builds the body3d/collider3d/trigger3d/joint3d/collisionIgnore3d components of the scene b was built from, plus b.CSGColliders, terrain heightfields and the static colliders of grid map objects that set gridMapColliders, into a physics3d world whose dynamic and kinematic bodies drive b.Objects nodes.
//
// CSG colliders enter the world as static triangle meshes at their nodes' pose when BuildPhysics runs (it calls b.RefreshCSGColliders first). They do not follow their nodes afterwards, so a CSG object that moves while the world runs, such as one under a kinematic body or an animated parent, collides where it was when the world was built; build the world again, or give the moving part a collider3d with a kinematic body3d, to collide with it where it is.
//
// glTF collider nodes under a skin joint of a body3d object's model, such as a "<bone>-capsulecolonly" capsule per limb, become Hitboxes that follow their joints' animated world transforms (sceneformat.Physics3DHitbox), instead of a part of the object's body frozen in the bind pose.
//
// An object its data layers leave loaded but not active gets no body or collider. The world keeps the bodies of the objects active when BuildPhysics runs: build it again after Built.SetDataLayer.
//
// settings may be nil (using physics3d defaults, 1/60 s fixed step, and no named layers); any fields set on b.Physics3D (from SceneDoc.Physics3D) override the corresponding 3D project defaults in settings.
// resolver may be nil; when non-nil it takes precedence for .physics.yaml materials, glTF models, and *.terrain.yaml heightfields, falling back to any terrains and ModelResolver (such as *Assets) retained on b.
func BuildPhysics(b *Built, settings *sceneformat.PhysicsSettings, resolver sceneformat.AssetResolver) (*Physics, error) {
	if b == nil {
		return nil, errors.New("scenemodel: BuildPhysics requires a non-nil Built")
	}
	fixedStep := DefaultPhysicsStep
	if settings != nil {
		if settings.FixedStep < 0 {
			return nil, fmt.Errorf("scenemodel: BuildPhysics fixedStep %v must not be negative", settings.FixedStep)
		}
		if settings.FixedStep > 0 {
			fixedStep = settings.FixedStep
		}
	}

	builtTerrains := make(map[string]*world3d.Heightmap, len(b.TerrainList))
	for _, tr := range b.TerrainList {
		if tr != nil && tr.Path != "" && tr.Heightmap != nil {
			builtTerrains[tr.Path] = tr.Heightmap
		}
	}
	for _, tr := range b.Terrains {
		if tr != nil && tr.Path != "" && tr.Heightmap != nil {
			if _, ok := builtTerrains[tr.Path]; !ok {
				builtTerrains[tr.Path] = tr.Heightmap
			}
		}
	}

	compResolver := &physicsAssetResolver{
		caller:        resolver,
		models:        b.models,
		builtTerrains: builtTerrains,
	}

	nodes, order := &b.Nodes3D, b.objectOrder
	var inactive map[string]bool
	if b.dataLayers != nil && len(b.dataLayers.inactive) > 0 {
		// Objects their data layers leave loaded but not active get no body.
		inactive = b.dataLayers.inactive
		active := make(map[string]*scene3d.Node, len(b.Objects))
		for id, n := range b.Objects {
			if !inactive[id] {
				active[id] = n
			}
		}
		nodes = &sceneformat.Nodes3D{Layers: b.Layers, Objects: active, Physics3D: b.Physics3D}
		order = slices.DeleteFunc(slices.Clone(order), func(id string) bool { return inactive[id] })
	}
	built3D, err := sceneformat.BuildPhysics3D(nodes, order, settings, compResolver)
	if err != nil {
		return nil, err
	}
	if b.Physics3D != nil && b.Physics3D.FixedStep != nil {
		if d := b.Physics3D.FixedStepDuration(); d > 0 {
			fixedStep = d
		}
	}

	// Register all CSG TriMeshColliders at their nodes' current pose, in deterministic object-ID order, without mutating b.CSGColliders entries.
	if len(b.CSGColliders) > 0 {
		b.RefreshCSGColliders()
		for _, id := range slices.Sorted(maps.Keys(b.CSGColliders)) {
			tm := b.CSGColliders[id]
			if tm == nil || len(tm.Triangles) == 0 || inactive[id] {
				continue
			}
			cp := *tm
			cp.ID = 0
			stored := built3D.World.AddTriMesh(&cp)
			if _, exists := built3D.TriMeshes[id]; !exists {
				built3D.TriMeshes[id] = stored
			}
		}
	}

	bindings := make([]*physicsBodyBinding, 0, len(built3D.Bindings))
	for _, bind := range built3D.Bindings {
		if bind.IsTrigger || (bind.Kind != "dynamic" && bind.Kind != "kinematic") || bind.Body == nil || bind.Node == nil {
			continue
		}
		wt := bind.Node.WorldTransform()
		bindings = append(bindings, &physicsBodyBinding{
			id:           bind.ObjectID,
			doc:          bind.Doc,
			node:         bind.Node,
			kind:         bind.Kind,
			body:         bind.Body,
			isTrigger:    bind.IsTrigger,
			lastWorldPos: wt.Pos,
			lastWorldRot: wt.Rot,
		})
	}

	hitboxes := make(map[string]*physics3d.Body, len(built3D.Hitboxes))
	var hitboxNodes []physicsHitbox
	for _, h := range built3D.Hitboxes {
		if m := b.Models[h.ObjectID]; m != nil && h.Joint < len(m.Nodes) && m.Nodes[h.Joint] != nil {
			// Model.NodeID is the authority on the path Built.Node resolves.
			h.Body.Tag = m.NodeID(h.ObjectID, h.Joint)
			hitboxNodes = append(hitboxNodes, physicsHitbox{node: m.Nodes[h.Joint], body: h.Body})
		}
		hitboxes[h.Body.Tag] = h.Body
	}

	p := &Physics{
		World:         built3D.World,
		Bodies:        built3D.Bodies,
		TriMeshes:     built3D.TriMeshes,
		Heightfields:  built3D.Heightfields,
		GridMapBodies: built3D.GridMapBodies,
		Joints:        built3D.Joints,
		Hitboxes:      hitboxes,
		hitboxes:      hitboxNodes,
		built:         b,
		fixedStep:     fixedStep,
		bindings:      bindings,
		jointOrder:    slices.Clone(built3D.JointOrder),
		jointIgnores:  built3D.JointStaticIgnores,
		onFixedGrid:   true,
	}
	p.SyncHitboxes()
	p.saveCheckpoint(0)
	return p, nil
}

// Step advances the world by dt and writes each simulated body's pose into its ObjectDoc and into its Built.Objects node's Local transform, relative to the parent node.
func (p *Physics) Step(dt time.Duration) {
	if p == nil || p.World == nil || dt <= 0 {
		return
	}
	nextTime := p.simTime + dt
	if p.onFixedGrid && dt == p.fixedStep {
		nextStep := p.curStep + 1
		nextTime = time.Duration(nextStep) * p.fixedStep
		p.stepOnce(dt, nextTime)
		p.curStep = nextStep
		p.simTime = nextTime
		return
	}
	p.stepOnce(dt, nextTime)
	p.onFixedGrid = false
	p.simTime = nextTime
}

// SeekTo sets every simulated body to its pose at time t (counted from the state captured at build time).
// It steps with the fixed step size (PhysicsSettings.FixedStep, defaulting to DefaultPhysicsStep) and reuses cached snapshots, so SeekTo(t) gives bit-identical poses whether frames are rendered in order, out of order, or repeatedly.
func (p *Physics) SeekTo(t time.Duration) error {
	if p == nil || p.World == nil {
		return errors.New("scenemodel: SeekTo on nil Physics")
	}
	if p.fixedStep <= 0 || len(p.checkpoints) == 0 {
		return errors.New("scenemodel: SeekTo requires a Physics built by BuildPhysics")
	}
	if t < 0 {
		return fmt.Errorf("scenemodel: SeekTo time %v must not be negative", t)
	}
	targetSteps := int64(t / p.fixedStep)
	if targetSteps == 0 {
		if err := p.restoreCheckpoint(p.checkpoints[0]); err != nil {
			return err
		}
		return nil
	}
	if p.onFixedGrid && p.curStep == targetSteps {
		return nil
	}
	if !p.onFixedGrid || targetSteps < p.curStep {
		cp := p.checkpointAtOrBefore(targetSteps)
		if err := p.restoreCheckpoint(cp); err != nil {
			return err
		}
	}
	for p.curStep < targetSteps {
		nextStep := p.curStep + 1
		nextTime := time.Duration(nextStep) * p.fixedStep
		p.stepOnce(p.fixedStep, nextTime)
		p.curStep = nextStep
		p.simTime = nextTime
		if p.curStep%physicsCheckpointInterval == 0 && p.curStep > p.lastCheckpointStep() {
			p.saveCheckpoint(p.curStep)
		}
	}
	return nil
}

func (p *Physics) stepOnce(dt, nextTime time.Duration) {
	if p.BeforeStep != nil {
		p.BeforeStep(nextTime)
	}
	dtSec := float32(dt.Seconds())
	for _, bind := range p.bindings {
		if bind.kind != "kinematic" {
			continue
		}
		curWorld := bind.node.WorldTransform()
		if curWorld.Pos != bind.lastWorldPos || curWorld.Rot != bind.lastWorldRot {
			bind.nodeDriven = true
			newPos := physics3d.Vec3{X: curWorld.Pos.X, Y: curWorld.Pos.Y, Z: curWorld.Pos.Z}
			newRot := normPhysicsQuat(curWorld.Rot)
			if dtSec > 0 {
				bind.body.Vel = newPos.Sub(bind.body.Pos).Scale(1 / dtSec)
				bind.body.AngVel = physics3d.AngularVelocityBetween(bind.body.Rot, newRot, dtSec)
			} else {
				bind.body.Vel = physics3d.Vec3{}
				bind.body.AngVel = physics3d.Vec3{}
			}
			bind.body.Pos = newPos
			bind.body.Rot = newRot
		} else if bind.nodeDriven {
			bind.body.Vel = physics3d.Vec3{}
			bind.body.AngVel = physics3d.Vec3{}
		} else if bind.body.Vel.LenSq() > 0 && dtSec > 0 {
			bind.body.Pos = bind.body.Pos.Add(bind.body.Vel.Scale(dtSec))
		}
	}

	p.syncHitboxes()
	p.World.Step(dt)
	p.pruneBrokenJoints()
	p.syncBodiesToNodes()
	// The step moved the nodes of dynamic and self-moving kinematic bodies, and their joints with them: queries made after Step see the limbs where the bodies now are.
	p.SyncHitboxes()
}

// SyncHitboxes moves every body in Hitboxes to its joint's current world transform, so ray casts and overlap queries made after posing the skeleton (with anim3d.Player.ApplyToNodes, Skin.ApplyPose or a cutscene) and before the next Step see the animated limbs. Step and SeekTo do it on every step, after BeforeStep and again after the step moves the bodies' nodes.
func (p *Physics) SyncHitboxes() {
	if p == nil || p.World == nil || len(p.hitboxes) == 0 {
		return
	}
	p.syncHitboxes()
	p.World.SyncBroadphase()
}

func (p *Physics) syncHitboxes() {
	for _, h := range p.hitboxes {
		wt := h.node.WorldTransform()
		h.body.Pos = physics3d.Vec3{X: wt.Pos.X, Y: wt.Pos.Y, Z: wt.Pos.Z}
		h.body.Rot = normPhysicsQuat(wt.Rot)
	}
}

func (p *Physics) pruneBrokenJoints() {
	if len(p.jointOrder) == 0 {
		return
	}
	events := p.World.JointBreakEvents()
	if len(events) == 0 {
		return
	}
	broken := make(map[physics3d.Joint3D]struct{}, len(events))
	for _, ev := range events {
		if ev.Joint != nil {
			broken[ev.Joint] = struct{}{}
		}
	}
	kept := p.jointOrder[:0]
	var released []string
	for _, id := range p.jointOrder {
		if j, ok := p.Joints[id]; ok {
			if _, isBroken := broken[j]; isBroken {
				delete(p.Joints, id)
				released = append(released, id)
				continue
			}
		}
		kept = append(kept, id)
	}
	clear(p.jointOrder[len(kept):])
	p.jointOrder = kept
	p.releaseJointStaticIgnores(released)
}

// releaseJointStaticIgnores re-enables the static collisions the broken joints ids disabled, except pairs a joint still in jointOrder holds.
func (p *Physics) releaseJointStaticIgnores(ids []string) {
	for _, id := range ids {
		ig, ok := p.jointIgnores[id]
		if !ok {
			continue
		}
		for _, colliderID := range ig.ColliderIDs {
			held := false
			for _, other := range p.jointOrder {
				if o, ok := p.jointIgnores[other]; ok && o.Body == ig.Body && slices.Contains(o.ColliderIDs, colliderID) {
					held = true
					break
				}
			}
			if !held {
				p.World.AllowStaticCollision(ig.Body, colliderID)
			}
		}
	}
}

func (p *Physics) syncBodiesToNodes() {
	for _, bind := range p.bindings {
		if bind.kind == "kinematic" && bind.nodeDriven {
			sceneformat.SyncObjectDocFromNode3D(bind.doc, bind.node)
			wt := bind.node.WorldTransform()
			bind.lastWorldPos = wt.Pos
			bind.lastWorldRot = wt.Rot
			continue
		}
		sceneformat.SyncNode3DFromWorldPose(bind.node, bind.doc, bind.body.Pos, bind.body.Rot)
		if bind.kind == "kinematic" {
			wt := bind.node.WorldTransform()
			bind.lastWorldPos = wt.Pos
			bind.lastWorldRot = wt.Rot
		}
	}
}

func (p *Physics) saveCheckpoint(step int64) {
	nodes := make([]physicsNodeCheckpoint, len(p.bindings))
	for i, bind := range p.bindings {
		nc := physicsNodeCheckpoint{
			local:        bind.node.Local,
			nodeDriven:   bind.nodeDriven,
			lastWorldPos: bind.lastWorldPos,
			lastWorldRot: bind.lastWorldRot,
		}
		if bind.doc != nil {
			nc.hasDoc = true
			nc.docX = bind.doc.X
			nc.docY = bind.doc.Y
			nc.docZ = bind.doc.PosZ
			nc.docRX = bind.doc.RotX
			nc.docRY = bind.doc.RotY
			nc.docRZ = bind.doc.RotZ
		}
		nodes[i] = nc
	}
	p.checkpoints = append(p.checkpoints, physicsCheckpoint{
		step:       step,
		world:      p.World.Save(),
		nodes:      nodes,
		jointOrder: slices.Clone(p.jointOrder),
	})
}

func (p *Physics) restoreCheckpoint(cp physicsCheckpoint) error {
	if err := p.World.Restore(cp.world); err != nil {
		return err
	}
	if p.Joints == nil {
		p.Joints = make(map[string]physics3d.Joint3D, len(cp.jointOrder))
	} else {
		clear(p.Joints)
	}
	wJoints := p.World.Joints()
	p.jointOrder = slices.Clone(cp.jointOrder)
	for i, id := range p.jointOrder {
		if i < len(wJoints) {
			p.Joints[id] = wJoints[i]
		}
	}
	for i, bind := range p.bindings {
		if i >= len(cp.nodes) {
			break
		}
		nc := cp.nodes[i]
		bind.node.Local = nc.local
		bind.node.MarkDirty()
		if nc.hasDoc && bind.doc != nil {
			bind.doc.X = nc.docX
			bind.doc.Y = nc.docY
			bind.doc.PosZ = nc.docZ
			bind.doc.RotX = nc.docRX
			bind.doc.RotY = nc.docRY
			bind.doc.RotZ = nc.docRZ
		}
		bind.nodeDriven = nc.nodeDriven
		bind.lastWorldPos = nc.lastWorldPos
		bind.lastWorldRot = nc.lastWorldRot
	}
	p.curStep = cp.step
	p.simTime = time.Duration(cp.step) * p.fixedStep
	p.onFixedGrid = true
	return nil
}

func (p *Physics) checkpointAtOrBefore(step int64) physicsCheckpoint {
	for i := len(p.checkpoints) - 1; i >= 0; i-- {
		if p.checkpoints[i].step <= step {
			return p.checkpoints[i]
		}
	}
	return p.checkpoints[0]
}

func (p *Physics) lastCheckpointStep() int64 {
	if len(p.checkpoints) == 0 {
		return -1
	}
	return p.checkpoints[len(p.checkpoints)-1].step
}

func normPhysicsQuat(q math3d.Quat) physics3d.Quat {
	if q.LenSq() < 1e-12 {
		return physics3d.QuatIdentity()
	}
	n := q.Norm()
	return physics3d.Quat{X: n.X, Y: n.Y, Z: n.Z, W: n.W}
}

// physicsAssetResolver resolves glTF models, terrain heightfields, and physics materials for BuildPhysics, preferring caller's resolver and falling back to b's built terrains and ModelResolver.
type physicsAssetResolver struct {
	caller        sceneformat.AssetResolver
	models        ModelResolver
	builtTerrains map[string]*world3d.Heightmap
}

func (r *physicsAssetResolver) Model(p string) (*gltf.Document, error) {
	if r.caller != nil {
		if mr, ok := r.caller.(sceneformat.ModelResolver); ok {
			return mr.Model(p)
		}
		if fr, ok := r.caller.(sceneformat.FileResolver); ok {
			return gltf.LoadModelFS(physicsFileResolverFS{fr: fr}, p)
		}
	}
	if r.models != nil {
		return r.models.Model(p)
	}
	return nil, fmt.Errorf("model %q requires a ModelResolver or FileResolver", p)
}

func (r *physicsAssetResolver) Terrain(p string) (*world3d.Heightmap, error) {
	if r.caller != nil {
		if tr, ok := r.caller.(sceneformat.TerrainResolver); ok {
			return tr.Terrain(p)
		}
		if fr, ok := r.caller.(sceneformat.FileResolver); ok {
			hm, _, err := world3d.LoadTerrainFS(physicsFileResolverFS{fr: fr}, p)
			return hm, err
		}
	}
	if hm := r.builtTerrains[p]; hm != nil {
		return hm, nil
	}
	if r.models != nil {
		if tr, ok := r.models.(sceneformat.TerrainResolver); ok {
			return tr.Terrain(p)
		}
		if tr, ok := r.models.(TerrainResolver); ok {
			ta, err := tr.TerrainAsset(p)
			if err != nil {
				return nil, err
			}
			if ta == nil {
				return nil, nil
			}
			return ta.Heightmap, nil
		}
	}
	return nil, fmt.Errorf("terrain %q requires a TerrainResolver or FileResolver", p)
}

// GridMap loads the grid map file p for grid map colliders, preferring the caller's resolver and falling back to b's ModelResolver (such as *Assets).
func (r *physicsAssetResolver) GridMap(p string) (*world3d.GridMapDoc, error) {
	if r.caller != nil {
		if gr, ok := r.caller.(sceneformat.GridMapResolver); ok {
			return gr.GridMap(p)
		}
		if fr, ok := r.caller.(sceneformat.FileResolver); ok {
			data, err := fr.ReadFile(p)
			if err != nil {
				return nil, err
			}
			return world3d.ParseGridMapWith(data, p)
		}
	}
	if r.models != nil {
		if gr, ok := r.models.(sceneformat.GridMapResolver); ok {
			return gr.GridMap(p)
		}
	}
	return nil, fmt.Errorf("gridMap %q requires a GridMapResolver or FileResolver", p)
}

func (r *physicsAssetResolver) PhysicsMaterial(p string) (*resource.PhysicsMaterial, error) {
	if r.caller != nil {
		if pmr, ok := r.caller.(sceneformat.PhysicsMaterialResolver); ok {
			return pmr.PhysicsMaterial(p)
		}
	}
	if r.models != nil {
		if pmr, ok := r.models.(sceneformat.PhysicsMaterialResolver); ok {
			return pmr.PhysicsMaterial(p)
		}
	}
	return nil, fmt.Errorf("physics material %q requires a PhysicsMaterialResolver", p)
}

type physicsFileResolverFS struct {
	fr sceneformat.FileResolver
}

func (f physicsFileResolverFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	data, err := f.fr.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return &physicsMemFile{name: path.Base(name), r: bytes.NewReader(data), size: int64(len(data))}, nil
}

type physicsMemFile struct {
	name string
	r    *bytes.Reader
	size int64
}

func (f *physicsMemFile) Stat() (fs.FileInfo, error) {
	return physicsMemFileInfo{name: f.name, size: f.size}, nil
}
func (f *physicsMemFile) Read(p []byte) (int, error) { return f.r.Read(p) }
func (f *physicsMemFile) Close() error               { return nil }

type physicsMemFileInfo struct {
	name string
	size int64
}

func (fi physicsMemFileInfo) Name() string       { return fi.name }
func (fi physicsMemFileInfo) Size() int64        { return fi.size }
func (fi physicsMemFileInfo) Mode() fs.FileMode  { return 0o444 }
func (fi physicsMemFileInfo) ModTime() time.Time { return time.Time{} }
func (fi physicsMemFileInfo) IsDir() bool        { return false }
func (fi physicsMemFileInfo) Sys() any           { return nil }
