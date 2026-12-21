---
title: 生成导演
description: 安排波次和无尽刷怪，同一种子可完整重现。
group: 界面与玩法
order: 74
---

`spawn.Document` 与 `spawn.Director` 为竞技场射击、塔防、纵版射击与幸存者类游戏提供确定性的带版本波次计划、关键帧无尽生成曲线和镜头外刷怪几何形状。`Director.Step` 只输出 `Spawn` 事件而不创建游戏实体，在存活上限与按种类预算内调度敌人，并通过 `Director.State` 与 `Director.SetState` 保存和恢复完整的回放状态。

## 刷怪计划文件

将独立的刷怪计划命名为 `*.spawn.yaml`（或 `*.spawn.yml`），这样 `game check` 会自动检查它，编辑器也会通过 `https://nsgo.games/schemas/spawn.v1.json` 校验和补全字段。

```yaml
version: 1
maxLive: 40
points:
  gate:
    x: 40
    "y": -16
paths:
  lane:
    - x: 16
      "y": 96
    - x: 160
      "y": 96
  road:
    - x: 16
      "y": 48
    - x: 160
      "y": 48
waves:
  - name: opening
    at: 1.5
    reward: power
    groups:
      - enemy: dart
        count: 5
        delay: 0.25
        interval: 0.25
        spawnAt:
          kind: point
          name: gate
          step:
            x: 32
            "y": 0
  - name: road-wave
    clear: called
    reward: bonus:20
    groups:
      - enemy: sprout
        count: 8
        interval: 0.8
        spawnAt:
          kind: path
          names:
            - road
            - lane
          pick: random
curves:
  - name: endless
    budgets:
      golem: 4
    spawnAt:
      kind: rectEdge
      margin: 16
    keyframes:
      - at: 0
        rate: 2
        mix:
          bat: 3
          slime: 1
        maxLive: 15
      - at: 300
        rate: 12
        mix:
          bat: 3
          golem: 1
        maxLive: 160
```

### 顶层字段

- `version`：必须为 `1`（`spawn.CurrentVersion`）。
- `maxLive`：默认允许同时存活的最大敌人数，至少为 1。
- `points`：可选的具名 2D 生成点映射（`x`、`y`），供 `spawnAt.kind: point` 引用。
- `paths`：可选的具名路径点列表映射，供 `spawnAt.kind: path` 引用；敌人从第一个点出发，完整路径点列表随 `Spawn.Path` 一并给出。
- `waves`：可选的波次列表，支持定时、顺序全灭（`allDead`）或玩家呼叫（`called`）。
- `curves`：可选的关键帧时间曲线列表，用于无尽和幸存者模式。

### 波次与分组

每个波次支持：

- `name`：可选名称，用于界面展示或日志。
- `at`：开始时间（秒）——对 `timed` 波次为运行经过时间，对 `allDead` 波次为上一波清空后的间歇，对 `called` 波次为调用 `Director.CallWave` 后的延迟。
- `clear`：波次启动与清空条件：
  - `timed`（省略时的默认值）：到达运行时间 `at` 时启动；若 `duration > 0` 则在启动后经过 `duration` 秒清空，否则在所有敌人生成完毕且全部死亡后清空。
  - `allDead`：在上一波清空后经过 `at` 秒顺序启动（第 0 波在 `at` 秒启动）；在自身生成的敌人全部死亡后清空。
  - `called`：等待游戏调用 `Director.CallWave()` 后延迟 `at` 秒启动；在自身生成的敌人全部死亡后清空，即便后续波次已经同时进行。
- `duration`：可选的定时波次清空时长（秒，仅用于 `timed` 波次；`allDead` 和 `called` 波次设置该项会被拒绝）。
- `reward`：可选的奖励钩子名称，波次清空时通过 `Director.DrainRewards`（或 `AppendRewards`）报告一次。
- `groups`：该波次中的敌人分组。每组生成 `count` 个 `enemy`，波次启动后延迟 `delay` 秒生成第一个，之后每隔 `interval` 秒生成一个（`interval` 为 0 时一次全部生成）。

### 生成位置形状（`spawnAt`）

分组或曲线省略 `spawnAt` 时，默认使用 `RingPosition` 在视野矩形外 `ringRadius` 处生成（同时设置 `ringRadius > 0` 和 `spawnAt` 会被拒绝）。`spawnAt` 支持四种形状：

- `kind: ring`：围绕 `target` 位于 `view` 之外 `margin` 距离的圆环（`RingPosition`）。
- `kind: point`：引用顶层 `points` 中的具名点（`name`）或内联 `point: {x, y}`，可选 `step: {x, y}` 让同组第 `k` 个敌人偏移 `(k * step.x, k * step.y)`。
- `kind: path`：引用顶层 `paths` 中具名路径（`name`）的起点；该事件的 `Path` 包含这条路径的全部路径点。
- `kind: rectEdge`：在 `rect`（省略时使用传入 `Step` 的 `view`）向外扩展 `margin` 后的矩形边上生成，可选 `edge: top | bottom | left | right | any`（`RectEdgePosition`）。

要让同一分组或曲线从多个入口生成，`kind: point` 与 `kind: path` 可以用 `names: [a, b, c]` 代替 `name`。`pick: cycle`（默认）把第 `k` 个敌人放在 `names[k % len(names)]`；`pick: random` 从导演的带种子随机流中抽取每个位置，相同种子会重复相同的选择。重复写同一个名字可以提高它的权重。`names` 不能与 `name`、内联 `point` 或 `step` 同时使用。

### 无尽曲线（`curves`）

每条曲线随运行时间分段线性驱动生成：

- `keyframes`：至少一个按 `at` 严格递增排列的关键帧。每个关键帧指定 `at`（秒）、`rate`（每秒生成数）、`mix`（各敌人的非负权重，在相邻关键帧之间线性插值，未出现的键视为 0），以及可选的 `maxLive`（在指定了 `maxLive` 的关键帧之间线性插值，使存活上限随局内时间增长）。
- `maxLive`：可选的曲线级存活上限，在关键帧未设置 `maxLive` 时生效。
- `budgets`：可选的按敌人种类存活预算（`enemy -> 上限`）。达到预算的敌人在加权抽取时会被跳过，直到死亡释放名额（通过 `Director.SetLiveKind` 或 `Director.SetLive(0)` 更新）。

`Director` 解析积分 `rate(t)` 并对每个生成序号反解精确的生成时刻，因此使用相同种子与输入时，在 30 Hz 与 60 Hz 下步进会产生完全一致的 `Spawn` 事件序列。

### 校验与规范编码

`spawn.Parse` 与 `spawn.LoadFS` 拒绝未知字段、尾随 YAML 文档、错误版本、非正的 `maxLive` 或分组 `count`、负数/NaN/无穷大数值、未知的 `points`/`paths` 引用以及非递增的关键帧时间，并返回指明字段与行号的 `*loaderr.Error`。`Document.Encode` 校验并按确定顺序写出规范 YAML，保证加载再保存逐字节一致。

## 运行导演

`Director.Step(dt, view, target)` 推进 `dt` 秒并返回到期的 `Spawn` 事件（包含 `Enemy`、`Position`、`Wave`（曲线事件为 `-1`）、`Curve`（波次事件为 `-1`）、`SpawnPoint`（所用的具名点或路径）与 `Path`（路径生成的路径点，与导演共享，只读））。每帧步进的游戏应复用切片调用 `Director.AppendStep(dst, dt, view, target)` 以实现零分配固定步进。

- **存活计数与上限**：每次输出事件都会递增 `Director.Live()`（以及对应波次的 `WaveLive` 与受预算约束种类的 `LiveKind`）。敌人死亡后调用 `SetLive(n)`、`SetWaveLive(wave, n)` 和 `SetLiveKind(enemy, n)` 报告数量（`SetLive(0)` 会同时清零按波次与按种类计数并结算已清空波次）。
- **运行时覆盖**：`SetMaxLive(n)` 在运行时覆盖文档和曲线的存活上限（`0` 恢复计划表上限；`CurveMaxLive(i)` 查询第 `i` 条曲线当前生效的上限）。`SetMaxPerStep(n)` 限制单步最大生成量，让上限释放后的补位分散到多帧。`SkipDue()` 丢弃波次和曲线中当前已到期的全部积压并返回丢弃数量。`MaxLive` 覆盖值与 `MaxPerStep` 属于运行期配置，不包含在 `Director.State` 中。
- **呼叫波次与进度查询**：用 `CallWave()` 启动下一个 `called` 波次（`NextCalledWave()` 返回其索引或 `-1`），用 `Spawning()` / `WaveSpawning(i)` 判断是否仍在生成，用 `WaveActive(i)` / `WaveCleared(i)` / `AllWavesCleared()` 查询清空状态，用 `NextWaveIn()` 获取倒计时或间歇剩余秒数，用 `DrainRewards()` / `AppendRewards(dst)` 取出波次清空奖励钩子。
- **存档与回放**：`Director.State()` 捕获经过时间、波次与曲线进度、存活计数、待领取奖励和 `random.State`；`Director.SetState(s)` 恢复快照，使存档和回放结果完全一致。
