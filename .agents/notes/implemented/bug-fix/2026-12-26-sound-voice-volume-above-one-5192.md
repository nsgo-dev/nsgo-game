# Agent Note: A voice's volume goes up to 4 before its group applies

Status: implemented

## Problem

NSGo plays an `audio.Voice.Volume` from 0 to 4 (nsgo-dev/nsgo#5375), but `voiceVolume` and `Playback.SetVolume` in `pkg/sound` cut a voice to 1 before multiplying it by its group's volume. A cue at 1.3 in a group at 0.64 played at 0.64 instead of 0.832, without a warning (#5192).

## Decision

- `voiceVolume` and `Playback.SetVolume` clamp a voice's own volume to `[0, maxVoiceVolume]`, with `maxVoiceVolume` = 4. Every play path (`Play`, `PlayHandle`, `Play2D`, `Play3D`, the software mixer) goes through one of them, so they agree.
- Group and master volumes, spatial gains and `Music` keep 0 to 1. Those factors never exceed 1, so the product never exceeds what NSGo plays.
- `CaptionEvent.Loudness` keeps its documented `[0, 1]`.
- The constant mirrors NSGo's internal `driver.MaxSoundVolume`, as `minVoiceRate` and `maxVoiceRate` mirror the rate bounds (see [sound-voice-rate-bounds-4757](2026-12-23-sound-voice-rate-bounds-4757.md)).

## Alternatives considered

Clamping only the product, and leaving a voice's own volume unbounded, would make `Playback.Volume` report a value that is never played, and would let one very large voice stay at full volume as the player turns its group down.

## Consequences

A game that passed a volume above 1 and relied on it being cut now hears that sound louder. Volumes from 0 to 1 are unchanged, and 0 still means 1.
