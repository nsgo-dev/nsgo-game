---
title: quality
description: 根据设备和实测帧时间选择画质。
group: 构建与发布
order: 158
---

`game/quality` 按游戏所运行的设备挑选低、中、高三档画质预设，再根据游戏实测的帧时间调整档位；玩家在设置里选定档位时则改为固定使用玩家的选择。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/quality"
```

只需要 `Level` 枚举与设置规范化而不愿引入 NSGo 依赖的无头包（如 `pkg/world3d`）可以导入 `github.com/nsgo-dev/nsgo-game/pkg/quality/qualitylevel`；`pkg/quality` 通过类型别名和薄包装重新导出了其中的全部标识符，使用 `quality.Level` 的调用方无需任何转换。

## 预设

`Preset` 描述一个档位开启哪些内容、把游戏的开销缩放到多少：

| 字段 | Low | Medium | High | 含义 |
| --- | --- | --- | --- | --- |
| `ResolutionScale` | 0.5 | 0.75 | 1 | 设置画布的基础分辨率比例，也可通过 `Scale` 与 `ScaleSize` 缩放游戏自行分配的缓冲区 |
| `ParticleScale` | 0.25 | 0.6 | 1 | 缩放粒子上限与爆发数量；通过 `Particles` 读取 |
| `AtlasScale` | 0.5 | 1 | 1 | `(0, 1]` 内的精灵图集变体比例，可通过 `Selector.AtlasScale` 传入 [`assets.WithAtlasScale`](assets.md#缩放图集)；YAML 中省略时默认为 `1` |
| `Effects` | 关 | 开 | 开 | 只起装饰作用的效果：闪屏、视差背景、后期效果、拖尾 |
| `Shadows` | 关 | 关 | 开 | 阴影投射，如 `lights2d.Scene.DisableShadows` |
| `Sampling` | smooth | smooth | smooth | 用 `smooth` 或 `nearest` 放大低分辨率画布 |

`DefaultPreset(level)` 返回上表中的值。`Particles(n)` 与 `Scale(n)` 四舍五入，且 `n` 为正时结果至少为 1，所以缩放后的上限不会把发射器关掉：

```go
p := quality.DefaultPreset(quality.Low)
emitter.MaxParticles = p.Particles(512) // 128
emitter.Burst(p.Particles(24))          // 6
lights.DisableShadows = !p.Shadows
foliage := world3d.DefaultQualityProfile(world3d.QualityLevelFor(quality.Low))
```

在 NSGo v0.4.0 中，`Selector.CanvasScale()` 提供 `core.Canvas` 当前的分辨率比例。比例为 0.5 时，画布按每个方向一半的像素密度渲染，再将结果放大到布局尺寸。布局、触摸坐标及绘制回调的尺寸仍以点为单位。要让画布随画质变化，将信号接到 `ResolutionScaleFunc` 与 `SamplingFunc`。

```go
scale := core.NewSignal(cx, sel.CanvasScale())
sampling := core.NewSignal(cx, sel.CanvasSampling())
sel.OnCanvasChange = func(s float32, filter core.ImageSampling) {
	scale.Set(s)
	sampling.Set(filter)
}
canvas := core.Canvas{
	ResolutionScaleFunc: scale.Get,
	SamplingFunc:        sampling.Get,
	Draw:                drawScene,
}
```

用 `scene.Manager.View` 绘制的游戏把同样两项设在 `HostOptions` 上，它会传给每个 2D 场景的画布和转场叠加层：

```go
host := mgr.View(scene.HostOptions{
	ResolutionScaleFunc: scale.Get,
	SamplingFunc:        sampling.Get,
})
```

## 起始档位

`DeviceFromEnv(cx.Env())` 读取操作系统、设备类型、设备型号、系统版本和 CPU 数量；在 Web 上 Go 总是报告 1，因此 CPU 数量为 0。它不填写 `Device.GPU`。`gpu.View` 在 `OnReady` 中拿到设备的游戏把它传给 `DeviceFromView(cx.Env(), dev)`，该函数返回同一个 `Device`，并把 `GPU` 设为 `dev.Capabilities()`：

```go
gpu.View(cx, gpu.ViewProps{
	OnReady: func(dev *gpu.Device) {
		sel, err = quality.NewSelector(config, quality.DeviceFromView(cx.Env(), dev))
	},
})
```

通过其他方式拿到 `gpu.Device` 的游戏在调用 `Classify` 前用 `Capabilities()` 设置 `Device.GPU`。没有设备规则命中的设备由 `Classify` 决定起始档位：

| 设备 | 起始档位 |
| --- | --- |
| Android | Low；NSGo 既不报告内存也不报告 GPU，由实测帧时间把它往上调 |
| iPhone | iPhone 13（`iPhone14,x`）起为 High，iPhone 11（`iPhone12,x`）起为 Medium，更早为 Low |
| iPad | `iPad13,x` 起为 High，`iPad11,x` 起为 Medium，更早为 Low |
| macOS、Windows、Linux | 8 个及以上 CPU 为 High，4 到 7 个为 Medium，更少为 Low |
| 电视与手表 | Low |
| 已知 `Device.GPU` 不支持 compute 或没有压缩纹理格式的设备（任意操作系统） | Low |
| Web 手机 | Low |
| Web 平板与桌面 | Medium |
| 未知设备 | Medium |

配置中的设备规则优先：第一条命中的规则决定起始档位。规则设置了 `model` 时要求设备型号以它开头（不区分大小写），设置了 `os` 时要求操作系统相符，设置了 `idiom` 时要求设备类型是 `phone`、`tablet`、`desktop`、`mac`、`tv` 或 `watch` 之一。规则必须设置 `model` 或 `idiom`，因此 Web 游戏可以让自己的手机和平板从指定档位开始。

## 根据帧时间调整

`Selector` 从配置给出的档位开始。设置为 `auto` 时，它按窗口（默认 90 帧）评估。启动、切换档位或改变画布分辨率比例后，先跳过 30 帧。

- 一个窗口中超过四分之一的帧慢于目标帧率（默认 30 fps）时，选择器会在当前比例和下一档的基础比例之间尝试下一个已配置的比例。Low 可以使用低于当前比例的任意已配置比例。用完这些中间比例后，如果还有更低档位，就降低一档。
- 连续若干个窗口（默认 4 个）中九成的帧都在目标帧时间的 60% 以内时升一档。
- 降过档的档位不会再升回去，因此它会稳定下来，而不是在两档之间来回切换。
- 降低画布分辨率后，选择器保持当前档位和已降低的比例。手动选定档位或重置为 Auto 时，恢复相应档位的基础比例。
- 超过半秒的帧（如加载时或从后台回来的第一帧）不计入。

通过 `Loop.FrameTime` 把循环未平滑的帧长交给它，并在 `OnChange` 中应用新的预设：

```go
sel, err := quality.NewSelector(quality.DefaultConfig(), quality.DeviceFromEnv(cx.Env()))
if err != nil {
	panic(err) // DefaultConfig always validates
}
sel.OnChange = func(_ quality.Level, p quality.Preset) { arena.ApplyQuality(p) }
arena.ApplyQuality(sel.Preset())

loop := &gameloop.Loop{
	FrameTime: func(dt time.Duration) {
		if !arena.Paused {
			sel.Observe(dt)
		}
	},
	Update: arena.Step,
	Draw:   draw,
}
```

循环或游戏暂停时 `FrameTime` 仍会被调用。不模拟任何东西的帧（如暂停或游戏结束画面）应跳过不计：这些帧开销很小，计入后会把档位升到实际游戏撑不住的档位。

`Selector` 不能并发使用，请在运行循环的作用域里调用它。

## 玩家设置

`save.DisplaySettings.Quality` 保存玩家的选择：`"auto"`（默认）或 `"low"`、`"medium"`、`"high"`。`Settings.Validate` 会规范化这个值，其他任何值都会变成 `"auto"`。`Selector.SetSetting` 应用该设置：档位名会固定在该档位，不再受帧时间影响；`"auto"` 回到起始档位并重新开始调整。`Selector.Setting` 返回应保存的值。

```go
store := save.NewStorageSettingsStore(cx.Storage(), "mygame")
if s, err := store.Load(); err == nil {
	_ = sel.SetSetting(s.Display.Quality) // Load has validated it
}

// From the settings menu:
if err := sel.SetSetting("high"); err == nil {
	// Load returns the defaults when nothing is stored yet; any other error, such as settings a newer build wrote, keeps the setting for this run only.
	if s, err := store.Load(); err == nil {
		s.Display.Quality = sel.Setting()
		_ = store.Save(s)
	}
}
```

## 配置文件

游戏可以把预设、设备规则和调整参数写在一个 YAML 文件里。`ParseConfig` 会拒绝未知字段、缺失或不支持的 `version`、超出 (0, 1] 的缩放值、既没有型号也没有设备类型的规则、未知的操作系统、设备类型或档位、重复的规则、首尾带空格的设备型号，以及多余的文档。`EncodeConfig` 按固定的字段顺序输出，因此读入再写回的文件保持不变。

```yaml
version: 2
presets:
  low:
    resolution_scale: 0.5
    particle_scale: 0.25
    atlas_scale: 0.5
    effects: false
    shadows: false
  medium:
    resolution_scale: 0.75
    particle_scale: 0.6
    atlas_scale: 1
    effects: true
    shadows: false
  high:
    resolution_scale: 1
    particle_scale: 1
    atlas_scale: 1
    effects: true
    shadows: true
devices:
  - model: Google Pixel 8
    os: android
    level: high
  - os: web
    idiom: phone
    level: medium
adapt:
  target_fps: 30
  window_frames: 120
  upgrade_windows: 3
```

版本 2 为设备规则增加了 `idiom`，规则不必写型号就能作用于所有 Web 手机或平板；`version: 1` 的文件必须改成 `version: 2`。

| `adapt` 字段 | 范围 | 默认值 |
| --- | --- | --- |
| `off` | `true` 时整局保持起始档位 | `false` |
| `target_fps` | 3 到 240（低于 3 fps 时慢帧会超过选择器忽略的半秒上限） | 30 |
| `window_frames` | 10 到 3600 | 90 |
| `upgrade_windows` | 1 到 100 | 4 |
| `resolution_steps` | 可选的严格递减比例列表，取值范围为 (0, 1]，例如 `[0.85, 0.65]` | 无中间比例 |

在 Go 中可用 `cfg.Adapt.ResolutionSteps = &quality.ResolutionSteps{0.85, 0.65}` 配置同样的中间比例。

## Starburst 示例与 2D 模板中的用法

`examples/starburst` 让 Android 手机从 Low 档开始。画布分辨率减半，粒子只有四分之一，并关闭视差星空、地面网格和闪屏。Auto 在 High 和 Medium 之间尝试 0.85，在 Medium 和 Low 之间尝试 0.65。HUD 上的画质按钮依次切换 Auto、Low、Medium 和 High，并把选择保存到玩家设置里。所有 2D 模板的主画布都接入了同样的自适应 `ResolutionScaleFunc` 与 `SamplingFunc`。`BenchmarkArenaPresets` 测量各档压力模式的单步更新和绘制指令记录开销。

```sh
cd examples/starburst
go tool nsgo test -bench BenchmarkArenaPresets ./...
```

## 性能回归检查

单元测试断言确定性的正确性，绝不只凭墙钟耗时判定快慢。不要因为 `time.Since` 超过帧预算、平均延迟或加速比阈值而让测试失败；保留 HPA* 路径代价上界等正确性断言，把性能声明放进受跟踪的 benchmark，或者使用扩展节点数等确定性代理。例如，`BenchmarkAStar1024` 与 `BenchmarkHPA1024` 分别测量两种搜索，单元测试不再受 runner 负载影响，Performance baselines 任务会将它们与 `tools/benchmarks/hpa-baseline.yaml` 比较：

```sh
go tool nsgo test -run '^$' -bench 'Benchmark(AStar|HPA)1024$' ./pkg/pathfind
```

`game bench` 默认将每个 benchmark 运行三次，并取中位数与基线比较。如果只有 ns/op 中位数发生回归，B/op 和 allocs/op 都在限度以内，会重试一次完整测量。第一次失败但没有复现时只报告警告；复现的回归仍然失败。benchmark 缺失或分配指标回归会立即失败。`-in` 只评估提供的结果，无法重试。

这个 runner 标签分到的机器运行同样代码的速度各不相同：在一些处理器上要慢 35% 到 85%，而在记录基线的处理器 `AMD EPYC 9R45 96-Core Processor` 上，不同机器之间也会慢多达 28%（`BenchmarkLoadAtlas` 在 161 个作业中测得 22076 到 28163 ns/op）。任何存储的耗时都无法在这些机器上把 ns/op 约束在 25% 以内。因此每晚工作流的 Performance baselines 作业会检出 `main` 一天前所在的提交（手动运行时可指定提交），用它运行 `game bench -against`：两个提交的基准测试在同一台机器上轮流运行，ns/op 在任何处理器上都与基础提交的耗时比较，B/op 和 allocs/op 仍与存储的基线比较。在同一台机器上，同样代码的两边中位数在 1254 次比较中有 99% 慢不到 6.5%，最多慢 16.5%，而人为加入的 25% 变慢在 16 个作业中测得 +17.7% 到 +33.2%，因此两个基线把 ns/op 限度设为 15%：25% 的变慢在每种机器上都会失败，偶尔一次噪声较大的首次测量会得到重试。有意让某个基准测试变慢的改动在基线文件中记录新的 ns/op，基础提交的耗时会按同样的比例缩放。`tools/benchmarks/baseline.yaml` 和 `tools/benchmarks/hpa-baseline.yaml` 仍在 `cpu` 中写明处理器，供不带 `-against` 的 `game bench` 使用：在其他处理器上它只打印 ns/op，不因它失败。
