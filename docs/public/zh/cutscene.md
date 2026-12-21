---
title: cutscene
description: 播放视频，或在可定位的时间轴上编排相机、角色和声音。
group: 3D 与实时渲染
order: 107
---

`game/cutscene` 在游戏里播放预渲染的视频过场动画与引擎内时间轴过场动画，既可以放在场景之中，也可以放在两个场景之间。视频过场动画在 NSGo 自带的视频视图（`core.Video`）中覆盖播放，播放期间暂停 `Loop` 和 `Mixer`。时间轴过场动画在 `gameloop.Loop` 固定步长上针对 2D `sceneformat.BuiltScene` / `sceneformat.SceneDoc` 或 3D `scenemodel.Built` / `scene3d.Node` 场景（`TimelineTarget.Scene3D`）确定性地运行，驱动相机、角色、骨骼动画状态（`anim3d`）、本地化对白、音效、音乐、信号标记、激活开关、动画片段、控制轨道（嵌套过场动画与粒子）以及游戏注册的自定义轨道。两种过场动画均可跳过，并在结束时回调游戏。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/cutscene"
```

## 过场动画文件

一段过场动画是一个 `Cutscene`，以 YAML 文件编写，支持版本 1（仅视频，`cutscene.MinVersion`）和版本 2（视频或时间轴，`cutscene.CurrentVersion`）。已发布的 JSON Schema 位于 `https://nsgo.games/schemas/cutscene.v1.json` 和 `https://nsgo.games/schemas/cutscene.v2.json`。

### 视频过场动画（版本 1 与版本 2）

```yaml
version: 1
source: asset:cutscenes/intro.mp4
group: cutscenes
skippable: true
skipAfter: 1.5s
fit: cover
```

| 键 | 含义 |
| --- | --- |
| `version` | 文件格式版本，`1`（`cutscene.MinVersion`）或 `2`（`cutscene.CurrentVersion`）。 |
| `kind` | 版本 2 可选：`video`（设置 `source` 时的默认值）或 `timeline`。版本 1 禁止使用。 |
| `source` | 视频：应用资源里的 `asset:` 路径、项目相对路径或 URL，与 `core.Video` 接受的一致。视频过场动画必填。 |
| `group` | 视频音量所跟随的混音器分组，实际音量为该分组音量乘以主音量。省略时只用主音量。 |
| `skippable` | 玩家能否跳过。省略时为 `false`。 |
| `skipAfter` | 可跳过的过场动画要播放到多少才允许跳过，按 Go 的时长写法书写（`500ms`、`2s`），避免玩家在动画开始前一刻为游戏按下的操作把它直接跳过。省略时从一开始就能跳过。 |
| `fit` | 画面如何适配屏幕：`contain`（默认，留黑边）、`cover`（裁切）或 `stretch`（拉伸变形）。 |
| `transparent` | 画面背后的屏幕保持透明而不是黑色，让游戏在黑边处显示出来；在平台保留 Alpha 通道时，带 Alpha 的视频也能透出游戏。 |

### 时间轴过场动画（版本 2）

版本 2 时间轴过场动画（`*.cutscene.yaml`）设置 `kind: timeline`、总时长 `length` 和按顺序排列的轨道 `tracks`，每个片段包含 `start`、`duration` 和可选的缓动曲线 `easing`（可取的名称见示例之后）：

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 12s
skippable: true
skipAfter: 1s
tracks:
  - id: camera
    name: Camera
    kind: camera
    clips:
      - id: cam1
        start: 0s
        duration: 1.6s
        easing: hold
        action: hold
        target: door
      - id: cam2
        start: 1.6s
        duration: 2.4s
        easing: easeInOut
        action: pan
        target: knight
      - id: cam3
        start: 4s
        duration: 8s
        action: follow
        target: knight
  - id: knight
    name: Knight
    kind: actor
    target: knight
    clips:
      - id: kn1
        start: 1s
        duration: 2.4s
        easing: easeOut
        action: walk
        fromX: 60
        toX: 220
        state: run
      - id: kn2
        start: 3.4s
        duration: 4.6s
        action: state
        state: idle
  - id: slime
    name: slime_01
    kind: actor
    target: slime_01
    clips:
      - id: sl1
        start: 6s
        duration: 800ms
        easing: easeIn
        action: drop
        fromY: -40
        toY: 276
      - id: sl2
        start: 6.8s
        duration: 5.2s
        action: patrol
        fromX: 420
        toX: 520
        speed: 40
  - id: dialogue
    name: Dialogue
    kind: dialogue
    clips:
      - id: dl1
        start: 3.6s
        duration: 2.4s
        line: intro.knight.01
  - id: sfx
    name: Sound
    kind: sound
    group: sfx
    clips:
      - id: sx1
        start: 200ms
        duration: 600ms
        source: audio/door_slam.wav
  - id: music
    name: Music
    kind: music
    group: music
    clips:
      - id: mu1
        start: 2s
        duration: 10s
        source: audio/cellar_theme.ogg
        fadeIn: 2s
```

片段缓动 `easing` 可取 `linear`（默认）、`easeIn`、`easeOut`、`easeInOut` 或 `hold`，也可取 [curve](resources.md#curve) 中除 `bezier` 以外的任一具名关键帧插值（`bezier` 需要关键帧控制柄，而片段没有）：`smooth`、`step`（与 `hold` 相同），以及 `sine`、`quad`、`cubic`、`quart`、`quint`、`expo`、`circ`、`back`、`bounce`、`elastic` 与 `_in`、`_out`、`_in_out` 的组合，例如 `back_out` 或 `bounce_out`。`back_*` 与 `elastic_*` 会过冲：位置、旋转、偏航角、环绕角度以及 2D 相机的 `x`/`y` 在片段中途会越过终值（或退到起始值之前），并在片段结束时落到终值。过冲会产生无效值的地方会被限制：`dolly` 和带 `path` 的 `move3d` 保持在路径起点与终点之间，3D 相机 `move` 的视场角保持在 1 到 179 度之间（若编写的值超出此范围，则以编写的值为界），`move3d` 的缩放分量不会低于零（或低于为负的端点值），2D 相机的 `zoom` 保持在起止值之间，混合权重保持在 [0, 1] 内。

| 轨道类型 | 轨道字段 | 片段动作与字段 |
| --- | --- | --- |
| `camera`（2D） | `id`、`name`、`kind`、`clips` | `action: hold`（`target` 或 `toX`/`toY`，可选 `offsetX`/`offsetY`、`zoom`）、`action: pan`（`target` 或 `toX`/`toY`，可选 `fromX`/`fromY`、`offsetX`/`offsetY`、`zoom`、`easing`）、`action: follow`（`target`，可选 `offsetX`/`offsetY`、`zoom`）。 |
| `camera`（3D，场景 v4+） | `id`、`name`、`kind`、`clips` | `action: shot`（`pos` 加带可选 `offset` 的 `target`、`lookAt` 或 `euler` 角度，可选 `fov` 或 `focalLength`）、`action: move`（`fromPos`/`toPos`、`fromLookAt`/`toLookAt`、`fromEuler`/`toEuler` 或 `target`+`offset`，可选 `fromFov`/`fov` 或 `fromFocalLength`/`focalLength`、`easing`）、`action: orbit`（`target`+`offset` 或 `lookAt`、`radius`、`endAngle`，可选 `startAngle`、`height`、`fov` 或 `focalLength`、`easing`）、`action: dolly`（指向 `Path3D` 对象的 `path`，可选 `target`+`offset` 或 `lookAt`、跟随路径切线的 `orient: level|tangent`、`fov` 或 `focalLength`、`easing`）、`action: useCamera`（`target` 可指向 3D 相机对象，也可按 `scenemodel` 分配的 ID 指向 glTF 模型中的相机，即 `<模型对象>/<相机名>` 或 `<模型对象>/#<节点索引>`（见 [scenemodel](scenemodel.md)），可选 `fov` 或 `focalLength`）、`action: shake`（可选 `posAmplitude`、`rotAmplitude`、`frequency`、`decay`、`strength`、`seed`、`easing`；在其他相机片段给出的姿态上叠加带种子的偏移）。使用 `focalLength` 的片段还可设置可选的 `sensorWidth`（默认 36）、`sensorHeight`（默认 24）和 `sensorFit`（`auto`、`horizontal` 或 `vertical`，默认 `auto`）。顶层 `blendOut` 在 `[length - blendOut, length]` 区间内通过 `scene3d.Camera.Lerp` 平滑过渡回游戏相机。 |
| `actor`（2D 与 3D） | `id`、`name`、`kind`、`target`（场景对象 ID）、`clips` | 2D：`action: walk`（`toX`/`toY`，可选 `fromX`/`fromY`、`state`、`easing`）、`action: drop`（`toY`，可选 `fromY`/`fromX`/`toX`、`state`、`easing`）、`action: patrol`（`toX`/`toY`，可选 `fromX`/`fromY`、`speed`、`state`、`easing`）。3D（场景 v4+）：`action: move3d`（`toPos` 及可选 `fromPos`，或指向 `Path3D` 对象的 `path`；路径片段可用 `orient: yaw|level|tangent`，默认为 `yaw`；可选角度 `fromYaw`/`toYaw`，或 `toRot` 及可选 `fromRot`，即以度为单位的 `[x, y, z]`，按场景 `rotX`/`rotY`/`rotZ` 的方式应用并做球面插值；可选 `toScale` 及可选 `fromScale`，即 `[x, y, z]`；`state`、`crossfade`、`easing`；`toPos`、`path`、`toYaw`、`toRot`、`toScale` 至少设置一项）。2D 与 3D 通用：`action: state`（`state`，可选用于 `anim3d` 的 `crossfade` 过渡时长）。 |
| `dialogue` | `id`、`name`、`kind`、`clips` | `line`（必填的本地化键——文本只存放在 l10n 表中，不内联），可选 `speaker`。 |
| `sound` | `id`、`name`、`kind`，可选 `group`（默认 `sfx`）、`clips` | `source`（音频路径或 URI），可选 `group`、`volume`（`[0, 1]`）。 |
| `music` | `id`、`name`、`kind`，可选 `group`（默认 `music`）、`clips` | `source`，可选 `group`、`volume`（`[0, 1]`）、`fadeIn`、`fadeOut`、`loop`。 |
| `signal` | `id`、`name`、`kind`、`markers` | 信号标记包含 `at`、`name`、可选标量 `args`（确定性键序）与可选 `onSkip`（默认 `ignore`，或 `fire`）。 |
| `activation` | `id`、`name`、`kind`、`target`（场景对象 ID）、`clips` | 仅包含时间字段（`start`、`duration`）；目标对象仅在片段期间可见（3D 场景中即目标的 `scene3d.Node.Visible`）。 |
| `animation` | `id`、`name`、`kind`、`target`（场景对象 ID）、`clips` | `animation`（`resource.Animation` 文件路径），可选 `speed`、`clipOffset`、`loop`、`easeIn`、`easeOut`、`easing`、`blend`（默认为 `replace`，也可为 `add`）与 `hold`（为 `false` 时在片段结束后恢复原值）。`speed` 表示每秒时间轴时间推进的资源秒数，`clipOffset` 选择片段开始时的资源时间，`loop` 包装映射后的时间。`add` 片段把数值作为当前姿态的偏移（包括 `light.intensity`、`light.range`、`light.innerCone`、`light.outerCone` 与 `morph.<target>`），缩放以 `1` 作为不变值。帧、颜色（包括 `light.color`）、翻转和布尔轨道不能用于 additive 片段。3D 场景中，`x`、`y`、`posZ`、`rotX`、`rotY`、`rotZ`、`scaleX`、`scaleY` 与 `scaleZ` 同时驱动目标的 `scene3d.Node`，`light.intensity`、`light.range`、`light.innerCone`、`light.outerCone` 与 `light.color` 驱动其灯光，`morph.<targetName>`（或 `morph.<index>`）驱动其模型的变形目标权重；在 3D 相机对象上，`camera.fov`、`camera.orthoHeight`、`camera.near` 与 `camera.far` 驱动其镜头参数，相机轨道片段的 `fov` 会在该片段的姿态中覆盖它们。支持采样数值 `keys`、离散 `frames`（`sprite.frame`）以及 RGBA `colors`（`tint`、`FieldColor` 组件、`light.color`、`material.baseColor`、`material.emissive`）；在 3D 场景中，`alpha`、`material.baseColor`、`material.opacity`、`material.metallic`、`material.roughness`、`material.emissive`、`material.emissiveStrength`、`material.uvOffsetX`、`material.uvOffsetY`、`material.uvScaleX`、`material.uvScaleY` 与 `material.uvRotation` 驱动目标构建出的 `scenemodel.Part.Material`。 |
| `control` | `id`、`name`、`kind`，可选 `target`、`clips` | 在 `cutscene`（嵌套时间轴过场动画路径，防循环且上限为 `MaxNestingDepth`）、`particles`（2D 粒子定义路径，可选片段 `target`、`offsetX`、`offsetY`）与 `particles3d`（仅限 3D 时间轴：版本 1 的 3D 粒子发射器定义路径，可选片段 `target` 与局部空间 `offset: [x, y, z]`；拒绝 `offsetX`/`offsetY`）中三选一。 |
| `ik`（3D，场景 v4+） | `id`、`name`、`kind`、`upper`、`lower`、`end` 或 `chain`（场景对象 ID，每个都是前一个的子对象），可选 `limits`（仅限 `upper`、`lower`、`end` 形式）、`solver`、`iterations`、`tolerance`（仅限 `chain` 形式），`clips` | 在 `target`（场景对象 ID）与 `targetPos`（`[x, y, z]` 世界坐标点）中二选一，`pole`（`[x, y, z]` 世界坐标点）或 `poleTarget`（场景对象 ID），使用 `upper`、`lower`、`end` 时必须设置其一，使用 `chain` 时至多设置一个，可选 `easeIn`、`easeOut`、`easing`。`chain` 默认使用 FABRIK，也可用 `solver: ccd`，`iterations` 为 1..64，`tolerance` 为非负世界距离。见下文“两段骨骼 IK 轨道（3D）”与 IK 链。 |
| `stretch`（3D，场景 v4+） | `id`、`name`、`kind`、`object`（场景对象 ID）、可选 `axis`（`x`、默认 `y`、`z`、`-x`、`-y`、`-z`）、`volume`（默认 `xz`、`x`、`z`、`none`）、`restLength`、`clips` | 在 `target`（场景对象 ID）与 `targetPos`（`[x, y, z]` 世界坐标点）中二选一，可选 `bulge`（默认 `1`）、`easeIn`、`easeOut`、`easing`。见下文“拉伸轨道（3D）”。 |
| `driver` | `id`、`name`、`kind`、`target`（场景对象 ID）、`property`、`expr`，可选 `vars`、`clips` | 仅包含时间字段的片段，可选 `easeIn`、`easeOut`、`easing` 与 `hold`。每一帧由表达式设置目标通道，并按片段的缓入缓出权重与未驱动的值混合。 |
| `aim`（3D，场景 v4+） | `id`、`name`、`kind`、`target`（场景对象 ID）、`clips` | 在 `target` 与 `targetPos` 中二选一，可选 `offset`、`axis: full|yaw`、`easeIn`、`easeOut`、`easing`。使对象的 -Z 轴朝向目标。 |
| `splineik`（3D，场景 v4+） | `id`、`name`、`kind`、`chain`（两个或更多场景对象 ID，根关节在前，每个都是前一个的子对象）、`clips` | `path`（`Path3D` 场景对象 ID），可选 `distance`、`toDistance`（以场景单位计的弧长）、`easeIn`、`easeOut`、`easing`。见下文“3D 样条 IK 轨道”。 |
| `ragdoll`（3D，场景 v4+） | `id`、`name`、`kind`、`target`（布娃娃层级根部的场景对象 ID）、`clips` | 可选 `velocity`（`[x, y, z]` 初始线速度，单位 m/s）、`easeIn`、`easeOut`、`easing`、`hold`。目前只有文件格式，见下文。 |
| `copy`（3D，场景 v4+） | `id`、`name`、`kind`、`target`（受约束的场景对象 ID）、`clips` | `target`（源场景对象 ID），`location`、`rotation`、`scale` 至少设置一项（由 `xyz` 中不重复的小写字母组成），可选 `mix`（默认 `replace`，或 `add`）、`offset`（`[x, y, z]`，仅在与 `location` 同用时合法）、`influence`（`(0, 1]`）、`easeIn`、`easeOut`、`easing`。见下文“复制轨道（3D）”。 |
| `parent`（3D，场景 v4+） | `id`、`name`、`kind`、`target`（被携带子对象的场景对象 ID）、`clips` | `parent`（子对象跟随的场景对象 ID），可选 `keepWorld`（默认 `true`；设为 `false` 时可选 `pos` `[x, y, z]` 局部偏移与 `euler` `[pitch, yaw, roll]` 角度），可选 `hold`（片段结束后保留释放瞬间的世界姿态）。见下文“父级轨道（3D）”。 |
| `spring`（3D，场景 v4+） | `id`、`name`、`kind`、`root`、`tip`（场景对象 ID，`tip` 位于 `root` 下方）、`spring`、`clips` | `spring` 包含非负的 `stiffness` 与 `radius`、`[0, 1]` 范围内的 `drag`、可选的 `gravity` 与 `wind`，以及可选的、附在其他场景对象上的球形 `colliders`（`object`、`radius`、`offset`）；片段可选 `easeIn`、`easeOut`、`easing`。见下文“弹簧轨道（3D）”。 |
| `simulation`（3D，场景 v4+） | `id`、`name`、`kind`、`clips`（不含 `target`；片段不可重叠） | `start`、`duration`（最长 `60s`），可选 `hold`（默认 `true`：片段结束后保持最终模拟姿态；`false` 恢复初始快照姿态）。以 60 Hz 固定步长重放 `Scene3DTarget.Physics`。见下文“3D 刚体模拟轨道”。 |
| `<namespace>.<name>` | `id`、`name`、`kind`，可选 `target`、`clips` | 通过 `cutscene.RegisterTrackKind(spec)` 注册；片段参数写在 `custom:` 下（确定性键序），可选 `easeIn`、`easeOut`、`easing` 与 `hold`。 |

`kind: aim` 轨道在每次 `Update` 与 `Seek` 中让场景对象的本地 -Z 轴朝向移动目标或世界坐标点。`axis: yaw` 只绕 +Y 旋转，保留俯仰与滚转；对象与目标必须是 3D 场景对象，且不能把自身或子对象作为目标。

`kind: ragdoll` 轨道预留给布娃娃模拟：在每个片段期间把 `target` 下的对象树交给布娃娃模拟，并以可选的 `velocity` 作为初速度。目前只实现了文件格式：`Parse` 与 `Encode` 读写它，`Parse` 拒绝缺少或为空白的 `target`、片段级 `target`、其他轨道类型的字段、非有限的 `velocity`、其他轨道类型上的 `velocity`，以及出现在使用 2D 动作的过场动画中的 ragdoll 轨道。在模拟实现之前（#3270），`NewTimelinePlayer` 拒绝所有 ragdoll 轨道；用于 2D 场景或版本低于 4 的场景时，改为报告维度或版本不匹配。

`driver` 轨道用一个数值型 `pkg/expr` 表达式设置其 `target` 的某个通道，例如 `property: rotZ` 搭配 `expr: "-cart.x / 0.5"`。`property` 取 `x`、`y`、`posZ`、`originX`、`originY`、`rotation`、`rotX`、`rotY`、`rotZ`、`scaleX`、`scaleY`、`scaleZ`、`alpha` 或 `<component>.<field>` 之一。`vars` 把符合标识符规则的别名映射到 `<objectID>.<channel>` 引用，用于 `front-hub` 这类表达式无法直接书写的对象 ID；别名 `t`、`local`、`self` 与 `pi` 为保留名。`Parse` 拒绝缺少 `target`、`property` 或 `expr` 的 driver 轨道，也拒绝未知的 property、`expr` 中的语法错误（错误信息给出列号）、格式不正确的 `vars` 项以及 `markers`；它同样拒绝属于其他轨道类型的片段字段，以及其他轨道类型上的 `property`、`expr` 或 `vars`。

表达式可以读取 `t`（时间轴时间，单位秒）、`local`（片段内的本地时间，单位秒；保持中的片段取片段时长）、`self`（本 driver 运行前目标通道的值，因此 `self + 0.1 * sin(t * 6)` 可以在关键帧之上叠加抖动）、`pi`、每个场景对象的通道 `<objectID>.<channel>`（通道名与 `property` 相同，组件的数值字段写作 `<objectID>.<component>.<field>`），以及每个 `vars` 别名。除 `pkg/expr` 内置函数（`floor`、`round`、`abs`、`min`、`max`、`clamp`）外，还可以调用 `sin`、`cos`、`tan`、`atan2`、`sqrt`、`pow`、`lerp(from, to, u)` 与 `mod`（向下取整的取模，与 `%` 不同）。它们都是纯 float64 运算，因此 Seek 的结果是确定的。

`NewTimelinePlayer` 会把每条 driver 绑定到场景，并在轨道字段处以 `TimelineFieldError` 拒绝：场景中不存在的 `target` 或对象、未知的通道或对象上不存在的通道（例如缺失的组件字段）、不属于上述任何一种的裸名称、结果不是数值的表达式、灯光或相机参数（`light.*`、`camera.*`），以及 driver 之间的依赖环（A 读取 B 写入的值，同时 B 读取 A 写入的值，直接或经由其他 driver）；依赖环的错误会列出环上的轨道。`game check` 会对过场动画的场景做同样的检查，但不检查组件字段是否存在。

每次 `Update` 与 `Seek` 时，driver 在 actor、animation 与 activation 轨道之后运行，并早于 control、相机以及（3D 中的）parent、`copy`、`aim`、`ik`、`splineik` 与 `spring` 轨道，因此在 3D 中，相机目标或 `ik` 目标被 driver 移动后，在同一帧内就能看到。2D 相机的 `follow` 片段读取目标的 `actor` 轨道而不是场景对象，因此不会跟随 driver（或 `animation` 片段）写入的位置；`ActorPosition` 则会返回被驱动后的位置。driver 按依赖顺序运行（读取 `a.x` 的 driver 在写入 `a.x` 的 driver 之后运行），其余情况按文件顺序；读取自身写入的通道得到的是它运行前的值，不构成依赖。driver 与 animation 片段走同一条写入路径（包括 3D 的 `scene3d.Node`，并对数值型 `<component>.<field>` 通道保留原本的有符号或无符号整数类型，无符号通道下限钳位为 `0`），其目标在每帧开始时从快照还原，因此 `Seek(t)` 与逐步推进到 `t` 结果相同，未设置 `hold` 的片段结束后通道回到未驱动的值，`Reset` 会还原对象。运行时的求值错误（例如 `1 / (t - t)` 或对负数求 `sqrt`）会让该帧的通道保持未驱动的值，并通过 `TimelineTarget.OnDriverError` 对每条轨道报告一次，直到 `Reset`。

### 3D 时间轴过场动画（版本 4+ 场景）

3D 时间轴过场动画沿用相同的 `version: 2` 格式（`cutscene.v2.json`），引用版本 4 及以上的 3D 场景，使用 3D 相机动作（`shot`、`move`、`orbit`、`dolly`、`useCamera`、`shake`）、3D 角色移动（`move3d`）、骨骼动画状态（带 `crossfade` 的 `state`）以及可选的顶层 `blendOut`：

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/keep.scene.yaml
length: 6s
blendOut: 800ms
skippable: true
tracks:
  - id: camera
    kind: camera
    clips:
      - id: open
        start: 0s
        duration: 2s
        action: shot
        target: hero
        pos: [0, 4, 12]
        offset: [0, 1.2, 0]
        fov: 52
      - id: sweep
        start: 2s
        duration: 4s
        easing: easeInOut
        action: dolly
        target: hero
        offset: [0, 1.2, 0]
        fov: 55
        path: cam_path
  - id: hero
    kind: actor
    target: hero
    clips:
      - id: approach
        start: 0s
        duration: 3s
        easing: easeOut
        action: move3d
        fromPos: [0, 0, 6]
        toPos: [0, 0, 0]
        state: run
        crossfade: 200ms
      - id: idle
        start: 3s
        duration: 3s
        action: state
        state: idle
        crossfade: 200ms
```

`cutscene.Parse(data)` 严格读取两个版本的文件，拒绝未知键、第二个 YAML 文档、不支持的版本、版本 1 中的时间轴字段、混用视频与时间轴字段、在同一过场动画中混用 2D 与 3D 专属动作、非音效轨道上重叠的片段（除非自定义轨道声明了 `AllowOverlap`）、未注册的自定义轨道类型（错误信息指明类型名与命名空间前缀）、非有限数值以及为负数或非字符串的时长。`cutscene.Encode(c)` 输出规范的 2 空格 YAML（版本 2 文件首行写入 `SchemaCommentV2`，版本 1 输出保持不变），读入再写回逐字节一致。在代码中构造的过场动画可以把 `Version` 留为 0。

3D 相机片段（`shot`、`move`、`orbit`、`dolly`、`useCamera`）可以使用毫米单位的 `focalLength` 代替 `fov`，并搭配可选的 `sensorWidth`（默认 36）、`sensorHeight`（默认 24）和 `sensorFit`（`auto`、`horizontal` 或 `vertical`，默认 `auto`）。`move` 片段还可以使用 `fromFocalLength` 代替 `fromFov`，并且可以只设置 `focalLength` 来单独制作镜头动画。`auto` 会将 `sensorWidth` 应用到视口较大的尺寸（`aspect >= 1` 时按水平适配，`aspect < 1` 时将 `sensorWidth` 作为垂直传感器尺寸），与 Blender 的传感器适配规则一致。镜头字段根据输出宽高比解析，传感器字段要求设置 `focalLength`，且 `focalLength`/`fromFocalLength` 与对应的 `fov`/`fromFov` 互斥。

### IK 链

`chain` 形式把 IK 轨道扩展为三个或更多从根到末端的直接子对象，不能与 `upper`、`lower`、`end` 同时使用。末端保持自身局部旋转并被放到目标上，其他关节在根关节父对象的空间中旋转，与两段骨骼形式的求解方式相同。默认使用 FABRIK，`solver: ccd` 选择 CCD；`iterations` 默认为 10，`tolerance` 是求解器提前停止的世界距离，默认为 0.0001（祖先对象非均匀缩放时，按其缩放最大的轴计量）。除最后两个关节外，每个关节的三个轴缩放必须相同，因为旋转非均匀缩放关节下方的关节会使骨段产生错切；根关节的祖先可以有任意缩放。链片段的 `pole` 或 `poleTarget` 可省略：设置后，求解完成后每个内部关节会绕其两个相邻关节的连线转向极点，使链弯向极点一侧；不设置时链按初始姿态的弯曲方向弯曲。每帧求解前，除末端外的每个链关节都会恢复到 `NewTimelinePlayer` 时的旋转，`easeIn`、`easeOut` 与 `easing` 使每个关节从该旋转球面插值到求解结果，因此 Seek 与逐帧播放得到相同姿态。`NewTimelinePlayer` 与 `game check` 会拒绝缺失的链对象、不是前一个对象直接子对象的关节、不允许的非均匀缩放，以及位于根关节或其下方的片段 `target` 或 `poleTarget`，并给出 `tracks[i].chain[k]` 字段路径，片段对象的问题则给出 `tracks[i].clips[c].target` 或 `tracks[i].clips[c].poleTarget`。`limits` 只适用于两段骨骼形式，`cutscene.Parse` 会在 `tracks[i].limits` 拒绝链轨道上的 `limits`。`splineik` 轨道同样用 `chain` 列出关节，但把它们沿路径排布而不是伸向目标，见下文“3D 样条 IK 轨道”。

```yaml
- id: tail
  kind: ik
  chain: [tail_1, tail_2, tail_3, tail_tip]
  solver: fabrik
  iterations: 12
  tolerance: 0.001
  clips:
    - start: 0s
      duration: 2s
      targetPos: [1, 1.2, 0]
      pole: [0, 2, 1]
```

### 带种子的相机震动（3D）

`action: shake` 的 3D 相机片段在其他相机片段给出的姿态上叠加一个确定性的、逐渐衰减的偏移，用于撞击、落地和手持镜头。它只取决于片段内的本地时间和种子，因此无论按什么顺序 `Seek` 或逐帧推进，`Seek(t)` 给出的姿态都相同；逐帧用 `Seek` 摆放姿态的无头渲染器看到的震动与完整播放时一致。

```yaml
  - id: impact
    kind: camera
    clips:
      - id: hit
        start: 600ms
        duration: 800ms
        action: shake
        posAmplitude: [0.3, 0.3, 0.1]
        rotAmplitude: [1.5, 1.5, 2]
        frequency: 18
        decay: 1.25
        seed: 7
```

| 字段 | 含义 | 默认值 |
| --- | --- | --- |
| `posAmplitude` | 世界空间位置振幅 `[x, y, z]`，不能为负 | 取 `camera.DefaultImpulseProfile()` 的值 |
| `rotAmplitude` | 俯仰、偏航、横滚振幅（角度），不能为负 | 取 `camera.DefaultImpulseProfile()` 的值 |
| `frequency` | 噪声频率（每秒周期数），必须为正 | 18 |
| `decay` | 每秒损失的强度，不能为负；`0` 表示强度保持不变 | 2.5 |
| `strength` | 初始强度，不能为负；振幅随它的平方缩放 | 1 |
| `seed` | 选择噪声图样；`0` 使用固定的默认种子 | 0 |
| `easing` | 在片段内淡出震动：偏移乘以 `1 - easing(u)`，`u` 在片段开始时为 0、结束时为 1，因此 `linear` 匀速淡出，`easeOut` 留下平滑的尾巴，`hold` 保持满强度直到结束 | `linear` |

片段开始 `local` 秒后的强度为 `strength - decay * local`，降到零后该片段不再产生偏移。噪声通道和种子处理使用 `camera.SampleImpulse`，即 `Director` 冲击所用的同一个采样函数，因此同样的参数和种子在两处震动方式相同。位置偏移加在世界空间中，旋转偏移作为本地的俯仰、偏航、横滚施加在基础旋转之后。

震动片段在所有姿态片段之后求值，不论位于哪条相机轨道，因此震动轨道排在姿态轨道之前时仍会生效，不同轨道上重叠的震动片段会相加。在 `[start, start + duration)` 之外，震动片段不产生任何偏移。震动片段不算姿态片段：相机片段只有震动的时间轴会震动场景相机，`blendOut` 从震动后的姿态开始混合。设置了 `TimelineTarget.Director` 时，偏移会乘以 `Director.ImpulseScale()`（它的 `ImpulseGain`，在开启减少动态效果时再乘以 `ReducedMotionImpulseScale`），因此减少动态效果的设置对过场动画震动与对 `Director` 冲击同样生效。

`Parse` 会拒绝震动片段上的姿态字段（`pos`、`lookAt`、`euler`、`target`、`offset`、`fov`、`path` 等）、其他动作和轨道类型上的震动字段、`frequency <= 0`、为负的 `decay`、`strength` 或振幅分量、非有限数值，以及在 2D 过场动画中使用 `shake`。

### 模型节点路径 ID（3D）

在 3D 场景中，所有接受场景对象 ID 的轨道与片段字段（`target`、`upper`、`lower`、`end`、`chain`、`root`、`tip`、`object`、`parent`、`spring.colliders[].object`、driver 的 `vars` 以及资源动画内部的轨道 `target`）同样接受 glTF 模型节点路径：

- `<objectID>/<nodeName>` — `model:` 对象 `<objectID>` 内已构建且名称唯一的 glTF 节点（例如 `hero/Thigh`、`hero/Shin`、`hero/Foot`，或实例场景对象的 `squad_1/hero/Thigh`）。
- `<objectID>/#<nodeIndex>` — 模型内零基索引为 `<nodeIndex>` 的已构建 glTF 节点（例如 `hero/#3`）；当节点未命名或与模型内其他已构建节点重名时必须使用此形式。

名称只有能解析回原节点时才能用于路径，因此 `scenemodel.Built.NodePath` 和 `Model.NodeID` 仅在节点去除首尾空白后的名称非空、不以 `#` 开头（名为 `#3` 的节点并不是 3 号节点）、不含 `/` 且模型内没有其他已构建节点同名时，才写成 `<objectID>/<nodeName>`；其余节点一律写成 `<objectID>/#<nodeIndex>`。

`TimelinePlayer` 默认通过 `scenemodel.Built.Node` 解析节点路径（若调用方提供了 `Scene3DTarget.Node`，仍以其优先）。使用 `ik`、`aim`、`copy`、`parent`、`splineik`、`spring`、`stretch`、`driver` 或 `animation` 轨道驱动蒙皮 glTF 模型内部的关节节点时，会直接更新其 `scene3d.Node.Local` 变换，蒙皮网格在下一次绘制时自动跟随变形。作用于节点路径的资源 `animation:` 轨道会驱动该节点的局部变换通道（`x`、`y`、`posZ`、`rotX`、`rotY`、`rotZ`、`scaleX`、`scaleY`、`scaleZ`）；`gltfClip:` 仍作用于模型对象本身。`Parse` 会拒绝首尾带 `/` 或含空白段的非法路径，`game check` 会根据模型校验节点路径、父子链、环以及均匀缩放规则，并在节点不存在时报告路径与最相近的现有节点名（节点重名时提示对应的 `#<index>` 路径）。

### 两段骨骼 IK 轨道（3D）

`kind: ik` 轨道摆放由三个 3D 节点组成的链条（可以是场景对象，也可以是用 `<objectID>/<nodeName>` / `<objectID>/#<nodeIndex>` 指定的 glTF 模型关节），每个都是前一个的直接子对象，让最后一个够到目标：骑手的腿跟随踏板、手臂伸向拉杆、臀部移动时脚掌保持着地。它通过 `anim3d.SolveTwoBoneIK` 求解；摆放蒙皮 glTF `model:` 对象的关节时，蒙皮网格会自动跟随。

```yaml
- id: right_leg
  kind: ik
  upper: hip_r       # 关节对象，每个都是前一个的子对象
  lower: knee_r
  end: ankle_r
  limits:            # 可选：铰链（带 axis）或摆动锥（不带 axis），角度相对初始姿态
    - {joint: knee_r, axis: [1, 0, 0], min: 0, max: 150}
    - {joint: hip_r, max: 100}
  clips:
    - id: pedal
      start: 0s
      duration: 2s
      target: pedal_r_foot      # 场景对象 ID，或者
      # targetPos: [x, y, z]    # 世界坐标点
      pole: [0.6, 0.8, 0.1]     # 膝盖弯向的世界坐标点，或
      # poleTarget: knee_r_pole # 场景对象 ID，每帧读取
      easeIn: 200ms             # 可选的混合，与 animation 片段相同
      easeOut: 200ms
```

- 每个片段恰好指定一个目标：`target`（取该场景对象当前的世界坐标）或 `targetPos`（世界坐标点），以及恰好一个中间关节弯向的极点：`pole`（固定的世界坐标点）或 `poleTarget`（场景对象，每帧读取其当前世界坐标，与 `target` 相同）。固定极点只适用于停留在编写位置附近的角色；角色走过极点后膝盖会翻到另一侧，因此移动的角色应把极点对象挂在髋部或根对象下，并在 `poleTarget` 中引用它。`easeIn`、`easeOut` 与 `easing` 把求解出的旋转混合到关节原本的旋转上，与 animation 片段相同；不接受 `hold`。
- 每次 `Update` 与 `Seek` 时，该轨道在 actor、animation 与 activation 轨道之后求解，因此它从这些轨道留下的姿态出发转动 `upper` 与 `lower`，并在同一帧内跟随这些轨道移动的目标或链条祖先。多条 `ik` 轨道按文件顺序求解，且都在相机轨道之前。
- 求解只写入 `upper` 与 `lower` 的局部旋转（同时写到它们的 `scene3d.Node` 与场景对象上）；`end` 保留自身的旋转。在整个过场动画期间（不只是片段内），每一帧开始时、其他轨道与求解运行之前，`upper` 与 `lower` 的局部旋转都会重置为 `NewTimelinePlayer` 时的值，因此游戏在播放期间给它们设置的旋转会被覆盖；它们的位置与缩放不受影响。片段之间与片段之外，关节保持其他轨道给出的旋转。每一帧都从该姿态开始求解，因此 `Seek(t)` 与逐步推进到 `t` 得到相同姿态，`Reset` 会还原关节。在嵌套过场动画（`control` 片段）中，嵌套播放器只在父过场动画处于该片段的时间窗口内时才设置姿态，因此在窗口之前与之后，`Seek` 与逐步推进可能留下不同的姿态，与嵌套过场动画的其他轨道相同。
- 轨道级的可选 `limits` 列表约束 `upper` 与 `lower`，每个关节至多一项，均相对该关节在 `NewTimelinePlayer` 时的局部旋转计算。带 `axis` 的项是铰链：`{joint: knee, axis: [1, 0, 0], min: 0, max: 150}` 把绕非零局部 `axis` 的旋转限制在 `min` 到 `max` 度之间（`-180 <= min <= max <= 180`，`min` 默认为 -180），并去掉偏离该轴的旋转。不带 `axis` 的项是摆动锥：`{joint: hip, max: 100}` 把关节的总旋转限制在 `max` 度以内（`0 < max <= 180`），不接受 `min`。当轨道声明了 `limits` 时，求解器会先夹紧解析两段骨骼结果，再对 `lower` 与 `upper` 运行固定次数的确定性受限 CCD 细化扫描（每一步都经由 `anim3d.ClampJointLimit` 夹紧），之后再按 `easeIn` 与 `easeOut` 混合。限制范围内可够到的目标会被准确够到（若片段的 `pole` 位于禁止侧，则会回退到镜像极点或铰链内部种子），不可够到的目标也会在保持骨骼长度不变的前提下比仅夹紧解析解更接近目标。未设置 `limits` 的轨道保持原有解析求解不变。
- 目标在够得着的范围内时，`end` 在绘制出的场景中落在目标上；够不着时链条在任何 `limits` 约束内尽量伸向目标。骨骼长度始终不变。链条在 `upper` 父对象的空间中、用场景绘制所用的矩阵求解，因此祖先可以有任意缩放（包括非均匀缩放），`lower` 与 `end` 也可以；`upper` 自身的各轴缩放必须相同。播放期间由 actor 或 animation 轨道把 `upper` 缩放为非均匀时不会被检查出来，`end` 会偏离目标。
- `ik` 轨道与 `move3d` 一样只用于 3D。`Parse` 拒绝缺少 `upper`、`lower` 或 `end`、关节重复或带有轨道级 `target` 的轨道，也拒绝没有恰好一个 `target` 或 `targetPos`、没有恰好一个 `pole` 或 `poleTarget`（`chain` 轨道上至多一个）或含非有限坐标的片段；还拒绝 `joint` 不是该轨道的 `upper` 或 `lower`、或与另一项重复的限制，为零或非有限的 `axis`，缺少或非有限的 `max`，超出上述范围的铰链角度，带 `min` 的摆动锥，以及其他类型轨道上的 `limits`。`NewTimelinePlayer` 与 `game check` 拒绝场景中不存在的对象、关节并非依次为前一个子对象的链条、缩放非均匀的 `upper`，以及属于该链条或位于其下方的 `target` 或 `poleTarget`。

### 3D 样条 IK 轨道

`kind: splineik` 轨道把任意长度的 3D 节点链条（场景对象，或通过 `<objectID>/<nodeName>` / `<objectID>/#<nodeIndex>` 指定的 glTF 模型关节；每个都是前一个的直接子对象）沿 `Path3D` 摆放：尾巴、触手、脊柱、绳索或蛇。让链条沿路径滑动即可通过 `anim3d.SolveSplineIK` 得到爬行、蜿蜒的动作。

```yaml
- id: tail
  kind: splineik
  chain: [t0, t1, t2, t3]   # 根关节在前，每个都是前一个的子对象
  clips:
    - id: slither
      start: 0s
      duration: 2s
      path: tail_curve      # Path3D 场景对象 ID
      distance: 0           # 根关节所在的弧长，默认 0
      toDistance: 0.8       # 可选：片段结束时根关节所在的弧长
      easeIn: 200ms         # 可选混合，与 ik 片段相同
```

- 根关节位于 `path` 上弧长为 `distance` 处（场景单位）；设置 `toDistance` 时，根关节在片段期间按 `easing` 移动到该处。之后每个关节都放在路径上更靠后的位置，即与前一个关节直线距离等于该段骨骼静止长度的第一个点，因此骨骼长度始终不变。在开放路径的起点之前或终点之后，链条沿该处切线直线延伸；闭合路径会绕回。`easeIn`、`easeOut` 与 `easing` 把求解出的姿态混合到关节原本的姿态上；不接受 `hold`。
- 求解写入根关节的局部位置，以及除末端外每个关节的局部旋转，末端保留自身的旋转；每个旋转都是让该段骨骼沿路径摆放的最小转动。每一帧开始时它们都会重置为 `NewTimelinePlayer` 时的值，因此 `Seek(t)` 与逐步推进到 `t` 得到相同姿态，`Reset` 会还原链条，与 `ik` 轨道相同。该轨道按文件顺序在 actor、animation、activation、aim 与 `ik` 轨道之后、相机轨道之前求解，因此能在同一帧内跟随 actor 轨道移动的链条祖先。
- 路径只读取一次，取 `NewTimelinePlayer` 运行时的姿态，与 `dolly` 和 `move3d` 相同；路径点的 `tilt` 不会让链条滚转。除末端外每个关节的各轴缩放必须相同；祖先可以有任意缩放，但非均匀缩放的祖先会把骨骼拉离路径。
- `splineik` 轨道只用于 3D。`Parse` 拒绝少于两个对象、含空白或重复条目的 `chain`，其他轨道类型上的 `chain`，`splineik` 轨道上的 `target`、`upper`、`lower` 或 `end`，缺少 `path` 的片段，非有限的 `distance` 或 `toDistance`，其他轨道类型上的 `distance` 或 `toDistance`，以及片段上属于其他轨道类型的字段（例如 `offset`）。`NewTimelinePlayer` 与 `game check` 拒绝场景中不存在的链条对象、并非前一个关节直接子对象的关节、末端以外缩放非均匀的关节，以及不是 `Path3D` 对象的 `path`，字段路径为 `tracks[i].chain[k]` 与 `tracks[i].clips[j].path`。

### 复制轨道（3D）

`kind: copy` 轨道让一个 3D 场景对象按每个片段列出的轴与混合权重，复制另一个对象的世界位置、旋转或缩放（类似 Blender 的 Copy Location、Copy Rotation 与 Copy Scale 约束）：随马车行进的灯笼、只在 X/Z 上跟随角色的阴影圆片、只继承载具航向而不继承俯仰的乘客，或随另一个道具一起缩放的道具。轨道的 `target` 是被约束的对象；每个片段的 `target` 是源对象。

```yaml
- id: lamp_rides_cart
  kind: copy
  target: lamp              # 被约束的对象
  clips:
    - id: ride
      start: 1s
      duration: 3s
      target: cart          # 被复制世界变换的源对象
      location: xyz         # 要复制的轴；省略表示不复制该通道
      rotation: "y"         # y 要加引号，YAML 1.1 工具会把它读成布尔值；"xyz" 复制完整旋转
      scale: ""             # 不复制
      mix: replace          # "replace"（默认）或 "add"
      offset: [0, 1.5, 0]   # 可选的世界偏移，仅作用于列出的 location 轴
      influence: 1          # 可选的常量权重，范围 (0, 1]，默认 1
      easeIn: 500ms         # 可选的淡入淡出，与 animation 和 ik 片段相同
      easeOut: 500ms
```

- 每一帧都在世界空间中从源对象当前的世界矩阵读取变换，再通过被约束对象父对象世界矩阵的逆写回父空间（同时更新 `scene3d.Node` 与场景对象），因此带父级的被约束对象与带父级的源对象都能正确工作。只写入列出的轴；未列出的轴保留前面轨道留下的值，未列入 `location` 的轴上的 `offset` 分量不生效。
- `location` 复制世界位置；`rotation: xyz`（字母顺序不限）以四元数复制完整世界旋转，轴子集则把世界旋转分解为场景的固定轴 X、Y、Z 欧拉角（`rotX`/`rotY`/`rotZ`，选取范数更小的分支以保证偏航越过 ±90° 时连续）并只复制列出的轴；`scale` 按轴复制世界缩放。如果某一帧涉及的世界矩阵或父相对矩阵无法分解为平移、旋转与缩放（例如带有错切的非均匀缩放祖先），该帧跳过旋转与缩放写入。
- `mix: add` 将源的世界位置（以及列出轴上的 `offset`）与欧拉角子集叠加到对象自身姿态上，完整 `xyz` 旋转则复合为 `src * own`，缩放按列出轴相乘（以 `1` 为单位元，与叠加模式动画片段一致）。
- 有效权重为 `influence` 乘以片段的缓动权重（`easeIn`、`easeOut`、`easing`）；位置与缩放做线性插值，旋转从前面轨道留下的姿态向复制值做球面插值。不接受 `hold`。
- 在 `applyPose3D` 中于 actor、animation、activation 与 `parent` 轨道之后，与 `aim` 轨道共享同一轮按文件顺序的求值，且早于 `ik`、`splineik` 与相机轨道，因此链式 `copy` 轨道按文件顺序生效，`aim`、`ik` 与相机在同一帧内看到复制后的变换。
- 在整个过场动画期间，`copy` 轨道写入目标对象的通道（`location`、`rotation`、`scale`）都会在每帧开始时重置为 `NewTimelinePlayer` 时的值（与 `ik` 关节相同），从而保证 `Seek(t)` 与逐步推进到 `t` 一致；片段之外对象保持前面轨道给出的姿态，`Reset` 还原场景文件中的变换。
- `copy` 轨道只用于 3D。`Parse` 拒绝缺少轨道 `target` 或片段 `target`、源与受约束对象相同、`location`/`rotation`/`scale` 全为空、非法或重复的轴字母、未知的 `mix`、非有限或越界的 `influence`、未设 `location` 时的 `offset`、`hold` 以及其他轨道类型的字段。`NewTimelinePlayer` 与 `game check` 拒绝 2D 或版本低于 4 的场景、缺失的受约束对象或源对象，以及源为受约束对象自身或其子孙对象，并附带字段路径。

### 父级轨道（3D）

`kind: parent` 轨道在片段时间范围内把一个 3D 场景对象（`target`，即子对象）附着到另一个场景对象（`parent`）上，且不改动场景文档本身的层级树，适用于拾取、搬运、交接与放下道具。

```yaml
- id: carry_cup
  kind: parent
  target: cup               # 被携带子对象的场景对象 ID
  clips:
    - id: held
      start: 1s
      duration: 1s
      parent: hand          # 片段期间子对象跟随的场景对象 ID
      keepWorld: true       # 可选，默认 true：在片段开始时捕获相对偏移
      hold: true            # 可选：片段结束后保持释放瞬间的世界姿态
    - id: snap_to_socket
      start: 2.5s
      duration: 1s
      parent: hand_b
      keepWorld: false      # 吸附到父对象原点并叠加可选 pos 与 euler
      pos: [0, -0.3, 0]     # 可选局部偏移 [x, y, z]（仅限 keepWorld: false）
      euler: [0, 90, 0]     # 可选局部旋转 [pitch, yaw, roll] 角度（仅限 keepWorld: false）
```

- 当 `keepWorld: true`（省略时的默认值）时，子对象的世界姿态在片段起点连续：播放器按片段起点 `start` 处的时间轴姿态（而非播放历史）捕获 `offset = parentWorld(start)⁻¹ · childWorld(start)`，并在每一帧计算 `world = parentWorld(t) · offset`。当 `keepWorld: false` 时，子对象吸附到 `parent` 原点并叠加可选的 `pos`（`[x, y, z]`）与 `euler`（`[pitch, yaw, roll]` 角度），同时保留子对象自身的局部缩放。
- 未设置 `hold` 时，片段结束后子对象恢复到其他轨道（或场景初始变换）给出的姿态；设置 `hold: true` 时，子对象保持片段结束瞬间的世界姿态，直到该轨道后续片段接管。`Reset` 会还原初始编写的姿态。
- 场景图原本的父子层级不会被改动：每一帧播放器用绘制矩阵求解 `local = authoredParent⁻¹ · world`（与 `scene3d.Node.SetParent` 相同），把局部变换同时写入 `scene3d.Node` 与 `ObjectDoc`。每帧开始时先还原到 `NewTimelinePlayer` 时的快照，因此 `Seek(t)` 无论向前、向后还是跨越 `hold` 与交接边界，结果都与逐步推进到 `t` 一致。
- `parent` 轨道按文件顺序在 actor、animation、activation 与 driver 轨道之后，在 `copy`、`aim`、`ik`、`splineik`、`spring` 与相机轨道之前求值。同一帧内由 `move3d`、`animation` 片段或前面的 `parent` 轨道移动的父对象都会被跟随，复制、瞄准或追踪被携带对象的 `copy`、`aim`、`ik` 与相机片段也会跟随其实时姿态。
- `parent` 轨道只用于 3D。`Parse` 拒绝缺少或空白的轨道 `target`、缺少 `parent` 的片段、同一轨道上重叠的片段、与 `keepWorld: true`（或省略）同用的 `pos` 或 `euler`、非有限的 `pos`/`euler`、属于其他轨道类型的片段字段，以及 2D 过场动画中的 `parent` 轨道。`NewTimelinePlayer` 与 `game check` 拒绝场景中不存在的 `target` 或 `parent`，以及任何父子循环（`parent` 为 `target` 或其后代，或同时生效的多条 `parent` 轨道构成环），字段路径为 `tracks[i].target` 与 `tracks[i].clips[j].parent`。`NewTimelinePlayer` 还会拒绝在子对象原父级空间中无法分解的奇异或错切父对象。
### 弹簧轨道（3D）

`kind: spring` 轨道为一条父子相连的场景对象链（由基本体、CSG 部件或模型逐节相连组成的尾巴、触角、马尾、吊牌或线缆）加上次级运动：父对象移动时链条滞后，停下后继续摆动并逐渐静止，无需为任何关节打关键帧。它在链条上运行 `anim3d.SpringBones`，因此刚度、阻尼、重力、风力与碰撞体的含义与那里相同。物理参数写在轨道上，片段给出模拟运行的时间窗口：

```yaml
- id: tail
  kind: spring
  root: tail0          # 第一个关节；模拟它的局部旋转
  tip: tail3           # root 的后代；给出最后一段的末端，自身旋转保持不变
  spring:
    stiffness: 1.5     # >= 0，拉回其他轨道给出的姿态
    drag: 0.4          # [0, 1]
    gravity: [0, -1, 0]
    radius: 0.05       # 关节与碰撞体相撞的半径，>= 0
    wind: [0.3, 0, 0]  # 可选
    colliders:         # 可选，附在其他场景对象上的球体
      - {object: body, radius: 0.55, offset: [0, 0, 0]}
  clips:
    - id: sway
      start: 0s
      duration: 4s
      easeIn: 200ms    # 可选，混合到未模拟的姿态上，与 ik 片段相同
      easeOut: 200ms
```

- 时间 `t` 的模拟姿态只取决于 `t`：在当前片段开始时，模拟以链条的姿态重置为静止，然后以固定的 1/60 秒步长推进到 `t`，每一步读取 `root` 父对象的世界矩阵、链条各关节的局部变换以及碰撞体对象的世界矩阵，取值为 actor、animation、parent、copy、aim、ik 与 splineik 轨道在该步时刻留下的结果（不触发任何回调）。`t` 时的旋转是最后一个完整步之后的状态作用于 `t` 时链条姿态的结果。用 `Update` 向前推进时只运行新增的步；`Seek` 到更早的时间或另一个片段时会从片段开始重新模拟，因此无论帧率如何，`Seek(t)` 都与逐步推进到 `t` 得到相同的姿态，而跳到长片段末尾的开销是片段中每 1/60 秒一步。
- 弹簧轨道按文件顺序在 ik 与 splineik 轨道之后、相机轨道之前求值，因此相机看到的是模拟后的链条。每条弹簧轨道读取的是其他类型轨道给出的姿态，而不是其他弹簧轨道的输出，因此位于另一条弹簧链下方的链条不会跟随它。
- 该轨道只写入 `root` 到 `tip` 前一个关节的局部旋转（同时写到它们的 `scene3d.Node` 与场景对象上）；位置、缩放以及 `tip` 的旋转保持不变，因此骨骼长度始终不变。在整个过场动画期间，这些旋转在每一帧开始时都会重置为 `NewTimelinePlayer` 时的值，与 ik 关节相同。`easeIn`、`easeOut` 与 `easing` 把模拟出的旋转混合到未模拟的旋转上；片段之外不写入任何值，关节保持其他轨道给出的姿态。
- 碰撞体是一个球体，球心为其对象局部空间中的 `offset`，`radius` 按对象的世界缩放放大；其他轨道移动该对象时碰撞体随之移动。关节中心始终留在每个碰撞体之外。
- `spring` 轨道只用于 3D。`Parse` 拒绝缺少 `root`、`tip` 或 `spring`、`root` 与 `tip` 相同或带有轨道级 `target` 的轨道，拒绝负的 `stiffness` 或 `radius`、超出 [0, 1] 的 `drag`、非有限向量、缺少 `object` 的碰撞体，以及带有 `hold` 或其他类型字段的片段。`NewTimelinePlayer` 与 `game check` 拒绝场景中不存在的对象、不在 `root` 下方的 `tip`、`root` 到 `tip` 前一个关节中缩放非均匀的关节，以及属于该链条的碰撞体对象。

### 3D 刚体模拟轨道

`kind: simulation` 轨道从初始快照确定性地重放 `physics3d.World` 到当前时间轴时刻，使倾倒的箱子、坠落的碎片等刚体运动在 `Update` 与任意乱序 `Seek` 下都纯粹是时间轴时刻的函数。

```yaml
- id: sim
  name: Simulation
  kind: simulation
  clips:
    - id: fall
      start: 500ms
      duration: 2.5s
      hold: true   # 默认 true；设为 hold: false 可在片段结束后恢复初始姿态
```

- **目标绑定（`Scene3DTarget.Physics` 与 `PhysicsBodies`）**：在 `Scene3DTarget.Physics` 中传入 `*physics3d.World`，在 `Scene3DTarget.PhysicsBodies` 中将场景对象 ID 映射到对应的 `*physics3d.Body`（例如来自 `scenemodel.BuildPhysics`）。若 `Physics` 为 nil，`NewTimelinePlayer` 会返回指明该模拟轨道的错误（`tracks[i].kind`）。`NewTimelinePlayer` 会调用一次 `World.Save()` 记录初始快照。
- **60 Hz 固定步长与 60 秒上限**：每个片段使用片段局部时间（`start` 处 `t = 0` 即初始快照）。在片段局部时间 `s`，目标步数为 `floor(s / (1/60 s))` 个完整的 `1/60 s` 步长（不执行不足一步的小数余量步），上限为 3600 步（60 秒）。`Parse` 拒绝超过 `60s` 的片段时长、同一轨道上重叠的片段、轨道级 `target`，以及除 `start`、`duration`、`hold`、`id`、`label` 以外的任何片段字段。
- **快照缓存**：向前推进时，播放器每隔 30 步（0.5 秒，每个片段占用有界内存）缓存一份 `World.Save()` 快照。向前播放从当前步继续推进；向后 Seek 或跨段跳转会恢复不晚于目标步的最近缓存快照并从那里重放，使随机 `Seek` 保持在每帧 O(30) 步左右，且与逐帧 `Update` 逐比特一致（`World.Checksum()` 相同）。
- **姿态写回、`hold`、`Reset` 与 `Skip`**：每次求值结束后，每个绑定刚体的 `Pos` 与 `Rot` 会写回其 `scene3d.Node`（通过 `Scene3DTarget.Node` 或 `Built.Objects` 解析）和场景对象文档，并保留原有缩放。片段开始前应用初始快照姿态。片段结束后，`hold: true`（默认）保持最终模拟姿态，`hold: false` 恢复初始快照姿态。`Reset` 恢复初始快照，`Skip` 计算 `length` 处的最终姿态。
- **求值顺序与运动学刚体**：模拟轨道在每帧**最先**求值，位于 `actor`、`animation`、`activation`、`driver`、`parent`、`copy`、`aim`、`ik`、`splineik`、`spring` 与 `camera` 轨道之前。同一帧内驱动同一对象的角色、动画、约束或 IK 片段会在模拟之后覆盖物理姿态。设置了 `Kinematic: true` 的绑定刚体会在每个固定模拟步调用 `World.Step` 前从这些轨道（角色、动画、驱动器、父级、复制、瞄准、IK 与样条 IK）读取其世界 `Pos` 与 `Rot`，同时把其 `Vel` 与 `AngVel` 设为自上一步以来的运动，因此由时间轴驱动的运动学物体能够确定性地推动动态刚体并把自身速度传给它们，与 `scenemodel.Physics` 一致。片段第一步所参照的上一姿态是这些轨道在片段起点给出的姿态，而不是刚体的初始姿态。
- **多个 simulation 轨道**：轨道共享同一个物理世界。多个轨道同时生效或处于保持状态时，播放器保留片段局部固定步数最大的状态，并以文档顺序（靠后的轨道优先）作为相同步数时的确定性决胜规则，后面的短片段或保持状态不会遮蔽前面较长的模拟。
- **`simulation` 轨道只用于 3D**：`Parse` 拒绝与 2D 动作混用，`NewTimelinePlayer` 与 `game check` 拒绝 2D 或版本低于 4 的场景，且 `game check` 会在引用场景中没有任何 `body3d` 对象时发出警告。

### 3D 布娃娃轨道

`kind: ragdoll` 轨道使用 `physics3d.BuildRagdoll` 模拟以 `target`（挂载内置 `ragdoll3d` 组件的对象）为根的 3D 场景对象骨骼层级，并将模拟后的骨骼位姿写回每个骨骼的 `scene3d.Node` 与 `ObjectDoc` 局部变换，使 `scenemodel.Renderer` 无需修改即可直接渲染倒地与碰撞动作。

```yaml
- id: collapse
  kind: ragdoll
  target: hips                # 挂载 ragdoll3d 的场景对象 ID
  clips:
    - start: 1s
      duration: 3s
      easeIn: 150ms           # 可选：从动画姿态平滑混合进入物理
      easeOut: 0s             # 可选：平滑混合回其他轨道给出的姿态
      velocity: [0, 0, -1.5]  # 可选：片段开始时叠加到每根骨骼的初始线速度（m/s）
      hold: true              # 片段结束后保持最终模拟姿态
```

- 片段开始时，播放器读取更早轨道在该时刻留下的骨骼世界姿态，创建包含场景静态 3D 碰撞（`body3d` 为 `static` 或缺省的 `collider3d` 对象，以及 `Built.CSGColliders`，均位于其当前实时姿态，因此更早轨道移动过的地面就在轨道留下的位置）的独立 `physics3d.World`，调用 `physics3d.BuildRagdoll` 生成布娃娃、`SyncFromPose` 同步初始姿态、切换为 `RagdollBlended`，并在设置 `velocity` 时向每根骨骼刚体叠加初始线速度。重力与求解器迭代次数在 `Scene3DTarget.PhysicsSettings` 提供时取自项目设置（例如 `project.File.PhysicsSettings()`），否则使用 `physics3d.NewWorld` 默认值。若片段开始时无法构建布娃娃（例如某个静态碰撞体的物理材质或网格无法解析），该片段生效期间骨骼保持更早轨道给出的姿态，播放器不会每帧重试构建，并通过 `TimelineTarget.OnRagdollError` 对每条轨道报告一次错误，直到 `Reset`。
- 模拟从片段起点按固定 1/60 秒步长确定性推进，单个片段最多重放 60 秒。`Seek` 向后跳转时会重置并重放，向前跳转时从缓存步数继续推进，因此无论此前以何种顺序或次数调用 `Seek`，同一时间点都会得到比特级完全一致的骨骼变换，并与使用 `Update` 逐步推进的结果一致。
- `easeIn` 从动画姿态平滑混入且在片段起点无跳变；`easeOut` 平滑混回其他轨道给出的姿态；`hold: true`（在 `easeOut` 为 0 时）在片段结束后保持最终模拟姿态；未设置 `hold` 时骨骼恢复为其他轨道给出的姿态；`Reset` 还原场景文件初始变换。
- 布娃娃轨道在 `simulation`、`actor`、`animation`、`activation`、`driver` 与 `parent` 轨道之后，在 `copy`、`aim`、`ik`、`splineik`、`spring` 与相机轨道之前求值，因此指向布娃娃骨骼（如 `head`）的相机 `target` 片段以及作用在布娃娃骨骼上的 `ik` 轨道会在同一帧内看到模拟后的姿态。
- `ragdoll` 轨道只用于 3D。`Parse` 拒绝缺少 `target`、同一 `target` 上出现第二条 `ragdoll` 轨道、片段时间重叠、在其他轨道类型上使用 `velocity`、含非有限分量的 `velocity` 以及与 2D 动作混用。`NewTimelinePlayer` 与 `game check` 拒绝不存在或未挂载 `ragdoll3d` 的 `target`、任一包含骨骼的非均匀缩放，以及位于 `ragdoll3d` 层级之外的 `ragdollBone3d`，并附带精确字段路径与源码位置。

### 逐对象变换限制

场景对象（以及 `overrides` 条目）可以声明 `limits` 映射（支持 `x`、`y`、`posZ`、`rotation`、`rotX`、`rotY`、`rotZ`、`scaleX`、`scaleY`、`scaleZ`），为各属性设置可选的 `{min, max}` 边界，单位与坐标空间为父对象的局部空间（旋转使用弧度；详见[场景](scene.md#逐对象变换限制)）。

- **求值顺序**：`TimelinePlayer` 在每次 `Update` 与 `Seek` 中都将对象 `limits` 作为最后一步姿态处理，在相机求值之前执行。在 3D 中位于 `simulation`、actor（`move3d`）、animation、activation、`driver`、`parent`、`ragdoll`、`copy`、`aim`、`ik`、`splineik` 与 `spring` 轨道之后、3D 相机轨道之前；在 2D 中位于 actor、animation、activation 与 `driver` 轨道之后、2D 相机轨道之前。
- **文档、节点与相机一致性**：钳制同时更新 `ObjectDoc` 字段与活体 `scene3d.Node.Local`（2D 中通过 `Sync` 同步 `BuiltObject`），因此 `Seek(t)` 与逐步 `Update` 到 `t` 得到完全一致的受限值，任何以受限对象为 `target` 的相机轨道都会对准钳制后的位置。
- **3D 旋转钳制**：旋转限制作用于文档中的欧拉角（`rotX`、`rotY`、`rotZ`，弧度），在四元数写入（`simulation`、`move3d`、`parent`、`ragdoll`、`copy`、`aim`、`ik`、`splineik`、`spring`）分解回欧拉角之后执行，再由钳制后的欧拉角重建 `scene3d.Node.Local.Rot`。
- **与 `ik` 轨道的交互**：对象 `limits` 在 `ik` 轨道求解之后执行，之后不会重新求解，因此对 `ik` 关节（`upper` 或 `lower`）施加对象级 `limits` 可能让 `end` 偏离目标——这与 Blender 的约束栈顺序一致。若需在 `ik` 求解内部执行的铰链或摆动锥关节约束，请使用上文 `ik` 轨道自身的 `limits` 列表。
- **与 2D `bound` 行为组件的区别**：2D `bound` 组件只在玩法阶段 `BuiltScene.Step` 时把对象的 2D 位置限制在场景或相机视野矩形内；而 `limits` 是逐对象的局部范围约束，同时覆盖 2D 与 3D 中的位置、旋转与缩放，在场景构建与过场动画摆放后生效。

### 拉伸轨道（3D）

`kind: stretch` 轨道将 3D 场景对象的局部轴指向移动目标对象或世界坐标点，并按距离缩放该轴，同时在垂直轴上保持体积：连接两个运动部件的活塞杆或液压臂、绳索或激光束、随盖子开合压缩的弹簧，或卡通挤压拉伸肢体。对象的原点是固定端；将可见几何体沿 `axis` 偏移放置（例如在枢轴下放一个 `y: 0.5` 的单位立方体子对象），即可让对象从原点精确拉伸到目标。

```yaml
- id: piston
  kind: stretch
  object: rod_pivot           # 场景对象 ID（其原点为固定端）
  axis: y                     # 可选局部轴：x、y（默认）、z、-x、-y 或 -z
  volume: xz                  # 可选：xz（默认）、x、z 或 none
  # restLength: 1.0           # 可选正静止长度；默认在创建播放器时取对象到首个片段目标的距离
  clips:
    - id: follow
      start: 0s
      duration: 2s
      target: crank_pin       # 场景对象 ID，或者
      # targetPos: [x, y, z]  # 世界坐标点
      bulge: 1                # 可选体积变化指数，默认 1
      easeIn: 200ms           # 可选混合，与 ik 片段相同
      easeOut: 200ms
```

- 每一帧都在 `object` 父对象的空间中求解（因此父对象带旋转和非均匀缩放时，绘制出的远端仍会准确落到目标上）：先用最短摆动旋转把 `object` 的局部 `axis` 转向目标方向（保留绕 `axis` 的扭转），再把 `axis` 方向的缩放设为 `rest * (d / restLength)`，其中 `d` 为父空间中的当前距离，`rest` 为 `NewTimelinePlayer` 时 `object` 沿 `axis` 的缩放。
- 记拉伸比 `ratio = d / restLength`：`volume: xz`（默认）将与 `axis` 垂直的两条轴都乘以 `(1 / ratio)^(bulge / 2)`；`volume: x` 将第一条垂直轴（`y`/`-y`/`z`/`-z` 对应 X，`x`/`-x` 对应 Y）乘以 `(1 / ratio)^bulge`；`volume: z` 将第二条垂直轴（`y`/`-y`/`x`/`-x` 对应 Z，`z`/`-z` 对应 Y）乘以 `(1 / ratio)^bulge`；`volume: none` 不改动垂直轴。距离为零或 `restLength` 为零时，保持前面轨道留下的姿态。
- 省略 `restLength` 时，`NewTimelinePlayer` 会在父空间中捕获 `object` 原点到轨道第一个片段目标的初始距离，因此以任意顺序 `Seek(t)` 都与逐步推进得到相同姿态。显式给出的 `restLength` 必须有限且大于 0。
- 求解只写入 `object` 的局部旋转与缩放（同时写到其 `scene3d.Node` 与场景对象上），按 `easeIn`、`easeOut` 与 `easing` 混合到前面轨道留下的姿态上（旋转球面插值、缩放线性插值）；不接受 `hold`。每一帧开始时，在前面轨道运行之前，`object` 的局部旋转与缩放都会重置为 `NewTimelinePlayer` 时的值；片段之外保持前面轨道给出的姿态，`Reset` 还原其在场景文件中的旋转与缩放。
- 多条 `stretch` 轨道按文件顺序在 actor、animation、activation、`driver`、`parent`、`copy` 与 `aim` 轨道之后、`ik`、`splineik`、`spring` 与相机轨道之前求解，因此以拉伸对象的子对象为目标的相机、`spring` 链或 `ik` 链条在同一帧就能看到拉伸后的姿态。
- `stretch` 轨道只用于 3D。`Parse` 拒绝缺少或空白的 `object`、轨道级 `target`、未知的 `axis` 或 `volume`、非有限或非正的 `restLength`、其他轨道类型上的 `object`/`axis`/`volume`/`restLength`、没有恰好一个 `target` 或 `targetPos` 的片段、非有限的 `targetPos` 或 `bulge`、其他轨道类型上的 `bulge`、片段上的 `hold` 或其他轨道字段、与 2D 动作混用，以及同一过场动画中兼作 `ik` 轨道受控关节（`upper`、`lower` 或非末端 `chain` 条目）的 `object`。`NewTimelinePlayer` 与 `game check` 拒绝 2D 或低于 v4 的场景、场景中不存在的 `object` 或片段 `target`，以及指向 `object` 自身或其子孙对象的片段 `target`。

### 信号标记、激活、动画片段、控制与自定义轨道

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 6s
skippable: true
tracks:
  - id: signals
    kind: signal
    markers:
      - at: 1.5s
        name: gate_open
        args:
          gate: north
          loud: true
        onSkip: fire
  - id: door_vis
    kind: activation
    target: door
    clips:
      - start: 1.5s
        duration: 4.5s
  - id: knight_wave
    kind: animation
    target: knight
    clips:
      - start: 2s
        duration: 2.5s
        animation: anims/knight_wave.anim.yaml
        easeIn: 250ms
        easeOut: 250ms
        hold: false
  - id: fx
    kind: control
    target: door
    clips:
      - start: 1.5s
        duration: 2s
        particles: particles/sparks.particles.yaml
      - start: 3.5s
        duration: 2.5s
        cutscene: cutscenes/door_reveal.cutscene.yaml
```

- **信号轨道（`kind: signal`）**：`Update` 跨过每个标记时按全局时间顺序触发一次 `TimelineTarget.OnSignal(name, args)`；`Seek` 不会触发信号。玩家跳过过场动画（`TimelinePlayer.Skip` 或 `Player.Skip`）时，尚未触发且设置了 `onSkip: fire` 的标记（包含嵌套过场动画中的标记）会按时间顺序补发，确保世界状态变更依然生效；`Stop` 不会触发它们。
- **激活轨道（`kind: activation`）**：目标对象仅在播放时间位于片段内时可见，调用 `Reset` 会恢复初始透明度。在 3D 场景中，该轨道同时设置目标的 `scene3d.Node.Visible`，`Reset` 恢复节点的初始可见性。可通过 `TimelineTarget.OnActivation(target, active)` 或 `tl.ObjectActive(target)` 同步非精灵节点的可见性。
- **动画轨道（`kind: animation`）**：播放由 `TimelineTarget.LoadAnimation` 或 `TimelineTarget.FS` 加载的 `resource.Animation`。资源时间为 `clipOffset + local * speed`，其中 `speed` 默认为 1，`clipOffset` 默认为 0。设置 `loop: true` 或资源自身设置 `loop: true` 时，映射时间会循环，否则限制在资源长度内。`easeIn` / `easeOut` 权重使用片段局部时间。`blend: replace` 是默认值，`blend: add` 将数值作为当前姿态的偏移，缩放使用 `current * (1 + weight * (value - 1))`。数值灯光通道 `light.intensity`、`light.range`、`light.innerCone`、`light.outerCone` 与 `morph.<target>` 权重同样可以叠加，所有片段应用完后灯光仍按灯光类型保持有效。帧、颜色（包括 `light.color`）、翻转和布尔轨道会被 additive 片段拒绝，错误指向片段的 `blend`。支持采样数值 `keys`、离散 `frames`（`sprite.frame`）和 RGBA `colors`，颜色（`tint`、`FieldColor` 组件、`light.color`、`material.baseColor` 与 `material.emissive`）在线性光空间中混合。除非设置 `hold: true`，片段结束后自动恢复对象原值（包括 `tint`、变形权重与 3D 部件材质）。3D 场景中，`tint` 轨道写入 `ObjectDoc.Tint`，`scenemodel.Renderer` 在下一次 `PrepareScene` 时把它乘进该对象所绘制部件的基础色（见 [scenemodel](scenemodel.md)）。在 3D 场景（`TimelineTarget.Scene3D`）中，变换属性同时驱动目标的 `scene3d.Node`（通过 `Scene3DTarget.Node` 或 `Built.Node` 解析，涵盖 `Built.Objects` 以及 `<objectID>/<nodeName>` / `<objectID>/#<nodeIndex>` 形式的 glTF 模型节点路径）：`x`、`y`、`posZ` 设置其局部位置，`scaleX`、`scaleY`、`scaleZ` 设置其局部缩放，`rotX`、`rotY`、`rotZ`（弧度）按 `Rz * Ry * Rx` 由对象的旋转字段重建其局部旋转，因此没有片段驱动的轴保持场景中的值。在带 3D 相机的对象上，`camera.fov`（角度，仅透视）、`camera.orthoHeight`（仅正交）、`camera.near` 与 `camera.far` 同时写入 `ObjectDoc.Camera` 与构建后的 `scenemodel.Camera.Doc`，因此 `SceneCamera`、`useCamera` 以及时间轴从场景当前相机（而非 `GameplayCamera`）出发时的 `Camera3D` 都能看到关键帧镜头。采样值会被限制在有效投影范围内（`far` 始终大于 `near`），除非设置 `hold: true`，片段结束后恢复；它们在相机轨道之前应用，相机轨道片段的 `fov` 会在该片段的姿态中覆盖它们。在 additive 片段（`blend: add`）中，关键帧是叠加到镜头上的偏移量，只需为有限数，相加结果按同样方式限制。`NewTimelinePlayer` 拒绝此类对象上的其他 `camera.*` 属性、投影不支持的属性以及超出范围的关键帧；没有 3D 相机的对象对名为 `camera` 的组件映射保持通用组件行为。在带有 `light` 的对象上，`light.intensity`、`light.range`、`light.innerCone` 和 `light.outerCone`（单位为度）以及颜色轨道 `light.color` 会同时驱动对象的 `sceneformat.LightDoc` 和（在 3D 场景中）渲染器读取的 `scenemodel.Light.Doc`；数值按灯光类型保持有效，颜色在线性光空间中混合，场景中的灯光值与变换一样会被恢复（见 [formats](formats.md) 的动画部分）。在带有变形目标 `model` 的对象上，`morph.<targetName>`（支持十进制索引回退 `morph.<index>`）会在 `Seek` 与 `Update` 期间通过 `scenemodel.Drawable.SetMorphWeights` 驱动该对象下所有包含该目标的可绘制节点，并在片段结束或 `Reset` 时恢复场景中作者设定的权重；`morph.` 前缀已保留（不再落入组件字段路径），若目标名称不存在或与名为 `morph` 的组件冲突，`NewTimelinePlayer` 会返回 `TimelineFieldError`。场景文档中没有对应对象的节点以其局部变换作为初始值。在包含构建几何体（`scenemodel.Built.Drawables`）的 3D 对象上，`material.baseColor`（`colors`）、`material.opacity`（`0` 到 `1`）、`material.metallic`（`0` 到 `1`）、`material.roughness`（`0` 到 `1`）、`material.emissive`（`colors`）、`material.emissiveStrength`（`>= 0`）、`material.uvOffsetX`、`material.uvOffsetY`、`material.uvScaleX`、`material.uvScaleY`（`UVTransform` 的偏移与缩放）、`material.uvRotation`（弧度）以及 `alpha`（`0` 到 `1`）会驱动属于该对象的每个 `scenemodel.Part.Material`（包括带光照贴图的部件）以及各较粗 LOD 级别自带的材质（`PartLOD.Material`），且不会影响共享同一材质文件的其他对象；不透明度、`alpha` 与 `material.baseColor` 的透明通道会乘到 `BaseColor.W` 上，有效透明度低于 `1` 时将不透明部件切换为 `render3d.AlphaBlend`，恢复时回到原有的 `AlphaMode` 与材质数值。在 additive 片段中，数值材质关键帧是偏移量，只需为有限数，相加结果按同样的范围限制。在 2D 场景中，或目标是没有构建部件的 3D 对象（如相机或灯光）时，`NewTimelinePlayer` 会拒绝 `material.*` 轨道，错误指向片段的 `animation`。组件字段只修改 `sceneformat.ObjectDoc`。
  - `gltfClip:`（与 `animation:` 互斥）改为播放目标场景文件 glTF 模型自带的命名动画片段。轨道目标必须是 `Scene3DTarget.Built` 中的 `model:` 对象（`Built.Models[target]`）。`clipOffset`、`speed` 与 `loop` 的含义与资源动画相同：每次 `Update` 与 `Seek` 都会纯粹按 `clipOffset + (at - start) * speed` 采样 glTF 片段，`loop: true` 时在 glTF 片段时长内循环，否则钳制到边界。按缓入/缓出权重从每个受影响 glTF 节点的初始姿态混合（多条重叠轨道按权重混合），并在没有活跃片段时恢复节点的初始姿态（除非 `hold: true` 保持最终姿态）。`gltfClip:` 片段不接受 `blend: add`。缺少 `Scene3DTarget.Built`、目标不是模型对象或片段名不存在时，`NewTimelinePlayer` 会返回字段路径为 `tracks[i].clips[j].gltfClip` 的错误，且未知片段名错误会列出模型中可用的动画名。 内嵌形态权重驱动对应的绘制对象。重叠轨道的总权重超过 1 时按比例归一化，不足 1 的部分来自资源形态轨道或绘制对象的初始权重。重置时恢复初始权重。
  - `gltfSource:` 从另一个 glTF 或 GLB 文件播放 `gltfClip`，例如在另一套骨架上制作、只含动画的片段包，并用 `anim3d.Retarget` 重定向到目标模型所有蒙皮的关节上，因此绑定在同一组关节上的身体与服装会一起运动；源片段通过 `Player` 采样，STEP 关键帧会保持到下一个关键帧，CUBICSPLINE 曲线按每秒 60 次采样跟随。它需要 `sourceBoneMap:` 和 `boneMap:`，分别是源文件骨架与目标模型的人形骨骼映射，所有路径都相对于 `TimelineTarget.FS`。`NewTimelinePlayer` 只加载并重定向一次，出错时指向出问题的字段（`gltfSource`、`gltfClip`、`sourceBoneMap`、`boneMap`）；`game check` 报告同样的问题及其行号，`refs` 移动文件时会一并更新引用。
- **控制轨道（`kind: control`）**：按时间同步播放嵌套的时间轴过场动画（`cutscene:`）、确定性 2D 粒子定义（`particles:`），或在 3D 时间轴中播放版本 1 的 3D 粒子发射器定义（`particles3d:`），均完整支持 `Seek` 拖动。嵌套过场动画在静态检查与运行时均禁止循环引用并限制最大深度为 `cutscene.MaxNestingDepth`。Seek 到嵌套片段之前会恢复初始姿态，Seek 到片段之后会先计算最终姿态再停止，因此拖动结果与逐步播放一致。2D 粒子片段可调用 `tl.DrawParticles(d)` 或 `tl.ActiveParticleEmitters()` 渲染；它会在解析 `frameNames` 与 `flipbook.frameNames` 之前绑定目标的图集，在激活后先触发 `TimelineTarget.OnControlParticles` 再步进（若回调绑定了新的图集会自动重新解析帧），按目标的世界变换（`BuiltObject.World` 或组合后的 `ObjectDoc` 父链）设置发射器的世界位置与旋转，并按 60 Hz 固定整步增量推进，非 60 Hz 更新不会从零重放（仅在激活或向后 `Seek` 时重置重放）。`particles3d:` 片段通过 `TimelineTarget.LoadParticles3D` 或 `TimelineTarget.FS` 加载（并通过 `TimelineTarget.OnControlParticles3D` 接收进入/离开回调）；无论定义中是否写了 `simulation: gpu`，播放器都始终在 CPU 上运行 `particles.Emitter3D`（`gpu` 定义设置了 `fallbackMaxParticles` 时以它代替 `maxParticles`），同样按 60 Hz 固定整步增量推进以保证 `Seek` 逐字节确定性回放（种子 `0` 自动变为 `1`）。可选的 `target` 与 `offset: [x, y, z]` 在目标节点的局部空间中与 `WorldTransform()` 组合（无目标时 `offset` 处于世界空间）；`particles3d` 片段拒绝 `offsetX`/`offsetY`，`cutscene` 与 2D `particles` 片段拒绝 `offset`。将 `tl.ActiveParticleEmitters3D()`（含活跃的嵌套过场动画）传给 `scenemodel.Renderer.SetParticles3D(...)`，随后调用 `PrepareScene` / `RecordScene`（或 `Draw` / `CaptureFrame`），即可在透明几何之后开启深度测试（不写深度，并与场景内置发射器一起按由远到近的深度顺序提交）完成绘制，并计入 `RenderStats`。
- **游戏注册轨道（`cutscene.RegisterTrackKind`）**：注册带命名空间的自定义轨道（如 `"mygame.lights"`），其 `TrackKindSpec.New(ctx)` 工厂会在 `Parse`/`Validate` 阶段校验 `ctx.Clip.Custom`，并返回实现 `TrackEvaluator`（`Evaluate(t, weight)`，可选 `TrackResetter`）的求值器。加载包含未注册命名空间轨道的文件时，会明确报错并指出缺失的轨道类型与命名空间。

```go
err := cutscene.RegisterTrackKind(cutscene.TrackKindSpec{
	Kind:  "mygame.lights",
	Label: "Lights",
	New: func(ctx cutscene.TrackClipContext) (cutscene.TrackEvaluator, error) {
		intensity, _ := ctx.Clip.Custom["intensity"].(float64)
		return cutscene.TrackEvaluatorFunc(func(t time.Duration, weight float64) {
			setStageLight(intensity * weight)
		}), nil
	},
})
```

## 播放时间轴过场动画

`NewTimelinePlayer(c, target)` 在 `gameloop.Loop` 的固定步长上针对 2D `*sceneformat.BuiltScene` / `*sceneformat.SceneDoc` 或 3D `*cutscene.Scene3DTarget`（`scenemodel.Built`、`scenemodel.Renderer`、自定义 `scene3d.Node` 查找、`anim3d.StateMachine` / `anim3d.Graph` 以及用于 `blendOut` 的 `GameplayCamera`）确定性地运行时间轴过场动画，通过 `*l10n.Catalog` 解析对白行 ID，并触发音效与音乐提示：

`NewTimelinePlayer` 的每一种拒绝都带有出错字段的路径，例如 `tracks[i].target`、嵌套过场动画的 `tracks[i].clips[j].cutscene`、`tracks[i].kind`、ik 链的 `tracks[i].upper`，或自定义轨道工厂的 `tracks[i].clips[j].custom.<field>`。可使用 `errors.As` 配合 `*cutscene.TimelineFieldError` 或 `*loaderr.Error` 获取路径，无需解析错误消息；`errors.Is` 仍能识别底层原因，例如嵌套文件缺失时的 `fs.ErrNotExist`。

```go
tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
	Scene:        builtScene,
	Catalog:      catalog,
	Locale:       "zh",
	Mixer:        mixer,
	OnActorState: func(actorID, state string) { setAnim(actorID, state) },
	OnSound:      func(clip cutscene.Clip, group string, vol float32) { playSFX(clip.Source, group, vol) },
	OnDone:       func(r cutscene.Result) { resumeGameplay() },
})
if err != nil {
	return err
}
tl.Play()

// 在 gameloop.Loop.Update 中：
tl.Update(dt)
```

在 3D 场景中传入 `TimelineTarget.Scene3D`，并通过 `tl.Camera3D()`（或经由 `Player` 播放时的 `player.Camera3D()`）读取计算后的 3D 相机：

```go
tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
	Scene3D: &cutscene.Scene3DTarget{
		Built:          built3D,
		Renderer:       renderer3D,
		Aspect:         aspect,
		StateMachine:   func(id string) *anim3d.StateMachine { return machines[id] },
		GameplayCamera: func() scene3d.Camera { return gameplayCam },
	},
})
if err != nil {
	return err
}
tl.Play()
if cam, ok := tl.Camera3D(); ok {
	_, _ = renderer3D.Prepare(&cam, lights)
}
```

`tl.Seek(at)` 可直接拖动到 `[0, Length]` 内任意时间点，纯粹计算角色、相机（含 `blendOut`）和对白状态而不触发音效、音乐或结束回调，结果与按步 `Update` 完全一致。`tl.Skip()` 将角色和相机确定性地推进到 `Length` 处的最终姿态（完成 `blendOut`），同时在 `Result.Position` 中报告玩家跳过时的播放位置。`tl.Reset()` 回到 0 时刻并恢复角色变换、动画状态与相机的初始姿态。

`move3d` 片段写入 3D 角色的位置、旋转和缩放。路径片段默认 `orient: yaw`，在角色当前旋转的基础上绕 +Y 转动，因此保留已写入的俯仰和翻滚。`orient: level` 让局部 -Z 对齐完整的 3D 路径切线并使用世界向上，`orient: tangent` 跟随路径的旋转最小框架和点的倾斜角。这些定向模式会替代片段上的偏航和旋转字段。`toRot` 则为完整旋转设置关键帧：从 `fromRot`（或角色当前旋转）做球面插值，之后未设置旋转的片段会保持该旋转。`toScale` 从 `fromScale`（或当前缩放）按轴插值。每个片段都从同一轨道上前一个片段结束时的姿态开始，因此拖动到某一时刻与按步推进得到的变换相同。目标为场景文档时，`rotY` 写入偏航，`rotX` 与 `rotZ` 保持原值；设置了旋转或缩放关键帧时则写入 `rotX`/`rotY`/`rotZ` 或 `scaleX`/`scaleY`/`scaleZ`，使 `sceneformat.ObjectLocalTransform3D` 得到相同的变换。

当 `StateMachine` 或 `Graph` 解析到角色时，3D `state` 片段以及 `move3d` 片段的 `state` 会切换该角色的 `anim3d.StateMachine`，或其 `anim3d.Graph` 中含有该状态的层。`NewTimelinePlayer` 会拒绝状态机或动画图中未定义的状态；对于两者都解析不到的角色，除非由 `OnActorState` 播放，也会拒绝其状态，因此片段不会悄无声息地什么都不做。`scenemodel` 不会为场景文件中的模型构建状态机，请改用 `animation` 轨道播放其 glTF 片段。

如需复用与视频过场动画一致的跳过键、点按跳过、返回拦截、`CanSkip()`、响应式 `Dialogue()` 与场景间切换（`TimelineScene`），通过 `Player` 播放：

```go
_, err := player.PlayTimeline(c, cutscene.TimelineTarget{Scene: builtScene, Catalog: catalog}, func(r cutscene.Result) {
	resumeGameplay()
})
// 在 gameloop.Loop.Update 中：
player.Step(dt)
```

与视频过场动画不同，`PlayTimeline` 保持 `Options.Loop` 和 `Options.Mixer` 运行，使场景继续绘制并播放过场音频，同时由 `Player.View()` 接收跳过输入。

## `game check` 与 `tooling/refs` 检查

`game check`（`tooling/assetcheck` 包）会检查项目中的每个 `*.cutscene.yaml` / `*.cutscene.yml` 文件：

- 解析并校验过场动画格式。
- 校验 `scene`（如有）及每个项目相对路径的视频、音频、动画、嵌套过场动画与粒子文件是否存在且解析合法。
- 校验每个角色、相机、激活、动画、控制与自定义轨道的 `target`（以及 `dolly` / `move3d` 的 `path`）是否存在于引用场景（含继承和实例化的场景）中，且 `useCamera` 指向 3D 相机对象或按准确 ID 指向的模型相机（若 `body/#0` 这类节点路径指向的相机 ID 实为 `body/ShotCam`，会报告并给出应使用的 ID）、`dolly` / `move3d` 的 `path` 指向 `Path3D` 对象。
- 拒绝在 3D 场景中使用 2D 专属动作（`hold`、`pan`、`follow`、`walk`、`drop`、`patrol`），以及在 2D 或版本低于 4 的场景中使用 3D 专属动作（`shot`、`move`、`orbit`、`dolly`、`useCamera`、`shake`、`move3d`），并在报错中指明片段。
- 校验 `ik` 轨道所用的场景是版本 4+ 的 3D 场景，其 `upper`、`lower`、`end` 与片段 `target` 对象都存在，每个关节都是前一个的直接子对象，且没有片段 `target` 属于该链条或位于其下方。
- 校验 `splineik` 轨道所用的场景是版本 4+ 的 3D 场景，其 `chain` 对象都存在，每个都是前一个的直接子对象，除末端外每个关节的各轴缩放相同，且每个片段的 `path` 都是 `Path3D` 对象。
- 校验 `copy` 轨道所用的场景是版本 4+ 的 3D 场景，其轨道 `target` 与每个片段的 `target` 都存在，且没有片段的 `target` 是受约束对象自身或其子孙对象。
- 校验 `parent` 轨道所用的场景是版本 4+ 的 3D 场景，其 `target` 与每个片段的 `parent` 都存在，且没有任何片段形成父子循环（包括与场景层级或同时生效的多条 `parent` 轨道构成的环）。
- 校验 `spring` 轨道所用的场景是版本 4+ 的 3D 场景，其 `root`、`tip` 与每个碰撞体的 `object` 都存在，`tip` 位于 `root` 下方，从 `root` 到 `tip` 前一个关节的每个关节各轴缩放相同，且没有碰撞体对象属于该链条。
- 校验 `simulation` 轨道所用的场景是版本 4+ 的 3D 场景，并在场景中没有任何 `body3d` 对象时发出警告。
- 校验 `ragdoll` 轨道所用的场景是版本 4+ 的 3D 场景，且其 `target` 存在并挂载 `ragdoll3d` 组件（场景检查同时按文件、行号与列号校验 `ragdoll3d` / `ragdollBone3d` 字段、物理碰撞层名称、骨骼均匀缩放以及 `ragdollBone3d` 层级归属）。
- 检测嵌套过场动画的递归循环引用及超过 `cutscene.MaxNestingDepth` 的嵌套深度。
- 校验每个对白片段的 `line` ID 是否存在于项目的 YAML 本地化字符串表（`l10n.ParseYAML`）中，缺失时报告精确的文件与行号。

`tooling/refs`（`game mv` 与 `game index`）会跟踪 `*.cutscene.yaml` 中的 `scene`、项目相对路径的视频 `source`、时间轴音频 `source`、动画 `animation`、嵌套 `cutscene` 与粒子 `particles` 路径，在移动资源时原地重写过场动画中的路径引用。它还会在 `Project.CutsceneObjects` 中列出过场动画提到的每个场景对象 ID（轨道与片段的 `target`、片段的 `path`，`ik` 轨道的 `upper`、`lower`、`end` 与每个 `limits` 项的 `joint`，`splineik` 轨道的 `chain`，`spring` 轨道的 `root`、`tip` 与每个碰撞体的 `object`，以及 `parent` 片段的 `parent`），附带文件、行号与列号。

## 播放视频过场动画

为游戏创建一个 `Player`，把它的 `View` 挂在游戏视图之上，作为承载画布的那个视图的最后一个子节点：

```go
loop := &gameloop.Loop{Update: update, Draw: draw}
loop.Run(cx)
mixer := sound.NewMixer(cx, "sound")
player := cutscene.NewPlayer(cx, cutscene.Options{Loop: loop, Mixer: mixer})

return core.View{Class: "flex-1", Children: []core.Node{
	core.Canvas{Class: "flex-1" /* ... */},
	player.View(),
}}
```

没有过场动画播放时 `View` 什么也不显示。`player.Play(c, done)` 播放一段，可以在游戏的 `Update` 中调用，也可以在引擎 goroutine 上的任何地方调用：

```go
if bossDoorOpened {
	player.Play(bossIntro, func(r cutscene.Result) {
		startBossFight()
	})
}
```

播放期间：

- `Options.Loop` 被暂停（`Loop.SetPaused`），`Update` 停止，`Draw` 仍在视频下方继续运行。过场动画结束时循环恢复到原来的状态，游戏自己暂停过的循环仍保持暂停。
- `Options.Mixer` 被挂起（`Mixer.Suspend`，见 [sound](sound.md)）：音效停止，音乐暂停，之后从暂停处继续。
- 屏幕保持常亮；应用进入后台时视频暂停，回到前台后继续播放。

`done` 收到一个 `Result`：结束原因 `Reason`（`Finished`、`Skipped`、`Stopped` 或 `Failed`），平台最后一次报告的播放位置 `Position`，以及 `Failed` 时放在 `Err` 中的平台 `*core.MediaError`。`done` 运行时循环和混音器都已恢复，因此可以在其中切换场景或播放下一段过场动画。对于缺少 source、fit 未知或 `skipAfter` 为负的过场动画，`Play` 返回错误且不播放任何东西；在一段过场动画播放时再播放另一段，会先停止前一段，并以 `Stopped` 通知它的 `done`。如果那个 `done` 自己又播放了一段过场动画，就改为播放那一段，`Play` 返回 `cutscene.ErrReplaced`，不播放任何东西，也不会调用传给它的 `done`。`Stop` 结束正在播放的那段，无论能否跳过。销毁 player 所在的作用域会停止过场动画但不调用 `done`，循环和混音器依然会恢复。

## 场景之间

`player.Scene(c, done)` 把一段过场动画做成独立的[场景](scene.md)：场景进入时开始播放，由 `done` 切换到下一个场景。

```go
intro, err := player.Scene(c, func(cutscene.Result) {
	scenes.Switch(level1, scene.Crossfade(500*time.Millisecond))
})
if err != nil {
	return err
}
scenes.Switch(intro, nil)
```

如果过场动画结束前通过其他方式离开了这个场景，过场动画会停止，但不调用 `done`。带过渡效果从一个过场动画场景切换到同一 player 的另一个过场动画场景时也是如此，尽管新场景会在旧场景退出之前进入。

## 跳过

`skippable` 的过场动画播放到 `skipAfter` 之后，以下操作会跳过它：

- 点按视频；
- 跳过键，默认为 `Enter` 或 `Space`，可用 `Options.SkipKeys` 指定其他键（空切片表示不用按键）；
- 返回：`Escape`、返回键或返回手势，以及浏览器的后退；
- `player.Skip()`，供自己读取输入的游戏调用。

只要有过场动画在播放，返回操作都会被接管，避免游戏在视频下方被导航离开；对不能跳过的过场动画，返回不起作用。`player.CanSkip()` 报告当前能否跳过；在视图中读取时会随之更新，游戏可以借此在视频上方显示自己的跳过提示：

```go
core.Show{When: player.CanSkip, Then: func(*core.Scope) core.Node {
	return core.Text{Class: "absolute bottom-6 right-6 text-white", Content: "跳过 ›"}
}}
```

当平台自行暂停视频时（例如来电或拔出耳机），点按或跳过键会让视频继续播放，而不是跳过它。在此之前视频保持暂停，窗口失去或重新获得焦点时也一样；只有从后台返回时才会自动继续播放。

## 音频路由

视频由平台的播放器解码并播放声音，声音不经过游戏的混音器：

- 视频的音量为混音器主音量乘以过场动画 `group` 的音量，并会随设置菜单的调整实时变化；音量为 0 时视频静音。
- 混音器的总线效果（`EffectChain`）以及其他处理采样的功能都不作用于视频。
- 游戏绘制的任何内容都无法插在视频画面和屏幕之间；只有挂在 `player.View()` 之上的 NSGo 视图能显示在视频上方。

要把解码后的帧绘制进游戏、让声音进入混音器，需要 NSGo 提供目前还没有的帧解码 API。

## 使用 nsgotest 测试

`nsgotest` 会模拟平台播放器的报告：`app.Play` 加载视频，`app.Progress` 把视频播放到某个位置（到达时长时即播放结束），`app.PauseVideo` 和 `app.PlayVideo` 模拟平台暂停和继续播放，`app.Report` 发送 `EventError`。视频的测试 ID 为 `cutscene`，或 `Options.TestID`。

```go
app.Play("id:cutscene", core.VideoInfo{Duration: 3 * time.Second})
app.Progress("id:cutscene", 3*time.Second, 3*time.Second) // done 收到 Finished
```

## 将 3D 时间轴过场动画导出为 GLB

`cutscene.SampleGLTFAnimation(player, built, fps)` 按固定帧率（`fps` 取值 `1..240`）对 3D `TimelinePlayer` 采样，返回 `scenemodel.GLBAnimation`，`scenemodel.ExportGLB` 通过 `ExportOptions.Animations` 将其连同场景的蒙皮与纹理嵌入确定性 `.glb` 文件：

```go
anim, err := cutscene.SampleGLTFAnimation(tl, built3D, 30)
if err != nil {
	return err
}
var buf bytes.Buffer
err = scenemodel.ExportGLB(built3D, &buf, scenemodel.ExportOptions{
	Animations: []scenemodel.GLBAnimation{anim},
	Cameras:    true,
})
```

- **固定帧率 LINEAR 采样模型**：`SampleGLTFAnimation` 对 `k = 0..ceil(Length*fps)` 依次将播放器 `Seek` 到 `k/fps`（最后一帧钳制到 `Length`），并写出一条共用的 `float32` 关键帧时间轨道。由于直接采样 `TimelinePlayer.Seek`，任何驱动 `scene3d.Node.Local` 的轨道——`move3d` 角色片段、3D `animation` 轨道（`x`/`y`/`posZ`/`rotX..Z`/`scaleX..Z`）、`aim`、`ik` 与 `splineik` 轨道以及嵌套的 `control` 过场动画——都能无需针对轨道类型编写专用逻辑而确定性导出。
- **逐节点 TRS 通道**：对 `Built.Layers` 下所有在过场动画中局部变换发生变化的节点，仅为发生变化的路径写出 `LINEAR` 通道（`VEC3` 的 `translation`、单位四元数 `VEC4` 的 `rotation`、`VEC3` 的 `scale`）。相邻旋转关键帧点积为负时自动翻转符号，确保 `LINEAR` 球面插值跨越四元数双覆盖时始终沿最短弧过渡；未发生变化的节点不写出通道。
- **变形权重**：对每个在过场动画中 `Drawable.MorphWeights` 发生变化的绘制对象（例如通过 `morph.<目标>` 动画轨道），在其节点上写出一条保存采样权重的 `weights` 通道，`ExportGLB` 会把它与网格的变形目标一起写出。
- **相机片段（`cutscene_camera`）**：当过场动画包含相机片段时，每次采样求值得到的 `TimelinePlayer.Camera3D()` 姿态会导出为一个名为 `cutscene_camera` 的附加根节点，挂载透视或正交 glTF 相机（与 `scene3d.Camera` 一致朝向 `-Z`），并附带 `translation` 和 `rotation` 通道。
- **无损采样**：采样结束后会调用 `TimelinePlayer.Reset()`，并将 `Built` 中所有节点的 `Local` 变换恢复为采样前的值。
- **不导出的轨道与属性**：glTF 节点通道只承载平移、旋转、缩放与变形权重，因此以下内容不会导出到动画中：`animation` 与 `driver` 轨道上的 `material.*`、`alpha`、`light.*`、`camera.*` 镜头键以及其他组件属性；激活/可见性（`kind: activation`）；动态相机 FOV 或投影；角色片段播放的 `anim3d` 状态；对白、音效与音乐轨道；以及粒子与自定义 `control` 片段。`GLBAnimation.Skipped` 以 `animation_channel` 条目列出每条被丢弃的轨道（包括嵌套过场动画中的轨道），每个对象与属性或轨道类型各一条，`ExportGLB` 会把它们加入 `ExportReport.Skipped`，工具因此可以提示导出的剪辑与过场动画不同。
- **信号标记作为剪辑事件**：`signal` 轨道（包括嵌套过场动画中的）的标记会成为 `GLBAnimation.Events`，时间为距过场动画开始的秒数，`args` 作为事件的 `data`，`ExportGLB` 把它们写入动画的 `extras.nsgo_events`，因此对导出的 GLB 调用 `anim3d.ClipFromGLTF` 会在相同时间触发相同事件。嵌套过场动画中晚于其片段结束的标记永远不会触发，因此不导出；`id` 与 `onSkip` 不会导出。
- **命令行**：可运行 `go tool game export glb <scene.yaml> --cutscene <file.cutscene.yaml> --fps 30 -o <out.glb>` 直接将场景与采样后的时间轴过场动画写入 `.glb`（见[命令行](cli.md#export)）。

## 对话字幕

`cutscene.NewCaptionBridge(player, captions)` 把时间线当前的对话行同步到 `a11y.CaptionTrack`，过场对话因此会在 `CaptionsView` 中套用玩家的字幕设置。在每次固定步长更新中，于 `Player.Step` 之后调用它的 `Update`。每条对话只显示一次并带上说话人，在对话片段结束或被下一行替换时撤下字幕，因此字幕持续时间与片段一致，重播时会再次显示。视觉小说与分支对话也有对应的桥接器 `vn.NewCaptionBridge`（[vn](vn.md#对话字幕)）与 `a11y.NewDialogueCaptionBridge`（[dialogue](dialogue.md#对话字幕)）。

## 自动语音口型同步

`sound` 轨道或单个 `sound` 片段可设置可选的 `target` 指向场景对象。当 `TimelineTarget` 提供预计算的 `VisemeTracks`、`LoadVisemes` 回调或 `FS` 中可读的 WAV 音频时，`TimelinePlayer` 会在实时 `Update` 与确定性 `Seek` 中自动通过 [`scenemodel.LipSyncBinder`](scenemodel.md#口型变形绑定器)（或 `TimelineTarget.LipSync` 中显式绑定的实例及 `LipSyncOptions`）驱动 3D 变形目标，同时通过 `TimelineTarget.OnVisemes` 通知 2D 立绘或自定义骨骼绑定；当活动语音片段没有预计算曲线时，`TimelineTarget.VoiceAnalyzer` 会在 `Update` 期间输入实时口型权重。
