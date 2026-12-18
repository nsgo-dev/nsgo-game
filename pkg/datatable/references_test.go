package datatable_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
)

type dungeon struct {
	ID       itemID   `table:"id,key"`
	Boss     itemID   `table:"boss,ref=monsters"`
	Monsters []itemID `table:"monsters,ref=monsters"`
}

func TestSetChecksScalarAndListReferencesBeforePublishing(t *testing.T) {
	var set datatable.Set
	dir := t.TempDir()
	monsters := filepath.Join(dir, "monsters.yaml")
	dungeons := filepath.Join(dir, "dungeons.yaml")
	writeSetTable(t, monsters, []byte("version: 1\nrows: [{id: rat, hp: 3}, {id: owl, hp: 8}]\n"))
	writeSetTable(t, dungeons, []byte("version: 1\nrows: [{id: mine, boss: owl, monsters: [rat, owl]}]\n"))
	if err := datatable.RegisterTable[dungeon](&set, "dungeons", dungeons); err != nil {
		t.Fatal(err)
	}
	if err := datatable.RegisterTable[keyedItem](&set, "monsters", monsters); err != nil {
		t.Fatal(err)
	}
	reloadSet(t, &set)
	old := set.Current()
	yard, ok := datatable.Lookup[dungeon](old, "dungeons", itemID("mine"))
	if !ok || yard.Boss != "owl" {
		t.Fatalf("dungeon = %+v, found %t", yard, ok)
	}
	for _, attempt := range []struct {
		field, data string
	}{
		{"boss", "version: 1\nrows: [{id: mine, boss: bat, monsters: [rat]}]\n"},
		{"monsters", "version: 1\nrows: [{id: mine, boss: owl, monsters: [rat, bat]}]\n"},
	} {
		writeSetTable(t, dungeons, []byte(attempt.data))
		err := set.Reload()
		var cell *datatable.CellError
		if !errors.Is(err, datatable.ErrDanglingReference) || !errors.As(err, &cell) {
			t.Fatalf("expected a dangling reference on %s, got %v", attempt.field, err)
		}
		if cell.File != dungeons || cell.Row != 1 || cell.Field != attempt.field || cell.Value != "bat" {
			t.Fatalf("incorrect reference diagnostic: %+v", cell)
		}
		if set.Current() != old {
			t.Fatal("an invalid reference replaced the previous version")
		}
	}
	writeSetTable(t, dungeons, []byte("version: 1\nrows: [{id: mine, boss: bat, monsters: [rat, bat]}]\n"))
	writeSetTable(t, monsters, []byte("version: 1\nrows: [{id: rat, hp: 3}, {id: bat, hp: 9}]\n"))
	reloadSet(t, &set)
	current := set.Current()
	if bat, ok := datatable.Lookup[keyedItem](current, "monsters", itemID("bat")); !ok || bat.HP != 9 || current.Version() != 2 {
		t.Fatalf("bat = %+v, found %t at version %d", bat, ok, current.Version())
	}
	if _, ok := datatable.Lookup[keyedItem](current, "monsters", "bat"); ok {
		t.Fatal("lookup accepted a different Go key type")
	}
	if owl, ok := datatable.Lookup[keyedItem](old, "monsters", itemID("owl")); !ok || owl.HP != 8 || old.Version() != 1 {
		t.Fatalf("previous snapshot changed: owl = %+v, found %t, at version %d", owl, ok, old.Version())
	}
	if allocs := testing.AllocsPerRun(100, func() {
		if _, ok := datatable.Lookup[keyedItem](current, "monsters", itemID("bat")); !ok {
			t.Fatal("indexed lookup did not find bat")
		}
	}); allocs != 0 {
		t.Fatalf("snapshot lookup allocated %g times", allocs)
	}
}

func TestSetRejectsAReferenceWithMissingOrIncompatibleTarget(t *testing.T) {
	var set datatable.Set
	dir := t.TempDir()
	dungeons := filepath.Join(dir, "dungeons.yaml")
	writeSetTable(t, dungeons, []byte("version: 1\nrows: []\n"))
	if err := datatable.RegisterTable[dungeon](&set, "dungeons", dungeons); err != nil {
		t.Fatal(err)
	}
	if err := set.Reload(); err == nil || !strings.Contains(err.Error(), "needs a registered primary key") {
		t.Fatalf("missing target error = %v", err)
	}
	type numericMonster struct {
		ID uint64 `table:"id,key"`
	}
	monsters := filepath.Join(dir, "monsters.yaml")
	writeSetTable(t, monsters, []byte("version: 1\nrows: []\n"))
	if err := datatable.RegisterTable[numericMonster](&set, "monsters", monsters); err != nil {
		t.Fatal(err)
	}
	if err := set.Reload(); err == nil || !strings.Contains(err.Error(), "want uint64") {
		t.Fatalf("wrong target type error = %v", err)
	}
	if set.Current() != nil {
		t.Fatal("an invalid schema published a snapshot")
	}
}
