---
title: netplay
description: 通过 WebSocket 或 UDP 连接玩家，支持锁步、回滚或服务器权威。
group: 联机与在线服务
order: 128
---

`game/online/netplay` 为 NSGo 游戏提供跨平台多人联机能力：横跨 WebTransport（HTTP/3 QUIC，原生 + WebAssembly）、WebSocket（原生 + WebAssembly）、原生 UDP 与仿真回环的统一 `Transport` 接口；带客户端预测与插值的服务端权威增量状态复制；以及确定性锁步（lockstep）与回滚（rollback）网络同步。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
```

## 跨平台传输层（`Transport`）

所有传输实现共用同一套非阻塞 `Transport` 接口（`Send`、`Recv`、`LocalID`、`Peers`、`Close`），支持 `ChannelReliableOrdered`、`ChannelUnreliable`、`ChannelUnreliableSequenced`、可选的独立可靠车道（`ChannelConfig{Lanes: n}`）以及广播地址 `PeerBroadcast`（`PeerID(0)`）：

| 传输实现 | 构造函数 | 适用平台与场景 |
| --- | --- | --- |
| `WebTransportServer` / `WebTransportTransport` | `ListenWebTransport`、`ListenWebTransportFiles`、`DialWebTransport` | 原生 + 浏览器（`js/wasm`）；用 QUIC 数据报发送 `ChannelUnreliable` 与 `ChannelUnreliableSequenced`（无 TCP 队头阻塞），用一条双向 QUIC 流发送可靠通道，全程 TLS 1.3 加密。 |
| `WebSocketServer` / `WebSocketTransport` | `ListenWebSocket`、`ListenWebSocketTLS`、`ServeWebSocket`、`ServeWebSocketWith`、`DialWebSocket` | 原生 + 浏览器（`js/wasm`），适合 Web 构建、仅允许 TCP 的网络及旧版浏览器。所有通道共用同一条有序 TCP 流（`ChannelUnreliableSequenced` 按发送顺序到达，但在收/发件队列承压时仍可丢弃）。客户端用令牌认证，ID 由服务端分配（见下文）。 |
| `UDPServer` / `UDPClient` | `ListenUDPServer`、`NewUDPServer`、`DialUDP`、`DialUDPWith` | 原生平台（桌面/移动）与服务端之间的低延迟加密数据报通信，使用校验地址的 cookie 往返、Noise NK 密钥交换（第 3 版握手）、ChaCha20-Poly1305 AEAD、端到端可靠有序传输（支持选择性确认与独立可靠车道）、按序丢旧交付以及低于路径 MTU 的分片重组。 |
| `UDPTransport` | `ListenUDP` + `AddPeerKey` / `AddPeer` | 原生平台点对点不可靠与按序丢旧数据报，双方事先知道彼此地址：`AddPeerKey` 使用预共享密钥做认证加密，普通 `AddPeer` 不加密、不认证，仅用于局域网与测试。以 `ErrUnsupportedChannel` 拒绝可靠通道。 |
| `P2PTransport` | `DialP2P` | 原生平台点对点加密 UDP：在同一绑定套接字上通过纯 Go RFC 5389 STUN 发现反射地址并执行同步 ICE-lite NAT 打洞，支持可靠有序、独立可靠车道、不可靠与按序通道，遇到对称型 NAT 时自动回退到 `RelayFallback`。 |
| `WebRTCTransport` | `DialWebRTC` | 浏览器（`js/wasm`）点对点 `RTCPeerConnection` 与双 `RTCDataChannel`（有序 `nsgo-reliable` 与无序 `maxRetransmits: 0` 的 `nsgo-unreliable`），通过 `Signaler` 交换 SDP 与 trickle ICE，支持自动回退到 `RelayFallback`。 |
| `Relay` / `RelayTransport` | `NewRelay`、`NewRelayTransport` | 彼此无法直连的玩家之间的点对点会话：每人通过 WebTransport、WebSocket 或 UDP 连接中继，中继只在同一会话的成员之间转发（见[服务端指南](gameserver.md#点对点中继)）。 |
| `LoopbackHub` / `LoopbackTransport` | `NewLoopbackHub` + `AddPeer` | 内存内确定性测试，可配置 `Latency`、`Jitter`、`LossRate`、`DuplicateRate`、`Channels` 与 `Seed`。 |
| `ListenHost` / `ListenServerTransport` / `ListenLocalTransport` | `NewListenHost` | 包装任意服务端 `Transport`（`UDPServer`、`WebSocketServer`、`WebTransportServer` 或回环），在进程内加入本地房主对等端，让房主直接在自己的服务端上游玩且无本地套接字开销。 |

`UDPServer` 与 `UDPClient` 已在 UDP 上原生实现端到端可靠有序通道（`ChannelReliableOrdered` 及额外可靠车道），采用累计确认 + 64 位选择性确认（SACK）、RFC 6298 重传超时、3-SACK 快速重传、捎带确认、小消息合并与每对等端延迟/速率拥塞节流（`Auth.Congestion`、`DialOptions.Congestion`），因此 `LockstepSession` 与 `RollbackSession` 可以直接运行在 `UDPServer`/`UDPClient` 上而无需经过中继。`RelayTransport` 在配置了 `RelayTransportConfig.Congestion`（或调用 `SetCongestionConfig`）时也启用同样的拥塞节流、合并与捎带确认。原始点对点 `UDPTransport` 不做重传，仍会以 `ErrUnsupportedChannel` 拒绝可靠通道。参见 [`拥塞节流与捎带确认`](#拥塞节流与捎带确认)。

### 通道、独立车道与 UDP MTU 分片

- **`ChannelReliableOrdered`（0）**：保证按发送顺序可靠送达。在 `UDPServer`/`UDPClient` 上，每条可靠车道各自维护 1024 段滑动窗口、64 位 SACK 位图和 RFC 6298 RTO，并在服务端恢复会话的 `UDPClient.Reconnect` 中保持不断流。当对端可靠窗口已满时，`Send` 返回 `ErrReliableBacklog`。
- **`ChannelUnreliable`（1）**：尽力而为的数据报，可能丢包或乱序。
- **`ChannelUnreliableSequenced`（2）**：至多送达一次；任何早于该对端在该通道上已交付最新包的旧包或重复包都会被丢弃。`UDPServer`、`UDPClient`、`UDPTransport`、`WebTransportServer`/`WebTransportTransport`、`WebSocketServer`/`WebSocketTransport`（TCP 本身保序）以及 `LoopbackTransport` 均支持该通道。
- **独立可靠车道（`ChannelConfig{Lanes: n}`）**：可在内置通道之上声明最多 `MaxReliableLanes`（64）条独立的可靠有序车道，编号从 `FirstReliableLane`（`3`，可通过 `ReliableLane(0)` .. `ReliableLane(n-1)` 获取）开始。可通过 `Auth.Channels`、`DialOptions.Channels`、`LoopbackConfig.Channels` 或 `SetChannelConfig` 配置。每条车道独立编号与重传，因此某条车道（如聊天）的突发流量或丢包不会阻塞另一条车道（如玩家输入）。向未声明的车道发送会返回 `ErrInvalidPacket`。
- **低于 MTU 的分片与重组（`ChannelConfig.MTU`）**：`UDPServer` 与 `UDPClient` 会将封装后超过 `MTU`（默认 `DefaultMTU` = `1200` 字节，最小 `MinMTU` = `256` 字节）的负载拆分为带编号的分片，避免大快照或可靠消息依赖容易被移动网络和路由器丢弃的 IP 分片。可靠消息的每个分片独立确认与重传；不可靠或按序消息只要丢失任意一个分片即整条丢弃。单个对端持有的未完成分片字节总数受 `ChannelConfig.MaxReassemblyBytes`（默认 `DefaultMaxReassemblyBytes` = `1 MiB`）严格限制，未完成的不可靠分片会在 5 秒后过期释放。`ServerWorld` 无需任何修改即可继续工作，底层数据报自动保持在 `MTU` 以内。

```go
chCfg := netplay.ChannelConfig{
	Lanes:              2,    // ReliableLane(0) 用于聊天，ReliableLane(1) 用于控制 RPC
	MTU:                1200, // 默认 1200 字节（低于 IPv6 1280 最小路径 MTU）
	MaxReassemblyBytes: 1 << 20,
}
srv, _ := netplay.ListenUDPServer(":7777", 1, netplay.Auth{Channels: chCfg})
cli, _ := netplay.DialUDPWith(srv.Addr().String(), srv.PublicKey(), netplay.DialOptions{
	Token:    token,
	Channels: chCfg,
})
_ = cli.Send(srv.LocalID(), netplay.ReliableLane(0), []byte("glhf"))
_ = cli.Send(srv.LocalID(), netplay.ChannelUnreliableSequenced, snapshotBytes)
```

`DialWebSocket` 说 netplay 自己的握手与分帧协议，只能连接 `WebSocketServer`。要连接不属于本仓库的 WebSocket 服务器——第三方后端、聊天服务、自定义协议——请改用 [wsclient](wsclient.md)。

一个传输只能有一个消费者。`Recv` 把每个包只交给一个调用方，而 `ServerWorld`、`ClientWorld`、锁步与回滚会话、`Relay` 和 `RelayTransport` 都会取空所有等待中的包并丢弃不属于自己的包，所以两个消费者共用一个传输会互相抢走对方的包。要在同一条传输上同时运行多个消费者和应用消息，请用 [`NewRouter`](#消息路由器) 包装它，并把 `r.Sub(...)` 返回的视图交给各个消费者。无论队列中有多少包，`Recv` 的开销都相同，因此取空一批突发的包仍是线性的。

`UDPTransport` 或 `UDPServer` 底层的套接字出错时，`Err` 返回包装了套接字错误的 `ErrReceiveFailed`，`Send` 也返回该错误；此时应关闭传输并重新监听；`Close` 之后 `Err` 返回 nil。只涉及单个数据报的错误（例如之前某次发送引起的 ICMP 端口不可达）不会使其停止。`UDPClient` 同样会在 ICMP 错误之后继续读取（例如服务端正在重启时），由空闲超时来判断服务端是否已经消失。

```go
hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
	Latency:  40 * time.Millisecond,
	Jitter:   10 * time.Millisecond,
	LossRate: 0.02,
	Seed:     7,
})
serverTx := hub.AddPeer(1)
clientTx := hub.AddPeer(2)
_ = serverTx.Send(2, netplay.ChannelReliableOrdered, []byte("hello"))
hub.Advance(60 * time.Millisecond)
pkt, ok := clientTx.Recv()
_, _ = pkt, ok
```

`LoopbackConfig` 还支持 `Bandwidth`（单向链路序列化字节速率上限，单位字节/秒）、`MaxQueueBytes`、`MaxQueuePackets`（`Bandwidth > 0` 时的瓶颈队尾丢弃阈值）以及 `ImpairReliable`（同时对可靠通道施加 `LossRate`、`DuplicateRate`、`Jitter` 乱序与队列溢出丢包，用于测试在 `LoopbackHub` 之上自行实现可靠性的传输层）。这些字段均可通过 `SetConfig` 在运行时更新。

### WebTransport（浏览器不可靠传输）

在 WebSocket 上，`ChannelUnreliable` 依然走 TCP，一个丢包就会把后面所有更新的快照或回滚输入卡住，直到 TCP 完成重传。`WebTransportServer` 与 `WebTransportTransport` 运行在 HTTP/3 与 QUIC 之上：

- `ChannelUnreliable` 包作为独立的 QUIC 数据报（RFC 9221 / RFC 9297）发送，单个丢包不会阻塞后续不可靠更新，过期数据报也不会重传。每条不可靠负载必须能装进 QUIC 数据报 MTU（通常约 1100–1200 字节；超出时 `Send` 返回 `ErrPayloadTooLarge`）。经 WebTransport 做状态复制时，建议把 `ServerWorld.SetMaxSnapshotSize` 设为约 1000 字节。
- `ChannelReliableOrdered` 包与连接握手共用一条由客户端打开的双向 QUIC 流，采用 4 字节大端长度前缀分帧（单帧上限 4 MiB）。两条通道可同时使用且无需中继；`WebTransportServer` 实现了 `RelayServer`，因此 `Relay` 也能通过 QUIC 数据报服务浏览器玩家。
- 在 `js/wasm` 上，`WebTransportTransport` 通过 `syscall/js` 直接调用浏览器原生 `WebTransport` API，不会把 `quic-go` 或 `webtransport-go` 链接进 WebAssembly 产物。

#### 浏览器支持

WebTransport 已于 2026 年 3 月成为跨所有主流浏览器引擎的 Baseline Newly Available 特性：

| 浏览器 | 最低版本 |
| --- | --- |
| Chrome / Chromium | 97+ |
| Edge | 98+ |
| Firefox | 114+ |
| Safari / iOS Safari | 26.4+ |

较旧的 Safari、内嵌 WebView，以及封禁 UDP 443 端口的企业网络仍需要回退到 WebSocket。

#### 证书与本地开发

WebTransport 强制使用 TLS 1.3（`https://`）加密，因此握手令牌与恢复密钥在传输中均有加密保护。

- **生产环境**：把受信任 CA 签发的证书（例如 Let's Encrypt）传给 `ListenWebTransport` 或 `ListenWebTransportFiles`，客户端将 `WebTransportOptions.ServerCertificateHashes` 留空即可。
- **本地开发**：把服务端叶子 X.509 证书的 32 字节 SHA-256 摘要（`sha256.Sum256(leafCertDER)`）填入 `WebTransportOptions.ServerCertificateHashes`，浏览器就会接受自签名证书而无需安装根 CA。按 W3C WebTransport 规范，用于哈希固定的自签名证书须使用 ECDSA（如 P-256）、Ed25519 或 RSA 密钥，且有效期不得超过 14 天。

```go
srv, err := netplay.ListenWebTransportFiles(":4433", 1, auth, "cert.pem", "key.pem",
	[]string{"https://play.example.com"})
```

```go
// 本地开发固定自签名证书哈希（生产环境将 ServerCertificateHashes 留空）：
cli, err := netplay.DialWebTransport("https://localhost:4433/game", token, netplay.WebTransportOptions{
	ServerCertificateHashes: [][]byte{certSHA256[:]},
})
```

#### 回退到 WebSocket

使用 `WebTransportSupported` 或 `DialWebTransportWithFallback` 做特性检测并自动回退到 WebSocket：

```go
tx, err := netplay.DialWebTransportWithFallback(
	"https://play.example.com:4433/game",
	"wss://play.example.com/game",
	token,
	netplay.WebTransportOptions{},
)
```

- 当 `WebTransportSupported()` 为 false（例如旧版浏览器）时，`DialWebTransportWithFallback` 会立即用 `DialWebSocket` 连接 `wsURL`。
- 在原生平台上，除 `ErrRejected` 或 `ErrTokenTooLarge` 之外的连接失败会自动回退到 `DialWebSocket`。
- 在浏览器中，`DialWebTransport` 会立即返回且 `State() == ConnConnecting`。若防火墙封禁了 UDP 443，会话会以 `LocalID() == 0` 和不匹配 `ErrRejected` 的错误转为 `ConnDisconnected`；此时关闭它并调用 `DialWebSocket(wsURL, token)` 即可完成运行时回退。

### 收件队列上限

传输会保留每一个到达的包，直到 `Recv` 取走它，并按通道和对端限制保留的数量。每个对端的 `ChannelUnreliable` 包最多保留 `DefaultUnreliableInbox`（4096）个：某个对端已排队这么多不可靠包时再到达一个，就丢弃该对端最旧的不可靠包，因此落后的游戏保留的是最新的状态，向服务端狂发包的对端只会挤掉自己的包，`InboxStats().UnreliableDropped` 记录丢弃的数量。

`ChannelReliableOrdered`（以及额外可靠车道）的包从不丢弃，否则会破坏这个通道的保证。对端不可信任的传输改为把每个对端的可靠包限制在 `DefaultReliableInbox`（16384）个，并拒收超出的那个包，记入 `InboxStats().ReliableRefused`：`WebSocketServer` 或 `WebTransportServer` 会结束该客户端的会话，如同它主动离开，因此它已送达的包仍保持顺序；`UDPServer` 与 `RelayTransport` 则不再确认该对端的消息，对端会在 `Recv` 腾出空间后重发。其他传输只从自己的服务端或同一进程接收可靠包，会全部保留。每个传输在全部可靠包的积压每次超过 `DefaultReliableInboxWarning`（4096）时，`InboxStats().ReliableWarnings` 记一次，`ReliableBacklog` 一直为 true，直到积压降到阈值的一半，所以在阈值附近徘徊的队列不会每个包都告警一次。`Recv` 仍按所有通道和对端合起来的到达顺序返回包。`UDPTransport` 从不发送可靠包，因此会丢弃自称可靠的数据报。

每个传输都实现 `InboxReporter`：`SetInboxLimits` 随时修改上限（调低不可靠包上限会立即丢弃每个对端最旧的不可靠包），`InboxStats` 读取计数器。计数器只增不减，游戏或调试叠加层把它们与上一帧的值比较即可。`LoopbackConfig.Inbox` 设置集线器之后添加的对端的上限，`RelayTransportConfig.Inbox` 设置 `RelayTransport` 的上限。`InboxLimits` 中零表示使用默认值，负值表示取消上限或关闭告警。`RelayTransport` 的内层传输有自己的上限，所有经中继转发的对端都从中继到达内层传输，因此共用它的单个对端上限；在那里被丢弃的可靠消息会被重发。

```go
ir := tx.(netplay.InboxReporter)
ir.SetInboxLimits(netplay.InboxLimits{Unreliable: 512, ReliableWarning: 1024})

var lastWarnings, lastDropped uint64

// Each frame, after draining Recv:
st := ir.InboxStats()
if st.ReliableWarnings != lastWarnings {
	log.Printf("reliable backlog of %d packets", st.Reliable)
}
if st.UnreliableDropped != lastDropped {
	log.Printf("dropped %d stale unreliable packets", st.UnreliableDropped-lastDropped)
}
lastWarnings, lastDropped = st.ReliableWarnings, st.UnreliableDropped
```

### 发件队列上限

`WebSocketServer.Send` 与 `WebTransportServer.Send` 从不在调用方的 goroutine 上写客户端的连接。每个客户端有一个发件队列：`Send` 编码帧、放入队列后立即返回，由该客户端自己的 goroutine 按顺序写出，因此网络慢的玩家或不再读取的客户端只会拖慢自己的帧，不会拖住对局的 tick，也不会影响其他玩家。`WebTransportServer` 为每个客户端准备两个上限相同的发件队列：一个放共用一条 QUIC 流的 `ChannelReliableOrdered` 帧，一个放 `ChannelUnreliable` 数据报，因此不再确认 QUIC 数据包的客户端同样拖不住 `Send`。`Send` 在数据报入队时仍会检查其大小，超出时立即返回 `ErrPayloadTooLarge`。

`netplay.SendMany` 按给定顺序向一组 peer 发送同一个 payload，并返回发送失败的 peer ID 和第一个错误。传输层可以实现 `Multicaster`，一次解析所有会话并在同一把锁内排队，`LoopbackTransport` 已实现；未实现的传输层会按顺序逐个调用 `Send`。

每个发件队列最多保留 `DefaultOutboxFrames`（256）帧、共 `DefaultOutboxBytes`（4 MiB）。放不下的帧会先丢弃该客户端队列中最旧的 `ChannelUnreliable` 帧腾出空间，记入 `OutboxStats().UnreliableDropped`；仍放不下的不可靠帧本身被丢弃。放不下的 `ChannelReliableOrdered` 帧会结束该客户端的会话，因为丢弃它会破坏通道的顺序：`NextEvent` 报告 `PeerLeft`，`Reason` 为 `"outbox full"`，`Send` 对该客户端返回 `ErrDisconnected`，并记入 `OutboxStats().Overflows`。无论多大，空队列总能放下一帧。写入失败或超过 10 秒写超时时，服务端会关闭该客户端的连接，而不是在线路上留下半个帧，`NextEvent` 像对任何断开的连接一样报告 `PeerDropped`。

由于 `Send` 在写出之前就返回，它只报告 `ErrDisconnected`、`ErrUnknownPeer`、`ErrPayloadTooLarge` 和 `ErrClosed`。之后才失败的写入由 `NextEvent` 报告为 `PeerDropped`，不会由 `Send` 返回，该客户端队列中剩余的帧随之丢弃。`WebSocketServer.Kick` 与 `Close` 会先让每个客户端的写入 goroutine 写完已排队的帧，再写关闭帧，因此紧接其前发送的结算结果或告别消息能够送达；它们不等待连接就返回（`Close` 对所有客户端合计最多等待一秒），一秒内仍未取走这些帧的客户端会被直接断开。

两个服务端都实现 `OutboxReporter`：`SetOutboxLimits` 随时修改上限，对之后排队的帧生效；`OutboxStats` 报告所有已连接客户端合计排队的帧数和字节数，以及只增不减的计数器。`OutboxLimits` 中零表示使用默认值，负值表示取消上限。游戏需要一次发送大量可靠数据（例如关卡的初始状态）时，应调高上限而不是取消它：没有上限时，不再读取的客户端会让发给它的每一帧都留在服务端内存里，直到写超时关闭它的连接。

```go
srv.SetOutboxLimits(netplay.OutboxLimits{Frames: 512, Bytes: 8 << 20})

st := srv.OutboxStats()
log.Printf("%d frames (%d bytes) queued, %d sessions ended for overflow", st.Frames, st.Bytes, st.Overflows)
```

### 压缩

负载压缩默认关闭、按需启用，完全基于标准库 `compress/flate` 实现，并对压缩器、解压器及有界临时缓冲区做了池化复用：

- **WebSocket（`permessage-deflate`，RFC 7692）**：在 `Auth.Compression`（`WebSocketServer`）与 `DialOptions.Compression`（原生 `WebSocketTransport`）上设置 `CompressionConfig{Enabled: true}`，或调用 `SetCompression`。服务端协商 `permessage-deflate; server_no_context_takeover; client_no_context_takeover` 以限制单连接内存占用；当对端未提供或未接受该扩展时自动回退到未压缩帧。浏览器 WebAssembly 构建（`ws_js.go`）在服务端开启后，会通过浏览器内置 WebSocket 栈自动完成 `permessage-deflate` 协商与编解码。
- **UDP 与中继（按包可选 deflate）**：在 `Auth.Compression`（`UDPServer`）、`DialOptions.Compression`（`UDPClient`）、`RelayTransportConfig.Compression`（`RelayTransport`）或通过 `SetCompression`（`UDPServer`、`UDPClient`、`UDPTransport`、`RelayTransport`）设置 `CompressionConfig{Enabled: true}`。小于 `MinSize`（零值默认 `DefaultCompressionMinSize` = 256 字节）或压缩后体积未严格变小的负载直接原文发送，绝不膨胀。
  - 在 `UDPServer`、`UDPClient` 与 `UDPTransport` 上，通道字节的第 7 位（`0x80`）标记原始 deflate 压缩负载（在加密数据报中作为 AEAD 关联数据受完整性认证；先压缩再按 MTU 分片，重组后再解压）。
  - 在 `RelayTransport` 上，`RelayBody` 判别字节的第 7 位（`0x80`）标记原始 deflate 压缩负载（`0x81` 不可靠、`0x82` 可靠）。
  - 由于压缩标志逐包携带，即使接收方未开启 `Enabled`，也能透明解压来自已开启压缩对端的数据包。
- **解压炸弹防护**：每个解码器都通过上限为 `MaxInflated + 1` 的流式 `io.LimitReader` 读取解压字节（默认使用传输层上限：WebSocket 4 MiB、UDP 65000 字节、中继 64000 字节），绝不在解压前信任对端长度预分配缓冲。畸形流或超出上限的包会被拒收（`ErrDecompressionLimit`）并计入 `InboxStats().DecompressionRefused`。

```go
comp := netplay.CompressionConfig{
	Enabled:     true,
	MinSize:     256,
	MaxInflated: 64 << 10,
	Level:       1, // flate.BestSpeed
}
wsSrv, _ := netplay.ListenWebSocket(":8080", 1, netplay.Auth{Compression: comp})
udpSrv, _ := netplay.ListenUDPServer(":7777", 1, netplay.Auth{Compression: comp})
_ = wsSrv
_ = udpSrv
```

在 64 个实体的 `ServerWorld` 全量快照上的实测数据（`go tool nsgo test -bench BenchmarkNetplaySnapshotCompression ./pkg/online/netplay`，Apple Silicon）：

| 模式 | 线路字节 / 快照 | 压缩比 | 往返 CPU / 包（压缩 + 解压） | 1200 B MTU 下 UDP 分片数 |
| --- | --- | --- | --- | --- |
| 不压缩 | 2595 B | 1.00x | ~2.1 µs（拷贝） | 3 |
| Deflate 级别 1（`BestSpeed`） | 463 B | 5.60x | ~49 µs | 1 |
| Deflate 默认（级别 6） | 449 B | 5.78x | ~115 µs | 1 |

### 每个对等端的链路统计（RTT、抖动与丢包）

`netplay` 中的每个传输层均实现 `LinkReporter`：

```go
type LinkReporter interface {
	LinkStats(peer PeerID) (LinkStats, bool)
}
```

`LinkStats` 报告平滑往返时延（`RTT`，尚未测得时为零）、RFC 6298 RTT 方差（`RTTVar`）、`[0, 1]` 区间内的近期丢包率（`Loss`）、每个对等端的 `BytesSent`、`BytesRecv`、`PacketsSent` 与 `PacketsRecv` 计数，以及节流遥测（字节/秒发送速率 `SendRate`、出站节流队列待发负载字节 `QueuedBytes` 与预计排空时间 `DrainTime`）。当 `peer` 未连接或传输层已关闭时返回 `false`。

- **WebSocket（`WebSocketServer`、`WebSocketTransport`）**：原生端在 WebSocket 控制 `Ping` 帧中发送 8 字节单调递增令牌，并匹配回显的 `Pong` 计算 RTT。浏览器端（`js/wasm`）无法直接访问控制帧，因此会定期发送应用层 ping 帧（`0xFE`），由 `WebSocketServer` 原样回显为 `0xFF` 且不送入 `Recv`。由于 WebSocket 运行在 TCP 之上，`Loss` 始终为 `0`。
- **UDP（`UDPServer`、`UDPClient`、`UDPTransport`）**：`UDPClient` 在握手 cookie 往返阶段即可采集首个 RTT 样本，随后 `UDPClient` 与 `UDPServer` 在加密的 `udpPing`/`udpPong` 与 `udpServerPing`/`udpClientPong` 数据报中定期交换 8 字节单调令牌，并结合可靠通道 ACK 计时更新估计。丢包率通过接收数据报序列号空洞的 256 包滑动窗口估算。`UDPServer` 与 `UDPClient` 还会从各对等端的节流器填充 `SendRate`、`QueuedBytes` 与 `DrainTime`。
- **WebTransport（`WebTransportServer`、`WebTransportTransport`）**：原生与 `js/wasm` 端均通过流上定期应用层 ping/pong 测量 RTT，并通过 `ChannelUnreliable` 数据报序列号空洞估算丢包率。
- **中继（`RelayTransport`）**：直接暴露其 RFC 6298 平滑 RTT 与方差，以及不可靠空洞与可靠重传合并的丢包率；启用 `Congestion` 节流时还会填充 `SendRate`、`QueuedBytes` 与 `DrainTime`。
- **回环（`LoopbackTransport`）**：以 `2 * Latency` 报告 `RTT`、以 `(2/3) * Jitter` 报告 `RTTVar`，在滑动窗口中统计实际观测到的丢包率（收发前按配置的 `LossRate` 报告），并在 `LoopbackConfig.Bandwidth > 0` 时报告 `Bandwidth`/`QueuedBytes`/`DrainTime`。

`Router`、`SubTransport` 与 `NewCaptureTransport` 均会将 `LinkReporter` 透传到底层传输层。配合 [gamedebug](gamedebug.md#网络检查面板) 可在调试浮层实时查看每个对等端的 RTT 与丢包，配合 [gameserver](gameserver.md#tlsorigin健康检查与指标) 的 `gameserver.LinkCollector` 可导出到 Prometheus。
## 连接握手与重连

`WebSocketServer`、`WebTransportServer` 和 `UDPServer` 只在握手之后接纳客户端：客户端出示应用自定义的令牌，由 `Auth.Verify` 校验，服务端分配该客户端的 `PeerID` 并回传给它，或附带原因拒绝。被拒绝的客户端永远不会出现在 `Recv` 或 `Peers` 中。

```go
auth := netplay.Auth{
	// Check a signed token locally; the error text is sent to the client.
	Verify: func(peer netplay.PeerID, token []byte) error {
		if !validToken(token) {
			return errors.New("invalid token")
		}
		return nil
	},
	GracePeriod: 15 * time.Second, // a dropped client keeps its ID this long
}
srv, _ := netplay.ListenWebSocket(":8080", 1, auth) // or netplay.ListenUDPServer(":7777", 1, auth)

// Each server tick:
for ev, ok := srv.NextEvent(); ok; ev, ok = srv.NextEvent() {
	switch ev.Kind {
	case netplay.PeerJoined: // new ID
	case netplay.PeerDropped: // connection lost; ID and state kept for GracePeriod
	case netplay.PeerResumed: // same ID back within GracePeriod
	case netplay.PeerLeft: // 客户端关闭、宽限期到期、被 Kick 移除，或发件队列溢出（此时 ev.Reason 说明原因）
		roomMgr.Leave(roomOf(ev.Peer), ev.Peer)
		guard.Reset(ev.Peer)
	}
}
```

```go
cli, err := netplay.DialWebSocket("wss://play.example.com/game", token) // 或 netplay.DialUDP(addr, serverPubKey, token)
if errors.Is(err, netplay.ErrRejected) {
	// err is a *netplay.RejectError carrying the server's reason
}
me := cli.LocalID() // assigned by the server

// After a network drop (State() == netplay.ConnDisconnected):
_ = cli.Reconnect() // cli.Resumed() reports whether it kept its ID
```

- `NextEvent` 在被调用时检查宽限期与空闲超时，因此服务端应在每个 tick 与 `Recv` 一起轮询它。排队的生命周期事件（`PeerJoined`、`PeerDropped`、`PeerResumed`、`PeerLeft`）按先进先出顺序以均摊常数时间取出，不会静默丢弃。peer 处于宽限期内时，向它 `Send` 会返回 `ErrDisconnected`，`Peers` 也不会列出它。
- 客户端调用 `Close` 即为主动告别：服务端立即报告 `PeerLeft`，不再为其保留会话。原生 `WebSocketTransport` 的 `Close` 会继续读取，直到服务端回应它的关闭帧，最多等待一秒，因此仍在向它发送数据的服务端不会把这次告别当成掉线。服务端先结束会话再回应，因此 `Close` 收到回应的客户端可以立即重新连接，不会因为旧的席位、账号或 `MaxActivePerIP` 名额而被拒绝。`Reconnect` 则不算告别，即使连接仍处于打开状态也是如此：浏览器关闭旧连接时会带上一个关闭码，服务端据此将其视为掉线。
- `WebSocketServer.Kick(peer, reason)` 与 `UDPServer.Kick(peer, reason)` 立即结束指定 peer 的会话，并在 `PeerEvent.Reason` 中携带原因报告 `PeerLeft`：会话的恢复密钥随之销毁，客户端的 `Reconnect` 无法恢复该会话，只有在 `Verify` 再次接受其令牌时才能作为新 peer 加入。已连接的 WebSocket 客户端会先收到此前已发送给它的帧，再收到一个带应用关闭码 4001 和原因的关闭帧，已连接的 UDP 客户端会收到一个加密的踢出数据报（发送三次，因为 UDP 可能丢包）；随后两者的 `Err` 都会返回 `*KickError`（与 `netplay.ErrKicked` 匹配）——在浏览器中同样如此。处于宽限期内的 peer 不会收到消息，它的下一次握手只是无法恢复而已。`Kick` 对没有会话的 ID 返回 `ErrUnknownPeer`。
- `WebSocketServer.SetDraining(reason, retryAfter)`、`UDPServer.SetDraining(reason, retryAfter)` 与 `WebTransportServer.SetDraining(reason, retryAfter)` 将服务端切入排空模式：新的握手（包括正在 `Verify` 中等待的握手）会以 `RejectMaintenance`、`reason`（为空时默认 `"draining"`）和 `retryAfter` 被拒绝，而已经连接的 peer 保持会话，宽限期内掉线的 peer 仍可恢复。`gameserver.Drain` 在有序关停期间调用它。
- `WebSocketServer.ExtendGrace(peer, d)` 与 `UDPServer.ExtendGrace(peer, d)` 把一个 peer 的宽限期提高到自掉线起至少 `d`；设置了 `Auth.MaxGracePeriod` 时以其为上限，因此房间可以为排位赛让单个座位保留得比 `Auth.GracePeriod` 更久。在 peer 仍连接时调用，即为它下一次掉线设定窗口；在宽限期内调用则延长当前窗口。它永远不会缩短窗口，对没有会话的 ID 返回 `ErrUnknownPeer`。
- 服务端最多保留 `Auth.MaxPeers` 个会话（默认 1024），处于宽限期内的 peer 也计算在内；超出后客户端会以原因 `server full` 被拒绝。不设置 `Verify` 时任何人都能加入，因此可从互联网访问的服务端务必设置它。
- 恢复会话需要出示上一次欢迎消息中的密钥，服务端每次握手都会更换该密钥；仅凭 ID 无法接管会话。超过宽限期后，只要令牌仍然有效，`Reconnect` 会作为新 peer 重新加入。
- 在浏览器中 `DialWebSocket` 与 `DialWebTransport` 会立即返回：欢迎消息到达之前 `State` 为 `ConnConnecting`、`LocalID` 为 0，此间发送的包会排队。被拒绝时转为 `ConnDisconnected`，`Err` 返回 `*RejectError`。
- `WebTransportServer` 按 `Auth.IdleTimeout`（默认 10 秒，最少 3 秒）设置 QUIC 的 `MaxIdleTimeout`，并每隔其三分之一发送一次 QUIC 心跳；原生 `WebTransportTransport` 每 2 秒发送一次心跳，空闲超时 10 秒。`Close` 会发送告别信号（服务端立即报告 `PeerLeft`）；`Reconnect` 以关闭码 `4000` 关闭旧会话，服务端会按 `Auth.GracePeriod` 保留会话。
- `WebSocketServer` 每隔 `Auth.IdleTimeout` 的三分之一（默认 10 秒，最少 3 秒）向每个客户端发送一次 ping，在这段时间内没有收到客户端的任何字节（连 pong 都没有）就会把它判为掉线，这样网络消失却没有关闭 TCP 连接的客户端不会永远占着会话和 ID。浏览器会自动回应 ping。原生 `WebSocketTransport` 每 2 秒向服务端发送一次 ping，10 秒内没有收到任何字节就转为 `ConnDisconnected`。只要字节持续到达，慢慢传来的大帧也会被完整读取。这些超时使用墙上时钟，而不是 `Auth.Now`。`WebSocketServer.Close` 会同时向所有客户端发送关闭帧，对不读取数据的客户端最多等待一秒。
- WebSocket 帧的负载按实际到达的字节读取，而不是按帧头声明的长度预先分配，握手请求也不能超过合法请求的长度，因此客户端声明一个很大的帧后再慢慢发送，也无法占用它尚未发送的内存。控制帧（`Close`、`Ping`、`Pong`）遵循 RFC 6455 §5.5：分片控制帧、负载超过 125 字节的控制帧以及保留控制操作码（`0xB`–`0xF`）会被拒绝。
- UDP 会话运行基于 `Noise_NK_25519_ChaChaPoly_SHA256` 的第 3 版握手：`DialUDP(addr, serverKey, token)` 依据服务端的静态 X25519 公钥在无需证书的情况下认证服务端，在消息 1 中加密传输客户端令牌与恢复密钥，并在加密的消息 2 中接收服务端分配的 ID 与新的恢复密钥（欢迎消息不再携带数据包密钥）。第 1 版和第 2 版握手请求会收到既有的版本拒绝，因此客户端与服务端需要同时升级。
- 发送消息 1 之前，UDP 客户端先请求一个 cookie，服务端回复一个 cookie：用随机密钥对客户端地址、握手 nonce 和 5 秒时间窗口计算的 HMAC，服务端不为它保存任何状态。消息 1 携带该 cookie，并把它纳入 Noise prologue。只有携带在当前或上一个时间窗口内发给其源地址的 cookie 的握手请求才会被解密、占用会话名额并进入 `Auth.Verify`；其他握手请求只会收到一个比请求更小的新 cookie。伪造源地址的发送方看不到自己的 cookie，因此无法占满 `Auth.MaxPeers`，也无法让服务端运行 `Verify`；从其他地址重放截获的握手请求也无法解密。在 cookie 有效期内从客户端自己的地址重放的握手请求不会让任何人加入：服务端忽略最近两个时间窗口内已接纳过的 nonce；客户端因拿到更新的 cookie 而重建握手请求时，服务端把它重新绑定到已有会话，而不是再接纳一次。`DialUDP` 与 `Reconnect` 会自动完成这次往返，每次握手因此多一次往返。
- 服务端的静态 X25519 公钥需通过带外渠道分发：若客户端从配置文件读取公钥或需要在服务端重启后重连，请设置持久化的 `Auth.StaticKey`（`ecdh.X25519()` 私钥）；若将 `Auth.StaticKey` 留空，每次监听会生成新的 X25519 密钥对，可通过匹配票据分发 `srv.PublicKey().Bytes()`（客户端用 `ecdh.X25519().NewPublicKey` 解析）。缺失或非 X25519 密钥会返回 `ErrInvalidKey`。
- UDP 握手之后，每个数据报都使用 Noise split 派生的两把方向性密钥做 ChaCha20-Poly1305 认证加密：10 字节明文头部（`type`、`peer`、`seq`、`channel`）作为关联数据参与认证，后接密文与 16 字节 Poly1305 标签（总开销 26 字节），使用隐式的 `direction || peer || seq` nonce 与 64 项重放窗口。发送和接收都会在 32 位序号即将回绕时拒绝继续使用（返回 `ErrSequenceExhausted`）；调用 `Reconnect` 会执行一次新的 Noise NK 握手来更换会话密钥并重置序号。`UDPClient` 空闲时每秒发送一次心跳；静默超过 `Auth.IdleTimeout`（默认 10 秒，最少 3 秒）的客户端视为掉线。服务端只回应至少 128 字节的握手请求，且回复永远不超过收到的字节数。
- 在 `UDPTransport` 上，`AddPeerKey(id, addr, key)` 用 32 字节预共享密钥为点对点数据报提供相同的 26 字节 ChaCha20-Poly1305 封装、重放窗口、防反射保护与序号回绕拒绝（使用新密钥再次调用 `AddPeerKey` 即可换钥）；声称来自已设密钥对端的明文数据报会被丢弃。普通 `AddPeer` 保持无认证、无加密，仅适用于受信任的局域网环境与测试。
- WebSocket 握手（第 2 版）在应用层不加密，生产环境请使用 `wss://`（`ListenWebSocketTLS` / `ListenWebSocketTLSFiles`）。

`ReconnectSupervisor.Run(ctx, connect)` 以有界指数退避重试连接函数：最多调用 `connect` `MaxAttempts` 次（为零时为 5 次），每次失败后等待的时长从 `BaseDelay`（为零时为 250 毫秒）起逐次翻倍，最多为 `BaseDelay` 的 32 倍，另加最多一个 `BaseDelay` 的随机抖动。`connect` 成功时返回 nil，等待期间 context 结束时返回 `ctx.Err()`，次数用尽时返回包装后的最后一次 `connect` 错误；每次 `Run` 都从零开始计数。`Run` 会阻塞，请在单独的 goroutine 中调用，以免阻塞游戏循环，并且只在它返回后读取 `State` 与 `Attempts`。

### 结构化拒绝与客户端版本门禁
连接握手是版本 2：hello 携带客户端版本，拒绝携带错误码和可选的稍后重试提示，客户端按 `netplay.RejectCode` 分支，不必匹配文案，就能给出「更新游戏」或「服务器维护中，稍后再试」这类界面。

```go
auth := netplay.Auth{
	// 客户端版本会传到校验函数，返回的错误码也由你决定。
	VerifyHello: func(h netplay.Hello) error {
		if !validToken(h.Token) {
			return &netplay.RejectError{Code: netplay.RejectInvalidToken, Reason: "invalid token"}
		}
		if banned(h.Peer) {
			return &netplay.RejectError{Code: netplay.RejectBanned, Reason: "banned"}
		}
		return nil
	},
	MinClientVersion: "1.4.0", // 更低或无法解析的版本得到 RejectUpdateRequired
}

cli, err := netplay.DialWebSocketWith(url, netplay.DialOptions{Token: token, ClientVersion: "1.4.2"})
// DialUDPWith(addr, serverPubKey, opts) 与 DialWebTransportWith(url, opts, wtOpts) 接受同样的选项。
var rejected *netplay.RejectError
if errors.As(err, &rejected) {
	switch rejected.Code {
	case netplay.RejectUpdateRequired: // 打开应用商店
	case netplay.RejectMaintenance:    // 按 rejected.RetryAfter 等待，或提示暂时无法进入
	}
}
```

- `Auth.VerifyHello` 优先于 `Auth.Verify`，并通过 `Hello.ClientVersion` 拿到客户端版本、通过 `Hello.RemoteAddr` 拿到规范化的远端地址。返回 `*RejectError` 可指定错误码、原因和重试提示；其他错误一律按 `RejectInvalidToken` 上报。
- `Auth.MinClientVersion` 是点分数字：更低、缺失或无法解析的版本会被 `RejectUpdateRequired` 拒绝。`MinClientVersion` 本身不是点分数字时关闭门禁，而不是拒绝所有人。
- 错误码有 `RejectUnspecified`、`RejectServerFull`、`RejectMaintenance`、`RejectUpdateRequired`、`RejectBanned`、`RejectInvalidToken`、`RejectHandshakeVersion` 和 `RejectAlreadySignedIn`；服务器不知道等待时间时 `RejectError.RetryAfter` 为零。
- 版本 1 客户端读不了版本 2 的拒绝，所以服务器对版本 1 的 hello 回旧布局的拒绝，客户端仍能读成 `RejectHandshakeVersion`；版本 1 服务器会拒绝版本 2 客户端，因此两端要一起升级。

### 对等端远端地址与受信任代理

`WebSocketServer`、`UDPServer`、`WebTransportServer` 与 `UDPTransport` 均实现 `AddrReporter`，`ListenServerTransport`、`Router`、`SubTransport` 与 `NewCaptureTransport` 会将其透传到底层传输层：

```go
auth := netplay.Auth{
	TrustedProxies: []string{"127.0.0.1", "10.0.0.0/8"},
	VerifyHello: func(h netplay.Hello) error {
		if rateLimited(h.RemoteAddr.Addr()) {
			return &netplay.RejectError{
				Code:       netplay.RejectBanned,
				Reason:     "too many connections",
				RetryAfter: 30 * time.Second,
			}
		}
		return nil
	},
}
srv, err := netplay.ListenWebSocket(":8080", 1, auth)
if err == nil {
	if addr, ok := srv.RemoteAddr(peer); ok {
		log.Printf("peer %d connected from %s", peer, addr)
	}
}
```

- `RemoteAddr(peer)` 返回已连接对等端规范化后的 `netip.AddrPort`（IPv4 映射的 IPv6 地址还原为 IPv4，去掉 IPv6 区域后缀）；对未知对等端、处于宽限期内的对等端、尚在 `Verify` 中的握手、`ListenHost` 的本地进程内玩家或已关闭的服务端返回 `(netip.AddrPort{}, false)`。客户端在新的套接字上重连并恢复会话后，`RemoteAddr(peer)` 会更新为新的地址。
- `Hello.RemoteAddr` 在 `Auth.VerifyHello` 期间携带相同的解析结果，便于服务端在接纳连接前执行按 IP 的限流或封禁。
- 在 `WebSocketServer` 与 `WebTransportServer` 上，转发 HTTP 请求头（RFC 7239 `Forwarded` 与 `X-Forwarded-For`）**默认被忽略**。将 `Auth.TrustedProxies` 设为反向代理的 IP 或 CIDR 前缀即可启用解析；非法 IP、非法 CIDR 或带区域后缀的 IPv6 条目会在构造服务端时报错。
- 当直接相连的套接字对端命中 `Auth.TrustedProxies` 时，服务端按从右到左的顺序解析转发头，跳过位于 `Auth.TrustedProxies` 内的代理跳，返回最右侧不受信任的客户端地址（若所有跳都在受信任列表中，则返回最左侧的受信任跳）。格式非法的请求头会安全回退到直接套接字对端地址；未携带端口的条目返回 `Port() == 0`。同时存在 `Forwarded` 与 `X-Forwarded-For` 时，`Forwarded` 优先；只生成其中一种头的反向代理应剥离客户端自带的另一种头。
- `UDPServer` 忽略 `Auth.TrustedProxies`，始终返回通过无状态 cookie 校验后的 UDP 源地址与端口。

### 单账号单一在线会话

要把每个会话绑定到玩家账号，并防止同一个账号同时持有两个在线会话（例如客户端重启丢失了恢复密钥，或在第二台设备上登录），设置 `Auth.Identify` 来替代 `Auth.Verify` 或 `Auth.VerifyHello`：

```go
auth := netplay.Auth{
	// 返回令牌对应的账号 ID，返回 "" 表示匿名会话。
	Identify: func(peer netplay.PeerID, token []byte) (string, error) {
		account, err := verifyPlayerToken(token)
		if err != nil {
			return "", err
		}
		return account, nil
	},
	DuplicateLogin: netplay.ReplaceOld, // 默认；也可设为 netplay.RejectNew
	GracePeriod:    15 * time.Second,
}
srv, err := netplay.ListenWebSocket(":8080", 1, auth) // 或 netplay.ListenUDPServer / ListenWebTransport
```

- `Auth.Identify` 与 `Verify` 一样在预留槽位与提交会话之间、不持锁地运行。返回 `*RejectError` 可指定拒绝错误码与重试提示；其他错误一律映射为 `RejectInvalidToken`。同时设置 `Identify` 与 `Verify` 或 `VerifyHello` 会让服务端构造函数返回错误。
- 返回空账号（`""`）表示匿名会话：匿名会话永远不会去重，`PeerEvent.Account` 为空，`Account(peer)` 返回 `("", false)`，`PeerByAccount("")` 返回 `(0, false)`。
- 对于非空账号，去重检查在提交会话时于服务端互斥锁下执行，同时覆盖已连接会话与处于宽限期内的会话，因此同一账号的两个并发握手最终只会留下一个在线会话。
- `ReplaceOld`（默认）会在接纳新连接之前以原因 `"replaced"` 踢出旧会话：旧会话的恢复密钥随之销毁、无法再恢复，已连接的旧客户端会收到原因为 `"replaced"` 的 `*KickError`，且 `NextEvent` 会严格先报告旧会话的 `PeerLeft`（携带 `Account` 与 `Reason: "replaced"`），再报告新会话的 `PeerJoined`。
- `RejectNew` 会以 `RejectAlreadySignedIn`（`"already signed in"`）拒绝新握手，并保持原有会话（无论在线还是处于宽限期内）不变。
- 凭有效密钥的会话恢复（`Reconnect` 或 `Dial*Resume`）属于同一会话，绝不算重复登录，也不会再次调用 `Identify`。账号绑定仅保存在服务端本地，不改变握手报文格式。
- 已绑定账号的会话的每条 `PeerEvent`（`PeerJoined`、`PeerDropped`、`PeerResumed`、`PeerLeft`）都携带 `Account`。`WebSocketServer`、`UDPServer` 与 `WebTransportServer` 上的 `Account(peer)` 与 `PeerByAccount(account)` 可查询当前映射（包含处于宽限期内的会话）。
## 消息路由器

`Router` 包装单个 `Transport`，成为 `tx.Recv` 的唯一调用方，并在每帧按到达顺序根据前导 `uvarint` `MessageID` 将数据包分发给各消费者的 `SubTransport` 视图和带类型的应用处理器：

```go
r := netplay.NewRouter(serverTx)
world := netplay.NewServerWorld(r.Sub(netplay.KindReplication))
lockstep := netplay.NewLockstepSession(netplay.LockstepConfig{
	Transport: r.Sub(netplay.KindLockstep),
	Sim:       sim,
	Peers:     []netplay.PeerID{1, 2},
})
r.HandleRaw(3001, func(id netplay.MessageID, pkt netplay.Packet) error {
	// 也可配合 `game wire` 生成的类型使用：
	// netplay.Handle(r, chatpb.SayID, func(from netplay.PeerID, m *chatpb.Say) error { ... })
	_, _ = id, pkt
	return nil
})
r.Use(func(next netplay.Handler) netplay.Handler {
	return func(id netplay.MessageID, pkt netplay.Packet) error {
		// 限流防护、鉴权或审计检查。
		return next(id, pkt)
	}
})

// 每帧一次：取空 serverTx 并按到达顺序分发。
r.Poll()
_, _ = world, lockstep
```

- **线路信封**：每条经路由器发送的包均以 `uvarint` 编码的 `MessageID` 开头，紧跟原始负载字节（`AppendEnvelope` / `DecodeEnvelope`）。ID `0` 非法（计入 `Stats().Malformed`）。ID `1`–`15`（`ReservedMessageIDMax`）保留给 `pkg/online/netplay` 内置消费者（`KindReplication = 1`、`KindLockstep = 2`、`KindRollback = 3`、`KindMembership = 4`、`KindRelay = 5`、`KindRPCRequest = 6`、`KindRPCResponse = 7`、`KindRoomState = 8`、`KindHostMigration = 9`、`KindSignaling = 10`、`KindVoice = 11`）；应用 Schema 在 `*.wire.yaml` 中通过 `module.base` 声明 `>= 16` 的显式 ID（见 [netplay/wire](netplay-wire.md#路由模块与显式消息-id)），`game check` 会拒绝重复、越界、保留区间及已退役的 ID。
- **消费者 `Transport` 视图（`Sub`）**：`r.Sub(id)` 返回实现 `Transport`、`Multicaster`、`InboxReporter` 与 `LinkReporter` 的 `*SubTransport`。发送时自动加前缀 `uvarint(id)`，接收时剥离信封后进入该视图收件箱，从而让 `ServerWorld`、`ClientWorld`、`LockstepSession`、`RollbackSession`、`Relay` 与 `RelayTransport` 共享同一连接而互不抢包。关闭单个 `SubTransport` 仅关闭该视图，不会关闭路由器或底层传输；`r.Close()` 才会关闭全部视图及底层传输。
- **零分配类型化分发（`Handle` / `Send`）**：`netplay.Handle(r, msgID, fn)` 接受任何实现 `WireDecoder` 的指针类型（`game wire` 会自动生成 `DecodeWire` / `AppendWire` 方法），为每个处理器复用同一消息实例，使稳态下的 `Poll` 与 `Send` 零堆分配。处理器若需在返回后保留切片内容，必须自行拷贝。
- **中间件（`Use`）**：`r.Use(mw...)` 按注册顺序从外到内包装所有处理器与 `Sub` 视图（先注册的在最外层），且不受 `Use` 与 `Handle`/`Sub` 调用先后顺序影响。中间件不调用 `next` 直接返回错误即可拦截该包、累加 `Stats().HandlerErrors` 并触发 `SetOnError`，同时不中断 `Poll` 对其余数据包的分发。
- **未知 ID**：未注册处理器或无打开 `Sub` 视图的 `MessageID` 会计入 `Stats().UnknownIDs` 并直接丢弃，不会传给任何处理器。

### 请求/响应 RPC

`netplay.Serve` 与 `netplay.Call` 在 `Router` 之上提供非阻塞的请求/响应 RPC，内置关联 ID、超时截止、结构化状态码与跨会话恢复的幂等重试：

```go
const buyItemID netplay.MessageID = 3101

// 服务端：处理器在 serverRouter.Poll 的对局 tick 中执行。
serverRouter := netplay.NewRouter(serverTx)
serverRouter.SetRPCCacheSize(64)
netplay.Serve(serverRouter, buyItemID, func(from netplay.PeerID, req *wire.InputFrame) (*wire.InputFrame, error) {
	if req.Bits == 0 {
		return nil, netplay.StatusError(netplay.CodeInvalidArgument, "missing item")
	}
	return &wire.InputFrame{Tick: req.Tick, Peer: uint32(from), Bits: req.Bits}, nil
})

// 客户端：绝不阻塞；done 在后续 tick 的 clientRouter.Poll 中回调。
clientRouter := netplay.NewRouter(clientTx)
netplay.Call(clientRouter, 1, buyItemID, &wire.InputFrame{Tick: 1, Peer: 2, Bits: 7},
	netplay.CallOptions{Timeout: 5 * time.Second},
	func(res *wire.InputFrame, err error) {
		var st *netplay.Status
		if errors.As(err, &st) {
			log.Printf("rpc failed (%v): %s", st.Code, st.Message)
			return
		}
		_ = res
	})

// 每个服务端 tick：通过 serverRouter.NextEvent 排空对端事件（或把
// srv.NextEvent 结果传给 serverRouter.HandlePeerEvent），使 PeerLeft
// 清理该对端的去重缓存。
for ev, ok := serverRouter.NextEvent(); ok; ev, ok = serverRouter.NextEvent() {
	_ = ev
}
serverRouter.Poll()
clientRouter.Poll()
```

- **线路格式**：请求走 `ChannelReliableOrdered`，封装在 `KindRPCRequest`（`6`）路由器信封内，布局为 `methodID(uvarint) | requestID(uvarint) | body`（`AppendRPCRequest` / `DecodeRPCRequest`）；响应同样走 `ChannelReliableOrdered`，封装在 `KindRPCResponse`（`7`）信封内，布局为 `requestID(uvarint) | code(uvarint) | msgLen(uvarint) | msg(UTF-8) | body`（`AppendRPCResponse` / `DecodeRPCResponse`）。请求 ID 是按对端单调递增的 `uvarint`，从 `1` 开始。
- **状态码与内部错误隐藏**：内置 `Code` 包括 `CodeOK`（`0`）、`CodeInvalidArgument`（`1`）、`CodeNotFound`（`2`）、`CodePermissionDenied`（`3`）、`CodeRateLimited`（`4`）、`CodeUnavailable`（`5`）、`CodeDeadlineExceeded`（`6`）和 `CodeInternal`（`7`）；游戏自定义错误码从 `CodeCustomMin`（`1000`）起编号。处理器返回（或包装）`*Status` 时，其 `Code` 与 `Message`（按 UTF-8 字符边界截断至 `MaxStatusMessageBytes` = `1024` 字节）会传回客户端；返回任何其他普通 `error` 时，客户端只收到不带消息文本的 `CodeInternal`，绝不泄露服务端内部细节，同时原始错误仍会报告给 `Router.SetOnError`。`StatusCode(err)` 可提取错误码，`CodeDeadlineExceeded` 通过 `errors.Is` 匹配 `context.DeadlineExceeded`。
- **去重缓存与 `PeerLeft`**：服务端按对端以 `requestID` 为键缓存最近 `N` 条已编码响应（默认 `DefaultRPCCacheSize` = `64`，可通过 `SetRPCCacheSize` 配置；负值关闭缓存）。同一对端重复发来相同的 `requestID` 时，直接返回缓存响应而不再执行处理器，避免断线重连引发重复扣款或双倍购买。通过 `Router.NextEvent()` 消费或通过 `Router.HandlePeerEvent(ev)` 转发 `PeerLeft` 时，该对端的去重缓存会被立即清空。
- **会话恢复重发与确定性超时**：`CallOptions.Timeout`（默认 `DefaultRPCTimeout` = `5s`；负值禁用超时）基于路由器时钟（`Router.Now`，可通过 `Router.SetClock` 覆写），且对 `*LoopbackTransport` 默认绑定到 `LoopbackHub.Now()`，使回环测试完全确定。当客户端传输（`WebSocketTransport`、`WebTransportTransport`、`UDPClient`）在服务端宽限期内恢复会话，或调用 `HandlePeerEvent(PeerEvent{Kind: PeerResumed, Peer: server})` 时，`Router.Poll()` 会携带原请求 ID 重发所有未过期的在途请求。若重连未恢复旧会话而是以新身份重新加入，在途调用会以 `CodeUnavailable` 失败，避免在新 `PeerID` 下重复执行。
- **中间件与原始字节接口**：`Router.Use` 同样包装 `KindRPCRequest` 与 `KindRPCResponse`。若中间件通过返回 `*Status`（例如 `CodeRateLimited` 或 `CodePermissionDenied`）拦截 `KindRPCRequest`，路由器会立即回传该状态响应且不写入去重缓存。`Router.ServeRaw` 与 `Router.CallRaw` 是泛型 `Serve` / `Call` 的原始字节版本，`Router.RPCStats()` 报告已处理请求数、缓存命中、缓存驱逐、重发、超时及缓存占用情况。

## 服务端权威增量复制

在动作、合作或竞技场游戏中，用 `ServerWorld` 与 `ClientWorld` 同步实体状态。`ServerWorld.Step(tick)` 跟踪每个客户端已确认的快照并发送紧凑的字段级增量（必要时自动回退为全量快照）：

```go
// 服务端：
server := netplay.NewServerWorld(serverTx)
heroID := server.Spawn(netplay.EntityState{
	ComponentState: netplay.ComponentState{Kind: 1, X: 100, Y: 50},
})
server.Update(heroID, updatedState)
_ = server.Step(tick)

// 客户端：
client := netplay.NewClientWorld(clientTx, serverID)
client.OnSpawn = func(e netplay.EntityState) { /* 创建表现层节点 */ }
client.OnDespawn = func(id netplay.EntityID) { /* 移除表现层节点 */ }

client.Poll()
client.Predict(heroID, localCmd, applyInput)
renderEntities := client.Interpolate(renderTick) // 平滑插值远端实体
_ = renderEntities
```

可通过 `server.Stats()`、`client.PredictedState(id)`、`client.PredictedRenderState(id)`、`client.LastProcessedInputSeq()`、`client.Reconciliations()` 与 `client.LastReconcileError()` 监控带宽与纠偏误差。

- **输入序号确认与平滑纠偏**：在存在 RTT 与丢包的服务端权威玩法中，服务端处理每条客户端输入后调用 `server.SetPeerInputSeq(peer, seq)`，让快照原子回传 `LastProcessedInputSeq`；客户端通过 `client.PredictInput(entityID, seq, cmd, apply)` 将本地输入写入有界环形缓冲（上限由 `ReconciliationConfig.MaxPendingInputs` 控制，默认 128）。配置 `client.SetReconciliationConfig(ReconciliationConfig{SmoothingRate, MaxSmoothDistance})` 并在每帧调用 `client.StepPredictionSmoothing(dt)` 后，`client.PredictedState(id)` 始终保持精确模拟状态，而 `client.PredictedRenderState(id)` 会对 `MaxSmoothDistance` 以内的纠偏误差做指数衰减平滑，超出阈值则直接瞬移对齐。
- **Hermite 插值与有界外推**：调用 `client.InterpolateHermite(renderTick)`（或设置 `InterpolationConfig.Mode = SnapshotInterpolateHermite`）可结合位置与速度（`VX`/`VY`）做三次 Hermite 插值以贴合曲线轨迹。设置 `InterpolationConfig.MaxExtrapolationTicks`（可选 `ExtrapolationVelocityDamping` 与 `ConvergenceTicks`）可在短暂丢包间隙内对移动实体做有界航位推算，并在快照恢复后平滑收敛。

- `Step` 交给 `Transport.Send` 的负载永远不超过 `DefaultMaxSnapshotSize`（60000 字节，UDP、中继和 WebSocket 都能容纳），或通过 `server.SetMaxSnapshotSize(n)` 设置的大小。更大的完整快照会被拆成若干分片，`ClientWorld` 在全部到齐后重新组装再应用；超出上限的增量快照会改为发送拆分后的完整快照。丢失一个分片只损失这一份快照：客户端不会确认它，下一次 `Step` 会重新发送一份完整快照。`Stats().PacketsSent` 按分片计数，`SnapshotsSent` 按整份快照计数。单个实体自身就放不进一个分片时，`Step` 返回指明该实体的 `ErrPayloadTooLarge`。
- tick 为 `uint32`，按序列号算术（serial number arithmetic）比较先后，因此计数器在 2^32 个 tick 后回绕（60 Hz 下约 2.27 年）时复制仍能继续工作。`Interpolate` 以最新快照的 tick 为基准、按模 2^32 解读 `renderTick`，所以 `float64(latest) - delay` 在回绕前后都能正常工作。服务端在同一 epoch 内从头计数 tick 时，客户端会把这些 tick 当作过期快照：请在新一局的第一份快照之前调用 `client.Reset()`，它会丢弃所有快照、预测与 epoch，并通过 `OnDespawn` 报告每个已知实体；也可以用 `server.SetEpoch` 开始新一局，让客户端自行跟上。

### 服务端时钟与自适应插值延迟

`ClientWorld` 根据快照到达时间与传输层的 `LinkStats` 持续估计服务端时钟：

- `client.ServerTick()` 返回平滑、单调的服务端*当前*模拟 tick 估计值（`float64`，已按传输层 RTT 的一半补偿单向时延）；首份快照到达前或 `Reset` 后返回 `0`。
- `client.RenderTick(opts RenderTickOptions)` 直接返回适合传给 `client.Interpolate` 的渲染 tick：它在快照流之后保留自适应插值缓冲（以 tick 计为 `MinDelay + JitterMultiplier * max(arrivalJitter, RTTVar)`，并钳制在 `[MinDelay, MaxDelay]` 之间；抖动骤增时快速拉宽，网络平稳后缓慢回落）。
- 已知服务端模拟频率时可调用 `client.SetTickRate(hz)`；未设置时 `ClientWorld` 会依据快照到达间隔自动估算（样本不足前默认 60 Hz）。`client.SetClock(now)` 可覆写时钟（在 `*LoopbackTransport` 上默认使用 `LoopbackHub.Now`，保证回环测试确定性）。

```go
client.SetTickRate(60)
client.Poll()
renderTick := client.RenderTick(netplay.RenderTickOptions{
	MinDelay:         2,
	MaxDelay:         10,
	JitterMultiplier: 2,
})
renderEntities := client.Interpolate(renderTick)
```

### 客户端所有权实体与权威转移

并非所有需要复制的实体都要在服务端做完整模拟：合作或休闲游戏中的外观状态、瞄准方向、镜头目标或载具可以由拥有该实体的客户端直接更新，由服务端校验后沿同一套增量压缩快照流同步给其他对等端。

```go
// 服务端：生成时指定初始客户端所有权、校验更新、运行时转移权威。
id := server.Spawn(state, netplay.Owner(peerA)) // 默认所有者为 0（服务端）
server.OnOwnerUpdate = func(peer netplay.PeerID, id netplay.EntityID, next *netplay.EntityState) bool {
	prev, ok := server.Entity(id)
	return ok && validMove(prev, *next) // 返回 false：保留服务端副本并纠偏客户端
}
server.SetOwner(id, peerB) // 权威转移，在下一次 Step 时生效并同步

// 客户端：仅在拥有实体时发布本地状态。
client.OnOwnerChanged = func(id netplay.EntityID, prev, next netplay.PeerID) {
	// 响应获得或失去所有权。
}
if client.Owns(id) {
	client.Publish(id, localState) // 不可靠发送，最新者胜出
}
```

- **所有权生命周期**：每个 `EntityState` 都携带 `Owner`（`PeerID(0)` 表示服务端拥有，非零为客户端的 `PeerID`），随完整、增量与分片快照一起复制，因此每个客户端上的 `ClientWorld.Owns` 与 `ClientWorld.OnOwnerChanged` 都能准确工作。`ServerWorld.Update` 会保留实体的 `Owner`（转移权威请调用 `SetOwner`），当服务端覆盖了客户端拥有的字段时会自动把权威值发回给所有者。拥有该实体的对等端断开连接（不再出现在 `Transport.Peers()` 中）后，下一次 `Step` 会将其拥有的实体归还给服务端（`Owner = 0`），即使当时已无其他在线对等端也是如此。
- **不可靠、最新者胜出、无回声**：`ClientWorld.Publish` 通过不可靠通道发送 `OwnerUpdate`，携带客户端最新确认的 tick 与按实体递增的序号。`ServerWorld.Step` 会拒绝非当前所有者发来的更新、丢弃过期或乱序的数据包，并在每个 tick 对每个实体最多调用一次 `OnOwnerUpdate`（取最新序号）。被接受的更新会在下一次增量快照中同步给其他对等端，而发送给所有者自身的增量快照会跳过其拥有的字段，避免看到自己的回声。
- **校验与纠偏**：`OnOwnerUpdate` 返回 `false` 时服务端保留原有副本；若 `OnOwnerUpdate` 裁剪了 `*next` 中的字段并返回 `true`，服务端保留裁剪后的副本。两种情况下，服务端都会在后续发送给所有者的增量快照中强制带上客户端拥有的字段，直到所有者确认了该纠偏所在或之后的 tick，即使发生丢包或带宽预算延迟也能把客户端重置回服务端状态。
- **重连期间的转移**：对等端断线重连后，服务端会清除其旧的对等端状态并发送一份完整快照。所有权在断线期间已转移时，重连客户端在收到完整快照前发出的过期 `OwnerUpdate` 会被拒绝，应用完整快照后会更新 `Owns` 并触发 `OnOwnerChanged`。
- **结合实体布局的按字段所有权**：通过 `ServerWorld.SetLayouts` 与 `ClientWorld.SetLayouts` 绑定 `LayoutDocument`。布局中标记 `owner: client` 的字段允许由实体所有者更新；其余字段（默认 `owner: server`，以及 `ID`、`Kind`、`Owner`）始终仅限服务端修改，永远不会接受来自客户端的改动。
- **限流**：使用 `gameserver.Guard.WrapTransport` 包装服务端传输，并配置 `gameserver.Limits.OwnerUpdatesPerSecond`（以及可选的 `BurstOwnerUpdates`），可按对等端限制 `OwnerUpdate` 速率而不影响快照确认包。

#### 信任模型

客户端所有权是为了换取低延迟响应和更简洁的玩法代码，**并不**意味着客户端可信：

1. **身份与权威门禁**：`ServerWorld` 对每条 `OwnerUpdate` 都会校验 `pkt.From == entity.Owner`（且 `Owner != 0`）以及当前复制 epoch。非所有者、调用 `SetOwner` 后的前所有者以及已断开的对等端都无法修改实体。
2. **仅服务端字段对客户端不可写**：`ID`、`Kind`、`Owner` 以及布局中未标记 `owner: client` 的全部字段永远不会从客户端数据包中复制，防止客户端伪造实体类型、绕过布局约束或篡改生命值、分数等服务端权威字段。
3. **玩法不变量必须由服务端校验**：`OnOwnerUpdate` 为 `nil` 时会接受当前所有者对客户端字段的任意值。凡涉及竞技规则、物理边界或反作弊的游戏，都必须设置 `OnOwnerUpdate` 校验或裁剪变化量（速度、瞬移距离、`NaN`/`Inf`、地图边界），并配合 `gameserver.Guard`（`OwnerUpdatesPerSecond` 与 `MaxMessageSize`）限制单个对等端的发包与 CPU 消耗。

### 每个对等端的带宽预算、优先级调度与休眠

默认情况下 `Step` 每个 tick 都给每个对等端发一份快照，还没有确认的对等端每次都会收到整个世界。`server.SetPeerBudget(bytesPerSecond, ticksPerSecond)` 限制每个对等端平均收到的字节数：每个对等端有一个桶，每次 `Step` 补充 `bytesPerSecond/ticksPerSecond`，最多存一秒的量。完整快照在桶够用时整份发出（大于一秒额度的完整快照在桶满时发出并使桶欠账），新对等端从满桶开始并立即收到第一份快照。

在 `SetPeerBudget` 下发送增量快照时，`ServerWorld` 使用**优先级累加器部分增量打包**，避免整帧饥饿：

- **按实体优先级与动态权重**：调用 `server.SetPriority(id, p)`（默认 `DefaultEntityPriority = 1.0`）以及可选的 `server.SetPriorityFunc(fn)`（例如直接传入 `grid3D.Priority` 或 `grid.Priority` 按距离与视锥加权）。每个 tick 中，发生变化的实体将其有效优先级累加到按对等端维护的累加器中，按降序打包进当前可用预算字节内，同时保留队头预留，避免高优先级大实体被小实体饿死。已打包实体的累加器清零，被延迟的实体继续累积优先级并保留精确的按对等端增量基线，因此低优先级实体同样不会永久饥饿。
- **按实体更新频率**：调用 `server.SetUpdateFrequency(id, hz)`（可配合 `server.SetTickRate(hz)`，默认 60 Hz 或 `SetPeerBudget` 的 tick 频率）限制远端或慢变实体的稳态更新频率，而新生成、所有者纠偏和休眠刷新仍会立即同步。
- **实体休眠**：对静止或空闲的世界对象调用 `server.SetDormant(id, true)` / `server.SetDormancy(id, DormancyDormant)`，`Step` 将完全跳过其每 tick 快照克隆与差分对比（零每 tick diff CPU），同时保持客户端存活并在迟到加入者的完整快照中包含其状态。调用 `server.FlushDormancy(id)`（`DormancyFlush`）可刷新同步一次改动并自动回到休眠，调用 `server.SetDormant(id, false)`（`DormancyActive`）则持续唤醒。
- **诊断统计**：`Stats()` 报告 `SnapshotsDeferred`（整帧无法发出次数）、`PartialSnapshotsSent`、`EntitiesDeferred` 与 `BytesDeferred`。`ticksPerSecond` 为 0 时按 60 计，`bytesPerSecond` 为 0 时取消限制。

### 兴趣管理

默认情况下，`ServerWorld.Step` 会把所有实体同步给每个对等端，并在需要完整快照的对等端之间共享同一份编码结果。对于开放世界、大型竞技场或战争迷雾类游戏，可以挂接兴趣过滤器，让每个对等端只接收它被允许看到的实体：

```go
avatarOf := map[netplay.PeerID]netplay.EntityID{}
grid := &netplay.GridInterest{
	CellSize: 200, // 世界单位下的均匀网格单元宽高
	Radius:   2,   // 对等端可见 Focus 周围 (2*Radius+1)x(2*Radius+1) 个网格单元
	Focus: func(peer netplay.PeerID) (float32, float32, bool) {
		id, ok := avatarOf[peer]
		if !ok {
			return 0, 0, false
		}
		e, ok := server.Entity(id)
		return e.X, e.Y, ok
	},
	Always: func(e netplay.EntityState) bool {
		return e.Kind == 999 // 全局实体，例如记分板或对局状态
	},
}
server.SetInterestProvider(grid)

// 或使用自定义谓词（传入 nil 恢复未过滤复制）：
server.SetInterest(func(peer netplay.PeerID, e netplay.EntityState) bool {
	return grid.Visible(peer, e)
})
```

- **无需改动协议的按对等端增量基线**：启用过滤后，`ServerWorld` 会在快照历史窗口内为每个对等端记录每个 tick 实际发送给它的有序实体 ID 集合（随世界历史同步裁剪，并在对等端断开或调用 `SetEpoch` 时立即释放）。对等端在已确认 tick 上的增量基线等于该 tick 的权威世界快照裁剪到其已发送 ID 集合：离开视野的实体仅对该对等端生成销毁（despawn），进入或重新进入视野的实体则携带完整状态（所有非零字段相对零值求差）到达。`ReplicationVersion` 与线路字节格式完全不变，`ClientWorld` 无需任何协议改动。
- **按对等端构建完整快照与基线裁剪回退**：启用过滤时，完整快照（包含受 `SetMaxSnapshotSize` 拆分的多分片快照）按对等端单独编码，不再跨对等端共享。当对等端已确认的基线滑出历史窗口或从未发送给该对等端时，`Step` 会自动为该对等端回退到过滤后的完整快照。
- **每步一次空间分桶（`GridInterest` 与 `GridInterest3D`）**：将 `*GridInterest`（2D）或 `*GridInterest3D`（3D）传给 `SetInterestProvider` 后，每次 `Step` 仅以 `O(entities)` 且稳态零分配将实体分桶进均匀网格一次，随后每个对等端只需查询邻近单元加上 `Always` 实体，避免 `O(peers * entities)` 全量扫描。`GridInterest3D` 还支持球形 `MaxDistance`、前向视锥过滤（弧度制 `ConeHalfAngle` 与 360 度近距感知 `CloseRadius`）、自定义 3D `Position` 提取（如 `WorldReplicator.Position3D`）以及可直接传给 `SetPriorityFunc` 的 `Priority` 距离/视锥加权。`Visible` 使用完全相同的规则，可直接独立调用或在 `SetInterest` 中组合自定义逻辑。负坐标采用向下取整（`int64` 单元键），非有限坐标、无效 `CellSize`（`<= 0`、`NaN`、`Inf`）或负 `Radius` 都会安全回退为仅可见 `Always` 实体，`Focus` 返回 `ok == false` 的对等端也只接收 `Always` 实体。
- **未过滤快速路径**：传入 `SetInterest(nil)` 或 `SetInterestProvider(nil)` 会恢复默认未过滤行为（共享完整快照缓存、与原实现逐字节一致，且无按对等端 ID 历史开销）。在对局中途从已过滤切回未过滤时，`ServerWorld` 会重置对等端基线，确保各对等端先收到一份完整快照再恢复未过滤增量同步。

### 复制 epoch

每份快照都携带服务端的复制 epoch，这是 `NewServerWorld` 随机选取的一个数，因此即使 tick 有重叠，重启后服务端的快照也能与上一次运行区分开。`ClientWorld` 收到新 epoch 的一份完整快照时，会丢弃旧 epoch 的所有快照、未拼完的分片与预测，通过 `OnDespawn` 报告每个已知实体，并从新 epoch 继续，游戏无需调用 `Reset`。这份快照会先完整解析，因此损坏的数据包无法清空世界。新 epoch 的增量快照无法应用到客户端已有的任何状态上，因此只会让客户端向服务端请求该 epoch 的完整快照。客户端会记住最近离开的 16 个 epoch 并忽略它们的快照，因此迟到的旧运行快照无法把客户端拉回去。`client.Epoch()` 返回客户端当前跟随的 epoch。

- 服务端不重启、但以从零开始的 tick 开始新一局时，调用 `server.SetEpoch(server.Epoch() + 1)`：下一次 `Step` 会向每个对端发送完整快照，客户端像遇到重启一样丢弃上一局。自行为运行编号的服务端，或需要固定 epoch 的测试，也用同样的方式设置。epoch 不应重复，因为客户端会忽略已离开的 epoch，直到连续收到它的 32 份快照。
- 随机 epoch 无法比较先后，因此如果客户端从未见过的某个 epoch 的迟到快照在当前 epoch 的第一份快照之后到达，客户端会转到那个已经结束的 epoch。所以，已离开的 epoch 若持续发送快照，连续 32 份且其间没有当前 epoch 的快照，就被视为仍在运行的 epoch，客户端重新跟随它；已结束运行的迟到快照远少于这个数。重启时恰好抽到已离开的 16 个 epoch 之一，也以同样方式恢复。
- 两次运行随机选到同一 epoch 的概率为 2^32 分之一；这种重启看起来就像 tick 回退的服务端，用 `Reset` 或 `SetEpoch` 处理。
- 确认消息同样携带 epoch，服务端会忽略其他 epoch 的确认，因此客户端对旧运行的确认永远不会成为新运行中的增量基线。

### 线路格式

复制使用其线路协议的第 4 版（`ReplicationVersion`）；第 2 版加入了 epoch，第 3 版把实体字段存在掩码扩展到 16 位、新增了 `EntityState.Owner` 字段与客户端到服务端的 `OwnerUpdate` 消息，第 4 版在完整、增量与分片快照头中加入了按对等端回传的 `lastInputSeq` 以支持服务端权威的客户端预测。每条消息以一个字节开头，高 4 位是协议版本，低 4 位是消息类型，随后是 4 字节小端序的 epoch。`uv` 指 `encoding/binary` 写出的无符号 varint。

| 消息 | 类型 | 方向 | 5 字节头之后的布局 |
| --- | --- | --- | --- |
| 完整快照 | 1 | 服务端到客户端 | `tick(uv) lastInputSeq(uv) count(uv) entity...` |
| 增量快照 | 2 | 服务端到客户端 | `tick(uv) baselineTick(uv) lastInputSeq(uv) despawnCount(uv) id(uv)... updateCount(uv) entity...` |
| 确认 | 3 | 客户端到服务端 | `tick(uv)` |
| 重新同步请求 | 4 | 客户端到服务端 | 无 |
| 完整快照分片 | 5 | 服务端到客户端 | `tick(uv) index(uv) total(uv) lastInputSeq(uv) count(uv) entity...` |
| 所有者更新 | 6 | 客户端到服务端 | `ackedTick(uv) seq(uv) entity` |

实体为 `id(uv) mask(2 LE)`，后面按位序跟随掩码中置位的字段：kind（uv），x、y、vx、vy 与 rotation（4 字节小端序浮点数），flags（uv），props（uv 长度加字节），以及 owner（uv，第 8 位）。完整快照为每个非零字段置位；增量快照为相对基线发生变化的字段置位，对基线中没有的实体则为其每个非零字段置位。

第 1 版来自加入 epoch 之前，直接以类型 1 到 5 开头且没有版本高半字节；第 2 版使用 1 字节掩码且不含所有者字段与类型 6；第 3 版快照头不含 `lastInputSeq`。不同版本的对端之间无法复制，且双方都不会误读对方的消息。客户端拒绝其他版本的快照并通过 `client.Err()` 报告，服务端拒绝其他版本的确认、重新同步请求与所有者更新并通过 `server.PeerErr(peer)` 报告；两种错误都包装了 `ErrReplicationVersion` 并写明双方版本，游戏可以据此提示玩家更新，而不是一直等待永远不会到来的世界。

`pkg/online/netplay` 的每一种线路格式——传输帧、UDP 认证封包、连接握手、中继帧与控制体、复制协议 v4、锁步/回滚输入以及对局中途成员变更——都在 `pkg/online/netplay/wire/` 下以带版本的 YAML Schema（`*.wire.yaml`）描述，并由 `game wire` 生成零分配 Go 编解码器（`AppendX` / `DecodeX`，以及增量掩码的 `DiffX` / `ApplyX`）和零依赖 TypeScript 编解码器（`encodeX` / `decodeX`，以及 `diffX` / `applyX`）。游戏也可以用同一套 Schema 工具配合位打包和纯整数 `qfloat`/`fixed` 量化为 `EntityState.Props` 或自定义消息生成编解码器，详见 [netplay/wire](netplay-wire.md)。

## 跨语言客户端

Web 仪表盘、观战端、机器人脚本或不是用 Go 编写的客户端无需手写二进制解析器，即可在 TypeScript 中直接收发全部 `pkg/online/netplay` 协议。`game wire -lang ts` 生成确定性、零运行时依赖的 TypeScript 模块，底层基于调用方持有的 `Uint8Array` 与 `DataView`，可在浏览器、Node 与 Bun 中一致运行：

```sh
go run ./cmd/game wire -lang ts -in pkg/online/netplay/wire -out pkg/online/netplay/wire/ts
```

七种内置协议生成的 TypeScript 编解码器提交在 `pkg/online/netplay/wire/ts/`，并在 CI 中由 `-check` 校验。每条消息 `X` 都会生成 `createX()`、`encodeX(m: X, w: Writer): void` 与 `decodeX(r: Reader, m: X): void`（直接填充可复用对象，避免 60 Hz 客户端逐包分配），开启 `delta: true` 的 `mask` 组会生成 `diffX(base, cur)` 与 `applyX(base, delta)`：

```ts
import {
  Reader,
  ReplicationMessageTagFull,
  Writer,
  createReplicationMessage,
  decodeReplicationMessage,
  encodeReplicationMessage,
} from "./pkg/online/netplay/wire/ts/index.ts";

const msg = createReplicationMessage();
const reader = new Reader(packetBytes);
decodeReplicationMessage(reader, msg);
if (msg.tag === ReplicationMessageTagFull) {
  console.log(msg.full.epoch, msg.full.tick, msg.full.entities.length);
}
```

- 64 位无符号与有符号字段（`u64`、`i64`、64 位 `uvarint`/`svarint` 及超过 32 位的 `bits`）映射为 `bigint`，因此 `InputFrame.bits`、`ChecksumMsg.checksum`、`RelayAck.mask` 等超过 `Number.MAX_SAFE_INTEGER` 的值不会丢失精度。
- `qfloat` 与 `fixed` 完全使用纯 `BigInt` 整数运算编解码，与 Go 端 `wire.QuantizeFloat` / `wire.DequantizeFloat` / `wire.QuantizeFixed` 逐位一致；`diffX` 按 IEEE-754 位模式比较浮点数（`-0.0` 与 `+0.0` 视为不同，`NaN` 与 `NaN` 视为相等）。
- 位于 `pkg/online/netplay/wire/testdata/vectors/` 的共享 YAML 黄金测试向量会在每次 PR 中由 Go 与 TypeScript（`bun test pkg/online/netplay/wire/testdata/ts`）双向校验，并附带端到端测试验证 Go `ServerWorld` 发送的全量、增量与分片快照能被 TypeScript 解码器逐位还原。
- 完整示例见 `examples/ts-replication-client/`，演示了如何用生成的 TypeScript 编解码器消费复制 v2 数据流（`SnapshotFull`、`SnapshotDelta`、`SnapshotFullPart`）并回传 `SnapshotAck` / `ResyncRequest`。

## 确定性锁步与回滚同步

面向格斗、RTS 或高响应街机合作游戏，实现 `SimState`（`Step`、`Save`、`Load`、`Checksum`）并交由 `LockstepSession` 或 `RollbackSession` 驱动：

```go
session := netplay.NewRollbackSession(netplay.RollbackConfig{
	Transport:        peerTx,
	Sim:              sim,
	Peers:            []netplay.PeerID{1, 2},
	MaxRollback:      8,
	InputDelay:       1,
	ChecksumInterval: 30,
	OnDesync: func(ev netplay.DesyncEvent) {
		log.Printf("desync at tick %d: local=%x remote=%x", ev.Tick, ev.LocalChecksum, ev.RemoteChecksum)
	},
})

// 在 gameloop.Loop.Update 的每个固定步长中：
if err := session.Poll(); err != nil {
	return err
}
err := session.Step(netplay.InputFrame{Tick: session.Tick(), Peer: peerTx.LocalID(), Bits: buttons})
if err != nil && !errors.Is(err, netplay.ErrRollbackStalled) {
	return err
}
```

- `RollbackSession` 会预测尚未到达的远端输入、按帧保存快照，并在延迟到达的远端输入与预测不一致时自动回滚重算。它最多只比仍在等待远端输入的最早 tick 超前 `MaxRollback` 个 tick：到达该处时 `Step` 不再模拟，并返回 `ErrRollbackStalled`（用 `errors.Is` 判断时也匹配 `ErrRollbackWindowExceeded`），直到输入到达或主机移除该对等端为止，因此停止发送的对等端会让对局暂停，而不会让历史记录每个 tick 持续增长。该错误会写明会话正在等待的每个对等端，`Waiting()` 返回它们的 ID。暂停中的会话不再向对等端发送任何消息，所以它等待的不可达对等端永远不会以 `ErrSessionBacklog` 报告：对局因某个对等端暂停超过游戏能接受的时长时，由主机将其移除。如上例所示，把 `ErrRollbackStalled` 当作本帧等待；其他 `ErrRollbackWindowExceeded`（延迟输入与超出窗口的 tick 不一致）则意味着对局无法继续。
- `LockstepSession`（`SubmitInput`、`Poll`、`Step`）仅在所有对等端当前帧输入齐全时推进模拟，适合 RTS 或严格同步玩法。`SubmitInput` 会忽略已执行过的 tick 或超前 256 个 tick 以上的输入。
- 两种会话只在有限窗口内保留校验和：锁步会话忽略对等端发来的、比自身当前 tick 落后或超前 256 个 tick 以上的校验和；回滚会话忽略早于其校验和历史（256 个 tick，若更早的 tick 仍在等待确认则继续向前保留）或超前 512 个 tick 以上的校验和。
- 两种会话均支持周期性校验和比对（可配合 `ChecksumBytes`），通过 `OnDesync` 与 `Desyncs()` 第一时间捕获不同步缺陷。会话只比对校验 tick（即按 `ChecksumInterval` 发送校验和的 tick），忽略对等端发来的其他 tick 的校验和。`OnDesync` 与 `RollbackSession` 的 `Stats().Desyncs` 会看到每一次不同步，而 `Desyncs()` 只返回最近的 256 条。
- 两种会话均按序列号算术（RFC 1982）比较 `uint32` tick（包括成员参与窗口与待处理加入/离开），因此长时间运行的对局在 2^32 tick 回绕时仍可无缝继续。`RollbackSession` 在首个 tick 确认之前不裁剪历史记录，因此即使某个对等端的首条输入在会话暂停之后才到达，仍可正常确认并推进。

### 时间同步

即便不同机器之间的时钟偏差很小，也会让某个回滚对等端逐渐超前，最终在 `MaxRollback` 处触发 `Step` 暂停。`RollbackSession` 会在发送输入包（`InputSync`）时附带本端相对每个对等端的帧领先量（`localTick - latestRemoteTick`），并通过 `session.SuggestedWait() int` 暴露调节建议：

- 当所有活跃对等端时钟基本对齐时，`SuggestedWait()` 返回 `0`。
- 当本端领先于最慢的活跃远端对等端时，`SuggestedWait()` 返回建议放慢或跳过的固定 tick 数（`1..MaxRollback`），使双方时钟收敛且不产生过冲振荡。
- 当 `SuggestedWait() > 0` 时，可以直接跳过一次 `Step`（仍照常调用 `Poll()` 消费收到的输入），或配合 `loop.SetTimeScale` 轻微放慢定步循环：

```go
if err := session.Poll(); err != nil {
	return err
}
if wait := session.SuggestedWait(); wait > 0 {
	// 轻微放慢定步循环，或直接提前返回跳过本次 Step。
	loop.SetTimeScale(max(0.5, 1.0-0.15*float64(wait)))
} else {
	loop.SetTimeScale(1.0)
}
```

### 对局中途加入与离开的玩家

对局的对等端并不在创建会话时固定。由其中一个对等端，即主机（配置中的 `Host`，默认为最小的对等端 ID），在对局进行中接纳和移除对等端，每个对等端都在同一个 tick 应用每一次变更：

```go
// 在主机上，当它的传输报告新玩家时（PeerJoined，或 RelayTransport.Peers 中出现新 ID）：
joinTick, err := session.AddPeer(newPeer)

// 在新玩家的机器上；照常每帧调用 Step，在 Active 报告 true 之前它只做轮询：
session := netplay.NewRollbackSession(netplay.RollbackConfig{Transport: peerTx, Sim: sim, Host: hostID, Join: true})

// 在主机上，当它的传输报告该玩家已离开时（PeerLeft，或 Peers 中不再有该 ID）：
leaveTick, err := session.RemovePeer(oldPeer)
```

- 加入 tick 是主机下一条自身输入所对应的 tick：锁步取 `Tick` 与其最新已提交输入的下一个 tick 中较晚者，回滚取 `Tick + InputDelay`。任何对等端都不可能已经执行（锁步）或确认（回滚）该 tick，因为这需要主机在该 tick 的输入，而变更消息走可靠通道、先于那条输入送达。已经预测越过该 tick 的回滚对等端会回滚到该 tick。
- 当主机的模拟处在加入 tick 的开头（锁步），或加入 tick 之前的每个 tick 都已确认（回滚）时，主机把该 tick 的 `Sim.Save()` 连同 tick、对等端列表，以及每个已在离开中的对等端从加入 tick 到其离开 tick 由主机声明的输入发给新玩家，按 48000 字节分片。新玩家把状态载入自己的 `Sim`，其 `Tick` 从加入 tick 开始，此后与其他人一样参与对局，主机在新玩家拿到状态之前移除的对等端所参与的 tick 也不例外。状态大于 `MaxJoinStateSize`（16 MiB）时 `AddPeer` 返回 `ErrPayloadTooLarge`；到加入 tick 时状态才增长到超过上限的，这次加入会变为一次离开，因此没有人会一直等待新玩家。
- 加入 tick 之前不需要新玩家的输入。回滚中，新玩家最初 `InputDelay` 个 tick 的输入在每个对等端上都是零输入，与对局开始时每个对等端的情况相同。每个对等端会把自己已经发出的、加入 tick 及以后的输入补发给新玩家；新玩家的输入如果先于主机的通知到达某个对等端，会被保留到通知到达为止。
- 离开 tick 是主机下一条自身输入的 tick，若该对等端的加入 tick 更晚则取加入 tick。变更消息携带主机持有的、该对等端在离开 tick 之前的输入，主机从未收到的 tick 则以零输入代替，因此每个对等端以相同的方式执行这些 tick；此后直接来自离开者的输入一律忽略。请在对等端停止发送之后再移除它：仍在发送时被移除的对等端，可能已有某条主机从未见过的输入送达其他对等端，这会表现为不同步。被移除者自己的会话在离开 tick 停止，其 `Active` 报告 false。
- `Members` 列出参与当前 tick 的对等端。只有主机可以调用 `AddPeer` 与 `RemovePeer`（其他对等端调用返回 `ErrNotHost`），主机不能离开（`ErrHostLeave`），离开过的对等端要以新的 ID 回来（`ErrPeerRejoin`，无论离开了多久），中继和服务端本来也会分配新 ID。对已经离开的对等端调用 `RemovePeer` 会返回其离开 tick。
- 传输暂时无法投递的消息（中继尚未把新玩家告知发送方，或某个对等端正在重连）会留在会话中，由下一次 `Poll` 重新发送，并与其后的消息保持顺序。会话为每个对等端最多保留 4096 条这样的消息；超过之后该对等端已错过对局的一部分，此后发给它的消息一律丢弃，下一次 `SubmitInput`（锁步）或 `Step`、`Poll`（回滚）会为它返回一次 `ErrSessionBacklog`，由主机移除它或结束对局。
- 加入中的会话从 `Host` 得知主机，否则取 `Peers` 中最小的其他 ID；两者都没有指明其他对等端时，它在收到加入状态之前的每次 `Poll` 中取传输报告的最小的其他 ID。通过中继加入时，中继的对等端列表可能仍为空或包含其他新玩家，请显式设置 `Host`。

## 房间状态（`roomstate`）

实体复制负责空间实体，加入状态传输则把完整模拟交给迟到的对等端。计分板、回合计时、玩家姓名、分队、准备状态、手牌、行动顺序或商店库存这类非移动实体状态，放在 `github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate`。

### 基于 Schema 的房间状态与自动二进制增量

在带版本的 `*.roomstate.yaml` 文件中声明房间状态树（`version: 1`，JSON Schema 为 `https://nsgo.games/schemas/roomstate.v1.json`，拒绝未知字段），支持枚举、嵌套结构体、有序 `list`、字符串键 `map` 以及按字段配置的 `view`（`all`、`owner`、`team` 或 `server`）：

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/roomstate.v1.json
version: 1
package: cardtable
root: CardTable
order: le
structs:
  - name: Seat
    teamField: team
    fields:
      - name: name
        type: string
        view: all
      - name: team
        type: string
        view: all
      - name: hand
        type: list
        of: string
        view: owner
      - name: signal
        type: string
        view: team
  - name: CardTable
    fields:
      - name: round
        type: u32
        view: all
      - name: table_cards
        type: list
        of: string
        view: all
      - name: seats
        type: map
        of: Seat
        view: all
        ownerFromKey: true
      - name: draw_pile
        type: list
        of: string
        view: server
```

使用 `go tool game roomstate`（或 `roomstate.GenerateGo`）生成 Go 类型：

```sh
go tool game roomstate -in table.roomstate.yaml -out table_roomstate.go
go tool game roomstate -in . -out . -check
```

- **服务端同步（`roomstate.Server`）**：`NewServer(transport, state)` 包装生成的根状态（共享连接时可通过 `router.Sub(netplay.KindRoomState)` 在 `netplay.Router` 上复用）。通过生成的 setter 和集合方法（`SetRound`、`TableCards().Append`、`Seats().Ensure`）修改状态，用 `SetViewer(peer, roomstate.Viewer{Owner: id, Team: team})` 为每个对等端设置观察者身份，并按 tick 调用 `Sync(tick)`。`Sync` 沿用 `ServerWorld` 的 epoch、确认与重同步机制，只向已确认的对等端发送其可见脏字段的二进制增量（无可见变化时不发包），向新加入或需要重同步的对等端发送完整快照（超过 `DefaultMaxSnapshotSize` 时自动分片传输）。
- **按玩家视图过滤与撤回**：视图过滤发生在编码阶段，因此 `view: server` 字段以及其他玩家的 `view: owner`/`view: team` 字段绝不会出现在网络字节中。当某个字段因归属、分队或 `SetViewer` 变更而移出观察者视图时，下一次增量会向该观察者显式发送撤回/移除标记，而从未见过该字段的观察者不会收到任何信息。
- **客户端回调（`roomstate.Client`）**：`NewClient(transport, serverID, state)` 在游戏主循环调用 `Poll` 接收快照与增量，修改状态前先完成原子校验（截断、超长、Schema 哈希不匹配或伪造数据包均会被拒绝，不会留下半破坏状态），并在确认延迟时基于本地历史自动变基，按确定顺序（先 Schema 声明顺序，再按字典序键名或递增下标）触发 `OnChange(field)`、带类型的 `On<Field>Change`、集合的 `OnAdd`/`OnRemove`/`OnChange` 以及 `OnAnyChange`。
- **迟到加入（`gameserver.Rooms.Snapshot`）**：将 `rooms.Snapshot = func(r *gameserver.Room) []byte { return srv.Snapshot(uint32(r.Tick()), roomstate.Viewer{}) }` 接入房间管理器，即可在首次 `Sync` 前把公开状态交给迟到加入者；客户端通过 `Client.ApplySnapshot(join.Snapshot)` 立即应用，再配合 `Server.RecordSnapshot(peer, tick, viewer)` 直接平滑过渡到个性化增量，不会为未变化的公开字段重复触发回调。某个 tick 的状态在 `Snapshot` 或 `Sync` 第一次记录它时就固定下来：对 `Sync` 已经发送过的 tick 取快照，得到的是当时发送的状态，之后的修改随下一个 tick 发出。完整暗牌桌示例见 `examples/cardtable`。

### 传输无关的 JSON 增量（`roomstate.State`）

对于自行管理传输与解码、无需 YAML Schema 的轻量房间，`roomstate.New()` 保留了扁平键值增量核心：

```go
state := roomstate.New()
state.Set("round", 2, roomstate.ViewAll, "", "")
state.Set("alice.hand", []string{"A♠", "K♥"}, roomstate.ViewOwner, "alice", "")
state.Set("red.plan", "rush", roomstate.ViewTeam, "", "red")

// 每个对等端：在你自己的通道上发送这些字节，并记下它确认过的版本。
payload, version, err := state.Delta(peer.acked, peer.id, peer.team)
```

- `ViewAll` 字段发给所有观察者，`ViewOwner` 字段只发给所有者 ID 等于字段 `Owner` 的观察者，`ViewTeam` 字段只发给属于字段 `Team` 的观察者，`ViewServer` 字段不发给任何人。空的 `Owner` 或 `Team` 不匹配任何观察者，因此没有 ID 或队伍的旁观者两者都看不到。
- 每次 `Set` 和 `Delete` 都会让状态的版本加一。`Delta(after, owner, team)` 返回 `{"version":V,"fields":{...}}`，其中是 `after` 之后变化、且该观察者可以看到的字段，键按排序输出，因此每次运行的字节都相同；`V` 留作下一次的 `after`。`after` 为 0 即完整状态，用于新的对等端、迟到加入者或丢失了增量的对等端。
- 观察者原本能看到、现在不能再看到的字段（被删除，或其可见范围、所有者、队伍发生了变化）以 `null` 出现。观察者从未能看到的字段会被省略，因此它的值和名字都不会到达该观察者。
- 传给 `State.Set` 的值必须能被 JSON 编码；`Set` 之后再修改的切片或映射，在再次 `Set` 之前不会被标记为已变化。

## 抓包与协议检查

`netplay.NewCaptureTransport(inner, w, opts)` 可以包装任意 `Transport`，对每次成功的 `Send` 以及 `Recv` 返回的每个数据包写入一行带版本号的 JSON Lines 记录（`version: 1`）：

```json
{"version":1,"t":16000000,"dir":"send","peer":2,"ch":1,"seq":1,"payload":"IwEAAAAB"}
```

```go
f, _ := os.Create("session.capture.jsonl")
defer f.Close()

tr := netplay.NewCaptureTransport(inner, f, netplay.CaptureOptions{
	Channels:    []netplay.Channel{netplay.ChannelUnreliable},
	Peers:       []netplay.PeerID{2},
	SampleEvery: 1,
})
```

- **解密后的明文捕获。** 因为 `NewCaptureTransport` 位于 `Transport` 接口层，包装 `UDPClient` 或 `UDPServer` 时捕获的是认证与解密后的明文载荷，离线解析无需会话密钥。
- **过滤与采样。** `CaptureOptions` 支持按 `Channels` 和 `Peers` 过滤，并支持按固定间隔 `SampleEvery` 或基于 `SampleRate` 与 `SampleSeed` 的确定性采样。写入抓包流出错时会通过 `OnError` 回调通知，不会让 `Send` 或 `Recv` 失败。
- **透传 `InboxReporter`。** 包装器会将 `SetInboxLimits` 与 `InboxStats` 转发到底层传输。
- **隐私与安全警示。** 抓包文件包含原始玩家输入、实体位置与游戏状态。切勿随游戏分发抓包文件、提交真实玩家对局数据，或在未征得明确同意的情况下收集玩家抓包。

### 用 `game net` 解析抓包

`game net` 子命令由 [线协议 Schema](netplay-wire.md) 驱动，可逐层解析抓包文件（传输层帧头、中继帧与控制体，以及复制、锁步/回滚、成员变更、握手或自定义游戏消息），并输出流量统计：

```sh
# 按 YAML 或 JSON 逐层解析抓包文件
go tool game net decode session.capture.jsonl
go tool game net decode --format json session.capture.jsonl

# 使用游戏自定义的 *.wire.yaml Schema 解析 EntityState.Props 等消息
go tool game net decode --schema ./proto session.capture.jsonl

# 跟踪每个对等端的复制基线，在 SnapshotDelta 中同时输出完整实体状态
go tool game net decode --resolve-deltas session.capture.jsonl

# 从标准输入解析单帧十六进制或 Base64 数据
echo "230100000001" | go tool game net decode -

# 按消息类型与对等端统计包数、字节数以及平均增量大小
go tool game net stats session.capture.jsonl
```

### 实时网络调试浮层

如需在游戏运行时以零每帧分配的方式查看实时流量，可用 `netdebug.NewNetMonitor`（`pkg/tooling/gamedebug/netdebug`）包装传输并将 `mon.Snapshot` 传入 `gamedebug.Options.Net`。浮层面板会借助复用的 `wire` 编解码缓冲区展示各通道与各对等端的字节率与包率、来自 `LinkReporter` 的对等端 RTT 与丢包率、`InboxStats` 计数器以及最近解码的若干消息类型。详见 [gamedebug](gamedebug.md#网络检查面板)。

## 监听主机（边开服边游玩）

`netplay.NewListenHost(srv)` 包装任意服务端 `Transport`（`UDPServer`、`WebSocketServer`、`WebTransportServer` 或 `LoopbackTransport`），在进程内为房主玩家添加一个对等端，沿用服务端的通道配置、收件队列上限以及 `PeerJoined`/`PeerLeft` 事件。对于 `UDPServer`、`WebSocketServer` 和 `WebTransportServer`，本地玩家的 `PeerID` 会在服务端的会话表中预留，远端握手永远不会与之冲突。

- 将 `host.Server()` 传入 `NewServerWorld`、`NewRouter`、`NewLockstepSession` 或 `NewRollbackSession`。其 `Peers()` 同时包含本地玩家和所有已连接的远端客户端，`Recv()` 在本地与远端队列之间交替取包，避免任一侧饿死。
- 将 `host.Local()` 与 `host.ServerID()` 传入 `NewClientWorld` 或 `NewRouter`，房主即可走与远端客户端完全一致的客户端代码路径，且无需本地套接字和握手开销。
- 关闭 `host`、`host.Local()` 或 `host.Server()` 会干净地结束对局：本地玩家触发 `PeerLeft`，若底层服务端支持 `Kick`，会先以 `"host left"` 断开所有已连接的远端客户端（使远端 UDP 与 WebSocket 客户端立即感知对局结束，无需等待空闲超时），随后关闭底层服务端。

```go
srv, err := netplay.ListenUDPServer(":0", 1, netplay.Auth{})
if err != nil {
	return
}
host := netplay.NewListenHost(srv)
defer func() { _ = host.Close() }()

world := netplay.NewServerWorld(host.Server())
local := netplay.NewClientWorld(host.Local(), host.ServerID())
_ = world.Step(1)
local.Poll()
```

将 `NewListenHost` 与 [`pkg/online/lan`](lan.md) 配合使用，即可通过 DNS-SD 广播监听主机，让同一局域网下的玩家无需输入地址直接发现并加入对局。在点对点或 `RelayTransport` 会话中，如需让房主在主机迁移过程中保留自身传输 `PeerID`，可用 `NewListenHostWithLocalID(srv, srv.LocalID())` 包装传输；优雅交接关闭时可调用 `CloseWithReason(ReasonHostMigrating)`，交接主机权但继续以客户端留在对局中时可调用 `Detach()`。

### 主机迁移（`HostMigrator`）

`HostMigrator` 支持玩家自建的 `ListenHost` 与 `RelayTransport` 会话在房主优雅退出（`LeaveGracefully` / `TransferHost`）以及意外掉线时无缝迁移并继续对局：

- **权威状态检查点**：活跃房主按周期（以及在 `CheckpointNow`、`LeaveGracefully`、`TransferHost` 时立即）通过 `ChannelReliableOrdered`（经 `router.Sub(netplay.KindHostMigration)` 复用）向对等端同步受大小上限约束的二进制 `MigrationCheckpoint`，包含 `ServerWorld` 实体与 `NextEntityID`、可选的 `RoomState` 与 `SimState` 字节、复制纪元、tick 以及附带房主观测 RTT 的有序 `RosterEntry` 名单。超过 `MaxPartSize`（默认 `48000` 字节）的检查点会自动分片并严格执行 `MaxCheckpointSize`（默认 `4 MiB`）与线格式校验（`EncodeCheckpoint` / `DecodeCheckpoint`）。
- **确定性无脑裂选举**：`ElectNextHost` 根据 `ElectJoinOrder`（默认）、`ElectLowestPeerID` 或 `ElectLowestRTT`（基于共享检查点中房主记录的 RTT 并按最低 `PeerID` 打破平局）在所有存活对等端上确定性地选出同一继任者；支持连续多跳掉线、选举中途继任者掉线重选（`ElectionTimeout`）、单人存活晋升以及零存活终止（`MigrationEnded`），并严格拒绝旧纪元与非房主伪造报文。
- **晋升与客户端无缝重绑**：在 `OnPromote` 回调中，当选者通过 `migrator.RestoreServerWorld(world, promo.Checkpoint)` 恢复 `ServerWorld`（按 `OwnershipReleaseToServer`、`OwnershipTransferToNewHost` 或 `OwnershipDespawn` 处理已离场房主的实体，当 `!promo.PrevHostLeft` 时保留继续留场的原房主实体，并递增 `SetEpoch(promo.NewEpoch)`），按需通过 `roomstate.Server.AuthoritativeSnapshot` 与 `RestoreSnapshot` 无损捕获并恢复包含 `ViewOwner`、`ViewTeam` 与 `ViewServer` 字段在内的完整房间状态，再通过 `migrator.RebindClientWorld` 重绑本地 `ClientWorld`。其余存活客户端在 `OnHostChanged` 中调用 `migrator.RebindClientWorld`（以及在 `OldEpoch != NewEpoch` 时调用 `roomstate.Client.RetireEpoch` 后再 `Rebind`，或锁步/回滚会话的 `SetHost`），在新纪元下无缝恢复同步并拒绝旧纪元延迟快照。

```go
r := netplay.NewRouter(relayTx)
replSub := r.Sub(netplay.KindReplication)
migSub := r.Sub(netplay.KindHostMigration)

client := netplay.NewClientWorld(replSub, initialHost)
var migrator *netplay.HostMigrator
migrator = netplay.NewHostMigrator(netplay.HostMigrationConfig{
	Transport:       migSub,
	InitialHost:     initialHost,
	InitialEpoch:    1,
	ElectionPolicy:  netplay.ElectJoinOrder,
	OwnershipPolicy: netplay.OwnershipReleaseToServer,
	OnPromote: func(p netplay.MigrationPromotion) {
		lh := netplay.NewListenHostWithLocalID(replSub, migrator.LocalID())
		sw := netplay.NewServerWorld(lh.Server())
		_ = migrator.RestoreServerWorld(sw, p.Checkpoint)
		migrator.AttachServerWorld(sw)
		_ = migrator.RebindClientWorld(client, lh.Local())
	},
	OnHostChanged: func(h netplay.MigrationHandover) {
		_ = migrator.RebindClientWorld(client, nil)
	},
})
```

## 复制实体布局文件

`pkg/online/netplay` 会校验版本 1 的 `LayoutDocument` YAML 文件，其中包含命名实体布局以及每个字段的 `sync`、`every`、`interpolate`、`owner`（默认为 `server`，或设为 `client`）和可选量化设置。`ParseLayoutYAML` 会拒绝未知字段、重复名称或类型编号、非法 `owner` 值以及无效量化范围，并指出出错的字段和行；可通过 `ServerWorld.SetLayouts` 与 `ClientWorld.SetLayouts` 绑定文档以限制客户端所有者可修改的字段。示例见[文件格式](formats.md)。

### 拥塞节流与捎带确认

`UDPServer` 与 `UDPClient` 默认通过 `Auth.Congestion` / `DialOptions.Congestion`（以及运行时的 `SetCongestionConfig` / `CongestionConfig`）按对等端启用拥塞节流、合并与捎带确认；`RelayTransport` 在配置非零 `RelayTransportConfig.Congestion` 或调用 `RelayTransport.SetCongestionConfig` 时启用同等的传输层节流。

- **可靠与不可靠通道共享速率预算**：可靠与不可靠流量共享对等端的字节速率控制器（范围为 `RateMin`..`RateMax`，初始值 `InitialRate`；`DefaultCongestionConfig` 从 `256 KiB/s` 起步，范围为 `32 KiB/s`..`8 MiB/s`，MTU 为 `1200` 字节）。超出预算时，可靠分段排队等待并在 1024 分段窗口写满时返回 `ErrReliableBacklog`；不可靠发送（`ChannelUnreliable` / `ChannelUnreliableSequenced`）超过 `MaxUnreliableQueueBytes`（为零时取 `max(8*MTU, rate/10)`）则按 `CongestionConfig.UnreliablePolicy` 处理：`UnreliableDrop`（默认，静默丢弃以免陈旧快照堆积队列）或 `UnreliableRefuse`（返回 `ErrCongestionBudget`）。
- **小包合并、捎带确认与 3-SACK 快速重传**：出站数据包会把排队的可靠小消息（及至多一条不可靠消息）合并成打包数据报（UDP 会话为 `udpPacked` `0xC0` / `udpServerPacked` `0xC1`，中继为 `RelayPacked` `0x04`），上限为 `MTU`，并在出站数据报上捎带各车道的累计确认 + 64 位 SACK 位图（`AckHeader`）。独立确认包仅在乱序空洞出现、每累积 8 个未确认分段，或空闲 25 ms 仍无出站流量可捎带时才发送。收到连续 3 个后续序号的 SACK 会立即触发快速重传，无需等待 RFC 6298 RTO 超时。
- **基于排队延迟与交付速率的控制**：内部速率控制器同时追踪基准 `minRTT`、平滑排队延迟与滑动窗口交付速率估算，在不挤满瓶颈队列的前提下快速排空积压，并在 `LinkStats` 中暴露 `SendRate`、`QueuedBytes` 与 `DrainTime`。

`netplay.Pacer`、`SplitDatagram`、`AckTracker` 与 `AckHeader` 仍作为确定性、低分配基础组件导出，供由固定步长 `time.Time` 驱动的调用方使用：`Pacer.Acked(bytes)` 将速率提高确认字节数的八分之一，`Pacer.Lost()` 降到 70%，队列清空后的空闲时间不会被攒成突发。

### 持久化恢复令牌

收到首个 welcome 后，`WebSocketTransport.ResumeToken` 与 `UDPClient.ResumeToken` 返回一个不透明的 base64url 凭据，新加入的客户端在此之前返回空字符串；用 `DialWebSocketResume` 或 `DialUDPResume` 创建的客户端在首个 welcome 替换它之前会返回保存的令牌。每次握手都会替换其中的密钥，所以每次 welcome 后都要把它保存到 `core.Storage`，而不是只存第一次。浏览器刷新或应用重启后，用 `DialWebSocketResume(url, token, stored)` 或 `DialUDPResume(addr, serverKey, token, stored)` 代替 `DialWebSocket` 或 `DialUDP` 创建客户端：在服务器的 `Auth.GracePeriod` 内会沿用原来的 peer ID，`Resumed` 返回 true。超过宽限期，或令牌已被服务器替换时，握手是一次新加入，照常由 `Auth.Verify` 校验，`LocalID` 会变化。格式错误的令牌不会发起连接，直接返回 `ErrInvalidResumeToken`。请像对待密码一样对待令牌，主动 `Close` 后删除它，因为 `Close` 会立即结束会话。

服务端可以让单个 peer 的座位保留得比默认值更久：`WebSocketServer.ExtendGrace(peer, d)` 与 `UDPServer.ExtendGrace(peer, d)` 把该 peer 的宽限期提高到自掉线起至少 `d`，设置了 `Auth.MaxGracePeriod` 时以其为上限。在对端仍连接时调用，会为它下一次掉线设定窗口，房间因此可以在加入时就决定排位玩家拥有更长的重连时间；在 `PeerDropped` 之后调用则延长当前窗口。该调用永远不会缩短窗口；对没有会话的 ID 返回 `ErrUnknownPeer`。

## 每个对等端的复制带宽预算

`ServerWorld.SetPeerBudget` 使用每个对等端的令牌桶限制平均每秒字节数，结合优先级累加器部分增量打包（`SetPriority`、`SetPriorityFunc`、`SetUpdateFrequency`）与实体休眠（`SetDormancy`、`SetDormant`、`FlushDormancy`），并通过 `ReplicationStats` 报告 `PartialSnapshotsSent`、`EntitiesDeferred`、`SnapshotsDeferred` 与 `BytesDeferred`。`PeerBudget` 可返回配置的速率供诊断使用。

## 实体世界复制（worldsync）

`pkg/online/netplay/worldsync` 将 `entities.World` 桥接到 `netplay` 的 `ServerWorld` / `ClientWorld`，同时保持无头包 `pkg/online/netplay` 和 `pkg/online/gameserver` 不引入任何 NSGo 平台依赖：

```go
import (
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/worldsync"
)
```

- **预制体表一致性校验**：服务端（`NewWorldReplicator`）与客户端（`NewWorldMirror`）均通过 `worldsync.ReplicatorConfig` 注册非零 `uint16` 种类到 `*entities.Prefab` 的映射（或用 `netplay.ParseReplicationYAML` 与 `worldsync.PrefabsFromDocument` 加载 `net/replication.yaml`）。每个复制实体都携带 64 位 SHA-256 预制体表指纹（`netplay.PrefabTableHash`），客户端表不一致时会返回 `ErrPrefabTableMismatch` 而不是静默生成错误预制体，未注册种类则返回 `ErrUnknownKind`。
- **生成上限与自定义生成数据**：`WorldReplicator.Spawn(kind, spawnData, opts...)` 在服务端本地生成预制体并复制给对等端，严格执行 `ReplicatorConfig.SpawnLimit`（超出时返回 `ErrSpawnLimitReached`），支持 `WithOwnerPeer(peer)` 与 `WithSetup(...)`，并通过 `ReplicatorConfig.OnSpawnData` 将 `spawnData` 传递给每个客户端（含迟到加入者）。若 `OnSpawnData` 返回错误，`WorldMirror.Poll` 会回滚销毁该实体并返回错误。
- **按组件选择性同步与紧凑二进制编解码**：`worldsync.Sync[T](target, mode, opts...)` 可在 `*WorldReplicator` 和 `*WorldMirror` 上注册同步组件，支持 `Always`、`OnChange`、`OnSpawn`、`Never`、发送间隔 `WithEvery[T](n)` 及插值 `Interpolate[T]()` / `WithInterpolation[T](InterpolateHermite)` / `WithLerp[T](fn)` / `WithHermite[T](fn)` / `WithExtrapolate[T](fn)`。优先使用显式 `WithCodec[T]` 或匹配 `LayoutDocument` 的量化二进制布局编解码器（通过 `wire.BitWriter` 紧密位打包，其中 `"quat"` 使用 `wire.QuantizeQuat`/`DequantizeQuat` 最小三元四元数压缩，10 位/分量仅占 4 字节、12 位/分量仅占 5 字节），否则回退到 `entities.RegisterCodec[T]`。将 `ReplicatorConfig.WireVersion` 设为 `worldsync.WireFormatV2` 后，每个实体不再重复发送 UTF-8 组件名，而是发送紧凑的 `uvarint` 组件序号并用 64 位组合表指纹（`SchemaHash`）校验；`WorldReplicator` 与 `WorldMirror` 同时无缝兼容解码 v1 和 v2 帧。未注册同步的组件在两端保持纯本地状态。
- **2D/3D 空间兴趣与休眠集成**：配置 `ReplicatorConfig.TransformExtractor`（或 `WorldReplicator.SetTransformExtractor`）后，`Spawn`、`Sync` 与通过校验的所有者更新会自动同步 `netplay.EntityState.X/Y`（直接适配 2D `netplay.GridInterest`），并缓存 3D 坐标供 `netplay.GridInterest3D` 通过 `WorldReplicator.Position3D` / `EntityPosition` 零分配 O(1) 查询。可直接通过 `rep.SetPriority`、`rep.SetUpdateFrequency`、`rep.SetDormant` 与 `rep.FlushDormancy` 控制调度；休眠实体在唤醒或刷新前会同时跳过 ECS 组件编码与 `ServerWorld` 增量对比。
- **服务端权威 2D/3D ECS 预测与 Hermite 外推**：服务端通过 `rep.SetPeerInputSeq(peer, seq)` 记录已处理输入序号，客户端使用 `worldsync.PredictInput(mirror, netID, seq, cmd, apply)` 提交并预测本地 ECS 输入，使用 `worldsync.SmoothPredicted[T](mirror)`（或自定义 `WithSmoothOps`）为 2D 或 3D 位置/变换组件开启平滑纠偏，在每帧调用 `mirror.StepPredictionSmoothing(dt)` 后通过 `worldsync.PredictedRenderState[T](mirror, netID)` 读取渲染态，同时 `entities.World` 始终保留精确模拟态。远端实体可通过 `mirror.InterpolateHermite(renderTick)` 与 `mirror.SetInterpolationConfig` 开启三次 Hermite 插值、有界外推与恢复平滑收敛。
- **按组件所有权规则**：将组件标记为 `WithOwner[T](worldsync.OwnerClient)`（或在 `net/replication.yaml` / `LayoutDocument` 中设置 `owner: client`）后，拥有该实体的客户端可通过 `WorldMirror.Publish()` / `PublishEntity(id)` 发布本地更新。`WorldReplicator` 通过 `ReplicatorConfig.OnOwnerComponent` 校验或钳制更新，拒绝客户端覆盖 `OwnerServer` 组件，并在拒绝或钳制时向所有者发送权威纠偏快照。
- **双向映射与生命周期清理**：两端均通过 `Entity(netID)` 与 `NetID(e)` 维护 `netplay.EntityID <-> entities.Entity` 映射。通过 `WorldReplicator.Despawn` 或直接 `world.Destroy` 销毁实体都会在客户端干净移除，服务端重启（纪元切换）也会先销毁旧实体再同步新纪元。
- **端到端 Host 示例**：参见 `examples/squadhost`，它完整演示了 `gameserver.Host`、`worldsync` 与 `net/replication.yaml` 的迟到加入、所有者钳制与销毁流程。

```go
// 服务端
rep, err := worldsync.NewWorldReplicator(serverWorld, ecsWorld, worldsync.ReplicatorConfig{
	Prefabs:    map[uint16]*entities.Prefab{1: soldierPrefab, 2: cratePrefab},
	SpawnLimit: 128,
})
_ = worldsync.Sync[Health](rep, worldsync.OnChange)
_ = worldsync.Sync[Transform3D](rep, worldsync.Always, worldsync.Interpolate[Transform3D]())
e, id, err := rep.Spawn(1, []byte("squad-alpha"))
_ = rep.Step(tick)

// 客户端
mirror, err := worldsync.NewWorldMirror(clientWorld, clientECS, cfg)
_ = worldsync.Sync[Health](mirror, worldsync.OnChange)
_ = worldsync.Sync[Transform3D](mirror, worldsync.Always, worldsync.Interpolate[Transform3D]())
if err := mirror.Poll(); err != nil {
	// 报告 ErrPrefabTableMismatch、ErrUnknownKind 或解码错误
}
mirror.Interpolate(renderTick)
```

## 服务端延迟补偿

物理延迟补偿器位于 `github.com/nsgo-dev/nsgo-game/pkg/online/netplay/lagcomp`，请从该包导入。

当客户端对移动目标开火（即时命中 / hitscan）或挥出近战攻击时，玩家瞄准的是 `ClientWorld.Interpolate(renderTick)` 渲染出的插值过去状态。如果不做延迟补偿，服务端会用目标当前的位置判定命中，延迟超过几十毫秒后，客户端准星已经对准的射击也会脱靶。

`LagCompensator` 使用固定大小环形缓冲保存每次 `ServerWorld.Step` 之后的权威 2D（`physics.Shape`）和 3D（`physics3d.Shape`）命中体。客户端调用 `ClientWorld.RenderView(renderTick)` 提取与 `Interpolate` 完全一致的整数 tick 和 `[0, 1)` 插值比例，并随动作输入一起发给服务端。服务端用 `SetPeerRewindFromLink` 按测量到的 `RTT + 4*RTTVar + interpDelay`（同时受 `MaxWindow` 和环形容量约束）为每个 peer 设定回溯上限，调用 `Rewind` 后使用零分配的 `*Into` 射线检测、形状/球体扫掠或重叠查询，并自动排除发起动作的实体。

### 即时命中与近战完整示例

```go
// 客户端：在发送射击输入时附带实际渲染的 tick 和插值比例。
rt := clientWorld.RenderTick(netplay.RenderTickOptions{MinDelay: 2, MaxDelay: 10, JitterMultiplier: 2})
viewTick, viewAlpha, ok := clientWorld.RenderView(rt)
entities := clientWorld.Interpolate(rt)
if ok && playerPressedFire {
	sendShotAction(viewTick, viewAlpha, aimOrigin, aimDir)
}

// 服务端初始化：在 60 Hz 下保留 250 ms 回溯窗口（固定 16 tick 环形缓冲）。
history := lagcomp.NewLagCompensator(lagcomp.LagCompensationConfig{
	MaxWindow: 250 * time.Millisecond,
	TickRate:  60,
})

// 服务端步进：在 ServerWorld.Step(tick) 后记录权威伤害盒。
_ = serverWorld.Step(tick)
history.Record(tick, twoDHitVolumes, threeDHitVolumes)
if stats, ok := serverWorld.PeerLinkStats(peer); ok {
	interpBudget := time.Duration(10 * float64(time.Second) / 60.0)
	history.SetPeerRewindFromLink(peer, stats, interpBudget)
}

// 服务端处理动作：回溯一次，再用复用切片执行即时命中或近战检测。
view := history.Rewind(peer, action.ViewTick, action.ViewAlpha)
if view.Rewind().Clamped {
	// 客户端声明的 tick 超出了其 RTT + 插值预算、MaxWindow 或历史环形缓冲范围。
	logClampedClaim(peer, view.Rewind())
}

// 3D 即时命中（预分配 hitBuf 容量时零分配）。
hitBuf = view.Raycast3DInto(hitBuf[:0], shooterID, physics3d.Ray{
	Origin:  action.Origin,
	Dir:     action.Dir,
	MaxDist: weaponRange,
})
if len(hitBuf) > 0 {
	applyDamage(hitBuf[0].Entity, hitBuf[0].Hit)
}

// 3D 近战挥击（球体扫掠）或瞬时近战范围（重叠检测）。
swingBuf = view.SphereCast3DInto(swingBuf[:0], shooterID, handPos, 0.35, swingDelta)
meleeBuf = view.Overlap3DInto(meleeBuf[:0], shooterID, meleeHitbox)
```

2D 游戏可使用对应的 `Raycast2DInto`、`ShapeCast2DInto` 和 `Overlap2DInto` 方法配合 `physics.Shape` 命中体。如果需要在服务端调试视图中绘制回溯后的伤害盒，可调用 `view.Volumes2DInto(buf[:0], shooterID)` 或 `view.Volumes3DInto(buf[:0], shooterID)` 获取插值后的形状交给调试绘制。

### 偏向射击者 vs. 偏向目标

延迟补偿本质上是在**偏向射击者（favor the shooter）**与**偏向目标（favor the target）**之间做权衡：

- **偏向射击者（回溯目标位置）**：100–200 ms RTT 的玩家能打中自己屏幕上准星对准的目标；代价是目标刚躲到掩体后面时，在最多一个回溯窗口内仍可能被判定命中。
- **偏向目标（收紧或关闭回溯）**：玩家闪避、格挡、瞬移或进入掩体后在服务端生效即刻安全；代价是高延迟攻击者必须提前预判，或看到看似命中的攻击被服务端判定落空。

让这一权衡既公平又防作弊的做法：

1. **限制回溯窗口**：配置 `MaxWindow`（快节奏射击通常取 `150–250 ms`，竞技格斗更短），并通过 `SetPeerRewindFromLink` 依据传输层实测统计动态限制每个 peer 的回溯上限，防止客户端伪造过旧的视角 tick。
2. **检查 `Rewind().Clamped`**：按游戏策略处理被截断的请求——默认在截断后的边界位置判定，若某个 peer 反复提交远超其 RTT 的旧 tick，也可直接拒绝该次攻击或记入异常日志。
3. **不要回溯射击者自身与静态掩体**：始终将发起动作的 `EntityID` 作为 `shooter` 传入以排除自伤，对照服务端权威位置校验开火起点，并用当前静态关卡几何检测视线，避免穿墙射击。
4. **按机制混合策略**：普通即时命中和近战挥击使用回溯偏向攻击者，而格挡帧、无敌、闪现等防御状态对照服务端当前权威状态判定，确保防御操作依然跟手。

### 内存分配与性能预算

复用目标切片调用 `*Into` 方法（`Raycast2DInto`、`ShapeCast2DInto`、`Overlap2DInto`、`Raycast3DInto`、`ShapeCast3DInto`、`SphereCast3DInto`、`Overlap3DInto`、`Volumes2DInto`、`Volumes3DInto`）以及稳态下调用 `Record`，对基础形状（2D 的 `Box`、`Circle`、`Capsule`、`Segment`、`Polygon`；3D 的 `Sphere`、`Box`/OBB、`Capsule`、`Cylinder`、`ConvexHull`）均为 **0 B/op、0 allocs/op**。在 64 个实体、32 tick 窗口、完整 `alpha = 0.5` 插值场景下，单次回溯射线检测耗时保持在 50 µs 预算以内。`physics.ShapeChain` 与 `physics3d.ShapeCompound` 在平移时可能于物理包内部分配内存，严格要求零分配的热路径建议使用基础形状或为同一实体记录多个基础命中体。

## 延迟观战广播与击杀回放

`SnapshotBroadcaster` 将 `ServerWorld` 的权威快照（`RecordWorld` 或 `Record`）写入同时受 tick 数量（`MaxTicks` / `BufferDuration`）与字节上限（`MaxBytes`，默认 `16 MiB`，单帧超限时返回 `ErrSnapshotTooLarge`）约束的环形缓冲区。

- **防窥屏延迟观战**：通过 `AddSpectator`、`AddSpectatorWithDelay` 或 `AddSpectatorWithDelayTicks` 注册观战者，每帧调用 `StepSpectators(transport)`。延迟观战者按严格递增 tick 顺序接收与 `ClientWorld` 兼容的完整快照（竞技场景通常延迟 30–180 秒），在延迟窗口满足前不会泄露实时状态。
- **击杀回放流**：调用 `StartKillcam(peer, KillcamOptions{Duration: 5 * time.Second, Speed: 0.5})`（或 `CaptureKillcam`）复制最近 K 秒的不可变 `KillcamClip` 并打上独立的非实时回放 epoch，随后使用 `StepKillcam` / `StepAllKillcams`、`SetKillcamPaused`、`SetKillcamSpeed`、`SeekKillcam` 与 `StopKillcam` 控制播放。`SnapshotBroadcaster` 不修改 `ServerWorld` 的对端 ack 或输入序号状态，因此击杀回放不会干扰实时对局同步；建议将回放包路由到独立的回放 `ClientWorld`（或在切回实时流时调用 `ClientWorld.Reset()`）。

## 点对点 NAT 穿透（`P2PTransport` 与 `WebRTCTransport`）

原生平台与 WebAssembly 构建均可在无需路由器端口映射的情况下建立点对点直连，共用同一套可插拔 `Signaler` 信令接口（`SignalMessage`，版本 `SignalVersion = 1`），并在对称型 NAT 或防火墙阻断直连时自动回退到 `RelayTransport`：

- **信令适配器（`Signaler`）**：
  - `NewTransportSignaler(tx, TransportSignalerConfig{...})` 通过任意 `Transport`（例如 `gameserver` 大厅连接或 `router.Sub(netplay.KindSignaling)`）的 `ChannelReliableOrdered` 发送带版本号的 JSON `SignalMessage` 帧，并在传输层校验 `pkt.From == RemotePeer` 或受信任的 `ForwarderPeer`。
  - `NewRealtimeSignaler(RealtimeSignalerConfig{Sender: rtClient, Target: remoteAccount, Session: matchID})` 直接桥接 `pkg/online/realtime/client.Client`（且不在 `netplay` 中引入对 `realtime` 的包依赖）：出站信封默认使用 `RealtimeSignalType`（`"signal"`），游戏循环将收到的通知内容传给 `Push` 即可。
  - `NewMemorySignalerPair()` 创建成对的内存内信令端点，适用于确定性测试。
- **原生 STUN 与 UDP 打洞（`DialP2P` / `P2PTransport`，`!js`；`js/wasm` 桩实现返回 `ErrP2PUnavailable` 或委托给 `RelayFallback`）**：
  - `DiscoverReflexiveAddr(ctx, conn, STUNConfig{...})` 直接在已绑定的 `net.PacketConn` 上执行 RFC 5389 STUN 绑定请求（支持 IPv4/IPv6 `XOR-MAPPED-ADDRESS` 与 `MAPPED-ADDRESS` 回退、按服务器分配超时预算、套接字 IP 地址族过滤及指数退避重传），确保发现的公网端口与后续打洞使用同一个 NAT 映射。
  - `DialP2P` 通过 `Signaler` 交换临时 X25519 公钥与本地/反射候选地址，结合有序临时公钥、`Session` 与可选 `SessionToken` 派生双向 ChaCha20-Poly1305 AEAD 密钥与 HMAC-SHA256 探测密钥，并并发发送经认证的 ICE-lite 连通性探测包（`0xD0`/`0xD1`），再由控制端（`LocalID < RemoteID`）完成单一地址对提名确认（`0xD2`/`0xD3`），同时自动学习对端反射地址（`prflx`）。
  - 打洞成功后（`Path() == PathDirect`），`P2PTransport` 完整支持 `ChannelReliableOrdered`、额外可靠车道、`ChannelUnreliable`、`ChannelUnreliableSequenced`、低于 MTU 的分片重组、拥塞节流、`InboxReporter`、`LinkReporter` 与 `AddrReporter`。若在 `PunchTimeout` 内无法直连（例如对称型 NAT），`DialP2P` 会干净关闭临时 UDP 套接字并透明切换到 `RelayFallback`（`Path() == PathRelay`），并将 `State()` 与 `Err()` 透传到中继。
- **浏览器 WebRTC（`DialWebRTC` / `WebRTCTransport`，`js/wasm`）**：
  - 封装 `RTCPeerConnection` 与双 `RTCDataChannel`：`nsgo-reliable`（`ordered: true`）承载 `ChannelReliableOrdered`、额外可靠车道与 RTT 心跳探测；`nsgo-unreliable`（`ordered: false, maxRetransmits: 0`）承载 `ChannelUnreliable` 与 `ChannelUnreliableSequenced`。
  - `WebRTCRoleAuto` 按 `PeerID` 大小确定性选择发起方（`LocalID < RemoteID`）与应答方（`LocalID > RemoteID`），自动缓冲在 `SetRemoteDescription` 之前提前到达的 trickle ICE 候选，排队缓存 `ConnConnecting` 期间的早期 `Send`，在 ICE 失败或 `ConnectTimeout` 到期时自动切换至 `RelayFallback`，并在 `Close()` 时解绑且 `.Release()` 全部 `js.Func` 回调以防 WASM 内存泄漏。

```go
sig, err := netplay.NewRealtimeSignaler(netplay.RealtimeSignalerConfig{
	Sender:  rtSender,
	Target:  "peer-account",
	Session: "match-1",
})
if err != nil {
	return err
}
defer func() { _ = sig.Close() }()

tx, err := netplay.DialP2P(ctx, netplay.P2PConfig{
	LocalID:      1,
	RemoteID:     2,
	Session:      "match-1",
	SessionToken: matchSecret,
	STUN:         netplay.STUNConfig{Servers: []string{"stun:stun.example.com:3478"}},
	Signaler:     sig,
	PunchTimeout: 3 * time.Second,
	RelayFallback: func(ctx context.Context) (netplay.Transport, error) {
		ws, err := netplay.DialWebSocket("wss://relay.example.com/game", relayToken)
		if err != nil {
			return nil, err
		}
		return netplay.NewRelayTransport(ws, netplay.RelayTransportConfig{}), nil
	},
})
if err != nil {
	return err
}
defer func() { _ = tx.Close() }()
_ = tx.Path() // PathDirect 或 PathRelay
```


