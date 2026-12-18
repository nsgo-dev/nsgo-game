---
title: stats
description: 属性、修正值、限时效果、叠加和免疫。
group: 界面与玩法
order: 65
---

`game/stats` 保存实体的玩法属性与确定性玩法效果：带名字的基础值、加法/乘法/覆盖修饰符、瞬时与周期性基础值变化、叠层规则、授予玩法标签、免疫、持续条件抑制以及随机概率。任何改动都会立即重新计算数值，所有计时均按固定步数计数，使暂停、回放与回滚保持精确一致。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/stats"
```

## 属性表

`Sheet` 按定义顺序保存一个实体的属性：

```go
hero, err := stats.NewSheet(
	stats.Def{Name: "health", Base: 100, Min: stats.Float(0), Max: stats.Float(100)},
	stats.Def{Name: "attack", Base: 12},
	stats.Def{Name: "speed", Base: 5, Min: stats.Float(0), Max: stats.Float(20)},
)

hero.Value("attack") // 12
hero.SetBase("attack", 14)
```

`Value` 读取缓存值，从不重新计算。`Lookup` 同时报告属性是否存在，`Base` 返回修饰前的值，`Stats` 列出属性名。零值 `Sheet` 可直接用 `Define` 定义属性。

## 修饰符及其叠加规则

`Modifier` 指定一个属性、一个 `Op` 和一个数值。每个修饰符都从一个来源添加，来源是自由格式的标签，例如 `"equip:weapon"` 或 `"buff:haste"`：

| Op | YAML | 作用 |
| --- | --- | --- |
| `OpAdd` | `add` | 把数值加到基础值上 |
| `OpMul` | `mul` | 在所有加法之后乘以该数值 |
| `OpOverride` | `override` | 替换结果，忽略所有加法和乘法 |

属性值为：

```
clamp((基础值 + 所有 add 之和) × 所有 mul 之积)
```

属性上存在任何覆盖修饰符时，值改为 `clamp(覆盖值)`：`Priority` 最高的覆盖修饰符生效，优先级相同时取最后添加的那个。`clamp` 在设置了 `Min`、`Max` 时应用这两个边界，对覆盖值同样生效。除了在优先级相同的覆盖修饰符之间决胜外，添加顺序只影响浮点舍入：加法和乘法按添加顺序计算，所以 `0.1 + 0.2 + 0.3` 与 `0.3 + 0.1 + 0.2` 的最后一位可能不同。需要比较时请带容差。溢出 `float64` 的和或积会饱和到同号的最大有限值，因此属性值始终有限，并且在边界之内。

| 基础值 | 修饰符 | 值 |
| --- | --- | --- |
| 10 | add 5、add 3、add −2 | 16 |
| 10 | mul 2、mul 1.5 | 30 |
| 10 | mul 2、add 5、mul 1.5、add 3 | (10 + 8) × 3 = 54 |
| 10 | add 5、override 7、mul 3 | 7 |
| 10 | override 1（优先级 5）、override 2（优先级 9） | 2 |
| 10，max 25 | mul 3 | 25 |

```go
sword, _ := hero.Add("equip:weapon", stats.Modifier{Stat: "attack", Op: stats.OpAdd, Value: 8})
hero.Add("equip:ring", stats.Modifier{Stat: "attack", Op: stats.OpMul, Value: 1.5})
hero.Value("attack") // (14 + 8) × 1.5 = 33

hero.Remove(sword)               // 按 ID 移除一个修饰符
hero.RemoveSource("equip:ring")  // 移除某个来源的全部修饰符与效果
hero.Clear()                     // 移除全部修饰符与效果
```

`Add` 拒绝未知属性（`ErrUnknownStat`）、未知运算（`ErrInvalidOp`）以及 NaN 或无穷大的数值（`ErrInvalidValue`）。`Modifiers` 按添加顺序列出表上的修饰符，包括各自的 ID、来源和剩余步数。

## 按固定步长计时的修饰符

`AddTimed` 添加一个持续若干次 `Step` 调用的修饰符。在每次 `gameloop.Loop` 更新中调用一次 `Step`；修饰符恰好在添加后的第 n 次 `Step` 中被移除，属性也在同一步内重新计算：

```go
hero.AddTimed("buff:haste", stats.Modifier{Stat: "speed", Op: stats.OpMul, Value: 2}, 180)

loop := &gameloop.Loop{Rate: 60, Update: func(dt time.Duration) {
	hero.Step() // 加速在第 180 次更新时结束：60 Hz 下为 3 秒
}}
```

由于按步数而非时长计时，循环暂停时所有增益与周期效果一起暂停，回放时也在同一步结束。`Remaining(id)` 返回修饰符剩余的步数（无时限的为 0），`Steps` 返回 `Step` 已运行的次数。

## 玩法效果

`Effect` 以数据描述从某个来源施加的瞬时、定时或永久效果：

- **瞬时（`kind: instant`）**：直接修改属性基础值一次（设置了 `min`/`max` 时按边界钳制），不留在属性表上。`Apply` 返回单调递增的 `EffectHandle` 供外观提示去重。
- **定时（`kind: timed`，`steps > 0`）** 与 **永久（`kind: infinite`）**：留在属性表上，直到到期或通过 `RemoveEffect`、`RemoveEffectsByTag`、`RemoveSource`、`Clear` 移除。
  - 无 `period` 时，按叠层数缩放修饰符（`add` 乘以层数，`mul` 连乘层数次，`override` 保持不变），移除或到期时属性值精确还原。
  - `period > 0` 时，每次周期跳动按层数修改属性基础值；设置 `tickOnApply: true` 还会在施加时立即跳动一次。

```go
poison := stats.Effect{
	Name:      "poison",
	Kind:      stats.EffectTimed,
	Steps:     300, // 60 Hz 下 5 秒
	Period:    60,  // 1 秒周期 -> 共 5 跳
	GrantTags: []string{"status.debuff.poison"},
	Stacking: &stats.Stacking{
		Limit:     3,
		By:        stats.StackBySource,
		OnReapply: stats.ReapplyRefresh,
		Period:    stats.PeriodKeep,
		OnExpire:  stats.ExpireOne,
	},
	Modifiers: []stats.Modifier{{Stat: "health", Op: stats.OpAdd, Value: -5}},
}
handle, err := target.Apply("hero-1", poison)
```

`Apply` 按固定、确定性的顺序执行检查：

1. **校验**：配置非法时返回 Go 错误且不改动属性表。
2. **免疫（`immuneTo`）**：若表上任意生效且未被抑制的效果的 `immuneTo` 标签查询匹配新效果的 `tags` 或 `grantTags`，则拒绝（`RefuseImmune`）。
3. **施加条件（`require`）**：施加时针对目标属性表的当前标签检查一次；不满足则拒绝（`RefuseRequirement`）。
4. **叠层上限（`stacking.limit`）**：若已达层数或实例数上限且 `atLimit` 为 `refuse`（默认），则拒绝（`RefuseStackLimit`）；若 `atLimit` 为 `reapply`，则继续检查 `chance` 并在不增加层数的前提下更新已有实例。
5. **概率（`chance`）**：仅在免疫、条件与叠层检查全部通过后才从 `Sheet.Random`（`*random.Stream`）抽样，被拒绝的施加绝不消耗随机数。

被拒绝的施加发出 `EventEffectRefused` 并返回 `(0, nil)`。

### 叠层规则

为定时或永久效果配置 `stacking` 时：

- `by`：`target`（默认）按效果名合并所有来源的层数；`source` 按 `(效果名, 来源)` 分别独立计数。
- `limit`：最大层数（`onReapply: separate` 时为最大独立实例数）。
- `onReapply`：`refresh`（默认，重置剩余步数为 `steps`）、`extend`（累加 `steps`）、`keep`（保持剩余步数不变）或 `separate`（在 `limit` 内创建独立实例）。
- `atLimit`：`refuse`（默认，溢出时发出 `EventEffectRefused` 与 `RefuseStackLimit`）或 `reapply`（保持层数或实例数不变，按 `onReapply` 更新持续时间——`separate` 模式下刷新剩余步数最少的实例——并发出 `EventEffectRefreshed`）。
- `period`：合并叠层或达上限再次施加时控制周期计时：`keep`（默认，保持当前倒计时）或 `reset`（重置为完整 `period`）。
- `onExpire`：定时效果到期时的行为：`all`（默认，一次清除全部层数）或 `one`（减少 1 层并重置持续时间为 `steps`，直到最后 1 层到期）。

省略 `stacking` 时，每次 `Apply` 添加一份独立拷贝（与版本 1 行为一致）；`Refresh(source, effect)` 以一次原子重算替换该 `source` 的全部修饰符与效果。

### 单步执行顺序与抑制

`Sheet.Step` 每步按同一文档化顺序推进所有定时修饰符和玩法效果：

1. **到期（Expire）**：递减剩余步数；若周期效果在到期步恰好到达跳动点且未被抑制且 `ongoing` 成立，则先执行该次跳动，再执行到期（或按 `onExpire: one` 减 1 层）。因此 300 步、周期 60 步的中毒恰好跳动 5 次。
2. **评估 `ongoing`**：`ongoing` 查询变为假时抑制效果（卸下修饰符、移除 `grantTags` 与免疫并暂停周期计数，但持续时间继续倒数）；重新为真时恢复效果，并将下一次跳动设为完整 `period` 步之后，防止来回切换条件刷跳数。
3. **周期跳动（Tick periods）**：推进其余生效且未被抑制的周期效果，按层数修改基础值。
4. **重算（Recompute）**：按定义顺序重算脏属性并触发 `OnChange`，随后投递排队的 Go 钩子与 `OnEffect` 事件。

### 标签、钩子、事件、外观提示与快照

- **标签**：`Sheet.AddTag`、`Sheet.RemoveTag`、`Sheet.HasTag`、`Sheet.ActiveTags` 管理显式标签与效果授予的标签，并支持层级匹配（`status.debuff.poison` 匹配 `status.debuff`）。将 `Sheet.Tags` 绑定到 `*tags.Container` 可将表上所有标签与生效中的 `grantTags` 同步到共享的 [tags](tags.md) 容器。
- **事件**：`Sheet.OnEffect` 接收 `EventEffectApplied`、`EventEffectTicked`、`EventEffectStacked`、`EventEffectRefreshed`、`EventEffectSuppressed`、`EventEffectResumed`、`EventEffectExpired` 与 `EventEffectRefused`。
- **Go 钩子**：保持 YAML 模式精简，通过 `Sheet.SetEffectHook(effectName, fn)` 按效果名挂载自定义 Go 逻辑。
- **外观提示与回滚**：`EffectEvent.CueEvents(target)` 生成以 `(效果句柄, 步数)` 去重的 [`cues.Event`](cues.md)，回滚重演不会重复触发受击闪光；回滚后调用 `player.Reconcile(sheet.ActiveCues(target), sheet.Steps())` 可保持循环特效不重启。
- **快照**：`Sheet.Snapshot` / `Sheet.Restore`（以及供 `save.Game` 使用的 `Sheet.SavePart`）保存基础值、独立修饰符、生效效果（句柄、层数、剩余步数、周期计时、跳数、抑制状态）、显式标签、计数器及 `Sheet.Random` 状态。

## 变化通知

每个值发生变化的属性，都会在引起变化的调用之后按定义顺序调用一次 `OnChange`：

```go
hero.OnChange = func(c stats.Change) {
	if c.Stat == "health" && c.New == 0 {
		die()
	}
}
```

修饰符变了但值没变的属性不会报告。`OnChange` 内部可以继续修改属性表，例如让一个属性跟随另一个属性；这些改动会在发起它们的调用返回之前完成重新计算和报告。

## 属性文件

属性定义和效果写在带版本号的 YAML 文件中（`version: 1` 或 `version: 2`），方便策划在评审中调整数值：

```yaml
version: 2
stats:
  - name: health
    base: 100
    min: 0
    max: 100
  - name: attack
    base: 12
  - name: speed
    base: 5
    min: 0
    max: 20
effects:
  - name: fireball-hit
    kind: instant
    tags:
      - element.fire
    modifiers:
      - stat: health
        op: add
        value: -25
  - name: poison
    kind: timed
    steps: 300
    period: 60
    chance: 0.75
    grantTags:
      - status.debuff.poison
    require:
      none:
        - status.dead
    ongoing:
      none:
        - status.cleanse
    stacking:
      limit: 3
      by: source
      onReapply: refresh
      period: keep
      onExpire: one
    modifiers:
      - stat: health
        op: add
        value: -5
  - name: fire-ward
    kind: timed
    steps: 180
    grantTags:
      - status.buff.fire-ward
    immuneTo:
      any:
        - element.fire
        - status.debuff.burn
```

```go
file, err := stats.Parse(data)
hero, err := file.NewSheet()
poison, _ := file.Effect("poison")
hero.Apply("spider", poison)
```

`Parse` 同时支持版本 1（扁平 `immuneTo` 列表）与版本 2（完整玩法效果与标签查询），拒绝未知字段、不支持的 `version`、多余 YAML 文档、重复或空名、非法标签或查询、非有限数值、`min` 大于 `max`、负 `steps`/`period`、冲突的 `kind`/`steps`/`period`/`tickOnApply`/`stacking`/`chance`、未知运算以及引用未定义属性的修饰符。`Encode` 以固定字段顺序和 2 空格缩进输出，解析后再编码可逐字节还原。

| 字段 | 类型 | 含义 |
| --- | --- | --- |
| `version` | int | 模式版本，`1` 或 `2` |
| `stats[].name` | string | 唯一的属性名 |
| `stats[].base` | number | 修饰前的值 |
| `stats[].min`、`stats[].max` | number，可选 | 修饰与基础值改动后应用的边界 |
| `effects[].name` | string | 唯一的效果名 |
| `effects[].kind` | `instant`、`timed` 或 `infinite`，可选 | 持续策略（省略时 `steps > 0` 为定时，`0` 为永久） |
| `effects[].steps` | int，可选 | 定时效果持续的固定步数（`timed` 须 > 0，`instant`/`infinite` 为 0） |
| `effects[].period` | int，可选 | 周期基础值跳动的固定步长间隔（0 表示非周期） |
| `effects[].tickOnApply` | bool，可选（v2） | 施加时立即执行一次周期跳动（须设置 `period > 0`） |
| `effects[].chance` | `[0, 1]` 数值，可选（v2） | 在免疫、条件与叠层通过后从 `Sheet.Random` 抽样的概率 |
| `effects[].cue` | 标签，可选（v2） | 由 `EffectEvent.CueEvents` 触发并由 `Sheet.ActiveCues` 追踪的玩法提示标签（如 `cue.status.burning`） |
| `effects[].tags` | 标签列表，可选（v2） | 标识效果本身的玩法标签（供 `immuneTo` 与提示匹配） |
| `effects[].grantTags` | 标签列表，可选 | 效果生效且未被抑制期间授予属性表的玩法标签 |
| `effects[].require` | 标签查询，可选（v2） | 施加时检查一次的 `{all, any, none}` 标签查询 |
| `effects[].ongoing` | 标签查询，可选（v2） | 每步评估的 `{all, any, none}` 标签查询，为假时抑制效果 |
| `effects[].immuneTo` | 标签查询（v2）或标签列表（v1），可选 | 生效期间拒绝匹配该查询的新效果 |
| `effects[].stacking` | 映射，可选（v2） | `{limit, by, onReapply, atLimit, period, onExpire}` 叠层规则 |
| `effects[].modifiers[].stat` | string | 上面定义的某个属性 |
| `effects[].modifiers[].op` | `add`、`mul` 或 `override` | 改变属性的方式 |
| `effects[].modifiers[].value` | number | 加数、乘数或覆盖值 |
| `effects[].modifiers[].priority` | int，可选 | 覆盖优先级，最高者生效 |
