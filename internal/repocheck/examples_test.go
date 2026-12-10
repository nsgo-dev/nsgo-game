package repocheck_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// exampleExemptions are the library packages of the root module that have no Example function yet, each with the reason. CONTRIBUTING.md asks every library package for runnable examples; a package that needs an outside service still gets a compile-only example without // Output:, so being a service client is a reason to defer it, never to skip it for good. TestEveryPackageHasExamples fails when an entry is stale, so remove a package from here in the change that adds its example_test.go. Issue #2614 added the last examples, so the map is empty; a package that cannot have one yet adds an entry with its reason and its follow-up issue.
var exampleExemptions = map[string]string{}

// packagesWithoutExamples walks the Go module rooted at root and returns, sorted and slash-separated relative to root, every library package directory none of whose _test.go files declares an Example function. It skips what modulePackages skips (testdata, internal, hidden and underscore directories, and nested modules) and package main, as CONTRIBUTING.md exempts commands and internal packages.
func packagesWithoutExamples(root string) ([]string, error) {
	type pkgInfo struct {
		library  bool
		examples bool
	}
	pkgs := map[string]*pkgInfo{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p == root {
				return nil
			}
			if name == "testdata" || name == "internal" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir // another module
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(p))
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info := pkgs[rel]
		if info == nil {
			info = &pkgInfo{}
			pkgs[rel] = info
		}
		if !strings.HasSuffix(name, "_test.go") {
			f, err := parser.ParseFile(fset, p, nil, parser.PackageClauseOnly)
			if err != nil {
				return err
			}
			if f.Name.Name != "main" {
				info.library = true
			}
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Example") {
				info.examples = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var missing []string
	for dir, info := range pkgs {
		if info.library && !info.examples {
			missing = append(missing, dir)
		}
	}
	slices.Sort(missing)
	return missing, nil
}

// TestEveryPackageHasExamples checks that every library package of the root module has a runnable example, as CONTRIBUTING.md and docs/public/en/packages.md promise, apart from the reasoned exemptions in exampleExemptions.
func TestEveryPackageHasExamples(t *testing.T) {
	missing, err := packagesWithoutExamples(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range missing {
		if _, ok := exampleExemptions[dir]; !ok {
			t.Errorf("%s has no Example function; add an example_test.go that shows the main use of its exported types (CONTRIBUTING.md, Runnable examples)", dir)
		}
	}
	for dir, reason := range exampleExemptions {
		if !slices.Contains(missing, dir) {
			t.Errorf("%s is exempt from examples but has some now or is no longer a library package; remove it from exampleExemptions", dir)
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("%s is exempt from examples without a reason", dir)
		}
	}
}

// TestPackagesWithoutExamplesFindsANewPackage checks the walk on a module made up in a temporary directory: a new package without examples is reported, while commands, internal packages, testdata, nested modules and packages with examples are not, and an Example method does not count as an example.
func TestPackagesWithoutExamplesFindsANewPackage(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod":                      "module example.com/m\n",
		"root.go":                     "package m\n",
		"root_test.go":                "package m_test\n\nfunc Example() {}\n",
		"pkg/fresh/fresh.go":          "package fresh\n",
		"pkg/fresh/fresh_test.go":     "package fresh\n\nimport \"testing\"\n\nfunc TestFresh(t *testing.T) {}\n",
		"pkg/covered/covered.go":      "package covered\n",
		"pkg/covered/example_test.go": "package covered_test\n\nfunc ExampleThing_Run() {}\n",
		"pkg/method/method.go":        "package method\n\ntype T struct{}\n",
		"pkg/method/method_test.go":   "package method\n\nfunc (T) ExampleLike() {}\n",
		"pkg/mixed/mixed.go":          "package mixed\n",
		"pkg/mixed/gen.go":            "//go:build ignore\n\npackage main\n",
		"cmd/tool/main.go":            "package main\n",
		"internal/hidden/hidden.go":   "package hidden\n",
		"pkg/fresh/testdata/data.go":  "package data\n",
		"pkg/_scratch/scratch.go":     "package scratch\n",
		"nested/go.mod":               "module example.com/nested\n",
		"nested/nested.go":            "package nested\n",
	}
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	missing, err := packagesWithoutExamples(root)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"pkg/fresh", "pkg/method", "pkg/mixed"}; !slices.Equal(missing, want) {
		t.Errorf("packagesWithoutExamples = %q, want %q", missing, want)
	}
}
