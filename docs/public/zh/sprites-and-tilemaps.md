---
title: 精灵、地图与特效
description: 绘制精灵、制作动画、用瓦片搭建地图，并加上光照和特效。
group: 2D 游戏
order: 36
---

加载一个图集，从中创建精灵，再用一个批次全部绘制：

```go
atlas, err := sprite.LoadAtlas(core.Src("asset:hero.png"), heroJSON)
if err != nil {
	return err
}
hero := sprite.NewSprite(atlas.Frames["hero_idle_0"])
batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&hero}}
```

在画布的 `Draw` 中调用 `batch.Draw(d)`。还没有美术素材？先用 [placeholder](placeholder.md) 中的免费素材包。

## 让相机跟随玩家

在 Tiled 或 LDtk 中绘制关卡，加载它，再让相机跟随玩家：

```go
cam := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}

// 在 Update 中：
cam.Follow(playerPos, 8, dt)
cam.Update(dt)
```

## 加入动态、光照和特效

简单移动先用 [tween](tween.md)，关键帧动画用 [animclip](animclip.md)。等游戏本身好玩了，再加入 [lights2d](lights2d.md)、[particles](particles.md) 和 [postfx](postfx.md)；它们各是独立的包，不导入就没有任何开销。

## 接着阅读

| 指南 | 内容 |
| --- | --- |
| [sprite](sprite.md) | 图集、帧、动画和批次，来自打包图片或 Aseprite、TexturePacker 的导出文件。 |
| [tween](tween.md) | 让数值、点和颜色随时间缓动，可按顺序或成组播放。 |
| [animclip](animclip.md) | 为场景对象的任意属性设置关键帧，并用状态机切换片段。 |
| [skeletal](skeletal.md) | 为 2D 骨骼设置姿势、换肤、播放动画并交叉淡入。 |
| [tilemap](tilemap.md) | 加载 Tiled 和 LDtk 地图，让相机跟随玩家，并查询瓦片。 |
| [tileshape](tileshape.md) | 把画在瓦片上的碰撞形状变成物理碰撞体和遮光体。 |
| [lights2d](lights2d.md) | 用点光、聚光和方向光照亮 2D 场景，支持阴影和法线贴图。 |
| [particles](particles.md) | 用 YAML 发射确定性的 2D 和 3D 粒子。 |
| [pixelfx](pixelfx.md) | 生成像素风的爆炸、火焰、水和命中特效，或导出为精灵表。 |
| [postfx](postfx.md) | 在游戏视图上串联泛光、暗角、CRT 等着色器效果。 |
| [math2d](math2d.md) | 2D 游戏用的向量、变换、矩形和曲线。 |
