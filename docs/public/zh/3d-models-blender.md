---
title: 从 Blender 导入 3D 模型
description: 从 Blender 以 glTF 导出静态、蒙皮和带动画的模型。
group: 3D 与实时渲染
order: 94
---

在 Blender 4.x 中准备静态、蒙皮和带动画的 3D 模型，或将 FBX 资产转换为符合 NSGo 3D 约定的 glTF 2.0（`.glb`/`.gltf`）。场景文件与 `gltf.LoadModelFS` 也可以直接加载 OBJ+MTL、STL、PLY、FBX、3MF、Collada（`.dae`）、PCD 点云和 OpenUSD / USDZ（`.usdz`/`.usda`/`.usdc`/`.usd`），`pkg/gltf` 提供纯 Go 的 `ExportOBJ`、`ExportSTL` 与 `ExportPLY` 导出器，`pkg/scenemodel` 通过 `ExportUSDZ` / `EncodeUSDZ` 导出 64 字节对齐的 `.usdz` 归档，`pkg/render3d` 提供 PCD 点云加载器（`render3d.LoadPCD`）与 NRRD 3D 标量体数据加载器（`render3d.LoadNRRD`）；发布时仍推荐使用 `.glb`。

> NSGo 的 3D 渲染层位于[概览](index.md)中的阶段 2（[nsgo#1059](https://github.com/nsgo-dev/nsgo/issues/1059)）。本页给出统一的坐标、导出与 glTF 2.0 资产约定，便于提前制作、批量转换与校验 3D 模型，避免后续返工重导。

## NSGo 3D 约定

NSGo 在所有 3D 模块中统一采用标准 glTF 2.0 坐标系与物理单位：

| 属性 | 约定 | 说明 |
| --- | --- | --- |
| 手性 | 右手坐标系 | 与 glTF 2.0 及 OpenGL/Metal/Vulkan 视图数学一致 |
| 坐标轴 | `+X` 向右、`+Y` 向上、`-Z` 向前 | 角色、载具在局部空间中朝向 `-Z` |
| 单位 | 米（`1.0` = 1 m） | 常规人形角色约 `1.7`–`1.8` 个单位高；物理与光照均按米计算 |
| 正面绕序 | 逆时针（CCW） | 外法线满足 `(v1 - v0) × (v2 - v0) · n > 0` |
| 纹理 UV | 左上角为原点 `(0, 0)` | 标准 glTF 2.0 UV 布局；Blender 的 glTF 导出器会自动翻转 V 轴 |
| PBR 材质 | Metallic-Roughness | 使用 `Principled BSDF` 的基础色、金属度、粗糙度、法线、AO 与自发光 |
| 运行时格式 | 二进制 glTF 2.0（`.glb`） | 单文件自包含且缓冲区按 4 字节对齐；排查 JSON 结构时可使用 `.gltf` |
| 蒙皮权重上限 | 每顶点最多 4 根骨骼影响 | 每个顶点一组 `JOINTS_0` / `WEIGHTS_0` `VEC4` 属性，权重之和归一化为 `1.0`。`gltf.Load` 也会解码 `JOINTS_1` / `WEIGHTS_1` 及之后的各组（`Primitive.Joints` / `Primitive.Weights`，关节范围与有限值检查与第 0 组相同）；影响更多的顶点在所有组中保留最大的四个并重新归一化，`scenemodel` 和 `game check` 会报告被丢弃的权重 |

### 3D 资产的目录组织

将运行时加载的 `.glb` 文件放入 `resources/`，这样 `nsgo build` 会自动把它们打包到六个目标平台，并在代码中通过 `"asset:..."` 读取。体积较大的制作源文件（`.blend`、`.fbx`、`.obj`、`.psd`）请放在 `resources/` 之外（例如 `art/`），避免被打包进发布产物。带 `.bin` 缓冲区和纹理文件的 `.gltf` 导出结果也可以留在 `art/`：[`game assets`](cli.md#assets) 的模型目标会把它打包成 `resources/` 下的单个 `.glb`，并按模型导入设置附属文件的要求缩放、保留或去掉动画：

```text
mygame/
├─ art/                    # 制作源文件，不打入发布包
│  ├─ crate.blend
│  └─ robot_arm.blend
├─ resources/              # 随每个目标平台一起打包（"asset:..."）
│  └─ models/
│     ├─ crate.glb
│     └─ robot_arm.glb
└─ nsgo.yaml
```

如果桌面端与移动端需要分发不同精度或贴图尺寸的模型，可在 `nsgo.yaml` 中使用 `mobile.exclude_resources`，详见[构建与发布](shipping.md)。

## Blender 4.x 导出清单

Blender 默认使用右手 **Z-up** 视口（`+X` 向右、`+Y` 朝屏幕内、`+Z` 向上）。导出 glTF 2.0 时勾选 **`+Y Up`** 后，导出器会自动绕 X 轴旋转 `-90°`，将 Blender 的 `+Z` 映射为 `+Y`，把 Blender 的 `-Y`（正视图小键盘 `1` 的朝向）映射为 glTF 中的 **`-Z` 向前**。

### 导出前通用检查

1. **设置公制单位**：在 *Scene Properties → Units* 中将 *Unit System* 设为 `Metric`，*Unit Scale* 设为 `1.0`。在右侧 *N* 面板的 `Item → Dimensions` 中确认模型尺寸符合真实米数。
2. **在 Blender 中朝向 `-Y`**：让角色、武器和载具的正面朝向 `-Y`（在正交前视图 Numpad `1` 下正对镜头）。开启 `+Y Up` 导出后，它们在 NSGo 中恰好朝向 `-Z`。
3. **对齐原点（Pivot）**：让静态道具底部或角色脚底贴合世界原点 `(0, 0, 0)`，这样在游戏里放到 `y = 0` 时就能稳稳落在地面上。
4. **应用变换**：选中网格（以及带骨骼资产的 Armature），按 `Ctrl+A → Rotation & Scale`（原点对齐的静态道具可一并应用 `Location`）。切勿带着负缩放（如 `-1`）导出，否则三角形绕序会被翻转。
5. **检查面朝向**：打开 *Viewport Overlays → Face Orientation*，所有外表面应显示为蓝色。如果出现红色面，进入编辑模式全选（`A`）并执行 `Mesh → Normals → Recalculate Outside`（`Shift+N`）。
6. **统一使用 `Principled BSDF`**：将贴图连入 `Base Color`、`Metallic`、`Roughness`、`Normal`（经 `Normal Map` 节点）和 `Emission`。Blender 专属的程序化节点（Noise、Voronoi、ColorRamp 等）无法直接进入 glTF，导出前需先烘焙为纹理贴图。

### 静态网格（`.glb`）

打开 `File → Export → glTF 2.0 (.glb/.gltf)`，核对以下选项：

- **Format**：选择 `glTF Binary (.glb)`。
- **Include**：需要限制导出内容时勾选 `Selected Objects`（或 `Active Collection`）。导出的 glTF 相机可作为场景相机使用；除非需要，否则不要导出灯光和辅助空物体。
- **Transform**：勾选 **`+Y Up`**。
- **Data → Mesh**：
  - 勾选 `Apply Modifiers`（自动烘焙 Subdivision、Mirror、Bevel、Weighted Normal 等修改器）。
  - 勾选 `UVs` 和 `Normals`。
  - 使用法线贴图时勾选 `Tangents`，避免不同渲染器计算出的切线空间不一致。
  - 若着色器不需要顶点色，取消勾选 `Vertex Colors`。
- **Data → Material**：`Materials` 选择 `Export`，图像格式选 `Automatic`（PNG/JPEG）或在目标平台支持时使用 `WebP`。
- **Data → Compression**：迭代期间**不勾选 Draco 网格压缩**，文件便于检查；发布的资产在意下载体积时再开启。`game/gltf` 用纯 Go 解码 Draco（见[压缩几何数据](#压缩几何数据)）。

### 蒙皮网格与动画

带骨骼与动画的角色和道具需要额外确认以下事项，以确保 GPU 蒙皮和动画融合表现正常：

1. **单一 Armature 根节点且缩放为单位值**：导出前对 Armature 和蒙皮 Mesh 应用 `Scale = (1, 1, 1)`。保留网格上的 Armature 修改器（**不要**应用 Armature 修改器）。
2. **限制为每顶点 4 根骨骼影响**：
   - 选中蒙皮网格，进入 *Weight Paint* 模式，执行 `Weights → Limit Total` 并将 **Limit 设为 `4`**。
   - 紧接着执行 `Weights → Normalize All`（取消勾选 *Lock Active*），保证每个顶点的权重之和严格等于 `1.0`。
   - 在 glTF 导出器的 *Data → Skinning* 下勾选 `Skinning`，并**取消勾选 `Include All Bone Influences`**，确保只输出一组 `JOINTS_0` 和 `WEIGHTS_0`（4 骨骼上限）。带有更多影响导出的文件仍能加载，但每个顶点只保留最大的四个影响，变形会与 Blender 中不同。
3. **通过 Actions / NLA 导出多段动画**：
   - 为每段动画赋予清晰的 Action 名称（如 `Idle`、`Walk`、`Jump`、`Wave`）。
   - 在 *Non-Linear Animation*（NLA）编辑器中把每个 Action 推入 NLA 轨道，避免未激活的 Action 被 Blender 丢弃。
   - 在导出器的 *Animation* 面板中，将 *Animation Mode* 设为 **`Actions`**（或 `NLA Tracks`）；如果绑定使用了 IK、约束或驱动器，勾选 **`Always Sample Animations`**，并将 *Sampling Rate* 设为与固定步长匹配的 `30` 或 `60` fps。
   - 开启 `Optimize Animation Size` 以剔除无变化的冗余通道。
   - Blender 4 及以后版本把材质、灯光和相机属性的动画写成 `KHR_animation_pointer` 通道，它们会载入到 `gltf.Animation.Pointers`，`Animation.Apply` 会把材质系数、纹理变换、灯光颜色、强度和锥角，以及相机视场角和裁剪面写入 `gltf.Document`；构建出的场景暂时还不会播放它们。目标路径 NSGo 不认识的通道会列在 `Animation.Skipped` 中，而不会让整个文件加载失败。
4. **根运动（Root Motion）与原地循环（In-Place）**：
   - 在骨架最顶层放置一个位于地面 `(0, 0, 0)` 的 `Root` 骨骼作为 `Hips`/`Pelvis` 的父级。
   - **原地循环动画**（位移由 Go 游戏逻辑驱动）：让 `Root` 保持在 `(0, 0, 0)`，并移除 `Hips` 在水平 `X`/`Z` 方向的漂移。
   - **根运动动画**（如翻滚、突刺）：将水平位移与偏航旋转全部制作在 `Root` 骨骼上，便于运行时按固定步长提取增量位移并交给移动控制器，避免位移被叠加两次。
5. **动画剪辑事件（`extras.events`）**：
   - NSGo 从 `animations[i].extras.events` 读取每个剪辑的事件标记数组，每项包含 `{ "time": <秒>, "name": "<事件名>" }`：
     ```json
     "extras": {
       "events": [
         { "time": 0.0, "name": "wave_start" },
         { "time": 0.5, "name": "wave_apex" },
         { "time": 1.0, "name": "wave_end" }
       ]
     }
     ```
   - 在 Blender 的 *Dope Sheet → Action Editor* 中为 Action 添加 **Pose Markers**（按 `M` 添加，按 `Ctrl+M` 重命名）。官方 **NSGo Bridge** 插件（`tools/blender/nsgo_bridge/`）与无头脚本 `tools/blender/export_glb.py` 会在开启 **`Include → Custom Properties`** 导出前自动将 Pose Markers 转为确定性的 `action["events"]` 数组（在 *NSGo Bridge* 侧边栏点击 **Sync Pose Markers → events**，或直接运行无头导出）。

### 合成器暗角

Blender 合成器中由 Ellipse Mask、Blur 和 Mix 组成的暗角，可以映射为场景 `environment.screenEffects` 的 `vignette` 效果。它在 `RenderImage` 的色调映射和 sRGB 编码之后运行。

## 从其他工具转换 FBX 与 OBJ

来自 Maya、3ds Max、ZBrush、Mixamo、CAD/3D 打印工具或机器人/科学可视化管线的资产通常是 `.fbx`、`.obj`、`.3mf`、`.dae`、`.pcd` 或 `.nrrd`，经常带有**厘米单位**（放大了 `100×`）或 **Z-up 朝向**。条件允许时，发布前把网格转换为 `.glb`。`gltf.LoadModelFS` 可以用纯 Go 直接解析 OBJ+MTL、STL、PLY（ASCII 及二进制小端/大端网格与点云）、FBX（支持含 zlib 压缩数组的二进制 v7100–v7700 及 ASCII 格式，也可直接调用 `gltf.LoadFBX`、`LoadFBXBytes`、`LoadFBXFS`）、3MF（`gltf.Load3MF`、`Load3MFBytes`、`Load3MFFS`）、Collada `.dae`（`gltf.LoadCollada`、`LoadColladaBytes`、`LoadColladaFS`）以及 PCD（`gltf.LoadPCD`、`LoadPCDBytes`、`LoadPCDFS`）。

面向 CAD、机器人、激光雷达与科学体渲染流程：

- **3MF（`.3mf`）**：读取 Open Packaging Conventions ZIP 容器（解析 `_rels/.rels` 并回退到 `3D/3dmodel.model`），按 `<model unit>`（`micron`、`millimeter`、`centimeter`、`inch`、`foot`、`meter`，默认毫米）缩放到米，组合多层 `<components>` 层级与外部 `p:path` 模型部件及 3×4 行向量仿射变换，转换 `<basematerials>`（`displaycolor` sRGB → 线性）和 `<m:colorgroup>` 顶点色，并生成平面法线。
- **Collada（`.dae`）**：将 `<asset>` 单位缩放与 `<up_axis>`（`Y_UP`、`Z_UP`、`X_UP`）转换为右手 Y-up 米制坐标，对 `<triangles>`、`<polylist>` 与 `<polygons>` 做三角剖分（并将 `<lines>` 映射为 `ModeLines`），解码多输入 `POSITION`、`NORMAL`、V 轴翻转的 `TEXCOORD_0`/`TEXCOORD_1` 与 `COLOR_0`，映射 Lambert/Phong/Blinn/Constant 材质效果（含透明度与安全的 `fs.FS` 纹理加载），并展开带环检测的嵌套 `<node>` 与 `<instance_node>` 层级。
- **PCD（`.pcd`）**：解码 PCL 的 ASCII、binary（AoS）与 `binary_compressed`（LZF 压缩的 SoA 布局）点云（`x/y/z`、打包 `rgb`/`rgba`、`normal_x/y/z`、`intensity`、`VIEWPOINT`，自动跳过非有限点），可通过 `gltf.LoadPCD*` 加载为 `ModePoints` glTF 文档，或通过 `render3d.LoadPCD`、`LoadPCDBytes`、`LoadPCDFS` 与 `PCDCloudFromGLTF` 加载为 `render3d.PCDCloud`。
- **NRRD（`.nrrd`/`.nhdr`）**：`render3d.LoadNRRD`、`LoadNRRDBytes` 与 `LoadNRRDFS` 解码 NRRD0001–NRRD0005 3D 标量体数据（`int8`、`uint8`、`int16`、`uint16`、`int32`、`uint32`、`float32`、`float64`；`raw`、`gzip` 与 `ascii`；大小端；内嵌或分离数据文件；`spacings`/`space origin`/`space directions` 与 `key:=value` 元数据）为 `*render3d.NRRDVolume`，并提供 `ToR8`、`ToR16F`、`ToRGBA16F`、`ToR32F`、`ToDensityGrid` 以及上传到 `gpu.Dim3D` 体纹理的 `render3d.UploadNRRDTexture3D`。

直接加载 FBX 时，导入器会读取 `GlobalSettings`（`UpAxis`、`FrontAxis`、`CoordAxis`、符号与 `UnitScaleFactor`，默认 `1.0` 厘米 → `0.01` 米）并将场景归一化为 glTF 右手 Y-up 米制坐标（左手系导出会自动翻转三角形绕序），同时遵循 `PreRotation`、`PostRotation`、`RotationOrder`、旋转/缩放枢轴以及 `GeometricTranslation`/`GeometricRotation`/`GeometricScaling`。导入器会对四边形和凹多边形做三角剖分，保留显式法线或在缺省时按 `LayerElementSmoothing` 生成面积加权平滑/平面法线，对多套 UV（`TEXCOORD_0`/`TEXCOORD_1`）翻转 V 轴，读取 `COLOR_0` 与多材质面映射，转换 Phong/Lambert/PBR 材质参数及内嵌 `Video` `Content` 或外部 PNG/JPEG/WebP 贴图（支持 `EXT_texture_webp` 与 `KHR_texture_transform`），将骨骼 `Skin`/`Cluster` 权重归一化为每顶点最多 4 根骨骼，并将 `BlendShape` 变形目标及 `AnimationStack` 的 TRS/`DeformPercent` 轨道转为 glTF 动画。

直接加载 OBJ 时，导入器会保留文件中已有的法线（`vn`）。如果 OBJ 省略了法线，处于同一非零平滑组（`s <group>` 或 `s on`）的面会按面积加权生成平滑顶点法线，而 `s off`、`s 0` 以及不同平滑组边界处的面会拆分为带平面法线的硬边。MTL 导入支持 `Kd`、`d`/`Tr`、`Ke`、`Pr`/`Pm`（省略 `Pr` 时自动回退到 `Ns`/`Ks` 计算粗糙度）、PNG/JPEG/WebP 贴图（`map_Kd`、`map_Ke`、与基础色 Alpha 合并的 `map_d`、带 `-bm` 的 `map_Bump`/`bump`/`norm` 以及 `map_Pr`/`map_Pm`），以及映射到 `KHR_texture_transform` 的 `-s`/`-o` UV 变换选项。若调用方需要未修改的 OBJ 源拓扑（不三角化的多边形、`v`/`vt`/`vn` 顺序、不按 `usemtl` 重排的原始面顺序、仅按 `o` 划分对象并将 `g` 作为逐面元数据，以及逐面平滑组），可使用 `gltf.LoadOBJTopology` 或 `gltf.LoadOBJTopologyFS`。需要与外部工具交换 `*gltf.Document` 资产时，可使用 `gltf.ExportOBJ`（附带 `.mtl`）、`gltf.ExportSTL`（二进制或 ASCII）或 `gltf.ExportPLY`（ASCII 或二进制小端/大端网格与点云）。

## 官方 Blender 4.x+ 插件与无头 CLI

仓库在 [`tools/blender/nsgo_bridge/`](../../../tools/blender/nsgo_bridge/) 提供了官方 Blender 4.0–4.3+ 插件（同时包含适配 Blender 4.2+ Extensions 的 `blender_manifest.toml` 与传统插件 `bl_info`），并配套共享无头导出脚本 [`tools/blender/export_glb.py`](../../../tools/blender/export_glb.py)。

### 安装 Blender 插件

使用系统 Python 3.11+ 即可打包确定性的可安装 `.zip`（打包本身不依赖 Blender）：

```sh
# Blender 4.2+ Extension 归档（ZIP 根目录包含 blender_manifest.toml）
python3 tools/blender/export_glb.py --package-addon dist/nsgo_bridge.zip

# Blender 4.0–4.1 传统插件归档（顶层目录为 nsgo_bridge/）
python3 tools/blender/export_glb.py --package-addon dist/nsgo_bridge_legacy.zip --legacy-zip
```

在 Blender 4.2+ 中通过 *Edit → Preferences → Get Extensions → Install from Disk* 安装 `dist/nsgo_bridge.zip`（Blender 4.0–4.1 通过 *Add-ons → Install* 安装 `dist/nsgo_bridge_legacy.zip`），然后在 3D 视口右侧 *N* 面板打开 **NSGo Bridge** 标签页：

- **NSGo Export & Pre-Flight**：导出前自动检查并按需修复公制 `1.0` 单位、`-Y` 向前 / `+Z` 向上约定、负缩放与未应用缩放、反转面朝向、4 骨骼权重上限（`Limit Total (4)` + `Normalize All`）以及 Pose Markers → `action["events"]` 同步，随后将确定性 `.glb` 导出到 `resources/`，按需生成 `.material.yaml` / `.import.yaml` 旁注文件，并可一键执行 `game check`。
- **Colliders**：无需手写 JSON，一键为选中对象添加 `-colonly`、`-boxcolonly`、`-spherecolonly`、`-capsulecolonly` 或 `-convcolonly` 后缀及结构化的 `extras.collider` 自定义属性（形状、是否绘制、触发器、标签、摩擦与弹性）。
- **LOD Chain**：按精度顺序将选中网格重命名为 `<Base>_LOD0`、`<Base>_LOD1`、…，并在主节点写入 `MSFT_screencoverage` 阈值。
- **Sockets**：在当前游标或激活骨骼处创建 `Socket_<Name>`（或 `<Name>-socket`）空物体，自动绑定父对象或 Pose Bone，并写入 `extras.socket`（`name`、`bone`、`tags`）。

### 无头 Blender CLI 与 `.material.yaml` 旁注导出

在本地脚本或 CI 中运行 [`tools/blender/export_glb.py`](../../../tools/blender/export_glb.py)，可导出 `.blend` 场景或批量转换 `.fbx`/`.obj` 源文件到 `resources/`：

```sh
# 导出 .blend 场景，执行预检、生成 .material.yaml/.import.yaml 旁注并运行 game check
blender --background art/hero.blend --python tools/blender/export_glb.py -- \
  --output resources/models/hero.glb --material-yaml --import-yaml --strict --game-check .

# 转换以米为单位制作的 OBJ 道具
blender --background --python tools/blender/export_glb.py -- \
  --input art/barrel.obj --output resources/models/barrel.glb

# 转换以厘米为单位的 Maya / Mixamo FBX（0.01 倍缩放到米）
blender --background --python tools/blender/export_glb.py -- \
  --input art/character.fbx --scale 0.01 --output resources/models/character.glb
```

传入 `--material-yaml` 时，每个活跃的 `Principled BSDF` 材质都会输出严格匹配 `hotreload.ParseMaterial` 的确定性 v1 `.material.yaml` 旁注文件（包含 `version: 1`、`blend`、`cull`、`frontFace`、`depthWrite`、按键排序的 `scalars`、`vec3`/`vec4`、CSS `colors` 以及斜杠分隔的相对 `textures` 路径，且不含任何未知字段）。传入 `--import-yaml` 时，还会在 `.glb` 旁生成关联上述材质的 `.glb.import.yaml`。

在 [NSGo Launcher](https://github.com/nsgo-dev/nsgo-launcher) 中启用 **`kiln-blender-sync`**（*Kiln ↔ Blender 桥接*）插件，即可一键通过 `blender --background <file.blend> --python tools/blender/export_glb.py -- --output <out.glb>` 将 `art/` 下的 `.blend` 文件导出至 `resources/models/` 并自动执行 `game check`。

### 常见源工具差异处理

- **Maya / 3ds Max 的 FBX（厘米 → 米）**：Blender 的 FBX 导入器会读取文件头的 `UnitScaleFactor`，但不少第三方素材文件把 `UnitScaleFactor` 保持为 `1` 却把角色建成了 `180` 个单位高。转换后务必检查包围盒高度（单位为米），必要时传入 `0.01`。
- **Z-up 的 OBJ 文件**（CAD 软件或旧版 3ds Max 导出）：在 `bpy.ops.wm.obj_import(...)` 中传入 `up_axis="Z"`，让 Blender 导入时先转正，再以 `export_yup=True` 导出。
- **Mixamo 多动作 FBX**：先下载一份带蒙皮（`With Skin`）的角色基础文件，再按 `Without Skin` 下载其余动作，把各个 Action 导入同一个 `.blend` 文件并推入 NLA 轨道，最后合并导出为单个 `.glb`。
- **独立检查与优化**：导出后可用 `gltf-transform inspect model.glb` 查看节点树、包围盒与贴图占用，并用 Khronos 官方的 `gltf_validator` 做严格规范校验。

## 压缩几何数据

`game/gltf` 用纯 Go 解码两种常见的 glTF 几何压缩扩展，无需 C++ 或 Wasm 解码器，压缩文件与普通文件一样通过 `gltf.Load` 和 `gltf.LoadFS` 加载：

| 扩展 | 压缩对象 | 常见生成工具 |
| --- | --- | --- |
| `KHR_draco_mesh_compression` | 整个三角形图元：连接关系与量化后的属性 | Blender 导出器（*Data → Compression*）、`gltf-pipeline -d`、`gltf-transform draco` |
| `EXT_meshopt_compression`、`KHR_meshopt_compression` | 单个 buffer view：顶点属性、三角形与索引列表、动画关键帧 | `gltfpack -c`、`gltf-transform meshopt` |
| `KHR_mesh_quantization` | 以整数存储的位置、法线与纹理坐标，通常与 meshopt 搭配 | `gltfpack`、`gltf-transform quantize` |

各读取接口返回的就是解码后的数据：`Primitive.Positions`、`Indices` 等属性、`ReadVec3` 等函数、动画通道与蒙皮看到的都是未压缩的值。标记为 meshopt 回退的 buffer 不会被读取，因此把未压缩回退数据放在独立可选 `.bin` 中的 `.glb` 在缺少该文件时也能加载。

如何选择：

- **Draco** 对密集的静态网格压缩率最高，但解码较慢，且可能改变顶点的顺序和数量，因此与未压缩文件对比的工具必须按数值而非索引匹配。量化有损：Blender 默认 14 位的位置精度足以应付道具，大型网格请检查近景效果。
- **meshopt** 解码快得多，保持顶点顺序，还能压缩动画数据，适合蒙皮角色和由大量小网格组成的场景。它的滤波器（octahedral、quaternion、exponential、color）有损；不加滤波器的属性流、三角形流和索引流无损。

两种解码器在分配之前，就把输出和工作内存与未压缩数据计入同一份单次加载预算（默认 `gltf.DefaultMaxDecodedBytes`，即 128 MiB），因此声明了巨大数量或大量宽属性的小数据流会立即失败；格式错误的数据流返回错误而不会 panic。加载大型受信任资产时，可通过 `gltf.LoadWithOptions` 或 `gltf.LoadFSWithOptions` 传入 `gltf.LoadOptions{MaxDecodedBytes: ...}` 调高上限。`EXT_meshopt_compression` 文件只能使用该扩展定义的内容：属性编码第 0 版，且不能用 `COLOR` 过滤器。不受支持的必需扩展在加载时会被拒绝。

要写出 meshopt，可把 `.glb` 交给 `gltf.CompressGLB`，或在 `scenemodel.ExportOptions` 中设置 `Meshopt`。它像 `gltfpack -c` 一样按 accessor 选择编码与滤波器：位置保留浮点数并落在共享指数网格上，法线与切线改为 octahedral 归一化整数（同时加入 `KHR_mesh_quantization`），旋转关键帧使用 quaternion 滤波器，三角形列表使用三角形编码，其余数据使用无损属性编码。`MeshoptOptions` 设置各滤波器的位数，并在更多查看器支持的 `EXT_meshopt_compression` 与使用更紧凑的属性编码第 1 版的 `KHR_meshopt_compression` 之间选择。输出在所有架构上逐字节一致；未压缩数据移入一个不含字节的回退 buffer，因此文件需要支持 meshopt 的读取器。设置 `Lossless` 则逐字节保留每个 accessor：浮点数据只用属性编码，不加入 `KHR_mesh_quantization`，滤波器或三角形编码只在能原样还原的 view 上保留。使用 `KHR_meshopt_compression` 时，归一化整数顶点颜色使用 color 滤波器。自行压缩 buffer view 的工具可以调用 `game/pkg/gltf/meshopt` 中的同一组编码器。

`gltf.DecompressGLB` 执行相反的操作：对压缩数据流位于 BIN 块中的任何 meshopt `.glb`（例如 gltfpack 的输出），它把每个压缩的 bufferView 解码到 BIN 块中，去掉压缩数据流、回退 buffer 和该扩展，其余 JSON 值保持原样，因此直接读取或修改 GLB JSON 与 bufferView 的工具看到的是普通数据。

## 纹理变换与材质变体

`game/gltf` 同时支持 `KHR_texture_transform` 和 `KHR_materials_variants`（无论出现在 `extensionsUsed` 还是 `extensionsRequired` 中）：

- **`KHR_texture_transform`**：会在所有 PBR 与材质扩展贴图槽位（`BaseColorTexture`、`MetallicRoughnessTexture`、`NormalTexture`、`OcclusionTexture`、`EmissiveTexture`、`Clearcoat.Texture`、`Clearcoat.RoughnessTexture`、`Clearcoat.NormalTexture`、`Transmission.Texture`，以及 `Sheen`、`DiffuseTransmission` 与 `Volume` 的贴图）上解析到 `TextureRef.Transform`（`*TextureTransform`）。
  - 默认值严格遵循 Khronos 规范（`offset: [0, 0]`、`rotation: 0`、`scale: [1, 1]`），并在 glTF UV 空间（`+U` 向右、`+V` 向下、正角度逆时针）中按精确的 `T * R * S` 顺序生效，可通过 `TextureTransform.Apply`、`TextureTransform.ApplyUV`、`TextureTransform.Matrix` 或 `TextureRef.ApplyUV` 计算。
  - 当 `KHR_texture_transform.texCoord` 存在时，`TextureRef.EffectiveTexCoord()` 会返回覆盖后的 UV 通道索引，而非 `TextureRef.TexCoord`。
  - `Primitive.TexCoords` 保存从 `TEXCOORD_0` 起到第一个缺失之前的所有 UV 套；`Document.PrimitiveTexCoords(prim, set)` 会直接返回已加载的 UV 套，并按需解码断档之后的 UV 套；`Document.TransformTexCoords(prim, ref, out)` 可将图元对应贴图槽位变换后的 UV 写入可复用的切片中。
  - 加载时会拒绝格式错误的变换（非对象载荷、长度不为 2 的 `offset`/`scale`、非有限数值、负值或非整数 `texCoord`），并返回带位置信息的 `*loaderr.Error`。
- **`KHR_materials_variants`**：顶层变体列表加载到 `Document.Variants`（`[]MaterialVariant`），逐图元映射加载到 `Primitive.VariantMappings`（`map[int]int`）。
  - 可用 `Document.VariantIndex(name)` 按名称查找变体索引，并通过 `Document.MaterialForPrimitive(prim, variantIndex)`、`Document.MaterialForVariant(prim, name)`、`Document.MeshMaterials(meshIndex, variantIndex)` 和 `Document.ResolveVariantMaterials(variantIndex)` 解析材质，且不修改 `Primitive.Material`。未映射的图元或越界/负值变体会自动回退到 `Primitive.Material`。
  - 加载时严格校验规范约束：`variants` 与 `mappings` 均须非空、每个变体必须有 `name`、材质与变体索引须在有效范围内，且同一图元上每个变体索引最多映射一次。

## GPU 实例化

带 `EXT_mesh_gpu_instancing` 的节点会把 TRANSLATION、ROTATION 和 SCALE 读入 `Node.Instances`，以 `_` 开头的属性作为自定义属性，并成为一个 `scenemodel.Drawable`，`Renderer` 按每个图元一次绘制调用画出其 `Instances`，并用 `_COLOR` 属性为每个副本着色。所有副本共用该 drawable 的变形权重。拾取和包围盒按这些权重覆盖所有副本，`ExportGLB` 会写回该扩展。实例化部件不投射阴影，不使用顶点色、法线贴图、光照贴图、更粗的 LOD 和自定义着色器，实例化节点也不能带蒙皮。

## 材质扩展

`game/gltf` 接受出现在 `extensionsUsed` 与 `extensionsRequired` 中的十五个材质扩展：

- **`KHR_materials_unlit`**：设置 `Material.Unlit`。
- **`KHR_materials_emissive_strength`**：`Material.EmissiveStrength()` 返回 `EmissiveFactor` 的倍率；扩展或其 `emissiveStrength` 省略时为 1，载荷不是对象或数值不是 >= 0 的有限数时返回错误。
- **`KHR_materials_ior`**：`Material.IOR()` 返回电介质折射率（默认 `1.5`，接受 `0` 或 `>= 1` 的有限数）。
- **`KHR_materials_clearcoat`**：解析到 `Material.Clearcoat`（`*Clearcoat`），包含 `Factor`、`RoughnessFactor`、`Texture`、`RoughnessTexture` 与 `NormalTexture`（完整支持 `Scale`、`TexCoord` 与 `KHR_texture_transform`），加载时拒绝越界因子或无效贴图引用。
- **`KHR_materials_transmission`**：解析到 `Material.Transmission`（`*Transmission`），包含 `Factor` 与 `Texture`（完整支持 `TexCoord` 与 `KHR_texture_transform`），加载时拒绝越界因子或无效贴图引用。
- **`KHR_materials_sheen`**：解析到 `Material.Sheen`（`*Sheen`），包含 `ColorFactor`、`RoughnessFactor`、`ColorTexture` 与 `RoughnessTexture`。
- **`KHR_materials_diffuse_transmission`**：解析到 `Material.DiffuseTransmission`（`*DiffuseTransmission`），包含 `Factor`、`ColorFactor`（默认白色）、`Texture` 与 `ColorTexture`。
- **`KHR_materials_volume`**：解析到 `Material.Volume`（`*Volume`），包含 `ThicknessFactor`、`ThicknessTexture`、`AttenuationDistance`（默认 `+Inf`）与 `AttenuationColor`。构建场景时，体积参数保存在 `scenemodel.Material.Volume`，贴图保存在 `ThicknessTexture`。即使没有漫透射，导出 GLB 时也会保留这些数据。
- **`KHR_materials_specular`**：解析到 `Material.Specular`（`*Specular`），包含 `Factor`（默认 1）、`ColorFactor`（默认白色，通道可以大于 1）、`Texture` 与 `ColorTexture`。
- **`KHR_materials_anisotropy`**：解析到 `Material.Anisotropy`（`*Anisotropy`），包含 `Strength`、`Rotation`（弧度）与 `Texture`。构建场景时，`Strength` 与 `Rotation` 作为 `scenemodel.Material.Anisotropy` 绘制，各向异性部件会获得切线；渲染器不采样该贴图。
- **`KHR_materials_iridescence`**：解析到 `Material.Iridescence`（`*Iridescence`），包含 `Factor`、`IOR`（默认 1.3）、`ThicknessMinimum` 与 `ThicknessMaximum`（默认 100 与 400 纳米）、`Texture` 与 `ThicknessTexture`。
- **`KHR_materials_dispersion`**：解析到 `Material.Dispersion`（`*Dispersion`），包含 `Dispersion`。
- **`KHR_materials_displacement`**（尚无正式规范的草案）：解析到 `Material.Displacement`（`*Displacement`），包含 `Factor`（默认 1）、`Offset` 与 `Texture`，贴图的红色通道让表面沿法线移动 `红 × Factor + Offset`。只有 `lightbake.RenderCamera` 会置换几何体；没有贴图时该扩展不起作用，`ExportGLB` 也不会写出它。
- **`KHR_materials_pbrSpecularGlossiness`**（已归档，常见于 2021 年以前导出的模型）：没有 `pbrMetallicRoughness` 的材质在加载时按 Babylon.js 的近似转换为金属度-粗糙度：`diffuseTexture` 成为 `BaseColorTexture`，粗糙度为 `1 - glossiness`，金属度与基础色由漫反射色和镜面色求解。`specularGlossinessTexture` 以其平均镜面色和光泽度计入这些因子，而不是作为贴图使用。`Material.ConvertedFrom` 记录该扩展名，供工具报告这次转换。
- **`VRMC_materials_mtoon`**（VRM 1.0，`specVersion: "1.0"`）：解析到 `Material.MToon`（`*MToon`），完整包含 `TransparentWithZWrite`、`RenderQueueOffsetNumber`（`[-9, 9]`）、`ShadeColorFactor`、`ShadeMultiplyTexture`、`ShadingShiftFactor`、`ShadingShiftTexture`（`TextureRef` 与 `Scale`）、`ShadingToonyFactor`（默认 `0.9`）、`GIEqualizationFactor`（默认 `0.9`）、`MatcapFactor`（默认 `[1, 1, 1]`）、`MatcapTexture`、`ParametricRimColorFactor`、`ParametricRimFresnelPowerFactor`（默认 `5.0`）、`ParametricRimLiftFactor`、`RimMultiplyTexture`、`RimLightingMixFactor`（默认 `1.0`）、`OutlineWidthMode`（`"none"`、`"worldCoordinates"`、`"screenCoordinates"`）、`OutlineWidthFactor`、`OutlineWidthMultiplyTexture`、`OutlineColorFactor`、`OutlineLightingMixFactor`（默认 `1.0`）、`UVAnimationMaskTexture`、`UVAnimationScrollXSpeedFactor`、`UVAnimationScrollYSpeedFactor` 与 `UVAnimationRotationSpeedFactor`。当 `scenemodel.Build` 构建未设置对象级 `material` 覆盖的 glTF 或 `.vrm` 模型时，每个 MToon 材质会按 `MaterialToon` 导入（与 `KHR_materials_unlit` 并存时优先采用 MToon），并在 GPU 上完整求值上述贴图与参数。

`scenemodel.Renderer` 在受光部件上绘制镜面反射与虹彩（[scenemodel](scenemodel.md)），暂不绘制色散；构建的场景把它们保存在 `scenemodel.Material` 中，导出 GLB 时连同贴图写回全部四个扩展。

## 烘焙光照贴图

在 Blender（或其他烘焙工具）中把光照烘焙到第二套 UV，导出为 `TEXCOORD_1`，并在材质上用 `MOZ_lightmap`（Hubs Blender 插件写出的格式）、`EXT_lightmap` 或 `extras.lightmap` 对象指向烘焙贴图。两个扩展出现在 `extensionsUsed` 和 `extensionsRequired` 中都会被接受。

- `Document.MaterialLightmap(materialIndex)` 返回 `*LightmapRef`（材质没有光照贴图时为 nil），包含贴图、`Intensity`、`Encoding` 提示（`linear`、`srgb`、`rgbm`、`rgbd`）、`RGBMMaxRange` 以及图集的 `UVScale` / `UVOffset`。
- `UVScale` / `UVOffset` 是唯一生效的图集变换，来源按优先级从低到高依次为：光照贴图 `KHR_texture_transform` 的 scale 与 offset、`scaleOffset` 字段 `[sx, sy, ox, oy]`、单独的 `uvScale` / `uvOffset` 字段。带旋转的光照贴图变换会被拒绝。该变换不会留在 `LightmapRef.Texture.Transform` 中（那里只保留 `texCoord` 覆盖），因此对它调用 `TransformTexCoords` 不会把图集变换应用两次。
- `Document.LightmapTexCoords(prim, ref)` 返回光照贴图所用的 UV，缺少 `TEXCOORD_1` 时回退到 `TEXCOORD_0`，两者都没有时返回错误。

绘制方式见 [render3d](render3d.md#烘焙光照贴图lightmapmeshlightmaprenderer)。

## 变形目标

`game/gltf` 解码 glTF 2.0 变形目标（`POSITION`、`NORMAL`、`TANGENT` 位移增量，支持稀疏访问器）、默认 `mesh.weights` 与 `node.weights`，以及 `weights` 权重动画通道（`STEP`、`LINEAR`、`CUBICSPLINE`）。在 Blender 中通过网格的 **Shape Keys**（形态键）制作变形目标，在 Action 中为其 *Value* 滑块打关键帧，并在 glTF 2.0 导出器中启用 *Data → Shape Keys*（按需勾选 *Shape Key Normals* 和 *Shape Key Tangents*）。

运行时复用权重切片与 `MorphResult`，即可在每帧零分配地求值变形目标：

```go
weights := gltf.ResolveWeights(doc, nodeIdx) // node.Weights > mesh.Weights > 全零
var morphed gltf.MorphResult

// 每帧：
if sampled, ok := gltf.SampleMorphWeights(doc.Animations[0], nodeIdx, animTime, weights); ok {
	weights = sampled
}
gltf.ApplyMorphWeights(prim, weights, &morphed)
// morphed.Positions、morphed.Normals（已重归一化）、morphed.Tangents（XYZ 重归一化、保留 W 手性）、morphed.Bounds
```

- `ResolveWeights` 与 `ResolveWeightsInto` 按 glTF 2.0 优先级解析权重（`node.Weights` 覆盖 `mesh.Weights`；缺省时返回与图元变形目标数量一致的零值切片）。
- `Mesh.TargetNames` 返回网格 `extras.targetNames` 中的目标名（Blender 导出器按形态键名写入），网格没有时返回 nil。场景对象的 [`morphWeights`](scenemodel.md) 按这些名字查找目标。
- `SampleMorphWeights` 按每个关键帧解包 `N` 个目标权重（`CUBICSPLINE` 按 `[inTangent, value, outTangent]` 顺序解包每关键帧 `3 * N` 个浮点值），超出关键帧时间范围时钳制到首尾帧。
- `EvaluateMorphTangents` 混合切线的 `XYZ` 增量并重新归一化，同时原样保留 `W` 手性符号，与 `EvaluateMorphPositions` 和 `EvaluateMorphNormals` 配套。
- 如需在 NSGo `gpu.View` 中绘制带动画的变形网格，可将基础图元与变形目标上传到 `render3d.GPUMorphMesh`（见 [`render3d`](render3d.md#变形目标网格morphmeshgpumorphmesh)）。测试套件使用 Khronos `AnimatedMorphCube` 示例模型验证了完整动画播放与像素回读。

## 碰撞节点（`-colonly` 与 `extras.collider`）

在 Blender 中可以直接通过碰撞节点名后缀或自定义属性（`extras.collider`）与视觉网格一起制作关卡碰撞体，并在绘制时自动跳过仅碰撞节点：

| 节点名后缀 | 碰撞形状 | 是否绘制？ |
| --- | --- | --- |
| `-col` / `-colonly` | 三角网格（`ColliderTriMesh`） | 是 / 否 |
| `-boxcol` / `-boxcolonly` | 定向盒体（`ColliderBox`） | 是 / 否 |
| `-spherecol` / `-spherecolonly` | 球体（`ColliderSphere`） | 是 / 否 |
| `-capsulecol` / `-capsulecolonly` | 胶囊体（`ColliderCapsule`） | 是 / 否 |
| `-convcol` / `-convcolonly` | 凸包（`ColliderConvex`） | 是 / 否 |

后缀匹配不区分大小写，并自动兼容 Blender 复制对象时追加的数字后缀（如 `Wall-colonly.001`）。节点也可通过 `extras.collider` 声明碰撞体（支持形状字符串、`true`/`false`，或包含 `shape`/`type`、`draw`/`only`/`visible`、`trigger`、`tag`、`center`、`halfExtents`/`size`、`radius`、`height`、`friction`、`restitution`、`surface`、`layer`、`mask` 的对象），并支持挂在无网格的空节点上。

- **过滤绘制节点**：`scenemodel.Build` 会自动跳过它们；在其他地方调用 `doc.DrawableNodes()`（或 `doc.SceneDrawableNodes(sceneIdx)` / `node.IsDrawable()`）即可排除 `-colonly` 和 `draw: false` 节点。
- **在场景中使用**：使用该模型、带 `body3d` 且没有 `collider3d` 的场景对象会由这些节点得到形状，因此凸分解得到的多个 `-convcolonly` 凸包作为一个复合刚体一起运动（[详见](physics3d.md#在场景文件中编写物理)）。
- **逐骨骼命中盒**：挂在蒙皮关节下的碰撞节点（例如每段肢体一个 `<bone>-capsulecolonly` 胶囊体）不并入该刚体。`scenemodel.BuildPhysics` 为每个这样的关节建一个运动学触发器刚体，在每次 `Step`（或 `SyncHitboxes`）时跟随关节的动画世界变换，列在 `Physics.Hitboxes` 中，标签为节点路径 `<objectID>/<bone>`，因此射线检测报告的是肢体绘制所在的位置，而不是绑定姿势中的位置。命中盒是触发器，不会推动角色自身的刚体。
- **读取元数据或创建物理碰撞体**：调用 `doc.ColliderNodes()` / `gltf.ParseNodeCollider(node)` 读取原始标注，或直接传给 [`physics3dgltf.AddColliders`](physics3d.md#gltfgridmap-与高度图碰撞体)。

## 挂点空物体（`Socket_*`、`-socket` 与 `extras.socket`）

在 Blender 中可直接用空物体制作武器挂点、枪口、特效发射点与相机锚点，支持命名约定（`Socket_<Name>` 前缀或 `<Name>-socket` 后缀，不区分大小写且兼容 `.001` 复制编号）以及显式 `extras.socket` 自定义属性（`true`、`"<Name>"` 或 `{"name": "...", "bone": "...", "tags": ["weapon", "right_hand"], "offset": [x,y,z], "rotation": [x,y,z,w], "scale": [x,y,z]}`）。

- **glTF 节点解析（`pkg/gltf`）**：调用 `doc.SocketNodes()`（按节点索引确定性排序）与 `doc.IsSocketNode(nodeIndex)` 获取 `gltf.NodeSocket` 元数据（规范化 `Name`、`ParentNode`、`BoneName`、`BoneIndex`、`SkinIndex`、排序去重后的 `Tags`、`LocalMatrix` 以及绑定姿势 `WorldMatrix`）。
- **排除出视觉绘制**：与 `-colonly` 碰撞体一致，挂点节点的 `node.IsDrawable()` 返回 `false`，且 `scenemodel.Build` 会将挂点节点及其子级调试辅助网格一并排除在 `Built.Drawables` 之外。
- **实时动画变换追踪（`pkg/scenemodel`）**：`scenemodel.Build` 会填充 `Built.Sockets`。可通过 `built.Socket(name)`（支持规范名或 `"<objectID>/<name>"`）、`built.SocketsByTag(tag)` 以及 `built.SocketWorldTransform(name, modelWorld)` 查询挂点，在使用 `anim3d.Player` 或 `Skin.ApplyPose` 驱动骨架或刚体节点动画后实时获得世界变换矩阵（`modelWorld * animatedParentWorld * socketLocal`）。

## 往返校验示例模型

[占位素材包](placeholder.md)在 [`pkg/placeholder/pack/models/`](../../../pkg/placeholder/pack/models/) 中包含三个极简、字节级确定的 glTF 2.0 示例模型，由 [`pkg/placeholder/internal/samplegltf/`](../../../pkg/placeholder/internal/samplegltf/samplegltf.go) 生成并完成往返校验。与素材包的其他文件一样，它们以 CC0 1.0 贡献到公有领域，可用 `placeholder.Model` 加载。

### 1. 静态二进制木箱（`crate.glb`）

文件：[`models/crate.glb`](../../../pkg/placeholder/pack/models/crate.glb)（1,920 字节，GLB 2.0）

- **几何尺寸**：`1 m × 1 m × 1 m` 立方体，原点位于底面中心（`X ∈ [-0.5, 0.5]`、`Y ∈ [0, 1]`、`Z ∈ [-0.5, 0.5]`），右手系 `+Y` 向上、`-Z` 向前。
- **网格属性**：24 个顶点（每面 4 顶点以保持清晰硬法线）、12 个三角形（36 个 `UNSIGNED_SHORT` 索引）、严格 CCW 外法线绕序，包含带精确 `min`/`max` 的 `POSITION`、单位长度 `NORMAL` 与逐面 `TEXCOORD_0`。
- **材质**：`CrateMaterial`，采用 `pbrMetallicRoughness`（`baseColorFactor: [0.72, 0.52, 0.32, 1]`、`metallicFactor: 0.05`、`roughnessFactor: 0.78`、`doubleSided: false`）。
- **容器布局**：12 字节 GLB 文件头（`glTF` 魔数 `0x46546C67`、版本 `2`、4 字节对齐的总长度）、空格填充的 `JSON` 块（`0x4E4F534A`）以及零字节填充的 `BIN` 块（`0x004E4942`）。

### 2. 蒙皮与动画双骨机械臂（`robot_arm.gltf`）

文件：[`models/robot_arm.gltf`](../../../pkg/placeholder/pack/models/robot_arm.gltf)（内嵌 base64 缓冲区，便于直接阅读 JSON）

- **节点层级**：
  ```text
  ArmRoot (node 0)
  ├─ ArmMesh (node 1: mesh 0, skin 0)
  └─ UpperArm (node 2: 位于 0, 0, 0 的骨骼根节点)
     └─ Forearm (node 3: translation 0, 0.5, 0)
  ```
- **几何与蒙皮**：`0.25 m × 1.0 m × 0.25 m` 分段机械臂（`X ∈ [-0.125, 0.125]`、`Y ∈ [0, 1]`、`Z ∈ [-0.125, 0.125]`），32 个顶点、20 个三角形（60 个索引）。位于 `y = 0.5` 的共用肘部环在两根骨骼间平滑过渡（`JOINTS_0 = [0, 1, 0, 0]`、`WEIGHTS_0 = [0.5, 0.5, 0, 0]`），底部与顶部环分别以 `1.0` 权重绑定到 `UpperArm` 和 `Forearm`。
- **蒙皮定义（`ArmSkin`）**：`joints: [2, 3]`、`skeleton: 2`，`inverseBindMatrices` 依次存放 `UpperArm` 的单位矩阵 `I` 与 `Forearm` 的平移矩阵 `T(0, -0.5, 0)`，精确满足 `worldBind × IBM = I`。
- **动画（`Wave`）**：1.0 秒剪辑（`times = [0, 0.5, 1]`），包含两条 `LINEAR` 四元数旋转通道（`UpperArm` 绕 Z 轴 `+15°`，`Forearm` 绕 Z 轴 `+60°`），以及三条 `extras.events` 事件标记（`0.0 s` 的 `wave_start`、`0.5 s` 的 `wave_apex`、`1.0 s` 的 `wave_end`）。

### 3. 平面着色宝石（`gem.glb`）

文件：[`models/gem.glb`](../../../pkg/placeholder/pack/models/gem.glb)（1,924 字节，GLB 2.0）

- **几何尺寸**：宽 `0.8 m`、高 `1 m` 的六棱双锥，原点位于底部尖端（`Y ∈ [0, 1]`），腰线在 `y = 0.6`，右手系 `+Y` 向上。
- **网格属性**：36 个顶点、12 个三角形，每个面使用独立的 3 个顶点，因此每个面都有自己的单位长度 `NORMAL`，绕序为 CCW 外向。
- **材质**：`GemMaterial`，采用 `pbrMetallicRoughness`（`baseColorFactor: [0.13, 0.77, 0.45, 1]`、`metallicFactor: 0`、`roughnessFactor: 0.2`）。
- **可复现性**：生成器只使用精确舍入的运算，因此在每种架构上都写出相同的字节。

### 运行往返校验测试

[`pkg/placeholder/internal/samplegltf/samplegltf_test.go`](../../../pkg/placeholder/internal/samplegltf/samplegltf_test.go) 会解包已提交的模型并逐项校验：

- GLB 魔数、版本 `2`、4 字节对齐、JSON/BIN 块边界与 BIN 零填充
- 内嵌 data URI 的 base64 解码与缓冲区精确字节长度
- Accessor 对齐、`POSITION` 的 `min`/`max` 边界、单位法线，以及每个三角形的 CCW 外向绕序
- 4 骨骼 `JOINTS_0`/`WEIGHTS_0` 索引范围与每顶点权重之和等于 `1.0`
- `skins` 中每根骨骼精确满足 `worldBind × inverseBindMatrix == Identity`
- 严格递增的动画时间戳、单位旋转四元数与时间范围内的 `extras.events`
- 与确定性 Go 生成器输出的逐字节一致

在仓库根目录运行测试：

```sh
go tool nsgo test ./pkg/placeholder/internal/samplegltf
```

修改生成器后，可用一条命令重新生成并校验已提交的模型：

```sh
go tool nsgo test ./pkg/placeholder/internal/samplegltf -update
```

## 故障排查

| 现象 | 常见原因 | 解决方法 |
| --- | --- | --- |
| 模型过大 100 倍或缩得极小 | 源资产按厘米建模，或对象缩放未应用 | 将 Blender 设为公制（`1.0`），执行 `Ctrl+A → Scale`，或转换 FBX 时传入 `0.01` 缩放 |
| 模型平躺或背对镜头 | 导出未勾选 `+Y Up`，或在 Blender 中朝向了 `+Y` 而非 `-Y` | 在 Blender 中将正面转至 `-Y`，执行 `Ctrl+A → Rotation`，并勾选 **`+Y Up`** |
| 表面透明或里外翻转 | 法线反向，或负缩放（`-1`）导致绕序反转 | 执行 `Ctrl+A → Scale`，打开 *Face Orientation* 视图检查并用 `Shift+N` 重算外法线 |
| 动画播放时模型炸裂或异常拉伸 | 骨骼/网格缩放未应用、单顶点超过 4 根骨骼权重或权重未归一化 | 对网格与骨骼应用缩放，执行 `Limit Total (4)` + `Normalize All`，取消勾选 `Include All Bone Influences` |
| 导出后丢失动画或只剩一条剪辑 | Action 未推入 NLA 轨道，或 IK/约束未烘焙采样 | 把所有 Action 推入 NLA 轨道，*Animation Mode* 设为 `Actions`，并勾选 `Always Sample Animations` |
| 材质发黑、纯白或丢失贴图 | 使用了 Blender 专属程序化节点，或贴图未打包 | 将程序化材质烘焙为 PBR 贴图接入 `Principled BSDF`，并导出为 `.glb` |
| 走路循环播完后角色瞬移回原点 | 原地循环动画里残留了根运动位移 | 原地循环清零 `Root`/`Hips` 水平位移；若使用根运动则在游戏逻辑中消费根骨骼增量 |
| 导出的 glTF 中没有 `extras.events` | 导出时未勾选自定义属性，或属性挂在了 Object 而非 Action 上 | 将事件写入每个 Action 的 `action["events"]`，并在导出时勾选 `Include → Custom Properties` |
| `gltf.Load` 拒绝加载文件 | 导出器写出了规范禁止的数据：索引超出顶点数、属性或变形目标的元素数不一致、顶点数据含 NaN/Inf、`JOINTS_n` 超出蒙皮关节列表、稀疏索引未递增、GLB 含第二个 JSON 块，或 `asset.minVersion` 高于 2.0 | 修正源网格（或重新导出），并用 Khronos `gltf_validator` 检查；错误信息会指出网格、图元和元素 |
| 节点的 `Translation`/`Rotation`/`Scale` 与 `LocalMatrix` 不一致 | 节点的 `matrix` 带有切变，TRS 无法表达，此时 `Node.MatrixNotTRS` 为 true | 使用 `LocalMatrix`，或在 Blender 中应用变换，让节点以普通 TRS 导出 |

### Basis Universal、WebP 纹理与 XMP 元数据

glTF 读取器同时接受出现在 `extensionsUsed` 和 `extensionsRequired` 中的 `KHR_texture_basisu` 与 `EXT_texture_webp`，并对格式错误的源索引返回 `*loaderr.Error`。`Texture.ImageIndex()` 按 `BasisSource`（`KHR_texture_basisu`）优先于 `WebPSource`（`EXT_texture_webp`）优先于核心 PNG/JPEG `Source` 的顺序选择图像。`Document.DecodeImage` 解码 PNG、JPEG 与 WebP 图像（遇到 KTX2 图像时返回指明 `KHR_texture_basisu` 的错误），`Document.ImageKTX2` 返回其 KTX2 字节。`scenemodel`（面向场景模型、`.webp` 贴图与 `.ktx2` 材质文件）以及 `render3d.UploadGLTFMaterials` / `UploadGLTFUnlitMaterial` 均会自动通过 `render3d.LoadKTX2` 上传 `KHR_texture_basisu` 纹理（基础色与自发光槽位使用 sRGB，法线、金属度-粗糙度与遮蔽槽位使用线性空间）。若希望在 `game assets` 打包 GLB 时把模型的 PNG/JPEG 纹理自动转为 UASTC KTX2，请在 `assets.models` 目标或模型的 `.import.yaml` 附属文件中设置 `textureFormat: uastc`；外部贴图还会遵循其自身图片附属文件的 `filter`、`mipmaps` 与 `srgb` 设置。

对于 `KHR_xmp_json_ld` 元数据，`gltf.Load` 会校验根级 `packets` 并解析为 `Document.XMPPackets`（`[]XMPPacket`），同时校验 `asset`、`scenes`、`nodes`、`meshes`、`materials`、`images` 与 `animations` 上的分组索引；可通过 `Document.AssetXMP`、`SceneXMP`、`NodeXMP`、`MeshXMP`、`MaterialXMP`、`ImageXMP` 与 `AnimationXMP` 解析。

模型 sidecar 可以通过 `model.clips`、`model.materials` 与 `model.skipNodes` 声明命名动画切片、循环偏好、材质重映射和要跳过的辅助节点（[文件格式](formats.md#导入设置旁注文件)）。`scenemodel` 会用对应的材质文件绘制每个被映射的 glTF 材质。动画切片和跳过的节点目前只做记录和校验：`game assets` 尚不会切分动画或跳过节点，在此之前请在 Go 中设置循环标志。

要在名称不同的骨架之间共享片段，先用 `anim3d.GuessBoneMap` 为每套骨架生成骨骼映射，审核后作为 `<model>.bonemap.yaml` 放在模型旁边。从 Blender 导出片段包时让骨架处于静止姿态并只选中骨架；目标模型不需要自带动画。过场动画用 `gltfClip`、`gltfSource` 和两份骨骼映射在模型上播放片段包中的片段（[过场动画](cutscene.md)），Go 代码则使用 `anim3d.Retarget` 或 `anim3d.Library`（[3D 动画](anim3d.md)）。

### 弹簧骨骼（`VRMC_springBone`）

`game/gltf` 通过 `doc.SpringBone()` 解析 VRM 1.0 的 `VRMC_springBone` 扩展（`specVersion: "1.0"`，同时支持 `VRMC_springBone_extended_collider` 平面与内部球体/胶囊碰撞体），并在 `extensionsUsed` 和 `extensionsRequired` 中接受这两个扩展。`anim3d.SpringBonesFromGLTF(doc)` 直接从已加载文档构建确定性固定步长的 `anim3d.SpringBones` 模拟器，无需任何中间转换步骤。

- **从 Blender 导出**：使用 Blender 的 VRM 插件以 **VRM 1.0**（`VRMC_springBone` `specVersion: "1.0"`）为目标配置头发、尾巴、耳朵或饰品骨骼链与球体/胶囊/平面碰撞体。每条弹簧链末尾都应保留末端节点，以便最后一节可动骨骼拥有明确的静息长度。
- **不支持的版本**：遇到未知的 `VRMC_springBone` `specVersion` 或旧版 VRM 0.x（`VRM` `secondaryAnimation`）文件时，会返回指明扩展版本的清晰错误；请重新导出为 VRM 1.0，或改在 `*.animgraph.yaml` 的 `springBones` 修改器中列出骨骼链。

### VRM 1.0 虚拟形象（`VRMC_vrm`）

`game/gltf` 通过 `gltf.LoadFS` 与 `gltf.LoadModelFS` 直接读取 `.vrm` 二进制容器，在 `extensionsUsed` 和 `extensionsRequired` 中接受 `VRMC_vrm`（`specVersion: "1.0"`），并将其校验并解析到 `Document.VRM`（`*VRM1`）：

- **元数据（`Meta`）**：许可证 URL、作者、使用权限、商业/修改/再分发条款与经过越界校验的 `ThumbnailImage` 索引。
- **人形骨骼（`Humanoid.HumanBones`）**：经校验的 VRM 1.0 标准骨骼到节点映射（55 根标准骨骼）；可通过 `anim3d.BoneMapFromVRM(doc)` 直接生成重定向骨骼映射。
- **表情（`Expressions.Preset` 与 `Custom`）**：全部 18 种 VRM 1.0 预设表情及自定义表情，包含 `IsBinary`、`OverrideBlink`/`OverrideLookAt`/`OverrideMouth`、变形目标绑定（校验目标索引范围）、材质颜色绑定与纹理变换绑定。
- **视线追踪与第一人称（`LookAt`、`FirstPerson`）**：面向 `bone` 与 `expression` 两种视线模式的头部偏移与内/外/上/下范围曲线，以及逐节点的 `firstPerson.meshAnnotations`（`auto`、`both`、`thirdPersonOnly`、`firstPersonOnly`）。运行时可通过 [`anim3d`](anim3d.md#vrm-10-人形映射表情与视线追踪) 或 [`scenemodel.VRMController`](scenemodel.md#vrm-10-虚拟形象控制器vrmcontroller) 驱动。
