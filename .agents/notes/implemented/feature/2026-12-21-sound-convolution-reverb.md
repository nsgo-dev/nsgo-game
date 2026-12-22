# Agent Note: Convolution reverb bus effect that loads impulse response files

Status: implemented

## Problem

`pkg/sound` had one reverb, the Freeverb-style `Reverb(roomSize, damping, wet)`, whose rooms differ mostly in tail length, so a stone hall, a carpeted bedroom and a cave sound alike. `kiln acoustics -ir` bakes a per-room impulse response (IR) WAV from a level's geometry and materials, but a game had nowhere to load it: no convolution effect, no bus layout or `game.yaml` effect that names an IR file, and zone sends that changed in steps once per game frame, which a reverb bus turns into clicks when the listener walks between rooms (#4144).

## Decision

- **Effect** (`pkg/sound/convolution.go`, `pkg/sound/fft.go`): `Convolution(ir *ImpulseResponse, wet float64) BusEffect` is a uniformly partitioned overlap-save FFT convolution with a frequency-domain delay line. `ConvolutionPartitionFrames` is 256, so the wet path lags the dry one by 256 frames and every 256-frame block costs one real FFT, one inverse FFT and one complex multiply-add per partition and bin. Spectra are stored as split float32 real and imaginary slices and accumulated in float64; this layout measured 2.75 times faster than `[]complex128` on the 2 s stereo benchmark.
- **Impulse responses**: `ImpulseResponse{SampleRate, Channels, Samples}` lives in `pkg/sound`. `DecodeImpulseResponse` reads mono or stereo 8/16/24/32-bit PCM and 32/64-bit float WAV, plain or `WAVE_FORMAT_EXTENSIBLE`, up to `MaxImpulseResponseDuration` (10 s, Kiln's cap); `LoadImpulseResponse(fsys, path)` reads one from an `fs.FS`. `Convolution` copies the IR, and its `Instance(sampleRate, channels)` builds and caches per rate and bus layout a kernel: resampled with a tabulated Blackman-windowed sinc (cutoff at the lower Nyquist), scaled so the louder channel has unit energy, then partitioned and transformed. A mono IR serves every channel, a stereo IR convolves each channel with its own side, and a mono bus gets their average. An IR that fails `Validate` makes the effect a bypass, like the other effects' unusable parameters. Each channel counts its consecutive all-zero input partitions; once that exceeds the partition count, every window in the delay line is silent, so a block clears its delay-line slot and output and skips both transforms and the multiply-add, and an idle room bus costs almost nothing.
- **Formats**: `busLayout` resources (`resource.ConvolutionEffect`) and `game.yaml` `audio.buses` (`project.Convolution`) gain `convolution: {ir, wet}`, with `ir` a project-relative slash path. Validation refuses an invalid path or a wet outside [0, 1]. `BusLayout.LoadImpulseResponses(fsys)` and `File.LoadImpulseResponses(fsys)` read the files and return a `*loaderr.Error` at `...convolution.ir`. `resource.Library` calls it on `Load`, `Reload` and asset-group stores, locating the error to file and line; `project.Check` calls it too. Until an IR is loaded, `Effect`/`BusEffect` return nil and the chain skips the entry. `convolution` is a reserved built-in name in `sound.RegisterEffect`.
- **Click-free zone sends** (`pkg/sound/realtime.go`): each real-time bus remembers the send amount it applied per target in the previous block and ramps linearly to the new amount across the next render block, including down to zero when a send is removed. After a silent block it starts at the new amount, so a sound that begins on a bus with an existing send is not faded in. Zones already choose their send bus with `Zone.SendBus`, so each room's zone sends to a bus convolving that room's IR.
- **Editor**: the audio mixer panel names and clones a `convolution` effect but does not offer it in the add menu, because a default needs a file.

## Alternatives considered

- **Take `*audioconv.Buffer` as the issue proposed** — it is the repository's existing PCM buffer type with a resampler. Rejected because `audioconv` is under `pkg/tooling`, which release builds must not link, and it imports `os/exec` for ffmpeg; `pkg/sound` is a runtime package.
- **Non-uniform partitioning** — lower cost per second for long IRs. Rejected for now because the issue asks for bounded, equal per-block cost, and uniform partitions keep the real-time thread's work identical in every block.
- **A larger partition such as 512 frames** — halves the multiply-add work per second. Rejected because the default real-time block is 256 frames: a 512-frame partition would do all its work in every other block and double the latency.
- **Ramping sends in `ZoneRouter`** — keeps the engine unchanged. Rejected because the router steps once per game frame, so any amount it computes still reaches the audio thread as a step.

## Consequences

- **Benefits**: rooms baked by Kiln sound like those rooms; an impulse through a convolution bus decays with the IR's RT60 within 3%, including IRs resampled from 44.1 and 96 kHz; zone crossfades between two convolution buses stay as smooth as either steady room.
- **Costs and known limits**: a 2 s stereo IR at 48 kHz costs 0.21 to 0.26 ms per 256-frame block (4 to 5% of one Apple-silicon Mac Studio core) and about 3 MB of spectra and delay lines; a 10 s IR costs five times that. `SoftwareMixer` processes send targets inline per source bus and drops a target's chain when its send is removed, so its convolution tails stop instead of ringing out; games that need room crossfades use the real-time `Mixer`. Revisit partitioning if IRs much longer than 2 s become common.

## Verification

- `go tool nsgo test ./pkg/sound/ -run 'Convolution|RealFFT|Resample|ImpulseResponse'` covers FFT against a direct DFT, convolution against direct convolution for mono and stereo layouts with irregular block sizes and across a silent gap the instance skips, RT60 matching, WAV formats and refusals, and `TestConvolutionZonesCrossfadeWithoutClicks`, which fails at 22 times its limit when the send ramp is removed.
- `go tool nsgo test ./pkg/sound/ -run '^$' -bench ConvolutionBlock` reports µs per block and percent of real time.
- `pkg/resource/convolution_test.go` and `pkg/project/convolution_test.go` cover loading through `Library` and `Check`, located errors, reload, validation, round trips and clones.
