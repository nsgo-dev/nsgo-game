---
title: coop2d 模板
description: 带房间和权威服务器的在线合作游戏。
group: 项目模板
order: 189
---

`coop2d` 是一个 1 到 4 人的联网 2D 协作房间：房间码和邀请链接、服务器上的权威固定 tick、玩家在共同的场地里移动且每人有自己的视图、一个共同目标、在宽限期内从断线或页面刷新中重新加入、队友站到倒地的玩家附近把他救起，以及没有队友站着时的单人重生。用下面的命令从它创建项目：

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template coop2d mygame
```

也可以用 NSGo 自带的命令：`nsgo init -template github.com/nsgo-dev/nsgo-game/template/coop2d -module example.com/mygame mygame`。其他模板见[模板](templates.md)。

## 运行

游戏的可执行文件同时也是它的专用服务器。先启动服务器，再启动两个客户端：

```sh
go tool nsgo dev -- -serve :8443
go tool nsgo dev
go tool nsgo dev -- -room <code>
```

用方向键、WASD、手柄的十字键或屏幕上的触屏方向键移动。客户端默认连接 `ws://127.0.0.1:8443/coop`，`-server` 可以指定别的服务器。在 Web 上，页面地址就是邀请链接：它的 `room` 参数指定启动时加入的房间，有 `server` 参数时还指定服务器。浏览器里会拒绝 `-serve`，因为网页无法监听连接。

## 包含的内容

- **规则。** `coop.go` 里的 `Server` 按房间码管理房间，每次推进一个固定 tick。`Join` 拒绝未知的房间码、已满的房间和已在房间里的玩家。`Leave` 在 `rejoinGrace` 期间为断线的玩家保留座位和状态，倒地的玩家仍然倒地，`Rejoin` 在宽限期内把它们还回去；`Remove` 立即空出座位。宽限期结束后，`Tick` 移除该玩家并返回其 ID，房间里没人时关闭房间。
- **场地。** 玩家加入时站在房间里没人占用的编号最小的出生点，`SetInput` 设置玩家按住的方向，`Tick` 按 `moveSpeed` 在场地内移动玩家，斜向速度相同；倒地或断线的玩家不动，断线的玩家松开输入。游戏规则用 `Down` 标记为倒地的玩家，在 `reviveRadius` 以内有站着的队友时，连续 `reviveTicks` 个 tick 后在原地被救起；有队友站着但都不在附近时等待；没有人站着时，`respawnTicks` 个 tick 后在自己的出生点站起来。每个有站着的玩家在目标圆内的 tick 给目标充能 1，充满 `holdTicks` 后房间完成目标；没人守着时充能保持不变。每个 tick 在移动之后确定一次谁站在哪里，所以结果与玩家的遍历顺序无关。
- **服务器。** `session.go` 里的 `SessionServer` 在任意服务器传输上通过 [gameserver](gameserver.md) 的 `Host` 运行这些规则；专用服务器使用 `netplay.ListenWebSocket`，并把 `Auth.GracePeriod` 设为 `rejoinGrace`，这样传输层保留断线对端 ID 的时间正好等于房间保留座位的时间。客户端的请求会开一个私有房间（六个字符的房间码由 `gameserver.Rooms` 生成），或按房间码入座；房间的对局随第一个玩家开始，以 `tickRate` 运行，推进规则，并给每个在线玩家发送一个 `View`，其中带有该玩家自己的 ID、目标的充能以及所有玩家的状态和位置。客户端的输入消息设置其玩家的方向。玩家以对端 ID 标识，`PlayerID` 把它转换成规则里的 ID，游戏规则通过 `SessionServer.Rules()` 作用于玩家。
- **成员变化。** 服务器通过传给 `NewSessionServer` 的函数报告房间玩家的每次变化：`joined`（加入）、`rejoined`（宽限期内重新加入）、`dropped`（连接断开）、`left`（玩家主动离开）和 `expired`（断线玩家的宽限期结束）。专用服务器会把它们写进日志。
- **客户端。** `client.go` 里的 `SessionClient` 在任意 `netplay.Transport` 上申请座位并保存最新的视图。`OpenSession` 在 UI goroutine 之外通过 WebSocket 连接服务器，且从不访问 `core.Storage`（它只能在 UI goroutine 上使用）：界面在 UI goroutine 上读出已保存的 `Resume` 再传给它；`Session` 在每次收到欢迎消息后把服务器、房间和传输层的恢复令牌存进 `core.Storage`，页面刷新或重启后用 `netplay.DialWebSocketResume` 恢复它们，保留玩家 ID，从而保留座位和状态。连接断开时，它在游戏 goroutine 之外用 `netplay.ReconnectSupervisor` 重试，连回后客户端重新申请座位。游戏启动时如果启动参数没有指定房间，界面会打开已保存的会话所在的房间。离开按钮会关闭会话，立即空出座位并忘掉已保存的会话，加入被拒绝时也一样；关闭游戏或刷新页面只会分离会话，服务器在宽限期内保留座位。
- **界面与触屏操作。** `game.go` 有一个大厅，可以开房或按房间码加入；还有一个房间界面，显示房间码、Web 上的邀请链接、按玩家自己的视图画出的场地（带充能的目标、每个玩家、圈出的玩家自己，以及每个倒地玩家周围的救援范围）、目标的充能、每个座位，以及一个离开按钮。界面读取 `game.yaml` 输入映射里的移动动作，并通过 `input.TouchControls` 绑定 `controls.touch.yaml` 里的八向触屏十字键，在桌面端未触摸前保持隐藏。
- **YAML 调优与 playtest 基线。** `coop.yaml` 包含版本、tick 频率、房间人数、宽限期、救援时间和范围、重生时间、移动速度、场地大小、出生点（每个座位一个，写成 `[x, y]`），以及目标的位置、半径和守住的时间。`ParseCoopConfig` 拒绝未知字段、第二个文档和超出范围的值，`EncodeCoopConfig` 写回的文件与原文件逐字节相同。`playtest.yaml` 声明了 `coop-runner` 参考机器人（只读取玩家自己的 `View`，不读取隐藏的服务器状态）、引用自 `brief.yaml` 的救援和通关时间目标，以及参考、降级（`dropRate: 0.5`）和空闲（`16s` 内 `stall`）三条基线，可用 `go tool game playtest` 运行。

## 校验

模板的无头测试在进程内覆盖规则：开房和加入、邀请链接、宽限期内离开和重新加入、过期移除、出生点和场地内的移动、只在范围内才能救援、在出生点单人重生、给目标充能并完成它、`coop.yaml`、`controls.touch.yaml` 和 `playtest.yaml` 的 YAML 校验，以及权威 tick 运行期间的并发状态快照。它们还在真实的 WebSocket 监听上运行一个 `SessionServer`，接入两个或更多客户端：按房间码加入同一个房间且每个玩家有自己的视图；拒绝已满的房间和未知的房间码；页面刷新后的客户端用保存的令牌恢复座位和状态，随后被队友救起；通过客户端视图看到单人重生；连接被切断后客户端自己重连并重新发送输入；两个玩家移动、完成目标并在范围内救援，两人的视图都能看到；过期和离开的玩家空出座位；以及恢复的会话即使在掉线事件之前就发来请求，也能拿回座位，并收到让它重新发送输入的欢迎消息。界面测试用 `nsgotest` 覆盖开房后离开、按住按键和按住屏幕触屏十字键移动玩家、校验 `Root` 启动时加入邀请链接的 `room` 参数所指定的房间（包括覆盖同一服务器上已保存的会话，并配有反向校验让忽略 `?room=` 的客户端失败），以及重新启动时回到保存的会话所在的房间。Playtest 测试运行 `playtest.yaml` 的参考、降级和空闲基线，并校验重复运行写出逐字节相同的报告。CI 会运行这些测试、校验 playtest 报告的确定性，并为 Linux 桌面和 WebAssembly 构建生成的项目。

## 尚未包含的内容

房间里没有让玩家倒地的危险或敌人，游戏的规则用 `Down` 加上它们；目标完成之后也没有后续。模板还没有 UDP 或 WebTransport 服务器；`netplay` 提供了它们，游戏可以在 WebSocket 服务器旁边加上。
