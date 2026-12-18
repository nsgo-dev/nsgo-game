---
title: 团队协作
description: 通过 Git 共享项目：合并、大文件和审查。
group: 工具与工作流
order: 115
---

NSGo 项目按 Git 的审查和合并流程设计。场景、预制件、资源、设置和数据都保存在可审查的文本文件中，仓库还记录稳定文件 ID，以及所有队友都应审查的权限规则。

## 提交项目文件

把这些文件和游戏代码、资源一起提交。

| 文件 | 用途 |
| --- | --- |
| `game.yaml` | 项目身份、场景、输入、音频、资源和导出预设 |
| `nsgo.yaml` | NSGo 构建、开发和签名设置 |
| `game.index.yaml` | 项目文件和引用的稳定 UID 与哈希 |
| `permissions.yaml` | 项目使用编辑器和智能体时共享的权限 |
| `.gitattributes` | LF 文本文件、二进制媒体和场景合并驱动 |
| `go.mod`、`go.sum` | 项目使用的 Go 与 NSGo 版本 |

不要把 `.nsgo/`、`.game/`、`dist/` 和构建输出提交到 Git。编辑器把检查点、线程和每个人的状态放在 `.nsgo/`，资源缓存和本机编辑器状态放在 `.game/`。生成的发布目录应作为 CI 工件或发布上传内容保存。

Starter 模板带有 `.gitattributes`。旧项目克隆后运行一次合并设置命令：

```sh
go tool game merge -setup
```

它会写入本地 `merge.nsgo-scene.driver` 和 `diff.nsgo-scene.command` 配置，并把规范的文本、二进制、场景合并和场景 diff 规则加入 `.gitattributes`。用 `go tool game merge -check` 可以检查设置而不修改文件。

## 让每个克隆保持一致

使用 `go.mod` 中的 Go 版本，以及模块 `tool` 和 `require` 行锁定的 NSGo 版本。在游戏仓库根目录运行 `go tool nsgo test ./...`，不要使用全局安装的版本。合并驱动属于本地 Git 配置，所以每位队友和每个 CI checkout 都要运行 `go tool game merge -setup` 或等效步骤。

模板的属性文件强制文本使用 LF。即使 Windows 队友启用了 `core.autocrlf`，也要保留这条规则，避免 YAML 和 `game.index.yaml` 只因克隆使用 CRLF 就发生变化。不要手动修改换行符来解决冲突。

## 二进制美术与大文件

Git 可以按行合并 YAML 和 Go，NSGo 场景驱动可以按对象 ID 合并场景。图片、音频、字体、模型和压缩纹理仍是二进制文件。把分层美术、3D 制作文件和长音频等大型源文件放在 Git LFS 中，并跟踪项目实际使用的扩展名：

```sh
git lfs install
git lfs track "*.psd" "*.blend" "*.wav"
git add .gitattributes
```

把 LFS 指针和 `.gitattributes` 的改动一起提交。无法并行编辑的资源启用 LFS 锁定，编辑前锁定，合并后解锁：

```sh
git lfs lock assets/hero.blend
git lfs unlock assets/hero.blend
```

模板的 `.gitattributes` 已经带有一段注释掉的同样的 LFS 规则，并在无法合并的源美术上标有 `lockable`；`go tool game merge -setup` 会为旧项目补上这段规则。`game new -lfs` 会在创建项目时启用这些规则，并让其 CI 工作流以 `lfs: true` 检出；否则在运行 `git lfs install` 后按需取消注释，并给工作流的 `actions/checkout` 步骤加上 `lfs: true`，使 CI 读到的是媒体而不是指针。引擎能识别指针：`game index` 记录指针里的内容哈希，因此未获取内容的检出仍会得到逐字节一致的索引，也仍能找到被移动的图片；`game assets` 与 `game check` 会报告 `Git LFS pointer, content not fetched` 并给出 `git lfs pull` 修复方法，而不是解码错误。编辑器的更改面板会列出 `git lfs locks`，标记被其他美术锁定的文件，并为 `lockable` 文件提供锁定与解锁，因此编辑前先锁定，合并后再解锁。

图集、KTX2 纹理和发布包应能从文本项目设置和源美术可重复生成。除非项目把它们作为源文件发布，或平台要求提交产物，否则只在构建工件中保存它们。

## 避免同时修改同一内容

大型场景一次交给一位负责人。多人需要并行工作时，把关卡拆成更小的场景或预制件。场景合并驱动按稳定 ID 合并对象、子对象和连接。它报告冲突时，在编辑器或生成的冲突报告中解决，然后运行 `game check`。

让 `game.index.yaml` 和它描述的文件一起维护。文件由 Git 或其他工具移动后，从项目根目录运行 `go tool game index`，并提交索引更新。不要在索引冲突时直接选择一边，场景和资源合并后再次运行命令，让路径、UID 和内容哈希描述合并后的树。

`permissions.yaml` 中涉及全项目的权限改动应像代码一样审查。本机的智能体设置和编辑器偏好放在 `.nsgo/`，不要在克隆之间复制。

## 审查门槛

修改场景、地图、资源或项目设置的拉取请求应包含文本差异和改动原因。审查者可以直接检查对象 ID 与 YAML 字段，然后运行与 CI 相同的门槛：

```sh
go tool game check .
go tool game index -check .
go tool nsgo test ./...
go tool nsgo check -target macos,windows,linux,android,web
```

`game check` 检查缺失引用和格式错误的地图。`game index -check` 在不写入索引的情况下报告 UID 过期或缺失，并在索引过期时失败。场景变化影响玩法时，加入针对性的测试或确定性 playtest。CI 应使用项目锁定的 Go 与 NSGo 版本运行这些命令。

拉取请求评论应说明按对象发生了哪些改动，而不只是哪些行移动了。`game diff` 用项目自己的加载器读取两个版本，按对象、行和字段输出场景、预制体和数据表的改动，并通过每个文件的稳定 UID 跟踪重命名。用 Markdown 生成它，并在工作流步骤中作为评论发布：

```sh
go tool game diff -format markdown origin/main..HEAD > scene-diff.md
gh pr comment "$PR_NUMBER" --body-file scene-diff.md
```

`game diff` 发现改动时以 0 退出，因此该步骤会成功；加上 `-check` 可以在存在改动时让任务失败，或传入另一个两点范围（例如 `origin/main..my-branch`）比较另一个分支。格式和退出码见 [`game diff`](cli.md#diff)。

## 持续集成

`game new` 默认写出 `.github/workflows/ci.yml`（传入 `-ci=none` 可省略）。在拉取请求以及推送到 `main` 或 `v*` 标签时，工作流并行执行两项检查：

- Linux 上的 `check` 任务：运行 `go tool game project check`、`go tool game check`、`go tool game index -check`、`go tool game assets -check`（当 `game.yaml` 定义了 `assets` 节时）和 `go tool game replay ./...`（当存在 `*.replay.yaml` 录制文件时）。
- Linux、macOS 和 Windows 上的 `test` 任务：按 `go.mod` 安装 Go 并开启模块缓存，运行 `go tool nsgo test ./...`。
- `v*` 标签上的 `release` 任务（在 `check` 和 `test` 通过后）：在 macOS 上运行 `go tool game release`，并把 `dist/` 中的发布包附加到 GitHub Release。

运行器标签默认使用 `ubuntu-latest`、`macos-latest` 和 `windows-latest`，由仓库 Actions 变量 `RUNNER_LINUX`、`RUNNER_MACOS` 和 `RUNNER_WINDOWS` 控制，团队无需改动工作流任务就能切换到自建或第三方运行器。

要将该工作流迁移到 GitLab CI、Buildkite、Woodpecker 或其他 CI 系统，按 `go.mod` 安装对应版本的 Go 工具链，缓存 Go 模块与构建缓存（`GOMODCACHE` 和 `GOCACHE`），再运行相同的 `go tool` 命令即可（`go tool game project check`、`go tool game check`、`go tool game index -check`、`go tool game assets -check`、`go tool game replay ./...`、`go tool nsgo test ./...`，以及在发布标签的 macOS 运行器上运行 `go tool game release`）。需要阻止实验性导出预设时加上 `go tool game release -strict`；不要缓存 `.nsgo/` 检查点或权限文件。

## 发布与热修复

让 `main` 持续前进，版本进入最终测试时切出发布分支，例如 `release/1.4`。为通过所有目标检查的提交打标签。紧急发布修复在该分支上完成、构建和测试，再把修复 cherry-pick 回 `main`，让下个版本也包含它。每次商店发布都增加 `game.yaml` 的 `appVersion`，保持反向 DNS `id` 不变，并让 `game release` 生成各平台包和构建元数据。

把发布说明和资源署名记录在项目中，把签名凭据放在 CI secret 或平台钥匙串中。[构建与发布](shipping.md)指南介绍各目标的签名和上传。场景合并边界和二进制锁定等待解决问题见 [#1532](https://github.com/nsgo-dev/nsgo-game/issues/1532) 和 [#1537](https://github.com/nsgo-dev/nsgo-game/issues/1537)。
