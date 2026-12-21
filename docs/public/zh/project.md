---
title: 项目文件
description: 项目文件 `game.yaml` 的每个部分，以及它如何与 `nsgo.yaml` 保持同步。
group: 核心概念
order: 25
---

`github.com/nsgo-dev/nsgo-game/pkg/project` 负责读取、检查、写入并应用 `game.yaml`。它是游戏根目录下唯一保存项目设置的文件：游戏名称、标识与版本，窗口与虚拟分辨率，输入映射，音频总线，启动时加载的场景与资源，各平台的导出预设，它启用的 Go 插件、`game assets` 构建的资源目标，以及安装到项目中的库包。游戏在启动时读取它，[`game project`](cli.md#project) 命令检查并应用它，[`game plugin`](cli.md#plugin) 管理其中的插件和生成的接入文件，编辑器打开、编辑并保存它，`game release` 读取其中的导出预设，`game assets` 读取其中的资源目标。

## 文件内容

```yaml
version: 2
name: Cave Run
id: dev.nsgo.game.examples.caverun
appVersion: 0.1.0
window:
  width: 960
  height: 540
  minWidth: 480
  minHeight: 270
  appearance: dark
display:
  width: 320
  height: 180
  mode: fit
  integerScale: true
  pixelSnap: true
  barColor: '#0b0d17'
input:
  actions:
    - name: left
      bindings:
        - kind: key
          key: left
        - kind: keyCode
          code: KeyA
        - kind: gamepadButton
          button: dpadLeft
        - kind: touchRegion
          region: {"y": 116, width: 72, height: 64}
        - kind: mouseRegion
          button: left
          region: {"y": 116, width: 72, height: 64}
    - name: right
      bindings:
        - kind: key
          key: right
        - kind: keyCode
          code: KeyD
        - kind: gamepadButton
          button: dpadRight
        - kind: touchRegion
          region: {x: 72, "y": 116, width: 72, height: 64}
    - name: fire
      bindings:
        - kind: mouseButton
          button: right
        - kind: gamepadButton
          button: south
  axes:
    - name: move
      negative: left
      positive: right
  motionAxes:
    - name: steer
      axis: tiltX
      deadZone: 0.1
  gamepadAxes:
    - name: move
      axis: leftX
      deadZone: 0.15
audio:
  master: 0.9
  maxVoices: 28
  buses:
    - name: music
      volume: 0.8
      effects:
        - lowPass: {cutoffHz: 1200, q: 0.7}
        - reverb: {roomSize: 0.5, damping: 0.4, wet: 0.25}
    - name: sfx
      effects:
        - delay: {time: 250ms, feedback: 0.3, wet: 0.2}
  concurrency:
    - name: impacts
      max: 4
      resolve: quietest
      scope: global
      retrigger: 40ms
      stealFade: 30ms
      duck: {amount: 0.25, attack: 20ms, release: 150ms}
  duck:
    - bus: music
      by: dialogue
      amount: 0.4
      attack: 100ms
      release: 500ms
physics:
  gravity2D:
    "y": 980
  gravity3D:
    "y": -9.81
  solverIterations2D: 8
  solverIterations3D: 8
  layers:
    - name: player
      bit: 0
    - name: walls
      bit: 1
    - name: coins
      bit: 2
autoload:
  mainScene: title
  scenes:
    - name: title
      path: scenes/title.yaml
  resources:
    - name: level1
      path: assets/level1.tmj
export:
  output: dist
  presets:
    - platform: macos
    - platform: windows
      targets: [windows_x64]
    - platform: web
plugins:
  - name: healthkit
    module: example.com/healthkit
    settings:
      maxHP: 120
      showWardOverlay: true
  - name: health
    module: example.com/caverun
assets:
  atlases:
    - name: ui
      in: art/ui
      out: assets/atlases
  textures:
    - in: art/albedo.png
      out: assets/albedo.ktx2
      format: bc1
      mipmaps: true
  audio:
    - in: sfx/jump.wav
      out: assets/jump.wav
      rate: 22050
      peakDB: -1
  dataTables:
    - in: data
      out: build/client/data
      side: client
  manifest:
    in: assets
    out: assets/manifest_gen.go
```

| 字段 | 内容 |
| --- | --- |
| `version` | 模式版本，固定为 `2`。版本 1 文件仍可读取，并在内存中升级为版本 2，保存时写出版本 2（见[从版本 1 迁移到版本 2](#从版本-1-迁移到版本-2)）。 |
| `name`、`id`、`appVersion` | 游戏的显示名称、反向域名形式的应用标识和发布版本。 |
| `origin` | 项目复制自何处：`kind`（`game new` 内置的模板为 `template`，此外还有 `example`、`directory` 或 `pack`）、`source`（模板的 Go 模块，或被复制目录的 `go.mod` 中的模块路径，从不记录复制来源的路径），以及模板的 `path`，即模板名称，例如 `cards2d`。`keep` 列出 `game check` 在有意原样复制时不再报告的[模板残留警告](cli.md#check)：`rules`、`data`、`name`、`readme` 和 `credits`；其他值会被拒绝，并指出所在行。 |
| `window` | 主窗口内容区的初始尺寸（`width`、`height`，单位为点，必填），可调整的尺寸范围（`minWidth`、`minHeight`、`maxWidth`、`maxHeight`，0 表示不限制），`resizable`（省略时为 true），可选的 `title`、启动时的 `fullscreen` 请求，以及 `appearance`（`light` 或 `dark`，省略时跟随系统），以及 `titleBar`（默认为 `hidden`，也可为 `system`），由 `main.go` 通过 `nsgo.WindowTitleBar(Project.TitleBar(), 0)` 传给 NSGo。 |
| `display` | `screen.Viewport` 映射到窗口上的虚拟分辨率：`width`、`height`、`mode`（省略时为 `fit`，也可为 `fill`、`stretch` 或 `expand`）、`integerScale`、`pixelSnap`，以及黑边的 CSS 颜色 `barColor`。省略时游戏按窗口尺寸绘制。 |
| `input` | 具名的 `actions`，每个动作带有 `bindings`，类型为 `touchRegion`（需要 `region`）、`mouseButton`（需要鼠标 `button`）、`mouseRegion`（两者都要）、`key`（跟随键盘布局的键名 `key`，如 `space`、`left`）、`keyCode`（物理键位 `code`，如 `KeyW`、`ArrowLeft`）或 `gamepadButton`（W3C 标准手柄按键 `button`：`south`、`east`、`west`、`north`、`leftShoulder`、`rightShoulder`、`leftTrigger`、`rightTrigger`、`back`、`start`、`leftStick`、`rightStick`、`dpadUp`、`dpadDown`、`dpadLeft`、`dpadRight` 或 `home`），每条绑定可选附加固定步长 `trigger`（`kind` 为 `hold`/`tap`/`doubleTap`/`chord`/`repeat`，毫秒字段 `time`/`interval`，`chord` 需指定无自引用与环路的 `with` 动作）与 `modifiers`（`kind` 为 `negate`/`swizzle`/`scale` 及有限非负的 `scale` 或 `x`/`y`），以及可选的 `assist` 配置（`toggle`、`mash`、每秒连打频率 `mashRate`，默认 10，设置 `mashRate` 时要求 `mash: true`），声明该动作允许哪些玩家运动辅助，防止菜单动作被意外锁存。鼠标 `button` 取 `left`、`right`、`middle`、`back` 或 `forward`，区域使用虚拟坐标。Escape 是 NSGo 的返回键；除非确实希望动作与 `OnBackPress` 同时执行，否则不要把它绑定到暂停或菜单动作。`contexts` 声明带优先级的映射上下文（`name`、`priority`、默认 true 的可选 `enabled` 与 `actions`），已启用的上下文绑定会消费其物理输入，使更低优先级上下文和顶层动作看不到它们。`axes` 在 `negative` 动作按下时读数为 -1，在 `positive` 动作按下时为 +1；`motionAxes` 读取 `tiltX`、`tiltY`、`tiltZ`、`gyroX`、`gyroY` 或 `gyroZ`，选项与 `input.MotionAxisOptions` 的字段相同；`gamepadAxes` 读取手柄摇杆（`leftX`、`leftY`、`rightX` 或 `rightY`），选项与 `input.GamepadAxisOptions` 的字段相同（`deadZone`、`axial`、`sensitivity`、`invert`）；`vectors` 声明由 `Actions.Vector` 读取的二维动作，可由 `x`/`y` 轴、`left`/`right`/`up`/`down` 四个方向动作和/或 `stick`（`left` 或 `right`，可选 `deadZone`、`axial`、`sensitivity`、`invertX`、`invertY`）驱动，默认规范化到长度 1（`normalize: false` 可关闭）并支持 `modifiers`。运动轴或手柄摇杆轴都可以与某个动作轴同名，`Actions.Axis` 会把它们相加并限制在 `[-1, 1]` 内。没有绑定的动作只做声明，供代码绑定或供轴读取。 |
| `audio` | 默认的 `master` 音量、可选的全局发声预算 `maxVoices`（0 使用 `sound.DefaultMaxVoices`）、各条 `buses`（每条总线是 `sound.Mixer` 的一个分组，带默认 `volume` 和按顺序应用的 DSP `effects`：`lowPass` 与 `highPass`（`cutoffHz`、`q`）、`bandPass` 与 `notch`（`hz`、`q`）、`peakingEq`、`lowShelf` 与 `highShelf`（`hz`、`gainDb`、`q`）、`eq`（`bands`，每项含 `hz`、`gainDb`、可选 `q` 与可选 `kind` `peaking`/`lowShelf`/`highShelf`）、`compressor`（`thresholdDb`、大于 1 的 `ratio`、`attackMs`、`releaseMs` 及可选的侧链总线名 `sidechain`，加载时校验目标总线存在且无环路）、`limiter`（`ceilingDb` 与启用前瞻真峰值限制器的可选 `releaseMs`）、`distortion`（`shape` 取 `clip`/`tanh`/`fold`、`driveDb`、`mix`）、`chorus`（`rateHz`、`depthMs`、`mix`）、`phaser`（`rateHz`、`mix`、`feedback`）、`pitchShift`（`semitones`）、`panner`（`pan`）、`stereoWidth`（`width`）、`delay`（`time`、`feedback`、`wet`）、`reverb`（`roomSize`、`damping`、`wet`）、`convolution`（`ir` 为脉冲响应 WAV 相对项目根的路径，以及 `wet`）、`gain`（`factor`）和 `bitcrush`（`bits`、`downsample`）；`ConfigureSoftwareMixer` 将有状态效果链安装到 `sound.SoftwareMixer`）、共享并发分组 `concurrency`（`name`、`max`、`resolve` 取 `refuse`/`oldest`/`farthest`/`quietest`/`lowestPriority`、`scope` 取 `global`/`owner`、`retrigger`、`stealFade` 及组内旧声闪避 `duck` `{amount, attack, release}`），以及总线闪避规则 `duck`（`bus`、`by`、`amount`、`attack`、`release`）。 |
| `physics` | 项目级 2D 与 3D 物理默认设置：`gravity2D`（`x`、`y`）、`gravity3D`（`x`、`y`、`z`）、`solverIterations2D`、`solverIterations3D`、具名碰撞层 `layers`（将人类可读的 `name` 如 `player`、`walls`、`coins` 映射到唯一的位索引 `0..31` / `LayerMask`），以及 `ldtkIntGrid` 规则（将 LDtk IntGrid 标识符/分组名称 `name` 或数值 `value` 映射到 `solid`、`oneWay` 与自定义 `flags` 位；通过 `File.LDtkOptions` 供 `tilemap.LoadLDtkWith` 使用，并由 `project.Resolver` 在 `sceneformat.Build` 加载 `.ldtk` 地图时自动应用）。 |
| `autoload` | 启动时加载的 `scenes`（场景格式的 YAML 文件）和其他 `resources`，每项都有唯一的 `name` 和项目内以斜杠分隔的 `path`；`mainScene` 指定游戏启动时进入的场景。 |
| `export` | 构建输出目录 `output`，以及每个平台一个预设：主要目标（`macos`、`windows`、`linux`、`ios`、`android`、`web`）和实验性目标（`tvos`、`watchos`、`harmonyos`、`miniprogram`、`minigame`；见[平台支持](platforms.md#实验性目标平台)），每个预设列出该平台要构建的 NSGo `targets`，可用 `nsgo build -target` 接受的该平台任一目标名，如 `macos_arm64`、`macos_x64` 或 `macos_universal`；不列目标的预设直接构建平台名，由 NSGo 展开为它的默认目标。`game release` 会为每个构建的实验性平台打印一次警告（`-strict` 将警告转为错误以供 CI 使用），场景编辑器也会为实验性预设显示“实验性”标记而不阻止构建。 |
| `plugins` | 本项目启用的 Go 插件列表，按启用顺序排列。每项记录 `name`（1 到 64 个小写 ASCII 字母、数字和 `-`，以字母或数字开头，唯一）、`module`（插件的 Go 模块路径；手写接入的项目内置插件则填项目自身的模块路径），以及可选的 `settings`：插件自己的选项，是由普通 YAML 值（布尔值、数字、字符串、`null`，以及由它们组成的列表和以字符串为键的映射）构成的映射，按键排序写出。只保存有人设置过的键，默认值由插件自己提供；编辑器编译了该插件时按插件声明的字段检查它们，未编译时原样保留（见[编辑器插件](editor.md#编辑器插件492898)）。游戏通过 `File.PluginSettings(name)` 读取，它返回所存键的副本，没有时返回 nil。版本号仅由 `go.mod` 决定。[`game plugin`](cli.md#plugin) 负责维护该列表并生成 `plugins_gen.go` 与 `editor_plugins_gen.go`。 |
| `assets` | `game assets` 构建的目标，每个列表都可省略：从一个 PNG 图片目录打包的 `atlases`（`name`、`in`、`out` 以及 `padding`、`extrude`、`maxWidth`、`maxHeight`、`scale` 或 `scales`、`trim`），编码为 KTX2 的 `textures`（`in`、`out`、`format` 取 `rgba8`、`bc1`、`bc3`、`bc7`、`etc2`、`etc2-rgba`、`astc4x4` 或 `uastc`、`mipmaps`、`srgb`），从 WAV 或 Ogg Vorbis 转换的 `audio`（`in`、`out`、`format` 取 `wav`、`aac` 或 `mp3`、`rate`、`channels`、`peakDB` 或 `rmsDB`、`bitrate`），从 TrueType 或 OpenType、或从 PNG 字形图片目录烘焙为 AngelCode BMFont 的 `fonts`（`in`、`out` 为 `.fnt` 文件、`size`、`chars`、`padding`，字形目录另有 `glyphs`、`spacing`、`align`），从 glTF 打包为单个 GLB 文件的 `models`（`in`、`out`、`scale`、`animations`，以及将模型纹理转为 `KHR_texture_basisu` KTX2 的 `textureFormat` `uastc`），按已注册的 Go 行类型裁剪规范 YAML 数据表的 `dataTables`（`in`、`out`、`side` 取 `client` 或 `server`，经由项目编辑器命令运行，遇到 `in` 下未注册的数据表即报错失败），最后生成的 `manifest`（`in`、`out`、`package`、`prefix`、`embed`、`embedDir`），以及构建缓存路径 `cache`，省略时为 `.game/assets-cache.yaml`。路径以斜杠分隔且位于项目内。图片、声音、字体或模型还可以在旁边的导入设置附属文件（`hero.png.import.yaml`）里带上自己的设置，覆盖其目标的设置；任何资源都可以在其中记录作者和许可证，`game release` 会把它们列入随发布附带的署名文件。各设置的作用见[命令行](cli.md#assets)。 |
| `navigation` | [`game navmesh`](cli.md#navmesh) 烘焙场景[导航网格](navbake3d.md)时使用的设置和代理类型：体素的 `cellSize` 和 `cellHeight`、`minRegionArea`、`maxEdgeLength`、`maxSimplificationError`、`maxVertsPerPoly`（3 到 12）、`detailSampleDistance`（不小于 `cellSize`）和 `detailSampleMaxError`，以及 `agents`，每种代理类型有唯一的 `name` 及其 `radius`、`height`、`maxSlope`（角度，小于 90）和 `maxClimb`。省略的尺寸取 navbake3d 的默认值，没有代理类型时烘焙一种名为 `default` 的代理类型。 |
| `tags` | 项目的 [Gameplay 标签注册表](tags.md)：`file` 为项目内以斜杠分隔的 1 版 YAML 标签注册表路径（如 `data/tags.yaml`）。省略时若项目根目录存在 `tags.yaml` 则自动使用。`game check` 会据此检查各玩法 YAML 文件中的标签，移动注册表文件时 `game mv` 也会同步更新 `tags.file`。 |
| `l10n` | 项目的本地化配置：`assetManifests` 为项目内以斜杠分隔且不重复的 1 版 YAML [本地化资源清单](l10n.md#资源清单)路径列表（如 `l10n/assets.yaml`）。`game check` 会校验每份清单、以错误报告缺失的变体文件，并以警告列出 `CheckMissing` 对照项目字符串表语言发现的缺失变体；`game mv` 会同步更新清单路径及清单内的变体路径；`game index` 会在 `game.index.yaml` 中索引它们。 |
| `libraries` | 除共享库外，`game library` 与 `game plugin add <name>` 还要读取的[库索引](library.md#多个库)：每项是索引文件的 https URL（纯 http 只接受回环地址），或从项目目录出发、指向索引文件或包含 `index.yaml` 的目录的规范、相对、以斜杠分隔的路径，且每项只列一次。共享库最先读取，除非列表写出了它的 URL，那时它在列出的位置读取。 |
| `packs` | 从[资源与插件库](library.md)安装的包，每项包含 `name`、`kind`（`asset`、`plugin` 或 `template`）、`packVersion`（不带前导 `v` 的严格语义化版本，如 `1.0.0`）、`sha256` 摘要、写入 `files` 的目录 `dir`、安装时新增的自动加载 `scenes` 和 `resources`，以及包所依赖的 `plugins`（引用 `plugins[].name`），这些条目都必须仍在文件中。`game library` 和编辑器的库面板负责写入它；两个包不能占用同一个文件或自动加载条目，若包引用了未在 `plugins:` 中列出的插件，则会拒绝安装并提示运行 `game plugin add`。 |
| `requireSigned` | 为 `true` 时拒绝安装发布者未签名的库包；不写时未签名的包会带警告安装。带签名的包无论如何都会校验（见[签名条目](library.md#签名条目)）。 |

`Parse` 会拒绝未知字段、其他版本、多余的 YAML 文档、重复名称、轴读取了却未声明的动作、未被自动加载的主场景、跳出项目目录的路径、属于其他平台的目标、越界的值，以及写入同一文件、覆盖 `game.yaml` 或某个目标读取的文件、或写入其他目标扫描目录的资源目标，并在错误里指明出错的字段。`Encode` 先校验 `File`，再按固定字段顺序输出 2 空格缩进的 YAML，`Parse` 读回后内容不变。手写时可以使用任意 YAML 风格并加注释；`game project fmt` 会把文件改写为规范形式，规范形式不保留注释。

### 资源交付

预设的 `delivery` 用于声明资源组放在哪里，适用于把游戏拆成多个包的平台（如小游戏）：

```yaml
export:
  presets:
    - name: wechat
      platform: minigame
      targets: [minigame_wechat]
      delivery:
        main: [boot, ui]
        subpackages:
          chapter1: [level1, level2]
        remote: [music]
        caps: { main: 4MiB, total: 30MiB }
```

`main` 列出主包中的资源组，`subpackages` 把每个分包名（除 `main` 之外、不含空白、控制字符或路径分隔符的单个目录名）映射到它的资源组，`remote` 列出从远程源获取的资源组；未列出的资源组留在 `main`。`caps` 设置主包（`main`）和全部包合计（`total`，不含 `remote`）的大小上限，可写整数字节数（如 `4194304`）或字节大小字符串（如 `4MiB`、`30MiB`、`512KiB`、`4MB`、`1024B`）；为 `0` 或省略表示不设上限。`Parse` 会拒绝空的资源组名、出现在多个位置的资源组、名为 `main` 或包含路径分隔符的分包名，以及负数上限。没有 `delivery` 的预设仍像以前一样构建单个包。在 `game release` 构建发布包时，每个预设的 `delivery` 会按目标平台摆放文件（小游戏目标把分包作为 `nsgo.yaml` 的 `minigame.subpackages` 交给 `nsgo build`，由它摆放分包、在 `game.json` 中声明并在检查包体限制之前完成；小程序目标在构建后把分包移到 `subpackages/<name>/` 并把 `subPackages` 写入 `app.json`；Web 和原生目标把分包折叠回 `main`，远程资源连同 `remote.yaml` 导出到远程目录），并在超出 `caps` 时失败且列出每个包中最大的文件。

## 规划生成资源

项目根目录可以放置可选的 `assets.plan.yaml`，记录仍需完成的资源。把条目分成批次后，一个审批即可覆盖该批次的花费。每个条目写明媒体类型、目标路径、优先级和可选的占位资源。

```yaml
version: 1
batches:
  - id: characters
    approval: ana
    assets:
      - id: hero
        kind: model
        target: art/hero.glb
        priority: high
        placeholder: art/hero-placeholder.png
```

`project.ParseAssetsPlan` 会拒绝未知字段、重复 ID、绝对路径、不支持的优先级或媒体类型、归属未知工具的生成器命令，以及超过 `maxRetries + 1` 的 `attempts`。`project.EncodeAssetsPlan` 写入规范格式和公开的 schema 头；`project.UpdateAssetsPlanItem` 修改单个条目并保留文件中的注释。生成器写法和审批状态见[格式](formats.md#资源计划)。

### 运行时内存

`runtime.memory.limitMB` 把平台名（`macos`、`ios`、`android`、`web` 以及其他导出平台）映射到以 MB 为单位的 Go 软内存限制，`runtime.memory.gcPercent` 设置 Go GC 目标百分比，取值 0 到 1000：

```yaml
runtime:
  memory:
    limitMB:
      ios: 512
      android: 768
    gcPercent: 80
```

在启动时、加载大型资源之前调用 `File.ApplyRuntime()` 应用这些设置：它设置游戏所运行平台的限制（`darwin` 上为 `macos`，`js` 上为 `web`，其余为 `GOOS` 名称），该平台没有条目时不改变限制。`Parse` 会拒绝未知平台、小于等于 0 的限制以及超出范围的 `gcPercent`。

### 命名导出预设、特性标签与覆盖

多个导出预设可以指向同一平台，只要为共用该平台的每个预设设置唯一的 `name`（例如 `steam-demo` 与 `steam-full`）。每个预设都可以声明自定义 `features`、Go 构建 `tags`（与 `release` 一起合并写入 `GOFLAGS`），以及相对项目根目录、以斜杠分隔的 `include` / `exclude` 资源通配模式（支持 `**` 与 `path.Match` 通配符）。顶层 `overrides` 以内置平台/构建特性（`desktop`、`mobile`、`web`、任意平台或目标名、`debug`、`release`）或预设自定义特性为键，保存按特性顺序合并到基础配置上的局部 `game.yaml` 节：

```yaml
export:
  presets:
    - name: steam-demo
      platform: macos
      features: [demo, desktop]
      tags: [demo]
      exclude: [levels/act2/**]
    - name: android-lite
      platform: android
      features: [mobile, lite]
overrides:
  mobile:
    display:
      mode: expand
  lite:
    audio:
      master: 0.7
```

`Parse` 会拒绝共用同一平台却未设 `name` 的预设、含空白或路径分隔符的名称、重复名称、`overrides` 中的未知特性或未知字段、重复或非法的特性名与 Go 构建标签（仅允许 `[A-Za-z0-9_.]`），以及格式错误或越出项目的模式。

运行时，调用 `project.Features()` 与 `project.HasFeature("demo")` 可查询当前构建生效的平台、目标、构建模式（`debug` 或 `release`）以及预设特性标签。调用 `gameProject.For(project.Features())` 可按特性顺序获得合并后的 `*project.File`，且不会修改基础配置。`go tool game release -preset <name>` 会生成不含 `//go:build` 约束的 `internal/buildfeatures/features.go`、通过 `-ldflags` 注入预设特性、将预设 `tags` 合并到 `GOFLAGS`、对清单与打包 `resources/` 应用 `include` / `exclude` 过滤，并把每个命名预设输出到各自子目录（`<output>/<name>`）。`go tool game assets -preset <name>` 也会在构建资源与生成清单时应用相同的 `include` / `exclude` 过滤。

## 在游戏中读取

游戏把 `game.yaml` 嵌入程序，并在启动时解析一次：

```go
//go:embed game.yaml
var gameYAML []byte

var gameProject = project.MustParse(gameYAML)

func main() {
	nsgo.Run(Root,
		nsgo.WindowSize(gameProject.WindowSize()),
		nsgo.WindowConstraints(gameProject.WindowConstraints()),
		nsgo.Appearance(gameProject.Appearance()),
	)
}

func Root(cx *core.Scope) core.Node {
	desktop.SetTitle(cx, gameProject.Title())
	// ...
}
```

`nsgo.Run` 没有设置标题的选项，因此由根组件用 `desktop.SetTitle` 设置标题：`Title()` 是 `window.title`，没有时为 `name`。

文件的其余部分应用到游戏自己的对象上：

- `Viewport()` 返回 `display` 对应的 `screen.Viewport`，没有 `display` 时返回 false。
- `BindInput(actions)` 把输入映射绑定到 `input.Actions`，替换同名动作的绑定，保留其他绑定，例如随代码计算出的布局而定的绑定。`Region(action)` 返回绑定到某个动作的第一个区域，游戏在那里绘制屏幕上的控件。
- `ConfigureMixer(mixer)` 为 `sound.Mixer` 设置默认主音量、各总线的默认音量（`SetDefaultMaster`、`SetDefaultVolume`）和 DSP 链。玩家设置过并由混音器保存在存储中的音量优先于默认值。没有效果的总线保留游戏在代码中设置的效果链，就像没有绑定的动作保留其绑定一样。运行时效果链只应用于通过 `Music.Play` 播放或用 `Mixer.LoadEffect` 加载的内存中 16-bit PCM WAV 和 Ogg Vorbis 来源；其他来源不加效果播放，并按分组输出一条日志（见 [sound](sound.md)）。`convolution` 效果要等 `LoadImpulseResponses(fsys)` 读取其脉冲响应后才会加入效果链；`Check` 会在 `convolution.ir` 所在行报告缺失或无法读取的脉冲响应。
- `ConfigurePhysicsWorld(world)`、`ConfigureRigidWorld(world)` 与 `ConfigurePhysics3DWorld(world)` 将 `physics.gravity2D`、`physics.gravity3D` 和求解器迭代次数应用到 `physics.World`、`physics.RigidWorld` 与 `physics3d.World`。`PhysicsLayerTable()` 和 `PhysicsSettings()` 将 `physics:` 转换为 `sceneformat.ParseWith` 与 `sceneformat.BuildPhysics` 使用的类型，`Physics.LayerBit(name)`、`Physics.LayerMask2D(names...)`、`Physics.LayerMask3D(names...)` 则便于在 Go 代码中解析具名碰撞层。
- `NewResolver(fsys)` 返回以项目根目录为根的 `fs.FS` 上的 `Resolver`，它从项目自己的文件中加载场景引用的内容：精灵图集、场景文件、材质、物理材质，以及瓦片地图引用的 YAML 图块集和 Tiled、LDtk 地图。它就是 `sceneformat.Build` 和 `sceneformat.BuildPhysics` 接受的 `sceneformat.AssetResolver`、`SceneResolver`、`MaterialResolver`、`PhysicsMaterialResolver` 和 `FileResolver`（`ReadFile`），并为编辑器的资源浏览器列出项目的图集（`AtlasNames`）。场景按 `game check` 的方式指定图集（`NearestAtlases`）：图集 JSON 文件去掉 `.json` 后、从项目根目录算起的路径，或其基本名；有多个匹配时离场景最近的那个胜出（`ForScene` 返回针对某个场景的解析器），图像按其 `meta.image` 从项目中该文件旁边读取。图块集和地图通过 `ReadFile` 读取，与 `sceneformat.FSAssets` 的读取方式相同。图集只列出和加载一次，直到 `Refresh`；场景文件和 `ReadFile` 读取的文件每次请求都重新读取。名称匹配不到任何图集时，`Atlas` 返回的错误，以及 `sceneformat.Build` 为引用它的对象返回的错误，都可以用 `errors.Is` 匹配 `project.ErrAtlasNotFound`（也匹配 `fs.ErrNotExist`）；名称有歧义或图集加载失败时不匹配。`AtlasNamed`、`SkipDir` 和 `IsAtlasJSON` 是遍历和按名称查找与 `game check` 共用的规则：哪些名称指向某个图集文件、跳过哪些目录、哪些 JSON 文件是图集。
- `LoadAutoloads(fsys)` 从以项目根目录为根的 `fs.FS`（例如 `embed.FS`）读取每个自动加载的场景和资源，场景会按场景文档解析并校验（包括对照 `physics.layers` 校验具名物理层）；遇到第一个缺失或无效的文件即返回错误。`Loaded.Main()` 是主场景。

## game.yaml 与 nsgo.yaml

NSGo 自己的 `nsgo.yaml` 与 `game.yaml` 放在同一目录，其中部分设置与 `game.yaml` 重复。这些设置由 `game.yaml` 负责，`nsgo.yaml` 跟随：

| nsgo.yaml | game.yaml |
| --- | --- |
| `name`、`id`、`version` | `name`、`id`、`appVersion` |
| `appearance` | `window.appearance` |
| `build.output`、`build.targets` | `export.output`、按顺序排列的各预设中的跨宿主目标（仅含 Apple 目标的项目则保留全部目标） |

`SyncNSGo` 把这些字段写入 `nsgo.yaml`，在存在跨宿主目标时将 `build.targets` 过滤为所有宿主都能构建的目标（省略 Apple 目标和 `android_x64`），使普通 `nsgo build` 在 Linux 和 Windows 上也能成功，同时保留它的其他字段（`dev`、`icon` 等）和注释；`CheckNSGo` 报告每个不一致的字段，对 `build.targets` 同时接受跨宿主子集和完整的预设目标列表。两者都与 NSGo 一样，把空的 `build:` 字段视为没有构建设置。只读取该文件的工具使用 `ParseNSGoSettings` 或 `ReadNSGoSettings`，它们返回去除首尾空白的 `name`、`id`、`version`、`dev.target` 和 `build.output`/`build.targets`，并忽略其他字段；`ValidDevTarget` 接受 `nsgo dev -target` 接受的目标。`nsgo.yaml` 的其余内容仍由 NSGo 负责。

## game project 命令

```sh
go tool game project check [dir]
go tool game project [-check] fmt [dir]
go tool game project [-check] sync [dir]
go tool game project targets [dir]
```

- `check` 一次报告项目的全部问题（`project.Check`）：无法解析的 `game.yaml`、与它不一致的 `nsgo.yaml`、缺失或无效的自动加载文件，以及已安装包写入但已缺失的文件。
- `fmt` 把 `game.yaml` 改写为规范形式；加 `-check` 时不改写，文件不规范则报错。
- `sync` 把 `game.yaml` 负责的字段写入 `nsgo.yaml`，文件不存在时会创建；加 `-check` 时不改写，两者不一致则报错。修改 `game.yaml` 后运行它。
- `targets` 以逗号分隔输出各导出预设的构建目标，可直接传给 `nsgo build -target`。

`dir` 是项目根目录，省略时为当前目录。在项目中，`go tool game project` 无需安装 `nsgo` 即可运行同一命令。检查不通过时以 1 退出；调用方式错误时（例如对 `check` 或 `targets` 使用 `-check`，或把 `-check` 写在动词之后）以 2 退出。

## 从版本 1 迁移到版本 2

`game.yaml` 版本 2 用顶层的 `plugins:` 列表（每项包含 `name` 与 `module`）取代了旧的 `editor.plugins` 字符串列表，并移除了 `editor:` 节。`project.Parse` 仍会读取版本 1 文件并在内存中升级：移除 `editor` 节，`editor.plugins` 中的每个名称都成为一项 `plugins:`，视为在项目自身模块中手写接入的插件；由于 `Parse` 无法读取 `go.mod`，模块路径取项目的 `id`。版本 1 文件中原本会被拒绝的错误仍会被拒绝，例如未知字段或顶层 `plugins:`；`project.Encode`、编辑器的保存以及所有写入 `game.yaml` 的工具都写出版本 2。对版本 1 文件，`game check` 不检查生成的插件文件。保留版本 1 支持是为了尚未迁移的项目，以及固定在只能读取版本 1 的引擎上的模板；`game migrate` 会用每个插件真正的模块路径改写文件。

在项目目录中运行 `go tool game migrate [dir]` 即可就地升级：

```sh
go tool game migrate           # 将当前目录的 game.yaml 就地升级为规范的 v2
go tool game migrate -check    # 在 CI 中检查是否仍为 v1（需要迁移时以 1 退出）
```

对于 `editor.plugins` 中的每个插件名，`game migrate` 会先检查已导入的 Go 模块中是否有某个模块的 `plugin.yaml` 声明了同名插件，若有则记录其模块路径；否则记录项目自身 `go.mod` 的模块路径（手写接入的项目内置插件）。迁移后会移除变空的 `editor` 节，且对已是版本 2 的文件重复运行保持幂等。如果项目之前用旧版 `game generate editor` 生成过手写声明 `var editorPlugins []editor.Plugin` 的 `editor.go`，请删去该声明并运行 `go tool game plugin sync`，交由 `editor_plugins_gen.go` 维护。

## 在编辑器中

`Editor.OpenProject(path)` 打开一个 `game.yaml` 或包含它的目录，并打开其中指定的主场景，同时清空撤销历史。`EditProject(label, edit)` 修改项目的副本，校验通过后才采用，并作为一个可撤销的步骤。`SaveProject()` 以规范形式写入项目，并同步旁边的 `nsgo.yaml`。工具栏的“Save”按钮在项目被编辑过时会先于场景保存项目，即使场景没有可保存到的文件；未编辑的 `game.yaml` 保持原样，注释也会保留。`SetPluginEnabled(name, on)` 以同样的可撤销步骤向 `plugins:` 添加或从中移除插件条目，且不会改写生成的插件文件，因此在项目设置中关闭插件并撤销无需重新编译（需要更新 `plugins_gen.go` 与 `editor_plugins_gen.go` 时再运行 `game plugin sync`）。设置了 `Editor.ProjectAssets` 时，打开项目会把编辑器的解析器换成项目目录上的 `project.Resolver`，使项目的场景用它自己的图集绘制；`OpenProjectScene(path, scene)` 打开项目时用它的另一个场景代替主场景。在命令行中运行 `go tool game editor <dir>` 就是这样打开项目的，项目有自己的编辑器命令时则通过该命令打开（`game generate editor`，见[命令行](cli.md#generate)）。`MoveFile(from, to)` 移动项目中的文件并改写指向它的引用（见下文“稳定引用”）。

## 游戏简报

将 `brief.yaml` 放在 `game.yaml` 旁即可共享游戏的设计意图。简报记录简介、美术方向和手感目标，可为简报本身、美术和手感章节以及单个目标设置依据。在游戏简报页面编辑这些值。试玩报告会保留已保存的依据，并将未测量的目标标为 `pending`。[游戏简报设置](editor.md#游戏简报与项目规则1026) · [试玩报告](playtest.md#无头运行与回放)

可选的 `assets` 章节设定编辑器“生成资源”界面检查候选资源时使用的限制；省略或为零的限制沿用编辑器默认值。该界面通过 `project.ParseBrief` 读取简报，因此未通过校验的简报会保留默认值，并在界面上显示错误。

| 键 | 限制 |
| --- | --- |
| `assets.art` | `pixelGrid`、`maxColors`、`outlineColors`、`minContrast`（WCAG 对比度）以及预览背景 `backgrounds`（`id`、`label`、CSS `color`、`checker`） |
| `assets.models` | `maxTriangles`、`maxTextures`、`maxTextureSize`（像素）、`maxBounds`（世界单位） |
| `assets.tiles` | `tileSize`（像素，默认取 `pixelGrid`） |
| `assets.audio` | `targetLoudnessDB` 与 `maxPeakDB`（dBFS，不大于 0）、`toleranceDB` |

## 稳定引用

`refs.MergeIndex` 按路径对 `game.index.yaml` 做确定性的三方合并。独立新增和单边修改会合并；两条分支同时修改同一路径时返回 `IndexMergeConflict`，并暂时保留 ours 值，之后可运行 `game index` 重建索引。如果合并结果把同一个 UID 给了两个路径（例如两条分支把同一个文件移到不同位置），会保留 ours 中该 UID 的路径，并把另一个路径作为冲突报告，而不是直接失败。

文件之间通过路径互相引用：`game.yaml` 自动加载场景和资源、从文件和文件夹构建资源，并记录已安装库包的目录（`packs[].dir`）；场景继承或实例化其他场景并引用材质、glTF 模型、Tiled 和 LDtk 地图以及 YAML 图块集，YAML 图块集引用它的图片，材质引用纹理，Tiled 和 LDtk 文件引用各自的图块集和图片（Tiled 图块集可以是 `.tsj` 或 `.json`），`.gltf` 模型引用它存放在单独文件中的缓冲区和图片（按 glTF 的写法做百分号编码），精灵图集在 `meta.image` 中引用它的页面图片。`game/tooling/refs` 包让这些引用在文件改名或移动后依然有效。它通过 `project` 包（`project.PathRefs`）读取 `game.yaml` 中的路径，因此无法通过校验的 `game.yaml` 会被报告，修好之前不会移动任何文件。

每个场景文件和资源文件的文件头里都有一个稳定 ID，即 `uid`：只写入一次、此后不再改变，因此会跟着文件一起移动：

```yaml
version: 2
uid: 4kq0w8m2c7d9x
name: Cave
```

uid 由 13 个字符组成，取自 `0`-`9` 和去掉 `i`、`l`、`o`、`u` 的 `a`-`z`（`resource.NewUID`），`sceneformat` 和 `resource` 会拒绝其他取值；空的或为 null 的 `uid` 视为没有 uid，`game index` 会就地填上。uid 在同一项目内唯一：两个项目（例如由同一模板创建的两个游戏）可以共用同一个 uid，因为它们各有自己的索引。项目索引 `game.index.yaml` 位于 `game.yaml` 旁边，记录工具上一次看到的各文件位置：每个场景文件和资源文件记录路径和 uid，引用指向的其他文件（如图片或 Tiled 地图）记录路径和内容的 SHA-256。索引由工具维护，按路径排序，只有文件变化时才会变化；请把它和它描述的文件一起纳入版本控制。

```yaml
# The stable IDs of this project's files, kept by game index, game mv and the editor. Keep it in version control.
version: 1
files:
  - path: art/stone.png
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
  - path: materials/stone.material.yaml
    uid: 4kq0w8m2c7d9x
```

- `go tool game mv <from> <to>` 移动或重命名一个文件或目录，改写所有指向被移动内容的引用（包括被移动的 Tiled 或 LDtk 文件中相对自身书写的路径），并更新索引。`-dry-run` 只打印将要做的修改而不实际执行。编辑器中的 `Editor.MoveFile(from, to)` 做同样的事，并同时更新当前打开的场景、项目和动画片段，未保存的编辑也会保留；编辑器文件浏览器中的“Move”按钮调用的就是它。编辑器中的一次移动是一个可撤销的步骤：撤销会把文件移回原处，把移动改写过的每个文件（包括索引）逐字节恢复原样，删除移动时新建的索引，移动时新建的目录如果因此变空也会被删除；重做会再移动一次。移动之后又被改过的文件只把引用改写回去；移动没有碰过的文件（例如原本就指向目标路径的文件）保持不变。如果磁盘上新出现的文件挡住了这一步，这一步保持原样，状态栏会说明原因。
- `go tool game index` 给每个还没有 uid 的场景文件和资源文件加上 uid（写在 `version` 之后的一行）；把指向“未经工具移动的文件”的引用改到文件的新路径；给保留了原文件 uid 的副本换一个新 uid；然后写出索引。首次使用时运行一次，之后每次手动或用 Git 移动文件后再运行。
- `go tool game check` 会对指向已不存在文件的引用报错，给出引用所在的文件和行号；如果索引能重新找到该文件，还会说明它移到了哪里：即现在持有索引中旧路径对应 uid 的场景或资源文件，或者扩展名和内容都相同的唯一另一个文件。

```
scenes/room.scene.yaml:10: material "materials/stone.material.yaml": not found; it moved to "materials/rock.material.yaml"; run game index to update the reference
```

引用是原地改写的：保留原有的引号，文件其余部分（包括注释和格式）逐字节不变，因此一次移动在代码审查中只显示它改动的那几行。会导致引用失效的移动会在做任何修改之前被拒绝：引用会指到项目根目录之外、引用跨多行书写、引用所在的场景无法解析，或在不移动包目录（`packs[].dir`）的情况下单独移动已安装包 `packs[].files` 中记录的文件或子目录。场景中的图集、图块集和预制体名称是由游戏的解析器查找的名称而不是路径，因此不会被改写；对象的 `mesh` 也不会被改写，它指代内置的基本形体；对象的 `modelNode` 和 `modelMesh` 同样不会被改写，它们指代模型文件内部的部件（[scenemodel](scenemodel.md)）。热重载着色器材质（`hotreload.MaterialDef`）中的着色器和纹理路径同样不会被改写，因为它们相对于游戏在运行时交给重载器的资源目录（在 `game dev` 下默认是 `resources`），而不是项目根目录。`game assets` 写出的路径（`assets` 目标的 `out`、`cache` 以及清单的 `in` 文件夹）在移动时会被改写，但可以暂不存在，也不会列入索引；文件夹（包括已安装包的目录）同样不列入。只改变大小写的重命名（例如把 `a.png` 改为 `A.png`）在不区分大小写的文件系统上同样可用。

## 起手模板与示例

起手模板和四个示例游戏（`caverun`、`cryptquest`、`slidegem`、`starburst`）都把设置放在 `game.yaml` 中：每个项目都有窗口设置，用到时还包括虚拟分辨率、输入映射、音频总线和导出预设。Cave Run 还通过它自动加载关卡。每个项目都有一个测试，检查 `game.yaml` 是规范形式，并且 `nsgo.yaml` 与它一致。它们也都建立了索引：Cave Run 的 `game.yaml` 和地图引用了文件，因此带有 `game.index.yaml`；`game/tooling/refs` 中的一个测试会在 `game index` 要对示例或起手模板做任何修改时失败，所以移动或编辑它们引用的文件后，请在仓库根目录运行 `go run ./cmd/game index <dir>`。其余示例和起手模板没有场景文件或资源文件，也不引用任何文件，因此在游戏加入这类文件之前没有需要索引的内容。
## Steam Deck

`game.yaml` 中的 `window.fullscreen` 是可选布尔值。省略时保留平台默认行为（桌面端窗口化，Steam Deck 上默认全屏）；显式设置为 `true` 或 `false` 时，在所有平台上都按该启动策略执行。

当桌面端构建运行在 Steam Deck 上（`steamworks.Client.RunningOnSteamDeck()`）时，`project.File` 提供了一组辅助方法，无需单独维护另一份 `game.yaml` 即可默认以 Deck 原生的 `1280×800`（`SteamDeckWidth` × `SteamDeckHeight`）全屏启动：

- `WindowSizeFor(steamDeck)` 在 Deck 上返回 `(1280, 800)`，在其他设备上返回 `WindowSize()`。
- `WindowConstraintsFor(steamDeck)` 在 Deck 上放宽 `NoResize` 及冲突的最小/最大尺寸限制，确保窗口能够铺满 `1280×800`。
- `FullscreenFor(steamDeck)` 在 `window.fullscreen` 显式设置时返回该值，省略时返回 `steamDeck`。
- `ApplyWindow(cx, steamDeck)` 在 Deck 上按需放宽约束并将窗口尺寸设为 `1280×800`，并在 `FullscreenFor(steamDeck)` 为真时调用 `cx.SetFullScreen(true)`。使用 `screen.Video` 持久化显示设置的游戏，也可以用 `WindowSizeFor(onDeck)` 初始化 `Video.NativeWindowSize`，并用 `FullscreenFor(onDeck)` 设置首次启动的 `save.DisplaySettings.Fullscreen` 默认值。

关于 Steam Deck 按键图标、Steam 屏幕键盘、Steam Input 动作集（`game steam actions`）以及 Deck 验证清单，请参阅 [input](input.md#steam-deck)、[gameui](gameui.md)、[steamworks](steamworks.md#steam-input) 和 [发布到 Steam](steam.md#steam-deck-验证清单)。
