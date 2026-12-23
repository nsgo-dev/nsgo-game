# Agent Note: Expose OBJ source topology from pkg/gltf

Status: implemented

## Problem

`gltf.LoadModelFS` converts Wavefront OBJ files into an in-memory glTF document (`pkg/gltf/importmodel.go`), which fan-triangulates polygons, renumbers vertices by first face use, splits meshes on both `o` and `g`, regroups faces by `usemtl`, flips UV V coordinates, and bakes smoothing groups into resolved vertex normals (#4925). That matches the glTF rendering contract established in [Import OBJ and STL scene models through glTF](2026-12-05-obj-stl-model-import.md), but DCC-style consumers such as headless-kiln's Blender Import OBJ evaluator and mesh editors cannot recover n-gon face sizes, `v` order, file face order, `o`-only object boundaries, or smoothing groups from the converted glTF document.

## Decision

`pkg/gltf` exposes `LoadOBJTopology(data []byte)` and `LoadOBJTopologyFS(fsys fs.FS, path string)` in `pkg/gltf/obj_topology.go`, returning `*OBJTopology` directly from a dedicated pure-Go OBJ line parser while leaving `LoadModelFS` and its `gwob`-backed glTF conversion completely unchanged:

- **Vertex tables in file order**: `Positions`, optional `Colors` (from extended `v x y z r g b [a]`), raw non-V-flipped `TexCoords`, and `Normals` preserve exact `v`, `vt`, and `vn` statement order.
- **Objects and groups**: `Objects` split only on `o` statements (faces before any `o` go into a leading default object with `Name == ""`). `g` statements never split objects; active group names are recorded per face on `OBJFace.Groups`.
- **Faces and indices**: `OBJFace.Corners` preserves exact polygon arity (triangles, quads, pentagons, n-gons) and file face order without regrouping by `usemtl`. Positive 1-based and negative relative indices resolve against the table length at the face line; absent `vt` or `vn` indices are `-1`, allowing mixed face layouts in one file. Out-of-range, zero, or malformed indices fail with the file and line number.
- **Smoothing groups**: `SmoothingGroup` reports `0` for `s off`, `s 0`, or unset, `1` for `s on`, and the positive integer for `s <n>`. Non-numeric smoothing group names are preserved in `SmoothingGroupName` and assigned collision-free positive IDs not used by any numeric smoothing group in the file.
- **Materials**: `MaterialNames` records unique `usemtl` names in order of first face use, and `OBJFace.Material` indexes it (`-1` when none). `LoadOBJTopologyFS` additionally parses `mtllib` files with the existing `parseMTL` helper and populates `Materials` in the same index order as `MaterialNames`.

## Alternatives considered

- **Attach topology metadata to `*gltf.Document` via `extras` or a `LoadModelFS` option**: Reusing `LoadModelFS` would require either replacing `gwob` in the glTF path or running two parsers and serializing polygon topology into untyped JSON extras. That would risk subtle regressions in existing glTF/renderer output and force callers that only want source topology to pay for triangulation, normal synthesis, and base64 buffer encoding.
- **Replace `gwob` inside `importOBJ` and derive both glTF and topology from one parser**: Unifying both paths would eliminate the `gwob` dependency eventually, but `importOBJ` has extensive behavior pinned by existing tests and fuzzers. Keeping `LoadOBJTopology` independent avoids scope creep and guarantees zero change to `LoadModelFS`.

## Consequences

- **Benefits**: Callers needing Blender-compatible OBJ topology (n-gons, `v` order, file face order, `o` boundaries, `g` metadata, smoothing groups, and MTL references) get a typed, zero-triangulation Go API without affecting any existing `LoadModelFS` consumer.
- **Costs**: `pkg/gltf` now maintains a small standalone OBJ parser alongside `gwob` in `importmodel.go`; both share `parseMTL` and `mtlImagePath` for MTL handling, so MTL parsing stays single-sourced.
