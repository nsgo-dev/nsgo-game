---
title: 从 nsgo-cycles 导入 3D 场景
description: 把 nsgo-cycles 场景转换成模型和场景文件，并用它的路径追踪器烘焙光照贴图。
group: 3D 与实时渲染
order: 94
---

[nsgo-cycles](https://github.com/oneo-dev/nsgo-cycles) 是纯 Go 的 3D 建模软件和 Cycles 风格的路径追踪器，由 AI Agent 通过 MCP 操作。它的场景是 YAML 文件，Z 朝上，材质为 Principled BSDF。`github.com/nsgo-dev/game/pkg/tooling/cycles3d` 在构建时把场景转换成 NSGo Game 已经能加载的文件，还能用 nsgo-cycles 的路径追踪器烘焙光照贴图，所以游戏不带任何 nsgo-cycles 代码。

转换器是单独的模块，不在根模块和 `go.work` 里：nsgo-cycles 尚未发布，只有导入转换器的项目才会拉取它。在它发布之前，请在能访问其存储库的机器上设置 `GOPRIVATE=github.com/oneo-dev/*`。

## 转换场景

在项目根目录运行：

```sh
go run github.com/nsgo-dev/game/pkg/tooling/cycles3d/cmd/cyclesimport -dir assets/room -bake -size 1024 -samples 256 -denoise art/room.yaml
```

| 文件 | 内容 |
| --- | --- |
| `assets/room/room.glb` | 每个可见的网格和曲线对象，作为以对象命名的根节点，修改器按渲染设置求值，转换为 Y 朝上，带材质和内嵌纹理 |
| `assets/room/room.scene.yaml` | 版本 4 的[场景文件](3d-scenes.md)：每个网格对象（`model` 和 `modelNode`）、灯光和相机各一个对象，世界环境转为天空和环境光 |
| `assets/room/room.lightmaps.yaml`、`room.<对象>.lightmap.png` | 加 `-bake` 时：每个网格对象一张光照贴图，以及绑定它们的[附属文件](formats.md#烘焙光照贴图附属文件) |
| `assets/room/room.uv2.bin` | 加 `-bake` 时：只有纹理所用那一套 UV 的对象的光照贴图 UV |

在 Go 里，`cycles3d.ReadFile` 和 `cycles3d.Convert` 在 `Result.Files` 中返回同样的文件，`Result.WriteDir` 负责写出。之后场景文件和其他场景一样加载：

```go
doc, err := sceneformat.Parse(data)
built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(os.DirFS(".")))
```

源场景改动后重新运行转换器即可；同样的场景和选项总是写出相同的字节。

## 转换内容

| nsgo-cycles | NSGo Game |
| --- | --- |
| 网格和曲线对象 | GLB 网格，由放在其世界变换处的场景对象绘制 |
| Principled BSDF 材质 | glTF metallic-roughness 材质，映射方式与 nsgo-cycles 的 glTF 导出相同 |
| 点光源和聚光灯，功率 `P` 瓦 | 强度 `P / 4π` 的 `point` 和 `spot` 灯光，锥角取自聚光大小和混合 |
| 日光，强度单位 W/m² | 同样强度的 `directional` 灯光 |
| 面光源，功率 `P` | 强度 `P / π` 的 `area` 灯光；圆盘变为等面积的正方形 |
| 相机 | 焦距、按水平方向适配的传感器宽度和裁剪范围；渲染相机设为当前相机 |
| 世界颜色和强度 | 纯色天空和同样辐亮度的环境光 |
| AgX 或 Standard 视图变换，曝光档数 | `agx` 或 `none` 色调映射，曝光 `2^档数` |

这些单位让光栅化器得到与路径追踪器对同一表面相同的辐亮度。转换器会对未转换的内容给出警告：动画（只转换一帧，见 `-frame`）、层级（对象放在世界变换处，切变被丢弃）、HDRI 世界、景深和隐藏对象。

## 光照贴图

`-bake` 为每个网格对象追踪漫反射光除以其漫反射颜色的结果，即光照贴图要乘到基础色上的系数。对象需要一套不重叠的 UV；纹素重叠时转换器会警告，没有 UV 的对象会被跳过。

- **UV**：对象的第二套 UV（glTF 中的 `TEXCOORD_1`），或唯一的一套。`-uv` 可指定其他 UV，但必须是对象的活动 UV 或除它之外的第一套。
- **静态光照**：烘焙过的对象带 `lightmap: {static: true}`，所有灯光带 `bake: static`，`scenemodel.Renderer` 在烘焙表面上跳过这些灯光，但仍用它们照亮动态对象。
- **格式**：RGBM PNG（`-format rgbm`，最大值为 `-rgbm-range`，默认 8，更亮的纹素会被截断并给出警告）或 Radiance HDR（`-format hdr`）。
- **绘制**：请通过 HDR 目标和色调映射通道渲染烘焙场景（`RenderImageOptions.HDR`）；默认路径暂时不对带光照贴图的部分做色调映射（[#4014](https://github.com/nsgo-dev/nsgo-game/issues/4014)）。

每个对象各有一个光照贴图文件；`game bake lightmaps` 可以用 NSGo Game 自带的烘焙器重新烘焙同一场景，它会打包图集。
