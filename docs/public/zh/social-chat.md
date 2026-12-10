---
title: 社交聊天
description: 私聊、队伍和群组消息，以及内容审核。
group: 联机与在线服务
order: 146
---

`social.Chat` 提供规范的房间、群组和私聊频道 ID、有大小上限的 JSON 消息、历史分页、发送者编辑/删除和发送前审核钩子。

`Chat.Join`、`Leave` 与 `Members` 维护确定性的在线成员快照。`HistoryBefore` 通过不包含给定消息 ID 的游标读取更早历史。设置 `Retention` 并调用 `Sweep` 可删除过期历史，`Now` 让测试中的历史和消息时间戳保持确定。聊天状态保护并发发送、历史读取和成员操作。群组频道只接受已加入该频道的账号发送的消息，私聊频道只接受其两个账号发送的消息；`Blocks`（例如 `Graph.Blocked`）在任一方屏蔽另一方时拒绝私聊。`Send` 和 `Edit` 拒绝超过 `MaxBytes` 或不是合法 JSON 的内容。SQL 持久化、举报、输入中/已读事件与传输适配器仍由服务层实现。
