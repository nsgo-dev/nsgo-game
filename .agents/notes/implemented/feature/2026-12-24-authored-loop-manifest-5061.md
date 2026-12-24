# Agent Note: loops of compressed sounds in the asset manifest

Status: implemented

## Problem

AAC and MP3 files carry no loop points, so `game assets` refused to convert a looping sound to them, and the longest sounds of a game shipped as PCM (#5061).

## Decision

1. **The generated manifest registers the loop** with `sound.RegisterAuthoredLoop` in an `init`, written only when a sound has one, so other manifests stay byte-identical and do not import `pkg/sound`.
2. **Times are of the decoded output**: the source frames scaled as `Resample` scales them (`Buffer.LoopAt`), then rounded up to the nanosecond as `WAVLoop` does.
3. **A source is recognised by URI or by the address of its embedded bytes**, not by a hash, so a lookup reads no audio. Copied bytes are not recognised; `AuthoredLoop(path)` serves that case.
4. **`Builder.ManifestLoops` reads the sources, not the cache**, so a fresh checkout and a release preset, which regenerates the manifest itself, get the same loops.
5. The refusal stays where no manifest covers the output, and in `game audio`, which writes no manifest.

## Alternatives considered

- **A sidecar file beside each output**: the game would load and ship another file per sound, and embedded sounds would need a second embed.
- **Writing the loop into the compressed file as a tag**: the platform players do not read one, so the game would have to parse MP4 and MP3 containers.
- **Keeping the loops in the build cache**: the cache is not committed, so a new clone would generate another manifest.

## Consequences

- **Benefits**: looping music and ambience ship compressed and play with the call used for WAV.
- **Costs**: each build decodes the looping sources of AAC and MP3 targets again. `game manifest` run by hand on a folder `game assets` owns drops the loops.
- **Verification**: `loop_manifest_test.go`, `loops_test.go`, `loop_at_test.go`, `authoredloop_test.go`. A real encoder's output was not compared against the recorded times. Related: `2026-12-21-assetbuild-source-wav-loop-needs-wav-4248.md`.
