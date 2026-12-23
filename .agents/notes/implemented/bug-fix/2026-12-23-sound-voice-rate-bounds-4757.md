# Agent Note: Decouple voiceRate bounds from Min/MaxDopplerRatio

Status: implemented

## Problem

`pkg/sound`'s `voiceRate` helper clamped playback rates to `[MinDopplerRatio, MaxDopplerRatio]` (`[0.5, 2.0]`), originally chosen to match NSGo's old `audio.Voice.Rate` bounds (see [sound-emitters-pan-doppler-zones-1402](../feature/2026-12-02-sound-emitters-pan-doppler-zones-1402.md)). After NSGo widened `audio.Voice.Rate` to `[0.25, 4.0]` (`nsgo-dev/nsgo#5284`), `PlayHandle`, `Play2D`, `Play3D`, and the real-time software mixer still clamped pitched cues (such as a +16 semitone combo at `2^(16/12) ≈ 2.52`) to `[0.5, 2.0]`, causing pitched sounds to differ between plain `Effect.Play` and positional or software-mixed playback.

## Decision

- `voiceRate` in `pkg/sound/doppler.go` clamps voice playback rates to `[minVoiceRate, maxVoiceRate]` (`[0.25, 4.0]`), matching NSGo's `audio.Voice.Rate` bounds, with `<= 0` or non-finite values defaulting to `1`. This applies uniformly across `Playback` (`PlayHandle`), `Playback2D`, `Playback3D`, and real-time software-mixer voices (`rtPlayback`, `startSlot`, `startStreamSpatial`).
- `MinDopplerRatio` (`0.5`) and `MaxDopplerRatio` (`2.0`) remain unchanged as exported constants so Doppler pitch shifting stays bounded to ±1 octave without breaking callers, and their doc comments clarify that Doppler ratios clamp to `[0.5, 2.0]` while the final voice rate (base rate times Doppler ratio) clamps to `[0.25, 4.0]`.
- Because NSGo defines `MinSoundRate` and `MaxSoundRate` inside `internal/driver` rather than exporting them from `github.com/nsgo-dev/nsgo/audio`, `pkg/sound` mirrors them as unexported `minVoiceRate` and `maxVoiceRate` constants until NSGo exports public rate bounds.

## Alternatives considered

### Widen `MinDopplerRatio` and `MaxDopplerRatio` to `0.25` and `4.0`

Changing exported constant values is a breaking API change and lets extreme relative velocities shift Doppler pitch by ±2 octaves instead of the documented ±1 octave ceiling. Keeping Doppler clamping separate from voice-rate clamping preserves backward compatibility while letting musical/pitched cues use the full `[0.25, 4.0]` voice range.

### Widen `BlendMinRate` and `BlendMaxRate` in `pkg/sound/blend.go`

`BlendMinRate` (`0.5`) and `BlendMaxRate` (`2`) are also exported constants with dedicated blend-container tests. Leaving them unchanged avoids an unintended breaking change outside the scope of voice-rate clamping, while updating the blend guide wording so it does not claim `audio.Playback.SetRate` is limited to `0.5`–`2`.

## Consequences

- `Play`, `PlayHandle`, `Play2D`, `Play3D`, and software-mixer voices all accept the `[0.25, 4.0]` rate range, and combined base-rate × Doppler-ratio rates can reach `[0.25, 4.0]` instead of saturating at `[0.5, 2.0]`.
- `MinDopplerRatio`, `MaxDopplerRatio`, `BlendMinRate`, and `BlendMaxRate` keep their exported values (`apidiffcheck` clean).
- Until `go.mod` moves to an NSGo release containing `nsgo-dev/nsgo#5284`, hardware `audio.Sound.Play` calls still pass through NSGo's older `[0.5, 2.0]` clamp while `pkg/sound`'s handles and software mixer already honor `[0.25, 4.0]`.
- `minVoiceRate` and `maxVoiceRate` are mirrored locally in `pkg/sound/doppler.go` and should be replaced with NSGo's exported constants if `nsgo/audio` exposes them.
