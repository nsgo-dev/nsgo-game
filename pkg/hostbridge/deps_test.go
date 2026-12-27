//go:build !js

package hostbridge_test

import (
	"os/exec"
	"strings"
	"testing"
)

// TestDoesNotLinkTheAssetManager keeps pkg/assets out of games that use the bridge without it: WatchGroup needs only three methods of a group (#5224).
func TestDoesNotLinkTheAssetManager(t *testing.T) {
	forbidden := map[string]bool{"github.com/nsgo-dev/nsgo-game/pkg/assets": true}
	const pkg = "github.com/nsgo-dev/nsgo-game/pkg/hostbridge"
	cmd := exec.Command("go", "list", "-deps", pkg)
	cmd.Env = append(cmd.Environ(), "GOOS=js", "GOARCH=wasm", "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("GOOS=js GOARCH=wasm go list -deps %s: %v\n%s", pkg, err, out)
	}
	for line := range strings.Lines(string(out)) {
		if dep := strings.TrimSpace(line); forbidden[dep] {
			t.Errorf("%s links %s on js/wasm", pkg, dep)
		}
	}
}
