package repocheck_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// nightlyWorkflow is the workflow whose fuzz job lists its targets by hand in a matrix.
const nightlyWorkflow = ".github/workflows/nightly.yml"

// TestNightlyFuzzTargets checks the hand-split fuzz matrix in nightly.yml: every listed package and target pair names a func Target(f *testing.F) in that package's test files, and no pair is listed twice, so a renamed or mistyped target fails here instead of fuzzing nothing.
func TestNightlyFuzzTargets(t *testing.T) {
	pairs := nightlyFuzzPairs(t)
	if len(pairs) == 0 {
		t.Fatalf("%s: the fuzz job lists no targets", nightlyWorkflow)
	}
	seen := map[string]string{}
	targetsByPkg := map[string]map[string]bool{}
	for _, p := range pairs {
		key := p.pkg + " " + p.target
		if leg, ok := seen[key]; ok {
			t.Errorf("%s: fuzz target %s is listed in leg %s and again in leg %s", nightlyWorkflow, key, leg, p.leg)
			continue
		}
		seen[key] = p.leg
		targets, ok := targetsByPkg[p.pkg]
		if !ok {
			targets = fuzzFuncs(t, p.pkg)
			targetsByPkg[p.pkg] = targets
		}
		if !targets[p.target] {
			t.Errorf("%s: leg %s lists %s, but no _test.go file in %s declares func %s(f *testing.F)", nightlyWorkflow, p.leg, key, p.pkg, p.target)
		}
	}
}

type fuzzPair struct {
	leg, pkg, target string
}

// nightlyFuzzPairs reads the fuzz job's matrix include entries from nightly.yml and splits each entry's targets into package and target pairs.
func nightlyFuzzPairs(t *testing.T) []fuzzPair {
	t.Helper()
	data, err := os.ReadFile(nightlyWorkflow)
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Jobs map[string]struct {
			Strategy struct {
				Matrix struct {
					Include []struct {
						Leg     string `yaml:"leg"`
						Targets string `yaml:"targets"`
					} `yaml:"include"`
				} `yaml:"matrix"`
			} `yaml:"strategy"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &wf); err != nil {
		t.Fatalf("%s: %v", nightlyWorkflow, err)
	}
	job, ok := wf.Jobs["fuzz"]
	if !ok {
		t.Fatalf("%s: no fuzz job", nightlyWorkflow)
	}
	var pairs []fuzzPair
	for _, inc := range job.Strategy.Matrix.Include {
		if inc.Leg == "" {
			t.Errorf("%s: a fuzz matrix entry has no leg", nightlyWorkflow)
		}
		for line := range strings.SplitSeq(inc.Targets, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			if len(fields) != 2 || !strings.HasPrefix(fields[1], "Fuzz") {
				t.Errorf("%s: leg %s: %q is not a <package> <FuzzName> line", nightlyWorkflow, inc.Leg, line)
				continue
			}
			pairs = append(pairs, fuzzPair{leg: inc.Leg, pkg: fields[0], target: fields[1]})
		}
	}
	return pairs
}

// fuzzFuncs returns the names of the top-level func Name(f *testing.F) declarations in the _test.go files of the package directory dir.
func fuzzFuncs(t *testing.T, dir string) map[string]bool {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(filepath.FromSlash(dir), "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	funcs := map[string]bool{}
	fset := token.NewFileSet()
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Type.Params == nil || len(fn.Type.Params.List) != 1 {
				continue
			}
			if typeString(fn.Type.Params.List[0].Type) == "*testing.F" {
				funcs[fn.Name.Name] = true
			}
		}
	}
	return funcs
}

// typeString renders the parameter types a fuzz target can have, *testing.F, as written.
func typeString(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return "*" + typeString(e.X)
	case *ast.SelectorExpr:
		return typeString(e.X) + "." + e.Sel.Name
	case *ast.Ident:
		return e.Name
	}
	return ""
}
