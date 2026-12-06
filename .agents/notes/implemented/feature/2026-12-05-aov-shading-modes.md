# Agent Note: Auxiliary renderer shading modes

Status: implemented

## Problem

`scenemodel.Renderer` could shade a scene only lit or unlit, so a headless consumer (nsgo-dev/kiln-app renders scene YAML to PNG and video on the software GPU) had no depth, normal or object-ID pass to composite with or to check a render pixel by pixel, such as counting the pixels of one object to learn whether it is on screen (#3241).

## Decision

`Shading` gains `ShadingDepth`, `ShadingNormal` and `ShadingObjectID`, handled wherever unlit is: `SetShading` creates their pipelines on first use, and `RenderImageOptions.Shading` and `game render -shading depth|normal|id` accept them. The per-shading pipeline arrays are sized by an unexported `shadingCount`, and `SetShading` creates a shading's mirrored pipelines when any other shading already has them, instead of looking only at the one other shading main had.

- **Shaders**: each mode is a fragment stage over the existing preludes, for parts, foliage and terrain, in storage-buffer and uniform-buffer variants. `auxHelpersWGSL` holds the three encodings so the part, foliage and terrain stages cannot drift apart. Part and foliage stages keep the alpha cutout and visibility-range dither discards of the unlit stage; normals are geometric (after the double-sided flip for parts and foliage), not normal-mapped. Parts and foliage whose material is unlit (DrawPipeline IDs 4-7) use the same auxiliary stage as every other part, since depth, normal and ID do not depend on the lighting model.
- **Depth range**: `scene_env.extra.y` and `.z` carry near and far, written by `prepare` from the camera's projection unless `SetDepthRange` set a range; `SetDepthRange(0, 0)` restores the default.
- **Object IDs**: `objectIDHash` is the low 24 bits of FNV-1a 32 of the object ID, with 0 moved to 1 after the mask so no object matches the black background. Parts and foliage carry it in `PBRDrawUniform.ObjectID`, the previously reserved `visibility.z` word. Terrain has no free word in `render3d`'s terrain material uniform, so only the ID terrain pipeline adds group 3, a per-terrain 16-byte uniform made with that pipeline.
- **What the passes skip**: sky, shadow passes, lighting, distance fog (the stages never apply it), fog volumes (`appendFogVolumeItems` plans none, so `RecordScene` composites none), and alpha-blended parts and foliage (`DrawTransparent` returns early), since a blended surface would replace or mix the exact value of what is behind it without writing depth. For the same reason decals (`drawDecals` returns early), the camera's depth of field in `ImageRenderer.render` and screen-space reflections (`HasSSR` is true only in `ShadingLit`) are off in the three passes.

## Alternatives considered

- **Keep the passes in kiln**: every consumer would duplicate the shaders and the ID hash, and nothing would keep them in step with the renderer's own cutout and mirroring rules.
- **Branch inside the lit shader on a uniform**: one pipeline set, but each auxiliary draw would still bind and evaluate shadows, probes and clustered lights it ignores, and lit output would pay for the branch.
- **A terrain ID slot in `render3d.TerrainMaterialUniforms`**: needs a layout change in a shared render3d type that other renderers encode; the extra group touches only scenemodel's ID terrain pipeline.
- **Draw blended parts in the auxiliary passes**: the shaders write alpha 1, so a glass pane would overwrite the depth, normal or ID of the object behind it while not writing depth itself, contradicting the depth pass.

## Consequences

- **Benefits**: a scene renders deterministic depth, normal and ID images through `Renderer` and `RenderImage`; ID images map back to objects with `ObjectIDColor`.
- **Costs**: distinct object IDs can share a 24-bit color. `RendererOptions.PrecompileUnlit` has no sibling for the auxiliary pipelines, so the first switch to one compiles during a frame. An MSAA resolve blends ID colors along edges, so ID passes should render single-sampled.
- **Testing**: `pkg/scenemodel/aov_test.go` renders on storage-buffer and uniform-buffer software devices: every ID pixel is the background or an exact `ObjectIDColor`, byte-identical across runs, object order and profiles; fog, a fog volume, a blended pane and shadows leave all three passes unchanged; depth at a known distance within 1/255 under the camera range and `SetDepthRange`; crate faces and the back of a double-sided plane decode to the right normals; terrain and foliage draw in all three modes; switching to each mode after a mirrored part was drawn works; goldens `aov_depth`, `aov_normal` and `aov_id` under `testdata/golden`. `internal/gamecli/render_test.go` covers the CLI names.
