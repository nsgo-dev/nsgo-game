### Added

- `render3d,scenemodel`: add scalable GPU skeletal skinning via 2D `FormatRGBA32Float` `GPUBoneTexture` (lifting the 128-joint limit up to 4,096 joints), full-parity `GPUFullSkinnedMesh` / `GPUScalableSkinDraw` / `GPUScalableSkinEnv` pipelines (simultaneous PBR, shadows, fog, IBL, skinned normal-map tangents, vertex colors, and shadow casters without Group 3 collision), single-draw `InstancedSkinnedMesh` character crowds, and default GPU skinning in `scenemodel.Renderer` with zero per-frame full vertex-buffer re-uploads (#4292).
