---
title: animclip
description: 为场景对象的任意属性设置关键帧，并用状态机切换片段。
group: 2D 游戏
order: 39
---

`game/animclip` 在场景对象上播放动画片段，即类型为 `animation` 的[资源文件](resources.md#animation)：在时间轴上为任何已注册属性打关键帧。[编辑器](editor.md#动画编辑器)用同一个包为片段打关键帧，因此片段在游戏中的播放效果与编辑器预览一致。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/animclip"
```

## 属性

轨道的 `property` 按场景文件中的写法书写：

- 对象字段：`x`、`y`、`rotation`、`scaleX`、`scaleY`、`alpha`（0 到 1）、`visible`（`PropertyVisible`，布尔值）、`tint`（`PropertyTint`，精灵 RGBA 着色颜色）、`originX`、`originY`、`flipX`、`flipY`、`sprite.frame`（`PropertySpriteFrame`，按图集帧名离散步进且不做插值）、`posZ`、`rotX`、`rotY`、`rotZ`、`scaleZ`，3D 材质表面与 UV 属性 `material.baseColor`（`PropertyMaterialBaseColor`，`KindColor`，sRGB CSS 颜色，其透明通道乘到基础透明度上）、`material.opacity`（`PropertyMaterialOpacity`，0 到 1）、`material.metallic`（`PropertyMaterialMetallic`，0 到 1）、`material.roughness`（`PropertyMaterialRoughness`，0 到 1）、`material.emissive`（`PropertyMaterialEmissive`，`KindColor`，sRGB CSS 颜色）、`material.emissiveStrength`（`PropertyMaterialEmissiveStrength`，大于等于 0）、`material.uvOffsetX`、`material.uvOffsetY`、`material.uvScaleX`、`material.uvScaleY` 与 `material.uvRotation`（弧度），3D 光源属性 `light.color`（`KindColor`）、`light.intensity`（`>= 0`）、`light.range`（`>= 0`）、`light.innerCone`（度）与 `light.outerCone`（度），以及 3D 相机属性 `camera.fov`（度）、`camera.orthoHeight`、`camera.near` 与 `camera.far`（`ObjectProperties` 连同说明列出它们）；
- 已注册的组件字段，写作 `component.field`，在第一个点处拆分，例如 `body.speed` 或 `aura.glow`。内置的带点属性（`sprite.frame`、`material.*`、`light.*`、`camera.*` 以及动态的 `morph.<target>`）会在已注册组件之前无需注册表直接解析，但已注册的 `light` 或 `camera` 组件若有同名字段，内置的 `light.*` 或 `camera.*` 名称仍解析为该组件字段。该字段必须在 `sceneformat.ComponentRegistry` 中注册（见[组件类型](editor.md#组件类型)），种类为 `FieldFloat`、`FieldInt`、`FieldBool` 或 `FieldColor`；普通字符串组件字段没有可打关键帧的数值或颜色。

`Properties(reg)` 返回所有可打关键帧的属性，对象字段在前；`Lookup(reg, name)` 解析其中一个。属性的 `Kind` 决定关键帧如何写入：浮点数原样写入，整数四舍五入到最近的整数，布尔值在 0.5 及以上为 true，`KindFrame`（`sprite.frame`）写入离散的图集帧名（`Property.GetFrame`、`Property.SetFrame`、`Property.CheckFrame`），`KindColor`（`tint`、`material.baseColor`、`material.emissive`、`light.color` 或 `FieldColor`）写入插值后的 RGBA 颜色（`Property.Color`、`Property.GetColor`、`Property.SetColor`、`Property.CheckColor`）。`Property.IsMaterial()`、`Property.IsLight()`、`Property.IsCamera()` 与 `Property.IsMorph()` 用于识别内置 3D 属性。数值都会被钳制到字段的范围内。

`Check(clip, reg)` 检查整个片段：每个属性都必须能解析，`sprite.frame` 轨道必须使用非空的 `frames` 关键帧，`KindColor` 轨道必须使用有效的 CSS `colors` 关键帧，数值轨道必须使用 `keys` 且每个关键帧的值都是该属性能接受的值（布尔为 0 或 1，整数为整数值，并且在字段范围内）。`CheckClips(clip, clipPath, reg, clips)`（及 `CheckClipsProps`）还会通过 `ClipResolver` 递归校验 `clip.Clips` 中的嵌套片段，拒绝缺失片段、循环引用（例如 `A -> A` 或 `A -> B -> A`）以及超过 `MaxNestedClipDepth` 的嵌套深度。轨道的 `target` 是场景中另一个对象的 ID，为空时即播放该片段的对象。

## 逐帧动画片段

有三个辅助函数可以直接从精灵图集构造 `sprite.frame` 片段：

- `FromAsepriteTag(atlas, tag)` 将 `atlas.Animations` 中的 Aseprite 帧标签转换为动画片段，保留标签的帧顺序（含方向与重复次数）、精确毫秒时长和循环标记。
- `FromSpriteAnimation(name, anim)` 对任意 `sprite.Animation` 执行相同转换，并将帧上的 `Event` 转为对应帧起始时间的片段事件。
- `FromFrames(name, frames, fps, loop)` 按固定帧率 `fps` 从有序图集帧名列表生成逐帧片段。

## 播放片段

```go
lib := resource.NewLibrary(os.DirFS("."))
clip, err := resource.LoadAs[*resource.Animation](lib, "anims/hop.animation.yaml")
if err != nil {
	return err
}
player, err := animclip.NewPlayer(clip, components, animclip.BindScene(built, "hero"))
if err != nil {
	return err // 未知属性、错误的关键帧，或场景中没有的目标
}
player.OnEvent = func(name string) {
	if name == "land" {
		mixer.Play(landSound)
	}
}
player.Play()

// 在 gameloop.Loop.Update 中：
player.Update(dt)
```

`NewPlayer` 把片段转换为一个 `tween.Timeline`：每对相邻关键帧对应一个补间，按前一个关键帧的 `interp`（`linear`、`smooth`、`step`、带单帧 `in`/`out` 控制点手柄的 `bezier`，或 `resource.Interp` 上的任意具名缓动曲线，如 `back_out`、`expo_out`、`bounce_out`、`elastic_out`）缓动，因此播放与其他[时间轴](tween.md)运行在同一个确定性时钟上。`NewPlayerProps(clip, props, bind)` 与 `CheckProps(clip, props)` 可针对显式属性列表（如 `ScreenProperties()`）而不是场景组件注册表来校验并播放片段。轨道默认在第一个关键帧之前保持第一个值，在最后一个关键帧之后保持最后的值。数值轨道可将 `extrapolate` 设为 `linear`、`cycle`、`cycleOffset` 或 `pingPong`，也可用 `extrapolateBefore`、`extrapolateAfter`、`cyclesBefore` 与 `cyclesAfter` 分别设置两侧，与 `Animation.Sample` 保持一致。带 [`noise`](resources.md#animation) 块的数值轨道会变成覆盖整个片段的一个补间，在每个片段时间叠加带种子的噪声，因此它在第一个关键帧之前和最后一个关键帧之后也会变化，结果与 `Animation.Sample` 和 `Track.Eval` 一致。在第一次 `Seek` 或 `Update` 之前，播放器不会写入任何值。

- `Play`、`Pause` 和 `Restart` 开始、暂停和重新播放；`Done` 表示不循环的片段已播放到结尾、队列中没有等待播放的后续片段，且它启动的不循环嵌套片段也都已播完。
- `Seek(at)` 写入每条轨道在 `at` 处的值，不触发事件、音效或嵌套片段。循环片段把早于 `0` 或晚于 `Length` 的时间折回 `[0, Length)`，恰好为 `Length` 时显示片段末尾，因此拖到末尾的播放头显示最后的关键帧；不循环的片段则将 `at` 钳制。
- 播放越过片段事件时，按播放方向顺序以事件名调用 `OnEvent`；`OnEventArgs`（`SetOnEventArgs`）还会额外收到该事件标量参数映射的浅拷贝（无参数时为 `nil`）。
- `WithMixer(mixer)`（配合 `WithSoundFS`、`WithSoundResolver` 或 `WithAudioSource` 以及可选的 `OnSound`）会在 `Update` 期间通过 `sound.Mixer` 播放定时的 `sounds` 关键帧，而在 `Seek` 时绝不播放。每个变体只加载一次并重复使用；关键帧可选的 `volume`（`>= 0`，`0` 为静音）与 `pitch`（`> 0`）会乘到声音资源选出的音量与播放速率上（受限于 `audio.Voice` 接受的 `0.5` 到 `2` 速率范围），可选的 `offset`（`>= 0` 秒）会跳过内存 16 位 PCM WAV 音频的前导部分并按 `(变体, 偏移)` 缓存裁剪后的音效（非 WAV 或仅 URI 来源回退到偏移 `0`）。`Close` 释放已加载的声音（包括按偏移裁剪的音效）；不再使用播放器时（例如替换为新播放器之前）调用它。
- `WithRootMotion(target)` 在 `target` 的 `x`、`y` 与 `rotation` 轨道上启用 2D 根运动增量提取：启用后 `Update`、`Seek`、`Restart` 与 `RestoreBaseline` 不再直接覆写这三个属性（`target` 上的 `scaleX`、`alpha`、`tint`、`sprite.frame` 等其他轨道照常写入），`Update` 会在正放、倒放、循环、嵌套片段与队列切换期间累积与步长无关的 `(dx, dy, dRot)` 增量且不产生回绕或跳转尖峰。通过 `ConsumeRootMotion()`（或 `PeekRootMotion()`）读取增量，`RootMotionTarget()` 查询配置，`ClearRootMotion()` 关闭。空 `target` 匹配空目标轨道；使用 `BindScene` 或 `BindDoc` 绑定时，传入绑定的 `self` ID 同样匹配空目标轨道。
- `resource.Track.Capture`（数值或颜色轨道上的 `capture: true`）在首次启动时（`Play`、首次 `Seek`、`Restart`、嵌套片段触发或队列切换）读取目标的当前运行时属性值，并在时间 `0` 到 `key[0].Time` 之间按首帧 `interp` 平滑插值到第 0 个关键帧（当 `key[0].Time == 0` 时首帧立即生效）。内置绑定器（`BindScene`、`BindDoc`、`BindScreen`）会自动提供运行时读取能力；自定义绑定器可通过 `WithGetter(Getter)` 提供读取器（未提供时回退到第 0 个关键帧的值）。`CaptureBaseline()` 快照当前活动片段全部动画轨道的运行时值，`RestoreBaseline()` 将其恢复（`HasBaseline` 查询是否持有快照），并在 `WithRootMotion` 启用期间跳过根运动目标的 `x`、`y` 与 `rotation`。
- `WithClips(resolver)`（及可选的 `WithClipPath(path)`）会在每个嵌套 `clips` 关键帧指定的 `target` 上启动子播放器，保持与步长无关的精确时序并提供运行时循环与深度防护。父片段结束后，嵌套片段会继续播放。每个关键帧最多保留一个子播放器：同一关键帧再次触发时（例如循环父片段的每一轮），会替换它之前启动的子播放器。循环的嵌套片段会一直播放到那时，或直到父片段 seek、重新开始或切换到队列中的下一个片段，且不会阻止 `Done`。
- `SetSpeed(speed)` 缩放播放倍速：负值会倒放并按逆序触发越过的事件，`0` 会冻结推进但不暂停，`NaN` 或无穷大值会被忽略。
- `Queue(clip)` 会立即校验并绑定片段，将其追加到 FIFO 播放队列（`QueueLen`、`ClearQueue`），使当前非循环片段播完后自动衔接播放下一个片段。
- `SetLoop` 为单个播放器覆盖片段的 `loop`。
- 关键帧的时间和值从文件中的 float32 按最短十进制形式扩展（`KeyValue`、`Seconds`），因此写作 `0.1` 的关键帧恰好位于 100ms，播放的值也是 0.1。

播放器只读取片段一次；要播放经过编辑或经 `Library.Reload` 重载的片段，请创建新的播放器。

## 绑定

`Binder` 把每条轨道连接到它驱动的对象。它接收轨道的目标和解析后的 `Property`，返回写入值的函数，传入的值已按属性四舍五入并钳制；返回错误会让 `NewPlayer` 失败，因此引用了不存在对象的片段在播放前就会被拒绝。

- `BindDoc(doc, self)` 写入 `sceneformat.SceneDoc` 中的对象，对没有精灵的对象拒绝 `sprite.frame` 轨道，对照对象的光源或相机定义校验 `light.*` / `camera.*` 兼容性，并拒绝 3D `material.*` 属性（在报错中指明属性名），因为场景文档没有可写入的已构建 3D 部件。
- `BindScene(built, self)` 写入 `sceneformat.BuiltScene` 中的对象，并同步每个被写入的对象（`BuiltObject.Sync`），因此下一次 `Draw` 会按新的世界变换、精灵帧和透明度显示该对象及其子对象，透明度与 `Build` 一样乘以材质的不透明度。对于 `sprite.frame` 轨道，绑定阶段会预先检查目标对象是否有精灵，以及其图集中是否包含每个关键帧指定的帧名。绑定阶段会拒绝 3D `material.*`、`light.*` 和 `camera.*` 属性（在报错中指明属性名）而不是静默跳过；独立在 `*scenemodel.Built` 上播放 3D 片段请使用 `scenemodel.BindAnimClip(built3D, self)`，或使用带 `TimelineTarget.Scene3D` 的 `cutscene.TimelinePlayer` 或自定义 `Binder`。轨道的目标可以是嵌套子对象的 ID。
- `ScreenProperties()` 与 `BindScreen(screen)` 配合 `NewPlayerProps`，按节点 ID 驱动 `gameui.BuiltScreen` 节点的 `x`、`y`、`scaleX`、`scaleY`、`rotation`、`alpha` 和 `visible`。将 `ScreenAnimations(clips)` 传给 `gameui.ScreenBuildOptions.Animations`（或调用 `BindScreenAnimations(screen, clips)`）即可加载 `*.screen.yaml` 中 `animations` 映射声明的全部片段，使 `screen.Play(name)` 播放它们并将片段事件转发到 `screen.OnEvent`。

组件字段以 `float64`、`int` 或 `bool` 写入对象的 `components` 映射，对象没有该组件的映射时会创建，因此用 `ComponentRegistry.Resolve` 读取它们的代码能看到动画后的值。自定义 `Binder` 在绑定 `KindFrame` 轨道时会收到 `Property.Frames`，可用 `p.Frame(v)` 将索引还原为帧名：

```go
bind := func(target string, p animclip.Property) (func(float64), error) {
	e := world.Find(target)
	if e == nil {
		return nil, fmt.Errorf("no entity %q", target)
	}
	switch p.Name {
	case "x":
		return func(v float64) { e.Pos.X = float32(v) }, nil
	case animclip.PropertySpriteFrame:
		return func(v float64) { e.Frame = p.Frame(v) }, nil
	case "body.speed":
		return func(v float64) { e.Speed = v }, nil
	}
	return nil, fmt.Errorf("entity cannot play %s", p.Name)
}
```

## 精灵状态机

精灵状态机保存在 `*.states.yaml` 文件中（版本 1，Schema 为 [`states.v1.json`](schemas.md#已发布的-schema)）：包含指向 `*.animation.yaml` 片段的具名 `states`、带类型的参数 `parameters`（`float`、`bool`、`trigger`）、入口状态 `entry`，以及按顺序求值、由 `when` 条件表达式和/或 `onEnd: true` 保护的 `transitions`。通配符 `from: '*'` 过渡（例如受击中断 `hurt`）会从目标状态以外的任意状态进行检查。

在场景文件中为对象挂载内置的 `animator` 组件（`sceneformat.AnimatorComponentName`）：

```yaml
components:
  animator:
    states: anim/knight.states.yaml
    startClip: idle
```

使用 `animclip.NewAnimator`（或配合自定义 `Binder` 的 `animclip.NewStateMachine`）在 `gameloop.Loop` 的固定步长中播放：

```go
lib := resource.NewLibrary(os.DirFS("."))
sm, err := animclip.NewAnimator(built, "knight", animclip.FSStates{FS: os.DirFS(".")}, lib, components)
if err != nil {
	return err
}
sm.OnTransition = func(from, to string) { /* ... */ }
sm.OnEvent = func(state, event string) { /* ... */ }

// 在 gameloop.Loop.Update(dt) 中：
sm.SetFloat("move.x", vx)
sm.SetFloat("velocity.y", vy)
sm.SetBool("on_floor", onFloor)
if jumpPressed {
	sm.Trigger("jump")
}
sm.Update(dt)
```

- **条件表达式**：`when` 支持 `||`/`or`、`&&`/`and`、`!`/`not`、`|param|` / `abs(param)`、一元 `-` 以及比较运算（`==`、`!=`、`<`、`<=`、`>`、`>=`、`≤`、`≥`）。表达式在加载时即对照 `parameters` 解析并做类型检查（`ParseStateMachine`）。
- **触发器**：`Trigger(name)` 激活触发器参数；当引用它的过渡触发时自动消费，或在当前固定步长结束时清除（`Update`）。
- **脚本化输入与测试**：`InputDriver` 将项目的 `input.Actions`（如 `move_left`、`move_right`、`jump`、`attack`、`hurt`）映射为运动参数（`move.x`、`velocity.y`、`on_floor`、`jump`、`attack`、`hurt`），`SimulateStateMachine` 在固定步长下确定性地驱动状态机，报告访问过的状态、切换轨迹与卡死状态。
- **校验与引用**：`game check`（`tooling/assetcheck`）校验每个 `*.states.yaml` 文件与 `animator` 组件，拒绝指向缺失状态的过渡、不存在的片段文件以及没有任何过渡读取的参数，并给出精确的文件与行号。移动文件时，`tooling/refs` 会跟踪 `animator.states` 和 `states[].clip` 路径。

### 场景连接

内置的 `animator` 组件（`sceneformat.RegisterAnimatorComponent` / `sceneformat.AnimatorComponentRegistry`）声明了两个事件和两个处理器，并在运行时提供完整实现：

| 成员 | 种类 | 参数 / 载荷 | 说明 |
| --- | --- | --- | --- |
| `animator.stateChanged` | 事件 | `sceneformat.AnimatorStateChangedEvent{ObjectID, From, To}` | 每次状态机切换到不同状态（经由过渡或 `SetState`）时发出一次。 |
| `animator.clipEvent` | 事件 | `sceneformat.AnimatorClipEvent{ObjectID, State, Name}` | 每次活动状态的片段在 `Update` 期间越过具名提示事件时发出一次。 |
| `animator.setState` | 处理器 | `state`（`string`） | 通过 `SetState` 将目标对象的状态机直接切换到 `state`。 |
| `animator.trigger` | 处理器 | `name`（`string`） | 通过 `Trigger` 激活目标对象状态机上名为 `name` 的触发器参数。 |

使用 `animclip.Connect` 将状态机接入场景的 `sceneformat.Signals`：

```go
sig, err := sceneformat.Connect(built.Doc, components, built)
if err != nil {
	return err
}
if err := animclip.Connect(sm, sig, "knight"); err != nil {
	return err
}
```

`animclip.Connect` 会将 `sm` 绑定到 `sig`（`sig.BindAnimator`），使 `animator.setState` 和 `animator.trigger` 处理器能够驱动它，并在触发状态切换或片段事件时与 `OnTransition` / `OnEvent` 回调一起通过 `sig` 发出 `animator.stateChanged` 与 `animator.clipEvent`。`NewAnimator` 也会将 `sm` 注册到 `built`（`BuiltScene.SetAnimator`，实现了 `sceneformat.AnimatorProvider`），因此将 `built` 作为上下文传入 `sceneformat.Connect` 时，即使尚未调用 `animclip.Connect`，`animator.setState` 和 `animator.trigger` 处理器也能直接驱动该状态机。

状态机资源支持 `blend1d` 和 `blend2d` 混合空间（`discrete` 最近样本切换，带迟滞和相位同步；或 `blend` 线性/重心坐标数值与颜色混合）、`states` 嵌套子状态机（通过 `NewStateMachineWithOptions`、`NewAnimator` 或 `SimulateStateMachine` 传入 `StatesResolver` 解析，带循环检测与退出传播）、过渡的 `priority`（降序）、`switch`（`immediate`、`sync`、`atEnd`）与 `xfade` 交叉淡化时长（数值和颜色轨道线性混合，离散帧在中点切换）、并发 `layers` 图层（`replace` 或 `additive` 混合模式、静态或参数驱动权重以及可选属性/目标过滤），以及 2D 根运动提取（`WithRootMotion`、`ClearRootMotion`、`RootMotionTarget`、`ConsumeRootMotion`、`PeekRootMotion`，或通过 `StateMachineOptions.RootMotion` / `RootMotionTarget` 在构造时即抑制第 0 帧变换写入），可在交叉淡化、混合空间、嵌套子状态机和叠加图层之间平滑混合增量而不直接覆写 `x`、`y` 或 `rotation`。校验要求每个状态必须在 `clip`、`blend1d`、`blend2d` 或 `states` 中选择一个；混合空间轴与图层 `weightParam` 必须引用已声明的 `float` 参数，样本坐标和 clip 必须有效，`switch` 必须为 `immediate`、`sync` 或 `atEnd`，`xfade` 必须为有限的非负数。
