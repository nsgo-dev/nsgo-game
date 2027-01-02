---
title: scenemodel
description: 从 YAML 加载整个 3D 场景，在 GPU 上绘制、无头渲染或导出 glTF。
group: 3D 与实时渲染
order: 98
---

`game/scenemodel` 为[场景文件](editor.md)中的对象提供 3D 外观，让 3D 关卡和 2D 关卡一样，是一个人和 AI 都能编辑、能在代码审查中阅读的文本文件，而不必在 Go 代码里拼装。对象在 `mesh` 中指定一个内置基本形体，在 `model` 中指定一个 glTF、OBJ 或 STL 模型，或在 `gridMap` 中指定一个模块化 3D 网格地图，`scenemodel.Build` 把场景变成一棵 `scene3d` 节点树，节点上带着各自的几何体、材质和包围盒，可直接交给 `render3d.Queue` 或本包自己的 `Renderer`。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
```

## 字段

```yaml
version: 2
name: Courtyard
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
        material: materials/stone.material.yaml
      - id: crate
        x: -1
        "y": 0.5
        rotY: 0.4
        model: models/crate.glb
      - id: lid
        x: 1.5
        "y": 0.1
        model: models/crate.glb
        modelNode: Lid
      - id: ball
        x: 0.9
        "y": 0.5
        mesh: sphere
        material: materials/teal.material.yaml
```

| 字段 | 含义 |
| --- | --- |
| `mesh` | 内置基本形体：`box`（边长 1）、`sphere`（直径 1）、`plane`（XZ 平面上 1 × 1，朝向 +Y）、`cylinder`（直径 1、高 1）或 `capsule`（直径 1、高 2），以对象原点为中心，圆形的轴沿 Y，因此对象的缩放就是以米为单位的大小。其他取值会被拒绝。 |
| `subdivide` | 版本 4，需要 `mesh` 或位于 CSG 根对象上，不能与 `model` 同时使用。`{levels: 1..3}` 在绘制前用 Loop 细分（`render3d.Mesh.Subdivide`）平滑几何，因此 `mesh: box` 加 `subdivide: {levels: 2}` 会画成一个圆润的团块。基本形体按名称和细分级数缓存；CSG 根对象细分整个组合结果，材质边界保持相连，每个部分保留自己的材质，CSG 缓存键包含细分级数。生成的 CSG 碰撞体仍使用未细分的网格。CSG 子对象不能设置它。覆盖项会替换级数，覆盖项中的 `levels: 0` 会移除继承来的设置。结果超过 `render3d.MaxSubdivideTriangles` 时，构建失败并返回指向 `subdivide` 的 `*sceneformat.FieldError`。 |
| `model` | 版本 2。对象绘制的模型，用从项目根目录起、以斜杠分隔的路径指定：`.gltf` 文件（它的单独缓冲区和图片从同一目录读取）、`.glb` 文件，或在加载时转换为 glTF 的 OBJ（`.obj`）或 STL（`.stl`）文件（[OBJ 与 STL 模型](#obj-与-stl-模型)）。没有 `modelNode` 或 `modelMesh` 时，对象绘制模型默认场景（没有默认场景时取第一个场景，没有场景时取所有没有父节点的节点）的每个节点，每个都作为对象的子节点，带有它的 glTF 变换。被 `KHR_node_visibility` 标为 `visible: false` 的节点连同子树以隐藏状态构建（`scene3d.Node.Visible` 为 false，`SetVisible(true)` 即可显示），节点的 `extras` 以 `json.RawMessage` 附加在其场景节点的 `scenemodel.ExtrasAttachmentKey` 下。不能与 `mesh` 同时使用。 |
| `modelNode` | 版本 2，需要 `model`。模型中第一个叫这个名字的节点，画在对象的节点上，它的后代作为子节点；对象自己的变换与 `visible` 取代该节点的。 |
| `modelMesh` | 版本 2，需要 `model`，不能与 `modelNode` 同时使用。模型中第一个叫这个名字的网格，画在对象原点。 |
| `morphWeights` | 版本 4，需要 `model`。对象所绘制网格的变形目标权重，以目标名（来自 glTF 网格的 `extras.targetNames`，回退到图元 extras 和目标 accessor 名称）或索引（`"0"`、`"1"`……）为键，例如 `{ thin: 0.0, angle: 1.0 }`。每个权重取代所有拥有该目标的已绘制网格上该目标的权重，同一目标同时用名字和索引指定时以名字为准，没有指定的目标保留 glTF 文件中的权重。权重必须是有限值，`Build` 会把没有任何已绘制网格拥有的键报告为 `morphWeights.<键>` 处的错误。在覆盖中它替换整个映射，`{}` 会清空它。 |
| `shaderParams` | 版本 4。对象自定义 `shader` 材质参数的取值，按种类和名称组织，与材质文件的 `params` 相同（`float`、`vec2`、`vec3`、`vec4`、`color`；纹理仍用材质的），例如 `{ float: { gain: 0.5 }, color: { tint: "#ff8040" } }`。它们只替换这个对象的材质取值，因此共用同一着色器材质的对象仍共用一条管线，各自以自己的取值绘制。对象的自定义着色器材质都没有以该种类声明的名称时，`Build` 会把它报告为 `shaderParams.<种类>.<名称>` 处的错误；`Built.SetShaderParam` 在运行时修改或删除取值，从下一次 `Prepare` 起生效。 |
| `modelLights` | 版本 4，需要 `model`。为 `true` 时，模型的 `KHR_lights_punctual` 光源会成为挂在其 glTF 节点所建节点上的 3D 光源，因此会跟随对象：使用 `modelNode` 时只取该节点子树中的光源，使用 `modelMesh` 时没有光源。默认关闭，因此带光源的模型不会改变已有场景。 |
| `modelLightIntensity` | 版本 4，需要 `model`。模型光源强度的有限非负乘数，未设置时为 1。glTF 光源强度是光度学单位（点光和聚光为坎德拉，方向光为勒克斯），而场景光源的 `intensity` 是无单位的缩放，各导出器也不同（Blender 提供 Standard、Unitless 和 Raw 三种光照模式），因此用它让模型光源适配场景。 |
| `gridMap` | 版本 2。模块化 3D [`*.gridmap.yaml` 文件](world3d.md#模块化-3d-gridmap)，用从项目根目录起、以斜杠分隔的路径指定。`Build` 加载网格地图及其 glTF `meshLibrary`，调用 `world3d.GridMap.BuildInstances`，为每个瓦片实例创建共用 `MeshID` 和 `MaterialID` 的子节点，并按 `GridMap.Bounds()` 设置对象节点的 `LocalBounds`。不能与 `mesh` 或 `model` 同时使用。 |
| `gridMapColliders` | 版本 4，需配合 `gridMap`。`boxes` 让 `BuildPhysics` 按对象位姿加入 `GridMap.AddCollidersToWorld` 生成的静态刚体（`Physics.GridMapBodies`）；`mesh` 改为加入一个由瓦片 glTF 几何构成的静态三角网格。省略时网格地图没有碰撞体。 |
| `array` | 版本 4，需要 `mesh` 或 `model`，不能与 `gridMap`、`terrain` 或 `csg` 同时使用。重复对象的网格或模型：`{ count: N, offset: [x, y, z], rotate: [rx, ry, rz], pivot: [x, y, z] }`。`count`（1 到 4096）是副本数，包括原对象；`offset` 是每一步的平移，以对象局部单位计；`rotate` 是每一步的旋转，以弧度计，组合方式与 `rotX`、`rotY`、`rotZ` 相同；`pivot` 是这个旋转绕着转的对象局部点；三者默认都是零。第 `i` 个副本（从 0 开始）的局部变换是 `T(pivot) · R(i·rotate) · T(-pivot) · T(i·offset)`，因此各步不会累积，第 0 个副本就是对象自身。`count` 大于 1 时，`Build` 把每个副本画在对象节点的子节点 `<id>_array_<i>` 上；这些副本共用 `MeshID` 和 `MaterialID`，因此会合批，保留对象的 ID、`castShadow`、`layers`、`visibilityRange`、`skipOcclusion` 和 `extraCullMargin`，并随对象一起移动。对象的 `children` 不会被重复。`count` 为 1 时构建出的节点与不写 `array` 时相同。 |
| `material` | 一个[材质文件](resources.md)。用在基本形体上时它就是表面，没有时为白色、非金属、完全粗糙；用在模型或网格地图上时它替换模型或瓦片库的所有材质（但模型自带的 glTF `COLOR_0` 顶点颜色仍会乘到覆盖材质的基础色和 alpha 上），除非对象设置了 `materialOverlay: true`：此时保留模型自身的每个材质及其贴图，只把文件的 `shading`、`toon`、`outline` 和 `rim` 叠加上去，每个 glTF 材质各得一个材质，于是带贴图的模型无需重新上色就能使用卡通着色和描边。它的基础色、自发光颜色、背光色和 `outline.color` 都是 sRGB，会转换为线性光；不透明度乘到基础色的 alpha 上；`metallic`、`roughness`、`clearcoat`、`clearcoatRoughness`、`transmission`（对应 Blender Principled BSDF 的 *Transmission Weight*）、`ior`（对应 Principled BSDF 的 *IOR*，`0` 表示 `1.5`）、`doubleSided`、`filter`、`repeat`、`outline`、`rim`（`amount`、`tint`）、`backlight`（`color`、`strength`）、`anisotropy`（`strength`、`rotation`）、`sheen`（`color`、`strength`、`roughness`）、`subsurface`（`amount`、`color`、`radius`）与贴图（`texture`、`normalMap`、`ormMap`、`emissiveMap`、`clearcoatMap`、`clearcoatRoughnessMap`、`transmissionMap`、`sheen.colorMap`、`sheen.roughnessMap`，支持 PNG、JPEG 或 `.ktx2`，贴图自身的 `repeat` 会替换材质的 `repeat`）按原样使用（`normalMap` 在光照着色中按其 `scale` 生效，见下文）。对于未指定 `material` 覆盖的 glTF 模型，`KHR_materials_clearcoat` 的标量因子（`clearcoatFactor` 与 `clearcoatRoughnessFactor`）也会传递到 `scenemodel.Material`，`KHR_materials_sheen` 的 `sheenColorFactor` 与 `sheenRoughnessFactor` 作为 `Sheen`、`KHR_materials_diffuse_transmission` 的因子作为 `Subsurface` 同样传递，体积有厚度时 `Subsurface.Radius` 取 `KHR_materials_volume` 的 `attenuationDistance`（距离无界时取其 `thicknessFactor`），否则为 `0`，各自的贴图一并传入（`SheenColorTexture`、`SheenRoughnessTexture`、`SubsurfaceTexture`、`SubsurfaceColorTexture` 与 `ThicknessTexture`，后者逐纹素缩放 `Radius`）；清漆层会在受光部件上针对方向光、分簇局部光与环境/探针光着色，在光照贴图和透射部件上会被忽略。带有 VRM 1.0 `VRMC_materials_mtoon` 扩展的 glTF 材质会逐材质导入为 `MaterialToon`（与 `KHR_materials_unlit` 并存时优先采用 MToon，而对象上的材质文件仍然优先）：2 级色阶、`Threshold` 为 `clamp(-shadingShiftFactor, -1, 0.999)`、`Smoothness` 为 `(1 - shadingToonyFactor) * 0.5`、`ShadowColor` 按通道取 `clamp(shadeColorFactor / baseColorFactor, 0, 1)`（基础色通道 `<= 0` 时为 `0`）、`Rim` 取 `parametricRimColorFactor` 的 Rec. 709 亮度乘以 `pow(clamp(0.85 + parametricRimLiftFactor, 0, 1), max(parametricRimFresnelPowerFactor, 1e-5))`、`BLEND` 材质上的 `transparentWithZWrite` 映射为 `DepthWriteOn`，描边则来自 `outlineWidthMode`（`worldCoordinates` 用世界单位，`screenCoordinates` 按 1080 像素参考高度换算为屏幕像素）、`outlineWidthFactor`、`outlineColorFactor` 与 `outlineWidthMultiplyTexture`（经由 `OutlineWidthSource` 读取绿色通道），并完整接入其余 MToon 扩展属性（`ShadeColor`、`ShadeMultiplyTexture`、`ShadingShiftTexture`/`ShadingShiftTextureScale`、`MatcapFactor`/`MatcapTexture`、`RimMultiplyTexture`、`RimColor`/`RimFresnelPower`/`RimLift`、`GIEqualization`、`Material.RenderQueueOffset` 以及由 `UVAnimationTime` 驱动的 `UVAnimationMaskTexture`/滚动/旋转速度）。`procedural` 规格会用 `proctex.Generate` 生成为基础色纹理，以同样的 `filter` 与 `repeat` 采样，并按规格缓存在 `Assets` 中，因此规格相同的材质共享同一张纹理。`ormMap` 同时作为金属度-粗糙度贴图和遮蔽贴图；`metallicMap` 与 `roughnessMap`（同尺寸的 PNG 或 JPEG，读取红色通道）在构建时合成为一张金属度-粗糙度贴图，缺少其中一张时对应通道取 1。贴图的值会乘以 `metallic` 与 `roughness`，因此只有设置了 `metallic`（通常为 `1`）时 `metallicMap` 或 `ormMap` 才会改变表面；未设置的 `roughness` 本身就是 `1`。`alpha` 控制 3D 透明模式：省略 `alpha.mode` 时默认不透明，仅在 `baseColor` 的 alpha 乘以 `opacity` 小于 1 时启用混合；`opaque` 即使在 `opacity < 1` 时也保持不透明；`cutout` 在不透明写深管线上丢弃 alpha 低于 `alpha.cutoff`（默认 `0.5`）的像素，其纹理的 mipmap 会保持通过阈值的像素比例，使细小的镂空细节在远处仍然可见；`hash` 在不透明写深管线上按确定性的屏幕空间哈希阈值抖动丢弃像素；`blend` 即使在 `opacity: 1` 时也与背景透明混合，使纹理 alpha 生效（`alpha.cutoff` 在非 `cutout` 模式下会被忽略）。`uv.scale` 与 `uv.offset` 会平铺和平移它采样的每张纹理（`uv * scale + offset`，未设置的 scale 视为 `[1, 1]`），按每次绘制叠加在网格自身的 UV 上，因此 `scale: [10, 10]` 的 10 米平面或 CSG 地面会在两个方向上各重复十次纹理；设置 `uv.triplanar: true` 会将纹理从网格 UV 采样切换为对象空间沿 YZ、XZ、XY 三个平面的盒式投影，按对象空间法线归一化后的 `pow(abs(n), 4)` 权重混合（`normalMap` 在对象空间中采用 Whiteout 混合），`uv.scale` 为每米对象空间的重复次数，`uv.offset` 在缩放后相加（不适用于带烘焙光照贴图的部件）。`cull: front` 剔除正面而非背面，并从观察者一侧照亮此时看到的背面，适用于从内部观看的部件，例如穹顶或房间；`cull: none` 与 `doubleSided` 一样绘制两面；显式 `cull: back` 剔除背面。`depth.write` 将深度写入设为 `on` 或 `off`，`auto`（默认值）对不透明、cutout 和 hash 表面写入深度、对混合表面不写入；`depth.test: false` 不做深度测试，把部件绘制在已绘制的所有内容之上，渲染器会在其所在的不透明或混合通道中最后绘制这类部件，因此 X 光标记可以透过墙壁保持可见。设置 `unlit: true` 或 `shading: unlit` 会设置 `Material.Unlit`，让表面以带纹理的基础色加自发光色绘制，不受光照、阴影、IBL 或探针影响，同时仍应用场景雾效、曝光与色调映射（且仍按 `castShadow` 投射阴影）；`shading: toon` 会把 `Material.Shading` 设为 `MaterialToon`，并在 `ShadingLit` 下以卡通着色绘制：每个方向光、点光、聚光和集群局部光的 N·L 量化为 `toon.bands` 级色阶（2 到 8；0 表示 3，其他值会让 `Build` 返回指向对象 `material` 的 `*sceneformat.FieldError`），第一道分界位于 `toon.threshold`（不设置时各分界从 N·L = 1/bands 起均匀分布；0 表示放在明暗交界线上），`toon.smoothness`（0 到 0.5 个色阶）让每道分界平滑过渡；光源经过滤的阴影会以可见度一半为阈值、按同样的平滑度为色阶封顶，因此投影会让表面直接落到最暗的色阶，阴影贴图的噪声也不会在受光的色阶上切出条纹；最暗色阶与投影仍保留每个光源的 `toon.shadowColor` 份额（默认黑色，即没有），即使光源位于表面背后也会加上这一份额；设置 `toon.shadowColorKeyOnly: true` 时只有主光（第一个方向光，投射阴影的方向光优先）保留它，其他光源只按各自的色阶叠加，环境光与光照探针辐照度不经量化直接叠加（启用 `environment.ssao` 时受其变暗）且不含镜面反射，`toon.rim`（0 到 1）在轮廓处叠加菲涅耳边缘光，由 `toon.rimColor` 着色、由 `toon.rimThreshold` 与 `toon.rimSmoothness` 决定形状，`toon.ramp` 以按每个光源 N·L 采样的图像取代色阶，自发光、雾效、曝光与色调映射与 PBR 表面相同。卡通表面绘制时不使用法线贴图；透射的卡通表面、带烘焙光照贴图的部件和地形植被仍按 PBR 着色；`unlit` 和自定义 `shader` 优先于 `shading: toon`，`outline` 可与之叠加。`vertexColors: true` 会设置 `Material.VertexColors`，让 CSG 部件绘制顶点颜色：`csg.mesh` 操作数的 glTF `COLOR_0` 会在布尔运算中保留（面被切分处插值，来自其他操作数和 `shell` 的面为不透明白色），并像模型的 `COLOR_0` 一样乘到基础色和 alpha 上；不设置时 CSG 部件按原样绘制，glTF 模型的 `COLOR_0` 与基本形体（没有顶点颜色）在两种情况下绘制结果相同。`blend` 在 3D 中绘制其中三种模式：`lighter` 把表面颜色乘以其 alpha 后加到下方内容上；`multiply` 用表面颜色乘下方内容；`screen` 按 `1 - (1 - src)(1 - dst)` 提亮下方内容；`multiply` 与 `screen` 以表面颜色的完整强度作用，alpha 不会减弱它们。这三种模式会设置 `Material.Blend`，并且无论 `alpha.mode` 如何都按 `alpha.mode: blend` 绘制该部件：在透明通道中与其他混合部件一起从后向前绘制，除非 `depth.write: on`，否则不写入深度。混合发生在场景管线写出的显示编码颜色上，与透明混合相同。其他 2D 混合模式按透明混合绘制；透射部件和带烘焙光照贴图的部件忽略 `blend`。每种混合模式的管线变体在第一个使用它的部件绘制时才编译，因此没有使用它们的场景不会编译任何变体；自定义 `shader` 材质使用同样的混合状态。当材质文件指定了 `.wgsl` 或 `.kage` `shader` 及可选 `params` 时，`Build` 通过 `ShaderResolver` 加载并编译检查该着色器，`Renderer` 通过 `render3d.CustomMaterial` 绘制它（见[自定义着色器材质](#自定义着色器材质)）。 |
| `occluder` | 版本 2。将对象标记为 `render3d.OcclusionBuffer` 的 3D 遮挡体：`{ mode: model }` 使用对象自身的 `mesh` 或 `model` 几何体（存在多级 LOD 时取最粗糙的一级）；`{ mode: box, center: [x, y, z], size: [w, h, d] }` 使用对象局部空间中的显式包围盒（默认居中 `[1, 1, 1]`）。版本 4 新增 `{ mode: mesh, node: <名称> }`，用对象自身模型中的一个 glTF 节点（及其子孙）遮挡；`{ mode: mesh, model: <文件>, node: <名称> }` 则取自另一个模型文件（省略 `node` 时取其整个场景）。这部分几何体（例如藏在精细网格内部的廉价代理）从不绘制，而绘制的几何体不参与遮挡。取自对象自身模型的节点相对于对象所绘制的内容放置（其 `modelNode`，或模型原点），不能是或包含该 `modelNode`，也不能是某一级 LOD。可选的 `doubleSided: true` 表示正反两面均光栅化。 |
| `rayVisibility` | 版本 4。[路径追踪器](render3d.md)的哪些光线能看到该对象：`camera`、`diffuse`、`glossy`、`transmission` 和 `shadow`，未设为 `false` 时均为 `true`。光栅化器、烘焙和对象的子对象都忽略它，`holdout` 与 `shadowCatcher` 也是如此。 |
| `holdout` | 版本 4。在路径追踪图像中把该对象抠除，摄像机看到它的地方为透明黑色，但它仍会照亮其余物体并向其投射阴影。 |
| `shadowCatcher` | 版本 4。在路径追踪图像中只显示落在该对象上的阴影，以黑色加 alpha 表示。不能与 `holdout` 同时使用。 |
| `castShadow` | 版本 4。逐对象阴影投射模式：`on`（省略时的默认值）、`off`（主通道绘制、不投射阴影）、`doubleSided`（阴影通道禁用背面剔除）或 `only`（仅投射阴影、主通道不绘制）。材质为混合的部件不投射阴影，`cutout` 与 `hash` 部件投射的阴影带有主通道丢弃的镂空。 |
| `layers` | 版本 4。写入对象 `scene3d.Node.Layer` 及其可绘制节点的 32 位渲染图层位掩码（0 默认为图层 0 / `scene3d.LayerDefault`），用于与 `Renderer.SetLayerMask`、`light.lightMask` 和 `light.shadowMask` 匹配。对于 `model` 对象（未设置 `modelMesh`），可选的 `nodeMasks` 可按 glTF 节点名独立覆盖 `lightMask` 与/或 `shadowMask`（非零 `uint32`，由后代节点各自继承），同时摄像机可见性仍保持在 `layers` 上。 |
| `visibilityRange` | 版本 4。按距离剔除及可选的屏幕门抖动淡出（`begin`、`end`、`beginMargin`、`endMargin`、`fade`：`disabled` / `self` / `dependencies`）。`parent` 指定替换该对象的 HLOD 代理：两者都需要 `fade: dependencies`，代理的 `begin` 须大于 0，对象不能再写 `end` 或 `endMargin`。对象的淡出区间就是代理的淡入区间，两者都从代理包围盒中心量距离，因此在该区间外恰好只绘制其中之一，区间内两者抖动互补的像素。 |
| `skipOcclusion` | 版本 4。设为 `true` 时豁免 CPU 软件遮挡剔除。 |
| `extraCullMargin` | 版本 4。按该距离向外扩展世界空间 AABB 进行视锥与遮挡剔除（例如顶点偏移或骨骼动画包围盒）。 |
| `deform` | 版本 4。`Build` 在对象空间中依次应用到对象已构建网格上的扭转、弯曲和锥化列表，时机在 CSG 求值或 glTF 变形权重之后、上传之前，语义参照 Blender 的 Simple Deform。每一项有 `kind`（`twist`、`bend` 或 `taper`）、`axis`（`x`、默认的 `y` 或 `z`）、以度为单位的 `angle`（twist、bend：在变形范围内的总转角；twist 绕 +axis 逆时针旋转，bend 让 +axis 弯向 +X（axis 为 `x` 时弯向 +Y），并保持长度不变）、`factor`（taper：高端截面缩放为 `1 + factor` 倍，至少为 -1，-1 即收成一点）、`limits: [lo, hi]`（变形覆盖的、沿轴向包围盒的比例范围，默认 `[0, 1]`：低于它的部分不变，高于它的部分刚性跟随）和 `slices`（先沿轴向把网格切成这么多段，让低面数形体也能平滑弯曲：0 表示 16，1 表示不切，最多 256）。每个变形都按前一个变形的结果测量包围盒。只能用在绘制 `mesh`、CSG 根（不是 CSG 组合节点操作数的 `csg` 对象）或带 `modelMesh` 的 `model` 的对象上；`gridMap`、`terrain`、`modelNode`、整个模型和 CSG 操作数都会被拒绝。变形后的部件拥有自己的网格和 `MeshID`，每一级 LOD 和 `{ mode: model }` 遮挡体同样被变形，节点的 `LocalBounds`、拾取碰撞体和 CSG 碰撞体都来自变形后的网格。与 `array` 同用时，每个副本在自己的局部空间中变形，所有副本弯曲方式相同，而不是整个阵列作为一个形体弯曲。 |
| `skin` | 版本 4，需搭配 `mesh` 或根级 `csg` 基本体/组合器使用（不能用在组合器内部的 CSG 子节点上，也不能与 `model`、`gridMap` 或 `terrain` 同时使用）。通过自动包络权重将对象的几何体绑定到场景关节对象：`joints`（1 到 128 个不重复的场景对象 ID，按骨骼链顺序排列，不能包含蒙皮对象自身或其后代）、可选 `radius`（米为单位的包络衰减半径，0 表示按静止包围盒自动选取）以及可选 `subdivisions`（0 到 256，沿蒙皮内置基本体 Y 轴插入的额外环数；0 对 `capsule` 和 `cylinder` 默认取 16）。 |
| `fur` | 版本 2，需要 `mesh` 或 `model`。按三角形面积确定性地散布在对象网格表面的静态毛发/丝状物，在不透明通道中以面向相机的丝带绘制；见[毛发](#毛发)。 |
| `limits` | 可选的逐属性 `[min, max]` 范围限制，支持 `x`、`y`、`posZ`、`rotation`、`rotX`、`rotY`、`rotZ`、`scaleX`、`scaleY` 与 `scaleZ`，采用父对象局部空间（旋转为弧度）。`Build` 与 `BuildObject` 在生成 `scene3d.Node.Local` 时钳制初始变换，`cutscene.TimelinePlayer` 在姿态轨道之后、相机之前强制执行。 |

一排间隔 1 米的九个立方体，以及绕第一个球后方 4 米处的点每次转 30° 的一圈十二个球：

```yaml
- id: posts
  mesh: box
  array: { count: 9, offset: [1, 0, 0] }
- id: ring
  mesh: sphere
  array: { count: 12, rotate: [0, 0.5235988, 0], pivot: [0, 0, -4] }
```

覆盖项（`overrides`）可以在被实例化或被继承的场景的对象上替换上面每个字段。合并后的对象仍要遵守上面的规则，所以把基本形体换成模型或网格地图的覆盖项要在 `model` 或 `gridMap` 旁边写上 `mesh: ""`；只改 `model` 而保留 `modelNode` 或 `modelMesh` 的覆盖项，新模型里也要有那个部分。覆盖项可以只设置 `array`，用在 `mesh` 或 `model` 来自被修改场景的对象上：覆盖项本身只检查数量范围和数值是否有限，其余规则在场景解析之后检查。`scene.v2.json` 为编辑器和 AI 工具描述了这些字段（[schemas](schemas.md)）。

### OBJ 与 STL 模型

`Assets` 用 `gltf.LoadModelFS` 加载每个模型，它把 OBJ、STL 或 PLY 文件转换为内存中的 glTF 文档，因此 `modelNode`、`modelMesh`、材质、LOD、`game check`、导航网格烘焙和网格碰撞体都像对待 glTF 模型一样对待它：

- OBJ：支持 `v`、`vt`、`vn` 和 `f`，包括负（相对）索引，多边形按扇形三角化。每个 `o` 或 `g` 成为一个节点，带有同名网格；对象用到的每种材质成为该网格的一个图元，不论其中 `usemtl` 或 `s` 切换多少次。没有 `vn` 的面在非零平滑组（`s <group>` 或 `s on`）内生成面积加权平滑法线，在 `s off`、`s 0` 或平滑组边界处使用平面法线。所有面必须使用相同的 `v`/`vt`/`vn` 布局。
- MTL（`mtllib`，相对 `.obj` 解析）：`Kd` 成为 `baseColorFactor`（缺省为白色），`d` 或 `Tr` 成为它的 alpha，小于 1 时 `alphaMode: BLEND`；`Ke` 成为 `emissiveFactor`；`Pr` 和 `Pm` 成为 `roughnessFactor` 和 `metallicFactor`（缺少 `Pr` 时回退自 `Ns`/`Ks`，均缺省时为 1 和 0）。对于文件头注明 Blender 版本、且导出时未启用 PBR 扩展选项的文件，粗糙度和金属度从 `Ns`、`Ka`、`illum`、`map_Ns` 和 `map_refl` 还原为 Principled 着色器中的原值。贴图是相对 `.mtl` 解析的 PNG、JPEG 或 WebP：`map_Kd` 成为 `baseColorTexture`（指定 `map_d` 时将其灰度不透明度合入 Alpha 并设 `alphaMode: BLEND`）；`map_Ke` 成为 `emissiveTexture`；`map_Bump`、`bump` 或 `norm` 成为 `normalTexture`（`-bm` 作为缩放）；同尺寸的灰度 `map_Pr` 和 `map_Pm` 打包进同一张 `metallicRoughnessTexture` 的绿色和蓝色通道。`-s` 和 `-o` 选项映射到 `KHR_texture_transform`。数值被限制在 0..1，其他语句被忽略。
- STL（ASCII 或二进制）：一个以文件名命名的节点和网格，平面法线由每个面片的绕序得出，文件中的面片法线被忽略。
- PLY（ASCII 或二进制小端/大端）：一个以文件名命名的节点和网格，支持扇形三角化的多边形网格和点云（0 个面时为 `ModePoints`），保留法线、归一化顶点色、UV 及自定义标量属性。
- 不做单位或坐标轴转换：OBJ 按 Y 轴朝上读取，STL 和 PLY 按文件原样读取。Z 轴朝上、以毫米为单位的 CAD 零件需要在其对象上设置 `rotX: -1.5708` 和 `scaleX`/`scaleY`/`scaleZ: 0.001`。

格式错误的文件、越界索引、缺失的 `.mtl` 或纹理，以及被截断的二进制 STL 都会报错，错误中给出文件以及行号或字节偏移。发布时仍推荐使用 `.glb`。

### 毛发

`fur` 在对象的 `mesh` 或 `model` 表面（在任何 `subdivide` 与 `deform` 之后）散布静态的毛发、头发或草状细丝。`Build` 使用由 `seed` 驱动的 `random.Stream` 按三角形面积权重在对象局部空间一次性生成折线（在 amd64 与 arm64 上比特级一致），并将 `*scenemodel.Fur` 记录在 `Built.Furs` 和节点的 `scenemodel.FurAttachmentKey` 附件中。`Renderer.Prepare` / `PrepareScene` 按节点当前的世界矩阵变换这些折线（因此对象变换与过场动画角色轨道会刚性带动毛发），将其展开为在不透明通道中带深度测试与写入绘制的面向相机丝带，以根部表面法线和 `rootColor` 到 `tipColor` 的线性渐变着色，按 `castShadow` 投射阴影，并在 `render3d.RenderStats.Strands` 中报告绘制的毛发根数。

```yaml
version: 2
name: FurBall
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: ball
        "y": 0.6
        mesh: sphere
        fur:
          count: 20000
          seed: 7
          length: 0.12
          lengthVariation: 0.3
          rootWidth: 0.004
          tipWidth: 0
          rootColor: "#3b2a1a"
          tipColor: "#c8a070"
          segments: 4
          droop: 0.3
```

| 字段 | 含义 |
| --- | --- |
| `count` | 必填。散布的毛发数量，1 到 200000。 |
| `seed` | 散布的种子，无符号 64 位整数；省略时为 0。 |
| `length` | 必填。每根毛发的长度（米），大于 0。 |
| `lengthVariation` | 0 到 1：每根毛发被随机缩短的最大比例。 |
| `rootWidth` | 毛发根部的宽度（米），不小于 0。 |
| `tipWidth` | 毛发尖端的宽度（米），不小于 0；省略时为 0，即尖头。 |
| `rootColor`、`tipColor` | 根部和尖端的 sRGB 颜色，`#rrggbb` 或 `#rrggbbaa`；沿毛发线性插值。 |
| `segments` | 每根毛发的分段数，1 到 16；省略时为 4。 |
| `droop` | 0 到 1：让每根毛发沿长度以抛物线向对象局部 −Y 方向弯曲，因此随对象一起转动。 |
| `normalJitter` | 0 到 1：让每根毛发随机偏离表面法线，或偏离梳理后的方向。 |
| `comb` | `[x, y, z]`：其中与表面相切的部分加到单位法线上，因此 `[1, 0, 0]` 让球顶的毛发向 +X 倾斜 45°，向量越长毛发越贴伏。 |
| `combSpace` | `object`（默认）：`comb` 位于对象局部坐标轴。`tangent`：x 沿 UV 切线（U 增大方向），y 沿副切线（V 增大方向），z 沿法线；需要 UV。 |
| `gravity` | 0 到 1：像 `droop` 一样弯曲，但朝向构建场景时按对象朝向换算出的场景 −Y。 |
| `densityMap` | 按采样值作为概率保留每根毛发，因此黑色处不长毛，`count` 是全白遮罩保留的根数。 |
| `lengthMap` | 将每根毛发的长度乘以采样值；为 0 时不生长。 |
| `clump` | `count`（1 到 200000）与 `strength`（大于 0，至多 1）：前 `count` 根毛发作为引导，其余每根毛发的各点按 `strength` 乘以其从根到尖的比例，向根部最近的引导毛发的对应点靠拢。 |
| `visibilityRange` | 版本 4。毛发自身的相机距离范围，字段与对象的 `visibilityRange` 相同，只对毛发替换对象的范围；单独写 `{fade: disabled}` 表示在任何距离都绘制。 |

遮罩写作 `{image: textures/fur.png, channel: g}`，即在每个根部的 UV 处双线性采样、重复平铺的 PNG 或 JPEG，通道为 `r`（默认）、`g`、`b` 或 `a`，按存储值读取；或写作 `{channel: vertex.r}`（`vertex.g`、`vertex.b`、`vertex.a`），即在根部插值的网格线性顶点色。图像需要作为 `ImageResolver` 的解析器（例如 `Assets`），图像遮罩与 `combSpace: tangent` 要求网格的每个部分都有 UV，顶点遮罩要求都有顶点色，否则 `Build` 会报告对应字段。梳理与散布同样确定，阵列副本共享同一组毛发，除非 `gravity` 让每个副本各自弯曲。

```yaml
fur:
  count: 30000
  length: 0.08
  comb: [0, 0, -0.6]
  gravity: 0.3
  densityMap: {image: textures/fox_fur.png, channel: r}
  lengthMap: {channel: vertex.a}
  clump: {count: 800, strength: 0.5}
  visibilityRange: {end: 12, endMargin: 2, fade: self}
```

在版本 1 场景中的 `fur`、版本 4 之前、带 `parent` 或所在对象的 `visibilityRange` 指定了 `parent` 的 `fur.visibilityRange`、在没有 `mesh` 或 `model` 的对象上的 `fur`、未知字段或取值超出上述范围都会被校验拒绝，返回的 `sceneformat.FieldError` 带有字段路径，例如 `layers`、`0`、`objects`、`1`、`fur`、`count`。覆盖项会整体替换对象的 `fur`。

## LOD 级别与遮挡体（#904）

`scenemodel.Build` 会自动填充 `DrawItem.LODs` 并提取遮挡体几何体，使 YAML 编写的 3D 关卡无需编写 Go 胶水代码即可同时获得细节层次切换与软件遮挡剔除：

- **`MSFT_lod` 扩展**：带有 `MSFT_lod` 的 glTF/GLB 节点（`ids` 列出更粗糙的替代节点索引，由 `pkg/gltf` 读取到 `Node.LODs` 与 `Node.LODScreenCoverage`）会按节点各自挂载自己的 LOD 链，使多节点模型的每个可绘制节点都按屏幕占比独立切换，且不会在 LOD 0 重复绘制替代节点。切换阈值优先取 `extras.MSFT_screencoverage`，缺省时回退到 `scenemodel.DefaultLODScreenRatio`。当 `*.import.yaml` 边车同时显式声明了 `model.lods` 目标时，边车覆盖第一个可绘制节点，其余节点仍保留各自的 `MSFT_lod` 链。替代节点或按名称配对的级别下带网格的节点（例如较粗糙身体的贴花）会构建在该级别所代表的节点下，级别有自己的节点时则构建在该节点下，只在它的级别绘制（`Drawable.LODLevel`），并保留自己的蒙皮和变形目标；最精细节点自己的子节点则只在级别 0 绘制；级别由包围它们全部的一个包围盒决定。级别本身及其下没有用到的内容，例如灯光、相机或节点自带的 LOD 链，会列在 `Model.LODProblems` 中，也可用 `LODAlternateProblems` 查询。
- **节点/网格命名约定**：拥有相同基础名并带有 `_LOD1`、`_LOD2`……后缀的同级 glTF 节点或网格（由 `gltf.ParseLODNodeName` 解析，不区分大小写，并忽略 Blender 的 `.001` 后缀）会自动与基础（`_LOD0` 或无后缀）网格配对。未显式配置阈值时使用 `scenemodel.DefaultLODScreenRatio`（`0.25`、`0.10`、`0.04`、`0.015`，最粗糙一级为 `0`）。
- **导入附属文件（`*.import.yaml`）**：当解析器实现 `ImportSettingsResolver`（`scenemodel.Assets` 已实现）时，`Build` 会读取 `<模型>.import.yaml`（`importsettings.Model.LODs` 与 `LODHysteresis`）。每条 LOD 记录可指定 `minScreenRatio`（投影包围球直径与视口高度之比）和/或 `maxDistance`，既可覆盖命名约定发现的 `_LODn` 阈值，也可显式指向同模型内的 `node`/`mesh` 或独立的 `.gltf`/`.glb` `model` 文件，还可在构建期设置 `(0, 1)` 内的 `ratio`（及可选对象空间误差上限 `maxError`，0 表示不限制）通过 `render3d.SimplifyMesh` 从 LOD 0 自动简化生成更粗糙的网格。自动生成的 `ratio` 级别不能设在 `lods[0]` 上，也不能与 `model`/`node`/`mesh` 混用，且各生成级别的 `ratio` 必须严格递减；生成的网格同样接入 `DrawItem.LODs` 与 `occluder: { mode: model }`（取最粗糙的生成级别），并在 `scenemodel.Assets` 中按 `(model, mesh, primitive, uvFrom, weights, ratio, maxError)` 跨 `Build`、`BuildObject` 与 `BuildPrefab` 调用缓存。
- **按可绘制对象配对各级**（#4076）：更粗糙一级的第 i 个部件成为该可绘制对象第 i 个部件在这一级的几何体。部件更少的一级（例如用一张公告板卡片代替树干和树冠）会在这一级隐藏可绘制对象的其余部件（`PartLOD.Mesh` 为空）；部件更多的一级把多出的部件放在第一个部件的 `PartLOD.Extra` 中，只在这一级绘制（#5097）；绑定关节更少的蒙皮级别把这些关节列在 `PartLOD.SkinJoints` 中，只有其中的关节移动时才重新蒙皮，并以只含这些关节的 glTF 皮肤导出（#5098）；材质与所属部件不同的一级保留自己的材质（`PartLOD.Material`，可用 `Part.LODMaterial` 读取；`Part.OwnLODMaterials` 列出所有这类材质，包括多出部件的），过场材质轨道、`BindAnimClip` 与 `ApplyPointers` 会连同部件的材质一起驱动它。`scenemodel.Renderer` 与 `Built.AppendDrawItems` 把这样的一级作为单独的绘制项绘制，并用 `render3d.LODLevel.Hidden` 在其他级别隐藏它，同一可绘制对象的所有部件总是选中同一级；`ExportGLB` 在 `ExportOptions.LODs` 下按各级自己的材质和 `KHR_materials_variants` 映射（`PartLOD.Variants`）写出。
- **级别自己的节点**（#5230）：某一级的 glTF 节点的变换与最精细节点不同，或被动画驱动时，会在最精细节点旁得到自己的节点（`Drawable.LODNodes` 中的 `LODNode.Node`，也在 `Model.Nodes` 中）并在那里绘制，动画驱动其变形权重时使用自己的权重（`Drawable.SetLODMorphWeights`），因此移动最精细节点不会移动它；其他级别都跟随最精细节点。`LODNode` 还保留该级别的 extras 以及网格和蒙皮的名称，`ExportGLB` 在 `ExportOptions.LODs` 下把这些全部写回。
- **遮挡体**：带有 `occluder` 的对象会生成 `Built.Occluders`。可调用 `Built.AppendOccluders(dst)` 或 `Built.RasterizeOccluders(buf, viewProj)` 直接供给 `render3d.OcclusionBuffer`；`scenemodel.Renderer` 在 `Prepare` 中会自动把 `Built.Occluders` 光栅化到内部 `render3d.OcclusionBuffer`（除非设置了 `RendererOptions.DisableOcclusion`），并通过 `Renderer.Plan()` 暴露包含 `Stats.Occluded` 的 `render3d.RenderPlan`。

## 构建

```go
assets := scenemodel.NewAssets(os.DirFS(projectRoot)) // 或以项目根目录为根的 embed.FS
doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: "scenes/level.scene.yaml"})
if err != nil {
	return err
}
world := scene3d.NewScene()
built, err := scenemodel.Build(doc, world.Root(), assets)
if err != nil {
	return err
}
```

`Assets` 会在 `Build` 期间解码 glTF 模型的图片，并把解码结果与 GPU 上的纹理一起一直保留。图片较大的游戏可以改用 `scenemodel.NewAssets(fsys).KeepImagesPacked()`：图片保持文件中的压缩形式（`render3d.EncodedImage`），`NewRenderer` 同时最多解码三张，每张只为自己的上传而解码。

长期显示的场景还可以释放 GPU 已有副本的数据。该场景的所有 `Renderer` 都创建完成（使用 `SceneUploader` 时还需 `SceneReady` 返回 `true`）后，调用 `built.DropUploadedData()`：它释放图片以及刚性部件的法线、UV、顶点颜色和切线，保留位置和索引供包围盒、拾取和碰撞体使用。带有蒙皮、变形目标、光照贴图、布料、软体或 LOD 的部件保留全部数据。之后该场景只能由这些渲染器绘制：再次调用 `NewRenderer`、`ExportGLB` 或 `ExportUSDZ` 会返回 `ErrDataDropped`，设备丢失后需要重新 `Build`。

`Build` 像 `sceneformat.BuildNodes3D` 一样构建图层和对象，然后为每个对象补上外观、光源、相机与场景环境。它通过 `ModelResolver` 加载模型，就像 `sceneformat.Build` 通过 `MaterialResolver` 加载材质；有对象指定 `gridMap` 文件时，解析器还必须是 `GridMapResolver`；有对象指定材质文件时，还必须是 `sceneformat.MaterialResolver`；材质文件指定自定义 `.wgsl` 或 `.kage` `shader` 时还必须是 `ShaderResolver`；材质文件指定 PNG 或 JPEG 纹理时还必须是 `ImageResolver`，指定 `.ktx2` 纹理时还必须是 `KTX2Resolver`；读取模型 LOD 边车时还可使用 `ImportSettingsResolver`；当 `environment.sky.kind` 为 `hdr` 时还必须是 `HDRResolver`；加载烘焙光照探针网格时还必须是 `LightProbeGridResolver`；构建预制体或实例化其他场景的对象时还需实现 `sceneformat.SceneResolver`。`Assets` 基于项目的文件同时实现以上全部接口：模型用 `gltf.LoadModelFS` 加载（支持 glTF、OBJ 和 STL，glTF 同时支持必需和可选的 `KHR_texture_basisu` KTX2 纹理），场景与预制体用 `sceneformat.ParseWith` 解析，网格地图用 `world3d.ParseGridMapWith` 加载，材质文件通过 `resource.Library` 加载，自定义着色器文件经 `Shader` 按 UTF-8 字节读取，PNG/JPEG 图片按 `image.Decode` 解码，KTX2 纹理（按魔数识别）原样保存在 `Texture.KTX2` 中交由 `render3d.LoadKTX2` 上传并遵循其 `game.filter`，边车用 `importsettings.Parse` 解析，Radiance HDR 与 OpenEXR 天空通过 `render3d.DecodeHDR` 解码，光照探针网格通过 `render3d.LoadLightProbeGridFS` 加载，每个只加载一次，并在多次构建间共享已解码的 glTF 与材质 `*Texture`。传给 `Build` 的场景如果实例化或继承了其他场景，必须先经过 `sceneformat.Resolve`。出现任何错误时（例如模型无法加载、HDR 天空解码失败、KTX2 容器损坏、模型里没有 `modelNode` 指定的节点，或网格地图引用了不存在的瓦片），`Build` 返回带有图层和对象的错误，并且不改动父节点。

对象的 `model`、`modelNode`、`modelMesh`、`morphWeights` 或 `material` 构建失败时，`Build` 返回 `*sceneformat.FieldError`，其 `Path` 以指出缺失或无效资源的字段（或 `morphWeights` 下的目标键）结尾，工具无需解析错误消息就能定位 YAML 字段。CSG 子对象继承的材质会指向声明 `material` 的祖先对象。原始原因仍在错误链中，因此 `errors.Is` 仍能识别文件不存在。

图层中某个对象（包括其包络 `skin`）构建失败时，错误是 `*scenemodel.ObjectError`，其 `Layer` 和 `Object` 分别是图层名和对象 ID，工具可以用 `errors.As` 找到出错的对象，无需匹配错误消息。它包装了原始原因，因此 `errors.As` 仍能找到 `*sceneformat.FieldError`，`errors.Is` 仍能识别原始错误；消息格式为 `scenemodel: layer "<layer>" object "<id>": <cause>`。

若要在运行时复用同一个 `Assets` 缓存构建单个对象或预制体子树：

- `BuildObject(o *sceneformat.ObjectDoc, parent *scene3d.Node, models ModelResolver) (*Built, error)` 将单个对象（及其 `Children`，当 `models` 实现 `sceneformat.SceneResolver` 时自动解析 `ObjectDoc.Scene`）直接挂接到 `parent` 下，不额外包裹图层节点。
- `BuildPrefab(path string, parent *scene3d.Node, models ModelResolver) (*Built, error)` 通过 `sceneformat.SceneResolver`（`Assets` 已实现）读取预制体场景 YAML 文件（例如 `"prefabs/projectile.scene.yaml"`），自动解析嵌套场景实例与继承关系，并将子树构建在 `parent` 下。

两者在失败时都不会改动 `parent`，并会在构建出的部件上记录规范的网格、材质与纹理键，供 `Renderer.Add` 复用已经常驻的 GPU 资源。

构建结果 `Built` 包含图层和对象的节点（`Layers`、`Objects`）、按对象 ID 索引的 glTF 模型文档与节点映射（`Models`）、按对象 ID 索引的已构建 `*world3d.GridMap`（`GridMaps`）、已构建的遮挡体（`Occluders`）、`Drawables`、CPU 3D 粒子发射器（`Emitters3D`）、3D 光源（`Lights`）、3D 相机（`Cameras`）和构建好的场景环境（`Environment`：天空立方体贴图或清屏色、预滤波 IBL 与球谐辐照度、雾效、曝光与色调映射）：每个会绘制内容的节点，可能是对象的节点、为其模型的某个节点创建的节点，或为其网格地图的瓦片实例创建的子节点。`Built.Models[id]` 暴露 `Doc`（`*gltf.Document`）与 `Nodes`（按 glTF 节点索引排列的 `[]*scene3d.Node`，未创建的节点如没有自己节点的较粗糙 LOD 级别或 `modelNode` 选择之外的节点为 `nil`；直接画在对象自身节点上的 `modelNode` 节点也为 `nil`，避免动画覆盖对象的摆放），供 `anim3d.Player` 和 `cutscene.TimelinePlayer` 直接驱动模型节点。glTF 模型相机会加入 `Built.Cameras`，ID 为 `<对象>/<节点>`，并在 `ModelNode` 中保留节点名。相机仅在节点去除首尾空白后的名称非空、不以 `#` 开头、不含 `/` 且模型内没有其他相机节点同名时保留该名称；其余相机一律使用 `<对象>/#<节点索引>`，因此名为 `#5` 的相机不会与 5 号节点上的相机共用 ID。透视相机 `yfov` 转为垂直角度，正交相机 `ymag` 转为两倍的 `orthoHeight`，宽高比由输出视口决定。相机参数按场景文件相机的规则检查（透视相机的 `yfov` 在 (0, 180) 度之间且 `znear` 为正，正交相机的 `ymag` 为正，far 大于 near），不符合时构建失败，错误中会写明模型、节点和相机。没有 `zfar` 的透视相机沿用默认 far 1000，除非它的 `znear` 不小于 1000，此时 far 取 `znear` 的 1000 倍。`Built.Emitters3D` 按对象顺序排列，`Built.Emitter3D(id)` 按对象 ID 查找发射器。`Built.StepParticles(dt)` 推进运行中的发射器并让已停止的粒子自然消亡，`StartEmitter` 与 `StopEmitter` 按对象 ID 控制发射。`Built.SeekParticles(t, step)` 会把每个发射器重置为它的 `autostart` 状态并按固定步长重放，从而得到确定性的时间点状态。每个发射器在推进与绘制前跟随所属对象的世界变换，保持配置中的 `position` 偏移相对于节点，并将节点旋转与文件中的 `rotation` 组合。当 `particles3d` 对象（不带几何体）设置了 `material` 或粒子文件声明了带 `material` 的 `quad` 绘制通道时，`Emitter3D.Texture` 会保存该材质的基础色纹理以供纹理化或翻页图集粒子绘制。`Built.ActiveCamera(aspect)` 优先使用当前场景相机，再使用第一个场景相机，最后使用模型相机生成 `scene3d.Camera`，`Built.SceneLights()` 将可见光源拆分为 `render3d.LightRig`（环境光、方向光以及位于 0 号槽位的阴影点光/聚光）与其余所有可见点光、聚光和矩形面光源的 `[]render3d.ClusterLight` 切片，`Built.LightRig()` 与 `Built.LightRigNear(cameraPos)` 将可见光源打包进单个 `render3d.LightRig`（保留 0 号阴影光源，超出上限时优先选取距离相机最近的光源），`Built.HasSceneLighting()` 报告场景是否定义了自己的光源或环境。每个 drawable 列出它的 `Parts`，每个 glTF 三角形图元一个，基本形体则只有一个，包含节点空间中的三角形 `Mesh` 和它的 `Material`。绘制相同几何体的部件共用一个 `MeshID`，材质相同的部件共用一个 `MaterialID`，因此渲染器只需上传一次。每个绘制节点的 `LocalBounds` 由它的几何体设置，它的 `*Drawable` 存放在附件 `scenemodel.AttachmentKey` 下，拾取或编辑器可以借此找到节点画的是什么。

构建出的节点没有 `Collider`，因此 `scene3d` 拾取（`Scene.Raycast`、`RaycastFirst`、`Pick`、`PickAll` 以及 `game3d_raycast` 智能体工具）命中的是绘制节点的 `LocalBounds` 包围盒：圆形或凹形几何体四角的空白处也算命中，法线总是与坐标轴对齐，`TriangleIndex` 为 -1。要拾取实际绘制的三角形，可在 `BuildWith` 中设置 `BuildOptions.PickColliders`，或对 `Build`、`BuildObject`、`BuildPrefab` 的结果调用 `Built.AttachMeshColliders()`。两者都会为每个绘制节点挂载一个 `*scene3d.MeshCollider`，其中包含节点空间中各部件的三角形及 UV0 坐标；单部件刚体 drawable 按 `MeshID` 共用同一份三角形与 UV 切片，蒙皮 drawable 保存当前姿势与形变权重下的三角形（由 `Built.UpdateSkinBounds` 刷新），无蒙皮形变 drawable 则在每次调用 `Drawable.SetMorphWeights` 时自动同步更新 `LocalBounds` 与 `*scene3d.MeshCollider`。对于 GPU 顶点位移、alpha 裁切或大量实例化几何体，`NewGPUPicker`（`PickID`、`PickRect`、`PickBuiltID`、`PickBuiltRect`、`EncodePickRect`）可将单调递增、无哈希碰撞的 32 位 `(Drawable, Part, InstanceID)` 编号渲染到紧凑的子视锥 `RGBA8Unorm` + `Depth32Float` 目标中，同时支持正向 Z 与反向 Z 相机。CPU 网格碰撞体默认关闭，因为三角形是从网格中复制出来的，内存开销与场景中不同几何体的总量成正比。

带变形目标的图元以 glTF 默认权重（节点自己的 `weights` 取代其网格的权重）叠加 `ObjectDoc.MorphWeights` 作为初始权重，按实例上传为 `render3d.GPUMorphMesh`（无变形目标的网格继续共享缓存的静态几何体），运行时可通过 `Drawable.SetMorphWeights`、`Drawable.MorphWeights`、`Drawable.MorphTargetNames` 和 `Drawable.MorphTargetIndex` 动态调整；下一次 `Renderer.Prepare` 或 `PrepareScene` 会在完整和 `nsgotest.NoGPUCompute` 两种配置下上传变更并更新剔除包围盒（对同时带蒙皮的变形部件，会先混合变形再蒙皮）。在代码中构建的几何体通过 `Drawable.SetMorphTargets` 获得变形目标，以各部件的 `Mesh` 作为基础形状，因此生成的网格与导入的网格一样可以渲染、通过 `morph.<name>` 过场轨道驱动，并连同变形目标一起导出。`Drawable.MorphTargets` 以同样的形式读回部件的变形目标。目标的 `TexCoords` 与 `Colors` 增量（glTF 目标的 `TEXCOORD_n` 与 `COLOR_n`，编号与 `ExportGLB` 写出部件 UV 套和颜色套时一致）在绘制、摆姿和导出时随权重移动 UV 与线性顶点色；部件没有的套会被拒绝。较粗的 LOD 级别通过 `Drawable.SetLODMorphTargets` 在自己的 `Mesh` 上获得 drawable 的变形目标，因此在切换距离上也按变形后的形状绘制，`ExportGLB` 开启 `LODs` 时会把它们写到该级别上，`Drawable.LODMorphTargets` 则把它们读回；`Drawable.SetLODExtraMorphTargets` 与 `Drawable.LODExtraMorphTargets` 对该级别的 `PartLOD.Extra` 部件做同样的事。对部件 `Mesh` 做的不改变顶点数的编辑（如缩放或变形）会成为绘制、摆姿和导出时增量所叠加的基础形状。`Renderer` 会保留无蒙皮部件首次上传时的基础形状，因此在该部件首次 `Prepare` 之后做的编辑会用于摆姿和导出，但不会被绘制。对默认权重不为零的 glTF 部件，`Mesh` 存的是默认姿态，基础位置取 `Mesh` 的位置减去加权增量；其 `Mesh.Normals` 是变形后再归一化的法线，无法还原，因此只要法线未改动，基础法线仍取源法线，改动过的法线则原样作为基础法线。三角形带和三角形扇会展开成三角形列表，没有法线的图元按 glTF 的规定做平直着色，基础色纹理的 UV 集和 `KHR_texture_transform` 会应用到 UV 上。法线贴图（glTF 材质的 `normalTexture` 或材质文件的 `normalMap`）会按其 `scale` 扰动每个带 UV 的部件的光照着色（`0` 等同于没有法线贴图）。切线空间来自顶点数据，从不使用屏幕空间导数，因此在软件 GPU 上同样生效：部件保留未经变换的 `TEXCOORD_0`、带有原始法线，并且没有启用的变形权重或变形目标带有 `TANGENT` 增量时，glTF 图元的 `TANGENT` 按原样使用（带增量时随权重叠加增量，并与变形后的法线保持正交）；其他图元、基本形体、CSG 部件和网格地图瓦片在 `Build` 时根据最终 UV 生成 MikkTSpace 切线（`Part.Mesh.Tangents`，生成的 `ratio` 层级为 `PartLOD.Mesh.Tangents`），即 glTF 规定、烘焙工具写入法线贴图时使用的切线空间，并在运行时变形权重变化时重新生成。法线贴图与基础色使用相同的 UV 采样，因此自带 `texCoord` 或变换的 `normalTexture` 也按基础色的 UV 读取。材质文件的 `uv.scale` 和镜像对象会相应翻转切线空间；蒙皮部件的切线随关节一起蒙皮，遇到镜像关节时一并翻转，因此摆好姿势的角色按姿势而不是绑定姿势照亮法线贴图。没有 UV 的部件不做扰动，带烘焙光照贴图的部件则改由 render3d 的光照贴图材质着色。材质文件的 `heightMap`（`Material.HeightTexture` 与 `Material.Height`）以同样方式给部件生成切线，并让部件走法线贴图管线（有无法线贴图都一样）：片元阶段在任何纹理采样之前，沿顶点切线空间让视线穿过高度场步进（`render3d.ParallaxOcclusionWGSL`），并在视线与起伏相交处的 UV 采样所有贴图，软件 GPU 与硬件上效果相同。点和线不会被使用。模型的 `KHR_lights_punctual` 光源只在对象设置 `modelLights` 时使用：`Build` 为每个带光源的 glTF 节点创建的节点都会向 `Built.Lights` 添加一个挂在该节点上的光源，因此它随对象移动和旋转，`Light.ModelNode` 记录对应的 glTF 节点名。锥角转换为度数，强度乘以 `modelLightIntensity`，阴影保持关闭。由于场景光源的 `color` 是 8 位 sRGB 颜色，线性颜色中超过 1 的通道会折算进强度。使用 `modelNode` 时只有该节点子树中的光源会被添加，使用 `modelMesh` 时不添加任何光源。模型相机可通过 `Built.Cameras` 与 `useCamera` 目标使用。glTF 图元带有 `COLOR_0`（VEC3 或 VEC4，浮点或归一化无符号整数）时，`Part.VertexColors` 与 `Part.Mesh.LinearColors` 保留其线性 RGBA 值，`Part.Mesh` 的每个顶点一个：网格做平直着色、形变、被光照贴图 sidecar 按角展开、通过 `ratio` 简化生成 LOD（`PartLOD.VertexColors` 会为手工与自动生成的 sidecar LOD 一并保留顶点色），或被调用方直接传入 `render3d.Mesh.Subdivide` 与 `render3d.SimplifyMesh` 时，线性顶点色都会无精度损失地随之保留。`Renderer` 通过 `render3d.ColoredVertexLayout`（带烘焙光照贴图时通过 `render3d.ColoredLightmapVertexLayout`）上传刚体和蒙皮（glTF 蒙皮与包络蒙皮）带顶点色的部件，并在 `ShadingLit`（含法线贴图部件、`Material.Unlit`、HDR `LinearOutput`、烘焙光照贴图及 `NoGPUCompute` 回退路径）、`ShadingUnlit` 与辅助裁切通道中，于 `alphaMode: MASK` 裁切和 `BLEND` 混合之前将基础色与 alpha 乘以线性顶点色；对象的 `material` 覆盖材质同样会继续乘以模型的 `COLOR_0`。没有 `COLOR_0` 的部件继续使用 32 字节顶点布局和原有管线，带顶点色的管线变体仅在首次准备带顶点色的部件时按需编译。

带蒙皮的 glTF 节点按蒙皮绘制（#3192）。它的部件在 `Part.Skin`（一个 `*PartSkin`，权重已归一化）中保留每个顶点的关节影响：没有后续 `JOINTS_n` / `WEIGHTS_n` 组给该顶点权重时，原样使用 `JOINTS_0` 和 `WEIGHTS_0`；否则在所有组中合并影响（同一关节的权重相加，权重相同时按组的顺序），保留最大的四个并重新归一化（`render3d.GLTFSkinInfluences`）。`Model.SkinInfluenceLoss` 统计影响超过四个的顶点数和单个顶点被丢弃的最大权重占比，每个蒙皮图元只算一次，便于工具说明这类模型为何与制作工具中的变形不同；没有丢弃时为零值。它的 drawable 的 `Skin` 列出 Build 为蒙皮关节创建的节点（`Skin.Joints`，按蒙皮中的顺序；对应的 glTF 节点索引在 `Skin.JointNodes` 中，逆绑定矩阵在 `Skin.InverseBind` 中）。同一模型中使用同一个 glTF 蒙皮的 drawable 共用一个 `*Skin`。按照 glTF 2.0 的规定，蒙皮网格只由关节决定位置，网格节点自身的变换会被忽略，因此在关节移动之前模型以绑定姿势绘制。要摆出姿势，可以设置关节节点的 `Local`（在对象节点下按名称查找），也可以应用 `anim3d` 采样出的姿势：`Skin.ApplyPose(pose)` 会设置所有在姿势中有对应 glTF 节点索引的关节，`anim3d.Player.Pose` 和 `anim3d.NewRig` 创建的骨架都按这种索引排列关节。`Skin.JointMatrices(dst, at)` 返回节点 `at` 空间中的蒙皮矩阵，供自己做蒙皮的游戏使用。如果蒙皮的关节没有全部构建在对象之下（例如 `modelNode` 只指定了蒙皮网格），该蒙皮会被丢弃，网格在它的节点处按刚体绘制。`modelNode` 指定的是关节时，Build 把这个关节作为对象节点的子节点并保留它自己的变换，因此摆姿势不会移动对象在场景文件中的位置。蒙皮部件更粗糙的 LOD 级别可以是蒙皮的，也可以是刚性的。蒙皮只用到该部件蒙皮中关节且逆绑定矩阵相同的 `_LOD<n>` 同级节点或导入附属文件中的 `node` 级别会成为一级（`PartLOD.Skin`，其关节索引改写为该部件蒙皮的索引），`Renderer` 用该部件的关节矩阵为所绘制的级别蒙皮，因此远处的角色以少得多的三角形跟随动画。网格没有关节影响的级别（例如远处的卡片）不做蒙皮，用自己的材质在该部件的节点处绘制，因此随节点移动，但不跟随任何关节（#5159）。蒙皮到其他关节或以其他绑定姿势绑定的级别、有关节影响却没有蒙皮的级别、`mesh` 或其他 `model` 目标的蒙皮级别以及按 `ratio` 生成的级别（简化会丢失关节影响）不会使用，`game check` 会对这样的 `_LOD<n>` 同级节点和 `MSFT_lod` 替代节点发出警告（`scenemodel.LODSkinProblem`）。只有 `Renderer` 会为这些级别蒙皮，因此 `Built.AppendDrawItems` 不会给蒙皮部件 `LODs`。只要关节移动，`Renderer` 就会在当帧重新蒙皮，主通道和阴影通道使用同样的结果，并按摆出姿势后的包围盒剔除蒙皮部件、拟合方向光阴影贴图和采样探针。可见部件若按其关节允许的包围盒（每个关节对其所带动的静止顶点的变换）判断，相机和画面中显示的阴影都触及不到，就保留上一次的姿势，在能被看到之前不在任何通道中绘制，因此屏幕外的人群开销很小；关节移动的部件并行蒙皮，`RenderStats.SkinnedParts` 与 `SkinCulledParts` 分别统计两者。`Renderer` 尽可能在顶点着色阶段蒙皮，包括卡通着色、描边、SSAO 与 SSR 的深度和法线通道，以及 Alpha 遮罩或被裁剪的阴影；此时剔除与阴影范围使用关节允许的包围盒，而不是精确的姿势包围盒。以下情形回退到 CPU：部件带有变形目标、布料、网格碰撞体、光照贴图、透射、自定义着色器或特性材质（sheen、清漆贴图、细节贴图、matcap），启用了方差阴影、接触阴影或彩色阴影，以及使用自有材质的较粗 LOD 级别；`Renderer.FramePrepStats` 按 `CPUSkinReason` 统计这些部件。描边平滑的是静止姿势的法线，因此同一位置的顶点权重不同时，线条可能与 CPU 路径略有差异。没有渲染器时，`Built.WorldBounds` 在 CPU 上蒙皮各部件，返回精确的姿势包围盒；`Built.AppendDrawItems` 为每个蒙皮部件给出包住当前姿势的保守包围盒（`render3d.SkinnedBounds`）；`Built.UpdateSkinBounds()` 会把节点的 `LocalBounds` 以及 `Built.AttachMeshColliders` 挂载的网格碰撞体三角形更新到当前姿势，使 `scene3d` 拾取命中摆出姿势后的肢体；在调用它之前，节点的 `LocalBounds` 保持 `Build` 时或上次调用时的姿势。`Drawable.PosedMesh(part)` 返回部件在当前姿势下（含变形权重）的顶点、法线和切线，以及把它们放到世界空间的矩阵，供 `lightbake.RenderCamera` 等 CPU 使用方读取；`Drawable.PartMirrored(part)` 报告该矩阵与蒙皮关节合起来是否反转了部件的环绕方向，即 `Renderer` 以顺时针为正面绘制它的情形。glTF 蒙皮不在 `Built.Skins` 中（它只列出包络蒙皮），要通过各 drawable 的 `Drawable.Skin` 访问。`Skin.WorldBounds` 与 `Skin.PartWorldBounds` 依赖蒙皮自己的 drawable，因此只适用于包络蒙皮。

glTF 材质的所有贴图都保留在部件的 `Material` 中：`BaseColorTexture`、`MetallicRoughnessTexture`、带 `NormalScale` 的 `NormalTexture`、带 `OcclusionStrength` 的 `OcclusionTexture`、`EmissiveTexture`、来自 `KHR_materials_transmission` 的 `TransmissionTexture`（其系数保存在 `Transmission` 中），以及来自 `KHR_materials_clearcoat` 的 `ClearcoatTexture`、`ClearcoatRoughnessTexture` 和带 `ClearcoatNormalScale` 的 `ClearcoatNormalTexture`（系数保存在 `Clearcoat` 与 `ClearcoatRoughness` 中），每个都是共享的 `*Texture`（基础色和自发光为 sRGB，其余为线性数据）；`KHR_materials_ior` 保存在 `IOR` 中（`ior` 为 `0` 时与 render3d 一样按默认值 `1.5` 绘制，无效的值会令 `Build` 失败）；当 glTF 材质启用了 `KHR_materials_unlit` 时还会设置 `Material.Unlit`。`Renderer` 会采样以上全部贴图：基础色、金属度-粗糙度、遮蔽、自发光、透射、清漆贴图，以及光照着色中的法线贴图。粗糙度和金属度是系数乘以贴图的绿色和蓝色通道，遮蔽（红色通道，按 `OcclusionStrength` 混合）只压暗环境光和基于图像的光照，自发光是 `Emissive` 乘以自发光贴图的纹素，`ShadingLit` 与 `ShadingUnlit` 均如此。每张贴图按自己的 `texCoord` 与 `KHR_texture_transform` 采样，取自 `Material.SlotUVs`，扩展的贴图则取自 `Material.LobeUVs`。

`Material.DepthLayer` 让贴在另一表面上的覆盖物（贴花、装饰条、招牌、路面标线、地毯等）在任意相机距离下都画在该表面之上，不出现深度冲突（z-fighting）。`Build` 从 glTF 材质的 `extras.depthLayer`（或 `depth_layer`）读取它并钳制到 `[-16, 16]`（不是数字时 `Build` 失败），也从材质文件的 `depthLayer` 读取。`Renderer` 在光照、无光照、卡通、透射与光照贴图部件以及 SSAO 和 SSR 预通道的顶点阶段把它传给 render3d 的 `apply_depth_layer`，正值层把深度朝相机拉近几个深度缓冲单位，屏幕位置不变；自定义着色器部件、地形植被、毛发与轮廓线忽略它，没有深度层的部件绘制不变。

## 绘制

`Built.AppendDrawItems` 为每个可见且启用的节点的每个部件追加一个 `render3d.DrawItem`，带有节点的世界矩阵、部件的世界包围盒（取形变和蒙皮后的形状），以及它的网格、材质和管线 ID，供游戏自己的 `render3d.Queue` 使用。`Built.Part` 把条目的 ID 映射回它的 drawable 和部件。在 `Build` 之后修改 drawable 几何（部件的 `Mesh` 或 `VertexColors`，或它的 `LODs`）的工具，要在渲染前调用 `Built.GeometryChanged(drawable)`：部件和各级别会得到不与其他部件或 `Built` 共用的新 `MeshID`，因此 `Renderer` 会上传新几何而不是复用共享的 GPU 网格，`AppendDrawItems` 也会给出新的级别计数。顶点数变化的部件或级别会失去形变目标，因为形变目标为每个顶点保存一个增量（要沿用绑定，先用 `Drawable.MorphTargets` 或 `LODMorphTargets` 读出，再用 `SetMorphTargets` 或 `SetLODMorphTargets` 设置新的）；顶点数不变的则在编辑后的网格上保留它们。用 `Renderer.Add` 添加的 `Built` 要先移除再重新添加；传给 `NewRenderer` 的 `Built` 需要新建 `Renderer`。

`Renderer` 在 `gpu.Device` 上绘制一个 `Built`：它把每个网格、纹理（`Texture.KTX2` 以 sRGB 走 `render3d.LoadKTX2` 直接转码为设备支持的块压缩格式，PNG/JPEG `Texture.Image` 走 `render3d.UploadTexture`）、天空立方体贴图、IBL 预滤波贴图与阴影贴图上传一次，在 `RenderStats.TextureBytes` 中计入常驻 GPU 纹理显存，并通过 `render3d.ClusteredLightSystem` 进行集群前向光照。每帧调用 `PrepareScene(cam)` 上传相机、场景光源（`Built.SceneLights`）、阴影、雾效、IBL 和色调映射（或调用 `Prepare(cam, lights)` 覆盖为自定义 `render3d.LightRig`），在开启阴影时于主渲染通道前调用 `RecordShadows(frame)`，以 `ClearColor(fallback)` 清屏，并在主通道中依次调用 `DrawSky(pass)` 与 `Draw(pass)`。当绘制目标尺寸与 `dev.SurfaceSize()` 不同时，在 `PrepareScene` 前调用 `SetViewport(width, height)`；`ClusteredLights()` 暴露底层 `*render3d.ClusteredLightSystem` 以便查询运行模式与每帧统计，`RendererOptions.ClusterConfig` 可覆盖默认配置：

在 `PrepareScene` 或 `Prepare` 之后，`r.ShadowInfo()` 会报告方向光、聚光与点光阴影贴图是否启用、各贴图分辨率，以及方向光贴图拟合出的世界空间宽度和纹素大小。带烘焙光照贴图的静态部件同样绑定方向 L1 光照贴图（`PartLightmap.DirectionalTexture`）、4 通道混合光阴影遮罩（`PartLightmap.ShadowmaskTexture`、`ShadowmaskLights`）、实时 CSM/方向光动态阴影（按 `min(realtimeShadow, bakedShadowmask)` 融合并在超出级联距离后平滑过渡至烘焙阴影遮罩）以及仅镜面的反射探针/天空 IBL（不重复叠加漫反射 SH IBL）。

面向立体、XR 或多视口渲染时，可将视点无关的每帧准备与逐眼视图准备拆分：每帧调用一次 `PrepareSceneFrame(eyes...)`（或 `PrepareStereoFrame(stereo)` / `PrepareFrame(lights, eyes...)`）集中完成形变目标更新、CPU 蒙皮（按全部视角视锥的并集剔除）、布料顶点上传、世界变换与绘制项收集、贴花投影以及共享阴影准备（含并集视锥 CSM 拟合以及投射阴影的地形区块、植被与毛发丝带），调用一次 `RecordShadows` 录制阴影，再对每只眼依次调用 `PrepareEye(eyeCam)` 并录制提交该眼视图（也可直接使用 `PrepareStereo(stereo, onShadows, onEye)` 辅助方法）。请先提交上一只眼的 GPU 编码器再为下一只眼调用 `PrepareEye`，避免逐眼相机与集群光照 uniform 在执行前被覆盖；在屏可见性通过 `render3d.VisibilityTracker.MergeIDs` 将同帧各眼合并后与上一帧比对，自动曝光仅在首眼适应一次以保证双眼亮度一致。`FramePrepStats()` 可查询累计 `SkinPasses`、`MorphPasses` 以及当前帧的蒙皮/形变部件计数。

```go
r, err := scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{})
if err != nil {
	return err
}
// 每帧：
cam, _ := built.ActiveCamera(aspect)
if _, err := r.PrepareScene(cam); err != nil {
	return err
}
r.RecordShadows(frame)
pass := frame.BeginRenderPass(gpu.RenderPassDesc{
	ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x10141c))}},
	DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
})
r.DrawSky(pass)
r.Draw(pass)
pass.End()
```

它的着色器（`ShaderWGSL`）集成了 render3d 的金属度-粗糙度直接光照（带可选的基底上清漆 GGX 层）、方向光/聚光/点光阴影贴图、基于图像的光照（IBL）、距离雾与高度雾，以及场景色调映射和曝光（`none`、`reinhard`、`aces`、`neutral`、`agx`；`environment.adjustments` 及其 LUT 需要 [HDR 后处理目标](#hdr-后处理目标与调色)），并支持基础色、金属度-粗糙度、遮蔽与自发光纹理（按变换后的网格 UV 采样，或在设置 `uv.triplanar` 时按对象空间三平面盒式投影采样）、alpha 镂空、屏幕空间 alpha 哈希抖动、从观察者一侧照亮的双面表面、光学透射与折射率以及半透明混合。材质设置了 `rim`、`backlight`、`anisotropy`、`sheen` 或 `subsurface` 的部件会通过按需编译的光照管线变体绘制（覆盖存储缓冲与 uniform 回退集群光照、HDR 线性输出、顶点颜色与法线贴图，并与 PBR 贴图、SSAO、2×2 聚光阴影图集、聚光投影 cookie 及矩形面光源组合），在材质纹理旁额外绑定由 `render3d.MaterialFeatureUniform` 与 `render3d.MaterialLobeUniform` 组成的 80 字节 uniform，并在带法线贴图时使用顶点切线、其余情况逐片元通过屏幕空间导数推导切线架（UV 导数退化时回退为投影到表面的世界 `+X`，并按 `anisotropy.rotation` 旋转）。光泽按 `KHR_materials_sheen` 的规定以 Charlie 波瓣叠在基底之上；次表面取漫反射光中 `amount` 的部分并着色返回：薄表面（`radius: 0`，漫透射）从背面透出，实体则按 `radius` 乘以屏幕空间导数给出的表面曲率越过明暗交界线环绕，最多为全幅（`render3d.SubsurfaceWrap`；把导数计为零的设备固定按半幅环绕）；基于图像的光照和面光源都会添加二者。光泽、漫透射与厚度贴图打包进同一个 2D 纹理数组，只由另一个变体为带有这类贴图的部件绑定，使带法线贴图且有受光贴花的部件仍在 WebGPU 每阶段 16 个采样纹理之内；厚度为零的纹素按 glTF 的规定视为薄表面。glTF 部件的 `KHR_materials_specular` 或 `KHR_materials_iridescence`（`Material.Specular`、`Material.Iridescence` 及其贴图）改变了 IOR 给出的反射时，通过该纹理数组管线的镜面层变体绘制：镜面系数与颜色缩放并着色电介质反射，Belcour & Barla（2017）薄膜在电介质与金属基底上产生干涉，在每种光源和基于图像的光照下都与 `lightbake` 路径追踪器的着色一致（`render3d.EvaluatePBRSpecularLayer`；面光源保留 IOR 的菲涅尔项）；该变体还会在其上叠加部件的清漆系数，但不使用清漆贴图。显式写出的默认值（系数 1 与白色、没有系数或厚度的薄膜）保持部件原有管线。未设置这些字段的部件保持 `ShaderWGSL` 与 `render3d.PBRDrawUniform` 完全不变；`ShadingUnlit`、辅助通道、无光照材质、`shading: toon`、透射部件、烘焙光照贴图部件与地形忽略 `rim`、`backlight`、`anisotropy`、`sheen`、`subsurface`、镜面层与虹彩。移动、隐藏或显示节点（包括光源或相机节点）会在下一次 `PrepareScene` 或 `Prepare` 中生效；改写光源 `Light.Doc` 的颜色或强度、`Built.Environment.Ambient`、`Built.Environment.IBLIntensity` 或 `Built.Environment.Fog` 也一样，因此游戏无需重新构建场景就能按一天中的时间重新布光（`examples/showcase3d` 就是这样做的）。编辑器的 3D 视口复用同一条 `Renderer` 管线，因此光源、阴影、天空、雾效、色调映射与当前 3D 相机在编辑器中的画面与游戏第一帧保持一致（[编辑器](editor.md#3d-视口890)）。

`Material.Transmission` 大于 0 的受光照部件会在不透明部件之后、alpha 混合部件之前按从远到近的顺序，用各自的管线绘制（`DrawTransmissive`）：采用 render3d 按 `IOR` 计算的电介质菲涅尔与背景透射公式（以 `render3d.ShadePointWithBackground` 为 CPU 参考），并与其他受光照部件一样应用阴影、IBL、雾效、光照图层、色调映射、alpha 镂空与 alpha 哈希，以及金属度-粗糙度、遮蔽与自发光贴图，`TransmissionTexture` 的红色通道会缩放 `Transmission`。它们透出的背景已经过雾效和色调映射，所以会在它们自身的光照完成雾效和色调映射之后再叠加。它们按材质的 alpha 模式投射阴影，与同一模式的不透明部件相同。它们目前还不绘制法线贴图、烘焙光照贴图和 glTF `COLOR_0` 顶点颜色，unlit 部件会忽略 `Transmission`。它们会透出背后的不透明场景：当 `RecordScene` 的颜色目标可以采样时，它会在不透明通道与透明通道之间复制该目标；否则（例如交换链）先用 `RecordTransmissionBackground` 把天空和不透明部件绘制到渲染器自有的目标中；`CaptureFrame` 与 `RenderImage` 也是如此。在自己的渲染通道中调用 `Draw` 的调用方，要在 `RecordShadows` 之后、该通道之前调用 `RecordTransmissionBackground(target, clear, drawSky)`，编辑器视口、模型预览与缩略图、探针烘焙以及 mcp3d 截图都是这样做的；不调用时这些部件背后是黑色背景。这个背景会把不透明部件再绘制一次，且只发生在含有可见透射部件的帧中。在屏幕上重叠的透射部件（例如杯中的水，或前后两扇窗）会分层绘制，位于另一部件内部的部件先绘制，每一层都能透出它之前的各层。第一层之后的每一层需要多复制一次目标并多一个渲染通道；最多四层，更长的一列中最远的部件共用第一层，只透出不透明场景。同一网格内的各部分不会互相透出。`HasTransmission` 报告当前准备的帧是否含有透射部件；不含时绘制方式与以前相同。

`DrawPipeline` 为受光材质分配管线 ID `0–3`（双面 × 混合），为无光照材质（`Material.Unlit`，来自 `unlit: true`、`shading: unlit` 或 glTF `KHR_materials_unlit`）分配 `4–7`。在 `ShadingLit` 下，`Renderer` 使用逐材质无光照片元变体绘制 `4–7`：按相同的 alpha 镂空、alpha 哈希抖动、可见性抖动与混合规则计算 `base_color * texel + emissive * emissive_texel`，跳过光源、阴影、IBL、探针与烘焙光照贴图，但仍应用场景雾效、曝光与色调映射（在 `RendererOptions.LinearOutput` 下输出未裁剪的线性辐射度）；无光照部件仍会按对象的 `castShadow` 投射阴影。`SetShading` 切换整帧视图模式：默认的 `ShadingLit`，或 `ShadingUnlit`，后者以每个表面（无论受光还是无光照材质）带纹理的基础色加自发光色（乘以自发光贴图）绘制，跳过光照、雾效与色调映射，就像编辑器的无光照视图那样；它的管线在第一次切换到它时创建（或通过 `RendererOptions.PrecompileUnlit` 预编译）。

对象的 `tint`、`modulate` 与 `selfModulate` 会给它绘制的部件着色，两种着色方式下都生效，规则与 2D 精灵相同：每个部件的基础色乘以该对象及其所有祖先对象的 `modulate`，再乘以对象自身的 `selfModulate` 与 `tint`；这些颜色在 sRGB 中相乘，再像材质文件的 `baseColor` 那样转换到线性光，因此白色材质加 `tint: "#f2a93a"` 的绘制结果与 `baseColor: '#f2a93a'` 的材质相同。glTF 模型的各节点、网格地图的瓦片以及 CSG 结果都取绘制它们的对象的颜色；`modulate` 会传给子对象，`selfModulate` 与 `tint` 不会。只有红、绿、蓝三个通道生效：3D 中忽略这些颜色的 alpha 与对象的 `alpha`，自发光色也不相乘。相乘发生在每次绘制上，所以共用同一材质文件的对象仍共用同一个 GPU 材质。渲染器在每次 `PrepareScene` 或 `Prepare` 时从对象文档读取这些颜色，因此直接写 `ObjectDoc.Tint`、`Modulate` 或 `SelfModulate`，用 `animclip` 属性轨道为 `tint`（`animclip.PropertyTint`）设关键帧，或用过场动画的 `animation` 轨道为 `tint` 设关键帧，都会在下一帧生效，无需重新构建。以 `ShadingLit` 绘制的带烘焙光照贴图的部件和地形不会被着色。

另外三种着色是辅助通道，用于合成以及逐像素检查渲染结果，类似 Blender 的视图层通道。每种都为每个像素写入一个不透明的值，不做 sRGB 编码，部件、地形和植被都一样，并保留 lit 路径的 alpha 镂空、alpha 哈希抖动与可见范围抖动：

- `ShadingDepth` 以灰度写入线性视图深度 `1 - clamp((depth - near) / (far - near), 0, 1)`，近处为白，远处与背景为黑。`near` 与 `far` 是传给 `PrepareScene` 或 `Prepare` 的相机的近、远裁剪面；`SetDepthRange(near, far)` 从下一次 `Prepare` 起为一系列帧固定这个范围，`SetDepthRange(0, 0)` 恢复为相机的范围。
- `ShadingNormal` 以 `normal * 0.5 + 0.5` 写入世界空间几何法线，双面表面的背面会翻转法线，背景为 (128, 128, 128)。法线贴图不会扰动它。
- `ShadingObjectID` 以 `ObjectIDColor(id)` 返回的纯色绘制场景对象的每个部件、地形和植被实例，背景为黑：即对象 ID 的 FNV-1a 32 哈希的低 24 位，且不会是黑色。它只取决于 ID，因此在每一帧、每次运行和任意对象顺序下都相同，调用方把像素与已知 ID 的 `ObjectIDColor` 比较即可映射回对象。与任何 24 位哈希一样，不同的 ID 可能得到同一种颜色。请以单采样渲染，因为多重采样解析会在边缘混合颜色。

这三种通道不绘制天空、不记录阴影通道，也不应用光照、雾或雾体积，并跳过贴花以及 alpha 混合的部件与植被（它们同样不写入深度）。它们在 `RenderImage` 中也忽略摄像机的景深，且 `HasSSR` 在这些模式下返回 false，因此不会有模糊或反射混合数值。`ClearColor` 返回它们的背景色。它们的管线与 unlit 一样在第一次切换时创建，在没有存储缓冲区的设备上使用 uniform 缓冲区变体。`RenderImageOptions.Shading` 与 `game render -shading depth|normal|id` 把它们渲染为 PNG；HDR 路径（`RenderImageOptions.HDR`）需要 `ShadingLit`。

### 反向外壳轮廓线

带有 `outline`（`Material.OutlineColor`、`Material.OutlineWidth`、`Material.OutlineScreen`）的材质会在 `DrawOpaque` 绘制不透明、镂空与哈希透明表面之后紧接着执行一次反向外壳轮廓通道（`RenderImage`、`RecordScene`、`ShadingUnlit` 与 `PostTarget` HDR 路径均包含该通道）。镂空与哈希透明轮廓会使用绘制 UV 变换采样基础色贴图，并沿用主通道相同的 alpha 截止与确定性屏幕空间哈希丢弃逻辑，从而保留透明孔洞与抖动淡出。`Renderer` 会为每个带轮廓线的网格通过 `render3d.SmoothOutlineNormals` 生成并缓存一份平滑法线副本，使立方体、CSG 等硬边网格的棱角保持闭合，并在蒙皮（`Part.Skin`）或 `cloth3d` 网格形变时原地同步更新平滑轮廓几何；该通道剔除正面（对行列式为负的镜像变换改用顺时针正面）、深度比较为小于等于并开启深度写入，按裁剪空间投影法线（`space: screen`，在渲染目标高度下保持恒定像素宽度，再乘以 `RendererOptions.OutlinePixelScale`；超采样渲染把它设为超采样倍数，使输出中的宽度不变）或世界空间法线（`space: world`，世界单位）向外挤出，并朝远离相机的方向后移两倍宽度，使光滑表面上细小褶皱与凸起（例如雕刻网格的接缝）的背面留在正面之后，而不会透出成短划线。通道仅绘制通过 `r.plan.Opaque` 的视锥剔除、遮挡剔除、`visibilityRange` 与 LOD 选择的部件，并使用对应的 LOD 网格与屏幕门抖动淡出。

材质的 `outline.widthVertexChannel`（`r`、`g`、`b` 或 `a`）与 `outline.widthMap`（`texture` 按线性数据读取，`channel` 默认为红色通道）会在两种空间下逐顶点缩放轮廓宽度（`Material.OutlineWidthSource`），使眼睛、指尖与发梢处的线条变细：前者取部件顶点色（glTF 模型的 `COLOR_0`，静态、蒙皮与变形网格均可）的该通道，后者在轮廓的顶点阶段按基础色的 UV 与 UV 变换采样图像的该通道。三角形三个角的宽度都为 0 时不绘制轮廓，可用于隐藏接缝与折痕（例如焊接的手腕）处的线条。按顶点通道加权的网格会得到一份独立的轮廓副本，权重存放在其平滑法线的长度中。

限制：半透明混合部件（`AlphaBlend`，例如 `opacity < 1`）与 `castShadow: only` 部件会跳过轮廓通道，辅助 AOV 通道（`ShadingDepth`、`ShadingNormal`、`ShadingObjectID`）、阴影通道与探针烘焙（`RendererOptions.DisableOutlines`）不绘制轮廓，与后方表面距离小于两倍宽度的轮廓（例如脚与地面相接处）会被遮住，且反向外壳挤出只生成外轮廓（不做屏幕空间折痕、深度不连续或材质边界边缘检测）。未设置 `outline`（或轮廓 alpha 为 0）的材质不会创建轮廓网格或管线，渲染结果与之前逐字节一致。

负缩放会镜像对象：`scaleX: -1` 的基本体 `mesh`、CSG 对象、glTF `model` 或它的某个 `modelNode` 绘制成未镜像对象的镜像，剔除的面、光照（包括双面表面）、烘焙光照贴图以及方向光、聚光灯和点光源阴影都与未镜像时一致。世界矩阵的行列式为负（翻转一个或三个轴）时，每个三角形在屏幕上的绕序都会反过来，所以 `Renderer` 用把顺时针三角形当作正面的管线变体绘制这样的部件，阴影贴图也同样处理；翻转两个轴相当于旋转，仍用普通管线。蒙皮部件经由模型矩阵乘以关节矩阵到达屏幕，因此两者中恰有一个镜像时部件才算镜像：在一个轴上缩放为 `-1` 的 glTF 关节会像节点的负缩放一样镜像它带动的部件，而同样的关节放在 `scaleX: -1` 的对象下则相互抵消。一次绘制只有一种正面，所以蒙皮权重同时落在镜像与未镜像关节上的部件，采用承载其一半以上权重的关节的绕序，主要由其他关节带动的三角形会内外颠倒。这项判断在每次 `Prepare` 时进行，因此运行时或过场动画改变的缩放会在下一帧生效。这些变体在第一个镜像部件被准备时才创建，没有镜像部件的场景不会创建它们。

渲染器绘制的每个通道，其附件的每像素采样数都必须等于 `RendererOptions.SampleCount`：0 和 1 表示单采样，2 及以上经 `render3d.ClampSampleCount` 处理（设备支持 `Features.MSAA4x` 时为 4，否则为 1），与 `render3d.NewMSAATarget` 一致；`Renderer.SampleCount()` 返回处理后的采样数。NSGo 会跳过管线与通道不匹配的绘制，所以渲染器在采样数不同的通道里什么也画不出来。`Built.Environment.Antialiasing` 是场景 `environment.antialiasing` 要求的 `render3d.AAMode`；渲染目标归调用方所有，渲染器不会自行应用它（拥有自己目标的 `RenderImage` 与 `ImageRenderer` 会应用，见下文）。`msaa2x` 与 `msaa4x` 时，用 `Antialiasing.SampleCount()` 创建 `render3d.MSAATarget`（或交换链），并把同一个采样数传给 `RendererOptions.SampleCount`；`fxaa` 时以单采样绘制，再对结果运行 `render3d.FXAAPass`（[抗锯齿](render3d.md#抗锯齿msaatargetfxaapass)）。带局部雾体积的 `Built` 需要单采样的渲染器，因为雾体积通道要采样场景深度；否则 `NewRenderer` 返回错误。

`SetGPUTimer(timer)` 为渲染器挂接 [`*render3d.GPUTimer`](render3d.md#渲染统计gpu-计时与-gpu-预算)：`PrepareScene` / `Prepare` 会推进计时器并用最近完成的 GPU 帧填充 `RenderStats.GPUMs` 与 `RenderStats.Passes`，`RecordShadows` 将阴影通道标注为 `"shadows"`，而 `RecordScene(frame, desc)` 会依次录制阴影及 `"sky"`、`"opaque"`、`"transparent"` 通道（未挂接计时器时则保持单主通道）。若需自行管理渲染通道边界，也可分别调用 `DrawOpaque` 与 `DrawTransparent`。

### 场景 3D 粒子

`Renderer` 在透明阶段（`DrawTransparent`、`Draw`、`RecordScene` 与 `CaptureFrame`）于半透明部件与植被之后绘制 `Built.Emitters3D`、`Built.Effects3D`（含通过 `Renderer.Add` 添加的发射器与复合效果）以及通过 `SetParticles3D` 传入的外部发射器（如过场动画 `control` 片段）。在 `Prepare` / `PrepareScene` 期间，每个可见且匹配 `Renderer.LayerMask()` 的发射器或效果槽位都会同步节点世界变换，在混合模式为 `alpha` 或 `premultiplied` 时按相机深度从后向前排序，上传广告牌实例（`particles.GPUParticles3D`）、实例化网格通道（`particles.GPUMeshParticles3D`，经场景 `ModelResolver` 解析 `meshPath` 或带权重的 `meshPaths` 变体，除通道材质设为 `unlit` 外均按场景 `LightRig` 光照着色）与 3D `ribbon` / `tube` 拖尾（`particles.GPUParticleTrails3D` 与 `particles.NewTrail3DPipeline`），按相机深度从远到近稳定排序各绘制批次（同深度保持文档顺序），并将粒子数、绘制调用数、网格三角形数与拖尾顶点数计入 `RenderStats`。粒子与拖尾会对不透明几何体执行深度测试但不写入深度，支持 `alpha`、`additive` 与 `premultiplied` 混合模式，并在配置了 `flipbook` 时使用翻页图集管线变体。广告牌粒子颜色为 sRGB，与精灵一样在线性空间着色：材质基础色纹理保持 sRGB 解码，`RendererOptions.LinearOutput`（`glow` 与 `autoExposure` 会强制开启）下的光照着色写出线性值，其他通道在目标格式不是 sRGB 时编码为 sRGB，因此同色的广告牌粒子与 `sprite3d` 绘制出相同的像素。

`Renderer` 同时遵循逐对象阴影模式（`castShadow`）、渲染图层（`layers`，主通道通过 `SetLayerMask` 过滤，光照与阴影通过 `light.lightMask` 和 `light.shadowMask` 过滤）以及 `visibilityRange`（距离剔除与 Bayer 屏幕门抖动淡出）。每次 `Prepare` / `PrepareScene` 都会通过内置的 `render3d.VisibilityTracker` 跨帧比对逐对象在屏可见性，可通过 `Visible(objectID)`、`EnteredObjects()`、`ExitedObjects()`、防重入且稳态零分配的 `DispatchVisibility(onEnter, onExit)` 以及 `ResetVisibility()` 读取或重置。

`Renderer` 会把两类历史从一帧带到下一帧，各自有对应的重置方法，用于把某一帧当作第一帧来渲染，镜头硬切、跳转进度、乱序渲染帧或在多个渲染器上并行渲染时都需要这样做：

- `ResetVisibility()` 清除 `Visible`、`EnteredObjects` 与 `ExitedObjects` 背后的在屏可见性历史（下一次 `Prepare` 会把所有可见对象报告为进入），以及 `visibilityRange` 的距离滞回状态。
- `ResetLODHistory()` 清除每个对象上一帧绘制所用的 LOD 级别。LOD 滞回（`RendererOptions.LODHysteresis`，或经由 `Built.LODHysteresis` 的附属文件 `lodHysteresis`）依靠它让处于滞回区间内的对象保持原级别。重置后，下一次 `Prepare` 只根据当前相机选择级别，绘制出的像素与新建的 `Renderer` 相同。

### 场景标签与精灵

`Build` 把对象的 `label3d` 记录构建为 `Built.Labels3D` 上的 `*Label3D`，把 `sprite3d` 记录构建为 `Built.Sprites3D` 上的 `*Sprite3D`，均按文档顺序排列并跟随对象的节点。`Renderer` 在透明阶段（`DrawTransparent`、`Draw`、`RecordScene`、`CaptureFrame` 以及无头的 `RenderImage` / `ImageRenderer`）用 `render3d.Label3D` 与 `render3d.Sprite3D` 绘制它们，不受光照且双面可见：每个都对场景做深度测试但不写入深度，并按节点位置的裁剪空间深度，与 alpha 混合部件一起按从远到近的顺序 alpha 混合，因此前方的几何体会遮住它，前方的透明表面会给它染色。节点被隐藏、禁用，或所在层不在 `Renderer.LayerMask()` 内时不绘制；颜色取对象的 `modulate`（连同祖先的）、`selfModulate`、`tint`（仅 RGB）与 `alpha`，每次 `Prepare` 都从实时文档读取，所以过场动画移动、显示、隐藏或染色该对象时，下一帧的标签或精灵随之改变。深度、法线与对象 ID 着色模式都不绘制它们；每个在 `RenderStats` 中计一次透明绘制调用，每个四边形计两个三角形。

- **标签**：文字以节点为中心，em 高度为 `size`（为 0 时取 0.25）乘以节点的世界 Y 缩放。`billboard: true` 时朝向摄像机；否则位于节点的 XY 平面内，从 +Z 一侧阅读。`outline` 以该颜色绘制 0.1 em 宽的描边。`width`（乘以节点的世界 X 缩放）给出以节点为中心的文本框宽度，文字在其中按单词边界换行；`align`（`left`、`center` 或 `right`，默认 `center`）决定每行在框内的位置，没有 `width` 时则相对最宽的一行对齐；`lineSpacing` 是字体行高的倍数（为 0 时取 1）。`fit: shrink` 把文字整体等比缩小，最多缩到 `size` 的十分之一，直到换行后的文字放得进 `width` 与 `height`（乘以节点的世界 Y 缩放，仅在 `fit: shrink` 时可设），因此运行时换入的字符串（例如译文）不会超出招牌，放得下的文字仍保持 `size`。`font` 指向经 `BytesResolver` 读取的 `.ttf` 或 `.otf` 文件（为空时用 Go Regular），以每 em 64 像素光栅化为只含该标签字符的单通道有符号距离场，并带上这些字符之间的字距；`.json`（msdf-atlas-gen）或 `.fnt`（带 `distanceField` 记录的 BMFont）有符号距离场字体按原样加载，其页面图像经 `ImageResolver` 从同一目录读取。字体加载失败时，`Build` 在对象的 `label3d.font` 字段处报错。字体缺少的字符不绘制。文字与字体在 `Build` 运行时读取：修改后需重新构建。
- **精灵**：纹理按材质文件纹理的方式读取，以 sRGB 解码、线性夹取采样绘制，以节点为中心，每个纹理像素为 `pixelSize`（为 0 时取 0.01）个世界单位乘以节点的世界 X、Y 缩放，并按对象的 `flipX` 与 `flipY` 镜像。`billboard` 为 `enabled`（默认）时朝向摄像机，`axial` 绕节点的 Y 轴旋转，`fixed` 保持节点的旋转、朝向 +Z。`frames: [列, 行]` 把纹理切成网格；`fps` 大于 0 时，`Sprite3D.Frame()` 按 `Sprite3D.Time` 从左到右、从上到下循环播放各格，`Built.SeekTime` 会设置该时间（`RenderImageOptions.Time` 亦然）。`range: [first, count]` 只播放这些格，`loop: false` 停在其中最后一格，`Sprite3D.Play(first, count, loop)` 在运行时切换片段并从当前时间重新开始。`directions: N` 把行（`directionAxis: columns` 时为列）按视角方向均分成若干段，每帧按摄像机绕节点 Y 轴的偏航角显示对应的段：方向 0 是从节点局部 +Z 一侧看到的样子，摄像机从上方看逆时针环绕时编号递增，`directionOffset`（弧度）旋转方向 0 的中心。`mirror: true` 只存方向 0 到 N/2，其余方向用对应方向水平翻转绘制，因此 8 个方向只需 5 段；`range` 与 `Play` 按单段内的格计数，`Sprite3D.Direction(cam)` 与 `Sprite3D.Cell(dir)` 报告实际绘制的内容。

### 自动包络蒙皮

版本 4 场景中的内置基本体（`mesh`）、glTF 模型（`model`，可选配合 `modelMesh` 或 `modelNode`）或根级 CSG 对象（`csg`）可以通过 `skin` 把顶点绑定到场景中的关节对象：

```yaml
- id: hip
  "y": 1
  children:
    - id: knee
      "y": -0.38
      children:
        - id: ankle
          "y": -0.38
- id: leg
  "y": 0.62
  scaleX: 0.08
  scaleY: 0.4
  scaleZ: 0.08
  mesh: capsule
  skin:
    joints: [hip, knee, ankle]
    radius: 0.12
    subdivisions: 16
```

- **细分与静止姿势烘焙**：`Build` 会沿 Y 轴为蒙皮 `capsule` 和 `cylinder` 插入 `subdivisions` 个额外环（为 0 时默认 16，上限 `sceneformat.MaxSkinSubdivisions` = 256），使柱体能够平滑弯曲；`box` 也可通过显式 `subdivisions > 0` 沿 Y 轴细分。对象上的 `subdivide` 与 `deform` 会在蒙皮之前应用。对 glTF `model`，`Build` 会将模型绘制的所有图元（活动 glTF 场景中的全部网格，或仅选中的 `modelMesh` / `modelNode` 子树）合并到对象自身节点上的单个 `Drawable` 中，把每个 glTF 节点的层级变换烘焙进世界空间顶点位置、单位法线与切线（对负行列式镜像变换自动翻转绕序），同时完整保留每个图元的 `Material`、贴图与 `COLOR_0` `VertexColors`。蒙皮对象自身的静止世界变换会在 `Build` 时烘焙到世界空间（与 glTF 蒙皮语义一致），因此之后移动蒙皮对象自身节点不会移动顶点，只有移动关节才会带动网格变形。
- **权重模型**：列表中的每个关节定义一条从其静止世界位置到列表中下一个作为其后代的关节的骨骼线段，没有后代关节时退化为点骨骼。对每个顶点，`Build` 通过 `scenemodel.EnvelopeWeights(positions, segA, segB, radius)` 计算到每条骨骼线段的距离：当 `radius` 为有限正数时（YAML 中为 `0` 会在调用 `EnvelopeWeights` 前按静止包围盒取 `max(0.15*对角线, 0.6*中位轴长)`），使用平滑三次 Hermite 衰减 `(1-t)^2*(1+2t)`；当 `radius <= 0`、非有限，或所有骨骼都在 `radius` 外或边界下溢时，回退到距离平方反比 `1/(d^2+eps)`，保留权重最大的 4 个关节（权重相同时按关节索引升序决胜），并用 `render3d.NormalizeSkinWeights` 归一化。离线工具（例如自定义蒙皮 GLB 构建工具）可直接调用 `scenemodel.EnvelopeWeights` 以获得与场景包络蒙皮完全一致的变形权重。每个关节的逆绑定矩阵为其静止世界矩阵的逆矩阵。构建出的蒙皮与 glTF 蒙皮共享 `Part.Skin`（`*PartSkin`）和 `Drawable.Skin`（`WorldSpace: true` 的 `*Skin`），同时记录在 `Built.Skins` 中（包含 `Object`、`Node`、`Drawable`、`Joints`、`InverseBind`、`Radius` 与 `PartSkinnedMesh(i)`）。
- **变形、阴影、雾体积与包围盒**：`Renderer` 在 `Prepare` / `PrepareScene` 中复用与 glTF 蒙皮相同的 CPU 蒙皮路径，在关节变化时计算 `joint.WorldMatrix * inverseBind`（静止姿势直接返回精确单位矩阵以保证与未蒙皮像素完全一致），通过 `render3d.SkinVertex` 变形并写入蒙皮部件独享的 GPU 顶点缓冲区（当存在 `Part.VertexColors` 时同步更新 48 字节 `GPUColoredMesh` 以及供阴影/SSR 使用的 32 字节 `GPUMesh`）。由于变形后的网格以单位模型矩阵走渲染器标准光照、阴影与雾体积管线，直接设置关节旋转或通过 `cutscene.NewTimelinePlayer` + `Seek`（如 `ik` 与 `animation` 轨道）设置的姿势会在同一帧生效，投射与弯曲形状一致的方向光/聚光/点光阴影，在局部雾体积内正常绘制，并让视锥/遮挡剔除、阴影范围与 `scene3d` 拾取包围盒（`Node.WorldBounds` 与 `*scene3d.MeshCollider`）同步跟随姿势。与渲染器在屏幕外不摆姿势的 glTF 蒙皮不同，这类蒙皮无论相机朝向哪里都每帧摆姿势，因此游戏逻辑的射线检测始终跟随姿势。未创建渲染器时可调用 `Built.UpdateSkinBounds()` 刷新拾取包围盒；`Built.AppendDrawItems` 通过 `render3d.SkinnedBounds` 返回保守的姿势包围盒，`Built.WorldBounds` 返回与渲染器剔除所用相同的精确姿势包围盒。
- **限制**：单个 `skin` 块支持 1 到 128 个（`sceneformat.MaxSkinJoints` / `render3d.MaxSkinJoints`）不重复关节 ID，每顶点最多 4 个影响关节；不能与 `gridMap`、`terrain` 组合，不能挂在 CSG 组合器的 CSG 子节点上，也不能用于已定义 glTF 蒙皮的 `model` / `modelMesh` / `modelNode`（会返回指向 `skin` 的 `*sceneformat.FieldError`）；关节不能是蒙皮对象自身或其后代，且每个关节的静止变换矩阵必须可逆。

### 自定义着色器材质

当材质文件的 `shader` 字段指定了项目相对路径的 `.wgsl` 或 `.kage` 文件时，`Build` 会填充 `Material.Shader`（`*CustomShader`），包含着色器源码、语言（`render3d.ShaderWGSL` 或 `render3d.ShaderKage`）以及类型化参数值（`CustomShader.Params`）；其剔除与深度状态和内置材质一样取自材质的 `cull`、`doubleSided` 与 `depth` 字段。`Build` 通过 `ShaderResolver`（`Assets` 已实现）读取着色器，通过与内置材质贴图相同的纹理路径加载 `params.texture` 图片（`Assets` 把 OpenEXR 文件解码为 `render3d.FloatImage`，`Texture.Precision` 把 `params.texturePrecision` 带到上传），并在返回前调用 `render3d.CompileCheckDesc` 做编译检查。缺失着色器或贴图、WGSL 编译错误，或 Kage `var` 声明与参数不匹配时，`Build` 会直接失败并返回指向对象 `material` 字段的 `*sceneformat.FieldError`，同时包装底层的 `fs.ErrNotExist` 或 `*render3d.CustomMaterialError`（包含源码行号 `Line` 与列号 `Column`），绝不会静默回退到 PBR 路径。

参数描述列表（`CustomShader.ShaderParamDescs()`）按固定顺序生成：

1. `params.vec4`（`ParamVec4`），按名称排序
2. `params.color`（`ParamColor`），按名称排序
3. `params.vec2`（`ParamVec2`），按名称排序
4. `params.float`（`ParamFloat`），按名称排序
5. `params.vec3`（`ParamVec3`），按名称排序
6. `params.texture`（`ParamTexture`），按名称排序（在 `@group(1)` 中紧跟 `@binding(0)` uniform 缓冲区之后，依次分配连续的纹理/采样器绑定对）

对于未自行声明 `@group(1)` 绑定的 `.wgsl` 着色器，`render3d` 会自动在前面生成 `MaterialParams` 与纹理/采样器声明；若 `.wgsl` 源码显式声明了 `@group(1)`，则会被识别为手动绑定（`CustomShader.ManualBindings = true`），源码中的声明顺序应与上述参数顺序一致。

`Renderer` 通过 `render3d.NewCustomMaterial`（经过渲染器的 `PipelineCache`）为每个不同的着色器材质编译管线，将渲染器的相机布局作为 `@group(0)`（`CameraLayout`）、逐绘制布局作为 `@group(2)`（`DrawLayout`，即 `render3d.PBRDrawGroup`）传入，因此 Kage `Surface` 着色器会收到世界空间的 `worldPos` 与 `normal`，WGSL 着色器也可以在 `@group(2) @binding(0)` 声明 `PBRDrawUniform`。渲染状态将 `doubleSided` / `cull` 映射到 `Cull`，将 `opacity < 1` 或 `alpha.mode: blend` 映射到透明混合（`gpu.BlendAlpha()` 且关闭深度写入），将 `blend: lighter`、`multiply` 或 `screen` 映射到对应混合模式的状态（`gpu.BlendAdditive()`、`gpu.BlendMultiply()` 或滤色，且关闭深度写入），将 `depth.write` / `depth.test` 映射到深度状态，并匹配渲染器的颜色格式（包括 `LinearOutput`）、深度格式与 `SampleCount`。WGSL 材质文件的 `vertexInputs`（`uv1`、`color0`、`joints0`、`weights0`、`custom:_NAME`）从 `@location(3)` 起向着色器提供各部件 glTF 的 `TEXCOORD_1`、`COLOR_0`、蒙皮关节与权重或自定义属性。使用自定义材质的部件通过阴影深度通道投射阴影，除非 WGSL 着色器带有名为 `vs_shadow` 的 `@vertex` 入口：此时各阴影贴图都用它绘制这些部件，`camera` 表示光源，因此顶点位移也会移动阴影。除非着色器调用了场景引入函数（见下文），场景光源、曝光与色调映射不会作用于自定义着色器的输出：着色器返回的颜色会原样写入渲染目标。例外是设置了 `environment.glow` 的场景：它的受光照部件绘制到渲染器的线性 HDR 目标中，因此在 `ShadingLit` 下自定义着色器的输出会像其他受光照部件一样经过泛光、曝光与色调映射。`ShadingUnlit` 用各自的着色器把自定义部件绘制到调用方的目标（当它与受光照目标不同时，例如泛光场景，会为它编译一个变体），`ShadingDepth`、`ShadingNormal` 与 `ShadingObjectID` 则像内置部件一样绘制它们，写入深度、法线或 `ObjectIDColor`，而不是着色器的颜色。屏幕空间反射不作用于自定义部件。

`.wgsl` 着色器在片元阶段调用场景引入函数，即可用场景光照自身。`scene_light_pbr(world_pos, n, base_rgb, metallic, roughness, frag_coord, visibility)` 返回内置 PBR 材质在相同输入下的颜色，包括场景光源及其阴影、环境光与天空光、探针光照、SSAO 与雾，其中 `frag_coord` 是片元的 `@builtin(position)`，`visibility` 是其 `PBRDrawUniform` 字段；`scene_lighting` 参数相同但不加雾，雾由 `scene_fog(rgb, world_pos)` 添加，因此可以在两者之间加入自发光。使用自有光照模型（如卡通色阶）的着色器可以取得场景的主光，即第一个方向光，有投影的优先：`scene_main_light_dir(visibility)` 是指向它的单位方向，`scene_main_light_color(visibility)` 是其颜色乘以强度，`scene_main_light_visibility(world_pos, n)` 是从阴影中的 0 到 1 的可见度；`scene_ambient(n, frag_coord)` 是带 SSAO、不含高光的环境光、天空光与探针光照，这些值都由着色器自行乘以基础色。没有这样的光源、光源的层不包含该部件，或在 `ShadingUnlit` 下，方向与颜色为零，且 `ShadingUnlit` 下环境光为白色。`scene_output(rgb)` 按当前目标的需要写出线性颜色：`ShadingLit` 下做曝光与色调映射，再做 sRGB 编码，但 sRGB 格式的目标在写入时自行编码，不再编码；在 `LinearOutput` 或 `environment.glow` 下保持线性且不做映射，由其后处理通道映射；`ShadingUnlit` 下只做 sRGB 编码，同样不对自行编码的目标编码，此时 `scene_lighting` 与 `scene_fog` 原样返回颜色。`scene_output_linear()` 告诉自行编码的着色器目标是否需要线性颜色，`scene_srgb_to_linear` 用于解码 `params.color`，它以 sRGB 分量传入着色器：

```wgsl
let base = scene_srgb_to_linear(material.tint.rgb);
let rgb = scene_light_pbr(in.world_pos, n, base, material.metallic, material.roughness, in.clip, pbr_draw.visibility);
return scene_output(rgb);
```

`scenemodel` 只在调用了这些函数之一的 WGSL 源码中声明这段引入代码（裁剪到着色器用到的函数），并为它在 `@group(3)` 绑定内置受光照部件所用的场景绑定组。这样的着色器只能在片元阶段读取场景，使用 `render3d` 的相机块，因此不能自行声明 group 0 或 group 3，也不能复用引入代码声明的名称：`render3d` 的光源、分簇光源、雾、阴影、探针与色调映射声明，以及以 `scene_` 开头的名称，`Build` 的编译检查会拒绝冲突。引入代码计入 NSGo 的 256 KiB WGSL 管线源码上限，至少给着色器留下 64 KiB。它的 `scene_decals` 与 `scene_decals_draw` 从同一组读取贴花。Kage 着色器没有对应功能。

`params.texture` 的值是图片路径，或 `{path, colorSpace}` 映射：`colorSpace: srgb` 会把图片解码到线性光再采样，与内置基础色贴图相同；不设置或设为 `linear` 时着色器采样存储的原值，适用于遮罩等数据。

`.wgsl` 着色器在自身光照之前调用 `scene_decals_draw`，传入世界位置、世界法线、线性基础色及其 `PBRDrawUniform` 的 `visibility` 字段，再用返回的颜色和法线计算光照，即可接受场景的受光贴花；`scene_decals(world_pos, n, fade_n, rgb, layer, owner)` 另取一个几何法线用于角度淡出。此后贴花随着色器自身的光照而明暗、落入阴影，覆盖层不再在这些部件上绘制它们：

```wgsl
let sd = scene_decals_draw(in.world_pos, n, base_rgb, pbr_draw.visibility);
let rgb = sd.rgb * max(dot(sd.n, light_dir), 0.0);
```

`.kage` 着色器改为调用内置函数 `sceneDecals(worldPos, normal, baseRGB)`，它自行传入本次绘制的 `visibility`，返回同样的 `rgb` 与 `n`：

```go
sd := sceneDecals(worldPos, n, baseRGB)
rgb := sd.rgb * max(dot(sd.n, lightDir), 0.0)
```

`scenemodel` 只在调用了其中之一或 `sceneDecals` 的源码中声明这两个函数及其 `SceneDecalSurface` 返回类型，并因此保留 `SceneDecal`、`SceneDecalSurface`、`SceneDecalEnvUniform`、`scene_env` 以及以 `scene_decal` 开头的名称。在有受光贴花的渲染器上，它们从 `@group(3)` 读取贴花，因此这样的着色器不能自己声明 group 3；在 `ShadingUnlit` 下、没有受光贴花的渲染器上以及 `Build` 的编译检查中，它们原样返回颜色和法线。不调用它们的着色器，以及自行定义了 `sceneDecals` 函数的 Kage 着色器，与以前编译结果相同，通过覆盖层接受贴花。

引用同一着色器材质文件的两个对象共用同一个 `MaterialID` 和同一个 `render3d.CustomMaterial`；设置了 `localMaterial: true` 或参数不同的对象会获得各自的 `CustomMaterial` 实例。自定义管线、绑定组、uniform 缓冲区与纹理绑定和其他材质一样采用引用计数生命周期，通过 `Renderer.Remove` 移除最后一个使用该着色器材质的句柄时会立即释放它们。

自定义着色器材质还能读取 `frame` uniform（`render3d.FrameWGSL`）：`frame.time` 是 `Built.SeekTime` 最近设置的场景时间（`RenderImage` 用 `RenderImageOptions.Time`），因此读取它的着色器会随游戏每帧推进场景时间而动起来，同一时间绘制出同一幅图像；`frame.delta` 是该时间相对渲染器上一帧的变化量，`frame.frame` 是渲染器的帧计数。设置了 `shaderParams` 的对象通过共享材质的一个 `render3d.CustomMaterialInstance` 绘制，它在材质取值之上持有对象自己的取值，和色调一样在每次 `Prepare` 时从对象读取。

### 场景贴花

对象的 `decal` 记录会成为 `Built.Decals` 中的 `scenemodel.Decal`：`Build` 通过 `ImageResolver` 解析 `decal.texture` 与 `decal.normal`（找不到图像时返回指明 `decal.texture` 或 `decal.normal` 的字段错误），并构建一个 `scene3d.Decal`，其投影盒为按对象缩放的 `decal.size`（分量为零时视为 1），以对象为中心，沿其局部 `-Z` 投射。`near` 与 `far` 从投影盒前表面起算，裁剪其深度（`far: 0` 保留完整深度，`near` 使深度不剩任何部分时报错）；`layers` 成为 `LayerMask`，0 表示所有图层。`angleFade: [start, end]` 以度为单位设置相对投影轴的淡出角度（省略时为 60 到 85），因此跨在转角上的投影盒画在它朝向的面上，超过 `end` 的面保持原样；`opacity`（0 到 1）缩放贴花，`tint`（CSS 颜色）与贴图颜色相乘、其 alpha 与不透明度相乘，`region: [u, v, width, height]` 将投影盒映射到贴图及法线贴图中的一个格子，让多个贴花共用一张图集。所有路径都只采样区域内的纹素，游戏代码可在运行时通过 `Value` 修改这四项。

在 `ShadingLit` 下，贴花是其所落表面的一部分：受光部件、卡通、地形、透射与烘焙光照贴图着色器，以及调用 `scene_decals` 的自定义着色器（[自定义着色器材质](#自定义着色器材质)），逐像素投射每个贴花，在光照之前把它的颜色当作接收者的基础色、把它的 `normal` 法线贴图当作接收者的法线，与 Godot 4 的分簇贴花做法相同。因此贴花与接收者一样受光照、阴影和雾影响：没有光时为黑色，在阳光下与基础色为贴花颜色的同一接收者一致，在使用光照贴图的接收者上接受烘焙光照，因而在烘焙阴影中变暗。贴花保留接收者的粗糙度、金属度与自发光。法线贴图采用 glTF 约定（+X 沿投影盒局部 +X，+Y 沿其局部 +Y），按贴花的 alpha（纹理 alpha 乘以不透明度、角度淡出与深度淡出）弯折法线；它影响直接光与基于图像的光照，不产生阴影。接收者在以下条件下接受贴花：位于投影盒内，图层匹配贴花的 `LayerMask`，不属于声明该贴花的对象（包括它的网格与毛发），且几何法线在角度淡出范围内朝向投射方向；地形与光照一样按图层 1 计算，因此地形同样接受贴花，蒙皮部件以及通过 `Add` 添加的 `Built` 的部件也一样。只绘制基础 `Built` 的贴花，着色器中最多 `MaxLitDecals`（64）个，场景超出时 `assetcheck` 会给出警告，计数包括场景实例化与继承的场景中的贴花，以及其覆盖项改为受光或可见的贴花；`Built` 中没有受光贴花的渲染器所编译的着色器和绘制结果与没有贴花时完全相同。

设置 `unlit: true` 的贴花以覆盖层方式按纹理颜色绘制在受光接收者之上，忽略光照与阴影，适用于自发光痕迹或低端目标；只含不受光贴花的场景保留与没有贴花的场景相同的着色器。覆盖层还会绘制 `ShadingUnlit` 下的所有贴花、第 64 个之后的贴花，以及不受光材质部件和不调用 `scene_decals` 的自定义着色器部件上的贴花，它们的着色器不投射贴花。覆盖层在 `DrawOpaque` 末尾绘制，因此所有绘制不透明几何体的路径（`Draw`、带或不带 GPU 计时器或帧捕获的 `RecordScene`、雾体积、`CaptureFrame`）都会绘制它，并使用渲染器的颜色格式、采样数与 `LinearOutput`。`PrepareScene` 与 `Prepare` 把覆盖层的贴花投射到节点可见且启用、图层同时匹配贴花的 `LayerMask` 与 `SetLayerMask`、且世界包围盒与投影盒重叠的部件上，并且只在贴花、接收者的变换、图层、可见性或着色器、图层掩码或着色模式变化时重新投射。受光着色下，覆盖层用 `scene3d.GPUDecalRenderer` 的凹凸估算为贴花的 `normal` 法线贴图着色；`ShadingUnlit` 下忽略该贴图。每个贴花都跟随其节点的世界变换，游戏代码可通过 `Value.Opacity` 或 `Value.Albedo` 让它淡出。

### 布料模拟（`cloth3d`）

对象可以声明内置的 `cloth3d` 组件（与物理组件一同注册在 `sceneformat.PhysicsComponentRegistry` 中），在对象的局部 XZ 平面上居中构建三角化的 XPBD 布料网格（[`physics3d.SoftWorld`](physics3d.md#绳索布料与软体xpbd)），朝向与 `mesh: plane` 一致，第 0 行在 `-Z` 边、第 0 列在 `-X` 边。`cloth3d` 不能与 `mesh`、`model`、`gridMap`、`terrain` 或 `csg` 同时出现在同一对象上；表面材质取自对象的 `material`（未设置时使用默认基础材质），且始终双面绘制（除非 `castShadow` 显式覆写，否则阴影也按双面投射）。对象的变换在构建时摆放网格，之后保持固定。

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `width`、`height` | `1.0` | 沿局部 X 与 Z 的布料尺寸，单位为米（`> 0`）。 |
| `cols`、`rows` | `8` | 沿 X 与 Z 的四边形细分数（`1..128`；生成 `(cols+1) × (rows+1)` 个粒子）。 |
| `mass` | `1.0` | 布料总质量，单位千克（`> 0`）。 |
| `particleRadius` | `0.04` | 粒子碰撞半径，单位米（`> 0`）。 |
| `selfContact` | `false` | 分离同一块布料上不相邻的粒子。让粒子直径接近网格间距可以减少空隙。 |
| `sweptSelfContact` | `false` | 检测子步内的粒子运动路径。可单独启用，计算成本高于只检查子步终点。 |
| `contactGroup` | `""` | 同一非空组名的布料共享求解器，启用粒子路径和网格碰撞检测。模拟频率、子步数和迭代次数分别取组内最大值。风力、阻力、升力、湍流、阻尼、固定点、质量、摩擦和碰撞掩码按布料独立设置。跳转或重置任一成员会同步更新全组。 |
| `meshSelfContact` | `false` | 开启粒子路径检测和连续的顶点与面、边与边碰撞检测。密集折叠时可增加子步数。 |
| `stretchCompliance` | `0.0` | 结构与剪切距离约束的柔度（`>= 0`）。 |
| `bendCompliance` | `0.01` | 二面角弯曲约束的柔度，单位为每条折边 `1 / (N·m)`（`>= 0`，与 `physics3d.ClothConfig.BendCompliance` 一致；较小值表现为硬纸板，柔软织物可使用 `50`–`500` 或设置 `disableBending: true`）。 |
| `disableBending` | `false` | 为 `true` 时省略二面角弯曲约束。 |
| `pins` | `[]` | 固定角点（`topLeft`、`topRight`、`bottomLeft`、`bottomRight`）或整条边（`top`、`bottom`、`left`、`right`）。 |
| `mesh` | `""` | 代替网格平面进行模拟的绘制节点，该节点只绘制一个三角形图元：对象 ID 或 `<objectID>/<glTF 节点名>`。设置后不接受取值不同于默认值的 `width`、`height`、`cols`、`rows` 与 `pins`。 |
| `maxDistanceAttribute`、`maxDistanceScale` | `""`、`1.0` | 仅用于网格布料：给出每个顶点与其蒙皮位置最大距离的顶点属性（`COLOR_0.r` 到 `.a`，或带可选 `.x` 到 `.w` 分量的下划线属性，如 `_MAX_DISTANCE`），乘以该系数得到米数。`0` 让顶点保持蒙皮位置；留空则所有顶点自由。 |
| `backstopAttribute`、`backstopScale` | `""`、`1.0` | 仅用于网格布料：给出顶点可沿蒙皮法线反方向退到蒙皮位置之后多远的顶点属性，乘以该系数得到米数；留空则不启用背挡。 |
| `friction` | `0.4` | 与静态碰撞体之间的库仑摩擦系数（`>= 0`）。 |
| `layer`、`mask` | `""`、`[]` | `game.yaml` `physics.layers` 中的具名碰撞层与掩码（通过 `BuildOptions.PhysicsLayers` 解析）。 |
| `substeps`、`iterations` | `8`、`6` | 每步 XPBD 子步数与每子步约束迭代次数（`>= 1`）。 |
| `wind` | `[0, 0, 0]` | 世界空间风 `[x, y, z]`：默认是恒定加速度（m/s²）；`drag` 或 `lift` 为正时是空气速度（m/s）。 |
| `drag`、`lift` | `0`、`0` | 空气动力系数（`>= 0`）。任一为正时，每个三角形按风相对自身的速度受力，阻力沿法线、升力垂直于气流，因此正对风的布料比侧对风的受力更大。只有稳定的风时旗帜会顺风展开并静止，加上 `turbulence` 才会持续飘动。 |
| `turbulence`、`turbulenceFrequency`、`seed` | `0`、`1`、`0` | 叠加到 `wind` 上的每轴最大阵风（与 `wind` 同单位，`>= 0`）、典型频率（Hz，`> 0`）和阵风图案的种子（`>= 0`）。阵风随模拟时间变化，跳转后会精确重放。 |
| `damping` | `0.02` | 该布料的线性速度阻尼，单位每秒（`>= 0`）；数值越大，厚重织物越快静止。 |
| `rate` | `60` | 固定模拟步进频率，单位 Hz（`> 0`）。 |

`Build` / `BuildWith` 会将每块布料记录在 `Built.Cloths[objectID]` 以及按深度优先文档顺序排列的 `Built.ClothList` 中（不含 `cloth3d` 的场景中两者均为 `nil`，零额外分配与开销）。每块未分组布料或每个接触组拥有独立的 `physics3d.SoftWorld`，其 `World` 包含场景中所有静态非触发器 `collider3d`（未挂 `body3d` 或 `body3d.kind: static` 的对象）在其构建时变换处的碰撞形状，以及 `Built.CSGColliders`（通过 `Built.AddCSGCollidersToWorld` 加入，它会把碰撞体放在其节点的当前姿态，因此调用方在移动 CSG 对象之后自行创建的 `physics3d.SoftWorld` 会在其新位置上垂落）；不包含动态与运动学刚体。

**网格布料**：设置 `mesh` 后，布料接管所指节点的 drawable，该节点必须只绘制一个来自 glTF 蒙皮网格或刚性网格的图元（不接受通过 `skin` 做包络蒙皮的对象）。静止位置相同的顶点共用一个粒子，因此 UV 与法线接缝不会撕开；每条边生成一个距离约束，每条由两个三角形共享的边生成一个弯曲约束。设置任一属性后，每个粒子在其蒙皮位置获得一个 `physics3d.AnchorConstraint`，由蒙皮关节摆放，刚性网格则由其节点摆放；焊接在一起的顶点取最小值。最大距离为 `0` 的顶点固定在锚点上，其余顶点保持在最大距离之内并位于背挡平面外侧。该部件保留其材质（`cloth3d` 对象指定了 `material` 时改用该材质）、UV 与顶点色（作为约束数据读取的 `COLOR_0` 除外）；它双面绘制，不再使用法线贴图、变形目标与 LOD，并写在其节点的当前空间中，因此节点移动时布料随之移动。`cloth3d` 对象本身不绘制任何内容。

**确定性时间 API**：调用 `(*Cloth).SimulateTo(t time.Duration)` 或 `(*Built).SimulateTo(t)` 将布料确定性地模拟到任意时刻 `t`。求解器从初始静止态以固定步长 `1/rate` 推进到 `floor(t × rate)` 步：请求早于当前步数的时刻时会自动重置回静止态并从第 0 步重新模拟，请求相同步数时为空操作，单调递增的调用则直接复用当前状态。最终粒子位置和渲染像素只取决于场景本身和 `t`，与调用历史无关。带锚点的网格布料还取决于传给它的姿态：每次推进步数的调用读取一次蒙皮的当前姿态，并在本次推进的各步中把锚点从上一次推进调用时的姿态线性移动过去；重置会把粒子放到当前姿态上。

**变形网格上传**：每块布料独占一份不共享的 `render3d.Mesh`，顶点位置取自粒子、平滑顶点法线在每次姿态变化时按面面积加权重算、UV 覆盖 `0..1`。`SimulateTo` 推进布料修订号后，`Renderer.Prepare` / `PrepareScene` 会通过 `render3d.GPUMesh.UpdateVertices` 原地重写该布料的 GPU 顶点缓冲区（不销毁也不重建 drawable），并刷新包围盒以供视锥剔除与阴影贴图拟合使用。

### HDR 后处理目标与调色

着色器内的色调映射只应用环境的算子和曝光。要同时应用 `environment.adjustments`（`brightness`、`contrast`、`saturation`、`lut`、`lutStrength`），请通过 `PostTarget` 渲染：`NewPostTarget(cx, dev, built, PostTargetOptions{Width, Height, SampleCount, TargetFormat, DepthFormat})` 创建带深度纹理的线性 `render3d.HDRTarget`（`gpu.FormatRGBA16Float`，不支持时回退到 `RGBA8Unorm`）、面向 `TargetFormat` 的 `render3d.ToneMapPass`，并把 `Environment.LUTImage` 上传为 LUT 条带。以 `LinearOutput: true` 和目标的格式创建渲染器，把场景录制到 `RenderPassDesc(clear)` 中，再在绘制到屏幕的通道里调用 `Resolve(pass)`；它应用 `Environment.ToneMap`（算子、曝光以及全部调整，含 LUT）：

```go
post, err := scenemodel.NewPostTarget(cx, dev, built, scenemodel.PostTargetOptions{Width: w, Height: h})
r, err := scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
	ColorFormat:  post.ColorFormat(),
	DepthFormat:  post.DepthFormat(),
	LinearOutput: true,
})
// 每帧
r.PrepareScene(cam)
r.RecordScene(frame, post.RenderPassDesc(r.ClearColor(core.RGB(0x000000))))
pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
post.Resolve(pass)
pass.End()
```

在 `LinearOutput` 下，`ClearColor` 返回 `sky: color` 的线性颜色，`DrawSky` 再以完整浮点精度重绘它，因此背景和几何体经过同一套调色。场景通道会保存深度，后续通道可以采样 `DepthTexture()`（`SampleCount` 大于 1 时为多重采样纹理）。`RenderPassDesc` 和 `Resolve` 在稳态下不分配内存，`Resize` 随视图尺寸调整。没有调整时，对每种算子、天空和雾效，结果与着色器内色调映射的差异每通道不超过 2/255。编辑器视口和直接使用的 `Renderer` 保留着色器内色调映射。

`Environment.RequiresToneMapPass()` 报告构建后的环境是否带有只有这条路径才会应用的调整、LUT、泛光或自动曝光；渲染循环可以用它决定只在场景需要时才通过 `PostTarget` 绘制。它返回 true 时（即场景设置了 `environment.adjustments`、`environment.glow` 或启用的 `environment.autoExposure` 时）`RenderImage` 走这条路径，设置 `RenderImageOptions.HDR` 时总是走；遇到无光照着色或 HDR 目标无法匹配的 MSAA 采样数时，它返回错误，而不是输出未调色的画面。`environment.glow`、`environment.autoExposure`、`environment.ssao`、`environment.ssr` 与相机的景深也已接入（见下文），`environment.lens` 则解析到 `Environment.Lens`，通过 `Environment.LensChain(frame)` 返回 `*postfx.Chain` 与 uniform，供调用方经 `postfx.View`、`postfx.Over`/`postfx.OverScreen` 或 `Chain.Reference` 应用（[scene3d](scene3d.md#场景环境镜头效果)）。

### 泛光与辉光

`Build` 会把 `environment.glow` 解析到 `Environment.Bloom`（`render3d.BloomConfig`）与 `Environment.HasBloom`。省略的 `intensity`、`threshold` 与 `softKnee`（`sceneformat.GlowDoc` 上的可选 `*float32` 指针）采用 `render3d.DefaultBloomConfig` 的默认值（`0.6`、`0.8`、`0.5`），显式写出的 `0` 会原样保留（显式 `intensity: 0` 时 `HasBloom` 为 false）。省略的 `radius`（`0`）保留 `DefaultBloomConfig().Radius`（`1.5`），正整数转换为 `float32`，`halfRes` 直接映射到 `HalfRes`，`BlurPasses` 保持默认值（`2`）。当 `preset.AllowBloom()` 为 false（`quality.Low` 默认关闭，`Medium` 与 `High` 默认开启，也可通过 `quality.Preset.Bloom` 覆盖）时，`Environment.ForQuality(preset)` 会关闭 `HasBloom`。

当 `Built.Environment.HasBloom` 为真且 `RendererOptions.LinearOutput` 为 false 时，`NewRenderer` 会编译线性 HDR 场景和天空管线，并分配内部 `PostTarget`（`render3d.HDRTarget`、带第二张 HDR 纹理的 `render3d.BloomPass` 与 `render3d.ToneMapPass`）。`RecordScene` 将天空、不透明几何体、透明几何体与局部雾体积绘制到 HDR 目标（按线性 `SkyColor` 清屏），在解析后的 HDR 颜色上运行 `BloomPass`，最后用 `Environment.ToneMap` 做一次色调映射写入调用方的颜色附件（多重采样时写入其 `ResolveTarget`）。使用 `RecordScene` 的调用方无需改动 API；视口尺寸变化时可调用 `Renderer.Resize(width, height)`，`Renderer.Close()` 会释放 HDR、泛光与色调映射资源。自行驱动 `PostTarget` 的调用方在 `ResolveTexture(pass, src)` 之前调用 `PostTarget.ApplyBloom(enc, src)`。`RenderImage` 会在其 HDR 路径上、可选 SSR 与景深之后且色调映射之前运行泛光（也在 `environment.screenEffects` 与 `environment.lens` 之前）；辅助着色模式（`ShadingDepth`、`ShadingNormal`、`ShadingObjectID`）和 `ShadingUnlit` 会跳过泛光与色调映射。未设置 `glow` 的场景保持原有单通道着色器内路径不变。

材质文件的 `emissive` 颜色是 sRGB，在线性光下每通道最大为 1.0，因此普通 `emissive` 表面仅在 `threshold <= 1` 时产生泛光。高于 1.0 的 HDR 自发光来自 `emissiveStrength > 1`、`emissiveMap.strength > 1` 或 glTF `KHR_materials_emissive_strength`，从而可以用较高的 `threshold`（例如 `1.5`）只让 HDR 发光体泛光而不影响 LDR 表面。

### 自动曝光

`Build` 会把 `environment.autoExposure` 解析到 `Environment.AutoExposure`（`render3d.AutoExposure`：`MinEV`、`MaxEV`、`Speed`、`Scale`）与 `Environment.HasAutoExposure`；当 `preset.AllowAutoExposure()` 为 false（`quality.Low` 默认如此）时，`Environment.ForQuality(preset)` 会将其关闭。启用后 `RequiresToneMapPass` 返回 true，`NewPostTarget` 随之创建 `render3d.AutoExposurePass`。它测量进入色调映射的线性 HDR 颜色（SSR、景深与泛光之后）的对数平均亮度，求出把它带到中灰乘以 `scale` 的目标曝光并限制在 `[minEV, maxEV]` 内，`Resolve` / `ResolveTexture` 在色调映射和调色之前把环境曝光乘以自适应后的值。

自行驱动 `PostTarget` 的调用方在 `ApplyBloom` 之后、显示通道之前，对要解析的颜色录制以下两个调用之一：

- `PostTarget.ApplyAutoExposure(enc, src, dt)` 让自适应曝光在 `dt` 秒内向该帧的目标移动剩余距离的 `1 - exp(-dt * speed)`，与 `render3d.AutoExposure.AdaptEV` 的计算一致。首次调用直接跳到目标。
- `PostTarget.ConvergeAutoExposure(enc, src)` 是收敛的单帧模式：丢弃历史，把曝光设为该帧完全适应后的目标，因此单帧就能得到稳定的结果。之后的 `ApplyAutoExposure` 从这里继续适应。

`HasAutoExposure` 为 false 时两者都不做任何事。`PostTarget.AutoExposure()` 返回该通道，可用 `ReadStateAsync` 读取自适应后的 EV，或在镜头切换时用 `ResetToEV` 设定起点。

`RenderImage` 与 `ImageRenderer` 的每一帧都使用收敛模式，因此一帧的像素不取决于之前渲染过哪些帧。`Region` 渲染沿用整帧的曝光，为此每帧额外渲染一次整帧来测光，因此分块拼接与未启用自动曝光时一样无缝。`LinearOutput` 为 false 的 `Renderer` 会像处理 `glow` 一样，通过内部 `PostTarget` 渲染启用自动曝光的场景：帧循环每帧用经过的时间调用一次 `Renderer.AdvanceAutoExposure(dt)`，未推进时间的 `RecordScene` 则直接收敛。`RenderLinear` 返回应用曝光之前的颜色。未设置 `autoExposure` 或设置了 `enabled: false` 的场景，渲染结果与之前完全相同。

### 屏幕空间环境光遮蔽（SSAO）

`environment.ssao` 在版本 4 场景中启用基于深度的屏幕空间环境光遮蔽，仅压暗角落与缝隙处的环境光及探针/天空 IBL，不遮蔽直接光源：

```yaml
environment:
  ambientIntensity: 1
  ssao:
    radius: 0.5
    intensity: 1.5
    samples: 12
```

- `radius`：世界空间采样半球半径（有限且非负；`0` 或省略时取 `render3d.DefaultSSAOConfig().Radius`，即 `0.6`）。
- `intensity`：遮蔽压暗强度，范围 `[0, 4]`（有限值；`0` 或省略时取 `render3d.DefaultSSAOConfig().Intensity`，即 `1.2`）。
- `samples`：每像素半球采样数（`0` 或省略时取 `render3d.DefaultSSAOConfig().SampleCount`，即 `12`；非零值必须位于 `[4, 16]`）。

`Build` 从 `render3d.DefaultSSAOConfig()` 出发，用非零的 `radius`、`intensity` 与 `samples` 覆盖默认值，并解析为 `Environment.SSAO` 与 `Environment.HasSSAO`。当 `preset.Effects` 为 false（例如 `quality.DefaultPreset(quality.Low)`）时，`Environment.ForQuality(preset)` 会关闭 `HasSSAO`，在 `Medium` 与 `High` 档位下保持开启。渲染时，`Renderer` 会按 `render3d.SSAOConfigFromCamera` 语义填入当前相机的投影矩阵与裁剪面，使透视相机与正交相机都能与深度缓冲保持一致。

`RenderImage` 在直接路径（无论是否开启 SSR）和 HDR 路径上都会自动调用 `Renderer.RecordDepthPrepass`（并与泛光、SSR、景深、镜头效果及屏幕后处理组合运行）。自行驱动渲染循环的调用方（例如编辑器视口）可在 `PrepareScene` / `RecordShadows` 之后、开始主渲染通道之前显式调用 `r.RecordDepthPrepass(enc)` 以启用 SSAO：

```go
r.SetViewport(float32(w), float32(h))
r.PrepareScene(cam)
r.RecordShadows(enc)
if err := r.RecordDepthPrepass(enc); err != nil {
	return err
}
// 开始主渲染通道并调用 DrawSky / Draw
```

`RecordDepthPrepass` 将不透明几何体以纯深度方式绘制到渲染器持有的单采样 `gpu.FormatDepth32Float` 纹理（尺寸由 `SetViewport` 决定），并在网格、地形、毛发与植被上遵循 alpha 遮罩裁剪、alpha-hash 抖动、可见性溶解、面剔除、镜像绕序与深度写入状态，运行 `render3d.SSAOPass.ComputeAO`，再将模糊后的 AO 纹理绑定到主渲染通道。当场景未设置 `environment.ssao`、已关闭、处于 `ShadingUnlit` 或辅助 AOV 模式（`ShadingDepth`、`ShadingNormal`、`ShadingObjectID`），或调用方在该帧未调用 `RecordDepthPrepass` 时，渲染器会绑定 1×1 白色回退 AO 纹理，使渲染结果与未开启 SSAO 时逐字节一致。预通道的绘制会计入该帧 `RenderStats` 的总数以及 `DepthPrepassDraws`、`DepthPrepassTriangles` 与 `DepthPrepassVertices`，由 `Plan().Stats` 与 `ImageRenderer.LastStats` 报告；`PrepareScene` 返回的统计不含预通道。

### 路径追踪的相机光学

透视相机可以带有只有路径追踪器才绘制的光学设置，通过 `lightbake` 的 `CameraRenderOptions.ApplySceneCamera` 或 `game render -renderer pathtrace` 使用：

```yaml
camera:
  dof: {fStop: 1.4, focusDistance: 3, blades: 6, bladeRotation: 15}
  panorama: {kind: fisheye-equisolid, focalLength: 10.5, sensorSize: 36, fieldOfView: 180}
  motionBlur: {shutter: 0.5, position: center}
```

- `dof.blades`（至少为 3）把散景变成多边形，并按 `bladeRotation` 的角度逆时针旋转。光栅化器的散景仍为圆形。
- `panorama.kind` 可取 `equirectangular`（`longitudeMin`/`longitudeMax`、`latitudeMin`/`latitudeMax`）、`fisheye-equidistant`（`fieldOfView`）、`fisheye-equisolid`（`fieldOfView`、`focalLength`、`sensorSize`）、`fisheye-polynomial`（`fieldOfView`、`sensorSize`，以及含 `k0` 到 `k4` 的 `polynomial`，与 Blender 的系数符号相反）、`mirror-ball` 或 `cylindrical`（经度范围，以及 `heightMin`/`heightMax`）。角度以度为单位，只有 `polynomial` 给出的角度是弧度；该类型不使用的字段会被拒绝。等距柱状和镜面球相机没有镜头，因此 `dof` 对它们不起作用。`RenderImage`、`ImageRenderer.RenderSceneCamera` 和 3D 子视口遇到全景相机会返回错误；把它的 `SceneCamera` 交给 `Renderer` 时绘制的是透视视图。
- `motionBlur.shutter` 是快门打开的时长，以帧为单位，因此 0.5 就是 180 度快门；`position` 指定快门在该帧打开（`start`）、以该帧为中心（`center`，默认）还是在该帧关闭（`end`）；`steps`（2 到 129，默认 3）是其间摆放场景的次数。光栅化器忽略它。

### 景深

`Camera.DepthOfField(cam, pixelScale)` 把相机的 `dof` 解析为针对 `cam` 的 `render3d.DepthOfFieldConfig`。`cam` 是用 `SceneCamera` 从该相机构建的 `*scene3d.Camera`，它的投影提供裁剪面以及深度是否为正交。省略的 `focusDistance` 与 `focusRange` 取 5 和 2。`maxBlur` 是以输出像素计的半径，渲染目标为输出分辨率的 `pixelScale` 倍时乘以 `pixelScale`（0 或更小的值按 1 处理）。相机没有 `dof`，或 `maxBlur` 与 `fStop` 都未设置时返回 false。`Built.ActiveDepthOfField(aspect, pixelScale)` 对当前活动相机做同样的解析。

`fStop` 与 Blender 的光圈值一样，用薄透镜取代 `focusRange` 和 `maxBlur`：它根据焦距（`focalLength`；用 `fov` 编写的相机取 24 mm 高画幅对应的焦距）并以米为场景单位，设置 `LensBlur`，即无穷远处物体的模糊半径占画面高度的比例。因此光圈值减半时模糊加倍，渲染尺寸更大时模糊的像素数按比例增加，无需 `pixelScale`。对焦距离不超过焦距的 `fStop` 相机没有景深。`focusObject` 用所指对象沿视线方向的深度（至少为近裁剪面）取代 `focusDistance`，每次调用时从已构建的节点读取，因此摆好姿势或带动画的主体在各帧之间保持清晰。

`RenderImage` 会应用所选相机（`CameraID` 指定的相机或活动相机）的景深，直接路径和 HDR 路径都会应用，因此调色后的场景同样保留模糊。景深通道采样单采样深度，所以启用景深时 `RenderImage` 拒绝大于 1 的 MSAA 采样数。没有 `dof` 的场景渲染结果与以前完全相同。

自行录制场景通道的调用方（例如编辑器视口）以单采样把场景渲染到一张可采样的颜色纹理和一张由通道存储的 `gpu.FormatDepth32Float` 深度纹理（`RendererOptions.DepthFormat` 设为同一格式），然后用解析出的配置调用 `render3d.DepthOfFieldPass.Apply(dev, enc, color, depth, dst)`，或在 `render3d.PostStack3D` 上用 `EnableDoF` 启用它。使用 `PostTarget` 时，以 `DepthFormat: gpu.FormatDepth32Float` 创建它，从 `HDRTarget().ColorTexture()` 和 `DepthTexture()` 把景深应用到一张尺寸相同、格式为 `ColorFormat()` 的纹理，再用 `ResolveTexture(pass, texture)` 代替 `Resolve` 对这张纹理做色调映射：

```go
dof, ok := built.ActiveDepthOfField(float32(w)/float32(h), 1)
// post was created with PostTargetOptions{..., DepthFormat: gpu.FormatDepth32Float}; blurred is a w x h render target in post.ColorFormat(); dofPass is a render3d.DepthOfFieldPass with ColorFormat and OutputFormat set to post.ColorFormat().
r.RecordScene(frame, post.RenderPassDesc(r.ClearColor(core.RGB(0x000000))))
src := post.HDRTarget().ColorTexture()
if ok {
	dofPass.SetConfig(dof)
	dofPass.Apply(dev, frame, src, post.DepthTexture(), blurred.Color)
	src = blurred.Color
}
pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
post.ResolveTexture(pass, src)
pass.End()
```

`RenderImageOptions.Region` 只渲染 `Width x Height` 画面中的一个矩形，单位是该画面的像素。`RenderImage` 按完整画面的宽高比构建相机，把 `Projection.Region` 设为该矩形除以画面尺寸，并按区域尺寸分配软件渲染目标，因此只光栅化区域内的像素；返回图像的边界是 `image.Rect(0, 0, Region.Dx(), Region.Dy())`。边界是整像素，所以每个采样点的位置都与完整画面一致，LOD 级别和阴影也按完整画面选择，因此无论是否开启 MSAA，区域与完整渲染中同一矩形的差异每通道不超过 1，分块渲染拼接后没有接缝。零值矩形渲染完整画面；其他矩形必须非空且位于画面之内，否则 `RenderImage` 返回错误，不进行渲染。

`RenderImageOptions.TransparentBackground` 把画面清为透明黑色而不是天空色，并且不绘制天空，相当于 Blender 的 Film > Transparent：没有几何体覆盖的像素 alpha 为 0，不透明几何体 alpha 为 1、颜色与不透明渲染相同，部分覆盖的像素颜色按 `image.RGBA` 的定义预乘 alpha。直接路径和 HDR 路径都会把 alpha 保留到色调映射、景深、FXAA 与 `environment.screenEffects` 之后；泛光仍可能给 alpha 为 0 的像素加上辉光。它对所有 `Shading` 生效，深度、法线与对象 ID 通道也不再使用固定背景。

`RenderImage` 与 `ImageRenderer` 会应用场景的 `environment.antialiasing`，`RenderImageOptions.Antialiasing` 不为 nil 时覆盖它。`fxaa` 在色调映射后、屏幕效果前用 `render3d.DefaultFXAAOptions()` 对画面运行 `render3d.ApplyFXAA`，因此结果等于对 `none` 渲染结果运行 `ApplyFXAA`；深度、法线与对象 ID 通道跳过它，FXAA 不改变 alpha，设置 `Region` 时它在区域边缘钳制采样，所以区域最外圈的像素可能与完整渲染不同。`msaa2x` 与 `msaa4x` 在 `RenderImageOptions.MSAA` 为 0 时以每像素 4 个采样渲染，场景需要单采样目标时（`environment.ssr`、雾体积、烟雾域或带景深的相机）则以 1 个采样渲染；显式设置的 `MSAA` 优先。没有 `antialiasing` 或设为 `none` 的场景渲染结果与以前完全相同。

`ImageRenderer.LastStats()` 返回上一帧 `Renderer.PrepareScene` 给出的 `render3d.RenderStats`：被剔除与可见的项目、绘制调用、三角形和顶点数。`ImageRenderer.RenderLinear(cam)` 与 `RenderSceneCameraLinear()` 绘制与 `Render`、`RenderSceneCamera` 相同的一帧，返回 HDR 路径线性颜色的 `*LinearImage`：在 SSR、景深与泛光之后、色调映射、颜色调整、LUT、FXAA 与屏幕效果之前读回，精度与 HDR 目标相同（软件设备上为 16 位半精度浮点）。对没有 LUT、FXAA 和屏幕效果的场景，把像素用 `Built.Environment.ToneMap` 传给 `render3d.ApplyToneMap`，得到的结果与 RGBA8 画面相差不超过 1/255。直接路径把显示颜色绘制到 8 位目标中，没有线性帧，这些方法在该路径上返回错误；设置 `RenderImageOptions.HDR` 即走 HDR 路径。

`Environment.SSAO` 与 `HasSSAO` 解析 `environment.ssao`：写出 `ssao` 块即开启 SSAO，以 `render3d.DefaultSSAOConfig` 为起点，`radius`、`intensity`、`samples` 非零时覆盖默认值（0 或省略的字段保留默认值；要关闭 SSAO 请省略整个块）。关闭特效的质量预设会禁用它。渲染器深度预通道集成仍是后续工作。

### 阴影设置

`RendererOptions.ShadowResolution` 设定方向光阴影贴图与 2x2 聚光阴影图集中每个瓦片的宽高（单位为纹素，0 表示 `scenemodel.DefaultShadowResolution`，即 512），`RendererOptions.PointShadowResolution` 设定点光阴影贴图六个面中每个面的宽高（0 表示 `scenemodel.DefaultPointShadowResolution`，即 256）。非零值必须是 `[render3d.MinShadowResolution, render3d.MaxShadowResolution]`（16 到 8192）内的 2 的幂，否则 `NewRenderer` 返回错误。`RenderStats.TextureBytes` 按贴图的实际尺寸计入（包括 2x2 聚光阴影图集的全部 4 个瓦片）。

每帧的阴影贴图按文档顺序跟随最多 `render3d.MaxShadowedSpotLights`（4）盏可见且启用的投射阴影聚光灯与面光源，它们共用聚光阴影图集（`Built.ShadowedSpotLights` 列出其中的聚光灯），以及第一盏可见且启用的投射阴影方向光与第一盏点光源（`Built.ShadowLights`），并分别读取每盏选中光源自己的 `shadow` 设置。超出上限的投射阴影光源仍正常照亮场景但不投射阴影；`Built.ShadowDiagnostics()` 会返回列出超限对象 ID 的结构化诊断，`Renderer.ShadowInfo()` 会报告各类光源的活跃瓦片数 `TileCount` 与丢弃数 `Dropped`，`assetcheck` 也会在场景中投射阴影的聚光灯与面光源合计超过 `render3d.MaxShadowedSpotLights` 时发出警告。值为零或省略时保留渲染器默认值：

| 字段 | 方向光 | 聚光 | 点光 |
| --- | --- | --- | --- |
| `bias` | 深度偏移（默认 `render3d.DefaultShadowDepthBias`） | 深度偏移 | 深度偏移 |
| `normalBias` | 法线偏移（默认 `render3d.DefaultShadowNormalBias`） | 法线偏移 | 法线偏移 |
| `opacity` | 阴影强度，取值 `[0, 1]`（默认 1） | 阴影强度，取值 `[0, 1]`（默认 1） | 阴影强度，取值 `[0, 1]`（默认 1） |
| `maxDistance` | 把贴图适配到距相机 `maxDistance` 以内的可见场景，而不是整个可见场景，或让最后一级级联止于此处；更远处不产生阴影 | 不读取 | 不读取 |
| `cascades` | 把贴图沿相机视野拆成 1 到 4 级级联（见下文） | 不读取 | 不读取 |
| `softness` | 3x3 PCF 采样点之间的间距（单位为纹素），用于加宽半影（默认 1，见下文） | 同左，单位为聚光瓦片纹素 | 同左，单位为立方体面纹素 |

点光和聚光会根据活动相机距离应用 `light.fade`。`begin` 与 `length` 使用 smoothstep 淡出，`length` 为零时在 `begin` 处关闭，`shadow` 控制局部阴影淡出且不会超过光源淡出程度。

未设置 `maxDistance` 时，方向光贴图覆盖所有可见绘制对象的包围盒，因此一个大物体（例如 100 米的地面）会让每个阴影纹素都很大。把 `maxDistance` 设为阴影需要覆盖的距离后，贴图的纹素集中在以相机为中心、该距离为半径的立方体内；当场景填满该立方体时，纹素尺寸约为 `2 * sqrt(3) * maxDistance / ShadowResolution`。

`cascades` 用 `render3d.CascadedShadowMap` 取代单张方向光贴图：每级级联是同一张深度图集中边长为 `ShadowResolution` 的一个瓦片（一级为 1x1，两级为 2x1，三或四级为 2x2），适配到相机视野从近平面到 `maxDistance`（`maxDistance` 为 0 时到相机远平面）之间的一段，划分、混合与纹素对齐沿用 `render3d.DefaultCSMConfig`，因此最近的一段纹素最细，相机转动时阴影边缘也不会游移。每级级联的深度范围会朝光源方向延伸，足以容纳所有可见的投射体。渲染器在 `NewRenderer` 创建时从文档顺序中第一盏投射阴影的方向光读取 `cascades`，因为图集布局在那时就已确定；`bias`、`normalBias`、`opacity` 与 `maxDistance` 仍逐帧跟随当前投射阴影的那盏光。启用级联时，`ShadowInfo().Directional` 的 `TileCount` 为级联数，`Resolution` 为单级级联的尺寸，`AtlasWidth` 与 `AtlasHeight` 为图集的尺寸，`Extent` 与 `TexelSize` 取自最近的一级，`Cascades` 给出每级级联的视深范围与纹素大小；`RenderStats.TextureBytes` 计入整张图集。体积雾光束只采样单张贴图，因此光源启用级联时光束不带阴影。未设置 `normalBias` 时，级联光源的法线偏移至少为最近一级级联的 1.5 个纹素，因为级联的深度通道没有斜率缩放偏移。

`softness` 让每张阴影贴图 3x3 PCF 滤波的九个采样点彼此相隔 `softness` 个纹素，而不是 1 个（级联使用 `render3d.CSMConfig.PCFSpacing`），因此阴影边缘会在贴图上约 `2 * softness + 1` 个纹素内过渡：同样的值在较粗的贴图或较远的级联上会得到更宽的半影。小于 1 的值会让边缘更锐利。大于 1 时，光源的深度偏移与法线偏移都会乘以 `softness`，单张方向光贴图的法线偏移还会按多出的间距增大，以免更宽的采样点让表面给自己投下阴影。超过约 2 时，九个采样点可能显出阶梯。

`scenemodel.DirectionalShadowRegion(bounds, eye, maxDistance)` 无需设备、也无需 `Prepare`，就能返回这个区域和投射体填充距离；渲染器自己调用的也是这个函数，因此无头工具可以根据已构建的场景、相机位置和投射阴影的方向光的 `shadow.maxDistance`，报告方向光贴图的宽度与纹素大小，即一帧之后 `ShadowInfo` 报告的值：

```go
bounds, _ := built.WorldBounds()
dir, _, _ := built.ShadowLights()
region, padding, ok := scenemodel.DirectionalShadowRegion(bounds, cam.Pos, maxDistance)
if ok && dir != nil {
	cfg := render3d.DefaultDirectionalShadowConfig()
	cfg.Resolution = scenemodel.DefaultShadowResolution // RendererOptions.ShadowResolution when set
	cfg.CasterPadding = padding
	if extent, err := cfg.FitExtent(dir.Direction, region); err == nil {
		fmt.Printf("shadow texel %.3f m\n", extent/float32(cfg.Resolution))
	}
}
```

### 动态 GPU 植被

地形实例化植被（`Terrain.Foliage`）将每个可见 `world3d.FoliageInstance` 的 `Fade` 与确定性相位 `Phase` 打包写入 `render3d.InstanceBuffer` 的自定义属性，在远距淡出区间内通过 4x4 Bayer 屏幕门抖动平滑溶解，避免在 `MaxDistance` 处突然跳变。`Renderer.SetFoliageWind(FoliageWind)` 驱动模拟时钟以及可选的全局风场与阵风参数（默认使用 `*.foliage.yaml` / `*.terrain.yaml` 中逐层配置的 `wind`，设置 `Override: true` 时可全局覆盖），按顶点高度权重平滑摇曳并保持根部固定在 `y = 0`。`Renderer.SetFoliageInteractors([]FoliageInteractor)` 可提供最多 `MaxFoliageInteractors`（8）个世界空间球体或胶囊体交互体（启用 `Capsule: true` 并指定 `EndPosition`），结合每层的 `interactiveBend`（`radius`、`stiffness`、`strength`）将附近植被径向推开并轻微下压。`RecordShadows` 会以一致的顶点风动与弯曲形变、alpha 裁剪、alpha-hash 与 Bayer 淡出丢弃，将实例化植被提交至方向光、级联阴影（CSM）、聚光灯与点光源阴影通道（除非图层设置 `castShadows: false` 或使用 `AlphaBlend`），`RecordDepthPrepass` 也会应用相同的形变与淡出丢弃。

### 聚光灯与点光源投影纹理（Cookie）

`Build` 使用与材质纹理相同的 `ImageResolver` / `KTX2Resolver` / `Assets` 加载路径解析每个聚光灯与点光源的 `light.projector`，并将解码后的 `*Texture` 存入 `Light.Projector`（引用同一路径的多个光源共享同一对象）。点光源的 `light.projector` 接受单图立方体贴图布局（`6x1` / `1x6` 条带、`4x3` / `3x4` 十字展开）以及 ANSI/IESNA LM-63 `.ies` 光度文件（通过 `BytesResolver` 读取并烘焙为 `6x1` sRGB 立方体贴图条带）。若文件缺失、无法解码、不是合法立方体贴图布局（或在聚光灯上使用 `.ies`），`Build` 返回带有图层、对象名与 `light.projector` 字段路径（`sceneformat.FieldError` 路径 `layers.<l>.objects.<o>.light.projector`）的错误。

`Renderer` 在 `NewRenderer` 中将每张不同的 `Light.Projector` 以 sRGB 一次性上传，并将聚光灯投影（`MaxCookieSlots = 8` 个 2D 瓦片）与点光源立方体投影（`MaxPointCookieSlots = 8` 条六面水平条带）打包进 `ClusteredLightSystem` 共享的投影纹理图集，后续重复调用 `PrepareScene` / `Draw` 时直接复用已上传的 GPU 纹理与缓存图集瓦片，不会重复上传。聚光灯从光源节点旋转后的局部 `+Y` 轴填充 `Up`（`Direction` 来自局部 `-Z`），点光源实时同步节点的世界旋转（`Rotation`），因此旋转光源节点会平滑旋转 2D 或立方体投影纹理。投射阴影的光源（`LightRig` 中同时叠加阴影可见性与投影纹理）以及无阴影集群光源（包括存储缓冲与无计算回退 / `nsgotest.NoGPUCompute` 配置）都会在标准 PBR、材质特性、光照贴图、卡通着色与透射着色器中按光源独立采样各自的投影纹理；未设置 `projector` 的光源乘以 1。若某一帧可见聚光灯使用的不同投影图像超过 8 张，或可见点光源使用的不同立方体投影超过 8 张，`PrepareScene` 会返回包装 `render3d.ErrInvalidLight` 的错误。可通过 `RendererOptions.CookieTileSize`（0 默认为 `render3d.DefaultCookieTileSize`，即 256）或 `scenemodel.CookieTileSizeForQuality(preset)`（`quality.Low` 为 128、`quality.Medium` 为 256、`quality.High` 为 512）设定图集瓦片尺寸；光照贴图管线的光源缓冲使用同一尺寸。没有投影光源的场景忽略该选项，图集只保留 1×1 占位纹理。

### 运行时动态添加与移除 3D 对象

`Renderer.Add(b *Built) (Handle, error)` 将运行时构建的对象或预制体（来自 `BuildObject`、`BuildPrefab` 或 `Build`）注册到正在运行的渲染器中，`Renderer.Remove(h Handle)` 将其移除：

```go
// 在运行中的世界里生成一个投射物预制体：
projNode := scene3d.NewNode("bolt_1")
projNode.Local.Pos = muzzlePos
_ = world.Root().AddChild(projNode)
projBuilt, err := scenemodel.BuildPrefab("prefabs/projectile.scene.yaml", projNode, assets)
if err != nil {
	return err
}
handle, err := r.Add(projBuilt)
if err != nil {
	world.Root().RemoveChild(projNode)
	return err
}

// 命中或过期后移除：
r.Remove(handle)
world.Root().RemoveChild(projNode)
```

- **共享 GPU 资源与引用计数**：`Renderer` 跨初始 `Built` 与所有动态 `Add` 的 `Handle` 对网格、纹理、采样器和材质绑定组去重，键与 `Build` 分配 `MeshID`、`MaterialID` 所用的基本形体、模型路径、材质与纹理键一致。再生成一个已常驻模型的实例不会重复上传网格或纹理；调用 `Remove` 会立即释放该实例的每部件 uniform 缓冲与绑定组，并在最后一个使用者离开时释放共享网格、纹理、采样器与材质绑定组。
- **配合 `render3d.Uploader` 非阻塞上传**：设置 `RendererOptions.Uploader` 可将新出现的网格和纹理按每帧字节预算分帧流式上传，避免生成大型预制体时卡顿。`Add` 会立即返回，待 `Uploader.Step()` 完成全部必需上传后 `Handle.Ready()` 变为 `true`（未配置上传器或所需资源已常驻时立刻为 `true`）。`Handle.Err()` 返回异步上传错误；在完成前调用 `Remove` 会取消不再被其他句柄等待的在途上传。
- **打开大型场景不冻结界面**：`NewRenderer` 默认在返回之前上传整个初始场景。设置 `RendererOptions.SceneUploader` 后，它把网格和纹理排进该上传器并立即返回。天空、光照和雾立刻绘制，物体从 `Renderer.SceneReady()` 返回 `true` 的那一帧开始绘制，因此在此之前请保留加载画面，并每帧调用 `Uploader.Step()`。上传失败时 `SceneReady` 会返回错误。请设置 `UploaderOptions.MaxDecodedBytes`，例如 `BytesPerFrame` 的四倍，否则工作协程会抢在上传之前解码整个场景。`SceneUploader` 与 `Uploader` 相互独立：只设置前者时，`Add` 仍然同步上传。带地形的场景仍然同步上传。
- **烘焙光照贴图与 KTX2 纹理**：部件带有烘焙光照贴图的动态 `Built` 与初始场景使用同一套 PBR 光照贴图管线绘制；光照贴图网格、材质与纹理归该句柄所有，`Remove` 时一并关闭。KTX2 纹理（`Texture.KTX2`）即使设置了 `RendererOptions.Uploader` 也通过 `render3d.LoadKTX2` 同步上传，因为上传器只流式处理已解码的图像。
- **句柄安全与实时统计**：对零值、已移除、来自其他渲染器或渲染器已关闭后的 `Handle` 调用 `Remove` 均安全且幂等。`Renderer.DrawableCount()` 与 `RenderStats`（`TotalItems`、`BufferBytes`、`TextureBytes`）实时反映存活绘制对象与常驻 GPU 内存，且在没有增删对象的稳态帧中零分配。

### 数据层

场景的[数据层](scene.md#将大型场景划分为流式网格单元与数据层)在 3D 中与 `sceneformat.Build` 的行为一致。`Build` 不构建 `unloaded` 层的对象及其子对象；`loaded` 层的对象会构建，但节点被禁用，因此不绘制、不照明、不参与拾取，`BuildPhysics` 也不为它们创建刚体。编辑器专用层（`editorOnly: true`）始终不构建。`BuildOptions{IgnoreDataLayers: true}` 会无视数据层构建所有对象，编辑器视口即如此。

```go
if err := built.SetDataLayer("destroyed", sceneformat.DataLayerActive); err != nil {
	return err
}
```

`Built.SetDataLayer(name, state)` 在父节点下构建该层现在允许的对象及其碰撞体，并移除被卸载的对象及其子对象，`Built` 的各列表保持文档顺序；`Built.DataLayerState(name)` 读取层的状态。加载失败时不做任何改变，并返回与 `Build` 相同的 `ObjectError`。运行中的 `Renderer` 从下一帧起绘制新加载的对象，但不包括其贴花、反射探针、地形与烟雾域。`Physics` 保留构建时的刚体：切换后请重新构建。

### 面光源

版本 4 对象的 `light` 设置 `kind: area` 时，定义一个位于对象局部 XY 平面、以对象原点为中心、沿局部 `-Z` 方向单面发光的光源：

- **`size: [width, height]`**：必填、有限且为正，分别表示沿局部 X 的宽度和沿局部 Y 的高度（世界单位），运行时会乘以对象世界缩放 X、Y 的绝对值。`directional`、`point` 与 `spot` 光源禁止设置该字段。
- **`shape`**：`rect`（默认）或 `disk`，即内切于 `size` 的椭圆，宽高相等时为圆盘，例如圆形筒灯或舷窗。烘焙与 `lightbake.RenderCamera` 按精确的椭圆采样；光栅化器按面积和宽高比相同的矩形着色，因此功率与覆盖范围一致，但高光仍是方形。其他种类的光源禁止设置该字段。
- **强度约定**：`intensity` 采用与 `point` 光源相同的总光量约定并均匀分布在整个形状上（`radiance = intensity / area`），因此小面积面光源在远处沿法线观察时与同 `intensity` 的点光源乘以发射面余弦一致。`color`、`temperature`、`range` 和 `lightMask` 的行为与点光源相同。
- **路由与当前限制**：`Built.SceneLights()` 与 `Renderer` 将面光源统一送入集群 `[]render3d.ClusterLight` 切片（不会进入 `LightRig`），在存储缓冲集群路径与 16 光源 uniform 回退路径上均可着色。面光源拒绝 `innerCone` 和 `projector`。
- **阴影**：`shadows: true` 把光源的阴影渲染到聚光阴影图集的一个瓦片中，与投射阴影的聚光灯共用同样的 4 个瓦片，并用百分比渐近软阴影（PCSS）过滤，因此半影随 `size` 以及遮挡体到受光面的距离变宽，并与 `lightbake.RenderCamera` 的路径追踪结果一致。瓦片沿光源法线方向覆盖两倍 `outerCone` 的视场（默认 60°，最大略小于 90°），该锥体之外的受光面照常受光而没有阴影；未开启阴影的面光源拒绝 `outerCone`。背向矩形中心但朝向其边缘的表面，以及宽度远小于光源的细长遮挡体，会比路径追踪结果更暗或出现条带。`bake: static` 会像其他静态光源一样把面光源烘焙进光照贴图并移出实时光照，`lightbake.RenderCamera` 也会路径追踪面光源；两者都带柔和阴影（[路径追踪摄像机渲染](render3d.md#路径追踪摄像机渲染)）。
- **入口（portal）**：`portal: true` 使光源不论 `intensity` 为何都不发光，只标记天空光朝光源正面方向进入的开口，例如窗户或天窗。光栅化器和 `BakeScene` 忽略它；启用 `EnvironmentSampling` 的 `lightbake.RenderCamera` 用它降低由室外照亮的房间的噪点（[路径追踪摄像机渲染](render3d.md#路径追踪摄像机渲染)）。其他种类的光源以及 `tube`、`sphere` 形状禁止设置该字段。

### 各目标平台光源上限

`Renderer.PrepareScene` 将方向光与首个投射阴影的点光和聚光保留在 `render3d.LightRig` uniform 块中，其余所有可见点光、聚光和面光源均通过 `render3d.ClusteredLightSystem` 着色：

| 目标平台 / GPU 配置 | 方向光 | 阴影局部光（0 号槽位） | 其余局部光（点光 + 聚光 + 面光） | 超限行为 |
| --- | --- | --- | --- | --- |
| Metal（macOS / iOS）、WebGPU、Vulkan、Direct3D 11、无头软件渲染器 | 4 | 1 个点光 + 1 个聚光 | 每帧最多 512 个可见局部光（每集群单元 64 个） | 视锥体集群裁剪；超过 512 的部分按序截断 |
| WebGL 2、OpenGL ES 3.0、Linux GtkGLArea、`nsgotest.NoGPUCompute` | 4 | 1 个点光 + 1 个聚光 | 每帧最多 16 个优先可见局部光 | 视锥体裁剪后按光功率、作用半径与相机距离排序选取 |
| 直接调用 `Built.LightRig()` / `Built.LightRigNear(pos)`（非集群 uniform 灯光组） | 4 | 1 个点光 + 1 个聚光 | 共 16 个点光 + 8 个聚光（含 0 号槽位；面光源需使用 `SceneLights()`） | 保留 0 号阴影光源，其余按距相机由近到远选取 |

## 导出为 GLB

`pkg/scenemodel` 通过 `ExportGLB` 将已构建场景导出为确定性的二进制 glTF 2.0（`.glb`）资源，带内嵌 PBR 纹理、glTF 蒙皮、相机与采样 `LINEAR` 动画（例如时间轴过场动画），支持可选扁平化与未导出项报告。对象的 `tint`、`modulate` 与 `selfModulate` 会乘入其材质的基础色，每种颜色写一份材质，与渲染器绘制的一致。已弃用的 `EncodeGLB` 包装它以保留场景层级中的每个节点。

### 蒙皮、贴图与动画资源（`ExportGLB`）

`scenemodel.ExportGLB(built, w, opts)` 将已构建的场景按各 `scene3d.Node` 当前的实时变换写入 `w`，生成确定性的二进制 glTF 2.0（`.glb`）资源；因此在 `cutscene.TimelinePlayer.Seek` 之后导出会写入定格后的姿势，而不是文件里编写的初始变换：

```go
var buf bytes.Buffer
var report scenemodel.ExportReport
if err := scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{Report: &report}); err != nil {
	return err
}
```

- **节点与层级**：按文档顺序为每个可见且启用的绘制节点（以及承载其变换或蒙皮所需的祖先节点与关节节点）写出当前的局部 `translation`、`rotation` 与 `scale`。默认跳过隐藏或禁用的节点（包括隐藏图层），与 `Built.AppendDrawItems` 一致（被已导出蒙皮对象引用的关节节点仍会保留以保证蒙皮有效）；设置 `ExportOptions.IncludeHidden` 可一并导出隐藏的绘制对象，设置 `ExportOptions.NodeVisibility` 则把隐藏节点写为带 `KHR_node_visibility` `visible: false` 的节点，`Build` 读回时仍为隐藏。网格以 `Drawable.MeshName` 命名（`Build` 从源 glTF 网格取得），为空时用其节点名。`ExportOptions.NodeExtras` 把每个节点的 `scenemodel.ExtrasAttachmentKey` 附加数据写为其 `extras`，`ExportOptions.ResourceExtras` 把 `Material.Extras`、`Drawable.MeshExtras`（写在 LOD 0 网格上）、`Camera.Extras`、`Light.Extras` 与 `Skin.Extras` 写为对应材质、网格、相机、灯光与蒙皮的 `extras`，并在其上设置 `depthLayer` 与 `targetNames`；每个 `GLBAnimation.Extras` 成为其动画的 `extras`，并在其上设置 `nsgo_events`。`ExportOptions.Scenes` 为每个 `GLBScene` 写出一个 glTF 场景，带其名称、`extras` 以及为其 `Nodes` 导出的根节点，`ExportOptions.DefaultScene` 指定默认场景；这些场景共用同一组网格、材质与访问器，被多个场景列出的节点只写一次，导出所需但不在任何场景节点之下的节点（例如别处的蒙皮关节或相机）是每个场景的根节点；包含蒙皮节点的场景必须同时包含其关节，因此关节位于只有其他场景列出的节点之下时会返回错误。值为 JSON null 的 extras 不写出 `extras`。设置 `ExportOptions.Flatten` 可将每个绘制节点与关节节点的世界矩阵烘焙到单层根节点列表中（若节点存在无法表示为 glTF TRS 的切变，则返回包装 `scene3d.ErrNotDecomposable` 的错误）。
- **几何体、蒙皮与实例化**：基本体（`mesh`）、CSG 结果、glTF 模型（包含带实时关节姿势的蒙皮模型及变形目标）、包络蒙皮场景对象（`ObjectDoc.Skin`）和网格地图实例都会导出为三角形网格，包含 `POSITION`、`NORMAL`、`TEXCOORD_0`、索引，以及存在时的 `TEXCOORD_1`（网格的第二套 UV，例如光照贴图展开；网格同时有第一套 UV 时写出，否则记录为 `texcoord_1`）、`TEXCOORD_2` 及以上（`render3d.Mesh.ExtraUVs`，例如顶点动画纹理读取的部件索引与枢轴；`Build` 从 glTF 模型读取它们，每一套只在所有更低编号的 UV 套都写出时才写出，否则记录为 `extra_uv_set`）、`TANGENT`、`COLOR_0`、`COLOR_1` 及以上（`render3d.Mesh.ExtraColors`；`Build` 从 glTF 模型读取它们，每一套只在 `COLOR_0` 及所有更低编号的颜色套都写出时才写出，否则记录为 `extra_color_set`）、`JOINTS_0`（关节数不超过 256 时使用 `UNSIGNED_BYTE`，超过时使用 `UNSIGNED_SHORT`）与 `WEIGHTS_0`（默认 `FLOAT`；设置 `ExportOptions.WeightFormat` 改写为归一化的 `UNSIGNED_BYTE` 或 `UNSIGNED_SHORT`，每个顶点的整数之和恰为 255 或 65,535），并为 `render3d.Mesh.Custom` 中的每个应用自定义属性（名称以下划线开头，例如 `_DIRT`；`Build` 会从 glTF 模型中这类名称的属性读取它们）写出一个同名访问器，因此在代码中或由其他工具烘焙进网格的遮罩无需后处理即可写入文件。`render3d.Mesh.Faces` 中的多边形写为图元 extras `nsgo_faces`，即「角点数、连续具有该角点数的面数」的数对（六个四边形为 `[4,6]`），`Build` 会读回，其他查看器会忽略。可见且启用的点云（`Built.PointClouds`）在其节点上导出为 `ModePoints` 图元，包含 `POSITION`、可选 `COLOR_0`、来自 `Cloud.Sizes` 的逐点 `_RADIUS`（`SizeAttenuation` 为 true 时的世界空间半径）或 `_SIZE`（否则为尺寸乘数）、其余 `Custom` 属性及材质；可见且启用的线段图元（`Built.Lines`）导出为 `ModeLines`、`ModeLineStrip` 或 `ModeLineLoop` 图元，包含 `POSITION`、可选 `COLOR_0`、`indices`、`Custom` 属性（如 `_RADIUS`）及材质。设置了 `HasMaterialID` 的点云或线段（`Build` 会设置，在代码中构建时也可自行设置）与同一 `MaterialID` 的部件、点云和线段共用一个 glTF 材质，几何体与 ID 都相同的副本共用一个 glTF 网格；未设置的各自写出自己的材质。每个导出的蒙皮会写出一条 glTF `skins` 记录（包含 `joints`、`inverseBindMatrices` 及可选的公共 `skeleton` 根节点），并在对应网格节点上关联 `skin`。包络蒙皮对象的顶点已处于世界空间，因此它的网格节点不能再移动这些顶点：对象是导出根节点且没有导出的子节点、相机或动画通道时，它的节点直接携带网格与蒙皮，不写 `translation`、`rotation` 或 `scale`；否则它的节点保留自身变换、子节点、相机与动画通道，但不携带网格，网格与蒙皮放在一个名为 `<对象>_mesh`、没有变换的额外根节点上，紧跟在该对象所属的根节点之后列出。glTF 2.0 本来就忽略蒙皮网格节点的变换，这种布局让会应用该变换的查看器也能把网格放在正确位置，并通过 Khronos 校验器的 `NODE_SKINNED_MESH_NON_ROOT` 与 `NODE_SKINNED_MESH_LOCAL_TRANSFORMS` 检查。glTF 模型的蒙皮网格节点以源节点名写成没有变换的根节点，因此按该名称查找和重新导入仍能找到网格；它有导出的子节点或变形 `weights` 通道以外的动画通道时（`weights` 通道驱动它所携带的网格），这些子节点和通道保留在原层级位置上一个名为 `<节点>_transform`、只携带变换的节点上，按源节点名指定的动画通道也指向这个节点。设置 `ExportOptions.KeepSkinnedInPlace` 后，每个蒙皮网格节点都以自身名称和变换留在原层级位置，不拆出任何节点，因此复现其他工具（例如 Blender）节点树的转换器能保持节点名称和父子关系；glTF 2.0 对蒙皮的求值不变，但会应用该节点变换的查看器会把网格画在被移动的位置，校验器也会以警告报出上述检查项，节点上有动画通道时还会报出 `ANIMATION_CHANNEL_TARGET_NODE_SKIN`，且此选项不能与 `Flatten` 同时使用。带变形目标的绘制对象把各部件的 `Mesh`（包括 `Build` 之后的编辑）作为基础几何体写出，并把每个目标的 `POSITION` 与 `NORMAL` 增量，以及目标带有时的 `TANGENT`、`TEXCOORD_n` 与 `COLOR_n` 增量（连同它们所位移的基础属性），写为图元 `targets`，把当前的 `Drawable.MorphWeights` 写为 `mesh.weights`，把目标名称写为 Blender 与 three.js 读取的 `mesh.extras.targetNames`。只要稀疏形式比稠密形式占用的字节更少，增量访问器就写成 glTF 稀疏访问器：不带 `bufferView`，按索引列出移动的顶点（`UNSIGNED_SHORT`，顶点超过 65,535 时用 `UNSIGNED_INT`），移动的顶点不超过约 6/7 时（用 `UNSIGNED_INT` 时为 3/4）都是如此，因此每个目标只移动一小块区域的面部绑定、以及移动网格大部分但非全部顶点的目标，导出后依然很小；不移动任何顶点的目标两者都不带，是全零访问器；重新导入能精确还原每个增量。部件无法共用同一组目标、或几何体被光照贴图附属文件展开过的绘制对象按构建时的形状写出，并记录为 `morph_targets`。共用同一 `MeshID`（及蒙皮/顶点色属性）的部件共用二进制顶点与索引访问器；其他顶点属性或索引访问器若与已写出的访问器在分量类型、类型、数量、归一化、边界和字节上完全相同，也直接复用它，因此同一形状缩放、镜像或换色后的副本只存一份相同的索引、UV 和法线。部件、材质与变形权重完全相同的绘制对象共用一个 glTF 网格。默认仅导出 LOD 0；设置 `ExportOptions.LODs` 后，每个更粗糙的级别写成承载网格的节点的同级节点，名称为该节点名加 `_LOD<n>` 后缀（名称已以 `_LOD<m>` 结尾时，例如 `X_LOD0`，各级别从 `m` 往后编号，即 `X_LOD1`），变换与蒙皮相同（刚性级别没有蒙皮，此时其蒙皮的最精细级别像设置 `KeepSkinnedInPlace` 时一样保留层级位置和变换），该级别每个部件的变形目标数都与绘制对象一致时也写出变形目标，`Build` 会以默认阈值读回整条 LOD 链；不满足的级别按构建时的形状写出，并记录为 `lod_morph_targets`；由于不了解该约定的查看器会绘制所有级别，此选项默认关闭。把 `ExportOptions.LODFormat` 设为 `scenemodel.LODFormatMSFT` 时，各级别改写为 `MSFT_lod` 替代节点（#5166）：更粗糙的节点不属于任何场景，因此不支持该扩展的查看器只绘制最精细的级别；每个级别的 `MinScreenRatio` 写入最精细节点的 `extras.MSFT_screencoverage`，与 `NodeExtras` 写出的 extras 并存，因此 `Build` 也能读回阈值。两种形式都会保留级别的 glTF 节点自己的内容（`Drawable.LODNodes`），只在该级别绘制的对象（`Drawable.LODLevel`）写在它的节点下，使用 `Flatten` 时除外，此时不写出。`MSFT_lod` 没有与级别的 `MaxDistance` 对应的项。这两种省略都记录为 `lod`。
- **材质与纹理**：每个 `MaterialID` 输出一个 glTF 材质，以其 `Material.Name`（供代码构建的部件使用）命名，否则用材质文件路径，再否则用源 glTF 材质的名称，再否则为 `material_<MaterialID>`；名称已被先导出的材质占用时追加 `.001`、`.002` 等后缀，使按名称重映射材质的引擎和 DCC 工具看到的名称唯一；`(*Part).MaterialExportName` 返回部件追加后缀前的名称，使按材质名称选择部件的工具使用导出文件中显示的名称；`(*Part).SourceMaterialName`、`(*PartVariant).SourceMaterialName` 与 `(*PartLOD).SourceMaterialName` 只返回源 glTF 材质自身的名称（没有名称时为空，使用所属部件材质的 LOD 级别也为空），`(*Part).MaterialFile` 只返回材质文件路径，使导出到其他格式的工具能使用自己的回退名称。每个材质携带 `baseColorFactor`、`metallicFactor`、`roughnessFactor`、`emissiveFactor`（任一通道大于 1 时附带 `KHR_materials_emissive_strength`）、`alphaMode`、`alphaCutoff`（用于 `render3d.AlphaMask`）、`doubleSided`，无光照材质附带 `KHR_materials_unlit`，`Material.Transmission` 大于 0 或设置了 `TransmissionTexture` 时附带 `KHR_materials_transmission`（始终写出 `transmissionFactor`，以及 `transmissionTexture`），`Material.Clearcoat` 大于 0 或设置了任意清漆贴图时附带 `KHR_materials_clearcoat`（`clearcoatFactor`、`clearcoatRoughnessFactor`、`clearcoatTexture`、`clearcoatRoughnessTexture` 以及带 `scale` 的 `clearcoatNormalTexture`），`Material.Sheen` 有颜色时附带 `KHR_materials_sheen`（`sheenColorFactor`、`sheenRoughnessFactor` 及其贴图），`Material.Subsurface` 有 amount 时附带 `KHR_materials_diffuse_transmission`（`diffuseTransmissionFactor`、`diffuseTransmissionColorFactor` 及其贴图），实体次表面再附带 `KHR_materials_volume`（`thicknessFactor` 与 `attenuationDistance` 均为其 `Radius`，以及 `thicknessTexture`），有效 IOR 不等于 glTF 默认值 `1.5` 时附带 `KHR_materials_ior`，设置了 `Material.Specular.Enabled` 时附带 `KHR_materials_specular`，`Material.Anisotropy` 有强度或设置了 `AnisotropyTexture` 时附带 `KHR_materials_anisotropy`（负强度写为旋转四分之一圈的切线方向），设置了 `Material.Iridescence` 或其贴图时附带 `KHR_materials_iridescence`，`Material.Dispersion` 大于 0 时附带 `KHR_materials_dispersion`，`Material.DepthLayer` 不为 0 时写入 `extras.depthLayer`，因此对导出文件执行 `Build` 会读回相同的清漆层、光泽、次表面、IOR、镜面反射、各向异性、虹彩、色散与深度层。带有已解码 `Image` 的 `BaseColorTexture`、`MetallicRoughnessTexture`、`NormalTexture`（含 `scale`）、`OcclusionTexture`（含 `strength`）、`EmissiveTexture`、`TransmissionTexture`、清漆贴图以及光泽、次表面、厚度、镜面反射、各向异性与虹彩贴图会去重内嵌（共享的 ORM 贴图仅嵌入一次并由 `metallicRoughnessTexture` 与 `occlusionTexture` 共用），保留其采样器（过滤、多级渐远与寻址模式），并按 `Material.UVTransform`、`Material.UVRotation`、`Material.UVTexCoord` 或该贴图自己的 `Material.SlotUVs` 或 `Material.LobeUVs` 条目，把 UV 集写为 `texCoord`，把偏移、旋转与缩放写为 `KHR_texture_transform`：设置了 `Texture.KTX2` 时通过 `KHR_texture_basisu` 内嵌经校验的 KTX2 容器，未修改像素且带有 PNG、JPEG 或 WebP 的 `Texture.Encoded` 时原样写出源字节（WebP 通过 `EXT_texture_webp`），其余经过修改、程序生成或其他格式的纹理则无损编码为 PNG。没有 `MetallicRoughnessTexture` 的 `RoughnessTexture` 会合成为一张金属粗糙度 PNG：其红色通道作为粗糙度写入绿色通道，蓝色通道为 255，金属度完全由 `metallicFactor` 表示。
- **材质变体**：设置 `BuildOptions.MaterialVariants` 时（`game export` 与编辑器的导出都会设置），glTF 模型的 `KHR_materials_variants` 映射保存在 `Part.Variants`（`PartVariant`：变体在 `Built.Variants` 中的下标、其材质与 `MaterialID`）中，只被变体使用的材质也会构建（并解码其纹理）、计入 `Built.Materials`，但不参与绘制。该选项默认关闭，只绘制模型的游戏不必为这些材质付出代价。导出时每个部件的变体写为其图元的 `mappings`，其材质和纹理与其余材质一起去重，`Built.Variants` 写为根级 `variants` 列表，因此加载后再导出的模型保留其变体。部件网格的 UV 遵循其默认材质基础色纹理的 UV 套与 `KHR_texture_transform`，因此基础色纹理读取其他 UV 套或变换的变体会被略去，并记录为 `material_variant`。同名变体在多个模型间共用；替换模型全部材质的材质文件会丢弃变体。在代码中设置的变体以同样方式导出。
- **动画（`ExportOptions.Animations`）**：采样剪辑（例如 `cutscene.SampleGLTFAnimation` 的返回值）写为 glTF 动画，在导出的节点上写出 `translation`、`rotation`、`scale` 与 `weights` 通道；每条通道与指针轨道使用自己的 `Times`，没有时使用剪辑的 `Times`，时间相同的轨道共用一条时间输入，其 `Interpolation` 默认为 `LINEAR`，也可为 `STEP`，或每个关键帧依次带入切线、值与出切线的 `CUBICSPLINE`，因此保持不变的通道可以只有两个关键帧，与逐帧关键帧的通道并存；`weights` 通道（`GLBPathWeights`，每个关键帧一组目标权重）驱动其节点上的网格，目标节点没有导出变形目标时记录为 `animation_channel`。驱动蒙皮关节的剪辑可直接在导出的蒙皮上播放。被动画驱动的节点即使不绘制任何内容，也会连同其祖先节点一起导出；目标为隐藏或禁用节点（且不是蒙皮关节）的通道不会写出，并记录为 `animation_channel`。剪辑的 `CameraNode`（如 `cutscene_camera`）按名称只写出一次，作为带 glTF 相机的额外根节点；没有 `Node` 的通道依次按这些相机节点、`Built.Objects` 的 ID、已导出节点的名称解析其 `NodeName`。无效剪辑（缺少时间或时间未递增、采样数不匹配、未知插值方式或只有一个关键帧的 `CUBICSPLINE`、重复通道、未知名称）会返回错误。剪辑的 `Events`（`[]anim3d.ClipEvent`，例如脚步与命中帧，时间为距剪辑开始的秒数）按时间排序写入动画的 `extras.nsgo_events`，`anim3d.ClipFromGLTF` 与 `anim3d.LoadEventsFromGLTFExtras` 会从那里读取；没有事件的剪辑不写 `extras`，事件的时间必须有限且非负、名称不能为空，有事件却没有导出任何通道的剪辑无法写入 glTF，其事件记为 `animation_events`。剪辑的 `Pointers` 写为 `KHR_animation_pointer` 通道，每条用 `Pointer`（含导出后索引的 JSON 指针）或 `Target`（`GLBPointerTarget`：`Built` 中的一个节点、`MaterialID`、相机或灯光，加上索引之后的属性路径 `Path`）指明属性，后者的索引由 `ExportGLB` 填入；GLB 不包含的目标记为 `animation_channel`，`ExportReport.NodeIndex`、`MaterialIndex`、`CameraIndex` 与 `LightIndex` 列出实际写出的索引（#5062）。节点 `extensions/KHR_node_visibility/visible` 这一布尔属性的轨道写为 `STEP`，输出为无符号字节，值为零写 `0`、非零写 `1`，`LINEAR` 轨道保留原有关键帧；它每个关键帧只能有一个值，且不能是 `CUBICSPLINE`（#5139）。动画通道记录的是局部变换，因此不能与 `Flatten` 同时使用。
- **相机（`ExportOptions.Cameras`）**：`Built.Cameras` 中每个可见且启用的相机会作为透视或正交 glTF 相机写到其节点上，该节点连同祖先节点一起导出（使用 `Flatten` 时作为带世界变换的根节点）。已加载模型的相机保留其 glTF 文件中的名称、`aspectRatio`、`xmag` 与无限远裁剪面，直到其 `Doc` 的投影方式、视场角、尺寸或裁剪面被修改；此后与场景相机一样按 `Doc` 写出，并以所属对象命名。不设置此选项时，相机记录为未导出。
- **光源（`ExportOptions.Lights`）**：`Built.Lights` 中每个可见且启用的方向光、点光和聚光会作为 `KHR_lights_punctual` 光源写到其节点上，节点的导出方式与相机节点相同；线性颜色（已乘入色温）、强度、范围和锥角保持不变，因此设置了 `modelLights` 的对象读回导出文件时得到相同的光源。蒙皮对象上的光源仍留在带对象变换的节点上（使用 `Flatten` 时也是如此），网格移到单独的节点。场景光源的强度是无单位的缩放值，而引擎把该扩展的强度读作勒克斯（方向光）和坎德拉（点光、聚光），因此 `ExportOptions.LightIntensityScale` 会乘到每个写出的强度上；重新导入时把 `modelLightIntensity` 设为其倒数即可还原场景中的数值。矩形面光源在 `KHR_lights_punctual` 中没有对应类型，仍记录为未导出；不设置此选项时所有光源都记录为未导出。只有写出光源时才声明该扩展。
- **物理（`ExportOptions.Physics`）**：为场景中可见且启用的 `body3d`、`collider3d`、`trigger3d` 与 `joint3d` 对象写出 `KHR_physics_rigid_bodies` 与 `KHR_implicit_shapes`，即使节点不绘制网格也会连同祖先节点一并导出。动态与运动学刚体写出 `motion`（质量、质心、惯性对角与朝向、初速度、重力系数）；碰撞体与触发器写出去重后的隐式形状（`box`、`sphere`、`capsule`、`taperedCapsule`、`cylinder`、`taperedCylinder`、`cone`）或网格/节点引用（`convex`、`trimesh`）、物理材质与碰撞过滤（`layer`/`mask`），带偏移、旋转或复合形状的碰撞体挂在子节点上；`fixed`、`ball`、`hinge`、`slider`、`distance`、`swingTwist` 与 `sixDof` 关节写出限位、驱动器与附着坐标系（`bodyB` 为空时创建静态根锚点节点）。扩展无法表达的特性（`heightfield` 碰撞体、没有 `collider3d` 的 `body3d` 所用的模型碰撞节点、`gear`/`rackAndPinion`/`pulley`/`path` 关节、`collisionIgnore3d`、阻尼、轴锁定、CCD、传送带速度、凸分解、触发区域覆盖、断裂阈值与限位弹性）记录在 `Report.Skipped` 中。未设置 `Physics` 时输出保持不变。
- **保留节点（`ExportOptions.KeepNodes`、`ExportOptions.KeepSkeleton`）**：既不绘制、也不承载关节、相机、光源或动画通道的节点会被裁掉。`KeepNodes` 会在导出根下每个 `IncludeHidden` 或 `NodeVisibility` 允许导出的节点上调用，返回 `true` 的节点连同名称、变换和祖先节点一起写出，因此游戏按名称查找的空挂点（socket）和附着点得以保留。`KeepSkeleton` 保留每个已导出蒙皮的骨架根（其关节最近的公共祖先；该祖先会是图层或位于导出根之上时改为每个关节的子树）下的所有节点，因此蒙皮只列出部分关节的骨骼 LOD 会写出与 LOD0 相同的层级，而 glTF 蒙皮仍只列出这部分关节。会绘制的节点按不设置这些选项时的方式写出。
- **没有网格的蒙皮（`ExportOptions.Skins`）**：蒙皮只有被已导出的 drawable 使用时才会写出。没有网格随其变形的骨架（例如只含动画的骨架），把它的蒙皮列在 `Skins` 中即可一并写出，包括关节节点、骨架根和逆绑定矩阵；同时被 drawable 使用的蒙皮只写一次（#5109）。
- **确定性**：对同一 `Built` 以相同选项重复导出得到逐字节一致的输出，遵循 4 字节对齐的 GLB 块格式与稳定排序。未设置 `Animations`、`Cameras`、`Lights`、`Physics`、`KeepNodes`、`KeepSkeleton`、`Skins`、`KeepSkinnedInPlace`、`NodeVisibility`、`NodeExtras`、`ResourceExtras`、`Scenes` 与动画的 `Extras` 时，输出与没有这些选项时相同。`ExportOptions.Generator` 替换默认的 `asset.generator`（`nsgo-dev/game scenemodel`）。`ExportOptions.Copyright` 写出 `asset.copyright`，`ExportOptions.Extras` 与 `AssetExtras` 写出根对象与 asset 的 `extras`，`gltf.Load` 将其读入 `Document.Extras` 与 `Asset.Extras`；`Build` 不保留它们，因此管线需把已加载文档中的值传回，才能保留清单或单位等文件级元数据。
- **未导出项报告（`ExportReport.Skipped`）**：当 `ExportOptions.Report` 非 nil 时，`ExportGLB` 会记录导出的节点、网格、材质、纹理、蒙皮、相机、光源与动画数量，并在 `Skipped` 中列出所有有意未导出的项：自定义着色器材质（`shader_material`）、glTF 无法表达的材质设置（`material_property`，`Detail` 为其材质文件键：`shading: toon`、`outline`、`rim`、`backlight`、`heightMap`、`displacement`、`uv.triplanar`、`alpha.hash`、`blend`、`cull: front`、`depth.write`、`depth.test`，仅在 `Renderer` 或路径追踪器会绘制它们时记录）、缺少已导出纹理时的材质 UV 变换（`uv_transform`）、未设置 `ExportOptions.LODs` 时更粗糙的 LOD 级别以及所选 `ExportOptions.LODFormat` 无法表达的内容（`lod`）、烘焙光照贴图（`lightmap`）、没有第一套 UV 的网格上的第二套 UV（`texcoord_1`）、缺少更低编号 UV 的额外 UV 套或更粗糙的 LOD 级别缺少的额外 UV 套（`extra_uv_set`）、缺少更低编号颜色套的额外顶点色套或更粗糙的 LOD 级别缺少的额外顶点色套（`extra_color_set`）、更粗糙的 LOD 级别缺少的自定义属性（`custom_attribute`）、无法写出的变形目标（`morph_targets`）或导出的更粗糙级别缺少的变形目标（`lod_morph_targets`）、目标为隐藏节点的动画通道以及各剪辑 `GLBAnimation.Skipped` 列出的源轨道（`animation_channel`）、没有导出通道的剪辑的事件（`animation_events`）、隐藏/禁用或空的点云与线段图元（`point_cloud`、`line`）以及超出范围的场景对象（未设置 `ExportOptions.Cameras` 时的 `camera`、未设置 `ExportOptions.Lights` 或面光源的 `light`、`terrain`、`decal`、`fog_volume`、`particles3d`、`reflection_probe`、`light_probe_grid`）。

一次调用即可导出带蒙皮与法线贴图的角色、其相机以及一段过场动画剪辑：

```go
anim, err := cutscene.SampleGLTFAnimation(player, built, 30)
if err != nil {
	return err
}
err = scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{
	Animations: []scenemodel.GLBAnimation{anim},
	Cameras:    true,
})
```

### 保留层级中的每个节点（已弃用的 `EncodeGLB`）

`ExportGLB` 会省略不绘制、不参与蒙皮、不携带导出的相机或光源、也不被动画驱动的节点。已弃用的 `scenemodel.EncodeGLB(built, opts)` 以相机、隐藏节点以及其 `GLBExportOptions` 的 `Animations`、`Meshopt` 与 `Generator` 运行 `ExportGLB`，但为从 `Built.Layers` 可达的每个 `scene3d.Node` 保留一个 glTF 节点：每个图层节点是以图层命名的场景根节点，对象节点以对象 ID 命名，对象内部的节点（例如模型子节点）命名为 `<objectID>/<nodeName>`。纹理、蒙皮、变形目标与 `weights` 通道按 `ExportGLB` 的方式写出。新代码请使用 `ExportGLB`。

如需在命令行中导出场景（以及可选的时间轴过场动画），可运行 `go tool game export glb <scene.yaml> [--cutscene <file.cutscene.yaml>] [--fps 30] -o <out.glb>`，它通过开启相机导出的 `ExportGLB` 写出并打印未导出项（见[命令行](cli.md#export)）。

### 导出为 USDZ（`ExportUSDZ`、`EncodeUSDZ`）

`scenemodel.ExportUSDZ(built, w, opts)` 与 `scenemodel.EncodeUSDZ(built, opts)` 将已构建的场景写为确定性、无压缩（ZIP `Store` 方法 0、无数据描述符）、每条数据载荷 64 字节对齐的 `.usdz` 归档，适用于 Apple AR Quick Look、RealityKit 与 OpenUSD 工具。首条 ZIP 记录为确定性的 `#usda 1.0` 根层，包含 `Xform`/`Mesh` 层级（`points`、`normals`、V 轴翻转的 `primvars:st` UV、`faceVertexCounts`/`faceVertexIndices`、`extent`、`subdivisionScheme = "none"`）、`UsdPreviewSurface` + `UsdUVTexture` + `UsdPrimvarReader_float2` PBR 材质网络（`diffuseColor`、`metallic`、`roughness`、`normal`、`occlusion`、`emissiveColor`、`opacity`、`opacityThreshold`、`clearcoat`、`clearcoatRoughness`、`ior`）、`textures/` 下的去重内嵌 PNG（或通过 `USDZTextureJPEG` 输出 JPEG）纹理，以及来自 `USDZExportOptions.Animations` 的可选 `timeSamples` 变换动画；`timeSamples` 按线性插值，因此 `STEP` 或 `CUBICSPLINE` 通道会记录为 `animation_channel`。
## 检查与移动

- `game check` 会在指定模型、网格地图、3D 粒子、标签字体、精灵纹理或天空的场景文件和行号处，报告缺失或无法加载的模型、网格地图或 `particles3d.file`、缺失的 `label3d.font` 或 `sprite3d.texture`、模型中没有的 `modelNode` 或 `modelMesh`，以及缺失或无法解码的 `environment.sky.hdr` 图像，覆盖项对被实例化或被继承的场景做的改动则报告在该覆盖项处；模型的加载错误、`.gltf` 文件引用的缓冲区或图片缺失，以及 `.gridmap.yaml` 中无效的 `meshLibrary` 或未知瓦片，则报告在对应资源文件上（[CLI](cli.md)）。
- 当场景中的无阴影局部光源（点光、聚光与面光）超过无存储缓冲目标的 16 光源回退上限，或方向光超过 4 个时，`game check`（以及编辑器的问题面板）会以文件与行号发出警告，并说明被舍弃的光源数量。
- `game mv`、`game index` 和编辑器的 `MoveFile` 把 `model`、`gridMap`、`particles3d.file`、`label3d.font`、`sprite3d.texture`、网格地图的 `meshLibrary` 和 `environment.sky.hdr` 当作引用：移动模型、网格地图、3D 粒子文件、标签字体、精灵纹理或 HDR 天空会改写所有指定它的场景、覆盖项、预制体和 `.gridmap.yaml` 文件，移动 `.gltf` 文件的缓冲区或图片会改写该 `.gltf` 文件，并按 glTF 的要求对新名字做百分号编码（[项目文件](project.md)）。
- `label3d.font` æå®ç `.fnt` æ `.json` æç¬¦å·è·ç¦»åºå­ä½ä¼è¢«è¯»åå
¶é¡µé¢å¾åãBMFont æ¯ä¸ªé¡µé¢ç `file`ï¼ææ¬ãXML æ JSON å½¢å¼ï¼é½æ¯ç¸å¯¹å­ä½æä»¶çå¼ç¨ï¼`game check` ä¼å¨å­ä½ä¸­æå®è¯¥é¡µé¢çè¡æ¥åç¼ºå¤±çé¡µé¢ï¼`game mv` ç§»å¨å­ä½æé¡µé¢æ¶ä¼æ¹åå­ä½ä¸­çè·¯å¾ãmsdf-atlas-gen å­ä½ä¸åé¡µé¢åï¼èæ¯è¯»åä¸å­ä½ååãæ©å±åä¸º `.png` çå¾åï¼å æ­¤ `game check` ä¼éå¯¹å­ä½æä»¶æ¥åè¯¥é¡µé¢ç¼ºå¤±ï¼`game mv` ä¼æç»åªç§»å¨å­ä½æé¡µé¢ä¸­çä¸ä¸ªï¼è¯·æ¹ä¸ºç§»å¨å®ä»¬æå¨çæä»¶å¤¹ã

## 示例

[Lantern 3D](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/lantern3d) 从 `assets/shrine.scene.yaml` 加载关卡，该文件指定了它的 glTF 场景模型（石材与雪松纹理以 `KHR_texture_basisu` 内嵌 UASTC KTX2 交付）；示例用 `Build` 构建关卡，通过 `Build` 为模型的两个节点创建的 `scene3d` 节点来驱动动画，并用它自己带雾效的着色器绘制这些部件。

模型的导入 sidecar 可以在 glTF 文件旁记录动画切片和材质重映射（`model.clips`、`model.materials`，见[文件格式](formats.md#导入设置旁注文件)）。`Build` 尚不会应用动画切片；对于 glTF 材质名被 `model.materials` 映射的每个图元，它改用对应的材质文件绘制，映射的名称不对应模型中任何材质时构建失败。对象的 `material` 仍会替换模型的全部材质，包括被重映射的材质。

### 管线预热

`NewRenderer` 通过设备上已连接的管线缓存编译；设备没有缓存时，它用 `render3d.AttachPipelineCache` 连接一个，因此第二次启动会从 `cx.CacheDir()/pipelines` 读取已编译的管线。游戏先连接的缓存会被保留，并由该设备上的所有渲染器共用。在加载阶段构造渲染器，使内置的 lit 管线在第一帧前完成编译。如果游戏会切换到 `ShadingUnlit`，设置 `RendererOptions.PrecompileUnlit`，让 `NewRenderer` 一并创建这组管线，游戏过程中的 `SetShading` 就不会再编译。`PipelineCacheStats` 报告缓存的命中、未命中与编译次数。

### 程序化天空

当 `environment.sky.kind` 为 `procedural` 时，`Build` 会在遍历完场景的对象与光源后，通过 `render3d.ProceduralSkyHDRCubemap` 在 CPU 上按每面 `radianceSize` 像素（省略时默认 `128`）烘焙线性 HDR 立方体贴图。天空以 `horizonCurve`（默认 `0.15`）曲线从 `horizon`（默认 `"#a8b8c7"`）向上过渡到 `top`（默认 `"#3d6194"`）、向下过渡到 `ground`（默认 `"#2b2b2e"`），并按 `rotation`（固定轴顺序 `Rz * Ry * Rx` 的弧度）旋转。当 `sunDiskScale > 0` 时，会沿第一个可见方向光构建时世界 `-Z` 的反方向（`-SunDir`）烘焙叠加的 HDR 太阳圆盘（角半径 `1.5° * sunDiskScale` 并限制不超过 `pi`，在地平线处裁剪，含 `temperature` 的线性颜色乘以强度）；之后移动该光源（例如经由时间线）不会重新烘焙天空，`sunDiskScale: 0` 或没有可见方向光时不绘制太阳圆盘。与 `gradient` 一样，`iblIntensity` 未显式设置时保持为 `0`；设置正值后，`Build` 会基于烘焙的立方体贴图计算球谐辐照度与预过滤镜面 IBL（`radianceSize > 128` 时 IBL 上限为每面 `128` 像素）。

### 屏幕空间反射

`scenemodel` 通过 `Renderer.RecordPost(target, color, depth, dst)` 绘制场景的 `environment.ssr` 设置（`enabled`、`maxSteps`、`fadeIn`、`fadeOut`、`depthTolerance`、`roughnessCutoff`）。当 `Renderer.HasSSR()` 为 true（`Built.Environment.HasSSR` 在经过 `Environment.ForQuality` 后仍为开启，且着色模式为 `ShadingLit`）时，`RecordPost` 会执行两个通道：

1. 对不透明绘制项执行一次深度测试的视图空间法线+粗糙度通道（`DepthLoadOp: gpu.LoadLoad`、`DepthStoreOp: gpu.StoreStore`、`DepthCompare: gpu.CompareLessEqual`、`DepthWrite: false`），写入内部的 `FormatRGBA8Unorm` 目标（RGB = `n * 0.5 + 0.5`，A = 材质 `roughness` 乘以 `roughnessMap` 或 `ormMap` 的 G 通道）。透明项不参与该通道，未覆盖的像素会清屏为粗糙度 1.0，因此不会产生反射。
2. 调用 `render3d.SSRPass.ApplyWithNormals`，使用 `Built.Environment.SSR` 以及最近一次 `Prepare` / `PrepareScene` 准备的相机投影矩阵与裁剪面，将合成后的画面写入 `dst`（`dst` 为 nil 时写入交换链）。

法线+粗糙度目标、管线与 `SSRPass` 在首次调用 `RecordPost` 时按需懒创建，在 `color` 与 `depth` 尺寸变化时自动重建调整，稳态下每帧零堆分配，在完整配置与 `nsgotest.NoGPUCompute` 配置下均可运行，并由 `Renderer.Close` 统一释放。当 `HasSSR()` 为 false（例如 `ssr.enabled: false`、`ShadingUnlit` 或经过 `Environment.ForQuality(quality.DefaultPreset(quality.Low))`）时，`RecordPost` 会跳过法线+粗糙度与 SSR 通道，并在 `dst` 与 `color` 不同时原样复制 `color` 到 `dst`。

```go
// 单采样离屏 sceneRT（DepthStoreOp: gpu.StoreStore）：
r.PrepareScene(cam)
if r.HasSSR() {
	r.RecordScene(frame, sceneRTDesc)
	if err := r.RecordPost(frame, sceneRT.Color, sceneRT.Depth, nil); err != nil {
		return err
	}
} else {
	r.RecordScene(frame, swapchainDesc)
}
```

`scenemodel.RenderImage` 与编辑器 3D 视口在 `HasSSR()` 为 true 时均会自动执行这一步骤。

限制说明：

- **仅支持单采样（不支持 MSAA）**：`SSRPass` 采样单采样的颜色与深度纹理。当 `Built.Environment.HasSSR` 为 true 且 `RendererOptions.SampleCount > 1` 时，`NewRenderer` 返回错误；启用 `environment.ssr` 且 `RenderImageOptions.MSAA > 1` 时，`RenderImage` 返回错误。
- **色彩空间**：在默认直接路径下（`RendererOptions.LinearOutput: false`，包括未启用 `HDR` 或 `environment.adjustments` 的 `RenderImage` 以及编辑器 3D 视口），光照着色器已在片元阶段完成色调映射与 sRGB 编码，因此 SSR 在显示编码颜色上混合反射。通过 `PostTarget` 搭配 `RendererOptions.LinearOutput: true` 渲染时（以及启用 `HDR: true` 或 `environment.adjustments` 的 `RenderImage`），`RecordPost` 在 `PostTarget.ResolveTexture` 做色调映射与调色之前的线性 HDR 空间运行。

## 3D 物理

`BuildPhysics(b *Built, settings *sceneformat.PhysicsSettings, resolver sceneformat.AssetResolver) (*Physics, error)` 会直接基于已构建的 3D 场景 `*Built` 中的 `body3d`、`collider3d`、`trigger3d`、`joint3d` 与 `collisionIgnore3d` 组件，连同全部 `Built.CSGColliders`（保留各自的图层与掩码）、地形 `heightfield` 碰撞体以及设置了 `gridMapColliders` 的网格地图，构建可运行的 [`physics3d.World`](physics3d.md)，无需再走 2D 的 `sceneformat.BuiltScene`。3D 关节会按文档顺序确定性地创建并通过 `Physics.Joints` 暴露（关节断裂时自动移出，`SeekTo` 回溯检查点时与物理世界一并恢复）。传入 `gameProject.PhysicsSettings()` 即可应用 `game.yaml` 中的 3D 重力、求解器迭代次数、具名碰撞层以及可选的 `FixedStep`（默认为 `DefaultPhysicsStep`，即 1/60 秒）。当 `resolver` 为 nil 时，`BuildPhysics` 会复用 `b` 中已构建的地形以及 `Build` 保留的 `ModelResolver`（`Assets` 可解析 glTF 模型、`*.terrain.yaml` 高度图与 `*.physics.yaml` 物理材质）。

```go
phys, err := scenemodel.BuildPhysics(built, gameProject.PhysicsSettings(), nil)
if err != nil {
	return err
}
phys.BeforeStep = func(t time.Duration) {
	timeline.Seek(t) // 在每个固定步进前驱动运动学动画节点
}

// 向前步进：
phys.Step(dt)

// 或按时间线确定性定位（顺序、逆序或随机帧序均比特一致）：
if err := phys.SeekTo(frameTime); err != nil {
	return err
}
```

- **实时位姿同步**：`Step` 与 `SeekTo` 会将每个动态和运动学刚体的世界位姿转换回父节点局部空间（保留局部缩放）写回 `Built.Objects[id].Local` 与对应的 `ObjectDoc` 字段，因此 `Renderer` 在下一次 `PrepareScene` 时无需重建场景即可直接绘制新位姿。
- **动画驱动的运动学刚体（`BeforeStep`）**：设置 `BeforeStep` 后，每个固定步进（包括 `SeekTo` 重放的步进）开始前都会以该步目标仿真时间调用它，随后从每个运动学刚体对应的 `scene3d.Node` 读取位姿并计算速度，因此动画门或推板推动动态刚体的结果与帧渲染顺序无关。
- **确定性时间定位（`SeekTo`）**：`SeekTo(t)` 从构建时捕获的初始状态起，按 `PhysicsSettings.FixedStep`（默认 1/60 秒）以固定步长推进，并在 `t = 0` 与每隔 60 步处缓存 `physics3d.World.Save` 检查点；向后定位时恢复最近的前置检查点并重放。按顺序、逆序或随机顺序渲染各帧得到的节点变换比特完全一致，并与使用 `Step` 顺序步进的结果完全吻合。

`Built.CSGColliders` 保存每个 `csg: {collision: true}` 对象的世界空间碰撞体，按 `Build` 结束时其节点的姿态烘焙；`Build` 同时保留节点局部空间的碰撞网格。CSG 节点或其祖先移动后（时间轴轨道、`SeekTime`、用户代码或父节点），调用 `Built.RefreshCSGColliders()` 会重新烘焙世界变换发生变化的条目并返回它们的 ID；节点未移动的条目保持原指针不变，重新烘焙的条目是一个新的碰撞体，沿用旧碰撞体的标签、图层、掩码、摩擦与弹性，因此已持有旧碰撞体的物理世界不会被暗中修改。`BuildPhysics`、`Built.AddCSGCollidersToWorld` 与过场动画的布娃娃轨道在读取该映射前都会先调用它，所以它们创建的物理世界会在每个 CSG 对象当时所在的位置与之碰撞，与放置静态 `collider3d` 的方式一致。这些碰撞体是静态三角网格：物理世界运行期间移动的 CSG 对象（例如位于运动学刚体或动画父节点之下）仍在该世界创建时的位置参与碰撞，此时应重新创建物理世界，或给移动的部分加上带运动学 `body3d` 的 `collider3d`。

### 相机镜头字段

透视场景相机可以使用毫米单位的 `focalLength` 代替 `fov`。可选的 `sensorWidth` 和 `sensorHeight` 默认值分别为 36 和 24，`sensorFit` 支持 `auto`、`horizontal` 和 `vertical`（默认为 `auto`）。`auto` 会将 `sensorWidth` 应用到视口较大的尺寸（`aspect >= 1` 时按水平适配，`aspect < 1` 时将 `sensorWidth` 作为垂直传感器尺寸），与 Blender 的传感器适配规则一致。传感器字段必须与 `focalLength` 一起使用，`fov` 不能与 `focalLength` 同时设置，正交相机不允许设置这些字段。`Camera.SceneCamera(aspect)` 与 `Built.ActiveCamera(aspect)` 会根据传入的宽高比解析垂直视场角。

### 场景屏幕效果

版本 4 场景可以在 `environment.screenEffects` 中列出屏幕效果。目前支持 `vignette`，它在 `RenderImage` 和 `ImageRenderer` 复制经过色调映射和 sRGB 编码的帧后运行（深度、法线与对象 ID 等辅助通道除外），LDR 路径和设置了 `environment.adjustments` 或 `RenderImageOptions.HDR` 时走的 HDR 路径都是如此。`uniforms` 使用 `strength`、`radius`、`softness` 和 CSS `color`。自己驱动 `Renderer` 的游戏对读回的帧调用 `Renderer.ApplyScreenEffects`（或 `Built.ApplyScreenEffects`）。这一帧必须是显示参考的：渲染器绘制的 sRGB 目标，或 `PostTarget.Resolve` 写入的目标；`LinearOutput` 渲染器输出的线性颜色不行。场景同时配置 `environment.lens`（`Environment.LensChain`）时，两者可正常组合使用。

### 口型变形绑定器

`scenemodel.NewLipSyncBinder`、`NewLipSyncBinderDrawables` 与 `NewLipSyncBinderMorphMesh` 将 `sound.VisemeWeights` 映射到 `*scenemodel.Drawable` 或 `*render3d.GPUMorphMesh` 上的具名变形目标，同时保留眨眼等无关变形目标的权重。`LipSyncOptions` 内置 `LipSyncPresetAuto`、`LipSyncPresetOculus`（`viseme_*`）、`LipSyncPresetVRM`（`aa`/`ih`/`ou`/`ee`/`oh` 及 VRM 0.x 别名）与 `LipSyncPresetARKit`（`jawOpen`、`mouthFunnel`、`mouthPucker` 等）命名预设，支持 `Custom` 自定义映射与可配置的 `AttackMs`/`ReleaseMs` 起音/释放平滑；可通过 `ApplyAnalyzer` 实时驱动、`ApplyTrack` 按预计算曲线驱动，或在时间轴定位时通过 `ApplyImmediate` 确定性瞬时应用。

### VRM 1.0 虚拟形象控制器（`VRMController`）

`scenemodel.NewVRMController(model)` 包装带有 `VRMC_vrm`（`specVersion: "1.0"`）的已构建 `*scenemodel.Model`，在不修改共享 `*gltf.Document` 的前提下驱动运行时虚拟形象状态：

- **元数据与人形骨骼映射**：`Meta()` 暴露 `*gltf.VRMMeta`，`BoneMap()` 返回 `anim3d.BoneMapFromVRM(model.Doc)`。
- **表情驱动**：`SetExpression(name, weight)`、`Expression(name)`、`EffectiveExpression(name)` 与 `ResetExpressions()` 按 VRM 1.0 的 `isBinary` 及 `overrideBlink`/`overrideLookAt`/`overrideMouth` 规则求值，并写入变形目标权重、材质颜色绑定（`color`、`emissionColor`、`shadeColor`、`matcapColor`、`rimColor`、`outlineColor`）和纹理变换绑定（`Material.UVTransform`）。
- **视线追踪**：`SetLookAtTarget(worldPos)` / `ClearLookAtTarget()` 基于头部节点的实时世界变换驱动左右眼骨骼旋转（`type: "bone"`）或 `lookLeft`/`lookRight`/`lookUp`/`lookDown` 表情权重（`type: "expression"`）。
- **第一人称可见性**：`SetFirstPersonMode(firstPerson)` 按 `VRMC_vrm.firstPerson.meshAnnotations` 切换可绘制部件的可见性（`thirdPersonOnly` 在第一人称隐藏、`firstPersonOnly` 在第三人称隐藏、`auto` 在第一人称隐藏头部子树及受头部蒙皮的网格、`both` 始终可见）。
- **逐帧更新**：`Update(dt)` 推进所有 MToon 部件的 `UVAnimationTime` 并调用 `Apply()`，将表情、视线与可见性状态提交到实时模型。

### 嵌入式 3D UI 视口（`SubViewport3DRenderer`、`ScreenViewports3D`）

`scenemodel.NewSubViewport3DRenderer`（从 `*Built` 构建）与 `NewSceneSubViewport3DRenderer`（从实时 `*scene3d.Scene` 和 `[]*Drawable` 构建）返回可复用的 `*SubViewport3DRenderer`，同时实现 `gamewidget.SubViewport3DRenderer`（基于可复用 `ImageRenderer`，支持 `RenderImageOptions.Lights` 灯光覆盖或在场景无灯光时使用 `DefaultSubViewport3DLights()`）与 `gamewidget.SubViewport3DGPURenderer`（基于可复用硬件 `Renderer`，支持 `TransparentBackground`、MSAA 与 SSR）。将 `scenemodel.ScreenViewports3D(fsys, models, opts)` 传入 `gameui.ScreenBuildOptions.Viewports3D`，即可在构建 `*.screen.yaml` 时直接加载 `viewport3d` 节点的 `scene:` 场景文件。

### 实时 `KHR_animation_pointer` 与独立 `animclip` 绑定

- **`(*Model).ApplyPointers(samples)` / `(*Built).ApplyPointers(objectID, samples)`**：将求值出的 `[]gltf.PointerSample`（来自 `anim3d.Player.PointerPose()`、`anim3d.Pose.PointerSamples()` 或 `gltf.Animation.SamplePointers`）直接应用到已构建模型的实时 `Material`（`baseColorFactor`、`metallicFactor`、`roughnessFactor`、`emissiveFactor`、`emissiveStrength`、`alphaCutoff`、`normalTexture.scale`、`occlusionTexture.strength`、`ior`、`transmissionFactor`、`clearcoatFactor`/`clearcoatRoughnessFactor`、`KHR_materials_sheen` 的 `sheenColorFactor`/`sheenRoughnessFactor`、`KHR_materials_specular` 的 `specularFactor`/`specularColorFactor`、`KHR_materials_anisotropy` 的 `anisotropyStrength`/`anisotropyRotation`、`KHR_materials_iridescence` 的 `iridescenceFactor`/`iridescenceIor`/`iridescenceThicknessMinimum`/`iridescenceThicknessMaximum` 以及 `KHR_texture_transform` 的 `offset`/`scale`/`rotation`）、`KHR_lights_punctual` `Light`（`color`、`intensity`、`range`、`innerConeAngle`、`outerConeAngle`）、`Camera`（`yfov`、`znear`、`zfar`、`xmag`、`ymag`）和节点（`translation`、`rotation`、`scale`、`weights`，以及显示或隐藏所建节点的 `KHR_node_visibility` `visible`），且不修改共享的 `*gltf.Document`。同一材质上的所有纹理槽位共享一组 `Material.UVTransform` 与 `Material.UVRotation`（由 `Renderer` 按 glTF `T * R * S` 顺序应用）；当 glTF 材质存在带动画的 `KHR_texture_transform` 指针时，`Build` 保留未烘焙的网格 UV 并从动画槽位的初始变换初始化 `Material.UVTransform` / `UVRotation`，避免实时 UV 动画被重复应用。`Renderer.Prepare` 会把之后对本帧绘制的部件 rim、backlight、anisotropy、sheen、subsurface、specular 和 iridescence 值的修改送到 GPU，被剔除的部件则在首次重新绘制的那一帧送出：共享同一特性 uniform 的部件都做了相同修改时原地重写它，只有某个实例修改时让该部件改用自己的材质，场景构建后才出现这些波瓣时把部件切换到特性管线变体；没有这类修改的帧不上传任何数据。
- **`scenemodel.BindAnimClip(built, self)`**：返回带实时读取器（支持 `capture: true` 与 `CaptureBaseline`）的 `animclip.Binder`，使 `animclip.NewPlayer` 无需过场时间轴即可直接驱动 3D 场景对象，覆盖 3D 变换（`x`、`y`、`posZ`、`rotX`、`rotY`、`rotZ`、`rotation`、`scaleX`、`scaleY`、`scaleZ`）、`visible`、`material.*`（含 `uvOffsetX`/`Y`、`uvScaleX`/`Y`、`uvRotation`）、`morph.<target>`、`light.*`、`camera.*` 与已注册组件字段。

### 自动场景 HLOD 烘焙（`BakeSceneHLOD`、`HLODVisibilityWiring`）

- **`scenemodel.BakeSceneHLOD(built, opts)`**：从 `built` 提取符合条件的静态不透明可绘制对象（跳过隐藏/禁用项——除非设置 `IncludeHidden`——以及蒙皮、变形目标、布料、仅阴影、透明混合、透射、自定义着色器与 `SkipObjectIDs` 对象，并按对象 ID 保持多节点模型的完整性），通过 `render3d.ClusterHLODObjects` 聚类、`render3d.BakeHLODCluster` 逐簇烘焙、为每个簇编码确定性单次绘制 `.glb`（除非设置 `SkipGLB`），经 `BuildHLODDrawable` 生成可直接渲染的 `Drawable`，并生成带互补 `VisibilityFadeDependencies` 区间（在 `[SwitchDistance - FadeMargin, SwitchDistance]` 内满足 `childFade + proxyFade == 1`）的 `HLODVisibilityWiring`。
- **运行时与场景文档接线**：调用 `result.ApplyVisibilityToBuilt(built)` 将 `ChildVisibility` 写入实时子对象可绘制体，或调用 `result.ApplyToSceneDoc(doc, layerName)` 将 `ChildVisibilityDoc` 写入子对象并向场景图层追加各簇的 `ProxyObjectDoc()`（在 `ProxyPosition` 引用 `ModelPath`）；也可通过 `ExportHLODProxyGLB(proxy, w)` 将独立的 `render3d.HLODProxy` 导出为 `.glb`。
