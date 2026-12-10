---
title: 三消关卡
description: 用 YAML 编写三消关卡、目标和障碍。
group: 界面与玩法
order: 91
---

`match3.Level` 定义了 `pkg/match3` 的版本化（`version: 1`）纯文本 YAML 关卡格式：严格拒绝未知字段、返回带字段路径与修复建议的 `*loaderr.Error`、提供确定性规范编码（`EncodeLevel`）、支持按字节一致的往返读写，并在 `https://nsgo.games/schemas/match3.v1.json` 发布 JSON Schema。

## 关卡示例

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/match3.v1.json
version: 1
id: cavern-01
name: Crystal Cavern
width: 6
height: 6
colors:
  - ruby
  - sapphire
  - emerald
  - amber
  - amethyst
seed: 42
moves: 20
mask:
  - X....X
  - '......'
  - '......'
  - '......'
  - '......'
  - X....X
spawners:
  - column: 1
    weights:
      emerald: 2
      ruby: 3
      sapphire: 2
  - column: 4
    row: 1
blockers:
  - x: 2
    "y": 2
    kind: jelly
    hp: 1
  - x: 3
    "y": 2
    kind: crate
    hp: 2
  - x: 3
    "y": 2
    kind: jelly
    hp: 1
  - x: 2
    "y": 3
    kind: ice
    hp: 1
  - x: 3
    "y": 3
    kind: chain
    hp: 1
goals:
  - kind: clear_jelly
  - kind: collect
    target: 12
    color: ruby
  - kind: score
    target: 1500
```

## 字段说明

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `version` | 是 | 格式版本号，必须为 `1`。 |
| `id` | 否 | 关卡的稳定标识符。 |
| `name` | 否 | 关卡显示名称。 |
| `width`、`height` | 是 | 棋盘列数与行数，均须 `>= 3`。 |
| `colors` | 是 | 至少 3 个互不相同的非空颜色名（不可含空白字符、`:`、`.`、`?`、`item` 或 `special`），按顺序分配从 1 开始的颜色 ID。 |
| `seed` | 否 | 当 `NewBoard` 收到 `nil` `*random.Stream` 时使用的默认随机种子。 |
| `moves` | 条件必填 | 步数上限（`>= 0`）。`moves` 与 `timeLimit` 至少需有一项大于 0。 |
| `timeLimit` | 条件必填 | 时间上限，Go 时长字符串形式（如 `1m30s` 或 `60s`）。 |
| `mask` | 否 | `height` 行长度均为 `width` 的字符串：`.` 表示可玩格，`X` 表示空洞，至少保留 3 个可玩格。 |
| `layout` | 否 | `height` 行、每行 `width` 个以空格分隔的记号：`.`（空格或空洞）、`?`（按种子无三连填充）、`item`（下落收集物品）、`<color>`、`<color>:<special>` 或 `special:<special>`（如 `special:color`）。省略时采用种子填充。 |
| `spawners` | 否 | 按列覆盖生成器配置：`column`、可选 `row`（默认 `0`）、`disabled` 以及各颜色正整数权重 `weights`。规范编码按 `column` 排序。 |
| `blockers` | 否 | `{x, y, kind, hp}` 列表（`kind` 取值 `jelly`、`ice`、`chain`、`crate`，`hp >= 1`）。每格至多一个 `jelly` 与一个前景障碍物（`ice`、`chain`、`crate`），且不可放在空洞上。规范编码按 `(y, x, kind)` 排序。 |
| `exits` | 否 | 指定 `bring_down` 物品的 `{x, y}` 出口格。省略时每列最底部的可玩格自动作为出口。规范编码按 `(y, x)` 排序。 |
| `goals` | 是 | 至少一个通关目标：`score`（`target`）、`collect`（`color`、`target`）、`clear_jelly`（省略 `target`，且棋盘上至少须有一个果冻）、`bring_down`（`target`）或 `clear_blocker`（`blocker`、`target`）。 |

## 加载与保存

- `match3.ParseLevel(data)` / `match3.ParseLevelWith(data, file)` 使用 `KnownFields(true)` 解析 YAML，拒绝尾随文档与非法引用，并返回携带文件名、行号、字段路径与修复建议的 `*loaderr.Error`。
- `match3.LoadLevelFS(fsys, name)` 从任意 `fs.FS`（含 `embed.FS`）读取并解析关卡。
- `match3.EncodeLevel(level)` 会先校验关卡、对无序列表（`spawners`、`blockers`、`exits`）排序、在首行写入 `# yaml-language-server: $schema=https://nsgo.games/schemas/match3.v1.json`，并输出确定性的 2 空格缩进 YAML。
