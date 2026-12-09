package repocheck_test

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// headlessPackages are the importable packages a headless build, such as a dedicated server (docs/en/gameserver.md), links. None of them may depend on NSGo, the platform and windowing layer. Add a package here when another package gets the same headless guarantee. The patterns are relative to the repository root, where TestMain runs the tests.
var headlessPackages = []string{
	"./internal/savefile",
	"./pkg/online/gameserver/...",
	"./pkg/online/leaderboard/selfhost/client",
	"./pkg/online/admin",
	"./pkg/online/antiaddiction/...",
	"./pkg/online/liveops/analytics",
	"./pkg/online/liveops/crashreport",
	"./pkg/online/liveops/inbox/...",
	"./pkg/online/liveops/remoteconfig",
	"./pkg/online/liveops/schedule",
	"./pkg/online/realtime/...",
	"./pkg/online/storeverify/...",
	"./pkg/cues",
	"./pkg/datatable",
	"./pkg/jsonschema",
	"./pkg/spatial/index",
}

// TestHeadlessPackagesDoNotDependOnNSGo fails when a headless package pulls NSGo back in, for example through an import of tooling/hotreload.
func TestHeadlessPackagesDoNotDependOnNSGo(t *testing.T) {
	for _, pattern := range headlessPackages {
		out, err := exec.Command("go", "list", "-deps", pattern).CombinedOutput()
		if err != nil {
			t.Fatalf("go list -deps %s: %v\n%s", pattern, err, out)
		}
		var deps []string
		for line := range strings.Lines(string(out)) {
			line = strings.TrimSpace(line)
			if line == "github.com/nsgo-dev/nsgo" || strings.HasPrefix(line, "github.com/nsgo-dev/nsgo/") {
				deps = append(deps, line)
			}
		}
		if len(deps) > 0 {
			t.Errorf("%s must not depend on NSGo, but pulls in: %s", pattern, strings.Join(deps, ", "))
		}
	}
}

// TestRuntimePackagesDoNotDependOnExcelize verifies that github.com/xuri/excelize/v2 stays
// scoped to the CLI import helper (internal/gamecli/internal/datatablexlsx) and is never
// linked by games, pkg/datatable, or pkg/editor.
func TestRuntimePackagesDoNotDependOnExcelize(t *testing.T) {
	for _, pattern := range []string{"./pkg/datatable/...", "./pkg/editor/..."} {
		cmd := exec.Command("go", "list", "-deps", pattern)
		cmd.Env = append(os.Environ(), "GOFLAGS=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go list -deps %s: %v\n%s", pattern, err, out)
		}
		var deps []string
		for line := range strings.Lines(string(out)) {
			line = strings.TrimSpace(line)
			if strings.Contains(line, "github.com/xuri/excelize") {
				deps = append(deps, line)
			}
		}
		if len(deps) > 0 {
			t.Errorf("%s must not depend on excelize, but pulls in: %s", pattern, strings.Join(deps, ", "))
		}
	}
}

// TestAssetsDoesNotImportNetHTTP fails if core pkg/assets transitively imports
// net/http, crypto/tls, or net on native or WebAssembly targets (remote asset
// fetching and DLC belong in pkg/assets/remote).
func TestAssetsDoesNotImportNetHTTP(t *testing.T) {
	forbidden := []string{"net/http", "crypto/tls", "net"}
	baseEnv := make([]string, 0, len(os.Environ())+3)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOFLAGS=") || strings.HasPrefix(kv, "GOOS=") || strings.HasPrefix(kv, "GOARCH=") {
			continue
		}
		baseEnv = append(baseEnv, kv)
	}
	baseEnv = append(baseEnv, "GOFLAGS=")

	targets := []struct {
		name string
		env  []string
	}{
		{name: "native"},
		{name: "js/wasm", env: []string{"GOOS=js", "GOARCH=wasm"}},
	}
	for _, tc := range targets {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("go", "list", "-deps", "./pkg/assets")
			cmd.Env = append(slices.Clone(baseEnv), tc.env...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go list -deps ./pkg/assets (%s): %v\n%s", tc.name, err, out)
			}
			// NSGo's core already brings some of these on some targets (on windows, nsgo/core imports golang.org/x/sys/windows, which imports net), and every NSGo app has those whether or not it uses pkg/assets. Only a forbidden package that pkg/assets adds beyond nsgo/core counts.
			coreCmd := exec.Command("go", "list", "-deps", "github.com/nsgo-dev/nsgo/core")
			coreCmd.Env = cmd.Env
			coreOut, err := coreCmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go list -deps github.com/nsgo-dev/nsgo/core (%s): %v\n%s", tc.name, err, coreOut)
			}
			fromCore := map[string]bool{}
			for line := range strings.Lines(string(coreOut)) {
				fromCore[strings.TrimSpace(line)] = true
			}
			var found []string
			for line := range strings.Lines(string(out)) {
				dep := strings.TrimSpace(line)
				if slices.Contains(forbidden, dep) && !fromCore[dep] {
					found = append(found, dep)
				}
			}
			if len(found) > 0 {
				t.Errorf("./pkg/assets (%s) must not transitively import %v, but imports: %v", tc.name, forbidden, found)
			}
		})
	}
}

// TestScenePackagesDoNotLinkWindowing fails when a package a headless scene renderer such as Kiln uses links NSGo's windowing and UI packages or gameui, which import them (#3670). gameui glue for these packages lives in pkg/gameui/uiassets.
func TestScenePackagesDoNotLinkWindowing(t *testing.T) {
	forbidden := []string{"github.com/nsgo-dev/nsgo/desktop", "github.com/nsgo-dev/nsgo/ui", "github.com/nsgo-dev/game/pkg/gameui"}
	for _, pattern := range []string{"./pkg/resource", "./pkg/animclip", "./pkg/sceneformat", "./pkg/scenemodel"} {
		cmd := exec.Command("go", "list", "-deps", pattern)
		cmd.Env = append(os.Environ(), "GOFLAGS=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go list -deps %s: %v\n%s", pattern, err, out)
		}
		var deps []string
		for line := range strings.Lines(string(out)) {
			if dep := strings.TrimSpace(line); slices.Contains(forbidden, dep) {
				deps = append(deps, dep)
			}
		}
		if len(deps) > 0 {
			t.Errorf("%s must not link windowing or UI packages, but pulls in: %s", pattern, strings.Join(deps, ", "))
		}
	}
}
