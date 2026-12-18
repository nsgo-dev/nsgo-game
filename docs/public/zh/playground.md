---
title: 在线试玩
description: 在浏览器中运行示例，并编辑它们的 YAML 数据文件。
group: 快速开始
order: 15
---

[在线试玩](https://nsgo.games/zh/playground/)在浏览器中运行示例。按下 **运行** 才会加载游戏，在此之前不会下载任何内容。

你可以在页面上编辑示例的 YAML 文件，按 **应用并运行** 试玩修改，并复制带有修改内容的链接。写错时会显示所在行和修复方法，上一次正常的运行继续播放。在手机上，**全屏游玩** 会启用触屏控件。

要把修改过的示例发给别人，请用 **分享链接**。它会复制试玩页的网址，YAML 修改保存在网址的 `#` 片段里。要确认收件人看到的内容，可在独立的浏览器配置中打开链接，核对修改后的值，然后按 **运行**。游戏运行页网址中的 `?overlay=…` 引用原浏览器会话中的数据。

## 在本机修改 Go 代码

修改 Go 代码需要 Go 编译器和 NSGo 开发服务器。安装 Go 1.27 或更高版本后，克隆仓库，并用 Web 目标的开发服务器启动示例：

```sh
git clone https://github.com/nsgo-dev/nsgo-game.git
cd game/examples/caverun
go tool nsgo dev -target web
```

它会在浏览器（Chrome 和 Safari 均可）中打开游戏，每次保存示例或根模块（`pkg/`）中的文件时都会重新构建并重新加载；示例通过仓库中的 `go.work` 使用本仓库模块。构建失败时，错误会显示在游戏上方，直到下次保存构建成功。去掉 `-target web`，示例会作为原生应用运行，同样会重新加载。

## 让网页修改游戏的文件

承载 Web 构建的页面可以在游戏读取之前替换它的 YAML 文件：

1. 页面把 `{ version: 1, example: "<id>", files: { ... } }` 放进 `window.__nsgoPlaygroundOverlays[token]`（iframe 从 `window.parent` 读取，保留 opener 的标签页从 `window.opener` 读取），或放进 `sessionStorage` / `localStorage` 的 `nsgo-playground-overlay:<token>`（`localStorage` 可把覆盖层带进 `rel="noopener"` 新标签页），再从同一来源以 `?overlay=<token>` 打开构建。链接也可以不依赖浏览器存储，直接通过 `#edit=v1.<payload>` 片段传递 raw-deflate 压缩并经 base64url 编码的 `{ "v": 1, "f": { ... } }` JSON。
2. 游戏调用 `assets.WebOverlay("<id>")`，用 `assets.ReadOverlayFile` 读取文件，并通过 `assets.WithOverlay` 把覆盖层交给资源管理器。
3. 游戏用 `assets.ReportWebOverlay` 报告结果，它会向页面发送 `{ type: "nsgo:playground-status", version: 1, example, token, applied, error }`。
