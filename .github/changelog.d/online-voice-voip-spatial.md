### Added

- `game/pkg/online/voice`: add pure-Go real-time VoIP voice chat subsystem with injectable `CaptureSource`, push-to-talk/mute/deafen, energy + zero-crossing rate `VAD` and `NoiseGate`, self-contained 4-bit `IMAADPCMCodec` and `PCM16Codec`, adaptive per-peer `JitterBuffer` with packet-loss concealment (PLC) and speaking events, authoritative `Server` channel/proximity relay (`Global`, `Team`, `Party`, `Proximity2D`, `Proximity3D`), and 2D/3D spatial playback into `pkg/sound` (#4412).
- `game/pkg/sound`: add lock-free SPSC `PCMStream` and `Mixer.StreamEffect` for zero-allocation live PCM streaming through `Playback2D` and `Playback3D` (#4412).
- `game/pkg/online/netplay`: reserve `KindVoice` (`MessageID = 11`) for multiplexed voice traffic on `Router` (#4412).
