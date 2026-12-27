---
title: assets
description: 按组加载图片、声音和模型并显示进度，按需流式加载。
group: 核心概念
order: 26
---

关于 `resources/`、嵌入式启动文件和首个加载资源组之间的取舍，请参见[更小的下载与更快的启动](small-downloads.md)。

`game/assets` 在后台 goroutine 异步加载精灵图集、音效、图片、原始字节与自定义游戏数据而不阻塞显示帧，按场景组织成带响应式进度的资源组，在场景结束时统一释放，并提供开箱即用的 `LoadingScreen` 组件。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/assets"
```

`Manager` 与 `Group` 的方法均在引擎 goroutine 上调用；文件读取与解析在后台执行，并通过 `core.Scope.Post` 回到引擎 goroutine，确保动画与 `gameloop.Loop` 不会卡顿。

资源组清单是有版本的 `assets/groups.yaml` 文件。`assets.ParseGroups` 与 `assets.EncodeGroups` 会校验并往返读写资源组，资源组用相对路径的 include 和 exclude glob 选择构建资源，并用 labels 让游戏按逻辑集合请求资源。解析器会拒绝未知字段、重复的组名、同一组内重复的标签，以及格式错误或不是资源目录内规范相对路径的 glob；不同的组可以共用标签。glob 按 `path.Match` 的规则逐段匹配路径，单独一段 `**` 可匹配任意层文件夹。

`Manager.LoadGroupsFile(f, fsys)` 列出构建资源目录 `fsys`，为清单中的每个组注册一个 `Group`，组内每个选中的文件以原始字节保存，地址为 `asset:<path>`（`Group.Bytes`、`Manager.Bytes`）。在无法列出资源的平台上（例如 Web），`LoadGroupsFileURIs(f, genassets.All)` 使用生成的资源包中的列表；该包同时把清单嵌入为 `GroupsYAML`，若其中某个 glob 匹配不到任何资源，`go tool game assets` 会失败。glob 匹配不到任何构建资源，或某个组被 exclude 排除到一个文件不剩时，注册会失败并报出该组的名字。`Manager.LoadLabel` 把带某个标签的所有组作为一个 `GroupSet` 加载，提供合并后的 `Progress`、`Done` 和 `Err`。两个已加载标签共用的组只加载一次，直到最后一个 `GroupSet.Release` 才释放；两个组都选中的文件只读取一次并共享：

```go
f, err := assets.ParseGroups([]byte(genassets.GroupsYAML))
if err == nil {
	err = mgr.LoadGroupsFileURIs(f, genassets.All)
}
level1 := mgr.LoadLabel("level1", func(err error) { /* 开始关卡 */ })
// 关卡结束时：
level1.Release()
```

## 创建 Manager 并定义资源组

在 `*core.Scope`（通常是游戏根组件的作用域）下创建 `Manager`。不传任何选项时，`"asset:"` URI 会通过 `core.Scope.ReadAsset` 读取应用打包的 `resources/` 目录，与图片（`core.Src("asset:...")`）和声音（`audio.Source{URI: "asset:..."}`）在所有目标平台上遵循同一规则（在 Web 上按需获取，无需嵌入二进制）：

```go
mgr := assets.NewManager(cx)

// 按场景注册命名资源组（全部从 resources/ 加载）
level1 := mgr.Group("level1").
	AddAtlas("hero", "asset:hero.json", core.Src("asset:hero.png")).
	AddSound("jump", audio.Source{URI: "asset:sounds/jump.wav"}).
	AddImage("bg", core.Src("asset:bg.png")).
	AddCustom("map", "asset:maps/level1.tmj", parseMap, nil)
```

需要覆写 `"asset:"` 字节读取来源时，可传入 `assets.WithFS(fsys)` 使用 `embed.FS` 或 `os.DirFS`（例如嵌入二进制的少量首屏资源，或在 `game dev` 下使用 `os.DirFS(hotreload.DevAssetsDir())`），或传入 `assets.WithReadAsset(fn)` 接入自定义存储。大部分运行时资源应放在 `resources/` 而非 `//go:embed`：嵌入的文件会编进二进制本身，在 Web 上不仅要在首帧之前全部下载完成，还会贯穿整个会话常驻内存；而 `resources/` 中的文件按需加载，并可在所属资源组释放时回收。

`*Group` 支持的链式添加方法：

| 方法 | 加载内容 |
| --- | --- |
| `AddAtlas(name, jsonURI, img)` | 后台读取并用 `sprite.LoadAtlas` 解析，若 `img` 为 URI 则同时预取图片；通过 `WithAtlasScale` / `SetAtlasScale` 请求缩小比例且变体存在时解析 `name@<s>x`，否则回退到完整图集。 |
| `AddSound(name, src)` | 通过 `audio.LoadSound` 解码短音效。 |
| `AddImage(name, src)` | 通过 `core.Scope` 的图片加载器预取 URI 图片源。 |
| `AddBytes(name, uri)` | 后台读取 `uri` 的原始字节。 |
| `AddCustom(name, uri, parse, release)` | 后台读取并调用 `parse` 解析；释放资源组或取消加载时调用 `release(val)`。 |
| `AddCustomLoader(name, uri, load, release)` | 与 `AddCustom` 相同，并向 `load` 传入可取消的 `context.Context`。 |
| `AddCustomSized(name, uri, parse, release)` | 与 `AddCustom` 相同，但 `parse` 还会返回解码值的内存字节数，供 `WithMemoryTracker` 统计。 |
| `AddScene(name, path, scenes)` | 在后台解析并展开 YAML 场景文件，将其全部依赖（`sceneformat.Dependencies`）加入资源组计入进度并在后台加载，全部就绪后在引擎 goroutine 上构建 `*sceneformat.BuiltScene`，全程不进行同步文件读取。 |
| `AddStepped(name, uri, load, release)` | 读取 `uri` 后在时间预算内（`WithStepBudget`，默认 `DefaultStepBudget`）分步推进 `load` 返回的增量 `Stepper`，使 `js/wasm` 等单线程目标在加载期间持续绘制界面（例如配合 `render3d.StartLoadKTX2`）。 |
| `AddResource(name, path, lib)` | 在后台读取并解析 YAML 资源文件（`resource.Parse`，支持内置与插件注册类型），回到引擎 goroutine 后存入或复用 `lib` 中的值并增加引用计数（`lib.Retain`），直到资源组释放。 |

对于不需要分组的单次加载，`Manager` 也提供 `LoadAtlas`、`LoadSound`、`LoadBytes` 和 `LoadCustom`。

### 通过句柄共享同一资源

`LoadAtlas`、`LoadSound`、`LoadBytes` 和 `LoadCustom` 交给调用方各自的一份副本。当多个系统使用同一文件（例如玩家图集或 HUD 字体）时，改用 Acquire：对同一资源的每次 Acquire 共享一次加载和一个值，最后一个句柄释放时才关闭该值。

```go
hero := mgr.AcquireAtlas("asset:sprites/hero.json", core.Src("asset:sprites/hero.png"), nil)
font := assets.AcquireCustom(mgr, "asset:fonts/pixel.fnt", parseFont, (*Font).Close, func(f *Font, err error) {
	// Runs on the engine goroutine once the font is ready, unless font.Release ran first.
})
defer hero.Release()
defer font.Release()

if hero.Done() {
	drawHero(hero.Value())
}
```

| 方法 | 共享依据 |
|---|---|
| `AcquireAtlas(jsonURI, img, done)` | 解析后的 JSON URI、图片源（解析后的 URI、`Scales`、`Variants`、`Version` 与 `Size`），以及当前生效的图集缩放。带内联 `Data`、`Pixels` 或 `Offscreen` 内容的图片不共享。 |
| `AcquireSound(src, done)` | 解析后的 URI；带内联 `Data` 的音源不共享。请释放句柄，不要对声音调用 `Close`。 |
| `AcquireBytes(uri, done)` | 解析后的 URI。所有持有者共享同一个切片，不得修改。 |
| `AcquireCustom[T](m, uri, load, release, done)` | 解析后的 URI 与 `T`：将同一文件 Acquire 为同一类型时，返回第一次 Acquire 解析出的值。`load` 为 nil 时读取 `[]byte`。 |

`*Handle[T]` 提供 `Value`、`Done`、`Err`（与资源组进度一样会让响应式计算订阅更新）以及 `Release`。资源仍在加载时释放最后一个句柄会取消读取，之后才到达的结果会被关闭而不会交付。加载失败的结果不会保留：下次 Acquire 同一资源时会重新加载。`Manager` 的作用域销毁时会关闭所有仍被持有的值；从已销毁的 `Manager` Acquire 会得到 `Err` 为 `ErrManagerDisposed` 的句柄。

资源组目前还不使用句柄：同一资源列在两个资源组中时，仍会按组各加载一次。

## 加载、响应式进度与读取资源

调用 `mgr.LoadGroup("level1", onDone)` 或 `level1.Load(onDone)` 开始异步加载。`Load` 是幂等的：已加载完成的组会立刻触发 `onDone(nil)`，正在加载中的组会把回调排入当前加载队列。网络相关的瞬态错误会在资源组失败前按单项以指数退避自动重试（默认重试 2 次，初始退避 200 ms；可通过 `assets.WithRetry` 调整或关闭）。资源组因非预算原因失败时，已经加载完成的资源会保留在内存中，再次调用 `Load`（例如点击**重试**）时只会加载缺失的资源；如需丢弃已加载的部分资源，请调用 `Release` 或 `Reset`。

传入 `assets.WithSizes(genassets.Sizes)`（使用 `go tool game assets` / `pkg/tooling/manifest` 在 `All` 旁边写出的 `Sizes` 映射）后，`Group.Progress()` 会按预期字节大小而非文件数量加权计算进度；列在 `remote.With` 的 `remote.Manifest` 中的资源会自动按字节加权并在下载过程中流式更新已加载字节数。未知大小的资源会回退到平均计数权重，从而在混合资源组中也能保持进度单调递增。

`*Group` 的状态方法均由 `core.Signal` 驱动，在 NSGo 视图中读取即可自动订阅变化：

- `g.Progress()`（`[0, 1]` 范围的 `float64`，已知预期大小时按字节加权）
- `g.BytesLoaded()` 与 `g.BytesTotal()`（`int64`，已加载与预期总字节数；未登记预期大小时为 `0`）
- `g.Loaded()` 与 `g.Total()`（`int`）
- `g.Loading()`、`g.Done()`（`bool`）与 `g.Err()`（`error`）

加载完成后，可从资源组或 `Manager` 按类型读取（`Manager` 会从最近注册且包含该名称的组中查找）：

```go
heroAtlas, ok := mgr.Atlas("hero")
jumpSound, ok := mgr.Sound("jump")
bgImage, ok := mgr.Image("bg")
levelScene, ok := mgr.Scene("level1")
enemyMat, ok := assets.GroupResource[*resource.Material](level1, "enemyMat")
rawLevel, ok := mgr.Get("map")
```

如需配合加载界面切换关卡，可将 `Group.AddScene` 与 `scene.Manager.SwitchWhenLoaded` 结合使用（见[场景](scene.md#后台加载场景switchwhenloaded与重启reload)）。调用 `mgr.ReleaseGroup("level1")` 会释放已构建的场景及所有自动发现的依赖、关闭已加载的声音，并安全取消进行中的场景加载。

## 本地化资源

传入 `assets.WithLocaleCatalog(cat)`（`cat` 实现 `assets.LocaleCatalog`——`*l10n.AssetCatalog` 直接实现该接口，使 `pkg/assets` 无需依赖 `pkg/l10n`）或 `assets.WithLocaleResolver(fn)`，即可在加载时将逻辑资源 URI 解析为当前语言的变体：

```go
cat := l10n.NewAssetCatalog("en")
_ = cat.LoadAssetManifestYAML(manifestYAML)

mgr := assets.NewManager(cx,
	assets.WithFS(fsys),
	assets.WithLocaleCatalog(cat),
)
mgr.Group("voice").AddBytes("intro", "asset:voice/intro.wav")
mgr.Group("shared").AddBytes("click", "asset:sfx/click.wav")
```

- 当解析结果不带 URI scheme 时，会自动保留原有的 `"asset:"` 前缀；未登记在目录中的名称保持原 URI 不变。
- 资源组加载（`AddBytes`、`AddImage`、`AddSound`、`AddAtlas`、`AddCustom`、`AddStepped`、`AddScene`）和单次加载（`LoadBytes`、`LoadAtlas`、`LoadSound`、`LoadCustom`）都会按当前语言解析。
- 通过 `cat.SetLocale` 或 `cat.WatchLocale` 切换语言时，`Manager` **仅**重载 `OnReload` 报告的、当前处于已加载或加载中状态的受影响资源组，未受影响的已加载组和空闲组保持不变，并在重载完成时递增 `Manager.Revision()`。销毁 `Manager` 所属作用域时会自动退订。

## 释放资源组

离开场景时调用 `mgr.ReleaseGroup("level1")`（或 `level1.Release()`、`mgr.ReleaseAll()`）：

```go
mgr.ReleaseGroup("level1")
```

释放操作会关闭组内所有已加载的 `*audio.Sound`，执行自定义 `release` 回调，在对应的 `*resource.Library` 中释放每个 `AddResource` 条目（当不再有任何资源组持有且没有直接 `Library.Load` 占用时驱逐缓存），丢弃图集、图片与字节引用供 GC 回收，取消尚未完成的加载，并将进度重置为 `0` 以便日后重新加载。当 `Manager` 所属的 `cx` 作用域销毁时，所有资源组也会自动释放，延迟返回的结果会被安全丢弃而不会泄漏。

> 将解码后的图集图片固定在 NSGo 的 64 源画布缓存之外由 [nsgo#1127](https://github.com/nsgo-dev/nsgo/issues/1127) 跟踪。

## 缩放图集

同一次构建可以同时打包完整分辨率和缩小比例的图集变体（例如在 `game.yaml` 中使用 [`scales: [1, 0.5]`](cli.md#assets) 写出 `actors.json`/`actors.png` 与 `actors@0.5x.json`/`actors@0.5x.png`）。向 `NewManager` 传入 `assets.WithAtlasScale`——例如直接接入 [`quality.Selector.AtlasScale`](quality.md#预设)——或调用 `Manager.SetAtlasScale(scale)`：

```go
mgr := assets.NewManager(cx,
	assets.WithAtlasScale(sel.AtlasScale),
)
mgr.Group("level1").
	AddAtlas("actors", "asset:atlases/actors.json", core.Src("asset:atlases/actors.png"))
```

当回调返回 `(0, 1)` 内的比例 `s` 时，`AddAtlas` 与 `LoadAtlas` 会优先尝试读取 `name@<s>x.json` 和 `name@<s>x.png`，若该变体不存在（`fs.ErrNotExist`、`core.ErrAssetNotFound` 或 HTTP 404）则自动回退到完整图集。由于 `sprite.LoadAtlas` 会用 `meta.scale` 换算帧矩形，而 NSGo 的 `ImageSource.Density()` 会读取 `@<s>x`，帧尺寸、偏移、枢轴、碰撞多边形、具名点位与九宫格边距在游戏点坐标中保持一致，同时 `0.5` 变体的解码 RGBA 内存降至四分之一。

运行时更改比例不会热切换已加载的资源组，而是在下一次资源组加载（`ReleaseGroup` 后再次 `LoadGroup`）时生效。

## 跟踪解码后的资源内存

向 Manager 传入 [`gamedebug.MemoryTracker`](gamedebug.md#跟踪资源内存)，即可自动统计资源组中每个成功加载的资源，并可选择设置 `OnBudget` 回调：

```go
mem := debug.NewMemoryTracker()
mem.SetBudget("level1", 64<<20)
mem.SetTotalBudget(256 << 20)

mgr := assets.NewManager(cx,
	assets.WithMemoryTracker(mem),
	assets.WithOnBudget(func(group string, err error) {
		if group == "" {
			log.Printf("总资源内存预算：%v", err)
			return
		}
		log.Printf("%s 资源组内存预算：%v", group, err)
	}),
)
```

图集与图片按解码后的 RGBA 像素（`宽 × 高 × 4`）统计，尺寸取自图集的 `meta.size`（`PageWidth` 与 `PageHeight`）或加载时读取的图片头。音效使用当前 NSGo API 可得的解码 PCM 估算值（按时长以 44.1 kHz、16-bit 双声道计算），且只统计当前的 `*audio.Sound`：热重载替换下来的音效在资源组释放前一直保持打开，但不计入统计器、`Stats` 和预算，因为 NSGo 会让同样字节生成的音效共用一份解码缓冲，却不提供判断方法。原始字节使用实际长度。普通自定义资源在实现 `MemoryBytes() int64` 时使用该值，字节切片或字符串使用其长度，其他情况使用源数据长度；解析器知道解码后的实际大小时，应使用 `AddCustomSized`。负的自定义大小按零统计。

重复加载会替换同名条目，不会重复累加。`Reload`、`ReloadAsset` 与 `ReloadGroup` 在成功替换后更新大小；非预算原因导致的资源组失败会保留已加载完成的资源及其统计，以便重试 `Load` 时只加载缺失资源；`Release`、`Reset`、Manager 销毁和 `*MemoryBudgetError` 拒绝则会释放并取消对应统计。重载失败仍保留原资源及其统计。用不同的文件系统调用 `SetFS` 也会取消该组当前已加载资源的统计，传入已挂载的同一个文件系统则不改变任何统计；随后调用 `Release` 和 `Load`，即可从新文件系统重新加载并统计。

加载或重载使某个资源组或总用量越过预算时，预算回调触发一次；只有用量回到预算内并再次越界时才会再次触发。空资源组名表示总预算。越过预算不会阻止加载；调试浮层会高亮超出预算的资源组与总用量。在 `-tags release` 构建下，统计与回调均编译为空操作。

## LoadingScreen

将 `assets.LoadingScreen`（或 `assets.LoadingView(cx, props)`）直接放入组件树，即可在挂载时启动加载、展示响应式进度条并在就绪后跳转：

```go
return assets.LoadingScreen{
	Manager: mgr,
	Group:   "level1",
	Text: assets.LoadingText{
		Title: "正在加载洞窟",
	},
	OnReady: func() {
		stage.Set("play")
	},
	OnError: func(err error) {
		loadErr.Set(err)
	},
}
```

默认视图内置了节奏控制、本地化与失败恢复：

- **本地化**：通过 `Text` 传入部分或完整的 `LoadingText`（`Title`、`StillLoading`、`ErrorOffline`、`ErrorNotFound`、`ErrorOther`、`Retry`、`Details`、`HideDetails`），未填写字段默认使用 `DefaultLoadingText()`。设置 `LoadingScreen.Title` 或 `LoadingScreenProps.Title` 时仍会覆盖 `Text.Title`。
- **快速加载不闪屏**：默认视图会等待 `ShowDelay`（`DefaultLoadingShowDelay`，300 ms；负值关闭）再出现，快速加载完成时不会闪出加载界面。一旦显示，在触发 `OnReady` 前至少保持 `MinDisplay`（`DefaultLoadingMinDisplay`，300 ms；负值关闭）。
- **卡顿提示**：视图可见期间若持续 `StallAfter`（`DefaultLoadingStallAfter`，5 s；负值关闭）没有新进度，会显示 `Text.StillLoading`（`"Still loading…"`），直到进度恢复。
- **面向玩家的错误提示与重试**：失败时视图立刻出现，显示按类别整理好的简短提示（离线、文件缺失或其他错误）而非原始 Go 错误，并提供 **Retry**（重新调用 `Group.Load` 并保留已加载资源）与 **Details**（展开/收起原始技术错误详情）按钮。

设置 `LoadingScreen.View`（或 `LoadingScreenProps.Render`）为 `func(progress float64, err error) core.Node` 可完全替换默认进度条界面。

## 保存时重新加载

用 [`go tool game dev`](cli.md#dev) 运行游戏，并在它指定的资源目录上启动监视器，Manager 已加载的每个图集、图片、原始字节、自定义资源（glTF、KTX2、字体）、音效与场景资源在文件保存后一秒内就会在运行中的游戏里更新：

```go
var opts []assets.Option
if dir := hotreload.DevAssetsDir(); dir != "" {
	// Under game dev, read "asset:" URIs from the directory the watcher watches.
	opts = append(opts, assets.WithFS(os.DirFS(dir)))
}
mgr := assets.NewManager(cx, opts...)
w := hotreload.NewDevWatcher(cx) // 不在 game dev 下运行或在发布构建中时为 nil
w.WatchAssets(mgr, func(path string, names []string, err error) {
	if err != nil {
		log.Printf("reload %s: %v", path, err)
	}
})
```

监视器和 Manager 必须看到同一批文件：没有 `WithFS` 的 `Manager` 会通过 `core.Scope.ReadAsset` 读取应用打包的 `resources/` 中的 `"asset:"` URI，所以在 `game dev` 下要像上面那样传入 `assets.WithFS(os.DirFS(hotreload.DevAssetsDir()))`，让 Manager 读取与监视器相同的目录（这样 `ReloadAsset` 和 `ReloadGroup` 也能同步重读修改后的文件）。`WatchAssets` 把目录下每个改动的文件以 `"asset:<path>"` 的形式在引擎 goroutine 上交给 `Manager.Reload`。JSON 改动的图集会重新解析，图片改动的图集以相同的帧绘制文件的新字节；资源组持有的 `*sprite.Atlas` 会原地更新，因此保留了该指针的代码也会画出改动。图片显示新的字节，原始字节被替换。自定义资源（`AddCustom`、`AddCustomSized`、`AddCustomLoader`、`AddStepped`）会重新运行其加载器并通过释放钩子释放旧值；文件音效通过 `audio.LoadSound` 异步解码并换上新的 `*audio.Sound`（旧的会继续播放并保持可用，直到资源组被释放，所以在 `Revision` 变化后重新获取音效才能听到改动）；场景（`AddScene`）在自身、继承或实例化的子场景或任意传递依赖（瓦片地图、瓦片集、材质、2D 或 3D 粒子发射器、粒子特效或其引用的发射器文件、骨骼、模型、图集、图片或音效）改动时会重新解析并重建 `*sceneformat.BuiltScene`。资源组有自己的读取方式（`SetFS`、`WithFS`、`WithReadAsset` 或远程加载器）时，场景通过它读取图集，读不到时再用其解析器的 `sceneformat.AssetResolver`，因此修改图集文件会反映到场景中。同步读取、解析或构建失败时会保留原先正常的资源并报告错误；`audio.LoadSound` 异步解码失败时会保留原有音效、不递增 `Revision`，并交给 `assets.WithOnReloadError` 回调，因为此时 `Reload` 已经返回。有多种像素密度（`Scales`）的图片从屏幕实际显示的那个文件重新加载，例如 2x 屏幕上的 `hero@2x.png`；保存其他密度的文件不会有变化，直到屏幕显示该密度。用 `SetFS` 挂载了 DLC 包的资源组会保留包里已有文件的副本，保存基础文件不会改动它。`Manager.Revision` 统计替换了资源的重新加载次数（含异步音效解码完成后的替换），在 `Draw` 中读取它的 `core.Canvas` 会在每次重新加载后重绘；由 `gameloop.Loop` 每帧绘制的游戏无需额外处理。

对于游戏自行加载的图集，例如用 `go:embed` 嵌入的图集，`w.WatchAtlasFiles("sprites.json", "sprites.png", img, onReload)` 会交付从保存后的文件解析出的图集。对于 WGSL/Kage 着色器和 3D 着色器材质，可使用 `w.WatchShaders` 和 `w.WatchMaterials` 挂载 `hotreload.ShaderReloader` 与 `hotreload.MaterialReloader`，见[着色器与材质热重载](render3d.md#着色器与材质热重载)。游戏不在 `game dev` 下运行时 `NewDevWatcher` 返回 nil，而 nil 监视器的方法什么也不做，因此这些调用可以一直留在游戏里；在发布构建（`-tags release`）中它们会被编译为空操作。

## 可下载资源包（DLC）

可以从已编码的资源目录按版本化定义构建资源包。构建器会排序路径、固定 ZIP 时间戳，并对已压缩媒体扩展名（`.ktx2`、`.png`、`.aac`、`.mp3`、`.glb` 等）使用 `zip.Store`，因此相同输入会产生逐字节相同的 ZIP 且不会重复压缩媒体。将十六进制或 base64 编码的 Ed25519 私钥放在 `GAME_PACK_KEY` 中即可同时签名每个归档摘要与规范的 `catalog.json` 目录文档（覆盖 `version`、单调递增的 `serial` 以及每个包的 `id`、`group`、`url`、`version`、构建范围、`size`、`sha256` 和 `deltas`）。传入 `-serial` 可指定目录序号；省略时 `game dlc build` 会基于现有 `catalog.json` 自动递增序号。`game dlc diff base.zip target.zip` 生成经过校验的条目级 `.delta.zip` 增量补丁并更新 `catalog.json` 和 `manifest.json`，使持有旧版本的玩家仅需下载变更文件。上传前使用 `game dlc verify` 检查 `catalog.json` 或 `manifest.json` 及其本地归档、增量补丁、哈希和签名。

```yaml
version: 1
id: forest
group: forest
packVersion: 1.2.0
minBuild: 42
include: [levels/forest/**, music/forest/**]
exclude: ["**/*.psd"]
```

```sh
go tool game dlc build packs/forest.pack.yaml -root resources -out dist/packs -url https://cdn.example.com/packs/
go tool game dlc verify dist/packs/catalog.json -key "$GAME_PACK_PUBLIC_KEY"
```

`github.com/nsgo-dev/nsgo-game/pkg/assets/remote` 中的 `remote.NewDLCManager(remote.DLCOptions{...})` 拉取并校验已签名目录（`FetchCatalog`），检查哪些包需要下载以及剩余下载字节数（`Updates`），下载由 `PackSpec` 描述的 ZIP 资源包（来自 `Catalog` 或通过 `ParsePackManifest` 解析的独立清单），用 HTTP Range 请求续传中断的下载，校验大小、SHA-256 以及 Ed25519 签名，缓存在 `PackCache` 中，并清理已过时的旧版本（`Prune`）。`Fetch` 以 `fs.FS` 返回校验通过的资源包；`FetchGroup` 还会把它挂载到 `assets.Group` 并完成加载。将远程加载与 DLC 放在 `pkg/assets/remote` 中，使仅加载随包资源的游戏通过核心 `pkg/assets` 运行时不会链接 `net/http` 与 `crypto/tls`；在 Web 上 `pkg/assets/remote` 自身也通过浏览器的 `fetch` 下载而不链接它们，因此 `DLCOptions.HTTPClient` 只在原生目标上存在。

```go
dlc := remote.NewDLCManager(remote.DLCOptions{
	AppBuild:  42,
	PublicKey: packPublicKey,
	Cache:     remote.NewDirPackCache(cacheDir),
	Storage:   cx.Storage(), // 持久化最近接受的目录与序号
	Limits:    remote.PackLimits{MaxTotalBytes: 256 << 20},
})
catalog, err := dlc.FetchCatalog(ctx, "https://cdn.example.com/packs/catalog.json")
if err != nil {
	return err
}
var pendingBytes int64
for _, u := range dlc.Updates(catalog) {
	if !u.Cached {
		pendingBytes += u.DownloadBytes
	}
}
group, err := dlc.FetchGroup(ctx, mgr, catalog.Packs[0], registerAssets, onProgress)
if err != nil {
	return err
}
_, err = dlc.Prune(catalog)
```

- **已签名目录与回滚保护**：`FetchCatalog` 使用 `ParseCatalog` 解析目录（拒绝未知字段、重复键、尾部多余数据、不支持的版本与为 0 的 `serial`），用 `PublicKey` 校验 `Catalog.Signature` 对 `Catalog.CanonicalBytes()` 的签名，并拒绝任何 `Serial` 低于先前已接受最大序号的目录（`ErrCatalogRollback`）。最近接受的目录通过 `CatalogStore` 持久化（默认经由 `DLCOptions.Storage` 使用 `CoreCatalogStore`，文件存储可用 `NewFileCatalogStore`，内存存储可用 `NewMemoryCatalogStore`）。启动时若服务器不可达，`FetchCatalog` 会在重新校验签名后回退到缓存目录（`CachedCatalog` 可直接读取缓存目录）；被篡改的响应、回滚响应以及 HTTP 错误状态绝不会回退到缓存。
- **待更新列表与下载大小**：`Updates(catalog)` 在不改动缓存的前提下检查所有与 `AppBuild` 兼容的资源包，返回包含 `Cached`（已按大小与 SHA-256 核验）、`Delta`（当本地缓存基线包匹配 `Spec.Deltas` 某项时非空）、`PartialBytes`（磁盘上可续传的 `.part` 字节数）以及 `DownloadBytes`（剩余增量补丁或完整包下载字节数）的 `PackUpdate` 列表。
- **增量补丁、限速与重试**：当 `PackSpec.Deltas` 列出的补丁其 `BaseVersion` 与 `BaseSHA256` 匹配本地已缓存的基线包时，`Fetch` 仅下载 `.delta.zip` 补丁，经由 `ApplyPackDelta` 重建逐字节一致的目标包并校验大小、SHA-256、Ed25519 签名与 ZIP 限制；若基线包或补丁缺失或损坏则自动回退到完整包下载。设置 `DLCOptions.BytesPerSecond` 可用共享令牌桶限制下载速率，设置 `DLCOptions.Retries` / `RetryBackoff` 可对临时网络错误与 HTTP `429`/`5xx`（遵守 `Retry-After`）进行指数退避重试，同时保留 `.part` 断点续传偏移。
- **清理过时资源包**：`DirPackCache` 和 `MemoryPackCache` 均实现了 `PackCache.Keys()`，列出所有已提交的缓存键。`Prune(catalog)` 删除目录不再列出的已缓存版本，跳过当前仍在挂载中的包并延迟到最后一个挂载释放时删除，与 `Remove` 保持一致。
- 未设置 `PublicKey` 时，所有资源包与目录都会以 `ErrInvalidSignature` 被拒绝，否则提供 `PackSpec` 或目录的一方就能决定挂载什么。开发期间，或 `PackSpec` 随应用一起发布时，可设置 `AllowUnsigned` 接受未签名的资源包与目录。来自 `FetchCatalog` 已校验 `Catalog` 的资源包不必重复携带单个包的 `PackSpec.Signature`，而独立分发的资源包仍需要 `PackSpec.Signature`。
- 已缓存的资源包会在挂载所用的同一个读取器上再次校验。`DirPackCache` 通过一个保持打开的文件读取已挂载的资源包，因此之后替换或删除缓存文件不会改变挂载内容（在 Windows 上，资源包释放前删除会失败）。
- `Fetch` 返回的 `fs.FS` 同时也是 `io.Closer`。不再使用资源包时应关闭它；从未关闭的会在被垃圾回收时释放。`FetchGroup` 把资源包交给资源组，资源组在 `Group.Reset`、`Group.SetFS`、下一次向同一资源组 `FetchGroup`，或资源管理器的作用域被销毁时释放它。对仍在挂载中的资源包调用 `Remove`，会立即删除其未完成的下载，并在最后一个挂载释放时删除已缓存的资源包，因此不会从已加载的资源组下方抽走数据；在此之前再次 `Fetch` 该资源包会保留它。
- `Limits` 限制条目数量、单个文件大小、解压后的总大小以及压缩包本身的大小（零值字段使用 `DefaultPackLimits()`：32768 个条目、256 MiB、1 GiB 和 1088 MiB）。超出限制的资源包在挂载前就会被拒绝。下载一旦将超过 `MaxPackBytes` 就会以 `ErrPackTooLarge` 停止，这也限制了没有 `Size` 的 `PackSpec` 的 `.part` 文件。已挂载的资源包在解压时逐步读取每个文件，缓冲区随实际到达的字节增长，而不是按头部声明的大小预先分配，超过 `MaxFileBytes` 时以 `ErrPackTooLarge` 失败。
- 不可能通过校验的 `PackSpec`（格式错误的 `sha256` 或 `signature`，或负的 `size`）会在接触缓存之前就被拒绝，因此不会删除完好的缓存资源包。只有当缓存字节与 `PackSpec` 的大小或哈希不符时才会删除缓存；字节相符但签名或内容被拒绝的资源包会保留，因为重新下载得到的仍是相同的字节。
- 续传时收到不带 `Content-Range` 头的 `206 Partial Content`，会从第一个字节重新下载，而不是追加一段无法核对范围的响应体。
- `ParsePackManifest` 与 `ParseCatalog` 会拒绝未定义的字段（例如拼错的 `sha265`）、同一对象中重复出现的键，以及文档之后的多余内容，并给出行号与修复方法。

## 精灵帧处理

来自渲染器、视频模型或录屏的帧，通常要先清理才能做成可用的精灵表：要去掉色键背景，循环接缝会跳，主体还会在画布里漂移几个像素。`go tool game sprite frames -in frames -out build/sprites -name hero` 按文件名顺序读取一个目录中的 PNG 帧，或者读取一个动画 GIF（按播放器显示的方式合成每一帧），写出 `hero.png` 和 `hero.json`（`sprite.LoadAtlas` 可读取的图集，帧名依次为 `hero_000`、`hero_001` 等）以及 `hero.animation.yaml`（用 `animclip.FromFrames` 生成的逐帧动画片段）。这些步骤也以纯函数的形式放在 `pkg/tooling/spriteframes` 中，供在内存中持有帧的调用方使用。视频解码不在范围内：请先把视频导出为 PNG 帧。

- `-key '#00ff00'` 把色键颜色变为透明。与它的 RGB 距离在 `-tolerance`（默认 32）以内的像素被清除，在其后 `-softness`（默认 16）范围内的像素保留部分 alpha；每个像素单独判断，所以被主体包围的色键颜色空洞也会被清除。被清除的像素变为透明黑色，所以纹理过滤不会把色键颜色重新带回来。`-despill 1` 去掉边缘像素（最深两个像素）上的彩色描边：每个边缘像素取最近的内部像素的颜色，并按其中色键所占的比例变得透明；附近没有内部像素时（例如细线），则把色键的主通道压低到另外两个通道的平均值；0 到 1 之间的值只去掉一部分。
- `-seam` 只保留结尾与开头最相近的那一段帧，比较的是边长不超过 96 像素的亮度缩略图，并丢弃结尾那一帧，因此多渲染了一帧的序列会去掉重复的末帧。`-min-frames` 和 `-max-frames` 限定循环的长度。
- `-anchor bottom-center`（默认）或 `-anchor center` 把每帧裁剪到可见像素，放在与最大帧一样大的单元格中的同一个位置，并把这个位置写为图集中每一帧的轴心。
- `-width` 和 `-height` 用最近邻采样缩放每一帧，为像素画保留硬边；缩放在去色键之后、锚定之前进行。

| 现象 | 原因 | 修复 |
| --- | --- | --- |
| 角色原地抖动 | 主体在源画布里漂移 | `-anchor bottom-center`（默认开启） |
| 循环在某一帧停顿 | 最后一帧重复了第一帧 | `-seam` |
| 循环时跳回 | 序列结束的位置与开始不同 | `-seam`，或渲染更长的片段供它挑选 |
| 主体周围有彩色光晕 | 色键颜色混进了边缘像素 | `-despill 1`，更大的 `-softness` |
| 残留背景噪点 | 压缩噪声让像素偏离了色键颜色 | 更大的 `-tolerance` |
| 主体上出现空洞 | `-tolerance` 覆盖到了主体的颜色 | 更小的 `-tolerance`，或换一个主体不用的色键颜色 |
| 像素画闪烁 | 帧经过了带滤波的缩放 | `-width` 和 `-height`，使用最近邻采样 |

## 图片碰撞多边形与命名图像点

图集源 PNG 旁的 `*.import.yaml` 伴随文件可以配置烘焙的 2D 碰撞形状（`image.collision`）与命名图像点（`image.points`，切分精灵表还可通过 `image.cellPoints` 按单元格覆写）：

```yaml
version: 1
image:
  slice: {width: 16, height: 16}
  collision:
    mode: alpha        # alpha、box、ellipse、polygon 或 none
    tolerance: 0       # 透明度阈值 [0..255]，alpha > tolerance 的像素视为实体
    maxVertices: 8     # 每个凸多边形的最大顶点数（3..8，默认 8）
    cells:
      - cell: 1
        mode: box
  points:
    muzzle: [14, 6]
    feet: [8, 16]
  cellPoints:
    - cell: 1
      points:
        muzzle: [15, 5]
```

运行 `go tool game assets` 或 `go tool game pack` 打包图集时，工具会用 marching squares 追踪像素透明通道、简化轮廓并将凹轮廓拆分为顶点数不超过 `maxVertices` 的凸多边形，然后把 `shapes` 和 `points` 写入打包后的图集 JSON。伴随文件拒绝未知字段并按 `import.v1.json` 校验。在编辑器文件浏览器中选中图片后，检查器预览会直接叠加显示追踪出的碰撞轮廓与命名点，并支持在预览画布上拖拽调整命名点位置。

## 九宫格图像

UI 面板或按钮 PNG 可在旁的 `*.import.yaml` 伴随文件中声明九宫格边距（单位为源图像像素）：

```yaml
version: 1
image:
  nineSlice: {left: 12, top: 7, right: 12, bottom: 7}
```

边距必须非负、至少有一侧大于 0，且对边不能重叠（`left + right < width` 且 `top + bottom < height`）；未知字段以及负数或重叠的边距都会被拒绝，并附带文件、行号与修复提示。`go tool game assets` 打包图集时，带 `image.nineSlice` 的图片会保持不裁边，使图集帧尺寸与源边距一致，并将其中心矩形写入打包 JSON 的 `meta.slices`，让 `sprite.LoadAtlas` 以与 Aseprite 导出完全相同的方式加载到 `Atlas.Slices`。界面屏幕文件通过 `type: image` 与 `scale: nine_slice` 引用它们（见 [gameui](gameui.md#界面屏幕文件screenyaml)）。

## 自动生成模型 LOD

glTF/GLB 模型的 `*.import.yaml` 伴随文件可在 `model.lods` 条目中设置 `ratio`（`(0, 1)` 范围内的目标三角形比例）与可选对象空间误差上限 `maxError`（0 表示不限制误差），在构建时自动生成更粗糙的 LOD 级别：

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/import.v2.json
version: 2
model:
  lods:
    - minScreenRatio: 0.3        # LOD 0：原始网格
    - ratio: 0.25
      maxError: 0.01
      minScreenRatio: 0.08
    - ratio: 0.05                # 最粗糙级别，无下限回退
```

校验会拒绝设在 `lods[0]` 上的 `ratio`、`(0, 1)` 之外的 `ratio`、`ratio` 与 `model`/`node`/`mesh` 混用、各生成级别间未严格递减的 `ratio`、负的 `maxError`，以及未设置 `ratio` 却设置 `maxError` 的条目。`import.v1.json` 与 `import.v2.json` 均支持 `lods[].ratio` 和 `lods[].maxError`。`scenemodel.Build` 加载模型时会通过 `render3d.SimplifyMesh` 从 LOD 0 简化网格（UV 与法线接缝保持分开，只在代价最低时才去掉硬角点和箍带侧面），把生成的级别挂载到 `DrawItem.LODs` 和 `occluder: { mode: model }`（使用最粗糙的生成级别），并在 `scenemodel.Assets` 中缓存简化结果供重复构建复用。

## 插件资源导入器

编辑器插件可以为内置图像、音频、字体与 glTF 管线之外的源格式注册自定义的 `editor.AssetImporter` 和 `editor.AssetPreview`（见[编辑器](editor.md)）。由插件负责导入的源文件将其设置保存在旁边的 `*.import.yaml` 伴随文件的可选 `plugin` 小节中，使用第 2 版 Schema（`https://nsgo.games/schemas/import.v2.json`）；不含 `plugin` 的第 1 版伴随文件按字节保持不变：

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/import.v2.json
version: 2
plugin:
  importer: skelkit.skeleton
  settings:
    premultiplied: true
    scale: 0.5
```

插件导入器不能占用内置图像、音频、字体或模型的扩展名（例如 `.png` 或 `.gltf`），其设置也只能是 bool、int、float、string 和字符串列表字段，否则 `RegisterPlugin` 会拒绝注册。插件导入器在项目的编辑器中运行（`ReimportAsset` 在 UI goroutine 之外运行导入器，可用 `CancelAssetsBuild` 取消；`RunAssetImporter` 在调用方的 goroutine 上运行），且只能向项目根目录内写出纯文本或二进制媒体输出，以便像其他项目文件一样审查和提交。由于 `go tool game assets` 不链接项目插件，它会跳过插件拥有的源文件并在报告中列出（`assetbuild.Report.PluginSources`，输出 `plugin <importer> <path>`），而不会报错失败。

## 远程资源

对于托管在 CDN 上的散装资源文件（例如为了留在小游戏或 Web 包体上限内而移出主包的音乐或关卡美术），可在 `game.yaml` 中配置 [`assets.remote`](cli.md#assets)，让 `go tool game assets` 将文件复制为内容哈希路径（`<name>.<hash8>.<ext>`）并写出带版本号且按 URI 排序的 `remote.yaml` 清单，然后导入 `github.com/nsgo-dev/nsgo-game/pkg/assets/remote` 并在创建 `Manager` 时传入 `remote.With`（既不导入 `pkg/assets/remote` 也不导入 `pkg/assets/remotefile` 的游戏不会链接 `net/http` 与 `crypto/tls`）：

```go
manifest, err := remote.ParseManifest(remoteManifestYAML)
if err != nil {
	return err
}
cache := remote.NewDirCache(cacheDir) // 默认 200 MiB 配额
mgr := assets.NewManager(cx, remote.With(remote.Options{
	Manifest: manifest,
	Cache:    cache,
}))
```

- 凡在 `Manifest` 中列出的 URI（原始字节、自定义资源、图片、图集 JSON/图片与音效）都会通过 `Base`（省略时取 `Manifest.Base`）拼接内容哈希路径拉取，严格校验字节大小与 SHA-256（`remote.ErrSizeMismatch` / `remote.ErrHashMismatch`）并写入 `Cache`。未列入 `Manifest` 的 URI 会继续回退到本地来源（`WithReadAsset`、`WithFS` 或应用打包的 `resources/`）。
- 缓存中已存在且大小与 SHA-256 相符的文件无需发起网络请求，因此缓存预热后可支持离线启动；损坏或截断的缓存条目会被自动清理并重新拉取。
- 对同一内容哈希的并发加载会合并为单次在途请求；取消其中一个等待者不影响其他等待者，只有最后一个等待者取消时才会中止底层请求。
- `remote.Options.Fetch`（`func(ctx context.Context, url string) (io.ReadCloser, int64, error)`）是传输扩展点，原生目标默认使用 `net/http`，Web 上默认使用浏览器的 `fetch`，小游戏等不使用 `net/http` 的目标可直接接入宿主请求接口。
- 设置 `remote.Options.BytesPerSecond` 可通过共享令牌桶限制下载速率。使用 `remote.SignManifest` 为 `remote.yaml` 签名，并传入 `Options.PublicKey`、`Options.MinSerial` 与 `Options.ManifestStore`（或 `Options.Storage`）以拒绝被篡改或回滚的清单（`ErrInvalidSignature` / `ErrManifestRollback`）。
- `remote.DirCache` 按 `Quota`（默认 200 MiB，对齐小游戏本地文件系统上限）执行最近最少使用（LRU）淘汰，且绝不移除正在加载或已加载的 `Group` 所固定的文件；它通过临时文件原子写入，将访问时间持久化在紧凑的 `index.yaml` 文本索引中，并提供 `Usage()`（`Bytes`、`Quota`、`Files`、`PinnedBytes`）与 `Clear()` 供设置界面展示与清理（可通过 `remote.CacheOf(mgr)` 获取已挂载的缓存）。在没有本地磁盘的目标（如 Web）上可使用 `remote.MemoryCache`。

### 不经 Manager 下载

自行解码和显示文件的程序（例如下载体积必须很小的网页游戏）可以不创建 `Manager` 而使用同一个加载器。`pkg/assets/remotefile` 包含清单、缓存和下载，不会链接 `pkg/assets` 以及它加载的场景、瓦片地图和粒子代码：

```go
manifest, err := remotefile.ParseManifest(remoteManifestYAML)
if err != nil {
	return err
}
loader := remotefile.NewLoader(ctx, remotefile.Options{Manifest: manifest})
if err := loader.InitErr(); err != nil {
	return err
}
data, err := loader.Fetch(ctx, "asset:music/theme.m4a", nil)
```

`remote.Options`、`remote.Manifest`、各缓存与各错误在两个包中是相同的类型和值，因此使用 `pkg/assets/remote` 的代码无需改动。

### 内存预算

`Manager.SetBudget(totalBytes, perGroupBytes)` 在所有构建中于加载时限制解码后的资源内存。超过任一限制的加载会返回 `*assets.MemoryBudgetError`。调用 `Manager.Over()` 查看当前用量，用 `group.SetEvictable(true)` 标记可回收组，再调用 `Manager.MemoryPressure()` 在模拟或平台内存压力下释放已加载的可回收组。

## 按导出预设交付

`game.yaml` 中的导出预设可以声明每个资源组放在哪里：`delivery.main` 列出主包中的资源组，`delivery.subpackages` 把每个分包名映射到它的资源组，`delivery.remote` 列出从远程源获取的资源组。`delivery.caps` 设置主包（`main`）和全部包合计（`total`）的大小上限，支持整数字节数或带单位字符串（如 `4MiB`、`30MiB`；远程资源不计入包容量上限）。每个资源组只能出现在其中一个位置，分包名必须是除 `main` 之外、不含空白、控制字符或路径分隔符的单个目录名；格式见[资源交付](project.md#资源交付)。

在运行时，把 `assets.WithSubpackages(assets.SubpackageOptions{Host: host, Subpackages: ...})` 传给 `assets.NewManager`：

- 对属于某个分包的资源组调用 `Manager.LoadGroup` 时，会先通过 `SubpackageHost.LoadSubpackage` 加载该分包，把下载进度（`SubpackageProgress`）折算进 `Group.Progress()`，再开始加载组内各个资源。并发加载同一分包下的多个组会复用同一次宿主下载，加载完成后再次加载同分包内的其他组不会重复下载。
- `Manager.Prefetch(group)` 在引擎 goroutine 之外转发给 `SubpackageHost.PreDownloadSubpackage`，对主包资源组或已加载分包自动空操作。
- 当 `SubpackageOptions.Host` 为 `nil`（Web、桌面端与移动端等没有分包机制的目标）时，所有分包映射自动折叠到主包，一套游戏代码即可服务全部导出预设。

`lfs.ParsePointer` 识别 Git LFS 指针并提供真实内容 SHA-256 与声明大小，使索引和加载工具能明确报告尚未获取的内容。

通过 `WithSizes` 或 `remote.Manifest` 登记预期大小后，`Group.BytesLoaded()` 与 `Group.BytesTotal()` 会提供响应式的预期字节进度。`Group.ByteProgress()` 返回来自 `Group.Stats()` 的非响应式已解码字节快照，随资源解码完成而增长。`Group.LoadDuration()`（以及 `GroupStats.LoadDuration`）返回最近一次完整加载的耗时（未加载、加载中或失败时为 0）；在开发构建中，首个完成加载的资源组还会将组名与耗时上报给 `gamedebug.StartupTimings()`。

## Git LFS 指针

Git LFS 把大型媒体和源美术放在 Git 对象库之外。每个模板的 `.gitattributes` 都带有一段注释掉的 LFS 规则，覆盖引擎加载的媒体扩展名以及无法合并的源美术（`*.psd`、`*.blend`、`*.aseprite`、3D 制作文件和长音频），其中源美术规则带有 `lockable`；`go tool game merge -setup` 会为已有项目补上同一段规则。`game new -lfs` 会在写入项目时启用这段规则；否则先运行 `git lfs install`，再取消注释这些规则即可跟踪项目文件。

引擎在所有关键位置都会读取指针而不是缺失的内容：

- `go tool game index` 把指针的 `oid` 记为文件的 `sha256`，即真实内容的 SHA-256，因此无论内容是否已获取，`game.index.yaml` 都逐字节相同，`refs.Moved` 也仍能找到被移动的图片。
- `go tool game assets` 与 `go tool game check` 会把指针图片、声音、字体或模型，以及 `.gltf` 模型引用的指针缓冲区或图片，报告为 `Git LFS pointer, content not fetched; fix: run "git lfs pull" to fetch the content`，而不是当作损坏文件。
- 运行时，`assets.Manager` 与 `assets.Group` 的声音、图片和图集页，`scenemodel.Assets` 加载的模型与纹理，以及 `audioconv.ReadWAVFile`，都以同样方式报告指针：返回 `File` 指明文件的 `loaderr.Error`，而不是解码器的格式错误。
- 编辑器的更改面板会列出 `git lfs locks`，标记被其他美术锁定文件，并为 `.gitattributes` 标记为 `lockable` 的文件提供锁定与解锁。

`lfs.ParsePointer` 是这些检查背后的严格解析器，`lfs.ContentErrorFile` 是加载器对其指明文件中未获取内容报告的错误（没有文件的字节用 `lfs.ContentError`）。

## 无缝瓦片与派生贴图

`github.com/nsgo-dev/nsgo-game/pkg/tooling/texseam` 为瓦片和受光精灵提供确定性的图像工具。`texseam.Check` 将各个循环边缘与内部相邻像素差异比较，两条轴的比值都不超过 `1.3` 时通过；`texseam.Fix` 将相对边缘羽化到一致的接缝。`texseam.Merge` 将编辑结果限制在中心十字的羽化带内，带外保留原图的像素值。

可以用 `texseam.Height` 从模糊后的亮度生成灰度高度图，用 `texseam.Normal` 生成 RGBA8 切线空间法线图，用 `texseam.Roughness` 生成反转并拉伸对比度的灰度粗糙度图。`Height` 与 `Normal` 对循环纹理使用 `texseam.Wrap`，使派生贴图保持无缝，对精灵使用 `texseam.Clamp`。平坦区域编码为 `(128, 128, 255)`；用于 `render3d` 材质的法线纹理（glTF，+Y 向上）时传 `texseam.GreenUp`，用于 `lights2d.ShadeNormalMap`（屏幕 y 向下）时传 `texseam.GreenDown`。

`game tex` 命令提供相同的确定性操作。`-seamless-check` 输出两条接缝比值，并在瓦片不通过时返回非零；`-seamless-fix` 写入修复后的 PNG；`-normal` 或 `-roughness` 使用包内默认参数（高度模糊 1、法线强度 1、粗糙度对比度 1）写入派生 PNG。输出文件按最后执行的阶段命名为源文件旁的 `<name>_seamless.png`、`<name>_pot.png`、`<name>_normal.png` 或 `<name>_roughness.png`，也可以用唯一的 `-out` 指定路径。`-pot` 用循环感知的三角滤波把每条轴放大到下一个 2 的幂，放大或缩小的瓦片仍保持接缝。`-material` 写入 `<name>.material.yaml`，含 `texture`、`normalMap.texture`、`roughnessMap` 和 `repeat: true`；纹理指向输入文件或本次写出的纹理，本次未写出的贴图指向 `<name>_normal.png` 与 `<name>_roughness.png`。输入位于项目内时，草稿中的路径相对于存有 `game.yaml` 的项目根目录。加 `-sprite` 可为不循环的精灵派生贴图：边缘取样改为钳制，法线图使用 `lights2d` 解码的绿色通道向下约定。

## 导出分包与容量上限（#1735）

`pkg/tooling/assets.Layout` 与 `LayoutForPlatform` 根据已测量的资源组（`MeasureDir`）和导出预设的 `delivery` 映射生成确定性的分包报告。未列出的组留在 `main`；命名子包在支持分包的平台（`miniprogram` 与 `minigame` 目标）上保持拆分，在 Web 与原生目标上折叠进 `main`；`remote` 组单独计入 `RemoteBytes`，不计入打包总字节数 `TotalBytes`。`AssetCaps.Main` 与 `AssetCaps.Total` 超限时返回 `*CapExceededError`，列出超限字节数以及每个包中最大的文件（`Package.LargestFiles`、`Report.Format`）。在小游戏目标上由 NSGo 自己摆放分包（`NSGoLaysOutSubpackages`）：`MiniGameSubpackages` 把计划报告转换为 `nsgo.yaml` 的 `minigame.subpackages` 条目（每个分包的资源组作为 `resources/` 下的文件夹，并拒绝 NSGo 不接受的分包名），`game release` 在 `nsgo build` 运行期间写入它们，`ApplyLayout` 则保留 NSGo 摆放的位置。在小程序目标上，`ApplyLayout`（由 `game release` 调用）会把分包文件移到 `subpackages/<name>/resources/`，按排序更新 `app.json` 或 `game.json` 中的 `subPackages` 声明；在所有目标上，它都会把 `remote` 文件以内容哈希文件名和规范 `remote.yaml` 导出到远程目录，并对落盘后的实际包体积再次校验上限。每个包内的文件按路径排序，子包按名称排序，保证 CI 输出稳定。名为 `main` 的子包会被拒绝，否则它的组会被并入主包。在 `game release` 之前预测分包结果的工具，用 `FilterResources` 过滤 `MeasureDir` 的结果（预设的 `include`/`exclude` 以及被裁剪的资源），用 `project.ParseByteSize` 读取大小，它接受的写法与 `delivery.caps` 完全一致；两者就是 `game release` 运行的代码（#4170）。
