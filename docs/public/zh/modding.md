---
title: modding
description: 让玩家安全地为你的游戏添加内容和脚本。
group: 模组
order: 149
---

如果你想为现有游戏编写模组，而非在 Go 中集成模组宿主，请参阅[玩家模组制作指南](modding-for-players.md)。

`game/modding` 基于 NSGo 的 `tsx` 运行时加载并运行按能力沙箱隔离的 TSX/JS 游戏模组，提供 `mod.yaml` 清单校验、支持持久化用户加载顺序的依赖拓扑排序、内容覆盖冲突检查与增量 YAML 补丁合并、故障隔离、持久化启停状态、`"game"` 模块 API、确定性模组工具包生成（`Surface`、`WriteSDK`）、离线检查（`CheckModDir`）、确定性签名 zip 打包与安装（`PackDir`、`PackDirWithOptions`、`Manager.InstallZip`）以及无头 YAML 模组测试（`pkg/modding/modtest`）。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/modding"
```

## 模组、插件与包（#1268）

引擎有三种扩展游戏的方式，它们不能互相替代：

| | 编辑器（Go）插件 | 脚本模组 | 库包 |
| --- | --- | --- | --- |
| 用什么写 | Go | TSX | YAML 与媒体文件 |
| 谁来写 | 游戏的开发者、第三方工具作者 | 玩家 | 任何人 |
| 何时加载 | 编译进编辑器程序 | 运行时加载，支持热重载（`Manager.Reload`） | 安装进项目 |
| 信任级别 | 完全信任 | 沙箱隔离，按能力授权 | 不含代码 |
| 平台 | 全部，包括 iOS 和 Web | 原生平台；Web 默认使用不透明源 iframe 隔离（或 `ManagerOptions.WebUnisolated`） | 全部 |
| 扩展编辑器 | 可以 | 以脚本插件（`target: editor`）形式：面板、命令、上下文操作与场景编辑 | 只能启用内置插件 |

编辑器插件是编辑器程序用 `Editor.RegisterPlugin` 注册、项目再在 `game.yaml` 顶层的 `plugins:` 下启用的 `editor.Plugin`；见[编辑器插件](editor.md#编辑器插件492898)。脚本模组是一份 `mod.yaml` 清单加一个 TSX 入口脚本，由 `modding.Manager` 在沙箱中运行，能做什么仅限于清单申请、宿主授予的能力，本页详细说明。库包是 `library.Install` 写入项目并记录在 `game.yaml` 中的一组文件；见[资源与插件库](library.md)。包不得包含 Go 源码或模块文件（`.go`、`go.mod` 等都会被拒绝），所以插件包只引用 `game.yaml` 的 `plugins:` 中已列出的插件（由 `game plugin add` 添加），从不携带它们的代码。

该选哪一种？

- 给编辑器加新的面板、检查器、视口工具或 3D 操纵杆，或让编辑器按某些组件类型检查场景：用编辑器插件，见[编辑器插件](editor.md#编辑器插件492898)。
- 让玩家在游戏设定的限度内改动已发布的游戏：用脚本模组，见下文。
- 分享精灵图、场景、声音或起步模板：用库包，见[资源与插件库](library.md)。

Go 插件编译进程序而不是在运行时加载，是因为 Go 没有跨平台的运行时加载代码的手段——iOS 和 Web 都不能在运行时加载原生代码——所以插件随它所扩展的编辑器命令一起发布。

## 模组清单（`mod.yaml`）与权限能力

每个模组位于独立目录中，包含 `mod.yaml`（`ModManifest`）和入口脚本（`mod.tsx` 或 `mod.js`），或是版本 2 纯内容模组的一个或多个 `contributes` 目录。[`pkg/modding/testdata/mods/boss-rush/`](../../../pkg/modding/testdata/mods/boss-rush/)（v1 脚本模组）和 [`pkg/modding/testdata/mods/slime-pack/`](../../../pkg/modding/testdata/mods/slime-pack/)（v2 纯内容模组）中的示例模组均由包内测试加载。已发布的 JSON Schema 位于 `https://nsgo.games/schemas/mod.v1.json` 和 `https://nsgo.games/schemas/mod.v2.json`。

```yaml
manifestVersion: 2
id: com.example.boss-rush
name: Boss Rush
version: 1.3.0
author: Example Studio
description: Spawns a slime every five seconds and shows a HUD badge while the rush runs.
entry: mod.tsx
gameVersion: '>=0.2.0'
capabilities: [readState, spawnEntity, emitEvent, ui]
dependencies:
  com.example.core: ^1.0.0
optionalDependencies:
  com.example.music: '>=0.2.0'
conflicts:
  com.example.old-boss: '*'
platforms: [linux, macos, windows]
contributes:
  assets: assets
  scenes: scenes
  l10n: locales
  datatables: tables
```

| 字段 | 必填 | 含义 |
| --- | --- | --- |
| `manifestVersion` | 是 | 文件的格式版本：`1`（`modding.MinManifestVersion`）或 `2`（`modding.ManifestVersion`） |
| `id` | 是 | 由字母、数字、`.`、`-` 和 `_` 组成的唯一 ID，例如 `com.example.boss-rush` |
| `name` | 是 | 便于阅读的名称 |
| `version` | 是 | 模组自身的语义化版本（`MAJOR.MINOR.PATCH[-prerelease][+build]`，可带可选前导 `v`） |
| `author`、`description` | 否 | 自由文本 |
| `target` | 否（v2） | `game`（默认）或 `editor`；后者是编辑器脚本插件（[editor](editor.md#脚本插件1288)），必须有 `entry`，不能声明 `contributes` |
| `entry` | v1 与 `target: editor`：是；v2：声明了 `contributes` 时可选 | 相对模组目录的入口脚本：`.tsx`、`.ts`、`.jsx`、`.js` 或 `.mjs` |
| `gameVersion` | 否 | 对宿主 `ManagerOptions.GameVersion` 的版本约束，例如 `'>=0.2.0'` |
| `capabilities` | 否 | 模组申请的权限能力名称 |
| `dependencies` | 否 | 必填依赖模组 ID 到版本约束的映射，例如 `com.example.core: ^1.0.0` |
| `optionalDependencies` | 否（v2） | 可选依赖模组 ID 到版本约束的映射；对应模组存在时先加载并校验版本，缺席时忽略 |
| `conflicts` | 否（v2） | 互斥模组 ID 到版本约束的映射；任意方向命中版本约束即拒绝同时加载（`ErrConflictingMods`） |
| `platforms` | 否（v2） | 支持的目标平台列表（`macos`、`windows`、`linux`、`ios`、`tvos`、`watchos`、`android`、`harmonyos`、`web`、`miniprogram`、`minigame`）；省略表示全平台 |
| `contributes` | 否（v2） | 相对模组目录的 `/` 分隔内容目录（`assets`、`scenes`、`l10n`、`datatables`）及可选 `l10nMerge` / `datatablesMerge`（`replace` 或 `additive`） |

版本约束支持 `*`、`=`、`>=`、`>`、`<=`、`<`、`^` 和 `~`（或直接写版本号，等价于 `=`），多个条件用空格或逗号连接。子句支持可选前导 `v` 和省略后缀的版本号（`MAJOR` 或 `MAJOR.MINOR`）：`^1.2` 等价于 `>=1.2.0 <2.0.0`，`^0.2` 和 `^0.0` 以下一个次版本为上界，`~1.2` 和 `1.2` 等价于 `>=1.2.0 <1.3.0`，`<=1.2` 等价于 `<1.3.0`，`>1.2` 等价于 `>=1.3.0`。所有比较按纯粹的 SemVer 2.0.0 优先级求值：忽略构建元数据，预发布版本（包括 Go 伪版本）只要落在区间边界内就会匹配（`>=1.0.0` 匹配 `1.1.0-beta`，不匹配 `1.0.0-beta`），而 `<2.0.0`（包括 `^1.0.0` 的上界）会匹配 `2.0.0-alpha`，如需排除可写成 `<2.0.0-0`。以 `>` 或 `*` 开头的值要加引号（`'>=0.2.0'`、`'*'`），因为 YAML 会把值开头的这两个字符分别当作折叠块和别名。

格式是严格的：`ParseManifest` 会拒绝未知或拼错的字段、重复的键、第二个 YAML 文档、未知或重复的权限能力与平台名称、`manifestVersion: 1` 文件中的版本 2 字段，以及缺失、不受支持或没有写成普通整数 `1` 或 `2` 的 `manifestVersion`，统一返回 `ErrInvalidManifest`。`EncodeManifest` 会原样写回读入的 `ManifestVersion`（保证版本 1 文件读写往返逐字节不变），并以唯一的规范形式输出：字段按上表顺序，权限能力按下文顺序，映射（`dependencies`、`optionalDependencies`、`conflicts`）按 ID 的字节序排序，`platforms` 以流式列表按字节序排序。在 Go 代码中构造的 `ModManifest` 可以让 `ManifestVersion` 保持为 0：`Validate` 和 `ResolveOrder` 接受它，`EncodeManifest` 会写出 `manifestVersion: 2`。`Manager` 只读取 `mod.yaml`；仍然只有旧版 `mod.json` 的模组目录会失败并提示改用 `mod.yaml`。

`ResolveOrder` 会把必填 `dependencies` 和已安装的 `optionalDependencies` 都排在依赖方之前（忽略未安装的可选依赖），任意方向命中冲突时返回 `ErrConflictingMods`，并保持按 ID 字典序打破平局。

权限由 `Capability` 位标志控制：`CapReadState`（`readState`）、`CapWriteState`（`writeState`）、`CapSpawnEntity`（`spawnEntity`）、`CapEmitEvent`（`emitEvent`）、`CapUI`（`ui`）、`CapAudio`（`audio`）和 `CapStorage`（`storage`）。超出授权范围的调用会返回 `*PermissionError`，不会导致宿主游戏崩溃。

`mod.yaml` 的 `capabilities` 同样接受带点号的宿主自定义能力名称（`<namespace>.<name>`，由点号分隔的小驼峰分段，例如 `inventory.read` 或 `editor.contextAction`）。内置能力名称解码到 `ModManifest.Capabilities`，带点号的宿主能力名称解码到 `ModManifest.HostCapabilities`，编码时排在内置能力之后并按字节序排序，保证读写往返一致。若模组申请了未在 `ManagerOptions.Capabilities` 中声明的宿主能力，只有该模组会在加载时以 `ErrUnknownCapability` 失败，其余模组仍会正常加载。

没有 `CapStorage` 的模组在启用 `tsx.Sandbox.DisableStorage` 的沙箱中运行，因此 `"nsgo"` 模块的 `Storage` 上的所有方法（`getItem`、`setItem`、`removeItem`、`clear`、`keys`）都会以 `tsx: Storage is disabled for this sandbox` 拒绝，同时 `"game"` 模块的 `storageGet`、`storageSet` 和 `storageRemove` 也会返回 `*PermissionError`。禁用存储不会删除该模组分区中已有的数据，再次授予 `CapStorage` 后仍可读取。

## `"game"` TSX 模块

模组通过导入 `"game"`（`GameModule`）挂载固定步长回调、收发事件、生成预制体、读写受控状态、播放音效、访问隔离存储以及挂载 TSX 界面面板。可用 `modding.WriteGameAPIDTS("game.d.ts")` 为模组作者导出 TypeScript 类型声明。

```tsx
import { Text, View } from "nsgo";
import { onStep, onEvent, spawn, emit, getState, mountPanel, log } from "game";

let elapsed = 0;
let wave = 0;

onStep((dt) => {
  elapsed += dt;
  if (elapsed >= 5) {
    elapsed = 0;
    wave++;
    spawn("slime", 120, 80, { hp: 30 });
    emit("boss-rush:wave", { wave });
  }
});

onEvent("boss_defeated", (payload) => {
  log("Defeated:", payload?.name, "score:", getState("score"));
});

mountPanel("boss-timer", () => (
  <View>
    <Text>Boss Rush Active</Text>
  </View>
), "hud");
```

## 宿主注册的 TSX 模块与自定义能力

游戏和运行时插件可以在 `"game"` 之外暴露自定义类型化 TSX 模块，每个模块由 `ManagerOptions.Capabilities`（`HostCapability`）声明的宿主能力与 `ManagerOptions.Modules`（`ModModule`）门控。[`pkg/modding/testdata/mods/loot-tracker/`](../../../pkg/modding/testdata/mods/loot-tracker/) 中的示例模组展示了申请 `inventory.read` 并导入宿主 `"mygame/inventory"` 模块的完整写法。

```go
mgr := modding.NewManager(cx, modding.ManagerOptions{
	Capabilities: []modding.HostCapability{
		{Name: "inventory.read", Doc: "Read items in the player's inventory"},
		{Name: "inventory.write", Doc: "Add or remove items in the player's inventory"},
	},
	Modules: []modding.ModModule{
		{
			Name:       "mygame/inventory",
			Capability: "inventory.read",
			Doc:        "Read-only inventory queries.",
			Funcs: map[string]any{
				"countItem": func(cx *core.Scope, item string) (int, error) {
					api, err := modding.Caller(cx)
					if err != nil {
						return 0, err
					}
					if err := api.RequireHost("inventory.read", "inventory.countItem"); err != nil {
						return 0, err
					}
					return inv.Count(item), nil
				},
			},
		},
	},
})
```

- `NewManager` 会校验 `Capabilities` 和 `Modules`，拒绝重复的模块名、与 `"game"` 或 NSGo 保留 `"nsgo"` 前缀冲突的模块名、非法的能力名称，以及未声明所需能力的模块。如果在调用 `NewManager` 之前进程中可能已经启动过 TSX 运行时（例如多局会话或测试环境），可在 `init()` 中先调用 `modding.RegisterModule` 向 NSGo 的 TSX 注册表预注册模块签名；之后的每个 `NewManager` 都会独立绑定各自的闭包实现，不会在不同管理器间串扰状态。
- 每个模组的沙箱 `Modules` 白名单包含 `"game"` 以及所有该模组既在 `mod.yaml` 中申请、又获得授权的宿主模块（匹配 `Capability`，或在多权限模块中匹配 `Capabilities` 的任意一项）。因此未授权的 `import` 会在加载阶段立即以清晰错误失败，而不是等到首次调用才报错。
- 宿主模块函数以 `*core.Scope` 作为首个参数（异步函数紧跟在 `context.Context` 之后），通过 `modding.Caller(cx)` 获取调用方模组的 `*ModAPI`，并用 `api.RequireHost(capability, action)` 执行细粒度权限检查；拒绝时返回包装了 `ErrPermission` 与 `core.CodeAccessDenied` 的 `*PermissionError`。
- 可通过 `ManagerOptions.GrantHost` 在全局范围内收窄宿主能力（保持 `nil` 表示不收窄，传入空切片 `[]string{}` 表示拒绝全部宿主能力），并在运行时通过 `Manager.SetHostGrant(id, caps)` 针对单个模组动态收窄。对已加载模组调用 `SetHostGrant` 会从下一次宿主模块调用起立即生效；可通过 `Manager.HostCapabilities()` 读取宿主声明的能力文档、通过 `ModInfo.HostCapabilities` 读取模组当前实际获得的宿主能力。
- 使用 `modding.WriteModAPIDTS(dir, opts)` 可向目录同时写出 `game.d.ts` 与每个宿主模块对应的 `<module>.d.ts`（来自 `tsx.Declarations()`）；仅需 `"game"` 声明时仍可继续使用 `WriteGameAPIDTS`。

### 标准 3D 与 ECS 模块（`pkg/modding/modstd`）

使用 ECS、3D 场景、3D 物理、3D 动画、自定义材质或 AI 黑板的游戏，可从 `github.com/nsgo-dev/nsgo-game/pkg/modding/modstd` 按需接入预置的能力门控宿主模块，而不必让 `pkg/modding` 本身依赖这些包：

| TSX 模块 | 能力 | 接口 |
| --- | --- | --- |
| `game/ecs` | `ecs.read`、`ecs.write` | 基于已注册编解码器组件的 `query`、`codecs`、`alive`、`has`、`get`、`set`、`patch`、`remove`、`destroy`（使用 `"entity:<index>:<generation>"` 句柄） |
| `game/scene3d` | `scene3d.read`、`scene3d.write`、`camera3d.control` | `spawn3d`（位置、欧拉角/四元数旋转、缩放、父节点/插槽、属性）、节点查找、局部/世界 TRS 读写、可见性/启用/图层切换、BVH `raycast`/`raycastFirst`/`querySphere`/`queryAABB`，以及相机 `cameraGet`/`cameraSetPosition`/`cameraLookAt`/`cameraScreenRay`/`cameraWorldToScreen` |
| `game/physics3d` | `physics3d.query`、`physics3d.force` | `raycast`、`raycastFirst`、`findBody`、`getBody`、`applyImpulse`、`applyImpulseAtPoint`、`applyAngularImpulse`、`applyForce`、`applyForceAtPoint` |
| `game/anim3d` | `anim3d.write` | `setFloat`、`getFloat`、`setBool`、`getBool`、`trigger`、`travel`、`currentState` |
| `game/material` | `material.write` | `setFloat`、`setInt`、`setBool`、`setVec2`、`setVec3`、`setVec4`、`setColor`、`setParams`、`paramNames` |
| `game/ai` | `ai.blackboard` | `has`、`kind`、`keys`、`get`、`remove`、`setBool`、`setInt`、`setFloat`、`setString`、`setVec2`、`setVec3`、`setEntity` |

通过 `modstd.AttachOptions(&opts, modstd.Bindings{...})` 或 `modstd.AttachSurface(&surface, modstd.Bindings{...})` 按需挂载任意子集，也可使用 `modstd.ECS`、`modstd.Scene3D`、`modstd.Physics3D`、`modstd.Anim3D`、`modstd.Material`、`modstd.AI` 单独构造模块。`modding.WriteModAPIDTS` 与 `modding.WriteSDK` 会为每个启用的标准模块生成对应的 `<module>.d.ts`，同时完整保留 `game.d.ts` 中的 2D `game.spawn` 接口。

## 在 Go 中管理模组生命周期（`Manager`）

在 NSGo 作用域上创建 `Manager`，通过 `GameBridge` 将模组请求接入你的游戏引擎，从目录或 `io/fs.FS` 发现模组，并在 `gameloop.Loop` 中步进：

```go
mgr := modding.NewManager(cx, modding.ManagerOptions{
	StorageKey:  "mods",
	GameVersion: "0.2.0",
	Bridge: modding.GameBridge{
		OnSpawn: func(req modding.SpawnRequest) (string, error) {
			return world.SpawnPrefab(req.Prefab, req.X, req.Y, req.Props)
		},
		OnPlaySound: func(req modding.SoundRequest) error {
			return audioMgr.Play(req.Name, req.Volume, req.Rate, req.Loop)
		},
	},
})
defer mgr.Close()

if _, err := mgr.Discover("mods"); err != nil {
	return err
}
_ = mgr.LoadAll() // 校验清单、按依赖拓扑顺序加载、隔离单个模组故障

// 在 gameloop.Loop.Update 中：
mgr.Step(dt)

// 在 NSGo 视图树中渲染模组挂载的 HUD 面板：
hudPanels := mgr.PanelsView("hud")
_ = hudPanels
```

运行时可通过 `Enable`、`Disable`、`SetLoadOrder`、`LoadOrder`、`Install`、`InstallFS`、`InstallZip`、`InstallZipReader`、`Uninstall`、`Load`、`Unload`、`Reload`、`SetGrant`、`Interrupt`、`Emit`、`Call`、`Run`、`List`、`Info` 和 `Logs` 管理单个模组。`SetLoadOrder(ids)` 设置相互独立模组的用户加载顺序平局规则（配置 `StorageKey` 时持久化到 `<StorageKey>.loadOrder`），同时始终保持必填 `dependencies` 与已安装 `optionalDependencies` 的硬约束；调整顺序后会立即更新 `Step`、`Emit`、`Panels`、`ContentFS`、`ContentOwner` 和 `ContentConflicts`。无论是在 `onStep`/`onEvent`/`Run` 中同步出错，还是在 `setTimeout`、`setInterval`、`requestAnimationFrame`、`queueMicrotask` 或被拒绝的 `Promise` 中异步抛错、超时或超出内存配额，故障模组都会干净地转入 `StateFailed` 并清理其钩子与 UI 面板，不会影响宿主游戏或其他正常模组。`Run(id, fn)` 像管理器调用模组钩子那样，在已加载模组的沙箱作用域中调用 `fn`，宿主因此可以调用模组交给其宿主模块的回调；panic 或未捕获的抛错只会让该模组失败，`Run` 返回这个错误。模组代码返回的节点在宿主视图树中渲染，宿主若在 `PanelsView` 之外自行挂载这样的节点，须在显示该节点的组件中、返回节点之前调用 `ProvideMod(cx, id)`，其 JSX 渲染时调用的游戏 API 才能找到该模组。

默认情况下，`Manager` 使用面向游戏循环的 `DefaultModLimits`（100 ms `Call` 上限、1 s `CallTotal`、硬化全局对象、4 096 节点、256 定时器、32 MiB 内存），并在 `Manager.Step` 中强制执行 `ManagerOptions.StepBudget`（默认 10 ms）与 `ManagerOptions.StepOverrunLimit`（默认连续超时 3 次），自动以 `ErrStepBudgetExceeded`（包装 `tsx.ErrBudget`）隔离屡次超时的模组。在原生平台上，模组在两次步进之间运行的 JavaScript（例如定时器和事件处理函数）计入后一次步进的预算。`Call` 与步进预算计量的都是墙钟时间：`Call` 用来切断失控的脚本，并立即使其模组失败；繁忙的电脑可能让游戏在一次调用中途停顿超过一帧，因此 `Call` 应远大于 `StepBudget`；`CallTotal` 则应至少为 `Call` 的十倍，因为被 `CallTotal` 终点切断的定时器只会被丢弃并计为一次超时。由于 `nsgo-tsx` 的 `CallTotal` 会限制单次执行的异步工作墙钟寿命——模块加载期间注册的定时器受 `Load`（5 s）约束，钩子或 `Call` 中注册的定时器受 `CallTotal`（1 s）约束——长期周期逻辑应由 `onStep` 驱动（或由宿主将 `Limits.CallTotal` 覆盖为 `0`）。`ModInfo` 暴露 `JSTime`、`LastStepDuration` 与 `BudgetOverruns`，`Manager.Interrupt(id, err)` 可从任意 goroutine 中断运行中的模组，`SandboxCapabilities()` 报告当前目标平台的 `CanInterrupt`、`MemoryQuota` 与 `WebIsolated` 能力。

一个管理器只加载一种宿主的模组，即 `ManagerOptions.Target`：为空时是 `TargetGame`，`TargetEditor` 则用于编辑器的脚本插件，由 `pkg/editor/scriptplugin` 包从 `<project>/editor/plugins/` 加载与热重载，并把按用户记录的能力授权保存在 `editor.yaml` 中（见[脚本插件](editor.md#脚本插件1288)与 `examples/scriptplugin/`）。`target` 指向另一种宿主的模组，在发现、`Install` 和 `Reload` 时以 `ErrWrongTarget` 失败。

`Discover` 与 `DiscoverFS` 会按模组隔离发现阶段的失败，不会因单个损坏模组中断整个目录扫描：清单损坏、缺少入口脚本或 `contributes` 目录、`gameVersion` 不兼容、`target` 指向另一种宿主（`ErrWrongTarget`）、平台不受支持（`ErrUnsupportedPlatform`，按 `ManagerOptions.Platform` 或当前运行平台校验）、ID 重复（两侧均以 `ErrDuplicateMod` 失败）、冲突（两侧均以 `ErrConflictingMods` 失败）、依赖缺失或依赖已失败模组（`ErrModFailed`）以及依赖环，都会在对应 `ModInfo` 上记录 `StateFailed`、`Error` 和 `Dir`（可通过 `List` 和 `Info` 查看），而其余健康模组仍按拓扑加载顺序注册，连同合并后的错误一并返回。

### 内容叠加（`ContentFS`）、冲突检查与增量 YAML 补丁合并

版本 2 模组可以通过 `contributes`（`assets`、`scenes`、`l10n`、`datatables`）提供只读内容目录，既可配合入口脚本，也可省略 `entry` 作为纯内容模组。`Manager.ContentFS()` 返回并发安全的只读 `io/fs.FS`，按加载顺序叠加所有当前已加载模组的 `contributes` 目录，后加载的模组按路径覆盖先加载的模组：

```go
contentFS := mgr.ContentFS()

// 将 assets 子树交给 pkg/assets：
assetsFS, _ := fs.Sub(contentFS, "assets")
assetMgr := assets.NewManager(cx, assets.WithFS(assetsFS))
_ = assetMgr

// 直接读取叠加后的本地化表、场景或数据表：
enYAML, _ := fs.ReadFile(contentFS, "l10n/en.yaml")
_ = enYAML

// 检查路径归属与内容覆盖冲突：
owner, _ := mgr.ContentOwner("assets/sprites/hero.png")
conflicts := mgr.ContentConflicts()
_, _ = owner, conflicts
```

默认情况下，同名文件会整文件替换较低优先级层。如需跨模组合并本地化键（`strings` / `plurals`）或数据表行（`rows`，按 `id` 或 `ManagerOptions.DataTableKeys` 匹配主键）而不互相覆盖，可在模组的 `mod.yaml` 中按层开启（`contributes.l10nMerge: additive`、`contributes.datatablesMerge: additive`），或在宿主全局开启（`ManagerOptions.MergeYAML: true`，单个模组仍可用 `replace` 显式退出）。互不重叠的键与行会干净合并且不产生冲突，而碰撞的键（`strings.<key>`、`plurals.<key>`）、碰撞的行（`rows.<id>`）以及整文件覆盖会由 `Manager.ContentConflicts()` 报告，并在 `game mod check -mods-dir` 中以警告输出。

`ContentFS` 中的路径严格限制在各自模组目录内：路径穿越以及指向模组目录之外的符号链接（相对、绝对或循环链接）会在发现阶段和读取阶段以 `ErrUnsafePath` 拒绝，与 Steam 创意工坊同步的路径边界约束一致。卸载、禁用、调整加载顺序（`SetLoadOrder`）或重载模组后会立即更新 `ContentFS`、`ContentOwner` 和 `ContentConflicts`。

### 签名 `.zip` 压缩包（`PackDirWithOptions` 与 `InstallZip`）

面向 Steam 创意工坊之外的分发渠道，`PackDirWithOptions(src, dst, PackOptions{PrivateKey: key})`（以及 `go tool game mod pack -sign <key-file>`）会生成确定性的 `.zip` 压缩包，并在根目录写入覆盖所有打包文件 SHA-256 摘要及模组 ID 与版本的 Ed25519 签名清单（`mod.sig.json`，`SignatureFile`）。`Manager.InstallZip(zipPath, opts)`（及 `InstallZipReader` / `VerifyZip`）会在解压到 `DestDir` 或载入内存之前强制校验路径边界（拒绝 `../`、绝对路径、反斜杠、盘符、控制字符、符号链接、非常规文件及重复条目，返回 `ErrUnsafePath`）、防 zip 炸弹上限（按实际解压字节强制执行 `MaxFiles`、`MaxFileBytes`、`MaxBytes`，返回 `ErrArchiveTooLarge`）以及 Ed25519 签名校验（`TrustedKeys`、`RequireSignature`，返回 `ErrUnsignedArchive` 或 `ErrInvalidSignature`）。`ParsePrivateKey` 与 `ParsePublicKey` 支持 PKCS#8/PKIX PEM、`ed25519-secret:`/`ed25519:`、十六进制和 Base64 密钥。

`Reload` 会先校验更新后的 `mod.yaml`（语法、ID、游戏版本、平台、文件以及依赖和冲突），再卸载任何内容，因此清单损坏时会返回错误，已加载的版本继续运行。

对已加载的模组调用 `SetGrant` 会立即生效：`"game"` 模块从下一次调用起按新能力检查，收回 `CapUI` 会移除该模组已挂载的面板；当授权改变了沙箱自身执行的 `CapAudio` 或 `CapStorage` 时，模组会被卸载并在按新能力构建的沙箱中重新加载，入口脚本会再次运行。`Close` 卸载所有模组，之后 `Info` 把它们报告为 `StateDiscovered`（或 `StateDisabled`）；模组卸载后，它保留的 `onEvent` 或 `onStep` 取消订阅函数不再有任何作用。

在 Web（`GOOS=js`）上，只要浏览器支持（`SandboxCapabilities().WebIsolated`），模组默认会在带有严格 CSP 与私有 `MessagePort` 桥接的不透明源 `<iframe sandbox="allow-scripts">` 中隔离运行。只有在 JS 宿主无法创建隔离 iframe 时，加载才会以 `ErrWebUnisolated` 失败，除非设置了 `ManagerOptions.WebUnisolated`——该选项会让模组以页面源权限运行（可访问 `XMLHttpRequest`、`WebSocket`、`localStorage`），仅应对完全可信的模组启用。原生平台会在独立原生 VM 中隔离模组并忽略该选项。

## Steam 创意工坊（`Workshop`）

`Workshop` 将 Steamworks `ISteamUGC` 与 `Manager` 衔接，使作者可以发布模组和自定义关卡，已订阅的玩家会自动下载、校验、安装、更新和卸载对应内容。

### 创意工坊元数据（`workshop.yaml`）

发布时会在 `mod.yaml` 同目录下写入确定性的 `workshop.yaml`（`WorkshopMetadata`），保存分配到的 `publishedFileId`，以便后续发布更新同一个创意工坊条目而不是重复创建：

```yaml
version: 1
appId: 480
publishedFileId: 123456789
title: Boss Rush
description: Spawns a slime every five seconds and shows a HUD badge while the rush runs.
tags: [bosses, gameplay]
visibility: public
preview: preview.png
```

| 字段 | 必填 | 含义 |
| --- | --- | --- |
| `version` | 是 | `workshop.yaml` 的格式版本，目前为 `1`（`modding.WorkshopMetadataVersion`） |
| `appId` | 是 | 拥有该创意工坊条目的 Steam 应用 ID |
| `publishedFileId` | 否 | Steam 创意工坊分配的 `PublishedFileID`（首次发布时自动写入） |
| `title`、`description` | 否 | 在创意工坊上覆盖 `mod.yaml` 的 `name` 和 `description` |
| `tags` | 否 | Steam 创意工坊标签（编码时按字节序排序；拒绝空标签或重复标签） |
| `visibility` | 否 | `public`、`friendsOnly`、`private` 或 `unlisted` 之一（默认为 `public`） |
| `preview` | 否 | 相对模组目录的预览图路径（以 `/` 分隔） |

与 `mod.yaml` 相同，`ParseWorkshopMetadata` 会拒绝未知字段、重复键、尾随 YAML 文档、非法可见性/标签/预览图路径，以及缺失或未写成普通整数 `1` 的 `version`，统一返回 `ErrInvalidWorkshopMetadata`。`EncodeWorkshopMetadata` 输出规范的 2 空格缩进 YAML，不包含时间戳或易变字段，读写往返逐字节一致。

### 发布与同步订阅内容

在 macOS、Linux 和 Windows 上使用 `NewSteamWorkshop` 通过 `purego` 动态绑定 `libsteam_api.dylib`、`libsteam_api.so` 或 `steam_api64.dll`（无需 CGo）。当 Steamworks 动态库缺失、Steam 客户端未运行，或在 Web、iOS、Android 等不支持平台上调用时，`NewSteamWorkshop` 会返回 `ErrWorkshopUnavailable`。在测试和离线工具中可使用 `NewMemoryWorkshop`，它在本地目录模拟多用户发布、查询、订阅、下载和更新流程。

将 [`steamworks.Open`](steamworks.md) 返回的共享客户端传入 `SteamWorkshopOptions.Client`：创意工坊会从该客户端的动态库绑定 `ISteamUGC`，通过客户端每帧的回调泵等待 `SteamAPICall_t` 结果和 `ItemInstalled_t`，并且从不调用 `SteamAPI_Init`、`SteamAPI_RunCallbacks` 或 `SteamAPI_Shutdown`；此时 `Close` 也不会关闭 Steamworks。未设置 `Client` 时，`NewSteamWorkshop` 仍像以前一样自行加载并初始化 Steamworks（`LibraryPath`、`SkipInit`），这与已打开的 `steamworks.Client` 冲突。

```go
backend, err := modding.NewSteamWorkshop(modding.SteamWorkshopOptions{})
if err != nil {
	// Steam 未运行时可优雅降级（errors.Is(err, modding.ErrWorkshopUnavailable)）。
	return err
}
defer backend.Close()

ws := modding.NewWorkshop(backend, mgr, modding.WorkshopOptions{
	AppID:    480,
	AutoLoad: true,
})

// 作者端：先校验 mod.yaml，再创建或更新创意工坊条目。
res, err := ws.Publish(ctx, "mods/boss-rush", modding.PublishOptions{
	Tags:       []string{"gameplay", "bosses"},
	Visibility: modding.VisibilityPublic,
	Preview:    "preview.png",
	ChangeNote: "Initial release",
})
if errors.Is(err, modding.ErrWorkshopLegalAgreementRequired) {
	// 条目 ID 已写入 workshop.yaml；提示作者打开 res.LegalAgreementURL 接受协议。
	_ = res.LegalAgreementURL
}

// 玩家端：查询、订阅并将 Manager 与所有已订阅的创意工坊条目同步。
if _, err := ws.SyncSubscribed(ctx); err != nil {
	return err
}
```

- `Publish` 会在创建或更新任何创意工坊条目之前校验 `mod.yaml`、入口脚本、预览图路径和 `workshop.yaml`。如果 Steamworks 要求作者先接受 Steam 创意工坊订户协议，`Publish` 仍会将 `publishedFileId` 写入 `workshop.yaml`，并返回包含 `NeedsLegalAgreement: true` 和 `LegalAgreementURL: WorkshopLegalAgreementURL` 的 `PublishResult` 以及 `ErrWorkshopLegalAgreementRequired` 错误。
- `SyncSubscribed` 会卸载并移除已取消订阅的模组，下载缺失或有更新的条目，校验路径边界（通过 `WorkshopOptions.AllowedRoots` 和逃逸符号链接检查返回 `ErrWorkshopUnsafePath`），并按依赖拓扑顺序安装有效模组，同时隔离单个损坏条目的错误。`InstallSubscribed` 用于按需安装单个已订阅条目。
- 通过 `nsgo-natives.yaml` 打包 Steamworks 动态库、在 macOS 上传入 `SteamWorkshopOptions.LibraryPath` 以及在 Steamworks 合作伙伴门户启用创意工坊的步骤，见[发布到 Steam](steam.md#steam-创意工坊)。

## 为作者提供模组工具包（`Surface`、`WriteSDK`、`modtest` 与 `game mod`）

在 Go 中用 `modding.Surface` 一次性声明游戏向模组开放的接口（带载荷结构的事件、可生成预制体、状态键、音效、UI 插槽、允许的内置能力、自定义宿主能力以及可选 `HostModules`）：

```go
func myGameSurface() modding.Surface {
	return modding.Surface{
		Version:      modding.SurfaceVersion,
		Game:         "Cave Run",
		GameID:       "dev.nsgo.game.examples.caverun",
		GameVersion:  "0.1.0",
		Capabilities: modding.CapAll,
		Events: []modding.EventSpec{
			{
				Name: "gem_collected",
				Doc:  "Fired when the explorer collects a gem.",
				Payload: []modding.FieldSpec{
					{Name: "value", Type: "number"},
					{Name: "score", Type: "number"},
				},
			},
		},
		Prefabs: []modding.PrefabSpec{
			{Name: "gem", Doc: "Collectible cave gem."},
			{Name: "slime", Doc: "Patrolling cave slime."},
		},
		State: []modding.StateKeySpec{
			{Key: "score", Type: "number", Writable: true, Default: 0},
		},
	}
}
```

同一份 `Surface` 可复用于三处：

1. **运行时管理器**：`mgr := modding.NewManager(cx, surface.ManagerOptions(bridge))` 自动套用允许的能力、`GameVersion` 与 `HostModules`。调用 `modding.AttachDevMod(cx, mgr, 250*time.Millisecond)` 后，`go tool game mod run <game> <mod-dir>` 会在文件保存时从磁盘自动热重载模组。
2. **工具包导出**：在 `main()` 开头（`nsgo.Run` 之前）调用 `if handled, err := modding.HandleSDKEnv(surface); handled { ... }`。执行 `go tool game mod sdk -out <dir> <project-dir>` 即可在不打开窗口的情况下生成自包含、确定性的工具包（`modkit.yaml`、定制 `game.d.ts`、宿主 `<module>.d.ts`、`mod.schema.json`、`sample-mod/` 与 `README.md`）。仅需通用四文件起步目录时，仍可使用 `WriteModKit(dir)`。
3. **无头测试（`pkg/modding/modtest`）**：`modtest.New` 与 `modtest.RunFile` 会根据 `modkit.yaml` 构建可记录的模拟 `GameBridge`，让作者用 `go tool game mod test` 运行声明式 `mod.test.yaml` 测试套件，也支持 Go 测试直接断言实体生成、事件发送、状态写入、音效、日志与挂载的 UI 面板。

`examples/caverun` 展示了完整的桌面端集成（通过构建标签在 Web/移动端编译剔除，以保持 WebAssembly 与 Android 包体预算不受影响），CI 也会在每次 PR 中构建并验证其模组工具包产物。面向模组作者的命令行流程（`game mod new`、`check`、`test`、`run`、`pack`）详见[玩家模组制作指南](modding-for-players.md)。

## 可热重载的玩法脚本（`ScriptHost`）

在场景或预制体 YAML 中通过 `script:`（或 `components.script`）为对象挂载沙箱化的 `.ts`、`.tsx` 或 `.js` 玩法脚本，并附带在运行时按脚本导出 `props` 模式校验的类型化属性：

```yaml
- id: guard
  script:
    path: scripts/patrol.tsx
    enabled: true
    props:
      speed: 120.0
      label: guard
```

玩法脚本可导出可选的 `props` 属性模式、生命周期钩子（`onSpawn(ctx)`、`onStep(ctx, dt)`、`onEvent(ctx, name, payload)`、`onDestroy(ctx)`）以及热重载状态交接钩子（`onSaveState(ctx)` -> `onRestoreState(ctx, prev)`）：

```ts
export const props = {
  speed: { type: "number", default: 120, min: 0 },
  label: { type: "string", default: "guard" },
};

export function onSpawn(ctx) {
  ctx.state.steps = 0;
}

export function onStep(ctx, dt) {
  ctx.state.steps += 1;
  const pos = ctx.getPosition();
  ctx.setPosition(pos.x + ctx.props.speed * dt, pos.y);
}

export function onSaveState(ctx) {
  return { steps: ctx.state.steps };
}

export function onRestoreState(ctx, prev) {
  ctx.state.steps = prev ? prev.steps : 0;
}
```

从场景生成实体时绑定脚本，并在 `go tool game dev`（通过 `-scripts` 指定，存在时默认使用 `scripts/`）下监听热重载：

```go
host := modding.NewScriptHost(cx, modding.ScriptHostOptions{
	FS:          scriptFS,
	WatchPrefix: "scripts",
})
_, err := sceneformat.SpawnEntitiesWith(doc, world, sceneformat.SpawnOptions{
	Scripts: host,
})
if err != nil {
	return err
}
if w := hotreload.NewDevScriptWatcher(cx); w != nil {
	w.WatchScripts(host, func(path string, err error) {
		if err != nil {
			log.Printf("script reload %s: %v", path, err)
		}
	})
}
```

- **状态交接与错误隔离**：保存 `.ts`/`.tsx`/`.js` 脚本（或其相对导入的辅助模块）时，宿主会在隔离沙箱中编译候选版本、按新模式校验活跃实体的 `props`、通过 `onSaveState` 采集可 JSON 序列化的状态快照、在保留全部 `entities.Entity` 句柄的前提下调用 `onRestoreState`，并在引擎 goroutine 上原子切换。编译、属性或恢复错误会返回 `*loaderr.Error`，同时保持上一个正常版本持续运行直到修复。
- **发布构建（`-tags release`）**：`hotreload.NewDevScriptWatcher` 返回 `nil`，`Watcher.WatchScripts` 编译为零开销空操作且无任何后台轮询，而 `modding.ScriptHost` 仍可照常执行来自 `embed.FS` 或任意 `fs.FS` 的内置玩法脚本。
