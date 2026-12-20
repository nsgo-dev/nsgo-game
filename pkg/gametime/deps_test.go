package gametime_test

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// TestDependenciesExclude3D checks that a program linking gametime links neither the 3D renderer nor NSGo's GPU package, so a 2D game, a headless simulation or a server can use the clock without the 3D stack (#4178). The 3D light adapters live in pkg/gametime/daynight3d.
func TestDependenciesExclude3D(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("go toolchain subprocess is unavailable on js/wasm")
	}
	forbidden := []string{
		"github.com/nsgo-dev/nsgo-game/pkg/render3d",
		"github.com/nsgo-dev/nsgo-game/pkg/gametime/daynight3d",
		"github.com/nsgo-dev/nsgo/gpu",
	}
	cmd := exec.Command("go", "list", "-deps", ".")
	cmd.Env = append(os.Environ(), "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps: %v\n%s", err, out)
	}
	for line := range strings.Lines(string(out)) {
		dep := strings.TrimSpace(line)
		for _, bad := range forbidden {
			if dep == bad {
				t.Errorf("gametime depends on %s", dep)
			}
		}
	}
}
