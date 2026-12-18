package softraster_test

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// TestDependenciesExcludeTestingAndMCP checks that a program linking softraster links neither the testing package nor the MCP server, on native and js/wasm targets (#3655).
func TestDependenciesExcludeTestingAndMCP(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("go toolchain subprocess is unavailable on js/wasm")
	}
	for _, target := range []struct {
		name string
		env  []string
	}{
		{name: "native"},
		{name: "js/wasm", env: []string{"GOOS=js", "GOARCH=wasm"}},
	} {
		t.Run(target.name, func(t *testing.T) {
			cmd := exec.Command("go", "list", "-deps", ".")
			cmd.Env = append(os.Environ(), "GOFLAGS=")
			cmd.Env = append(cmd.Env, target.env...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go list -deps: %v\n%s", err, out)
			}
			for line := range strings.Lines(string(out)) {
				dep := strings.TrimSpace(line)
				if dep == "testing" || strings.HasPrefix(dep, "testing/") {
					t.Errorf("softraster depends on %s", dep)
				}
				if dep == "github.com/nsgo-dev/nsgo-game/pkg/mcp" || strings.HasPrefix(dep, "github.com/nsgo-dev/nsgo-game/pkg/mcp/") || strings.HasPrefix(dep, "github.com/nsgo-dev/nsgo/automation") {
					t.Errorf("softraster depends on the MCP server package %s", dep)
				}
			}
		})
	}
}
