---
title: 实时语音（voice）
description: 纯 Go 实时 VoIP 语音聊天：VAD、IMA-ADPCM、自适应抖动缓冲、频道与距离中继及 2D/3D 空间化播放。
group: 联机与在线服务
order: 130
---

`game/online/voice` 基于 `pkg/online/netplay` 和 `pkg/sound` 提供纯 Go、零 cgo 的实时 VoIP 语音聊天子系统。它通过可注入的 `CaptureSource` 解耦平台麦克风采集，使用每帧独立可解的 4-bit IMA-ADPCM（或无压缩 PCM16）压缩语音帧，按对端维护自适应抖动缓冲与丢包隐藏，在服务端强制执行队伍/小队/距离频道隔离与禁言规则，并将解码后的 PCM 流直接送入 `sound.SoftwareMixer` 或 `sound.Mixer`（`Playback2D` / `Playback3D`）。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/voice"
```

## 采集、VAD、噪声门与本地控制

为自定义音频源实现 `CaptureSource`，或使用 `BufferCapture` 将平台麦克风回调（如 `nsgo/microphone.Capture`）无阻塞、零分配地桥接到语音主循环：

```go
capSrc := voice.NewBufferCapture(voice.DefaultSampleRate, 1, 8192)

// 从麦克风回调写入 16-bit 单声道样本。
var micChunk [320]int16
capSrc.WriteInt16(micChunk[:])
```

`Client` 在编码前可选执行 `NoiseGate`（平滑起音/保持/释放包络）以及带拖尾帧（hangover）的能量 + 过零率 `VAD`：

- `SetMuted(true)` 静音本地发送，保持远端语音播放。
- `SetDeafened(true)` 同时关闭远端语音播放与本地发送。
- `SetPushToTalk(enabled, active)` 按键通话，替代 VAD 控制发送。
- `SetPeerMuted(peer, muted)` 与 `SetPeerGain(peer, gain)` 按对端调整本地静音与音量增益。

## 语音编解码器与二进制包格式

所有语音帧编解码器实现 `Codec`，写入调用方提供的目标切片，稳态编解码零堆分配：

- `IMAADPCMCodec`（`CodecIMAADPCM`）：4-bit IMA-ADPCM，每帧携带 5 字节自包含预测值、步长索引与样本数头（16 kHz / 20 ms 约 66 kbps），任意丢包后每帧仍可独立解码。
- `PCM16Codec`（`CodecPCM16`）：16-bit 小端无压缩 PCM，适合局域网或调试对照。
- 可通过 `Client.RegisterCodec` 注册自定义编解码器（`CodecID >= CodecCustomBase`）。

数据包由 `EncodePacket` / `DecodePacket` 使用固定 20 字节大端头（`Version`、`Codec`、`Channel`、`Flags`、`Speaker`、`Sequence`、`Timestamp`、`GroupID`）封包，并通过 `netplay.ChannelUnreliable` 传输（与状态复制或 RPC 复用连接时通过 `netplay.Router.Sub(netplay.KindVoice)` 复用）。

## 自适应抖动缓冲与丢包隐藏

每个远端对端拥有有界的 `JitterBuffer`（由 `ClientConfig.MaxPeers` 限制最大对端数，默认 `128`）：支持回绕安全的 `uint32` 序号排序、重复/迟到/过远包丢弃、RFC 3550 到达间隔抖动估计、`MarkEndOfTalk` 显式话语结束同步，以及基音同步丢包隐藏（PLC）——连续丢包时按帧平滑衰减直至达到 `MaxPLCFrames` 后切入干净静音，真实语音恢复时做短交叉淡化以消除爆音。

说话状态变化通过 `ClientConfig.OnEvent` 回调与 `Client.NextEvent()` 队列发送 `EventSpeakingStart` / `EventSpeakingStop`，也可用 `Client.IsSpeaking(peer)` 查询。

## 服务端中继、频道隔离与距离裁剪

在房主或专用服务器上运行 `voice.Server`，由 `netplay.Packet.From` 权威覆写 `Packet.Speaker`，在转发前强制执行频道隔离、距离半径裁剪与禁言策略：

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

支持的 `ChannelKind`：

| 频道 | 路由规则 |
| --- | --- |
| `ChannelGlobal` | 转发给所有未耳聋且未被封禁的对端。 |
| `ChannelTeam` | 仅转发给与发送者具有相同非零 `TeamID` 的对端。 |
| `ChannelParty` | 仅转发给与发送者具有相同非零 `PartyID` 的对端。 |
| `ChannelProximity2D` | 按 2D 欧氏距离（`SetPeerPosition2D`）与 `ProximityRadius` 裁剪。 |
| `ChannelProximity3D` | 按 3D 欧氏距离（`SetPeerPosition3D`）与 `ProximityRadius` 裁剪。 |

使用 `SetServerMuted`、`SetServerDeafened`、`SetChannelBanned` 和 `SetPeerChannel` 进行服务端权威禁言、禁听、频道封禁和频道锁定。

## 与 `pkg/sound` 的 2D / 3D 空间化播放

`Client` 支持两种方式将解码后的每对端 PCM 接入 `pkg/sound`：

1. **直连 `sound.SoftwareMixer`**（`Client.MixInto`）：为每个远端对端维护独立 `sound.SoftwareVoice`，结合 `SetListener2D` / `SetPeerPosition2D` / `SetPeerOcclusion2D` 或 `SetListener3D` / `SetPeerPosition3D` / `SetAcoustics` 实现稳态零堆分配混音：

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

2. **接入实时 `sound.Mixer`**（`Client.AttachMixer`）：为每个对端创建无锁 `sound.PCMStream` 和 `Mixer.StreamEffect`，在 `Client.Update()` 或 `Client.PumpStreams()` 中驱动实时 `sound.Playback2D` / `sound.Playback3D`（完整支持总线 DSP、闪避、HRTF 与 3D `AcousticEngine` 遮挡）。
