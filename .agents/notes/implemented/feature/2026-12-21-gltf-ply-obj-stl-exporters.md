# Agent Note: PLY loader, OBJ/STL/PLY exporters, and OBJ/MTL import upgrades in pkg/gltf

Status: implemented

## Problem

`pkg/gltf` imported `.gltf`/`.glb`, `.obj` (+`.mtl`), and `.stl` via `LoadModelFS`, but had three interoperability gaps (#4299):

1. No PLY mesh or point-cloud loader or exporter.
2. No non-GLB 3D exporters (`ExportOBJ`, `ExportSTL`, `ExportPLY`) for CAD, 3D printing, and external mesh tool round-trips.
3. OBJ/MTL import ignored `map_Ke`, `map_d`, `-s`/`-o` texture UV transform options, `Ns`/`Ks` roughness fallback when `Pr` was omitted, `.webp` textures, and smoothing groups (`s <group>`) when `vn` was absent.

## Decision

- **Pure-Go PLY loader (`pkg/gltf/ply.go`)**: `LoadPLY`, `LoadPLYBytes`, `LoadPLYFS`, and `.ply` dispatch in `LoadModelFS` parse `ascii 1.0`, `binary_little_endian 1.0`, and `binary_big_endian 1.0` headers and bodies without adding third-party dependencies. All standard scalar types (`char`/`int8` through `double`/`float64`) and list properties are supported; unknown elements and properties are skipped by their declared field/byte widths, and duplicate property names or colliding `"_..."` custom attribute names are rejected. Polygons fan-triangulate into `ModeTriangles`, while 0-face or faceless PLYs load as `ModePoints` point clouds. Integer vertex colors normalize to `[0, 1]`, standard UV aliases (`s/t`, `u/v`, `texture_u/texture_v`) map to `TEXCOORD_0`, and extra scalar vertex properties become underscore-prefixed `Primitive.Custom` attributes. Strict pre-allocation bounds (`maxPLYFileBytes`, vertex/face/triangle/list caps, cumulative vertex+index decoded byte budget of `DefaultMaxDecodedBytes/2` to account for `gltf.Load`'s base64+decoded charge, remaining-byte checks, index range checks, and finiteness checks) guard against malformed or adversarial files. The decoded geometry encodes into glTF 2.0 JSON and loads through `gltf.Load` so every PLY asset satisfies the same validation contract.
- **Pure-Go exporters (`pkg/gltf/export.go`, `export_obj.go`, `export_stl.go`, `export_ply.go`)**: `ExportOBJ`, `ExportSTL`, and `ExportPLY` traverse the active scene graph in deterministic pre-order (falling back to parentless root nodes when `Scenes` is empty and `Scene <= 0`), compute node world matrices and inverse-transpose normal matrices locally without mutating `*Document`, flip triangle winding on negative-determinant reflections, and validate attribute counts, index bounds, accessor bounds, material factors, and finiteness. `ExportOBJ` enforces a uniform `v/vt/vn` layout across all faces in the output file, tracks emitted `vn` counts directly, resets `usemtl` with an unreferenced sentinel name when transitioning from a materialed primitive to an unmaterialed one, rejects control characters or leading `-` in `MTLName`/`TextureNames`/`Image.URI`, flips V back to OBJ bottom-left space, and writes MTL with PBR factors (including explicit `Ke 0 0 0` when `EmissiveTexture` is set), texture maps, and inverse `-s`/`-o` transforms. `ExportSTL` emits binary (with a header guaranteed never to start with `"solid"`) or ASCII STL and skips non-triangle primitives (returning an explicit error if no triangles exist). `ExportPLY` emits binary LE/BE or ASCII PLY for triangle meshes, indexed or non-indexed point clouds (`ModePoints`), and line primitives (`element edge`), preserving normals, colors, UVs, and sanitized custom attributes.
- **OBJ/MTL upgrades (`pkg/gltf/importmodel.go`)**:
  - `parseMTL` parses `map_Ke` (defaulting `emissiveFactor` to white when `Ke` is omitted), `map_d` (packed into `baseColorTexture` alpha with `alphaMode: BLEND`), `Ns`/`Ks` specular-to-roughness fallback when `Pr` is absent (`sqrt(2 / (Ns + 2))` or `1 - max(Ks)`), and `-s`/`-o` options on all `map_*` directives mapped to `KHR_texture_transform` with exact V-axis conversion (`offset_v = 1 - sv - ov`); packed texture pairs (`map_Kd`+`map_d`, `map_Pr`+`map_Pm`) require matching effective UV transforms.
  - `readMTLImage` accepts `.webp`, checks `image.DecodeConfig` for exact `"webp"` format and `DefaultMaxDecodedBytes` pixel bounds before decoding, and embeds it using `EXT_texture_webp`; packed image decodes enforce the same dimension cap before pixel allocation.
  - When `vn` is absent, `computeNormals` uses `gwob.Group.Smooth` (normalizing `s on` to `s 1`) to accumulate area-weighted smooth normals per `(mesh, smoothingGroup, position)` while keeping `s off` / `s 0` faces flat-shaded and splitting hard edges across smoothing-group boundaries.

Related note: [Import OBJ and STL scene models through glTF](2026-12-05-obj-stl-model-import.md).

## Alternatives considered

- **Using a third-party PLY parser or exporter library**: Go's ecosystem lacks a maintained zero-cgo PLY package supporting all three encodings, arbitrary unknown elements, custom scalar vertex attributes, and strict DoS pre-checks. Writing a focused pure-Go parser and exporter inside `pkg/gltf` avoids new dependencies and enforces the exact memory and finiteness budgets required by fuzzing.
- **Direct pass-through of OBJ `-o`/`-s` into `KHR_texture_transform` without V-axis conversion**: passing `offset_v = ov` directly while flipping `vt` coordinates (`v_gltf = 1 - v_obj`) shifts and scales textures in the wrong vertical direction. Applying `offset_v = 1 - sv - ov` makes `TransformTexCoords` mathematically identical to OBJ UV space and round-trips losslessly through `ExportOBJ`.
- **Converting WebP MTL textures to PNG on import**: re-encoding WebP to PNG would lose the original WebP bytes and bloat embedded buffers. Since `pkg/gltf` already supports `EXT_texture_webp` and pure-Go WebP decoding, preserving WebP images under `EXT_texture_webp` keeps buffers compact and consistent with glTF assets.

## Consequences

- **Benefits**: `pkg/gltf` supports round-trip import and export across PLY (meshes and point clouds), OBJ+MTL, and STL (binary and ASCII) in pure Go (including `GOOS=js GOARCH=wasm`), and real-world OBJ+MTL exports with emissive/opacity/WebP maps, UV transforms, Phong shininess, and smoothing groups load accurately.
- **Costs and known limits**: `ExportOBJ` emits material map filenames without writing separate image files to disk (callers provide or map filenames via `OBJExportOptions.TextureNames`), and `KHR_texture_transform` rotation has no Wavefront MTL equivalent so only scale and offset round-trip through OBJ+MTL.
