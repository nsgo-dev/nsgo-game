---
title: save
description: 带版本的存档槽，支持迁移、备份和自动存档。
group: 核心概念
order: 30
---

`game/save` 将游戏存档槽以带版本号的 JSON 信封存储在 `core.Storage` 或本地目录（如 `cx.DataDir()`）中，支持逐版本数据结构迁移与原子备份恢复。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/save"
```

## 选择存储方式

根据目标平台选择对应的 `Store`：

- **`NewStorageStore(cx.Storage(), prefix, opts...)`**：将每个槽位存入 `core.Storage` 的 `<prefix>.slot.<slot>` 与 `<prefix>.bak.<slot>` 键下，兼容包括 Web 在内的所有平台。
- **`NewFileStore(cx.DataDir(), opts...)`**：将每个槽位保存为目录下的 `<slot>.json` 与 `<slot>.json.bak`，适合桌面端和移动端的较大存档（Web 端 `cx.DataDir()` 为空，应改用 `NewStorageStore`）。
- **`NewStore(backend, opts...)`**：接收任意自定义 `Backend` 实现（例如云存档）。

```go
type Progress struct {
	Level int    `json:"level"`
	Coins int    `json:"coins"`
	Name  string `json:"name"`
}

store := save.NewStorageStore(cx.Storage(), "mygame", save.WithVersion(1))

if err := store.Save("slot1", Progress{Level: 3, Coins: 120, Name: "Hero"}); err != nil {
	return err
}

var p Progress
if err := store.Load("slot1", &p); errors.Is(err, save.ErrNotFound) {
	p = Progress{Level: 1}
} else if err != nil {
	return err
}
```

使用 `store.Exists(slot)`、`store.Slots()`（返回有序槽位名列表）和 `store.Delete(slot)`（先删除备份再删除主存档，中途中断也不会留下让 `Load` 复活该槽位的备份；删除不存在的槽位返回 `nil`）管理存档槽。来自游戏外部的槽位名（例如云端列表）可用 `save.ValidateSlot(name)` 按同样的规则检查后再交给 `Backend`。包装另一个后端的 `Backend`（例如 `liveops.CloudSyncer.Backend()`）可以通过 `Unwrap() Backend` 方法暴露被包装的后端；基于包装器创建的设置存储会把设置保存在与被包装后端完全相同的位置。

## 版本信封与数据迁移

每个槽位都以 `{"version": N, "data": ...}` 信封格式写入。存档结构升级时，提高 `WithVersion(N)` 并通过 `WithMigration`、`WithMigrations` 或 `RegisterMigration` 注册逐级迁移函数（`v -> v+1`）：

```go
store := save.NewFileStore(cx.DataDir(),
	save.WithVersion(2),
	save.WithMigration(1, func(raw json.RawMessage) (json.RawMessage, error) {
		var v1 struct {
			Level int `json:"level"`
			Gold  int `json:"gold"`
		}
		if err := json.Unmarshal(raw, &v1); err != nil {
			return nil, err
		}
		return json.Marshal(Progress{
			Level: v1.Level,
			Coins: v1.Gold, // 字段重命名
			Name:  "Adventurer",
		})
	}),
)
```

`Load` 读取到旧版本存档时，会按 `1 -> 2 -> 3 ...` 逐步迁移 JSON，再反序列化到 `dst`。`Load` 不会把迁移结果写回，因此在该槽位再次保存之前，每次 `Load` 都会重新运行迁移：每个迁移函数都必须是只依赖输入的纯函数，每次运行结果相同。

信封中出现 `version`、`data` 与可选的 `header` 对象（见[槽位摘要](#槽位摘要)）以外的字段，或任一字段重复出现，均视为 `ErrCorrupt`。`save.EnvelopeVersion(payload)` 可以在不解码正文的情况下读取存档信封的模式版本（包括较新构建写入、带有额外未知字段的信封）。

搭配 `liveops.CloudSyncer` 跨设备同步槽位时，请将存储的 `Version` 传入 `CloudSyncOptions.SaveVersion`。在把云端副本写入本地之前，同步器会检查 `save.EnvelopeVersion`；若云端副本版本更新，它会保持本地槽位不变，并报告 `liveops.OutcomeNeedsUpdate`（附带 `LocalVersion` 和 `CloudVersion`），让游戏提示玩家更新，而不是把会导致 `Load` 返回 `ErrFutureVersion` 的未来版本信封写入本地、进而冒险让新存档覆盖云端副本。详见 [cloudsave](cloudsave.md#混合客户端版本)。

可用 `errors.Is` 判断的哨兵错误：

| 错误 | 含义 |
| --- | --- |
| `ErrNotFound` | 指定槽位既无主存档也无备份。 |
| `ErrInvalidSlot` | 槽位名为空或包含不安全的路径/键字符。 |
| `ErrFutureVersion` | 存档版本号高于当前 `Store.Version`。 |
| `ErrMissingMigration` | 缺少升级到 `Store.Version` 所需的迁移步骤。 |
| `ErrCorrupt` | 存储内容无效，例如信封格式错误或数据的 JSON 类型不符。 |

如果游戏能直接从 JSON 正文判断存档损坏，可使用 `save.WithPayloadValidator`。校验器在迁移前接收原始模式版本和 `data` 正文，对无效数据返回错误。主存档被拒绝时可回退到备份。内置后端在保存前也用这个校验器检查原有副本，避免游戏拒绝的主存档替换可用备份。如果两个副本都未通过校验，下次保存会先留存损坏的主档，再写入新副本。重新打开存储时请注册同一个校验器。校验器须支持并发调用，并保持输入内容原样。

[Spark Slide 模板](template-puzzle2d.md#保存进度)在收到 `ErrNotFound` 时从零星级开始。遇到其他读取错误时，游戏会在本次游玩中保留原有进度槽位，并在内存中记录新获得的星级。存档格式版本较新时会提示玩家更新游戏。如果写入失败，玩家可以重试保存目前获得的星级。

## 发布后变更内容

存档模式版本描述的是游戏自己存档数据的形状：新增或重命名字段时用 `Migration` 转换旧 JSON。重命名或停用内容则是另一类问题：存档字段与各包的快照形状不变，变的只是其中的物品、任务或目标 ID。[inventory](inventory.md#发布后变更内容) 目录与 [quest](quest.md#发布后变更内容) 任务书在各自的 version 2 格式中用 `renamed` 与 `retired` 两节声明这些变化，两个包的 `RestoreContent` 与 `SavePartContent` 方法在读取时应用声明，因此背包里装着已删除物品、任务日志里记着已删除任务的玩家仍能读取自己的存档。

优先声明内容变化而不是写迁移：每个物品、任务或目标只需一行配置，不必提高存档版本，返回的 `RestoreReport` 还能让游戏发放声明的退款、发放因调低计数而完成的任务奖励，或显示提示。结构性变化仍应保留 `Migration`，例如重命名存档字段、新增快照字段，或声明无法表达的内容变化（例如新增前置条件）。

## 槽位摘要

读档界面要为每个槽位显示章节、地点或游戏时长。`SaveWithHeader(slot, header, value)` 把游戏自定义的小型摘要与数据写在同一个信封里，即 `{"version": N, "header": {...}, "data": ...}`；`Headers()` 以槽位名为键返回每个槽位的摘要原始 JSON，不会把任何槽位的数据反序列化为 Go 值：

```go
type SlotSummary struct {
	Chapter string `json:"chapter"`
	PlayMin int    `json:"playMin"`
}

if err := store.SaveWithHeader("slot1", SlotSummary{Chapter: "Harbor", PlayMin: 42}, progress); err != nil {
	return err
}

headers, err := store.Headers()
if err != nil {
	return err
}
for slot, raw := range headers {
	var sum SlotSummary
	if json.Unmarshal(raw, &sum) == nil {
		fmt.Println(slot, sum.Chapter, sum.PlayMin)
	}
}
```

摘要必须编码为 JSON 对象。摘要与数据是同一次写入，二者不会不一致；备份副本保留上一次的摘要和上一次的数据：主副本损坏时，`Headers` 从 `Load` 会回退到的那份副本读取摘要。`Load` 忽略摘要。用 `Save` 写入的槽位、或早于摘要功能的构建写入的槽位没有摘要，不会出现在结果中（`Slots` 仍会列出它），没有任何有效副本的槽位也不会出现。`Headers` 会读取每个槽位的整个信封，所以摘要要保持小巧，缩略图等图像数据请放在摘要之外。

早于摘要功能的构建会把带摘要的信封读作 `ErrCorrupt` 并回退到备份，因此可能降级的游戏不要在同一个模式版本中开始写入摘要。

## 原子写入与备份恢复

`Save` 会先完成 JSON 编码再接触底层存储，因此序列化失败不会破坏原有存档。在替换主存档之前，两种内置后端都会先保留上一次有效存档作为备份：

- **`FileBackend`**：写入同目录临时文件并同步落盘，将原有 `<slot>.json` 保存到 `<slot>.json.bak`，原子重命名临时文件，最后同步目录；目录同步失败会作为写入错误返回，但文件系统本身不支持同步目录时（部分网络挂载和 FUSE 挂载会返回 `EINVAL` 或 `ENOTSUP`）跳过这一步。每个后端的首次写入会清理被中断的写入在一小时前留下的 `.save-*.tmp` 文件。这套不依赖 NSGo 的原子暂存、`.bak` 备份、目录同步与陈旧临时文件清理机制也与专用服务器的 [`gameserver.FileStore`](gameserver.md#持久世界自动存档) 共享。
- **`StorageBackend`**：先写入备份键再更新主键，即便遇到 `*core.StorageFullError` 也能保住上一次完好存档。

调用 `Load` 时，若主存档缺失、不可读或损坏，会自动回退到备份恢复。只有主存档缺失、或根本不是 JSON 对象（为空、被截断或是乱码）时，才会用备份重写主存档。主存档因其他原因读取失败（如权限或 I/O 错误），或者是 `Load` 无法使用的 JSON 对象时，保持原样不动，因为它可能比备份更新。若主存档的版本号高于 `Store.Version`，即使信封里有当前版本不认识的字段，也会直接返回 `ErrFutureVersion`，不会静默回退到旧版本备份。

`store.LoadInfo(slot, &progress, check)` 执行与 `LoadChecked` 相同的读取和可选检查。从备份恢复成功时，`LoadResult.FromBackup` 为 true，`PrimaryErr` 记录主存档无法使用的原因。`BackupTime` 是磁盘备份文件的修改时间，后端无法提供时间戳时为零值。

保存时，如果即将替换的主存档信封格式错误，且备份缺失或格式也错误，内置后端会逐字节保留旧主存档。文件后端使用 `<slot>.json.damaged`，键值后端使用 `<prefix>.damaged.<escaped slot>`（无前缀时为 `damaged.<escaped slot>`）。隔离检查基于信封结构。即使信封结构有效，游戏数据或签名校验仍可能导致读取失败。

内置后端对每次 `Backend.Write` 都执行同样的规则，不只是 `Save`：它们预期写入的是信封，所以直接写入的原始数据永远不会被保留为备份；没有有效备份时，每次写入都会再隔离一份。其他数据也应以信封形式写入：设备设置等设置数据请通过 `NewSettingsStore`（见下文“玩家设置”）写入，它与存档槽位分开保存；槽位数据请通过该后端上的 `Store` 写入。

`store.Damaged()` 按名称排序列出留有隔离副本的槽位。每个槽位保留最近一次隔离的副本，直到新的损坏主存档替换它，或调用 `store.DiscardDamaged(slot)` 删除它。`Slots`、`Exists`、`Delete` 和 `DeleteAll` 只处理普通存档及备份。若无法保留隔离副本，保存会返回错误并保留主存档。

可以向玩家显示以下提示：

- `LoadInfo` 成功且 `FromBackup` 为 true 时，提示「已恢复较早的存档，部分近期进度可能丢失。」
- 保存成功后通过 `Damaged` 确认已保留损坏副本时，提示「存档已损坏。我们保留了一份副本，以便尝试恢复。」
- 保存返回 `ErrStorageFull` 时，提示「存储空间不足。请释放一些空间后重试。」

[roguelike2d 模板](template-roguelike2d.md#恢复存档)会提示哪个槽位从备份恢复，并分别保护无法恢复的槽位。从备份恢复后的首次写入使用游戏自带的校验，防止被拒绝的主存档覆盖可读取的备份。

## 读取错误与检查

关于副本内容的错误是 `*loaderr.Error`（见[错误](errors.md)），它给出副本、在存储的 JSON 中的行号、字段（例如 `data.items[1]`）和修复方法。`FileBackend` 的副本以其文件表示，例如 `saves/slot1.json`，备份为 `saves/slot1.json.bak`；`StorageBackend` 的副本以其存储键表示；自定义 `Backend` 的副本以槽位名表示，备份为 `slot1 (backup)`。上文的哨兵错误仍可用 `errors.Is` 匹配它。

`LoadChecked` 是带有解码后检查的 `Load`。检查拒绝的副本会被视为损坏，因此会尝试备份，备份会解码到调用前 `dst` 的值上，而不是被拒绝的副本留下的值上；所有副本都失败时，`dst` 保持该值；检查返回针对某个字段的 `*loaderr.Error` 时，错误会给出该字段在存储副本中 `data` 之下的行号。`entities.LoadWorld` 就用这种方式检查世界快照：

```go
var snap Progress
err := store.LoadChecked("slot1", &snap, func() error {
	if snap.Level < 1 {
		return loaderr.Errorf("level", "start levels at 1", "level %d is below 1", snap.Level)
	}
	return nil
})
```

`save.DiagnosticError` 将加载和保存结果转换为模板 UI 可用的稳定代码：`ok`、`not_found`、`storage_full`、`future_version`、`missing_migration`、`tampered`、`corrupt` 和 `unknown`。`future_version` 和 `missing_migration` 只能由其他版本的游戏读取，其 `Recoverable` 为 false；`Message` 是供详情视图使用的原始错误，不应作为标题显示。

[cards2d 模板](template-cards2d.md)在任一存档槽返回 `ErrFutureVersion` 时显示本地化提示。玩家可以继续本次游玩，两个存档槽都会保持原样。**存档详情**提供可复制的存档槽诊断信息，以及 `core.App()` 报告的版本和构建号。

写入失败时，**重试保存**会将当前进度重新写入受影响的存档槽。如果存储空间已满，提示会让玩家先腾出空间。牌局结束后，最后一份可继续游玩的牌桌存档会保留，直到本局结果保存成功。

[Pulse Lanes](template-rhythm.md#保存成绩)在启动时无法读取成绩槽位的情况下会保留原有存档，本次游玩仍可记录最佳成绩。如果写入失败，选择**重试保存**可写入目前的最佳通关成绩。提示显示在菜单和结算界面，闯关时保留完整的游玩区域。

[Tap2D](template-tap2d.md#保存最高分)会在本次游玩中保留较新或无法读取的最高分槽位。启动时会把负分视为损坏，以便存储尝试读取备份。写入失败时，玩家可以重试保存内存中最新的最高分。

[rpg2d 模板](template-rpg2d.md#存档与启动错误)会针对存储空间已满、从备份恢复、存档损坏、存档来自更新版本以及其他失败，说明是哪个存档槽以及下一步怎么做，并把存档槽、版本、构建号和原始错误放在**详情**中，可一键复制。数据文件加载失败时，启动画面用一句话说明，并显示版本和构建号，提供**复制详情**和**重试**。

## 玩家设置（`SettingsStore` 与 `AccessibilitySettings`）

`NewDefaultSettingsStore`（`NewFileSettingsStore` / `NewStorageSettingsStore`）在存档槽之外独立保存 `Settings`（包含 `Audio`、`Bindings`、`Display`、`Controls`、`Camera`、`Locale`、`Accessibility`、`Custom`），同样具备版本信封与备份恢复。调用 `store.Subscribe(fn)` 可在每次 `Save`、`Reset` 或 `Delete` 成功时收到通知（`a11y.NewAssistFromSettings` 借此与 `gameui.SettingsMenu` 实时同步字幕、菜单与特效）。

`Controls` 保存各设备的视角灵敏度（倍率，范围 [`MinLookSensitivity`, `MaxLookSensitivity`]，默认 1）、轴反转、摇杆死区（[0, `MaxStickDeadZone`]，默认 0.15，0 表示关闭）、扳机阈值（默认 0.5，供自行读取模拟扳机的游戏使用）和震动强度（[0, 1]，默认 1）。`Camera` 保存以角度计的垂直视野（[`MinFieldOfView`, `MaxFieldOfView`]，默认 90）、镜头摇晃与摆动强度（[0, 1]，默认 1）以及运动模糊开关。加载时两部分都会校验，在它们出现之前写入的设置文件会加载默认值，并通过 `SettingsTargets.ApplyControls` 和 `SettingsTargets.ApplyCamera` 分发。

`AccessibilitySettings` 是无障碍与玩法辅助偏好的唯一数据模型：

- **统一范围与规范名称**：`CaptionScale` 裁剪在 `[MinCaptionScale, MaxCaptionScale]`（`0.5`–`3.0`），`GameSpeed` 裁剪在 `[MinGameSpeed, MaxGameSpeed]`（`0.25`–`2.0`），`ScreenShake` 裁剪在 `[0, 1]`。`NormalizeColorBlindMode` 同时接受 `"none"` 与 `"normal"`（统一规范为 `"none"`），以及 `"protanopia"`、`"deuteranopia"`、`"tritanopia"` 和 `"high-contrast"`（含 `"highcontrast"` / `"high_contrast"`）。
- **辅助字段与旧文件迁移**：提供 `Captions`、`SFXCaptions`、`Caption`（`CaptionSettings`）、`ReduceFlashes`、`Invincibility`、`AutoAim` 与 `HoldToToggle` 强类型字段；加载包含旧版 `Custom["reduce_flashes"]` 的设置文件时会自动迁移到 `Accessibility.ReduceFlashes`。
- **字幕样式与分类型开关（`CaptionSettings`）**：配置 `Background`（`black`、`gray`、`blue`、`white` 或 `#rrggbb`）、`BackgroundOpacity`（`0`–`1`，默认 `0.9`；调用 `SetBackgroundOpacity(0)` 可显式设为透明底）、`TextColor`（`white`、`yellow`、`cyan`、`green`、`black` 或 `#rrggbb`）、`SpeakerColors`（默认 `true`）、`Dialogue`（默认 `true`）、`Chatter`、`Sounds`（通过 `SetSoundCaptions` / `EffectiveSoundCaptions` 与 `SFXCaptions` 保持同步）及 `Size`（`small`、`medium`、`large`、`xlarge`）。
- **跟随系统默认值**：未显式覆盖时，`EffectiveCaptions(env)`、`EffectiveReduceMotion(env)`、`EffectiveHighContrast(env)` 与 `EffectiveCaptionScale(env)` 会跟随系统环境设置；调用 `SetCaptions`、`SetReduceMotion`、`SetHighContrast` 或 `SetCaptionScale` 可记录显式覆盖值（包括 `false` 或 `1.0`），调用对应的 `Clear*` 方法可恢复跟随系统。

## 整局存档注册表（`save.Game`）

无需为每个子系统手写合并结构体和成对的快照/恢复代码，只需把可存档的子系统一次性注册到 `save.Game`，即可一次调用完成整局存档与读档：

```go
saver := save.NewGame()
saver.Register("bag", 1, bag.SavePart())
saver.Register("gear", 1, gear.SavePart())
saver.Register("quests", 1, quests.SavePart())
saver.Register("dialogue", 1, dialogueRunner.Part())
saver.Register("persistence", 1, persistence)
saver.Register("player", 1, save.ValuePart(&player))

if err := saver.Save(store, "slot1"); err != nil {
	return err
}
if err := saver.Load(store, "slot1"); err != nil {
	return err
}
```

- **槽位布局**：`Game.Save` 在 `Store` 信封的 `data` 内写入 `{"parts": {"<name>": {"version": N, "data": ...}}}`，各部件键按确定性顺序写出。
- **内置适配器**：`inventory.Container`、`inventory.Equipment`、`quest.Log`、`stats.Sheet`、`ability.Caster` 与 `entities.World` 提供 `SavePart()`，`flow.Machine[S]`、`flow.EventRunner` 与 `dialogue.Runner` 提供 `Part()`。除 `entities.World` 外，这些适配器都返回 `savepart.Part`，它满足 `save.Part` 而不链接 `pkg/save`，因此无头代码使用这些包时不会引入 NSGo；`flow` 与 `dialogue` 仍保留已弃用的 `SavePart() save.Part`。`save.Persistence` 直接实现了 `save.Part`、`save.StagedPart` 与 `save.Resetter`。
- **自定义部件**：使用 `save.ValuePart(&state)` 包装值指针，使用 `save.FuncPart(saveFn, loadFn, resetFn...)` 包装读写回调，或使用 `save.StagedFuncPart(saveFn, prepareFn, resetFn...)` 实现先校验后提交的两阶段恢复。
- **全有或全无读档**：`Game.Load` 通过 `Store.LoadChecked` 执行，在修改任何运行中状态前先完成所有部件的解码、迁移与校验，再按注册顺序统一提交。内置适配器都实现了 `save.StagedPart`（`PrepareLoad`），失败不会改动任何子系统；普通 `save.Part` 会在提交前拍摄快照，任一部件失败时自动回滚。若主存档在部件校验阶段失败，`Store.LoadChecked` 会自动回退到备份副本。
- **分部件版本、迁移与新增部件**：升级单个部件的结构时，只需提高该部件版本号并传入 `save.WithPartMigration(from, fn)`（或调用 `saver.RegisterMigration(name, from, fn)`）。当旧槽位中缺少新版本才加入的部件时，`Game.Load` 会按顺序使用 `save.WithPartDefault(v)`、调用 `save.Resetter` 的 `ResetState()`（所有内置适配器均已实现），或保持原样。部件版本号高于当前注册版本返回 `ErrFutureVersion`，缺少迁移步骤返回 `ErrMissingMigration`，且均不会静默回退到旧备份。
- **迁移旧版扁平存档与读取摘要**：在 `Store` 级 `save.Migration` 中调用 `save.EncodeParts`，可将旧版扁平结构体无缝迁移为 `Game` 的分部件槽位；使用 `saver.PeekPart(store, slot, "player", &summary)` 可在不改动运行中游戏的情况下读取单个部件（含迁移）用于存档菜单摘要。

## 按场景持久化的对象状态（`save.Persistence`）

`save.Persistence` 按规范化的场景路径与对象 ID 记录对象的持久化状态，包括已销毁标记（`MarkDestroyed` / `IsDestroyed`）、移动后的 2D/3D 位置与旋转（`SetPosition` / `SetPosition3D` / `SetRotation`）、组件字段覆盖（`SetComponentField` / `ComponentField`）、每对象的布尔独立开关（`SetSwitch` / `Switch`）以及每对象变量（`SetVar` / `Var`）。

将其注册到 `save.Game`，并在进入和离开场景时与 `sceneformat` 配合使用：

```go
// 进入场景时：
spawned, err := sceneformat.SpawnEntitiesWith(doc, world, sceneformat.SpawnOptions{
	Components:  reg,
	Persistence: persistence,
	ScenePath:   "scenes/cave.scene.yaml",
})

// 离开场景前：
sceneformat.CapturePersistence(doc, world, spawned, persistence, "scenes/cave.scene.yaml")
```

传给 `CapturePersistence` 的应是从文件解析出的场景本身：它把每个对象与文件中的位置和旋转比较，记录不同的那些；对象回到文件所放的位置后，之前记录的覆盖会被清除。

`sceneformat.ApplyPersistence` 与 `sceneformat.BuildWithPersistence` 会在克隆后的 `SceneDoc` 上应用相同的持久化变更（跳过已销毁对象并清理指向它们的信号连接），不会修改原始已解析的场景文档。`Components` 与 `Vars` 中的整数在 JSON 往返后会保持为 Go `int`，重新加载后仍能通过 `sceneformat.FieldInt` 校验。

## 往返测试辅助（`pkg/save/savetest`）

在测试中使用 `savetest.RoundTrip` 可尽早发现遗漏字段或未能正确恢复的部件：

```go
import "github.com/nsgo-dev/nsgo-game/pkg/save/savetest"

func TestSaveRoundTrip(t *testing.T) {
	g := newTestGame(t)
	// ……推进游戏，使各子系统状态偏离默认值……
	savetest.RoundTrip(t, g.saver, func() *save.Game {
		return newTestGame(t).saver
	})
}
```

传入新鲜实例工厂时，`RoundTrip` 会把 `g` 写入临时存储、加载到全新的 `*save.Game`、校验两边注册的部件名与版本号完全一致，并逐一比对每个部件加载前后的 JSON 状态。省略工厂直接调用 `savetest.RoundTrip(t, g)` 时，会在重新加载前调用所有 `save.Resetter` 部件的 `ResetState()`。

## 防篡改存档槽

创建存储时传入 `save.WithSeal(save.SealOptions{Key: key, Bind: accountID})`，即可在每个存档封套加入 `seal` 字段：对版本号、数据和 `Bind` 计算的 `hmac-sha256:`，JSON 其余部分仍可读、可比较。header 不在 seal 覆盖范围内。密钥应保存在系统钥匙串或 secret 存储中，不能和 JSON 文件放在一起。`Bind` 会让复制到其他账号的存档验证失败。验证不匹配（包括没有 seal 的副本）时返回 `ErrTampered`（同时匹配 `ErrCorrupt`），并沿用备份恢复流程。需要将不匹配副本载入并上报支持数据时，可设置 `OnMismatch: save.SealReport` 和 `Report`。

如果某次更新为此前没有 seal 的存档开启 seal，请设置 `AcceptUnsealed: true`，让这些存档仍能加载；下一次 `Save` 会为它们加上 seal。玩家都用开启 seal 的版本保存过之后再关掉它，因为开启期间，只要删掉 `seal` 字段，编辑过的存档就能加载。

seal 能让随手编辑和复制存档被发现，但挡不住从设备或游戏中读出密钥的人。用真钱购买的内容应由服务器保存。

## 存储空间已满

可用 `errors.Is(err, save.ErrStorageFull)` 在所有存储后端统一显示“释放空间后重试”的提示：`Save` 和 `SettingsStore.Save` 会把 `StorageBackend` 返回的 `*core.StorageFullError` 和 `FileBackend` 遇到的磁盘已满（`ENOSPC`，Windows 上为 `ERROR_DISK_FULL`）包装进它。

## 关闭时的未保存进度

`QuitGuard` 决定关闭窗口、退出或强制关闭时如何处理未保存进度，让桌面、移动端和模板的适配器共用一套策略。`Unsaved` 报告退出会丢失的进度，`Save` 负责写入，`CanSave` 报告普通请求此刻能否不经询问直接保存（总是询问玩家的游戏留空即可，例如退出可能意味着放弃本局的游戏）。`Decide(forced)` 返回：

- `QuitAllow`：没有未保存进度，或强制请求但没有 `Save`，直接关闭。
- `QuitSave`：普通请求，设置了 `Save` 且 `CanSave` 返回 true，先调用 `Save` 再关闭；保存失败时按 `QuitAsk` 询问玩家。
- `QuitAsk`：其余普通请求，询问玩家保存、放弃还是取消。
- `QuitSaveAndAllow`：强制请求（平台正在终止应用，无法等待对话框）且设置了 `Save`，调用 `SaveForced` 尽力保存，即使失败也继续关闭。

`DirtyState` 及其 `CloseDecision` 已弃用：`QuitGuard{Unsaved: ..., CanSave: ..., Save: ...}.Decide(false)` 在 `DirtyState.Decide(saveAvailable)` 返回 `CloseAllow`、`ClosePrompt` 和 `CloseSave` 的情况下分别返回 `QuitAllow`、`QuitAsk` 和 `QuitSave`。

## 迁移注册表

`MigrationRegistry` 会校验相邻的 Schema 步骤，为完整版本范围生成计划，并按顺序执行迁移，同时检查每一步结果是否为有效 JSON。请显式注册内容或存档结构迁移，并保留缺少步骤时的严格拒绝行为。

## 异步存档与槽位摘要

`SaveWithHeader` 把小型 JSON 对象和数据一起写入信封，`Headers` 只读取这些信封而不解码游戏值，因此读档界面可先列出摘要再加载槽位。

`SaveAsync` 在调用方的 goroutine 中序列化数据。使用 `NewFileStore` 时，由工作 goroutine 按槽位顺序处理排队的保存和加载操作，并在完成后调用回调。应用进入后台或关闭时，可调用 `Flush` 等待这些操作完成。

使用 `NewStorageStore` 时，请在拥有该 `core.Storage` 的 Scope 上调用 `SaveAsync` 和 `LoadAsync`。这两个方法都会在返回前完成存储操作并调用回调。将 `StorageBackend` 传给 `NewStore` 时也是如此，包括通过 `Unwrap() Backend` 暴露该后端的包装器。
