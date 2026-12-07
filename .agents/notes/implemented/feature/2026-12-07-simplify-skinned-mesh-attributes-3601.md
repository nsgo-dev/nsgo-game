# Agent Note: Preserve Colors, UV2s, and Tangents on SkinnedMesh and SimplifySkinnedMesh

Status: implemented

## Problem

`render3d.SimplifySkinnedMesh` previously operated on `SkinnedMesh` without `Colors`, `UV2s`, or `Tangents` fields, even though `simplifyCore` in `pkg/render3d/simplify.go` already deduplicates, interpolates, and compacts those attributes alongside `Joints` and `Weights` (see [lod-mesh-simplification](2026-12-06-lod-mesh-simplification-3211.md)). Callers decimating a skinned mesh carrying vertex colors, lightmap UV2s, or tangents could not keep both skinning and those attributes in a single pass.

## Decision

Extend `render3d.SkinnedMesh` with the exact optional CPU per-vertex attribute fields already defined on `render3d.Mesh`, wire them through validation, glTF/scenemodel views, and `SimplifySkinnedMesh`, and keep GPU upload layouts unchanged (see [render3d-gpu-skinning](2026-11-24-render3d-gpu-skinning.md)):

- **Struct parity (`pkg/render3d/skin.go`)**: Add `Colors []core.Color`, `Tangents []math3d.Vec4`, and `UV2s []math3d.Vec2` to `SkinnedMesh`, matching `Mesh` verbatim. `SkinnedMesh.Validate` forwards all three slices into its `Mesh.Validate` check so empty slices are accepted, length mismatches fail with `ErrInvalidMesh`, and non-finite `Tangents` or `UV2s` are rejected before simplification or GPU upload. `SkinnedMesh.AppendVertexData` and `UploadSkinnedMesh` keep the 64-byte `SkinnedVertexLayout` unchanged (ignoring the optional CPU attributes after validating them).
- **glTF and scenemodel forwarding**: `SkinnedMeshFromGLTF` forwards `prim.Tangents` and `prim.TexCoords1` directly (matching types, zero copy) while leaving `Colors` to callers because `gltf.Primitive.Colors0` holds linear float `[]math3d.Vec4` rather than packed `[]core.Color`. `scenemodel.Skin.PartSkinnedMesh` forwards `p.Mesh.Colors`, `p.Mesh.Tangents`, and `p.Mesh.UV2s` so rest-mesh views stay complete.
- **Simplification and tangent regeneration (`pkg/render3d/simplify.go`, `pkg/render3d/meshgen.go`)**: `SimplifySkinnedMesh` forwards `Colors`, `UV2s`, and `Tangents` to `simplifyCore` and copies them back onto the result. When the input carried tangents and UVs and at least one collapse ran (`!res.unchanged`), tangents are regenerated via `Mesh.GenerateTangents` to match `SimplifyMesh`. When the skinned mesh had tangents and UVs but no authored normals, `smoothNormalsInPlace` computes temporary area-weighted smooth normals per vertex without welding or reordering vertices—avoiding `Mesh.GenerateNormals(true, 0)`, which would weld vertices sharing position/UV/normal even when their `Joints`/`Weights` differ and misalign the skinning slices. When UVs are absent or the mesh is unchanged, `SimplifySkinnedMesh` keeps `res.tangents` (interpolated and renormalized XYZ with preserved handedness `W`, or cloned on passthrough).

## Alternatives considered

- **Add a separate `SimplifySkinnedMeshWithAttributes` wrapper struct instead of adding fields to `SkinnedMesh`**: keeps `SkinnedMesh` smaller for callers that only upload to the 64-byte GPU layout. Rejected because `Mesh` already carries `Colors`, `Tangents`, and `UV2s` as optional CPU fields ignored by `UploadMesh`, so adding the same three fields to `SkinnedMesh` keeps `Mesh` and `SkinnedMesh` symmetric without fragmenting the API.
- **Call `Mesh.GenerateTangents()` directly on a temporary `Mesh` when `SkinnedMesh.Normals` is empty**: avoids writing `smoothNormalsInPlace`. Rejected because `Mesh.GenerateTangents()` calls `Mesh.GenerateNormals(true, 0)` when `Normals` is empty, which re-indexes and welds vertices without `Joints`/`Weights`, risking vertex-count mismatch or index misalignment with `out.Joints` and `out.Weights`.
- **Auto-convert `gltf.Primitive.Colors0` (`[]math3d.Vec4`) into `SkinnedMesh.Colors` (`[]core.Color`) inside `SkinnedMeshFromGLTF`**: would populate `Colors` from glTF automatically. Rejected because `Colors0` is linear floating-point RGBA (potentially HDR or high precision) while `core.Color` is packed 8-bit RGBA, so silently quantizing inside `SkinnedMeshFromGLTF` would be lossy and inconsistent with `Mesh` (which has no implicit `Colors0` quantization).

## Consequences

- **Benefits**:
  - `SimplifySkinnedMesh` preserves and interpolates `Colors`, `UV2s`, and `Tangents` alongside `Joints` and `Weights` with identical interpolation semantics and determinism to `SimplifyMesh`.
  - Existing `UploadSkinnedMesh` callers and the 64-byte `SkinnedVertexLayout` remain untouched, while malformed optional attributes are caught upfront by `Validate`.
- **Costs**:
  - `SkinnedMesh` gains three slice headers (72 bytes on 64-bit platforms) even when optional attributes are unused.
  - `UploadSkinnedMesh` does not yet upload `Colors`, `Tangents`, or `UV2s` to the GPU; extended skinned GPU vertex layouts remain a separate future change.
