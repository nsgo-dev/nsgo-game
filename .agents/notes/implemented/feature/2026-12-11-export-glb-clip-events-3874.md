# Agent Note: ExportGLB writes clip events, and cutscene signals become them

Status: implemented

## Problem

`anim3d` reads clip events (footsteps, hit frames) from a glTF animation's `extras.events` or `extras.nsgo_events`, but `scenemodel.GLBAnimation` had no field for them, so `ExportGLB` and `EncodeGLB` could not write any, and `cutscene.SampleGLTFAnimation` reported every `signal` track as "not representable in glTF" although its markers are exactly such events (nsgo-dev/nsgo-game#3874).

## Decision

- `GLBAnimation.Events []anim3d.ClipEvent`, reusing the loader's own type: `scenemodel` already imports `anim3d`, and the JSON tags are the format the loader decodes strictly. `glbAnimationExtras` in `pkg/scenemodel/encode_glb.go` sorts a copy by time (stable) and writes `{"nsgo_events": [...]}` as the animation's `extras`; both exporters use it. `nsgo_events` rather than `events` keeps the key ours in files other tools also annotate.
- Empty `Events` writes no `extras`, so clips without events stay byte-identical; the existing export goldens are unchanged.
- An event needs a finite, non-negative time and a name, or export fails, as invalid sample times do. glTF has no animation without channels, so `ExportGLB` reports the events of a clip it writes no animation for as `animation_events` instead of dropping them silently.
- `TimelinePlayer.gltfSignalEvents` in `pkg/cutscene/export_glb.go` walks signal tracks and nested cutscenes the way `collectSkipSignals` does: each marker at its offset from the root's start, `Args` as `Data`, and a nested clip's markers bounded by its duration and the nested player's length, since those past it never fire. Track order is kept, so markers at one time keep their firing order through the stable sort.

## Alternatives considered

- **An `Extras map[string]any` on `GLBAnimation`**: more general, but callers would have to know the event format, and two writers could disagree on keys.
- **Writing events as a sidecar**: anim3d reads sidecars too, but the issue asks for one GLB that carries its timing.

## Consequences

- **Benefits**: clips authored from cutscenes ship their footstep and hit timing inside the GLB, and anim3d fires them without a separate file.
- **Costs and known limits**: a marker's `id` and `onSkip` are not exported, as anim3d events have neither. An events-only cutscene (no moving nodes) exports no animation and only reports the events.

## Verification

`TestExportGLBAnimationEvents` (`pkg/scenemodel/export_glb_events_test.go`) round-trips unsorted events with a payload and data through `ExportGLB` and `EncodeGLB` and `anim3d.ClipFromGLTF`, checks the caller's slice is not reordered, the `animation_events` report for a clip without channels, and errors for NaN, negative and nameless events. `TestSampleGLTFAnimationSignalEvents` (`pkg/cutscene/export_glb_events_test.go`) samples a cutscene with a signal track and a nested cutscene, requires the fired markers at their root times with args as data, the nested marker past its clip left out and no skip entry, reads the same events back from the exported GLB, and checks nil and empty `Events` export the same bytes.
