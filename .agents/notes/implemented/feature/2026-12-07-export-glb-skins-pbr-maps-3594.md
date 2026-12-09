# Agent Note: Export glTF skins and PBR material maps in scenemodel.ExportGLB

Status: implemented

## Problem

`scenemodel.ExportGLB` ([Deterministic GLB export](2026-12-06-scenemodel-export-glb-3273.md)) originally exported rigid triangle meshes, node hierarchies, and only `BaseColorTexture` images, recording `normal_texture`, `metallic_roughness_texture`, `occlusion_texture`, and `emissive_texture` as skipped and omitting glTF skins (`skins`, `JOINTS_0`, `WEIGHTS_0`, `inverseBindMatrices`, `node.skin`). Scenes with envelope-skinned objects (`ObjectDoc.Skin`), glTF-skinned models, or PBR material maps lost skinning and surface detail on export.

## Decision

`scenemodel.ExportGLB` in `pkg/scenemodel/export_glb.go` now exports both glTF skins (covering both glTF-skinned models and `WorldSpace` envelope-skinned scene objects) and all decoded PBR material maps (`NormalTexture`, `MetallicRoughnessTexture`, `OcclusionTexture`, `EmissiveTexture`) while preserving byte-identical output for rigid, base-color-only scenes so existing golden fixtures (`repro.glb`, `composite.glb`) remain unchanged.

### Skin discovery, joint retention, and glTF 2.0 layout

- **Unified discovery**: `prepareRequiredNodes` (which also marks exported camera and animated nodes, see [ExportGLB animations, cameras and materials](2026-12-09-export-glb-animations-cameras-materials-3693.md)) walks all included drawables in deterministic document order and collects every unique `*Skin` referenced by a skinned drawable (`Drawable.Skin != nil` with at least one part carrying `Part.Skin`). This handles both glTF model skins (attached on `Drawable.Skin` rather than `Built.Skins`) and envelope skins (`ObjectDoc.Skin`, recorded on both `Drawable.Skin` and `Built.Skins`).
- **Joint retention across visibility boundaries**: joint nodes referenced by an exported skin are marked required along with their ancestor chains up to the export root boundary. Even when a joint has no drawable or sits inside a hidden rig layer, the joint and its transform chain are retained (while hidden non-joint drawables in the same subtree remain excluded) so every `skin.joints` index resolves to an exported glTF node.
- **Mesh node TRS handling**: for `WorldSpace` envelope skins (`ObjectDoc.Skin`), rest-pose vertices are already baked into world space by `buildEnvelopeSkin`. When the skinned mesh node is not itself a joint and has no exported children (or in `Flatten` mode for any non-joint skinned node), `ExportGLB` emits identity TRS on the mesh node so glTF 2.0 viewers ignore local transforms consistently and Khronos glTF-Validator emits no `NODE_SKINNED_MESH_LOCAL_TRANSFORMS` warning.
- **Attributes and buffers**:
  - `JOINTS_0` uses `UNSIGNED_BYTE` (`5121`, `VEC4`) when the skin has at most 256 joints and `UNSIGNED_SHORT` (`5123`, `VEC4`) above 256 joints; zero-weight slots force joint index `0` to avoid validator zero-weight joint warnings.
  - `WEIGHTS_0` uses `FLOAT` (`5126`, `VEC4`), validated finite and non-negative and normalized to sum to 1 when needed.
  - `inverseBindMatrices` writes `MAT4` `FLOAT` (`5126`) directly from `math3d.Mat4` (column-major, matching glTF 2.0) into a bufferView with `target` omitted per glTF 2.0.
  - `skeleton` is set to the deepest common exported ancestor of all `skin.Joints` in hierarchical mode (or the sole joint in flattened mode; omitted when flattened with multiple joints or when joints share no exported ancestor).
  - `exportGeomKey` and the mesh cache signature incorporate `hasSkin`, `jointsU16`, and a SHA-256 hash of the prepared joint/weight arrays so skinned and rigid parts never collide while repeated instances of the same skinned model share geometry accessors and meshes.
  - `ExportReport.Skins` records the count of exported glTF skins.

### PBR material maps and omission reporting

- `exportMaterial` embeds decoded PNGs for `BaseColorTexture`, `MetallicRoughnessTexture`, `NormalTexture` (writing `scale` when `NormalScale != 1`), `OcclusionTexture` (writing `strength` when `OcclusionStrength != 1`), and `EmissiveTexture`, attaching `KHR_texture_transform` to every exported texture slot when `Material.UVTransform` is non-identity.
- Because `exportImage` and `exportTexture` already deduplicate by `*Texture` pointer, PNG SHA-256 hash, and `(imageIdx, samplerIdx)`, a shared ORM texture (`ormMap` wired to both `MetallicRoughnessTexture` and `OcclusionTexture`) is embedded once and referenced by both slots.
- When `build.go` composes `metallicMap` / `roughnessMap` into `MetallicRoughnessTexture`, `ExportGLB` exports that composed map and does not report `RoughnessTexture` as skipped. A standalone `RoughnessTexture` without an exported `MetallicRoughnessTexture` is composed into a metallic-roughness map ([#3693](2026-12-09-export-glb-animations-cameras-materials-3693.md)).
- KTX2-only textures in any PBR slot are reported once per unique `*Texture` per material under `ktx2_texture`; `normal_texture`, `metallic_roughness_texture`, `occlusion_texture`, and `emissive_texture` are no longer reported as skipped.

## Alternatives considered

1. **Export only `Built.Skins` (envelope skins) and skip glTF model skins**: simpler because `Built.Skins` is a flat slice, but glTF-skinned models only attach their `*Skin` on `Drawable.Skin` (not `Built.Skins`), so exporting a scene containing a posed `RiggedSimple` model would still lose its skeleton. Collecting skins from exported drawables covers both sources uniformly.
2. **Always emit `UNSIGNED_SHORT` for `JOINTS_0`**: avoids branching on joint count, but doubles `JOINTS_0` buffer size for every standard rig (up to 256 joints, which covers `render3d.MaxSkinJoints`). Selecting `UNSIGNED_BYTE` for `<= 256` joints and `UNSIGNED_SHORT` above matches glTF 2.0 core types and keeps `gltf.Load` decoding identical.
3. **Keep `leg.Node.Local` on `WorldSpace` envelope-skinned mesh nodes**: preserves the authored object transform on the node JSON, but glTF 2.0 ignores a skinned mesh node's transform during skinning, `envelope_skin.go` already baked that transform into the rest mesh vertices, and Khronos glTF-Validator warns on local transforms of skinned mesh nodes. Eliding TRS on childless non-joint `WorldSpace` skinned nodes avoids warnings and double-transform confusion while preserving child placement whenever a skinned node has exported children.

## Consequences

- **Benefits**: envelope-skinned objects (`ObjectDoc.Skin`) and glTF-skinned models round-trip through `ExportGLB` → `gltf.Load` → `scenemodel.Build` with live joint poses, matching `InverseBindMatrices`, `JOINTS_0`/`WEIGHTS_0`, and pixel-matching skinned renders in both hierarchical and flattened modes. Full PBR materials (baseColor, normal + scale, metallicRoughness / ORM, occlusion + strength, emissive) export cleanly with deduplicated PNG buffers. Rigid scenes without extra PBR maps stay byte-identical to existing golden GLBs.
- **Costs**: `ExportGLB` performs a lightweight pre-pass over export roots to validate skins and mark required joint subtrees before emitting nodes. Morph targets, KTX2-only textures, custom shaders, lightmaps, and non-mesh scene objects remain outside `ExportGLB`'s scope and continue to be reported where applicable.
- **Verification**: `go tool nsgo check ./pkg/scenemodel/...`, `go tool nsgo test ./pkg/scenemodel/... -- -run 'ExportGLB|GLB|Envelope|Skin'`, `go run ./tools/changelog check`, and `bun run verify-notes`.
