package importsettings_test

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// TestDependenciesExcludeProject checks that the sidecar format, and pkg/scenemodel which reads model LOD sidecars through it, link neither the game.yaml model (pkg/project) nor what it pulls in, such as Epic Online Services (#4180).
func TestDependenciesExcludeProject(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("go toolchain subprocess is unavailable on js/wasm")
	}
	cmd := exec.Command("go", "list", "-deps", ".", "../scenemodel")
	cmd.Env = append(os.Environ(), "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps: %v\n%s", err, out)
	}
	for line := range strings.Lines(string(out)) {
		switch dep := strings.TrimSpace(line); dep {
		case "github.com/nsgo-dev/nsgo-game/pkg/project", "github.com/nsgo-dev/nsgo-game/pkg/online/eos":
			t.Errorf("importsettings or scenemodel depends on %s", dep)
		}
	}
}
