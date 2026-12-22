# Agent Note: Non-positional Effect playback handle

Status: implemented

## Problem

`Effect.Play` and `PlayWith` report only whether they asked for a playback, and `Effect.Stop` stops every playback of the sound and of every sound sharing its source. A game with several looping voices of one effect at once (one fuse per bomb, one engine per car) had no way to stop one of them. The only handle on a non-positional voice was `Effect.Play2DWith` with a zero `Listener2D` at the origin, which works only because a listener with no span returns gain 1, and reads as positional audio in code that has none (#4758).

## Decision

`Effect.PlayHandle(v)` and `PlayHandleWith(v, opts)` start a playback through the same `Effect.play` pipeline `PlayWith` uses (concurrency group, retrigger, `Limit`, voice budget, ducking, caption event) and return a `*Playback`:

- `Playback` holds the tracked `playback` entry while it plays and the `fadingPlayback` once a concurrency group steals it with `StealFade`; `Mixer.stealVoice` moves the handle from one to the other, as it does for `Playback2D` and `Playback3D`.
- `SetVolume` writes the voice's own volume into whichever of the two is current and re-applies `effectiveVolume(Mixer.gain(group))`, so `Mixer.apply`, duck envelopes and steal fades keep multiplying the new value. Unlike `audio.Voice.Volume`, 0 means silent here, as on `audio.Playback.SetVolume`, and NaN means 1.
- `SetRate` clamps with `voiceRate`, which equals NSGo's own `[0.5, 2]` clamp for `audio.Voice.Rate`, so the plain path and the handle report the rate the backend plays.
- `Stop` stops that voice alone and calls `Mixer.onPlaybackEnded` so ducking releases at once; `Ended` is untracked, like the positional handles'.
- Wherever `Play` reports false, and where the backend's playback ends at once, the handle is ended and every method is a no-op.

`Cue.PlayHandle()` and `PlayHandleWith(opts)` pick the cue's next variant as `Cue.PlayWith` does and play it through `Effect.PlayHandleWith` with the cue's concurrency group, priority and caption merged in, returning the pick and the handle, as `Cue.Play2D` and `Cue.Play3D` do for the positional handles. The cue's options are unexported, so `Cue.Pick` followed by `Effect.PlayHandle` would drop them.

`Effect.Play`'s signature and behaviour are unchanged.

## Alternatives considered

### Return `*Playback` from `Play` itself

Strongest argument: one entry point, no second name for the same act. Rejected because `Play` and `PlayWith` are stable API returning `bool`, used throughout the engine, the examples and `Cue`; changing the return type breaks every caller, and most one-shot effects never need a handle.

### Expose a zero-listener `Playback2D` under a non-positional name

Strongest argument: no new type, the 2D handle already has `Stop`, `Ended` and `SetRate`. Rejected because the handle would carry position, listener, Doppler, occlusion and cutoff methods that mean nothing for a non-positional voice, its volume would depend on the 2D gain path staying 1 for an empty listener, and it has no `SetVolume`.

## Consequences

- Benefit: games stop or reshape one voice of an effect without touching the others, and without positional plumbing; `Effect.Stop` still stops them all.
- Benefit: the handle shares the plain path, so group, master, pause, suspend, background, mono, balance, concurrency and ducking rules cannot drift from `Play`'s.
- Cost: one more handle type beside `Playback2D` and `Playback3D`, with `SetVolume` that the positional handles do not have.
- Related: [sound emitters, pan, Doppler and zones](2026-12-02-sound-emitters-pan-doppler-zones-1402.md) introduced `Playback2D`, whose `entry` and `fading` handover this handle follows.

## Verification

- `pkg/sound/handle_test.go`: `TestPlayHandleStopsOneLoopingPlaybackAtATime` (two looping handles stopped one at a time, rate changes, nil and ended handles), `TestPlayHandleFollowsGroupMasterPauseAndDucking` (own volume times group and master, silence and refusal while paused, bus ducking before and after `SetVolume`), `TestPlayHandleStolenWithFadeStopsAndFollowsVolume` (a handle stolen with a fade still takes `SetVolume` and `Stop`), `TestPlayHandleRealtimeStopsOneVoice` (the software output path), and `TestCuePlayHandleKeepsTheCueConcurrencyGroup` (a cue's concurrency group still refuses through the handle form, which fails when `Cue.PlayHandleWith` skips `mergePlayOptions`).
