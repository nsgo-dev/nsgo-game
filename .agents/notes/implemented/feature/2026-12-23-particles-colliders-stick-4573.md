# Agent Note: 2D File/Scene Particle Colliders and 2D/3D Collision Responses (#4573)

Status: implemented

## Problem

2D particle emitters could only collide against Go-constructed `Collider` values, leaving `collision:` blocks in standalone `.particles.yaml` files, inline effect configs, sub-emitters, and scene objects inert without Go glue code. Neither 2D nor 3D particle collision supported `lifetimeLoss`, `minKillSpeed`, or `stick` response, and 3D `Collider3D` lacked an explicit `mode` field (`stop`/`stick`/`bounce`/`kill`), exposing only `Kill: bool`.

## Decision

- **2D `PlaneCollider` and file-authored `collision.colliders` (`pkg/particles/collide.go`, `format.go`, `schema.go`)**: Add `PlaneCollider` (half-plane through `(X, Y)` with outward normal `(NX, NY)`) and a `colliders:` list on 2D `collision:` accepting `plane` (`point: [x, y]`, non-zero `normal: [nx, ny]`), `rect` (`x`, `y`, `width`, `height`), and `circle` (`x`, `y`, `radius`). Loading decodes them into a `MultiCollider` on `CollisionConfig.Collider` with strict unknown-field, finite-float, and per-kind validation, and deterministic YAML/JSON round-tripping.
- **File vs. runtime collider ownership in `ReloadConfig` (`pkg/particles/format.go`, `particles.go`)**: `Emitter` tracks the last config-installed collider (`loadedCollider`). `ReloadConfig` installs the new config's colliders when present; when the reloaded config defines none, it preserves a runtime-set `Collider` (such as a `TileGridCollider`) while clearing a collider that came from an earlier config.
- **Scene tilemap opt-in (`pkg/sceneformat/format.go`, `build.go`, `instance.go`)**: Add `ParticlesRef.Collision` (`collision: {tilemap: <layer>}`). During `Build` (and `Instantiate`), `sceneformat` builds a `particles.TileGridCollider` from the named layer's `BuiltLayer.Map` solid flags (`tilemap.TileSolid`) and combines it with any file-authored colliders on `BuiltObject.Emitter` or `BuiltObject.Effect` (via `EffectPlayer.SetCollider`).
- **2D and 3D `lifetimeLoss`, `minKillSpeed`, `stick`, and 3D `mode` (`pkg/particles/particles.go`, `features3d.go`, `emitter3d.go`, `format3d.go`, `schema3d.go`)**:
  - Add `CollideStick` to `CollisionMode` and `LifetimeLoss` (`[0, 1]`) and `MinKillSpeed` (`>= 0`) to both 2D `CollisionConfig` and 3D `Collider3D`.
  - Add `Mode CollisionMode` to `Collider3D` (`bounce`, `stop`, `stick`, `kill`) while keeping legacy `Kill: true` accepted and byte-identically round-tripped when `Mode` is omitted; conflicting `mode` + `kill: true` is refused.
  - Stuck particles (`Particle.stuck` in 2D, lazily allocated `Emitter3D.stuck` in 3D) skip force/velocity/position integration and collision checks while continuing to age and evaluate lifetime curves, staying pinned at their contact point (or local contact point in `SpaceLocal`) and reporting one collision per contact.
  - Fatal impacts from `CollideKill`, `LifetimeLoss`, or `MinKillSpeed` expire the particle in the same step and fire collision and death events/sub-emitters once each.
- **Editor (`pkg/editor/particles.go`, `particles_ui.go`, `particles3d_ui.go`)**: Expose `stick`, `lifetimeLoss`, `minKillSpeed`, 2D collider list controls, and 3D collider `mode`, and combine the temporary preview floor (`SetParticlePreviewFloor`) with any file-authored colliders on the preview emitter without mutating `cfg.Collision.Collider`.

## Alternatives considered

- **Separate `FileColliders` slice on `CollisionConfig` alongside `Collider`**: Rejected because it duplicates the collision resolution path in `Emitter.update` and adds a second Go API surface; decoding `colliders:` into `MultiCollider` on `CollisionConfig.Collider` keeps `Emitter.update` single-path and zero-allocation while `loadedCollider` cleanly distinguishes file-owned from runtime-owned colliders in `ReloadConfig`.
- **Always allocate `Emitter3D.stuck` whenever `Colliders` is non-empty**: Rejected to avoid adding memory and branch overhead to `BenchmarkEmitter3D10kWithCollision` when no collider uses `CollideStick`; allocating `stuck` lazily on `CollideStick` keeps the non-stick collision path unchanged.

## Consequences

- **Benefits**: 2D collision effects, scene tilemap collisions, bounce-limited sparks, slow-kill debris, and stuck decals/blood work purely from YAML/scene data in both 2D and 3D with deterministic round-tripping and zero regression on non-stick 3D collision benchmarks.
- **Costs**: `ParticlesRef` gained a `Collision` field (requiring updates to `sceneformat` merge/clone/equality helpers and scene v2–v4 schemas), and `tryMarshalConfigYAMLFast` delegates configs using `lifetimeLoss`, `minKillSpeed`, or file `colliders` to the canonical YAML encoder.
