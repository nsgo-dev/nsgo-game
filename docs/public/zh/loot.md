---
title: loot
description: 带保底、必出和嵌套的权重掉落表。
group: 界面与玩法
order: 71
---

`github.com/nsgo-dev/nsgo-game/pkg/loot` 掷取可嵌套的加权掉落表，支持保底掉落与保底计数（pity）。每次掷取都从 [`random.Stream`](determinism.md) 取随机数，所以同一个种子和同样的掷取顺序在所有平台、回放和专用服务器上都得到相同的掉落。

## 用 YAML 编写掉落表

游戏的掉落表是一份带版本号的 YAML 文档：

```yaml
version: 1
tables:
  - name: boss
    rolls: {min: 1, max: 3}
    guaranteed:
      - item: gold
        count: {min: 50, max: 120}
    entries:
      - table: common
        weight: 80
      - table: rare
        weight: 19
        count: 2
      - nothing: true
        weight: 1
  - name: common
    entries:
      - item: potion
        weight: 3
      - item: arrow
        weight: 1
        count: 10
  - name: rare
    entries:
      - item: amulet
        weight: 1
```

- `rolls` 是掷一次该表时进行的加权抽取次数（省略时为 1）。`guaranteed` 中的条目每次掷该表都会掉落，先于加权抽取。
- 条目掉落一个 `item`、掷另一张 `table`，或者什么都不掉（`nothing`）；`nothing` 条目的权重决定落空的概率。权重是正的相对值，条目的概率等于它的权重除以该表的总权重。
- `count` 是物品的数量，或表条目掷其子表的次数。`rolls` 和 `count` 写成整数，或写成均匀抽取的 `{min, max}` 区间。

`loot.Parse` 拒绝未知字段、1 以外的版本、重名、未知或循环的表引用，以及最坏情况下一次掷取会超过 `loot.MaxRollSteps`（65536 步；一次加权抽取按其所在表的条目数与保底规则数计步，每次子表掷取与掉落各再计一步）的表。`loot.Encode` 把文档写回确定性的 YAML：字段顺序固定，两端相等的区间写成整数，输出的文本再解析得到相同的文档。

## 掷取

```go
doc, err := loot.Parse(data)
if err != nil { ... }
lib, err := loot.New(doc)
if err != nil { ... }

streams := random.NewStreams(worldSeed)
roller := loot.NewRoller(lib, streams.Stream("loot"))

drops, err := roller.Roll("boss") // []loot.Drop{{Item: "gold", Count: 87}, {Item: "potion", Count: 1}, ...}
```

`Library` 不可变，可以共享；`Roller` 属于一名玩家或一个存档，只在一个 goroutine 中使用。掉落按产生顺序返回，嵌套表的结果原地展开。`AppendRoll(dst[:0], name)` 复用切片，掷取时不分配内存。`Library.Chances(name)` 返回一次抽取中每个条目的概率，可用于概率公示界面。

## 保底

保底规则在连续多次没抽到表中某个加权条目后提高它的概率：

```yaml
  - name: banner
    entries:
      - table: five-star
        weight: 0.6
      - table: four-star
        weight: 5.1
      - item: three-star
        weight: 94.3
    pity:
      - name: five
        table: five-star
        softFrom: 74
        softStep: 6
        guaranteeAt: 90
      - name: four
        table: four-star
        guaranteeAt: 10
```

- `guaranteeAt: 90`：距上次抽到目标的第 90 次抽取必定是目标。
- `softFrom: 74` 加 `softStep: 6`：从第 74 次起，距上次抽到目标的第 n 次抽取时，目标权重增加 `(n - 74 + 1) * 6`。两者都设置时 `softFrom` 必须小于 `guaranteeAt`。
- 每条规则有一个未中计数：距上次抽到目标的抽取次数，目标无论是自然抽中还是被保底强制抽中都会清零。`roller.Misses("banner", "five")` 读取它，用于显示保底进度。
- 多条规则在同一次抽取同时触发时，列表中靠前的规则生效，其余规则继续计数，下一次抽取轮到下一条规则。
- `roller.AppendRollTrace(dst, trace, name)` 与 `AppendRoll` 的掷取完全相同，同时为每次加权抽取（包括嵌套表中的抽取）按发生顺序追加一个 `loot.Pick`：所在的表、抽中条目的索引，以及被硬保底强制时的 `Forced` 和规则名 `Rule`。掉率模拟器、调试叠加层和“保底触发”提示可以读取它，而不会改变掉落。

## 存档

保底计数与随机流一起保存，读档后继续得到相同的掉落：

```go
type LootSave struct {
	Pity   loot.State   `json:"pity"`
	Stream random.State `json:"stream"`
}

save := LootSave{Pity: roller.State(), Stream: roller.Stream().State()}

// 读档后：
stream := random.New(0)
stream.SetState(save.Stream)
roller = loot.NewRoller(lib, stream)
if err := roller.SetState(save.Pity); err != nil { ... }
```

`State` 只列出非零计数，按表名和规则名分组，序列化时键有序。`SetState` 忽略文档中已不存在的表或规则的计数，所以修改掉落文件不会让旧存档失效；负数计数会被拒绝。

## 抽取池

`loot.Drafter` 基于 `random.Stream.SampleWeighted`，从带版本号的 YAML `Pool` 中无放回地抽取 `k` 个不重复的加权选项。它面向独立掷表会重复或给出已满级条目的构筑循环：

- **等级上限（`maxRank`）**：选满 `maxRank` 次后不再出现（`0` 表示无上限）。
- **共享有限库存（`copies`）**：正的 `copies` 在所有抽取间共享库存；有效权重按剩余库存缩放，买走一个会让它更稀有，售罄后不再出现，`Return(id)` 将库存退回池中。
- **前置与互斥（`requires`、`excludes`）**：带 `requires` 的选项只有在其列出的前置选项都达到对应 `rank` 后才会出现；带 `excludes` 的选项在任一互斥选项达到 1 级及以上后不再出现。
- **稀有度曲线（`levelName`、`rarityCurve`）**：按严格递增的 `at` 阈值配置各稀有度阶梯的相对权重，通过 `SetLevel` 沿命名进度轴（如 `level` 或 `wave`）推进。
- **刷新、放逐与锁定**：`Offer(k)` 返回包含 `Choices`、`Requested` 与 `Short`（剩余合格选项不足 `k` 个时为 `true`）的 `Offer`。`Lock(id)` 锁定选项，使其在 `Reroll()` 与后续 `Offer` 中保留，直到被选取或由 `Unlock(id)` 解锁；`Banish(id)` 将选项在本次流程中永久放逐。

`loot.ParsePool` 拒绝未知字段、1 以外的版本、重复 ID、未知或循环的 `requires` 引用以及未递增的稀有度阈值。`loot.EncodePool` 输出规范的 2 空格 YAML，加载再保存字节一致。

### 幸存者升级选择

```yaml
version: 1
name: upgrades
options:
  - id: whip
    weight: 40
    maxRank: 5
  - id: hollow-heart
    weight: 30
    maxRank: 1
  - id: garlic
    weight: 30
    maxRank: 5
    excludes:
      - bible
  - id: bible
    weight: 30
    maxRank: 5
    excludes:
      - garlic
  - id: bloody-tear
    weight: 20
    maxRank: 1
    requires:
      - id: whip
        rank: 5
      - id: hollow-heart
        rank: 1
```

```go
pool, err := loot.ParsePool(upgradesYAML)
if err != nil { ... }
drafter, err := loot.NewDrafter(pool, streams.Stream("levelup"))
if err != nil { ... }

offer := drafter.Offer(3) // 最多 3 个不重复选项；不足 3 个时 offer.Short 为 true
if err := drafter.Banish("garlic"); err != nil { ... }
offer = drafter.Reroll()  // 重新抽取 3 个不含 garlic 的选项
if err := drafter.Take(offer.Choices[0].ID); err != nil { ... }
```

`bloody-tear` 只有在 `whip` 达到 5 级且 `hollow-heart` 达到 1 级后才会出现，`whip` 与 `hollow-heart` 满级后都不会再被抽到。

### 自走棋商店

```yaml
version: 1
name: shop
levelName: level
rarityCurve:
  - at: 1
    weights:
      common: 80
      rare: 20
  - at: 4
    weights:
      common: 50
      epic: 15
      rare: 35
options:
  - id: knight
    weight: 1
    rarity: common
    copies: 22
  - id: archer
    weight: 1
    rarity: common
    copies: 22
  - id: mage
    weight: 1
    rarity: rare
    copies: 14
  - id: dragon
    weight: 1
    rarity: epic
    copies: 10
```

```go
pool, err := loot.ParsePool(shopYAML)
if err != nil { ... }
shop, err := loot.NewDrafter(pool, streams.Stream("shop"))
if err != nil { ... }

shop.SetLevel(4)          // 稀有度权重切换为 common 50 / rare 35 / epic 15
offer := shop.Offer(5)    // 池中共有 4 个单位，因此 offer.Short 为 true（返回 4 个）
_ = shop.Lock("dragon")   // 在 Reroll 和下一次 Offer 中保留 dragon
_ = shop.Take("knight")   // knight 库存由 22 减至 21，变得更稀有
offer = shop.Reroll()     // 保留锁定的 dragon，其余槽位重新抽取
_ = shop.Return("knight") // 出售时将 1 份库存退回共享池（21 -> 22）
```

### 保存抽取器状态

`Drafter.State()` 返回可序列化为 JSON 与 YAML 的 `DrafterState`，包含 `random.Stream` 状态、进度等级、已选等级、剩余库存、已放逐与已锁定列表以及当前选项：

```go
saved := shop.State()

// 读档后：
restored, err := loot.NewDrafter(pool, random.New(0))
if err != nil { ... }
if err := restored.SetState(saved); err != nil { ... }
```

`SetState` 会一并恢复随机流状态、等级与库存，保证回放和读档后产出完全一致的选项。旧存档中已从池文件删除的选项 ID 会被忽略，新增的有限库存选项默认恢复满库存。

## 不重复的加权选项

`random.Stream.SampleWeighted(weights, k)` 从权重列表中无放回地选择最多 `k` 个不同索引，按抽取顺序返回。`loot.Drafter` 内部使用该方法，调用方也可以直接在确定性 `random.Stream` 上调用它实现自定义的无放回加权抽取。权重为零的条目会跳过，候选不足 `k` 个时返回较少结果。
