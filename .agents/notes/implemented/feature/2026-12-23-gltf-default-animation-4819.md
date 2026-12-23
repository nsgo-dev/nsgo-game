# Agent Note: Default glTF animation clip component (`gltfAnimation`)

Status: implemented

## Problem

3D objects placed in YAML scene files could reference a glTF model (`model: ...`) and static `morphWeights`, but had no built-in way to declare a model's default animation clip(s). DCC importers (such as `.blend` converters) and authors had to emit a side cutscene with a `gltfClip` track just to make a model idle or show its initial pose in a still render.

## Decision

Add a built-in `gltfAnimation` component in `pkg/sceneformat` (`GLTFAnimationComponentName`) and evaluate it in `pkg/scenemodel` at build time and during play mode:

1. **Schema and validation (`pkg/sceneformat/gltf_animation.go`)**:
   - Fields: `clip` (required on concrete objects; single non-empty string or non-empty list of unique non-empty strings), `loop` (`bool`, default `true`), `speed` (`float64` within `float32` range, default `1`, finite), `autoPlay` (`bool`, default `true`), and `startTime` (`float64`, default `0`, finite `>= 0`; omitted `startTime` with `loop: false` and `speed < 0` starts each clip at its duration).
   - `checkComponentField` allows `gltfAnimation.clip` to accept both `clip: Idle` and `clip: [Idle, FaceBlink]` (refusing `null`, empty lists, and duplicate clip names) while preserving YAML round-trip representation on `ObjectDoc.Components` and emitting a `oneOf` (string or non-empty string array with `minItems: 1`) JSON Schema in `ComponentTypeSchema`.
   - `validateGLTFAnimations` runs during `sceneformat.Validate` so unknown fields, empty clip names, and invalid bounds fail with located `*FieldError` paths even without a custom `ComponentRegistry`.
2. **Build-time posing and play-mode stepping (`pkg/scenemodel/gltf_animation.go`)**:
   - During `scenemodel.Build` / `BuildWith` / `BuildObject`, every named clip is validated against `model.Doc.Animations`; missing clip names return an error wrapping `anim3d.ErrAnimationNotFound` and listing the model's available clip names.
   - Each clip uses an `anim3d.Player` that records only the node TRS components (`hasT`, `hasR`, `hasS`), morph drawables, and `KHR_animation_pointer` paths driven by that clip's channels. Applying clips in order writes only each clip's driven targets, so multiple clips targeting different skeletons, nodes, or morph weights compose cleanly without clobbering untouched targets.
   - Clips are evaluated at `startTime` during build (followed by `Built.UpdateSkinBounds()`) so still renders immediately show the clip's initial pose.
   - `Built.StepAnimations(dt)` advances playing animations in play mode (wired into 3D editor play mode in `pkg/editor/play.go`), and `Built.SeekTime(t)` deterministically seeks auto-playing animations for headless time-based renders (`RenderImageOptions.Time`).
   - `Built.GLTFAnimations` is registered in `pkg/scenemodel/datalayer.go` (`gltfAnimationsList`) so data-layer loading and unloading track it alongside other node-bound runtime lists.

This complements the cutscene `gltfClip` track documented in [cutscene glTF animation clips](./2026-12-06-cutscene-gltf-animation-clips.md).

## Alternatives considered

- **Top-level fields on `sceneformat.ObjectDoc`**: Adding `gltfAnimation` directly to `ObjectDoc` would have required bumping/maintaining struct merge/override plumbing for every scene object, whereas existing 2D/3D runtime behaviors (`animator`, `skeletal`, `cloth3d`) are built-in components under `ObjectDoc.Components` with `ComponentRegistry` and `builtinComponentsSchema()` support.
- **Separate `clip` and `clips` fields**: Splitting single-clip and multi-clip into two mutually exclusive fields complicates authoring and cross-field validation; accepting string-or-list on `clip` matches YAML ergonomics and issue #4819 directly while remaining strictly typed in JSON Schema via `oneOf`.
- **Adding a new `FieldKind` (`FieldStringOrList`)**: Introducing a new `FieldKind` touches every `FieldKind` switch and schema coverage test across the repository for a single field; scoping the string-or-list check in `checkComponentField` and `ComponentTypeSchema` keeps the surface minimal and isolated.

## Consequences

- **Benefits**: Importers and scene authors can declare a model's default animation (or layered skeleton + morph clips) inline in `.scene.yaml`, still renders show the `startTime` pose without extra code, and 3D play mode animates models out of the box with zero overhead on scenes without `gltfAnimation`.
- **Costs**: When two clips in `gltfAnimation.clip` drive the exact same channel on the same node, the later clip in declaration order wins rather than weighted blending; weighted crossfades and blending remain the responsibility of `cutscene` timelines or `anim3d.Player` / `anim3d.Graph`.
