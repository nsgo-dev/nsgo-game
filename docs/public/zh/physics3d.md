---
title: physics3d
description: 3D 形状、射线检测、刚体、关节、布娃娃和角色控制器。
group: 3D 与实时渲染
order: 103
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/physics3d"
```

纯 Go 实现的紧凑、确定性 3D 碰撞检测、射线检测、刚体动力学与运动学角色控制器。

`World.Substeps` 默认值为 4，会以确定性的较小步长推进重力、接触、关节和位置，每个子步都执行 `SolverIterations` 轮求解。设置为正数可以选择其他次数。可断裂关节在最后一个子步之后按各子步中最大的反作用检查一次，因此 `ReactionForce` 与 `ReactionTorque` 的单位仍是牛顿与牛·米。`World.EnablePositionCleanup`（默认关闭）会在最后一个子步之后追加四轮非线性关节位置修正。这两个设置写入 `WorldSnapshot` 版本 5；旧版本快照恢复时使用默认子步数，并关闭位置修正。确定性的长链检查覆盖 20 节和 40 节悬挂、摆动链以及末端质量为 100:1 的链，并在整个运行期间测量最大伸长，避免瞬态漂移被稳定的最终姿态掩盖。

## 架构决策（#180）

`physics3d` 采用**方案 (a)**：仅依赖 Go 标准库的零 cgo 纯 Go 实现。

选择纯 Go 而不封装 C/C++ 物理引擎（如 Jolt、Bullet 或 PhysX）的原因：

- **全平台开箱即用**：macOS、Windows、Linux、iOS、Android 和 WebAssembly 都可以用普通的 `go build` / `go tool nsgo check` 直接编译，不需要 C/C++ 工具链、各平台静态库或 Wasm/FFI 胶水代码。
- **零 FFI 开销**：重叠查询、射线检测、刚体步进和角色移动直接在 Go 值上运行，没有 cgo 调用边界成本。
- **按位一致的确定性**：配合 `gameloop.Loop` 的固定步长推进 `World`，宽相、窄相、冲量求解和位置修正都按固定的刚体与接触顺序执行，不依赖 map 遍历顺序或墙钟时间，相同的初始状态在多次运行中产生完全一致的轨迹。

包的能力范围保持克制和清晰：盒体（轴对齐或带朝向的 Box）、球体（Sphere）、胶囊体（Capsule）、凸包（ConvexHull）、圆柱体（Cylinder）、锥形胶囊体（TaperedCapsule）、圆台与圆锥（TaperedCylinder）以及由多个子碰撞体组装而成的复合形状（CompoundShape），可以与物体和角色控制器碰撞的静态三角网格（`TriMeshCollider`，用 `World.AddTriMesh` 加入）、高度场（`HeightfieldCollider`，用 `World.AddHeightfield` 加入）与体素网格（`VoxelCollider`，用 `World.AddVoxelCollider` 加入），精确的重叠、射线与体素扫掠查询，带线性与角动力学的刚体、关节、布娃娃，以及胶囊角色控制器。单一基本形状的刚体使用标量（各向同性）惯量，而复合刚体会按平行轴定理从所有实体子形状计算合并的 `CenterOfMass` 与 3×3 对称 `InvInertiaTensor`（`SymMat3`）。盒体、球体与胶囊体之间每对碰撞体的接触只用一个代表点；涉及凸包或圆柱体的一对碰撞体最多得到四个分布在接触区域上的点。

## 坐标系约定

`physics3d` 采用右手、Y 轴向上的坐标系（`+X` 向右，`+Y` 向上，`+Z` 朝向观察者）。`NewWorld()` 将默认重力设为 `(0, -9.81, 0)`。

## 形状、重叠查询与射线检测

八种基本形状和复合形状通过带标签的 `Shape` 封装（`BoxShape`、`SphereShape`、`CapsuleShape`、`ConvexHullShape`、`CylinderShape`、`TaperedCapsuleShape`、`TaperedCylinderShape`、`TriMeshShape`、`CompoundShape`）：

- `Box`：由 `Center` 和 `HalfExtents` 定义的盒体（也可用 `BoxFromMinMax(min, max)` 构造）。默认轴对齐；外层 `Shape` 设置 `Rot` 后，盒体绕自身 `Center` 旋转。`Shape.Transformed(pos, rot)` 与 `Body.WorldShape()` 会保留旋转刚体的盒体朝向，重叠检测、射线检测和调试绘制都按真实的角点计算；`Shape.Bounds()` 返回用于宽相的外接轴对齐包围盒。
- `Sphere`：由 `Center` 和 `Radius` 定义的球体。
- `Capsule`：由线段 `A` 到 `B` 沿半径 `Radius` 扫略而成的胶囊体（也可用 `VerticalCapsule(center, radius, height)` 构造竖直胶囊）。
- `ConvexHull`：凸多面体，用于岩石、碎块、家具、楔形块和低多边形载具外壳等道具，由 `NewConvexHull(points, maxVertices)` 构建一次，之后被所有使用它的形状和刚体只读共享。顶点相对于 `Center`，外层 `Shape` 的 `Rot` 让它像盒体一样绕 `Center` 旋转。
- `Cylinder`：两端为平面端盖的实心圆柱体，轴线从 `A` 到 `B`，半径为 `Radius`（也可用 `VerticalCylinder(center, radius, height)` 构造），用于木桶、车轮和柱子。`A` 与 `B` 重合或 `Radius` 不为正的圆柱体没有体积，碰撞、射线检测和区域都会忽略它。
- `TaperedCapsule`：`A` 处半径 `RadiusA` 的球与 `B` 处半径 `RadiusB` 的球的凸包（也可用 `VerticalTaperedCapsule(center, radiusA, radiusB, height)` 构造），用于肢体和锥形投射物。
- `TaperedCylinder`：两端为平面端盖的圆台，`A` 端半径 `RadiusA`、`B` 端半径 `RadiusB`（也可用 `VerticalTaperedCylinder(center, radiusA, radiusB, height)` 构造）；一端半径为 0 时即为精确的圆锥（`VerticalCone(center, radius, height)`）。
- `TriMesh`：带 BVH 加速的凹三角网格，用于运动学和动态刚体，由 `NewTriMesh(vertices, indices)` 或 `TriMeshFromMesh(positions, indices)` 构造一次并以 `TriMeshShape` 封装。运动学三角网格开销很低（按 O(log N + k) 对凸体查询 BVH，并精确传递线速度与角速度带来的表面速度）。动态凹三角网格采用 GImpact 风格方案：刚体移动或旋转时按 O(N) 原地重拟合世界空间 BVH，重叠对生成确定性的逐三角形接触（含通过双 BVH 遍历与其他动态或静态网格生成的三角形对三角形接触），未显式调用 `SetInertia`/`SetInertiaTensor` 覆盖时按闭合网格有符号体积或开放网格面积加权薄壳自动计算惯量。由于动态凹网格每次移动需 O(N) 重拟合且生成逐三角形接触，建议将动态网格三角形数量控制在较小规模（几十至几百个），大型高模运动物体优先使用凸包或凸分解。
- `ShapeCompound`：挂在单个刚体上的多个 `CompoundChild` 子碰撞体（支持 `Box`、`Sphere`、`Capsule`、`ConvexHull`、`Cylinder`、`TaperedCapsule`、`TaperedCylinder`、`TriMesh` 以及嵌套 `ShapeCompound`），每个子形状有独立的局部 `Offset` 与 `Rot`、可选 `Mass` 或 `Density`，以及可选的子级 `Trigger`、`Layer` 与 `Mask`。

### 凸包

`NewConvexHull` 用 quickhull 构建凸包：先取极值点组成四面体，再不断加入离当前凸包最远的外部点，直到没有外部点或顶点数达到 `maxVertices`（上限 ≤ 0 时取 `DefaultHullVertices`，即 64，最多 `MaxHullVertices`，即 256；上限为 1 到 3 时提高到 4，这是有体积的凸包最少的顶点数）。上限提前终止构建时，凸包保留最突出的角点，并位于完整凸包之内。凸包内部或离某个面在很小容差以内的点会被丢弃，共面的三角形合并为多边形面，所以立方体得到 8 个顶点和 6 个正方形面。结果只取决于点及其顺序，相同输入总是得到相同的凸包。不能张成体积的点（少于四个、全部共面或共线、或不是有限值）返回 `ErrDegenerateHull`。

`ConvexHullFromMesh(positions, indices, maxVertices)` 从三角网格构建凸包，只使用索引引用到的顶点，所以 glTF 图元或 `render3d.Mesh` 的 `Positions` 和 `Indices` 可以直接传入：

```go
doc, _ := gltf.LoadFS(assets, "rock.gltf")
prim := doc.Meshes[0].Primitives[0]
hull, err := physics3d.ConvexHullFromMesh(prim.Positions, prim.Indices, 32)
if err != nil {
	return err
}
// Move the hull's centroid to the body's origin, so the body rotates about its center of mass.
hull = hull.Recentered()
pos := hull.Center
hull.Center = physics3d.Vec3{}
rock := world.AddBody(physics3d.NewDynamicBody(physics3d.ConvexHullShape(hull), pos, 40))
```

凸包可以给出 `Vertices`、`Faces`（从外侧看逆时针排列的顶点索引）、`FaceNormals`、`Edges`、`Volume`、`Centroid`，以及均匀密度下的 `InertiaTensor(mass)`。刚体的惯量取自凸包的精确惯性张量（取其主惯量的平均值，即上文的标量惯量），圆柱体的惯量取自实心圆柱公式。

### 凸分解

单个凸包会封住凹形道具的开口。`DecomposeMesh(positions, indices, opts)` 改为把三角网格拆成多个凸包（确定性的基于体素的近似凸分解），`CompoundFromMesh` 再把它们包装成一个刚体用的 `ShapeCompound`。`DecomposeOptions` 设置 `MaxHulls`（默认 16，最多 64）、`MaxVerticesPerHull`、`Resolution`（最长轴上的体素数，默认 24，范围 4 到 64）、`Concavity`（默认 0.01）与 `MinVolumeRatio`（实体体积占比低于它的碎块被丢弃，默认 0.001）。凸网格或 `MaxHulls` 为 1 时返回精确的单个凸包。网格中彼此分离的部分多于 `MaxHulls` 时，多出的部分并入最近的已保留部分的凸包，而不会失去碰撞。分解耗时从数毫秒到数秒不等，应在加载时构建一次；`sceneformat` 按网格内容与选项缓存结果。

### 复合形状

`CompoundShape(children...)` 将多个 `CompoundChild` 子碰撞体组合到单个刚体上，使家具、载具或带独立命中盒的角色作为整体运动和旋转，无需用固定关节拼凑：

```go
leg := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.06, Y: 0.4, Z: 0.06}})
top := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.75, Y: 0.05, Z: 0.35}})
tableShape := physics3d.CompoundShape(
	physics3d.CompoundChild{Shape: top, Offset: physics3d.Vec3{Y: 0.85}, Mass: 3},
	physics3d.CompoundChild{Shape: leg, Offset: physics3d.Vec3{X: -0.69, Y: 0.4, Z: -0.29}, Mass: 1.5},
	physics3d.CompoundChild{Shape: leg, Offset: physics3d.Vec3{X: 0.69, Y: 0.4, Z: -0.29}, Mass: 1.5},
	physics3d.CompoundChild{Shape: leg, Offset: physics3d.Vec3{X: -0.69, Y: 0.4, Z: 0.29}, Mass: 1.5},
	physics3d.CompoundChild{Shape: leg, Offset: physics3d.Vec3{X: 0.69, Y: 0.4, Z: 0.29}, Mass: 1.5},
)
// 传入质量 0 时，总质量、CenterOfMass 与 InvInertiaTensor 自动由子形状推导。
table := world.AddBody(physics3d.NewDynamicBody(tableShape, physics3d.Vec3{}, 0))
```

- **合并质量、质心与惯量**：`ComputeCompoundMassProperties`（由 `AddBody` 与 `Body.RecomputeMassProperties` 自动调用）通过平行轴定理从所有非触发器子形状计算合并 `Mass`、局部 `CenterOfMass` 和 3×3 对称 `InvInertiaTensor`（`SymMat3`）。子形状可指定显式 `Mass` 或 `Density`；向 `NewDynamicBody` 传入正质量时会按体积分配或等比缩放子质量。`Body.WorldCenterOfMass()` 返回世界空间质心，`Body.ApplyImpulseAtPoint(impulse, worldPoint)` 围绕该质心施加线性与角向冲量。
- **包围盒与查询**：`Shape.Bounds()` 覆盖全部子形状。接触事件（`ContactEvent.ChildIndexA`/`ChildIndexB`）、射线检测（`RaycastHit.ChildIndex`）和重叠查询（`OverlapHit.ChildIndex`）逐一测试每个子形状并报告其从 0 开始的子索引（非复合刚体与静态碰撞体为 `-1`）。
- **子级触发器与碰撞层**：将 `CompoundChild.Trigger` 设为 `true` 可把该子形状变为传感器体积（例如实体角色刚体上的头部受击盒），只触发 `OnTrigger` 事件而不施加碰撞冲量、不阻挡角色控制器或 CCD 扫掠，也不参与质量与惯量计算。子级 `Layer` 和 `Mask` 非零时覆盖父刚体的 `Body.Layer` 和 `Body.Mask`。

重叠检测返回 `Contact`，其中单位法线 `Normal` 从 `B` 指向 `A`（将 `A` 沿 `Normal` 移动 `Depth` 即可分离两者）：

- `TestBoxBox`、`TestOrientedBoxBox`（在 15 条面轴与边轴上做分离轴测试）、`TestSphereSphere`、`TestCapsuleCapsule`、`TestBoxSphere`、`TestBoxCapsule`、`TestSphereCapsule`，以及能处理带朝向盒体的 `TestShapes(a, b)`。
- 涉及凸包或圆柱体的每一对形状，无论另一方是什么形状，`TestShapes` 都用 GJK 求距离、用 EPA 求穿透深度与法线，以 float64 和固定的迭代顺序计算，相同的形状总是得到相同的接触。`Point` 是接触区域的中心（一个面贴在另一个面上时报告重叠部分的中点，而不是某个角点）。同样的检测也用于 `TriMeshCollider` 和 `HeightfieldCollider` 的每个三角形，以及体素碰撞体。
- 胶囊的线段穿过盒体时，`TestBoxCapsule` 在盒体各面轴与“边轴叉乘线段方向”中取穿透最浅的轴，因此把盒体沿 `Normal*Depth` 移动即可让整个胶囊分离。两个交叉的胶囊，以及球心落在胶囊轴线上的球，得到垂直于轴线的法线，而不是任意方向。
- `world.QueryOverlap(shape)` 按确定的插入顺序返回所有重叠的刚体。
- `ClosestPoints(a, b)` 测量两个形状相距多远：返回 `a` 与 `b` 上彼此最近的两个点及其距离，这是 `TestShapes` 对分离形状不报告的信息。球体、胶囊、盒体（轴对齐或带朝向）、凸包、圆柱体、锥形胶囊与锥形圆柱之间的每一对都以 float64 的 GJK 测量，精度约为形状尺寸的 `1e-6`，且结果确定；复合形状逐个子形状测量，取最近的子形状。`TestShapes` 报告 `Hit` 的重叠形状返回 `overlap` 为 true、距离 0，两个点都是接触 `Point`；仅相切的形状返回距离 0、`overlap` 为 false。没有可测几何的形状（空复合形状、退化的圆柱体或凸包）返回 `+Inf`。
- `world.ClosestPoint(p, maxDist)` 与 `world.ClosestPointWith(p, ClosestPointOptions{...})` 通过宽相距离分支定界遍历查找世界中距离 `p` 最近的表面点（`ClosestPointHit`），覆盖全部刚体（全部 8 种形状）、`TriMeshCollider`、`HeightfieldCollider` 与 `VoxelCollider`（也可直接调用 `TriMeshCollider.ClosestPoint`、`HeightfieldCollider.ClosestPoint` 和 `VoxelCollider.ClosestPoint`）。当 `p` 位于实体形状或实体体素内部时，`Inside` 为 `true`、`Distance` 为 `0`，`Point` 投影至最近的外表面，`Normal` 为向外的单位法线。

射线检测支持对单个形状测试 `Ray{Origin, Dir, MaxDist}`（`RaycastBox`、`RaycastSphere`、`RaycastCapsule`、`RaycastConvexHull`、`RaycastCylinder`、`RaycastTaperedCapsule`、`RaycastTaperedCylinder`、`RaycastShape`），以及对整个世界发射线段（`world.Raycast(from, to)`、`world.RaycastFirst(from, to)`、`world.RaycastLayer`、`world.RaycastFirstLayer`、`world.RaycastWith`、`world.RaycastFirstWith`），返回按 `[0, 1]` 范围内的 `T` 升序排列的 `RaycastHit`，包含世界坐标命中点 `Point`、距离 `Distance` 和向外单位法线 `Normal`。旧有 `Raycast` / `RaycastFirst` / `RaycastLayer` 将起点位于形状内部的射线记为 `T == 0` 命中（`Normal = -Dir`）并对网格三角形做双面检测；`RaycastWith` 与 `RaycastFirstWith` 接收 `RaycastOptions`（`LayerMask`、`HitFromInside`、`BackfaceCulling`、`IgnoreTriggers`、`IgnoreBody`、`IgnoreBodyID`、`ExcludeBodies`），默认 `HitFromInside` 为 `false`，使起点在任意形状或实体体素内部的射线穿出而不产生 `T == 0` 自命中，并通过 `BackfaceCulling: true` 开启三角网格与高度场的背面剔除。

### 形状投射与运动测试

将任意 `Shape`（`Box`、`Sphere`、`Capsule`、`ConvexHull`、`Cylinder`、`TaperedCapsule`、`TaperedCylinder` 或 `ShapeCompound`）以朝向 `rot` 置于 `origin` 并沿位移 `delta` 扫掠，借助世界宽相树加速检测与刚体、三角网格（`TriMeshCollider`）、高度场（`HeightfieldCollider`）以及体素碰撞体（`VoxelCollider`）的首次碰撞：

- `world.ShapeCast(shape, origin, rot, delta)` 返回最早命中的 `RaycastHit`（包含 `Body`/`TriMesh`/`Heightfield`/`Voxel`、`ChildIndex`、`T`、`Distance`、`Point`、`Normal`）；`world.ShapeCastAll(...)` 按 `T` 升序返回全部命中，采用与 `Raycast` 相同的确定性决胜顺序（`Body` < `TriMesh` < `Heightfield` < `Voxel`，再按 ID 与 `ChildIndex` 升序）。复合刚体按子形状逐一检测，并遵循子形状的 `Layer` 与 `Trigger` 过滤。
- 使用 `world.ShapeCastLayer(shape, origin, rot, delta, mask, ignore)` 与 `ShapeCastAllLayer` 按 `LayerMask` 过滤并忽略指定 `*Body`，或使用 `ShapeCastWith` / `ShapeCastAllWith`（`ShapeCastOptions`）额外支持 `IgnoreBodyID`、`ExcludeBodies` 与 `IgnoreTriggers`。
- 独立辅助函数 `ShapeCastShape(moving, delta, target)`、`TriMeshCollider.ShapeCast(shape, delta)` 与 `HeightfieldCollider.ShapeCast(shape, delta)` 可直接测试单个碰撞体。球体、盒体/OBB 与盒体-三角形对采用精确解析扫掠（闵可夫斯基和与运动 SAT）；胶囊、凸包、圆柱与锥形形状对采用 float64 保守推进（误差 `<= 1e-4`）。初始重叠在 `T == 0`、`Distance == 0` 处返回 `TestShapes` 分离法线。
- `world.TestMotion(shape, from, rot, delta, TestMotionOptions{...})` 执行不修改世界状态（绝不改变 `World` 或任意 `Body`）的运动扫掠，返回包含 `SafeFraction`（至少按 `Margin` 回退）、`UnsafeFraction`、`Travel`、`Remainder`、可选初始重叠脱嵌（`opts.Recovery` 为 `true` 时报告 `Recovery` / `Recovered`）以及静止接触几何（`Body`/`TriMesh`/`Heightfield`/`Voxel`、`ChildIndex`、`Point`、`Normal`、`Depth`）的 `TestMotionResult`。

```go
// 基于 3D 形状投射的第三人称相机弹簧臂，在碰到墙面前拉近相机避免穿墙。
cameraProbe := physics3d.SphereShape(physics3d.Sphere{Radius: 0.25})
camPos := pivot.Add(armDelta)
if hit, ok := world.ShapeCastLayer(cameraProbe, pivot, physics3d.QuatIdentity(), armDelta, physics3d.LayerAll, playerBody); ok {
	camPos = pivot.Add(armDelta.Scale(hit.T))
}
```

## 刚体动力学

`World` 管理静态（`Static: true` 或零质量）和动态 `Body`，在 `Step(dt)` 中通过速度优先的半隐式欧拉积分（含隐式中点陀螺力矩积分）、带多点接触流形的确定性碰撞检测、逐点热启动的迭代冲量求解器（含对称块 LCP 法向求解与三维库仑摩擦）、非线性高斯-赛德尔位置修正以及静止休眠机制推进模拟。

```go
world := physics3d.NewWorld()
world.AddBody(physics3d.NewStaticBody(
	physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 1, Z: 20}}),
	physics3d.Vec3{Y: -1},
))
crate := world.AddBody(physics3d.NewDynamicBody(
	physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
	physics3d.Vec3{Y: 3},
	1.0,
))

loop := &gameloop.Loop{
	Update: func(dt time.Duration) {
		world.Step(dt)
		_ = crate.Pos
	},
}
```

### 惯性张量、陀螺效应与逐刚体覆写

每个动态 `Body` 都会根据自身 `Shape`、`Mass` 与 `CenterOfMass` 计算刚体局部空间下的逆惯性张量（`InvInertiaTensor SymMat3`）：轴对齐盒体、球体、胶囊与圆柱得到精确的对角主惯量，偏移、旋转、凸包与复合形状则包含平行轴移项的完整对称张量。每步模拟时，接触求解器、全部 7 种内置 `Joint3D` 关节以及 `game/vehicle3d` 都会将 `InvInertiaTensor` 旋转至世界空间（`Body.WorldInvInertiaTensor()`），自由旋转还会通过保能隐式中点法积分欧拉方程中的陀螺项（$I\dot{\omega} + \omega \times (I\omega) = 0$），使绕中间主轴旋转的非对称长板呈现真实的贾尼别科夫翻转（Dzhanibekov flip），而对称立方体保持稳定。

需要时可按单个刚体覆写质量分布：

- `Body.SetInertia(diag Vec3)` 直接设置局部空间的对角主惯量 $(I_x, I_y, I_z)$（某轴为 0 即锁定该轴旋转；`DiagSymMat3` 可构造对角 `SymMat3`）。
- `Body.SetInertiaTensor(inertia SymMat3)` 设置完整的局部对称惯性张量并求逆存入 `InvInertiaTensor`。
- `Body.SetCenterOfMass(localCOM Vec3)` 移动局部质心，并在未显式覆写惯量时围绕新质心重算 `InvInertiaTensor`。
- `Body.RecomputeMassProperties()` 清除自定义惯量与质心覆写，恢复由形状推导的默认值。
- `LockRotation` 可禁止动态刚体旋转，`AllowedDOFs` 则可按世界轴单独锁定平移或旋转自由度（`LockLinearX`/`Y`/`Z`、`LockAngularX`/`Y`/`Z`、`LockLinearAll`、`LockAngularAll`、`LockAll`、`DOFsPlaneXY`、`DOFsPlaneXZ`；零值 `DOFsAll` 表示全部六个自由度均不锁定，并与 `LockRotation` 无缝组合）。`AddBody` 会把非有限的输入（如 NaN 速度或质量）回退为默认值，没有质量的运动学刚体仍保持运动学。
- 持续力与力矩：`Body.ApplyForce`、`Body.ApplyForceAtPoint` 与 `Body.ApplyTorque` 累加世界空间的力与力矩（可通过 `Force()`、`Torque()`、`ClearForces()` 读取或清空），在 `World.Step` 的每个子步中平滑积分，唤醒休眠的动态刚体，遵循 `AllowedDOFs`，并在 `Step` 结束时自动清零。
- 静态/运动学传送带表面：在 `Body` 或 `TriMeshCollider` 上设置 `SurfaceVel` 与 `SurfaceAngularVel` 可在刚体接触摩擦与 XPBD 软体表面摩擦中施加虚拟表面速度，而静态碰撞体自身保持静止。

### 接触流形、逐点热启动与堆叠

面与面的接触会生成持久的多点接触流形，而非单个接触点：

- **盒体-盒体及凸包/圆柱面接触**：通过 Sutherland-Hodgman 面裁剪生成最多 4 个接触点，携带持久特征 ID 与逐点穿透深度，并按最大化支撑面积确定性约简。
- **胶囊落于平面**：胶囊与盒体、凸包、圆柱端面或三角形接触时，将中心线段裁剪到参考面棱柱内，生成最多 2 个接触点（竖直立于端帽时退化为 1 个点）。
- **逐点热启动与摩擦**：流形中的每个接触点跨帧独立缓存法向与切向累积冲量（优先按特征 ID 匹配，其次按局部坐标距离回退）。2–4 点流形的法向冲量采用带正则化的 float64 主动集 Cholesky 块 LCP 同步求解，使平面静置不会因角点遍历顺序产生倾覆力矩，随后施加逐点三维库仑摩擦与平面非线性高斯-赛德尔位置/姿态修正。

接触冲量作用在各个接触点上，因此摩擦会让滑动的球滚起来，平放的盒子稳固不晃动，立在棱上的盒子会倒向一个面。

### 接触与触发器事件

`World.Step` 会跨步追踪重叠的刚体对（复合形状按子碰撞体分别追踪），并按确定顺序向 `World.OnContact`（实体接触）与 `World.OnTrigger`（触发器刚体或触发器子碰撞体）派发 `ContactEnter`、`ContactStay` 和 `ContactExit` 事件。`World.ContactEvents()` 返回最近一次步进产生的事件（以及随后由 `RemoveBody` 触发的 `ContactExit` 事件），顺序与回调收到的完全一致。

与 `TriMeshCollider`、`HeightfieldCollider` 和 `VoxelCollider` 这类地面与关卡几何的实体接触也会产生同样的事件，此时 `BodyB` 为 nil：`ContactEvent.TriMesh`、`Heightfield` 或 `Voxel` 指明该碰撞体，`Feature` 指明接触最深的三角形、高度场网格三角形或体素，`Normal` 从碰撞体指向 `BodyA`。每个刚体（或复合子碰撞体）与碰撞体之间无论接触多少三角形或体素都只算一个接触；刚体在其上休眠时仍持续派发 `ContactStay`，碰撞体被移除后的下一次 `Step` 派发 `ContactExit`。事件按 `BodyA` 排序，同一刚体的刚体对排在静态碰撞体接触之前。

另外提供两个在主协程上确定性触发的求解前钩子（`Workers=1` 与 `Workers>1` 完全一致）：

- `World.ShouldCollide func(a, b *Body) bool`：在窄相碰撞、触发器、休眠唤醒与 CCD 扫掠前按规范 ID 序（`a.ID <= b.ID`）调用；返回 `false` 会抑制该刚体对的碰撞与触发器重叠。
- `World.PreSolve func(*PreSolveContact)`：在热启动和速度/位置求解前，按确定接触顺序为每个活跃实体接触流形（以及 CCD 撞击）调用一次；回调可调用 `c.Disable()` 禁用本次子步的接触响应，或覆写 `Friction`、`Restitution` 与 `TangentVel`（非有限或越界值会自动清洗）。

实体的 `ContactEnter` 与 `ContactStay` 事件带有 `NormalImpulse` 和 `TangentImpulse`（N*s），即求解器在整个步进中对该刚体对施加的法向冲量与摩擦冲量，按所有流形点和子步求和，包含恢复系数与连续碰撞检测的冲击。`BodyA` 受到 `Normal*NormalImpulse + TangentImpulse`，`BodyB` 受到其相反值，因此从高度 h 落到地面的刚体在撞击时报告约 m*sqrt(2gh)*(1+恢复系数)。`ContactExit`、触发器事件以及求解器跳过的静置刚体对（两个刚体都是静态、运动学或休眠，或运动学、休眠刚体与静态碰撞体的接触）上两者均为零。

支持在 `OnContact` 或 `OnTrigger` 回调内部直接调用 `World.RemoveBody`：

- 涉及该被移除刚体的所有当前活跃重叠对（已派发过 `ContactEnter`）会在 `RemoveBody` 返回前按确定键序立即派发 `ContactExit`。
- 同一步中尚未派发的涉及该刚体的其余 `ContactEnter`、`ContactStay` 或 `ContactExit` 事件会被抑制，因此任何刚体对都不会在收到 `ContactExit` 后再次收到事件，也不会在未收到 `ContactEnter` 的情况下收到孤立的 `ContactExit`。
- `World.ContactEvents()` 会在立即派发 `ContactExit` 的位置记录这些退出事件并省略被抑制的事件，与回调派发顺序保持一致。

### 物理材质

可以将共享的 `*PhysicsMaterial`（`Friction`、`StaticFriction`、`Restitution`、`FrictionCombine`、`RestitutionCombine`、`LinearDamping`、`AngularDamping`）挂到 `Body.Material` 上，或调用 `Body.ApplyMaterial(mat)` 将其数值复制到刚体上。当 `Body.Material` 非空时，接触求解与速度阻尼直接读取材质经限幅后的表面属性（`Friction >= 0`、`Restitution` 在 `[0, 1]` 内、阻尼非负），因此修改共享材质会立即作用于所有引用它的刚体——跨 `World.Save` 与 `World.Restore` 亦保持一致。来自 [`game/resource`](resources.md#physicsmaterial) 的共享 `*.physics.yaml` 文件可通过 `mat.ApplyTo3D(body)` 应用到 3D 刚体。`Body`、`TriMeshCollider`、`HeightfieldCollider` 与 `VoxelCollider` 带有同样的 `StaticFriction`、`FrictionCombine` 与 `RestitutionCombine`：摩擦求解开始时两表面几乎没有相对滑动的接触，能承受组合后的静摩擦系数，一旦滑动则按 `Friction` 计算（`StaticFriction` 小于 `Friction` 时按 `Friction` 计）。`CombineAverage`、`CombineMin`、`CombineMultiply` 和 `CombineMax` 取代默认的几何平均摩擦与取较大值的弹性，两个表面的模式不同时取较大的那个，与 PhysX 和 Unity 一致。`World.IgnoreStaticCollision(body, colliderID)` 与 `AllowStaticCollision` 关闭或恢复某个刚体与某个静态网格、高度场或体素碰撞体之间的碰撞，例如门与它铰接的门框网格。

静态 `TriMeshCollider` 与 `HeightfieldCollider` 同样支持逐三角形和逐格子的物理材质：通过 `Materials []*PhysicsMaterial` 搭配 `TriangleMaterials []uint16`（按 `Triangles` 下标索引）或 `CellMaterials []uint16`（按行优先 `cz*(Cols-1) + cx` 索引）。接触流形、CCD 撞击以及 XPBD 软体表面接触都会读取命中三角形或格子经限幅后的 `Friction` 与 `Restitution`；当 `Materials` 为空或索引缺失、`nil`、越界时自动回退到碰撞体自身的标量 `Friction` 和 `Restitution`。`RaycastHit`、`ClosestPointHit`、`TestMotionResult` 与 `OverlapHit` 均暴露 `MaterialIndex`（无逐三角形/逐格子材质时为 `-1`；若仅填写 `TriangleMaterials`/`CellMaterials` 而留空 `Materials`，则直接返回调用方定义的表面编号）。`NewTriMeshColliderWithMaterials` 按输入三角形逐个接收 `TriangleMaterials` 条目，并随退化三角形一同丢弃其条目。

复合子形状的 `CompoundChild.Material` 让刚体这一部分上的接触使用自己的 `Friction` 与 `Restitution`（为 nil 时用刚体的），因此一个静态关卡刚体可以在混凝土旁带一块冰面。`PhysicsMaterial.Name` 为表面命名（如 `"ice"`），供脚步声与撞击音效查询：`RaycastHit.Material()` 返回命中的子形状、刚体、三角形或格子的材质，`Body.ChildMaterial(ContactEvent.ChildIndexA)` 则为接触查出对应材质。

### 岛屿休眠

动态刚体按岛屿（island）整体休眠，而不是逐个单独休眠。每步都会依据实体接触与关节构建岛屿（静态、运动学与触发器刚体不会连接岛屿）；只有当整个岛屿中的每个刚体都允许休眠（`Body.AllowSleep`），且线速度与角速度分别保持在 `World.SleepLinearThreshold`（`DefaultSleepLinearThreshold`，0.05 m/s）和 `World.SleepAngularThreshold`（`DefaultSleepAngularThreshold`，0.05 rad/s）以下、残余穿透不超过 5 mm，并持续达到 `World.TimeToSleep`（`DefaultTimeToSleep`，0.4 s）时，整个岛屿才会一同进入休眠。`World` 上这些字段为零、负值、NaN 或无穷大时自动回退为默认值。

清醒的动态刚体绝不会与休眠刚体直接求解：清醒动态刚体以任意速度与休眠刚体产生新接触或保持接触时，都会在速度积分与求解之前唤醒被触及的整个岛屿，并保留休眠堆叠的热启动接触冲量缓存。以下情况同样会唤醒整个休眠岛屿：运动学刚体（通过速度运动或直接修改 `Pos`/`Rot`）或发生移动的静态刚体碰到它或通过关节与它相连；岛内任一刚体被直接唤醒（`Wake`、`ApplyImpulse`、`ApplyAngularImpulse`、`ApplyImpulseAtPoint`、直接赋予非零速度或修改位姿、或将 `Body.AllowSleep` 设为 `false`）；主动关节马达/弹簧驱动它；某个接触结束（支撑物移开）；附近的 `VoxelCollider` 方块改变实体性或脚下支撑方块消失；以及调用 `WakeInBox` 或移除刚体、网格、高度场、体素碰撞体、关节时。

- 设置 `World.DisableSleep = true` 可保持所有刚体清醒（并在下一次 `Step` 时唤醒已休眠的刚体）。
- 设置 `Body.AllowSleep = false`（对零值初始化的 `Body` 字面量可在 `AddBody` 前调用 `Body.SetAllowSleep(false)`）可使单个动态刚体及其接触/关节岛屿保持清醒，而不影响其他独立岛屿休眠（`NewDynamicBody` 与 `AddBody` 默认将 `AllowSleep` 设为 `true`）。

常规堆叠（例如 10 层等质量方块塔）仅凭多点接触流形与逐点热启动即可稳定静置且无残余漂移。冲击传播（shock propagation）仅限定作用于存在大质量比（上方质量超过下方动态刚体 `4` 倍，例如 100 kg 压在 1 kg 上）或堆叠层数超过 12 层的竖直支撑柱（接触法线与 `-Gravity` 夹角约 45° 以内），自下而上将下方刚体视为不可移动并把重叠维持在约 1 mm。仍陷入相邻刚体超过 5 mm 的刚体不会进入休眠，被压得深于 1 cm 的休眠刚体会被唤醒，因此休眠不会把穿透冻结下来。重力为零时没有"上"方向，冲击传播会自动跳过。

落到高度场表面以下的形状会被向上推出，推出深度沿朝上的三角形法线测量，因此一次修正就能离开表面，而不是只推出到下方最近点的较浅距离。位于格子旁边的形状（例如站在台阶下、碰到台面边缘的形状）保留自身接触的深度，不会被抬到台面上。

单步内平移与旋转使形状核心上任意一点移动超过自身最小尺寸一半的动态刚体——以及设置了 `Body.Bullet = true` 的刚体在每一步——都会使用基于 GJK 的保守推进（conservative advancement）从起始位姿到结束位姿（同步插值旋转）对静态、运动学和休眠刚体以及三角网格、高度场、体素碰撞体做扫掠，不再受采样步数上限限制。设置了 `Body.Bullet = true` 的刚体还会同时对清醒动态刚体做扫掠，并在整步内同步插值两个刚体的位姿；非 `Bullet` 动态刚体之间不做扫掠。发生撞击时，刚体（以及被击中且发生移动的动态目标）会停在最早碰撞时刻减去微小间隙的位置，按恢复系数去掉相对法向接近速度，唤醒休眠目标所在岛屿，并为刚体间撞击记录 `ContactEnter` 事件。本步开始时刚体所依托的静态表面以及完全位于该表面背后的共面静态部件不会阻挡扫掠，因此高速刚体能够顺滑滑过拼接方块、三角网格、高度场与体素地面。

### 宽相加速

`World` 使用分离的确定性静态与动态 AABB 树来加速刚体配对检测、射线检测（`Raycast`、`RaycastFirst`、`RaycastLayer`、`RaycastFirstLayer`、`RaycastFirstLayerFilter`、`RaycastWith`、`RaycastFirstWith`）、形状投射（`ShapeCast`、`ShapeCastAll`、`ShapeCastLayer`、`ShapeCastAllLayer`、`ShapeCastWith`、`ShapeCastAllWith`）、运动测试（`TestMotion`）、最近表面查询（`ClosestPoint`、`ClosestPointWith`）、重叠查询（`QueryOverlap`、`OverlapLayer`）、CCD 扫掠、`WakeInBox` 以及 `CharacterController` 查询：

- **静动分离的双树结构**：静态非触发器刚体、`TriMeshCollider` 与 `HeightfieldCollider` 存放在静态树中（每个三角网格和高度场仅占一个宽相条目，内部继续使用自身的 BVH 或网格），通过自顶向下划分构建紧凑的空间结构，使静止关卡几何在没有物体靠近时几乎零开销。动态、运动学与触发器刚体存放在动态树中，采用松弛包围盒（fat AABB）、按位移方向的前瞻扩展以及基于表面积启发式（SAH）的树旋转，使休眠或慢速刚体几乎不触发树更新。未发生变化的休眠刚体会跳过每子步的树查询与窄相检测，并按位一致地沿用已有的实体接触记录。
- **确定性顺序**：候选碰撞对按刚体插入顺序排序，射线与重叠查询遵循与线性扫描一致的确定性决胜规则，因此模拟轨迹、事件与查询命中结果与暴力遍历按位完全一致。
- **并行岛求解**：将 `World.Workers` 设为大于 1 时，速度求解与位置修正阶段都会把彼此独立的约束岛（由接触或关节连接的清醒动态刚体连通分量）分发到多个工作协程并行求解。由于各岛访问的刚体、接触区间与关节互不相交，结果与 `Workers <= 1` 按位完全一致，且 `Workers` 不计入 `Checksum` 或快照。
- **自动同步**：`AddBody`、`RemoveBody`、`AddTriMesh`、`RemoveTriMesh`、`AddHeightfield`、`RemoveHeightfield`、`Restore` 与 `Step` 会自动维护宽相结构。对于可变形或带动画的静态网格，可调用 `TriMeshCollider.UpdateVertices(positions)`（或直接修改 `Triangles` 后调用 `TriMeshCollider.Refit()`）以 O(N) 时间和零分配自底向上原地重算内部 BVH 包围盒而不重建树拓扑，同步更新每个已挂载 `World` 中的宽相包围盒，并通过 `WakeInBox` 唤醒与新旧包围盒外扩并集重叠的休眠刚体。如果在两次 `Step` 之间直接修改了刚体的 `Pos`、`Rot`、`Shape`、`Static` 或 `IsTrigger` 并立即执行 `Raycast*`、`ShapeCast*`、`TestMotion`、`ClosestPoint*` 或重叠查询，请先调用 `world.SyncBroadphase()`。

## 体素碰撞体

`VoxelCollider`（通过 `NewVoxelCollider(grid)` 创建并用 `World.AddVoxelCollider` 加入，或由 `game/voxel` 的 `voxel.NewCollider(w)` / `w.Collider()` 直接适配）无需构建三角网格，即可让刚体、`CharacterController`、CCD 以及世界级射线/重叠查询直接与任意 `VoxelGrid` 碰撞：

- **直接实体块查询**：`QueryBlocks`、`TestShape`、`CollectContacts`、`Raycast`（3D Amanatides & Woo DDA；网格实现 `VoxelBoundsGrid` 时自动包围盒裁剪）和 `Sweep`（轴对齐盒体采用解析闵可夫斯基和扫掠；球体、胶囊与带朝向盒体采用子步加二分 TOI 精化）按确定性的 `(y, z, x)` 顺序访问实体体素。
- **内部接缝过滤**：自动过滤被相邻实体方块遮挡的内部面，滑行的木箱、球体、胶囊与角色不会在平整体素地面或墙面的接缝处卡住。
- **编辑零重建与自动唤醒**：方块编辑立即生效无需重建。实现 `VoxelEditNotifier` 的网格会在实体性变化或清空时自动触发 `NotifyBlockChanged` / `NotifyReset`（通过 `World.WakeInBox` 传递唤醒附近及堆叠的休眠刚体）；普通 `VoxelGrid` 也会在下次 `World.Step` 时检测支撑消失并唤醒休眠刚体。

## glTF、GridMap 与高度图碰撞体

无需手动拷贝顶点或逐格创建包围盒，即可直接从 glTF 场景、`world3d` 网格地图和标准 Go 高度图图像构建静态关卡碰撞体；glTF 构建函数位于 `game/pkg/physics3d/physics3dgltf`，因此只导入 `pkg/physics3d` 不会链接任何模型加载器：

- **glTF 三角网格**：`physics3dgltf.NewTriMeshFromPrimitive(prim, worldMat)`、`NewTriMeshFromMesh(mesh, worldMat)` 与 `NewTriMeshFromNode(doc, nodeIdx)` 从带索引或无索引的 `Triangles`、`TriangleStrip`、`TriangleFan` 图元构建带 BVH 加速的 `*TriMeshCollider`，自动应用节点完整世界变换并在负行列式镜像变换时翻转绕序以保持外法线朝向。
- **glTF 碰撞节点约定（`-colonly` 与 `extras.collider`）**：`physics3dgltf.AddColliders(world, doc, opts)` 与 `BuildColliders(doc, opts)` 识别碰撞节点名后缀（`-col`、`-colonly`、`-boxcol`、`-boxcolonly`、`-spherecol`、`-spherecolonly`、`-capsulecol`、`-capsulecolonly`、`-convcol`、`-convcolonly`，不区分大小写并兼容 Blender 的 `.001` 复制编号）以及 `node.Extras`（`{"collider": "box" | true | {"shape", "draw", "only", "trigger", "tag", "center", "halfExtents"|"size", "radius", "height", "friction", "restitution", "surface", "layer", "mask"}}`）。盒体与胶囊体完整保留节点旋转（定向盒体与旋转胶囊体）；`-convcol` / `-convcolonly` 构建静态 `ConvexHull` 刚体（网格不构成体积时退回 `TriMeshCollider`），顶点数上限由 `ColliderOptions.MaxHullVertices` 控制。每个节点各自成为一个静态刚体；`BuildBodyShape(doc, nodes, opts)` 则把放置在刚体坐标系中的节点合成一个形状（多个时为 `ShapeCompound`），供会运动的刚体使用，`ConcaveAsHull` 会把三角网格节点转为凸包；节点的 `friction`、`restitution` 与 `surface` 成为其子形状的 `CompoundChild.Material`，或其三角形在 `ConcaveMaterials` 与 `ConcaveTriangleMaterials` 中的条目，节点未设置的值由 `BodyShapeOptions.Friction` 与 `Restitution` 补上（为 nil 时取刚体默认值 0.5 与 0）。渲染器可通过 [`game/gltf`](3d-models-blender.md#碰撞节点-colonly-与-extrascollider) 的 `doc.DrawableNodes()` 或 `node.IsDrawable()` 跳过仅碰撞节点；卸载流式关卡时调用 `Colliders.RemoveFromWorld(world)` 即可一键移除。
- **glTF 刚体（`KHR_physics_rigid_bodies`）**：`physics3dgltf.AddPhysics(world, doc, opts)` 与 `BuildPhysics(doc, opts)` 按模型中草案扩展 `KHR_physics_rigid_bodies` 的声明构建物理（碰撞几何可按 2026 年 1 月起草案的写法用 `mesh` 指定，也可按更早导出的写法用 `node` 指定），形状可用 `KHR_implicit_shapes` 的盒体、球体、胶囊体、圆柱体与平面：每个 `motion` 节点成为一个动态或运动学刚体，使用其编写的质量、质心、惯量、初速度与重力系数，并包含其子树中的碰撞体与触发器；不在任何 motion 之下的碰撞体与触发器成为静态刚体或三角网格；每个关节成为一个带限位（设有刚度时为软限位）与驱动的 `SixDOFJoint`；物理材质提供摩擦与弹性，碰撞过滤器中的每个碰撞系统对应一个层位（`Physics.CollisionSystems`）。带碰撞节点名后缀或 `extras.collider` 的节点保留该碰撞体，不含该扩展的模型得到与 `BuildColliders` 完全相同的结果。`Physics.Bodies` 的每一项都标明其节点，每步之后把刚体的 `Pos` 与 `Rot` 写回该节点；`game/gltf` 的 `doc.PhysicsRigidBodies()` 返回解析后的扩展，`gltf.SetPhysicsRigidBodies` 则把扩展写入 `.glb`，文件其余部分保持原样。
- **3D 贪心合并盒体与 `GridMap` 刚体**：`MergeBoxes(boxes, eps)` 按 X → Z → Y 顺序在容差 `eps`（默认 `1e-4`）内贪心合并相邻对齐的轴对齐盒体，输出完全等价的确定性合并结果。对 [`world3d.GridMap`](world3d.md#模块化-3d-gridmap) 调用 `grid.AddCollidersToWorld(world, opts)` 可提取所有格子的 `ColliderBoxes` 并自动合并相邻格子为更少的静态刚体（设置 `DisableMerge: true` 可按单格创建）。
- **从 `image.Image` 构建高度场与原地局部更新**：`NewHeightfieldFromImage(img, HeightfieldImageOptions{...})` 支持任意 8 位/16 位灰度或彩色 `image.Image`（可选 `HeightmapLuminance`、`HeightmapRed`、`HeightmapGreen`、`HeightmapBlue`、`HeightmapAlpha` 通道），可配置 `CellSize` 或 `WorldWidth`/`WorldDepth`、`MinHeight`/`MaxHeight`、`Origin`、`FlipZ`，以及可选的 `(Cols, Rows)` 重采样（设置 `Bilinear: true` 启用双线性插值）。已有 `world3d.Heightmap` 时可直接调用 `hm.Collider()`。每个网格单元默认采用与 `world3d.Heightmap` 一致的反对角线剖分 `HeightfieldDiagonalAnti`（`(cx+1, cz) -> (cx, cz+1)`；如需 `(cx, cz) -> (cx+1, cz+1)` 可设为 `HeightfieldDiagonalMain`）。逐格空洞掩码（`SetHole`、`IsHole`、`HasHoles`、`SetHoleMask`、`HoleMask`、`ClearHoles`）会在 `HeightAt`、射线、形状扫掠、最近点、刚体、`CharacterController`、CCD 与 `SoftWorld` 中跳过被挖空的格子。原地修改 `Heights` 或 `Holes` 后（或通过 `UpdateRegionData`）调用 `hf.UpdateRegion(c0, r0, c1, r1)`，即可在不重建碰撞体的前提下更新包围盒与粗测代理，并通过 `World.WakeInBox` 唤醒受影响区域内的休眠动态刚体。

```go
doc, err := gltf.LoadFS(assetsFS, "levels/courtyard.glb")
if err != nil {
	return err
}
levelCols, err := physics3dgltf.AddColliders(world, doc, physics3dgltf.ColliderOptions{})
if err != nil {
	return err
}
// 仅绘制视觉节点（自动跳过 -colonly / draw:false 碰撞节点）：
for _, nodeIdx := range doc.DrawableNodes() {
	drawGLTFNode(doc, nodeIdx)
}

hf, err := physics3d.NewHeightfieldFromImage(heightImg, physics3d.HeightfieldImageOptions{
	WorldWidth: 64,
	MinHeight:  -2,
	MaxHeight:  18,
})
if err == nil {
	world.AddHeightfield(hf)
}
_ = levelCols
```

## 重力缩放与区域体积

`Body` 和 `CharacterController` 均支持独立的 `GravityScale`（`NewDynamicBody` 与 `NewCharacterController` 默认为 `1`；调用 `SetGravityScale(0)` 可设为失重，负值可反转重力）。

任意触发器刚体（`Body.IsTrigger = true`）都可以配置 `Body.Area`（`AreaSettings`），在 `World.Step` 和 `CharacterController.Move` 中对重叠的动态刚体和角色覆盖重力、线性/角阻尼以及流体浮力与阻力：

- **重力模式与优先级**：`GravityMode` 支持 `AreaOverrideCombine`、`AreaOverrideReplace` 和 `AreaOverrideAdd`，按 `Priority` 降序解算（同优先级按刚体插入顺序确定性决胜）。支持定向 `Gravity`，也支持 `PointGravity` 向 `GravityPoint` 施加中心点引力，并配置 `GravityStrength`、`GravityFalloff`（`GravityFalloffNone`、`GravityFalloffLinear`、`GravityFalloffInverse`、`GravityFalloffInverseSquare`）与 `GravityUnitDistance`。
- **阻尼覆盖**：`LinearDampingMode` / `LinearDamping` 与 `AngularDampingMode` / `AngularDamping` 使用相同的优先级和合并/替换/叠加规则覆盖刚体自身阻尼。
- **浮力与流体阻力**：设置 `FluidDensity`（kg/m³）后，根据刚体包围盒的浸没比例施加阿基米德浮力，使隐含密度为 `Mass / Volume` 的刚体稳定悬浮在浸没比例 `(Mass / Volume) / FluidDensity` 处，并配合 `FluidLinearDrag`、`FluidAngularDrag` 以及可选的水流速度 `FluidVelocity`。
- **区域形状**：区域可以是任意形状。判断点是否在凸包或圆柱体区域内时按其精确形状而非包围盒，凸包和圆柱体的浮力体积也取其自身体积（`ConvexHull.Volume`，或 πr²h）。
- **查询与角色控制器**：可通过 `world.GravityAt(point)` 或 `world.AreaEffectAtShape(shape, layer, mask)` 直接查询解算后的区域效果。`CharacterController.Move` 自动应用重叠区域的重力与阿基米德浮力（`CharacterController.Mass` 为正时据此计算，并乘以 `CharacterController.GravityScale`）、流体阻力与线性阻尼，并在控制器与 `MoveResult` 上报告 `SubmergedFraction`、`InFluid` 和 `FluidVelocity`；`CharacterController.EffectiveGravity(world)` 返回当前生效的重力向量。

```go
water := physics3d.NewStaticBody(
	physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 5, Z: 20}}),
	physics3d.Vec3{Y: -5},
)
water.IsTrigger = true
water.Area = physics3d.AreaSettings{
	FluidDensity:     1000,
	FluidLinearDrag:  5.0,
	FluidAngularDrag: 2.0,
}
world.AddBody(water)
```

## 关节与布娃娃

`World.AddJoint` 按确定的插入顺序求解 `DistanceJoint`、`BallJoint`、`SwingTwistJoint`、`HingeJoint`、`SliderJoint`、`FixedJoint`、`SixDOFJoint`、`GearJoint`、`RackAndPinionJoint`、`PulleyJoint` 和 `PathJoint`：

- `NewHingeJoint` 的铰链轴使用刚体 A 的局部空间，并按两个刚体当前的旋转把同一条世界轴换算到刚体 B 的局部空间，因此朝向不同的刚体也绕同一条世界轴转动。`HingeJoint.Angle` 会跨步累计，持续转动的铰链会报告超过 ±π 的角度，`MinAngle`/`MaxAngle` 也可以跨越一圈以上。除速度马达（`MotorTargetVel`、`MotorMaxTorque`）外，还支持可选的弹簧与位置驱动（`DriveTargetAngle`、`DriveStiffness`、`DriveDamping`、`DriveMaxTorque`），可将门或主动关节平滑拉回目标角度。
- `SliderJoint` 除限位与速度马达外，同样支持沿滑轨轴的弹簧与位置驱动（`DriveTargetPos`、`DriveStiffness`、`DriveDamping`、`DriveMaxForce`）。
- `DistanceJoint` 在距离位于 `[MinDistance, MaxDistance]` 之内时是松弛的；`Stiffness` 和 `Damping` 只让上下限变软，若要静止长度为 `L` 的弹簧，把两个上下限都设为 `L`。
- `SwingTwistJoint` 为球窝关节提供四象限非对称椭圆摆动锥（`SwingMin1`、`SwingMax1`、`SwingMin2`、`SwingMax2`）与独立的扭转范围（`MinTwist`、`MaxTwist`），并可通过 `SwingAngles()` 和 `TwistAngle()` 读取当前角度；此外支持在限位之前求解的 3D 角速度马达（`MotorTargetVel`、`MotorMaxTorque`）以及最短弧目标朝向 PD 弹簧驱动（`DriveTargetRot`、`DriveStiffness`、`DriveDamping`、`DriveMaxTorque`），用于主动布娃娃。`BuildRagdoll` 对非铰链关节（肩、髋、躯干、头部等）使用 `SwingTwistJoint`，对肘、膝及显式指定 `HingeAxis` 的骨骼使用 `HingeJoint`；`SkeletonJoint` 支持可选的非对称摆动限位、`TwistLimit` / `MinTwist` / `MaxTwist`（仅设置 `SwingLimit > 0` 时默认启用 ±π/4 扭转限制，防止四肢绕自身轴自由旋转）、逐骨骼主动布娃娃驱动覆写（`DriveStiffness`、`DriveDamping`、`DriveMaxTorque`）以及局部模拟分组名 `Group`。
- `Ragdoll` 支持四种模拟模式（`RagdollKinematic`、`RagdollDynamic`、`RagdollBlended` 以及由 `HingeJoint` 与 `SwingTwistJoint` 角向 PD 弹簧和按质量缩放的根骨骼世界空间 PD 弹簧驱动的 `RagdollActive`，切离 `RagdollActive` 时自动关闭所有驱动）、逐骨骼与局部身体控制（`SetBoneMode`、`BoneMode`、`SetSubtreeMode`、`SetGroupMode`）、骨骼查询与受击冲量（`BoneIndex`、`BodyByName`、`ApplyBoneImpulse`、`ApplyBoneImpulseByName`）、静止姿态检测（`IsSettled`）以及起身姿态恢复（`RecoveryRootPose` 通过向下射线或显式 `GroundHeight` 区分仰卧 `RagdollFacingUp` 与俯卧 `RagdollFacingDown` 并对齐地面根变换，配合 `WriteLocalPose`、`BlendIntoPose` 与 `BlendIntoLocalPose` 无跳变地平滑过渡回 `anim3d.Pose`）。
- `SixDOFJoint` 通过 `AxisConfig` 独立配置 3 个线性轴（`Linear[0..2]`）和 3 个旋转轴（`Angular[0..2]`）：支持 `Mode`（`AxisFree`、`AxisLocked`、带 `Min`/`Max` 及可选 `LimitRestitution`/`LimitStiffness`/`LimitDamping` 的 `AxisLimited`）、弹簧刚度与阻尼（`Stiffness`/`Damping`），以及按 `MaxForce` 限幅的 `Drive`（`DriveNone`、`DrivePosition`、`DriveVelocity`，目标为 `TargetPos`/`TargetVel`）。
- `GearJoint`（`NewGearJoint`）按 `Ratio` 耦合两个刚体的旋转轴（`AngleA() + Ratio * AngleB() = 0`）；`RackAndPinionJoint`（`NewRackAndPinionJoint`）将小齿轮旋转与齿条平移耦合（`RackTranslation() = Ratio * PinionAngle()`）；`PulleyJoint`（`NewPulleyJoint`）通过两个固定世界滑轮锚点（`WorldAnchorA`、`WorldAnchorB`）将加权绳长（`LengthA() + Ratio * LengthB()`）约束在 `[MinLength, MaxLength]` 内；`PathJoint`（`NewPathJoint` / 基于任意 `math3d.Curve3D` 如 `*math3d.CurvePath3D` 的 `NewPathJointFromCurve`）将刚体锚点约束在开放或闭合 3D 折线路径上，支持 `PathRotationFree` / `PathRotationTangent` / `PathRotationFull` 朝向锁定、切向马达、位置弹簧驱动及弧长限位。
- 所有带限位的关节（`HingeJoint`、`SliderJoint`、`BallJoint`、`SwingTwistJoint`、`SixDOFJoint` 的 `AxisConfig`、`PulleyJoint` 与 `PathJoint`）均支持可选弹性回弹限位（`LimitStiffness == 0` 时 `[0, 1]` 范围的 `LimitRestitution`）与柔性弹簧限位（`LimitStiffness > 0`、`LimitDamping >= 0`）；保持零值时维持原有的刚性零恢复系数限位。
- 每个内置关节都可通过 `ReactionForce()`（牛顿）和 `ReactionTorque()`（牛·米）读取上一步施加在 `BodyB` 上的世界空间反作用力与反作用力矩，并支持可选的 `BreakForce` 和 `BreakTorque` 断裂阈值。当关节在 `World.Step` 中超过任一阈值时，会被标记为 `Broken()`，在位置修正前从世界中移除并唤醒动态刚体，同时按确定顺序通过 `World.JointBreakEvents()` 和 `World.OnJointBreak` 上报。

## 角色控制器

`CharacterController` 通过 `Move(world, wishMove, dt)` 在 `World` 中移动一个运动学胶囊（`Pos` 为脚底位置，尺寸为 `Radius` 和 `Height`）：

- 在平地上行走，并在不超过 `MaxSlopeAngle`（默认 45°）的斜坡上平滑上下滑行；支持自定义 `UpDirection`（默认 `(0, 1, 0)`，可用于球形 `PointGravity` 行星行走）、独立于 `StepHeight` 的 `FloorSnapLength`（默认 `0.35`），以及 `FloorStopOnSlope`、`FloorConstantSpeed` 和 `SlideOnCeiling` 开关。
- 阻止攀爬超过 `MaxSlopeAngle` 的陡坡，并在重力作用下沿陡坡滑落。
- 在验证头顶净空、水平前进增益和可站立踏面后，自动迈上不超过 `StepHeight` 的台阶。
- 通过 `CanResize(world, radius, height)` 与 `TryResize(world, radius, height)` 在调整尺寸（如蹲下后起身）前检查头顶和周围净空。
- 遇到竖直墙面时干净停止，斜向撞墙时沿墙面切向滑行而不穿透，并在 `MoveResult.SlideCollisions`（`SlideCollision`）中按碰撞顺序报告接触记录。
- 以结合质量与接近速度的接触点冲量（`ApplyImpulseAtPoint`）推动走进的动态刚体，受 `PushForce` / `MaxPushForce`（牛顿）限幅（两者均为 0 时动态刚体像墙一样挡住角色），并根据 `Mass` 对动态 `GroundBody` 地面（如跷跷板和浮力木筏）施加向下的重量载荷。`Mass` 默认为 0，此时不施加这种重量、浮力，也不进行仅靠 `MaxPushForce` 的推动；需要时设置它（例如 70 kg）来启用。
- 在重叠的流体 `AreaSettings` 触发器中上报 `SubmergedFraction`、`InFluid` 与 `FluidVelocity`，并依据 `Mass` 施加真实的阿基米德浮力。
- 在 `CharacterController` 和 `MoveResult` 中上报支撑刚体（`GroundBody`）、接触点处的地面速度（`GroundVelocity`）以及本步偏航角增量（`GroundYawDelta`）。
- 每步按运动学或动态地面刚体的精确线性与角运动携带角色——绕平台枢轴无漂移旋转胶囊位置，并在 `ApplyPlatformYaw` 为 `true`（`NewCharacterController` 默认开启）时将 `GroundYawDelta` 累加到 `Yaw`。
- 通过 `PlatformOnLeave` 配置起跳或走离移动平台时的速度继承策略：`PlatformLeaveAddVelocity`（默认，继承完整地面速度）、`PlatformLeaveAddUpwardVelocity`（继承水平与向上速度，忽略向下分量）或 `PlatformLeaveDoNothing`（离开时丢弃平台速度）。
- 通过沿分离法线推出角色来解算向胶囊移动的运动学刚体（滑动门、移动墙、升降梯）；当角色被夹在对向表面之间且无法有效分离时，在 `MoveResult.Crushed`（及 `CharacterController.Crushed`）中上报挤压状态。

```go
cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0}, 0.3, 1.8)
cc.PlatformOnLeave = physics3d.PlatformLeaveAddUpwardVelocity
loop := &gameloop.Loop{
	Update: func(dt time.Duration) {
		res := cc.Move(world, physics3d.Vec3{X: 3.5}, dt)
		_, _, _ = res.Pos, res.GroundBody, res.Crushed
	},
}
```

角色控制器不是 `World` 中的刚体，因此动态刚体自身不会与它碰撞。需要碰撞时，添加一个跟随 `Pos` 的运动学刚体，并把 `IgnoreBodyID` 设为它的 ID。

## 调试绘制

`game/pkg/physics3d/physics3ddebug` 将依赖 `core.Drawing` 的调试绘制拆分到独立子包，使无头服务端可以在不链接 NSGo 的情况下导入 `pkg/physics3d`。

`physics3ddebug.DrawWorld`、`DrawBody`、`DrawShape`、`DrawCharacter`、`DrawContact` 和 `DrawRaycast` 通过视图投影矩阵把碰撞体线框、接触和射线画到 `core.Drawing` 上，样式由 `physics3ddebug.DebugStyle` 决定；`physics3ddebug.DrawLine3D` 绘制单条线段，`physics3ddebug.Project` 将世界空间点投影到 `core.Bounds` 视口。凸包以 `HullColor` 绘制每一条棱，圆柱体以 `CylinderColor` 绘制两端端盖的圆环和四条侧边线，复合形状则按各自基本形状的颜色绘制每一个子碰撞体（`DrawWorld` 也会为每对碰撞中的子形状绘制接触标记）；`physics3d.ConvexHullEdges` 和 `physics3d.CylinderEdges` 返回这些线段，供其他渲染器使用。release 构建中它们编译为空操作。

线段在投影前先按相机视锥裁剪。`viewProj` 是 `math3d.Mat4`，默认的近平面是裁剪空间 `z >= 0`，与 `math3d.Perspective`、`math3d.Ortho` 和 `render3d` 的相机（`[0, 1]` 深度）一致，与 `render3d.ProjectSegment` 相同。对于 OpenGL 风格的 `[-1, 1]` 深度投影，例如 `math3d.PerspectiveNO` 或 `math3d.OrthoNO`，请设置 `DebugStyle.DepthNO`（单条线段和单个点分别用 `physics3ddebug.DrawLine3DNO` 和 `physics3ddebug.ProjectNO`）：它在 `z >= -w` 处裁剪。对 `w` 处处为 1 的 `[0, 1]` 正交相机设置它，会画出相机背后的碰撞体。

```go
viewProj := math3d.Perspective(fovY, aspect, near, far).Mul(math3d.LookAt(eye, target, math3d.Vec3Up()))
physics3ddebug.DrawWorld(d, viewProj, viewport, world, physics3ddebug.DefaultDebugStyle())
```

## 绳索、布料与软体（XPBD）

`SoftWorld` 使用纯 Go、确定性的扩展基于位置动力学（XPBD）求解器模拟 3D 绳索、布料网格与四面体软体：

- **粒子与约束**：`Particle`（`Pos`、`Vel`、`InvMass`、`Radius`、`Friction`、`Restitution`、`Pinned`、`Layer`/`Mask`）、双向与单向距离约束 `DistanceConstraint`（`AddDistance`、`AddTether`，支持可选 `BreakStretch`、`MaxForce` 与 `Broken` 断裂状态）、无奇异点的二面角弯曲约束 `BendingConstraint`（`AddBending`）、四面体体积约束 `VolumeConstraint`（`AddVolume`）、闭合三角网格全局体积与气压约束 `PressureConstraint`（`AddPressure`），以及基于极分解的形状匹配约束 `ShapeMatchingConstraint`（`AddShapeMatching`）。
- **刚体双向附着与碰撞冲量**：`AttachBody` 在局部锚点处将粒子耦合到动态或运动学 `*Body`（`Compliance == 0` 为刚性挂点，`> 0` 为弹性连接），将线性与角向反作用冲量反馈回刚体并自动唤醒休眠刚体。当 `SoftWorld.World` 中包含动态刚体时，粒子与刚体的碰撞同样按质量权重交换大小相等、方向相反的线性冲量、角向冲量（使用 `WorldInvInertiaTensor`）、库仑摩擦与弹性恢复冲量，严格遵循 `LockRotation` 与 `AllowedDOFs` 自由度锁定并自动唤醒休眠刚体（例如动态刚体球落到固定四周的布料蹦床上时干净减速并反弹）。
- **碰撞与层级过滤**：配置 `SoftWorld.World` 后，粒子可与非触发器 `Body`（带朝向盒体、球体、胶囊体、凸包、圆柱与复合形状）、`TriMeshCollider` 以及 `HeightfieldCollider` 碰撞，并遵循 `Layer`/`Mask` 过滤规则。
- 启用 `SoftWorld.SelfContact` 可分离同一世界内半径为正的粒子。碰撞层掩码仍然生效，双向距离约束连接的邻点相互排除。分离时，固定粒子和刚性附着的粒子位置不变。高速折叠时可单独启用 `SoftWorld.SweptSelfContact`，检测每个子步内的粒子运动路径。两种模式都可能漏掉粒子间隙中的三角形穿插。
- 启用 `ClothConfig.MeshSelfContact` 可向 `SoftWorld.ContactTriangles` 注册网格三角形。曲面约束检测子步内的穿越并跳过共享顶点的特征对。额外求解会增加开销，无法解开已有穿插或处理持续共面运动。折叠密集时可增加子步数。
- `Particle.Wind` 按世界坐标给单个粒子追加风力加速度，与 `SoftWorld.Wind` 叠加；`Particle.Damping` 给单个粒子追加线性阻尼，与 `SoftWorld.Damping` 叠加。分组布料通过它们在同一世界中保留各自的风力与阻尼设置。
- `SoftWorld.AeroSurfaces` 让三角形表面（布料用 `ClothGrid.Triangles()`）受风作用。`AeroSurface.Drag` 或 `Lift` 为正时，`Wind` 是空气速度（m/s），每个三角形按空气相对自身的速度、以 `AirDensity` 计算沿法线的阻力和垂直于气流的升力；否则 `Wind` 是加速度。`Turbulence`、`TurbulenceFrequency`、`TurbulenceScale` 和 `Seed` 叠加平滑的带种子阵风，按 `SoftWorld.Elapsed`（`Step` 推进的模拟时间）采样，因此重放时要把 `Elapsed` 与粒子一起恢复。
- **确定性 CPU 并行 XPBD（`SoftWorld.Workers`）**：设置 `SoftWorld.Workers >= 1` 启用确定性贪心图着色约束批次（`ColorDistanceConstraints`、`ColorBendingConstraints`、`ColorVolumeConstraints`，保证同一色组内不共享粒子或附着刚体；求解器使用允许约束共享固定粒子的 `SkipPinned` 变体，因此连到同一固定点的系绳只占一个色组），并并行执行逐粒子预测、世界碰撞解析、速度反推与 `ComputeVertexNormals`（按规范三角形升序累加面法线）。`Workers == 1` 与 `Workers > 1` 产生逐比特一致的粒子位置、速度、法线与 `SoftWorld.Checksum()`（`Workers <= 0` 保留原有顺序扫描）。
- **可选 GPU 计算 XPBD（`game/pkg/physics3d/gpuxpbd`）**：`gpuxpbd.NewGPUSoftSim` 在 WGSL 计算着色器中运行纯视觉高顶点布料与软体 XPBD（预测、图着色距离/弯曲约束、碰撞、速度更新与平滑法线打包），零逐帧 CPU 回读地直接写入可渲染 GPU 顶点缓冲（`VertexBuffer()`、`VertexBufferLayout()`）。GPU 与 CPU 回退路径均求解带各自 `Wind` 与 `Damping` 的粒子（`SetParticleWind` 可逐步改变风）、距离/拉绳约束与二面角弯曲约束、运动学固定点（`SetPinnedPositions`，与由 `AnchorConstraint` 驱动的固定粒子一致），以及带库仑摩擦的解析球体/平面与静态三角网格碰撞体（`Options.MeshColliders`、`SetMeshColliders`），在小型用例上与 `SoftWorld` 相差不超过 1 毫米（网格碰撞时不超过 1 厘米）。四面体 `Volumes`、`Pressures`、`ShapeMatchings`、`BreakStretch`/`MaxForce` 撕裂、自碰撞、`AeroSurfaces`、`Anchors`（固定粒子改用 `SetPinnedPositions`），以及 `SoftWorld.World` 刚体、高度场与附着仅在 CPU `SoftWorld` 中求解。当 `dev == nil` 或 `dev.SupportsCompute()` 为 false 时自动回退至 CPU `SoftWorld`，`Close()` 幂等。将 `gpuxpbd` 拆分到独立子包以保持 `pkg/physics3d` 零 NSGo 依赖的无头保证。
- **动画锚点**：`AddAnchor(particle, anchor, normal, maxDistance)` 添加一个 `AnchorConstraint`，让自由粒子保持在动画锚点 `MaxDistance` 范围内（负值表示不限距离），开启 `Backstop` 时还让它留在锚点沿 `Normal` 反方向 `BackstopDistance` 处平面的外侧；固定粒子随锚点移动。每次 `Step` 前把 `Anchor` 与 `Normal` 设为该步结束时的姿态，`Step` 会在各子步中把它们从上一步的姿态移动过去；瞬移或重置后调用 `SnapAnchors` 让它们从当前姿态重新开始。场景中的网格布料用它跟随蒙皮服装。
- **构建器、撕裂与场景声明**：`AddRope(RopeConfig)` 构建 3D 绳索（支持可选 `BreakStretch`/`MaxForce` 拉断）；`AddCloth(ClothConfig)` 与 `AddTearableCloth(ClothConfig)` 构建三角化布料网格（`ClothGrid.Index(col, row)`、`ClothGrid.Triangles()`），并通过 `TearableMesh` 拓扑拆分辅助（`TearEdge`、`TearBrokenConstraints`）在边断裂时移除跨越断口的三角形、同步更新 `ContactTriangles` 与 `Bendings`，并对分离的夹点顶点按质量守恒进行复制拆分；`AddSoftBox(SoftBoxConfig)` 构建 8 顶点 5 四面体可变形立方体；`AddTetMesh(positions, tets, TetMeshOptions)` 从任意四面体网格构建带校验与自动正向化、边界表面三角提取的体积软体；`AddPressureMesh(positions, tris, PressureMeshOptions)` 构建充气闭合三角网格；`AddShapeMatching(particles, ShapeMatchingOptions)` 添加基于极分解的刚体 rest-shape 弹性（可从翻转或塌缩状态干净恢复）；`Edges()` 返回未断裂的结构线框线段，`physics3ddebug.DrawSoftWorld(d, viewProj, viewport, sw, style)` 绘制调试覆盖层（`release` 构建下为空操作）。若要在版本 4 `*.scene.yaml` 中声明软体（`softBody3d:`，支持 `pressure`、`shapeMatching`、`tetMesh` 与 `cloth` 模式），可配置 `ObjectDoc.SoftBody3D` 并调用 `scenemodel.BuildSoftBodies(built, world)` 将 `*scenemodel.Built` 绑定到 `*physics3d.World`。直接集成于 `scenemodel.Renderer` 的布料组件请参阅 `cloth3d`（[`scenemodel`](scenemodel.md#布料模拟cloth3d)）。

```go
world := physics3d.NewWorld()
world.AddBody(physics3d.NewStaticBody(
	physics3d.SphereShape(physics3d.Sphere{Radius: 1.0}),
	physics3d.Vec3{Y: 1.0},
))

sw := physics3d.NewSoftWorld()
sw.World = world
sw.AddCloth(physics3d.ClothConfig{
	Origin:      physics3d.Vec3{X: -1.1, Y: 2.25, Z: -1.1},
	Width:       2.2,
	Height:      2.2,
	Cols:        10,
	Rows:        10,
	PinTopLeft:  true,
	PinTopRight: true,
})

// 在 gameloop.Loop.Update 中：
world.Step(dt)
sw.Step(dt)
```
## 快照、回滚与跨架构确定性

`World` 支持完整的世界状态快照、确定性 64 位 FNV-1a 校验和，以及跨 amd64 与 arm64 CPU 架构的比特级确定性：

- **`Save() / Restore(snap) / Checksum()`**：`World.Save()` 将所有公开和私有求解器状态捕获到带版本号的 `WorldSnapshot`（`SnapshotVersion` 为 13；`Restore` 同时兼容读取版本 1 到版本 12 快照）中，包括重力、求解器迭代次数、`Substeps`、`EnablePositionCleanup` 与休眠配置（`DisableSleep`、`SleepLinearThreshold`、`SleepAngularThreshold`、`TimeToSleep`）、去重的 `Materials` 材质表及 `BodySnapshot.MaterialIndex`、`BodySnapshot.ChildMaterialIndices`、`TriMeshSnapshot.MaterialIndices` 与 `HeightfieldSnapshot.MaterialIndices` 引用（使共享 `*PhysicsMaterial` 的身份跨序列化保留）、刚体（含完整形状，包括 `ConvexHull` 的几何数据、`Cylinder` 与 `ShapeCompound` 子形状、`CenterOfMass`、`InvInertiaTensor`、自定义质心/惯量覆写标记、`AllowedDOFs`、`SurfaceVel`、`SurfaceAngularVel`、待积分的 `Force`/`Torque`、`AllowSleep`、`Bullet`、私有休眠计时器、重力缩放标记、残余穿透深度、上一帧插值姿态及体素静置状态）、按子碰撞体索引排序的多点（最多 4 点，含特征 ID 与局部坐标偏移）热启动接触冲量缓存、活跃接触/触发器对集合、上一帧接触与关节断裂事件（含复合子形状索引、接触冲量与静态碰撞体接触）、忽略碰撞的刚体对与刚体-静态碰撞体对、全部 11 种内置 `Joint3D` 类型（`DistanceJoint`、`BallJoint`、`HingeJoint`、`SliderJoint`、`FixedJoint`、`SwingTwistJoint`、`SixDOFJoint`、`GearJoint`、`RackAndPinionJoint`、`PulleyJoint`、`PathJoint`，含展开角度/路径状态、驱动与软弹性限位状态以及最近反作用冲量），以及 `TriMeshCollider`（含 `SurfaceVel`、`SurfaceAngularVel`、`TriangleMaterials` 与用于 `UpdateVertices` 的索引顶点拓扑）、`HeightfieldCollider`（含 `CellMaterials`）和 `VoxelGrid` 碰撞体绑定。
- **纯文本 JSON 序列化**：`WorldSnapshot` 支持直接使用 `encoding/json` 序列化与反序列化（不使用 `encoding/gob` 或自定义二进制布局）。
- **原地保留指针、材质与回调**：`Restore` 尽可能按 `ID` 原地更新现有的 `*Body`、`Joint3D` 和碰撞体实例，确定性地重建宽相树，并在回滚期间保持游戏实体指针、`Body.UserData`（不写入快照也不参与 `Checksum()`，新分配刚体上为 `nil`）、数值仍与快照一致的共享 `*PhysicsMaterial` 指针（恢复到新 `World` 时同样保持共享材质的共享关系，且不会改写数值已偏离的调用方材质）以及世界回调（`OnContact`、`OnTrigger`、`OnJointBreak`、`ShouldCollide`、`PreSolve`）有效。
- **跨架构确定性**：所有步进 3D 积分、宽相、窄相碰撞（GJK/EPA/SAT、OBB、网格/高度场、体素）、顺序冲量求解器、关节、区域以及 `vehicle3d` 悬架/轮胎路径都避免了 arm64 FMA 收缩及含 FMA 的标准库超越函数，确保在 amd64 与 arm64 上产生比特完全一致的轨迹和 `Checksum()` 值。

```go
snap := world.Save()
hash := world.Checksum()

// 序列化为纯文本 JSON（或存入 netplay.SimState 回滚缓冲）：
raw, _ := json.Marshal(snap)

var restored physics3d.WorldSnapshot
_ = json.Unmarshal(raw, &restored)
if err := world.Restore(restored); err != nil {
	return err
}
_ = hash
```

## 在场景文件中编写物理

3D 物理刚体、碰撞体、触发器、关节与布娃娃可以直接在 `*.scene.yaml` 场景文件中使用 [`sceneformat`](editor.md#内置物理组件817) 内置的 `body3d`、`collider3d`、`trigger3d`、`joint3d`、`collisionIgnore3d`、`ragdoll3d` 和 `ragdollBone3d` 组件编写，并复用 [`game.yaml`](project.md) `physics:` 小节中定义的 3D 重力、求解器迭代次数和具名碰撞层。`trigger3d` 还可以定义区域体积，包含 `areaPriority`、重力覆盖字段（`gravityMode`、`gravityX/Y/Z`，或带有 `gravityPointX/Y/Z`、`gravityStrength`、`gravityFalloff` 与 `gravityUnitDistance` 的 `pointGravity`）、线性/角阻尼覆盖，以及流体密度、阻力和速度字段。点重力坐标以触发器局部空间给出，并在构建场景时转换到世界空间；`gravityUnitDistance` 会乘以触发器各轴缩放绝对值中的最大值。`body3d` 支持 `static`、`dynamic`、`kinematic` 与 `trigger` 类型、`vx`/`vy`/`vz` 与 `angVx`/`angVy`/`angVz`、`bullet`、`allowSleep`、逐轴自由度锁定（`lockLinearX`/`Y`/`Z`、`lockAngularX`/`Y`/`Z`）、传送带表面速度（`surfaceVelX`/`Y`/`Z`、`surfaceAngVx`/`Y`/`Z`）、`layer`/`mask`、`physicsMaterial` / `material` 路径，动态刚体还可以用局部 `centerOfMass`（随对象缩放）和主惯性矩 `inertia`（可选 `inertiaRotation`）取代按碰撞体均匀密度推导的数值（三者都为 `[0, 0, 0]` 时保留推导值）；`collider3d` 支持 `box`、`sphere`、`capsule`、`cylinder`、`taperedCapsule` 与 `taperedCylinder`（`radius` 为底端半径，`topRadius` 为顶端半径）、`cone`、基于对象模型或基础网格的 `convex` 与静态 `trimesh`，以及基于 `*.terrain.yaml` 的静态 `heightfield`，并支持局部偏移（`offsetX`/`offsetY`/`offsetZ`）与旋转（`rotX`/`rotY`/`rotZ`）。`joint3d` 通过对象 ID `bodyA`（留空表示关节对象自身）和 `bodyB`（自动解析 `door_1/door` 等实例化前缀 ID）连接两个非触发器 3D 刚体（至少一个为动态刚体）。`bodyB` 留空时，动态的 `bodyA` 在关节坐标系处锚定到世界；`bodyB` 指向只有静态 `trimesh` 或 `heightfield` 碰撞体的对象时同样锚定到世界，并且除非 `collideConnected` 为 true，`bodyA` 不再与该碰撞体碰撞；`gear`、`rackAndPinion`、`pulley` 和 `path` 仍需要 `bodyB` 刚体。关节支持 `hinge`、`ball`、`slider`、`fixed`、`distance`、`swingTwist`、`sixDof`、`gear`、`rackAndPinion`、`pulley` 与 `path` 共 11 种类型，并提供局部锚点 `anchorX`/`anchorY`/`anchorZ`、归一化轴向 `axisX`/`axisY`/`axisZ`（`hinge`、`swingTwist`、`gear` 与 `rackAndPinion` 小齿轮默认 `+Y`，`slider` 默认 `+X`）、`axisB` 与 `ratio`、`limits`/`min`/`max`、可选软/弹性限位（`limitRestitution`/`limitStiffness`/`limitDamping`）、`minDistance`/`maxDistance`/`stiffness`/`damping`、滑轮锚点与绳长（`anchorB`、`pulleyAnchorA`、`pulleyAnchorB`、`minLength`、`maxLength`）、路径控制点与朝向（`pathPoints`、`pathClosed`、`pathRotation`、`localForward`、`localUp`）、`motorTargetVel`/`motorTargetVelVec`/`motorMax`、`driveTarget`/`driveTargetRot`/`driveStiffness`/`driveDamping`/`driveMax`、摆动扭转限位（`swingMin1`、`swingMax1`、`swingMin2`、`swingMax2`、`minTwist`、`maxTwist`）及可选的局部摆动平面轴 `planeX`/`planeY`/`planeZ`（`swingMin1`/`swingMax1` 限制绕该轴的转动，会与扭转轴正交化，省略或全为 0 时由扭转轴推导）、`sixDof` 的三元素 `linear`/`angular` 轴列表以及 `breakForce`、`breakTorque` 与 `collideConnected`。`collisionIgnore3d` 关闭 `bodyA`（留空表示对象自身）与 `bodyB`（必填，实例化 ID 的解析方式与 `joint3d` 相同）所指两个 3D 刚体之间的碰撞与触发检测，两者仍与其他一切碰撞，适用于静止时相互接触的布娃娃肢体等情形；每一对使用一个单独的对象，引用未知刚体时构建失败。`sceneformat.BuildPhysics(built, gameProject.PhysicsSettings(), lib)` 会按文档顺序确定性地填充 `physics3d.World`（`Bodies3D`、`TriMeshes3D`、`Heightfields3D`、`Joints3D`）、解析具名 `layer`/`mask` 列表、应用 `*.physics.yaml` 文件，在运行时移除或重新添加关联对象时自动移除并重建关节与忽略碰撞的刚体对，在关节断裂时将其移出 `Joints3D`，仅对仍存活的关节对象发出 `break` 信号（对象已移除时安全丢弃该信号），同时在运行时和编辑器运行模式中将刚体位姿同步回 `BuiltScene`。在编辑器 3D 视口中，可切换到 `Gizmo3DCollider`（快捷键 `shift+c`）通过尺寸手柄以单个撤销步骤调整碰撞体大小，或点击 **Fit to Model Bounds**（`Editor.FitCollider3DToBounds`）将碰撞体贴合到模型包围盒。

带 `body3d` 而没有 `collider3d` 的对象，若其 glTF 模型含有碰撞节点（`modelNode` 选中的那些节点，并随对象缩放），就由这些节点得到形状，而不是默认的单位盒体：盒体、球体、胶囊体与凸包节点合成一个形状，多个时为复合形状，因此被分解成多个 `-convcolonly` 凸包的凹形道具会作为一个刚体下落与碰撞。三角网格节点在 `static` 刚体上保持为静态 `TriMeshCollider`，在其他类型上转为凸包。节点的 `extras.collider.friction`、`restitution` 与 `surface` 只作用于刚体中该节点对应的部分，节点未设置的值取刚体的 `friction` 与 `restitution`（或其 `physicsMaterial`），因此箱子会滑过关卡的冰面节点，并停在碎石节点上。蒙皮关节下的碰撞节点不计入该形状，`scenemodel.BuildPhysics` 把它们做成跟随动画关节的命中盒（[逐骨骼命中盒](3d-models-blender.md#碰撞节点-colonly-与-extrascollider)），对象带 `collider3d` 时也是如此。设置 `body3d.modelColliders: false` 可保留盒体且不生成命中盒。模型通过 resolver 加载；resolver 不能加载模型时保留盒体。`convex` 碰撞体、触发器或复合形状条目设置 `decompose: true` 后，会成为由 `DecomposeMesh` 得到的多个凸包组成的复合形状，可用 `maxHulls`、`concavity` 与 `resolution` 调节。若要手写复合形状，在 `collider3d.shapes` 下列出盒体、球体、胶囊体、圆柱体、锥形胶囊体、圆台、圆锥与凸包形状，各自带尺寸、偏移、旋转与 `isTrigger`；此时 `collider3d` 自身的偏移与旋转放置整个列表，凸包条目的 `node` 只对对象模型中的该 glTF 节点求凸包：

```yaml
collider3d:
  version: 1
  shapes:
    - {shape: convex, node: Cup-left-convcolonly}
    - {shape: convex, node: Cup-right-convcolonly}
    - {shape: box, width: 2, height: 0.2, depth: 1, offsetY: 0.1}
```

在 3D 渲染路径（[`scenemodel`](scenemodel.md#3d-物理)）上，可直接对 `*scenemodel.Built` 调用 `scenemodel.BuildPhysics(built, gameProject.PhysicsSettings(), resolver)`，无需构建 2D 的 `BuiltScene`。它会一次性构建所有 `body3d`、`collider3d`、`trigger3d` 与 `joint3d` 组件以及每个 `Built.CSGColliders` 网格（保留其碰撞图层与掩码）和地形 `heightfield` 碰撞体，每次 `Step(dt)` 都将动态与运动学刚体的位姿同步写回 `Built.Objects[id].Local` 与 `ObjectDoc`（`scenemodel.Renderer` 无需重建即可直接绘制新位姿），在每个固定步进前调用 `BeforeStep(t)` 使动画驱动的运动学节点能够确定性地推动动态刚体，并提供基于 `World.Save` / `World.Restore` 检查点的 `SeekTo(t)`，使任意帧序定位都得到比特完全一致的变换。

### 布娃娃组件（`ragdoll3d` 与 `ragdollBone3d`）

在 3D 场景对象层级的根骨骼上添加 `ragdoll3d`，即可通过 `sceneformat.BuildRagdollSkeleton` 将根对象与所有未排除的后代对象（按文档深度优先顺序）映射为 `[]physics3d.SkeletonJoint`，并在[`ragdoll` 过场动画轨道](cutscene.md#3d-布娃娃轨道)中驱动模拟：

| 组件 / 字段 | 默认值 | 映射到 `physics3d.SkeletonJoint` / `Ragdoll` |
|---|---|---|
| `ragdoll3d.mode` | `"dynamic"` | 初始 `RagdollMode`：`"kinematic"`、`"dynamic"`、`"blended"` 或 `"active"`（由 `RagdollSkeleton.Spawn` 应用）。 |
| `ragdoll3d.mass` | `60` | 总质量（kg），按各骨骼 `Length` 比例分摊（扣除显式设置了 `ragdollBone3d.mass` 的骨骼后按比例分配剩余质量）。 |
| `ragdoll3d.radius` | `0.08` | 默认 `SkeletonJoint.Radius`（米）。 |
| `ragdoll3d.swingLimit` | `0` | 默认 `SkeletonJoint.SwingLimit`（弧度；`0` 或省略表示不限制）。 |
| `ragdoll3d.twistLimit` | `0` | 默认 `SkeletonJoint.TwistLimit`（弧度；`0` 或省略表示不限制）。 |
| `ragdoll3d.driveStiffness`、`driveDamping`、`driveMaxTorque` | `0` | 主动布娃娃默认的角向 PD 弹簧刚度（N·m/rad）、阻尼（N·m·s/rad）与最大力矩（N·m；`0` 使用 `physics3d` 默认值或不限力矩）。 |
| `ragdoll3d.layer`、`ragdoll3d.mask` | `""` / `[]` | 按 `game.yaml` 中的 `physics.layers` 解析，并写入每根骨骼刚体的 `Layer` 和 `Mask`。 |
| `ragdollBone3d.mode` | `"inherit"` | 单根骨骼的模拟模式覆写（`"inherit"`、`"kinematic"`、`"dynamic"`、`"blended"` 或 `"active"`），由 `RagdollSkeleton.Spawn` 应用。 |
| `ragdollBone3d.group` | `""` | 局部模拟分组名（须满足 `sceneformat.ValidGroupName`），写入 `SkeletonJoint.Group` 供 `Ragdoll.SetGroupMode` 批量切换。 |
| `ragdollBone3d.radius`、`length`、`mass` | `0` | 单根骨骼的 `Radius`、`Length` 与 `Mass` 覆写。未设置或为 `0` 时，`Length` 默认为到第一个未排除子骨骼的距离，叶节点骨骼使用 `0.25`。 |
| `ragdollBone3d.swingLimit`、`twistLimit` | 继承根组件 | 单根骨骼的 `SwingLimit` 与 `TwistLimit` 覆写（显式设为 `0` 可将根组件的限制覆盖为不限制）。 |
| `ragdollBone3d.hingeAxis` | `[0, 0, 0]` | 非零 `[x, y, z]` 写入 `SkeletonJoint.HingeAxis`，使该关节使用 `HingeJoint` 而非 `SwingTwistJoint`。 |
| `ragdollBone3d.driveStiffness`、`driveDamping`、`driveMaxTorque` | `0` | 单根骨骼的主动布娃娃驱动参数覆写（`0` 继承 `ragdoll3d`）。 |
| `ragdollBone3d.exclude` | `false` | 在后代对象上设为 `true` 时，将该对象及其整个子树从骨骼中排除（例如手持道具）。 |

父索引取自场景对象树（根骨骼 `Parent: -1`），`LocalPos`/`LocalRot` 取自各骨骼的相对变换（遵循均匀缩放）。每个被包含的骨骼都必须三轴等比缩放；`game check` 与 `sceneformat.ParseWith` 会按文件、行号与列号报告未知碰撞层名、非均匀骨骼缩放，以及位于 `ragdoll3d` 层级之外的 `ragdollBone3d`。
