---
title: scenemodel
description: Load a whole 3D scene from YAML and draw it on the GPU, headless or to glTF.
group: 3D & Real-Time
order: 98
---

`game/scenemodel` gives the objects of a [scene file](editor.md) their 3D look, so a 3D level is a text file a person or an AI can edit and review, as a 2D one is, instead of being assembled in Go. An object names a built-in primitive in `mesh`, a glTF, OBJ, or STL model in `model`, or a modular 3D grid map in `gridMap`, and `scenemodel.Build` turns the scene into a `scene3d` node tree whose nodes carry their geometry, materials and bounds, ready for `render3d.Queue` or the package's own `Renderer`.

```go
import "github.com/nsgo-dev/game/pkg/scenemodel"
```

## Fields

```yaml
version: 2
name: Courtyard
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
        material: materials/stone.material.yaml
      - id: crate
        x: -1
        "y": 0.5
        rotY: 0.4
        model: models/crate.glb
      - id: lid
        x: 1.5
        "y": 0.1
        model: models/crate.glb
        modelNode: Lid
      - id: ball
        x: 0.9
        "y": 0.5
        mesh: sphere
        material: materials/teal.material.yaml
```

| Field | Meaning |
| --- | --- |
| `mesh` | A built-in primitive: `box` (1 on each side), `sphere` (1 across), `plane` (1 by 1 in the XZ plane, facing +Y), `cylinder` (1 across and 1 tall) or `capsule` (1 across and 2 tall), centered on the object's origin with the round axis along Y, sized so that the object's scale reads as meters. Any other value is refused. |
| `subdivide` | Version 4, with `mesh` or on a CSG root, not with `model`. `{levels: 1..3}` smooths the geometry with Loop subdivision (`render3d.Mesh.Subdivide`) before it is drawn, so `mesh: box` with `subdivide: {levels: 2}` draws a rounded blob. Primitives are cached per name and levels, and a CSG root subdivides its whole combined result, so material boundaries stay joined and each part keeps its material; the CSG cache key includes the levels. A generated CSG collider keeps the unsubdivided mesh. A CSG child cannot set it. An override replaces the levels, and `levels: 0` in an override removes the inherited block. A result above `render3d.MaxSubdivideTriangles` fails the build with a `*sceneformat.FieldError` at `subdivide`. |
| `model` | Version 2. The model the object draws, named by its slash-separated path from the project root: a `.gltf` file (whose separate buffers and images are read from beside it), a `.glb` file, or an OBJ (`.obj`) or STL (`.stl`) file, which is converted to glTF on load ([OBJ and STL models](#obj-and-stl-models)). Without `modelNode` or `modelMesh` the object draws every node of the model's default scene (or of its first scene, or every parentless node when it has none), each as a child node of the object with its glTF transform. It cannot be combined with `mesh`. |
| `modelNode` | Version 2, with `model`. The first node of the model with this name, drawn on the object's node with its descendants as child nodes; the object's transform replaces the node's own. |
| `modelMesh` | Version 2, with `model`, not with `modelNode`. The first mesh of the model with this name, drawn at the object's origin. |
| `morphWeights` | Version 4, with `model`. Morph target weights for the meshes the object draws, keyed by target name (from the glTF mesh's `extras.targetNames`, falling back to primitive extras and target accessor names) or by index (`"0"`, `"1"`, ...), for example `{ thin: 0.0, angle: 1.0 }`. Each weight replaces that target's weight on every drawn mesh that has it, a name winning over an index for the same target, and targets it does not name keep the weights from the glTF file. Weights must be finite, and `Build` reports a key that no drawn mesh has as an error at `morphWeights.<key>`. In an override it replaces the whole map, and `{}` clears it. |
| `modelLights` | Version 4, with `model`. When true, the model's `KHR_lights_punctual` lights become 3D lights on the nodes built for their glTF nodes, so they follow the object: with `modelNode` only that node's subtree's lights, with `modelMesh` none. Off by default, so a lit model does not change an existing scene. |
| `modelLightIntensity` | Version 4, with `model`. A finite, non-negative multiplier of the model lights' intensities, 1 when unset. glTF light intensities are photometric (candela for point and spot lights, lux for directional ones) while a scene light's `intensity` is a unitless scale, and exporters differ (Blender offers Standard, Unitless and Raw lighting modes), so this adapts a model's lights to the scene. |
| `gridMap` | Version 2. A modular 3D [`*.gridmap.yaml` file](world3d.md#modular-3d-gridmap), named by its slash-separated path from the project root. `Build` loads the grid map and its glTF `meshLibrary`, calls `world3d.GridMap.BuildInstances`, creates child nodes for each tile instance sharing `MeshID` and `MaterialID`, and sets the object node's `LocalBounds` from `GridMap.Bounds()`. Cannot be combined with `mesh` or `model`. |
| `array` | Version 4, with `mesh` or `model`, not with `gridMap`, `terrain` or `csg`. Repeats the object's mesh or model: `{ count: N, offset: [x, y, z], rotate: [rx, ry, rz], pivot: [x, y, z] }`. `count` (1 to 4096) is the number of copies, the original included; `offset` is the translation of each step in object-local units, `rotate` the rotation of each step in radians composed as `rotX`, `rotY` and `rotZ` are, and `pivot` the object-local point that rotation turns about, each defaulting to zeros. Copy `i` (from 0) gets the local transform `T(pivot) · R(i·rotate) · T(-pivot) · T(i·offset)`, so the steps do not compound and copy 0 is the object itself. With a count above 1, `Build` draws each copy on a child node `<id>_array_<i>` of the object's node; the copies share `MeshID` and `MaterialID`, so they batch, keep the object's ID, `castShadow`, `layers`, `visibilityRange`, `skipOcclusion` and `extraCullMargin`, and move with the object. The object's `children` are not repeated. A count of 1 builds the same nodes as no `array`. |
| `material` | A [material file](resources.md). On a primitive it is the surface, white, non-metallic and fully rough without one; on a model or grid map it replaces every material of the model or tile library (while the model's glTF `COLOR_0` vertex colors still multiply the overriding material's base color and alpha), unless the object sets `materialOverlay: true`, which keeps each of the model's own materials, textures included, and lays only the file's `shading`, `toon`, `outline` and `rim` over them, one material per glTF material, so a textured model can be cel shaded and outlined without being repainted. Its base color, emissive, backlight and `outline.color` colors are sRGB and are converted to linear light, its opacity multiplies the base color's alpha, and its `metallic`, `roughness`, `clearcoat`, `clearcoatRoughness`, `transmission` (Blender Principled BSDF *Transmission Weight*), `ior` (Principled BSDF *IOR*, `0` meaning `1.5`), `doubleSided`, `filter`, `repeat`, `outline`, `rim` (`amount`, `tint`), `backlight` (`color`, `strength`), `anisotropy` (`strength`, `rotation`) and texture maps (`texture`, `normalMap`, `ormMap`, `emissiveMap` — PNG, JPEG, or `.ktx2`) are used as written (`normalMap` at its `scale` in lit shading, see below). On glTF models without a `material` override, `KHR_materials_clearcoat` scalar factors (`clearcoatFactor` and `clearcoatRoughnessFactor`) are also carried onto `scenemodel.Material`; clearcoat is shaded on lit parts (directional, clustered local and ambient/probe light) and ignored on lightmapped and transmissive parts (clearcoat maps are not sampled yet). A `procedural` spec is generated into the base color texture with `proctex.Generate`, sampled with the same `filter` and `repeat`, and cached under the spec in `Assets`, so materials with the same spec share one texture. `ormMap` gives both the metallic-roughness and the occlusion texture; `metallicMap` and `roughnessMap` (PNG or JPEG of the same size, read from their red channels) are composed at build time into one metallic-roughness texture, with 1 where one of them is missing. The texture's values multiply `metallic` and `roughness`, so a `metallicMap` or `ormMap` changes the surface only when `metallic` is set, usually to `1`; an unset `roughness` is already `1`. `alpha` controls 3D transparency: omitting `alpha.mode` stays opaque unless `baseColor` alpha times `opacity` is below 1 (which blends); `opaque` stays opaque even when `opacity < 1`; `cutout` discards pixels below `alpha.cutoff` (default `0.5`) on the opaque, depth-writing pipeline; `hash` discards pixels against a deterministic screen-space hash threshold on the opaque, depth-writing pipeline; and `blend` alpha-blends over the backdrop even at `opacity: 1` so texture alpha blends (`alpha.cutoff` is ignored outside `cutout`). `uv.scale` and `uv.offset` tile and shift every texture it samples (`uv * scale + offset`, an unset scale being `[1, 1]`), applied per draw on top of the mesh's own UVs, so a 10 m plane or CSG floor with `scale: [10, 10]` repeats a texture ten times each way; setting `uv.triplanar: true` replaces mesh-UV sampling with object-space box projection along the YZ, XZ and XY planes blended by normalized `pow(abs(n), 4)` weights (with object-space Whiteout blending for `normalMap`), using `uv.scale` as repeats per object-space meter and `uv.offset` after scaling (not applied to lightmapped parts). `cull: front` culls the front faces instead of the back ones and lights the back faces the viewer then sees, for a part seen from inside such as a dome or a room; `cull: none` draws both sides as `doubleSided` does, and an explicit `cull: back` culls back faces. `depth.write` turns depth writes `on` or `off`, `auto` (the default) writing them for opaque, cutout and hash surfaces and not for blended ones, and `depth.test: false` draws the part over everything already drawn, without testing depth; the renderer draws such parts after the others of their opaque or blended pass, so an X-ray marker stays visible through walls. Setting `unlit: true` or `shading: unlit` sets `Material.Unlit` so the surface draws at its textured base color plus emissive without lighting, shadows, IBL or probes while still receiving scene fog, exposure and tone mapping (and still casting shadows according to `castShadow`); `shading: toon` sets `Material.Shading` to `MaterialToon` and draws cel shading in `ShadingLit`: each directional, point, spot and clustered light's N·L is quantized into `toon.bands` steps (2 to 8; 0 means 3, and any other value fails `Build` with a `*sceneformat.FieldError` at the object's `material`) whose first edge lies at `toon.threshold` (unset spaces the edges evenly from N·L = 1/bands; 0 puts it on the terminator), `toon.smoothness` (0 to 0.5 of a band) blends across each edge, and the light's filtered shadow caps the band, thresholded at half visibility and softened by the same smoothness, so a cast shadow drops a surface straight to its darkest band and shadow-map noise never cuts stripes into a lit one; the darkest band and cast shadows keep the `toon.shadowColor` share of each light (default black, none), ambient light and light-probe irradiance are added unbanded (darkened by `environment.ssao` when active) without specular reflections, `toon.rim` (0 to 1) adds a Fresnel rim on the silhouette, and emissive, fog, exposure and tone mapping apply as on PBR surfaces. A toon surface draws without its normal map, and a transmissive toon surface, a part with a baked lightmap and terrain foliage keep PBR shading; `unlit` and a custom `shader` win over `shading: toon`, and `outline` combines with it. `vertexColors: true` sets `Material.VertexColors`, which draws a CSG part's vertex colors: a `csg.mesh` operand's glTF `COLOR_0` is kept through the booleans (interpolated where faces are split, opaque white on faces from other operands and from `shell`) and multiplied into the base color and alpha as a model's `COLOR_0` is; without it a CSG part draws as before, and a glTF model's `COLOR_0` and primitive shapes (which have no vertex colors) draw the same either way. `blend` draws in 3D for three of its modes: `lighter` adds the surface's color, scaled by its alpha, to what is beneath; `multiply` multiplies what is beneath by the surface's color; and `screen` lightens what is beneath as `1 - (1 - src)(1 - dst)`; `multiply` and `screen` use the surface's color at full strength, so its alpha does not fade them. These set `Material.Blend` and draw the part as `alpha.mode: blend` whatever `alpha.mode` says, in the transparent pass, back to front with the other blended parts, without writing depth unless `depth.write: on`. The blending happens on the display-encoded colors the scene pipelines write, as alpha blending does. Every other 2D blend mode draws as alpha blending; transmissive parts and parts with a baked lightmap ignore `blend`. Each blend mode compiles its pipeline variants lazily on the first part drawn with it, so scenes without one compile none; a custom `shader` material uses the same blend state. When the material file names a `.wgsl` or `.kage` `shader` and optional `params`, `Build` loads and compile-checks it via `ShaderResolver` and `Renderer` draws it through `render3d.CustomMaterial` (see [Custom shader materials](#custom-shader-materials)). |
| `occluder` | Version 2. Marks the object as a 3D occluder for `render3d.OcclusionBuffer`: `{ mode: model }` uses the object's `mesh` or `model` geometry (at its coarsest LOD when available), and `{ mode: box, center: [x, y, z], size: [w, h, d] }` uses an explicit box in the object's local space (defaulting to centered `[1, 1, 1]`). Optional `doubleSided: true` rasterizes both faces. |
| `castShadow` | Version 4. Per-object shadow casting mode: `on` (default when omitted), `off` (visible in main pass, skipped in shadows), `doubleSided` (no face culling in shadow passes), or `only` (casts shadows without drawing in the main pass). Parts whose material blends cast no shadow, and `cutout` and `hash` parts cast one with the holes their main pass discards. |
| `layers` | Version 4. 32-bit render layer bitmask stamped on the object's `scene3d.Node.Layer` and its drawable nodes (0 defaults to layer 0 / `scene3d.LayerDefault`). Matched against `Renderer.SetLayerMask`, `light.lightMask`, and `light.shadowMask`. |
| `visibilityRange` | Version 4. Distance culling and optional screen-door fade (`begin`, `end`, `beginMargin`, `endMargin`, `fade`: `disabled` / `self` / `dependencies`). |
| `skipOcclusion` | Version 4. When `true`, exempts the object from CPU software occlusion culling. |
| `extraCullMargin` | Version 4. Expands the world-space AABB by this distance for frustum and occlusion culling (for example, displaced or animated bounds). |
| `deform` | Version 4. An ordered list of twist, bend and taper deforms `Build` applies to the object's built mesh in object space, after CSG evaluation or glTF morph weights and before upload, modelled on Blender's Simple Deform. Each entry has `kind` (`twist`, `bend` or `taper`), `axis` (`x`, `y` by default, or `z`), `angle` in degrees (twist, bend: the total turn across the deformed range; a twist turns counter-clockwise about +axis, a bend curves +axis towards +X, or towards +Y for axis `x`, keeping its length), `factor` (taper: the cross-section at the high end is scaled by `1 + factor`, at least -1, so -1 tapers to a point), `limits: [lo, hi]` (the fraction of the bounds along the axis the deform covers, default `[0, 1]`: below it the mesh is unchanged, above it the mesh follows rigidly) and `slices` (the bands the mesh is cut into along the axis first so low-poly shapes bend smoothly: 0 means 16, 1 adds no cuts, at most 256). Each deform measures the bounds of the previous one's result. Allowed only on an object that draws `mesh`, a CSG root (`csg` on an object that is not an operand of a CSG combiner) or `model` with `modelMesh`; `gridMap`, `terrain`, `modelNode`, a whole model and CSG operands are refused. The deformed part gets its own mesh and `MeshID`, every LOD level and the `{ mode: model }` occluder are deformed too, and the node's `LocalBounds`, pick colliders and CSG collision come from the deformed mesh. With `array`, each copy is deformed in its own local space, so every copy bends the same way rather than the array bending as one shape. |
| `skin` | Version 4, with `mesh` or a root `csg` primitive/combiner (not a CSG child inside a combiner, not with `model`, `gridMap` or `terrain`). Binds the object's geometry to scene joint objects with automatic envelope weights: `joints` (1 to 128 unique scene object IDs in chain order, excluding the skinned object and its descendants), optional `radius` in meters (0 picks one from the rest bounds), and optional `subdivisions` (0 to 256 extra rings inserted along a skinned primitive's Y axis; 0 defaults to 16 on `capsule` and `cylinder`). |
| `fur` | Version 2, with `mesh` or `model`. Static fur or hair strands scattered deterministically over the object's mesh triangles and drawn as camera-facing ribbons in the opaque pass; see [Fur](#fur). |
| `limits` | Optional per-property `[min, max]` clamps on `x`, `y`, `posZ`, `rotation`, `rotX`, `rotY`, `rotZ`, `scaleX`, `scaleY`, and `scaleZ`, in parent local space (radians for rotations). `Build` and `BuildObject` clamp the authored transform when creating `scene3d.Node.Local`, and `cutscene.TimelinePlayer` enforces them after posing and before cameras. |

A row of nine boxes one meter apart, and a ring of twelve spheres turned 30° each about a point 4 meters behind the first:

```yaml
- id: posts
  mesh: box
  array: { count: 9, offset: [1, 0, 0] }
- id: ring
  mesh: sphere
  array: { count: 12, rotate: [0, 0.5235988, 0], pivot: [0, 0, -4] }
```

An override (`overrides`) can replace each of these fields on an object of an instanced or inherited scene. The merged object must still follow the rules above, so an override that turns a primitive into a model or grid map writes `mesh: ""` beside its `model` or `gridMap`, and one that keeps a `modelNode` or `modelMesh` while it changes `model` needs that part in the new model. An override may set `array` alone on an object whose `mesh` or `model` comes from the scene it changes: on the override only the count and finiteness are checked, and the rest once the scene is resolved. `scene.v2.json` describes them for editors and AI tools ([schemas](schemas.md)).

### OBJ and STL models

`Assets` loads every model with `gltf.LoadModelFS`, which converts an OBJ or STL file into an in-memory glTF document, so `modelNode`, `modelMesh`, materials, LODs, `game check`, navmesh baking and mesh colliders treat it like a glTF model:

- OBJ: `v`, `vt`, `vn` and `f`, with negative (relative) indices and polygons triangulated as fans. Each `o` or `g` becomes a node with a mesh of the same name, and each material the object uses becomes one primitive of that mesh, however often `usemtl` or `s` switch inside it. Faces without `vn` get flat face normals. Every face must use the same `v`/`vt`/`vn` layout.
- MTL (`mtllib`, resolved relative to the `.obj`): `Kd` becomes `baseColorFactor` (white when absent), `d` or `Tr` its alpha with `alphaMode: BLEND` below 1, `Ke` `emissiveFactor`, and the PBR extension's `Pr` and `Pm` `roughnessFactor` and `metallicFactor` (1 and 0 when absent). Maps are PNG or JPEG images resolved relative to the `.mtl`: `map_Kd` becomes `baseColorTexture`; `map_Bump`, `bump` or `norm` becomes `normalTexture`, with its `-bm` option as the scale; and greyscale `map_Pr` and `map_Pm` of one size are packed into the green and blue channels of one `metallicRoughnessTexture`. `-bm` is the only map option read. Values are clamped to 0..1, and other statements are ignored.
- STL, ASCII or binary: one node and mesh named after the file, with flat normals derived from each facet's winding; the facet normals in the file are ignored.
- No unit or axis conversion: OBJ is read as Y-up and STL as written. A Z-up millimeter CAD part needs `rotX: -1.5708` and `scaleX`/`scaleY`/`scaleZ: 0.001` on its object.

A malformed file, an out-of-range index, a missing `.mtl` or texture, and a truncated binary STL are errors naming the file and the line or byte offset. `.glb` stays the recommended format to ship.

### Fur

`fur` scatters static fur, hair or grass-like strands over the object's `mesh` or `model` (after any `subdivide` or `deform`). `Build` generates local-space polylines once by triangle-area weighting over a `random.Stream` seeded by `seed` (bit-for-bit identical across amd64 and arm64) and stores `*scenemodel.Fur` in `Built.Furs` and under `scenemodel.FurAttachmentKey` on the node. `Renderer.Prepare` / `PrepareScene` transforms those polylines by the node's current world matrix — so object transforms and cutscene actor tracks move the fur rigidly — expands them into camera-facing ribbons drawn in the opaque pass with depth test/write, shades them with each strand's root surface normal and a linear `rootColor`-to-`tipColor` gradient, casts shadows when `castShadow` allows, and reports the drawn strand count in `render3d.RenderStats.Strands`.

```yaml
version: 2
name: FurBall
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: ball
        "y": 0.6
        mesh: sphere
        fur:
          count: 20000
          seed: 7
          length: 0.12
          lengthVariation: 0.3
          rootWidth: 0.004
          tipWidth: 0
          rootColor: "#3b2a1a"
          tipColor: "#c8a070"
          segments: 4
          droop: 0.3
```

| Field | Meaning |
| --- | --- |
| `count` | Required. How many strands to scatter, from 1 to 200000. |
| `seed` | The seed of the scatter, an unsigned 64-bit integer; 0 when omitted. |
| `length` | Required. A strand's length in meters, greater than 0. |
| `lengthVariation` | From 0 to 1: the largest fraction by which a strand is randomly shortened. |
| `rootWidth` | A strand's width at its root in meters, 0 or more. |
| `tipWidth` | A strand's width at its tip in meters, 0 or more; 0, a pointed tip, when omitted. |
| `rootColor`, `tipColor` | sRGB colors, `#rrggbb` or `#rrggbbaa`, at the root and at the tip; the color is interpolated linearly along the strand. |
| `segments` | How many segments make up a strand, from 1 to 16; 4 when omitted. |
| `droop` | From 0 to 1: bends each strand toward the object's local −Y as a parabola along its length. |
| `normalJitter` | From 0 to 1: tilts each strand randomly away from the surface normal. |

Validation refuses `fur` in a version 1 scene, on an object without `mesh` or `model`, with an unknown field, or with a value outside these ranges, and the returned `sceneformat.FieldError` carries the path to the field, such as `layers`, `0`, `objects`, `1`, `fur`, `count`. An override replaces an object's `fur` whole.

## LOD levels and occluders (#904)

`scenemodel.Build` populates `DrawItem.LODs` and extracts occluder geometry so a level authored in YAML gets both level-of-detail switching and software occlusion culling without Go glue code:

- **Naming convention**: sibling glTF nodes or meshes sharing a base name with `_LOD1`, `_LOD2`, … suffixes (parsed by `gltf.ParseLODNodeName`, case-insensitive and ignoring Blender `.001` suffixes) are paired with the base (`_LOD0` or unsuffixed) mesh automatically. Unconfigured thresholds default to `scenemodel.DefaultLODScreenRatio` (`0.25`, `0.10`, `0.04`, `0.015`, with the coarsest level at `0`).
- **Import sidecar (`*.import.yaml`)**: when the resolver implements `ImportSettingsResolver` (as `scenemodel.Assets` does), `Build` reads `<model>.import.yaml` (`importsettings.Model.LODs` and `LODHysteresis`). Each LOD entry sets `minScreenRatio` (projected bounding-sphere diameter / viewport height) and/or `maxDistance`, and may override thresholds for discovered `_LODn` siblings, point explicitly at a `node`, `mesh`, or separate `.gltf`/`.glb` `model` file, or generate a coarser mesh from LOD 0 at build time by setting `ratio` in `(0, 1)` (with optional object-space `maxError`, 0 for no limit) via `render3d.SimplifyMesh`. Generated `ratio` levels cannot be set on `lods[0]` or combined with `model`/`node`/`mesh`, must strictly decrease in `ratio` across generated levels, flow through `DrawItem.LODs` and `occluder: { mode: model }` (which uses the coarsest generated level), and are cached per `(model, mesh, primitive, uvFrom, weights, ratio, maxError)` inside `scenemodel.Assets` across `Build`, `BuildObject`, and `BuildPrefab` calls.
- **Occluders**: objects with `occluder` become `Built.Occluders`. Call `Built.AppendOccluders(dst)` or `Built.RasterizeOccluders(buf, viewProj)` to feed a `render3d.OcclusionBuffer` directly; `scenemodel.Renderer` automatically rasterizes `Built.Occluders` into an internal `render3d.OcclusionBuffer` in `Prepare` (unless `RendererOptions.DisableOcclusion` is set) and exposes the resulting `render3d.RenderPlan` (including `Stats.Occluded`) via `Renderer.Plan()`.

## Building

```go
assets := scenemodel.NewAssets(os.DirFS(projectRoot)) // or an embed.FS rooted at the project
doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: "scenes/level.scene.yaml"})
if err != nil {
	return err
}
world := scene3d.NewScene()
built, err := scenemodel.Build(doc, world.Root(), assets)
if err != nil {
	return err
}
```

`Build` builds the layers and objects as `sceneformat.BuildNodes3D` does and then gives each object its look, lights, cameras and scene environment. It loads models through a `ModelResolver`, as `sceneformat.Build` loads materials through a `MaterialResolver`; the resolver must also be a `GridMapResolver` when an object names a `gridMap` file, a `sceneformat.MaterialResolver` when an object names a material file, a `ShaderResolver` when that material file names a custom `.wgsl` or `.kage` `shader`, an `ImageResolver` when that file names a PNG or JPEG texture, a `KTX2Resolver` when that file names a `.ktx2` texture, an `ImportSettingsResolver` for model LOD sidecars, an `HDRResolver` when `environment.sky.kind` is `hdr`, a `LightProbeGridResolver` for baked light probe grids, and a `sceneformat.SceneResolver` when building prefabs or objects that instance another scene. `Assets` implements all of them over a project's files: models load with `gltf.LoadModelFS` (glTF, OBJ, and STL; glTF accepts `KHR_texture_basisu` KTX2 textures when required or optional), scenes and prefabs with `sceneformat.ParseWith`, grid maps with `world3d.ParseGridMapWith`, material files through a `resource.Library`, custom shader files as UTF-8 bytes via `Shader`, PNG/JPEG images via `image.Decode`, KTX2 textures (detected by magic bytes) kept encoded in `Texture.KTX2` for `render3d.LoadKTX2` with their `game.filter` honored, sidecars parse with `importsettings.Parse`, Radiance HDR and OpenEXR skies decode with `render3d.DecodeHDR`, and light probe grids load with `render3d.LoadLightProbeGridFS`, each once, while also caching decoded glTF and material `*Texture` values across repeated builds. A scene passed to `Build` that instances or inherits others must go through `sceneformat.Resolve` first. On any error, such as a model that does not load, an HDR sky that fails to decode, a corrupt KTX2 container, a `modelNode` it does not have, or a grid map referencing an unknown tile, `Build` returns it with the layer and object and leaves the parent untouched.

Build failures for an object's `model`, `modelNode`, `modelMesh`, `morphWeights`, or `material` are `*sceneformat.FieldError` values. Their `Path` ends at the field (or target key under `morphWeights`) that names the missing or invalid resource, so tools can locate the YAML field without parsing the message. A material inherited by a CSG child points to the ancestor that declares `material`. The original cause remains wrapped, so `errors.Is` still recognizes missing files.

An error from one object of a layer, including its envelope `skin`, is a `*scenemodel.ObjectError` whose `Layer` and `Object` name the layer and the object's ID, so a tool can find the failing object with `errors.As` instead of matching the message. It wraps the cause, so `errors.As` still finds the `*sceneformat.FieldError` and `errors.Is` the original error, and its message reads `scenemodel: layer "<layer>" object "<id>": <cause>`.

To build one object or prefab subtree at run time while reusing the same `Assets` caches:

- `BuildObject(o *sceneformat.ObjectDoc, parent *scene3d.Node, models ModelResolver) (*Built, error)` builds one object (and any `Children`, automatically resolving `ObjectDoc.Scene` when `models` implements `sceneformat.SceneResolver`) directly under `parent` with no wrapper layer node.
- `BuildPrefab(path string, parent *scene3d.Node, models ModelResolver) (*Built, error)` loads a prefab scene YAML file (such as `"prefabs/projectile.scene.yaml"`) via `sceneformat.SceneResolver` (which `Assets` implements), resolves any nested scene instances or inheritance, and builds its subtree under `parent`.

Both leave `parent` untouched on error and stamp canonical mesh, material and texture keys onto the built parts so `Renderer.Add` shares already-resident GPU resources.

The result, a `Built`, holds the layer and object nodes (`Layers`, `Objects`), each glTF model object's parsed document and glTF node-index-to-node slice (`Models`), any built `*world3d.GridMap` instances keyed by object ID (`GridMaps`), any built `Occluders`, the `Drawables`, any 3D `Lights`, any CPU 3D particle `Emitters3D`, any 3D `Cameras`, and the built `Environment` (sky cubemap or clear color, prefiltered IBL and spherical harmonics, fog, exposure and tone mapping): every node that draws is an object's node, a node made for a node of its model, or an instanced tile of its grid map. `Built.Models[id]` exposes `Doc` (`*gltf.Document`) and `Nodes` (`[]*scene3d.Node` indexed by glTF node index, with `nil` for nodes `Build` did not create such as consumed LOD siblings or nodes outside a `modelNode` selection, and for a `modelNode` node drawn on the object's own node, whose placement an animation must not overwrite) so `anim3d.Player` and `cutscene.TimelinePlayer` can animate model nodes directly. glTF model cameras are added to `Built.Cameras` with IDs `<object>/<node>` and `ModelNode` set to the glTF node name. A camera keeps its trimmed node name only when the name is not empty, does not start with `#`, has no `/`, and no other camera node of the model has it; every other camera uses `<object>/#<node-index>`, so a camera named `#5` does not share an ID with the camera on node 5. Perspective `yfov` is converted to vertical degrees and orthographic `ymag` to twice `orthoHeight`; the output viewport supplies the aspect ratio. Their values are checked as a scene file's cameras are (perspective `yfov` within (0, 180) degrees and `znear` positive, orthographic `ymag` positive, far past near), and a camera that fails fails the build with an error naming the model, node and camera. A perspective camera without `zfar` keeps the default far of 1000 unless its `znear` is at or past it, in which case its far is 1000 times `znear`. `Built.Emitters3D` follows object order and `Built.Emitter3D(id)` looks up an emitter by object ID. `Built.StepParticles(dt)` advances running emitters and lets stopped particles expire, while `StartEmitter` and `StopEmitter` control an object by ID. `Built.SeekParticles(t, step)` resets every emitter to its `autostart` state and replays fixed steps for deterministic poses. Each emitter follows its object's world transform before stepping and drawing, keeping any config `position` offset relative to the node and composing the node rotation with the file's `rotation`. When a `particles3d` object sets `material` (without geometry) or its particle file declares a `quad` draw pass with a `material`, `Emitter3D.Texture` carries that material's base color texture for textured or flipbook rendering. `Built.ActiveCamera(aspect)` builds the `scene3d.Camera` for the active visible 3D camera, preferring a current scene camera, then the first scene camera, then a model camera, `Built.SceneLights()` splits the visible lights into a `render3d.LightRig` (ambient, directional lights, and the shadow-casting point/spot light in slot 0) plus a `[]render3d.ClusterLight` slice for every other visible point, spot and rectangular area light, `Built.LightRig()` and `Built.LightRigNear(cameraPos)` pack visible lights into a single `render3d.LightRig` (keeping slot 0's shadow caster and picking the lights nearest the camera when a category exceeds its cap), and `Built.HasSceneLighting()` reports whether the scene defines its own lights or environment. Each drawable lists its `Parts`, one per glTF triangle primitive or one for a primitive shape, with the triangle `Mesh` in the node's space and its `Material`. Parts that draw the same geometry share a `MeshID` and parts with the same material a `MaterialID`, so a renderer uploads each once. Each drawing node's `LocalBounds` is set from its geometry, and its `*Drawable` is stored as the attachment `scenemodel.AttachmentKey`, so picking or an editor can find what a node draws.

Built nodes have no `Collider`, so `scene3d` picking (`Scene.Raycast`, `RaycastFirst`, `Pick`, `PickAll`, and the `game3d_raycast` agent tool) hits a drawing node's `LocalBounds` box: the empty corners of round or concave geometry count as hits, normals are axis-aligned, and `TriangleIndex` is -1. To pick the drawn triangles, set `BuildOptions.PickColliders` in `BuildWith`, or call `Built.AttachMeshColliders()` on a result of `Build`, `BuildObject` or `BuildPrefab`. Either gives every drawing node a `*scene3d.MeshCollider` with its parts' triangles in the node's space; drawables with one part share one triangle slice per `MeshID`, and a skinned drawable gets a slice of its own holding its triangles at the current pose. It is off by default because the triangles are copied out of the meshes, which costs memory in proportion to the scene's distinct geometry.

Primitives with morph targets start at their glTF default weights (a node's own `weights` replace its mesh's) overridden by `ObjectDoc.MorphWeights`, upload as per-instance `render3d.GPUMorphMesh` instances (while meshes without targets keep sharing cached static geometry), and can be posed at run time through `Drawable.SetMorphWeights`, `Drawable.MorphWeights`, `Drawable.MorphTargetNames`, and `Drawable.MorphTargetIndex`; the next `Renderer.Prepare` or `PrepareScene` uploads changed weights and updates culling bounds across both full and `nsgotest.NoGPUCompute` profiles (and applies them before skinning on skinned morphed parts). Geometry built in code gets targets through `Drawable.SetMorphTargets`, which takes each part's `Mesh` as the base shape, so generated meshes render, pose through `morph.<name>` cutscene tracks and export with their targets like imported ones. `Drawable.MorphTargets` reads a part's targets back in the same form, and an edit to a part's `Mesh` that keeps its vertex count, such as a scale or a reshape, becomes the base the deltas add to when the part is drawn, posed and exported. A `Renderer` keeps the base an unskinned part had when it was first uploaded, so an edit made after the part's first `Prepare` is posed and exported but not drawn. For a glTF part whose default weights are not zero, `Mesh` holds the default pose, so the base positions are `Mesh`'s less the weighted deltas; its `Mesh.Normals` are the morphed normals renormalized, which cannot be undone, so while they are unchanged the source normals stay the base, and edited normals are taken as the base as they are. Triangle strips and fans are unrolled into lists, a primitive without normals is flat-shaded as glTF says, and the base color texture's UV set and `KHR_texture_transform` are applied to the UVs. A normal map, a glTF material's `normalTexture` or a material file's `normalMap`, perturbs the lit shading of every part that has UVs, scaled by its `scale` (`0` draws the surface as if it had none). The tangent frame comes from the vertices, never from screen-space derivatives, so it also renders on the software GPU: a glTF primitive's `TANGENT` is used as written when the part keeps `TEXCOORD_0` untransformed with authored normals and no active morph weights, and other primitives, primitive shapes, CSG parts and grid map tiles get tangents generated from their final UVs at `Build` (`Part.Mesh.Tangents`) and regenerated when runtime morph weights change. The map is sampled at the same UVs as the base color, so a `normalTexture` with its own `texCoord` or transform is read at the base color's. A material file's `uv.scale` and mirrored objects flip the tangent frame with them, and a skinned part's tangents are skinned with its joints, flipping with a mirroring one, so a posed character lights its normal map with the pose. A part without UVs draws unperturbed, and parts with a baked lightmap shade through render3d's lightmap material instead. A material file's `heightMap` (`Material.HeightTexture` and `Material.Height`) gives its parts tangents the same way and draws them on the normal-mapped pipelines, with or without a normal map: before any texture lookup the fragment stage marches the view ray through the height field in the vertex tangent frame (`render3d.ParallaxOcclusionWGSL`) and samples every map at the UVs where it meets the relief, on the software GPU as on hardware. Points and lines are not used. A model's `KHR_lights_punctual` lights are used only when the object sets `modelLights`: each lit glTF node `Build` makes adds a light to `Built.Lights` on that node, so it moves and turns with the object, with `Light.ModelNode` naming the glTF node. Cone angles become degrees, the intensity is multiplied by `modelLightIntensity`, and shadows stay off. A linear color channel above 1 moves into the intensity, since a scene light's `color` is an 8-bit sRGB color. With `modelNode` only that node's subtree adds lights, and with `modelMesh` none does. Model cameras remain available through `Built.Cameras` and `useCamera` targets. When a glTF primitive carries `COLOR_0` (VEC3 or VEC4, float or normalized unsigned integer), `Part.VertexColors` and `Part.Mesh.LinearColors` keep its linear RGBA values, one per vertex of `Part.Mesh`: they follow the mesh without precision loss when it is flat-shaded, deformed, expanded per corner by a lightmap sidecar, simplified into generated `ratio` LODs (`PartLOD.VertexColors` carries them for both authored and generated sidecar LODs), or passed directly by callers to `render3d.Mesh.Subdivide` or `render3d.SimplifyMesh`. `Renderer` uploads both rigid and skinned vertex-colored parts (glTF skins and envelope skins) through `render3d.ColoredVertexLayout` (or `render3d.ColoredLightmapVertexLayout` with baked lightmaps) and multiplies the base color and alpha by the linear vertex color before `alphaMode: MASK` discard, `BLEND` output, and shading across `ShadingLit` (including normal-mapped parts, `Material.Unlit`, HDR `LinearOutput`, baked lightmaps, and the `NoGPUCompute` fallback), `ShadingUnlit`, and the auxiliary cutout passes; an object's `material` override still multiplies by the model's `COLOR_0`. Parts without `COLOR_0` stay on the 32-byte vertex layout and pipelines, with colored pipeline variants compiled lazily on the first colored part.

A glTF node with a skin is drawn skinned (#3192). Its parts keep each vertex's joint influences in `Part.Skin` (a `*PartSkin`, weights normalized): `JOINTS_0` and `WEIGHTS_0` as written when no later `JOINTS_n` / `WEIGHTS_n` set gives the vertex a weight, and otherwise the four largest influences across all sets, weights of one joint added and ties kept in set order, renormalized (`render3d.GLTFSkinInfluences`). `Model.SkinInfluenceLoss` counts the vertices that had more than four influences and the largest share of one vertex's weight dropped, each skinned primitive counted once, so a tool can tell why such a model deforms differently from its authoring tool; it is zero when nothing was dropped. and its drawable's `Skin` names the nodes Build made for the skin's joints (`Skin.Joints`, in the skin's order, with their glTF node indices in `Skin.JointNodes` and their `Skin.InverseBind` matrices). Drawables of one model that use the same glTF skin share its `*Skin`. As glTF 2.0 says, the joints alone place a skinned mesh and the mesh node's own transform is ignored, so the model draws in its bind pose until a joint moves. To pose it, set `Local` on joint nodes (find them by name under the object's node), or apply a pose sampled with `anim3d`: `Skin.ApplyPose(pose)` sets every joint whose glTF node index has an entry in the pose, which is how `anim3d.Player.Pose` and rigs from `anim3d.NewRig` index joints. `Skin.JointMatrices(dst, at)` returns the skinning matrices in the space of node `at` for a game that skins on its own. A skin whose joints are not all built under the object, as when `modelNode` names only the skinned mesh, is dropped and the mesh draws rigidly at its node. When `modelNode` names a joint, Build makes that joint a child of the object's node with its own transform, so posing it leaves the object where the scene file puts it. A skinned part's coarser LOD levels are skinned too: a `_LOD<n>` sibling node, or an import sidecar `node` level, whose skin uses only joints of the part's skin, with the same inverse bind matrices, becomes a level (`PartLOD.Skin`, its joint indices rewritten to the part's skin), and `Renderer` skins the level it draws with the part's joint matrices, so a far character follows its animation at a fraction of the triangles. A rigid level, one skinned to other joints or bound in another pose, a `mesh` or other-`model` level (including its `node` targets), or a generated `ratio` level (simplifying drops the joint influences) is left out, and `game check` warns about rigid and foreign-joint `_LOD<n>` siblings. Only `Renderer` skins the levels, so `Built.AppendDrawItems` gives a skinned part no `LODs`. `Renderer` skins every frame the joints moved, for the main and shadow passes alike, and uses the posed bounds to cull a skinned part, fit the directional shadow map and sample probes. Without a renderer, `Built.WorldBounds` skins the parts on the CPU the same way and returns the same posed box, `Built.AppendDrawItems` gives each skinned part a conservative box around its pose (`render3d.SkinnedBounds`), and `Built.UpdateSkinBounds()` moves the node's `LocalBounds`, and the triangles of a mesh collider from `Built.AttachMeshColliders`, to the pose so `scene3d` picking hits the posed limbs; until it is called, the node's `LocalBounds` keep the pose they had at `Build` or at the last call. `Drawable.PosedMesh(part)` returns a part's vertices, normals and tangents in the current pose, morph weights included, with the matrix that places them in world space, for CPU consumers such as `lightbake.RenderCamera`, and `Drawable.PartMirrored(part)` reports whether that matrix and the skin's joints together reverse the part's winding, as they do when `Renderer` draws it with clockwise front faces. A glTF skin is not in `Built.Skins`, which lists only envelope skins; reach it through the drawables' `Drawable.Skin`. `Skin.WorldBounds` and `Skin.PartWorldBounds` need the skin's own drawable, so they cover envelope skins only.

A glTF material keeps all its maps in the part's `Material`: `BaseColorTexture`, `MetallicRoughnessTexture`, `NormalTexture` with `NormalScale`, `OcclusionTexture` with `OcclusionStrength`, `EmissiveTexture`, and `TransmissionTexture` (from `KHR_materials_transmission`, with its factor in `Transmission`), each a shared `*Texture` (base color and emissive are sRGB, the others linear data), keeps `KHR_materials_ior` in `IOR` (an `ior` of `0` draws at the default `1.5`, as in render3d, and an invalid one fails `Build`), and sets `Material.Unlit` when the glTF material enables `KHR_materials_unlit`. `Renderer` samples all of them: base color, metallic-roughness, occlusion, emissive, transmission, and (in lit shading) the normal texture. Roughness and metalness are the factors times the texture's green and blue, occlusion (red, blended in by `OcclusionStrength`) darkens only the ambient and image-based light, and emission is `Emissive` times the emissive texel, in `ShadingLit` and `ShadingUnlit` alike. Only the base color texture's UV set and transform are applied to the mesh's UVs.

## Drawing

`Built.AppendDrawItems` appends a `render3d.DrawItem` for every part of every visible, enabled node, with the node's world matrix, the part's world bounds and its mesh, material and pipeline IDs, for a game's own `render3d.Queue`. `Built.Part` maps an item's ID back to its drawable and part.

`Renderer` draws a `Built` on a `gpu.Device`: it uploads every mesh, texture (routing `Texture.KTX2` through `render3d.LoadKTX2` in sRGB so compressed textures transcode directly to the device's block format and PNG/JPEG `Texture.Image` through `render3d.UploadTexture`), sky cubemap, IBL prefilter and shadow map once, records resident GPU texture memory in `RenderStats.TextureBytes`, and lights the scene through `render3d.ClusteredLightSystem`. Each frame, call `PrepareScene(cam)` to upload the camera, the scene's lights (`Built.SceneLights`), shadows, fog, IBL and tonemapping (or `Prepare(cam, lights)` to override with a custom `render3d.LightRig`), call `RecordShadows(frame)` before the main render pass when any light casts shadows, clear with `ClearColor(fallback)`, and call `DrawSky(pass)` followed by `Draw(pass)` inside the render pass. Call `SetViewport(width, height)` before `PrepareScene` when drawing into a target whose size differs from `dev.SurfaceSize()`; `ClusteredLights()` exposes the underlying `*render3d.ClusteredLightSystem` for mode inspection and per-frame stats, and `RendererOptions.ClusterConfig` overrides its defaults:

After `PrepareScene` or `Prepare`, `r.ShadowInfo()` reports the active directional, spot and point maps, each map resolution, and the directional map's fitted world-space width and texel size.

```go
r, err := scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{})
if err != nil {
	return err
}
// Each frame:
cam, _ := built.ActiveCamera(aspect)
if _, err := r.PrepareScene(cam); err != nil {
	return err
}
r.RecordShadows(frame)
pass := frame.BeginRenderPass(gpu.RenderPassDesc{
	ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x10141c))}},
	DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
})
r.DrawSky(pass)
r.Draw(pass)
pass.End()
```

Its shader (`ShaderWGSL`) combines render3d's metallic-roughness direct lighting (with an optional clearcoat GGX layer over the base), directional/spot/point shadow maps, image-based lighting (IBL), distance and height fog, and scene tone mapping and exposure (`none`, `reinhard`, `aces`, `neutral`, `agx`; `environment.adjustments` and its LUT need the [HDR post target](#hdr-post-target-and-color-grading)), with base color, metallic-roughness, occlusion and emissive textures (sampled at transformed mesh UVs or by object-space triplanar box projection when `uv.triplanar` is set), alpha cutouts, screen-space alpha hashing, double-sided surfaces lit from the side the viewer sees, optical transmission and IOR, and alpha blending. Parts whose material sets `rim`, `backlight` or `anisotropy` are drawn through a lazily compiled lit pipeline variant (covering storage-buffer and uniform-fallback clustered lighting, linear HDR output, vertex colors and normal maps, and composing with PBR maps, SSAO, the 2×2 spot shadow atlas, spot cookies and rectangular area lights) that binds a 32-byte `render3d.MaterialFeatureUniform` alongside the material's textures and derives the anisotropy tangent frame from vertex tangents (when normal-mapped) or per-fragment screen-space derivatives (falling back to world `+X` projected onto the surface, rotated by `anisotropy.rotation`). Parts without those fields keep `ShaderWGSL` and `render3d.PBRDrawUniform` unchanged; `ShadingUnlit`, auxiliary passes, unlit materials, `shading: toon`, transmissive parts, baked-lightmap parts and terrain ignore `rim`, `backlight` and `anisotropy`. Moving, hiding or showing a node (including a light or camera node) takes effect on the next `PrepareScene` or `Prepare`, and so does writing a light's `Light.Doc` color or intensity, `Built.Environment.Ambient`, `Built.Environment.IBLIntensity` or `Built.Environment.Fog`, so a game can relight a scene for its time of day without building it again (`examples/showcase3d` does). The editor's 3D viewport draws a scene's build with the same `Renderer` pipeline so lights, shadows, sky, fog, tonemapping and the active 3D camera match the game's first frame ([Editor](editor.md#3d-viewport-890)).

Lit parts whose `Material.Transmission` is above 0 are drawn after the opaque parts and before the alpha-blended ones, back to front, by pipelines of their own (`DrawTransmissive`): render3d's dielectric Fresnel for `IOR` and its background transmission formula (`render3d.ShadePointWithBackground` is the CPU reference), with the shadows, IBL, fog, light layers, tone mapping, alpha cutouts and hashing, and the metallic-roughness, occlusion and emissive maps other lit parts get, and the red channel of `TransmissionTexture` scaling `Transmission`. The background they show is added after their own light is fogged and tone-mapped, since it holds fogged and tone-mapped colors already. They cast the shadow their material's alpha mode gives them, as an opaque part with that mode does. They do not draw normal maps, baked lightmaps or glTF `COLOR_0` vertex colors yet, and an unlit part ignores `Transmission`. They show the opaque scene behind them: `RecordScene` copies its color target between the opaque and transparent passes when that target can be sampled, and otherwise, as for the swapchain, first draws the sky and the opaque parts into a renderer-owned target with `RecordTransmissionBackground`; `CaptureFrame` and `RenderImage` do the same. A caller that calls `Draw` in a pass of its own calls `RecordTransmissionBackground(target, clear, drawSky)` after `RecordShadows` and before that pass, as the editor viewport, model previews and thumbnails, probe baking and the mcp3d screenshot do; without it the parts show a black background. That background draws the opaque parts a second time, only in frames with a visible transmissive part. `HasTransmission` reports whether the prepared frame has one; frames without one draw as before.

`DrawPipeline` assigns pipeline IDs `0–3` to lit materials (double-sided × blend) and `4–7` to unlit materials (`Material.Unlit`, from `unlit: true`, `shading: unlit`, or glTF `KHR_materials_unlit`). In `ShadingLit`, `Renderer` draws IDs `4–7` with a per-material unlit fragment variant that evaluates `base_color * texel + emissive * emissive_texel` with the same alpha cutout, alpha-hash, visibility-dither and blend handling, skips lights, shadows, IBL, probes and lightmaps, and still applies scene fog, exposure and tone mapping (or unclamped linear radiance under `RendererOptions.LinearOutput`); unlit parts still cast shadows according to their object's `castShadow`. `SetShading` switches the whole-frame view mode between `ShadingLit`, the default, and `ShadingUnlit`, which draws every part (lit or unlit) at its textured base color plus emissive (times its emissive texture) without lighting, fog or tone mapping, as an editor's unlit view does; its pipelines are created on the first switch to it (or up front with `RendererOptions.PrecompileUnlit`).

An object's `tint`, `modulate` and `selfModulate` recolor the parts it draws, in both shadings, the same way they recolor a 2D sprite: each part's base color is multiplied by the `modulate` of the object and every ancestor object, times the object's own `selfModulate` and `tint`, composed in sRGB and converted to linear light as a material file's `baseColor` is, so a white material with `tint: "#f2a93a"` draws like a material with `baseColor: '#f2a93a'`. A glTF model's nodes, a grid map's tiles and a CSG result take the color of the object that draws them; `modulate` also reaches child objects, while `selfModulate` and `tint` do not. Only the red, green and blue channels count: the colors' alpha and the object's `alpha` are ignored in 3D, and the emissive color is not multiplied. The multiply is per draw, so objects sharing a material file keep sharing one GPU material. The renderer reads the colors from the objects' documents on every `PrepareScene` or `Prepare`, so a write to `ObjectDoc.Tint`, `Modulate` or `SelfModulate`, an `animclip` property track keying `tint` (`animclip.PropertyTint`), or a cutscene `animation` track keying `tint`, shows on the next frame without rebuilding. A part with a baked lightmap drawn with `ShadingLit` and a terrain are not recolored.

Three more shadings are auxiliary passes for compositing and for checking a render pixel by pixel, like Blender's view layer passes. Each writes one opaque value per pixel without sRGB encoding, for parts, terrain and foliage alike, and keeps the alpha cutouts, alpha hashing and visibility-range dither of the lit path:

- `ShadingDepth` writes linear view depth as gray, `1 - clamp((depth - near) / (far - near), 0, 1)`, so near is white and far and the background are black. `near` and `far` are the near and far planes of the camera given to `PrepareScene` or `Prepare`; `SetDepthRange(near, far)` fixes them for a sequence of frames from the next `Prepare` on, and `SetDepthRange(0, 0)` restores the camera's.
- `ShadingNormal` writes the world-space geometric normal, flipped on the back of a double-sided surface, as `normal * 0.5 + 0.5` on a (128, 128, 128) background. Normal maps do not perturb it.
- `ShadingObjectID` writes every part, terrain and foliage instance of a scene object in the flat color `ObjectIDColor(id)` returns, on a black background: the low 24 bits of the FNV-1a 32 hash of the object's ID, never black. It depends only on the ID, so it is the same in every frame, run and object order, and a caller maps a pixel back to its object by comparing it with `ObjectIDColor` of the IDs it knows. Distinct IDs can share a color, as with any 24-bit hash. Render it single-sampled, since a multisample resolve blends the colors along edges.

The three passes draw no sky, record no shadow pass and apply no lighting, fog or fog volume, and they skip decals and alpha-blended parts and foliage, which do not write depth either. They also ignore a camera's depth of field in `RenderImage`, and `HasSSR` reports false in them, so no blur or reflection mixes values. `ClearColor` returns their background. Their pipelines, like the unlit ones, are created on the first switch to them, with a uniform-buffer variant on devices without storage buffers. `RenderImageOptions.Shading` and `game render -shading depth|normal|id` render them to a PNG; the HDR path (`RenderImageOptions.HDR`) needs `ShadingLit`.

### Inverted-hull outlines

A material with `outline` (`Material.OutlineColor`, `Material.OutlineWidth`, `Material.OutlineScreen`) draws a silhouette outline as an inverted-hull pass in `DrawOpaque` right after the opaque, cutout and alpha-hashed surfaces (including in `RenderImage`, `RecordScene`, `ShadingUnlit`, and `PostTarget` HDR renders). Cutout and alpha-hashed outlines sample the base-color texture with the draw UV transform and honor the same alpha cutoff and deterministic screen-space alpha-hash discard as the main pass, preserving transparent holes and dithered fades. For each mesh drawn with an outline, `Renderer` builds and caches one smoothed-normal copy through `render3d.SmoothOutlineNormals` so hard-edged meshes such as boxes and CSG shapes stay closed at corners, and updates the smoothed outline geometry in place as skinned (`Part.Skin`) or `cloth3d` meshes deform; the pass culls front faces (using clockwise front faces for negative-determinant mirrored transforms), tests depth less-equal with depth writes enabled, and extrudes along the projected normal in clip space (`space: screen`, constant pixel thickness at the render target's height) or along the world-space normal (`space: world`, world units), and moves away from the camera by twice its width, so the back faces of small folds and bumps on a smooth surface, such as a sculpted mesh's seams, stay behind its front faces instead of showing through as dashes. It draws only parts that survived culling, `visibilityRange` and LOD selection in `r.plan.Opaque`, matching the selected LOD mesh and screen-door fade.

Limits: alpha-blended parts (`AlphaBlend`, such as `opacity < 1`) and `castShadow: only` parts are skipped, auxiliary AOV passes (`ShadingDepth`, `ShadingNormal`, `ShadingObjectID`), shadow passes and probe bakes (`RendererOptions.DisableOutlines`) do not draw outlines, an outline against a surface less than twice its width behind it, such as where a foot meets the floor, is hidden, and inverted-hull extrusion produces outer silhouettes only (no screen-space crease, depth-discontinuity or material-boundary edge detection). Materials without `outline` (or with outline alpha 0) allocate no outline meshes or pipelines and render identically.

A negative scale mirrors an object: a primitive `mesh`, a CSG object, a glTF `model` or one of its `modelNode`s at `scaleX: -1` draws as the mirror image of the unmirrored object, with the same faces culled, the same lighting (double-sided surfaces included), the same baked lightmap and the same directional, spot and point shadows. A world matrix whose determinant is negative (one or three axes negated) reverses every triangle's winding on screen, so `Renderer` draws such a part with variants of its pipelines that take clockwise triangles as front faces, and the shadow maps draw it the same way; mirroring on two axes is a rotation and uses the ordinary pipelines. A skinned part reaches the screen through its model matrix times its joint matrices, so it is mirrored when exactly one of the two mirrors: a glTF joint scaled by `-1` on one axis mirrors the part it moves like a negative scale on its node, and the same joint under an object at `scaleX: -1` cancels out. One draw has one front face, so a part whose skin weight spans mirrored and unmirrored joints takes the winding of the joints carrying more than half of it, and the triangles moved mostly by the other joints draw inside-out. The test runs every `Prepare`, so a scale changed at run time or by a cutscene takes effect on the next frame. The variants are created when the first mirrored part is prepared, so a scene without one never creates them.

Every pass the renderer draws in must have attachments with `RendererOptions.SampleCount` samples per pixel: 0 and 1 are single-sampled, and 2 or more go through `render3d.ClampSampleCount` (4 on a device with `Features.MSAA4x`, 1 otherwise), as `render3d.NewMSAATarget` does; `Renderer.SampleCount()` reports the resolved count. NSGo skips a draw whose pipeline does not match the pass, so a renderer drawing into a pass with another sample count draws nothing. `Built.Environment.Antialiasing` is the `render3d.AAMode` that the scene's `environment.antialiasing` asks for; the renderer does not apply it by itself, because the caller owns the target (`RenderImage` and `ImageRenderer`, which own theirs, do; see below). For `msaa2x` and `msaa4x`, create a `render3d.MSAATarget` (or a swapchain) with `Antialiasing.SampleCount()` and pass the same count as `RendererOptions.SampleCount`; for `fxaa`, draw single-sampled and run `render3d.FXAAPass` over the result ([Anti-aliasing](render3d.md#anti-aliasing-msaatarget-fxaapass)). A `Built` with local fog volumes needs a single-sampled renderer, because the fog volume pass samples the scene depth; `NewRenderer` returns an error otherwise.

`SetGPUTimer(timer)` attaches a [`*render3d.GPUTimer`](render3d.md#render-stats-gpu-timing-and-gpu-budgets) to the renderer: `PrepareScene` / `Prepare` advance the timer and populate `RenderStats.GPUMs` and `RenderStats.Passes` from the most recently completed GPU frame, `RecordShadows` labels shadow passes as `"shadows"`, and `RecordScene(frame, desc)` records shadows followed by `"sky"`, `"opaque"`, and `"transparent"` passes (or a single combined main pass when no timer is attached). Call `DrawOpaque` and `DrawTransparent` directly when managing custom render pass boundaries.

### Scene 3D particles

`Renderer` draws live billboard emitters from `Built.Emitters3D` (including those added through `Renderer.Add`) in the transparent stage (`DrawTransparent`, `Draw`, `RecordScene` and `CaptureFrame`) after alpha-blended parts and foliage. During `Prepare` / `PrepareScene`, each visible emitter whose node matches `Renderer.LayerMask()` updates its transform, sorts back to front from the camera when its blend mode is `alpha` or `premultiplied`, uploads packed instances to a `particles.GPUParticles3D` buffer owned by the renderer, orders the prepared emitter draws from farthest to nearest by camera depth with stable document-order ties, and adds its particle, draw-call, triangle and vertex counts to `RenderStats`. Particles are depth-tested against opaque geometry without writing depth, honor `alpha`, `additive` and `premultiplied` blend modes, and use the flipbook pipeline variant when `flipbook` is configured. Material base-color textures remain sRGB-decoded even when `RendererOptions.LinearOutput` renders the scene into a linear HDR target. Mesh draw passes (`drawPasses` with `kind: mesh`) and `trail` ribbons are skipped by `Renderer` for now.

`Renderer` also honors per-object shadow modes (`castShadow`), render layers (`layers`, filtered in the main pass with `SetLayerMask` and in lighting/shadows via `light.lightMask` and `light.shadowMask`), and `visibilityRange` (culling and Bayer screen-door dithering). Each `Prepare` / `PrepareScene` call diffs per-object on-screen visibility through an internal `render3d.VisibilityTracker`, queryable with `Visible(objectID)`, `EnteredObjects()`, `ExitedObjects()`, `DispatchVisibility(onEnter, onExit)` (re-entrancy safe, zero steady-state allocations), and `ResetVisibility()`.

A `Renderer` carries two kinds of history from one frame to the next, and each has its own reset, so a frame can be rendered as if it were the first, which a camera cut, a seek, or rendering frames out of order or on several renderers needs:

- `ResetVisibility()` clears the on-screen visibility history behind `Visible`, `EnteredObjects` and `ExitedObjects` (so the next `Prepare` reports every visible object as entered) and the `visibilityRange` distance hysteresis.
- `ResetLODHistory()` clears the level each object drew at in the previous frame, which LOD hysteresis (`RendererOptions.LODHysteresis`, or the sidecars' `lodHysteresis` through `Built.LODHysteresis`) uses to keep an object at its level inside the deadband. After it, the next `Prepare` picks every level from the current camera alone and draws the same pixels as a new `Renderer` would.

### Scene labels and sprites

`Build` turns an object's `label3d` record into a `*Label3D` on `Built.Labels3D` and its `sprite3d` record into a `*Sprite3D` on `Built.Sprites3D`, both in document order and following the object's node. `Renderer` draws them with `render3d.Label3D` and `render3d.Sprite3D` in the transparent stage (`DrawTransparent`, `Draw`, `RecordScene`, `CaptureFrame` and the headless `RenderImage` / `ImageRenderer`), unlit and double-sided: each is depth-tested against the scene without writing depth and alpha-blended in the same back-to-front order as the alpha-blended parts, sorted by the clip-space depth of its node's position, so geometry in front hides it and a transparent surface in front of it tints it. A node that is hidden, disabled or on a layer `Renderer.LayerMask()` leaves out draws nothing, and the color is the object's `modulate` (with its ancestors'), `selfModulate`, `tint` (RGB only) and `alpha`, read from the live documents on every `Prepare`, so a cutscene that moves, shows, hides or tints the object changes the label or sprite on the next frame. The depth, normal and object ID shadings draw neither, and each adds one transparent draw call and two triangles per quad to `RenderStats`.

- **Labels**: the text is centered on the node at an em height of `size` (0.25 when 0) times the node's world Y scale. With `billboard: true` it faces the camera; otherwise it lies in the node's XY plane read from +Z. `outline` draws an outline 0.1 em wide in that color. `font` names a `.ttf` or `.otf` file read through a `BytesResolver` (Go Regular when empty), rasterized at 64 pixels per em into a one-channel signed distance field holding only the label's characters, with the font's kerning between them; a `.json` (msdf-atlas-gen) or `.fnt` (BMFont with a `distanceField` record) signed-distance-field font is loaded as it is, its pages read through an `ImageResolver` next to it. A font that does not load fails `Build` at the object's `label3d.font` field. Characters the font lacks draw nothing. The text and font are read when `Build` runs: build again to see them edited.
- **Sprites**: the texture is read as a material file texture is and drawn sRGB-decoded with linear clamp sampling, centered on the node, `pixelSize` (0.01 when 0) world units per texture pixel times the node's world X and Y scale, mirrored by the object's `flipX` and `flipY`. `billboard` `enabled` (the default) faces the camera, `axial` turns about the node's Y axis and `fixed` keeps the node's rotation facing +Z. `frames: [columns, rows]` cuts the texture into a grid, and with `fps` above 0 `Sprite3D.Frame()` steps through its cells left to right, top to bottom, looping, at `Sprite3D.Time`, which `Built.SeekTime` sets (as `RenderImageOptions.Time` does).

### Automatic envelope skinning

A built-in primitive (`mesh`), a glTF model (`model`, optionally narrowed with `modelMesh` or `modelNode`), or a root CSG object (`csg`) in a version 4 scene can bind its vertices to scene joint objects with `skin`:

```yaml
- id: hip
  "y": 1
  children:
    - id: knee
      "y": -0.38
      children:
        - id: ankle
          "y": -0.38
- id: leg
  "y": 0.62
  scaleX: 0.08
  scaleY: 0.4
  scaleZ: 0.08
  mesh: capsule
  skin:
    joints: [hip, knee, ankle]
    radius: 0.12
    subdivisions: 16
```

- **Subdivision and rest baking**: `Build` inserts `subdivisions` extra axial rings along Y on skinned `capsule` and `cylinder` primitives (defaulting to 16 when `0`, up to `sceneformat.MaxSkinSubdivisions` = 256) so limbs bend smoothly, and subdivides `box` primitives when `subdivisions > 0`. Any `subdivide` or `deform` on the object runs before skinning. For a glTF `model`, `Build` consolidates the model's drawn primitives (all meshes in the active glTF scene, or just the selected `modelMesh` or `modelNode` subtree) into one drawable on the object's node while baking each glTF node's hierarchy transform into world-space positions, unit normals and tangents (flipping winding on negative-determinant transforms) and keeping every primitive's `Material`, textures, and `COLOR_0` `VertexColors` intact. The skinned object's own rest world transform is baked into world space at `Build` time (matching glTF skinning semantics), so moving the skinned object's own node afterwards does not move its vertices — only its joints do.
- **Weight model**: each listed joint defines a bone segment from its rest world position to the next listed joint that is its descendant in the scene tree, or a point bone when none is. For every vertex, `Build` computes the distance to each bone segment through `scenemodel.EnvelopeWeights(positions, segA, segB, radius)`: inside a finite positive `radius` (`0` in YAML picks `max(0.15*diagonal, 0.6*medianAxis)` from the rest bounds before calling `EnvelopeWeights`), weights follow a smooth cubic Hermite falloff `(1-t)^2*(1+2t)`; when `radius <= 0` or non-finite, or when no bone gives a usable in-radius weight, it falls back to inverse-square distance `1/(d^2+eps)`, keeps the top 4 weights with ties broken by ascending joint order, and normalizes with `render3d.NormalizeSkinWeights`. Offline tools (such as custom skinned-GLB builders) can call `scenemodel.EnvelopeWeights` directly to match scene envelope deformation. Inverse bind matrices are the inverses of each joint's rest world matrix. The built skin shares `Part.Skin` (`*PartSkin`) and `Drawable.Skin` (`*Skin` with `WorldSpace: true`) with glTF skinning and is also listed in `Built.Skins` (`Object`, `Node`, `Drawable`, `Joints`, `InverseBind`, `Radius`, `PartSkinnedMesh(i)`).
- **Deformation, shadows, fog volumes and bounds**: `Renderer` reuses the same CPU skinning path as glTF skins (`Prepare` / `PrepareScene`), evaluating `joint.WorldMatrix * inverseBind` (exact identity at rest pose for pixel-identical rest output) with `render3d.SkinVertex` into each skinned part's private GPU vertex buffer (updating both the 48-byte `GPUColoredMesh` buffer when `Part.VertexColors` is present and the 32-byte `GPUMesh` buffer for shadows/SSR) whenever joints move. Because deformed meshes draw through the renderer's standard lit, shadow and fog-volume pipelines with an identity model matrix, poses set directly on joint nodes or through `cutscene.NewTimelinePlayer` + `Seek` (such as `ik` and `animation` tracks) apply in that same frame, cast shadows matching the bent shape, draw inside local fog volumes, and keep frustum/occlusion culling, shadow fitting, and `scene3d` picking bounds (`Node.WorldBounds` and `*scene3d.MeshCollider`) synchronized with the pose. Call `Built.UpdateSkinBounds()` to refresh picking bounds without a renderer; `Built.AppendDrawItems` reports conservative posed bounds via `render3d.SkinnedBounds`, and `Built.WorldBounds` the exact posed box the renderer culls with.
- **Limits**: 1 to 128 (`sceneformat.MaxSkinJoints` / `render3d.MaxSkinJoints`) unique joints per `skin`, up to 4 influences per vertex; cannot be combined with `gridMap`, `terrain` or a CSG child inside a combiner, nor with a `model` / `modelMesh` / `modelNode` that already defines a glTF skin (refused with a `*sceneformat.FieldError` at `skin`); joints cannot be the skinned object or its descendants and must have invertible rest transforms.

### Custom shader materials

A material file whose `shader` field names a project-relative `.wgsl` or `.kage` file populates `Material.Shader` (`*CustomShader`) with the shader source, language (`render3d.ShaderWGSL` or `render3d.ShaderKage`) and typed parameter values (`CustomShader.Params`); its culling and depth state come from the material's `cull`, `doubleSided` and `depth` fields, as for built-in materials. `Build` reads the shader through `ShaderResolver` (implemented by `Assets`), loads `params.texture` images through the same texture path as built-in material maps, and runs `render3d.CompileCheckDesc` before returning. A missing shader or texture, a WGSL compile error, or a Kage `var` mismatch fails `Build` with a `*sceneformat.FieldError` pointing at the object's `material` field and wrapping the underlying `fs.ErrNotExist` or `*render3d.CustomMaterialError` (with source `Line` and `Column`); none silently fall back to the PBR path.

Parameter descriptors (`CustomShader.ShaderParamDescs()`) are emitted in a deterministic order that always satisfies `render3d.ComputeUniformLayout` across all backends (including Metal, where a 4-byte uniform cannot directly follow a `vec3`):

1. `params.vec4` (`ParamVec4`), sorted by name
2. `params.color` (`ParamColor`), sorted by name
3. `params.vec2` (`ParamVec2`), sorted by name
4. `params.float` (`ParamFloat`), sorted by name
5. `params.vec3` (`ParamVec3`), sorted by name
6. `params.texture` (`ParamTexture`), sorted by name (allocated consecutive texture/sampler binding pairs in `@group(1)` after the uniform buffer at `@binding(0)`)

For `.wgsl` shaders that do not declare `@group(1)` bindings themselves, `render3d` prepends `MaterialParams` and the texture/sampler declarations automatically; a `.wgsl` shader that declares `@group(1)` explicitly is detected (`CustomShader.ManualBindings = true`) and should mirror the parameter order above.

`Renderer` compiles each distinct shader material through `render3d.NewCustomMaterial` (using the renderer's `PipelineCache`), passing the renderer's camera layout at `@group(0)` (`CameraLayout`) and per-draw layout at `@group(2)` (`DrawLayout`, `render3d.PBRDrawGroup`), so Kage `Surface` shaders receive world-space `worldPos` and `normal` and WGSL shaders can declare `PBRDrawUniform` at `@group(2) @binding(0)`. Render state maps `doubleSided` / `cull` to `Cull`, `opacity < 1` or `alpha.mode: blend` to alpha blending (`gpu.BlendAlpha()`, depth writes off) and `blend: lighter`, `multiply` or `screen` to that blend mode's state (`gpu.BlendAdditive()`, `gpu.BlendMultiply()` or screen, depth writes off), `depth.write` / `depth.test` to depth state, and matches the renderer's color format (including `LinearOutput`), depth format and `SampleCount`. Parts with custom materials still cast shadows through the existing shadow depth pass. Scene lights, exposure and tone mapping are not applied to custom-shader output: the color returned by the shader is written directly to the render target as is. The exception is a scene with `environment.glow`: its lit parts draw into the renderer's linear HDR target, so in `ShadingLit` custom-shader output goes through bloom, exposure and tone mapping like every other lit part. `ShadingUnlit` draws custom parts with their shaders into the caller's target (compiling a variant for it when the lit target differs, as on a glow scene), and `ShadingDepth`, `ShadingNormal` and `ShadingObjectID` draw them like built-in parts, writing their depth, normals or `ObjectIDColor`, not the shader's color. Screen-space reflections are not applied to custom parts.

A `.wgsl` shader takes the scene's lit decals by calling `scene_decals_draw` before its own lighting, with its world position, world normal, linear base color and the `visibility` field of its `PBRDrawUniform`, and lighting the returned color and normal; `scene_decals(world_pos, n, fade_n, rgb, layer, owner)` takes a separate geometric normal for the angle fade. Its decals are then lit and shadowed as the shader lights its own surface, and the overlay skips them there:

```wgsl
let sd = scene_decals_draw(in.world_pos, n, base_rgb, pbr_draw.visibility);
let rgb = sd.rgb * max(dot(sd.n, light_dir), 0.0);
```

A `.kage` shader calls the builtin `sceneDecals(worldPos, normal, baseRGB)` instead, which passes its draw's `visibility` itself and returns the same `rgb` and `n`:

```go
sd := sceneDecals(worldPos, n, baseRGB)
rgb := sd.rgb * max(dot(sd.n, lightDir), 0.0)
```

`scenemodel` declares both functions, with the `SceneDecalSurface` result, only in a source that calls one of them or `sceneDecals`, which reserves the names `SceneDecal`, `SceneDecalSurface`, `SceneDecalEnvUniform`, `scene_env` and those starting `scene_decal`. On a renderer with lit decals they read the decals at `@group(3)`, so such a shader cannot declare group 3 itself; in `ShadingUnlit`, on a renderer without lit decals and in `Build`'s compile check they return the color and normal unchanged. A shader that does not call them, or a Kage shader that defines its own `sceneDecals` function, compiles as before and receives decals through the overlay.

Two objects referencing the same shader material file share one `MaterialID` and one `render3d.CustomMaterial`; objects with `localMaterial: true` or different parameters get separate `CustomMaterial` instances. Custom pipelines, bind groups, uniform buffers and texture bindings follow the same reference-counted lifetime as other materials, so removing the last handle that uses a shader material via `Renderer.Remove` closes them immediately.

### Scene decals

An object's `decal` record becomes a `scenemodel.Decal` in `Built.Decals`: `Build` resolves `decal.texture` and `decal.normal` through the `ImageResolver` (a missing image is a field error naming `decal.texture` or `decal.normal`) and builds a `scene3d.Decal` whose box is `decal.size` (a zero component counts as 1) scaled by the object, centered on it and projecting along its local `-Z`. `near` and `far` trim that depth, measured from the box's front face (`far: 0` keeps the full depth, and a `near` that leaves nothing is an error), and `layers` becomes `LayerMask`, with 0 meaning every layer.

In `ShadingLit` a decal is part of the surface it lands on: the lit part, toon, terrain, transmissive and baked-lightmap shaders, and custom shaders that call `scene_decals` ([custom shader materials](#custom-shader-materials)), project every decal per pixel and use its color as the receiver's base color, and its `normal` map as the receiver's normal, before lighting, as Godot 4's clustered decals do. A decal is therefore lit, shadowed and fogged like its receiver: with no light it is black, under a sun it looks like the same receiver whose base color is the decal's color, and on a lightmapped receiver it takes the baked light, so it darkens in a baked shadow. It keeps the receiver's roughness, metalness and emission. The normal map is in glTF's convention, with +X along the box's local +X and +Y along its local +Y, and bends the normal by the decal's alpha (texture alpha times opacity, angle fade and depth fade); it shades direct and image-based light, not shadows. A receiver takes a decal where it lies inside the box, its layer matches the decal's `LayerMask`, it does not belong to the decal's own object (its meshes or its fur), and its geometric normal faces the projection within the angle fade; terrain counts as layer 1, as it does for lights, so terrain receives decals too, and so do skinned parts and the parts of a `Built` passed to `Add`. Only the base `Built`'s decals are drawn, at most `MaxLitDecals` (64) in the shaders, and `assetcheck` warns about a scene with more, counting the decals of the scenes it instances and inherits and those its overrides make lit or visible; a renderer whose `Built` has no lit decal compiles the shaders and draws exactly as without decals.

A decal with `unlit: true` is drawn as an overlay over the lit receiver at its texture's color, ignoring lights and shadows, for emissive marks or for low-end targets, where a scene with only unlit decals keeps the shaders of a scene without decals. The overlay also draws every decal in `ShadingUnlit`, the decals past the 64th, and decals on unlit-material parts and on custom-shader parts that do not call `scene_decals`, whose shaders do not project them. It draws at the end of `DrawOpaque`, so every path that draws opaque geometry (`Draw`, `RecordScene` with or without a GPU timer or frame capture, fog volumes, `CaptureFrame`) draws it, with the renderer's color format, sample count and `LinearOutput`. `PrepareScene` and `Prepare` project the overlay's decals onto the parts whose node is visible and enabled, whose layer matches both the decal's `LayerMask` and `SetLayerMask`, and whose world bounds overlap the box, again only when a decal, a receiver's transform, layer, visibility or shader, the layer mask or the shading changed. In lit shading the overlay shades a decal's `normal` map with `scene3d.GPUDecalRenderer`'s relief estimate, and in `ShadingUnlit` it ignores the map. Every decal follows its node's world transform, and game code fades it through `Value.Opacity` or `Value.Albedo`.

### Cloth simulation (`cloth3d`)

An object can declare the built-in `cloth3d` component (registered with the physics components in `sceneformat.PhysicsComponentRegistry`) to build a triangulated XPBD cloth grid ([`physics3d.SoftWorld`](physics3d.md#ropes-cloth-and-soft-bodies-xpbd)) centered in the object's local XZ plane like `mesh: plane`, with row 0 on the `-Z` edge and column 0 on the `-X` edge. `cloth3d` cannot be combined with `mesh`, `model`, `gridMap`, `terrain`, or `csg` on the same object; its surface comes from the object's `material` (defaulting to the plain primitive material when unset) and always draws double-sided (and casts double-sided shadows unless `castShadow` overrides it). The object's transform places the grid at build time and stays fixed afterward.

| Field | Default | Meaning |
| --- | --- | --- |
| `width`, `height` | `1.0` | Cloth extents along local X and Z in meters (`> 0`). |
| `cols`, `rows` | `8` | Quad subdivisions along X and Z (`1..128`; builds `(cols+1) × (rows+1)` particles). |
| `mass` | `1.0` | Total cloth mass in kilograms (`> 0`). |
| `particleRadius` | `0.04` | Particle collision radius in meters (`> 0`). |
| `stretchCompliance` | `0.0` | Structural and shear distance-constraint compliance (`>= 0`). |
| `bendCompliance` | `0.01` | Dihedral bending constraint compliance in `1 / (N·m)` per hinge (`>= 0`, matching `physics3d.ClothConfig.BendCompliance`; small values behave like stiff card, while soft fabrics use larger values such as `50`–`500` or `disableBending: true`). |
| `disableBending` | `false` | Omits dihedral bending constraints when `true`. |
| `pins` | `[]` | Pinned corners (`topLeft`, `topRight`, `bottomLeft`, `bottomRight`) and edges (`top`, `bottom`, `left`, `right`). |
| `friction` | `0.4` | Coulomb friction coefficient against static colliders (`>= 0`). |
| `layer`, `mask` | `""`, `[]` | Named collision layer and mask from `game.yaml` `physics.layers` (resolved via `BuildOptions.PhysicsLayers`). |
| `substeps`, `iterations` | `8`, `6` | XPBD substeps per step and constraint iterations per substep (`>= 1`). |
| `wind` | `[0, 0, 0]` | Constant world-space wind acceleration `[x, y, z]` in m/s². |
| `rate` | `60` | Fixed simulation step rate in Hz (`> 0`). |

`Build` / `BuildWith` records each cloth in `Built.Cloths[objectID]` and in depth-first document order in `Built.ClothList` (both remain `nil` when the scene has no `cloth3d` object, adding zero allocations or work). Each cloth gets its own `physics3d.SoftWorld` whose `World` holds the scene's static non-trigger `collider3d` shapes (objects without `body3d` or with `body3d.kind: static`) at their built transforms plus `Built.CSGColliders` (added with `Built.AddCSGCollidersToWorld`, which places them at their nodes' current pose, so a `physics3d.SoftWorld` a caller builds after moving a CSG object drapes over it where it is now); dynamic and kinematic bodies are not included.

**Deterministic time API**: call `(*Cloth).SimulateTo(t time.Duration)` or `(*Built).SimulateTo(t)` to pose cloth at any time `t`. Simulation advances from rest in fixed steps of `1/rate` to `floor(t × rate)` steps. Requesting an earlier time than the current step count resets to rest and resimulates from step 0, requesting the same step count is a no-op, and monotonically increasing times reuse the current state. The resulting particle positions and rendered pixels depend only on the scene and `t`, never on call history.

**Deforming mesh upload**: each cloth owns an unshared `render3d.Mesh` with positions taken from its particles, area-weighted smooth vertex normals recomputed on every pose change, and UVs spanning `0..1`. When `SimulateTo` advances a cloth's revision, `Renderer.Prepare` / `PrepareScene` rewrites only that cloth's GPU vertex buffer in place (`render3d.GPUMesh.UpdateVertices`) without rebuilding or removing drawables, and refreshes its bounds for frustum culling and shadow-map fitting.

### HDR post target and color grading

The in-shader tone map applies only the environment's operator and exposure. To also apply `environment.adjustments` (`brightness`, `contrast`, `saturation`, `lut`, `lutStrength`), render through a `PostTarget`: `NewPostTarget(cx, dev, built, PostTargetOptions{Width, Height, SampleCount, TargetFormat, DepthFormat})` creates a linear `render3d.HDRTarget` (`gpu.FormatRGBA16Float`, falling back to `RGBA8Unorm`) with a depth texture, a `render3d.ToneMapPass` for `TargetFormat`, and uploads `Environment.LUTImage` as the LUT strip. Create the renderer with `LinearOutput: true` and the target's formats, record the scene into `RenderPassDesc(clear)`, and call `Resolve(pass)` in the pass that draws to the screen; it applies `Environment.ToneMap` (operator, exposure and every adjustment, with the LUT):

```go
post, err := scenemodel.NewPostTarget(cx, dev, built, scenemodel.PostTargetOptions{Width: w, Height: h})
r, err := scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
	ColorFormat:  post.ColorFormat(),
	DepthFormat:  post.DepthFormat(),
	LinearOutput: true,
})
// each frame
r.PrepareScene(cam)
r.RecordScene(frame, post.RenderPassDesc(r.ClearColor(core.RGB(0x000000))))
pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
post.Resolve(pass)
pass.End()
```

Under `LinearOutput`, `ClearColor` returns the linear `sky: color` color and `DrawSky` redraws it at full float precision, so the background goes through the same grade as the geometry. The scene pass stores its depth, so later passes can sample `DepthTexture()` (multisampled when `SampleCount` is above 1). `RenderPassDesc` and `Resolve` allocate nothing in steady state, and `Resize` follows the view's size. Without adjustments, the result stays within 2/255 per channel of the in-shader tone map for every operator, sky and fog. The editor viewport and a plain `Renderer` keep the in-shader tone map.

`Environment.RequiresToneMapPass()` reports whether the built environment carries adjustments, a LUT, bloom or auto exposure that only this path applies; a render loop can use it to draw through a `PostTarget` only when the scene needs one. `RenderImage` takes this path when it returns true (that is, when the scene sets `environment.adjustments`, `environment.glow` or an enabled `environment.autoExposure`), or always with `RenderImageOptions.HDR`; it refuses unlit shading and an MSAA count the HDR target cannot match rather than render ungraded. `environment.glow`, `environment.autoExposure`, `environment.ssao`, `environment.ssr` and a camera's depth of field are wired too (see below), and `environment.lens` resolves into `Environment.Lens` with `Environment.LensChain(frame)` returning a `*postfx.Chain` and uniforms for the caller to apply via `postfx.View`, `postfx.Over`/`postfx.OverScreen`, or `Chain.Reference` ([scene3d](scene3d.md#scene-environment-lens-effects)).

### Glow and bloom

`Build` resolves `environment.glow` into `Environment.Bloom` (`render3d.BloomConfig`) and `Environment.HasBloom`. Omitted `intensity`, `threshold` and `softKnee` fields (optional `*float32` pointers on `sceneformat.GlowDoc`) take `render3d.DefaultBloomConfig`'s values (`0.6`, `0.8`, `0.5`), while an explicit `0` is kept as written (explicit `intensity: 0` leaves `HasBloom` false). Omitted `radius` (`0`) keeps `DefaultBloomConfig().Radius` (`1.5`), positive integer values convert to `float32`, `halfRes` maps directly to `HalfRes`, and `BlurPasses` keeps its default (`2`). `Environment.ForQuality(preset)` turns `HasBloom` off when `preset.AllowBloom()` is false (false on `quality.Low` by default, true on `Medium` and `High`, or overridden via `quality.Preset.Bloom`).

When `Built.Environment.HasBloom` is set and `RendererOptions.LinearOutput` is false, `NewRenderer` compiles linear HDR scene and sky pipelines and allocates an internal `PostTarget` (`render3d.HDRTarget`, `render3d.BloomPass` with a second HDR target, and `render3d.ToneMapPass`). `RecordScene` draws the sky, opaque geometry, transparent geometry and local fog volumes into the HDR target (clearing to the linear `SkyColor`), runs `BloomPass` on the resolved HDR color, and tone-maps once with `Environment.ToneMap` into the caller's color attachment (its `ResolveTarget` when multisampled). Callers using `RecordScene` need no API changes; call `Renderer.Resize(width, height)` when the viewport size changes, and `Renderer.Close()` to release the HDR, bloom and tone-map resources. Callers driving a `PostTarget` directly call `PostTarget.ApplyBloom(enc, src)` before `ResolveTexture(pass, src)`. `RenderImage` runs bloom on its HDR path after optional SSR and depth of field and before tone mapping (and before `environment.screenEffects` and `environment.lens`); auxiliary shading modes (`ShadingDepth`, `ShadingNormal`, `ShadingObjectID`) and `ShadingUnlit` bypass bloom and tone mapping. Scenes without `glow` keep the single-pass in-shader path unchanged.

A material file's `emissive` color is sRGB and clamped to at most 1.0 per channel in linear light, so a plain `emissive` surface only blooms when `threshold <= 1`. HDR emission above 1.0 comes from `emissiveMap.strength > 1` or glTF `KHR_materials_emissive_strength`, which lets a higher `threshold` (such as `1.5`) bloom HDR light sources while leaving LDR surfaces unbloomed.

### Auto exposure

`Build` resolves `environment.autoExposure` into `Environment.AutoExposure` (`render3d.AutoExposure`: `MinEV`, `MaxEV`, `Speed`, `Scale`) and `Environment.HasAutoExposure`; `Environment.ForQuality(preset)` turns it off when `preset.AllowAutoExposure()` is false (on `quality.Low` by default). An enabled block makes `RequiresToneMapPass` true, and `NewPostTarget` then creates a `render3d.AutoExposurePass`. It measures the log-average luminance of the linear HDR color that goes into the tone map (after SSR, depth of field and bloom), sets the target exposure that brings it to middle gray times `scale`, clamped to `[minEV, maxEV]`, and `Resolve` / `ResolveTexture` multiply the environment's exposure by the adapted value before tone mapping and grading.

A caller driving a `PostTarget` records one of two calls on the color it resolves, after `ApplyBloom` and before the display pass:

- `PostTarget.ApplyAutoExposure(enc, src, dt)` moves the adapted exposure toward the frame's target over `dt` seconds, by `1 - exp(-dt * speed)` of the remaining distance, as `render3d.AutoExposure.AdaptEV` computes. The first call snaps to the target.
- `PostTarget.ConvergeAutoExposure(enc, src)` is the converged single-frame mode: it drops the history and sets the exposure to that frame's fully adapted target, so one frame gives a stable result. The next `ApplyAutoExposure` adapts from there.

Both do nothing when `HasAutoExposure` is false. `PostTarget.AutoExposure()` returns the pass, for reading the adapted EV with `ReadStateAsync` or seeding a scene cut with `ResetToEV`.

`RenderImage` and every `ImageRenderer` frame use the converged mode, so a frame's pixels do not depend on which frames were rendered before it. A `Region` render takes the full frame's exposure, which it meters with one extra full-frame render per frame, so tiles stitch as they do without auto exposure. A `Renderer` with `LinearOutput` false renders an auto exposure scene through its internal `PostTarget`, as it does for `glow`: a frame loop calls `Renderer.AdvanceAutoExposure(dt)` once per frame with the elapsed time, and a `RecordScene` with no time advanced converges. `RenderLinear` returns the color before the exposure is applied. Scenes without `autoExposure`, or with `enabled: false`, render exactly as before.

### Screen-space ambient occlusion (SSAO)

`environment.ssao` enables depth-based screen-space ambient occlusion in version 4 scenes, darkening only ambient light and probe/sky image-based lighting in corners and crevices while leaving direct lights unoccluded:

```yaml
environment:
  ambientIntensity: 1
  ssao:
    radius: 0.5
    intensity: 1.5
    samples: 12
```

- `radius`: world-space sampling hemisphere radius (finite and non-negative; `0` or omitted uses `render3d.DefaultSSAOConfig().Radius`, `0.6`).
- `intensity`: occlusion darkening strength in `[0, 4]` (finite; `0` or omitted uses `render3d.DefaultSSAOConfig().Intensity`, `1.2`).
- `samples`: hemisphere sample count per pixel (`0` or omitted uses `render3d.DefaultSSAOConfig().SampleCount`, `12`; any non-zero value must be in `[4, 16]`).

`Build` resolves `environment.ssao` into `Environment.SSAO` and `Environment.HasSSAO`, starting from `render3d.DefaultSSAOConfig()` and overriding non-zero `radius`, `intensity` and `samples`. `Environment.ForQuality(preset)` turns `HasSSAO` off whenever `preset.Effects` is false (such as `quality.DefaultPreset(quality.Low)`) and preserves it on `Medium` and `High`. At render time `Renderer` fills the active camera's projection matrix and clip planes in with `render3d.SSAOConfigFromCamera` semantics so perspective and orthographic cameras match the depth buffer.

`RenderImage` calls `Renderer.RecordDepthPrepass` automatically on both its direct path (with or without SSR) and its HDR path (composing cleanly with bloom, SSR, depth of field, lens and screen effects). Custom render loops (such as an editor viewport) opt in by calling `r.RecordDepthPrepass(enc)` after `PrepareScene` / `RecordShadows` and before beginning the main render pass:

```go
r.SetViewport(float32(w), float32(h))
r.PrepareScene(cam)
r.RecordShadows(enc)
if err := r.RecordDepthPrepass(enc); err != nil {
	return err
}
// begin main pass and call DrawSky / Draw
```

`RecordDepthPrepass` draws opaque geometry depth-only into a single-sampled `gpu.FormatDepth32Float` texture owned by the renderer (sized by `SetViewport`), honoring alpha-mask cutouts, alpha-hash dithering, visibility dissolve, face culling, mirrored winding and depth-write state across meshes, terrain, fur and foliage, runs `render3d.SSAOPass.ComputeAO`, and binds the blurred AO texture for the main pass. When `environment.ssao` is absent, disabled, in `ShadingUnlit` or auxiliary AOV modes (`ShadingDepth`, `ShadingNormal`, `ShadingObjectID`), or when a caller never calls `RecordDepthPrepass` for the frame, the renderer binds a 1×1 white fallback AO texture so output is byte-identical to rendering without SSAO.

### Depth of field

`Camera.DepthOfField(cam, pixelScale)` resolves a camera's `dof` into a `render3d.DepthOfFieldConfig` for `cam`, the `*scene3d.Camera` built from it with `SceneCamera`, whose projection supplies the clip planes and whether depth is orthographic. Omitted `focusDistance` and `focusRange` use 5 and 2. `maxBlur` is a radius in output pixels, multiplied by `pixelScale` for a target rendered at `pixelScale` times the output resolution (a value of 0 or less means 1). It returns false when the camera has no `dof` or `maxBlur` is 0. `Built.ActiveDepthOfField(aspect, pixelScale)` does the same for the active camera.

`RenderImage` applies the selected camera's depth of field, the one `CameraID` names or the active camera, on both its direct path and its HDR path, so a graded scene keeps its blur. The pass samples single-sampled depth, so `RenderImage` refuses an MSAA count above 1 when depth of field is on. A scene without `dof` renders exactly as before.

A caller that records its own scene pass, such as an editor viewport, renders the scene single-sampled into a color texture it can sample and a `gpu.FormatDepth32Float` depth texture the pass stores (`RendererOptions.DepthFormat` set to match), then calls `render3d.DepthOfFieldPass.Apply(dev, enc, color, depth, dst)` with the resolved config, or enables it on a `render3d.PostStack3D` with `EnableDoF`. With a `PostTarget`, create it with `DepthFormat: gpu.FormatDepth32Float`, apply the pass from `HDRTarget().ColorTexture()` and `DepthTexture()` into a texture in `ColorFormat()` of the same size, and tone-map that texture with `ResolveTexture(pass, texture)` in place of `Resolve`:

```go
dof, ok := built.ActiveDepthOfField(float32(w)/float32(h), 1)
// post was created with PostTargetOptions{..., DepthFormat: gpu.FormatDepth32Float}; blurred is a w x h render target in post.ColorFormat(); dofPass is a render3d.DepthOfFieldPass with ColorFormat and OutputFormat set to post.ColorFormat().
r.RecordScene(frame, post.RenderPassDesc(r.ClearColor(core.RGB(0x000000))))
src := post.HDRTarget().ColorTexture()
if ok {
	dofPass.SetConfig(dof)
	dofPass.Apply(dev, frame, src, post.DepthTexture(), blurred.Color)
	src = blurred.Color
}
pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
post.ResolveTexture(pass, src)
pass.End()
```

`RenderImageOptions.Region` renders only one rectangle of the `Width x Height` frame, in its pixels. `RenderImage` builds the camera for the full frame's aspect, sets `Projection.Region` to the rectangle divided by the frame size, and allocates the software target at the region's size, so only the region's pixels are rasterized; the returned image has bounds `image.Rect(0, 0, Region.Dx(), Region.Dy())`. Because the bounds are whole pixels, every sample lands where it does in the full frame, and LOD levels and shadows are chosen for the full frame, so a region matches the same rectangle of the full render within 1 per channel, with or without MSAA, and tiles stitch without seams. The zero rectangle renders the whole frame; any other rectangle must be non-empty and lie inside the frame, or `RenderImage` returns an error and renders nothing.

`RenderImageOptions.TransparentBackground` clears the frame to transparent black instead of the sky color and draws no sky, like Blender's Film > Transparent: pixels no geometry covers have alpha 0, opaque geometry has alpha 1 with the colors of the opaque render, and partly covered pixels have colors premultiplied by alpha, as `image.RGBA` defines. Alpha is kept through the tone map, depth of field, FXAA and `environment.screenEffects`, on the direct path and the HDR path; bloom can still add glow to pixels whose alpha is 0. It applies in every `Shading`, so the depth, normal and object ID passes lose their fixed backgrounds too.

`RenderImage` and `ImageRenderer` apply the scene's `environment.antialiasing`, which `RenderImageOptions.Antialiasing` overrides when it is not nil. `fxaa` runs `render3d.ApplyFXAA` with `render3d.DefaultFXAAOptions()` on the tone-mapped frame, before the screen effects, so the frame equals `ApplyFXAA` of the `none` render; the depth, normal and object ID passes skip it, FXAA leaves alpha unchanged, and with `Region` it clamps its samples at the region's edge, so the region's outermost pixels can differ from a full render. `msaa2x` and `msaa4x` render with 4 samples per pixel when `RenderImageOptions.MSAA` is 0, or with 1 when the scene needs a single-sampled target (`environment.ssr`, fog volumes, smoke domains or a camera with depth of field); an explicit `MSAA` wins. A scene without `antialiasing`, or with `none`, renders exactly as before.

`ImageRenderer.LastStats()` returns the `render3d.RenderStats` that `Renderer.PrepareScene` returned for the last frame: culled and visible items, draw calls, triangles and vertices. `ImageRenderer.RenderLinear(cam)` and `RenderSceneCameraLinear()` draw the frame `Render` and `RenderSceneCamera` draw and return a `*LinearImage` of the HDR path's linear color, read back after SSR, depth of field and bloom and before the tone map, color adjustments, LUT, FXAA and screen effects, at the HDR target's precision (16-bit half floats on the software device). Passing a pixel through `render3d.ApplyToneMap` with `Built.Environment.ToneMap` gives the RGBA8 frame within 1/255 for a scene without a LUT, FXAA or screen effects. The direct path draws display colors into an 8-bit target and has no linear frame, so these methods return an error there; set `RenderImageOptions.HDR` to take the HDR path.

`Environment.SSAO` and `HasSSAO` resolve `environment.ssao`: an `ssao` block turns SSAO on, starting from `render3d.DefaultSSAOConfig`, and `radius`, `intensity` and `samples` override the defaults when non-zero (0 or an omitted field keeps the default; omit the block to keep SSAO off). Quality presets with effects disabled turn it off. The renderer depth prepass integration is still a follow-up.

### Shadow settings

`RendererOptions.ShadowResolution` sets the width and height in texels of the directional shadow map and of each tile in the 2x2 spot shadow atlas (0 is `scenemodel.DefaultShadowResolution`, 512), and `RendererOptions.PointShadowResolution` those of each of a point shadow map's six faces (0 is `scenemodel.DefaultPointShadowResolution`, 256). A non-zero value must be a power of two in `[render3d.MinShadowResolution, render3d.MaxShadowResolution]` (16 to 8192), or `NewRenderer` returns an error. `RenderStats.TextureBytes` counts the maps at their real size (including all four tiles of the 2x2 spot shadow atlas).

Each frame the shadow maps follow up to `render3d.MaxShadowedSpotLights` (4) visible, enabled shadow-casting spot and area lights in document order, which share the spot shadow atlas (`Built.ShadowedSpotLights` lists the spots), the first visible shadow-casting directional light, and the first visible shadow-casting point light (`Built.ShadowLights`), reading each selected light's own `shadow` settings. Extra shadow-casting lights beyond those limits stay lit without shadows; `Built.ShadowDiagnostics()` returns structured diagnostics naming any dropped objects, `Renderer.ShadowInfo()` reports each kind's active `TileCount` and `Dropped` count, and `assetcheck` warns when a scene's shadow-casting spot and area lights together exceed `render3d.MaxShadowedSpotLights`. A zero or omitted field keeps the renderer's default:

| Field | Directional | Spot | Point |
| --- | --- | --- | --- |
| `bias` | Depth bias (default `render3d.DefaultShadowDepthBias`) | Depth bias | Depth bias |
| `normalBias` | Normal offset (default `render3d.DefaultShadowNormalBias`) | Normal offset | Normal offset |
| `opacity` | Shadow strength in `[0, 1]` (default 1) | Shadow strength in `[0, 1]` (default 1) | Shadow strength in `[0, 1]` (default 1) |
| `maxDistance` | Fits the map to the visible scene within `maxDistance` of the camera instead of the whole visible scene, or ends the last cascade there; nothing farther is shadowed | Not read | Not read |
| `cascades` | Splits the map into 1 to 4 cascades over the camera's view (see below) | Not read | Not read |
| `softness` | Spacing in texels between the 3x3 PCF taps, which widens the penumbra (default 1, see below) | Same, in spot tile texels | Same, in cube face texels |

Point and spot lights also apply `light.fade` against the active camera distance. `begin` and `length` use a smoothstep falloff, zero `length` cuts off at `begin`, and `shadow` controls when the local shadow fades while never exceeding the light fade.

Without `maxDistance` the directional map covers the bounds of every visible drawable, so one large object, such as a 100 m ground, makes every shadow texel large. Setting `maxDistance` to the range shadows should reach spends the map's texels on the box of that radius around the camera; the texel size is about `2 * sqrt(3) * maxDistance / ShadowResolution` while the scene fills that box.

`cascades` replaces the single directional map with a `render3d.CascadedShadowMap`: each cascade is a `ShadowResolution` tile of one depth atlas (1x1 for one cascade, 2x1 for two, 2x2 for three or four) fitted to one slice of the camera's view from its near plane out to `maxDistance`, or to the camera's far plane when `maxDistance` is 0, with `render3d.DefaultCSMConfig`'s split, blend and texel snapping, so the nearest slice gets the finest texels and shadow edges do not swim as the camera turns. Each cascade's depth range reaches toward the light far enough to hold every visible caster. The renderer reads `cascades` from the first shadow-casting directional light in document order when `NewRenderer` creates it, since the atlas's layout is fixed then; `bias`, `normalBias`, `opacity` and `maxDistance` still follow the light shadowing each frame. With cascades `ShadowInfo().Directional` reports `TileCount` as the cascade count, `Resolution` as one cascade's size, `AtlasWidth` and `AtlasHeight` as the atlas's, `Extent` and `TexelSize` from the nearest cascade, and each cascade's view depths and texel size in `Cascades`; `RenderStats.TextureBytes` counts the whole atlas. Fog volume light shafts sample only the single map, so they are unshadowed while the light is cascaded. Without a `normalBias`, a cascaded light's normal offset is at least 1.5 texels of the nearest cascade, since the cascades' depth pass has no slope-scaled bias.

`softness` spaces the nine taps of every shadow map's 3x3 PCF filter `softness` texels apart instead of one (`render3d.CSMConfig.PCFSpacing` for cascades), so a shadow edge blurs over about `2 * softness + 1` texels of its map: the same value gives a wider penumbra on a coarser map or a farther cascade. A value below 1 tightens the edge. Above 1 the light's depth and normal bias are multiplied by `softness`, and the single directional map's normal offset grows by the extra spacing, so the wider taps do not shadow the receiver itself. Above about 2 the nine taps can show as steps.

`scenemodel.DirectionalShadowRegion(bounds, eye, maxDistance)` returns that region and the caster padding without a device or `Prepare`, through the function the renderer itself calls, so a headless tool can report the directional map's width and texel size, the values `ShadowInfo` reports after a frame, from a built scene, a camera position and the shadow-casting directional light's `shadow.maxDistance`:

```go
bounds, _ := built.WorldBounds()
dir, _, _ := built.ShadowLights()
region, padding, ok := scenemodel.DirectionalShadowRegion(bounds, cam.Pos, maxDistance)
if ok && dir != nil {
	cfg := render3d.DefaultDirectionalShadowConfig()
	cfg.Resolution = scenemodel.DefaultShadowResolution // RendererOptions.ShadowResolution when set
	cfg.CasterPadding = padding
	if extent, err := cfg.FitExtent(dir.Direction, region); err == nil {
		fmt.Printf("shadow texel %.3f m\n", extent/float32(cfg.Resolution))
	}
}
```

### Spot light projector cookies

`Build` loads each spot light's `light.projector` path through the same `ImageResolver` / `KTX2Resolver` / `Assets` loader material textures use, storing the decoded `*Texture` on `Light.Projector` (shared across lights that name the same path). A missing or undecodable file fails `Build` with an error naming the layer, object and `light.projector` field (`sceneformat.FieldError` path `layers.<l>.objects.<o>.light.projector`).

`Renderer` uploads each distinct `Light.Projector` once as sRGB during `NewRenderer` and packs it into `ClusteredLightSystem`'s shared cookie atlas so repeated `PrepareScene` / `Draw` frames reuse the uploaded GPU texture and cached atlas tiles without re-uploading. Both the shadowed spot light (in `LightRig` slot 0, combining shadow visibility and cookie projection) and unshadowed clustered spot lights (on both storage-buffer and uniform-buffer fallback / `nsgotest.NoGPUCompute` profiles) sample their assigned cookie per light, while spots without `projector` multiply by 1. The atlas holds 8 cookies, so a frame whose visible spot lights use more than 8 distinct projector images makes `PrepareScene` return an error wrapping `render3d.ErrInvalidLight`. Set `RendererOptions.CookieTileSize` (0 defaults to `render3d.DefaultCookieTileSize`, 256) or pass `scenemodel.CookieTileSizeForQuality(preset)` (128 on `quality.Low`, 256 on `quality.Medium`, 512 on `quality.High`) to choose the atlas tile size; the lightmap pipelines' light buffer uses the same size. A scene without projector lights ignores the option and allocates no atlas beyond a 1×1 placeholder.

### Spawning and removing 3D objects at run time

`Renderer.Add(b *Built) (Handle, error)` registers a dynamically built object or prefab (from `BuildObject`, `BuildPrefab` or `Build`) with a running renderer, and `Renderer.Remove(h Handle)` removes it again:

```go
// Spawn a projectile prefab into the running world:
projNode := scene3d.NewNode("bolt_1")
projNode.Local.Pos = muzzlePos
_ = world.Root().AddChild(projNode)
projBuilt, err := scenemodel.BuildPrefab("prefabs/projectile.scene.yaml", projNode, assets)
if err != nil {
	return err
}
handle, err := r.Add(projBuilt)
if err != nil {
	world.Root().RemoveChild(projNode)
	return err
}

// Later, when the projectile hits or expires:
r.Remove(handle)
world.Root().RemoveChild(projNode)
```

- **Shared GPU resources with reference counting**: `Renderer` deduplicates meshes, textures, samplers and material bind groups across the initial `Built` and every dynamically added `Handle`, keyed by the same primitive, model path, material and texture keys `Build` uses. Spawning another instance of an already-resident model uploads no mesh or texture bytes; removing a handle immediately closes its per-part uniform buffers and bind groups, and frees any shared mesh, texture, sampler or material bind group once its last user is removed.
- **Non-blocking uploads with `render3d.Uploader`**: set `RendererOptions.Uploader` to stream newly seen meshes and textures across frames within the uploader's byte budget so spawning a large prefab does not stall a frame. `Add` returns immediately; `Handle.Ready()` becomes `true` once all required uploads finish via `Uploader.Step()` (and is already `true` immediately when no uploader is set or every resource is already resident). `Handle.Err()` reports any asynchronous upload failure, and `Remove` before completion cancels in-flight uploads that no other handle waits on.
- **Baked lightmaps and KTX2 textures**: an added `Built` whose parts carry baked lightmaps draws them through the same PBR lightmap pipelines as the initial scene; the handle owns its lightmap meshes, materials and textures and `Remove` closes them. KTX2 textures (`Texture.KTX2`) upload synchronously through `render3d.LoadKTX2` even when `RendererOptions.Uploader` is set, since the uploader streams decoded images only.
- **Safe handles and live stats**: `Remove` is safe and idempotent on zero, already-removed, foreign or closed-renderer handles. `Renderer.DrawableCount()` and `RenderStats` (`TotalItems`, `BufferBytes`, `TextureBytes`) reflect live drawables and resident GPU memory on every frame, with zero allocations in steady-state frames that do not add or remove objects.
### Rectangular area lights

A version 4 object `light` with `kind: area` defines a one-sided rectangular emitter centered on the object's origin in its local XY plane, emitting along local `-Z`:

- **`size: [width, height]`**: required, finite and positive width along local X and height along local Y in world units, multiplied by the absolute values of the object's world scale X and Y. Refused on `directional`, `point` and `spot` lights.
- **Intensity convention**: `intensity` uses the same total luminous quantity as a `point` light, spread over the rectangle (`radiance = intensity / area`), so a small area light seen from far away along its normal matches a point light of the same `intensity` multiplied by the emitter's cosine. `color`, `temperature`, `range` and `lightMask` work as for point lights.
- **Routing and current limits**: `Built.SceneLights()` and `Renderer` route area lights into the clustered `[]render3d.ClusterLight` slice (never `LightRig`), shaded on both the storage-buffer clustered path and the 16-light uniform fallback. Rectangle shape only; `innerCone` and `projector` are refused.
- **Shadows**: `shadows: true` renders the light's shadow into a tile of the spot shadow atlas, counted against the same four tiles as shadowed spot lights, and filters it with percentage-closer soft shadows, so the penumbra widens with `size` and with the occluder's distance from the receiver and tracks `lightbake.RenderCamera`'s path trace. The tile looks along the light's normal over twice `outerCone`, default 60° and at most just under 90°, so a receiver outside that cone is lit unshadowed; `outerCone` is refused on an area light without shadows. A surface facing away from the rectangle's center but toward its edge, and a thin occluder under a light many times its width, come out darker or more banded than the path trace. `bake: static` bakes an area light into lightmaps and removes it from real-time lighting like any static light, and `lightbake.RenderCamera` path-traces area lights; both cast soft shadows ([Path-traced camera renders](render3d.md#path-traced-camera-renders)).

### Light limits per target

`Renderer.PrepareScene` keeps directional lights and the first shadow-casting point and spot lights in the `render3d.LightRig` uniform block, and routes every other visible point, spot and area light through `render3d.ClusteredLightSystem`:

| Target / GPU profile | Directional | Shadow local (slot 0) | Additional local (point + spot + area) | Overflow behavior |
| --- | --- | --- | --- | --- |
| Metal (macOS / iOS), WebGPU, Vulkan, Direct3D 11, headless software renderer | 4 | 1 point + 1 spot | 512 visible per frame (64 per cluster cell) | Clustered frustum culling; excess dropped past 512 |
| WebGL 2, OpenGL ES 3.0, Linux GtkGLArea, `nsgotest.NoGPUCompute` | 4 | 1 point + 1 spot | 16 prioritized visible per frame | Frustum-culled and ranked by power, range and camera distance |
| Direct `Built.LightRig()` / `Built.LightRigNear(pos)` (non-clustered uniform rig) | 4 | 1 point + 1 spot | 16 point + 8 spot total (including slot 0; area lights require `SceneLights()`) | Keeps slot 0 shadow caster, then picks nearest to the camera |

## Exporting to GLB

`pkg/scenemodel` offers two deterministic binary glTF 2.0 (`.glb`) exporters: `ExportGLB` writes an asset with embedded PBR textures, glTF skins, cameras and sampled `LINEAR` animations (such as timeline cutscenes), with optional flattening and a skip report, and `EncodeGLB` writes every node of the scene hierarchy with cameras and sampled animations but without textures or skins.

### Skinned, mapped and animated assets (`ExportGLB`)

`scenemodel.ExportGLB(built, w, opts)` writes a built scene to `w` as a deterministic binary glTF 2.0 (`.glb`) asset using each `scene3d.Node`'s live transform, so exporting after `cutscene.TimelinePlayer.Seek` writes the posed scene rather than the authored defaults:

```go
var buf bytes.Buffer
var report scenemodel.ExportReport
if err := scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{Report: &report}); err != nil {
	return err
}
```

- **Nodes and hierarchy**: every visible, enabled node that draws geometry (and any ancestor or joint node needed to carry its transform or skin) is written in document order with its current local `translation`, `rotation` and `scale`. Hidden or disabled nodes (including hidden layers) are skipped by default, matching `Built.AppendDrawItems` (except joint nodes referenced by an exported skinned drawable, which are always retained so skins stay valid); set `ExportOptions.IncludeHidden` to include hidden drawables too. Set `ExportOptions.Flatten` to bake each drawable and joint node's world matrix into a single-level list of root nodes (returning an error wrapping `scene3d.ErrNotDecomposable` when a node has shear that cannot be represented as glTF TRS).
- **Geometry, skins and instancing**: primitives (`mesh`), CSG results, glTF models (including skinned models with live joint poses, and morph targets), envelope-skinned scene objects (`ObjectDoc.Skin`), and grid map instances are exported as triangle meshes with `POSITION`, `NORMAL`, `TEXCOORD_0`, indices, and optional `TEXCOORD_1` (the mesh's second UV set, such as a lightmap unwrap, written when the mesh also has a first one and otherwise reported as `texcoord_1`), `TANGENT`, `COLOR_0`, `JOINTS_0` (`UNSIGNED_BYTE` for up to 256 joints, `UNSIGNED_SHORT` above) and `WEIGHTS_0`. Each exported skin writes a glTF `skins` entry with `joints`, `inverseBindMatrices`, and an optional common `skeleton` root, and attaches `skin` to the referencing mesh node. An envelope-skinned object's vertices are already in world space, so its mesh node must not move them: when the object is an export root with no exported children, camera or animation channels, its node carries the mesh and skin with no `translation`, `rotation` or `scale`; otherwise its node keeps its transform, children, camera and animation channels without the mesh, and the mesh and skin go on an extra root node named `<object>_mesh` with no transform, listed right after the root the object is under. glTF 2.0 ignores a skinned mesh node's transform anyway, and this layout also places the mesh correctly in viewers that apply it and passes the Khronos validator's `NODE_SKINNED_MESH_NON_ROOT` and `NODE_SKINNED_MESH_LOCAL_TRANSFORMS` checks. A glTF model's skinned mesh node is written as a root node with no transform under its source name, so lookups by that name and re-import still find the mesh; when it has exported children or animation channels, those stay on a transform-only node named `<node>_transform` at its place in the hierarchy, which channels naming the source node also target. A drawable with morph targets writes each part's `Mesh` as its base geometry, an edit made after `Build` included, with each target's `POSITION` and `NORMAL` deltas as primitive `targets`, its current `Drawable.MorphWeights` as `mesh.weights`, and its target names as `mesh.extras.targetNames`, which Blender and three.js read. A delta accessor whose non-zero deltas cover fewer than a third of the vertices is written as a glTF sparse accessor, with no `bufferView` and the moved vertices listed by index (`UNSIGNED_SHORT`, or `UNSIGNED_INT` above 65,535 vertices), so face rigs whose targets each move a small region stay small, and a target that moves nothing is an accessor of zeros with neither; re-importing restores every delta exactly; one whose parts cannot share the same targets, or whose geometry a lightmap sidecar expanded, is written at its built shape and reported as `morph_targets`. Parts sharing a `MeshID` (and skinning/color attributes) share their binary vertex and index accessors, and drawables with the same parts, materials and morph weights share one glTF mesh. Only LOD level 0 is written unless `ExportOptions.LODs` is set, which writes each coarser level as a sibling of the node carrying the mesh, named after it with an `_LOD<n>` suffix and with the same transform and skin, so `Build` reads the chain back with its default thresholds; it is off by default because viewers that do not know the convention draw every level.
- **Materials and textures**: one glTF material is emitted per `MaterialID`, named after its `Material.Name` (for parts built in code), else its material file's path, else its source glTF material's name, else `material_<MaterialID>`, with a `.001`, `.002`, ... suffix on a name an earlier material already took, so names stay unique for engines and DCC tools that remap materials by name. Each carries `baseColorFactor`, `metallicFactor`, `roughnessFactor`, `emissiveFactor` (using `KHR_materials_emissive_strength` when any channel exceeds 1), `alphaMode`, `alphaCutoff` (for `render3d.AlphaMask`), `doubleSided`, `KHR_materials_unlit` for an unlit material, and `KHR_materials_transmission` (`transmissionFactor`, always written, and `transmissionTexture`) when `Material.Transmission` is above 0 or `TransmissionTexture` is set. Decoded `BaseColorTexture`, `MetallicRoughnessTexture`, `NormalTexture` (with `scale`), `OcclusionTexture` (with `strength`), `EmissiveTexture` and `TransmissionTexture` images (PNG or JPEG) are embedded as lossless, deduplicated PNGs (so a shared ORM map is embedded once and referenced by both `metallicRoughnessTexture` and `occlusionTexture`) with their samplers (filter, mipmap and wrap modes) and `KHR_texture_transform` when `Material.UVTransform` is non-identity. A `RoughnessTexture` without a `MetallicRoughnessTexture` is composed into a metallic-roughness PNG, its red channel as roughness in green and 255 in blue, so `metallicFactor` alone carries the metalness.
- **Animations (`ExportOptions.Animations`)**: sampled clips, such as those `cutscene.SampleGLTFAnimation` returns, are written as glTF animations with one shared time input and `LINEAR` `translation`, `rotation`, `scale` and `weights` channels on the exported nodes; a `weights` channel (`GLBPathWeights`, one slice of target weights per key) animates the mesh on its node, and one on a node without exported morph targets is reported as `animation_channel`. `EncodeGLB` writes no morph targets and leaves `weights` channels out. A clip that moves skin joints plays on the exported skin. An animated node is exported with its ancestors even when it draws nothing; a channel on a hidden or disabled node that is not a skin joint is left out and reported as `animation_channel`. A clip's `CameraNode` (such as `cutscene_camera`) is written once per name as an extra root node with its glTF camera, and a channel without a `Node` resolves its `NodeName` against those camera nodes, then `Built.Objects` IDs, then exported node names. Invalid clips (no or unordered times, sample counts that do not match, duplicate channels, unknown names) are errors, as in `EncodeGLB`. A clip's `Events` (`[]anim3d.ClipEvent`, such as footsteps and hit frames, in seconds from its start) are written sorted by time to the animation's `extras.nsgo_events`, where `anim3d.ClipFromGLTF` and `anim3d.LoadEventsFromGLTFExtras` read them; a clip without events writes no `extras`, an event needs a finite, non-negative time and a name, and a clip with events but no exported channels, which glTF cannot hold, reports them as `animation_events`. `EncodeGLB` writes events the same way. Animations cannot be combined with `Flatten`, because their channels hold local transforms.
- **Cameras (`ExportOptions.Cameras`)**: each visible, enabled entry in `Built.Cameras` is written as a perspective or orthographic glTF camera on its node, which is exported with its ancestors (or, with `Flatten`, as a root node with its world transform). Without the option, cameras are reported as skipped.
- **Determinism**: exporting the same `Built` and options twice produces byte-identical output with 4-byte-aligned GLB chunks and stable ordering. With `Animations` and `Cameras` unset, the output is the same as without them.
- **Reported omissions (`ExportReport.Skipped`)**: when `ExportOptions.Report` is non-nil, `ExportGLB` records counts of exported nodes, meshes, materials, textures, skins, cameras and animations alongside every intentionally omitted item in `Skipped`: KTX2-only textures (`ktx2_texture`), custom shader materials (`shader_material`), material UV transforms without an exported texture (`uv_transform`), coarser LODs without `ExportOptions.LODs` (`lod`), baked lightmaps (`lightmap`), second UV sets on meshes without a first (`texcoord_1`), morph targets that cannot be written (`morph_targets`), animation channels on hidden nodes and the source tracks each clip's `GLBAnimation.Skipped` lists (`animation_channel`), the events of a clip with no exported channels (`animation_events`), and out-of-scope scene objects (`camera` without `ExportOptions.Cameras`, `light`, `terrain`, `decal`, `fog_volume`, `particles3d`, `reflection_probe`, `light_probe_grid`).

A skinned, normal-mapped character, its camera and a cutscene clip export in one call:

```go
anim, err := cutscene.SampleGLTFAnimation(player, built, 30)
if err != nil {
	return err
}
err = scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{
	Animations: []scenemodel.GLBAnimation{anim},
	Cameras:    true,
})
```

### Whole scene hierarchies without textures (`EncodeGLB`)

`scenemodel.EncodeGLB(built, opts)` encodes every node of a built 3D scene into a deterministic binary glTF 2.0 (`.glb`) asset with cameras and optional sampled animations, but no textures or skins; use `ExportGLB` for an asset that needs them:

```go
glbBytes, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{
	Animations: []scenemodel.GLBAnimation{anim}, // optional, e.g. from cutscene.SampleGLTFAnimation
})
```

- **Nodes and hierarchy**: one glTF node is emitted per `scene3d.Node` reached from `Built.Layers` (layer nodes, scene objects named by object ID, and model sub-nodes named `<objectID>/<nodeName>`), preserving the node hierarchy and each node's current local `translation`, `rotation` and `scale`.
- **Geometry and materials**: binary `POSITION`, `NORMAL`, `TEXCOORD_0` (when present) and `uint32` triangle indices are written once per distinct `Part.MeshID`, and one PBR metallic-roughness material is emitted per distinct `Part.MaterialID` with `baseColorFactor`, `metallicFactor`, `roughnessFactor`, `emissiveFactor` (using `KHR_materials_emissive_strength` when any channel exceeds 1), `alphaMode`, `alphaCutoff` (for `render3d.AlphaMask`) and `doubleSided`. Embedding textures is out of scope for `EncodeGLB`.
- **Cameras**: each entry in `Built.Cameras` attaches a perspective or orthographic glTF camera to its node.
- **Animations**: `GLBExportOptions.Animations` embeds sampled `LINEAR` per-node TRS animations (for example from `cutscene.SampleGLTFAnimation`) alongside any synthetic camera node such as `cutscene_camera`.
- **Determinism**: encoding the same `Built` and options twice produces byte-identical output with 4-byte-aligned GLB chunks and fixed ordering.

For command-line export of a scene (and optional timeline cutscene), run `go tool game export glb <scene.yaml> [--cutscene <file.cutscene.yaml>] [--fps 30] -o <out.glb>`, which writes through `ExportGLB` with cameras and prints the skipped items ([CLI](cli.md#export)).
## Checking and moving

- `game check` reports a model, grid map or `particles3d.file` that is missing or does not load, a missing `label3d.font` or `sprite3d.texture`, a `modelNode` or `modelMesh` the model does not have, and a missing or undecodable `environment.sky.hdr` image, at the scene file and line that names it, including what an override of an instanced or inherited scene changes, at the override; a model's load error, a buffer or image a `.gltf` file names that is missing, or an invalid `meshLibrary` / unknown tile in a `.gridmap.yaml` file is reported against that asset file ([CLI](cli.md)).
- `game check` (and the editor's Problems panel) warns with file and line when a scene's unshadowed local lights (point, spot and area) exceed the 16-light fallback cap for targets without storage buffers, or when directional lights exceed 4, naming the dropped light count.
- `game mv`, `game index` and the editor's `MoveFile` treat `model`, `gridMap`, `particles3d.file`, `label3d.font`, `sprite3d.texture`, a grid map's `meshLibrary` and `environment.sky.hdr` as references: moving a model, grid map, 3D particle emitter, label font, sprite texture or HDR sky rewrites every scene, override, prefab and `.gridmap.yaml` file that names it, and moving a `.gltf` file's buffer or image rewrites the `.gltf` file, percent-encoding the new name as glTF requires ([Project File](project.md)).
- A `.fnt` or `.json` signed-distance-field font that a `label3d.font` names is read for its page images. Each BMFont page's `file` (in the text, XML or JSON form) is a reference relative to the font: `game check` reports a missing page at the font's line that names it, and `game mv` of the font or of a page rewrites the path in the font. An msdf-atlas-gen font names no page and reads the one named after it with `.png`, so `game check` reports that page missing against the font file, and `game mv` refuses to move the font or the page without the other; move their folder instead.

## Example

[Lantern 3D](https://github.com/nsgo-dev/game/tree/main/examples/lantern3d) loads its level from `assets/shrine.scene.yaml`, which names its glTF diorama (shipping its stone and cedar textures as UASTC KTX2 via `KHR_texture_basisu`), builds it with `Build`, animates two of the model's nodes through the `scene3d` nodes `Build` made for them and draws the parts with its own fog shader.

A model's import sidecar can record clip slices and material remaps beside the glTF file (`model.clips`, `model.materials`; see [File Formats](formats.md#import-settings-sidecar)); `Build` does not apply them yet, and an object's `material` still replaces every material of the model.

### Pipeline warm-up

`NewRenderer` compiles through the pipeline cache attached to the device, and attaches one with `render3d.AttachPipelineCache` when the device has none, so a second launch reads the compiled pipelines from `cx.CacheDir()/pipelines`. A cache the game attached first is kept and shared by every renderer on the device. Construct the renderer during loading so its built-in lit pipeline is compiled before the first frame. If a game switches to `ShadingUnlit`, set `RendererOptions.PrecompileUnlit` so `NewRenderer` creates that set too and `SetShading` compiles nothing during play. `PipelineCacheStats` reports the cache's hits, misses and compilations.

### Procedural sky

When `environment.sky.kind` is `procedural`, `Build` bakes a linear HDR cubemap on the CPU via `render3d.ProceduralSkyHDRCubemap` after walking the scene's objects and lights, at `radianceSize` pixels per face (`128` when omitted). The sky blends from `horizon` (default `"#a8b8c7"`) toward `top` (default `"#3d6194"`) above the horizon and toward `ground` (default `"#2b2b2e"`) below it along `horizonCurve` (default `0.15`), rotated by `rotation` (radians in fixed-axis order `Rz * Ry * Rx`). When `sunDiskScale > 0`, an additive HDR sun disk (angular radius `1.5° * sunDiskScale` clamped to `pi`, clipped at the horizon, linear color including `temperature` multiplied by intensity) is baked toward `-SunDir`, opposite the first visible directional light's world `-Z` at build time; moving that light later (for example from a timeline) does not re-bake the sky, and `sunDiskScale: 0` or no visible directional light draws no disk. Like `gradient`, `iblIntensity` stays `0` unless explicitly set, in which case `Build` computes spherical-harmonic irradiance and prefiltered specular IBL from the baked cubemap (capped at `128` pixels per face when `radianceSize > 128`).

### Screen-space reflections

`scenemodel` draws a scene's `environment.ssr` settings (`enabled`, `maxSteps`, `fadeIn`, `fadeOut`, `depthTolerance`, `roughnessCutoff`) through `Renderer.RecordPost(target, color, depth, dst)`. When `Renderer.HasSSR()` is true (`Built.Environment.HasSSR` is enabled, including after `Environment.ForQuality`, and shading is `ShadingLit`), `RecordPost` runs two passes:

1. A depth-tested view-space normal and roughness pass (`DepthLoadOp: gpu.LoadLoad`, `DepthStoreOp: gpu.StoreStore`, `DepthCompare: gpu.CompareLessEqual`, `DepthWrite: false`) over the opaque draw items into an internal `FormatRGBA8Unorm` target (RGB = `n * 0.5 + 0.5`, A = `roughness` multiplied by `roughnessMap` or `ormMap` G when present). Transparent items are excluded, and uncovered pixels clear to roughness 1.0 so they never reflect.
2. `render3d.SSRPass.ApplyWithNormals`, configured from `Built.Environment.SSR` and the prepared camera's projection matrix and clip planes, writing the reflected frame into `dst` (or the swapchain when `dst` is nil).

The normal+roughness target, pipelines and `SSRPass` are created lazily on the first `RecordPost` call, resized automatically when `color` and `depth` change dimensions, perform zero steady-state heap allocations per frame, run under both full and `nsgotest.NoGPUCompute` profiles, and are released by `Renderer.Close`. When `HasSSR()` is false (for example `ssr.enabled: false`, `ShadingUnlit`, or after `Environment.ForQuality(quality.DefaultPreset(quality.Low))`), `RecordPost` skips the normal+roughness and SSR passes and copies `color` into `dst` unchanged when they differ.

```go
// Single-sampled offscreen sceneRT (DepthStoreOp: gpu.StoreStore):
r.PrepareScene(cam)
if r.HasSSR() {
	r.RecordScene(frame, sceneRTDesc)
	if err := r.RecordPost(frame, sceneRT.Color, sceneRT.Depth, nil); err != nil {
		return err
	}
} else {
	r.RecordScene(frame, swapchainDesc)
}
```

Both `scenemodel.RenderImage` and the editor 3D viewport run this step automatically whenever `HasSSR()` is true.

Constraints:

- **Single-sampled only (no MSAA)**: `SSRPass` samples single-sampled color and depth textures. `NewRenderer` returns an error when `Built.Environment.HasSSR` is true and `RendererOptions.SampleCount > 1`, and `RenderImage` returns an error when `environment.ssr` is enabled with `RenderImageOptions.MSAA > 1`.
- **Color space**: on the default direct path (`RendererOptions.LinearOutput: false`, including `RenderImage` without `HDR` or `environment.adjustments` and the editor 3D viewport), the lit shader tone-maps and sRGB-encodes in the fragment stage, so SSR blends display-encoded colors. When rendering through `PostTarget` with `RendererOptions.LinearOutput: true` (and in `RenderImage` with `HDR: true` or `environment.adjustments`), `RecordPost` runs in linear HDR space before `PostTarget.ResolveTexture` tone-maps and grades the frame.

## 3D physics

`BuildPhysics(b *Built, settings *sceneformat.PhysicsSettings, resolver sceneformat.AssetResolver) (*Physics, error)` turns the `body3d`, `collider3d`, `trigger3d`, and `joint3d` components of a built 3D scene—together with every `Built.CSGColliders` entry (preserving its layer and mask) and terrain `heightfield` colliders—into a running [`physics3d.World`](physics3d.md) without building a 2D `sceneformat.BuiltScene`. Active 3D joints are built in deterministic document order and exposed through `Physics.Joints` (pruned when breakable joints snap and restored alongside world checkpoints by `SeekTo`). Pass `gameProject.PhysicsSettings()` for `game.yaml` 3D gravity, solver iterations, named collision layers, and optional `FixedStep` (defaulting to `DefaultPhysicsStep`, 1/60 s). When `resolver` is nil, `BuildPhysics` reuses terrains already built in `b` and the `ModelResolver` retained from `Build` (`Assets` resolves glTF models, `*.terrain.yaml` heightmaps, and `*.physics.yaml` physics materials).

```go
phys, err := scenemodel.BuildPhysics(built, gameProject.PhysicsSettings(), nil)
if err != nil {
	return err
}
phys.BeforeStep = func(t time.Duration) {
	timeline.Seek(t) // poses animated kinematic nodes before each fixed step
}

// Forward play:
phys.Step(dt)

// Or deterministic timeline seeking (forward, reverse, or random frame order):
if err := phys.SeekTo(frameTime); err != nil {
	return err
}
```

- **Live pose sync**: `Step` and `SeekTo` write every dynamic and kinematic body's world pose back into its `Built.Objects[id].Local` transform (converted into parent-local space, preserving local scale) and its `ObjectDoc` fields, so `Renderer` draws the updated poses on the next `PrepareScene` without rebuilding.
- **Animated kinematic bodies (`BeforeStep`)**: when `BeforeStep` is set, it runs with the step's target simulation time before every fixed step—including every step replayed by `SeekTo`. Each kinematic body's pose and velocity are then sampled from its `scene3d.Node`, so animated doors and paddles push dynamic bodies identically regardless of frame render order.
- **Deterministic seeking (`SeekTo`)**: `SeekTo(t)` advances in fixed steps of `PhysicsSettings.FixedStep` (default 1/60 s) from the state captured at build time, caching `physics3d.World.Save` checkpoints at `t = 0` and every 60 steps and restoring the nearest earlier checkpoint when seeking backward. Rendering frames in forward, reverse, or random order produces bit-identical node transforms that match stepping forward with `Step`.

`Built.CSGColliders` holds each `csg: {collision: true}` object's collider in world space, baked at the pose its node had when `Build` finished; `Build` also keeps the collision mesh in the node's local space. After a CSG node or one of its ancestors moves (a timeline track, `SeekTime`, user code or a parent), `Built.RefreshCSGColliders()` rebakes the entries whose world transform changed and returns their IDs; an entry whose node has not moved keeps its pointer, and a rebaked entry is a new collider with the old one's tag, layer, mask, friction and restitution, so a world that already holds the old one is not changed under it. `BuildPhysics`, `Built.AddCSGCollidersToWorld` and the cutscene ragdoll track call it before they read the map, so a world they build collides with each CSG object where it is at that moment, as they place `collider3d` statics. The colliders are static triangle meshes: a CSG object that moves while a world runs, such as one under a kinematic body or an animated parent, still collides where it was when that world was built, so build the world again or give the moving part a `collider3d` with a kinematic `body3d`.

### Camera lens fields

Perspective scene cameras may set `focalLength` in millimetres instead of `fov`. Optional `sensorWidth` and `sensorHeight` default to 36 and 24, and `sensorFit` accepts `auto`, `horizontal` or `vertical` (default `auto`). `auto` applies `sensorWidth` to the larger viewport dimension (horizontal fit when `aspect >= 1`, vertical fit using `sensorWidth` when `aspect < 1`), matching Blender's sensor-fit rule. Sensor fields require `focalLength`, `fov` cannot be combined with `focalLength`, and none of them are valid on orthographic cameras. `Camera.SceneCamera(aspect)` and `Built.ActiveCamera(aspect)` resolve the lens to the vertical field of view for the supplied aspect ratio.

### Scene screen effects

A version 4 scene may list `environment.screenEffects`. The first supported effect is `vignette`, which runs after tone mapping and sRGB encoding when `RenderImage` and `ImageRenderer` copy the frame (except for auxiliary depth, normal and object-ID passes), on both the LDR path and the HDR path a scene with `environment.adjustments` or `RenderImageOptions.HDR` takes. Its `uniforms` use `strength`, `radius`, `softness` and CSS `color`. A game that drives `Renderer` itself calls `Renderer.ApplyScreenEffects` (or `Built.ApplyScreenEffects`) on the frame it reads back. That frame must be display-referred: the sRGB target the renderer drew into, or the target `PostTarget.Resolve` wrote; the linear color of a `LinearOutput` renderer is not. It composes with `environment.lens` (`Environment.LensChain`) when a scene sets both.
