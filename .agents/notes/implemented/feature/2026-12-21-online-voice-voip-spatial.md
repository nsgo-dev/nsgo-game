# Agent Note: Real-time VoIP voice chat and 2D/3D spatial voice subsystem

Status: implemented

## Problem

`pkg/online/` lacked an audio capture abstraction, speech compression codec, jitter buffer, packet-loss concealment, and channel/proximity relay for multiplayer voice chat, while `pkg/sound` only supported static decoded buffers (`PCMEffect`) in real-time software playback rather than live streaming PCM sources. Games needing team, party, or 2D/3D proximity voice chat had to build custom audio networking stacks or pull in cgo-dependent native libraries that break NSGo's pure-Go six-target guarantee.

## Decision

Add a pure-Go, zero-cgo `pkg/online/voice` package, reserve `netplay.KindVoice` (`MessageID = 11`), and add lock-free live PCM streaming (`sound.PCMStream` + `Mixer.StreamEffect`) to `pkg/sound`:

- **Capture decoupling**: `voice.CaptureSource` (`SampleRate`, `Channels`, `Read`) isolates platform microphone capture behind a plain Go interface. `BufferCapture` provides a concurrency-safe ring buffer with `Write` and `WriteInt16` (pairing directly with `nsgo/microphone.Capture` without importing platform audio capture into `pkg/online/voice`), and `FuncCapture` supports procedural or test sources.
- **Zero-allocation speech pipeline**: `VAD` (RMS energy with hysteresis, zero-crossing rate band-pass, and hangover frames), `NoiseGate` (smooth per-sample attack/hold/release envelope), `Codec` (`IMAADPCMCodec` and `PCM16Codec` writing into caller-owned destination slices), binary packet framing (`EncodePacket` / `DecodePacket`, fixed 20-byte big-endian header), `JitterBuffer`, and `Client.MixInto` all execute with zero steady-state heap allocations.
- **Self-contained per-frame IMA-ADPCM**: Each `IMAADPCMCodec` frame embeds a 5-byte header (`int16` predictor, initial `stepIndex` estimated from the first sample delta, and `uint16` sample count) followed by 4-bit nibbles. Every datagram is independently decodable after arbitrary packet loss without cross-packet decoder state drift.
- **Adaptive jitter buffer and PLC**: Each remote peer owns a bounded power-of-two slot pool indexed with wrap-safe `uint32` sequence arithmetic (`int32(a - b)`). Inter-arrival jitter follows RFC 3550 section A.8 to grow target playout delay immediately on spikes and shrink it gradually after 25 clean frames within `[MinDelayFrames, MaxDelayFrames]`. Short underruns synthesize pitch-synchronous waveform repetitions via stepped AMDF with exponential decay up to `MaxPLCFrames`, fading to clean silence and applying a linear crossfade when real packets resume.
- **Authoritative server relay**: `voice.Server` runs over `netplay.Transport` (`ChannelUnreliable`, typically `Router.Sub(netplay.KindVoice)`), overwrites `Packet.Speaker` with authenticated `netplay.Packet.From`, enforces `TeamID`/`PartyID` membership, culls `ChannelProximity2D`/`ChannelProximity3D` recipients outside `ProximityRadius`, and enforces server-side mute, deafen, channel locks, and per-channel bans.
- **Dual `pkg/sound` spatial integration**: `Client.MixInto` drives per-peer `sound.SoftwareVoice` instances directly on `*sound.SoftwareMixer` with 2D/3D spatialization, 2D occlusion, and cached 3D `sound.AcousticEngine` evaluation (zero steady-state allocations). `sound.PCMStream` (lock-free SPSC ring buffer) and `Mixer.StreamEffect` allow `Client.AttachMixer` to feed live `sound.Playback2D` and `sound.Playback3D` handles on a real-time `sound.Mixer` with resampling, bus DSP, HRTF, and 3D occlusion.

## Alternatives considered

- **Binding libopus via cgo or transpiling Opus**: Opus gives superior speech quality at very low bitrates, but cgo violates NSGo's pure-Go six-target rule and a full pure-Go Opus encoder/decoder would add substantial code size and maintenance burden. Self-contained 4-bit IMA-ADPCM achieves 4x compression (~66 kbps at 16 kHz) in ~150 lines of pure Go with independent packet decoding, while the pluggable `Codec` interface (`CodecCustomBase = 128`) allows games to plug in external codecs if desired.
- **Coupling `pkg/online/voice` directly to `nsgo/microphone`**: Binding microphone capture inside `voice.Client` would make headless tests, dedicated servers, and custom DSP capture chains awkward. Keeping `CaptureSource` injectable with `BufferCapture.WriteInt16` cleanly separates capture hardware from voice processing.
- **Only supporting `SoftwareMixer` without `sound.PCMStream`**: Restricting voice output to manual `SoftwareMixer.MixInto` blocks games that already use `sound.Mixer` (`EnableSoftwareOutput`), `Playback2D`, `Playback3D`, and `AcousticEngine` for world audio. Adding a minimal lock-free `PCMStream` + `Mixer.StreamEffect` keeps `pkg/sound` backwards-compatible and exposes live voice through the exact same spatial playback handles as game sound effects.

## Consequences

- **Benefits**: Games get an end-to-end pure-Go VoIP pipeline across all six NSGo targets (including `js/wasm`), zero steady-state allocations in the audio/voice hot paths, fuzz-hardened binary framing and ADPCM decoding, and unified 2D/3D spatialization and occlusion through `pkg/sound`.
- **Costs**: IMA-ADPCM uses ~66 kbps per active speaker at 16 kHz (higher than Opus's 16–32 kbps), though VAD, hangover gating, and server proximity culling keep idle and out-of-range bandwidth at zero. Adding `PCMStream` to `pkg/sound` expands the stable package's exported surface with two additive symbols (`PCMStream` / `NewPCMStream` and `Mixer.StreamEffect`).
- **Verification**: Covered by unit, `-race` SPSC, 15%-loss + jitter loopback end-to-end 2D/3D spatial + occlusion tests, channel/mute/ban isolation tests, `testing.AllocsPerRun == 0` assertions across every steady-state stage, `FuzzDecodePacket` / `FuzzIMAADPCMDecode`, `js/wasm` cross-build, `staticcheck`, and `internal/repocheck`.
