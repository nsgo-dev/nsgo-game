# Agent Note: loop regions of interactive music clips

Status: implemented

## Problem

A looping `MusicClip` repeated its whole file, so a piece with an intro needed a clip of its own for the intro and a `next` link to the loop body (#5065).

## Decision

1. **`loopStart` and `loopEnd` are seconds**, as the other times of a music piece are, and one region applies to every stem, so the stems cannot drift apart.
2. **A clip without a region uses the loop authored into its first source** (`WAVLoop`). The clip's own region wins, and a clip that does not loop has none.
3. **`Beat` and `Bar` keep counting through the loop**, each pass adding the region's beats, so game code sees no jump. Quantized transitions and `enter` follow the position inside the region instead, because the bar lines the listener hears are the region's.
4. A region the clip cannot honour falls back as `audio.Voice` does: to the clip's start or end.

## Alternatives considered

- **Loop points in beats or bars**: a file authored elsewhere rarely starts exactly on a beat, and a tempo change would move the seam in the audio.
- **Restarting the beat count at the loop start**: game code synchronised to `Beat` would jump back at every pass.

## Consequences

- **Benefits**: intro and body ship as one file with a seam inside the player.
- **Costs**: a clip with `loop: true` whose in-memory WAV has a `smpl` loop used to repeat the whole file and now repeats that loop.
- **Verification**: `pkg/sound/interactive_loop_test.go` covers stems, streams, transitions, authored loops and out-of-range regions.
