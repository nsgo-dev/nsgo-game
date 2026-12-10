---
title: 3D 动画与物理
description: 为角色制作动画，模拟物体和车辆，并编排过场动画。
group: 3D 与实时渲染
order: 101
---

播放 glTF 模型中的一个片段，并随游戏步进：

```go
player, err := anim3d.NewPlayer(doc)
if err != nil {
	return err
}
if err := player.PlayByName("Walk"); err != nil {
	return err
}

// 在 Update 中：
player.Step(dt)
```

## 选择要加入的内容

| 你想要 | 使用 |
| --- | --- |
| 从走混合到跑，或让肢体瞄准目标 | [anim3d](anim3d.md) |
| 能上台阶、会从陡坡滑落的角色 | [physics3d](physics3d.md) 中的角色控制器 |
| 会掉落、滚动和堆叠的物体 | [physics3d](physics3d.md) 中的刚体 |
| 车辆 | [vehicle3d](vehicle3d.md) |
| 能在坡道和楼层间找路的代理 | 先用 [navbake3d](navbake3d.md)，再用 [pathfind3d](pathfind3d.md) |
| 编排好的相机、角色和声音 | [cutscene](cutscene.md) |

## 接着阅读

| 指南 | 内容 |
| --- | --- |
| [anim3d](anim3d.md) | 播放、混合和重定向骨骼动画，支持 IK、根运动和状态图。 |
| [physics3d](physics3d.md) | 3D 形状、射线检测、刚体、关节、布娃娃和角色控制器。 |
| [vehicle3d](vehicle3d.md) | 带悬挂和轮胎的车辆，以及检查点、圈速和幽灵回放。 |
| [pathfind3d](pathfind3d.md) | 让代理在 3D 导航网格上移动并互相避让。 |
| [navbake3d](navbake3d.md) | 从关卡三角形烘焙 3D 导航网格。 |
| [cutscene](cutscene.md) | 播放视频，或在可定位的时间轴上编排相机、角色和声音。 |
