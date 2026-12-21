# Agent Note: Pure-Go HRTF binaural 3D spatializer and headphone mode

Status: implemented

## Problem

3D voice spatialization in `pkg/sound` (`pkg/sound/positional3d.go` and `pkg/sound/software.go`) reduced every 3D direction to a 1D equal-power stereo pan (`dir.dot(right)`) plus a flat rear multiplier (`DefaultRearGain = 0.7`). On headphones, there was no interaural time difference (ITD), no frequency-dependent interaural level difference (ILD), and no front/back or vertical elevation pinna spectral cue, leaving sounds in front, behind, above, and below nearly indistinguishable. Neither `pkg/sound/registry.go`, `pkg/resource/buses.go`, nor `pkg/save/settings.go` exposed a binaural/HRTF spatialization mode.

## Decision

Add an opt-in, pure-Go, zero-allocation real-time HRTF binaural spatializer built cleanly on top of [real-time pull-PCM software output](2026-12-21-sound-realtime-software-output.md) (`pkg/sound/hrtf.go`), with headphone/binaural toggles across `Listener3D`, `SoftwareVoice`, `SoftwareMixer`, `Mixer`, `resource.BusLayout`, and `save.AudioSettings`:

1. **Minimum-phase spherical HRIR dataset and explicit fractional-delay ITD (`HRTFDataset`, `DefaultHRTFDataset`, `NewHRTFDataset`)**:
   - `DefaultHRTFDataset(sampleRate)` builds and caches per sample rate an immutable spherical grid of 64-tap minimum-phase HRIR FIR filters across 13 elevation rings (`-90°..+90°` in `15°` steps, azimuth-invariant poles at `±90°`) and 24 azimuths (`-180°..+165°` in `15°` steps wrapping across `±180°`).
   - Each grid point's magnitude spectrum models KEMAR-calibrated psychoacoustics (Brown-Duda spherical-head diffraction shadow for frequency-dependent ILD, forward concha resonance and rear pinna flange shadowing for front/back separation, elevation-tracking pinna notches, Blauert overhead band emphasis, and below-horizon torso shadowing) and is reconstructed to a strictly causal minimum-phase FIR via a pure-Go 256-point radix-2 real-cepstrum FFT. Front-horizon `(0°, 0°)` passband loudness is normalized to unity so toggling stereo vs HRTF stays loudness-matched.
   - `NewHRTFDataset` lets callers supply custom SOFA/KEMAR-measured minimum-phase HRIR grids on the same engine.
   - ITD is separated from the minimum-phase HRIRs using the Woodworth-Schlosberg spherical-head formula (`DefaultHRTFHeadRadius = 0.0875 m`, yielding `~0.656 ms` at `±90°` azimuth and `0 ms` on the median plane and poles) with symmetric base delay so both ears stay `>= 1` sample delay across the median plane.

2. **Bilinear spherical interpolation, 4-point Lagrange fractional delay, and click-free crossfading (`BinauralVoice`, `SoftwareVoice`, `Binaural`)**:
   - `HRTFDataset.Interpolate` performs zero-allocation bilinear spherical interpolation across adjacent elevation and azimuth grid cells. Because all HRIRs are minimum-phase, linear interpolation is phase-coherent without comb-filtering notches.
   - Each ear's fractional ITD delay is folded into the interpolated 64-tap HRIR via a 4-point cubic Lagrange kernel once per direction update (`67`-tap pre-shifted FIR), keeping the per-sample audio loop a single integer-indexed dot product over a 512-sample power-of-2 ring buffer (`testing.AllocsPerRun == 0`).
   - Direction or mono-mode changes crossfade cleanly from the previous filter/delay pair to the new pair over `crossfadeSamples` (default `~3 ms`). Updates arriving mid-crossfade latch as pending and begin cleanly on the next sample once the active fade finishes, guaranteeing continuous `C0` output across arbitrary block sizes, `360°` azimuth wraps, pole crossings, and abrupt `180°` teleports.
   - `SoftwareVoice` embeds a `BinauralVoice` value (initialized in `NewSoftwareVoice` for stereo streams) so switching `SpatialMode` on the audio thread never allocates heap memory. `Binaural(azimuthDeg, elevationDeg)` exposes the same engine as a built-in `BusEffect` and `StatefulBusEffect` (`"binaural"` reserved in `pkg/sound/registry.go`).

3. **Headphone toggles, real-time mixer integration, YAML bus layouts, and mono accessibility bypass**:
   - `SpatialMode` (`SpatialModeStereo` default, `SpatialModeHRTF` opt-in) is exposed on `Listener3D.SpatialMode`, `SoftwareVoice.SetSpatialMode`, `SoftwareMixer.SetSpatialMode`/`SetHeadphoneMode`, and `Mixer.SetSpatialMode`/`SetHeadphoneMode`. `Listener3D.Spatialize` populates `Spatial3D.AzimuthDeg` and `Spatial3D.ElevationDeg` and skips the flat `DefaultRearGain` multiplier when `Listener3D.SpatialMode == SpatialModeHRTF`. `Mixer` computes an effective `Listener3D` copy whose `SpatialMode` is `SpatialModeHRTF` only when software output is enabled, the voice is software-backed, HRTF is requested, and mono mode is off—preventing rear double-attenuation under `SetHeadphoneMode(true)` while preserving `DefaultRearGain` under mono or hardware playback.
   - `rtVoiceSlot` stores `spatialMode` (requested HRTF mode), `azimuthDeg`, and `elevationDeg` atomically before enqueuing `rtCmdStartVoice` (for both live `Play3D` and one-shot `PlayAt3D`), and `rtEngine.render` routes `SpatialModeHRTF` voices through `BinauralVoice` even while `mono` is active so live `HRTF <-> mono` toggles crossfade click-free with a warm ring buffer while unprimed mono voices start with zero ITD lag.
   - `resource.BusLayout` adds optional `spatialMode` (`stereo` or `hrtf`, applied by `Apply` and `ApplySoftware`) and `BusEffect.Binaural` (`azimuthDeg` in `[-180, 180]`, `elevationDeg` in `[-90, 90]`). `save.AudioSettings` adds `HeadphoneMode` (`headphone_mode`), applied by `save.Apply` to `SettingsTargets.Sound`.
   - When mono accessibility mode is active (`BinauralVoice.SetMono(true)`, `SoftwareVoice.SetMono(true)`, `SoftwareMixer.SetMono(true)`, `Mixer.SetMono(true)`, or `core.Env.MonoAudio`), HRTF filtering and ITD delay are cleanly bypassed (outputting uncolored center mono `L == R` with zero ITD lag) so summing to mono never introduces comb-filtering artifacts. `Mixer.apply` also synchronizes `audio.SetMonoOutput(cx, m.Mono())` (workaround for `nsgo-dev/nsgo#5234`).

## Real-time audio invariants

- `BinauralVoice.Process`, `BinauralVoice.ProcessMono`, `SoftwareVoice.Process`, and `rtEngine.render` **must** allocate zero heap memory (`testing.AllocsPerRun == 0`) even while sweeping azimuth/elevation continuously or toggling `SpatialMode` / `Mono` live.
- `startVoiceSpatial` **must** store initial `spatialMode`, `azimuthDeg`, and `elevationDeg` atomically into the voice slot before pushing `rtCmdStartVoice` onto `rtCommandRing`, preventing a one-block spatial jump on voice start.
- Mono accessibility mode **must** bypass HRTF ITD and FIR processing before stereo downmix rather than summing HRTF-delayed left and right channels.

## Alternatives considered

### Embed a raw uncompressed measured HRIR float table in Go source

Strongest argument: shipping pre-recorded raw KEMAR impulse responses directly avoids runtime FFT initialization.

Rejected because storing raw multi-rate FIR tables bloats the Go module zip against `TestRootModuleZipFitsBudget`, introduces sample-rate mismatch artifacts on non-44.1/48 kHz streams, and requires carrying third-party dataset notices. Synthesizing a KEMAR-calibrated minimum-phase HRIR grid via real cepstrum once per sample rate keeps the source compact (~5 KB), supports arbitrary sample rates cleanly with zero aliasing, and still permits measured SOFA/KEMAR tables via `NewHRTFDataset`.

### Interpolate raw (non-minimum-phase) HRIRs directly without separating ITD

Strongest argument: skipping explicit fractional-delay ITD lines avoids managing separate delay offsets.

Rejected because linearly interpolating two raw HRIRs whose arrival peaks differ by several samples causes severe comb-filtering notches during azimuth sweeps and breaks sample-rate scaling. Separating minimum-phase HRIRs from an explicit Woodworth-Schlosberg fractional-delay ITD line eliminates interpolation comb artifacts and keeps ITD accurate across all sample rates.

### Apply per-sample variable fractional delay inside the FIR loop

Strongest argument: ramping delay sample-by-sample avoids filter crossfade buffers.

Rejected because 4-point fractional interpolation inside a 64-tap FIR loop multiplies per-sample arithmetic by 4x and introduces audible Doppler pitch bends on sudden source teleports. Pre-convolving the 4-point cubic Lagrange kernel into a 67-tap integer-indexed FIR per direction update with smooth dual-filter crossfading keeps steady-state playback single-loop fast and handles both continuous sweeps and sudden teleports without clicks or pitch glitches.

## Consequences

- **Benefit**: Headphones users gain physically grounded 3D localization (0.656 ms ITD at ±90°, frequency-dependent head-shadow ILD, front/back pinna separation, and elevation cues) in pure Go with zero C dependencies, zero audio-thread allocations, and clean mono accessibility bypass.
- **Benefit**: Strictly additive API across Stable packages (`pkg/sound`, `pkg/save`) and schema-validated YAML support in `pkg/resource`.
- **Cost**: Each `SoftwareVoice` embeds a `BinauralVoice` (~3 KB), adding ~750 KB to a 256-slot `rtEngine` voice pool so runtime mode toggles never allocate.
- **Cost**: `nsgo/audio` currently exposes `audio.SetMonoOutput(cx, on)` without a public getter (`nsgo-dev/nsgo#5234`), so HRTF bypass tracks `Mixer.Mono()` (explicit `SetMono` and `core.Env.MonoAudio`) while pushing changes to `audio.SetMonoOutput`; direct callers of `audio.SetMonoOutput` should toggle mono through `Mixer.SetMono`.

## Verification

- `pkg/sound/hrtf_test.go`: verifies `~0.656 ms` ITD and monotonically frequency-dependent ILD at `±90°` azimuth, measurably distinct front-vs-back and above-vs-below spectral transfer functions, azimuth-invariant zenith/nadir poles, click-free continuous `360°` azimuth and `-90°..+90°` elevation sweeps and abrupt `180°` teleports, `testing.AllocsPerRun == 0` across `BinauralVoice`, `SoftwareVoice`, and concurrent `-race` `Mixer.RenderSoftware`, mono bypass across `BinauralVoice`/`SoftwareVoice`/`SoftwareMixer`/`Mixer`/`core.Env.MonoAudio`, `Binaural` bus effect, custom `NewHRTFDataset`, and multi-sample-rate operation (`8..96 kHz`).
- `pkg/sound/example_test.go`: `ExampleBinauralVoice` verifies runnable deterministic HRTF ITD and ILD output.
- `pkg/resource/buses_extra_test.go` and `pkg/resource/clone_test.go`: verify `BusLayout.SpatialMode` and `BusEffect.Binaural` parsing, validation, cloning, deterministic YAML round-trip, `formattest.Run`, and `ApplySoftware`.
- `pkg/save/settings_test.go`: verifies `AudioSettings.HeadphoneMode` JSON round-trip and `save.Apply` wiring to `sound.Mixer.HeadphoneMode()`.
- Verified with `gofmt -l`, `go tool nsgo test ./pkg/sound/... ./pkg/resource/... ./pkg/save/...` (and `-- -race`), `staticcheck`, `internal/repocheck`, `tools/gameschema -check`, `tools/changelog check`, and the DeepSeek agent note verification scripts.
