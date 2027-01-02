---
title: render3d
description: 用光照、阴影、天空、雾、粒子和后处理绘制 PBR 网格。
group: 3D 与实时渲染
order: 97
---

`game/render3d` 提供 NSGo GPU 视图的网格缓冲、纹理与采样器、金属度-粗糙度 PBR 材质、方向光、聚光灯与点光源阴影贴图、相机 uniform、离屏渲染到纹理相机与多视口分屏渲染、距离雾与高度雾，以及 HDR 渲染目标与色调映射 pass，以及与后端无关、稳态零分配的 CPU 侧 3D 渲染管线与开发工具：视锥体裁剪、不透明/半透明绘制排序、自动实例化合批、带滞回防抖动的 LOD 选择、面向相机的公告板与 3D 条带拖尾、3D 调试线框与变换手柄（Gizmo）、帧性能分析器，以及移动端/桌面端 GPU 预算检查。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/render3d"
```

所有矩阵、包围盒、射线与视锥体均遵循 [math3d](math3d.md) 约定。若要在 3D `gpu.View` 上叠加绘制 2D 精灵批次与屏幕空间图层，参见 [`game/scene` 中的 `Overlay3D`](scene.md#3d-视图上的-2d-图层overlay3d)。

## 视锥裁剪、绘制排序、实例化与 LOD（`Queue`）

跨帧复用同一个 `Queue`，把当前帧的 `[]DrawItem` 传入 `Queue.Build(viewProj, camPos, items)`：

```go
queue := &render3d.Queue{
	LODHysteresis: 0.1, // 10% 滞回区间，防止边界处 LOD 反复闪烁
}

plan := queue.Build(cam.ViewProj(), cam.Pos, drawItems)

// 1. 提交不透明实例化批次（连续的 Mat4 变换切片）：
for _, batch := range plan.Batches {
	submitInstanced(batch.PipelineID, batch.MaterialID, batch.MeshID, batch.Transforms)
}
// 2. 严格按由远及近提交半透明绘制：
for _, draw := range plan.Transparent {
	submitDraw(draw)
}
```

`Queue.Build` 在单次稳态零分配流程中完成：

1. **视锥裁剪**：通过 `math3d.FrustumFromMat4NO` 提取六平面并剔除视锥外的 `WorldBounds`。`[-1, 1]` 形式对 OpenGL 风格的投影（`math3d.PerspectiveNO`、`math3d.OrthoNO`）是精确的，对 `[0, 1]` 投影是保守的，因此同一个队列两种都能用；`Queue.FrustumNO` 仅为源码兼容保留，不再生效。
2. **遮挡剔除**（可选）：设置了 `Queue.Occluder` 时，通过视锥但 `WorldBounds` 未通过 `OcclusionBuffer.TestAABB` 的项会被跳过，并计入 `RenderStats.Occluded`。见[遮挡剔除](#遮挡剔除occlusionbuffer)。
3. **带滞回与 Bayer 交叉淡入淡出的 LOD 选择**：结合相机距离与 `ProjectScreenRatio` 评估每个物体的 `LODs`（`[]LODLevel`，由精细到粗糙），按 `DrawItem.ID` 记忆上一帧级别（`SelectLOD`）；选中级别为 `Hidden` 的物体会被剔除（交叉淡入淡出时只绘制另一级的份额），在第 0 级隐藏的物体不投射阴影。镜头硬切时调用 `queue.ResetLODHistory()`。将 `Queue.LODCrossFade` 或逐级 `LODLevel.CrossFade` 设为 `(0, 0.5]` 即可启用 `SelectLODCrossFade`，在过渡带内输出相邻两级 `ResolvedDraw`，分别携带互补权重 `(1 - t, InvertDither: false)` 与 `(t, InvertDither: true)`，使重叠不透明网格在每个 4x4 Bayer 单元中无孔洞互补切分。
4. **不透明排序与实例化**：先按 `DrawItem.RenderOrder`（从 `scene3d.Node.RenderOrder` 传递）升序分层，再按 `(PipelineID, MaterialID, MeshID, Blend, 由近及远的视空间深度)` 排序以减少状态切换与早期深度过绘，并将同一 `RenderOrder` 内相邻同材质同网格项合并为 `InstanceBatch`（除非设置 `DisableInstancing`）。
5. **半透明排序**：将 `BlendAlphaBlend` 项放入 `plan.Transparent`，先按 `DrawItem.RenderOrder` 升序分层，再按视空间深度严格由远及近排序。两种排序都是稳定排序，键相同的绘制每帧都保持提交顺序。
6. **自定义排序钩子**：设置 `Queue.OpaqueSort` 或 `Queue.TransparentSort`（签名 `func(a, b ResolvedDraw) int`，遵循 `slices.SortFunc` 及 `DefaultOpaqueSort` / `DefaultTransparentSort` 约定）即可在稳态零分配的前提下替换默认比较器。`scenemodel.Renderer` 通过 `SetOpaqueSort` 与 `SetTransparentSort` 暴露其内部队列的排序钩子。

## 遮挡剔除（`OcclusionBuffer`）

`OcclusionBuffer` 是一个带最大深度金字塔的小型 CPU 深度缓冲。每个视角把大型静态遮挡物（墙、地板、建筑）光栅化进去一次，队列就会跳过被它们挡住的项。它绝不会剔除可见项：穿过近平面的包围盒，或用与光栅化时不同的视角测试的包围盒，一律视为可见。

```go
occ := render3d.NewOcclusionBuffer(0, 0) // 默认 128x72
walls := []render3d.Occluder{
	render3d.NewBoxOccluder(wallBounds, wallTransform),
	render3d.NewQuadOccluder(a, b, c, d, true),
	render3d.OccluderFromMesh(vertices, indices, transform),
}

// 每帧使用与队列相同的 viewProj：
occ.Clear()
occ.Rasterize(viewProj, walls...)
occ.BuildPyramid()
plan := queue.BuildWithOcclusion(viewProj, camPos, drawItems, occ)
```

使用 OpenGL 风格的 `[-1, 1]` 投影时设置 `OcclusionBuffer.DepthNO`，使近平面一致。遮挡物必须不透明，并且是封闭网格或双面网格；只有能完全挡住后方物体的网格才适合放进来。

## GPU 上的相机 uniform（`CameraBuffer`）

`CameraBuffer` 在 NSGo 的 `gpu.Device` 上保存一个相机的 uniform 缓冲区，并提供绑定组布局和绑定组，在 `CameraGroup`（第 0 组）上供顶点和片元着色器读取。`CameraWGSL` 声明与之匹配的数据块，3D 着色器把它放在开头，用 `camera.view_proj` 变换顶点：

```wgsl
struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;
```

`CameraUniform` 是这个数据块的内容（`NewCameraUniform(cam)` 从 `scene3d.Camera` 填充），`Encode` 不分配内存地写出 `CameraUniformSize`（208）字节。设备就绪后创建一次缓冲区，每帧录制绘制命令前上传相机，并在每条 3D 管线的 `Layouts` 中把 `Layout()` 放在 `CameraGroup` 位置：

```go
camBuf, err := render3d.NewCameraBuffer(cx, dev)
// ...
layouts := []*gpu.BindGroupLayout{render3d.CameraGroup: camBuf.Layout()}
pipe, err := dev.CreatePipeline(cx, gpu.PipelineDesc{Layouts: layouts /* 着色器、顶点缓冲区、深度 */})

// 每帧，在 gameloop.Loop.Draw 中：
camBuf.WriteCamera(&drawn)
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
```

参考测试通过 `gpu.NewSoftwareRenderer` 无头渲染同一个场景，分别使用在 `gameloop.Loop` 上环绕的透视相机和正交相机，并把每一帧与 `render3d/testdata/golden/camera_perspective.png` 和 `camera_orthographic.png` 比较；设置 `UPDATE_GOLDEN=1` 会重写这两张图。

## PBR 着色中的方向光、点光源与聚光灯（`LightRig`、`GPULightBuffer`）

`LightRig` 保存场景的线性 RGB 光照配置：一个 `AmbientLight`、一个可选的 `HemisphereLight`（双色天/地环境填充光）、最多 `MaxDirectionalLights`（4）个 `DirectionalLight`、最多 `MaxPointLights`（16）个 `PointLight`，以及最多 `MaxSpotLights`（8）个 `SpotLight`。它们在同一个 pass 里一起着色，因此一个场景可以同时有太阳、天地填充光、灯和手电筒。

- **`DirectionalLight`**：沿 `Direction` 传播的平行光（例如 `{Y: -1}` 表示竖直向下照向 `+Y` 表面；着色或打包时会自动归一化），包含线性 `Color` 与 `Intensity`。
- **`PointLight`**：位于 `Position` 的全向点光源，包含线性 `Color`、`Intensity` 和可选截止距离 `Range`。当 `Range > 0` 时，距离衰减采用 glTF `KHR_lights_punctual` 平滑窗函数 `max(min(1 - (d/Range)^4, 1), 0)^2 / max(d^2, 1e-4)`，在 `Range` 处平滑归零；`Range == 0` 时采用带下界保护的纯平方反比衰减 `1 / max(d^2, 1e-4)`（`PointLightAttenuation`）。
- **`SpotLight`**：位于 `Position`、沿 `Direction`（着色或打包时自动归一化）照射的 glTF `KHR_lights_punctual` 锥形光源，线性 `Color`、`Intensity` 与 `Range` 距离衰减和 `PointLight` 完全相同，再乘以半角 `InnerConeAngle` 与 `OuterConeAngle`（弧度，`0 <= inner < outer <= pi/2`）之间的角度衰减：内锥内为全强度，两锥之间为 `clamp(cos(angle) * angleScale + angleOffset, 0, 1)^2`，外锥外或光源背后为零（`SpotConeAttenuation`，`angleScale` 与 `angleOffset` 由 `SpotLight.ConeScaleOffset` 给出，`SpotLight.Attenuation` 返回距离与锥形的合并衰减）。`Validate` 拒绝为零的外锥角、超过 `pi/2` 的外锥角，以及不小于外锥角的内锥角。
- **`AmbientLight`**：各向同性的均匀线性环境填充光，按 `Ambient.Color * Ambient.Intensity * BaseColor` 叠加。
- **`HemisphereLight`**：沿 `Up`（零向量时默认 `+Y`）插值的双色天空/地面环境填充光，在 GPU 与 CPU 上按完全一致的公式 `mix(GroundColor, SkyColor, 0.5 * dot(N, up) + 0.5) * Intensity * BaseColor * ao` 叠加，可通过 `LightRig.Hemisphere`、`sceneformat` 的 `environment.hemisphere` 或 `light.kind: hemisphere` 配置。
- **`BlackbodyColor(kelvin)`**：温度为 `kelvin` 的普朗克（黑体）辐射体的线性 sRGB 色调（Rec. 709 原色，D65 白点），归一化为最大通道恰好为 1，用于乘进光源的 `Color`，以色温设定光色。它把普朗克定律与 CIE 1931 2 度标准观察者配色函数积分，将 XYZ 转为线性 sRGB 并把负通道截为 0，因此约 2000 K 以下蓝色为 0；2700 K 是暖色钨丝灯橙色，6500 K 接近白色，10000 K 及以上偏蓝。`kelvin` 被限制在 [1000, 40000]（NaN 视为 1000），结果是确定的。场景光源的 `light.temperature` 使用它。
- **`SpecularCut`**：方向光、点光源、聚光灯、面光源或 `ClusterLight` 不产生的高光（镜面反射与清漆反射）份额，取 0 到 1；场景光源以 `light.specular` 设置，默认 1，因此 `specular: 0` 即份额 1。这样的光源照常照亮表面的漫反射、光泽绒毛和次表面部分并投射阴影，但不留下高光，适合放在灯具、屏幕或火焰内部的光源（湿润或抛光的表面已经反射其发光网格），也适合补光。[路径追踪摄像机](#路径追踪摄像机渲染)在 CPU 和 GPU 上都遵循它，此时镜子和玻璃也不显示带 `radius` 或 `size` 的光源形状。光照贴图不含高光，因此不变；毛发和体积中的光散射也不变。

`GPULightBuffer` 将校验后的 `LightRig` 上传到 2480 字节（`LightUniformSize`）、16 字节对齐的 std140/WGSL uniform 缓冲区，并绑定到 `LightGroup`（第 1 组），归属于传入的 `*core.Scope`，支持通过 `LightBufferOptions.Retained` 在 GPU 设备丢失后自动恢复：

```go
rig := render3d.LightRig{
	Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.16, Y: 0.22, Z: 0.32}, Intensity: 0.22},
	Directional: []render3d.DirectionalLight{
		{Direction: math3d.Vec3{X: 0.55, Y: -0.8, Z: -0.45}, Color: math3d.Vec3{X: 1, Y: 0.96, Z: 0.9}, Intensity: 2.6},
	},
	Point: []render3d.PointLight{
		{Position: math3d.Vec3{X: 1.6, Y: 1.15, Z: 1.5}, Color: math3d.Vec3{X: 0.25, Y: 0.72, Z: 1}, Intensity: 9, Range: 6.5},
	},
	Spot: []render3d.SpotLight{
		{
			Position: math3d.Vec3{X: -1.8, Y: 3.6, Z: 1.2}, Direction: math3d.Vec3{X: 0.7, Y: -3.6, Z: -1.1},
			Color: math3d.Vec3{X: 1, Y: 0.72, Z: 0.38}, Intensity: 28, Range: 9,
			InnerConeAngle: math3d.DegToRad(14), OuterConeAngle: math3d.DegToRad(26),
		},
	},
}

lightBuf, err := render3d.NewLightBuffer(cx, dev, rig, render3d.LightBufferOptions{Label: "scene", Retained: true})
drawBuf, err := render3d.NewPBRDrawBuffer(cx, dev, nil, render3d.NewPBRDrawUniform(model, render3d.PBRMaterial{
	BaseColor: math3d.Vec3{X: 0.82, Y: 0.14, Z: 0.12},
	Metallic:  0.0,
	Roughness: 0.22,
}), true)
pipe, err := render3d.NewLitPBRPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), gpu.FormatDepth24Plus)

// 每帧：
_ = lightBuf.Update(frame.Device(), rig)
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
lightBuf.Bind(pass)
pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
mesh.Draw(pass)
```

自定义 3D 着色器只需在开头拼接 `CameraWGSL + LightWGSL`，即可访问 `@group(1) @binding(0) var<uniform> lights: LightRigUniform` 并调用可移植 WGSL 函数 `point_light_attenuation`、`spot_cone_attenuation`、`pbr_brdf`、`shade_pbr` 与 `linear_to_srgb`。`LitPBRWGSL` 将它们与 `MeshVertexLayout` 及位于 `PBRDrawGroup`（第 2 组）的逐绘制 `PBRDrawUniform` 组合为完整管线。

如果局部光源多于 rig 的容量，或者需要矩形面光源（`AreaLight` / `ClusterLightArea`），请在 `LightGroup` 上绑定 `ClusteredLightSystem` 来代替 `GPULightBuffer`：它上传同一个 rig，并加入任意数量的集群点光源、聚光灯和矩形面光源，使用同一个 BRDF 着色（[集群前向光照](#集群前向光照clusteredlightsystemclustergrid)）。

着色模型遵循 glTF 2.0 金属度-粗糙度 PBR（电介质 `F0 = 0.04`、Schlick 菲涅尔、Trowbridge-Reitz GGX 法线分布、高度相关 Smith-GGX 可见度项、能量守恒 Lambert 漫反射、感知粗糙度下限 `0.045`，以及 IEC 61966-2-1 线性到 sRGB 输出）。`EvaluatePBR`、`ShadePoint`、`PointLightAttenuation`、`SpotConeAttenuation` 与 `LinearToSRGB` 在 CPU 上实现完全一致的公式；`LightRig.AppendUniformData` 与 `LightUniforms.Encode` 零分配打包 uniform 块。测试逐像素比对 GPU 渲染结果与 CPU `ShadePoint`，覆盖完整能力与 WebGL 2 / GLES 3.0（`nsgotest.NoGPUCompute`）配置及 `Retained` 设备丢失恢复，并将光照场景与 `render3d/testdata/golden/lights_pbr_scene.png`、`lights_point_falloff.png` 和 `spot_lights_scene.png` 参考图比对。

## 距离雾与高度雾（`Fog`、`GPUFogBuffer`）

`Fog` 配置距离雾（`FogOff`、`FogLinear`、`FogExp`、`FogExp2`）、沿视线解析积分的指数高度雾（`HeightEnabled`、`HeightBase`、`HeightFalloff`、`HeightDensity`），或两者同时启用。`Color` 为线性 RGB（`math3d.Vec3`），`MaxOpacity` 将最终混合系数上限限制在 `(0, 1]`（为零时取 `1.0`）。两者同时启用时，透射率相乘：

```text
factor = clamp(1 - (1 - f_dist) * (1 - f_height), 0, MaxOpacity)
```

高度雾沿视线起点到表面的线段对垂直消光 `HeightDensity * exp(-HeightFalloff * (y - HeightBase))` 做解析积分，接近水平的视线改用四项泰勒展开，因此掠射与垂直视线都保持平滑，高处相机向下看也不会溢出。

`GPUFogBuffer` 持有 48 字节的 `FogUniforms` 块（`FogUniformSize`），可选 `Retained` 在设备丢失后恢复。两条带光照的管线都可以使用它：

- **光源**：`NewLitPBRFogPipeline` 编译 `LitPBRFogWGSL`，即上文 `LitPBRWGSL` 的光照，并在相机、光源与逐绘制组之后的 `FogGroup`（第 3 组）绑定雾缓冲。`GPUFogBuffer.Bind` 绑定到该组。
- **材质**：设置 `MaterialPipelineOptions.FogLayout` 后，`NewMaterialPipeline` 编译 `MaterialFogWGSL`，在相机与材质组之后的 `MaterialFogGroup`（第 2 组）绑定雾缓冲。雾在材质着色器色调映射之前混合线性辐射度，因此雾的颜色会随场景一起被色调映射。
- **材质阴影**（#3687）：把 `MaterialPipelineOptions.ShadowLayout` 设为 `DirectionalShadowMap.Layout()`，并在 `MaterialShadowGroup`（第 2 组）绑定 `DirectionalShadowMap.BindGroup()`，带纹理的 `GPUMaterial` 即可接收阴影贴图的阴影：着色器的主光改用阴影的光线方向（`DirectionalShadowConfig.Direction` 的反方向），保留 `DefaultMaterialLight` 的颜色与半球环境光，其直接光照项乘以 `sample_directional_shadow`。阴影强度为 0 时与无阴影管线绘制结果相同。雾、蒙皮与阴影共用第 2 组，因此 `ShadowLayout` 不能与 `FogLayout` 或 `SkinLayout` 同时使用；可以与 `VertexColors`、`LinearOutput` 和 `SampleCount` 同时使用。材质着色器没有模型矩阵，因此向阴影贴图绘制投射体时，请使用与材质通道绘制位置一致的模型矩阵。

```go
fog := render3d.Fog{
	Mode:          render3d.FogExp,
	Color:         math3d.Vec3{X: 0.62, Y: 0.72, Z: 0.86},
	Density:       0.03,
	MaxOpacity:    0.9,
	HeightEnabled: true,
	HeightBase:    2,
	HeightFalloff: 0.25,
	HeightDensity: 0.05,
}
fogBuf, err := render3d.NewGPUFogBuffer(cx, dev, fog, render3d.FogBufferOptions{Label: "fog", Retained: true})
pipe, err := render3d.NewLitPBRFogPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), fogBuf.Layout(), gpu.FormatDepth24Plus)
matPipe, err := render3d.NewMaterialPipeline(cx, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{
	DepthFormat: gpu.FormatDepth24Plus,
	FogLayout:   fogBuf.Layout(),
})

// 每帧：
_ = fogBuf.Update(frame.Device(), fog)
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
lightBuf.Bind(pass)
fogBuf.Bind(pass)
pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
mesh.Draw(pass)

pass.SetPipeline(matPipe)
pass.SetBindGroup(render3d.MaterialFogGroup, fogBuf.BindGroup())
gpuMat.Bind(pass)
gltfMesh.Draw(pass)
```

透视相机的视线从眼睛位置出发。正交相机的视线从相机平面上、表面所投影的那一点出发，因此雾随到该平面的距离增长，而不是随到相机位置的距离增长。着色器中由 `FogCameraWGSL` 的 `fog_camera_pos(world_pos)` 计算这个起点，CPU 上由 `FogCameraPos(cameraUniform, worldPos)` 计算同一个点。

- **CPU 参考实现**：`Fog.Factor(camPos, worldPos)` 与 `Fog.Apply(color, camPos, worldPos)` 计算与着色器相同的公式，`camPos` 为 `FogCameraPos` 给出的视线起点。`Fog.Validate` 以 `ErrInvalidFog` 拒绝非有限值或越界字段，`Fog.Sanitized` 将其替换为安全默认值。`AppendFogUniforms` 打包 uniform 块时不分配内存。
- **自定义着色器**：前置 `FogWGSL` 获得 `Fog` 结构体、`fog_factor(cam_pos, world_pos, fog)` 与 `apply_fog(color, cam_pos, world_pos, fog)`，再前置 `FogBindingWGSL`（第 3 组）或 `MaterialFogBindingWGSL`（第 2 组）声明绑定，并在 `CameraWGSL` 之后前置 `FogCameraWGSL` 获得视线起点。`FogWGSL` 本身不声明绑定，因此着色器也可以把 `Fog` 嵌入自己的 uniform 块。

参考测试在软件 GPU 与 `nsgotest`（`full` 与 `nsgotest.NoGPUCompute` 配置）上，将渲染像素与经 `Fog.Apply` 混合后的 `ShadePoint` 和 `EvaluateMaterial` 结果对比，覆盖正交相机、`Update`、`Retained` 设备丢失与作用域释放，并与 `render3d/testdata/golden/fog_linear_distances.png` 和 `fog_height.png` 对比。

## 天空盒与基于图像的照明（`Cubemap`、`SkyboxPipeline`、`GPUIBLBuffer`）

`render3d` 提供六面立方体贴图（`Cubemap`、`GPUCubemap`）、全屏三角形背景天空盒（`SkyboxPipeline`）以及分离求和的基于图像的照明（`IrradianceSH`、`PrefilterEnvironment`、`GenerateBRDFLUT`、`EnvBRDFApprox`、`GPUIBLBuffer`、`IBLWGSL`、`LitPBRIBLWGSL`），可在所有 NSGo GPU 后端上运行，包括 WebGL 2 与 OpenGL ES 3.0（`NoGPUCompute`）。

可从六张贴图（`CubemapFromImages`）、等距柱状全景图（`CubemapFromEquirectangular`；常见的 PNG 或 JPEG 全景图传 `srgb = true`）或程序化三段天空（`GradientSkyCubemap`）构建 `Cubemap`，在 CPU 上烘焙 L2 球谐漫反射辐照度与 GGX 预过滤镜面 mip 链后再上传到 GPU：

```go
env, err := render3d.GradientSkyCubemap(zenith, horizon, ground, 64)
sh, err := render3d.ComputeIrradianceSH(env)
prefilter, err := render3d.PrefilterEnvironment(env, render3d.PrefilterOptions{
	BaseSize:    64,
	MipLevels:   5,
	SampleCount: 64,
})

skyCube, err := render3d.UploadCubemap(cx, dev, env, render3d.CubemapUpload{Label: "sky", Retained: true})
prefCube, err := render3d.UploadCubemap(cx, dev, prefilter, render3d.CubemapUpload{Label: "ibl", Retained: true})

skyPipe, err := render3d.NewSkyboxPipeline(cx, dev, render3d.SkyboxPipelineDesc{
	ColorFormat: dev.SurfaceFormat(),
	DepthFormat: gpu.FormatDepth24Plus,
	Retained:    true,
})
skyGroup, err := skyPipe.BindCubemap(cx, skyCube)

iblBuf, err := render3d.NewGPUIBLBuffer(cx, dev, prefCube, render3d.NewIBLUniform(sh, prefCube, 1.0), render3d.IBLBufferOptions{Label: "ibl", Retained: true})
pipe, err := render3d.NewLitPBRIBLPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), iblBuf.Layout(), gpu.FormatDepth24Plus)

// 每帧：先在 IBLGroup（第 3 组）绑定 IBL 缓冲绘制不透明受光网格，再绘制天空盒，跳过它们覆盖的像素：
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
lightBuf.Bind(pass)
iblBuf.Bind(pass)
pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
mesh.Draw(pass)
skyPipe.WriteCamera(cam)
skyPipe.Draw(pass, skyGroup)
```

- **深度与平移无关**：`NewSkyboxUniform` 去除相机平移分量，使天空盒随观察者移动始终处于无限远。`SkyboxWGSL` 使用 `@builtin(vertex_index)` 绘制单个全屏三角形（不需要顶点缓冲），深度为 `1.0`，即远平面，配合 `CompareLessEqual` 与 `DepthWrite: false`：在不透明几何之后绘制时只着色未被覆盖的像素，不会覆盖比远平面更近的任何几何。
- **带环境光照的受光 PBR**：`LitPBRIBLWGSL` 是在 `LitPBRWGSL` 基础上加入 `evaluate_ibl`：在编码为 sRGB 之前，把球谐漫反射辐照度与预过滤镜面反射加到直接光照上。环境提供环境光项时，请把 `LightRig` 的环境光设为零。IBL 与雾都使用第 3 组（`IBLGroup` 与 `FogGroup`），这是所有后端都保证的四个绑定组中的最后一个，因此一条受光管线只能二选一。
- **自定义着色器**：在着色器前拼接 `IBLWGSL`（第 3 组）或 `IBLWGSLForGroup(group)`，并调用 `evaluate_ibl(normal, view_dir, base_color, metallic, roughness, ao)`。漫反射项计算 9 个预卷积 L2 球谐系数（`evaluate_irradiance_sh`），镜面项按 `roughness * ibl.max_lod` 采样预过滤立方体贴图并乘以 Karis 解析拟合 `env_brdf_approx`（`EnvBRDFApprox`）。需要 2D 查找表的着色器可以用 `GenerateBRDFLUT` 或 `GenerateBRDFLUTWithSamples` 烘焙分离求和 GGX 表。
- **缓冲、校验与内存**：`GPUIBLBuffer` 与 `GPULightBuffer`、`GPUFogBuffer` 一致：`Update(dev, u)` 写入新参数，`Bind` 绑定到 `IBLGroup`，`ByteSize` 报告其 uniform 缓冲供 `RenderStats` 统计，各立方体贴图则由 `GPUCubemap.ByteSize` 报告。`IBLUniform.Validate` 拒绝非有限的球谐系数，以及非有限或为负的强度与最大 LOD，返回 `ErrInvalidIBL`。
- **高动态范围环境与 `.hdr` / `.exr` / UltraHDR 加载（`HDRCubemap`、`UploadCubemapHDR`）**：`Cubemap` 每通道 8 位（`RGBA8Unorm` 或 `RGBA8UnormSRGB`），会将大于 1 的辐射度截断。若需保留大于 1.0 的物理高光，请使用存储线性 `float32` RGB 六面与 mip 的 `HDRCubemap`：可用 `CubemapFromHDR`（或 `DecodeHDR` / `EncodeHDR` / `DecodeEXR` / `DecodeUltraHDR` / `DecodeUltraHDRBytes` / `DecodeUltraHDRWithOptions` 配合 `CubemapFromHDREquirectangular`）直接加载 Radiance `.hdr`（RGBE）、扫描线 OpenEXR `.exr` 或 ISO 21496-1 / Adobe GainMap UltraHDR JPEG 等距柱状全景图（`DecodeHDR` 按魔数识别 OpenEXR、按 JPEG SOI 识别 UltraHDR GainMap JPEG，`IsUltraHDR` 无需解码像素即可检测增益图容器；`DecodeEXR` 读取 HALF 或 FLOAT 的 `R`、`G`、`B` 通道，支持 NONE、RLE、ZIPS、ZIP 与 PIZ 压缩，遇到其他特性时返回指明该特性的错误；`DecodeUltraHDR` 解析 XMP `hdrgm:*` 标量/`rdf:Seq` 或 ISO/TS 21496-1 APP2 二进制元数据，并通过 MPF 或容器目录提取次级增益图 JPEG 以重建线性 HDR 辐射度），也可转换浮点 DDS 容器（`DDSImage.ToHDRImage` / `DDSImage.ToHDRCubemap`），用 `GradientSkyHDRCubemap` 或 `ProceduralSkyHDRCubemap`（`ProceduralSky`：可配置 `Top`/`Horizon`/`Ground` 颜色、`Curve`、`Rotation` 及朝向 `-SunDir` 的叠加 HDR 太阳圆盘）生成程序化 HDR 天空，或用 `HDRCubemapFromCubemap` 提升 LDR 立方体贴图。随后用 `ComputeIrradianceSHHDR` 与 `PrefilterEnvironmentHDR` 烘焙 HDR 漫反射辐照度与预过滤镜面贴图，并通过 `UploadCubemapHDR` 上传为 `gpu.FormatRGBA16Float` 的 `GPUCubemap`（超过 `65504` 的值截断以保持半精度有限值；仅在设备不支持 `FormatRGBA16Float` 时回退到 `RGBA8Unorm`）。将 HDR 场景与天空盒渲染到 `HDRTarget` 后交给 `ToneMapPass`（例如 `ToneMapNeutral`）解析；若需直接把 HDR 天空盒画到 LDR 目标，可启用 `SkyboxPipelineDesc.ToneMap`（`SkyboxToneMapWGSL`）执行 Reinhard 与 gamma 2.2 编码。
- **带 IBL 的纹理 glTF PBR 材质（`NewMaterialIBLPipeline`、`MaterialIBLWGSL`）**：`NewMaterialIBLPipeline` 将 `CameraGroup`（第 0 组）、位于 `MaterialGroup`（第 1 组）的纹理 glTF `GPUMaterial`（基础色、金属度-粗糙度、切线空间法线、遮蔽与自发光五张贴图，以及透明裁剪/混合和双面法线翻转）与位于 `MaterialIBLGroup`（第 2 组）的 `GPUIBLBuffer` 组合在一起。设置 `MaterialIBLPipelineOptions.LinearOutput`（`MaterialIBLLinearWGSL`）可将未截断的线性 HDR 辐射度输出到 `HDRTarget` 再交给 `ToneMapPass`；`EvaluateMaterialIBL` 提供与之匹配的纯 Go CPU 参考实现。
- **CPU 参考实现与设备丢失恢复**：`EvaluateIBL` 与 `EvaluateIBLHDR` 在 CPU 上匹配 `evaluate_ibl`，`ShadePoint` 加 `EvaluateIBL` 匹配 `LitPBRIBLWGSL`，`EvaluateMaterialIBL` 匹配 `MaterialIBLWGSL`。在 `CubemapUpload`、`SkyboxPipelineDesc`、`IBLBufferOptions` 与 `MaterialIBLPipelineOptions` 上设置 `Retained: true` 后，设备丢失时 NSGo 会恢复纹理、采样器、管线与 uniform 缓冲；请在 `OnReady` 中调用 `SkyboxPipeline.SetDevice(dev)`，并把新设备传给 `GPUIBLBuffer.Update`。
- **运行时天空盒与环境控制（`IrradianceSH.Rotate`、`GroundedSkyboxParams`）**：`SkyboxUniform` 新增 `BackgroundBlurriness`（`[0, 1]`，经 `EffectiveLOD` 平滑映射到立方体贴图 mip 级）、`BackgroundIntensity`（独立缩放背景辐射度，不影响 PBR IBL 光照）、运行时 `Rotation`（与 `IBLUniform.Rotation`、`ProbeIBLUniform.SkyRotation` 一起在 GPU 上逆旋转采样方向，配合 `IrradianceSH.Rotate(q)` 的精确 L2 Wigner-D 球谐旋转，使天空盒、镜面 IBL 与漫反射辐照度零立方体贴图分配地同步 60 FPS 旋转），以及可选的 `GroundedSkyboxParams{Height, Radius, Center}`（CPU 参考 `ProjectGroundedSkyboxDirection`），将下半球射线（`dir.y < 0`）与虚拟地面 `y = Center.Y` 求交并重投影到以 `(Center.X, Center.Y + Height, Center.Z)` 为球心的穹顶，同时支持透视/正交相机与 `ReversedZ`。`sceneformat` 提供 `environment.backgroundBlurriness`、`environment.backgroundIntensity` 与 `environment.sky.groundProjection`，并接入 `scenemodel.Renderer` 的 `SetBackgroundBlurriness`、`SetBackgroundIntensity`、`SetEnvironmentRotation`、`SetSkyboxRotation` 与 `SetGroundedSkybox`。
- **参考渲染测试**：无头软件 GPU 测试将网格后方的天空盒以及 2×2 金属度/粗糙度球体与 `render3d/testdata/golden/skybox_scene.png` 和 `ibl_spheres.png` 对比，并在 `.hdr` 解码的 `FormatRGBA16Float` HDR 环境与天空盒下用全部五张 glTF PBR 贴图渲染 Khronos `DamagedHelmet`（经 `ToneMapNeutral` 解析，参考图位于 `render3d/testdata/damagedhelmet/reference_ibl.png`，缺少 CC-BY-NC-4.0 素材目录时自动跳过；设置 `UPDATE_GOLDEN=1` 可重写），验证 HDR 镜面高光明显亮于 LDR 截断环境、CPU 参考一致性、远平面内侧几何可见性、保留资源设备丢失恢复，以及完整能力与 `nsgotest.NoGPUCompute` 两种配置。

## 反射探针与光照探针（`ReflectionProbeSet`、`LightProbeVolume`、`GPUProbeIBLBuffer`）

`render3d` 在现有的 `Cubemap`、`GPUCubemap`、`PrefilterEnvironment` 与 `IrradianceSH` 基础上扩展了随空间变化的局部反射与插值漫反射间接光照，并通过 `IBLGroup`（第 3 组）接入 `LitPBRWGSL`，使金属度、粗糙度、自发光、`LightRig` 直接光、逆转置法线矩阵与 sRGB 输出在一次绘制中协同工作，兼容包括 WebGL 2 与 OpenGL ES 3.0（`NoGPUCompute`）在内的所有后端。

```go
var probes render3d.ReflectionProbeSet
room := &render3d.ReflectionProbe{
	ID:            "hall",
	Position:      math3d.Vec3{X: 0, Y: 1.5, Z: 0},
	BoxMin:        math3d.Vec3{X: -6, Y: 0, Z: -6},
	BoxMax:        math3d.Vec3{X: 6, Y: 4, Z: 6},
	BlendDistance: 1.5,
	BoxProjection: true,
}
probes.Add(room)

// 加载时或按需烘焙（仅运行时存在；重烘焙会自动关闭旧的 GPUCubemap）：
render3d.BakeReflectionProbeGPU(cx, dev, room, render3d.ProbeBakeOptions{
	Size:       64,
	ClearColor: core.RGB(0x101824),
	SRGB:       false, // RGBA8Unorm 目标；设为 true 则使用 RGBA8UnormSRGB
	Prefilter:  render3d.PrefilterOptions{BaseSize: 64, MipLevels: 5, SampleCount: 64},
}, func(pass *gpu.RenderPass, face gpu.CubeFace, faceCam render3d.CameraUniform) {
	camBuf.Write(faceCam)
	drawStaticRoom(pass)
}, func(err error) {
	// 全部六个面的回读完成后在引擎 goroutine 上异步调用。
})

// 为动态物体烘焙三维 IrradianceSH 光照探针网格：
grid, _ := render3d.NewLightProbeGrid(roomBounds, 4, 2, 4)
_ = grid.Bake(16, sampleRoomRadiance)
lightProbes := &render3d.LightProbeVolume{Grid: grid, FallbackSH: skySH}

// 在 IBLGroup（第 3 组）绑定逐物体探针 IBL 缓冲并接入 LitPBRWGSL：
probeIBL, _ := render3d.NewGPUProbeIBLBuffer(cx, dev, render3d.ProbeIBLBufferOptions{Label: "hero-ibl"})
pipe, _ := render3d.NewLitPBRProbeIBLPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), probeIBL.Layout(), gpu.FormatDepth24Plus)

// 每帧随移动物体更新：
_ = probeIBL.UpdateForPoint(dev, heroPos, &probes, lightProbes, skyPrefCube, 1.0)
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
lightBuf.Bind(pass)
pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
probeIBL.Bind(pass)
heroMesh.Draw(pass)
```

- **局部反射选择、视差投影与平滑混合**：`ReflectionProbeSet.SelectReflectionProbes` 按 `Priority`、基于 `BlendDistance` 的平滑步进权重 `Influence`（`ReflectionProbeBox` 为轴对齐包围盒，`ReflectionProbeSphere` 为内切球/椭球）与体积，选取最多两个覆盖当前世界坐标的就绪探针（已启用、已烘焙且非 `Dirty`），返回总和为 1 的归一化权重 `(Weight0, Weight1, SkyWeight)`。开启 `BoxProjection: true` 的探针分别通过 `BoxProjectDirection`（`box_project_dir`）或 `SphereProjectDirection`（`sphere_project_dir`）将反射方向投影到 `[BoxMin, BoxMax]`。未烘焙、标记为 `Dirty` 或禁用的探针会在选择时跳过；缺失探针槽位或 `nil` 天空会绑定 1×1 黑色 `(0, 0, 0, 255)` 回退立方体贴图，保证 CPU `EvaluateProbeIBL` 与 GPU `LitPBRProbeIBLWGSL` 结果严格一致。场景文件（`version: 4`）通过 `reflectionProbe`（支持 `shape: box | sphere` 与捕获裁剪距离 `clipNear` / `clipFar`）配置立方体贴图探针，通过 `planarReflectionProbe`（`size`、`clipOffset`、`resolutionScale`、`intensity`、`roughness`、`fresnelPower`、`tint`、`baseColor`、`opacity`）配置实时平面反射探针，由 `scenemodel.Renderer` 经 `PlanarReflectionPass` 自动捕获与绘制。
- **光照探针（`LightProbe`、`LightProbeGrid`、`LightProbeVolume`、`TetrahedralProbeVolume`）**：存储 `IrradianceSH` 球谐系数（由 `ComputeIrradianceSH` 或 `ComputeIrradianceSHFromFunc` 烘焙，并支持 `Add`、`Scale`、`Lerp`）。`LightProbeGrid.Sample` 做三线性插值，`LightProbeVolume.SampleLightProbes` 将散点 `LightProbe`（可选有限 `Radius`）平滑混合到网格或 `FallbackSH` 上。针对不规则探针布点（门口/室内密集、室外稀疏），`NewTetrahedralProbeVolume` / `BuildTetrahedralProbeVolume` 使用纯 Go 三维 Bowyer-Watson Delaunay 四面体剖分与空间网格种子加速 O(1) 四面体漫步查询（`Query`、`SampleSH`、`SampleSHWithNormal`、`SampleIrradiance`），在凸包内进行 C0 连续的重心 L2 球谐插值、在凸包外进行 C0 连续的最近点投影，并通过墙体背面有效性权重与法线偏置消除薄墙漏光，同时提供带版本号的确定性 YAML 持久化（`SaveYAML`、`LoadTetrahedralProbeVolumeYAML`、`LoadTetrahedralProbeVolumeFS`、`TetrahedralProbeVolumeDoc`）；`scenemodel.TetrahedralProbeSet` 与 `SampleDynamicObjectLightProbes` 将其接入动态物体运行时采样并可回退到 `Built.SampleLightProbes`。所有探针类型均校验数量、索引与非有限坐标，不会 panic。
- **异步 GPU 烘焙与渲染目标格式**：`BakeReflectionProbeGPU` 使用 `ProbeFaceCamera` 将六个面渲染到临时的 `FormatRGBA8Unorm`（`SRGB: false`）或 `FormatRGBA8UnormSRGB`（`SRGB: true`）配 `FormatDepth24Plus` 离屏渲染目标中，通过 `gpu.Device.ReadTexture` 异步回读六个面，翻转行序至标准立方体贴图方向，使用 `PrefilterEnvironment` 预过滤粗糙度 mip 链，经 `UploadCubemap` 上传，关闭旧的 `probe.GPUCubemap`，并在引擎 goroutine 上回调 `onDone`。`BakeReflectionProbe` 提供对应的 CPU 采样烘焙路径。
- **仅运行时数据**：反射探针立方体贴图与光照探针球谐烘焙均属于运行时缓存，在加载时或按需生成，不会持久化到文本场景文件中。
- **烘焙立方体贴图文件**：`EncodeCubemapHDR` / `DecodeCubemapHDR` 以 Radiance 长条保存 `HDRCubemap` 的基础层级，`EncodeCubemapKTX2` / `DecodeCubemapKTX2` 则以 RGBA16F 或 RGBA32F KTX2 立方体贴图保存其完整 mip 链。场景的 `reflectionProbe.cubemap` 两者皆可：`scenemodel` 在加载 `.hdr` 探针时按 `scenemodel.PrefilterReflectionProbe` 的默认参数预过滤，离线烘焙工具可据此写出相同的 mip 链；`.ktx2` 探针的各 mip 则原样作为各粗糙度层级使用。
- **自定义着色器与 HDR**：在着色器前拼接 `ProbeIBLWGSL`（`IBLGroup`）或 `ProbeIBLWGSLForGroup(group)`，并调用 `evaluate_probe_ibl(world_pos, normal, view_dir, base_color, metallic, roughness, ao)`。多个逐物体 `GPUProbeIBLBuffer` 可通过 `ProbeIBLBufferOptions.Layout` 共享同一个 `ProbeIBLBindGroupLayout`，搭配 `HDRTarget` 时可使用 `NewLitPBRProbeIBLPipelineWithOptions` 并设置 `LinearOutput: true`。`ShadePoint` 加 `EvaluateProbeIBL`（再经 `LinearToSRGB`）与 `LitPBRProbeIBLWGSL` 在 CPU 上逐像素对应。

## 网格缓冲（`Mesh`、`GPUMesh`）

`Mesh` 是 CPU 上的三角形列表几何体：`Positions`（必填）、`Normals` 与 `UVs`（各自为空或与顶点一一对应）以及 `Indices`（非索引网格留空）。这些字段与 glTF 图元的 `Positions`、`Normals`、`TexCoords0`、`Indices` 类型相同，正面按逆时针环绕，与 glTF 和 [math3d](math3d.md) 一致。`UploadMesh` 校验网格后，在 [NSGo GPU 视图](https://github.com/nsgo-dev/nsgo/blob/main/docs/architecture/gpu.md) 的 `gpu.Device` 上创建顶点缓冲，带索引时再创建索引缓冲。缓冲归属于传入的作用域，作用域销毁或调用 `GPUMesh.Close` 时释放：

```go
gpu.View(cx, gpu.ViewProps{
	DepthFormat: gpu.FormatDepth24Plus,
	OnReady: func(dev *gpu.Device) {
		if mesh == nil { // 设备丢失后 OnReady 会再次运行，此时 NSGo 已经恢复了保留的缓冲
			mesh, err = render3d.UploadMesh(cx, dev, render3d.Mesh{
				Positions: prim.Positions,
				Normals:   prim.Normals,
				UVs:       prim.TexCoords0,
				Indices:   prim.Indices,
			}, render3d.MeshUpload{Label: "crate", Retained: true})
		}
		pipe, err = dev.CreatePipeline(cx, gpu.PipelineDesc{
			Vertex:        gpu.ShaderStage{Module: shader, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: shader, EntryPoint: "fs_main"},
			VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
			DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLess},
			Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat()}},
		})
	},
	OnFrame: func(frame *gpu.Frame) {
		pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
		pass.SetPipeline(pipe)
		mesh.Draw(pass) // 或者 mesh.Bind(pass) 后自行调用 DrawIndexedInstanced
		pass.End()
		frame.Submit()
	},
})
```

所有网格共用同一种交错的小端布局，每个顶点 32 字节，因此一条管线可以绘制任意网格；缺少的法线或 UV 写为零：

| 属性 | `@location` | 格式 | 偏移 |
| --- | --- | --- | --- |
| 位置 | 0（`MeshPositionLocation`） | `float32x3` | 0 |
| 法线 | 1（`MeshNormalLocation`） | `float32x3` | 12 |
| UV | 2（`MeshUVLocation`） | `float32x2` | 24 |

网格最多 65,535 个顶点时索引写为 `uint16`，超过则写为 `uint32`，因此 `uint16` 缓冲里永远不会出现 WebGL 2 始终视为图元重启的索引 0xFFFF；索引数据按 WebGPU 的要求补零到 4 字节的倍数。这里只使用 GPU 视图所有后端都接受的格式：macOS 与 iOS 的 Metal、Windows 的 Direct3D 11、Linux 的 OpenGL 3.3、Web 的 WebGPU 或 WebGL 2、Android 的 OpenGL ES 3.0。本包的测试在无界面 `nsgotest` 的软件设备上绘制网格，分别使用完整能力和 WebGL 2 与 OpenGL ES 3.0 后端的能力（`nsgotest.NoGPUCompute`）；在各硬件后端上的绘制目前还没有自动化测试覆盖。

- `Mesh.Validate` 拒绝空网格、与顶点数不符的属性数、非有限值、不完整的三角形、越界索引以及非法的 `Groups`（负 `MaterialIndex`、未按三角形对齐的 `Start`/`Count` 或超出元素总数的区间）；所有错误都包装 `ErrInvalidMesh`，网格无效时 `UploadMesh` 不会创建任何缓冲。
- `Mesh` 即 `pkg/mesh3d` 的 `mesh3d.Mesh`，法线、切线、细分以及 CPU 几何工具（`MergeMeshes`、`WeldVertices`、`Transform`、`Center`、`BoundingSphere`、`ToNonIndexed`、`FlipWinding`——完整保留 `UV2s`、`Colors`、`LinearColors`、`Tangents`、`ExtraUVs`、`ExtraColors`、`Custom` 与 `Groups`，并在 `render3d` 中重新导出 `render3d.MergeMeshes` 与 `render3d.MeshGroup`）也在该包中，它不链接任何 GPU 或音频代码，只构建网格的烘焙器或服务器应导入 `mesh3d` 而非 `render3d`。`MeshIndexFormat` 返回 `Mesh.AppendIndexData` 写出的索引宽度，`Mesh.Uses32BitIndices` 报告是否为 32 位。
- `Mesh.Groups`（及 `ColoredMesh.Groups`）把单个缓冲划分为多个按材质区分的绘制区间，无需拆分顶点/索引缓冲。`GPUMesh` 与 `GPUColoredMesh` 提供防御性拷贝的 `Groups()`、自动截断长度的 `DrawRange(pass, first, count)`、`DrawGroup(pass, groupIdx)`、`DrawRangeInstanced(pass, first, count, instanceCount)` 以及 `DrawGroupInstanced(pass, groupIdx, instanceCount)`。
- `Mesh.AppendVertexData` 与 `Mesh.AppendIndexData` 把缓冲字节写入调用方持有的切片，容量足够时不分配内存，可用于通过 `Device.WriteBuffer` 或环形缓冲流式更新几何体。它们不做校验：请先调用 `Mesh.Validate`，无效网格写出的字节没有定义。
- `MeshUpload.Retained` 会保留一份 CPU 副本，设备丢失后 NSGo 重建缓冲，同一个 `GPUMesh` 可以继续绘制，因此保留的网格只需像示例那样上传一次；如果在 `OnReady` 里重新上传网格，则不必开启。
- 网格不是 `Valid` 时（上传失败得到 nil、已关闭、作用域已销毁，或设备丢失时没有保留），`GPUMesh.Draw` 与 `GPUMesh.Bind` 不记录任何命令，因此不会用之前网格留下绑定的缓冲去绘制。
- `GPUMesh.Bounds` 是物体空间包围盒，变换后即为 `DrawItem.WorldBounds`；`GPUMesh.ByteSize` 是占用的显存，用于 `RenderStats` 与预算。

## 纹理与采样器（`GPUTexture`、`GPUSampler`）

`UploadTexture` 把任意 Go `image.Image`（包括非零原点的子图像）转换为非预乘 RGBA8（`PixelBufferFromImageRGBA8`；`*image.NRGBA` 即使 alpha 为 0 也会按原字节复制，保证法线/金属度等数据贴图不被破坏）并上传到 `gpu.Device`，返回归属于作用域的 `GPUTexture`。`UploadTexturePixels` 直接上传原始 `PixelBuffer` 字节，支持 `FormatRGBA8Unorm`、`FormatRGBA8UnormSRGB`、`FormatRG8Unorm`、`FormatR8Unorm` 与浮点格式（见下文），并支持自定义行步长 `Stride`：

```go
texLayout, err := render3d.TextureBindingLayout(cx, dev)
albedo, err := render3d.UploadTexture(cx, dev, img, render3d.TextureUpload{
	Label:    "crate-albedo",
	SRGB:     true, // 颜色贴图采样时解码 sRGB 到线性空间；法线/金属粗糙度等数据贴图保持 false
	Mipmaps:  true, // 在 CPU 上按面积加权盒式滤波生成各级 mip（sRGB 在线性光下滤波）并逐级上传
	Retained: true, // 设备丢失后与保留的采样器一起自动恢复
})
samp, err := render3d.NewGPUSampler(cx, dev, render3d.SamplerLinearRepeat())
bg, err := render3d.BindTexture(cx, dev, texLayout, albedo, samp)

// 在 OnFrame 中与 CameraGroup（group 0）配合绑定：
pass.SetBindGroup(1, bg)
mesh.Draw(pass)
```

- **Mipmap 链**：开启 `TextureUpload.Mipmaps` 会在 CPU 上生成面积加权盒式滤波的 mipmap 链（`SRGB` 为 true 时在线性光下求平均，避免暗边）并通过 `Device.WriteTextureMip` 逐级上传；可用 `TextureUpload.MaxMipLevels` 限制层数。开启 `TextureUpload.GPUMipmaps` 会分配带 `TextureRenderAttachment` 用途的 mip 链，在设备支持 `Features.MipmapGeneration` 时交由 `Device.GenerateMipmaps` 生成（否则在整图上传/更新时回退到 CPU 降采样，在 `GPUTexture.UpdateRegion` 和 `GPUTexture.GenerateMipmaps` 时走全屏 2×2 GPU 降采样通道）。对于预滤波或自定义 mip 链（例如重归一化法线 mip），`UploadTextureMips` 会按 `gpu.MipSize` 校验各级尺寸并原样上传调用方提供的全部 `PixelBuffer`。对 alpha 测试的纹理设置 `TextureUpload.AlphaCoverageCutoff`（材质的取值由 `MaskCoverageCutoff` 给出），CPU 生成的每一级 alpha 都会被缩放，直到其双线性过滤后的 alpha 通过阈值的比例与第 0 级一致，使树叶、栅栏这类细小的镂空细节不会随距离消失；即使开启 `GPUMipmaps` 也会在 CPU 上生成这条 mip 链，`UploadGLTFMaterials`、`UploadGLTFUnlitMaterial` 与 `scenemodel` 会为 `MASK` 材质的基础色贴图设置它。
- **KTX2 纹理**：`LoadKTX2` 上传 `game assets` 和 `game tex` 写出的那种 2D KTX2 文件，包括它含有的每一级 mip，保持其 sRGB 或线性格式（也可通过 `KTX2Upload.ColorSpace` 设为 `KTX2ColorSpaceAuto`、`KTX2ColorSpaceSRGB` 或 `KTX2ColorSpaceLinear` 强制指定），并返回绘制它所用的采样器：即 `KTX2Upload.Sampler`，其过滤方式按文件的 `game.filter` 键（`KTX2FilterKey`）设置，这个键由图片[导入设置附属文件](cli.md#资源旁的导入设置)的 `filter` 写入，因此 `nearest` 让像素画清晰锐利，`linear` 则做混合。BasisLZ、Zstandard 和 ZLIB 超压缩的层级会先解压。BC1、BC3、BC7、ETC2 RGB8 与 RGBA8 以及 ASTC 4x4 层级（包括 `astcenc` 写出的多分区、双平面与 BISE 编码块）在 `Device.SupportsCompressedFormat` 允许时以压缩格式上传，否则在 CPU 上解码为 RGBA8。BC4、BC5、EAC R11 与 EAC RG11 层级只含一个或两个线性通道，NSGo 没有对应的 GPU 格式，因此总在 CPU 上解码为 RGBA8：红（BC5 与 EAC RG11 还有绿）通道保持原值，其余颜色通道为 0，alpha 为 255；render3d 的材质把法线贴图的蓝通道当作 z，所以双通道法线贴图需要自定义着色器重建 z。因此纹理在所有后端都能加载，但有三条限制，防止小文件耗尽内存：各层级解压后合计超过 256 MiB 的 Zstandard 或 ZLIB 文件（例如完整 mip 链的 16384x16384 BC7）不会加载；CPU 不会解码大于 8192x8192 的层级（其 RGBA 图像会超过 256 MiB），也不会把纹理转码成合计超过 256 MiB 的层级（例如完整 mip 链的 8192x8192 RGBA8）；因此超过这些尺寸的纹理只能在支持其自身块格式的设备上加载，而总要转码或解码的 UASTC、BasisLZ/ETC1S、BC4、BC5 或 EAC 纹理则不会加载；`KTX2Sampler` 无需设备即可把过滤方式应用到采样器选项上。KTX2 2D 纹理数组（`layerCount` 大于 1，即 `ktx2.EncodeArray`、图片附属文件的 `array` 和 `ktx create --layers` 写出的文件）只有设置 `KTX2Upload.Array` 才会加载，它被上传为 `gpu.Dim2DArray` 纹理（`GPUTexture.IsArray`、`GPUTexture.Layers`），供声明 `texture_2d_array` 并按索引采样某一层的着色器使用；材质槽位采样的是 `texture_2d`，会拒绝它。不是这类纹理的文件或未知的过滤方式会返回包装 `ErrInvalidTexture` 的错误：

  ```go
  data, err := fs.ReadFile(assets, "albedo.ktx2")
  albedo, opts, err := render3d.LoadKTX2(cx, dev, data, render3d.KTX2Upload{Label: "albedo", Retained: true, Sampler: render3d.SamplerLinearRepeat()})
  samp, err := render3d.NewGPUSampler(cx, dev, opts)
  ```

- **Basis Universal（UASTC 与 BasisLZ/ETC1S）**：`LoadKTX2` 同时接受 UASTC 4x4（高质量模式）和 BasisLZ/ETC1S（`basisu` 的默认模式，含 alpha 切片）的 KTX2 文件，并直接转码为设备支持的最佳块格式：依次为 BC7、不透明纹理用的 BC1、BC3、ETC2 RGB8 或 RGBA8，然后是 ASTC 4x4。设备一种都不支持、基础层级的宽或高不是 4 的倍数，或设置了 `KTX2Upload.ForceRGBA8` 时，解码为 RGBA8。直接块到块转码省去了先解码为 RGBA 再重新编码的开销（UASTC 到 ASTC 4x4 与 ETC1S 到 ETC2 RGB 为像素级无损；UASTC 到 BC7 将全部 19 种 UASTC 模式直接映射到 BC7 模式 1/2/3/5/6/7）：在 Apple M4 Pro 上，一个 1024×1024 UASTC 层级在原生环境下转为 BC7、BC3 或 ASTC 4x4 约需 3–4 毫秒，转为 ETC2 约需 10 毫秒（在 Node 的 `js/wasm` 下转为 BC7/BC3/ASTC 约需 9–12 毫秒、ETC2 约需 30 毫秒，见 `ktx2` 的 `BenchmarkTranscodeUASTC`），2048×2048 约为四倍。不带 alpha 的 BC1（`VK_FORMAT_BC1_RGB_*`）仍会被拒绝，因为以 RGBA BC1 上传会把它的穿透纹素画成透明。要在 `js/wasm` 等单线程目标上将大图或批量纹理的转码工作分散到多帧、避免卡住加载进度条，可以使用 `ktx2.Texture.NewTranscoder`（`Transcoder.Step(budget)`）、`render3d.StartLoadKTX2`（`KTX2Loader.Step(budget)`），或将 `render3d.StartLoadKTX2` 传给 `assets.Group.AddStepped`；`ktx2.Texture.TranscodeLevel` 仍可用于按 mip 层级调度。

- **DDS 纹理与立方体贴图**：`DecodeDDS` 与 `DecodeDDSBytes` 解析 DX9（`DDS_HEADER`）与 DX10（`DDS_HEADER_DXT10`）容器，支持 2D 纹理、完整或部分 mip 链以及完整 6 面立方体贴图，覆盖 `RGBA8`、`BGRA8`、`R8`、`RG8`、`RGBA16F`、`RGBA32F`、`BC1`（`DXT1`）、`BC2`（`DXT3`）、`BC3`（`DXT5`）、`BC4`、`BC5`、`BC6H`（`BC6H_UF16` 与 `BC6H_SF16`）与 `BC7`（及其 sRGB 变体）。`UploadDDS` / `LoadDDSTexture` / `LoadDDSFromBytes` 将 2D DDS 上传为 `*GPUTexture`，`UploadDDSCubemap` / `LoadDDSCubeTexture` / `LoadDDSCubeFromBytes` 将立方体贴图上传为 `*GPUCubemap`（`DDSUpload.ColorSpace` 可覆盖 DX9 色彩空间，`DDSUpload.ForceRGBA8` 强制在 CPU 上解码为 RGBA8，HDR 格式不做色调映射，直接截断到 [0, 1]）：设备支持时，4 像素对齐的 BC1/BC3/BC7 及浮点 HDR 格式直接以原生格式上传，不支持的格式在 CPU 上回退解码（BC1/BC3/BC7 复用 `pkg/ktx2` 块解码器，BC4 解码为 `R8Unorm`，BC5 解码为 `RG8Unorm`）。BC6H 始终在 CPU 上解码为 `RGBA16Float`，保留负值和大于 1 的值，因此 BC6H 环境贴图与立方体贴图保持其 HDR 范围。`DDSImage.DecodeRGBA`、`ToHDRImage`、`ToCubemap` 与 `ToHDRCubemap` 提供 CPU 读取与 IBL 转换。
- **TGA 图像**：`DecodeTGA` 与 `DecodeTGABytes` 解码未压缩与 RLE 压缩的调色板、真彩色及灰度 Targa（`.tga`）图像（8/15/16/24/32 位，全部四种原点方向）为非预乘 `*image.NRGBA`；`LoadTGATexture` 与 `LoadTGAFromBytes` 可直接解码并上传为 `*GPUTexture`。
- **超过 8 位的数据贴图**：需要多于 256 级、或包含小于 0 或大于 1 的值的顶点动画贴图、高度图、流向图与查找表，以 `FormatRGBA16Float`、`FormatR32Float` 或 `FormatRGBA32Float` 的 `PixelBuffer` 上传。`PixelBufferFromImage` 保留 16 位图像的精度（`*image.NRGBA64` 与 `*image.RGBA64` 转为 RGBA32Float，`*image.Gray16` 转为红通道的 R32Float），`FloatImage`（例如 `DecodeEXRImage` 解码 OpenEXR 文件得到的图像）原样保留，其余图像仍为 RGBA8。`UploadTexture` 默认保留 8 位，除非 `TextureUpload.Precision` 为 `TexturePrecisionHalf`（所有后端均为 RGBA16Float）或 `TexturePrecisionFloat`。设备的采样器无法读取某个浮点格式时（以 `FormatUsageSampled|FormatUsageFilterable` 调用 `Device.SupportsFormatUsage` 判断；着色器只能用 `textureLoad` 读取时 `Device.SupportsFormat` 也为真）改用 RGBA16Float，连它也不支持时用 RGBA8；mipmap 按浮点平均，`GPUTexture.RequestedFormat` 报告上传请求的格式。浮点纹理不能是 sRGB，也不能作为投影灯的 cookie。
- **动态更新**：`GPUTexture.UpdateImage` 与 `GPUTexture.UpdatePixels` 原地更新整张纹理的纹素（启用 mipmap 时同步重算 mip 链）。`GPUTexture.UpdateRegion` 与 `GPUTexture.UpdateSubImage` 通过 `Device.WriteTextureRegion` 将带越界检查的子矩形写入 mip 0 且不干扰周围纹素（启用 `GPUMipmaps` 时自动重算高层 mip，否则保持高层 mip 不变，便于批量子区域更新或自定义 mip 后再调用 `GPUTexture.GenerateMipmaps`、`GPUTexture.GenerateMipmapsPass` 或 `GPUTexture.UpdateMip`）。在 `gpu.View` 的 `OnFrame` 回调内应使用 `GPUTexture.UpdateRegionPass`、`GPUTexture.UpdateSubImagePass` 与 `GPUTexture.GenerateMipmapsPass`，将着色器回退的 mip 生成直接录制到当前 `*gpu.Frame` 或 `*gpu.Encoder` 中而不会单独提交命令缓冲。`GPUTexture.UpdateMip` 原地替换单个 mip 层级。
- **外部纹理桥接**：`WrapGPUTexture` 将任意存活、可采样的 `Dim2D` 或 `Dim2DArray` `*gpu.Texture`（例如 `Device.ImportTexture` 导入的视频帧平面、计算着色器存储纹理或外部渲染通道输出）包装为非持有型 `*GPUTexture`（`Owned() == false`，与 `RenderTexture.GPUTexture()` 及 `FramebufferSnapshot.Texture()` 一致），可直接绑定到 `GPUMaterial`、`CustomMaterial` 与 `BindTexture`。调用 `Close()` 仅解除包装，不关闭调用方持有的底层 `*gpu.Texture`，也不影响 `Resources()` 显存统计。
- **3D 体积纹理与 2D 纹理数组（`GPUTexture3D`、`GPUTexture2DArray`）**：`UploadTexture3D` 分配并上传归属于作用域的 `gpu.Dim3D` 体积纹理（`Texture3DDesc`，支持 `RGBA8Unorm`、`RGBA8UnormSRGB`、`RGBA16Float`、`RGBA32Float`、`R8Unorm`、`R32Float` 等未压缩格式、完整或部分 3D mip 链 `max(1, dim>>mip)`、`Retained` 设备丢失恢复与精确 `Resources()` 显存统计），提供带越界校验的 `UpdateBox` 三维子盒更新与非持有包装 `WrapGPUTexture3D`。`UploadTexture2DArray` 分配并上传归属于作用域的 `gpu.Dim2DArray` 纹理数组（`Texture2DArrayDesc` 支持紧凑 `Data`、逐层 `LayerData` 或逐层 mip 链 `LayerMips`），提供 `UpdateLayer`、`UpdateLayerRect` 与 `WrapGPUTexture2DArray`。设备的采样器无法读取所选格式时，两者都返回 `gpu.ErrUnsupported`。`Uploader.QueueRawTexture` 同样支持在每帧字节预算内分块流式上传 `gpu.Dim3D` 切片（`OriginZ`、`Depth`、`RowsPerImage` 与 3D mip 尺寸计算）及 `gpu.Dim2DArray` 图层。
- **OpenVDB 稀疏体积（`OpenVDBFile`、`OpenVDBGrid`）**：`LoadOpenVDB`、`LoadOpenVDBBytes` 与 `LoadOpenVDBFS` 使用零 cgo 纯 Go 解码 OpenVDB（`.vdb`，文件版本 221–225）归档（包含文件头、可安全跳过未知类型的类型化元数据字典、支持网格实例化的网格描述符、`AffineMap`/`UnitaryMap`/`ScaleMap`/`UniformScaleMap`/`TranslationMap`/`ScaleTranslateMap`/`UniformScaleTranslateMap`/`NonlinearFrustumMap` 索引到世界坐标变换，以及面向 `float`、`half`、`double`、`vec3s`、`vec3d`、`bool`、`mask`、`int32`、`int64` 网格的 `5-4-3` 稀疏树，支持未压缩、zlib、active-mask 与纯 Go Blosc LZ4/zlib/字节洗牌/位洗牌解压；不支持的 Blosc 编解码器返回包装 `ErrInvalidOpenVDB` 的错误）。其他树类型的网格（如点数据）仍会列出名称、元数据与变换，但 `ValueType` 为空且不含体素。每个 `OpenVDBGrid` 提供 `Bounds()`、`Background()`、`Transform()`、`ActiveVoxelCount()`、`Value(i, j, k)`、`ValueVec3(i, j, k)`、`IsActive(i, j, k)` 与 `Stats()`，以及开销只随活跃体素增长、便于转换的迭代器 `ActiveVoxels()` 与 `ActiveTiles()`，并提供面向 `UploadTexture3D`（`FormatR8Unorm`、`FormatR32Float`、`FormatRGBA16Float`、`FormatRGBA32Float`）与 `FogVolumeDensityGrid` 的稠密化辅助函数（`DensifyFloat32`、`DensifyVec3`、`DensifyR16F`、`DensifyFogVolumeDensityGrid`、`DensifyTexture3DDesc` 与 `UploadOpenVDBTexture3D`）。未指定 `Format` 时，`UploadOpenVDBTexture3D` 以 R32Float 上传标量网格，设备的采样器无法读取 R32Float 时改用 RGBA16Float。
- **采样器预设与校验**：`SamplerLinearRepeat()`、`SamplerLinearClamp()`、`SamplerLinearMirror()`、`SamplerNearestRepeat()`、`SamplerNearestClamp()` 与 `SamplerDepthCompare(compare)` 返回可修改的 `SamplerOptions`（支持 `Compare` 字段创建硬件比较采样器）。`SamplerOptions.Validate` 拒绝非法滤波/寻址/比较模式、非有限或倒置的 LOD 范围，以及在非全线性滤波下设置 `MaxAnisotropy > 1`（遵循 WebGPU 校验规则），错误均包装 `ErrInvalidSampler`。`DepthTextureBindingLayout` 与 `BindDepthTexture` 支持将单采样深度纹理（如 `RenderTexture.DepthGPUTexture`）与最近邻或比较采样器绑定。
- **生命周期与显存统计**：`GPUTexture.ByteSize` 累加所有已上传的 mip 层级字节数，供 `RenderStats.TextureBytes` 和 `Budget` 预算使用。`GPUTexture` 与 `GPUSampler` 会在所属 `core.Scope` 销毁时释放，也可提前调用 `Close()`，并可通过 `Valid()` 查询是否仍属于存活设备。
- **参考渲染验证**：`render3d` 的测试将带纹理网格、滤波、环绕、sRGB/线性采样与 mipmap 渲染结果与参考图（`render3d/testdata/golden/textured_mesh_scene.png` 和 `textured_filtering_wrapping.png`）比对，并在无界面 `gpu.View` 上同时测试完整能力与 `nsgotest.NoGPUCompute`（WebGL 2 / GLES 3.0）配置；设置 `UPDATE_GOLDEN=1` 可重写参考图。

### 变形目标网格（`MorphMesh`、`GPUMorphMesh`）

`MorphMesh` 将基础 `Mesh` 与逐顶点 `MorphTarget` 位置/法线/切线/UV（`TexCoords`）/线性颜色（`Colors`）增量（字段与 `gltf.MorphTarget` 对应）及可选初始 `Weights` 组合在一起。`GPUMorphMesh` 把 UV 套 0 混合进顶点缓冲；`MorphTexCoords` 与 `MorphColors` 为自行维护缓冲的调用方混合任意一套，变形后的颜色会截断到 [0, 1]。`UploadMorphMesh` 校验基础网格、变形目标与权重（非法数据均包装 `ErrInvalidMesh`），并创建 `GPUMorphMesh`，其底层仍使用与 `GPUMesh` 完全相同的 32 字节 `MeshVertexLayout` 顶点缓冲和可选索引缓冲，因此任何现有 3D 管线无需修改着色器即可在所有后端绘制——包括不具备计算着色器的 WebGL 2 与 OpenGL ES 3.0：

```go
morph, err := render3d.UploadMorphMesh(cx, dev, render3d.MorphMesh{
	Base: render3d.Mesh{
		Positions: prim.Positions,
		Normals:   prim.Normals,
		UVs:       prim.TexCoords0,
		Indices:   prim.Indices,
	},
	Targets: targets,
	Weights: gltf.ResolveWeights(doc, nodeIdx),
}, render3d.MeshUpload{Label: "character", Retained: true})

// 每帧录制绘制命令前：
if sampled, ok := gltf.SampleMorphWeights(anim, nodeIdx, animTime, weights); ok {
	weights = sampled
}
_ = morph.SetWeights(weights) // 仅在权重实际变化时标记脏状态
morph.Update(dev)             // 仅在脏状态时在 CPU 混合并通过 dev.WriteBuffer 上传
morph.Draw(pass)
```

- **脏状态追踪**：`SetWeights` 与当前权重逐项比较，仅当至少一个权重变化时才标记脏状态；未变时 `Update` 会同时跳过 CPU 混合与 `Device.WriteBuffer`。
- **实时物体空间包围盒**：`GPUMorphMesh.Bounds` 会按需执行待处理的 CPU 混合（并缓存结果，确保 `Update` 不会重复混合），同时同步更新底层 `GPUMesh.Bounds` 以供视锥裁剪使用。
- **切线**：顶点布局不含切线，因此 `GPUMorphMesh.Tangents` 用 `MorphTangents` 返回按当前权重变形后的基础 `Tangents`：把加权切线增量叠加到 xyz，保留 W，并与变形后的法线重新正交归一化，供自带切线缓冲的法线贴图管线使用。
- **设备丢失恢复**：开启 `MeshUpload.Retained` 后，设备丢失恢复时 NSGo 会用最近一次上传的变形顶点数据重建缓冲；若设备丢失期间调用了 `SetWeights`，网格会保持 `Dirty`，恢复后的首次 `Update` 会立即上传新姿态。
- **GPU 顶点着色器变形目标、变形与蒙皮联合求值以及实例化变形权重**（#4293）：`NewGPUMorphTable` 将不可变的逐顶点位置、可选法线、可选 `MorphTarget.Tangents` 及可选 UV 套 0 的 `MorphTarget.TexCoords` 增量（WGSL 中由 `morph_uv` 读取）打包进二维 `FormatRGBA32Float` 纹理（按二维行折行以支持任意顶点数与 52+ 个 ARKit 变形目标，在 WGSL 中通过 `textureLoad` 读取，不依赖顶点存储缓冲或浮点线性过滤），并配以动态偏移的 528 字节活跃权重环形 uniform 缓冲（`MaxActiveMorphTargets = 64`，`BeginFrame()` 重置游标并回收扩容退役资源）。更新权重仅上传紧凑 uniform 槽位，零顶点缓冲重传，结果与 CPU `EvalMorphVertex` / `EvalMorphVertexTangent` 一致。`NewGPUMorphSkinGroup` 将 `GPUSkinPalette` 与 `GPUMorphTable` 合并进单个绑定组（`MorphSkinWGSL`、`MorphSkinBindGroupLayout`），在 4 绑定组上限内按 glTF 2.0 顺序先变形再蒙皮，覆盖主通道与阴影通道（`NewGPUMorphMeshPipeline`、`NewLitPBRMorphPipeline`、`NewGPUMorphSkinnedPipeline`、`NewLitPBRMorphSkinnedPipeline`、`NewMorphShadowPipeline`、`NewMorphSkinnedShadowPipeline`、`DirectionalShadowMap.DrawMorphCaster`、`DrawMorphSkinnedCaster`），`scenemodel.NewPartGPUMorphSkin` 可直接桥接 `Drawable` 部件。`NewInstancedMorphMesh` / `NewInstancedMorphMeshShared` 将逐实例变形权重打包进环形子分配的二维 `FormatRGBA32Float` 纹理并与逐实例变换（`InstancedMeshLayout`）结合，单次实例化绘制即可渲染各自独立的变形姿态（`NewInstancedMorphMeshPipeline`、`NewLitPBRInstancedMorphPipeline`、`NewInstancedMorphShadowPipeline`、`DirectionalShadowMap.DrawInstancedMorphCaster`）。`FormatRGBA32Float` 纹理要求 `dev.SupportsFormat(gpu.FormatRGBA32Float)` 为真，NSGo 在所有原生后端上都报告支持；为假时这些构造函数及 `scenemodel.NewPartGPUMorphSkin` 返回 `gpu.ErrUnsupported`，此时应回退到 CPU `GPUMorphMesh`。

## GPU 蒙皮（`SkinnedMesh`、`GPUSkinnedMesh`、`GPUSkinPalette`）

`SkinnedMesh` 在 `Mesh` 的基础上增加逐顶点的 glTF 蒙皮属性（`Joints [][4]uint16` 与 `Weights []math3d.Vec4`）以及可选的 `JointCount`，并与 `Mesh` 共享可选的 CPU 逐顶点属性（`Colors []core.Color`、`LinearColors []math3d.Vec4`、`Tangents []math3d.Vec4` 和第二套 UV `UV2s []math3d.Vec2`，每项均为空或与位置数量一致的有限值）。`SkinnedMeshFromGLTF` 与 `SkinnedMeshesFromGLTFNode` 从已加载的 `gltf.Document` 提取并校验三角形图元（同时透传 `Tangents`、作为 `UV2s` 的 `TexCoords1`、作为 `ExtraUVs` 的 `TEXCOORD_2` 及以上、作为 `LinearColors` 的 `COLOR_0` 与作为 `ExtraColors` 的 `COLOR_1` 及以上），检查骨骼索引范围并将每个顶点的四个权重归一化为和等于 1（全零权重回退为 `(1, 0, 0, 0)`）。在图元的各组 `JOINTS_n` / `WEIGHTS_n` 中合计超过四个影响的顶点，按 `GLTFSkinInfluences` 的规则保留最大的四个（`MaxSkinInfluences`）：同一关节在多个槽位的权重相加，权重相同时按组和槽位的顺序，后续各组没有权重的顶点原样使用 `JOINTS_0` / `WEIGHTS_0`。`GLTFSkinInfluences` 还返回该顶点被丢弃的权重占比，`GLTFSkinInfluenceLoss` 把它在整个图元上汇总为 `SkinInfluenceLoss`（受影响的顶点数和最大丢弃占比）。`UploadSkinnedMesh` 将 64 字节交错顶点缓冲（仅写入位置、法线、UV、骨骼索引和权重；可选的 `Colors`、`LinearColors`、`Tangents` 和 `UV2s` 会参与校验但在上传时忽略）与可选索引缓冲（65,535 个顶点及以下用 `uint16`，超过用 `uint32`）上传为归属于作用域的 `GPUSkinnedMesh`，支持 `Retained` 设备丢失自动恢复。

所有蒙皮网格共用同一种交错小端布局（`SkinnedVertexLayout`），位置 0..2 与 `MeshVertexLayout` 完全一致：

| 属性 | `@location` | 格式 | 偏移 |
| --- | --- | --- | --- |
| 位置 | 0（`SkinnedPositionLocation`） | `float32x3` | 0 |
| 法线 | 1（`SkinnedNormalLocation`） | `float32x3` | 12 |
| UV | 2（`SkinnedUVLocation`） | `float32x2` | 24 |
| 骨骼索引 | 3（`SkinnedJointsLocation`） | `uint32x4` | 32 |
| 骨骼权重 | 4（`SkinnedWeightsLocation`） | `float32x4` | 48 |

`GPUSkinPalette` 在可移植 uniform 缓冲中保存最多 `MaxSkinJoints`（128）个骨骼矩阵（`SkinUniformSize` = 8,192 字节，远低于 WebGL 2 与 OpenGL ES 3.0 的 16 KiB `MAX_UNIFORM_BLOCK_SIZE` 下限），未使用的槽位填充单位矩阵。`AppendJointMatrices` 以及根据 `doc.Nodes[].WorldMatrix` 计算 glTF 2.0 `jointNode.WorldMatrix * InverseBindMatrices[i]` 的 `SkinJointMatrices` / `SkinJointMatricesWithTransform` 均可复用调用方缓冲实现零分配。

有三种管线可以绘制 `GPUSkinnedMesh`，各自把骨骼矩阵组绑定在不同的组上：WebGPU 与 WebGL 2 只保证四个绑定组，而光照与材质管线已经占用了第 0 到第 2 组。

| 管线 | 着色器 | 骨骼矩阵组 | 不能同时使用 |
| --- | --- | --- | --- |
| `NewSkinnedMeshPipeline`（无光照，按法线着色） | `SkinnedMeshWGSL` | `SkinGroup`（1） | |
| `NewLitPBRPipelineWithOptions` 加 `LitPBRPipelineOptions.SkinLayout`（场景光源） | `LitPBRSkinnedWGSL` | `LitPBRSkinGroup`（3） | `FogLayout`、`IBLLayout`、`ShadowLayout`、`SpotShadowLayout`、`PointShadowLayout` |
| `NewMaterialPipeline` 加 `MaterialPipelineOptions.SkinLayout`（带纹理的 glTF 材质） | `MaterialSkinnedWGSL` | `MaterialSkinGroup`（2） | `FogLayout` |

`SkinWGSL` 在第 1 组声明 uniform 数据块，以及与 CPU `SkinVertex` 一致的 `skin_position` / `skin_normal` 顶点辅助函数，供第 1 组不绑定其他资源的自定义着色器使用。

骨骼矩阵有两种约定。`SkinJointMatrices` 返回世界空间的骨骼矩阵，蒙皮后的顶点已在世界空间。anim3d 的 `Player.SkinMatricesForNode` 返回网格局部空间的矩阵 `inverse(meshWorld) * jointWorld * IBM`，且 Player 自己保存世界矩阵，不写入 `doc.Nodes`。网格局部的矩阵要用 `GPUSkinPalette.UpdateWithTransform` 配合网格节点的世界矩阵（`Player.WorldTransform`）上传，或者把该矩阵作为光照 PBR 绘制的 model 矩阵；否则网格节点自身的变换（CesiumMan 的 Z 轴朝上旋转）会丢失。用 anim3d 驱动、带光照的 CesiumMan：

```go
doc, _ := gltf.LoadFS(assetsFS, "CesiumMan.gltf")
const meshNode = 2
skinnedMeshes, _ := render3d.SkinnedMeshesFromGLTFNode(doc, meshNode)
player, _ := anim3d.NewPlayer(doc)
_ = player.Play(0)

// 在 gpu.View 的 OnReady 中：
camBuf, _ := render3d.NewCameraBuffer(cx, dev)
lights, _ := render3d.NewLightBuffer(cx, dev, rig, render3d.LightBufferOptions{})
draw, _ := render3d.NewPBRDrawBuffer(cx, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), true)
palette, _ := render3d.NewGPUSkinPalette(cx, dev, render3d.SkinPaletteOptions{Label: "hero", Retained: true})
gpuMesh, _ := render3d.UploadSkinnedMesh(cx, dev, skinnedMeshes[0], render3d.MeshUpload{Label: "hero", Retained: true})
pipe, _ := render3d.NewLitPBRPipelineWithOptions(cx, dev, camBuf.Layout(), lights.Layout(), draw.Layout(), render3d.LitPBRPipelineOptions{
	DepthFormat: gpu.FormatDepth24Plus,
	SkinLayout:  palette.Layout(),
})

// 每帧：
player.Step(dt)
joints, _ := player.SkinMatricesForNode(meshNode) // 网格局部空间
_ = palette.Update(frame.Device(), joints)
draw.Write(frame.Device(), render3d.NewPBRDrawUniform(player.WorldTransform(meshNode), mat))
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
lights.Bind(pass)
pass.SetBindGroup(render3d.PBRDrawGroup, draw.BindGroup())
pass.SetBindGroup(render3d.LitPBRSkinGroup, palette.BindGroup())
gpuMesh.Draw(pass)
```

不用 anim3d 时，用 `doc.Animations[i].Apply(doc, t)` 与 `doc.ComputeWorldMatrices()` 摆好文档的姿势，再调用 `palette.UpdateFromGLTF(dev, doc, skinIndex)`（零分配），并以单位矩阵作为 model 绘制。

- **包围盒**：`SkinnedMesh.Bounds` 与 `GPUSkinnedMesh.Bounds` 覆盖的是网格自身空间中未蒙皮的顶点，而不是绘制出来的网格。视锥裁剪和相机取景请用 `SkinnedBounds(gpuMesh.Bounds(), joints)`：它是该包围盒在每个骨骼矩阵下变换结果的并集，在任何姿势下都包含蒙皮后的网格。
- **可扩展骨骼纹理 GPU 蒙皮、完整 PBR/阴影/雾/IBL/切线等价及实例化蒙皮群体**（#4292）：`SkinnedMesh.Validate`、`SkinnedMeshFromGLTF` 与 `SkinJointMatricesWithTransform` 支持最多 `MaxBoneTextureJoints`（4,096）根骨骼，同时保留 `GPUSkinPalette` 的 128 骨骼（`MaxSkinJoints`）uniform 缓冲向后兼容。`NewGPUBoneTexture` 按每矩阵 4 个 `FormatRGBA32Float` 纹素将骨骼矩阵打包进二维行折行纹理，在 WGSL 中经 `textureLoad` 读取（适用于所有 `dev.SupportsFormat(gpu.FormatRGBA32Float)` 为真的后端，包括 WebGPU、Metal、Vulkan、WebGL 2、支持浮点纹理的 GLES 3.0 及软件 GPU，无需计算着色器或顶点存储缓冲；不支持 `FormatRGBA32Float` 的后端自动回退 CPU 蒙皮），并配以动态偏移 uniform 环与行子分配（`BeginFrame()` 重置游标并回收扩容退役资源）。`UploadFullSkinnedMesh` 一次性上传不可变的 104 字节 `FullSkinnedVertexLayout`（`GPUFullSkinnedMesh`），包含位置、法线、UV、骨骼索引、权重、切线（保留并在负行列式镜像变换下翻转 `.w` 手性）、线性 RGBA 顶点色与 UV2。`NewGPUScalableSkinDraw`（第 2 组：`PBRDrawUniform` + `GPUBoneTexture` + 可选切线空间法线贴图）与 `NewGPUScalableSkinEnv`（第 3 组：合并雾效 + 方向光阴影 + IBL）在 WebGPU 4 绑定组上限内消除第 3 组冲突，覆盖 `NewScalableSkinnedMeshPipeline`、`NewLitPBRScalableSkinnedPipeline` 及深度阴影投射管线（`NewScalableSkinnedShadowPipeline`、`NewLocalScalableSkinnedShadowPipeline`、`NewCascadedScalableSkinnedShadowPipeline`，配合 `DirectionalShadowMap`、`CascadedShadowMap`、`SpotShadowAtlas` 和 `PointShadowMap` 的 `DrawScalableSkinnedCaster`）。`NewInstancedSkinnedMesh` / `NewInstancedSkinnedMeshShared`（`MultiSkinnedMesh`、`SkinnedInstanceLayout`）将逐实例或共享骨骼姿态（`SetInstances`、`SetInstancesWithSharedPoses`）打包进共享 `GPUBoneTexture`，单次实例化绘制即可渲染动画角色群体（`NewInstancedSkinnedMeshPipeline`、`NewLitPBRInstancedSkinnedPipeline`、`NewInstancedSkinnedShadowPipeline`、`DirectionalShadowMap.DrawInstancedSkinnedCaster`）。`scenemodel.Renderer` 默认对标准蒙皮网格（`<= 128` 与 `> 128` 骨骼）启用 GPU 骨骼纹理蒙皮，完整支持 Lit PBR、阴影、雾效、IBL、法线贴图切线、顶点色与阴影通道，且在不使用 CPU 碰撞体回读时逐帧零全量顶点缓冲重传（`SkinVertexUploadCount() == 0`），同时保留 `Drawable.PosedMesh` 与 CPU 回退（`RendererOptions.DisableGPUSkinning`、CPU `MeshCollider` 同步或不支持 `FormatRGBA32Float` 的设备）。
- **权重**：权重先除以其中最大的分量再求和，因此很大的有限权重也能正常归一化，不会溢出。
- **测试**：CesiumMan 与 RiggedSimple 在完整与 `nsgotest.NoGPUCompute`（WebGL 2 / GLES 3.0）两种配置下绘制，并与 CPU `SkinVertex` 的渲染结果比较；CesiumMan 的绑定姿势与网格节点的世界矩阵核对，光照与材质管线分别用两种骨骼矩阵约定验证。

## 金属度-粗糙度材质（`Material`、`MaterialDefaults`、`GPUMaterial`）

`Material`（别名 `MetallicRoughnessMaterial`）描述符合 glTF 2.0 规范的金属度-粗糙度 PBR 表面，涵盖基础色（`BaseColorFactor`、`BaseColorTexture`）、金属度与粗糙度（`MetallicFactor`、`RoughnessFactor`、遵循 glTF 约定的 G=粗糙度、B=金属度的 `MetallicRoughnessTexture`）、切线空间法线贴图（`NormalTexture`、`NormalScale`）、环境光遮蔽（`OcclusionTexture`、`OcclusionStrength`）、自发光（`EmissiveFactor`、`EmissiveTexture`）、透明模式（`AlphaOpaque`、带 `AlphaCutoff` 的 `AlphaMask`、`AlphaBlend`）以及双面渲染（`DoubleSided` 背面法线翻转）。

每个 `gpu.Device` 创建一份共享的 `MaterialDefaults`，持有 `MaterialGroup`（第 1 组）的绑定组布局（以及无光照材质的 `UnlitLayout`，见下文“无光照材质与顶点色”）、默认线性重复采样器以及四张 1×1 回退纹理（缺失基础色用的 sRGB 白色、缺失金属度-粗糙度与遮蔽用的线性白色、缺失法线贴图用的平坦法线 `(128, 128, 255, 255)` 以及缺失自发光用的黑色）。所有 `GPUMaterial` 在省略可选贴图时都会绑定这些回退纹理，因此全部材质共用同一个绑定组布局，无需管线排列组合：

```go
defaults, err := render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Retained: true})
pipe, err := render3d.NewMaterialPipeline(cx, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{
	DepthFormat: gpu.FormatDepth24Plus,
	AlphaMode:   render3d.AlphaOpaque,
})

mat := render3d.DefaultMaterial()
mat.BaseColorFactor = [4]float32{0.95, 0.78, 0.34, 1}
mat.MetallicFactor = 1.0
mat.RoughnessFactor = 1.0
mat.MetallicRoughnessTexture = mrTex // G = 粗糙度，B = 金属度
mat.NormalTexture = normalTex        // 切线空间法线贴图（+X 向右，+Y 向上，+Z 向外）

gpuMat, err := render3d.NewGPUMaterial(cx, dev, defaults, mat, render3d.MaterialUpload{
	Label:    "brushed-gold",
	Retained: true,
})

// 在 OnFrame 中与 CameraGroup（group 0）配合绑定：
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
gpuMat.Bind(pass) // 绑定到 MaterialGroup（group 1）
mesh.Draw(pass)
```

- **零分配 uniform 编码与动态更新**：`MaterialUniforms.AppendUniformData` 与 `Encode` 按 16 字节对齐写出 64 字节 uniform 块（`MaterialUniformSize`），容量足够时零分配。`GPUMaterial.Update(dev, m)` 原地更新标量因子与标志位而不重建绑定组；显式传入 `dev` 使开启 `Retained` 的材质在设备丢失并恢复后仍可持续更新。
- **跨平台法线贴图与 Cook-Torrance GGX 着色**：`MaterialWGSL`（由 `CameraWGSL` 与 `MaterialBindingsWGSL` 组成）利用屏幕空间偏导数 `dpdx`/`dpdy` 按克莱姆法则构建与图形 API 无关的切线空间标架（统一适配 Metal、D3D11、OpenGL、WebGPU、WebGL 2 与 GLES 3.0），并在偏导数或 UV 退化时回退到确定性正交基，使标准 32 字节 `MeshVertexLayout` 网格无需额外顶点属性即可获得准确的法线贴图效果。
- **金属度-粗糙度与光照 PBR 管线的顶点色（`COLOR_0`）**：设置 `MaterialPipelineOptions.VertexColors: true`（编译 `MaterialColoredWGSL` 或其雾/线性输出变体）或 `LitPBRPipelineOptions.VertexColors: true`（编译 `LitPBRColoredWGSL` 或其雾、IBL、阴影、聚光/点光阴影、CSM 与线性输出变体），即可用 `GPUColoredMesh`（`ColoredVertexLayout`，`@location(3)` 线性 RGBA）绘制带 `COLOR_0` 的受光网格。着色器按 glTF 2.0 §3.7.2.1 在 `AlphaMask` 裁切与 PBR 着色之前将 `base_color`（RGB 与 alpha）乘以线性顶点色。`VertexColors` 不可与 `SkinLayout` 同时启用（`SkinnedVertexLayout` 不含顶点色属性）。
- **CPU 参考求值与黄金图验证**：`EvaluateMaterial`（配合 `MaterialEvalInput.VertexColor` 与 `HasVertexColor`，未设置时默认为 `[1, 1, 1, 1]`）以纯 Go 实现与着色器一致的 Cook-Torrance GGX BRDF、半球环境光、法线扰动、alpha 裁切与 Reinhard + sRGB 色调映射；`PBRMaterial.WithVertexColor` 可将线性顶点色折算进 `PBRMaterial`，供 `ShadePoint`、`EvaluatePBR` 与 `EvaluateIBL` 复用。`render3d` 的测试将 GPU 像素回读与 `EvaluateMaterial` / `ShadePoint` 逐像素校验，端到端渲染 Khronos `VertexColorTest` 样本，比对黄金参考图（`pbr_metallic_roughness_ramp.png` 与 `pbr_textured_normal_maps.png`），并在 `gpu.View` 上同时验证完整能力与 `nsgotest.NoGPUCompute`（WebGL 2 / GLES 3.0）配置；设置 `UPDATE_GOLDEN=1` 可重写参考图。

### glTF 2.0 材质与纹理（`UploadGLTFMaterials`、`GLTFMaterialSet`）

`UploadGLTFMaterials` 将已加载的 `*gltf.Document` 中的全部材质、纹理、图像与采样器映射到 `render3d` 的 `Material`、`GPUMaterial`、`GPUTexture` 与 `GPUSampler`：

```go
doc, err := gltf.LoadFS(assetsFS, "DamagedHelmet.gltf")
matSet, err := render3d.UploadGLTFMaterials(cx, dev, defaults, doc, render3d.GLTFMaterialUpload{
	Label:    "DamagedHelmet",
	Retained: true, // 设备丢失后自动恢复上传的纹理、采样器与材质
})
defer matSet.Close()

// 按图元解析材质（支持 KHR_materials_variants 变体切换以及 Material == -1 默认材质回退）：
gpuMat := matSet.MaterialForVariant(prim, "NightOps") // 或 matSet.MaterialForPrimitive(prim, -1)
gpuMat.Bind(pass)
gpuMesh.Draw(pass)
```

- **自动色彩空间分离与去重**：`baseColorTexture` 与 `emissiveTexture` 自动以 `SRGB: true`（`FormatRGBA8UnormSRGB`）上传，而 `metallicRoughnessTexture`、`normalTexture` 与 `occlusionTexture` 以线性格式（`FormatRGBA8Unorm`）上传。被引用的 glTF 图像按图像索引仅解码一次，并在 GPU 上按 `(imageIndex, sRGB)` 去重：同时用于 `occlusionTexture` 与 `metallicRoughnessTexture`（或跨多个材质复用）的打包 ORM 贴图仅上传一次；若同一张图既用于颜色槽又用于数据槽，则会分别为两种色彩空间各上传一份纹理。
- **glTF 2.0 采样器与 Mipmap**：`SamplerOptionsFromGLTF` 完整映射全部六种 glTF 滤波模式与三种环绕模式（`Repeat`、`ClampToEdge`、`MirroredRepeat`），省略环绕模式时按规范默认为 `AddressRepeat`（确保 UV 超出 `[0, 1]` 的资产，如 `DamagedHelmet` 的 `V ∈ [1, 2]` 正常环绕），省略滤波模式时默认使用三线性滤波并生成 CPU mipmap 链。未指定采样器的纹理与空采样器对象一样使用 glTF 默认采样器。不带 mipmap 的 `NEAREST` 与 `LINEAR` 缩小滤波会把细节层级限制在基础层，即使同一张图因其他采样器而带有 mip 链上传，也保持清晰。`GLTFMaterialUpload.MaxAnisotropy` 仅对全线性采样器启用各向异性过滤以满足 WebGPU 校验规则；也可通过 `DisableMipmaps` 关闭 mip 链生成。
- **扩展、元数据与默认材质**：`GLTFMaterialSet` 始终创建一份 glTF 2.0 默认材质，通过 `DefaultMaterial()` 或 `Material(-1)` 供未指定材质的图元使用。`KHR_materials_emissive_strength` 已折算进 `EmissiveFactor`；按规范允许的负值 `normalTexture.scale` 会翻转法线贴图的 X 与 Y。`Info(i)` / `InfoForVariant(prim, name)` 返回包含 `KHR_materials_unlit` 标志（`Unlit`）以及各槽位 `GLTFTextureSlot` UV 元数据（`EffectiveTexCoord` 与 `KHR_texture_transform` 的 `Transform`）的 `GLTFMaterialInfo`。
- **`MaterialWGSL` 不会绘制的内容**：该着色器对所有材质都做光照，并且所有纹理都用网格的 `TEXCOORD_0` 采样、不做变换。无光照材质、纹理变换和其他 UV 通道只被记录而不会生效，若不另行处理，这类资产会绘制错误。`GLTFMaterialInfo.Unsupported()` 列出某个材质的这些情况，`GLTFTextureSlot.NeedsUVBake()` 报告需要把 UV 烘焙进网格（例如用 `Document.TransformTexCoords`）或改用自定义着色器的槽位。
- **Khronos 参考验证**：`render3d` 的测试渲染 Khronos `DamagedHelmet` 样本，并以资产自身的基础色图像为准进行校验：用探测纹理读回每个像素的 UV，渲染结果必须在 glTF 的 UV 原点、sRGB 色彩与通道顺序下与解码后的 JPEG 吻合，且明显优于 V 翻转、按线性上传或通道交换的情形。测试还会与 `render3d/testdata/damagedhelmet/reference.png` 比对以捕捉回归，并在 `gpu.View` 上验证完整能力与 `nsgotest.NoGPUCompute`（WebGL 2 / GLES 3.0）配置的像素一致性，以及 `Retained` 设备丢失恢复。该模型采用 CC-BY-NC-4.0 许可，因此其目录是独立模块，不包含在发布的 `github.com/nsgo-dev/nsgo-game` 模块中；目录缺失时这些测试会跳过。

### 扩展 PBR 材质：自发光强度、清漆层与透射（`GPUExtendedMaterial`、`TransmissionBackground`）

`Material` 同时提供 `KHR_materials_clearcoat`（`ClearcoatFactor`、`ClearcoatRoughnessFactor`、`ClearcoatTexture`、`ClearcoatSampler`、`ClearcoatRoughnessTexture`、`ClearcoatRoughnessSampler`、`ClearcoatNormalTexture`、`ClearcoatNormalSampler`、`ClearcoatNormalScale`）、`KHR_materials_transmission`（`TransmissionFactor`、`TransmissionTexture`、`TransmissionSampler`）以及电介质折射率（`IOR`，默认 `DefaultMaterialIOR = 1.5`）字段；`KHR_materials_emissive_strength` 则直接折算进 HDR `EmissiveFactor`（`> 1.0`），配合 `LinearOutput: true`、`HDRTarget`、`BloomPass` 与 `ToneMapPass` 即可呈现真实的高动态泛光。

普通金属度-粗糙度材质的 `GPUMaterial` 与 `MaterialDefaults` 保持精简的 11 项绑定布局不变。对于启用清漆层、透射或自定义折射率的表面，使用 `ExtendedMaterialDefaults`、`GPUExtendedMaterial`（或 `UploadGLTFExtendedMaterials`）与 `NewExtendedMaterialPipeline`：

```go
extDefs, err := render3d.NewExtendedMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Retained: true})
transBG, err := render3d.NewTransmissionBackground(cx, dev, render3d.TransmissionBackgroundOptions{
	Retained: true,
	SRGB:     true, // 采样 sRGB 编码的 RGBA8Unorm 不透明通道时设为 true；HDRTarget 设为 false
})
pipe, err := render3d.NewExtendedMaterialPipeline(cx, dev, camBuf.Layout(), extDefs.Layout(), render3d.ExtendedMaterialPipelineOptions{
	DepthFormat:        gpu.FormatDepth24Plus,
	LightLayout:        lightBuf.Layout(), // 可选：在 ExtendedLightGroup (2) 绑定 LightRig
	TransmissionLayout: transBG.Layout(),  // 可选：在 TransmissionBackgroundGroup (3) 绑定逐帧背景
})

// 上传 glTF 扩展材质（基础 PBR + 清漆层 + 透射 + 自发光强度 + IOR）：
matSet, err := render3d.UploadGLTFExtendedMaterials(cx, dev, extDefs, doc, render3d.GLTFMaterialUpload{
	Label:    "Sunglasses",
	Retained: true,
})

// 每帧先将不透明场景渲染到 opaqueRT，再更新唯一一份逐帧 TransmissionBackground，随后绘制透射物体：
_ = transBG.SetTexture(dev, opaqueRT.Color, true) // 动态分辨率下调用 transBG.SetDynamicResolution(dev, dynTarget, nil, 0, 0, true)
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
pass.SetBindGroup(render3d.ExtendedLightGroup, lightBuf.BindGroup())
transBG.Bind(pass) // 绑定到 @group(3) TransmissionBackgroundGroup（无 LightLayout 时用 BindAt(..., MaterialTransmissionBackgroundGroup)）
matSet.ExtendedMaterial(prim.Material).Bind(pass) // 绑定到 @group(1) MaterialGroup
mesh.Draw(pass)
```

- **按 UV 对齐的清漆层法线贴图**：`ExtendedMaterialBindingsWGSL` 对 `ClearcoatNormalTexture` 复用与基础法线相同的克莱姆法则 `dpdx`/`dpdy` 切线空间标架（带确定性正交基回退），且独立作用于几何法线、不受基础 `NormalTexture` 干扰，支持正负 `ClearcoatNormalScale`。
- **逐帧透射背景与动态分辨率适配**：`TransmissionBackground` 不把不透明场景纹理烘焙进单个材质的绑定组，因此在窗口缩放或 `DynamicResolutionTarget` 动态缩放时只需更新一次通道级绑定组。着色器通过 `frag_pos.xy / vec2<f32>(textureDimensions(transmission_bg_tex))` 计算屏幕 UV，并由 `SetViewport` / `SetDynamicResolution` 进行比例缩放与半纹素钳位，避免边缘填充纹素渗色。
- **CPU 一致性与 Khronos 黄金图验证**：`EvaluateMaterial`、`EvaluatePBR`、`ShadePoint` 与 `ShadePointWithBackground` 均在 CPU 侧支持清漆层、透射与 IOR 求值以与 GPU 着色器对齐。测试验证了 GPU/CPU 像素一致性、0.5×–1.0× 动态分辨率缩放、`gpu.View` 在完整能力与 `nsgotest.NoGPUCompute`（WebGL 2 / GLES 3.0）下的渲染、`Retained` 设备丢失恢复，以及 Khronos `EmissiveStrengthTest`（`khronos_emissive_strength.png`）、`TextureTransformMultiTest` 清漆面板（`khronos_clearcoat.png`）与 `SunglassesKhronos`（`khronos_transmission.png`）的黄金参考图。

## 无光照材质与顶点色（`UnlitMaterial`、`ColoredMesh`）

`ColoredMesh` 与 `GPUColoredMesh` 在 `MeshVertexLayout`（location 0–2）基础上于 `@location(3)` 扩展了线性 RGBA 顶点色属性（`ColoredVertexLayout`，步长 48 字节），用于 glTF `COLOR_0`。当 `Colors` 为空时，`AppendVertexData` 为每个顶点写入线性不透明白色 `(1, 1, 1, 1)`，使带顶点色与不带顶点色的网格共用同一管线。`ColoredMeshFromGLTF` 从 `gltf.Document` 提取三角形图元，包括 `COLOR_0`（将 VEC3 RGB 的 alpha 补为 `1.0`）以及 `baseColorTexture` 上的 `KHR_texture_transform` UV 变换。

`UnlitMaterial`、`GPUUnlitMaterial`、`UnlitWGSL` 与 `NewUnlitPipeline` 实现不受场景光照影响的 glTF `KHR_materials_unlit` 表面（在线性空间计算 `baseColorFactor * baseColorTexture * vertexColor`，再应用透明模式与 IEC 61966-2-1 线性到 sRGB 编码）。与金属度-粗糙度材质重叠的部分直接复用同一套类型：`AlphaMode`、`MaterialGroup`（group 1）、`MaterialUpload`、`GLTFMaterialUpload`、`SamplerOptionsFromGLTF`，以及每个设备一份的 `MaterialDefaults`，无光照材质的绑定组布局也由它持有（`MaterialDefaults.UnlitLayout`）：

```go
defaults, err := render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Retained: true})

cm, err := render3d.ColoredMeshFromGLTF(doc, 0, 0)
gpuMesh, err := render3d.UploadColoredMesh(cx, dev, cm, render3d.MeshUpload{Label: "sign", Retained: true})

gpuMat, err := render3d.UploadGLTFUnlitMaterial(cx, dev, defaults, doc, 0, render3d.GLTFMaterialUpload{
	Label:    "sign-unlit",
	Retained: true,
})
pipe, err := render3d.NewUnlitPipeline(cx, dev, camBuf.Layout(), defaults.UnlitLayout(), render3d.UnlitPipelineOptions{
	AlphaMode:   gpuMat.Material().AlphaMode,
	DoubleSided: gpuMat.Material().DoubleSided,
	DepthFormat: gpu.FormatDepth24Plus,
	Retained:    true,
})

// 在 OnFrame 中：
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
gpuMat.Bind(pass) // 绑定到 @group(1)（MaterialGroup）
gpuMesh.Draw(pass)
```

- **默认回退纹理与采样器**：当 `UnlitMaterial.BaseColorTexture` 或 `BaseColorSampler` 为 nil 时，`NewGPUUnlitMaterial` 绑定共享的 `MaterialDefaults.WhiteSRGB()` 纹理与 `MaterialDefaults.Sampler()`，因此没有纹理的无光照材质除 32 字节 uniform 缓冲外不再分配任何资源。
- **透明模式与背面剔除**：`AlphaOpaque` 强制输出 alpha 为 `1.0` 并开启深度写入；`AlphaMask` 丢弃合成 alpha `< AlphaCutoff`（默认 `0.5`）的片元，存活片元输出 alpha `1.0`；`AlphaBlend` 启用标准透明混合（`gpu.BlendAlpha`）并关闭深度写入。`DoubleSided` 将剔除模式从 `gpu.CullBack` 切换为 `gpu.CullNone`。`BaseColorFactor` 与 `Material` 一样必须位于 `[0, 1]`。
- **目标色彩空间与 CPU 参考一致**：`NewUnlitPipeline` 对非 sRGB 渲染目标（如 `FormatRGBA8Unorm`）选择 `fs_main`（在着色器内完成线性到 sRGB 编码）；对 sRGB 目标（`ColorFormat.IsSRGB()`，由硬件在写入时编码）或为 `HDRTarget` 设置了 `LinearOutput` 时选择 `fs_linear`（输出线性值）。`NewMaterialPipeline` 与带光照的 PBR 管线总是在着色器内编码，不会根据 sRGB 格式切换，因此无光照与 PBR 绘制共用同一渲染通道时，请使用非 sRGB 目标。`EvaluateUnlit` 提供对应的纯 Go CPU 参考实现（`Linear`、`SRGB`、`Discarded`、`RGBA8()`、`BlendOver()`）。
- **无光照与 PBR 管线均支持顶点色**：`ColoredVertexLayout` 与 `GPUColoredMesh` 既可用于 `NewUnlitPipeline`，也可在设置 `MaterialPipelineOptions.VertexColors: true` 时用于 `NewMaterialPipeline`（`MaterialColoredWGSL`），或在设置 `LitPBRPipelineOptions.VertexColors: true` 时用于 `NewLitPBRPipelineWithOptions`（`LitPBRColoredWGSL` 及其雾、IBL、阴影与 CSM 变体）。未开启 `VertexColors` 时，金属度-粗糙度与光照 PBR 管线保持原有的 `MeshVertexLayout` 不变。
- **零分配 uniform 更新与设备丢失恢复**：`AppendUnlitUniforms` 在切片容量足够时以零分配写出 32 字节 uniform 块；`GPUUnlitMaterial.Update(dev, mat)` 原地更新参数且不缓存 `*gpu.Device` 指针，开启 `Retained: true` 的材质在设备丢失恢复后仍可继续更新与绘制。NSGo 只在有已恢复的绑定组使用某个绑定组布局时才恢复该布局，因此只有存在 retained 的 `GPUUnlitMaterial` 时 `MaterialDefaults.UnlitLayout()` 才会恢复；`MaterialDefaults.Valid` 不检查它。
- **glTF 辅助函数**：`UnlitMaterialFromGLTF` 校验 glTF 材质是否声明 `KHR_materials_unlit`（未声明时返回包装 `ErrInvalidUnlitMaterial` 的错误）。`UploadGLTFUnlitMaterial` 与 `UploadGLTFMaterials` 上传内嵌或外部的 `baseColorTexture` 与 PBR 贴图图像（`KHR_texture_basisu` KTX2 纹理走 `LoadKTX2`，基础色与自发光用 sRGB、数据贴图用线性空间；PNG/JPEG/WebP 走 `UploadTexture`），采样器由 `SamplerOptionsFromGLTF` 转换（因此即使纹理带有 mipmap，非 mipmap 的 `minFilter` 也只采样第 0 级），并应用 `GLTFMaterialUpload` 的 mipmap、各向异性与 `Retained` 选项。若 `baseColorTexture` 没有受支持的图像源，则返回 `ErrInvalidUnlitMaterial`，而不是绘制成白色。
- **参考渲染验证**：`render3d` 的测试端到端绘制 Khronos `UnlitTest` 样例（加载器、`ColoredMeshFromGLTF`、`UploadGLTFUnlitMaterial`、`NewUnlitPipeline`），要求每个被覆盖的像素都是样例规定的纯色 `#FF7F00` 或 `#007FFF`；同时将涵盖不透明、顶点色、纹理叠加、镂空裁剪与半透明混合的场景与参考图 `render3d/testdata/golden/unlit_vertex_colors_scene.png` 比对，并在无界面 `gpu.View` 上同时验证完整能力与 `nsgotest.NoGPUCompute`（WebGL 2 / GLES 3.0）配置与 `EvaluateUnlit` 的像素一致性。

## 卡通着色（`ToonMaterial`、`ToonRenderer`）

`ToonMaterial` 与 `ToonRenderer` 绘制卡通/赛璐璐着色：分档的漫反射光照（或 1D 色阶纹理）、硬边阶梯 Blinn-Phong 高光、菲涅尔边缘光以及反转外壳描边。着色器（`ToonWGSL`、`ToonOutlineWGSL`）只用顶点与片元阶段，因此可在 WebGPU、Metal、Vulkan、Direct3D 11、OpenGL 3.3、OpenGL ES 3.0、WebGL 2 与 NSGo 软件渲染器上运行：

```go
defaults, err := render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Retained: true})
renderer, err := render3d.NewToonRenderer(cx, dev, render3d.ToonRendererOptions{
	CameraLayout: camBuf.Layout(),
	DepthFormat:  gpu.FormatDepth24Plus,
	Retained:     true,
})
spec := render3d.DefaultToonMaterial()
spec.BaseColorFactor = [4]float32{0.94, 0.34, 0.24, 1}
spec.OutlineWidth = 0.045
heroMat, err := renderer.NewMaterial(cx, dev, defaults, spec, "hero")

// 硬边网格（立方体、低模道具）需要共享棱角法线，描边才不会开裂：
boxOutlineCPU, err := render3d.SmoothOutlineNormals(boxMesh)
boxOutline, err := render3d.UploadMesh(cx, dev, boxOutlineCPU, render3d.MeshUpload{Label: "box-outline"})

// 在 OnFrame 中、带深度附件的渲染通道内：
light, err := render3d.ToonLightFromRig(rig) // 或 render3d.DefaultToonLight()
err = renderer.Draw(dev, pass, camBuf.BindGroup(), light,
	render3d.ToonDraw{Mesh: sphereMesh, Material: heroMat, Transform: sphereXform},
	render3d.ToonDraw{Mesh: boxGPU, OutlineMesh: boxOutline, Material: boxMat, Transform: boxXform},
)
```

- **分档与色阶纹理**：`Bands` 选择 2 到 8 档漫反射（`0` 表示 `3`），随 `N·L` 从 `ShadowColor` 过渡到完全受光；`BandSmoothness`（`[0, 0.5]`）柔化档位边界（`0` 为硬切分）。`RampTexture` 按 `u = clamp(N·L, 0, 1)` 采样，用美术绘制的色阶替代分档；未提供 `RampSampler` 时，材质会创建线性 clamp 采样器，避免色阶两端相互回绕。
- **高光**：`SpecularColor`、`SpecularPower`（`0` 表示 `32`）、`SpecularThreshold` 与 `SpecularSmoothness` 在受光面添加阶梯 Blinn-Phong 高光；`RimColor`、`RimThreshold` 与 `RimSmoothness` 基于 `1 - N·V` 添加菲涅尔边缘光。
- **光源**：`ToonLight` 包含一个 `DirectionalLight` 主光（对其 `N·L` 分档）和一个 `AmbientLight` 环境光，约定与 `LightRig` 相同：`Direction` 是光线行进的方向，方向为零是错误，强度 `0` 关闭该光源，错误都包装 `ErrInvalidLight`。`ToonLightFromRig` 取场景光照组的第一个平行光与环境光；点光源不参与。
- **绑定组**：`CameraGroup`（0）、`ToonMaterialGroup`（1，与 `MaterialGroup` 同一槽位）和 `ToonSceneGroup`（2，每次绘制的模型矩阵与主光，在 `ToonRenderer` 中使用动态偏移），蒙皮管线另有 `ToonSkinGroup`（3）存放关节矩阵调色板。
- **材质**：`NewGPUToonMaterial` 与 `ToonRenderer.NewMaterial` 接收共享的 `MaterialDefaults`，省略的纹理与采样器绑定其中的白色纹理与采样器，与 `NewGPUMaterial` 一致。`GPUToonMaterial.Update` 零分配地重写 uniform，但不能替换纹理或采样器。
- **描边**：描边管线（`NewToonOutlinePipeline`，`gpu.CullFront`）把背面沿法线外推 `OutlineWidth` 并以 `OutlineColor` 填充；描边 alpha 为 `0` 或宽度为 `0` 时关闭描边。宽度以世界单位计；开启 `OutlineClipSpace` 时以 NDC y 单位计，只要相机宽高比与视口一致，在任何距离、任何方向上都是 `OutlineWidth × 视口高度 / 2` 像素。`SmoothOutlineNormals` 对同一位置（坐标按 1e-5 取整后相等）的顶点法线按角的大小加权平均，网格无效时返回包装 `ErrInvalidMesh` 的错误。
- **绘制**：`ToonRenderer.Draw` 先画描边再画卡通着色表面，均为不透明并写入深度。在一次提交前可以调用任意多次，绘入同一个或多个通道：每次调用把每次绘制的 uniform 写在本帧之前调用用过的槽位之后。在 `gpu.Frame` 中，`dev.FrameIndex()` 前进时槽位自动回到起点；直接用 `dev.Submit` 提交的代码每帧调用一次 `ToonRenderer.Begin`（两次调用之间最多 `MaxToonDrawsPerFrame` 次绘制）。渲染器、设备、通道或相机绑定组为 nil 或已关闭时，`Draw` 返回 `gpu.Error`。需要混合的卡通表面，用 `NewToonPipeline` 与 `NewToonOutlinePipeline` 并设置 `ToonPipelineOptions.Blend` 构建管线。
- **蒙皮角色**（#3636）：把 `ToonRendererOptions.SkinLayout` 设为 `GPUSkinPalette.Layout()` 后，`NewToonRenderer` 还会构建蒙皮管线（`ToonSkinnedWGSL`、`ToonSkinnedOutlineWGSL`），`ToonRenderer.DrawSkinned` 绘制 `ToonSkinnedDraw{Mesh, OutlineMesh, Palette, Material, Transform}`：`GPUSkinnedMesh` 及其 `GPUSkinPalette`，后者绑定在 `ToonSkinGroup`（3），即 WebGPU 与 WebGL 2 保证的四个绑定组中的最后一个。顶点阶段先对位置和法线做蒙皮，再应用 `Transform`，然后与静态着色器完全相同地分档、高光、边缘光并外推描边，因此描边在世界空间与裁剪空间下都跟随姿势。与光照 PBR 蒙皮一样，配合 `SkinJointMatrices`（世界空间关节）使用单位 `Transform`，或配合网格局部关节（如 anim3d 的 `Player.SkinMatricesForNode`）使用网格节点的世界矩阵。`Draw` 与 `DrawSkinned` 共用本帧的 uniform 槽位，可以混用；渲染器未设置 `SkinLayout` 时 `DrawSkinned` 返回 `gpu.Error`。`NewToonPipeline` 与 `NewToonOutlinePipeline` 接受同样的 `ToonPipelineOptions.SkinLayout`。脸部 SDF 阴影模式暂未包含。
- **VRM 1.0 MToon 扩展**：`ToonMaterial` 同时支持 `ShadeMultiplyTexture`、`ShadingShift` / `ShadingShiftTexture` / `ShadingShiftTextureScale`、`MatcapFactor` / `MatcapTexture`（视图空间球面法线采样）、`RimMultiplyTexture`、`GIEqualizationFactor` / `UniformGI`、`RenderQueueOffset`（`ToonRenderer.Draw` 与 `DrawSkinned` 中的稳定绘制排序）以及确定性 UV 动画（`UVAnimationMaskTexture` 蓝色通道、`UVAnimationScrollX`、`UVAnimationScrollY`、`UVAnimationRotation`、`UVAnimationTime`）；所有新增字段省略时均保持零开销的向后兼容默认行为。
- **CPU 参考与测试**：`EvaluateToon` 与 `ToonQuantizeBand` 用 Go 计算 `ToonWGSL` 的结果。`render3d` 的测试把多物体场景与 `render3d/testdata/golden/toon_scene.png` 比对（`UPDATE_GOLDEN=1` 重写参考图），在无界面 `gpu.View` 上分别以完整配置与 `nsgotest.NoGPUCompute` 绘制，验证 `Retained` 渲染器在设备丢失后恢复、一次提交前绘制两次，以及宽视口上的裁剪空间描边。

## 自定义着色器材质（`CustomMaterial`）

`NewCustomMaterial` 将使用 **WGSL**（`ShaderWGSL`）或 **Kage**（`ShaderKage`）编写并声明强类型参数（`ShaderParamDesc`）的自定义 3D 材质编译到 NSGo `gpu.Device` 上，并在所属 `core.Scope` 内统一管理 std140 uniform 缓冲、`@group(1)` 绑定组（`CustomMaterialGroup`，与 `MaterialGroup` 是同一个槽位）、1×1 占位纹理与渲染管线。`GPUMaterial` 与 `MaterialBindingsWGSL` 为自定义着色器提供固定的 glTF 金属度-粗糙度绑定，`CustomMaterial` 则让着色器声明自己的参数与纹理：

```go
mat, err := render3d.NewCustomMaterial(cx, dev, render3d.CustomShaderDesc{
	Label:        "hologram",
	Language:     render3d.ShaderWGSL, // 或 render3d.ShaderKage
	CameraLayout: camBuf.Layout(),     // 将 CameraWGSL 绑定在 @group(0)；裁剪空间着色器可省略
	DrawLayout:   draw.Layout(),       // 可选：@group(2) 上的 PBRDrawBuffer，提供逐次绘制的模型矩阵
	DepthFormat:  gpu.FormatDepth24Plus,
	Cull:         gpu.CullBack,
	Retained:     true,                // 支持 GPU 设备丢失后自动恢复
	Params: []render3d.ShaderParamDesc{
		{Name: "intensity", Kind: render3d.ParamFloat, Default: float32(1.0)},
		{Name: "light_dir", Kind: render3d.ParamVec3, Default: math3d.Vec3{X: 0.4, Y: 0.85, Z: 0.35}},
		{Name: "tint", Kind: render3d.ParamColor, Default: core.RGB(0xf0c878)},
		{Name: "albedo", Kind: render3d.ParamTexture},
	},
	Source: myWGSLSource,
})

// 运行时更新参数，并在绘制前同步脏数据：
_ = mat.SetFloat("intensity", 1.5)
_ = mat.SetColor("tint", core.RGB(0x55d0ff))
_ = mat.SetTexture("albedo", tex, samp) // tex 为 nil 时恢复 1x1 默认纹理；samp 为 nil 时使用默认线性重复采样器
_ = mat.Sync(dev)                       // 参数未变化时零分配

// 在 OnFrame 中：
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
pass.SetBindGroup(render3d.PBRDrawGroup, draw.BindGroup())
mat.Draw(pass, mesh) // 设置管线、绑定 @group(1) 并绘制网格
```

- **声明式参数类型与 std140 布局**：支持 `ParamFloat`（`f32`）、`ParamVec2`（`vec2<f32>`）、`ParamVec3`（`vec3<f32>`）、`ParamVec4` / `ParamColor`（`vec4<f32>`）、`ParamInt`（`i32`）、`ParamBool`（`u32`，`0`/`1`，满足可移植 uniform 结构体约束）、`ParamMat3`（`mat3x3<f32>`，16 字节对齐、每列步长 16 字节、std140 总大小 48 字节）、`ParamMat4`（`mat4x4<f32>`，64 字节）、`ParamTexture`（`texture_2d<f32>` 与 `<name>_sampler`）、`ParamTexture3D`（`texture_3d<f32>`，仅限 WGSL，受 `Device.SupportsTexture3D` 门控）、`ParamTexture2DArray`（`texture_2d_array<f32>`，仅限 WGSL）、`ParamTextureCube`（`texture_cube<f32>`，仅限 WGSL）、`ParamDepthTexture`（`texture_depth_2d`，仅限 WGSL；默认配对非滤波最近邻 `sampler`，当 `ShaderParamDesc.Compare` 非零即非 `CompareUndefined` 时生成 `sampler_comparison`）以及 `ParamStorageBuffer`（只读 `var<storage, read>`，仅限 WGSL，每阶段最多 `MaxCustomStorageBuffers` = 8 个，受 `gpu.Features.StorageBuffers` 门控，默认元素类型 `array<vec4<f32>>`，可通过 `ShaderParamDesc.StorageType` 自定义）。所有非纹理、非存储缓冲参数按声明顺序以 WGSL/std140 对齐规则打包至 `@group(1) @binding(0)`（`material`，可通过 `ComputeUniformLayout`、`ParamOffset`、`UniformSize` 查询），随后依次为纹理/采样器对（`ParamBinding`）与只读存储缓冲（`ParamStorageBinding`）。未绑定的纹理槽位自动使用 1×1(×1/×6) 占位纹理（颜色/3D/数组/立方体纹理默认不透明白色，可通过 `ShaderParamDesc.Default` 自定义；`ParamDepthTexture` 自动分配 1×1 `FormatDepth32Float` 占位深度纹理），未绑定的存储缓冲槽位自动使用全零 64 字节只读占位缓冲。
- **WGSL 与 Kage 着色器**：`ShaderWGSL` 在设置了 `CameraLayout` 且源码未在 `@group(0)` 中声明任何绑定时前置 `CameraWGSL`，并前置生成的 `MaterialParams` 与纹理绑定声明，除非设置 `ManualBindings: true`（此时由源码自行声明 `@group(1)`）。`ShaderKage` 解析 Kage 的 `var <Name> float|vec2|vec3|vec4|mat3|mat4|int|bool` 声明、辅助函数以及 `func Surface(uv vec2, normal vec3, worldPos vec3) vec4`（或 `func Fragment(dst vec4, pos vec2) vec4`），翻译为可移植 WGSL，支持 `sample(<tex>, uv)` 与 `image0At(uv)` 采样。`Prelude` 把调用方的 WGSL 放在生成的声明之后；Kage 内置函数 `sceneDecals(worldPos, normal, rgb)` 调用 `Prelude` 声明的 `scene_decals_draw` 并传入 `pbr_draw.visibility`，因此还需要 `DrawLayout`（`scenemodel` 为[场景贴花](scenemodel.md#自定义着色器材质)提供这两者）。与 2D Kage 不同，`Fragment` 的 `pos` 是网格的归一化 UV 而不是纹素坐标，`dst` 是片元的帧缓冲位置，`imageNAt` 使用纹理的采样器（默认线性重复）采样，因此超出图像范围时会环绕，而不是返回透明。NSGo 与浏览器一样拒绝缺少必要括号的 WGSL 运算符组合：应写 `(a && b) || c` 与 `(x * k) ^ y`，不能写 `a && b || c` 或 `x * k ^ y`；同一参数列表中的 `<` 与 `>` 会被读作模板，应写 `select((a < b), c > d, e)`。
- **位置与光照**：未设置 `DrawLayout` 时，Kage 顶点阶段原样传递位置与法线，`worldPos` 与 `normal` 处于物体空间，网格绘制在其顶点所在的位置。将 `DrawLayout` 设为 `PBRDrawBuffer` 的布局并在 `PBRDrawGroup`（group 2）绑定其绑定组后，Kage 着色器会用 `PBRDrawUniform` 的模型矩阵变换位置、用其法线矩阵变换法线，`worldPos` 与 `normal` 即处于世界空间；WGSL 着色器则像 `LitPBRWGSL` 一样自行声明该块。`ExtraLayout` 为着色器自行声明的绑定增加 group 3，例如用 `LightWGSLForGroup(3)` 声明的 `GPULightBuffer`（`LightWGSL` 使用的 group 1 已被材质占用），或用 `ShadowWGSL` 声明的 `DirectionalShadowMap`；它要求同时设置 `DrawLayout`。`Bind` 与 `Draw` 只绑定 group 1，group 0、2、3 由调用方绑定。
- **顶点输入与阴影入口**（仅 WGSL，且使用 `MeshVertexLayout`、不设 `InstanceLayouts`）：`VertexInputs` 声明额外的网格属性，按顺序从 `@location(3)` 起读取，数据来自 `VertexInputSlot` 处的第二个顶点缓冲：`uv1`（`vec2<f32>`，`Mesh.UV2s`）、`color0`（`vec4<f32>`，线性的 `LinearColors` 或解码后的 `Colors`，缺失时为白色）、`joints0`（`vec4<u32>`）、`weights0`（`vec4<f32>`）与 `custom:_NAME`（来自 `Mesh.Custom` 的 `vec4<f32>`），最多 `MaxVertexInputs` 个。`UploadVertexInputs` 由 `VertexInputSource` 构建该缓冲，材质或其实例的 `DrawWithInputs` 用它绘制；对这类材质 `Draw` 不记录任何绘制。`ShadowEntry` 指定的 `@vertex` 入口（为空时取名为 `vs_shadow` 的入口）会在 `DirectionalShadowMap`、`CascadedShadowMap`、`VSMShadowMap`、`SpotShadowMap`、`SpotShadowAtlas`、`PointShadowMap` 或 `PointShadowAtlas` 通过 `DrawCustomCaster` 绘制 `CustomCaster` 时取代深度着色器：此时 `camera` 表示光源（`view_proj` 为光源的视图投影，`eye` 为指向方向光的方向或局部光源的位置），`Frame` 材质的 `frame` 来自投射体的 `FrameBuffer`，group 1 为材质或投射体实例的参数，调用方像主通道一样绑定 group 2 与 3，因此顶点位移后的表面会投下位移后的阴影。声明了二者之一时，纹理对顶点阶段可见。
- **纹理与存储缓冲切换**：`Sync` 会保留最近绑定的 8 种纹理/采样器/存储缓冲组合的绑定组，因此在少量资源之间交替（序列帧动画、乒乓渲染目标或计算着色器输出）时会复用它们而不产生分配；被淘汰的绑定组会延迟退休，在 `BeginFrame` 或 `Close` 时释放，不在编码器中途关闭。
- **帧时间与逐对象取值**：设置 `Frame: true` 后，第 0 组还在 `@binding(1)`（`FrameBinding`）放置 `frame` uniform：`FrameWGSL` 声明以秒计的 `frame.time`、`frame.delta` 和帧计数 `frame.frame`，WGSL 或 Kage 源码读取 `frame` 的字段时会接在 `CameraWGSL` 之后自动加入。`NewFrameBuffer` 围绕一个 `CameraBuffer` 建出这一组，每帧由 `FrameBuffer.Write` 更新；把 `FrameBuffer.Layout()` 传给 `CameraLayout`，并在 `CameraGroup` 绑定 `FrameBuffer.BindGroup()`。`NewInstance` 返回一个持有自己那份 uniform 值的 `CustomMaterialInstance`，设置方法和 `ApplyMap` 与材质相同（纹理和存储缓冲仍用材质的），因此共用同一管线的对象可以通过各自实例的 `Sync` 和 `Draw` 以不同取值绘制。
- **严格校验与全后端编译检查**：强类型设置方法（`SetFloat`、`SetVec2`、`SetVec3`、`SetVec4`、`SetColor`、`SetInt`、`SetBool`、`SetMat3`、`SetMat4`、`SetTexture`、`SetTexture3D`、`SetTexture3DWithSampler`、`SetTexture2DArray`、`SetTexture2DArrayWithSampler`、`SetTextureCube`、`SetTextureCubeWithSampler`、`SetDepthTexture`、`SetDepthTextureWithSampler`、`SetRawDepthTexture`、`SetRawDepthTextureWithSampler`、`SetStorageBuffer`）及原子批量更新 `ApplyMap` 会拒绝未知参数名、类型不匹配、非有限数值（`NaN`/`Inf`）、对 `ParamDepthTexture` 传入非深度纹理或比较模式不匹配的采样器、缺少 `gpu.UsageStorage` 标志的缓冲以及超出 `Min`/`Max` 范围的值，返回 `*CustomMaterialError`，它同时匹配 `ErrInvalidCustomMaterial` 与 `ErrInvalidMaterial`（在不支持 `StorageBuffers` 或 3D 纹理的设备上同时匹配 `gpu.ErrUnsupported`）。其 `Line` 是源码行号，由 Kage 翻译出的代码中的 WGSL 错误也同样如此。`ApplyMap` 使用各槽位的默认采样器绑定纹理（`ParamTextureCube` 优先复用立方体贴图自带采样器）。`CompileCheck` / `CompileCheckDesc` 无需打开 `gpu.View` 即可验证着色器在 MSL、HLSL、GLSL 3.30、GLSL ES 3.00（WebGL 2 / Android）与 WGSL 全部后端上的管线编译。`ByteSize` 为 `RenderStats` 与 `Budget` 报告 uniform 缓冲、占位纹理与占位存储缓冲的大小。
- **自定义顶点布局与多流实例化**：设置 `CustomShaderDesc.VertexLayout` 可覆盖 0 号槽位布局（例如 `ColoredVertexLayout` 或自定义 `StepVertex` 布局），设置 `CustomShaderDesc.InstanceLayouts` 可在 `1..N` 号槽位声明一个或多个 `InstanceStreamLayout`。`CustomShaderDesc.Validate` 与 `NewCustomMaterial` 会拒绝 0 号槽位与所有实例流之间的重复 `@location` 冲突、未对齐偏移、非法步长及超限数量（`ErrInvalidCustomMaterial` / `ErrInvalidInstanceAttribute`）。绘制时调用 `DrawInstanced`、`DrawColoredInstanced`、`DrawInstancedGeometry`、`DrawInstancedGeometryRange` 或 `BindInstanced`。
- **多渲染目标输出（`ColorTargets`）**：在 `ShaderWGSL` 材质上设置 `CustomShaderDesc.ColorTargets`（`[]gpu.ColorTargetState`，数量上限为 `dev.Limits().MaxColorAttachments`，与 `ColorFormat`/`Blend` 互斥），即可让返回含 `@location(0)`、`@location(1)`、`@location(2)` 等字段结构体的片元着色器在单通道内写入多个附件，并为每个目标独立配置 `Format`、`Blend` 与 `WriteMask`（零值默认 `gpu.ColorWriteAll`；`ShaderKage` 最多支持单个颜色目标）。`CompileCheckDesc` 会验证跨后端 MRT 降级编译，`ColorTargets()` 与 `ColorTargetCount()` 用于查询已编译的目标列表。可直接传入 MRT `RenderTexture` 的 `rt.ColorTargets()`，并在后续通道中通过 `SetTexture(name, rt.ColorGPUTexture(i), samp)` 绑定各输出附件。
- **场景级覆盖材质（`scenemodel.Renderer.SetOverrideMaterial`）**：将调用方持有的 `*CustomMaterial`（编译时传入 `CameraLayout: r.CameraLayout()` 与 `DrawLayout: r.DrawLayout()`）传给 `scenemodel.Renderer.SetOverrideMaterial`，即可在复用视锥/图层裁剪、LOD、变形目标、CPU 同步蒙皮与世界变换的同时，用同一自定义着色器绘制全部不透明、透射与半透明网格（并自动绕过合批实例化）；传入 `nil` 即恢复正常着色。
- **参考渲染验证**：`render3d` 的测试将 WGSL 与 Kage 自定义材质的渲染结果与参考图（`render3d/testdata/golden/custom_material_wgsl.png` 和 `custom_material_kage.png`）比对，检查 NSGo 为五个后端翻译出的着色器，并在无界面 `gpu.View` 上同时覆盖 `full` 与 `nsgotest.NoGPUCompute`（WebGL 2 / GLES 3.0）配置、`Retained` 设备丢失恢复及稳态零分配更新；设置 `UPDATE_GOLDEN=1` 可重写参考图。

## 内置 PBR 着色器钩子（`PBRShaderHooks` / `HookedPBRMaterial`）

`NewHookedPBRMaterial`（或 `Material.WithHooks`）通过结构化的 WGSL `VertexHook` 与 `SurfaceHook` 片段以及强类型自定义参数（`[]ShaderParamDesc`，含 `ParamMat3`、`ParamMat4`、`ParamTexture` 与 `ParamStorageBuffer`）扩展内置 glTF 2.0 金属度-粗糙度 PBR 着色器，无需重写光照、阴影、IBL、清漆、绒面、SSAO、雾效或色调映射：

```go
mat, err := baseMat.WithHooks(cx, dev, defaults, render3d.PBRShaderHooks{
	VertexHook: `
pos.y = pos.y + sin(pos.x * 2.0 + time) * params.wave_amp;
`,
	SurfaceHook: `
if (uv.x < params.dissolve) { discard; }
if (world_pos.y > params.snow_height) {
	base_color = vec3<f32>(0.92, 0.95, 1.0);
	roughness = 0.85;
}
`,
	ShadowAlphaTest: true,
	Params: []render3d.ShaderParamDesc{
		{Name: "wave_amp", Kind: render3d.ParamFloat, Default: float32(0.1)},
		{Name: "dissolve", Kind: render3d.ParamFloat, Default: float32(0.0)},
		{Name: "snow_height", Kind: render3d.ParamFloat, Default: float32(2.0)},
	},
}, render3d.HookedPBRMaterialOptions{
	Label:           "snow-dissolve",
	CameraLayout:    camBuf.Layout(),
	LightLayout:     clustered.Layout(),
	ClusteredLights: true,
	CSMLayout:       csm.Layout(),
	InlineFog:       true,
	EnableSSAO:      true,
	InlineIBL:       true,
	ToneMap:         render3d.ToneMapACES,
	DepthFormat:     gpu.FormatDepth32Float,
	Retained:        true,
})
```

- **钩子契约与变形阴影投射**：`HookedPBRMaterial` 面向标准网格（`GPUMesh`）与顶点色网格（`GPUColoredMesh`，配合 `VertexColors: true`），不涵盖 GPU 蒙皮或多流实例化（实例化自定义着色器请使用 `CustomMaterial`）。`VertexHook` 在 MVP 投影与阴影贴图投影之前执行，提供可修改的 `pos`、`world_pos`、`normal`、`world_normal`、`tangent`、`uv`（以及只读 `time` 与 `params`）。`DrawShadowCaster`、`DrawDirectionalShadowCaster`、`DrawCSMCaster`、`DrawSpotShadowCaster`、`DrawSpotShadowAtlasCaster` 与 `DrawPointShadowCaster`（以及对应的 `DrawColored*` 辅助方法）会执行同一个 `VertexHook`（并在开启 `ShadowAlphaTest` 时执行 `SurfaceHook` 的 `discard`），使顶点变形或溶解镂空的网格自动投射一致的变形/镂空阴影。
- **表面钩子与完整 PBR 光照栈**：`SurfaceHook` 在纹理采样与法线扰动之后执行，提供可修改的 `base_color`、`alpha`、`metallic`、`roughness`、`normal`、`emissive`、`ao`、`clearcoat`、`clearcoat_roughness`、`sheen_color`、`sheen_roughness`（并允许 `discard`），随后直接接入内置直接光/分簇光照、方向光/CSM/聚光/点光阴影、SSAO（`EnableSSAO` + `SetSSAOTexture`）、IBL（`InlineIBL` + `SetIBL`、`IBLLayout` 或 `ProbeIBLLayout`）、清漆/绒面（`SetSheen`）、雾效（`InlineFog` + `SetFog` 或 `FogLayout`）与色调映射（`ToneMapNone`、`ToneMapReinhard`、`ToneMapACES` 或 `LinearOutput`）。
- **动态偏移环形缓冲与校验**：内置 PBR uniform、自定义参数与阴影投射器变换各自使用按 `max(256, dev.Limits().MinUniformBufferAlignment)` 对齐的动态偏移 uniform 环形缓冲，并在 `BeginFrame` / `Close` 时延迟释放退休资源，确保同一编码器内多次绘制互不覆盖。`CompileCheckPBRHooks` 与 `CompileCheckHookedPBRMaterial` 无需打开 `gpu.View` 即可验证前向与阴影投射器管线在五个后端上的编译，失败时返回带阶段与源码行号诊断的 `*PBRHookError`（同时匹配 `ErrInvalidPBRHook` 与 `ErrInvalidMaterial`）。

## 按预算跨帧异步 GPU 上传（`Uploader`）

`Uploader` 在后台工作协程上完成网格、纹理和原始 GPU 数据的解码与 CPU 打包；每帧调用一次的 `Uploader.Step` 再按每帧字节预算把结果分块写入 `gpu.Device`，加载大型 3D 模型时不会卡住某一帧：

```go
gpu.View(cx, gpu.ViewProps{
	DepthFormat: gpu.FormatDepth24Plus,
	OnReady: func(dev *gpu.Device) {
		uploader = render3d.NewUploader(cx, dev, render3d.UploaderOptions{
			BytesPerFrame: 2 * 1024 * 1024, // 每帧 2 MiB（默认 4 MiB）
			ChunkBytes:    256 * 1024,      // 单次写入 256 KiB
			Workers:       2,               // 后台解码协程数
		})

		meshHandle = uploader.QueueMesh(ctx, render3d.PriorityHigh, func(ctx context.Context) (render3d.Mesh, error) {
			return loadAndDecodeMesh(ctx, "hero.glb")
		}, func(g *render3d.GPUMesh, err error) {
			if err == nil {
				heroMesh = g
			}
		}, render3d.MeshUpload{Label: "hero", Retained: true})

		texHandle = uploader.QueueTexture(ctx, render3d.PriorityNormal, func(ctx context.Context) (image.Image, error) {
			return decodeTexturePNG(ctx, "hero_albedo.png")
		}, func(tex *render3d.GPUTexture, err error) {
			if err == nil {
				heroAlbedo, _ = render3d.BindTexture(cx, dev, texLayout, tex, sampler)
			}
		}, render3d.TextureUpload{Label: "hero_albedo", SRGB: true, Mipmaps: true, Retained: true})
	},
	OnFrame: func(frame *gpu.Frame) {
		stats := uploader.Step() // 在引擎协程上最多写入 BytesPerFrame 字节
		_ = stats
		// 用已经就绪的网格与纹理绘制本帧……
	},
})
```

- **可直接替换同步上传**：`QueueMesh` 接受与 `UploadMesh` 相同的 `MeshUpload` 选项，交付 `GPUMesh`（`QueueColoredMesh` 对 `ColoredMesh` 与 `GPUColoredMesh` 提供同等支持）；`QueueTexture` 与 `QueueTexturePixels` 接受与 `UploadTexture`、`UploadTexturePixels` 相同的 `TextureUpload` 选项，交付的 `GPUTexture` 纹素相同：同样按 `TextureUpload.Precision` 做直通 alpha 转换、同样的 mip 链（sRGB 纹理在线性光下做盒式滤波），因此可以直接用于 `BindTexture`，也计入 `GPUTexture.ByteSize`。每个 `Queue*` 调用另带一个 `UploadPriority`。
- **后台解码，引擎协程上传**：解码回调、网格校验与打包、图像转换和 mip 生成在工作协程上执行；GPU 资源创建、分块写入（`WriteBuffer`、`WriteTextureRegion`、`WriteTexture`）和 `onReady` 回调在调用 `Step` 的协程上执行。`Queue*` 调用能当场报告的错误（解码函数为 nil、上传器已关闭、队列已满）会在调用返回前、在调用方协程上调用 `onReady`。
- **每帧字节预算**：`UploaderOptions.BytesPerFrame`（默认 `DefaultUploadBytesPerFrame`，4 MiB）与 `ChunkBytes`（默认 `DefaultUploadChunkBytes`，256 KiB）限制每次 `Step` 写入的字节数，可用 `SetBytesPerFrame`、`SetChunkBytes` 在运行时调整，例如在加载画面调高预算、在游玩时调低。预算限制的是每帧的上传量，不是时间上限。缓冲按 4 字节对齐的偏移拆分；未压缩纹理按 mip 级别、行带拆分，一行超出剩余预算时再拆成行的一部分；块压缩纹理按块行拆分。`MaxDecodedBytes` 限制已解码、等待 `Step` 的上传占用的内存：达到上限时工作协程暂停。
- **原始缓冲与纹理**：`QueueRawBuffer` 流式上传自定义顶点、存储或 uniform 缓冲（`RawBufferUpload`）；`QueueRawTexture` 流式上传预编码或块压缩的 mip 链、数组层和立方体贴图面（`RawTextureUpload`、`TextureMipData`），交付 `gpu.Texture`。
- **优先级与取消**：`PriorityHigh`、`PriorityNormal`、`PriorityLow` 同时决定解码队列和上传队列的顺序（同一优先级先进先出），高优先级资产会在下一个分块抢占上传到一半的低优先级资产。每个 `Queue*` 调用返回 `*UploadHandle`，其 `State()`、`Progress()`、`Err()`、`Done()` 与 `Cancel()` 可在任意协程调用。
- **生命周期**：向 `NewUploader` 传入 `*core.Scope` 后，作用域销毁时会关闭上传器。`Close` 取消未完成的解码、等待全部工作协程退出、释放上传到一半的 GPU 资源，并以 `ErrUploaderClosed` 调用每个未完成上传的 `onReady`；它须在调用 `Step` 的协程上执行，作用域销毁正是如此。无界面测试可传入 `nil` 并自行调用 `Close`。`UploaderOptions.MaxPending` 限制未完成上传的数量，超出时以 `ErrUploadQueueFull` 失败。

## HDR 渲染、色调映射与伽马（`HDRTarget`、`ToneMapPass`）

将场景的线性辐亮度渲染到 `HDRTarget`（`gpu.FormatRGBA16Float`，在 `SupportsHDR(dev)` 为 false 的设备上回退到 `gpu.FormatRGBA8Unorm`），再用 `ToneMapPass` 解析到显示目标。render3d 自带的着色器默认会做色调映射并编码为 sRGB，因此绘制到 HDR 目标时要使用它们的线性输出模式：光照 PBR 用 `LitPBRPipelineOptions.LinearOutput`（通过 `NewLitPBRPipelineWithOptions`，可带雾或 IBL），材质用 `MaterialPipelineOptions.LinearOutput`。不开启时，图像会被色调映射和伽马编码两次，HDR 目标里也只存着已被钳位到 `[0, 1]` 的值。场景文件可直接使用 `scenemodel.PostTarget`，它把 HDR 目标、色调映射通道以及环境的调色与 LUT 组合在一起（[scenemodel](scenemodel.md#hdr-后处理目标与调色)）。

```go
var (
	hdr      *render3d.HDRTarget
	pipe     *gpu.Pipeline
	tonePass *render3d.ToneMapPass
	setupErr error
)

gpu.View(cx, gpu.ViewProps{
	OnReady: func(dev *gpu.Device) {
		if tonePass != nil {
			tonePass.SetDevice(dev) // 设备丢失后，保留的资源会原地恢复
			return
		}
		w, h := dev.SurfaceSize()
		hdr, setupErr = render3d.NewHDRTarget(cx, dev, render3d.HDRTargetDesc{
			Label:       "scene-hdr",
			Width:       uint32(w),
			Height:      uint32(h),
			DepthFormat: gpu.FormatDepth24Plus,
			Retained:    true,
		})
		if setupErr != nil {
			return
		}
		pipe, setupErr = render3d.NewLitPBRPipelineWithOptions(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), render3d.LitPBRPipelineOptions{
			ColorFormat:  hdr.Format(),
			DepthFormat:  gpu.FormatDepth24Plus,
			LinearOutput: true,
		})
		if setupErr != nil {
			return
		}
		tonePass, setupErr = render3d.NewToneMapPass(cx, dev, render3d.ToneMapPassDesc{
			Label:        "tonemap",
			TargetFormat: dev.SurfaceFormat(),
			Retained:     true,
		})
	},
	OnFrame: func(frame *gpu.Frame) {
		if setupErr != nil || tonePass == nil {
			return
		}
		w, h := frame.Size()
		if err := hdr.Resize(frame.Device(), uint32(w), uint32(h)); err != nil {
			return
		}

		// 1. 以线性 HDR 辐亮度渲染场景（保留大于 1.0 的值）：
		scenePass := frame.BeginRenderPass(hdr.RenderPassDesc(core.RGB(0x0a0e18), 1))
		scenePass.SetPipeline(pipe)
		scenePass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		lightBuf.Bind(scenePass)
		scenePass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
		mesh.Draw(scenePass)
		scenePass.End()

		// 2. 色调映射并编码为 sRGB 输出到交换链：
		opts := render3d.DefaultToneMapOptions()
		opts.Operator = render3d.ToneMapAgX
		opts.Exposure = render3d.ExposureFromEV(0.5)
		displayPass := frame.BeginRenderPass(gpu.RenderPassDesc{Label: "tonemap"})
		err := tonePass.DrawTarget(displayPass, frame.Device(), hdr, opts)
		displayPass.End()
		if err != nil {
			return
		}
		frame.Submit()
	},
})
```

`ToneMapOptions.Operator` 选择高光压缩曲线：

| 算子 | 曲线 | 适用场景 |
| --- | --- | --- |
| `ToneMapNone` | 线性钳位到 `[0, 1]` | 调试线性输入 |
| `ToneMapReinhard` | 逐通道 `c / (1 + c)` | 简单的平滑高光滚降 |
| `ToneMapACES`（`DefaultToneMapOptions`） | Narkowicz ACES 电影拟合曲线 | 高对比度电影观感 |
| `ToneMapNeutral` | Khronos PBR Neutral | 忠实保留中间调色相与 PBR 资产预览 |
| `ToneMapAgX` | Troy Sobotka AgX 默认观感 | 高光平滑去饱和且不偏色 |

- **曝光**：`ToneMapOptions.Exposure` 是线性倍数，可用 `ExposureFromEV(ev)` 按摄影档位计算（`0 -> 1.0`、`+1 -> 2.0`、`-1 -> 0.5`，档位钳位到 `[-126, 126]`，结果总为正数）。曝光为 `0` 时画面全黑，因此淡出到黑可以把它插值到 `0`；负数、NaN 和无穷大按 `1.0` 处理。请从 `DefaultToneMapOptions()` 开始设置，以免该字段的零值让画面变黑。
- **伽马与 sRGB**：当 `ToneMapOptions.Gamma <= 0`（默认）且 `LinearOutput` 为 false 时，`ToneMapPass` 应用精确的 IEC 61966-2-1 线性到 sRGB 传递函数（CPU 端为 `LinearToSRGBChannel` / `LinearToSRGB`，其逆为 `SRGBToLinearChannel` / `SRGBToLinear`）；正数 `Gamma`（如 `2.2`）应用 `pow(c, 1/Gamma)`。当 `ToneMapPassDesc.TargetFormat.IsSRGB()` 为真时，pass 输出线性的色调映射 RGB，由 sRGB 帧缓冲只编码一次，避免双重伽马。以 `LinearOutput` 绘制的材质用 `ToneMapReinhard` 加 `Gamma: 2.2` 解析后，与材质管线自身的输出一致。
- **溢出**：`RGBA16Float` 目标会把大于 65504 的值（例如强烈的镜面高光）存为 `+Inf`。pass 在曲线之前把曝光后的辐亮度钳位到 `[0, 65504]`，并把 NaN 变为 `0`（`ApplyToneMap` 同样如此），因此过曝的高光保持白色，而不会变黑。
- **动态分辨率**：用 HDR 的 `ColorFormat`（`PreferredHDRFormat(dev)`）创建 `DynamicResolutionTarget`，用 `Begin3D` 绘制场景，再调用 `ToneMapPass.DrawDynamicResolution` 代替 `Upscale`。它只对缩放后的子视口做色调映射，并在同一次绘制中用 pass 的采样器放大；不应用锐化滤镜。
- **每次提交一组参数**：每个 `ToneMapPass` 只有一个 uniform 缓冲，而缓冲写入会在本次提交的命令之前生效，因此同一个 pass 在一帧内记录的所有绘制都使用最后一次 `Draw` 的参数。要在一帧内以不同参数对多个视图做色调映射（分屏、画中画相机），请为每个视图各建一个 `ToneMapPass`。
- **广色域与 HDR 显示色彩管理（`ColorSpace`）**：`ToneMapOptions.OutputColorSpace` 默认为 `ColorSpaceAuto`，会依据 `gpu.Device.SurfaceColorSpace()`（`ColorSpaceFromGPU`）与目标纹理格式自动适配（`ResolveOutputColorSpace` / `ResolveColorSpace`），也可显式选择 `ColorSpaceSRGB`、`ColorSpaceLinearSRGB`、`ColorSpaceDisplayP3`、`ColorSpaceLinearDisplayP3`、`ColorSpaceExtendedLinearSRGB`（scRGB 线性 Rec.709，按 `gpu.ColorSpaceExtendedLinearSRGB` 的定义以 `1.0` 为 SDR 参考白，保留 `> 1.0` 高光与负值广色域通道）、`ColorSpaceHDR10PQ`（BT.2020 色域 + 归一化到 `10000 nits` 的 SMPTE ST 2084 PQ 传递函数）或 `ColorSpaceHDR10HLG`（BT.2020 色域 + ARIB STD-B67 HLG 传递函数）。`PaperWhiteNits`（默认 `DefaultPaperWhiteNits = 203`）与 `MaxLuminanceNits`（默认 `DefaultMaxLuminanceNits = 1000`）控制 HDR 高光平滑滚降上限（`MaxLuminanceNits / PaperWhiteNits`），避免高光被截断到 SDR `1.0`。在硬件 sRGB 目标（`TargetFormat.IsSRGB()`）上，`ColorSpaceSRGB` 与 `ColorSpaceDisplayP3` 输出目标色域的线性光，由硬件仅执行一次 sRGB 编码，杜绝双重伽马。色域矩阵（`LinearSRGBToDisplayP3`、`DisplayP3ToLinearSRGB`、`LinearSRGBToRec2020`、`Rec2020ToLinearSRGB`）与传递函数（`LinearToPQChannel` / `LinearToPQ`、`PQToLinearChannel` / `PQToLinear`、`LinearToHLGChannel` / `LinearToHLG`、`HLGToLinearChannel` / `HLGToLinear`）在 CPU 与 WGSL 间保持精确一致。在 `PostComposer` 中，自动色彩空间的色调映射之后若还有显示参考的通道（FXAA、镜头、`ShaderPass`），中间纹理写入 SDR sRGB，由合成器在最终写入时编码为 HDR 目标的色彩空间，因此只有色调映射是最后一个颜色通道时才保留高于纸白的高光。
- **分配与设备丢失**：`AppendToneMapUniforms` 零分配地编码 `ToneMapUniformSize`（160 字节）uniform 块，源纹理不变时 pass 复用其绑定组；每次绘制仍通过 `gpu.Device.WriteBuffer` 上传该块，而它会复制数据。在 `HDRTargetDesc` 与 `ToneMapPassDesc` 上开启 `Retained: true` 后，设备丢失时 NSGo 会重建纹理、采样器、uniform 缓冲、布局与管线，pass 会在下一次绘制时重建绑定组。
- **CPU 参考实现与可移植性**：`ApplyToneMap` 在 CPU 端镜像 `ToneMapWGSL`。由于 NSGo v0.3.0 的软件 GPU 对 `exp` 与 `log2` 内建函数返回 0，`ToneMapWGSL` 避开了它们（AgX 使用范围缩减多项式 `log2`），在完整 GPU 配置和 `nsgotest.NoGPUCompute`（WebGL 2 / OpenGL ES 3.0）下均可运行。
- **参考渲染**：测试通过光照 PBR 管线的线性输出模式绘制一个带自发光方块、高光远超 1.0 的场景，并与 `render3d/testdata/golden/tonemap_aces.png`、`tonemap_agx.png`、`tonemap_neutral.png` 比对；设置 `UPDATE_GOLDEN=1` 可重写参考图。另有测试经 `ApplyToneMap` 将光照 PBR 与材质的线性模式与 `ShadePoint`、`EvaluateMaterial` 比对。

## 抗锯齿（`MSAATarget`、`FXAAPass`）

`render3d` 在 GPU 设备支持时提供硬件多重采样抗锯齿（MSAA），并为单采样路径、后处理管线或不支持 MSAA 的设备提供全屏 FXAA 3.11 后处理通道：

| 模式（`AAMode`） | 行为 |
| --- | --- |
| `AANone` | 单采样（`1x`），不执行后处理。 |
| `AAFXAA` | 单采样渲染到离屏目标，随后执行 `FXAAPass`。 |
| `AAMSAA2x` | 请求 `2x` MSAA；由于 WebGPU 与 NSGo 仅暴露 `1x` 与 `4x` 采样数，`ClampSampleCount` 在 `Features.MSAA4x` 为真时提升为 `4x`，否则回退为 `1x`。 |
| `AAMSAA4x` | 请求 `4x` MSAA；`Features.MSAA4x` 为真时使用 `4x`，否则回退为 `1x`。 |
| `AASMAA` | 单采样渲染到离屏目标，随后执行三通道 `SMAAPass`（`sceneformat` 中对应 `"smaa"`）。 |
| `AATAA` | 单采样 Halton 抖动渲染，随后执行带速度重投影与 YCoCg 方差裁剪的 `TAAPass`（`sceneformat` 中对应 `"taa"`）。 |

`MSAATarget` 封装了离屏颜色（及可选深度）`gpu.RenderTarget`，并通过 `ClampSampleCount` 自动裁剪采样数。视口尺寸变化时调用 `Resize`（尺寸未变时为零分配空操作），将 `ColorAttachment` / `DepthStencilAttachment`（或 `RenderPassDesc`）传给 `BeginRenderPass`，最后通过 `OutputTexture` 获取可供后续通道采样或回读的单采样结果（多重采样时返回解析纹理，单采样时返回颜色纹理）：

```go
target, err := render3d.NewMSAATarget(cx, dev, render3d.MSAATargetDesc{
	Label:       "scene",
	Width:       uint32(w),
	Height:      uint32(h),
	ColorFormat: gpu.FormatRGBA8Unorm,
	DepthFormat: gpu.FormatDepth24Plus,
	SampleCount: mode.SampleCount(), // 自动通过 ClampSampleCount 裁剪
	Retained:    true,
})
// 在 OnFrame 中：
desc, err := target.RenderPassDesc(clearColor, 1.0)
if err != nil {
	return // 目标已关闭或设备已丢失
}
pass := frame.BeginRenderPass(desc)
// ... 使用 SampleCount: target.SampleCount() 的管线绘制 ...
pass.End()
resolved := target.OutputTexture()
```

多重采样时，`ColorAttachment` 会自动把 `ResolveTarget` 指向解析纹理，并将 `StoreOp` 设为 `gpu.StoreDiscard`，避免移动端/图块 GPU 写回临时多重采样缓冲；回退到 `1x` 时则使用 `gpu.StoreStore` 直接写入颜色纹理。目标已关闭或设备已丢失时，`ColorAttachment` 与 `RenderPassDesc` 返回错误，而不是返回纹理为 nil 的附件（NSGo 会把这样的附件画到视图的交换链上）。

- **深度**：深度附件默认是临时的：在通道开始时清除、结束时丢弃（深度模板格式的模板分量同样如此）。在 `MSAATargetDesc` 上设置 `KeepDepth: true` 可保存它，供后续通道读取 `DepthTexture()`；`4x` 目标的深度纹理是多重采样纹理。
- **内置管线绘入 MSAA 目标**（#3687）：`LitPBRPipelineOptions`、`MaterialPipelineOptions`、`ExtendedMaterialPipelineOptions` 与 `ToonPipelineOptions` 接受 `SampleCount`，经 `ClampSampleCount` 解析（0 与 1 仍为单采样），因此内置的光照 PBR、材质、扩展材质与卡通管线可以绘入 4x 的 `MSAATarget` 或 `HDRTarget`（`UnlitPipelineOptions` 原本已有该字段）。请传入目标的 `SampleCount()`；采样数与通道附件不一致的管线，其绘制会被跳过并报错。
- **跨设备的采样数**：目标会记住请求的采样数，`Resize` 按当前设备重新裁剪；裁剪结果变化时，即使尺寸不变也会重新分配。通过 `SetDevice` 换到 MSAA 支持不同的设备后，请调用 `Resize`，将 `SampleCount()` 与之前的值比较，并重建用旧采样数创建的管线。

需要后处理抗锯齿时，`FXAAPass` 会编译 `FXAAWGSL`（无顶点缓冲的全屏三角形 FXAA 3.11 Quality 着色器，仅使用 `textureSampleLevel(..., 0.0)`，无需计算着色器，可在完整能力与 `NoGPUCompute` / WebGL 2 / OpenGL ES 3.0 档位下运行），并为每个源纹理各缓存一个绑定组，稳态绘制不分配内存。着色器通过 `textureDimensions` 从源纹理读取纹素尺寸，因此同一个 pass 可以在一帧内处理尺寸不同的多个源：

```go
fxaa, err := render3d.NewFXAAPass(cx, dev, render3d.FXAAPassDesc{
	TargetFormat: dev.SurfaceFormat(),
	Options:      render3d.DefaultFXAAOptions(),
	Retained:     true,
})
// 在单采样渲染通道（如交换链）中调用，或使用 fxaa.Encode(enc, src, dst)：
err = fxaa.Draw(swapchainPass, target.OutputTexture())
```

- `FXAAOptions` 可配置 `SubpixelQuality`（默认 `0.75`，设 `DisableSubpixel: true` 仅平滑边缘）、`EdgeThreshold`（默认 `0.166`）和 `EdgeThresholdMin`（默认 `0.0833`）；越界或非有限值会由 `Sanitize()` 规范化。
- **每次提交一组参数**：参数只占一个 uniform 块，而缓冲写入会在本次提交的命令之前生效，因此同一个 `FXAAPass` 在一帧内记录的所有绘制都使用最后一次绘制的参数。要在一帧内以不同参数处理多个视图，请为每组参数各建一个 `FXAAPass`。
- `ApplyFXAA(src, opts)` 在 CPU 上对 `*image.RGBA` 运行与 GPU 一致的纯 Go FXAA 3.11 参考实现，低于对比度阈值的平坦内部区域保持原样，斜边得到平滑抗锯齿。
- 开启 `Retained` 的 `MSAATarget` 或 `FXAAPass` 在设备丢失恢复后，需在 `OnReady` / `OnDeviceRestored` 中调用 `SetDevice(dev)`，以便后续 `Resize` 或 uniform/绑定组更新指向恢复后的设备。
- **色彩空间**：FXAA 的阈值针对感知上的、经过 gamma 编码的亮度调校，`ApplyFXAA` 也直接处理存储的字节。请给该 pass 输入保存 gamma 编码颜色（例如色调映射后的 LDR 颜色）的非 sRGB 源纹理，并绘制到同类目标上。sRGB 源纹理会以线性值被采样，边缘检测因此与 `ApplyFXAA` 不再一致；gamma 编码的源绘制到 sRGB 目标上则会被编码两次。`TargetFormat` 默认取 `dev.SurfaceFormat()`，在某些平台上是 sRGB 格式，因此请显式设置。
- **SMAA（`SMAAPass`、`SMAAConfig`、`AASMAA`）**（#4284）：执行三通道亚像素形态学抗锯齿（带局部对比度自适应的亮度或色彩边缘检测、基于纯 Go 确定性预计算 Area `160x560` RG8 与 Search `66x33` R8 查找表纹理的混合权重计算，以及邻域混合）。支持 `SMAAQualityLow`/`Medium`/`High`/`Ultra`、`SMAAEdgeLuma`/`SMAAEdgeColor`、Alpha 通道保留、硬件 sRGB 目标单次伽马编码，以及直接作为 `PostPass` 接入 `PostComposer`，在平滑斜边锯齿的同时比 `FXAAPass` 更好地保留高频纹理锐度。
- **屏幕空间速度、TAA、运动模糊与残影（`VelocityPass`、`HaltonJitter`、`TAAPass`、`MotionBlurPass`、`AfterimagePass`）**（#4280）：`VelocityPass` 通过逐物体几何绘制（`RecordObjects`）或全屏齐次深度重投影（`ComputeCameraVelocity`，支持正向深度、有限/无限远 `ReversedZ`（`Far = +Inf`）与正交投影）生成 `FormatRGBA16Float`（或可由 `DecodeVelocityRGBA8` 解码的偏移缩放 `FormatRGBA8Unorm` 回退）的 `(currUV - prevUV)` 运动矢量。`TAAPass`（`AATAA` / `"taa"`）将 `HaltonJitter` 与乒乓历史缓冲、3×3 最近深度速度膨胀、色调压缩 HDR 空间的 YCoCg 方差裁剪、5 点 Catmull-Rom 或双线性历史重采样、深度范围遮挡与响应遮罩剔除，以及仅作用于输出的 CAS 锐化结合起来。`MotionBlurPass` 沿逐像素速度执行对称方向采样，并采用 McGuire soft-Z 双边前景/背景权重防止运动背景渗色到静止前景轮廓（经 `ApplyCamera` 遵循 `scene3d.Camera.MotionBlur`，缺省速度纹理时自动回退至相机深度重投影）。`AfterimagePass` 通过 `max(src, damp * prev)` 或 `mix` 维持指数衰减拖尾，支持 `Reset()`、`Resize()` 与零稳态堆分配；三个后处理通道均实现 `PostPass` 可直接接入 `PostComposer`。
- **参考渲染**：软件渲染器测试将场景与 `render3d/testdata/golden/` 中的 `aa_baseline.png`、`aa_msaa4x.png`、`aa_fxaa.png` 比对（设置 `UPDATE_GOLDEN=1` 可重写参考图），并校验 `FXAAPass` 与 `ApplyFXAA` 的一致性。在完整与 `NoGPUCompute` 两种档位下，测试将 MSAA 输出与软件渲染器的参考渲染比对，并将 `FXAAPass` 输出与 `ApplyFXAA` 比对。

## 方向光阴影（`DirectionalShadowMap`、`DirectionalShadowConfig`）

`DirectionalShadowMap` 在 NSGo 的 `gpu.Device` 上管理离屏 `FormatDepth32Float` 阴影贴图渲染目标、仅写深度的投影管线（`ShadowDepthWGSL`）及动态偏移投影变换缓冲、96 字节的 `ShadowUniforms` 缓冲，以及最近邻（硬阴影）和线性（PCF）两种比较采样器。`ShadowWGSL` 在 `ShadowGroup`（第 3 组，位于 `CameraGroup`、`LightGroup` 与 `PBRDrawGroup` 之后）声明对应绑定，并提供可移植的 `sample_directional_shadow(world_pos, world_normal)` 辅助函数。`NewLitPBRShadowPipeline`（或 `LitPBRPipelineOptions.ShadowLayout`）构建带阴影的光照 PBR 管线（`LitPBRShadowWGSL`）：它与 `LitPBRWGSL` 完全相同地着色 `LightRig`，并用阴影衰减光照组的第一个方向光 `Directional[0]`，其他光源、环境光与自发光不受阴影影响。雾、IBL 与蒙皮也使用第 3 组，因此一条光照 PBR 管线只能选其一。

```go
sm, err := render3d.NewDirectionalShadowMap(cx, dev, render3d.ShadowMapOptions{
	Resolution:          1024,
	PCFKernel:           render3d.ShadowFilterPCF3x3, // 或 ShadowFilterHard
	DepthBias:           2,
	DepthBiasSlopeScale: 2.0,
	CullMode:            gpu.CullBack,
	Retained:            true, // GPU 设备丢失后自动恢复
})
litPipe, err := render3d.NewLitPBRShadowPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), sm.Layout(), gpu.FormatDepth24Plus)

// 每帧在 OnFrame(frame *gpu.Frame) 中：
dev := frame.Device()
cfg := render3d.DefaultDirectionalShadowConfig()
cfg.Direction = rig.Directional[0].Direction // 阴影所衰减的光源
cfg.Strength = 1
if !preset.Shadows { // quality 包的 quality.Preset
	cfg.Strength = 0 // 着色器随即跳过阴影贴图
}
_, err = sm.UpdateBounds(dev, cfg, sceneBounds) // 拟合正交视锥并对齐纹素

// 1. 仅写深度的阴影 pass（设备丢失期间或 Close 之后返回 nil）：
if preset.Shadows {
	if shadowPass := sm.BeginShadowPass(dev, frame); shadowPass != nil {
		sm.DrawCaster(shadowPass, pillarMesh, pillarModel)
		sm.DrawCaster(shadowPass, crateMesh, crateModel)
		shadowPass.End()
	}
}

// 2. 主光照 pass：
mainPass := frame.BeginRenderPass(gpu.RenderPassDesc{})
mainPass.SetPipeline(litPipe)
mainPass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
mainPass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
mainPass.SetBindGroup(render3d.ShadowGroup, sm.BindGroup())
mainPass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
floorMesh.Draw(mainPass)
mainPass.End()
```

- **取景与纹素对齐**：`DirectionalShadowConfig.LightViewProj()` 以 `Target` 为中心构建宽 `OrthoSize`、深 `DepthRange` 的正交视锥（`Target` 位于深度 0.5）；`FitBounds(lightDir, sceneBounds)` 包围一个 `AABB`，并可通过 `CasterPadding` 向光源方向延伸。设置 `TexelSnap: true` 后阴影贴图的纹素网格在世界空间中保持固定：视锥尺寸取包围盒外接球直径并向上取整到较粗的步长，因此包围盒移动或光源转动时纹素大小不变，光源空间中心再对齐到整纹素，于是取景移动（例如 `UpdateBounds` 跟随相机）时静止阴影只按整纹素平移，边缘不会闪烁。不设 `TexelSnap` 时 `FitBounds` 紧贴包围盒在光源空间中的范围，每个世界单位得到最多纹素，但包围盒移动时阴影边缘会闪烁。
- **拟合尺寸查询**：`DirectionalShadowConfig.FitExtent(lightDir, sceneBounds)` 返回 `FitBounds` 使用的世界空间宽度；用它除以 `Resolution` 即可得到每个阴影纹素对应的世界单位，无需从投影矩阵反推。
- **硬阴影单次采样与 3x3 PCF**：`ShadowFilterHard` 使用最近邻比较采样器进行单次 `textureSampleCompareLevel` 采样；`ShadowFilterPCF3x3` 使用线性比较采样器对 9 个比较采样点求平均（每个采样点结合硬件 2x2 PCF 与 3x3 邻域），得到柔和半影。通过 `WriteUniforms`、`Update` 或 `UpdateBounds` 切换 `PCFKernel` 会动态切换 `BindGroup()`，无需分配内存或重建 GPU 资源。
- **消除自阴影伪影与全后端兼容**：着色器中的斜率缩放 `DepthBias`（按 `1 + 2*(1 - NdotL)` 缩放）、世界空间 `NormalBias` 与硬件光栅深度偏移（`ShadowMapOptions.DepthBias` / `DepthBiasSlopeScale`）共同消除平面与掠射角表面的阴影痤疮。自定义着色器只需前置 `ShadowWGSL`（第 3 组已被占用时使用 `ShadowWGSLForGroup(n)`）并调用 `sample_directional_shadow(world_pos, world_normal)`；`LightWGSL` 的 `shade_pbr_shadowed` 接收该可见度并作用于第 0 个方向光。整个流程不依赖计算着色器或存储缓冲，可在包括 WebGL 2 与 OpenGL ES 3.0 在内的所有 NSGo 目标上运行。
- **画质预设**：要遵循 `quality.Preset.Shadows`，在其关闭时跳过阴影 pass 并把 `Strength` 设为 0，如上例所示；`Strength` 为 0 时着色器直接返回完全可见，不再采样阴影贴图。
- **零分配编码与 CPU 参考实现**：`AppendShadowUniforms` 与 `ShadowUniforms.Encode` 无堆分配打包 96 字节 uniform 数据；NaN 或无穷大的矩阵或 `Strength` 会关闭阴影，非有限的偏移量变为 0，未知的 `PCFKernel` 按 `ShadowFilterHard` 处理，因此手工构造的 uniform 不会把 NaN 画到屏幕上。`EvaluateDirectionalShadow` 是在 `ShadowDepthGrid`（可由 `ShadowDepthGridFromBytes` 从 GPU 深度回读解码）上与之对应的纯 Go 参考实现，`ShadePointShadowed` 是带阴影光照的 CPU 参考实现。`render3d` 的测试用这两个参考实现逐一核对硬阴影与 3x3 PCF 渲染中所有露出的地面像素（包括半影），沿光线投射投影体以核对阴影落点，并在 `gpu.View` 的两种配置（`full` 与 `nsgotest.NoGPUCompute`）、`Retained` 设备丢失恢复以及作用域销毁中将渲染结果与参考图（`render3d/testdata/golden/shadow_directional_hard.png` 与 `shadow_directional_pcf.png`）比对。

## 渲染到纹理相机与多视口（`RenderTexture`、`ViewportRenderer`）

`RenderTexture` 分配归属于作用域的离屏 `gpu.RenderTarget`（颜色附件、可选深度/模板附件，以及带自动解析的可选 4x MSAA），并通过 `RenderTexture.GPUTexture()` 将可采样颜色输出直接暴露为 `*GPUTexture`。将其传入 `BindTexture`（或任意材质纹理槽位），即可把副相机渲染出的画面作为材质纹理贴在主场景的 3D 几何体上（如镜面、小地图、监控屏幕或传送门）：

```go
rt, err := render3d.NewRenderTexture(cx, dev, render3d.RenderTextureDesc{
	Label:       "mirror",
	Width:       256,
	Height:      256,
	DepthFormat: gpu.FormatDepth24Plus,
	Retained:    true, // 设备丢失后与保留的采样器和绑定组一起自动恢复
})
mirrorBG, err := render3d.BindTexture(cx, dev, texLayout, rt.GPUTexture(), samp)
```

`ViewportRenderer` 负责编排包含离屏 `RenderTexture` 相机与主表面多视口（左右分屏、上下分屏、四人四分屏或重叠画中画）的整帧渲染：

```go
renderer, err := render3d.NewViewportRenderer(cx, dev) // 在管线 CameraGroup 位置填入 renderer.CameraLayout()

halves := render3d.SplitScreenHorizontal(2) // 左半屏 [0..0.5]，右半屏 [0.5..1]
views := []render3d.CameraView{
	{Name: "mirror", Camera: mirrorCam, Target: rt, LayerMask: layerWorld, ClearColor: core.RGB(0x182030)},
	{Name: "player1", Camera: p1Cam, Viewport: halves[0], LayerMask: layerWorld | layerMirror, ClearColor: core.RGB(0x0c1018)},
	{Name: "player2", Camera: p2Cam, Viewport: halves[1], LayerMask: layerWorld | layerMirror},
}

err = renderer.RenderFrame(frame, render3d.SurfaceDesc{HasDepth: true}, views, func(ctx render3d.ViewportContext) {
	visible = render3d.FilterLayeredItems(sceneItems, ctx.LayerMask, visible[:0])
	plan := queue.Build(ctx.Uniform.ViewProj, ctx.Camera.Pos, visible)
	// ctx.Pass 已设置好当前视口的 SetViewport、SetScissor 与 CameraGroup 绑定组。
	drawPlan(ctx.Pass, plan)
})
```

- **执行顺序**：`ViewportRenderer` 始终先渲染离屏视图（`Target != nil`），再渲染主表面视图（`Target == nil`），每个阶段内按 `CameraView.Priority` 升序稳定排序（`OrderCameraViews`），确保主通道材质采样时离屏纹理已完成更新。
- **独立相机 uniform 与宽高比**：每个活跃视图拥有独立的保留 uniform 缓冲槽位，在录制渲染通道前统一上传并绑定到 `CameraGroup`，避免同一 `gpu.Frame` 或 `gpu.Encoder` 中的多个相机相互覆盖矩阵。除非设置 `CameraView.PreserveAspect`，否则会复制一份 `Camera` 并将 `Projection.Aspect` 调整为解析后的 `PixelViewport` 宽高比，不修改调用方的 `*scene3d.Camera`。这些槽位在每次调用间复用，因此每个提交的帧或命令缓冲最多调用一次 `RenderFrame` 或 `RenderEncoder`；同一次提交中需要多次调用时，每次调用各用一个 `ViewportRenderer`。
- **每相机图层掩码**：`CameraView.LayerMask` 遵循 `scene3d.Node.Layer` 位掩码约定（零值默认等同于 `scene3d.LayerAll`）。`LayerMatches`、`FilterLayeredItems` 与 `FilterNodesByLayer` 支持复用目标切片以零稳态分配按图层筛选 `LayeredDrawItem` 和 `*scene3d.Node`。这些函数与 `scene3d.Decal.LayerMask` 一样，零掩码不匹配任何对象，因此请传入 `ViewportContext.LayerMask`（已是生效掩码）；不渲染任何内容的相机请设置 `CameraView.Disabled`。`FilterNodesByLayer` 只检查图层，隐藏或禁用的节点也会保留。
- **分屏接缝、独立裁剪区与清除/深度/模板控制**：`SplitScreenHorizontal`（`SplitScreenSideBySide`）、`SplitScreenVertical`（`SplitScreenStacked`）、`SplitScreenQuad` 与 `ViewportFromPixels` 生成归一化 `[0, 1]` 的 `ViewportRect`。`ViewportRect.Resolve` 对左右/上下边界分别取整，使相邻分屏视口严丝合缝且无像素重叠；`PixelViewport.Apply` 同时设置 `SetViewport` 与 `SetScissor`，杜绝跨分屏边界溢色（也可通过 `ApplyViewport`、`ApplyScissor` 与 `ApplyWithScissor` 独立设置）。设置 `CameraView.Scissor`（`*ViewportRect`，经 `ViewportRect.ResolveScissor` 解析到 `ViewportContext.Scissor`）可在不扭曲 `Viewport` 投影的前提下独立裁剪；越界矩形会钳制到 `[0, W] x [0, H]`，交集为空时安全跳过绘制而不向 GPU 传入无效裁剪区。`PixelViewport` 以物理像素为单位；`PixelViewport.Bounds(pixelsPerPoint)` 除以表面的内容缩放比（像素宽度除以视图的点宽度），得到 `DebugDraw.Flush`、`Gizmo.DrawGizmo` 与 `BillboardRenderer.Draw` 所需的逻辑点 `core.Bounds`。同一目标上的连续视口共享单个 GPU 渲染通道，且只有开启通道的视口会清除，之后的视口会忽略自身的 `ClearColor`（需要不同背景时先绘制一个铺满视口的四边形）。设置 `CameraView.HasClearColor: true` 可显式清除为透明黑（`core.Color(0)`）而不回退到 `SurfaceDesc.ClearColor`；设置 `HasClearDepth: true`（或使用 `ReversedZ` 相机，默认自动清为 `0.0`）可显式将深度清为 `0.0`。`CameraView.LoadDepth`、`LoadStencil` 与 `ClearStencil` 控制首次通道的深度/模板加载与清除值，`ResetDepth` 与 `ResetStencil` 则在共享目标上开启续接通道，保留颜色及未被重置的深度/模板分量。当视口在其他目标之后重新回到同一离屏目标时，颜色、深度与模板都会保留加载，除非显式设置了 `ResetDepth` 或 `ResetStencil`。对于 `scenemodel.Renderer.RecordScene` 与 `CaptureFrame`，可使用 `SetViewportRect` / `ClearViewportRect` 与 `SetScissorRect` / `ClearScissorRect` 实现分屏与画中画渲染（注意分簇局部光照、SSAO、SSR 等屏幕空间效果假定原点为 `(0, 0)`，带完整光照与屏幕空间效果的分屏视图请使用 `RenderTexture` 或 `ViewportRenderer`）。
- **Mipmap 与纹理数组**：设置 `RenderTextureDesc.MipLevels`（或 `GenerateMipmaps: true` 自动分配完整 mip 链）可消除场景内监控屏、镜面与传送门在缩小时的闪烁走样；设置 `Layers > 1` 可创建 `gpu.Dim2DArray` 数组目标（用于级联或分层渲染通道）。通过 `PassDescFor(mip, layer, ...)` / `BeginPassFor` 渲染指定层级与切片（`mip > 0` 时自动省略全分辨率深度附件），使用 `RenderTexture.Sampler(dev)`（默认 `MipmapFilter: gpu.FilterLinear`，可通过 `RenderTextureDesc.Sampler` 覆盖）进行采样，并通过 `RenderTexture.GenerateMipmaps(dev)`（设备支持 `Features.MipmapGeneration` 时调用 `gpu.Device.GenerateMipmaps`，否则回退到按通道顺序执行的全屏 2x2 盒式降采样着色器）或编码器内的 `RenderTexture.GenerateMipmapsPass(dev, target)` 生成各级 mip。
- **GPU 像素回读（`ReadPixels`）**：调用 `RenderTexture.ReadPixels(dev, ...)`（非预乘 `*image.NRGBA`）或 `RenderTexture.ReadPixelsFloat32(dev, ...)`（保留 `FormatRGBA16Float`/`FormatRGBA32Float` 上 `> 1.0` 和 `< 0.0` 的未截断 HDR 浮点值），支持可选 `ReadPixelsRegion` 指定 `(X, Y, Width, Height, MipLevel, ArrayLayer)` 子区域。在异步 GPU 设备（流水线化渲染器、`gpu.HardwareRenderer` 或运行中的 `gpu.View`）上请使用 `ReadPixelsAsync` 与 `ReadPixelsFloat32Async`。
- **帧中颜色快照（`FramebufferSnapshot`、`CopyColorPass`）**：`NewFramebufferSnapshot` 在当前 `gpu.Encoder` 或 `gpu.Frame` 内按渲染通道顺序执行全屏拷贝（`Capture`、`CaptureRenderTexture`、`CapturePassDesc`），绕开 `gpu.Encoder.CopyTextureToTexture` 在渲染通道之前执行的问题（`nsgo-dev/nsgo#3286`），使同一编码器中的后续通道可以安全采样 `snap.Texture()` 实现折射、热浪扭曲或反馈着色器（支持可选 `Scale`、`Filter` 与 `GenerateMipmaps`，尺寸或格式变化时自动重建并递增 `Generation()`）。`NewCopyColorPass`（`Copy`、`CopySubresource`）直接暴露底层的按通道顺序拷贝能力，可将任意可采样的 2D 或 2D 数组子资源复制到调用方持有的渲染目标中。
- **多渲染目标（MRT）**：设置 `RenderTextureDesc.ColorAttachments`（`[]RenderAttachmentDesc{Label, Format, Sampler}`，数量上限为 `dev.Limits().MaxColorAttachments`，与 `ColorFormat` 互斥）可分配混合格式的多附件离屏目标（如 `RGBA16Float` + `RGBA8Unorm` + `R32Float`），同时支持可选深度/模板与 4x MSAA 逐附件解析。通过 `ColorCount()`、`ColorTextureAt(i)`、`ColorAttachmentTexture(i)`、`ColorGPUTexture(i)`（非所有权句柄，可直接传给 `CustomMaterial.SetTexture` 或 `BindTexture`）、`ColorFormatAt(i)`、`ColorSampler(dev, i)`（设备的采样器无法读取该附件格式时返回 `gpu.ErrUnsupported`）与 `ColorTargets()` 访问并绑定各附件；使用 `ClearPassDesc` / `ClearPassDescFor` / `BeginClearPass`（缺省清除色默认为透明黑）构建多附件清除通道，或使用 `LoadPassDesc` / `LoadPassDescFor` / `BeginLoadPass` 构建保留内容的续接通道。全部附件（含 MSAA 与解析纹理）均准确计入 `Resources()`，并在 `Resize` 时事务性重建；每帧调用 `BeginFrame()` 以安全释放帧中 `Resize` 延迟退休的旧纹理。
- **纯深度目标与可采样深度句柄（`DepthOnly`、`DepthGPUTexture`）**：设置 `RenderTextureDesc.DepthOnly: true`（禁止同时配置颜色附件、MSAA、mipmap 或多层数组，且 `DepthFormat` 未指定时默认使用 `gpu.FormatDepth32Float`）即可仅分配单采样、可采样的深度附件，适用于阴影贴图、深度预处理及水体/体积雾/折射等读深着色器。纯深度目标与单采样颜色+深度 `RenderTexture` 均提供 `DepthGPUTexture()`（与 `ColorGPUTexture(i)` 一致的借用非持有 `*GPUTexture`）与 `DepthSampler(dev)`（默认 `SamplerNearestClamp()`，满足非比较 `texture_depth_2d` 采样对非滤波采样器的要求），可直接传给 `CustomMaterial.SetDepthTexture` 或 `BindDepthTexture`。
- **尺寸调整与设备丢失**：`RenderTexture.Resize` 在尺寸未变时为空操作，尺寸变化时原子替换目标并递增 `Generation()`，方便调用方感知并重建 `BindTexture` 绑定组。开启 `Retained: true` 后，`RenderTexture` 与 `ViewportRenderer` 均可在 GPU 设备丢失恢复后继续工作，并在所属 `core.Scope` 销毁或调用 `Close()` 时释放。

```go
mipRT, err := render3d.NewRenderTexture(cx, dev, render3d.RenderTextureDesc{
	Label:           "monitor",
	Width:           256,
	Height:          256,
	GenerateMipmaps: true,
})
snap, err := render3d.NewFramebufferSnapshot(cx, dev, render3d.FramebufferSnapshotOptions{
	Label: "refraction-bg",
})
// 在同一个 gpu.Encoder 内，于半透明/折射绘制前捕获帧中颜色：
err = snap.CaptureRenderTexture(enc, mipRT)
// 提交 mip 0 后，生成各级 mip 并回读指定子矩形：
err = mipRT.GenerateMipmaps(dev)
pixels, err := mipRT.ReadPixels(dev, render3d.ReadPixelsRegion{X: 0, Y: 0, Width: 64, Height: 64})
```

## 3D 调试线框与变换手柄（Gizmo）

`DebugDraw` 将 3D 线框经近裁剪面裁剪后直接投影绘制到 NSGo 的 `*core.Drawing` 叠加层：

```go
var dbg render3d.DebugDraw
dbg.Grid(math3d.Vec3Zero(), 10, 20, core.RGBA(0x788296, 0.4))
dbg.AABB(enemyBounds, core.RGB(0xff5050))
dbg.Sphere(alertCenter, 4, core.RGB(0xffc83c), 24)
dbg.Axes(selectedPos, 1.5)
dbg.Flush(d, cam.ViewProj(), viewportBounds)
dbg.Clear()
```

面向关卡编辑器和场景检查器，`Gizmo` 支持平移、旋转与缩放操作柄（`GizmoTranslate`、`GizmoRotate`、`GizmoScale`）：

```go
var gizmo render3d.Gizmo
axis, _ := gizmo.PickAxis(ray, objPos, gizmoScale, render3d.GizmoTranslate)
if axis != render3d.AxisNone {
	delta := gizmo.DragTranslate(objPos, axis, startRay, currentRay, 0.25) // 0.25m 步进吸附
	objPos = objPos.Add(delta)
}
gizmo.DrawGizmo(d, cam.ViewProj(), viewportBounds, objPos, gizmoScale, render3d.GizmoTranslate, axis)
```

调试线框和操作柄按 `[0, 1]` 深度投影的近平面裁剪，`math3d.Perspective` 和 `math3d.Ortho` 生成的就是这种投影。使用 OpenGL 风格的 `[-1, 1]` 投影时，设置 `DebugDraw.DepthNO` 和 `Gizmo.DepthNO`，或改用 `ProjectSegmentNO`，避免其深度范围的近半段被隐藏。设置 `Gizmo.Orientation` 可启用局部空间操作柄（零值或单位四元数保持世界轴），设置 `Gizmo.ViewDir` 可启用面向视角的旋转外环（`AxisScreen`），使用 `GizmoCameraScale(cam, pos, fraction)` 可在任意相机距离与投影下保持操作柄在视口中的恒定占比，使用 `DrawTransformControls` 可直接绘制 `scene3d.TransformControls`。平移与缩放的平面手柄（`AxisXY`、`AxisXZ`、`AxisYZ`）均按 `PickAxis` 实际测试的正方形绘制。`DrawGizmo` 不分配内存；需要自己读取线段且不分配时，用 `gizmo.AppendSegments(buf[:0], objPos, gizmoScale, mode)` 复用切片。

### 3D 检查辅助器、GPU 深度测试调试线、无限渐隐网格与 `ViewHelper`

`DebugDraw` 提供稳态零分配的场景检查图元，对退化或非有限输入安全静默跳过：

- **几何辅助**：`Arrow(origin, dir, length, headLength, headRadius, color)`、`OBB(center, halfExtents, rotation, color)`、`Plane(origin, normal, size, color)`、`PolarGrid(center, radius, radials, circles, color)`。
- **光源、探针与相机**：`DirectionalLight`、`SpotLight`（内外锥与衰减环）、`PointLight`、`RectAreaLight`（矩形边框与出射法线箭头）、`ReflectionProbe`（采样原点标记与视差 AABB），以及 `CameraFrustum`（同时兼容正向 Z 与反向 Z 的近平面高亮和相机上方指示三角形，保留原有 `Frustum`）。
- **骨骼与网格**：`Skeleton(worldJointMatrices, parents, color)` / `SkeletonFrom(src, color)`（锥形骨骼八面体与关节十字标记）、`VertexNormals(mesh, worldMat, length, color)`（使用逆转置法线矩阵以在非均匀缩放下保持法线垂直）以及 `VertexTangents(mesh, worldMat, length, color)`。

若要在 `gpu.RenderPass` 中结合场景深度缓冲直接渲染 `DebugDraw` 线段，使用 `DebugLineRenderer`：

```go
dbgGPU, err := render3d.NewDebugLineRenderer(cx, dev, camBuf.Layout(), render3d.DebugLineRendererOptions{
	ColorFormat: dev.SurfaceFormat(),
	DepthFormat: gpu.FormatDepth24Plus,
	DepthMode:   render3d.DebugDepthXRay, // 被遮挡线段按 XRayAlpha（默认 0.28）变暗显示
	ReversedZ:   cam.Projection.ReversedZ,
})
// 每帧在 3D 渲染通道中：
dbgGPU.SetViewport(viewW, viewH) // 视图尺寸，以点为单位，与 DebugLine.Width 相同
_ = dbgGPU.Upload(&dbg)
_ = dbgGPU.Draw(pass, camBuf.BindGroup())
```

`DebugDepthTest` 按场景深度遮挡线段，`DebugDepthXRay` 以全亮度绘制可见部分、以 `XRayAlpha` 绘制被遮挡部分，`DebugDepthAlways` 关闭深度遮挡。管线按 `(ColorFormat, DepthFormat, SampleCount, ReversedZ, DepthMode)` 缓存，并在 `Close()` 时统一释放。

线宽以视口的单位计量。未设置视口时，渲染器在每次绘制时使用表面的当前尺寸，单位是物理像素，因此 HiDPI 视图应传入以点为单位的视图尺寸，才能与 `DebugDraw.Flush` 一致。

`InfiniteGrid` 在 `gpu.RenderPass` 中通过解析式 `fwidth` 抗锯齿绘制无限渐隐 XZ 地面网格，支持主/次刻度、X/Z 轴高亮、地平线距离与掠射角平滑淡出，并在正向 Z 与反向 Z 深度缓冲下保持精确深度相交：

```go
grid, err := render3d.NewInfiniteGrid(cx, dev, camBuf.Layout(), render3d.InfiniteGridOptions{
	MinorStep:   1,
	MajorEvery:  10,
	FadeStart:   25,
	FadeEnd:     100,
	ReversedZ:   cam.Projection.ReversedZ,
	ColorFormat: dev.SurfaceFormat(),
	DepthFormat: gpu.FormatDepth24Plus,
})
grid.Draw(pass, camBuf.BindGroup())
```

`ViewHelper` 在视口角落向 `*core.Drawing` 绘制按视空间深度由远及近排序的交互式方向三轴（`+X/-X/+Y/-Y/+Z/-Z`），支持由近及远命中检测与标准六视图平滑球面插值切换（`TargetRotation`、`TargetForwardUp`、`StartSnap`、`Update`）：

```go
vh := render3d.NewViewHelper(render3d.ViewHelperConfig{Size: 96, Margin: 12, Corner: render3d.ViewHelperTopRight})
vh.Draw(d, cam.Rot, viewportBounds)
if axis := vh.HitTest(pointerX, pointerY); axis != render3d.ViewAxisNone {
	vh.StartSnap(cam.Rot, axis, 0.25)
}
if vh.Animating() {
	cam.Rot, _ = vh.Update(dt)
}
```

## 公告板与条带拖尾

`Billboard` 是转向相机的四边形，`Trail` 是穿过运动物体最近位置的条带，会绕自身中心线扭转以面向观察者。两者都接收 `CameraBasis`，即相机的位置与单位坐标轴，可由矩阵构建，也可从 `scene3d.Camera` 填入：

```go
basis, _ := render3d.NewCameraBasis(cam.ViewMatrix(), cam.ProjMatrix())
// 或：render3d.CameraBasis{Pos: cam.Pos, Right: cam.Right(), Up: cam.Up(), Forward: cam.Forward(), Orthographic: cam.Projection.Kind == scene3d.ProjectionOrthographic}
```

`Billboard.Mode` 决定四边形如何转向：

| 模式 | 朝向 | 适用于 |
| --- | --- | --- |
| `BillboardViewPlane`（默认） | 视平面，沿相机的右轴与上轴 | 粒子、精灵、替身 |
| `BillboardViewPoint` | 相机位置，以相机上轴为滚转参考 | 靠近屏幕边缘的大四边形 |
| `BillboardAxial` | 相机，但只绕 `Axis` 旋转（为零时取 +Y） | 树木、草、火焰、光束 |
| `BillboardFixed` | 固定世界平面（GPU 批次用 `Orientation`，`Billboard` 默认朝 +Z） | 标牌、贴花、世界定向精灵 |

视平面与视点两种模式在任何角度都面向相机，包括正上方和正下方俯仰；轴向四边形在轴允许的范围内面向相机，当相机沿轴向观看时呈侧面。`Pivot` 决定四边形相对 `Center` 的位置（`{Y: -0.5}` 使其立在底边上），`Rotation` 使其在屏幕上逆时针滚转。

```go
smoke := render3d.Billboard{Center: pos, Width: 1, Height: 1, Rotation: spin, Color: core.RGBA(0xc8c8c8, 0.6)}
tree := render3d.Billboard{Center: base, Width: 2, Height: 4, Pivot: math3d.Vec2{Y: -0.5}, Mode: render3d.BillboardAxial, Texture: treeImage}

quad, ok := smoke.Quad(basis)                                   // 角点依次为左下、右下、右上、左上，朝相机逆时针
item := quad.DrawItem(render3d.DrawItem{ID: 7, MeshID: unitQuad}) // Transform 映射单位四边形；Blend 默认为 BlendAlphaBlend
```

需要与 3D 深度缓冲协同绘制公告板、精灵、3D 标签和拖尾时，请使用下文的 `GPUBillboardBatch`、`Sprite3D`、`AnimatedSprite3D`、`Label3D` / `GPUSDFTextBatch` 和 `TrailRenderer`。2D 画布路径 `BillboardRenderer` 仍保留用于 `*core.Drawing` 叠层（按从后到前排序并做近平面裁剪与仿射贴图，跨越近平面的带纹理四边形会被跳过）：

```go
var billboards render3d.BillboardRenderer // 跨帧复用
billboards.Draw(d, []render3d.Billboard{smoke, tree}, basis, cam.ViewProj(), viewportBounds)
```

`Trail` 以世界单位对应 `particles.Trail` 的记录点、寿命、宽度与颜色选项，复用 `particles.Curve` 和 `particles.ColorCurve` 从头部（`u = 0`）到尾部（`u = 1`）计算宽度与颜色。每帧用物体位置调用 `AddPoint`。每个点的边沿 `tangent × toCamera` 展开；朝相机正面直冲的拖尾会沿用上一点的边方向而不会塌缩。使用 `TrailRenderer`（支持 `TrailBlendAlpha` 与 `TrailBlendAdditive`、可选 `Texture` 与 `Sampler`，默认开启深度测试并可用 `NoDepthTest` 关闭）可将 `Trail.Build` 的条带上传到动态 GPU 顶点缓冲，实现透视正确的近平面裁剪与深度遮挡；`Trail.Draw` 则继续服务于 2D 画布叠层：

```go
sword := render3d.NewTrail(render3d.TrailConfig{
	Width:         0.3,
	Lifetime:      250 * time.Millisecond,
	WidthCurve:    particles.Curve{{T: 0, Value: 1}, {T: 1, Value: 0}},
	ColorGradient: particles.ColorCurve{{T: 0, Color: core.RGB(0xffe080)}, {T: 1, Color: core.RGBA(0xff5000, 0)}},
})

// 在 Update 中：
sword.AddPoint(bladeTip)
sword.Update(dt)

// GPU 深度测试条带（支持纹理与跨越近平面）：
_ = trailRenderer.UploadTrail(sword, basis)
trailRenderer.Draw(pass, camBuf.BindGroup())

// 或 2D 画布叠层：
sword.Draw(d, basis, cam.ViewProj(), viewportBounds)
```

`Build` 与 `TrailRenderer.AppendTrail` 复用内部存储，在稳态下不产生分配；`Bounds` 与 `DrawItem` 为透明队列提供与相机无关的包围盒用于排序。

## 渲染统计、GPU 计时与 GPU 预算

`plan.Stats`（`RenderStats`）精确记录裁剪/可见物体数、DrawCall 数、实例化批次数、三角形与顶点数、材质/管线切换次数、显存占用以及可选的逐通道 GPU 执行耗时（`GPUMs` 与 `Passes []PassTime`）。用 `Add` 合并 `ParticleStats(emitters...)`，可计入在渲染计划之外绘制的 3D 粒子（`Particles`，其中在计算着色器中模拟的记入 `GPUParticles`）及其绘制次数、三角形与顶点数（见[粒子](particles.md)）。

使用 `GPUTimer` 在 CPU 帧耗时之外测量每个渲染通道的 GPU 执行时间：

```go
timer, err := render3d.NewGPUTimer(cx, dev)
if errors.Is(err, gpu.ErrUnsupported) {
	// 当前设备不支持 GPU 时间戳查询，继续无 GPU 计时运行。
	timer = nil
}
// 每帧：
timer.BeginFrame()
pass := frame.BeginRenderPass(gpu.RenderPassDesc{
	TimestampQuery: timer.Pass("opaque"),
})
// ...
pass.End()
frame.Submit()
for _, pt := range timer.Last() {
	log.Printf("gpu pass %s: %.2f ms (frame %d)", pt.Label, pt.Ms(), pt.Frame)
}
```

当 `dev.Capabilities().TimestampQueries` 为 `false` 时，`NewGPUTimer` 直接返回 `gpu.ErrUnsupported`。对 `nil` 计时器调用 `Pass(label)` 会安全返回 `nil`，调用方无需在渲染通道描述处写条件分支。同一帧中重复使用同一标签（例如多个阴影通道）会自动汇总到该标签下；预热完成后，`BeginFrame`、`Pass`、`Last` 与 `TotalDuration` 在稳态下每帧零堆分配。调用 `PostStack3D.SetGPUTimer(timer)` 可自动为启用的后处理阶段标注通道名（`"post.ssao"`、`"post.ssr"`、`"post.dof"`、`"post.bloom"`、`"post.anime"` 或 `"post.blit"`）。

用 `NewFrameProfiler(120)` 统计滑动窗口帧耗时（`Record`、`AverageFrameTime`、`P95FrameTime`、`FPS`、`PeakDrawCalls`、`PeakTriangles`），并用 `CheckBudget` 在开发构建或 CI 测试中校验预算：

| 预设 | MaxDrawCalls | MaxTriangles | MaxVertices | MaxMaterialSwitches | MaxPipelineSwitches | MaxTextureBytes | MaxBufferBytes |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `MobileBudget()` | 150 | 150,000 | 300,000 | 60 | 32 | 128 MiB | 64 MiB |
| `DesktopBudget()` | 2,000 | 2,000,000 | 4,000,000 | 500 | 200 | 1 GiB | 512 MiB |

这些预算是估算值，并非来自某一台固定设备的测量。请使用要发布的场景和负载，在目标手机上通过 `RenderStats` 与 `FrameProfiler` 实测，再根据测量结果设置项目自己的上限。

```go
if violations := render3d.CheckBudget(plan.Stats, render3d.MobileBudget()); len(violations) > 0 {
	for _, v := range violations {
		log.Println("budget exceeded:", v)
	}
}
```

## 着色器与材质热重载

用 [`go tool game dev`](cli.md#dev) 运行游戏，并将 `hotreload.ShaderReloader` 和 `hotreload.MaterialReloader`（位于 `github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload`）挂到 `hotreload.NewDevWatcher` 上，保存修改后的 WGSL（`.wgsl`）、Kage（`.kage`）以及材质 YAML（`.material.yaml`、`.mat.yaml`、`.material.yml`、`.mat.yml`）文件时，改动会在一秒内生效而无需重启：

```go
w := hotreload.NewDevWatcher(cx) // 不在 game dev 下运行或在发布构建中时为 nil
dir := hotreload.DevAssetsDir()

shaders := hotreload.NewShaderReloader(cx, dev,
	hotreload.WithShaderDir(dir),
	hotreload.WithOnShaderError(func(re hotreload.ReloadError) {
		log.Printf("shader error (%s): %v", re.Name, re)
	}),
)
materials := hotreload.NewMaterialReloader(cx, shaders,
	hotreload.WithMaterialDir(dir),
	hotreload.WithOnMaterialError(func(re hotreload.ReloadError) {
		log.Printf("material error (%s): %v", re.Name, re)
	}),
)
w.WatchMaterials(materials) // 同时监视材质 YAML 与所引用的 .wgsl/.kage 着色器

_, _, err := materials.Register("crystal", "materials/crystal.material.yaml", buildPipeline)
```

每次重载都会先编译候选 `*gpu.ShaderModule` 并构建候选 `*gpu.Pipeline`，通过后再原子切换：

- **出错保留旧管线**：如果着色器存在编译错误、缺少入口函数或管线创建失败，或者材质 YAML 语法有误、包含未知字段或非法值，上一次可用的着色器、材质与 `*gpu.Pipeline` 会继续生效而不会崩溃。失败原因记录为 `ReloadError`（可解包为带文件名、行号与列号的 `*loaderr.Error`），可通过 `LastError` 和 `Errors` 查询，后续保存修复后自动清除。开启防抖时，`Watcher` 还会为 0 字节读取保留额外的稳定等待时间，避免先截断再写入的编辑器触发误报的空源文件错误；若文件确实持续为空，仍会正常报告该错误。
- **着色器到材质的依赖跟踪**：修改被多个材质引用的着色器时，所有依赖它的材质都会自动重建并切换管线，旧管线随后安全关闭。
- **纯文本材质格式（`MaterialDef`）**：带版本号的 YAML 文档（`version: 1`，拒绝未知字段，经由 `ParseMaterial` / `EncodeMaterial` 确定性往返），可声明 `shader`（或拆分的 `vertexShader` / `fragmentShader`）、入口函数（`vertexEntry`、`fragmentEntry`）、GPU 渲染状态（`blend`、`cull`、`frontFace`、`depthWrite`、`depthCompare`，通过 `ApplyToPipelineDesc` 应用）以及带类型的参数（`scalars`、`vec2`、`vec3`、`vec4`、`colors`、`textures`）。若使用共享 2D/PBR `resource.Material` 文件（`type: material`），可继续使用 `w.WatchResources`（见 [resource](resources.md#编辑时重载)）。
- **直接监视着色器**：不使用材质 YAML 的独立管线可调用 `ShaderReloader.RegisterPipeline` 配合 `w.WatchShaders(shaders)`，单文件 `.wgsl` 或 `.kage` 可调用 `w.WatchShader(relPath, onReload)`。
- **发布构建**：在 `-tags release` 下，`NewDevWatcher` 返回 nil，`WatchShader`、`WatchShaders` 与 `WatchMaterials` 编译为空操作，而 `ShaderReloader` 与 `MaterialReloader` 仍正常服务初始加载。

## 动态分辨率缩放（`DynamicResolutionScaler`、`DynamicResolutionTarget`）

`DynamicResolutionScaler` 根据 GPU 帧耗时在 `[MinScale, MaxScale]`（默认 `[0.5, 1.0]`）之间自适应调整 3D 渲染线性分辨率比例以维持 `TargetFrameTime`（默认约 16.67 ms，对应 60 FPS）；`DynamicResolutionTarget` 将 3D 场景渲染到离屏 `gpu.RenderTarget` 的缩放子视口中并上采样到原生输出目标，同时让 2D HUD 叠加层保持完整的原生像素清晰度：

```go
target, err := render3d.NewDynamicResolutionTarget(cx, dev, render3d.DynamicResolutionTargetOptions{
	TimingLabel: "world-3d",
	Config: render3d.DynamicResolutionConfig{
		TargetFrameTime: time.Second / 60,
		MinScale:        0.5,
		MaxScale:        1.0,
		Filter:          render3d.DynamicResolutionTAAU, // 或 Bilinear / Nearest / Sharpen / EASU
		RCASSharpness:   0.25,                           // EASU/TAAU 可选 5 点 RCAS 锐化
	},
})

// 在 gpu.ViewProps.OnFrame 中（配合挂载在 gpu.View 上的 scene.Overlay3D 绘制原生分辨率 HUD）：
w, h := frame.Size()
target.BeginFrame()
target.ApplyJitterForSize(cam, frameIndex, w, h) // 按当前缩放比例生成 TAAU Halton 亚像素抖动
camBuf.WriteCamera(cam)
pass3d, err := target.Begin3D(frame, w, h, core.RGB(0x10141c))
pass3d.SetPipeline(scenePipe)
pass3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
mesh.Draw(pass3d)
pass3d.End()

_ = target.UpscaleTemporal(frame, nil, w, h, render3d.TemporalUpscaleInput{Camera: cam})
frame.Submit()
target.RecordPassTimings(frame.PassTimings()) // 或 target.RecordFrameTime(gpuDuration)
```

- **带滞回的比例填充率控制器**：片元开销与 `scale²` 成正比，因此 `DynamicResolutionScaler.RecordFrameTime` 用指数移动平均（`SmoothingAlpha`）平滑 GPU 耗时，丢弃超过 `HitchLimit` 的加载/切后台卡顿尖峰，在 `±Deadband` 死区内保持稳定，过载时快速下调（`CooldownDown`、`StepDown`），连续富余时平滑回升（`CooldownUp`、`StepUp`）。可通过 `SetFixedScale`、`ClearFixedScale`、`SetEnabled` 与 `SetScaleBounds`（例如将 `MaxScale` 上限绑定到 `quality.Preset.ResolutionScale`）覆盖或约束缩放范围。
- **零重分配子视口缩放**：`DynamicResolutionTarget` 按原生尺寸分配离屏颜色+深度 `gpu.RenderTarget`，每次 `Begin3D` 仅将 `SetViewport` 与 `SetScissor` 设为 `[0, 0, scaledW, scaledH]`，缩放比例逐帧变化时不会反复重建 GPU 纹理；`Upscale` 与 `UpscaleTemporal` 将所有采样严格钳制在有效子视口范围内，防止未使用区域的边缘纹素渗色。设置 `KeepDepth: true`（`DynamicResolutionTAAU` 下自动启用）可保留子分辨率深度供 `DepthTexture()` 与时域重投影读取，设置 `ReversedZ: true` 可启用反向深度 `[1, 0]`。
- **原生分辨率 HUD**：在 `gpu.View` 上挂载 [`scene.Overlay3D`](scene.md#3d-视图上的-2d-图层overlay3d) 以在 1:1 原生 `core.Canvas` 上绘制 2D HUD，或在 `Upscale`/`UpscaleTemporal` 后追加一个 `gpu.LoadLoad` 的原生 GPU HUD 通道，或在单个原生颜色通道内对单通道滤镜（`Bilinear`、`Nearest`、`Sharpen`、`EASU`）调用 `UpscaleIntoPass` 后紧接着绘制原生 GPU HUD 元素。
- **上采样滤波、EASU 与 TAAU**：可通过 `SetFilter`、`SetSharpness` 与 `SetRCASSharpness` 在 `DynamicResolutionBilinear`、`DynamicResolutionNearest`、`DynamicResolutionSharpen`、`DynamicResolutionEASU`（带邻域最值去振铃的 12 点定向椭圆 Lanczos-2 边缘导向空间上采样）与 `DynamicResolutionTAAU`（FSR2 风格时域超分辨率：支持来自可选 `Velocity` 纹理或 `PrevViewProj` 回退的 3×3 前景膨胀速度、5 点 Catmull-Rom 历史重采样、3×3 YCoCg 方差裁剪、深度遮挡与可选 `Reactive` 遮罩剔除、12 点 EASU 冷启动回退以及可选 5 点 RCAS 锐化）之间切换。配合 `HaltonJitter2D`、`JitterPhaseCount`、`JitterOffset` / `ApplyJitter`、`MipLODBias()`（低于原生分辨率时返回 `log2(scale)`，原生时为 `0`）、`ResetHistory()` 与 `BeginFrame()`，可在物体运动与动态缩放切换下稳定收敛至接近原生清晰度且无拖影。

## 烘焙光照贴图（`LightmapMesh`、`LightmapRenderer`）

`LightmapMesh` 与 `GPULightmapMesh` 在 40 字节交错顶点布局（`LightmapVertexLayout`、`LightmapVertex`）中同时保存主材质 UV（`UV0`，对应 glTF `TEXCOORD_0`）与独立的第二套光照贴图 UV（`UV1`，对应 glTF `TEXCOORD_1`）。当 `UV1` 为空时，`UploadLightmapMesh` 会平滑回退到 `UV0`，并通过 `GPULightmapMesh.UsedUV0Fallback()` 告知调用方。在 `game/gltf` 中，`Document.MaterialLightmap` 可从 `MOZ_lightmap`、`EXT_lightmap` 或 `extras.lightmap` 提取烘焙光照贴图绑定（包括 `KHR_texture_transform` / 图集 `uvScale` 与 `uvOffset`），`Document.LightmapTexCoords` 与 `PrimitiveLightmapUVs` 则解析 `TEXCOORD_1` 并在缺失时回退到 `TEXCOORD_0`。

```go
lmRef, err := doc.MaterialLightmap(prim.Material)
lmUVs, _, err := doc.LightmapTexCoords(prim, lmRef)

lmMesh, err := render3d.UploadLightmapMesh(cx, dev, render3d.LightmapMeshFromAttributes(
	prim.Positions, prim.Normals, prim.TexCoords0, lmUVs, prim.Indices,
), render3d.MeshUpload{Label: "room", Retained: true})

renderer, err := render3d.NewLightmapRenderer(cx, dev, camBuf.Layout(), render3d.LightmapRendererOptions{
	DepthFormat: gpu.FormatDepth24Plus,
	Retained:    true,
})

// 每帧在 OnFrame 中调用：
renderer.BeginFrame()
camBuf.WriteCamera(cam)
mat := render3d.DefaultLightmapMaterial()
mat.BaseColorTexture = albedoTex
mat.Lightmap = lightmapTex // RGBM / RGBD：用 TextureUpload{SRGB: false} 上传
mat.Encoding, err = render3d.ParseLightmapEncoding(lmRef.Encoding) // "" 即 LightmapLinear
mat.Intensity = lmRef.Intensity
mat.RGBMMaxRange = lmRef.RGBMMaxRange // 0 表示使用 DefaultRGBMMaxRange
mat.SetUVTransform(render3d.UVTransform{Scale: lmRef.UVScale, Offset: lmRef.UVOffset})
mat.DirectLight = &rig.Directional[0] // 可选：LightRig 中的光源，Direction 为光线传播方向
_ = renderer.Draw(pass, camBuf, lmMesh, worldMat, mat)
```

- **HDR 与 LDR 编码**：支持线性 8 位或 float16 HDR 纹理（`LightmapLinear`，配合 `UploadLightmapRGBA16F` 上传 float16）、sRGB LDR 纹理（`LightmapSRGB`，以 `TextureUpload{SRGB: true}` 上传时自动避免重复解码），以及面向 WebGL 2 与移动端的 8 位打包 HDR 格式（通过 `EncodeRGBM` / `EncodeRGBMImage` 使用 `LightmapRGBM`，以及通过 `EncodeRGBD` / `EncodeRGBDImage` 使用 `LightmapRGBD`）。
- **共享光照图集**：通过 `LightmapMaterial.UVScale` 与 `UVOffset`（或 `SetUVTransform`）指定子矩形变换，借助动态 uniform 偏移在同一渲染通道中让多个网格共享同一张烘焙光照图集。
- **环境回退与动态光叠加**：`LightmapMaterial.Lightmap` 为 nil 时使用 `AmbientFallback` 作为环境光；可将 `LightmapMaterial.DirectLight` 设为 `*DirectionalLight`（与 `LightRig` 中的类型相同，`Direction` 为光线传播方向），把它的 Lambert N·L 项叠加到烘焙光照上。法线经法线矩阵变换，因此非均匀缩放的关卡几何也能得到正确光照。`Intensity` 为 0 表示没有烘焙光；`DefaultLightmapMaterial` 将其设为 1。
- **输出编码**：着色器会把线性结果编码为 sRGB，与 `LitPBRWGSL` 和材质管线一致，因此同一通道中绘制的光照贴图几何与 PBR 光照物体颜色一致。颜色格式（`LightmapRendererOptions.ColorFormat` 或表面格式）为 sRGB 时，编码交给硬件完成。
- **图集变换**：`LightmapRef.UVScale` / `UVOffset` 是唯一生效的图集变换；`LightmapRef.Texture` 不携带 scale 与 offset，因此不要再用 `TransformTexCoords` 对它应用一次。数值来源见[烘焙光照贴图](3d-models-blender.md#烘焙光照贴图)。
- **纹理流式加载**：`BeginFrame` 会丢弃已关闭的光照贴图与反照率纹理对应的缓存绑定组，因此流式加载关卡或热重载光照贴图不会让缓存无限增长。
- **适用范围**：`LightmapRenderer` 是独立的 Lambertian 渲染路径，结果为反照率乘以（烘焙光照加可选的一盏 `DirectionalLight`）。它不支持金属度-粗糙度、法线、遮蔽或自发光贴图，也不读取 `LightRig`。

### PBR 光照贴图路径（`GPUPBRLightmap`、`NewPBRLightmapPipeline`、`UploadGLTFPBRLightmaps`）

如果希望在烘焙几何体上同时保留完整的 glTF 2.0 金属度-粗糙度 PBR 材质（基础色、金属度-粗糙度、法线、遮蔽、自发光、透明模式、双面渲染）以及 `LightRig` 的动态光源（方向光、点光源、聚光灯），请将 `NewPBRLightmapPipeline` 与 `GPUMaterial`、`GPUPBRLightmap` 配合使用：

```go
matSet, err := render3d.UploadGLTFMaterials(cx, dev, defaults, doc, render3d.GLTFMaterialUpload{Retained: true})
lmSet, err := render3d.UploadGLTFPBRLightmaps(cx, dev, doc, render3d.GLTFPBRLightmapUpload{Retained: true})
lmMeshData, err := render3d.LightmapMeshFromGLTF(doc, prim)
lmMesh, err := render3d.UploadLightmapMesh(cx, dev, lmMeshData, render3d.MeshUpload{Retained: true})

pipe, err := render3d.NewPBRLightmapPipeline(
	cx, dev,
	camBuf.Layout(), lightBuf.Layout(), defaults.Layout(), lmSet.Layout(),
	render3d.PBRLightmapPipelineOptions{DepthFormat: gpu.FormatDepth24Plus, Retained: true},
)

// 在 OnFrame 中：
pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
lightBuf.Bind(pass)
pass.SetBindGroup(render3d.PBRLightmapMaterialGroup, matSet.Material(prim.Material).BindGroup())
lmSet.Lightmap(prim.Material).Bind(pass) // 或用 lmSet.NewInstance(...) 为不同节点创建独立变换实例
lmMesh.Draw(pass)
```

- **绑定组与顶点布局**：复用 40 字节 `LightmapVertexLayout`（`Position`、`Normal`、`UV0`、`UV1`），或配合 `UploadColoredLightmapMesh` 与 `PBRLightmapPipelineOptions.VertexColors: true`（`PBRLightmapColoredWGSL`）使用 56 字节 `ColoredLightmapVertexLayout`（在 `@location(4)` 扩展线性 RGBA `COLOR_0`），绑定组依次为 `CameraGroup`（0）、`LightGroup`（1，`GPULightBuffer`）、`PBRLightmapMaterialGroup`（2，由 `NewGPUMaterial` 或 `UploadGLTFMaterials` 创建的 `GPUMaterial`）以及 `PBRLightmapGroup`（3，`GPUPBRLightmap`，携带模型/法线矩阵、图集 `UVTransform`、`LightmapEncoding`、`Intensity`、`RGBMMaxRange`、方向与阴影遮罩参数，以及绑定 1–2 的主光照贴图纹理/采样器、绑定 7 的线性 L1 方向光照贴图与绑定 8 的线性 4 通道阴影遮罩）。`PBRLightmapPipelineOptions.ReversedZ` 启用反向 `[1, 0]` 深度比较。
- **方向光照贴图、阴影遮罩与着色公式**：解码后的光照贴图替换环境光 / 间接漫反射项，计算为 `(1 - metallic) * baseColor * decodedLightmap * intensity * dirMod * occlusion`（不会重复叠加 `LightRig.Ambient`）。绑定线性 `RGBA8Unorm` 的 `PBRLightmap.DirectionalLightmap`（`RGB = dir*0.5+0.5`，`A = coherence`）时，`dirMod` 执行能量守恒的相干度加权 Half-Lambert 法线贴图调制（`mix(1, hl(N, domDir)/max(hl(geomN, domDir), 0.125), coherence)`）并叠加可选的主方向 GGX 高光波瓣（`DirectionalSpecular`，可通过 `DisableDirectionalSpecular` 关闭）。绑定线性 `RGBA8Unorm` 的 `PBRLightmap.Shadowmask` 与 `ShadowmaskChannels` 时，每盏混合光的实时 Cook-Torrance GGX 直接光按对应阴影遮罩通道衰减（与动态阴影结合时取 `min(realtimeShadow, bakedShadowmask)`）。`PBRLightmapSpecularIBLWGSL` 提供仅镜面的反射探针/天空 IBL，避免重复叠加漫反射 SH IBL。CPU 参考实现为 `EvaluatePBRLightmap`。
- **glTF 集成**：`UploadGLTFPBRLightmaps` 解析 `MOZ_lightmap`、`EXT_lightmap` 与 `extras.lightmap`（含 `KHR_texture_transform`、`scaleOffset`、`uvScale`、`uvOffset`、`intensity`、`encoding`、`rgbmMaxRange`），对光照贴图纹理与采样器去重，并返回与 `GLTFMaterialSet` 配对的 `GLTFPBRLightmapSet`（多个节点共享同一材质但变换不同时可用 `NewInstance`）。

### 何时使用 `LightmapRenderer`，何时使用 PBR 光照贴图路径

- **使用 `LightmapRenderer`**：适合轻量级静态建筑、移动端/低端设备填充率预算紧张的场景，或只需要反照率贴图（`UV0`）、烘焙光照贴图（`UV1`）以及至多一盏 Lambert 方向光的纯漫反射烘焙几何——每次绘制只绑定两张纹理，并通过 `BeginFrame` / `Draw` 自动管理动态 uniform 环形缓冲。
- **使用 PBR 光照贴图路径（`NewPBRLightmapPipeline` + `GPUPBRLightmap`）**：只要烘焙几何还需要金属度-粗糙度贴图、切线空间法线贴图、环境遮蔽贴图、自发光贴图、Alpha Mask/Blend、双面材质、HDR `LinearOutput`，或需要在同一条管线中叠加 `LightRig` 的方向光、点光源与聚光灯动态直接光，就应选择 PBR 光照贴图路径。

### 场景光照贴图烘焙（`render3d/lightbake` 与 `game bake lightmaps`）

要在不往返 Blender 的情况下直接从场景 YAML 烘焙光照贴图，可为静态几何体设置 `lightmap: {static: true, texelScale: 1}`、为光源设置 `bake: static`（烘焙直接与间接光）、`bake: mixed`（间接反弹写入光照贴图、最多 4 通道静态遮挡写入线性 `RGBA8` 阴影遮罩，同时保留实时直接光与高光）、`dynamic`（仅实时）或 `off`（排除在烘焙之外），然后运行：

```sh
go tool game bake lightmaps scenes/level.scene.yaml
```

`github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake` 中的离线纯 Go 烘焙器（游戏运行时不会引入）按四个阶段执行：

1. **UV2 展开与打包**：对缺少 `TEXCOORD_1` 的网格按法线和无重叠投影切分 UV 岛（通过自适应 UV 空间哈希加速重叠检测，使高密平滑网格的 UV 岛生长接近线性时间），并以可配置的纹素间距（`-padding`）打包进光照图集。已有 glTF `TEXCOORD_1` 时直接复用；生成的 UV2 以 glTF 风格的小端 `float32x2` `.uv2.bin` 缓冲区写在场景旁。
2. **确定性多线程 CPU 路径追踪**：在所有可见静态几何体上构建分桶 SAH BVH，积分 `bake: static` 光源的直接光（面光源每个采样在其矩形或椭圆上随机取一点，并受 `spread` 限制；设置了 `radius` 的点光源和聚光灯每个采样朝该大小的球体随机取一个方向；设置了 `angle` 的方向光每个采样在该角直径的锥体内随机取一个方向，因此阴影柔和，太阳阴影离遮挡物越远越柔和，而光栅化的阴影贴图忽略 `angle`；带 `projector` 投影贴图的聚光灯按 `render3d.EvaluateSpotCookie` 的投影与 `Up` 滚转规则调制光强，带立方体贴图或 `.ies` `projector` 的点光源按 `render3d.EvaluatePointCookie` 的方式调制光强）、可配置间接反弹次数（`-bounces`）、天空光、自发光表面、环境光遮蔽以及可选的 L1 球谐方向图（`-directional`）。每个纹素从 `(seed, atlas, y, x)` 派生 SplitMix64 种子，不同线程数下产出逐比特一致的结果。
3. **保边去噪与边缘膨胀**：先按 UV 岛编号、法线与世界坐标执行 à-trous 小波（`-denoise atrous`）或双边滤波（`-denoise bilateral`），再沿 UV 岛边界向外膨胀有效纹素，避免双线性采样渗出黑边。
4. **附属文件、阴影遮罩与光照探针输出**：写出 RGBM PNG（`-format rgbm`）或 Radiance `.hdr`（`-format hdr`）图集、可选的方向图（`*_dir.png`）与 4 通道线性 `RGBA8` 阴影遮罩图集（`*_shadowmask.png`，由 `lightbake.BakeShadowmask` 烘焙，并在附属文件中记录 `shadowmaskPath` 与 `shadowmaskLights`）、供动态物体采样的 `LightProbeGrid`（`*.probes.yaml`）以及带版本号的 YAML 附属文件（`<scene>.lightmaps.yaml`，参见[烘焙光照贴图附属文件](formats.md#烘焙光照贴图附属文件)），其中记录由 `sceneformat.LightmapSceneHash` 计算的 `sceneHash`。`game check` 会校验全部引用，并在场景光源或静态几何体改动后报告附属文件过期。

运行时，`scenemodel.Build`（读取 `SceneDoc.Lightmaps`）或 `scenemodel.BuildWith`（按 `BuildOptions.ScenePath` 自动发现 `<scene>.lightmaps.yaml`，并同时支持 glTF `MOZ_lightmap` / `EXT_lightmap` / `extras.lightmap`）会挂载烘焙光照贴图、方向光照贴图、阴影遮罩和探针网格。`scenemodel.Renderer` 在绘制带光照贴图的静态部件时同时启用方向法线贴图凹凸、混合光阴影遮罩与实时 CSM/方向光动态阴影融合（级联范围内取 `min(realtimeShadow, bakedShadowmask)`，超出级联距离平滑过渡到烘焙阴影遮罩），以及不重复叠加漫反射 IBL 的反射探针/天空镜面 IBL；跳过这些部件上 `bake: static` 光源的实时计算，同时继续用动态/混合光源与烘焙 `LightProbeGrid` 照亮动态物体。

| 烘焙前（仅实时点光源直接光） | 烘焙后（`game bake lightmaps`） |
| --- | --- |
| ![烘焙光照贴图前的房间渲染](../../screenshots/render3d-lightmaps/before.png) | ![烘焙光照贴图后的房间渲染，带有柔和阴影、红绿间接溢色与探针照亮的动态球体](../../screenshots/render3d-lightmaps/after.png) |

## 路径追踪摄像机渲染

`lightbake.RenderCamera` 用光照贴图烘焙器所用的同一个确定性纯 Go 路径追踪器，追踪摄像机看到的已构建场景，作为光栅化器之外的离线参考渲染；`lightbake.RenderCameraImage` 再把结果色调映射为 `*image.RGBA`。两者都是实验性的。`game render -renderer pathtrace` 在命令行中调用它们（参见[无窗口渲染 3D 场景](cli.md#无窗口渲染-3d-场景)）。

```go
built, _ := scenemodel.Build(doc, scene3d.NewNode(""), assets)
cam, _ := built.ActiveCamera(16.0 / 9.0)
img, err := lightbake.RenderCameraImage(built, cam, lightbake.CameraRenderOptions{Width: 640, Height: 360, Samples: 64, Seed: 1})
```

摄像机可以是任意 `*scene3d.Camera`，例如 `scenemodel.Camera.SceneCamera` 或 `Built.ActiveCamera` 返回的摄像机；透视和正交投影都支持，也支持全景（见下文）。与 `BakeScene` 不同，渲染不需要 `lightmap` 块或 UV2：它采用所有可见且启用的可绘制对象，以及所有可见且启用的光源（不论 `bake` 取值，它只控制光照贴图烘焙），再加上环境的天空和自发光表面。面光源每个采样在其矩形或椭圆上随机取一点并发射一条阴影光线，因此会投下柔和阴影，作为光栅化器面光源阴影的参考，强度约定与光栅化器相同（`radiance = intensity / area`）；与光栅化器一样，摄像机光线看不到发光面本身。设置了 `angle` 的方向光与烘焙器一样，每条阴影光线朝其锥体内的随机方向发射。设置了 `radius` 的点光源或聚光灯是辐射亮度为 `intensity / (pi * radius^2)` 的发光球体，在它所占的锥体内采样，因此阴影离遮挡物越远越柔和，而无遮挡的表面接收到的光与没有半径时相同；范围窗口、聚光锥和投影贴图仍从球心计算，并且与面光源一样，球体会出现在反射和折射中，但摄像机光线看不到它。面光源的 `spread` 把光源每一点的发光限制在绕其法线的锥体内，锥体内的亮度不变，因此收窄它会缩小照亮的区域并降低总功率。`radius: 0` 和 `spread: 180` 的渲染结果与不设置它们时逐比特一致。带 `projector` 投影贴图的聚光灯与点光源在直接光照、间接反弹、光照贴图与探针烘焙以及焦散光子发射中均乘以线性 RGB 投影因子，聚光灯按 `render3d.EvaluateSpotCookie` 的投影与 `Up` 滚转规则，点光源按 `render3d.EvaluatePointCookie` 在光源节点旋转后的坐标系中查立方体贴图；不带投影贴图的场景产出与之前逐字节一致。追踪器无法计算的光源类型会使渲染失败，而不是被忽略。天空只像光栅化器的基于图像的光照那样照亮画面，按 `iblIntensity` 缩放，所以没有设置它的 `color`、`gradient` 或 `procedural` 天空不增加光照，但仍显示在场景背后；`BakeScene` 则始终用整个天空照明，因为运行时光照贴图会取代环境光和基于图像的光照。

- **着色**：表面使用光栅化器的金属度-粗糙度模型。光源和自发光表面用 `render3d.EvaluatePBR` 着色（按 1 − F 加权的漫反射、带 Schlick 菲涅尔和高度相关 Smith 可见性的 GGX 镜面反射、`clearcoat` 清漆层与 `sheen` 光泽层），`subsurface` 按光栅化器的逐光源权重着色，因此单个光源下的表面与光栅化器的着色一致。薄表面的 `subsurface`（`radius: 0`）把它那部分漫反射光透到表面另一侧；实体的则按 `radius` 乘以三角形顶点法线的均方根曲率把它散布到明暗交界线两侧，与光栅化器的环绕光照及 `PBRMaterial.Curvature` 取该曲率时的 `ShadePoint` 一致，但仅限阴影光线能到达光源之处：实体网格本身挡住了来自表面以下的大部分光，而光栅化器在光源不投射阴影时会用环绕光照照亮这部分。顶点法线把三角形圆滑化时，只要光在插值法线之上就算照在表面上，即使它低于三角形平面；此时光线从顶点法线所描述的圆滑表面出发，低多边形网格的明暗交界线因此不会沿三角形出现折线，并且只有三角形与该点之间没有遮挡时才放行，光不会穿墙漏入。带 `sheen` 或 `subsurface` 的材质用弯折法线而非微表面法线贴图来着色法线贴图。每次击中按各波瓣携带的光量，从漫反射（同时覆盖光泽层）、镜面、清漆、透射或次表面波瓣中采样下一个方向（GGX 按可见法线采样），并用幂启发式将该方向到达的光源和自发光表面与光源采样加权合并。`transmission` 按 `ior` 和表面粗糙度折射穿过表面，并像光栅化器那样以基础色着色；网格被视为实体的边界，光线从其背面离开，按精确菲涅尔反射并处理全内反射。`KHR_materials_specular`（`Material.Specular`、`SpecularTexture` 与 `SpecularColorTexture`，由 `scenemodel.Material` 与 glTF 填充）在保持基础漫反射与透射能量守恒的前提下缩放并着色电介质反射（默认系数 1 与白色与之前逐比特一致）。`KHR_materials_iridescence`（`Material.Iridescence`、`IridescenceTexture` 与 `IridescenceThicknessTexture`，由 `scenemodel.Material` 与 glTF 填充）在电介质与金属基底上叠加 Belcour & Barla（2017）薄膜 Airy 干涉，并按薄膜最强通道衰减漫反射与透射能量（系数 0 或厚度 0 与之前逐比特一致）。`KHR_materials_dispersion`（`Material.Dispersion`，由 `scenemodel.Material` 与 glTF 填充）把透射材质折射的光按颜色分开，焦散也包括在内，并带来需要更多采样才能消除的彩色噪点。`Bounces`（默认 `3`）是第一次击中后采样的方向数，透过玻璃球看到背后需要至少两次。`DirectOnly` 不追踪相互反射，但与 Cycles 一样仍把环境算作直接光：在第一次击中处采样一个方向，若它逸出场景，就加上环境光项和天空的基于图像的光照，因此被遮挡的表面保持暗。没有击中任何几何体的主光线返回天空，不含环境的环境光项；除非 `ClampDirect` 或 `ClampIndirect` 另有设置，漫反射弹射之后收集到的光与烘焙一样做钳制。
- **光路**：与 Cycles 一样，`DiffuseBounces`、`GlossyBounces` 和 `TransmissionBounces` 在总数 `Bounces` 之内分别限制各类弹射（`0` 使用 `Bounces`，大于它会报错），因此 `Bounces: 24, DiffuseBounces: 2, GlossyBounces: 4, TransmissionBounces: 24` 能透过十块封闭玻璃板（每块折射两次），而漫反射路径仍然很短。光线穿过镂空和混合表面不消耗 `Bounces`；`TransparentBounces` 限制穿过的数量（`0` 表示不限），阴影光线也受此限制。`ClampDirect` 和 `ClampIndirect` 分别限制每份直接光和相互反射光的亮度（`0` 保持默认，`+Inf` 取消限制），`FilterGlossy`（可从 `1` 开始）在漫反射或粗糙弹射之后加宽光泽波瓣；它们以能量或清晰度换取更少的萤火虫噪点。`DisableReflectiveCaustics` 和 `DisableRefractiveCaustics` 去掉漫反射弹射之后遇到的光泽反射和折射，不影响光子 `Caustics`。
- **纹理与透明度**：基础色、金属度-粗糙度、法线、自发光、遮蔽、透射、镜面反射和虹彩贴图都按材质的 `uv` 变换在 UV0 上读取，`triplanar` 材质则按光栅化器的盒状投影读取，并各自使用纹理的采样器：按放大过滤方式（`filter: nearest` 或 glTF 的 `magFilter`）做双线性或最近点采样，每个轴按重复、钳制到边缘（`repeat: false`）或镜像重复寻址；无需 mipmap，因为每像素的大量采样已对缩小的纹理求了平均。基础色透明度是直通（非预乘）的，KTX2 纹理从基础层级解码，无法解码时渲染失败并给出纹理名称。凡是光栅化器绘制 glTF `COLOR_0` 顶点色的地方，基础色和透明度都乘以顶点色；法线贴图使用光栅化器绘制时所用的网格切线。贴图法线的镜面、清漆和透射波瓣用基于微表面的法线贴图（Schüssler 等，2017）着色：表面被看作由贴图法线所在的小面和一个垂直于表面的镜面小面组成的微表面，倾斜波瓣原本会反射到表面以下的光由镜面小面送回表面之上，因此凹凸金属在任何粗糙度下都保留反射和亮度，不会在贴图倾斜处变黑或变暗。漫反射波瓣则使用向几何法线弯折、直到视线反射刚好离开表面的贴图法线（Cycles 的修正），以保留光栅化器绘制的起伏，因为在微表面上漫反射小面无论朝哪边倾斜接收的光都相同，但其余弦波瓣落到表面以下的部分仍会损失，在贴图倾斜较大处粗糙电介质约暗几个百分点；与几何法线夹角接近 90° 的贴图法线，所有波瓣都这样处理。没有法线贴图的表面与之前逐位一致；遮蔽只减弱沿采样方向到达的光（天空和弹射光），不减弱直接采样的光源和自发光表面，与光栅化器只把它用于环境光和基于图像的光照一致。摄像机光线和阴影光线会在 `alpha: cutout` 表面低于阈值处穿过，在混合或 `hash` 表面以 1 − alpha 的概率穿过，因此镂空的植被投下镂空的阴影，混合表面投下部分阴影。`unlit` 表面对摄像机光线以及镜面反射和折射呈现其基础色（含纹理和顶点色）加自发光，仍投下阴影，但与光栅化器一样不照亮周围。基础色与光栅化器一样乘以对象的 `tint`、`selfModulate` 以及它和各祖先对象的 `modulate`，`BakeScene` 也是如此。`blend: lighter`、`multiply` 或 `screen` 的材质按光栅化器的混合方式叠加在其后方内容之上：加上其颜色乘以 alpha、乘以其颜色，或按其颜色提亮；与光栅化器的混合部件一样不投射阴影，烘焙时光线直接穿过它。
- **姿势**：蒙皮和变形网格按渲染开始时光栅化器绘制的姿势追踪（`scenemodel.Drawable.PosedMesh`），所以要路径追踪动画的某一帧，先用 `anim3d` 片段的 `Skin.ApplyPose`、过场动画定位或 `Drawable.SetMorphWeights` 摆好姿势。被负缩放或其蒙皮关节镜像的部件仍以外侧为正面，与光栅化器的绘制一致（`Drawable.PartMirrored`），`BakeScene` 也从外侧烘焙镜像部件。
- **地形与贴花**：地形按完整精度追踪，而不是光栅化器的细节层级，每次击中都用 `render3d.EvaluateTerrainMaterial` 根据地形着色器读取的 splat、图层、高度混合和坡度三平面采样着色，因此地形会投射和接收阴影，并反弹自身颜色。植被实例按光栅化器从摄像机出发使用的绘制距离和密度追踪，但不按视野剔除，因此视野外的实例仍会投下阴影。贴花在表面受光照之前，按其 alpha 把颜色和法线贴图混合进它落在的表面，接收者与光栅化器的选择相同：不包括贴花自身的对象，只包括遮罩中的层，只在其投影盒内，且不包括地形。光栅化器把贴花叠加在已受光照的表面上而不对其计算光照，所以贴花的亮度在两种渲染中可能不同。
- **标签、精灵与毛发**：标签和精灵作为不受光照的四边形追踪，按光栅化器的方式朝向摄像机（面向摄像机、绕自身轴旋转或保持固定），使用场景时间对应的精灵帧，并乘以对象的 tint、modulate 和 alpha。它们按 alpha 叠加在后方内容之上，不投射阴影，与光栅化器混合绘制广告牌、并在阴影通道中跳过它们一致。标签的距离场字形会按光栅化器的覆盖率和描边计算，以图集两倍的分辨率绘制成一张图像。毛发按光栅化器朝向摄像机展开的发丝条带追踪，从根部到尖端渐变着色，并与光栅化器一样只通过每根发丝的根部法线着色和受光，既不把它翻向摄像机，也不用条带自身的面法线代替。根部背向摄像机的发丝在追踪中不受直接光照，而光栅化器会对这类法线钳制 N·V，仍用其根部朝向的光源照亮它。它按 `castShadow` 投射阴影：`off` 的毛发不投射阴影，`only` 的毛发只在阴影中出现，与光栅化器只在阴影通道而不在主通道中绘制它一致。这对反弹光线到达的光源和自发光表面同样成立，而不只是阴影光线。浓密的毛发会比光栅化器中略暗，因为光栅化器的阴影贴图漏掉了发丝之间的大部分相互遮挡。
- **光线可见性、抠除与阴影捕捉**：对象的场景字段 `rayVisibility`、`holdout` 和 `shadowCatcher`（见 [scenemodel](scenemodel.md)）只作用于路径追踪器，地形植被也包括在内。光线会穿过对其类型隐藏的对象；`castShadow: "off"` 让可绘制对象对阴影光线隐藏，`castShadow: only` 让它对其余光线全部隐藏。面积光和自发光表面只会被能挡住阴影光线的物体遮挡，反射中也是如此，因此仅对 `glossy` 光线隐藏的对象，仍会挡暗镜中位于它后方的灯。使用 `Hardware` 时，只要有对象对某类光线隐藏，这类光线就在 CPU 上追踪，阴影捕捉面上的光照同样在 CPU 上计算。
- **Alpha**：渲染的对象中有抠除对象或阴影捕捉面时，`CameraImage.Alpha` 保存每个像素的覆盖率，`Pix` 已预乘该值，`RenderCameraImage` 返回预乘的 `image.RGBA`。抠除对象和场景后方的天空是透明的。阴影捕捉面为黑色，其 alpha 等于一减去亮度之比：有其他对象时的光照除以场景中只有阴影捕捉面和自发光对象所发的光时的光照。因此叠加到照片上时，它会像这些对象那样压暗地面；对象给它增加的光会被舍弃。
- **烘焙仍只算漫反射**：`BakeScene` 和 `Bake` 仍只积分漫反射光，把金属或玻璃表面当作漫反射反照率 `(1 − metallic) × baseColor`。它们读取基础色、自发光和 alpha 的方式与相机渲染相同：反弹光按采样器、`uv` 变换或三平面投影读取基础色贴图并乘上顶点色，自发光表面经自发光贴图发光，KTX2 纹理会被解码，光线可穿过镂空和混合表面，因此植被面片和格栅会投下镂空阴影。光照贴图存的是运行时乘以该反照率的辐照度，与观察方向无关，而镜面反射和折射取决于观察方向，运行时由自身的光源和基于图像的光照补上镜面项。
- **像素滤波器**：默认情况下，每个像素用一像素宽的方框滤波平均它的采样。`CameraRenderOptions.Filter` 可改选 `PixelFilterGaussian` 或 `PixelFilterBlackmanHarris`，它们在细小几何体和高对比度边缘上的锯齿更少；`FilterWidth`（0.01 到 10 像素）按 Cycles 的方式缩放滤波器：方框覆盖一个宽度，高斯的标准差是宽度的四分之一，Blackman-Harris 覆盖两倍宽度。0 表示方框用 1，其他滤波器用 Blender 的默认值 1.5。每个采样的权重都相同，因此滤波器可与自适应采样、采样计划、景深和 `Hardware` 选项一起使用；重放 `CameraSamplePlan` 时应使用记录它时的滤波器。
- **采样器**：`CameraRenderOptions.Sampler` 选择相机路径的采样方式。默认的 `CameraSamplerIndependent` 使用独立随机数；`CameraSamplerSobol` 从经 Owen 扰乱的 Sobol 序列抽取像素、镜头、灯光和 BSDF 采样，以及路径是否穿过每个 Alpha 混合表面，在每像素采样数相同时噪点更少，在大面积灯光和天空下、`Samples` 取 2 的幂时效果最明显。只有少数采样能命中的细小明亮区域改善不大。两者收敛到同一图像，并可与自适应采样、采样计划、景深和 `Hardware` 选项一起使用；重放 `CameraSamplePlan` 时应使用记录它时的采样器。焦散光子始终使用独立随机数。
- **光圈**：`CameraRenderOptions.Aperture` 设定 `DepthOfField` 所用镜头开口的形状，也就决定了散景的形状。`Blades`（0 表示圆形，否则至少为 3）把开口变成与圆形开口面积相同的正多边形，`BladeRotation` 以弧度为单位逆时针旋转该多边形，`Ratio`（高宽比，0.01 到 100，0 表示 1）像变形宽银幕镜头那样压缩宽度，因此取 2 时散景的高度是宽度的两倍。它可与包括 `Hardware` 在内的所有其他选项一起使用；没有设置 `DepthOfField` 时使用会报错。光栅化器的景深仍为圆形散景。
- **场景相机**：`opts.ApplySceneCamera(c, cam, pose)` 按场景文件给相机 `c` 的设置（`panorama`、带 `blades` 与 `bladeRotation` 的 `dof`，以及 `motionBlur`，参见[路径追踪的相机光学](scenemodel.md#路径追踪的相机光学)）填写 `Panorama`、`DepthOfField`、`Aperture` 和 `Shutter`，用于从 `cam := c.SceneCamera(aspect)` 渲染。请先设置 `Width` 和 `Height`。`pose` 把场景移到相对于所渲染帧的某个时刻（以帧为单位），并返回那时的相机；`pose` 为 nil 时不做运动模糊。
- **全景**：`CameraRenderOptions.Panorama` 从透视摄像机的位置和朝向渲染全景，此时摄像机的视场角、宽高比和镜头偏移不起作用。`Kind` 可选 `PanoramaEquirectangular`（`LongitudeMin`/`LongitudeMax`、`LatitudeMin`/`LatitudeMax`，默认为整个球面）、`PanoramaFisheyeEquidistant`（`FieldOfView`）、`PanoramaFisheyeEquisolid`（以毫米为单位的 `FocalLength` 和 `SensorSize`）、`PanoramaFisheyePolynomial`（`Polynomial`，实测镜头的系数，与 Blender 的系数符号相反）、`PanoramaMirrorBall`（与真实镜面球的照片不同，左右不翻转）或 `PanoramaCylindrical`（经度范围，以及半径为 1 的圆柱上的 `HeightMin`/`HeightMax`）。角度以弧度为单位，从视线方向算起，向右和向上为正。要把等距柱状投影的渲染结果用作环境贴图，应让摄像机朝向 +X 且 +Y 向上，这正是 `CubemapFromHDREquirectangular` 读取的布局。鱼眼和镜面球图像是圆形：`CameraImage.Alpha` 保存每个像素的覆盖率，圆外为 0，色调映射后的图像在圆外透明。`DepthOfField` 可用于鱼眼和圆柱类型，对焦距离沿每条光线测量，用于另外两种类型会报错；包括 `Hardware` 在内的所有其他选项都可与各种全景一起使用。
- **多个视角**：`lightbake.PrepareCameraScene(built)` 返回 `*CameraScene`，它的 `Render(cam, opts)` 与 `RenderCamera` 结果相同，但摆好姿势的网格、解码后的纹理和光线求交结构会从一次渲染沿用到下一次。除了只有 `RenderCamera` 接受的 `Shutter`，每次渲染的选项都可以不同。场景改变后调用 `Update(built)`：只改灯光和环境几乎没有开销；网格移动、变形或材质改变时会重建求交结构，但保留纹理。朝向摄像机的标签、精灵和毛发，按距离选取的地形植被，以及按摄像机细分的置换网格，会让每个视角都重新准备网格。光线查询设备也会把这些数据的副本和编译好的着色器从一次渲染保留到下一次。`Prepare(cam, opts)` 让它在需要之前先编译后面某次渲染的着色器；在 Vulkan 下，驱动会同时编译几张图的着色器。设置 `CameraRenderOptions.AnyMaterial` 后，材质不同的场景共用着色器，出现新的外观时也无需编译。`Close` 释放它；请在关闭设备之前调用。
- **运动模糊**：`CameraRenderOptions.Shutter`（`*CameraShutter{Open, Close, Steps, Pose}`）模糊在 `Open` 到 `Close` 之间运动的内容。`RenderCamera` 在两者之间均匀分布的 `Steps` 个时刻（默认 3，范围 2 到 129）调用 `Pose`，由它通过脚本、动画片段或蒙皮姿势把场景移到该时刻，并返回摄像机；返回 nil 表示沿用传入的摄像机。之后每个采样都在各自的时刻看到摄像机、灯光、贴花和网格，阴影和反弹光也包括在内，因此运动物体留下平滑的拖影，渲染耗时也几乎不随姿势数量变化。两个姿势之间，节点沿最短的旋转转动，位置、缩放和变形的顶点沿直线移动，因此姿势数量要足够多，使任何物体在相邻两个姿势之间都转不到半圈。材质和天空保持第一个姿势时的状态；可见性或精灵帧的变化在两个姿势的中点切换。渲染后场景停留在最后一个姿势。使用快门时始终在 CPU 上渲染，不论 `Hardware` 选项和 `GPUDevice` 如何设置；与 `Caustics` 同时使用会报错。其他选项都可与它一起使用。带置换贴图的网格可以移动和转动，但变形会报错，并按第一个姿势时的位置细分。毛发以条带绘制时可以模糊；用 `Hair` 作为纤维追踪的毛发，以及 `Volumes` 追踪的雾和烟，都必须静止，否则报错。`PassDepth` 从每个采样所在时刻的摄像机开始测量。
- **输出**：`RenderCamera` 以 `CameraImage` 返回每个像素平均后的线性辐射度；`RenderCameraImage` 通过 `render3d.ApplyToneMap` 应用 `built.Environment.ToneMap`（曝光、色调映射算子和颜色调整）。
- **光照与数据通道**：`CameraRenderOptions.Passes` 选择要记录到 `CameraImage.Passes` 的缓冲区，不改变 `Pix`。光照通道 `PassDiffuse`、`PassGlossy` 和 `PassTransmission` 按光线离开第一个表面时的波瓣，把光拆成 `Direct`、`Indirect` 和 `Color`；三者的 `(Direct + Indirect) × Color` 加上 `Emission` 和 `Environment` 就是 `Pix`。数据通道保存第一个表面沿摄像机轴向的深度、世界空间法线、位置、UV、反照率，以及对象和材质索引，只对击中表面的采样取平均，这些采样所占比例为 `Coverage`；索引取最多采样看到的那个。叠加在后方内容之上的表面、抠除对象和阴影捕捉面没有数据。
- **降噪引导**：`PassDenoise` 在 `CameraImage.Passes.Denoise` 中记录降噪器需要的信息，与 `Pix` 使用同一批采样取平均：漫反射光与其余光分开保存、两者各自的方差、给两者着色的颜色，以及表面的法线和距离。它们描述的是第一个既不是光滑镜面也不是透明玻璃的表面，因此记录的是镜中或玻璃后面的内容，而不是镜子本身。只有这一个通道在光线查询设备追踪完整路径时也会记录。
- **光照组**：`CameraRenderOptions.LightGroups` 把每个 `CameraLightGroup` 所列场景对象以及环境的光记录到 `Passes.LightGroups`，其余光源的光记录到 `Passes.Ungrouped`；它们相加等于 `Pix`，因此渲染后仍可重新调整各灯光的强弱。光照通道和光照组与 `HardwareShading` 同用会报错，数据通道可与所有选项同用。`RenderCameraImage` 两者都不接受。
- **光照与阴影链接**：光源的 `lightMask` 和 `shadowMask` 与光栅化器一样，同对象的 `layers` 匹配。不在光照遮罩内的表面不直接接收该光源的光，不在反射中显示它，也不会聚焦出它的焦散，但仍接收其他表面反弹的光。不在阴影遮罩内的网格不遮挡该光源，但仍被它照亮；这样排除的玻璃让光原样穿过，且只计一次。`BakeScene` 忽略这两个遮罩。使用 `Hardware` 和 `gpu.RayQuery` 选项时，若光源的阴影遮罩排除了某个网格，朝向它的阴影光线在 CPU 上追踪，并且这样的光源会使整次渲染停用 `HardwareShading`。
- **多光源采样（光源树）**：当场景中有效局部光源（点光源、聚光灯与面光源）超过 8 盏时，`RenderCamera` 会构建空间与朝向锥光源树 BVH（Conty Estevez 与 Kulla 2018），在每个着色点按功率、包围盒、朝向锥、表面法线与 `lightMask` 重要性采样一盏局部光源，并为 BSDF 命中的发光体乘以一致的选择概率以保持无偏 MIS；方向光与环境光仍留在树外单独采样。有效局部光源不超过 8 盏的场景，以及追踪完整路径的光线查询设备，会在路径最初的表面上计算每一盏光源。当路径从粗糙表面继续前进，且场景有 6 盏或更多无半径的点光源与聚光灯时，只为其中一盏追踪一条阴影光线，按各灯在无遮挡时会送出的光量选取，几乎不增加噪声，却省去大部分阴影光线。
- **环境采样**：`CameraRenderOptions.EnvironmentSampling` 还把天空当作光源采样。路径继续前进的每个表面都会朝 HDR 立方体贴图或渐变天空中较亮的部分多追踪一条阴影光线，并用幂启发式与表面采样的方向加权合并，因此 HDRI 中又小又亮的太阳在每像素几十个采样下就能投下干净的阴影，而不是产生萤火虫噪点。它改变的是噪点而不是光照，只有一处例外：不启用该选项时，对漫反射弹射之后所收集光照的钳制会使强烈的太阳变暗；启用后，第一个表面直接从天空接收的光不再被钳制，后续表面因钳制损失的光也更少。各方向亮度相同的天空，渲染结果与不启用时逐比特一致。对于透过窗户照亮的房间，在每个开口处放一个设置了 `portal: true` 的面光源，使其正面朝向房间：位于入口正面的表面便只透过这些入口寻找天空，这对均匀的天空同样有效。未标记开口的光仍会计入，只是仅靠采样方向得到。该选项可与所有其他选项一起使用；启用 `HardwareShading` 时，天空的光照在 CPU 上着色，而天空透过玻璃的光仍只来自折射光线，因此它的焦散仍有噪点。
- **实心玻璃与薄玻璃**：材质为单面，或网格（连同它的所有材质）闭合时，透射材质会让光线折射进网格所围的实体；闭合网格不看双面标志，因为 Blender 导出的玻璃都是双面的。带有边界的网格（例如单张薄片）上的双面玻璃按薄壁处理：它没有内部，因此光线每次穿过时都按进入玻璃弯折，而不会再折射出来。`KHR_materials_volume` 或 `volume` 块中厚度为 0 的双面材质（`lightbake.Material.ThinWalled`）即使网格闭合也按薄壁处理。在实心体内，光线按该体积的衰减距离与衰减颜色随行进距离被吸收，所有设备上都一样；薄壁不吸收。
- **透射阴影与焦散**：`CameraRenderOptions.TransmissiveShadows` 沿直接光阴影光线累加穿过透射表面的 RGB 透射率——包括精确电介质菲涅尔 `1 − F(cos θ, ior)`、基础色与透射贴图着色以及可选的 Beer-Lambert 体积吸收（`Material.AttenuationDistance`、`Material.AttenuationColor`）——而不再把玻璃当作不透明遮挡体。`CameraRenderOptions.Caustics`（`*CausticsOptions{Photons, GatherRadius, MaxBounces}`）启用由 `Seed` 播撒的确定性焦散光子映射（对任意 `Workers` 逐字节一致），从点光源、聚光灯和方向光追踪经由镜面透射或反射目标落在漫反射接收面上的 L-S+-D 路径，并用守恒通量的 Epanechnikov 核聚集；两者同时启用时，被焦散折射表面遮挡的点光源/聚光灯/方向光仅由焦散光子图传输，不再叠加直线阴影透射，避免重复计算透射能量。设置了 `radius` 的光源不进入焦散光子图：与面光源一样，它的焦散来自到达它的追踪路径。启用 `TransmissiveShadows` 时，设置了 `radius` 的光源、面光源和自发光表面的光沿直线穿过玻璃，照亮其后方。
- **路径引导**：`CameraRenderOptions.PathGuiding`（`*PathGuidingOptions{Probability, TrainingSamples}`）降低间接光只从一小部分方向到达的场景的噪点，例如只靠门缝透光的房间。渲染前先为每个像素追踪 `TrainingSamples` 个采样（默认是 `Samples` 的四分之一），学习场景各区域从各方向接收多少光，这些采样不计入图像；之后光线从漫反射或粗糙表面反弹时，以最高为 `Probability`（默认 0.5）的概率沿学到的分布取方向，训练发现引导不能降噪的区域会减少或不用。均值与不使用引导时相同，只是对过亮间接光的钳制所削去的部分会有所不同。在光源采样本来就能找到光的地方它只会增加耗时，因此开阔、直接照亮的场景不必启用。它不能与 `DirectOnly` 同用；设置了 `Hardware` 或 `GPUDevice` 时训练仍在 CPU 上进行。
- **随机游走次表面散射**：`CameraRenderOptions.RandomWalkSubsurface`（`*RandomWalkSubsurfaceOptions{MaxSteps, Anisotropy}`）在闭合实体网格（`!DoubleSided` 且 `Subsurface.Amount > 0`）内部启用可选的体积随机游走次表面散射，为 nil 时保持默认的表面环绕波瓣逐字节不变。各通道平均自由程取自 `Material.SubsurfaceRadius` 或 `Subsurface.Radius × Subsurface.Color`（均受 `ThicknessTexture` 缩放），目标漫反射率（`BaseColor`）按 van de Hulst 反演与各向异性相似关系映射为 Henyey-Greenstein 单次散射反照率（各向异性 `g` 取自 `Material.SubsurfaceAnisotropy` 或 `RandomWalkSubsurfaceOptions.Anisotropy`），自由程采样采用平衡启发式通道多重重要性采样、俄罗斯轮盘赌与同网格边界相交，出射边界处以确定性逐采样随机数评估直接光与焦散（对任意 `Workers` 逐字节一致）。
- **圆角与遮蔽着色**：材质的 [`bevel`](resources.md) 块（`lightbake.Material.BevelRadius`）在对象的边缘附近把着色法线变圆，对短探测光线在半径内、跨该对象所有部件找到的法线求平均（地形的每个植被实例各自算一个对象）；`ambientOcclusion` 块（`AORadius`、`AOStrength`、`AOColor`）按余弦加权光线被附近几何体挡住的比例，把基础色混向一种颜色。两者作用于路径着色的每个击中点和焦散光子，可与所有选项搭配，在 GPU 与 CPU 上一致，并让其作用范围之外的表面逐位不变。不受光照的表面忽略它们，烘焙和光栅化器也忽略；穿过玻璃的直线阴影光线会带上着色，但与法线贴图一样不受圆角影响。
- **确定性**：每个采样的随机数生成器由 `(Seed, x, y, sample)` 决定，图像按固定图块划分，焦散光子发射分块也由 `Seed` 确定性索引，因此任意 `Workers` 取值、同一 `Seed` 的每次运行输出的字节都相同，换一个 `Seed` 只改变噪点。
- **置换**：材质带有 [`displacement`](resources.md#3d-材质贴图与模式) 贴图或 glTF `KHR_materials_displacement` 的网格，会在追踪开始前细分并置换，因此无论走 CPU 还是 GPU 路径，轮廓、自阴影、反射和着色法线都跟随起伏。`CameraRenderOptions.Displacement`（`*DisplacementOptions`）设定最长边：`PixelEdge` 以像素计（默认 1），按表面正对摄像机时度量，在视野外最多放宽到 `OffscreenScale` 倍（默认 4）；`EdgeLength` 则在各处都使用同一个世界空间长度。`SubdivisionLevels` 会先用 Loop 细分平滑控制网格。`MaxTriangles`（默认 2,097,152）限制整次渲染细分出的三角形总数，不够用时优先细分最长的边。`CameraImage.Displacement` 报告三角形数、剩余的最长边，以及细分是否因预算而提前停止。贴花落在置换后的表面上，毛发则从未置换的表面长出；`heightMap` 视差不参与追踪。
- **毛发纤维**：`CameraRenderOptions.Hair`（`*HairOptions`）把毛发作为纤维追踪，不再使用光栅化器的条带，因此毛发在逆光下会透光发亮，呈现一道主高光和一道带颜色的次高光，并且相互遮挡。`Shape` 可选 `HairRound`（沿发丝平滑曲线的圆管）或 `HairRibbon`（朝向每条光线的扁平条带）。纤维按 Chiang 等人 2016 年的模型散射光线，Cycles 的 Principled Hair 使用的也是它。颜色取自毛发的 `rootColor` 和 `tipColor`；设置了色素 `Melanin`（约 0.3 为金发，1.3 为棕发，8 为黑发）或 `Pheomelanin` 中任意一个时，改由色素决定。`Roughness` 和 `AzimuthalRoughness`（默认 0.3）、`IOR`（1.55）以及 `CuticleTilt`（默认 2 度，以弧度给出）决定高光的形状。浅色毛发的颜色大多来自发丝之间的多次散射，因此应把 `Bounces` 调到远高于默认值 3。此时含有毛发的场景即使设置了 GPU 选项也在 CPU 上渲染，与 `Passes` 或 `LightGroups` 同用会报错（它们不记录纤维），毛发是阴影捕捉器时也会报错，毛发也不接收焦散。纤维与条带一样遵循毛发的 `rayVisibility` 和 `holdout`。
- **体积**：`CameraRenderOptions.Volumes`（`*VolumeOptions`）让光线穿过[雾体积](#局部雾体积)和[烟雾域](#烟雾与火焰域)，不设置时两者不参与渲染。它们会减弱身后的光，在表面和自身上投下阴影，最多散射光线 `Bounces` 次（默认 8，与表面反弹次数分开计算；浓密的白云需要更多），并且会发光。渲染前用 `Built.SeekTime` 把烟雾推进到所需时刻。体积的密度是每世界单位的消光系数，颜色是每次散射保留的光。散射与表面一样遵守能量守恒，因此散射一次的阳光比光栅化器暗 4π 倍，后者的相函数对各向同性的雾取 1。火焰和发光的雾通过反弹光线照亮表面，需要 `CameraRenderOptions.Bounces`，在 `DirectOnly` 下没有这部分光。体积会减弱焦散光子，但不散射它们；点光、聚光和方向光只有在启用 `TransmissiveShadows` 时才能透过玻璃照到体积。此时含有体积的场景即使设置了 GPU 选项也在 CPU 上渲染；`Passes` 和 `LightGroups` 不记录体积散射的光，与它同时使用会报错。环境雾不属于体积，见下一项。
- **环境雾**：`CameraRenderOptions.Fog` 像光栅化器那样绘制环境的距离雾和高度雾，按 `render3d.Fog.Factor` 把相机看到的每个表面混向雾的颜色。天空、标签、精灵和 `noFog` 材质不受影响，玻璃显示其后方物体的雾。雾不减弱光线、不投射阴影，也不出现在反射中。`Passes` 和 `LightGroups` 把雾的光计入环境。
- **遮蔽贴图**：遮蔽贴图与光栅化器一样压暗天空光和反弹光。`CameraRenderOptions.IgnoreOcclusionMaps` 不使用它们，因为追踪的路径会从几何体中得到同样的阴影，烘焙的贴图会把凹处压暗两次。
- **背面**：单面材质与光栅化器一样剔除背面。`CameraRenderOptions.IgnoreCulling`（烘焙用 `Options.IgnoreCulling`）改为从两面追踪它们，与 Cycles 对待 Blender 的背面剔除一致；此时自发光材质向两侧发光。再加上 `CameraRenderOptions.CullCamera`，相机本身仍看不到背面，画面与光栅化器所画的一致，而毛发壳层这类敞开的多层表面会互相遮光。玻璃和随机游走次表面散射仍把网格当作封闭实体。
- **不支持**：`anisotropy`、`rim`、`backlight`、场景文档中的透射体积吸收属性、环境的 LUT、粒子发射器和降噪。
- **独立 BVH、批量 GPU 光线查询与 `gpu.RayQuery` 烘焙**：`lightbake.NewBVH(positions, indices)` 直接为纯双面三角形构建同一个分桶 SAH BVH（跳过退化三角形同时在 `Hit.TriIdx` 中保留输入三角形索引），`(*BVH).TraceBatch(hw, rays, tMin, tMax, anyHit, out)` 复用同一套线索化 GPU 遍历执行批量最近击中或任意击中查询（未击中记为 `Hit{TriIdx: -1}`，并在设备纹理与存储缓冲区上限内自动分块），`hw` 为 nil 时回退到结果一致的 CPU 遍历。在 `Options.GPUDevice` / `Options.Hardware`（或 `CameraRenderOptions.GPUDevice` / `HardwareRayQuery`）上提供支持 `RayQuery` 与计算着色器的设备时，`Bake`、`BakeLightProbeGrid`、`BakeTetrahedralProbes` 与 `RenderCamera` 会自动改用原生 `gpu.RayQuery`（`BLAS`/`TLAS` 与 WGSL `enable wgpu_ray_query;` 计算着色器，支持带 UV 变换与采样器的漫反射/自发光贴图、顶点颜色、三平面投影、`AlphaMask` 镂空、聚光灯投影 cookie，以及设置了有限 `radius` 的光源与收窄 `spread` 的面光源），设备不支持时透明回退到 CPU 路径（通过 `Stats.Device` 与 `Stats.FallbackReason` 报告实际使用的后端）；使用非特效 `AlphaBlend` 材质或点光源立方体投影 cookie 的烘焙仍使用 CPU。在 `RenderCamera` 中，着色器会追踪完整路径而无需逐反弹回传主机：它支持 PBR 材质的全部属性与贴图（法线贴图、清漆、绒光、各向异性、镜面反射、薄膜、带吸收的透射、漫射式次表面散射）、alpha 混合与镂空、景深、自适应采样、Sobol 采样器、环境采样及其入口、光照钳制、光泽过滤、光照遮罩，以及对某些光线类型隐藏的物体。雾、体积、毛发、运动模糊、全景摄像机、像素滤波器、通道与光源组、涉及超过 31 种图层的光照与阴影链接、按类型限制的反弹次数与焦散开关、路径引导、焦散、透射阴影、色散、随机游走次表面散射、着色器图、地形、贴花、倒角与特效混合材质、抠像物体与阴影捕捉物体，以及点光源 cookie 仍需要 CPU，`CameraImage.FallbackReason` 会给出最先遇到的一项，`CameraImage.Fallback` 还会给出需要它的场景对象。在 CPU 上渲染时，`CameraRenderOptions.OnHost` 会在第一条光线之前收到原因，之后约每秒收到一次完成进度。这样的场景会把光线逐反弹交给设备、在 CPU 上着色；设置 `CameraRenderOptions.HardwareWholePaths` 后则完全留在 CPU 上，除非场景的光线追踪远比着色慢，否则这样更快。`BakeTetrahedralProbes` 会检测单面墙体背面命中率、在 `MaxVirtualOffset` 范围内自动应用虚拟偏移将探针移出墙体、记录避墙法线与逐探针 `Validity` 权重，并返回 Delaunay `*render3d.TetrahedralProbeVolume`。

## 点光源与聚光灯阴影（`SpotShadowMap`、`SpotShadowAtlas`、`PointShadowMap`）

`SpotShadowMap` 为 `LightRig` 的第一盏聚光灯（`rig.Spot[0]`）生成阴影，`SpotShadowAtlas` 通过 2×2 深度图集同时为最多 `MaxShadowedSpotLights`（4）盏聚光灯生成阴影（既支持 `LightRig.Spot` 搭配 `LightRig.SpotShadowTiles`，也支持集群本地光源列表中的 `ClusterLight.ShadowTile`），`PointShadowMap` 为第一盏点光源（`rig.Point[0]`）生成阴影。它们根据光照组自身的 `SpotLight` 与 `PointLight` 渲染纯深度 `FormatDepth32Float` 阴影贴图，带阴影的 PBR 管线再把每盏带阴影光源的贡献乘以其阴影可见度，因此带阴影的光源与 `LitPBRWGSL` 中同一光源的着色完全一致（Cook-Torrance GGX、能量守恒的 Lambert、`PointLightAttenuation`、glTF 锥角衰减）。所有功能在每个 NSGo 后端上都能运行，包括 WebGL 2 / OpenGL ES 3.0 配置（`nsgotest.NoGPUCompute`）与软件渲染器：

```go
spot, err := render3d.NewSpotShadowMap(cx, dev, render3d.DefaultSpotShadowConfig())
litPipe, err := render3d.NewLitPBRSpotShadowPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBufs[0].Layout(), spot.Layout(), gpu.FormatDepth24Plus)

// 每帧在 OnFrame 中：
_ = spot.Update(dev, rig.Spot[0]) // 阴影作用的光源
if sp := spot.BeginShadowPass(dev, frame); sp != nil {
	spot.DrawCaster(sp, pillarMesh, pillarModel) // 通道已满时返回 false
	sp.End()
}

mp := frame.BeginRenderPass(gpu.RenderPassDesc{ /* 颜色 + 深度 */ })
mp.SetPipeline(litPipe)
mp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
mp.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
mp.SetBindGroup(render3d.LocalShadowGroup, spot.BindGroup())
for i, mesh := range meshes {
	mp.SetBindGroup(render3d.PBRDrawGroup, drawBufs[i].BindGroup()) // 每次绘制的模型矩阵与材质
	mesh.Draw(mp)
}
mp.End()
```

点光源则用 `rig.Point[0]` 更新，用 `NewLitPBRPointShadowPipeline` 绘制，并渲染各个立方体面：

```go
_ = point.Update(dev, rig.Point[0])
for face := range gpu.CubeFace(render3d.PointShadowFaceCount) {
	if fp := point.BeginFacePass(dev, frame, face); fp != nil {
		point.DrawCaster(fp, blockerMesh, blockerModel)
		fp.End()
	}
}
```

- **聚光灯投影**：从光源 `Position` 沿 `Direction` 看出的正方形 `[0, 1]` 深度透视投影，视场角为 `2 * OuterConeAngle`（`SpotShadowViewProj`）。远平面取光源的 `Range`；`Range` 为 0 的光源取 `SpotShadowConfig.Far`（默认 `DefaultLocalShadowFar`，即 50）；`Near` 默认为 0.1。锥角超过 `MaxSpotShadowConeAngle`（略小于 90°）时无法投影，`Update` 返回 `ErrInvalidLocalShadow`。
- **面光源瓦片**：`NewAreaShadowAtlasTile` 从 `AreaLight` 的中心沿 `Direction` 以两倍 `ShadowConeAngle` 的视场投影（`AreaShadowViewProj`，默认 `DefaultAreaShadowConeAngle`，即 60°），并记录矩形在近平面上的尺寸；`NewSpotShadowAtlasTile` 生成聚光灯瓦片，因此 `UpdateUniform` 可以用两者填充同一张图集。面光源瓦片使用只依赖比较采样的百分比渐近软阴影过滤，因此凡是能用聚光图集的地方都能运行：先在受光面深度以及它与光源之间的三个深度上搜索遮挡体，估计遮挡体离受光面有多远，再把 6×6 滤波核调整到矩形从该处投下的半影大小，每个采样都与受光面所在平面比较，并按阴影纹素抖动采样网格。从矩形中心渲染的单张深度图无法区分受光面看到的是光源的哪一部分，因此背向中心的表面和宽度远小于光源的细长遮挡体与路径追踪结果差异最大。
- **聚光灯图集（`SpotShadowAtlas`）**：把最多 `MaxShadowedSpotLights`（4）个透视聚光瓦片打包进一张 `(2 * Resolution) × (2 * Resolution)` 的 2D `FormatDepth32Float` 图集（`SpotShadowConfig.AtlasSize()`）。调用 `atlas.Update(dev, spots)`（或用 `UpdateUniform` 覆盖每个瓦片各自的偏移），在 `atlas.BeginTilePass(dev, target, tile)` 与 `pass.End()` 之间按瓦片绘制投射体（第 0 瓦片以 `LoadClear` 清空整个图集，第 1..3 瓦片以 `LoadLoad` 保留先前瓦片，并由视口与裁剪矩形严格限定），再用 `NewLitPBRSpotShadowAtlasPipeline`（`LitPBRPipelineOptions.SpotShadowAtlasLayout`）或 `SpotShadowAtlasWGSL` / `SpotShadowAtlasWGSLForGroup` 绘制。`sample_spot_shadow_tile` 与 `sample_spot_shadow_atlas` 仅使用 `textureSampleCompareLevel` 并按瓦片钳制 UV（`0.51 / tileRes`）。`LightRig.SpotShadowTiles` 可显式把每个 `rig.Spot[i]` 映射到 `0..3` 号瓦片或 `-1`（为 nil 时默认槽位 `0..3` 对应瓦片 `0..3`），`ClusterLight.ShadowTile`（默认 `-1`）则让 `ClusteredLightSystem` 中集群路径与 uniform 回退路径里投射阴影的聚光灯与面光源也能通过 `shade_pbr_clustered_layered_spots` 采样图集瓦片。
- **点光源图集（`PointShadowMap`、`PointShadowAtlas`）**：`PointShadowMap` 把单盏点光源的 6 个 90° 立方体面打包进 `(3 * FaceResolution) × (2 * FaceResolution)` 2D 深度图集；`PointShadowAtlas` 将其推广到最多 `MaxShadowedPointLights`（4）盏同时投射阴影的点光源，共用同一张 2D 深度纹理（1 盏 → `3×2`、2 盏 → `6×2`、3..4 盏 → `6×4`，由 `PointShadowConfig.PointAtlasSize()` 计算，不增加任何纹理绑定）。调用 `atlas.Update(dev, points)`（或 `UpdateUniform`），在 `atlas.BeginTileFacePass(dev, target, tile, face)` 与 `pass.End()` 之间按 `(tile, face)` 绘制投射体（第 0 瓦片第 0 面清零图集，其余通道 `LoadLoad`），并通过 `PointShadowAtlasWGSL` / `NewLitPBRPointShadowAtlasPipeline` 采样（支持 `LightRig.PointShadowTiles` 及集群点光源 `ClusterLight.ShadowTile`）。
- **投射体**：`DrawCaster` 把每个投射体的 `(lightViewProj, model)` 写入各自的 256 字节动态偏移槽位，因此一个通道可以绘制多个投射体。`MaxCasters`（默认 256，最大 `MaxLocalShadowCasters`）对单聚光灯按通道计算，对聚光灯图集按瓦片计算，对点光源图集按每个 `(tile, face)` 计算；各瓦片与各面互不干扰，通道满或未调用 `Update` 时返回 false。
- **软阴影滤波、VSM 与彩色透射阴影（#4270）**：
  - `ShadowFilter`（`DirectionalShadowConfig.PCFKernel`、`CSMConfig.Filter`）与 `LocalShadowFilter`（`SpotShadowConfig.Filter`、`PointShadowConfig.Filter`）支持 `Hard`、`PCF3x3`、`PCFSoft`（16 采样旋转 Vogel 盘 + 交错梯度噪声，消除宽 `Softness` 下的 9 点阶梯条带）、`PCSS`（由 `DirectionalLight.Angle` 或局部光源 `LightRadius` 驱动的接触硬化半影）以及 `VSM`。
  - `VSMShadowMap`（`NewVSMShadowMap`、`VSMShadowWGSL`、`NewLitPBRVSMShadowPipeline`）把深度矩 `(z, z²)` 写入跨平台 `FormatRGBA16Float` 目标，经 `RecordBlur(dev, target)` 做可分离 9 点高斯模糊，并采用可配置 `MinVariance` 与 `LightBleedReduction` 的 Chebyshev 上界求值（CPU 参考 `EvaluateVSMShadow`）。
  - `TransmissiveShadowMap`（`NewTransmissiveShadowMap`、`TransmissiveShadowWGSL`、`TransmissiveShadowWGSLAt`）为透射材质（`Transmission > 0`）和彩色透明投射体提供可选的 RGB 透射率 + 最小深度通道（`FormatRGBA16Float`、RGB 相乘混合 + Alpha `BlendMin` 深度、`textureLoad` 零额外采样器），启用 `sceneformat.ShadowSettings.Colored` 或 `scenemodel.RendererOptions.ColoredShadows` 后直接光乘以 `vec3<f32>` 透射率，关闭时零额外开销。
- **第 3 绑定组**：`LocalShadowGroup` 即 `ShadowGroup`（3），方向光阴影、VSM、雾、IBL 与蒙皮也使用该组，因此一条带光照的 PBR 管线只能选用其中之一（`LitPBRPipelineOptions.SpotShadowLayout`、`SpotShadowAtlasLayout`、`PointShadowLayout`、`PointShadowAtlasLayout` 或 `VSMShadowLayout`）。需要同时使用多种阴影或第 3 组另有用途的自定义着色器，可用 `*WGSLForGroup` 放置绑定，并用 `LightWGSL` 中的 `shade_pbr_layered_shadows_ao` / `shade_pbr_visibility_spots` 缩放各光源。
- **设备丢失与 CPU 参考实现**：设置 `Retained: true` 后，深度/矩/透射率目标、采样器、缓冲、绑定组与管线会在设备丢失后恢复。`EvaluateSpotShadow`、`EvaluateSpotShadowTile`、`EvaluateSpotShadowAtlas`、`EvaluatePointShadow`、`EvaluatePointShadowTile`、`EvaluatePointShadowAtlas`、`EvaluateVSMShadow`、`EvaluateTransmissiveShadow` 与 `PointShadowSelectFace` 与 WGSL 一一对应，`ShadePointVisibility` / `ShadePointLayered`（搭配 `LightVisibility.PointTiles`、`SpotTiles`、`Directional0Tint`）与 `ShadeClusteredPointVisibility` 可复现带光照像素。

## 级联阴影贴图（`CascadedShadowMap`、`CSMConfig`）

`CascadedShadowMap` 用最多四级级联（`MaxCascades`）为 `LightRig` 的第一盏方向光（`rig.Directional[0]`）投射阴影，使阴影在相机附近保持清晰，同时覆盖到地平线。它是 `DirectionalShadowMap` 面向大场景的替代方案：受光 PBR 管线与 `LitPBRWGSL` 完全一样地着色整个光照组，只把这一盏灯乘以级联阴影，其他光源、环境光与自发光不受阴影影响。全部功能在每个 NSGo 后端上运行，包括 WebGL 2 / OpenGL ES 3.0 配置（`nsgotest.NoGPUCompute`）与软件渲染器：

```go
cfg := render3d.DefaultCSMConfig() // 4 级级联、每级 1024 texel、3x3 PCF、texel 对齐
cfg.MaxShadowDistance = 80
cfg.Retained = true
csm, err := render3d.NewCascadedShadowMap(cx, dev, cfg)
litPipe, err := render3d.NewLitPBRCSMPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), drawBufs[0].Layout(), csm.Layout(), gpu.FormatDepth24Plus)

// 每帧在 OnFrame(frame *gpu.Frame) 中：
shadowFrame := render3d.FitCascadesFromCamera(cam, rig.Directional[0].Direction, csm.Config()) // 级联所遮挡的那盏灯
_ = csm.Update(dev, shadowFrame)
for i := range csm.CascadeCount() {
	if pass := csm.BeginCascadePass(frame, i); pass != nil {
		for j, mesh := range casterMeshes {
			csm.DrawCaster(pass, mesh, casterModels[j]) // 占满 MaxCasters 个不同模型矩阵后返回 false
		}
		pass.End()
	}
}

mp := frame.BeginRenderPass(gpu.RenderPassDesc{ /* 颜色 + 深度 */ })
mp.SetPipeline(litPipe)
mp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
mp.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
mp.SetBindGroup(render3d.CSMGroup, csm.BindGroup())
for i, mesh := range meshes {
	mp.SetBindGroup(render3d.PBRDrawGroup, drawBufs[i].BindGroup())
	mesh.Draw(mp)
}
mp.End()
```

- **分割（`ComputeCSMSplits`）**：用实用分割方案划分 `[near, min(far, MaxShadowDistance)]`，以 `SplitLambda`（默认 0.75）混合对数分割与均匀分割。
- **拟合（`FitCascades`、`FitCascadesFromCamera`）**：每级级联在相机视锥中所占的一段按投影自身的近、远平面截取，因此透视与正交相机都适用。`FitCascadesFromCamera` 使用 `Camera.ProjMatrix` 所用的近、远平面；正交相机的近平面位于相机处或其后方时，阴影从视深 0.1 开始。开启 `TexelSnap`（默认）时，每级级联按包围球确定大小并对齐到整 texel，相机移动或转动时阴影边缘不会闪烁。`CasterPadding` 把每级级联的近平面向光源方向拉远，使视野外的投射体仍能把阴影投进视野。拟合与 `CSMFrame.EncodeUniforms` 都不分配内存。
- **单张 2D 深度图集**：各级级联是同一张 `FormatDepth32Float` 纹理中的图块（1 级为 1x1、2 级为 2x1、3 或 4 级为 2x2），因此不需要深度纹理数组。如果某帧拟合时使用的级联数、分辨率或滤波方式与图集不同，`Update` 会以 `ErrInvalidCSM` 拒绝它，因为其图块、texel 大小与滤波方式无法与图集及其采样器对应。`Update` 之后的第一次 `BeginCascadePass` 无论绘制哪一级都会清空整张图集；每次 `Update` 之后请渲染全部级联，顺序不限。
- **投射体**：`DrawCaster` 每帧把每个不同的模型矩阵写入各自的 256 字节动态偏移槽位，并在其他级联中复用，因此 `MaxCasters`（默认 256）统计的是两次 `Update` 之间不同模型矩阵的数量，而不是绘制次数。槽位用尽时它不绘制并返回 false。`DrawCasterGroup` 则使用调用方自有的变换。
- **滤波与混合**：`ShadowFilterHard`（一次最近点比较采样）或 `ShadowFilterPCF3x3`（九次线性采样，限制在该级图块内），与单张方向光阴影贴图使用同一个 `ShadowFilter`。`PCFSpacing` 设定九个采样点之间的距离（单位为纹素，0 表示 1，即相邻纹素），因此边缘会在约 `2 * PCFSpacing + 1` 个纹素内过渡；它必须是有限的非负数，可以逐帧改变，超过约 2 时采样点可能显出阶梯。`CascadeBlendRange` 在每级级联的这一比例范围内向下一级交叉淡入，并让最后一级朝 `MaxShadowDistance` 淡出；`DebugCascades` 按级联给表面着色（红、绿、蓝、黄）。
- **绑定组 3**：`CSMGroup` 就是 `ShadowGroup`（3），因此受光 PBR 管线只能在级联阴影贴图与方向光、聚光灯或点光源阴影、雾、IBL、蒙皮中取其一（`LitPBRPipelineOptions.CSMLayout`）。自定义着色器在前面拼接 `CameraWGSL` 与 `CSMWGSL`（绑定组 3 已有他用时用 `CSMWGSLForGroup(n)`，或用 `CSMWGSLAt(group, baseBinding)` 将 CSM 与材质纹理打包进同一绑定组以满足 WebGPU 的 4 绑定组上限），并把 `sample_csm_shadow(world_pos, world_normal)` 传给 `LightWGSL` 中的 `shade_pbr_shadowed`。
- **设备丢失与 CPU 参考实现**：设置 `Retained: true` 时，图集、采样器、缓冲区、绑定组与深度管线会在设备丢失后恢复。`EvaluateCSMShadow` 在通过 `ReadCSMDepthAtlas` / `ReadCSMDepthAtlasAsync` 读回的图集上复现 WGSL，`ShadePointShadowed` 以该可见度计算、再乘以 `CSMFrame.DebugTint`，即可复现受光像素；测试在两种配置下把它们与 GPU 结果以及黄金渲染图 `render3d/testdata/golden/csm_large_scene.png` 比较（`UPDATE_GOLDEN=1` 会重写它）。

## 3D 后处理（`PostStack3D`、`BloomPass`、`SSAOPass`、`DepthOfFieldPass`）

`PostStack3D` 通过离屏 3D 颜色+深度 `gpu.RenderTarget`（默认为 `FormatRGBA16Float` + `FormatDepth32Float`）组合屏幕空间环境光遮蔽（`SSAOPass`）、深度感知圆盘散景景深（`DepthOfFieldPass`）和 HDR 泛光（`BloomPass`），并将最终结果写入交换链或指定的目标纹理：

```go
stack, err := render3d.NewPostStack3D(cx, dev, render3d.PostStack3DOptions{
	Width:        uint32(w),
	Height:       uint32(h),
	OutputFormat: dev.SurfaceFormat(),
	Retained:     true,
	EnableSSAO:   true,
	SSAO:         render3d.SSAOConfigFromCamera(cam),
	EnableDoF:    true,
	DoF:          render3d.DepthOfFieldConfigFromCamera(cam, 5.0, 2.0, 5.0),
	EnableBloom:  true,
	Bloom:        render3d.DefaultBloomConfig(),
})

// 在 OnFrame 中：
pass := stack.BeginScenePass(frame, core.RGB(0x0c1018))
// ... 将 3D 网格绘制到 stack.SceneTarget() ...
pass.End()
_ = stack.ApplyScene(frame.Device(), frame, nil) // SSAO -> 景深 -> Bloom -> 交换链
frame.Submit()

// 视图尺寸变化（或相机缩放）时，刷新 SSAO 与景深所依赖的投影：
_ = stack.Resize(dev, uint32(w), uint32(h))
cam.SetViewport(float32(w), float32(h))
_ = stack.SetCamera(cam)
```

- **可组合管线与独立通道**：`PostStack3D` 按固定顺序执行已启用的阶段——**SSAO → SSR → 景深 → Bloom → Anime**——中间结果在乒乓离屏渲染目标之间流转，最后一个阶段直接以 `OutputFormat` 输出（全部关闭时执行干净直通复制）。`SetSSAO`、`SetSSR`、`SetDepthOfField`、`SetBloom` 与 `SetAnime`（`SetAnimeGBuffer`）用于开关单个阶段；传入零值配置时保留当前设置，因此 `stack.SetSSAO(false, render3d.SSAOConfig{})` 只会关闭 SSAO。每个通道（`SSAOPass`、`SSRPass`、`DepthOfFieldPass`、`BloomPass`、`AnimePostPass`）也可独立创建，并通过 `RenderPassRecorder`（`*gpu.Frame` 与 `*gpu.Encoder` 均已实现）作用于调用方自建的 `gpu.Texture` 颜色与深度附件。
- **格式与输出目标**：`ColorFormat`（场景与中间渲染目标）可取 `FormatRGBA16Float`（默认）、`FormatRGBA8Unorm`、`FormatRGBA8UnormSRGB`、`FormatBGRA8Unorm` 或 `FormatBGRA8UnormSRGB`，即可过滤采样的四通道格式，因为景深把弥散圆存放在 alpha 通道中。目标为 nil 时以 `OutputFormat` 写入交换链；目标纹理必须是 `ColorFormat` 或 `OutputFormat`，最后一个阶段使用为该格式构建的管线绘制。所有输入与目标纹理的尺寸都必须与通道或后处理栈一致，且目标不能同时是输入，否则 `Apply` 返回 `ErrInvalidPostProcess`。
- **相机投影**：`SSAOConfigFromCamera` 记录 `cam.ProjMatrix()`，`DepthOfFieldConfigFromCamera` 从该矩阵读取近、远裁剪面与投影类型，因此 `scene3d.Projection` 为零值字段填入的默认值（以及位于相机处或其后方的正交近裁剪面）都与深度缓冲一致。两者只在创建配置时记录一次；投影变化时请调用 `PostStack3D.SetCamera`（独立通道则调用 `SetConfig`）。`ProjMatrix` 为零时，SSAO 回退为按通道宽高比、使用配置中 `Near` 与 `Far` 的 60° 透视投影。
- **SSAO（`SSAOConfig`、`SSAOPass`）**：从 3D 深度缓冲重建视空间位置与保边法线，使用带 4×4 分层切线旋转的确定性 4–16 采样半球核计算遮蔽，支持可选的深度感知双边模糊（`BlurRadius`、`DepthThreshold`），并将环境光遮蔽乘入场景颜色（可通过 `AOTexture` 获取 AO 纹理）。设置 `HalfRes: true` 可在半分辨率下计算原始 AO 与双边模糊（在高 DPI 目标上降低 4× 像素开销），并在合成阶段通过 2×2 深度感知双边上采样消除深度跳变处的暗晕渗色；通过 `SetConfig` 修改 `HalfRes` 会在下一次 `Resize`、`ComputeAO` 或 `Apply` 时生效。
- **GTAO（`GTAOConfig`、`GTAOPass`）**（#4284）：实现法线感知的地面真值环境光遮蔽（按可配置 `SliceCount` 与 `StepsPerSlice` 执行余弦加权地平线角积分，支持可选视空间法线纹理以消除深度差分分面伪影，并在缺省时自动从深度重建法线）。支持正向深度及有限/无限远 `ReversedZ`（`Far = +Inf`）、Jimenez `MultiBounce` 彩色多次反弹近似、深度/法线联合双边降噪与半分辨率上采样（`HalfRes: true`），并可直接作为 `PostPass` 接入 `PostComposer`。
- **景深（`DepthOfFieldConfig`、`DepthOfFieldPass`）**：支持透视与正交 `[0, 1]` 深度线性化，围绕 `FocusDistance` ± `FocusRange` 计算带符号弥散圆（CoC），并通过 18 采样双环圆盘散景模糊平滑虚化近景与远景，同时阻止背景模糊色溢入清晰的焦内轮廓。`LensBlur` 为正时改用薄透镜取代线性过渡：模糊半径为目标高度的 `LensBlur * |d - FocusDistance| / d`，在焦点之后趋近 `LensBlur`，在焦点之前近于 `FocusDistance` 一半处封顶为 `LensBlur`；此时 `FocusRange` 与 `MaxBlurRadius` 不再使用，`lightbake` 也把采样光圈校准到无穷远处的同一半径。
- **泛光（`BloomConfig`、`BloomPass`）**：用二次软拐点阈值曲线（`Threshold`、`SoftKnee`）提取 LDR 或 HDR（`> 1.0`）高亮像素，支持 `BloomModeGaussian`（`BlurPasses` 轮可分离 9 采样高斯横纵模糊，可配合 `HalfRes` 启用半分辨率）或 `BloomModePyramid`（`DefaultPyramidBloomConfig`：跨 `MipLevels` 层 1/2..1/32+ 的 13 采样 Jimenez 渐进下采样，首层可选 `KarisAverage` 抑制 HDR 闪烁亮点，随后经 `FilterRadius` 3×3 帐篷滤波上采样），支持通过 `MaskTexture` / `SetMaskTexture` / `ApplyWithMask` 接入可选选择性泛光遮罩，再以 `Intensity` 加法混合回场景。
- **跨后端兼容性、生命周期与参考渲染**：所有通道均使用纯片元可移植 WGSL、显式 `textureSampleLevel` 以及代数/预计算权重（不依赖计算着色器，也不使用 `exp`/`log2` 指令），同时兼容完整能力与 `nsgotest.NoGPUCompute`（WebGL 2 / OpenGL ES 3.0）配置，并支持 `Resize(dev, w, h)` 与 `Retained` 设备丢失恢复。黄金参考图（`render3d/testdata/golden/post3d_bloom.png`、`post3d_ssao.png`、`post3d_dof.png` 与 `post3d_combined.png`）用于验证各个独立通道与组合栈；设置 `UPDATE_GOLDEN=1` 可重写参考图。

## 集群前向光照（`ClusteredLightSystem`、`ClusterGrid`）

`LightRig` 最多着色 16 个点光源和 8 个聚光灯。对于有数百个局部光源的场景，`ClusteredLightSystem` 在 `LightGroup` 上取代 `GPULightBuffer`：它在绑定 0 上传同一个 `LightRig`（环境光、方向光以及 rig 自身的点光源和聚光灯），并把任意数量的额外局部光源（`ClusterLight`）分配到由屏幕图块 × 对数深度切片组成的三维网格中（默认 `16 × 9 × 24`，最多 `512` 个可见光源、每个集群 `64` 个）。每个片元只着色自己所在集群的光源，使用与 `shade_pbr` 相同的 Cook-Torrance BRDF 和 glTF `KHR_lights_punctual` 衰减，因此集群光源与 rig 光源的效果完全一致。由于集群分配在 CPU 上完成，该路径只需要片元存储缓冲区（`Features.StorageBuffers` 与 `Limits.MaxStorageBufferBindingSize`），不依赖计算着色器，因此 Apple Metal 设备可以直接运行完整的集群路径。在不支持存储缓冲区的目标上（WebGL 2、OpenGL ES 3.0、Linux `GtkGLArea`，以及使用 `nsgotest.NoGPUCompute` 的无头测试），它回退为单个 uniform 缓冲区，存放 `FallbackMaxLights`（默认 `16`）个最重要的可见光源：

```go
sys, err := render3d.NewClusteredLightSystem(cx, dev, render3d.DefaultClusterConfig())
pipe, err := render3d.NewClusteredLitPBRPipeline(cx, dev, camBuf.Layout(), sys, drawBuf.Layout(), gpu.FormatDepth24Plus)

// 场景光源只需转换一次；Range 为 0（无界）时会推导出截止范围。
local := make([]render3d.ClusterLight, 0, len(lamps))
for _, l := range lamps {
	cl, err := render3d.ClusterLightFromPoint(l)
	if err != nil {
		return err
	}
	local = append(local, cl)
}

// 每帧录制绘制命令之前：
camBuf.WriteCamera(cam)
stats, err := sys.UpdateCamera(frame.Device(), cam, viewW, viewH, rig, local)

pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
sys.Bind(pass)
pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
mesh.Draw(pass)
```

- **光源**：`ClusterLight` 是点光源（`ClusterLightPoint`）、聚光灯（`ClusterLightSpot`）或面光源（`ClusterLightArea`：矩形、圆盘、灯管或球体，支持 `TwoSided` 双面发光）记录，其 `Range` 必须为正，因为集群划分需要包围球。`ClusterLightFromPoint`、`ClusterLightFromSpot` 和 `ClusterLightFromArea` 转换 `PointLight`、`SpotLight` 或 `AreaLight`（也可用 `NewPointClusterLight`、`NewSpotClusterLight`、`NewAreaClusterLight` 直接构造）；`Range == 0` 时，推导出 `Intensity * max(Color) / d^2` 降到 `ClusterRangeCutoff`（1/256）的距离。对于未通过 `Validate` 的光源（包括 `Range == 0`），`Update` 返回包装 `ErrInvalidClusterLight` 的错误；对于格式错误的 rig 返回包装 `ErrInvalidLight` 的错误，而不是丢弃它。`EvaluateLightAttenuation` 对点光源和聚光灯复用 `PointLightAttenuation` 和 `SpotConeAttenuation`。
- **面光源（`AreaLight`、`ClusterLightArea`）**：支持四种实时形状（`AreaShapeRect`、`AreaShapeDisk`、`AreaShapeTube`、`AreaShapeSphere`）、平面发射体的 `TwoSided` 双面发光以及带纹理投影的 `Projector`（`ClusterLight.Projector` / `LightDoc.Projector`）。`Intensity` 与 `PointLight` 保持一致的总光量约定，均匀分布在 `Shape.Area(Width, Height)` 上。矩形与圆盘通过内嵌在既有 `ClusterParams` / `FallbackLightUniform` 缓冲区中的 16×16 查找表计算 Heitz 等人的线性变换余弦（LTC）镜面反射（零额外纹理绑定；`AreaShapeRect` 使用地平线裁剪多边形积分，`AreaShapeDisk` 使用精确的 3×3 对偶锥解析椭圆盘积分）；灯管（沿 `Right` 长度 `Width`、直径 `Height`）与球体（直径 `Width`）使用解析漫反射积分配合 Karis 代表点及粗糙度能量归一化。设置 `Projector` 时在投影局部 `(u, v)` 上按粗糙度与距离选择 mip 级别采样带多级 mipmap 的 cookie 图集，未设置投影的面光源保持快速路径。阴影来自聚光阴影图集（见[点光源与聚光灯阴影](#点光源与聚光灯阴影spotshadowmapspotshadowatlaspointshadowmap)），光照贴图烘焙由 `lightbake` 完成。
- **视口尺寸**：`viewW` 和 `viewH` 必须是该渲染通道实际渲染区域的尺寸，且区域从原点开始，因为着色器根据 `@builtin(position)` 计算片元所在的图块。使用 `DynamicResolutionTarget` 时，传入 `ScaledSize()`，而不是原生尺寸。
- **着色器**：`NewClusteredLitPBRPipeline` 编译 `ClusteredLitWGSL` 或 `ClusteredFallbackWGSL`（与 `sys.WGSL()` 一致的那个），即把 `LitPBRWGSL` 中的 `shade_pbr` 换成 `shade_pbr_clustered` 的模块，输出 sRGB。自定义着色器在前面拼接 `CameraWGSL` 和 `sys.BindingsWGSL()`（`ClusteredBindingsWGSL` 或 `ClusteredFallbackBindingsWGSL`，两者都已包含 `LightWGSL`），并调用 `shade_pbr_clustered(world_pos, normal, view_dir, base_color, metallic, roughness, frag_pos)`，它在两条路径上签名相同。
- **CPU 集群划分（`ClusterGrid`）**：视图空间的集群 AABB 按 `(proj, near, far)` 缓存，相机移动时复用。`AssignLights` 剔除视锥外的光源，计算紧凑的屏幕图块和深度切片范围，进行球体与 AABB 相交测试（聚光灯另加保守的圆锥与 AABB 剔除），并在稳态下零分配地打包 `Offsets` 和 `LightIndices`。超出 `MaxLights` 的光源，以及单个集群中超出 `MaxLightsPerCluster` 的光源，按输入顺序丢弃（`TruncatedLights`、`TruncatedClusters`），因此当场景可能超出任一上限时，请把重要光源放在前面。
- **回退选择**：`SelectFallbackLights` 先丢弃包围球在视锥外的光源，再按功率、范围和到相机的距离对其余光源排序。回退模式下，`CulledLights` 统计视锥外或没有功率的光源，`TruncatedLights` 统计因上限而未被选中的可见光源。
- **深度切片查找**：着色器在 uniform 切分深度表上做 6 步二分查找来确定片元的深度切片，而不使用 `log2` 和 `exp`，因为 NSGo v0.3.0 的软件 GPU 渲染器会把这些内置函数求值为零。
- **CPU 参考实现**：`ShadeClusteredPoint` 是 `ShadePoint` 加上所有集群光源，`ShadeClusteredGridPoint` 只使用片元所在集群的光源，与 GPU 完全一致。测试在完整能力和 `NoGPUCompute` 配置下将 GPU 像素与它们比对，包括一个 256 光源的场景。
- **上限**：`Validate` 将 `MaxLights` 限制在 `MaxClusterLights`（65,536）以内，要求 `MaxLightsPerCluster` 不超过 `MaxLights`，并将索引槽数（`TilesX * TilesY * SlicesZ * MaxLightsPerCluster`）限制在 `MaxClusterIndexEntries` 以内；当某个存储缓冲区超过设备的 `MaxStorageBufferBindingSize` 时，`NewClusteredLightSystem` 返回 `ErrInvalidClusterConfig`。
- **桌面 GPU 实测性能**：在 MacBook Pro（Apple M4 Pro，Metal 4，macOS arm64，`2560 × 1440` 可绘制表面，120 Hz 显示器）上实测 256 盏动态集群点光源（约 250 盏可见、约 475 个活跃集群）：集群存储缓冲路径持续稳定在 `120.0 fps`，CPU 集群分配与缓冲区上传耗时约 145 µs/帧。
- **生命周期**：设置 `ClusterConfig.Retained` 可在 GPU 设备丢失后恢复缓冲区；`ByteSize()` 报告 GPU 缓冲区字节数，供 `RenderStats` 和预算使用，`Close()` 立即释放资源。

## 权重图地形材质（`TerrainMaterial`、`GPUTerrainMaterial`）

为高度图地形（[world3d](world3d.md)）渲染最多 8 层由 1–2 张 RGBA 权重图（splat map）驱动的 PBR 材质，支持逐层 UV 平铺、基于高度图的锐利过渡、陡坡三平面投影（triplanar），以及与其他 `render3d` 材质一致的动态光照和阴影：

```go
gpuTerrain, err := render3d.NewGPUTerrainMaterial(cx, dev, render3d.TerrainMaterial{
	Layers:              layers, // 1..8 个 TerrainLayer（反照率、法线、金属度/粗糙度、高度图、UVScale、HeightBias）
	SplatMap0:           splatImg0,
	SplatMap1:           splatImg1, // <= 4 层时可省略
	HeightBlendContrast: 0.65,
	Triplanar:           render3d.DefaultTerrainTriplanar(),
}, render3d.TerrainMaterialUpload{Label: "alpine", Mipmaps: true, Retained: true})

pipe, err := render3d.NewTerrainMaterialPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), gpuTerrain.Layout(), render3d.TerrainPipelineOptions{
	DepthFormat:  gpu.FormatDepth24Plus,
	ShadowLayout: shadowMap.Layout(), // 或在 group 3 使用 CSMLayout / FogLayout
})

pass.SetPipeline(pipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
gpuTerrain.Bind(pass) // TerrainMaterialGroup（group 2）
pass.SetBindGroup(render3d.ShadowGroup, shadowMap.BindGroup())
terrainMesh.Draw(pass)
```

- **纹理数组布局**：`GPUTerrainMaterial` 将各层反照率（sRGB）、切线空间法线以及打包的高度/粗糙度/金属度贴图装入三张 `gpu.Dim2DArray` 纹理数组（`TerrainAlbedoArrayBinding`、`TerrainNormalArrayBinding`、`TerrainMRHeightArrayBinding`），连同两张 RGBA 权重图与两张可选宏观变化贴图（`TerrainMacroAlbedoBinding`、`TerrainMacroNormalBinding`）一起绑定在 `TerrainMaterialGroup`（group 2）。片元着色器仅占用 7 个纹理槽位（加阴影为 8 个），在 WebGL 2 / GLES 3 上均留有充裕余量，且 1–8 层共享单一管线布局。
- **随机去平铺与远距宏观混合**：设置 `TerrainLayer.StochasticAntiTiling`（及可选 `StochasticScale`）可开启基于六边形网格的 3 采样哈希旋转/偏移贴图采样，使用显式解析旋转梯度（`textureSampleGrad`）和切线空间法线逆旋转消除大面积重复网格感。配置 `TerrainMaterial.Macro`（`DefaultTerrainMacro()`）可在 `[StartDistance, EndDistance]` 距离区间内将各层 UV 平滑过渡到更粗粒度的 `MacroUVScale`（`EvaluateTerrainMacroFactor`），并支持叠加覆盖整块地形的 `VariationAlbedoImage` 与 `VariationNormalImage`。
- **光照、阴影、雾效与 HDR**：`NewTerrainMaterialPipeline` 按选项编译 `TerrainMaterialWGSL`、`TerrainMaterialShadowWGSL`（`ShadowLayout`）、`TerrainMaterialCSMWGSL`（`CSMLayout`）或 `TerrainMaterialFogWGSL`（`FogLayout`），并支持配合 `HDRTarget` / `ToneMapPass` 的 `LinearOutput` 变体。
- **动态更新与 CPU 参考**：调用 `UpdateUniforms` 可原地更新变换矩阵、高度混合对比度、三平面/宏观参数或各层因子与平铺比例而不重建纹理；调用 `UpdateSplatMaps` 可原地上传重新绘制的权重图；`EvaluateTerrainMaterial`（支持 `SampleMaterialTextures: true` 直接按层贴图、随机去平铺与宏观混合求值）提供与 WGSL 着色器一致的纯 Go CPU 参考求值器。
- **直接从 `*.terrain.yaml` 加载**：`TerrainMaterialFromDoc(fsys, doc)` 自动解码打包 RGBA `splatMaps` 或逐层灰度 `weightMap` PNG，解析可选的 `resource.Material` 材质资源、各层 `stochastic` / `macroUVScale` 配置、`macro` 宏观变化贴图及显式 PBR 覆盖项，并返回可直接交给 `NewGPUTerrainMaterial` 的已校验 `TerrainMaterial`；`MeshFromTerrainMesh` 可将 `world3d.TerrainMesh` 区块直接转换为 `render3d.Mesh`。

## 深度测试 GPU 公告板、Sprite3D、AnimatedSprite3D 与 Label3D

`BillboardBatch`、`GPUBillboardBatch` 与 `NewBillboardPipeline` 通过单次实例化绘制（slot 0 为 `BillboardQuadVertexLayout`，slot 1 为 `BillboardInstanceVertexLayout`）将朝向相机或固定平面的四边形接入 3D 深度缓冲。朝向计算（`BillboardViewPlane`、`BillboardViewPoint`、带 `Axis` 的 `BillboardAxial`、带 `Orientation` 的 `BillboardFixed`）、`Pivot`、`Rotation`、UV 翻转（`FlipH`、`FlipV`）以及固定屏幕尺寸（`FixedSize`）均在顶点着色器（`BillboardWGSL` 或 `BillboardLitWGSL`）中完成：

- **透明模式与队列分组**：`BillboardCutout`（低于 `AlphaCutoff` 丢弃）、`BillboardHash`（确定性屏幕空间哈希抖动丢弃）以及双阶段 `OpaquePrePass`（不透明核心写入深度 + 半透明边缘深度测试混合）写入深度并作为 `BlendAlphaMask` 进入 `Queue` 的不透明通道；`BillboardBlend` 进入 `BlendAlphaBlend` 透明通道，可用 `GPUBillboardBatch.UploadSorted` 按优先级与深度从后到前排序。
- **光照与深度控制**：在 `BillboardPipelineOptions` 中设置 `Shaded: true` 并在 group 2 绑定 `GPULightBuffer`，即可使用场景的 `LightRig` 为公告板、精灵和 3D 标签着色。默认开启深度测试（`NoDepthTest: true` 可关闭以绘制始终置顶的标记）；`DoubleSided: true` 关闭背面剔除。
- **稳态零分配**：`GPUBillboardBatch.Stage`、`StageSorted`、`AppendBillboardGPUData` 与 `Sprite3D.AppendInstance` 均复用内部缓冲，5,000 个公告板在稳态下零分配。`AppendBillboardData` 仍保留用于紧凑的 64 字节记录打包。

`Sprite3D` 将 GPU 纹理、均匀帧网格（`HFrames`、`VFrames`、`FrameIndex`）、像素子区域（`Region`）或裁剪后的 `sprite.Atlas` 帧（`Atlas`、`FrameName` 或 `Frame`）结合 `PixelSize`（默认 `0.01`）、居中控制（`Uncentered` 关闭居中）、像素 `Offset`、`FlipH`/`FlipV` 以及所有共享的公告板/透明/深度/光照选项，通过 `Instance()` 或 `AppendInstance(dst)` 转换为 `BillboardInstance`。`AnimatedSprite3D` 包装 `Sprite3D`，由 `animclip` 翻页动画剪辑（`animclip.FromFrames`、`animclip.FromAsepriteTag`、`animclip.FromSpriteAnimation`）驱动，提供 `AddClip`、`Play`、`PlayClip`、`Seek`、`Update` 与 `OnEvent`：

```go
anim := render3d.NewAnimatedSprite3D(render3d.Sprite3D{
	Texture:   sheetTex,
	Atlas:     atlas,
	Position:  pos,
	PixelSize: 0.02,
	AlphaMode: render3d.BillboardCutout,
})
anim.AddClip("walk", walkClip)
_ = anim.Play("walk")
anim.Update(dt)
instances = anim.AppendInstance(instances[:0])
_ = batch.Upload(instances)
```

`Label3D`、`GPUSDFTextAtlas`、`GPUSDFTextBatch` 与 `NewSDFTextPipeline` 直接在 3D 渲染通道中绘制 `text.SDFFont`（支持 `FieldSDF`、`FieldPSDF`、`FieldMSDF`、`FieldMTSDF`），基于屏幕空间导数保持任意缩放下的锐利边缘，支持描边、投影、`ScreenSize` / `FixedSize` 固定屏幕字号、可选 `LightRig` 光照以及深度测试。`Label3D.AppendQuads` 调用 `text.SDFFont.AppendWorldQuads`，`NewGPUSDFTextAtlas` 将 `font.PageImage(page)` 上传为线性非 sRGB GPU 纹理并配线性钳位采样器。

```go
atlas, _ := render3d.NewGPUSDFTextAtlas(cx, dev, sdfFont, 0, render3d.GPUSDFTextAtlasOptions{})
textPipe, _ := render3d.NewSDFTextPipeline(cx, dev, camBuf.Layout(), atlas.Layout(), nil, render3d.SDFTextPipelineOptions{
	DepthFormat: gpu.FormatDepth24Plus,
	AlphaMode:   render3d.BillboardBlend,
})
quads = label.AppendQuads(quads[:0], cam)
_ = textBatch.UploadQuads(quads, render3d.SDFTextUploadOptions{ViewportHeight: float32(viewportH)})
pass.SetPipeline(textPipe)
pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
atlas.Bind(pass)
textBatch.Draw(pass)
```

## 代码生成的网格属性

`Mesh` 与 `SkinnedMesh` 支持可选的每顶点 `Colors`（8 位打包 sRGB）、`LinearColors`（线性 RGBA `[]math3d.Vec4`，与 glTF `COLOR_0` 和 `scenemodel.Part.VertexColors` 一致）、`ExtraColors`（`ExtraColors[i]` 即 glTF `COLOR_(i+1)`）、`Tangents`、第二套 UV `UV2s` 以及 `ExtraUVs` 中的更多 UV 套（`ExtraUVs[i]` 即 glTF `TEXCOORD_(i+2)`）；`Validate` 检查它们要么为空，要么每个位置对应一个有限值，`GenerateNormals` 与 `SplitMeshSpatialXZ` 会保留 `ExtraUVs` 与 `ExtraColors`，`Subdivide` 与 `SimplifyMesh` 会丢弃它们。`Mesh.Custom` 以下划线开头的名称（glTF 对这类属性的命名方式）保存应用自定义的每顶点属性（`VertexAttribute`，每顶点 1 到 4 或 16（`MAT4`）个 float、`unorm8` 或 `unorm16` 分量）；绘制路径会忽略它们，`GenerateNormals` 与 `SplitMeshSpatialXZ` 会保留它们，`Subdivide` 与 `SimplifyMesh` 会像 `LinearColors` 一样插值它们并保留其接缝。`Mesh.Faces` 可选地记录三角形拆分前的多边形：每个面的角点数，第 `f` 个面即接下来的 `Faces[f]-2` 个三角形。`FacesValid` 判断它们是否恰好覆盖网格的全部三角形。`MergeMeshes`、`GenerateNormals`、切线生成、`WeldVertices`、`Transform` 以及不切割三角形的变形会保留 `Faces`；凡是拆分、删除或重排三角形的操作都会清除它，自行替换 `Indices` 的代码也必须清除或更新它。`GenerateNormals(smooth, angle)` 按三角形绕序计算法线：`smooth` 为假时将每个三角形展开为不共享的角点并赋予面法线；`smooth` 为真时按位置焊接顶点，对夹角不超过 `angle` 弧度的相邻面法线按面积加权平均，在更锐利的折痕处拆分顶点并保留 UV 接缝及其他每顶点属性（`angle == 0` 或 `angle >= pi` 表示不拆折痕地全部平滑）。`GenerateMikkTSpaceTangents()` 生成逐顶点 MikkTSpace 切线，`W` 采用 glTF 的手性；这是 glTF 为没有 `TANGENT` 的图元规定的切线空间，也是烘焙工具写入法线贴图时使用的切线空间，因此烘焙出的法线贴图不会出现接缝；`scenemodel` 为带法线贴图的部件生成的就是这种切线。针对原生四边形或逐角点烘焙，`mesh3d.GenerateMikkTSpaceCorners` 与 `mesh3d.GenerateMikkTSpaceCornersWithThreshold` 直接在三角形和四边形上按可配置角度阈值计算 MikkTSpace，并按输入顺序返回每个面角点的切线。`GenerateTangents()` 是更快但并非 MikkTSpace 的切线生成方式，切线沿 U 增大方向，副切线沿 V 增大方向。`SimplifyMesh(m, opts)`（以及面向 `SkinnedMesh` 的 `SimplifySkinnedMesh`）使用确定性的 Garland–Heckbert 二次误差度量边折叠算法将网格简化至 `SimplifyOptions.Ratio` 或 `TargetTriangles`（对高密度网格按确定性空间簇在可用 CPU 核心上并行简化后再执行全局接缝收尾，无论 `GOMAXPROCS` 取值如何输出按位完全一致），在设置 `MaxError` 时于超出对象空间误差前停止（UV 所给纹理在曲面上滑动的距离与曲面误差同样计入），同时保留 UV/法线/颜色/线性颜色/切线/自定义属性接缝、开放边界（将 `LockBorder` 设为 true 时会把所有开放边界顶点原位锁定）、三角形绕序、插值后的顶点属性（含 `Colors`、`UV2s` 及直接在线性浮点空间插值而不经过 8 位量化的 `LinearColors`）、重新生成的切线（无 UV 时则插值切线并保留手性 `W`）以及保留顶点的蒙皮权重。只剩特征可以去掉，或某个小特征的代价低于周围光滑曲面时，简化也会折叠硬边部件和 UV 图块的角点（每一侧保留自己的法线、UV 和颜色），并把开放箍带的薄侧面收回到限定它的硬边，因此小方块、铆钉和箍带同样能达到很低的比例；独立的封闭部件最少保留 4 个三角形。上传布局不变：`UploadMesh` 仍只写入位置、法线和 UV，`UploadSkinnedMesh` 仍只写入位置、法线、UV、骨骼索引和权重。

`Subdivide(levels)` 返回经过 1 到 3 轮 Loop 细分平滑后的副本，每轮把三角形数乘以 4。它先焊接位置，因此各面拥有独立顶点的平面着色网格（`box` 基本形体）会作为一个连通曲面细分并变圆。恰好被两个三角形共享的边使用 Loop 的内部规则；其他边（开放边界、未修复的 CSG 接缝、非流形边）都是折痕，按边界规则处理，边界在某顶点转折超过 45 度时该顶点保持不动，因此 `plane` 保留四个角和笔直的轮廓。UV、`UV2s`、`Colors` 和 `LinearColors` 在每个输入三角形内插值（`LinearColors` 直接在线性浮点空间中插值，不经过 8 位量化），UV 与颜色接缝保持原位；法线在焊接后的曲面上平滑，输入带切线时会重新生成切线。结果中的第 `i` 个三角形位于输入的第 `i / 4^levels` 个三角形内，因此材质 ID 这类逐三角形数据可以按这个除法沿用。输出是确定性的。结果超过 `MaxSubdivideTriangles`（524288）个三角形时，在分配任何内存之前就以包装 `ErrSubdivideTooLarge` 的错误拒绝。

`SubdivideSkinned(m, levels)` 对 `SkinnedMesh` 执行相同的 Loop 细分（1 到 `MaxSubdivideLevels` 轮，保留 `JointCount`，并得到与 `Mesh.Subdivide` 对同一网格相同的几何、平滑法线、`UVs`、`UV2s`、`Colors`、`LinearColors`、重新生成的 `Tangents` 和父三角形顺序），并在焊接后的拓扑顶点上使用与位置相同的 Loop 模板插值骨骼索引与权重（内部顶点使用 beta 权重，平滑折痕使用 3/4–1/8–1/8，角点和非流形交点保持不变，内部边使用 3/8–3/8–1/8–1/8，边界边使用 1/2–1/2）。因 UV 或法线接缝拆分的重合顶点共享同一个焊接顶点，因此获得按位完全一致的 `Joints` 和 `Weights`，变形后接缝保持水密不裂开。每一步都会合并重复骨骼，按权重降序保留前四个影响（权重相同时按骨骼索引升序打破平局），通过 `NormalizeSkinWeights` 归一化，并将零权重槽位的骨骼索引置为 `0`。输出是确定性的，并按 `ErrInvalidMesh`、`ErrInvalidSkin` 与 `ErrSubdivideTooLarge` 校验输入与规模上限。

`MeshSurfaceSampler`（来自 `pkg/mesh3d` 的别名，通过 `NewMeshSurfaceSampler`、`NewMeshSurfaceSamplerWithOptions` 或 `NewColoredMeshSurfaceSampler` 构建）为带索引或非索引三角形预计算 O(log T) 的面积加权累积分布，可选按逐顶点 `MeshSurfaceSamplerOptions.Weights` 或单分量 `Mesh.Custom` 的 `WeightAttribute` 调制权重（`area * avgVertexWeight`，自动跳过零权重与零面积退化三角形）。`Sample(rng)`、`SampleWith(uTri, u1, u2)` 与 `SampleN(seed, n)` 确定性地返回 `MeshSurfaceSample{Pos, SmoothNormal, FaceNormal, UV, Color, TriangleIndex, Barycentric}`，精确重心插值平滑顶点法线（缺失或退化时回退到 `FaceNormal`）、主 `UVs` 及线性 RGBA 顶点色（优先取 `LinearColors`，否则将 sRGB `Colors` 解码到线性空间，缺失时默认不透明白色）；`particles.MeshSurface3D` 委托复用同一个采样器。

`SliceMesh`、`TwistMesh`、`BendMesh`、`TaperMesh`、`DeformAlongCurve` 与 `TessellateMesh` 对 CPU `Mesh` 执行无副作用的副本变换，不修改输入切片，并保留与插值全部顶点属性（`Normals`、`UVs`、`UV2s`、`ExtraUVs`、`Tangents`、`Colors`、`LinearColors`、`ExtraColors` 与 `Custom`）。`TwistMesh`、`BendMesh` 与 `TaperMesh` 沿 `DeformAxis`（`DeformAxisX`/`DeformAxisY`/`DeformAxisZ`）按最多 `MaxDeformSlices`（256，默认 `DefaultDeformSlices` = 16）段预切分，支持可选 `Limits` 与 `Bounds`，通过雅可比逆转置伴随矩阵变换法线并重新正交化切线（`scenemodel` 的 YAML `deform` 委托调用这组函数）。`DeformAlongCurve(m, curve, opts)` 借助弧长参数化与旋转最小化标架（Rotation-Minimizing Frame，规避拐点处的 Frenet 翻转并在闭合曲线上闭合和乐扭转）将网格沿任意开放或闭合的 `math3d.Curve3D`（`CatmullRom3D`、`CubicBezier3D` 等）弯曲，支持 `Axis`、`Up`、`Offset`、`Scale`、`FitToCurve`、`Twist`、`Bank`、`OutOfRange`（`CurveOutOfRangeExtend`/`Clamp`/`Wrap`）与 `Slices`。`TessellateMesh(m, maxEdgeLength, maxIterations)`（以及带 `MaxTriangles` 上限、默认 `DefaultMaxTessellateTriangles` 的 `TessellateMeshWithOptions`）采用无 T 型裂缝的一致性 1/2/3 边中点拆分模式对超过 `maxEdgeLength` 的边做平面细分，不做 Loop 圆角平滑，严格保持原始平面、锐利棱角以及 UV/法线接缝。

## 渲染通道计时账本

现已接入 NSGo 时间戳查询，详见 [渲染统计、GPU 计时与 GPU 预算](#渲染统计gpu-计时与-gpu-预算)。

## 持久化管线缓存与按帧预热

设备创建后调用一次 `render3d.AttachPipelineCache(cx, dev)`（或调用 `render3d.AttachPipelineCacheWithOptions(cx, dev, dir, opts)`，通过 `PipelineCacheOptions{MaxDiskBytes, VersionPrefix, PruneObsoleteVersions}` 按着色器/应用版本隔离子目录并执行最旧优先 LRU 磁盘容量裁剪且不触碰在途临时文件；`render3d.PrunePipelineCache(dir, opts)` 可按需执行同样的有界裁剪）。原生目标把编译产物保存在 `cx.CacheDir()/pipelines`；浏览器没有应用缓存目录，因此 Web 目标使用内存缓存。GPU 缓存根据着色器和管线描述符版本化，任一描述符变化都会创建新条目并保留无关条目。排查首次使用着色器造成的卡顿时，可以查看 `cache.CacheStats()`。

为了消除动态生成的预制体、3D 粒子、公告板、描边或透射材质首次进入相机视锥体时的编译卡顿（#4438）：

- **确定性 YAML 变体清单（`*.pipelines.yaml`）**：`render3d.PipelineManifest`（`version: 1`、`KnownFields(true)`，通过 `ParsePipelineManifest`、`LoadPipelineManifest`、`LoadPipelineManifestFS`、`EncodePipelineManifest`、`SavePipelineManifest` 提供结构化 `*loaderr.Error` 诊断）以规范化的 `PipelineVariant` 键记录管线状态（`Kind`、`Shading`、`VertexAttributes`、`MaterialFeatures`、`Blend`、`Cull`、`FrontFace`、`DepthWrite`、`DepthCompare`、`ReversedZ`、`SampleCount`、`ColorFormat`、`DepthFormat`、`LinearOutput`），并通过 `Add`、`Merge`、`Sort` 保证确定性排序与去重。
- **录制与静态推导**：可在自动化试玩期间调用 `scenemodel.Renderer` 的 `r.RecordPipelineManifest()` / `r.PipelineManifest()` 采集所有实际编译的管线变体，或调用 `scenemodel.DerivePipelineManifest(scenes, prefabs, materials, opts)`（以及 `go tool game assets pipelines -in . -out scenes/game.pipelines.yaml`）直接从场景、预制体、`.material.yaml` 材质与 3D 粒子定义静态推导所需变体。`go tool game check` 会严格校验项目中的全部 `*.pipelines.yaml` 文件。
- **按帧预算预热（`PipelinePrewarmer`）**：创建 `pw := r.NewPrewarmer(manifest)`，在加载界面逐帧调用 `compiled, total, done := pw.Step(8 * time.Millisecond)`（配合 `Progress()`、`Err()` 与 `CacheStats()` 显示进度）。每次 `Step` 在帧预算内将变体直接预编译进 `Renderer` 自身的管线缓存（每步至少推进一个变体），使后续游玩帧触发零次新增 `PipelineCacheStats.Compilations`，并在 `Renderer.Close()` 时完整释放。

## 实例化网格与 MultiMesh

`InstanceBuffer` 保存可增长的实例步进顶点缓冲。每条 84 字节记录包含列主序模型矩阵、RGBA8 颜色和四个自定义浮点值。使用 `Write(transforms, colors, custom)` 填充，用 `UpdateRange(first, transforms, colors, custom)` 仅在字节偏移 `uint64(first)*InstanceStride` 处原地更新修改子区间，并通过 `GPUMesh.DrawInstanced(pass, instances, first, count)` 绘制一个前缀。在顶点槽位 1 使用 `InstancedMeshLayout`，槽位 0 仍使用 `MeshVertexLayout`。颜色和自定义数据切片为空时分别使用白色和零值，稳态上传会复用暂存空间，扩容淘汰的旧 GPU 缓冲延迟至 `BeginFrame()` 或 `Close()` 时释放。

`MultiMesh` 将网格、变换、可选的每实例颜色、自定义值、逐实例 `Visible` 可见性标志（省略或短于 `Transforms` 时默认可见）以及可见前缀放在一起。`Bounds(localBounds)` 计算所有可见有限实例的世界空间合并包围盒，`CullFrustum(frustum, localBounds, outIndices)` 执行稳态零分配逐实例视锥剔除，`WriteMultiMesh` 则将可见实例上传到 `InstanceBuffer`。`DefaultInstanceStreamLayout` 以 `InstanceStreamLayout` 形式暴露相同的 84 字节布局。

### 动态多几何体合批（`BatchedMesh`）与 `scenemodel` 自动批次实例化

当场景包含大量共享同一材质和顶点布局（`MeshVertexLayout` + `InstancedMeshLayout`）且可独立移动、变色或显隐的不同几何体时，`NewBatchedMesh` 可将异构几何体打包到共享可增长顶点/索引池并配合动态 `InstanceBuffer` 绘制（#4288）：

- **动态几何体内存池**：`AddGeometry`、`SetGeometryAt`（新数据适配原区间时原地覆盖，否则无感重定位）与 `DeleteGeometry`（通过合并空闲链表回收区间并确定性失效关联实例）支持索引与非索引网格，支持 `gpu.IndexUint16`（按 4 字节对齐分配，当几何体顶点数超过 65,535 时自动升级为 `gpu.IndexUint32`）与 `gpu.IndexUint32` 索引池，增删改不会重建其他几何体。
- **逐实例更新与零分配视锥剔除**：`AddInstance`、`DeleteInstance`、`SetMatrixAt`、`SetColorAt`、`SetCustomAt`、`SetVisibleAt` 与 `Bounds` 管理动态实例状态。`Prepare(frustum)` / `CullFrustum(frustum)` 使用变换后的几何体 AABB 对活跃可见实例做视锥剔除（跳过隐藏、已删与非有限变换），按几何体及绕序符号（正面 CCW 在前，负行列式镜像 CW 在后）稳态零分配压缩存活实例，并通过 `DrawPrepared` / `Draw`（或用于背面剔除镜像变换的 `DrawPreparedWithPipelines` / `DrawWithPipelines`）对每个可见几何体仅发出一次 `DrawIndexedInstanced`。每帧调用 `BeginFrame()` 回收扩容或索引升级淘汰的旧缓冲。
- **`scenemodel.Renderer` 自动 `RenderPlan.Batches` 实例化**：`Renderer.DrawOpaque` 会自动把符合条件的多实例 `RenderPlan.Batches`（相同网格、材质纹理与 uniform 标量、绕序符号、混合/剔除/深度状态，且非蒙皮/非自定义着色器）通过复用 `InstanceBuffer` 与 `GPUMesh.DrawInstanced` 提交，覆盖 `ShadingLit`、`ShadingUnlit`、`ShadingDepth` 与 `ShadingNormal`，同时为 `ShadingObjectID` 保留逐对象 ID 绘制。可通过 `Renderer.OpaqueBatchStats()` 查看绘制调用统计、调用 `Renderer.BeginFrame()` 回收扩容旧缓冲，或通过 `Renderer.SetDisableBatchInstancing` 开关自动合批。

### 自定义逐实例顶点属性（`InstancedAttributeBuffer`、`InstancedBufferGeometry`）

当实例化网格需要超出固定 84 字节 `InstanceStride` 的任意类型逐实例属性，或希望将静态属性（例如 `mat4x4` 变换矩阵）与逐帧动态属性（例如 UV 子矩形、动画相位或调色板 ID）分离更新时，可定义一个或多个 `InstanceStreamLayout`（`PackInstanceStreamLayout`、`Mat4InstanceAttributes`、`CombineVertexLayouts`），为每条流分配独立的 `InstancedAttributeBuffer`，并通过 `InstancedBufferGeometry` 将其与 `GPUMesh` 或 `GPUColoredMesh` 组合：

- **脏区间局部上传与稳态零分配**：`SetData`、`SetCount`、`UpdateRange`、`SetElement` 以及强类型写入器（`SetFloat32`、`SetVec2`、`SetVec3`、`SetVec4`、`SetUint32`、`SetSint32`、`SetColor`、`SetMat4` 与 `*Slice` 批量写入器）在 CPU 镜像上追踪脏字节区间。`Upload(dev)` 在无变更时执行零次 GPU 写入，在仅部分实例变化时只通过 `Device.WriteBuffer` 上传脏子区间，静态流完全不被重新上传。
- **延迟回收与同编码器安全**：缓冲区扩容或在同帧 `Bind` 之后再次上传时，会在所属子 `core.Scope` 中事务性分配新缓冲区，并将旧缓冲区延迟到 `BeginFrame()` 或 `Close()` 时释放，避免编码器执行中途关闭或覆盖前序绘制的数据。所有缓冲区均以 `"instanced_attr"` 归属登记到 `render3d.Resources()`。
- **严格校验**：`Validate` / `CombineVertexLayouts` 会拒绝非法格式、零值/未按 4 字节对齐/超长（`> 2048`）步长、未对齐或越界偏移、网格与各实例流间的重复 `@location` 以及超出 `MaxVertexBuffers` / `MaxVertexAttributes` 限制的布局，返回 `ErrInvalidInstanceAttribute`。`InstancedBufferGeometry.Draw` 与 `CustomMaterial.DrawInstanced` / `DrawInstancedGeometry` 也会拒绝流间实例数不一致（除非在未开启 `StrictCount` 时显式设置了不超过最小流数量的 `DrawCount`）。

## 高级 PBR 特性契约

`render3d.Material.Features` 保存可选的边缘光、背光、各向异性（`Strength`、`Rotation` 及可选 `FlowMap`/`FlowSampler`）、细节层、高度/视差、距离淡出、邻近淡出、alpha hash、stencil 描边/x-ray 以及物理光学扩展（`Volume`、`Specular`、`Iridescence`、`Dispersion`）设置。`MaterialFeatures.Validate` 会拒绝越界值、非有限值和失效的 GPU 句柄，零值会关闭全部特性。

边缘光（rim）、背光（backlight）和各向异性（标量 `Strength` 与切平面旋转 `Rotation`；流向贴图暂未着色）现已由 `MaterialFeaturesWGSL`、`ClusteredFeaturesWGSL`（同时覆盖存储缓冲与 uniform 回退路径）及 32 字节的 `MaterialFeatureUniform` 实现，并仅在启用这些特性的材质上按需编译到独立管线变体中，从而保持默认材质的 `PBRDrawUniformSize`（208 字节）与基础着色器完全不变。`EvaluatePBR` 与 `ShadePoint*` 通过 `PBRMaterial.Rim`、`Backlight`、`Anisotropy` 和 `Tangent`（配合与着色器切线架推导一致的 `FallbackTangent` 与 `AnisotropyTangent`）提供匹配的 CPU 参考实现。光泽与次表面使用各自 48 字节的 `MaterialLobeUniform`（`SheenFeature`、`SubsurfaceFeature`），由这些函数的 `_lobes` 变体（`pbr_brdf_features_lobes`、`shade_pbr_features_lobes_layered_spots_ao` 及对应的集群版本）着色，不带后缀的函数以关闭两者的参数调用它们；CPU 端由 `PBRMaterial.Sheen` 与 `Subsurface` 提供参考实现，并以 `PBRMaterial.Curvature` 代替着色器由屏幕空间导数估计的表面曲率来加宽实体次表面的环绕（`0` 为平面，`UnknownCurvature` 按固定半幅环绕）。集群 `_lobes` 函数从矩形中心为面光源加上这两个波瓣，`ProbeIBLLobesWGSL`（`evaluate_probe_ibl_lobes`，CPU 参考实现为 `EvaluateProbeIBLLobes`）把它们加到探针基于图像的光照上，薄表面的次表面光取自其背后。

物理 PBR 光学扩展（用于 `KHR_materials_volume` Beer-Lambert 透射吸收与屏幕空间 IOR 折射偏移的 `VolumeFeature`、用于 `KHR_materials_specular` 电介质 F0/F90 调制与能量守恒漫反射权重的 `SpecularFeature`、用于 Belcour & Barla 2017 `KHR_materials_iridescence` 100–400 nm 薄膜干涉的 `IridescenceFeature`，以及用于 `KHR_materials_dispersion` 三采样 RGB 色散折射的 `DispersionFeature`）打包在 64 字节的 `MaterialOpticalUniform` 中，并通过按需启用的 `OpticalMaterialDefaults`、`GPUOpticalMaterial`、`NewOpticalMaterialPipeline` 与 `OpticalBRDFWGSL` 惰性编译着色（保持标准 PBR 管线零额外开销，并严格控制在 WebGPU 单阶段 16 张采样纹理与 16 个采样器限额内）。`BeerLambertAttenuation`、`RefractionUVOffset`、`DispersionIORs`、`DielectricSpecularF0F90`、`EvalIridescence`、`EvaluateOpticalPBR` 与 `EvaluateOpticalMaterial` 提供匹配的纯 Go CPU 参考实现。在 `scenemodel` 中，透射表面自动应用 `Material.Volume`（`ThicknessFactor`、`ThicknessTexture`、`AttenuationDistance`、`AttenuationColor`）与屏幕空间 IOR 折射偏移，`OpticalMaterialFromScene` 将场景材质桥接到 `GPUOpticalMaterial`。其余特性块——细节层、高度/视差、距离淡出、邻近淡出、alpha hash 与 stencil——目前仍仅是已校验契约，尚无着色器读取它们。

`TintMaskFeature`（`Features.TintMask`）在 alpha 测试和光照之前，用 RGBA 遮罩和四个线性颜色给基础色重新着色，把它乘以各区域 `1 + mask × (color − 1)` 的乘积（`ApplyTintMask`，`TintMaskWGSL` 中的 `apply_tint_mask`），所以白色时结果逐位不变。与上面这些块不同，`GPUMaterial` 在每个由 `MaterialBindingsWGSL` 构建的着色器中都会绘制它，位于 `MaterialGroup` 的绑定 11–13，颜色放在单独的 `MaterialTintUniformSize` 缓冲区中，`GPUMaterial.Update` 改写它而不重建绑定组；`EvaluateMaterial` 按 `TintMaskSample` 应用它，`GPUExtendedMaterial` 忽略它。

## 局部雾体积

`render3d.FogVolume` 描述局部空间占 `[-0.5, 0.5]^3`（因此 `Transform` 缩放直接对应米制尺寸）的解析盒体（`FogBox`）、椭球（`FogEllipsoid`）或圆柱（`FogCylinder`），包含密度 `Density`、线性 `Color` 与发光 `Emission`、高度衰减 `HeightFalloff`、边缘淡化 `EdgeFade` 以及取值 `[-1, 1]` 的 Henyey-Greenstein 各向异性 `Anisotropy`。`Validate` 会拒绝未知形状、负数或非有限控制参数以及不可逆变换；`Sanitized` 将非法输入规整为安全默认值；`IntersectRay`、`EvaluateRay`、`EvaluateRayShadowed`、`EvaluateRayWithShadowGrid` 与 `FogVolumePhaseHG` 提供纯 Go CPU 参考实现。

`render3d.FogVolumePass` 在不透明几何体之后，通过仅包含颜色附件的通道把最多 `MaxVolumes`（默认 `DefaultMaxFogVolumes` = 64，上限 `MaxFogVolumes` = 256）个雾体积作为背面代理盒（`gpu.CullFront`）绘制，并将场景深度作为 `texture_depth_2d` 绑定（完全兼容 WebGL 2、OpenGL ES 3.0 与 `nsgotest.NoGPUCompute`——无需计算着色器、存储缓冲或 3D 纹理）。每个片元对像素视线与形状进行解析求交，在近平面（支持相机位于体积内部）和不透明深度处裁剪线段，对常密度或指数高度衰减密度做解析闭式积分并叠加 4 点 Gauss-Legendre 表面距离边缘淡化 `EdgeFade`，计算环境光与首个平行光（含 Henyey-Greenstein 相位函数及可选的平行光阴影贴图采样，`ShadowSamples` 取值 `[0, 8]` 以生成体积光束），再使用 `gpu.BlendPremultipliedAlpha` 把预乘后的 `(Color * light + Emission) * (1 - T)` 混合到画面上。全局 `render3d.Fog` 保持不变，局部雾体积叠加在其之上。每帧调用 `Stage` / `Prepare`（通过 `Queue` 视锥裁剪并从后向前排序）或 `PrepareSlots`（与调用方 `Queue` 中的透明绘制交错排序），再调用 `Draw`、`DrawRange` 或 `Apply`。稳态下 `Stage` 零堆分配，且零雾体积时走快速空路径。

```go
fvPass, _ := render3d.NewFogVolumePass(cx, dev, render3d.FogVolumePassOptions{
	ColorFormat:   gpu.FormatRGBA16Float,
	ShadowSamples: 4, // 0 关闭阴影采样；最高 8 次采样以生成平行光体积光束
})
if _, err := fvPass.Prepare(dev, cam, float32(w), float32(h), lights, dirShadow, volumes); err == nil {
	_ = fvPass.Apply(dev, frame, hdr.ColorTexture(), hdr.DepthTexture())
}
```

在版本 4 的 YAML 场景文件中，可为任意 3D 对象附加 `fogVolume`（由对象的 `scaleX`/`scaleY`/`scaleZ` 控制尺寸）：

```yaml
- id: swamp-mist
  x: 0
  y: 1.05
  posZ: -2.6
  scaleX: 11.5
  scaleY: 2.1
  scaleZ: 8.5
  fogVolume:
    shape: box          # box | ellipsoid | cylinder
    density: 0.36
    color: '#88b4c8'
    emission: '#0a1c26'
    heightFalloff: 0.75
    edgeFade: 0.22
    anisotropy: 0.35
```

`scenemodel.Build` 会把每个 `fogVolume` 关联到其 `scene3d.Node` 并收入 `Built.FogVolumes`（可通过 `Built.ActiveFogVolumes` 查询），`scenemodel.Renderer` 会通过 `render3d.Queue` 自动把可见雾体积与透明几何体按从后向前的顺序交错排序并在 `RecordScene` 中绘制（也可显式调用 `DrawFogVolumes` / `RecordFogVolumes`）；当场景不包含雾体积时零 GPU 开销。

如需渲染外部制作或烘焙的 3D 密度场（如 OpenVDB `.vdb` 体积或原始/压缩体素网格），可在 `fogVolume` 上设置 `densityGrid`（并可选配 `temperatureGrid`、`flameGrid` 与 `fire` 驱动 `FogVolumeFire` 发光）：

```yaml
- id: baked-plume
  scaleX: 4
  scaleY: 6
  scaleZ: 4
  fogVolume:
    density: 1.4
    color: '#b8c4d0'
    densityGrid:
      path: volumes/campfire.vdb   # 或配合 resolution: [X, Y, Z] 使用 raw_f32 / raw_u16 / raw_u8（支持 gzip/zlib）
      grid: density                # .vdb 可选；默认选 "density" 或首个标量网格
    flameGrid:
      path: volumes/campfire.vdb
      grid: flame
    fire:
      ignition: 0.15
      intensity: 2.2
```

`densityGrid` 将 3D 网格映射到对象的局部 `[-0.5, 0.5]^3` 盒体（`shape` 必须省略或为 `box`）。对于 `.vdb` 文件，`temperatureGrid` 与 `flameGrid` 会按 `densityGrid` 的有效边界做稠密化，使火焰与密度逐体素对齐；两者同时存在时取逐体素最大值驱动 `FogVolumeFire`。`scenemodel.Build` 通过 `BytesResolver` 将网格加载到 `FogVolume.DensityGrid`（文件缺失或格式损坏时直接报错），`scenemodel.Renderer` 将每个网格一次性上传为 `gpu.Dim3D` `FormatRGBA16Float` 纹理并通过 `FogVolumePass` 的密度纹理管线绘制（需要设备支持 `Device.SupportsTexture3D()`）。`refs` 与 `assetcheck` 会跟踪并校验所有被引用的网格文件。

| 之前（仅全局雾） | 之后（盒体、椭球与圆柱局部雾体积） |
| --- | --- |
| ![添加局部雾体积前的庭院场景](../../screenshots/fog-volumes/before.png) | ![添加局部雾体积后的庭院场景](../../screenshots/fog-volumes/after.png) |

## 烟雾与火焰域

`pkg/fluid3d` 在纯 Go 中基于固定分辨率 MAC 交错网格实现 Stam 稳定流体（Stable Fluids）3D 气体模拟：支持球体、盒体或调用方提供的逐格掩码体积发射源（按速率累加密度，或不受步长影响地将所在格子保持在设定的密度与温度）、密度与热浮力、涡度约束、速度/密度/温度的半拉格朗日平流、固定迭代次数（24 次）红黑 Gauss-Seidel 压力投影、隐式密度耗散与温度冷却，以及封闭（`closed`）或开放（`open`）域边界。

- **确定性与 CPU 并行（`Domain.Workers`）**：每个乘加项均插入显式 `float32(...)` 舍入屏障，避免 arm64 FMA 融合导致的跨架构差异，使 `arm64`、`amd64` 与 `wasm` 产生逐比特一致的网格；Z 切片并行不含跨线程浮点归约，设置 `Config.Workers` / `Domain.Workers`（0 = 自动、1 = 单线程、>1 = 指定并行 Z 切片线程数）或在任意 `GOMAXPROCS` 下哈希均完全一致；发射源涡旋扰动由 `(seed, substep, source, i, j, k)` 经 SplitMix64 哈希驱动。单元测试验证：无发射源且零耗散的封闭域在 24 步内总密度漂移不超过 5%，投影后的速度场最大散度低于 `0.15 s⁻¹`。
- **可选 GPU 计算（`game/pkg/fluid3d/gpufluid`）**：`gpufluid.NewGPUDomain` 在 WGSL 计算着色器中执行平流、体积发射源注入（每步最多 16 个 `SourceSphere`、`SourceBox` 与 `SourceMask` 发射源，开启涡度时使用与 CPU 相同的逐体素种子扰动）、浮力、涡度约束、红黑 Gauss-Seidel 压力投影、标量衰减/燃烧与方向光 Beer-Lambert 透射率计算（最多步进 `min(max(NX, NY, NZ), 64)` 步），与 `fluid3d.Domain` 使用相同的交错 MAC 网格和离散方程（30 步后在 Apple 与 AMD GPU 上逐体素误差不超过 CPU 峰值的 3e-6，在软件渲染器上完全一致），并将 `FormatRGBA16Float` 体素通过 `CopyBufferToTexture` 零回读地直接写入 `gpu.Dim3D` `Texture()`。当 `dev == nil` 或设备不支持计算着色器/3D 纹理时自动回退至 CPU `fluid3d.Domain`；`Reset(enc)` 会同步清空模拟场与 `Texture()`，`Close()` 幂等。两步之间，`ReadGrids` 回读体素中心的密度、温度、燃料、火焰与速度网格（每体素约 28 字节，并等待已提交的步骤完成），`WriteGrid(enc, field, data)` 替换其中一个网格，可用于缓存、统计、烘焙发射场或自定义外力。`ReadGridFields` 只回读指定的网格（每个每体素 4 字节），`AddGrid` 与 `WriteGridMax` 无需回读即可叠加或按较大值写入密度、温度、燃料或火焰，`ReadFaceVelocities` 与 `WriteFaceVelocity` 直接读写未经平均的交错面速度，因此往返逐位一致。`fluid3d.Source.NoJitter` 在两种求解器上为单个发射源关闭种子扰动。将 GPU 计算放在 `gpufluid` 子包可保证 `pkg/fluid3d` 及引用它的 CPU 几何包（如 `pkg/mesh3d`）不链接 `nsgo/gpu`。
- **障碍物与双向耦合**：`Config.Obstacles` 接受静态固体障碍物（`ObstacleBox`、`ObstacleSphere`、`ObstacleCapsule`、`ObstacleFunc`、`NewObstacleMesh`），`Domain.SetDynamicObstacles` 支持每步更新运动固体（实现 `MovingObstacle` / `RigidObstacle` 并将 `v + omega x r` 传递到 MAC 固体面）。固体内部密度、温度、燃料与火焰恒为零，标量平流通过射线裁剪与固体角点掩码防止穿透墙体泄漏。`physics3d.FluidBodyCoupler`（`SyncSmoke` / `ApplySmokeForces` / `StepSmoke`，或 `scenemodel.SmokeDomain.CouplePhysics`）可将刚体栅格化为运动障碍物并施加气动阻力。
- **燃烧**：`Config.ReactionSpeed` 大于零时，域会带有燃料与火焰网格（`Domain.Fuel`、`Domain.Flame`），由 `Source.Fuel` 注入燃料。燃料随烟雾平流，在温度不低于 `Ignition` 的单元中按每秒 `ReactionSpeed` 燃烧，每燃烧一单位燃料增加 `FlameSmoke` 密度与 `FlameHeat` 温度，热量驱动浮力并使燃烧前沿持续着火。火焰值是各单元在上一子步达到的最大燃烧量比例，因此只覆盖燃烧前沿，燃料耗尽后熄灭并留下烟雾。冷却到 `Ignition` 以下的燃料不再燃烧。`ReactionSpeed` 为零的域不分配这两个网格，步进结果与此前逐位一致。
- **渲染**：在 `render3d.FogVolume` 上设置 `DensityVolume`（`*render3d.FogVolumeDensity`）后，`FogVolumePass` 会延迟编译 48 步固定步长（`FogVolumeDensitySteps`）的三线性 3D 纹理光线步进管线变体，采样 `gpu.Dim3D` 的 `FormatRGBA16Float` 纹理（`R` = 密度、`G` = 温度、`B` = CPU 预计算的 O(N) 因果平行光透射率自阴影、`A` = 1）。着色器复用解析通道的场景深度裁剪、Henyey-Greenstein 相函数与方向光阴影采样，并在温度高于 `ignition` 时按 2–8 个线光色标叠加火焰自发光。纯 Go 的 `FogVolume.EvaluateRay` 提供与 GPU 一致的参考实现。不含烟雾域的场景不分配任何 3D 纹理，也不编译光线步进管线变体；原有解析雾体积路径与 WGSL 保持不变。
- **场景格式与时间轴跳转**：版本 4 场景可为任意 3D 对象附加 `smokeDomain`（尺寸由 `scaleX`/`scaleY`/`scaleZ` 决定），并通过 `sources` 引用场景中的其他对象（与文档顺序无关），使过场动画的 `actor` 轨道可在步间移动发射源。`fire.reactionSpeed`、`flameSmoke`、`flameHeat` 配合源的 `fuel` 开启燃烧，`mode: replace` 的源把所在格保持在 `density` 与 `temperature`，`pressureIterations` 设置压力求解迭代次数。`scenemodel.Build` 构建 `Built.SmokeDomains`；`SmokeDomain.SeekTime(t)` 与 `Built.SeekTime(t)` 按固定 `stepRate` 步进，并每 12 步保存检查点，因此回退跳转会恢复最近检查点（或第 0 步）并前推，产生与从零播放到 `t` 逐字节一致的网格。隐藏或禁用的域不参与步进。`scenemodel.Renderer` 仅在域自上一帧步进或主方向光方向变化时重新上传 3D 纹理；当场景含烟雾域而设备 `Device.SupportsTexture3D()` 为 false 时，`NewRenderer` 会直接返回清晰错误。`scenemodel.RenderImage` 支持 `RenderImageOptions.Time`，可在离线渲染前跳转模拟时间。
- **限制与 CPU 开销**：`resolution`（最长轴格数）取值 `[4, 128]`（默认 `32`），总格数 `NX * NY * NZ` 上限 `1,048,576`（`2^20`），`stepRate` 取值 `(0, 240]` Hz（默认 `24`），`substeps` 取值 `[1, 16]`（默认 `1`），`emissionRamp` 允许 `2..8` 个 CSS 颜色，单次跳转上限 `100,000` 步。在 `64^3`（262,144 格）域上，`BenchmarkDomainStep64` 实测单步耗时约 89.7 ms（Ryzen 9 3900X 12 核 24 线程）。

```yaml
- id: fire-source
  y: 0.15
  scaleX: 0.5
  scaleY: 0.3
  scaleZ: 0.5
- id: plume
  y: 1.5
  scaleX: 2
  scaleY: 3
  scaleZ: 2
  smokeDomain:
    resolution: 64          # 4..128（最长轴；总格数 <= 1,048,576）
    stepRate: 24            # 固定步频 Hz，(0, 240]
    substeps: 1             # 1..16
    seed: 7
    boundary: open          # open | closed
    buoyancy: 1.0
    heatBuoyancy: 2.0
    vorticity: 0.3
    dissipation: 0.2
    cooling: 1.5
    pressureIterations: 24  # 1..128
    density: 4
    color: '#9a9a9a'
    anisotropy: 0.0         # [-1, 1]
    fire:
      ignition: 0.6
      emissionRamp: ['#000000', '#ff5a10', '#ffd27a']
    sources:
      - object: fire-source
        shape: sphere       # sphere | box
        mode: add           # add（每秒注入 rate）| replace（保持 density）
        rate: 2
        temperature: 1
        velocity: [0, 0.5, 0]
```

| 之前（仅地面与方向光） | 之后（模拟 2.0 秒的篝火烟雾与火焰域） |
| --- | --- |
| ![添加烟雾域前的篝火场景](../../screenshots/smoke-domains/before.png) | ![添加烟雾域后第 2.0 秒的篝火烟雾与火焰](../../screenshots/smoke-domains/after.png) |

## 液体域

`fluid3d.LiquidDomain` 以 FLIP 方法模拟倾倒、飞溅、河道、瀑布与灌满容器的液体：粒子携带液体及其速度，每一步先把粒子传到 MAC 网格，在网格上施加重力、可选连续表面张力（`SurfaceTension`）、可选涡度约束（`Vorticity`）以及均匀或空间变化隐式黏度（`Viscosity` / `ViscosityField`），以 MIC(0) 预条件共轭梯度求解带自由液面的压力（空气与开放域壁压力为零，固体墙与运动障碍物面遵循无穿透速度），再把网格速度的变化传回粒子，并按 `PICBlend` 混入网格速度。压力求解还会让粒子比初始播撒更密的格子膨胀，让远离液面的稀疏格子收缩，使液体保持体积。坐标是以米为单位的域局部坐标，域范围为 `[-Size/2, Size/2]`。

- **障碍物与运动固体**：`LiquidConfig.Obstacles` 接受静态有符号距离（`ObstacleBox`、`ObstacleSphere`、`ObstacleCapsule`、`ObstacleFunc`）或封闭三角网格（`NewObstacleMesh`），在初始化时采样到网格节点；`LiquidDomain.SetDynamicObstacles` 支持每步更新运动固体，将 `MovingObstacle.VelocityAt`（`RigidObstacle`：`v + omega x r`）传递到固体 MAC 面，并将穿入运动障碍物的粒子沿 SDF 梯度推出并赋予障碍物法向速度。
- **刚体双向耦合（`physics3d.FluidBodyCoupler`）**：`physics3d.NewFluidBodyCoupler` 将动态、运动学与静态 `physics3d.Body` 形状（`Sphere`、`Box`/OBB、`Capsule`、`Cylinder`、`ConvexHull`、`Compound`）栅格化为运动 `fluid3d` 障碍物，并将排开液体体积对应的阿基米德浮力、线/角水动阻力与水流推力确定性地回写到动态刚体（`SyncLiquid`、`ApplyLiquidForces`、`StepLiquid`），自动唤醒浸没的休眠刚体。
- **开放边界与发射源**：`LiquidConfig.Boundaries` 可独立配置六面外壁（`FaceMinX..FaceMaxZ`）为 `BoundaryClosed`（默认）或 `BoundaryOpen`（零 Dirichlet 大气压边界，平滑排出离开域的液体与白水粒子）。`Fill` 在球体或盒体内每个格子播撒 `ParticlesPerAxis`³ 个带抖动的粒子；同一个 `LiquidSource` 传给 `Step` 时是入流，补满覆盖格子并驱动速度，直至达到 `MaxParticles`。
- **次级白水（泡沫、飞沫、气泡）**：启用 `LiquidConfig.Whitewater`（`WhitewaterConfig`）后，在高速浪峰或高涡度区域确定性发射有上限的 `WhitewaterParticle`（`Whitewater()` / `WhitewaterCount()`）：飞沫受重力抛体运动、泡沫沿液面随 `FoamDrag` 漂流、气泡按 `BubbleBuoyancy` 上浮，按 `Lifetime` 过期移除，并纳入 `Snapshot` / `Restore` / `Hash`。
- **声明式场景格式（`liquidDomain`）**：版本 4 场景对象支持 `liquidDomain`（`sceneformat.LiquidDomainDoc`）；`scenemodel.BuildLiquidDomains` 构建运行时 `*scenemodel.LiquidDomain`，支持 `fill`/`inflow` 源节点、场景障碍物节点、检查点 `SeekTime` 与 `CouplePhysics(world)`。
- **液面**：`SurfaceSDF` 由粒子在格子中心写出有符号距离（Zhu 与 Bridson 的粒子平均液面），用于绘制或烘焙网格，`SurfaceVolume` 计算其包围的体积。单元测试中，封闭盒内的溃坝保留全部粒子，2 秒内液面体积与初始值相差不超过 5%。将 `*fluid3d.LiquidDomain` 传入 `mesh3d.MarchingCubes.ExtractLiquidSurface`（或 `ExtractLiquidSurfaceInto`）即可把 `SurfaceSDF` 提取为包住粒子的封闭水密 `mesh3d.Mesh`。
- **确定性与 CPU 并行（`LiquidDomain.Workers`）**：将 `LiquidConfig.Workers` 或 `LiquidDomain.Workers` 设为大于 1 时，求解器使用确定性三色 Z 切片分桶散射加速粒子到网格（P2G）传递（无原子浮点累加，严格保持升序粒子加法顺序），并并行执行外推、重力、黏度、PCG 矩阵向量乘、固定分块内积归约、压力梯度投影、网格到粒子（G2P）、RK2 平流与 `SurfaceSDF`，确保 `Workers=1` 与 `Workers>1` 在任意 `GOMAXPROCS` 下得到逐位相同的粒子、`Hash` 与 `SurfaceSDF`。`Snapshot` 与 `Restore` 保存粒子检查点以便跳转。粒子一个子步内会越过多于一个格子时，该子步继续细分，最多 8 次。
- **可选 GPU 计算（`game/pkg/fluid3d/gpufluid`）**：`gpufluid.NewGPULiquidDomain` 在 WGSL 计算着色器中执行 FLIP/PIC 粒子到网格（定点累加按每轴 `[-64, 64]` m/s 限幅）、重力、两层自由液面速度外推、Jacobi 压力投影、带障碍物 SDF 推出的 RK2 粒子平流与 3D 有符号距离场打包，通过 `CopyBufferToTexture` 零回读地直接写入 `gpu.Dim3D` `FormatRGBA16Float` `Texture()`（`R` = SDF、`G` = 占据率）。GPU 路径通过 `Fill` 初始化粒子，每步传入 `LiquidSource` 流入会返回 `gpu.ErrUnsupported`，隐式黏度与自适应 CFL 子步拆分仅在 CPU `fluid3d.LiquidDomain` 中求解。在不支持计算或 3D 纹理的设备上自动回退至 CPU `fluid3d.LiquidDomain`；`Reset(enc)` 会同步清空粒子与 `Texture()`，`Close()` 幂等。

### Marching Cubes 等值面提取（`mesh3d.MarchingCubes`、`mesh3d.MetaballField`）

`mesh3d.MarchingCubes` 使用无歧义的 Montani-Scateni-Scopigno（1994）查找表（所有内部对角线严格位于体素内部）与逐层共享边去重，从任意 3D 标量场（在 `math3d.AABB` 上按 `i + nx*(j + ny*k)` 索引）提取水密、逆时针绕序的 `mesh3d.Mesh`。通过 `ExtractInto` 或 `ExtractLiquidSurfaceInto` 复用 `MarchingCubes` 实例与目标 `mesh3d.Mesh` 时，稳态运行零堆分配：

```go
var (
	field  mesh3d.MetaballField
	mc     mesh3d.MarchingCubes
	isoBuf mesh3d.Mesh
	vals   []float32
)
bounds := math3d.AABB{Min: math3d.Vec3{X: -1.5, Y: -1.5, Z: -1.5}, Max: math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5}}

field.Reset()
field.AddBall(math3d.Vec3{X: -0.35}, 0.4, 1)
field.AddBall(math3d.Vec3{X: 0.35}, 0.4, 1)
vals, err = field.Evaluate(24, 24, 24, bounds, vals)
err = mc.ExtractInto(&isoBuf, 24, 24, 24, vals, bounds, mesh3d.MarchingCubesOptions{
	IsoLevel:      1,
	InsideGreater: true,
	GenerateUVs:   true,
})
```

- **符号约定与着色**：默认 `InsideGreater: false` 将 `< IsoLevel` 视为内部（有符号距离场约定，匹配 `|p| - r` 与 `fluid3d.LiquidDomain.SurfaceSDF`）；`InsideGreater: true` 将 `> IsoLevel` 视为内部（元球/密度场约定）。默认在索引顶点上输出平滑中心差分梯度法线（网格边界使用单侧差分，零梯度自动回退为面积加权面法线）；设置 `FlatNormals: true` 输出非索引平面着色三角形，`GenerateUVs: true` 生成三平面 `[0, 1]` UV，传入 `Colors`（`[]math3d.Vec4`）可插值写出 `Mesh.LinearColors`。
- **元球与隐式场构建器**：`mesh3d.MetaballField` 提供 `Reset`、`AddBall`、`AddCapsule`、`AddBox`、`AddPlane` / `AddPlaneX` / `AddPlaneY` / `AddPlaneZ`、`Evaluate` 与 `EvaluateWithColors`，支持负强度挖空与稳态零堆分配。
- **液面网格提取**：`MarchingCubes.ExtractLiquidSurface` 与 `ExtractLiquidSurfaceInto` 采样 `fluid3d.LiquidDomain.SurfaceSDF` 并在六面外边界补齐一层外部体素，使贴近域壁的液体在 `[-Size/2, Size/2]` 处干净封闭为水密 `mesh3d.Mesh`。

## 场景光源阴影与投影纹理设置

场景光源可包含 `shadow.bias`、`normalBias`、`opacity`（取值 `[0, 1]`）、`softness`、`cascades`（取值 `[0, 4]`）与 `maxDistance`，以及 `fade.begin`、`fade.length`、`fade.shadow` 和聚光灯或点光源使用的 `projector` 投影纹理（以项目根目录为起点、用斜杠分隔路径）。点光和聚光灯的强度会根据活动相机距离从 `begin` 到 `length` 使用 smoothstep 淡出。`length` 为零时在 `begin` 处立即关闭，`shadow` 控制阴影淡出距离，省略时跟随 `begin` 且不会晚于光源。方向光拒绝 `fade`。解析器会拒绝方向光和面光源设置投影纹理。解析时会拒绝负数、非有限值或超出范围的值，并指出出错的字段。`scenemodel.Renderer` 会读取 `bias`、`normalBias`、`opacity`、`softness`（作为 PCF 采样间距）、`cascades`（通过 `CascadedShadowMap`）、`maxDistance`、`fade` 与 `projector`（[场景模型](scenemodel.md#阴影设置)）。

`SpotLight.Projector`（以及集群聚光灯的 `ClusterLight.Projector`）可绑定一张 2D sRGB `*GPUTexture` 投影纹理，采用线性过滤与边缘钳制采样，并通过可选的 `SpotLight.Up` / `ClusterLight.Up` 确定纹理绕 `Direction` 的朝向（右轴为 `Direction × Up`，上轴跟随垂直于 `Direction` 投影后的 `Up`；零值、非有限值或与 `Direction` 共线时回退为 `(0, 1, 0)`，当 `|unitDir.Y| > 0.99` 时回退为 `(0, 0, 1)`，与 `SpotShadowViewProj` 一致，而锥角衰减与阴影贴图忽略 `Up`）。`PointLight.Projector`（以及 `ClusterLightPoint` 的 `ClusterLight.Projector`）可绑定单图立方体贴图布局（`6x1` 或 `1x6` 条带，按 `+X, -X, +Y, -Y, +Z, -Z` 排列；`4x3` 水平十字或 `3x4` 垂直十字）的投影纹理，也可通过 `UploadPointCookieCubemap`、`UploadPointCookieFaces` 或面向 ANSI/IESNA LM-63 `.ies` 配光文件的 `UploadPointCookieIES` 上传（`scenemodel.Build` 也直接在点光源上接受 `.ies` 路径），并由 `PointLight.Rotation` / `ClusterLight.Rotation`（零值默认单位四元数）确定世界空间朝向。上传投影纹理时需设置 `TextureUpload.Projector`，它会保留基础层级的 CPU 副本供图集打包与 CPU 参考实现采样；未设置该选项上传（或点光源尺寸不符立方体布局）的投影纹理会被光源校验拒绝，其他纹理不保留这份副本。`GPULightBuffer` 与 `ClusteredLightSystem` 将最多 `MaxSpotLights`（8）张不同的聚光灯投影纹理打包到共享的 4×2 sRGB 图集纹理中（默认瓦片边长 `DefaultCookieTileSize` 为 256，可通过 `LightBufferOptions.CookieTileSize` 与 `ClusterConfig.CookieTileSize` 配置为 `[MinCookieTileSize, MaxCookieTileSize]` 内的 2 的幂），并在存在点光源投影纹理时按需在同一图集下方扩展最多 `MaxPointCookieSlots`（8）条 6×1 立方体贴图行，跨帧缓存已打包瓦片，未修改的纹理不会在重复更新时重新上传。任一类不同投影纹理数量超出上限都会返回包装 `ErrInvalidLight` 的错误。在 WGSL（`LightWGSL` 及集群辅助函数）中，`sample_spot_cookie` 用 `SpotCookieViewProj`（按 `Up` 定向、视场角为 `2 * OuterConeAngle` 的正方形透视投影）投影 `world_pos`，`sample_point_cookie` 用点光源逆世界旋转将 `normalize(world_pos - light_pos)` 变换到局部标准立方体面 UV，并映射到带半纹素内缩的图集矩形以防止双线性过滤跨面渗色，再将采样 RGB 乘入光源线性辐照度（无投影纹理的光源渲染结果逐比特不变）。`EvaluateSpotCookie`、`EvaluatePointCookie`、`ShadePoint` 与 `ShadeClusteredPoint` 提供一致的 CPU 参考实现。

## 场景后处理设置

环境文档可设置 `glow`、`ssao`（`radius`、`intensity` 取值 `[0, 4]`、`samples` 为 `0` 或取值 `[4, 16]`）与 `antialiasing`（`none`、`fxaa`、`msaa2x`、`msaa4x`），相机文档可设置 `dof.focusDistance`、`focusRange`、`maxBlur`、`fStop` 与 `focusObject`。解析时会拒绝负数、非有限值、越界值和未知的抗锯齿模式，并附带字段路径错误。`scenemodel.Build` 会把 `glow` 解析到 `Environment.Bloom` 与 `Environment.HasBloom`（省略的 `intensity`、`threshold`、`softKnee` 与为 0 的 `radius` 取 `DefaultBloomConfig` 的默认值，显式写出的 `intensity`、`threshold`、`softKnee` 为 `0` 会原样保留；`Environment.ForQuality` 会在 `quality.Preset.AllowBloom()` 为 false 的预设如 `quality.Low` 上关闭泛光）。当 `Environment.HasBloom` 为真（且 `RendererOptions.LinearOutput` 为 false）时，`scenemodel.Renderer.RecordScene`、`scenemodel.PostTarget` 与 `scenemodel.RenderImage` 会将场景绘制到 HDR 目标，在解析后的 HDR 颜色上运行 `BloomPass`，再经由 `ToneMapPass` 做一次色调映射（支持 MSAA 与局部雾体积；未设置 `glow` 的场景保持原有单通道路径不变）。材质文件的 `emissive` 颜色每通道最大为 1.0，因此普通 `emissive` 表面需要 `threshold <= 1`；高于 1.0 的 HDR 自发光来自 `emissiveMap.strength > 1` 或 glTF `KHR_materials_emissive_strength`（[场景模型](scenemodel.md#泛光与辉光)）。`scenemodel.Build` 将 `environment.ssao` 解析为 `Built.Environment.SSAO` / `HasSSAO`（从 `DefaultSSAOConfig` 出发，`preset.Effects` 为 false 时由 `Environment.ForQuality` 关闭），`scenemodel.Renderer.RecordDepthPrepass` 会录制不透明深度预通道（遵循 alpha 遮罩裁剪、alpha-hash 抖动、面剔除与深度写入状态）并运行 `SSAOPass.ComputeAO`，使光照片元仅压暗环境光与探针/天空 IBL（`scenemodel.RenderImage` 会自动调用；自定义渲染循环可显式调用 `RecordDepthPrepass` 启用，见[场景模型](scenemodel.md#屏幕空间环境光遮蔽ssao)）。所选相机的 `dof.maxBlur` 或 `dof.fStop` 大于 0 时，`scenemodel.RenderImage` 会应用它的景深：以 `FormatDepth32Float` 存储场景深度，并以单采样运行 `DepthOfFieldPass`，在 HDR 路径上于泛光和色调映射之前运行。`maxBlur` 的单位是输出像素半径，省略的 `focusDistance` 与 `focusRange` 取 `DefaultDepthOfFieldConfig` 的 5 和 2，启用景深时使用 MSAA 会被拒绝。自行录制通道的调用方可用 `scenemodel.Camera.DepthOfField` 与 `Built.ActiveDepthOfField` 解析配置（[场景模型](scenemodel.md#景深)）。`scenemodel` 会把 `antialiasing` 解析为 `Built.Environment.Antialiasing`，由调用方创建相应的渲染目标，并把它的采样数传给 `RendererOptions.SampleCount`（[场景模型](scenemodel.md)）。

## 色彩分级、LUT、自动曝光与 SSR

`ToneMapPass` 与 `ApplyToneMap` 应用可选的 `ColorAdjust` 调色：在色调映射之前执行线性空间 CAT02 LMS 白平衡（`Temperature` 与 `Tint` 取值 `[-1, 1]`，`WhiteBalanceLMSCoeffs`、`ColorAdjust.ApplyLinear`），在色调映射算子之后执行 `Brightness`、`Contrast`、三路色彩平衡 `Lift`（`[-1, 1]`）、`Gamma`（`[-1, 1]`）、`Gain`（`[-1, 4]`）、`HueShift`（角度，取值 `[-180, 180]`）、`Saturation`、`LUT` 与 `LUTStrength`（`ColorAdjust.Apply`）。零值 `ColorAdjust` 为精确恒等无操作（`Temperature`、`Tint`、`Lift`、`Gamma`、`Gain` 与 `HueShift` 均以零为中性值）；若需显式传入 `0`（例如用 `Saturation: 0` 输出灰度），可设置 `Enabled: true` 或从 `DefaultColorAdjust()` 出发。由于 NSGo 尚未提供 3D 纹理（nsgo-dev/nsgo#2655），LUT 以水平 2D 条带形式上传（`N` 张 `N×N` 切片横向拼排，总宽 `N×N`、高 `N`，通过 `UploadLUTImage` 或 `UploadCubeLUT` 以无 mipmap 的线性 `FormatRGBA8Unorm` 上传），并在 `ToneMapWGSL` 中手动做三线性切片插值。`ParseCubeLUT` / `LoadCubeLUT` 解析 Adobe `.cube` 文本 3D LUT（`LUT_3D_SIZE` 位于 `[2, 65]`，支持 `DOMAIN_MIN`、`DOMAIN_MAX`、`TITLE` 与 `#` 注释），`Parse3DLLUT` / `Load3DLLUT` / `Load3DLLUTFS` 解析 Autodesk/Lustre `.3dl` 文本 3D LUT（支持 `17^3`、`33^3`、`65^3` 及通用 `N^3`，支持 `#` 注释、可选 `3DMESH` / `Mesh <inPower> <outBits>` 头、可选 1D 输入网格行、10/12/16 位整数缩放，并将蓝轴最快的存储顺序准确转置为 `*CubeLUT` 的红轴最快顺序）；两者均通过 `CubeLUT.StripImage` 转换为 2D 条带：边长超过 `MaxLUTStripSize`（64）的立方体会被重采样到 64 点，使条带宽度不超过 WebGL 2 与 OpenGL ES 3.0 上的 4096 像素，高度超过 64 的条带图像会被拒绝（`IdentityLUT(size)` 保持输出与原图误差在 `1/255` 以内）。

`AutoExposurePass` 通过纯片元的 `64×64 -> 1×1` 二次幂 mip 链计算场景对数平均亮度（不使用计算着色器或 WGSL `log2`/`exp2` 内建函数，可在 WebGL 2、OpenGL ES 3.0 与 `nsgotest.NoGPUCompute` 上一致运行），并在驻留 GPU 的 `1×1` 乒乓 `FormatRGBA8Unorm` 目标上随时间平滑适应曝光（`MinEV`、`MaxEV`、`Speed`、`Scale`，由 `AutoExposurePass.Apply` 驱动）。将其传入 `ToneMapOptions.AutoExposure` 即可在 GPU 上直接应用自适应曝光，稳态零堆分配且无 CPU 回读卡顿；需要数值 EV 时可用 `ReadState` / `ReadStateAsync` 读取 `1×1` 状态，场景切换时可用 `Reset` / `ResetToEV` 重置或指定初始 EV。

`SSRPass`（同时集成在 `PostStack3D` 的第 2 阶段，位于 `SSAO` 之后、`DepthOfField` 之前，`GPUTimer` 标签为 `"post.ssr"`）在视图空间沿反射方向对深度缓冲执行纯片元步进光线行进与二分细化（`MaxSteps`、`BinarySteps`、`Stride`、`MaxDistance`、`DepthTolerance`、`FadeIn`、`FadeOut`、`RoughnessCutoff`、`Intensity`、`HalfRes`、`RoughnessBlur`）。默认从深度缓冲重建视图空间法线，也可绑定可选的视图空间法线+粗糙度贴图（`ApplyWithNormals` / `PostStack3D.SetSSRNormalTexture`），自动跳过粗糙度不低于 `RoughnessCutoff` 的表面，并在未命中或屏幕边缘平滑回退到场景颜色与反射探针。设置 `HalfRes: true` 会在半分辨率预乘目标上执行光线步进并以双线性插值合成回全分辨率画面（降低 75% 步进像素开销），设置 `RoughnessBlur > 0` 会启用随命中距离与表面粗糙度缩放的 6-tap 屏幕空间各向异性 GGX 光泽反射核。

### 可组合后处理管线（`PostComposer`、`PostPass`、`ShaderPass`、`LensPass`）

`PostComposer` 基于 `PostPass` 接口（`Name`、`Enabled`、`SetEnabled`、`RequiredInputs`、`Resize`、`Execute`、`Close`）提供可扩展的有序 3D 后处理管线，支持按需懒分配 HDR（`FormatRGBA16Float`）与 LDR（`FormatRGBA8Unorm`）乒乓目标、按需分配的上一帧历史缓冲（仅在存在启用阶段请求 `PostInputPrevColor` 时分配与复制）、逐阶段 `GPUTimer` 与 `FrameCapture` 埋点、运行时增删重排（`AddPass`、`InsertPass`、`RemovePass`、`RemovePassByName`、`MovePass`、`Clear`），以及全套内置阶段适配器（`SSAOPostPass`、`SSRPostPass`、`DepthOfFieldPostPass`、`BloomPostPass`、`AnimeComposerPass`、`AutoExposurePostPass`、`ToneMapPostPass`、`FXAAPostPass`）：

- **自定义 WGSL 全屏通道（`ShaderPass`）**：支持基于 `PostShaderHeaderWGSL` 自动包装的简洁 `FragmentBody` 模式（第 0 组内置 `post_frame` 相机/屏幕/时间 uniform 以及 `src_color`、`depth_tex`、`normal_tex`、`velocity_tex`、`prev_color`；第 1 组自定义 `params` uniform 块与可选 `ExtraTextures`）或完整 WGSL `Source` 模式。动态偏移 uniform 环形缓冲（`SetUniforms`、`SetUniformFloat4`、`WriteUniforms`、`SetShaderPassParams[T]`，在 `BeginFrame` 中重置）保证同一编码器内多次绘制互不覆盖且稳态零额外分配，按目标格式缓存管线使其可自由置于 `ToneMapPostPass` 之前或之后。
- **原生 GPU 镜头效果（`LensPass`、`LensConfig`）**：将 Brown-Conrady 径向桶形/枕形畸变、径向色差、平滑暗角与确定性整数安全胶片颗粒融合在单个可移植 WGSL 通道中，像素输出与 `pkg/postfx` 参考实现保持一致（并正确处理硬件 sRGB 目标以避免双重伽马）。`scenemodel.PostTarget` 与 `scenemodel.ImageRenderer` 通过 `PostComposer` 统一调度泛光、自动曝光、色调映射、景深与 `Environment.Lens`（`PostTarget.Composer`、`PostTarget.Execute`、`PostTarget.HasLens`、`ImageRenderer.SetLensFrame`），消除逐帧重建通道开销。

环境文档（`version: 4`）支持声明 `adjustments`（`brightness`、`contrast`、`saturation`、`temperature`、`tint`、`lift`、`gamma`、`gain`、`hueShift`、`lut`、`lutStrength`）、`autoExposure`（`enabled`、`minEV`、`maxEV`、`speed`、`scale`）与 `ssr`（`enabled`、`maxSteps`、`fadeIn`、`fadeOut`、`depthTolerance`、`roughnessCutoff`）。`scenemodel.Build` 会将它们解析到 `Environment`（通过 `LUTResolver` / `Assets` 加载 `.cube`、`.3dl` 与条带图像 LUT），`refs` 追踪并重写 `environment.adjustments.lut`，`assetcheck` 校验引用的 `.cube`、`.3dl` 与条带 LUT 文件，而 `Environment.ForQuality(preset)` 会在 `quality.Low` 下关闭 SSR 与自动曝光（对应 `quality.Preset.AllowSSR` 与 `AllowAutoExposure`）。`autoExposure` 同时省略 `minEV` 与 `maxEV` 时在 `[-4, 4]` 范围内自适应，`ssr.maxSteps` 必须为 `0` 或位于 `[4, 128]`。`scenemodel` 通过 `scenemodel.PostTarget` 应用 `environment.adjustments` 与 LUT，并通过 `scenemodel.Renderer.RecordPost`（`scenemodel.RenderImage` 与编辑器 3D 视口均自动调用）借助不透明表面的深度测试视图空间法线+粗糙度通道绘制 `environment.ssr`；SSR 要求单采样渲染器（`SampleCount` / `MSAA` 为 1），在默认直接路径上作用于显示编码颜色，在启用 `LinearOutput` 与 `PostTarget` 时则于色调映射之前的线性 HDR 空间运行（[场景模型](scenemodel.md#屏幕空间反射)）。`scenemodel.PostTarget` 在色调映射之前应用 `environment.autoExposure`，`RenderImage` 每帧直接收敛，`Renderer` 则按 `AdvanceAutoExposure` 推进的时间自适应（[场景模型](scenemodel.md#自动曝光)）。

| 前（固定 ACES 色调映射，无 SSR 与调色） | 后（光滑地面 SSR 反射、自动曝光与 `.cube` LUT 调色） |
| --- | --- |
| ![使用固定 ACES 色调映射的光滑地面场景](../../screenshots/render3d-grading-ssr/before.png) | ![同一场景加上屏幕空间反射、自动曝光与 LUT 调色](../../screenshots/render3d-grading-ssr/after.png) |

| 前（全分辨率单点镜面 SSR，`HalfRes: false`，`RoughnessBlur: 0`） | 后（半分辨率预乘 SSR + 各向异性 GGX 光泽反射核，`HalfRes: true`，`RoughnessBlur: 0.95`） |
| --- | --- |
| ![湿润路面上全分辨率单点镜面硬反射](../../screenshots/render3d-ssr-halfres-aniso/before.png) | ![同一湿润路面开启半分辨率预乘 SSR 与各向异性 GGX 粗糙度模糊后的漫射光泽倒影](../../screenshots/render3d-ssr-halfres-aniso/after.png) |

## 程序化与物理天空

天空文档除 `color`、`gradient` 与 `hdr` 外还支持 `procedural` 与 `physical` 类型，可设置 `top`（CSS 颜色，默认 `"#3d6194"`，其他类型会拒绝）、`horizon` 与 `ground`（适用于 `gradient` 与 `procedural`，默认 `"#a8b8c7"` 与 `"#2b2b2e"`）、`horizonCurve`（默认 `0.15`）、`rotation`、`update`（`automatic`、`incremental`、`everyFrame`）、`radianceSize`（取值 `[16, 2048]`）、`sunDiskScale`，以及仅限 `physical` 天空的 `atmosphere`。对于 `hdr`，`radianceSize` 控制可见天空立方体面的尺寸；省略时，渲染器使用全景图宽度的四分之一并限制在 `[16, 1024]`。`rotation` 是按固定 X、Y、Z 轴排列的弧度值，组合顺序为 `Rz * Ry * Rx`。`scenemodel` 在烘焙 gradient、HDR、procedural 与 physical 立方体贴图时使用其逆旋转采样源，因此天空盒、漫反射辐照度与镜面预过滤会一起转动；`lightbake` 也按同一旋转转动其解析渐变天空，并对 `hdr`、`procedural` 与 `physical` 天空采样烘焙后的 `SkyCubemap`，使烘焙的光照贴图与探针保持一致。颜色天空与方向无关。解析时会拒绝未知的更新模式、超出范围的尺寸以及负数或非有限值。

`scenemodel.Build` 在构建完场景物体后，用 `render3d.ProceduralSkyHDRCubemap` 将 `procedural` 天空在 CPU 上一次性烘焙为线性 HDR 立方体贴图（指定 `radianceSize` 时使用该边长，否则默认 `128`）。每个纹素方向先乘以 `rotation` 的逆旋转，再以权重 `clamp(1 - pow(1 - |d.y|, 1/horizonCurve), 0, 1)` 在上半球从 `horizon` 过渡到 `top`、在下半球从 `horizon` 过渡到 `ground`。当 `sunDiskScale > 0` 且场景存在可见且启用的方向光时，沿第一个可见方向光构建时世界 `-Z` 的反方向（`-SunDir`）在上半球叠加一个带柔和外缘并在地平线处裁剪的 HDR 太阳圆盘（含 `temperature` 的线性光色乘以强度，角半径为 `1.5° * sunDiskScale` 并限制不超过 `pi`；之后移动方向光不会重新烘焙天空）。基于图像的光照沿用渐变天空规则：`iblIntensity` 默认为 `0`，设置正值时基于烘焙好的立方体贴图计算球谐漫反射辐照度与预过滤镜面贴图（`radianceSize > 128` 时 IBL 上限为每面 128 像素）。

`scenemodel.Build` 在构建完场景物体后，用 `render3d.PhysicalSkyHDRCubemap` 将 `physical` 天空烘焙一次：这是一次确定性的 CPU 积分，计算单次 Rayleigh 散射与 Mie 散射（Henyey-Greenstein 相位函数），并可选计算臭氧吸收。默认是地球的天空（海平面 Rayleigh 系数，标高 8 km；Mie 散射系数为每米 21e-6，标高 1.2 km，g = 0.76；无臭氧），观察者位于半径 6360 km 的星球地面上方 1 m，大气层厚 60 km。`atmosphere` 块可以修改其中任意一项，省略的字段保持地球的值：`planetRadius`、`atmosphereHeight` 与 `observerAltitude` 以米为单位，`rayleighScattering` 与 `ozoneAbsorption` 是每米的线性 RGB 系数，`mieScattering` 以每米为单位，`rayleighScaleHeight` 与 `mieScaleHeight` 以米为单位，另有 `mieG`。长度必须是有限正数，系数必须是有限非负数，`mieG` 必须在 (-1, 1) 之间；臭氧层在 `atmosphereHeight` 的 5/12 处最浓，向上向下各经过其四分之一的高度减到零。`observerAltitude` 越高，天顶越暗，星球的地平线越往水平线以下沉，二者之间是被照亮的大气边缘；高于 `atmosphereHeight` 时，这道边缘之上是漆黑的太空。太阳取第一个可见且启用的方向光：从与光照方向相反的方向照来，颜色为光源颜色乘以强度；没有方向光的场景使用强度为 1 的白色太阳，位于 -Z 方向、地平线以上 45 度。结果写入 `Environment.SkyCubemap`，渲染器把它画成天空盒，光照贴图烘焙器也会采样它；除非 `iblIntensity` 为 0，它还是基于图像的光照的来源。与 `hdr` 天空一样，物理天空的 `iblIntensity` 默认为 1。`radianceSize` 设置立方体贴图的面尺寸（为 0 时取 32）；`rotation` 以弧度绕 X、Y、Z 轴旋转整个天空（包括太阳），顺序与物体的 `rotX`、`rotY`、`rotZ` 相同；`sunDiskScale` 绘制带临边昏暗的太阳圆盘，0 表示隐藏，1 表示真实的 0.53 度圆盘。地平线以下的地面反照率为 0.2 的灰色，由太阳以及观察者正下方那一点的天顶天空照亮；但如果太阳在某处地面自身的地平线以下太深，使其上方的大气都落在星球的阴影里，那里就得不到天空光。`top` 与 `horizonCurve` 属于程序化天空，烘焙会忽略它们，也会忽略 `update`：构建之后移动太阳不会重新烘焙天空。由于只计算单次散射，天空会比按阳光照射表面曝光的照片暗一些，太阳落下后天空会变黑。

| 正午 | 日落 |
| --- | --- |
| ![#3228 复现场景在正午的物理天空下](../../screenshots/render3d-physical-sky/noon.png) | ![太阳刚好位于地平线上方时的同一场景](../../screenshots/render3d-physical-sky/sunset.png) |

## GPU 调试分组、帧捕获与实时资源列表

`render3d` 的每个渲染通道与绘制分组都会通过 NSGo GPU 调试分组（`PushDebugGroup`/`PopDebugGroup`）打标，让 Xcode、RenderDoc 与 WebGPU 抓帧清晰区分阴影、天空盒、不透明/透明几何体、多视口与后处理阶段，且在发布构建中零运行时开销。

将 `*render3d.FrameCapture` 附加到 `ViewportRenderer.SetFrameCapture`、`PostStack3D.SetFrameCapture` 或 `scenemodel.Renderer.SetFrameCapture`（或直接调用 `scenemodel.Renderer.CaptureFrame`）即可逐通道、逐绘制捕获单帧：

- `FrameCapture.Arm(FrameCaptureOptions{MaxDraws: k})` 会记录每个通道（`CapturedPass`）及每条绘制调用（`CapturedDraw`：对象 ID/名称、网格、材质、着色器、关键字、管线键、混合与深度状态、实例数与三角形数）；当 `k > 0` 时在第 `k` 次绘制后停止执行（"绘制至此处"）。
- `FrameCapture.FinishFrame(dev)` 会通过 `Device.ReadTexture` 回读缩小的通道目标 PNG 缩略图（支持普通颜色、HDR float16 与 depth32 深度图）并快照 `render3d.Resources()`。
- `render3d.Resources()` 按 `Bytes` 降序确定性返回所有存活的 GPU 纹理、缓冲与管线（`GPUResourceTexture`、`GPUResourceBuffer`、`GPUResourcePipeline`，含 `Label`、`Kind`、`Bytes`、`Format` 与 `Owner`）。`render3d.ResourceSummary()` 以 O(1) 零分配返回实时 `GPUResourceSummary` 计数（`TextureCount`、`BufferCount`、`PipelineCount`）与字节总计，并与 `ResourceSummaryFromList(Resources())`、`ResourceTotals()` 保持一致；`Queue.Build` 与 `Queue.BuildWithOcclusion` 使用同一套实时计数器填充 `RenderStats.TextureCount`、`BufferCount`、`PipelineCount`，并在未手动覆盖时填充 `TextureBytes` 与 `BufferBytes`。
- 在 `-tags release` 构建下，`FrameCapture` 编译为零开销空操作（`FrameCaptureEnabled() == false`）。编辑器性能分析器的帧调试标签与 `game_frame_capture` MCP 工具见 [gamedebug](gamedebug.md)。

## 逐对象阴影模式、光源剔除掩码、可见范围与在屏追踪

`DrawItem` 支持逐对象的 `Shadow`（`ShadowOn`、`ShadowOff`、`ShadowDoubleSided`、`ShadowOnly`）、`Layer`（位掩码，零值默认为 `scene3d.LayerDefault`）、`ExtraCullMargin`、`SkipOcclusion` 与 `Visibility`（`VisibilityRange`）：

- **阴影投射模式**：`Queue.Build` 在主颜色通道中跳过 `ShadowOnly` 条目，而 `Queue.BuildShadowCasters(lightViewProj, shadowMask, items)` 与 `ShouldCastShadow(item, shadowMask)` 会保留匹配光源 `ShadowMask` 的 `ShadowOn`、`ShadowDoubleSided` 与 `ShadowOnly` 投射体。`DirectionalShadowMap`、`SpotShadowMap` 与 `PointShadowMap` 提供 `DrawCasterWithMode(pass, mesh, model, mode)`，对 `ShadowDoubleSided` 切换到双面（`gpu.CullNone`）阴影管线、跳过 `ShadowOff`，并把 `model` 行列式为负的投射体按顺时针正面绘制。这些阴影贴图和 `SpotShadowAtlas` 的 `DrawCasterWithWinding(pass, mesh, model, mode, mirrored)` 改由 `mirrored` 决定绕序，用于顶点本身带有 `model` 看不出的镜像的投射体，例如在 CPU 上用镜像关节蒙皮的网格。
- **镂空投射体**：`DirectionalShadowMap`、`CascadedShadowMap`、`SpotShadowMap`、`SpotShadowAtlas` 与 `PointShadowMap` 的 `DrawCutoutCaster` 绘制 alpha 遮罩或 alpha 哈希投射体，光线会像主通道显示的那样穿过它的镂空处。`ShadowCutout` 携带基础色纹理与采样器、alpha、截断值、哈希、UV 变换（包括旋转）和三平面映射；`*GPUColoredMesh` 投射体还会乘以顶点 alpha。哈希按阴影贴图纹素计算，图案固定在光源上，alpha 为 0.5 的哈希投射体约让一半光线通过。采样纹理的管线在阴影贴图的第一个镂空投射体时创建；`DrawCaster` 对不透明投射体仍使用只有顶点阶段的管线。
- **光照与阴影剔除掩码**：`DirectionalLight`、`PointLight`、`SpotLight` 与 `ClusterLight` 携带 `LightMask`（灯光组光源还携带 `ShadowMask`），零值默认等同于 `scene3d.LayerAll` 以保持向后兼容。`LightUniforms`、`ClusterLightGPU`、`PBRDrawUniform` 与 `Material` 将掩码与绘制图层打包为 `u32` 位掩码，在 `LitPBRWGSL`、集群/阴影/扩展材质着色器以及 CPU 参考实现（`ShadePointLayered`、`ShadeClusteredPointLayered`）中一致求值。
- **带迟滞与屏幕门抖动淡出的可见范围**：`VisibilityRange{Begin, End, BeginMargin, EndMargin, Fade}` 在 `Queue.BuildWithOcclusion` 中按相机距离执行剔除（零值表示无限制；`Validate` 拒绝负数、非有限值或 `End < Begin`，`Evaluate` 对非有限距离安全剔除）。当 `Fade` 为 `VisibilityFadeDisabled` 时，`BeginMargin` 与 `EndMargin` 为非零 `ID` 条目提供迟滞死区；为 `VisibilityFadeSelf` 或 `VisibilityFadeDependencies` 时，`ResolvedDraw.Fade` 平滑过渡，片元着色器应用 4x4 Bayer 屏幕门抖动（`VisibilityDitherThreshold`、`VisibilityDitherKeep`、`VisibilityDitherKeepInverted`），同时保持不透明排序与深度写入不变。在 `ResolvedDraw`、`PBRDrawUniform` 或 `Material` 上开启 `InvertDither` 会置位 `visibility.y` 的第 31 位（`0x80000000`），以精确互补的 Bayer 阈值实现无孔洞 LOD 交叉淡入淡出，并与 `VisibilityRange` 淡出无重叠组合；`ResolvedDraw.LODSecondary` 标记这类交叉淡入淡出的第二个绘制。用于 HLOD 交接时，`VisibilityRange.LinkedTo(parent)` 让被代理替换的对象以代理的淡入区间作为自己的淡出区间，`DrawItem.VisibilityOrigins` 让这两个区间都从代理包围盒中心量距离；`VisibilityFadeDependencies` 条目在淡入区间内获得 `InvertDither`，恰好保留淡出条目丢弃的像素。自定义 WGSL 材质调用 `visibility_dither_discard(pbr_draw.visibility.y & 65535u, pbr_draw.visibility.y, in.clip.xy)` 即可应用同样的抖动（`VisibilityDitherWGSL`，源码未声明时自动前置）；带 `DrawLayout` 的 Kage 材质会自动应用。
- **在屏可见性追踪**：`Queue.Visible(id)` 查询条目是否在最近一次构建中存活，`VisibilityTracker` 跨帧比对可见 ID（`UpdatePlan`、`UpdateIDs`、`Entered`、`Exited`、`Visible` 以及防重入的 `Dispatch`），稳态下零堆分配。

## 大场景空间合批（`SplitMeshSpatialXZ`、`StaticDepthGrid`、`StaticShadowGrid`、`VisibleByScreenRatio`）

- **空间网格分块**：`SplitMeshSpatialXZ(mesh, localMin, localMax, cellSize, minTris)` 将大跨度的合并城市/地形网格按 XZ 单元格确定性地拆分为紧凑 AABB 的 `SpatialMeshChunk`（保留 `Normals`、`UVs`、`Colors`、`Tangents`、`UV2s` 等可选顶点属性），使视锥裁剪能剔除屏幕外几何体且保持小网格不变。
- **预合并静态阴影单元格**：`BuildStaticShadowGrid(cx, dev, sources, cellSize, retained)` 将静态阴影投射体按确定性顺序预合并到世界空间 XZ 仅深度单元格（`StaticShadowGrid`），`DrawCascade` 执行视锥裁剪并以单位矩阵提交（每帧零 uniform 写入），不再使用时调用 `Close` 释放单元格 GPU 缓冲。
- **预合并静态深度单元格**：`BuildStaticDepthGrid(cx, dev, sources, opts)` 将 `StaticDepthSource` 网格（`Mesh`、`World`；零值 `World` 视为单位矩阵）烘焙到同样的仅含位置的世界空间 XZ 单元格，供任意仅深度通道使用，例如深度预通道或自定义阴影贴图。`StaticDepthGridOptions` 设置 `Label`（单元格网格调试标签前缀）、`CellSize`（`<= 0` 时为 64）、`Retained`、`MinTriangleArea`（跳过世界空间面积小于该值的三角形，例如对深度没有贡献的倒角和装饰）以及 `WorldBounds`（只保留质心位于该 AABB 内的三角形；空 AABB 保留全部）。`StaticDepthGrid.ForEachVisible(viewProj, frustumNO, fn)` 对单元格做视锥裁剪，并对每个可见的 `StaticDepthCell`（`Mesh`、`TriCount`、`WorldMin`、`WorldMax`）调用 `fn`；投影的裁剪空间 Z 为 `[-1, 1]`（`PerspectiveNO`、`OrthoNO`）时 `frustumNO` 传 true，为 `[0, 1]` 时传 false。`fn` 返回 true 的单元格计入返回的绘制次数和三角形数。另有 `CellCount`、`TriCount`、`Valid` 和 `Close`。`FilterStaticDepthSources(sources, filter)` 把 `StaticBatchSource` 条目转换为深度源，只保留具备全部 `RequireFlags` 位、不含任何 `ExcludeFlags` 位、`Pipeline` 不在 `ExcludePipelines` 位掩码（`1 << pipeline`）中、且世界空间 AABB 对角线不短于 `MinBoundsDiag` 的条目。`StaticShadowGrid` 是 `StaticDepthGrid` 的薄封装，其 `DrawCascade` 把可见单元格提交给 `CascadedShadowMap`。
- **屏幕占比距离剔除**：`VisibleByScreenRatio(center, radius, eye, minRatio, minDist)` 为小道具与植被提供轻量的屏幕占比距离剔除。

## 自发光网格空间聚类光源提取与预算筛选

当夜景或室内场景以自发光静态网格（而非显式点光源节点）制作路灯、灯笼、招牌与亮灯窗户时，`ExtractEmissiveClusterLights` 与 `EmissiveLightSelector` 可将其直接转换为供 `ClusteredLightSystem` 使用的标准 `ClusterLight` 光源：

- **面积加权三维体素聚类**：`ExtractEmissiveClusterLights(sources, opts)` 按 Rec.709 线性亮度阈值 `MinLuminance` 过滤 `EmissiveMeshSource`，按 `(Category, gx, gy, gz)` 空间体素（`CellSize` 及可选 `CellSizeY`）确定性合并相邻发光三角面，对具有明确朝向的发光面沿面积加权法线向外偏移 `NormalOffset` 以避免墙面共面自遮挡（双面招牌与全向灯笼法线相消时保持几何中心不偏移），并自动推导点光源色度、面积加权强度（限制在 `[MinIntensity, MaxIntensity]`）、作用半径 `Range`（限制在 `[MinRange, MaxRange]`）与 `Pinned` 标记。
- **逐帧重要性预算筛选**：`EmissiveLightSelector.Select(dst, clusters, params)`（或单次调用 `SelectBudgetedClusterLights`）支持 `GlobalScale` 与按类别动态调光的 `CategoryScale`（`<= 0` 自动关闭该类别回路，如白天熄灭的楼层灯光），对非 `Pinned` 光源执行 `MaxDistance` 裁剪，优先保留 `Pinned` 主体地标光源不被近景路灯挤占预算，叠加 `NearBoostDistance` 近景提权，在稳态零堆分配下筛选出得分最高的前 `MaxLights` 盏 `ClusterLight`。

## 静态大世界 Mega-Buffer 合批、材质调色板与多级剔除

针对包含数千个形状各异的静态网格与数百种 PBR 材质的大规模 3D 场景（常规硬件实例化无法合并不同形状或不同材质的物体），`BuildStaticMegaBatch` 与 `StaticMaterialPalette` 将逐网格的 VB/IB 切换与逐绘制调用的变换/材质 uniform 更新收敛为共享大页缓冲：

- **36 字节世界空间顶点与 64 KiB 材质调色板**：`StaticBatchVertexLayout`（`StaticBatchVertexInWGSL`）紧凑存储预变换的世界坐标、世界单位法线、UV 以及 `float32` 类型的 `mat_slot` 槽位索引。`NewStaticMaterialPalette`（`StaticPaletteWGSLAt`）将最多 `MaxStaticPaletteSlots`（`1024`）个 64 字节 PBR 材质条目（`StaticPaletteSlot`，支持 `Update` 与单槽位 `UpdateSlot`）打包进单个 64 KiB uniform 缓冲，兼容所有渲染后端。
- **屏幕位置不变的跨材质共面深度分层**：`Material.DepthLayer`、`UnlitMaterial.DepthLayer`、`PBRMaterial.DepthLayer`（`PBRDrawUniform.DepthLayer`）与 `StaticPaletteSlot.DepthLayer`（取值范围 `[-MaxDepthLayer, MaxDepthLayer]`，即 `[-16, 16]`，`0` 表示关闭）用于消除建在同一平面上的不同材质（如路面的标线、结构柱外侧贴合的石材外皮与金属窗框）之间的共面 Z-fighting 闪烁，无需移动模型顶点坐标，也不会打断单管线或 `StaticMegaBatch` 合批。内置 `LitPBR*`、`ClusteredLit*`、`Material*`、`MaterialIBL*`、`MaterialSkinned*`、`ExtendedMaterial*`、`PBRLightmap*` 与 `UnlitWGSL` 顶点着色器已自动应用该偏置，深度范围之外的顶点（位于近平面之前或远平面之后）不加偏置，与未分层的几何体一样被正常裁剪；自定义着色器（包括通过 `static_palette_depth_layer(entry)` 与 `static_palette_ior(entry)` 读取调色板的 `StaticMegaBatch` 管线）只需拼接 `DepthLayerWGSL` 并调用 `apply_depth_layer(clip, camera.proj, layer)`，即可在透视与正交投影下获得与 CPU `ApplyDepthLayer(clip, proj, layer)`（`ClampDepthLayer`）一致的裁剪空间深度分层且保持屏幕 XY 零像素偏移。
- **空间 XZ 网格分桶与 64 MiB 大页打包**：`BuildStaticMegaBatch` 将顶点与法线预变换至世界空间，在 `det(World) < 0` 的镜像变换上自动翻转三角形绕序以保证 `CullBack` 管线背面剔除正确，并按 `(Pipeline, Textures, NoSplit, CellZ, CellX, Category, Flags)` 合并进默认 `DefaultStaticMegaPageBytes`（`64 MiB`）的共享页（`StaticMegaPage`）。在 `StaticBatchSource` 上设置 `NoSplit: true` 可让该物体保持单次绘制而不按网格切分，`StaticBatchDraw.Draw(pass, &lastVB, &lastIB)` 则会自动跳过同一大页上连续绘制的重复缓冲绑定。
- **稳态零分配多级剔除**：`StaticMegaBatch.FilterVisible` 依次执行视锥剔除、按 `Category` 的点到 AABB 最近距离上限（`AABBDistanceSq` 对比 `CategoryMaxDist`）、屏幕像素占比剔除（`MinScreenRatio`、`MinScreenDist` 与可选 `MaxScreenCullRadius`），以及 `OcclusionBuffer.TestAABB` 软件 Hi-Z 遮挡剔除，并将存活绘制索引按 `StaticPipelineKind` 写入可复用的 `StaticVisibleSet`（`StaticFlagPinned` 可让主体地标免于距离、屏幕占比与遮挡剔除；`StaticFlagSkipOcclusion` 可为大面积地面接收体跳过 Hi-Z 检测）。

## 水粉背景笔触、双轨赛璐珞着色与摄影台胶片后处理（`AnimeSurfaceWGSL`、`AnimeGBufferTarget`、`AnimePostPass`）

与 `scenemodel` 面向单个角色或道具的 `ToonMaterial` + 背面法线外推描边互补，`render3d` 提供了源自 1980 年代日本动画背景美术与摄影台（Rostrum Stand）光学实拍的全场景风格化渲染管线：

```go
wallTag := render3d.PackAnimeCustomTag(render3d.AnimeKindGouacheArch, 1.0)
celTag := render3d.PackAnimeCustomTag(render3d.AnimeKindCelSubject, 0.0)
_, _ = wallTag, celTag

gbuf, err := render3d.NewAnimeGBufferTarget(cx, dev, render3d.AnimeGBufferTargetOptions{
	Label:       "scene.anime_gbuf",
	Width:       uint32(w),
	Height:      uint32(h),
	DepthFormat: gpu.FormatDepth32Float,
})
var gbufLayouts []*gpu.BindGroupLayout
gbufPipe, err := render3d.NewAnimeStaticGBufferPipeline(
	cx, dev, render3d.PBRDrawGroup, 0,
	render3d.AnimeStaticGBufferPipelineOptions{
		Label:       "scene.anime_gbuf_opaque",
		Layouts:     gbufLayouts,
		CullMode:    gpu.CullBack,
		DepthFormat: gpu.FormatDepth32Float,
	},
)
_ = gbufPipe

if gp := gbuf.BeginPass(frame); gp != nil {
	gp.End()
}
animeCfg := render3d.AnimePostConfigFromCamera(cam)
animeCfg.NightFactor = 0.0
animeCfg.HazeInkColor = math3d.Vec3{X: 0.72, Y: 0.82, Z: 0.95}
_ = stack.SetAnime(true, animeCfg)
stack.SetAnimeGBuffer(gbuf.ColorTexture(), gbuf.DepthTexture())
```

- **五轨 `AnimeMaterialKind` 与零绑定 `AnimeSurfaceWGSL`**：`PackAnimeCustomTag(kind, subTag)`（`UnpackAnimeCustomTag`）将五类材质轨道（`AnimeKindGouacheArch`、`AnimeKindGouacheGround`、`AnimeKindGouacheFoliage`、`AnimeKindCelSubject`、`AnimeKindLuminous`）与调用方在 `[0, 8)` 内的子标签无损打包进 `StaticPaletteSlot.CustomTag`，保持 `StaticPaletteSlotSize`（`64 B`）零膨胀。`AnimeSurfaceWGSL` 不声明任何全局 `@group` 绑定，可直接拼接到自定义前向、簇光照、CSM 或 `StaticMegaBatch` 着色器中：水粉背景轨道在三平面世界坐标（`AnimeWorldUV`）下合成扁笔刷鬃毛笔触、画纸肌理、雨水冲刷痕迹、树叶色斑、群青/紫罗兰羽化明暗交界与多层空气透视薄雾（`AnimeApplyLayeredHaze`）；前景 `AnimeKindCelSubject` 轨道输出导数抗锯齿三阶赛璐珞平涂、锐利高光带与二值逆光轮廓；各轨道共享喷枪色带化的局部多光源光池（`AnimePosterizeLightPool`）、双平行斜向玻璃反射带（`AnimeGlassBands`）与高饱和柔和肩部色调映射（`AnimeTonemapSRGB`）。`EvaluateAnimeSurface(in, env)` 在 CPU 侧 1:1 复现该着色模型。
- **1x `RGBA8Unorm` 风格 G-Buffer（`AnimeGBufferTarget`、`NewAnimeStaticGBufferPipeline`）**：`AnimeGBufferTarget` 管理一张 1x 全分辨率 `RGBA8Unorm`（RGB 存放世界几何法线 `n * 0.5 + 0.5`，alpha 存放 `AnimeGBufClassSky`..`AnimeGBufClassLuminous` 五类风格掩码）+ 深度渲染目标。调用方可直接用 `NewAnimeStaticGBufferPipeline`（`AnimeStaticGBufferWGSLAt`，自动遵循 `StaticPaletteSlot.DepthLayer`）绘制 `StaticMegaBatch` 几何体，或借助 `AnimeGBufferHelpersWGSL`（`eval_anime_gbuf_class`、`encode_anime_gbuf`）定制带透明裁剪或自发光采样的 G-Buffer 着色器。
- **平面不变 `1/z` 彩铅/墨线与 80 年代摄影台胶片光晕（`AnimePostPass`、`AnimePostConfig`）**：`AnimePostPass`（集成在 `PostStack3D` 第 5 阶段，`GPUTimer` 标签为 `"post.anime"`）将透视 `[0, 1]` 深度转换为平面线性的逆视深 `1/z`（正交投影下使用线性视深 `z`），彻底消除倾斜街道与建筑立面上的伪拉普拉斯等高条纹；水粉背景使用柔和彩铅混色描边，`AnimeKindCelSubject` 前景主体轮廓与三维折痕使用深褐/炭黑赛璐珞墨线，远景线条在 `MaxInkDistance` 内平滑融入 `HazeInkColor` 大气薄雾，`AnimeKindLuminous` 发光灯具则自动抑制黑线（未绑定 G-Buffer 时 `Apply` 自动回退至基于视空间扫描线共线折角的纯深度描边；绑定 `ApplyWithGBuffer` / `PostStack3D.SetAnimeGBuffer` 时启用完整五类材质区分）。随后经半分辨率可分离 9-tap 高斯与倾斜 8-tap 十字星芒通道进入摄影台光学合成（`HalationIntensity`、`StarburstIntensity`、`StandSoftness`、`ChromaticWarmth`、`FilmShadowLift`、`Vignette`、`NightFactor`），在不冲白灯芯本色的前提下向周围暗部包裹温暖的琥珀→绯红 35mm 胶片基底 Halation 与柔焦漫射，且全程保持零屏幕空间 UV 扭曲与零时间闪烁。

## 立体画面合成通道（`StereoCompositePass`、`StereoCompositeMode`）

`StereoCompositePass`（`NewStereoCompositePass`、`StereoCompositeWGSL`）将左右眼单采样颜色纹理合成为单张输出图像，支持四种模式：`StereoSideBySide`（左右并排）、`StereoOverUnder`（上下堆叠）、`StereoAnaglyphRedCyan`（红青分色）与 `StereoAnaglyphDubois`（Dubois 最小二乘红青立体矩阵）。可在自建渲染通道中调用 `Draw(pass, left, right)`，或通过 `Encode(enc, left, right, dst)` 自动开启并结束单附件渲染通道；用 `SetMode` 切换合成模式，`Close()` 幂等释放 GPU 资源。请保持左右眼纹理与 `StereoCompositePassDesc.TargetFormat` 的色彩空间一致（线性或 sRGB），避免双重编码或双重解码。

## 通用 GPGPU 计算与乒乓仿真运行器（`GPGPURunner`、`ComputePass`）

`GPGPURunner`（`NewGPGPURunner`、`GPGPURunnerDesc`、`ComputePass`）在单个 `gpu.Encoder` 内统一编排命名乒乓存储缓冲（`GPGPUVarBuffer`）、浮点/RGBA8 二维纹理（`GPGPUVarTexture2D`，支持 `FormatRGBA16Float`、`FormatRGBA32Float`、`FormatR32Float` 与 `FormatRGBA8Unorm`）、三维体素网格（`GPGPUVarTexture3D`）、16 字节对齐的类型化 uniform 块（`GPGPUUniformDesc`、`SetUniform`、`SetUniformBytes`）以及按依赖排序的多阶段计算通道（`Step`、`StepCount`、`RunPass`）：

```go
runner, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
	Label: "sim.wave",
	Variables: []render3d.GPGPUVariableDesc{
		{Name: "vel", Kind: render3d.GPGPUVarTexture2D, Width: 128, Height: 128, Format: gpu.FormatRGBA16Float},
		{Name: "height", Kind: render3d.GPGPUVarTexture2D, Width: 128, Height: 128, Format: gpu.FormatRGBA16Float},
	},
	Uniforms: []render3d.GPGPUUniformDesc{{Name: "params", Size: 16}},
	Passes: []render3d.ComputePassDesc{
		{
			Name:          "vel",
			WGSL:          "/* @compute fn cs_main ... */",
			FragmentWGSL:  "/* @fragment fn fs_main(in: GPGPUVertexOut) -> @location(0) vec4<f32> ... */",
			WorkgroupSize: [3]uint32{8, 8, 1},
			Bindings: []render3d.GPGPUBinding{
				{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
				{Binding: 1, Name: "vel", Access: render3d.GPGPUBindRead},
				{Binding: 2, Name: "height", Access: render3d.GPGPUBindRead},
				{Binding: 3, Name: "vel", Access: render3d.GPGPUBindWrite},
			},
		},
		{
			Name:          "height",
			WGSL:          "/* @compute fn cs_main ... */",
			FragmentWGSL:  "/* @fragment fn fs_main(in: GPGPUVertexOut) -> @location(0) vec4<f32> ... */",
			WorkgroupSize: [3]uint32{8, 8, 1},
			Dependencies:  []string{"vel"},
			Bindings: []render3d.GPGPUBinding{
				{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
				{Binding: 1, Name: "height", Access: render3d.GPGPUBindRead},
				{Binding: 2, Name: "vel", Access: render3d.GPGPUBindRead},
				{Binding: 3, Name: "height", Access: render3d.GPGPUBindWrite},
			},
		},
	},
})
if err == nil {
	defer func() { _ = runner.Close() }()
	enc := dev.BeginEncoder()
	_ = runner.Step(enc)
	_ = runner.CurrentTexture("height")
}
```

- **依赖拓扑排序、动态偏移 uniform 与逐通道乒乓切换**：通道按确定性的声明顺序做拓扑排序（`PassOrder`），自动拒绝缺失依赖、循环依赖、同通道缓冲/纹理读写别名冲突以及超过可移植单阶段上限 `MaxGPGPUStorageBuffers`（8）或 `MaxGPGPUStorageTextures`（4）的绑定配置。Uniform 块采用动态偏移槽位（`GPGPUUniformDesc.MaxUpdatesPerEncoder`，默认 `DefaultGPGPUUniformSlots = 16`，可选 `BeginFrame`），在同一 `gpu.Encoder` 内多次调用 `SetUniform` / `SetUniformBytes` 也不会覆盖前序通道的数据。每个通道写入的乒乓变量在通道结束后立即翻转，确保同一步 `Step` 中的下游通道直接读取最新输出。
- **二维片元着色器回退与 float32 采样器**：在不支持计算着色器的设备（`!dev.SupportsCompute()`，如 WebGL 2 / GLES 3.0）或启用 `ForceFragmentFallback` 时，二维纹理通道自动通过 `FragmentWGSL`（在忽略 WGSL 注释后未声明 `@vertex` 时自动前置 `GPGPUFullscreenVertexWGSL`）向乒乓 `TextureRenderAttachment` 目标绘制全屏三角形，并保持完全一致的 `CurrentTexture` 接口。float32 格式（`FormatR32Float`、`FormatRGBA32Float`）默认使用 `SamplerNearestClamp()` 并拒绝 `FilterLinear`。设备的采样器完全无法读取它们时（例如没有 `float32-filterable` 的 WebGPU），同时绑定此类纹理与采样器的通道返回 `gpu.ErrUnsupported`：请在不绑定采样器的通道中用 `textureLoad` 读取，或改用 `FormatRGBA16Float`。
- **三维体素中转、借用句柄与作用域安全生命周期**：`GPGPUVarTexture3D` 在 256 字节行对齐的乒乓存储缓冲（`VolumeLayout`）上执行计算，并通过 `Encoder.CopyBufferToTexture` 将结果零 CPU 回读地同步至可采样的 `gpu.Dim3D` `GPUTexture`。`CurrentTexture(name)` 与 `CurrentBuffer(name)` 返回由运行器持有的借用句柄（调用方不得对其调用 `Close()`，且在 `Resize` 后需重新获取与绑定），可直接接入 `Material`、`CustomMaterial` 与顶点/实例化缓冲。所有分配的缓冲与纹理均以 `"gpgpu"` 归属登记在 `Resources()` 中，`Resize(width, height)` 通过子作用域原地更新计数且零作用域清理闭包泄漏，`Close()` 或所属 `core.Scope` 销毁时幂等释放全部资源。

## 屏幕空间选择轮廓描边通道（`SelectionOutlinePass` / `OutlinePass`）

`SelectionOutlinePass`（别名为 `OutlinePass`）为运行时任意选中的 3D 对象绘制屏幕空间轮廓描边，支持区分可见边颜色（`VisibleEdgeColor`）与深度遮挡透视边颜色（`HiddenEdgeColor`，alpha 为 `0` 时关闭遮挡边）、可配置的像素宽度（`EdgeThickness` 限制在 `[0.5, 32]`）、可选的柔和径向外发光光晕（`EdgeGlow` 取值 `[0, 2]`），以及可选的正弦呼吸脉冲调制（`PulsePeriod`、`PulseTime`）。

- **内置掩码通道（`RenderMask`、`BeginMaskPass` + `DrawItem`）**：将静态网格（`GPUMesh`）、开放/非水密及双面平面（`CullNone`）、透明裁剪网格（`AlphaTexture` + `AlphaCutoff`）、GPU 蒙皮网格（`GPUSkinnedMesh` + `GPUSkinPalette`）与实例化网格（`InstanceBuffer`）渲染到内部 `RGBA8Unorm` 掩码（`R` = 选中、`G` = 可见、`B` = 遮挡），以饱和加法混合对比 `sceneDepth`，确保在标准深度 `[0, 1]` 与反向深度 `[1, 0]` 下正面片元都优先于背面被判定为可见。
- **外部掩码与对象 ID 工作流**：`ApplyWithMask` / `PrepareWithMask` 直接消费单采样外部颜色掩码纹理（支持二值掩码或 `R/G/B` 可见/遮挡编码），`ApplyWithMaskDepth` / `PrepareWithMaskDepth` 通过对比外部 `maskDepth` 与 `sceneDepth` 区分可见与遮挡像素，`ApplyWithObjectID` / `PrepareWithObjectID` 可从线性 UNORM 或 sRGB 对象 ID 纹理（如 `scenemodel.ShadingObjectID`）提取最多 `MaxSelectionOutlineIDs`（64）个 24 位 RGB `core.Color` 目标。
- **Jump Flood 距离场与合成**：基于像素相对偏移的 `RGBA16Float` Jump Flood 通道计算精确欧氏距离场（纯片元实现，兼容 WebGL 2、OpenGL ES 3.0 与 `nsgotest.NoGPUCompute`），保持对象内部像素不被覆盖且外拐角平滑圆润。既可调用 `Apply` 将描边与单采样 `sceneColor` 合成到 `dst`（`dst == nil` 时写入交换链），也可通过 `Prepare*` + `Composite`（`CompositeToOutput`）以 alpha 混合直接叠加到当前打开的仅颜色渲染通道（支持 `SampleCount` 为 1、2 或 4），省去额外全屏拷贝。稳态帧零 GPU 管线/目标分配；规范化的相机与蒙皮布局让多相机、多骨骼调色板共享同一套掩码管线；动态偏移 uniform 环形缓冲与延迟释放绑定组保证同一编码器内多次绘制互不覆盖；`Resize` 使用子作用域隔离可替换目标；`Close()` 或所属 `*core.Scope` 销毁时幂等释放所有登记在 `Resources()` 中的 GPU 资源。
## 平面反射与实时水面（`PlanarReflectionPass` / `Reflector`、`WaterPass`）

`PlanarReflectionPass`（别名为 `Reflector`，由 `NewPlanarReflectionPass` 创建）管理可配置分辨率比例的离屏反射 `RenderTexture`（`Scale` 取值 `(0, 1]`，如 `0.5` 半分辨率）、带 Lengyel 斜近平面裁剪的反射 `*CameraBuffer`（同时支持标准 `[0, 1]` 与反向 `ReversedZ` `[1, 0]` 深度）以及内置投影反射表面管线：

- **反射通道与绕序处理（`BeginReflectionPass`、`ReflectionCullMode`）**：`BeginReflectionPass(rec, mainCam, plane, clearColor)` 通过 `scene3d.Camera.ReflectAcrossPlane` 计算镜像相机（相机位于平面上或背面时返回 `active == false`），应用可选 `ClipBias`，上传斜近平面裁剪相机至 `CameraBuffer()` 并开启离屏通道。由于反射视图矩阵 `det(View) == -1` 会反转三角形绕序，反射通道内使用 `ReflectionCullMode()`（`gpu.CullFront`）绘制反射场景，同时主通道绕序与阴影级联完全不受影响；平面背面的几何体由斜近平面干净裁剪。
- **投影反射表面（`DrawReflector`、`ReflectorOptions`）**：以匹配左上角纹理坐标系的屏幕空间投影 UV 采样 `ReflectionTexture()`，支持可选切线空间 `NormalMap` 扭曲（`Distortion`）、色调 `Tint`、底色 `BaseColor`、反射率 `Reflectivity`、`Roughness` 柔化与 `RoughnessFade` 衰减，以及 Schlick 菲涅尔（`FresnelPower`、`FresnelF0`）。动态偏移 uniform 槽位隔离同一编码器内的多个反射体，`Resize` 在子作用域内原地重建缩放目标，`Close()` 或所属 `*core.Scope` 销毁时幂等释放所有 `Resources()` 计数。
- **实时水面通道（`WaterPass`、`WaterOptions`）**：`NewWaterPass` 与 `DrawWater(pass, cam, mesh, worldMat, opts)` 融合平面反射（`ReflectionTexture`，为 `nil` 时回退到 `SkyColor` / `HorizonColor` 解析天空渐变）、Beer-Lambert 深度吸收（`ShallowColor`、`DeepColor`、`AbsorptionDepth`）与法线扰动水下折射（结合 `FramebufferSnapshot` 的 `SceneColor` 与 `SceneDepth`，自动防止水上像素渗入并兼容标准/反向深度线性重构）、Schlick 菲涅尔（`FresnelF0` 默认 `0.02`、`FresnelPower`）、基于内置无缝程序化波纹法线图（或自定义 `NormalMap`）的双层滚动动态涟漪、GGX 太阳高光（`SunDir`、`SunColor`、`SunIntensity`、`Roughness`）以及基于水深的岸线泡沫（`FoamDepth`、`FoamColor`、`FoamIntensity`）。将 `WaterPassOptions.DepthFormat` 留零可在仅颜色通道中通过手动 `SceneDepth` 前景遮挡检测绘制水面，避免深度附件与深度纹理同时绑定的后端限制，完整兼容 WebGL 2、OpenGL ES 3.0 与 `nsgotest.NoGPUCompute`。

## 视频纹理与 360 度等距柱状天空盒（`VideoTexture`、`EquirectangularSkyboxPipeline`）

`VideoTexture`（`NewVideoTexture`、`VideoTextureOptions`）从纯 Go 的 `VideoFrameSource`（`FrameSequenceSource`、`CallbackFrameSource` 或自定义解码器）流式读取解码视频帧并输出可绑定的 3D `*GPUTexture`，用于 PBR 材质、世界内屏幕、公告板与 360 度全景视频天空盒，提供 `Play`、`Pause`、`Stop`、`Seek`、`SetLoop`/`Loop`、`SetPlaybackRate`/`PlaybackRate`、`State`、`CurrentTime` 与 `UploadedFrames` 播放控制。

- **帧格式、GPU YUV 转换与零拷贝外部纹理导入**：支持紧凑或带行步长填充的 `VideoFrameRGBA8`、三平面 4:2:0 `VideoFrameI420`（R8 Y/U/V）、双平面 `VideoFrameNV12`（R8 Y + RG8 UV）以及 `VideoFrameExternal`（外部 `*gpu.Texture` 句柄，如通过 `ImportExternalTexture` 桥接 `gpu.Device.ImportTexture`）。单平面外部帧通过 `WrapGPUTexture` 零拷贝包装，不复制像素也不增加 `Resources()` 计数；CPU 或外部双平面 NV12/I420 帧由 `VideoYUVNV12WGSL` / `VideoYUVI420WGSL` 在 GPU 上按 ITU-R `VideoColorBT709` 或 `VideoColorBT601` 矩阵与 `VideoRangeLimited` / `VideoRangeFull` 范围转换为显示编码 UNORM（`FormatRGBA8Unorm`）或 sRGB（`FormatRGBA8UnormSRGB`，采样时自动解码到线性光，与 `VideoYUVToRGB` 一致）输出纹理。
- **仅新帧上传、帧内更新、Mipmap 与生命周期**：`Update(dt)`（独立提交）与 `UpdatePass(target, dt)`（直接录制到当前 `*gpu.Frame` 或 `*gpu.Encoder`，不调用 `dev.Submit`）按 `Sequence` / `PTS` / 句柄 / 色彩参数对连续帧去重，暂停或同一帧窗口内保持零 GPU 上传。启用 `VideoTextureOptions.Mipmaps` 会在每个新上传的自有帧上通过 `GPUTexture.GenerateMipmapsPass` / `UpdateRegionPass` 更新 GPU mip 链。分辨率动态切换及同一渲染目标内重复 `UpdatePass` 上传均会在子作用域中隔离重建目标并递增 `Generation()`（提示调用方重新绑定材质），帧内被替换的资源推迟到 `BeginFrame()` 或 `Close()` 时安全回收，`SetDevice(dev)` 支持 `Retained` 资源在设备丢失后重新绑定，`Close()` 或所属 `*core.Scope` 销毁时幂等释放全部自有 GPU 资源与 `Resources()` 登记项。
- **360 度等距柱状视频天空盒（`EquirectangularSkyboxPipeline`）**：编译 `EquirectangularSkyboxWGSL`（开启 `SkyboxPipelineDesc.ToneMap` 时使用 `EquirectangularSkyboxToneMapWGSL`，并支持 `ReversedZ`），无需 CPU 立方体投影即可直接把任意二维等距柱状 `*GPUTexture` 绘制为无限远背景天空盒，与 `SkyboxPipeline` 共享 `SkyboxUniform`、`WriteCamera` 与 `Draw(pass, group)` 约定。

## 3D 世界空间镜头光晕（`Lensflare`、`LensflarePass`）

`LensflarePass`（`NewLensflarePass`、`LensflareWGSL`）在无需硬件遮挡查询的前提下，于硬件与软件 GPU 后端上绘制带多点深度缓冲遮挡与加色光学鬼影（`LensflareElement{Texture, Shape, Size, Distance, Color, Rotation, RotateToCenter}`）的世界空间点光源光晕（`NewPointLensflare`）与无限远方向太阳光晕（`NewSunLensflare`）：

- **光轴排布与程序化纹理**：`ProjectLensflare` 将点光源世界坐标或无限远方向向量（`viewProj * vec4(dir, 0)`，对相机世界平移完全不变）投影为 NDC、UV、屏幕像素坐标、`[0, 1]` 光源深度与平滑视口边缘衰减 `EdgeFade`。各元素沿光源至屏幕中心轴线排布于 `lightNDC * (1 - Distance)`（`LensflareElementNDC`、`LensflareElementScreen`：`0` 位于光源处、`1` 位于视口中心、`2` 关于中心镜像）。`LensflareElement.Texture` 为 `nil` 时按需惰性上传确定性程序化预设纹理（`LensflareShapeGlow`、`LensflareShapeRing`、`LensflareShapeHex`、`LensflareShapeStarburst`，亦可通过 `LensflareTextureImage` 在 CPU 生成，或用 `DefaultLensflareElements` 获取默认光学组合）。
- **深度缓冲孔径遮挡**：每次绘制在投影光源周围按 `ApertureRadius` 像素半径（默认 `DefaultLensflareApertureRadius` = 10 px；`< 0` 退化为单中心采样；`sceneDepth == nil` 时全亮可见）执行对称 13 点圆盘深度采样，在正向深度（`[0, 1]`）与反向深度（`[1, 0]`）下均输出平滑 `[0, 1]` 局部遮挡衰减。推荐使用 `Encode(enc, dstColor, sceneDepth, cam, flares...)`（或 `EncodeWithViewProj`）自动开启仅颜色 `LoadLoad` 通道，避免 `sceneDepth` 同时作为深度附件与采样纹理发生读写冲突；亦可在调用方自建通道中使用 `Draw` / `DrawWithViewProj`。
- **多光晕合批与生命周期**：动态偏移 uniform 槽位确保同一编码器内连续绘制多个光晕与多组元素互不覆盖；每帧调用一次 `BeginFrame()` 重置槽位并释放上一帧扩容或淘汰的缓存资源，`Close()` 幂等释放所有 GPU 资源并从 `render3d.Resources()` 清除记账。

## 八面体替身（`BakeImpostor`、`ImpostorRenderer`、`LODGroup`）

八面体替身（Octahedral Impostor）可将任意 `Mesh` 或多部件 PBR 模型烘焙为紧凑的 NxN 正交多视角图集，并在单次实例化绘制调用中渲染数以万计的远景树木、岩石与场景物件（每个实例仅 2 个三角形）：

- **纯 Go 八面体烘焙器（`BakeImpostor`、`BakeImpostorMesh`）**：支持半球八面体（`ImpostorHemiOctahedral`，上半球 `y >= 0`）与全球八面体（`ImpostorFullOctahedral`，整球）的 `GridSize x GridSize` 视角网格，紧贴模型局部包围球输出 sRGB `Albedo`（每个视角单元内部执行 RGB 边缘膨胀以避免双线性采样暗边）、线性 `NormalDepth`（RGB 存储对象空间单位法线，A 存储线性正交深度）以及线性 `Material`（粗糙度、金属度、环境光遮蔽）。`OctahedralEncode`、`OctahedralDecode`、`OctahedralBarycentric` 与 `OctahedralViewBasis` 与运行时 WGSL 数学完全一致。
- **实例化 WGSL 渲染器（`GPUImpostorAtlas`、`ImpostorRenderer`、`ImpostorWGSL`）**：每个图集批次仅通过 1 次 `DrawIndexedInstanced` 即可绘制上万个实例。片元着色器将实例局部视线方向映射到最近的 3 个八面体网格视角，按每个视角存储的深度执行视差 UV 偏移，融合 3 个视角的反照率、覆盖度、法线与 PBR 材质参数，叠加最多 4 盏平行光、环境/半球/IBL 光照与场景 `Fog`，并支持互补 4x4 Bayer 抖动过渡（`Fade` + `DitherInvert`）实现无孔洞 LOD 交叉淡入淡出。动态偏移帧 uniform 环形缓冲与延迟回收机制确保同一编码器内的多相机绘制与实例缓冲动态扩容互不干扰，且在 `Close()` 或 `*core.Scope` 销毁时零 `Resources()` 泄漏。
- **LOD 层级选择（`LODGroup`、`ImpostorLODTier`）**：将有序 `LODLevel` 列表与可选的远景 `ImpostorLODTier`（`StartDistance`、`CrossFadeWidth`、`MaxDistance`、`FadeOutWidth`、`MaxScreenRatio`）组合，`LODGroup.Select` 统一解析近景三维网格、互补 Bayer 交叉淡入淡出权重与纯替身距离区间。

## 声明式着色器节点图（`ShaderGraph`、`NodeMaterial`）

`ShaderGraph`（`NewShaderGraph`、`ParseShaderGraph`、`EncodeShaderGraph`、`LoadShaderGraphFS`）支持以纯 Go 或带版本的 `*.shadergraph.yaml`（`ShaderGraphVersion = 1`，Schema `https://nsgo.games/schemas/shadergraph.v1.json`）构建强类型 PBR（`ShaderOutputPBR`）与无光照（`ShaderOutputUnlit`）材质图，并确定性地编译为可移植 WGSL 供 `NodeMaterial` 渲染：

```go
g := render3d.NewShaderGraph("snow-sway", render3d.ShaderOutputPBR)
g.AddParam(render3d.ShaderParam{Name: "rockColor", Type: render3d.SocketVec3, Default: render3d.ShaderFloatList{0.18, 0.14, 0.1}})
g.AddParam(render3d.ShaderParam{Name: "snowColor", Type: render3d.SocketVec3, Default: render3d.ShaderFloatList{0.92, 0.95, 1}})
g.AddNode(render3d.ShaderNode{ID: "wpos", Kind: render3d.NodeWorldPosition})
g.AddNode(render3d.ShaderNode{ID: "split", Kind: render3d.NodeSplit})
g.AddNode(render3d.ShaderNode{ID: "mask", Kind: render3d.NodeSmoothstep, Inputs: map[string]render3d.ShaderFloatList{"edge0": {0}, "edge1": {0.4}}})
g.AddNode(render3d.ShaderNode{ID: "rock", Kind: render3d.NodeParam, Param: "rockColor"})
g.AddNode(render3d.ShaderNode{ID: "snow", Kind: render3d.NodeParam, Param: "snowColor"})
g.AddNode(render3d.ShaderNode{ID: "mix", Kind: render3d.NodeMix})
g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputPBR})
g.Connect("wpos", "out", "split", "in").
	Connect("split", "y", "mask", "x").
	Connect("rock", "out", "mix", "a").
	Connect("snow", "out", "mix", "b").
	Connect("mask", "out", "mix", "t").
	Connect("mix", "out", "out", "albedo")

nodeMat, err := render3d.NewNodeMaterial(cx, dev, g, render3d.NodeMaterialOptions{
	CameraLayout: camBuf.Layout(),
	DepthFormat:  gpu.FormatDepth24Plus,
})
if err == nil {
	defer func() { _ = nodeMat.Close() }()
	_ = nodeMat.SetTime(0.5)
	_ = nodeMat.SetParam("snowColor", math3d.Vec3{X: 0.95, Y: 0.97, Z: 1})
	_ = nodeMat.UpdateUniforms(dev)
}
```

- **强类型端口与节点原语**：支持 9 种端口类型（`SocketFloat`、`SocketVec2`、`SocketVec3`、`SocketVec4`、`SocketColor`、`SocketBool`、`SocketTexture2D`、`SocketSampler`、`SocketMat4`）、运行时参数（`NodeParam`）、场景/几何内置输入（`NodeTime`、`NodeWorldPosition`、`NodeViewPosition`、`NodeObjectPosition`、`NodeGeneratedUV`、`NodeWorldNormal`、`NodeViewNormal`、`NodeUV`、`NodeVertexColor`、`NodeVertexAttribute`、`NodeObjectRandom`、`NodeCameraPosition`、`NodeViewDirection`、`NodeFrontFacing`）、数学与三角函数（`NodeAdd`..`NodeAtan2`、`NodeMix`/`NodeLerp`、`NodeRemap`）、向量与矩阵运算（`NodeSplit`、`NodeCombine`、`NodeSwizzle`、`NodeDot`、`NodeCross`、`NodeLength`、`NodeDistance`、`NodeNormalize`、`NodeReflect`、`NodeTransformPoint`、`NodeTransformDir`）、过程着色与纹理采样（`NodeFresnel`、`NodeNoise2D` 值/梯度/Simplex、`NodeNoise3D` 值/梯度、`NodeFBM`、`NodeSampleTexture2D`、`NodeTriplanarSample`、`NodeUVTransform`、`NodeSelect`/`NodeBranch`、`NodeCompare`），以及 PBR（`albedo`/`baseColor`、`metallic`、`roughness`、`normal`——世界空间法线，自动归一化——`emissive`、`opacity`、`clearcoat`、`clearcoatRoughness`、`ao`、`vertexOffset`）或无光照（`color`、`opacity`、`vertexOffset`）输出。`ShaderGraphEvaluator` 在 CPU 上评估同一份校验后的图 IR，供路径追踪（`lightbake.RenderCamera`）使用。
- **静态校验与确定性 WGSL 编译**：`Validate` 与 `CompileWithOptions` 在触碰 GPU 管线前先以结构化 `*ShaderGraphError` 拒绝端口类型不匹配、有向环、未知节点类型、缺失或重复节点 ID、悬空或重复输入连线、非有限常量/参数，以及将片元专属节点（`NodeFrontFacing`）接入 `vertexOffset` 的非法阶段用法。Uniform 按对齐降序与名称升序做确定性 std140 排布，顶点阶段纹理采样自动生成 `textureSampleLevel`，`CompileCheckShaderGraph` 可在无窗口软件设备上验证跨后端管线下沉。
- **完整 PBR 场景集成与零泄漏生命周期**：`NodeMaterial` 复用 `@group(0)` 的 `CameraBuffer`，在 `@group(1)` 管理自身的动态偏移 uniform 环形缓冲、1×1 回退纹理与 LRU 绑定组缓存（配合 `BeginFrame()` 延迟回收淘汰资源，保证同一命令编码器内多次绘制既不覆写 uniform 也不提前关闭在途绑定组），并在 `@group(2)` 与 `@group(3)` 按需接入最多两个外部场景布局（`LightLayout` / `ClusteredLightSystem`、`ShadowLayout`、`CSMLayout`、`IBLLayout`、`ProbeIBLLayout`、`FogLayout` 或 `DrawLayout`）；同时内置 `SetModelMatrix` 与 `InlineFog`（`SetFog`），让光源、阴影/IBL、雾效与变换可在 4 组绑定限制内共存。通过 `SetParam`、`SetTime` 与 `UpdateUniforms` 更新参数无需重编 WGSL，`Close()` 或所属 `*core.Scope` 销毁时幂等释放全部 `"node_material"` 资源登记。

## 3D 世界空间可交互 UI 面板（`WorldUIPanel` / `UIQuad3D`）

`WorldUIPanel`（别名为 `UIQuad3D`，通过 `NewWorldUIPanel` / `NewUIQuad3D` 创建）将实时 `*gameui.Root`（与 `*gamewidget.Root` 为同一类型）或自定义 `core.Drawing` 回调渲染到离屏 sRGB `*GPUTexture`，并映射到支持深度测试与 3D 射线到 2D UI 交互的 3D 平面四边形或柱面曲面面板上：

```go
panel, err := render3d.NewWorldUIPanel(cx, dev, render3d.WorldUIPanelOptions{
	Label:        "terminal",
	Root:         gameui.NewRoot(&gameui.Button{Text: "Launch", Height: 48}),
	PixelWidth:   320,
	PixelHeight:  200,
	WorldWidth:   2.0,
	WorldHeight:  1.25,
	Pos:          math3d.Vec3{X: 0, Y: 1.5, Z: -3},
	Lighting:     render3d.WorldUIPanelUnlit,
	DepthFormat:  gpu.FormatDepth32Float,
	CameraLayout: camBuf.Layout(),
})
if err == nil {
	defer func() { _ = panel.Close() }()
	_ = panel.Sync()
}
```

- **脏标记离屏渲染与空闲零上传**：`Sync`（渲染通道外）与 `SyncPass`（通过 `GPUTexture.UpdateRegionPass`，或在启用 CPU `Mipmaps` 时通过 `UpdatePixels`，直接录制到当前 `*gpu.Frame` 或 `*gpu.Encoder`，不调用 `dev.Submit`）仅在面板变脏时（首次同步、输入状态变化、`Step(dt)` 视觉更新、`Resize` 或显式 `MarkDirty()`）才重绘并上传纹理。静态空闲帧执行 0 次重绘与 0 次 GPU 上传（可由 `RedrawCount()`、`UploadCount()` 验证）；修改 `SetPose`、`SetTransform` 或绑定的 `scene3d.Node`（`SetNode`）推进动态偏移 uniform 环形槽位（每帧由 `BeginFrame()` 重置游标），保证同一编码器内多绘制或多相机不会覆盖 uniform 或提前销毁在途管线。
- **平面、柱面曲面与无光照/PBR/自发光表面**：通过 `CylinderRadius`（> 0，面向观察者的凹柱面驾驶舱/VR 面板）或带符号 `Curvature`（正值凹面、负值凸面）配合 `Segments` 构建曲面面板；支持 `WorldUIPanelUnlit`、`WorldUIPanelPBR` 与 `WorldUIPanelEmissive`（`EmissiveStrength`、`Roughness`、`Metallic`、`Tint`、`AlphaMode`、`DoubleSided`、`DepthLayer`、`DisableDepthTest`、`ReversedZ`、`LinearOutput`，在 sRGB 与非 sRGB 的 SDR 目标上均正确执行色调映射）；既可用 `Draw(pass, camBuf)` 或共享 `NewWorldUIPanelPipeline` 的 `DrawWithPipeline` 绘制，也可通过 `Texture()` / `Material()` / `UnlitMaterial()` 接入自定义着色器。
- **3D 射线到 2D 交互与作用域安全生命周期**：`HitTest`、`HitTestMax`、`ScreenRayHit` 与 `PickWorldUIPanel` 将 3D 射线精确映射为 `[0..PixelWidth, 0..PixelHeight]` 逻辑 2D UI 坐标（`!DoubleSided` 时剔除背面命中，并支持遮挡距离 `maxT`）；`OnRayMove`、`OnRayDown`、`OnRayUp`、`OnRayCancel`、`OnPointerLeave`、`OnRayWheel`、`OnRayTouch` 以及 `SetFocused` / `OnKeyDown` 将悬停、点击、平面与曲面越界指针捕获拖拽、滚轮滚动、触控与键盘输入转发到实时 `gameui` 控件树。`Resize`、`SetWorldSize`、`SetCurvature` 与 `EnsurePipeline` 在受 `Scope.Run` 保护的子作用域中重建可替换资源并推迟至 `BeginFrame()` 回收，`Close()` 或所属 `*core.Scope` 销毁时幂等释放全部 `"world_ui_panel"` 资源登记。

## GPU Hi-Z 遮挡剔除与间接绘制提交（`HiZPyramid`、`GPUCuller`）

面向大规模实例化场景（`MultiMesh`）与无需手动制作 CPU `Occluder` 的动态场景遮挡体，`render3d` 提供 GPU Hi-Z 深度金字塔、带透明 CPU 回退的计算视锥/Hi-Z 遮挡剔除器，以及 `GPUMesh` 间接绘制辅助接口（#4307）：

- **保守 Hi-Z 深度金字塔（`HiZPyramid`）**：通过 `HiZPyramid.Build(target, sceneDepth)` 从单采样 `sceneDepth`（`texture_depth_2d`）构建 `gpu.FormatR32Float` mip 链且不触发 `dev.Submit`。正向深度 `[0, 1]` 采用保守 `max` 归约，`ReversedZ: true`（`[1, 0]`）采用保守 `min` 归约；父级 mip 维度为奇数时自动包含额外第 3 列/第 3 行，避免边界纹素丢失导致可见轮廓误剔除。设备支持 `dev.SupportsCompute()` 与存储纹理时走 WGSL 计算着色器，否则（或启用 `ForceFragmentFallback` / `nsgotest.NoGPUCompute`）自动回退到全屏片元渲染通道，全程使用 `textureLoad`（不对 float32 纹理启用线性滤波）。
- **计算视锥/Hi-Z 剔除器（`GPUCuller`）**：`CullBounds`、`CullMultiMesh` 与 `CullInstances` 将世界空间 AABB 与 `ViewProj` 的 6 个视锥平面（支持正向深度、有限反向深度及无限远平面反向深度 `Far = +Inf`）及可选的同深度约定 `HiZPyramid` 比对（穿过近平面的包围盒保守判为可见，按精确 mip 尺寸选择 `<= 2×2` 最紧层级并叠加 `DepthBias`）。可见索引与 84 字节 `InstanceStride` 实例记录通过 `atomicAdd` 压缩写入输出缓冲，并零 CPU 回读生成 20 字节 `DrawIndexedIndirect` 或 16 字节 `DrawIndirect` 参数（在 `!dev.SupportsCompute()` 或 `ForceCPUFallback` 下自动回退至 CPU 写入相同的 GPU 缓冲）。每帧调用一次 `BeginFrame()` 重置环形偏移并回收扩容淘汰资源；同一编码器内多相机、多网格批次互不覆写。
- **间接绘制提交**：`GPUMesh.DrawIndirect`、`GPUMesh.DrawIndexedIndirect`、`GPUMesh.DrawInstancedIndirect`、`GPUCullResult.Draw` 与 `MultiMesh.DrawCulled` 在提交 `pass.DrawIndirect` / `pass.DrawIndexedIndirect` 前校验网格存活、索引/非索引匹配与 4 字节偏移对齐。所有 GPU 资源登记在 `render3d.Resources()` 的 `"hiz"` 与 `"gpu_culler"` 下，在 `Close()` 或所属 `*core.Scope` 销毁时幂等归零释放。

## 自动 HLOD 代理烘焙器（`ClusterHLODObjects`、`BakeHLODCluster`、`HLODProxy`）

自动层级 LOD（HLOD）烘焙器以纯 Go 将成组静态不透明多材质网格合并为单个简化代理网格、一套紧凑 PBR 纹理图集与单次绘制 `.glb` 资产（无窗口与 WebAssembly 均可运行，跨次运行字节级确定）：

- **空间聚类（`ClusterHLODObjects`、`HLODClusterOptions`）**：支持均匀三维网格单元（`HLODClusterGrid`、`CellSize`）与贪心层次包围体合并（`HLODClusterHierarchical`、`MaxClusterRadius`），自动跳过 `Dynamic`、`Transparent`、`Skinned`、`Hidden` 及纯 `AlphaBlend` 对象，并按确定性顺序执行 `MinClusterObjects`、`MinDrawCalls` 阈值过滤与可选 `MaxClusterObjects` 拆分。
- **簇局部合并、QEM 简化与 UV 打包（`BakeHLODCluster`、`HLODBakeOptions`）**：将源部件变换到以簇 AABB 中心为原点的局部空间（对负行列式镜像变换自动翻转三角形绕序并按伴随逆转置矩阵变换法线），通过 `SimplifyMesh` 在保留轮廓与开放边界的前提下简化至 `TargetTriangles` 或 `ReductionRatio`，再按 `ChartAngleDegrees` 展开无重叠平面 UV 图块并结合 `GutterPixels` 边距以天际线算法打包至 `[0, 1]^2`，最后生成 MikkTSpace 切线。
- **BVH 加速 PBR 图集重烘焙与 `.glb` 导出（`HLODProxy.EncodeGLB` / `WriteGLB`）**：通过双向笼式射线投射与法线对齐最近点 BVH 回退将代理纹素投影到高精度源网格，烘焙 sRGB `Albedo`、MikkTSpace 切线空间 `Normal`、glTF `MetallicRoughness`（`G` 粗糙度、`B` 金属度）、`Occlusion`（叠加源 AO 与可选确定性斐波那契半球 `SelfOcclusionSamples`）以及可选 HDR `Emissive`（`EmissiveStrength`，无自发光时省略），并执行形态学 UV 沟槽膨胀以消除远景 mip 接缝暗边。`EncodeGLB` / `WriteGLB` 输出确定性的单网格、单图元、单材质 glTF 2.0 `.glb`（内嵌 PNG 贴图，且在 `EmissiveStrength > 1` 时写入 `KHR_materials_emissive_strength`）。

## 实时 SSGI 与交互式渐进光照贴图（`SSGIPass`、`ProgressiveLightMap`）

`SSGIPass`（`NewSSGIPass`、`SSGIOptions`、`SSGIInput`）与 `ProgressiveLightMap`（`NewProgressiveLightMap`、`ProgressiveLightMapOptions`、`ProgressiveLightConfig`）提供两套纯片元着色器实现的实时漫反射全局光照管线，无需计算着色器即可跨 WebGPU、Metal、Vulkan、OpenGL ES 3.0 与软件 GPU 运行：

- **屏幕空间全局光照（`SSGIPass`）**：在线性/HDR `SceneColor` 与 `Depth`（同时支持正向深度 `[0, 1]` 与反向深度 `[1, 0]`）上发射余弦加权半球光线（`RayCount` 2..16、`MaxSteps` 4..64、`BinarySteps` 0..8、`MaxDistance`、`Thickness`、`BounceClamp`），支持可选视图空间（`SSGINormalView`）或世界空间（`SSGINormalWorld`）法线纹理，或在 `Normal` 为 `nil` 时由带天空剔除的深度差分自动重构法线。时域重投影通过可选二维 `Velocity` 缓冲或自动 `PrevViewProj` 相机重投影融合历史帧（`TemporalAlpha`），结合 3×3 邻域方差钳制、NaN/Inf 过滤与深度/法线遮挡剔除消除拖影，随后按全分辨率或半分辨率（`HalfResolution`）执行 `DenoisePasses` 轮保边 à-trous 空间降噪。可直接采样 `Output()`，或通过 `Composite` / `CompositeWithScale`（支持可选反照率调制）叠加至目标纹理；每帧调用 `BeginFrame()`，镜头切换时调用 `ResetHistory()`，`Resize` 以延迟回收安全重建目标且稳态保持零堆分配。
- **交互式渐进 UV2 光照贴图累积（`ProgressiveLightMap`）**：通过 `Step` / `Accumulate` 按帧渐进累积双缓冲 `FormatRGBA16Float`（或在设备的采样器能读取时使用 `FormatRGBA32Float`）UV2 光照贴图。每次采样将投射体渲染到抖动反射阴影贴图（深度 + 自发光/直接光/上一轮反弹通量 + 场景相对世界位置 + 世界法线）与低差异天空/地面球面深度图，随后在 UV2 空间光栅化静态 `GPULightmapMesh` 接收体，以精确 `1 / N` 滑动平均融合软阴影方向光（`LightSpread`）、天空/地面半球 AO 与多反弹 VPL 溢色（`BounceIntensity`、`VPLSamples`），并可选执行 `DilationPasses` 轮 UV 接缝膨胀后写入稳定输出纹理。`SetLight` 与自动场景哈希检测在光源或网格变动时自动重置累积，达到 `MaxSamples`（`Converged()`）后 `Step` 变为零开销空操作，`Texture()` / `GPUTexture()` 从创建起保持稳定句柄，可在首次 `Step` 前直接绑定至 `PBRLightmap` 与 `LightmapRenderer`，在 `Close()` 或所属 `*core.Scope` 销毁时零 `Resources()` / `ResourceSummary()` 泄漏。

## 可移植着色器虚拟纹理（`VirtualTextureCache` / `RuntimeVirtualTexture`）

`VirtualTextureCache`（流式虚拟纹理 SVT）、`VirtualTextureFeedbackPass` 与 `RuntimeVirtualTexture`（运行时虚拟纹理 RVT）不依赖硬件稀疏纹理扩展或计算着色器，在所有 NSGo GPU 后端上实现可移植的着色器虚拟纹理：

```go
cache, err := render3d.NewVirtualTextureCache(cx, dev, render3d.VirtualTextureOptions{
	TileSize:           128,
	BorderPixels:       2,
	CacheCols:          4,
	CacheRows:          4,
	MaxUploadsPerFrame: 8,
})
if err == nil {
	defer func() { _ = cache.Close() }()
	vtID, _ := cache.RegisterVirtualTexture(prov.Desc("world"), prov)
	fb, _ := render3d.NewVirtualTextureFeedbackPass(cx, dev, render3d.VirtualTextureFeedbackOptions{
		Width:        128,
		Height:       72,
		CameraLayout: camBuf.Layout(),
	})
	defer func() { _ = fb.Close() }()
	// 每帧录制 fb.BeginPass / fb.DrawMesh 并提交编码器，随后在主通道前调用
	// fb.ScheduleReadback() 与 fb.FeedCache(cache, 8) 按预算流式上传可见页。
	_ = vtID
}
```

- **固定预算物理页缓存与无黑块回退**：`VirtualTextureCache` 分配固定显存大小的 RGBA8/sRGB 物理页图集（`CacheCols × CacheRows` 个 `(TileSize + 2*BorderPixels)²` 槽位，靠边缘纹素消除双线性跨页接缝），并为每张已注册虚拟纹理维护紧凑的多级 mip `RGBA8Unorm` 间接页表（最多同时注册 `MaxVirtualTextures = 255` 张）。每张纹理的 1×1 最粗根页常驻锁定且永不被 LRU 驱逐，页表自顶向下向未驻留子页传播最精细的已驻留祖先，保证高分辨率瓦片通过 `Device.WriteTextureRegion` 按需流式加载及 LRU 淘汰期间绝不出现黑块；过期未加载请求会跨帧自动清理（镜头切换时亦可调用 `ClearPending`），且新帧请求始终优先于旧帧请求。
- **低分辨率 GPU 可见性反馈与异步回读**：`VirtualTextureFeedbackPass` 以低分辨率运行 `VirtualTextureFeedbackWGSL`（按 X/Y 独立缩放屏幕空间 UV 导数以精确适配任意视口宽高比，并支持 `ReversedZ` 深度测试），将请求的 `(textureID, tileX, tileY, mip)` 编码写入环形缓冲的 `RGBA8Unorm` 渲染目标，录制过程绝不调用 `dev.Submit`（所有环形槽均在途时返回 `ErrFeedbackBusy` 并自动丢弃乱序到达的旧回调）。`ScheduleReadback`、`ConsumeFeedback`（`DecodeFeedbackPixels`）与 `FeedCache` 对请求去重、加权并排序以驱动按帧限额的 `ProcessUploads`。反馈像素不携带缓存标识，且每个缓存的纹理 ID 都从 1 开始，因此一个反馈 pass 只服务一个缓存：同一 pass 中针对第二个缓存的绘制会被拒绝，回读只交给录制它的缓存，SVT 缓存与每个 `RuntimeVirtualTexture` 各需一个反馈 pass；`VirtualTextureSampleWGSL` / `NewVirtualTextureSamplePipeline`（支持 `ReversedZ`、`SampleCount` 以及 sRGB 目标自动单次伽马编码）通过可移植屏幕空间导数计算 mip 并以单次页表查询采样物理图集。
- **地形与贴花按需烘焙的运行时虚拟纹理（`RuntimeVirtualTexture`）**：将多层 `TerrainMaterial` 混合（最多 `MaxTerrainLayers = 8` 层）与排序旋转的世界空间 `RVTDecal`（`DefaultRVTDecal`）按需烘焙到共享同一页表的同步双物理图集（sRGB 反照率 + 线性切线空间法线/粗糙度/金属度）中。`DrawFeedbackMesh`、`RequestWorldRect` 与 `ProcessBakes` 仅烘焙被请求的可见世界瓦片；`AddDecal`、`UpdateDecal`、`RemoveDecal`、`SetTerrainMaterial` 与 `InvalidateWorldRect` 仅将重叠（含边框扩展）的已驻留瓦片标脏就地重烘；`SampleRVTWGSL` / `NewRVTSamplePipeline`（支持 `ReversedZ`、`SampleCount`、连续世界 XZ 坡面切线法线扰动及 sRGB 目标自动单次伽马编码）用单次虚拟纹理查询完成地形 PBR 着色。动态偏移 uniform 环形缓冲在 `BeginFrame()` 重置并延迟回收旧对象，`Close()` 或所属 `*core.Scope` 销毁时幂等释放全部 `"virtual_texture"` 资源登记。

## 基于 `RayQuery` 的实时硬件光线追踪（`RayTracingScene`、`RTShadowPass`、`RTReflectionPass`、`RTAOPass`、`SVGFDenoiser`）

在支持 `dev.SupportsRayQuery()` 的设备（含 NSGo 软件 BVH 光线查询后端及 Metal/Vulkan/D3D12 硬件设备）上，`render3d` 与 `scenemodel` 提供基于内联 WGSL `wgpu_ray_query` 的实时光追通道与自动光栅回退（#4396）：

- **加速结构场景（`RayTracingScene` 与 `scenemodel.RayTracingBridge`）**：按网格缓存静态（`AccelBuildPreferFastTrace`）与动态（`AccelBuildAllowUpdate` + `UpdateBLASMesh`/`MarkBLASDirty` → `RefitBLAS`）`gpu.BLAS`，每帧构建或原地更新（`RefitTLAS`）`gpu.TLAS`（包含 3×4 行主序世界变换、指向逐实例 PBR/自发光/透明裁剪元数据的 24 位 `CustomIndex`，以及由 `LayerMask`/`ShadowMask` 经 `RTLayerMaskToRayMask` 映射的 8 位 `Mask`）。`scenemodel.RayTracingBridge` 直接同步 `scenemodel.Built` / `Drawable` 场景，并在 `SupportsRayTracing(dev)` 为 `false` 时自动切换至光栅回退模式。
- **RayQuery 光追通道（`RTShadowPass`、`RTReflectionPass`、`RTAOPass`）**：
  - `RTShadowPass` 支持最多 4 盏平行光（含太阳角直径软阴影）、点光源、聚光灯及矩形/圆盘面光源的硬/软阴影追踪，支持通过 `rayQueryGetCandidateIntersection` + `rayQueryConfirmIntersection` 进行 `AlphaMask` 镂空裁剪确认、`ShadowMode`（`ShadowOff`、`ShadowDoubleSided`、`ShadowOnly`）以及正向深度与 `ReversedZ` 深度缓冲。
  - `RTReflectionPass` 对 `TLAS` 执行 GGX 重要性采样光泽反射，完整捕获 `SSRPass` 无法看到的屏幕外与背面几何体，未命中时回退至天空/地平线/地面渐变环境色，并支持粗糙度截断与萤火虫亮度钳制。
  - `RTAOPass` 执行世界空间余弦半球光追环境光遮蔽，支持可配置的 `Radius`、`Bias`、`SamplesPerPixel`、`Intensity`、`Power` 与距离 `Falloff`。
- **时空降噪器（`SVGFDenoiser`）与自动光栅回退（`RayTracingPipeline`）**：`SVGFDenoiser` 结合时间重投影（支持可选 2D `Velocity` 速度缓冲或结合 `PrevCameraPos` 深度校验的 `PrevViewProj * InvViewProj` 相机重投影、深度/法线去遮挡剔除与防溢出钳制的一/二阶亮度矩方差估计）与多轮方差引导 à-trous 小波空间滤波（`step = 1, 2, 4, ...`），在 `Output()` 中输出降噪结果与滤波后亮度方差（`.rgb` 与 `.a`；多视角/双目场景按视角各自持有实例）。当设备不支持 `RayQuery` 时，各光追构造器返回包装 `ErrRayQueryUnsupported` 的错误；`RayTracingPipeline` 与 `scenemodel.RayTracingBridge` 自动探测 `SupportsRayTracing(dev)` 并经 `RunOrFallback` 回退到光栅 CSM、`SSRPass` 与 `SSAOPass`。全部 GPU 资源在 `render3d.Resources()` 下登记于 `"raytrace"`，采用动态偏移 uniform 环并在 `BeginFrame()` / `Close()` 时延迟回收。

## 3D 像素风渲染与风格化后处理通道（`PixelatedPass`、`HalftonePass`、`DotScreenPass`、`GlitchPass`）

面向复古 3D 像素风管线及 `PostComposer` 或独立编码器中的印刷网点/故障风格化后处理，`render3d` 提供纹素对齐低分辨率边缘着色通道与三个 WGSL 风格化 `PostPass` 阶段（#4310）：

- **3D 像素风管线（`PixelatedPass` / `RenderPixelatedPass`）**：按整数缩放因子分配低分辨率颜色（`RGBA8Unorm` 或 `RGBA16Float`）、深度（`Depth32Float`，支持正向深度、有限 `ReversedZ`、`Far = +Inf` 无限远反向深度及负正交 `Near`）及可选视图空间法线渲染目标（`lowW = max(1, displayW / PixelSize)`、`lowH = max(1, displayH / PixelSize)`）。将 `BeginColorPass` / `BeginNormalPass` 与 `Composite`（或 `PostComposer` 内的 `Execute`）配合 `SnapOrthoCameraToTexels`、`SnapPerspectiveCameraToTexels`、`TexelSnappedCamera`、`TexelSnappedCameraAt` 及 `TexelSnappedView` 使用，可彻底消除相机平移时的亚像素边缘抖动（“像素游动”），并可通过 `SetSubTexelOffset` 按返回的亚纹素小数偏移平滑滚动显示画面。`DepthEdgeStrength` 加深前景外轮廓（自动排除平滑倾斜平面），`NormalEdgeStrength` 提亮 1 像素凸法线折痕（抑制凹角、保留低粗糙度 G-buffer 法线，并在 `EnableNormalTarget` 为 false 时从深度自动重构视图法线），最终以锐利 `FilterNearest` 上采样并自动适配 sRGB 交换链单次伽马编码。
- **风格化 `PostPass` 阶段（`HalftonePass`、`DotScreenPass`、`GlitchPass`）**：
  - `HalftonePass`（`HalftoneConfig`）渲染分通道旋转的 RGB、四色减色 CMYK 玫瑰花网点或单色 `Greyscale` 半调网屏，支持 `HalftoneDot`、`HalftoneEllipse`、`HalftoneLine` 与 `HalftoneSquare` 图元、确定性逐格 `Scatter` 抖动以及 `Linear` / `Multiply` / `Add` / `Lighter` / `Darker` 混合模式。
  - `DotScreenPass`（`DotScreenConfig`）渲染经典斜向单色网点滤镜（`Center`、`Angle`、`Scale`、`Intensity`）。
  - `GlitchPass`（`GlitchConfig`）提供确定性种子驱动的水平条块位移、RGB 色差分离与扫描线/噪点调制，支持 `Trigger` 与 `Wild` 爆发模式（`UseContextFrame` 自动跟随 `PostContext.FrameIndex` 与 `Camera.Time`）。
- **生命周期与稳态零分配**：四个通道均实现 `PostPass`（`PostColorSpaceInherit`，可在 `ToneMapPass` 前后自由编排，直出 `FormatRGBA8UnormSRGB` 无双重伽马），同时暴露独立 `Apply` 辅助方法；采用每帧 `BeginFrame()` 重置的动态偏移 uniform 环与事务性 `Resize` / `SetPixelSize` 延迟回收机制，全部 GPU 资源分别登记于 `render3d.Resources()` 的 `"post_pixelated"`、`"post_halftone"`、`"post_dot_screen"` 与 `"post_glitch"`，在 `Close()` 或所属 `*core.Scope` 销毁时零泄漏释放。

## GPU 3D 线段、边缘/线框提取与 glTF 线段图元（`LineMesh`、`LinePipeline`、`FatLinePipeline`）

面向支持深度测试的 3D CAD 工程视图、线框叠加、导航路径、激光束以及包含曲线的 glTF 资产，`render3d` 提供常驻 GPU 线段缓冲、两套可移植 GPU 线段渲染管线与网格边缘/线框提取工具，并在 `scenemodel` 中原生接入（#4256）：

- **线段几何（`LineMesh`、`GPULineMesh`）**：支持 `LineModeSegments`（`TopologyLineList`）、`LineModeStrip`（`TopologyLineStrip`）与 `LineModeLoop`（闭合折线，自动补全闭合段累积弧长），包含必填 `Positions`、可选 sRGB `Colors` 或线性 `LinearColors`、可选累积弧长 `Distances`（由 `ComputeLineDistances()` 计算）与可选 `Indices`。`UploadLineMesh` 同时上传 1 px 顶点/索引缓冲与每段 64 字节的实例缓冲（`FatLineInstanceStride`），在 `render3d.Resources()` 下以 `"lines"` 登记并支持 `Retained` 设备丢失恢复。
- **1 px `LinePipeline` 与可移植屏幕空间粗线 `FatLinePipeline`**：
  - `LinePipeline` 绘制支持正向深度与 `ReversedZ` 深度测试的 1 px 硬件线段（`TopologyLineList` / `TopologyLineStrip`），支持逐顶点线性颜色插值、染色与透明度、可选透明裁剪/混合、`targetFormat.IsSRGB()` 单次伽马感知，以及基于累积弧长的虚线模式（`DashSize`、`GapSize`、`DashOffset`、`DashScale`）。
  - `FatLinePipeline` 在顶点着色器中将每条线段实例展开为屏幕空间四边形（在 WebGPU、Metal、Vulkan、D3D12、GLES3 与 `SoftwareRenderer` 上行为一致），在透视除法前于裁剪空间对穿过近平面的线段执行精确裁剪，防零长退化线段，支持恒定像素宽度（`WorldUnits: false`）与透视世界单位宽度（`WorldUnits: true`）、SDF 抗锯齿边缘、`LineCapRound` / `LineCapButt` / `LineCapSquare` 端帽（圆帽在折线拐角自然形成平滑圆角连接）及透视精确的三维弧长虚线。两套管线均采用带 `BeginFrame()` / `Close()` 延迟回收的动态偏移 uniform 环。
- **网格提取与 glTF 集成**：`ExtractEdges(m, creaseAngle)` 在焊接硬边法线拆分重合顶点后提取边界边、折痕边（相邻面夹角大于 `creaseAngle`）与非流形边（24 顶点拆分立方体在 15 度阈值下精确提取 12 条外棱，省略共面面对角线）；`ExtractWireframe(m)` 输出去重后的唯一三角形边。`scenemodel.Build` 将 glTF 的 `ModeLines`、`ModeLineStrip` 与 `ModeLineLoop` 图元解析到 `Built.Lines`，`scenemodel.Renderer` 按节点变换、可见性、视口/裁剪矩形与 `AlphaMode` 进行深度测试绘制。

## MatCap、可移植线框与逐材质法线/深度着色（`MatcapPipeline`、`WireframePipeline`）

面向无光照雕刻/风格化预览、不依赖硬件 `PolygonModeLine` 的全后端线框渲染，以及光照场景内单物体的法线/深度检视（#4267）：

- **球面 MatCap 着色（`MatcapMaterial`、`MatcapPipeline`）**：通过带极点保护（`|viewDir.y| > 0.999`）的视线正交基将视图空间法线透视精确地映射到球面 MatCap 纹理（`Texture` 为 nil 时自动回退到内置 1×1 白色纹理，算法与 Three.js `MeshMatcapMaterial` 一致），支持线性 RGBA `Color` 染色与透明度、`AlphaOpaque` / `AlphaMask` / `AlphaBlend` 模式、可选切线空间 `NormalMap` 扰动（`NormalScale`、`DrawWithTangents` / `UploadMatcapTangents`）以及 `DoubleSided` 背面 `front_facing` 法线翻转。导出 CPU 参考函数（`EvaluateMatcapUV`、`PerturbMatcapNormal`、`ShadeMatcapCPU`）与 WGSL 计算逐项对齐。
- **可移植重心线框（`WireframeMaterial`、`WireframePipeline`、`BuildWireframeMesh`、`UploadWireframeMesh`）**：将任意带索引或非索引 `Mesh` 展开为带顶点重心坐标的三角形网格（`WireframeVertexLayout`），片元阶段利用 `fwidth(bary)` 实现抗锯齿边线，并在屏幕导数为零的后端（如 `gpu.NewSoftwareRenderer`）自动回退到平滑重心线宽。支持像素级 `LineWidth`、边线颜色与透明度 `Color`、可选内部填充 `FillColor` / `FillOpacity`（`0` 丢弃内部像素呈透明纯线框，`> 0` 呈实体/半透明填充叠加清晰线框）、`DoubleSided`、`DepthWrite`、`NoDepthTest`、正向/反向深度（`ReversedZ`）以及 sRGB 目标单次伽马编码。
- **`scenemodel.Material` 逐材质着色覆盖**：在常规光照场景中可为任意部件单独设置 `Shading` 为 `MaterialShadingMatcap`（配合 `Matcap` 或 `MatcapImage`）、`MaterialShadingNormal` 或 `MaterialShadingDepth`，或开启 `Wireframe: true`（`WireframeColor`、`WireframeWidth`），与场景中其他 PBR 物体互不影响。`scenemodel.Renderer` 按目标颜色格式（`colorFormatFor`）、MSAA 采样数（`sampleCountFor`）、HDR/泛光线性输出、混合、剔除与深度状态惰性缓存管线，将 `BeginFrame()` 转发给所有已缓存的 MatCap/线框管线，完整遵循 `SetViewportRect`/`SetScissorRect`、`RenderOrder`、`SkipFrustumCull` 与 `LayerMask`，并在 `Close()` 时零泄漏释放全部 GPU 资源。


## GPU 原生立方体贴图捕获、GPU PMREM 预过滤与棚拍环境 IBL（`CubeRenderTarget`、`CubeCamera`、`GPUPMREMGenerator`、`StudioEnvironmentHDRCubemap`）

面向实时环境反射、动态日夜 IBL 更新以及零外部资产的 PBR 材质检视，`render3d` 与 `scenemodel` 提供无 CPU 回读停顿的 GPU 原生立方体贴图渲染、片元着色器 GGX PMREM 预过滤与程序化棚拍柔光箱环境（#4268）：

- **GPU 立方体渲染目标与六面相机（`CubeRenderTarget`、`CubeCamera`）**：`CubeRenderTarget` 分配 6 层 `gpu.DimCube` 颜色纹理（支持 `FormatRGBA16Float`、`FormatRGBA8Unorm`、`FormatRGBA8UnormSRGB` 与可配置 `MipLevels`）及可选共享正方形深度缓冲（`Depth24Plus`、`Depth24PlusStencil8` 或 `Depth32Float`，同时支持正向深度与 `ReversedZ`），在单个命令编码器内直接写入各立方体面 `ArrayLayer` / `MipLevel`，全程零 `ReadTexture` 停顿；`GPUCubemap()` 返回非持有 `*GPUCubemap` 视图供 `SkyboxPipeline`、`GPUIBLBuffer`、`ProbeIBLUniform` 和 `GPUPMREMGenerator` 绑定，调用其 `Close()` 为安全空操作，杜绝重复释放。`CubeCamera` 管理与 `ProbeFaceViewProj` 一致的六个 90 度视角矩阵（保留 `FrontCCW` + `CullBack` 绕序，并在捕获时通过 GPU 无损垂直翻转提交至对应立方体层以精确匹配采样方向），支持一次性 6 面捕获（`Update` / `CaptureAll`）与每帧 1 面均摊捕获（`UpdateNextFace` / `CaptureFaces`）。
- **可移植 GPU PMREM 预过滤（`GPUPMREMGenerator`）**：通过纯片元着色器经 `gpu.ColorAttachment{MipLevel, ArrayLayer}` 逐面逐 mip 执行 Karis GGX 重要性采样（无需计算着色器，兼容 WebGL 2 / GLES 3.0、Metal、Vulkan、D3D12、WebGPU 与软件渲染后端），使用每帧 `BeginFrame()` 重置的可扩容动态偏移 uniform 环形缓冲。支持全量预过滤（`Prefilter`）、单切片预过滤（`PrefilterSlice`）、均摊增量预过滤（`PrefilterNext`）、原地更新源贴图（`UpdateGPUCubemapHDR`）以及轻量 L2 球谐辐照度计算（`IrradianceSHFromFaceAverages`、`ReadIrradianceSH`）。在 `scenemodel` 中，`SkyDoc.Update`（`"automatic"`、`"incremental"`、`"everyFrame"`）经由 `Renderer.RecordSkyIBL`（`Renderer.RecordScene` 自动调用）驱动运行时 GPU PMREM 更新，同时 `scenemodel.BakeReflectionProbeGPU` 提供零 `ReadTexture` 停顿的 GPU 反射探针烘焙路径。
- **程序化棚拍柔光箱环境（`StudioEnvironmentHDRCubemap`、`sky.kind: studio`）**：通过封闭中性无影墙影棚射线盒交与顶置主柔光箱、暖色侧主光板、冷色补光板及背轮廓光条生成确定性、零外部资产的线性 HDR 立方体贴图（支持旋转变体 `StudioEnvironmentHDRCubemapRotated`），并在场景 YAML 中作为 `sky.kind: studio` 预设开放（`iblIntensity` 默认为 `1`）。所有 GPU 资源在 `render3d.Resources()` 下分别登记于 `"cube_rt"` 与 `"gpu_pmrem"`，在 `Resize` / `BeginFrame()` 时延迟回收，在 `Close()` 或所属 `*core.Scope` 销毁时零泄漏释放。

## 3D 点云与 glTF `ModePoints`（`PointCloud`、`PointsMaterial`、`PointsPipeline`）

面向激光雷达扫描、摄影测量、星空、科学可视化以及 glTF/PCD/PLY `ModePoints` 资产，`render3d` 提供紧凑 GPU 点云缓冲与可移植相机对齐四边形展开管线，并在 `scenemodel` 中原生接入（#4257）：

- **点云数据与 GPU 缓冲（`PointCloud`、`GPUPointCloud`）**：包含必填 `Positions`、可选 sRGB `Colors` 或线性 `LinearColors`、可选逐点尺寸倍率 `Sizes`，并提供 `Bounds()` 与 `Validate()`。`UploadPointCloud` 将每个点打包为 32 字节（`PointCloudStride`），在 `render3d.Resources()` 下以 `"point_cloud"` 登记并支持 `Retained` 设备丢失恢复；`GPUPointCloud.Update` 在新点数不超过当前容量时原地 `WriteBuffer` 更新，超出容量时按需重新分配。
- **材质、尺寸衰减与渲染管线（`PointsMaterial`、`PointsPipeline`）**：通过实例化 4 顶点相机对齐四边形展开每个点（在 WebGPU、Metal、Vulkan、D3D12、GLES3 与 `SoftwareRenderer` 上表现一致），支持恒定屏幕像素尺寸（`SizeAttenuation: false`）与透视世界空间衰减（`SizeAttenuation: true`）、逐点颜色/尺寸相乘、硬边或柔边圆形 `CircleDisc` 裁剪、带纹理的 `AlphaOpaque` / `AlphaMask`（`AlphaCutoff`） / `AlphaBlend` 精灵、正向与 `ReversedZ` 深度测试、`colorFmt.IsSRGB()` 单次伽马处理、带 `BeginFrame()` 延迟回收的动态偏移 uniform 环，以及在关闭衰减、无纹理、非圆形且 `Size <= 1` 时的 1 px `gpu.TopologyPointList` 快速路径。
- **glTF `ModePoints` 集成**：`scenemodel.Build` 将 glTF `ModePoints` 图元（`POSITION`、可选 VEC3/VEC4 `COLOR_0`、可选标量 `_RADIUS` 或 `_SIZE`、索引、`BaseColor`、`BaseColorTexture`、`AlphaMode` 与 `AlphaCutoff`）解析到 `Built.PointClouds`，`scenemodel.Renderer` 按节点变换、可见性、动态 `Add`/`Remove` 及 `BeginFrame()`/`Close()` 生命周期执行深度测试绘制。其中 `_RADIUS`（Blender / headless-kiln 约定，与 `_SIZE` 同时存在时优先）表示物体空间半径，换算为直径（`2 * radius`）写入 `Cloud.Sizes` 并设置 `Size: 1` 与 `SizeAttenuation: true`；`_SIZE` 表示逐点尺寸倍率，沿用 `DefaultPointSize` 与 `SizeAttenuation: false`。非有限值或负值会被钳制为 `0`，非标量访问器或与 `POSITION` 数量不匹配时返回构建错误（#4868）。

## 逐槽位 UV 变换、`TEXCOORD_1` 与表面贴图（`MaterialSlotUVs`、`SurfaceMapRenderer`）

面向包含旋转或逐槽位 `KHR_texture_transform`、双 UV 通道（`TEXCOORD_0` / `TEXCOORD_1`）及扩展表面贴图的 glTF 与 PBR 材质，`render3d` 扩展了 `UVTransform` 与 `Material`，并提供按需编译变体的 GPU 管线、CPU 参考求值器及 `scenemodel` 原生集成（#4265）：

- **扩展 `UVTransform` 与逐槽位 `SlotUVs`**：`UVTransform` 新增 `Rotation`（弧度，遵循 glTF `KHR_texture_transform` 在左上角原点 UV 空间的逆时针约定）与 `Center`（旋转/缩放枢轴，默认 `(0, 0)`），提供 `TransformUV`、`Affine2x3`（`T(Offset) * T(Center) * R(Rotation) * S(Scale) * T(-Center)`）、`Matrix3`、`UVTransformFromGLTF` 以及 `TextureUV`（`Transform` + `UVSet` `0` 或 `1`）。`Material.SlotUVs`（`MaterialSlotUVs`）为 BaseColor、MetallicRoughness、Normal、Occlusion、Emissive、Alpha、Bump、Displacement、Detail 与 FlowMap 十个槽位独立配置变换与 UV 通道而不破坏性改写 `Mesh.UVs`；`UploadUV2Buffer` 将 `Mesh.UV2s` 上传为独立顶点缓冲（`UV2VertexLayout`）。
- **表面贴图与按需 WGSL 变体（`SurfaceMapRenderer`、`SurfaceMapWGSL`、`EvaluateSurfaceMaterial`）**：支持独立灰度 `AlphaMap`（与 `BaseColorTexture.A` 独立相乘，兼容 `AlphaMask` 与 `AlphaBlend`）、屏幕空间偏导数 `BumpMap` + `BumpScale`（基于 `dpdx`/`dpdy` 的 Mikkelsen 表面梯度扰动，带零偏导保护）、顶点阶段 `DisplacementMap` + `DisplacementScale` + `DisplacementBias`（经 `textureSampleLevel(..., 0.0)` 采样并沿 `localNormal` 位移后再做 MVP 投影）、`DetailFeature`（`Albedo`、RNM `Normal`、`Mask`、`UVSet`、`Blend`、`DetailNormalScale`）、`AnisotropyFeature.FlowMap`（RG `[0, 1] -> [-1, 1]` 切平面方向旋转）以及逐材质 `EnvMap` + `EnvMapRotation`（`EnvMapRotationY`）+ `EnvMapIntensity` 覆盖场景 IBL。着色器按启用的 `SurfaceMapFeatureFlags` 位掩码懒编译（严格满足单阶段 `<= 16` 纹理/采样器及 `< 65,536` 字节 WGSL 上限），采用带 `BeginFrame()` / `Close()` 延迟回收的动态偏移 uniform 环、单次伽马 `targetFormat.IsSRGB()` 感知、正向/反向深度与 `Retained` 设备丢失恢复；`DisplaceVertex`、`PerturbBumpNormal`、`BlendDetailAlbedo`、`BlendDetailNormalRNM`、`ApplyFlowMapTangent` 与 `EvaluateSurfaceMaterial` 提供完全一致的 CPU 参考实现。
- **`scenemodel` glTF 与渲染器集成**：`scenemodel.Build` 将各槽位的 `KHR_texture_transform` 与 `TEXCOORD_0` / `TEXCOORD_1` 直接保留到 `scenemodel.Material.SlotUVs` 与 `Mesh.UV2s`（不烘焙破坏 `Mesh.UVs`），并将扩展贴图（清漆、透射、厚度、绒光、次表面、镜面反射、虹彩与各向异性）的通道与变换保留到 `scenemodel.Material.LobeUVs`。`scenemodel.Renderer` 在标准管线上按每张贴图各自的 UV 通道与变换采样，阴影、各光照层、贴花与 SSAO 照常绘制，所用的着色器变体在材质第一次需要时编译；带有这类贴图的蒙皮部件在 CPU 上蒙皮。只有使用扩展表面贴图的受光部件才走表面贴图管线。贴图读取 `TEXCOORD_1` 以上通道的材质，其读取的通道会成为网格的前两套 UV（`Mesh.UVs` 与 `Mesh.UV2s`），其余通道排在其后；读取三个或更多不同通道时，不在这两套之内的贴图读取第一套。

## 任意世界空间裁剪平面（`ClipPlane`、`ClipPlanes`、`GPUClipPlanes`）

面向建筑剖切、CAD 横截面、内部结构检视与传送门裁剪等无需改动网格几何体的场景，`render3d` 与 `scenemodel` 支持最多 `MaxClipPlanes`（8）个任意世界空间裁剪平面（#4263）：

- **平面数学、并集/交集模式与 CPU 对齐（`ClipPlane`、`ClipPlanes`）**：每个 `ClipPlane`（`Normal`、`Distance`，可通过 `NewClipPlane` 或 `ClipPlaneFromPointNormal` 构造）丢弃满足 `dot(worldPos, Normal) + Distance < 0` 的片元并保留边界点（`== 0`）。`ClipPlanes` 支持并集模式（`Intersection: false`，默认：任一有效平面裁剪即丢弃）与交集模式（`Intersection: true`：仅当全部有效平面均裁剪时丢弃），自动过滤零长度或非有限法线并截断至最多 8 个平面（`Sanitized`、`ShouldClip`、`EvaluateMaterial`、`EvaluateOpticalMaterial`、`EvaluateUnlitAt`）。
- **`render3d` 内置管线与阴影裁剪（`GPUClipPlanes`、`ShadowCutout`）**：`NewGPUClipPlanes` 上传 144 字节 `ClipPlanesUniform`，通过 `MaterialPipelineOptions`、`ExtendedMaterialPipelineOptions`、`OpticalMaterialPipelineOptions`、`LitPBRPipelineOptions`、`UnlitPipelineOptions` 与 `ToonPipelineOptions` 的 `ClipPlanesLayout` 绑定；未设置 `ClipPlanesLayout` 时零额外着色器变体开销。在 `ShadowCutout` 上设置 `ClipPlanes` / `SecondaryClipPlanes` 可于片元阶段裁剪平行光、级联、聚光、聚光图集与点光源阴影投射体（`DrawCutoutCaster`），未裁剪投射体仍走纯顶点深度路径。
- **`scenemodel.Renderer` 全局与逐材质裁剪**：通过 `Renderer.SetClipPlanes`（`ClipPlanes`，于下一次 `Prepare` / `PrepareScene` 生效）设置全局世界空间裁剪平面，并可在单个部件上设置可选 `Material.ClipPlanes`；两组平面独立求值，支持全局交集与局部并集自由组合，覆盖 PBR、扩展/特性 PBR、无光照、卡通、MToon、透射、GPU 蒙皮、反面壳描边、SSAO 深度预处理、SSR G-buffer 与辅助（`ShadingNormal`/`ShadingDepth`/`ShadingObjectID`）通道，且不新增任何采样纹理或采样器绑定。裁剪着色器变体与逐部件裁剪 uniform 缓冲仅在启用裁剪时惰性创建（未启用时零开销）；`ClipShadows: true` 将静态与 CPU 蒙皮的裁剪阴影投射体路由至片元镂空阴影通道，使光照能进入剖切内部，`ClipShadows: false` 则保留完整未裁剪阴影。烘焙光照贴图部件、`MaterialShadingMatcap`、`Wireframe: true`、自定义 `.wgsl`/`.kage` 着色器、地形/植被与 GPU 蒙皮阴影投射体不执行裁剪平面。

## 阴影捕获材质、逐物体 `ReceiveShadow` 开关与正交地面接触阴影（`ShadowCatcherMaterial`、`ContactShadowPass`）

面向 AR 与 3D 叠 2D 合成、风格化道具以及无方向光的纯 IBL 棚拍展示台，`render3d`、`sceneformat` 与 `scenemodel` 提供逐物体阴影接收开关、透明阴影捕获材质与正交地面接触阴影管线（#4269）：

- **逐物体 `ReceiveShadow` 开关（`NoReceiveShadow`、`ObjectDoc.ReceiveShadow`）**：在 `PBRDrawUniform.visibility.y` 与 `MaterialUniforms` 中使用默认开启的排除位 `VisibilityNoReceiveShadowBit`（`1 << 18`），开放于 `PBRMaterial`、`PBRDrawUniform`、`Material`、`DrawItem`、`scenemodel.Material`/`Part`/`Drawable` 与 `sceneformat.ObjectDoc.ReceiveShadow *bool`（v4 YAML `receiveShadow`，默认 `true`，支持无损往返与三方合并）。设为 `NoReceiveShadow: true`（或 `receiveShadow: false`）时跳过网格绘制体的方向光/CSM、聚光灯与点光源阴影贴图采样，同时保持直接光、IBL 与自身投射阴影互不干扰（地形分块始终接收阴影）。
- **透明阴影捕获材质（`ShadowCatcherMaterial`、`ShadowCatcherPipeline`、`ShadowCatcherWGSL`）**：根据当前启用的方向光/CSM、聚光灯/图集与点光源阴影贴图输出 `vec4(ShadowColor, (1 - combinedVisibility) * ShadowOpacity)`——完全受光区域 alpha 为 `0`，阴影区域平滑变暗，可直接叠放在透明背景或天空盒之上。在 `scenemodel.Material` 中设置 `ShadowCatcher: true`（配合 `ShadowColor`、`ShadowOpacity`）即可由 `scenemodel.Renderer` 直接渲染。
- **正交地面接触阴影（`ContactShadowPass`、`ContactShadowConfig`）**：从地面下方朝上以正交相机捕获 `Center.Y` 以上 `Far` 范围内的深度，转换为随高度衰减的阴影 alpha（`Darkness`），经可分离高斯模糊 ping-pong 通道（`Blur`）后，在主通道中以 alpha 混合投射柔和地面阴影四边形（`Opacity`、`Color`、`DepthBias`）。同时支持静态一次性/限帧烘焙（`Static: true` / `Frames`，可通过 `Invalidate` / `Bake` 重新烘焙）与动态逐帧更新，并在 `scenemodel.Renderer` 中通过 `SetContactShadows`、`InvalidateContactShadows`、`BakeContactShadows`、`RecordContactShadows` 与 `DrawContactShadows` 自动集成。全部 GPU 资源采用 `BeginFrame()` 重置的动态偏移 uniform 环形缓冲与延迟回收机制，`Close()` 时零泄漏释放。

## 逐材质管线与渲染状态（`PipelineRenderState`、`StencilState`、`BlendPreset`）

面向传送门、异形镜面、X 光透视遮罩、阴影体、硬件贴花深度偏移、预乘/减法混合特效、低多边形平面着色以及不受雾效或色调映射影响的精确色彩表面，`render3d`、`scenemodel` 与 `resource` 开放完整的逐材质管线与着色状态（#4262）：

- **可复用 `render3d.PipelineRenderState`**：配置 `ColorWriteMask` / `NoColorWrite`（零值默认 `gpu.ColorWriteAll`；`NoColorWrite` 或 `gpu.ColorWriteNone` 禁用全部颜色写入）、`Blend *gpu.BlendState` 或 `BlendPreset`（`Normal`、`Add`、`Multiply`、`Screen`、`PremultipliedAlpha`、`Subtractive`）与 `BlendConstant`、`DepthCompare`、`DepthWrite`、硬件 `DepthBias` / `DepthBiasSlopeScale` / `DepthBiasClamp`，以及完整 `StencilState`（`Front`、`Back`、`ReadMask`、`WriteMask`、`Reference`）。已接入 `MaterialPipelineOptions`、`ExtendedMaterialPipelineOptions`、`LitPBRPipelineOptions`、`CustomShaderDesc`（在 `CustomMaterial.Bind` 中自动调用 `SetStencilReference` / `SetBlendConstant`）以及 `scenemodel.Material`（按需惰性缓存专用管线，默认状态下零额外编译，并在 `Renderer.Close()` 中完整释放）。`StencilFeature.MaskRenderState` 与 `StencilFeature.PassRenderState` 将 `StencilOutline` 与 `StencilXRay` 直接映射到 `PipelineRenderState`。
- **逐材质着色标志（`NoFog`、`NoToneMap`、`FlatShading`、`Dithering`）**：在 `render3d.Material`、`render3d.PBRMaterial` / `PBRDrawUniform`、`scenemodel.Material` 及 `resource.Material` YAML（`noFog`、`noToneMap`、`flatShading`、`dithering`）中提供。`NoFog` 跳过 `apply_fog`；`NoToneMap` 跳过色调映射并保持精确的 sRGB/线性编码；`FlatShading` 通过 `dpdx`/`dpdy(world_pos)` 计算几何面法线并在导数退化时安全回退；`Dithering` 对 8 位输出执行交错梯度噪声去色带抖动。

