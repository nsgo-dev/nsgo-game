---
title: 游戏时间
description: 游戏日历、日程和昼夜变化。
group: 界面与玩法
order: 79
---

`gametime` 提供确定性的游戏内日历时钟、带版本号的 YAML 日历/每日日程/昼夜光照格式、定时日历事件、2D 与 3D 昼夜光照工具，以及面向对话与任务条件的 `flow.Vars` 变量绑定。`gametime` 中的一切都不读取设备墙上时钟。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/gametime"
```

## 日历 YAML

版本 1 日历定义时间单位、每日起止时间窗口（例如从早上 06:00 到次日凌晨 02:00）、带天数的命名季节、星期名称，以及每游戏分钟对应的现实时间长度（`realPerGameMinute`）：

```yaml
version: 1
minutesPerHour: 60
hoursPerDay: 24
dayStartHour: 6
dayEndHour: 26
realPerGameMinute: 10s
seasons:
  - name: spring
    days: 28
  - name: summer
    days: 28
  - name: autumn
    days: 28
  - name: winter
    days: 28
weekdays: [mon, tue, wed, thu, fri, sat, sun]
```

使用 `gametime.ParseCalendar`、`gametime.LoadCalendarFS` 和 `gametime.EncodeCalendar` 读写日历。未知字段、不支持的版本号以及多余的 YAML 文档都会被拒绝并返回带行列定位的 `*loaderr.Error`；编辑器可通过 `https://nsgo.games/schemas/calendar.v1.json` 校验文件。

- `dayEndHour` 可写成超过 `hoursPerDay` 的小时数（如 `26` 表示次日 02:00），也可写成回绕小时数（当 `dayStartHour` 为 `6` 时写 `2`）；省略则运行完整的一天（`hoursPerDay` 小时）。
- `gametime.DefaultCalendar()` 返回开箱即用的 4 季、每季 28 天、7 个星期、现实 1 秒等于游戏 1 分钟的默认日历。

## 时钟、主循环集成与处理模式

用 `gametime.NewClock(cal)` 创建带日历的时钟（也可以用字面量 `gametime.Clock{DayLength: ..., DaysPerSeason: ..., Day: 1}` 创建简单的 24 小时时钟）。`Now()` 返回值类型 `gametime.Date`，包含 `Year`、`Season`、`SeasonName`、`Day`、`Weekday`、`WeekdayName`、`Hour` 与 `Minute`。

不足一个游戏分钟的时间保存在 `Partial` 中，`StepAtRate` / `AttachLoop` 还维护精确的有理数亚纳秒余数（每步精确推进 `1/Rate` 秒），因此同一时钟在 30 Hz 与 60 Hz 下推进相同现实时间会到达完全相同的时间并触发完全相同的事件。

```go
cal := gametime.DefaultCalendar()
clk, err := gametime.NewClock(cal)
if err != nil {
	panic(err)
}
loop := &gameloop.Loop{Rate: 60}
detach := clk.AttachLoop(loop)
defer detach()

// 默认仅在未暂停时运行：
clk.SetProcessMode(entities.ProcessPausable)

// 也可配置为仅暂停时运行，或无视 gameloop.Loop.Paused 始终运行：
// clk.SetProcessMode(entities.ProcessWhenPaused)
// clk.SetProcessMode(entities.ProcessAlways)

loop.StepNow(60 * 90) // 90 秒现实时间 -> 01:30
_ = clk.Now()
```

也可以通过 `clk.RegisterSystem(sched, "clock")` 将时钟直接注册到 `entities.Scheduler`（遵守 `clk.ProcessMode`），或显式调用 `clk.Step(dt)`、`clk.StepPaused(dt)`、`clk.StepForPauseState(paused, dt)`。调用 `clk.SetPaused(true)` 可独立于主循环暂停时钟本身。

使用 `clk.SkipTo(hour)`（或 `clk.SkipToTime(hour, minute)`）在睡觉时跳到次日早晨，使用 `clk.SkipDays(n)` 快进多天。

## 定时事件

使用 `At("HH:MM", fn)`、`Every(days, fn)`、`OnSeason(fn)` 和 `OnDayEnd(fn)` 注册回调。即使单次 `Step`、`SkipTo` 或 `SkipDays` 跨越了多天或多个季节，每个事件都会按时间顺序在每次跨越时精确触发一次。

```go
clk, _ := gametime.NewClock(gametime.DefaultCalendar())

morning, _ := clk.At("06:00", func(d gametime.Date) {
	fmt.Println("morning:", d)
})
defer morning.Cancel()

_, _ = clk.Every(1, func(d gametime.Date) {
	fmt.Println("grow crops on", d.SeasonName, "day", d.Day)
})
clk.OnSeason(func(d gametime.Date) {
	fmt.Println("new season:", d.SeasonName)
})

clk.SkipDays(3)
```

回调内部可以安全地取消自身或其他事件、注册新事件（会在后续跨越时生效）、暂停时钟或恢复快照。

## 每日日程 YAML

版本 1 日程文件按角色列出有序的 `{at, days, season, place, activity}` 条目（`https://nsgo.games/schemas/schedules.v1.json`），适用于 NPC 日常作息与商店营业时间：

```yaml
version: 1
actors:
  - actor: baker
    entries:
      - at: "06:00"
        place: home
        activity: wake
      - at: "08:00"
        days: [mon, tue, wed, thu, fri]
        place: bakery
        activity: open
      - at: "21:00"
        place: home
        activity: sleep
```

使用 `gametime.ParseSchedules` 或 `gametime.LoadSchedulesFS` 解析，可用 `book.ValidateWithCalendar(cal)` 校验季节和星期名称是否存在于日历中，再用 `book.Resolve(actor, date)` 或 `book.ResolveClock(actor, clk)` 解析当前生效的日程条目。

- `days` 可匹配星期名称（如 `mon`）或 1 起始的季内日期数字字符串（如 `"15"`）。
- 在匹配 `season` 和 `days` 且已到达 `at` 时刻的条目中，取时间最晚的一条；同一时刻并列时优先匹配条件更具体的条目（同时指定 `season` 与 `days`），再按列表靠后者优先。
- `ResolveClock` 会遵守跨越午夜的日历窗口（例如在 06:00–02:00 的一天里，凌晨 01:00 会正确落在 21:00 之后）。

## 2D 与 3D 昼夜光照

`DayNight` 渐变按升序小时关键帧（`https://nsgo.games/schemas/daynight.v1.json`）定义 2D 环境暗度/色调、3D 方向光太阳颜色、光线方向与光照强度。`SampleClock(clk)` 依据时钟平滑插值（包含分钟内的 `Partial` 进度与跨午夜循环；日历的 `hoursPerDay` 与渐变的不同时，会按一天中的比例换算时钟小时，使同一时刻落在渐变的同一位置），并可直接应用到 `lights2d.Scene.Ambient`。3D 适配函数位于 `pkg/gametime/daynight3d`，因此只导入 `gametime` 的 2D 游戏、模拟或服务器不会链接 3D 渲染器：`daynight3d.ApplyDirectional` 设置 `render3d.DirectionalLight`，`daynight3d.ApplyLightRig` 设置 `render3d.LightRig`：

```go
clk, _ := gametime.NewClock(gametime.DefaultCalendar())
clk.SkipTo(17)

dn := gametime.DefaultDayNight()
sample := dn.SampleClock(clk)

var scene2d lights2d.Scene
var sun render3d.DirectionalLight
var rig render3d.LightRig

sample.Apply2D(&scene2d)
daynight3d.ApplyDirectional(sample, &sun)
daynight3d.ApplyLightRig(sample, &rig)
```

关键帧还可以控制 3D 昼夜的其余部分：雾的 `fogColor` 与 `fogDensity`、渐变天空的 `skyZenith` 与 `skyHorizon`、色调映射的 `exposure`，以及由 `moonColor`、`moonDirection`、`moonIntensity` 定义的第二盏方向光。它们都是可选的，且各自独立成轨：省略某字段的关键帧不参与该轨，`Sample` 在设置了该字段的最近关键帧之间插值（颜色与 `sunColor` 一样在线性 RGB 中插值），并设置采样结果的 `HasFogColor`、`HasSkyZenith`、`HasExposure`、`HasMoon` 等标志。月光要求 `moonDirection` 与 `moonIntensity` 各至少出现在一个关键帧上。驱动 `scenemodel` 场景时，在每帧 Prepare 之前把采样结果应用到场景环境；渲染器每帧读取雾与曝光，并上传重新烘焙的渐变天空，除非天空设置了 `update`，基于图像的光照仍使用构建场景时的天空：

```go
env := &built.Environment
daynight3d.ApplyFog(sample, &env.Fog)
daynight3d.ApplyExposure(sample, &env.ToneMap)
zenith, horizon := env.SkyZenith, env.SkyHorizon
daynight3d.ApplySkyGradient(sample, &zenith, &horizon)
if err := env.SetGradientSky(zenith, horizon); err != nil {
	return err
}
rig := built.LightRig()
daynight3d.ApplyLightRig(sample, &rig) // the moon becomes rig.Directional[1]
stats, err := renderer.Prepare(cam, rig)
```

[`examples/features/day-night`](../../../examples/features/day-night/README.md) 无需外部素材即可展示正午、日落与午夜的 2D 昼夜色调对比截图。

## 对话与任务变量

`gametime.VarDecls()` 和 `gametime.AppendVarDecls(doc)` 声明标准的 `flow.Vars` 时间变量（`time_year`、`time_season`、`time_season_index`、`time_day`、`time_weekday`、`time_weekday_index`、`time_hour`、`time_minute`）。`clk.BindVars(vars)` 会在时钟推进、跳过或恢复快照时自动同步这些变量，使 Yarn 对话脚本与任务条件可直接读取 `$time_season`、`$time_day` 与 `$time_hour`：

```go
clk, _ := gametime.NewClock(gametime.DefaultCalendar())
vars, _ := flow.NewVars(gametime.AppendVarDecls(nil))
unbind, _ := clk.BindVars(vars)
defer unbind()

clk.SkipDays(30)
clk.SkipTo(18) // summer day 3, 18:00
season, _ := vars.String(gametime.VarSeason)
hour, _ := vars.Int(gametime.VarHour)
_, _ = season, hour
```

## 快照与恢复

`clk.Snapshot()` 返回可直接序列化为 JSON 或 YAML 的 `gametime.Snapshot`（`SnapshotVersion = 1`），记录年、季、日、分钟、纳秒 `Partial`、累计天数、暂停状态、处理模式以及有理数亚步余数。`clk.Restore(snap)` 原子校验并恢复状态，不会为恢复时刻重复触发事件，并在后续推进中保持精确一致。
