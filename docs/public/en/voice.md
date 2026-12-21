---
title: Voice chat (voice)
description: Pure-Go real-time VoIP voice chat with VAD, IMA-ADPCM, adaptive jitter buffering, channel/proximity relay, and 2D/3D spatial playback.
group: Multiplayer & Online
order: 130
---

`game/online/voice` provides a pure-Go, zero-cgo real-time VoIP voice chat subsystem over `pkg/online/netplay` and `pkg/sound`. It decouples platform microphone input behind an injectable `CaptureSource`, compresses speech frames with self-contained 4-bit IMA-ADPCM (or uncompressed PCM16), conceals jitter and packet loss per peer, enforces team/party/proximity isolation on the server, and feeds decoded streams directly into `sound.SoftwareMixer` or `sound.Mixer` (`Playback2D` and `Playback3D`).

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/voice"
```

## Capture, VAD, noise gate, and local controls

Implement `CaptureSource` for custom audio sources, or use `BufferCapture` to bridge platform microphone callbacks (such as `nsgo/microphone.Capture`) into the voice loop without blocking or allocating:

```go
capSrc := voice.NewBufferCapture(voice.DefaultSampleRate, 1, 8192)

// Push 16-bit mono samples from a microphone callback.
var micChunk [320]int16
capSrc.WriteInt16(micChunk[:])
```

`Client` runs an optional `NoiseGate` (smooth attack/hold/release envelope) and an energy + zero-crossing rate `VAD` with hangover frames before encoding:

- `SetMuted(true)` stops local transmission while keeping remote playback active.
- `SetDeafened(true)` suppresses both remote playback and local transmission.
- `SetPushToTalk(enabled, active)` gates transmission on a key or button instead of VAD.
- `SetPeerMuted(peer, muted)` and `SetPeerGain(peer, gain)` adjust individual remote speakers locally.

## Speech codecs and wire format

Every voice frame implements `Codec` using caller-owned destination buffers so steady-state encode and decode allocate zero bytes:

- `IMAADPCMCodec` (`CodecIMAADPCM`): 4-bit IMA-ADPCM with a 5-byte self-contained predictor, step-index, and sample-count header in every frame (~66 kbps at 16 kHz / 20 ms). Each datagram decodes independently after arbitrary packet loss.
- `PCM16Codec` (`CodecPCM16`): uncompressed 16-bit little-endian PCM fallback for LAN or debugging.
- Register custom codecs (`CodecID >= CodecCustomBase`) on `Client.RegisterCodec`.

Datagrams are framed by `EncodePacket` / `DecodePacket` with a fixed 20-byte big-endian header (`Version`, `Codec`, `Channel`, `Flags`, `Speaker`, `Sequence`, `Timestamp`, `GroupID`) and transported over `netplay.ChannelUnreliable` (multiplexed through `netplay.Router.Sub(netplay.KindVoice)` when sharing a connection with replication or RPCs).

## Adaptive jitter buffer and packet-loss concealment

Each remote peer owns a bounded `JitterBuffer` (capped at `ClientConfig.MaxPeers`, default `128`) with wrap-safe `uint32` sequence ordering, duplicate/late/too-future rejection, RFC 3550 inter-arrival jitter tracking, explicit `MarkEndOfTalk` talkspurt resync, and pitch-synchronous packet-loss concealment (PLC) that decays smoothly across consecutive lost frames up to `MaxPLCFrames` and crossfades when real audio returns.

Speaking-state transitions fire `EventSpeakingStart` and `EventSpeakingStop` through both `ClientConfig.OnEvent` and `Client.NextEvent()`, and can be polled with `Client.IsSpeaking(peer)`.

## Server relay, channel isolation, and proximity culling

Run `voice.Server` on the game host or dedicated server to authenticate `Packet.Speaker` from `netplay.Packet.From` and enforce channel isolation, proximity radius culling, and moderation rules before relaying:

```go
hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
srvRouter := netplay.NewRouter(hub.AddPeer(1))
p2Router := netplay.NewRouter(hub.AddPeer(2))

srv := voice.NewServer(voice.ServerConfig{
	Transport:       srvRouter.Sub(netplay.KindVoice),
	ProximityRadius: 25,
})
srv.SetPeerTeam(2, 1)
srv.SetPeerPosition3D(2, sound.V3(4, 0, -2))
srv.SetServerMuted(2, false)

capSrc := voice.NewBufferCapture(16000, 1, 4096)
client := voice.NewClient(voice.ClientConfig{
	Transport:       p2Router.Sub(netplay.KindVoice),
	ServerPeer:      1,
	Capture:         capSrc,
	Channel:         voice.ChannelProximity3D,
	EnableNoiseGate: true,
})
_ = srv.Poll()
_ = client.StepCapture()
```

Supported `ChannelKind` values:

| Channel | Routing rule |
| --- | --- |
| `ChannelGlobal` | Delivered to every non-deafened, non-banned peer. |
| `ChannelTeam` | Delivered only to peers sharing the sender's non-zero `TeamID`. |
| `ChannelParty` | Delivered only to peers sharing the sender's non-zero `PartyID`. |
| `ChannelProximity2D` | Culled by Euclidean 2D distance (`SetPeerPosition2D`) against `ProximityRadius`. |
| `ChannelProximity3D` | Culled by Euclidean 3D distance (`SetPeerPosition3D`) against `ProximityRadius`. |

Use `SetServerMuted`, `SetServerDeafened`, `SetChannelBanned`, and `SetPeerChannel` for authoritative moderation and channel locking.

## 2D and 3D spatial playback with `pkg/sound`

`Client` feeds decoded per-peer PCM directly into `pkg/sound` in two ways:

1. **Direct `sound.SoftwareMixer`** (`Client.MixInto`): mixes every active remote peer through a per-peer `sound.SoftwareVoice` using `SetListener2D` / `SetPeerPosition2D` / `SetPeerOcclusion2D` or `SetListener3D` / `SetPeerPosition3D` / `SetAcoustics` with zero steady-state heap allocations:

```go
sw := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 48000, Channels: 2})
client := voice.NewClient(voice.ClientConfig{SpatialMode: voice.Spatial3D})
client.SetListener3D(sound.Listener3D{
	Position: sound.V3(0, 0, 0),
	Forward:  sound.V3(0, 0, -1),
	Up:       sound.V3(0, 1, 0),
	Near:     1,
	Far:      25,
})
client.SetPeerPosition3D(2, sound.V3(6, 0, -3))

block := make([]float32, 960*2)
client.MixInto(sw, block, "voice")
```

2. **Live `sound.Mixer` output** (`Client.AttachMixer`): creates a lock-free `sound.PCMStream` and `Mixer.StreamEffect` per peer and drives live `sound.Playback2D` / `sound.Playback3D` handles (supporting bus effects, ducking, HRTF, and 3D `AcousticEngine` occlusion) when `Client.Update()` or `Client.PumpStreams()` runs.
