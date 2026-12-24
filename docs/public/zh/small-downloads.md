---
title: 更小的下载与更快的启动
description: 把资源拆分成组，让首屏更快加载。
group: 构建与发布
order: 155
---

在手机、Web 与小游戏平台上，控制下载体积和缩短首屏启动时间最有效的方式，是尽早做好结构取舍：哪些文件留在 Go 二进制之外、首个资源组有多小、音频如何编码，以及 Web 发布包如何缓存与分发。

## 将运行时资源放在 `resources/`，而不是 `//go:embed`

把运行时图片、精灵图集、地图、模型、声音与数据表放在 `resources/` 中，并通过 `"asset:"` URI 引用。`assets.Manager` 在所有目标平台上默认经由 `core.Scope.ReadAsset` 读取 `"asset:"` URI，而不把它们打进二进制：

- **`resources/` 中的文件** 位于 Go 二进制之外。在 Web 上，浏览器会在 `.wasm` 模块启动后按需拉取每个文件；场景结束时调用 `Manager.ReleaseGroup` 即可释放已解码资源。
- **使用 `//go:embed` 嵌入的文件**（或通过 `assets.WithFS(embedFS)` 挂载的文件）会被编译进 Go 二进制本身。在 Web 上，它们会增大首帧之前必须下载完成的 `.wasm` 体积，并且其原始字节会在整个会话期间常驻内存。

只把资源加载器启动前就必须绘制的极小文件交给 `//go:embed`，例如加载画面标志或很小的位图标题字体（如 Cave Run 在 `examples/caverun/assets.go` 中的做法）。

## 用 `assets.LoadingScreen` 加载精简的首个资源组

在 `assets.Manager` 上按场景拆分命名资源组。首个资源组只放标题画面或首个可玩帧必须的资源，在加载期间挂载 `assets.LoadingScreen`，就绪后再在后台启动后续资源组：

```go
ready := core.NewSignal(cx, false)
mgr := assets.NewManager(cx)

mgr.Group("title").
	AddImage("logo", core.Src("asset:ui/logo.png"))
mgr.Group("level1").
	AddAtlas("hero", "asset:hero.json", core.Src("asset:hero.png")).
	AddSound("jump", audio.Source{URI: "asset:sounds/jump.wav"})

return core.Show{
	When: ready.Get,
	Then: func(*core.Scope) core.Node {
		return titleView(mgr)
	},
	Else: func(*core.Scope) core.Node {
		return assets.LoadingScreen{
			Manager: mgr,
			Group:   "title",
			Title:   "Loading",
			OnReady: func() {
				ready.Set(true)
				mgr.LoadGroup("level1", nil) // 在后台预加载下一场景
			},
		}
	},
}
```

- 在 `assets.LoadingScreen` 上设置 `View: func(progress float64, err error) core.Node`（或配合 `assets.LoadingView` 在 `assets.LoadingScreenProps` 上设置 `Render`），即可用自定义品牌加载界面替换默认进度条。
- 自定义进度显示可读取 `Group.Progress()`（在首个资源加载完成后也可结合 `Group.ByteProgress()`）。
- 离开场景时调用 `mgr.ReleaseGroup("level1")`，避免已解码的音效、图集与自定义资源持续占用内存。

## 把桌面专用与可选内容移出基础包

默认情况下，`resources/` 下的所有文件都会随发布包一起打包。裁剪移动端玩家或首次访问者无需立刻下载的内容：

- **在移动端排除桌面专用文件**：在 `nsgo.yaml` 中配置 `mobile.exclude_resources`（路径相对于 `resources/`，可匹配单个文件或目录前缀）：

```yaml
mobile:
  exclude_resources:
    - desktop/
    - hd_cutscenes/
```

- **将可选章节、扩展内容或大型资源包做成 DLC**，不要把所有关卡都塞进首次下载。使用 `go tool game dlc build` 构建确定性的签名 ZIP 资源包，上传前用 `go tool game dlc verify` 校验哈希与 Ed25519 签名，在运行时通过 `pkg/assets/remote` 的 `remote.NewDLCManager`（`FetchGroup`）按需拉取；见[可下载资源包（DLC）](assets.md#可下载资源包dlc)。
- **按需流式加载单个远程资源**：使用 `pkg/assets/remote` 的 `remote.With` 与内容寻址清单，配合 `remote.DirCache`（带 LRU 配额淘汰）或在 Web 上使用 `remote.MemoryCache`；见[远程资源](assets.md#远程资源)。

## Web 分发：压缩、`web.offline` 与下载进度条

Web 启动包含两个加载阶段，NSGo 为这两个阶段分别提供了控制手段：

1. **Go 启动之前（下载并编译 `.wasm`）**：
   - `nsgo build -target web` 会在带哈希的 `.wasm` 模块旁写出预压缩的 Brotli（`.wasm.br`）与 gzip（`.wasm.gz`）副本。配置静态托管服务或 CDN，在响应 `.wasm` 请求时返回压缩副本并设置 `Content-Type: application/wasm`、对应的 `Content-Encoding` 与 `Vary: Accept-Encoding`，让浏览器流式编译更小的载荷（详见[托管与嵌入](shipping.md#托管与嵌入)）。
   - 在 `nsgo.yaml` 中启用 `web.offline: true`，生成带完整性校验的 Service Worker（`nsgo-sw.js`），在首次启动后缓存整个发布版本，使再次打开时无需重新下载未变更文件即可快速启动：

```yaml
web:
  offline: true
  host: web/host.js    # 可选：导出 onProgress({ loaded, total }) 以替换下载进度条
```

   - 在 `.wasm` 模块下载期间，NSGo 的加载器（`nsgo.js`）会自动插入一个 `<progress class="nsgo-load-progress">` 进度条。要在游戏独立页面中替换它，可在 `nsgo.yaml` 中用 `web.host` 指定一个导出 `onProgress(state)` 的 JavaScript 模块（下载过程中传入 `{ loaded, total }`，未知解码大小时 `total` 为 `null`，启动结束时传入 `null` 以清理界面）。当使用 `mount(element, url, options)` 将游戏嵌入其他页面时，直接传入 `options.onProgress` 即可。
2. **Go 启动之后（加载首个资源组）**：
   - 为首个资源组挂载 `assets.LoadingScreen`（或 `assets.LoadingView`），并通过 `LoadingScreen.View`（或 `LoadingScreenProps.Render`）替换默认进度界面。

## 在 `game assets` 中选择音频格式与采样率

NSGo 支持 **WAV**、**AAC（`.m4a`）** 与 **MP3**，[sound](sound.md#ogg-vorbis) 还能自行解码 **Ogg Vorbis**。未压缩的立体声 44.1 kHz WAV 背景音乐往往是游戏包里最大且最容易避免的体积开销。在 `game.yaml` 的 `assets.audio` 中（或单个 WAV 旁的 `*.import.yaml` 伴随文件中）配置转换与响度归一化，让 `go tool game assets` 自动处理音频：

```yaml
assets:
  audio:
    - in: music/theme.wav
      out: resources/audio/theme.m4a
      format: aac       # 背景音乐和长环境音使用 aac 或 mp3
      rate: 44100
      channels: 2
      bitrate: 128      # aac 与 mp3 的比特率（kbps，默认 128）
      rmsDB: -14        # 响度归一化（与 peakDB 二选一）
    - in: sfx/jump.wav
      out: resources/audio/jump.wav
      format: wav       # 需要即时播放或循环点的短音效可保留低采样率单声道 WAV
      rate: 22050
      channels: 1
      peakDB: -1
```

背景音乐与环境音应优先使用压缩的 `aac`（`.m4a`）或 `mp3`；需要即时触发或带循环点的短音效可使用单声道、较低采样率的 `wav`（`rate: 22050`、`channels: 1`）。带循环的声音也可以压缩：`game assets` 会把循环点记录在生成的清单里。

## 发布前检查包体积预算

从项目初期就把体积增长纳入检查，避免临近提审才发现超标：

- 在 `game.yaml` 中声明 `export.budgets.downloadSizeMB`，让编辑器的 Build and Release 界面在构建后对照目标上限检查包体积。
- 在本地构建与 CI 中对 `.wasm`、`.aab`、`.apk` 与 `.ipa` 运行 `go tool game size`（或在游戏自己的模块中运行 `go run github.com/nsgo-dev/nsgo-game/cmd/game size`）：

```sh
go tool game size -kind wasm -budget tools/benchmarks/web-budget.json -markdown
go tool game size -kind aab -budget-mb 20 -abi-budget-mb 12 path/to/MyGame.aab
go tool game size -kind ipa -budget-mb 25 path/to/MyGame.ipa
```

每份报告都会按内容分类列出压缩与未压缩字节数、Android 各 ABI 原生库大小以及体积最大的文件，让每个新增资源组或依赖的成本一目了然。结合[启动计时](gamedebug.md#启动计时)一起使用，可以持续跟踪 Go 包初始化之后的启动耗时。

完整 API 与发布检查见[资源](assets.md)、[构建与发布](shipping.md)、[命令行](cli.md#assets)和[包体积预算](package-size-budgets.md)。
