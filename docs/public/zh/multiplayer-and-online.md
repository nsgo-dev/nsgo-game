---
title: 联机与在线服务
description: 连接玩家，运行服务器，并加入账号、云存档和排行榜。
group: 联机与在线服务
order: 127
---

从已经能联机的模板开始，再修改其中的游戏：

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template coop2d mygame
```

| 模板 | 如何保持玩家同步 |
| --- | --- |
| [coop2d](template-coop2d.md) | 由服务器裁决，玩家凭房间码加入 |
| [versus2d](template-versus2d.md) | 两名玩家之间回滚 |
| [league2d](template-league2d.md) | 没有实时对局，共享账号和排行榜 |

## 只加入需要的服务

| 你想要 | 使用 |
| --- | --- |
| 让玩家进入同一局 | [netplay](netplay.md) |
| 在服务器上运行对局，支持房间和匹配 | [gameserver](gameserver.md) |
| 发现局域网中的游戏 | [lan](lan.md) |
| 登录 | [accounts](accounts.md) |
| 在各设备间同步进度 | [cloudsave](cloudsave.md) |
| 高分榜 | [leaderboard](leaderboard.md)，或用 [leaderboard/selfhost](leaderboard-selfhost.md) 自建 |
| 内购、广告、公告和崩溃报告 | [liveops](liveops.md) |

这些服务都是由你自己运行的 Go 代码。[backend](backend.md) 用一个程序提供全部服务，[部署后端服务](backend-deploy.md)介绍如何投入生产。

## 接着阅读

| 指南 | 内容 |
| --- | --- |
| [netplay](netplay.md) | 通过 WebSocket 或 UDP 连接玩家，支持锁步、回滚或服务器权威。 |
| [netplay/wire](netplay-wire.md) | 用 YAML 描述网络消息并生成 Go 代码。 |
| [实时语音（voice）](voice.md) | 纯 Go 实时 VoIP：VAD、IMA-ADPCM、自适应抖动缓冲与丢包隐藏、频道中继与 2D/3D 空间化播放。 |
| [局域网发现（lan）](lan.md) | 不用输入地址，就能发现并加入同一网络中的游戏。 |
| [端口映射 (portmap)](portmap.md) | 在玩家的路由器上打开端口，以便开房。 |
| [wsclient](wsclient.md) | 连接并非由本引擎编写的 WebSocket 服务器。 |
| [httpfetch](httpfetch.md) | 调用服务器的 HTTP API，Web 构建不带 `net/http`。 |
| [gameserver](gameserver.md) | 在无窗口的服务器上运行游戏模拟，支持房间和匹配。 |
| [backend](backend.md) | 用一个处理器提供账号、存档、排行榜和你自己的接口。 |
| [部署后端服务](backend-deploy.md) | 用 Postgres、备份和监控把服务部署到生产环境。 |
| [accounts](accounts.md) | 在自己的服务器上提供可升级为邮箱或其他登录方式的游客账号。 |
| [cloudsave](cloudsave.md) | 在自己的服务器上保存存档槽，并解决设备间的冲突。 |
| [economy](economy.md) | 由服务器裁决的货币、道具、商店和购买。 |
| [records](records.md) | 由服务器校验的 JSON 记录，支持版本和事务。 |
| [leaderboard](leaderboard.md) | 在 Game Center、Play Games、Steam 或自己的服务器上提交和展示分数。 |
| [leaderboard/selfhost](leaderboard-selfhost.md) | 运行自己的排行榜，支持签名分数和周期。 |
| [成就](achievements.md) | 只定义一次成就，就能在各平台服务上解锁。 |
| [presence](presence.md) | 在 Steam 和 Discord 上显示玩家正在做什么。 |
| [社交](social.md) | 在自己的服务器上提供好友、队伍、聊天和通知。 |
| [社交好友与屏蔽](social-friends.md) | 好友请求和屏蔽。 |
| [社交聊天](social-chat.md) | 私聊、队伍和群组消息，以及内容审核。 |
| [线上运营（Live operations）](liveops.md) | 崩溃报告、数据分析、内购、广告、远程配置和活动。 |
| [admin](admin.md) | 各项服务的运营控制台，带角色和审计日志。 |
