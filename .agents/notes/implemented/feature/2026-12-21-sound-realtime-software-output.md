# Agent Note: Real-time pull-PCM software output on sound.Mixer

Status: implemented

## Problem

`pkg/sound` previously relied exclusively on `audio.LoadSound` and `audio.NewPlayer`, which cap concurrent playback at `platformMaxVoices` (32), bake `SetGroupEffects` offline via `ProcessWAV` for in-memory 16-bit PCM WAVs only, leave runtime `SetGroupEffects` changes and `SidechainCompressor` ineffective on live playback, and never apply `Playback3D.CutoffHz` or `ZoneRouter.ReverbSend` to hardware output. `SoftwareMixer`, `SoftwareVoice`, and the stateful bus DSP instances introduced in [more bus effects](2026-11-30-sound-more-effects-1399.md) and [live emitters, Doppler, and zones](2026-12-02-sound-emitters-pan-doppler-zones-1402.md) remained disconnected from `audio.NewOutput`.

## Decision

Add an opt-in real-time pull-PCM software mixing backend directly on `sound.Mixer` (`pkg/sound/realtime.go`) backed by `nsgo/audio.NewOutput`, and wire `sceneformat.SoundScene3D` / `BuiltScene` so scene distance cutoffs and zone reverb sends modulate live output automatically:

1. **Opt-in real-time software output API (`NewRealtimeMixer`, `Mixer.EnableSoftwareOutput`)**:
   - `SoftwareOutputOptions` configures `SampleRate` (default 48000 Hz), `Channels` (1 or 2, default 2), `Latency`, `Device`, `Session`, `MaxVoices` (default `DefaultSoftwareMaxVoices = 64`), `BlockFrames` (default 256), `OnInterrupt`, optional `DecodeSource` hook for compressed/URI sources, and optional `OpenOutput` override satisfying `PCMOutput` (`Start() error`, `Pause()`, `Close()` — satisfied directly by `*audio.Output`).
   - `Mixer.PCMEffect`, `Mixer.LoadEffect` (for WAV sources and `DecodeSource`), and `Music.Play` / `Music.PlayLooped` decode into immutable `float32` PCM (`rtPCM`) without offline `ProcessWAV` baking when software output is enabled; unsupported sources fall back cleanly to platform `audio.LoadSound` / `audio.NewPlayer`.
   - An internal `voicePlayback` interface unifies `*audio.Playback` and lock-free `*rtPlayback` across `Effect`, `Playback2D`, `Playback3D`, concurrency stealing, and ducking. `totalLiveHardwareVoices` counts only hardware `*audio.Playback` handles so software voices lift the 32-voice hardware ceiling without altering hardware-path headroom checks.

2. **Lock-free engine-to-audio bridge**:
   - **SPSC command ring** (`rtCommandRing`, 2048 slots using `atomic.Uint64` `head` / `tail`) carries voice-start commands (`rtCmdStartVoice`) from the engine goroutine to the audio render callback without locks or allocations.
   - **Pre-allocated voice pool with atomic live controls**: each `rtVoiceSlot` pre-allocates its own `*SoftwareVoice` and exposes atomic `gain`, `pan`, `rate`, `cutoffHz`, `paused`, `stopReq`, and `doneGen`. Every `*rtPlayback` mutator verifies `slot.engineGen == r.gen` so a stale handle can never modify or un-stop a reused slot. Live updates from `SetPosition`, `SetVelocity`, `SetOptions`, `SetListener2D`, `SetListener3D`, `SetVolume`, `SetMaster`, `SetMono`, `SetBalance`, and `Stop` perform single atomic stores and never block or overflow the command ring. Non-finite (`NaN`/`±Inf`) samples are sanitized to `0` at PCM load time, and unsupported WAV encodings/bit depths wrap `audio.NotSupported` so `LoadEffect` and `Music` fall back cleanly to the platform decoder.
   - **Per-bus atomic effect and send snapshots**: named buses map to stable integer IDs (`0..maxRealtimeBuses-1`) on the engine goroutine. `SetGroupEffects` instantiates stateful `EffectInstance`s on the engine goroutine and publishes them into that bus's `pendingEffects` `atomic.Pointer`, leaving other buses' delay/reverb tails intact. `Mixer.SetBusSend` publishes immutable send lists via per-bus `atomic.Pointer` so frame-rate zone fades never reset DSP state. Topological bus order (sidechain key buses before keyed buses, and source buses before aux send targets) is computed on the engine goroutine and published via `pendingOrder` `atomic.Pointer`.

3. **Real-time DSP, lifecycle, and scene integration**:
   - `rtEngine.render` processes arbitrary callback sizes in fixed `BlockFrames` sub-blocks using pre-allocated scratch buffers, performing fractional-rate linear resampling (combining source-to-output sample-rate conversion, `Voice.Rate`, and Doppler), per-voice `SoftwareVoice` gain/pan/biquad low-pass (`CutoffHz`), per-bus stateful `EffectChain` (including `SidechainCompressor` and `LookaheadLimiter`), auxiliary sends, and stereo-to-mono downmixing when `Mixer.Mono()` is active (while `nsgo/audio.Output` honors `audio.SetMonoOutput` directly).
   - `core.LifecycleBackground`, `Mixer.Suspend`, `audio.OutputConfig.OnInterrupt`, and `audio.OnInterruption` pause/silence and resume output cleanly; `Mixer.SetPaused` keeps output running so pause-exempt buses (such as `"ui"`) stay audible.
   - `ZoneRouter.ApplyMixer` and `ZoneRouter.ApplyMixerSends` forward zone `ReverbSend` levels onto `Mixer` (with mixer-wide fallback sends for reverb-only zones without named buses). `SoundScene3D.Update` and `BuiltScene.UpdateSounds` push zone reverb sends for all scene emitter buses onto `Mixer` automatically.

## Lock-free audio-thread invariants

- `rtEngine.render` **must** never block, acquire a mutex, look up a Go map, touch the NSGo reactive graph, or allocate heap memory (`testing.AllocsPerRun == 0`).
- The engine goroutine **must** publish `rt.buses[id]` and `rt.busCount` before publishing any command or `pendingOrder` referencing `id`, and `rtEngine.render` **must** drain `ring` and swap `pendingOrder` before loading `rt.busCount`.
- A voice slot **must** not be reused on the engine goroutine until `slot.doneGen.Load() >= slot.engineGen`, ensuring exclusive ownership of `slot.audio` on the audio thread with zero data races under `-race`.
- Updating send amounts via `SetBusSend` **must** never recreate bus `EffectInstance`s so reverb and delay tails decay continuously across zone fades.

## Alternatives considered

### Protect a shared `SoftwareMixer` with a `sync.Mutex` inside `Render`

Strongest argument: guarding the existing `SoftwareMixer` with a mutex would reuse `SoftwareMixer.MixBuses` directly with minimal new code.

Rejected because NSGo's `audio.OutputConfig.Render` contract forbids blocking on the audio thread; holding a mutex while the engine goroutine instantiates heavy DSP chains (such as `Reverb` or `LookaheadLimiter`) causes priority inversion, audio dropouts, and map-backed allocations inside `MixBuses`.

### Push every parameter update (`SetPosition`, `SetBusSend`, `SetGroupEffects`) through the SPSC ring

Strongest argument: a single unified command stream simplifies state transitions.

Rejected because high-frequency frame updates (60 Hz `SetPosition` across dozens of 3D emitters or tight-loop stress updates) could fill a bounded ring buffer and queue stale intermediate positions. Using the SPSC ring solely for voice-start events and atomic slots/pointers for latest-state snapshots guarantees wait-free, lossless latest-value visibility.

### Enable software mixing unconditionally in `NewMixer`

Strongest argument: every game would get live bus DSP automatically without opting in.

Rejected because headless `nsgotest` returns `audio.ErrUnsupported` from `audio.NewOutput`, existing games rely on platform decoders (`audio.LoadSound` / `audio.NewPlayer`) for compressed URIs without a Go decoder, and keeping `NewMixer` unchanged preserves 100% backwards compatibility.

## Consequences

- **Benefit**: Games opting into `NewRealtimeMixer` or `Mixer.EnableSoftwareOutput` get live mid-playback `SetGroupEffects`, `SidechainCompressor`, `LookaheadLimiter`, `Playback3D.CutoffHz`, `ZoneRouter.ReverbSend`, fractional-rate Doppler, and 64+ simultaneous voices with zero-allocation, race-clean rendering and automatic `SoundScene3D` integration.
- **Benefit**: Existing `sound.Mixer` and `SoftwareMixer` APIs remain 100% backwards-compatible with zero new third-party dependencies and pure-Go cross-target portability.
- **Cost**: MP3 and AAC still require either WAV assets or a caller-supplied `SoftwareOutputOptions.DecodeSource` callback to enter the software mixer until NSGo exposes raw PCM decoding; otherwise they fall back to platform playback. Ogg Vorbis decodes in Go and streams ([Ogg Vorbis decoding](2026-12-21-ogg-vorbis-decode-stream-4132.md)).
- **Cost**: Each realtime `Mixer` reserves pre-allocated voice slots (`max(MaxVoices*2, 256)`) and per-bus `BlockFrames` scratch buffers (~50–100 KB total).

## Verification

- `pkg/sound/realtime_test.go`: verifies live mid-playback `SetGroupEffects` without offline WAV re-baking, live `SidechainCompressor` (`Music` keyed by `dialogue`), live `Playback3D.CutoffHz` / stereo pan / fractional-rate Doppler resampling, `ZoneRouter.ReverbSend` (named and reverb-only zones), 72 simultaneous voices (`> platformMaxVoices`), background/suspend/pause/pause-exempt/`OnInterrupt`/mono/`DecodeSource` lifecycle, and `testing.AllocsPerRun == 0` under `-race` with concurrent engine-goroutine `Play3D`, `SetPosition`, `SetGroupEffects`, and `SetBusSend`.
- `pkg/sound/example_test.go`: `ExampleNewRealtimeMixer` exercises `NewRealtimeMixer`, `SetGroupEffects`, `SetBusSend`, `PCMEffect`, and `RenderSoftware`.
- `pkg/sceneformat/sound_test.go`: `TestSoundScene3DRealtimeCutoffAndReverbSend` verifies `SoundEmitter3D.cutoffHz` and `SoundZoneDoc.ReverbSend` modulating live PCM output automatically through `SoundScene3D.Update`.
- Verified with `gofmt -l`, `go tool nsgo test ./pkg/sound/... ./pkg/sceneformat/...`, `go tool nsgo test ./pkg/sound/... -- -race`, `go tool nsgo test ./internal/repocheck -- -run 'TestNoPrivateFindings|TestStabilityTable'`, `go run ./tools/changelog check`, and the DeepSeek agent note verification scripts.
