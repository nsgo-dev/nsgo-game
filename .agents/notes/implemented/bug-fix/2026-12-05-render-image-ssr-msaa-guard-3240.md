# Agent Note: RenderImage rejects SSR with MSAA

Status: implemented

## Problem

A scene that enables `environment.ssr` resolves it into `Environment.SSR` and `Environment.HasSSR`, but `scenemodel.RenderImage` does not run `render3d.SSRPass` on either its LDR or its HDR path, so the frame comes back without reflections and without an error (#3240). `SSRPass` reads single-sampled color and depth textures, and neither path resolves multisampled attachments into such a pair, so wiring SSR in later only works for `MSAA` 1 unless a resolve step is added too.

## Decision

`RenderImage` returns `scenemodel: SSR requires MSAA=1` when the built environment has `HasSSR` and the normalized `MSAA` is above 1. The check runs after `Build` and before the LDR and HDR branches split, so both paths refuse the combination. The full SSR render path (`Renderer.HasSSR`, `Renderer.RecordPost`, normal+roughness target, `RenderImage` and editor 3D viewport integration, and the matching `NewRenderer` single-sampled check) is implemented in `.agents/notes/implemented/feature/2026-12-06-scenemodel-environment-ssr-3240.md`.

## Alternatives considered

- **Resolve MSAA before an SSR pass**: lets SSR work at any sample count, which is what a game expects. It needs a resolve of color and a resolve or single-sampled copy of depth on the software GPU, which belongs with the SSR integration in #3240 rather than in a guard; the guard is removed or relaxed when that lands.
- **Ignore SSR silently at MSAA above 1**: keeps every scene renderable, but a sample-count option would then decide whether a scene feature works with no signal, which is the failure #3240 reports.

## Consequences

- **Benefits**: the combination SSR cannot support on this path is reported at the call instead of producing a plausible frame, and the tests pin the error.
- **Costs**: a caller that renders an SSR scene with `MSAA` above 1 gets an error where it used to get an image; it must pass `MSAA: 1` or disable SSR. The guard does not make SSR appear at `MSAA` 1.
