// Package voice is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package voice provides a pure-Go, zero-cgo real-time VoIP voice chat and 2D/3D spatial
// voice subsystem for NSGo games:
//   - Injectable CaptureSource abstraction (decoupling platform microphone capture) with
//     concurrency-safe BufferCapture and FuncCapture helpers, push-to-talk, mute/deafen,
//     per-peer mute/gain, energy + zero-crossing rate VAD with hangover frames, and a
//     smooth attack/hold/release noise gate.
//   - Pluggable Codec interface with built-in self-contained 4-bit IMA-ADPCM speech frame
//     compression (every packet independently decodable after packet loss) and uncompressed
//     16-bit PCM fallback, plus a compact bounds-checked binary wire packet format.
//   - Per-peer adaptive JitterBuffer with wrap-safe uint32 sequence ordering, RFC 3550
//     inter-arrival jitter tracking, pitch-synchronous packet-loss concealment (PLC) with
//     recovery crossfade, and speaking-indicator events.
//   - Channel routing (Global, Team, Party, Proximity2D, Proximity3D) with authoritative
//     server-side relay, proximity culling, mute/deafen/ban enforcement over netplay
//     (KindVoice on ChannelUnreliable), and direct integration with pkg/sound
//     (SoftwareMixer, Mixer.StreamEffect, Playback2D, and Playback3D with occlusion).
package voice
