---
title: 资源与项目文件
description: 在 `game.yaml` 中描述游戏，加载它的文件，并修复加载失败的文件。
group: 核心概念
order: 24
---

项目根目录的 `game.yaml` 保存游戏的设置。它是纯文本，你、编辑器和编程智能体都能修改：

```yaml
version: 2
name: Cave Run
id: dev.nsgo.game.examples.caverun
appVersion: 0.1.0
window:
  width: 960
  height: 540
display:
  width: 320
  height: 180
  mode: fit
```

修改后检查项目：

```sh
go tool game check
```

## 加载游戏文件

把图片、声音和地图放进 `resources/`，并按组加载，让每个关卡只下载它需要的内容：

```go
mgr := assets.NewManager(cx)
level1 := mgr.Group("level1").
	AddAtlas("hero", "asset:hero.json", core.Src("asset:hero.png")).
	AddSound("jump", audio.Source{URI: "asset:sounds/jump.wav"}).
	AddImage("bg", core.Src("asset:bg.png"))
```

## 使用其他工具的文件

这些文件按工具导出的格式直接加载，无需转换：

| 工具 | 文件 | 指南 |
| --- | --- | --- |
| Tiled、LDtk | 地图和瓦片集 | [tilemap](tilemap.md) |
| Aseprite、TexturePacker | 精灵表 | [sprite](sprite.md) |
| Blender 等 glTF 工具 | `.gltf` 和 `.glb` 模型 | [从 Blender 导入 3D 模型](3d-models-blender.md) |
| Yarn Spinner | `.yarn` 对话 | [dialogue](dialogue.md) |

用 `go tool game mv` 移动或重命名文件，它会更新所有引用。

## 接着阅读

| 指南 | 内容 |
| --- | --- |
| [项目文件](project.md) | 项目文件 `game.yaml` 的每个部分，以及它如何与 `nsgo.yaml` 保持同步。 |
| [assets](assets.md) | 按组加载图片、声音和模型并显示进度，按需流式加载。 |
| [resource](resources.md) | 用 YAML 资源文件共享材质、曲线、渐变、主题等设置。 |
| [文件加载错误](errors.md) | 读懂所有加载器共用的错误类型：文件、行号、字段和修复办法。 |
