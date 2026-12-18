---
title: NSGo 启动器
description: 用一个桌面应用管理项目、引擎版本、模板和游戏。
group: 工具与工作流
order: 109
---

`apps/launcher` 和 `pkg/launcher` 提供统一底座的桌面端启动器，将 **NSGo App**（`mode: app`）与 **NSGo Game**（`mode: game`）隔离为两个独立的工作模式：共享底层 NSGo SDK/工具链管理、构建日志、插件宿主与亮暗主题，同时确保纯应用开发界面不被游戏专属功能干扰。

## 启动方式

可以直接运行仓库中的独立桌面应用，或通过 `game` 命令行启动：

```sh
# 独立 NSGo 桌面应用
go tool nsgo dev ./apps/launcher

# 通过 game 命令行启动
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest launcher
```

可选参数：

- `-view`：启动时打开的视图（`home`、`engine`、`kiln`、`demos`、`templates`、`docs`、`library`、`profile`、`plugins` 或 `settings`）。
- `-config`：带版本号的 `launcher.yaml` 配置文件路径（默认位于 `os.UserConfigDir()/nsgo-game/launcher.yaml`）。
- `-docs`：本地离线 Markdown 文档目录（例如 `docs/public/zh` 或 `docs/public/en`）。
- `-plugins-dir`：可选的本地插件扫描目录（识别包含 `launcher-plugin.yaml` 或 `plugin.yaml` 的子目录）。

## 视图与工作流

- **工作模式隔离（`mode: app` / `mode: game`）**：可在左侧栏顶部一键切换「应用」与「游戏」模式（持久化在 `launcher.yaml`）。纯 **App 模式**自动隐藏建模、示例、游戏库、游戏资产市场与下载状态栏，仅展示 7 个官方 `nsgo init` 应用模板、`NSGo` SDK 版本以及 NSGo App 参考文档；**Game 模式**完整启用游戏工作台、Kiln 建模、示例、27 个游戏模板、游戏库与插件市场，并在版本管理中将 `NSGo Game` 与 `NSGo SDK` 分组展示。
- **工作台（`home`）与项目 / 应用详情（`project`）**：在 App 模式管理独立 **NSGo App**（`nsgo.yaml`），在 Game 模式管理 **NSGo Game 游戏项目**（`game.yaml` + `nsgo.yaml`）。自动解析 `game.yaml`、`nsgo.yaml`、`go.mod` 与 `go.work`，可从带示意图预览的模板在原生文件夹选择器选定的位置新建项目（新应用依赖所选的已发布引擎；选本地源码仓库时依赖最新发布版并加一条指向该仓库的 `replace`；应用加入列表后在后台运行 `go mod tidy`，离线时照样创建成功，只在日志里记下 tidy 失败），支持对 NSGo App 真实启动/终止进程组 `nsgo dev`、运行 `nsgo check`、切换 `dev.target`（`native`/`web`/`ios_simulator`/`android`），触发真实 `nsgo build -target` 构建（`macos_arm64`/`windows_x64`/`linux_x64`/`web`/`android_arm64`/`ios`）、通过 `go get` / `go mod edit -replace` + `go mod tidy` 切换项目锁定的引擎版本、运行 `game release` / `nsgo build` 发布构建，以及拉起独立进程的真实场景编辑器（`game editor <dir>`，自动探测项目自定义 `cmd/editor` 或 `-tags gameeditor`）。
- **SDK / 引擎（`engine`）**：真实扫描本机 `GOMODCACHE`、`engineDir` 与 `launcher.yaml` 中持久化的本地源码仓库（`localEngines`），探测本机真实可用的构建目标工具链（`go`、`clang`/`xcode-select`、`xcrun --sdk iphoneos`、`ANDROID_HOME`/`adb`），通过 `go list -m -versions` 拉取 Stable / RC / Beta / Nightly 线上版本（App 模式仅展示 `NSGo` SDK，Game 模式将 `NSGo Game` 与 `NSGo SDK` 清晰分组），通过 `go mod download` 真实下载安装，把 Stable、RC、Beta 版本与本地源码仓库排在 Nightly 伪版本之前（伪版本以紧凑形式显示，如 `v0.5.1-nightly.20261208 (f98798a)`），校验并添加本地 NSGo Git 源码构建，通过确认弹窗安全卸载缓存版本，并用 `go tool nsgo check` 复查兼容性。
- **建模（`kiln`）**：在 21 节点大纲中浏览 Kiln `.scene.yaml` 结构并孤立查看对象，切换渲染 / 白模 / 法线 / 线框着色、场景相机 / 环绕视角与骨骼网格叠加，拖动 24 帧时间轴，调用真实 `kiln` CLI 并将实时日志输出到底部抽屉。视图会列出工作台项目和仓库示例中的 `.scene.yaml` 文件，并可一键安装 `kiln` CLI（存在同级 `kiln-app` 仓库时从它安装，否则运行 `go install github.com/nsgo-dev/kiln-app/apps/kiln/cmd/kiln@latest`）。未安装 CLI 时，渲染、烘焙和导出 glTF 回退到 `game render`、`game bake lightmaps` 和 `game export glb`，在场景所属项目的根目录（最近的含 `game.yaml`、`nsgo.yaml` 或 `go.mod` 的目录）中运行；新建资产会写入 `<项目>/assets/<类型>/<类型>.scene.yaml`，包含相机、主光源和一个方块网格，且不会覆盖已有文件。内置示例场景随 `github.com/nsgo-dev/nsgo-game/pkg/launcher/launcherassets` 模块分发，其中 `CREDITS.md` 列出每个第三方模型的作者与许可证。
- **示例（`demos`）**：按分类筛选内置示例（`Cave Run`、`CryptQuest`、`Starburst`、`SlideGem`、`Lantern 3D`、`Fountain`），支持在本地通过 `go tool nsgo dev` 原生运行示例，并逐步阅读与离线文档联动的源码导读。
- **模板（`templates`）**：按分类（`2D`、`3D`、`联网`、`移动 / 竖屏`）浏览 `template/` 下的全部 27 个起始模板并一键新建项目。
- **文档（`docs`）**：阅读按版本组织的离线文档，支持一键复制终端命令、页内大纲定位，并在配置 `-docs` 时直接读取本地 Markdown 摘录。
- **游戏库（`library`）**：管理已安装、我发布与收藏的游戏，支持下载队列暂停/继续、更新状态与详情页浏览。从「社区」视图安装的游戏按 `<gamesDir>/.nsgo-library/` 下的记录列出（格式见格式参考中的 `launcher#library-install`），可像其他本地游戏一样从游戏库启动。
- **社区（`community`）**：浏览 [awesome-nsgo](https://awesomensgo.dev) 收录的社区 NSGo 应用（App 模式）与游戏（Game 模式），可按平台与原生构建筛选，并打开项目详情页。**克隆并导入工作台**会运行 `git clone --depth 1` 并把检出目录导入工作台。**下载**会解析项目最新的 GitHub Release（最新版本没有桌面安装包时回退到近期版本），按本机系统与架构挑选安装包；下载长度与 Release 不符，或摘要与发布的 `<asset>.sha256` 不符时拒绝安装；支持把 `.dmg`、`.zip`、`.tar.gz` / `.tgz`、`.AppImage` 或单个可执行文件安装到 `gamesDir`。安装程序包（`.msi`、setup `.exe`、`.pkg`、`.deb`、`.rpm`）不会被安装。这些都是第三方二进制，启动器既不签名也不审核。在 macOS 上，已安装在 `/Applications` 或 `~/Applications` 中的应用可直接从社区页打开。
- **组件（`components`）**：浏览 NSGo 组件注册表（来自 `nsgo add -list` 的可复制组件）、awesome-nsgo UI 套件与模块，可按类别（`component`、`ui`、`module`）与形态（`go`、`tsx`）筛选，并查看 README 详情页。对选定的工作台项目，会扫描 `nsgo-copy.yaml` 记录与 `go.mod` 依赖以标记已安装项，并对该项目运行 `go tool nsgo add`、`remove` 与 `diff`。
- **插件与市场（`plugins`）**：内置直接对接 `pkg/tooling/library` 的去中心化**插件市场**（支持通过 HTTPS、本地回环 HTTP 或本地目录拉取 `library.v1`/`library.v2` 索引），支持在 `launcher.yaml` 中持久化管理官方与自定义 `librarySources` 索引源、展示官方/已审核/社区信任徽章、校验 Ed25519 发布者签名与 SHA-256 摘要（`VerifyInProject` + `Fetch`），原子安装/更新/卸载资产包、编辑器扩展包与模板包到工作台游戏项目（`PlanInstall`/`PlanRemove`，失败自动回滚）、通过 `game plugin add`/`remove`/`sync` 管理项目级 Go 插件、支持一键新建声明式 `launcher-plugin.yaml` 或 `game plugin new`（Go / 脚本 Mod）插件脚手架，并统一管理内置、官方可选与本地插件的权限授权与类型化配置。已启用的插件可扩展自定义侧栏视图（`Views`）、命令面板命令（`Commands`）、项目详情操作（`ProjectActions`）、底部状态栏项（`StatusItems`）、起始模板（`Templates`）与生命周期事件钩子（`OnEnable`、`OnDisable`、`OnEvent`）。插件显示的每段文本都有可选的英文版本，启动器为英文时使用，为空时回退到默认文本：`Plugin` 上的 `NameEN` 与 `DescriptionEN`，`PluginView` 上的 `TitleEN`，`PluginCommand` 上的 `TitleEN` 与 `SubtitleEN`，`PluginProjectAction` 上的 `LabelEN`，`PluginSettingField` 上的 `LabelEN` 与 `DescriptionEN`；`launcher-plugin.yaml` 清单用 `nameEN`、`descriptionEN`、`titleEN`、`subtitleEN` 与 `labelEN` 设置同样的英文版本（见[文件格式](formats.md)）。内置插件与市场插件的这些文本都带英文版本。
- **个人中心（`profile`）与设置（`settings`）**：编辑开发者资料，切换外观主题（`light`、`dark`、`system`，也可在顶部栏一键切换），切换界面语言（`zh-CN`、`zh-TW`、`en`、`ja`），配置默认构建目标、并行任务数、Kiln 预览参数、本地插件目录、存储路径与账号连接。

## 快捷键

| 快捷键 | 功能 |
| --- | --- |
| `Cmd+K` / `Ctrl+K` | 打开或关闭命令面板 |
| `Cmd+N` / `Ctrl+N` | 打开新建项目对话框 |
| `Esc` | 关闭当前弹窗、浮层或菜单 |

## 嵌入与配置

`pkg/launcher` 是实验性 Go 包（`github.com/nsgo-dev/nsgo-game/pkg/launcher`）。用户级状态保存在严格校验、确定性输出的 YAML 配置文件中（`launcher.yaml`，`version: 1`，详见[文件格式](formats.md)）：

```go
package main

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
)

func main() {
	raw := []byte("version: 1\nlanguage: en\nstartPage: home\ndefaultEngine: v0.5.0\n")
	cfg, err := launcher.ParseConfig(raw)
	if err != nil {
		panic(err)
	}
	l := launcher.New(launcher.Options{StartView: launcher.ViewHome})
	if err := l.RegisterPlugin(launcher.Plugin{
		ID:             "hello-ext",
		Name:           "Hello Extension",
		API:            launcher.PluginAPIVersion,
		DefaultEnabled: true,
		Commands: []launcher.PluginCommand{
			{ID: "hello.ping", Title: "Say Hello", Run: func(l *launcher.Launcher) { l.Flash("hello") }},
		},
	}); err != nil {
		panic(err)
	}
	fmt.Println(cfg.Version, l.View(), l.DefaultEngineID(), len(l.Plugins()))
}
```
