# Agent Note: Report failed uploads of SetParticles3D emitters set after Prepare

Status: implemented

## Problem

`scenemodel.Renderer.SetParticles3D` (see `.agents/notes/implemented/feature/2026-12-06-cutscene-control-particles3d.md`) marks the external emitter list dirty, and when it is called after `Prepare`, the next draw call (`Draw`, `DrawTransparent`, `RecordScene`, `CaptureFrame` or the fog-volume passes) uploads the list through `syncDirtyParticles` in `pkg/scenemodel/renderer_particles.go`. That function discarded the error of `prepareExternalParticles(true)`, so a failure to create a particle pipeline or instance buffer left the emitters undrawn with no report. Because the failure kept the list dirty, every later draw call of the frame (and `hasParticles`, which then claimed there was something to draw) retried the same failing creation. `Prepare` uploads the same list again and reports a failure that persists, but a list replaced or cleared before the next `Prepare`, a failure that does not recur, or a caller of `CaptureFrame` never saw the error.

## Decision

The upload is split into `trySyncDirtyParticles`, which returns the error, and `syncDirtyParticles`, which the draw calls without an error result use and which keeps the first failure in `Renderer.particleSyncErr`. A failed upload clears `particlesDirty`, so the remaining draw calls of the frame do not retry it; the next `SetParticles3D` sets it again, so a replacement list is uploaded by the next draw call as before, and `Prepare` uploads the current list regardless.

`CaptureFrame` already returns an error, so it calls `trySyncDirtyParticles` and returns the failure directly without recording it. `prepare` (behind `Prepare` and `PrepareScene`, only when it writes to the GPU) takes the recorded error at its particle step: if its own particle upload also fails it returns both joined, otherwise it completes the frame and returns the plan's statistics together with the recorded error, so the caller learns of the earlier failure once without losing the plan. `closeParticles` drops a recorded error.

## Alternatives considered

- Add an error result to `Draw`, `RecordScene` and `DrawTransparent`. That reports the failure where it happens, but it changes three public signatures that every caller and the fog-volume path use, for a failure that only the deferred particle upload produces; the renderer already treats `Prepare` as the place that reports GPU resource creation.
- Add a `Renderer.Err` accessor for draw-time failures. Callers would have to know to poll it, and nothing else in the renderer uses that channel, so an error there is as easy to miss as a dropped one.
- Keep retrying on every draw call until the upload succeeds. A failure to create a pipeline or a buffer over the device limit does not resolve itself within a frame, so the retries only repeat the cost.

## Consequences

`Prepare` and `PrepareScene` can return an error together with complete statistics when the error came from an earlier draw call. `TestRendererParticles3DSetAfterPrepareReportsUploadFailure` in `pkg/scenemodel/renderer_particles_sync_test.go` sets an emitter whose `MaxParticles` needs a buffer over the software device's `MaxBufferSize`, and checks that `RecordScene` and `Draw` survive it, that the next `PrepareScene` returns the failure even though the list was cleared first, that the one after does not, that a list set after a failed one is uploaded by the next `Draw`, and that `CaptureFrame` returns the failure itself.
