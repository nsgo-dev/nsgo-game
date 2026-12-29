---
title: softraster
description: 在 CPU 上绘制游戏，用于测试和工具。
group: 工具与工作流
order: 123
---

`game/softraster` 在 CPU 上把录制的 `core.Drawing` 绘制成 `*image.RGBA`，不需要窗口或 GPU，并在所有平台上得到相同的像素。它只依赖标准库和 `nsgo/core`，因此渲染 2D 画面的正式命令行程序既不会链接 `testing` 包（[`gametest`](gametest.md) 会），也不会链接 MCP 服务器（[`mcp`](mcp.md) 会）。这两个包都调用它。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/softraster"
```

## 两个光栅化器

本包包含 NSGo Game 使用的两个软件光栅化器。它们支持的操作不同，同一份绘制可能得到不同的结果；两者都保持调用方黄金图录制时的精确输出。

| | `Rasterize` / `RenderRGBA` | `RenderOps` |
| --- | --- | --- |
| 调用方 | `mcp.RenderRGBA`、`mcp.RenderPNG`、`game_screenshot`、商店截图、`sceneformat.RenderBuilt` | `gametest.RenderOps` 及其黄金图 |
| 绘制 | 矩形、由直线、圆弧和贝塞尔曲线组成的路径、`Clear`、`Clip`、图像与图集精灵 | 矩形、圆角矩形、圆弧、椭圆、直线与贝塞尔路径、位图文字、线性、径向与锥形渐变、`Clear`、`Clip`（`NonZero` 与 `EvenOdd`）、图像、图集精灵、顶点网格与离屏绘制 |
| 效果 | 全局透明度；仅源覆盖（source-over） | 全局透明度、虚线、阴影，以及全部 26 种 W3C `core.CompositeOp` Porter-Duff 与 Photoshop 混合模式 |
| 不支持 | 圆角矩形、椭圆、文字、渐变、顶点网格、其他合成模式、虚线与阴影，计入 `Skipped.Ops`；URI、`asset:` 与离屏图像，计入 `Skipped.Images`；着色器程序，不计数 | 没有 CPU 版本的着色器程序，由 `RenderOpsReport` 计数 |
| 背景 | `core.Color`；零值或透明时图像保持透明 | `Options.Background`，类型为 `color.RGBA` |
| 图像 | 内存中的图像源（`Pixels` 或 `Data`）以及绘制自身的缓冲区 | 同左，另可通过 `Options.Images` 解析 URI 图像源 |

`RenderRGBA(d, width, height, background)` 拒绝非正尺寸、宽或高超过 `MaxSide`（8192）或总像素超过 `MaxPixels`（4096 × 4096）的尺寸；`Rasterize` 与 `RenderOps` 对非正尺寸返回空图像，不做其他检查。

```go
var d core.Drawing
d.SetFillColor(core.RGB(0xf0b428)).FillRect(8, 8, 48, 32)
img, err := softraster.RenderRGBA(&d, 64, 48, core.RGB(0x10141f))
```

## 着色操作

着色器程序是 GPU 代码，因此 `RenderOps` 只在程序有 CPU 版本时才按程序绘制被它着色的操作（`Drawing.SetShader`、`DrawShader`）。[`sprite`](sprite.md) 为精灵着色所用的颜色矩阵与特效画笔，在任何链接了 `softraster` 的程序里都有 CPU 版本，绘制结果与 `sprite` 在 `-tags nsgo_noshader` 下的 CPU 回退路径一致：先逐像素着色源图像，再对其采样。其他程序，包括自定义的 `Batch.Shader` 和滤镜的 `DrawShader` 处理，按不支持画布着色器的平台绘制：图像不着色，`DrawShader` 不绘制。`RenderOpsReport` 绘制同样的图像，并在 `Report.Unshaded` 中按操作类型统计这些操作，`gametest.AssertOpsGolden` 遇到它们会失败。`Rasterize` 把所有着色图像按未着色绘制，并跳过 `DrawShader`，两者都不计数。

## 渲染 2D 场景文件

`sceneformat.RenderBuilt(built, width, height)` 通过 `RenderRGBA` 绘制已构建的 2D 场景：按比例缩放以适应尺寸并在背景色上居中，与商店截图渲染镜头的方式相同；`SceneDoc.Has3D()` 用于区分需要 3D 渲染器的场景与不需要的场景（[无窗口渲染场景文件](scene.md#无窗口渲染场景文件)）。
