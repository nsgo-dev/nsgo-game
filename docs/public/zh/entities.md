---
title: 实体（entities）
description: 小型实体组件系统，支持查询、有序系统、预制体和快照。
group: 2D 游戏
order: 52
---

面向 NSGo 游戏的小型、零反射实体组件系统（ECS）：代际实体句柄、强类型稀疏集合组件、零分配查询、拓扑排序系统调度、预制体，以及与 `game/save` 集成的 JSON 世界快照。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/entities"
```

`go tool game generate component <name>`、`system <name>` 和 `prefab <name>` 向游戏写入新的组件、系统或预制体，连同其注册和测试；见[命令行](cli.md#generate)。

## 架构决策

在实现 `entities`（[#136](https://github.com/nsgo-dev/nsgo-game/issues/136)）之前，我们对比了三种用于表达游戏对象的架构方案：

1. **小型、零反射、代际索引的稀疏集合 ECS**（采用）。
2. **面向对象场景树**：堆分配节点加虚方法更新。
3. **基于反射的原型（Archetype）ECS**：动态组件表与运行时查询规划器。

选择方案（1）基于以下五点原因：

- **可预测的零分配热路径**：实体是 64 位代际句柄（32 位槽位索引 + 32 位代数），通过空闲列表复用槽位；每种组件存放在连续的强类型稀疏集合（`Store[T]`）中。稳态下创建和销毁 10 万个实体、读写组件以及遍历查询均为 0 堆分配。
- **零反射**：通过 Go 泛型和零大小类型标签区分组件存储，所有组件访问、查询迭代和预制体构造都在编译期静态类型检查，不引入 `reflect`。
- **安全的句柄生命周期**：销毁实体时会递增对应槽位的代数再放回空闲列表，因此陈旧的 `Entity` 句柄永远不会误指复用了同一槽位的新实体。
- **显式且确定的执行顺序**：系统通过 `Before` 和 `After` 声明顺序约束，由 Kahn 拓扑排序结合注册顺序决胜规则一次性解析；循环依赖与未知目标会明确报错，`Order()` 便于调试叠层打印执行顺序。
- **清晰的序列化边界**：只有通过 `RegisterCodec[T]` 注册的组件才会写入确定性的 `WorldSnapshot` JSON 并交由 `game/save` 持久化，从而将精灵、音频声道等临时运行态排除在存档之外，同时完整保留实体 ID 与跨实体引用。

## 实体与 World

`Entity` 是一个 `uint64`，低 32 位为槽位索引，高 32 位为代数（`entities.Zero` 是无效句柄，永远不会存活）。`World` 拥有全部实体及其组件存储。

- `NewWorld()` 返回一个新的空世界（`World` 的零值也立即可用）。
- `Spawn()`、`Destroy(e)`、`Alive(e)` 和 `Count()` 管理实体生命周期并复用已释放槽位。
- `Clear()` 清除所有实体和组件，递增代数使旧句柄失效，同时保留切片容量与强类型世界资源以实现零分配复用；`Reset()` 清除所有实体与强类型世界资源并释放组件和活跃实体的底层存储，同时保留递增后的槽位代数和已注册的编解码器，因此 `Reset()` 之前的旧句柄即便在重新生成实体后仍保持失效。
- `Attach(cx)` 将世界绑定到 NSGo 的 `*core.Scope`，在作用域销毁时自动调用 `Dispose()`。

```go
world := entities.NewWorld()
world.Attach(cx)

hero := world.Spawn()
world.Alive(hero) // true
world.Destroy(hero)
world.Alive(hero) // false，即使槽位被复用后仍为 false
```

## 组件与查询

每种组件类型 `T` 保存在独立的强类型稀疏集合 `*Store[T]` 中。顶层泛型函数直接操作 `*World`，也可以通过 `Component[T](w)` 获取 `*Store[T]` 在紧密循环中直接访问。

- `Set[T](w, e, v)`、`Get[T](w, e)`、`Has[T](w, e)` 和 `Remove[T](w, e)` 以 O(1) 复杂度添加、读取、判断和移除组件。
- `Each1[A]`、`Each2[A, B]`、`Each3[A, B, C]`、`Each4[A, B, C, D]`、`Each5[A, B, C, D, E]` 和 `Each6[A, B, C, D, E, F]` 从最小的稀疏集合出发（大小相同时取靠前的参数），在其余集合中做 O(1) 成员检查，按确定顺序访问精确匹配的实体，零反射且零堆分配。回调返回 `false` 即可提前结束遍历。组件指针只在回调内有效，并且在回调为被遍历的组件类型新增组件后失效：新增可能让存储扩容并移动数据，因此建议改用 `w.Commands()`（或先收集实体，遍历结束后再处理）。回调可以销毁传入的实体，但不能增删被遍历存储中的其他实体，请改用 `w.Commands()` 记录延迟操作。

```go
type Position struct{ X, Y float64 }
type Velocity struct{ DX, DY float64 }

entities.Set(world, hero, Position{X: 10, Y: 20})
entities.Set(world, hero, Velocity{DX: 60, DY: 0})

entities.Each2[Position, Velocity](world, func(e entities.Entity, p *Position, v *Velocity) bool {
	p.X += v.DX * dt.Seconds()
	p.Y += v.DY * dt.Seconds()
	return true
})
```

## 系统与更新顺序

`Scheduler` 在每个 `gameloop.Loop` 固定步长上按确定的拓扑顺序执行具名系统。

- `AddSystem(name, fn, opts...)` 注册系统并附带可选的 `Before(other)`、`After(other)`、`RunIf(cond)`、`FlushAfter()` 与 `Mode(m)` 选项，目标系统可以先引用后注册。
- `HasSystem(name)` 报告调度器中是否已注册名为 `name` 的系统。
- `SetEnabled(name, enabled)` 在不改变解析顺序的前提下开启或关闭具名系统（未注册的名称返回 `ErrUnknownSystem`），`Enabled(name)` 报告其当前状态。在 `Step` 或 `StepPaused` 执行期间调用 `SetEnabled` 会对本步后续尚未运行的系统立即生效。
- `Build()` 校验约束并通过 Kahn 算法解析顺序，无约束冲突时按注册顺序决胜；引用不存在的目标返回 `ErrUnknownSystem`，存在环路返回 `ErrSystemCycle`。
- `Order()` 返回解析后的系统名称列表，`String()` 将其格式化为 `"a -> b -> c"`，便于调试叠层显示。已禁用的系统在 `Order()` 中保持原有位置。
- `Mode(ProcessMode)` 选择系统的运行模式：`ProcessPausable`（默认）仅在 `Step` 中运行，`ProcessWhenPaused` 仅在 `StepPaused` 中运行，`ProcessAlways` 在两者中都运行。
- `Slices(k)` 让系统每步运行，但只遍历匹配实体中确定的 1/k。`World.Slice()` 报告本步到期的分片以及该分片自上次运行以来累计的 dt；`Each1Slice`、`Each2Slice` 与 `Each3Slice` 只访问稳定 `SliceOf` 句柄属于当前分片的实体，并把累计 dt 传给回调。每个实体每 k 步被访问一次，销毁实体不会让其他实体换片，同一步生成的一批实体分散到 k 步而不是每 k 步一次尖峰。`k <= 1` 时每步遍历所有实体。分片累计是调度器状态而非世界状态：在世界快照写到窗口中途后，用新调度器加载会重新开始分片，因此精确续跑应在 k 步边界保存并重建相同调度，或者把节奏状态放进实体的 `LOD` 组件并用 `LODSystem.Simulate`（该状态会随快照恢复）。
- `Step(w, dt)` 在必要时完成解析并按顺序执行所有已启用的 `ProcessPausable` 与 `ProcessAlways` 系统，会在配置了 `FlushAfter()` 的系统执行后立即调用 `w.ApplyCommands()`，并在整步结束时再次调用，稳态运行零分配。`StepPaused(w, dt)` 按同样的解析顺序执行所有已启用的 `ProcessWhenPaused` 与 `ProcessAlways` 系统，同样零分配。
- 对于可复用插件，`game/pkg/gameplugin` 会为每个调度器一次性添加四组标准阶段锚点（`StageInput` -> `StageUpdate` -> `StagePhysics` -> `StageLate`），让插件系统无需知晓游戏内部系统名即可挂载到对应阶段；见[插件](plugins.md#标准调度阶段)。

```go
sched := entities.NewScheduler()
_ = sched.AddSystem("input", readInput)
_ = sched.AddSystem("physics", stepPhysics, entities.After("input"))
_ = sched.AddSystem("shake", stepShake, entities.Mode(entities.ProcessAlways), entities.After("physics"))
_ = sched.AddSystem("pause_ui", stepPauseUI, entities.Mode(entities.ProcessWhenPaused), entities.After("shake"))
_ = sched.AddSystem("render", syncSprites, entities.After("physics"))

loop := &gameloop.Loop{
	Rate: 60,
	Update: func(dt time.Duration) {
		_ = sched.Step(world, dt)
	},
	PausedUpdate: func(dt time.Duration) {
		_ = sched.StepPaused(world, dt)
	},
}
```

## 预制体（Prefab）

`Prefab` 是带名称的实体模板，每次生成时为新实体批量附着预设组件。

- `NewPrefab(name)` 创建模板，`Clone(name)` 可派生变体而不修改原模板。
- `With[T](p, v)` 附加按值复制的组件模板。
- `WithFunc[T](p, make)` 在每次 `Spawn` 时调用 `make()`，确保包含切片、映射或指针的组件在各实体之间完全独立。
- `Spawn(w)` 和 `SpawnN(w, n)` 按模板生成状态互不干扰的实体。

```go
goblin := entities.NewPrefab("goblin")
entities.With(goblin, Position{X: 10, Y: 20})
entities.WithFunc(goblin, func() Inventory {
	return Inventory{Items: []string{"dagger"}}
})

squad := goblin.SpawnN(world, 5)
```

## 2D 变换层级

`world.Hierarchy2D()`（或 `entities.NewHierarchy2D(world)`）为 World 挂载父子 2D 变换层级。局部变换保存在 `Transform2D` 组件中（`X`、`Y`、`Rotation`、`ScaleX`、`ScaleY`、`SkewX`、`SkewY`、`Hidden`；零值的缩放为 0，请用 `NewTransform2D` 或 `IdentityTransform2D` 构造），`Sync()` 把它们组合成缓存的 `WorldTransform2D` 组件，可直接用 `Each1`/`Each2`/`Each3` 遍历。

```go
h := world.Hierarchy2D()
ship, turret := world.Spawn(), world.Spawn()
h.SetLocal(ship, entities.NewTransform2D(100, 50))
h.SetLocal(turret, entities.NewTransform2D(0, -12))
_ = h.SetParent(turret, ship, false)
h.SetRotation(ship, 0.5)
h.Sync()
wt, _ := h.WorldTransform(turret)
_ = wt
```

- `SetLocal`、`SetPosition`、`SetRotation`、`SetScale`、`SetSkew`、`SetVisible`、`SetTopLevel` 以及用 `entities.Set` 写入 `Transform2D`，都会把该实体及其子树标记为脏。通过 `Get` 或存储拿到 `*Transform2D` 并直接修改后，需调用 `h.MarkDirty(e)`。
- `Transform2D.TopLevel`（可直接设置或调用 `h.SetTopLevel(e, true)`）会跳过父级矩阵相乘，使实体的世界变换等于自身局部变换，同时保留父子生命周期（`RemoveCascade`）、`WorldVisible` 继承以及保持世界变换的重新挂载/分离语义。
- 可见性会继承：实体本身或任一祖先隐藏时，`WorldTransform2D.WorldVisible` 为 false。
- `SetParent(child, parent, keepWorld)` 与 `Detach(child, keepWorld)` 默认保留子节点的局部变换；传入 `keepWorld` 时会重新计算局部变换（含 `SkewX`/`SkewY`），即使在旋转且非均匀缩放的父节点下也能保持精确世界矩阵。若相对变换含非有限值或非零共线轴，会返回 `ErrNotDecomposable` 且不做任何修改；形成环时返回 `ErrCycle`，实体已销毁时返回 `ErrDeadEntity`。
- 销毁父节点时按层级的 `RemovePolicy`（`SetRemovePolicy`）处理子节点：`RemoveDetach`（默认）分离子节点并保留其局部变换，`RemoveDetachKeepWorld` 分离子节点并保留其世界变换，`RemoveCascade` 销毁整棵子树。`DestroyWithPolicy(e, policy)` 可为单次调用指定策略。
- 层级导航与兄弟排序：`h.Index(e)` 返回 `e` 在父节点直接子列表中的 0-based 位置（根节点或无效实体返回 `-1`）；`h.MoveChild(child, index)` 将子节点移动到指定兄弟索引（无父节点返回 `ErrNoParent`，越界返回 `ErrIndexOutOfRange`）；`h.EachDescendant(e, fn)` 按确定性前序遍历所有严格后代且稳态零分配（支持重入及遍历期间修改）；`h.IsAncestor(a, e)` 判断 `a` 是否为 `e` 的严格祖先。
- 快照只包含已注册的组件：调用 `RegisterCodec[entities.Transform2D](w, "transform2d")` 才会保存局部变换。`WorldTransform2D` 是派生数据，无需编解码器，层级会根据恢复后的局部变换重新建立。

## 分组

实体可以归属于多个命名分组，成员信息保存在 `Groups` 组件中，并由 `World` 按确定性的生成顺序建立分组索引：

```go
world.AddToGroup(enemy, "enemies")
world.AddToGroup(enemy, "solid")

world.InGroup("enemies", func(e entities.Entity) bool {
	// 遍历期间销毁实体或移出分组均安全。
	return true
})
first, ok := world.FirstInGroup("enemies")
world.RemoveFromGroup(enemy, "solid")
```

- **按分组索引且零分配**：`World.InGroup(group, fn)` 与 `World.FirstInGroup(group)` 直接读取按分组维护的索引；索引会在 `AddToGroup`、`RemoveFromGroup`、`Set[Groups]`、`Remove[Groups]`、`Destroy`、`Clear`、`Reset` 与 `Restore` 时自动同步，无需全量扫描实体，稳态遍历零堆分配。
- **确定性生成顺序与修改安全**：即便槽位被回收或乱序加入分组，遍历仍严格按实体生成顺序进行。在 `InGroup` 回调内销毁或移除实体完全安全（遍历期间先打墓碑标记，退出循环后原地压缩）；遍历期间新加入的实体不会被当前进行中的调用访问。
- **世界快照**：注册 `RegisterCodec[entities.Groups](w, "groups")` 即可在快照中保存分组，`Restore` 会自动重建分组索引。

## 从 YAML 场景生成实体

`game/sceneformat` 可将自包含的 YAML 场景直接生成到 `*World` 中：`SpawnEntities` 仅附加局部变换与 `ObjectRef`，而 `SpawnEntitiesWith` 还会通过 `ComponentRegistry` 中声明的 `ComponentType.Spawn` 附加强类型 ECS 组件：

```go
type Health struct{ HP, Max int }

reg := sceneformat.NewComponentRegistry()
reg.MustRegister(sceneformat.ComponentType{
	Name: "health",
	Fields: []sceneformat.Field{
		{Name: "hp", Kind: sceneformat.FieldInt, Default: 10},
		{Name: "max", Kind: sceneformat.FieldInt, Default: 10},
	},
	Spawn: func(w *entities.World, e entities.Entity, fields map[string]any) error {
		entities.Set(w, e, Health{HP: fields["hp"].(int), Max: fields["max"].(int)})
		return nil
	},
})

spawned, err := sceneformat.SpawnEntitiesWith(doc, world, sceneformat.SpawnOptions{Components: reg})
```

- **生成前校验与默认值**：当 `SpawnOptions.Components` 非 nil 时，会在生成第一个实体之前校验每个对象上的所有组件并填充注册默认值（`ComponentRegistry.Resolve`）。仅用于校验文件的注册表可将 `ComponentType.Spawn` 留空。
- **确定性顺序**：实体按深度优先的文档顺序生成（父对象先于子对象，写入 `Transform2D`、`ObjectRef`，对象声明了 `groups` 时同时附加 `Groups` 并挂入 `Hierarchy2D`），同一对象内的组件按组件名升序执行 `Spawn`。隐藏图层的顶层对象会以隐藏状态生成（整棵子树在世界中不可见），但仍会正常运行 `Spawn`。
- **出错回滚**：若任一 `ComponentType.Spawn` 返回错误，本次调用期间已创建的实体会按逆序全部销毁（不影响 `w` 中原有实体），并返回包含图层名、对象 ID 与组件名的错误。
- **连接场景**：`sceneformat.SpawnConnected(doc, world, reg, ctx)` 会将 `reg` 传给 `SpawnEntitiesWith`，因此信号处理函数可以直接通过 `entities.Get` 读取强类型组件。

## 强类型世界资源

跨系统共享的世界级状态（分数、波次编号、随机数流、关卡边界）可以作为强类型资源保存在 `World` 上，每种 Go 类型至多保存一个值，零反射：

- `SetResource[T](w, v)` 在 `w` 上写入或覆盖类型 `T` 的世界资源（稳态覆盖零堆分配）。
- `Resource[T](w)` 返回指向已存值的 `(*T, bool)`，可直接原地读写。
- `RemoveResource[T](w)` 移除类型 `T` 的世界资源（若存在）。
- 世界资源在 `Clear()` 后保留（便于清空关卡实体时保留局内状态），在 `Reset()` 与 `Dispose()` 时清除。

```go
type Score struct {
	Points int `json:"points"`
}

entities.SetResource(world, Score{Points: 0})
if s, ok := entities.Resource[Score](world); ok {
	s.Points += 100
}
```

## 世界存档与加载

世界可序列化为确定性的 `WorldSnapshot` JSON 结构，并直接与 `game/save` 协同工作。

- `RegisterCodec[T](w, typeName)` 为组件类型 `T` 注册 JSON 编解码器；未注册的组件不会写入快照。
- `w.QueryCodec(with, without)` 按已注册的组件编解码器名称动态查询存活实体（从最小的 `with` 存储按确定性稠密顺序驱动，`with` 为空时按槽位索引升序遍历），全程零反射；`with` 或 `without` 中出现未注册名称时返回 `ErrUnknownCodec`。
- `RegisterResourceCodec[T](w, name)` 为世界资源类型 `T` 注册 JSON 编解码器；未注册的资源不会写入快照，资源编解码器名称空间与组件编解码器相互独立。
- `w.Snapshot()` 按槽位索引升序输出存活实体、按编解码器名称升序输出组件，并按资源编解码器名称升序把已注册资源写入 `WorldSnapshot.Resources`（带 `omitempty`，无已注册资源时保持原有 `{"entities":[...]}` 结构）。索引与代数完整保留，使组件中保存的 `Entity` 引用在恢复后依然有效。
- `w.Restore(snap)` 先把实体、组件与资源全部解码到临时世界再原子提交；若缺少任意组件或资源编解码器（`ErrUnknownCodec`）、资源名为空或重复（`ErrInvalidSnapshot`）或解码失败，原有实体与原有资源均保持完好。快照未包含的槽位（包括空快照）会保留递增后的代数，使 `Restore` 之前的旧句柄即便在重新生成实体后仍保持失效；回滚到更早代数时也会保留代数下限，避免销毁恢复后的实体时复用到回滚前已发出的代数。快照中未出现的资源会在提交时清除，确保回滚与旧版存档不会遗留过期世界状态。
- `SaveWorld(store, slot, w)` 与 `LoadWorld(store, slot, w)` 通过 `save.Store`（同时支持 `save.NewStorageStore` 和 `save.NewFileStore`，以及存档版本和迁移）保存和恢复世界。`LoadWorld` 在解码槽位时就检查快照，因此无法恢复的快照（未知的组件或资源编解码器、错误的父实体、无法解码的组件或资源）会回退到备份副本，其错误给出槽位名、行号和字段，例如 `data.entities[2].parent` 或 `data.resources[0].name`。

```go
_ = entities.RegisterCodec[Position](world, "position")
_ = entities.RegisterCodec[Velocity](world, "velocity")

store := save.NewStorageStore(cx.Storage(), "game")
if err := entities.SaveWorld(store, "slot1", world); err != nil {
	return err
}

fresh := entities.NewWorld()
_ = entities.RegisterCodec[Position](fresh, "position")
_ = entities.RegisterCodec[Velocity](fresh, "velocity")
if err := entities.LoadWorld(store, "slot1", fresh); err != nil {
	return err
}
```
## 组件变更检测

`World.ChangeTick` 返回一个观察点并开启变更日志；每次调用以及 `Scheduler.Step` 运行每个系统之前，时钟都会前进且从不回退，因此取得 tick 之后记录的变更总是带有更晚的 tick。`Store.Set` 为新组件记录 `ChangeAdded`，替换记录 `ChangeChanged`；`Mut` 会在返回指针前标记变更，`MarkChanged` 用于标记通过 `Get` 得到的指针写入。`AddedSince`、`ChangedSince`、`RemovedSince` 和底层的 `EachChange` 会按确定性顺序读取指定 tick 之后的日志。移除记录保留失效的实体句柄，组件指针为 nil。需要独立观察的系统应各自保存一个 tick，并在每次运行结束时重新取得。

日志是增量观察边界。现有 `Each*` 查询保持不变。日志只会被 `Clear` 和 `Reset` 清空；日志裁剪、快照、系统集合和由调度器自动维护的 last-run 游标留待后续工作。

## 条件系统

向 `Scheduler.AddSystem` 传入 `RunIf(func(*World) bool)`，即可在不改变确定性顺序的情况下按条件运行系统。

可以用 `Not`、`And` 与 `Or` 组合谓词。每个条件都会在对应系统执行前立即求值，因此跳过系统不会改变后续系统的顺序，`Step` 本身也仍然不分配内存。nil 条件始终成立，因此 `Not(nil)` 始终不成立；`And` 忽略 nil 条件，没有条件时成立；`Or` 同样忽略 nil 条件，没有条件时不成立。系统集合、状态进入/退出调度、状态作用域清理和 profiler 适配器留待后续工作。

## 排除过滤器

`Each1Without[A, X]` 会遍历带有 `A` 的实体，同时跳过带有排除组件 `X` 的实体，保留确定性的稠密迭代且不分配内存。`Each2Without[A, B, X]`、`Each3Without[A, B, C, X]`、`Each4Without[A, B, C, D, X]`、`Each5Without[A, B, C, D, E, X]` 与 `Each6Without[A, B, C, D, E, F, X]` 对更宽的查询做同样的事，仍从最小的包含存储驱动遍历。系统可用它排除死亡或休眠实体，无需在每个查询回调中重复判断。

## 可选查询组件

`Each1Opt[A, Opt]`、`Each2Opt[A, B, Opt]` 与 `Each3Opt[A, B, C, Opt]` 只遍历必需组件存储（从最小的必需存储驱动），在可选组件 `Opt` 存在时传入有效指针、缺失时传入 `nil`，避免逐实体 `Get` 查询且零堆分配。`Each1OptWithout[A, Opt, X]`、`Each2OptWithout[A, B, Opt, X]` 与 `Each3OptWithout[A, B, C, Opt, X]` 将可选组件与排除过滤器 `X` 组合使用。

## 并行查询与有序归约

对于只依赖实体自身组件与只读共享输入的重计算系统——例如 RTS 群体转向、鸟群（boids）、弹幕积分或骨骼动画采样——可以使用 `ParEach1`–`ParEach4` 与 `ParReduce1`–`ParReduce4` 确定性地利用多核。

- **确定性分块**：查询从最小的稀疏集合出发（数量相同时按类型参数顺序决胜），把它的稠密切片按 `ParOptions.ChunkSize`（默认 `DefaultParChunkSize`，即 64）切成固定大小的块。分块边界只取决于稠密顺序和 `ChunkSize`，绝不依赖 `Workers` 或 `runtime.GOMAXPROCS(0)`。
- **有序归约**：`ParReduce1`–`ParReduce4` 为每个块计算局部归约结果，并在任意工作协程数量下（包括 `Workers: 1` 和 `js/wasm`）按块编号升序依次调用 `combine` 合并非空块。由于浮点求值与合并顺序完全不依赖 goroutine 完成先后，结果在 `Workers: 1`、`2`、`4`、`8` 以及 Web 构建上逐位一致。
- **固定协程池与 Web 回退**：`ParOptions{Workers: 0}` 使用按 `runtime.GOMAXPROCS(0)` 设定的固定工作池（上限夹紧至 `max(64, GOMAXPROCS*2)`），复用任务描述符与归约缓冲区以实现稳态零堆分配（把捕获局部变量的闭包提到帧循环外部，可避免 Go 每帧分配闭包）。在 `js/wasm` 上，或 `Workers: 1`、或仅有一个分块时，直接在调用方 goroutine 内联执行，不启动协程也不分配内存。
- **适用范围**：回调只能读写传入给当前实体的组件指针（`*A`、`*B` 等），并可对其他存储做只读查询（`Get`、`Has`、`Alive`、`Count` 以及只读 `Each*`）。不要在并行回调中修改共享可变状态、写入其他实体的组件，或从共享的 `random.Stream` 取随机数。
- **拒绝结构变更**：在并行查询期间生成、销毁实体、增删组件、向 `World.Commands` 记录命令、注册钩子/编解码器或修改 `Hierarchy2D`，在开发构建中会立即 panic，在 `-tags release` 构建中会被安全拒绝（返回错误的方法会返回 `ErrParallelMutation`）。需要结构变更时，可通过 `ParReduce*` 收集实体（或标记组件字段），在并行查询返回后统一写入 `w.Commands()`。

RTS 群体转向示例（并行更新每个单位的速度与位置，再按确定性分块顺序收集到达单位并交由 `World.Commands` 延迟处理）：

```go
type UnitPos struct{ X, Y float64 }
type UnitSteer struct{ VX, VY, GoalX, GoalY, MaxSpeed float64; Arrived bool }

opt := entities.ParOptions{ChunkSize: 64}

// 1. 依据只读流场或障碍数据，并行独立更新每个单位的转向与位置。
entities.ParEach2(world, opt, func(_ entities.Entity, p *UnitPos, s *UnitSteer) {
	dx, dy := s.GoalX-p.X, s.GoalY-p.Y
	dist := math.Sqrt(float64(dx*dx) + float64(dy*dy))
	if dist < 2.0 {
		s.VX, s.VY, s.Arrived = 0, 0, true
		return
	}
	s.VX = (dx / dist) * s.MaxSpeed
	s.VY = (dy / dist) * s.MaxSpeed
	p.X += s.VX * dt.Seconds()
	p.Y += s.VY * dt.Seconds()
})

// 2. 按确定的分块顺序归约，随后串行排入延迟命令。
arrived := entities.ParReduce2(world, opt,
	func(e entities.Entity, _ *UnitPos, s *UnitSteer, acc []entities.Entity) []entities.Entity {
		if s.Arrived {
			return append(acc, e)
		}
		return acc
	},
	func(a, b []entities.Entity) []entities.Entity { return append(a, b...) },
)
cmds := world.Commands()
for _, e := range arrived {
	entities.RemoveLater[UnitSteer](cmds, e)
}
```

## 延迟命令

`w.Commands()` 返回世界所属的延迟命令缓冲区 `*Commands`，让查询回调和系统可以安全地生成、销毁实体或增删组件，而不在遍历期间修改存储。

- `c.Spawn(p)` 立即预留一个 `Entity` 句柄并排入延迟生成（可传入可选的 `*Prefab` `p`）。在 `ApplyCommands()` 执行之前，该句柄尚未存活（`Alive` 为 `false`，且 `Count`、`Each` 和 `Snapshot` 都不会包含它），但可以立即传给 `SetLater`、`RemoveLater`、`Destroy` 或写入其他组件。直接调用 `w.Spawn()` 永远不会复用已预留的槽位。
- `c.Destroy(e)`、`SetLater[T](c, e, v)`、`RemoveLater[T](c, e)` 与 `c.Defer(fn)` 按调用顺序记录命令。重复销毁同一个实体或销毁已死亡的实体在执行时都是安全的空操作。
- `w.ApplyCommands()` 按记录顺序执行所有待处理命令并返回执行的条数。执行期间（来自 `Defer` 回调或生命周期钩子）新记录的命令会追加到队尾，并在同一次 `ApplyCommands()` 返回前按先进先出顺序执行完毕。底层缓冲区在多次冲刷之间复用，稳态零堆分配。
- `Scheduler.Step` 会在每步结束时自动应用待处理命令。向 `Scheduler.AddSystem` 传入 `FlushAfter()` 可在该系统执行完后立即冲刷，使同一步中排在后面的系统立即看到结构变更。
- `Clear()`、`Reset()` 和 `Restore()` 会丢弃待处理命令，并递增预留槽位的代数，使被丢弃的句柄永不误指后续新生成的实体。

```go
_ = sched.AddSystem("combat", func(w *entities.World, _ time.Duration) {
	cmds := w.Commands()
	entities.Each2(w, func(e entities.Entity, p *Position, h *Health) bool {
		if h.HP <= 0 {
			cmds.Destroy(e)
			drop := cmds.Spawn(lootPrefab)
			entities.SetLater(cmds, drop, *p)
		}
		return true
	})
}, entities.FlushAfter())
```

## 生命周期钩子

注册钩子即可在实体和组件进入或离开世界时及时释放引擎资源（精灵、音频声道、物理刚体等）或触发响应：

- `w.OnSpawn(fn)` 在实体通过 `World.Spawn`、`Prefab.Spawn` 或 `Commands.Spawn` 生效而存活时触发。
- `w.OnDestroy(fn)` 在存活实体被销毁时触发。
- `entities.OnAdd[T](w, fn)` 在实体首次附着组件 `T` 时触发（用 `Set` 覆盖已有组件 `T` 不会触发 `OnAdd`）。
- `entities.OnRemove[T](w, fn)` 在组件 `T` 通过 `Remove` 或 `World.Destroy` 被移除时触发。

每次注册都会返回一个幂等的 `remove` 取消函数。钩子按注册顺序执行：

- **销毁顺序**：销毁实体时先为其每个组件运行 `OnRemove`，再运行 `OnDestroy`。在 `Hierarchy2D` 的 `RemoveCascade` 策略下，后代节点先于父节点执行 `OnRemove` 和 `OnDestroy`（同级保持子节点顺序）；在 `RemoveDetach` 和 `RemoveDetachKeepWorld` 策略下，子节点保持存活，仅被销毁的父节点触发移除与销毁钩子。
- **查询安全**：钩子绝不会在同一种组件的存储正在被查询时运行（`Store.Each`、`Each1`–`Each6`、`Each1Without`–`Each6Without`、`Each1Opt`–`Each3Opt`、`Each1OptWithout`–`Each3OptWithout`、`Each1Slice`–`Each3Slice`）。若回调直接修改了正在遍历的存储，相关钩子会延后到该查询退出时按因果顺序执行。
- **批量状态切换**：`Restore`、`Clear`、`Reset` 和 `Dispose` **不会**触发钩子；已注册在 `w` 上的钩子在 `Clear`、`Reset` 和 `Restore` 之后继续保持有效。

## 模拟细节层级（LOD）

成千上万的群体单位在远离所有摄像机时不需要全速模拟。`entities` 提供为每个实体选择层级的确定性工具；游戏把结果存入 `LOD` 组件，并自行决定哪些系统跳过或降频处理远处层级，因此必须看到所有实体的系统（宽相位、生命值、网络复制）不受影响。

- `NearestViewerDistance(x, y, viewers)` 返回到最近 `Viewer` 的距离，没有观察者时返回 `math.MaxFloat32`。
- `ResolveLOD(current, distance, bands, hysteresis)` 把距离映射到 `MaxDistance` 能覆盖它的最近 `LODBand` 的 `Level`，超出所有分段时取最远分段。分段可以按任意顺序给出。`hysteresis` 是实体在切换层级前必须越过边界的距离比例，站在边界上的实体不会每步来回切换。该函数不分配内存。
- `LOD` 是承载 `Level`、`Previous`、`Steps`（自实体上次更新以来经过的固定步数）、`LastDistance` 与 `Pending`（自上次更新以来累计的 dt）的组件。

`LODSystem` 为所有携带 `LOD` 的实体解析层级，并可按层级节奏运行逐实体模拟：

```go
lod := entities.NewLODSystem(entities.LODSystemOptions{
	Bands:      []entities.LODBand{{MaxDistance: 30, Level: 0}, {MaxDistance: 80, Level: 1}, {MaxDistance: 200, Level: 2}},
	Hysteresis: 0.1,
	Caps:       []int{200, 400}, // 0 层最多 200 个，1 层最多 400 个；2 层不设上限
	Cadence:    []int{1, 2, 4},  // 0 层每步，1 层每 2 步，2 层每 4 步
})
_ = sched.AddSystem("lod", func(w *entities.World, _ time.Duration) {
	lod.Update(w, viewers) // 每步只读取一次观察者列表
})
_ = sched.AddSystem("crowd", func(w *entities.World, dt time.Duration) {
	lod.Simulate(w, dt, func(w *entities.World, e entities.Entity, lod *entities.LOD, dt time.Duration) {
		// 只为本步到期的实体执行转向和移动
	})
}, entities.After("lod"))
```

- `Update(w, viewers)` 用最近观察者测量每个实体，按配置的滞后阈值运行 `ResolveLOD`，然后在距离之后应用上限：某一层数量超过上限时，最远的实体降一层，距离相同时较大的 `Entity` 句柄先降，因此结果与存储顺序无关。`Caps` 中为零或负的项以及超出切片长度的层级表示不设上限。可用 `Position` 覆盖测量位置；默认使用实体的 `Transform2D`，没有该组件的实体被跳过。`Update` 只访问携带 `LOD` 的实体，因此游戏在生成实体时显式接入。
- `Simulate(w, dt, fn)` 对每个按层级到期的实体调用一次 `fn`，传入该实体自上次更新以来累计的 dt。`Steps` 与 `Pending` 保存在 `LOD` 组件里，因此层级变化时累计 dt 会恰好传递一次——实体既不会冻结也不会跳跃——进入更快节奏的实体会立即到期。低于配置节奏的 `dt` 会被累加，所以按 `dt` 积分的系统覆盖的模拟时间与全速系统相同。
- 游戏用 `RegisterCodec[entities.LOD](w, "lod")` 注册后，`LOD` 状态会随 `WorldSnapshot` 保存，重新加载的世界按原节奏继续，而不是让每个实体重新计时。步数计数与累计 dt 都是组件数据，不依赖存储顺序或随机数。
- `LOD` 实体的累计 dt 以纳秒计，序列化为一个 JSON 数字。生成顺序与观察者位置一致时回放结果一致。`pkg/entities` 中的 `BenchmarkCrowd5000FullRate` 与 `BenchmarkCrowd5000LOD` 对比全速更新与该路径；降频路径执行的逐实体更新更少，是在手机级帧预算下几百与几千智能体之间的差别。

```go
bands := []entities.LODBand{{MaxDistance: 30, Level: 0}, {MaxDistance: 80, Level: 1}, {MaxDistance: 200, Level: 2}}
entities.Each2[Position, entities.LOD](world, func(e entities.Entity, p *Position, lod *entities.LOD) bool {
	d := entities.NearestViewerDistance(float32(p.X), float32(p.Y), viewers)
	if next := entities.ResolveLOD(lod.Level, d, bands, 0.1); next != lod.Level {
		lod.Previous, lod.Level = lod.Level, next
	}
	lod.LastDistance = d
	return true
})
```

## 网络复制

若要在服务端和客户端之间自动复制整个 `World` 而无需手写实体生成与组件同步胶水代码，可使用 `github.com/nsgo-dev/nsgo-game/pkg/online/netplay/worldsync`（详见 [netplay](netplay.md#实体世界复制worldsync)）。在服务端与客户端注册相同的 `uint16` 种类到 `*entities.Prefab` 映射（或用 `netplay.ParseReplicationYAML` 和 `worldsync.PrefabsFromDocument` 加载 `net/replication.yaml`），用 `worldsync.Sync[T]` 声明要同步的组件，在服务端调用 `WorldReplicator.Spawn`，在客户端调用 `WorldMirror.Poll`：

- 同步组件优先使用二进制 `worldsync.LayoutCodec[T]` 或匹配的 `netplay.LayoutDocument` 量化布局编解码器，没有时自动回退到世界通过 `entities.RegisterCodec[T]` 注册的组件编解码器。
- 未用 `worldsync.Sync[T]` 注册的组件（如仅客户端使用的特效或音频句柄）始终保持本地，不会被网络快照覆盖。
- 在服务端通过 `WorldReplicator.Despawn` 或 `world.Destroy` 销毁实体时，会自动从 `ServerWorld` 移除并在所有客户端销毁对应的镜像实体。
