package datatable_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
)

// genRow records the reload generation that produced it, so a test can check that a view's rows and version come from the same publication.
type genRow struct {
	Gen uint64 `yaml:"gen"`
}

// genYAML returns a table of n rows whose gen column is gen.
func genYAML(gen uint64, n int) []byte {
	var b strings.Builder
	b.WriteString("version: 1\nrows:\n")
	for range n {
		fmt.Fprintf(&b, "  - gen: %d\n", gen)
	}
	return []byte(b.String())
}

func newGenTable(t *testing.T) *datatable.Table[genRow] {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gen.yaml")
	if err := os.WriteFile(path, genYAML(1, 1), 0o600); err != nil {
		t.Fatal(err)
	}
	tbl, err := datatable.NewTable[genRow](path)
	if err != nil {
		t.Fatal(err)
	}
	return tbl
}

func TestTableViewPinsRowsAndVersionAcrossReload(t *testing.T) {
	tbl := newGenTable(t)
	old := tbl.View()
	if old.Version() != 1 || len(old.Rows()) != 1 || old.Rows()[0].Gen != 1 {
		t.Fatalf("old view = version %d rows %v", old.Version(), old.Rows())
	}
	if err := tbl.ReloadBytes(genYAML(2, 2)); err != nil {
		t.Fatal(err)
	}
	next := tbl.View()
	if next.Version() != 2 || len(next.Rows()) != 2 || next.Rows()[0].Gen != 2 {
		t.Fatalf("next view = version %d rows %v", next.Version(), next.Rows())
	}
	if old.Version() != 1 || len(old.Rows()) != 1 || old.Rows()[0].Gen != 1 {
		t.Fatalf("old view changed after reload: version %d rows %v", old.Version(), old.Rows())
	}

	if err := tbl.ReloadBytes([]byte("version: 1\nrows:\n  - gen: nope\n")); err == nil {
		t.Fatal("ReloadBytes accepted an invalid table")
	}
	if got := tbl.View(); got.Version() != 2 || len(got.Rows()) != 2 {
		t.Fatalf("failed reload changed the view: version %d rows %v", got.Version(), got.Rows())
	}
}

func TestTableViewRowsAndVersionAgreeUnderConcurrentReload(t *testing.T) {
	tbl := newGenTable(t)
	const reloads = 200
	payloads := make([][]byte, reloads)
	for i := range payloads {
		payloads[i] = genYAML(uint64(i+2), 3)
	}

	var wg sync.WaitGroup
	done := make(chan struct{})
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				v := tbl.View()
				for _, r := range v.Rows() {
					if r.Gen != v.Version() {
						errs <- fmt.Errorf("view version %d holds a row from generation %d", v.Version(), r.Gen)
						return
					}
				}
			}
		}()
	}
	for _, p := range payloads {
		if err := tbl.ReloadBytes(p); err != nil {
			t.Fatal(err)
		}
	}
	close(done)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if got := tbl.View().Version(); got != reloads+1 {
		t.Fatalf("final version = %d, want %d", got, reloads+1)
	}
}

func TestTableViewDoesNotAllocate(t *testing.T) {
	tbl := newGenTable(t)
	allocs := testing.AllocsPerRun(100, func() {
		v := tbl.View()
		if len(v.Rows()) != 1 {
			t.Fatal("unexpected row count")
		}
	})
	if allocs != 0 {
		t.Fatalf("View allocated %.1f times per call, want 0", allocs)
	}
}
