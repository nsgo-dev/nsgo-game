---
title: 局域网发现（lan）
description: 不用输入地址，就能发现并加入同一网络中的游戏。
group: 联机与在线服务
order: 130
---

`game/online/lan` 通过 DNS-SD 在局域网上发布与发现多人游戏。它封装了 NSGo 的 `core.Scope.AdvertiseService` 和 `core.Scope.BrowseServices`，提供经过校验的 `Game` 记录、确定性的 RFC 6763 TXT 元数据、大厅状态变更时的实时 TXT 刷新，以及在 Web 目标上清晰的 `ErrDiscoveryUnavailable` 错误。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/lan"
```

将 `lan` 与 [`netplay.NewListenHost`](netplay.md#监听主机边开服边游玩) 配合使用，房主玩家可以在同一进程内开服并参与对局，同一 Wi-Fi 下的其他玩家则能自动发现并通过 UDP 或 WebSocket 加入，无需手动输入 IP 地址。

## 开服并广播游戏

在引擎 goroutine 上调用 `lan.Advertise`（或带异步平台错误回调的 `lan.AdvertiseWith`）校验并发布 `lan.Game`。当大厅人数、状态或设置变化时，调用 `adv.SetPlayers`、`adv.SetLobby` 或 `adv.Update`；只有当实际发布字段发生变化时才会重新发布 DNS-SD TXT 记录。结束对局时调用 `adv.Stop()`；所属 `core.Scope` 释放时也会自动停止广播。

```go
var cx *core.Scope
srv, err := netplay.ListenUDPServer(":0", 1, netplay.Auth{})
if err != nil {
	return
}
host := netplay.NewListenHost(srv)
defer func() { _ = host.Close() }()

port := srv.Addr().(*net.UDPAddr).Port
adv, err := lan.Advertise(cx, lan.Game{
	Name:      "Ana's Game",
	Type:      "_mygame._udp",
	Version:   "1.2.0",
	Port:      port,
	Transport: lan.TransportUDP,
	Players:   1,
	Capacity:  4,
	State:     "waiting",
	Info:      map[string]string{"mode": "coop", "map": "caverns"},
})
if err != nil {
	return
}
defer adv.Stop()

// 有玩家加入或大厅状态改变时刷新 TXT 元数据。
_ = adv.SetPlayers(2)
_ = adv.SetLobby("running", 2, 4, false, map[string]string{"mode": "coop", "map": "caverns"})
_ = host.Local()
```

### 广播 WebSocket 服务端

`Game.Transport` 标明在 `Port` 上监听的 netplay 传输协议：`TransportUDP`（`"udp"`）、`TransportWebSocket`（`"ws"`）、`TransportWebSocketTLS`（`"wss"`）或 `TransportWebTransport`（`"webtransport"`）。留空时，`EffectiveTransport()` 会为 `_udp` 服务类型推断 `TransportUDP`，为 `_tcp` 服务类型推断 `TransportWebSocket`。

```go
var cx *core.Scope
wsSrv, err := netplay.ListenWebSocket(":0", 1, netplay.Auth{})
if err != nil {
	return
}
defer func() { _ = wsSrv.Close() }()

port := wsSrv.Addr().(*net.TCPAddr).Port
adv, err := lan.Advertise(cx, lan.Game{
	Name:      "LAN WebSocket Lobby",
	Type:      "_mygame._tcp",
	Version:   "1.2.0",
	Port:      port,
	Transport: lan.TransportWebSocket,
	Players:   1,
	Capacity:  4,
})
if err == nil {
	defer adv.Stop()
}
```

## 浏览与加入

`lan.Browse` 监听单个 DNS-SD 服务类型，并在游戏出现、更新或离线（`ev.Removed == true`）时在引擎 goroutine 上投递 `lan.Event`。可用 `ev.Game.Addr()` 连接 `netplay.DialUDP`，或用 `ev.Game.WebSocketURL("/play")` 连接 `netplay.DialWebSocket`。

```go
var cx *core.Scope
stop, err := lan.Browse(cx, "_mygame._udp", func(ev lan.Event) {
	if ev.Err != nil {
		fmt.Println("browse error:", ev.Err)
		return
	}
	if ev.Removed {
		fmt.Println("game left:", ev.Game.Name)
		return
	}
	switch ev.Game.EffectiveTransport() {
	case lan.TransportUDP:
		fmt.Println("UDP game at", ev.Game.Addr(), ev.Game.Players, "/", ev.Game.Capacity)
	case lan.TransportWebSocket, lan.TransportWebSocketTLS:
		fmt.Println("WebSocket game at", ev.Game.WebSocketURL("/"))
	}
})
if err == nil {
	defer stop()
}
```

## TXT 记录契约

`Game.TXT()` 与 `Game.EncodeTXT()` 按小写键名排序输出确定性的 RFC 6763 TXT 记录：

| 键名 | 格式 | 说明 |
| --- | --- | --- |
| `name` | UTF-8（`<= 63` 字节） | 游戏或大厅显示名称。 |
| `version` | UTF-8 | 游戏或协议构建版本号。 |
| `players` | `<players>/<capacity>` | 十进制非负人数（`capacity == 0` 表示不设人数上限）。 |
| `password` | `"true"` 或 `"false"` | 加入是否需要密码。 |
| `transport` | `"udp"`、`"ws"`、`"wss"`、`"webtransport"` | `Port` 上监听的 netplay 传输协议。 |
| `state` | UTF-8（为空时省略） | 大厅或对局状态（如 `"waiting"`、`"running"`、`"ended"`，与 `gameserver.RoomState.String()` 一致）。 |
| 自定义 `Info` 键 | 小写 RFC 6763 可打印 ASCII | 可选的大厅或游戏扩展属性（如 `mode`、`map`），不可与保留键冲突。 |

`Game.Validate()` 与 `Game.EncodeTXT()` 强制执行以下上限：

- `MaxNameBytes`（`63`）：DNS-SD 实例名字节上限。
- `MaxTXTEntryBytes`（`255`）：RFC 6763 §6.1 单条 `key=value` 字节上限。
- `MaxTXTBytes`（`1300`）：RFC 6763 §6.2 单包 mDNS TXT 总字节上限。
- `MaxInfoKeys`（`32`）：自定义 `Info` 键数量上限。
- 所有 TXT 值必须为有效 UTF-8 且不含 NUL 字节（满足 Android `NsdManager` 的要求）。

浏览阶段收到的不可信远端记录会由 `FromService` 与 `ParseTXT` 安全解析，不会 panic 也不会无限分配内存：非法玩家数会归零为 `0/0`，未知传输协议会回退到服务类型后缀，超长或非法 UTF-8 属性会被跳过，额外 `Info` 条目不超过 `MaxInfoKeys`。

## 平台要求与 Web 目标

- **macOS 与 iOS（Bonjour）**：在 `nsgo.yaml` 的 `apple.info.NSBonjourServices` 中声明服务类型，并提供 `NSLocalNetworkUsageDescription`。如需提前向用户申请权限，可请求 NSGo 的 `core.PermissionLocalNetwork`。
- **Android（`NsdManager`）**：独立构建的 NSGo 应用会自动声明 `CHANGE_WIFI_MULTICAST_STATE` 并持有 Wi-Fi 组播锁。
- **Linux**：依赖 Avahi 守护进程（`avahi-daemon`）；守护进程不可用时，`AdvertiseWith` / `Browse` 会异步上报错误。
- **Web（`js/wasm`）**：浏览器不支持 DNS-SD。`lan.Advertise` 与 `lan.Browse` 均返回 `lan.ErrDiscoveryUnavailable`（可通过 `errors.Is` 与 `core.ErrDiscoveryUnavailable` 匹配）。

## 使用 NSGo 测试驱动进行测试

在无头测试中，可通过 `nsgotest.LocalServices` 注入合成服务，无需真实局域网即可测试发现逻辑与界面：

```go
var t *testing.T
svc, err := (lan.Game{
	Name:     "Desk",
	Type:     "_mygame._udp",
	Version:  "1.0.0",
	Port:     7777,
	Players:  1,
	Capacity: 4,
}).LocalService()
if err != nil {
	return
}
svc.Host = "desk.local."

var games []lan.Game
nsgotest.Start(t, func(cx *core.Scope) core.Node {
	_, _ = lan.Browse(cx, "_mygame._udp", func(ev lan.Event) {
		if ev.Err == nil && !ev.Removed {
			games = append(games, ev.Game)
		}
	})
	return core.View{}
}, nsgotest.LocalServices(svc))
```
