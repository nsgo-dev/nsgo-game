package sceneformat

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// CollisionIgnore3DComponent returns the ComponentType schema for the built-in "collisionIgnore3d" component, which turns off collision between two 3D bodies (such as a ragdoll's upper arm and chest) while both keep colliding with every other body.
func CollisionIgnore3DComponent() ComponentType {
	return ComponentType{
		Name: CollisionIgnore3DComponentName,
		Doc:  "Turns off collision and trigger detection between two 3D bodies; both still collide with every other body.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: PhysicsComponentVersion, Min: Float64(PhysicsComponentVersion), Max: Float64(PhysicsComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "bodyA", Kind: FieldObject, Default: "", Doc: "Object ID of the first 3D body; empty uses this object."},
			{Name: "bodyB", Kind: FieldObject, Default: "", Doc: "Object ID of the second 3D body (required)."},
		},
	}
}

// collisionIgnoreBinding3D records one collisionIgnore3d component registered in a PhysicsScene, so the pair can be ignored again when either body is removed and re-added at runtime.
type collisionIgnoreBinding3D struct {
	objectID string
	bodyAID  string
	bodyBID  string
}

// resolveCollisionIgnore3DComponent checks a raw collisionIgnore3d component on object objID and returns the IDs of the two bodies it names, with an empty bodyA meaning objID.
func resolveCollisionIgnore3DComponent(objID string, raw any) (bodyAID, bodyBID string, err error) {
	resolved, err := resolvePhysicsComponent(objID, CollisionIgnore3DComponentName, raw)
	if err != nil {
		return "", "", err
	}
	bodyARef, _ := resolved["bodyA"].(ObjectRef)
	bodyBRef, _ := resolved["bodyB"].(ObjectRef)
	bodyBID = bodyBRef.ID
	if bodyBID == "" {
		return "", "", &ComponentError{Object: objID, Component: CollisionIgnore3DComponentName, Field: "bodyB", Msg: "bodyB is required"}
	}
	bodyAID = bodyARef.ID
	if bodyAID == "" {
		bodyAID = objID
	}
	if bodyAID == bodyBID {
		return "", "", &ComponentError{Object: objID, Component: CollisionIgnore3DComponentName, Field: "bodyB", Msg: fmt.Sprintf("bodyA and bodyB both name %q", bodyAID)}
	}
	return bodyAID, bodyBID, nil
}

// resolveCollisionIgnore3DBodies resolves a raw collisionIgnore3d component on object objID like resolveCollisionIgnore3DComponent and also requires both named bodies to be in bodies.
func resolveCollisionIgnore3DBodies(bodies map[string]*physics3d.Body, objID string, raw any) (bodyAID, bodyBID string, err error) {
	bodyAID, bodyBID, err = resolveCollisionIgnore3DComponent(objID, raw)
	if err != nil {
		return "", "", err
	}
	if bodies[bodyAID] == nil {
		return "", "", &ComponentError{Object: objID, Component: CollisionIgnore3DComponentName, Field: "bodyA", Msg: fmt.Sprintf("unknown 3D body %q", bodyAID)}
	}
	if bodies[bodyBID] == nil {
		return "", "", &ComponentError{Object: objID, Component: CollisionIgnore3DComponentName, Field: "bodyB", Msg: fmt.Sprintf("unknown 3D body %q", bodyBID)}
	}
	return bodyAID, bodyBID, nil
}

// registerCollisionIgnore3D turns off collision between the two bodies bo's collisionIgnore3d component names, failing when either is not a 3D body in ps.
func (ps *PhysicsScene) registerCollisionIgnore3D(bo *BuiltObject) error {
	bodyAID, bodyBID, err := resolveCollisionIgnore3DBodies(ps.Bodies3D, bo.ID, bo.Doc.Components[CollisionIgnore3DComponentName])
	if err != nil {
		return err
	}
	ps.World3D.IgnoreCollision(ps.Bodies3D[bodyAID], ps.Bodies3D[bodyBID])
	ps.ignores3D = append(ps.ignores3D, collisionIgnoreBinding3D{objectID: bo.ID, bodyAID: bodyAID, bodyBID: bodyBID})
	return nil
}

// registerSingleCollisionIgnore3D registers bo's collisionIgnore3d component during incremental activation (data layer changes, Streamer cells, runtime spawns). A named body that does not exist yet, either because its object is inactive or because it arrives later (a later sibling in a staged batch, another data layer or cell), leaves the pair recorded, and reapplyCollisionIgnores3D ignores it once both bodies exist. Only a name that resolves to a live, active object without a 3D body fails.
func (ps *PhysicsScene) registerSingleCollisionIgnore3D(bo *BuiltObject) error {
	bodyAID, bodyBID, err := resolveCollisionIgnore3DComponent(bo.ID, bo.Doc.Components[CollisionIgnore3DComponentName])
	if err != nil {
		return err
	}
	if ps.Bodies3D[bodyAID] != nil && ps.Bodies3D[bodyBID] != nil {
		return ps.registerCollisionIgnore3D(bo)
	}
	for _, f := range []struct{ field, id string }{{"bodyA", bodyAID}, {"bodyB", bodyBID}} {
		if ps.Bodies3D[f.id] == nil && ps.isActiveSceneObject(f.id) {
			return &ComponentError{Object: bo.ID, Component: CollisionIgnore3DComponentName, Field: f.field, Msg: fmt.Sprintf("unknown 3D body %q", f.id)}
		}
	}
	ps.ignores3D = append(ps.ignores3D, collisionIgnoreBinding3D{objectID: bo.ID, bodyAID: bodyAID, bodyBID: bodyBID})
	return nil
}

// isActiveSceneObject reports whether id names a live scene object that is currently active.
func (ps *PhysicsScene) isActiveSceneObject(id string) bool {
	if ps.Scene == nil {
		return false
	}
	target := ps.Scene.Objects[id]
	return target != nil && !target.isDead() && target.Active()
}

// reapplyCollisionIgnores3D ignores again every registered pair that names bodyID once both of its bodies exist, because physics3d.World.RemoveBody forgets the ignored pairs of a removed body.
func (ps *PhysicsScene) reapplyCollisionIgnores3D(bodyID string) {
	for _, ib := range ps.ignores3D {
		if ib.bodyAID != bodyID && ib.bodyBID != bodyID {
			continue
		}
		a, b := ps.Bodies3D[ib.bodyAID], ps.Bodies3D[ib.bodyBID]
		if a != nil && b != nil {
			ps.World3D.IgnoreCollision(a, b)
		}
	}
}

// removeCollisionIgnoresForObject3D drops the pairs registered by objectID's collisionIgnore3d component and lets their bodies collide again unless another registered component still names the same pair. Pairs that merely name objectID's body stay registered, so they are ignored again when that body is re-added.
func (ps *PhysicsScene) removeCollisionIgnoresForObject3D(objectID string) {
	if ps == nil || objectID == "" || len(ps.ignores3D) == 0 {
		return
	}
	var dropped []collisionIgnoreBinding3D
	kept := ps.ignores3D[:0]
	for _, ib := range ps.ignores3D {
		if ib.objectID == objectID {
			dropped = append(dropped, ib)
			continue
		}
		kept = append(kept, ib)
	}
	clear(ps.ignores3D[len(kept):])
	ps.ignores3D = kept
	for _, ib := range dropped {
		a, b := ps.Bodies3D[ib.bodyAID], ps.Bodies3D[ib.bodyBID]
		if a == nil || b == nil || ps.World3D == nil || ps.collisionIgnorePairRegistered3D(ib.bodyAID, ib.bodyBID) {
			continue
		}
		ps.World3D.AllowCollision(a, b)
	}
}

// collisionIgnorePairRegistered3D reports whether a registered collisionIgnore3d component names the unordered pair (idA, idB).
func (ps *PhysicsScene) collisionIgnorePairRegistered3D(idA, idB string) bool {
	for _, ib := range ps.ignores3D {
		if (ib.bodyAID == idA && ib.bodyBID == idB) || (ib.bodyAID == idB && ib.bodyBID == idA) {
			return true
		}
	}
	return false
}
