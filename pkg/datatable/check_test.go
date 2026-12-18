package datatable_test

import (
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/expr"
)

func TestRegistryCheckFS(t *testing.T) {
	type item struct {
		ID string `table:"id"`
		HP int    `table:"hp"`
	}
	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[item](reg, "data/**/*"); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{
		"data/a.yaml":            {Data: []byte("version: 1\nrows:\n  - id: wolf\n    hp: many\n")},
		"data/forest/b.yaml":     {Data: []byte("version: 2\nrows: []\n")},
		"data/forest/c.YML":      {Data: []byte("version: 1\nrows: [{id: wolf, hp: 8, HP: 9}]\n")},
		"data/good.yaml":         {Data: []byte("version: 1\nrows: [{id: wolf, hp: 8}]\n")},
		"data/testdata/bad.yaml": {Data: []byte("broken")},
		"data/.hidden/bad.yaml":  {Data: []byte("broken")},
		"data/_ignored/bad.yaml": {Data: []byte("broken")},
		"data/skip.txt":          {Data: []byte("broken")},
		"elsewhere/bad.yaml":     {Data: []byte("broken")},
	}
	got := reg.CheckFS(files)
	want := []datatable.Problem{
		{File: "data/a.yaml", Line: 4, Column: 5, Message: `row 1, field "hp"`},
		{File: "data/forest/b.yaml", Line: 1, Column: 10, Message: "unsupported version 2"},
		{File: "data/forest/c.YML", Line: 2, Column: 26, Message: "duplicate field"},
	}
	if len(got) != len(want) {
		t.Fatalf("CheckFS = %+v, want %d problems", got, len(want))
	}
	for i, p := range got {
		w := want[i]
		if p.File != w.File || p.Line != w.Line || p.Column != w.Column || !strings.Contains(p.Message, w.Message) {
			t.Errorf("problem %d = %+v, want %+v", i, p, w)
		}
	}
	var none *datatable.Registry
	if got := none.CheckFS(files); len(got) != 0 {
		t.Fatalf("nil registry returned problems: %+v", got)
	}
}

func TestRegistryColumnMetadataAndNamedTableBindings(t *testing.T) {
	type boss struct {
		ID string `table:"id,key"`
		HP int    `table:"hp"`
	}
	type dungeon struct {
		ID       string   `table:"id,key"`
		Boss     string   `table:"boss,ref=bosses"`
		Monsters []string `table:"monster_pool,ref=monsters"`
	}

	rt, err := datatable.RowTypeFor[dungeon]()
	if err != nil {
		t.Fatal(err)
	}
	keyCol, ok := rt.KeyColumn()
	if !ok || keyCol.Name != "id" || !keyCol.Key || keyCol.Ref != "" {
		t.Fatalf("KeyColumn = %+v, %t; want id key", keyCol, ok)
	}
	refs := rt.RefColumns()
	if len(refs) != 2 || refs[0].Name != "boss" || refs[0].Ref != "bosses" || refs[1].Name != "monster_pool" || refs[1].Ref != "monsters" {
		t.Fatalf("RefColumns = %+v", refs)
	}

	reg := datatable.NewRegistry()
	if err := datatable.RegisterNamedRowType[boss](reg, "", "data/bosses.yaml"); err == nil {
		t.Fatal("RegisterNamedRowType accepted empty name")
	}
	if err := datatable.RegisterNamedRowType[boss](reg, "bosses", "data/enemy_bosses.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := datatable.RegisterNamedRowType[boss](reg, "bosses", "data/other_bosses.yaml"); err == nil {
		t.Fatal("RegisterNamedRowType accepted duplicate table name on a different pattern")
	}
	if err := datatable.RegisterRowType[dungeon](reg, "data/dungeons.yaml"); err != nil {
		t.Fatal(err)
	}
	if got := reg.TableName("data/enemy_bosses.yaml"); got != "bosses" {
		t.Fatalf("TableName(enemy_bosses.yaml) = %q, want bosses", got)
	}
	if got := reg.TableName("data/dungeons.yaml"); got != "dungeons" {
		t.Fatalf("TableName(dungeons.yaml) = %q, want dungeons", got)
	}
	if got := reg.TableName("data/unregistered.yaml"); got != "" {
		t.Fatalf("TableName(unregistered.yaml) = %q, want empty", got)
	}
}

func TestRegistryCheckFSReferencesAndDuplicateKeyPositions(t *testing.T) {
	type boss struct {
		ID string `table:"id,key"`
		HP int    `table:"hp"`
	}
	type dungeon struct {
		ID       string   `table:"id,key"`
		Boss     string   `table:"boss,ref=bosses"`
		Monsters []string `table:"monster_pool,ref=monsters"`
	}

	reg := datatable.NewRegistry()
	if err := datatable.RegisterNamedRowType[boss](reg, "bosses", "data/enemy_bosses.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := datatable.RegisterRowType[boss](reg, "data/monsters.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := datatable.RegisterRowType[dungeon](reg, "data/dungeons/*.yaml"); err != nil {
		t.Fatal(err)
	}

	files := fstest.MapFS{
		"data/enemy_bosses.yaml":          {Data: []byte("version: 1\nrows:\n  - id: owl\n    hp: 80\n")},
		"data/monsters.yaml":              {Data: []byte("version: 1\nrows:\n  - id: rat\n    hp: 3\n  - id: slime\n    hp: 5\n")},
		"data/dungeons/a_ok.yaml":         {Data: []byte("version: 1\nrows:\n  - id: mine\n    boss: owl\n    monster_pool: [rat, slime]\n")},
		"data/dungeons/b_bad_scalar.yaml": {Data: []byte("version: 1\nrows:\n  - id: crypt\n    boss: dragon\n    monster_pool: [rat]\n")},
		"data/dungeons/c_bad_list.yaml":   {Data: []byte("version: 1\nrows:\n  - id: cave\n    boss: owl\n    monster_pool: [rat, bat]\n")},
		"data/dungeons/d_dup_key.yaml":    {Data: []byte("version: 1\nrows:\n  - id: crypt\n    boss: owl\n    monster_pool: [rat]\n  - id: crypt\n    boss: owl\n    monster_pool: [slime]\n")},
	}

	got := reg.CheckFS(files)
	want := []datatable.Problem{
		{File: "data/dungeons/b_bad_scalar.yaml", Line: 4, Column: 5, Message: `unknown referenced key in table "bosses"`},
		{File: "data/dungeons/c_bad_list.yaml", Line: 5, Column: 5, Message: `unknown referenced key in table "monsters"`},
		{File: "data/dungeons/d_dup_key.yaml", Line: 6, Column: 5, Message: `duplicate primary key: first used on row 1`},
	}
	if len(got) != len(want) {
		t.Fatalf("CheckFS = %+v, want %d problems", got, len(want))
	}
	for i, p := range got {
		w := want[i]
		if p.File != w.File || p.Line != w.Line || p.Column != w.Column || !strings.Contains(p.Message, w.Message) {
			t.Errorf("problem %d = %+v, want %+v", i, p, w)
		}
	}
}

func TestRegistryCheckFSRefTargetErrorsAndBrokenTargetSkip(t *testing.T) {
	type unkeyed struct {
		ID string `table:"id"`
	}
	type intBoss struct {
		ID int `table:"id,key"`
	}
	type dungeon struct {
		ID   string `table:"id,key"`
		Boss string `table:"boss,ref=bosses"`
	}

	t.Run("missing or unkeyed target", func(t *testing.T) {
		reg := datatable.NewRegistry()
		_ = datatable.RegisterRowType[unkeyed](reg, "data/bosses.yaml")
		_ = datatable.RegisterRowType[dungeon](reg, "data/dungeons.yaml")
		files := fstest.MapFS{
			"data/bosses.yaml":   {Data: []byte("version: 1\nrows: [{id: owl}]\n")},
			"data/dungeons.yaml": {Data: []byte("version: 1\nrows: [{id: mine, boss: owl}]\n")},
		}
		got := reg.CheckFS(files)
		if len(got) != 1 || got[0].File != "data/dungeons.yaml" || !strings.Contains(got[0].Message, "needs a registered primary key") {
			t.Fatalf("CheckFS = %+v", got)
		}
	})

	t.Run("incompatible target key type", func(t *testing.T) {
		reg := datatable.NewRegistry()
		_ = datatable.RegisterRowType[intBoss](reg, "data/bosses.yaml")
		_ = datatable.RegisterRowType[dungeon](reg, "data/dungeons.yaml")
		files := fstest.MapFS{
			"data/bosses.yaml":   {Data: []byte("version: 1\nrows: [{id: 1}]\n")},
			"data/dungeons.yaml": {Data: []byte("version: 1\nrows: [{id: mine, boss: owl}]\n")},
		}
		got := reg.CheckFS(files)
		if len(got) != 1 || got[0].File != "data/dungeons.yaml" || !strings.Contains(got[0].Message, "want int") {
			t.Fatalf("CheckFS = %+v", got)
		}
	})

	t.Run("broken target reports only target error", func(t *testing.T) {
		type keyedBoss struct {
			ID string `table:"id,key"`
			HP int    `table:"hp"`
		}
		reg := datatable.NewRegistry()
		_ = datatable.RegisterRowType[keyedBoss](reg, "data/bosses.yaml")
		_ = datatable.RegisterRowType[dungeon](reg, "data/dungeons.yaml")
		files := fstest.MapFS{
			"data/bosses.yaml":   {Data: []byte("version: 1\nrows: [{id: owl, hp: bad}]\n")},
			"data/dungeons.yaml": {Data: []byte("version: 1\nrows: [{id: mine, boss: owl}]\n")},
		}
		got := reg.CheckFS(files)
		if len(got) != 1 || got[0].File != "data/bosses.yaml" {
			t.Fatalf("CheckFS = %+v, want only bosses.yaml error", got)
		}
	})
}

func TestTextKeyTagValidationAndMetadata(t *testing.T) {
	type customKey string
	type validRow struct {
		ID      string      `table:"id,key"`
		Name    string      `table:"name,textkey"`
		Desc    customKey   `table:"desc,textkey"`
		Tags    []string    `table:"tags,textkey"`
		AltTags []customKey `table:"alt_tags,textkey"`
		Plain   string      `table:"plain"`
	}

	rt, err := datatable.RowTypeFor[validRow]()
	if err != nil {
		t.Fatalf("RowTypeFor(validRow): %v", err)
	}
	cols := rt.Columns()
	if len(cols) != 6 {
		t.Fatalf("len(Columns) = %d, want 6", len(cols))
	}
	wantFlags := []bool{false, true, true, true, true, false}
	for i, want := range wantFlags {
		if cols[i].TextKey != want {
			t.Errorf("Columns[%d] (%s).TextKey = %t, want %t", i, cols[i].Name, cols[i].TextKey, want)
		}
	}
	tkCols := rt.TextKeyColumns()
	if len(tkCols) != 4 || tkCols[0].Name != "name" || tkCols[1].Name != "desc" || tkCols[2].Name != "tags" || tkCols[3].Name != "alt_tags" {
		t.Fatalf("TextKeyColumns = %+v", tkCols)
	}

	// Verify textkey is refused on non-string / non-[]string types, repeated, and ignored fields.
	badCases := []struct {
		name string
		fn   func() (*datatable.RowType, error)
		want string
	}{
		{"int", func() (*datatable.RowType, error) {
			type r struct {
				X int `table:"x,textkey"`
			}
			return datatable.RowTypeFor[r]()
		}, "requires string or []string"},
		{"bool", func() (*datatable.RowType, error) {
			type r struct {
				X bool `table:"x,textkey"`
			}
			return datatable.RowTypeFor[r]()
		}, "requires string or []string"},
		{"float64", func() (*datatable.RowType, error) {
			type r struct {
				X float64 `table:"x,textkey"`
			}
			return datatable.RowTypeFor[r]()
		}, "requires string or []string"},
		{"pointer to string", func() (*datatable.RowType, error) {
			type r struct {
				X *string `table:"x,textkey"`
			}
			return datatable.RowTypeFor[r]()
		}, "requires string or []string"},
		{"slice of int", func() (*datatable.RowType, error) {
			type r struct {
				X []int `table:"x,textkey"`
			}
			return datatable.RowTypeFor[r]()
		}, "requires string or []string"},
		{"slice of *string", func() (*datatable.RowType, error) {
			type r struct {
				X []*string `table:"x,textkey"`
			}
			return datatable.RowTypeFor[r]()
		}, "requires string or []string"},
		{"duration", func() (*datatable.RowType, error) {
			type r struct {
				X time.Duration `table:"x,textkey"`
			}
			return datatable.RowTypeFor[r]()
		}, "requires string or []string"},
		{"expr", func() (*datatable.RowType, error) {
			type r struct {
				X *expr.Expr `table:"x,textkey"`
			}
			return datatable.RowTypeFor[r]()
		}, "requires string or []string"},
		{"repeated textkey", func() (*datatable.RowType, error) {
			type r struct {
				X string `table:"x,textkey,textkey"`
			}
			return datatable.RowTypeFor[r]()
		}, "repeated textkey"},
		{"ignored column", func() (*datatable.RowType, error) {
			type r struct {
				X string `table:"-,textkey"`
			}
			return datatable.RowTypeFor[r]()
		}, "ignored column"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.fn(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RowTypeFor(%s) = %v, want error containing %q", tc.name, err, tc.want)
			}
		})
	}
}

func TestRegistryCheckFSTextKeysPerLocaleAndPositions(t *testing.T) {
	type item struct {
		ID   string   `table:"id,key"`
		Name string   `table:"name,textkey" schema:"required"`
		Desc string   `table:"desc,textkey"`
		Tags []string `table:"tags,textkey"`
	}
	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[item](reg, "data/items.yaml"); err != nil {
		t.Fatal(err)
	}

	const enTable = `version: 1
locale: en
strings:
  item.potion.name: Small Potion
  item.potion.desc: Restores 25 HP.
  item.tag.heal: Healing
  item.only_en: Only English
plurals:
  item.arrows:
    one: "{count} arrow"
    other: "{count} arrows"
`
	const jaTable = `version: 1
locale: ja
strings:
  item.potion.name: 小ポーション
  item.potion.desc: HPを25回復する。
  item.tag.heal: 回復
plurals:
  item.arrows:
    other: "矢{count}本"
`

	t.Run("all keys present and empty cells allowed", func(t *testing.T) {
		files := fstest.MapFS{
			"game.yaml":       {Data: []byte("version: 2\nname: Demo\nid: dev.example.demo\n")},
			"locales/en.yaml": {Data: []byte(enTable)},
			"locales/ja.yaml": {Data: []byte(jaTable)},
			"data/items.yaml": {Data: []byte("version: 1\nrows:\n  - id: potion\n    name: item.potion.name\n    desc: \"\"\n    tags: [item.tag.heal, item.arrows, \"\"]\n  - id: empty_desc\n    name: item.potion.name\n    tags: []\n")},
		}
		if got := reg.CheckFS(files); len(got) != 0 {
			t.Fatalf("CheckFS = %+v, want no problems", got)
		}
	})

	t.Run("missing keys reported per locale with exact line and column", func(t *testing.T) {
		const itemsYAML = `version: 1
rows:
  - id: potion
    name: item.only_en
    desc: item.missing_all
    tags:
      - item.tag.heal
      - item.tag.missing
`
		files := fstest.MapFS{
			"game.yaml":       {Data: []byte("version: 2\nname: Demo\nid: dev.example.demo\n")},
			"locales/en.yaml": {Data: []byte(enTable)},
			"locales/ja.yaml": {Data: []byte(jaTable)},
			"data/items.yaml": {Data: []byte(itemsYAML)},
		}
		got := reg.CheckFS(files)
		want := []datatable.Problem{
			{File: "data/items.yaml", Line: 4, Column: 5, Message: `row 1 (locale "ja"): name "item.only_en" is missing from locale "ja"`},
			{File: "data/items.yaml", Line: 5, Column: 5, Message: `row 1 (locale "en"): desc "item.missing_all" is missing from locale "en"`},
			{File: "data/items.yaml", Line: 5, Column: 5, Message: `row 1 (locale "ja"): desc "item.missing_all" is missing from locale "ja"`},
			{File: "data/items.yaml", Line: 8, Column: 9, Message: `row 1 (locale "en"): tags "item.tag.missing" is missing from locale "en"`},
			{File: "data/items.yaml", Line: 8, Column: 9, Message: `row 1 (locale "ja"): tags "item.tag.missing" is missing from locale "ja"`},
		}
		if len(got) != len(want) {
			t.Fatalf("CheckFS = %+v, want %d problems:\n%+v", got, len(want), want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("problem %d = %+v, want %+v", i, got[i], want[i])
			}
		}
	})

	t.Run("inline sequence list reports exact element column", func(t *testing.T) {
		const itemsYAML = "version: 1\nrows:\n  - id: potion\n    name: item.potion.name\n    tags: [item.tag.heal, item.only_en]\n"
		files := fstest.MapFS{
			"locales/en.yaml": {Data: []byte(enTable)},
			"locales/ja.yaml": {Data: []byte(jaTable)},
			"data/items.yaml": {Data: []byte(itemsYAML)},
		}
		got := reg.CheckFS(files)
		if len(got) != 1 {
			t.Fatalf("CheckFS = %+v, want 1 problem", got)
		}
		want := datatable.Problem{
			File:    "data/items.yaml",
			Line:    5,
			Column:  27,
			Message: `row 1 (locale "ja"): tags "item.only_en" is missing from locale "ja"`,
		}
		if got[0] != want {
			t.Fatalf("got %+v, want %+v", got[0], want)
		}
	})

	t.Run("required textkey refuses omitted column", func(t *testing.T) {
		files := fstest.MapFS{
			"locales/en.yaml": {Data: []byte(enTable)},
			"data/items.yaml": {Data: []byte("version: 1\nrows:\n  - id: potion\n    desc: item.potion.desc\n")},
		}
		got := reg.CheckFS(files)
		if len(got) != 1 || got[0].Line != 3 || !strings.Contains(got[0].Message, `missing required column "name"`) {
			t.Fatalf("CheckFS = %+v, want missing required column name at line 3", got)
		}
	})

	t.Run("no string tables skips textkey checks", func(t *testing.T) {
		files := fstest.MapFS{
			"data/items.yaml": {Data: []byte("version: 1\nrows:\n  - id: potion\n    name: item.untranslated\n")},
		}
		if got := reg.CheckFS(files); len(got) != 0 {
			t.Fatalf("CheckFS without string tables = %+v, want none", got)
		}
	})

	t.Run("empty locale string table still flags missing keys", func(t *testing.T) {
		files := fstest.MapFS{
			"locales/en.yaml": {Data: []byte(enTable)},
			"locales/ja.yaml": {Data: []byte("version: 1\nlocale: ja\n")},
			"data/items.yaml": {Data: []byte("version: 1\nrows:\n  - id: potion\n    name: item.potion.name\n")},
		}
		got := reg.CheckFS(files)
		if len(got) != 1 || got[0].Message != `row 1 (locale "ja"): name "item.potion.name" is missing from locale "ja"` {
			t.Fatalf("CheckFS = %+v", got)
		}
	})
}
