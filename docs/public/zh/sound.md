---
title: sound
description: 通过总线播放音效和音乐，支持淡入淡出、定位和音频效果。
group: 核心概念
order: 23
---

`game/sound` 在 NSGo 的 `audio` 包之上提供可持久化的音量混音器 `Mixer`、带并发上限的音效 `Effect`、支持淡入淡出交叉切换的音乐 `Music`，以及自动后台静音。

```go
import (
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
)
```

与 `audio` 包一样，`Mixer`、`Effect` 和 `Music` 的所有方法都必须在引擎的 goroutine 上调用；从其他 goroutine 调用时请通过 `cx.Post` 派发。放到 `resources/` 中的音频文件请使用 **WAV**、**AAC（`.m4a`）** 或 **MP3** 格式，也可以使用由 `sound` 自行解码的 **Ogg Vorbis**、**Ogg Opus**、**FLAC** 或扩展 **WAV**（见 [流式编解码器](#流式编解码器)）。

## Mixer 与持久化音量

`Mixer` 管理一个主音量，以及游戏自定义的任意分组音量（例如 `"effects"`、`"music"` 和 `"ui"`）。每个音量的取值范围都是 `[0, 1]`，未设置时默认为 `1`。

```go
mixer := sound.NewMixer(cx, "sound")
```

`NewMixer(cx, key)` 会把音量保存在 `cx.Storage()`（`core.Storage`）的以下键中：

- `<key>.master`
- `<key>.group.<group>`

音量会在多次启动之间自动保留。超出 `[0, 1]` 的值会被截断到范围内（`NaN` 会恢复为 `1`）。当存储已满时，`SetMaster` 和 `SetVolume` 会返回 `*core.StorageFullError` 并保持原有音量不变。

`SetDefaultMaster` 和 `SetDefaultVolume(group, v)` 设置玩家调整音量之前混音器使用的默认音量，例如[项目文件](project.md)中的总线音量。它们不会写入存储，因此玩家设置的音量优先；请在游戏读取音量之前调用。

### 响应式的设置界面

`Master()` 和 `Volume(group)` 直接读取 `core.Storage`，因此在响应式视图函数中读取它们会自动订阅音量变化：

```go
core.Text{
	ContentFunc: func() string {
		return fmt.Sprintf("音乐：%.0f%%", mixer.Volume("music")*100)
	},
}
```

### 音量变化何时生效

- **音效（`Effect`）**：每次播放的实际音量为 `voice.Volume * mixer.Volume(group) * mixer.Master()`。单个音效自身的音量最高可到 `4`，用来让某个音效在所属分组里更突出；分组音量和主音量仍在 `0`–`1` 之间。音量调整会通过每次播放的 `audio.Playback` 立即作用于正在播放的音效，也作用于之后开始的音效。分组音量或主音量降为 `0` 时，正在播放的音效会静音继续播放，音量恢复后重新可闻。
- **音乐（`Music`）**：正在播放的音轨会实时更新为 `mixer.Volume(group) * mixer.Master()`；有效音量为 `0` 时暂停，调高后从暂停位置继续播放。

## Effect 与并发发声上限

短音效（编码后不超过 8 MiB、解码后不超过 5 秒）先通过 `audio.LoadSound` 一次性解码到内存，再交给混音器包装成 `Effect`：

```go
var hit *sound.Effect
audio.LoadSound(cx, audio.Source{URI: "asset:sounds/hit.wav"}, func(s *audio.Sound, err error) {
	if err != nil {
		return
	}
	hit = mixer.Effect(s, "effects", 4)
})
```

第三个参数 `limit` 限制该音效同时最多有几个重叠播放（`0` 表示不设单独上限，仍受平台全部声音最多 32 个并发发声通道的约束），避免连续拾取金币或脚步声占满全部声道。

- `Play(v audio.Voice) bool` 启动一次播放并返回是否发出了播放请求。有效音量为 `0`（包括设置了 `Muted` 的 voice）或应用在后台时返回 `false`，其余情况返回 `true`，即使后端起播失败、该播放立刻结束。仍有 `Limit` 个播放在进行时，它会停止其中最早的一个来腾出名额，让最新的声音被听到；自然播放结束的播放会直接让出名额，不会停止其他播放，起播失败的播放也不会让其他播放停下。无法单独控制播放的后端会按开始时的设置播放，不受上限和之后音量变化的约束；NSGo 所有支持音频的后端都可以单独控制。
- `PlayHandle(v audio.Voice) *sound.Playback`（以及带 `PlayOptions` 的 `PlayHandleWith`）像 `Play` 一样启动一次播放，并返回只对应这一次播放的句柄：`Stop`、`SetVolume` 和 `SetRate` 只作用于它，例如每颗炸弹各自一条循环的引信声；它的音量仍跟随分组、主音量、暂停和闪避变化。`Play` 会返回 `false` 的情况下，句柄一开始就已结束。`Cue.PlayHandle` 对 cue 的下一个变体做同样的事。
- `Stop()` 停止该音效的所有播放（以及共享同一音频源的其他 `*audio.Sound`）。
- 不再需要该音效时调用底层 `*audio.Sound` 的 `Close()`，或等待 `cx` 作用域销毁时自动释放。

```go
if hit != nil {
	hit.Play(audio.Voice{Volume: 0.9, Rate: 1.05})
}
```

## 并发分组、优先级、重触发冷却与闪避

除了单个音效的 `Effect.Limit` 之外，`Mixer` 还支持跨多个 `Effect` 与 `Cue` 共享的具名并发分组、带跨分组优先级抢占的全局发声预算、最小重触发冷却时间、抢占淡出、组内旧声闪避以及总线闪避：

```go
mixer.SetMaxVoices(28) // 默认：sound.DefaultMaxVoices（30，低于平台的 32 上限）
mixer.SetConcurrencyGroup("impacts", sound.ConcurrencyGroup{
	Max:       4,
	Resolve:   sound.ResolveQuietest, // ResolveRefuse（默认）、ResolveOldest、ResolveFarthest、ResolveQuietest、ResolveLowestPriority
	Scope:     sound.ScopeGlobal,     // ScopeGlobal（默认）或 ScopeOwner
	Retrigger: 40 * time.Millisecond,
	StealFade: 30 * time.Millisecond,
	Duck:      sound.DuckEnvelope{Amount: 0.25, Attack: 20 * time.Millisecond, Release: 150 * time.Millisecond},
})
mixer.SetBusDucking(sound.BusDuckRule{
	Bus:     "music",
	By:      "dialogue",
	Amount:  0.4, // 对白播放时把 music 降低 40%（0.6x 增益）
	Attack:  100 * time.Millisecond,
	Release: 500 * time.Millisecond,
})

hit.Concurrency = "impacts"
hit.Priority = 10
hit.PlayWith(audio.Voice{Volume: 0.9}, sound.PlayOptions{Owner: enemyID})
```

- **共享并发分组**：设置 `Effect.Concurrency`（或 `CueOptions.Concurrency` / `PlayOptions.Concurrency`）将多种不同音效归入同一分组。当组内活跃发声达到 `Max` 时，按 `Resolve` 决策：`ResolveRefuse` 拒绝新声音，`ResolveOldest` 停止最早的活跃声音，`ResolveFarthest` 停止最远的定位声音（若新声音更远则拒绝），`ResolveQuietest` 停止最轻的可听声音（若新声音更轻则拒绝），`ResolveLowestPriority` 停止优先级最低的声音（同优先级按最早打破平局；若新声音优先级严格更低则拒绝）。
- **按归属者作用域**：将 `Scope` 设为 `sound.ScopeOwner` 后，`Max`、`Retrigger` 与 `Duck` 会按 `PlayOptions.Owner`（任意可比较值，如实体 ID、字符串或指针）独立生效，可通过 `Effect.PlayWith`、`PlayAtWith`、`PlayAt3DWith`、`Play3DWith` 及 `Cue` 对应方法传入。
- **重触发冷却**：`Retrigger` 拒绝分组（或同一归属者）内距离上次成功起播未满冷却时间的新请求，同时不打断已在播放的声音。
- **抢占淡出**：当 `StealFade > 0` 时，被并发分组抢占的声音会立即移出活跃发声计数，并在 `StealFade` 内平滑淡出至静音后停止。
- **组内闪避**：`ConcurrencyGroup.Duck` 在同一并发作用域有新声音起播时压低较早的活跃声音（按 `(1 - Amount)^newer` 缩放），经 `Attack` 淡入压低并在新声音结束后自动经 `Release` 恢复。
- **总线闪避**：`SetBusDucking` / `AddBusDucking` 在 `By` 总线（或并发分组）上有任意 `Effect` 或 `Music` 活跃时，将 `Bus` 的音量压低 `Amount`（范围 `[0, 1]`，`0.4` 对应 `0.6x` 增益，`1` 会静音但保持 `Music` 播放进度继续推进），并按 `Attack` 与 `Release` 平滑过渡。作用于同一总线的多条规则按乘法叠加。
- **全局发声预算与优先级**：`Mixer` 将全局活跃发声数限制在 `MaxVoices()`（默认为 `DefaultMaxVoices` 即 `30`），超限时跨所有分组抢占优先级最低的活跃声音（同优先级抢占最早者），并拒绝优先级严格更低的新声音，避免大量次要音效打断重要对白或主角音效。
- **项目配置与检查**：在 [`game.yaml`](project.md) 中声明 `audio.maxVoices`、`audio.concurrency` 与 `audio.duck`，并通过 `File.ConfigureMixer(mixer)` 安装。`go tool game check` 会校验 `*.sound.yaml` 文件引用的 `concurrency:` 分组名是否已在 `game.yaml` 中声明。
- **调试读数**：调用 `mixer.DebugSnapshot()`，或将 `Sound: mixer` 传入 [`gamedebug.Options`](gamedebug.md) 与 [`mcp.Config`](mcp.md)（`game_sound_readout`），即可查看活跃与淡出中的发声数、全局预算、各并发分组计数与统计（`refused`、`stolen`、`retriggered`）以及总线实时闪避增益。

## 总线效果链

`mixer.SetGroupEffects(group, ...)` 为分组配置一条按顺序执行的 DSP 总线效果链，`mixer.GroupEffects(group)` 可读回该链。可用效果包括 `sound.LowPass`、`sound.HighPass`、`sound.BandPass`、`sound.Notch`、`sound.PeakingEQ`、`sound.EQ`、`sound.LowShelf`、`sound.HighShelf`、`sound.Delay`、`sound.Reverb`、`sound.Convolution`、`sound.Chorus`、`sound.Phaser`、`sound.Distortion`、`sound.PitchShift`、`sound.Panner`、`sound.StereoWidth`、`sound.Binaural`、`sound.Compressor`、`sound.Limiter`、`sound.Gain` 和 `sound.Bitcrush`。
项目 `game.yaml` 中 `audio.buses` 的 `effects` 通过 [`project.File.ConfigureMixer`](project.md) 安装同样的效果链。

按作用分成几类：

- **滤波器**是二阶 RBJ biquad：`LowPass` 与 `HighPass` 保留一侧，`BandPass` 与 `Notch` 围绕某个频率工作，`PeakingEQ`、`LowShelf` 与 `HighShelf` 以 dB 改变一段频带，`EQ` 依次应用一组频带（`EQBandPeaking`、`EQBandLowShelf` 或 `EQBandHighShelf`），因此一个条目可以同时塑形多个频率。`Q` 不是正数时按巴特沃斯取值。
- **动态**是 `Compressor`（阈值、比率、起音与释放）、`SidechainCompressor`（在 `SoftwareMixer` 中由另一条总线作为侧链键控）、`Limiter`（逐采样削峰）和 `LookaheadLimiter`（5ms 前瞻、真峰值安全、带指数释放 `releaseMs` 的限制器）。
- **调制与失真**：`Chorus` 从以 `rateHz`、按 `depthMs` 围绕 20ms 摆动的延迟读取湿声副本；`Phaser` 让四级全通在 400 Hz 与 1600 Hz 之间扫频，带反馈与干湿比；`Distortion` 把采样放大指定 dB 后按 `DistortionClip`、`DistortionTanh` 或 `DistortionFold` 塑形；`PitchShift` 以重叠的 40ms Hann 颗粒按半音移调，缓冲区时长与时序保持不变。
- **房间**：`Reverb` 是 Freeverb 式的梳状与全通混响，不同房间主要只差在尾音长短。`Convolution(ir, wet)` 则用录制或烘焙的脉冲响应做混响，例如 `kiln acoustics -ir` 为每个房间写出的 IR：`sound.LoadImpulseResponse(fsys, path)` 或 `DecodeImpulseResponse` 读取单声道或立体声、8/16/24/32 位 PCM 或 32/64 位浮点、最长 10 秒的 WAV。IR 会重采样到混音器的采样率并缩放到单位能量，立体声 IR 让每个声道与自己那一侧卷积。均匀分区 FFT 卷积让湿声比干声晚 `ConvolutionPartitionFrames`（256 帧，48 kHz 下 5.3 ms），并让每个块的开销相同：经过 48 kHz、2 秒的立体声 IR，一个 256 帧的块在 Apple 芯片 Mac Studio 的单个核心上耗时 0.21 至 0.26 ms，是该块时长的 4% 至 5%（`BenchmarkConvolutionBlock`）。总线输入静音超过 IR 的长度后尾音已经衰减完，之后的块跳过变换，直到再次有声音。
- **摆位**：`Panner` 按等功率律在左右声道之间移动立体声（`pan` 取 -1 到 1，单声道不变），`StereoWidth` 在 0 处把立体声收成单声道、在 2 处加宽，`Binaural` 使用内置纯 Go HRTF 数据集按固定方位角（`-180..180°`）与仰角（`-90..90°`）对立体声进行双耳空间化。

所有内置效果都同时实现 `BusEffect`（无状态的原地 `ProcessSamples`，参数不可用如 NaN 时原样返回采样）与 `StatefulBusEffect`（供 `SoftwareMixer` 使用、每块零堆分配的有状态 `EffectInstance.Process`）。

效果链在音频源到达播放器之前、仍在内存中时生效：

- `Music.Play(src, fade)`（以及 `PlayLooped`、`PlaySections`、`PlayWithIntro`）在 src 持有内存中的 16-bit PCM WAV 或 Ogg Vorbis 数据时，先经音乐所属分组的效果链处理再播放处理结果。
- `mixer.LoadEffect(src, group, limit, done)` 以同样方式先处理再加载，然后像 `mixer.Effect` 一样包装成音效。该音效持有它加载的声音，调用方拿不到这个声音，因此用完后调用音效的 `Close` 释放它。
- `mixer.ProcessSource(group, src)` 单独暴露同一处理过程；编辑器的总线试听即使用它。

其他来源——URI，或内存中的 MP3、AAC 及非 PCM 的 WAV 数据——无法以这种方式处理，会不加效果播放，并按分组输出一条日志说明该来源跳过了效果。对已解码的 `*audio.Sound` 调用 `mixer.Effect(s, group, limit)` 同样不加效果：效果链在加载时应用，要听到效果请改用 `LoadEffect` 加载。在加载时处理整个缓冲区只是过渡方案；覆盖所有格式、作用于每个播放中声音的实时效果链计划在后续版本提供。

## 2D 定位音效

`Listener2D` 从 2D 摄像机所在的位置收听摆放在世界中的音效：摄像机左边的音效偏向左声道播放，右边的偏向右声道，离得越远声音越小。

```go
listener := sound.Listener2D{
	Position: math2d.V2(cam.X, cam.Y),
	Rotation: cam.Rotation,
	Near:     64,  // 64 个世界单位以内为满音量
	Far:      640, // 640 以外静音
	Rolloff:  sound.RolloffInverse,
}
hit.PlayAt(listener, math2d.V2(enemy.X, enemy.Y), audio.Voice{Volume: 0.9})
```

- `Position` 和 `Rotation` 跟随摄像机，例如取 `tilemap.Camera` 的 `X`、`Y` 和 `Rotation`，这样摄像机旋转时左右仍按画面来算。距离以世界单位计，不受摄像机缩放影响。
- `Gain(pos)` 在 `Near` 以内为 `1`，在 `Far` 及更远处为 `0`（默认 `FarMode: sound.FarModeCull`），两者之间按 `Rolloff` 衰减：`RolloffLinear`（默认）为直线下降，`RolloffInverse` 按 `RolloffFactor`（默认 `1`）塑形并重新缩放使其在 `Far` 处恰好为 `0`，`RolloffExponential` 按 `RolloffFactor`（默认 `2`）塑形并重新缩放使其在 `Far` 处恰好为 `0`。在 `Listener2D` 或 `Spatial2DOptions` 上设置 `FarMode: sound.FarModeClamp` 可将距离钳制在 `Far`，使超出 `Far` 的声源继续按 `Far` 处的未重缩放衰减音量播放。`Far` 不大于 `Near`、为无穷大或 `NaN` 时关闭距离衰减。
- `Pan(pos)` 是音效在画面横向上的偏移除以 `PanWidth`，先限制在 `[-1, 1]` 再乘以 `[0, 1]` 范围内的 `PanningStrength`（默认 `1`；设置 `HasPanningStrength: true, PanningStrength: 0` 可居中播放，或设为 `0.5` 等比例避免离屏声源 100% 硬声像偏移）。`PanWidth` 为 `0` 时取 `Far`。正上方或正下方的音效居中播放。
- `Spatialize(pos, opts)` / `Spatialize2D` 与 `VoiceWithOptions(pos, v, opts)` 支持单声源 `Spatial2DOptions` 覆盖（`Near`、`Far`、`Rolloff`、`RolloffFactor`、`PanWidth`、`PanningStrength`）以及 2D 定向声锥（`SourceForward`、`InnerConeAngle`、`OuterConeAngle`、`OuterGain`）。
- `PlayAt(l, pos, v)` 播放一次性发声，以 `v.Volume * l.Gain(pos)` 并用 `l.Pan(pos)` 替换 `v.Pan`。超出 `Far` 时返回 `false`、不播放，因此听不到的音效不会占用发声数，也不计入 `Limit`。
- `Play2D(l, pos, v)`（以及 `Play2DWith` / `Play2DOptions`）返回实时 `*Playback2D` 句柄，可在播放期间更新位置（`SetPosition`）、速度（`SetVelocity`）、空间选项（`SetOptions`）、多普勒开关（`SetDoppler`）、距离低通截止频率（`SetFarCutoffHz`）以及 2D 遮挡（`SetOcclusion(factor, cutoffHz)`）。调用 `Mixer.SetListener2D(l)` 会立即刷新所有活跃 `Playback2D` 的音量、实时立体声声像（`audio.Playback.SetPan`）、多普勒速率与有效低通截止频率（距离与遮挡正截止频率中的较小值，在软件混音发声上实时生效）。
- `Cue.PlayAt(l, pos)` 与 `Cue.Play2D(l, pos)` 选出 cue 的下一个变体，并以该变体的音量和音高在 `pos` 处播放。
- `Voice(pos, v)` 返回 `PlayAt` 会使用的 voice，用于直接播放 `audio.Sound`。音效听不到时会设置 `Muted`，因为 `audio` 会把音量 `0` 当作满音量播放。
- 摄像机旋转只影响声像，距离不受其影响；`Rotation` 为无穷大或 `NaN` 时按 `0` 处理。

## 3D 定位音效

`Listener3D` 在右手 Y 轴朝上的 3D 世界（`+X` 向右、`+Y` 向上、`-Z` 向前，与 `math3d` 和 `scene3d.Camera` 一致）中收听音效。`sound.Vec3` 与 `math3d.Vec3` 具有完全相同的字段布局，因此可以直接用 `sound.Vec3(...)` 转换摄像机向量：

```go
listener := sound.Listener3D{
	Position: sound.Vec3(cam.Pos),
	Velocity: sound.Vec3(camVel),
	Forward:  sound.Vec3(cam.Forward()),
	Up:       sound.Vec3(cam.Up()),
	Near:     2,
	Far:      40,
	Rolloff:  sound.RolloffInverse,
}
mixer.SetListener3D(listener)

// 一次性 3D 音效（对应 Effect.PlayAt）：
hit.PlayAt3D(listener, sound.Vec3(enemyPos), audio.Voice{Volume: 0.9})

// 支持实时声像、多普勒频移与距离低通滤波的实时 3D 播放：
engine := loopSFX.Play3D(sound.Vec3(shipPos), audio.Voice{Loop: true}, sound.Spatial3DOptions{
	Doppler:     true,
	Velocity:    sound.Vec3(shipVel),
	FarCutoffHz: 800,
})
engine.SetPosition(sound.Vec3(nextShipPos))
engine.SetVelocity(sound.Vec3(nextShipVel))
```

- **距离衰减**：`Gain(pos)` 在 `Near` 以内为 `1`，在 `Far` 及更远处为 `0`（默认 `FarMode: sound.FarModeCull`），两者之间按 `Rolloff`（`RolloffLinear`、`RolloffInverse` 或 `RolloffExponential`，可通过 `RolloffFactor` 调整陡峭度）衰减。在 `Listener3D` 或 `Spatial3DOptions` 上设置 `FarMode: sound.FarModeClamp` 可将距离钳制在 `Far`，使超出 `Far` 的声源保持在 `Far` 处的未重缩放衰减音量继续播放。`Far` 不大于 `Near`、为无穷大或 `NaN` 时关闭距离衰减。
- **后方头影衰减**：位于听者后方（`dot(dir, forward) < 0`）的声源从侧面平面的 `1` 线性衰减到正后方的 `RearGain`（`RearGain` 为零、负数或 `NaN` 时默认使用 `DefaultRearGain` 即 `0.7`；设为 `1` 可关闭）。因此摄像机身后的音效比前方等距音效更轻，同时仍准确偏向其所在左右声道。
- **实时立体声声像**：`Pan(pos)` 将听者指向声源的单位方向投影到听者右轴（`dot(dir, right)`），限制在 `[-1, 1]`。位于听者原点、正前、正后、正上、正下或含 `NaN` 坐标的声源居中（`0`）播放。设置正有限值 `PanWidth` 可改用类似 `Listener2D` 的横向偏移线性声像。移动听者（`Mixer.SetListener3D`）或移动声源（`Playback3D.SetPosition` / `SetOptions`）都会通过 `audio.Playback.SetVolume` 和 `audio.Playback.SetPan` 实时更新音量与声像。
- **按需开启的多普勒频移**：在 `Spatial3DOptions` / `Spatial2DOptions` 中设置 `Doppler: true`（或在 `.sound.yaml` 资源中设置 `doppler: true`），并传入 `Listener3D.Velocity` / `Playback3D.SetVelocity`（或 2D 对应方法）。多普勒频移倍率 `(c + k*vL) / (c + k*vS)` 使用 `SpeedOfSound`（默认 `DefaultSpeedOfSound` 即 `343`）与 `DopplerScale`（默认 `1`），安全钳制在 `[MinDopplerRatio, MaxDopplerRatio]`（`[0.5, 2.0]`）内并防范 `NaN`、无穷大、零距离与超音速接近速度；最终发声速率（基础速率乘以多普勒倍率）钳制在 `audio.Voice.Rate` 的 `[0.25, 4.0]` 范围内。`Doppler` 为 `false` 时，速度变化不会改动播放速率。
- **距离低通滤波（`farCutoffHz`）**：在 `Spatial3DOptions` / `Spatial2DOptions`（或 `.sound.yaml` 的 `spatial.farCutoffHz`）中设置 `FarCutoffHz`，即可通过 `DistanceCutoffHz` 与 `Playback3D.CutoffHz()` / `Playback2D.CutoffHz()` 在 `Near`（直通，`0`）与 `Far`（`farCutoffHz`）之间按对数插值计算低通截止频率。启用实时软件混音输出（`NewRealtimeMixer` / `Mixer.EnableSoftwareOutput`）后，`Mixer.SetListener3D`、`Playback3D.SetPosition` 与 `Playback3D.SetOptions` 会立即在音频线程上实时应用该低通滤波；在硬件 `audio.Playback` 发声（无单声源滤波器）上，可将 PCM 经 `SoftwareMixer.NewVoice()` / `SoftwareVoice.SetCutoffHz` 与 `SoftwareMixer.MixVoice` 混音以获得无爆音、每块零分配的距离低通滤波。
- **定向声源锥与单声源覆盖**：将 `Spatial3DOptions` 传入 `Listener3D.Spatialize`、`Spatialize3D`、`Listener3D.VoiceWithOptions`、`Effect.Play3D` 或 `Cue.Play3D`，可配置定向发射锥（`SourceForward`、`InnerConeAngle`、`OuterConeAngle`、`OuterGain`）、单声源 `PanningModel`（零值 `PanningEqualPower` 继承 `Listener3D.SpatialMode` / `Mixer.SpatialMode`，`PanningHRTF` 为单个声源按需启用 HRTF），或覆盖单个声源的 `Near`/`Far`/`Rolloff`/`RolloffFactor`。
- **双耳 HRTF 与耳机模式**：在 `Listener3D` 上设置 `SpatialMode: sound.SpatialModeHRTF`，在 `Spatial3DOptions` 或 `SoftwareVoice.SetPanningModel` 上设置 `PanningModel: sound.PanningHRTF`（`SoftwareVoice.SetPanningModel(sound.PanningEqualPower)` 直接选择等功率立体声），或调用 `Mixer.SetHeadphoneMode(true)` / `Mixer.SetSpatialMode(sound.SpatialModeHRTF)`（以及 `SoftwareMixer`、`SoftwareVoice` 的对应方法，或独立的 `BinauralVoice` 与 `DefaultHRTFDataset` / `NewHRTFDataset`），即可为软件混音 3D 声音启用 Woodworth-Schlosberg 分数延迟 ITD、频率相关头影 ILD、前后耳廓频谱差、仰角线索与无爆音滤波器交叉淡化（`testing.AllocsPerRun == 0`）。HRTF 实际生效时会自动跳过平坦的 `DefaultRearGain` 乘子（由 HRIR 直接建模后方衰减）；硬件播放与单声道模式下仍保留 `DefaultRearGain`。
- **3D 声学遮挡、声学门洞与早期反射**：使用 `acoustics3d.NewPhysics3DOccluder(world, layerMask, materialLookup)`（`pkg/sound/acoustics3d`）或自定义 `AcousticOccluder` 创建 `AcousticEngine`，注册 `Zone` 与 `AcousticPortal` 门洞（通过 `SetPortalOpenness` 动态开关），经 `Mixer.SetAcoustics` 挂载后每帧调用 `Mixer.StepAcoustics(dt)`（或在 3D 场景中通过 `SoundScene3D.EnablePhysicsAcoustics` 直接绑定 YAML 中的 `soundPortal`、`acousticMaterial`、`soundZone.absorption` 与 `soundZone.earlyReflections`）。实心墙体会按 `AcousticMaterial` 平滑降低直达声增益与低通 `CutoffHz`，并支持 `SampleRays`、`SourceRadius`、`UpdateInterval` 与轮询 `RaycastBudget`；同房间障碍物仅衰减直达声并保留湿混响发送量；打开 `AcousticPortal` 会使墙后声源沿最短开放门洞路径传播，将表观 3D 声像拉向门口；`EarlyReflectionBank` / `EarlyReflections` 则提供 4–8 路无锁、每块零分配的滤波延迟抽头，由邻近射线命中或 `Zone` 鞋盒尺寸自动驱动。
- **姿态辅助与 Cue**：`Listener3D.SetPose(pos, forward, up)`、`Listener3D.LookAt(target, up)` 与 `Listener3D.Direction(pos)` 用于更新姿态并查询听者相对方位角/仰角（`Spatial3D.AzimuthDeg`、`Spatial3D.ElevationDeg`）；`Cue.PlayAt3D` 和 `Cue.Play3D` 可在 3D 空间中播放随机化音效变体。

## 声音区域

`sound.Zone` 定义一个 2D 或 3D 空间区域（`RectZone`、`CircleZone`、`BoxZone`、`SphereZone` 或自定义 `ZoneShape`），在听者进入区域时激活指定混音总线和/或驱动 `SoftwareMixer` 的辅助混响发送量，并在进出区域时按 `Fade` 时长平滑渐变：

```go
zones := mixer.SetZones("outdoor",
	sound.Zone{
		Name:       "cave",
		Shape:      sound.BoxZone{Min: sound.V3(10, -5, -5), Max: sound.V3(30, 5, 5)},
		Bus:        "cave",
		ReverbSend: 0.8,                  // [0, 1] 范围内的辅助混响发送量
		Fade:       500 * time.Millisecond,
		Priority:   1,
	},
)

// 每帧更新：
activeBus := mixer.StepZones3D(sound.Vec3(cam.Pos), dt)
zones.ApplySoftware(swMixer, "cave") // 平滑渐变 cave -> reverb 发送量
```

- **无损总线交叉淡化**：`Mixer.SetZones`、`StepZones2D`、`StepZones3D` 与 `ZoneRouter.ApplyMixer` 使用临时区域增益乘子淡入淡出总线，不会覆盖玩家保存在 `core.Storage` 中的音量设置。
- **辅助混响发送**：`SoftwareMixer.SetBusSend(bus, sendBus, amount)` 将 `bus` 的效果后信号按比例发送到 `sendBus`（默认 `DefaultReverbSendBus` 即 `"reverb"`），并自动忽略自发送以避免反馈环路。`ZoneRouter.ApplySoftware` 随各区域 `Fade` 时长平滑更新发送量。
- **每个房间一条卷积总线**：给每个房间的区域设置各自的 `SendBus`，并在那条总线上放该房间 IR 的 `Convolution`，这样从一个房间走进另一个房间时，前一个房间的发送淡出、后一个淡入，前一个房间的尾音继续衰减。实时 `Mixer` 会把每个变化的发送量在一个渲染块内线性过渡，所以随区域淡变移动的发送量不会产生爆音。
- **重叠区域与安全性**：多个区域同时包含听者时，`Priority` 较高者胜出（优先级相同时按注册顺序决出）。固定 `dt` 下步进完全确定，含 `NaN` 的听者坐标视为位于所有区域之外。

## 单声道音频与左右平衡

单耳听力玩家可能会漏掉偏向另一声道的定位音效。`Mixer` 为通过它播放的所有音效（`Effect.Play`、`Effect.PlayAt`、`Effect.PlayAt3D`、`Effect.Play3D` 及对应 `Cue` 方法）提供单声道居中与立体声左右平衡控制：

```go
mixer.SetMono(true)      // 将所有发声的声像居中为 0，同时保留距离、后方与声源锥衰减
mixer.FollowSystemMono() // 恢复跟随操作系统的单声道音频开关
mixer.SetBalance(-0.3)   // 关闭单声道时将立体声声像向左偏移 0.3（截断在 [-1, 1]）
```

- **单声道模式**：当 `mixer.Mono()` 为 `true` 时，混音器启动或更新的每个声音都会以声像 `0` 播放，同时完整保留距离、后方头影和定向声源锥衰减；双耳 HRTF 处理（`BinauralVoice`、`SoftwareVoice`、`SoftwareMixer` 与 `Mixer`）会平滑交叉淡出并干净绕过，避免单声道合混引入梳状滤波染色。`Mixer` 也会将单声道切换同步到 `audio.SetMonoOutput`。`Listener2D.Pan`、`Listener3D.Pan` 与 `Playback3D.Pan()` 仍返回听者计算出的真实几何方向，因此方向性字幕（`a11y.CaptionTrack.ShowSFXAt`）仍能保留声音原本的方向。
- **左右平衡**：`SetBalance(float32)` 设置 `[-1, 1]` 内的平衡偏移（`-1` 极左、`0` 居中、`+1` 极右；越界值会被截断，`NaN` 归 `0`）。未开启单声道时，每个声音的声像会叠加 `Balance()` 并截断到 `[-1, 1]`；开启单声道时声音始终以声像 `0` 播放，但已设置的平衡值会保留，待关闭单声道后继续生效。
- **系统开关与玩家设置**：在显式调用 `SetMono` 之前，`NewMixer` 会跟随平台的单声道音频开关，调用 `FollowSystemMono()` 可重新恢复跟随系统。单声道、左右平衡与耳机 HRTF 偏好均保存在 `save.AudioSettings`（`Mono *bool`，`nil` 表示跟随系统；`Balance float64` 范围 `[-1, 1]`；`HeadphoneMode bool`）中，由 `save.Apply` 应用到 `SettingsTargets.Sound`，并在 `gameui.SettingsMenu` 的音频标签页中提供 **Mono Audio** 与 **Balance** 两行控件。
- **立体声资源**：开启单声道时，混音器还会开启 `audio.SetMonoOutput`，把立体声音频文件（如立体声配乐或环境音）混为单声道；只有由它开启的单声道输出才会由它关闭。

## Music 与交叉淡化

`mixer.Music(group)` 通过 `audio.Player` 播放较长的流式音轨，同一时间只播一首，并支持平滑的交叉淡化（crossfade）：

```go
music := mixer.Music("music")
music.Loop = true
music.Play(audio.Source{URI: "asset:music/overworld.m4a"}, 2*time.Second)
```

- `Loop`：设为 `true` 后，之后通过 `Play` 启动的音轨都会在播完时循环。
- `Play(src, fade)`：立即以静音状态开始播放新音轨，按显示帧（`core.Scope.Animate`）在 `fade` 时长内把它淡入、同时把正在播放的音轨淡出，旧音轨静音后立即关闭。`fade <= 0` 时立即切换。在一次交叉淡化尚未完成时再次调用 `Play`，正在淡入的音轨也会从当前音量平滑淡出。
- `Stop(fade)`：在 `fade` 时长内淡出并关闭所有音乐播放器（`fade <= 0` 时立即停止）。
- 持有内存中 16-bit PCM WAV 或 Ogg Vorbis 数据的 `src` 会先经过所属分组的[总线效果链](#总线效果链)处理再播放；其他来源原样播放。

### 前奏与循环音乐

大多数游戏配乐都是前奏只播一次，随后主体部分无限循环。

**推荐：使用单文件与 `PlayLooped`**

把前奏与循环段放在同一个音频文件中，并将循环起点时间传给 `PlayLooped(src, loopStart, fade)`：

```go
music.PlayLooped(
	audio.Source{URI: "asset:music/boss.m4a"},
	12*time.Second, // 0s..12s 的前奏只播一次，随后 12s..结尾反复循环
	time.Second,
)
```

`PlayLooped` 只创建一个带 `audio.PlayerOptions.LoopStart` 的 `audio.Player`，循环回跳直接在原生播放器内部完成，不会产生双播放器切换的空隙或爆音。无论 `music.Loop` 为何值它都会循环（且不会改动后续 `Play` 所用的 `music.Loop`），与 `Play` 一样支持交叉淡化、暂停与内存 16-bit PCM WAV 和 Ogg Vorbis 的总线效果链；`loopStart <= 0`（或 `>= 音轨时长`）时会循环整首音轨，`src` 为空时则在 `fade` 内停止音乐。

循环点写在文件里时，例如声音导入设置中的 `loop`，`game assets` 会把它写进 WAV 的 `smpl` 块，这时用 `PlayAuthoredLoop(src, fade)` 播放，代码里不再写循环点。它读取内存中 WAV 的 `smpl` 块里第一个正向循环（`sound.WAVLoop` 以时间返回它）；循环终点早于文件结尾时，终点之后的帧不播放；`src` 没有这样的循环时，循环整首音轨。AAC 和 MP3 文件不带循环点，`game assets` 会把它们的循环记录在生成的资源清单里；以 URI 或清单中的嵌入字节给出音源时，`PlayAuthoredLoop` 都能找到它，没有自己循环区域的交互音乐片段也一样，`sound.AuthoredLoop(path)` 则返回它。以 URI 给出的 WAV 不会读取字节，因此循环整首：

```go
music.PlayAuthoredLoop(audio.Source{Data: bossWAV}, time.Second)
```

AAC 或 MP3 文件末尾带有编码器补齐的静音，在文件结尾处循环会让每一遍都留下短暂的空白。`PlayLoopedRange(src, loopStart, loopEnd, fade)` 经 `audio.PlayerOptions.LoopEnd` 在乐曲真正的结尾 `loopEnd` 处回到 `loopStart`；`loopEnd <= 0`、不晚于循环起点或不早于音轨结尾时，与 `PlayLooped` 一样在音轨结尾处循环。

**拆分文件时使用 `PlaySections` / `PlayWithIntro`**

当前奏和循环段分别位于两个独立文件、不便合并为单文件时，可以使用 `PlaySections(intro, loop, fade)` 或 `PlayWithIntro(sound.SectionedTrack{Intro, Loop}, fade)`：

```go
music.PlayWithIntro(sound.SectionedTrack{
	Intro: audio.Source{URI: "asset:music/boss_intro.m4a"},
	Loop:  audio.Source{URI: "asset:music/boss_loop.m4a"},
}, time.Second)
```

- `PlaySections` 以不循环的方式播放 `intro`、预加载开启循环的 `loop`，并在后端报告 `intro` 时长与进度时通过 `OnProgress` 在 `intro` 结束前略微提前调度 `loop` 起播（未知时长时回退到 `OnEnd`），同时让 `intro` 播完剩余采样后再关闭。
- 在前奏结束前停止或切换其他音轨会取消 `loop`，使其永不起播。
- `intro` 为空时直接循环播放 `loop`；`loop` 为空时仅播一次 `intro`；两者都为空时在 `fade` 内停止音乐。
- 由于双文件播放需要跨引擎事件轮次协调两个独立的 `audio.Player`，在高负载或 Web 平台上仍可能留下细微接缝或重叠。只要能控制音频资源，优先使用单文件配合 `PlayLooped`。

### Web 自动播放与首次交互解锁

在 Web 平台上，浏览器在页面收到首次用户交互前会拒绝播放音频（`audio.NotAllowed`）。你仍可以像在原生平台上一样在初始化阶段直接调用 `music.Play`（或 `PlayLooped` / `PlaySections`）：

- 当音乐播放器因 `audio.NotAllowed` 失败时，该音轨会保持为当前音轨并停在位置 `0`，完整保留其分组音量、交叉淡化进度、循环设置以及已就绪的前奏衔接，`music.Blocked()` 会返回 `true`。其他错误（如解码失败）仍会照常结束该音轨。
- 平台一允许播放（`audio.OnAllowed`），混音器就会自行调用 `Unblock()`。同时把混音器赋给 [`input.Actions`](input.md) 的 `actions.Mixer = mixer`，即可在中断后于点击、触摸或按键时重试；对于不经过 `input.Actions` 的独立按压回调（如 HUD 按钮），也可以直接调用 `mixer.Unblock()`。
- `music.Blocked()` 是响应式的，在视图中读取它即可展示“点击开启声音”提示，并在解锁后自动隐藏：

```go
core.Show{
	When: music.Blocked,
	Then: func(*core.Scope) core.Node {
		return core.Text{Content: "点击开启声音"}
	},
}
```

## 随游戏暂停

打开暂停菜单时调用 `mixer.SetPaused(true)` 暂停玩法音频，关闭菜单时调用 `mixer.SetPaused(false)` 恢复：

- **玩法分组**（未标记豁免的分组）：正在播放的 `Effect` 会通过各自的 `audio.Playback` 静音而不停止，新的 `Effect.Play` 调用返回 `false`，`Music` 在当前位置暂停。恢复后，仍在播放的音效恢复原音量，音乐从暂停处继续播放。由于 NSGo v0.3.0 的 `audio.Playback` 只提供音量、速率和停止控制而没有播放头暂停命令，如果暂停时间长于短一次性音效的剩余时长，它会在静音中自然结束；循环音效和 `Music`（`audio.Player`）则会从原处恢复。
- **豁免分组**：调用 `mixer.SetPauseExempt("ui", true)` 让暂停菜单点击音或菜单音乐在 `mixer.Paused()` 为 `true` 时继续播放。`mixer.PauseExempt(group)` 查询分组是否豁免，在暂停期间切换豁免状态会立即生效。
- **与循环同步**：把 `mixer.SetPaused` 赋给 [`gameloop.Loop.OnPause`](loop.md#暂停与同步子系统)，当 `loop.SetPaused` 或 `loop.Paused` 变化时，玩法音频会自动随循环暂停和恢复：

```go
mixer.SetPauseExempt("ui", true)
loop := &gameloop.Loop{
	Rate:    60,
	OnPause: mixer.SetPaused,
	Update:  stepWorld,
	Draw:    renderWorld,
}
loop.Run(cx)
```

## 后台静音

`NewMixer` 以与 `gameloop.Loop.Run` 相同的条件监听 `cx.Env().Lifecycle()`，因此切入后台和回到前台时音频会与游戏循环同步暂停和恢复：

- 应用进入 **`core.LifecycleBackground`**（桌面端最小化、隐藏或被完全遮挡；iOS 或 Android 退到后台）时，混音器会把所有正在播放的音效静音（包括 `"ui"` 等暂停豁免分组）、忽略新的 `Effect.Play` 调用，并暂停所有音乐。
- 窗口回到 **`core.LifecycleActive`** 或 **`core.LifecycleInactive`**（窗口可见，包括桌面端失焦状态）时，暂停豁免分组立即恢复；玩法分组只有在 `mixer.Paused()` 为 `false` 时才恢复——因此暂停菜单仍打开时从后台切回前台，玩法音效仍保持静音，玩法音乐仍停在原位置，直到关闭菜单才继续播放。

## 为过场动画挂起

`mixer.Suspend()` 像进入后台一样让混音器静音，直到调用它返回的 `resume` 函数为止：正在播放的音效静音，新的 `Effect.Play` 调用不再发声，音乐暂停，恢复后从暂停处继续。挂起可以嵌套，只有每个 `Suspend` 都恢复之后混音器才重新发声；同一个 `resume` 调用两次不会多做什么。`mixer.Suspended()` 报告是否还有未恢复的挂起。

```go
resume := mixer.Suspend()
// ……其他东西在占用扬声器……
resume()
```

[cutscene](cutscene.md) 的 `Player` 在视频播放期间会挂起混音器。

## 流式编解码器

`sound` 内置纯 Go、零 cgo 的流式解码器，均实现 `AudioStream` 接口（与 `nsgo/audio/sequence.Reader` 互操作）：`NewWAVStream`（8/16/24/32-bit 整型 PCM 与 32-bit IEEE 浮点，含 `WAVE_FORMAT_EXTENSIBLE`）、`NewFLACStream`、`NewOpusStream`（48 kHz Ogg Opus，支持 pre-skip、输出增益与 granule 裁剪）以及 `NewOggStream`（Ogg Vorbis）。`OpenStream` 自动识别容器头；`DecodeWAV`、`DecodePCM`、`DecodeFLAC`、`DecodeOpus`、`DecodeOgg` 与 `DecodeAudio` 用于整体解码。

- **有界内存 `StreamTrack` 与抗混叠重采样**：`NewStreamTrack` 为任意 `AudioStream` 提供可配置的 16–64 KiB 前瞻环形缓冲、在降采样时抑制奈奎斯特混叠的 Blackman-Harris 加窗 sinc 重采样器，以及采样级精确的 `LoopStart`/`LoopEnd` 循环衔接。
- **采样锁定多轨流式播放**：`NewMultiStemStream` 在同一采样时钟上同步推进多条 `AudioStream`，支持无锁单轨 `SetStemVolume` 平滑调音与原子 `SeekFrame`。配合 `EnableSoftwareOutput` 使用 `Music.PlayStream` / `PlayStreamLooped` / `PlayStems` 或 `InteractiveOptions.OpenStream`，即可在有界内存中流式播放长多层自适应音乐，无需回退到 `audio.Player`。
- **回退路径**：未启用软件输出时，`audio.Source.Data` 中的内存 Ogg Vorbis、Ogg Opus 与 FLAC 数据会先转码为 16-bit WAV 再交给平台播放器并经过分组总线效果链。播放时多于两个声道会混缩为立体声。`go tool game audio` 与 `game assets` 同样接受 `.ogg` 输入。
- **去掉解码器**：凡是使用 `Mixer` 的应用都会链接 FLAC、Ogg Opus 与 Ogg Vorbis 解码器，在 Brotli 压缩后的 Web 构建中约占 490 KB。不使用某种格式的应用可以用构建标签 `nsgo_noflac`、`nsgo_noopus` 或 `nsgo_novorbis` 去掉对应的解码器，例如在 `nsgo.yaml` 的 `build` 下写 `release_tags: [release, nsgo_noflac, nsgo_noopus, nsgo_novorbis]`。此后被去掉的格式的音源会原样交给平台解码器，平台支持时仍能播放；`OpenStream`、`NewFLACStream`、`NewOpusStream`、`NewOggStream` 和各 `Decode` 函数则返回包装了 `ErrUnsupportedFormat` 与 `audio.NotSupported` 的错误。

## 使用 nsgotest 测试

在 `nsgotest` 中传入 `nsgotest.Environment(core.Environment{Audio: true})` 并设置 `app.AudioDurations`，即可确定性地测试并发上限、交叉淡化、持久化存储和后台静音：

```go
package mygame_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestMixerCrossfadeAndMute(t *testing.T) {
	var mixer *sound.Mixer
	var music *sound.Music

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "sound")
		music = mixer.Music("music")
		music.Loop = true
		return core.View{}
	},
		nsgotest.Environment(core.Environment{Audio: true}),
		func(a *nsgotest.App) {
			a.AudioDurations = map[string]time.Duration{
				"asset:a.m4a": time.Minute,
				"asset:b.m4a": time.Minute,
			}
		},
	)

	mixer.SetVolume("music", 0.5)
	music.Play(audio.Source{URI: "asset:a.m4a"}, 0)
	music.Play(audio.Source{URI: "asset:b.m4a"}, time.Second)
	app.Advance(1100 * time.Millisecond)

	if !app.Players[0].Closed || !app.Players[1].Playing {
		t.Fatalf("expected track A closed and track B playing")
	}

	app.SetEnvironment(core.Environment{Audio: true, Lifecycle: core.LifecycleBackground})
	app.Settle()
	if app.Players[1].Playing {
		t.Fatal("expected music paused in background")
	}
}
```

## 空间声音的字幕

在 `Effect.Caption`、`CueOptions.Caption` / `Cue.SetCaption` 或 `*.sound.yaml` 资源的 `caption:`（`resource.Sound.Caption`）上配置 `sound.Caption`（指向 `l10n` 字符串表的 `Key` 或直接回退文本、`Kind`：`sound.CaptionSFX` / `sound.CaptionImportant` / `sound.CaptionMusic` / `sound.CaptionChatter` 以及 `MinInterval`），再通过 `a11y.BindSoundCaptions`（底层安装 `Mixer.SetCaptionHandler`）一次性接到混音器：

```go
_, unbind := a11y.BindSoundCaptions(mixer, captions, a11y.SoundCaptionOptions{
	Localizer: localizer,
})
defer unbind()

door.Caption = sound.Caption{
	Key:         "sfx.door_creak",
	Kind:        sound.CaptionSFX,
	MinInterval: 300 * time.Millisecond,
}
```

每次 `PlayAt`、`PlayAt3D`、`Play3D`（以及它们的 `With` 和 `Cue` 形式）都会发出 `sound.CaptionEvent`，携带单声道居中前的真实立体声 `Pan`、3D 前后投影 `Front`（`Spatial3D.Front`，`+1` 正前到 `-1` 正后）、屏幕方位角 `Angle` 与可听响度 `Loudness`，让 `CaptionsView` 与 `SoundIndicatorView` 与听者感知一致。普通的 `Play` 也会以 `Positional: false`、`Pan: 0` 上报带有字幕的音效。

若只需按单个音效注册回调而不安装全局混音器处理器，`Effect.SetCaption(label, callback)` 会在空间播放（`PlayAt`、`PlayAt3D`、`Play3D` 及其 `With` / `Cue` 形式）时传入 `label` 与声像，可直接配合 `a11y.CaptionEmitter.Emit` 使用：

```go
emitter := a11y.NewCaptionEmitter(captions)
door.SetCaption("门吱呀作响", func(label string, pan float32) {
	emitter.Emit(label, a11y.CaptionSFX, pan, 0)
})
```

动画资源现在可包含定时 `sounds` 与嵌套 `clips` 关键帧，事件也可携带供游戏回调使用的标量 `args`。

### 场景发声器与区域

场景对象可引用带自动播放、循环、距离裁剪、远距截止滤波和多普勒意图的 `sound` 资源。`soundZone` 记录定义监听器进入区域时使用的总线及淡入/混响发送值。

### 声音资源

`resource.Sound` 文件（`*.sound.yaml`）定义总线、声音限制、确定性变体模式、音高与音量范围、带权重的音频片段、可选 3D 衰减，以及可选的 `caption`（`key`、`kind: sfx | important | music | chatter`、`minInterval`），可通过 `SoundCaption.SoundCaption()` 转为 `sound.Caption`。`animclip` 的声音关键帧和场景声音发射器会自动应用该字幕；所播放的 `Effect` 或 `Cue` 自身设置的字幕优先。

`limit` 限制整个声音（所有变体合计）同时播放的声音数：达到上限后，新播放会停掉最早的一个。`mode` 可取 `randomNoRepeat`（默认）、`random` 或 `sequential`；`seed` 固定变体、音高与音量的序列，不设时由该文件构建的每个 cue 各自播放不同的序列。`Sound.LoadCue(mixer, open, seed, done)` 通过 `mixer.LoadEffect` 把每个变体加载到声音的总线（未设置时为 `effects`），再把 cue 交给 `done`；cue 持有这些效果，直到调用它的 `Close`。`Sound.NewCue(seed)` 构建同样的 cue 但不加载，供自行加载变体并用 `Cue.SetEffect` 逐个挂上的调用方使用，动画片段的声音关键帧就是这样做的。在 Go 中，`CueOptions.Limit` 为任意 cue 设置同样的共享上限，`Cue.JoinLimit` 让另一个效果也计入该上限，`CueOptions.Sequential` 按顺序选择片段；每个效果自身的 `Limit` 仍然生效。

### 自适应音乐资源

`resource.Music` 文件（`*.music.yaml`）定义自适应曲目的 `bpm`、`beatsPerBar`、命名 `clips`（每个片段指定单个 `source` 或多条同步 `stems`，以及可选的 `loop` 与 `next`）、切换表 `transitions`（`from`、`to`、`at: immediate | beat | bar | clipEnd`、`enter: start | sameTime | sameBar`、`fadeOut`、`fadeIn` 与可选过渡过门片段 `via`）、叠加在音乐之上的 `stingers`（`clip`、`at: immediate | beat | bar`），以及可选的播放列表 `playlist`（`order: linear | sequential | shuffle`、`crossfade`、`seed`）。音频路径均为项目相对路径，由 `resource.Parse` 校验、由 `game check` 检查文件是否存在，并由 `game mv` 与 `game index` 原地跟踪改写。

将加载得到的 `*resource.Music`（或 `sound.MusicPiece`）直接传给 `Mixer.Interactive` 或 `Mixer.InteractiveWith`：

```go
func startAdaptiveMusic(mixer *sound.Mixer, lib *resource.Library) (*sound.InteractiveMusic, error) {
	piece, err := lib.Music("music/level1.music.yaml")
	if err != nil {
		return nil, err
	}
	im := mixer.Interactive("music", piece)
	if err := im.Play("explore"); err != nil {
		return nil, err
	}
	im.SetStemVolume("combat", 1, 0) // 先静音主奏 stem，战斗升温后再淡入
	im.OnBeat(func(beat int) {
		_ = beat
	})
	_ = im.SwitchTo("combat") // 等待下一小节切入（如配置了 via 过门则播放一次后接入）
	return im, nil
}
```

当 `audio.CanSchedule` 为真且音频片段在引擎的 `audio.SoundLimits` 范围内时，`InteractiveMusic` 通过 `audio.Now` 与 `audio.Voice.StartAt` 调度切换、`via` 过门及同步 stem，使切换精准落在下一拍/下一小节，且各 stem 在同一采样时刻起播；当 `audio.CanSchedule` 为假（或长曲目超出 `SoundLimits`）时，自动回退到基于最近引擎帧的 `audio.Player`，同样支持 `Blocked()` / `Mixer.Unblock()`、暂停与总线闪避。可使用 `FadeStemVolume` 平滑淡入淡出单条 stem，使用 `PlayPlaylist` / `SetPlaylistSeed` 运行顺序或按种子确定性乱序的交叉淡化播放列表（跨循环无相邻重复），并通过 `SetTiming`（或 `InteractiveOptions.Timing`）接入变速/变拍的 `*rhythm.Timing`。完整示例见 [`examples/adaptivemusic`](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/adaptivemusic)。

设置了 `loop: true` 的片段可以只循环一个区间：给出 `loopStart` 与 `loopEnd`（单位为秒，`loopEnd` 默认为片段结尾）时，第一遍从片段开头播放到 `loopEnd`，之后每一遍都从 `loopStart` 开始，因此前奏只播放一次，无需单独成为一个片段。所有 stem 使用同一区间。两者都未设置时，如果第一个音源是内存中的 WAV 且带有制作时写入的循环点，则循环该区间，与 `PlayAuthoredLoop` 相同。`Beat` 与 `Bar` 在循环中持续累加，而 `at: beat | bar | clipEnd` 与 `enter: sameTime | sameBar` 按区间内的位置计算。

切换的 `enter`（`MusicTransition.Enter`）决定目标片段从哪里开始：`start`（默认）从头播放；`sameTime` 从离场片段已播放到的位置开始，按目标片段长度取模；`sameBar` 从同一小节开始（按目标片段的完整小节数取模），并落在该小节内已到达的整拍上。这样共享小节网格的各强度层会接着当前乐句继续，而不是从头重来。经过 `via` 时，播放位置在过门期间继续推进。`audio.Voice` 无法从中途开始播放声音，因此从非开头位置进入的目标片段改用 `audio.Player` 播放：所有 stem 定位到同一位置，并在最近的引擎帧上一起起播；恰好落在循环点上的仍按精确采样调度。

`Stinger(clip, at)` 在当前音乐之上，于下一拍或下一小节（或立即）播放一次不循环的片段；`audio.CanSchedule` 为真时精确调度到该拍。音乐保持原有音量继续播放，`Beat`、`OnBeat`、`OnBar` 与排队中的切换都不受影响。`at` 为空时取该片段在 `stingers` 中的设置，否则为下一拍。叠加片段在节拍时钟暂停时一同等待，`Stop`、`Play` 与 `PlayPlaylist` 会停止它。

暂停（`SetPaused`、切到后台、`Suspend` 或分组音量为 0）在两条播放路径上表现不同。通过 `audio.Player` 播放的片段会停在当前位置，其节拍时钟、排队中的切换、`next` 衔接与播放列表推进一同冻结，恢复后从停下处继续。经调度播放的片段无法暂停（`audio.Playback` 不支持暂停或定位），因此会像音效一样静音继续播放：节拍时钟、排队中的切换、过门衔接与播放列表推进都与静音中的音频保持同步，恢复后从音频实际播放到的位置继续发声，而不是从暂停处继续。分组静音期间不会触发 `OnBeat` 和 `OnBar` 回调；静音期间经过的节拍会被跳过，恢复后不会补发。

### 混合容器

混合容器按游戏参数对一组循环层做交叉淡化与变调，即 FMOD 与 Wwise 所说的参数表（parameter sheet）或混合容器（blend container）：按转速分档录制的引擎循环、随速度变化的风声、随强度变化的雨声、随情绪变化的人群声。`Mixer.Blend` 可播放 `sound.Blend`、来自 [`soundBlend` 资源](resources.md#soundblend) 的 `*resource.SoundBlend`，或用 `resource.ParseKilnEngine` 读入的 Kiln 引擎循环组。配置了 `transmission` 的 [`vehicle3d`](vehicle3d.md) 车辆可按引擎转速与油门驱动它：

```go
func startEngineSound(mixer *sound.Mixer, lib *resource.Library, world *physics3d.World, car *vehicle3d.Vehicle) (*gameloop.Loop, error) {
	blend, err := lib.SoundBlend("sounds/engine/v8.soundblend.yaml")
	if err != nil {
		return nil, err
	}
	engine, err := mixer.Blend("engine", blend, sound.BlendOptions{})
	if err != nil {
		return nil, err
	}
	engine.Play(300 * time.Millisecond)
	var load float32 // the throttle eased so a full swing takes 0.1 seconds
	return &gameloop.Loop{Update: func(dt time.Duration) {
		car.Step(world, dt)
		world.Step(dt)
		throttle := car.Input().Throttle
		if throttle < 0 {
			throttle = -throttle
		}
		step := float32(10 * dt.Seconds())
		load += min(max(throttle-load, -step), step)
		engine.SetParameter(car.EngineRPM())
		engine.SetCrossfade(load)
	}}, nil
}
```

所有层在同一批命令中开始循环，`audio.CanSchedule` 为真时落在同一个 `audio.Now` 时刻，并在混合播放期间一直播放，因此参数变化从不启动或停止声音：它只沿交叉淡化曲线（默认 `equalPower`，或 `linear`）设置每层的音量，开启 `pitch` 时还把播放速率设为 `参数 / value`。速率限制在 `[BlendMinRate, BlendMaxRate]`（`0.5` 到 `2`）之间，因此循环组需足够密，使每个循环的范围不超出它。`SetCrossfade` 按第二个轴淡入第二组，例如按油门淡入带负载的循环。两者都应传入逐帧平滑变化的值，`Vehicle.EngineRPM` 正是如此；油门输入可能在一帧内从 0 跳到 1，需先缓动，如上例所示。

`Play(fade)` 与 `Stop(fade)` 让整个混合淡入淡出。分组音量、闪避、声音区域与总线效果和该分组的其他声音一样生效；分组静音（暂停、切到后台、`Suspend`、音量为 0）时所有层在同一批命令中暂停和恢复，保持同步。每层都需在 `audio.SoundLimits` 之内（默认解码后 5 秒）；无法加载的层会以 `*sound.BlendError` 交给 `OnError`，其余层照常播放。

### 动态效果

`sound.Compressor(thresholdDB, ratio, attackMs, releaseMs)` 是前馈峰值压缩器：超过阈值后，输入每升高 1 dB，各声道电平只升高 1/`ratio` dB；电平跟随峰值的时间为 `attackMs`，回落时间为 `releaseMs`。`sound.SidechainCompressor(thresholdDB, ratio, attackMs, releaseMs, sidechain)` 在 `SoftwareMixer` 中以另一条总线作为键控信号，用于对话压低音乐等侧链闪避。`sound.Limiter(ceilingDB)` 把每个采样削到上限以内，`sound.LookaheadLimiter(ceilingDB, releaseMs)` 提供 5ms 前瞻、真峰值安全、按 `releaseMs` 平滑释放的限制器。`busLayout` 资源文件与 `game.yaml` 的 `audio.buses` 均支持 `compressor.sidechain` 与 `limiter.releaseMs`，并在加载时拒绝不存在的侧链总线及侧链环路。

### 可选软件混音器

`NewSoftwareMixer` 为实现 `StatefulBusEffect` 的有状态效果提供确定性的交错浮点混音，涵盖所有内置总线效果且每个音频块零堆分配。每条总线拥有独立效果实例，使滤波器、延迟、包络、前瞻限制器和调制 LFO 在数据块之间保留状态。`MixBuses(dst, inputs)` 按确定性的侧链拓扑顺序（键控总线优先于被键控总线）处理各总线，并清空静默总线的侧链抽头以让压缩器平滑释放；手动调用 `Mix` 时可用 `ResetSidechain()` 清空抽头。现有原生混音器仍是默认路径。

### 自定义插件总线效果

插件可通过 `sound.RegisterEffect`（或在 `gameplugin.Plugin.BusEffects` 中声明并由 `gameplugin.Install` 注册）在 `<插件>.<名称>` 命名空间下注册自定义 `sound.BusEffect` 工厂：

```go
func registerCustomEffects() error {
	return sound.RegisterEffect("dynakit.compressor", func(params map[string]any) (sound.BusEffect, error) {
		threshold, _ := params["thresholdDb"].(float64)
		ratio, _ := params["ratio"].(float64)
		return sound.Compressor(threshold, ratio, 5, 100), nil
	})
}
```

已注册的效果可通过 `custom` 分支配置在 `busLayout` 资源文件与 `game.yaml` 的 `audio.buses` 中：

```yaml
effects:
  - lowPass: {cutoffHz: 800}
  - custom:
      type: dynakit.compressor
      params: {thresholdDb: -18, ratio: 4}
```

`resource.Parse` 与 `project.Parse` 都会在校验阶段调用 `sound.BuildEffect`（执行已注册的 `EffectFactory`），因此缺少插件时会指出插件前缀，参数不合法时会在加载阶段带字段路径报错；编码阶段会按字节序排序写出 `params` 键以保证确定性往返。

### 实时频谱、波形、响度与口型分析

`sound.NewAnalyser(opts)`（配合 `DefaultAnalyserOptions()`）提供类似 Web Audio `AnalyserNode` 的轻量纯 Go 基 2 FFT 分析抽头（`FFTSize` 支持 32–16384，默认 2048；可选 `WindowHann`、`WindowBlackman` 或 `WindowRect`；`Smoothing` 范围 `[0, 1)`，每 `HopSize` 帧（默认 `FFTSize/4`）平滑一次，时间常数与块大小无关；可配置 `MinDB`/`MaxDB` 范围）。它同时实现 `BusEffect`、`StatefulBusEffect` 与 `EffectInstance`，可作为逐位无损透传抽头挂载到任意 `SoftwareMixer` 总线或 `SoftwareVoice`（`SoftwareVoice.SetAnalyser`），也支持每块零堆分配的直接 `Push` / `PushMono` 写入。引擎或 UI 协程可通过 `FrequencyData(dst)`（归一化 `[0, 1]`）、`FrequencyDataDB(dst)`（以 `MinDB` 为有限下限的 dBFS）、`TimeDomainData(dst)`（按时间顺序排列的单声道波形）、`AverageFrequency()`、`BandEnergy(minHz, maxHz)`、`RMS()` 与 `Peak()` 无竞态、零分配地读取快照。

若需集成广播响度、起音检测与口型同步，`sound.NewAnalyzer(opts)` 创建一个零堆分配、无损透传的音频分析抽头，同时实现 `BusEffect`、`StatefulBusEffect` 与 `EffectInstance`（也可通过 `SoftwareVoice.SetAnalyzer` 挂载到单个声部）。音频采样原样透传，分析结果无等待写入预分配三缓冲，供引擎协程通过 `Analyzer.Snapshot` 或零分配的 `Analyzer.SnapshotInto` 无竞态读取：

- **频谱与起音检测**：加 Hann 窗的纯 Go 基 2 FFT（`FFTSize` 256–4096）、Parseval 归一化的对数频段能量（`Bands`、`BandEdgesHz`），以及自适应半波整流谱通量起音检测（`Onset`、`OnsetFlux`、`OnsetCount`）。
- **响度与真峰值计量**：每声道滑动窗口 RMS（`ChannelRMSDB`、`RMSDB`）、4 倍过采样 Lanczos-4 真峰值（`ChannelPeakDB`、`TruePeakDB`），以及适配任意采样率的 ITU-R BS.1770 K 加权瞬时（400 ms）与短期（3 s）LUFS（`MomentaryLUFS`、`ShortTermLUFS`）。
- **口型估计与离线预计算**：`AnalyzerSnapshot.Visemes` 提供 15 种标准口型（`sil`、`PP`、`FF`、`TH`、`DD`、`kk`、`CH`、`SS`、`nn`、`RR`、`aa`、`E`、`ih`、`oh`、`ou`）的平滑权重、连续 `JawOpen`、语音包络 `Envelope` 及主导口型 `Dominant`。`sound.AnalyzeVisemes(pcm, sampleRate, channels, fps)`（及 `AnalyzePCMVisemes`、`AnalyzeWAVVisemes`）可确定性预计算支持随机时间采样的 `VisemeTrack`，通过 `Sample(at)` 驱动过场定位与视觉小说立绘口型。
