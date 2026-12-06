# Agent Note: Resolve scene SSAO settings for runtime

Status: implemented

## Problem

The scene format validated SSAO fields, but runtime scene consumers had to duplicate conversion logic and could not tell whether SSAO was authored.

## Decision

`scenemodel.Build` resolves the scene environment's SSAO radius, intensity, and sample count into `scenemodel.Environment` while retaining `render3d` defaults for omitted fields. `HasSSAO` tells callers whether to opt into the post-processing stage without inspecting the source document. SSAO remains outside `scenemodel.Renderer` because the post-process target and frame lifecycle belong to the caller.

## Alternatives considered

- Applying SSAO inside `scenemodel.Renderer` would couple the renderer to a caller-owned post-process target and frame lifecycle.
- Adding scene-specific fields to `render3d.SSAOConfig` would couple the render3d package to the YAML scene format.

## Consequences

Scene loading and post-processing share one conversion path. Interactive loops can apply the resolved configuration through `PostTarget.ApplyEnvironment`, while callers that do not opt into a post target continue using the renderer without SSAO.
