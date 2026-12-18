---
title: rpgdata
description: 用 YAML 文件描述职业、敌人、技能、状态和公式。
group: 界面与玩法
order: 72
---

`game/rpgdata` 读写版本化的 RPG 数据库 YAML：带经验与属性曲线、习得技能和被动特性的职业，带初始装备的角色，带作用范围、资源消耗、公式和附加效果的技能，带掉落表和加权 AI 行动模式的敌人，以及带站位和战斗事件的敌群。`Progression` 跟踪角色等级与经验、更新 `stats.Sheet`、报告升级事件与习得技能，并支持 `Snapshot`/`Restore`。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/rpgdata"
```

数据模型与战斗引擎无关：无论是回合制 RPG 还是实时动作 RPG、Roguelike，都可以直接使用 `pkg/rpgdata`，无需引入回合制战斗运行器。`rpg2d` 和 `roguelike2d` 项目模板已使用它来定义敌人与角色成长。

## 加载数据库

记录既可以存放在一个合并的 YAML 文件中（`Parse`/`Encode`），也可以按类别拆分为多个版本化 YAML 文件（`classes.yaml`、`actors.yaml`、`skills.yaml`、`enemies.yaml`、`troops.yaml`），通过 `LoadDir` 或 `LoadFS` 加载：

```go
// 单个合并文件：
data, err := os.ReadFile("data/rpg.yaml")
if err != nil {
	return err
}
db, err := rpgdata.Parse(data)
if err != nil {
	return loaderr.WithFile(err, "data/rpg.yaml")
}

// 或从目录按类别加载（并可选检查跨包引用）：
db, err = rpgdata.LoadDirWithRefs("data/rpg", rpgdata.ExternalRefs{
	Stats:      statsFile,
	Items:      itemCatalog,
	EquipSlots: equipSlots,
	Loot:       lootLibrary,
})
```

`Parse`、`LoadDir` 和 `LoadFS` 拒绝空文件、未知字段、不等于 `rpgdata.CurrentVersion` 的版本、多余的 YAML 文档（报告在 `---` 行）、无效表达式或越界数值，以及无效的交叉引用。所有校验错误均为 `*loaderr.Error`，指明出错的文件、字段路径与行号（例如 `actors.yaml` 中的 `actors[0].class` 或 `enemies.yaml` 中的 `enemies[0].actions[0].skill`）。`Encode` 和 `SaveDir` 先校验，再以确定性的 2 空格缩进写出 YAML，读写往返字节完全一致。

也可以用 `ParseClasses`/`EncodeClasses`、`ParseActors`/`EncodeActors`、`ParseSkills`/`EncodeSkills`、`ParseEnemies`/`EncodeEnemies` 和 `ParseTroops`/`EncodeTroops` 单独读写各类别文件。

`Validate` 和 `ValidateRefs` 检查：

- ID 非空且在各自类别内唯一，因此角色和职业可以同名；
- 每个职业习得技能和敌人行动都指向已定义的技能，每个角色指向已定义的职业，每个敌群成员指向已定义的敌人；
- 角色等级和技能习得等级不小于 1 且不超过有效 `maxLevel` 上限；角色的 `maxLevel` 不能超过所属职业的 `maxLevel`；
- 职业在 `levelXP` 和 `expCurve`（正整数 `table` 或基于 `level` 的 `pkg/expr` 数值公式）中至多设置一项；同一属性不能同时出现在 `stats` 和 `statCurves` 中；
- 技能的 `scope` 必须为 `self`、`one_enemy`、`all_enemies`、`one_ally`、`all_allies` 或 `random_enemies`（写作 `"random_enemies: n"` 或搭配 `targetCount: n`），`formula` 符合 `pkg/expr` 语法，`costs` 中资源名唯一且数额为正有限数，`variance` 在 `[0, 100]` 内，所有 `effects` 参数合法；
- 敌人 `hp` 不小于 1，`attack`、`defense`、`experience` 和 `gold` 不为负，行动权重不小于 1，条件类型（`always`、`turn`、`hp_ratio`、`state`）合法；
- 每个敌群至少有一个成员，战斗事件 ID 在敌群内唯一且包含合法条件与脚本名；
- 提供 `ExternalRefs` 时，职业和敌人的 `traits` 必须存在于 `stats.File`，角色的 `equipment` 物品必须存在于 `inventory.Catalog` 且匹配装备槽类型，敌人的 `drops` 必须存在于 `loot.Library`。

## 查找记录与公式求值

`db.Class(id)`、`db.Actor(id)`、`db.Skill(id)`、`db.Enemy(id)` 和 `db.Troop(id)` 按 ID 查找记录，不存在时返回 nil：

```go
for _, m := range db.Troops[0].Members {
	foe := db.Enemy(m.Enemy)
	spawn(foe.HP, foe.Attack, foe.Defense, m.X, m.Y)
}
```

返回的指针指向数据库切片中的元素，因此对记录的修改会直接反映出来；向该切片追加或替换切片后指针会失效。

`Skill.EvalFormula(casterSheet, targetSheet)` 和 `EvalFormulaMap(formula, a, b)` 使用 `pkg/expr` 对 `a.<属性>`（施法者）和 `b.<属性>`（目标）的技能公式求值。`Skill.ParseScope()` 解析标准化的作用范围类型和随机目标数。`ActionCondition.Matches(turn, hpRatio, hasState)` 判断敌人行动与敌群事件条件是否成立。

## 等级、曲线、属性与成长

职业支持三种每级经验规则：

- 线性 `levelXP`（从 `n` 级升到 `n+1` 级需要 `n × levelXP`）；
- `expCurve.table`（显式列出每级所需经验，超出表长时沿用最后一项）；
- `expCurve.formula`（基于 `level` 的确定性 `pkg/expr` 公式，例如 `level * level * 50`）。

`Class.ExperienceForNext(level)` 和 `Class.TotalExperienceFor(level)` 查询任意等级的经验需求。`Class.StatAt(name, level)` 读取 `stats[name]`（夹紧到 `[1, len]`）或对 `statCurves[name]` 按 `level` 求值。

`Progression` 跟踪等级与经验、更新 `stats.Sheet`、返回包含习得技能的 `LevelUpEvent`，并支持用于存档的 `Snapshot`/`Restore`：

```go
prog, err := rpgdata.NewActorProgression(db, "alaric")
if err != nil {
	return err
}
if err := prog.ApplyToSheet(sheet); err != nil {
	return err
}
if err := prog.ApplyTraits(sheet, statsFile, ""); err != nil {
	return err
}

events, err := prog.GainExperience(300, sheet)
for _, ev := range events {
	fmt.Printf("Reached level %d, learned %v\n", ev.Level, ev.SkillsLearned)
}

snap := prog.Snapshot()
// 将 snap 序列化为 JSON 或 YAML 保存，稍后恢复：
if err := prog.RestoreAndApply(snap, sheet); err != nil {
	return err
}
```

对于不需要 `Class` 记录的简单场景，仍可继续使用线性规则的 `NewProgression(level, maxLevel, levelXP)` 和 `AddExperience`。

## 在数据表编辑器中编辑

合并的 RPG 数据库文件（`rpg.yaml`）和按类别拆分的文件（`classes.yaml`、`actors.yaml`、`skills.yaml`、`enemies.yaml`、`troops.yaml`）都可以直接在编辑器的数据表面板中打开。合并文件会显示类别标签（`classes`、`actors`、`skills`、`enemies`、`troops`）用于切换表格，编辑时按 `rpgdata` 规则校验并支持撤销/重做，保存时以确定性格式写回且不丢失嵌套字段。

## 文件格式

[文件格式](formats.md#rpg-数据库)中的条目给出完整示例。

| 字段 | 类型 | 含义 |
| --- | --- | --- |
| `version` | `1` | 模式版本 |
| `classes[].id` | string | 在职业中唯一 |
| `classes[].name` | string，可选 | 显示名称或本地化键 |
| `classes[].maxLevel` | int，可选 | 等级上限，0 或省略表示无上限 |
| `classes[].levelXP` | int，可选 | 线性经验系数，与 `expCurve` 互斥 |
| `classes[].expCurve` | `{table: [int]}` 或 `{formula: string}`，可选 | 经验表或基于 `level` 的 `pkg/expr` 经验公式 |
| `classes[].stats` | 属性名到 int 列表的映射，可选 | 1 级、2 级及之后的属性基础值 |
| `classes[].statCurves` | 属性名到表达式字符串的映射，可选 | 基于 `level` 的 `pkg/expr` 属性曲线公式 |
| `classes[].skills[].id` | string | `skills` 中列出的技能 |
| `classes[].skills[].level` | int | 习得该技能的等级 |
| `classes[].traits` | string 列表，可选 | 来自 `stats` 文件的被动效果名称 |
| `actors[].id` | string | 在角色中唯一 |
| `actors[].name` | string | 显示名称或本地化键 |
| `actors[].class` | string | `classes` 中列出的职业 |
| `actors[].level` | int，可选 | 初始等级，省略时为 1 |
| `actors[].maxLevel` | int，可选 | 角色等级上限覆盖（不超过职业 `maxLevel`） |
| `actors[].equipment` | 槽位名到物品 ID 的映射，可选 | 初始装备，引用 `inventory` 物品与装备槽 |
| `skills[].id` | string | 在技能中唯一 |
| `skills[].name` | string | 显示名称或本地化键 |
| `skills[].scope` | string | `self`、`one_enemy`、`all_enemies`、`one_ally`、`all_allies` 或 `random_enemies`（`"random_enemies: n"`） |
| `skills[].targetCount` | int，可选 | 当 `scope` 为不带 `: n` 的 `random_enemies` 时的随机目标数 |
| `skills[].formula` | string，可选 | 基于 `a.*` 和 `b.*` 的 `pkg/expr` 伤害或治疗公式 |
| `skills[].cost` | int，可选 | 简写 MP 消耗 |
| `skills[].costs` | `{resource, amount}` 列表，可选 | 复用 `ability.Cost` 的多资源消耗 |
| `skills[].hitType` | string，可选 | `certain`、`physical` 或 `magical` |
| `skills[].damageType` | string，可选 | `none`、`hp_damage`、`mp_damage`、`hp_recover`、`mp_recover`、`hp_drain` 或 `mp_drain` |
| `skills[].element` | string，可选 | 属性元素名称，如 `fire` |
| `skills[].variance` | int，可选 | `[0, 100]` 内的伤害浮动百分比 |
| `skills[].critical` | bool，可选 | 是否允许暴击 |
| `skills[].effects[]` | `{kind, state, stat, amount, ratio, chance, turns}` 列表，可选 | `heal`、`add_state`、`remove_state` 或 `stat_change` |
| `enemies[].id` | string | 在敌人中唯一 |
| `enemies[].name` | string | 显示名称或本地化键 |
| `enemies[].hp` | int | 生命值，不小于 1 |
| `enemies[].attack` | int，可选 | 攻击力，不小于 0 |
| `enemies[].defense` | int，可选 | 防御力，不小于 0 |
| `enemies[].stats` | 属性名到 int 的映射，可选 | 其他命名属性 |
| `enemies[].experience` | int，可选 | 击败后获得的经验 |
| `enemies[].gold` | int，可选 | 击败后获得的金币 |
| `enemies[].drops` | string，可选 | 击败后抽取的 `loot` 掉落表 ID |
| `enemies[].traits` | string 列表，可选 | 来自 `stats` 文件的被动效果名称 |
| `enemies[].actions[]` | `{skill, weight, condition}` 列表，可选 | 带 `always`、`turn`、`hp_ratio` 或 `state` 条件的加权 AI 行动 |
| `troops[].id` | string | 在敌群中唯一 |
| `troops[].name` | string，可选 | 显示名称或本地化键 |
| `troops[].members[].enemy` | string | `enemies` 中列出的敌人 |
| `troops[].members[].x`、`y` | int | 位置 |
| `troops[].events[]` | `{id, condition, script, once}` 列表，可选 | 条件触发的战斗事件 |
