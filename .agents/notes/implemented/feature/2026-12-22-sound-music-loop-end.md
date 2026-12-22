# Agent Note: Music loops end at a loop end through PlayLoopedRange

Status: implemented

## Problem

`Music.PlayLooped(src, loopStart, fade)` loops a single file back to `loopStart` at the file's end (see [the PlayLooped note](../bug-fix/2026-11-28-sound-intro-loopstart.md)). AAC and MP3 encoders pad the end of a track with silence, so every pass of looping AAC music played that padding and left an audible gap. NSGo added `audio.PlayerOptions.LoopEnd` (nsgo-dev/nsgo#5238), which ends a looping player's pass before the file's end, but `Music` had no way to pass it (#4583).

## Decision

- **Add `Music.PlayLoopedRange(src, loopStart, loopEnd, fade)`** and keep `PlayLooped` as `PlayLoopedRange` with a zero loop end. `pkg/sound` is stable, so `PlayLooped`'s signature cannot change without a deprecation release; a sibling method mirrors `PlayerOptions`' `LoopStart` and `LoopEnd` pair with no options struct for one extra value.
- **Native players** get `PlayerOptions.LoopEnd: max(0, loopEnd)`; NSGo's `driver.AudioLoopEnd` already treats a value at or before the loop start or at or past the end as the track's end, so `Music` does not validate it again.
- **The real-time software mixer** mirrors the same rule: `playSingle` converts the loop end to a frame and drops it when it is not inside `(loopStartFrame, frames)`, `startVoiceSpatial` checks it again with the loop start it settled on, and `resampleVoice` ends a looping pass at that frame (wrapping, and interpolating the last frame toward the loop start) instead of at the buffer's end. A voice that does not loop still plays to its end.
- **Streamed Ogg Vorbis music** (software output) ends each pass in `rtStream.fill`: the decoder tracks the source frame it reads next and truncates the chunk that crosses the loop end, then rewinds to the loop start as at the source's end. The stream's length is unknown up front, so a loop end past the end is simply never reached.

## Alternatives considered

- **Change `PlayLooped` to take the loop end** — the issue's first proposal. Rejected because `pkg/sound` is stable and the apidiff check fails an incompatible change without a `Deprecated:` paragraph in the last release.
- **Pass only to the native player** — smaller. Rejected because a realtime mixer decodes WAV and `DecodeSource` sources itself, so the same call would loop at different points depending on the mixer.

## Consequences

- Looping music authored with an intro and loop section in one AAC or MP3 file loops at its musical end on every backend `Music` uses.
- The two loop rules (NSGo's and the realtime mixer's) are kept equal by hand; a change in NSGo's `AudioLoopEnd` semantics needs the same change in `resampleVoice`.

## Verification

- `go tool nsgo test ./pkg/sound -run 'PlayLooped|RTPlayback|Example'`: `TestPlayLoopedRangeReturnsToLoopStartAtLoopEnd` (nsgotest's player wraps at `LoopEnd`, zero and negative loop ends wrap at the end) and `TestRealtimeMusicPlayLoopedRangeSkipsPaddingAfterLoopEnd` (no silent frame from the padding across several passes); both fail with the loop end dropped.
- `TestStreamedOggLoopsLikeDecodedPCM` compares a streamed Ogg voice with a loop end against the decoded PCM voice sample for sample.
- `go tool nsgo check` for native and `js_wasm` targets of `./pkg/sound`.
