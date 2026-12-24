# Agent Note: Refuse to convert a source WAV's smpl loop to AAC or MP3

Status: implemented

## Problem

An audio target refused a non-WAV format when the sound's sidecar set `loop`, but not when the loop came from the source WAV itself (#4248). `audioconv.DecodeWAV` turns the first forward loop of a `smpl` chunk into `Buffer.Loop`, and `Encoder.ConvertBuffer` writes AAC and MP3 without it, so a target with `format: aac` or `mp3` over a WAV whose loop was authored in a DAW or written by a tool built cleanly and lost the loop. Nothing in the build report said so; the music restarted from the top or seamed, and only listening revealed it.

## Decision

- `Builder.audio`'s build step (`pkg/tooling/assetbuild/build.go`), after decoding the source and when no sidecar `loop` applies, fails when the decoded buffer has a `Loop` and the resolved format is not WAV. The error names the source, the loop's frames, the output and its format, and suggests `format: wav` in the source's sidecar, so it reads like the sidecar-loop refusal it parallels.
- A sidecar `loop` still replaces the source's; with a sidecar loop the existing refusal before keying already covers non-WAV output.
- A WAV without a loop, or one whose `smpl` loop lies outside the audio (which `DecodeWAV` drops), converts to AAC or MP3 as before.
- `TestSourceLoopOutsideTheManifestNeedsWAVOutput` (`pkg/tooling/assetbuild/sidecar_test.go`) builds an `aac` and an `mp3` target over the sample WAV without a loop, then with a `smpl` loop at frames 4 to 64, which must fail with the message, then with sidecar `format: wav`, which must keep the loop scaled to 2..32, and with a sidecar loop, which must replace it.

## Alternatives considered

- **Keep WAV for that one sound and say so in the report**: the issue offers it, and it never fails a build. The target's `out` names an `.m4a` or `.mp3` file whose extension tools such as `pkg/tooling/sizecheck` and `pkg/tooling/dlc` classify it by, so writing WAV bytes there would mislabel the asset, and changing the path behind the author's back breaks code that loads it by name; a build-time error with the one-line fix is explicit.
- **Check before keying, at prepare time**: a cache hit would then fail too, but finding the loop means decoding or scanning every audio source on every build, including the no-op ones; `DecodeWAV` is the only reader of `smpl`, and the build step already decodes.
- **A sidecar setting to drop the source loop on purpose**: it would let an author keep AAC for a WAV whose loop they do not want, but it adds a format field nobody has asked for; removing the `smpl` chunk from the source does the same today.

## Consequences

- A project that converted looping WAVs to AAC or MP3 now fails to build until each such sound's sidecar sets `format: wav` (or its source loses the loop); this is the intended surfacing of an existing loss, and the error says which file to change.
- The check runs when the target builds, so an output already built under the same key, with the same `Builder.Version`, stays up to date until its source, settings or Version change.
- `docs/public/en/cli.md` and `docs/public/zh/cli.md` state that a source loop needs `wav` output like a sidecar loop.
