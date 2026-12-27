---
title: 文件格式
description: 游戏读写的每一种文件，附版本和可用示例。
group: 参考
order: 202
---

用这些包制作的游戏读写的每一种文件：它的文件名、它声明的版本、读写它的 Go 函数、说明其字段的指南，以及一个示例，让人或 AI 不读代码也能编辑它。

除了下文“JSON 文件”和“其他工具的格式”中列出的文件，游戏作者编写的文件都是 YAML。本页的每个示例都由测试检查：YAML 示例是其格式的规范形式，即其编码器写出的字节，加载再保存后不变，所以没有一个示例含有格式会拒绝的键或会被改写的排版；JSON 和 Yarn 示例能被该格式的读取函数加载。

## 每种 YAML 格式的共同规则

- **版本。** 文档顶层的 `version` 键是一个整数，表示文档采用该格式的哪个版本；模组清单中这个键叫 `manifestVersion`。缺少它、写成 `version: 0` 或版本比代码能读的更新的文件都会被拒绝。
- **严格的键。** 格式未定义的键会被拒绝，文件中的第二个 YAML 文档和重复给出的键也一样，错误会指出文件、行号和字段并说明如何修复（[错误](errors.md)）。
- **唯一的规范形式。** 保存时按固定顺序写出键，对本身没有顺序的内容排序，并且不写时间戳或随机 ID，因此同一个值总是得到相同的字节，规范形式的文件加载再保存后不会改变。手写文件第一次保存时会丢掉注释并把排版改写成规范形式；此后每次保存只改动真正变化的部分。
- **Schema。** 已发布 JSON Schema 的格式在编码器写文件时会在首行写明它，数据表的列还可以用按行类型生成的 Schema 校验，因此编辑器在编写时就能补全和检查（[YAML 文件的 Schema](schemas.md)）。

## 项目与资源

<!-- format: project -->
### 项目文件

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 项目根目录的 `game.yaml` | `version: 2`，或 `version: 1`（读取后在内存中升级） | `project.Parse`、`project.Encode` | [项目文件](project.md)；Schema 为 `https://nsgo.games/schemas/game.v1.json`、`https://nsgo.games/schemas/game.v2.json`（音频总线效果亦支持由 `sound.RegisterEffect` 提供的 `custom` 分支 `{type: <插件>.<名称>, params: {...}}`） |

```yaml
version: 2
name: Cave Run
id: dev.nsgo.game.examples.caverun
appVersion: 0.1.0
window:
  title: Cave Run
  width: 960
  height: 540
display:
  width: 320
  height: 180
  mode: fit
autoload:
  mainScene: title
  scenes:
    - name: title
      path: scenes/title.scene.yaml
```

<!-- format: project#brief -->
### 游戏简报

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 项目根目录的 `brief.yaml` | `version: 1` | `project.ParseBrief`、`project.EncodeBrief` | [编辑器](editor.md#游戏简报与项目规则1026)；Schema 为 `https://nsgo.games/schemas/brief.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/brief.v1.json
version: 1
pitch: 'A short, tense dungeon platformer: a knight with one sword and three hearts dives through five floors, each ending in a door that only opens once its lever is found.'
genre: [2D platformer, action]
tags: [dungeon, pixel-art]
platforms: [desktop, 'phones, touch', web]
artDirection: 16 px pixel art, 4-colour shading, cold stone with warm torch light. No outlines on tiles; 1 px dark outline on characters.
feel:
  summary: Snappy, forgiving jumps (coyote time). A first-time player clears floor 1 in under a minute and dies 2–4 times on floor 3.
  targets:
    - metric: median_time
      scene: floor_01
      summary: first-time player clears floor 1 in under a minute
      unit: s
      max: 60
    - metric: deaths
      scene: floor_03
      summary: 2–4 deaths on floor 3
      min: 2
      max: 4
assets:
  art:
    pixelGrid: 16
    maxColors: 4
    outlineColors: 1
  audio:
    targetLoudnessDB: -14
```

简报中的美术方向也是编辑器生成资源时共享的风格锚点。生成图片和声音的提示会在资源类型的构图约束前追加确定性的风格摘要，使独立的生成器调用保持同一方向。参考字节集成可以使用 `editor.AssetReferenceHash` 记录实际提交字节的小写 SHA-256 摘要。

<!-- format: project#assets-plan -->
### 资源计划

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 项目根目录的 `assets.plan.yaml` | `version: 1` | `project.ParseAssetsPlan`、`project.EncodeAssetsPlan`、`project.UpdateAssetsPlanItem` | 按审批批次记录待制作的图片、声音、模型和动画；schema `https://nsgo.games/schemas/assets-plan.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/assets-plan.v1.json
version: 1
batches:
  - id: characters
    approval: ana
    approvalState: approved
    assets:
      - id: hero
        kind: model
        target: art/hero.glb
        priority: high
        placeholder: art/hero-placeholder.png
        notes: full-body rig
        status: placeholder
        generator: editor mesh-gen
        maxRetries: 2
        attempts: 1
      - id: crate
        kind: texture
        target: art/crate.png
        priority: low
        generator: kiln texwood -seed 3
```

`assets.plan.yaml` 的批次可包含 `approvalState`：`pending`、`approved` 或 `rejected`。省略时表示已批准，与该字段出现之前的含义相同。工具只在批次已批准时运行其中会花钱的生成器；未批准批次中规划的目标，编辑器拒绝生成。

资源条目可包含 `status`（`planned`、`placeholder`、`generating`、`picked` 或 `imported`）、`generator`、非负的 `maxRetries`、`attempts` 与 `reuse` 计数，以及 `fallbackReason`。`attempts` 跨多次工具运行累计生成器的运行次数，工具每开始一次运行就加一。它最多为 `maxRetries + 1`；用完次数且不是 `picked` 或 `imported` 的条目即已放弃。`fallbackReason` 只说明为什么发布占位资源。

`generator` 是一行命令，第一个词指明拥有并运行它的工具。其后的词按 shell 的规则切分，但不经过 shell：引号和反斜杠用于组合词，未加引号的 `|`、`&`、`;`、`<`、`>`、`` ` ``、`$`、`(`、`)`、`*` 和 `?` 会被拒绝。`project.ParseAssetsPlanGenerator` 解析一行命令，加载器拒绝其他第一个词。

| 第一个词 | 写法 | 由谁运行 |
| --- | --- | --- |
| `kiln` | `kiln <command> [args...]` | `kiln plan -fulfil`，仅限不访问付费或网络服务的 kiln 命令 |
| `editor` | `editor <server>`，指定 Settings > Tools 中的一个生成服务器 | 编辑器中的人或代理，且批次已批准 |
| `plugin` | `plugin <plugin-id> [args...]` | 仅由该 ID 的编辑器插件运行 |

工具跳过不归它所有的生成器条目。`project.UpdateAssetsPlanItem` 原地修改一个条目，保留注释、键顺序和未改动的值；在编辑器中挑选生成的候选时，用它把指向该资源的条目标记为 `picked`，并与挑选合为同一个可撤销步骤。

<!-- format: tooling/templatemeta -->
### 模板清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 项目模板目录中的 `template.yaml`，由 `game new` 与编辑器读取 | `version: 1` | `templatemeta.Parse`、`templatemeta.Encode` | [模板](templates.md#模板清单)；Schema 为 `https://nsgo.games/schemas/template.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/template.v1.json
version: 1
id: puzzle2d
title:
  en: Puzzle
  zh: 解谜
summary:
  en: 'A 2D grid puzzle: slide a spark to light every lamp'
genre: puzzle
dimension: 2d
orientation: portrait
players:
  min: 1
  max: 1
  local: true
inputs: [keyboard, touch]
platforms: [desktop, web, mobile]
controls:
  en: Arrow keys or swipes.
tags: [puzzle, grid]
```

<!-- format: editor#settings -->
### 编辑器设置

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 位于项目之外的用户配置目录中的 `editor.yaml`（`editor.DefaultSettingsPath`） | `version: 1` 或 `version: 2` | `editor.ParseEditorSettings`、`editor.EncodeEditorSettings`、`editor.MigrateEditorSettings` | [编辑器](editor.md#语言与外观设置921)；Schema 为 `https://nsgo.games/schemas/editor-settings.v1.json` 与 `https://nsgo.games/schemas/editor-settings.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/editor-settings.v1.json
version: 1
language: system
appearance: system
autoSave: true
viewportOverlays:
  - collision_shapes
  - connections
  - navigation
  - triggers
overlayLegend:
  - added
  - agent
  - changed
  - problem
  - removed
  - selection
shortcuts:
  view.frame: g
seenTips:
  - first_review.ask_selection
  - first_review.hold_b
  - first_review.keep_revert
agent:
  builtInProvider: Anthropic API
  builtInFormat: anthropic
  builtInEndpoint: http://127.0.0.1:8080/v1/messages
  builtInModel: local-main
  builtInFastModel: local-fast
  builtInCapabilities:
    local-fast:
      images: false
      toolCalls: true
  tools:
    game_delete_file: false
  mcpServers:
    - name: nsgo-game
      title: Running game · nsgo dev
      description: inspect and drive the live game
      command: go
      args:
        - tool
        - nsgo
        - mcp
      enabled: true
  weeklyRequestLimit: 300
  weeklySpendLimitUSD: 20
  privacy:
    sceneAndData: true
    viewportImages: true
    goSource: false
    artAndAudio: false
  approvedAutomations:
    - project: /home/you/games/dungeon-run
      sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
```

版本 2 新增 `agent.generators`，用于配置 MCP 资源生成器服务器（`images`、`sound`、`textures`、`models`、`animation` 与 `tiles`）：

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/editor-settings.v2.json
version: 2
language: system
appearance: system
agent:
  generators:
    - name: mesh-gen
      kind: models
      command: mesh-gen-mcp
```

<!-- format: editor#agents -->
### 本地智能体表

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 位于项目之外的用户配置目录中、`editor.yaml` 旁的 `agents.yaml`（`editor.DefaultAgentDefinitionsPath`） | `version: 1` | `editor.ParseAgentDefinitions`、`editor.EncodeAgentDefinitions` | [编辑器](editor.md#通过-agent-client-protocol-运行的本地智能体1935) |

`agents` 的每一行是一个本地智能体：`id`（小写字母、数字、`-` 和 `_`）、`label`、`bin`（可执行文件名或绝对路径）、`aliases`（与已连接 MCP 客户端名称匹配的其他名称）、`adapter`（`acp`、`claude` 或 `codex`）、`acp_args`（`acp` 必填：让智能体作为 ACP 服务器启动的参数）、`acp_fallbacks`（智能体在提示发出之前失败时依次尝试的参数组）、`login_args`、`model_flag`（启动时选择模型的参数）和 `explicit_only`（为 `true` 时，编辑器只在请求指名该行时运行它，从不把它当作第一个已安装的智能体来尝试）。各行按书写顺序保存，这也是编辑器依次尝试它们的顺序；`id` 与内置行相同的行会替换该内置行，`explicit_only` 也随之替换。

```yaml
version: 1
agents:
  - id: gemini
    label: Gemini CLI
    bin: /opt/gemini/bin/gemini
    aliases:
      - gemini-cli
    adapter: acp
    acp_args:
      - --acp
    acp_fallbacks:
      - - --experimental-acp
    model_flag: --model
  - id: goose
    label: Goose
    bin: goose
    adapter: acp
    acp_args:
      - acp
    login_args:
      - configure
    explicit_only: true
  - id: claude
    label: Claude Code
    bin: /usr/local/bin/claude
    adapter: claude
```

<!-- format: editor#permissions -->
### 编辑器 MCP 权限规则

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 位于 `game.yaml` 旁的 `permissions.yaml`（纳入 Git 追踪并与团队共享） | `version: 1` | `editor.ParsePermissions`、`editor.EncodePermissions` | [编辑器](editor.md#权限方案与-mcp-规则强制执行1010)；Schema 为 `https://nsgo.games/schemas/permissions.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/permissions.v1.json
version: 1
profile: balanced
rules:
  - action: edit
    patterns:
      - scenes/**
      - prefabs/**
      - data/**
    decision: allow
  - action: run
    patterns:
      - game check
      - playtests
    decision: allow
  - action: edit
    patterns:
      - game.yaml
      - brief.yaml
    decision: ask
  - action: code
    patterns:
      - '**/*.go'
    decision: ask
  - action: create
    patterns:
      - '**'
    decision: ask
  - action: delete
    patterns:
      - '**'
    decision: deny
  - action: run
    patterns:
      - shell
    decision: deny
```

<!-- format: editor#thread -->
### 智能体后台任务线程

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 项目根目录下的 `.nsgo/threads/<id>.thread.yaml`（默认 `default.thread.yaml`） | `version: 1` | `editor.ParseAgentThread`、`editor.EncodeAgentThread` | [编辑器](editor.md#后台任务列表排队与并行智能体请求1022) |

任务可以保存发送时的选区。可选列表 `selectionIds` 和 `selectionNames` 按选中顺序记录对象，`primarySelectionId` 指定主选对象。固定的选区属于任务的 `scene`。

```yaml
version: 1
id: default
scene: scenes/level_01.scene.yaml
tasks:
  - id: task-1
    number: 1
    title: slime_02 jumps the gap at x 360
    source: you
    startMode: queue
    state: running
    scene: scenes/level_01.scene.yaml
    selectionIds:
      - slime_02
    selectionNames:
      - Slime 02
    primarySelectionId: slime_02
    stepSummary: placing the jump arc
    editingObjects:
      - slime_02
  - id: task-2
    number: 2
    title: Coin pickup sound a little higher
    source: you
    startMode: queue
    state: queued
    startsAfterTaskId: task-1
```

<!-- format: editor#automations -->
### 编辑器自动化

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 位于项目根目录 `game.yaml` 旁的 `automations.yaml` | `version: 1` | `editor.ParseAutomations`、`editor.EncodeAutomations` | [编辑器](editor.md#智能体自动化1029)；Schema 为 `https://nsgo.games/schemas/automations.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/automations.v1.json
version: 1
automations:
  - id: level-check
    name: A level file changes
    enabled: true
    trigger:
      event: file_changed
      glob: scenes/level_*.scene.yaml
    instruction: runs game check and 5 playtests, reports only problems
  - id: review-brief
    name: You keep a review
    enabled: true
    trigger:
      event: review_kept
    instruction: updates the brief's open questions if the change answers one
  - id: new-prefab-example
    name: A new prefab is added
    enabled: true
    trigger:
      event: file_added
      kind: prefab
    instruction: writes its example scene and a test
  - id: before-export-mobile
    name: Before export
    enabled: false
    trigger:
      event: before_export
    instruction: checks frame time and memory on a low-end phone profile
  - id: nightly-balance
    name: Every night
    enabled: false
    trigger:
      event: daily
      time: "02:00"
    instruction: plays all floors 50 times and leaves a balance report
```

<!-- format: editor#usage -->
### 编辑器智能体用量

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 打开项目内的 `.nsgo/usage.yaml`（git 忽略，仅限用户） | `version: 1` | `editor.ParseUsageFile`、`editor.EncodeUsageFile` | [编辑器](editor.md#智能体设置页模型与连接工具用量与隐私10281030)；Schema 为 `https://nsgo.games/schemas/usage.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/usage.v1.json
version: 1
prices:
  claude-sonnet-4-6:
    inputPerMTok: 3
    cachedInputPerMTok: 0.3
    outputPerMTok: 15
week:
  weekStart: "2026-11-23"
  requests: 4
  inputTokens: 12000
  cachedInputTokens: 36000
  outputTokens: 2400
  estimatedCostUSD: 0.0828
threads:
  thread-1:
    requests: 2
    inputTokens: 6000
    cachedInputTokens: 18000
    outputTokens: 1200
    estimatedCostUSD: 0.0414
automations:
  level-check:
    requests: 2
    inputTokens: 6000
    cachedInputTokens: 18000
    outputTokens: 1200
    estimatedCostUSD: 0.0414
    todayDate: "2026-11-26"
    todayRuns: 2
    queuedByCap: 1
turns:
  - id: turn-1
    threadId: thread-1
    model: claude-sonnet-4-6
    inputTokens: 6000
    cachedInputTokens: 18000
    outputTokens: 1200
    estimatedCostUSD: 0.0414
    recordedAt: "2026-11-26T10:00:00Z"
```
<!-- format: importsettings -->
### 导入设置旁注文件

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 图片、声音、字体、模型或插件源文件旁边的 `<资源>.import.yaml`，如 `hero.png.import.yaml` | `version: 1` 或 `2` | `importsettings.Parse`、`importsettings.Encode` | [命令行](cli.md#assets)；Schema 为 `https://nsgo.games/schemas/import.v1.json`、`https://nsgo.games/schemas/import.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/import.v1.json
version: 1
image:
  filter: nearest
  slice:
    width: 16
    height: 16
    count: 6
  pivot:
    default: [0.5, 1]
    cells:
      - cell: 2
        pivot: [0.25, 0.75]
credit:
  author: Kenney
  license: CC0-1.0
  source: https://kenney.nl/assets/kenney-fonts
```

图像的 `format` 可以是 `project.TextureFormats` 中的任意格式（`rgba8`、`bc1`、`bc3`、`bc7`、`etc2`、`etc2-rgba`、`astc4x4`、`uastc`），`maxSize` 是 1 到 16384 像素的最长边（0 保持原尺寸），`targets` 把导出平台名映射到在该平台上替换图像设置的 `filter`、`format`、`maxSize`、`mipmaps` 和 `srgb`。模型可以列出 `clips`（每个源动画列一次，可以重命名，或按帧切成多个命名且互不重叠的 `slices`，并设置 `loop`）、`fps`、把 glTF 材质名映射到材质文件的 `materials`，以及 `skipNodes`。`Parse` 会拒绝未知平台或格式、超出范围的尺寸、为空或重叠的切片、重复使用的动画名，以及指向项目之外的材质路径。`scenemodel` 会应用 `materials`，用对应的材质文件绘制每个被映射的 glTF 材质；其他图像和模型字段目前只做记录和校验：`game assets` 与 `scenemodel` 尚不会应用它们。第 2 版为编辑器插件资源导入器新增了可选的 `plugin` 小节（`importer: "<plugin>.<id>"` 与按 key 排序的 `settings`）；第 1 版旁注文件保持不变并拒绝 `plugin`：

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/import.v2.json
version: 2
plugin:
  importer: skelkit.skeleton
  settings:
    premultiplied: true
    scale: 0.5
```

<!-- format: importsettings#source -->
### 生成资源来源旁注文件

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 生成资源旁边的 `<资源>.source.yaml`，如 `slime_frost.png.source.yaml` | `version: 1` 或 `version: 2` | `importsettings.ParseAssetSource`、`importsettings.EncodeAssetSource`、`importsettings.MigrateAssetSource` | [编辑器](editor.md)；Schema 为 `https://nsgo.games/schemas/source.v1.json` 与 `https://nsgo.games/schemas/source.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/source.v2.json
version: 2
kind: animation
files:
  - slime_frost.png
  - slime_frost.json
generator: pixel-gen
model: pixflux-1
prompt: ice slime, 16 px pixel art, 4-colour shading, 1 px dark outline, facing right
seed: 81515
references:
  - art/characters/slime.png
  - brief.yaml#art
license: pixellab-commercial-1.2
commercialUse: true
approvedBy: kim
sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
derivedFrom:
  asset: art/characters/slime.png
  sha256: fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210
```

版本 2 按六种生成器类型（`images`、`sound`、`textures`、`models`、`animation`、`tiles`）校验 `kind`，并要求 `files` 中的每项都是干净且不重复的项目相对路径；版本 1 旁注文件仍然可读，并可通过 `MigrateAssetSource` 升级。`sha256` 标识选中的主资源字节，`derivedFrom` 在生成变体或精修时标识父候选的字节。`files` 中列出的次要文件沿用旁注文件的许可证，没有各自的哈希，因此发布时的许可证检查无法发现 Pick 之后被替换或编辑的次要文件。为同一目标选中另一个候选时，新旁注文件不再列出的上一次选中的次要文件会在同一个可撤销步骤中删除。

<!-- format: tooling/refs -->
### 项目索引

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `game.yaml` 旁边的 `game.index.yaml`，由 `game index`、`game mv` 和编辑器维护（由 `nsgo-index` 按路径无冲突合并，冲突时可用 `game index -rebuild` 重建） | `version: 1` | `refs.ParseIndex`、`refs.EncodeIndex`、`refs.ResolveIndexMerge` | [稳定引用](project.md#稳定引用) |

```yaml
# The stable IDs of this project's files, kept by game index, game mv and the editor. Keep it in version control.
version: 1
files:
  - path: art/hero.png
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
  - path: scenes/room.scene.yaml
    uid: scene00000001
```

<!-- format: tooling/library -->
### 资源库包清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 资源包或插件包根目录的 `pack.yaml` | `version: 1` | `library.ParseManifest`、`library.EncodeManifest` | [资源与插件库](library.md)；Schema `https://nsgo.games/schemas/pack.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/pack.v1.json
version: 1
name: coins
kind: asset
packVersion: 1.0.0
description: A spinning coin.
license: CC0-1.0
files:
  - coin.png
autoload:
  resources:
    - name: coin
      path: coin.png
```

<!-- format: tooling/library#index -->
### 资源库索引

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 包库根目录的 `index.yaml` | `version: 1` 或 `2` | `library.ParseIndex`、`library.EncodeIndex`、`library.PublishPack`、`library.PublishPlugin`（`game library publish`） | [资源与插件库](library.md)；Schema `https://nsgo.games/schemas/library.v1.json` 与 `https://nsgo.games/schemas/library.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/library.v2.json
version: 2
packs:
  - name: dungeon-tiles
    kind: asset
    packVersion: 1.0.0
    description: Stone tiles.
    tags: [2d, tiles]
    license: CC0-1.0
    authors: [Jane Doe]
    source: b
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
plugins:
  - name: healthkit
    module: example.com/healthkit
    version: 1.2.0
    engine: '>=0.4.0 <0.5.0'
    description: Health component, ward panel and admit tool.
    tags: [gameplay, editor]
    license: MIT
    homepage: https://github.com/example/healthkit
    manifestSHA256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
```

版本 2 还增加了 `publishers`，每项有 `id`、`root` 公钥和可选的已签名 `revocations` 列表，并允许条目带 `publisher`、`certificate`、`signature` 和 `review`；这些字段由 `game library sign` 和 `game library revoke` 写入。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/library.v2.json
version: 2
publishers:
  - id: example
    root: ed25519:iojj3XQJ8ZX9UtstPLpdcspnCb8dlBIb83SIAbQPb1w=
    revocations: eyJib2R5IjoiZXlKbWIzSnRZWFFpT2pFc0luQjFZbXhwYzJobGNpSTZJbVY0WVcxd2JHVWlMQ0p6WlhGMVpXNWpaU0k2TVN3aWFYTnpkV1ZrUVhRaU9qRTNPVFl4TmprMk1EQXNJbXRsZVhNaU9sdGRMQ0prYVdkbGMzUnpJanBiSWpKak1qWmlORFppTmpobVptTTJPR1ptT1RsaU5EVXpZekZrTXpBME1UTTBNVE0wTWpKa056QTJORGd6WW1aaE1HWTVPR0UxWlRnNE5qSTJObVUzWVdVaVhYMD0iLCJzaWduZXIiOiIzNDc1MGY5OGJkNTlmY2ZjIiwic2lnbmF0dXJlIjoiOStBWWNFUUFsTkpZT2JxNW5nQ2IxcTZycDh3RG4zRS9Nb1VneDE2R0xWS29halpwYkFpRHFkUkM1dU15WlZnbWZQVHZMOXNpdC9qSytpemF2Sm1DRHc9PSJ9
packs:
  - name: dungeon-tiles
    kind: asset
    packVersion: 1.0.0
    description: Stone tiles.
    tags: [2d, tiles]
    license: CC0-1.0
    source: b
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
    publisher: example
    certificate: eyJib2R5IjoiZXlKbWIzSnRZWFFpT2pFc0luQjFZbXhwYzJobGNpSTZJbVY0WVcxd2JHVWlMQ0pyWlhraU9pSm5WR3d6UkhGb09VWXhPVmR2TVZKdGR6QjRLM3BOZFU1cGNFY3dOMnBsYVZobVdWQlhOQzlLY3pWUlBTSXNJbTV2ZEVKbFptOXlaU0k2TVRjNU5qQTRNekl3TUN3aWJtOTBRV1owWlhJaU9qRTROVGt5TkRFMk1EQjkiLCJzaWduZXIiOiIzNDc1MGY5OGJkNTlmY2ZjIiwic2lnbmF0dXJlIjoiaEZOejk0ZTkvVVBzWU5Ec2luZkxtWk5CODVlZEptaWsyNkZwS1hGdjQ1YWloV3Jjc2FoazhZdHVUVm0rU3NpNEVSelRiSTZ4bm1OdnhRTjJvUnJlQmc9PSJ9
    signature: eyJib2R5IjoiZXlKbWIzSnRZWFFpT2pFc0luQjFZbXhwYzJobGNpSTZJbVY0WVcxd2JHVWlMQ0p1WVcxbElqb2laSFZ1WjJWdmJpMTBhV3hsY3lJc0ltdHBibVFpT2lKaGMzTmxkQ0lzSW5CaFkydFdaWEp6YVc5dUlqb2lNUzR3TGpBaUxDSnphR0V5TlRZaU9pSTVaamcyWkRBNE1UZzROR00zWkRZMU9XRXlabVZoWVRCak5UVmhaREF4TldFelltWTBaakZpTW1Jd1lqZ3lNbU5rTVRWa05tTXhOV0l3WmpBd1lUQTRJaXdpYzJsbmJtVmtRWFFpT2pFM09UWXlOVFl3TURCOSIsInNpZ25lciI6IjZhMzgwM2Q1ZjA1OTkwMmEiLCJzaWduYXR1cmUiOiJXSVVvaFVIT0lwaksxSm52TDRrUTBtbEFpZStBaHVXU0FJT2VMcU0zaW1UaWJJcUFUQjBtSEdUaEtKUFU4clk4a3dDc3h0bUliNWFUNER5Tyt2L1VEUT09In0=
    review: community
```

<!-- format: tooling/library#trust -->
### 资源库信任状态

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 项目中的 `.game/library-trust.yaml`，由 `game library install` 和编辑器的资源库面板写入 | `version: 1` | `library.ParseTrustState`、`library.EncodeTrustState` | [资源与插件库](library.md#签名条目) |

```yaml
# Written by game library: the newest revocation list seen of each publisher root.
version: 1
revocations:
  - root: 34750f98bd59fcfc
    publisher: example
    sequence: 1
```

<!-- format: l10n -->
### 本地化资源清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `assets.yaml` | `version: 1` | `l10n.ParseAssetManifest`、`l10n.EncodeAssetManifest` | [l10n](l10n.md) |

```yaml
version: 1
base_locale: en
assets:
  ui/title_banner.png:
    en: ui/title_banner.png
    zh-Hans: ui/title_banner.zh-Hans.png
  voice/intro.wav:
    en: locales/en/voice/intro.wav
    ja: locales/ja/voice/intro.wav
groups:
  voice:
    - voice/intro.wav
```

<!-- format: l10n#strings -->
### 本地化字符串表（YAML）

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 每种语言一个 `.yaml` 文件，如 `locales/en.yaml` | `version: 1` | `l10n.ParseYAML`、`l10n.EncodeYAML`、`l10n.Catalog.LoadYAML` | [l10n](l10n.md) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/l10n.v1.json
version: 1
locale: en
strings:
  hud.score: 'Score: {score}'
  menu.play: Play
  menu.quit: Quit
plurals:
  coins:
    zero: No coins
    one: '{count} coin'
    other: '{count} coins'
```

`strings` 与 `plurals` 中的模板均支持普通 `{name}` 与带样式 `{name, style[, option]}` 占位符、内联 `{n, plural, =0 {...} one {# ...} other {...}}`、`{g, select, ... other {...}}`、嵌套以及同语言 `{@other.key}` 引用；语法错误与循环引用会在加载时被拒绝，并报告文件、键名、行号与列号。

<!-- format: modding -->
### 模组清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 模组目录根部的 `mod.yaml` | `manifestVersion: 1` 或 `manifestVersion: 2` | `modding.ParseManifest`、`modding.EncodeManifest` | [modding](modding.md)；Schema `https://nsgo.games/schemas/mod.v1.json`、`https://nsgo.games/schemas/mod.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/mod.v1.json
manifestVersion: 1
id: com.example.boss-rush
name: Boss Rush
version: 1.2.0
author: Example Studio
description: Spawns a slime every five seconds and shows a HUD badge while the rush runs.
entry: mod.tsx
gameVersion: '>=0.2.0'
capabilities: [readState, spawnEntity, emitEvent, ui]
```

版本 2 新增了 `optionalDependencies`、`conflicts`、`platforms` 和 `contributes`（并允许不带 `entry` 的纯内容模组）：

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/mod.v2.json
manifestVersion: 2
id: com.example.boss-rush
name: Boss Rush
version: 1.3.0
entry: mod.tsx
dependencies:
  com.example.core: ^1.0.0
optionalDependencies:
  com.example.music: '>=0.2.0'
conflicts:
  com.example.old-boss: '*'
platforms: [linux, macos, windows]
contributes:
  assets: assets
  scenes: scenes
  l10n: locales
  datatables: tables
```

<!-- format: modding#workshop -->
### Steam 创意工坊元数据

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 发布到 Steam 创意工坊的模组目录中、`mod.yaml` 旁的 `workshop.yaml` | `version: 1` | `modding.ParseWorkshopMetadata`、`modding.EncodeWorkshopMetadata` | [modding](modding.md)；Schema `https://nsgo.games/schemas/workshop.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/workshop.v1.json
version: 1
appId: 480
publishedFileId: 1001
title: Boss Rush
description: Spawns a slime every five seconds.
tags: [gameplay, survival]
visibility: public
preview: preview.png
```

<!-- format: modding#modkit -->
### 模组工具包接口声明

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏生成的模组工具包目录根部的 `modkit.yaml` | `version: 1` | `modding.ParseSurface`、`modding.EncodeSurface` | [modding](modding.md) |

```yaml
version: 1
game: Cave Run
gameId: dev.nsgo.game.examples.caverun
gameVersion: 0.1.0
capabilities: [readState, writeState, spawnEntity, emitEvent, ui, audio, storage]
events:
  - name: gem_collected
    doc: Fired when the explorer collects a gem.
    payload:
      - name: score
        type: number
      - name: value
        type: number
prefabs:
  - name: gem
    doc: Collectible cave gem.
state:
  - key: score
    type: number
    writable: true
    default: 0
    doc: Current run score.
sounds:
  - name: gem
    doc: Gem pickup chime.
slots:
  - name: hud
    doc: In-game HUD overlay slot.
```

<!-- format: modding/modtest -->
### 模组测试套件

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 模组目录中的 `mod.test.yaml` 或 `*.test.yaml` | `version: 1` | `modtest.ParseSuite`、`modtest.EncodeSuite` | [modding](modding.md)、[玩家模组制作指南](modding-for-players.md) |

```yaml
version: 1
name: Boss Rush sample mod
mod: .
gameVersion: 0.2.0
state:
  score: 250
cases:
  - name: spawns slime after five seconds
    steps:
      - step:
          count: 5
          dt: 1
      - emit:
          name: boss_defeated
          payload:
            name: King Slime
    expect:
      spawns:
        - prefab: slime
          x: 120
          "y": 80
      spawnCount: 1
      logs:
        - contains: 'Defeated: King Slime score: 250'
```

<!-- format: gameplugin/manifest -->
### 插件清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| Go 插件模块根目录的 `plugin.yaml` | `manifestVersion: 1` | `manifest.Parse`、`manifest.ParseFS`、`manifest.Encode` | [插件](plugins.md) |

```yaml
manifestVersion: 1
name: healthkit
module: example.com/healthkit
description: Health component, ward panel and admit tool
license: MIT
authors: [Jane Doe]
repository: https://github.com/example/healthkit
engine: '>=0.4.0 <0.5.0'
api: 1
platforms: [all]
entries:
  runtime: example.com/healthkit/health
  editor: example.com/healthkit/healtheditor
  cli:
    - name: healthkit
      package: example.com/healthkit/cmd/game-healthkit
requires:
  example.com/navkit: ^0.3.0
conflicts: [example.com/oldhealth]
contributes:
  components: [health]
  editor:
    panels: [ward]
    tools: [admit]
    commands: [heal-all]
  agentTools: [plugin.healthkit.heal_all]
```

<!-- format: tooling/hotreload -->
### 3D 着色器材质

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.material.yaml`，在 `game dev` 中热重载 | `version: 1` | `hotreload.ParseMaterial`、`hotreload.EncodeMaterial` | [render3d](render3d.md)；Schema `https://nsgo.games/schemas/material.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/material.v1.json
version: 1
name: Crate
shader: shaders/lit.wgsl
blend: opaque
cull: back
frontFace: ccw
depthCompare: less
scalars:
  roughness: 0.4
colors:
  tint: '#d9c6a5'
textures:
  albedo: textures/crate.png
```

<!-- format: voxel -->
### 体素世界

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.voxel.yaml` | `version: 1` | `voxel.Parse`、`voxel.Encode`、`voxel.LoadFS` | [voxel](voxel.md)；Schema 为 `https://nsgo.games/schemas/voxel.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/voxel.v1.json
version: 1
name: hill
chunkSize: 4
voxelSize: 1
materials:
  - id: 0
    path: hill.materials/0.material.yaml
palette:
  - id: 1
    name: stone
    color: '#8a8a8a'
chunks:
  - x: 0
    "y": 0
    z: 0
    runs:
      - 1*4
      - 0*60
```

<!-- format: world3d#gridmap -->
### 3D 网格地图

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.gridmap.yaml` | `version: 1` | `world3d.ParseGridMap`、`world3d.EncodeGridMap`、`world3d.LoadGridMapFS` | [world3d](world3d.md)；Schema 为 `https://nsgo.games/schemas/gridmap.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/gridmap.v1.json
version: 1
name: Stone Keep
cellSize:
  - 2
  - 2
  - 2
meshLibrary: models/dungeon_tiles.gltf
boxes:
  - min:
      - 0
      - 0
      - 0
    max:
      - 4
      - 0
      - 4
    tile: stone_floor
cells:
  - at:
      - 0
      - 1
      - 0
    tile: stone_pillar
  - at:
      - 4
      - 1
      - 0
    tile: stone_pillar
    orientation: 1
```

<!-- format: world3d#terrain -->
### 地形定义

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.terrain.yaml` | `version: 1` | `world3d.ParseTerrain`、`world3d.EncodeTerrain`、`world3d.LoadTerrainFS` | [world3d](world3d.md)；Schema 为 `https://nsgo.games/schemas/terrain.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/terrain.v1.json
version: 1
name: Alpine Valley
heightmap: terrain/alpine_height.png
cellSize: 2
heightScale: 40
splatMaps:
  - terrain/alpine_splat0.png
heightBlendContrast: 0.65
triplanar:
  enabled: true
  slopeThreshold: 0.7
  slopeBlend: 0.15
  sharpness: 4
  scale: 0.25
layers:
  - name: grass
    albedo: textures/grass_albedo.png
    normal: textures/grass_normal.png
    height: textures/grass_height.png
    roughness: 0.85
    uvScale:
      - 16
      - 16
  - name: dirt
    albedo: textures/dirt_albedo.png
    normal: textures/dirt_normal.png
    height: textures/dirt_height.png
    roughness: 0.9
    uvScale:
      - 12
      - 12
    heightBias: -0.05
  - name: rock
    albedo: textures/rock_albedo.png
    normal: textures/rock_normal.png
    height: textures/rock_height.png
    roughness: 0.8
    uvScale:
      - 8
      - 8
    heightBias: 0.1
  - name: snow
    albedo: textures/snow_albedo.png
    normal: textures/snow_normal.png
    roughness: 0.5
    uvScale:
      - 10
      - 10
    heightBias: 0.05
```

<!-- format: world3d#foliage -->
### 3D 植被层

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.foliage.yaml` | `version: 1` | `world3d.ParseFoliage`、`world3d.EncodeFoliage`、`world3d.LoadFoliageFS` | [world3d](world3d.md)；Schema 为 `https://nsgo.games/schemas/foliage.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/foliage.v1.json
version: 1
name: Alpine Meadow
terrain: terrain/alpine.terrain.yaml
layers:
  - name: grass
    mesh: models/grass_clump.glb
    material: materials/grass.material.yaml
    density: 1.5
    minScale: 0.8
    maxScale: 1.3
    alignToNormal: 0.6
    maxSlopeDeg: 35
    baseMaxDistance: 80
    seed: 42
  - name: pine_tree
    mesh: models/pine_tree.glb
    densityMap: terrain/forest_density.png
    spacing: 4
    minScale: 0.85
    maxScale: 1.25
    maxSlopeDeg: 28
    minHeight: 2
    maxHeight: 32
    baseMaxDistance: 160
    boundingRadius: 3.5
    seed: 108
```

<!-- format: tooling/storecapture -->
### 商店截图计划

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `store/capture.yaml`，由 `go tool game capture` 读取 | `version: 1` | `storecapture.Decode`、`storecapture.LoadFile`、`Plan.Encode` | [商店截图计划](shipping.md#商店截图计划) |

```yaml
version: 1
shots:
  - name: title
    scene: scenes/title.scene.yaml
    frame: 30
    output: title
    sizes:
      - preset: itch_cover
      - preset: minigame_share
  - name: boss
    scene: scenes/boss.scene.yaml
    recording: recordings/boss.replay.yaml
    time: 2.5
    output: play/boss
    sizes:
      - preset: google_play
      - width: 2796
        height: 1290
```

## 场景、资源与动画

<!-- format: sceneformat -->
### 场景

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.scene.yaml`，如 `scenes/cave_room.scene.yaml` | `version: 1`、`version: 2`（实例化、继承、glTF 模型、粒子发射器、分层瓦片地图、LDtk 关卡）、`version: 3`（视差与重复图层、瓦片地图偏移）或 `version: 4`（带 `lightMask`/`shadowMask` 的 3D 光源、可选启用的 glTF `modelLights`、场景环境、3D 相机、反射探针、光照探针网格、局部雾体积、`smokeDomain` 烟雾与火焰流体域、`softBody3d` XPBD 软体、3D 地形，以及逐对象 `castShadow`、`rayVisibility`、`holdout`、`shadowCatcher`、`layers`、`visibilityRange`、`skipOcclusion`、`extraCullMargin`、`deform`、适用于 `mesh`、`model`/`modelMesh`/`modelNode` 或根级 `csg` 的自动包络 `skin`，逐对象 `array` 网格或模型重复，`sprite.ignorePivot`，以及通过 `orientation`、`staggerAxis`、`staggerIndex` 与 `hexSideLength` 设为等距、交错或六边形的内联瓦片地图）；内置物理组件 `version: 1`；内置 2D 光照组件 `version: 1`；内置 2D 导航区域组件 `version: 1`；内置虚拟相机组件 `vcam` / `vcam_trigger` `version: 1`；内置 2D 精灵组件 `tiling_sprite` / `nineslice` `version: 1`；类型化组件字段包含 `FieldObject`、`FieldScene`、`FieldResource`（带 `ResourceKind`）与 `FieldColor`（CSS 颜色） | `sceneformat.Parse`、`sceneformat.Encode` | [编辑器与场景格式](editor.md)；Schema 为 `https://nsgo.games/schemas/scene.v1.json`、`scene.v2.json`、`scene.v3.json` 和 `scene.v4.json`（包含 `ObjectRef`、`SceneRef` 与 `ResourceRef` 定义） |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v1.json
version: 1
name: Cave Room
virtualWidth: 320
virtualHeight: 180
layers:
  - name: actors
    space: world
    order: 10
    objects:
      - id: hero
        x: 48
        "y": 40
        sprite:
          atlas: actors
          frame: hero
```

可选的 `camera.follow` 用于配置 `tilemap.CameraRig`（`offsetX`、`offsetY`、按视图比例设置的 `deadZone` 边距 `left`/`right`/`top`/`bottom`，满足 `left+right <= 1` 与 `top+bottom <= 1`、`lookAheadX`/`lookAheadY`、`maxLookAhead`、`positionSpeed`、`rotationSpeed`、`zoomSpeed`、`limitSpeed`、`followRotation`），可选的 `camera.shake` 用于配置创伤震动（`maxOffset`、`maxRoll`、`frequency`、`decay`、`seed`）；未设置时均不写入 YAML，并由 `BuiltScene.NewCamera` 与 `BuiltScene.NewCameraRig` 构建。

<!-- format: gameui/gamewidget -->
### 游戏界面（HUD 与菜单屏幕）

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.screen.yaml`，如 `screens/hud.screen.yaml` 和 `screens/pause.screen.yaml` | `version: 1` 或 `version: 2` | `gameui.ParseScreen`、`gameui.EncodeScreen`、`gameui.LoadScreenFS`、`gameui.ResolveScreen`、`gameui.BuildScreen` | [gameui](gameui.md)；Schema 为 `https://nsgo.games/schemas/screen.v1.json` 与 `https://nsgo.games/schemas/screen.v2.json` |

顶层可选字段 `orientation`（默认为 `any`，也可设为 `landscape` 或 `portrait`）用于限定 `gameui.CheckScreen` 与 `game check` 检查哪些方向的参考设备。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: status
    type: vbox
    anchor: top_left
    offset:
      x: 12
      "y": 12
    spacing: 4
    children:
      - id: hearts
        type: sprite_row
        width: 52
        height: 14
        sprite: art/ui/heart.png
        spriteCount: 3
      - id: coins
        type: label
        sizeMode: fit_text
        height: 16
        textKey: hud.coins
  - id: touch
    type: container
    deviceClasses:
      - phone
      - tablet
    children:
      - id: jump
        type: touch_button
        anchor: bottom_right
        offset:
          x: 24
          "y": 28
        width: 52
        height: 52
        textKey: hud.jump
        touchHitSize: 64
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: controls
designWidth: 640
designHeight: 360
nodes:
  - id: hint
    type: prompt
    anchor: bottom_left
    spacing: 4
    action: jump
    label: hud.jump
  - id: shortcuts
    type: action_bar
    anchor: bottom_right
    spacing: 12
    actions:
      - pause
      - jump
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: reward
designWidth: 640
designHeight: 360
animations:
  reward_in: anims/reward_in.animation.yaml
nodes:
  - id: title
    type: label
    anchor: top_center
    offset:
      "y": 24
    width: 240
    height: 36
    textKey: reward.title
    alpha: 0
    scaleX: 0.5
    scaleY: 0.5
    pivot:
      x: 0.5
      "y": 0.5
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v2.json
version: 2
name: title
designWidth: 640
designHeight: 360
nodes:
  - id: menu
    type: vbox
    anchor: center
    spacing: 12
    children:
      - id: play
        screen: screens/parts/big_button.screen.yaml
        overrides:
          frame:
            width: 180
          label:
            textKey: menu.play
            background: '#2d6a4f'
      - id: quit
        screen: screens/parts/big_button.screen.yaml
        overrides:
          label:
            textKey: menu.quit
            focusOrder: 2
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: mail
designWidth: 640
designHeight: 360
animations:
  mail_read: anims/mail_read.animation.yaml
nodes:
  - id: mail_row
    type: hbox
    anchor: center
    width: 360
    height: 44
    states:
      read:
        default: unread
        transition: mail_read
        values:
          read:
            dot:
              visible: false
            title:
              textColor: '#8a8a8a'
          unread: {}
      reward:
        default: unclaimed
        values:
          claimed:
            claim_button:
              visible: false
            claimed_tag:
              visible: true
          unclaimed:
            claimed_tag:
              visible: false
    children:
      - id: dot
        type: color_rect
        width: 8
        height: 8
        background: '#f5b82e'
      - id: title
        type: label
        width: 180
        height: 20
        textKey: mail.welcome.title
      - id: claim_button
        type: button
        width: 76
        height: 24
        textKey: mail.claim
      - id: claimed_tag
        type: label
        width: 76
        height: 20
        textKey: mail.claimed
```

<!-- format: gameui/gamewidget#credits -->
### 制作人员名单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `credits.yaml`，与游戏资源一起嵌入 | `version: 1` | `gameui.ParseCreditsFile`、`gameui.MarshalCreditsFile` | [gameui](gameui.md#credits-资源)；Schema 为 `https://nsgo.games/schemas/credits.v1.json` |

`team` 与 `entries` 保持书写顺序；显示时可用 `Credits.Sorted` 按名称取得条目。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/credits.v1.json
version: 1
title: Cave Run
appVersion: 1.2.3
build: "42"
team:
  - name: Ada
    role: Design
  - name: Lin
    role: Programming
entries:
  - name: Kenney Pixel Font
    author: Kenney
    license: CC0-1.0
    url: https://kenney.nl/assets/kenney-fonts
  - name: go.yaml.in/yaml/v3
    license: MIT
```

<!-- format: input#touch -->
### 触屏控件布局

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.touch.yaml`，如 Cave Run 的 `controls.touch.yaml`，以及玩家编辑后存在 `core.Storage` 某个键里的布局 | `version: 1` | `input.ParseTouchLayout`、`input.EncodeTouchLayout`、`input.TouchControls.Save`、`input.TouchControls.Load` | [input](input.md#屏幕触控控件)；Schema 为 `https://nsgo.games/schemas/touchlayout.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/touchlayout.v1.json
version: 1
reference: {width: 844, height: 390}
maxScale: 1.5
idleAfter: 4s
idleAlpha: 0.45
controls:
  - id: move
    kind: dpad
    anchor: bottomLeft
    offset: {x: 28, "y": 24}
    size: {width: 150, height: 150}
    label: Move
    ways: 8
    left: left
    right: right
  - id: jump
    kind: button
    anchor: bottomRight
    offset: {x: 36, "y": 32}
    size: {width: 110, height: 110}
    label: Jump
    action: jump
    text: JUMP
```

<!-- format: input#glyphs -->
### 字形集

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的 YAML 文件，把设备族和输入标记映射到按键提示 | `version: 1` | `input.ParseGlyphSet`、`input.EncodeGlyphSet` | [input](input.md#字形集与提示) |

```yaml
version: 1
devices:
  keyboard:
    Space:
      label: '[Space]'
      icon: key_space
      glyph: Space
  xbox:
    south:
      label: '[A]'
      icon: gamepad_xbox_a
      glyph: A
```

<!-- format: input#rumble -->
### 震动序列

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.rumble.yaml`，与音效一同编写的手柄震动序列 | `version: 1` | `input.ParseRumblePattern`、`input.LoadRumblePatternFS`、`input.EncodeRumblePattern` | [input](input.md#触觉反馈)；Schema 为 `https://nsgo.games/schemas/rumble.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/rumble.v1.json
version: 1
steps:
  - {low: 1, high: 0.8, ms: 100}
  - {ms: 70}
  - {low: 0.45, high: 0.3, ms: 140}
```

<!-- format: sceneformat#conflict -->
### 场景合并冲突报告

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 三路场景（`nsgo-scene`）或键值 YAML（`nsgo-yaml`）合并存在冲突时由 `game merge` 写出（覆盖未合并的 `*.scene.yaml` / 键值 YAML 文件或写入 `-conflict-out`）；`scope` 支持 `scene`、`layer`、`object`、`connection`、`tilemap`、`override`、`layerOverride`、`document`、`entry` 与 `item` | `version: 1` | `sceneformat.ParseConflict`、`sceneformat.EncodeConflict` | [编辑器与场景格式](editor.md#在-git-中合并场景文件1058)、[命令行](cli.md#merge) |

```yaml
version: 1
path: scenes/level_01.scene.yaml
merged:
  - scope: object
    target: slime_03
    side: ours
    action: added
conflicts:
  - kind: field
    scope: object
    layer: actors
    object: door
    field: x
    base: 584
    ours: 560
    theirs: 600
  - kind: delete-modify
    scope: object
    layer: actors
    object: slime_02
    message: modified on ours, deleted on theirs
    base:
      id: slime_02
      x: 240
      "y": 280
    ours:
      components:
        patrol:
          speed: 30
      id: slime_02
      x: 240
      "y": 280
    theirs: null
```
<!-- format: pathfind3d/navbake3d -->
### 3D 导航网格

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.navmesh.yaml`，如 `levels/level1.navmesh.yaml`，由场景的 `navMesh` 引用 | `version: 1` | `navbake3d.Parse`、`navbake3d.Encode`；由 `game navmesh` 烘焙 | [navbake3d](navbake3d.md) |

```yaml
version: 1
settings:
  cellSize: 0.3
  cellHeight: 0.2
  minRegionArea: 1
  maxEdgeLength: 12
  maxSimplificationError: 0.4
  maxVertsPerPoly: 6
  detailSampleDistance: 1.8
  detailSampleMaxError: 0.2
  layerMask: 4294967295
meshes:
  - agent:
      name: humanoid
      radius: 0.6
      height: 2
      maxSlope: 45
      maxClimb: 0.9
    vertices:
      - [0, 0, 0]
      - [0, 0, 4]
      - [4, 1, 4]
      - [4, 1, 0]
      - [8, 1, 4]
      - [8, 1, 0]
    polygons:
      - vertices: [0, 1, 2, 3]
        detail:
          - [2, 0.75, 2]
        triangles:
          - [0, 1, 4]
          - [1, 2, 4]
          - [2, 3, 4]
          - [3, 0, 4]
      - vertices: [3, 2, 4, 5]
        triangles:
          - [0, 1, 2]
          - [0, 2, 3]
```

<!-- format: render3d#lightprobes -->
### 烘焙光照探针网格

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.probes.yaml`，如 `probes/room.probes.yaml`，由场景对象的 `lightProbeGrid.data` 引用 | `version: 1` | `render3d.ParseLightProbeGrid`、`render3d.EncodeLightProbeGrid`、`render3d.LoadLightProbeGridFS` | [render3d](render3d.md)；Schema 为 `https://nsgo.games/schemas/lightprobes.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/lightprobes.v1.json
version: 1
boundsMin: [-4, 0, -4]
boundsMax: [4, 4, 4]
counts: [2, 1, 1]
probes:
  - sh:
      - [0.5, 0.4, 0.3]
      - [0.1, 0.05, 0]
      - [0, 0, 0]
      - [0.15, 0.02, 0.02]
      - [0, 0, 0]
      - [0, 0, 0]
      - [0, 0, 0]
      - [0, 0, 0]
      - [0, 0, 0]
  - sh:
      - [0.3, 0.4, 0.5]
      - [0.05, 0.05, 0.1]
      - [0, 0, 0]
      - [-0.02, 0.02, 0.15]
      - [0, 0, 0]
      - [0, 0, 0]
      - [0, 0, 0]
      - [0, 0, 0]
      - [0, 0, 0]
```

<!-- format: render3d#lightmaps -->
### 烘焙光照贴图附属文件

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.lightmaps.yaml`，如 `scenes/room.lightmaps.yaml`，位于场景旁或由 `SceneDoc.Lightmaps` 指定 | `version: 1` | `render3d.ParseLightmapSidecar`、`render3d.EncodeLightmapSidecar`、`render3d.LoadLightmapSidecarFS`；由 `game bake lightmaps`（`render3d/lightbake.BakeScene`）写出 | [render3d](render3d.md)；Schema 为 `https://nsgo.games/schemas/lightmaps.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/lightmaps.v1.json
version: 1
sceneHash: sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
probeGrid: scenes/room.probes.yaml
atlases:
  - id: atlas0
    path: scenes/room.lightmap_0.png
    width: 256
    height: 256
    encoding: rgbm
    rgbmMaxRange: 8
objects:
  - object: floor
    atlas: atlas0
    scale: [0.5, 0.5]
    offset: [0, 0]
    intensity: 1
    uv2:
      source: bin
      buffer: scenes/room.uv2.bin
      vertexCount: 4
  - object: wall
    atlas: atlas0
    scale: [0.5, 0.5]
    offset: [0.5, 0]
    intensity: 1
    uv2:
      source: texcoord1
```

<!-- format: render3d#shadergraph -->
### 声明式着色器节点图

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.shadergraph.yaml`，如 `materials/snow_sway.shadergraph.yaml` | `version: 1` | `render3d.ParseShaderGraph`、`render3d.EncodeShaderGraph`、`render3d.LoadShaderGraphFS`；由 `ShaderGraph.Compile` 与 `render3d.NewNodeMaterial` 编译 | [render3d](render3d.md#声明式着色器节点图shadergraphnodematerial)；Schema 为 `https://nsgo.games/schemas/shadergraph.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/shadergraph.v1.json
version: 1
name: snow-blend
outputMode: pbr
alphaMode: opaque
vertexOffsetSpace: object
params:
  - name: rockColor
    type: vec3
    default: [0.18, 0.14, 0.1]
  - name: snowColor
    type: vec3
    default: [0.92, 0.95, 1]
nodes:
  - id: wpos
    kind: worldPosition
  - id: split_pos
    kind: split
  - id: p_rock
    kind: param
    param: rockColor
  - id: p_snow
    kind: param
    param: snowColor
  - id: snow_mask
    kind: smoothstep
    inputs:
      edge0: [0]
      edge1: [0.4]
  - id: albedo_mix
    kind: mix
  - id: out
    kind: outputPBR
edges:
  - fromNode: wpos
    fromSocket: out
    toNode: split_pos
    toSocket: in
  - fromNode: split_pos
    fromSocket: "y"
    toNode: snow_mask
    toSocket: x
  - fromNode: p_rock
    fromSocket: out
    toNode: albedo_mix
    toSocket: a
  - fromNode: p_snow
    fromSocket: out
    toNode: albedo_mix
    toSocket: b
  - fromNode: snow_mask
    fromSocket: out
    toNode: albedo_mix
    toSocket: t
  - fromNode: albedo_mix
    fromSocket: out
    toNode: out
    toSocket: albedo
```

<!-- format: render3d#pipelines -->
### 管线变体清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.pipelines.yaml`，如 `scenes/level.pipelines.yaml` | `version: 1` | `render3d.ParsePipelineManifest`、`render3d.EncodePipelineManifest`、`render3d.LoadPipelineManifest`、`render3d.LoadPipelineManifestFS`、`render3d.SavePipelineManifest`；由 `scenemodel.DerivePipelineManifest` / `game assets pipelines` 推导，由 `scenemodel.Renderer.NewPrewarmer` 预热 | [render3d](render3d.md#持久化管线缓存与按帧预热)；Schema 为 `https://nsgo.games/schemas/pipelines.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/pipelines.v1.json
version: 1
appKey: 1.0.0+build42
variants:
  - kind: mesh
    shading: lit
    vertexAttributes:
      - tangents
    blend: opaque
    cull: back
    frontFace: ccw
    depthWrite: true
    depthCompare: less
    sampleCount: 1
    colorFormat: RGBA8Unorm
    depthFormat: Depth24Plus
  - kind: transmission
    shading: lit
    materialFeatures:
      - transmission
    blend: opaque
    cull: back
    frontFace: ccw
    depthWrite: true
    depthCompare: less
    sampleCount: 1
    colorFormat: RGBA8Unorm
    depthFormat: Depth24Plus
```

<!-- format: tilemap#tileset -->
### 图块集

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.tileset.yaml`，如 `tilesets/cave.tileset.yaml`，由场景的内联或分层瓦片地图（`tilesetFile`）引用 | `version: 1`，或 `version: 2`（含碰撞层、掩码、材质与表面速度的物理层；导航层与逐瓦片导航多边形；类型化 `customData` 数据层；`scenes` 场景瓦片；逐瓦片 `data`、`ySortOriginY`、`animationSpeed`、`animationMode` 以及带翻转、`tint`、`z`、`ySortOriginY`、纹理原点与 `weight` 的 `alternatives`） | `tilemap.ParseTileset`、`tilemap.EncodeTileset`、`tilemap.LoadTilesetFS`；由 `Tilemap.AddTilesetDoc` 构建 | [tilemap](tilemap.md#yaml-图块集)；Schema 为 `https://nsgo.games/schemas/tileset.v1.json` 和 `tileset.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/tileset.v1.json
version: 1
name: cave
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 4
tileCount: 8
terrains:
  - name: rock
    mode: cardinal
tiles:
  - id: 0
    solid: true
    terrain: rock
  - id: 1
    solid: true
    properties:
      friction: 0.5
    terrain: rock
    neighbors: [east]
  - id: 2
    shapes:
      - kind: polygon
        points: [[0, 16], [16, 0], [16, 16]]
  - id: 4
    animation:
      - tile: 4
        duration: 200ms
      - tile: 5
        duration: 200ms
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/tileset.v2.json
version: 2
name: dungeon_v2
tileWidth: 16
tileHeight: 16
image: tiles/dungeon.png
columns: 4
tileCount: 8
physicsLayers:
  - name: world
    layer: [world]
    mask: [player, enemy]
    material: materials/stone.physics.yaml
  - name: fence
    layer: [fence]
    mask: [enemy]
navigationLayers:
  - name: ground
    flags: 1
customData:
  - name: damage
    type: int
    default: 0
  - name: footstep
    type: string
    enum: [grass, stone, wood]
scenes:
  - id: 200
    scene: scenes/torch.scene.yaml
    displayFrame: torch_icon
tiles:
  - id: 0
    name: conveyor
    data:
      damage: 2
      footstep: stone
    alternatives:
      - alt: 1
        tint: '#a0c0ff'
        z: 1
        ySortOriginY: 12
    physics:
      world:
        shapes:
          - kind: rect
            width: 16
            height: 16
        velocityX: 60
        material: materials/ice.physics.yaml
    navigation:
      ground:
        polygon: [[0, 0], [16, 0], [16, 16], [0, 16]]
        area: 2
  - id: 1
    name: enemy_fence
    physics:
      fence:
        shapes:
          - kind: rect
            x: 4
            width: 8
            height: 16
```

<!-- format: resource -->
### 共享资源

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `<名称>.<类型>.yaml`，如 `stone.material.yaml`；`type` 为 `material`、`curve`、`gradient`、`animation`、`theme`、`busLayout`、`physicsMaterial`、`animgraph`、`sound`、`music`、`labelStyle`、`soundBlend`，或通过 `resource.RegisterKind` 注册的 `<插件>.<名称>` 插件类型（`busLayout` 效果亦支持由 `sound.RegisterEffect` 提供的 `custom` 分支） | `version: 1` | `resource.Parse`、`resource.Encode` | [resource](resources.md)；Schema `https://nsgo.games/schemas/resource.v1.json`（内置类型） |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: material
version: 1
uid: mat0000000004
name: Stone
baseColor: '#8a8f99'
texture: textures/stone.png
opacity: 0.75
blend: multiply
roughness: 0.9
```

材质资源还支持 `clearcoat` 与 `clearcoatRoughness`（均为 `[0, 1]` 内的有限数，默认 `0`，不可与 `shader` 同时设置），用于在金属度-粗糙度基底之上描述 `KHR_materials_clearcoat` 清漆层，由 `scenemodel.Renderer` 在受光部件上着色（光照贴图和透射部件忽略清漆层）。材质资源也支持 `sheen` 块（`color`、`strength` 与 `roughness`，对应 `KHR_materials_sheen`）和 `subsurface` 块（`amount`、`color` 与 `radius`，对应 `KHR_materials_diffuse_transmission` 与 `KHR_materials_volume`），二者都不可与 `shader` 同时设置；只有路径追踪渲染读取的 `bevel` 块（`radius`、`samples`）和 `ambientOcclusion` 块（`radius`、`strength`、`color`、`samples`）同样如此（[资源](resources.md#material)）。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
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
    interp: step
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: animation
version: 1
name: Hero walk
length: 0.4
loop: true
tracks:
  - property: sprite.frame
    frames:
      - time: 0
        frame: hero_walk_0
      - time: 0.1
        frame: hero_walk_1
      - time: 0.2
        frame: hero_walk_2
      - time: 0.3
        frame: hero_walk_3
events:
  - time: 0.1
    name: footstep
  - time: 0.3
    name: footstep
```

动画轨道还可通过 `colors`（`time`、CSS `color` 与可选 `interp`）为对象 `tint` 或已注册的 `FieldColor` 组件字段打 RGBA 颜色关键帧，数值 `keys` 支持 `interp: bezier` 及保持时间单调的单帧 `[dt, dv]` `in`/`out` 手柄。事件支持可选的纯标量 `args`，片段还支持按时间排列的 `sounds`（`time`、`sound`）与嵌套 `clips`（`time`、可选 `target`、`clip`）列表。

时间轴过场动画在带有 3D `light` 的场景对象上播放动画时，片段可以为灯光打关键帧：数值 `keys` 可用于 `light.intensity`、`light.range`（世界单位，仅点光源与聚光灯）、`light.innerCone` 和 `light.outerCone`（半角，单位为度，仅聚光灯），`colors` 可用于 `light.color`。混合后的值始终落在场景格式允许的范围内：强度和范围不小于 0，`outerCone` 在 (0, 90] 内，`innerCone` 超过 `outerCone` 时被压到略小于 `outerCone`。片段权重不足 1 时（`easeIn`、`easeOut`），`light.color` 在线性光空间中混合。与变换一样，`Seek` 回退、`Reset` 以及未设置 `hold: true` 的片段结束时，灯光恢复为场景中的值。若片段在没有灯光的对象上设置 `light.*`、在非聚光灯上设置锥角、在平行光上设置 `light.range`，或使用未知的 `light.*` 属性，加载过场动画会失败，错误中注明动画文件、轨道和属性。

时间轴过场动画在包含构建几何体（`scenemodel.Built.Drawables`）的 3D 场景对象上播放动画时，片段可以按对象为其表面属性打关键帧：`colors` 可用于 `material.baseColor`（sRGB CSS 颜色转线性光，其透明通道乘到基础透明度上）与 `material.emissive`，数值 `keys` 可用于 `material.opacity`（`0` 到 `1`）、`material.metallic`（`0` 到 `1`）、`material.roughness`（`0` 到 `1`）、`material.emissiveStrength`（`>= 0`，乘以自发光颜色）、`material.uvOffsetX`、`material.uvOffsetY`、`material.uvScaleX`、`material.uvScaleY`（纹理坐标的偏移与缩放）、`material.uvRotation`（弧度）和 `alpha`（`0` 到 `1`）。不透明度、`alpha` 与 `material.baseColor` 的透明通道会乘到 `BaseColor.W` 上，有效透明度低于 `1` 时将不透明部件切换为 `render3d.AlphaBlend`，并在 `Seek` 回退、`Reset` 及未设置 `hold: true` 的片段结束时恢复原有的 `AlphaMode` 与材质数值。每个对象拥有各自的 `scenemodel.Part.Material`（带光照贴图的部件会在首次修改时分叉私有 GPU 材质），因此对一个对象做动画不会影响共享同一材质文件的其他对象。若片段使用未知的 `material.*` 属性、不匹配的轨道类型（`keys` 与 `colors`）或越界的关键帧值，加载会失败。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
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
modifiers:
  - name: headLook
    lookAt:
      bone: Head
      maxYaw: 1.2
      maxPitch: 0.6
      smooth: 8
```

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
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
    fadeOut: 0.5
    via: sting
  - from: '*'
    to: explore
    at: clipEnd
    fadeIn: 1
playlist:
  order: shuffle
  crossfade: 2
  seed: 9
```
<!-- format: animclip -->
### 精灵状态机

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.states.yaml`，如 `anim/knight.states.yaml` | `version: 1` | `animclip.ParseStateMachine`、`animclip.EncodeStateMachine` | [animclip](animclip.md#精灵状态机)；模式 `https://nsgo.games/schemas/states.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/states.v1.json
version: 1
name: Knight
entry: idle
parameters:
  - name: move.x
    type: float
  - name: velocity.y
    type: float
  - name: on_floor
    type: bool
    default: true
  - name: jump
    type: trigger
  - name: attack
    type: trigger
  - name: hurt
    type: trigger
states:
  - name: idle
    clip: anim/knight_idle.animation.yaml
    x: 40
    "y": 230
  - name: run
    clip: anim/knight_run.animation.yaml
    x: 330
    "y": 230
  - name: jump
    clip: anim/knight_jump.animation.yaml
    x: 190
    "y": 70
  - name: fall
    clip: anim/knight_fall.animation.yaml
    x: 430
    "y": 70
  - name: attack
    clip: anim/knight_attack.animation.yaml
    x: 190
    "y": 400
  - name: hurt
    clip: anim/knight_hurt.animation.yaml
    x: 430
    "y": 400
transitions:
  - from: idle
    to: run
    label: moving
    when: '|move.x| > 0.1'
  - from: run
    to: idle
    label: stopped
    when: '|move.x| <= 0.1'
  - from: idle
    to: jump
    label: jump pressed, on floor
    when: jump && on_floor
  - from: run
    to: jump
    label: jump pressed, on floor
    when: jump && on_floor
  - from: jump
    to: fall
    label: falling
    when: velocity.y > 0
  - from: fall
    to: run
    label: lands
    when: on_floor
  - from: idle
    to: attack
    label: attack pressed
    when: attack
  - from: run
    to: attack
    label: attack pressed
    when: attack
  - from: attack
    to: idle
    label: clip ends
    onEnd: true
  - from: '*'
    to: hurt
    label: took damage
    when: hurt
  - from: hurt
    to: idle
    label: clip ends
    onEnd: true
```

<!-- format: particles -->
### 粒子发射器

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.particles.yaml` / `*.emitter.yaml`（或游戏加载的任意 `.yaml` 文件，如 `sparks.yaml`） | `version: 1` | `particles.UnmarshalConfigYAML`、`particles.MarshalConfigYAML`；相同字段的 JSON 形式用 `UnmarshalConfigJSON` 和 `MarshalConfigJSON` | [particles](particles.md)；Schema 为 `https://nsgo.games/schemas/particles.v1.json` |

```yaml
version: 1
space: local
shape:
  kind: circle
  radius: 6
rate: 45
maxParticles: 128
lifetimeMin: 300ms
lifetimeMax: 700ms
speedMin: 20
speedMax: 65
alphaCurve:
  - t: 0
    value: 1
  - t: 1
    value: 0
frameNames:
  - spark_0
```

3D 发射器定义（`particles.UnmarshalConfig3DYAML`、`MarshalConfig3DYAML`）同样使用 `version: 1` 并增加 3D 字段；`simulation` 取 `cpu`（默认）或 `gpu`，后者在设备支持时于计算着色器中运行特效，`gpu` 定义在 CPU 上运行时（没有计算着色器时，以及在场景、特效与过场动画中）以 `fallbackMaxParticles` 代替 `maxParticles`，且 `gpu` 定义不能设置只有 CPU 模拟器支持的字段（[GPU 模拟](particles.md#大型-3d-特效的-gpu-模拟)）。

<!-- format: particles#effect -->
### 粒子效果

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.effect.yaml`（或游戏作为效果加载的任意 `.yaml` 文件） | `version: 1` | `particles.UnmarshalEffectYAML`、`particles.MarshalEffectYAML` | [particles](particles.md#效果文件) |

```yaml
version: 1
emitters:
  - config:
      space: world
      shape:
        kind: circle
        radius: 6
      rate: 45
      lifetimeMin: 300ms
      lifetimeMax: 700ms
    duration: 200ms
  - file: fx/sparks.particles.yaml
    offsetX: 4
    offsetY: -2
    delay: 50ms
    minQuality: medium
params:
  speed:
    type: float
    float: 1.5
  tint:
    type: color
    color: "#ff8800ff"
```

<!-- format: particles#3d -->
### 3D 粒子发射器

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.particles3d.yaml`（或游戏作为 3D 发射器加载的任意 `.yaml` 文件） | `version: 1` | `particles.UnmarshalConfig3DYAML`、`particles.MarshalConfig3DYAML`；相同字段的 JSON 形式用 `UnmarshalConfig3DJSON` 和 `MarshalConfig3DJSON` | [particles](particles.md#3d-gpu-友好粒子)；Schema 为 `https://nsgo.games/schemas/particles3d.v1.json` |

```yaml
version: 1
position:
  y: 1
space: world
shape:
  kind: cone
  radius: 0.3
  angle: 0.4
billboard: stretched
blend: additive
rate: 250
maxParticles: 2048
lifetimeMin: 400ms
lifetimeMax: 900ms
gravity:
  y: -9.8
flipbook:
  columns: 4
  rows: 4
  fps: 16
  loop: true
colliders:
  - kind: plane
    normal:
      y: 1
    bounce: 0.6
    friction: 0.2
attractors:
  - kind: sphere
    position:
      y: 2
    radius: 5
    strength: 3
    attenuation: 1
turbulence:
  strength: 1.2
  scale: 0.8
  speed: 0.5
trail:
  mode: ribbon
  maxPoints: 16
  lifetime: 250ms
  width: 0.08
subEmitters:
  - mode: atCollision
    amount: 4
    config:
      space: world
      shape:
        kind: sphere
        radius: 0.1
      billboard: spherical
      blend: additive
      maxParticles: 512
drawPasses:
  - kind: quad
  - kind: trail
seed: 1377
```

<!-- format: skeletal -->
### 骨骼绑定

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.skel.yaml` | `version: 1` | `skeletal.Load`、`skeletal.Encode` | [skeletal](skeletal.md)；Schema `https://nsgo.games/schemas/skeletal.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/skeletal.v1.json
version: 1
name: waver
bones:
  - {name: root}
  - {name: arm, parent: root, y: -14, length: 12}
slots:
  - {name: arm, bone: arm}
skins:
  default:
    arm: {frame: arm, originX: 3, originY: 2}
animations:
  wave:
    duration: 0.8
    loop: true
    bones:
      arm:
        rotate:
          - {time: 0, angle: 0.4}
          - {time: 0.4, angle: -0.4}
          - {time: 0.8, angle: 0.4}
```

<!-- format: cutscene -->
### 过场动画

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.cutscene.yaml`（或游戏加载的任意 `.yaml` 文件），如 `cutscenes/floor1_intro.cutscene.yaml` | `version: 1`（视频）、`version: 2`（视频或时间轴） | `cutscene.Parse`、`cutscene.Encode` | [cutscene](cutscene.md) |

```yaml
version: 1
source: asset:cutscenes/intro.mp4
group: cutscenes
skippable: true
skipAfter: 1.5s
fit: cover
```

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
  - id: signals
    name: Signals
    kind: signal
    markers:
      - id: sig1
        at: 4.2s
        name: gate_open
        args:
          gate: north
        onSkip: fire
  - id: door_vis
    kind: activation
    target: door
    clips:
      - id: act1
        start: 4.2s
        duration: 7.8s
  - id: knight_wave
    kind: animation
    target: knight
    clips:
      - id: an1
        start: 5s
        duration: 2s
        animation: anims/knight_wave.anim.yaml
        easeIn: 200ms
        easeOut: 200ms
  - id: fx
    kind: control
    target: door
    clips:
      - id: fx1
        start: 4.2s
        duration: 2s
        particles: particles/sparks.particles.yaml
      - id: sub1
        start: 6.2s
        duration: 3s
        cutscene: cutscenes/door_reveal.cutscene.yaml
```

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

跟随路径的 3D 角色 `move3d` 可使用 `orient: yaw|level|tangent`；默认是 `yaw`，`level` 使用世界向上方向跟随完整的 3D 切线，`tangent` 跟随旋转最小框架和路径点倾斜。`dolly` 片段可使用 `orient: level|tangent`，默认是 `level`。

<!-- format: rooms -->
### 房间地图

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `castle.rooms.yaml` | `version: 1` | `rooms.Parse`、`rooms.Encode` | [rooms](rooms.md) |

```yaml
version: 1
transition:
  kind: slide
  duration: 300ms
rooms:
  - id: entrance
    x: 0
    "y": 0
    width: 320
    height: 180
  - id: hall
    x: 320
    "y": 0
    width: 640
    height: 180
    transition:
      kind: fade
      color: '#102030'
```

<!-- format: worldmap -->
### 世界地图

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `castle.yaml` | `version: 1` | `worldmap.Parse`、`worldmap.Encode` | [worldmap](worldmap.md) |

```yaml
version: 1
rooms:
  - id: entrance
    name: Castle Gate
    x: 0
    "y": 0
    width: 320
    height: 180
    links: [hall]
  - id: hall
    name: Great Hall
    x: 320
    "y": 0
    width: 320
    height: 180
markers:
  - id: save-gate
    kind: save
    room: entrance
    x: 40
    "y": 90
    label: Gate shrine
```

<!-- format: cards -->
### 卡牌桌面

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `board.yaml` | `version: 1` | `cards.ParseBoardDoc`、`cards.EncodeBoardDoc` | [cards](cards.md) |

```yaml
version: 1
card_size:
  w: 63
  h: 88
slots:
  - id: hand
    rect:
      x: 40
      "y": 400
      w: 560
      h: 120
    layout:
      fan:
        arc: 24
        sag: 14
```

<!-- format: cards/deck -->
### 卡牌定义集

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 卡牌定义文件，如 `cards/starter.yaml` | `version: 1` | `deck.ParseCardSet`、`deck.EncodeCardSet` | [cards](cards.md#牌堆)；Schema `https://nsgo.games/schemas/cardset.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/cardset.v1.json
version: 1
cards:
  - id: strike
    name: card.strike
    cost: 1
    type: attack
    rarity: starter
    target: one_enemy
    upgrade: strike_plus
    effects:
      - op: damage
        args:
          amount: 6
    art: art/strike.png
    text: Deal {amount} damage.
    flavor: card.strike.flavor
    attrs:
      artist: Ada
      faction: ironclad
  - id: strike_plus
    name: card.strike_plus
    cost: 1
    type: attack
    rarity: starter
    target: one_enemy
    effects:
      - op: damage
        args:
          amount: 9
    art: art/strike.png
    text: Deal {amount} damage.
```

## 游戏数据

<!-- format: datatable -->
### 数据表

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `.yaml` 或 `.yml`，如 `weapons.yaml`；也能加载 `.csv` 和 `.json` 导出文件，它们没有版本 | `version: 1` | `datatable.LoadYAML`、`datatable.MarshalYAML`；`datatable.LoadFile` 按扩展名选择读取方式 | [datatable](datatable.md)；外壳 Schema `https://nsgo.games/schemas/datatable.v1.json`，另可用 `datatable.Schema` 按行类型生成 |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/datatable.v1.json
version: 1
rows:
  - id: sword
    damage: 12
    cooldown: 400ms
    tags: [melee]
    craft: {tier: 1, kind: smithing}
    bonuses:
      - {stat: crit, value: 5}
      - {stat: parry, value: 2}
    stats: {attack: 12, speed: 3}
  - id: bow
    damage: 8
    cooldown: 1s
    tags: [ranged, two-handed]
    craft: {tier: 2, kind: fletching}
    bonuses:
      - {stat: range, value: 15}
    stats: {attack: 8, range: 15}
```

<!-- format: stats -->
### 属性

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `hero.yaml` | `version: 1` 或 `2` | `stats.Parse`、`stats.Encode` | [stats](stats.md)；Schema `https://nsgo.games/schemas/stats.v1.json` 与 `https://nsgo.games/schemas/stats.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/stats.v2.json
version: 2
stats:
  - name: health
    base: 100
    min: 0
    max: 100
  - name: attack
    base: 12
effects:
  - name: poison
    kind: timed
    steps: 300
    period: 60
    grantTags:
      - status.debuff.poison
    stacking:
      limit: 3
      by: source
      onReapply: refresh
      period: keep
      onExpire: one
    modifiers:
      - stat: health
        op: add
        value: -5
  - name: berserk
    kind: timed
    steps: 300
    modifiers:
      - stat: attack
        op: mul
        value: 1.5
```

<!-- format: tags -->
### Gameplay 标签

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `tags.yaml` | `version: 1` | `tags.Parse`、`tags.Encode` | [tags](tags.md) |

```yaml
version: 1
tags:
  - name: ability.fire
    description: Abilities that deal fire damage
  - name: ability.ice
  - name: status.debuff
    description: Harmful effects an enemy applies
  - name: status.debuff.stun
    description: Cannot act until it wears off
  - name: status.immune.stun
```

<!-- format: ability -->
### 技能集

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `hero.abilities.yaml` | `version: 1` 或 `2` | `ability.Parse`、`ability.Encode` | [ability](ability.md) |

```yaml
version: 2
abilities:
  - id: fireball
    name: ability.fireball
    action: cast
    costs:
      - resource: mana
        amount: 20
    cooldown: 2s
    castTime: 500ms
    tags: [ability.spell, ability.fire]
    requires:
      all:
        - status.grounded
    blockedBy:
      any:
        - status.debuff.stun
        - status.debuff.silence
    effects:
      - effect: burn
        to: target
      - effect: haste
        to: self
    params:
      basePower: 40
      scaling.int: 1.25
  - id: dash
    action: dash
    cooldown: 250ms
    charges: 3
    recharge: 4s
    tags: [ability.movement]
    cancels:
      any:
        - ability.spell
```

<!-- format: cues -->
### 玩法提示集

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `cues.yaml` / `*.cues.yaml`（由 `game check` 检查） | `version: 1` | `cues.Parse`、`cues.Encode` | [cues](cues.md)；schema `https://nsgo.games/schemas/cues.v1.json` |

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
      duration: 300ms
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

<!-- format: inventory -->
### 物品目录

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `items.yaml` | `version: 1`（仅物品）或 `version: 2`（带 `renamed` 与 `retired`） | `inventory.Parse`、`inventory.Catalog.Encode` | [inventory](inventory.md)；Schema `https://nsgo.games/schemas/inventory.v1.json`、`https://nsgo.games/schemas/inventory.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/inventory.v2.json
version: 2
renamed:
  rusty-sword: copper-sword
retired:
  - id: torch
    replacement: lantern
  - id: old-map
items:
  - id: copper-sword
    name: items.copper-sword.name
    equip: weapon
  - id: lantern
    name: items.lantern.name
```

<!-- format: inventory#recipes -->
### 合成配方书

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `recipes.yaml` | `version: 1` | `inventory.ParseRecipes`、`inventory.Book.Encode` | [inventory](inventory.md#合成配方)；Schema `https://nsgo.games/schemas/recipes.v1.json` |

```yaml
version: 1
recipes:
  - id: iron-bar
    station: station.forge
    time: 5s
    unlock: blueprint.smelting
    inputs:
      - item: iron-ore
        count: 3
      - tag: item.fuel
    outputs:
      - item: iron-bar
```

<!-- format: inventory#queue -->
### 合成队列状态

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 嵌入在 `save.Store` 存档槽（JSON）或 YAML 存档文件中 | `version: 1` | `inventory.Queue.Snapshot`、`inventory.Queue.Restore`、`inventory.QueueState.UnmarshalJSON`、`inventory.QueueState.UnmarshalYAML` | [inventory](inventory.md#合成队列) |

```json
{
  "version": 1,
  "nextId": 2,
  "pending": [
    {
      "id": "craft-1",
      "recipe": "iron-bar",
      "duration": "5s",
      "remaining": "3s",
      "refund": [
        {"item": "iron-ore", "count": 3},
        {"item": "coal", "count": 1}
      ],
      "outputs": [
        {"item": "iron-bar", "count": 1}
      ]
    }
  ]
}
```

<!-- format: quest -->
### 任务书

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `village.yaml` | `version: 1`（仅任务）或 `version: 2`（带 `renamed` 与 `retired`） | `quest.Parse`、`quest.Encode` | [quest](quest.md)；Schema `https://nsgo.games/schemas/quest.v1.json`、`https://nsgo.games/schemas/quest.v2.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/quest.v2.json
version: 2
renamed:
  quests:
    old-welcome: welcome
  objectives:
    - quest: welcome
      from: old-meet-elder
      to: meet-elder
retired:
  quests: [old-quest]
  objectives:
    - quest: welcome
      id: old-marker
      replacement: meet-elder
quests:
  - id: welcome
    title: quest.welcome.title
    autoStart: true
    objectives:
      - id: meet-elder
        kind: talk
        target: elder
  - id: herbs
    title: quest.herbs.title
    requires: [welcome]
    objectives:
      - id: moonleaf
        kind: collect
        target: moonleaf
        count: 4
    rewards:
      - kind: xp
        id: xp
        amount: 20
```

<!-- format: progression -->
### 关卡进度清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `levels.yaml` | `version: 1` | `progression.ParseManifest`、`progression.EncodeManifest` | [progression](progression.md)；schema `https://nsgo.games/schemas/progression.v1.json` |

```yaml
version: 1
packs:
  - id: meadow
    name:
      en: Meadow
      zh: 草地
    levels:
      - id: meadow-1
        name:
          en: First Light
          zh: 初光
        file: levels/meadow-1.yaml
        stars:
          metric: moves
          direction: lower
          two: 5
          three: 3
      - id: meadow-2
        file: levels/meadow-2.yaml
        unlock:
          after: [meadow-1]
```

<!-- format: progression#pack -->
### 简单关卡包

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `pack.yaml` | `version: 1` | `progression.Parse`、`progression.Encode` | [progression](progression.md)；schema `https://nsgo.games/schemas/progression-pack.v1.json` |

```yaml
version: 1
levels:
  - id: meadow-1
    stars: 3
  - id: meadow-2
    stars: 3
    unlockAt: 2
```

<!-- format: loot -->
### 掉落表

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `chest.yaml` | `version: 1` | `loot.Parse`、`loot.Encode` | [loot](loot.md)；Schema `https://nsgo.games/schemas/loot.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/loot.v1.json
version: 1
tables:
  - name: chest
    rolls:
      min: 1
      max: 3
    entries:
      - item: sword
        weight: 2.5
      - nothing: true
        weight: 6.5
```

<!-- format: spawn -->
### 刷怪计划表

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.spawn.yaml` / `*.spawn.yml`（由 `game check` 检查） | `version: 1` | `spawn.Parse`、`spawn.LoadFS`、`(*spawn.Document).Encode` | [spawn](spawn.md)；schema `https://nsgo.games/schemas/spawn.v1.json` |

```yaml
version: 1
maxLive: 40
points:
  gate:
    x: 40
    "y": -16
waves:
  - name: opening
    at: 1.5
    reward: power
    groups:
      - enemy: dart
        count: 5
        interval: 0.25
        spawnAt:
          kind: point
          name: gate
          step:
            x: 32
            "y": 0
curves:
  - name: endless
    budgets:
      golem: 4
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

<!-- format: loot#pool -->
### 抽取池

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `upgrades.yaml` 或 `shop.yaml` | `version: 1` | `loot.ParsePool`、`loot.EncodePool` | [loot](loot.md#抽取池) |

```yaml
version: 1
name: shop
levelName: level
rarityCurve:
  - at: 1
    weights:
      common: 80
      rare: 20
options:
  - id: knight
    weight: 1
    rarity: common
    copies: 22
  - id: mage
    weight: 1
    rarity: rare
    copies: 14
```

<!-- format: gametime -->
### 游戏日历

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `calendar.yaml` | `version: 1` | `gametime.ParseCalendar`、`gametime.LoadCalendarFS`、`gametime.EncodeCalendar` | [gametime](gametime.md)；schema `https://nsgo.games/schemas/calendar.v1.json` |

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

<!-- format: gametime#schedules -->
### 每日日程

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `schedules.yaml` | `version: 1` | `gametime.ParseSchedules`、`gametime.LoadSchedulesFS`、`gametime.EncodeSchedules` | [gametime](gametime.md)；schema `https://nsgo.games/schemas/schedules.v1.json` |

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

<!-- format: gametime#daynight -->
### 昼夜光照

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `daynight.yaml` | `version: 1` | `gametime.ParseDayNight`、`gametime.LoadDayNightFS`、`gametime.EncodeDayNight` | [gametime](gametime.md)；schema `https://nsgo.games/schemas/daynight.v1.json` |

```yaml
version: 1
hoursPerDay: 24
stops:
  - hour: 0
    ambient: '#0d1633b8'
    sunColor: '#6b88cc'
    sunDirection: [0.25, -0.94, 0.22]
    intensity: 0.15
    ambientIntensity: 0.12
    fogColor: '#121a2b'
    fogDensity: 0.03
    skyZenith: '#050a1a'
    skyHorizon: '#1a2338'
    exposure: 2
    moonColor: '#9fb2e0'
    moonDirection: [-0.3, -0.9, 0.3]
    moonIntensity: 0.25
  - hour: 12
    ambient: '#ffffff00'
    sunColor: '#fff8eb'
    sunDirection: [0.08, -0.98, 0.18]
    intensity: 1.35
    ambientIntensity: 0.45
    fogColor: '#b8c8d8'
    fogDensity: 0.005
    skyZenith: '#3a6fd8'
    skyHorizon: '#bcd6f2'
    exposure: 1
    moonDirection: [0.3, -0.9, -0.3]
    moonIntensity: 0
```

<!-- format: farming -->
### 作物

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.crops.yaml`，或开头注释指向该 schema 的游戏加载的任意 `.yaml` 文件，如 `crops.yaml`（由 `game check` 检查） | `version: 1` | `farming.ParseCrops`、`farming.LoadCropsFS`、`farming.EncodeCrops` | [农场规则](farming.md)；schema `https://nsgo.games/schemas/crops.v1.json` |

每种作物每浇水 `daysPerStage` 天长一个阶段，到最后一个阶段成熟。给出 `frames` 时，它为每个阶段各指定一个精灵帧，因此条目数必须等于 `stages`。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/crops.v1.json
version: 1
crops:
  - id: turnip
    stages: 3
    daysPerStage: 2
    frames: [turnip_seed, turnip_sprout, turnip_ripe]
    witheredFrame: turnip_withered
    seasons: [spring]
    yield: 1
  - id: tomato
    stages: 4
    daysPerStage: 3
    frames: [tomato_seed, tomato_sprout, tomato_growing1, tomato_ripe]
    seasons: [summer, autumn]
    regrows: 4
    yield: 3
```

<!-- format: placement -->
### 建造足迹

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `buildings.yaml` | `version: 1` | `placement.Parse`、`placement.Encode` | [placement](placement.md#足迹)；schema `https://nsgo.games/schemas/placement.v1.json` |

```yaml
version: 1
lattice: square
footprints:
  - name: farmhouse
    mask:
      - xx
      - x.
    rotations: [0, 1, 2, 3]
    requires: [soil]
    forbids: [water]
    adjacent: [road]
    entrances:
      - cell: {x: 0, "y": 2}
        requires: [path]
  - name: fence
    mask:
      - xxx
    pivot: {x: 1, "y": 0}
    rotations: [0, 1]
```

<!-- format: placement#layout -->
### 建造布局

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 存档或关卡里已放置的物体，如 `town.layout.yaml` | `version: 1` | `placement.ParseLayout`、`placement.EncodeLayout` | [placement](placement.md#保存) |

```yaml
version: 1
objects:
  - id: fence-1
    footprint: fence
    at: {x: 6, "y": 1}
  - id: house-1
    footprint: farmhouse
    at: {x: 3, "y": 2}
    rotation: 1
```

<!-- format: rpgdata -->
### RPG 数据库

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 单个合并 `.yaml` 文件（如 `rpg.yaml`）或按类别拆分的文件（`classes.yaml`、`actors.yaml`、`skills.yaml`、`enemies.yaml`、`troops.yaml`） | `version: 1` | `rpgdata.Parse`、`rpgdata.Encode`、`rpgdata.LoadDir`、`rpgdata.LoadFS`、`rpgdata.SaveDir` | [rpgdata](rpgdata.md) |

```yaml
version: 1
classes:
  - id: hero
    name: Hero
    maxLevel: 10
    levelXP: 100
    stats:
      attack:
        - 5
        - 7
        - 9
      hp:
        - 20
        - 26
        - 32
    skills:
      - id: slash
        level: 1
      - id: cleave
        level: 3
actors:
  - id: ren
    name: Ren
    class: hero
    level: 1
skills:
  - id: slash
    name: Slash
    scope: one_enemy
    formula: a.attack * 2 - b.defense
  - id: cleave
    name: Cleave
    scope: all_enemies
    formula: a.attack + 4
    cost: 4
enemies:
  - id: slime
    name: Slime
    hp: 12
    attack: 4
    defense: 1
    experience: 3
    gold: 2
troops:
  - id: meadow
    members:
      - enemy: slime
        x: 0
        "y": 0
      - enemy: slime
        x: 48
        "y": 0
```

<!-- format: battle#rules -->
### 战斗规则

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏嵌入的任意 `.yaml` 文件，如 `battle.yaml` | `version: 1` | `battle.ParseRules`、`battle.EncodeRules` | [battle](battle.md)；模式 `https://nsgo.games/schemas/battle-rules.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/battle-rules.v1.json
version: 1
turnMode: turn
criticalChance: 0.1
criticalMultiplier: 2
escapeChance: 0.6
elementChart:
  fire:
    ice: 1.5
    water: 0.5
  ice:
    fire: 0.5
emitActionEvents: true
```

<!-- format: battle#states -->
### 战斗状态

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏嵌入的任意 `.yaml` 文件，如 `states.yaml` | `version: 1` | `battle.ParseStates`、`battle.EncodeStates` | [battle](battle.md)；模式 `https://nsgo.games/schemas/battle-states.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/battle-states.v1.json
version: 1
states:
  - id: poison
    name: Poison
    turns: 3
    maxStacks: 2
    hpRatioTick: -0.1
    removeAtBattleEnd: true
  - id: sleep
    name: Sleep
    restriction: cannot_act
    priority: 10
    turns: 2
    removeOnDamageChance: 0.5
    removeAtBattleEnd: true
  - id: confuse
    name: Confuse
    restriction: attack_anyone
    priority: 5
    turns: 2
    removeAtBattleEnd: true
  - id: rage
    name: Rage
    restriction: attack_enemy
    priority: 4
    turns: 3
    removeAtBattleEnd: true
    modifiers:
      - stat: attack
        op: add
        value: 4
```

<!-- format: online/achievements -->
### 成就

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏嵌入的任意 `.yaml` 文件，如 `achievements.yaml` | `version: 1`、`2` 或 `3` | `achievements.Parse`、`achievements.Encode` | [achievements](achievements.md) |

```yaml
version: 3
achievements:
  - id: gem-collector
    title: Gem Collector
    description: Clear 500 gems.
    steps: 500
    platforms:
      gameCenter: dev.nsgo.test.gem_collector
      playGames: CgkIabc123EAIQAg
      steam:
        achievement: ACH_GEMS
        stat: gems
        thresholds:
          - 100
          - 250
      newgrounds: "12345"
      epic:
        achievement: EPIC_GEMS
        stat: gems_cleared
```

<!-- format: online/leaderboard -->
### 排行榜

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏嵌入的任意 `.yaml` 文件，如 `leaderboards.yaml` | `version: 1`、`2`、`3` 或 `4` | `leaderboard.Parse`、`leaderboard.Catalog.Encode` | [leaderboard](leaderboard.md) |

```yaml
version: 3
leaderboards:
  - name: high-score
    gameCenter: dev.nsgo.game.example.high_score
    playGames: CgkI6v7z8vQREAIQAQ
    steam:
      name: global_high
      sort: desc
      display: numeric
    epic:
      id: high_score_board
      stat: high_score_stat
    miniGame:
      key: best
      order: desc
    newgrounds: "67890"
```

<!-- format: online/liveops#reminders -->
### 本地提醒

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏嵌入的任意 `.yaml` 文件，如 `reminders.yaml` | `version: 1` | `liveops.ParseReminders`、`liveops.LoadRemindersFS`、`liveops.EncodeReminders` | [liveops](liveops.md#本地提醒)；Schema `https://nsgo.games/schemas/reminders.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/reminders.v1.json
version: 1
quietHours:
  start: "22:00"
  end: "08:00"
reminders:
  - id: energy_full
    title: reminder.energy.title
    body: reminder.energy.body
    delay: 2h0m0s
    onOpen: keep
  - id: daily_reward
    title: reminder.daily.title
    body: reminder.daily.body
    at: "09:00"
    repeat: daily
    onOpen: cancel
  - id: weekend_event
    title: reminder.weekend.title
    body: reminder.weekend.body
    at: "18:00"
    weekday: friday
    repeat: weekly
    onOpen: reschedule
    silent: true
```

<!-- format: online/liveops#ads -->
### 小游戏广告

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏嵌入的任意 `.yaml` 文件，如 `ads.yaml` | `version: 1` | `liveops.ParseAds`、`liveops.LoadAdsConfigFS`、`liveops.EncodeAds` | [liveops](liveops.md#小游戏广告) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/ads.v1.json
version: 1
interstitialInterval: 30s
interstitialCap: 3
placements:
    - name: revive
      kind: rewarded
      units:
        douyin: adunit-tt-revive
        wechat: adunit-wx-revive
    - name: level-end
      kind: interstitial
      unitId: adunit-level-end
    - name: menu
      kind: banner
      units:
        douyin: adunit-tt-menu
        wechat: adunit-wx-menu
      banner:
        left: 16
        top: 560
        width: 300
```

<!-- format: online/antiaddiction -->
### 中国大陆防沉迷节假日日历

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 传给 `antiaddiction.ParseCalendar` 或 `antiaddiction.LoadCalendarFromRoot` 的 `calendar.yaml` | `version: 1` | `antiaddiction.ParseCalendar`、`(*antiaddiction.Calendar).Marshal` | [在中国大陆发布](shipping-china.md#实名认证与未成年人防沉迷) |

```yaml
version: 1
holidays:
  - "2026-01-01"
  - "2026-05-01"
  - "2026-10-01"
workdays:
  - "2026-02-14"
  - "2026-10-10"
```

<!-- format: online/liveops/remoteconfig -->
### 签名远程配置与 A/B 实验

| 文件 | 版本 | 读写函数 | Schema | 字段 |
| --- | --- | --- | --- | --- |
| `remoteconfig.yaml`、已签名的 `*.remoteconfig.yaml` | `version: 1` | `remoteconfig.Parse`、`remoteconfig.Marshal`、`remoteconfig.SignBytes`、`remoteconfig.VerifyBytes` | [remoteconfig.v1.json](https://nsgo.games/schemas/remoteconfig.v1.json) | [liveops](liveops.md#签名远程配置与-ab-实验) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/remoteconfig.v1.json
version: 1
serial: 1
minAppVersion:
  version: 1.2.0
  storeURL: https://example.com/download
keys:
  - name: double_xp
    type: bool
    default: false
  - name: starter_pack_price
    type: int
    default: 499
rules:
  - id: ios-launch-boost
    when:
      platforms:
        - ios
      minAppVersion: 1.2.0
    values:
      double_xp: true
experiments:
  - id: starter_pack_pricing
    salt: starter-pack-2026
    start: "2026-10-01T00:00:00Z"
    end: "2026-11-01T00:00:00Z"
    variants:
      - id: control
        weight: 5000
      - id: cheaper
        weight: 5000
        values:
          starter_pack_price: 299
```
<!-- format: online/liveops/schedule -->
### 线上运营定时计划

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `schedule.yaml`、`*.schedule.yaml` | `version: 1` | `schedule.Load`、`(*schedule.Schedule).Marshal` | [liveops](liveops.md#墙上时钟计划) |

```yaml
version: 1
resets:
  - name: daily
    every: day
    at: "04:00"
    tz: Asia/Tokyo
  - name: weekly
    every: week
    "on": monday
    at: "04:00"
    tz: Asia/Tokyo
events:
  - id: halloween-2026
    start: 2026-10-24T04:00:00+09:00
    end: 2026-11-01T04:00:00+09:00
```

<!-- format: online/liveops/inbox -->
### 线上运营公告源

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 传给 `economyd serve -news` 或 `inbox.Options.News` 的 `news.yaml` | `version: 1` | `inbox.ParseNews`、`inbox.NewsConfig.Marshal` | [liveops](liveops.md#新闻与公告) |

```yaml
version: 1
posts:
  - id: patch-1-2
    titleKey: news.patch12.title
    bodyKey: news.patch12.body
    title:
      en: Patch 1.2 is live
      zh-Hans: 1.2 版本已上线
    body:
      en: Balance changes and a new arena.
      zh-Hans: 包含平衡性调整与全新竞技场。
    image: banners/patch-1-2.png
    audience:
      platforms:
        - ios
        - android
      minAppVersion: 1.2.0
      locales:
        - en
        - zh-Hans
    start: 2026-12-01T00:00:00Z
    end: 2026-12-31T00:00:00Z
  - id: winter-event
    titleKey: news.winter.title
    bodyKey: news.winter.body
    eventId: winter-2026
```

<!-- format: online/liveops/inbox#codes -->
### 可兑换礼包码与促销码活动

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 传给 `economyd serve -codes` 或 `economyd codes generate -codes` 的 `codes.yaml` | `version: 1` | `inbox.ParseCodes`、`inbox.CodesConfig.Marshal` | [liveops](liveops.md#可兑换礼包码与促销码) |

```yaml
version: 1
rateLimit:
  perAccount: 5
  perIP: 20
  window: 1m0s
campaigns:
  - id: launch-promo
    kind: shared
    code: WELCOME-2026
    currencies:
      - id: coins
        amount: 250
    start: 2026-12-01T00:00:00Z
    end: 2026-12-31T23:59:59Z
    totalLimit: 10000
    perAccountLimit: 1
  - id: press-keys
    kind: unique
    currencies:
      - id: gems
        amount: 200
    items:
      - id: potion
        amount: 3
    start: 2026-12-01T00:00:00Z
    end: 2027-01-31T23:59:59Z
    perAccountLimit: 1
```

<!-- format: online/liveops/analytics -->
### 分析事件目录

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 传给 `analyticsd serve -catalog` 或 `analytics.ServiceOptions.Catalog` 的 `catalog.yaml` | `version: 1` | `analytics.ParseCatalog`、`analytics.EncodeCatalog` | [liveops](liveops.md#统计分析) |

```yaml
version: 1
unknownEvents: refuse
maxProperties: 16
maxPropertyLength: 128
maxEventBytes: 4096
events:
  - name: level_complete
    description: Player finished a stage
    maxProperties: 8
    properties:
      - name: level
        type: number
        required: true
      - name: mode
        type: string
        maxLength: 32
      - name: won
        type: bool
```

<!-- format: online/liveops/analytics#config -->
### 分析收集器配置

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 由 `analyticsd init` 生成并由 `analyticsd serve -config` 读取的 `analytics.yaml` | `version: 1` | `analytics.ParseConfig`、`analytics.EncodeConfig` | [liveops](liveops.md#统计分析) |

```yaml
version: 1
audience: analytics
allowedOrigins:
  - https://game.example.com
retainDays: 90
maxBatchBytes: 1048576
maxBatchEvents: 500
metrics: 127.0.0.1:9093
```

<!-- format: fighting -->
### 招式集

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `moves.yaml` | `version: 1` | `fighting.Parse`、`fighting.Encode` | [fighting](fighting.md) |

```yaml
version: 1
input:
  up: up
  down: down
  left: left
  right: right
moves:
  - name: lp
    press:
      - lp
  - name: hadoken
    motion:
      - "2"
      - "3"
      - "6"
    window: 12
    press:
      - lp
    buffer: 8
    priority: 20
```

<!-- format: framedata -->
### 帧数据

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `fighter.yaml` | `version: 1` | `framedata.Parse`、`framedata.Encode` | [framedata](framedata.md) |

```yaml
version: 1
moves:
  - name: idle
    animation: idle
    length: 8
    loop: true
    boxes:
      - kind: hurt
        start: 1
        end: 8
        x: -12
        "y": -80
        width: 24
        height: 80
```

<!-- format: platformer -->
### 平台跳跃控制器

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `hero.yaml` | `version: 1` | `platformer.ParseConfig`、`platformer.EncodeConfig` | [platformer](platformer.md) |

```yaml
version: 1
coyote_time: 100ms
jump_buffer: 100ms
jump_speed: 284
jump_cut: 0.55
jump_cut_min_speed: 110
gravity: 720
max_fall_speed: 320
run_speed: 98
ground_accel: 960
ground_decel: 1150
air_accel: 680
wall_slide_speed: 60
wall_coyote_time: 80ms
wall_jump_speed_x: 150
wall_jump_speed_y: 260
wall_jump_lock: 150ms
```

<!-- format: vehicle3d -->
### 载具

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `car.yaml` | `version: 1` | `vehicle3d.ParseConfig`、`vehicle3d.EncodeConfig` | [vehicle3d](vehicle3d.md) |

```yaml
version: 1
name: kart
mass: 300
chassisHalfExtents: [0.6, 0.2, 1]
chassisOffset: [0, 0, 0]
engineForce: 2000
reverseForce: 0
maxSpeed: 20
maxReverseSpeed: 5
brakeForce: 4000
handbrakeGrip: 0
maxSteerAngle: 25
steerRate: 90
drag: 0
rollingResistance: 0
rollInfluence: 0
angularDamping: 0
wheels:
  - name: front
    anchor: [0, -0.1, -0.8]
    radius: 0.25
    restLength: 0.2
    stiffness: 20000
    damping: 2000
    maxForce: 10000
    friction: 1.2
    steer: true
    brake: true
  - name: rear
    anchor: [0, -0.1, 0.8]
    radius: 0.25
    restLength: 0.2
    stiffness: 20000
    damping: 2000
    maxForce: 10000
    friction: 1.2
    drive: true
    brake: true
```

<!-- format: vehicle3d#track -->
### 载具赛道

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `stadium.track.yaml` | `version: 1` | `vehicle3d.ParseTrack`、`vehicle3d.EncodeTrack`、`vehicle3d.Track.Encode` | [vehicle3d](vehicle3d.md#赛道文件)；Schema 为 `https://nsgo.games/schemas/vehicle3d-track.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/vehicle3d-track.v1.json
version: 1
name: stadium
laps: 2
checkpoints:
  - name: start-finish
    center: [0, 1, 10]
    halfExtents: [7, 2, 0.5]
  - name: far-hairpin
    center: [15, 1, -35]
    halfExtents: [7, 2, 0.5]
    rotation: [0, 0.70710677, 0, 0.70710677]
racingLine:
  - position: [0, 0, 20]
    targetSpeed: 22
  - position: [15, 0, -35]
    targetSpeed: 13
```

<!-- format: bullets -->
### 弹幕模式

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `patterns.yaml` | `version: 1` | `bullets.Parse`、`bullets.Encode` | [bullets](bullets.md) |

```yaml
version: 1
patterns:
  - name: bloom
    kind: ring
    frame: orb
    count: 24
    speed: 90
    spin: 7.5
    shots: 6
    interval: 400ms
    lifetime: 6s
    radius: 4
```

<!-- format: rts -->
### 阵型

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `formations.yaml` | `version: 1` | `rts.ParseFormations`、`rts.Formations.Encode` | [rts](rts.md) |

```yaml
version: 1
formations:
  - name: line
    shape: line
    spacing: 1.5
  - name: wedge
    shape: wedge
    spacing: 1.5
```

<!-- format: rts#map -->
### RTS 地图

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `skirmish.map.yaml` | `version: 1` | `rts.ParseMap`、`rts.LoadMap`、`rts.LoadMapFS`、`rts.Map.Encode` | [rts](rts.md#地图)；Schema 为 `https://nsgo.games/schemas/rts-map.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/rts-map.v1.json
version: 1
name: Twin Plateaus
width: 8
height: 6
cellSize: 16
origin: [-64, -48]
flagRuns:
  - wb*16
  - vc*3
  - wr*2
  - vc*3
  - wb*22
  - .*2
cliffRuns:
  - 0*16
  - 1*32
startLocations:
  - name: north_base
    team: 1
    x: -40
    "y": -40
  - name: south_base
    team: 2
    x: 40
    "y": 24
resources:
  - name: north_gold
    kind: gold
    amount: 1500
    x: -24
    "y": -40
  - name: south_gas
    kind: vespene
    amount: 750
    x: 24
    "y": 24
```

<!-- format: ai -->
### 效用 AI

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `guard.utility.yaml` | `version: 1` | `ai.ParseUtility`、`ai.EncodeUtility` | [ai](ai.md#效用-ai) |

```yaml
version: 1
momentum: 0.1
actions:
  - name: attack
    weight: 1.2
    considerations:
      - name: target_close
        input: target_distance
        max: 200
        curve:
          kind: linear
          slope: -1
          shiftY: 1
      - name: healthy
        input: health_ratio
        curve:
          kind: logistic
          slope: 1
          exponent: 10
          shiftX: 0.35
  - name: heal
    weight: 1.1
    considerations:
      - name: low_health
        input: health_ratio
        curve:
          kind: polynomial
          slope: -1
          exponent: 2
          shiftY: 1
      - name: has_potion
        input: potion_count
        curve:
          kind: step
          slope: 1
          shiftX: 0.5
```

<!-- format: ai#goap -->
### GOAP 动作集

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `camp.goap.yaml` | `version: 1` | `ai.ParseGOAP`、`ai.EncodeGOAP` | [ai](ai.md#目标导向行动规划goap) |

```yaml
version: 1
nodeBudget: 512
facts:
  bools:
    - has_axe
    - has_fire
  ints:
    - wood
actions:
  - name: fetch_axe
    cost: 1
    check: axe_available
    effects:
      bools:
        - fact: has_axe
          value: true
  - name: chop_wood
    cost: 1
    preconditions:
      bools:
        - fact: has_axe
          value: true
    effects:
      ints:
        - fact: wood
          op: add
          value: 1
  - name: gather_sticks
    cost: 3
    effects:
      ints:
        - fact: wood
          op: add
          value: 1
  - name: build_fire
    cost: 1
    preconditions:
      ints:
        - fact: wood
          op: gte
          value: 2
    effects:
      bools:
        - fact: has_fire
          value: true
      ints:
        - fact: wood
          op: add
          value: -2
goals:
  - name: light_campfire
    priority: 10
    target:
      bools:
        - fact: has_fire
          value: true
```

<!-- format: ai#bt -->
### 行为树

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.bt.yaml`，如 `guard.bt.yaml` | `version: 1` | `ai.ParseBehaviorTree`、`ai.EncodeBehaviorTree`、`ai.LoadBehaviorTreeFS`、`ai.BuildBehaviorTree` | [ai](ai.md#yaml-行为树) · [schema](schemas.md) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/bt.v1.json
version: 1
name: guard
blackboard:
  - key: enemy_seen
    type: bool
    default: false
  - key: enemy_distance
    type: float
    default: 999
root:
  type: selector
  children:
    - type: blackboard_condition
      key: enemy_seen
      op: eq
      value: true
      abort: both
      child:
        type: selector
        children:
          - type: blackboard_condition
            key: enemy_distance
            op: lte
            value: 32
            abort: both
            child:
              type: cooldown
              duration: 500ms
              child:
                type: action
                action: attack
                params:
                  damage: 15
          - type: action
            action: chase
            params:
              speed: 120
    - type: subtree
      path: patrol.bt.yaml
      params:
        wait: 200ms
      keys:
        home: home_pos
```

<!-- format: ai#statetree -->
### AI 状态树

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.statetree.yaml`，如 `boss.statetree.yaml` | `version: 1` | `ai.ParseStateTree`、`ai.EncodeStateTree`、`ai.LoadStateTreeFS` | [ai](ai.md#状态树) · [schema](schemas.md) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/statetree.v1.json
version: 1
name: guard
blackboard:
  - key: enemy_seen
    type: bool
    default: false
states:
  - id: patrol
    tasks:
      - action: walk_route
    transitions:
      - trigger: condition
        conditions:
          - key: enemy_seen
            op: eq
            value: true
        to: combat
  - id: combat
    transitions:
      - trigger: event
        event: enemy_lost
        to: patrol
    children:
      - id: attack
        tasks:
          - action: attack
            params:
              damage: 15
        transitions:
          - trigger: completed
            to: next
      - id: reposition
        tasks:
          - action: move_to_cover
        transitions:
          - trigger: completed
            to: combat/attack
            restart: true
```

<!-- format: pathfind/navbake -->
### 导航网格

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `crypt.navmesh.yaml`，通常每个关卡、每种代理一个 | `version: 1`（可选 `polygonAreas` 与 `polygonFlags` 记录逐多边形区域 ID 与标志位掩码） | `navbake.Parse`、`navbake.Mesh.Encode` | [navbake](navbake.md) |

```yaml
version: 1
agent: small
radius: 2
polygons:
  - [[2.0078125, 2.0078125], [37.992188, 2.0078125], [37.992188, 17.992188], [19.601562, 17.992188]]
  - [[2.0078125, 2.0078125], [19.601562, 17.992188], [18.863281, 18.296875]]
  - [[2.0078125, 2.0078125], [18.863281, 18.296875], [18.296875, 18.863281]]
  - [[2.0078125, 2.0078125], [18.296875, 18.863281], [17.992188, 19.601562]]
  - [[2.0078125, 2.0078125], [17.992188, 19.601562], [17.992188, 37.992188], [2.0078125, 37.992188]]
```

<!-- format: procgen -->
### 图块规则

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `ruins.yaml` | `version: 1` | `procgen.ParseRules`、`procgen.EncodeRules` | [procgen](procgen.md) |

```yaml
version: 1
tiles:
  - name: floor
    weight: 6
    walkable: true
  - name: water
    weight: 2
neighbors:
  - left: floor
    right: floor
  - left: floor
    right: water
  - left: water
    right: floor
  - left: water
    right: water
  - up: floor
    down: floor
  - up: floor
    down: water
  - up: water
    down: floor
  - up: water
    down: water
```

<!-- format: procgen#rooms -->
### 地牢房间模板

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `rooms.yaml` | `version: 1` | `procgen.ParseRoomTemplates`、`procgen.EncodeRoomTemplates` | [procgen](procgen.md) |

```yaml
version: 1
rooms:
  - id: start_hub
    weight: 1
    tags:
      - start
    doors:
      - side: north
        offset: 3
      - side: south
        offset: 3
      - side: east
        offset: 2
      - side: west
        offset: 2
    tiles:
      - '###.###'
      - '#.....#'
      - '.......'
      - '#.....#'
      - '###.###'
  - id: boss_vault
    tags:
      - goal
    width: 7
    height: 5
    source: rooms/boss_vault.tmj
    doors:
      - side: north
        offset: 3
      - side: south
        offset: 3
      - side: east
        offset: 2
      - side: west
        offset: 2
```

<!-- format: procgen#placement -->
### 程序化放置

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.placement.yaml` 文件，如 `forest.placement.yaml` | `version: 1` | `procgen.ParsePlacement`、`procgen.EncodePlacement` | [procgen](procgen.md) |

```yaml
version: 1
seed: 7
steps:
  - id: scatter
    sampler: poisson
    minDistance: 2
  - id: trees
    filter: subtract
    input: scatter
    shapes:
      - circle: {x: 10, "y": 10, radius: 4}
    rotation: [0, 360]
    prefab: tree
```

<!-- format: vn -->
### 视觉小说角色表

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `cast.yaml` | `version: 1` | `vn.ParseCast`、`vn.EncodeCast` | [vn](vn.md) |

```yaml
version: 1
slots:
  - name: left
    x: 0.25
characters:
  - id: aiko
    name: Aiko
    color: '#e07a5f'
    slot: left
    defaultExpression: neutral
    expressions:
      - name: neutral
        frame: aiko_neutral
      - name: smile
        frame: aiko_smile
```

<!-- format: match3 -->
### 三消关卡

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 关卡文件，如 `levels/cavern-01.yaml` | `version: 1` | `match3.ParseLevel`、`match3.LoadLevelFS`、`match3.EncodeLevel` | [三消关卡](match3-levels.md)、[三消棋盘](match3.md)；schema `https://nsgo.games/schemas/match3.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/match3.v1.json
version: 1
id: cavern-01
name: Crystal Cavern
width: 6
height: 6
colors:
  - ruby
  - sapphire
  - emerald
  - amber
  - amethyst
seed: 42
moves: 20
mask:
  - X....X
  - '......'
  - '......'
  - '......'
  - '......'
  - X....X
spawners:
  - column: 1
    weights:
      emerald: 2
      ruby: 3
      sapphire: 2
  - column: 4
    row: 1
blockers:
  - x: 2
    "y": 2
    kind: jelly
    hp: 1
  - x: 3
    "y": 2
    kind: crate
    hp: 2
  - x: 3
    "y": 2
    kind: jelly
    hp: 1
  - x: 2
    "y": 3
    kind: ice
    hp: 1
  - x: 3
    "y": 3
    kind: chain
    hp: 1
goals:
  - kind: clear_jelly
  - kind: collect
    target: 12
    color: ruby
  - kind: score
    target: 1500
```

<!-- format: mergegame -->
### 合成链

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `data/chains.yaml` 或游戏加载的任意 `.yaml` 文件 | `version: 1` | `mergegame.Parse`、`mergegame.Encode` | [合并游戏](mergegame.md)；schema `https://nsgo.games/schemas/mergechains.v1.json` |

每条链从低到高列出两个以上层级；同一层级的两个相同物品合成下一层级，`value` 是出售该层级所得。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/mergechains.v1.json
version: 1
chains:
  - id: plants
    tiers:
      - id: seed
        value: 1
      - id: sprout
        value: 2
      - id: sapling
        value: 5
      - id: tree
        value: 12
  - id: tools
    tiers:
      - id: pouch
        value: 0
      - id: toolbox
        value: 0
```

<!-- format: mergegame#generators -->
### 合并生成器

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `data/generators.yaml` 或游戏加载的任意 `.yaml` 文件 | `version: 1` | `mergegame.ParseGenerators`、`mergegame.EncodeGenerators`、`Generators.Check` | [合并游戏](mergegame.md#生成器与体力)；schema `https://nsgo.games/schemas/mergegenerators.v1.json` |

`chain` 与 `tier` 指定充当生成器的棋盘物品。每次点击消耗 `energy` 和一次 `charges`，充能每隔 `recharge`（整秒）恢复一次，并按 `weight` 从 `outputs` 中掉落一个物品。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/mergegenerators.v1.json
version: 1
generators:
  - chain: tools
    tier: pouch
    energy: 1
    charges: 12
    recharge: 10m0s
    outputs:
      - chain: plants
        tier: seed
        weight: 3
      - chain: plants
        tier: sprout
        weight: 1
```

<!-- format: mergegame#orders -->
### 合并订单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `data/orders.yaml` 或游戏加载的任意 `.yaml` 文件 | `version: 1` | `mergegame.ParseOrders`、`mergegame.EncodeOrders`、`Orders.Check` | [合并游戏](mergegame.md#棋盘)；schema `https://nsgo.games/schemas/mergeorders.v1.json` |

订单从玩家等级 `level` 起提供，取走所列每种物品各 `count` 个，支付 `coins` 和 `xp`。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/mergeorders.v1.json
version: 1
orders:
  - id: first-sapling
    level: 1
    items:
      - chain: plants
        tier: sapling
        count: 1
    coins: 10
    xp: 5
  - id: orchard
    level: 3
    items:
      - chain: plants
        tier: tree
        count: 2
      - chain: plants
        tier: sprout
        count: 1
    coins: 60
    xp: 25
```

<!-- format: mergegame#board -->
### 合并棋盘状态

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 存档槽内，或游戏写出的任意 `.yaml` 文件 | `version: 1` | `mergegame.ParseBoard`、`mergegame.EncodeBoard`、`Board.State`、`mergegame.RestoreBoard` | [合并游戏](mergegame.md#保存) |

格子从左上角起逐行列出。锁定的格子不放物品，`sale` 是最后一次出售，可被撤销。

```yaml
version: 1
width: 3
height: 2
locked:
  - x: 2
    "y": 1
items:
  - x: 0
    "y": 0
    chain: tools
    tier: pouch
  - x: 1
    "y": 0
    chain: plants
    tier: seed
sale:
  x: 0
  "y": 1
  chain: plants
  tier: sprout
  value: 2
```

<!-- format: rhythm -->
### 节拍图

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 曲目旁边的 `.yaml` 文件，如 `opening.beatmap.yaml` | `version: 1` | `rhythm.ParseBeatMap`、`rhythm.EncodeBeatMap` | [rhythm](rhythm.md)；Schema `https://nsgo.games/schemas/beatmap.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/beatmap.v1.json
version: 1
title: Opening
offsetMs: 120
tempos:
  - beat: 0
    bpm: 120
  - beat: 62.5
    bpm: 140
meters:
  - beat: 0
    beatsPerBar: 4
```

<!-- format: rhythm#chart -->
### 谱面

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 所引用节拍图旁边的 `.yaml` 文件，如 `opening-hard.chart.yaml` | `version: 1` | `rhythm.ParseChart`、`rhythm.EncodeChart` | [rhythm](rhythm.md#谱面)；Schema `https://nsgo.games/schemas/chart.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/chart.v1.json
version: 1
beatMap: opening.beatmap.yaml
id: hard
name: Hard
level: 7
notes:
  - {beat: 0, lane: 0}
  - {beat: 0, lane: 3}
  - {beat: 1.5, lane: 1, length: 2}
  - {beat: 3.5, lane: 1}
```

<!-- format: idle -->
### 数字区域设置

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `de.yaml` | `version: 1` | `idle.ParseLocale`、`idle.EncodeLocale` | [idle](idle.md) |

```yaml
version: 1
name: de
decimal: ','
group: .
exponent: E
units:
  - exp: 3
    suffix: ' Tsd.'
  - exp: 6
    suffix: ' Mio.'
```

<!-- format: idle#meter -->
### 墙上时钟恢复槽状态

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 嵌入在 `save.Store` 存档槽（JSON）或 YAML 存档文件中 | `version: 1` | `idle.Meter.State`、`idle.Meter.Restore`、`idle.MeterState.UnmarshalJSON`、`idle.MeterState.UnmarshalYAML` | [idle](idle.md#墙上时钟恢复槽) |

```json
{
  "version": 1,
  "value": 3,
  "anchor": "2026-03-14T10:00:00Z",
  "seen": "2026-03-14T10:15:00Z"
}
```

当 `seen` 与 `anchor` 相等时省略。

<!-- format: idle#jobs -->
### 实时任务状态

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 嵌入在 `save.Store` 存档槽（JSON）或 YAML 存档文件中 | `version: 1` | `idle.Jobs.State`、`idle.Jobs.Restore`、`idle.JobsState.UnmarshalJSON`、`idle.JobsState.UnmarshalYAML` | [idle](idle.md#实时任务) |

```json
{
  "version": 1,
  "seen": "2026-03-14T10:15:00Z",
  "jobs": [
    {
      "id": "barn",
      "start": "2026-03-14T10:00:00Z",
      "duration": "2h0m0s"
    },
    {
      "id": "wheat",
      "start": "2026-03-14T10:05:00Z",
      "duration": "20m0s"
    }
  ]
}
```

`jobs` 按 `id` 排序；每个 `duration` 是 Go 时长字符串（如 `30m0s`、`2h0m0s`）。

<!-- format: quality -->
### 画质预设

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏加载的任意 `.yaml` 文件，如 `quality.yaml` | `version: 2` | `quality.ParseConfig`、`quality.EncodeConfig` | [quality](quality.md) |

```yaml
version: 2
presets:
  low:
    resolution_scale: 0.5
    particle_scale: 0.25
    effects: false
    shadows: false
    sampling: nearest
  medium:
    resolution_scale: 0.75
    particle_scale: 0.6
    effects: true
    shadows: false
  high:
    resolution_scale: 1
    particle_scale: 1
    effects: true
    shadows: true
devices:
  - model: Samsung SM-A
    os: android
    level: low
  - os: web
    idiom: phone
    level: medium
adapt:
  target_fps: 30
  window_frames: 120
  upgrade_windows: 3
  resolution_steps:
    - 0.85
    - 0.65
```

## 服务器

<!-- format: online/accounts -->
### 账号服务

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `accounts.yaml`，传给 `accountsd -config` | `version: 1` | `accounts.ParseConfig`、`accounts.Config.Marshal` | [accounts](accounts.md) |

```yaml
version: 1
issuer: https://accounts.example.com
audience: my-game
tokenTTL: 1h30m30s
disableGuests: true
password:
  minLength: 10
  argon2id:
    time: 2
    memoryKiB: 19456
    threads: 1
allowedOrigins:
  - https://play.example.com
metrics: 127.0.0.1:9101
```

<!-- format: online/accounts/authtoken -->
### 令牌密钥集

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `keys.yaml`，由 `accountsd genkey` 写出 | `version: 1` | `authtoken.ParseKeySet`、`authtoken.KeySet.Marshal` | [accounts](accounts.md) |

```yaml
version: 1
issuer: https://accounts.example.com
audience: my-game
keys:
  - id: 2317febd373fcbcd
    key: hze+0cYruVRddgjkbHzgCeWWJbEsBkn6K8JNHRDf6Wg=
```

<!-- format: online/cloudsave -->
### 云存档服务

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `cloudsave.yaml`，传给 `cloudsaved -config` | `version: 1` | `cloudsave.ParseConfig`、`cloudsave.Config.Marshal` | [cloudsave](cloudsave.md) |

```yaml
version: 1
maxSlotBytes: 1048576
maxSlots: 32
keepVersions: 5
allowedOrigins:
  - https://play.example.com
metrics: 127.0.0.1:9102
```

<!-- format: online/economy -->
### 经济服务

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `economy.yaml`，传给 `economyd -config` | `version: 1` | `economy.ParseConfig`、`economy.Config.Marshal` | [economy](economy.md) |

```yaml
version: 1
audience: economy
serverAudience: economy-server
currencies:
  - id: coins
    cap: 1000000
  - id: gems
items:
  - id: health-potion
    cap: 99
  - id: starter-sword
    cap: 1
exchanges:
  - id: buy-potion
    spendCurrencies:
      - id: coins
        amount: 50
    grantItems:
      - id: health-potion
        amount: 1
products:
  - id: com.example.game.gems100
    currencies:
      - id: gems
        amount: 100
allowedOrigins:
  - https://play.example.com
metrics: 127.0.0.1:9104
```

<!-- format: online/leaderboard/selfhost -->
### 排行榜服务

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `leaderboards.yaml`，传给 `leaderboardd -config` | `version: 1` | `selfhost.ParseConfig`、`selfhost.Config.Marshal` | [leaderboard/selfhost](leaderboard-selfhost.md) |

```yaml
version: 1
proofTTL: 10m
boards:
  - name: high-score
    order: descending
    reset: allTime
  - name: weekly-sprint
    order: ascending
    reset: weekly
    weekStart: sunday
    keep: 4
allowedOrigins:
  - https://play.example.com
metrics: 127.0.0.1:9103
```

<!-- format: online/social -->
### 社交服务

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `social.yaml`，传入 `social.New` | `version: 1` | `social.ParseConfig`、`social.Config.Marshal` | [social](social.md#好友与屏蔽) |

```yaml
version: 1
audience: social
maxFriends: 100
maxPendingInvites: 50
inviteRateLimit:
  limit: 20
  window: 1h
maxGroupsPerAccount: 10
defaultMaxMembers: 50
groupNameMinLength: 3
groupNameMaxLength: 32
allowedOrigins:
  - https://play.example.com
```

<!-- format: online/admin -->
### 运维人员

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `operators.yaml`，由服务守护进程配置的 `admin.operators` 字段指定 | `version: 1` | `admin.ParseOperators`、`admin.Operators.Marshal`、`game admin operator` | [admin](admin.md#运维人员与角色) |

```yaml
version: 1
operators:
  - id: ada
    role: owner
    password: $argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g
    totp: required
  - id: ci
    role: viewer
    tokensNotBefore: "2026-11-30T12:00:00Z"
roles:
  support-lead:
    - '*.read'
    - accounts.*
```

`password` 是 PHC 字符串格式的 argon2id 哈希，从不是明文密码；只用持有者令牌的运维人员没有这一项。`totp` 为 `required` 或省略。`tokensNotBefore` 省略，或为带引号、精确到秒的 RFC 3339 UTC 时间，该运维人员在此之前签发的持有者令牌都被拒绝。`role` 是内置角色（`viewer`、`support`、`moderator`、`operator`、`owner`）或 `roles` 中的角色；`roles` 把角色名映射到权限模式，按名称排序写出。监听地址把接受过的 TOTP 验证码记录为它旁边 `<name>.totp-used` 目录中名为 `<operator>@<时间步>` 的空文件，`game admin` 从不编辑它们。同样的 `admin:` 块（`addr`、`operators`、`audit`、`allowedOrigins`、`sessionTTL`、`idleTimeout`、`console`）是账号、云存档和排行榜服务配置中可选的最后一个字段。

<!-- format: online/admin#totp -->
### 运维人员 TOTP 密钥

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 运维人员文件 `<name>.yaml` 旁的 `<name>.totp.yaml`，只有服务自己可读 | `version: 1` | `admin.ParseTOTPSecrets`、`admin.TOTPSecrets.Marshal`、`game admin operator totp` | [admin](admin.md#管理运维人员) |

```yaml
version: 1
secrets:
  - operator: ada
    secret: GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ
```

`secret` 是验证器应用的共享密钥，为无填充的大写 base32（RFC 4648），解码后 16 到 64 字节；每个 `totp: required` 的运维人员一条，按运维人员排序。该文件以明文保存密钥，因此不放进版本控制。

<!-- format: online/admin/console -->
### 运维控制台

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `console.yaml`，由提供控制台的服务守护进程的 `admin.console` 字段指定 | `version: 1` | `console.Parse`、`console.Config.Marshal` | [admin](admin.md#运维控制台) |

```yaml
version: 1
title: Star Catcher
services:
  accounts: https://admin-accounts.example.com
  cloudsave: https://admin-cloudsave.example.com
  leaderboard: https://admin-leaderboard.example.com
  server: https://admin-server.example.com
```

`title` 省略，或为 1 到 64 个可打印字符，是控制台的标题。`services` 的每一项（`accounts`、`cloudsave`、`leaderboard`、`server`）是该服务管理监听地址的源，`http` 或 `https`，不带路径；提供控制台的监听地址所属的服务不需要条目，没有条目的服务在控制台中没有页面。省略的条目不会写出。

<!-- format: online/netplay/wire -->
### 网络线路消息 Schema

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.wire.yaml`（位于 `pkg/online/netplay/wire/` 或游戏包内） | `version: 1` | `wire.Parse`、`wire.Encode` | [netplay/wire](netplay-wire.md)；schema `https://nsgo.games/schemas/wire.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/wire.v1.json
version: 1
package: props
order: le
enums:
  - name: Stance
    type: u8
    values:
      - name: idle
        value: 0
      - name: running
        value: 1
messages:
  - name: FighterProps
    fields:
      - name: team
        type: bits
        bits: 4
      - name: combo
        type: bits
        bits: 4
      - name: aim_x
        type: qfloat
        qfloat:
          min: -1
          max: 1
          bits: 12
      - name: aim_y
        type: qfloat
        qfloat:
          min: -1
          max: 1
          bits: 12
      - name: stance
        type: Stance
      - name: hp_delta
        type: svarint
        bits: 32
      - name: stamina
        type: fixed
        fixed:
          scale: 100
          type: u16
      - name: state
        type: mask
        mask:
          type: u8
          delta: true
          fields:
            - name: shield
              type: qfloat
              qfloat:
                min: 0
                max: 100
                bits: 10
            - name: tag
              type: string
```

<!-- format: online/netplay/roomstate -->
### 网络房间状态 Schema

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.roomstate.yaml`（位于游戏包或示例目录下） | `version: 1` | `roomstate.Parse`、`roomstate.Encode` | [netplay](netplay.md#房间状态roomstate)；schema `https://nsgo.games/schemas/roomstate.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/roomstate.v1.json
version: 1
package: cardtable
root: CardTable
order: le
enums:
  - name: TablePhase
    type: u8
    values:
      - name: dealing
        value: 0
      - name: playing
        value: 1
structs:
  - name: Seat
    teamField: team
    fields:
      - name: name
        type: string
        view: all
      - name: team
        type: string
        view: all
      - name: hand
        type: list
        of: string
        view: owner
      - name: signal
        type: string
        view: team
  - name: CardTable
    fields:
      - name: phase
        type: TablePhase
        view: all
      - name: round
        type: u32
        view: all
      - name: table_cards
        type: list
        of: string
        view: all
      - name: seats
        type: map
        of: Seat
        view: all
        ownerFromKey: true
      - name: draw_pile
        type: list
        of: string
        view: server
```

<!-- format: online/gameserver -->
### 游戏服务器

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `server.yaml`，由 `dedicatedserver init -config` 写出、`dedicatedserver serve -config` 读取 | `version: 1` | `gameserver.ParseConfig`、`gameserver.Config.Marshal` | [gameserver](gameserver.md) |

```yaml
version: 1
listen:
  websocket:
    addr: :8443
  udp:
    addr: :8444
auth:
  gracePeriod: 15s
  idleTimeout: 10s
  maxPeers: 1024
limits:
  policy: disconnect
  packetsPerSecond: 120
  bytesPerSecond: 65536
  maxMessageSize: 4096
rooms:
  defaultCapacity: 4
  emptyTimeout: 2m0s
match:
  rate: 60
health:
  addr: :9090
```

<!-- format: online/gameserver/loadtest -->
### 负载测试配置

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `loadtest.yaml`，由 `go tool game loadtest run` 与 `loadtest.LoadFile` 读取 | `version: 1` | `loadtest.Load`、`loadtest.Config.Marshal` | [gameserver](gameserver.md#网络负载测试) |

```yaml
version: 1
target: ws://127.0.0.1:8443/game
clients: 16
rampUp: 1s
duration: 10s
script: pingpong
metricsURL: http://127.0.0.1:8081/metrics
metricsInterval: 5s
```

<!-- format: online/gameserver/loadtest#report -->
### 负载测试报告

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `loadtest.report.yaml`，由 `go tool game loadtest run -out` 与 `loadtest.SaveReportFile` 写出 | `version: 1` | `loadtest.ParseReport`、`loadtest.Report.Marshal` | [gameserver](gameserver.md#网络负载测试) |

```yaml
version: 1
target: ws://127.0.0.1:8443/game
script: pingpong
clients:
  configured: 16
  connected: 16
  rejected: 0
  dialErrors: 0
  disconnects: 0
rampUp: 1s
duration: 10s
handshake:
  count: 16
  min: 1ms
  p50: 2ms
  p95: 4ms
  p99: 5ms
  max: 5ms
rtt:
  count: 320
  min: 500µs
  p50: 1.2ms
  p95: 2.8ms
  p99: 3.5ms
  max: 4ms
channels:
  - channel: reliable-ordered
    sent: 16
    received: 16
    lost: 0
    bytesSent: 128
    bytesReceived: 208
  - channel: unreliable
    sent: 320
    received: 320
    lost: 0
    bytesSent: 2560
    bytesReceived: 2560
serverMetrics:
  url: http://127.0.0.1:8081/metrics
  scrapeErrors: 0
  samples:
    - elapsed: 5s
      peers: 16
      rooms: 4
      tickDuration: 150µs
      bytesIn: 2688
      bytesOut: 2768
      guardPackets: 336
      guardBytes: 2688
      matches:
        - match: room-1
          tickCount: 300
          tickMean: 120µs
          tickP95: 475µs
          tickP99: 495µs
          overruns: 0
          missedTicks: 0
```

## 程序写出的 YAML 文件

这些文件由程序写给自己用，但出于同样的理由也是 YAML：人能读懂它、在评审中看它的 diff，必要时还能编辑它。

<!-- format: editor -->
### 编辑器视图状态

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `.game/editor.yaml`（`editor.ViewStateFile`） | `version: 1` | 编辑器（`Editor.SaveViewState`，以及打开场景时） | [编辑器](editor.md#在-3d-视图中导航891) |

`scenes` 列出编辑器显示过的每个场景，按 `path` 排序，`path` 是场景文件相对项目根目录、以斜杠分隔的路径。`camera3D` 是该场景上次被切走、保存或关闭时 3D 视口的相机：注视点 `target`、以弧度表示的 `yaw` 与 `pitch`、到注视点的距离 `distance`、以弧度表示的垂直视场角 `fov`、近裁剪面 `near` 与远裁剪面 `far`，以及设置时的 `orthographic`。可选的 `bookmarks` 列出该场景保存的 3D 相机书签（`slot` 为 1–9，按槽位排序，每条包含与 `scenes[].camera3D` 结构相同的 `camera3D`）。可选的 `snap` 保存该项目的编辑器吸附偏好（`grid`、`gridSize`、`pixel`、`rotation`、`rotationStepDeg`、`scale`、`scaleStep`、`vertex`、`showGrid`），各项均为默认值时省略。同一场景列出两次、重复或越界的书签槽位、项目外的路径、负数的吸附步长和非有限的数值都会被拒绝；无法解析的文件会被重新写出，而 `version` 更高的文件保持原样。含有非有限数值的相机会以默认相机保存。

```yaml
version: 1
scenes:
  - path: levels/courtyard.scene.yaml
    camera3D:
      target: [12, 0, -40]
      yaw: 0.61
      pitch: 0.49
      distance: 320
      fov: 1.0471976
      near: 0.5
      far: 10000
      orthographic: true
```

<!-- format: editor#recent -->
### 编辑器最近打开的项目

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 用户配置目录中的 `recent-projects.yaml`（`<UserConfigDir>/nsgo-game/recent-projects.yaml`，位于任何项目之外） | `version: 1` | `editor.ParseRecentProjects`、`editor.EncodeRecentProjects` | [编辑器与场景格式](editor.md#开始界面922) |

```yaml
version: 1
projects:
  - name: Dungeon Run
    path: /Users/alex/games/dungeon-run
    lastOpened: "2026-11-25T05:00:00Z"
  - name: Kart Test
    path: /Users/alex/games/kart-test
    lastOpened: "2026-11-24T12:30:00Z"
```

<!-- format: editor#agent-thread -->
### 编辑器智能体线程

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `.nsgo/threads/<id>.yaml`（`editor.AgentThreadsDir`，由 `.nsgo/.gitignore` 忽略） | `version: 1` | `editor.ParseAgentThreadYAML`、`editor.EncodeAgentThreadYAML` | [编辑器](editor.md#按工作线与场景分组的智能体线程1019)；Schema 为 `https://nsgo.games/schemas/agent-thread.v1.json` |

每条工作线对应一个严格版本化的 YAML 文件，记录 `id`、`title`（由首条请求自动命名）、`scenePath`（为空表示“项目 · 无场景”线程）、`sessionId`（便于后续请求延续同一外部智能体会话）、RFC3339 时间戳以及按时间顺序排列的 `requests`（包含 `steps`、审查结果 `outcome`（`pending`、`kept`、`reverted`）、修改计数、受影响的 `objects` 与 `historyStep` 引用）。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/agent-thread.v1.json
version: 1
id: door-lever-pulls
title: Door opens after two lever pulls
scenePath: scenes/level_01.scene.yaml
sessionId: sess_claude_01
createdAt: "2026-11-26T13:40:00Z"
updatedAt: "2026-11-26T14:18:00Z"
requests:
  - id: req-001
    title: Door opens after two lever pulls
    prompt: Keep the door shut until the lever is pulled twice, then let it open.
    createdAt: "2026-11-26T13:40:00Z"
    updatedAt: "2026-11-26T13:41:00Z"
    outcome: kept
    changesTotal: 3
    changesKept: 3
    files:
      - prefabs/door.prefab.yaml
      - scenes/level_01.scene.yaml
    objects:
      - Door
      - lever_01
    detail: Door.locked, Door.opens_after_pulls, lever_01.pulls
    historyStep: 'Agent: Door opens after two lever pulls'
    historyIndex: 1
    steps:
      - id: step-001
        label: Read level_01.scene.yaml and door.prefab.yaml
        status: done
```

<!-- format: editor#checkpoint -->
### 编辑器回合检查点

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `.nsgo/checkpoints/<id>/manifest.yaml`（`editor.CheckpointsDir`、`editor.CheckpointManifestFile`），写入前的原始文件内容按原样保存在 `.nsgo/checkpoints/<id>/files/<path>` 下并由 Git 忽略 | `version: 1` | `editor.ParseCheckpointManifest`、`editor.EncodeCheckpointManifest`、`Editor.BeginCheckpointTurn`、`Editor.RestoreCheckpoint` | [编辑器与场景格式](editor.md#持久化回合检查点1018) |

每个智能体回合、自主任务或自动化在首次写入任何项目文件之前都会记录其原始字节（场景、预制体、数据表、`game.yaml`、Go 代码与二进制媒体一视同仁）。`files` 按相对项目根目录的斜杠路径 `path` 排序。当 `existed` 为 `true` 时，`size` 与 `sha256` 描述保存在 `files/<path>` 下的原始字节，非默认权限通过 4 位八进制 `mode` 记录；当 `existed` 为 `false` 时，恢复操作会删除该回合新建的文件。容量上限（`Editor.CheckpointMaxBytes`，默认 128 MiB）会自动清理最旧的已完成检查点。

```yaml
version: 1
id: 20261126T144100Z-0001
createdAt: "2026-11-26T14:41:00Z"
who: agent
kind: turn
title: Coin spin, bob and sparkle
detail: 2 files
files:
  - path: fx/sparkle.particles.yaml
    existed: false
  - path: prefabs/coin.prefab.yaml
    existed: true
    size: 142
    sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
  - path: scenes/level_01.scene.yaml
    existed: true
    size: 512
    sha256: fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210
```

<!-- format: editor#layout -->
### 编辑器面板布局

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 用户配置目录中的 `layout.yaml`（`<UserConfigDir>/nsgo-game/layout.yaml`，位于任何项目之外） | `version: 1` | `editor.ParseLayout`、`editor.EncodeLayout`、`Editor.SetLayoutPath` | [编辑器与场景格式](editor.md#可停靠面板与布局919) |

按用户跨会话保存编辑器可停靠面板的排布：`center`（包含 `viewport` 及停靠在其旁的面板的标签组或分割树）、可选的 `left`、`right` 与 `bottom` 停靠区（各自包含以点为单位的 `size`、可选的 `closed` 以及 `root`），以及可选的已排序 `hidden` 面板键列表。每个节点要么是标签组（`panels` 与可选的当前标签索引 `active`），要么是分割节点（`axis` 为 `"horizontal"` 或 `"vertical"`、可选的 `sizes` 点数数组与 `children`）。内置面板键包括 `viewport`、`scene_tree`、`layers`、`assets`、`files`、`library`、`inspector`、`problems`、`output`、`profiler`、`animation`、`search`、`states`、`tileset`、`terrain`、`rig`、`particles`、`material`、`environment`、`datatable`、`navmesh` 与 `localization`；插件面板键使用 `plugin:<plugin>:<id>`。未知字段、重复键、重复面板条目与不支持的版本均会被拒绝；启动恢复时不再存在的面板会被自动丢弃。

```yaml
version: 1
center:
  panels:
    - viewport
left:
  size: 444
  root:
    axis: horizontal
    sizes: [220, 224]
    children:
      - axis: vertical
        sizes: [0, 200]
        children:
          - panels:
              - scene_tree
          - panels:
              - layers
      - axis: vertical
        children:
          - panels:
              - assets
          - panels:
              - files
              - inspector
            active: 1
bottom:
  size: 164
  root:
    panels:
      - problems
      - output
hidden:
  - layers
```

<!-- format: editor/diaglog -->
### 编辑器诊断清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| “帮助 → 导出诊断”保存的 zip 中的 `manifest.yaml`（`diaglog.ManifestName`） | `version: 1` | `diaglog.ParseManifest`、`diaglog.EncodeManifest`、`diaglog.Export` | [编辑器](editor.md#编辑器诊断) |

`editorVersion`、`goVersion` 与 `nsgoVersion` 是构建编辑器时的版本，构建未记录时省略；`os` 与 `arch` 是它的 `GOOS` 与 `GOARCH`；`projectVersion` 是已打开项目 `game.yaml` 的 `version`，未打开项目时省略。`entries` 按 `name` 排序列出 zip 中的每个日志文件，`size` 是脱敏后的字节数。未知字段、第二个 YAML 文档以及 1 以外的版本都会被拒绝。

```yaml
version: 1
editorVersion: v0.3.0
goVersion: go1.27.3
nsgoVersion: v0.3.4
os: darwin
arch: arm64
projectVersion: 1
entries:
  - name: agent.log
    size: 2048
  - name: editor.log
    size: 512
```

<!-- format: editor/editorcmd -->
### 构建信息

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 编辑器命令的 `-build-hook before\|after -build-info <file.json>` 读取的 JSON 文件；`go tool game release` 为每个预设把它写到一个临时文件 | `version: 1` | `editorcmd.ParseBuildInfo`、`editorcmd.MarshalBuildInfo` | [编辑器](editor.md#构建钩子1281) |

`projectDir` 和 `outputDir` 是运行钩子的机器上的绝对目录；`platform` 是预设的平台，一次构建多个平台时为空；`targets` 列出它的 `nsgo build` 目标；`channel` 是发布渠道，`dryRun` 表示试运行；`platform`、`channel` 和 `dryRun` 为空或 false 时省略。`MarshalBuildInfo` 按上述顺序写出字段，用两个空格缩进，以换行结尾。未知字段、多余的数据、1 以外的版本，以及缺少或不是绝对路径的 `projectDir`、`outputDir` 都会被拒绝。

```json
{
  "version": 1,
  "projectDir": "/games/cave",
  "platform": "ios",
  "targets": [
    "ios"
  ],
  "outputDir": "/games/cave/dist",
  "channel": "store",
  "dryRun": true
}
```

<!-- format: editor/agentdir -->
### 智能体缓存

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 编辑器保存的本机编程智能体缓存 | `version: 1` | `agentdir.DecodeCache`、`agentdir.EncodeCache` | [编辑器](editor.md) |

`agents` 列出 `agentdir.Probe` 找到的每个智能体程序：`name` 与 `path`、它输出的 `version`、登录状态（`signed_in`、`signed_out` 或 `unknown`）、它提供的 `models` 及其推理强度，以及检查时间 `checked`。未知字段、第二个 YAML 文档、1 以外的版本、其他登录状态，以及不是 1 到 128 个字母、数字与 `. _ : / @ + -`、或以 `-` 开头的模型 ID 或推理强度都会被拒绝，`EncodeCache` 与 `DecodeCache` 都是如此；`EncodeCache` 按 `name` 排序列出智能体。

```yaml
version: 1
agents:
  - name: claude
    path: /usr/local/bin/claude
    version: 2.1.0 (Claude Code)
    signIn: signed_in
    models:
      - id: opus
        label: Opus
        effort:
          - low
          - medium
          - high
    checked: 2026-11-29T10:00:00Z
  - name: codex
    path: /usr/local/bin/codex
    signIn: unknown
    checked: 2026-11-29T10:00:01Z
```

<!-- format: tooling/genjob -->
### 资源生成任务

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `.game/generated/<request-id>/job.yaml` | `version: 2`（`genjob.CurrentVersion`）；仍可读取版本 1（`genjob.Version`） | `genjob.Parse`、`genjob.Encode` | [编辑器](editor.md) |

一次已接受的生成请求的记录：`requestId`、处理它的 `generator` 与 `tool`、资源种类 `kind` 与目标路径 `target`、按名称排序的规范化 `parameters`、输入指纹 `fingerprint`、生命周期状态 `state`（`queued`、`running`、`completed`、`cancelled` 或 `failed`）与 `phase`，以及保存在其旁边、按 `file` 排序的 `candidates`，每项带有媒体类型、大小和 SHA-256。版本 2 在 `files` 下按 `file` 排序记录候选的次要输出：每项保存在 `job.yaml` 旁边，并记录 Pick 时写入的干净项目相对路径 `path`（法线或粗糙度贴图、`.material.yaml`、精灵图集 JSON 或 `.tileset.yaml` 草稿）以及媒体类型、大小和 SHA-256；带 `files` 的版本 1 记录会被拒绝。未知或重复字段、第二个 YAML 文档以及 1 和 2 以外的版本都会被拒绝。

```yaml
version: 2
requestId: req_123
generator: tex-gen
tool: generate
kind: textures
target: art/stone.png
parameters:
  count: "1"
  prompt: mossy stone
fingerprint: 3f79bb7b435b05321651daefd374cdc681dc06faa65e374e38337b88ca046dea
state: completed
phase: downloaded
candidates:
  - file: candidate-a.png
    mediaType: image/png
    bytes: 10240
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
    files:
      - file: candidate-a-1.png
        path: art/stone_normal.png
        mediaType: image/png
        bytes: 8192
        sha256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
      - file: candidate-a-2.yaml
        path: art/stone.material.yaml
        mediaType: application/yaml
        bytes: 120
        sha256: 2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae
```

<!-- format: tooling/assetbuild -->
### 资源构建缓存

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `.game/assets-cache.yaml`，或 `game.yaml` 中 `assets.cache` 指定的路径 | `version: 1` | `game assets` | [命令行](cli.md#assets) |

```yaml
version: 1
targets:
  - target: atlas:ui
    key: 3f79bb7b435b05321651daefd374cdc681dc06faa65e374e38337b88ca046dea
    outputs:
      - path: assets/atlases/ui.json
        sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
      - path: assets/atlases/ui.png
        sha256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
```

<!-- format: tooling/bench -->
### 基准测试基线

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `benchmarks/baseline.yaml`，由 `game bench -update` 写出 | `version: 1` | `bench.Decode`、`bench.Baseline.Encode` | [命令行](cli.md) |

```yaml
version: 1
note: Update with go tool game bench -update.
cpu: AMD EPYC 9R45 96-Core Processor
max_regression_pct: {ns_per_op: 25, bytes_per_op: 30, allocs_per_op: 12.5}
benchmarks:
  BenchmarkBatchDraw1000: {ns_per_op: 3500000, bytes_per_op: 80128, allocs_per_op: 1000}
  BenchmarkRaycast: {ns_per_op: 420.5, bytes_per_op: 0, allocs_per_op: 0}
```

<!-- format: online/achievements#progress -->
### 成就进度

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `core.Storage` 中的一个键，由 `achievements.Tracker.Persist` 维护 | `version: 1` | `achievements.ParseProgress`、`achievements.EncodeProgress` | [achievements](achievements.md) |

```yaml
version: 1
achievements:
  - id: first-match
    steps: 1
  - id: gem-collector
    steps: 120
    reported:
      gameCenter: 120
      playGames: 100
```

<!-- format: rhythm#calibrations -->
### 延迟校准

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `core.Storage` 中的一个键，由 `rhythm.OffsetStore` 维护 | `version: 1` | `rhythm.ParseCalibrations`、`rhythm.EncodeCalibrations` | [rhythm](rhythm.md) |

```yaml
version: 1
devices:
  android/Google Pixel 8:
    audioMs: 41.25
    videoMs: -3
```

<!-- format: replay -->
### 输入录制

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.replay.yaml`，由 `replay.Recorder` 写出 | `version: 2` | `replay.Decode`、`replay.Recording.Encode` | [replay](replay.md) |

```yaml
version: 2
seed: 99537266
rate: 60
actions: [left, right, jump]
axes: [move_x]
total_steps: 140
steps:
  - {step: 6, press: [right], axes: {move_x: 1}}
  - {step: 85, press: [jump]}
  - {step: 95, release: [jump]}
  - {step: 130, release: [right], axes: {move_x: 0}}
```

<!-- format: vehicle3d#ghost -->
### 幽灵圈

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.ghost.yaml`，由 `vehicle3d.GhostRecorder` 的录制结果写出 | `version: 1` | `vehicle3d.ParseGhost`、`vehicle3d.EncodeGhost` | [vehicle3d](vehicle3d.md) |

```yaml
version: 1
name: reference lap
rate: 60
interval: 2
lapSteps: 2
frames:
  - p: [0, 0.5, 0]
    r: [0, 0, 0, 1]
  - p: [0, 0.5, 1.25]
    r: [0, 0.0499792, 0, 0.99875]
```

<!-- format: undo -->
### 撤销日志

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏存放它的任何地方，如存档槽；其中的操作是游戏自己的操作类型 | `version: 2`（可读取 1） | `undo.DecodeLog`、`undo.EncodeLog` | [undo](undo.md) |

```yaml
version: 2
applied: 2
forgotten: 0
moves:
  - dir: right
  - dir: down
  - dir: down
```

<!-- format: statedump -->
### 状态转储

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.state.yaml`，由 `statedump.WriteFile` 写出 | `version: 1` | `statedump.Parse`、`statedump.Encode` | [statedump](statedump.md) |

```yaml
version: 1
seed: 42
rate: 60
steps: 90
scene:
  depth: 1
  current: level
values:
  score: 40
entities:
  - index: 0
    generation: 1
    components:
      - type: pos
        data:
          x: 4
          y: 12
```

<!-- format: tooling/playtest -->
### 试玩配置

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `playtest.yaml`，由 `go tool game playtest` 与 `game_playtest` 读取 | `version: 1` | `playtest.ParseConfig`、`playtest.EncodeConfig` | [playtest](playtest.md) |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/playtest.v1.json
version: 1
scope:
  project: dungeon-run
  scene: level_01
  template: platformer2d
runs:
  count: 20
  seedStart: 1
  rate: 60
  speed: 1
  maxDuration: 1m30s
bot:
  profile: platformer-runner
  reactionMin: 120ms
  reactionMax: 220ms
metrics:
  - name: finished
    label: Finished
    measure:
      kind: outcome
      key: finished
      aggregate: count
    goal:
      summary: most first-timers clear floor 1
      source: brief.yaml
      min: 16
  - name: deaths
    label: Deaths
    measure:
      kind: event
      key: death
      aggregate: sum
      heatMap: true
```

<!-- format: tooling/playtest#report -->
### 试玩报告

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `playtest.report.yaml`，由 `go tool game playtest` 与 `playtest.SaveReportFile` 写出 | `version: 1` | `playtest.ParseReport`、`playtest.EncodeReport` | [playtest](playtest.md) |

```yaml
version: 1
scope:
  project: dungeon-run
  scene: level_01
bot:
  profile: platformer-runner
  reactionMin: 120ms
  reactionMax: 220ms
rate: 60
speed: 1
seedCount: 1
passed: false
metrics:
  - name: finished
    label: Finished
    aggregate: count
    value: 0
    goal:
      summary: most first-timers clear floor 1
      source: brief.yaml
      min: 1
    status: missed
heatMaps:
  - metric: deaths
    event: death
    points:
      - seed: 1
        step: 140
        x: 300
        "y": 144
        tag: slime_pit
runs:
  - index: 1
    seed: 1
    outcome: failed
    reason: out of lives
    steps: 140
    durationSeconds: 2.3333333333333335
    recording: recordings/run_001_seed_1.replay.yaml
    events:
      - kind: death
        step: 140
        timeSeconds: 2.3333333333333335
        x: 300
        "y": 144
        tag: slime_pit
```

<!-- format: tilemap#chunk -->
### 瓦片地图分块

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `chunk_<x>_<y>.yaml`（或 `.json`），由 `tilemap.DirChunkStore` 及 `tilemap.EncodeChunkYAML` / `EncodeChunkJSON` 写出 | `version: 1` | `tilemap.DecodeChunkYAML`、`tilemap.EncodeChunkYAML`、`tilemap.DecodeChunkJSON`、`tilemap.EncodeChunkJSON` | [tilemap](tilemap.md#稀疏分块图层与流式加载) |

```yaml
version: 1
x: -2
"y": 1
size: 4
runs:
  - 0*5
  - "1"
  - "2147483650"
  - 3*4
  - 0*5
```

<!-- format: tilemap#pattern -->
### 瓦片图样

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.pattern.yaml`，可复用的稀疏多格瓦片印章 | `version: 1` | `tilemap.DecodePatternYAML`、`tilemap.EncodePatternYAML` | [tilemap](tilemap.md#瓦片图样)；Schema 为 `https://nsgo.games/schemas/tilepattern.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/tilepattern.v1.json
version: 1
name: arch_door
width: 2
height: 2
cells:
  - x: 0
    "y": 0
    gid: 5
    flipH: true
    alt: 1
  - x: 1
    "y": 0
    gid: 5
  - x: 0
    "y": 1
    gid: 6
    flipD: true
```

## JSON 文件

这些格式是 JSON：大多由程序写给自己用，其余是与其他服务和工具交换的数据。各自的指南给出了它们的字段。

<!-- format: save -->
### 存档槽

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 目录中的 `<槽>.json` 和 `<槽>.json.bak`，或 `core.Storage` 中的一个键 | 外层封装的 `version`，即游戏自己的数据结构版本，由其迁移函数逐级升级 | `save.Store.Save`、`save.Store.Load` | [save](save.md) |

```json
{"version":2,"data":{"level":4,"coins":120,"name":"Ann"}}
```

`data` 存放游戏自己的值，即 `encoding/json` 写出的内容，例如一个包含 `quest.Snapshot` 和背包快照的结构体。

<!-- format: save#settings -->
### 玩家设置

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 存档后端中的 `settings` 槽（如 `settings.json`）或 `core.Storage` 中的一个键，与存档槽分开 | 外层封装的 `version`，由设置存储的迁移函数逐级升级 | `save.SettingsStore` | `save.Settings`：`audio`、`bindings`、`display`、`locale`、`accessibility` 和 `custom`，或游戏自己的类型 |

```json
{"version":1,"data":{"audio":{"master":1,"groups":{"music":1,"sfx":1,"ui":1},"muted":false},"bindings":{"jump":["Space"]},"display":{"fullscreen":false,"display_index":0,"scale_mode":"fit","integer_scale":false,"frame_cap":0,"vsync":true,"auto_drop_low_power":true,"quality":"auto"},"locale":"en","accessibility":{"captions":false,"caption_scale":1,"color_blind_mode":"none","reduce_motion":false,"high_contrast":false,"screen_shake":1,"game_speed":1}}}
```

<!-- format: worldmap#state -->
### 世界地图探索状态

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 存档槽内 | `version: 1` | `worldmap.State` 的 JSON 形式 | [worldmap](worldmap.md) |

```json
{"version":1,"current":"hall","visited":["cave","hall"],"revealed":["crypt"],"markers":[{"id":"m1","kind":"pin","room":"hall","x":12,"y":4,"label":"Key"}]}
```

<!-- format: quest#snapshot -->
### 任务进度

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 存档槽内，JSON 或 YAML 形式 | `version: 1` | `quest.Log.Snapshot`、`quest.Log.Restore`、`quest.Log.RestoreContent` | [quest](quest.md) |

```json
{"version":1,"quests":[{"id":"find-key","state":"active","progress":{"rats":3}},{"id":"intro","state":"completed"}]}
```

`state` 为 `active`、`completed`、`failed` 或 `abandoned`；尚未开始的任务不写出，没有进度的目标也不写出。

<!-- format: progression#progress -->
### 关卡进度存档

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `save.Store` 存档槽内，JSON 形式 | `version: 1` | `progression.SaveProgress`、`progression.LoadProgress`、`progression.Progress` | [progression](progression.md) |

```json
{"version":1,"levels":{"meadow-1":{"stars":3,"value":3,"direction":"lower"},"meadow-2":{"stars":2,"value":1450}}}
```

<!-- format: fog -->
### 战争迷雾

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 存档槽内 | `version: 2`（兼容读取 `version: 1`） | `fog.Fog` 的 JSON 形式 | [fog](fog.md) |

```json
{"version":2,"width":3,"height":2,"tileWidth":8,"tileHeight":8,"opaque":[".#.","..."],"elevation":[[0,2,0],[0,0,0]],"nextSource":2,"sources":[{"id":1,"team":2,"col":2,"row":1,"radius":1,"angle":0.5,"spread":1.57,"elevation":1},{"id":2,"team":1,"col":0,"row":0,"radius":0}],"teams":[{"team":1,"explored":["#..","..."]},{"team":2,"explored":[".##",".##"]}]}
```

<!-- format: entities -->
### 世界快照

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 存档槽内；只包含用 `RegisterCodec` 注册过的组件 | 无 | `entities.World.Snapshot`、`entities.World.Restore` | [entities](entities.md) |

```json
{"entities":[{"index":0,"generation":1,"components":[{"type":"health","data":{"hp":10}},{"type":"position","data":{"x":3,"y":4}}]},{"index":1,"generation":1,"components":[{"type":"position","data":{"x":-1,"y":0.5}}]}]}
```

`type` 是组件的编解码器用 `RegisterCodec` 注册时的名称，`data` 是 `encoding/json` 写出的组件。

<!-- format: input -->
### 输入绑定

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `core.Storage` 中的一个键 | `version: 1` | `input.Actions.Save`、`input.Actions.Load` | [input](input.md) |

```json
{"version":1,"actions":{"fire":[{"kind":"mouse_button","button":"left"}],"jump":[{"kind":"key","key":"space"},{"kind":"gamepad_button","button":"south"}]},"axes":{"move_x":{"negative":"left","positive":"right"}}}
```

<!-- format: tooling/gamedebug -->
### 控制台可调参数

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `core.Storage` 中的一个键，默认为 `gamedebug.console.tunables` | 无 | `gamedebug.Console.SaveTunables`、`gamedebug.Console.LoadTunables` | 以各参数名为键、参数值为值的对象 |

```json
{"cheat.god":false,"level.name":"cave_1","player.lives":3,"player.speed":1.5}
```

参数名是游戏用 `RegisterFloat`、`RegisterInt`、`RegisterBool` 和 `RegisterString` 注册的名称；`LoadTunables` 跳过没有注册的名称，拒绝超出范围或 JSON 类型不符的值，且只要拒绝其中一个值，就一个值也不应用。

<!-- format: tooling/gamedebug#vlog -->
### 可视化日志

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏或工具保存 `gamedebug.VLog` 的任意 `.jsonl` 文件 | 表头行的 `version: 1` | `gamedebug.VLog.WriteJSONL`、`gamedebug.ReadVLog` | [gamedebug](gamedebug.md#可视化日志) |

```json
{"format":"gamedebug.vlog","version":1}
{"type":"entry","step":120,"entity":"enemy-3","category":"ai","level":"warn","message":"path blocked, repathing"}
{"type":"entry","step":120,"entity":"enemy-3","category":"stats","level":"info","fields":[{"name":"health","value":"40"}]}
{"type":"shape","step":120,"entity":"enemy-3","kind":"path","points":[[0,0,0],[4,0,2],[6,0,8]]}
```

第一行是表头；随后按记录顺序列出所有条目，再列出所有形状。`step` 是记录产生时的固定步，`level` 为 `info`、`warn` 或 `error`，条目带有 `message`、分类快照的 `fields`，或两者都有；形状带有世界空间中的 `points`（`[x, y, z]`）以及可选的 `category`、`radius`、`text` 和 `color` 字段。`ReadVLog` 拒绝缺少或无法识别的表头、未知的 `type` 或 `level`，以及未知字段。

<!-- format: tooling/gamedebug#movie -->
### 影片清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 由 `gamedebug.RecordMovie` 或 `gamedebug.StartMovie` 写在 `frame-000001.png`（及可选 `audio.wav`）旁的 `movie.yaml` | `version: 1` | `gamedebug.ParseMovieManifest`、`gamedebug.LoadMovieManifest`、`gamedebug.EncodeMovieManifest` | [gamedebug](gamedebug.md#确定性影片帧) |

```yaml
version: 1
fps: 30
rate: 60
frames: 120
steps: 240
size:
  width: 640
  height: 360
seed: 42
replay: replays/boss.replay.yaml
audio: audio.wav
audioSampleRate: 48000
audioChannels: 2
```

`fps` 必须整除 `rate`，`steps` 必须等于 `frames * (rate / fps)`，且 `frames > 0` 时 `size` 必须为正像素尺寸。`audio` 为 `"video-only"`（不写 `audioSampleRate` 和 `audioChannels`）或 `"audio.wav"`（要求正数的 `audioSampleRate` 和 `audioChannels`）。`ParseMovieManifest` 拒绝未知字段、尾随文档以及不支持的版本。

<!-- format: tooling/devstate -->
### 开发会话快照

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 一个文件或 `core.Storage` 中的一个键，游戏重新构建后从中恢复状态 | 状态 Go 类型的哈希，类型变化时跳过恢复 | `devstate.Store.Save`、`devstate.Store.LoadSnapshot` | `devstate.SessionSnapshot` |

```json
{"scene_id":"level-1","schema_hash":"90b889efbda2b1fbe5fd7122b8919ac57b14cef258a4a60664a39e4ee3caee5b","loop_tick":1200,"loop_elapsed":20000000000,"payload":"eyJsZXZlbCI6Mn0=","saved_at":"2026-11-24T09:15:02Z"}
```

`payload` 是 `encoding/json` 写出的游戏状态，以 base64 编码；`loop_elapsed` 的单位是纳秒。

<!-- format: sessionstats -->
### 试玩事件日志

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 传给 `sessionstats.CreateEventLog` 的目录下的 `<session>.jsonl`，或传给 `sessionstats.NewEventLog` 的任意 writer | 每行 `v: 1` | `sessionstats.EventLog`、`sessionstats.DecodeEvent`、`sessionstats.ReadEvents` | [sessionstats](sessionstats.md#事件日志) |

```json
{"v":1,"t":0.5,"session":"playtest-1","type":"position","x":1,"y":0,"z":-2}
{"v":1,"t":12.25,"session":"playtest-1","type":"death","x":4.5,"y":0,"z":-7,"fields":{"cause":"spikes","lives":2}}
```

`t` 是日志开始以来的游戏时间（秒），`x`、`y`、`z` 是世界坐标，`fields` 存放游戏自己的数据，为空时省略。`ReadEvents` 拒绝未知键、除 `fields` 外缺失的键以及其他版本。

<!-- format: online/liveops -->
### 云存档载荷

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 平台云存储中的 `<前缀><槽>.json`，如 `save.main.json` | `version: 1` | `liveops.EncodeCloudSave`、`liveops.DecodeCloudSave` | [liveops](liveops.md) |

```json
{
  "format": "nsgo-cloud-save",
  "version": 1,
  "revision": 3,
  "hash": "sha256:b30e459ab9ad862b330d89d42e3422a3e3193071345b1de6b9e4038b27f2ee01",
  "modified": "2026-11-24T09:15:02Z",
  "device": "phone-1",
  "data": "{\"version\":2,\"data\":{\"level\":4}}"
}
```

`hash` 是存档字节的 SHA-256；存档字节是 UTF-8 时以文本存放在 `data` 中，否则以 base64 存放在 `data_base64` 中。

<!-- format: online/liveops#sync -->
### 云同步状态

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `core.Storage` 中每个槽一个键 `<StateKey>.<槽>`，如 `liveops.cloudsync.main` | `version: 1` | `liveops.CloudSyncer`，仅供其自身使用 | [liveops](liveops.md) |

```json
{"version":1,"revision":3,"hash":"sha256:b30e459ab9ad862b330d89d42e3422a3e3193071345b1de6b9e4038b27f2ee01","local_modified":"2026-11-24T09:15:02Z","local_hash":"sha256:b30e459ab9ad862b330d89d42e3422a3e3193071345b1de6b9e4038b27f2ee01"}
```

它记录上次同步后两端共有的云端修订号和内容哈希，以及本设备上次写入本地副本的时间。

<!-- format: online/liveops#review -->
### 商店评分提示状态

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `core.Storage` 中的一个键 `StorageKey`（默认 `liveops.review_prompt`） | `version: 1` | `liveops.ReviewPrompt`，仅供其自身使用 | [liveops](liveops.md#商店评分提示) |

```json
{"version":1,"appVersion":"1.2.0","firstLaunch":"2026-03-01T10:00:00Z","sessions":4,"positiveMoments":3,"lastPromptedAt":"2026-03-05T14:30:00Z","lastPromptedVersion":"1.2.0"}
```

它记录当前应用版本、首次启动时间、累计会话次数、当前版本的正向时刻数，以及上次请求商店评分的时间与版本。遇到任何未知字段、非法时间戳或不支持的版本号时一律默认关闭且不覆写该键。

<!-- format: online/liveops#consent -->
### 隐私同意记录

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `core.Storage` 中的一个键 `Key`（默认 `liveops.consent`） | `version: 1` | `liveops.Consent`，仅供其自身使用 | [liveops](liveops.md#隐私与同意1647) |

```json
{"version":1,"records":{"analytics":{"choice":"denied","at":"2026-11-30T10:00:00Z","policy":"2026-11","source":"prompt"},"crash":{"choice":"granted","at":"2026-11-30T10:00:00Z","policy":"2026-11","source":"prompt"}}}
```

它记录每个已声明用途的选择（`"unknown"`、`"granted"` 或 `"denied"`）、UTC 时间戳、隐私政策版本和来源（`"prompt"`、`"settings"`、`"default"`、`"gpc"` 或 `"migration"`）。遇到任何未知字段、尾随数据、无法识别的选择或不支持的版本号时，所有模式下都会安全关闭且不覆写该键，直到玩家重新保存有效选择。

<!-- format: online/liveops#age-gate -->
### 年龄门记录

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `core.Storage` 中的一个键 `Key`（默认 `age_gate`） | `version: 1` | `liveops.AgeGate`，仅供其自身使用 | [liveops](liveops.md#年龄门与儿童模式) |

```json
{"version":1,"band":"under13","asked_at":"2026-11-30T10:00:00Z"}
```

它只记录玩家申报的年龄段（`"under13"`、`"13to15"`、`"16to17"` 或 `"adult"`）与回答时的 UTC RFC 3339 时间戳，绝不保存出生日期。遇到任何未知字段、尾随数据、无法识别的年龄段、零值时间戳或不支持的版本号时，一律安全关闭为儿童模式且不覆写该键。

<!-- format: online/liveops#batch-state -->
### 分析批量队列状态

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `BatchOptions.Path` 旁的 `<queue>.state.json` | `version: 1` | `liveops.BatchProvider` | [liveops](liveops.md#统计分析) |

```json
{"version":1,"install":"0123456789abcdef0123456789abcdef","seq":42,"session":"fedcba9876543210fedcba9876543210","last_active":"2026-12-01T10:00:00Z"}
```

它保存随机安装 ID、单调序号、当前会话 ID 以及最后活跃的 UTC 时间戳，确保应用重启后的离线重试依然幂等。调用 `Purge` 会同时删除队列文件与状态文件并轮换 `install`。

<!-- format: online/liveops#news-cache -->
### 公告源本地缓存

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `NewsOptions.CacheDir` 下的 `news-cache.json`（或 `core.Storage` 中的 `NewsOptions.StorageKey`） | `version: 1` | `liveops.News` | [liveops](liveops.md#新闻与公告) |

```json
{"version":1,"etag":"\"0123456789abcdef0123456789abcdef\"","posts":[{"id":"patch-1-2","title":{"en":"Patch 1.2 is live"},"body":{"en":"Balance changes and a new arena."}}],"readIds":["patch-1-2"]}
```

它保存 `GET /v1/news` 上次返回的 `ETag`、用于离线启动展示的缓存公告列表，以及玩家已标记为已读的公告 ID 排序列表。

<!-- format: online/liveops#remoteconfig-cache -->
### 远程配置客户端缓存

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `RemoteConfigOptions.CachePath`（或 `core.Storage` 键 `liveops.remoteconfig.cache`） | `version: 1` | `liveops.RemoteConfig` | [liveops](liveops.md#签名远程配置与-ab-实验) |

```json
{"version":1,"etag":"\"0123456789abcdef0123456789abcdef\"","serial":1,"mode":"document","document":"version: 1\nserial: 1\n"}
```

它保存上次验签通过的 `remoteconfig.yaml`（或在 `server` 模式下保存已签名的 `GET /v1/config` 响应）、HTTP `ETag` 与 `serial`，用于离线回退与防回滚保护。`NewRemoteConfig` 启动时会重新校验 Ed25519 签名；若缓存被篡改或损坏，则安全关闭并回退到内嵌默认值。
<!-- format: online/liveops/analytics#events -->
### 分析收集器按日日志

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `analytics.FileSinkOptions.Dir` 下的 `<yyyy-mm-dd>.jsonl`，按 UTC 日期分文件 | 每行 `v: 1` | `analytics.FileSink`、`analytics.EncodeRecord`、`analytics.DecodeRecord`、`analytics.ReadDay` | [liveops](liveops.md#统计分析) |

```json
{"v":1,"received_at":"2026-12-01T10:00:02.100Z","time":"2026-12-01T10:00:00.000Z","name":"level_complete","account":"acct-7","source":"client","install":"0123456789abcdef0123456789abcdef","session":"fedcba9876543210fedcba9876543210","seq":1,"app_version":"1.2.0","platform":"ios","locale":"en-US","properties":{"level":3,"won":true}}
```

每行记录一条已去重的事件（时间戳为 UTC RFC 3339 毫秒格式），可直接导入任意数据仓库。`FileSink` 同时在同一目录维护 `profiles.json`，记录每个账号的首次/末次活跃时间与自定义标量属性。

<!-- format: online/leaderboard/selfhost#admin -->
### 排行榜运维状态

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `leaderboardd -data` 目录中的 `<目录>/_admin.yaml` | `version: 1` | `selfhost.ParseAdminState`、`selfhost.AdminState.Marshal`、`selfhost.FileStore` | [leaderboard/selfhost](leaderboard-selfhost.md#运维路由) |

```yaml
version: 1
hidden:
  - board: weekly-sprint
    account: acct-9
    until: 2026-12-07T00:00:00Z
    reason: under review
    by: op:ada
    at: 2026-11-30T10:00:00Z
resets:
  - board: weekly-sprint
    at: 2026-11-25T10:00:00Z
```

`hidden` 列出运维人员隐藏的账号，每个榜单和账号最多一项，按榜单和账号排序：`until` 是隐藏结束的时间，一直隐藏到被取消时省略；`reason`（最多 256 字节）和 `by`（运维人员）只供运维查看；`at` 是开始隐藏的时间。`resets` 列出每日、每周和每月榜的手动重置，按榜单和时间排序，每个 `at` 精确到秒；重置开始的周期 ID 形如 `20261125T100000Z`。时间以 UTC 写出。SQL 存储把同样的内容保存在 `leaderboard_hidden` 和 `leaderboard_resets` 表中。

<!-- format: online/leaderboard/selfhost#records -->
### 排行榜记录

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `<目录>/<榜单>/<周期>.jsonl`，每个新的最好成绩一行 | 无 | `selfhost.FileStore` | [leaderboard/selfhost](leaderboard-selfhost.md) |

```json
{"account":"3f9a...","score":4200,"achieved":"2026-11-24T09:15:02.5Z"}
```

<!-- format: online/netplay -->
### 抓包日志

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `*.capture.jsonl` / `*.jsonl`，每次捕获的 `Send` 或 `Recv` 占一行 JSON 对象 | `version: 1` | `netplay.NewCaptureTransport`、`netplay.ReadCapture`、`netplay.ParseCaptureRecord`、`netplay.EncodeCaptureRecord` | [netplay](netplay.md#抓包与协议检查) |

```json
{"version":1,"t":16000000,"dir":"send","peer":2,"ch":1,"seq":1,"payload":"IwEAAAAB"}
```

每行记录一个明文传输层数据包（自开始抓包起经过的纳秒数 `t`、方向 `dir` 为 `"send"` 或 `"recv"`、对端 `peer`、通道 `ch`、序号 `seq` 以及 Base64 编码的 `payload`），供 `game net decode` 与 `game net stats` 离线解析。抓包文件包含玩家输入与游戏状态。

<!-- format: online/netplay#layout -->
### 实体布局

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 描述游戏中需要复制的实体类型的 `.layout.yaml` 文件 | `version: 1`（`netplay.LayoutVersion`） | `netplay.ParseLayoutYAML`、`netplay.EncodeLayoutYAML` | [netplay](netplay.md#复制实体布局文件) |

每个布局都有唯一的非零 `kind` 和 `name`，并至少包含一个字段。字段有唯一的 `name` 和线上类型 `type`，还可以设置 `quant`（在 `min` 到 `max` 之间用 1 到 32 位的 `bits` 量化）、`sync`（`always`、`on_change`、`spawn` 或 `never`）、`interpolate`（`none`、`linear`、`slerp`、`angle`、`step` 或 `hermite`）、发送它的快照间隔 `every`，以及字段所有权 `owner`（默认为 `server`，设为 `client` 时允许由客户端所有实体更新该字段）。未知字段、第二个 YAML 文档以及 1 以外的版本都会被拒绝。

```yaml
version: 1
layouts:
  - kind: 1
    name: soldier
    fields:
      - name: position
        type: vec2
        quant:
          min: -1024
          max: 1024
          bits: 16
        sync: always
        interpolate: linear
      - name: health
        type: u8
        sync: on_change
        every: 2
```

<!-- format: online/netplay#replication -->
### 世界复制配置

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 声明可生成预制体种类、可选生成上限和同步组件的 `net/replication.yaml` | `version: 1`（`netplay.ReplicationConfigVersion`） | `netplay.ParseReplicationYAML`、`netplay.EncodeReplicationYAML` | [netplay](netplay.md#实体世界复制worldsync)；schema `https://nsgo.games/schemas/replication.v1.json` |

`prefabs` 将唯一的非零线上传输 `kind` 编号映射到预制体名称（`worldsync.PrefabsFromDocument` 将其绑定到 `*entities.Prefab` 模板，并在每个快照中校验 64 位 `PrefabTableHash`）。`spawnLimit` 限制服务端同时存活的复制实体上限（`0` 表示不限制，负数会被拒绝）。`components` 列出要同步的组件名称及可选的 `sync`（`always`、`on_change`、`spawn` 或 `never`）、`interpolate`（`none`、`linear`、`slerp`、`angle`、`step` 或 `hermite`）、更新间隔 `every` 和所有权 `owner`（`server` 或 `client`）。未知字段、第二个 YAML 文档以及 1 以外的版本都会被拒绝；`EncodeReplicationYAML` 按 `kind` 升序写出 `prefabs` 并按 `name` 升序写出 `components`。

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/replication.v1.json
version: 1
spawnLimit: 128
prefabs:
  - kind: 1
    prefab: soldier
  - kind: 2
    prefab: crate
components:
  - name: aim
    sync: always
    owner: client
  - name: health
    sync: on_change
  - name: team
    sync: spawn
  - name: transform
    sync: always
    interpolate: linear
```

<!-- format: online/audit -->
### 审计日志

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `audit.Options.Dir` 目录下的 `<yyyy-mm-dd>.jsonl`，每个 UTC 日一个文件，只追加 | 每行的 `v: 1` | `audit.Open`、`audit.Writer.Log` | [gameserver](gameserver.md#审计日志) |

```json
{"v":1,"time":"2026-11-28T09:15:02.500Z","actor":"admin:ada","action":"peer.kick","subject":"peer:42","data":{"reason":"cheating"}}
```

`time` 为 UTC、带毫秒的 RFC 3339；`actor` 为账号 ID、`"system"` 或管理员令牌主体；`subject` 指出 `action` 作用的 peer、账号或排行榜/槽位；`data` 保存该动作的细节，为空时省略。

<!-- format: l10n#catalog -->
### 字符串表

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 每种语言一个 `.json` 文件，可以是扁平、嵌套或带 CLDR 复数形式的 | 无 | `l10n.Catalog.LoadJSON` | [l10n](l10n.md) |

```json
{
	"menu": {"play": "Play"},
	"hud": {"score": "Score: {score}"},
	"coins": {"zero": "No coins", "one": "{count} coin", "other": "{count} coins"}
}
```

JSON 字符串表与 YAML 字符串表使用相同的模板语法（普通与带样式占位符、可嵌套的内联 `plural`/`select` 分支以及 `{@key}` 键引用），并在加载时严格解析每条模板。

<!-- format: anim3d -->
### 片段事件

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 模型旁边的 JSON 旁注文件，或 glTF 动画的 `extras` | 旁注文件中为 `version: 2`（`anim3d.EventsSidecarVersion`；不含 `duration` 的版本 1 仍可读取），拒绝未知字段、重复键与负的时长 | `anim3d.LoadEventsSidecar`、`anim3d.MarshalEventsSidecar`、`anim3d.LoadEventsFromGLTFExtras` | [anim3d](anim3d.md)、[从 Blender 导入 3D 模型](3d-models-blender.md) |

```json
{
  "version": 2,
  "clips": {
    "attack": [
      {
        "time": 0.3,
        "duration": 0.2,
        "name": "hitbox"
      },
      {
        "time": 0.4,
        "name": "hit",
        "data": {
          "damage": 12
        }
      }
    ],
    "run": [
      {
        "time": 0.25,
        "name": "footstep",
        "payload": "left"
      },
      {
        "time": 0.75,
        "name": "footstep",
        "payload": "right"
      }
    ]
  }
}
```

<!-- format: anim3d#pair -->
### 配对片段

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 配对中每个 glTF 动画的 `extras.nsgo_pair` 对象 | 无；拒绝未知字段与重复键 | `anim3d.LoadPairsFromGLTFExtras`、`anim3d.ClipFromGLTF`；由 `anim3d.NewClipPair` 与 `anim3d.Library.Pair` 配对 | [anim3d](anim3d.md#双人配对动画) |

`role`（`a` 或 `b`）与 `partner`（另一个动画的名称）必填。`offset` 是第 0 帧时 B 的根相对 A 的根的变换，可写在任一动画上或两者都写（此时须在 1e-4 内一致）：`translation` 为三个数（默认为零），`rotation` 为 `[x, y, z, w]` 四元数（默认为单位旋转，加载时归一化，不能为零）。两个动画须互为 partner、角色相反，且长度相同（误差在一毫秒内）。

```json
{
  "animations": [
    {
      "name": "handshake_a",
      "extras": {
        "nsgo_pair": {
          "role": "a",
          "partner": "handshake_b",
          "offset": {
            "translation": [0, 0, -1.2],
            "rotation": [0, 1, 0, 0]
          }
        },
        "nsgo_events": [{"time": 0.6, "name": "grab"}]
      }
    },
    {
      "name": "handshake_b",
      "extras": {
        "nsgo_pair": {
          "role": "b",
          "partner": "handshake_a"
        },
        "nsgo_events": [{"time": 0.6, "name": "grab"}]
      }
    }
  ]
}
```

<!-- format: anim3d#bonemap -->
### 骨骼映射

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 模型旁边的 `.bonemap.yaml` 文件 | `type: boneMap`、`version: 1` | `anim3d.DecodeBoneMap`、`anim3d.EncodeBoneMap`、`anim3d.GuessBoneMap`、`anim3d.GuessProfileBoneMap`；`anim3d.Retarget` 与过场动画的 `sourceBoneMap` / `boneMap` 使用它 | [anim3d](anim3d.md) |

`profile` 为 `humanoid`（`anim3d.HumanoidBones`）、`quadruped`（`anim3d.QuadrupedBones`），或一个自定义名称，此时由 `roles` 列出每个角色及其 `parent`，父角色在前；第一个角色承载根运动。人形配置在躯干与四肢之外的角色（`UpperChest`、肩、脚趾、下颌、眼睛和每根手指的三节骨骼，见 `anim3d.HumanoidOptionalBones`）是可选的，`GuessBoneMap` 会在骨架有这些骨骼时映射它们，没有时也不报告为缺失。`bones` 把角色映射到模型的骨骼名，按角色排序；可选的 `chains` 把链名（`Tail`、`LeftWing`）映射到从根到梢的骨骼，重定向时无论骨骼数量多少都传给同名的链。未知字段、空名称、同一根骨骼在角色与链中出现两次、内置配置名下列出 `roles`、父角色列在子角色之后、自定义配置未列出的已映射角色，以及 `boneMap` 以外的类型或 1 以外的版本都会被拒绝。

```yaml
type: boneMap
version: 1
profile: humanoid
bones:
  Head: mixamorig:Head
  Hips: mixamorig:Hips
  LeftHand: mixamorig:LeftHand
  RightHand: mixamorig:RightHand
  Spine: mixamorig:Spine
```

```yaml
type: boneMap
version: 1
profile: bird
roles:
  - name: Body
  - name: Neck
    parent: Body
bones:
  Body: body
  Neck: neck
chains:
  LeftWing:
    - wing1.L
    - wing2.L
```

<!-- format: assets/remote -->
### DLC 包清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 游戏下载的 `.json` 文件，列出可以安装的包 | 无；每个包有自己的 `version` | `remote.ParsePackManifest` | [assets](assets.md) |

```json
{"packs": [{"id": "forest", "url": "https://cdn.example.com/forest.zip", "version": "1.0.0", "sha256": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"}]}
```

<!-- format: assets/remote#catalog -->
### 已签名的 DLC 目录

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 由 `game dlc build` 写出并由 `DLCManager.FetchCatalog` 拉取的 `catalog.json` | `version: 1` | `remote.ParseCatalog`、`remote.EncodeCatalog`、`remote.SignCatalog`、`remote.VerifyCatalog` | [assets](assets.md#可下载资源包dlc) |

`serial` 是用于回滚保护的严格递增正整数；`signature` 是对 `Catalog.CanonicalBytes()`（`version`、`serial` 以及按 `id` 排序的 `packs`，覆盖每个包的 `id`、`group`、`url`、`version`、`min_build`、`max_build`、`size`、小写 `sha256` 与可选 `deltas`）的十六进制或 base64 编码 Ed25519 签名。未知字段、重复键、尾部多余数据、为 0 的 `serial`、重复包 ID、重复的增量基线版本以及格式错误的哈希或签名都会被拒绝。

```json
{
  "version": 1,
  "serial": 1,
  "packs": [
    {
      "id": "forest",
      "group": "forest",
      "url": "https://cdn.example.com/packs/forest-1.2.0.zip",
      "version": "1.2.0",
      "min_build": 42,
      "size": 1048576,
      "sha256": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
    }
  ],
  "signature": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
}
```

<!-- format: tooling/dlc -->
### DLC 包定义

| 文件 | 版本 | 读写方 | 字段 |
| --- | --- | --- | --- |
| 传给 `game dlc build` 的 `.pack.yaml` | `version: 1` | `tooling/dlc.ParseDefinition`、`EncodeDefinition` | `id`、`group`、`packVersion`、构建范围以及 include/exclude glob |

定义从已构建资源目录选择文件。未知字段和额外的 YAML 文档都会被拒绝。`id` 和 `packVersion` 组成归档文件名 `<id>-<packVersion>.zip`，因此只能包含字母、数字、`.`、`_` 和 `-`，且不能以 `.` 开头。

```yaml
version: 1
id: forest-expansion
group: levels
packVersion: 1.2.0
minBuild: 120
include: [levels/forest/**, music/forest*.m4a]
exclude: ['**/*.psd']
```

<!-- format: assets/remotefile#manifest -->
### 远程资源清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 配置 `assets.remote` 时由 `game assets` 写出的 `remote.yaml` | `version: 1` | `remote.ParseManifest`、`remote.EncodeManifest`、`remote.SignManifest`、`remote.VerifyManifest`、`remote.AcceptManifest` | [assets](assets.md#远程资源) |

可选的 `serial`（单调递增版本号）与 `signature`（对 `Manifest.CanonicalBytes()` 的十六进制或 base64 编码 Ed25519 签名）在配置 `Options.PublicKey`、`Options.MinSerial` 或 `Options.ManifestStore`/`Options.Storage` 时启用清单签名校验与防回滚保护。

```yaml
version: 1
base: https://cdn.example.com/game/
files:
  - uri: asset:music/theme.m4a
    path: music/theme.9f86d081.m4a
    size: 48120
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
  - uri: asset:sprites/hero.png
    path: sprites/hero.60303ae2.png
    size: 8192
    sha256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
```

<!-- format: assets/remotefile#cache -->
### 远程资源缓存索引

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `DirCache` 目录中的 `index.yaml` | `version: 1` | `remote.DirCache` | [assets](assets.md#远程资源) |

```yaml
version: 1
entries:
  - sha256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
    size: 8192
    accessed: 1732742400000000001
  - sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
    size: 48120
    accessed: 1732742400000000002
```

<!-- format: editor/thumbcache -->
### 缩略图缓存清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `thumbcache.Config.CacheDir` 中的 `manifest.json`，编辑器把该目录设为项目的 `.nsgo/cache/thumbs/`，与缓存的 `<hash>.png` 缩略图放在一起 | `version: 1` | `thumbcache.Service` | [编辑器](editor.md#资源抽屉1052) |

```json
{
  "version": 1,
  "rendererVersion": "thumbcache.v1",
  "entries": [
    {
      "path": "art/coin.png",
      "kind": "image",
      "hash": "60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752",
      "file": "60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752.png",
      "sizeBytes": 2048,
      "sourceWidth": 16,
      "sourceHeight": 16,
      "lastUsedUnixNano": 1732742400000000001
    },
    {
      "path": "mesh:box",
      "kind": "mesh",
      "hash": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
      "file": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08.png",
      "sizeBytes": 4096,
      "sourceWidth": 128,
      "sourceHeight": 128,
      "lastUsedUnixNano": 1732742400000000002
    }
  ]
}
```

条目按 `path`（项目文件，或内置图元的 `mesh:<name>`）排序，每个条目记录缩略图的 `kind`；`hash`，即 `rendererVersion`、缩略图尺寸、类型、路径以及文件及其依赖内容的 SHA-256；以该哈希命名的缓存 PNG `file` 及其 `sizeBytes`，计入 LRU 字节预算；`sourceWidth` 和 `sourceHeight`，即解码后图片的尺寸或渲染出的缩略图尺寸，为 0 时省略；以及 `lastUsedUnixNano`。清单是可随时丢弃的缓存：无法解析、或 `version`、`rendererVersion` 不同的清单会连同缓存的 PNG 一起删除，缺少 `path`、`hash` 或 `file` 不是单纯文件名的条目会被跳过。

<!-- format: tooling/sizecheck -->
### WebAssembly 体积预算

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 检查 `.wasm` 时传给 `game size -budget` 的 `.json` 文件，如 `benchmarks/web-budget.json` | 无 | `sizecheck.LoadBudget` | [包体积预算](package-size-budgets.md) |

```json
{
  "target": "./internal/sizeprobe",
  "ldflags": "-s -w",
  "max_raw_bytes": 8388608,
  "max_gzip_bytes": 2359296,
  "note": "WebAssembly size budget for ./internal/sizeprobe"
}
```

<!-- format: tooling/sizecheck#mobile -->
### 移动端包体积预算

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| 检查 `.aab`、`.apk` 或 `.ipa` 时传给 `game size -budget` 的 `.json` 文件，如 `benchmarks/android-aab-budget.json` | 无 | `sizecheck.LoadMobileBudget` | [包体积预算](package-size-budgets.md) |

```json
{
  "max_total_bytes": 52428800,
  "max_per_abi_bytes": 20971520,
  "max_category_bytes": {
    "native_libs": 36700160,
    "dex": 5242880
  },
  "note": "Release budget for MyGame Android AAB"
}
```

<!-- format: internal/apiref -->
### API 参考

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `api.json`，发布在 `https://nsgo.games/api.json` | `version: 2` | `apiref.Marshal`、`apiref.Unmarshal` | [包](packages.md) |

```json
{
  "version": 2,
  "module": "example.com/mygame",
  "moduleVersion": "v0.3.0",
  "packages": [
    {
      "importPath": "example.com/mygame/score",
      "name": "score",
      "dir": "score",
      "page": "score",
      "status": "stable",
      "synopsis": "Package score keeps a player's score.",
      "doc": "Package score keeps a player's score.\n",
      "consts": [],
      "vars": [],
      "funcs": [
        {
          "name": "Add",
          "anchor": "Add",
          "decl": "func Add(a, b int) int",
          "doc": "Add returns a plus b.\n",
          "file": "score/score.go",
          "line": 4
        }
      ],
      "types": []
    }
  ]
}
```

## 其他工具的格式

这些文件按生成它们的工具所写的样子读取，从不转换成本仓库自己的形式。

<!-- format: tilemap -->
### Tiled 地图

| 文件 | 读取函数 | 指南 |
| --- | --- | --- |
| Tiled XML（`.tmx`）与 JSON（`.tmj`）地图，图块集可内嵌或外置（`.tsx`、`.tsj`），瓦片数据支持 CSV、XML 或 base64（未压缩、`zlib`、`gzip`） | `tilemap.LoadTiled`；`rooms.FromTiledLayer` 从对象层生成房间 | [tilemap](tilemap.md)、[rooms](rooms.md) |

<!-- format: tilemap#world -->
### Tiled 世界文件

| 文件 | 读取函数 | 指南 |
| --- | --- | --- |
| Tiled 世界文件（`.world`），列出地图世界坐标或带倍率与偏移的正则文件名模式 | `tilemap.ParseTiledWorld`、`tilemap.LoadTiledWorld` | [tilemap](tilemap.md) |

<!-- format: tilemap#ldtk -->
### LDtk 项目

| 文件 | 读取函数 | 指南 |
| --- | --- | --- |
| LDtk 项目（`.ldtk`） | `tilemap.LoadLDtk`、`tilemap.LoadLDtkAll`、`tilemap.LoadLDtkWorld`；`rooms.FromLDtk` 从一个世界的关卡生成房间 | [tilemap](tilemap.md)、[rooms](rooms.md) |

<!-- format: sprite -->
### 精灵图集

| 文件 | 读取函数 | 指南 |
| --- | --- | --- |
| TexturePacker 的“JSON (Hash)”和“JSON (Array)”，Aseprite 的 `json-hash` 和 `json-array`；`game pack` 写出 TexturePacker 的 JSON (Hash) | `sprite.LoadAtlas` | [sprite](sprite.md) |

<!-- format: text -->
### 字体

| 文件 | 读取函数 | 指南 |
| --- | --- | --- |
| 文本、XML 或 JSON 形式的 AngelCode BMFont；有向距离场字体用 msdf-atlas-gen 的 JSON | `text.LoadBMFont`、`text.LoadSDFFont` | [text](text.md) |

<!-- format: gltf -->
### glTF 模型

| 文件 | 读取函数 | 指南 |
| --- | --- | --- |
| glTF 2.0（`.gltf` 及其缓冲区文件，或 `.glb`），包括 Draco 和 meshopt 压缩；OBJ（`.obj`）、STL（`.stl`）、PLY（`.ply`）、FBX（`.fbx`，二进制 v7100–v7700 与 ASCII）、3MF（`.3mf`）、Collada（`.dae`）、PCD（`.pcd`，ASCII、二进制与 LZF `binary_compressed`）和 OpenUSD / USDZ（`.usdz`、`.usda`、`.usdc`、`.usd`）模型/点云文件；NRRD（`.nrrd`/`.nhdr`，raw、gzip 与 ASCII）3D 标量体数据 | `gltf.Load`、`gltf.LoadFS`、`gltf.LoadModelFS`、`gltf.LoadOBJTopology`、`gltf.LoadOBJTopologyFS`、`gltf.LoadPLY`、`gltf.LoadFBX`、`gltf.Load3MF`、`gltf.LoadCollada`、`gltf.LoadPCD`、`gltf.LoadUSD`、`gltf.LoadUSDZ`、`gltf.LoadUSDA`、`gltf.LoadUSDC`、`render3d.LoadPCD`、`render3d.LoadNRRD` | [从 Blender 导入 3D 模型](3d-models-blender.md) |

<!-- format: world3d -->
### 网格地图网格库

| 文件 | 读取函数 | 指南 |
| --- | --- | --- |
| glTF 2.0 文档，其中每个顶层节点连同子节点按各自变换合并为库中的一个图块，包围盒取自 `POSITION` 访问器 | `world3d.LoadMeshLibraryFromGLTF` | [world3d](world3d.md) |

<!-- format: tooling/gamedebug#trace -->
### 性能分析器跟踪

| 文件 | 写出函数 | 指南 |
| --- | --- | --- |
| Chrome 的跟踪事件 JSON，可在 Perfetto 或 `chrome://tracing` 中打开 | `gamedebug.Profiler.WriteChromeTrace` | `gamedebug.Profiler` |

<!-- format: flow#vars -->
### 游戏变量与开关

| 文件 | 版本 | 读写函数 | 指南 |
| --- | --- | --- | --- |
| `vars.yaml` 或 `*.vars.yaml`，声明项目全局开关（`bool`）与变量（`int`、`float`、`string`）、默认值、可选范围与说明 | `1`（`flow.VarsFormatVersion`） | `flow.ParseVars`、`flow.LoadVarsFS`、`flow.EncodeVars` | [flow](flow.md) |

```yaml
version: 1
vars:
  - name: bridge_repaired
    kind: bool
    doc: True once the east bridge has been repaired.
  - name: gold
    kind: int
    default: 50
    min: 0
    max: 9999
    doc: Player gold coins.
```

<!-- format: flow#mapevent -->
### 地图事件

| 文件 | 版本 | 读写函数 | 指南 |
| --- | --- | --- | --- |
| 地图事件的页面，每页包含 `when` 条件（`self`、`switches`、`variables`、`items`、`expr`）、触发方式（`action`、`touch`、`autorun`、`parallel`）、可选 `sprite` 以及命令列表（`say`、`choose`、`if`、`wait`、`set`、`self`、`give`、`take`、`move`、`transfer`、`sound`、`run`、`call`） | `1`（`flow.MapEventVersion`） | `flow.ParseMapEvent`、`flow.EncodeMapEvent` | [flow](flow.md#地图事件parsemapeventcommandseventrunner) |

```yaml
version: 1
pages:
  - when:
      self:
        opened: false
    trigger: action
    commands:
      - say:
          text: chest.found_potion
      - self:
          name: opened
          value: true
  - when:
      self:
        opened: true
    trigger: action
```

<!-- format: dialogue -->
### Yarn 对话脚本

| 文件 | 读取函数 | 指南 |
| --- | --- | --- |
| 手写的 Yarn Spinner 脚本（`.yarn`）：由台词、`->` 选项和 `<<命令>>` 组成的节点，每个节点以 `title:` 头开始，位于 `---` 和 `===` 之间 | `dialogue.ParseYarn`；由 `vn.Presenter` 播放 | [dialogue](dialogue.md) |

```yarn
title: Start
---
Aiko: Welcome to the old observatory. #line:obs_01
-> Look through the telescope #line:obs_c1
    Aiko: Careful, the lens is old. #line:obs_05
    <<jump Telescope>>
-> Leave #line:obs_c2
===
title: Telescope
---
<<set $looked = true>>
Ren: The sky is the same size. #line:obs_06
===
```

## 二进制文件

本身就是二进制的媒体仍保持二进制：图片（PNG）、声音（WAV、AAC、MP3）、字体页、glTF 缓冲区和 `.glb` 文件，以及 `game assets` 编码的 KTX2 纹理。`online/netplay` 的网络包（传输中的数据）和格斗输入识别器的回滚状态（只存在于内存）也是二进制。它们需要设置时，都由上面的某个文本文件描述：导入设置旁注文件、`game.yaml` 或 glTF 文档。

## 保持本页与代码一致

每个条目以一行 `<!-- format: <包>[#<名称>] -->` 开始。每种 YAML 格式的一致性测试（`internal/formattest`）以此指明它的条目，并检查其中的每个 YAML 示例（本页和英文页）加载再保存后字节不变。其余由 `internal/repocheck` 中的 `TestFormatsPage` 检查：两种语言列出相同的条目且顺序相同；其他每个条目都在该测试中登记了读取其格式的声明，该包必须仍有这个声明，且条目中的 JSON 和 Yarn 示例能被该格式的读取函数加载；每个解码 JSON 的包都有条目，除非测试说明了它为何不需要；每个名称以 `Version` 结尾的导出整数常量都是本页所列某种格式的版本。这些检查都发现不了的格式仍可能漏掉，例如某个已有条目的包中一种没有版本的文本格式，所以新增格式时在同一次改动中把条目加到本页。

图像导入设置支持工具链提供的 KTX2 格式，包括 BC7、ETC2 RGBA、ASTC 4x4 与 UASTC，并支持可选 `maxSize` 与按目标覆盖格式。

<!-- format: assets#groups -->
### 资源组清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `assets/groups.yaml` | `version: 1` | `assets.ParseGroups`、`assets.EncodeGroups`、`assets.Manager.LoadGroupsFile` | 带相对 include 和 exclude glob 及可选标签的资源组；schema `https://nsgo.games/schemas/assets-groups.v1.json` |

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/assets-groups.v1.json
version: 1
groups:
  - name: shared
    include: [ui/**/*.png, sounds/click.wav]
    exclude: [ui/debug/**]
    labels: [common, menu]
```

<!-- format: launcher -->
### 启动器配置

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `launcher.yaml` | `version: 1` | `launcher.ParseConfig`、`launcher.MarshalConfig` | 用户级 NSGo 启动器偏好（`language`、`theme`、`mode`）、默认引擎、默认独立编辑器（`defaultEditor`）与构建目标、Kiln 预览参数、固定项目、收藏游戏、自定义 `librarySources` 插件市场索引源及工作台项目列表 |

```yaml
version: 1
language: zh-CN
theme: system
mode: game
startPage: home
minimizeToTray: true
defaultEngine: v0.5.0
updateChannel: stable
engineDir: ~/sdk/nsgo
defaultTargets:
  - mac
  - win
  - web
parallelJobs: auto
vetBeforeBuild: true
notifyOnBuild: true
kilnPreviewSize: 960x540
kilnAntialias: MSAA 4
kilnAutoCheck: true
bandwidthLimit: unlimited
gamesDir: ~/Games/NSGo
profileName: Alex Chen
profileEmail: alex@example.com
pinnedProjects:
  - orbit
  - sandial
favoriteGames:
  - 星环学院
  - CryptQuest
projects:
  - id: orbit
    name: 星环学院
    path: ~/code/orbit-academy-game
    engine: v0.5.1-nightly.20261204
    sdk: Game v0.4.0-rc.3
    version: 0.6.0
    repo: orbit-academy-game
    targets:
      - web
      - win
      - mac
librarySources:
  - https://example.com/library/index.yaml
```

<!-- format: launcher#library-install -->
### 启动器游戏库安装记录

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `<gamesDir>/.nsgo-library/<slug>.yaml` | `version: 1` | 启动器「社区」下载（写入）与游戏库扫描（读取） | 启动器安装的一个社区 PC 发行版：`slug`（awesome-nsgo 项目标识，仅限小写字母、数字、`.`、`_` 与 `-`）、`title`、`description`（安装时界面语言的简介）、`developer`、`repo`、`versionTag`（发行版标签）、`path`（已安装的可执行文件或 `.app`，可用 `~`）、`platforms`、`coverURL` 与 `webURL`。`version`、`slug` 与 `path` 必填，未知字段会被拒绝；无法加载或 `path` 已不存在的记录不会出现在游戏库中 |

```yaml
version: 1
slug: ember-vigil
title: Ember Vigil
description: A small survival game about keeping the last fire alive.
developer: '@nsgo-dev'
repo: nsgo-dev/game-ember-vigil
versionTag: v0.1.0
path: ~/Games/NSGo/Ember Vigil.app
platforms: macOS
coverURL: https://awesomensgo.dev/shots/ember-vigil.webp
webURL: https://nsgo-dev.github.io/game-ember-vigil/
```

<!-- format: launcher#plugin -->
### 启动器插件清单

| 文件 | 版本 | 读写函数 | 字段 |
| --- | --- | --- | --- |
| `launcher-plugin.yaml` | `manifestVersion: 1` | `launcher.ParsePluginManifest`、`launcher.MarshalPluginManifest` | 本地声明式启动器插件的标识、权限申请、命令面板条目、项目详情操作与类型化配置项；schema `https://nsgo.games/schemas/launcher-plugin.v1.json` |

```yaml
manifestVersion: 1
id: custom-deploy
name: Custom Deploy
description: Deploy game builds to a custom staging server
version: 1.0.0
author: Studio Team
homepage: https://example.com/custom-deploy
engine: '>=0.4.0'
api: 1
permissions:
  - projects.read
  - builds.run
  - ui.commands
commands:
  - id: upload
    title: Upload Staging Build
    subtitle: custom-deploy
    action: staging upload
projectActions:
  - id: deploy
    label: Deploy Staging
    command: nsgo-deploy --staging
settings:
  - key: endpoint
    label: Endpoint URL
    description: Staging upload endpoint
    type: string
    default: https://staging.example.com
  - key: channel
    label: Release Channel
    type: select
    default: beta
    options:
      - beta
      - stable
```

显示文本可以带可选的英文版本：插件上的 `nameEN` 与 `descriptionEN`，命令上的 `titleEN` 与 `subtitleEN`，项目操作上的 `labelEN`，配置项上的 `labelEN` 与 `descriptionEN`。启动器切换到英文时，每个英文版本替换对应的默认文本；没有英文版本的字段显示默认文本，所以不写这些字段的清单显示方式不变。它们是版本 1 的可选新增字段。

```yaml
manifestVersion: 1
id: custom-deploy
name: 自定义部署
nameEN: Custom Deploy
description: 把游戏构建部署到自定义的预发布服务器
descriptionEN: Deploy game builds to a custom staging server
version: 1.0.0
author: Studio Team
api: 1
permissions:
  - projects.read
  - ui.commands
commands:
  - id: upload
    title: 上传预发布构建
    titleEN: Upload Staging Build
    subtitle: 插件 · custom-deploy
    subtitleEN: Plugin · custom-deploy
    action: staging upload
projectActions:
  - id: deploy
    label: 部署到预发布
    labelEN: Deploy Staging
    command: nsgo-deploy --staging
settings:
  - key: endpoint
    label: 上传地址
    labelEN: Endpoint URL
    description: 预发布服务器的上传地址
    descriptionEN: Staging upload endpoint
    type: string
    default: https://staging.example.com
  - key: channel
    label: 发布渠道
    type: select
    default: beta
    options:
      - beta
      - stable
```

### 环境屏幕效果

`environment.screenEffects` 是按顺序执行的色调映射后效果列表。`vignette` 效果接受数值 `strength`、`radius`、`softness` 和 CSS `color` uniform。
