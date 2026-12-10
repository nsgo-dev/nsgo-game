---
title: Gameplay 标签
description: 用层级化的玩法标签命名状态和类别。
group: 界面与玩法
order: 64
---

`pkg/tags` 提供项目级的版本化 YAML 层级标签注册表、加载时解析的紧凑内部化 `Tag` ID、带引用计数的有序集合 `Container`（支持父标签匹配），以及零堆分配求值的可嵌套 `{all, any, none}` 查询。

## 注册表

游戏在项目根目录的 `tags.yaml` 中声明共享标签词汇，或在 `game.yaml` 中用 `tags.file` 指向其他位置的 YAML 文件：

```yaml
tags:
  file: data/tags.yaml
```

`tags.Parse` 读取并校验注册表文件，同时构建内部化标签索引（完整示例见[文件格式](formats.md#gameplay-标签)）；`tags.NewRegistry` 可在 Go 代码中直接构建编译后的注册表；`tags.Encode` 仅按名称排序写出显式声明的标签，保证加载再保存的确定性与无损往返。未知字段、尾随的 YAML 文档、缺失或不支持的版本以及无效或重复的名称都会被拒绝，并返回指明行号和字段路径的 `*loaderr.Error`。

| 字段 | 类型 | 含义 |
| --- | --- | --- |
| `version` | int | 固定为 `1` |
| `tags[].name` | string | 以点分隔的段，每段以 ASCII 字母开头，后接 ASCII 字母、数字、`_` 或 `-`，例如 `status.debuff.stun`；每一段都是前一段的子标签 |
| `tags[].description` | string，可选 | 标签的含义 |

父标签会被自动隐式推断：声明 `status.debuff.stun` 时，`status.debuff` 和 `status` 也会自动进入注册表索引，但保存时不会额外写出这些隐式父条目。

- `Registry.Lookup(name)` / `Registry.MustLookup(name)` 在加载时将显式声明的标签或隐式父标签解析为内部化的 `Tag`。
- `Registry.Has(name)` 报告 `name` 是否为已声明标签或隐式父标签；`Registry.HasDeclared(name)` 仅检查显式声明的条目。
- `Registry.Nearest(name)` 返回最接近的已注册标签名，用于拼写错误提示。
- `Tag.Matches(parent)` 以 O(1) 时间和零分配检查层级关系：`status.debuff.stun` 匹配 `status.debuff` 和 `status`，但 `status.debuff` 不匹配 `status.debuff.stun`。

## 容器与引用计数

`Container`（`tags.NewContainer(reg)`）以有序集合保存实体当前持有的 `Tag`，并为每个标签记录引用计数，因此授予同一标签的两个来源（例如两个重叠的眩晕效果）不会互相移除对方的授予：

- `Add(tag)` / `AddCount(tag, n)` 增加引用计数；`Remove(tag)` 减少计数并在归零时移除标签；`RemoveAll(tag)` 移除全部引用；`Count(tag)` 返回当前计数。
- `Has(tag)` 以 O(log n) 时间和零分配匹配 `tag` 或其任意子标签。
- `HasExact(tag)` 只匹配 `tag` 本身。
- `HasAny(tags...)` 和 `HasAll(tags...)` 以零分配和父标签匹配检查多个标签。

## 标签查询

查询在 YAML 中写作 `{all: [...], any: [...], none: [...]}`，列表中的每一项既可以是标签名称字符串，也可以是嵌套的查询映射：

```yaml
all:
  - status.debuff
  - any:
      - ability.fire
      - ability.ice
none:
  - all:
      - status.immune
      - status.shield
```

- `tags.ParseQueryDoc` 和 `tags.EncodeQueryDoc` 严格解析与写出独立的 YAML 查询（拒绝未知字段、重复键、无效标签名、尾随文档以及超过 `MaxQueryDepth` 的嵌套深度）。
- `Registry.CompileQuery(doc)` 和 `Registry.ParseQuery(data)` 将查询中的标签一次性解析为内部化 `Query`，遇到未声明的标签时返回带有字段路径（如 `all[1].any[0]`）和最接近名称建议的 `*loaderr.Error`。
- `Query.Match(container)` 以零堆分配执行扁平和嵌套查询求值与父标签匹配。

## 检查与重构标签

当项目根目录存在 `tags.yaml`（或在 `game.yaml` 中配置了 `tags.file`）时：

- `game check` 会校验注册表，并检查物品目录（`items[].tags`）、卡牌棋盘（`slots[].accepts`）、表现提示（`cues[].tag`）、属性效果（`effects[].tags`、`effects[].grantTags`、`effects[].require`、`effects[].ongoing`、`effects[].immuneTo`）、技能集（`abilities[].tags`、`abilities[].requires`、`abilities[].blockedBy`、`abilities[].cancels`）和独立标签查询文件中使用的所有标签；未声明的标签会以文件、行号、`loaderr` 字段路径和最接近名称建议报错。
- `game mv -tag <old> <new>` 在标签注册表与各类 gameplay YAML 文件中原地重命名标签（当 `<old>` 是父前缀时一并重命名其所有子标签），保留原有注释和格式。

## 在玩法包中的接入

`pkg/inventory`（`ItemDef.Tags`）、`pkg/cards`（`Card.Tags`、`Slot.Accepts`）和 `pkg/ai`（`CoverPoint.Tags`、`CoverPointGenerator.RequiredTag`）在现有字符串字段之后接入了层级父标签匹配，已有 YAML 文件无需改动即可继续加载。`HasTag` 匹配标签本身及其任意子标签，`HasExactTag` 仅执行精确匹配。`inventory.ItemDef.TagContainer`、`inventory.Catalog.ValidateTags` 和 `cards.Card.TagContainer` 可对照编译后的 `*tags.Registry` 解析或校验标签。
