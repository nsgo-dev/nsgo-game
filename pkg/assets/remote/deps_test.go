//go:build !js || !wasm

package remote_test

import (
	"os/exec"
	"strings"
	"testing"
)

// TestJSWasmDoesNotImportNetHTTP keeps net/http, net and crypto/tls out of web builds that load remote assets or DLC: the browser's fetch API makes the requests there, and the Go HTTP and TLS stack would add over a megabyte (brotli) to every cold download of the game (#4637).
func TestJSWasmDoesNotImportNetHTTP(t *testing.T) {
	forbidden := map[string]bool{
		"net/http":   true,
		"net":        true,
		"crypto/tls": true,
	}
	const pkg = "github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
	cmd := exec.Command("go", "list", "-deps", pkg)
	cmd.Env = append(cmd.Environ(), "GOOS=js", "GOARCH=wasm", "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("GOOS=js GOARCH=wasm go list -deps %s: %v\n%s", pkg, err, out)
	}
	var found []string
	for line := range strings.Lines(string(out)) {
		if dep := strings.TrimSpace(line); forbidden[dep] {
			found = append(found, dep)
		}
	}
	if len(found) > 0 {
		t.Errorf("%s on js/wasm must not depend on net/http, net, or crypto/tls, but pulls in: %s", pkg, strings.Join(found, ", "))
	}
}
