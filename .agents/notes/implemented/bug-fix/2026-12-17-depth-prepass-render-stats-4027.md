# Agent Note: SSAO depth prepass draws counted in RenderStats

Status: implemented

## Problem

`scenemodel.Renderer.RecordDepthPrepass` re-submits every opaque mesh, terrain chunk, fur mesh and opaque foliage batch into the SSAO depth target, but none of those submissions reached the frame's `render3d.RenderStats`. Fur, billboards and particles already add their draws to `r.plan.Stats`, so with SSAO on `TotalDrawCalls`, `Triangles` and `Vertices` reported roughly half the real submission count, and draw-call budgets (`render3d.CheckBudget`), the editor viewport stats and the MCP perf readout under-reported the cost of SSAO (#4027).

## Decision

- Each depth prepass draw goes through `Renderer.countDepthPrepass` in `pkg/scenemodel/ssao.go`, which adds it to `TotalDrawCalls`, `Triangles` and `Vertices` and to the new `RenderStats.DepthPrepassDraws`, `DepthPrepassTriangles` and `DepthPrepassVertices`. The totals stay the number budgets check; the dedicated fields are the prepass share, so the main pass is the difference.
- Counting happens where the draw is issued, so a skipped or no-op prepass adds nothing and an instanced foliage batch counts as one draw of `count` instances.
- `RecordDepthPrepass` runs after `PrepareScene` has returned its stats by value, so callers read the frame's final stats from `Renderer.Plan().Stats`. `ImageRenderer.draw` refreshes `LastStats` after recording; the editor GPU viewport stores `Plan().Stats` after the prepass, and `Editor.RenderStats3D`, which reports its CPU plan, adds the GPU renderer's prepass share to its totals.
- `mcp.PerfRender3DStats` mirrors the share as `depth_prepass_draws`, `depth_prepass_triangles` and `depth_prepass_vertices` (omitted when zero).

## Alternatives considered

### Dedicated fields only, totals unchanged

This keeps `TotalDrawCalls` equal to the main pass, but `CheckBudget` and every caller summing draws would still miss half the SSAO cost, which is the failure the issue reports.

### Count the prepass in `PrepareScene` when SSAO is enabled

The stats returned by `PrepareScene` would then include draws for a prepass the caller may never record, and the count would not match what `drawOpaqueDepth` actually skips (missing pipelines, materials or meshes).

## Consequences

- With SSAO on, `TotalDrawCalls`, `Triangles` and `Vertices` grow by the prepass draws, so scenes near a draw budget can now exceed it; that reflects the GPU work already being done.
- The stats `PrepareScene` returns are from before the prepass; callers that record it must read `Plan().Stats` afterwards. Shadow passes are still not counted.
- `TestSSAODepthPrepassCountsInRenderStats` in `pkg/scenemodel/ssao_test.go` checks the draw count grows by one per opaque draw and that `ImageRenderer.LastStats` reports it; `TestRenderStatsDepthPrepassAddAndSummary` in `pkg/render3d/render3d_test.go` covers `Add` and `Summary`.
