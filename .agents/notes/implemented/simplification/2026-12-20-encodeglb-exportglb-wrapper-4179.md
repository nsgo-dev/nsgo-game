# Agent Note: EncodeGLB as an ExportGLB wrapper

Status: implemented

## Problem

`pkg/scenemodel` had two GLB writers for the same `*Built`: `ExportGLB` (textures, skins, morph targets, lights, LODs, pointer channels, meshopt, skip report) and `EncodeGLB`, about 1100 lines with its own 14 glTF JSON types and accessor writer that wrote no textures, skins or morph targets and dropped `weights` channels. No production code called `EncodeGLB` after `game export glb` moved to `ExportGLB` (#3782), yet the cutscene docs still recommended it, and glTF fixes such as `TEXCOORD_1` (#3763) landed on one writer only. #3693 kept `EncodeGLB` separate because it keeps every node under object-ID names, which `ExportGLB` does not ([ExportGLB animations, cameras and materials](../feature/2026-12-09-export-glb-animations-cameras-materials-3693.md)); nsgo-dev/nsgo-game#4179 asked to finish the migration.

## Decision

- `EncodeGLB` is a `// Deprecated: Use ExportGLB` wrapper in `pkg/scenemodel/encode_glb.go`: it builds a `glbExporter` with `IncludeHidden`, `Cameras`, and the `Animations`, `Meshopt` and `Generator` of `GLBExportOptions`, sets the unexported `keepLayerTree`, and writes into a buffer. `encode_glb.go` keeps only the wrapper and the exported option and animation types (`GLBExportOptions`, `GLBAnimation`, `GLBChannel`, `GLBPath`, `GLBPointerChannel`, `GLBCameraNode`).
- `keepLayerTree` reproduces the node tree `EncodeGLB` always wrote. `prepareLayerTree` returns the included layer nodes, in document order, as the export roots (without the identity-layer unwrapping of `orderedExportRoots`) and records an export name for every node reached from them: the first sorted `Built.Objects` ID, else the `Built.Layers` key, else `<owner>/<node name>` inside an object or on an object's drawable (`<owner>/node_<index>` when unnamed), else the node's own name. `subtreeNeeded` returns true for every recorded node, `gltfSkinOnRoot` false, and `exportNodeName` supplies the names in `visitHierarchical`.
- The option is unexported. #4082 proposes a public way to keep nodes `ExportGLB` prunes (`KeepNodes`, `KeepSkeleton`) for skeleton LODs and sockets; its shape is still open, so this change does not commit to one. When #4082 lands, `keepLayerTree` can be expressed through it.
- `ExportOptions.Generator` overrides `asset.generator` (default `nsgo-dev/game scenemodel`), so the wrapper passes `GLBExportOptions.Generator` through.
- The helpers both writers shared move out of `encode_glb.go`: camera types and `sceneCameraToGLTF` / `projectionCameraToGLTF` into `export_glb_camera.go`; `glbAnimationExtras`, `validateGLBAnimationTimes`, `validateGLBChannel` and the finite-value checks into `export_glb_animation.go`. The rest of the old writer (`orderedBuiltLayers`, `encodeNodeTRS`, `clamp01`, unused finite checks) is deleted.

## Behavior of the wrapper

For a scene without textures, skins or morph targets, the node tree, node names, local transforms, cameras and animation channels match the old writer, and `TestEncodeGLBRoundTripAndDeterminism` and the `encode_glb_roundtrip` golden render pass unchanged. The bytes differ: materials take `ExportGLB` names (`Material.Name`, file path, else `material_<id>`) instead of `mat_<id>` and carry every extension `ExportGLB` writes, meshes take `ExportGLB` names and accessor layout, and the scene is named `Scene`. On other scenes the wrapper now embeds textures, skins and morph targets, writes `weights` and `KHR_animation_pointer` channels, splits skinned nodes as `ExportGLB` does (`_mesh`, `_transform`), and exports a channel's node outside the layers as an extra root instead of failing.

## Alternatives considered

- **Implement #4082's public keep-nodes option first and build the wrapper on it**: the issue's suggested order, and one mechanism for both. But #4082 has no design yet (a predicate, a node set or names, plus `KeepSkeleton`), and it does not cover `EncodeGLB`'s object-ID and layer naming or keeping layer roots, so the wrapper would still need private behavior.
- **Wrap `ExportGLB` without the private mode and accept its pruning and names**: no new code in the exporter, but every model sub-node would lose its `<objectID>/` prefix (two instances of one model would share names), empty grouping nodes and identity layers would disappear, and channels addressed by those names would fail, which breaks the acceptance that the hierarchy is unchanged.
- **Keep `EncodeGLB` and mark it deprecated only**: no output change, but the second writer and its divergence stay.

## Consequences

- **Benefits**: one glTF writer; fixes to `ExportGLB` reach `EncodeGLB` callers; the docs and the cutscene recipe point at `ExportGLB`, which writes skins, textures and morph targets.
- **Costs and known limits**: `glbExporter` carries a mode only the deprecated function uses; `EncodeGLB` output bytes change, and scenes with textures, skins or morph targets now export them. Removing `EncodeGLB` later deletes `keepLayerTree` with it unless #4082 has absorbed it.

## Verification

`pkg/scenemodel/encode_glb_test.go`: `TestEncodeGLBKeepsLayerTree` checks that `EncodeGLB` keeps the layer root, an empty object, an empty group's child and a hidden object in document order and hierarchy, that `ExportGLB` of the same scene prunes them, and that both write `Generator`. The existing round-trip, golden render, validation, events and meshopt tests pass against the wrapper; `TestExportGLBMorphWeightsChannelErrors` now expects `EncodeGLB` to write the cube's `weights` channel. `pkg/cutscene/export_glb_test.go` exports through `ExportGLB` with `Cameras`.
