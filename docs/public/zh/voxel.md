---
title: voxel
description: 分块体素世界，包含网格生成、光照和碰撞。
group: 3D 与实时渲染
order: 100
---

`game/voxel` 为沙盒游戏提供分块 3D 体素世界：调色板与位打包压缩的立方体区块、跨区块逐体素天空光、标量方块光与 12 位彩色 RGB 方块光传播（每通道 `0..15`）、直接输出到 [render3d](render3d.md) 缓冲的贪婪网格合并与多级 LOD（2x/4x/8x）远景降采样及边界裙边、带逐体素状态与朝向的非立方体方块模型（半砖、楼梯、交叉植被、分级流体与自定义子体素盒/四边形）、跨区块邻接面剔除与环境光遮蔽（AO）、编辑时的最小脏区块追踪、3D DDA 体素射线拾取、面向 [physics3d](physics3d.md) 刚体与角色的直接实体方块碰撞（以及分轴 AABB 移动滑行角色控制器），以及确定性的带版本号 YAML 存档格式。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/voxel"
```

## 方块定义与注册表

在 `Registry` 中注册方块类型，配置透明性、实体性、用于子网格分组的 `MaterialID`、标量方块自发光 `Emissive` 或彩色 RGB 自发光 `EmissiveRGB`（每通道 `0..15`）、透光衰减 `LightOpacity`（`0..15`），以及几何形状 `Shape`（`ShapeCube`、`ShapeSlab`、`ShapeStair`、`ShapeCross`、`ShapeFluid` 或附带 `ShapeBoxes`/`ShapeQuads` 的 `ShapeCustom`）。方块 ID `0`（`voxel.Air`）保留给空气；未注册的非零 ID 默认按不透明完整立方体（有效透光衰减 `15`）、实体、不发光、`MaterialID: 0` 处理：

```go
reg := voxel.NewRegistry()
stone := reg.MustRegister(voxel.BlockDef{Name: "stone", MaterialID: 0})
grass := reg.MustRegister(voxel.BlockDef{Name: "grass", MaterialID: 1})
glass := reg.MustRegister(voxel.BlockDef{Name: "glass", Transparent: true, MaterialID: 2})
water := reg.MustRegister(voxel.BlockDef{Name: "water", Transparent: true, NonSolid: true, LightOpacity: 2, Shape: voxel.ShapeFluid, MaterialID: 3})
torch := reg.MustRegister(voxel.BlockDef{Name: "torch", Transparent: true, NonSolid: true, Emissive: 14, MaterialID: 4})
ruby := reg.MustRegister(voxel.BlockDef{Name: "ruby_lamp", Transparent: true, NonSolid: true, EmissiveRGB: [3]uint8{15, 2, 2}, MaterialID: 5})
slab := reg.MustRegister(voxel.BlockDef{Name: "stone_slab", Shape: voxel.ShapeSlab, MaterialID: 0})
stair := reg.MustRegister(voxel.BlockDef{Name: "oak_stair", Shape: voxel.ShapeStair, MaterialID: 1})
flower := reg.MustRegister(voxel.BlockDef{Name: "flower", Shape: voxel.ShapeCross, Transparent: true, NonSolid: true, MaterialID: 6})
```

面的可见性剔除遵循标准的不透明/透明与形状规则：
- 不透明完整立方体朝向 `Air`、透明方块与非立方体方块时都会生成面（半砖、楼梯、交叉植被、流体与自定义形状不会剔除相邻不透明立方体的面）。
- 透明立方体朝向 `Air` 或*不同 ID* 的透明方块时生成面；紧贴不透明完整立方体或相同 ID 透明方块的面会被剔除。
- 逐体素朝向与状态元数据（`Facing`、`BlockHalf` 与 `FluidLevel`）可通过 `World.SetBlockWithState` / `World.SetState` 写入，通过 `World.GetState` / `Chunk.GetState` 读取。

## 天空光与方块光传播

每个体素存储 4 位天空光、4 位标量方块光，并在世界存在彩色光源时按需分配 12 位 RGB 彩色方块光（每通道 `0..15`）：

- **天空光（SkyLight）**：上方无遮挡的体素列直接以等级 `15` 垂直向下穿透 `Air` 与 `LightOpacity: 0` 的透明方块（如玻璃）。遇到阻光方块（`LightOpacity > 0` 或有效衰减为 `15` 的不透明完整立方体）后下方进入阴影区，并从更亮邻格按每步 `max(1, LightOpacity)` 向水平与垂直方向漫射。
- **标量与彩色 RGB 方块光**：`Emissive > 0` 的方块传播由 `LightStyle.BlockColor` 全局着色的标量方块光；设置非零 `EmissiveRGB` 的方块独立传播 R、G、B 三个 4 位通道，跨区块边界平滑混合并通过 `CombineLightColorRGB` 写入 `ChunkMesh.BlockLightRGB` 与 `ChunkMesh.Colors`。

`World.SetBlock` 通过跨区块的增量 BFS 扩散与移除同步更新所有通道——结果与 `World.RecomputeLight()` 完全一致，且仅将几何或边界光照确实发生变化的已有区块标脏。可通过 `w.SkyLight(pos)`、`w.BlockLight(pos)`、`w.BlockLightRGB(pos)`、`w.Light(pos)` 查询任意世界坐标的光照，或通过 `ch.SkyLight`、`ch.BlockLight`、`ch.BlockLightRGB`、`ch.Light` 查询区块局部光照。

## 分块世界、调色板压缩与脏区块追踪

使用 2 的幂次边长 `ChunkSize`（`4` 到 `64`，默认 `16`，即 16×16×16 区块）和世界空间 `VoxelSize`（默认 `1`）创建 `World`。区块在内存中透明采用动态调色板与位打包 `uint64` 存储（单一均匀区块 `0` 位、调色板 `1`/`2`/`4`/`8` 位及直接 `16` 位模式），可将均匀或少种类 `64^3` 区块的内存占用降低 8 倍以上。批量清理后可调用 `ch.Compact()` 压缩位宽，并通过 `ch.MemoryBytes()`、`ch.PaletteLen()`、`ch.BitsPerBlock()` 查看存储占用：

```go
w, err := voxel.NewWorld(voxel.WorldConfig{
	ChunkSize: 16,
	VoxelSize: 1,
	Registry:  reg,
})
if err != nil {
	return err
}

w.FillBox(voxel.BlockCoord{X: 0, Y: 0, Z: 0}, voxel.BlockCoord{X: 31, Y: 3, Z: 31}, stone)
w.SetBlock(voxel.BlockCoord{X: 8, Y: 4, Z: 8}, grass)
```

`SetBlock` 会标记被编辑方块所在的区块为脏；仅当编辑改变了相邻区块的面可见性、跨区块环境光遮蔽或跨区块天空光/方块光时，才会顺带标记已存在的相邻区块。将一个不透明不发光方块替换为另一个不透明不发光方块不会弄脏相邻区块。

重建网格后，可调用 `w.PruneEmptyChunks()` 释放已经完全变回 `Air` 的空区块（穿过已释放区块的非默认光照会被自动保留）。

## 流式加载与卸载区块

对于无限地图或按距离流式加载的世界（例如搭配 `world3d.ChunkStreamer`），应批量插入生成好的区块而不是逐方块调用 `SetBlock`，并在区块超出视距后移除以释放内存：

```go
// 同步批量插入（一次传入整列垂直区块，使垂直天空光整列只需追踪一次）：
if err := w.SetChunks(columnChunks...); err != nil {
	return err
}

// 在后台工作协程离线预光照（只要 reg 不再被并发修改即可安全并发调用），
// 再在主线程仅缝合跨区块边界：
prepared, err := voxel.PrepareChunks(w.ChunkSize(), reg, columnChunks...)
if err != nil {
	return err
}
if err := w.InsertPreparedChunks(prepared); err != nil {
	return err
}

// 卸载超出视距的整列区块，释放方块与光照缓冲（含空气光缓存），
// 并标记相邻区块为脏以重建边界网格：
w.RemoveChunks(oldColumnCoords...)
```

- `SetChunk` / `SetChunks` 与 `PrepareChunks` 接受按 `(y, z, x)` 顺序排列的长度为 `ChunkSize^3` 的 `[]BlockID` 数组（`index = (y*N + z)*N + x`）；`nil` 或空切片表示全 `Air`（若该坐标已有区块则移除它，且不会分配空区块，效果与 `RemoveChunks` 相同）。
- `InsertPreparedChunks` 直接接管 `PreparedChunks` 内部缓冲而无需二次拷贝，仅在批次与已有世界的交界处缝合天空光与方块光，结果与通过 `FromDoc` 一次性加载完全一致。
- `RemoveChunk` / `RemoveChunks` 从世界中删除指定区块、释放其方块与光照切片（并清理不再被依赖的空气光缓存）、更新邻接区块光照、标记受影响的邻居为脏，同时唤醒通过 `w.Collider()` 挂载的休眠 `physics3d` 刚体。
- 被移除的坐标保持脏标记，下一次 `RemeshDirty` 会为它返回 `Empty()` 网格，因此只依据 `RemeshDirty` 输出维护的网格缓存也会释放它，与 `SetBlock` 把区块清空时的行为一致。
- 通过 `w.Chunk(cc)` 取得的 `*Chunk` 在 `SetChunks` 替换或移除 `cc`、或 `RemoveChunks` 卸载它之后即与世界脱离：`Size()` 变为 0，`Empty()` 返回 true，各访问方法返回 `Air` 与零光照。批量操作之后请重新调用 `w.Chunk(cc)`，不要继续持有旧指针。

## 贪婪网格合并

复用一个 `Mesher` 实例可避免每帧重建时的临时缓冲分配。`RemeshDirty` 按确定性的 `CompareChunkCoords` 顺序只重建脏区块，并清除其脏标记：

```go
mesher := voxel.NewMesher()
opts := voxel.MeshOptions{
	AmbientOcclusion: true, // 在 ChunkMesh.AO 中输出逐顶点 AO 并自动翻转对角线
	Lighting:         true, // 输出逐顶点 SkyLight、BlockLight 与线性 RGBA Colors
	SmoothLighting:   true, // 跨区块边界的 4 体素平滑角点插值
	UVMode:           voxel.UVWorld,
}

for _, cm := range mesher.RemeshDirty(w, opts) {
	if cm.Empty() {
		releaseChunkGPU(cm.Coord)
		continue
	}
	// cm.Mesh 是逆时针正面的 mesh3d.Mesh（与 render3d.Mesh 是同一类型），可直接传给 render3d.UploadMesh。
	// cm.VertexColors() 返回其线性 RGBA 光照+AO 顶点色（未启用 Lighting 与 AO 时为 nil）。
	colored := render3d.ColoredMesh{
		Positions: cm.Mesh.Positions,
		Normals:   cm.Mesh.Normals,
		UVs:       cm.Mesh.UVs,
		Colors:    cm.VertexColors(),
		Indices:   cm.Mesh.Indices,
	}
	// cm.SubMeshes 按 BlockDef.MaterialID 划分 cm.Mesh.Indices 区间。
	uploadChunkGPU(cm.Coord, cm.Origin, colored, cm.SubMeshes)
}
```

`MeshOptions` 的主要选项：
- `AmbientOcclusion`：跨区块计算逐顶点 AO 等级（`0..3`，存入 `ChunkMesh.AO`，可用 `AOFactor` 换算为亮度系数），自动翻转四边形对角线避免插值接缝，且仅在四个角 AO 全部一致时合并面。
- `Lighting` / `SmoothLighting` / `LightStyle`：跨区块采样逐顶点 `ChunkMesh.SkyLight`（`0..15`）、`ChunkMesh.BlockLight`（`0..15`）、`ChunkMesh.BlockLightRGB`（`[3]uint8`）以及线性 RGBA `ChunkMesh.Colors`（结合天空光、标量方块光、彩色 RGB 方块光与启用时的 `AOFactor`）。贪婪合并仅在光照一致时合并面，避免跨区块接缝；如上用 `cm.Mesh` 与 `cm.VertexColors()` 构造 `render3d.ColoredMesh` 后交给 `render3d.UploadColoredMesh`（兼容 `render3d.NewUnlitPipeline` 及启用 `VertexColors: true` 的 `render3d.NewMaterialPipeline`）。
- `LODLevel` / `SkirtDepth` / `DisableSkirts`：启用 1x/2x/4x/8x 远景区块降采样网格（`LODLevel` `0..3`，步长由 `LODStep` 返回）。降采样优先选取多数不透明方块并按最小 `BlockID` 确定性破平（跳过空气），仅当邻区块接触面全部不透明时才剔除边界，并自动沿外边界生成垂直裙边（`SkirtDepth` 默认为 `LODStep(LODLevel) * VoxelSize`）以消除与相邻 LOD 0 区块之间的 T 型接缝裂缝。
- `WorldSpace`：顶点坐标加上 `ChunkMesh.Origin` 偏移，输出世界空间位置；默认 `false` 输出区块局部坐标 `[0, ChunkSize*VoxelSize]`。
- `UVMode`：默认 `UVWorld` 按合并后四边形的宽高（体素单位）缩放 UV 以无缝平铺纹理；`UVUnit` 为每个四边形分配 `[0, 1]`。
- `DisableGreedy` / `IgnoreNeighbors`：关闭贪婪合并或跨区块面剔除与光照采样，便于调试与性能对比。

## 体素射线拾取与编辑

使用 `World.Raycast`（3D Amanatides & Woo DDA 遍历）拾取方块并在命中面外侧放置新方块：

```go
if hit, ok := w.Raycast(ray, 64); ok {
	// 破坏命中的方块：
	// w.SetBlock(hit.Block, voxel.Air)

	// 或在命中面外侧放置新方块：
	w.SetBlock(hit.Adjacent, stone)
}
```

`Raycast` 默认跳过 `NonSolid` 方块（如水）；需要命中任意非空气体素时，向 `RaycastWith` 传入 `RaycastOptions{IncludeNonSolid: true}`。

## 体素碰撞与角色移动

调用 `w.Collider()`（或 `voxel.NewCollider(w)`）可直接将体素世界接入 [physics3d](physics3d.md)，无需生成或重建三角网格：

```go
phys := physics3d.NewWorld()
phys.AddVoxelCollider(w.Collider())

crate := phys.AddBody(physics3d.NewDynamicBody(
	physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}),
	physics3d.Vec3{X: 4.5, Y: 8.0, Z: 4.5},
	1.0,
))

cc := physics3d.NewCharacterController(physics3d.Vec3{X: 1.5, Y: 4.0, Z: 1.5}, 0.3, 1.8)
cc.StepHeight = w.VoxelSize() + 0.05
```

- **编辑零重建**：重叠、射线与扫掠查询直接读取 `World.IsSolid`（跳过 `Air` 与水等 `NonSolid` 方块），`SetBlock` 与 `Clear` 立即生效并自动唤醒被编辑方块附近的休眠刚体，挖掉木箱脚下的方块后木箱会立即下落。
- **不卡接缝**：相邻实体方块之间的内部遮挡面会被自动过滤，滑行的盒体、球体、胶囊与 `CharacterController` 在平整体素地面上不会卡缝，并可顺畅迈上单格台阶。

如果只需简单的体素盒体角色而无需完整的 `physics3d.World`，可直接使用 `MoveAndSlideAABB` 或 `CharacterMover`：

```go
mover := voxel.NewCharacterMover(math3d.Vec3{X: 1.5, Y: 4.0, Z: 1.5}, 0.3, 1.8)
mover.StepHeight = w.VoxelSize()
res := mover.Move(w, math3d.Vec3{X: 4.0}, dt) // 分轴 Y -> X -> Z 扫掠滑行 + 单格自动上台阶
_ = res
```

## 材质与方块颜色

世界文件可以写明方块的外观。`materials` 为每个 `materialId` 指定一个 [resource](resources.md) 材质文件，路径相对于世界文件（Kiln 写出 `<world>.materials/<id>.material.yaml`）；世界一旦列出材质，调色板中每个方块的 `materialId` 都必须在其中。方块的 `color`（sRGB 不透明 CSS 颜色）会乘进 `ChunkMesh.Colors`，无论是否开启 `Lighting`，因此多种颜色的方块可共用一个材质、一次绘制调用；这类材质需设 `vertexColors: true`。开启 `Lighting` 时，方块颜色与顶点光照相乘，因此 `emissiveRGB` 彩色光照到彩色方块上的效果与照在涂色表面上相同。

```yaml
materials:
  - id: 0
    path: hill.materials/0.material.yaml
palette:
  - id: 1
    name: moss
    color: '#5f8a3c'
  - id: 2
    name: lantern
    transparent: true
    emissiveRGB: [15, 10, 6]
```

`voxel.LoadFS` 从文件系统加载世界，材质文件缺失时拒绝加载；用 `voxel.ResolveMaterialPath` 解析每个路径，并以各 `ChunkMesh.SubMeshes` 的 `MaterialID` 对应材质绘制。`game check` 会在写出路径的那一行报告不存在的材质路径或无法加载的材质文件。

```go
const world = "levels/hill.voxel.yaml"
w, _, err := voxel.LoadFS(fsys, world)
if err != nil {
	return err
}
lib := resource.NewLibrary(fsys)
materials := make(map[uint32]*resource.Material)
for _, m := range w.Materials() {
	mat, err := lib.Material(voxel.ResolveMaterialPath(world, m.Path))
	if err != nil {
		return err
	}
	materials[m.ID] = mat
}
```

## YAML 保存与加载

世界可序列化为确定性、带版本号的 YAML 文本：调色板按 ID 排序、非空区块按坐标排序，区块体素按 `(y, z, x)` 顺序游程编码（`"id*count"` 或 `"id"`）。未知 YAML 字段与尾随文档都会被拒绝，错误以 `*loaderr.Error` 返回并附带文件、行列号、字段路径与修复建议：

```go
data, err := voxel.SaveYAML(w, "Overworld")
if err != nil {
	return err
}

loaded, name, err := voxel.LoadYAML(data)
if err != nil {
	return err
}
_ = name
// 加载出的每个区块初始都标记为脏，可直接用 RemeshDirty 构建初始网格：
initialMeshes := mesher.RemeshDirty(loaded, opts)
_ = initialMeshes
```

保存出的文件以 `# yaml-language-server: $schema=https://nsgo.games/schemas/voxel.v1.json` 开头；参见 [YAML 文件的 Schema](schemas.md)。

## 加载 MagicaVoxel (.vox)

使用 `ParseVox`、`LoadVox`、`LoadVoxFS`、`LoadVoxWorld` 或 `LoadVoxWorldFS` 以纯 Go 直接加载标准 MagicaVoxel `.vox` 文件（`150` 与 `200` 版本）。解析器支持 `PACK`、`SIZE`、`XYZI`、自定义 `RGBA` 调色板（缺失时自动回退至 MagicaVoxel 官方默认 256 色调色板）、`MATL` 材质（`_diffuse`、`_metal`、`_glass`、`_emit`、`_blend`、`_media`）以及多模型场景图块（`nTRN`、`nGRP`、`nSHP`、`LAYR`），完整处理整数旋转（`_r`）、平移（`_t`）、隐藏节点/图层与动画帧（`_f`）。

MagicaVoxel 的右手 Z-up 坐标会自动转换为引擎右手 Y-up 空间（`(x, y, z) -> (x, z, -y)`），并为每个用到的调色板索引（`1..255`）注册 `BlockID == colorIndex`、`MaterialID == uint32(colorIndex)` 的 `BlockDef`，同时映射玻璃透明属性与彩色 RGB 自发光方块光：

```go
scene, err := voxel.ParseVox(voxData)
if err != nil {
	return err
}

voxWorld, err := scene.World()
if err != nil {
	return err
}
_ = voxWorld

// 生成合并后的世界空间贪婪网格，保留逐顶点 sRGB 与线性 RGBA 调色板颜色
// 以及按调色板索引划分的 SubMeshes，可直接用于渲染或导出 glTF：
voxMesh, err := scene.GreedyMesh(voxel.MeshOptions{AmbientOcclusion: true})
if err != nil {
	return err
}
_ = voxMesh
```
