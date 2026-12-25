---
title: resource
description: 用 YAML 资源文件共享材质、曲线、渐变、主题等设置。
group: 核心概念
order: 27
---

`game/resource` 读写共享资源文件：多个场景和多处代码共用的数据各自保存在独立的 YAML 文件里，通过路径引用而不是重复书写。材质、曲线、渐变、动画片段、UI 主题、音频总线布局和物理材质都是资源文件。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/resource"
```

## 公共文件头

每个资源文件都是一个 YAML 文档，开头是相同的几个字段：

| 字段 | 说明 |
| --- | --- |
| `type` | 资源类型：`material`、`curve`、`gradient`、`animation`、`theme`、`busLayout`、`physicsMaterial`、`animgraph`、`sound`、`music`、`labelStyle`、`soundBlend`，或通过 `resource.RegisterKind` 注册的 `<插件>.<名称>` 插件类型（如 `dialoguekit.graph`）。 |
| `version` | 模式版本，必须为 `1`。 |
| `uid` | 可选的稳定 ID，文件改名或移动后保持不变，由 13 个字符组成，取自 `0`-`9` 和去掉 `i`、`l`、`o`、`u` 的 `a`-`z`。由 `go tool game index` 写入，见[稳定引用](project.md#稳定引用)。 |

其后是该类型自己的字段。`Parse` 先读取文件头，遇到未知类型或 `1` 以外的版本时直接给出相应的错误信息，然后把整个文档解码成对应的 Go 类型（`*resource.Material`、`*resource.Curve` 等），并拒绝未知字段、多余的 YAML 文档和越界的值。`Encode` 先写文件头，其余字段按固定顺序写出，省略取默认值的字段，因此它写出的文件读回后再编码得到的字节完全相同，diff 里只会出现真正改动的部分。

文件名不受限制；采用 `<名称>.<类型>.yaml` 的形式（例如 `stone.material.yaml`）能让目录保持清晰。

## 类型

### material

描述表面如何绘制。2D 精灵使用 `opacity` 和 `blend`；3D 渲染器还会读取 PBR 字段。

```yaml
type: material
version: 1
name: Stone
baseColor: '#8a8f99'
texture: textures/stone.png
opacity: 0.75
blend: multiply
roughness: 0.9
```

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `name` | | 可选的显示名称。 |
| `baseColor` | 白色 | CSS 颜色。 |
| `texture` | | 从项目根目录起、以斜杠分隔的图片路径。 |
| `procedural` | | 按规格生成、而不是从图片读取的基础色纹理（见[程序化纹理](#程序化纹理)）。不能与 `texture` 或 `shader` 同时设置。 |
| `opacity` | `1` | 与使用该材质绘制的内容的 alpha 相乘，取值 `0` 到 `1`。 |
| `blend` | `sourceOver` | 驼峰形式的画布合成操作，例如 `multiply`、`screen` 或 `lighter`（见 `resource.BlendModes`）。在 3D 中，`scenemodel` 在透明通道中绘制 `lighter`（加法）、`multiply` 与 `screen`，其他模式按透明混合绘制（见 [scenemodel](scenemodel.md)）。 |
| `metallic` | `0` | PBR 金属度，取值 `0` 到 `1`。 |
| `clearcoat` | `0` | 清漆层强度（`KHR_materials_clearcoat`），取值 `0` 到 `1`；`0` 关闭清漆层。 |
| `clearcoatRoughness` | `0` | 清漆层的感知粗糙度，取值 `0` 到 `1`。 |
| `roughness` | `1` | PBR 粗糙度，取值 `0` 到 `1`。 |
| `transmission` | `0` | 透过表面的光的比例，取值 `0` 到 `1`（Blender Principled BSDF 的 *Transmission Weight*）。 |
| `ior` | `0` | 折射率；`0` 表示默认值 `1.5`，其他取值必须是不小于 `1` 的有限数（Blender Principled BSDF 的 *IOR*）。 |
| `sheen` | | 光泽层（`KHR_materials_sheen`），表现天鹅绒、羽毛和毛发在掠射角的柔光：`color`（CSS 颜色，默认白色）乘以 `strength`（`0` 到 `1`，默认 `1`），以及 `roughness`（`0` 到 `1`，默认 `0.5`；对应 Blender Principled BSDF 的 *Sheen Tint*、*Weight* 与 *Roughness*）。 |
| `subsurface` | | 在表面下散射的光，用于皮肤、蜡、水果和树叶：漫反射光中 `amount`（`0` 到 `1`）的部分经 `color`（CSS 颜色，默认白色）着色后返回。`radius`（场景单位，默认 `0`）是光传播的距离：`0` 为薄表面，把光透到另一侧（`KHR_materials_diffuse_transmission`）；大于 `0` 为实体，散射光越过受光面的边缘，表面越弯曲越过得越远（配合 `KHR_materials_volume`）。 |
| `bevel` | | [路径追踪渲染](render3d.md#路径追踪摄像机渲染)（`lightbake.RenderCamera`）中的圆角边缘：`radius`（场景单位，默认 `0`，即关闭）是着色法线从距对象边缘多远处开始转向相邻面，使锐利的边缘产生高光，而几何体与轮廓保持不变。`samples`（`1` 到 `128`，默认 `4`）是每个着色点的探测光线数。光栅化器忽略它。 |
| `ambientOcclusion` | | 路径追踪渲染中变暗的缝隙：`radius`（场景单位，默认 `0`，即关闭）是几何体在多近的距离内会遮蔽一个点，`strength`（`0` 到 `1`，默认 `1`）是完全被遮蔽的点有多少基础色换成 `color`（CSS 颜色，默认黑色；换用其他颜色可为缝隙蒙上污垢或苔藓）。`samples`（`1` 到 `128`，默认 `4`）是每个着色点的光线数。光栅化器忽略它。 |
| `emissive` | | 表面自发光的 CSS 颜色。 |
| `emissiveStrength` | `1` | 自发光倍率，乘到 `emissive` 与 `emissiveMap` 的输出上，取值 `0` 或以上，与 glTF 的 `KHR_materials_emissive_strength` 相同，使表面无需贴图即可亮于 `1` 并参与泛光（Blender Principled BSDF 的 *Emission Strength*）。 |
| `doubleSided`、`unlit` | `false` | 绘制背面；不受光照影响（在 `scenemodel` 中等价于 `shading: unlit`：以带纹理的基础色加自发光色绘制，保留雾效、曝光与色调映射，并仍按 `castShadow` 投射阴影）。 |

### curve

随时间变化的数值，例如缓动或粒子在生命周期内的大小。关键帧按 `time` 严格递增排列，`interp` 决定从当前关键帧到下一个关键帧的过渡方式：`linear`（默认）、`step`、`smooth`、`bezier`（由可选的 `[dt, dv]` `out` 手柄与下一关键帧的 `in` 手柄控制的三次贝塞尔曲线，要求时间单调），或具名缓动曲线（`sine`、`quad`、`cubic`、`quart`、`quint`、`expo`、`circ`、`back`、`bounce`、`elastic` 与 `_in`、`_out`、`_in_out` 组合，例如 `back_out` 或 `expo_out`）。`resource.Interps()` 返回全部支持的值，`Interp.Eval(t)` 在 `[0, 1]` 上求值，`EvalBezierSegment` 负责贝塞尔手柄求值。`resource.Interp` 是 `pkg/resource/interp` 中 `interp.Interp` 的别名，该包只依赖标准库，因此 `camera` 等运行时包可以直接使用具名缓动，而不必链接所有资源类型。

```yaml
type: curve
version: 1
name: Jump height
keys:
  - time: 0
    value: 0
    interp: smooth
  - time: 0.5
    value: 1
  - time: 1
    value: 0
```

`Curve.Eval(t)` 返回 `t` 处的值。可将 `extrapolate` 设为 `constant`（默认）、`linear`、`cycle`、`cycleOffset` 或 `pingPong`，让数值关键帧在范围外继续；`cycleOffset` 每次重复累加首尾差值，`pingPong` 交替改变方向。`extrapolateBefore` 与 `extrapolateAfter` 代替 `extrapolate` 单独设置一侧，因此曲线可以在第一个关键帧之前保持、在最后一个关键帧之后循环。`cyclesBefore` 与 `cyclesAfter` 让循环的一侧在重复指定次数后停止，并保持在最后一次重复结束处的值（`0` 表示无限重复）。`Curve.Extrapolation()` 返回每一侧实际生效的模式。数值动画轨道也支持这些字段，帧轨道和颜色轨道保持端点值。曲线的 `noise` 块与动画轨道的相同，在 `t` 处采样并叠加到关键帧值上，因此相机震动或闪烁可以保留种子并且与采样率无关。它的方法值可以直接用作 `tween.EaseFunc`。

### gradient

按 `0` 到 `1` 的偏移排列的颜色，偏移不递减；同一偏移上的两个色标形成硬边。

```yaml
type: gradient
version: 1
stops:
  - offset: 0
    color: '#ffcc66'
  - offset: 1
    color: '#331a4d'
```

`Gradient.At(t)` 混合 `t` 两侧的颜色，`Gradient.CoreStops()` 返回可用于画布渐变的 `core.GradientStop`。

### animation

由属性轨道组成的动画片段，关键帧时间从 `0` 到 `length` 秒。`target` 指定轨道驱动的对象，由 [animclip](animclip.md) 或 [cutscene](cutscene.md) 播放时即场景中对象的 ID（为空时即播放该片段的对象）；每个 target 与 property 的组合只有一条轨道。每条轨道在数值关键帧 `keys`（`time`、`value`、可选 `interp` 及可选贝塞尔 `in`/`out` `[dt, dv]` 手柄）、离散精灵帧 `frames`（`time`、`frame`）或 RGBA 颜色关键帧 `colors`（`time`、CSS `color` 与可选非贝塞尔 `interp`）中三选一；数值与颜色轨道可设置 `capture: true`，在开始播放时读取目标的当前运行时属性值并从时间 `0` 插值到第 0 个关键帧（离散 `frames` 轨道不允许设置）；数值轨道可以添加 `noise`，其中 `amplitude` 与 `frequency` 为正数，`seed` 可选，`octaves` 范围为 `0` 到 `8`。噪声是按片段时间计算的带种子分形单纯形噪声并叠加到关键帧值上，`octaves: 0` 表示一层，在 `Seek` 中保持纯函数，循环片段每次循环都会从噪声起点重新开始；`frames` 按时间步进切换图集帧名且不做插值，用于 `sprite.frame` 逐帧动画轨道，`colors` 按通道插值驱动 `tint`、`FieldColor` 组件、`light.color`、`material.baseColor` 与 `material.emissive` 轨道。内置的 3D 材质属性还包括数值轨道 `material.opacity`（`0` 到 `1`）、`material.metallic`（`0` 到 `1`）、`material.roughness`（`0` 到 `1`）、`material.emissiveStrength`（`>= 0`）、`material.uvOffsetX`、`material.uvOffsetY`、`material.uvScaleX`、`material.uvScaleY` 与 `material.uvRotation`（弧度），以及 `alpha`（`0` 到 `1`）。`events` 是按不递减 `time` 排列的具名提示点，可附带仅含标量值（字符串、数值或布尔）的 `args`；`sounds` 按时间触发项目相对路径的音效资源（`time`、`sound`，以及可选的 `volume >= 0`、`pitch > 0` 和以秒为单位的 `offset >= 0`）；`clips` 按时间在目标上启动嵌套动画片段（`time`、可选 `target`、`clip`）。

3D 相机对象可在动画轨道中使用数值属性 `camera.fov`、`camera.orthoHeight`、`camera.near` 与 `camera.far`。

```yaml
type: animation
version: 1
name: Torch flicker
length: 1.5
loop: true
tracks:
  - target: flame
    property: alpha
    keys:
      - time: 0
        value: 1
      - time: 0.75
        value: 0.6
        interp: smooth
      - time: 1.5
        value: 1
  - property: tint
    colors:
      - time: 0
        color: '#ffffff'
      - time: 0.05
        color: '#ff4040'
      - time: 0.2
        color: '#ffffff'
  - property: sprite.frame
    frames:
      - time: 0
        frame: torch_0
      - time: 0.75
        frame: torch_1
events:
  - time: 0.75
    name: flare
    args:
      intensity: 2
sounds:
  - time: 0.75
    sound: sounds/flare.sound.yaml
clips:
  - time: 0.75
    target: embers
    clip: anims/ember_burst.animation.yaml
```

`Animation.Sample(t, set)` 先把 `t` 循环或钳制到片段范围内（`ClipTime`），再按每条数值轨道的 `extrapolate` 模式求值，以 target、property 和值调用 `set`；`Animation.SampleFrames(t, set)` 对离散帧轨道做同样处理（`Track.IsFrameTrack`、`Track.EvalFrame`）；`Animation.SampleColors(t, set)` 对颜色轨道做同样处理（`Track.IsColorTrack`、`Track.EvalColor`）。[animclip](animclip.md) 在场景对象上播放片段，并按已注册的组件类型检查其属性；[编辑器的动画面板](editor.md#动画编辑器)用于打关键帧和保存片段。

### theme

`gameui` 主题。所有字段都是可选的，`Theme.Apply(base)` 只替换文件中设置了的字段，因此一个文件可以只改 `gameui.DefaultTheme()` 的几种颜色。

```yaml
type: theme
version: 1
colors:
  panelBackground: '#10141c'
  accent: '#f97316'
padding: 10
font:
  family: Inter
  size: 18
  weight: semibold
```

`colors` 中每个键对应 `gameui.Theme` 的一种颜色（`panelBackground`、`panelBorder`、`background`、`hover`、`active`、`focusedBorder`、`disabled`、`border`、`text`、`disabledText`、`mutedText`、`accent`、`accentHover`、`accentActive`、`track`）。尺寸字段是 `padding`、`cornerRadius`、`borderWidth` 和 `focusWidth`，`font.weight` 取 `light`、`normal`、`medium`、`semibold` 或 `bold`。可选的默认文本效果字段包括 `outline`、`outlineColor`、`shadow`（`x`、`y`）、`shadowColor`、`shadowBlur`、`underline` 与 `strike`，`Theme.Apply` 会将它们写入 `gameui.Theme.TextEffects`。

`styleBoxes` 定义具名边框，`types` 为 `button`、`label`、`panel`、`toggle`、`slider`、`list`、`progress_bar`、`text_field` 与 `scrollbar` 类型提供逐状态外观（`normal`、`hover`、`pressed`、`disabled`，以及只接受 `box` 的 `focus`），`variations` 通过 `base` 定义扩展某个类型或另一个变体的具名样式。它们会转换为 `gameui.Theme.Styles`，按 [gameui](gameui.md#主题样式) 所述规则解析。

```yaml
styleBoxes:
  button_normal: {kind: flat, fill: '#2b3a2e', border: {width: 2, color: '#5d7a52', bottom: 4}, radius: 6, shadow: {color: '#00000080', size: 2, offset: {y: 3}}}
  button_hover: {kind: flat, fill: '#36493a', border: {width: 2, color: '#86a874'}, radius: 6}
  button_danger: {kind: flat, fill: '#7a2b2b', radius: 6, corners: {bottomLeft: 0}}
  dialog: {kind: image, image: ui/dialog.png, expand: {top: 4, bottom: 4}}
  rule: {kind: line, color: '#5d7a52', thickness: 2}
  bar: {kind: image, image: ui/bar.png}
  bar_fill: {kind: image, image: ui/bar_fill.png}
  grabber: {kind: image, image: ui/grabber.png}
  grabber_hover: {kind: image, image: ui/grabber_hover.png}
types:
  button:
    normal: {box: button_normal, textColor: '#e8f0e0'}
    hover: {box: button_hover}
    pressed: {box: button_hover, offset: {y: 1}}
    disabled: {textColor: '#7a857a'}
    font: {family: Forest Sans, size: 18}
  panel: {normal: {box: dialog}}
  slider:
    parts:
      track: {normal: bar}
      fill: {normal: bar_fill}
      thumb: {normal: grabber, hover: grabber_hover}
  scrollbar: {parts: {track: {normal: bar}, thumb: {normal: grabber}}}
variations:
  danger_button: {base: button, normal: {box: button_danger}}
  title: {base: label, font: {size: 32, weight: bold}}
```

`flat` 边框接受 `fill`、`border`（`width` 与 `color`，`top`、`right`、`bottom`、`left` 可单独覆盖某一边的宽度）、`radius`、`corners`（`topLeft`、`topRight`、`bottomRight`、`bottomLeft` 可单独覆盖某个角的半径）与 `shadow`（`color`、`size`、`offset`）；`image` 边框接受 `image`，即项目相对路径，九宫格边距来自该图像的导入 sidecar；`line` 边框接受 `color`、`thickness` 与 `vertical`。所有类型都接受 `expand`（`top`、`right`、`bottom`、`left`）。

`parts` 为控件在边框之外绘制的各个部件逐状态（`normal`、`hover`、`pressed`、`disabled`）指定边框：`slider` 有 `track`、`fill` 与 `thumb`；`toggle` 有 `track`（开关轨道或复选框方框）、`knob`（开关滑块）与 `check`（选中时画在 `track` 之上）；`progress_bar` 有 `fill`；`scrollbar` 有 `track` 与 `thumb`，且只接受 `parts`。部件的解析与继承方式与状态相同，未设置的部件沿用主题颜色。

加载时会拒绝属于其他类型的字段、指向不存在边框的 `box`、`gameui.StyleTypes()` 以外的类型、与类型同名的变体，基础链最终不落到某个类型上的变体，以及该类型不绘制的部件。`Theme.ApplyWithImages(base, images)` 通过 `images` 加载图像边框，`images` 返回该图像的 `gameui.NineSlice`；`Theme.Apply` 会略过图像边框。每个类型和变体会替换 `base` 主题 `Styles` 中的同名项。

屏幕文件在 `theme` 中指定主题，在节点的 `variation` 中指定变体（见 [gameui](gameui.md#主题与变体)）。`Library.Theme(path)` 加载主题，`resource.ScreenThemes(lib, base, images)` 返回用于 `gameui.ScreenBuildOptions.Themes` 的加载函数，把主题叠加在 `base`（为 nil 时为屏幕默认主题）之上，并通过 `Theme.WithReload` 监听 `lib.Revision()`，让已构建的屏幕与 `Panel.Theme` 子树在热重载时自动更新外观。

### labelStyle

供多个标签共享的可复用文本外观资源：字体族、字号、字重、斜体、颜色、`lineHeight`（字体行高的倍数）、`letterSpacing`（`size` 字号下相邻字符之间的像素间距，负值收紧）以及文本效果（`outline`、`outlineColor`、`shadow`、`shadowColor`、`shadowBlur`、`underline`、`strike`）。

```yaml
type: labelStyle
version: 1
name: HUD Title
font: Inter
size: 20
weight: bold
lineHeight: 1.25
letterSpacing: 1
color: '#ffffff'
outline: 2
outlineColor: '#000000'
shadow:
  x: 1
  "y": 2
shadowColor: '#00000088'
shadowBlur: 1
underline: true
```

`font` 是字体族名称，与主题中的相同：系统字体族，或应用通过 `nsgo.Fonts` 或 `Scope.RegisterFont` 注册的字体文件的字体族。它不是文件路径；路径不对应任何字体族，标签会使用默认字体，因此当 `font` 看起来像路径时（含有 `/` 或 `\`，或以 `.ttf` 等字体文件扩展名结尾），`game check` 会给出警告。`game check` 也会报告无法加载的 `*.labelstyle.yaml` 文件。

`LabelStyle.Effects()` 返回 `text.TextEffects`，`LabelStyle.ApplyLabel(label)` 将已设置的字段应用到 `*gameui.Label`（间距写入 `LineHeightScale` 与 `LetterSpacing`），`LabelStyle.PlatformStyle(base)` 将其合并到 `text.PlatformStyle`。`Library.LabelStyle(path)` 按路径加载并共享单个 `*LabelStyle`，热重载时原地更新所有持有者。

### busLayout

`sound.Mixer` 使用的音频总线、可选的默认 3D 空间化模式（`spatialMode`：`stereo` 或 `hrtf`）及每条总线上的效果链。每个效果条目必须且只能设置一个效果：

- 滤波器：`lowPass`、`highPass`（`cutoffHz`、`q`），`bandPass`、`notch`（`hz`、`q`），`peakingEq`、`lowShelf`、`highShelf`（`hz`、`gainDb`、`q`），以及 `eq`（`bands`，每个频带含 `hz`、`gainDb`、可选 `q` 以及可选 `kind`：`peaking`、`lowShelf` 或 `highShelf`）。
- 动态：`compressor`（`thresholdDb`、大于 1 的 `ratio`、`attackMs`、`releaseMs` 及可选的侧链总线名 `sidechain`，不存在或形成环路时会被拒绝）与 `limiter`（`ceilingDb` 以及启用前瞻真峰值限制器的可选 `releaseMs`）。
- 失真与摆位：`distortion`（`shape` 取 `clip`、`tanh` 或 `fold`，另有 `driveDb` 与 `mix`），`panner`（`pan` 从 -1 到 1），`stereoWidth`（`width` 从 0 到 4）以及 `binaural`（`azimuthDeg` 从 -180 到 180，`elevationDeg` 从 -90 到 90）。
- 调制与移调：`chorus`（`rateHz`、`depthMs`、`mix`），`phaser`（`rateHz`、`mix`、最高 0.9 的 `feedback`），`pitchShift`（`semitones` 从 -48 到 48）。
- 实用：`delay`（`seconds`、`feedback`、`wet`）、`reverb`（`roomSize`、`damping`、`wet`）、`convolution`（`ir` 为脉冲响应 WAV 相对项目根的路径，以及 `wet`）、`gain`（`factor`）与 `bitcrush`（`bits`、`downsample`）。
- 插件效果：`custom`（`type` 使用经 `sound.RegisterEffect` 注册的 `<插件>.<名称>`，可选自由格式 `params`）。校验阶段会调用已注册的效果工厂，缺失插件或参数非法都会在加载时连同字段路径一起报错；`Encode` 会按字节序排序写出 `params` 键。

```yaml
type: busLayout
version: 1
buses:
  - name: music
    effects:
      - lowPass:
          cutoffHz: 8000
  - name: effects
    effects:
      - reverb:
          roomSize: 0.5
          wet: 0.2
```

`Library.Load` 从库的文件系统读取每个 `convolution` 的脉冲响应，IR 缺失或无法读取时拒绝该布局，并给出文件、行号与 `convolution.ir` 字段；自行解析的布局需先调用 `LoadImpulseResponses(fsys)`。`BusLayout.Apply(mixer)` 用 `SetGroupEffects` 设置每条总线的效果链并在设置 `spatialMode` 时应用之；没有效果的总线会清空其效果链。`BusLayout.ApplySoftware(softwareMixer)` 将有状态效果链（含侧链压缩器、前瞻限制器与双耳 `binaural` 效果）及 `spatialMode` 安装到 `sound.SoftwareMixer`。音量仍由玩家自己的设置决定。

### music

自适应音乐曲目（`*.music.yaml`），包含速度（`bpm`）、拍号（`beatsPerBar`）、命名片段 `clips`（单个 `source` 或多条同步 `stems`，可选 `loop`（可带以秒计的 `loopStart` 与 `loopEnd`）与 `next`）、切换表 `transitions`（`from` 片段名或 `"*"`、`to`、`at: immediate | beat | bar | clipEnd`、`enter: start | sameTime | sameBar`、`fadeOut`、`fadeIn` 与可选过门 `via`）、叠加在音乐之上的 `stingers`（`clip` 须为不循环的片段，默认时机 `at: immediate | beat | bar`）以及可选播放列表 `playlist`（`order: linear | sequential | shuffle`、`crossfade`、`seed`）。

```yaml
type: music
version: 1
name: Dungeon
bpm: 120
beatsPerBar: 4
clips:
  - name: explore
    source: music/explore.wav
    loop: true
  - name: combat
    stems:
      - music/drums.wav
      - music/lead.wav
    loop: true
  - name: sting
    source: music/sting.wav
    next: combat
transitions:
  - from: explore
    to: combat
    at: bar
    enter: sameBar
    fadeOut: 0.5
    via: sting
  - from: '*'
    to: explore
    at: clipEnd
    fadeIn: 1
stingers:
  - clip: sting
    at: beat
```

`Library.Music(path)` 按路径加载并共享单个 `*Music`。`*Music` 通过 `Music.MusicPiece()` 实现 `sound.MusicPieceSource`，可直接传给 `sound.Mixer.Interactive`。所有 `source` 与 `stems` 路径都会由 `game check` 检查，并在 `game mv` 和 `game index` 移动音频文件时自动改写。

### soundBlend

按参数交叉淡化并变调的循环层（`*.soundblend.yaml`），由 `sound.Mixer.Blend` 播放（见 [声音](sound.md#混合容器)）。`sets` 包含一组 `layers`，或由第二个轴（`crossfadeParameter`，例如油门）在其间淡化的两组。每层的 `source` 要么在 `value` 处满音量播放、按数值与相邻层交叉淡化，要么在 `range: [min, max]` 内播放，在 `min` 之上的 `fadeIn` 内淡入、在 `max` 之下的 `fadeOut` 内淡出；同一组的层要么都有范围，要么都没有。`curve` 为 `equalPower`（默认）或 `linear`，`pitch: true` 让每层以 `参数 / value` 的速率播放，限制在 `[0.5, 2]` 内。`parameter` 与 `crossfadeParameter` 只为两个轴命名。

```yaml
type: soundBlend
version: 1
name: v8
parameter: rpm
crossfadeParameter: throttle
pitch: true
sets:
  - name: "off"
    layers:
      - source: sounds/engine/v8-off-01000.wav
        value: 1000
        range: [800, 1958]
        fadeOut: 707
      - source: sounds/engine/v8-off-02449.wav
        value: 2449.49
        range: [1251, 4796]
        fadeIn: 707
  - name: "on"
    layers:
      - source: sounds/engine/v8-on-01000.wav
        value: 1000
        range: [800, 1958]
        fadeOut: 707
      - source: sounds/engine/v8-on-02449.wav
        value: 2449.49
        range: [1251, 4796]
        fadeIn: 707
```

`Library.SoundBlend(path)` 按路径加载并共享单个 `*SoundBlend`，它实现了 `sound.BlendSource`。所有 `source` 都会由 `game check` 检查，并由 `game mv` 和 `game index` 自动改写。

`resource.ParseKilnEngine(manifest, dir)` 读取 Kiln 的 `kiln enginesound` 写出的 `<name>.engine.yaml` 清单，返回同样的混合：无负载循环为第一组、带负载循环为第二组，每个循环以其精确的 `rpm` 覆盖 `minRpm` 到 `maxRpm`，每段交叉淡化成为相邻两层的 `fadeOut` 与 `fadeIn`。游戏可以直接播放该清单，也可以一次性写成 `soundBlend` 文件：

```go
func convertKilnEngine(manifest []byte) ([]byte, error) {
	blend, err := resource.ParseKilnEngine(manifest, "sounds/engine")
	if err != nil {
		return nil, err
	}
	return resource.Encode(blend)
}
```

### physicsMaterial

2D 与 3D 刚体的表面属性：`friction`、`restitution`（`0` 到 `1`）、`linearDamping` 和 `angularDamping`。3D 刚体还读取 `staticFriction`（让静止接触保持不滑动的系数，小于 `friction` 时按 `friction` 计），以及 `frictionCombine` 与 `restitutionCombine`（`average`、`min`、`max` 或 `multiply`），决定两个表面的系数如何组合；不写时摩擦取几何平均、弹性取较大值，两个表面要求的模式不同时，`max` 优先于 `multiply`，`multiply` 优先于 `min`，`min` 优先于 `average`。`PhysicsMaterial.ApplyTo(body)` 把文件中设置的字段写入 `physics.RigidBody`，`PhysicsMaterial.ApplyTo3D(body)` 将其写入 `physics3d.Body`，未设置的字段保持不变。`Library.PhysicsMaterial(path)` 按路径加载并共享单个 `*PhysicsMaterial`，同时实现 `sceneformat.PhysicsMaterialResolver` 供场景物理组件引用。

```yaml
type: physicsMaterial
version: 1
friction: 0.02
restitution: 0.1
```

### animgraph

3D 动画图资源（`*.animgraph.yaml`），描述面向 glTF 模型的类型化参数（`float`、`bool`、`trigger`）、有序动画层（`machine`、`oneShot`、`clip`、`blend1d`、`blend2d`、`blend`、`add`）、可选的 `timeScale` / `timeSeek` 时间修改器，以及按骨骼名称配置的遮罩（`branch` 与按骨骼覆写的 `bones`）。使用 `anim3d.LoadGraph(lib, path, doc)` 加载并驱动（参见 [anim3d](anim3d.md)）；`Library.AnimGraph(path)` 加载解析后的 `*AnimGraph`，`Library.Source(path)` 提供原始字节以便报告精确的文件与行号。

```yaml
type: animgraph
version: 1
name: Hero
model: models/hero.glb
params:
  - name: speed
    type: float
  - name: airborne
    type: bool
  - name: attack
    type: trigger
root:
  layers:
    - name: base
      machine:
        entry: locomotion
        states:
          - name: locomotion
            blend1d:
              param: speed
              samples:
                - at: 0
                  clip: Idle
                - at: 2
                  clip: Walk
                - at: 6
                  clip: Run
          - name: jump
            clip: Jump
        transitions:
          - from: locomotion
            to: jump
            when: airborne
            xfade: 0.12
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
        fadeIn: 0.1
        fadeOut: 0.2
      mask:
        branch: Spine
        weight: 1
      mode: override
```

## 用 Library 共享资源

`Library` 按以斜杠分隔的路径（例如 `materials/stone.material.yaml`）从 `fs.FS` 加载资源文件，每个路径只保留一个值：对同一路径的每次 `Load` 都返回同一个指针，因此使用该文件的所有场景和代码持有的是同一个值。

```go
lib := resource.NewLibrary(os.DirFS("project"))

stone, err := lib.Material("materials/stone.material.yaml")
jump, err := resource.LoadAs[*resource.Curve](lib, "curves/jump.curve.yaml")
```

`Library.Reload(path, data)` 解析新内容并原地复制到已加载的值中，所有持有者都能看到修改。无法解析或改变了类型的文件会保留上一个有效值并返回错误。`Library.Revision()` 统计成功重载的次数，供从资源派生值的代码判断何时需要重新派生，例如用 `Theme.Apply` 生成的 `gameui.Theme`。请在读取资源的 goroutine（通常是引擎的 goroutine）上调用 `Reload`。

`Library.Load` 在锁外读取并解析文件，因此不同路径的并发加载可以并行执行，而同一路径的并发加载只会解析一次并共享同一指针。要卸载不再使用的文件，调用 `Library.Release(path)`：它会立刻驱逐直接加载的条目并返回 `true`，下次 `Load` 会重新解析文件，重新加载前 `Reload` 会忽略该路径。资源组（`assets.Group.AddResource`）会在引擎 goroutine 之外读取和解析资源文件，回到引擎 goroutine 后存入 `Library` 并增加引用计数（`Library.Retain`）；`Group.Release` 会调用 `Release`，当不再有任何资源组持有且没有直接 `Load` 占用时，该路径便从缓存中移除。

如果只想为单个对象修改共享资源而不影响其他持有者（例如让单个敌人的材质闪红或调整某个刚体的摩擦系数），调用 `resource.Clone(r)`。`Clone` 返回不共享任何切片、映射或嵌套指针的深拷贝，并保留 `Header.UID`，以便工具仍能识别源文件。

## 场景中的材质

`sceneformat` 的对象通过 `material` 按路径引用材质文件，并可设置 `localMaterial: true`（`ObjectDoc.LocalMaterial`，也可通过 `ObjectOverride.LocalMaterial` 覆写），让 `Build` 为该对象克隆一份独立材质：

```yaml
objects:
  - id: wall
    sprite:
      atlas: cave_tiles
      frame: "1"
    material: materials/stone.material.yaml
  - id: enemy
    sprite:
      atlas: actors
      frame: slime
    material: materials/enemy.material.yaml
    localMaterial: true
```

`sceneformat.Build` 通过实现了 `sceneformat.MaterialResolver` 的解析器解析它；`Library` 实现了该接口，因此解析器可以把它与图集一起嵌入：

```go
type resolver struct {
	sceneformat.AtlasMap
	*resource.Library
}

cave, err := sceneformat.Build(caveDoc, resolver{atlases, lib})
keep, err := sceneformat.Build(keepDoc, resolver{atlases, lib})
```

对象的精灵以自身 alpha 乘以材质的 opacity 绘制，并使用材质的混合模式。`BuiltScene.Draw` 会先把材质的当前状态复制到精灵上（`SyncMaterials`），因此文件重载后两个场景都会绘制出修改后的效果。对于设置了 `localMaterial: true` 的对象，`SyncMaterials` 会把热重载带来的改动合并到对象尚未修改的字段中，同时保留每个实例自己的改动。

## 编辑时重载

开发期间，`hotreload.Watcher.WatchResources` 监视其目录下的所有 `.yaml` 和 `.yml` 文件，并在引擎 goroutine 上把库已加载且发生变化的文件交给 `Library.Reload`。监视器的目录必须是库的根目录，路径才能对应：

```go
lib := resource.NewLibrary(os.DirFS(root))
w := hotreload.NewWatcher(cx, root)
w.WatchResources(lib, func(path string, err error) {
	if err != nil {
		log.Printf("reload %s: %v", path, err)
	}
})
```

在发布构建（`-tags release`）中 `WatchResources` 不做任何事。

### 着色器材质

将 `shader` 设置为项目相对的 `.wgsl` 或 `.kage` 文件——或将 `shaderGraph` 设置为声明式 `*.shadergraph.yaml` 文件（与 `shader` 互斥）——并使用 `params.float`、`params.vec2`、`params.vec3`、`params.vec4`、`params.color`、`params.bool`（仅限 `shaderGraph`）与 `params.texture` 提供类型化 uniform 值。着色器或着色器图材质不能设置内置表面字段（`texture`、`procedural`、`metallic`、`clearcoat`、`clearcoatRoughness`、`roughness`、`transmission`、`ior`、`emissive`、`emissiveStrength`、`unlit`、各类贴图、`vertexColors`、`depthLayer`、`shading`、`toon`、`outline`、`rim`、`backlight`、`anisotropy`、`specular`、`volume`、`sheen`、`subsurface`、`bevel` 与 `ambientOcclusion`），`params` 也必须与 `shader` 或 `shaderGraph` 一起使用。`.wgsl` 着色器材质可以列出 `vertexInputs`，即其顶点阶段按顺序从 `@location(3)` 起读取的额外顶点属性：`uv1`、`color0`、`joints0`、`weights0` 或 `custom:_NAME`（下划线后跟字母、数字或下划线），每项只能出现一次，最多 8 项。每个参数名（即 uniform 名）只能出现在一个映射中，数值必须是有限数，映射按键名排序写出。贴图默认按每通道 8 位上传；`params.texturePrecision` 将其设为 `half`（所有后端均为 16 位浮点）或 `float`（设备支持时为 32 位浮点，否则为 half）后，16 位 PNG 或 OpenEXR 数据贴图（包括负值和大于 1 的值）会不经量化地送达着色器。`params.texture` 的条目是图片路径，或 `{path: textures/albedo.png, colorSpace: srgb}`，表示把图片解码到线性光再采样；默认的 `linear` 采样存储的原值，也是设置了 `params.texturePrecision` 的纹理唯一可用的色彩空间。`scenemodel` 会加载、编译检查并通过 `render3d.CustomMaterial` 绘制 `shader` 材质（见 [scenemodel](scenemodel.md#自定义着色器材质)），通过 `render3d.NodeMaterial` 绘制 `shaderGraph` 材质；`lightbake.RenderCamera` 则在 CPU 上评估同一份 `ShaderGraph` IR。

### 程序化纹理

`procedural` 直接在材质文件里描述材质的基础色纹理，所以棋盘格地面、渐变背景或带噪点的石墙都不需要图片。`scenemodel` 在构建场景时生成它，并像文件纹理一样按材质的 `filter`、`repeat` 与 `uv` 采样。

```yaml
type: material
version: 1
name: Floor
roughness: 0.8
procedural:
  kind: checker
  scale: 8
  colors: ['#d8d8d8', '#3a3a3a']
```

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `kind` | | `checker`、`gradient` 或 `noise`。 |
| `size` | `256` | 宽和高的像素数，`16` 到 `2048` 之间的 2 的幂。 |
| `scale` | checker 为 `8`，noise 为 `4` | checker：每边的格子数，必须是能整除 `size` 的整数。noise：整张纹理上的基础频率，大于 `0`。gradient 不接受 scale。 |
| `colors` | | sRGB 的 CSS 颜色。checker 恰好两个；gradient 和 noise 为两到八个色标，沿色带均匀分布。 |
| `seed` | `0` | 仅 noise：选择图案。 |
| `octaves` | `4` | 仅 noise：噪声层数，`1` 到 `8`。 |
| `direction` | `horizontal` | 仅 gradient：`horizontal`、`vertical` 或 `radial`（从中心向外）。 |

gradient 和 noise 在线性光中混合相邻色标，alpha 按原值混合。noise 是由 `random.NewNoise(seed)` 生成的分形 simplex 噪声，并处理成跨纹理边缘连续重复，所以 `repeat: true` 时看不到接缝。同一规格在所有平台上生成逐字节相同的像素（`proctex.Generate`），填入默认值后规格相同的材质共享同一张纹理。

### 3D 材质贴图与模式

材质资源支持可选的 `normalMap`、`heightMap`、`displacement`、`tintMask`、`ormMap`（或单独的 `metallicMap` 与 `roughnessMap`）、`emissiveMap`、`alpha`、`cull`、`depth`、`uv`、`filter`、`repeat`、`vertexColors`、`depthLayer`、`shading`、`toon`、`outline`、`rim`、`backlight`、`anisotropy`、`specular`、`volume`、`sheen`、`subsurface`、`bevel` 与 `ambientOcclusion` 字段。纹理路径必须相对于项目根目录，并在 `resource.Parse` 时校验。`rim` 接受取值 `[0, 1]` 的 `amount` 与 `tint`（0 为白色、1 按基础色着色）；`backlight` 接受 CSS `color`（sRGB 转为线性光）和可选的非负 `strength`（默认 1）；`anisotropy` 接受取值 `[-1, 1]` 的 `strength` 和有限弧度值 `rotation`（按 `KHR_materials_anisotropy` 在表面切平面内旋转切线方向）。`outline` 独立于 `shading` 配置反向外壳轮廓线：`color` 为 sRGB CSS 颜色（默认为 `#000000`，alpha 为 0 时关闭轮廓），`width` 为大于 0 的有限数，`space` 取 `screen`（默认，按渲染目标高度计算的像素宽度）或 `world`（世界单位宽度），`widthVertexChannel` 与 `widthMap`（`texture` 与 `channel`，默认红色通道）按顶点色或图像的某个通道（`r`、`g`、`b` 或 `a`）逐顶点缩放宽度，宽度为 0 处不绘制轮廓。`scenemodel` 会把 `clearcoat`、`clearcoatRoughness`、各类贴图、`blend`（`lighter`、`multiply` 与 `screen`）、`alpha.mode`、`alpha.cutoff`、`cull`、`depth`、`filter`、`repeat`、`uv.scale`、`uv.offset`、`uv.triplanar`、`unlit`、`shading: unlit`、`shading: toon`、`toon`、`outline`、`rim`、`backlight`、`anisotropy`、`sheen` 与 `subsurface` 映射到它构建并绘制的材质上（见 [scenemodel](scenemodel.md)）：`scenemodel.Renderer` 会采样 `normalMap`（及其 `scale`，在光照着色中通过顶点切线或对象空间三平面混合应用）、`ormMap`、`metallicMap` 与 `roughnessMap`（合成为一张金属度-粗糙度贴图）以及 `emissiveMap`，在受光部件上着色清漆 GGX 层，各种光源（包括面光源）都会照到它（光照贴图和透射部件忽略清漆层；清漆层保持几何法线，`normalMap` 不会扰动它），在光照通道中着色 `rim`、`backlight`、`anisotropy`、`sheen` 与 `subsurface`，以卡通着色绘制 `shading: toon`（漫反射分为 `toon.bands` 级色阶，取 2 到 8，0 表示 3，叠加强度为 `toon.rim` 的菲涅耳边缘光；`toon.smoothness` 取 0 到 0.5，柔化每道色阶与投影的边缘；`toon.threshold` 取 -1 到 1（不含 1），把第一道色阶分界放在该 N·L 处，不设置时各分界均匀分布；`toon.shadowColor` 是 CSS 颜色，表示最暗色阶与投影仍保留的每个光源的份额；`toon.shadowColorKeyOnly` 只给第一个方向光保留这一份额，背面轮廓光因此不会照亮它照不到的一侧；`toon.specular` 是 CSS 颜色，在投影之外叠加随视角移动的阶梯高光，乘以每个光源，大小由 `toon.specularSize` 决定，取 0 到 1，不设置时为 0.5，边缘由 `toon.specularSmoothness` 柔化，取 0 到 0.5；`toon.specularStrands: true` 把它画成横跨发丝的一道光带（天使环），发丝沿对象的局部 Y 轴走向，而不是一个光斑；`toon.faceShadow` 用预先制作的阈值贴图代替法线给脸部着色，鼻子和嘴唇不会把阴影切碎：`texture` 的红色通道针对来自头部右侧的光，记录光绕头部上方向轴的角度（正前方为 0，正后方为 1）达到多少时该纹素进入阴影，来自左侧的光按 U 镜像读取；`forward` 与 `right` 是头部朝向轴，不设置时为 glTF 角色的 `[0, 0, 1]` 与 `[-1, 0, 0]`，位于最近的名为 `node` 的节点（如头部骨骼）或对象自身的空间中；`smoothness` 取 0 到 0.5，柔化阴影边缘），并以反向外壳通道绘制 `outline`；金属度-粗糙度的值会乘以 `metallic` 与 `roughness`，因此要让 `metallicMap` 或 `ormMap` 生效需设置 `metallic`（通常为 `1`）；`ormMap` 不能与 `metallicMap` 或 `roughnessMap` 同时使用，`resource.Parse` 会拒绝这种组合。`scenemodel.Renderer` 还会在受光照的表面上绘制 `transmission` 与 `ior`，透过表面显示其后的场景（见 [scenemodel](scenemodel.md)）。`vertexColors: true` 让 CSG 对象绘制其 `csg.mesh` 操作数带入的 glTF `COLOR_0`，乘到基础色和 alpha 上（其他面为白色）；glTF 模型的 `COLOR_0` 无论是否设置都会绘制，基本形体没有顶点颜色（见 [scenemodel](scenemodel.md)）。`alpha.mode` 支持 `opaque`（忽略 alpha，即使 `opacity` 小于 1 也按不透明绘制）、`cutout`（在不透明写深管线上丢弃 alpha 低于 `alpha.cutoff` 的像素，默认 `0.5`）、`hash`（在不透明写深管线上按确定性的屏幕空间哈希阈值抖动镂空）和 `blend`（即使 `opacity: 1` 也与背景透明混合，使纹理 alpha 生效）；省略 `alpha.mode` 时，3D 材质默认不透明，仅当 `baseColor` 的 alpha 乘以 `opacity` 小于 1 时启用混合。`alpha.cutoff` 在非 `cutout` 模式下会被忽略。`shading` 支持 `pbr`、`unlit` 和 `toon`。

`heightMap` 为有光照的 3D 表面加上视差遮蔽贴图：`texture` 的红色通道是高度（白色在表面，黑色最深），`scale` 是深度，以它所偏移纹理的重复次数计（在 `uv.scale` 之后，默认 `0.05`，`0` 关闭视差），`minLayers` 与 `maxLayers`（默认 `8` 与 `32`，最多 `128`）是正视和掠射时视线步进的层数。`scenemodel.Renderer` 把表面的每张纹理（包括法线贴图）移到视线与起伏相交的位置采样，砖墙、卵石和木板不用加几何体就有深度；轮廓仍是平的，无光照、卡通、透射、光照贴图和三平面投影的表面忽略它。

`tintMask` 为有光照的 3D 表面的基础色按区域重新着色，用一张纹理做出队伍色、染色和涂装：`texture` 是按线性数据读取的 RGBA 遮罩，`colors` 列出最多四个 CSS 颜色（从 sRGB 转换到线性光照，未设置的为白色），依次对应遮罩的红、绿、蓝和 alpha 区域。基础色乘以各区域 `1 + mask × (color − 1)` 的乘积，所以白色不改变基础色，通道值为一半时只施加一半着色；遮罩覆盖的地方基础纹理应画成灰度，遮罩没有 alpha 通道时各处 alpha 都读作 1，第四个颜色应保持白色。`scenemodel.Renderer` 在光照之前着色，法线贴图、阴影和基于图像的光照照常生效，并且每帧读取 `Material.TintMask.Colors`，游戏在运行时改颜色不用重建；着色的部件不绘制清漆层，无光照、卡通、透射和光照贴图的表面忽略遮罩。

`displacement` 在路径追踪渲染（[`lightbake.RenderCamera`](render3d.md)）中移动表面本身，轮廓和阴影随之改变；`scenemodel.Renderer` 和光照贴图烘焙中的表面不发生置换。`texture` 的红色通道是高度，每个点沿平滑法线移动 `(高度 − midlevel) × scale` 个对象空间单位（`scale` 默认 `0.1`，可以为负；`midlevel` 默认 `0.5`）。设置 `vector: true` 后，改由红、绿、蓝通道分别沿切线、副切线和法线移动，此时不能使用 `uv.triplanar`。16 位 PNG 可以避免 8 位高度图产生的阶梯。

`depthLayer`（`[-16, 16]` 内的有限数，默认 `0`）让贴在另一表面上的表面（贴花、路面标线、地毯等）在任意相机距离下都画在其上，不出现深度冲突：`scenemodel.Renderer` 把正值层的深度朝相机拉近几个深度缓冲单位，屏幕位置不变，与 glTF 材质的 `extras.depthLayer` 相同（见 [scenemodel](scenemodel.md)）。

将 `uv.triplanar` 设为 `true` 时，材质的纹理会在对象空间沿三个坐标平面（YZ、XZ、XY）做盒式投影而不再读取网格 UV，因此对象移动或旋转时纹理会牢牢贴附在表面上，且在 CSG 并集的接缝处保持连续。三个平面的采样使用对象空间法线归一化后的 `pow(abs(n), 4)` 权重混合，与地形三平面投影公式一致（法线贴图在对象空间中采用 Whiteout 混合）。在每个投影平面上，`uv.scale` 表示每米对象空间的重复次数（未设置的 `[0, 0]` 默认为 `[1, 1]`），`uv.offset` 在缩放之后相加。三平面投影适用于 `scenemodel.Renderer` 的光照、线性、无光照、卡通、透射、辅助、SSAO 深度裁切、SSR 与轮廓线着色器（含回退与顶点色变体），但不适用于带烘焙光照贴图的部件（这些部件仍按网格 UV 采样）。

`clearcoatMap` 与 `clearcoatRoughnessMap` 让清漆强度（红色通道）和粗糙度（绿色通道）随表面变化，`transmissionMap` 让透射（红色通道）随表面变化，`sheen.colorMap`（RGB）与 `sheen.roughnessMap`（alpha）让光泽随表面变化，各自与对应的 glTF 贴图一样乘以其系数；它们接受 `texture` 与 `repeat`，不接受 `scale` 或 `strength`，按材质的 `filter` 过滤。`toon.ramp` 是一张 sRGB 图像，其 U 轴取代色阶：每个光源的 N·L 截取到 0 到 1 并受经过滤的阴影封顶后采样该渐变图，因此 `toon.bands`、`toon.threshold` 与 `toon.shadowColor` 会被忽略，`toon.smoothness` 仍会柔化投影边缘，脸部上仍由 `toon.faceShadow` 决定采样列；`toon.rampRange: full` 改为在 N·L × 0.5 + 0.5 处采样，使渐变图左半部分为背光面着色。`toon.rimColor`（CSS 颜色，未设置时为白色）为 `toon.rim` 边缘光着色，边缘以 1 - N·V = `toon.rimThreshold`（0 到 1，默认 `0.65`；值越小边缘光越宽）为中心，并由 `toon.rimSmoothness`（0 到 0.5，默认 `0.04`，`0` 为硬边）柔化；`toon.rimLightingMix`（0 到 1，默认 `0`）让边缘光从各侧一致过渡到受环境光与方向光照亮，光照不到处变暗。贴图上的 `repeat` 会为该贴图替换材质的 `repeat`；清漆贴图共用一个采样器，光泽贴图也共用一个，因此各组中第一张存在的贴图决定其寻址方式。

`textureUV` 与 `ormMapUV` 为 `texture`（或 `procedural`）和 `ormMap` 单独指定 `uvSet`（默认 `0`，或 `1`，即网格的 `TEXCOORD_1`）、`scale`、`offset` 与 `rotation`（弧度，与 glTF 的 `KHR_texture_transform` 相同），`normalMap` 与 `emissiveMap` 则通过 `uvSet` 与 `uv` 块设置同样的内容；变换不产生任何变化的贴图沿用材质的 `uv`。其余贴图始终沿用材质的 `uv`，这些字段都不能与 `uv.triplanar` 同时使用。各贴图读取的 UV 不一致时，材质经由表面贴图管线绘制，限制与 glTF 模型的逐贴图 UV 相同（见 [render3d](render3d.md)）。

`clearcoatNormalMap` 只扰动清漆层（`scale` 是法线强度），`anisotropy.map` 的红、绿通道是高光方向，蓝色通道是强度；`ExportGLB` 会写出它，但 `scenemodel.Renderer` 不采样它，与 glTF 模型自带的贴图一样。`specular` 按 `KHR_materials_specular` 控制电介质反射：`factor`（0 到 1，默认 `1`）、`color`（CSS 颜色，未设置时为白色）、`map`（alpha 乘以 `factor`）与 `colorMap`（RGB 乘以 `color`）。`volume` 按 `KHR_materials_volume` 为透射表面赋予内部体积：`thickness`（网格单位，`0` 为薄表面）、`thicknessMap`（绿色通道乘以它），以及 `attenuationColor`，即白光经过 `attenuationDistance` 个世界单位（大于 0，未设置则不吸收）后变成的颜色。

## 插件资源类型

插件可以通过 `resource.RegisterKind`（或声明式地在 `gameplugin.Plugin.ResourceKinds` 中配置并经由 `gameplugin.Install` 安装）注册自定义资源类型。注册的类型必须采用 `<插件>.<名称>` 命名空间格式（如 `dialoguekit.graph`），不可覆盖内置类型，且构造函数返回一个指向内嵌 `resource.Header`（带 `` `yaml:",inline"` `` 标签）结构体的指针：

```go
type DialogueGraph struct {
	resource.Header `yaml:",inline"`
	Entry           string `yaml:"entry"`
}

func (g *DialogueGraph) Kind() resource.Kind { return "dialoguekit.graph" }

func (g *DialogueGraph) Validate() error {
	return g.Header.Validate("dialoguekit.graph")
}

func registerDialogueKind() error {
	return resource.RegisterKind(resource.KindSpec{
		Kind: "dialoguekit.graph",
		New:  func(h resource.Header) resource.Resource { return &DialogueGraph{Header: h} },
	})
}
```

注册完成后，`resource.New`、`resource.Parse`、`resource.ParseAs`、`resource.Encode`、`resource.Clone`、`Library.Load`、`resource.LoadAs`、`Library.Reload`、`Library.Retain`、`Library.Release` 以及 `assets.Group.AddResource` / `assets.GroupResource` 均支持该插件类型，并遵循与内置资源一致的严格 YAML 解码（拒绝未知字段）、`version: 1` 与 `uid` 校验规则。若文件使用的 `<插件>.<名称>` 类型尚未注册，加载错误会同时指出缺失的类型名与插件前缀。
