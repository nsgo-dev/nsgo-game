package postfx

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// TestPlainChainHasNoPackageInitCompile guards against package-level initializers (such as var plain = sync.OnceValue(...))
// that force the Go linker to retain Compile and the shader compiler in binaries that only import postfx transitively (e.g. via pkg/a11y).
func TestPlainChainHasNoPackageInitCompile(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "view.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, val := range vs.Values {
				ast.Inspect(val, func(n ast.Node) bool {
					id, ok := n.(*ast.Ident)
					if ok && (id.Name == "Compile" || id.Name == "MustCompile" || id.Name == "OnceValue" || id.Name == "OnceValues") {
						t.Errorf("view.go package-level var references %s; initialize lazily inside a function with sync.Once so unused postfx compiles can be dead-code eliminated", id.Name)
					}
					return true
				})
			}
		}
	}
}
