# Agent Note: afconvert gets a bitrate AAC allows

Status: implemented

## Problem

Without ffmpeg on macOS, `audioconv` passes the requested bitrate, 128 kbps by default, to `afconvert -b`, which refuses one above its limit for the sample rate and channel count with `Couldn't set audio converter property ('!dat')`. `game assets` and `game audio` therefore failed on such a sound, mono AAC at 22050 Hz for one, with no bitrate set.

## Decision

Lower the bitrate to the limit before running `afconvert` (`afconvertMaxAACBitrate`), for a default and a requested bitrate alike. ffmpeg's AAC encoder lowers one above its own limit too, so a `game.yaml` builds with either encoder.

Limits measured with macOS 26's `afconvert`, in kbps:

| Sample rate | Mono | Stereo |
|---|---|---|
| 8000 | 24 | 48 |
| 11025, 12000 | 32 | 64 |
| 16000 | 48 | 96 |
| 22050, 24000 | 64 | 128 |
| 32000 | 96 | 192 |
| 44100, 48000 | 256 | 320 |

It resamples other rates to a near one of these. The limits never fall as the rate rises, so the limit of the listed rate below is always accepted.

Only `ConvertToAAC` and `ConvertBuffer` called directly can meet more than two channels; `afconvert` allows those more than stereo, so their bitrate is not lowered.

## Alternatives considered

- **`afconvert -s 3`**: accepts any `-b`, but it is the variable bitrate strategy, which does not follow the bitrate.
- **Leaving `-b` out for the default**: fixes only the default and gives a different bitrate from ffmpeg's.
- **Refusing a bitrate above the limit**: the same `game.yaml` would build with ffmpeg and fail without it.

## Consequences

- A bitrate below what `afconvert` accepts, such as 8 kbps stereo, still fails; the error now names the bitrate.
- `ConvertToAAC` on a file reads it once more to learn its format when `afconvert` encodes; `ConvertBuffer` does not.
- `afconvert_test.go` checks the limits with a fake runner and has the real `afconvert` encode every rate.
