---
title: datatable
description: 从 YAML、CSV 或 JSON 加载类型化表格，支持引用和精确到单元格的错误。
group: 核心概念
order: 31
---

`game/datatable` 把敌人、道具、关卡、任务等类型化游戏数据加载为你自己的 Go 结构体切片，并在游戏运行时、策划保存文件后热重载。数据表使用 YAML，策划和 AI 工具可以直接编辑，每处改动在评审中都是一行可读的差异；电子表格等工具导出的 CSV 和 JSON 也能加载。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/datatable"
```

## 数据表与类型

行类型是一个结构体。每个字段是一列，列名取 `table` 标签，没有则取 `json` 标签，再没有则取 Go 字段名；标签为 `-` 的字段不参与。字段可以是字符串、布尔、有符号整数、无符号整数、浮点数、`time.Duration`、`*expr.Expr`（来自 [expr](expr.md)）、实现 `encoding.TextUnmarshaler` 的自定义类型（在按 Go 类型种类分派之前先调用 `UnmarshalText` 解码，涵盖具名字符串类型与结构体；同时实现 `encoding.TextMarshaler` 即可用 `MarshalYAML`/`SaveYAML` 保存）、嵌套结构体（具名或内联）、键为字符串或 `encoding.TextMarshaler`/`encoding.TextUnmarshaler` 的 map、指向这些类型的指针（缺省或 `null` 时保持 nil）以及它们的切片（包括结构体或 map 列表）。

```go
type Enemy struct {
	ID       string        `table:"id,key" schema:"required,minLength=1"`
	Name     string        `table:"name"`
	HP       int           `table:"hp" schema:"minimum=1"`
	Speed    float64       `table:"speed"`
	Boss     bool          `table:"boss"`
	Tags     []string      `table:"tags"`
	Cooldown time.Duration `table:"cooldown"`
}
```

YAML 文件是一个映射，包含 `version`（即 `datatable.FormatVersion`，值为 1）和 `rows` 列表。每一行是列名到值的映射；某行省略的列保持零值。

```yaml
version: 1
rows:
  - id: goblin
    name: Cave Goblin
    hp: 45
    speed: 3.5
    boss: false
    tags: [melee, scout]
    cooldown: 500ms
  - id: dragon
    name: Ancient Wyrm
    hp: 1200
    speed: 6.25
    boss: true
    tags: [flying, fire, boss]
    cooldown: 2s
```

`LoadFile[T](path)` 按扩展名（`.yaml`、`.yml`、`.csv` 或 `.json`）选择读取方式；`LoadYAML[T](name, data)` 读取已在内存中的字节，例如嵌入的文件。

```go
enemies, err := datatable.LoadFile[Enemy]("data/enemies.yaml")
```

用 `,key` 将一个字符串或整数列指定为主键。YAML、CSV 和 JSON 读取器会报告重复键所在的单元格，以及首次使用该键的行。`table` 标签中的未知选项会报错。

对于已加载的 `Table[Enemy]`，可用 `table.Get("goblin")` 查找敌人。参数类型必须与主键字段的 Go 类型一致。要从同一版本执行多次读取，可用 `table.View().Get("goblin")`。

## 结构化单元格（嵌套结构体、map 与结构体列表）

YAML 数据表的单元格可以直接保存嵌套结构体、map 以及结构体或 map 切片，无需自定义分隔符语法或把 JSON 塞进 CSV 字符串：

```go
type Reward struct {
	Item  string `table:"item,ref=items" schema:"required,minLength=1"`
	Count int    `table:"count" schema:"minimum=1"`
}

type Quest struct {
	ID      string         `table:"id,key"`
	Rewards []Reward       `table:"rewards"`
	Stats   map[string]int `table:"stats"`
}
```

```yaml
version: 1
rows:
  - id: wolves
    rewards:
      - {item: gold, count: 50}
      - {item: pelt, count: 2}
    stats: {attack: 3, hp: 40}
```

- **嵌套结构体**（具名结构体、内联结构体字段以及匿名嵌入结构体）沿用相同的 `table`/`json`/Go 字段名标签规则，在每一层都拒绝未知字段（`ErrUnknownField`）、重复字段（`ErrDuplicateField`）、合并键（`<<`）、重名遮蔽列与 `,key`，并强制执行 `schema` 结构体标签约束、`,ref=<table>` 跨表引用检查、`,textkey` 本地化检查以及 `,server`/`,client` 端侧过滤。
- **Map** 支持 `string`、具名字符串类型以及实现 `encoding.TextMarshaler`/`encoding.TextUnmarshaler` 的键，拒绝重复键（`ErrDuplicateField`），并按序列化后的字符串键字典序确定性写出。
- **嵌套错误路径**：嵌套单元格内的错误会在 `*datatable.CellError.Field` 中给出精确的嵌套路径（如 `rewards[1].count` 或 `stats.hp`），在 `*loaderr.Error.Field` 中给出完整文档路径（如 `rows[0].rewards[1].count`），并附带出错节点的行号和列号。
- **规范格式**：扁平标量列表写在一行内（`[a, b]`），结构体、map 或嵌套列表组成的切片使用块样式（每项一行 `- `），全部值为单行标量且能在一行内放下的结构体或 map 使用行内样式（`{item: gold, count: 50}`），否则使用块样式。nil 或空列表写为 `[]`，nil 或空 map 写为 `{}`。
- **CSV 与 JSON**：`LoadCSV` 会拒绝嵌套字段并给出指向 YAML 的错误提示（不引入新分隔符语法）；`LoadJSON` 按原样读取嵌套 JSON 对象与数组。
- **格式版本**：文档外层保持 `version: 1`，由行 Go 类型决定每个单元格承载的结构。

## 表达式列

使用 `*expr.Expr`（或 `[]*expr.Expr`）编写计算公式与解锁条件，让数据行无需 Go 代码即可在 YAML 中携带逻辑。用 `vars=name1|name2` 声明该列可读取的变量（默认为数字，也支持 `name:bool` / `name:string`），并可附加 `expr` 标签标记；`RowTypeFor[T]` 会将这类列归类为 `KindExpr`（`"expr"`）：

```go
type Skill struct {
	ID     string     `table:"id,key"`
	Base   float64    `table:"base"`
	Damage *expr.Expr `table:"damage,expr,vars=base|level|atk"`
	Unlock *expr.Expr `table:"unlock,expr,vars=level|has_key:bool"`
}
```

`LoadYAML`、`LoadCSV`、`LoadJSON` 与 `Registry.CheckFS` 会在加载期解析并类型检查每个表达式单元格，对语法、未知变量、类型或开销上限错误报告文件、行号与列号（包裹 `*datatable.CellError` 与 `*expr.ParseError` 的 `*loaderr.Error`）。`MarshalYAML` 与 `SaveYAML` 会写回每个表达式的原始字符串（为 nil 时写 `null`），确保数据表确定性往返。

## 本地化文本键列

给 `string` 或 `[]string` 字段加上 `,textkey` 标签，在数据表中存放本地化文本键而不是内联显示文本：

```go
type Item struct {
	ID   string   `table:"id,key"`
	Name string   `table:"name,textkey" schema:"required"`
	Desc string   `table:"desc,textkey"`
	Tags []string `table:"tags,textkey"`
}
```

- `textkey` 仅允许用于 `string` 和 `[]string` 字段（其他类型、重复的 `textkey` 或被 `-` 忽略的字段在构建 `RowType` 或加载表时都会被拒绝）。`RowType.Columns()` 会报告 `ColumnSpec.TextKey`，`RowType.TextKeyColumns()` 按结构体声明顺序返回这些列。
- 空的 `textkey` 单元格（省略、`""` 或空列表）默认允许，除非 `schema:"required"`（以及按需配合 `minLength=1` / `minItems=1`）另有要求。
- `Registry.CheckFS`（由 `go tool game check` 通过项目编辑器命令执行）会对照同一项目中的每份 YAML 本地化字符串表（`strings` 与 `plurals`）检查每个非空 `textkey` 单元格，按语言报告每处缺失的键及其文件、行号和列号，措辞与界面检查一致（`row N (locale "ja"): name "item.potion.small" is missing from locale "ja"`）。
- `go tool game mv -text-key [-dry-run] <old> <new>` 会委托给项目编辑器命令（`-rename-text-key`）并携带 `opts.DataTables` 调用 `refs.PlanRenameTextKeyWith`，从而在同一次重命名计划中就地更新界面文件、YAML 字符串表以及数据表中匹配的 `textkey` 单元格，同时保留注释与非 `textkey` 列不变。
- 在编辑器的数据表面板中，`textkey` 列会在键旁显示编辑器当前语言解析出的文本，并将项目中已有的键作为补全选项提供。完整本地化工作流见 [l10n](l10n.md#数据表文本键列)。

## 服务端与客户端专用列

给字段加上 `,server` 或 `,client` 标签，可以限制该列只在对应端的构建产物中输出。未标注这两个选项的列默认为 `datatable.Both`，两端都会保留。

```go
type Drop struct {
	ID     string  `table:"id,key" schema:"required"`
	Item   string  `table:"item,ref=items" schema:"required"`
	Weight float64 `table:"weight,server" schema:"required,minimum=0"`
	Note   string  `table:"note,client"`
}
```

- 标签规则：同一字段不能同时写 `,server` 和 `,client`，两者都不能重复，被 `-` 忽略的字段不能声明端侧，主 `,key` 列也不能限制为 `server` 或 `client`（从而保证裁剪后的表仍保留主键、能用完整行类型读回）。`ColumnSpec.Side` 报告每列的 `datatable.Side`（`datatable.Both`、`datatable.Client` 或 `datatable.Server`），`RowType.ColumnsForSide(side)` 按结构体声明顺序返回指定端可见的列，`datatable.ParseSide` 解析 `"both"`、`"client"` 和 `"server"`。
- 过滤 YAML 与 `Document`：`datatable.MarshalYAMLSide[T](rows, datatable.Client)` 和 `datatable.SaveYAMLSide` 会写出规范、确定性的 `version: 1` YAML，仅包含该端读取的列并按结构体声明顺序排列。无类型文档也通过 `RowType` 提供同样的过滤：`doc.FilterSide(rt, datatable.Client)` 先按 `rt` 校验规范文档，再返回不含注释和被裁剪列的干净 `Document`（未填写的可选列保持省略），`doc.MarshalSide(rt, datatable.Client)` 则直接编码写出。
- 加载裁剪后的表：客户端使用同一个行类型 `Drop` 加载裁剪后的 YAML，缺失的 `server` 列保持零值。`server`（或 `client`）列上的 `schema:"required"` 由 `RowType.ValidateRow`、`RowType.ValidateDocument`、`Registry.CheckFS` 和 `datatable.Schema` 对照规范文件校验，而不会在 `LoadYAML`、`LoadCSV` 或 `LoadJSON` 加载裁剪后的表时拦截；`Both` 列上的 `schema:"required"` 以及已出现单元格的值约束始终生效。
- 构建集成：规范数据表文件保留所有列，供服务端直接读取。在 `game.yaml` 的 `assets` 部分添加 `dataTables` 目标（如 `{in: data, out: build/client/data, side: client}`）后，`go tool game assets` 会委托给项目编辑器命令（`-assets`），使用 `editorcmd.Options.DataTables` 中注册的行类型裁剪 `in` 目录下的每份 `.yaml`/`.yml` 数据表。只要 `in` 下有任何数据表未匹配到已注册的行类型，目标就会直接失败，防止数据未经裁剪意外随客户端发布。

## 从电子表格导入

策划可以继续在电子表格中调整数值，同时只把规范的 `version: 1` YAML 提交到仓库：

```sh
go tool game datatable import enemies.csv data/enemies.yaml --header-rows name,comment,type
go tool game datatable import balance.xlsx data/enemies.yaml --sheet Enemies --header-rows name
```

- **规范 YAML 输出**：`game datatable import` 通过 `datatable.Document` 写出 `version: 1` 数据表，字节输出完全确定——对同一份输入重复运行会得到逐字节一致的文件，保证差异评审干净可读。
- **表头行配置（`--header-rows`）**：按顺序声明开头的表头行含义。`name` 为必填项（默认 `name`），`comment`、`type` 与 `side` 为可选项。
  - `comment` 行作为策划说明在导入时跳过。
  - `type` 行指定每列的 `ValueKind`（`string`、`number`、`int`、`uint`、`float`、`bool`、`duration`、`list`、`[]T`、`expr`、`null`）；没有 `type` 行（或该列类型格为空）时通过 `datatable.InferValue` 推断值类型。
  - `side` 行支持 `both`、`client`、`server`（保留在规范 YAML 中，供 `game assets` 按端裁剪）以及 `none` / `-`（导入时直接排除，让策划草稿列不会进入 YAML）。
- **类型校验**：当 `<output.yaml>` 位于拥有项目编辑器命令（`game generate editor` 或 `cmd/editor`）的项目中时，`game datatable import` 会自动通过项目的 `-check` 路径按已注册的 `RowType` 校验输出文件，校验失败时自动回滚输出文件。
- **不要把 `.xlsx` 提交进仓库**：`.xlsx` 工作簿仅作为导入源使用，运行时绝不会读取（`excelize` 依赖被隔离在仅 CLI 可导入的内部包中，游戏与 `pkg/datatable` 永远不会链接它），请不要将其纳入版本控制——仓库中应始终只提交导入后的 `.yaml` 文件。

## YAML 数据表拒绝的内容

YAML 数据表是严格的，拼写错误会在加载时报错，而不是悄悄丢掉一个值：

- 缺少 `version`、版本不是 1，或顶层出现 `version` 和 `rows` 以外的键；
- 没有 `version`/`rows` 映射、直接写成行列表的文件，或 `---` 之后的第二个 YAML 文档；
- 行中或嵌套结构体中不对应任何字段的键（`datatable.ErrUnknownField`），包括标签为 `-` 的字段；
- 同一行、嵌套结构体或 map 中重复设置的键，例如同时写 `hp` 和 `HP`（`datatable.ErrDuplicateField`）；
- 任意层级的合并键（`<<: *defaults`）：锚点和别名在嵌套深度上限内可以加载，但每一行与嵌套映射都要写出自己的键；
- 字段类型容纳不了的值（包括 `NaN`/`Inf` 浮点数或超过嵌套深度上限的结构），例如 `speed: fast`、给 `int8` 写 300，或被 `UnmarshalText` 拒绝的文本；
- 违反 `schema` 结构体标签约束的单元格或行（`datatable.ErrConstraint`）：包括 `required`、`const=V`、`enum=A|B`、`minimum=N`、`maximum=N`、`exclusiveMinimum=N`、`exclusiveMaximum=N`、`minLength=N`、`minItems=N` 和 `maxItems=N`。这些约束统一由 `jsonschema.ParseTag` 解析，并在 `LoadYAML`、`LoadCSV`、`LoadJSON`、`RowType.ValidateCell` 和 `RowType.ValidateRow` 中强制检查。`required` 要求 YAML 或 JSON 的每一行设置该列，且含数据行的 CSV 表头必须包含该列。

行内的错误是 `*datatable.CellError`，带有文件、从 1 开始的行号、列名和值：

```go
var ce *datatable.CellError
if errors.As(err, &ce) {
	log.Printf("%s row %d, %s = %q: %v", ce.File, ce.Row, ce.Field, ce.Value, ce.Err)
}
```

列名先精确匹配，再忽略大小写匹配，所以 `Armor` 和 `armor` 都会填入名为 `Armor` 的字段。CSV 和 JSON 保持各自工具导出的形式：它们没有版本号，类型中不存在的列会被跳过。

## 保存数据表

`MarshalYAML(rows)` 和 `SaveYAML(path, rows)` 写出同一格式，供编辑器或生成数据的脚本使用。输出是确定的：先写 `version`，再按结构体声明顺序写出每一行的每一列，两空格缩进，扁平标量列表写在一行内，结构体或 map 列表使用块样式，紧凑的纯标量结构体与按键排序的 map 写在一行内（较长或含嵌套结构时改用块样式），字符串只在 YAML 需要时加引号，nil 指针写为 `null`，时长写为其 `String` 形式，实现 `encoding.TextMarshaler` 的值通过 `MarshalText` 写出。`SaveYAML` 保存的文件经加载再保存后逐字节不变。nil 列表和空列表都写为 `[]`，nil map 和空 map 都写为 `{}`。非有限浮点数以及不支持的字段类型（接口、通道、函数、非文本键的 map）会报错。

每一列只对应一个字段：如果行类型里有两个字段共用一个列名，例如两个字段都标记为 `hp`，或嵌入结构体的 `name` 与外层结构体自己的 `name`，`LoadYAML` 和 `MarshalYAML` 都会拒绝这个类型，因为两者中只有一个能被写出和读回。请给每个字段各自的标签，或把其中一个标记为 `-`。

```go
if err := datatable.SaveYAML("data/enemies.yaml", enemies); err != nil {
	return err
}
```

## 无类型编辑与行类型校验

不导入每个游戏的 Go 行结构体、直接处理 YAML 数据表的工具和编辑器，可以用 `ParseDocument` 或 `LoadDocument` 将文件打开为无类型的 `*datatable.Document`：

- 每个 `Row` 按有序切片保存 `Cell{Key, Value}`，从而保留每一行自己的键顺序；`Columns()` 按首次出现顺序返回所有行键名的并集，`ColumnKind(col)` 推断 `KindString`、`KindNumber`、`KindBool`、`KindDuration`、`KindList` 或 `KindMap`。
- 未做编辑时 `Marshal` 和 `Save` 返回与输入逐字节完全一致的内容；修改单个标量、内联列表或内联映射单元格时只改动那一行；在结构变更或跨行编辑（`AddRow`、`DeleteRow`、`MoveRow`）后则从保留注释与格式的 YAML AST 确定性地编码。
- 在编辑器的数据表面板中，结构化单元格（`KindMap` 以及映射/结构体列表）先显示紧凑摘要，点击后展开为内联 YAML 编辑器，按已注册的 `RowType` 校验并支持单步撤销/重做。
- `RowTypeFor[T]()` 与 `Registry`（`RegisterRowType[T](reg, pattern)` 或 `RegisterNamedRowType[T](reg, name, pattern)`）按与 `LoadYAML` 完全相同的规则对无类型单元格、行和文档做 Go 结构体类型校验（`ValidateCell`、`ValidateRow`、`ValidateDocument`、`ParseCellText`），将 `encoding.TextUnmarshaler` 列归类为 `KindString`，公开主键、引用与本地化元数据（`ColumnSpec.Key`、`ColumnSpec.Ref`、`ColumnSpec.TextKey`、`RowType.KeyColumn`、`RowType.RefColumns`、`RowType.TextKeyColumns`），并以 `*datatable.CellError` 拒绝未知字段、重复字段、重复主键、类型转换失败以及 `schema` 标签约束违规（`datatable.ErrConstraint`）。

注册表也可以直接检查文件。`reg.CheckFS(os.DirFS(projectDir))` 读取注册模式匹配的 `.yaml` 和 `.yml` 文件，先校验每个文件的行与主键，再按每个条目的逻辑表名（来自 `RegisterNamedRowType` / `RegisterNamed`，未显式命名时取去掉 `.yaml`/`.yml` 扩展名的文件名，见 `Registry.TableName`）跨表检查每个标量和列表 `ref=<table>` 列，并对照同一项目中的所有 YAML 本地化字符串表语言检查每个非空 `textkey` 单元格。每条问题包含相对于所传目录的文件路径、可定位时从 1 开始的行号和列号，以及错误信息。通过 `editorcmd.Options.DataTables` 将注册表传给[项目编辑器命令](editor.md)，即可用 `game check` 运行同样的检查，并在 `game mv -text-key` 中一并重命名数据表的 `textkey` 列。

## 热重载

`NewTable[T](path)` 加载文件并保存其行。`datatablewatch.Watch`（在 `game/datatable/datatablewatch` 中）把它注册到 `hotreload.Watcher`（来自 `game/tooling/hotreload`），每次有效保存后在引擎 goroutine 上用新行回调。`datatable` 本身不依赖任何 NSGo 包，专用服务器可以无头地用它加载数据表；只有游戏客户端链接监视器：

```go
func Game(cx *core.Scope) core.Node {
	enemies, err := datatable.NewTable[Enemy]("data/enemies.yaml")
	if err != nil {
		panic(err)
	}
	w := hotreload.NewWatcher(cx, "data")
	datatablewatch.WatchWithError(enemies, w, func(rows []Enemy, err error) {
		if err != nil {
			log.Printf("enemies.yaml: %v", err) // rows are still the last valid ones
			return
		}
		spawner.SetEnemies(rows)
	})
	// ...
}
```

加载失败的编辑（例如列名拼错）会保留之前的行，`Version` 不变，错误记录在 `LastError` 中；下一次有效保存会替换行并增加 `Version`。`Rows` 返回副本，调用方无法改动数据表内部的行。在发布构建（`-tags release`）中监视器不做任何事，数据表保留启动时加载的行。

## 不可变视图

`Table.View` 返回一个 `View`，其中是数据表当前的行和这批行加载时的 `Version`，两者在同一把锁下一起读取，因此总是来自同一次加载。`View.Rows` 直接返回数据表自己的切片而不复制，每帧读取行的调用方不会产生分配；切片和其中的行是只读的，改动它们会改变其他持有该视图的地方看到的内容。重载会发布新的切片，已有的 `View` 不受影响，所以服务器在比赛开始时固定一个 `View`，把它的 `Version` 与比赛或回放记录一起保存，之后的新比赛才使用重载后的行。`Rows` 仍返回副本。

## 成组重载数据表

用 `datatable.RegisterTable[T](set, name, path)` 注册每个文件和行类型，再调用 `set.Reload()` 一次加载全部数据表。任何文件加载失败，或传给 `NewSet` 的校验函数拒绝候选快照时，`Current()` 都保留上一次的快照。可以在校验函数中检查表间关系，确认它们符合要求后再发布。

`Current()` 返回最新快照，首次成功加载前则返回 nil。比赛期间保留同一个快照，用 `datatable.Rows[T](snapshot, name)` 读取共享行，或用 `datatable.Lookup[T](snapshot, name, key)` 查找单行。行及其中的嵌套值应当只读。重载后发布的新快照具有递增的 `Version()`，现有快照保持原样。[服务器比赛](gameserver.md#数据表)。

用 `table:"boss,ref=monsters"` 声明跨表引用。以该名称注册目标表，并用 `,key` 标记目标表的一个列。引用字段可以是标量，也可以是切片，其值或元素的 Go 类型必须与目标主键一致。成组重载会在发布前检查所有引用。找不到主键时，错误会标出文件、行和列名，上一份快照仍可使用。
