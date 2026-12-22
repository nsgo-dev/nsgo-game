# Agent Note: Pure-Go USD/USDZ loader in pkg/gltf and 64-byte-aligned USDZ exporter in pkg/scenemodel

Status: implemented

## Problem

`pkg/gltf` loaded glTF/GLB, VRM, OBJ, STL, PLY, FBX, 3MF, Collada, and PCD, and `pkg/scenemodel` exported `.glb`, but NSGo Game had no OpenUSD (`.usda`, `.usdc`, `.usdz`) loader or exporter (#4315). USDZ is the native 3D and AR interchange format on iOS, macOS, and visionOS (Apple AR Quick Look and RealityKit) and a standard interchange format across Blender, Pixar OpenUSD, and Omniverse pipelines.

## Decision

Pure-Go, zero-cgo OpenUSD loading and USDZ exporting are implemented with stdlib packages only (no `go.mod` additions):

- **USD / USDZ loader (`pkg/gltf/usd.go`, `pkg/gltf/usd_ascii.go`, `pkg/gltf/usd_crate.go`)**: `LoadUSD`, `LoadUSDZ`, `LoadUSDA`, `LoadUSDC` (with `*Bytes` and `*FS` variants) and case-insensitive `.usdz`/`.usda`/`.usdc`/`.usd` dispatch in `LoadModelFS` decode into a shared USD IR (`usdLayer`/`usdPrim`/`usdProp`/`usdValue`) and pack a validated `*gltf.Document` through `packGLB` + `Load`.
  - **USDZ container**: bounded `archive/zip` reader enforcing entry-count (`4096`), per-entry (`64 MiB`), and cumulative uncompressed (`128 MiB`) caps, rejecting absolute paths, drive prefixes, backslashes, and `..` traversal; locates the first `.usd`/`.usdc`/`.usda` root layer and composes relative `subLayers` up to depth `8`.
  - **USDA ASCII (`usd_ascii.go`)**: recursive-descent lexer/parser with nesting-depth (`128`), prim-depth (`64`), prim-count (`100,000`), array-element (`16,000,000`), and time-sample (`1,000,000`) bounds; supports stage/prim/property metadata, typed arrays, tuples, `matrix4d`, `.connect`, `rel`, and `.timeSamples`.
  - **USDC binary Crate (`usd_crate.go`)**: parses `PXR-USDC` headers, TOC, `TOKENS`, `STRINGS`, `FIELDS`, `FIELDSETS`, iterative stack-based `PATHS` tree reconstruction with cycle detection, `SPECS`, `ValueRep` inline/external unpacking, `PathListOp`/`TokenListOp`/`TokenVector`, `TimeSamples`, and compressed integer/float arrays using pure-Go LZ4 block, `TfFastCompression` chunked framing, and `Sdf_IntegerCompression` 32/64-bit delta decoders. Binary `GfQuat` `(x, y, z, w)` storage is normalized to USD semantic `(w, x, y, z)` in the IR before coordinate conversion to glTF `(x, y, z, w)`.
  - **Scene conversion (`usd.go`)**: normalizes `upAxis = "Z"` (via `-90°` around `+X`) and `metersPerUnit` to glTF right-handed Y-up meters; evaluates `xformOpOrder` (including `!invert!` and Euler `rotateXYZ`..`rotateZYX`); triangulates quads/n-gons via `triangulatePolygon`; flips `orientation = "leftHanded"` winding; handles `vertex`/`faceVarying`/`uniform`/`constant` interpolation and `:indices` overrides with V-flipped `primvars:st` UVs; supports `GeomSubset` multi-material primitives; resolves `UsdPreviewSurface` + `UsdUVTexture` + `UsdPrimvarReader_float2` + `UsdTransform2d` networks (packing separate metallic/roughness and base-color/opacity maps as needed, mapping `clearcoat`, `ior`, `emissiveColor`, `opacityThreshold`, and `normal` scale/bias); and converts `timeSamples` transform tracks into `gltf.Animation` channels.
- **USDZ exporter (`pkg/scenemodel/export_usdz.go`)**: `ExportUSDZ(b *Built, w io.Writer, opts USDZExportOptions)` and `EncodeUSDZ(b *Built, opts USDZExportOptions)` emit a deterministic uncompressed (`Store`, method `0`) ZIP archive with fixed DOS timestamps, no data descriptors, and Pixar `0x1986` local-header extra fields padding every entry's payload offset to a multiple of `64` bytes for `mmap`. Entry 0 is a deterministic `#usda 1.0` root layer with sanitized unique USD identifiers, `Xform`/`Mesh` hierarchy (with optional `Flatten`, `IncludeHidden`, and `GLBAnimation` `timeSamples`), V-flipped `primvars:st` UVs, `UsdPreviewSurface` PBR shader graphs, and deduplicated PNG (or JPEG via `USDZTextureJPEG`) textures under `textures/`.

Related notes: [Pure-Go 3MF, Collada, PCD, and NRRD loaders in pkg/gltf and pkg/render3d](2026-12-21-gltf-render3d-3mf-collada-pcd-nrrd-4316.md), [Pure-Go binary and ASCII FBX loader in pkg/gltf](2026-12-21-gltf-fbx-loader-4314.md).

## Alternatives considered

- **Using `archive/zip.Writer` for USDZ output**: `archive/zip.Writer` sets bit 3 (data descriptors) and provides no clean control over 64-byte local payload alignment without patching headers; a dedicated ~100-line deterministic Store ZIP writer guarantees exact `offset % 64 == 0`, zero data descriptors, and byte-identical output.
- **Binding Pixar OpenUSD via cgo or third-party Go LZ4 libraries**: violates the pure-Go/no-cgo architecture boundary and would add external module dependencies for a small, self-contained LZ4 block decoder and Crate reader.
- **Exporting `.usdc` instead of `.usda` as the root layer inside USDZ**: `#usda 1.0` is human-inspectable, deterministic, accepted natively by Apple AR Quick Look, RealityKit, Blender, and OpenUSD, and aligns with the repository's plain-text authoring principles; binary `.usdc` remains supported on the loader side for interop with existing Apple/OpenUSD packages.

## Consequences

- **Benefits**: Full pure-Go cross-platform (including iOS/macOS/Web) USDZ export and `.usdz`/`.usda`/`.usdc` import with zero new dependencies, verified by alignment/determinism/round-trip tests (`pkg/scenemodel/export_usdz_test.go`) and `.usda`/`.usdz`/synthetic-`.usdc`/adversarial tests (`pkg/gltf/usd_test.go`).
- **Costs and known limits**: `UsdSkel` skeletal skinning, blend shapes, `MaterialX` shaders, and Crate `0.12+` `TsSpline` / `ArrayEdit` values are not yet mapped; `sceneformat` YAML `model:` extension validation still restricts declarative scene YAML to `.gltf`/`.glb`/`.obj`/`.stl` until updated separately.
