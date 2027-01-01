---
title: 构建与发布
description: 各商店所需的图标、签名、公证和安装包。
group: 构建与发布
order: 154
---

关于资源、加载进度、Web 缓存和包大小预算的首屏规划，请参见[更小的下载与更快的启动](small-downloads.md)。

## Web 门户上传

构建一个自包含的 Web 目录（`go tool nsgo build -target web`），并在 `pkg/hostbridge` 之上接入 `liveops.Portal`。使用每个门户的本地 SDK 模式测试加载、开始与停止游玩、商业广告间隔、激励广告成功、激励广告错误与超时恢复。单目录上传清单以及 Poki、CrazyGames 和 Newgrounds 的审核检查项详见下文[Web 门户](#web-门户)。

用 `nsgo check` 验证全部目标平台，在 `game.yaml` 中配置应用身份和导出预设，在 `nsgo.yaml` 中保留图标和签名设置，并用 `nsgo build` 为 macOS、Windows、Linux、Web、iOS 和 Android 构建发布包。

## 名称、标识符和版本

对于用 `game new` 创建的项目，`game.yaml` 拥有名称、标识符、玩家看到的版本、外观和导出设置。首次上传商店前，把生成的 `dev.nsgo.<name>` 标识符换成你拥有的域名的反向 DNS 名称，并在之后的版本中保持不变：App Store、Google Play 和 Microsoft Store 都靠它识别应用。

<!-- shipping-project: game.yaml -->
```yaml
version: 2
name: My Game
id: com.example.mygame
appVersion: 1.0.0
window:
  width: 1280
  height: 720
export:
  output: dist
  presets:
    - platform: macos
      targets: [macos_arm64, macos_x64]
    - platform: windows
      targets: [windows_x64, windows_arm64]
    - platform: linux
      targets: [linux_x64, linux_arm64]
    - platform: web
    - platform: ios
    - platform: android
      targets: [android_arm64]
```

编辑 `game.yaml` 后，同步 NSGo 读取的字段，不要直接修改 `nsgo.yaml` 中的这些字段：

```sh
go tool game project sync
go tool game project check
```

`sync` 会保留 `nsgo.yaml` 的其他设置和注释。`build_number` 不属于 `game.yaml`：把它留在 `nsgo.yaml` 中，并在每次上传商店时递增。`nsgo build` 读取同步后的文件；它的 `-name`、`-id`、`-version`、`-build-number`、`-output`、`-target` 和 `-channel` 参数只覆盖本次构建的对应值，不会改写这两个文件。

<!-- shipping-project: nsgo.yaml -->
```yaml
name: My Game
id: com.example.mygame
version: 1.0.0
build_number: 1
copyright: "© 2026 Example Studio"

icon:
  apple: assets/AppIcon.icon   # Icon Composer .icon（macOS/iOS）或 .icns（仅 macOS）
  png: assets/Icon.png         # 正方形 PNG（推荐 1024x1024）

build:
  output: dist
  installers: true
  release_tags: [release]
  targets:
    - macos_arm64
    - macos_x64
    - windows_x64
    - windows_arm64
    - linux_x64
    - linux_arm64
    - web
    - ios
    - android_arm64
```

- **`appVersion` / `version`**：面向用户的语义化版本号（Apple 的 `CFBundleShortVersionString`、Android 的 `versionName`）。
- **`build_number`**：每次提交商店都必须递增的整数构建号（Apple 的 `CFBundleVersion`、Android 的 `versionCode`）。省略时会从 `version` 推导。
- **`resources/` 与 `assets/`**：所有在运行时通过 `"asset:..."` 加载的文件——包括图片、声音、图集 JSON、瓦片地图、模型、数据表以及由 `assets.Manager` 读取的原始字节——统一放在 `resources/` 中，会原样打入每个安装包（在 Web 上通过 `core.Scope.ReadAsset` 按需获取）。应用图标等构建期输入，以及少量通过 `//go:embed` 嵌入的首屏文件放在 `assets/` 中。可以在 `nsgo.yaml` 里用 `mobile.exclude_resources` 从 iOS 和 Android 包中排除仅桌面端使用的资源。

发布构建前，`game release` 和编辑器就绪检查会拒绝 `resources/` 中的符号链接、点文件与点目录，以及 `.env`、`.npmrc`、`.ssh`、`*.p12`、`*.pem` 等凭据名称、不超过 1 MiB 的文件中的私钥或服务账号内容，以及命名管道等非普通文件。确实需要发布的点文件可在 `game.yaml` 的 `export.allowResources` 中列出，但仍会作为警告要求人员复核，并且不会输出文件内容。

在 `game assets` 完成后，从相同的已编码 `resources/` 输出构建可下载资源包。将包定义和生成的 `manifest.json` 与发布产物一起保存，上传 ZIP 前运行 `game dlc verify`，并将 `GAME_PACK_KEY` 放在 CI 的机密存储中。

## 应用图标

把默认图标放到 `assets/` 目录下，`nsgo build` 无需额外配置即可自动识别：

- `assets/AppIcon.icon`（Apple Icon Composer 格式）或 `assets/AppIcon.icns`（仅 macOS），用于 macOS 和 iOS。
- `assets/Icon.png`（正方形 PNG，建议 1024×1024），用于 Windows、Linux、Android、Web，以及未配置 `icon.apple` 的 Apple 目标。

如果需要区分开发版和正式版图标，可以放置带 `-dev` 后缀的文件（`assets/AppIcon-dev.icon`、`assets/Icon-dev.png`）或在 `dev.icon` 中指定，`nsgo dev` 会自动使用它们。

对于桌面端安装程序，还可以在 `nsgo.yaml` 中设置 `macos.dmg_icon`、`macos.dmg_background`（PNG，可选同名 `@2x` 图）、`windows.installer_icon` 和 `windows.uninstaller_icon`。

Android 启动器可以按自己的形状裁剪并移动自适应图标，而不是把共享 PNG 缩放到自己的底板上。配置前景和背景，并为 Android 13 的主题图标添加单色形状：

```yaml
icon:
  android:
    foreground: assets/IconForeground.png
    background: "#1F1F1F"  # 颜色或正方形 PNG
    monochrome: assets/IconMonochrome.png
```

每个图层都是 108 dp 的正方形，PNG 会缩放到 432 像素。把标志放在中央 66 dp（264 像素）以内，并让背景铺满整个方形。单色形状只看透明度。`icon.android.png` 仍可单独指定普通 Android 位图；未指定时，NSGo 使用 `icon.png` 或用自适应图层绘制。完整的回退规则见 [NSGo 构建指南](https://nsgo.dev/zh/docs/building/)。

## 启动画面

在 `nsgo.yaml` 中设置 `launch_screen`，即可在 iOS 和 Android 12 及以后的版本上显示不透明背景、居中 PNG 或两者：

```yaml
launch_screen:
  background: "#F5F1EA"
  image: assets/Launch.png
  dark:
    background: "#201C26"
    image: assets/LaunchDark.png
```

图片路径相对于 `nsgo.yaml`。图片按比例放进 128 × 128 点或 dp 的区域；使用最长边至少 512 像素的透明 PNG。除非 `game.yaml` 的 `window.appearance` 固定外观，否则由系统选择浅色或深色。省略某个深色字段时会复用对应的浅色值；完全省略图片或背景则保留平台默认值。

## Apple 隐私清单与出口合规

NSGo 构建的每个 Apple 包都包含 `PrivacyInfo.xcprivacy`，声明 NSGo 和 Go 运行时使用的需要理由的 API。用 `apple.privacy` 添加游戏自己的声明；`resources/` 中的 `PrivacyInfo.xcprivacy` 会与这些声明合并，而不是被替换。在 `apple.info` 下记录应用对 Apple 加密出口合规问卷的回答：

```yaml
apple:
  privacy:
    accessed_apis:
      NSPrivacyAccessedAPICategoryDiskSpace: [E174.1]  # 仅为示例：声明游戏实际使用的 API 和理由
    tracking: false
  info:
    ITSAppUsesNonExemptEncryption: false  # 示例回答；请使用应用的实际情况
    # ITSEncryptionExportComplianceCode: "Apple 提供的批准代码（如果有）"
```

`accessed_apis` 也支持 Apple 的其他需要理由的 API 类别，`privacy` 还接受 `tracking_domains` 和 `collected_data`。出口合规值必须是 YAML 布尔值，批准代码必须是字符串。也可以省略这两个键，在上传时回答问卷。完整声明见 [NSGo 构建指南](https://nsgo.dev/zh/docs/building/)和 Apple 当前的 App Store Connect 指南。

## 构建前检查所有目标平台

先检查本机已安装的工具链：

```sh
go tool nsgo doctor
```

在构建发布包前，用 `nsgo check` 对所有目标平台执行 `go vet`（以及目录检查）：

```sh
go tool nsgo check -target all
```

或者显式检查全部 6 个主要构建目标：

```sh
go tool nsgo check -target macos,windows,linux,web,ios,android
```

- 传入 `-jobs N` 可并行检查最多 `N` 个目标。
- 仅写操作系统名（`macos`、`windows`、`linux`）会自动展开为 `arm64` 和 `x64` 两个架构；`android` 展开为 `android_arm64`（`android_x64` 需要 Android NDK）。
- 在 Linux 或 Windows 主机上，`-target all` 会跳过需要 macOS 与 Xcode 的 Apple 目标；如果显式指定 `ios` 而缺少 Xcode，则会报错。

无头测试运行 `go tool nsgo test`；在真实平台上运行测试则使用 `go tool nsgo test -target macos|windows|linux|web|ios_simulator|android`。

### 冒烟测试

无头测试无法验证手机布局、原生触摸事件送达或 GPU/Canvas 画面输出。Cave Run（`examples/caverun`）与 Star Catcher 教程终章（`examples/tutorial/ch09-ship`）都提供了仅在 `-target` 下运行的冒烟测试（`TestMobileSmoke`，无头运行时因 `nsgotest.Target()` 为空而跳过）：启动应用、点击开始按钮、向游戏视图或屏幕虚拟触控发送原生触摸输入、推进约一秒，并断言角色发生位移、截取的 PNG 帧非空白且前后帧画面有变化，最后通过 `App.Screenshot` 将截图保存到 `.nsgo/test/screenshots/<target>`。

在本地已启动的 iOS 模拟器或 Android 模拟器/真机上运行冒烟测试：

```sh
# iOS 模拟器（macOS + Xcode）
(cd examples/caverun && go tool nsgo test -target ios_simulator -run Smoke ./)
(cd examples/tutorial/ch09-ship && go tool nsgo test -target ios_simulator -run Smoke ./)

# Android 模拟器或 USB 设备（x86_64 模拟器需要 Android NDK）
(cd examples/caverun && go tool nsgo test -target android -device <avd-or-serial> -run Smoke ./)
(cd examples/tutorial/ch09-ship && go tool nsgo test -target android -device <avd-or-serial> -run Smoke ./)
```

在 CI 中，`.github/workflows/nightly.yml` 每晚在 `main` 上以及 `workflow_dispatch` 时运行两个专用任务；拉取请求不运行它们，因为模拟器要占用一台运行器约半小时：

- **`mobile-smoke-ios`**：创建并启动全新的 iPhone 模拟器（`xcrun simctl bootstatus -b`），在 `examples/caverun` 和 `examples/tutorial/ch09-ship` 中执行 `go tool nsgo test -target ios_simulator -run Smoke ./`，将 `.nsgo/test/screenshots` 作为 `mobile-smoke-ios-screenshots` 产物上传，并在 `if: always()` 步骤中关闭并删除该模拟器。
- **`mobile-smoke-android`**（`ubuntu-24.04`）：恢复缓存的 x86_64 Android API 30（`default`）AVD 与 NDK，检测到 `/dev/kvm` 时启用 KVM（否则回退为 `-accel off`），预热 `android_x64` Go 构建缓存，以 `-gpu swiftshader_indirect` 启动无头模拟器，在两个示例目录中执行 `go tool nsgo test -target android -device <avd> -run Smoke ./`，上传 `mobile-smoke-android-screenshots` 产物，并在 `if: always()` 步骤中关闭模拟器。由于 CI 模拟器使用 SwiftShader 软件渲染，发布前仍应在 Android 真机上复核最终的 GPU 着色器与帧率表现。

Web 端由 **`web-smoke`** 任务做同样的检查，触发条件与上面相同。它用 `go run ./cmd/game release -target web` 构建 Cave Run，用 `go tool nsgo build -target web` 构建 ch09-ship，再由 `tools/startupcheck/smoke-web.mjs` 在 Playwright 的无头 Chromium 中打开每个游戏、点击开始按钮、按住右方向键一秒；游戏视图的任一帧为空白、前后两帧没有差异，或出现未捕获的页面错误、控制台错误或 Go panic 时任务失败。两帧截图作为 `web-smoke-screenshots` 产物上传。在本地对已构建的包运行：

```sh
bunx --bun --package=playwright@1.65.1 playwright install chromium
bunx --bun --package=playwright@1.65.1 node tools/startupcheck/smoke-web.mjs <web-bundle-dir> caverun|starcatcher [screenshot-dir]
```

## 构建发布包

`go tool game release`（以及场景编辑器的导出面板 / 构建与发布界面）会自动以 `GOFLAGS=-tags=release` 调用 `nsgo build -release`，在所有通道都应用 `nsgo.yaml` 的 `build.release_tags`，从而把仅限开发期的包（`pkg/mcp`、`pkg/tooling/gamedebug`、`pkg/tooling/hotreload`、`pkg/tooling/devstate` 以及物理与 AI 调试绘制）替换为零开销空实现，并在构建完成后校验桌面端二进制未链接调试符号，同时在产物旁写出 `CREDITS.md`：

```sh
# 按 game.yaml 的导出预设构建（未配置时默认构建全部六个主要平台）
go tool game release

# 构建商店提交格式的包，而非直接下载的安装器
go tool game release -channel store -target macos,windows,linux,ios,android
```

`nsgo build` 会构建剥离调试符号的正式版二进制，在 `<output>/<name>-<version>-<target>` 下为每个目标生成目录，并输出可分发的发布文件。项目模板已在 `nsgo.yaml` 中声明 `build.release_tags: [release]`，因此 `nsgo build -release`（以及 `-channel store` / `-channel steam`）会自动应用 `release` 构建标签，且不影响 `nsgo dev` 和 `nsgo test`（不要把 `release` 加入 `build.tags`，该字段会同时作用于开发与测试构建）。对于未配置 `build.release_tags` 的项目，可传入 `GOFLAGS=-tags=release`：

```sh
# 按 nsgo.yaml 中配置的目标构建并应用 build.release_tags
go tool nsgo build -release

# 构建当前机器上 Go 与 Xcode 支持的全部目标
go tool nsgo build -release -target all

# 构建商店提交格式的包（store 与 steam 通道会自动应用 build.release_tags）
go tool nsgo build -channel store -target macos,windows,linux,ios,android
```

`-channel` 控制打包格式与更新通道：

- **`direct`**（默认）：直接分发安装器与压缩包（`.dmg`、NSIS `.exe`、`.deb`/Arch/`.AppImage`、`.apk`、`.ipa`、Web `.zip`）。
- **`store`**：应用商店提交包（Mac App Store `.pkg`、Microsoft Store `.msix`、Flathub `.tar.gz` + Flatpak 清单、Google Play `.aab`、iOS `.ipa`）。
- **`steam`**：用于 macOS、Windows 和 Linux 的未打包桌面端 Depot 目录（`linux_x64` 附带 `steam-launch.sh` 与内置 GTK 4），不含安装器、自更新器或 `steam_appid.txt`。Steamworks 配置、`nsgo-natives.yaml`、SteamPipe 上传、Steam 云存档路径与 Steam Deck 验证清单见[发布到 Steam](steam.md)。
- **`none`**：跳过自动更新源配置，保留直接分发格式。

如果桌面端只需要未打包的应用目录，传入 `-installers=false`。传入 `-run` 可在构建完成后立刻在本机、连接的设备或本地 Web 服务器上运行产物。

### 命名导出预设与特性覆盖

在 `game.yaml` 中为每个预设设置唯一 `name`，即可为同一平台定义多个导出预设，并分别配置 `features`、Go 构建 `tags`、`include` / `exclude` 资源通配过滤，以及按特性键控的顶层 `overrides`：

```sh
# 仅构建单个命名预设到 <output>/steam-demo，并应用其标签、特性与资源过滤
go tool game release -preset steam-demo

# 按该预设的资源过滤条件构建资源并生成清单
go tool game assets -preset steam-demo
```

不传 `-preset` 运行 `go tool game release` 时，会按顺序把每个命名预设分别构建到各自的 `<output>/<name>` 子目录，分别应用各自的 `GOFLAGS` 标签、生成的 `internal/buildfeatures/features.go` 以及过滤后的资源。运行时使用 `project.HasFeature("demo")` 检查预设或平台特性，并用 `gameProject.For(project.Features())` 获取合并后的 `game.yaml` 配置。详见[命名导出预设、特性标签与覆盖](project.md#命名导出预设特性标签与覆盖)。

### 资源交付与包容量上限

当 `game.yaml` 中的导出预设声明了 `delivery`（`main`、`subpackages`、`remote` 与 `caps`）时，`go tool game release` 会在构建前按 `resources/` 校验资源组映射，在 `nsgo build` 完成后按目标平台摆放构建产物，并校验预设的 `caps`（主包 `main` 与打包总量 `total`，不含 `remote`）：

- 在小游戏目标（`minigame_wechat`、`minigame_douyin`）上，`game release` 会在 `nsgo build` 运行期间把分包写入 `nsgo.yaml` 的 `minigame.subpackages`（每个分包沿用预设中的名字，包含其资源组在 `resources/` 下的文件夹），构建结束后再把 `nsgo.yaml` 恢复原样。这样由 NSGo 自己把文件移到 `subpackages/<name>/resources/`、在 `game.json` 中声明、为运行时建立映射，并在文件已移出主包之后检查微信和抖音的包体限制。NSGo 会在游戏第一次读取某个分包中的文件时加载该分包。分包名必须是 NSGo 接受的形式：字母、数字、`_` 和 `-`，以字母或数字开头，最多 64 个字符，且不能是 `nsgo-app`。没有 `delivery` 时，`game release` 不改动 `nsgo.yaml`，手写的 `minigame.subpackages` 照常生效。
- 在小程序目标（`miniprogram_*`）上，NSGo 没有对应的键，因此 `game release` 在构建后把分包资源组移至 `subpackages/<name>/resources/`，并按确定顺序将分包声明合并写入 `app.json`（保留 NSGo 自带的 `nsgo-app` 模块分包）。
- 两者的摆放都会同时作用于构建包和 `nsgo build` 复制到 `<output>/releases/minigame/<platform>` 或 `<output>/releases/miniprogram/<platform>` 的副本（`nsgo publish miniprogram` 上传的就是这份副本）；只写平台名（`minigame`、`miniprogram`）的预设会对它构建的每个目标分别摆放。
- 在不支持分包的 Web、桌面端和移动端目标上，`subpackages` 会折叠回主包，一份 `game.yaml` 即可服务全部平台。
- 列入 `remote` 的资源组会从构建包中移除（在 `nsgo build` 之后进行，因此在小游戏上它们仍计入 NSGo 自身的主包检查），并连同内容哈希文件名和规范 `remote.yaml` 清单导出到 `<output>/remote/<target>/`，供 CDN 分发与运行时 `pkg/assets/remote` 的 `remote.With` 加载。
- 若主包或总包体积超过 `caps.main` 或 `caps.total`，`game release` 会失败并输出超限字节数以及每个包中最大的文件列表。YAML 格式与运行时 `SubpackageHost` 加载见[资源交付](project.md#资源交付)与[资源](assets.md#按导出预设交付)。

### 插件构建钩子

设置了[构建钩子](editor.md#构建钩子1281)（`editor.Plugin.BuildHooks`）的编辑器插件，在 `go tool game release` 前后的运行方式与在编辑器的构建与发布界面上相同。`game release` 不链接项目的插件，所以当 `game.yaml` 的 `plugins:` 列出了插件时，它会运行项目自己的编辑器命令（查找方式与 [`game editor`](cli.md#editor) 相同）：在每次 `nsgo build` 之前带上 `-build-hook before -build-info <file.json>`，在包校验完毕、致谢文件写好之后带上 `-build-hook after`，每个预设构建各运行一次。JSON 文件描述这次构建：项目目录、预设的平台、构建目标、输出目录、发布通道以及是否为演练。该命令不打开窗口地打开项目，打印要运行的钩子（`build hooks before: levels`），并按 `plugins:` 的顺序运行它们；钩子返回的错误会注明插件，并在后续步骤运行前终止发布。

```sh
# 列出钩子并让它们检查将要做的事，不构建也不写入任何内容
go tool game release -dry-run
```

`-dry-run` 会在打印的 `nsgo build` 命令前后以 `BuildInfo.DryRun` 运行钩子，因此它们会被列出、可以检查各自的输入，而 `BuildInfo.WriteFile` 不写入任何内容。列出了插件但没有自己的编辑器命令的项目会跳过钩子并给出提示；运行 `go tool game generate editor` 添加一个即可。没有列出插件的项目完全不会运行编辑器命令。

## 示例游戏下载

每次发布都会在 [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases) 上随版本附带由 `go tool game release` 构建的可游玩示例游戏 Cave Run（`examples/caverun`），详见[最新发布页](https://github.com/nsgo-dev/nsgo-game/releases/latest)中的 **Sample game (Cave Run)** 表格：

- **Web**：`cave-run-<version>-web.zip`（静态 WebAssembly 包）
- **Android**：`cave-run-<version>-android-arm64.apk`（使用固定发布密钥签名，新版本可直接覆盖安装旧版本）
- **macOS**：`cave-run-<version>-macos-arm64.dmg` 与 `cave-run-<version>-macos-x64.dmg`（使用 Developer ID 签名并公证）
- **Windows**：`cave-run-<version>-windows-x64-setup.exe`
- **Linux**：`cave-run-<version>-linux-x64.deb`、`cave-run-<version>-linux-x64.pkg.tar.gz` 与 `cave-run-<version>-linux-x64.AppImage`
- **署名与校验和**：`CREDITS.md` 以及每个包的 `.sha256` 文件

GitHub Releases 不附带 iOS `.ipa` 构建，因为 iOS 分发需要通过 TestFlight 或 App Store。

## 为资源署名

资源采用的多数许可证（包括知识共享署名许可和 SIL 开放字体许可证）都要求随游戏附上作者和许可证。把它们记录在每个资源旁边导入设置附属文件（`hero.png.import.yaml`）的 `credit` 部分；为每个平台运行 `nsgo build` 的 `go tool game release` 随后会在各个包旁边写出 `CREDITS.md`，供商店页面或下载页面使用，并且只要 `game.yaml` 的 `assets` 部分里有资源缺少署名就拒绝构建。`go tool game credits` 不构建，只检查署名并打印该文件；在发布之前运行 `go tool game credits -out resources/CREDITS.md` 还能让每个包内都带上它，因为 `nsgo build` 会把 `resources` 文件夹复制进每个包（见[命令行](cli.md#credits)）。游戏从 `assets` 部分之外加载的资源不会被列出，需要自行署名。

## 各目标平台说明

下表说明六个主要构建目标的打包与商店分发格式；各平台具体的运行时功能支持情况、实验性目标（鸿蒙、tvOS、watchOS、小程序与小游戏）状态及上游缺口见[平台支持](platforms.md)。

| 平台 | 目标名 | 直接分发（`-channel direct`） | 商店发布（`-channel store`） | 构建主机要求 |
| --- | --- | --- | --- | --- |
| macOS | `macos_arm64`、`macos_x64`（`macos`） | `.app` + `.dmg` | 沙盒 `.pkg` | 签名与公证需 macOS |
| Windows | `windows_x64`、`windows_arm64`（`windows`） | `.exe` 目录 + NSIS 安装程序 | `.msix` | 任意平台（Go 交叉编译） |
| Linux | `linux_x64`、`linux_arm64`（`linux`） | 二进制目录 + `.deb`、Arch 包、`.AppImage` | `.tar.gz` + AppStream + Flatpak 清单 | 任意平台（Go 交叉编译） |
| Web | `web` | 静态 WebAssembly 站点 + `.zip` | 同静态站点 | 任意平台 |
| iOS | `ios`、`ios_simulator` | `.ipa` | `.ipa` | macOS + Xcode |
| Android | `android_arm64`（`android`）、`android_x64` | `.apk` | `.aab` | 任意平台（`android_x64` 需 NDK） |

游戏主机（Nintendo Switch、PlayStation 和 Xbox）不是目标平台：它们的 SDK 受保密协议（NDA）约束，且需要 C 工具链，而 NSGo 只用 Go。

### macOS

构建 Apple Silicon、Intel 或同时构建两者：

```sh
go tool nsgo build -target macos
```

- **代码签名**：未设置签名身份时，macOS 应用包不签名，声明的权限（entitlements）会写到 `.app` 旁边的 `<App>.entitlements`，供自行签名使用。`-sign -` 使用临时签名（ad hoc），仅适合本机测试，下载后会被 Gatekeeper 拦截。直接分发请通过 `sign.identity` 或 `-sign` 指定 Developer ID Application 证书：
  ```sh
  go tool nsgo build -target macos -sign "Developer ID Application: Example Studio (TEAMID)"
  ```
- **公证（Notarization）**：为了让其他 Mac 无警告打开，请在 `sign.notarize` 或 `-notarize <profile>` 指定通过 `xcrun notarytool store-credentials` 保存的钥匙串配置。在 CI 环境中，可改为设置 App Store Connect API 密钥环境变量：`NSGO_NOTARY_KEY`（`.p8` 路径）、`NSGO_NOTARY_KEY_ID` 和 `NSGO_NOTARY_ISSUER`。`nsgo build` 会自动提交 `.dmg`（或打包的 `.app`）、等待审核并将票据装订（staple）到 `.app` 和 `.dmg` 上。
- **Mac App Store**：设置 `macos.category`（例如 `public.app-category.games`）、`sign.macos_profile`（Mac App Store 描述文件）以及可选的 `sign.installer`（Mac Installer Distribution 证书），然后以 `-channel store` 构建：
  ```sh
  go tool nsgo build -channel store -target macos
  ```
  `nsgo build` 会启用 App Sandbox 签名并生成可供 `go tool nsgo publish macos` 上传的 `.pkg` 安装包，见下文[发布到商店](#发布到商店)。

### Windows

构建 x64、ARM64 或两者：

```sh
go tool nsgo build -target windows
```

- **直接分发**：生成应用目录和 NSIS 安装程序（默认 `-installers=true`）。在 `nsgo.yaml` 中填写 `windows.publisher` 和 `copyright`，用于填充可执行文件元数据和卸载项信息。
- **代码签名**：为可执行文件和安装程序签名以避免 SmartScreen 拦截警告。通过 `-certificate`（或 `sign.certificate`）指定 PKCS#12 `.pfx` 证书，用环境变量 `NSGO_CERTIFICATE_PASSWORD` 提供密码，并可设置 RFC 3161 时间戳服务器（`-timestamp-url` / `sign.timestamp_url`，默认为 `http://timestamp.digicert.com`）：
  ```sh
  NSGO_CERTIFICATE_PASSWORD="$PFX_PASSWORD" \
    go tool nsgo build -target windows -certificate certs/win.pfx
  ```
  如果证书在硬件令牌或云签名服务中，请使用 `-sign-command`（或 `sign.sign_command`），其中 `%1` 代表待签名文件路径。
- **Microsoft Store**：在 `nsgo.yaml` 中填写 Partner Center 分配的 `windows.store.identity`、`windows.store.publisher`（`CN=...`）和 `windows.store.publisher_name`，再运行 `-channel store` 生成 `.msix` 包（包本身不签名，由商店发布时签名）：
  ```sh
  go tool nsgo build -channel store -target windows
  ```

### Linux

构建 x64、ARM64 或两者：

```sh
go tool nsgo build -target linux
```

- **直接分发**：生成 `.deb`（Debian/Ubuntu）、Arch 软件包和 `.AppImage`。在 `nsgo.yaml` 中配置桌面元数据：
  ```yaml
  linux:
    categories: [Game]
    maintainer: "Example Studio <games@example.com>"
    summary: "A 2D adventure game"
    license: MIT
  ```
  若游戏附带了外部辅助程序，可通过 `linux.depends` 和 `linux.recommends` 声明额外依赖。
- **Flathub / Flatpak**：使用 `-channel store` 会生成包含 `<id>.metainfo.xml` AppStream 元数据的 `.tar.gz` 归档，以及面向 GNOME 运行时的 `flatpak/<id>.yml` 清单（可用 `linux.flatpak_runtime` 覆盖默认运行时版本）。可将清单提交到 Flathub，或本地用 `flatpak-builder` 构建。

### Web

构建静态 WebAssembly 发布包：

```sh
go tool nsgo build -target web
```

部署前可直接在本地启动静态服务验证正式构建：

```sh
go tool nsgo build -target web -run
```

`dist/<name>-<version>-web/` 中包含 HTML、JS、带哈希的 WebAssembly 模块及其旁的预压缩 Brotli（`.wasm.br`）与 gzip（`.wasm.gz`）副本，以及 `resources/` 文件，同时 releases 目录会生成一份 `.zip` 压缩包。将目录内容上传到任意静态托管服务（GitHub Pages、Cloudflare Pages、Netlify、itch.io 或 S3）即可上线。注意浏览器要求在首次用户手势之后才能播放音频（详见 [sound](sound.md)）。

- **离线缓存**：在 `nsgo.yaml` 中设置 `web.offline: true`，生成带完整性校验的 Service Worker（`nsgo-sw.js`），在首次启动后缓存整个发布版本，使再次访问时无需重新下载未变更文件即可快速启动。
- **下载进度条**：在 Go 启动前的 `.wasm` 下载阶段，NSGo 加载器（`nsgo.js`）会自动插入 `<progress class="nsgo-load-progress">` 进度条。要在游戏独立页面中替换它，可在 `nsgo.yaml` 中用 `web.host` 指定一个导出 `onProgress({ loaded, total })` 的 JS 模块（未知大小时 `total` 为 `null`，启动结束时调用 `onProgress(null)` 清理界面）；嵌入其他页面时也可向 `mount(element, url, options)` 传入 `onProgress`。完整的 Web 与移动端首屏加载指南见[更小的下载与更快的启动](small-downloads.md)。

#### 托管与嵌入

上传目录时保留生成的文件名和响应头。只有 `.wasm` 响应的 `Content-Type: application/wasm` 才能让浏览器边下载边编译；`application/octet-stream` 仍可运行，但会先缓存整个模块。加载器始终请求 `.wasm` 文件，因此旁边的 `.wasm.br` 和 `.wasm.gz` 只有在服务器用压缩副本的内容、对应的 `Content-Encoding` 与 `Vary: Accept-Encoding` 响应这个请求时才会生效；只针对 `.wasm.br` 路径的响应头规则永远不会被用到。

| 托管服务 | 建议设置 |
| --- | --- |
| GitHub Pages | 原样上传目录。Pages 会即时对 `.wasm` 响应做 gzip 压缩，但从不提供 `.wasm.br` 或 `.wasm.gz` 副本，也无法设置 `Cache-Control`。 |
| Netlify | Netlify 会自行压缩响应，不会为 `.wasm` 请求提供旁边的压缩副本。用 `_headers` 文件给带哈希的模块、加载器和资源加上 `Cache-Control: public, max-age=31536000, immutable`。 |
| Cloudflare Pages | 使用 Pages Function（静态重定向无法匹配 `Accept-Encoding`）按 `Accept-Encoding` 用 `.br`/`.gz` 响应 `.wasm` 请求，设置 `Content-Type: application/wasm`、`Content-Encoding` 与 `Vary`，并把带哈希的文件缓存一年。 |
| S3/CloudFront | 上传 `.wasm.br` 和 `.wasm.gz` 对象时写入 `Content-Type: application/wasm`、对应的 `Content-Encoding` 和 `Cache-Control` 元数据，并添加一个 CloudFront Function，按 `Accept-Encoding` 把 `.wasm` 请求改写到其中之一。把 `Accept-Encoding` 加入缓存键，分别缓存 Brotli 与 gzip。 |
| nginx | 开启 `gzip_static on`，并在装有 `ngx_brotli` 模块时开启 `brotli_static on`，在 `types` 中保留 `application/wasm wasm;`，并为带哈希的文件发送长期不可变缓存。 |

嵌入游戏时，为 iframe 授予它需要的权限：

```html
<iframe src="game/index.html" allow="autoplay; fullscreen; gamepad" allowfullscreen></iframe>
```

带沙箱的 iframe 需要在 `sandbox` 中包含 `allow-scripts` 和 `allow-same-origin`，游戏使用指针锁定视角时再加入 `allow-pointer-lock`。没有 `allow-same-origin` 时，浏览器存储和离线 worker 会使用唯一来源，无法与游戏正常的存档数据共享。一个门户在同一来源托管多个游戏时，应让每个游戏使用独立来源或给存储键加命名空间，因为 Web 存档存储和配额按来源共享。音频和全屏仍需要用户手势，iPhone Safari 不提供元素全屏，因此在那里使用页面的全屏回退方案。

#### Web 宿主桥接

嵌入页面通过 NSGo 的宿主通道驱动游戏；`pkg/hostbridge` 把这条通道固定成一套稳定契约，让同一个门户 JavaScript 对每个基于这一层构建的游戏都有效，而不必每个游戏各自注册事件名。游戏发出的事件按发出顺序到达宿主。

| 方向 | 事件 | 载荷 | 含义 |
| --- | --- | --- | --- |
| 宿主 | `pause` | 无 | 暂停循环。 |
| 宿主 | `resume` | 无 | 结束宿主暂停；若游戏本身处于暂停状态则保持暂停。 |
| 宿主 | `mute` | 无 | 挂起混音器，包括豁免暂停的声音和音乐。 |
| 宿主 | `unmute` | 无 | 释放宿主的挂起。 |
| 游戏 | `loadingProgress` | `{loaded, total}` | 通过 `WatchGroup` 监视的资源组中已加载的条目数。 |
| 游戏 | `loaded` | 无 | 被监视的资源组加载完成。 |
| 游戏 | `gameplayStart` | 无 | 玩家进入游戏过程。 |
| 游戏 | `gameplayStop` | 无 | 游戏过程停止，例如暂停菜单、结算画面或游戏结束。 |

在创建循环和混音器的地方接入一次桥接，并告知首个资源组：

```go
bridge := hostbridge.Attach(cx, &loop, mixer)
bridge.WatchGroup(manager.Group("first"))
```

`WatchGroup` 接受 `*assets.Group`，不使用 `assets.Manager` 加载的游戏也可传入任何具有 `Loaded`、`Total` 和 `Done` 方法的值。它会发送资源组的初始计数、加载过程中的每次变化，最后发送 `loaded`；模块下载结束后，门户的加载条因此仍能继续前进。围绕游戏过程调用 `GameplayStarted` 和 `GameplayStopped`，`examples/caverun` 在进入游戏、暂停、恢复、胜利或失败时就是这样做的。

暂停和静音是宿主在游戏自身状态之上持有的控制。宿主 `pause` 保持与 `Loop.SetPaused` 组合生效：在宿主暂停之前或期间由游戏设置的暂停在 `resume` 后仍保持暂停，而在宿主保持生效期间游戏取消暂停则会等到 `resume` 后恢复。两次 `mute` 只持有一个混音器挂起，一次 `unmute` 即释放它，因此游戏中其他来源的挂起（例如过场动画）仍保留自己的控制。在没有宿主的目标上一切都是空操作，因此同一份代码可以运行在桌面构建和测试中。

**宿主模块示例。** 游戏自己的页面可以通过 `nsgo.yaml` 中 `web.host` 指定的 JavaScript 宿主模块访问同一通道。加载器在应用启动前调用模块的 `createHost(player)`；`player.hostEvent(name, payload)` 发送宿主事件，`createHost` 返回的对象在 `call(name, args)` 中应答应用的调用，并在 `post(name, data)` 中处理游戏发出的事件。即使游戏不发起调用，加载器也要求存在 `call`。下面这个模块把契约转发给 Poki SDK，并在商业广告时段前后处理暂停与静音。它是示例，不是随仓库发布的文件：

```js
// web/host.js：发布到门户的游戏所使用的宿主模块。页面会在应用之前加载
// 门户 SDK；nsgo.yaml 用 web.host 指定这个模块。
let player

export async function createHost(p) {
  player = p
  await PokiSDK.init()
  const bar = document.querySelector("#game-loading progress")
  return {
    // 应用的调用。这个游戏不发起调用，但加载器要求该函数存在；模块未
    // 实现的调用会带着消息失败。
    call(name) {
      throw new Error(`the host does not answer ${name}`)
    },
    // 游戏发出的事件。
    post(name, data) {
      switch (name) {
        case "loadingProgress":
          if (bar && data.total > 0) bar.value = data.loaded / data.total
          break
        case "loaded":
          PokiSDK.gameLoadingFinished()
          break
        case "gameplayStart":
          PokiSDK.gameplayStart()
          break
        case "gameplayStop":
          PokiSDK.gameplayStop()
          break
      }
    },
  }
}

// 页面用 window.dispatchEvent(new Event("portal-ad-break")) 开始广告时段。
// Poki 本身没有暂停或静音调用，且其广告时段的回调可能不会执行，所以先
// 暂停并静音游戏，等 promise 结束后再恢复。
window.addEventListener("portal-ad-break", async () => {
  player.hostEvent("pause", null)
  player.hostEvent("mute", null)
  await PokiSDK.commercialBreak()
  player.hostEvent("resume", null)
  player.hostEvent("unmute", null)
})
```

页面用 `mount(element, url, options)` 嵌入游戏时，会从 `mount` 得到 player，可以直接在自己的暂停界面或广告时段前后调用 `player.hostEvent`，无需模块。CrazyGames SDK v3 提供对应的 `SDK.game.loadingStart`/`loadingStop`、`SDK.game.gameplayStart`/`gameplayStop` 调用；在其广告回调中，`adStarted` 时发送 `pause` 和 `mute`，`adFinished` 或 `adError` 时发送 `resume` 和 `unmute`。

#### Web 门户

Poki、CrazyGames 和 Newgrounds 都要求提交一个自包含的 Web 目录（或根目录包含 `index.html` 的单个 `.zip`），所有资源通过相对路径加载，遵守门户的生命周期与音频规则，并且在广告间隔期间不会出现按键卡住或音频泄露。

**单目录上传。** 使用 `go tool nsgo build -target web` 构建，并上传 `dist/<name>-<version>-web/`（或 NSGo 在旁生成的发布 `.zip` 压缩包）。把所有运行时资源放在 `resources/` 下以确保路径相对于 `index.html` 解析，不要硬编码绝对来源，并为每个游戏的 `core.Storage` 键加上命名空间，因为门户经常在同一来源下托管多款游戏。

**在 `game.yaml` 与 Go 中接入 `liveops.Portal`。** 在 `game.yaml` 中声明 `portal:`（`provider: auto`、`poki`、`crazygames` 或 `none`，并可配置用于本地测试的 `scriptURL`），然后将 `gameProject.Portal.EffectiveProvider()` 连同 `hostbridge.Bridge` 和 `input.Actions` 一起传给 `liveops.NewPortal`：

```yaml
portal:
  provider: auto
```

`auto` 在 `js/wasm` 上自动检查 `window.location.hostname`、`document.referrer` 以及页面已注入的 SDK 全局对象，在桌面端、移动端和测试中退化为 `liveops.PortalNone`，从而让同一套代码适配所有目标。完整示例见 `examples/slidegem`。

**各门户审核检查项：**

| 门户 | 生命周期与广告 | 音频、输入与平台检查 |
| --- | --- | --- |
| **Poki** | 调用 `PokiSDK.init()`，首个可玩场景就绪后调用 `gameLoadingFinished()`，进入游玩调用 `gameplayStart()`，暂停/菜单/结算调用 `gameplayStop()`，局间调用 `commercialBreak()`，自选奖励调用 `rewardedBreak()`。 | 每次广告前必须暂停循环、挂起混音器并重置按住的输入（`input.Actions.Reset`）；仅在广告 Promise 结束后恢复音频与循环；**仅当** `rewardedBreak()` 解析为 `true` 时才发放奖励（拒绝、`false` 或超时一律不发放）。 |
| **CrazyGames（SDK v3）** | 调用 `SDK.init()`、`game.loadingStart()` / `loadingStop()`、`gameplayStart()` / `gameplayStop()`、胜利或高光时刻调用 `happytime()`，以及 `ad.requestAd("midgame" \| "rewarded", {adStarted, adFinished, adError})`。 | 启动时及通过 `addSettingsChangeListener` 监听 `game.settings.muteAudio`；当 `muteAudio` 仍为 `true` 时广告结束后继续保持静音；广告期间暂停、静音并重置输入；`adError` 或超时一律不发放激励奖励。 |
| **Newgrounds** | 在 `achievements.yaml` 的 `platforms.newgrounds` 声明勋章 ID（配合 `achievements.NewgroundsReporter`），在 `leaderboards.yaml` 的 `newgrounds` 声明记分板 ID（配合 `leaderboard.WithNewgrounds`）。 | Newgrounds 通过 iframe 查询参数传递 `ngio_session_id`（`js/wasm` 上省略 `SessionID` 时会自动读取）。若在 Project Settings 开启加密则配置 AES-128 `EncryptionKey`，并在游客未登录（`ErrUnauthenticated`）时保证游戏仍可正常游玩。 |

**使用本地 SDK 模式测试：**

- **Poki**：使用 Poki SDK 本地模式或 Poki Inspector（`poki-sdk.js` 在 `localhost` 下自动进入本地调试模式，或用 `portal.scriptURL` 指向本地桩脚本），核对控制台事件顺序：`init` -> `gameLoadingFinished` -> `gameplayStart` -> `gameplayStop` -> `commercialBreak` -> `rewardedBreak`（同时测试 `true` 与 `false`/错误分支）。
- **CrazyGames**：在 CrazyGames 本地 QA Tool 中运行 `go tool nsgo build -target web -run`（SDK v3 在 `localhost` 上自动模拟广告），在广告前和广告中切换 `muteAudio`，验证 `adFinished` 和模拟 `adError` 路径都能正确恢复游戏且错误时不发奖。
- **Newgrounds**：将预览 ZIP 上传至 Newgrounds Project Preview（或在本地使用 `Debug: true` 与测试 `SessionID` / 模拟 `HTTPClient`），在 Newgrounds.io 调试日志中核对 `App.checkSession`、`Medal.unlock`、`ScoreBoard.postScore` 和 `ScoreBoard.getScores`。

### iOS

需要在安装了 Xcode 的 macOS 上构建。可构建真机 `.ipa` 或模拟器包：

```sh
go tool nsgo build -target ios
go tool nsgo build -target ios_simulator
```

- **签名**：通过 `sign.profile`（或 `-profile`）提供与 `id` 匹配的 App Store、Ad Hoc 或 Development 描述文件。`nsgo build` 会自动从钥匙串选择匹配的签名证书，也可以用 `sign.identity`（或 `-sign`）显式指定。
- **商店提交注意事项**：
  - 用 `go tool nsgo publish ios` 把已签名的商店 `.ipa` 上传至 App Store Connect / TestFlight，见下文[发布到商店](#发布到商店)。
  - 每次上传都必须递增 `build_number`（`CFBundleVersion`）。
  - 使用 `apple.requires_full_screen` 和 `apple.orientations`（`portrait`、`portrait_upside_down`、`landscape_left`、`landscape_right`）配置 iPad 分屏与屏幕方向，并在 `apple.info` 下添加所需的 `Info.plist` 字段。`apple.orientations` 声明全屏 iPad 允许的方向，而游戏在运行时通过 `cx.RequestOrientation` 发出的请求在 iPhone 和 iPad 上都会生效（见[手机上的屏幕方向](screen.md#手机上的屏幕方向)）。在 iPad 上，UIKit 只允许两者共有的方向，因此要列出游戏请求的每个方向，例如横屏游戏列出 `landscape_left` 和 `landscape_right`；请求与 `apple.orientations` 没有共同方向时，iPad 将没有可用的方向。

### Android

构建 ARM64（只需要 Go，使用 `CGO_ENABLED=0`，无需 Android SDK 或 NDK）：

```sh
go tool nsgo build -target android_arm64
```

如需同时构建 `android_x64`（用于 x86_64 模拟器或 Chromebook），请安装 Android NDK 后传入 `-target android_arm64,android_x64`。

- **创建上传密钥**：用 JDK 的 `keytool` 创建 PKCS#12 上传密钥库，按提示填写身份信息并设置强密码。密钥文件和密码不要提交到版本库，并妥善备份：
  ```sh
  mkdir -p certs
  keytool -genkeypair -v -keystore certs/upload.p12 -storetype PKCS12 -alias upload -keyalg RSA -keysize 2048 -validity 10000
  ```
- **签名**：通过 `sign.keystore`（或 `-keystore`）指定这个 PKCS#12 或 JKS 密钥库，通过 `sign.key_alias`（或 `-key-alias`）指定密钥别名。切勿把密码写入 `nsgo.yaml`，请使用环境变量传递：
  ```sh
  NSGO_KEYSTORE_PASSWORD="$STORE_PW" NSGO_KEY_PASSWORD="$KEY_PW" \
    go tool nsgo build -channel store -target android_arm64 \
    -keystore certs/upload.p12 -key-alias upload
  ```
  未配置密钥库时，`nsgo build` 会使用项目自带的调试密钥签名 APK（仅限侧载测试，无法上传 Google Play）。
- **Google Play**：使用 `-channel store` 生成已签名的 `.aab`（Android App Bundle），再按下文[发布到商店](#发布到商店)用 `go tool nsgo publish -target android` 上传。每次上传需递增 `build_number`（`versionCode`），按 Google Play 当前要求设置 `android.target_sdk`（`minSdkVersion` 为 28），并在 `android.permissions` 下声明额外权限。
- **中国大陆商店（无 Google Play 服务）与鸿蒙**：关于版号与 ISBN、工信部 APP 备案、首次启动隐私弹窗、华为/小米/OPPO/vivo/荣耀/TapTap 等渠道的已签名 `.apk` 分发、无 Google 服务时各在线包的替代方案，以及鸿蒙与小程序预览状态，详见[在中国大陆发布](shipping-china.md)。
- **屏幕方向**：清单不固定屏幕方向；游戏在运行时通过 `cx.RequestOrientation` 请求游玩时的方向（见[手机上的屏幕方向](screen.md#手机上的屏幕方向)）。

### 微信与抖音小游戏和小程序发布

“构建与发布”界面的上传审核提供微信与抖音小游戏目的地（`PublishDestWeChatGame`、`PublishDestDouyinGame`）和小程序目的地（`PublishDestWeChat`、`PublishDestDouyin`）。`minigame` 或 `miniprogram` 导出预设的条目上传到该预设所列第一个微信或抖音目标对应的目的地；未列出目标的预设会构建该平台的全部目标（微信在前），因此上传到微信。`SetReleaseUploadDestination` 可以把条目改指其他目的地。条目的产物是 `nsgo build` 复制工程所到的目录 `<output>/releases/minigame/<platform>` 或 `<output>/releases/miniprogram/<platform>`，也就是 `nsgo publish miniprogram` 上传的内容。

AppID 从 `nsgo.yaml` 中 NSGo 构建时使用的键读取（见[在中国大陆发布](shipping-china.md)）：小游戏读 `minigame.appid.wechat` 或 `minigame.appid.douyin`，未设置时与 `nsgo build` 一样回退到 `miniprogram.appid.<platform>`；小程序读 `miniprogram.appid.<platform>`。该行会显示 AppID，缺失时指出要设置的键。AppID 不是机密：在密钥表单的账号栏中输入的 AppID，或传给 `SetMiniProgramAppID` 的 AppID，会先经过校验（`wx` 或 `tt` 开头，后接字母和数字），再写入 `nsgo.yaml` 的对应键，其他键和注释保持不变；上传密钥只保存在系统钥匙串中。

上传密钥是可选的。有密钥时，微信上传用它运行 `miniprogram-ci`，抖音小程序把它作为 `tma` 的令牌；没有密钥时，`nsgo publish miniprogram` 调用本机已登录的微信开发者工具、`tmg`（抖音小游戏，不使用密钥）或 `tma`。条目下方的说明栏（`SetReleaseUploadDescription`）设置 `-desc`，一行，至多 200 个字符；留空时 `nsgo publish` 使用 `nsgo <版本号>`。

每个条目另有两个控件，都作用于构建好的发布目录：

- **手机预览**（`PreviewMiniProgram`）：运行 `nsgo publish miniprogram -preview=<png>`，上传一个预览版本。平台工具写出一张只有该应用的管理员、开发者和体验者能扫描的二维码图片；该行显示这张图片，并把它作为 `<target>-preview.png` 保存在构建输出目录中。编辑器从不自行编码二维码，预览也不会记为一次发布。
- **检查上传 IP**（`CheckMiniProgramUploadIP`）：用已保存的密钥运行 `nsgo publish miniprogram -check`，它预览一个临时工程，询问微信该密钥的 IP 白名单是否接受本机。不接受时，该行会指出厂商看到的地址，即需要加入白名单的地址（`MiniProgramStatus.ReportedIP`、`ParseMiniProgramRefusedIP`）；公网 IP 查询服务报告的可能是代理的地址。

预览、IP 检查或上传如果因密钥本身被厂商拒绝（`IsMiniProgramKeyRejection`），已保存的密钥会被标记为已拒绝（`MiniProgramStatus.KeyRejected`）；保存新的密钥后标记清除。只有开发者本人能发起预览、IP 检查或上传：无论权限配置如何，代理的调用都会被拒绝（`ErrMiniProgramPersonOnly`、`ErrUploadRequiresPersonConfirmation`）。密钥绝不会出现在快照、日志行或报错中：工具输出中密钥本身及其每一行、PEM 块以及密钥文件路径都会被移除。

在用户确认的上传开始前，`ValidateMiniProgramPreflight` 会检查 AppID、`major.minor.patch` 形式的版本（如 `1.2.3`）、说明，有密钥时还检查它至少 16 字节；如果传入了来源 IP 和白名单，还会检查该地址是否落在某个白名单前缀内。上传会运行 `nsgo publish miniprogram -target <target> -version <version> [-desc=<文本>] <发布目录>`。上传、预览和检查都通过 `NSGO_MINIPROGRAM_UPLOAD_KEY` 传递密钥，并在 180 秒后停止。小程序的 AppID 通过 `NSGO_MINIPROGRAM_APP_ID` 传递；小游戏的编辑器不设置它，并移除从环境继承的值，由 `nsgo publish` 像 `nsgo build` 一样读取 `nsgo.yaml`。自定义的 `Editor.ReleaseUploader` 收到的是同样的请求（`ReleaseUploadRequest.MiniProgramAction`、`Description`、`PreviewQRPath`）。

### Epic Games Store

发布到 Epic Games Store 的桌面游戏通过 [`pkg/online/eos`](epic.md) 中的 `purego` 动态绑定 Epic Online Services（EOS）C SDK，无需 cgo。从 Epic Developer Portal 下载 EOS C SDK，将各桌面系统的共享库（`libEOSSDK-Mac-Shipping.dylib`、`EOSSDK-Win64-Shipping.dll`、`libEOSSDK-Linux-Shipping.so`）及 Epic SDK 许可证文件放入项目本地的 Go 包（例如 `internal/eoslib/`），并在 `internal/eoslib/nsgo-natives.yaml` 中声明：

```yaml
version: 2
libraries:
  macos_arm64:
    - name: libEOSSDK-Mac-Shipping.dylib
      path: lib/macos/libEOSSDK-Mac-Shipping.dylib
      sha256: "<64-hex-sha256-of-libEOSSDK-Mac-Shipping.dylib>"
      licenses: [licenses/EOS_SDK_LICENSE.txt]
  macos_x64:
    - name: libEOSSDK-Mac-Shipping.dylib
      path: lib/macos/libEOSSDK-Mac-Shipping.dylib
      sha256: "<64-hex-sha256-of-libEOSSDK-Mac-Shipping.dylib>"
      licenses: [licenses/EOS_SDK_LICENSE.txt]
  windows_x64:
    - name: EOSSDK-Win64-Shipping.dll
      path: lib/windows-x64/EOSSDK-Win64-Shipping.dll
      sha256: "<64-hex-sha256-of-EOSSDK-Win64-Shipping.dll>"
      licenses: [licenses/EOS_SDK_LICENSE.txt]
  windows_arm64: []
  linux_x64:
    - name: libEOSSDK-Linux-Shipping.so
      path: lib/linux-x64/libEOSSDK-Linux-Shipping.so
      sha256: "<64-hex-sha256-of-libEOSSDK-Linux-Shipping.so>"
      licenses: [licenses/EOS_SDK_LICENSE.txt]
  linux_arm64: []
  ios: []
  ios_simulator: []
  tvos: []
  tvos_simulator: []
```

- 在桌面端代码中导入该包（例如 `_ "example.com/mygame/internal/eoslib"`），NSGo 会在签名前自动将各共享库复制到正确位置（macOS 为 `<Name>.app/Contents/Frameworks/libEOSSDK-Mac-Shipping.dylib`，Windows 在 `<Name>.exe` 同目录，Linux 在 `<Name>` 同目录）。`eos.Open` 会自动探测这些路径。
- 请勿将闭源 EOS SDK 二进制提交到公开仓库，建议在 CI 中从私有制品库拉取。
- 在 `game.yaml` 中配置 `eos.productId`、`eos.sandboxId`、`eos.deploymentId` 和 `eos.clientId`，调用 `cfg.WithArgs(os.Args[1:])` 自动接收 Epic 启动器参数（`-AUTH_TYPE=exchangecode -AUTH_PASSWORD=<code>`）和开发者认证工具参数（`-AUTH_TYPE=developer -AUTH_LOGIN=localhost:6547 -AUTH_PASSWORD=<name>`），并使用 `go tool game release -installers=false` 构建未打包桌面目录供 Epic BuildPatchTool 上传。成就、排行榜与富状态接入见 [eos](epic.md)。

## 商店列表

把商店元数据以 YAML 和 Markdown 纯文本纳入版本库，默认放在 `store/`，也可在 `nsgo.yaml` 中用 `store.dir` 修改目录：

```text
store/
  listing.yaml              # version: 1、default_locale、app_store 与 google_play 设置
  en-US/
    listing.yaml            # version: 1、标题、副标题、简短描述、关键词与 URL
    description.md          # 完整描述；也可改用 YAML 的 description 字段
    release_notes.md        # 更新说明；也可改用 YAML 的 release_notes 字段
    promotional_text.md     # 可选的 App Store 宣传文本
    screenshots/
  zh-Hans/
    listing.yaml
    description.md
    release_notes.md
    screenshots/
```

两层 `listing.yaml` 都必须包含 `version: 1`，并拒绝未知字段。规范的语言目录名会自动映射到各商店的语言代码；也可用 `app_store.locale` 或 `google_play.locale` 单独覆盖。`app_store.bundle_id`、`app_store.version` 和 `google_play.package_name` 默认使用从 `game.yaml` 同步的身份信息。全部字段、媒体类型和各商店覆盖规则见 [NSGo 构建指南](https://nsgo.dev/zh/docs/building/#商店列表)。

每次发布前验证所有语言：

```sh
go tool nsgo publish -store all -dry-run
```

它会检查必填项、语言代码、URL 协议、媒体文件及数量，以及各商店的字符上限，不读取凭据，也不发起 HTTP 请求。这些上限包括：两个商店的标题均为 30 字符，Google Play 简短描述为 80，两个商店的完整描述均为 4000，Google Play 更新说明为 500。App Store Connect 还限制副标题 30、关键词 100、宣传文本 170、更新说明 4000 字符。

要上传验证通过的元数据，运行 `go tool nsgo publish -store appstore,play`；在 `-store play` 后加 `-track production` 还会更新该轨道的发布说明。App Store Connect 读取 `NSGO_APP_STORE_KEY`、`NSGO_APP_STORE_KEY_ID` 和 `NSGO_APP_STORE_ISSUER`，未设置时回退到对应的 `NSGO_NOTARY_*` 变量。Google Play 读取 `NSGO_PLAY_SERVICE_ACCOUNT`。凭据只从环境变量读取，不写进列表文件。

### 商店截图计划

`store/capture.yaml` 记录每张商店截图和封面由哪个场景、哪段输入录像和哪一帧生成，以及各商店需要的尺寸，因此美术更新后可以重建整套图片，差异也能直接看出改了什么：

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

每个镜头声明一个场景和可选的 `.replay.yaml` 输入录像或试玩机器人 `bot`（可附带 `seed`）（路径都相对项目目录；不带场景的镜头由游戏自己的 Go 代码绘制，需通过 `storecapture.Render` 加 `WithCapture` 渲染，项目模板的图库测试就是这样做的；`go tool game capture` 会拒绝它，`-check` 仍会检查其图片）、要截取的固定步 `frame`、以秒为单位的 `time` 或帧范围 `frames`（`start`、`end` 与可选 `fps`，三者至多其一，都不写表示第一帧）、`output` 名称，以及 `sizes`，每项是一个 `preset` 或显式的 `width` 和 `height`。单帧镜头在每个尺寸下的图片是媒体目录（默认 `store/media`）下的 `<output>-<width>x<height>.png`（`store/<locale>/listing.yaml` 可用 `../media/<output>-<width>x<height>.png` 引用，或将 `-out` 直接指向列表的 `screenshots` 目录），而 `frames` 镜头会在 `<output>-<width>x<height>/` 下写出图片序列（`frame-000001.png` ... 与 `movie.yaml`）。预设有 `app_store_iphone`（1290x2796）、`app_store_ipad`（2064x2752）、`google_play`（1920x1080）、`google_play_feature`（1024x500）、`itch_cover`（630x500）和 `minigame_share`（1280x720）；横屏的 App Store 截图写显式尺寸。由 `storecapture.ValidateCover` 校验的封面不得小于 960x540 且宽高比偏离 16:9 不得超过 5%。名为 `gallery` 的镜头是项目模板的图库封面，恰好一个尺寸：1280x720，竖屏模板为 720x1280；名为 `preview` 的镜头是其悬停片段的帧序列，必须声明 `frames`，恰好一个尺寸且横屏不超过 864x486、竖屏不超过 486x864（见[模板图库媒体](templates.md#模板图库媒体)）。计划必须包含 `version: 1`，拒绝未知字段、项目之外的路径以及写到同一路径的两个输出，并且重新编码后字节不变。

`go tool game capture` 与编辑器“构建与发布”界面的**生成商店媒体**操作共用同一条代码路径（`storecapture.Run`）。每个镜头通过 `gamedebug.RecordMovie`（`storecapture.Render`）在确定性固定步模式下运行场景与可选输入录像，按每个目标尺寸渲染图片，校验每张 PNG 的尺寸与宽高比，然后写入 `-out`（默认 `store/media`）。`frame`、`time` 或 `frames.end` 晚于录像最后一步，或晚于 `StepFunc` 以 `storecapture.ErrRunEnded` 报告本局结束的镜头会失败并给出结束时的步数；`gallery` 和 `preview` 镜头的任意截取帧为空白（所有像素同色）时也会失败。传入 `-shot name` 只截取同名镜头；传入 `-check` 只检查现有图片而不重新渲染。

发布前，`go tool game release` 与“构建与发布”界面会在目标商店的列表媒体缺失、与 `store/capture.yaml` 不一致或仍使用模板占位图时发出就绪警告，并在 `game.yaml` 中的游戏标题仍是模板默认标题时给出提醒。

## 发布到商店

上传前先在 App Store Connect 和 Google Play Console 创建应用记录。NSGo 负责上传构建和商店元数据，但处理完成的构建仍需你在各商店中单独提交审核。

对于 App Store Connect 和 TestFlight，iOS `.ipa` 要用 App Store 分发描述文件签名，macOS 商店 `.pkg` 要用团队的安装器身份签名。在安装了 Xcode 的 Mac 上，把 `NSGO_APP_STORE_KEY` 设为 App Store Connect `.p8` 密钥的路径或内容，并设置 `NSGO_APP_STORE_KEY_ID` 和 `NSGO_APP_STORE_ISSUER`；该密钥要有权访问此应用并上传构建。然后把已签名的包传给对应命令：

```sh
go tool nsgo publish ios path/to/MyGame.ipa
go tool nsgo publish macos path/to/MyGame.pkg
```

命令会检查包内构建号、上传包并报告 Apple 的处理结果。下次上传前递增 `build_number`。macOS 的构建号要跨所有应用版本递增；iOS 可以在新版本重新安排构建号序列。

对于 Google Play，启用 Google Play Developer API，并授予服务账号向目标轨道发布此应用的权限。把 `NSGO_PLAY_SERVICE_ACCOUNT` 设为服务账号 JSON 密钥的内容或文件路径，构建已签名的 App Bundle，然后发布：

```sh
GOFLAGS=-tags=release go tool nsgo build -channel store -target android
go tool nsgo publish -target android -track internal
```

`publish` 会在 `build.output/releases` 中查找当前项目版本的 `.aab`。有多个匹配文件时，在参数后传入要上传的 `.aab` 路径。轨道可以填写 `internal`、`production` 或封闭测试轨道的 ID。NSGo 从包中读取包名和版本代码，确认版本代码高于该轨道上的所有版本后，上传包并提交发布。

### 发布记录

在编辑器的“构建与发布”界面每成功上传一次（itch.io、Google Play 内部测试或 TestFlight），都会记录到 `.game/publish/<destination>.yaml`，位于项目不纳入版本库的 `.game` 文件夹下。记录包含最近一次上传的版本、`nsgo.yaml` 中的 `build_number`、构件名称、SHA-256、大小、上传时间、结果 URL 和结果，以及人在商店控制台确认的每个步骤的时间。该文件带版本号（`version: 1`），拒绝未知字段，原子写入，永远不包含凭据。新的上传会清除上一版本的确认，保留应用级的确认，例如商店账号。

## 商店合规

用 `nsgo.yaml` 跟踪包外各项发布问卷的进度：

```yaml
compliance:
  app_store: { age_rating: false }
  google_play: { data_safety: false }
  steam: { content_survey: false }
```

完成问卷后将对应条目标记为 `true`。匹配的 `-channel store` 或 `-channel steam` 构建会提醒你处理仍为 `false` 的条目；不想在 YAML 中跟踪的条目可以省略。

- 在 App Store Connect 填写[年龄分级问卷](https://developer.apple.com/help/app-store-connect/manage-app-information/set-an-app-age-rating)和[应用隐私信息](https://developer.apple.com/help/app-store-connect/manage-app-information/manage-app-privacy)。加密出口合规问题按上文 [Apple 隐私清单与出口合规](#apple-隐私清单与出口合规)填写。
- 在 Play Console 填写[数据安全表单](https://support.google.com/googleplay/android-developer/answer/10787469)。仅通过内部测试轨道分发的应用可免填。
- 在提交游戏审核前，在 Steamworks 填写[内容调查](https://partner.steamgames.com/doc/gettingstarted/contentsurvey)。
