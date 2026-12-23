# Agent Note: Per-scene 3D physics settings (`SceneDoc.Physics3D`)

Status: implemented

## Problem

3D gravity and solver settings could only be configured per project in `game.yaml` (`physics.gravity3D`, `physics.solverIterations3D`), leaving `.scene.yaml` files with no way to specify per-level gravity (such as lunar or zero-gravity space levels) or preserve scene-level gravity imported from DCC tools such as Blender (#4909).

## Decision

Add an optional top-level `Physics3D *Physics3DDoc` (`yaml:"physics3d,omitempty"`) block to `sceneformat.SceneDoc` across all scene format versions:

- `Gravity *[3]float32` (`yaml:"gravity,omitempty,flow"`): finite `[x, y, z]` acceleration in units/s^2. Using a pointer distinguishes omitted (inherit project/engine default) from explicit `[0, 0, 0]` (zero gravity). `UnmarshalYAML` requires a 3-element YAML sequence and rejects unknown or duplicate keys.
- `SolverIterations *int` (`yaml:"solverIterations,omitempty"`): positive solver pass count per substep (`physics3d.World.SolverIterations`).
- `Substeps *int` (`yaml:"substeps,omitempty"`): positive dynamics substep count per `World.Step` (`physics3d.World.Substeps`).
- `FixedStep *float32` (`yaml:"fixedStep,omitempty"`): finite positive fixed simulation step in seconds (`scenemodel.Physics.SeekTo`), converted via `FixedStepDuration()`.

`Physics3DDoc.ApplyWorld(w *physics3d.World)` applies any set `Gravity`, `SolverIterations`, and `Substeps` fields. `Nodes3D` carries a cloned `Physics3D *Physics3DDoc` populated by `BuildNodes3D`, which `scenemodel.Built` embeds and preserves when filtering inactive data layers.

Precedence in `sceneformat.BuildPhysics`, `sceneformat.BuildPhysics3D`, `scenemodel.BuildPhysics`, and `cutscene`'s 3D ragdoll world builder is:

1. Engine defaults (`physics3d.NewWorld()`, `scenemodel.DefaultPhysicsStep`)
2. Project defaults (`*sceneformat.PhysicsSettings`, typically from `game.yaml` via `project.File.PhysicsSettings()`)
3. Per-scene `Physics3DDoc` fields when non-nil

`Clone`, `Resolve` (child `Physics3D` replaces base `Physics3D` when set, otherwise inherits base's), `PartitionScene`, three-way `Merge` (field-by-field merge on `physics3d.*` plus delete/modify conflict detection), and `ApplyConflictField` (`sceneConflictRoots["physics3d"]`) all support `Physics3DDoc`.

## Alternatives considered

- **Naming the top-level YAML key `physics:` instead of `physics3d:`**: In `game.yaml`, `physics:` holds both 2D and 3D fields (`gravity2D`, `gravity3D`). In `.scene.yaml`, `physics3d:` matches the engine's existing `3d`-suffixed naming (`body3d`, `collider3d`, `lighting2d`, `BuildPhysics3D`) and avoids colliding with any future 2D scene-level physics block while keeping concise field names (`gravity`, `solverIterations`, `substeps`, `fixedStep`).
- **Representing `gravity` as a `{x, y, z}` mapping like `game.yaml`'s `project.Vec3`**: Rejected because every 3D vector in `sceneformat` (`OccluderDoc.Center`, `SkyAtmosphereDoc.RayleighScattering`, `GroundProjectionDoc.Center`, `HemisphereDoc.Up`) uses compact flow-style `[x, y, z]` (`*[3]float32`), keeping `.scene.yaml` consistent and compact.
- **Letting `PhysicsSettings` override `SceneDoc.Physics3D`**: Rejected because callers (including `pkg/editor/play.go`) pass `proj.PhysicsSettings()` as `settings`; making `settings` win would prevent per-scene gravity from ever overriding `game.yaml`, directly violating issue #4909's acceptance criteria.

## Consequences

- **Benefits**: Scenes can declare zero-gravity, low-gravity, or custom-direction 3D gravity alongside optional solver and fixed-step tuning; DCC importers can round-trip per-scene gravity losslessly; scenes omitting `physics3d` continue using `game.yaml` and engine defaults unchanged.
- **Costs**: `SceneDoc` and `Nodes3D` each gain one optional pointer field, requiring updates to `Clone`, `Resolve`, `PartitionScene`, `Merge`, `ApplyConflictField`, `TestMergeCoversAllDocumentFields`, and regenerated JSON schemas (`scene.v1.json`–`scene.v4.json` and `schemadocs/docs.json`).
