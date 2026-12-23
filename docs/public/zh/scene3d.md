---
title: scene3d
description: 节点、相机、环绕与第一人称控制、剔除和拾取。
group: 3D 与实时渲染
order: 96
---

`game/scene3d` 提供 3D 场景树（含脏标记传播）、命名插槽与类型化附件、用于大规模裁剪与查询的动态胖 AABB / SAH `BVH`、透视与正交相机及轨道/第一人称/第三人称控制器、屏幕空间 3D 拾取，以及面向移动端前向管线的盒投影 3D 贴花。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/scene3d"
```

所有变换、投影、视锥体与射线均遵循 [math3d](math3d.md) 约定（右手 Y 轴向上、列主序、`[0, 1]` NDC 深度）。

## 节点层级、插槽与附件

使用 `NewScene()` 与 `NewNode(name)` 构建场景树，确保默认变换、可见性、图层和包围盒正确初始化：

```go
sc := scene3d.NewScene()
hero := scene3d.NewNode("hero")
hero.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: -4})
hero.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: 0, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 1.8, Z: 0.5}})

// 定义命名插槽并挂载武器节点：
hero.DefineSocket("hand_r", math3d.Transform{
	Pos:   math3d.Vec3{X: 0.4, Y: 1.1, Z: -0.2},
	Rot:   math3d.QuatIdentity(),
	Scale: math3d.Vec3One(),
})
sword := scene3d.NewNode("sword")
_ = hero.Attach("hand_r", sword)

// 在任意节点上存取类型化业务数据：
hero.SetAttachment("hp", 100)
hp, ok := scene3d.AttachmentAs[int](hero, "hp")
_ = sc.Add(hero)
_, _ = hp, ok
```

支持 `SetParent(parent, keepWorld)`、`Detach`、`Clone(recursive)`、`LookAt(target, up)`、`LocalToWorld` / `WorldToLocal`（点）与 `LocalDirToWorld` / `WorldDirToLocal`（方向）、`FindByName`、`FindByTag`、`Walk`、`WalkVisible`、`WorldTransform()`、`WorldMatrix()`、`WorldBounds()` 与 `HierarchyBounds()`。`Clone(recursive)` 返回脱离父节点、`Scene` 与 BVH 的独立副本，复制 `Tags`/`Attachments` 并在递归克隆时重映射插槽；`LookAt(target, up)` 将局部 `-Z` 轴精确对准世界空间 `target`，即使父层级带有旋转、非均匀缩放或镜像也保持准确；`WalkVisible` 会跳过隐藏或禁用的整棵子树。设置 `SkipFrustumCull`（对已加入 `Scene` 的节点优先调用 `SetSkipFrustumCull`）可让天空穹顶、顶点位移网格或程序化节点即便包围盒为空或位于视锥体外也通过 `Scene.CullFrustum*` 与 `render3d.Queue.Build*`；设置 `OnBeforeRender` 可让 `scenemodel.Renderer` 在上传绘制数据前执行依赖相机的逐视角更新。调用 `sc.UpdateTransforms()` 仅更新脏子树，并把变化的节点加入内部 BVH 的待同步队列；每次查询都会先应用该队列，也可以调用 `sc.SyncBVH()` 立即应用。

`SetParent(parent, true)` 根据世界矩阵求出新的局部变换，节点的绘制位置完全不变。若该局部变换需要切变（例如父节点带旋转且非均匀缩放、子节点不带旋转），或新父节点的缩放有零分量，则返回 `ErrNotDecomposable`，节点在层级中保持原样。

将 `Reparent(parent)` 迁移为 `SetParent(parent, false)`，将 `ReparentKeepWorld(parent)` 迁移为 `SetParent(parent, true)`。将 `QueryFrustumVolume(frustum)` 迁移为 `CullFrustum(frustum)`。

## 动态胖 AABB / SAH `BVH` 与空间查询

`Scene` 内置动态胖 AABB 包围体层次树（`BVH`），可在万级乃至五万级节点场景中高效执行裁剪与查询：

```go
sc.UpdateTransforms()

// 视锥体裁剪（用 CullFrustumInto 复用切片可避免分配）：
visible = sc.CullFrustumInto(cam.Frustum(), visible[:0])

// 球体、盒体、按图层筛选与射线查询：
nearby := sc.QuerySphere(math3d.Sphere{Center: heroPos, Radius: 12})
inBox := sc.QueryAABB(triggerBox)
layerVis := sc.CullFrustumLayer(cam.Frustum(), cam.EffectiveLayerMask())
hit, ok := sc.RaycastFirst(ray, scene3d.LayerAll)
_, _, _, _, _ = nearby, inBox, layerVis, hit, ok
```

大批量加载关卡节点后调用 `sc.RebuildBVH()` 可按表面积启发式（SAH）重建平衡树。使用 `CullFrustumLayer` / `CullFrustumLayerInto`、`QueryAABBLayer` / `QueryAABBLayerInto` 与 `QuerySphereLayer` / `QuerySphereLayerInto` 可按 32 位 `Node.Layer` 位掩码筛选空间查询（`0` 不匹配任何图层；可传入 `cam.EffectiveLayerMask()` 或 `scene3d.LayerAll`）。也可独立创建 `scene3d.NewBVH()`（`Insert`、`Update`、`Remove`、`Rebuild`、`QueryFrustum`、`QueryAABB`、`QuerySphere`、`Raycast`、`RaycastAll`）。

## 相机与控制器

通过 `NewPerspectiveCamera` / `NewOrthographicCamera` 创建相机（或用 `cam.SyncFromNode(node)` 跟随场景节点），并搭配三种内置控制器：

| 控制器 | 构造函数 | 核心方法 |
| --- | --- | --- |
| `OrbitController` | `NewOrbitController(target, dist)`、`NewMapController(target, dist)` | `Orbit`、`Zoom`、`ZoomBy`、`ZoomToCursor`、`Pan`（`PanScreenSpace` / `PanGroundPlane`）、`MinYaw`/`MaxYaw`、`AutoRotate`、正交 `OrthoHeight` 缩放、`Snap`、`Update(cam, dt)` |
| `ArcballController` | `NewArcballController(target, dist)` | 无万向节死锁四元数 `DragArcball`、`Rotate`、`Roll`、`Pan`、`Zoom`/`ZoomBy`、正交 `OrthoHeight` 缩放、`Update(cam, dt)` |
| `FlyController` | `NewFreeFlyController(pos)` | 六自由度四元数 `Look`、`Roll`、`Rotate`、`Move`、`MoveKeys`（WASD/QE/Shift）、`MoveDamping`/`LookDamping`、`Update(cam, dt)` |
| `FPSController` | `NewFPSController(pos)`、`NewFlyController(pos, target)` | `Look(dYaw, dPitch)`（支持 `MaxLookDelta` 尖峰保护）、`LookAt(target)`、`Move(fwd, right, up, dt)`、`Apply(cam)`（`Grounded` 锁定在 XZ 平面移动） |
| `ThirdPersonController` | `NewThirdPersonController()` | `Snap`、`Update(cam, targetPos, targetForward, dt)`，支持防穿墙回调 `ObstructionCheck` |

可通过平台无关的 `CameraInputAdapter`（`NewOrbitInputAdapter`、`NewArcballInputAdapter`、`NewFlyInputAdapter`）将指针、滚轮与多点触控手势（单指环绕/转向、双指捏合缩放与同步平移）路由到 `OrbitController`、`ArcballController` 或 `FlyController`，并支持自定义 `CameraInputConfig.Bind`（内置 `DefaultCameraBinding`、`MapCameraBinding`、`FlyCameraBinding`）。

面向运行时 3D 对象交互，`TransformControls`（`NewTransformControls`）可挂载到 `*Node`，支持 `TransformTranslate`/`TransformRotate`/`TransformScale` 模式、`TransformSpaceWorld`/`TransformSpaceLocal` 坐标系、单轴/平面/屏幕外环拾取（`PointerDown`/`PointerMove`/`PointerUp`/`Cancel`）、吸附（`TranslateSnap`/`RotateSnap`/`ScaleSnap`）以及跨父子层级的世界到局部变换更新（可用 `render3d.DrawTransformControls` 绘制手柄）。`DragControls`（`NewDragControls`）支持在面向相机平面（`DragPlaneCamera`）或自定义 `math3d.Plane`（`DragPlaneCustom`）上直接拖拽节点，带吸附与 `Cancel` 精确回滚。

```go
cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3, Z: 8}, math3d.DegToRad(60), 16.0/9.0, 0.1, 300)
tp := scene3d.NewThirdPersonController()
tp.ObstructionCheck = scene3d.SceneObstructionCheck(sc, scene3d.LayerDefault, hero)

// 在 gameloop.Loop.Update 中：
tp.Update(cam, heroPos, heroForward, dt)
```

用 `cam.ApplyCameraSettings(settings)` 应用玩家的 `save.CameraSettings`：它按以角度计的视野设置透视相机的 `FOVY`，并复制 `MotionBlur` 供带运动模糊通道的渲染器使用；`FPSController` 与 `ThirdPersonController` 的 `ApplyCameraSettings` 则保存 `CameraBob` 与 `CameraSway`，供游戏的镜头摇晃与摆动代码按比例缩放运动幅度。

### 投影、视口与插值

相机的 `Projection` 是透视投影（`FOVY`，弧度）或正交投影（`OrthoHeight`，以世界单位计的可见高度），另有 `Aspect`、`Near`、`Far`、`ShiftX` 和 `ShiftY`；`ViewMatrix`、`ProjMatrix` 与 `ViewProj` 给出裁剪深度为 [0, 1] 的矩阵，与 WebGPU、Metal 和 Direct3D 的约定一致。`FOVYFromFocalLength(focalMM, sensorWidthMM, sensorHeightMM, fit, aspect)` 按 `SensorFit`（`SensorFitAuto`、`SensorFitHorizontal`、`SensorFitVertical`，其中 `SensorFitAuto` 与 Blender 一致，将传感器宽度应用到画面较大的一维）将毫米单位的焦距与传感器尺寸按视口宽高比换算为弧度表示的垂直视场角。`ShiftX` 和 `ShiftY` 在不旋转相机的前提下沿传感器平移投影窗口（与 Blender 相机偏移一致）：两者均以画面较大一维的比例表示，正 `ShiftX` 使画框向右移（物体向左移），正 `ShiftY` 使画框向上移（物体向下移），从而让竖直线与画面边缘保持平行。非有限偏移值按 0 处理，零偏移返回与 `math3d.Perspective` 或 `math3d.Ortho` 完全一致的对称矩阵；`FullMatrix` 会先应用镜头偏移，再由 `Region` 裁剪。绘制目标尺寸变化时调用 `cam.SetViewport(width, height)`，让 `Aspect` 随之更新；尺寸不是有限正数（零、负数、NaN 或无穷大）时相机保持不变。`cam.Eye()` 返回齐次视点：透视相机为 `(Pos, 1)`，正交相机的视点在无穷远处，为 `(-Forward, 0)`，因此着色器在两种投影下都可以用 `normalize(eye.xyz - p * eye.w)` 求出指向观察者的方向。`render3d.DepthOfFieldConfigFromCamera(cam, focusDistance, focusRange, maxBlur)` 从相机的投影读取景深通道所需的裁剪面和投影类型；场景文件中相机的 `dof` 经 `scenemodel.Camera.DepthOfField` 用它解析（[场景模型](scenemodel.md#景深)）。

`Projection.Region` 单独渲染完整画面中的一个矩形，相当于 Blender 的渲染区域加 "Crop to Render Region"。`ProjectionRegion{MinX, MinY, MaxX, MaxY}` 以完整画面为单位归一化，与图像坐标一致，(0, 0) 在左上角，(1, 1) 在右下角；零值和 `scene3d.FullRegion()`，即 (0, 0, 1, 1)，都表示完整画面，`Aspect` 仍是完整画面的宽高比。`Projection.Matrix` 先构建完整画面的矩阵 `Projection.FullMatrix`，再左乘应用 `Jitter` 偏移和把区域映射到 X、Y 方向 [-1, 1] 的裁剪空间缩放和偏移，深度不变，因此无论透视还是正交投影，区域图像的每个像素都是完整画面同一位置的像素。`ProjectionRegion.Validate` 拒绝非有限值、超出 [0, 1] 的边界和空矩形（`MinX >= MaxX` 或 `MinY >= MaxY`）；`Matrix` 会忽略未通过校验的区域（同时仍应用有效的 `Jitter`），所以来自外部的区域要先校验再用于渲染。

`Projection.Jitter` 在完整画面的 NDC 裁剪空间中叠加亚像素偏移（`+X` 向右、`+Y` 向上），用于累积抗锯齿或时域抗锯齿，不改变深度，也不需要放大渲染目标。可用 `scene3d.ProjectionJitterFromPixels(offsetX, offsetY, width, height)` 或 `cam.SetSubPixelJitter(offsetX, offsetY, width, height)` 把 `width x height` 画面中以左上角为原点的像素偏移（`+X` 向右、`+Y` 向下）换算为 NDC（`+2*offsetX/width`、`-2*offsetY/height`）；零抖动让 `Matrix()` 与无抖动矩阵逐位一致，非有限偏移分量或非正/非有限画面尺寸按 0 处理。`Matrix` 先应用 `Jitter` 再由 `Region` 裁剪，因此带抖动的区域渲染仍与带同样抖动的完整画面对应矩形一致。

`ProjMatrix`、`ViewProj` 和 `Frustum` 同时跟随 `Jitter` 与 `Region`，因此剔除只去掉渲染区域之外的物体，`ScreenRay` 和 `WorldToScreen` 与渲染像素保持一致（设置 `Region` 时为区域图像的像素）。`FullProjMatrix` 和 `FullViewProj` 同时忽略 `Region` 与 `Jitter`，所有依赖完整画面的决策都用它们：`render3d.Queue.BuildWithLODViewProj`（`scenemodel.Renderer` 传入 `FullViewProj`）按完整画面中的占比选择 LOD 级别，`render3d.FitCascadesFromCamera` 按 `FullProjMatrix` 拟合阴影级联，因此区域裁剪和逐采样抗锯齿抖动都不会改变 LOD 级别和阴影贴图。屏幕空间后处理（SSAO、SSR、泛光、景深、运动模糊）会读取相邻像素，这些像素可能在区域之外，所以在区域边缘附近，这些效果可能与完整画面不同。

面向 VR/AR 头显、离轴投影墙与立体显示，`Projection` 还支持显式非对称透视视锥正切边界（`Asymmetric: true` 与 `TanLeft`、`TanRight`、`TanBottom`、`TanTop`，或使用 `AsymmetricPerspectiveProjection`、`AsymmetricPerspectiveReversedProjection`、`AsymmetricPerspectiveFromAngles` / `SetAsymmetricAngles` 直接转换 OpenXR `XrFovf` 弧度）、显式非对称正交边界（`Asymmetric: true` 与 `OrthoLeft`、`OrthoRight`、`OrthoBottom`、`OrthoTop`，或使用 `AsymmetricOrthographicProjection`、`AsymmetricOrthographicReversedProjection`、`SetAsymmetricOrthoBounds`）、光学缩放倍率 `Zoom`（`Projection.Zoom` / `WithZoom`，`<= 0` 或非有限值默认 `1`，以视窗中心为基准将透视正切与正交半范围除以 `Zoom`）以及显式投影矩阵覆盖（`CustomProjection`、`HasCustomMatrix`、`CustomMatrix`，用于外部 WebXR 投影矩阵）。`Camera.LayerMask`（`EffectiveLayerMask()` 在 `0` 时默认 `LayerAll`）将逐相机 3D 图层可见性从 `sceneformat.Camera3DDoc`（`layerMask`、`zoom`、`orthoLeft`/`orthoRight`/`orthoBottom`/`orthoTop`）经 `scenemodel.Camera` 传递至 `render3d.CameraView` 与 `scenemodel.Renderer`。标准 `[0, 1]` 深度与 `ReversedZ`（含无穷远平面）均与 `math3d.PerspectiveOffCenter`、`math3d.PerspectiveOffCenterReversedZO`、`math3d.Ortho` 和 `math3d.OrthoReversedZO` 精确一致，并与 `Zoom`、`ShiftX`/`ShiftY`、`Region`、`Jitter`、`Frustum()`、`ScreenRay()`、`WorldToScreen()` 和 `Lerp()` 正常组合；非法或非有限参数会自动安全回退至默认对称参数。

`StereoCamera`（`NewStereoCamera()`）通过 `Update(center)`（或针对带父级/缩放场景节点的 `UpdateFromNode(node, center)`）从中心相机派生离轴汇聚的左右眼 `*Camera`：双眼保持平行光轴并沿世界右轴偏移 `±EyeSeparation/2`（默认 `0.064`），同时按 `±(EyeSeparation/2)/Focus`（默认 `10.0`）平移水平视锥正切，使零视差平面精确落在距离 `Focus` 处。可与 `render3d.StereoCompositePass` 以及 `scenemodel.Renderer` 的 `PrepareStereoFrame` / `PrepareEye` / `PrepareStereo` 配合完成双目渲染。

`Camera.ReflectAcrossPlane(plane)` 在不修改原相机的前提下计算关于平面 `plane` 镜像的 `ReflectedCamera`（含行列式为 `-1` 的 `View`、`ClipPlaneView`、Lengyel 斜近平面 `ObliqueProj`、`ViewProj`、`Eye` 与 `Frustum()`），完整保留 `ReversedZ`、`Aspect`、`Near`、`Far`、`FOVY` 与 `OrthoHeight`；当相机位于平面上/背面或平面退化时返回 `ok == false`。可与 `render3d.PlanarReflectionPass`（`Reflector`）及 `render3d.WaterPass` 配合使用。

在 `gameloop.Loop.Update` 中推进相机，在 `Draw` 中绘制插值后的相机：保留上一次更新时的相机，绘制 `prev.Lerp(cam, alpha)`。`Lerp` 对 `Pos` 线性插值，对 `Rot` 做最短路径球面插值，对投影的各字段在 `Matrix` 实际使用的值之间线性插值，因此留为零的字段从其默认值开始插值，而不是从零开始，`Region` 插值时把零值当作完整画面；类型不同的投影不混合，`t` 到达 1 之前保持第一个。

```go
prev := *cam
loop := &gameloop.Loop{
	Update: func(dt time.Duration) {
		prev = *cam
		orbit.Update(cam, dt)
	},
	Draw: func(alpha float64) {
		drawn := prev.Lerp(cam, float32(alpha))
		camBuf.WriteCamera(&drawn) // render3d.CameraBuffer
		// 录制并提交绘制命令
	},
}
```

## 3D 拾取

为可拾取节点挂载 `Collider`（`*MeshCollider`、`*SphereCollider`、`*InstancedCollider`、`*LineCollider` 或 `*PointCloudCollider`；未设置时回退到 `LocalBounds`），即可从屏幕坐标直接拾取。节点的世界包围盒同时覆盖 `LocalBounds` 与碰撞体。`RayHit` 返回 `Barycentric` 与 `HasBarycentric`、碰撞体提供 UV 时的重心插值 `UV` 与 `HasUV`、`InstanceID`（`InstancedCollider` 为 `>= 0`，非实例化命中为 `-1`）以及 `ElementIndex`（三角形、线段或点索引）。

`MeshCollider` 通过线程安全的惰性局部三角形 BVH 加速射线-三角形求交，支持可选 `UVs` 与 `CullBackfaces`（在常规与镜像 `det < 0` 变换下保持一致，并以 float64 尺度归一化逆转置计算命中法线），并能自动检测切片替换；原地修改顶点后请调用 `collider.MarkDirty()`（或 `SetTriangles` / `SetTrianglesWithUVs`）以及 `node.MarkDirty()`。使用 `InstancedCollider`（`NewInstancedColliderFromTransforms` 或 `scenemodel.NewMultiMeshCollider`）进行带可选 `Visible` 掩码的 BVH 加速逐实例拾取，使用 `LineCollider`（`LineList`、`LineStrip`、`LineLoop`）拾取三维折线，使用 `PointCloudCollider`（支持逐点 `Radii`）按世界空间 `Threshold` 与/或屏幕空间 `AngularThreshold`（`PixelPickThreshold` / `PixelAngularThreshold`）拾取三维点云。可见性过滤在每次查询内做了记忆化，层级很深的命中不会各自遍历全部祖先。由 `scenemodel` 构建的节点默认没有碰撞体，除非设置了 `BuildOptions.PickColliders` 或调用了 `Built.AttachMeshColliders`（见 [scenemodel](scenemodel.md#构建)）。

```go
if hit, ok := scene3d.Pick(sc, cam, pointerX, pointerY, viewW, viewH, scene3d.LayerAll); ok {
	fmt.Printf("picked %s at %v (tri %d)\n", hit.Node.Name, hit.Point, hit.TriangleIndex)
}
```

需要按由近到远获取全部命中时使用 `PickAll`，底层基于 `cam.ScreenRay(screenX, screenY, viewW, viewH)`；将 3D 世界坐标投影回 2D 视口坐标请使用 `cam.WorldToScreen`。

对于 3D 框选，`SelectionFrustum(cam, x0, y0, x1, y1, viewW, viewH)` 可在任意拖拽对角顺序下为透视、正交、正向 Z、有限反向 Z 与无穷远反向 Z 相机精确构建 6 平面子视锥；通过 `sc.SelectBox` 或零分配的 `sc.SelectBoxInto` 可借助 BVH 按 `SelectBoxTouch`（相交）或 `SelectBoxEnclose`（8 个包围盒角点完全包含）模式筛选可见且匹配图层掩码的节点。

## 盒投影 3D 贴花

使用 `Decal`、`DecalPool`、`ProjectDecal` 与 `GPUDecalRenderer` 在场景几何体表面投射弹痕、焦痕、圆形脚底阴影（blob shadow）与溅射贴花。贴花沿自身局部 `-Z` 方向投射到朝向 `+Z` 的表面，借助 BVH 盒体重叠查询与 6 平面 Sutherland–Hodgman 多边形裁剪直接生成前向渲染三角形网格——无需延迟渲染 G-Buffer、计算着色器或深度缓冲回读，因此在 WebGPU、Metal、Vulkan、OpenGL ES 3.0 和 WebGL 2 上行为完全一致。

- **法线约束与角度淡出**：法线夹角在 `AngleFadeStart` 以内的表面保持完整不透明度；介于 `AngleFadeStart` 与 `AngleFadeEnd` 之间按表面法线平滑淡出；垂直或背面三角形会被直接剔除，防止贴花穿透到侧壁或墙背。`DepthFade` 用于在投影盒前后两端平滑衰减。
- **图集区域与染色**：`Decal.Region` 将投影盒映射到贴图及其法线贴图中的一个 `(u, v, width, height)` 格子，让多个痕迹共用一张图集；`Decal.Albedo` 与贴图颜色相乘，其 alpha 与 `Opacity` 相乘，让同一张贴图换色复用。`GPUDecalRenderer.Upload` 会把较小区域的 UV 向内收半个纹素，使线性过滤不会混入相邻格子；请在 `Upload` 之前绑定贴图。
- **图层掩码过滤**：`Decal.LayerMask` 按位匹配节点的 `Node.Layer`（`LayerAll` 匹配全部非零图层，`0` 排除全部对象），并自动跳过隐藏或禁用子树。挂载 `*MeshCollider` 或 `DecalReceiver`（如 `node.SetDecalReceiver(&scene3d.DecalReceiverMesh{...})`）的节点均可接收贴花。
- **定容对象池**：`NewDecalPool(maxDecals)` 严格限制存活贴花数量，满容量时按确定性规则淘汰（优先淘汰 `SortOrder` 最低者，同优先级淘汰最早生成者）；`Step(dt)` 推进年龄、计算 `FadeIn`/`FadeOut` 并自动清理过期贴花，稳态下的 `Spawn`、`Step` 与 `BuildGeometry` 复用内部缓存，实现零堆分配。

```go
pool := scene3d.NewDecalPool(64)

// 从射线命中点放置红色弹痕，仅投射到默认世界图层，排除角色图层：
mark := scene3d.NewDecalOnSurface(hit.Point, hit.Normal, math3d.Vec3Up(), math3d.Vec3{X: 0.35, Y: 0.35, Z: 0.25})
mark.Albedo = core.RGB(0xdd2222)
mark.LayerMask = scene3d.LayerDefault
mark.Lifetime = 10 * time.Second
mark.FadeOut = 2 * time.Second
pool.Spawn(mark)

// 每帧更新并重建贴花几何体：
pool.Step(dt)
var geom scene3d.DecalGeometry
pool.BuildGeometry(sc, &geom)
_ = decalRenderer.Upload(&geom)
// 在前向渲染通道绘制完不透明场景几何体后叠加贴花：
decalRenderer.DrawWithCamera(pass, camBuf.BindGroup())
```

在 `gpu.View` 的 `OnReady` 中通过 `NewGPUDecalRenderer(cx, dev, opts)` 创建一次渲染器即可。传入 `render3d.CameraBuffer.Layout()` 作为 `CameraLayout` 可直接共享帧相机绑定组（`DrawWithCamera`），留空则使用内部相机缓冲（`WriteCamera` + `Draw`）。通过 `SetTexture` 或 `UploadTextureRGBA` 按 `Decal.TextureID` 绑定贴图；相邻使用同一贴图的批次会自动合并为单次 `DrawIndexed` 调用。

`GPUDecalOptions.ColorFormat` 与 `SampleCount` 使管线与其绘制的通道一致（零值为表面格式与单重采样），`LinearOutput` 则将 sRGB 贴图与着色解码为线性颜色，用于之后再做色调映射的浮点 HDR 目标。`GPUDecalRenderer` 把贴花颜色混合到通道已绘制的内容之上，因此它的贴花不受光：光照与阴影都不会作用于它们。`scenemodel.Renderer` 则在其表面着色器内为场景文件中的 `decal` 对象计算光照（[场景贴花](scenemodel.md#场景贴花)）；`Decal.WorldToBox` 与 `Decal.AngleFadeCosines` 为这类着色器提供 `ProjectDecal` 所用的投影盒映射与角度淡出。

`UploadNormalMapRGBA` 将切线空间法线贴图（glTF 约定，不做 sRGB 解码）绑定到某个 `TextureID`，使用它的贴花随即带有凹凸：每个批次绘制完反照率后，凹凸管线在 `DecalVertex.Tangent`（贴花局部 +X）与顶点法线构成的切线空间中，比较 `WriteLights` 给出的光源（一个环境光辐射度与最多 `MaxDecalLights` 个平行光或局部 `DecalLight`）照在贴图法线与接收者法线上的漫反射光，并按贴花的 alpha 将两者之比乘到目标中已有的颜色上。请在 `Upload` 之前绑定法线贴图：只有存在已绑定的法线贴图时，`Upload` 才会上传切线。没有法线贴图时一切照旧，未写入任何光源时凹凸不改变目标。

## 各目标平台场景光源上限

通过 [`scenemodel.Renderer`](scenemodel.md#各目标平台光源上限) 构建并渲染 3D 场景文件时，可见方向光（最多 4 个）与首个投射阴影的点光和聚光保留在 `render3d.LightRig` uniform 块中，其余所有可见点光与聚光均经由 `render3d.ClusteredLightSystem` 着色：

- **支持存储缓冲的目标**（macOS/iOS Metal、WebGPU、Vulkan、Direct3D 11 与无头软件测试）：每帧最多 **512** 个可见无阴影局部光源（点光 + 聚光，每个视锥体集群单元最多 `64` 个），另加 `4` 个方向光与 `1` 个阴影点光 + `1` 个阴影聚光。
- **无存储缓冲的回退目标**（WebGL 2、OpenGL ES 3.0、Linux GtkGLArea、`nsgotest.NoGPUCompute`）：每帧最多 **16** 个优先可见无阴影局部光源（经视锥体裁剪后按光功率、作用半径与相机距离排序），另加 `4` 个方向光与 `1` 个阴影点光 + `1` 个阴影聚光。
- **非集群 `render3d.LightRig`**（`Built.LightRig()` / `Built.LightRigNear`）：最多 `4` 个方向光、`16` 个点光与 `8` 个聚光；超出时保留 0 号阴影光源并优先选取距相机最近的光源。

运行 `game check` 会在场景无阴影局部光源数量超过 16 光源回退上限时报告文件、行号与被舍弃的光源数。

## 场景环境镜头效果

`version: 4` 场景可以在 `environment.lens`（`sceneformat.LensDoc`）下配置镜头与胶片质感后处理：

```yaml
version: 4
environment:
  tonemapping: aces
  lens:
    distortion: { k1: 0.08, k2: 0.02, scale: 1.1 }
    chromaticAberration: 0.004
    vignette: { strength: 0.5, radius: 0.55, softness: 0.4, color: "#000000" }
    grain: { strength: 0.06, size: 1.5, seed: 7 }
```

- `distortion`：径向 Brown-Conrady 畸变，含有限数值 `k1`、`k2`（正数为桶形畸变，负数为枕形畸变）以及 `[0.0625, 16]` 范围内的 `scale`（大于 1 放大，小于 1 缩小；默认 `1`；该范围即 `postfx.LensDistortionEffect` 的裁剪范围）。
- `chromaticAberration`：有限数值的径向 RGB 色差偏移，以画面四角相对半对角线的比例计（`0` 禁用该通道）。
- `vignette`：径向边缘暗角，含 `[0, 1]` 范围内的有限 `strength`、非负有限 `radius` 与 `softness`（均默认 `0.5`）以及 CSS 颜色 `color`（默认 `"#000000"`）。
- `grain`：带种子的零均值亮度胶片颗粒，含 `[0, 1]` 范围内的有限 `strength`、以画面像素计的有限正数 `size`（默认 `1`）以及 `[0, 16777215]` 范围内的整数 `seed`（该效果以 float32 uniform 传递种子，`2^24` 及以上会退化为种子 `0` 的图案，因此更大的种子会被拒绝）。

校验会拒绝非有限值、非正数的 `size`、越界的 `scale`、`strength` 或 `seed`、负值的 `radius`/`softness` 以及非法 CSS 颜色，并在 `game check` 中报告字段路径与行号。`scenemodel.Build` 会将该配置块解析到 `Built.Environment.Lens`，`Environment.LensChain(frame)` 按固定顺序（镜头畸变、色差、暗角、颗粒）仅返回已启用的通道所对应的已编译 `*postfx.Chain` 与各通道 `[]core.Uniforms`，若未声明 `lens` 或所有通道均未启用则返回 `(nil, nil)`。与 `Environment.Antialiasing` 一样，渲染目标归调用方所有：在 GPU 上用 `postfx.View` 将 `scenemodel.Renderer` 的输出经过该效果链绘制；需要无头确定性输出时，回读帧并调用 `Chain.Reference`，由 `frame` 驱动颗粒的 `Frame` uniform；`frame` 会按 2^24 取模，使颗粒在超出 float32 uniform 能精确计数的最大帧号后仍持续变化（[postfx](postfx.md#镜头畸变色差与胶片颗粒)）。

## 地形对象

`version: 4` 场景中的 3D 对象可以通过 `terrain` 指向项目相对路径的 `.terrain.yaml` 或 `.terrain.yml` 文件（与 `mesh`、`model` 和 `gridMap` 互斥）：

```yaml
version: 4
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/island.terrain.yaml
        components:
          collider3d:
            version: 1
            shape: heightfield
```

- **运行时构建与渲染（`scenemodel`）**：`scenemodel.Build` 通过 `scenemodel.TerrainResolver`（`scenemodel.Assets` 已实现）调用 `world3d.LoadTerrainFS` 与 `render3d.TerrainMaterialFromDoc` 加载地形，构建分块 `world3d.TerrainLOD`，将内嵌的 `foliage` 图层散布为 `world3d.FoliageField`，并将结果保存在 `Built.Terrains` 中。`scenemodel.Renderer` 每帧使用 `render3d.GPUTerrainMaterial` 绘制可见的无缝地形区块（在完整 GPU 与 `NoGPUCompute` 配置下均支持权重混合、高度混合、三平面投影、场景光照、阴影、雾效与色调映射），并通过 `render3d.InstanceBuffer` 实例化绘制可见植被。
- **共享高度场物理碰撞**：`scenemodel.Assets` 同时实现了 `sceneformat.TerrainResolver`，且挂载在同一地形对象上的 `heightfield` 类型 `collider3d` 在省略 `terrain` 路径时会自动继承 `ObjectDoc.Terrain`，使渲染区块与物理碰撞共享同一个 `*world3d.Heightmap`。
- **编辑器 3D GPU 视口**：编辑器通过 `scenemodel.Renderer` 绘制场景中的地形对象；选中地形对象后，地形笔刷会直接绑定到该对象，每次笔刷落笔、撤销或重做都会实时更新 GPU 视口中受影响的区块、权重图与植被，无需重新打开场景。
- **校验与重构**：`game check` 会校验场景对象及覆盖中的 `terrain` 引用与其引用的地形资源，`game mv` 在移动地形文件时会自动改写场景中的 `terrain` 路径。

## 场景中的 3D 对象

场景对象可包含 `decal`、`particles3d`、`label3d`、`sprite3d` 与 `path3d` 记录。校验会检查项目相对资源路径、有限且非负的尺寸与范围、正数精灵帧网格、落在网格内的精灵播放范围与方向分段、支持的广告牌模式、标签的 `align` 与 `fit` 取值以及至少两个有限的路径点。路径使用带进出控制柄和倾斜的显式点，标签与精灵在文本中保存纹理/字体路径及广告牌设置，便于确定性工具处理。`scenemodel` 会构建并绘制 `decal` 记录（[场景贴花](scenemodel.md#场景贴花)）、`particles3d` 发射器，以及 `label3d` 与 `sprite3d` 记录（[场景标签与精灵](scenemodel.md#场景标签与精灵)）；`path3d` 曲线本身不会被绘制。要画出 `path3d` 曲线，可沿它扫掠 CSG 的 `shape: tube`，或 `mode: path` 的 `shape: polygon`（见 [CSG](world3d.md)）。

`particles3d` 对象会在运行时构建并绘制。每条 `particles3d` 记录需在 `file`（单个 `*.particles3d.yaml` 发射器，经 `scenemodel.Assets` 等 `Particles3DResolver` 加载并暴露于 `Built.Emitters3D` / `Built.Emitter3D`）与 `effect`（复合 `*.effect.yaml`，经 `EffectResolver` 加载并支持逐对象 `params`，暴露于 `Built.Effects3D` / `Built.Effect3D`）之间二选一。`autostart` 控制是否立即发射。游戏循环可调用 `Built.StepParticles`、`StartEmitter`、`StopEmitter`、`ClearEmitter` 和 `StopAndClearEmitter`，离线渲染可用固定步长调用 `SeekParticles` 获得确定性的时间点状态：跳转会把每个发射器和复合效果恢复为它的 `autostart` 状态，启动已停止的发射器会从那一刻起重新排定它的定时 `bursts`。每次推进和绘制都跟随对象的世界变换，使配置中的 `position` 与效果槽位偏移保持相对于节点，并将节点旋转与文件中的 `rotation` 组合。`scenemodel.Renderer` 在透明阶段（半透明网格部件和植被之后）绘制可见的活跃发射器与复合效果槽位：对不透明几何体执行深度测试但不写入深度，支持 `alpha`（每个发射器内按相机深度从后向前排序，并在不同发射器间按相机深度从远到近排序、同深度保持文档顺序）、`additive` 和 `premultiplied` 混合模式、翻页图集帧（flipbook）、实例化网格绘制通道（`drawPasses` 中的 `kind: mesh`，支持单个 `meshPath` 或带可选 `meshWeights` 权重的 `meshPaths` 多网格变体，受场景 `LightRig` 光照或按通道材质设为无光照）以及 3D `trail` 拖尾带与管状拖尾（`mode: ribbon` 或 `tube`），并将广告牌、网格实例/三角形与拖尾顶点数计入 `RenderStats`。即使 `RendererOptions.LinearOutput` 将场景渲染到线性 HDR 目标，材质基础色纹理仍保持 sRGB 解码。

`game check` 会解析场景对象及覆盖项引用的每个 `*.particles3d.yaml` 文件，并从项目根目录加载 `mesh` 形状的 `meshPath` 指向的模型；文件或模型格式错误或缺失时在对应的 `particles3d.file` 行报告。用 `game mv` 或在编辑器中移动该文件时，场景、预制体、覆盖项和嵌套对象中的 `particles3d.file` 都会随之改写，编辑器中已打开的场景也一样。

## 3D 在屏可见性通知器（`VisibleOnScreenNotifier3D`）

`VisibleOnScreenNotifier3D` 追踪 3D `Node` 的世界空间包围盒（取节点自身 `LocalBounds` 或显式设置的 `LocalBounds`）是否处于传入 `Update(cams ...*Camera)` 的任一相机视野内（也可通过 `UpdateView` 传入自定义视图投影矩阵）。可选的 `BeginDistance` / `EndDistance` 按相机距离约束可见性，`Margin` 在离开视野时提供单向迟滞带，防止位于视锥边界的对象反复抖动。状态在触发 `OnEnter` / `OnExit` 回调前即提交，确保重入回调看到一致状态且不会重复触发，稳态 `Update` 零堆分配。

## 虚拟相机与 Director

`game/camera` 提供类似 Cinemachine 的虚拟相机（`*camera.VirtualCamera`），由 `camera.Director` 统一调度并在每步将最终位姿写入 `*scene3d.Camera`：

- **优先级仲裁与 Solo**：用 `dir.Add(vcam, priority)` 注册虚拟相机，并用 `SetPriority`、`SetEnabled` 或 `Solo(vcam)` 动态切换优先级（`Active()` 返回当前胜出者，`NextActive` 返回下一顺位后备相机）；优先级相同时按 `Add` 顺序确定性裁决。
- **可中断过渡**：通过 `Director.DefaultBlend` 及 `SetBlendOverride` / `SetBlendOverrideByName` 配置 `BlendCut`、`BlendLinear`、`BlendSmooth`、`BlendEaseIn`、`BlendEaseOut`、`BlendEaseInOut`、任意 `resource.Interp`，或 `*resource.Curve` 等 `camera.BlendCurve`。在过渡中途被打断时，新过渡会直接从当前已混合的位姿平滑衔接，不会产生跳变。
- **3D 虚拟相机类型**：可包装 `scene3d` 控制器（`NewOrbit3D`、`NewFPS3D`、`NewThirdPerson3D`）、固定或朝向机位（`NewFixed3D`、`NewLookAt3D`）、样条轨道机位（`NewDolly3D`，支持 `math3d.Curve3D` 与 `camera.NewPath3D`，可选切线/朝向/固定姿态及目标跟随）、多目标取景（`NewGroup3D`，支持 `GroupFrameDistance`、`GroupFrameFOV`、`GroupFrameBoth` 及各自权重与半径）以及自定义回调（`NewFunc3D`）。
- **3D 边界约束（Confiner3D）**：使用轴对齐包围盒（`NewBoxConfiner3D`）、有向包围盒（`NewOrientedBoxConfiner3D`）或凸平面/凸包（`NewConvexConfiner3D` / `NewConvexHullConfiner3D`）对相机位置做钳位或平滑阻尼约束。
- **混合后脉冲震动与减弱动态效**：调用 `dir.Impulse(source, strength)` 触发可叠加的确定性噪声脉冲（可通过 `ImpulseSource.HasPosition` 与 `MaxDistance` 做距离衰减）。脉冲在相机混合之后叠加，并随 `Director.Assist`（`a11y.Assist`）、`Director.Scope`（`core.Scope.Env().ReduceMotion()`）或 `Director.ReduceMotion` / `ReducedMotionImpulseScale` 自动缩放。
- **场景组件与过场衔接**：在 `.scene.yaml` 中编写 `"vcam"` 与 `"vcam_trigger"` 组件并通过 `BuiltScene.BuildVCamDirector` 构建，`vcam` 的 `confiner` 对象会把相机限制在它缩放后的方盒、它的 `path3d` 点构成的凸包，或它的凸形 `collider3d` / `trigger3d` 之内；也可接入 `cutscene.TimelineTarget.Director` 与过场时间轴无缝交接控制权。

```go
cam3d := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3, Z: 8}, math3d.DegToRad(55), 16.0/9.0, 0.1, 200)
dir3d := camera.NewDirector3D(cam3d)
dir3d.DefaultBlend = camera.BlendDef{Duration: 400 * time.Millisecond, Style: camera.BlendEaseInOut}
dir3d.Confiner3D = camera.NewBoxConfiner3D(math3d.AABB{
	Min: math3d.Vec3{X: -12, Y: 1, Z: -12},
	Max: math3d.Vec3{X: 12, Y: 12, Z: 12},
})

heroOrbit := scene3d.NewOrbitController(math3d.Vec3{X: -2, Y: 1, Z: 1.5}, 5.5)
vOrbit := camera.NewOrbit3D("orbit", heroOrbit)
vArena := camera.NewGroup3D("arena_group",
	camera.GroupTarget3D{Pos: math3d.Vec3{X: -2, Y: 1, Z: 1.5}, Weight: 1, Radius: 1},
	camera.GroupTarget3D{Pos: math3d.Vec3{X: 3, Y: 1, Z: -2}, Weight: 1, Radius: 1},
)
dir3d.Add(vOrbit, 10)
dir3d.Add(vArena, 5)
dir3d.Snap()

// Switch to arena framing and add a decaying impact shake:
dir3d.SetPriority(vArena, 20)
hitSrc := &camera.ImpulseSource{Profile: camera.DefaultImpulseProfile(), Seed: 7}
dir3d.Impulse(hitSrc, 0.6)
dir3d.Step(16 * time.Millisecond)
```

![切换为竞技场群组取景前的 3D Orbit 相机画面](../../screenshots/virtual-cameras/action3d-before.png)

![在 Confiner3D 约束下混合到竞技场 Group 相机的 3D Director 画面](../../screenshots/virtual-cameras/action3d-after.png)
