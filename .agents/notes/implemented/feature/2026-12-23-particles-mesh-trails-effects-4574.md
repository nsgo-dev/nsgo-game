# Agent Note: 3D Mesh Particles, 3D Trails, Composite 3D Effects, and Effect Params End to End

Status: implemented

## Problem

3D particle definitions could already declare `kind: mesh` draw passes, `trail` ribbons/tubes, and multi-emitter `*.effect.yaml` files with typed `params`, but none of them reached scenes, cutscenes, cues, or the editor end to end:

1. `scenemodel.Renderer` only built billboard quad buffers and skipped `kind: mesh` passes and 3D `trail` passes. `DrawPass3D` supported only one `meshPath`, and mesh particle shaders used a hard-coded directional light (`ldir`) instead of the scene's `LightRig`.
2. `sceneformat.Particles3DRef` only accepted `file`, so 3D scenes could not place composite `*.effect.yaml` effects with per-object `params`, per-emitter `delay`/`duration`/`minQuality`, or object transform following.
3. 3D effect parameter bindings omitted `attractors`, `turbulence`, `colliders`, `trail`, and `subEmitters`, and `vec2` parameters could not bind to any config field.
4. `cuefx` flattened effect files into standalone `ParticleSpec` slices, dropping `params`, `delay`, and `minQuality`.
5. The editor inspector only exposed `file` and `atlas` for 2D `particles` (dropping `effect`/`params` when changing `atlas`) and only `file` for 3D `particles3d`, with no effect picker or typed parameter controls.

## Decision

We wire all five layers through one shared runtime model while keeping `pkg/particles` free of `pkg/render3d` dependencies:

- **Mesh particles & multi-mesh variants (`pkg/particles`, `pkg/scenemodel`)**: `DrawPass3D` adds `MeshPaths` and optional `MeshWeights` (mutually exclusive with `MeshPath`). `Emitter3D` lazily allocates a per-particle `meshRoll` slice only when a multi-mesh pass is present (so existing emitters' seeded RNG sequences stay bit-identical) and exposes `AppendMeshInstanceIndices` and `AppendMeshInstancesByVariant` while keeping `ParticleMeshInstanceStride` at 84 bytes for `render3d.InstanceBuffer` compatibility. `NewMeshParticlePipeline` adds `LightLayout` (matching `render3d.LightRigUniform` at `@group(1) @binding(0)` with ambient, hemisphere, directional, and point lighting) and `Unlit`. `scenemodel.Build` resolves every `meshPath`/`meshPaths` entry via `ModelResolver` (failing `Build` naming missing paths), and `scenemodel.Renderer` draws mesh passes, billboards, and 3D trails in one depth-sorted transparent stage with accurate `RenderStats`.
- **3D trails in scenes and cutscenes (`pkg/scenemodel`, `pkg/cutscene`)**: `scenemodel.Renderer` maintains `GPUParticleTrails3D` and `NewTrail3DPipeline` buffers for both scene emitters/effect slots and external `SetParticles3D` emitters (which cutscene `control` clips feed), so ribbon and tube trails render depth-tested and deterministically across `Seek`.
- **Composite 3D effects (`pkg/sceneformat`, `pkg/scenemodel`, `pkg/particles`)**: `Particles3DRef` mirrors `ParticlesRef` with `Effect` and `Params` (mutually exclusive with `File`, validated in `sceneformat`, merged/cloned in `merge.go`, tracked in `deps.go` and `pkg/tooling/refs`). `EffectPlayer.SetTransform3D` positions and rotates 3D slots around a 3D node; `scenemodel.Built.Effects3D` steps, seeks, starts, stops, clears, and renders all 3D slots.
- **Effect params everywhere (`pkg/particles`, `pkg/cues`, `pkg/cues/cuefx`, `pkg/editor`)**: `buildConfig3DBindSpec` covers 3D `attractors`, `turbulence`, `colliders`, `trail` (with duration-string handling for `trail.lifetime`), `subEmitters`, `bursts`, and `flipbook`; `vec2` params bind to two-number vector fields (`shape.offset`, `shape.scale`) with lossless YAML round-trip. `cues.Particles` adds `Params`, and `cuefx.Runner` plays `.effect.yaml` files through pooled `EffectPlayer` instances honoring `params`, `delay`, `duration`, and `minQuality`. The editor inspector adds effect pickers and typed parameter controls (`float`, `int`, `color`, `vec2`) with defaults, reset-to-default, undo/redo, and `params` preservation on atlas edits for both `particles` and `particles3d`.

## Alternatives considered

- **Expanding `ParticleMeshInstanceStride` past 84 bytes to pack a mesh index per vertex instance**: Rejected because `ParticleMeshInstanceStride` is explicitly documented and shared with `render3d.InstanceStride` (84 bytes) for `render3d.UploadParticleInstances` and `GPUMesh.DrawInstanced`. Splitting into per-variant 84-byte buckets via `AppendMeshInstancesByVariant` + `AppendMeshInstanceIndices` keeps binary compatibility and lets each variant mesh draw in one instanced call without a texture-array/bindless indirection.
- **Dropping `vec2` parameter bindings instead of supporting them**: Rejected because `EffectParamVec2` is already a first-class declared param type in `pkg/particles/effect.go` and `Shape.Offset` / `Shape.Scale` are `math2d.Vec2` structs; allowing `vec2` bindings on `vec2` groups while still permitting child `.x`/`.y` float bindings keeps YAML clean and lossless.
- **Sharing `r.sceneGroup` (24 bindings) for mesh particle lighting instead of a dedicated 1-binding `particleLightGroup`**: Rejected because mesh particle shaders only read `LightRigUniform` at binding 0; a dedicated 1-binding layout/group over `r.clustered.RigBuffer()` avoids shadow/cookie/cluster layout coupling across backends.

## Consequences

- `Particles3DRef` and `DrawPass3DDoc` JSON schemas (`docs/public/schemas/`) and `pkg/jsonschema/schemadocs/docs.json` are regenerated to match the new fields.
- Existing `scenemodel` emitters without `DrawPasses` keep drawing billboards by default; emitters that explicitly declare `drawPasses` render only the declared pass kinds (plus `trail` whenever `trail` is configured).
- Partial overlap with `.agents/notes/implemented/feature/2026-12-05-scenemodel-particles3d-runtime.md` and `.agents/notes/implemented/feature/2026-11-28-particle-effect-files.md` (which remain valid for their original single-emitter and 2D effect foundations).
