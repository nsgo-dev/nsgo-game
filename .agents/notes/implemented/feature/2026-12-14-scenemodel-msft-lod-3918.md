# Agent Note: Read MSFT_lod per-node LOD chains in gltf and scenemodel

Status: implemented

## Problem

Multi-node glTF/GLB assets (such as a skinned character body plus a face-decal mesh, or a multi-node prop) need each drawable node to switch its own coarser LOD levels. NSGo Game's existing `*.import.yaml` `model.lods` sidecar attaches one chain to the first drawable node (`firstDrawableNode`), leaving other nodes at LOD 0 at every distance, while `_LOD<N>` sibling nodes appear as ordinary scene nodes that standard viewers (Blender, three.js, Babylon, Unity) draw overlapping at once (#3918).

## Decision

- **`pkg/gltf`**: `ExtMSFTLOD` (`"MSFT_lod"`) is parsed in `Document.loadLODs` onto each node's `Node.LODs` (`extensions.MSFT_lod.ids`) and `Node.LODScreenCoverage` (`extras.MSFT_screencoverage`), and `ExtMSFTLOD` is accepted in `extensionsRequired`. `loadLODs` validates that `ids` is a non-empty array of distinct, in-range, non-self node indices and that any `MSFT_screencoverage` entries are finite numbers in `[0, 1]`, reporting errors with `loaderr` JSON paths.
- **`pkg/scenemodel`**:
  - `msftLODConsumed` collects every node index referenced by any node's `MSFT_lod` chain across the document so alternate nodes are never emitted as separate scene drawables (even if an exporter also lists them in `scene.nodes`, as children, or in a sceneless glTF).
  - `nodeCoarseLODs` resolves a node's coarser LODs, giving an explicit `MSFT_lod` chain on the node precedence over `_LOD<N>` sibling pairing (`groupSiblingLODs` skips `MSFT_lod` primary and alternate nodes). Both rigid and skinned drawables attach their own `Part.LODs` via the existing `matchLODSkins` and `attachPartLODs` pipeline; meshless alternate nodes are skipped without shifting `MSFT_screencoverage` slot alignment.
  - `resolveThresholds` layers thresholds in order: threshold-only sidecar `model.lods` (when present without explicit targets) -> `Node.LODScreenCoverage` -> `DefaultLODScreenRatio`.
  - When a `*.import.yaml` sidecar declares explicit `model.lods` targets (`buildExplicitSidecarLODs`), `nodeWithConsumed` ignores the explicit sidecar's threshold list so non-primary drawables keep their own `MSFT_lod` chains and `MSFT_screencoverage` values, while `buildExplicitSidecarLODs` clears and replaces `LODs` on the first drawable node (or all drawables when all coarser levels are `ratio`-generated) so the sidecar wins there.
- **`pkg/tooling/assetcheck`**: `checkSkinnedLODs` checks `MSFT_lod` chains on skinned nodes with the same skin-compatibility warnings as `_LOD<N>` siblings, and `buildModelNodeIndex` skips `MSFT_lod` alternates to mirror `scenemodel.Build`.
- **Docs**: `docs/public/en/scenemodel.md` and `docs/public/zh/scenemodel.md` document `MSFT_lod`, `extras.MSFT_screencoverage`, and sidecar precedence. Related: [skinned LODs](2026-12-11-skinned-lods-3866.md).

## Alternatives considered

- **Changing `ExportGLB` (`ExportOptions.LODs`) to write `MSFT_lod` instead of `_LOD<n>` siblings**: `ExportOptions.LODs` is documented and tested (`TestExportGLBWritesRigidLODSiblings` and `TestExportGLBWritesLODSiblings`) to emit `_LOD<n>` sibling nodes in `Scenes[Scene].Roots`, and issue #3918 explicitly keeps existing `_LOD<N>` sibling tests unchanged and marks `ExportGLB` support optional. Adding a second LOD export mode is deferred until needed.
- **Applying `MSFT_screencoverage` only when its length equals `1 + len(ids)`**: some exporters omit the trailing `0` for the coarsest level (`[0.5, 0.2]` for 3 levels). Layering `DefaultLODScreenRatio` for omitted tail entries handles both `[0.5, 0.2, 0.01]` and `[0.5, 0.2]` cleanly.

## Consequences

- **Benefits**: multi-node `.glb` assets exported with `MSFT_lod` (including skinned characters with face-decal meshes) switch every drawable node independently at its authored screen-coverage thresholds while rendering cleanly in external glTF viewers. Existing `_LOD<N>` sibling and `model.lods` workflows and tests are unaffected.
- **Costs and known limits**: material-level `MSFT_lod` (`materials[i].extensions.MSFT_lod`) is not implemented (only node-level `MSFT_lod`). `ExportGLB` writes `_LOD<n>` siblings unless `ExportOptions.LODFormat` picks `MSFT_lod` ([decision](2026-12-26-export-msft-lod-5166.md)).
- **Verification**: `pkg/gltf/lod_test.go` (`TestLoadMSFTLOD`, `TestLoadMSFTLODValidation`) verifies `.gltf`/`.glb` parsing, `extensionsRequired`, and `loaderr` validation paths; `pkg/scenemodel/lod_msft_test.go` (`TestMSFTLODMultiNodeGLB`, `TestMSFTLODDefaultThresholds`, `TestMSFTLODAlternateNodesNotDrawnInScene`, `TestMSFTLODSidecarPrecedence`, `TestMSFTLODSkinnedMultiNode`, `TestMSFTLODModelNodeAndOccluderAndMeshlessAlt`) verifies independent per-node switching across 3 levels in both `render3d.Queue` and `scenemodel.Renderer`, default threshold fallback, alternate-node exclusion, sidecar precedence, skinned remapping, `modelNode`, occluders, and meshless alternates; `pkg/tooling/assetcheck/skinned_lod_test.go` (`TestSkinnedMSFTLODWarns`) verifies `game check` warnings.
