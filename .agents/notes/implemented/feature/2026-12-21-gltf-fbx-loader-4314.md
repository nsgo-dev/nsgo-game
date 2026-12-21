# Agent Note: Pure-Go binary and ASCII FBX loader in pkg/gltf

Status: implemented

## Problem

`pkg/gltf` (`LoadModelFS`) loaded `.gltf`/`.glb`, `.obj` (+`.mtl`), `.stl`, and `.ply`, but had no `.fbx` loader (#4314). Teams importing Mixamo, Maya, 3ds Max, or marketplace character packs had to manually convert every FBX asset through Blender before `render3d`, `scenemodel`, or `anim3d` could consume it.

## Decision

`pkg/gltf` now implements a zero-cgo, zero-new-dependency binary and ASCII FBX loader (`fbx_parse.go`, `fbx_math.go`, `fbx_convert.go`) exposed via `LoadFBX`, `LoadFBXBytes`, `LoadFBXFS`, and case-insensitive `.fbx` dispatch in `LoadModelFS`:

- **Binary and ASCII parser (`fbx_parse.go`)**: parses binary FBX v7100–v7400 (32-bit offsets, 13-byte sentinel) and v7500–v7700 (64-bit offsets, 25-byte sentinel) across all primitive (`Y`, `C`, `I`, `F`, `D`, `L`, `S`, `R`) and array (`f`, `d`, `l`, `i`, `b`, `c`) property types, including zlib-compressed arrays (`encoding == 1`) decoded through `io.LimitReader(zr, expectedBytes+1)` with strict checksum and exact byte-length checks, plus brace-delimited ASCII FBX (`;`-comments, quoted strings, signed/unsigned ints & floats, multiline `*N { a: ... }` arrays, `Properties70`, and `Connections`). Strict pre-allocation budgets (`maxFBXFileBytes`, `maxFBXDecodedBytes = DefaultMaxDecodedBytes/2`, nesting depth `64`, node/property/array/vertex/triangle/keyframe caps, backward/out-of-bounds offset checks) prevent zip-bomb and parser DoS attacks.
- **Coordinate system, units, and transform algebra (`fbx_math.go`)**: reads `GlobalSettings` (`UpAxis`, `FrontAxis`, `CoordAxis`, signs, and `UnitScaleFactor`, defaulting to `1.0` cm → `0.01` m) into an orthogonal signed-permutation basis `B` and scale `meterScale = UnitScaleFactor * 0.01`. Node transforms conjugate by similarity `M' = G * M * G^-1`, which preserves pure TRS structure (`t' = meterScale * B * t`, `R' = B * R * B^T` with `det = +1` even for left-handed FBX exports, `s' = |B| * s`) while flipping triangle winding whenever `det(G * M_geom) < 0`. `PreRotation` (XYZ), `Lcl Rotation` (all 6 FBX extrinsic `RotationOrder`s mapped to exact column-vector products), `PostRotation^-1` (XYZ), rotation/scaling pivots and offsets, and non-inherited `GeometricTranslation`/`GeometricRotation`/`GeometricScaling` are composed in float64 precision; because every pivot/offset is a pure translation and `R_total` sits left of `S`, `extractFBXLocalTRS` extracts exact glTF TRS directly without `Mat4.Decompose` (preserving rotation on zero scale and axis signs on negative scale), while morph normal deltas use the unit-scale normal matrix of `B * M_geom` (omitting `meterScale`).
- **Geometry, materials, skinning, morph targets, and animations (`fbx_convert.go`)**:
  - Triangulates quads and concave n-gons via projected 2D ear-clipping bounded by a 512-vertex / `n*64` work budget (with deterministic fan fallback), decodes `LayerElementNormal`, multi-set `LayerElementUV` (V-flipped to glTF top-left origin), `LayerElementColor` (defaulting unmapped `-1` corners to opaque white), `LayerElementSmoothing` (area-weighted smooth vs flat normals when normals are omitted), and `LayerElementMaterial` (splitting multi-material primitives, honoring `-1` unmapped faces as default material, and normalizing FBX's `IndexToDirect` material convention where `Materials[]` has no separate index indirection array).
  - Maps Phong/Lambert/PBR material factors and connected `Texture`/`Video` objects (binary `'R'` or multi-chunk ASCII base64 `Content` bytes, or `fsys`-relative external paths strictly checked against path traversal and validated with `image.DecodeConfig` dimension/format caps, supporting `EXT_texture_webp`, `KHR_texture_transform`, and packed roughness+metallic / baseColor+opacity PNGs with `TransparencyFactor` inversion and matching-UV-transform enforcement).
  - Validates `OO` connection graphs against self-loops and Model, Deformer, and Animation cycles (while allowing valid skinned meshes parented under their own skeleton root).
  - Converts `Skin`/`Cluster` deformers into glTF `Skin` (`IBM' = G * (TransformLink^-1 * Transform) * G^-1`, deduplicating joint nodes and merging per-vertex duplicate influences) with top-4 normalized `JOINTS_0` / `WEIGHTS_0`, `BlendShape`/`BlendShapeChannel`/`Shape` deformers into `Primitive.Targets` + `Mesh.Weights` + `extras.targetNames` (fanning out animated morph tracks across every `Model` sharing a `Geometry`), and `AnimationStack`/`AnimationLayer`/`AnimationCurveNode`/`AnimationCurve` (`KeyTime / 46186158000`) into glTF TRS and `DeformPercent` (`0..100` → `0..1`) `weights` channels with quaternion hemisphere continuity and pre-allocation budget charging.
  - Emits a 4-byte-aligned in-memory GLB binary and validates it through `gltf.Load`, avoiding base64 inflation while enforcing every glTF 2.0 invariant.

Related notes: [Import OBJ and STL scene models through glTF](2026-12-05-obj-stl-model-import.md), [PLY loader, OBJ/STL/PLY exporters, and OBJ/MTL import upgrades in pkg/gltf](2026-12-21-gltf-ply-obj-stl-exporters.md).

## Alternatives considered

- **Using a C/C++ FBX library (Assimp / ufbx via cgo)**: violates `AGENTS.md`'s pure-Go / no-cgo boundary and breaks single-codebase WebAssembly (`GOOS=js GOARCH=wasm`) and mobile cross-compilation.
- **Wrapping the converted scene in a single root axis/scale node instead of conjugating transforms by `G`**: leaves mesh `Bounds`, node `Translation`, and inverse bind matrices in raw FBX centimeters and Z-up space, surprising downstream physics, navmesh, and animation retargeting code that expects glTF Y-up meters.
- **Encoding converted FBX scenes into base64 glTF JSON (like OBJ/STL/PLY)**: base64 inflates binary vertex, animation, and embedded texture buffers by 33% and doubles memory during `Load`. Packing an in-memory GLB binary passes through the exact same `gltf.Load` validator with zero base64 overhead.

## Consequences

- **Benefits**: `pkg/gltf` (and every downstream caller of `LoadModelFS`) loads binary and ASCII FBX meshes, materials, skins, BlendShapes, and animations directly in pure Go across all targets including `js/wasm`, backed by conformance tests and `FuzzLoadFBX`.
- **Costs and known limits**: Legacy binary FBX versions prior to v7100 are refused; cubic Bezier FBX curve tangents are sampled linearly at authored keyframes (Mixamo and baked DCC exports write dense keyframes); and embedded `Video.Content` supports PNG, JPEG, and WebP (TGA/DDS/TIFF textures require conversion before import).
