# Agent Note: Pure-Go streaming Opus/FLAC/extended-WAV decoders, band-limited resampling, and multi-stem streaming

Status: implemented

## Problem

`pkg/sound` previously only decoded 16-bit signed linear PCM in `DecodeWAV`/`DecodePCM` (materializing the whole file into `[]float64`), lacked pure-Go streaming decoders for Ogg Opus, FLAC, and extended WAV formats (8/16/24/32-bit int and 32-bit IEEE float), relied on linear interpolation when resampling streamed audio (allowing Nyquist aliasing when downsampling, e.g. 96 kHz to 48 kHz), and fell back to separate `audio.Player` instances for long `InteractiveMusic` stems exceeding `audio.SoundLimits`, losing sample-locked stem phase alignment and software bus DSP (#4423).

## Decision

1. **Streaming interface (`AudioStream`) without breaking `PCMStream`**:
   - `pkg/sound/stream.go` already exports concrete struct `PCMStream` (lock-free SPSC float32 ring buffer used by `pkg/online/voice` and `Mixer.StreamEffect`). Replacing it with an interface would be a breaking change.
   - We therefore define `AudioStream` (`SampleRate() int`, `Channels() int`, `Frames() int64`, `ReadFrames(dst []float32) (int, error)`, `SeekFrame(frame int64) error`, `Close() error`) in `pkg/sound/audio_stream.go`, compile-time verified against `nsgo/audio/sequence.Reader`, and extend `*OggStream` to implement `AudioStream` while keeping its existing methods intact.
   - Malformed, truncated, unsupported, and out-of-range inputs return typed `*StreamError` values wrapping sentinel errors (`ErrInvalidStream`, `ErrTruncatedStream`, `ErrUnsupportedFormat`, `ErrNotSeekable`, `ErrSeekOutOfRange`) without panicking.

2. **Mature pure-Go, zero-cgo, WASM-compatible decoders**:
   - **Extended WAV** (`pkg/sound/wav_stream.go`, `pkg/sound/dsp.go`): `WAVStream` streams 8/16/24/32-bit integer PCM and 32-bit IEEE float (including `WAVE_FORMAT_EXTENSIBLE`) using a fixed 4 KiB raw byte buffer and O(1) `SeekFrame`. `DecodeWAV` and `DecodePCM` share the same format parser and sample decoders for full backward compatibility.
   - **FLAC** (`pkg/sound/flac_stream.go`): wraps `github.com/mewkiz/flac` (`v1.0.14`) using `flac.NewSeek` for seekable inputs (with intra-block frame skip for exact `SeekFrame`) and `flac.New` for non-seekable readers.
   - **Ogg Opus** (`pkg/sound/opus_stream.go`): wraps `github.com/thesyncim/gopus` (`v0.2.11`) and `github.com/thesyncim/gopus/container/ogg` (zero external dependencies, zero `unsafe` in codec core, SILK + CELT + Hybrid + multistream), handling 48 kHz canonical decode, `PreSkip`, `OutputGain`, EOS granule trimming, trailing-window frame count probing, and 80 ms RFC 7845 §4.5 seek preroll.

3. **Bounded-memory `StreamTrack` & band-limited windowed-sinc resampling (`pkg/sound/stream_track.go`)**:
   - Configurable 16–64 KiB lookahead ring buffer (`MinStreamRingBytes`..`MaxStreamRingBytes`, default 32 KiB) so heap usage stays constant regardless of track duration and `ReadFrames` runs with 0 allocs/op in steady state.
   - Polyphase 4-term Blackman-Harris windowed-sinc filter bank (`SincResampler`, 32 taps, 128 interpolated phases) scales its cutoff by `0.92 / step` when downsampling (`step > 1`), attenuating Nyquist aliases by >40 dB over linear interpolation on 96 kHz -> 48 kHz downsampling while using a direct copy fast path at 1:1.
   - Sample-accurate `LoopStart`/`LoopEnd` wrap-around rewinds the underlying `AudioStream` directly into the continuous ring buffer so the sinc kernel convolves smoothly across the loop boundary with zero clicks or gaps.

4. **Sample-locked multi-stem streaming (`pkg/sound/multistem.go`, `realtime_stream.go`, `sound.go`, `sections.go`, `interactive.go`)**:
   - `MultiStemStream` advances N `StreamTrack`s on a single output frame clock with atomic per-stem `SetStemVolume` + 5 ms click-free smoothing and atomic `SeekFrame`.
   - `rtStream` supports streaming any `AudioStream` / `MultiStemStream` through a bounded SPSC ring on `rtEngine`.
   - `Music` gains `PlayStream`, `PlayStreamLooped`, `PlayStems`, `SetStemVolume`, and `StemVolume`; `InteractiveMusic` gains `InteractiveOptions.OpenStream`, `RingBytes`, and `SetStreamOpener`, launching streamable clips (disk/`fs.FS` or in-memory WAV/FLAC/Opus/Vorbis) as a single sample-locked `MultiStemStream` software voice when `Mixer.SoftwareOutputEnabled()` is true.

## Alternatives considered

### Replace `PCMStream` struct with an interface

Strongest argument: matches the draft identifier in #4423. Rejected because `PCMStream` is already an exported concrete struct actively used by `pkg/online/voice/client.go`, `Mixer.StreamEffect`, and `docs/public/{en,zh}/voice.md`; replacing it would break downstream callers.

### Use `github.com/pion/opus` instead of `github.com/thesyncim/gopus`

Strongest argument: widely known Pion organization package. Rejected because `github.com/thesyncim/gopus@v0.2.11` has zero external dependencies, ships a complete RFC 6716/8251 SILK+CELT+Hybrid+multistream decoder and a seekable RFC 7845 `container/ogg` demuxer in one module, and runs zero-alloc hot paths on Go 1.27+ and `GOOS=js GOARCH=wasm`.

## Consequences

- Benefit: games can stream multi-minute Opus, FLAC, Vorbis, and 24/32-bit WAV music and multi-stem adaptive scores in bounded RAM with anti-aliased resampling and zero phase drift across stems.
- Cost: adds two pure-Go dependencies (`github.com/mewkiz/flac@v1.0.14` and `github.com/thesyncim/gopus@v0.2.11`) to `go.mod`.
- Related: builds on `internal/oggvorbis` and `pkg/sound/realtime_stream.go`.

## Verification

- `pkg/sound/streaming_codecs_test.go`: `TestExtendedWAVStreamAndDecodeWAV`, `TestFLACStreamAndSeek`, `TestOggOpusStreamAndSeek`, `TestSincResamplerAttenuatesNyquistAlias96kTo48k`, `TestStreamTrackSampleAccurateLoopZeroClicks`, `TestStreamTrackBoundedMemoryMultiMinuteZeroAllocs`, `TestMultiStemSampleLockedOver10kFrames`, `TestMusicAndInteractiveMultiStemSoftwareStreaming`, `TestMalformedAndTruncatedStreamsReturnTypedErrors`, and `FuzzOpenStream`.
- `go tool nsgo check ./pkg/sound`, `go tool nsgo test ./pkg/sound -- -race -count=1`, `GOOS=js GOARCH=wasm go build ./pkg/sound/...`, `staticcheck`, changelog check, and agent-note verification scripts.
