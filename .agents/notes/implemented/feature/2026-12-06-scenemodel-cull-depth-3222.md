# Agent Note: scenemodel material cull and depth state

Status: implemented

## Problem

Material files accepted `cull` and `depth.write`/`depth.test`, but scenemodel dropped them and always used back-face culling, depth testing and alpha-derived depth writes.

## Decision

`scenemodel.Material` carries explicit cull and depth overrides. `DrawPipeline` preserves legacy IDs 0 through 3 and adds state bits for front culling, depth-write off or on, and depth-test off. Renderer scene, foliage and lightmap pipelines decode those bits. Lightmap pipelines now accept cull, depth-write and depth-compare options.

## Consequences

Material files can select back, front or no culling and control depth writes and compare behavior. Existing materials retain prior defaults and pipeline IDs. Depth-test-off draws use an always-pass depth compare while preserving their material blend mode.
