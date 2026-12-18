---
title: versus2d 模板
description: 使用回滚网络和房间码的在线对决。
group: 项目模板
order: 188
---

`versus2d` 是一个带回滚网络同步（rollback netcode）的在线一对一 2D 对决：确定性的整数模拟、经由游戏自身程序提供的中继使用房间码和邀请链接、准备确认与再战、网络同步面板，以及在同一台设备上的本地双人模式。角色刻意做得很精简，让网络同步保持为主题；完整的本地格斗游戏见 [`fighting2d`](template-fighting2d.md)。用下面的命令从它创建项目：

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template versus2d mygame
```

也可以用 NSGo 自带的命令：`nsgo init -template github.com/nsgo-dev/nsgo-game/template/versus2d -module example.com/mygame mygame`。其他模板见[模板](templates.md)。

## 运行

游戏的程序本身也是中继。先启动中继，再启动两个客户端：

```sh
go tool nsgo dev -- -serve :8443
go tool nsgo dev
go tool nsgo dev -- -room <code>
```

客户端默认连接 `ws://127.0.0.1:8443/versus`，`-server` 可以指定别的中继。在 Web 上，页面地址就是邀请链接：其中的 `room` 参数指定启动时加入的房间，有 `server` 参数时还指定中继。浏览器里会拒绝 `-serve`，因为网页不能监听连接。标题画面上的 **Local versus** 不需要网络即可游玩。

玩家 1 用 WASD 移动，用 J（轻攻击）和 K（重攻击）出招；玩家 2 用方向键、句号和斜杠；在线时键盘两侧都能操作。手柄用十字键或左摇杆和面键，触屏为每名玩家显示一个摇杆和两个按钮。按住后方是防御，两个按钮同时按下是投技，投技能破防，下前方四分之一圈加按钮是必杀技。F3、手柄的 Back 键或对战上方的 Netcode 按钮切换网络同步面板。

## 内容

- **模拟。** `sim.go` 中的 `Match` 就是整场对决：两名角色、回合、计时、生命值和打击停顿，并实现了 `netplay.SimState`。位置和速度都是整数子像素（每像素 256 个）；帧数据的 `float32` 判定框只通过精确的换算从这些整数放置，因此每种 CPU 和 `wasm` 都算出相同的状态。`Save` 把这些整数、`framedata.World.Save` 的状态和每个 `fighting.Recognizer.AppendState` 打包进一个字节切片，`Load` 恢复它们并拒绝格式错误的快照，`Checksum` 对同样的字节求哈希。比赛结束后状态不再变化，所以两名玩家最终的校验和相同。输入是一个数字键盘方向加上按住的按钮，打包进 `InputFrame.Bits`，识别器用 `Feed` 读取。
- **数据。** `data/versus.yaml` 存放回合数、计时、开场和收尾、场地、重力、摩擦、打击停顿、削血、网络同步设置（`inputDelay`、`maxRollback`、`checksumInterval` 和 `disconnectTimeout`），以及两名角色的生命值、速度和必杀技位移。`ParseVersusConfig` 拒绝未知字段和比赛无法运行的值。`data/moves.yaml` 是两名角色共用的招式表，`data/<fighter>.frames.yaml` 是各自 [framedata](framedata.md) 格式的帧数据。
- **网络同步。** `online.go` 中的 `Online` 是房间里一名玩家的一侧，可运行在任何以房间成员为对端的 `netplay.Transport` 上。它把第一个其他成员当作对手，通过 `netplay.Router` 的控制消息完成准备确认；每场比赛在自己的路由视图上作为 `netplay.RollbackSession` 运行，这个视图在玩家宣布准备好之前就已注册，使用双方 ID，并以较小的 ID 作为 `Host`。`SuggestedWait` 通过 `SetTimeScale` 放慢游戏循环，`ErrRollbackStalled` 显示点名对手的等待横幅，对手的输入缺失超过 `disconnectTimeout` 即判负；获胜方通过控制消息告知对手，双方的结果一致，而自己与中继的连接断开的玩家会看到断线提示，不会被判获胜。`OnDesync` 记录 tick 和双方校验和，并在开发构建中以不同步画面结束比赛。比赛的最后一个 tick 由双方输入确认后比赛才算结束；新对手会在新的路由上从大厅重新开始比赛计数。
- **中继。** `serve.go` 中的 `ListenRelay` 用 `netplay.ListenWebSocket` 监听并运行 `netplay.NewRelay`，它的 `Join` 把客户端连接时带的房间码变成其中继会话，拒绝第三名玩家（`MaxSessionPeers: 2`）和格式错误的房间码。`DialRelay` 用 `netplay.DialWebSocket` 连接并包进 `netplay.NewRelayTransport`。房间在有人时才存在，所以创建房间就是加入一个新的随机房间码。
- **画面。** `game.go` 有标题画面（**Local versus**、**Create room** 和按房间码加入）；房间画面（房间码、邀请链接和在 Web 上复制它的按钮、对手和准备确认）；战斗画面（回合胜场、计时、横幅、离开按钮和网络同步面板：来自中继传输 `LinkStats` 的往返时间、输入延迟，以及来自 `Stats` 的回滚次数、最大回滚深度、预测失误和不同步次数，`gamedebug.MonitorRollback` 也会采样它们）；以及带再战和离开按钮的结果画面。`draw.go` 绘制场地、由受击框画出的角色和由生效攻击框画出的出招、击中火花和血条。

## 验证

`random.CheckSteps` 用同一份输入脚本运行两次模拟，`testdata/checksums.golden` 中的黄金校验和序列必须在 amd64、arm64 和 WebAssembly 上一致，CI 会检查。用 `Save` 和 `Load` 回退再重放会得到相同状态，格式错误的快照会被拒绝。在带延迟、抖动、不可靠通道丢包和重复包的 `netplay.LoopbackHub` 上，两个 `Online` 打完一场比赛：双方都发生回滚，都没有不同步，并且都停在对已确认输入离线运行所得到的状态；另一个测试在回合中关闭一名玩家的传输，看到会话等待这名玩家，超时后另一方以对手弃权获胜；另一个测试让一名玩家暂停，直到它得知自己弃权落败；还有一个测试进行再战。运行在 `127.0.0.1:0` 上的中继让两个客户端通过真实 WebSocket 连接用脚本输入打到 KO，最终校验和一致，并拒绝第三个客户端和格式错误的房间码；回合中被中继断开的客户端报告连接丢失，而不是弃权获胜。`nsgotest` 测试分别用键盘、手柄和触屏赢下本地比赛，并驱动大厅：创建房间、准备、获胜并与第二个客户端再战，比赛后迎来新对手，按房间码加入，启动时加入邀请链接的房间，以及报告房间已满。图库测试按 `store/capture.yaml` 复现封面。CI 测试生成的项目，并为 Linux 桌面和 WebAssembly 构建它。

## 尚未包含

没有匹配、排位、观战、WebTransport 或 UDP 中继、角色选择（玩家 1 固定是第一名角色）、音效、断线后重连回比赛，也没有试玩配置。房间画面和网络同步面板的截图需要来自运行中的构建：图库封面背后的软件光栅化器只绘制画布。
