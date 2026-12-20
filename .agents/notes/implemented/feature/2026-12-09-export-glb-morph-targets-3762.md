# Agent Note: ExportGLB writes morph targets, mesh weights and weights channels

Status: implemented

## Problem

Scenes draw and animate morph targets (a glTF model's targets on `Part.morph`, `Drawable.SetMorphWeights`, timeline `morph.<target>` tracks), but `ExportGLB` wrote each morph part's mesh evaluated at its build-time weights with no `targets`, `mesh.weights` or target names, `GLBChannel` could not express a `weights` path, and `SampleGLTFAnimation` sampled node TRS only (nsgo-dev/nsgo-game#3762). Blend shapes and facial animation reached Blender or an engine as a static mesh, without warning, although core glTF 2.0 represents them.

## Decision

- A drawable whose every part has a `render3d.MorphMesh` with the drawable's target count and an unexpanded base (`drawableMorphExportable`) writes each part's base positions and normals in place of the evaluated ones, each target's `POSITION` (with the `min`/`max` glTF requires) and `NORMAL` deltas as primitive `targets`, the drawable's current weights as `mesh.weights`, and, when any target is named, `Drawable.MorphTargetNames` as `mesh.extras.targetNames`. Any other drawable with targets is exported at its built shape, as before, and recorded as `morph_targets`.
- The weights join the mesh signature, so drawables share a morph mesh only when their weights match; the default weights live on the mesh.
- `GLBPathWeights` with `GLBChannel.Weights` (one slice per key, every slice the target count) is written as a `SCALAR` output of `keys × targets` values. A weights channel on a split glTF-skinned node resolves to the root node carrying the mesh (`meshNodeOf`); one on a node without exported targets is recorded as `animation_channel` and left out, so a drawable that fell back to its built shape does not fail the export. `EncodeGLB` wraps `ExportGLB` since nsgo-dev/nsgo-game#4179 ([EncodeGLB as an ExportGLB wrapper](../simplification/2026-12-20-encodeglb-exportglb-wrapper-4179.md)) and writes them the same way.
- `SampleGLTFAnimation` reads `Drawable.MorphWeights` for every drawable with targets at each sample, emits a weights channel on the drawable's node for those whose weights change, restores the weights afterwards, and stops reporting `morph.*` tracks in `GLBAnimation.Skipped`.
- Target `TANGENT` deltas are not written: `render3d.MorphTarget` does not keep them, so the exported base `TANGENT` stays fixed under morphing, as it does at run time.

## Alternatives considered

- **Keep writing the evaluated mesh and add targets on top**: no base geometry swap, but a viewer would apply the weights a second time to an already deformed mesh.
- **Move the weights to `node.weights` and share one mesh per model**: smaller files for repeated models, but needs node-level weights on every placement, including ones the exporter splits for skins, and would change the layout of the meshes existing callers already export.
- **Sample weights by binding to the player's `morph.*` tracks**: only tracks the player knows about, missing weights changed by custom clips or game code between samples; reading `Drawable.MorphWeights` covers every writer.

## Consequences

- **Benefits**: morph targets, their names, default weights and sampled morph animation round-trip through `ExportGLB` and `gltf.Load`.
- **Costs and known limits**: two placements of a morph model with different weights write two meshes. A part expanded after `Build` (a per-corner lightmap sidecar) or a drawable mixing parts with and without targets loses its targets, reported as `morph_targets`. Target tangents are dropped.

## Verification

`TestExportGLBMorphTargetsRoundTrip` (`pkg/scenemodel/export_glb_test.go`) places AnimatedMorphCube twice with different weights and requires, after `gltf.Load`, two meshes, two targets with base positions and `POSITION`/`NORMAL` deltas within 1e-6 of the source, the names `thin` and `angle`, each drawable's weights, and a weights channel that samples back to its keys. `TestExportGLBMorphWeightsChannelErrors` covers a wrong and a ragged weight count, a channel on a box without targets (reported, not written) and `EncodeGLB` ignoring weights. `TestSampleGLTFAnimationMorphWeights` (`pkg/cutscene/export_glb_test.go`) keys `morph.thin` and requires a weights channel matching `TimelinePlayer.Seek` within 1e-6 at every key, restored weights, no skip entry and the same weights after export and reload. The export goldens are unchanged, and Khronos `gltf-validator` 2.0.0-dev.3.10 reports no errors or warnings on the exported morph cube with its clip.
