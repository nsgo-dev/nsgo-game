# Agent Note: particles3d vector fields and SDF colliders follow their transforms, tighten velocity, and live in binary files

Status: implemented

## Problem

Baked vector fields and signed distance fields written by DCC tools (Kiln, Houdini, EmberGen) are placed and rotated per instance, but `pkg/particles` handled them as if they sat at the world origin (#4235):

- A rotated `Attractor3DVectorField` without a `Size` sampled its grid at the world position yet still rotated the sampled vector, so the vector no longer matched the cell under the particle; `VectorFieldFn` ignored the rotation entirely.
- A vector field could only add acceleration. Tools that expect Unreal's `Tightness` or VFX Graph's "Conform to Vector Field" set strength and emitter `drag` together, which also slowed particles after they left the field.
- An SDF collider ignored `Position` and `Rotation`, so a mesh SDF could not move with its object.
- Fields were inline YAML only, at about 75 bytes per vector-field cell, so a 256³ field exceeded 1 GB.

This extends the attractor and collider design in [particles3d features](2026-12-02-particles3d-features.md).

## Decision

- `Attractor3D.sampleField` always moves the sample position into the attractor's frame, `Position + Rotation⁻¹·(p - Position)`, then rotates the sampled vector back, for grids and `VectorFieldFn` alike. A positive `Size` only adds oriented bounds and the attenuation falloff. The pivot convention (field bounds `Min`/`Max` stay in world units, `Position` is the rotation pivot) is the one the sized branch already used, so existing sized fields behave the same. The 2D `VectorFieldAttractor2D` already worked this way.
- `Attractor3D.Tightness` in [0, 1] switches a vector field from acceleration to velocity blending. The target velocity is the sample times `Strength`; each step closes `1-(1-Tightness)^(dt·60)` of the gap, weighted by the size attenuation. Tightness is therefore "fraction per 1/60 s", which equals Unreal's per-frame lerp at 60 fps but does not depend on the step size, and `1` sets the field velocity exactly. The blend runs after gravity, drag and damping and before position integration, so a tight field wins over other forces, and particles outside the field keep their velocity. `Emitter3D.Step` precomputes each attractor's blend once per step in `fieldBlend`; tight attractors return zero from `accel`. SpaceLocal emitters rotate the world target into the emitter frame, as attractor accelerations already are.
- An SDF collider maps a world point to `Rotation⁻¹·(p - Position)/Scale`, resolves the contact there with the radius divided by `Scale`, and maps the hit point and normal back. `Collider3D.Scale` (0 means 1) is new and only valid on `sdf`. The transform applies to `SDFFunc` too, so both SDF forms agree. With no position, rotation or scale the old code path runs unchanged.
- `VectorField3D` and `SDFGrid3D` take `File` (a slash-separated path from the project root) and `Encoding` (`float32`, default, or `float16`). The file is headerless: X-major samples, little-endian, dims and bounds in the YAML, matching the lightmap `uv2` buffer precedent in `render3d`. `MarshalBinary`/`UnmarshalBinary` encode and decode it. Decoding YAML keeps the reference and leaves the samples empty; saving writes the reference again, so YAML round-trips byte for byte whether or not the file has been loaded. `LoadFieldFiles3D(fsys, cfg)` fills the samples, recursing into sub-emitters and copying the slices it changes so other copies of the config keep theirs, and leaving the config unchanged when a file fails. Every loader calls it right after `ResolvePointCaches3D`, with the same file system. `LoadConfig3DFS`, `scenemodel.Assets.Particles3D`, `sceneformat.Build` (through its `fileResolverFS` adapter) and the cutscene FS loader call it. `LoadConfig3DFile` resolves against the working directory, the asset root its point caches already use, so one definition's point caches and field files always share a root.
- The format refuses `file` together with inline samples, `encoding` without `file`, paths that are not slash-separated project paths, file sizes that differ from the grid, `tightness` outside [0, 1] or on a non-vectorField attractor, and `scale` on a non-sdf collider.

## Alternatives considered

- **Field bounds relative to the attractor (`Position` as the grid origin)**: the convention most engines use, and it would let the same YAML block be moved by editing one value. It would silently move every existing sized vector field whose bounds are written in world units, so the pivot convention stays.
- **Tightness as a per-step lerp factor (Unreal's literal behavior)**: simplest to explain, but the result would change with the frame rate. Expressing it per 1/60 s keeps Unreal's numbers at 60 fps and keeps fixed and variable steps consistent.
- **Tightness blended with the acceleration (field both pushes and pulls)**: rejected because the field would count twice; a tight field returns no acceleration.
- **A self-describing binary container (header with dims, bounds and version)**: it would make the file usable without its YAML, but it duplicates data the YAML already holds and can disagree with it. A headerless blob checked against the YAML's exact byte size keeps one source of truth, as the lightmap buffers do.
- **A third-party float16 package**: the repository adds no module for a 40-line, exactly testable conversion; `render3d` already carries its own encoder for HDR.
- **Loading field files inside `UnmarshalConfig3DYAML`**: it has no file system, and every caller would need a new signature. A separate `LoadFieldFiles3D` keeps decoding pure and lets each loader supply its project root.

## Consequences

- Kiln can write `strength: 1` plus `tightness` instead of setting `drag`, and can reference `.bin` files for production-sized fields; a 128³ float32 field is about 25 MB instead of over 150 MB of YAML.
- Code that decodes particles3d YAML from bytes and simulates without calling `LoadFieldFiles3D` gets an inert field (no force, no collision) rather than an error. The editor's previews and thumbnails, `assetcheck`, and an effect's inline `emitters3d` configs (the effect player has no file system; emitters it loads by `file` go through the caller's `Particle3D` loader) still decode without loading field files, so they neither use file-backed fields nor report missing ones.
- The GPU simulator still falls back to the CPU path for any attractor or collider, so it needs no change.

## Verification

- `go tool nsgo test ./pkg/particles`: `TestVectorFieldAttractorRotatedWithoutSizeSamplesInItsFrame` (grid and callback), `TestVectorFieldAttractorSizedAndUnsizedAgreeInsideBounds`, `TestSDFGridColliderFollowsItsTransform` and `TestSDFFuncColliderFollowsItsTransform` fail when the frame change or the SDF transform is reverted; `TestVectorFieldTightnessOneSetsFieldVelocityInOneStep`, `TestVectorFieldTightnessBlendsIndependentOfStepSize`, `TestVectorFieldTightnessLeavesParticlesOutsideTheField` and `TestVectorFieldTightnessInLocalSpaceRotatesIntoTheEmitterFrame` cover tightness; `TestVectorFieldFileOf128CubedLoads` loads a 128³ field in both encodings through `LoadConfig3DFile`; `TestFieldFileReferencesRoundTripAndLoadFromTheProjectRoot`, `TestFieldFileErrors` and `TestFieldFloat16Encoding` cover the format.
- `go run ./tools/gameschema -check` passes with the regenerated `particles3d.v1.json` and `schemadocs/docs.json`.
