# Resolve scene SSAO settings for runtime

## Decision

Resolve the scene environment's SSAO radius, intensity, and sample count into `scenemodel.Environment` while retaining render3d defaults for omitted fields. Expose `HasSSAO` so callers can opt into the post-processing stage without inspecting the source document.

## Why

The scene format already validates SSAO fields, but runtime scene consumers had to duplicate conversion logic and could not tell whether SSAO was authored. Keeping conversion in `scenemodel` makes scene loading and post-processing configuration consistent.

## Rejected

- Applying SSAO inside `scenemodel.Renderer`: the renderer does not own the caller's post-process target or frame lifecycle.
- Adding scene-specific fields to `render3d.SSAOConfig`: render3d remains independent of the YAML scene format.
