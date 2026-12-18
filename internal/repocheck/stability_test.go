package repocheck_test

import (
	"cmp"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// modulePath is the module whose packages the stability table lists as game/..., the label the docs and changelog use for it.
const (
	modulePath         = "github.com/nsgo-dev/nsgo-game"
	stabilityPolicyURL = "https://nsgo.games/docs/stability/"
)

// stabilityRow is one row of the package table in docs/<lang>/stability.md.
type stabilityRow struct {
	pkg    string // such as game/sprite
	status string // "stable" or "experimental"
	guide  string // the linked page, such as sprite.md, or empty
}

type packageDocInfo struct {
	name string
	doc  string
}

func packageDocs(t *testing.T) map[string]packageDocInfo {
	t.Helper()
	docs := map[string]packageDocInfo{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != "." && (d.Name() == "testdata" || d.Name() == "internal" || strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_")) {
				return filepath.SkipDir
			}
			if p != "." {
				if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		pkg := path.Join("game", filepath.ToSlash(filepath.Dir(p)))
		info := docs[pkg]
		if info.name == "" {
			info.name = f.Name.Name
		}
		if f.Doc != nil {
			if text := strings.TrimSpace(f.Doc.Text()); text != "" {
				if info.doc != "" {
					info.doc += "\n\n"
				}
				info.doc += text
			}
		}
		docs[pkg] = info
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

// checkPackageDocStability verifies that an experimental package's doc comment starts with a sentence stating its status and linking stabilityPolicyURL, and that a stable package's doc comment does not claim to be experimental.
func checkPackageDocStability(pkgPath, pkgName, status, doc string) string {
	trimmed := strings.TrimSpace(doc)
	if status == "stable" {
		if strings.Contains(strings.ToLower(trimmed), "is experimental:") {
			return "stable package doc comment still says it is experimental; remove the notice when promoting the package"
		}
		return ""
	}
	if status != "experimental" {
		return ""
	}
	prefix := "Package " + pkgName + " is experimental:"
	if strings.HasPrefix(pkgPath, "game/cmd/") || strings.HasPrefix(pkgPath, "game/apps/") {
		prefix = "Command " + path.Base(pkgPath) + " is experimental:"
	}
	if trimmed == "" {
		return "experimental package has no package doc comment; start it with " + strconv.Quote(prefix+" ... "+stabilityPolicyURL)
	}
	firstParagraph, _, _ := strings.Cut(trimmed, "\n\n")
	if !strings.HasPrefix(firstParagraph, prefix) {
		return "experimental package doc comment must start with " + strconv.Quote(prefix)
	}
	if !strings.Contains(firstParagraph, stabilityPolicyURL) {
		return "experimental package doc comment opening sentence must link " + stabilityPolicyURL
	}
	return ""
}

// statusWords maps each language's status word to the status it names.
var statusWords = map[string]map[string]string{
	"en": {"Stable": "stable", "Experimental": "experimental"},
	"zh": {"稳定": "stable", "实验性": "experimental"},
}

var (
	stabilityRowPattern = regexp.MustCompile("^\\| `([^`]+)` \\| ([^|]+?) \\| (.*?) ?\\|$")
	guideLinkPattern    = regexp.MustCompile(`^\[[^\]]+\]\(([a-z0-9-]+\.md)\)$`)
	packageGuide        = map[string]string{
		"game/pkg/datatable":                "datatable.md",
		"game/pkg/datatable/datatablewatch": "datatable.md",
		"game/pkg/gametest":                 "gametest.md",
		"game/pkg/ktx2":                     "render3d.md",
		"game/pkg/tooling/atlaspack":        "cli.md",
		"game/pkg/tooling/audioconv":        "cli.md",
		"game/pkg/tooling/devstate":         "formats.md",
		"game/pkg/tooling/hotreload":        "resources.md",
		"game/pkg/tooling/manifest":         "cli.md",
		"game/pkg/tooling/refs":             "packages.md",
	}
)

// readStabilityTable parses the package table of docs/<lang>/stability.md.
func readStabilityTable(t *testing.T, lang string) []stabilityRow {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("docs", "public", lang, "stability.md"))
	if err != nil {
		t.Fatal(err)
	}
	var rows []stabilityRow
	for i, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		m := stabilityRowPattern.FindStringSubmatch(line)
		if m == nil {
			t.Errorf("docs/%s/stability.md:%d: malformed package row %q", lang, i+1, line)
			continue
		}
		status, ok := statusWords[lang][m[2]]
		if !ok {
			t.Errorf("docs/%s/stability.md:%d: %s has unknown status %q", lang, i+1, m[1], m[2])
		}
		row := stabilityRow{pkg: m[1], status: status}
		if m[3] != "" {
			g := guideLinkPattern.FindStringSubmatch(m[3])
			if g == nil {
				t.Errorf("docs/%s/stability.md:%d: %s has a guide that is not a link to a page: %q", lang, i+1, m[1], m[3])
			} else {
				row.guide = g[1]
				if _, err := os.Stat(filepath.Join("docs", "public", lang, row.guide)); err != nil {
					t.Errorf("docs/%s/stability.md:%d: %s links to a missing page: %v", lang, i+1, m[1], err)
				}
			}
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		t.Fatalf("docs/%s/stability.md has no package rows", lang)
	}
	return rows
}

// modulePackages returns the module's packages outside internal/, by their game/... label, with the module paths each one's non-test files import.
func modulePackages(t *testing.T) map[string][]string {
	t.Helper()
	pkgs := map[string][]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != "." && (name == "testdata" || name == "internal" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			if p != "." {
				if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
					return filepath.SkipDir // another module
				}
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		pkg := path.Join("game", filepath.ToSlash(filepath.Dir(p)))
		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		imports := pkgs[pkg]
		for _, spec := range f.Imports {
			ip, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if label := "game" + strings.TrimPrefix(ip, modulePath); (ip == modulePath || strings.HasPrefix(ip, modulePath+"/")) && !slices.Contains(imports, label) {
				imports = append(imports, label)
			}
		}
		pkgs[pkg] = imports
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return pkgs
}

// TestStabilityTable checks that docs/public/en/stability.md and docs/public/zh/stability.md give every package of the module exactly one status, agree with each other, and keep stable packages off experimental ones.
func TestStabilityTable(t *testing.T) {
	en := readStabilityTable(t, "en")
	zh := readStabilityTable(t, "zh")

	for i := 1; i < len(en); i++ {
		if en[i-1].pkg >= en[i].pkg {
			t.Errorf("docs/public/en/stability.md: %s should come after %s; rows are sorted by package and listed once", en[i-1].pkg, en[i].pkg)
		}
	}
	if !slices.Equal(en, zh) {
		t.Errorf("docs/public/en/stability.md and docs/public/zh/stability.md list different packages, statuses or guides:\nen: %v\nzh: %v", en, zh)
	}

	pkgs := modulePackages(t)
	docs := packageDocs(t)
	status := map[string]string{}
	for _, row := range en {
		status[row.pkg] = row.status
		if _, ok := pkgs[row.pkg]; !ok {
			t.Errorf("docs/public/en/stability.md lists %s, which is not a package of the module", row.pkg)
			continue
		}
		info := docs[row.pkg]
		if msg := checkPackageDocStability(row.pkg, info.name, row.status, info.doc); msg != "" {
			t.Errorf("%s: %s", row.pkg, msg)
		}
	}
	var missing []string
	for pkg := range pkgs {
		if _, ok := status[pkg]; !ok {
			missing = append(missing, pkg)
		}
	}
	slices.Sort(missing)
	for _, pkg := range missing {
		t.Errorf("package %s has no status: add a row to docs/public/en/stability.md and docs/public/zh/stability.md", pkg)
	}

	for _, row := range en {
		if row.status != "stable" {
			continue
		}
		for _, imp := range pkgs[row.pkg] {
			if strings.Contains("/"+imp+"/", "/internal/") {
				continue
			}
			if status[imp] != "stable" {
				t.Errorf("stable package %s imports %s, which is %s", row.pkg, imp, cmp.Or(status[imp], "not listed"))
			}
		}
	}

	byPackage := make(map[string]stabilityRow, len(en))
	for _, row := range en {
		byPackage[row.pkg] = row
	}
	for pkg, guide := range packageGuide {
		row, ok := byPackage[pkg]
		if !ok {
			t.Errorf("package %s has no stability row for guide %s", pkg, guide)
			continue
		}
		if row.guide != guide {
			t.Errorf("package %s should use %s as its guide, got %q", pkg, guide, row.guide)
		}
	}
}

// TestCheckPackageDocStability proves that experimental packages without the opening stability sentence and link fail, and that stable packages still carrying the experimental notice fail.
func TestCheckPackageDocStability(t *testing.T) {
	cases := []struct {
		name    string
		pkgPath string
		pkgName string
		status  string
		doc     string
		wantOK  bool
	}{
		{
			name:    "experimental library valid",
			pkgPath: "game/pkg/foo",
			pkgName: "foo",
			status:  "experimental",
			doc:     "Package foo is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.\n\nPackage foo does things.",
			wantOK:  true,
		},
		{
			name:    "experimental command valid",
			pkgPath: "game/cmd/tool",
			pkgName: "main",
			status:  "experimental",
			doc:     "Command tool is experimental: its command-line interface may change in a minor release; see https://nsgo.games/docs/stability/.\n\nCommand tool runs things.",
			wantOK:  true,
		},
		{
			name:    "experimental missing doc comment",
			pkgPath: "game/pkg/foo",
			pkgName: "foo",
			status:  "experimental",
			doc:     "",
			wantOK:  false,
		},
		{
			name:    "experimental missing sentence",
			pkgPath: "game/pkg/foo",
			pkgName: "foo",
			status:  "experimental",
			doc:     "Package foo does things.",
			wantOK:  false,
		},
		{
			name:    "experimental sentence not at start",
			pkgPath: "game/pkg/foo",
			pkgName: "foo",
			status:  "experimental",
			doc:     "Package foo does things.\n\nPackage foo is experimental: see https://nsgo.games/docs/stability/.",
			wantOK:  false,
		},
		{
			name:    "experimental missing policy URL",
			pkgPath: "game/pkg/foo",
			pkgName: "foo",
			status:  "experimental",
			doc:     "Package foo is experimental: its API may change. See the API stability policy.",
			wantOK:  false,
		},
		{
			name:    "experimental command wrong prefix",
			pkgPath: "game/cmd/tool",
			pkgName: "main",
			status:  "experimental",
			doc:     "Package tool is experimental: see https://nsgo.games/docs/stability/.",
			wantOK:  false,
		},
		{
			name:    "stable valid",
			pkgPath: "game/pkg/sprite",
			pkgName: "sprite",
			status:  "stable",
			doc:     "Package sprite draws textured sprites.",
			wantOK:  true,
		},
		{
			name:    "stable still marked experimental",
			pkgPath: "game/pkg/sprite",
			pkgName: "sprite",
			status:  "stable",
			doc:     "Package sprite is experimental: its API may change; see https://nsgo.games/docs/stability/.",
			wantOK:  false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := checkPackageDocStability(tc.pkgPath, tc.pkgName, tc.status, tc.doc)
			if tc.wantOK && msg != "" {
				t.Fatalf("unexpected error: %s", msg)
			}
			if !tc.wantOK && msg == "" {
				t.Fatalf("expected failure, got none")
			}
		})
	}
}
