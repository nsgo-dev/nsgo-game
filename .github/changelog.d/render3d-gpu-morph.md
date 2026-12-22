### Added

- `render3d`, `scenemodel`: GPU vertex-shader morph target delta tables (`GPUMorphTable`) with `FormatRGBA32Float` 2D textures (Vulkan and the software device; other backends return `gpu.ErrUnsupported` and keep the CPU `GPUMorphMesh`) and dynamic-offset active-weight uniform rings, combined GPU morph+skinning pipelines and shadow casters (`GPUMorphSkinGroup`, `scenemodel.PartGPUMorphSkin`), and single-draw instanced per-instance morph weights (`InstancedMorphMesh`) (#4293).
