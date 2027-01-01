---
title: 包体积预算
description: 用 `game size` 按体积预算检查 Web、Android 和 iOS 构建。
group: 构建与发布
order: 156
---

`game size` 以 `tooling/sizecheck` 包为基础，基于 Go 标准库（`archive/zip`）测量并强制检查 WebAssembly（`.wasm`）、Android App Bundle（`.aab`）、Android APK（`.apk`）和 iOS App Store Package（`.ipa`）的包体积预算，无需任何外部工具或 SDK 依赖。

## 为什么需要包体积预算

移动端应用商店的下载上限与蜂窝网络阈值会直接影响玩家的安装转化率：

- **Google Play（AAB）**：对单台设备的基础模块压缩下载大小限制为 200 MiB；在通用 APK 中每多打包一个 ABI，原生库体积都会成倍增长。
- **Apple App Store（IPA）**：蜂窝网络下载阈值为 200 MiB（应用瘦身前）；保持主程序、框架和资源目录精简能让玩家在移动网络下更快完成安装。
- **Web（Wasm）**：gzip 后的 `.wasm` 每增加 1 MiB，都会直接拖慢首屏加载和可玩时间。

`game size` 会统计归档中每个条目的压缩与未压缩体积，按内容类别归类，将 Android 原生库按 ABI 拆分，并列出体积最大的文件，帮助开发者在体积回归时立刻定位原因。

在开发构建中，可以用[启动计时](gamedebug.md#启动计时)查看各阶段启动耗时（Web 端从页面导航起点算起，原生平台从 Go 包初始化算起，同时包含首个 `assets.Group` 加载耗时）。对于发布版 Web 构建，仓库还会在 CI 中强制检查端到端启动时间预算（参见[启动时间预算](#启动时间预算)）。

## 默认移动端预算

`tooling/sizecheck` 内置了面向典型 2D NSGo 游戏的默认预算，也可通过 `-budget`、`-budget-mb` 或 `-abi-budget-mb` 覆盖：

| 目标格式 | 默认函数 | 总归档上限 | 单 ABI 原生库上限 | 默认分类上限（压缩后） |
| --- | --- | ---: | ---: | --- |
| Android AAB（`.aab`） | `DefaultAndroidAABBudget` | 50 MiB | 20 MiB | `native_libs` 35 MiB、`dex` 5 MiB、`assets` 25 MiB、`resources` 15 MiB、`manifest_meta` 2 MiB |
| Android APK（`.apk`） | `DefaultAndroidAPKBudget` | 40 MiB | 20 MiB | `native_libs` 30 MiB、`dex` 5 MiB、`assets` 20 MiB、`resources` 15 MiB、`manifest_meta` 2 MiB |
| iOS IPA（`.ipa`） | `DefaultIOSIPABudget` | 50 MiB | - | `executable` 25 MiB、`frameworks` 15 MiB、`assets_car` 15 MiB、`resources` 25 MiB、`lproj` 5 MiB、`code_signature` 2 MiB |

针对本仓库的 CI 体积门禁，[`tools/benchmarks/`](../../../tools/benchmarks/) 目录维护了更严格的基线预算文件（均按实测结果加 5% 裕量设定）：

- [`tools/benchmarks/web-budget.json`](../../../tools/benchmarks/web-budget.json)：四包探针 `./internal/sizeprobe` 原始 `.wasm` 8.35 MiB / gzip 后 2.29 MiB
- [`tools/benchmarks/web3d-budget.json`](../../../tools/benchmarks/web3d-budget.json)：3D 探针 `./internal/sizeprobe3d` 原始 `.wasm` 50.17 MiB / gzip 后 12.12 MiB
- [`tools/benchmarks/caverun-web-budget.json`](../../../tools/benchmarks/caverun-web-budget.json)：Cave Run 原始 `.wasm` 34.95 MiB / gzip 后 8.50 MiB
- [`tools/benchmarks/tap2d-web-budget.json`](../../../tools/benchmarks/tap2d-web-budget.json)：Tap2D 模板原始 `.wasm` 33.64 MiB / gzip 后 8.23 MiB
- [`tools/benchmarks/caverun-android-aab-budget.json`](../../../tools/benchmarks/caverun-android-aab-budget.json)：Cave Run `.aab` 总计 8.97 MiB / 每 ABI 7.72 MiB
- [`tools/benchmarks/android-aab-budget.json`](../../../tools/benchmarks/android-aab-budget.json)：`./internal/sizeprobe` `.aab` 总计 3.10 MiB / 单 ABI 2.21 MiB
- [`tools/benchmarks/ios-ipa-budget.json`](../../../tools/benchmarks/ios-ipa-budget.json)：`./internal/sizeprobe` `.ipa` 总计 2.03 MiB / 主程序 2.02 MiB

## 包内容分类

### Android（`.aab` 与 `.apk`）

| 分类 | 匹配的归档路径 |
| --- | --- |
| `native_libs` | AAB 中的 `base/lib/<abi>/*`（或 `<module>/lib/<abi>/*`），APK 中的 `lib/<abi>/*`；同时按 ABI（`arm64-v8a`、`armeabi-v7a`、`x86_64` 等）分别统计。 |
| `dex` | AAB 中的 `base/dex/*.dex`，APK 中的 `*.dex`。 |
| `assets` | AAB 中的 `base/assets/**`，APK 中的 `assets/**`。 |
| `resources` | AAB 中的 `base/res/**`、`base/resources.pb`，APK 中的 `res/**`、`resources.arsc`。 |
| `manifest_meta` | `AndroidManifest.xml`、`BundleConfig.pb`、`BUNDLE-METADATA/**`、`META-INF/**`、`native.pb`、`assets.pb`。 |
| `other` | 其余条目（例如 `base/root/**` 或 Kotlin 元数据）。 |

### iOS（`.ipa`）

| 分类 | 匹配的归档路径 |
| --- | --- |
| `executable` | `Payload/<App>.app/` 下的主 Mach-O 可执行文件（优先读取 `Info.plist` 中的 `CFBundleExecutable`，缺省回退为 `<App>`）。 |
| `frameworks` | `Frameworks/**`、`PlugIns/**`、`*.dylib` 以及顶层 `SwiftSupport/**`。 |
| `assets_car` | 编译后的资源目录（`Assets.car`、`*.car`）。 |
| `resources` | `Info.plist`、着色器/metallib、图片、音频、字体、瓦片地图、图集、`*.storyboardc/**`、`*.bundle/**` 与 `assets/**`。 |
| `lproj` | 本地化资源目录（`*.lproj/**`）。 |
| `code_signature` | `_CodeSignature/**`、`embedded.mobileprovision`、`SC_Info/**`。 |
| `other` | `PkgInfo`、`Payload/<App>.app/` 之外的文件（如 `iTunesMetadata.plist`、`Symbols/**`）以及未识别文件。 |

## CLI 用法

在仓库根目录运行 `go tool game size`：

```sh
# 使用内置默认预算检查 Android App Bundle
go tool game size -kind aab path/to/app.aab

# 为多 ABI APK 指定更严格的总预算和单 ABI 预算，并输出 Markdown
go tool game size -kind apk -budget-mb 35 -abi-budget-mb 15 -markdown path/to/app.apk

# 检查 iOS IPA 并输出结构化 JSON
go tool game size -kind ipa -json path/to/app.ipa

# 对照 tools/benchmarks/web-budget.json 检查 WebAssembly 探针
GOEXPERIMENT=nojsonv2 go tool game size -kind wasm -budget tools/benchmarks/web-budget.json -markdown
```

除了仓库根目录，也可以从游戏自己的模块运行。直接调用时使用 game 层的命令包：

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game size -kind aab release/MyGame.aab
```

`-budget` 相对于当前工作目录解析。在 wasm 模式下，`-budget-mb` 只替换预算的原始字节上限。对于 AAB、APK 与 IPA，它只替换归档总大小上限；`-abi-budget-mb` 替换 Android 的每 ABI 原生库上限。

### 参数说明

| 参数 | 说明 |
| --- | --- |
| `-kind` | 包类型：`aab`、`apk`、`ipa` 或 `wasm`。省略时根据文件后缀推断，未提供文件时默认为 `wasm`。 |
| `-file` | 包文件路径（`.aab`、`.apk`、`.ipa` 或 `.wasm`），也可作为位置参数传入。 |
| `-budget` | JSON 预算文件路径。`wasm` 模式默认读取相对于工作目录的 `tools/benchmarks/web-budget.json`，移动端模式默认使用内置平台预算。 |
| `-baseline` | 可选的旧版 `game size -json` 报告文件路径，用于展示相对基线的字节与百分比变化量。 |
| `-budget-mb` | 以 MiB 为单位覆盖总包体积上限（需 `> 0`）；在 `wasm` 模式下仅替换原始字节上限。 |
| `-abi-budget-mb` | 以 MiB 为单位覆盖 Android 单 ABI 原生库压缩体积上限（需 `> 0`）。 |
| `-wasm` | 在 `wasm` 模式下指定已构建的 `.wasm` 文件（跳过构建 `target`）。 |
| `-json` | 将结构化报告以 JSON 输出到标准输出。 |
| `-markdown` | 将 GitHub 风格 Markdown 报告输出到标准输出。 |

### 退出码

- `0`：检查完成且所有预算均通过。
- `1`：超出总体积、单 ABI 或任一分类预算（标准输出仍会输出完整空间分解报告），或者预算文件、包或其 ZIP 归档无法读取。
- `2`：参数无效，例如未知的包类型、互相冲突的参数、负数上限或缺少包路径。

### 自定义移动端预算 JSON

可通过 `-budget` 传入自定义预算文件：

```json
{
  "max_total_bytes": 52428800,
  "max_per_abi_bytes": 20971520,
  "max_category_bytes": {
    "native_libs": 36700160,
    "dex": 5242880,
    "assets": 26214400
  },
  "note": "MyGame Android AAB 发布预算"
}
```

省略或 `<= 0` 的字段表示不限制。

## CI 强制检查

[`.github/workflows/nightly.yml`](../../../.github/workflows/nightly.yml) 每晚在 `main` 上运行包体积预算任务和 Web 启动预算任务，也可以在任意分支上手动运行；Pull Request 不运行它们，因为每个任务都要占用一台运行器做完整的发布构建：

1. **`web-size-budget`**：构建 `GOOS=js GOARCH=wasm` 的 `./internal/sizeprobe`，对照 `tools/benchmarks/web-budget.json` 检查体积，再用 `tools/benchmarks/web3d-budget.json` 检查 `./internal/sizeprobe3d`。
2. **`caverun-web-size-budget`**：执行 `game release -target web` 构建 `examples/caverun`，再对照 `tools/benchmarks/caverun-web-budget.json` 检查生成的 `.wasm`。
3. **`tap2d-web-size-budget`**：执行 `game release -target web` 构建 `template/tap2d/template`，再对照 `tools/benchmarks/tap2d-web-budget.json` 检查生成的 `.wasm`。
4. **`caverun-android-size-budget`**：构建 Cave Run 商店 AAB，对照 `tools/benchmarks/caverun-android-aab-budget.json` 检查体积。
5. **`android-size-budget`**：执行 `go tool nsgo build -target android -channel store ./internal/sizeprobe`，对照 `tools/benchmarks/android-aab-budget.json` 检查生成的 `.aab`，并将 Markdown 报告写入 `$GITHUB_STEP_SUMMARY`。
6. **`macos`**：在 macOS 测试套件之后执行 `go tool nsgo build -target ios ./internal/sizeprobe`，对照 `tools/benchmarks/ios-ipa-budget.json` 检查生成的 `.ipa`，并将 Markdown 报告写入 `$GITHUB_STEP_SUMMARY`，即使前面的测试失败也会执行。CI 工作流的 `Test (macOS)` 任务会在每个拉取请求上检查 `ios` 和 `ios_simulator` 两个目标。
7. **`starburst-web-startup-budget`**：执行 `game release -target web` 构建 `examples/starburst`，通过本地 HTTP 服务提供预压缩资源，使用无头 Chromium 按 [`tools/benchmarks/startup-budget.json`](../../../tools/benchmarks/startup-budget.json) 中的慢速 4G 网络配置测量首帧与首次可玩时间，对照预算校验并将 Markdown 报告写入 `$GITHUB_STEP_SUMMARY`。
8. **`tap2d-web-startup-budget`**：执行 `game release -target web` 构建 `template/tap2d/template`，通过本地 HTTP 服务提供预压缩资源，使用无头 Chromium 按 [`tools/benchmarks/tap2d-startup-budget.json`](../../../tools/benchmarks/tap2d-startup-budget.json) 中的慢速 4G 网络配置测量首帧、首次可玩时间并验证首次点击响应，对照预算校验并将 Markdown 报告写入 `$GITHUB_STEP_SUMMARY`。

## 启动时间预算

[`tools/benchmarks/startup-budget.json`](../../../tools/benchmarks/startup-budget.json) 在指定网络配置下，以毫秒为单位限制从浏览器导航起点到首帧（`max_first_frame_ms`）与首次可玩（`max_first_playable_ms`）的端到端耗时：

```json
{
  "version": 1,
  "target": "examples/starburst",
  "platform": "web",
  "network_profile": {
    "name": "slow-4g",
    "download_bps": 200000,
    "upload_bps": 93750,
    "latency_ms": 150
  },
  "max_first_frame_ms": 38500,
  "max_first_playable_ms": 39000,
  "note": "Web startup budget for examples/starburst under slow-4G throttling"
}
```

`tools/startupcheck` 会拒绝未知字段、不支持的版本、非正数上限以及 `max_first_playable_ms` 小于 `max_first_frame_ms` 的配置。Android 模拟器启动预算检查将在移动端模拟器 CI 通道（[#1306](https://github.com/nsgo-dev/nsgo-game/issues/1306)）落地后接入。

每个任务还会在临时 worktree 中测量 `main` 一天前所在的提交（手动运行时可指定提交），并将结果通过 `-baseline` 传给 `game size`，以便 `$GITHUB_STEP_SUMMARY` 展示当天改动带来的字节与百分比变化量。

当预算超限时，`game size` 依然会把完整的违规列表、变化量、分类表、单 ABI 表和 Top 10 最大文件写入 CI 摘要，然后以退出码 `1` 终止任务。

## 瘦身建议

- 发布构建中剥离符号表和调试信息（`-ldflags="-s -w"` 与 `-trimpath`）。
- 面向 Google Play 发布 `.aab`，让商店只下发目标设备对应的 ABI，避免用户下载多余架构的原生库。
- 背景音乐优先使用压缩格式（`.m4a` / `.mp3`），精灵图片尽量打包为图集，避免散落大量未压缩资源。
- 引入新依赖或新资源后，留意 CI 摘要中的 `Largest Files` 表格变化。
- 关于 `resources/` 与 `//go:embed` 取舍、资源分组、DLC、Web 离线缓存与音频设置的完整流程，请参见[更小的下载与更快的启动](small-downloads.md)。

## Cave Run 预算

除探针外，每晚工作流还会构建真实游戏 Cave Run，对照 [`tools/benchmarks/caverun-web-budget.json`](../../../tools/benchmarks/caverun-web-budget.json) 检查其 WebAssembly 二进制，对照 [`tools/benchmarks/caverun-android-aab-budget.json`](../../../tools/benchmarks/caverun-android-aab-budget.json) 检查其商店 AAB。

发布工具和编辑器的 Build and Release 界面与 `game size` 共用 `tooling/sizecheck` 包：`MeasureBuiltArtifact` 按类别测量已构建的包，`EvaluateBudget` 对照预算文件检查 WebAssembly 测量结果，`CheckMobilePackage` 检查移动端归档，超出预算时返回 `*BudgetExceededError`。
