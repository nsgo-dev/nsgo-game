# NSGo Game 启动器

`apps/launcher` 和 `pkg/launcher` 提供桌面端启动器中心，用于统一管理 NSGo Game 项目、锁定的引擎工具链、Kiln 3D 建模场景、可运行示例、起始模板、离线文档与本地游戏库。

## 启动方式

可以直接运行仓库中的独立桌面应用，或通过 `game` 命令行启动：

```sh
# 独立 NSGo 桌面应用
go tool nsgo dev ./apps/launcher

# 通过 game 命令行启动
go run github.com/nsgo-dev/game/cmd/game@latest launcher
```

可选参数：

- `-view`：启动时打开的视图（`home`、`engine`、`kiln`、`demos`、`templates`、`docs`、`library`、`profile`、`plugins` 或 `settings`）。
- `-config`：带版本号的 `launcher.yaml` 配置文件路径（默认位于 `os.UserConfigDir()/nsgo-game/launcher.yaml`）。
- `-docs`：本地离线 Markdown 文档目录（例如 `docs/zh` 或 `docs/en`）。
- `-plugins-dir`：可选的本地插件扫描目录（识别包含 `launcher-plugin.yaml` 或 `plugin.yaml` 的子目录）。

## 视图与工作流

- **工作台（`home`）与项目 / 应用详情（`project`）**：统一管理 **NSGo Game 游戏项目**（`game.yaml` + `nsgo.yaml`）与独立 **NSGo App 应用**（仅含 `nsgo.yaml`）。支持按「全部 / 游戏 / NSGo App」筛选，自动解析 `game.yaml`、`nsgo.yaml`、`go.mod` 与 `go.work`，可从 27 个游戏模板或 7 个官方 `nsgo init` 应用模板（`go`、`desktop`、`notes`、`tabs`、`fetch`、`server-todolist`、`tsx`）在原生文件夹选择器选定的位置新建项目（新应用依赖所选的已发布引擎；选本地源码仓库时依赖最新发布版并加一条指向该仓库的 `replace`；应用加入列表后在后台运行 `go mod tidy`，离线时照样创建成功，只在日志里记下 tidy 失败），支持对 NSGo App 真实启动/终止进程组 `nsgo dev`、运行 `nsgo check`、切换 `dev.target`（`native`/`web`/`ios_simulator`/`android`），触发真实 `nsgo build -target` 构建（`macos_arm64`/`windows_x64`/`linux_x64`/`web`/`android_arm64`/`ios`）、通过 `go get` / `go mod edit -replace` + `go mod tidy` 切换项目锁定的引擎版本、运行 `game release` / `nsgo build` 发布构建，以及拉起独立进程的真实场景编辑器（`game editor <dir>`，自动探测项目自定义 `cmd/editor` 或 `-tags gameeditor`）。
- **引擎（`engine`）**：真实扫描本机 `GOMODCACHE`、`engineDir` 与 `launcher.yaml` 中持久化的本地源码仓库（`localEngines`），探测本机真实可用的构建目标工具链（`go`、`clang`/`xcode-select`、`xcrun --sdk iphoneos`、`ANDROID_HOME`/`adb`），通过 `go list -m -versions` 拉取 Stable / RC / Beta / Nightly 线上版本，通过 `go mod download` 真实下载安装，把 Stable、RC、Beta 版本与本地源码仓库排在 Nightly 伪版本之前（伪版本以紧凑形式显示，如 `v0.5.1-nightly.20261208 (f98798a)`），校验并添加本地 NSGo Git 源码构建，安全卸载缓存版本，并用 `go tool nsgo check` 复查项目兼容性。
- **建模（`kiln`）**：在 21 节点大纲中浏览 Kiln `.scene.yaml` 结构并孤立查看对象，切换渲染 / 白模 / 法线 / 线框着色、场景相机 / 环绕视角与骨骼网格叠加，拖动 24 帧时间轴，调用真实 `kiln` CLI 并将实时日志输出到底部抽屉。视图会列出工作台项目和仓库示例中的 `.scene.yaml` 文件，并可一键安装 `kiln` CLI（存在同级 `kiln-app` 仓库时从它安装，否则运行 `go install github.com/nsgo-dev/kiln-app/apps/kiln/cmd/kiln@latest`）。未安装 CLI 时，渲染、烘焙和导出 glTF 回退到 `game render`、`game bake lightmaps` 和 `game export glb`，在场景所属项目的根目录（最近的含 `game.yaml`、`nsgo.yaml` 或 `go.mod` 的目录）中运行；新建资产会写入 `<项目>/assets/<类型>/<类型>.scene.yaml`，包含相机、主光源和一个方块网格，且不会覆盖已有文件。
- **示例（`demos`）**：按分类筛选内置示例（`Cave Run`、`CryptQuest`、`Starburst`、`SlideGem`、`Lantern 3D`、`Fountain`），支持在本地通过 `go tool nsgo dev` 原生运行示例，并逐步阅读与离线文档联动的源码导读。
- **模板（`templates`）**：按分类（`2D`、`3D`、`联网`、`移动 / 竖屏`）浏览 `template/` 下的全部 27 个起始模板并一键新建项目。
- **文档（`docs`）**：阅读按版本组织的离线文档，支持一键复制终端命令、页内大纲定位，并在配置 `-docs` 时直接读取本地 Markdown 摘录。
- **游戏库（`library`）**：管理已安装、我发布与收藏的游戏，支持下载队列暂停/继续、更新状态与详情页浏览。
- **插件（`plugins`）**：统一管理内置、编译期 Go、推荐市场与本地目录插件（支持 `launcher-plugin.yaml` 与 `plugin.yaml`），支持权限同意授权、内联类型化配置持久化到 `launcher.yaml`、一键安装推荐插件以及探查工作台项目的 `game.yaml` 插件列表。已启用的插件可扩展自定义侧栏视图（`Views`）、命令面板命令（`Commands`）、项目详情操作（`ProjectActions`）、底部状态栏项（`StatusItems`）、起始模板（`Templates`）与生命周期事件钩子（`OnEnable`、`OnDisable`、`OnEvent`）。插件显示的每段文本都有可选的英文版本，启动器为英文时使用，为空时回退到默认文本：`Plugin` 上的 `NameEN` 与 `DescriptionEN`，`PluginView` 上的 `TitleEN`，`PluginCommand` 上的 `TitleEN` 与 `SubtitleEN`，`PluginProjectAction` 上的 `LabelEN`，`PluginSettingField` 上的 `LabelEN` 与 `DescriptionEN`；`launcher-plugin.yaml` 清单用 `nameEN`、`descriptionEN`、`titleEN`、`subtitleEN` 与 `labelEN` 设置同样的英文版本（见[文件格式](formats.md)）。内置插件与市场插件的这些文本都带英文版本。
- **个人中心（`profile`）与设置（`settings`）**：编辑开发者资料，切换界面语言（`zh-CN`、`zh-TW`、`en`、`ja`），配置默认构建目标、并行任务数、Kiln 预览参数、本地插件目录、存储路径与账号连接。

## 快捷键

| 快捷键 | 功能 |
| --- | --- |
| `Cmd+K` / `Ctrl+K` | 打开或关闭命令面板 |
| `Cmd+N` / `Ctrl+N` | 打开新建项目对话框 |
| `Esc` | 关闭当前弹窗、浮层或菜单 |

## 嵌入与配置

`pkg/launcher` 是实验性 Go 包（`github.com/nsgo-dev/game/pkg/launcher`）。用户级状态保存在严格校验、确定性输出的 YAML 配置文件中（`launcher.yaml`，`version: 1`，详见[文件格式](formats.md)）：

```go
package main

import (
	"fmt"

	"github.com/nsgo-dev/game/pkg/launcher"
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
