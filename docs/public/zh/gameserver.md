---
title: gameserver
description: 在无窗口的服务器上运行游戏模拟，支持房间和匹配。
group: 联机与在线服务
order: 133
---

`github.com/nsgo-dev/nsgo-game/pkg/online/gameserver` 在普通 Go 进程中以固定步长运行游戏更新，不需要 NSGo 应用、窗口、[`core.Scope`](loop.md) 或 cgo。

游戏传给 [`gameloop.Loop`](loop.md) 的 `Update` 函数在服务器上原样运行：两边都用相同的固定 `1/Rate` 步长，所以专用服务器与客户端共享同一套模拟。

## server.yaml

`dedicatedserver init -config server.yaml` 写出默认配置，`dedicatedserver serve -config server.yaml` 启动它写明的监听器、对局和健康检查端点。`gameserver.ParseConfig` 读取该文件，`Config.Marshal` 写回，`DefaultConfig` 返回 `init` 写出的内容，`Config.Validate` 校验每个值。文件是严格的：未知字段、第二个 YAML 文档和不是 1 的版本都会被拒绝，返回指明字段的 `*loaderr.Error`；时长写成 `15s` 这样的字符串。

| 键 | 默认值 | 含义 |
| --- | --- | --- |
| `listen.websocket.addr` | `:8443` | WebSocket 监听器的 host:port。 |
| `listen.websocket.origins` | 无 | 允许升级握手的浏览器 Origin，例如 `https://play.example.com`。只有 TLS 监听器会按 Origin 过滤，因此写它必须同时配置 `tls`。 |
| `listen.udp.addr` | `:8444` | 普通 UDP 监听器的 host:port。至少要设置一个监听器。 |
| `tls.certFile`、`tls.keyFile` | 无 | 服务器自己的证书和私钥，让 HTTPS 页面的浏览器直接连 `wss://`，不必前置反向代理。要么两者都写，要么都不写。 |
| `auth.gracePeriod` | `15s` | 掉线的对端保留 ID 和会话的时长。 |
| `auth.idleTimeout` | `10s` | 对端静默多久后算作掉线。 |
| `auth.maxPeers` | `1024` | 同时保留的会话上限，宽限期内的对端也计入。 |
| `limits.policy` | `disconnect` | 超过限制时守卫的动作：`throttle`、`drop` 或 `disconnect`。 |
| `limits.packetsPerSecond`、`limits.bytesPerSecond` | `120`、`65536` | 每个对端的持续速率；0 表示不限制该项。 |
| `limits.burstPackets`、`limits.burstBytes` | 无 | 在持续速率之上的短时突发，省略时取一秒的速率。 |
| `limits.maxMessageSize` | `4096` | 单条消息的最大字节数。 |
| `limits.maxPendingReliable` | 无 | 每个对端已预留但未释放的可靠字节。 |
| `rooms.defaultCapacity` | `4` | `serve` 新开房间的座位数。 |
| `rooms.emptyTimeout` | `2m0s` | 空房间关闭前保留的时长。 |
| `rooms.maxRooms`、`rooms.maxMembers` | 无 | 整个进程的房间与成员上限；0 表示关闭该上限。 |
| `match.rate` | `60` | `serve` 运行的对局每秒步数。 |
| `health.addr` | `:9090` | `/healthz`、`/readyz` 和 `/metrics` 端点；留空则不提供服务。 |

文件里只有地址和文件路径，没有凭据：客户端由代码里的 `netplay.Auth.Verify` 准入，而不是靠 `server.yaml` 里的密钥。示例的 serve 循环把每个对端放进房间、执行每对端限流、把通过检查的包在房间内转发，并暴露健康检查；真实服务器把这个转发换成自己的包处理。

## Runner

```go
r := &gameserver.Runner{
	Matches: []*gameserver.Match{
		{Name: "match-1", Rate: 60, Update: update},
		{Name: "match-2", Rate: 30, Update: update},
	},
	OnOverrun: func(m *gameserver.Match, lag time.Duration, missed int) {
		log.Printf("%s 超时 %v（错过 %d tick）", m.Name, lag, missed)
	},
}
if err := r.Run(ctx); err != nil { ... }
```

`Runner.Run` 会阻塞到 context 取消，然后等待每场比赛当前 tick 完成并调用其 `OnStop` 后返回。每场比赛在自己的 goroutine 上按各自速率运行。

## 每个房间跑一局比赛的 Host

`Host` 是房间制游戏唯一需要的入口：它按服务器要求的顺序排空传输层、执行守卫、把通过检查的包投递到发送者所在房间，并为每个处于运行状态的房间启动和停止一局比赛，游戏不必再自己安排 `NextEvent`、`Recv`、`Guard.Check`、`Room.Deliver` 和 `Runner.Start` 的调用顺序。

```go
h := &gameserver.Host{
	Transport:   ws,                       // *netplay.WebSocketServer 或 *netplay.UDPServer
	Guard:       guard,
	Rooms:       rooms,
	Runner:      runner,
	NewMatch:    func(room *gameserver.Room) *gameserver.Match { return newMatch(room) },
	IdleTimeout: 2 * time.Minute,
}
if err := h.Run(ctx); err != nil { ... }
```

每次 `Step`（默认 5ms）按这个顺序执行：

1. `Transport.NextEvent`：`PeerLeft` 或 `PeerDropped` 会让该对端退出所有房间并重置它的守卫状态，随后若设置了 `OnEvent` 则把该事件交给回调。
2. `Transport.Recv`：每个包都经 `Guard.Check`；`GuardDisconnect` 会踢掉对端、让它退出房间并重置守卫状态，被限流丢弃的包直接跳过。
3. 包经 `Room.Deliver` 进入发送者所在房间；设置了 `Route` 时由它决定去向。
4. 按先进先出顺序执行通过 `Host.Do` 与 `Host.Call` 排队的回调（每次排空最多 64 个），随后若设置了 `OnDrain` 则调用它。
5. `Rooms.Tick` 关闭空房间，`Host` 记录本次排空时间戳（`LastDrain`），然后检查每个房间的生命周期。

使用 `Host.Do(fn)`（非阻塞，容量受 `QueueSize` 限制，默认 1024；队满返回 `ErrHostQueueFull`，已停止返回 `ErrHostStopped`）或 `Host.Call(ctx, fn)` 在 Host goroutine 上运行游戏代码，使其与成员清理严格串行化。由于同一轮排空中的断线清理（`PeerLeft`、`PeerDropped` 与 `GuardDisconnect`）先于排队回调执行，跨房间转移（例如把队伍从大厅转入副本房间）不会把刚掉线的对端重新加回房间变成幽灵成员。不要在 Host 回调内部调用 `Host.Call`，也不要在 `Host` 可能正在停止的对局回调中用永不取消的 context 调用它。

要检测卡死的 Host 循环而不必包装传输层，可读取 `Host.LastDrain()` 或 `Host.Alive(maxAge)`（`maxAge <= 0` 时默认取 `DefaultHostLivenessTimeout` 即 5s 与 `3*Step` 中的较大值），或用 `WithHostReadiness(host, maxAge)` / `Health.AddHostReadiness` 接入 `/readyz`。设置了 `Runner.Health` 时，`Host.Run` 会自动以 `Host.Name`（未命名时为 `host_<index>`）导出 `nsgo_server_host_*` 指标。

进入 `RoomRunning` 的房间会在有界 worker 池中、脱离 `Host` 的收包路由 goroutine 构建 `NewMatch(room)`，完成后通过 `Runner.Start` 启动比赛，因此耗时的世界构建不会阻塞包路由或其他房间。`NewMatch` 可能会为不同房间并发调用；构建期间到达该房间的包会继续暂存在房间收件箱中等待比赛启动；若房间在构建完成前结束、关闭或进入新轮次，构建结果会被丢弃；`NewMatch` 中的 panic 会经由 `Runner.OnPanic` 恢复处理。离开 `RoomRunning`、已关闭、或超过 `IdleTimeout` 没有成员的房间会停止它的比赛；一个房间不会同时跑两局，`Host.Run` 返回时会等待正在进行的比赛构建完成并停止所有已托管的比赛。`Host` 会等待异步的 `Runner.Run` 初始化完成后再启动房间比赛，因此第一次生命周期检查不会因 `Runner.Start` 在运行前是空操作而丢失比赛。`Route` 可以返回另一个房间以把包跨房间转发（大厅把新加入的对端转进房间时就是这样），返回 nil 则丢弃。

`Runner` 同时新增了 `Start`，可以在 `Run` 运行期间加入比赛：它返回的停止函数只结束那一局并等待当前 tick 完成，在 `Run` 之前或返回之后调用它不做任何事。`Runner.Run` 不再拒绝空的 `Matches`，因为 Host 可能在运行期间才启动全部比赛。

### 联机示例（`examples/netarena`）

[`examples/netarena`](../../../examples/netarena/README.zh.md) 通过 `gameserver.Host` 与 `netplay` 串联起完整的客户端和专用服务器：

- `arena/` 包含不依赖 NSGo 的模拟、线协议、客户端会话、`LoopbackServerTransport`，以及基于 `Host`、`Rooms`、`Runner` 和 `Guard` 的 `Server`。
- `cmd/server/` 启动专用服务器，支持 WebSocket（`netplay.ListenWebSocket`）和/或 UDP（`netplay.ListenUDPServer`），每个传输各自运行一个 `Host`。
- 根包是可运行的 NSGo 客户端：传入 `-ws ws://127.0.0.1:8443` 连接专用服务器，留空时直接运行嵌入式 loopback `Host`。

```sh
# 专用服务器
cd examples/netarena && go run ./cmd/server -ws :8443 -udp :8444

# 客户端（省略 -- -ws ... 时连接嵌入式 loopback Host）
cd examples/netarena && go tool nsgo dev -- -ws ws://127.0.0.1:8443

# Loopback、真实 WebSocket、真实 UDP、16 客户端多房间负载与无头客户端测试
cd examples/netarena && go tool nsgo test ./...
```

## 异步任务

对于需要回报比赛状态的阻塞工作，请使用 `gameserver.Go`。函数在 worker goroutine 上运行，回调在比赛 goroutine 上、下一次 `Update` 之前运行，因此回调可以安全地修改比赛状态。worker 的 panic 会恢复为 `*gameserver.PanicError`。

```go
gameserver.Go(match,
	func(ctx context.Context) (PlayerRecord, error) {
		return loadRecord(ctx, playerID)
	},
	func(record PlayerRecord, err error) {
		if err == nil { match.Apply(record) }
	})
```

`match.Serial(key)` 返回按提交顺序运行的队列，适合同一玩家的写入。每场比赛的 `MaxPending` 限制接收中的任务数，默认值为 256；被拒绝的任务会立即以 `gameserver.ErrBusy` 调用回调。停止时，`Runner` 停止接收新任务，最多等待 `PendingTimeout`（为零时五秒），然后在 `OnStop` 前以 `context.DeadlineExceeded` 调用仍未完成任务的回调。

## 持久世界自动存档

使用 `gameserver.Autosave` 定期或在关闭时保存长期运行的世界（生存地图、共享城镇或沙盒），而不会因磁盘或数据库 I/O 阻塞 `Match.Update`：

```go
as := &gameserver.Autosave{
	Every: 30 * time.Second,
	Store: gameserver.FileStore("world-data"),
	Snapshot: func(key string) ([]byte, error) {
		return encodeWorldYAML(key) // YAML 或 JSON 文本，绝不使用 gob
	},
	OnError: func(key string, err error) {
		log.Printf("autosave %s failed: %v", key, err)
	},
}
as.Attach(match)

// 在 match.Update 中，当区块或世界键发生变化时：
as.MarkDirty("overworld.yaml")

// 在 match.OnStop（或优雅排空）中：
ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
if err := as.Flush(ctx); err != nil {
	log.Printf("final autosave flush: %v", err)
}
```

- `MarkDirty(key)` 开销极低，会合并同一键的重复标记。每经过 `Every` 间隔（为零时使用 `DefaultAutosaveInterval`，即 30 秒），`Runner` 在比赛 goroutine 的 tick 间隙调用 `Snapshot(key)` 以获取一致的模拟状态，随后将编码后的字节副本交给后台写入 goroutine，确保 `Update` 不会等待磁盘。
- 队列中同一键的较新快照会覆盖尚未写入的旧快照；写入失败时会通过 `OnError` 上报、保持该键为脏状态并按指数退避重试，确保始终以最新快照为准。
- `FlushKey(key)` 在调用 goroutine 上同步对 `key` 取快照、清除其脏标记、将克隆后的字节交给后台写入器而不阻塞在 I/O 上，并返回一个带缓冲的 `<-chan error` 用于接收落盘结果。可在 `Match.Update` 中玩家登出或跨房转移、移除本地状态前调用；`FlushKey` 失败时会通过返回的 channel 与 `OnError` 上报，且不会重新将该键标脏。
- `Flush(ctx)` 会立即快照所有脏键（忽略 `Every` 和退避计时）并等待这些写入及该 `Autosave` 的所有在途写入完成，或直到 `ctx` 结束。比赛仍在推进时，`Flush` 在比赛 goroutine 的 tick 间隙完成快照；比赛停止后（例如在 `OnStop` 中）直接快照。请勿在 `Update` 内部调用 `Flush`，请改用 `FlushKey`。
- `gameserver.NewSaveQueue(store)` 用共享的回写队列包装任意 `Store`，它本身实现 `Store`，可直接赋给多场比赛的 `Autosave.Store` 并供离线写入方共用。同一键的写入严格串行且保序（绝不并发或乱序），`Load` 与 `Read` 会优先返回待写或在途快照再回退到 `Store.Read`（读己之写），`Enqueue` 异步入队并返回 `<-chan error`，`Write` 入队并等待完成，`FlushKey`/`Flush` 等待队列写入完成。`Autosave.Load` 同样会透读自身队列或共享 `SaveQueue`。
- `gameserver.FileStore(dir)` 将每个键以纯文本 YAML 或 JSON 写入 `dir`，与 [`save.FileBackend`](save.md#原子写入与备份恢复) 共用不依赖 NSGo 的原子临时文件暂存、`<key>.bak` 备份轮换、目录同步与陈旧 `.save-*.tmp` 清理逻辑，避免专用服务器引入 NSGo 依赖。`Write` 会拒绝空内容、二进制（如 `encoding/gob`）或语法无效的 YAML/JSON 且不触动已有文件；主文件缺失或损坏时，`Read` 会自动回退读取 `<key>.bak`。
- CI 守护不引入任何 NSGo 依赖的无头模拟与玩法包包括 `pkg/world3d`、`pkg/physics3d`、`pkg/quality/qualitylevel`、`pkg/stats`、`pkg/inventory`、`pkg/ability`、`pkg/save/savepart`、`pkg/datatable`、`pkg/spatial/index`、`pkg/cues`、`pkg/jsonschema`、`pkg/expr`、`pkg/loot` 与 `pkg/rpgdata`。公开 API 直接使用 NSGo 类型的稳定包（`pkg/save`、`pkg/math2d`、`pkg/physics`、`pkg/tilemap`）为保持兼容性维持原签名；服务端代码应改为导入对应的无 NSGo 依赖包（`pkg/save/savepart`、`pkg/spatial/index`、`pkg/math3d`、`pkg/physics3d`、`pkg/world3d`）。`pkg/flow`、`pkg/dialogue`、`pkg/quest` 与 `pkg/battle` 在 `flow` 与 `dialogue` 已弃用的 `SavePart` 方法移除前仍会经由它们链接 NSGo；请改用 `Part`，移除后代码无需再改。

## Tick 与超时

每步为 `1/Rate` 秒（`Rate` 为 0 或负数时按 60 Hz）。`Runner` 按固定截止时间调度每次 tick（`next += step`），因此 `Update` 自身的耗时和轻微的定时器抖动会从当步余量中扣除，而不会拖慢 tick 速率。当更新结束时已超过下一次 tick 的截止时间，`Runner` 调用 `OnOverrun` 报告延迟时间与错过的整步数（至少为 1）。错过的 tick **不会**补跑：截止时间会重置为慢更新返回时刻之后的一步，所以更新变慢会拖慢比赛，而不是爆发式补帧。

## 停止

在收到 `SIGTERM`/`SIGINT` 时使用 `gameserver.Drain`，让服务器按固定且有界的顺序退出，而不是在对局中途直接切断：

```go
drain := &gameserver.Drain{
	Health:     health,                                // 第 1 步让 /readyz 返回 503
	Transports: []gameserver.DrainTransport{ws, udp},  // 以 "draining" 拒绝新握手
	Rooms:      rooms,                                 // 等待所有房间结束或变空
	Deadline:   30 * time.Second,                      // 整段排空的期限；零值默认 30s
	Notice:     func(remaining time.Duration) { notifyRestart(remaining) },
	OnStep: func(step gameserver.DrainStep, took time.Duration, err error) {
		log.Printf("drain %s (%v): %v", step, took, err)
	},
}
err := drain.Run(drainCtx, func() {
	cancelRunner()
	<-runnerDone
})
```

`Drain.Run` 按顺序执行七个步骤，并把每一步的耗时与错误报告给 `OnStep`：

1. `DrainStepNotReady`：调用 `Health.SetDraining(true)`，让 `/readyz` 立即返回 `503`（即使 `Health.Ready` 为 nil 或返回 true），同时保持 `/healthz` 返回 `200`。
2. `DrainStepRefuseSessions`：对每个传输（`*netplay.WebSocketServer`、`*netplay.UDPServer`）调用 `SetDraining("draining", remaining)`。新握手会收到 `netplay.RejectMaintenance`、原因 `"draining"` 以及 `RetryAfter`；已连接的对端继续对局，宽限期内掉线的对端仍可恢复会话。
3. `DrainStepNotice`：调用 `Notice(remaining)`，让游戏在等待房间结束前向已连接的对端广播停服通知（如果 `drainCtx` 已取消则跳过）。
4. `DrainStepWaitRooms`：等待 `Rooms` 中每个房间都已变空或进入 `RoomEnded`，或者从 `Run` 开始经过了 `Deadline`（零值使用 `DefaultDrainDeadline`，即 30s），或者 `drainCtx` 被取消。
5. `DrainStepCancelRunner`：调用 `cancelRunner`。将取消 runner 的 context 与等待 `Runner.Run` 返回包在一起，可确保当前 tick、待完成的异步任务（`Match.PendingTimeout`）以及每场比赛的 `OnStop` 都在踢出对端之前完成。
6. `DrainStepKickPeers`：对每个传输上仍在线的对端以原因 `"shutdown"` 调用 `Kick`（对并发离开的对端忽略 `netplay.ErrUnknownPeer`）。
7. `DrainStepCloseTransports`：关闭所有传输（在关闭监听器前冲刷已排队的帧和 WebSocket 踢出关闭帧）。

即使第 4 步到达 `Deadline`（`context.DeadlineExceeded`）或 `drainCtx` 被取消（`context.Canceled`），第 5 到第 7 步也一定会执行，确保 `OnStop` 完成落盘且不泄漏 socket。把第二次 `SIGTERM`/`SIGINT` 接到取消 `drainCtx`，运维人员就能跳过房间等待，直接取消 runner、踢出剩余对端并关闭传输。`examples/dedicatedserver` 已按这种双信号模式接线。

某场比赛的 `Update` 发生 panic 不会拖垮整个进程。runner 会恢复它，通过 `OnPanic` 上报，并且——在默认的 `StopMatch` 动作下——只结束这一场比赛：它不再 tick（状态可能只更新了一半），其 `OnStop` 执行一次，其余比赛继续运行。若返回 `Crash`，则停止所有比赛、执行每个 `OnStop`，待它们全部返回后由 `Run` 重新抛出 panic。`OnStop` 内部的 panic 同样被恢复并上报，此时 `Tick` 为 0。

```go
r := &gameserver.Runner{
	Matches: matches,
	OnPanic: func(p gameserver.Panic) gameserver.PanicAction {
		save(p.Report()) // crashreport.CrashReport：与客户端一致的崩溃报告结构
		return server.StopMatch
	},
}
```

`Panic` 携带所属比赛、recover 到的值、goroutine 栈、从 1 开始的 tick 序号和时间。`Panic.Report()` 构造 [`crashreport.CrashReport`](liveops.md#崩溃报告)，使服务端的 panic 文件与客户端的崩溃文件共用同一套 JSON 结构。

可运行示例位于 `examples/dedicatedserver`：

```sh
go build ./examples/dedicatedserver
```

它用普通 Go 工具链构建，不需要 NSGo 运行时。

## 数据表

服务器可用不依赖 NSGo 的 [`pkg/datatable`](datatable.md) 加载物品、敌人等数据表。只有一张表时，在比赛开始时取得 [`Table.View`](datatable.md#不可变视图)。有多张表时，注册并加载 [`datatable.Set`](datatable.md#成组重载数据表)，然后赋给 `Runner.Data`。开始推进比赛前，运行器会为尚未设置 `Match.Data` 的比赛取得最新快照。重放比赛时，也可以在 `Match.Data` 中指定先前的快照。

从 `Match.Data` 读取行，并把 `Match.Data.Version()` 与游戏的重放或结果一起记录。重载成功后，通过 `Runner.Start` 加入的比赛（例如 `Host` 为房间启动的比赛）会固定新的版本，正在运行的比赛仍保留各自已固定的数据。


## 匹配

`Matchmaker` 按模式和地区排队 `Ticket`，按 `RoomSize` 人组成房间：

```go
mm := gameserver.NewMatchmaker(4)
mm.BaseWindow = 100       // 入队时允许的评分差
mm.WindowGrowthPerSecond = 10
mm.MaxWindow = 400
mm.Enqueue(gameserver.Ticket{ID: 7, Mode: "coop", Region: "eu", Rating: 1200, Party: []string{"ada", "lin"}})
rooms := mm.Match()       // []gameserver.Matchup，含 TicketIDs 与 Players
```

同票队伍整体入房，不会被拆分。默认规则从等待最久的票开始补房：候选票与房内最老票的评分差必须同时落在**双方**当前窗口内——`BaseWindow + WindowGrowthPerSecond * 等待秒数`，并由 `MaxWindow` 封顶。匹配不会超出较新票的窗口；老票窗口随时间扩大后可以匹配后来的玩家。`Cancel(id)` 只移除该票，不影响其他等待者；`Waiting` 按等待时间从旧到新列出队列。设置 `TicketTTL` 可为新票增加截止时间。`Expire` 按确定性顺序移除过期票，`Match` 也会跳过过期票。将 `Teams` 设为大于一的值可在保持队伍完整的同时拆分房间，结果放在 `Matchup.Teams` 中，按队伍大小、评分和票 ID 确定。`Enqueue` 会拒绝大于一支队伍的队伍票，以及不能整除 `RoomSize` 的 `Teams`；默认规则只加入各队仍容得下的队伍；自定义 `Rule` 返回的房间如果无法在保持每个队伍完整的前提下拆分，就不会成局，其中的票继续排队。

可设置 `Rule` 替换匹配函数；它收到同一模式/地区的一组票、房间大小和 `window` 函数，返回若干 `Matchup`；matchmaker 会移除各房间列出的票。

### Ticket 属性与人数边界

`gameserver.Ticket` 接受复制保存的字符串和数值属性，以及类型化的 `Query`。`Must` 与 `MustNot` 条件须在一场匹配内任意两张票据之间双向成立，`Should` 条件可由队列规则用于确定性评分。数值条件使用闭区间 `NumericRange`，可用于 `Numbers["ping.eu"]` 这样的延迟属性。

`MinCount`、`MaxCount` 和 `CountMultiple` 允许队列在较少玩家时开局，并且只形成保持队伍完整的合法人数。零值保持之前严格使用 `RoomSize` 的行为。Matchmaker 的入队、取消、列表和匹配操作支持并发调用。

### 队伍

不必在每次排队前手动拼装 `Ticket.Party`，只需把 `Matchmaker` 接入 [`social.PartyService`](social.md#队伍)（`PartyOptions{Matchmaker: mm, Realtime: rt}`）。队长调用 `Queue` 会为当前全部成员与 `QueueProperties` 生成一张 `Ticket`，排队期间拒绝重复排队，成员变动或断线超时时自动取消待匹配票据，并在匹配完成时通过 `DeliverMatch` 将匹配结果或签名座位预留推送给每位成员，同时保留队伍以便赛后继续一起排队。

### 匹配补位

调用 `Matchmaker.EnqueueBackfill(BackfillRequest{...})` 可将进行中对局的空余席位与常规排队队列一起托管，调用 `MatchBackfill()` 按补位请求等待先后把兼容的排队票据填入空位。补位严格遵守模式/地区一致、双向随时间扩大的评分窗口（`BaseWindow` + `WindowGrowthPerSecond`，受 `MaxWindow` 封顶）、双向 `Query` 过滤（`Must`、`MustNot`、`Should`）、队伍整体入房，以及配置 `BackfillRequest.Teams` 时的分队容量上限与人数/评分均衡。已匹配的票据会原子地从队列移除，避免后续补位或 `Match()` 重复分配，空位归零（`RemainingSeats == 0`）后补位请求自动移除。可通过 `CancelBackfill`、`WaitingBackfill`、`BackfillLen` 和 `ExpireBackfill` 管理待补位请求。

### Elo 与 Glicko-2 评分

`gameserver` 提供可与 `ResultsBackend` 搭配使用的纯 Go 评分工具：Elo 系列函数 `EloExpectedScore`、`UpdateElo`、`UpdateEloSeries`、`UpdateEloTeams` 和 `UpdateEloMultiplayer`，以及实现 Mark Glickman 规范与有界 Illinois 求根法的 `DefaultGlicko2` / `UpdateGlicko2`（`Glicko2Rating`、`Glicko2Match`、`Glicko2Config`）。非有限数值、超出 `[0, 1]` 的得分及非法参数统一返回 `ErrInvalidRating`。

## 房间

`Rooms` 把 peer 分成相互独立的房间，每场比赛有独立生命周期与各自的收件箱。`JoinOrCreate(capacity, peer)` 会把 peer 加入编号最低、没有密码且有空位的公开等待房间，没有可用房间时创建新房间。并发调用会串行执行选择与入场，如果选择后房间已满则重试。它不区分房间 mode；配置了 `Rooms.Modes` 的服务器使用下文的 `QuickJoin`。`Rooms.RoomOf(peer)` 返回 peer 所在的房间（同时在多个房间时取编号最低者），它读取由加入、认领、离开和关闭维护的索引；`Host` 对每个包都用它查找房间。

```go
rs := gameserver.NewRooms()
rs.EmptyTimeout = 30 * time.Second
rs.Snapshot = func(r *gameserver.Room) []byte { return encodeWorldState(r) }
room, _ := rs.Create(4, true)             // 容量 4，私有并带房间码
join, _ := rs.JoinCode(room.Code(), peer) // 或 rs.Join(room.ID(), peer)
room.Start()                              // epoch 1, tick 0
room.Advance()                            // 运行中 tick 加一
room.End()
room.Start()                              // epoch 2, tick 0：新一场比赛
rs.Leave(room.ID(), peer)
rs.Tick()                                 // 关闭空置超过 EmptyTimeout 的房间
```

调用 `room.StartWithData(set.Current())` 可将数据表固定到房间中的比赛。用 `room.MatchData()` 一次取得 epoch 和快照，把快照赋给 `Match.Data`，并在回放或比赛结果中同时记录 epoch 和数据版本。房间在比赛结束后保留这两个值，直到下一场比赛开始。

- 房间的 `Deliver`/`Recv` 只接受和暴露本房间成员的包，所以两个房间互不可见。
- 对运行中房间 `Join` 会调用 `Snapshot`，连同当前 epoch 与 tick 返回；加入者先应用完整状态，再处理增量。
- `End` 后 `Start` 会推进 epoch 并清零 tick，客户端无需等待计数器越过旧值即可丢弃上一场比赛的 tick 状态。
- 私有房间的 `Code` 可由 `JoinCode` 使用；满员返回 `ErrRoomFull`，未知房间码返回 `ErrRoomNotFound`。
- 空房间（无论是从未有人加入，还是最后一个成员已经离开）会在空置满 `EmptyTimeout`（或设置了单房 `RoomOptions.EmptyTimeout` 时按该值，零或负数在下次 `Tick` 时关闭）后于 `Tick` 运行时关闭，并释放其 ID 与私有房间码。
- `Rooms.Close(id, reason)` 不等待 `EmptyTimeout` 立即关闭单个房间，按加入顺序以 `reason` 移除所有剩余成员（通知 `MatchHandler.Left` 并释放准入计数），释放其 ID 与私有房间码，唤醒 `Drain` 等状态等待者，并让 `Host` 在下一次生命周期检查时停止其对局。
- 设置 `RoomOptions.SpectatorCapacity`（及可选全局上限 `Capacity.MaxSpectators`）后，只读观战者可通过 `Rooms.JoinSpectator`、`JoinSpectatorPassword` 或 `JoinSpectatorCode` 加入，不占用玩家 `Capacity` 或 `Capacity.MaxMembers`。通过 `Room.Spectators()`、`SpectatorCount()`、`IsSpectator(peer)` 和 `BroadcastSpectators` 管理与广播观战者；`Room.Deliver` 会以 `ErrSpectatorReadOnly` 拒绝观战者发包（计入 `SpectatorDroppedPackets()`），`SetReady`/`SetSetting`/`StartBy` 均拒绝观战者，且 `LeaveSpectator`、统一 `Leave`、`Close` 与 `Tick` 会在断线或关房时自动清理观战席位。

每个房间的收件箱按成员设有上限，与传输层的收件箱一致，所以跟不上收包循环的比赛只占用固定的内存：

```go
rs.SetLimits(gameserver.RoomLimits{PerPeer: 256, Warning: 1024}) // 即默认值；对已打开和之后创建的房间都生效
if err := room.Deliver(peer, pkt); errors.Is(err, gameserver.ErrRoomInboxFull) {
	wsServer.Kick(peer, "room inbox full")
}
room.Drain(4, func(p netplay.Packet) { apply(p) }) // 每个成员最多 4 个，按加入顺序轮流
stats := room.InboxStats()                          // Queued、Dropped、Refused、Warnings、Backlog
```

- 每个成员的队列最多保存 `PerPeer` 个包（零使用 `DefaultRoomInboxPerPeer`，即 256；负数取消上限）。队列已满时到达的包会挤掉该成员最旧的不可靠包；队列里只剩可靠包时，到达的不可靠包被丢弃，到达的可靠包被 `ErrRoomInboxFull` 拒绝，收包循环应断开该 peer。一个成员刷包只会挤掉它自己的包。
- `Drain` 公平地读取每个成员：先取每个成员最旧的包，再取每个成员的下一个，每个成员最多取 budget 个，所以刷包的 peer 不会拖慢其他人。回调执行时不持有房间的锁。`Members` 按加入顺序返回 peer。
- 房间全部积压超过 `Warning` 时 `InboxStats().Warnings` 计一次，回落到一半（含）后才会再计（零使用 `DefaultRoomInboxWarning`，即 1024；负数关闭警告）。
- `End`、`Leave`（针对离开的成员）、`Close` 以及 `Tick` 关闭房间时，会丢弃仍在排队的包。
### 大厅
`Rooms.CreateWith(host, RoomOptions{...})` 打开带大厅的房间：显示名、可选密码、mode 或地图之类的初始设置，以及可选的单房 `EmptyTimeout` 覆盖。`Create(capacity, private)` 保持原有行为，打开没有名称、密码、设置和单房超时的房间。

```go
room, _ := rs.CreateWith(0, gameserver.RoomOptions{
	Capacity: 4,
	Name:     "周五晚场",
	Password: "secret",                    // 只保存加盐 scrypt 哈希，从不存明文
	Settings: map[string]string{"mode": "ctf"},
})
join, err := rs.JoinPassword(room.ID(), peer, "secret") // 否则 ErrPasswordRequired 或 ErrWrongPassword
ready, err := rs.Find(gameserver.RoomFilter{Mode: "ctf", NotFull: true}) // 私有房间需 IncludePrivate
```

- `Room.Host` 在创建时指定了 host 时就是它，否则是最早加入的成员。默认的 `HostOldest` 策略下，房主离开后房间交给加入顺序中的下一位，因此移交是确定性的；`HostServer` 让房主恒为 0，只允许服务器开局。
- `Room.SetReady(peer, ready)` 与 `Room.AllReady()` 要求除房主外的所有成员都就绪，且至少两人，因此是房主开局而不是自己标就绪。`Room.StartBy(peer)` 对非房主返回 `ErrNotHost`，对未全员就绪返回 `ErrNotReady`。
- `Room.SetSetting(by, key, value)` 仅限房主，并清除所有就绪标记，让成员按新规则重新就绪；写入相同的值不做任何改动。`Room.Settings` 返回副本。
- 设置密码的房间会让 `Join` 与 `JoinCode` 返回 `ErrPasswordRequired`；`JoinPassword` 以常量时间比较密码，匹配才放行。没有密码的房间忽略该参数。
- `Rooms.List` 与 `Find` 在原有字段之外报告名称、房主、就绪人数、是否设置密码与设置内容；`Find` 可按 mode、是否还有空位、是否等待中、是否包含私有房间过滤。
- `Rooms.LobbyEvents` 排空应当广播的就绪与房主变更。

`Rooms.QuickJoin(mode, peer)` 把对端放进 `mode` 下有免费座位且人最多的公开房间，所有房间都满时新开一间，因此先填满再开新房间；人最多者优先、ID 最小者破同，结果是确定性的。`Rooms.Modes` 配置每个 mode 的容量，以及 QuickJoin 是否可以把对端放进已经开始比赛的房间（此时对端会拿到该房间的 Snapshot）。并发调用是串行的，一波玩家会把已有房间填满，而不是各自开一间。未配置的 mode 返回 `ErrUnknownMode`，在 `Capacity.MaxRooms` 上限且没有空位时返回 `ErrNoCapacity`。
### 容量与负载削减

上面的房间容量和收件箱上限保护的是单场比赛。进程级负载削减同时限制房间数与成员数，并在 tick 超时过多或对局邮箱积压时把主机标记为繁忙，让新的对局与握手被快速拒绝并调度到其他主机，而不是拖慢所有正在运行的对局：

```go
runner := &gameserver.Runner{
	Matches: matches,
	LoadPolicy: gameserver.LoadPolicy{
		OverrunRatio: 0.05,             // Window 内超时比例超过 5% 判定繁忙（默认）
		Window:       10 * time.Second, // 统计 p50/p99 与超时比例的滑动窗口（默认）
		// ClearRatio 默认为 OverrunRatio/2（0.025）；Cooldown 默认为 Window/2（5s）。
	},
}

rs.SetLoad(gameserver.Capacity{
	MaxRooms:     200,
	MaxMembers:   800,
	OverrunRatio: 0.05,
	Window:       10 * time.Second,
}, runner.Load)
if _, err := rs.Create(4, false); errors.Is(err, gameserver.ErrServerBusy) {
	// 通知匹配服务把这场比赛放到另一台主机
}

auth := netplay.Auth{
	Verify:      gameserver.RefuseWhenBusy(runner.Busy, verifyToken),
	GracePeriod: 15 * time.Second,
}

health := gameserver.NewHealthWith(worldReady, metrics,
	gameserver.WithLoadReadiness(runner.Load, 5*time.Second),
)
```

- `Runner.Load()` 在 `LoadPolicy.Window`（默认 10s）滑动窗口内计算每个对局与整体的 tick `P50`、`P99` 与 `OverrunRatio`，检查每个活跃对局的邮箱积压状态（`Match.MailboxWarning`，默认为 `Match.Mailbox` 容量的四分之三并带半阈值滞回；负值关闭），并给出带滞回滤波的 `Busy` 标志（`Runner.Busy()`）。
- 在 runner 至少运行满一个 `Window` 后，若超时比例超过 `OverrunRatio`（默认 `0.05`，负值关闭超时判定），或者任意活跃对局的邮箱进入积压告警，`Busy` 立刻置为 true。为避免抖动，`Busy` 会保持到所有邮箱告警消除、超时比例降到 `ClearRatio`（默认 `OverrunRatio/2`）及以下、且健康状态连续维持 `Cooldown`（默认 `Window/2`，负值关闭冷却时间）之后才恢复为 false。
- `Rooms.SetLoad`（或带自定义 `busy func() bool` 的 `Rooms.SetCapacity`）在 `Create` 上强制 `MaxRooms`、在新成员加入上强制 `MaxMembers`（`MemberCount`），并在两者上检查繁忙/负载状态，超限时返回 `ErrServerBusy`。已在房间内的成员仍可通过 `Join` 恢复，`Leave` 与 `Tick` 行为不变，进行中的比赛可以正常结束。两个回调执行时都不持有任何 `Rooms` 或 `Room` 锁，可以安全调用 `List` 或 `MemberCount`。
- `gameserver.RefuseWhenBusy`、`RefuseHelloWhenBusy` 与 `RefuseIdentifyWhenBusy` 分别包装 `netplay.Auth.Verify`、`VerifyHello` 与 `Identify`，在繁忙时先于令牌校验以结构化错误 `*netplay.RejectError{Code: netplay.RejectServerFull, Reason: "busy"}` 快速拒绝新握手。宽限期内断线重连的对端在 `netplay` 中直接恢复会话，不经过 `Verify`，不会被拒绝。
- `gameserver.NewHealthWith` 搭配 `WithLoadReadiness(runner.Load, hold)`（或 `WithBusyReadiness` / `Health.SetBusyReadiness`）把 `!busy` 与 `/readyz` 做逻辑与，同时保持 `/healthz` 为 `200`：一旦繁忙，`/readyz` 立刻返回 `503`，直到繁忙状态连续保持 false 满 `hold`（零值默认 `DefaultReadyHold` 即 5s）才恢复 `200`。`WithLoadReadiness` 还会自动在 `/metrics` 上注册 `LoadCollector(runner.Load)`。
- 在 `AdminCommands` 中提供 `Load: runner.Load` 后，`rooms` 管理命令会在房间列表后附加 runner 的繁忙状态、超时比例、tick p50/p99 与各对局邮箱计数。

### 广播组

`Room.Broadcast` 把同一个 payload 发给房间当前的所有成员；`Group` 是有序的 peer 集合，用于其他需要收到同一条消息的对象，比如一支队伍或一场比赛的观众：

```go
failed := room.Broadcast(tx, netplay.ChannelReliableOrdered, msg, sender) // 除发送者外的所有人
var red gameserver.Group
red.Add(peer)                                                           // 已是成员时返回 false
failed = red.Broadcast(tx, netplay.ChannelUnreliable, state)
red.Remove(peer)                                                        // 收到 PeerLeft 时
```

- 两者都通过 `netplay.SendMany` 按加入顺序发送，并按同样的顺序返回发送失败的 peer，调用方可以只踢出或移除这些 peer；返回 nil 表示每次发送都被接受。
- `except` 跳过发送者等 peer。`Group.Add` 忽略 `PeerBroadcast` 和已在组内的 peer；`Group` 可以并发使用。
- `Group` 不会跟随传输层的成员变化：`NextEvent` 报告某个 peer 离开时，把它移除。

### Match 生命周期处理器

房间可以在接纳玩家前绑定 `gameserver.MatchHandler`。`JoinWithMeta` 在占用席位前调用 `JoinAttempt`，接纳后调用 `Joined`。返回 false 时房间保持不变，并返回处理器给出的原因。`LeaveWithReason` 通过 `Left` 报告主动退出、掉线、踢出或替换。`Room.Signal` 将复制后的消息交给处理器，`Room.Terminate` 在结束房间前调用 `Terminate(grace)`。`Room.SetLabel` 会替换复制到 `RoomInfo.Label` 的可搜索元数据。

旧的 `Join` 和 `Leave` 方法仍然有效，分别使用空元数据和 `quit` 原因。回调应快速返回，较长工作应通过服务器的 match mailbox 协调。

## 速率限制与输入校验

`Guard` 在包进入房间或模拟前执行每个 peer 的策略：

```go
g := gameserver.NewGuard(gameserver.Limits{
	PacketsPerSecond:   60,
	BytesPerSecond:     64 << 10,
	MaxMessageSize:     8 << 10,
	MaxPendingReliable: 256 << 10,
}, gameserver.LimitDisconnect)
g.Validate = func(peer netplay.PeerID, p netplay.Packet) error { return checkInput(p) }
action, err := g.Check(peer, packet)
if action == server.GuardDisconnect {
	_ = srv.Kick(peer, err.Error()) // 彻底结束传输层会话
}
```

- 包与字节使用令牌桶，可配 burst；`LimitThrottle`/`LimitDrop` 拒绝该包但保持连接，`LimitDisconnect` 之后拒绝该 peer（返回 `GuardDisconnect`）。`GuardDisconnect` 只翻转 guard 自己的标志，因此要配合 `WebSocketServer` 或 `UDPServer` 的 `Kick` 来彻底移除会话并告知客户端原因（见 [netplay 指南](netplay.md#连接握手与重连)）。
- `MaxMessageSize` 在缓冲前拒绝超大包；`ReserveReliable`/`ReleaseReliable` 限制待处理可靠字节。
- `Validate` 只对已通过的包运行；返回非 nil 错误时丢弃该包、返回 `ErrInvalidInput`、累加该 peer 的 `Violations`，且绝不会进入模拟。
- `Stats(peer)` 返回该 peer 的包数、字节数、丢弃数、违规数与待处理可靠字节；`Reset` 用于重连 peer。状态按 peer 隔离、检查 O(1)，不影响其他 peer 的 tick。

`Guard` 与传输无关：在收包循环调用 `Check`，按返回的 `GuardAction` 处理即可。

## 审计日志

`audit` 以 JSON Lines 追加记录服务器的管理与安全相关事件——踢人、会话顶替、运维命令、破坏性路由——每个 UTC 日一个文件：

```go
log, err := audit.Open(audit.Options{Dir: "audit", Retain: 30})
log.Log(audit.Record{Actor: "admin:ada", Action: "peer.kick", Subject: "peer:42", Data: map[string]any{"reason": "cheating"}})
// 停止时，在 runner 排空之后：
log.Close()
```

- 每行一条记录：`{"v":1,"time":"2026-11-28T09:15:02.500Z","actor":"admin:ada","action":"peer.kick","subject":"peer:42","data":{"reason":"cheating"}}`；模式由每行的 `v` 标记版本，见[文件格式](formats.md)。`Log` 会补全 `v`、当前 `time`，并把空的 `actor` 写成 `"system"`；记录按自身 UTC 日期落盘，所以补录的一批记录会落在事情发生的那几天的文件里。
- 文件为 `<Dir>/<yyyy-mm-dd>.jsonl`，以只追加方式打开、从不重写，在 UTC 零点滚动：可 grep、可 diff、可直接送进日志系统，无需数据库。
- `Log` 从不阻塞 tick：记录在 `Queue`（默认 4096）里缓冲，队列满时丢弃并计数。`Dropped()` 返回累计丢弃数，值得导出到 `/metrics`。一个后台 goroutine 批量追加并 fsync；`Close` 冲刷剩余记录并返回第一个写入错误。
- `Retain` 从正在写入的日期往前保留相应天数的文件，滚动时删除更早的；为 0 时全部保留。

## 点对点中继

锁步与回滚会话是点对点的，但位于 NAT 之后或运行在浏览器里的玩家无法互相直连。`netplay.Relay` 负责转发他们的数据包：每个玩家用 `netplay.RelayTransport` 连接中继，中继把每一帧交给该玩家所在会话中被寻址的成员。

```go
relay, err := netplay.NewRelay(netplay.RelayConfig{
	// 校验玩家的令牌并给出它加入的对局；返回错误的文本即拒绝原因。
	Join: func(peer netplay.PeerID, token []byte) (string, error) {
		return matchOf(token)
	},
	MaxSessionPeers: 2,
})
auth := relay.Auth(netplay.Auth{GracePeriod: 15 * time.Second})
srv, err := netplay.ListenWebSocketTLSFiles(":443", 1, auth, "cert.pem", "key.pem", nil) // 或 netplay.ListenUDPServer(":7777", 1, auth)
go relay.Serve(ctx, srv)
```

```go
cli, err := netplay.DialWebSocket("wss://relay.example.com/", token) // 或 netplay.DialUDP(addr, serverPubKey, token)
peerTx := netplay.NewRelayTransport(cli, netplay.RelayTransportConfig{})
// 等 peerTx.Peers() 列出对手之后：
session := netplay.NewRollbackSession(netplay.RollbackConfig{Transport: peerTx, Sim: sim})
```

- 中继运行在 `WebSocketServer`、`WebTransportServer` 或 `UDPServer` 之上，因此每个玩家都要先通过[连接握手](netplay.md#连接握手与重连)。`relay.Auth` 先运行基础 `Auth.Verify`（如果设置了），再运行 `Join`；会话名为空时以 `no session` 拒绝，会话已有 `MaxSessionPeers`（默认 8）名成员时以 `session full` 拒绝。
- 帧只在同一会话的成员之间转发。发往其他会话成员、发往中继本身、发给发送者自己或格式错误的帧会被丢弃，并计入 `Stats().Dropped`；`RelayTransport.Send` 对会话外的 ID 返回 `ErrUnknownPeer`。
- `Peers` 列出其他成员，包括处于宽限期内的成员，因此会话不会因为某个玩家正在重连而失去他。中继每秒重发一次成员列表，在 UDP 上丢失了更新的客户端也能跟上。
- 对局进行中加入中继会话的玩家，在对局主机用 `AddPeer` 接纳之后参与对局；离开的玩家在主机调用 `RemovePeer` 之后不再被等待（见 [netplay 指南](netplay.md#对局中途加入与离开的玩家)）。
- `ChannelReliableOrdered` 端到端可靠：每条消息按对端编号，接收方确认（并选择性确认其后 64 条），发送方在根据实测往返时间调整的超时之后重发缺失的消息。它在 UDP 上同样有效；玩家用内层传输的 `Reconnect` 重连期间中继没能送达的消息，会在玩家回来之后到达。每个对端最多有 1024 条消息等待确认，超过时 `Send` 返回 `ErrRelayBacklog`。对于在某条缺失消息之后先到的消息，接收方为每个对端最多保留 4 MB，其余的丢弃，等待发送方重发。`ChannelUnreliable` 的包只发送一次。
- 当内层传输的 `Reconnect` 因宽限期已过或中继重启而把玩家作为新对端接纳、而不是恢复会话时，`RelayTransport` 会从头开始：即使中继再次分配了相同的 ID，它也会忘掉旧的成员和未确认的消息，并等待新会话的成员列表。
- 确认与重发在 `Recv` 内进行，会话每个 tick 都会通过 `Poll` 调用它。
- 中继从不读取负载。它为每个成员在独立的 goroutine 上写出，经由容量为 `QueueSize`（默认 256）帧的队列，因此慢速玩家只拖慢自己；超出队列的帧会被丢弃，其中的可靠消息由发送方重发。
- 一个中继在其整个生命周期内只服务一个服务端，因此 WebSocket 玩家与 UDP 玩家不能同处一个会话；每种协议各运行一个中继。`Serve` 返回后可以在同一个服务端上再次调用，仍然连接着的玩家保留各自的会话。负载最多 `MaxRelayPayload` 字节。
- 客户端到中继的 UDP 链路通过 Noise NK 与 ChaCha20-Poly1305 认证加密（见 [netplay 指南](netplay.md#连接握手与重连)）；WebSocket 链路请使用 `wss://`。中继本身仍能看到转发的负载，中继对等端之间的端到端加密不在范围内。

### 中继延迟

`game/online/netplay` 中的 `BenchmarkRelayRoundTrip` 在同一台机器上经回环接口测量 48 字节消息的往返时间。“直连”是客户端与其服务端，单程一跳；“经中继”是两个 `RelayTransport` 经本地中继通信，单程两跳，并像回滚一样使用可靠通道发送：

| 路径 | Linux x86-64，24 核 | macOS arm64，10 核 |
| --- | --- | --- |
| UDP 直连 | 63 µs | 34 µs |
| UDP 经中继 | 188 µs | 94 µs |
| WebSocket 直连 | 44 µs | 33 µs |
| WebSocket 经中继 | 187 µs | 87 µs |

本地中继让往返时间增加约 55 到 145 µs，远低于一毫秒，也不到 60 Hz 一个 tick 的十分之一。在互联网上，中继的代价是绕行带来的额外网络距离，因此请把中继部署在玩家所在的地区。用以下命令复现这些数字：

```sh
go tool nsgo test ./pkg/online/netplay -run '^$' -bench BenchmarkRelayRoundTrip
```

### 通过 portmap 直连与中继回退

对于桌面端或移动端的玩家自建服务器（`netplay.NewListenHost`、`netplay.ListenUDPServer` 或 `netplay.ListenWebSocket`），可以先尝试 [`portmap.Open`](portmap.md) 再决定是否走中继。`portmap` 会在短超时内依次尝试 PCP、NAT-PMP 与 UPnP IGD v2/v1，以 `portmap.ErrDoubleNAT` 拦截私网或运营商级 NAT 外部地址，在后台自动续租并在 `Close` 时移除映射。每当 `portmap.Open` 返回 `ErrNoGateway`、`ErrRefused`、`ErrDoubleNAT` 或 `ErrUnsupported`（包含全部 Web 构建）时，回退到 `netplay.RelayTransport`，让中继继续作为无法直连时的可靠默认通路：

```go
var relayURL string
var token []byte

m, err := portmap.Open(ctx, portmap.Request{
	Protocol:     portmap.UDP,
	InternalPort: 7777,
	Description:  "Player Host",
	Lifetime:     time.Hour,
})
if err == nil {
	defer m.Close()
	fmt.Println("Direct host:", m.External())
} else {
	// ErrNoGateway、ErrRefused、ErrDoubleNAT 或 ErrUnsupported：回退到中继。
	cli, dialErr := netplay.DialWebSocket(relayURL, token)
	if dialErr == nil {
		peerTx := netplay.NewRelayTransport(cli, netplay.RelayTransportConfig{})
		defer peerTx.Close()
	}
}
```

### WebRTC 数据通道

决定：`game/online/netplay` 目前不实现带 STUN 的 WebRTC 数据通道；所有点对点会话都走中继。

- WebRTC 需要 ICE（含 STUN 与 TURN）、DTLS 和 SCTP。浏览器通过 `RTCPeerConnection` 提供这些能力，但原生平台需要全部用 Go 实现；NSGo 没有暴露平台的 WebRTC 栈，而唯一完整的 Go 实现是一个庞大的第三方栈，每个原生构建都得带上它。
- 中继无论如何都需要：STUN 在移动运营商常见的对称型 NAT 后会失败，而 TURN 本身就是中继。信令同样需要服务端。
- 回滚的流量很小，就近部署的中继增加的延迟也很少（见上文）。

当测量表明玩家彼此相近却远离所有中继地区，或 NSGo 在原生平台暴露了 WebRTC 时，再重新评估。届时的设计是在同一 `Transport` 接口之后提供一个 WebRTC 传输：先用 STUN 尝试直连，失败时回退到 `RelayTransport`，会话本身无需改动。

## TLS、Origin、健康检查与指标

HTTPS 页面里的浏览器需要 `wss://`（WebSocket）或 HTTP/3 QUIC 上的 `https://`（WebTransport）。`netplay.ListenWebSocketTLS` 用 TLS 包装 WebSocket 监听并在升级时检查浏览器 Origin，`ListenWebSocketTLSFiles` 直接加载 PEM 证书与私钥，`ListenWebTransport` 与 `ListenWebTransportFiles` 则在 QUIC/HTTP/3 上提供同样的 Origin 校验策略。它们都接受与 `ListenWebSocket` 相同的 `Auth`（见[连接握手与重连](netplay.md#连接握手与重连)）：

```go
srv, err := netplay.ListenWebSocketTLSFiles(":443", 1, auth, "cert.pem", "key.pem",
	[]string{"https://game.example.com"})
```

不在允许列表的 `Origin` 会在 WebSocket 握手前被 `403` 拒绝；允许列表为空表示接受任意 Origin，`"*"` 也接受全部，而原生客户端不带 Origin 时同样允许。每个条目是 `scheme://host` 形式的 Origin，例如 `https://game.example.com`；末尾的斜杠会被忽略，而带路径或查询参数的条目会让监听在启动时失败。

`gameserver.Health` 提供部署端点：

```go
health := gameserver.NewHealth(func() bool { return worldReady() }, func() gameserver.Metrics {
	return gameserver.Metrics{Peers: peers, Rooms: rooms, BytesIn: in, BytesOut: out}
})
http.ListenAndServe(":8080", health)
```

- `GET /healthz`：进程存活；
- `GET /readyz`：`Ready` 为 true 时 200，否则 503；
- `GET /metrics`：Prometheus 文本格式指标（见下表）。

每次服务器 tick 用 `health.ObserveTick(time.Since(start))` 记录耗时。需要按对局（match）统计时，给 runner 设置 `Health` 字段，它就会自动记录每个对局的 tick 耗时；再用 `health.OnOverrun` 包装 runner 的 overrun 回调，即可按对局统计超时与错过的 tick 数；未命名的对局以 `match_<index>` 上报。设置了 `Runner.Health`（或使用了 `WithHostReadiness` / `Health.AddHostReadiness`）时，`Host.Run` 还会自动导出 `nsgo_server_host_*` 存活与队列指标，且 `WithHostReadiness(host, maxAge)` 会在 Host 循环停止或停滞超过 `maxAge` 时让 `/readyz` 返回 `503`。`health.AddCollector` 在每次抓取时追加更多序列：`gameserver.GuardCollector(guard)` 导出 guard 在所有见过的 peer 上的合计（`Guard.Totals` 在 `Reset` 后仍保留该 peer 的计数），`gameserver.InboxCollector(name, transport)` 导出传输层收件箱的丢弃与拒绝计数，`gameserver.LoadCollector(runner.Load)`（`WithLoadReadiness` 也会自动注册）导出滑动窗口负载、按对局 tick p50/p99 与邮箱积压指标，`gameserver.HostCollector(name, host)` 在未通过 `Runner.Health` 自动注册时单独导出 Host 的存活与队列序列，`gameserver.LinkCollector(name, transport)` 从实现 `netplay.LinkReporter` 的传输层导出每个 peer 的 RTT、抖动、丢包率与收发计数，任意 `func(io.Writer)` 都可以追加原始文本序列。若想直接发布结构化的游戏级计数器与仪表盘而无需手写 Prometheus 文本格式，可向 `NewHealthWith` 传入 `gameserver.WithExtraMetrics(func() []gameserver.Metric)` 或调用 `health.AddExtraMetrics`：每条 `Metric`（`Name`、`Help`、`Type`、`Value`、`Labels`）都会按 Prometheus 名称与标签规则校验、按指标族分组、自动转义，并在内置序列之后按确定的名称与标签顺序输出。

| 序列 | 类型 | 标签 | 含义 |
| --- | --- | --- | --- |
| `nsgo_server_peers` | gauge | | 连接到本服务器的 peer 数 |
| `nsgo_server_rooms` | gauge | | 开放的房间数 |
| `nsgo_server_tick_duration_seconds` | gauge | | 上一次定步 tick 的耗时 |
| `nsgo_server_bytes_in_total`、`nsgo_server_bytes_out_total` | counter | | 收到与发送的字节数 |
| `nsgo_server_match_tick_seconds` | histogram | `match` | 每个对局的 tick 耗时，桶从 0.5 ms 到 100 ms |
| `nsgo_server_match_overruns_total` | counter | `match` | 超过下一个 tick 截止时间才完成的 tick 数 |
| `nsgo_server_match_missed_ticks_total` | counter | `match` | 这些超时总共覆盖的完整 tick 间隔数 |
| `nsgo_server_host_running`、`nsgo_server_host_last_drain_timestamp_seconds`、`nsgo_server_host_queue_len` | gauge | `host` | `Host.Run` 是否运行中、上次排空的 Unix 时间戳与排队中的 `Do`/`Call` 回调数 |
| `nsgo_server_host_drains_total` | counter | `host` | 已完成的 Host 排空次数 |
| `nsgo_server_load_busy`、`nsgo_server_load_overrun_ratio`、`nsgo_server_load_mailbox_warning` | gauge | | runner 负载削减标志、滑动窗口超时比例与邮箱告警标志（`LoadCollector`） |
| `nsgo_server_match_tick_p50_seconds`、`nsgo_server_match_tick_p99_seconds`、`nsgo_server_match_overrun_ratio`、`nsgo_server_match_mailbox_len`、`nsgo_server_match_mailbox_warning` | gauge | `match` | 按对局滑动窗口 tick p50/p99、超时比例与邮箱积压（`LoadCollector`） |
| `nsgo_server_guard_packets_total`、`nsgo_server_guard_bytes_total`、`nsgo_server_guard_dropped_total`、`nsgo_server_guard_violations_total` | counter | | guard 在所有 peer（含已遗忘）上的合计 |
| `nsgo_net_inbox_unreliable_dropped_total`、`nsgo_net_inbox_reliable_refused_total`、`nsgo_net_inbox_reliable_warnings_total` | counter | `transport` | 传输层收件箱的丢弃、拒绝与积压告警计数 |
| `nsgo_net_link_rtt_seconds`、`nsgo_net_link_rttvar_seconds`、`nsgo_net_link_loss_ratio` | gauge | `transport`、`peer` | 每个 peer 的平滑 RTT、RTT 方差与丢包率（`LinkCollector`） |
| `nsgo_net_link_bytes_sent_total`、`nsgo_net_link_bytes_recv_total`、`nsgo_net_link_packets_sent_total`、`nsgo_net_link_packets_recv_total` | counter | `transport`、`peer` | 每个 peer 的字节与包计数器（`LinkCollector`） |
| `nsgo_net_link_send_rate_bytes_per_second`、`nsgo_net_link_queued_bytes`、`nsgo_net_link_drain_seconds` | gauge | `transport`、`peer` | 每个 peer 的节流发送速率、待发排队字节数与预计排空时间（`LinkCollector`） |

`Health` 通过 `servicehealth` 包响应这三个端点，账号、云存档和排行榜守护进程也用它提供各自的端点（见[健康检查与指标](backend-deploy.md#健康检查与指标)），因此每个服务对探针、请求方法和未知路径的响应都一致。

### 容器与优雅退出

把示例构建成静态、无 cgo 的二进制并以小容器运行：

```dockerfile
FROM golang:1.27 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go -C examples/dedicatedserver build -o /out/server .

FROM gcr.io/distroless/static-debian12
COPY --from=build /out/server /server
ENTRYPOINT ["/server"]
```

使用 `SIGTERM` 作为停止信号（`docker stop` 和 Kubernetes 默认发送 `SIGTERM`）。收到第一次 `SIGTERM` 时，`examples/dedicatedserver` 运行 `gameserver.Drain`：`/readyz` 翻转为 `503` 而 `/healthz` 保持 `200`，WebSocket 和 UDP 监听器以 `RejectMaintenance`（`"draining"`）拒绝新握手，等待活跃房间在 `Drain.Deadline`（默认 30s）内结束或变空，取消 runner 让当前 tick、待完成的异步任务与 `OnStop` 收尾，以 `"shutdown"` 踢出剩余对端，最后关闭传输与健康检查端点。第二次 `SIGTERM` 取消 drain context，跳过房间等待。

部署到 Kubernetes 时，`terminationGracePeriodSeconds` 必须严格大于 `Drain.Deadline` 加上收尾时间（`Match.PendingTimeout`、`OnStop` 落盘，以及 WebSocket 关闭帧最多 1 秒的冲刷时间），并给就绪探针或负载均衡摘流留出余量：

```yaml
spec:
  terminationGracePeriodSeconds: 60 # > Drain.Deadline (30s) + PendingTimeout (5s) + OnStop + 冲刷
  containers:
    - name: gameserver
      readinessProbe:
        httpGet: { path: /readyz, port: 9090 }
      livenessProbe:
        httpGet: { path: /healthz, port: 9090 }
```

如果 `terminationGracePeriodSeconds` 短于 `Drain.Deadline` 与 `OnStop` 之和，Kubernetes 会在 `OnStop` 写完状态或对端收到 `"shutdown"` 踢出帧之前发送 `SIGKILL`。请保持健康检查 HTTP 服务一直监听到 `Drain.Run` 返回，这样探针在整个排空期间都能在 `/readyz` 上看到 `503`、在 `/healthz` 上看到 `200`。

### 零停机重启

在单台虚拟机或裸金属主机上，`gameserver.Handoff` 与 `gameserver.Inherited` 让 Unix 专用服务器可以在不出现端口重绑空窗的前提下替换二进制文件，期间不会拒绝新的 WebSocket 玩家：

1. **启动（`Inherited` + `ServeWebSocketWith` + `SignalReady`）**：在调用 `net.Listen` 之前先查询 `gameserver.Inherited("ws")`（如果健康检查端点也复用同一端口，再查询 `gameserver.Inherited("health")`）。把原始 `*net.TCPListener` 交给 `netplay.ServeWebSocket` 或 `netplay.ServeWebSocketWith`（在 `netplay.WebSocketOptions` 中传入 `TLS` 和 `AllowedOrigins`，即可保留原始监听器用于后续升级），启动对局 runner，并在 `Handoff.Ready` 返回 true 后调用 `handoff.SignalReady(ctx)`。
2. **升级（`SIGUSR2` -> `Handoff.Upgrade`）**：运维发送 `SIGUSR2` 时，旧进程调用 `handoff.Upgrade(ctx)`。`Upgrade` 在不清除 `O_NONBLOCK` 的前提下复制 `Handoff.Listeners` 中的每个监听器，带着这些描述符与一根就绪管道启动替换进程，并等待子进程的就绪信号。如果子进程提前退出或在 `ctx` 超时前未发来就绪信号，`Upgrade` 返回错误，旧进程保持原有监听器继续接受连接并服务。
3. **停止接入并排空（`StopAccepting` + `Drain.Run`）**：`Upgrade` 返回 `nil` 后，旧进程调用 `wsSrv.StopAccepting()`（并关闭旧进程持有的健康检查监听器），使所有新连接只落到替换进程；已连接的 WebSocket 客户端继续在各自房间内游玩，直到 `gameserver.Drain.Run` 等到房间结束或到达 `Drain.Deadline` 后退出。

```go
wsLn, ok := gameserver.Inherited("ws")
if !ok {
	wsLn, err = net.Listen("tcp", ":8443")
}
wsSrv, err := netplay.ServeWebSocketWith(wsLn, 1, auth, netplay.WebSocketOptions{
	TLS:            tlsConfig,
	AllowedOrigins: []string{"https://game.example.com"},
})

handoff := &gameserver.Handoff{
	Listeners: map[string]net.Listener{"ws": wsLn},
	Ready:     func() bool { return worldReady() },
}
if err := handoff.SignalReady(ctx); err != nil {
	return err
}

// 收到 SIGUSR2 时：
if err := handoff.Upgrade(upCtx); err == nil {
	_ = wsSrv.StopAccepting()
	// 运行 gameserver.Drain.Run，等待活跃房间结束后退出。
}
```

`examples/dedicatedserver` 已在 Unix 上将这一完整流程接到 `SIGUSR2`：在磁盘上替换二进制后发送 `kill -USR2 <pid>`，即可移交 `"ws"` 与 `"health"` 监听器，待替换进程就绪后停止接入并排空活跃房间再退出。如果升级失败，只会记录日志，当前进程继续正常服务。

#### systemd socket activation

`gameserver.Inherited` 同样支持 systemd socket activation（`LISTEN_PID`、`LISTEN_FDS` 与 `LISTEN_FDNAMES`），会校验 `LISTEN_PID == os.Getpid()` 并为每个继承到的描述符设置 `FD_CLOEXEC`。在 `.socket` 单元中配置 `FileDescriptorName=ws` 即可让 `Inherited("ws")` 认领它（对于 `LISTEN_FDS=1` 且 `LISTEN_FDNAMES` 为空的单个未命名 socket，可通过 `Inherited("")` 认领 fd 3）：

```ini
# /etc/systemd/system/gameserver.socket
[Unit]
Description=Game server WebSocket socket

[Socket]
ListenStream=0.0.0.0:8443
FileDescriptorName=ws

[Install]
WantedBy=sockets.target
```

```ini
# /etc/systemd/system/gameserver.service
[Unit]
Description=Dedicated game server
Requires=gameserver.socket
After=network.target

[Service]
ExecStart=/usr/local/bin/dedicatedserver serve -config /etc/gameserver/server.yaml
ExecReload=/bin/kill -USR2 $MAINPID
Restart=on-failure
```

#### 注意事项与平台支持

- **会话恢复**：会话密钥只保存在进程内存中，因此旧进程的客户端无法在新进程里恢复原会话。已连接的客户端会继续在旧进程里打完当前房间；重连到新进程的客户端会作为新对端加入，并通过复制纪元（replication epoch）感知状态重置。
- **UDP 传输**：UDP socket 不能跨进程共享，因为两个进程读取同一个数据报 socket 会随机分走收到的报文。对于 UDP 服务器（通过 `netplay.ListenUDPServer`，或在调用方打开的 `net.PacketConn` 上使用 `netplay.NewUDPServer`），请让新进程绑定新的 UDP 端口，通过匹配器或 `gameserver.ServerDirectory` 将新房间路由到新端口，同时让旧进程在原端口排空退出。
- **Windows 与 WebAssembly**：描述符传递升级与 systemd socket activation 仅支持 Unix。在 Windows 与 WebAssembly 上，`gameserver.Inherited` 始终返回 `(nil, false)`，`Handoff.Upgrade` 返回 `gameserver.ErrUpgradeUnsupported`，`examples/dedicatedserver` 不注册升级信号。

## 玩家令牌

专用服务器通过玩家设备从[账号服务](accounts.md)拿到的令牌识别玩家。它只需加载一次服务的密钥集文件，再用 `accounts/authtoken` 离线校验每个令牌；该包不会链接账号服务的密码哈希或数据库驱动。将校验器接入 `netplay.Auth.Identify`，即可把每个会话绑定到 `claims.Subject` 并保证每个账号最多只有一个在线会话（`pkg/online/netplay` 本身不依赖 `accounts/authtoken`）：

```go
ks, err := authtoken.ParseKeySet(keysYAML)
v, err := authtoken.NewVerifier(ks)
auth := netplay.Auth{
	Identify: func(_ netplay.PeerID, tok []byte) (string, error) {
		claims, err := v.Verify(string(tok)) // claims.Subject 是账号 ID
		if err != nil {
			return "", err
		}
		return claims.Subject, nil
	},
	DuplicateLogin: netplay.ReplaceOld, // 以 "replaced" 踢出旧会话，或改用 netplay.RejectNew
	GracePeriod:    15 * time.Second,
}
srv, err := netplay.ListenWebSocket(":8080", 1, auth)
// 之后可通过 srv.Account(peer)、srv.PeerByAccount(account) 或 PeerEvent.Account 查询玩家。
```

玩家发来的令牌属于游戏服务器，即密钥集的受众；运营服务器的人在它过期前都可以重放它。云存档、排行榜和账号服务都拒绝这种令牌，所以服务器无法用它触及玩家的存档、成绩或账号（见[令牌受众](accounts.md#令牌受众)）。不要把玩家的令牌转发给其他服务，也不要向玩家索要其他受众的令牌或会话。

## 座位预留与服务器目录

`Rooms.Reserve` 在 TTL 内（为零时 15 秒）为指定账户保留座位，并计入房间容量。`Rooms.Claim` 在检查容量的同一个加锁步骤中把有效预留转换为已连接成员，因此其他加入无法在中途占用该座位；被 match handler 拒绝的认领会保留预留。`SignReservation` 与 `SignedReservation.Verify` 使用 Ed25519 签名封装预留，支持离线验证。`MemoryDirectory` 跟踪进程心跳、移除过期服务器，并为区域选择负载最低的活动服务器。Postgres 目录与匹配器接线仍由部署自行实现。

## 幂等的比赛结果

`gameserver.ResultsBackend` 为结束的比赛提供结果提交边界。`Commit` 先校验授予，再在 `MatchID` 键下用同一把锁应用记录授予、钱包授予和最佳分数授予。重复提交相同结果是空操作，返回 `Applied` 为 false 的回执；同一比赛 ID 的不同负载，或 `Version` 与已存记录版本不同（记录不存在时为 0）的记录授予，返回 `ErrResultConflict` 且不做任何修改。提交成功的记录授予以 `Version+1` 保存记录，因此读取了同一版本的第二场比赛会冲突。比赛 ID、记录键、钱包账号或货币、分数榜单或账号为空，或同一记录键授予两次，返回 `ErrResultInvalid`，在任何修改之前拒绝。分数授予留在 outbox 中，直到 `DeliverScores` 把它们交给 `ScoreSink`；某次交付失败时，该授予及其后的授予留在队列中等下次调用，因此排行榜服务中断后可以重试。`Record`、`Balance` 和 `BestScore` 读取已提交的状态，`PendingScores` 列出排队中的分数授予。该后端全部保存在内存中，进程崩溃会丢失 outbox；持久化适配器把同一契约映射为一个数据库事务。

提交房间比赛结果时，用 `Room.MatchData()` 返回的配对值填写 `ResultCommit.Epoch` 和 `ResultCommit.DataVersion`。回执会带回这两个值。用同一比赛 ID 重试时，epoch、版本和授予内容都必须与首次提交一致。

## 对局邮箱与单写入者状态

`Match` 在 runner goroutine 上独占对局状态。外部 goroutine 应使用 `Post` 将有界 FIFO 工作排到下一次 `Update` 之前；需要结果时使用 `Call`。`Post` 不会阻塞，邮箱达到容量（默认 `1024`）时返回 `ErrMailboxFull`，停止后返回 `ErrMatchStopped`。runner 每个 tick 最多处理 64 个回调，因此突发会分散到多个 tick。对局停止时，已排队的工作被丢弃，等待中的 `Call` 返回 `ErrMatchStopped`。排队回调里的 panic 与 `Update` 里的 panic 处理方式相同：由 `Runner.OnPanic` 决定只停止该对局还是让进程崩溃，排入它的 `Call` 返回 `ErrMatchStopped`。回调应保持简短，不要在对局自己的 goroutine 上对它调用 `Call`（会阻塞到上下文结束），房间级处理器通过邮箱访问状态，不要直接触碰对局状态。邮箱不会让 UDP 或 HTTP 处理器可以安全地同步读取游戏状态。

## 实时检查与 pprof

只在经过认证的管理监听器上挂载 `gameserver.NewInspector(authorize)`；回调为 nil 时所有请求都以 401 拒绝，处理器只响应 `GET`。它不会注册到 `http.DefaultServeMux`；除非主动挂载，否则面向玩家的监听器没有检查端点。认证回调由应用负责，运行时不应持有对局锁。每个请求都重新读取视图：

- `/admin/v1/runtime`：进程的 JSON 运行时视图（`goroutines`、`heapBytes`、`heapInUse`、`numGC`、`gcPauseTotalNs`）。
- `/admin/v1/matches`、`/admin/v1/rooms` 与 `/admin/v1/peers`（设置了 `Inspector.Provider` 时）：由应用基于自身状态实现的 `InspectProvider` 提供的 JSON 列表，分别是 `InspectMatch`（`name`、`rate`、`ticks`、`overruns`）、`InspectRoom`（`id`、`state`、`members`、`created`）和 `InspectPeer`（`id`、`room`、`inbox`）。应返回快照，不要在响应期间持有对局锁。
- `/admin/v1/pprof/<name>`（`Inspector.Pprof` 为 true 时）：`runtime/pprof` 中按名称登记的任意 profile，例如 `goroutine`、`heap` 或 `mutex`；`/admin/v1/pprof/profile?seconds=N` 采集 N 秒 CPU profile（默认 30，最多 300；已有 CPU profile 在采集时返回 409）。profile 默认是 `go tool pprof` 读取的 protobuf 格式，加 `?debug=1` 则返回文本。profiling 默认关闭，因此只为 JSON 视图挂载的处理器不提供 profile。

如果要让运维人员文件中的运维人员使用，用 [`admin.Server`](admin.md) 通过 `gameserver.NewOperatorInspector(srv)` 构建检查器，并用 `srv.Mount` 挂到该服务器上：没有会话或 `admin` 持有者令牌的请求得到 401，没有 `server.read`（性能剖析需要 `server.pprof`）的运维人员得到 403，并由服务器写入审计日志。

单个对局的 `Inspect` 状态导出和 `game server inspect` 子命令尚待添加。

## 管理命令

使用 `gameserver.RegisterAdminCommands` 在 [`admin.Registry`](admin.md#命令注册表) 上注册专用服务器的内置运维命令，并在服务器的管理监听地址上通过 `GET /admin/v1/commands` 与 `POST /admin/v1/run` 提供服务（`Options.Commands`、`ListenOptions.Commands` 或 `admin.CommandHandler`）：

| 命令 | 权限 | 行为 |
| --- | --- | --- |
| `rooms` | `server.read` | 按 ID 排序列出当前开放的房间（`state`、`members/capacity`、`epoch`、`tick`、`private`、`name`）；配置 `AdminCommands.Load` 时还会附加 runner 的负载摘要与各对局 tick/邮箱指标。 |
| `kick <peer> [reason]` | `server.kick` | 通过 `AdminCommands.Kick` 或 `AdminCommands.Transports`（`*netplay.WebSocketServer`、`*netplay.UDPServer`）踢出指定对端。 |
| `broadcast <text>` | `server.broadcast` | 通过 `AdminCommands.Broadcast` 向在线对端广播运维消息。 |
| `drain` | `server.drain` | 通过 `AdminCommands.Drain` 启动有序停机排空。 |
| `tables reload` | `server.reload` | 重载 `AdminCommands.Data`（`*datatable.Set`）并打印新的快照版本号。 |
| `version` | `server.read` | 打印 `AdminCommands.Version`，未设置时打印二进制构建信息与 Go 运行时版本。 |

只有 `AdminCommands` 中配置了对应字段的命令会被注册（`version` 始终注册）。每次调用和拒绝都经过 `admin.Authorizer` 鉴权并写入 `pkg/online/audit`（`admin.run` / `admin.denied`）。`server.yaml`（`gameserver.Config`）支持可选的 `admin:` 配置块（`admin.Config`），其 `addr` 必须与 `listen.websocket.addr`、`listen.udp.addr` 和 `health.addr` 不同；配置了 `admin:` 时，`examples/dedicatedserver` 会启动带有上述内置命令与 `gameserver.NewOperatorInspector` 的 `admin.Listen`。

## 网络负载测试

`github.com/nsgo-dev/nsgo-game/pkg/online/gameserver/loadtest` 通过真实的 WebSocket（`ws://`、`wss://`）或 Noise NK 加密 UDP（`udp://`）连接向运行中的服务器并发发起会话，经由 `netplay.Transport` 驱动游戏的真实线协议，定时采集服务器的 `/metrics` 端点，并输出确定性的 YAML 报告。

```yaml
# loadtest.yaml
version: 1
target: ws://127.0.0.1:8443/game   # 或 udp://127.0.0.1:8444
clients: 16
rampUp: 500ms
duration: 2s
stepInterval: 50ms
script: arena
metricsURL: http://127.0.0.1:8081/metrics
metricsInterval: 1s
```

| 键 | 默认值 | 含义 |
| --- | --- | --- |
| `version` | 必填（`1`） | 格式版本；未知字段与尾随文档都会以 `*loaderr.Error` 拒绝。 |
| `target` | 必填 | 服务器地址：`ws://`、`wss://` 或 `udp://host:port`（可选 `?pubkey=<hex>`）。 |
| `udpPublicKey` | 无 | `udp://` 目标所需的 32 字节十六进制 X25519 服务器公钥（也可通过 `?pubkey=` 或 `-udp-pubkey` 提供）。 |
| `clients` | 必填 | 并发启动的机器人数（`>= 1`）。 |
| `rampUp` | `0s` | 机器人均匀爬坡启动的时长，随后以全量负载稳定运行 `duration`（总活跃窗口为 `rampUp + duration`）。 |
| `duration` | 必填 | 爬坡完成后的稳态持续时长（`> 0`）。 |
| `stepInterval` | `50ms` | 每个机器人调用 `Client.Step` 的周期。 |
| `script` | 必填 | 项目 `cmd/loadtest` 中注册的机器人脚本名。 |
| `metricsURL` | 无 | 可选的 `http://` 或 `https://` `/metrics` 地址，测试期间按周期采集并在结束前峰值时再采集一次。 |
| `metricsInterval` | `5s` | `metricsURL` 的采集周期。 |
| `clientVersion` | 无 | 可选的客户端构建版本，随 `netplay.DialOptions.ClientVersion` 发送。 |

在纯 Go 的 `cmd/loadtest` 包中实现 `loadtest.Client`（`Step(ctx, tx, now) error`），把脚本映射交给 `loadtest.Main`：

```go
func main() {
	loadtest.Main(map[string]func(int) loadtest.Client{
		"arena": newArenaBot,
	}, loadtest.Options{
		Token: func(i int) []byte { return fmt.Appendf(nil, "bot-%d", i) },
	})
}
```

机器人通过 `Options.Token` 携带真实令牌握手，覆盖真实路径上的 `netplay.Auth.Verify`、`MaxPeers` 和单对端限流保护。脚本可调用 `loadtest.RecordRTT(tx, d)` 记录精确的应用层往返时延，调用 `loadtest.RecordLoss(tx, ch, n)` 记录协议层丢包；未显式记录时，`RunWith` 会自动统计发送至接收时延并汇总传输层 `InboxStats` 丢弃计数。

在项目根目录用 `go tool game loadtest` 运行场景：

```sh
go tool game loadtest check loadtest.yaml
go tool game loadtest run -out loadtest.report.yaml loadtest.yaml
```

报告（`loadtest.report.yaml`，`version: 1`）记录配置/连接/拒绝/拨号错误/断开计数，握手与 RTT 的 `min`/`p50`/`p95`/`p99`/`max`，按通道汇总的发包/收包/丢包与字节数，按原因分组的拒绝计数，以及采集的服务器指标（`peers`、`rooms`、`tickDuration`、限流与收件箱计数、每场对局的 tick 直方图与超时计数）。通道、拒绝原因与对局名均按确定顺序排列且不含墙钟时间戳，便于在代码评审中干净地对比差异。

`examples/netarena` 在 `cmd/loadtest` 中附带了可运行的压测机器人，并提供 `loadtest.yaml`、`loadtest-udp.yaml` 以及存放在 `examples/netarena/reports/` 下的 16 客户端 WebSocket 与 UDP 实测报告。
另见[部署后端服务](backend-deploy.md)，了解生产存储和守护进程拓扑。
