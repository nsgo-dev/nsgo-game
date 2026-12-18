---
title: datatable
description: Load typed tables from YAML, CSV or JSON, with references and errors by cell.
group: Core Concepts
order: 31
---

`game/datatable` loads typed game data, such as enemies, items, levels and quests, into slices of your own Go struct, and reloads it while the game runs when a designer saves the file. Tables are YAML, so designers and AI tools edit them directly and every change reads as a line in review; CSV and JSON exports from spreadsheets and other tools load too.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/datatable"
```

## A table and its type

A row type is a struct. Each field is a column named by its `table` tag, else its `json` tag, else its Go field name; a tag of `-` leaves the field out. Fields can be strings, bools, integers, unsigned integers, floats, `time.Duration`, `*expr.Expr` (from [expr](expr.md)), custom types implementing `encoding.TextUnmarshaler` (decoded through `UnmarshalText` before the Go kind switch, including named string types and structs; implement `encoding.TextMarshaler` as well to save with `MarshalYAML`/`SaveYAML`), nested structs (named or inline), maps with string or `encoding.TextMarshaler`/`encoding.TextUnmarshaler` keys, pointers to these (absent or `null` leaves the pointer nil), and slices of them (including lists of structs or maps).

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

The YAML file is a mapping with a `version`, which is `datatable.FormatVersion` (1), and a `rows` list. Each row is a mapping from column names to values; a column a row leaves out keeps its zero value.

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

`LoadFile[T](path)` picks the reader by extension (`.yaml`, `.yml`, `.csv` or `.json`); `LoadYAML[T](name, data)` reads bytes you already have, such as an embedded file.

```go
enemies, err := datatable.LoadFile[Enemy]("data/enemies.yaml")
```

Add `,key` to designate one string or integer column as the primary key. YAML, CSV, and JSON readers report duplicate keys with the offending cell and the first row that used the key. Unknown options in a `table` tag are an error.

A loaded `Table[Enemy]` can find an enemy with `table.Get("goblin")`. The argument uses the key field's exact Go type. For several reads from the same generation, use `table.View().Get("goblin")`.

## Structured cells (nested structs, maps, and lists of structs)

A YAML data table cell can hold a nested struct, a map, or a slice of structs or maps directly in YAML, with no delimiter syntax or JSON-in-CSV escaping:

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

- **Nested structs** (named struct types, inline struct field types, and anonymous embedded structs) match the same `table`/`json`/Go-name tag rules, refuse unknown fields (`ErrUnknownField`), duplicate fields (`ErrDuplicateField`), merge keys (`<<`), shadowed columns, and `,key`, and enforce `schema` struct tag constraints, `,ref=<table>` cross-table references, `,textkey` localization checks, and `,server`/`,client` side filtering at every nesting level.
- **Maps** take `string`, named string, or `encoding.TextMarshaler`/`encoding.TextUnmarshaler` keys, refuse duplicate keys (`ErrDuplicateField`), and are written with keys sorted deterministically by their marshaled string key.
- **Error paths** inside nested cells name the exact nested location on `*datatable.CellError.Field` (such as `rewards[1].count` or `stats.hp`) and the full document path on `*loaderr.Error.Field` (such as `rows[0].rewards[1].count`), with the offending node's line and column.
- **Canonical layout**: flat scalar lists write inline (`[a, b]`), lists of structs, maps, or nested lists write in block style (one `- ` entry per item), and structs or maps write inline (`{item: gold, count: 50}`) when all values are single-line scalars and fit on one line, or in block style otherwise. Nil or empty lists write as `[]`, and nil or empty maps write as `{}`.
- **CSV and JSON**: `LoadCSV` refuses nested fields with an error pointing to YAML (no new delimiter syntax); `LoadJSON` reads nested JSON objects and arrays as they are.
- **Format version**: the document envelope stays at `version: 1`; the row Go type decides what each cell holds.

## Expression columns

Use `*expr.Expr` (or `[]*expr.Expr`) for computed formulas and unlock conditions so rows carry logic in YAML without Go code. Declare the variables a column may read with `vars=name1|name2` (numbers by default, or `name:bool` / `name:string`) and optional `expr` tag marker; `RowTypeFor[T]` classifies these columns as `KindExpr` (`"expr"`):

```go
type Skill struct {
	ID     string     `table:"id,key"`
	Base   float64    `table:"base"`
	Damage *expr.Expr `table:"damage,expr,vars=base|level|atk"`
	Unlock *expr.Expr `table:"unlock,expr,vars=level|has_key:bool"`
}
```

`LoadYAML`, `LoadCSV`, `LoadJSON` and `Registry.CheckFS` parse and type-check every expression cell at load time and report syntax, unknown-variable, type or cost-limit errors with file, line and column (`*loaderr.Error` wrapping `*datatable.CellError` and `*expr.ParseError`). `MarshalYAML` and `SaveYAML` write each expression's source string back (or `null` when nil) so tables round-trip deterministically.

## Localized text key columns

Store localization keys instead of inline display text by tagging `string` or `[]string` fields with `,textkey`:

```go
type Item struct {
	ID   string   `table:"id,key"`
	Name string   `table:"name,textkey" schema:"required"`
	Desc string   `table:"desc,textkey"`
	Tags []string `table:"tags,textkey"`
}
```

- `textkey` is only valid on `string` and `[]string` fields (any other type, repeated `textkey`, or ignored `-` field is refused when building a `RowType` or loading the table). `RowType.Columns()` reports `ColumnSpec.TextKey` and `RowType.TextKeyColumns()` lists them in declaration order.
- An empty `textkey` cell (omitted, `""`, or empty list) is allowed unless `schema:"required"` (and `minLength=1` / `minItems=1` as needed) says otherwise.
- `Registry.CheckFS` (run by `go tool game check` through the project's editor command) checks every non-empty `textkey` cell against every YAML localization string table in the same project (`strings` and `plurals`), reporting every missing key per locale with file, line, column, and the same wording as the screen check (`row N (locale "ja"): name "item.potion.small" is missing from locale "ja"`).
- `go tool game mv -text-key [-dry-run] <old> <new>` delegates to the project's editor command (`-rename-text-key`) and uses `refs.PlanRenameTextKeyWith` with `opts.DataTables`, so a single rename plan updates screens, YAML string tables, and matching `textkey` cells in data tables in place while leaving comments and non-`textkey` columns untouched.
- In the editor's Data Table panel, `textkey` columns show the resolved string for the editor's current locale next to the key and offer existing project keys as completions. See [l10n](l10n.md#data-table-text-key-columns) for the full localization workflow.

## Server-only and client-only columns

Tag a field with `,server` or `,client` to restrict which side of the game receives that column in built tables. A column without either option defaults to `datatable.Both` and ships to both sides.

```go
type Drop struct {
	ID     string  `table:"id,key" schema:"required"`
	Item   string  `table:"item,ref=items" schema:"required"`
	Weight float64 `table:"weight,server" schema:"required,minimum=0"`
	Note   string  `table:"note,client"`
}
```

- Tag rules: `,server` and `,client` cannot both appear on the same field, neither may be repeated, ignored (`-`) fields cannot declare a side, and primary `,key` columns cannot be restricted to `server` or `client` (so stripped tables keep their keys and load back with the full row type). `ColumnSpec.Side` reports each column's `datatable.Side` (`datatable.Both`, `datatable.Client`, or `datatable.Server`), `RowType.ColumnsForSide(side)` returns the columns visible to a side in struct declaration order, and `datatable.ParseSide` parses `"both"`, `"client"`, and `"server"`.
- Filtering YAML and `Document`: `datatable.MarshalYAMLSide[T](rows, datatable.Client)` and `datatable.SaveYAMLSide` write canonical, deterministic `version: 1` YAML with only the columns read by that side, in struct declaration order. Untyped documents support the same filter through a `RowType`: `doc.FilterSide(rt, datatable.Client)` validates the canonical document against `rt` and returns a clean `Document` (comments and stripped columns omitted, optional absent cells left absent), and `doc.MarshalSide(rt, datatable.Client)` encodes it directly.
- Loading stripped tables: the client loads the stripped YAML with the same row type `Drop`, and missing `server` columns stay at their zero values. `schema:"required"` on a `server` (or `client`) column is enforced against the canonical file by `RowType.ValidateRow`, `RowType.ValidateDocument`, `Registry.CheckFS`, and `datatable.Schema`, not when `LoadYAML`, `LoadCSV`, or `LoadJSON` loads a stripped table; `schema:"required"` on a `Both` column and value constraints on present cells are always enforced.
- Build integration: canonical table files keep every column so the server reads them directly. Add a `dataTables` target to `game.yaml`'s `assets` section (`{in: data, out: build/client/data, side: client}`) so `go tool game assets` delegates to the project's editor command (`-assets`) and strips every `.yaml`/`.yml` table under `in` using the registered row types in `editorcmd.Options.DataTables`. The target fails if any table under `in` matches no registered row type so nothing ships unfiltered by accident.

## Importing from spreadsheets

Designers can keep balancing numbers in a spreadsheet while committing canonical `version: 1` YAML to the repository:

```sh
go tool game datatable import enemies.csv data/enemies.yaml --header-rows name,comment,type
go tool game datatable import balance.xlsx data/enemies.yaml --sheet Enemies --header-rows name
```

- **Canonical YAML output**: `game datatable import` writes a `version: 1` table through `datatable.Document` with deterministic bytes—re-running on the same input produces a byte-identical file so diffs stay clean.
- **Header rows (`--header-rows`)**: names the leading header rows in order. `name` is required (default `name`); `comment`, `type`, and `side` are optional.
  - `comment` rows are skipped as designer notes.
  - `type` rows set each cell's `ValueKind` (`string`, `number`, `int`, `uint`, `float`, `bool`, `duration`, `list`, `[]T`, `expr`, `null`); columns without a `type` row (or with a blank type cell) infer values with `datatable.InferValue`.
  - `side` rows accept `both`, `client`, `server` (kept in the canonical YAML so `game assets` can strip per side) and `none` / `-` (excluded during import so designer-only scratchpad columns never enter the YAML).
- **Typed validation**: when `<output.yaml>` lies inside a project with an editor command (`game generate editor` or `cmd/editor`), `game datatable import` runs the project's typed check (`-check`) against its registered `RowType`s and rolls back the output file on failure.
- **Keep `.xlsx` out of the repository**: `.xlsx` workbooks are an import source only. They are never read at run time (the `excelize` dependency lives in a CLI-only internal package that games and `pkg/datatable` never link) and should not be committed to version control—commit the imported `.yaml` file instead.

## What a YAML table refuses

A YAML table is strict, so a typo is an error at load time rather than a silently missing value:

- a missing `version`, a version other than 1, or a top-level key other than `version` and `rows`;
- a bare list of rows without the `version`/`rows` mapping, or a second YAML document after `---`;
- a row key or nested struct key that names no field (`datatable.ErrUnknownField`), including a field tagged `-`;
- a column, nested struct field, or map key set twice, for example as `hp` and `HP` (`datatable.ErrDuplicateField`);
- a merge key (`<<: *defaults`) at any level: anchors and aliases load (bounded by nesting depth), but each row and nested mapping spells out its own keys;
- a value the field's type cannot hold (including `NaN`/`Inf` floats or values deeper than the nesting limit), such as `speed: fast`, an `int8` of 300, or text that `UnmarshalText` rejects;
- a cell or row that breaks a `schema` struct tag constraint (`datatable.ErrConstraint`): `required`, `const=V`, `enum=A|B`, `minimum=N`, `maximum=N`, `exclusiveMinimum=N`, `exclusiveMaximum=N`, `minLength=N`, `minItems=N`, and `maxItems=N`. The same constraints are parsed by `jsonschema.ParseTag` and enforced in `LoadYAML`, `LoadCSV`, `LoadJSON`, `RowType.ValidateCell`, and `RowType.ValidateRow`. `required` requires a YAML or JSON row to set the column and a CSV table with rows to include it in the header.

Errors inside a row are a `*datatable.CellError` with the file, the 1-based row, the column and the value:

```go
var ce *datatable.CellError
if errors.As(err, &ce) {
	log.Printf("%s row %d, %s = %q: %v", ce.File, ce.Row, ce.Field, ce.Value, ce.Err)
}
```

Column names match exactly first and then without regard to case, so `Armor` and `armor` both fill a field named `Armor`. CSV and JSON stay as their tools export them: they have no version, and columns the type does not have are skipped.

## Saving a table

`MarshalYAML(rows)` and `SaveYAML(path, rows)` write the same format, for an editor or a script that generates data. The output is deterministic: `version` first, then every column of every row in struct declaration order, two-space indentation, flat scalar lists inline, lists of structs/maps in block style, compact scalar-only structs and sorted-key maps inline (and larger or nested ones in block style), strings quoted only where YAML needs it, a nil pointer as `null`, a duration in its `String` form, and any `encoding.TextMarshaler` value through `MarshalText`. A file saved by `SaveYAML`, loaded and saved again is byte for byte the same. A nil list and an empty list are both written as `[]`, and a nil map and an empty map are both written as `{}`. Non-finite floats and unsupported field types (interfaces, channels, functions, maps with non-text keys) are an error.

Every column has one field: a row type in which two fields share a column name, such as two fields tagged `hp` or an embedded struct's `name` and the outer struct's own `name`, is refused by both `LoadYAML` and `MarshalYAML`, because only one of the two could be written or read back. Give each field its own tag, or tag one of them `-`.

```go
if err := datatable.SaveYAML("data/enemies.yaml", enemies); err != nil {
	return err
}
```

## Untyped editing and row-type validation

Tools and editors that work on YAML data tables without importing every game's Go row struct can open a file as an untyped `*datatable.Document` with `ParseDocument` or `LoadDocument`:

- Each `Row` stores an ordered slice of `Cell{Key, Value}` entries so per-row key order is preserved, `Columns()` returns the union of row keys in first-appearance order, and `ColumnKind(col)` infers `KindString`, `KindNumber`, `KindBool`, `KindDuration`, `KindList`, or `KindMap`.
- `Marshal` and `Save` return the exact input bytes when no edits were made, patch only the edited line when a single scalar, inline-list, or inline-map cell changes, and encode deterministically from the preserved YAML AST after structural or multi-line edits (`AddRow`, `DeleteRow`, `MoveRow`).
- In the editor's Data Table panel, structured cells (`KindMap` and lists of maps/structs) display as a compact summary chip and expand to an inline YAML editor validated against the registered `RowType` with single-step undo/redo.
- `RowTypeFor[T]()` and `Registry` (`RegisterRowType[T](reg, pattern)` or `RegisterNamedRowType[T](reg, name, pattern)`) validate untyped cells, rows, and documents against Go struct types with `LoadYAML`'s exact rules (`ValidateCell`, `ValidateRow`, `ValidateDocument`, `ParseCellText`), reporting `encoding.TextUnmarshaler` columns as `KindString`, exposing primary-key, reference, and localization metadata (`ColumnSpec.Key`, `ColumnSpec.Ref`, `ColumnSpec.TextKey`, `RowType.KeyColumn`, `RowType.RefColumns`, `RowType.TextKeyColumns`), and refusing unknown fields, duplicate fields, duplicate primary keys, type-conversion failures, and `schema` tag constraint violations (`datatable.ErrConstraint`) with `*datatable.CellError`.

The registry can also check files directly. `reg.CheckFS(os.DirFS(projectDir))` reads the `.yaml` and `.yml` files matched by the registered patterns, validates each file's rows and primary keys, checks every `ref=<table>` column (scalar and slice) across the matched tables using each entry's registered logical table name (from `RegisterNamedRowType` / `RegisterNamed`) or the matched file's basename without `.yaml`/`.yml` (`Registry.TableName`), and checks every non-empty `textkey` column cell against every YAML localization string table locale in the same project. Each problem carries the file path relative to the supplied directory, the 1-based line and column when known, and a message. Pass the registry to [the project editor command](editor.md) through `editorcmd.Options.DataTables` to run the same checks with `game check` and include data table `textkey` columns in `game mv -text-key`.

## Hot reload

`NewTable[T](path)` loads the file and holds its rows. `datatablewatch.Watch` (in `game/datatable/datatablewatch`) registers it with a `hotreload.Watcher` (from `game/tooling/hotreload`) and calls back on the engine goroutine with the new rows after each valid save. `datatable` itself imports no NSGo package, so a dedicated server loads tables with it headlessly; only the game client links the watcher:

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

An edit that does not load, such as a misspelt column, keeps the previous rows, leaves `Version` unchanged and records the error in `LastError`; the next valid save replaces the rows and increases `Version`. `Rows` returns a copy, so callers cannot change the table's rows. In release builds (`-tags release`) the watcher is a no-op and the table keeps the rows it loaded at start.

## Immutable views

`Table.View` returns a `View` holding the table's current rows and the `Version` they were loaded as, read together under one lock, so the two always come from the same load. `View.Rows` returns the table's own slice without copying it, so a caller reading rows every tick allocates nothing; the slice and its rows are read-only, and changing them changes what every other holder of the view sees. A reload publishes a new slice and leaves an existing `View` unchanged, so a server pins a `View` when a match starts, records its `Version` with the match or replay, and new matches pick up the reloaded rows. `Rows` still returns a copy.

## Reloading a set of tables

Register each file and row type with `datatable.RegisterTable[T](set, name, path)`, then call `set.Reload()` to load them together. If a file cannot load or the validation function supplied to `NewSet` rejects the candidate, `Current()` keeps the previous snapshot. Use the validator to check relationships between tables before they become visible.

`Current()` returns the latest snapshot or nil before the first successful load. Keep that snapshot for the duration of a match. Read its shared rows with `datatable.Rows[T](snapshot, name)` or find one row with `datatable.Lookup[T](snapshot, name, key)`. Treat the rows and nested values as read-only. A later reload advances `snapshot.Version()` on the new publication and leaves existing snapshots intact. [Server matches](gameserver.md#data-tables).

Declare a cross-table reference with `table:"boss,ref=monsters"`. Register the target under that name and mark one of its columns with `,key`. The source field may contain a scalar or a slice whose element type matches the target key's Go type. Set reloading checks every reference before publication. A missing key reports its file, row and column name and leaves the previous snapshot available.
