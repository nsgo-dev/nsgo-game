---
title: 3D 场景
description: 导入模型、打光并绘制，可用 Go 或 YAML 场景。
group: 3D 与实时渲染
order: 93
---

用 YAML 描述 3D 场景，可使用内置形状和以 glTF 导出的模型：

```yaml
version: 2
name: Courtyard
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: crate
        x: -1
        "y": 0.5
        rotY: 0.4
        model: models/crate.glb
```

然后把它构建成节点树：

```go
assets := scenemodel.NewAssets(os.DirFS(projectRoot))
doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: "scenes/level.scene.yaml"})
if err != nil {
	return err
}
world := scene3d.NewScene()
built, err := scenemodel.Build(doc, world.Root(), assets)
```

坐标轴与 glTF 一致：+Y 向上，一个单位为一米。

## 选择起点

| 你想要 | 从这里开始 |
| --- | --- |
| 人和智能体都能以文本编辑的关卡 | [scenemodel](scenemodel.md)，并在[编辑器](editor.md)中打开 |
| 在 Blender 中制作的模型 | [从 Blender 导入 3D 模型](3d-models-blender.md) |
| 用 Go 完全控制绘制内容 | [scene3d](scene3d.md) 和 [render3d](render3d.md) |
| 不开窗口生成图片或视频 | [scenemodel](scenemodel.md) 中的无头渲染 |

循环、输入、声音和菜单与 2D 游戏相同。[Lantern 3D](../../../examples/lantern3d/) 示例会在 2D 与 3D 场景之间切换。

## 接着阅读

| 指南 | 内容 |
| --- | --- |
| [从 Blender 导入 3D 模型](3d-models-blender.md) | 从 Blender 以 glTF 导出静态、蒙皮和带动画的模型。 |
| [3D 数学约定](math3d.md) | 坐标约定、向量、旋转、矩阵和射线。 |
| [scene3d](scene3d.md) | 节点、相机、环绕与第一人称控制、剔除和拾取。 |
| [render3d](render3d.md) | 用光照、阴影、天空、雾、粒子和后处理绘制 PBR 网格。 |
| [scenemodel](scenemodel.md) | 从 YAML 加载整个 3D 场景，在 GPU 上绘制、无头渲染或导出 glTF。 |
| [world3d](world3d.md) | 地形、网格地图、植被和 CSG 实体。 |
| [voxel](voxel.md) | 分块体素世界，包含网格生成、光照和碰撞。 |
