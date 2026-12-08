# Agent Note: Cold-start initialization and memory footprint optimizations

Status: implemented

## Problem

Profiling `cmd/game` and `examples/lantern3d` with `GODEBUG=inittrace=1` alongside allocation profiles of core asset, scene, and save pipelines exposed major cold-start and transient-memory bottlenecks before `main()` even ran and during normal loading/serialization:

- `internal/gamecli` eagerly loaded all 27 embedded project template manifests and decoded/validated all 27 gallery PNG covers inside package `init()` (~432 ms, ~161 MB, ~7.34M allocs). `pkg/tooling/storecapture`'s `checkNotBlank` also called `image.Image.At(x, y)` per pixel, boxing two interfaces per pixel.
- `pkg/editor` eagerly parsed both embedded locale catalogs (`locales/en.yaml` and `locales/zh.yaml`, ~540 KB / 11,147 strings) in `init()`. Inside `pkg/l10n`, `Catalog.LoadYAML` parsed YAML twice (`Decode(&t)` + `yaml.Unmarshal(&root)`), ran `ValidateStringTable` twice, parsed plain literal strings without `{}` into AST slices, and allocated three cycle-check maps over all keys even when no `{@ref}` references were present.
- `pkg/scenemodel` eagerly assembled 72 WGSL shader variants in package `init()`, with `stripWGSLFunctions` repeatedly reallocating and copying the entire shader source string per removed helper (~79 MB at startup on every 3D game binary).
- `pkg/ktx2` and `pkg/render3d` built lookup tables (including a 4.2M-iteration `bc7Mode5Solid` loop and `math.Pow` sRGB tables) inside `init()`.
- `pkg/statedump.Encode` built tens of thousands of `yaml.Node` allocations and passed them through `yaml.v3`'s reflection emitter, amplifying a ~208 KB dump into ~55.7 MB / 113,563 allocs per encode.
- `pkg/render3d` copied `*image.NRGBA` pixel buffers before `WriteTextureMip` (even though NSGo's GPU device clones upload bytes synchronously), called `math.Pow` three times per texel in sRGB mipmap generation, allocated a fresh buffer per mip level, and allocated unpooled staging buffers per mesh upload.
- `pkg/world3d.TerrainLOD` allocated four slices per chunk on cold build (~16,000 allocs across 3,890 visible chunks) plus temporary sample/edge slices on every chunk build.
- `pkg/save` re-marshaled and re-scanned multi-megabyte `json.RawMessage` payloads to wrap the JSON envelope, copied the full payload into a temporary buffer for HMAC sealing, decoded the payload twice in `parseEnvelope` (`checkEnvelopeKeys` + `json.Unmarshal`), and round-tripped zero-value targets through JSON in `unmarshalClean`.
- `pkg/pathfind3d/navbake3d` grew heightfield and compact span slices from empty capacity on every bake and allocated a per-solid `map[int]int`, while `pkg/gltf/internal/draco` allocated fresh rANS LUTs and a separate `[]uint32` symbol staging slice per attribute.

## Decision

Move heavy package-level initialization out of `init()` behind `sync.Once` lazy initializers, and eliminate redundant allocations and passes in hot loading, serialization, and geometry pipelines while preserving all public APIs, determinism, error reporting, and format conformance:

1. **Lazy startup initialization**:
   - `internal/gamecli`: defer embedded template manifest/cover parsing and validation to `ensureProjectTemplatesLoaded()` via `sync.Once`, invoked on demand by `listedTemplates` and template queries. Add concrete `*image.NRGBA`/`*image.RGBA`/`*image.Paletted` fast paths in `storecapture.checkNotBlank`.
   - `pkg/scenemodel`: rewrite `stripWGSLFunctions` to single-pass sorted span removal into a single pre-grown `strings.Builder`; cache preludes and assemble all 71 unexported WGSL shader variants lazily on first pipeline use while keeping exported `ShaderWGSL` unchanged.
   - `pkg/l10n` & `pkg/editor`: decode YAML once into `yaml.Node` via `decodeStringTableNode` with line/column `loaderr.Error` preservation, skip redundant second validation in `Catalog.LoadYAML`, leave plain literal strings without `{}` unparsed (`nil` AST), skip ref-cycle maps when no `"{@"` appears, and defer `defaultEditorCatalog` initialization behind `sync.Once`.
   - `pkg/ktx2`: defer UASTC, ETC1S, sRGB-to-linear, and Zstd predefined FSE tables behind `sync.Once`, and reduce `bc7Mode5Solid` precomputation from O(256×128×128) to single-pass O(128×128).
2. **Low-allocation serialization and save pipelines**:
   - `pkg/statedump`: emit deterministic 2-space YAML directly from JSON byte slices in `Encode` (delegating complex multiline/non-ASCII scalars and nested sequences to `yaml.v3` for byte-identical output), replace per-component `json.NewDecoder` with a direct `[]byte` JSON scanner, replace regex base-60 checks with a zero-alloc scanner, write JSON strings directly in `nodeToJSON`, slab component slices in `Parse`, and compute `Validate` error paths lazily using binary search for parent checks.
   - `pkg/save`: assemble the compact JSON envelope directly around marshaled `raw` bytes, stream HMAC seal inputs directly into `hash.Hash`, scan and validate top-level envelopes in a single zero-copy pass (cloning small `header` slices so `Headers()` never pins large save blobs, and falling back to `json.Unmarshal` on syntax errors to preserve exact `loaderr.Locate` diagnostics), and skip the zero-value deep copy in `unmarshalClean`.
3. **Pooled and slabbed 3D asset & world builders**:
   - `pkg/render3d`: pass a zero-copy read-only `PixelBuffer` view for `*image.NRGBA` uploads, replace per-texel `math.Pow` in `linearToSRGBByte` with a lazy exact 255-threshold + 512-bucket coarse LUT, reuse two pooled ping-pong mip buffers across mip levels, and pool transient mesh upload staging buffers (safe because NSGo's `CreateBuffer` and `WriteTexture` clone input bytes synchronously).
   - `pkg/world3d`: use stack arrays for chunk sample offsets and stitched edge anchors, slab cold-built chunk vertex buffers into 1,024-vertex blocks (bounding retention granularity for `EvictHiddenMeshes`), cache canonical regular-grid index slices per `(w, ht)` inside `TerrainLOD`, and compute `Heightmap.vertexNormal` directly from `Heights`.
   - `pkg/pathfind3d/navbake3d` & `pkg/gltf/internal/draco`: pool `navbake3d` bake workspaces (capped at 256k cells/spans), pre-count walkable spans before allocating compact heightfields, replace per-solid `map[int]int` with a flat reset-on-touched index slice, pool Draco `ransSymbolDecoder` tables, replace integer division in `ransSymbolDecoder.decode` with bit shifts/masks, and decode integer attribute symbols directly into `[]int32`.

## Verification

Paired A/B measurements against `origin/main` (`4fdae66571`) on macOS arm64 (Go 1.26):

- **`cmd/game version` cold start**: wall-clock `1234.44 ms → 80.63 ms` (15.3×); total `init()` `1517.25 ms → 34.90 ms` (43.5×) / `279.80 MB → 9.12 MB` (30.7×) / `7.91M → 93.2k` allocs (84.9×); `nsgo-dev/game` packages `init()` `1471.70 ms → 9.11 ms` (161.6×) / `273.06 MB → 2.36 MB` (115.7×) / `7.84M → 20.0k` allocs (391.8×).
- **`examples/lantern3d` cold start**: total `init()` `180.39 ms → 22.17 ms` (8.1×) / `76.80 MB → 1.76 MB` (43.6×); `nsgo-dev/game` packages `init()` `143.64 ms → 1.64 ms` (87.6×) / `75.75 MB → 0.72 MB` (105.1×).
- **`pkg/l10n` (`en.yaml` + `zh.yaml`, 540 KB)**: `157.7 ms → 38.4 ms` (4.1×), `41.51 MB → 16.01 MB` (2.6×), `469k → 171k` allocs, retained heap `4.98 MB → 3.47 MB`.
- **`pkg/tooling/storecapture` (`CheckGalleryPNG` 1280×720)**: `144,335 → 345` allocs/op (418×), `4.68 MB → 3.58 MB`.
- **`pkg/statedump` (`BenchmarkEncode1000Entities`)**: `25.20 ms → 0.87 ms` (29.0×), `55.74 MB → 328 KB` (170.0×), `113,563 → 1` alloc/op.
- **`pkg/render3d`**: `BenchmarkUploadTextureWithMipmaps` `798 µs → 69.3 µs` (11.5×, `270 KB → 184 KB`, `25 → 17` allocs); `BenchmarkPixelBufferFromImage` `191 µs → 51.8 µs` (3.7×); `BenchmarkUploadMesh` `1.48 MB → 744 KB` (2.0×, `1.36×` faster).
- **`pkg/world3d` (`BenchmarkTerrainLOD4096ColdBuild`)**: `15.73 ms → 4.14 ms` (3.8×), `16,000 → 104` allocs/op (153.8×), `2.09 MB → 1.87 MB`.
- **`pkg/save`**: `BenchmarkSave5MB` `104.0 ms → 53.6 ms` (1.9×, `54.99 MB → 24.06 MB`, 2.3× less memory); `BenchmarkSaveAsync5MBEngineGoroutine` `25.3 ms → 9.1 ms` (2.8×, `22.58 MB → 15.49 MB`).
- **`pkg/pathfind3d/navbake3d`**: `BenchmarkBakeReferenceLevel` `2.51 ms → 1.42 ms` (1.8×, `3.05 MB → 111 KB`, 27.5× less memory); `BenchmarkBakeTileIndexed/alone` `758 KB → 52.0 KB` (14.6× less memory).
- **`pkg/gltf/internal/draco` (`BenchmarkDecode`)**: `3.47 MB → 2.43 MB` (1.4× less memory), `1.06×` faster.

## Alternatives considered

- **Replacing `go.yaml.in/yaml/v3` globally with a custom YAML parser/emitter**: Rejected because `yaml.v3` handles full YAML 1.2 corner cases across many config formats. Keeping `yaml.v3` as the fallback for non-trivial scalars and complex structures in `statedump` and as the parser in `l10n` preserves 100% format compatibility while capturing the full allocation reduction on the common path.
- **Sharing a single unbounded vertex slab across all `TerrainLOD` chunks**: Rejected because `EvictHiddenMeshes` releases unseen chunks; pinning all chunks to one slab would prevent GC from reclaiming evicted chunks. Fixed 1,024-vertex arena blocks capture >150× allocation reduction while keeping eviction granularity bounded.
- **Precomputing `scenemodel` shaders via `go generate` into static Go string constants**: Rejected because the 72 shader variants are ~1.5 MB of duplicated WGSL text that would bloat binary and WASM sizes for features a game never enables. Lazy `sync.Once` assembly avoids both binary bloat and startup cost.

## Consequences

- **Benefits**: CLI and 3D game startup initialization in `nsgo-dev/game` packages drops by ~88×–162× in time and ~105×–116× in memory; major runtime allocation spikes in `statedump`, `navbake3d`, `world3d`, `render3d`, `save`, `l10n`, and `draco` drop by 1.4×–170× without changing public APIs or on-disk formats.
- **Costs and invariants to maintain**:
  - `pkg/ktx2` and `pkg/render3d` lazy lookup tables must always be accessed after their `ensure*` `sync.Once` guards; new entry points reading those tables must call the guard first.
  - `pkg/render3d`'s pooled upload buffers and zero-copy `*image.NRGBA` view rely on NSGo's `gpu.Device.CreateBuffer` and `WriteTexture` copying input slices synchronously before returning.
  - `pkg/world3d.TerrainLOD` returns cached `TerrainMesh` slices whose regular-grid `Indices` are shared across same-sized chunks and must be treated as read-only by callers (consistent with `TerrainLOD.Update`'s existing aliasing contract).
  - First-use callers of `pkg/editor`'s default locale catalog, `internal/gamecli`'s template list, `pkg/scenemodel`'s internal shader variants, and `pkg/ktx2`'s transcoders pay their one-time initialization cost lazily on first use rather than during package `init()`.
