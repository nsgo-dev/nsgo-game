# Agent Note: Keep 3D particle base-color textures in sRGB

Status: implemented

## Problem

`scenemodel.Renderer` passed `RendererOptions.LinearOutput` as the `srgb` flag while uploading a `particles3d` material texture. Linear output controls the destination shading pipeline, but it must not change the transfer function of authored base-color images. The resulting linear-format texture caused sRGB particle images to be sampled too dark in HDR and post-target rendering.

## Decision

Particle material textures always upload through the sRGB texture path. The renderer's linear-output option remains limited to the scene's lighting and destination pipeline. A regression test constructs a textured particle emitter, creates a linear-output renderer, and checks that the uploaded GPU texture reports an sRGB format.

## Alternatives considered

- Pass `false` for all particle textures. This would preserve the old linear-output bug for regular rendering and disagree with ordinary base-color material uploads.
- Convert image pixels on the CPU instead of using an sRGB GPU format. This duplicates transfer-function logic and would diverge from the renderer's existing texture path.

## Consequences

Particle textures now decode authored sRGB colors consistently in direct and linear HDR rendering. Linear targets still receive linear sampled values for lighting and post-processing. The fix applies to PNG/JPEG material textures and keeps KTX2 color-space selection unchanged through the existing upload helper.
