# 在线试玩

[在线试玩](https://nsgo.games/zh/playground/)页面在浏览器中运行本仓库的示例（使用 NSGo 的 Web 目标构建），旁边并排展示其 YAML 数据文件与 Go 源码。你可以直接在页面中编辑示例的 YAML 数据文件，点击 **运行** 让游戏带着你的修改重新加载，并复制包含修改内容的分享链接——无需编译 Go，也不会向服务器发送任何数据。修改 Go 代码仍使用下文介绍的本地 `go tool nsgo dev -target web` 工作流。

## 在浏览器中

每个示例都有自己的页面，例如 `/zh/playground/caverun/`，分享这个地址即可。页面上有：

- **游戏**：按下 **运行** 后才加载。它的 WebAssembly 约 15–25 MB，在此之前不会下载任何内容。重载契约是确定性的：首次 **运行** 使用 run 1，每次 **应用并运行** 或 **重新开始** 都会递增 run key 并重新创建 iframe。点击游戏画面即可用键盘操作，**在新标签页中打开** 会在单独的页面中运行当前构建（包含已应用的自定义 YAML）。
- **可编辑 YAML 与只读 Go 源码**：每个文件一个标签页，先是可编辑的 YAML 数据文件（`vars.yaml`、`game.yaml`、`controls.touch.yaml`），接着是示例的 main 包（不含测试）与 `nsgo.yaml`。每个文件都链接到它在 GitHub 上的位置。

### 编辑 YAML 数据文件

每个在线试玩示例都将玩法调优参数存放在版本 1 的 `vars.yaml`（`https://nsgo.games/schemas/vars.v1.json`）中，同时提供 `game.yaml`（`game.v2.json`）和（如有）`controls.touch.yaml`（`touchlayout.v1.json`）：

- **实时校验**：按下 **运行**（或 **应用并运行**，或在编辑器中按 `Cmd/Ctrl+Enter`）前，页面会用已发布的 JSON Schema 和 `vars.yaml` 语义规则校验所有可编辑 YAML 文件。
- **内联 `file:line` 错误提示**：如果文件存在 YAML 语法错误、重复键、未知字段、错误版本号、类型不匹配或超出范围的默认值，页面会以 `loaderr` 格式内联显示文件名、行号、列号、问题与修复建议，同时**保留上一次正常运行的游戏继续运行**，直到错误修复。
- **重置**：点击 **重置** 可将所有可编辑 YAML 标签页恢复为默认值。

### 可分享链接

点击 **分享链接**（或带着修改点击 **运行**）时，页面会只取修改过的可编辑 YAML 文件，使用原始 deflate（`deflate-raw`）压缩并以 base64url 编码存入 URL 片段（`#file=vars.yaml&edit=v1.<payload>`），原地更新地址栏且不新增浏览历史，也不会发送到任何服务器。在新标签页打开该链接时会自动还原编辑过的文件。像 `#game.go` 这样的普通文件片段仍可直接选中对应只读标签页。超长或损坏的片段会给出提示并安全回退到默认文件。

### 在手机上游玩

在触屏设备（`pointer: coarse`）上，舞台会显示 **全屏游玩** 按钮，并将操作提示替换为触控提示：

- **全屏与全视口覆盖层**：按下 **全屏游玩** 会优先对舞台调用原生元素全屏（Android Chrome 等支持的浏览器），并在允许时将屏幕锁定到示例期望的方向。在不支持元素全屏的浏览器（例如 iPhone Safari）上，舞台会以固定全视口（`100dvh`）覆盖层打开，并附带 **退出** 按钮。
- **防止误滚动**：在移动游玩模式下，页面滚动会被锁定（`overflow: hidden` 与 `overscroll-behavior: none`），舞台也会启用 `touch-action: none`，确保在虚拟按键或棋盘上拖动拇指时既不会滚动页面，也不会取消触控。
- **旋转提示**：每个试玩示例都在 `apps/website/src/content/playground.ts` 中声明期望的屏幕方向（`landscape`、`portrait` 或 `any`）。当屏幕方向不匹配且无法锁定方向时，界面会提示旋转手机（也提供继续游玩的选项）。

## 覆盖层契约

站点是托管在 GitHub Pages 上的静态站点，不会在浏览器中编译 Go 代码。页面通过版本化的覆盖层契约，在 Go WebAssembly 读取配置之前将编辑过的 YAML 文件传入同源 iframe（`/play/<id>/`）：

1. 在挂载 `<iframe src="/play/<id>/?overlay=<token>">` 之前，页面将 `{ version: 1, example: "<id>", files: { ... } }` 注册到同源父窗口注册表（`window.__nsgoPlaygroundOverlays[token]`），并同步写入 `sessionStorage` 的 `nsgo-playground-overlay:<token>`（使 **在新标签页中打开** 也能带上同样的修改）。
2. 示例启动时调用 `assets.WebOverlay("<id>")`（位于 `pkg/assets`），同步读取经校验的 `?overlay=<token>` 对应的覆盖层（强制校验相对路径与体积上限），通过 `assets.ReadOverlayFile` 覆盖 `vars.yaml`、`game.yaml` 与 `controls.touch.yaml`，并将该覆盖层通过 `assets.WithOverlay` 交给 `assets.Manager`，使资源加载优先读取覆盖层。
3. 加载完成后，示例调用 `assets.ReportWebOverlay` 将 `{ type: "nsgo:playground-status", version: 1, example, token, applied, error }` 上报给父页面（写入 `window.__nsgoPlaygroundStatus` 并发送同源 `postMessage`）。若 Go 侧产生 `*loaderr.Error`，页面会内联显示该错误，同时构建安全回退到内置默认值。

## 在本机修改 Go 代码

修改 Go 代码需要 Go 编译器和 NSGo 开发服务器。安装 Go 1.27 或更高版本后，克隆仓库，并用 Web 目标的开发服务器启动示例：

```sh
git clone https://github.com/nsgo-dev/game.git
cd game/examples/caverun
go tool nsgo dev -target web
```

它会在浏览器（Chrome 和 Safari 均可）中打开游戏，每次保存示例或根模块（`pkg/`）中的文件时都会重新构建并重新加载；示例通过仓库中的 `go.work` 使用本仓库模块。构建失败时，错误会显示在游戏上方，直到下次保存构建成功。去掉 `-target web`，示例会作为原生应用运行，同样会重新加载。

## 构建是怎样生成的

在仓库根目录运行 `bun run --cwd apps/website playground`，它会用 `go tool nsgo build -target web` 把每个示例构建到示例自己的 `dist/playground/` 中，再把生成的站点复制到 `apps/website/public/play/<id>/`（该目录被 Git 忽略）。网站在 `/play/<id>/` 提供这个目录，每个示例的页面在框架中显示它。`bun run --cwd apps/website playground caverun` 只构建一个示例。

网站的工作流会先安装 Go 并运行它，再构建站点；推送到 `main`，以及修改站点、示例或引擎包的拉取请求都会触发。在 CI 中缺少构建会让站点构建失败，因此部署不会发布没有游戏的页面；在本地没有构建时运行 `bun run --cwd apps/website build` 只会给出警告，示例页面会显示生成其构建的命令。

## 添加示例

1. 把示例放在 `examples/<id>/` 下，包含 `nsgo.yaml`、`game.yaml`、可编辑的 `vars.yaml` 以及通过 `assets.WebOverlay("<id>")` 读取 YAML 且能为 Web 目标构建的 main 包，并在 `go.work` 中加入它。
2. 在 `apps/website/src/content/playground.ts` 的 `PLAYGROUND_IDS` 中加入 `<id>`，并在 `PLAYGROUND_ENTRIES` 中声明它期望的手机方向 `orientation`。
3. 在 `apps/website/src/content/showcase.ts` 中为它添加一个条目，在线试玩页面会显示其中的中英文标题和描述。
