package mcp_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type goListPackage struct {
	GoFiles []string
	Imports []string
	Deps    []string
}

func goListJSON(t *testing.T, extraEnv []string, args ...string) goListPackage {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list", "-json"}, args...)...)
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
		t.Fatalf("go list %v failed: %v\n%s", args, err, out)
	}
	var pkg goListPackage
	if err := json.Unmarshal(out, &pkg); err != nil {
		t.Fatalf("parse go list json for %v: %v\n%s", args, err, out)
	}
	return pkg
}

func TestReleaseBuildCompilesOnlyNoOpBridge(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "android" || runtime.GOOS == "ios" {
		t.Skip("requires a desktop host Go toolchain")
	}

	wantFiles := []string{"doc.go", "picking_types.go", "release.go", "types.go"}
	forbiddenImports := []string{
		"github.com/nsgo-dev/nsgo-game/internal/webmcpbridge",
		"github.com/nsgo-dev/nsgo-game/internal/jsonedit",
		"github.com/nsgo-dev/nsgo-game/pkg/loaderr",
		"github.com/nsgo-dev/nsgo-game/pkg/math3d",
		"image/png",
		"image/color",
		"encoding/base64",
		"net/http",
		"reflect",
		"os",
		"path/filepath",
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
			pkg := goListJSON(t, tc.env, "-tags", "release", ".")
			gotFiles := slices.Clone(pkg.GoFiles)
			slices.Sort(gotFiles)
			if !slices.Equal(gotFiles, wantFiles) {
				t.Errorf("release GoFiles = %v, want %v", gotFiles, wantFiles)
			}
			for _, bad := range forbiddenImports {
				if slices.Contains(pkg.Imports, bad) {
					t.Errorf("release pkg/mcp unexpectedly imports %q", bad)
				}
			}
			if slices.Contains(pkg.Deps, "github.com/nsgo-dev/nsgo-game/internal/webmcpbridge") {
				t.Errorf("release pkg/mcp transitively depends on internal/webmcpbridge")
			}

			// gameloop.Loop must also drop internal/webmcpbridge under -tags release.
			loopPkg := goListJSON(t, tc.env, "-tags", "release", "github.com/nsgo-dev/nsgo-game/pkg/gameloop")
			if slices.Contains(loopPkg.Deps, "github.com/nsgo-dev/nsgo-game/internal/webmcpbridge") {
				t.Errorf("release github.com/nsgo-dev/nsgo-game/pkg/gameloop transitively depends on internal/webmcpbridge")
			}
		})
	}
}

func TestReleaseBinaryLinksNoMCPToolSymbols(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "android" || runtime.GOOS == "ios" {
		t.Skip("requires a desktop host Go toolchain")
	}

	srcDir := t.TempDir()
	mainGo := `package main

import (
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo/core"
)

func main() {
	b, err := mcp.Attach((*core.Scope)(nil), mcp.Config{})
	if err != nil {
		panic(err)
	}
	b.Detach()
}
`
	mainPath := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(mainPath, []byte(mainGo), 0o644); err != nil {
		t.Fatal(err)
	}

	binPath := filepath.Join(t.TempDir(), "release-mcp-check")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	buildCmd := exec.Command("go", "build", "-tags", "release", "-o", binPath, mainPath)
	env := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOFLAGS=") {
			continue
		}
		env = append(env, kv)
	}
	buildCmd.Env = env
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build -tags release failed: %v\n%s", err, out)
	}

	nmOut, err := exec.Command("go", "tool", "nm", binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("go tool nm failed: %v\n%s", err, nmOut)
	}
	forbiddenSubstrings := []string{
		"github.com/nsgo-dev/nsgo-game/pkg/mcp.(*Bridge).inspectTools",
		"github.com/nsgo-dev/nsgo-game/pkg/mcp.(*Bridge).assetTools",
		"github.com/nsgo-dev/nsgo-game/pkg/mcp.(*Bridge).screenshotTools",
		"github.com/nsgo-dev/nsgo-game/pkg/softraster.Rasterize",
		"github.com/nsgo-dev/nsgo-game/pkg/mcp.sanitizeValue",
		"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload.(*ShaderReloader)",
		"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload.(*MaterialReloader)",
		"github.com/nsgo-dev/nsgo-game/internal/webmcpbridge.",
	}
	syms := string(nmOut)
	for _, bad := range forbiddenSubstrings {
		if strings.Contains(syms, bad) {
			t.Errorf("release binary unexpectedly linked symbol matching %q", bad)
		}
	}
}
