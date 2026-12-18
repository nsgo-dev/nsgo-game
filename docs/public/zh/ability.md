---
title: ability
description: 带消耗、冷却、选取目标、充能和连段的技能。
group: 界面与玩法
order: 66
---

`github.com/nsgo-dev/nsgo-game/pkg/ability` 运行玩法技能：消耗、冷却、充能、施法与引导时间、标签查询（`requires`、`blockedBy`、`cancels`）以及对自身或目标施加的玩法效果，由 [input](input.md) 动作触发，并按 [`gameloop.Loop`](loop.md) 的固定步长逐步推进。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/ability"
```

## 技能集

技能定义在带版本号的 YAML 文件中（`version: 1` 或 `version: 2`）。版本 2 用玩法 [tags](tags.md) 查询取代字符串 `conditions`，并支持声明技能生效时施加的 [`stats`](stats.md) 效果；版本 1 文件仍可按原样加载：

```yaml
version: 2
abilities:
  - id: fireball
    name: ability.fireball
    action: cast
    costs:
      - resource: mana
        amount: 20
    cooldown: 2s
    castTime: 500ms
    tags: [ability.spell, ability.fire]
    requires:
      all:
        - status.grounded
    blockedBy:
      any:
        - status.debuff.stun
        - status.debuff.silence
    effects:
      - effect: burn
        to: target
      - effect: haste
        to: self
    params:
      basePower: 40
      scaling.int: 1.25
  - id: dash
    action: dash
    cooldown: 250ms
    charges: 3
    recharge: 4s
    tags: [ability.movement]
    blockedBy:
      any:
        - status.debuff.stun
    cancels:
      any:
        - ability.spell
  - id: drain
    action: drain
    trigger: hold
    costs:
      - resource: mana
        amount: 5
    cooldown: 6s
    channelTime: 3s
    tickInterval: 500ms
    tags: [ability.spell, ability.channel]
```

| 字段 | 含义 |
| --- | --- |
| `id` | 在技能集内唯一：ASCII 字母、数字、`_`、`-` 和 `.`，最多 64 字节 |
| `name` | 可选的显示名称或本地化键 |
| `action` | 触发它的输入动作；为空表示只能由代码通过 `TryActivate` 或 `TryActivateOn` 触发 |
| `trigger` | `press`（默认）在动作刚按下的那一步尝试；`hold` 在按住的每一步都尝试，松开时取消施法或引导 |
| `costs` | 每次使用消耗的资源，每种资源只出现一次，`amount` 为正数 |
| `cooldown` | 两次使用之间的最短间隔，从技能生效的那一步开始计；即使还有充能也会生效 |
| `charges` | 可储存的使用次数，省略时为 1，最多 99；多于 1 时需要 `recharge` |
| `recharge` | 恢复一次已用充能所需的时间；已用的充能逐个恢复 |
| `castTime` | 技能生效前的施法时间 |
| `channelTime` | 技能生效后的引导时间 |
| `tickInterval` | 引导的跳数间隔；需要 `channelTime` 且不能超过它 |
| `conditions` | 仅版本 1：开始及持续施法/引导时必须全部成立的条件名（`!name` 取反）；版本 2 由 `requires` 和 `blockedBy` 取代 |
| `tags` | 版本 2：技能生效期间携带的玩法标签，供其他技能的 `blockedBy` 与 `cancels` 匹配 |
| `requires` | 版本 2：激活及持续施法/引导时施法者标签必须满足的 `{all, any, none}` 标签查询 |
| `blockedBy` | 版本 2：匹配时阻止激活（`ReasonBlocked`）或打断当前施法/引导的 `{all, any, none}` 标签查询 |
| `cancels` | 版本 2：针对当前正在施法/引导技能的 `tags` 匹配的 `{all, any, none}` 标签查询；匹配且自身未被阻止时先取消当前技能再启动本技能 |
| `effects` | 版本 2：施法完成时施加的 `{effect, to: self \| target}` 属性效果列表 |
| `cues` | 版本 2：技能触发及施法/引导期间触发的玩法提示标签 |
| `params` | 可选的游戏自定义数值参数映射（键为最多 64 字节的 ASCII 字母、数字、`_`、`-`、`.`，值为有限 `float64`，最多 256 项）；引擎不解释其语义，并在 `Parse`、`Encode`、`Clone` 以及 `Caster.Param`/`Params` 中完整保留 |

时长使用 Go 时长字符串（`500ms`、`1m30s`），范围 0 到 24h。`ability.Parse` 拒绝未知字段、重复键与重复 ID、不支持的版本、版本不匹配的字段（v2 中的 `conditions` 或 v1 中的标签/效果字段）以及越界值；`ability.Encode` 按固定顺序写出字段，时长写成规范形式（`1500ms` 写为 `1.5s`），`Parse` 读回其输出得到相同的 `Set`。

## Caster

`Caster` 运行一个角色的技能。用技能集和循环速率创建它，绑定 `Resources`、`Sheet`、`Effects` 与 `Source`，然后在每一步推进输入之后调用一次 `Update`：

```go
set, err := ability.Parse(abilityData)
if err != nil {
	return err
}
statsFile, err := stats.Parse(statsData)
if err != nil {
	return err
}
heroSheet, err := statsFile.NewSheet()
if err != nil {
	return err
}
hero, err := ability.NewCaster(set, 60) // 与 gameloop.Loop 的 Rate 相同
if err != nil {
	return err
}
hero.Resources = ability.Pool{"mana": 100, "stamina": 50}
hero.Sheet = heroSheet
hero.Effects = statsFile
hero.Source = "hero-1" // 用于 by: source 叠层

hero.TryActivateOn("fireball", enemySheet)

loop := &gameloop.Loop{Rate: 60, Update: func(dt time.Duration) {
	actions.Step()
	hero.Update(actions)
	heroSheet.Step()
	enemySheet.Step()
}}
```

`Update` 接受任何带 `Pressed` 和 `JustPressed` 的输入，例如 `*input.Actions`、回放或网络输入；传 `nil` 时只推进计时器、不读取输入。代码用 `TryActivate(id)` 或 `TryActivateOn(id, target)` 触发技能，返回 `ReasonOK` 或未能触发的原因：`ReasonUnknown`、`ReasonBusy`、`ReasonCooldown`、`ReasonNoCharges`、`ReasonBlocked`、`ReasonCondition` 或 `ReasonCost`，按此顺序检查。`CanActivate(id)` 返回同样的原因但不改变任何状态，可用于把按钮置灰。

同一时间最多只有一个技能在施法或引导。它的过程是：

1. 触发时检查是否忙碌（若 `cancels` 匹配当前活动技能的 `tags` 则允许取消）、冷却、充能、`blockedBy`、`conditions`/`requires` 和消耗。若取消了前一个技能，先发送它的 `EventCanceled`，再发送新技能的 `EventStarted`。
2. 施法持续 `castTime`，此时还不消耗任何东西。命中 `blockedBy` 会以 `ReasonBlocked` 打断，条件或 `requires` 不再成立会以 `ReasonCondition` 打断，`Cancel` 会停止它（`EventCanceled`），都不消耗任何资源。
3. 施法完成时扣除消耗和一次充能，开始冷却，按声明顺序施加 `effects`（`to: self` 施加到 `Caster.Sheet`，`to: target` 施加到传给 `TryActivateOn` 的目标表），并发送 `EventActivated`。若此时消耗已不够，则改为以 `ReasonCost` 打断。没有施法时间的技能在触发的那一步完成这一切。
4. 随后引导持续 `channelTime`，每隔 `tickInterval` 发送 `EventChannelTick`，结束时发送 `EventChannelEnded`。命中 `blockedBy`、条件/`requires` 失效、`Cancel`、被其他技能的 `cancels` 取消，或松开 `hold` 动作都会提前停止它。

`EventCooldownEnded` 和 `EventChargeRestored` 报告计时结束。`OnEvent` 中可以调用 `TryActivate`、`TryActivateOn` 或 `Cancel`，例如在技能生效时衔接后续技能；由此产生的事件排在当前事件之后。在 `OnEvent` 中调用 `Reset` 或 `Restore` 时，调用之前已经发生的事件仍会送达；若该调用发生在 `Update` 期间，`Update` 随后会按重置或恢复后的状态读取输入。

`Status(id)` 以步数报告充能、剩余冷却与恢复时间以及施法或引导进度，`Duration(steps)` 把步数换算成游戏时间，用于冷却条。`Active()` 报告当前正在施法或引导的技能。`Param(id, name)` 与 `Params(id)` 从施法者持有的技能集副本中读取技能的数值 `params`（与 `Def.Param` 及 `Def.Clone`/`Set.Clone` 对应）。

### 消耗、条件与标签

`Resources` 是带 `Amount` 和 `Spend` 的接口，因此消耗可以直接使用游戏自己的属性。`ability.Pool` 是现成的基于 map 的实现。一次使用的所有消耗都先检查，再统一扣除。`Resources` 为 nil 时，有消耗的技能无法触发。

版本 1 技能集通过 `Condition` 评估字符串条件（`Condition` 为 nil 时所有条件视为假）。版本 2 技能集的 `requires` 和 `blockedBy` 从 `Caster.Sheet`（含生效玩法效果授予的 `grantTags`）与 `Caster.Tags`（`*tags.Container`）读取当前标签并执行层级匹配（`status.debuff.stun` 匹配 `status.debuff`）；判断是否取消当前技能时，`blockedBy` 也会检查当前活动技能的 `tags`。

## 确定性

`NewCaster` 按其速率把每个时长换算为整数步（向上取整），所有计时器都按整数步计数。60 Hz 时 `gameloop.Loop` 的 `dt` 是 16,666,666 ns，累加它要 121 步才达到 2 s；而 `Caster` 中 2 s 的冷却恰好是 120 步。在一步之内，`Update` 先按技能集顺序推进所有冷却和充能，再推进当前的施法或引导，最后读取输入，因此冷却在某一步结束的技能在同一步就能再次使用。多个技能共用一个动作时，按技能集顺序尝试，第一个成功触发的生效，这样可以用条件或标签查询在它们之间选择。

因此相同步上的相同输入在任何机器上都会在相同步产生相同事件。`Snapshot` 返回一个 `State`（以步数记录，带 JSON 和 YAML 标签），用于存档、回滚和回放，`Restore` 将其恢复，并拒绝来自其他技能集或速率的状态（施法中途恢复时可调用 `SetTarget` 重新绑定目标属性表）。`Update` 不分配内存。

## 外观提示

技能与 [`stats`](stats.md) 效果均不包含渲染和音频代码。可在版本 2 技能集（`cues: [cue.hit.fire]`）和属性效果（`cue: cue.status.burning`）中声明提示标签，在 [cues](cues.md) 文件中将其映射到粒子、声音、镜头震动、闪烁和动画，并在客户端使用 `cuefx.Runner.WatchCaster` / `WatchSheet` 订阅（或通过 `Caster.CueEvents`、`Caster.ActiveCues` 与 `stats.EffectEvent.CueEvents` 手动分发）。
