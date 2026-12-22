---
title: gametest
description: 在测试中驱动游戏，并把画面与基准图比较。
group: 工具与工作流
order: 118
---

`game/gametest` 在无窗口、无 GPU 的环境中将录制的 `core.DrawOp` 列表软件光栅化为图像，与黄金 PNG 参考图逐像素比对、生成可视化差异图，并支持提取绘制出的图像矩形做结构化断言。这些检查与世界、回放和 playtest 测试如何配合，见[测试游戏](testing.md)。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/gametest"
```

## 软件渲染与黄金图比对

`RenderOps(width, height, ops, opts...)` 会按确定性规则回放录制的 `core.DrawOp`——包括变换、透明度、填充、描边、圆角矩形、圆弧、椭圆、虚线、多边形路径、点阵文字、清除、贴图与 `DrawAtlas`——输出预乘的 `*image.RGBA`。当前支持 source-over 与加法混合 `CompositeLighter`。其他混合模式在软件光栅器实现前按 source-over 处理。点阵 `FillText` 与 `StrokeText` 会使用录制的对齐方式和基线偏移。光栅化本身由 [`softraster.RenderOps`](softraster.md) 完成，测试以外的程序可以直接调用它而不链接 `testing` 包；`RenderOps` 在其上再加色觉滤镜。

在 `Drawing.SetShader` 下用 `sprite` 颜色矩阵或特效（`Batch.ColorMatrix`、`Sprite.ColorMatrix`、`Sprite.Effect`）绘制的图像，会按 `-tags nsgo_noshader` 下的 CPU 回退路径绘制，因此不论是否带这个标签，黄金图断言的都是同一幅画面。其他着色操作没有 CPU 版本：其图像按未着色绘制，`DrawShader` 不绘制任何内容，与不支持画布着色器的平台一致，[`softraster.RenderOpsReport`](softraster.md#着色操作) 会统计这些操作。

`AssertGolden(t, name, got)` 将 `got` 与 `testdata/golden/<name>.png` 比对（`AssertOpsGolden` 将 `RenderOps` 与 `AssertGolden` 合二为一，绘制中有 `RenderOps` 无法绘制的着色操作时也会失败）。`AssertGoldenAt(t, goldenPath, got)` 支持任意黄金图路径，`CompareGolden(got, goldenPath, update)` 则直接返回差异图和失配像素数。

对于不同架构因舍入产生少量差异的 3D 帧，可使用 `AssertGoldenTolerant(t, goldenPath, got, GoldenTolerance{Channel: 3, MaxRatio: 0.005})`。它允许每通道不超过 `Channel` 的差异，并允许超过阈值的像素数达到 `MaxPixels` 与 `MaxRatio` 所计算数量中的较大值。帧的尺寸与 golden 不同时总是失败。`DiffImageTolerant` 使用相同的通道规则，差异图只标记超出容差的像素。

在逐像素比对之前，`CompareGolden` 会先将 `got` 经由 PNG 编解码往返一次，使比对在磁盘文件所存储的非预乘色彩空间中进行。因此，带透明背景或半透明像素的预乘 `*image.RGBA` 画面在写入黄金图后立即比对时不会产生误报失配。

### 更新黄金图

传入 `-update-golden` 或设置环境变量 `UPDATE_GOLDEN=1`（或 `true` / `yes`）即可生成或覆写黄金 PNG：

```sh
go tool nsgo test ./pkg/gametest -update-golden
UPDATE_GOLDEN=1 go tool nsgo test ./pkg/gametest
```

## 失败图像的输出位置

当 `AssertGolden` 或 `AssertGoldenAt` 检测到像素失配时，会写出两张在测试结束后仍然保留、便于排查的 PNG——实际输出图（`<name>.got.png`）与可视化差异图（`<name>.diff.png`，一致像素以变暗的灰度显示，差异像素以纯品红 `#ff00ff` 高亮）——并在失败信息中打印两者的路径：

- **默认位置**：写在黄金图同目录下，即 `<dir>/<name>.got.png` 与 `<dir>/<name>.diff.png`（例如 `AssertGolden(t, "scene", img)` 会写出 `testdata/golden/scene.got.png` 与 `testdata/golden/scene.diff.png`）。`*.got.png` 与 `*.diff.png` 均已加入 `.gitignore`。
- **自定义或 CI 目录**：设置环境变量 `GOLDEN_DIFF_DIR` 后，失败图像会改为写入该目录，便于 CI 统一归档上传。若黄金图位于 `testdata/golden/` 的子目录中，`GOLDEN_DIFF_DIR` 下会保留对应的相对子目录结构以避免重名覆盖。

当后续测试通过或执行 `-update-golden` 更新后，`AssertGoldenAt` 会自动清理对应路径下残留的 `<name>.got.png` 与 `<name>.diff.png`。

## 比较图像绘制

若测试只需验证精灵落点与属性而非逐像素比对，`ImageDraws(ops)` 会回放变换、透明度、混合模式与裁剪路径，返回每一条绘制出的图像矩形——无论它们是逐个 `DrawImageFrom` 录制，还是合批在 `DrawAtlas` 中。`AssertSameImages(t, got, want)` 在 `1e-3` 浮点容差内断言两份绘制操作序列输出相同的图像绘制列表；透明度允许相差 255 分之半，因为 `DrawAtlas` 精灵的透明度存放在 8 位的 `Color` 中。

## 光敏安全分析

`NewPhotosensitivity(opts)` 与 `AnalyzePhotosensitivity(frames, opts)` 用 [`a11y/flash`](a11y.md#闪烁分析) 中的共享分析器检查渲染帧，报告每个不通过的时间窗，附带帧范围、闪烁次数（`Flashes`）和覆盖比例（`Area`）：

- **常规闪烁（`flash`）**：相对亮度（sRGB 解码为线性光）一对方向相反、幅度至少 `0.1` 的变化，且较暗状态低于 `0.8`；渐变只算一次变化。任意一秒内超过三次闪烁、且覆盖超过面积上限即不通过（3 Hz 频闪通过，5 Hz 不通过）。
- **高饱和红光闪烁（`red_flash`）**：WCAG 2.2 的红光闪烁，即进入或离开高饱和红色（`R/(R+G+B) >= 0.8`）、且在 CIE 1976 u'v' 色度上移动超过 `0.2` 的变化，因此亮度不变的红光频闪也会不通过。设置 `Red: flash.RedWCAG20` 改用 WCAG 2.0 的红色过量判定。
- **条纹图案（`pattern`）**：超过五对规则明暗条纹、对比度达到闪烁标准、且覆盖超过面积上限（ITU-R BT.1702、XAG 118）；朝一个方向平滑移动的条纹豁免。

`PhotosensitivityOptions` 即 `flash.Options`：面积上限默认是整个画面的 25%（`Viewing: flash.ViewingTV`，ITU-R BT.1702）；`flash.ViewingDesktop` 改为按最满的 10 度视野计算（WCAG 2.2，宽高各为画面的三分之一），`Area` 调整比例，`Grid` 调整分析精度。尺寸与第一帧不同的帧或无效选项会报告为 `error` 失败。

若帧序列不是以默认的 60 Hz 采集，请设置 `PhotosensitivityOptions.FrameRate`，例如 `PhotosensitivityOptions{FrameRate: 30}`。对于较长的回放循环或黄金图测试，可用 `ps := gametest.NewPhotosensitivity(opts)` 配合 `ps.Add(frame)`、`ps.AddDrawing(w, h, &d)` 或 `ps.AssertGoldenAt(t, goldenPath, got)` 流式分析而无需在内存中保留全部帧，最后调用 `ps.Assert(t)`（对帧切片也可直接调用 `AssertPhotosensitivity(t, frames, opts)`）。在命令行中，`go tool game check flashes <recording>` 支持检查 PNG 帧目录、单张 PNG 图片或 `.replay.yaml` 回放文件（可直接配合 `-scene` 渲染，或通过读取 `gametest.EnvFlashRecording` 的项目测试执行）。
