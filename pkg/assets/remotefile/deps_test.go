//go:build !js

package remotefile_test

import (
	"os/exec"
	"strings"
	"testing"
)

// TestDoesNotLinkTheAssetManager keeps pkg/assets, and the scene, tilemap and particle code it loads, out of programs that only download files, about 5% of a real web build (#5224). net/http, net and crypto/tls stay out for the reason pkg/assets/remote gives (#4637).
func TestDoesNotLinkTheAssetManager(t *testing.T) {
	forbidden := map[string]bool{"github.com/nsgo-dev/nsgo-game/pkg/assets": true, "net/http": true, "net": true, "crypto/tls": true}
	const pkg = "github.com/nsgo-dev/nsgo-game/pkg/assets/remotefile"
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
