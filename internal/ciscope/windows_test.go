package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestSelectWindows(t *testing.T) {
	facing := map[string]bool{
		"pkg/save/dir_windows.go":                       true,
		"pkg/save/save.go":                              true,
		"pkg/scene/loader.go":                           true,
		"pkg/scene/node_test.go":                        true,
		"pkg/render3d/scene.go":                         true,
		"tools/changelog/main.go":                       true,
		"internal/gamecli/_templates/projects/x/x.go":   true,
		"pkg/render3d/testdata/helmet/main.go":          true,
		"pkg/brandnew/x.go":                             true,
		"internal/gamecli/_templates/projects/x/go.mod": true,
	}
	l := windowsLayout{
		layout: layout{
			goDirs:  map[string]bool{"pkg/save": true, "pkg/scene": true, "pkg/render3d": true, "pkg/render3d/testdata/helmet": true, "internal/gamecli": true, "cmd/game": true, "tools/changelog": true, "tools/gameschema": true, "template/rpg2d": true, "examples/caverun": true},
			modDirs: map[string]bool{".": true, "tools": true, "template": true, "examples/caverun": true, "docs/design": true, "pkg/render3d/testdata/helmet": true},
			deps: map[string]map[string]bool{
				"pkg/save":         {"pkg/save": true},
				"pkg/scene":        {"pkg/scene": true, "pkg/save": true},
				"pkg/render3d":     {"pkg/render3d": true, "pkg/scene": true},
				"internal/gamecli": {"internal/gamecli": true, "pkg/scene": true},
				"cmd/game":         {"cmd/game": true, "internal/gamecli": true, "pkg/scene": true},
				"tools/changelog":  {"tools/changelog": true},
				"tools/gameschema": {"tools/gameschema": true, "pkg/scene": true},
			},
		},
		facing: func(file string) bool { return facing[file] },
	}
	none := windowsScope{Root: []string{}, Tools: []string{}}
	render3d := windowsScope{Root: []string{"./pkg/render3d"}, Tools: []string{}}
	cases := []struct {
		name  string
		paths []string
		want  windowsScope
		graph bool // whether the selection needs the package graph
	}{
		{"docs only", []string{"docs/public/en/editor.md", ".agents/notes/x.md", ".github/changelog.d/a.md", "README.md"}, none, false},
		{"design module", []string{"docs/design/go.mod"}, none, false},
		{"other workflow", []string{".github/workflows/nightly.yml"}, none, false},
		{"root module", []string{"go.mod"}, windowsAll, false},
		{"root sum", []string{"go.sum"}, windowsAll, false},
		{"workspace", []string{"go.work.sum"}, windowsAll, false},
		{"ci workflow", []string{".github/workflows/ci.yml"}, windowsAll, false},
		{"composite action", []string{".github/actions/setup-go/action.yml"}, windowsAll, false},
		{"classifier", []string{"internal/ciscope/windows.go"}, windowsAll, false},
		{"facing leaf package", []string{"pkg/render3d/scene.go"}, render3d, true},
		{"pure file", []string{"pkg/render3d/math.go"}, none, true},
		{"data file", []string{"pkg/render3d/shaders/pbr.wgsl", "pkg/scene/testdata/level.yaml"}, none, true},
		{"facing file in a testdata module", []string{"pkg/render3d/testdata/helmet/main.go"}, render3d, true},
		{"shared package", []string{"pkg/scene/loader.go"}, windowsScope{Root: []string{"./cmd/game", "./internal/gamecli", "./pkg/render3d", "./pkg/scene"}, Tools: []string{"./gameschema"}}, true},
		{"facing test file", []string{"pkg/scene/node_test.go"}, windowsScope{Root: []string{"./cmd/game", "./internal/gamecli", "./pkg/render3d", "./pkg/scene"}, Tools: []string{"./gameschema"}}, true},
		{"windows file", []string{"pkg/save/dir_windows.go"}, windowsScope{Root: []string{"./pkg/save", "./pkg/scene"}, Tools: []string{}}, true},
		{"embedded project", []string{"internal/gamecli/_templates/projects/x/x.go"}, windowsScope{Root: []string{"./cmd/game", "./internal/gamecli"}, Tools: []string{}}, true},
		{"embedded go.mod", []string{"internal/gamecli/_templates/projects/x/go.mod"}, none, true},
		{"tools package", []string{"tools/changelog/main.go"}, windowsScope{Root: []string{}, Tools: []string{"./changelog"}}, true},
		{"tools module", []string{"tools/go.sum"}, windowsScope{Root: []string{}, Tools: []string{"./changelog", "./gameschema"}}, true},
		{"example", []string{"examples/caverun/game.go"}, none, true},
		{"template", []string{"template/rpg2d/main.go"}, none, true},
		{"new package", []string{"pkg/brandnew/x.go"}, windowsAll, true},
		{"root dotfile", []string{".gitattributes"}, windowsAll, true},
		{"changelog", []string{"CHANGELOG.md"}, windowsAll, true},
		{"docs and code", []string{"docs/public/en/editor.md", "pkg/render3d/scene.go", "pkg/render3d/math.go"}, render3d, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loaded := false
			got, err := selectWindows(tc.paths, func() (windowsLayout, error) {
				loaded = true
				return l, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got.Root, tc.want.Root) || !slices.Equal(got.Tools, tc.want.Tools) {
				t.Errorf("selectWindows(%q) = %+v, want %+v", tc.paths, got, tc.want)
			}
			if loaded != tc.graph {
				t.Errorf("selectWindows(%q) loaded the package graph: %t, want %t", tc.paths, loaded, tc.graph)
			}
		})
	}
}

// TestSelectWindowsLoadError keeps a package graph that fails to load from selecting fewer packages; main tests every package on the error.
func TestSelectWindowsLoadError(t *testing.T) {
	_, err := selectWindows([]string{"pkg/save/save.go"}, func() (windowsLayout, error) { return windowsLayout{}, errors.New("go list failed") })
	if err == nil {
		t.Fatal("selectWindows succeeded without its package graph")
	}
}

func TestWindowsFacingSource(t *testing.T) {
	cases := []struct {
		name, src string
		want      bool
	}{
		{"math.go", "package m\n\nimport \"math\"\n", false},
		{"names.go", "package m\n\nimport (\n\t\"path\"\n\t\"strings\"\n)\n", false},
		{"files.go", "package m\n\nimport \"os\"\n", true},
		{"paths_test.go", "package m\n\nimport (\n\t\"path/filepath\"\n\t\"testing\"\n)\n", true},
		{"run.go", "package m\n\nimport \"os/exec\"\n", true},
		{"goos.go", "package m\n\nimport \"runtime\"\n", true},
		{"win.go", "package m\n\nimport \"golang.org/x/sys/windows\"\n", true},
		{"render.go", "package m\n\nimport \"github.com/nsgo-dev/nsgo/gpu\"\n", true},
		{"ui.go", "package m\n\nimport \"github.com/nsgo-dev/nsgo/core\"\n", false},
		{"dir_windows.go", "package m\n", true},
		{"dir_unix.go", "//go:build unix\n\npackage m\n", true},
		{"dir_other.go", "//go:build !windows\n\npackage m\n", true},
		{"wasm.go", "//go:build js && wasm\n\npackage m\n", false},
		{"release.go", "//go:build release\n\npackage m\n", false},
		{"dir_darwin.go", "package m\n", false},
		{"broken.go", "package m\n\nimport (\n", true},
	}
	for _, tc := range cases {
		if got := windowsFacingSource(tc.name, []byte(tc.src)); got != tc.want {
			t.Errorf("windowsFacingSource(%s) = %t, want %t", tc.name, got, tc.want)
		}
	}
}

// TestLoadWindowsLayout loads the repository's real graph: the tools module's packages are keyed under tools/, other modules' packages are not tested, a package's test binary loads the package itself, and a Go file is judged by its committed copies.
func TestLoadWindowsLayout(t *testing.T) {
	if testing.Short() {
		t.Skip("lists every package of the root and tools modules")
	}
	t.Chdir("../..")
	l, err := loadWindowsLayout("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"internal/ciscope", "pkg/save", "tools/changelog"} {
		if !l.deps[dir][dir] {
			t.Errorf("deps[%s] does not hold %s itself", dir, dir)
		}
	}
	for dir := range l.deps {
		if strings.HasPrefix(dir, "examples/") || strings.HasPrefix(dir, "template/") {
			t.Errorf("deps holds %s, which Test (Windows) does not test", dir)
		}
	}
	if !l.facing("internal/ciscope/main.go") {
		t.Error("internal/ciscope/main.go, which imports os, is not Windows-facing")
	}
}
