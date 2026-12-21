package wsclient_test

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// TestBrowserBuildExcludesHTTPAndTLS checks that a js/wasm program linking wsclient links neither net/http nor crypto/tls: the browser dials through its own WebSocket API, and Options.Header, the one field that once named an http type, is native only (#4368).
func TestBrowserBuildExcludesHTTPAndTLS(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("go toolchain subprocess is unavailable on js/wasm")
	}
	cmd := exec.Command("go", "list", "-deps", ".")
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOOS=js", "GOARCH=wasm")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps: %v\n%s", err, out)
	}
	for line := range strings.Lines(string(out)) {
		switch dep := strings.TrimSpace(line); dep {
		case "net/http", "crypto/tls":
			t.Errorf("wsclient on js/wasm depends on %s", dep)
		}
	}
}
