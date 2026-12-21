package repocheck_test

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// headlessPackages are the importable packages a headless build, such as a dedicated server (docs/public/en/gameserver.md), links. None of them may depend on NSGo, the platform and windowing layer. Add a package here when another package gets the same headless guarantee. The patterns are relative to the repository root, where TestMain runs the tests.
//
// Stable packages whose exported APIs take NSGo core or sound types (pkg/save, pkg/math2d, pkg/physics, pkg/tilemap) cannot drop those signatures without a prior deprecation cycle; headless gameplay packages depend on their NSGo-free peers (such as pkg/save/savepart, pkg/spatial/index, pkg/quality/qualitylevel, pkg/physics3d, pkg/world3d) instead.
var headlessPackages = []string{
	"./internal/atomicfile",
	"./internal/flashcolor",
	"./internal/savefile",
	"./pkg/online/accounts/accountwire",
	"./pkg/online/gameserver/...",
	"./pkg/online/httpfetch",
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
	"./pkg/ability",
	"./pkg/cues",
	"./pkg/datatable",
	"./pkg/expr",
	"./pkg/inventory",
	"./pkg/jsonschema",
	"./pkg/loot",
	"./pkg/physics3d",
	"./pkg/quality/qualitylevel",
	"./pkg/rpgdata",
	"./pkg/save/savepart",
	"./pkg/spatial/index",
	"./pkg/stats",
	"./pkg/world3d",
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

// cpuGeometryPackages build and process meshes on the CPU, for level, collision and lightmap bakers and servers. They may depend on nsgo/core, because mesh3d.Mesh.Colors is a core.Color, so they cannot join headlessPackages, but they must link neither the GPU renderer nor the audio stack. They can join headlessPackages once NSGo publishes its color and geometry values outside nsgo/core (https://github.com/nsgo-dev/nsgo/issues/5190).
var cpuGeometryPackages = []string{
	"./pkg/mesh3d",
	"./pkg/voxel",
	"./pkg/world3d/csg",
}

// cpuGeometryForbiddenDeps are the packages a CPU geometry package must not link.
var cpuGeometryForbiddenDeps = []string{
	"github.com/nsgo-dev/nsgo/gpu",
	"github.com/nsgo-dev/nsgo/audio",
	"github.com/nsgo-dev/nsgo-game/pkg/render3d",
}

// TestCPUGeometryPackagesDoNotDependOnRenderer fails when a CPU geometry package pulls the renderer back in, for example by spelling render3d.Mesh instead of mesh3d.Mesh (#4201, #4202).
func TestCPUGeometryPackagesDoNotDependOnRenderer(t *testing.T) {
	for _, pattern := range cpuGeometryPackages {
		out, err := exec.Command("go", "list", "-deps", pattern).CombinedOutput()
		if err != nil {
			t.Fatalf("go list -deps %s: %v\n%s", pattern, err, out)
		}
		var deps []string
		for line := range strings.Lines(string(out)) {
			if dep := strings.TrimSpace(line); slices.Contains(cpuGeometryForbiddenDeps, dep) {
				deps = append(deps, dep)
			}
		}
		if len(deps) > 0 {
			t.Errorf("%s must not depend on the GPU renderer or audio, but pulls in: %s", pattern, strings.Join(deps, ", "))
		}
	}
}

// TestGameClientsDoNotLinkAccountService fails when the game-side liveops SDK links the account service again: it shares only the wire types and errors in accounts/accountwire, so games do not ship the operator admin listener, the audit log, the health handlers or argon2 password hashing (#4182).
func TestGameClientsDoNotLinkAccountService(t *testing.T) {
	forbidden := []string{
		"github.com/nsgo-dev/nsgo-game/pkg/online/accounts",
		"github.com/nsgo-dev/nsgo-game/pkg/online/admin",
		"github.com/nsgo-dev/nsgo-game/pkg/online/audit",
		"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth",
		"github.com/nsgo-dev/nsgo-game/pkg/online/internal/passhash",
		"golang.org/x/crypto/argon2",
	}
	for _, pattern := range []string{"./pkg/online/liveops", "./pkg/online/accounts/accountwire"} {
		out, err := exec.Command("go", "list", "-deps", pattern).CombinedOutput()
		if err != nil {
			t.Fatalf("go list -deps %s: %v\n%s", pattern, err, out)
		}
		for line := range strings.Lines(string(out)) {
			if dep := strings.TrimSpace(line); slices.Contains(forbidden, dep) {
				t.Errorf("%s links %s; import the shared account values from pkg/online/accounts/accountwire instead", pattern, dep)
			}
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

// TestRuntimePackagesDoNotLinkTesting fails when random, or sceneformat through it, links package testing into a game again; random's test helpers live in random/randomtest (#3666).
func TestRuntimePackagesDoNotLinkTesting(t *testing.T) {
	for _, pattern := range []string{"./pkg/random", "./pkg/sceneformat"} {
		cmd := exec.Command("go", "list", "-deps", pattern)
		cmd.Env = append(os.Environ(), "GOFLAGS=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go list -deps %s: %v\n%s", pattern, err, out)
		}
		for line := range strings.Lines(string(out)) {
			if dep := strings.TrimSpace(line); dep == "testing" || strings.HasPrefix(dep, "testing/") {
				t.Errorf("%s links %s; keep test helpers in a separate package such as random/randomtest", pattern, dep)
			}
		}
	}
}

// TestTextDoesNotLink3D fails when pkg/text, which 2D games and headless layout tools use, links the 3D scene, save, sound, GPU or audio packages again; world-space text takes a text.WorldView, which render3d.TextView builds from a camera (#4193).
func TestTextDoesNotLink3D(t *testing.T) {
	forbidden := []string{
		"github.com/nsgo-dev/nsgo-game/pkg/scene3d",
		"github.com/nsgo-dev/nsgo-game/pkg/save",
		"github.com/nsgo-dev/nsgo-game/pkg/sound",
		"github.com/nsgo-dev/nsgo/gpu",
		"github.com/nsgo-dev/nsgo/audio",
	}
	cmd := exec.Command("go", "list", "-deps", "./pkg/text")
	cmd.Env = append(os.Environ(), "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./pkg/text: %v\n%s", err, out)
	}
	for line := range strings.Lines(string(out)) {
		if dep := strings.TrimSpace(line); slices.Contains(forbidden, dep) {
			t.Errorf("./pkg/text links %s", dep)
		}
	}
}

// TestPhysics3DDoesNotDependOnGLTF fails when pkg/physics3d, or a package that builds on it without reading models itself, links the glTF loader or the mesh readers behind it again. Building colliders from glTF lives in pkg/physics3d/physics3dgltf (#4187).
func TestPhysics3DDoesNotDependOnGLTF(t *testing.T) {
	forbidden := []string{"github.com/nsgo-dev/nsgo-game/pkg/gltf", "github.com/hschendel/stl", "github.com/udhos/gwob"}
	for _, pattern := range []string{"./pkg/physics3d", "./pkg/world3d", "./pkg/vehicle3d", "./pkg/pathfind3d"} {
		out, err := exec.Command("go", "list", "-deps", pattern).CombinedOutput()
		if err != nil {
			t.Fatalf("go list -deps %s: %v\n%s", pattern, err, out)
		}
		var deps []string
		for line := range strings.Lines(string(out)) {
			line = strings.TrimSpace(line)
			if slices.ContainsFunc(forbidden, func(p string) bool { return line == p || strings.HasPrefix(line, p+"/") }) {
				deps = append(deps, line)
			}
		}
		if len(deps) > 0 {
			t.Errorf("%s must not depend on glTF or mesh file loaders (use pkg/physics3d/physics3dgltf), but pulls in: %s", pattern, strings.Join(deps, ", "))
		}
	}
}
