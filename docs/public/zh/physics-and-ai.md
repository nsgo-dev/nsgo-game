---
title: 移动与 AI
description: 移动角色并处理碰撞，管理大量实体，让它们自己找路。
group: 2D 游戏
order: 48
---

大多数 2D 游戏只需要重叠检测和能沿墙滑动的角色。检查两个形状是否接触：

```go
playerBox := physics.Box{X: 32, Y: 48, W: 14, H: 20}
coin := physics.Circle{X: 44, Y: 54, R: 6}
if physics.TestBoxCircle(playerBox, coin).Hit {
	collectCoin()
}
```

## 选择移动方式

| 你想要 | 使用 |
| --- | --- |
| 俯视角或简单角色与瓦片碰撞 | [physics](physics.md) 及其 `MoveAndSlide` |
| 手感好的跳跃，支持墙面和斜坡 | [platformer](platformer.md) |
| 会自己掉落的箱子、绳索和堆叠物 | [2D 刚体](physics2d-rigid.md) |

## 选择敌人的思考方式

| 你想要 | 使用 |
| --- | --- |
| 绕过墙壁从一处走到另一处 | [pathfind](pathfind.md) |
| 追逐、逃跑、聚集或互相避让 | [ai](ai.md) 中的转向行为 |
| 决定下一步做什么 | [ai](ai.md) 中的行为树、状态树或效用 AI |
| 数百个单位同时移动 | [rts](rts.md) 中的流场 |

角色先用普通 Go 结构体保存；等种类变多并共享行为时，再迁移到 [entities](entities.md)。

## 接着阅读

| 指南 | 内容 |
| --- | --- |
| [physics](physics.md) | 2D 重叠检测、瓦片碰撞、角色移动和世界查询。 |
| [2D 刚体与关节](physics2d-rigid.md) | 刚体、关节、绳索，以及 2D 求解器的工作方式。 |
| [platformer](platformer.md) | 支持土狼时间、跳跃缓冲、墙面动作、斜坡和移动平台的角色。 |
| [实体（entities）](entities.md) | 小型实体组件系统，支持查询、有序系统、预制体和快照。 |
| [spatial](spatial.md) | 用空间哈希或四叉树快速查找附近的对象。 |
| [ai](ai.md) | 转向、人群、行为树、状态树、效用 AI、GOAP 和感知。 |
| [pathfind](pathfind.md) | 在网格和导航网格上寻路，适用于单个或大量代理。 |
| [navbake](navbake.md) | 从瓦片地图或轮廓与障碍物烘焙 2D 导航网格。 |
| [procgen](procgen.md) | 用种子生成地牢、洞穴和瓦片图案。 |
