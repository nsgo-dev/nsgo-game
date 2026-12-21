# Agent Note: Real-time FFT Analyser in pkg/sound

Status: implemented

## Problem

`pkg/sound` already offers `sound.Analyzer` (see [Real-time FFT/LUFS audio analyzer and viseme lip-sync bridge](2026-12-21-sound-analyzer-and-lipsync.md)) for integrated ITU-R BS.1770 LUFS loudness, 4x true-peak, onset detection, and speech viseme classification, but games building audio-reactive shaders, particles, music visualizers, beat detectors, or VU meters lacked a lightweight Web Audio `AnalyserNode`-style API supporting configurable `FFTSize` across 32–16384, selectable Hann/Blackman/rectangular windows, `[MinDB, MaxDB]` normalized `[0, 1]` and dBFS frequency arrays, chronological time-domain waveform snapshots, arbitrary `[minHz, maxHz]` `BandEnergy` queries, linear `RMS`/`Peak` meters, and direct `Push`/`PushMono` ingestion.

## Decision

Add `sound.Analyser` in `pkg/sound/analyser.go` (and `SoftwareVoice.SetAnalyser` / `Analyser` in `pkg/sound/software.go`) as a pure-Go, zero-allocation, bit-transparent real-time audio analysis tap:

1. **Precomputed pure-Go radix-2 Cooley-Tukey FFT (`FFTSize` 32–16384)**:
   - `newAnalyserFFTPlan` reuses the existing package-internal `fftPlan.forward` radix-2 engine with precomputed bit-reversal indices, twiddle cosines/sines, and selectable periodic `WindowHann` (default), `WindowBlackman`, or `WindowRect` windows.
   - Single-sided bin magnitudes (`FrequencyBinCount() == FFTSize / 2`) are coherent-gain normalized (`1 / sum(w)` at DC, `2 / sum(w)` for AC bins) so a bin-aligned sine of amplitude `A` reports `20*log10(A)` dBFS across all three windows and `WindowRect` satisfies exact Parseval energy conservation.
   - The FFT and one smoothing step run at every `HopSize` boundary of the input stream (default `FFTSize/4`, clamped to `[1, FFTSize]`), never once per `Process`/`Push` call, so the smoothing time constant `-HopSize / (SampleRate * ln(Smoothing))` and the audio-thread FFT cost are independent of the host block size.
   - Linear magnitudes are exponentially smoothed (`Smoothing` in `[0, 1)`, default `0.8`, explicit `0` via `HasSmoothing` or `DefaultAnalyserOptions()`), converted to finite dBFS floored at `MinDB` (default `-100`), and linearly normalized over `[MinDB, MaxDB]` (default `[-100, -30]`) into `[0, 1]`.

2. **Ring-buffered waveform and multi-channel RMS/Peak**:
   - Interleaved multi-channel inputs are downmixed to mono for the FFT and `TimeDomainData`, while per-frame mean-square energy and max-abs peak are stored across all channels in power-of-two circular buffers of length `FFTSize`.
   - Every sample is sanitized (`NaN`/`±Inf` mapped to `0`, extreme finite magnitudes clamped) before entering ring buffers or FFT smoothing, preventing permanent `NaN` poisoning and floating-point running-sum drift.

3. **Wait-free SPSC triple buffering and bit-transparent mixer/voice tapping**:
   - `Analyser` implements `BusEffect`, `StatefulBusEffect`, and `EffectInstance` without mutating any sample bit, and exposes `Push(interleaved []float32)` and `PushMono(samples []float32)` for standalone callers.
   - `analyserExchange` bridges the single audio writer and concurrent engine/UI readers via `atomic.Uint32.Swap` triple buffering and an atomic `resetEpoch`, guaranteeing `-race` safety and `testing.AllocsPerRun == 0` on `Process`, `Push`, `PushMono`, `Reset`+`Process`, `FrequencyData`, `FrequencyDataDB`, `TimeDomainData`, `AverageFrequency`, `BandEnergy`, `RMS`, and `Peak`.

## Invariants

- `analyserInstance.Process` and `processMono` **must** never mutate input buffers, allocate heap memory, or acquire locks.
- `Analyser.Instance(sampleRate, channels)` **must** publish a fresh `*analyserExchange` via `atomic.Pointer.Store` so attaching to a `SoftwareMixer` bus or `SoftwareVoice` updates `SampleRate()` and `Channels()` atomically without racing readers.
- Spectrum updates and smoothing **must** advance only on `HopSize` boundaries so splitting the same stream into different block sizes yields bit-identical `FrequencyData`.
- `Analyser.Reset()` **must** immediately present silence (`0` for normalized/waveform/scalar queries, `MinDB` for `FrequencyDataDB`) to concurrent readers while clearing writer-side ring buffers and smoothing arrays in place on the next write.

## Alternatives considered

### Fold all Web Audio methods directly onto `sound.Analyzer`

Strongest argument: having a single analyzer type avoids parallel `Analyzer` and `Analyser` names in `pkg/sound`.

Rejected because `sound.Analyzer` is an always-on broadcast loudness + 4x oversampled Lanczos-4 true-peak + 15-viseme pipeline coupled to `AnalyzerSnapshot`, `pkg/scenemodel`, `pkg/vn`, and `pkg/cutscene`, whereas issue #4294 specifically requires the `sound.Analyser` type name, `FFTSize` up to 16384, selectable window functions, `[MinDB, MaxDB]` normalized queries, and lightweight zero-overhead DSP without K-weighting, oversampling, or viseme classification per block.

### Mutex-protected shared buffers instead of a wait-free triple buffer

Strongest argument: guarding a single set of spectrum and waveform slices with a `sync.Mutex` cuts memory footprint by two thirds.

Rejected because acquiring a mutex on the audio render path risks priority inversion and audio glitches whenever UI goroutines read spectrum arrays; triple buffering keeps the audio path strictly wait-free while passing Go's `-race` detector cleanly.

## Consequences

- **Benefit**: Games and visualizers gain a familiar, zero-dependency, zero-allocation `sound.Analyser` for real-time FFT spectrum, waveform, arbitrary-band energy, and linear RMS/peak metering across native and `js/wasm` targets.
- **Benefit**: Audio buffers remain bit-identical when tapped on `SoftwareMixer` buses or `SoftwareVoice` instances.
- **Cost**: `pkg/sound` now carries both `Analyzer` (LUFS/true-peak/onset/visemes) and `Analyser` (lightweight Web Audio-style FFT/waveform/band-energy/RMS/peak); documentation distinguishes their roles explicitly.
- **Cost**: Each `Analyser` pre-allocates three snapshot slots and FFT scratch buffers at construction time (~30–250 KB depending on `FFTSize`).

## Verification

- `pkg/sound/analyser_internal_test.go`: verifies exact Parseval identity (`sum |x[n]|^2 == (1/N) sum |X[k]|^2`) across FFT sizes 32–16384 including Nyquist energy.
- `pkg/sound/analyser_test.go`: verifies bin-aligned and off-bin sine localization across FFT sizes 128–4096, public-API Parseval conservation and window coherent gain/sidelobe ordering, exponential smoothing attack/decay curves (`0`, `0.5`, `0.8`), bit-identical spectra across block sizes 1–2048, bass/mid/treble `BandEnergy` separation, `RMS`/`Peak` (including opposite-phase stereo), `TimeDomainData` wraparound ordering, bit-identical `SoftwareMixer` bus and `SoftwareVoice` pass-through, `testing.AllocsPerRun == 0`, `-race` concurrent stress, and `NaN`/silence/invalid-option sanitization.
