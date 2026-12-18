---
title: inventory
description: 道具目录、背包、网格、装备和重量。
group: 界面与玩法
order: 68
---

`game/inventory` 提供游戏道具：以带版本号的 YAML 定义道具与可选的堆叠实例数据字段，基于格子的堆叠容器，带类型的装备槽，跨容器的原子交换，带版本号的 YAML 合成配方书，支持固定帧推进或借由 [`game/idle`](idle.md) 离线推进的合成队列，以及可经 [`game/save`](save.md) 无损存取的快照。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/inventory"
```

## 道具定义

一个游戏的道具写在一个 YAML 文件里。每个定义都需要 `id`，其余字段可选：

```yaml
version: 1
items:
  - id: potion
    name: items.potion.name
    description: items.potion.description
    icon: asset:icons/potion.png
    maxStack: 20
    tags: [consumable, healing]
    stats:
      heal: 25
      price: 12.5
  - id: iron-helm
    name: items.iron-helm.name
    equip: head
    stats:
      armor: 3
  - id: pickaxe
    equip: tool
    data:
      durability:
        min: 0
        max: 100
        default: 100
      label:
        type: string
  - id: gold-ring
    equip: ring
```

| 字段 | 含义 |
| --- | --- |
| `id` | 唯一 ID，堆叠与存档都引用它；不能含空白或控制字符。 |
| `name`、`description` | 显示文本或 [l10n](l10n.md) 键。 |
| `icon` | 道具图标的资源 URI。 |
| `maxStack` | 一个格子能放多少，范围 1 到 2^30；省略即为 1。 |
| `equip` | 道具适配的装备类别，如 `head` 或 `ring`；省略表示不能装备。 |
| `tags` | 不重复的自由标签；用 `ItemDef.HasTag` 检查（支持按点分层的 [tags](tags.md)）。 |
| `stats` | 有限数值，如伤害、护甲、重量或价格。 |
| `data` | 可选的堆叠实例数据字段声明（`type` 省略为 `"number"`，或设为 `"string"`；数值字段可选有限的 `min`/`max`；可选 `default` 默认值）。 |

`inventory.Parse(data)` 返回 `*Catalog`。目录可以是只含物品的 `version: 1`（`inventory.MinVersion`），或带 `renamed` 与 `retired` 两节的 `version: 2`（`inventory.CurrentVersion`，见[发布后变更内容](#发布后变更内容)）；version 1 目录仍以 version 1 写回，已有文件可以逐字节往返。缺少或不支持的 `version`、未知字段、重复的 ID 或标签、非法堆叠上限、非有限数值、非法 `data` 字段声明以及多余的 YAML 文档都会被拒绝。`Catalog.Encode` 输出确定的 2 空格缩进 YAML（定义保持文件顺序，数值与数据字段名排序，停用条目保持文件顺序），`Parse` 读回后不变，因此编辑器或工具重写文件不会在评审中产生噪音。`inventory.NewCatalog(defs...)` 在代码中构建当前版本的目录，校验规则相同。目录不可变：`Version`、`Item`、`Items`、`Renamed` 与 `Retired` 都返回副本。

## 容器与堆叠实例数据

`Container` 有固定数量的格子；每个格子为空，或放一个 `Stack{Item, Count, Data}`，数量不超过该道具的 `maxStack`。

```go
cat, err := inventory.Parse(itemsYAML)
bag, err := inventory.NewContainer(cat, 24)

left, err := bag.Add("potion", 30) // 先补满已有的药水堆，再填空格；left 是放不下的数量
left, err = bag.AddAt(slot, "potion", 5, nil) // 只放入指定格子，不改动其他格子
left, err = bag.AddWithOptions("potion", 5, inventory.AddOptions{
	CanMerge: func(i int, _ inventory.Stack) bool { return i != slot }, // 拒绝并入指定堆叠
})
err = bag.AddAll("iron-helm", 1)    // 全部放入或一个不放：放不下时返回 ErrFull
err = bag.AddAllWithData("pickaxe", 1, inventory.StackData{
	"durability": inventory.NumberData(37),
	"label":      inventory.StringData("Old Reliable"),
})
err = bag.SetDataField(slot, "durability", inventory.NumberData(36))
err = bag.Remove("potion", 5)       // 从最后一个放药水的格子往前取；不够时返回 ErrNotEnough
n := bag.Count("potion")
room := bag.Room("potion")
```

堆叠实例数据 `Data` 存放 `ItemDef.Data` 中声明的数值（`NumberData`）或字符串（`StringData`）字段。未声明的字段名、类型不匹配、非有限数值或超出 `[min, max]` 范围的值都会返回 `ErrInvalidData`。只有 `Item` 与 `Data` 都相等的堆叠才会合并；数据不同的同种道具绝不合并（例如耐久 37 的镐与耐久 100 的镐、品质 3 的鱼与品质 1 的鱼会保持分格）。需要只放入某一个格子而不影响其他格子时，使用 `AddAt(slot, item, count, data)`（目标格放着不同道具或不同 `Data` 时返回 `ErrSlotOccupied`）。当灵魂绑定等堆叠状态存放在 `StackData` 之外时，可将 `AddOptions{Data, CanMerge}` 传入 `AddWithOptions`、`AddAllWithOptions` 与 `RoomWithOptions`，按格拒绝并入指定堆叠，同时保持其余格子的默认放置规则。

移动道具遵循玩家对网格背包的预期：

| 调用 | 行为 |
| --- | --- |
| `Move(from, to)` / `MoveTo(from, dst, to)` | 目标格为空则连同 `Data` 整堆移入；目标为同一道具且 `Data` 相等则尽量合并，剩余留在原格；目标为不同道具或 `Data` 不同则两堆交换。 |
| `Split(from, to, n)` / `SplitTo(from, dst, to, n)` | 把 `n` 个移到空格（深拷贝 `Data`），或移到 `Data` 相等且能容纳全部 `n` 个的同种道具上；否则返回 `ErrSlotOccupied`。 |
| `Transfer(from, dst)` | 保留 `Data` 按 `AddWithData` 的方式把一堆快速移入另一个容器（只与 `Data` 相等的堆叠合并）；放不下的留在原格。 |
| `RemoveAt(slot, n)` | 从一个格子取出 `n` 个并连同 `Data` 副本返回。 |

`dst` 可以是用同一目录构建的另一个容器（箱子、商店）；目录不同的容器返回 `ErrCatalogMismatch`。任何返回错误的调用都不会改动任何容器。

## 装备

`Equipment` 是一组具名格子，每个格子接受一种类别，多个格子可以共用同一类别：

```go
gear, err := inventory.NewEquipment(cat,
	inventory.EquipSlot{Name: "head", Kind: "head"},
	inventory.EquipSlot{Name: "ring-left", Kind: "ring"},
	inventory.EquipSlot{Name: "ring-right", Kind: "ring"},
)

err = gear.Equip("head", bag, slot) // 从 bag[slot] 连同 Data 取一个道具
err = gear.Unequip("head", bag)
item, ok := gear.Equipped("head")
stack, ok := gear.EquippedStack("head")
```

`Equip` 检查道具的 `equip` 与格子类别一致（否则返回 `ErrNotEquippable`），并从容器格子中取一个道具（保留其 `Data`）。原先装备的道具连同 `Data` 回到容器：取走后格子为空则放回该格，否则放到 `AddAllWithData` 会放的位置。容器放不下时，`Equip` 返回 `ErrFull` 且不做任何改动；`Unequip` 同理。`Equipment.SetData` 与 `Equipment.SetDataField` 可直接更新已装备物品的实例数据（如武器耐久度）。

## 原子交换

`Exchange` 在一个或多个 `From` 容器（如背包加箱子）与 `To` 容器（省略时默认与 `From` 相同）之间执行全有或全无的物品交换：

```go
ex := inventory.Exchange{
	From: []*inventory.Container{bag, chest},
	To:   []*inventory.Container{bag},
	Take: []inventory.Ingredient{
		{Item: "iron-ore", Count: 3},
		{Tag: "item.fuel", Count: 1},
	},
	Give: []inventory.Stack{
		{Item: "iron-bar", Count: 1},
	},
}

plan, err := ex.Plan() // 预演：报告 plan.Missing 与 plan.Unfit，不改动任何容器
if err == nil && plan.OK() {
	_, err = ex.Apply() // 原子提交；返回 ErrNotEnough 或 ErrFull 时所有容器保持原样
}
```

输入可按具体道具 ID（`Item`）或按分层标签（`Tag`，经 `ItemDef.HasTag` 匹配）声明，精确道具输入会先于重叠标签输入被保留。设置 `Exchange.CompareSlots` 可指定优先消耗的堆叠或格子（例如优先消耗耐久度最低的工具）。当产出放不下（`ErrFull`）或原料不足（`ErrNotEnough`）时，`Apply` 不会改动任何容器，返回的 `Plan` 会精确列出缺少的 `Missing` 与放不下的 `Unfit`。

## 合成配方

配方写在带版本号的 YAML 配方书中（`inventory.RecipeFormatVersion = 1`）：

```yaml
version: 1
recipes:
  - id: iron-bar
    name: Iron Bar
    station: station.forge
    time: 5s
    unlock: blueprint.smelting
    inputs:
      - item: iron-ore
        count: 3
      - tag: item.fuel
    outputs:
      - item: iron-bar
```

| 字段 | 含义 |
| --- | --- |
| `id` | 配方书内唯一的配方 ID。 |
| `name`、`description` | 可选的显示名称或 [l10n](l10n.md) 键。 |
| `station` | 可选的工作台标签，经 `tags.MatchesName` 匹配（例如 `station.forge.master` 满足 `station.forge`）；省略表示无需工作台。 |
| `time` | 可选的 Go 时长字符串，如 `5s` 或 `1m30s`；省略表示立即完成。 |
| `unlock` | 可选的解锁键，供游戏判断配方是否已解锁；省略表示默认解锁。 |
| `inputs` | 一条或多条 `Ingredient`，`item` 与 `tag` 二选一，`count` 可选（省略为 1，显式写 `0` 会被拒绝）。 |
| `outputs` | 一条或多条 `RecipeOutput`，指定 `item`、可选 `count`（省略为 1）以及可选堆叠实例 `data`。 |

`inventory.ParseRecipes(data)` 解析并校验配方书（拒绝未知字段、重复 ID、显式零数量或零时长以及多余 YAML 文档），`Book.Encode` 输出规范的 2 空格缩进 YAML 并实现逐字节往返。`Book.ValidateCatalog(cat)` 检查所有引用的道具与产出 `data` 是否符合目录，`Book.ValidateTags(reg)` 经 [`tags.Registry`](tags.md) 检查工作台与输入标签。

在多个容器间查询并执行配方：

```go
book, err := inventory.ParseRecipes(recipesYAML)
craftable := book.Craftable([]*inventory.Container{bag, chest}, "station.forge")
for _, entry := range craftable {
	_ = entry.Recipe.ID
	_ = entry.Times // 结合现有材料与空间可制作的准确次数
}
plan, err := book.Craft("iron-bar", []*inventory.Container{bag, chest}, []*inventory.Container{bag})
```

可用 `Book.CraftableUnlocked(containers, station, unlocked)` 过滤尚未解锁的配方，用 `Book.MaxCrafts` 查询单个配方的最大可做次数，用 `Book.Exchange` 生成可定制的 `Exchange`，也可用 `inventory.Craft(bag, recipe)` 在单个容器上做简单原子合成。

## 合成队列

`Queue` 按先进先出顺序管理带耗时的合成订单：`Enqueue` 时原子扣除原料（并记录精确扣除的堆叠以便 `Cancel` 原子退回），完成的订单暂存在 `Completed` 中，直到 `Collect` 或 `CollectOne` 将产出放入目标容器：

```go
// 固定步长模式：在游戏固定循环中确定性推进。
q, err := inventory.NewQueue(cat, book)
order, _, err := q.Enqueue("iron-bar", bag, chest)
done := q.Step(5 * time.Second)
collected, err := q.Collect(bag)
```

若希望应用关闭后合成仍在真实时间里继续推进，可用 [`idle.Jobs`](idle.md#实时任务) 驱动队列：

```go
// 真实时间离线模式：由 idle.Jobs 驱动，防时钟回拨并支持可信时钟。
rt, err := inventory.NewRealtimeQueue(cat, book, serverClock)
order, _, err := rt.EnqueueAt("iron-bar", now, bag)
// 保存、关闭并重新打开应用后：
finished := rt.Sync(later)
collected, err := rt.Collect(bag)
```

`Queue.SpeedUp` 可缩短待完成订单的剩余时间（离线模式下会同步前移后续排队订单）。`Queue.Snapshot` 与 `Queue.Restore` 以带版本号的 `QueueState`（`QueueStateVersion = 1`）进行确定性 JSON 或 YAML 存取（离线模式会一并保存底层的 `idle.JobsState`），`Queue.SavePart()` 可直接注册到 `save.Game`。离线模式的队列独占它的 `idle.Jobs`：`Sync` 会收走其中所有已完成的任务，`Restore` 会替换整个计划，因此每个队列都要使用单独的 `idle.Jobs`。若待完成订单在保存的计划中没有对应任务（例如固定步长队列的存档），离线队列的 `Restore` 会拒绝该状态。

## 存档

`Container.Snapshot`、`Equipment.Snapshot` 与 `Queue.Snapshot` 返回带 JSON 标签的普通值，确定性地记录非空格子与合成订单。用 `save.Store` 把它们存进存档数据，再 `Restore` 到按同样方式构建的容器、装备或队列中：

```go
type Progress struct {
	Level int                      `json:"level"`
	Bag   inventory.ContainerState `json:"bag"`
	Gear  inventory.EquipmentState `json:"gear"`
	Craft inventory.QueueState     `json:"craft"`
}

err := store.Save("slot1", Progress{Level: 4, Bag: bag.Snapshot(), Gear: gear.Snapshot(), Craft: q.Snapshot()})

var p Progress
if err := store.Load("slot1", &p); err != nil {
	return err
}
if err := bag.Restore(p.Bag); err != nil {
	return err
}
if err := gear.Restore(p.Gear); err != nil {
	return err
}
if err := q.Restore(p.Craft); err != nil {
	return err
}
```

保存的 JSON 是确定的（不含 `Data` 的格子会省略 `"data"`）：

```json
{"level":4,"bag":{"slots":[{"slot":0,"item":"potion","count":20},{"slot":1,"item":"pickaxe","count":1,"data":{"durability":37}}]},"gear":{"slots":[{"slot":"head","item":"iron-helm"}]}}
```

`Restore` 在替换任何内容之前先校验整个快照：未知道具、非法实例数据、数量超过 `maxStack`、格子越界或重复、装备格类别不符，都会返回错误并保持容器或装备原样。更新中重命名或删除道具时，在目录中声明并用 `RestoreContent` 恢复（见[发布后变更内容](#发布后变更内容)），或用 `save.Migration` 迁移存档。

## 错误

| 错误 | 含义 |
| --- | --- |
| `ErrUnknownItem` | 目录中没有该道具。 |
| `ErrInvalidCount` | 数量不是正数，或超过堆叠数量或道具的 `maxStack`。 |
| `ErrInvalidData` | 堆叠 `Data` 引用了未声明字段、类型不符、数值非有限或超出 `[Min, Max]` 范围。 |
| `ErrSlotOutOfRange` | 容器格子索引不在 `[0, Len)` 内。 |
| `ErrEmptySlot` | 格子为空。 |
| `ErrSlotOccupied` | 目标格放着不同道具或不同 `Data`（`SplitTo` 或 `AddAt`），或拆分时空间不足。 |
| `ErrFull` | 容器放不下全部道具。 |
| `ErrNotEnough` | 容器中的该道具或标签物品少于所需数量。 |
| `ErrCatalogMismatch` | 容器、装备或队列使用的目录不同。 |
| `ErrUnknownEquipSlot` | 装备中没有该名称的格子。 |
| `ErrNotEquippable` | 道具类别与装备格不符。 |
| `ErrUnknownRecipe` | 配方书中没有该配方 ID。 |
| `ErrWrongStation` | 工作台标签不满足配方所需的工作台。 |
| `ErrUnknownOrder` | 合成队列中没有该订单 ID。 |
| `ErrInvalidQueueState` | `QueueState` 版本不受支持、时长非法、含未知字段或订单状态不一致。 |

容器、装备、交换、配方书与固定步长队列都是确定性的，不持有全局状态，同样的代码可以在无头[服务器](gameserver.md)上运行。它们不支持并发使用。

`inventory.Schema` 返回 `items.yaml` 的 draft-07 JSON Schema（包含 `data` 字段、`renamed`、`retired` 和退款字段），`inventory.SchemaForVersion` 生成单个版本的 Schema，发布在 `https://nsgo.games/schemas/inventory.v1.json` 或 `inventory.v2.json`（`Catalog.Encode` 会在文件首行的 `yaml-language-server` 注释中写入该 URL）；`inventory.RecipeSchema` 返回 `recipes.yaml` 的 draft-07 JSON Schema（发布于 `https://nsgo.games/schemas/recipes.v1.json`），可用于编辑器补全与 CI 校验。

## 发布后变更内容

线上游戏会在版本之间重命名和停用道具，而变更之前的存档仍会引用旧 ID。version 2 目录声明这些变化，`RestoreContent` 按声明恢复：

```yaml
version: 2
renamed:
  rusty-sword: copper-sword
retired:
  - id: torch
    replacement: lantern
  - id: old-map
    refund:
      item: coin
      count: 3
items:
  - id: copper-sword
  - id: lantern
  - id: coin
    maxStack: 999
```

`renamed` 把旧道具 ID 映射到它现在的道具；链式映射会被跟随，因此 `a: b` 与 `b: c` 最终都到 `c`。`retired` 列出目录不再定义的道具：`replacement` 把存档中的堆叠换成该道具，没有 `replacement` 的条目直接丢弃，`refund` 声明游戏可为每个停用单位发放什么（`item` 必须是当前道具，`count` 省略即为 1）。每个旧 ID 都必须最终落到目录定义的道具上，`renamed` 与 `retired` 不能重叠，也不能引用当前道具或形成环；`Parse` 会拒绝这些情况并指出出错的字段。

`Container.RestoreContent` 与 `Equipment.RestoreContent` 按目录声明恢复快照，并返回 `RestoreReport`，每个发生变化的存档堆叠对应一条 `RestoreChange`——道具被重命名、被停用条目替换或整堆丢弃的堆叠——未变化的堆叠不会产生条目：`Slot`、旧 ID（`From`）、当前 ID（`To`，堆叠被丢弃时为空）以及存档数量 `Count`。替换道具的 `maxStack` 低于存档数量时，多出的部分放入存档中空着的格子，不会占用其他存档堆叠所在的格子；空格不够时还原失败，容器保持不变。重命名后目标道具上仍声明且有效的 `Data` 字段会被保留。游戏用这份报告发放声明的退款、显示提示或记录分析事件。`Catalog.Renamed` 与 `Catalog.Retired` 暴露声明，重命名链已解析为最终 ID。

`Restore` 保持严格，会拒绝这类存档。`Container.SavePartContent` 与 `Equipment.SavePartContent` 在 `save.Game` 的 part 内应用声明，并把每份 `RestoreReport` 传给回调，因此通过 part 恢复的游戏也能处理已删除的道具；`SavePart` 保持严格。`RestoreMigrated` 直接接收重命名映射和被丢弃的 ID，用于代码中构建的目录或存放在目录之外的迁移策略。
