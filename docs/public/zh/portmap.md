---
title: 端口映射 (portmap)
description: 在玩家的路由器上打开端口，以便开房。
group: 联机与在线服务
order: 131
---

`game/pkg/online/portmap` 为玩家自建服务器（`netplay.NewListenHost`、`netplay.ListenUDPServer` 或 `netplay.ListenWebSocket`）自动向路由器申请、续租并移除端口映射，使局域网外的玩家无需手动配置路由器端口转发即可直连。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/portmap"
```

## 打开端口映射

调用 `portmap.Open` 并传入传输协议（`portmap.UDP` 或 `portmap.TCP`）、本地监听端口、路由器展示描述以及租约时长。当 `ctx` 没有截止时间时，原生提供方默认应用 `portmap.DefaultTimeout`（5 秒）。

```go
ctx := context.Background()
m, err := portmap.Open(ctx, portmap.Request{
	Protocol:     portmap.UDP,
	InternalPort: 7777,
	Description:  "My Game host",
	Lifetime:     time.Hour,
})
if err == nil {
	addr := m.External() // netip.AddrPort，可展示给好友或上报大厅
	fmt.Println("Friends can join at", addr)
	defer m.Close()
} else if errors.Is(err, portmap.ErrNoGateway) ||
	errors.Is(err, portmap.ErrRefused) ||
	errors.Is(err, portmap.ErrDoubleNAT) ||
	errors.Is(err, portmap.ErrUnsupported) {
	// 回退到 netplay.RelayTransport（见 gameserver.md）。
}
```

- **协议尝试顺序**：在原生目标（`!js`）上，默认提供方在有界总超时内依次尝试 **PCP**（RFC 6887）、**NAT-PMP**（RFC 6886）与 **UPnP IGD v2/v1**（通过 `github.com/huin/goupnp` 支持 `WANIPConnection:2`、`WANIPConnection:1` 与 `WANPPPConnection:1`）。
- **外部端口选择**：将 `ExternalPort` 留为 `0` 可由网关自动分配（或在 IGD v1 上复用 `InternalPort`）；实际分配的公网 `netip.AddrPort` 从 `m.External()` 读取。
- **自动续租与清理**：`portmap.Open` 会在租约到期前于后台自动续租，直到调用 `m.Close()` 从路由器移除映射。优雅退出时可调用 `portmap.CloseAll()` 清理进程内所有活跃映射；若进程异常退出，映射会在 `Lifetime` 到期后由路由器自动回收。

## 双层 NAT 与运营商级 NAT 检测

返回映射前，`portmap` 会检查网关的外部地址是否公网可达。若路由器上报 RFC 1918 私网地址（`10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`）、运营商级 NAT 共享地址段（`100.64.0.0/10`，RFC 6598）、IPv6 ULA（`fc00::/7`）、回环、链路本地或保留地址，`Open` 会撤销刚创建的无用映射并返回 `ErrDoubleNAT`。

## 回退到中继

路由器端口映射是面向玩家直连主机的带宽优化，而非绝对保证：企业防火墙、位于 CGNAT 后的移动网络、关闭了 UPnP/PCP 的路由器以及浏览器端都无法建立直连映射。当 `Open` 返回 `ErrNoGateway`、`ErrRefused`、`ErrDoubleNAT` 或 `ErrUnsupported` 时，请回退到 [`netplay.RelayTransport`](gameserver.md#点对点中继)：

```go
var relayURL string
var token []byte

ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()

m, err := portmap.Open(ctx, portmap.Request{
	Protocol:     portmap.UDP,
	InternalPort: 7777,
	Description:  "Co-op Host",
	Lifetime:     time.Hour,
})
if err == nil {
	defer m.Close()
	fmt.Println("Direct host reachable at", m.External())
} else {
	cli, dialErr := netplay.DialWebSocket(relayURL, token)
	if dialErr == nil {
		peerTx := netplay.NewRelayTransport(cli, netplay.RelayTransportConfig{})
		defer peerTx.Close()
	}
}
```

## 平台要求与 Web 目标

- **桌面端（macOS、Linux、Windows）**：纯 Go 发现默认 IPv4 网关（macOS/BSD 路由表接口、Linux `/proc/net/route`、Windows `iphlpapi.dll` `GetIpForwardTable`），并在需要时回退到 UPnP IGD SSDP 组播发现。
- **iOS 与 Android**：需要本地网络权限（`core.PermissionLocalNetwork`），以便系统允许向家庭路由器发送局域网 UDP/HTTP 请求。
- **Web（`js/wasm`）**：浏览器无法访问局域网路由器。`portmap.Open` 返回 `ErrUnsupported`，`portmap.CloseAll` 为空操作；`github.com/huin/goupnp` 与网络套接字代码不会链接进 Web 构建。

## 自定义提供方与测试

在单元测试或定制环境中，可通过 `portmap.SetProvider(p)` 安装自定义 `Provider`，传入 `nil` 恢复当前目标的默认提供方。`SetProvider` 可与 `Open` 并发安全调用。
