package save_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// buildProgram builds a program that imports pkg and runs body, and returns the output of go tool nm on it.
func buildProgram(t *testing.T, pkg, body string) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte("package main\n\nimport \""+pkg+"\"\n\nfunc main() {\n"+body+"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "save-linkage")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, src)
	// GOFLAGS=-race in the test's own environment would link more than a game does.
	build.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GOFLAGS=") })
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	out, err := exec.Command("go", "tool", "nm", bin).CombinedOutput()
	if err != nil {
		t.Fatalf("go tool nm: %v\n%s", err, out)
	}
	return string(out)
}

// TestSavesDoNotLinkTheYAMLParser guards the web download: saves are JSON, so a game that only saves and loads must not link the YAML parser, which loaderr.Locate reaches and loaderr.LocateJSON does not (#5225).
func TestSavesDoNotLinkTheYAMLParser(t *testing.T) {
	if testing.Short() {
		t.Skip("builds programs")
	}
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "android" || runtime.GOOS == "ios" {
		t.Skip("requires a desktop host Go toolchain")
	}
	const parser = "go.yaml.in/yaml/v3.yaml_parser_parse"
	if strings.Contains(buildProgram(t, "github.com/nsgo-dev/nsgo-game/pkg/save", `	s := save.NewFileStore("saves")
	var v struct{ Level int }
	if err := s.Load("slot1", &v); err != nil {
		println(err.Error())
	}
	if err := s.Save("slot1", v); err != nil {
		println(err.Error())
	}`), parser) {
		t.Errorf("a program that saves and loads links %s", parser)
	}
	if !strings.Contains(buildProgram(t, "github.com/nsgo-dev/nsgo-game/pkg/loaderr", `	println(loaderr.Locate(nil, "", nil, ""))`), parser) {
		t.Errorf("a program that calls loaderr.Locate does not link %s; the check above no longer proves anything", parser)
	}
}

// TestSavesDoNotImportJSONv2 guards the web download too: a release build of NSGo links the smaller encoding/json only when no package outside the standard library imports encoding/json/v2 or encoding/json/jsontext, so one import here makes every game that saves larger.
func TestSavesDoNotImportJSONv2(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "android" || runtime.GOOS == "ios" {
		t.Skip("requires a desktop host Go toolchain")
	}
	list := exec.Command("go", "list", "-deps", "-f", `{{if not .Standard}}{{.ImportPath}} {{join .Imports " "}}{{end}}`, "github.com/nsgo-dev/nsgo-game/pkg/save")
	list.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "CGO_ENABLED=0")
	out, err := list.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	seen := false
	for line := range strings.Lines(string(out)) {
		pkgs := strings.Fields(line)
		if len(pkgs) == 0 {
			continue
		}
		seen = seen || pkgs[0] == "github.com/nsgo-dev/nsgo-game/pkg/save"
		for _, imp := range pkgs[1:] {
			if imp == "encoding/json/v2" || imp == "encoding/json/jsontext" {
				t.Errorf("%s imports %s", pkgs[0], imp)
			}
		}
	}
	if !seen {
		t.Error("go list did not list pkg/save; the check above proves nothing")
	}
}
