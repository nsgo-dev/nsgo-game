//go:build !js || !wasm

package remote_test

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"slices"
	"strings"
	"testing"
)

// TestDLCOptionsAgreeAcrossTargets keeps the two declarations of DLCOptions equal: the web one leaves out HTTPClient so that js/wasm builds do not import net/http (#4637), and every other field, with its doc comment, must be the same on both.
func TestDLCOptionsAgreeAcrossTargets(t *testing.T) {
	native := dlcOptionsFields(t, "dlc_options_other.go")
	web := dlcOptionsFields(t, "dlc_options_js.go")
	i := slices.IndexFunc(native, func(f string) bool { return strings.Contains(f, "\nHTTPClient *http.Client") })
	if i < 0 {
		t.Fatal("dlc_options_other.go: DLCOptions has no HTTPClient *http.Client field")
	}
	native = slices.Delete(native, i, i+1)
	if !slices.Equal(native, web) {
		t.Errorf("DLCOptions fields differ between targets apart from HTTPClient:\nnative:\n%s\n\nweb:\n%s", strings.Join(native, "\n\n"), strings.Join(web, "\n\n"))
	}
}

// dlcOptionsFields returns each field of DLCOptions in file as its doc comment followed by its declaration.
func dlcOptionsFields(t *testing.T, file string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var fields []string
	ast.Inspect(f, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok || ts.Name.Name != "DLCOptions" {
			return true
		}
		for _, field := range ts.Type.(*ast.StructType).Fields.List {
			var typ strings.Builder
			if err := printer.Fprint(&typ, fset, field.Type); err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, name := range field.Names {
				names = append(names, name.Name)
			}
			fields = append(fields, field.Doc.Text()+"\n"+strings.Join(names, ", ")+" "+typ.String())
		}
		return false
	})
	if len(fields) == 0 {
		t.Fatalf("%s: no DLCOptions struct", file)
	}
	return fields
}
