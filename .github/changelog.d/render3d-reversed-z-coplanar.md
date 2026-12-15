### Added

- `game/math3d`, `game/scene3d`: reversed-Z [1, 0] depth projection matrices (`PerspectiveReversedZO`, `PerspectiveOffCenterReversedZO`, `OrthoReversedZO`) and `scene3d.Projection.ReversedZ` (`PerspectiveReversedProjection`, `OrthographicReversedProjection`, `WithReversedZ`) (#4022).
- `game/gltf`: `Material.DepthLayer()` to read optional `extras.depthLayer` / `extras.depth_layer` coplanar layering offsets (#4022).
- `game/render3d`: reversed-Z pipeline & post-processing support (`DepthCompare`, `DepthCompareEqual`, `ClearDepth`, `DepthStencilState`, `DepthStencilEqualState`, `DepthHelpersWGSL`, `OcclusionBuffer.ReversedZ`, ULP-scaled `DepthLayerWGSL` / `ApplyDepthLayer`, `PostStack3D` SSAO/SSR/DoF/AnimePost, `SkyboxPipelineDesc.ReversedZ`, `LitPBRPipelineOptions.ReversedZ`, `MaterialPipelineOptions.ReversedZ`, `ExtendedMaterialPipelineOptions.ReversedZ`, `UnlitPipelineOptions.ReversedZ`, `AnimeGBufferTargetOptions.ReversedZ`, `AnimeStaticGBufferPipelineOptions.ReversedZ`) and automatic static coplanar Z-fighting resolution (`ResolveStaticCoplanarConflicts`, `CoplanarResolveOptions`, `IsClosedOutwardMesh`, and `StaticMegaBatchOptions.ResolveCoplanar`) (#4022).

### Changed

- `game/render3d`: `DepthLayerWGSL`, `FogVolumeWGSL`, `FogVolumeDensityWGSL`, and the lit, material, clustered, and unlit WGSL shader constants now handle reversed-Z projections (forward-Z behavior, bindings, and WGSL signatures are unchanged), and `StaticMegaBatchOptions` adds the `PaletteSlots` slice field (making the struct non-comparable) (#4022).
