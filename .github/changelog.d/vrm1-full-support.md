### Added

- `pkg/gltf`: parse and validate VRM 1.0 `VRMC_vrm` (`specVersion: "1.0"`) metadata, humanoid bone map, preset/custom expressions, look-at, and first-person annotations, dispatch `.vrm` files as GLB in `LoadFS` / `LoadModelFS`, and parse all remaining `VRMC_materials_mtoon` properties (#4313).
- `pkg/anim3d`: add `BoneMapFromVRM` for humanoid animation retargeting, `VRMExpressionState` (with `isBinary` and `overrideBlink`/`overrideLookAt`/`overrideMouth` rules), and `VRMLookAtEvaluator` for bone and expression gaze modes (#4313).
- `pkg/render3d`, `pkg/scenemodel`: wire full MToon 1.0 rendering (`shadeMultiplyTexture`, `shadingShiftTexture`, `matcapTexture`/`matcapFactor`, `rimMultiplyTexture`, `giEqualizationFactor`, `renderQueueOffsetNumber`, and UV animation) and add `scenemodel.VRMController` to drive VRM 1.0 expressions, look-at, first-person visibility, and UV animation at runtime (#4313).
