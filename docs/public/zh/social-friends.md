---
title: 社交好友与屏蔽
description: 好友请求和屏蔽。
group: 联机与在线服务
order: 145
---

`social.Service`、`social.Store`（`MemoryStore`、`sqlitestore`、`pgstore`）和 `social.Graph` 将邀请、互为好友和屏蔽关系建模为每对账号两条在单事务内原子更新的边，提供游标分页、YAML 配置、确定性好友码、平台身份导入、通知回调、`/v1/friends` HTTP 路由以及排行榜服务端好友查询（`selfhost.Options.Friends`）。屏蔽归发起屏蔽的账号所有：被屏蔽的账号调用 `Unblock` 无法解除，`RemoveFriend` 也不会删除屏蔽。调用、配置与路由见[社交](social.md#好友与屏蔽)。
