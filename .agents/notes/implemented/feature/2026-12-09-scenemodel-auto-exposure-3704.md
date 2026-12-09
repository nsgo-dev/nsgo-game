# Agent Note: scenemodel applies environment.autoExposure

Status: implemented

## Problem

`environment.autoExposure` was parsed and resolved into `scenemodel.Environment.AutoExposure` / `HasAutoExposure` (and turned off by `ForQuality` on `quality.Low`), but neither `Renderer` nor `PostTarget` read it, so a scene that enabled it rendered at its fixed exposure (nsgo-dev/nsgo-game#3704). `render3d.AutoExposurePass` and `ToneMapOptions.AutoExposure` ([Render 3D color grading, LUTs, auto exposure and SSR](2026-12-02-render3d-color-lut-autoexp-ssr.md)) already did the measuring and adapting; nothing connected them to scene files. Headless renders also need a result that does not depend on frame history.

## Decision

- **`PostTarget` owns the pass.** `NewPostTarget` creates a `render3d.AutoExposurePass` from `Environment.AutoExposure` when `HasAutoExposure` is set and puts it in the tone map options, so `Resolve` and `ResolveTexture` multiply the exposure on the GPU. `ApplyAutoExposure(rec, src, dt)` meters `src` (the color the display pass resolves, after SSR, depth of field and bloom) and adapts over `dt`; `ConvergeAutoExposure(rec, src)` calls `AutoExposurePass.Reset` first, so the pass snaps to the frame's target. Both are no-ops without auto exposure, so a frame loop calls them unconditionally. `AutoExposure()` exposes the pass for `ReadStateAsync` and `ResetToEV`.
- **`RequiresToneMapPass` includes `HasAutoExposure`**, so `RenderImage` / `NewImageRenderer` take the HDR path for such a scene, as for adjustments and glow. A disabled block leaves `HasAutoExposure` false and nothing changes, so scenes without auto exposure render byte-identically.
- **`RenderImage` and every `ImageRenderer` frame converge.** A frame's pixels then depend only on that frame, which keeps frame sequences deterministic and lets frames render out of order or in parallel.
- **A `Region` frame takes the full frame's exposure.** Metering the region alone would expose each tile differently (65/255 apart in the test scene), breaking the documented guarantee that a region matches the full render. The `ImageRenderer` creates a full-frame `ImageRenderer` on the first region frame, renders the full frame through the same `recordHDR`, reads the converged EV back, then seeds its own pass with `ResetToEV(ev)` and applies it with `dt` 0, which the adapt shader keeps at exactly that EV.
- **`Renderer` without `LinearOutput` wraps an auto exposure scene in its internal `PostTarget`**, the path glow already used, so `RecordScene` callers such as a game loop get auto exposure without API changes. Time comes from `Renderer.AdvanceAutoExposure(dt)`, which accumulates until the next `RecordScene`; a `RecordScene` with no time accumulated converges. The renderer has no clock of its own, and wall-clock time would make output non-deterministic.

## Alternatives considered

- **Meter before bloom**: closer to some engines, but the tone map reads the bloomed color, and metering what is tone-mapped keeps `ApplyAutoExposure`'s contract to one texture the caller already has.
- **Refuse `Region` with auto exposure, or meter only the region**: refusing blocks tiled renders; metering the region breaks tile stitching. A full-frame meter render costs one extra render per region frame, which is acceptable for a headless renderer and only applies when auto exposure is on.
- **Adapt across `ImageRenderer` frames with a fixed frame time**: models eye adaptation in an exported animation, but makes frame N depend on frames 0..N-1 and on render order. It can be added as an option later; converged frames are the safe default.
- **Freeze exposure after the first frame when `AdvanceAutoExposure` is never called** (dt 0 adapts by nothing): surprising for a renderer that never advances time. Converging instead gives every frame a correct exposure.

## Consequences

- **Benefits**: scene files that enable `autoExposure` render auto-exposed through `RenderImage`, `ImageRenderer`, `PostTarget` and `Renderer.RecordScene`; a dark and a bright version of the same scene converge to mean display luma within 1/255 of each other.
- **Costs and known limits**: the auto exposure path costs a 64x64 log-luminance reduction per frame, and a `Region` frame also renders the full frame. `RenderLinear` returns color before the exposure, so passing it through `render3d.ApplyToneMap` no longer reproduces the frame for an auto exposure scene. A `LinearOutput` renderer leaves metering to the caller's `PostTarget`.

## Verification

`pkg/scenemodel/auto_exposure_test.go` (`TestRenderImageAutoExposureConvergesDarkAndBrightScenes` with the `render_image_auto_exposure_dark` golden, `TestRenderImageAutoExposureDisabledIsUnchanged`, `TestRenderImageAutoExposureRegionUsesFullFrameExposure`, `TestPostTargetAutoExposureAdaptsAtSceneSpeed`) and `pkg/scenemodel/auto_exposure_internal_test.go` (`TestRendererAdvanceAutoExposure`); every existing golden is unchanged. Run `go tool nsgo test ./pkg/scenemodel/ -- -timeout=25m`.
