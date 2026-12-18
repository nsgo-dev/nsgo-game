---
title: spatial
description: 用空间哈希或四叉树快速查找附近的对象。
group: 2D 游戏
order: 53
---

`game/spatial` 无需逐个检测即可找出某个区域附近或视口内的 2D 对象：2D 宽相空间索引（`Hash`、`Quadtree`）以及视口精灵裁剪（`CullBatch`、`BatchCuller`、`Cull`），预热后零分配。对象池见 [mempool](mempool.md)。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/spatial"
```

## 2D 空间索引（`Hash`、`Quadtree`）

用 O(k) 的区域查询、点查询与重叠配对替代 O(n²) 暴力扫描。两种索引都会复用内部桶/节点，并把结果写入调用方传入的切片，实现稳态查询零分配：

```go
grid := spatial.NewHash[uint32](64) // 单元格尺寸通常设为常见实体尺寸的 1~2 倍
grid.Insert(id, entityBounds)
grid.Update(id, movedBounds)

// 复用切片进行零分配区域查询：
hits = grid.Query(cameraView, hits[:0])

// 去重后的宽相重叠实体对：
grid.QueryPairs(func(a, b uint32) {
	resolveNarrowPhase(a, b)
})
```

实体尺寸相近或世界无固定边界时优先使用 `Hash[ID]`；实体尺寸差异较大或集中在已知世界矩形内时使用 `NewQuadtree[ID](worldBounds, maxItems, maxDepth)`。两者均提供 `Insert`、`Update`、`Remove`、`Clear`、`Len`、`Query` 与 `QueryPoint`。

## 视口裁剪（`CullBatch`、`BatchCuller`、`Cull`）

在向 `core.Drawing` 提交绘制命令前先剔除屏幕外的精灵：

```go
var culler spatial.BatchCuller

// 在 Canvas.Draw 中：
culler.Draw(spriteBatch, cameraViewBounds, d)
```

- `BatchCuller.Draw(batch, view, d)` 复用内部临时 `sprite.Batch`，做到每帧零分配；若只需一次性便捷调用，可使用 `spatial.CullBatch(batch, view, d)`。
- 使用 `spatial.CullSprites(view, src, dst[:0])`、`spatial.SpriteBounds(s)`、`spatial.Intersects(a, b)` 或泛型 `spatial.Cull(view, items, boundsOf, dst[:0])` 裁剪任意 2D 世界对象。

## 圆形查询

`Hash.QueryCircle` 和 `Quadtree.QueryCircle` 会按各自确定性的遍历顺序，把包围盒与圆相交的实体追加到结果中。跨帧复用输出切片：

```go
hits = grid.QueryCircle(playerPos, 96, hits[:0])
```

宽相阶段先访问圆的包围单元格或象限，再检查每个实体包围盒上距离圆心最近的点。负数、非有限或空圆会原样返回输出切片。

## 最近邻查询

`Hash` 和 `Quadtree` 按查询点到各实体包围盒最近点的距离查找。`Nearest` 返回 ID、以点为单位的距离，以及是否找到匹配项。`KNearest` 按距离顺序追加最多 `k` 个 ID。过滤函数可以为 `nil`，表示接受所有 ID。距离上限 `maxDist` 包含边界。`0` 只查找接触查询点的实体，正无穷表示无距离限制。

```go
target, distance, ok := grid.Nearest(playerPos, 96, isEnemy)
allies = grid.KNearest(playerPos, 4, 64, isAlly, allies[:0])
```

距离相同时按较早的插入顺序优先。更新实体保留其顺序，删除后重新插入会获得新的顺序。复用输出缓冲区可在预热后做到查询零分配。过滤函数执行期间须避免访问正在查询的索引。

## 无头模拟空间索引

服务器、回放校验器和机器人可以直接使用不依赖 NSGo UI 运行时的 `spatial/index`，无需导入 NSGo 的 UI 包：

```go
import "github.com/nsgo-dev/nsgo-game/pkg/spatial/index"

grid := index.NewHash[uint64](64) // 坐标使用 float64
bounds := index.Bounds{Origin: index.Point{X: x, Y: y}, Size: index.Size{Width: w, Height: h}}
grid.Insert(entityID, bounds)
hits = grid.Query(view, hits[:0])
```

`index.Point`、`index.Size` 和 `index.Bounds` 使用 float64 坐标。`index.Hash` 与 `index.Quadtree` 提供相同的确定性区域、点、圆形、最近邻和配对查询，同时保留依赖 UI 的 `spatial` 包供现有裁剪调用方使用。
