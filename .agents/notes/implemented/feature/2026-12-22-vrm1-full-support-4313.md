# Agent Note: Complete VRM 1.0 (`VRMC_vrm`) avatar support and full MToon 1.0 rendering

Status: implemented

## Problem

Prior VRM 1.0 work covered `VRMC_springBone` secondary motion and a core subset of `VRMC_materials_mtoon` ([import `VRMC_materials_mtoon`](2026-12-14-gltf-vrmc-mtoon-3904.md)), but VRM 1.0 `.vrm` avatar files could not be used end-to-end as interactive characters (#4313). `pkg/gltf` rejected `VRMC_vrm` in `extensionsRequired`, did not parse VRM 1.0 metadata, humanoid bone mappings, expressions, look-at curves, or first-person mesh annotations, and ignored MToon shade/shift/rim multiply textures, matcap, GI equalization, render queue offsets, and UV animation. Neither `pkg/anim3d` nor `pkg/scenemodel` provided runtime humanoid retargeting maps, expression evaluation with VRM 1.0 override semantics, eye look-at, or first-person visibility toggling.

## Decision

Implement complete VRM 1.0 (`specVersion: "1.0"`) avatar support across four layers while preserving backward compatibility for existing glTF, PBR, and toon workflows:

1. **`pkg/gltf` parsing and strict validation (`vrm.go`, `material_mtoon.go`, `gltf.go`)**:
   - Accept `VRMC_vrm` (`ExtVRMCVRM`, `specVersion: "1.0"`) in `extensionsUsed` and `extensionsRequired`, dispatch `.vrm` files as GLB alongside `.glb` in `LoadFSWithOptions` (and therefore `LoadModelFS`), and populate `Document.VRM` (`*VRM1`) with `Meta`, `Humanoid`, `Expressions`, `LookAt`, and `FirstPerson`.
   - Validate all spec constraints at load time: exact `specVersion == "1.0"`, required `meta` (`name`, non-empty `authors`, non-empty `licenseUrl`) and non-empty `humanoid.humanBones` (every supplied bone is validated against the 55-bone VRM 1.0 enum with unique in-bounds nodes, while partial bone subsets are accepted for minimal avatars), standard 18 preset expression names (rejecting custom expression names that collide with presets), enum values, in-bounds node/material/image/morph-target indices, finite floats, and explicit map/array entry caps against DoS inputs.
   - Extend `gltf.MToon` to parse and validate every remaining `VRMC_materials_mtoon` 1.0 field: `ShadeMultiplyTexture`, `ShadingShiftTexture` (`TextureRef` + `Scale`), `GIEqualizationFactor`, `MatcapFactor`, `MatcapTexture`, `RimMultiplyTexture`, `RimLightingMixFactor`, `OutlineLightingMixFactor`, `RenderQueueOffsetNumber` (`[-9, 9]`), `UVAnimationMaskTexture`, and UV scroll/rotation speed factors.

2. **Headless runtime math in `pkg/anim3d` (`vrm.go`)**:
   - `BoneMapFromVRM(doc)` maps `VRMC_vrm.humanoid.humanBones` directly into a `ProfileHumanoid` `BoneMap` (falling back from `upperChest` to `Chest` when `chest` is omitted) so VRM avatars retarget BVH/glTF clips directly through `anim3d.Retarget`.
   - `VRMExpressionState` evaluates preset and custom expressions with VRM 1.0 `isBinary` thresholding (`>= 0.5 -> 1`), `overrideBlink` / `overrideLookAt` / `overrideMouth` (`block` and `blend` suppression), additive morph-target weights, material color binds, and texture transform binds without GPU dependencies.
   - `VRMLookAtEvaluator` converts world-space gaze targets relative to the head bone's `OffsetFromHeadBone` into head-local yaw/pitch (`+Z` forward, `+Y` up, `+X` avatar left), evaluates asymmetric inner/outer horizontal and up/down vertical range curves, and produces eye delta quaternions (`type: "bone"`) or `look*` expression weights (`type: "expression"`).

3. **Full MToon 1.0 shading in `pkg/render3d` and `pkg/scenemodel`**:
   - Extend `render3d.ToonMaterial`, `ToonWGSL`, `ToonOutlineWGSL`, `EvaluateToon`, and `ToonRenderer` with shade multiply, shading shift, matcap, rim multiply, `RimLightingMixFactor`, `OutlineLightingMixFactor`, GI equalization, stable `RenderQueueOffset` sorting, and deterministic blue-channel-masked UV animation while preserving existing `ToonUniform` offsets and zero-value defaults.
   - In `pkg/scenemodel`, carry the comparable MToon fields on `ToonShading` and `Material.RenderQueueOffset`, wire `OutlineLightingMix` and runtime `OutlineColor` uniform sync into `outline.go`/`renderer.go`, and add a lazy extended MToon pipeline in `toon.go` (`mtoonShaderWGSL`, `mtoonPartGPU`) activated only for parts using the extended MToon maps/parameters. Pack all five optional MToon maps (`shade`, `shift`, `matcap`, `rim`, `uvMask`) into a refcounted shared `FormatRGBA8Unorm` `texture_2d_array<f32>` (`mtoonMapCache`, applying sRGB-to-linear decoding in-shader for color layers, exact linear sampling for shift/mask layers, and `fract()` wrapping for UV mask / animated UVs) so the bind group stays compact across WebGL 2 / GLES 3.0 texture-unit limits and releases all GPU resources cleanly in `releasePart`. Sort opaque and blended draw lists stably by `RenderQueueOffset` while preserving depth-test-off and back-to-front ordering.

4. **Non-mutating scene controller in `pkg/scenemodel/vrm.go` (`VRMController`)**:
   - `NewVRMController(model)` snapshots baseline material factors, morph weights, eye rotations, and drawable visibility at construction and drives expressions, look-at, first-person mesh annotations (`auto` detecting head-subtree and head-skinned meshes, `both`, `thirdPersonOnly`, `firstPersonOnly`), and MToon `UVAnimationTime` onto live `*scenemodel.Model` instances without mutating the shared `*gltf.Document`.

## Alternatives considered

- **Extending the base `scenemodel` toon shader unconditionally with five extra texture bindings**: would increase bind group texture count and shader size for every non-VRM cel-shaded scene, risking NSGo's 64 KiB WGSL source limit and WebGL 2 texture-unit budgets. Keeping the extended MToon shader lazy and packing the five maps into one `texture_2d_array<f32>` avoids any cost on standard toon/PBR scenes.
- **Storing per-part MToon GPU handles directly on `scenemodel.Part`**: touches shared model-instance structs and risks coupling non-renderer code to GPU lifetimes. Keeping `mtoonParts map[*Part]*mtoonPartGPU` owned by `Renderer` keeps `Part` renderer-agnostic and centralizes cleanup in `Renderer.Close`.
- **Applying VRM expressions by mutating `*gltf.Document` materials or rebuilding `Model`**: breaks shared document immutability when multiple avatar instances share one loaded `.vrm` file. Snapshotting live `Part.Material` and `Drawable` baselines inside `VRMController` keeps multiple instances independent.

## Consequences

- `.vrm` 1.0 avatars load through `gltf.LoadFS`/`gltf.LoadModelFS` with validated metadata, humanoid retargeting (`anim3d.BoneMapFromVRM`), expressions, look-at, first-person visibility (`scenemodel.VRMController`), and full MToon 1.0 rendering in both `render3d.ToonRenderer` and `scenemodel.Renderer`.
- Existing glTF, PBR, and non-extended toon pipelines remain unchanged in layout, defaults, and compile-time cost; all 8 `mtoonShaderWGSL` variants compile lazily on demand.
- Testing: `pkg/gltf/vrm_test.go` (including `FuzzLoadVRM`) and `pkg/gltf/material_mtoon_test.go` cover parsing, `.vrm` loading, and adversarial validation; `pkg/anim3d/vrm_test.go` covers retargeting, expression overrides, and bone/expression look-at; `pkg/render3d/toon_vrm_test.go` and `pkg/scenemodel/vrm_test.go` verify headless GPU pixel rendering for every new MToon map/animation and end-to-end `VRMController` behavior.
