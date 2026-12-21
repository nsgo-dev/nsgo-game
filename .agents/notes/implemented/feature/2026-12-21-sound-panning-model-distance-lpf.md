# Agent Note: Per-source 3D PanningModel and Mixer.SetListener3D distance low-pass contract

Status: implemented

## Problem

`pkg/sound` already ships a pure-Go HRTF binaural engine ([pure-Go HRTF binaural spatializer](2026-12-21-sound-hrtf-binaural.md)) and lock-free real-time pull-PCM software output ([real-time pull-PCM software output](2026-12-21-sound-realtime-software-output.md)), but three gaps remained for #4295:

1. Callers could only opt into HRTF globally on `Listener3D.SpatialMode` or `Mixer.SetSpatialMode` / `SetHeadphoneMode`; `Spatial3DOptions` and `SoftwareVoice` lacked a per-source `PanningModel` (`PanningEqualPower` default, `PanningHRTF`) mirroring Web Audio / Three.js `PositionalAudio`.
2. `Mixer.SetListener3D`, `Playback3D`, and the bilingual sound guides did not clearly separate live software-mixed distance low-pass filtering (`NewRealtimeMixer` / `Mixer.EnableSoftwareOutput`) from hardware `audio.Playback` voices (where `nsgo/audio.Playback` exposes only volume, pan, and rate without a per-voice filter).
3. `SoftwareVoice.Process` fed raw samples directly into its biquad low-pass filter on the stereo/equal-power path, so a single non-finite (`NaN`/`±Inf`) input sample could permanently poison `z1`/`z2` IIR state.

## Decision

Expose per-source `PanningModel` (`PanningEqualPower`, `PanningHRTF`) on `Spatial3DOptions` and `SoftwareVoice`, reconcile `Mixer.SetListener3D` / `Playback3D` contracts across code comments and bilingual docs, and harden `SoftwareVoice`'s low-pass path:

1. **Per-source `PanningModel` (`pkg/sound/hrtf.go`, `pkg/sound/software.go`, `pkg/sound/positional3d.go`, `pkg/sound/sound.go`)**:
   - `PanningModel` is a distinct `uint8` enum with `PanningEqualPower` (zero value, `"equalpower"`) and `PanningHRTF` (`"hrtf"`), keeping `SpatialMode.String()` (`"stereo"` / `"hrtf"`) and YAML `spatialMode` schemas untouched.
   - `SoftwareVoice.SetPanningModel` / `PanningModel` delegate directly to `SetSpatialMode` / `SpatialMode` so both APIs share one embedded `BinauralVoice` with zero extra per-voice memory or allocations.
   - `Mixer.requestedSpatialModeFor`, `Mixer.effectiveSpatialModeFor`, and `Mixer.effectiveListener3DFor` combine mixer, listener, and per-source `Spatial3DOptions.PanningModel`: any `Playback3D` specifying `PanningHRTF` runs binaural HRTF on software-mixed voices even when the mixer and listener default to `SpatialModeStereo`.
   - `Listener3D.Spatialize` skips flat `DefaultRearGain` when `l.SpatialMode == SpatialModeHRTF || opts.PanningModel == PanningHRTF`, while `Playback3D.recompute` clears `evalOpts.PanningModel` to `PanningEqualPower` whenever `l.SpatialMode != SpatialModeHRTF` so hardware `audio.Playback` voices and mono-mode playbacks never lose rear attenuation.

2. **Reconciled `Mixer.SetListener3D` and `Playback3D` distance low-pass contract (`pkg/sound/positional3d.go`, `docs/public/{en,zh}/sound.md`)**:
   - Doc comments and bilingual guides explicitly state that `Mixer.SetListener3D`, `Playback3D.SetPosition`, and `Playback3D.SetOptions` apply `CutoffHz` and HRTF live on software-mixed voices (`NewRealtimeMixer` / `Mixer.EnableSoftwareOutput`), while hardware `audio.Playback` voices apply live volume, pan, and Doppler rate and expose `Playback3D.CutoffHz()` for optional `SoftwareVoice` routing.

3. **Modulation-safe Cytomic TPT SVF distance low-pass, click-free mode crossfading, and mute hardening (`pkg/sound/software.go`, `pkg/sound/dsp.go`)**:
   - `SoftwareVoice` replaces its Transposed Direct Form II biquad with Andrew Simper's Cytomic TPT State Variable Filter (2-pole Butterworth `Q = 1/sqrt(2)`, 2 integrator states `ic1eq`/`ic2eq` per channel). It preserves the exact -3 dB Butterworth frequency response and -12 dB/oct rolloff while remaining strictly bounded with zero overshoot under arbitrary instantaneous `CutoffHz` jumps (such as camera teleports) and unconditionally stable down to arbitrarily small positive cutoffs. `computeBiquadCoeffs` in `pkg/sound/dsp.go` also guards ultra-low `alpha < 5e-8` cutoffs against double-pole unit-circle divergence (`zero: true` for `biquadLowPass`, bypass for other kinds) and uses `2*sin^2(w0/2)` to avoid `1 - cos(w0)` cancellation.
   - `SoftwareVoice` feeds its embedded `BinauralVoice` mono input ring continuously during stereo playback (~1 ns/frame, zero allocations) and crossfades live `SpatialModeHRTF <-> SpatialModeStereo` (`PanningHRTF <-> PanningEqualPower`) transitions over the HRTF crossfade window (~3 ms), including continuous progress reversal if toggled mid-fade. This eliminates both the `HRTF -> EqualPower` zero-gain dropout and the `EqualPower -> HRTF` 16–32 sample zero-ring gap.
   - `SoftwareVoice.process` sanitizes non-finite (`NaN`/`±Inf`) samples with `sanitizeSample32` before filtering, lets `EqualPower` / mono `SetGain(0)` finish its smooth ~2 ms gain ramp before taking the silent early return, and clears both SVF states and `binaural.ring` on silent early return so unmuting never leaks stale pre-mute audio.

## Alternatives considered

### Alias `PanningModel = SpatialMode`

Strongest argument: avoiding a second enum type keeps the type surface smaller.

Rejected because `SpatialModeStereo.String()` is contractually `"stereo"` (tested and used by `resource.BusLayout.SpatialMode`), whereas `PanningEqualPower.String()` is `"equalpower"`. Keeping `PanningModel` distinct preserves backwards compatibility on `SpatialMode` while giving per-source callers the exact `PanningEqualPower` / `PanningHRTF` vocabulary.

### Force all `Mixer` instances onto software output implicitly for hardware `Play3D`

Strongest argument: `hwPlayback` voices would gain live distance low-pass filtering without calling `EnableSoftwareOutput`.

Rejected for the same reasons recorded in [real-time pull-PCM software output](2026-12-21-sound-realtime-software-output.md): headless targets return `audio.ErrUnsupported` from `audio.NewOutput`, platform decoders handle compressed URIs without a Go decoder, and opting in via `NewRealtimeMixer` / `EnableSoftwareOutput` preserves compatibility.

## Consequences

- **Benefit**: Individual 3D sources can opt into `PanningHRTF` alongside equal-power sources on the same `Mixer` and `SoftwareVoice` with zero audio-thread allocations (`testing.AllocsPerRun == 0`), smooth click-free transitions, and live `SetListener3D` distance low-pass modulation.
- **Benefit**: `Mixer.SetListener3D` documentation and bilingual guides match runtime behavior for both software-mixed and hardware `audio.Playback` voices.
- **Cost**: `SoftwareVoice` exposes both `SpatialMode` (mixer/listener terminology) and `PanningModel` (per-source terminology) backed by the same underlying state.

## Verification

- `pkg/sound/hrtf_test.go`: `TestPanningModelSoftwareVoiceHRTFAndDistanceLowPass`, `TestPlayback3DPerSourcePanningHRTFAndLiveSetListener3DDistanceLowPass`, and `TestSoftwareVoiceAndPlayback3DLiveModeCrossfadeMuteAndSVFStability` verify `PanningModel` ITD (~0.6–0.7 ms) and HF head-shadow ILD at +90°, front/back and elevation spectral cues, smooth click-free azimuth/elevation sweeps and bidirectional `PanningHRTF <-> PanningEqualPower` crossfades (including mid-fade reversals) with `AllocsPerRun == 0`, live `Mixer.SetListener3D` distance low-pass modulation on 6 kHz vs 150 Hz tones, per-source `PanningHRTF` + `SetOptions` + `SetMono` + `StealFade` rear-gain consistency across software and hardware voices, mute->unmute stale-ring elimination and smooth EqualPower fade-out, rapid downward `SetCutoffHz` jump stability (`<= 1.25` peak), ultra-low `1e-12 Hz` cutoff stability on both `SoftwareVoice` and `LowPass`, NaN/Inf resistance, and `-race` safety.
- Verified with `gofmt -l`, `go tool nsgo check ./pkg/sound/...`, `go tool nsgo test ./pkg/sound -- -race`, `GOOS=js GOARCH=wasm go build ./pkg/sound/...`, `staticcheck`, `internal/repocheck`, `tools/changelog check`, and the DeepSeek agent note verification scripts.
