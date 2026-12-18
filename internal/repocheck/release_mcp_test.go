package repocheck_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type releaseMCPListPkg struct {
	ImportPath string
	GoFiles    []string
	Imports    []string
	Deps       []string
}

func runGoListJSON(t *testing.T, dir string, extraEnv []string, args ...string) releaseMCPListPkg {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list", "-json"}, args...)...)
	cmd.Dir = dir
	env := make([]string, 0, len(os.Environ())+len(extraEnv))
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOFLAGS=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, extraEnv...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list %v (dir=%q): %v\n%s", args, dir, err, out)
	}
	var pkg releaseMCPListPkg
	if err := json.Unmarshal(out, &pkg); err != nil {
		t.Fatalf("decode go list json for %v: %v\n%s", args, err, out)
	}
	return pkg
}

// TestReleaseBuildStripsMCPToolCode verifies that release builds (native and js/wasm) compile only pkg/mcp's no-op stub and shared type definitions, and that the starter template drops internal/webmcpbridge completely under -tags release.
func TestReleaseBuildStripsMCPToolCode(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "android" || runtime.GOOS == "ios" {
		t.Skip("requires a desktop host Go toolchain")
	}

	wantMCPFiles := []string{"doc.go", "picking_types.go", "release.go", "types.go"}
	forbiddenMCPImports := []string{
		"github.com/nsgo-dev/nsgo-game/internal/webmcpbridge",
		"github.com/nsgo-dev/nsgo-game/internal/jsonedit",
		"github.com/nsgo-dev/nsgo-game/pkg/loaderr",
		"github.com/nsgo-dev/nsgo-game/pkg/math3d",
		"image/png",
		"encoding/base64",
		"net/http",
		"reflect",
		"os",
		"runtime",
	}

	targets := []struct {
		name string
		env  []string
	}{
		{name: "native"},
		{name: "wasm", env: []string{"GOOS=js", "GOARCH=wasm"}},
	}

	for _, tc := range targets {
		t.Run(tc.name, func(t *testing.T) {
			mcpPkg := runGoListJSON(t, ".", tc.env, "-tags", "release", "./pkg/mcp")
			gotFiles := slices.Clone(mcpPkg.GoFiles)
			slices.Sort(gotFiles)
			if !slices.Equal(gotFiles, wantMCPFiles) {
				t.Errorf("pkg/mcp release GoFiles = %v, want %v", gotFiles, wantMCPFiles)
			}
			for _, bad := range forbiddenMCPImports {
				if slices.Contains(mcpPkg.Imports, bad) {
					t.Errorf("pkg/mcp release build imports %q", bad)
				}
			}

			// Check from the starter template module as well so template release web builds cannot regress.
			tmplPkg := runGoListJSON(t, "template/template", tc.env, "-tags", "release", ".")
			if slices.Contains(tmplPkg.Deps, "github.com/nsgo-dev/nsgo-game/internal/webmcpbridge") {
				t.Errorf("template/template release build depends on internal/webmcpbridge")
			}
			tmplMCP := runGoListJSON(t, "template/template", tc.env, "-tags", "release", "github.com/nsgo-dev/nsgo-game/pkg/mcp")
			gotTmplMCPFiles := slices.Clone(tmplMCP.GoFiles)
			slices.Sort(gotTmplMCPFiles)
			if !slices.Equal(gotTmplMCPFiles, wantMCPFiles) {
				t.Errorf("template/template pkg/mcp release GoFiles = %v, want %v", gotTmplMCPFiles, wantMCPFiles)
			}
		})
	}
}
