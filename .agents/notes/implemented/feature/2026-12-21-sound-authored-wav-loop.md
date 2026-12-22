# Agent Note: Play the loop authored into a WAV smpl chunk at run time

Status: implemented

## Problem

`game assets` writes an audio import target's `loop` into the output WAV's `smpl` chunk through `audioconv.EncodeWAV`, and tools such as Kiln write the same chunk, but nothing at run time read it. `Music.PlayLooped` takes its loop start as a `time.Duration` argument, and NSGo v0.7.0's `audio.PlayerOptions` has `LoopStart` only, so a loop end before the end of the file could not be honoured even by hand. A loop that a designer moved in `import.yaml` therefore broke music playback silently unless every call site repeated it (#4151).

## Decision

- **Shared smpl rules in `internal/wavsmpl`**: `Chunk`, `Parse`, `Loop.Within` and `MaxSize` hold the one definition of the chunk layout (inclusive loop end on disk, exclusive in memory), which loop counts (the first forward one), and which chunks are skipped (larger than `MaxSize`). `pkg/tooling/audioconv` (build time) and `pkg/sound` (run time) both call it, so a release build links the reader without linking tooling. The package sits in root `internal/` because it serves two subtrees.
- **`sound.WAVLoop(src) (start, end time.Duration, ok bool)`** walks an in-memory RIFF/WAVE file with the same rules as `audioconv.DecodeWAV`: the first `smpl` chunk that holds a forward loop wins, and a loop outside the audio is dropped rather than replaced by a later one. Times are rounded up to the nanosecond, so converting back to frames in integer arithmetic, by truncating or rounding, gives the authored frame; floating-point conversion must round, which is why the software mixer now does.
- **`Music.PlayAuthoredLoop(src, fade)`** plays the file's loop through the existing single-player `playSingle` path. A loop end before the end of the file is honoured on every backend by playing a copy of the WAV whose `data` chunk stops at the loop end: a loop that repeats forever never reaches those frames, so the result is identical and needs no `LoopEnd` from NSGo. Sources given by URI, or with no forward loop, loop the whole track as `PlayLooped(src, 0, fade)` does.
- **The software mixer rounds `loopStart` to the nearest frame** instead of truncating, because a time computed from a frame (`WAVLoop`'s, or `frame*time.Second/rate`) multiplies out just below the frame in floating point for many frames, such as frame 1695 at 48 kHz.

## Alternatives considered

### Wait for `PlayerOptions.LoopEnd` in NSGo

A native loop end keeps the tail in the file and the player, and lets a finite play count continue into the tail. Rejected for now because NSGo v0.7.0 has no such option (tracked upstream as nsgo-dev/nsgo#5222), and for a loop that repeats forever, which is what `EncodeWAV` writes and what music needs, cutting the data chunk is exact on every backend today. When NSGo adds `LoopEnd`, `PlayAuthoredLoop` can pass it instead of copying the bytes.

### A sentinel `loopStart` on `PlayLooped`

A negative `loopStart` meaning "use the file's loop" adds no method. Rejected because `PlayLooped` already documents `loopStart <= 0` as "loop the whole track", so the sentinel would change the meaning of existing calls.

### Make `pkg/sound` import `pkg/tooling/audioconv`

Reusing `DecodeWAV` directly avoids a new package. Rejected because tooling must stay out of release builds, and `DecodeWAV` decodes every sample when only the chunk layout is needed.

## Consequences

- **Benefit:** A loop set in `import.yaml` or written by another tool plays without repeating it in code, on every backend that supports `LoopStart`, including the software mixer.
- **Benefit:** The converter and the player cannot drift apart on chunk-layout edge cases, which `TestWAVLoopAgreesWithDecodeWAV` checks file by file.
- **Cost:** A loop that ends early copies the WAV bytes up to the loop end once per `PlayAuthoredLoop` call.
- **Cost:** A source given by URI is not read, so its authored loop is ignored; games load music bytes (as `pkg/assets` does) to use it.
- **Related:** [sample-accurate intro and loop music](../bug-fix/2026-11-28-sound-intro-loopstart.md) introduced `PlayLooped`, which this builds on.

## Testing

- `internal/wavsmpl/wavsmpl_test.go` covers the chunk round trip, the first forward loop after a ping-pong one, counts past the body, frames beyond `int32`, and `Within`.
- `pkg/sound/wavloop_test.go` checks `WAVLoop` against loops `EncodeWAV` writes at 48, 44.1 and 22.05 kHz, agreement with `DecodeWAV` on crafted files, `PlayAuthoredLoop` wrapping to the authored start in `nsgotest`, the cut `data` chunk for an early loop end, the whole-track fallback, and, through the software mixer, that playback after the loop end returns to the authored frame and never plays the tail.
