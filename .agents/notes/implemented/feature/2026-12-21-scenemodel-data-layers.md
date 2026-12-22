# Agent Note: scenemodel builds and switches scene data layers

Status: implemented

## Problem

Scene data layers (#1728) were honoured only by `sceneformat.BuiltScene`. `scenemodel.BuildWith` built every object into a `scene3d.Node` whatever its layers, so an `unloaded` or editor-only layer shipped visible content in a 3D level, and `*scenemodel.Built` had no way to switch a layer (#4171). The same scene file behaved differently depending on which builder loaded it, and Kiln's `-data-layers` export of 3D levels did nothing in a 3D game.

## Decision

- `BuildWith` applies the rules `BuiltScene` applies to the same document (`pkg/scenemodel/datalayer.go`): an object's effective state is the lowest effective state of the layers it and its ancestors list, a layer's is the lower of its own and its parent layer's. It builds the nodes of the whole document with `sceneformat.BuildNodes3D`, then prunes the subtrees of unloaded and editor-only objects before the builder walk, so they get no geometry. Object nodes keep pointing into the caller's document; the document is never cloned.
- A loaded (inactive) object is built with its node disabled (`scene3d.Node.Enabled` false). Every consumer already skips disabled nodes (`AppendDrawItems`, the Renderer's parts, lights, decals, fog, probes, picking), and `BuildPhysics` filters the inactive IDs out of the `Nodes3D` and object order it passes to `sceneformat.BuildPhysics3D` and skips their CSG colliders.
- Editor-only layers (`DataLayerDoc.EditorOnly`, also through a parent layer) are always left out, as `PartitionScene` strips them from build output. `BuildOptions.IgnoreDataLayers` builds every object as if the scene declared no data layers; the editor's 3D viewport (`pkg/editor/scene3d.go`) sets it, so objects of unloaded, loaded and editor-only layers stay visible and pickable for editing, as they were before this change and as the 2D editor shows them.
- `(*Built).SetDataLayer(name, state)` and `DataLayerState(name)` mirror `BuiltScene`. Each object that lists data layers is a blueprint (layer, parent, document pointer, inherited layer list, document path). Raising a layer's state builds the blueprints that leave unloaded with the `builder` `BuildWith` keeps (so caches and MeshID/MaterialID numbering continue), using the new `sceneformat.NewObjectNode3D` for their nodes, then runs the finalizers (envelope skins, CSG colliders, cloths against `activeDoc`, emitter transforms, pick colliders). Lowering it detaches and disables the subtree and removes its entries from `Objects`, every per-object map and every list. A single call only raises or only lowers one layer, so it either loads or unloads.
- `Built.lists` enumerates every node-keyed list of `Built` (including `Lines`, `PointClouds` and `Sockets`); a new list on `Built` must join it, or unloading leaves its entries behind. `TestDataLayerListsCoverBuilt` fills every exported `Built` list whose entries carry a `*scene3d.Node` and fails when `lists` does not prune one.
- Lists keep depth-first document order: new entries are merged by the ordinal of the object owning their node (`mergeTail`), so a Built after a switch lists entries as a fresh build in that state would.
- A failed load restores the lists from a `listMark`, forgets the new IDs and puts the layer's state back; the error is the `*ObjectError` with a `*sceneformat.FieldError` path `Build` would report.
- The Renderer follows loads through `Renderer.Add`: each loaded blueprint root is a `dataLayerSegment` whose `view` Built holds its drawables, emitters, furs, lines, point clouds, billboards and occluders. `prepareFrame` (mono and stereo) adds handles for new segments and removes those of unloaded ones when the Built's data-layer revision changes; a Renderer created later counts existing segments as covered by its base registration. The Renderer snapshots `Decals` and `ReflectionProbes` at creation, because its decal slots and probe cubemaps follow them by index.

## Boundaries

- A `Physics` keeps the bodies it was built with; a game builds it again after `SetDataLayer`. Live add and remove would need incremental body building in `sceneformat` and invalidate `SeekTo` checkpoints.
- A Renderer does not draw decals, reflection probes, terrains or smoke domains of objects loaded after it was created, as it does not for `Renderer.Add`; nodes of unloaded objects are disabled, so stale entries never draw.
- Lightmaps from the sidecar apply only to objects `BuildWith` built; procedural and physical sky bakes are not redone.

## Alternatives considered

- **Build every object and detach or disable the unloaded ones**: simplest for the Renderer, since its base registration would cover everything, but an `unloaded` layer exists to not pay for its content (a destroyed town variant), and detached nodes would still sit in `Drawables` and `Lights`.
- **Rebuild the whole Built on each switch**: keeps lists trivially correct but replaces every node a game holds and loses runtime state such as poses and morph weights.
- **Re-register the Renderer's base on each switch**: would draw new decals and probes too, but the base's per-index decal, probe, terrain and smoke resources are made once in `NewRenderer`, and re-registering every part on each switch costs a buffer per part.
- **Clone the document as `BuiltScene` does**: would let pruning rewrite `Children`, but node `UserData` would stop pointing into the caller's document, which the Renderer's live tint reads and the editor edits.

## Consequences

- One scene file now loads the same objects in 2D and 3D, and a 3D game switches quest stages or night props with one call; `TestDataLayersMatchBuiltScene` checks both builders agree through nine switches including parent layers.
- `scenemodel.Build` no longer builds editor-only content or unloaded layers, which also affects light baking (`pkg/render3d/lightbake`) and `game export`; the editor viewport opts out with `IgnoreDataLayers`.
- `Built` keeps its builder alive while any object lists a data layer, retaining glTF documents and decoded textures it already referenced.

## Verification

- `go tool nsgo test -run DataLayer ./pkg/scenemodel/`: the initial-state, `IgnoreDataLayers`, acceptance (`destroyed` activated with children, CSG and pick colliders and a physics body; `night` unloaded removes the lamps), error, rollback, lines-and-sockets, list-coverage, parity and Renderer tests pass; on `main` the initial-state test fails because `rubble` is built.
- `go tool nsgo test ./pkg/scenemodel/ ./pkg/sceneformat/ ./pkg/render3d/lightbake/` and `go tool nsgo check`.
