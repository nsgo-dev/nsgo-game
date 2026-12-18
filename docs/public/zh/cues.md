---
title: cues
description: 用粒子、声音和震动响应玩法事件。
group: 界面与玩法
order: 67
---

`github.com/nsgo-dev/nsgo-game/pkg/cues` 将玩法表现映射保存在有版本的 YAML 文件中，玩法代码只写提示标签，从不引用资源。包本身负责确定性的解析和提示生命周期记录，不依赖任何渲染或音频代码，因此无头模拟和专用服务器可以链接 `pkg/cues` 而不会引入客户端媒体代码。

客户端侧的表现执行（订阅 `ability.Caster` 与 `stats.Sheet`、复用 `particles.Emitter` 对象池、管理循环音效、镜头震动与精灵闪烁）位于 `github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx`。

```yaml
version: 1
cues:
  - tag: cue.hit.fire
    once: true
    particles:
      file: fx/hit.yaml
      attach: chest
      offset:
        x: 0.5
        "y": -1
    sound:
      file: sfx/hit.yaml
    shake:
      amplitude: 0.5
      duration: 100ms
    flash:
      color: '#ff8800'
      duration: 50ms
  - tag: cue.status.burning
    whileActive: true
    particles:
      file: fx/burning.yaml
    sound:
      file: sfx/burning.yaml
      loop: true
    animation: burning
```

每个提示都有唯一的点分隔 `tag`，设置 `once`、`whileActive` 之一或两者，并至少声明一个处理器：`particles`（特效或发射器文件，可选挂点与偏移）、`sound`（`.sound.yaml` 或音频文件，可循环）、`shake`（非负振幅与时长）、`flash`（目标精灵上的颜色与时长）或 `animation`（动画状态）。`cues.Parse` 会以指明字段的 `*loaderr.Error` 拒绝未知字段、重复键、尾随文档和无效的处理器，`cues.Encode` 写回时内容不变。该格式列在[文件格式](formats.md)中，对应 schema 为 `https://nsgo.games/schemas/cues.v1.json`。

在版本 2 的技能集（技能上的 `cues: [cue.hit.fire]`）和属性效果文件（效果上的 `cue: cue.status.burning`）中声明要触发的提示标签。运行 `game check` 会校验提示文件（`cues.yaml` / `*.cues.yaml`）、对照 `tags.yaml` 检查提示/技能/效果中的提示标签，并验证引用的粒子和声音资源路径是否存在且可解析。

## 播放提示

`NewPlayer` 校验集合并建立客户端分发器。`Dispatch`（或 `DispatchAll`）接收 `Event`：

- `EventExecuted` 触发 `once` 提示。单次提示由标签、目标、实例和模拟步共同确定，因此回滚后重新模拟时再次分发同一事件不会重复播放。`Forget` 丢弃回滚已无法回到的步的记录。
- `EventAdded` 在目标上启动 `whileActive` 提示，提示已在该目标上激活时忽略。`EventRemoved` 停止它，并调用一次 `Hooks.Stop`。

回滚后照常分发重新模拟产生的事件，再用修正后当前状态中的持续提示调用 `Reconcile`。该状态中缺失的提示按标签、再按目标的顺序停止，新出现的提示按输入顺序启动；回滚前后都处于激活的提示会继续播放，不会重新开始。`Reset` 停止所有活动提示并清除单次提示记录。`IsActive` 与 `Active` 可查询当前活动提示。

`Hooks` 回调会收到解析后的处理器和原始事件。该包不导入声音、渲染或场景代码，服务端可以解析提示文件而无需建立播放器。

## 客户端提示运行器（`cuefx`）

`github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx` 在客户端将 `cues.Player` 接入表现层，同时保证服务端构建不链接粒子、精灵或音频代码：

- `cuefx.NewRunner(set, cfg)` 创建包含 `cues.Player` 的运行器，内置 `particles.Emitter` 对象池（通过 `Config.FS` 或 `Config.LoadParticles` 加载 `.particles.yaml` 与 `.effect.yaml`）、音效启停回调（`Config.PlaySound`）、目标挂点追踪（`Config.ResolveAttach`）、确定性镜头震动（`ShakeOffset` / `Config.OnShake`）、目标精灵闪烁状态（`FlashState` / `Config.OnFlash`）以及动画回调（`Config.OnAnimation` / `Config.OnAnimationStop`）。
- `Runner.WatchCaster(caster, target)` 和 `Runner.WatchSheet(sheet, target)` 订阅 `ability.Caster` 与 `stats.Sheet` 的事件（保留原有回调）并注册监听，回滚后调用一次 `Runner.Reconcile(step)` 即可协调所有已监听的施法器与属性表。
- `Runner.Update(dt)` 推进活动、单次与排空中的发射器（粒子播完后自动归还对象池），衰减镜头震动并淡出精灵闪烁。带图集时可调用 `Runner.Draw(d)` 绘制粒子，也可通过 `Runner.ForEachEmitter` 自定义绘制。
