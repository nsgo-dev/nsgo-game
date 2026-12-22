# Agent Note: 2D Hierarchy TopLevel, ZAsRelative, YSort, remote_transform2d, and Subtree on_screen Enabler

Status: implemented

Related: [2026-11-28-scene-onscreen-notifiers.md](2026-11-28-scene-onscreen-notifiers.md) (extends `on_screen` with subtree pausing and additional pause targets).

## Problem

2D scenes built with `pkg/entities` and `pkg/sceneformat` lacked five Godot-style 2D hierarchy and culling primitives (#4329):

1. Child objects and ECS entities could not opt out of parent matrix multiplication (`TopLevel`) while keeping tree lifetime, visibility, and data-layer inheritance.
2. Child Z order was always absolute (`ObjectDoc.Z`), with no `zAsRelative` propagation (`BuiltObject.WorldZ`) through `Build`, `Sync`, draw order, and `HitTest`.
3. `BuiltLayer` sorted drawables solely by Z with no layer-level or subtree-level `ySort` / `ySortOrigin` interleaving of sprites, skeletons, and `BuiltLayer.Map` Y-sort tile rows, nor matching reverse-order `HitTest`.
4. Scenes had no declarative `remote_transform2d` component to push selective transform channels (position, rotation, scale) from one object to another across layers without reparenting.
5. `on_screen` only paused `"particles"` and `"skeleton"` on its own object, leaving whole rooms/subtrees unable to pause descendant behaviors, controllers, path followers, sounds, and 2D physics cleanly across overlapping notifiers or `Free`.

## Decision

### `TopLevel` (`pkg/entities/hierarchy.go`, `pkg/sceneformat/{format,build,hierarchy,instance,merge,resolve}.go`)

- `entities.Transform2D` gains `TopLevel bool` and `Hierarchy2D.SetTopLevel(e, topLevel)`. In `computeWorldValue`, `local.TopLevel` skips parent matrix multiplication while preserving `WorldVisible` inheritance and `RemoveCascade` tree lifetime. Keep-world `SetParent`, `Detach`, and `RemoveDetachKeepWorld` preserve `TopLevel` without dividing by the parent matrix.
- `sceneformat.ObjectDoc` / `ObjectOverride` gain `TopLevel` (`yaml:"topLevel,omitempty"`), wired through `Build`, `Sync`, `Instantiate`, `InstancePool.Spawn`, `SpawnEntities`, `Resolve`, `Merge`, controller/path-agent world-pose helpers, and JSON schemas.

### `ZAsRelative` (`pkg/sceneformat/{format,build,instance,modulate,ysort,merge,resolve}.go`)

- `ObjectDoc` / `ObjectOverride` gain `ZAsRelative` (`yaml:"zAsRelative,omitempty"`), and `BuiltObject` exposes `WorldZ int` computed via `computeWorldZ()` (`Parent.WorldZ + Doc.Z` when `ZAsRelative && Parent != nil`, else `Doc.Z`).
- All layer drawables and sprite/emitter/skeleton Z fields use `WorldZ`. `BuiltObject.Sync()` tracks whether any node's `WorldZ` changed and triggers `BuiltLayer.rebuildZOrder()`, which re-sorts layer, clip-children, and canvas-group drawables stably. `BuiltScene.HitTest` / `HitTestAll` sort by `WorldZ`.

### Layer and subtree `YSort` / `YSortOrigin` (`pkg/sceneformat/ysort.go`, `modulate.go`)

- `LayerDoc`/`LayerOverride` and `ObjectDoc`/`ObjectOverride` gain `YSort bool` and `YSortOrigin float32` (validated finite with `fieldErr`).
- Sorting uses a lexicographical `ysortKey` (`z`, segment list of `(group, hasY, y, anchor)`, `docOrder`):
  - Effective `WorldZ` always takes precedence over Y.
  - Under layer `YSort: true` or an ancestor `ObjectDoc.YSort: true`, nested `YSort: true` containers flatten into the same Y-sort group (matching Godot 4 `y_sort_enabled`), while `YSort: false` children anchor their descendants at the child's own baseline.
  - `BuiltLayer.drawYSorted` and `BuiltLayer.drawYSortedWithBackBufferCopies` interleave all drawable kinds (splitting at active `BackBufferCopy` sorted positions) with `BuiltLayer.Map` Y-sort tile rows (`AppendYSortTiles` + `YSortDrawer`) and multi-YSort / `AltZ` bands. `CanvasGroup` and `ClipChildren` act as isolation boundaries in `objectYSortKeyFromRoot` and Y-sort their inner drawables via `drawSubtreeDrawables`. `TopLevel` detaches from ancestor Y-sort scopes under the layer.
  - `hitTestDetailed` evaluates the identical `ysortKey` and sorts by `-compareYSortKey`, keeping `HitTest` / `HitTestAll` in exact reverse draw order.
  - `needsYSort()` and `rebuildZOrder()` guard against manually corrupted cyclic `BuiltObject.Children` slices.

### Built-in `remote_transform2d` (`pkg/sceneformat/remote_transform2d.go`, `components.go`, `schema.go`)

- Registered built-in component with `version` (1), `remotePath` (`FieldObject`, so prefab/instance prefix rewriting via `prefixObjectFieldRefs` applies automatically even when `ComponentRegistry == nil`), `updatePosition`, `updateRotation`, `updateScale`, `useGlobalCoordinates`, and `enabled` (all defaulting to `true`).
- Strict validation refuses unknown fields and self-targeting (`remotePath == object.ID`) with `*FieldError`.
- `BuiltScene.SyncRemoteTransforms2D()` runs on `Build`, `Update`, `Step`, `Instantiate`, and `BuiltObject.Sync()` (via `syncSubtreeRemoteTransforms2D`), syncing enabled channels across layers (decomposing `inv(parentWorld) * targetWorld` under non-uniformly scaled parents and syncing target 2D physics subtrees) with a per-scene `remoteSyncVisiting` cycle guard, skipping redundant `dst.Sync()` when unchanged, and cleaning up cleanly on `Free`.

### Subtree `on_screen` enabler (`pkg/sceneformat/{onscreen,onscreen_physics,physics,build,motion_behaviors,controller_behaviors,path_agent_crowd,sound,instance,datalayer}.go`)

- `on_screen` adds `subtree: bool` and extends `pause` (strictly enum-validated with `*FieldError`) to `"particles"`, `"skeleton"`, `"behaviors"`, `"controllers"`, `"path_follow"`, `"sound"`, and `"physics"`.
- Instead of manual reference counts, `BuiltScene.onScreenPaused(bo, kind)` walks `bo -> Parent -> ...` checking `s.notifierByObject[cur]` (`cur == bo || n.Subtree`). This is allocation-free, immune to double-pausing under overlapping/nested notifiers, handles lazy evaluation before the first `Update`, and releases pauses immediately when a notifier is freed.
- Physics pausing (`pkg/sceneformat/onscreen_physics.go` + `physics.go`) tracks paused state per `*physicsBinding2D`, removing/restoring `World2D` bodies, `Rigid2D` bodies (preserving velocities and waking on resume), kinematic velocities, and `World2D`/`Rigid2D` triggers via `RemoveTrigger`/`AddTrigger`, skipping paused bindings in `PhysicsScene.Step`, and pruning stale bindings across `Free` and `DataLayer` transitions.

## Alternatives considered

### Reference-counted pause counters per subsystem

Incrementing/decrementing pause counters on each descendant when an `on_screen` notifier transitions would require synchronizing counters across `Instantiate`, `Free`, `DataLayer` activation, and nested notifiers, risking stuck pauses or velocity corruption on overlapping notifiers. Evaluating active off-screen ancestors on demand via `onScreenPaused` plus idempotent state reconciliation in `syncOnScreenPhysics` eliminates counter drift entirely.

### Rebuilding `BuiltLayer.Batches` every frame when `YSort` is enabled

Rebuilding `l.drawItems`/`l.Batches` on every `Draw` would mutate persistent layer slices during rendering and break callers inspecting `BuiltLayer.Batches`. Scratch buffers on `BuiltLayer` (`ysortEntries`, `ysortTiles`, `ysortSprites`) keep `drawYSorted` self-contained and allocation-light without mutating the Z-ordered `drawables` slice.

## Consequences

- **Benefits**: 2D scenes support Godot-parity `TopLevel`, `ZAsRelative`, layer/subtree `YSort` with tilemap interleaving, cross-layer `remote_transform2d`, and full-subtree `on_screen` culling with deterministic YAML round-trips, JSON schemas, and matching `HitTest` ordering.
- **Costs**: `LayerDoc`/`LayerOverride` add 2 fields and `ObjectDoc`/`ObjectOverride` add 4 fields (wired through `Clone`, `Resolve`, `Merge`, and `TestMergeCoversAllDocumentFields`); `BuiltLayer` carries Y-sort scratch slices and `BuiltScene` tracks `RemoteTransforms2D` and `onScreenPhysics` state. Layers without `YSort` keep their existing draw and hit-test fast paths unchanged.
