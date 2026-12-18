---
title: records
description: 由服务器校验的 JSON 记录，支持版本和事务。
group: 联机与在线服务
order: 139
---

`github.com/nsgo-dev/nsgo-game/pkg/online/records` 提供服务端权威 JSON 记录边界。记录由所有者、集合和键组成，携带单调递增版本，并可在一次 compare-and-set 事务中应用。记录的 `Read` 权限决定谁可以 `Get` 和 `List` 它：`Private` 记录只有服务端代码（读取者为 `records.Server`）可以读取，`OwnerRead` 记录其所有者也可读取，`PublicRead` 记录任何人都可读取。`Apply` 属于服务端代码，不检查 `Write`；面向玩家的服务需在应用玩家的写入前自行检查。

`Store.Apply` 会在修改任何记录前校验所有期望版本。`Expected: 0` 要求记录不存在，正数期望版本执行条件更新，`AnyVersion`（-1）匹配任何已存储的状态。冲突返回 `ErrChanged`，整个事务保持不变。同一事务中重复出现同一条记录，或记录缺少所有者、集合或键、值不是合法 JSON、期望版本小于 -1 时，事务以 `ErrInvalid` 被拒绝。内存核心供持久化 SQLite/Postgres 适配器以及钱包和比赛结果事务使用。

由服务端代码校验的状态（例如经济、进度或比赛结果）使用 records；服务端从不读取的私有、不透明客户端状态放在[云存档](cloudsave.md)中。
