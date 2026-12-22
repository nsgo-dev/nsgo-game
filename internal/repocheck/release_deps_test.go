package repocheck_test

import (
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestReleaseBuildsLinkNoTestingOrNetworkStack keeps the debug overlay, the MCP bridge, the plugin host and the starter template from linking the testing package, netplay or its WebTransport, QUIC and TLS stack under -tags release: games ship these packages wired in, and their release stubs only need the types that name them.
func TestReleaseBuildsLinkNoTestingOrNetworkStack(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "android" || runtime.GOOS == "ios" {
		t.Skip("requires a desktop host Go toolchain")
	}

	forbiddenDeps := []string{
		"testing",
		"crypto/tls",
		"net/http",
		"github.com/nsgo-dev/nsgo-game/pkg/online/netplay",
	}
	const forbiddenPrefix = "github.com/quic-go/"

	packages := []struct {
		dir, path string
	}{
		{".", "./pkg/tooling/gamedebug"},
		{".", "./pkg/gameplugin"},
		{".", "./pkg/mcp"},
		{".", "./pkg/a11y/flash"},
		{"template/template", "."},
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
			for _, p := range packages {
				pkg := runGoListJSON(t, p.dir, tc.env, "-tags", "release", p.path)
				for _, dep := range pkg.Deps {
					if slices.Contains(forbiddenDeps, dep) || strings.HasPrefix(dep, forbiddenPrefix) {
						t.Errorf("%s release build depends on %s", pkg.ImportPath, dep)
					}
				}
			}
		})
	}
}
