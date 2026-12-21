# Agent Note: Interactive music keeps the playback position across switches and plays stingers over the music

Status: implemented

## Problem

`sound.InteractiveMusic` always started a transition's destination clip from its beginning, so switching between intensity levels of one piece (calm, tense, combat on a shared bar grid, as `kiln music -adaptive` writes them) jumped back to bar 1 of the phrase on every change (#4168). The only stinger was a transition's `via`, which replaces the music for its length; the common FMOD/Wwise stinger, a one-shot over the music on the next beat or bar, had no API, so a game either lost the music for a bar or recomputed beat quantization from `Beat()` itself.

## Decision

- **Destination position**: `MusicTransition.Enter` (`TransitionEnter`; YAML `transitions[].enter`) is `start` (default, also when empty), `sameTime` or `sameBar`. `sameTime` enters at the outgoing clip's position (wrapped to its loop) modulo the destination's length. `sameBar` floors that position to the whole beat and takes the bar modulo the destination's whole bars, so a destination with a release tail past its last bar still lines up bar for bar. Through `via`, the position keeps running under the filler: the destination enters at the position at the switch plus the filler's length.
- **Musical clock**: an `activeClip` records the `offset` it started at, and the clock starts at that offset (`clockBase = offset`), so `trackPos` is the clip's own position. `clipEnd` switches and `next` handoffs then need no special case beyond `firstPass` (`duration - offset`) for the first end, and the global beat carries over as `beatOffset += round(outgoing local beat - destination local beat at offset)`, so `Beat`, `Bar`, `OnBeat` and `OnBar` continue across the switch.
- **Where the offset comes from**: clip lengths come from the loaded `audio.Sound`, or from a duration an `audio.Player` reported earlier (`musicAsset.duration`). When a destination's length is still unknown, the unwrapped position is used, and the player's `OnLoad` wraps a seek that landed past the end.
- **Playback path**: `audio.Voice` has no start offset in NSGo v0.7.0, so a destination entered anywhere but its start launches through `audio.Player`, every stem seeked to the same offset before `Play` in the same turn. An offset that wraps to exactly 0 (a switch on the loop point) still pre-schedules sample-exact sounds; pre-scheduling is skipped whenever the computed offset is non-zero. The player path starts on the commit timer's turn, so the offset is recomputed at that time rather than at the nominal switch time.
- **Overlay stingers**: `InteractiveMusic.Stinger(clip, at)` plays a non-looping clip once at the next `immediate`, `beat` or `bar` point on the music's group at the clip's stem volumes. It leaves `current`, `pending` and the clock untouched. With loaded sounds it is scheduled with `StartAt` and an end timer releases it; otherwise a timer starts it through `audio.Player` and its `OnEnd` releases it. While the clock pauses (a player clip with its group silenced), a stinger that has not started is frozen with its remaining time and re-armed on resume. `Stop` fades a playing stinger with the music and drops a waiting one; `Play`/`PlayPlaylist` stop them all. An empty `at` takes the piece's `stingers` entry for the clip, else `beat`.
- **Resource format**: `resource.Music` gains `transitions[].enter` and `stingers: [{clip, at}]`. `Validate` refuses an unknown `enter`, a stinger naming an unknown, looping or already listed clip, and a stinger `at` other than `immediate`, `beat` or `bar`. The published `resource.v1.json` and `schemadocs/docs.json` are regenerated.

## Alternatives considered

- **Keep scheduled sounds and emulate an offset by starting the destination early and muted**: a destination would have to start `offset` before the switch, which is in the past for any position past the time left until the switch. Running every level muted in lockstep from the start would work but costs a voice per stem of every level all the time. The player fallback gives frame-accurate entry at no standing cost until NSGo adds a start offset to `audio.Voice`.
- **Restart the clock at the switch as `start` does**: Beat and bar callbacks would then count from the switch rather than from the destination's own bar grid, putting them out of phase with the music after an `immediate` `sameTime` switch.
- **Stingers as their own source entries instead of clip references**: kiln already writes stingers as clips (used as `via` and switch targets), so referencing clips lets one clip serve both roles and keeps `game mv`/`game index` path tracking unchanged.
- **Accepting `clipEnd` for stingers**: dropped because a player clip of unknown length has no end time to wait for, and FMOD/Wwise stingers quantize to beats and bars.

## Consequences

- Intensity switches with `enter: sameTime`/`sameBar` continue the phrase; tests cover the scheduled and player-only paths, the loop-point case that stays sample-exact, whole-bar wrapping with a tail, `via`, and beat continuity.
- A destination entered partway is frame-accurate, not sample-exact, until NSGo's `audio.Voice` can start a sound at an offset; its stems still start together from the same position.
- A stinger needs a playing clip; `Stinger` returns an error while stopped or while the first clip is still loading.

## Verification

- `go tool nsgo test ./pkg/sound/ ./pkg/resource/`: `TestInteractiveSameTimeSwitchKeepsPlaybackPosition`, `TestInteractiveSameTimeAtLoopBoundarySchedulesSampleExact`, `TestInteractiveSameBarWrapsByWholeBars`, `TestInteractiveSameTimeThroughViaAndWithoutScheduling`, `TestInteractiveSwitchRefusesUnknownEnter`, `TestInteractiveStingerPlaysOverMusicOnTheNextBeat`, `TestInteractiveStingerRefusesBadRequests`, `TestInteractiveStingerThroughPlayerWaitsWhilePaused`, and the `BadEnter`, `LoopingStinger`, `UnknownStingerClip`, `DuplicateStinger` and `BadStingerAt` cases of `TestMusicRefusesInvalidPieces` pass.
- `go run ./tools/gameschema` regenerates the schema and `TestSchemaMatchesPublished` passes.
