package mcp_test

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestMCPImportIsolation verifies that pkg/mcp does not link optional 3D
// rendering, scene model, animation, or mcp3d/mcpui subpackages, and does not
// directly import 3D physics, 3D world, or gameui packages on native or js/wasm
// targets.
func TestMCPImportIsolation(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("go toolchain subprocess is unavailable on js/wasm")
	}

	forbiddenDeps := []string{
		"github.com/nsgo-dev/nsgo-game/pkg/render3d",
		"github.com/nsgo-dev/nsgo-game/pkg/scenemodel",
		"github.com/nsgo-dev/nsgo-game/pkg/anim3d",
		"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcp3d",
		"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcpui",
	}
	forbiddenDirect := []string{
		"github.com/nsgo-dev/nsgo-game/pkg/render3d",
		"github.com/nsgo-dev/nsgo-game/pkg/scenemodel",
		"github.com/nsgo-dev/nsgo-game/pkg/anim3d",
		"github.com/nsgo-dev/nsgo-game/pkg/world3d",
		"github.com/nsgo-dev/nsgo-game/pkg/physics3d",
		"github.com/nsgo-dev/nsgo-game/pkg/gameui",
		"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcp3d",
		"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcpui",
	}

	targets := []struct {
		name string
		env  []string
	}{
		{name: "native"},
		{name: "js/wasm", env: []string{"GOOS=js", "GOARCH=wasm"}},
	}

	baseEnv := filterEnv(os.Environ(), "GOFLAGS", "GOOS", "GOARCH")
	baseEnv = append(baseEnv, "GOFLAGS=")

	for _, tc := range targets {
		t.Run(tc.name, func(t *testing.T) {
			env := append(slices.Clone(baseEnv), tc.env...)

			deps := goListLines(t, env, "list", "-deps", ".")
			for _, bad := range forbiddenDeps {
				if slices.Contains(deps, bad) {
					t.Errorf("pkg/mcp (%s) transitively depends on forbidden package %s", tc.name, bad)
				}
			}

			direct := goListLines(t, env, "list", "-f", `{{join .Imports "\n"}}`, ".")
			for _, bad := range forbiddenDirect {
				if slices.Contains(direct, bad) {
					t.Errorf("pkg/mcp (%s) directly imports forbidden package %s", tc.name, bad)
				}
			}
		})
	}
}

func goListLines(t *testing.T, env []string, args ...string) []string {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go %s failed: %v\n%s", strings.Join(args, " "), err, out)
	}
	var lines []string
	for line := range strings.Lines(string(out)) {
		line = strings.TrimSpace(line)
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func filterEnv(env []string, drop ...string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if slices.Contains(drop, key) {
			continue
		}
		out = append(out, entry)
	}
	return out
}
