package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// Physics3DBinding records one 3D rigid body or trigger added to a physics3d.World by BuildPhysics3D.
type Physics3DBinding struct {
	// ObjectID is the scene object's ID.
	ObjectID string
	// Doc is the scene object's document record.
	Doc *ObjectDoc
	// Node is the scene3d node bound to Body.
	Node *scene3d.Node
	// Kind is the resolved body motion type ("static", "kinematic", "dynamic", or "trigger").
	Kind string
	// Body is the registered *physics3d.Body in World.
	Body *physics3d.Body
	// IsTrigger reports whether Body is a non-solid trigger sensor.
	IsTrigger bool
	// TriggerComponent names the component ("trigger3d", "collider3d", or "body3d") that produced this trigger, or empty for solid bodies.
	TriggerComponent string
}

// Physics3DWorld holds the 3D physics world and bindings constructed from a scene3d node tree by BuildPhysics3D.
type Physics3DWorld struct {
	// World is the constructed 3D physics world.
	World *physics3d.World
	// Bodies maps object IDs to their registered *physics3d.Body (including 3D triggers).
	Bodies map[string]*physics3d.Body
	// TriMeshes maps object IDs to their registered static *physics3d.TriMeshCollider.
	TriMeshes map[string]*physics3d.TriMeshCollider
	// Heightfields maps object IDs to their registered static *physics3d.HeightfieldCollider.
	Heightfields map[string]*physics3d.HeightfieldCollider
	// GridMapBodies maps the IDs of grid map objects with ObjectDoc.GridMapColliders "boxes" to their static box bodies, in world3d.GridMap.BuildStaticBodies order; a "mesh" grid map's collider is in TriMeshes.
	GridMapBodies map[string][]*physics3d.Body
	// Joints maps joint object IDs to their registered physics3d.Joint3D in World.
	Joints map[string]physics3d.Joint3D
	// JointOrder lists the joint object IDs in the deterministic document order their joints were added to World.
	JointOrder []string
	// JointStaticIgnores maps a joint object ID to the static colliders its bodyA stopped colliding with because its bodyB names their object and collideConnected is false. When the joint breaks or is removed, re-enable each pair with World.AllowStaticCollision unless another joint still holds it, as scenemodel.Physics does.
	JointStaticIgnores map[string]JointStaticIgnore3D
	// Bindings lists every body and trigger binding in build order.
	Bindings []Physics3DBinding
	// Hitboxes lists, in build order, a body for each skin joint of an object's model with glTF collider nodes under it, for objects whose body3d keeps modelColliders on.
	Hitboxes []Physics3DHitbox
}

// JointStaticIgnore3D is a joint's bodyA and the IDs of the static trimesh and heightfield colliders it does not collide with while the joint holds.
type JointStaticIgnore3D struct {
	Body        *physics3d.Body
	ColliderIDs []int
}

// Physics3DHitbox is a body BuildPhysics3D made from the glTF collider nodes under one skin joint of an object's model, such as a capsule per limb named "<bone>-capsulecolonly". Those nodes leave the object's own body, which takes its shape from the model's other collider nodes or, with none, from collider3d's default. The body is a kinematic trigger: ray casts and overlap queries report it, but it never pushes the object's body or anything else. BuildPhysics3D places it where the joint rests; the caller moves it to the joint's animated world transform, as scenemodel.Physics does every step. Its shape is the nodes in the joint's frame, scaled as the joint and the object are when the world is built.
type Physics3DHitbox struct {
	// ObjectID is the scene object whose model holds the joint.
	ObjectID string
	// Joint is the joint's glTF node index in the object's model.
	Joint int
	// Bone is the joint's reference within the model under the rules scenemodel.Model.NodeID follows: its trimmed node name, or "#" and its node index when the name is empty, starts with '#', contains '/' or names another node the object draws. The body's Tag is ObjectID + "/" + Bone, the model node path scenemodel.Built.Node resolves.
	Bone string
	// Body is the registered kinematic trigger body in World.
	Body *physics3d.Body
}

// BuildPhysics3D constructs a physics3d.World directly from the body3d, collider3d, trigger3d, joint3d, and collisionIgnore3d components of nodes, using each node's WorldTransform without requiring a 2D BuiltScene.
// Each node in nodes.Objects is expected to store its *ObjectDoc in Node.UserData, as BuildNodes3D sets it.
// When objectOrder is non-empty, objects are visited in that order; otherwise BuildPhysics3D walks nodes.Layers in sorted layer-name order (depth-first through node children) followed by any remaining nodes.Objects in sorted ID order.
// Collider nodes under a skin joint of an object's model become Hitboxes instead of joining the object's body.
// settings may be nil (using physics3d defaults and no named layers); any fields set on nodes.Physics3D override the corresponding 3D project defaults in settings.
// resolver may be nil unless components reference external .physics.yaml materials, glTF models, or *.terrain.yaml heightfields; when non-nil, it is checked for PhysicsMaterialResolver, ModelResolver, TerrainResolver, and FileResolver.
func BuildPhysics3D(nodes *Nodes3D, objectOrder []string, settings *PhysicsSettings, resolver any) (*Physics3DWorld, error) {
	if nodes == nil {
		return nil, errors.New("sceneformat: BuildPhysics3D requires a non-nil Nodes3D")
	}
	w3 := physics3d.NewWorld()
	var layers *PhysicsLayerTable
	if settings != nil {
		layers = settings.Layers
		if settings.HasGravity3D {
			g := settings.Gravity3D
			if !isFinite(g.X) || !isFinite(g.Y) || !isFinite(g.Z) {
				return nil, fmt.Errorf("sceneformat: BuildPhysics3D gravity3D (%v, %v, %v) must be finite", g.X, g.Y, g.Z)
			}
			w3.Gravity = g
		}
		if settings.SolverIterations3D < 0 {
			return nil, fmt.Errorf("sceneformat: BuildPhysics3D solverIterations3D %d must not be negative", settings.SolverIterations3D)
		}
		if settings.SolverIterations3D > 0 {
			w3.SolverIterations = settings.SolverIterations3D
		}
		if settings.FixedStep < 0 {
			return nil, fmt.Errorf("sceneformat: BuildPhysics3D fixedStep %v must not be negative", settings.FixedStep)
		}
	}
	if nodes.Physics3D != nil {
		if err := validatePhysics3D(nodes.Physics3D); err != nil {
			return nil, err
		}
		nodes.Physics3D.ApplyWorld(w3)
	}

	out := &Physics3DWorld{
		World:         w3,
		Bodies:        make(map[string]*physics3d.Body),
		TriMeshes:     make(map[string]*physics3d.TriMeshCollider),
		Heightfields:  make(map[string]*physics3d.HeightfieldCollider),
		GridMapBodies: make(map[string][]*physics3d.Body),
		Joints:        make(map[string]physics3d.Joint3D),
	}

	assetCache := newPhysics3DAssetCache(resolver)
	getPhysicsMat := newPhysicsMaterialGetter(resolver, make(map[string]*resource.PhysicsMaterial))
	order := resolveNodes3DObjectOrder(nodes, objectOrder)

	type pendingNodeJoint3D struct {
		doc     *ObjectDoc
		world3D math3d.Transform
	}
	var pendingJoints []pendingNodeJoint3D
	var pendingIgnores []*ObjectDoc

	for _, id := range order {
		node := nodes.Objects[id]
		if node == nil {
			continue
		}
		o, _ := node.UserData.(*ObjectDoc)
		if o == nil {
			continue
		}
		world3D := node.WorldTransform()
		col := physics3DCollector{
			world:         w3,
			bodies:        out.Bodies,
			triMeshes:     out.TriMeshes,
			heightfields:  out.Heightfields,
			gridMapBodies: out.GridMapBodies,
			layers:        layers,
			getPhysicsMat: getPhysicsMat,
			assetCache:    assetCache,
			onBody: func(kind string, stored *physics3d.Body, isTrigger bool, triggerComp string) {
				out.Bindings = append(out.Bindings, Physics3DBinding{
					ObjectID:         o.ID,
					Doc:              o,
					Node:             node,
					Kind:             kind,
					Body:             stored,
					IsTrigger:        isTrigger,
					TriggerComponent: triggerComp,
				})
			},
			onHitbox: func(h Physics3DHitbox) { out.Hitboxes = append(out.Hitboxes, h) },
		}
		if err := buildObject3DInto(&col, o, world3D); err != nil {
			return nil, err
		}
		if _, hasJoint := o.Components[Joint3DComponentName]; hasJoint {
			pendingJoints = append(pendingJoints, pendingNodeJoint3D{doc: o, world3D: world3D})
		}
		if _, hasIgnore := o.Components[CollisionIgnore3DComponentName]; hasIgnore {
			pendingIgnores = append(pendingIgnores, o)
		}
	}

	for _, pj := range pendingJoints {
		j, _, _, ignored, err := buildJoint3DFromTargets(jointTargets3D{bodies: out.Bodies, triMeshes: out.TriMeshes, heightfields: out.Heightfields}, pj.doc, pj.world3D)
		if err != nil {
			return nil, err
		}
		if j != nil {
			if len(ignored.ids) > 0 {
				for _, id := range ignored.ids {
					w3.IgnoreStaticCollision(ignored.body, id)
				}
				if out.JointStaticIgnores == nil {
					out.JointStaticIgnores = make(map[string]JointStaticIgnore3D)
				}
				out.JointStaticIgnores[pj.doc.ID] = JointStaticIgnore3D{Body: ignored.body, ColliderIDs: ignored.ids}
			}
			w3.AddJoint(j)
			out.Joints[pj.doc.ID] = j
			out.JointOrder = append(out.JointOrder, pj.doc.ID)
		}
	}
	for _, o := range pendingIgnores {
		bodyAID, bodyBID, err := resolveCollisionIgnore3DBodies(out.Bodies, o.ID, o.Components[CollisionIgnore3DComponentName])
		if err != nil {
			return nil, err
		}
		w3.IgnoreCollision(out.Bodies[bodyAID], out.Bodies[bodyBID])
	}

	return out, nil
}

func resolveNodes3DObjectOrder(nodes *Nodes3D, explicit []string) []string {
	if len(explicit) > 0 {
		return explicit
	}
	if len(nodes.Objects) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(nodes.Objects))
	order := make([]string, 0, len(nodes.Objects))
	var walk func(n *scene3d.Node)
	walk = func(n *scene3d.Node) {
		if n == nil {
			return
		}
		if o, ok := n.UserData.(*ObjectDoc); ok && o != nil && !seen[o.ID] && nodes.Objects[o.ID] == n {
			seen[o.ID] = true
			order = append(order, o.ID)
		}
		for _, ch := range n.Children() {
			walk(ch)
		}
	}
	for _, layerName := range slices.Sorted(maps.Keys(nodes.Layers)) {
		walk(nodes.Layers[layerName])
	}
	if len(order) < len(nodes.Objects) {
		for _, id := range slices.Sorted(maps.Keys(nodes.Objects)) {
			if !seen[id] {
				walk(nodes.Objects[id])
			}
		}
	}
	return order
}

// SyncNode3DFromWorldPose converts the world-space pose (pos, rot) into node's parent-local space, updates node.Local.Pos and node.Local.Rot while preserving node.Local.Scale, marks node dirty, and writes the matching local position and XYZ Euler rotation onto doc when doc is non-nil.
func SyncNode3DFromWorldPose(node *scene3d.Node, doc *ObjectDoc, pos physics3d.Vec3, rot physics3d.Quat) {
	if node == nil {
		return
	}
	localPos := math3d.Vec3{X: pos.X, Y: pos.Y, Z: pos.Z}
	localRot := math3d.Quat{X: rot.X, Y: rot.Y, Z: rot.Z, W: rot.W}
	if localRot.LenSq() < 1e-12 {
		localRot = math3d.QuatIdentity()
	} else {
		localRot = localRot.Norm()
	}
	if parent := node.Parent(); parent != nil {
		pw := parent.WorldTransform()
		pRot := pw.Rot
		if pRot.LenSq() < 1e-12 {
			pRot = math3d.QuatIdentity()
		} else {
			pRot = pRot.Norm()
		}
		invParentRot := pRot.Inverse()
		rel := invParentRot.RotateVec3(localPos.Sub(pw.Pos))
		if pw.Scale.X != 0 {
			rel.X /= pw.Scale.X
		}
		if pw.Scale.Y != 0 {
			rel.Y /= pw.Scale.Y
		}
		if pw.Scale.Z != 0 {
			rel.Z /= pw.Scale.Z
		}
		localPos = rel
		localRot = invParentRot.Mul(localRot).Norm()
	}
	node.Local.Pos = localPos
	node.Local.Rot = localRot
	node.MarkDirty()
	SyncObjectDocFromNode3D(doc, node)
}

// SyncObjectDocFromNode3D writes node.Local.Pos and node.Local.Rot (as XYZ Euler angles matching ObjectLocalTransform3D) onto doc.
func SyncObjectDocFromNode3D(doc *ObjectDoc, node *scene3d.Node) {
	if doc == nil || node == nil {
		return
	}
	doc.X = node.Local.Pos.X
	doc.Y = node.Local.Pos.Y
	doc.PosZ = node.Local.Pos.Z
	q := node.Local.Rot
	if q.LenSq() < 1e-12 {
		q = math3d.QuatIdentity()
	} else {
		q = q.Norm()
	}
	rx, ry, rz := quatToEulerXYZ(physics3d.Quat{X: q.X, Y: q.Y, Z: q.Z, W: q.W})
	doc.RotX = rx
	doc.RotY = ry
	doc.RotZ = rz
}
