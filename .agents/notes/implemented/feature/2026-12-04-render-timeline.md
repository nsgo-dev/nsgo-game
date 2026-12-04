# Agent Note: Reusable renderers for timeline frame export

Status: implemented

## Problem

`game render` could render one scene image, but it could not seek a 3D timeline or export a deterministic frame sequence. The existing `RenderImage` path also rebuilt the scene and software device for every image, making a sequence needlessly expensive.

## Decision

Expose `scenemodel.ImageRenderer`, which owns one software device and `scenemodel.Renderer` for an already-built scene. Keep `RenderImage` as the compatibility wrapper that builds once, renders once, and closes the reusable renderer. Extend `game render` with `-timeline`, `-time`, `-fps`, and `-frames`. Timeline rendering builds the scene once, seeks the cutscene player before each frame, renders the current camera pose, writes numbered PNGs, and emits a validated `movie.yaml` manifest.

## Alternatives considered

- Rebuild through `RenderImage` for every frame. Rejected because model loading, GPU uploads, and renderer creation dominate a sequence and defeat the CLI's cutscene-preview purpose.
- Add a second bespoke renderer in `internal/gamecli`. Rejected because it would duplicate scene rendering and leave library callers unable to reuse a built scene.

## Consequences

Single-image callers retain their existing `RenderImage` signature and output path. CLI users can render one timeline time or a fixed sequence with a manifest. The reusable renderer keeps scene resources alive across seeks, while callers must close it when finished.

## Verification

`go tool nsgo check ./internal/gamecli` and targeted `go tool nsgo test` runs for the CLI and scene renderer pass. `TestImageRendererRendersBuiltSceneRepeatedly` confirms repeated deterministic renders from one built scene and renderer.
