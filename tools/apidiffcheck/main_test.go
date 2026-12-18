package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("APIDIFFCHECK_FAKE_APIDIFF") == "1" {
		runFakeApidiff(os.Args[1:])
		return
	}
	os.Exit(m.Run())
}

// runFakeApidiff simulates apidiff -w and apidiff -incompatible using
// pre-written fake export files in temp directories so tests run fast and
// deterministically on every OS even when apidiff is not installed.
func runFakeApidiff(args []string) {
	if len(args) == 3 && args[0] == "-w" {
		outFile := args[1]
		importPath := args[2]
		cwd, err := os.Getwd()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		payload := cwd + "\n" + importPath + "\n"
		if err := os.WriteFile(outFile, []byte(payload), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(args) == 3 && args[0] == "-incompatible" {
		baseData, err := os.ReadFile(args[1])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		headData, err := os.ReadFile(args[2])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		baseLines := strings.Split(strings.TrimSpace(string(baseData)), "\n")
		headLines := strings.Split(strings.TrimSpace(string(headData)), "\n")
		if len(baseLines) != 2 || len(headLines) != 2 {
			fmt.Fprintln(os.Stderr, "bad fake export")
			os.Exit(1)
		}
		diffFile := filepath.Join(headLines[0], "fake-diff-"+safeName(baseLines[1])+".txt")
		if data, err := os.ReadFile(diffFile); err == nil {
			fmt.Print(string(data))
		}
		os.Exit(0)
	}
	fmt.Fprintf(os.Stderr, "unexpected fake apidiff args: %v\n", args)
	os.Exit(1)
}

func fakeApidiffTool(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("APIDIFFCHECK_FAKE_APIDIFF", "1")
	return exe
}

func TestReadStability(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "stability.md")
	if err := os.WriteFile(file, []byte("| `game` | Stable |\n| `game/pkg/input` | Stable |\n| `game/pkg/editor` | Experimental |\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := readStability(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].path != "game" || got[1].status != "experimental" {
		t.Fatalf("readStability = %+v", got)
	}
}

func TestRejectsSelfComparison(t *testing.T) {
	dir := t.TempDir()
	if err := validateDirs(dir, dir); err == nil {
		t.Fatal("validateDirs accepted the same checkout for base and head")
	}
	other := filepath.Join(dir, "head")
	if err := validateDirs(dir, other); err != nil {
		t.Fatalf("validateDirs rejected distinct checkouts: %v", err)
	}
}

func TestReadMoves(t *testing.T) {
	write := func(content string) string {
		t.Helper()
		file := filepath.Join(t.TempDir(), "api-moves.yaml")
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return file
	}

	moves, err := readMoves(write("version: 1\nmoves:\n  - from: game/pkg/old\n    to: game/pkg/new\n"))
	if err != nil {
		t.Fatal(err)
	}
	if moves["game/pkg/old"] != "game/pkg/new" {
		t.Fatalf("moves = %#v", moves)
	}
	if _, err := readMoves(filepath.Join("..", "..", "internal", "repocheck", "api-moves.yaml")); err != nil {
		t.Fatalf("repository api-moves.yaml failed validation: %v", err)
	}

	invalid := []struct {
		name string
		yaml string
	}{
		{"missing version", "moves: []\n"},
		{"unsupported version", "version: 2\nmoves: []\n"},
		{"unknown field", "version: 1\nextra: true\nmoves: []\n"},
		{"unknown move field", "version: 1\nmoves:\n  - from: a\n    to: b\n    note: x\n"},
		{"empty path", "version: 1\nmoves:\n  - from: game/pkg/old\n    to: \"\"\n"},
		{"self move", "version: 1\nmoves:\n  - from: game/pkg/same\n    to: game/pkg/same\n"},
		{"duplicate from", "version: 1\nmoves:\n  - from: game/pkg/a\n    to: game/pkg/b\n  - from: game/pkg/a\n    to: game/pkg/c\n"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := readMoves(write(tc.yaml)); err == nil {
				t.Fatalf("readMoves(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestCompareReportsPackageRemovedFromBaseStability(t *testing.T) {
	base := t.TempDir()
	head := t.TempDir()
	mustWrite(t, filepath.Join(base, "go.mod"), "module github.com/nsgo-dev/nsgo-game\n")
	mustWrite(t, filepath.Join(head, "go.mod"), "module github.com/nsgo-dev/nsgo-game\n")
	mustWrite(t, filepath.Join(base, "pkg", "old", "old.go"), "package old\n")

	res, err := compare(
		[]packageStatus{{path: "game/pkg/old", status: "experimental"}},
		[]packageStatus{},
		nil,
		base,
		head,
		"",
		"unused",
	)
	if err != nil {
		t.Fatal(err)
	}
	if !res.breaking || !res.disallowed || !strings.Contains(res.report, "game/pkg/old") {
		t.Fatalf("res = %+v", res)
	}

	// Adding a Removed fragment excuses the experimental removal while still flagging breaking.
	mustWrite(t, filepath.Join(head, ".github", "changelog.d", "drop-old.md"), "### Removed\n\n- `game/old`: retired (#1).\n")
	res, err = compare(
		[]packageStatus{{path: "game/pkg/old", status: "experimental"}},
		[]packageStatus{},
		nil,
		base,
		head,
		"",
		"unused",
	)
	if err != nil {
		t.Fatal(err)
	}
	if !res.breaking || res.disallowed {
		t.Fatalf("expected breaking=true disallowed=false, got %+v", res)
	}
	if strings.Contains(res.report, "No incompatible exported API changes.") {
		t.Fatalf("report wrongly claimed no changes:\n%s", res.report)
	}

	// A stable forwarding package may only be removed when deprecated in the last release.
	lastRel := t.TempDir()
	mustWrite(t, filepath.Join(lastRel, "pkg", "old", "doc.go"), "// Package old forwards to new.\n//\n// Deprecated: Use github.com/nsgo-dev/nsgo-game/pkg/new instead.\npackage old\n")
	res, err = compare(
		[]packageStatus{{path: "game/pkg/old", status: "stable"}},
		[]packageStatus{},
		nil,
		base,
		head,
		lastRel,
		"unused",
	)
	if err != nil {
		t.Fatal(err)
	}
	if !res.breaking || res.disallowed || !strings.Contains(res.report, labelAllowedDeprecat) {
		t.Fatalf("deprecated stable forwarding package removal failed: %+v", res)
	}
}

func TestCompareSkipsNewParentPackageAboveExistingSubpackage(t *testing.T) {
	tool := fakeApidiffTool(t)
	base := t.TempDir()
	head := t.TempDir()
	mustWrite(t, filepath.Join(base, "go.mod"), "module github.com/nsgo-dev/nsgo-game\n")
	mustWrite(t, filepath.Join(head, "go.mod"), "module github.com/nsgo-dev/nsgo-game\n")
	// On base, pkg/online/storeverify exists only as a parent directory for a subpackage (no .go files).
	mustWrite(t, filepath.Join(base, "pkg", "online", "storeverify", "wechatpay", "a.go"), "package wechatpay\n")
	mustWrite(t, filepath.Join(head, "pkg", "online", "storeverify", "wechatpay", "a.go"), "package wechatpay\n")
	mustWrite(t, filepath.Join(head, "pkg", "online", "storeverify", "appstore.go"), "package storeverify\n")

	if packagePresent(base, "game/pkg/online/storeverify") {
		t.Fatal("packagePresent returned true for a directory containing only a subpackage")
	}
	if !packagePresent(head, "game/pkg/online/storeverify") {
		t.Fatal("packagePresent returned false for a directory containing Go files")
	}

	res, err := compare(
		[]packageStatus{{path: "game/pkg/online/storeverify/wechatpay", status: "experimental"}},
		[]packageStatus{
			{path: "game/pkg/online/storeverify", status: "experimental"},
			{path: "game/pkg/online/storeverify/wechatpay", status: "experimental"},
		},
		nil, base, head, "", tool,
	)
	if err != nil {
		t.Fatalf("compare failed for new parent package: %v", err)
	}
	if res.breaking || res.disallowed {
		t.Fatalf("unexpected breaking/disallowed result: %+v", res)
	}
}

func TestHasChangelogNeedsAChangedOrRemovedFragmentBullet(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		mustWrite(t, filepath.Join(root, ".github", "changelog.d", name), body)
	}
	// A released CHANGELOG.md names packages under Changed, which must not excuse a new break.
	mustWrite(t, filepath.Join(root, "CHANGELOG.md"), "## 0.1.0\n\n### Changed\n\n- `editor`: moved (#1).\n")
	if hasChangelog(root, "game/pkg/editor") {
		t.Fatal("CHANGELOG.md excused an unreleased break")
	}
	write("README.md", "### Changed\n\n- `game/editor`: example.\n")
	write("added.md", "### Added\n\n- `editor`: a new panel (#2).\n\n### Changed\n\n- `editorkit`: renamed (#2).\n")
	if hasChangelog(root, "game/pkg/editor") {
		t.Fatal("a bullet under Added, a longer package name or the fragments README excused the break")
	}
	write("changed.md", "### Removed\n\n- `game/editor`: `Old` is gone (#3).\n")
	if !hasChangelog(root, "game/pkg/editor") {
		t.Fatal("a Removed bullet naming the package was not found")
	}
	if !hasChangelog(root, "game/pkg/editor") || hasChangelog(root, "game/pkg/sprite") {
		t.Fatal("the bullet was credited to another package")
	}
	write("changed-pkg.md", "### Changed\n\n- `pkg/netplay`: wire protocol changed (#4).\n")
	if !hasChangelog(root, "game/pkg/netplay") {
		t.Fatal("a bullet using the pkg/ path was not found")
	}
}

func TestAllDeprecatedInRelease(t *testing.T) {
	lastRel := t.TempDir()
	mustWrite(t, filepath.Join(lastRel, "pkg", "stable", "api.go"), `package stable

// OldFunc does something.
//
// Deprecated: Use NewFunc instead.
func OldFunc() {}

// KeepFunc mentions Deprecated: in the middle of a paragraph, which does not count.
func KeepFunc() {}

// AlsoNotDeprecated has a line without a blank line before it.
// Deprecated: not its own paragraph.
func AlsoNotDeprecated() {}

type Batch struct {
	// Deprecated: Use Items instead.
	OldField int
	KeepField int
	// Deprecated: Embedded old helper.
	*OldEmbed
}

type OldEmbed struct{}

// Deprecated: Use Draw instead.
func (b *Batch) DrawAll() {}

// Deprecated: Use Step instead.
func (b Batch) OldValueMethod() {}

func (b *Batch) KeepMethod() {}

type Box[T any] struct{}

// Deprecated: Use At instead.
func (b *Box[T]) OldGet() T { var z T; return z }

// Deprecated: Use NewStruct instead.
type OldType struct {
	Field int
}

func (o *OldType) Method() {}

type Runner interface {
	// Deprecated: Use Run instead.
	OldRun()
	KeepRun()
}

// Deprecated: Use NewConst instead.
const (
	OldConstA = 1
	OldConstB = 2
)

var (
	// Deprecated: Use NewVar instead.
	OldVar  = 1
	KeepVar = 2
)
`)

	cases := []struct {
		name    string
		changes string
		want    bool
	}{
		{"deprecated func", "- OldFunc: removed\n", true},
		{"deprecated pointer method", "- (*Batch).DrawAll: removed\n", true},
		{"deprecated value method", "- Batch.OldValueMethod: changed from func() to func(int)\n", true},
		{"deprecated generic method", "- (*Box[T]).OldGet: removed\n", true},
		{"deprecated struct field", "- Batch.OldField: removed\n", true},
		{"deprecated embedded field", "- Batch.OldEmbed: removed\n", true},
		{"deprecated interface method", "- Runner.OldRun: removed\n", true},
		{"deprecated type", "- OldType: removed\n", true},
		{"field on deprecated type", "- OldType.Field: removed\n", true},
		{"method on deprecated type", "- (*OldType).Method: removed\n", true},
		{"method set of deprecated outer type", "- (*Batch).KeepMethod, method set of OldType: removed\n", true},
		{"deprecated promoted method", "- (*Batch).DrawAll, method set of Other: removed\n", true},
		{"grouped deprecated const", "- OldConstB: value changed from 2 to 3\n", true},
		{"deprecated var", "- OldVar: removed\n", true},
		{"multiple deprecated", "- OldFunc: removed\n- (*Batch).DrawAll: removed\n", true},
		{"mid-paragraph Deprecated", "- KeepFunc: removed\n", false},
		{"missing blank line before Deprecated", "- AlsoNotDeprecated: removed\n", false},
		{"non-deprecated method", "- (*Batch).KeepMethod: removed\n", false},
		{"non-deprecated field", "- Batch.KeepField: removed\n", false},
		{"non-deprecated var", "- KeepVar: removed\n", false},
		{"mixed deprecated and non-deprecated", "- OldFunc: removed\n- KeepFunc: removed\n", false},
		{"added interface method", "- Runner.NewMethod: added\n", false},
		{"external package symbol", "- github.com/other/pkg.OldFunc: removed\n", false},
		{"malformed line", "unexpected output\n", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := allDeprecatedInRelease(lastRel, "game/pkg/stable", tc.changes)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("allDeprecatedInRelease(%q) = %v, want %v", tc.changes, got, tc.want)
			}
		})
	}

	// Without a last-release directory, nothing is allowed.
	got, err := allDeprecatedInRelease("", "game/pkg/stable", "- OldFunc: removed\n")
	if err != nil || got {
		t.Fatalf("empty lastRelease = (%v, %v), want (false, nil)", got, err)
	}
}

func TestComparePoliciesAndMoves(t *testing.T) {
	tool := fakeApidiffTool(t)

	setup := func() (base, head, lastRel string) {
		t.Helper()
		base = t.TempDir()
		head = t.TempDir()
		lastRel = t.TempDir()
		mustWrite(t, filepath.Join(base, "go.mod"), "module github.com/nsgo-dev/nsgo-game\n")
		mustWrite(t, filepath.Join(head, "go.mod"), "module github.com/nsgo-dev/nsgo-game\n")
		mustWrite(t, filepath.Join(lastRel, "go.mod"), "module github.com/nsgo-dev/nsgo-game\n")
		return base, head, lastRel
	}

	t.Run("stable non-deprecated break fails", func(t *testing.T) {
		base, head, lastRel := setup()
		mustWrite(t, filepath.Join(base, "pkg", "sprite", "a.go"), "package sprite\nfunc Draw() {}\n")
		mustWrite(t, filepath.Join(head, "pkg", "sprite", "a.go"), "package sprite\nfunc Draw(int) {}\n")
		mustWrite(t, filepath.Join(lastRel, "pkg", "sprite", "a.go"), "package sprite\nfunc Draw() {}\n")
		mustWrite(t, filepath.Join(head, "fake-diff-"+safeName("github.com/nsgo-dev/nsgo-game/pkg/sprite")+".txt"), "- Draw: changed from func() to func(int)\n")

		res, err := compare(
			[]packageStatus{{path: "game/pkg/sprite", status: "stable"}},
			[]packageStatus{{path: "game/pkg/sprite", status: "stable"}},
			nil, base, head, lastRel, tool,
		)
		if err != nil {
			t.Fatal(err)
		}
		if !res.breaking || !res.disallowed {
			t.Fatalf("want breaking=true disallowed=true, got %+v", res)
		}
	})

	t.Run("stable deprecated in last release passes and marks breaking", func(t *testing.T) {
		base, head, lastRel := setup()
		mustWrite(t, filepath.Join(base, "pkg", "sprite", "a.go"), "package sprite\n// Deprecated: Use Draw.\nfunc DrawAll() {}\n")
		mustWrite(t, filepath.Join(head, "pkg", "sprite", "a.go"), "package sprite\n")
		mustWrite(t, filepath.Join(lastRel, "pkg", "sprite", "a.go"), "package sprite\n// Deprecated: Use Draw.\nfunc DrawAll() {}\n")
		mustWrite(t, filepath.Join(head, "fake-diff-"+safeName("github.com/nsgo-dev/nsgo-game/pkg/sprite")+".txt"), "- DrawAll: removed\n")

		res, err := compare(
			[]packageStatus{{path: "game/pkg/sprite", status: "stable"}},
			[]packageStatus{{path: "game/pkg/sprite", status: "stable"}},
			nil, base, head, lastRel, tool,
		)
		if err != nil {
			t.Fatal(err)
		}
		if !res.breaking || res.disallowed {
			t.Fatalf("want breaking=true disallowed=false, got %+v", res)
		}
		if !strings.Contains(res.report, labelAllowedDeprecat) {
			t.Fatalf("report missing deprecation label:\n%s", res.report)
		}
		if strings.Contains(res.report, "No incompatible exported API changes.") {
			t.Fatalf("report wrongly claimed no changes:\n%s", res.report)
		}
	})

	t.Run("experimental break fails without fragment and passes with fragment", func(t *testing.T) {
		base, head, lastRel := setup()
		mustWrite(t, filepath.Join(base, "pkg", "editor", "a.go"), "package editor\nfunc Open() {}\n")
		mustWrite(t, filepath.Join(head, "pkg", "editor", "a.go"), "package editor\nfunc Open(string) {}\n")
		mustWrite(t, filepath.Join(head, "fake-diff-"+safeName("github.com/nsgo-dev/nsgo-game/pkg/editor")+".txt"), "- Open: changed from func() to func(string)\n")

		pkgs := []packageStatus{{path: "game/pkg/editor", status: "experimental"}}
		res, err := compare(pkgs, pkgs, nil, base, head, lastRel, tool)
		if err != nil {
			t.Fatal(err)
		}
		if !res.breaking || !res.disallowed {
			t.Fatalf("without fragment: want breaking=true disallowed=true, got %+v", res)
		}

		mustWrite(t, filepath.Join(head, ".github", "changelog.d", "editor-open.md"), "### Changed\n\n- `editor`: `Open` now takes a path (#10).\n")
		res, err = compare(pkgs, pkgs, nil, base, head, lastRel, tool)
		if err != nil {
			t.Fatal(err)
		}
		if !res.breaking || res.disallowed {
			t.Fatalf("with fragment: want breaking=true disallowed=false, got %+v", res)
		}
		if strings.Contains(res.report, "No incompatible exported API changes.") {
			t.Fatalf("report wrongly claimed no changes:\n%s", res.report)
		}
	})

	t.Run("package move is reported as a move", func(t *testing.T) {
		base, head, lastRel := setup()
		mustWrite(t, filepath.Join(base, "pkg", "old", "a.go"), "package old\nfunc Foo() {}\n")
		mustWrite(t, filepath.Join(head, "pkg", "new", "a.go"), "package new\nfunc Foo() {}\n")
		moves := map[string]string{"game/pkg/old": "game/pkg/new"}

		// Even with identical symbols, a move changes the import path and must be reported as a move.
		res, err := compare(
			[]packageStatus{{path: "game/pkg/old", status: "experimental"}},
			[]packageStatus{{path: "game/pkg/new", status: "experimental"}},
			moves, base, head, lastRel, tool,
		)
		if err != nil {
			t.Fatal(err)
		}
		if !res.breaking || !res.disallowed {
			t.Fatalf("move without fragment: want breaking=true disallowed=true, got %+v", res)
		}
		if !strings.Contains(res.report, "game/pkg/old -> game/pkg/new") || strings.Contains(res.report, "Package removed.") {
			t.Fatalf("move not reported as move:\n%s", res.report)
		}

		mustWrite(t, filepath.Join(head, ".github", "changelog.d", "move-old.md"), "### Changed\n\n- `game/old`: moved to `game/new` (#11).\n")
		res, err = compare(
			[]packageStatus{{path: "game/pkg/old", status: "experimental"}},
			[]packageStatus{{path: "game/pkg/new", status: "experimental"}},
			moves, base, head, lastRel, tool,
		)
		if err != nil {
			t.Fatal(err)
		}
		if !res.breaking || res.disallowed {
			t.Fatalf("move with fragment: want breaking=true disallowed=false, got %+v", res)
		}
		if !strings.Contains(res.report, "Package moved from `game/pkg/old` to `game/pkg/new`.") {
			t.Fatalf("missing move text:\n%s", res.report)
		}
	})
}

func TestCompareWithRealApidiff(t *testing.T) {
	tool, err := exec.LookPath("apidiff")
	if err != nil {
		t.Skip("apidiff not in PATH")
	}

	mkMod := func(files map[string]string) string {
		t.Helper()
		dir := t.TempDir()
		mustWrite(t, filepath.Join(dir, "go.mod"), "module github.com/nsgo-dev/nsgo-game\n\ngo 1.24\n")
		for rel, body := range files {
			mustWrite(t, filepath.Join(dir, filepath.FromSlash(rel)), body)
		}
		return dir
	}

	base := mkMod(map[string]string{
		"pkg/stable/api.go": `package stable

// Keep is stable and not deprecated.
func Keep(x int) int { return x }

// Old is deprecated.
//
// Deprecated: Use Keep instead.
func Old() {}
`,
		"pkg/exp/api.go": `package exp

func Run() {}
`,
	})
	lastRel := mkMod(map[string]string{
		"pkg/stable/api.go": `package stable

func Keep(x int) int { return x }

// Deprecated: Use Keep instead.
func Old() {}
`,
	})
	headAllowed := mkMod(map[string]string{
		"pkg/stable/api.go": `package stable

func Keep(x int) int { return x }
`,
		"pkg/exp/api.go": `package exp

func Run(steps int) {}
`,
		".github/changelog.d/exp-run.md": "### Changed\n\n- `exp`: `Run` takes a step count (#99).\n",
	})

	pkgs := []packageStatus{
		{path: "game/pkg/stable", status: "stable"},
		{path: "game/pkg/exp", status: "experimental"},
	}
	res, err := compare(pkgs, pkgs, nil, base, headAllowed, lastRel, tool)
	if err != nil {
		t.Fatal(err)
	}
	if !res.breaking || res.disallowed {
		t.Fatalf("real apidiff allowed case: want breaking=true disallowed=false, got %+v\n%s", res, res.report)
	}
	if !strings.Contains(res.report, labelAllowedDeprecat) || !strings.Contains(res.report, labelAllowedLog) {
		t.Fatalf("unexpected report:\n%s", res.report)
	}

	// Now break stable Keep(int) -> Keep(string), which was NOT deprecated.
	mustWrite(t, filepath.Join(headAllowed, "pkg", "stable", "api.go"), "package stable\n\nfunc Keep(x string) string { return x }\n")
	res, err = compare(pkgs, pkgs, nil, base, headAllowed, lastRel, tool)
	if err != nil {
		t.Fatal(err)
	}
	if !res.breaking || !res.disallowed {
		t.Fatalf("real apidiff disallowed stable change: want breaking=true disallowed=true, got %+v", res)
	}
}

func TestInsertIntoReleaseNotes(t *testing.T) {
	t.Run("inserts under existing Changed heading", func(t *testing.T) {
		notes := filepath.Join(t.TempDir(), "release-notes.md")
		mustWrite(t, notes, "### Added\n\n- Something new.\n\n### Changed\n\n- `editor`: updated.\n\n### Fixed\n\n- A bug.\n")
		res := compareResult{
			breaking: true,
			entries: []packageEntry{{
				path:    "game/pkg/editor",
				status:  "experimental",
				label:   labelBreaking,
				changes: "- Open: changed from func() to func(string)\n",
			}},
		}
		if err := insertIntoReleaseNotes(notes, "v0.3.0", res); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(notes)
		if err != nil {
			t.Fatal(err)
		}
		text := string(got)
		changedPos := strings.Index(text, "### Changed")
		apiPos := strings.Index(text, "#### Exported API compatibility (since v0.3.0)")
		fixedPos := strings.Index(text, "### Fixed")
		if !(changedPos >= 0 && apiPos > changedPos && fixedPos > apiPos) {
			t.Fatalf("API section not placed between Changed and Fixed:\n%s", text)
		}
		if !strings.Contains(text, "##### game/pkg/editor (experimental, breaking)") {
			t.Fatalf("missing nested package heading:\n%s", text)
		}
	})

	t.Run("creates Changed heading when absent", func(t *testing.T) {
		notes := filepath.Join(t.TempDir(), "release-notes.md")
		mustWrite(t, notes, "### Fixed\n\n- A bug.\n")
		if err := insertIntoReleaseNotes(notes, "v0.3.0", compareResult{}); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(notes)
		if err != nil {
			t.Fatal(err)
		}
		text := string(got)
		if !strings.Contains(text, "### Changed\n\n#### Exported API compatibility (since v0.3.0)\n\nNo incompatible exported API changes.\n") {
			t.Fatalf("unexpected notes:\n%s", text)
		}
	})

	t.Run("compacts oversized diff", func(t *testing.T) {
		res := compareResult{
			breaking: true,
			entries: []packageEntry{{
				path:    "game/pkg/editor",
				status:  "experimental",
				label:   labelBreaking,
				changes: strings.Repeat("- LongSymbolName: changed from func(a, b, c int) to func(string)\n", 100),
			}},
		}
		section := formatReleaseNotesSection("v0.3.0", res, 200)
		if !strings.Contains(section, "100 incompatible API changes") || !strings.Contains(section, "release workflow summary") {
			t.Fatalf("expected compact summary, got:\n%s", section)
		}
	})
}

func TestWriteGithubOutput(t *testing.T) {
	file := filepath.Join(t.TempDir(), "github_output")
	if err := writeGithubOutput(file, compareResult{breaking: true, disallowed: false}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "breaking=true\ndisallowed=false\n" {
		t.Fatalf("github output = %q", string(got))
	}
}

func TestPackagePresentRootlessModuleFollowsMove(t *testing.T) {
	tool := fakeApidiffTool(t)
	base := t.TempDir()
	head := t.TempDir()
	mustWrite(t, filepath.Join(base, "go.mod"), "module github.com/nsgo-dev/nsgo-game\n")
	mustWrite(t, filepath.Join(base, "loop.go"), "package game\n")
	mustWrite(t, filepath.Join(head, "go.mod"), "module github.com/nsgo-dev/nsgo-game\n")
	mustWrite(t, filepath.Join(head, "pkg", "gameloop", "loop.go"), "package gameloop\n")

	if !packagePresent(base, "game") {
		t.Fatal("packagePresent(base, \"game\") = false, want true when root has .go files")
	}
	if packagePresent(head, "game") {
		t.Fatal("packagePresent(head, \"game\") = true, want false when root only has go.mod")
	}

	res, err := compare(
		[]packageStatus{{path: "game", status: "stable"}},
		[]packageStatus{{path: "game/pkg/gameloop", status: "stable"}},
		map[string]string{"game": "game/pkg/gameloop"},
		base,
		head,
		"",
		tool,
	)
	if err != nil {
		t.Fatalf("compare failed for moved root package: %v", err)
	}
	if !res.breaking || len(res.entries) != 1 || res.entries[0].movedTo != "game/pkg/gameloop" {
		t.Fatalf("unexpected result for moved root package: %+v", res)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDropModuleMoves keeps real changes and drops those that only rename the module, including parameters named to and values apidiff cut short.
func TestDropModuleMoves(t *testing.T) {
	const oldMod, newMod = "github.com/nsgo-dev/game", "github.com/nsgo-dev/nsgo-game"
	in := "- F: changed from func(github.com/nsgo-dev/game/pkg/math2d.Vec2) to func(github.com/nsgo-dev/nsgo-game/pkg/math2d.Vec2)\n" +
		"- G: changed from func(from github.com/nsgo-dev/game/pkg/m.V, to github.com/nsgo-dev/game/pkg/m.V) to func(from github.com/nsgo-dev/nsgo-game/pkg/m.V, to github.com/nsgo-dev/nsgo-game/pkg/m.V)\n" +
		"- Import: value changed from \"github.com/nsgo-dev/game/pkg/online/netplay/roomstate/v... to \"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/rooms...\n" +
		"- H: changed from func(int) to func(string)\n" +
		"- K: removed\n"
	want := "- H: changed from func(int) to func(string)\n- K: removed\n"
	if got := dropModuleMoves(in, oldMod, newMod); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if got := dropModuleMoves(in, newMod, newMod); got != in {
		t.Fatalf("one module path dropped lines:\n%s", got)
	}
}
