---
title: 从构建到发布
description: 了解目标平台，缩小下载体积，并发布游戏。
group: 构建与发布
order: 152
---

先检查项目，再为一个目标平台构建：

```sh
go tool game check
go tool nsgo check
go tool nsgo build -target web
```

| 目标平台 | `-target` | 需要 |
| --- | --- | --- |
| macOS | `macos` | |
| Windows | `windows` | |
| Linux | `linux` | |
| Web | `web` | |
| Android | `android_arm64` | |
| iOS | `ios` | 装有 Xcode 的 Mac |

[平台支持](platforms.md)说明每个目标平台具备哪些功能。

## 发布新版本

1. 为游戏设置图标、版本和商店信息（[构建与发布](shipping.md)）。
2. 拆分资源，让首屏更快加载（[更小的下载](small-downloads.md)）。
3. 一次构建全部安装包：

   ```sh
   go tool game release
   ```

4. 上传到商店：[Steam](steam.md)、[Epic](epic.md)、应用商店和网页门户（[构建与发布](shipping.md)），或[中国大陆](shipping-china.md)。

## 接着阅读

| 指南 | 内容 |
| --- | --- |
| [平台支持](platforms.md) | 每个目标平台支持什么、测试了什么。 |
| [构建与发布](shipping.md) | 各商店所需的图标、签名、公证和安装包。 |
| [更小的下载与更快的启动](small-downloads.md) | 把资源拆分成组，让首屏更快加载。 |
| [包体积预算](package-size-budgets.md) | 用 `game size` 按体积预算检查 Web、Android 和 iOS 构建。 |
| [性能](performance.md) | 引擎热点路径的速度，以及如何测量。 |
| [quality](quality.md) | 根据设备和实测帧时间选择画质。 |
| [GC 与帧分配预算](gc-and-allocations.md) | 避免垃圾回收占用帧预算。 |
| [mempool](mempool.md) | 复用对象，让运行中的游戏不再分配内存。 |
| [sessionstats](sessionstats.md) | 统计一次游玩过程中的帧时间和内存。 |
| [发布到 Steam](steam.md) | 配置应用与 Depot ID，构建 Depot，上传并通过审核。 |
| [steamworks](steamworks.md) | 用 Go 调用 Steamworks API：覆盖层、大厅、输入和创意工坊。 |
| [steam](steam-stats.md) | 保存 Steam 统计和成就。 |
| [eos](epic.md) | 使用 Epic 在线服务实现登录、大厅和成就。 |
| [在中国大陆发布](shipping-china.md) | 为中国大陆规划资质、隐私同意和应用商店。 |
