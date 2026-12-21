---
title: world3d
description: 地形、网格地图、植被和 CSG 实体。
group: 3D 与实时渲染
order: 99
---

`game/world3d` 基于 [math3d](math3d.md) 提供 3D 世界构建原语：高度图地形、模块化 3D 网格 `GridMap`、带视锥与距离裁剪的程序化植被散布，以及浮点原点重置与大世界区块流式加载。[pathfind3d](pathfind3d.md) 在它的区块坐标上构建 3D 导航网格与导航智能体。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/world3d"
```

## 高度图地形（`Heightmap`）

通过 `LoadHeightmapGray` 或 `DecodeHeightmapPNG` 加载 16 位（或 8 位）灰度 PNG 高度图（或用 `NewHeightmap` 创建平地），即可双线性采样高度与法线、按格挖空洞穴/隧道开口（`SetHole`、`IsHole`、`HasHoles`、`SetHoleMask`、`HoleMask`、`ClearHoles`、`ApplyHoleMaskImage`、`EncodeHeightmapHolesPNG`）、对地形三角形做射线检测、分块生成 `TerrainMesh` 网格，并通过 `ToGray16` / `EncodePNG` / `EncodeHeightmapPNG` 无损写回 16 位灰度 PNG（避免 8 位斜坡阶梯带状伪影）。`hm.Collider()` 可直接桥接出对角线与空洞掩码完全一致的 `physics3d.HeightfieldCollider`，`hm.SyncColliderRegion(hf, c0, r0, c1, r1)` 则可原地同步局部高度、空洞、包围盒并唤醒休眠刚体：

```go
hm := world3d.LoadHeightmapGray(grayImg, 2.0, 40.0)

y, ok := hm.HeightAt(player.X, player.Z)
normal := hm.NormalAt(player.X, player.Z)
hit, hitOK := hm.Raycast(ray, 500)

// 生成 32x32 网格区块供 GPU 上传：
chunkMesh := hm.BuildMesh(0, 0, 32, 32)
// 或直接桥接为 physics3d.HeightfieldCollider：
hfCollider := hm.Collider()
_, _, _, _, _, _ = y, ok, normal, hit, chunkMesh, hfCollider
_ = hitOK
```

## 地形多级细节（`TerrainLOD`）

大型地形若全部按满分辨率构建，远景会消耗数千万个三角形。`TerrainLOD` 将 `Heightmap` 划分为固定大小的区块（默认 64×64 格），依据相机到区块 AABB 的距离及迟滞（hysteresis）为每个区块选择 2 的幂顶点步长（`1, 2, 4, ...`），支持通过全局 [quality](quality.md) 画质预设（`TerrainLODBiasFor`）施加偏移，用区块 AABB 执行视锥裁剪，并为可见区块缓存无缝缝合的 `TerrainMesh` 网格：

```go
terrain := world3d.NewTerrainLOD(hm, world3d.TerrainLODConfig{
	ChunkCells: 64,
	Hysteresis: 0.10, // 各 LOD 距离阈值周围 10% 迟滞死区
	LODBias:    world3d.TerrainLODBiasFor(sel.Level()),
})

// 每帧更新（若使用 FloatingOrigin，可改用 UpdateWithOrigin）：
visibleChunks := terrain.Update(camPos, &frustum)
for _, ch := range visibleChunks {
	if ch.Changed {
		uploadChunkMesh(ch.Coord, ch.Mesh, ch.Revision)
	}
	drawTerrainChunk(ch.Coord, ch.Transform)
}
```

- **无缝接缝与地形空洞**：当区块的北、南、西、东任一相邻区块处于更粗糙的 LOD 时，`BuildMeshLOD` 会重新三角化该边界条带并直接连接到邻块的粗顶点，在任意 LOD 组合下（包括高度图边缘的非满尺寸区块以及包含或紧邻空洞格的区块）同时消除高度裂缝与 T 型接缝。
- **画质预设偏移**：玩家切换画质档位时可调用 `terrain.SetQualityLevel(level)`（或 `terrain.SetLODBias(bias)`）。`TerrainLODBiasFor` 为 `quality.Low` 返回 `+1.0`、`quality.Medium` 返回 `+0.5`、`quality.High` 返回 `0.0`，并按 `2^(-bias)` 缩放各层距离阈值。
- **浮点原点与流式加载**：设置 `WorldOrigin` 并调用 `UpdateWithOrigin(camLocal, &frustumLocal, origin)` 后，LOD 距离始终在 `float64` 世界空间计算，浮点原点重置不会触发 LOD 抖动或网格重建，而返回的 `Bounds` 与 `Transform` 会自动跟踪局部渲染空间。开启 `StreamManaged: true` 并将 `SetChunkActive` 接入 `ChunkStreamerConfig.OnLoad` / `OnUnload`（配合 `ChunkSize: terrain.ChunkWorldSize()`）即可按需流式启用区块。
- **直接构建网格**：`hm.BuildMeshLOD(col, row, cols, rows, lod, neighbors)` 与 `hm.ChunkBounds(col, row, cols, rows)` 均为只读操作，可在后台流式工作协程中并发调用。
- **通过场景文件渲染**：若不想手写区块绘制循环，可在 `version: 4` 场景对象上设置 `terrain: worlds/island.terrain.yaml` 并交由 [`scenemodel.Build` 与 `scenemodel.Renderer`](scene3d.md#地形对象) 构建与绘制；渲染器会自动驱动 `TerrainLOD`、`render3d.GPUTerrainMaterial` 与 `FoliageField` 实例化，并支持编辑期局部区块、权重图、空洞及关联物理碰撞体的原地实时刷新（`Terrain.SetHole`、`Terrain.InvalidateWorldRect`、`Terrain.SetSplatMaps`）。

## 地形材质层与混合权重图（`TerrainSplatMap`、`TerrainDoc`）

使用 1 到 2 张 RGBA 权重图（splat map）在高度图上混合最多 8 层 PBR 材质（第 0 张图的 R、G、B、A 通道对应第 0..3 层，第 1 张图对应第 4..7 层），在带版本的 YAML 地形定义文件（`*.terrain.yaml`）中声明各层参数，通过 `Heightmap.LayerAt(x, z)` 在玩法逻辑中查询脚下地表，并配合 [render3d](render3d.md) 的 `TerrainMaterial` / `GPUTerrainMaterial` 进行光照与阴影渲染：

```go
doc, err := world3d.ParseTerrain(yamlBytes) // 严格校验的第 1 版 YAML（EncodeTerrain 输出规范格式）
if err != nil {
	return err
}

splat, err := world3d.LoadTerrainSplatMap(doc.LayerInfos(), splatImg0) // 5..8 层时传入 splatImg0, splatImg1
if err != nil {
	return err
}
splat.HeightBlendContrast = doc.HeightBlendContrast
hm.Splat = splat

// 面向脚步声、粒子与摩擦力的零分配玩法查询：
sample, inBounds := hm.LayerAt(player.X, player.Z)
playFootstep(sample.Name, sample.Dominant, sample.Weight(sample.Dominant))
_ = inBounds
```

- **双线性采样与边界钳制**：`TerrainSplatMap.SampleUV` 与 `Heightmap.LayerAt` 采用与 GPU 线性边缘钳制采样一致的纹素中心双线性插值；坐标超出高度图范围时，`Heightmap.LayerAt` 返回 `ok = false` 以及钳制到边缘的采样结果。
- **基于高度图的锐利混合**：为各层附加灰度高度图（`LoadTerrainHeightLayer`）并将 `HeightBlendContrast` 设为 `(0, 1]` 后，可通过与 `render3d` 地形着色器完全一致的代数公式 `BlendTerrainWeights` 锐化层间过渡（如岩石从泥土中突出）。
- **纯文本定义**：`ParseTerrain` / `EncodeTerrain` 读写第 1 版 YAML（`https://nsgo.games/schemas/terrain.v1.json`），声明 `size`（`[cols, rows]`）、`heightmap`（16 位灰度 PNG）、可选 `holeMap`（灰度 PNG 空洞掩码，像素亮度 > 127 标记空洞格，尺寸须为 `(cols-1)x(rows-1)` 或 `cols x rows`）、`cellSize`、`heightScale`、`origin`、`chunkSize`（每个 LOD 区块边长的格数，默认 `64`）、打包 RGBA `splatMaps` 或逐层灰度 `weightMap` PNG（`PackLayerWeightMaps`、`LoadTerrainSplatMapFromWeights`）、`heightBlendContrast`、`triplanar`、`macro`（远距宏观 UV 混合与可选宏观反照率/法线变化贴图）、1–8 个 `layers`（支持可选 `material` 材质资源路径、`weightMap`、`uvScale`、`stochastic`、`stochasticScale`、`macroUVScale`、PBR 贴图与参数和 `heightBias`），以及可选内嵌的 `foliage` 植被散布层与灰度 `densityMap` PNG（`DensityMap.EncodePNG`、`Heightmap.FoliageDensityAt`、`TerrainDoc.ScatterFoliage`）。未知字段、重名层、不安全的 `holeMap` 路径或超限尺寸图像、混用 `splatMaps` 与逐层 `weightMap`、尺寸不匹配及权重图数量不足均会返回 `*loaderr.Error`。调用 `doc.BuildHeightmap(imgs)` / `doc.BuildLOD(hm)`（或 `world3d.LoadTerrainFS(fsys, path)`）可直接从 YAML 构建运行时 `*Heightmap`、关联的 `*TerrainSplatMap`、植被密度图与 `*TerrainLOD`。`game check` 会检查所有 `*.terrain.yaml` 文件及其引用的高度图、权重图、材质资源、各层贴图以及植被网格和密度图。
- **程序化自动权重图（`GenerateAutoSplatMap`）**：根据世界海拔、坡度角、罗盘坡向、离散拉普拉斯曲率（正值为凸脊、负值为凹谷）以及带种子的 2D 分形值噪声组合 `[]AutoSplatRule`，直接从 `*Heightmap` 确定性生成每纹素权重和严格为 `1.0` 的 1–8 层 `*TerrainSplatMap`。
- **样条道路/河流/小径压印（`StampSpline`）**：沿任意 `math3d.Curve3D` 按平滑 C1 路肩衰减平整或切削 `Heightmap.Heights`（支持 `SplineHeightConform`、`SplineHeightCutOnly`、`SplineHeightFillOnly` 与 `SplineHeightNone`），在 `*TerrainSplatMap` 上绘制目标材质层并保持权重归一化，沿通道清除关联的 `Heightmap.FoliageDensity` 植被密度图，并返回可直接传给 `Terrain.InvalidateWorldRect` 的紧凑脏区域 `TerrainWorldRect`。

## 模块化 3D `GridMap`

在整数格点 `GridCoord{X, Y, Z}` 上摆放可复用的 3D 网格瓦片，支持 24 种立方体正交旋转及其 24 种镜像（朝向 24 到 47 先取反瓦片局部 X 再旋转；`GridOrientationMat4`、`RotateGridOrientation`、`MirrorGridOrientation`、`FindGridOrientation`）、碰撞盒提取、按区块裁剪的射线检测（沿射线对区块排序，再逐个测试区块中被占用的格子）、格子遍历（`EachCell`）、按 ID 排序的网格库枚举（`MeshLibrary.Items`）以及带视锥裁剪的实例化合批。`LoadMeshLibraryFromGLTF` 同时支持读取 `.gltf` JSON 和二进制 `.glb` 网格库。每个顶层节点成为一个以其名字命名的瓦片，其子节点按各自的节点变换合并为 `MeshTileDef.Parts`；顶层节点的旋转和缩放会生效，平移只用于在制作文件中排布素材，不会生效。`BuildInstances` 为每个部件输出一个实例，镜像实例的行列式为负，渲染器据此翻转绕序：

```go
lib, err := world3d.LoadMeshLibraryFromGLTF(gltfBytes) // 或使用 world3d.NewMeshLibrary()
if err != nil {
	return err
}
grid := world3d.NewGridMap(math3d.Vec3{X: 2, Y: 2, Z: 2}, lib)
floorDef, _ := lib.ByName("stone_floor")
grid.FillBox(world3d.GridCoord{X: 0, Y: 0, Z: 0}, world3d.GridCoord{X: 15, Y: 0, Z: 15}, floorDef.ID, 0)

batches = grid.BuildInstances(&frustum, batches[:0])
colliders := grid.CollisionBoxesIn(playerAABB)
hit, ok := grid.Raycast(ray, 100)
_, _, _, _ = batches, colliders, hit, ok
```

如需将 `GridMap` 中各瓦片的 `ColliderBoxes` 加入 [`physics3d.World`](physics3d.md)，调用 `grid.AddCollidersToWorld(world, opts)`（或 `grid.BuildStaticBodies(opts)` / `grid.MergedColliderBoxes()`）。该方法会通过 `physics3d.MergeBoxes` 按 X → Z → Y 顺序贪心合并相邻对齐的格子碰撞盒，在不改变碰撞结果的前提下大幅减少静态刚体数量并消除格子间内部接缝（如需逐格生成独立刚体，可设置 `GridColliderOptions{DisableMerge: true}`）。

网格地图也可以用第 1 版 YAML 编写和保存（`*.gridmap.yaml`，Schema 为 `https://nsgo.games/schemas/gridmap.v1.json`），声明 `origin`、`cellSize`、`meshLibrary`、互不重叠的填充盒游程（`boxes`）和单个格子（`cells`），均按规范的 `(y, z, x)` 顺序写出：

```go
grid, doc, err := world3d.LoadGridMapFS(projectFS, "levels/dungeon.gridmap.yaml")
if err != nil {
	return err
}
exported, err := grid.ToDoc(doc.Name, doc.MeshLibrary)
if err != nil {
	return err
}
yamlBytes, err := world3d.EncodeGridMap(exported) // 输出确定，ParseGridMap 拒绝未知字段
_, _ = exported, yamlBytes
```

`game check` 会检查所有 `*.gridmap.yaml` 文件（以及场景对象上的 `gridMap` 引用），确认其 `meshLibrary` 存在且可加载（`.gltf` 或 `.glb`），并校验 `boxes[*].tile` 与 `cells[*].tile` 中的每个瓦片名称都在该网格库中存在。场景对象还可以通过 `gridMap` 引用 `.gridmap.yaml` 文件，在 [scenemodel](scenemodel.md) 中自动实例化并在 [3D 编辑器](editor.md#3d-gridmap-绘制899) 中交互式绘制。

## 程序化植被与视锥裁剪（`FoliageField`）

按坡度、海拔和可选的 `DensityMap` 在 `Heightmap` 上确定性散布草丛、岩石或树木，并按 `QualityProfile` 收集视锥与距离裁剪后的可见实例：

```go
field := world3d.Scatter(hm, world3d.FoliageLayer{
	Name:            "grass",
	MeshID:          grassMeshID,
	MaterialID:      grassMatID,
	Density:         1.5,
	MinScale:        0.8,
	MaxScale:        1.3,
	AlignToNormal:   0.6,
	MaxSlopeDeg:     new(float32(35)),
	BaseMaxDistance: 80,
	Seed:            42,
}, hm.Bounds())

quality := world3d.DefaultQualityProfile(world3d.QualityHigh)
visible = field.CollectVisible(camPos, frustum, quality, visible[:0])
```

植被层也可以用第 1 版 YAML 定义（`*.foliage.yaml`，Schema 为 `https://nsgo.games/schemas/foliage.v1.json`），声明每层的 `mesh`、可选的 `material` 与 `densityMap`、`density`（每平方米候选实例数）或 `spacing`（平均世界间距，等价于 `density = 1 / spacing²`，二者择一）、缩放范围（`minScale`、`maxScale`）、`alignToNormal`、坡度范围（`minSlopeDeg`、`maxSlopeDeg`）、海拔范围（`minHeight`、`maxHeight`）、`baseMaxDistance`、`boundingRadius`、`seed`，以及可选的 `wind`（`direction`、`speed`、`strength`、`gustFrequency`、`gustScale`、`gustStrength`、`heightExponent`、`maxHeight`）、`interactiveBend`（`radius`、`stiffness`、`strength`）和 `castShadows`（默认 `true`）。省略的坡度或海拔上下限表示该端不受限，显式写 `0` 则是真实边界，因此 `maxHeight: 0` 只保留海平面及以下的地面，`maxSlopeDeg: 0` 只保留平地；`FoliageLayer` 用 `*float32` 保存这些限制，含义相同：

```go
foliageDoc, err := world3d.LoadFoliageFS(projectFS, "terrain/meadow.foliage.yaml")
if err != nil {
	return err
}
fields, err := foliageDoc.ScatterAll(hm, hm.Bounds(), world3d.FoliageBuildOptions{
	ResolveMesh:     resolveMeshID,
	ResolveMaterial: resolveMaterialID,
	FS:              projectFS,
})
```

`ParseFoliage` 会拒绝未知字段和矛盾配置（如同时设置 `density` 和 `spacing`），`EncodeFoliage` 输出确定性的规范 YAML，`game check` 会检查所有 `*.foliage.yaml` 文件及其引用的地形、网格、材质和密度图。

`world3d.QualityLevelFor(level)` 把全局 [quality](quality.md) 档位映射到同名的植被档位，因此 `DefaultQualityProfile(QualityLevelFor(sel.Level()))` 会跟随玩家的画质预设。`QualityUltra` 仍需显式选择，高于所有预设。

返回的每个 `FoliageInstance` 包含世界变换 `Transform`、`[0, 1]` 范围的平滑远距淡出系数 `Fade`，以及由世界 XZ 坐标确定的 `[0, 2π)` 风相位偏移 `Phase`。将 `FoliageLayer.BoundingRadius` 设为缩放为 1 时、以网格轴心为球心并包住整个网格的球半径后，裁剪与可视距离都使用每个实例缩放后的包围球，并从球面最近点开始计算，因此大树只要有一部分在范围内就会保留。未设置时，裁剪假定网格半径为 1，距离从轴心开始计算。

`Heightmap.Raycast` 只遍历射线经过的格子，不会扫描整个高度网格。

## 浮点原点与区块流式加载

使用 `FloatingOrigin`（基于 `float64` 的 `WorldPos64`）消除远离原点时的 `float32` 抖动，并用 `ChunkStreamer[T]` 在后台异步加载和卸载周边区块：

```go
origin := world3d.NewFloatingOrigin(512) // 玩家偏离局部原点超过 512 米时触发重置
streamer := world3d.NewChunkStreamer(world3d.ChunkStreamerConfig[*ChunkData]{
	ChunkSize:               64,
	LoadRadius:              3,
	UnloadRadius:            5,
	MaxIntegrationsPerFrame: 2,
	Workers:                 2,
	Loader:                  loadChunkAsync,
	OnLoad:                  attachChunk,
	OnUnload:                releaseChunk,
})
defer streamer.Close()

// 每帧更新：
if rebased, shift := origin.Update(playerLocalPos); rebased {
	rebaseSceneObjects(shift) // 用 world3d.RebaseMat4(m, shift) 平移矩阵
	playerLocalPos = playerLocalPos.Add(shift) // 玩家与其他物体一起平移
}
streamer.Update(origin.LocalToWorld(playerLocalPos))
```

需要围绕多个焦点（例如玩家与传送目的地）流式加载时，可调用 `ChunkStreamer.UpdateSources([]world3d.ChunkSource{{Pos: playerPos, Priority: 10}, {Pos: portalPos, Priority: 5, RadiusScale: 0.5}})`（或带单帧读取上限的 `UpdateSourcesWithBudget` 与可选 `Filter` 过滤函数）。区块按确定性顺序（来源优先级、到最近来源的距离、区块坐标）加载，只要处于任一来源的 `UnloadRadius` 内就会保持驻留。`sceneformat.Streamer` 会按分区网格复用 `ChunkStreamer`，同时驱动 2D（`plane: xy`）与 3D（`plane: xz`）分区场景流式加载。

要在 `origin.Update` 触发重置时完成跨子系统端到端平移，可将共享的 `*FloatingOrigin` 绑定到 `scenemodel.Renderer`（`SetFloatingOrigin`，渲染器会改用 `TerrainLOD.UpdateWithOrigin` 而不重建缓存地形网格）与 `sceneformat.Streamer`（`StreamerConfig.FloatingOrigin` 或 `SetFloatingOrigin`，在单元提交与卸载重加载期间准确应用原点偏移，且不移动 `SpaceScreen` 屏幕空间 HUD 层）。随后在 `origin.Update` 之后、`streamer.Update` 之前依次调用 `renderer.RebaseOrigin(scene, shift)`（或 `scene.ShiftOrigin(shift)`；`bvh.ShiftOrigin(shift)` 仅用于独立的 `scene3d.BVH` 实例，勿在 `scene.ShiftOrigin` 后再次对 `scene.BVH()` 调用）、`camera.ShiftOrigin(shift)`、`physicsWorld.ShiftOrigin(shift)`（原地平移动态/运动学/静态刚体、点引力区域、世界锚定关节、网格/高度图/体素碰撞体、粗筛包围盒与接触缓存并保持休眠刚体堆叠继续休眠，配合 `CharacterController.ShiftOrigin` 与 `Ragdoll.ShiftOrigin`）以及 `streamer.ShiftOrigin(shift)`（若未先调用 `ShiftOrigin`，`streamer.Update` 也会自动同步已绑定的 `FloatingOrigin`）。局部空间 3D 粒子发射器会随节点自动平移，世界空间粒子发射器（`particles.SpaceWorld`）在原点重置时由调用方自行管理。

## CSG 灰盒建模（`world3d/csg`）

`github.com/nsgo-dev/nsgo-game/pkg/world3d/csg` 提供纯 Go 实现的 `float64` BSP 构造实体几何布尔运算（`OpUnion`、`OpIntersection`、`OpSubtract`），通过 T 型接点修复保证封闭流形输出，保留逐面材质 ID、法线与 UV，并支持生成 `physics3d.TriMeshCollider` 以及确定性 `.glb` 导出（`EncodeGLB`）：

```go
shell, _ := csg.Box(math3d.Vec3{X: 10, Y: 4, Z: 8})
hollow, _ := csg.Box(math3d.Vec3{X: 9.6, Y: 3.8, Z: 7.6})
door, _ := csg.Box(math3d.Vec3{X: 1, Y: 2.2, Z: 1})
door = door.Transform(math3d.Translate(math3d.Vec3{X: 4.8, Y: -0.8, Z: 0}))

room, err := shell.Subtract(hollow)
if err == nil {
	room, err = room.Subtract(door)
}
res := room.ToMesh() // mesh3d.Mesh + 逐三角形 MaterialIDs + res.SubMeshes()
collider := room.Collider() // *physics3d.TriMeshCollider
_, _, _ = err, res, collider
```

内置形状生成器包含 `Box`、`RoundedBox`、`Sphere`、`Cylinder`、`Cone`、`CylinderCone`、`Capsule`、`Torus`、任意网格（`FromMesh` 会在所有布尔运算中保留网格的 `LinearColors`，面被切分处插值，因此只要输入了不透明白色以外的颜色，`ToMesh` 就会返回 `LinearColors`，来自无颜色实体的面为不透明白色）、`Polygon` 挤出（沿 Z 轴的 `PolygonDepth`、绕 Y 轴旋转的 `PolygonSpin` 及其 `SpinDegrees`/`SpinSides`、沿任意 `math3d.Curve3D` 扫掠的 `PolygonPath` 及其 `Interval`、`PathRotationPath`/`PathRotationPathFollow`/`PathRotationPolygon` 与封闭首尾的 `Joined`）、`Tube`（以同样方式沿 `Path` 扫掠由 `Radius` 与 `Segments` 决定的圆形截面，并使用平滑的径向法线），以及 `Text`（把任意 TrueType 或 OpenType 字体的字形轮廓挤出为实体，`DefaultFont` 返回 Go Regular）。

在场景文件中，组合节点设置 `csg: {collision: true, collisionLayer, collisionMask}` 且不设 `shape`，并按顺序组合其 CSG 子对象（`shape: box|sphere|cylinder|cone|capsule|plane|torus|polygon|tube|mesh|text`，或嵌套的组合节点，可各自指定变换和 `material`）：第一个 CSG 子对象作为结果的起点，之后的每个子对象按自身的 `op`（`union`、`intersection` 或 `subtract`，默认 `union`）作用到结果上。因此 `op` 对组合节点的第一个 CSG 子对象、以及不在其他组合节点之内的组合节点都不起作用，`game check` 会按文件和行号报告这两处取值不是 `union` 的 `op`：

```yaml
- id: room
  csg: {collision: true}
  children:
    - {id: walls, csg: {shape: box, size: [10, 4, 8], shell: {thickness: 0.2}}, material: materials/plaster.material.yaml}
    - {id: door, csg: {shape: box, size: [1, 2.2, 1], op: subtract}, x: 4.8, y: -0.7, posZ: 0}
```

`cylinder` 和 `cone` 以 `radius` 作为底面半径，可选的 `topRadius` 指定顶面半径（对应 `CylinderCone`）：`csg: {shape: cylinder, radius: 1, topRadius: 0.5, height: 2}` 是圆台，`csg: {shape: cone, radius: 0, topRadius: 1, height: 2}` 是倒置的圆锥；省略 `topRadius` 时圆柱上下等粗、圆锥收为尖顶，两个半径不能同时为 0。

`box` 可选 `bevel` 与 `bevelSegments`：`bevel` 是 12 条棱和 8 个角的倒圆半径（对应 `RoundedBox`），`bevelSegments` 是每条倒圆棱上的分段数，`csg: {shape: box, size: [1, 1, 1], bevel: 0.15, bevelSegments: 4}` 即圆角立方体。`bevelSegments` 为 0 或省略时取 4，大于 8 时截到 8，使盒子不超出布尔运算的多边形预算；`bevelSegments: 1` 得到 45 度平直倒角（6 个面、12 条倒角带和 8 个角三角形）。`bevel` 必须有限、非负，且小于 `size` 每个分量的一半；为 0 或省略时与原来的直角盒子完全相同。圆角盒子是一个封闭的凸实体，曲面部分使用平滑法线，可作为任意 `op` 的操作数。在其他形状（包括 `plane`）或组合节点上设置 `bevel`、`bevelSegments` 都是错误，`sceneformat.Validate`、`Parse` 和 `game check` 会在该字段处报告。

`tube` 沿其 `path` 所指的 `path3d` 对象扫掠半径为 `radius` 的圆形截面（对应 `csg.Tube`），可用于管道、线缆、绳索或扶手。`segments` 指定一圈的边数（默认 24），`interval`、`rotation` 与 `joined` 的含义与 `mode: path` 的 `polygon` 相同。侧面的每个顶点使用其扫掠坐标系下的径向法线，因此管道呈现平滑的圆形着色而不是棱面；除非设置 `joined`，两端各有一个平面端盖。`radius` 与 `path` 必填，多边形、方块、圆柱和圆环的字段（`points`、`mode`、`depth`、`spinDegrees`、`spinSides`、`size`、`height`、`topRadius`、`tubeRadius`）在 `tube` 上会被拒绝。截面不是圆形时请使用 `mode: path` 的 `polygon`。

```yaml
- id: route
  path3d:
    points:
      - {p: [-2, 0, 0], out: [1, 1.5, 0]}
      - {p: [0, 0.5, -1], in: [-1, 0, 0.5], out: [1, 0, -0.5]}
      - {p: [2, 0, 0], in: [-1, 1.5, 0]}
- id: pipe
  csg: {shape: tube, path: route, radius: 0.15, segments: 24, interval: 0.05}
```

`box`、`sphere`、`cylinder`、`cone` 和 `capsule` 形状可以用 `shell: {thickness, open}` 挖空（代码中对应 `Solid.ConvexShell`），杯子、管道或房间不必再减去一个更小的副本：内部实体是把形状的每个面沿法线向内移动 `thickness` 得到的，因此各处壁厚都是 `thickness`，圆锥或圆台的斜面也一样，内表面使用该形状的材质。`open` 列出要去掉的端面，`top`（+Y）和/或 `bottom`（-Y），只能用于该端半径为正的 box、cylinder 或 cone，不能用于 sphere 或 capsule。挖空后的形状既可以单独使用，也可以放在组合节点中配合任意 `op`，`collision: true` 与 `go tool game bake csg` 都使用挖空后的网格：

```yaml
- id: cup
  csg: {shape: cylinder, radius: 0.5, height: 1, segments: 48, shell: {thickness: 0.05, open: [top]}}
```

`game check` 会按文件和行号报告：`plane`、`torus`、`polygon` 或 `mesh` 上的 `shell` 报在 `csg.shell`；不是有限正数的 `thickness`，或不小于盒子每个尺寸的一半、球体或胶囊体的半径、圆柱的半径与高度的一半（开一端时为整个高度）的 `thickness`，报在 `csg.shell.thickness`；未知或重复的 `open` 项、用在 sphere 或 capsule 上的项、以及开在圆锥尖端的项，报在该项上。圆锥或锥形圆柱的壁厚大到没有内部实体时，要到构建时才能发现，由 `scenemodel.Build` 与 `scenemodel.BakeCSG` 报在 `csg.shell.thickness`。

根 CSG 对象（独立形状或顶层组合节点）支持 `shading: auto|flat|smooth` 和可选的 `smoothAngle`（角度制，范围 `(0, 180]`，默认 `30`，供 `smooth` 使用）。`auto`（默认）保留各内置形状原本的法线，网格、缓存键与烘焙出的 GLB 与省略 `shading` 时完全一致；`flat` 为每个三角形赋予面法线且不共享顶点；`smooth` 按位置焊接顶点，对夹角不超过 `smoothAngle` 度的相邻面法线按面积加权平均，在更锐利的折痕处拆分顶点，同时保留 UV 接缝与逐三角形材质 ID。在组合节点内部的非根 CSG 节点上设置 `shading` 或 `smoothAngle` 会在 `sceneformat.Validate` 与 `game check` 中以字段路径报错。Go 代码中可对 `Solid.ToMesh()` 的结果调用 `Result.Shade(mode, angleDeg)`（`ShadingAuto`、`ShadingFlat`、`ShadingSmooth`）。

设置了 `csg` 的对象只以 CSG 作为几何：CSG 组合节点或形状不能同时设置 `mesh`、`model`、`gridMap` 或 `terrain`，否则场景加载失败，错误指向该对象的 `csg` 字段并写出两者（保留其一，或把另一份几何移到子对象上）。

`scenemodel.Build` 会按文档子树（包括每个 `csg.mesh` 文件的顶点位置、三角形、法线、纹理坐标和 `COLOR_0` 顶点颜色）的 SHA-256 哈希缓存 CSG 结果，避免重复构建未改动的灰盒。`csg.mesh` 文件中带 `TEXCOORD_0` 的三角形图元保留各自的纹理坐标，不带 `TEXCOORD_0` 的图元的各个面按盒式投影取纹理坐标（每个面取其顶点在与法线最接近的坐标轴平面上的位置），使纹理铺满整个面，而不是只采样一个纹素；这些面的纹理坐标与不带 `TEXCOORD_0` 的文件中完全相同。`csg.FromMeshPartialUVs` 对只有部分顶点带纹理坐标的 `mesh3d.Mesh` 做同样的处理。设置 `collision: true` 会在 `Built.CSGColliders` 中生成世界空间 `*physics3d.TriMeshCollider`，按 `Build` 结束时节点的姿态烘焙（节点此后移动过的，可用 `Built.RefreshCSGColliders` 重新烘焙；`Built.AddCSGCollidersToWorld` 会按当前姿态批量注册到物理世界）。放在组合节点之外的 CSG 形状是合法的，会作为独立的根 CSG 对象单独求值（忽略其 `op`），因此单个灰盒方块无需再包一层只有一个子对象的 `union`；`game check`、`sceneformat.Validate` 与 `scenemodel.Build` 对此结论一致。`game check` 会校验 `csg.mesh` 模型路径与 `csg.path` 指向的 `Path3D` 对象；`go tool game bake csg <scene.yaml> <object>` 将组合结果烘焙为 `.glb`（保留材质、`extras.collider` 碰撞元数据，以及设置了 `vertexColors: true` 的材质上由 `csg.mesh` 操作数带入的顶点颜色，写为 `COLOR_0`），并把场景中的 CSG 子树替换为 `model:` 对象。

CSG 根对象（不在组合节点内的组合节点或形状）可以设置 `subdivide: {levels: 1..3}`，用 Loop 细分平滑组合后的网格，于是一个方块减去另一个方块会变成边缘柔和的碗。绘制的网格和烘焙出的 `.glb` 都是细分后的（`.glb` 的 `extras.collider` 仍标在这唯一的网格上），而 `Built.CSGColliders` 中的碰撞体保留未细分的结果。设置了 `subdivide` 的 CSG 子对象会在它的 `subdivide` 字段处被拒绝。

多边形的 `points` 必须构成简单轮廓：至少三个有限点（连续重复的点只算一个），面积不为零，任何边都不与其他边相交或接触，且最多 2048 个点；`mode: spin` 时轮廓绕 Y 轴旋转，因此每个点的 X 都必须 >= 0，且至少有一个点 X > 0。`polygon` 还接受可选的 `holes`（代码中对应 `Polygon.Holes`），即与 `points` 同处 XY 平面的一组内部轮廓，在 `depth`、`spin` 和 `path` 三种模式下都能直接挖空，垫圈、窗框、镂空字母与空心管道无需再手动减去一个副本。每个孔洞都必须是至少包含三个不同有限点、面积不为零的简单轮廓，严格位于 `points` 内部且不与 `points` 或其他孔洞相交或接触，孔洞之间不能嵌套，且 `points` 与所有 `holes` 的总点数不得超过 2048（在 `mode: spin` 下由于孔洞严格位于 `points` 内，X >= 0 自动成立）。孔洞侧壁法线指向孔洞中心，每个孔洞侧壁的 UV 沿自身周长展开；端盖在三角化时直接扣除所有孔洞。`sceneformat.Validate`（以及 `Parse` 与 `game check`）会在 `csg.points`（或 `csg.points.<i>`）、`csg.holes.<h>`（或 `csg.holes.<h>.<i>`），以及在非 `polygon` 形状上设置 `holes` 时的 `csg.holes` 报告违反的规则并附带行号；`csg.ValidatePolygon` 与 `csg.ValidatePolygonHoles` 在代码中应用同一套规则（单点错误 `PolygonPointError.Hole` 在外轮廓上为 `-1`，在孔洞上为孔洞索引）。只有求值时才能发现的 CSG 错误，例如组合失败、`csg.path` 指向的不是 `Path3D`、`csg.mesh` 无法加载，会由 `scenemodel.Build` 与 `scenemodel.BakeCSG` 以 `*sceneformat.FieldError` 返回，其 `Path` 指向出错对象的 `csg` 字段（或其 `op`、`path`、`mesh`、`shell.thickness`），工具可据此定位到行。

```yaml
- id: washer
  csg:
    shape: polygon
    mode: depth
    depth: 0.3
    points: [[-1, -1], [1, -1], [1, 1], [-1, 1]]
    holes:
      - [[-0.4, -0.4], [-0.4, 0.4], [0.4, 0.4], [0.4, -0.4]]
- id: pipeRoute
  path3d:
    points:
      - {p: [0.5, 0, 0]}
      - {p: [2.5, 0, -1], in: [-0.8, 0, 0]}
- id: pipe
  csg:
    shape: polygon
    mode: path
    path: pipeRoute
    points: [[-0.3, -0.3], [0.3, -0.3], [0.3, 0.3], [-0.3, 0.3]]
    holes:
      - [[-0.2, -0.2], [-0.2, 0.2], [0.2, 0.2], [0.2, -0.2]]
```

`shape: text` 把一段文字挤出为立体字，它受光照、投射阴影，设置 `collision: true` 即生成碰撞体，也可以作为减去的形状在铭牌上刻字：

```yaml
- id: plaque
  csg: {}
  children:
    - {id: slab, csg: {shape: box, size: [3, 1, 0.4]}}
    - id: engraving
      posZ: 0.2
      csg: {op: subtract, shape: text, text: "42", fontSize: 0.7, depth: 0.2, align: center}
```

`text` 是要绘制的文字，`\n` 另起一行；`fontSize` 是以世界单位计的字号（em 高度），`depth` 是沿 Z 轴的挤出厚度，以对象为中心；`align` 取 `left`（默认）、`center` 或 `right`，决定每一行相对对象原点的位置，原点位于第一行的基线上；`lineSpacing` 是以世界单位计的行距（基线之间的距离），为 0 时使用字体自身的行高；`segments` 是轮廓上每段曲线被拆成的直线段数（默认 4，最多 16）。`font` 指定项目中的 `.ttf` 或 `.otf` 文件，通过 `scenemodel.BytesResolver`（例如 `scenemodel.Assets`）读取；不设置时使用引擎自带的 Go Regular。字形保留其中的孔洞（O 或 B 的字怀）和字体的字距调整。`sceneformat.Validate` 会在对应字段报告空的 `text`、非正的 `fontSize` 或 `depth`、为负或非有限值的 `lineSpacing`、未知的 `align`，以及不是项目内 `.ttf` 或 `.otf` 相对路径的 `font`；`game check` 还会报告不存在或无法解析的 `font` 文件，并在 `csg.text` 报告字体中没有字形的字符，这些都是 `scenemodel.Build` 会拒绝的情况。修改文字、上述任一字段或字体文件都会重建缓存的网格，字体文件被移动时 `game mv` 会改写 `csg.font`。每个字形各自是一个封闭实体，而 CSG 引擎会把相距小于 0.0001 世界单位的顶点焊接在一起，所以字号很小时可能丢失比这更细的细节：Go Regular 在 `fontSize` 不小于 0.5 时保持封闭。在代码中使用 `csg.Text` 时，`Build` 对无效输入返回 `ErrInvalidInput`（缺少字形时为 `*csg.TextRuneError`），对展平后超过 65,536 个轮廓点的文字返回 `ErrComplexityLimit`。

### 运行时平面切分与 Voronoi 破碎

`csg.SliceMesh` 与 `csg.SliceResult` 可沿任意 `math3d.Plane`（`Normal·p + D = 0`）在 `float64` 精度下将封闭的 `mesh3d.Mesh` 或多材质 `csg.Result` 切分为封闭的 `front` 与 `back` 两半。跨面三角形会插值位置、法线、UV 与线性顶点颜色；切口截面会自动缝合有向边界环、按奇偶嵌套分类外轮廓与孔洞（支持空心或多连通网格）、桥接孔洞并在 `float64` 中耳切三角化，同时赋予平面截面 UV（按 `CapUVScale` 缩放或归一化到 `[0, 1]`）与可配置的 `InteriorMaterialID`。`csg.FractureVoronoi` 与 `csg.FractureVoronoiResult` 将封闭网格按各 Voronoi 单元的垂直平分半空间裁剪为互不重叠的封闭碎片（可配合 `csg.GenerateVoronoiSites` 在 AABB 内按种子确定性生成站位点），返回以体积质心 `Offset` 为局部原点的 `FractureShard`（或通过 `KeepWorldSpace` 保留世界坐标），并附带精确的 `Volume`、`Bounds`、`MaterialIDs` 与 `SiteIndex`。

### SVG 轮廓与形状加载

`csg.LoadSVG`、`csg.LoadSVGBytes`、`csg.LoadSVGFS` 与 `csg.ParseSVGPath` 以纯 Go 解析 `.svg` 矢量图形，输出可直接挤出的二维 `SVGShape` 与 `SVGContour` 轮廓，并附带解析后的 `FillColor`、`FillOpacity`、`FillRule`（`SVGFillNonZero` / `SVGFillEvenOdd`）与 `LinearFillColor()`。加载器完整支持 `<path d="...">` 路径语法（绝对与相对形式的 `M/L/H/V/C/S/Q/T/A/Z`、隐式重复命令、紧凑圆弧标志位以及无空格紧排的小数与科学计数法）、基本图元（直角与圆角 `<rect>`、`<circle>`、`<ellipse>`、`<polygon>`、`<polyline>`）、嵌套 `<g transform="...">` 仿射矩阵组合（`translate`、`scale`、`rotate`、`skewX`、`skewY`、`matrix`，镜像翻转后仍保持正确绕序）、继承的展示属性与内联 `style`、按 `SVGOptions.CurveTolerance` 自适应 de Casteljau 曲线展平（默认将 SVG 的 Y 轴向下翻转为 3D Y 轴向上，可经 `KeepYDown` 保留原方向），以及同时支持 `nonzero` 与 `evenodd` 填充规则的多层外轮廓/孔洞/岛屿嵌套分类。每个 `SVGContour` 与 `SVGShape` 均可直接转换为 `csg.Polygon` 挤出（`.Polygon()`、`.Extrude(depth)`）、平面 XY `mesh3d.Mesh` 三角化（`.ShapeMesh()`），或通过 `csg.ExtrudeSVGShapes` 按形状分配材质 ID 批量挤出。格式错误的 XML、`<!ENTITY>` 实体声明、过深嵌套、非有限坐标以及超出预算的元素或顶点数都会返回 `ErrInvalidInput` 或 `ErrComplexityLimit`。

## 为实例化渲染提供数据

`FoliageField.CollectVisible` 和 `GridMap.BuildInstances` 返回分组变换。将每组数据写入 `render3d.InstanceBuffer`，再为对应的 `GPUMesh` 绘制一次。植被的 `Fade` 可写入实例自定义 `vec4`，材质无需逐对象更新 uniform 就能淡出远处实例。

### 远景八面体替身层级

在 `FoliageLayer` 上配置 `ImpostorEnabled`、`ImpostorStartDistance`、`ImpostorMaxDistance`、`ImpostorCrossFadeWidth` 与 `ImpostorFadeStartRatio`，并调用 `FoliageField.CollectVisibleTiers`，即可在单次零分配分块遍历中将可见植被拆分为近景全三维 `FoliageInstance` 与远景 `FoliageImpostorInstance`。在交叉淡入淡出区间内，全三维实例平滑淡出，同时对应替身实例以 `CrossFadeIn: true` 互补淡入以配合无孔洞 Bayer 抖动过渡（`scenemodel.TerrainFoliage.BakeImpostor` 与 `scenemodel.Renderer` 会为每个植被层以单次实例化绘制渲染远景替身）。

### 手工放置的植被实例

植被层可以包含 `instances`，每项写入 `position: [x, z]`，以及可选的 `yaw` 和 `scale`。`FoliageLayer.ExplicitInstances` 根据地形高度解析这些标志性实例，与程序化种子的散布相互独立，因此调整密度或种子不会移动手工放置的树。`position` 是世界坐标的 X 和 Z，`yaw` 是绕 +Y 的弧度，`scale` 默认为 1；非有限值或负的缩放会导致校验失败。`Scatter` 与 `FoliageField` 的剔除目前不包含这些实例，游戏需要自己绘制 `ExplicitInstances` 的结果。

## 人群速度交接

`NavAgent.DesiredVelocity` 与 `NavAgent.StepWithVelocity` 提供 ORCA 或其他人群求解器所需的确定性交接。`NavAgentGroup.StepWithVelocities` 按稳定的组顺序应用外部选择的速度，并沿用 `Step` 的重规划预算与错峰，同时保留每个智能体的走廊和表面移动逻辑。

## 障碍物瓦片查询

`TiledNavMesh.ObstacleTiles` 返回动态障碍物影响瓦片的稳定副本（按序排列）。人群和走廊系统可在障碍物更新后只将这些瓦片加入队列，无需检查网格内部状态。
