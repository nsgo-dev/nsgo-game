# Agent Note: Fog density textures untrack on close, and two scenemodel tests assert the package's real contracts

Status: implemented

## Problem

Two `pkg/scenemodel` tests failed on main. `TestBuiltSubLevelRemapsMeshMaterialIDsAndCountsWithoutLeaking` failed from the commit that added it (4d57cc7d7, PR #4878; the package did not build at that commit or at the PR head, so it never ran green): it required every object to own its MeshID and MaterialID and `Built.Meshes` to drop back after an unload, while `Part.MeshID` and `Part.MaterialID` promise that parts drawing the same primitive or material share one ID (`build_test.go` and `deform_test.go` pin that), and `Built.SetDataLayer` loads sub-level objects with the kept builder, whose IDs are never given out again. `TestRendererCaptureFramePassesDrawsResourcesAndScrub` compared the live resources gained since its start with `RenderStats`, which reports every live render3d resource in the process, so it passed only when earlier tests left nothing alive. Two things did: `render3d.UploadFogVolumeDensityTexture` tracks its raw `*gpu.Texture` in the resource registry, and with a nil scope no close could untrack it (NSGo #5334), so every `Renderer` with a density fog volume left its textures in `Resources`, `ResourceSummary` and `RenderStats` after `Close`; and `TestWorldBoundsFollowsPosedSkinsAndMatchesRenderer` closed only the last of its two renderers because its cleanup closed over the reassigned `r`.

## Decision

- `render3d.CloseFogVolumeDensityTexture` closes a texture `UploadFogVolumeDensityTexture` returned and removes its registry entry, found through a `sync.Map` keyed by the texture; scope disposal still untracks, and the entry is dropped then too. `scenemodel`'s fog volume state closes density textures through it.
- The sub-level test, renamed `TestBuiltSubLevelSharesMeshMaterialIDsAndCountsWithoutLeaking`, checks that no ID names two meshes or materials, that a sub-level box with the default material shares the root's IDs, that a sphere with a material file gets new ones, that reloads hand back the same IDs, and that the counts stay at the reserved high-water mark after an unload. `Built.Meshes`' comment now says the counts are the IDs given out, not the distinct ones in use.
- The capture test checks that the captured resources sum to `RenderStats`, that its renderer and target add to the baseline, and that closing them returns the live totals to the baseline. The fog grid parity test checks the same after its renderers and code-built texture close.

## Alternatives considered

- **Free and reuse an unloaded object's MeshIDs so the counts drop**: a `Renderer` caches GPU data by MeshID (the lightmap UV2 mesh cache among them), so a reused ID would hand another mesh's cached data to new geometry; trimming only the top ID would still leave holes that the counts could not describe.
- **Build each sub-level object with its own builder and offset its IDs**: it would satisfy the old test but drop the sharing `Part.MeshID` documents and the instancing that sharing enables.
- **Return a wrapper type from `UploadFogVolumeDensityTexture`**: it would change an exported signature for the one raw-tracked resource; a close function keeps the API.
- **Poll `Texture.Valid()` when summarising resources**: `resources.go` already rejects it, because `Valid` is not race-free in NSGo and reports false during device loss.

## Consequences

- Closing a `Renderer` with density fog volumes, or closing a density texture with `CloseFogVolumeDensityTexture`, no longer inflates `RenderStats`, `ResourceSummary` and frame captures. A bare `gpu.Texture.Close` still leaves the entry until NSGo #5334 lands.
- Objects that take a fresh MeshID on every build (skinned primitives, lightmap UV2, generated LODs, deformed geometry) still raise `Built.Meshes` on each data layer reload; a `Renderer` frees their GPU meshes on unload, so only the count grows ([2026-12-24-scenemodel-fresh-meshids-across-reloads.md](2026-12-24-scenemodel-fresh-meshids-across-reloads.md)).
- `pkg/render3d/resources_counts_test.go` closes an unscoped density texture twice and checks the summary returns to its baseline.
