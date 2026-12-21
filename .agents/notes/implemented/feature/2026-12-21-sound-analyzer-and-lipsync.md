# Agent Note: Real-time FFT/LUFS audio analyzer and viseme lip-sync bridge

Status: implemented

## Problem

`pkg/sound` previously exposed only raw bus sidechain taps with no real-time FFT magnitude spectrum, band-energy or spectral-flux onset detection, per-channel RMS/true-peak or ITU-R BS.1770 LUFS loudness metering, or viseme classification. Visual novel portraits (`pkg/vn`) represented speech as a binary `Speaking bool` with a single static `Frame`, and `pkg/cutscene` fired `TrackSound` via `OnSound` without driving 3D morph targets or portrait lip-sync curves during live playback or deterministic `Seek`.

## Decision

Implement a pure-Go, zero-allocation real-time analyzer in `pkg/sound` (complemented by the lightweight Web Audio-style `sound.Analyser` in [Real-time FFT Analyser in pkg/sound](2026-12-21-sound-realtime-fft-analyser-4294.md)) and connect its live and offline viseme curves across `pkg/scenemodel`, `pkg/vn`, and `pkg/cutscene` without introducing new third-party dependencies or import cycles:

1. **Real-time `sound.Analyzer` and offline `sound.AnalyzeVisemes` (`pkg/sound/analyzer.go`, `pkg/sound/software.go`)**:
   - `Analyzer` implements `BusEffect`, `StatefulBusEffect`, and `EffectInstance` as a non-destructive passthrough tap, and attaches per voice via `SoftwareVoice.SetAnalyzer`.
   - Audio-thread analysis runs with zero heap allocations (`testing.AllocsPerRun == 0`): precomputed periodic Hann window, bit-reversal table, and twiddle factors drive an in-place pure-Go radix-2 FFT (256–4096); Parseval-normalized band RMS energies and an adaptive half-wave rectified spectral-flux detector report onsets (`Onset`, `OnsetFlux`, `OnsetCount`).
   - Metering computes per-channel sliding-window RMS, 4x oversampled true-peak (reusing `lanczos4Phases` from `pkg/sound/dsp.go`), and ITU-R BS.1770-4 K-weighted momentary (400 ms) and short-term (3 s) LUFS using bilinear-transformed K-weighting biquad coefficients derived for arbitrary sample rates rather than hardcoded 48 kHz constants.
   - Wait-free SPSC triple buffering (`analyzerExchange`) transfers snapshots from the single audio writer to engine-goroutine readers (`Snapshot` and zero-alloc `SnapshotInto`) with strict happens-before ordering via `atomic.Uint32.Swap`, keeping `-race` clean and preventing audio-thread blocking. `Instance(sampleRate, channels)` publishes a fresh `*analyzerExchange` via `atomic.Pointer` so live bus effect replacement never races with readers, and `Analyzer.Reset()` (also invoked by `SoftwareVoice.Reset()`) increments an atomic `resetEpoch` so readers immediately observe silence while attached and standalone processors clear state in place with zero allocations on their next `Process` call.
   - A shared `visemeEstimator` classifies speech into the 15 standard visemes (`sil`, `PP`, `FF`, `TH`, `DD`, `kk`, `CH`, `SS`, `nn`, `RR`, `aa`, `E`, `ih`, `oh`, `ou`), continuous `JawOpen`, and speech `Envelope` from spectral sub-bands and formant centroids, powering both live `Analyzer` and deterministic offline `AnalyzeVisemes` / `AnalyzePCMVisemes` / `AnalyzeWAVVisemes` returning random-access `VisemeTrack` curves.

2. **3D morph lip-sync binder (`pkg/scenemodel/lipsync.go`)**:
   - `scenemodel.LipSyncBinder` maps `sound.VisemeWeights` onto named morph targets on `*scenemodel.Drawable` or `*render3d.GPUMorphMesh` (importing `pkg/sound` cleanly with no cycle, since `pkg/cutscene` imports both `pkg/scenemodel` and `pkg/sound`).
   - Provides `LipSyncPresetAuto`, `LipSyncPresetOculus`, `LipSyncPresetVRM`, and `LipSyncPresetARKit` presets, custom per-viseme target overrides, attack/release exponential smoothing (`Apply`), immediate snapping for seeking (`ApplyImmediate`), zero-alloc live analyzer polling (`ApplyAnalyzer`), and preservation of unrelated morph targets (such as eye blinks).

3. **Visual novel and cutscene bridges (`pkg/vn`, `pkg/cutscene`)**:
   - `vn.Character` and `vn.Expression` gain optional `visemeFrames` and `mouthFrames` YAML fields (validated against canonical viseme names and `Cast.CheckFrames`, omitted when unset for backwards compatibility). `vn.Portrait` exposes `BaseFrame`, `Viseme`, and `JawOpen` while updating `Frame` in `Presenter.Update` and `Presenter.SeekVoice` from `VoiceClip.Visemes` / `VisemeVoicePlayer`, `Options.VisemeTracks`, or live `Options.VoiceAnalyzer`.
   - `cutscene` permits optional `target` on `TrackSound` tracks and clips (reusing the existing `Track.Target` and `Clip.Target` fields without altering the v2 YAML schema shape). `TimelineTarget` adds `LipSync`, `LipSyncOptions`, `VisemeTracks`, `LoadVisemes`, `VoiceAnalyzer`, and `OnVisemes`; `TimelinePlayer` auto-binds 3D morph drawables, decodes WAVs from `FS` when available, runs lip-sync right after `evalAnimations` so unrelated `morph.*` animation tracks survive, uses `ApplyImmediate` on `Seek` for bit-identical scrubbing, and restores initial weights on `Reset`.

## Lock-free snapshot invariants

- `analyzerInstance.Process` **must** never acquire a mutex, allocate heap memory, or mutate input PCM samples.
- Only one audio writer may call `publishWriteSlot()` per `*analyzerExchange`; replacing bus effects via `Analyzer.Instance` **must** allocate a fresh `*analyzerExchange` and publish it via `Analyzer.exchange.Store` so concurrent readers never observe torn slice headers.
- `cutscene.TimelinePlayer.Seek` **must** evaluate precomputed `VisemeTrack` curves via `LipSyncBinder.ApplyImmediate` rather than stateful attack/release smoothing so seeking forward, backward, or repeatedly to the same timestamp produces identical morph weights.

## Alternatives considered

### Seqlock double buffer instead of a wait-free triple buffer

Strongest argument: a 2-slot seqlock uses 33% less snapshot memory than 3 pre-allocated slots.

Rejected because Go's `-race` detector flags optimistic torn reads in a seqlock as data races even when the reader retries; a wait-free SPSC triple buffer using `atomic.Uint32.Swap` establishes strict happens-before edges with zero audio-thread blocking and passes `-race` cleanly.

### Place `LipSyncBinder` in `pkg/cutscene` or `pkg/render3d`

Strongest argument: putting `LipSyncBinder` in `pkg/cutscene` avoids adding a `pkg/sound` import to `pkg/scenemodel`; putting it in `pkg/render3d` keeps it next to `GPUMorphMesh`.

Rejected because gameplay NPCs need `LipSyncBinder` on `*scenemodel.Drawable` without importing `pkg/cutscene`, and `pkg/render3d` is a low-level GPU rendering package that should not depend on `pkg/sound` or `scenemodel.Drawable`. Placing it in `pkg/scenemodel` allows both standalone 3D gameplay use and `pkg/cutscene` integration with a clean acyclic dependency graph.

### Add a separate `kind: lipsync` cutscene track instead of extending `TrackSound`

Strongest argument: a dedicated track kind isolates lip-sync parameters in YAML.

Rejected because lip-sync is inherently synchronized with a voice audio clip's start time, duration, and source path; reusing optional `target` on `TrackSound` avoids duplicating clip timing across two tracks and requires no breaking cutscene v2 schema additions.

## Consequences

- **Benefit**: Pure-Go, zero-alloc FFT, band energies, spectral-flux onsets, RMS, 4x true-peak, and arbitrary-rate ITU-R BS.1770 LUFS metering work across every NSGo platform, and both 2D VN portraits and 3D morph rigs gain automatic live and seek-deterministic lip-sync.
- **Benefit**: Existing `sound.Mixer`, `vn.Cast`, `vn.Presenter`, and `cutscene.TimelinePlayer` callers remain fully backwards-compatible when lip-sync fields are unset.
- **Cost**: Each `Analyzer` allocates three snapshot slots and FFT/loudness scratch buffers (~15–60 KB depending on `FFTSize` and channel count) at construction time.
- **Cost**: Lightweight spectral-band/formant viseme estimation trades neural phoneme-model precision for deterministic, zero-dependency, real-time pure-Go execution; games needing studio-baked phoneme timing can supply custom `VisemeTrack` frames directly.

## Verification

- `pkg/sound/analyzer_test.go`: verifies pure-sine FFT bin frequencies/magnitudes, RMS/4x true-peak/ITU-R BS.1770 momentary & short-term LUFS within ±0.5 dB across 22.05–96 kHz and FFT sizes 256–4096, inter-sample true-peak detection, spectral-flux onset detection, `testing.AllocsPerRun == 0` for `Analyzer.Process`, `SoftwareMixer.Mix`, `SoftwareVoice.Process`, and `SnapshotInto`, `-race` concurrent stress reads, and deterministic live/offline viseme separation (`sil` vs `aa`/`JawOpen` vs `SS`).
- `pkg/scenemodel/lipsync_test.go`: verifies Oculus/VRM/ARKit/Auto presets, custom overrides, attack/release smoothing, preservation of unrelated morph targets, `Reset`, and live `Analyzer` bridging.
- `pkg/vn/lipsync_test.go`: verifies `Cast` YAML round-trip and validation for `visemeFrames`/`mouthFrames`, `CheckFrames`, and `Presenter.Update`/`SeekVoice` portrait frame animation from both `VisemeTrack` and live `VoiceAnalyzer`.
- `pkg/cutscene/timeline_lipsync_test.go`: verifies `TrackSound` `target` round-trip, automatic 3D morph lip-sync from WAV files during `Update` and deterministic `Seek`, `Reset`, `OnVisemes`, and live `VoiceAnalyzer` mode.
