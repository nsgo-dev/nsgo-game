# NetArena

[English](README.md)

NetArena 是一个端到端联机示例，完整串联了 [`gameserver.Host`](../../docs/public/zh/gameserver.md#每个房间跑一局比赛的-host) 与 [`netplay`](../../docs/public/zh/netplay.md)。玩家加入房间后使用 `WASD` 或方向键在 640×400 的竞技场中移动并抢夺能量球，服务端在运行期间为每个活跃房间动态启动一局独立的固定步长比赛。

## 目录结构

- **`arena/`** — 纯 Go 的固定步长模拟（`World`）、二进制线协议（`MsgJoin`、`MsgInput`、`MsgWelcome`、`MsgSnapshot`）、传输无关的 `Client`、`LoopbackServerTransport`，以及基于 `gameserver.Host`、`gameserver.Rooms`、`gameserver.Runner` 和 `gameserver.Guard` 的 `Server`。不依赖 NSGo。
- **`cmd/server/`** — 独立专用服务器命令，支持监听 WebSocket（`netplay.ListenWebSocket`）和/或 UDP（`netplay.ListenUDPServer`），每个传输各自运行一个 `gameserver.Host`，并支持可选的 `-metrics`（`/healthz`、`/readyz`、`/metrics`）与 `-token-prefix` 标志。
- **`cmd/loadtest/`** — 基于 [`pkg/online/gameserver/loadtest`](../../docs/public/zh/gameserver.md#网络负载测试) 的无头网络负载测试机器人入口，附带 `loadtest.yaml`、`loadtest-udp.yaml` 以及位于 `reports/` 下的 16 客户端 WebSocket 与 UDP 实测报告。
- **根包（`.` / `main.go`）** — 可运行的 NSGo 客户端（`gameloop.Loop`、`input.Actions`、`core.Canvas` 与原生 HUD）：传入 `-ws` 连接专用服务器，留空时在进程内启动基于 loopback 传输的 `gameserver.Host` 以便直接试玩。

## 本地运行

使用进程内嵌入式 loopback `Host` 直接试玩：

```sh
cd examples/netarena
go tool nsgo dev
```

或在终端中分别启动专用服务器与多个客户端：

```sh
# 终端 1：启动专用服务器（WebSocket + UDP）
cd examples/netarena
go run ./cmd/server -ws :8443 -udp :8444

# 终端 2、3：连接同一房间的客户端
cd examples/netarena
go tool nsgo dev -- -ws ws://127.0.0.1:8443 -room alpha
```

不传 `-room`（默认）时使用快速加入，每个房间最多容纳 `-room-size`（默认 4）名玩家；超出容量的玩家会自动开启新房间并在运行期间启动新的比赛。

## 测试

```sh
cd examples/netarena
go tool nsgo test ./...
```

测试覆盖：

- **Loopback 集成测试**（`arena/integration_test.go`）：两个隔离房间、权威移动与得分同步、超长包触发 `Guard` 踢出、以及空房间超时停赛。
- **真实 WebSocket 与 UDP 集成测试**（`arena/integration_native_test.go`）：分别在 `netplay.ListenWebSocket`/`DialWebSocket` 与 `netplay.ListenUDPServer`/`DialUDP` 上端到端运行 `gameserver.Host`。
- **16 客户端负载测试**（`TestLoad16ClientsAcross4RoomsOverWebSocket`）：16 个并发客户端分布在 4 个 4 人房间中，验证移动同步、零跨房串包与断开后全部停赛。
- **无头客户端界面测试**（`client_app_test.go`）：通过 `nsgotest` 驱动 NSGo 客户端视图连接嵌入式 loopback `Host`。
