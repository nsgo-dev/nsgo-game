//go:build !js || !wasm

package httpfetch_test

import (
	"os/exec"
	"strings"
	"testing"
)

// TestJSWasmDoesNotImportNetHTTP enforces that building httpfetch for js/wasm never pulls net/http, net, or crypto/tls into web builds, which is the package's reason to exist.
func TestJSWasmDoesNotImportNetHTTP(t *testing.T) {
	forbidden := map[string]bool{
		"net/http":   true,
		"net":        true,
		"crypto/tls": true,
	}
	const pkg = "github.com/nsgo-dev/nsgo-game/pkg/online/httpfetch"
	cmd := exec.Command("go", "list", "-deps", pkg)
	cmd.Env = append(cmd.Environ(), "GOOS=js", "GOARCH=wasm", "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("GOOS=js GOARCH=wasm go list -deps %s: %v\n%s", pkg, err, out)
	}
	var found []string
	for line := range strings.Lines(string(out)) {
		dep := strings.TrimSpace(line)
		if forbidden[dep] {
			found = append(found, dep)
		}
	}
	if len(found) > 0 {
		t.Errorf("%s on js/wasm must not depend on net/http, net, or crypto/tls, but pulls in: %s", pkg, strings.Join(found, ", "))
	}
}
