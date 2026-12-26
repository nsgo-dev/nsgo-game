---
title: 3D Models from Blender
description: Export static, skinned and animated models from Blender as glTF.
group: 3D & Real-Time
order: 94
---

Prepare static, skinned, and animated 3D models in Blender 4.x or convert FBX assets into glTF 2.0 (`.glb`/`.gltf`) matching NSGo's 3D conventions. Scene files and `gltf.LoadModelFS` can also load OBJ+MTL, STL, PLY, FBX, 3MF, Collada (`.dae`), PCD point clouds, and OpenUSD / USDZ (`.usdz`/`.usda`/`.usdc`/`.usd`) directly, `pkg/gltf` provides pure-Go `ExportOBJ`, `ExportSTL`, and `ExportPLY` exporters, `pkg/scenemodel` exports 64-byte-aligned `.usdz` archives via `ExportUSDZ` / `EncodeUSDZ`, and `pkg/render3d` loads PCD point clouds (`render3d.LoadPCD`) and NRRD 3D scalar volumes (`render3d.LoadNRRD`); `.glb` remains the recommended shipping format.

> NSGo's 3D rendering layer is Stage 2 of the [overview](index.md) ([nsgo#1059](https://github.com/nsgo-dev/nsgo/issues/1059)). The conventions and glTF 2.0 asset contract on this page let you author, convert, and validate 3D assets ahead of time so they load cleanly without re-exporting.

## NSGo 3D conventions

NSGo adopts the standard glTF 2.0 coordinate system and physical units across every 3D package:

| Property | Convention | Notes |
| --- | --- | --- |
| Handedness | Right-handed | Matches glTF 2.0 and OpenGL/Metal/Vulkan view math |
| Axes | `+X` right, `+Y` up, `-Z` forward | Characters and vehicles face `-Z` in local space |
| Units | Meters (`1.0` = 1 m) | Human character ≈ `1.7`–`1.8` units tall; physics and lighting assume meters |
| Front-face winding | Counter-clockwise (CCW) | Outward normals satisfy `(v1 - v0) × (v2 - v0) · n > 0` |
| Texture UVs | Origin `(0, 0)` at top-left | Standard glTF 2.0 UV layout; Blender's glTF exporter flips V automatically |
| PBR workflow | Metallic-Roughness | `Principled BSDF` base color, metallic, roughness, normal, occlusion, emissive |
| Runtime format | Binary glTF 2.0 (`.glb`) | Single self-contained file with aligned binary buffers; use `.gltf` for JSON inspection |
| Skinning limit | 4 bone influences per vertex | One `JOINTS_0` / `WEIGHTS_0` `VEC4` attribute per vertex, normalized to sum to `1.0`. `gltf.Load` also decodes `JOINTS_1` / `WEIGHTS_1` and later sets (`Primitive.Joints` / `Primitive.Weights`, with the same joint range and finiteness checks); a vertex with more influences keeps its four largest across all sets, renormalized, and `scenemodel` and `game check` report the weight dropped |

### Project layout for 3D assets

Keep runtime `.glb` files inside `resources/` so `nsgo build` bundles them on all six targets and your game loads them via `"asset:..."`. Keep heavy authoring files (`.blend`, `.fbx`, `.obj`, `.psd`) outside `resources/` (for example in `art/`) so they never inflate release packages. A `.gltf` export with its `.bin` buffer and texture files can stay in `art/` too: a model target of [`game assets`](cli.md#assets) packs it into one `.glb` under `resources/`, scaled and with or without its animations as the model's import settings sidecar says:

```text
mygame/
├─ art/                    # authoring sources, not shipped in builds
│  ├─ crate.blend
│  └─ robot_arm.blend
├─ resources/              # packaged with every target ("asset:...")
│  └─ models/
│     ├─ crate.glb
│     └─ robot_arm.glb
└─ nsgo.yaml
```

See [Building and Shipping](shipping.md) for using `mobile.exclude_resources` when desktop and mobile builds ship different LODs or texture sizes.

## Blender 4.x export checklist

Blender uses a right-handed **Z-up** viewport (`+X` right, `+Y` into screen, `+Z` up). When you export with **+Y Up** enabled, Blender's glTF 2.0 exporter rotates the scene `-90°` around X so Blender's `+Z` becomes `+Y` and Blender's `-Y` (Front View, Numpad `1`) becomes **`-Z` forward** in glTF.

### Before exporting (every asset)

1. **Set metric units**: in *Scene Properties → Units*, set *Unit System* to `Metric` and *Unit Scale* to `1.0`. Verify the object's dimensions in meters in the *N* sidebar (`Item → Dimensions`).
2. **Face `-Y` in Blender**: orient characters, weapons, and vehicles so their front faces `-Y` (looking toward you in Front Orthographic View, Numpad `1`). After `+Y Up` export, they face `-Z` forward.
3. **Place the pivot cleanly**: put static props and characters with their base or feet resting at `(0, 0, 0)` so spawning at `y = 0` places them flush on the floor.
4. **Apply transforms**: select the mesh (and armature for rigged assets) and press `Ctrl+A → Rotation & Scale` (plus `Location` for origin-anchored props). Never export with negative scale (`-1`), which flips triangle winding inside out.
5. **Check face orientation**: enable *Viewport Overlays → Face Orientation*. Every visible outside surface must be blue. If any faces appear red, enter Edit Mode, select all (`A`), and run `Mesh → Normals → Recalculate Outside` (`Shift+N`).
6. **Use `Principled BSDF`**: wire textures into `Base Color`, `Metallic`, `Roughness`, `Normal` (via a `Normal Map` node), and `Emission`. Bake procedural Blender shader nodes (Noise, Voronoi, ColorRamp) to image textures before exporting; procedural Blender nodes do not exist in glTF.

### Static meshes (`.glb`)

Open `File → Export → glTF 2.0 (.glb/.gltf)` and verify these settings:

- **Format**: `glTF Binary (.glb)`.
- **Include**: enable `Selected Objects` (or `Active Collection`) when you want to limit the export. Cameras in the exported glTF can be used as scene cameras; lights and guide empties stay out unless needed.
- **Transform**: check **`+Y Up`**.
- **Data → Mesh**:
  - Check `Apply Modifiers` (bakes Subdivision, Mirror, Bevel, and Weighted Normal modifiers).
  - Check `UVs` and `Normals`.
  - Check `Tangents` if the material uses a normal map (avoids tangent-space mismatches across renderers).
  - Uncheck `Vertex Colors` unless your shader reads them.
- **Data → Material**: `Materials: Export`, images as `Automatic` (PNG/JPEG) or `WebP` where supported.
- **Data → Compression**: leave **Draco mesh compression unchecked** while iterating, so the file stays easy to inspect; turn it on for shipped assets when download size matters. `game/gltf` decodes Draco in pure Go (see [Compressed geometry](#compressed-geometry)).

### Skinned meshes and animations

Rigged characters and props need a few extra checks so GPU skinning and animation blending work cleanly:

1. **Single Armature root with unit scale**: apply `Scale = (1, 1, 1)` to both the Armature and the skinned Mesh before exporting. Keep the Armature modifier on the mesh (do **not** apply the Armature modifier).
2. **Enforce the 4-bone influence limit**:
   - Select the mesh, switch to *Weight Paint* mode, and run `Weights → Limit Total` with **Limit = `4`**.
   - Immediately run `Weights → Normalize All` (with *Lock Active* unchecked) so every vertex's weights sum strictly to `1.0`.
   - In the glTF exporter under *Data → Skinning*, check `Skinning` and leave **`Include All Bone Influences` unchecked** so only `JOINTS_0` and `WEIGHTS_0` (4 joints per vertex) are emitted. A file exported with more influences still loads, but each vertex keeps only its four largest, so it deforms differently from Blender.
3. **Export multiple clips via Actions / NLA**:
   - Give each clip a clean Action name (`Idle`, `Walk`, `Jump`, `Wave`).
   - Push each Action down to an NLA strip in the *Non-Linear Animation* editor so Blender preserves every clip in the file.
   - In the exporter under *Animation*, set *Animation Mode* to **`Actions`** (or `NLA Tracks`), check **`Always Sample Animations`** if the rig uses IK, Copy Rotation, or drivers, and set *Sampling Rate* to `30` or `60` fps (matching your fixed step).
   - Enable `Optimize Animation Size` to drop redundant flat channels while keeping keyframe curves accurate.
   - Animated material, light and camera properties, which Blender 4 and later writes as `KHR_animation_pointer` channels, load into `gltf.Animation.Pointers`, and `Animation.Apply` writes material factors, texture transforms, light color, intensity and cone angles, and camera field of view and clip planes into the `gltf.Document`; a built scene does not play them yet. A channel with a target path NSGo does not read is listed in `Animation.Skipped` instead of failing the file.
4. **Root motion vs in-place locomotion**:
   - Structure your rig with a ground-level `Root` bone at `(0, 0, 0)` parenting `Hips`/`Pelvis`.
   - For **in-place** clips (where Go code moves the entity transform), keep `Root` stationary at `(0, 0, 0)` and strip horizontal `X`/`Z` drift from `Hips`.
   - For **root-motion** clips (such as dodge rolls or lunge attacks), author horizontal translation and yaw rotation exclusively on the `Root` bone. Runtime playback can then sample per-step root deltas and hand them to your movement controller without double-applying displacement.
5. **Clip events (`extras.events`)**:
   - NSGo reads per-clip event markers from `animations[i].extras.events`, an array of `{ "time": <seconds>, "name": "<event>" }` objects:
     ```json
     "extras": {
       "events": [
         { "time": 0.0, "name": "wave_start" },
         { "time": 0.5, "name": "wave_apex" },
         { "time": 1.0, "name": "wave_end" }
       ]
     }
     ```
   - In Blender, add **Pose Markers** to an Action in the *Dope Sheet → Action Editor* (`M` to add a marker, `Ctrl+M` to rename it). The official **NSGo Bridge** add-on (`tools/blender/nsgo_bridge/`) and `tools/blender/export_glb.py` automatically convert Pose Markers into deterministic `action["events"]` arrays before exporting with **`Include → Custom Properties`** enabled (click **Sync Pose Markers → events** in the *NSGo Bridge* N-panel or run headless export).

### Compositor vignette

A Blender compositor vignette built from an Ellipse Mask, Blur and Mix maps to the scene `environment.screenEffects` `vignette` effect. It runs after tone mapping and sRGB encoding in `RenderImage`.

## Converting FBX and OBJ from other tools

Assets from Maya, 3ds Max, ZBrush, Mixamo, CAD/3D-printing tools, or robotics/scientific pipelines frequently arrive as `.fbx`, `.obj`, `.3mf`, `.dae`, `.pcd`, or `.nrrd`, often in **centimeters** (`100×` too large) or **Z-up** orientation. Convert meshes to `.glb` for shipping when practical. `gltf.LoadModelFS` can parse OBJ+MTL, STL, PLY (ASCII and binary little/big-endian meshes and point clouds), FBX (binary v7100–v7700 with zlib-compressed arrays and ASCII via `gltf.LoadFBX`, `LoadFBXBytes`, and `LoadFBXFS`), 3MF (`gltf.Load3MF`, `Load3MFBytes`, `Load3MFFS`), Collada `.dae` (`gltf.LoadCollada`, `LoadColladaBytes`, `LoadColladaFS`), and PCD (`gltf.LoadPCD`, `LoadPCDBytes`, `LoadPCDFS`) directly in pure Go.

For CAD, robotics, LiDAR, and scientific volumetric workflows:

- **3MF (`.3mf`)**: reads Open Packaging Conventions ZIP archives (`_rels/.rels` with `3D/3dmodel.model` fallback), scales `<model unit>` (`micron`, `millimeter`, `centimeter`, `inch`, `foot`, `meter`; default millimeter) to meters, composes multi-level `<components>` hierarchies and external `p:path` model parts with 3×4 row-vector affine transforms, converts `<basematerials>` (`displaycolor` sRGB → linear) and `<m:colorgroup>` vertex colors, and generates flat normals.
- **Collada (`.dae`)**: converts `<asset>` unit scaling and `<up_axis>` (`Y_UP`, `Z_UP`, `X_UP`) to right-handed Y-up meters, triangulates `<triangles>`, `<polylist>`, and `<polygons>` (plus `<lines>` as `ModeLines`), decodes multi-input `POSITION`, `NORMAL`, V-flipped `TEXCOORD_0`/`TEXCOORD_1`, and `COLOR_0`, maps Lambert/Phong/Blinn/Constant effects (including transparency and safe `fs.FS` texture resolution), and expands nested `<node>` and `<instance_node>` hierarchies with cycle detection.
- **PCD (`.pcd`)**: decodes PCL ASCII, binary (AoS), and `binary_compressed` (LZF-compressed SoA) point clouds (`x/y/z`, packed `rgb`/`rgba`, `normal_x/y/z`, `intensity`, `VIEWPOINT`, skipping non-finite points) into `ModePoints` glTF documents via `gltf.LoadPCD*` or directly into `render3d.PCDCloud` via `render3d.LoadPCD`, `LoadPCDBytes`, `LoadPCDFS`, and `PCDCloudFromGLTF`.
- **NRRD (`.nrrd`/`.nhdr`)**: `render3d.LoadNRRD`, `LoadNRRDBytes`, and `LoadNRRDFS` decode NRRD0001–NRRD0005 3D scalar volumes (`int8`, `uint8`, `int16`, `uint16`, `int32`, `uint32`, `float32`, `float64`; `raw`, `gzip`, and `ascii`; little/big endian; attached or detached data files; spacings/space origin/space directions and `key:=value` metadata) into `*render3d.NRRDVolume` with `ToR8`, `ToR16F`, `ToRGBA16F`, `ToR32F`, `ToDensityGrid`, and `render3d.UploadNRRDTexture3D` for `gpu.Dim3D` volume textures.

When loading an FBX directly, the importer reads `GlobalSettings` (`UpAxis`, `FrontAxis`, `CoordAxis`, signs, and `UnitScaleFactor`, defaulting to `1.0` cm → `0.01` m) and normalizes the scene into glTF right-handed Y-up meters (flipping triangle winding for left-handed exports), honoring `PreRotation`, `PostRotation`, `RotationOrder`, rotation/scaling pivots, and `GeometricTranslation`/`GeometricRotation`/`GeometricScaling`. It triangulates quads and concave n-gons, preserves explicit normals or generates area-weighted smooth/flat normals from `LayerElementSmoothing`, flips V across multi-set UVs (`TEXCOORD_0`/`TEXCOORD_1`), reads `COLOR_0` and multi-material polygon mappings, maps Phong/Lambert/PBR material parameters and embedded `Video` `Content` or external PNG/JPEG/WebP textures (with `EXT_texture_webp` and `KHR_texture_transform`), normalizes skeletal `Skin`/`Cluster` weights to top-4 joints, and converts `BlendShape` morph targets and `AnimationStack` TRS/`DeformPercent` tracks into glTF animations.

When loading an OBJ directly, the importer preserves file normals (`vn`) when present. If an OBJ omits normals, faces sharing a non-zero smoothing group (`s <group>` or `s on`) receive area-weighted smooth vertex normals, while `s off`, `s 0`, and faces across different smoothing groups split into hard edges with flat normals. MTL import supports `Kd`, `d`/`Tr`, `Ke`, `Pr`/`Pm` (with `Ns`/`Ks` roughness fallback when `Pr` is omitted), PNG/JPEG/WebP maps (`map_Kd`, `map_Ke`, `map_d` packed into base-color alpha, `map_Bump`/`bump`/`norm` with `-bm`, and `map_Pr`/`map_Pm`), and `-s`/`-o` texture UV transforms mapped to `KHR_texture_transform`. Callers that need the unmodified OBJ source topology (n-gons without triangulation, `v`/`vt`/`vn` order, file face order without `usemtl` regrouping, `o` boundaries with per-face `g` groups, and per-face smoothing groups) can use `gltf.LoadOBJTopology` or `gltf.LoadOBJTopologyFS`. To exchange `*gltf.Document` assets with external tools, use `gltf.ExportOBJ` (with `.mtl`), `gltf.ExportSTL` (binary or ASCII), or `gltf.ExportPLY` (ASCII or binary little/big-endian meshes and point clouds).

## Official Blender 4.x+ add-on and headless CLI

The repository ships an official Blender 4.0–4.3+ add-on under [`tools/blender/nsgo_bridge/`](../../../tools/blender/nsgo_bridge/) (compatible with both Blender 4.2+ Extensions via `blender_manifest.toml` and legacy add-on installation via `bl_info`) plus the shared headless exporter [`tools/blender/export_glb.py`](../../../tools/blender/export_glb.py).

### Installing the Blender add-on

Package a deterministic installable `.zip` with plain Python 3.11+ (no Blender install needed to package):

```sh
# Blender 4.2+ Extension archive (blender_manifest.toml at ZIP root)
python3 tools/blender/export_glb.py --package-addon dist/nsgo_bridge.zip

# Blender 4.0–4.1 legacy add-on archive (nsgo_bridge/ top-level folder)
python3 tools/blender/export_glb.py --package-addon dist/nsgo_bridge_legacy.zip --legacy-zip
```

Install `dist/nsgo_bridge.zip` in Blender 4.2+ via *Edit → Preferences → Get Extensions → Install from Disk* (or `dist/nsgo_bridge_legacy.zip` via *Add-ons → Install* on Blender 4.0–4.1) and open the **NSGo Bridge** tab in the 3D Viewport *N* sidebar:

- **NSGo Export & Pre-Flight**: checks and optionally auto-fixes Metric `1.0` units, `-Y` forward / `+Z` up conventions, negative or unapplied object scales, inverted face winding, 4-bone skinning weights (`Limit Total (4)` + `Normalize All`), and Pose Marker → `action["events"]` sync before exporting a deterministic `.glb` into `resources/`, emitting optional `.material.yaml` / `.import.yaml` sidecars, and running `game check`.
- **Colliders**: tags selected objects with `-colonly`, `-boxcolonly`, `-spherecolonly`, `-capsulecolonly`, or `-convcolonly` suffixes and structured `extras.collider` custom properties (shape, draw, trigger, tag, friction, restitution) without hand-typing JSON.
- **LOD Chain**: renames selected meshes to `<Base>_LOD0`, `<Base>_LOD1`, … and writes `MSFT_screencoverage` thresholds on the primary node.
- **Sockets**: creates a `Socket_<Name>` (or `<Name>-socket`) Empty parented to the active object or Pose Bone and writes `extras.socket` (`name`, `bone`, `tags`).

### Headless Blender CLI and `.material.yaml` sidecar export

Run [`tools/blender/export_glb.py`](../../../tools/blender/export_glb.py) in local scripts or CI to export `.blend` scenes or batch-convert `.fbx`/`.obj` sources into `resources/`:

```sh
# Export a .blend scene with pre-flight, .material.yaml/.import.yaml sidecars, and `game check`
blender --background art/hero.blend --python tools/blender/export_glb.py -- \
  --output resources/models/hero.glb --material-yaml --import-yaml --strict --game-check .

# Convert an OBJ prop authored in meters
blender --background --python tools/blender/export_glb.py -- \
  --input art/barrel.obj --output resources/models/barrel.glb

# Convert a Maya / Mixamo FBX authored in centimeters (0.01x -> meters)
blender --background --python tools/blender/export_glb.py -- \
  --input art/character.fbx --scale 0.01 --output resources/models/character.glb
```

When `--material-yaml` is passed, each active `Principled BSDF` material emits a deterministic version-1 `.material.yaml` sidecar matching `hotreload.ParseMaterial` (`version: 1`, `blend`, `cull`, `frontFace`, `depthWrite`, sorted `scalars`, `vec3`/`vec4`, CSS `colors`, and slash-separated relative `textures` with zero unknown fields). When `--import-yaml` is passed, a matching `.glb.import.yaml` sidecar referencing those materials is written alongside the `.glb`.

In [NSGo Launcher](https://github.com/nsgo-dev/nsgo-launcher), enable the **`kiln-blender-sync`** (*Kiln ↔ Blender Bridge*) plugin to export all `.blend` files under `art/` into `resources/models/` via `blender --background <file.blend> --python tools/blender/export_glb.py -- --output <out.glb>` and run `game check` in one action.

### Handling common source-tool quirks

- **Maya / 3ds Max FBX (`cm` → `m`)**: Blender's FBX importer respects the FBX `UnitScaleFactor` header when present, but many marketplace exports leave `UnitScaleFactor = 1` while modeling `180` units tall. Always verify bounding-box height in meters after conversion and pass `0.01` when needed.
- **Z-up OBJ files** (CAD tools, older 3ds Max exports): pass `up_axis="Z"` to `bpy.ops.wm.obj_import(...)` so Blender rotates the mesh upright before exporting with `export_yup=True`.
- **Mixamo multi-clip FBX downloads**: download the character mesh once (`With Skin`), then download additional animations `Without Skin`, import their Armature actions into the same `.blend` file, push each Action to the NLA stack, and export a single `.glb` containing all clips.
- **Standalone inspection & optimization**: after exporting, you can inspect node trees, accessor bounds, and texture sizes with `gltf-transform inspect model.glb` or validate strict spec compliance with the Khronos `gltf_validator`.

## Compressed geometry

`game/gltf` decodes both common glTF geometry compression extensions in pure Go, with no C++ or Wasm decoder, so compressed files load through the same `gltf.Load` and `gltf.LoadFS` calls as plain ones:

| Extension | What it compresses | Typical producer |
| --- | --- | --- |
| `KHR_draco_mesh_compression` | Whole triangle primitives: connectivity plus quantized attributes | Blender's exporter (*Data → Compression*), `gltf-pipeline -d`, `gltf-transform draco` |
| `EXT_meshopt_compression`, `KHR_meshopt_compression` | Individual buffer views: vertex attributes, triangle and index lists, animation keyframes | `gltfpack -c`, `gltf-transform meshopt` |
| `KHR_mesh_quantization` | Integer positions, normals and texture coordinates, usually paired with meshopt | `gltfpack`, `gltf-transform quantize` |

The decoded data is what the readers return: `Primitive.Positions`, `Indices` and the other attributes, `ReadVec3` and friends, animation channels and skins all see uncompressed values. A buffer tagged as a meshopt fallback is never fetched, so a `.glb` that ships its uncompressed fallback as a separate optional `.bin` loads without that file.

Choosing between them:

- **Draco** gives the smallest files for dense static meshes, but decoding is slower and it may change the order and number of vertices, so tools that compare against the uncompressed file must match by value, not by index. Quantization is lossy: Blender's default 14-bit positions are enough for props; check close-ups of large meshes.
- **meshopt** decodes much faster, keeps vertex order, also compresses animation data, and suits skinned characters and scenes with many small meshes. Its filters (octahedral, quaternion, exponential, color) are lossy; plain attribute, triangle and index streams are lossless.

Both decoders charge their output and working memory to the same per-load budget (`gltf.DefaultMaxDecodedBytes`, 128 MiB by default) as uncompressed data before allocating it, so a small stream that declares huge counts or many wide attributes fails fast, and malformed streams return an error instead of panicking. Callers loading larger trusted assets can raise the limit with `gltf.LoadWithOptions` or `gltf.LoadFSWithOptions` via `gltf.LoadOptions{MaxDecodedBytes: ...}`. An `EXT_meshopt_compression` file may use only what that extension defines: version 0 of the attribute codec and no `COLOR` filter. Unsupported required extensions are refused at load time.

To write meshopt, pass a `.glb` to `gltf.CompressGLB`, or set `Meshopt` in `scenemodel.ExportOptions`. It picks a codec and filter per accessor as `gltfpack -c` does: positions keep their floats on a shared exponent grid, normals and tangents become octahedral normalized integers (adding `KHR_mesh_quantization`), rotation keyframes use the quaternion filter, triangle lists the triangle codec, and everything else the lossless attribute codec. `MeshoptOptions` sets each filter's bit count and picks `EXT_meshopt_compression`, which more viewers read, or `KHR_meshopt_compression` with the denser version 1 attribute codec. The output is byte-identical on every architecture, and the uncompressed data moves to a fallback buffer without bytes, so the file needs a meshopt-aware reader. `Lossless` keeps every accessor byte for byte instead: floats get only the attribute codec, nothing adds `KHR_mesh_quantization`, and a filter or the triangle codec stays only on a view it gives back unchanged. With `KHR_meshopt_compression`, normalized-integer vertex colors use the color filter. Tools that compress buffer views themselves can call the same encoders from `game/pkg/gltf/meshopt`.

`gltf.DecompressGLB` reverses this for any meshopt `.glb` whose compressed streams are in its BIN chunk, such as gltfpack output, so tools that read or patch the GLB JSON and bufferViews directly see plain data: it decodes every compressed bufferView into the BIN chunk, drops the compressed streams, the fallback buffer and the extension, and keeps every other JSON value as it was.

## Texture transforms and material variants

`game/gltf` supports both `KHR_texture_transform` and `KHR_materials_variants` (whether listed in `extensionsUsed` or `extensionsRequired`):

- **`KHR_texture_transform`**: parsed on every PBR and material-extension texture slot (`BaseColorTexture`, `MetallicRoughnessTexture`, `NormalTexture`, `OcclusionTexture`, `EmissiveTexture`, `Clearcoat.Texture`, `Clearcoat.RoughnessTexture`, `Clearcoat.NormalTexture`, `Transmission.Texture`, the `Sheen`, `DiffuseTransmission` and `Volume` textures) into `TextureRef.Transform` (`*TextureTransform`).
  - Defaults match the Khronos specification (`offset: [0, 0]`, `rotation: 0`, `scale: [1, 1]`), and transforms apply in exact `T * R * S` order in glTF UV space (`+U` right, `+V` down, positive rotation counter-clockwise) via `TextureTransform.Apply`, `TextureTransform.ApplyUV`, `TextureTransform.Matrix`, or `TextureRef.ApplyUV`.
  - When `KHR_texture_transform.texCoord` is present, `TextureRef.EffectiveTexCoord()` returns the overridden UV set instead of `TextureRef.TexCoord`.
  - `Primitive.TexCoords` holds every UV set from `TEXCOORD_0` up to the first missing one; `Document.PrimitiveTexCoords(prim, set)` returns a loaded set directly and decodes a set after a gap on demand; `Document.TransformTexCoords(prim, ref, out)` evaluates the final transformed UVs for a primitive and texture slot into a reusable slice.
  - Malformed transforms (non-object payloads, `offset` or `scale` arrays with length other than 2, non-finite numbers, or negative/non-integer `texCoord`) are rejected at load time with `*loaderr.Error` locations.
- **`KHR_materials_variants`**: top-level variant names load into `Document.Variants` (`[]MaterialVariant`), and per-primitive mappings load into `Primitive.VariantMappings` (`map[int]int`).
  - Look up variants by name with `Document.VariantIndex(name)` and resolve materials without mutating `Primitive.Material` via `Document.MaterialForPrimitive(prim, variantIndex)`, `Document.MaterialForVariant(prim, name)`, `Document.MeshMaterials(meshIndex, variantIndex)`, and `Document.ResolveVariantMaterials(variantIndex)`. Any unmapped primitive or out-of-range/negative variant falls back to `Primitive.Material`.
  - Spec constraints are enforced at load time: non-empty `variants` and `mappings` arrays, required variant `name`, valid material and variant indices, and at most one mapping per variant on any primitive.

## GPU instancing

A node with `EXT_mesh_gpu_instancing` loads its TRANSLATION, ROTATION and SCALE into `Node.Instances`, with `_`-prefixed attributes as custom attributes, and becomes one `scenemodel.Drawable` whose `Instances` the `Renderer` draws in one call per primitive, tinting each copy by a `_COLOR` attribute. All copies share the drawable's morph weights. Picking and bounds cover every copy at those weights, and `ExportGLB` writes the extension back. Instanced parts cast no shadows and skip vertex colors, normal maps, lightmaps, coarser LODs and custom shaders, and an instanced node cannot be skinned.

## Material extensions

`game/gltf` accepts fifteen material extensions in `extensionsUsed` and `extensionsRequired`:

- **`KHR_materials_unlit`**: sets `Material.Unlit`.
- **`KHR_materials_emissive_strength`**: `Material.EmissiveStrength()` returns the multiplier for `EmissiveFactor`, 1 when the extension or its `emissiveStrength` is omitted, and an error when the payload is not an object or the value is not a finite number >= 0.
- **`KHR_materials_ior`**: `Material.IOR()` returns the dielectric index of refraction (default `1.5`, accepting `0` or finite numbers `>= 1`).
- **`KHR_materials_clearcoat`**: populates `Material.Clearcoat` (`*Clearcoat`) with `Factor`, `RoughnessFactor`, `Texture`, `RoughnessTexture`, and `NormalTexture` (including `Scale`, `TexCoord`, and `KHR_texture_transform`), rejecting out-of-range factors or invalid texture references at load time.
- **`KHR_materials_transmission`**: populates `Material.Transmission` (`*Transmission`) with `Factor` and `Texture` (including `TexCoord` and `KHR_texture_transform`), rejecting out-of-range factors or invalid texture references at load time.
- **`KHR_materials_sheen`**: populates `Material.Sheen` (`*Sheen`) with `ColorFactor`, `RoughnessFactor`, `ColorTexture` and `RoughnessTexture`.
- **`KHR_materials_diffuse_transmission`**: populates `Material.DiffuseTransmission` (`*DiffuseTransmission`) with `Factor`, `ColorFactor` (white by default), `Texture` and `ColorTexture`.
- **`KHR_materials_volume`**: populates `Material.Volume` (`*Volume`) with `ThicknessFactor`, `ThicknessTexture`, `AttenuationDistance` (`+Inf` by default) and `AttenuationColor`. The built scene keeps the factors in `scenemodel.Material.Volume` and the map in `ThicknessTexture`. GLB export preserves these independently of diffuse transmission.
- **`KHR_materials_specular`**: populates `Material.Specular` (`*Specular`) with `Factor` (1 by default), `ColorFactor` (white by default, channels may exceed 1), `Texture` and `ColorTexture`.
- **`KHR_materials_anisotropy`**: populates `Material.Anisotropy` (`*Anisotropy`) with `Strength`, `Rotation` (radians) and `Texture`. The built scene draws `Strength` and `Rotation` as `scenemodel.Material.Anisotropy` and gives anisotropic parts tangents; the renderer does not sample the texture.
- **`KHR_materials_iridescence`**: populates `Material.Iridescence` (`*Iridescence`) with `Factor`, `IOR` (1.3 by default), `ThicknessMinimum` and `ThicknessMaximum` (100 and 400 nm by default), `Texture` and `ThicknessTexture`.
- **`KHR_materials_dispersion`**: populates `Material.Dispersion` (`*Dispersion`) with `Dispersion`.
- **`KHR_materials_displacement`** (a draft without a ratified specification): populates `Material.Displacement` (`*Displacement`) with `Factor` (default 1), `Offset` and `Texture`, whose red channel moves the surface along its normal by `red × Factor + Offset`. Only `lightbake.RenderCamera` displaces geometry; without a texture the extension has no effect, and `ExportGLB` does not write it.
- **`KHR_materials_pbrSpecularGlossiness`** (archived, common in pre-2021 exports): a material without `pbrMetallicRoughness` is converted to metallic-roughness at load time with the Babylon.js approximation: `diffuseTexture` becomes `BaseColorTexture`, roughness is `1 - glossiness`, and metallic and base colour are solved from the diffuse and specular colours. A `specularGlossinessTexture` contributes its average specular and glossiness to those factors rather than a texture. `Material.ConvertedFrom` names the extension so tools can report the conversion.
- **`VRMC_materials_mtoon`** (VRM 1.0, `specVersion: "1.0"`): populates `Material.MToon` (`*MToon`) with `TransparentWithZWrite`, `RenderQueueOffsetNumber` (`[-9, 9]`), `ShadeColorFactor`, `ShadeMultiplyTexture`, `ShadingShiftFactor`, `ShadingShiftTexture` (`TextureRef` + `Scale`), `ShadingToonyFactor` (default `0.9`), `GIEqualizationFactor` (default `0.9`), `MatcapFactor` (default `[1, 1, 1]`), `MatcapTexture`, `ParametricRimColorFactor`, `ParametricRimFresnelPowerFactor` (default `5.0`), `ParametricRimLiftFactor`, `RimMultiplyTexture`, `RimLightingMixFactor` (default `1.0`), `OutlineWidthMode` (`"none"`, `"worldCoordinates"`, `"screenCoordinates"`), `OutlineWidthFactor`, `OutlineWidthMultiplyTexture`, `OutlineColorFactor`, `OutlineLightingMixFactor` (default `1.0`), `UVAnimationMaskTexture`, `UVAnimationScrollXSpeedFactor`, `UVAnimationScrollYSpeedFactor`, and `UVAnimationRotationSpeedFactor`. When `scenemodel.Build` builds a glTF or `.vrm` model without an object `material` override, each MToon material becomes `MaterialToon` (taking precedence over `KHR_materials_unlit` when both are present) with full GPU evaluation of these maps and parameters.

`scenemodel.Renderer` draws specular and iridescence on lit parts ([scenemodel](scenemodel.md)) but not dispersion yet; the built scene keeps them in `scenemodel.Material` and GLB export writes all four back with their textures.

## Baked lightmaps

Bake lighting in Blender (or another baker) into a second UV map, export it as `TEXCOORD_1`, and point the material at the baked texture with `MOZ_lightmap` (what the Hubs Blender add-on writes), `EXT_lightmap`, or an `extras.lightmap` object. Both extensions are accepted in `extensionsUsed` and `extensionsRequired`.

- `Document.MaterialLightmap(materialIndex)` returns a `*LightmapRef` (nil when the material has no lightmap) with the texture, `Intensity`, the `Encoding` hint (`linear`, `srgb`, `rgbm`, `rgbd`), `RGBMMaxRange`, and the atlas `UVScale` / `UVOffset`.
- `UVScale` / `UVOffset` are the authoritative atlas transform. They come from, in increasing precedence, the lightmap's `KHR_texture_transform` scale and offset, a `scaleOffset` `[sx, sy, ox, oy]` field, and separate `uvScale` / `uvOffset` fields. A rotated lightmap transform is refused. The transform is not left in `LightmapRef.Texture.Transform` (which keeps only a `texCoord` override), so `TransformTexCoords` on it never applies the atlas transform twice.
- `Document.LightmapTexCoords(prim, ref)` returns the lightmap UV set, falling back to `TEXCOORD_0` when `TEXCOORD_1` is missing, and fails when the primitive has neither.

[render3d](render3d.md#baked-lightmaps-lightmapmesh-lightmaprenderer) shows how to draw the result.

## Morph targets

`game/gltf` decodes glTF 2.0 morph targets (`POSITION`, `NORMAL`, and `TANGENT` displacement deltas, including sparse accessors), default `mesh.weights` and `node.weights`, and animated `weights` channels (`STEP`, `LINEAR`, and `CUBICSPLINE`). In Blender, author morph targets as **Shape Keys** on the mesh, keyframe their *Value* sliders in an Action, and enable *Data → Shape Keys* (plus *Shape Key Normals* and *Shape Key Tangents* when needed) in the glTF 2.0 exporter.

At runtime, evaluate morph targets without per-frame heap allocations by reusing weight and `MorphResult` buffers:

```go
weights := gltf.ResolveWeights(doc, nodeIdx) // node.Weights > mesh.Weights > zeros
var morphed gltf.MorphResult

// Each frame:
if sampled, ok := gltf.SampleMorphWeights(doc.Animations[0], nodeIdx, animTime, weights); ok {
	weights = sampled
}
gltf.ApplyMorphWeights(prim, weights, &morphed)
// morphed.Positions, morphed.Normals (renormalized), morphed.Tangents (XYZ renormalized, W preserved), morphed.Bounds
```

- `ResolveWeights` and `ResolveWeightsInto` apply glTF 2.0 weight precedence (`node.Weights` overrides `mesh.Weights`; missing weights default to zeros matching the primitive's morph target count).
- `Mesh.TargetNames` returns the target names from the mesh's `extras.targetNames`, which the Blender exporter writes from the Shape Key names, or nil when the mesh has none. A scene object's [`morphWeights`](scenemodel.md) are looked up by these names.
- `SampleMorphWeights` unpacks `N` target weights per keyframe (`3 * N` floats per keyframe in `[inTangent, value, outTangent]` order for `CUBICSPLINE`), clamping outside the channel's keyframe time range.
- `EvaluateMorphTangents` blends tangent `XYZ` displacements, renormalizes `XYZ`, and preserves `W` handedness unchanged, complementing `EvaluateMorphPositions` and `EvaluateMorphNormals`.
- To draw an animated morph mesh in an NSGo `gpu.View`, upload the base primitive and targets into `render3d.GPUMorphMesh` (see [`render3d`](render3d.md#morph-target-meshes-morphmesh-gpumorphmesh)). The test suite verifies full animation playback and pixel readback against the Khronos `AnimatedMorphCube` sample model.

## Collision nodes (`-colonly` and `extras.collider`)

Author level colliders directly alongside visual geometry in Blender using collider node name suffixes or Custom Properties (`extras.collider`), and keep collider-only nodes out of visual draws:

| Name suffix | Collider shape | Drawn visually? |
| --- | --- | --- |
| `-col` / `-colonly` | Triangle mesh (`ColliderTriMesh`) | Yes / No |
| `-boxcol` / `-boxcolonly` | Oriented box (`ColliderBox`) | Yes / No |
| `-spherecol` / `-spherecolonly` | Sphere (`ColliderSphere`) | Yes / No |
| `-capsulecol` / `-capsulecolonly` | Capsule (`ColliderCapsule`) | Yes / No |
| `-convcol` / `-convcolonly` | Convex hull (`ColliderConvex`) | Yes / No |

Suffix matching is case-insensitive and strips Blender's trailing duplicate numbers (such as `Wall-colonly.001`). Nodes can also declare `extras.collider` (as a shape string, `true`/`false`, or an object with `shape`/`type`, `draw`/`only`/`visible`, `trigger`, `tag`, `center`, `halfExtents`/`size`, `radius`, `height`, `friction`, `restitution`, `surface`, `layer`, and `mask`) — including on meshless Empty nodes.

- **Filter visual draws**: `scenemodel.Build` skips them for you; elsewhere call `doc.DrawableNodes()` (or `doc.SceneDrawableNodes(sceneIdx)` / `node.IsDrawable()`) so `-colonly` and `draw: false` nodes are excluded from rendering.
- **Use them in a scene**: a scene object with this model, a `body3d` and no `collider3d` takes its shape from the nodes, so several `-convcolonly` hulls of a convex decomposition move as one compound body ([details](physics3d.md#authoring-in-scene-files)).
- **Per-bone hitboxes**: collider nodes parented under a skin joint, such as a `<bone>-capsulecolonly` capsule per limb, stay out of that body. `scenemodel.BuildPhysics` makes one kinematic trigger body per such joint that follows the joint's animated world transform on every `Step` (or `SyncHitboxes`), listed in `Physics.Hitboxes` and tagged with the node path `<objectID>/<bone>`, so ray casts report the limb where it is drawn rather than in the bind pose. Being triggers, hitboxes never push the character's own body.
- **Inspect or build physics colliders**: call `doc.ColliderNodes()` / `gltf.ParseNodeCollider(node)` for raw metadata, or pass `doc` directly to [`physics3dgltf.AddColliders`](physics3d.md#gltf-gridmap-and-heightmap-colliders).

## Attachment sockets (`Socket_*`, `-socket`, and `extras.socket`)

Author weapon mounts, muzzle points, VFX emitters, and camera anchors directly in Blender as Empty nodes using either naming conventions (`Socket_<Name>` prefix or `<Name>-socket` suffix, case-insensitive and tolerant of `.001` numbering) or an explicit `extras.socket` custom property (`true`, `"<Name>"`, or `{"name": "...", "bone": "...", "tags": ["weapon", "right_hand"], "offset": [x,y,z], "rotation": [x,y,z,w], "scale": [x,y,z]}`).

- **glTF inspection (`pkg/gltf`)**: call `doc.SocketNodes()` (deterministically ordered by node index) and `doc.IsSocketNode(nodeIndex)` to retrieve `gltf.NodeSocket` metadata (normalized `Name`, `ParentNode`, `BoneName`, `BoneIndex`, `SkinIndex`, sorted `Tags`, `LocalMatrix`, and bind-pose `WorldMatrix`).
- **Excluded from visual draws**: like `-colonly` colliders, `node.IsDrawable()` returns `false` for socket nodes, and `scenemodel.Build` excludes both socket nodes and any debug helper meshes parented under them from `Built.Drawables`.
- **Live animated transforms (`pkg/scenemodel`)**: `scenemodel.Build` populates `Built.Sockets`. Query sockets via `built.Socket(name)` (normalized name or `"<objectID>/<name>"`), `built.SocketsByTag(tag)`, and `built.SocketWorldTransform(name, modelWorld)` to obtain the live animated world matrix (`modelWorld * animatedParentWorld * socketLocal`) for root, rigid node-parented, and skinned bone-parented sockets after posing with `anim3d.Player` or `Skin.ApplyPose`.

## Round-trip sample models

The [placeholder pack](placeholder.md) holds three minimal, deterministic glTF 2.0 sample models under [`pkg/placeholder/pack/models/`](../../../pkg/placeholder/pack/models/), generated and round-trip verified in Go by [`pkg/placeholder/internal/samplegltf/`](../../../pkg/placeholder/internal/samplegltf/samplegltf.go). Like the rest of the pack they are dedicated to the public domain under CC0 1.0, and `placeholder.Model` loads them.

### 1. Static binary crate (`crate.glb`)

File: [`models/crate.glb`](../../../pkg/placeholder/pack/models/crate.glb) (1,920 bytes, GLB 2.0)

- **Geometry**: `1 m × 1 m × 1 m` cube with pivot at bottom center (`X ∈ [-0.5, 0.5]`, `Y ∈ [0, 1]`, `Z ∈ [-0.5, 0.5]`), right-handed `+Y` up, `-Z` forward.
- **Mesh data**: 24 vertices (4 per face for crisp hard normals), 12 triangles (36 `UNSIGNED_SHORT` indices), strict CCW outward winding, `POSITION` (with exact `min`/`max`), unit `NORMAL`, and per-face `TEXCOORD_0`.
- **Material**: `CrateMaterial` using `pbrMetallicRoughness` (`baseColorFactor: [0.72, 0.52, 0.32, 1]`, `metallicFactor: 0.05`, `roughnessFactor: 0.78`, `doubleSided: false`).
- **Container layout**: 12-byte GLB header (`glTF` magic `0x46546C67`, version `2`, 4-byte-aligned total length), space-padded `JSON` chunk (`0x4E4F534A`), and zero-padded `BIN` chunk (`0x004E4942`).

### 2. Skinned & animated 2-bone arm (`robot_arm.gltf`)

File: [`models/robot_arm.gltf`](../../../pkg/placeholder/pack/models/robot_arm.gltf) (embedded base64 buffer, human-readable JSON)

- **Hierarchy**:
  ```text
  ArmRoot (node 0)
  ├─ ArmMesh (node 1: mesh 0, skin 0)
  └─ UpperArm (node 2: skeleton root at 0, 0, 0)
     └─ Forearm (node 3: translation 0, 0.5, 0)
  ```
- **Geometry & skinning**: `0.25 m × 1.0 m × 0.25 m` segmented arm (`X ∈ [-0.125, 0.125]`, `Y ∈ [0, 1]`, `Z ∈ [-0.125, 0.125]`), 32 vertices, 20 triangles (60 indices). The shared elbow ring at `y = 0.5` blends smoothly across both joints (`JOINTS_0 = [0, 1, 0, 0]`, `WEIGHTS_0 = [0.5, 0.5, 0, 0]`), while base and tip rings bind `1.0` to `UpperArm` and `Forearm` respectively.
- **Skin (`ArmSkin`)**: `joints: [2, 3]`, `skeleton: 2`, and `inverseBindMatrices` containing identity `I` for `UpperArm` and translation `T(0, -0.5, 0)` for `Forearm`, satisfying `worldBind × IBM = I`.
- **Animation (`Wave`)**: 1.0-second clip (`times = [0, 0.5, 1]`) with two `LINEAR` quaternion rotation channels (`UpperArm` +15° Z, `Forearm` +60° Z) and three `extras.events` markers (`wave_start` at `0.0 s`, `wave_apex` at `0.5 s`, `wave_end` at `1.0 s`).

### 3. Flat-shaded gem (`gem.glb`)

File: [`models/gem.glb`](../../../pkg/placeholder/pack/models/gem.glb) (1,924 bytes, GLB 2.0)

- **Geometry**: a hexagonal bipyramid `0.8 m` across and `1 m` tall with its pivot at its bottom point (`Y ∈ [0, 1]`), its girdle at `y = 0.6`, right-handed `+Y` up.
- **Mesh data**: 36 vertices and 12 triangles, three vertices per face so each face has its own unit `NORMAL`, with CCW outward winding.
- **Material**: `GemMaterial` using `pbrMetallicRoughness` (`baseColorFactor: [0.13, 0.77, 0.45, 1]`, `metallicFactor: 0`, `roughnessFactor: 0.2`).
- **Reproducibility**: the generator uses only exactly rounded arithmetic, so it writes the same bytes on every architecture.

### Running the round-trip verifier

The Go test suite in [`pkg/placeholder/internal/samplegltf/samplegltf_test.go`](../../../pkg/placeholder/internal/samplegltf/samplegltf_test.go) unpacks the committed models and verifies:

- GLB magic, version `2`, 4-byte alignment, JSON/BIN chunk bounds, and zero-byte BIN padding
- Embedded data URI base64 decoding and exact buffer byte lengths
- Accessor alignment, `POSITION` `min`/`max` bounds, unit normals, and CCW outward triangle winding on every triangle
- 4-bone `JOINTS_0`/`WEIGHTS_0` bounds and per-vertex weight sums equal to `1.0`
- Exact `worldBind × inverseBindMatrix == Identity` for every joint in `skins`
- Strictly increasing animation timestamps, unit rotation quaternions, and in-range `extras.events`
- Byte-for-byte reproducibility against the deterministic Go generator

Run the tests from the repository root:

```sh
go tool nsgo test ./pkg/placeholder/internal/samplegltf
```

If you edit the generator, regenerate the committed models and re-verify in one command:

```sh
go tool nsgo test ./pkg/placeholder/internal/samplegltf -update
```

## Troubleshooting

| Symptom | Likely cause | Fix |
| --- | --- | --- |
| Model is 100× too large or tiny | Source authored in centimeters or unapplied Object Scale | Set Blender units to Metric (`1.0`), apply `Ctrl+A → Scale`, or convert FBX with `0.01` scale |
| Model lies on its back or faces away from the camera | `+Y Up` disabled on export, or model built facing `+Y` instead of `-Y` | Rotate model so front faces `-Y` in Blender, apply `Ctrl+A → Rotation`, and enable **`+Y Up`** |
| Inside-out or missing faces | Inverted normals or negative scale (`-1`) flipped triangle winding | Apply `Ctrl+A → Scale`, check *Face Orientation* overlay, and run `Shift+N` (*Recalculate Outside*) |
| Skinned mesh explodes or stretches weirdly | Unapplied Armature/Mesh scale, >4 bone weights, or unnormalized weights | Apply scale to mesh and armature, run `Limit Total (4)` + `Normalize All`, uncheck `Include All Bone Influences` |
| Only one animation exports (or none) | Actions are not pushed to NLA tracks, or IK constraints are unbaked | Push every Action to an NLA strip, set *Animation Mode* to `Actions`, and check `Always Sample Animations` |
| Material looks flat white, black, or loses textures | Blender-only procedural nodes or unpacked external image paths | Bake procedural nodes into PBR maps wired to `Principled BSDF` and export as `.glb` |
| Character snaps back to origin when a walk cycle loops | Root motion baked into a clip meant to loop in place | Zero horizontal translation on `Root`/`Hips` for in-place loops, or consume root deltas in gameplay code |
| `extras.events` missing from exported glTF | Custom properties omitted or stored on the Object instead of the Action | Write `action["events"]` on each Blender Action and enable `Include → Custom Properties` on export |
| `gltf.Load` refuses the file | The exporter wrote data the spec forbids: an index past the vertex count, attributes or morph targets with different counts, NaN/Inf vertex data, a `JOINTS_n` value past the skin's joint list, unordered sparse indices, a second GLB JSON chunk, or an `asset.minVersion` above 2.0 | Fix the source mesh (or re-export) and check it with the Khronos `gltf_validator`; the error names the mesh, primitive and element |
| A node's `Translation`/`Rotation`/`Scale` do not match its `LocalMatrix` | The node's authored `matrix` has shear, which TRS cannot express; `Node.MatrixNotTRS` is set | Use `LocalMatrix`, or apply the transform in Blender so the node exports as plain TRS |

### Basis Universal, WebP textures, and XMP metadata

The glTF loader accepts `KHR_texture_basisu` and `EXT_texture_webp` in both `extensionsUsed` and `extensionsRequired`, while refusing malformed source indices with `*loaderr.Error`. `Texture.ImageIndex()` selects `BasisSource` (`KHR_texture_basisu`) ahead of `WebPSource` (`EXT_texture_webp`) ahead of the core PNG/JPEG `Source`. `Document.DecodeImage` decodes PNG, JPEG, and WebP images (returning an error naming `KHR_texture_basisu` on KTX2 images), and `Document.ImageKTX2` returns KTX2 bytes. Both `scenemodel` (for scene models, `.webp` textures, and `.ktx2` material files) and `render3d.UploadGLTFMaterials` / `UploadGLTFUnlitMaterial` upload `KHR_texture_basisu` textures directly through `render3d.LoadKTX2` (sRGB for base color and emissive slots, linear for normal, metallic-roughness, and occlusion slots). To convert a model's PNG/JPEG textures to UASTC KTX2 while packing a GLB with `game assets`, set `textureFormat: uastc` on the `assets.models` target or in the model's `.import.yaml` sidecar; external images also honor their own image sidecar (`filter`, `mipmaps`, `srgb`).

For `KHR_xmp_json_ld` metadata, `gltf.Load` validates root `packets` into `Document.XMPPackets` (`[]XMPPacket`) and checks per-entity packet indices on `asset`, `scenes`, `nodes`, `meshes`, `materials`, `images`, and `animations`; resolve them with `Document.AssetXMP`, `SceneXMP`, `NodeXMP`, `MeshXMP`, `MaterialXMP`, `ImageXMP`, and `AnimationXMP`.

Model sidecars can declare named clip slices, loop preferences, material remaps and skipped helper nodes through `model.clips`, `model.materials` and `model.skipNodes` ([File Formats](formats.md#import-settings-sidecar)). `scenemodel` draws each mapped glTF material with its material file. The clips and skipped nodes are recorded and checked only for now: `game assets` does not slice the animations or skip the nodes yet, so set loop flags in Go meanwhile.

To share clips between differently named skeletons, write a bone map for each rig with `anim3d.GuessBoneMap`, review it and keep it beside the model as `<model>.bonemap.yaml`. Export clip packs from Blender in the rig's rest pose with only the armature selected; the target model needs no animations. A cutscene plays a pack's clip on a model with `gltfClip`, `gltfSource` and both bone maps ([Cutscenes](cutscene.md)), and Go code uses `anim3d.Retarget` or `anim3d.Library` ([3D animation](anim3d.md)).

### Spring bones (`VRMC_springBone`)

`game/gltf` parses the VRM 1.0 `VRMC_springBone` extension (`specVersion: "1.0"`, including `VRMC_springBone_extended_collider` plane and inside sphere/capsule colliders) via `doc.SpringBone()`, and accepts both extensions in `extensionsUsed` and `extensionsRequired`. `anim3d.SpringBonesFromGLTF(doc)` builds a deterministic fixed-step `anim3d.SpringBones` simulator directly from the loaded document with no intermediate conversion step.

- **Exporting from Blender**: author hair, tail, ear, or accessory bone chains and sphere/capsule/plane colliders with the VRM Add-on for Blender targeting **VRM 1.0** (`VRMC_springBone` `specVersion: "1.0"`). Every spring chain should end with a tip node so the last moving bone has a defined rest length.
- **Unsupported versions**: unknown `VRMC_springBone` `specVersion` values and legacy VRM 0.x (`VRM` `secondaryAnimation`) files are refused with a clear error naming the extension version; re-export as VRM 1.0 or list chains in an `*.animgraph.yaml` `springBones` modifier instead.

### VRM 1.0 avatars (`VRMC_vrm`)

`game/gltf` loads `.vrm` binary containers through `gltf.LoadFS` and `gltf.LoadModelFS`, accepts `VRMC_vrm` (`specVersion: "1.0"`) in `extensionsUsed` and `extensionsRequired`, and validates the extension into `Document.VRM` (`*VRM1`):

- **Metadata (`Meta`)**: license URL, authors, usage permissions, commercial/modification/redistribution settings, and validated `ThumbnailImage` index.
- **Humanoid (`Humanoid.HumanBones`)**: validated VRM 1.0 bone-to-node mapping (55 standard bones); convert directly to a retargeting bone map with `anim3d.BoneMapFromVRM(doc)`.
- **Expressions (`Expressions.Preset` and `Custom`)**: all 18 VRM 1.0 presets plus custom expressions with `IsBinary`, `OverrideBlink`/`OverrideLookAt`/`OverrideMouth`, morph-target binds (validated against mesh target counts), material color binds, and texture transform binds.
- **Look-at & first-person (`LookAt`, `FirstPerson`)**: eye-offset and inner/outer/up/down range curves for `bone` or `expression` gaze modes, plus per-node `firstPerson.meshAnnotations` (`auto`, `both`, `thirdPersonOnly`, `firstPersonOnly`). Drive them at runtime via [`anim3d`](anim3d.md#vrm-10-humanoid-mapping-expressions-and-look-at) or [`scenemodel.VRMController`](scenemodel.md#vrm-10-avatar-controller-vrmcontroller).
