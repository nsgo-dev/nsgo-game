package repocheck_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var forbiddenRuntimeParserPkgs = map[string]bool{
	"go/ast":     true,
	"go/format":  true,
	"go/parser":  true,
	"go/printer": true,
	"go/scanner": true,
	"go/token":   true,
	"go/types":   true,
}

type depTarget struct {
	name string
	env  []string
}

var runtimeParserTargets = []depTarget{
	{name: "native"},
	{name: "wasm", env: []string{"GOOS=js", "GOARCH=wasm"}},
}

// runGoListDeps runs `go list -deps -f '{{.ImportPath}} {{join .Imports " "}}'`
// and returns a map of importPath -> direct imports.
func runGoListDeps(t *testing.T, dir string, env []string, args ...string) map[string][]string {
	t.Helper()
	cmdArgs := append([]string{"list", "-deps", "-f", `{{.ImportPath}} {{join .Imports " "}}`}, args...)
	cmd := exec.Command("go", cmdArgs...)
	if dir != "" {
		cmd.Dir = dir
	}
	// Clear GOFLAGS so invoking tests with e.g. GOFLAGS=-race does not fail GOOS=js GOARCH=wasm list calls.
	cmd.Env = append(os.Environ(), "GOFLAGS=")
	if len(env) > 0 {
		cmd.Env = append(cmd.Env, env...)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go %s (dir=%q env=%v): %v\n%s%s", strings.Join(cmdArgs, " "), dir, env, err, out, stderr.String())
	}
	deps := make(map[string][]string)
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		deps[fields[0]] = fields[1:]
	}
	return deps
}

func isGameModulePkg(importPath string) bool {
	return importPath == "github.com/nsgo-dev/nsgo-game" || strings.HasPrefix(importPath, "github.com/nsgo-dev/nsgo-game/")
}

// TestRuntimePackagesDoNotLinkModuleGoParser ensures pkg/jsonschema,
// pkg/jsonschema/schemadocs and pkg/postfx do not pull go/parser, go/ast, go/scanner, or go/token from this
// module into native or WebAssembly builds (issue #2915).
func TestRuntimePackagesDoNotLinkModuleGoParser(t *testing.T) {
	for _, target := range runtimeParserTargets {
		t.Run("jsonschema/"+target.name, func(t *testing.T) {
			deps := runGoListDeps(t, "", target.env, "./pkg/jsonschema")
			for pkg := range deps {
				if forbiddenRuntimeParserPkgs[pkg] {
					t.Errorf("./pkg/jsonschema (%s) must not transitively depend on %s", target.name, pkg)
				}
			}
		})

		// Packages that build published schemas at run time read field descriptions from schemadocs' embedded copy, which links no parser, rather than from sources through sourcedocs (#3790).
		t.Run("schemadocs/"+target.name, func(t *testing.T) {
			deps := runGoListDeps(t, "", target.env, "./pkg/jsonschema/schemadocs")
			for pkg := range deps {
				if forbiddenRuntimeParserPkgs[pkg] {
					t.Errorf("./pkg/jsonschema/schemadocs (%s) must not transitively depend on %s", target.name, pkg)
				}
			}
		})
		for _, dir := range []string{"./pkg/cutscene", "./pkg/sceneformat"} {
			t.Run(strings.TrimPrefix(dir, "./pkg/")+"/"+target.name, func(t *testing.T) {
				deps := runGoListDeps(t, "", target.env, dir)
				if _, ok := deps["github.com/nsgo-dev/nsgo-game/pkg/jsonschema/schemadocs"]; !ok {
					t.Fatalf("%s (%s) no longer depends on schemadocs; update this test", dir, target.name)
				}
				if _, ok := deps["github.com/nsgo-dev/nsgo-game/pkg/jsonschema/sourcedocs"]; ok {
					t.Errorf("%s (%s) must not depend on sourcedocs", dir, target.name)
				}
			})
		}

		t.Run("postfx/"+target.name, func(t *testing.T) {
			// pkg/postfx depends on github.com/nsgo-dev/nsgo/core, whose shader front
			// end is tracked separately in nsgo-dev/nsgo; verify no package in this
			// module imported by pkg/postfx links go/parser or its siblings.
			deps := runGoListDeps(t, "", target.env, "./pkg/postfx")
			for pkg, imports := range deps {
				if !isGameModulePkg(pkg) {
					continue
				}
				for _, imp := range imports {
					if forbiddenRuntimeParserPkgs[imp] {
						t.Errorf("./pkg/postfx (%s): module package %s must not import %s", target.name, pkg, imp)
					}
				}
			}
		})

		t.Run("caverun-release/"+target.name, func(t *testing.T) {
			deps := runGoListDeps(t, filepath.Join("examples", "caverun"), target.env, "-tags", "release", ".")
			for _, want := range []string{
				"github.com/nsgo-dev/nsgo-game/pkg/postfx",
				"github.com/nsgo-dev/nsgo-game/pkg/jsonschema",
			} {
				if _, ok := deps[want]; !ok {
					t.Fatalf("examples/caverun (%s) no longer depends on %s; update the representative game target", target.name, want)
				}
			}
			for pkg, imports := range deps {
				if !isGameModulePkg(pkg) {
					continue
				}
				for _, imp := range imports {
					if forbiddenRuntimeParserPkgs[imp] {
						t.Errorf("examples/caverun -tags release (%s): module package %s must not import %s", target.name, pkg, imp)
					}
				}
			}
		})
	}
}
