package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		name           string
		paths          []string
		deltas         map[string]DocDelta
		full, docsSeen bool
	}{
		{"go", []string{"pkg/game.go"}, nil, true, false},
		{"module", []string{"go.mod"}, nil, true, false},
		{"template", []string{"template/starter/x.go"}, nil, true, false},
		{"template readme", []string{"template/rpg2d/README.md"}, nil, true, false},
		{"skill", []string{"skills/nsgo-game/SKILL.md"}, nil, true, false},
		{"workflow", []string{".github/workflows/nightly.yml"}, nil, true, false},
		{"ci workflow", []string{".github/workflows/ci.yml"}, nil, true, false},
		{"example code", []string{"examples/caverun/game.go"}, nil, true, false},
		{"pkg input", []string{"pkg/input/touchcontrols.go"}, nil, true, false},
		{"pkg render", []string{"pkg/render/batch.go"}, nil, true, false},
		{"pkg render3d", []string{"pkg/render3d/scene.go"}, nil, true, false},
		{"web smoke script", []string{"tools/startupcheck/smoke-web.mjs"}, nil, true, false},
		{"docs", []string{"docs/public/en/editor.md", "docs/public/zh/editor.md"}, map[string]DocDelta{"docs/public/en/editor.md": {Before: "old prose", After: "new prose"}}, false, true},
		{"format reference", []string{"docs/public/zh/formats.md"}, map[string]DocDelta{"docs/public/zh/formats.md": {Before: "old prose", After: "new prose"}}, true, false},
		{"published schema", []string{"docs/public/schemas/scene.v4.json"}, nil, true, false},
		{"changelog", []string{"CHANGELOG.md"}, map[string]DocDelta{"CHANGELOG.md": {Before: "a", After: "b"}}, true, false},
		{"library pack readme", []string{"library/packs/cc0-adventurers/README.md"}, nil, true, false},
		{"docs about ios", []string{"docs/public/en/ios.md"}, nil, false, true},
		{"root markdown", []string{"README.md", "CONTRIBUTING.md"}, map[string]DocDelta{"README.md": {Before: "a", After: "b"}}, false, true},
		{"shell block", []string{"docs/public/en/getting-started.md"}, map[string]DocDelta{"docs/public/en/getting-started.md": {Before: "```sh\ngame build\n```", After: "```sh\ngame build -target web\n```"}}, true, true},
		{"prose next to a shell block", []string{"docs/public/en/getting-started.md"}, map[string]DocDelta{"docs/public/en/getting-started.md": {Before: "Old.\n\n```sh\ngame build\n```", After: "New.\n\n```sh\ngame build\n```"}}, false, true},
		{"go block", []string{"docs/public/en/scenes.md"}, map[string]DocDelta{"docs/public/en/scenes.md": {Before: "```go\nx := 1\n```", After: "```go\nx := 2\n```"}}, false, true},
		{"command", []string{"README.md"}, map[string]DocDelta{"README.md": {Before: "Run go tool game new old.", After: "Run go tool game new new."}}, true, true},
		{"rename", []string{"docs/public/en/old.md", "docs/public/en/new.md"}, nil, false, true},
		{"rename out of code", []string{"pkg/game/README.md", "docs/public/en/game.md"}, nil, true, true},
		{"size budget", []string{"tools/benchmarks/ios-ipa-budget.json"}, nil, true, false},
		{"unknown", []string{"some/new.file"}, nil, true, false},
		{"empty", nil, nil, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := classify(tc.paths, tc.deltas)
			want := Result{Full: tc.full, Docs: tc.docsSeen}
			if r != want {
				t.Fatalf("classify(%q) = %+v, want %+v", tc.paths, r, want)
			}
		})
	}
}

// TestDiffBase keeps pull requests and pushes diffed against their base and every other event, or a push without a previous commit, on the full suite.
func TestDiffBase(t *testing.T) {
	sha := "8f3c1d2e4b5a69788796a5b4c3d2e1f001234567"
	cases := []struct {
		event, base, want string
		full              bool
	}{
		{"pull_request", sha, sha, false},
		{"push", " " + sha + "\n", sha, false},
		{"push", "0000000000000000000000000000000000000000", "", true},
		{"pull_request", "", "", true},
		{"schedule", sha, "", true},
		{"workflow_dispatch", sha, "", true},
	}
	for _, tc := range cases {
		got, why := diffBase(tc.event, tc.base)
		if got != tc.want || (why != "") != tc.full {
			t.Errorf("diffBase(%q, %q) = %q, %q; want %q, full %t", tc.event, tc.base, got, why, tc.want, tc.full)
		}
	}
}

// TestFormatReferencePagesAreFull keeps fullDocs naming the pages internal/formattest reads, because every format package's tests load their entries and the CI workflow's light lane does not run those packages.
func TestFormatReferencePagesAreFull(t *testing.T) {
	for _, page := range formattest.DocPages {
		if !slices.Contains(fullDocs, page) {
			t.Errorf("fullDocs lacks %s, a page formattest.DocPages lists", page)
		}
	}
}

// TestScopeReadsTheBaseCopy runs scope against a real repository, so the documentation contract is compared with the merge base's copy of each file rather than with a fixture.
func TestScopeReadsTheBaseCopy(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "main")
	write("docs/public/en/start.md", "Intro.\n\n```sh\ngame build\n```\n")
	run("add", ".")
	run("commit", "-q", "-m", "base")
	run("checkout", "-q", "-b", "prose")
	write("docs/public/en/start.md", "Better intro.\n\n```sh\ngame build\n```\n")
	run("commit", "-q", "-am", "prose")
	run("checkout", "-q", "-b", "command", "main")
	write("docs/public/en/start.md", "Intro.\n\n```sh\ngame build -target web\n```\n")
	run("commit", "-q", "-am", "command")

	t.Chdir(dir)

	for branch, want := range map[string]Result{
		"prose":   {Docs: true},
		"command": {Full: true, Docs: true},
	} {
		run("checkout", "-q", branch)
		got, err := scope("main")
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: scope = %+v, want %+v", branch, got, want)
		}
	}
}

func TestSelectExamples(t *testing.T) {
	names := []string{"caverun", "netarena", "tutorial"}
	l := layout{
		goDirs:  map[string]bool{".": true, "pkg/audio": true, "pkg/online/netplay": true, "pkg/render3d": true, "pkg/render3d/testdata/helmet": true, "tools/changelog": true, "template/rpg2d": true, "cmd/game": true},
		modDirs: map[string]bool{".": true, "tools": true, "template": true, "docs/design": true, "pkg/render3d/testdata/helmet": true},
		deps: map[string]map[string]bool{
			"caverun":  {".": true, "pkg/audio": true, "pkg/render3d": true, "cmd/game": true},
			"netarena": {".": true, "pkg/online/netplay": true},
			"tutorial": {".": true, "pkg/audio": true, "template/rpg2d": true},
		},
	}
	cases := []struct {
		name  string
		paths []string
		want  []string
		graph bool // whether the selection needs the package graph
	}{
		{"docs only", []string{"docs/public/en/editor.md", "docs/public/zh/editor.md", ".agents/notes/x.md"}, []string{}, false},
		{"release", []string{"CHANGELOG.md", ".github/changelog.d/a.md", ".github/changelog.d/b.md"}, []string{}, false},
		{"format reference", []string{"docs/public/en/formats.md"}, []string{}, false},
		{"docs command", []string{"README.md"}, []string{}, false},
		{"example code", []string{"examples/netarena/server.go"}, []string{"netarena"}, false},
		{"example asset", []string{"examples/tutorial/ch01/assets/star.png"}, []string{"tutorial"}, false},
		{"two examples", []string{"examples/tutorial/go.mod", "examples/caverun/README.md"}, []string{"caverun", "tutorial"}, false},
		{"not an example module", []string{"examples/features/day-night/scene.yaml"}, names, false},
		{"examples readme", []string{"examples/README.md"}, names, false},
		{"root module", []string{"go.mod"}, names, false},
		{"root sum", []string{"go.sum"}, names, false},
		{"workspace", []string{"go.work"}, names, false},
		{"ci workflow", []string{".github/workflows/ci.yml"}, names, false},
		{"composite action", []string{".github/actions/nsgo-downloads/action.yml"}, names, false},
		{"other workflow", []string{".github/workflows/nightly.yml"}, []string{}, false},
		{"classifier", []string{"internal/ciscope/examples.go"}, names, false},
		{"root package", []string{"pkg/online/netplay/conn.go"}, []string{"netarena"}, true},
		{"shared package", []string{"pkg/audio/mixer.go"}, []string{"caverun", "tutorial"}, true},
		{"embedded file", []string{"pkg/render3d/shaders/pbr.wgsl"}, []string{"caverun"}, true},
		{"testdata module", []string{"pkg/render3d/testdata/helmet/main.go"}, []string{"caverun"}, true},
		{"file the layout cannot place", []string{"pkg/brandnew/x.go"}, names, true},
		{"root package file", []string{"loop.go"}, names, true},
		{"root dotfile", []string{".gitattributes"}, names, true},
		{"game command", []string{"cmd/game/main.go"}, []string{"caverun"}, true},
		{"unused module", []string{"tools/changelog/main.go", "tools/go.mod", "docs/design/go.mod"}, []string{}, true},
		{"used module", []string{"template/go.sum"}, []string{"tutorial"}, true},
		{"docs and code", []string{"CHANGELOG.md", "pkg/online/netplay/conn.go"}, []string{"netarena"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loaded := false
			got, err := selectExamples(tc.paths, names, func() (layout, error) {
				loaded = true
				return l, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("selectExamples(%q) = %q, want %q", tc.paths, got, tc.want)
			}
			if loaded != tc.graph && !slices.Equal(tc.want, names) {
				t.Errorf("selectExamples(%q) loaded the package graph: %t, want %t", tc.paths, loaded, tc.graph)
			}
		})
	}
}

// TestSelectExamplesLoadError keeps a package graph that fails to load from selecting fewer examples; main runs every example on the error.
func TestSelectExamplesLoadError(t *testing.T) {
	_, err := selectExamples([]string{"pkg/audio/mixer.go"}, []string{"caverun"}, func() (layout, error) { return layout{}, errors.New("go list failed") })
	if err == nil {
		t.Fatal("selectExamples succeeded without its package graph")
	}
}

// TestExampleExtraRootsExist keeps exampleExtraRoots naming example modules and package directories that exist, since go list would otherwise fail on every pull request that needs the package graph.
func TestExampleExtraRootsExist(t *testing.T) {
	t.Chdir("../..")
	names, err := exampleModules()
	if err != nil {
		t.Fatal(err)
	}
	for name, dirs := range exampleExtraRoots {
		if !slices.Contains(names, name) {
			t.Errorf("exampleExtraRoots names %s, which is not a module under examples/", name)
		}
		for _, d := range dirs {
			if m, _ := filepath.Glob(filepath.Join(d, "*.go")); len(m) == 0 {
				t.Errorf("exampleExtraRoots[%s] names %s, which holds no Go package", name, d)
			}
		}
	}
}
