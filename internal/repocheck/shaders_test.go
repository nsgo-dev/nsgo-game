package repocheck_test

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuiltInShadersArePrecompiled keeps NSGo's Kage compiler, and the go/parser it links, out of games that only draw this module's own shaders: a package loads the IR compiled from its shaders/*.kage instead of compiling the source at run time. pkg/postfx compiles chains of the game's own effects, and pkg/tooling reloads shaders being edited.
func TestBuiltInShadersArePrecompiled(t *testing.T) {
	compilers := map[string]bool{"core.CompileShader": true, "core.MustCompileShader": true, "gpu.CompileKage": true}
	err := filepath.WalkDir("pkg", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch filepath.ToSlash(path) {
			case "pkg/postfx", "pkg/tooling":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if x, ok := sel.X.(*ast.Ident); ok && compilers[x.Name+"."+sel.Sel.Name] {
					t.Errorf("%s: %s.%s links the shader compiler into every game that imports the package; compile the shader with `go tool nsgo shader` and load it with core.LoadShaderIR", fset.Position(sel.Pos()), x.Name, sel.Sel.Name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestPrecompiledShadersAreCurrent compiles every shaders/*.kage again and compares it with the .nsgoir beside it.
func TestPrecompiledShadersAreCurrent(t *testing.T) {
	var sources []string
	err := filepath.WalkDir("pkg", func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".kage") {
			sources = append(sources, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) == 0 {
		t.Fatal("no .kage sources under pkg")
	}
	dir := t.TempDir()
	copies := make([]string, len(sources))
	for i, src := range sources {
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		copies[i] = filepath.Join(dir, strings.ReplaceAll(filepath.ToSlash(src), "/", "_"))
		if err := os.WriteFile(copies[i], data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("go", append([]string{"tool", "nsgo", "shader"}, copies...)...).CombinedOutput(); err != nil {
		t.Fatalf("go tool nsgo shader: %v\n%s", err, out)
	}
	for i, src := range sources {
		want, err := os.ReadFile(strings.TrimSuffix(copies[i], ".kage") + ".nsgoir")
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(strings.TrimSuffix(src, ".kage") + ".nsgoir")
		if err != nil {
			t.Error(err)
		} else if !bytes.Equal(got, want) {
			t.Errorf("%s: its .nsgoir is out of date; run go generate in %s", src, filepath.Dir(filepath.Dir(src)))
		}
	}
}
