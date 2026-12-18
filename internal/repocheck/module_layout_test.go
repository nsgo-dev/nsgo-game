package repocheck

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/module"
	modzip "golang.org/x/mod/zip"
)

func TestNonGoTreesAreNestedModules(t *testing.T) {
	for _, dir := range []string{"docs/public/schemas", "docs/design", "docs/screenshots", ".agents"} {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
			t.Fatalf("%s must declare a nested module to stay out of the root module zip: %v", dir, err)
		}
	}
}

// moduleZipBudget is the JSON schema stored in tools/benchmarks/module-zip-budget.json.
type moduleZipBudget struct {
	MaxZipBytes int64  `json:"max_zip_bytes"`
	MaxFiles    int    `json:"max_files"`
	Note        string `json:"note,omitempty"`
}

// TestRootModuleZipFitsBudget builds the zip the module proxy serves for github.com/nsgo-dev/nsgo-game with the rules the Go tool applies, so directory trees that declare their own go.mod stay out of every download, and fails when the zip grows past the budget tools/benchmarks/module-zip-budget.json records.
func TestRootModuleZipFitsBudget(t *testing.T) {
	const budgetPath = "tools/benchmarks/module-zip-budget.json"
	data, err := os.ReadFile(budgetPath)
	if err != nil {
		t.Fatalf("read %s: %v", budgetPath, err)
	}
	var budget moduleZipBudget
	if err := json.Unmarshal(data, &budget); err != nil {
		t.Fatalf("parse %s: %v", budgetPath, err)
	}
	if budget.MaxZipBytes <= 0 || budget.MaxFiles <= 0 {
		t.Fatalf("%s must hold positive max_zip_bytes and max_files", budgetPath)
	}

	checked, err := modzip.CheckDir(".")
	if err != nil {
		t.Fatalf("check the root module tree: %v", err)
	}
	for _, tree := range []string{"docs/design", "docs/public/schemas", "docs/screenshots", ".agents"} {
		for _, name := range checked.Valid {
			if strings.HasPrefix(name, tree+"/") {
				t.Fatalf("%s: %s is in the root module zip even though %s declares its own go.mod", budgetPath, name, tree)
			}
		}
	}

	var zip bytes.Buffer
	// The version only prefixes the zip's entries; the tree under test decides its contents and size.
	m := module.Version{Path: "github.com/nsgo-dev/nsgo-game", Version: "v0.0.0"}
	if err := modzip.CreateFromDir(&zip, m, "."); err != nil {
		t.Fatalf("create the root module zip: %v", err)
	}
	if size, files := int64(zip.Len()), len(checked.Valid); size > budget.MaxZipBytes || files > budget.MaxFiles {
		t.Fatalf("the root module zip is %d bytes in %d files, past the budget of %d bytes in %d files (%s); keep a tree that declares its own go.mod out of it, or raise the budget deliberately: %s", size, files, budget.MaxZipBytes, budget.MaxFiles, budgetPath, budget.Note)
	}
}
