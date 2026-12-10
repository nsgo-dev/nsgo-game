---
title: Movement & AI
description: Move and collide characters, organize many entities and make them find their way.
group: 2D Games
order: 48
---

Most 2D games need only overlap tests and a character that slides along walls. Check whether two shapes touch:

```go
playerBox := physics.Box{X: 32, Y: 48, W: 14, H: 20}
coin := physics.Circle{X: 44, Y: 54, R: 6}
if physics.TestBoxCircle(playerBox, coin).Hit {
	collectCoin()
}
```

## Choose how things move

| You want | Use |
| --- | --- |
| A top-down or simple character against tiles | [physics](physics.md) and its `MoveAndSlide` |
| A jump that feels right, with walls and slopes | [platformer](platformer.md) |
| Crates, ropes and piles that fall by themselves | [2D rigid bodies](physics2d-rigid.md) |

## Choose how enemies think

| You want | Use |
| --- | --- |
| Walk from one place to another around walls | [pathfind](pathfind.md) |
| Chase, flee, stay together or avoid each other | Steering in [ai](ai.md) |
| Decide what to do next | Behavior trees, state trees or utility AI in [ai](ai.md) |
| Hundreds of units moving at once | Flow fields in [rts](rts.md) |

Keep actors in plain Go structs until there are many kinds that share behavior; then move them to [entities](entities.md).

## Read next

| Guide | What it covers |
| --- | --- |
| [physics](physics.md) | Overlaps, tile collisions, character movement and world queries in 2D. |
| [2D Rigid Bodies & Joints](physics2d-rigid.md) | Rigid bodies, joints, ropes and how the 2D solver behaves. |
| [platformer](platformer.md) | A character with coyote time, jump buffering, wall moves, slopes and moving platforms. |
| [Entities](entities.md) | A small entity component system with queries, ordered systems, prefabs and snapshots. |
| [spatial](spatial.md) | Find nearby objects quickly with a spatial hash or a quadtree. |
| [ai](ai.md) | Steering, crowds, behavior trees, state trees, utility AI, GOAP and perception. |
| [pathfind](pathfind.md) | Find paths on grids and navigation meshes, for one agent or many. |
| [navbake](navbake.md) | Bake a 2D navigation mesh from a tilemap or from outlines and obstacles. |
| [procgen](procgen.md) | Generate dungeons, caves and tile patterns from a seed. |
