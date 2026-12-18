package datatable_test

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
)

func TestSetPublishesOnlyCompleteValidatedSnapshots(t *testing.T) {
	mismatch := errors.New("table generations differ")
	set := datatable.NewSet(func(next *datatable.Snapshot) error {
		left := datatable.Rows[genRow](next, "left")
		right := datatable.Rows[genRow](next, "right")
		if left[0].Gen != right[0].Gen {
			return mismatch
		}
		return nil
	})
	const initial = 1
	left := registerSetTable(t, set, "left", initial)
	right := registerSetTable(t, set, "right", initial)
	if err := datatable.RegisterTable[genRow](set, "left", right); err == nil {
		t.Fatal("a duplicate name replaced a registered table")
	}
	reloadSet(t, set)
	original := set.Current()
	writeSetTable(t, left, genYAML(2, 1))
	writeSetTable(t, right, []byte("version: 1\nrows: [{gen: wrong}]\n"))
	if err := set.Reload(); err == nil || set.Current() != original {
		t.Fatalf("failed parse replaced the current snapshot: error = %v", err)
	}
	writeSetTable(t, right, genYAML(3, 1))
	if err := set.Reload(); !errors.Is(err, mismatch) || set.Current() != original {
		t.Fatalf("failed validation replaced the current snapshot: error = %v", err)
	}
	writeSetTable(t, right, genYAML(2, 1))
	reloadSet(t, set)
	current := set.Current()
	if current.Version() != 2 || datatable.Rows[genRow](current, "left")[0].Gen != 2 {
		t.Fatalf("new publication = version %d, rows %v", current.Version(), datatable.Rows[genRow](current, "left"))
	}
	if original.Version() != initial || datatable.Rows[genRow](original, "left")[0].Gen != initial {
		t.Fatal("the retained snapshot changed after reload")
	}
	if datatable.Rows[string](current, "left") != nil || datatable.Rows[genRow](current, "missing") != nil {
		t.Fatal("wrong row type or missing table returned rows")
	}
	if allocs := testing.AllocsPerRun(100, func() {
		if len(datatable.Rows[genRow](set.Current(), "left")) != 1 {
			t.Fatal("wrong row count")
		}
	}); allocs != 0 {
		t.Fatalf("reading a set snapshot took %g allocations", allocs)
	}
}

func TestSetReadersSeeOneVersionAcrossTables(t *testing.T) {
	var set datatable.Set
	left := registerSetTable(t, &set, "left", 1)
	right := registerSetTable(t, &set, "right", 1)
	reloadSet(t, &set)
	stop := make(chan struct{})
	var readers sync.WaitGroup
	defer func() {
		close(stop)
		readers.Wait()
	}()
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				snapshot := set.Current()
				left := datatable.Rows[genRow](snapshot, "left")[0].Gen
				right := datatable.Rows[genRow](snapshot, "right")[0].Gen
				if left != snapshot.Version() || right != snapshot.Version() {
					t.Errorf("snapshot version = %d, left = %d, right = %d", snapshot.Version(), left, right)
					return
				}
			}
		})
	}
	for generation := uint64(2); generation <= 30; generation++ {
		rows := genYAML(generation, 1)
		writeSetTable(t, left, rows)
		writeSetTable(t, right, rows)
		reloadSet(t, &set)
	}
}

func registerSetTable(t *testing.T, set *datatable.Set, name string, generation uint64) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name+".yaml")
	writeSetTable(t, path, genYAML(generation, 1))
	if err := datatable.RegisterTable[genRow](set, name, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeSetTable(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func reloadSet(t *testing.T, set *datatable.Set) {
	t.Helper()
	if err := set.Reload(); err != nil {
		t.Fatal(err)
	}
}
