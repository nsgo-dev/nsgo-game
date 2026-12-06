### Added

- `scenemodel`: material files' `cull` and `depth` settings reach the 3D renderer, lightmapped parts, normal-mapped parts, auxiliary passes, SSR and terrain foliage included: `cull: front` draws the inside of a part lit from the side the viewer sees, `depth.write` turns depth writes on or off, and `depth.test: false` draws a part over everything else, after the other parts of its pass. `render3d.PBRLightmapPipelineOptions` gains `CullFront`, `DepthWrite` and `NoDepthTest` (#1384, #3222).
