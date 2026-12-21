---
title: physics
description: 2D 重叠检测、瓦片碰撞、角色移动和世界查询。
group: 2D 游戏
order: 49
---

`game/physics` 提供 2D 碰撞形状（`Box`、`Circle`、凸多边形 `Polygon`、`Capsule`、`Segment`、`Chain` 与多夹具复合体 `Compound`）、精确重叠接触计算、凹多边形凸分解（`DecomposePolygon`、`ConcavePolygonShape`）、防穿墙瓦片滑动解析 `MoveAndSlide`，以及 `World` 上的确定性空间查询与射线检测。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/physics"
```

坐标系与 NSGo 屏幕空间一致：X 向右递增，Y 向下递增。

## 形状与重叠检测

`Box{X, Y, W, H}`（左上角原点）与 `Circle{X, Y, R}`（圆心坐标）统一封装为 `Shape`（`BoxShape(b)`、`CircleShape(c)`）。可直接调用 `TestBoxBox`、`TestCircleCircle`、`TestBoxCircle`、`TestCircleBox` 或 `TestShapes` 进行检测：

```go
playerBox := physics.Box{X: 32, Y: 48, W: 14, H: 20}
coin := physics.Circle{X: 44, Y: 54, R: 6}

if c := physics.TestBoxCircle(playerBox, coin); c.Hit {
	// 法线方向从 B（coin）指向 A（playerBox）；
	// 将 A 平移 (NormalX*Depth, NormalY*Depth) 即可沿最小穿透轴分离。
	_ = c
}
```

仅在边缘或角点相切而穿透深度为 0 的形状会返回 `Hit == false`。空形状（`W <= 0`、`H <= 0` 或 `R <= 0`）不会与任何物体重叠。

## 多边形、胶囊体、线段与链

斜坡、楔块、旋转的道具、角色以及用线条画出的地形，仅靠矩形和圆形不够用。另外四种参照 Box2D 设计的形状同样封装在 `Shape` 中，凡是矩形能用的地方都能用：`TestShapes`、`Body`、`Trigger`、`World` 的查询与射线、`RigidBody` 以及调试绘制。

| 形状 | 构造方式 | 用途 |
| --- | --- | --- |
| `Polygon` | `NewPolygon(points, radius)`、`NewBoxPolygon(cx, cy, w, h, angle)`，再用 `PolygonShape(p)` | 3 到 `MaxPolygonVertices`（8）个顶点的凸多边形，可用 `Radius` 做圆角，使其能顺滑越过拐角 |
| `Capsule` | `CapsuleShape(Capsule{X1, Y1, X2, Y2, R})` | 线段按半径扫掠而成，适合不应卡在瓦片接缝或台阶边缘的角色 |
| `Segment` | `SegmentShape(Segment{X1, Y1, X2, Y2})` | 没有厚度的线段，适合边沿和墙 |
| `Chain` | `ChainShape(points, loop)` | 折线或闭合环，适合静态地形 |
| `Compound` | `CompoundShape(children...)`、`ConcavePolygonShape(points, radius)` | 由多个局部子形状组合而成的多夹具或凹形碰撞体，支持逐夹具偏移、转角、质量/密度、材质覆盖、碰撞层与 `Sensor` 标记 |

`NewPolygon` 会对任意点求凸包，合并几乎重合的点，去掉共线顶点，并使结果在屏幕上按顺时针环绕；凸包顶点少于 3 个或多于 8 个时返回 `false`。只有在多边形已是凸的且按此方向环绕时，才手写 `Polygon`。对于凹简单多边形或超过 8 个顶点的多边形，可调用 `DecomposePolygon(points, radius)`（确定性切耳三角剖分与 Hertel-Mehlhorn 凸合并，每块最多 8 个顶点；会拒绝自相交、共线或非有限输入）或 `ConcavePolygonShape(points, radius)` 直接构建 `ShapePolygon` 或 `ShapeCompound`。

`CompoundShape(children...)` 将多个 `CompoundChild` 夹具（嵌套复合体会在 `MaxCompoundDepth` 与 `MaxCompoundChildren` 限制内自动展平）合并为单个 `Shape`。每个子夹具可分别配置 `OffsetX`/`OffsetY`、`Angle`、`Mass` 或 `Density`、`Friction`/`HasFriction`、`Restitution`/`HasRestitution`、`Layer`/`Mask`（零值继承刚体自身的层与掩码）以及 `Sensor`（传感器子夹具在 `RigidWorld` 中触发 `SensorEvent`，但不产生实体碰撞接触，也不贡献质量）。`ComputeCompoundMassProperties(children, defaultDensity)` 按平行轴定理汇总所有实体子夹具的总质量、质心与转动惯量，并排除传感器。

```go
ramp, _ := physics.NewPolygon([]core.Point{{X: 0, Y: 200}, {X: 300, Y: 200}, {X: 300, Y: 50}}, 0)
hero := physics.CapsuleShape(physics.Capsule{X1: 120, Y1: 100, X2: 120, Y2: 130, R: 8})
if c := physics.TestShapes(hero, physics.PolygonShape(ramp)); c.Hit {
	// 沿坡面法线把角色推出去。
	_ = c
}
```

任意两种形状组合都会报告命中、法线和深度。矩形与圆形之间仍使用各自的检测函数；其余组合对形状的核心（多边形、线段或点）做分离轴检测，再加上各自的圆角半径，接触点取两个表面之间的中点。线段和链没有面积：它们从两侧与所有有面积的形状碰撞，但彼此之间从不碰撞；它们也不包含任何点，因此 `QueryPoint` 不会返回它们。

链只报告其最深的那段线段接触。在内部顶点处，它只采用相邻线段所允许的法线，因此沿一段平直的多段链滑动的箱子或滚动的球不会卡在线段之间的接缝上，也就是 Box2D 的链同样消除的幽灵碰撞。链的开放端点与单独线段的端点行为一致。

`Shape.Area`、`Shape.Centroid` 与 `Shape.MomentOfInertia(mass)` 给出刚体所用的质量属性；圆角多边形按 Box2D 的做法，把顶点向外推出来近似。

`MoveAndSlide` 用物体的包围盒与瓦片求解，因此多边形、胶囊体或复合体 `Body` 按其包围盒移动并保持自身形状。`World.MoveAndSlide` 与 `World.MoveAndSlideWith` 则会按物体的真实形状（`Box`、`Circle`、`Polygon`、`Capsule` 或 `Compound`）对物体、瓦片和静态刚体做连续扫掠滑动。`DrawShape` 以 `PolygonColor`、`CapsuleColor` 与 `SegmentColor` 绘制多边形（含圆角）、带中轴的胶囊体、线段、链以及复合体的每一个子形状轮廓。

`RigidWorld` 会把高速动态刚体对各种形状的静态刚体（包括线段和链）做扫掠，并把 `RigidBody.Bullet` 刚体额外对动态与运动学刚体做扫掠，因此在一步之内会越过薄表面的刚体会停在表面上（见 [2D 刚体](physics2d-rigid.md)）。非 `Bullet` 的动态刚体之间不做扫掠。

## MoveAndSlide 与 TileGrid

`MoveAndSlide` 与 `MoveAndSlideInto` 在每个 `gameloop.Loop` 固定步长中按 `(VX*dt, VY*dt)` 推进 `*Body`，先解算 X 轴再解算 Y 轴，清零被阻挡方向的速度，并自动细分大位移，避免高速物体穿透单格墙壁或平台。在每帧更新循环中，推荐复用 `MoveResult` 并调用 `MoveAndSlideInto`，复用 `Contacts` 与 `Collisions` 底层数组以实现稳态零分配（`MoveAndSlide` 是便捷包装函数，每次碰到瓦片都会分配新的 `Contacts` 切片；向 `MoveAndSlideInto` 传入 `nil` 可只更新位置与接触标志而不记录接触列表）：

```go
grid := physics.NewGrid(40, 20, 16, 16)
grid.FillRect(0, 18, 40, 2, physics.TileSolid)
grid.FillRect(10, 14, 6, 1, physics.TileOneWay)

player := physics.NewBoxBody(32, 200, 12, 16)
player.Tag = "player"
var moveRes physics.MoveResult // 保存在游戏或实体结构体上，每步复用

// 在 gameloop.Loop.Update 中：
player.VY += 900 * float32(dt.Seconds()) // 重力
player.OneWayDrop = actions.Pressed("down") && actions.JustPressed("jump")

physics.MoveAndSlideInto(player, grid, dt, &moveRes)
if moveRes.Grounded && actions.JustPressed("jump") {
	player.VY = -320
}
```

- **接触标志**：`MoveAndSlide` 与 `MoveAndSlideInto` 同时更新 `MoveResult` 和物体自身的 `Grounded`、`OnCeiling`、`OnLeftWall`、`OnRightWall` 标志，并列出每次瓦片接触 `Contacts`（含 `Col`、`Row`、`Flags`、`NormalX`、`NormalY`、`Surface`）。
- **单向平台**：标记为 `TileOneWay` 的瓦片以及设置了 `Body.OneWay = true` 的物体只在移动体从其朝上一侧进入且未设置 `Body.OneWayDrop` 时阻挡；将 `Body.OneWayDrop` 设为 `true` 可向下穿过。
- **瓦片碰撞层、材质与传送带**：`TileGrid` 还可以可选实现 `TileGridLayers`（`TileLayers() (layer, mask LayerMask)`）、`TileGridCellLayers`（`TileLayersAt(col, row) (layer, mask LayerMask)`）与 `TileGridSurface`（`TileSurfaceAt(col, row) TileSurface`），提供逐层或逐格碰撞过滤、摩擦/弹性材质覆盖以及恒定表面速度（`VelocityX`、`VelocityY`、`AngularVelocity`）。`MoveAndSlide`、`World.MoveAndSlide` 与 `RigidWorld` 会自动遵循这些接口：站立角色会被地面传送带瓦片携带（并在 `SlideResult.PlatformVelocity` 与 `SlideCollision.SurfaceVelocity` 中报告），刚体会使用逐瓦片摩擦、弹性与表面速度（静态刚体亦可直接设置 `RigidBody.SurfaceVX`/`SurfaceVY`/`SurfaceAngularVel`）。可通过 `World.TileLayers` 与 `RigidWorld.TileLayers` 挂载多个瓦片物理层（如 `tileshape.NewPhysicsLayers` 返回的视图）。
- **瓦片地图**：[`*tilemap.Tilemap`](tilemap.md)（以及 `*tilemap.WorldStream`）本身直接满足 `TileGrid` 和 `TileGridOrigin`，无需手写适配器即可直接传入 `MoveAndSlide`、`CharacterBody.Move`、`World` 和 `RigidWorld`。对于带有逐瓦片碰撞形状（斜坡、半格瓦片、倒角、圆角和光照遮挡体）、多图块集物理层或等距/交错/六边形轮廓的地图，可用 [`tileshape.View`](tileshape.md) 包装，它实现了 `TileGrid`、`TileGridOrigin`、`TileGridLayers` 与 `TileGridSurface`，并推导出合并后的 `Slope` 线段、`StaticShapes` 与 `StaticRigidBodies`。
- **自定义 `TileGrid`**：只需实现 `TileSize() (float32, float32)`、`GridSize() (int, int)` 和 `TileFlagsAt(col, row int) TileFlags`，即可将其他任意地图接入 `MoveAndSlide` 与 `World`。
- **斜坡与瓦片配合**：`CharacterBody.Move` 会先把角色抬到可行走的斜坡上，再检测瓦片墙，因此斜坡顶端与实心瓦片顶面相接时角色会走上瓦片；角色走出斜坡下端时，会贴合到 `SnapDist` 以内的瓦片顶面。

## World.MoveAndSlide（物体、形状与瓦片滑动）

`World.MoveAndSlide(body, dt)` 与 `World.MoveAndSlideWith(body, dt, opts)` 按物体的真实形状（`Box`、`Circle`、`Polygon`、`Capsule` 或 `Compound`）对 `World.Bodies` 中的静态与运动学物体（含 `OneWay` 单向物体）、`World.Tiles` 与 `World.TileLayers` 中的实心与单向瓦片，以及 `World.RigidWorld`（或 `MoveOptions.RigidBodies`）中的静态 `RigidBody` 碰撞体做扫掠碰撞，并按 `Layer` 与 `Mask`（以及 `TileGridLayers`/`TileGridCellLayers` 或可选的 `World.TileLayer` / `World.TileMask`）过滤。

每次碰撞都会将剩余位移与速度沿接触法线投影滑动，最多迭代 `MaxSlides` 次（默认 `DefaultMaxSlides` = 4），支持任意非轴对齐法线（例如斜墙、凸多边形、线段与链）：

```go
world := &physics.World{Tiles: grid, RigidWorld: rigid}
door := physics.NewBoxBody(80, 96, 8, 32)
ledge := physics.NewBoxBody(20, 100, 48, 8)
ledge.OneWay = true
world.Add(player, door, ledge)

// 横版平台（默认 MotionGrounded，Up = (0, -1)，FloorMaxAngle = 45°）：
res := world.MoveAndSlide(player, dt)
for _, c := range res.Collisions {
	// c.Body / c.RigidBody / c.Tile、c.NormalX、c.NormalY、c.Position、c.Remainder
	_ = c
}

// 俯视角角色沿 30° 斜墙顺滑移动：
topDown := world.MoveAndSlideWith(hero, dt, physics.MoveOptions{
	Mode: physics.MotionFloating,
})
_ = topDown.OnWall
```

- **接触面分类**：`SlideResult` 返回 `OnFloor`、`OnWall`、`OnCeiling`、`OnLeftWall`、`OnRightWall`、`FloorNormal`、`WallNormal`、`CeilingNormal`、`Travel` 以及按碰撞顺序排列的 `Collisions`。可通过 `MoveOptions.UpX`/`UpY` 与 `FloorMaxAngle` 配置自定义重力方向或可行走坡度上限，或设为 `Mode: MotionFloating` 用于俯视角移动（所有接触均视作墙壁）。
- **零分配缓冲复用**：`World.MoveAndSlide` 与 `World.MoveAndSlideWith` 复用 `World` 内部暂存切片（会在该 `World` 的下一次调用时覆盖），`CharacterBody.Move` 与 `CharacterBody.MoveWorld` 复用 `CharacterBody` 内部暂存切片。若需跨多次调用保留接触列表，请传入自有结果结构体调用 `World.MoveAndSlideInto`、`World.MoveAndSlideWithInto`、`CharacterBody.MoveInto` 或 `CharacterBody.MoveWorldInto`。
- **单向物体与碰撞豁免**：任意 `Body`（以及 `World.RigidWorld` 中的静态 `RigidBody`）均可设置 `OneWay = true`，并可选配置 `OneWayNormalX`/`OneWayNormalY`（`Body` 默认沿用 `MoveOptions.Up`，`RigidBody` 默认沿用按 `Angle` 旋转后的局部上方 `(0, -1)`）与 `OneWayMargin`，允许角色从背面穿过、落在阻挡面一侧，并在 `Body.OneWayDrop = true` 时向下穿过。可通过 `World.IgnoreCollision(a, b)`、`World.AllowCollision(a, b)` 与 `World.IsCollisionIgnored(a, b)` 为指定 `Body` 对关闭或恢复碰撞。单向配置与豁免对均完整保存在 `WorldSnapshot` 与 `World.Checksum` 中。
- **非变更运动测试 `TestMotion` 与单次碰撞移动 `MoveAndCollide`**：调用 `World.TestMotion(body, dx, dy, opts...)` 可在不修改 `body` 的前提下执行脱嵌恢复、可选 `MoveOptions.SafeMargin` 安全间距以及针对 `Bodies`、匹配条件的 `RigidWorld` 刚体、`Tiles` 与 `TileLayers`（遵循 `IgnoreCollision`、`OneWay`、`ExcludeRigidBodies` 与复合体子夹具层/传感器）的单次扫掠，返回 `(TestMotionResult, bool)`（包含 `Travel`、`Remainder`、`Recovery`、`SafeFraction`、`UnsafeFraction`、接触点与法线及命中目标）。调用 `World.MoveAndCollide(body, dx, dy, opts...)` 会将 `body` 平移 `Recovery + Travel` 并在首个接触处停止（不滑动），返回与 `TestMotion` 完全一致的 `TestMotionResult`。
- **斜坡稳定性、`SafeMargin` 与离开平台速度继承 `PlatformOnLeave`**：在 `MoveOptions` 上可启用 `FloorStopOnSlope`（水平输入为零时在可行走斜坡上抑制重力下滑）、`FloorConstantSpeed`（上下可行走斜坡时沿坡面切向保持恒定速度）、`FloorBlockOnWall`（接地状态下水平撞入陡墙时不沿墙面上滑）、`SafeMargin`（在 `World.MoveAndSlideWith` 中保持与 `TestMotion` 一致的安全间距）以及 `PlatformOnLeave`（`PlatformLeaveDoNothing`、`PlatformLeaveAddVelocity` 或 `PlatformLeaveAddUpwardVelocity`，在起跳或走离移动平台、传送带或运动学刚体时将 `PlatformVelocity` 一次性叠加到角色速度）。
- **按需启用刚体骑乘与推动**：设置 `MoveOptions.CollideKinematicRigid = true` 可碰撞并骑乘平动与旋转的运动学 `RigidBody` 平台（按 `v + omega × r` 计算 `PlatformVelocity` 与 `PlatformOnLeave`）；设置 `MoveOptions.PushDynamicRigid = true` 并配合可选的 `MaxPushImpulse`、`PushMassRatio` 与 `ExcludeRigidBodies`，可平滑推动苏醒或休眠中的动态 `RigidBody` 箱体而不穿插，同时遵循 `LockRotation`、`Layer`/`Mask`、`Sensor` 与 `OneWay`。
- **`CharacterBody` 集成**：设置 `CharacterBody.World = world` 或调用 `CharacterBody.MoveWorld(world, slopes, platforms, dt)`，并可配置 `CharacterBody.MoveOptions`，使平台角色同时具备 `World` 碰撞体、运动学/动态刚体交互、斜坡稳定性、`PlatformOnLeave`、`PlatformVelocity` 以及平动或旋转 `MovingPlatform` 携带（`DeltaAngle`、`PivotX`、`PivotY`）。

## World 空间查询与射线检测

`World` 汇总动态 `Bodies` 和可选的 `Tiles`（`TileGrid`），提供确定性的点查询、形状重叠查询和射线检测：

```go
world := &physics.World{Tiles: grid}
world.Add(player, enemy, trigger)

// 点查询（按 World.Bodies 顺序返回）
clicked := world.QueryPoint(mouseWorld.X, mouseWorld.Y)

// 形状重叠查询（物体与实心瓦片）
hitbox := physics.BoxShape(physics.Box{X: attackX, Y: attackY, W: 24, H: 16})
hits := world.QueryOverlapMask(hitbox, physics.QueryBodies|physics.QueryTiles)
for _, h := range hits {
	if h.Body != nil && h.Body.Tag == "enemy" {
		damageEnemy(h.Body)
	}
}

// 射线检测（视线或即时命中武器）
if hit, ok := world.RaycastFirst(gunPos, targetPos, physics.QueryAll); ok {
	spawnImpactSpark(hit.Point, hit.NormalX, hit.NormalY)
}
```

`QueryMask` 掩码（零值等价于 `QueryAll`）：

| 掩码 | 包含的目标 |
| --- | --- |
| `QueryBodies` | `World.Bodies` 中的全部物体（保持切片顺序）。 |
| `QueryTiles` | `World.Tiles` 中的实心瓦片（`TileSolid`）。 |
| `QueryOneWay` | 单向平台瓦片（`TileOneWay`）；射线仅在向下穿过其顶边时命中。 |
| `QueryAll` | `QueryBodies \| QueryTiles \| QueryOneWay`。 |
| `QuerySensors` | `RigidBody` 传感器，仅用于 `RigidWorld` 查询；`QueryAll` 不包含它。 |

`World.Raycast` 按归一化距离 `T`（`[0, 1]`）升序返回线段上的所有命中（同距离时物体排在瓦片之前）；`RaycastFirst` 只返回最近的一个命中。射线可从任一侧命中线段或链，法线朝向射线起点；沿线段方向前进的射线不会命中它。使用 `world.Remove(b)` 可移除物体。

可在 `World` 与 `RigidWorld` 上使用 `RaycastWith` / `RaycastFirstWith`（配合 `RaycastOptions`，以及独立函数 `RaycastShapeWith`）和 `QueryOverlapWith` / `QueryPointWith`（配合 `QueryOptions`）来组合 `QueryMask`、`LayerMask`、`IgnoreBody`/`IgnoreRigidBody`、多物体排除 `ExcludeBodies`/`ExcludeRigidBodies` 以及 `RaycastOptions.HitFromInside`。当 `HitFromInside` 为 `false`（`*With` 射线查询的零值默认；原有 `Raycast`/`RaycastFirst` 仍保持 `HitFromInside: true`）时，会跳过包含射线起点的形状及连续起始实心瓦片，同时正常命中射线沿途从外部进入的目标。`World` 与 `RigidWorld` 的全部重叠、射线与形状投射查询均会同时检查 `Tiles` 与 `TileLayers`（遵循 `TileGridLayers`、`TileGridCellLayers` 与 `TileOneWay`）。

`RigidWorld` 对其刚体（按真实位姿）以及 `Tiles` 和 `TileLayers` 提供同样的查询：`Raycast`、`RaycastFirst`、`RaycastWith`、`RaycastFirstWith`、`QueryPoint`、`QueryPointWith`、`QueryOverlap` 与 `QueryOverlapWith`，命中结果会设置 `RigidBody`（见 [2D 刚体](physics2d-rigid.md)）。

### 触发器间与传感器间重叠

`World.StepTriggers` 除了检测触发器与物体重叠（`Trigger.OnEnter`/`OnStay`/`OnExit`）外，还按 `World.Triggers` 的规范索引顺序检测触发器之间的重叠（遵循 `Layer`/`Mask` 与复合触发器子夹具），触发 `Trigger.OnTriggerEnter`/`OnTriggerStay`/`OnTriggerExit` 回调并记录可通过 `World.TriggerAreaEvents()` 读取的 `TriggerEnter`/`TriggerStay`/`TriggerExit` 事件。在 `RigidWorld` 中，在传感器刚体（或含传感器子夹具的刚体）上设置 `RigidBody.DetectSensors = true` 即可在 `SensorEvents()` 中开启对该传感器与其他传感器重叠的确定性检测（同时继续遵循 `Layer`/`Mask`、`IgnoreCollision` 与 `ShouldCollide`）。

## 来自 Tiled 的关卡几何

`tilemap.Object.PhysicsShape` 把 Tiled 中的矩形、椭圆、多边形或折线对象转成形状，`ObjectLayer.PhysicsBodies` 为图层中的每个对象返回一个静态 `Body`，因此在 Tiled 中画的地形无需手写转换代码就能参与碰撞：

```go
for _, ground := range m.ObjectLayer("collision").PhysicsBodies() {
	world.Add(ground)                                      // 运动学查询与触发器
	rigid.AddBody(physics.NewStaticRigidBody(ground.Shape)) // 刚体
}
```

各类对象如何映射为形状，见 [tilemap](tilemap.md)。

### 形状投射（Shape Cast）

沿位移 `(dx, dy)` 扫掠任意 2D `Shape`（`Box`、`Circle`、`Polygon`、`Capsule`、`Segment`、`Chain` 或 `Compound`），计算精确碰撞时间、接触点与单位外法线（盒/圆/OBB 解析扫掠加闵可夫斯基差凸包扫掠，支持链内部顶点防幽灵碰撞以及 `TileGridOrigin`/`TileLayers`）：

- **`World`**：`ShapeCast(shape, dx, dy, mask)` 返回最早命中的 `ShapeCastHit`（包含 `Fraction`、`Point`、`NormalX`/`NormalY`、`Body` 或 `Tile`/`Col`/`Row`/`TileFlags`），`ShapeCastAll` 按 `Fraction` 升序返回全部命中（相同分数时按 `World.Bodies` 顺序物体优先于按 `(Row, Col)` 行主序排列的瓦片）。使用 `ShapeCastLayer`/`ShapeCastAllLayer` 按 `LayerMask` 过滤，或使用 `ShapeCastWith`/`ShapeCastAllWith`（`ShapeCastOptions`）组合 `QueryMask`、`LayerMask`、`IgnoreBody`、`ExcludeBodies` 与 `IgnoreInitialOverlap`。
- **`RigidWorld`**：`ShapeCast(shape, dx, dy, layerMask)`、`ShapeCastAll`、`ShapeCastWith` 与 `ShapeCastAllWith` 针对静态、运动学与动态 `*RigidBody`（含旋转 OBB、多边形、胶囊体、线段、链与复合体）以及 `RigidWorld.Tiles` / `RigidWorld.TileLayers` 扫掠，支持 `ShapeCastOptions.IgnoreRigidBody`、`ExcludeRigidBodies` 与 `IgnoreInitialOverlap`，并填充 `ShapeCastHit.RigidBody` 或瓦片字段。只有当 `ShapeCastOptions.QueryMask` 包含 `QuerySensors` 时才会命中传感器。
- **独立接口**：`ShapeCastShape(moving, dx, dy, target)` 直接测试任意一对 2D 形状。初始重叠在 `Fraction == 0` 处返回 `TestShapes` 接触；紧贴墙面、地面或链内部顶点平行滑过时不会误卡住。

```go
// 让 16x16 盒体沿瓦片走廊向前扫掠，不会在地板或天花板处卡住。
probe := physics.BoxShape(physics.Box{X: 16, Y: 16, W: 16, H: 16})
if hit, ok := world.ShapeCast(probe, 160, 0, physics.QueryTiles); ok {
	// hit.Fraction 在 [0, 1] 内，包含 hit.Point、hit.NormalX/Y、hit.Col/Row
	_ = hit
}
```

## 绳索与软体（XPBD）

`SoftWorld` 提供纯 Go、确定性的 2D 扩展基于位置动力学（XPBD）粒子与约束求解器，适用于绳索、悬挂链条和可变形软体：

- **粒子与约束**：`Particle`（位置、速度、`InvMass`、`Radius`、`Friction`、`Restitution`、`Pinned`、`Layer`/`Mask`）、双向与单向距离约束 `DistanceConstraint`（`AddDistance`、`AddTether`）、三粒子弯曲约束 `BendingConstraint`（`AddBending`）、带气压的多边形面积约束 `AreaConstraint`（`AddArea`），以及 2D 刚性形状匹配约束 `ShapeMatchConstraint`（`AddShapeMatch`）。
- **刚体双向耦合**：`AttachRigidBody` 可在局部锚点处将粒子附着到 `*RigidBody`（`Compliance == 0` 为刚性挂点，`> 0` 为弹性连接），在子步内平滑插值附着刚体的位姿，并将线性与角向反作用冲量反馈回刚体。
- **世界与瓦片碰撞**：设置 `SoftWorld.World`、`SoftWorld.RigidWorld` 和/或 `SoftWorld.Tiles` 后，粒子可与 `Box`、`Circle`、带朝向的 `RigidBody`、`TileSolid` 及 `TileOneWay` 瓦片碰撞，并支持 `LayerMask` 层级过滤（`TileLayer`/`TileMask`）。
- **构建器与调试绘制**：`AddRope(RopeConfig)` 构建不可拉伸绳索并自动添加长距离拉绳约束，保证挂载重型刚体摆动时不超限拉伸；`AddSoftBody(SoftBodyConfig)` 构建气压或形状匹配软体；`DrawSoftWorld(d, sw, style)` 绘制调试线框与固定点（`release` 构建下编译为空操作）。

```go
rw := &physics.RigidWorld{GravityY: 600}
crate := physics.NewRigidBox(120, 12, 24, 24, 10)
rw.AddBody(crate)

sw := physics.NewSoftWorld()
sw.RigidWorld = rw
sw.GravityY = 600

rope := sw.AddRope(physics.RopeConfig{
	StartX: 0, StartY: 0, EndX: 120, EndY: 0,
	Segments: 12, TotalMass: 0.5, PinStart: true,
})
sw.AttachRigidBody(rope[len(rope)-1], crate, core.Point{Y: -12}, 0)

// 在 gameloop.Loop.Update 中：
rw.Step(dt)
sw.Step(dt)
```

## 重力缩放与区域覆盖

`RigidBody` 和 `CharacterBody` 均支持逐物体 `GravityScale`（默认为 `1`；调用 `SetGravityScale(0)` 可设为失重，负值可反转重力）。

任意 `Trigger`（刚体通过 `RigidWorld.AddTrigger` 注册，查询与角色控制器通过 `World.AddTrigger` 注册）都可以配置 `Trigger.Area`（`AreaSettings`），在 `RigidWorld.Step` 和 `CharacterBody.Move` 期间对重叠物体覆盖重力、阻尼以及流体浮力与阻力：

- **重力覆盖**：通过 `GravityMode`（`AreaOverrideCombine`、`AreaOverrideReplace`、`AreaOverrideAdd`）和 `Priority` 控制重叠区域优先级（高优先级优先，同优先级按触发器切片顺序确定性决胜）。支持定向重力 `(GravityX, GravityY)`，也支持 `PointGravity: true` 配合 `(GravityPointX, GravityPointY)`、`GravityStrength`、`GravityFalloff`（`GravityFalloffNone`、`GravityFalloffLinear`、`GravityFalloffInverse`、`GravityFalloffInverseSquare`）与 `GravityUnitDistance` 实现中心点引力。
- **阻尼覆盖**：`LinearDampingMode` / `LinearDamping` 与 `AngularDampingMode` / `AngularDamping` 使用相同的优先级与合并/替换/叠加规则覆盖刚体的基础阻尼。
- **浮力与流体阻力**：设置 `FluidDensity`（单位面积质量）后，会根据物体包围盒浸没比例施加阿基米德浮力，使隐含密度为 `Mass / Area` 的物体稳定浮在浸没比例 `(Mass / Area) / FluidDensity` 处，并可配合 `FluidLinearDrag`、`FluidAngularDrag` 与水流速度 `(FluidVelX, FluidVelY)`。
- **角色控制器**：设置 `CharacterBody.World`（配合 `World.GravityX` / `World.GravityY` 与 `World.Triggers`）后，`CharacterBody.Move` 会自动按区域解算后的重力（乘以 `CharacterBody.GravityScale`）、流体阻力与线性阻尼积分速度。也可通过 `GravityAt(x, y)` 和 `AreaEffectAtShape(shape, layer, mask)` 直接查询区域场。

```go
water := &physics.Trigger{
	Shape: physics.BoxShape(physics.Box{X: 0, Y: 100, W: 400, H: 200}),
	Area: physics.AreaSettings{
		FluidDensity:     1.0,
		FluidLinearDrag:  4.0,
		FluidAngularDrag: 2.0,
		FluidVelX:        30,
	},
}
rigidWorld.AddTrigger(water)
```
## 刚体控制、碰撞豁免与求解钩子

`RigidBody` 与 `RigidWorld` 提供逐刚体求解控制、碰撞对豁免及确定性求解前回调：

- **锁定旋转**：将动态刚体的 `RigidBody.LockRotation` 设为 `true` 后，`Step` 会始终保持 `InvInertia == 0`，使偏心碰撞、冲量、力矩、关节与连续碰撞检测均不产生旋转，同时保留显式设置的 `Angle`；清除 `LockRotation` 后会重新计算转动惯量。
- **逐刚体休眠控制**：动态刚体默认允许休眠（包括零值初始化的结构体字面量）。调用 `b.SetAllowSleep(false)` 会立即唤醒刚体并保持其所在接触/关节岛持续苏醒，同时不影响其他岛休眠；调用 `b.EffectiveAllowSleep()` 可查询生效状态。
- **自定义质心**：调用 `b.SetCenterOfMass(local)`（或直接设置 `CenterOfMass`）可相对于 `(X, Y)` 指定动态刚体的局部质心，避免 `ensureLocal` 用 `Shape.Centroid()` 覆盖位姿，并按平行轴定理自动平移推导出的转动惯量、绕 `b.WorldCenterOfMass()` 旋转。调用 `b.ClearCenterOfMass()` 可恢复默认质心。
- **单向刚体平台**：在静态或运动学 `RigidBody` 上设置 `OneWay = true`（可选指定世界空间法线 `OneWayNormalX`/`OneWayNormalY`，零值默认采用按 `Angle` 旋转的 `(0, -1)`，并可配置 `OneWayMargin`），动态刚体与连续碰撞检测会从阻挡面落稳（并计入移动平台的相对速度），而从背面进入时会平滑穿过，不会在重叠中途弹出。
- **碰撞对豁免**：调用 `RigidWorld.IgnoreCollision(a, b)` / `AllowCollision(a, b)` / `IsCollisionIgnored(a, b)` 可针对指定刚体对关闭或恢复接触、连续碰撞检测与传感器重叠。豁免状态变更会自动唤醒受影响的休眠岛、在 `RemoveBody` 时自动清理，并随快照持久化。
- **确定性回调钩子**：设置 `RigidWorld.ShouldCollide func(a, b *RigidBody) bool`（在接触、连续碰撞检测与传感器路径中严格按 `RigidWorld.Bodies` 索引升序调用）可动态过滤碰撞对；设置 `RigidWorld.PreSolve func(*PreSolveContact)` 可在求解前检查接触流形、调用 `c.Disable()` 禁用当前步接触，或覆盖经安全裁剪的逐帧 `Friction`、`Restitution` 与 `TangentSpeed`（传送带效果）。

## 快照、回滚与跨架构确定性

`World` 与 `RigidWorld` 支持完整的世界状态快照以及跨 CPU 架构（amd64 与 arm64）的比特级确定性：

- **`Save() / Restore(snap) / Checksum()`**：`World.Save()` 返回带版本号的 `WorldSnapshot`（`SnapshotVersion`），完整记录重力、瓦片网格、物体（含定向 `OneWay` 字段）、豁免碰撞对、触发器以及逐触发器的物体与触发器间重叠追踪状态。`RigidWorld.Save()` 返回 `RigidWorldSnapshot`，记录重力、求解器配置、刚体（含待结算的力/力矩累加器、重力缩放标记、`LockRotation`、逐刚体 `AllowSleep`、自定义 `CenterOfMass`、`OneWay` 字段、`DetectSensors`、休眠状态与计时，以及求解器为 `Polygon`、`Capsule`、`Segment`、`Chain` 与 `Compound` 形状旋转所用的局部空间几何）、运动学与传感器标记及运动学目标、豁免碰撞对与进行中的单向穿透对、热启动接触缓存（含复合体子夹具索引）、`*Grid` 类型的 `Tiles` 及其瓦片设置、`ContactEvents` 与 `SensorEvents` 所依据的接触与传感器重叠状态、休眠设置、触发器/区域、关节断裂事件，以及所有内置关节（含绳索/区间模式的 `DistanceJoint`、`SpringJoint`、`RevoluteJoint`、`PrismaticJoint`、`WeldJoint`、`WheelJoint`、`MouseJoint`、`MotorJoint`、`FrictionJoint`、`GearJoint` 与 `PulleyJoint`，及其限位、马达、位置伺服驱动、弹簧、反作用冲量和断裂阈值；详见 [2D 刚体与关节](physics2d-rigid.md)）。
- **纯文本 JSON 序列化**：`WorldSnapshot` 和 `RigidWorldSnapshot` 可直接使用 `encoding/json` 序列化与反序列化，不使用 `encoding/gob` 或自定义二进制格式。
- **原地保留指针与回调**：`Restore` 仅按身份匹配当前存活的 `*Body`、`*RigidBody`、`*Trigger` 与 `Joint` 指针——优先使用物体或触发器的非零 `ID`，当 `ID` 为 `0` 时（以及对于关节）使用世界在添加或保存时分配的单调递增内部 ID——绝不按切片索引匹配。在 `Save` 与 `Restore` 之间增删物体、触发器或关节均安全：存活指针会保持各自的状态、`UserData` 与触发器回调（`OnEnter`/`OnStay`/`OnExit`、`OnTriggerEnter`/`OnTriggerStay`/`OnTriggerExit`）而不会串用到其他实体，快照中不存在的指针会从世界中移除（分离），而快照中找不到存活指针的条目会分配新实例（`UserData == nil`）。若回滚重新创建了此前被移除的物体或触发器，请为其设置稳定的非零 `ID`（或 `Tag`），并在 `Restore` 后遍历 `World.Bodies` / `RigidWorld.Bodies`（或 `Triggers`）为 `UserData == nil` 的实例重新绑定游戏实体。
- **跨架构确定性**：所有步进求解器、积分、关节、窄相碰撞与区域计算路径，以及 `SoftWorld` 的 XPBD 步进、`CharacterBody` 移动、`MoveAndSlide` 与瓦片查询，都避免了 arm64 融合乘加（`FMADD`/`FMSUB`）收缩及含 FMA 的标准库超越函数，因此在第 100 步保存、推进到第 200 步、恢复并再次推进到第 200 步时，在 amd64 与 arm64 上都会得到比特完全一致的位置、速度、接触、事件与 `Checksum()` 值。

```go
snap := rigidWorld.Save()
hashAtSave := rigidWorld.Checksum()

// 以纯文本 JSON 持久化或传输（或直接存入回滚环形缓冲）：
raw, _ := json.Marshal(snap)

// 稍后恢复并按比特完全一致地重新模拟：
var restored physics.RigidWorldSnapshot
_ = json.Unmarshal(raw, &restored)
if err := rigidWorld.Restore(restored); err != nil {
	return err
}
_ = hashAtSave
```

## 在场景文件中编写物理

2D 物理刚体、碰撞体、触发器与关节可以直接在 `*.scene.yaml` 场景文件中使用 [`sceneformat`](editor.md#内置物理组件817) 内置的 `body2d`、`collider2d`、`trigger2d` 和 `joint2d` 组件编写，并在 [`game.yaml`](project.md) 的 `physics:` 小节配置项目级重力、求解器迭代次数与具名碰撞层。`body2d` 支持 `bullet` 连续碰撞检测与静态传送带表面速度（`surfaceVX`、`surfaceVY`、`surfaceAngularVel`），`collider2d` 支持 `oneWay` 单向平台，`trigger2d` 支持区域覆盖（`areaPriority`、定向与径向 `pointGravity`、线性/角阻尼以及阿基米德流体浮力/阻力/流速），`joint2d` 支持全部七种 2D 关节（`revolute`、`distance`、`rope`、`spring`、`prismatic`、`weld`、`wheel`）及限位、马达、柔性参数与 `break` 信号。调用 `sceneformat.BuildPhysics(built, gameProject.PhysicsSettings(), lib)` 即可构建对应的 `physics.World` 和 `physics.RigidWorld`，将具名 `layer`/`mask` 列表解析为 `physics.layers` 掩码，应用可选的 `*.physics.yaml` 资源，并在每步更新中与 `BuiltScene` 保持同步（编辑器运行模式中也会自动步进）。

### 场景碰撞形状

场景 `collider2d` 与 `trigger2d` 组件现在接受 `capsule` 和 `segment`，通过 `x1`、`y1`、`x2`、`y2` 指定端点，保留现有 box 与 circle。端点相对于对象原点加上 `offsetX` 与 `offsetY`，并随对象缩放；胶囊半径由 `radius` 指定。`BuildPhysics` 会拒绝半径不为正的胶囊、两端点重合的线段，以及挂在 `dynamic` `body2d` 上的线段（线段没有面积，无法得到质量）。胶囊或线段刚体与盒子、圆形一样跟随其对象移动。

`polygon` 的轮廓来自 `points`，即一组 `[x, y]` 坐标，位置与缩放规则同端点：至少 3 个点，顺时针或逆时针均可，相邻点不能重合，任意两条边不能相接或相交。不超过 `MaxPolygonVertices` 个点的凸轮廓是一个形状；其他轮廓拆成每块最多这么多顶点的凸块，作为一个整体碰撞：无论物体与几块重叠，触发器对它只触发一次，各块随对象一起移动，在刚体世界中绕轮廓质心整体旋转。刚体只能容纳一个凸形状，因此 `BuildPhysics` 拒绝挂在 `dynamic` 刚体或 `platform` 控制器上、需要拆分的多边形，`InstancePool` 也同样拒绝。在 `collider2d` 上，`chain` 依次穿过 `points`（至少 2 个点，相邻点不能重合），`loop` 为 true 时回到第一个点闭合，此时至少需要 3 个点；它对应 `physics.ChainShape`，物体沿它滑动或滚动时不会卡在顶点上。与线段一样，链不能挂在 `dynamic` 刚体上，也不能作为触发器。

### 地面滑动

`physics.MoveOptions.FloorSnapLength` 让行走的物体在走下斜坡或小台阶时保持贴地：调用前物体处于 `Grounded`、没有向上运动，而这一步结束时没有地面接触，`World.MoveAndSlideWith` 就从这一步结束的位置沿 `UpX`/`UpY` 的反方向向下扫掠至多这个距离，让物体停在落到的地面上。配合 `FloorStopOnSlope`、`FloorConstantSpeed`、`FloorBlockOnWall`、`SafeMargin`、`PlatformOnLeave`、`CollideKinematicRigid` 与 `PushDynamicRigid`，可完整覆盖 2D 平台跳跃与动作角色控制；跳跃不会被吸回地面，超出该距离的地面不受影响，`MotionFloating` 会忽略仅适用于地面的选项。`SlideResult.RealVelocity`、`LastMotion` 与 `PlatformVelocity` 给出碰撞解析后的速度、整步位移（含吸附）与承载地面速度，无需读取物体本身。
