# Agent Note: material files gain a toon ramp, toon rim shape, layer maps, per-map repeat, and import-settings material remaps

Status: implemented

## Problem

Material files could not express several things the renderer or the import pipeline already modelled (#4233). The toon block had only a white rim of fixed shape and quantised bands, while `render3d.ToonMaterial` already takes a ramp texture and a rim colour, threshold, and smoothness. The clearcoat, transmission, and sheen layers took scalars only, even though `scenemodel.Material` carries `ClearcoatTexture`, `ClearcoatRoughnessTexture`, `TransmissionTexture`, `SheenColorTexture`, and `SheenRoughnessTexture` for glTF models and the renderer samples them. Every map shared the material's single `repeat`. Import settings recorded `model.materials`, and `Parse` checked it, but `scenemodel` never applied it, so remapping a glTF material meant overriding the whole model from the scene.

## Decision

- `resource.ToonSettings` gains `Ramp` (a texture path), `RimColor` (a CSS colour), `RimThreshold` (0 to 1, default `DefaultToonRimThreshold` 0.65), and `RimSmoothness` (0 to 0.5, default `DefaultToonRimSmoothness` 0.04). The defaults reproduce the old fixed `smoothstep(0.61, 0.69)` rim edge, so existing files draw unchanged.
- The material-file rim colour lands in `scenemodel.ToonShading.CelRimColor`, not `RimColor`. `RimColor` is VRM MToon's parametric rim colour, and setting it switches a part to the extended MToon pipeline and its Fresnel-power rim. The cel rim keeps its smoothstep shape and only changes colour and edge.
- The toon shader's parameters had filled every free slot of the 224-byte `PBRDrawUniform`, so every non-transmissive part gets a 256-byte draw buffer (`sceneToonDrawUniformSize`) with two extra vec4s, `toon_rim` (colour and threshold) and `toon_ext` (smoothness and ramp flag). The pipeline is chosen each frame from the live material, so a part whose material turns toon after it was registered must still bind the extension the toon shader reads. Transmissive parts were already 256 bytes. `partDrawBindingSize` binds 256 bytes of any buffer that large and 224 bytes of the fur and foliage buffers. The toon and extended MToon shaders both extend their copy of the struct by string replacement (`toonShaderPreludeWGSL`) and share the cel rim (`sm_toon_rim`) and ramp flag.
- The ramp goes in the material's metallic-roughness slot, which toon shading does not read. It is uploaded as sRGB with a clamp sampler and no mips. U is `clamp(N·L, 0, 1)` times the light's filtered shadow step, matching `render3d.ToonMaterial`. A face-shadow map still chooses the column on a face, and smoothness still softens the shadow edge. Bands, threshold, and shadow colour are ignored while a ramp is set.
- `Material` gains `clearcoatMap`, `clearcoatRoughnessMap`, and `transmissionMap`, and `sheen` gains `colorMap` and `roughnessMap`. They map onto the existing `scenemodel.Material` textures, with the glTF channel meanings. `validateLayerMap` refuses `scale` and `strength` on them, because no layer has a meaning for either.
- `TextureMap.repeat` replaces the material's `repeat` for that map. `mapSampler` applies it through the sampler's address modes. Clearcoat maps are packed into one texture array that shares the first map's sampler, and so are the sheen maps, so the first map present in each group decides its group. The resource docs say so.
- `gltfObject.sidecarMaterial` loads the model's import settings. When the glTF material's name is in `model.materials`, `gltfMaterial` returns the mapped material file. A mapped name that matches no material of the model fails the build, so a typo surfaces instead of silently doing nothing. Terrain foliage passes its mesh path through `sidecarModel`, so foliage models get the same remaps. An object's own `material` still replaces everything, as before.
- The editor's material clone, the thumbnail cache's dependency list, `sceneformat`'s scene dependencies, `sceneformat`'s local material hot-reload merge, and `assetcheck`'s missing-texture check cover the new fields.

## Alternatives considered

- **A per-map `uv` override as well as `repeat`**: `scenemodel.Material.SlotUVs` (#4836) now holds per-slot UV transforms for glTF materials, but only the surface-map pipeline reads them. The toon, transmissive and lightmapped paths bake or drop them, and the clearcoat, sheen and transmission maps this note adds have no slot. Mapping a material file's per-map `uv` onto `SlotUVs` is a change of its own, so this note leaves it out.
- **An anisotropy texture**: the renderer's only anisotropy map is `scenemodel.Material.AnisotropyFlowMap`, a direction-only RG flow map drawn through the surface-map pipeline, while glTF's `anisotropyTexture` also carries strength in blue and the toon and transmissive paths skip surface maps. A material-file field needs that mapping decided first, so this note leaves it out.
- **A colour on the PBR `rim` block**: the PBR rim lobe takes a tint scalar inside `render3d`'s shared lobe function. A colour changes that function's signature in every lit shader. The issue's own follow-up asks for the toon rim, which this note covers.
- **Packing the rim and ramp into the existing 224-byte uniform**: the free lanes were already shared by bands, rim strength, edge, shadow colour, specular, and face shadow, so a colour and two more scalars would not fit without losing precision.

## Consequences

- A material file can now give a toon surface an authored light ramp and a coloured, shaped rim, vary clearcoat, transmission, and sheen across the surface, and tile one map differently from the others.
- A model's import sidecar now changes how the model draws. A misspelt `model.materials` name that was accepted before now fails `Build`.
- Every non-transmissive part uses 32 more bytes of draw-uniform memory.
- Per-map repeat collapses inside the packed clearcoat and sheen groups.
- Import settings and the material files they map are not yet tracked as scene dependencies or thumbnail dependencies, and the editor has no controls for the new fields.

## Verification

- `go tool nsgo test ./pkg/scenemodel/ -- -timeout=40m` passes, with these cases among the results:
  - `TestToonRampShadesEachNDotLThroughRamp`: with a four-texel nearest-filtered ramp and no ambient light, every lit sphere pixel is one of the ramp colours, and each colour covers at least 50 pixels.
  - `TestToonRimColorAndShape`: a red `rimColor` adds only to the red channel, and a lower `rimThreshold` widens the rim.
  - `TestClearcoatMapFromMaterialFile`: a white `clearcoatMap` keeps the coat highlight, and a black one halves it.
  - `TestImportSettingsMaterialsReplaceNamedGLTFMaterials`: mapped Skin and Cloth are replaced, unmapped Metal is kept, and a misspelt name fails the build.
  - `TestToonRimDefaultsKeepTheFixedEdge`: the unset rim keeps the old edge, and the existing toon goldens are unchanged.
- `TestToonShaderDeclaresDrawExtension` compiles every toon and extended MToon variant with the extension, and `TestToonDrawExtEncoding` checks that every non-transmissive draw buffer carries it.
- `go tool nsgo test ./pkg/resource/ ./pkg/importsettings/ ./pkg/editor/ ./pkg/editor/thumbcache/ ./pkg/tooling/assetcheck/ ./pkg/sceneformat/ ./pkg/jsonschema/...` covers the round trip and refusals of the new fields, clone deep copies, `TestCheckToonRampAndLayerMaps`, `TestDependenciesTilemapBackedScenes` (ramp and layer maps as image dependencies), `TestLocalMaterialHotReloadMergesToonRimRampAndLayerMaps`, and the published schemas regenerated with `go run ./tools/gameschema`.
- `go tool nsgo check` passes.
