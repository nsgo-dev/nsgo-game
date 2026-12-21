# Agent Note: Deterministic GLB export of built and posed scenes via scenemodel.ExportGLB

Status: implemented

## Problem

`scenemodel.Build` constructs a live `scene3d` node tree with CPU-side `render3d.Mesh` geometry, PBR materials, and decoded `BaseColorTexture` images, and `cutscene.TimelinePlayer.Seek` poses those nodes in place, yet built scenes could only leave the engine as rendered images. The only GLB writer on main was `csg.EncodeGLB` in `pkg/world3d/csg/glb.go` ([World3D CSG BSP](../../implemented/architecture/2026-12-02-world3d-csg-bsp-1394.md)), which handles a single CSG `Result` with factor-only materials and hard-coded its own GLB header and chunk framing. Exporting a full posed scene requires preserving hierarchy, live node transforms, visibility rules, `MeshID`/`MaterialID` sharing, embedded base color textures with samplers, strict determinism, Khronos glTF-Validator compliance, and explicit reporting of omitted maps and scene features.

## Decision

`scenemodel.ExportGLB(b *Built, w io.Writer, opts ExportOptions) error` exports a built scene directly from `b`'s live `scene3d.Node` tree and `Drawables` into a deterministic binary glTF 2.0 (`.glb`) container, sharing GLB container framing with `csg.EncodeGLB` through a new `internal/glb` package.

### Shared container framing (`internal/glb`)

`internal/glb.Write` and `internal/glb.Encode` own the 12-byte GLB header, 4-byte space-padded JSON chunk, optional 4-byte zero-padded BIN chunk (omitted when binary length is zero per glTF 2.0), and `MaxSize` guard. Both `pkg/world3d/csg/glb.go` and `pkg/scenemodel/export_glb.go` delegate to `internal/glb`; because `csg.EncodeGLB` always emits a non-empty binary buffer, its output stays byte-identical.

### Document-order traversal and visibility

`Built.Layers` and `Built.Objects` are Go maps, so `ExportGLB` recovers sibling document order from each mapped node's `Parent().Children()` slice and falls back to sorted map keys for detached nodes. Layer wrapper nodes with identity transforms and no drawable are unwrapped so top-level objects become glTF scene roots directly; a transformed layer node is kept to preserve its subtree's world pose. Subtrees with no included drawable (such as consumed CSG operand children, cameras, and lights) are pruned so no empty leaf nodes are emitted. By default, nodes whose `EffectiveVisible()` or `EffectiveEnabled()` is false are skipped, matching `Built.AppendDrawItems`; `ExportOptions.IncludeHidden` includes them.

When `ExportOptions.Flatten` is set, each included drawable node is emitted as a root node with its world transform decomposed via `Mat4.Decompose()` (falling back to `WorldTransform()` when singular zero scale has no shear, and returning an error wrapping `scene3d.ErrNotDecomposable` on true shear, because glTF 2.0 forbids non-TRS node matrices).

### Geometry deduplication, materials, and omission reporting

In glTF 2.0, a material index lives on each mesh primitive rather than on the node. `ExportGLB` therefore separates two levels of deduplication:

- Binary vertex and index accessors (`POSITION` with `min`/`max`, `NORMAL`, `TEXCOORD_0`, optional `TANGENT`, optional `COLOR_0`, and optional `UNSIGNED_SHORT`/`UNSIGNED_INT` indices) are cached by `MeshID` (plus vertex-color hash when `COLOR_0` is present), so nodes sharing geometry with different materials still share one binary buffer slice.
- glTF `meshes` entries are cached by the drawable's ordered `(geomKey, gltfMaterialIndex)` signature, so instanced models, repeated primitives with the same material, and `GridMap` tiles share one glTF mesh. Only LOD level 0 is exported.

One glTF material is emitted per `MaterialID` in first-seen document order. Emissive factors with any channel above 1 are normalized to `[0, 1]` and paired with `KHR_materials_emissive_strength`; non-identity `Material.UVTransform` on an exported base color texture is emitted as `KHR_texture_transform`; `alphaCutoff` is emitted only for `render3d.AlphaMask` so glTF-Validator reports zero warnings. Decoded `BaseColorTexture.Image` values are normalized through `render3d.PixelBufferFromImageRGBA8` and encoded as deterministic PNGs deduplicated by pointer and SHA-256 hash, preserving sampler filter, mipmap, and wrap modes.

Omitted data is never silently dropped: when `ExportOptions.Report` is non-nil, `ExportGLB` populates counts and `ExportReport.Skipped` with deterministic entries for KTX2-only textures, non-base-color material maps, custom shaders, unattached UV transforms, coarser LODs, lightmaps, and out-of-scope scene objects (cameras, lights, terrains, decals, fog volumes, 3D particle emitters, and probes).

## Alternatives considered

1. **Return `(*ExportReport, error)` from `ExportGLB`**: makes reporting impossible to ignore at the call site, but breaks the issue's proposed `ExportGLB(b *Built, w io.Writer, opts ExportOptions) error` signature and forces callers that only want the GLB bytes to discard a value. Placing `Report *ExportReport` on `ExportOptions` preserves the clean signature while giving callers structured reporting on demand.
2. **Write a generic encoder inside `pkg/gltf` first**: a full `gltf.Document` encoder would have to serialize skins, animations, morph targets, cameras, extensions, and arbitrary buffer layouts that `scenemodel.ExportGLB` does not need yet. Keeping the scene exporter in `pkg/scenemodel` and sharing only the binary container framing in `internal/glb` delivers a complete, validated exporter without prematurely freezing a public `pkg/gltf` writer API.
3. **Keep empty leaf nodes for cameras, lights, and CSG children**: preserves every `scene3d.Node` 1:1, but litters exported assets with empty placeholder nodes for subtracted CSG operands and triggers `NODE_EMPTY` notices in Khronos glTF-Validator. Pruning subtrees without drawables while keeping transform ancestors and reporting skipped non-mesh objects keeps exported assets clean for DCC tools.
4. **Emit raw `"matrix"` on flattened sheared nodes**: preserves shear in raw matrices, but glTF 2.0 requires every node matrix to be decomposable to TRS and Khronos glTF-Validator rejects sheared matrices with `NODE_MATRIX_NON_TRS`. Failing fast with `scene3d.ErrNotDecomposable` matches `scene3d.Node.SetParent` and guarantees every emitted GLB is spec-valid.

## Consequences

- **Benefits**: any built or cutscene-posed scene (primitives, CSG, glTF models, and `GridMap` instances) can be exported to a deterministic, Khronos-validated `.glb` that round-trips through `gltf.Load` and `scenemodel.Build` within the existing golden render tolerance. `csg.EncodeGLB` and `scenemodel.ExportGLB` share one GLB chunk framer with zero duplicate header logic.
- **Costs**: `pkg/scenemodel/testdata/export/` adds two small golden `.glb` fixtures (~70 KB total) and a `validator_report.json` checked against their SHA-256 hashes; any intentional change to exported bytes requires regenerating the fixtures and re-running Khronos `gltf-validator`. glTF skins and decoded PBR material maps (normal, metallic-roughness/ORM, occlusion, emissive) were added in [Export glTF skins and PBR material maps](2026-12-07-export-glb-skins-pbr-maps-3594.md); KTX2 textures, cameras, lights, terrains, morph targets, and animation tracks remain out of scope for `ExportGLB`.
- **Verification**: `go tool nsgo test ./internal/glb ./pkg/world3d/csg ./pkg/scenemodel ./internal/repocheck`, `go tool nsgo check`, `go run ./tools/changelog check`, `bun run verify-notes`, and Khronos `gltf-validator` v2.0.0-dev.3.10 reporting `numErrors: 0` and `numWarnings: 0` on both `repro.glb` and `composite.glb`.
