# Agent Note: Pure-Go OpenVDB Reader and 3D Texture Densification

Status: implemented

## Problem

Smoke, cloud, fire, and SDF level-set assets from Blender, Houdini, and EmberGen ship as OpenVDB (`.vdb`) files, but NSGo Game previously only supported dense NRRD scalar volumes ([2026-12-21-gltf-render3d-3mf-collada-pcd-nrrd-4316.md](2026-12-21-gltf-render3d-3mf-collada-pcd-nrrd-4316.md)) and analytic fog volumes. Because NSGo forbids cgo so one pure-Go codebase targets desktop, mobile, and WebAssembly, linking the C++ `libopenvdb` or `c-blosc` libraries is not an option.

## Decision

`pkg/render3d` provides a pure-Go, zero-cgo OpenVDB reader (`openvdb.go`, `openvdb_blosc.go`) following the same package placement and loader conventions as the NRRD reader (`LoadOpenVDB`, `LoadOpenVDBBytes`, `LoadOpenVDBFS`, sentinel `ErrInvalidOpenVDB`) and integrating directly with [GPUTexture3D](2026-12-22-render3d-texture3d-array-depth-custom-4274.md) and `FogVolumeDensityGrid`.

### Wire Contract and Tree Representation

- **Header and metadata**: Parses magic `0x0000000056444220` (`" BDV\0\0\0\0"`), file versions `221..225`, library major/minor, `hasGridOffsets`, legacy `< 222` header compression or `>= 222` per-grid `uint32` compression, 36-byte ASCII UUID, and length-prefixed typed metadata (`string`, `bool`, `int32`, `int64`, `float`, `double`, `vec2{i,s,d}`, `vec3{i,s,d}`, `mat4{s,d}`). Unknown metadata types are skipped safely by byte length and preserved in `Raw`.
- **Transforms**: Decodes `AffineMap`, `UnitaryMap`, `ScaleMap`, `UniformScaleMap`, `TranslationMap`, `ScaleTranslateMap`, `UniformScaleTranslateMap`, and `NonlinearFrustumMap`. OpenVDB's row-major row-vector `Mat4d` maps 1:1 onto `math3d.Mat4`'s column-major column-vector layout.
- **Sparse 5-4-3 trees**: Decodes `RootNode` -> `InternalNode(5)` -> `InternalNode(4)` -> `LeafNode(3)` for `float`, `half` (both native v225 `Tree_HalfFloat_5_4_3` and `is_saved_as_half_float` / `*_HalfFloat`), `double`, `vec3s`, `vec3d`, `bool`, `mask`, `int32`, and `int64` trees, including grid instancing. Both active tiles and non-background inactive tiles (such as `-background` interior tiles of SDF level sets) are retained in coordinate-aligned tile maps so `Value(i, j, k)` is exact across the full domain while `Bounds()`, `ActiveVoxelCount()`, and `Stats()` report active-only statistics matching `vdb_print`.
- **Compression**: Supports uncompressed, `compress/zlib`, OpenVDB active-mask metadata (`0..6`, including two-inactive selection masks for narrow-band SDFs), and a compact pure-Go Blosc 1.x container decoder (`openvdb_blosc.go`) supporting `MEMCPYED`, raw LZ4 block decompression, `compress/zlib`, byte-unshuffle, and bit-unshuffle. Unsupported Blosc codecs (`blosclz`, `snappy`, `zstd`) return a clear error wrapping `ErrInvalidOpenVDB`.
- **Densification and GPU upload**: Converts OpenVDB's Z-fastest leaf layout (`(x<<6)|(y<<3)|z`) into GPU X-fastest volume order (`x + nx*(y + ny*z)`) via `DensifyFloat32`, `DensifyVec3`, `DensifyR16F`, `DensifyFogVolumeDensityGrid`, `DensifyTexture3DDesc`, and `UploadOpenVDBTexture3D` targeting `FormatR8Unorm`, `FormatR32Float`, `FormatRGBA16Float`, and `FormatRGBA32Float`.
- **Bounded parsing**: Enforces explicit caps on file size, metadata counts/lengths, grid counts, root tiles/children, leaf nodes, compressed chunk sizes, and dense voxel counts so malformed or hostile inputs fail cleanly without panics or unbounded allocation.

## Alternatives considered

- **Wrap C++ OpenVDB via cgo**: Would support every Blosc codec and exotic tree configuration, but violates NSGo's pure-Go rule and breaks WebAssembly and cross-compilation builds.
- **Add an external third-party Blosc/LZ4/Zstd dependency to `go.mod`**: Would add Zstd support inside Blosc, but increases root module dependency weight for codecs that standard Blender/Houdini VDB exports rarely require (OpenVDB defaults to Blosc+LZ4). Adding Zstd later remains backwards-compatible because unsupported Blosc codecs already return a typed error.
- **Place the reader in a new `pkg/openvdb` package**: Would split volume loaders across packages; keeping it alongside `nrrd.go` in `pkg/render3d` gives direct access to `Texture3DDesc`, `UploadTexture3D`, `FogVolumeDensityGrid`, and internal IEEE-754 half-float helpers without circular imports.

## Consequences

- **Benefits**: Zero-cgo, WASM-compatible OpenVDB loading directly into sparse CPU grids, `GPUTexture3D`, and `FogVolumeDensityGrid` with no new external dependencies.
- **Costs**: Only standard `5-4-3` tree configurations are decoded; non-standard tree topologies and Blosc `zstd`/`snappy`/`blosclz` chunks are rejected with explicit `ErrInvalidOpenVDB` errors.
