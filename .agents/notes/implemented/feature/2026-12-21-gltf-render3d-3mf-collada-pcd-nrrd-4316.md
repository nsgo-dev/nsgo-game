# Agent Note: Pure-Go 3MF, Collada, PCD, and NRRD loaders in pkg/gltf and pkg/render3d

Status: implemented

## Problem

`pkg/gltf` loaded `.gltf`/`.glb`, `.obj`, `.stl`, `.ply`, and `.fbx`, while `pkg/render3d` had no point-cloud `.pcd` or volumetric `.nrrd` loaders (#4316). CAD/3D-printing viewers (`.3mf`), ROS/URDF robotics and SketchUp scenes (`.dae`), LiDAR/PCL point clouds (`.pcd`), and medical/scientific 3D scalar volumes (`.nrrd`) required external conversion before use.

## Decision

Four zero-cgo, stdlib-only loaders are implemented across `pkg/gltf` and `pkg/render3d` with strict untrusted-input guards:

- **3MF (`pkg/gltf/threemf.go`)**: `Load3MF`, `Load3MFBytes`, `Load3MFFS`, and `.3mf` dispatch in `LoadModelFS`. Opens OPC ZIP archives via `archive/zip` with entry-count, per-entry, and cumulative uncompressed size caps (`io.LimitReader`) to block zip bombs; parses `_rels/.rels` (`3dmodel` relationship, falling back to `3D/3dmodel.model`) and `.model` parts with an XXE-safe XML reader (`Strict = true`, empty `Entity` map, rejecting `DOCTYPE`/`ENTITY` directives, bounded nesting depth and element count); scales `<model unit>` (default `millimeter` = `0.001` m) to meters; converts 3MF 3×4 row-vector affine matrices (`[x y z 1] * M`) into glTF column-major matrices with meter-scaled translations; resolves `<basematerials>` (`displaycolor` sRGB → linear `baseColorFactor`, alpha → `BLEND`) and `<m:colorgroup>` per-vertex `COLOR_0`; supports multi-level `<components>` hierarchies and external Production Extension `p:path` model parts with cycle and depth guards; and packs a validated GLB via `gltf.Load`.
- **Collada (`pkg/gltf/collada.go`)**: `LoadCollada`, `LoadColladaBytes`, `LoadColladaFS`, and `.dae` dispatch in `LoadModelFS`. Uses the same XXE-safe XML reader; normalizes `<asset>` `<unit meter>` and `<up_axis>` (`Y_UP`, `Z_UP`, `X_UP`) via a proper right-handed rotation `B` (`det = +1`) and similarity conjugation `M' = G * M * G^-1` on node transforms; decodes `<triangles>`, `<polylist>` (reusing `triangulatePolygon` ear-clipping for quads and concave n-gons), `<polygons>`, and `<lines>` (`ModeLines`) with multi-input offset indexing (`POSITION`, `NORMAL`, V-flipped `TEXCOORD_0`/`TEXCOORD_1`, `COLOR_0`); maps Lambert/Phong/Blinn/Constant effects (shininess → roughness, `A_ONE`/`RGB_ZERO` transparency, `KHR_materials_unlit`, and traversal-checked `fs.FS` PNG/JPEG/WebP textures); and expands nested `<node>` and `<instance_node>` hierarchies with cycle detection and per-binding mesh caching.
- **PCD (`pkg/gltf/pcd.go`, `pkg/render3d/pcd.go`)**: `gltf.LoadPCD`, `LoadPCDBytes`, `LoadPCDFS` (and `.pcd` dispatch in `LoadModelFS`) decode PCD v0.5–v0.7 headers across `ascii`, `binary` (AoS), and `binary_compressed` (pure-Go LZF decompressor with strict output-size matching and SoA column-major de-interleaving) for `x/y/z`, packed `rgb`/`rgba`, `normal_x/y/z`, `intensity` (`_intensity`), multi-count and `_` padding fields, and `VIEWPOINT` metadata (persisted in `Document.Extras`), skipping non-finite points cleanly. `render3d.PCDCloud`, `LoadPCD`, `LoadPCDBytes`, `LoadPCDFS`, and `PCDCloudFromGLTF` expose CPU point-cloud arrays without colliding with the planned `render3d.PointCloud` renderable (#4257).
- **NRRD (`pkg/render3d/nrrd.go`)**: `LoadNRRD`, `LoadNRRDBytes`, and `LoadNRRDFS` decode NRRD0001–NRRD0005 3D scalar volumes (and 4D volumes with a singleton size-1 channel axis) across `int8`, `uint8`, `int16`, `uint16`, `int32`, `uint32`, `float32`, and `float64` in `raw`, `gzip`/`gz` (bounded via `io.LimitReader(gz, expectedRawBytes+1)`), and `ascii` encodings, both little- and big-endian, with attached or traversal-checked detached `data file` payloads, `spacings`/`space`/`space origin`/`space directions`, and `key:=value` metadata. `*NRRDVolume` provides `At`, `SampleTrilinear`, `ToR8`, `ToR16F`, `ToRGBA16F`, `ToR32F`, `ToDensityGrid`, and `UploadNRRDTexture3D` targeting `gpu.Dim3D` textures (`FormatR8Unorm`, `FormatRGBA16Float`, `FormatR32Float`) without colliding with the planned `render3d.GPUTexture3D` wrapper (#4274).

Related notes: [Pure-Go binary and ASCII FBX loader in pkg/gltf](2026-12-21-gltf-fbx-loader-4314.md), [PLY loader, OBJ/STL/PLY exporters, and OBJ/MTL import upgrades in pkg/gltf](2026-12-21-gltf-ply-obj-stl-exporters.md).

## Alternatives considered

- **Using external Go or C libraries for 3MF/Collada/LZF/NRRD**: violates `AGENTS.md`'s pure-Go/no-cgo boundary or adds third-party dependencies for simple formats easily parsed with stdlib `archive/zip`, `compress/gzip`, `encoding/xml`, and `encoding/binary`.
- **Naming the render3d types `PointCloud` and `GPUTexture3D` directly**: issues #4257 and #4274 are still open for the full point-cloud renderer and first-class 3D texture wrapper; using `PCDCloud` and `NRRDVolume`/`UploadNRRDTexture3D` avoids API and merge collisions while remaining ready to plug into both once landed.
- **Duplicating the PCD/LZF parser in both `pkg/gltf` and `pkg/render3d`**: keeping the single canonical PCD parser in `pkg/gltf` and building `render3d.PCDCloud` via `PCDCloudFromGLTF` eliminates duplicate decompression code and guarantees identical security bounds.

## Consequences

- **Benefits**: Pure-Go, cross-platform (including `js/wasm`) loading of 3MF, Collada, PCD, and NRRD assets with zero new dependencies, validated through unit/conformance tests and four fuzz targets (`FuzzLoad3MF`, `FuzzLoadCollada`, `FuzzLoadPCD`, `FuzzLoadNRRD`).
- **Costs and known limits**: 3MF texture2dgroup/beam-lattice extensions fall back to default material geometry; Collada skeletal `<controller>`/`<library_animations>` are not imported; NRRD multi-file `LIST`/`%d` detached series and multi-channel 4D tensor volumes are refused with explicit errors.
