package datatable_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

type itemID string

type keyedItem struct {
	ID itemID `table:"id,key"`
	HP int    `table:"hp"`
}

func TestPrimaryKeyRejectsDuplicateRowsInEachFormat(t *testing.T) {
	for _, test := range []struct {
		name string
		load func(string, []byte) ([]keyedItem, error)
		data string
		line int
	}{
		{"table.csv", datatable.LoadCSV[keyedItem], "id,hp\nrat,1\nrat,2\n", 3},
		{"table.json", datatable.LoadJSON[keyedItem], "[\n  {\"id\":\"rat\",\"hp\":1},\n  {\"id\":\"rat\",\"hp\":2}\n]", 3},
		{"table.yaml", datatable.LoadYAML[keyedItem], "version: 1\nrows:\n  - id: rat\n    hp: 1\n  - id: rat\n    hp: 2\n", 5},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := test.load(test.name, []byte(test.data))
			var located *loaderr.Error
			var cell *datatable.CellError
			if !errors.Is(err, datatable.ErrDuplicateKey) || !errors.As(err, &located) || !errors.As(err, &cell) {
				t.Fatalf("expected a located duplicate-key CellError, got %v", err)
			}
			if located.Line != test.line || located.Column <= 0 || cell.File != test.name || cell.Row != 2 ||
				cell.Field != "id" || cell.Value != "rat" || !strings.Contains(cell.Error(), "first used on row 1") {
				t.Fatalf("incorrect duplicate error location: %+v; %+v", located, cell)
			}
		})
	}
	if _, err := datatable.MarshalYAML([]keyedItem{{ID: "rat"}, {ID: "rat"}}); !errors.Is(err, datatable.ErrDuplicateKey) {
		t.Fatalf("marshal duplicate error = %v", err)
	}
	doc, err := datatable.ParseDocument("items.yaml", []byte("version: 1\nrows: [{id: rat}, {id: rat}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	rowType, err := datatable.RowTypeFor[keyedItem]()
	if err != nil {
		t.Fatal(err)
	}
	if err := rowType.ValidateDocument("items.yaml", doc); !errors.Is(err, datatable.ErrDuplicateKey) {
		t.Fatalf("document validation duplicate error = %v", err)
	}
}

func TestTableAndViewLookupKeepTheCorrectGeneration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "items.yaml")
	if err := os.WriteFile(path, []byte("version: 1\nrows: [{id: rat, hp: 1}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	table, err := datatable.NewTable[keyedItem](path)
	if err != nil {
		t.Fatal(err)
	}
	old := table.View()
	if got, ok := table.Get(itemID("rat")); !ok || got.HP != 1 {
		t.Fatalf("lookup = %+v, %t", got, ok)
	}
	for _, key := range []any{"rat", []string{"rat"}, itemID("missing")} {
		if _, ok := table.Get(key); ok {
			t.Fatalf("unexpected lookup match for %T %v", key, key)
		}
	}
	if err := table.ReloadBytes([]byte("version: 1\nrows: [{id: rat, hp: 2}, {id: fox, hp: 4}]\n")); err != nil {
		t.Fatal(err)
	}
	if err := table.ReloadBytes([]byte("version: 1\nrows: [{id: rat}, {id: rat}]\n")); !errors.Is(err, datatable.ErrDuplicateKey) {
		t.Fatalf("bad reload error = %v", err)
	}
	if got, ok := old.Get(itemID("rat")); !ok || got.HP != 1 || old.Version() != 1 {
		t.Fatalf("old view lookup = %+v, %t at %d", got, ok, old.Version())
	}
	if got, ok := table.Get(itemID("rat")); !ok || got.HP != 2 || table.Version() != 2 {
		t.Fatalf("current lookup = %+v, %t at %d", got, ok, table.Version())
	}
}

func TestPrimaryKeyRejectsInvalidTagOptions(t *testing.T) {
	type unknown struct {
		ID string `table:"id,unique"`
	}
	type two struct {
		ID   int `table:"id,key"`
		Code int `table:"code,key"`
	}
	type pointer struct {
		ID *int `table:"id,key"`
	}
	if _, err := datatable.RowTypeFor[unknown](); err == nil || !strings.Contains(err.Error(), "unknown table tag options") {
		t.Fatalf("unknown option = %v", err)
	}
	if _, err := datatable.RowTypeFor[two](); err == nil || !strings.Contains(err.Error(), "two primary keys") {
		t.Fatalf("two keys = %v", err)
	}
	if _, err := datatable.RowTypeFor[pointer](); err == nil || !strings.Contains(err.Error(), "key must be a string or integer") {
		t.Fatalf("pointer key = %v", err)
	}
}
