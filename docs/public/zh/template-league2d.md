---
title: league2d 模板
description: 带账号和在线排行榜的刷分游戏。
group: 项目模板
order: 187
---

`league2d` 是积分联赛，一个带在线排行榜的竖屏街机冲分游戏：60 秒一局、本机最高分，以及总榜和周榜两个榜单，各显示前十名和玩家自己的名次。玩家是游客，账号在第一局时创建；游戏可以离线玩，同一个二进制还能运行服务器。用下面的命令从它创建项目：

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template league2d mygame
```

也可以用 NSGo 自带的命令：`nsgo init -template github.com/nsgo-dev/nsgo-game/template/league2d -module example.com/mygame mygame`。其他模板见[模板](templates.md)。

## 运行

先启动服务器，再启动游戏：

```sh
go tool nsgo dev -- -serve :8443
go tool nsgo dev
```

标记沿轨道来回移动；在它位于区域内时点按或点击轨道、按空格或回车，或按手柄的南键。连续命中会累加连击、加快标记并收窄区域；失误会中断连击。第一次按下时开始计时。

游戏默认连接 `http://127.0.0.1:8443`，`-server` 可指定其他服务器；在网页上由页面的 `server` 参数指定。[排行榜客户端](leaderboard-selfhost.md)只允许对回环地址使用明文 HTTP，其他主机上的服务器必须放在 HTTPS 后面。在浏览器中 `-serve` 会被拒绝，因为页面无法监听连接。

## 包含的内容

- **回合。** `round.go` 是不依赖窗口的规则：带种子的 `random.Stream` 放置每个区域，`Press` 判定命中或失误，`Step` 移动标记并推进计时。`data/round.yaml` 保存回合时长以及速度、区域宽度和得分的曲线；`parseRoundConfig` 拒绝未知字段、第二个文档和越界的值。
- **游戏。** `game.go` 在固定步长的 `gameloop.Loop` 上运行回合，在画布上画出轨道、区域、标记、计时和连击，并把最高分和服务器尚未收到的分数存在 `save.Store` 中。回合结束时先保存最高分，再在 UI goroutine 之外与服务器同步。
- **客户端。** `league.go` 用设置了 `AutoGuest` 的 [`liveops.Account`](liveops.md) 登录，所以第一次同步会创建游客账号，平台的钥匙串按服务器分别保存其会话，所以指向其他服务器的链接不会把会话发过去。它向每个榜单提交该榜单当前周期开始以来待提交分数中的最高分，所以上周离线打出的最高分进入总榜，本周的最高分进入周榜，然后读取每个榜单的前十名和玩家的名次。在某个榜单上没有分数的玩家没有自己的那一行（`client.ErrNotRanked`）。
- **离线。** 没有服务器时回合照常进行、最高分照常保存；榜单显示重试按钮，待提交的分数会在下一次连上服务器的同步中提交，最迟在下次启动时。
- **结算。** `ui.go` 显示本局得分、本机最高分，以及并排的两个榜单，各有前十名，玩家排在前十名之外时再加上自己的那一行。
- **服务器。** `server.go` 构建一个 [backend](backend.md)，在 `/accounts/` 下挂载[账号服务](accounts.md)，在 `/leaderboard/` 下挂载[自托管排行榜](leaderboard-selfhost.md)。它把首次启动时以 0600 权限创建的签名密钥、SQLite 中的账号和文件中的分数保存在 `.game/server` 或 `-data` 指定的目录下。`server/accounts.yaml` 配置账号服务，`server/leaderboard.yaml` 配置 `global` 总榜和 `weekly` 周榜。两者只为网页以外的目标构建；在网页上 `serve_js.go` 拒绝 `-serve`。

## 验证

模板的无头测试覆盖回合规则、用 `random.CheckSteps` 验证的种子确定性、YAML 以及两份必须为规范格式的服务器配置。其余测试在回环端口上启动真实服务器：用触控、键盘和手柄玩的回合提交到两个榜单，十一个账号的前十名之下显示玩家自己的名次、没有分数时没有自己的那一行，离线回合保存最高分并在下次启动时提交，更早一周的最高分不进入周榜，以及服务器重启后会话和名次保持不变。截图测试在 `go tool nsgo test -target` 下截取进行中的回合和结算画面，榜单使用测试构造的名次，因为浏览器无法运行服务器。CI 运行这些测试，并为 Linux 桌面和 WebAssembly 构建生成的项目。

## 公开发布之前

榜单信任客户端：任何持有游客令牌的人都能提交任意分数。请在你控制的服务器上校验分数，并把榜单设为 `validation: signed`，让它们只接受带有该服务器证明的分数。把服务器放在终止 HTTPS 的反向代理后面，把 `server/` 下两个文件中的 `allowedOrigins` 换成网页版所在的源，并备份数据目录。

## 尚未包含的内容

还没有好友榜、赛季、奖励、显示名称、从游客升级账号，也还没有该模板的试玩基线。
