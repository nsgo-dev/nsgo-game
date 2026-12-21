---
title: 资源与插件库
description: 查找、安装和发布素材包与插件。
group: 工具与工作流
order: 112
---

`github.com/nsgo-dev/nsgo-game/pkg/tooling/library` 在库中查找共享的资源包、编辑器插件包和模板，并把它们安装到游戏项目里。库是一份任何人都能通过拉取请求添加包的文本索引；安装一个包会把它的文件写入项目，并把这些文件以及它们新增的引用记录在 `game.yaml` 中。`go tool game library` 从命令行运行它，场景编辑器的库面板从编辑器里运行它。

## 多个库

项目可以在 `game.yaml` 的 `libraries` 下列出其他库索引。每项可以是索引文件的 https URL，也可以是指向索引文件或包含 `index.yaml` 的目录的干净相对路径。除非列表写出共享库的 URL，否则共享库会自动加入并排在最前面；写出后则按该项的位置加入。`game library list`、`game library install` 和 `game plugin add <name>` 会搜索合并后的索引。如果两个索引提供了同名的包或插件，命令会报告歧义，并要求用明确的 `-index` 选择一个。

## 模组、插件与包（#1268）

引擎有三种扩展游戏的方式，它们不能互相替代：

| | 编辑器（Go）插件 | 脚本模组 | 库包 |
| --- | --- | --- | --- |
| 用什么写 | Go | TSX | YAML 与媒体文件 |
| 谁来写 | 游戏的开发者、第三方工具作者 | 玩家 | 任何人 |
| 何时加载 | 编译进编辑器程序 | 运行时加载，支持热重载（`Manager.Reload`） | 安装进项目 |
| 信任级别 | 完全信任 | 沙箱隔离，按能力授权 | 不含代码 |
| 平台 | 全部，包括 iOS 和 Web | 原生平台；Web 默认使用不透明源 iframe 隔离（或 `ManagerOptions.WebUnisolated`） | 全部 |
| 扩展编辑器 | 可以 | 不能（目前） | 只能启用内置插件 |

编辑器插件是编辑器程序用 `Editor.RegisterPlugin` 注册、项目再在 `game.yaml` 顶层的 `plugins:` 下启用的 `editor.Plugin`；见[编辑器插件](editor.md#编辑器插件492898)。脚本模组是一份 `mod.yaml` 清单加一个 TSX 入口脚本，由 `modding.Manager` 在沙箱中运行，能做什么仅限于清单申请、宿主授予的能力；见 [modding](modding.md)。库包是 `library.Install` 写入项目并记录在 `game.yaml` 中的一组文件，本页详细说明。包不得包含 Go 源码或模块文件（`.go`、`go.mod` 等都会被拒绝），所以插件包只引用 `game.yaml` 的 `plugins:` 中已列出的插件（由 `game plugin add` 添加），从不携带它们的代码。

该选哪一种？

- 给编辑器加新的面板、检查器、视口工具或 3D 操纵杆，或让编辑器按某些组件类型检查场景：用编辑器插件，见[编辑器插件](editor.md#编辑器插件492898)。
- 让玩家在游戏设定的限度内改动已发布的游戏：用脚本模组，见 [modding](modding.md)。
- 分享精灵图、场景、声音或起步模板：用库包，见下文。

Go 插件编译进程序而不是在运行时加载，是因为 Go 没有跨平台的运行时加载代码的手段——iOS 和 Web 都不能在运行时加载原生代码——所以插件随它所扩展的编辑器命令一起发布。

## 查找与安装包

网站的[插件页](https://nsgo.games/plugins/)列出共享库中的包和插件，可以搜索，并给出安装每一项的命令。

```sh
go tool game library list
go tool game library list tiles
go tool game library -kind plugin list
go tool game library install dungeon-tiles
go tool game library remove dungeon-tiles
```

`list` 列出名称、描述或标签包含所有给定词的包，并显示当前目录（或 `-project` 指定目录）中的项目已安装的版本：

```text
PACK             KIND   VERSION  INSTALLED  REVIEW     PUBLISHER  DESCRIPTION
cc0-adventurers  asset  1.1.0    -          community  -          Two CC0 rigged low-poly glTF characters sharing a 12-clip animation inventory and locomotion graph.
dungeon-tiles    asset  1.0.0    -          community  -          A 16x16 stone floor tile and brick wall tile with a TexturePacker atlas.
```

`REVIEW` 是条目的审核等级，`PUBLISHER` 是签名通过校验的发布者；未签名的条目显示 `-`，会被拒绝的条目显示 `revoked` 或 `invalid`（见[签名条目](#签名条目)）。已安装的包若被发布者撤销，版本后会显示 `(revoked)` 并给出警告。

不带 `-kind` 时，`list` 接着列出索引中名称、模块、描述或标签包含所有给定词的 Go 插件，并对 `game.yaml` 的 `plugins:` 中列出的插件显示项目 `go.mod` 要求的版本：

```text
PLUGIN     MODULE                 VERSION  INSTALLED  DESCRIPTION
healthkit  example.com/healthkit  1.2.0    -          Health component, ward panel and admit tool.
```

插件的代码留在它自己的 Go 模块中：`go tool game plugin add healthkit` 按索引列出的模块和版本添加它，若模块的 `plugin.yaml` 的 SHA-256 不是索引列出的 `manifestSHA256` 则拒绝；`go tool game plugin add example.com/healthkit` 则直接添加模块（见[插件](plugins.md)）。

`install` 校验每个指定包的签名，获取它，按索引校验后安装到项目中；`-dir` 把包的文件放到项目里另一个目录，而不是包清单指定的目录；之后再次安装该包以更新它时，除非 `-dir` 指定了别的目录，否则仍保留在这个目录中。动画图以项目根目录起的路径指定模型，所以当包里的 `*.animgraph.yaml` 指向包自带的模型、而 `-dir` 把包放到别处时，安装会把这个 `model:` 路径改写到新目录。`remove` 把已安装的包移除。`list` 和 `install` 读取本仓库 [`library`](https://github.com/nsgo-dev/nsgo-game/tree/main/library) 目录中的共享库和项目的 [`libraries`](#多个库)，除非 `-index` 指定只读取的那一个库：`-index` 可以是索引文件的 https URL、索引文件，或包含 `index.yaml` 的目录。

共享库中有两个包。`dungeon-tiles` 是一套 2D 图块。`cc0-adventurers` 为 3D 模板提供两个 CC0-1.0 蒙皮低模角色 `knight.gltf` 和 `mage.gltf`，共用一副 12 块骨骼的人形骨架（`Hips`、`Spine`、`Chest`、`Head`、`LeftUpperArm`、`LeftLowerArm`、`RightUpperArm`、`RightLowerArm`、`LeftUpperLeg`、`LeftLowerLeg`、`RightUpperLeg`、`RightLowerLeg`）以及 `Attack`、`AttackHeavy`、`Block`、`Death`、`Defeat`、`Dodge`、`Hit`、`Idle`、`Jump`、`Run`、`Victory` 和 `Walk` 十二个片段。每个模型都配有 `*.gltf.import.yaml` 附属文件记录 CC0-1.0 署名和逐片段导入设置，`adventurer.animgraph.yaml` 把这十二个片段接成带 `Spine` 遮罩单次攻击层的移动状态机。包内的 [`README.md`](https://github.com/nsgo-dev/nsgo-game/tree/main/library/packs/cc0-adventurers/README.md) 列出每个模型的网格、皮肤、骨骼数、三角形数和片段时长；它由 `go run ./tools/clipinventory` 从模型生成，过期时 CI（`-check`）和 tools 模块的测试会失败。

## 安装做了什么

把示例资源包安装到项目中，会把它的文件写到 `packs/dungeon-tiles` 下（包括包的 `pack.yaml`，这样许可证随文件一起保留），并在 `game.yaml` 中加入：

```yaml
autoload:
  resources:
    - name: dungeon-tiles
      path: packs/dungeon-tiles/tiles.json
packs:
  - name: dungeon-tiles
    kind: asset
    packVersion: 1.0.0
    sha256: aaa9271d22c54e124f688fba0a77ca40c277f590af2d2d539ad5a58e3cca1493
    dir: packs/dungeon-tiles
    files:
      - pack.yaml
      - tiles.json
      - tiles.png
    resources: [dungeon-tiles]
```

`packs` 条目是[项目文件](project.md)对这次安装的记录：包的版本和摘要、写入的目录和文件、新增的自动加载 `scenes` 和 `resources`，以及它所使用的 `plugins`（引用 `plugins[].name`）。插件包要求它列出的每个插件都已出现在 `game.yaml` 的 `plugins:` 下（见[编辑器插件](editor.md#编辑器插件492898)）；若缺少条目，安装会被拒绝并提示先运行 `game plugin add`。移除包时不会改动 `plugins:`。

安装不会覆盖项目中已有的文件，除非该文件是这个包写入的，或内容与包要写入的完全相同；也不会覆盖其他包写入的文件；自动加载的场景或资源名称与项目已有名称冲突时会拒绝安装。它在写入任何内容之前完成全部检查，写入失败时会恢复已改动的文件。随后 `game.yaml` 以规范格式写出，与编辑器保存时一样，不保留注释。

包只能写到资源应在的位置。它的文件写入的目录和它列出的每个文件都必须位于项目内、且不在隐藏目录中（路径的任何一段都不能以 `.` 开头，因此包无法写入 `.github` 或 `.git`），名称必须是所有平台都能保存的：不含控制字符或 `<>:"|?*` 中的任何字符，任何一段都不以点或空格结尾，不是 `con`、`aux` 这类 Windows 设备名，也不能有两个文件的名称只有大小写不同。包不能包含 Go 源码或 Go 工具链会编译或读取的其他文件（`.go`、`.s`、`.c`、`.h`、`.cc`、`.cpp`、`.m`、`.syso` 等，以及 `go.mod`、`go.sum`、`go.work`），因此安装包永远不会改变编译进游戏的内容；编辑器插件包启用的是编辑器构建时已包含的插件，而不是附带插件的代码。

## 更新与移除

安装一个项目中已有的包就是更新它，更新发生在已安装版本所在的目录中：新版本没有的文件被删除，其余文件被替换（两个版本之间文件可以变成目录，目录也可以变成文件），它新增的自动加载条目被替换为新版本的，并保持在 `game.yaml` 中原来的位置（同时校验新版本列出的 `plugins` 都存在于 `plugins:` 下）。再次安装同一个版本不会有任何改动，也不写任何文件。移除包会删除它写入的文件（无论是否被修改过）、包目录内因此变空的目录（对于位于默认 `packs/<name>` 的包，还包括 `packs` 本身），但绝不删除包目录之上、项目在安装前可能就已有的目录，以及它新增的自动加载条目（`plugins:` 保持不变）；如果主场景是它的场景，会取消主场景设置。`game project check` 和 `project.Check` 会报告已安装包写入但已缺失的文件。

## 在编辑器中

`go tool game editor -library <索引> <项目>` 会在资源浏览器旁显示库面板，列出库中每个包的类型、版本、描述以及打开的项目已安装的版本。Install（安装）、Update（更新）和 Remove（移除）与命令行的作用相同（包括签名校验），之后会保存 `game.yaml`，因此项目有未保存的修改时会被拒绝，请先保存或撤销这些修改。安装写入的文件无法通过撤销历史恢复，所以安装后会清空撤销历史，与打开项目时一样。从 https 库获取包时不会阻塞编辑器；包到达之前面板的按钮不可用，打开另一个项目会取消这次获取。在 Go 中，把 `Editor.Library` 设为 `*library.Library`，并调用 `Editor.InstallPack` 和 `Editor.RemovePack`。

## 索引

```yaml
version: 2
packs:
  - name: dungeon-tiles
    kind: asset
    packVersion: 1.0.0
    description: A 16x16 stone floor tile and brick wall tile with a TexturePacker atlas.
    tags: [2d, tiles, dungeon, pixel-art]
    license: CC0-1.0
    source: packs/dungeon-tiles
    sha256: aaa9271d22c54e124f688fba0a77ca40c277f590af2d2d539ad5a58e3cca1493
plugins:
  - name: healthkit
    module: example.com/healthkit
    version: 1.2.0
    engine: '>=0.4.0 <0.5.0'
    description: Health component, ward panel and admit tool.
    tags: [gameplay, editor]
    license: MIT
    authors: [Jane Doe]
    homepage: https://github.com/example/healthkit
    icon: https://example.com/healthkit/icon.png
    screenshots:
      - https://example.com/healthkit/ward.png
    manifestSHA256: 60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752
```

`version` 为 `1` 或 `2`。版本 2 增加了 `plugins` 列表、包可选的 `authors`、`homepage`、`icon` 和 `screenshots`，以及[签名条目](#签名条目)的 `publishers` 列表和签名字段；版本 1 的索引使用它们会被拒绝。`library.ParseIndex` 两个版本都能读取，`EncodeIndex` 按读入时的版本写回索引。

`packs` 的每一项：

| 字段 | 内容 |
| --- | --- |
| `name` | 包名：1 到 64 个小写 ASCII 字母、数字和 `-`，以字母或数字开头；在所有包中唯一。 |
| `kind` | `asset`、`plugin` 或 `template`。 |
| `packVersion` | 索引提供的包版本：不带前导 `v` 的严格语义化版本（`MAJOR.MINOR.PATCH[-prerelease][+build]`），例如 `1.0.0`。 |
| `description` | 一行文字说明包的内容。 |
| `tags` | 搜索也会匹配的小写词。 |
| `license` | 包中文件的许可证，以 SPDX 表达式书写，如 `CC0-1.0` 或 `MIT OR Apache-2.0`。 |
| `authors` | 版本 2，可选：制作者（个人或组织），每个只列一次。 |
| `homepage` | 版本 2，可选：介绍页面的 http 或 https URL。 |
| `icon` | 版本 2，可选：方形图片的 https URL（纯 http 只接受回环地址）。 |
| `screenshots` | 版本 2，可选：展示截图的 https URL，每个只列一次。 |
| `source` | 包的目录：相对于索引、不离开库的斜杠分隔路径，或 https URL（纯 http 只接受回环地址）。 |
| `sha256` | 包的摘要（见下文）。 |

`plugins` 的每一项描述一个 Go 插件，其代码留在作者的模块中，因此"包不携带代码"的规则不变。其 `description`、`tags`、`license`、`authors`、`homepage`、`icon` 和 `screenshots` 与包相同，另有：

| 字段 | 内容 |
| --- | --- |
| `name` | 插件 `plugin.yaml` 中的名称；在所有插件中唯一。包可以与它同名，启用该插件的插件包常常如此。 |
| `module` | 插件的 Go 模块路径，即其 `plugin.yaml` 中写的模块；在所有插件中唯一。 |
| `version` | 索引提供的模块最新版本，不带前导 `v`，例如 `1.2.0`，且属于模块路径对应的主版本（无 `/vN` 后缀时为 `0.x` 或 `1.x`，`/v2` 时为 `2.x`）。项目构建时使用的版本仍以其 `go.mod` 要求的为准。 |
| `engine` | 插件在 `version` 版本的 `plugin.yaml` 中对 `github.com/nsgo-dev/nsgo-game` 的版本约束，例如 `>=0.4.0 <0.5.0`。 |
| `manifestSHA256` | 插件在 `version` 版本的 `plugin.yaml` 的 SHA-256，小写十六进制。 |

`library.ParseIndex` 拒绝未知字段、其他版本和重复名称，`EncodeIndex` 按读入时的版本写出 `ParseIndex` 读回后不变的格式。获取到的包如果清单中的名称、类型或版本与索引条目不同，或摘要与 `sha256` 不同，会被拒绝。

## 签名条目

摘要只能证明包的字节与索引条目一致，不能证明条目是谁写的。在版本 2 的索引中，发布者为自己的条目签名，并能在发布后撤回某个版本：

```yaml
version: 2
publishers:
  - id: example
    root: ed25519:iojj3XQJ8ZX9UtstPLpdcspnCb8dlBIb83SIAbQPb1w=
    revocations: eyJib2R5Ijoi...
packs:
  - name: dungeon-tiles
    # ……版本 1 的字段……
    publisher: example
    certificate: eyJib2R5Ijoi...
    signature: eyJib2R5Ijoi...
    review: community
```

| 字段 | 内容 |
| --- | --- |
| `publishers[].id` | 发布者名称，写法与包名相同；在索引中唯一。 |
| `publishers[].root` | 发布者的根公钥，`ed25519:` 加上其 base64。 |
| `publishers[].revocations` | 发布者最新的撤销列表，由根密钥签名：不得安装的发布密钥和包摘要，以及一个序号。 |
| `publisher` | 为条目签名的发布者，须列在 `publishers` 中。 |
| `certificate` | 根密钥为签名所用发布密钥出具的证书，限定该密钥可以签名的时间段。 |
| `signature` | 发布密钥对条目的发布者、名称、类型、版本和摘要的签名。 |
| `review` | `official`、`reviewed` 或 `community`。只有官方索引（`game library` 默认读取的那个）可以把条目标为 `official` 或 `reviewed`；其他索引的条目不论写了什么都显示为 `community`。 |

`publisher`、`certificate` 和 `signature` 要么都设置，要么都不写。签名覆盖决定安装哪些字节的内容，即发布者、名称、类型、版本和摘要；它不覆盖条目的描述、标签、许可证、作者、主页、图标和截图，也不覆盖索引的 `plugins` 列表，因此能修改索引的人仍可改动这些内容而不破坏签名。证书、签名和撤销列表都是 [NSGo 包签名](https://github.com/nsgo-dev/nsgo/tree/main/tsx/pkg)的文档，经 base64 编码，使索引仍是文本：使用同样的 Ed25519 根密钥和发布密钥，但各有专属的签名上下文，彼此之间、以及与 NSGo 包之间都不能互相冒充。

无论从命令行还是编辑器安装，带签名的条目在以下情况会被拒绝：

- 证书不是由其发布者的根密钥签发，或签名不是证书所指发布密钥做出的，或签名针对的是另一个条目、签名时间不在证书有效期内；
- 发布者的撤销列表包含其发布密钥或其摘要；
- 发布者的撤销列表比项目之前见过的更旧，或者见过之后又消失了。项目在 `.game/library-trust.yaml` 中记住每个根密钥见过的最新列表，因此对见过新列表的检出，索引重放旧列表也无法撤销一次撤销。

未签名的条目会带警告安装，除非项目的 `game.yaml` 设置了 `requireSigned: true`，此时会被拒绝。

### 发布签名条目

```sh
go tool game library keygen -publisher example -out keys
go tool game library -index library sign -key keys/example.release.key -cert keys/example.release.cert dungeon-tiles
go tool game library -index library revoke -key keys/example.root.key example 6a3803d5f059902a
```

`keygen` 写出三个文件，并打印要加入索引的 `publishers` 条目：根密钥 `example.root.key`、发布密钥 `example.release.key`，以及根密钥为它出具的证书 `example.release.cert`，有效期两年或由 `-valid` 指定。`-root` 用已有的根密钥为新的发布密钥出证，而不新建根密钥，用于轮换发布密钥。`sign` 用发布密钥为本地索引中指定的条目签名，先确认签名能按索引列出的发布者通过校验，再把索引按版本 2 写回。`revoke` 把发布密钥 ID（16 位十六进制）和包摘要（64 位）加入发布者的撤销列表，用根密钥以下一个序号签名，并写回索引。

不要把密钥放进仓库：

- 根密钥离线保存在不做构建和发布的机器或硬件加密的存储上，并做好备份：只有它能为新的发布密钥出证、撤销任何东西。丢失后只能换一个新的根密钥发布，每个项目都要重新信任它。
- 发布密钥放在发布发生的地方，例如 CI 的密钥（secret），并在证书到期前用 `keygen -root` 轮换。
- 发布密钥泄露时，用根密钥撤销它的 ID，再换新的密钥重新签名；它签过的条目将无法再安装。某个版本有问题或含恶意内容时，撤销它的摘要。
- 密钥文件是以 `ed25519-secret:` 开头的文本；`keygen` 写出的文件只有所有者可读，索引也会拒绝误贴到公钥位置的私钥。

## 包

包是一个目录，包含清单 `pack.yaml` 以及清单列出的文件：

```yaml
version: 1
name: dungeon-tiles
kind: asset
packVersion: 1.0.0
description: A 16x16 stone floor tile and brick wall tile with a TexturePacker atlas.
license: CC0-1.0
files:
  - tiles.json
  - tiles.png
autoload:
  resources:
    - name: dungeon-tiles
      path: tiles.json
```

| 字段 | 内容 |
| --- | --- |
| `version` | 清单 schema 版本，`1`。 |
| `name`、`kind`、`packVersion`、`description`、`license` | 与索引相同，索引会重复这些字段。 |
| `into` | 包的文件写入的项目目录；省略时为 `packs/<name>`。 |
| `files` | 除 `pack.yaml` 以外的包文件，以包目录内的斜杠分隔路径书写。未列出的文件不属于这个包。 |
| `autoload` | `files` 中安装时加入 `game.yaml` 自动加载部分的 `scenes`（`.yaml` 或 `.yml`）和 `resources`，每项带有自动加载时使用的 `name`。 |
| `plugins` | 插件包启用的编辑器插件；插件包至少列出一个，其他类型的包不能列出。 |

包的摘要是对其文件（包括 `pack.yaml`）按字节顺序排列后 `sha256sum` 输出的清单再取 SHA-256：每个文件一行，依次是小写十六进制的 SHA-256、两个空格和路径。`go tool game library digest <包目录>` 会打印它。

## 发布包或插件

`go tool game library publish <目录>` 校验包目录（依据 `pack.yaml`）或 Go 插件模块目录（依据 `plugin.yaml`、`go.mod` 及其入口包目录），计算摘要（包为 `sha256`，插件为 `manifestSHA256`），确定性地把新增或更新的条目写入本地索引，并打印统一差异（unified diff）：

```sh
go tool game library publish library/packs/my-pack -tags 2d,tiles
go tool game library -index ../studio-lib publish ./my-plugin -version 1.2.0 -tags gameplay,editor
go tool game library publish ./my-plugin -version 1.2.0 -pr
```

- **目标索引**：`-index` 指定要更新的本地索引文件或目录。省略 `-index` 时，如果当前目录下存在 `library/index.yaml`，`publish` 会更新它。
- **包**：当 `<目录>` 位于索引目录内时，`source` 默认为它相对索引目录的路径；外部包 URL 或其他路径通过 `-source` 指定。版本 1 索引在未使用版本 2 字段（`-authors`、`-homepage`、`-icon`、`-screenshots`）时保持为版本 1。更新已有包会保留未传入的可选元数据，仅修改展示元数据时保留原有签名，而在类型、版本或摘要变化时清除失效签名（并提示重新签名）。
- **插件**：`version` 来自 `-version`（会去掉前导 `v`），省略时从 `<目录>` 中指向 `HEAD` 的最高 `v<semver>` Git 标签读取。`plugin.yaml` 必须设置 `description` 和 `license`；未通过 `-authors` 或 `-homepage` 覆盖时，`authors` 和 `homepage` 默认取自 `plugin.yaml` 的 `authors` 和 `repository`。发布插件会把版本 1 索引升级到版本 2。
- **创建拉取请求（`-pr`）**：在 `main`/`master` 上时新建分支 `library/publish-<kind>-<name>-<version>`（其他情况沿用当前分支），提交更新后的索引（若包目录位于索引仓库内则一并暂存提交），推送到 `origin`，并用 `gh` 打开拉取请求。存在未提交的暂存改动或索引无变化时会拒绝执行。

向共享库添加包：

1. 在 `library/packs/<name>` 下添加包的目录，包括 `pack.yaml` 和文件。每个文件都必须是你有权按清单所写许可证共享的。
2. 在仓库根目录运行 `go run ./cmd/game library publish library/packs/<name>`（可附加 `-tags` 等元数据参数，以及 `-pr` 通过 `gh` 创建拉取请求）。
3. 提交拉取请求。库的测试会获取索引中的每个包，因此摘要或清单与条目不一致会让 CI 失败。

团队也可以在任何能通过 https 提供文件的地方，或在自己仓库的某个目录中维护自己的库，并在 `game.yaml` 的 `libraries` 中列出它，或用 `-index` 指向它。纯 http 只接受回环地址（如本地测试服务器），索引和包的 `source` 都是如此，每个文件限制为 64 MiB。服务器 30 秒内连不上或 1 分钟内没有响应，或某个文件 10 分钟内没有下载完，都会放弃。

## 在 Go 中使用

`library.Open(ctx, location)` 读取索引，`Library.Fetch(ctx, name)` 获取并校验包；`Index.Search(kind, query)` 查找包，`Index.SearchPlugins(query)` 查找插件，`Index.Find` 和 `Index.FindPlugin` 按名称查找一项。`BuildPackEntry` 和 `BuildPluginEntry` 校验 `fs.FS` 中的包或插件模块并构建条目，`PublishPack` 和 `PublishPlugin` 在 `Index` 副本中确定性地插入或更新该条目并编码输出。`library.Install(projectDir, pack, dir)` 和 `library.Remove(projectDir, name)` 修改项目目录。`PlanInstall` 和 `PlanRemove` 根据 `fs.FS` 和 `project.File` 计算同样的改动而不写入，`Change.Apply` 负责写入。`Library.Verify(name, state, requireSigned)` 依据 `TrustState` 校验条目的签名和撤销情况，`Library.VerifyInProject` 对项目目录做同样的校验，从其 `game.yaml` 读取 `requireSigned` 并维护其 `.game/library-trust.yaml`；`GenerateKey`、`Certify`、`SignEntry` 和 `Revoke` 生成 `keygen`、`sign` 和 `revoke` 命令写出的内容。
