# Agent Note: Engine-played sounds take the caption from their sound resource

Status: implemented

## Problem

[Sound YAML captions](../feature/2026-12-01-sound-captions-indicator-1774.md) let a `*.sound.yaml` carry a `caption`, but nothing in the engine read it (#4152). `animclip` built its `sound.CueOptions` from the resource without `Caption` and played the variant effects it loaded itself, and scene sound emitters in `sceneformat` kept `SoundAsset.Resource` only for spatial defaults. So animation footsteps and scene ambience, the sounds game code does not play directly, were never captioned, while the docs said a resource caption works everywhere.

## Decision

- `animclip`: `loadSoundEntry` sets `CueOptions.Caption` from `resource.Sound.Caption.SoundCaption()`, and both `LoadEffect` callbacks (the variant's full effect and the trimmed copy `playSoundOffset` loads for a key with `offset`) set the loaded effect's `Effect.Caption` to the cue's caption. The player owns those effects, so every play of a sound key, including voices queued while either effect loads, reaches `Mixer.SetCaptionHandler`.
- `sceneformat`: `SoundEmitter2D.start` and `SoundEmitter3D.start` pass `PlayOptions.Caption` from `SoundAsset.playCaption(effect)`. Precedence is the played effect's own `Caption`, then `Cue.Caption()`, then the resource's caption. When the effect has a caption, `playCaption` returns the zero caption so the effect's applies; this keeps the precedence `sound.Cue.mergePlayOptions` uses for `Cue.PlayWith`, which emitters bypass because they play the picked clip's effect directly.
- The resolved `SoundAsset` is never mutated: the caption is chosen per play, so an `Effect` or `Cue` shared between a `SoundMap` and other game code keeps the caption the game gave it.

## Alternatives considered

1. **Write the resource caption into `SoundAsset.Effect.Caption` / `Cue.SetCaption` when an emitter is built**: one assignment instead of a per-play choice. Rejected because resolvers hand out shared effects and cues, so building a scene would change how the game's own plays of that effect are captioned.
2. **A `resource.Sound` helper that builds `CueOptions` including the caption (issue proposal 3)**: would stop a future loader from dropping it. Not done because `animclip` is the only code that builds `CueOptions` from a resource, and its weight defaults and `mode` handling are its own; a public helper would fix those choices for every caller.
3. **Pass the caption as `PlayOptions.Caption` in `animclip` instead of setting `Effect.Caption`**: equivalent for the player's private effects, but needs the option threaded through the queued-voice path as well; setting it once on the owned effect covers both.

## Consequences

- A caption in `*.sound.yaml` now captions animation sound keys and 2D and 3D scene emitters, with its `kind` and `minInterval`; a resource without one behaves as before.
- Scene emitters playing a `Cue` now also fall back to the cue's own caption, which they previously skipped.
- Tests: `TestSoundKeysCaptionFromSoundResource` (`pkg/animclip`) and `TestSoundEmitterCaptionsFromResourceCueAndEffect` (`pkg/sceneformat`) fail without the change.
