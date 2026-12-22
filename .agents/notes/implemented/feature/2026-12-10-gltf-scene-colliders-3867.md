# Agent Note: Scene objects use their model's glTF collider nodes

Status: implemented

## Problem

`gltf.ParseNodeCollider` recognizes Godot-style collider nodes (`-col`, `-colonly`, `-convcolonly`, `-boxcolonly`, ...) and `physics3dgltf.BuildColliders` turns them into static bodies, but scene files used neither end to end. `scenemodel.Build` drew collision-only nodes as ordinary meshes, `sceneformat.BuildPhysics` never read a referenced model's collider nodes (a `body3d` without `collider3d` got a 1x1x1 box), convex nodes became static triangle meshes, and a scene could not put several convex shapes on one body. A tool that writes a convex decomposition into a model, such as Kiln's `kiln mesh -collision decompose`, could not hand it to the engine through the model file alone (#3867).

## Decision

- `scenemodel.Build` makes a scene3d node for every glTF node as before, but attaches no drawable to one `gltf.Node.IsDrawable` reports false for (`pkg/scenemodel/build.go`, `nodeWithConsumed`). Keeping the node keeps `Built.Models[id].Nodes`, animation targets and children intact; only drawing stops. A `modelMesh` selection still draws the mesh it names.
- `physics3dgltf.BuildColliders` builds a convex node as a static `ConvexHull` body whose origin is the middle of the hull's bounds, falling back to the old `TriMeshCollider` when the mesh spans no volume. `ColliderOptions.MaxHullVertices` caps the hull.
- `physics3dgltf.BuildBodyShape(doc, nodes, opts)` gathers collider nodes whose `WorldMatrix` is expressed in a body's frame into one `BodyShape`: a `CompoundChild` per box, sphere, capsule or convex node (reusing `BuildColliders`' primitive fitting), carrying the node's trigger, layer and mask, plus the triangles of triangle-mesh nodes, or hulls of them with `ConcaveAsHull`. `Shape()` returns the lone child's shape or a `ShapeCompound`.
- `sceneformat` (`buildObject3DInto`, shared by `BuildPhysics`, `BuildPhysics3D` and so `scenemodel.BuildPhysics`): an object with `body3d`, no `collider3d`, a `model` without `modelMesh`, `body3d.modelColliders` true (the default) and a resolver that loads models takes its shape from the model's collider nodes. Nodes are walked as `scenemodel.Build` draws them (`walkGLTFObjectNodes`, honoring `modelNode`) and scaled by the object's absolute scale. A `static` body keeps triangle-mesh nodes as one `TriMeshCollider` per object; every other kind gets hulls. A model without collider nodes keeps the default box.
- `collider3d.shapes` (new `FieldColliderShapes3D`, decoded to `[]map[string]any` with defaults filled) lists box, sphere, capsule, cylinder and convex shapes; `buildShape3D` builds them as a compound placed by the component's own offset and rotation. A convex entry's `node` hulls one glTF node of the object's model where the model places it.

## Alternatives considered

- **Build model colliders for every object with a model, even without `body3d`** — matches Godot's import, where `-colonly` alone makes a static body. Rejected because existing scenes with such models would gain colliders and every model would be loaded by `BuildPhysics`; requiring a `body3d` keeps scenes without physics components unchanged, and the body's `kind` decides static, kinematic or dynamic.
- **Let `collider3d` itself be a YAML list** (`collider3d: [{...}, {...}]`) — the literal reading of "a Collider3D list". Rejected because every component value is a mapping in the registry, validation, layer checks, the editor and the JSON schema; a list-valued field follows the existing `FieldJointAxes` pattern and is additive.
- **Hide collider nodes by not creating their scene3d nodes** — simpler, but drops them from `Built.Models[id].Nodes`, which animation players and tools (Kiln reads collider geometry through it) index by glTF node.
- **Error when a dynamic body's model has triangle-mesh nodes** — physically honest, but turns a previously loadable scene (which got a box) into a load error; a hull is the usual engine fallback for a moving concave shape.

## Consequences

- **Benefits**: a model's convex decomposition is a dynamic compound body with no hand-written colliders; collision-only nodes no longer render; explicit `collider3d` components behave exactly as before.
- **Costs and known limits**: a `body3d` object without `collider3d` whose model has collider nodes changes from the default box to the model's shape (opt out with `modelColliders: false`); `BuildPhysics` now loads such objects' models, and a model that fails to load is an error. Per-node friction and restitution overrides apply to each part of the body ([per-collider-node surfaces](2026-12-21-per-collider-node-surfaces-4092.md)). A model rendered at a skinned pose collides at its rest pose. Explicit `collider3d` `convex`/`trimesh` shapes still use the whole model, collision-only nodes included.

## Verification

- `pkg/sceneformat/physics3d_model_colliders_test.go`: a cup decomposed into three `-convcolonly` hulls falls as a compound and a ball comes to rest inside it, on the cup's floor; opt-out, explicit collider, no-resolver and no-`body3d` cases keep their old shapes; static `-colonly` stays a trimesh and a dynamic one becomes a hull; `collider3d.shapes` compounds and its validation.
- `pkg/scenemodel/collider_nodes_test.go`: `Build` draws only drawable nodes and keeps every node; `scenemodel.BuildPhysics` makes the cup a falling compound.
- `pkg/physics3d/physics3dgltf/colliders_test.go`: `TestBuildBodyShapeGathersNodesOntoOneBody` and the convex hull body in `TestGLTFAllColliderShapesWithTransformsAndExtras`.
