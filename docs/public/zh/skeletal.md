---
title: skeletal
description: 为 2D 骨骼设置姿势、换肤、播放动画并交叉淡入。
group: 2D 游戏
order: 40
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/skeletal"
```

2D 骨骼绑定、正向运动学、换肤、关键帧动画与交叉淡入混合，通过 `sprite.Batch` 绘制到 `core.Drawing` 中。

## 格式选型

`skeletal` 采用开放、带版本号的 YAML 格式（`.skel.yaml`，版本 `1`），由 `Load` 读取、`Encode` 写出，使用 `go.yaml.in/yaml/v3`：

- **无专有运行时许可限制**：格式规范是开放的，读取它的游戏不需要付费的运行时许可，保持 MIT 许可。
- **便于评审的文本**：与本仓库中游戏作者编辑的其他文件一样，骨骼文件是纯 YAML，每根骨骼、每个插槽、附件和关键帧各占一行，人和 AI 都能直接手改，diff 能准确显示改动了什么。
- **无额外依赖**：所用 YAML 库与 `sceneformat` 和数据表相同，不需要二进制解码器或代码生成。
- **原生屏幕坐标系**：与 `sprite` 和 `core.Drawing` 使用相同的坐标系（`+X` 向右、`+Y` 向下，旋转为屏幕顺时针弧度），无需坐标翻转或单位换算。
- **易于导出与手写**：扁平的结构（骨骼、插槽、皮肤、动画）便于从 DragonBones、Blender 或自定义脚本编写简短导出器，也可以直接手写和调试。
- **严格且带版本号**：每个文件均包含 `version: 1`；`Load` 会拒绝缺失或不支持的版本、未知字段、重复键、多余的 YAML 文档以及非有限数（`.nan`、`.inf`）。
- **JSON 仍可加载**：以前版本读取的 JSON 格式版本 1 骨骼文件，只要同时是合法的 YAML 即可加载：键名与结构定义的拼写完全一致（区分大小写），且不含 YAML 没有的 `\/` 转义。`Encode` 会将其写回为 YAML。

## 坐标与单位

- **位置（`x`、`y`、`originX`、`originY`）**：NSGo 2D 绘图空间中的点数（`+X` 向右，`+Y` 向下）。
- **旋转（`rotation`、`angle`）**：弧度，在屏幕上按顺时针方向为正。
- **缩放（`scaleX`、`scaleY`）**：围绕骨骼或附件原点的倍率，省略时默认为 `1`。
- **时间（`duration`、`time`）**：YAML 中以秒为单位的数值，范围为 `[0, MaxSeconds]`（一百万秒），加载时转换为最接近的纳秒级 `time.Duration`。

## YAML 结构（版本 1）

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `version` | `int`（必填） | 格式版本号，必须为 `1`。 |
| `name` | `string` | 可选的骨骼名称。 |
| `bones` | `[]Bone` | 绑定姿势下的骨骼层级。父子顺序任意；循环引用和不存在的父骨骼会被拒绝。 |
| `slots` | `[]Slot` | 按绘制顺序（从后到前）排列的插槽，每个插槽绑定到一个骨骼。 |
| `skins` | `map[string]map[string]Attachment` | 皮肤名（默认 `"default"`）到“插槽名 -> 附件”的映射。 |
| `animations` | `map[string]Animation` | 动画名到骨骼和插槽时间轴的映射。 |
| `constraints` | `[]Constraint` | 可选的动画后 IK、瞄准、变换、路径与弹簧约束列表，按声明顺序求值。 |

### Bone（骨骼）

| 字段 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `name` | `string`（必填） | — | 唯一的骨骼名称。 |
| `parent` | `string` | `""` | 父骨骼名称；为空表示根骨骼。 |
| `x`、`y` | `float32` | `0` | 在父骨骼局部空间中的绑定姿势偏移。 |
| `rotation` | `float32` | `0` | 绑定姿势下的局部旋转（顺时针弧度）。 |
| `scaleX`、`scaleY` | `float32` | `1` | 绑定姿势下的局部缩放。 |
| `length` | `float32` | `0` | 可选的骨骼长度，供编辑器或调试视图使用。 |

### Slot（插槽）

| 字段 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `name` | `string`（必填） | — | 唯一的插槽名称。 |
| `bone` | `string`（必填） | — | 该插槽跟随的骨骼名称。 |
| `attachment` | `string` | `""` | 当皮肤未指定时可选的默认图集帧名。 |
| `alpha` | `float32` | `1` | 绑定姿势下插槽的不透明度，范围 `[0, 1]`。 |
| `color` | `string` | `""`（白色） | 可选的绑定姿势插槽染色，格式为 `"#rrggbb"` 或 `"#rrggbbaa"`。 |
| `blend` | `string` | `"normal"` | 可选的插槽混合模式：`"normal"`、`"additive"`、`"multiply"` 或 `"screen"`。 |

### Attachment（附件，位于 `skins[skin][slot]`）

| 字段 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `frame` | `string` | `""` | `sprite.Atlas.Frames` 中的图集帧名；为空时隐藏该插槽。 |
| `x`、`y` | `float32` | `0` | 相对所属骨骼的局部偏移。 |
| `rotation` | `float32` | `0` | 局部旋转（顺时针弧度）。 |
| `scaleX`、`scaleY` | `float32` | `1` | 局部缩放。 |
| `originX`、`originY` | `float32` | `0` | 未裁剪图集帧中的枢轴点（与 `sprite.Sprite` 一致）。 |
| `mesh` | `Mesh` | — | 可选的加权三角形网格，通过 `DrawVertices` 绘制；其 `frame` 选择图集纹理。 |
| `clipping` | `Clipping` | — | 可选的刚性或骨骼加权多边形裁剪遮罩（`{endSlot, vertices, weights}`），与 `mesh` 互斥。 |

`mesh` 附件保存归一化 `uvs`、附件空间中的绑定姿势 `vertices`、以三元组排列的从 0 开始的 `triangles` 索引，以及每个顶点一到四个 `{bone, w}` `weights`（权重总和须在 `1 ± 0.001` 内）。`Skeleton.Draw` 在 CPU 上基于绑定姿势逆矩阵与当前激活的 `deform` 偏移执行线性混合蒙皮并复用顶点缓冲，再通过图集帧矩形将归一化 UV 重映射到图像点（自动处理裁剪帧的 `OffsetX`、`OffsetY`、`Width`、`Height` 并钳制在打包帧内），最后按插槽绘制顺序通过 `core.Drawing.DrawVertices` 提交三角形。

`clipping` 附件保存绑定姿势的 `vertices`（扁平 `x/y` 坐标对）、可选的逐顶点 `weights`（每个顶点一到四个权重总和为 `1` 的 `{bone, w}` 项，省略时为刚性多边形）以及可选的 `endSlot`。在 `Draw` 期间，至少包含三个顶点的有效裁剪多边形会推入一条 `core.Drawing` 裁剪路径，裁剪后续插槽直至 `endSlot`（省略 `endSlot` 时裁剪至绘制顺序末尾），并在下一个裁剪附件开始前干净弹出。裁剪附件本身不可命中，且同时裁剪其覆盖范围内插槽的 `HitTest`。

当前皮肤中未定义的插槽会自动回退到 `"default"` 皮肤。若要在皮肤中隐藏某个刚性插槽，显式设置 `frame: ""` 即可。

### Animation（动画）

| 字段 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `duration` | `float64` | 最后一个关键帧时间 | 动画时长（秒）；省略时自动取所有时间轴的最大关键帧时间。 |
| `loop` | `bool` | `false` | 文件记录的默认循环标志。 |
| `bones` | `map[string]BoneTimeline` | — | 每个骨骼的 `translate`、`rotate`、`scale` 轨道。 |
| `slots` | `map[string]SlotTimeline` | — | 每个插槽的 `attachment`、`alpha`、`color` 和 `deform` 轨道。 |
| `drawOrder` | `[]DrawOrderKeyframe` | — | 阶跃插值的 `{time, offsets: [{slot, offset}]}` 插槽绘制顺序重排关键帧。 |
| `events` | `[]Event` | — | `{time, name}` 事件标记，按时间递增排列，时间位于 `[0, duration]` 内，`name` 不能为空；可选携带 `int`（32 位整数）、`float`（有限数）和 `string` 数据。 |

骨骼轨道相对于绑定姿势生效：`translate`（`x`、`y`）和 `rotate`（`angle`）叠加到绑定姿势上，`scale`（`x`、`y`，省略时默认为 `1`）与绑定姿势相乘。旋转轨道始终沿跨越 `±π` 的最短角路径插值。

插槽 `attachment` 关键帧（`{time, frame}`）在到达 `time` 时立即切换帧（空字符串隐藏插槽）；`alpha` 关键帧（`{time, value}`）在 `[0, 1]` 内插值不透明度；`color` 关键帧（`{time, color, curve, bezier}`）在刚性精灵与加权网格上平滑插值 `"#rrggbb"` / `"#rrggbbaa"` 染色（与 `Skeleton.Tint`、`Skeleton.Alpha`、`SlotData.Alpha` 组合且不重复乘以透明度）；`deform` 关键帧（`{time, offsets, curve, bezier}`）在附件空间中插值网格顶点的 x/y 偏移，空的 `offsets: []` 表示零偏移，非空时必须与该插槽在所有皮肤中的每个网格的顶点数匹配（`2 * 顶点数`），因此网格顶点数在不同皮肤间不同的插槽不能带非空的 deform 关键帧。动画的 `drawOrder` 关键帧立即切换到重排后的插槽绘制顺序（空 `offsets: []` 恢复绑定顺序），同时作用于 `Draw` 与从前到后的 `HitTest`。

每个连续关键帧都可指定从该帧到下一帧的插值曲线 `curve`：

- `"linear"`（默认）：线性匀速插值。
- `"stepped"`：保持当前关键帧值，直到下一关键帧时间点跳变。
- `"bezier"`：三次贝塞尔曲线，配合 `bezier: [cx1, cy1, cx2, cy2]`，其中 `cx1`、`cx2` 必须在 `[0, 1]` 内（`cy1`、`cy2` 允许超调）。其他曲线上给出控制点会被拒绝。

### Constraints（可选 `constraints` 约束列表）

动画后约束在动画采样之后、蒙皮矩阵计算之前按声明顺序求值，因此加权网格会随约束后的姿态一起变形。每项包含唯一 `name`、`kind`、位于 `[0, 1]` 的可选 `mix`（默认 `1`）以及对应的配置块：

| `kind` | 配置块 | 主要字段 |
| --- | --- | --- |
| `"two_bone_ik"` | `twoBoneIK` | `root`、`mid`、可选 `tip`（或 `mid.length > 0`）、可选 `targetBone`、`bend`（`"clockwise"` / `"counterclockwise"`）、`stretch`、`maxStretch`、`softness`。 |
| `"chain_ik"` | `chainIK` | `root`、`tip`、可选 `targetBone`、`solver`（`"fabrik"` / `"ccd"`）、`iterations`（默认 `10`）、`tolerance`（默认 `0.0001`）、可选 `limits: [{bone, minAngle, maxAngle}]`。 |
| `"aim"` | `aim` | `bone`、可选 `targetBone`、局部 `axisX`/`axisY`（默认 `(1, 0)`）、相对绑定姿势的可选 `minAngle`/`maxAngle`。 |
| `"transform"` | `transform` | `bone`、可选 `targetBone`、`offsetX`/`offsetY`/`offsetRotation`/`offsetScaleX`/`offsetScaleY`、`translateMix`/`rotateMix`/`scaleMix`（默认 `1`）。 |
| `"path"` | `path` | `bones`、可选 `points`（扁平 x/y 坐标对）、`closed`、`smooth`（Catmull-Rom 样条或折线）、`worldSpace`、`position`、`spacing`、`offsetRotation`、`translateMix`/`rotateMix`（默认 `1`）。 |
| `"spring"` | `spring` | `bone`、`axisX`/`axisY`、`length`、`stiffness`（默认 `120`）、`damping`（默认 `10`）、`gravityX`/`gravityY`、`inertia`（默认 `1`）、可选 `minAngle`/`maxAngle`。 |

### 示例角色

包含 7 根骨骼、2 套皮肤（`"default"` 与 `"armored"`）及 3 段动画（`"walk"`、`"run"`、`"jump"`）的完整示例见 [runner.skel.yaml](../../../pkg/skeletal/testdata/runner.skel.yaml)。精简片段如下：

```yaml
version: 1
name: runner
bones:
  - {name: root}
  - {name: torso, parent: root, y: -18, length: 16}
  - {name: head, parent: torso, y: -16, length: 12}
slots:
  - {name: torso, bone: torso}
  - {name: head, bone: head}
skins:
  armored:
    head: {frame: helmet, originX: 6, originY: 12}
    torso: {frame: torso_armor, originX: 6, originY: 16}
  default:
    head: {frame: head, originX: 6, originY: 12}
    torso: {frame: torso, originX: 6, originY: 16}
animations:
  walk:
    duration: 0.8
    loop: true
    bones:
      torso:
        translate:
          - {time: 0, x: 0, y: 0, curve: bezier, bezier: [0.25, 0.1, 0.25, 1]}
          - {time: 0.2, x: 0, y: -2}
          - {time: 0.4, x: 0, y: 0}
```

### 规范形式

`Encode` 只写出一种规范形式，因此保存骨骼文件本身不会产生 diff：

- 键按上文的结构顺序排列；皮肤、附件、动画和时间轴按名称以普通字节序排序，与 `sort.Strings` 一致（`B` 在 `a` 之前，`a10` 在 `a2` 之前）；骨骼和插槽保持原有顺序。
- 每根骨骼、每个插槽、附件和关键帧都是独占一行的流式映射。
- 等于默认值的字段会被省略，但关键帧总是写出 `time` 和取值，动画总是写出 `duration`。
- 数值使用能读回同一值的最短数字，以不带指数的普通十进制写出（`1000000`、`0.0000001`），因此 PyYAML 等 YAML 1.1 解析器也会将其读为数值；时间能读回到同一纳秒。
- 注释、锚点等格式信息不会保留。

加载已是该形式的文件再编码，得到完全相同的字节；加载 `Encode` 写出的内容，得到相同的骨骼数据。凡是 `Load` 会拒绝的骨骼数据，`Encode` 也会以相同的错误拒绝。

## 运行时 API

### 加载与创建

- `Load(data []byte) (*SkeletonData, error)` 解析并校验骨骼文件，拒绝骨骼环、缺失父骨骼、重名骨骼/插槽、无效引用与非法曲线。同一份 `*SkeletonData` 可被任意多个 `Skeleton` 实例共享。
- `Encode(sd *SkeletonData) ([]byte, error)` 将骨骼数据写成规范形式的 `.skel.yaml` 文档，供保存骨骼文件的编辑器和导出器使用。
- `NewSkeleton(data *SkeletonData, atlas *sprite.Atlas) *Skeleton` 创建一个原始缩放、完全不透明、处于绑定姿势的骨骼实例；若数据定义了 `"default"` 皮肤，会自动激活它。

### 根变换、皮肤与附件

- 根字段 `X`、`Y`、`Rotation`、`ScaleX`、`ScaleY`、`FlipX`、`FlipY`、`Alpha` 和 `Z` 用于控制整套骨骼的位置、旋转、缩放、镜像、透明度与层级。
- `SetSkin(name string) error` 切换当前皮肤（未覆盖的插槽回退到 `"default"`）。
- `SetAttachment(slot, frame string)` 覆盖指定插槽绘制的图集帧（空字符串隐藏该插槽）；`ClearAttachment(slot string)` 清除手动覆盖。
- `UpdateWorldTransforms()` 沿父子骨骼树执行正向运动学；`WorldBone(name string) (BoneTransform, bool)` 读取任意骨骼的世界位置、旋转和缩放，便于挂接武器、判定框或粒子。
- `Draw(d *core.Drawing)` 更新世界变换并按插槽顺序绘制所有可见附件：连续刚性插槽合批到 `sprite.Batch`，连续加权网格附件合批到 `core.Drawing.DrawVertices`。
- `Bounds() math2d.Rect` 返回覆盖全部可见插槽的轴对齐包围盒，网格附件使用变形后的世界坐标顶点，刚性附件使用变换后的帧矩形。
- `HitTest(x, y float32) (string, bool)` 按绘制顺序从前到后检测绘图点 `(x, y)` 是否命中可见插槽（网格附件检测变形后的三角形，刚性附件检测变换后的矩形），并返回命中的插槽名。
- `DeformedMesh(slot string, dst []float32) ([]float32, []uint16, bool)` 将指定插槽当前世界空间中的变形顶点写入 `dst`（复用底层数组），并返回顶点数组与三角形索引。

### 动画、多轨道分层混合与交叉淡入

- `Play(anim string, loop bool) error`、`Crossfade(anim string, duration time.Duration, loop bool) error` 与 `Stop()` 作用于 0 号轨道，保持单轨道调用完全兼容。
- `SetTrack(track int, anim string, cfg TrackConfig) error`、`CrossfadeTrack(track int, anim string, duration time.Duration, cfg TrackConfig) error` 与 `ClearTrack(track int)` 支持最多 `MaxTracks`（`32`）条独立动画轨道，在 `ModifierStack` 之前按轨道索引升序（`0, 1, 2, ...`）依次求值混合。
- `TrackConfig` 配置 `Loop`、位于 `[0, 1]` 的 `Weight`（`0` 默认为 `1`）、`BlendMode`（`BlendReplace` 从累积姿态向轨道姿态插值，或 `BlendAdditive` 叠加 `(trackPose - bindPose) * Weight`）、`TimeScale`（`0` 默认为 `1`，负值倒放）、`BoneMask` 与 `SlotMask`。被遮罩排除的骨骼和未打关键帧的通道会保留低轨道姿态；动画的 `DrawOrder` 时间轴作用于全部插槽，不受 `BoneMask` 或 `SlotMask` 限制。
- `SetTrackWeight(track int, weight float32) error`（允许设为 `0` 静音）与 `SetTrackTimeScale(track int, scale float32) error`（允许设为 `0` 暂停或负值倒放）可在运行时调整激活轨道。
- `Update(dt time.Duration)` 确定性地推进所有激活轨道与交叉淡入，按轨道升序触发 `OnEvent` 与 `OnEventData`，零堆分配完成多轨道混合，并刷新世界变换与约束。
- `Animation() string`、`Done() bool` 与 `Blending() bool` 查询 0 号轨道状态；`TrackAnimation(track)`、`TrackDone(track)`、`TrackBlending(track)` 与 `TrackWeight(track)` 查询任意编号轨道。

### 动画后 IK、约束与弹簧次级运动

- `Modifiers() *ModifierStack` 与 `SetModifiers(stack *ModifierStack)` 用于查看或替换动画后修改器栈（`NewSkeleton` 会自动根据 `SkeletonData.Constraints` 构建）。内置修改器包括 `*TwoBoneIK`、`*ChainIK`（`FABRIK` / `CCD`）、`*AimConstraint`、`*TransformConstraint`、`*PathConstraint`（支持任意 `tween.Curve` 或 YAML `points`）、`*SpringBone` 以及自定义 `ModifierFunc`。
- `SetConstraintTarget(name string, x, y float32) error`、`ClearConstraintTarget(name string)`、`SetConstraintMix(name string, weight float32) error` 与 `SetConstraintCurve(name string, curve tween.Curve) error` 在运行时驱动具名约束，并校验名称、有限值与范围（对 `PathConstraint`，`SetConstraintTarget` 以 `x` 覆盖起始弧长 `Position` 并忽略 `y`）。
- `LocalBone(name string) (BoneTransform, bool)` 与 `SetLocalBone(name string, tr BoneTransform) error` 读取或覆盖骨骼在约束前的局部变换。
- `SpringBone` 在 `Update(dt)` 中使用固定步长隐式欧拉子步确定性推进，重复调用 `UpdateWorldTransforms()` / `Draw()` 不会重复步进，并在 `ResetToBindPose()` 时完整复位。

```go
data, err := skeletal.Load(runnerYAML) // runner.skel.yaml 的字节
if err != nil {
	return err
}
hero := skeletal.NewSkeleton(data, atlas)
hero.X, hero.Y = 200, 300
_ = hero.Play("walk", true)

loop := &gameloop.Loop{
	Update: func(dt time.Duration) {
		if sprinting && hero.Animation() != "run" {
			_ = hero.Crossfade("run", 200*time.Millisecond, true)
		}
		hero.Update(dt)
		if hand, ok := hero.WorldBone("arm_r"); ok {
			emitSpark(hand.X, hand.Y)
		}
	},
}
// 在 core.Canvas 的 Draw 中：
hero.Draw(d)
```

## 在编辑器中编辑与放置到场景

`.skel.yaml` 骨骼文件可在 `game/editor` 中可视化编辑（骨骼手柄、插槽附件原点手柄、实时变形网格线框、换肤、时间轴关键帧以及运行时播放与交叉淡入预览），并通过内置的 `skeletal` 组件（`sceneformat.SkeletalComponent`，字段为 `version`、`rig`、`atlas`、`skin`、`animation`、`loop`）放置到 `.scene.yaml` 场景中。详见 [2D 骨骼绑定编辑器](editor.md#2d-骨骼绑定编辑器886)。

若需在 `Skeleton` 之外独立执行 CPU 蒙皮，`MeshAttachment`、`DeformMeshChecked`、`DeformMesh` 以及零分配的 `DeformMeshInto` 会校验网格数据、权重与变形偏移，并直接根据 `BoneTransform` 映射表计算变形后的顶点坐标。

使用 `gametest.RenderOps` 渲染的同一披风骨骼在启用加权网格附件和变形关键帧前后的对比图：[刚性披风改动前](../../screenshots/skeletal-mesh/cape-before.png)、[弯曲网格披风改动后](../../screenshots/skeletal-mesh/cape-after.png)。

动画的 `events` 加载为 `Animation.Events` 中的 `AnimationEvent`。`Update` 会按时间顺序为本步播放经过的每个事件调用 `Skeleton.OnEvent(animation, name)`：时间为 `0` 的事件在 `Play` 后的第一步触发，循环动画每一遍触发一次（一个很长的步跨越多遍时每遍都会触发），单次动画在结束的那一步触发位于末尾的事件。交叉淡入时只有新进入的动画触发事件。`Skeleton.OnEventData(animation, event)` 接收完整的 `AnimationEvent`，包括 `Int`、`Float` 和 `String` 数据，两者都设置时在 `OnEvent` 之后调用，因此脚步事件可以直接标明是哪只脚（`{time: 0.1, name: footstep, string: left}`），不必为每只脚各起一个事件名。这些数据的键名与 Spine 事件的键名一致。
