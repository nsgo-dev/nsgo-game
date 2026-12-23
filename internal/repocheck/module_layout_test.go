package repocheck

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"golang.org/x/mod/module"
	modzip "golang.org/x/mod/zip"
)

// nestedNonGoTrees are the non-Go trees that declare their own go.mod so the root module zip leaves them out.
var nestedNonGoTrees = []string{"docs/public", "docs/public/schemas", "docs/design", "docs/screenshots", ".agents"}

func TestNonGoTreesAreNestedModules(t *testing.T) {
	for _, dir := range nestedNonGoTrees {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
			t.Fatalf("%s must declare a nested module to stay out of the root module zip: %v", dir, err)
		}
	}
}

// moduleZipBudget is the JSON schema stored in tools/benchmarks/module-zip-budget.json.
type moduleZipBudget struct {
	// MaxZipBytes and MaxFiles are loose ceilings on the whole zip, which Go source growth moves; they catch a runaway, not ordinary development.
	MaxZipBytes int64 `json:"max_zip_bytes"`
	MaxFiles    int   `json:"max_files"`
	// MaxNonGoBytes is the tight limit: the sum of the compressed sizes of every zip entry whose name does not end in ".go" (go.mod, go.sum and LICENSE included), the assets, documents and other files a download carries besides source.
	MaxNonGoBytes int64  `json:"max_non_go_bytes"`
	Note          string `json:"note,omitempty"`
}

// TestRootModuleZipFitsBudget builds the zip the module proxy serves for github.com/nsgo-dev/nsgo-game with the rules the Go tool applies, so directory trees that declare their own go.mod stay out of every download, and fails when the zip grows past the budget tools/benchmarks/module-zip-budget.json records: loose ceilings on the zip's bytes and files, and a tight limit on the compressed bytes of its non-Go entries, whose failure lists the largest of them.
func TestRootModuleZipFitsBudget(t *testing.T) {
	const budgetPath = "tools/benchmarks/module-zip-budget.json"
	data, err := os.ReadFile(budgetPath)
	if err != nil {
		t.Fatalf("read %s: %v", budgetPath, err)
	}
	var budget moduleZipBudget
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&budget); err != nil {
		t.Fatalf("parse %s: %v", budgetPath, err)
	}
	if budget.MaxZipBytes <= 0 || budget.MaxFiles <= 0 || budget.MaxNonGoBytes <= 0 {
		t.Fatalf("%s must hold positive max_zip_bytes, max_files and max_non_go_bytes", budgetPath)
	}

	checked, err := modzip.CheckDir(".")
	if err != nil {
		t.Fatalf("check the root module tree: %v", err)
	}
	for _, tree := range nestedNonGoTrees {
		for _, name := range checked.Valid {
			if strings.HasPrefix(name, tree+"/") {
				t.Fatalf("%s: %s is in the root module zip even though %s declares its own go.mod", budgetPath, name, tree)
			}
		}
	}

	var buf bytes.Buffer
	// The version only prefixes the zip's entries; the tree under test decides its contents and size.
	m := module.Version{Path: "github.com/nsgo-dev/nsgo-game", Version: "v0.0.0"}
	if err := modzip.CreateFromDir(&buf, m, "."); err != nil {
		t.Fatalf("create the root module zip: %v", err)
	}
	if size, files := int64(buf.Len()), len(checked.Valid); size > budget.MaxZipBytes || files > budget.MaxFiles {
		t.Fatalf("the root module zip is %d bytes in %d files, past the ceiling of %d bytes in %d files (%s); keep a tree that declares its own go.mod out of it, or raise the ceiling deliberately: %s", size, files, budget.MaxZipBytes, budget.MaxFiles, budgetPath, budget.Note)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("read the root module zip: %v", err)
	}
	type entry struct {
		name string
		size int64
	}
	var nonGo []entry
	var nonGoBytes int64
	prefix := m.Path + "@" + m.Version + "/"
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, ".go") {
			continue
		}
		size := int64(f.CompressedSize64)
		nonGo = append(nonGo, entry{strings.TrimPrefix(f.Name, prefix), size})
		nonGoBytes += size
	}
	if nonGoBytes > budget.MaxNonGoBytes {
		sort.Slice(nonGo, func(i, j int) bool { return nonGo[i].size > nonGo[j].size })
		var largest strings.Builder
		for _, e := range nonGo[:min(10, len(nonGo))] {
			fmt.Fprintf(&largest, "\n\t%10d %s", e.size, e.name)
		}
		t.Fatalf("the root module zip carries %d compressed bytes in %d non-Go files, past the limit of %d (%s); move a tree that no package reads at run time behind its own go.mod, or raise the limit deliberately: %s\nlargest non-Go entries (compressed bytes):%s", nonGoBytes, len(nonGo), budget.MaxNonGoBytes, budgetPath, budget.Note, largest.String())
	}
}
