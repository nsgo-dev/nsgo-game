package repocheck_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// TestFloatChecksFailOnNaN keeps every float tolerance check in the repository's tests failing on NaN. Every ordered comparison with NaN is false, so `if math.Abs(got-want) > tol { t.Errorf(...) }` passes silently when got is NaN; the check is written `!(math.Abs(got-want) <= tol)` instead, or guards the operand with math.IsNaN in the same condition (#5017, #5034). Only an if whose body does nothing but fail counts as a check: one that also sets a flag, counts or picks which assertions run, and one whose else branch can fail too, classifies the value, and a NaN guard belongs before it. A running maximum or minimum in a loop, `if d > worst { worst = d }`, skips NaN the same way when a later check reads worst, and is written `if math.IsNaN(d) || d > worst`. A comparison of operands that cannot be NaN (constants, and range values over a literal of constants) is never reported, so a selector on test inputs such as `zeta > 0 && ...` keeps its form; any other operand of && is reported with the advice to nest a selector rather than negate it. The test type-checks every test package of the workspace's modules (the root, examples, templates and tools) for the host platform, so integer and Duration comparisons are told apart from float ones. The light CI lane skips it, as it compiles the whole workspace.
func TestFloatChecksFailOnNaN(t *testing.T) {
	const mod = "github.com/nsgo-dev/nsgo-game/"
	findings, err := nanBlindChecks("./...", mod+"examples/...", mod+"template/...", mod+"tools/...", mod+"pkg/launcher/launcherassets/...")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.acc {
			t.Errorf("%s: %s keeps a running maximum or minimum that a check reads, but skips NaN; write it as %s", f.pos, f.old, f.fix)
		} else if f.conj {
			t.Errorf("%s: %s is false for NaN, which skips the check; if it decides whether the check fails, write it as %s, and if it only selects which cases are checked, move it to an outer if around the check or test its operand with math.IsNaN, never negate it", f.pos, f.old, f.fix)
		} else {
			t.Errorf("%s: %s reports a test failure but is false for NaN; write it as %s", f.pos, f.old, f.fix)
		}
	}
}

// TestFloatChecksFailOnNaNFixture runs the check on a fixture whose lines marked `// want` must be reported (`// want conj` as an operand of &&) and whose other comparisons must not.
func TestFloatChecksFailOnNaNFixture(t *testing.T) {
	const dir = "internal/repocheck/testdata/nancheck"
	findings, err := nanBlindChecks("./" + dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range findings {
		g := fmt.Sprintf("%s:%d", filepath.Base(f.pos.Filename), f.pos.Line)
		if f.conj {
			g += " conj"
		}
		got = append(got, g)
	}
	var want []string
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if strings.HasSuffix(line, "// want") {
				want = append(want, fmt.Sprintf("%s:%d", filepath.Base(name), i+1))
			} else if strings.HasSuffix(line, "// want conj") {
				want = append(want, fmt.Sprintf("%s:%d conj", filepath.Base(name), i+1))
			}
		}
	}
	if len(want) == 0 {
		t.Fatalf("%s has no line marked // want", dir)
	}
	if !slices.Equal(got, want) {
		t.Errorf("reported %v, want %v", got, want)
	}
}

type nanFinding struct {
	pos      token.Position
	end      int // byte offset of the end of old
	old, fix string
	acc      bool // a running maximum or minimum rather than a check
	conj     bool // an operand of &&, which may only select the cases the check applies to
}

type nanListPkg struct {
	ImportPath string
	Dir        string
	ForTest    string
	GoFiles    []string
	Export     string
	ImportMap  map[string]string
	Error      *struct{ Err string }
}

// nanBlindChecks type-checks the test packages matching the patterns and returns the float comparisons that send a test into a failure while NaN makes them false.
func nanBlindChecks(patterns ...string) ([]nanFinding, error) {
	out, err := runGoList(append([]string{"-e", "-export", "-deps", "-test", "-json=ImportPath,Dir,ForTest,GoFiles,Export,ImportMap,Error"}, patterns...)...)
	if err != nil {
		return nil, err
	}
	exports := map[string]string{}
	var tests []nanListPkg
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p nanListPkg
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("decode go list output: %w", err)
		}
		if p.Error != nil {
			if strings.Contains(p.Error.Err, "build constraints exclude all Go files") {
				continue
			}
			return nil, fmt.Errorf("go list %s: %s", p.ImportPath, p.Error.Err)
		}
		if p.Export != "" {
			exports[p.ImportPath] = p.Export
		}
		if p.ForTest != "" && slices.ContainsFunc(p.GoFiles, func(f string) bool { return strings.HasSuffix(f, "_test.go") }) {
			tests = append(tests, p)
		}
	}

	var (
		mu       sync.Mutex
		findings []nanFinding
		errs     []error
		wg       sync.WaitGroup
		next     = make(chan nanListPkg)
	)
	root, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for p := range next {
				fs, err := nanCheckPackage(fset, root, p, exports)
				mu.Lock()
				findings = append(findings, fs...)
				if err != nil {
					errs = append(errs, err)
				}
				mu.Unlock()
			}
		})
	}
	for _, p := range tests {
		next <- p
	}
	close(next)
	wg.Wait()
	if len(errs) > 0 {
		return nil, errs[0]
	}
	slices.SortFunc(findings, func(a, b nanFinding) int {
		if c := strings.Compare(a.pos.Filename, b.pos.Filename); c != 0 {
			return c
		}
		return a.pos.Offset - b.pos.Offset
	})
	return findings, nil
}

// nanCheckPackage type-checks one test package and returns its findings, with file names relative to root so messages name repository paths.
func nanCheckPackage(fset *token.FileSet, root string, p nanListPkg, exports map[string]string) ([]nanFinding, error) {
	var files []*ast.File
	for _, name := range p.GoFiles {
		path := filepath.Join(p.Dir, name)
		if rel, err := filepath.Rel(root, path); err == nil {
			path = rel
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		if mapped, ok := p.ImportMap[path]; ok {
			path = mapped
		}
		exp, ok := exports[path]
		if !ok {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(exp)
	})
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: imp}
	path, _, _ := strings.Cut(p.ImportPath, " ")
	if _, err := conf.Check(path, fset, files, info); err != nil {
		return nil, fmt.Errorf("type-check %s: %w", p.ImportPath, err)
	}
	var findings []nanFinding
	for _, f := range files {
		name := fset.File(f.Pos()).Name()
		if !strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		c := &nanChecker{fset: fset, info: info, src: src}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			c.fn = fd.Body
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				var list []ast.Stmt
				switch n := n.(type) {
				case *ast.BlockStmt:
					list = n.List
				case *ast.CaseClause:
					list = n.Body
				case *ast.CommClause:
					list = n.Body
				default:
					return true
				}
				// An earlier `if math.IsNaN(d) { t.Fatal(...) }` or `{ return ... }` in the same block guards the statements after it, until a statement between them may change d.
				var guarded []ast.Expr
				for _, st := range list {
					ifs, ok := st.(*ast.IfStmt)
					if !ok {
						guarded = c.unchanged(guarded, st)
						continue
					}
					c.ifChain(ifs, guarded)
					guarded = c.unchanged(guarded, st)
					if ifs.Else == nil && c.terminates(ifs.Body.List) {
						// A variable the if's init statement declares goes out of scope with the if, so a later operand spelled the same names another variable.
						scoped := c.writes(ifs.Init)
						for _, e := range c.nanTests(ifs.Cond) {
							if !c.refersTo(e, scoped) {
								guarded = append(guarded, e)
							}
						}
					}
				}
				return true
			})
		}
		findings = append(findings, c.findings...)
	}
	return findings, nil
}

type nanChecker struct {
	fset     *token.FileSet
	info     *types.Info
	src      []byte
	fn       *ast.BlockStmt // body of the function declaration being checked
	findings []nanFinding
}

// ifChain checks an if statement and the else-if arms after it. tested holds the operands that earlier statements of the block, or earlier arms of the chain, already sent away when NaN: `if math.IsNaN(e) { t.Fatal(...) } else if e > tol { t.Fatal(...) }` reaches the comparison only for a non-NaN e.
func (c *nanChecker) ifChain(n *ast.IfStmt, tested []ast.Expr) {
	tested = c.unchanged(tested, n.Init)
	if next, ok := n.Else.(*ast.IfStmt); ok {
		c.ifChain(next, append(slices.Clip(tested), c.nanTests(n.Cond)...))
	}
	// An if whose else branch can fail too, like a switch case, classifies the value between expected outcomes rather than checking it; a NaN guard belongs before it.
	if n.Else != nil && c.reportsFailure([]ast.Stmt{n.Else}) {
		return
	}
	if c.onlyFails(n.Body.List) {
		c.comparisons(n.Cond, append(slices.Clip(tested), c.allNaNTests(n.Cond)...), false)
		return
	}
	c.accumulator(n, append(slices.Clip(tested), c.orNaNTests(n.Cond)...))
}

// terminates reports whether the statements end the path through them for the value they test: they report a test failure unconditionally, as one of the statements themselves rather than under a nested condition, or end in a return, continue, break or goto.
func (c *nanChecker) terminates(stmts []ast.Stmt) bool {
	if len(stmts) == 0 {
		return false
	}
	switch stmts[len(stmts)-1].(type) {
	case *ast.ReturnStmt, *ast.BranchStmt:
		return true
	}
	return slices.ContainsFunc(stmts, func(st ast.Stmt) bool { return nanFailMethods[c.testingCall(st)] })
}

// unchanged returns the NaN-tested expressions that st cannot change: st neither assigns, declares, increments nor takes the address of a variable they read, and, for an expression that reads more than plain variables (a field, an element, a call result), st makes no call other than a testing method or a conversion. It returns a new slice.
func (c *nanChecker) unchanged(tested []ast.Expr, st ast.Stmt) []ast.Expr {
	if st == nil || len(tested) == 0 {
		return slices.Clip(tested)
	}
	written := c.writes(st)
	calls := c.calls(st)
	var kept []ast.Expr
	for _, e := range tested {
		if c.refersTo(e, written) {
			continue
		}
		if calls {
			if _, plain := e.(*ast.Ident); !plain {
				continue
			}
		}
		kept = append(kept, e)
	}
	return kept
}

// writes returns the names of the variables that n assigns, declares, increments or decrements, ranges into, or takes the address of.
func (c *nanChecker) writes(n ast.Node) map[string]bool {
	names := map[string]bool{}
	if n == nil {
		return names
	}
	add := func(e ast.Expr) {
		if id, ok := nanRoot(e).(*ast.Ident); ok {
			names[id.Name] = true
		}
	}
	ast.Inspect(n, func(m ast.Node) bool {
		switch x := m.(type) {
		case *ast.AssignStmt:
			for _, l := range x.Lhs {
				add(l)
			}
		case *ast.IncDecStmt:
			add(x.X)
		case *ast.RangeStmt:
			if x.Key != nil {
				add(x.Key)
			}
			if x.Value != nil {
				add(x.Value)
			}
		case *ast.ValueSpec:
			for _, id := range x.Names {
				names[id.Name] = true
			}
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				add(x.X)
			}
		}
		return true
	})
	return names
}

// calls reports whether n calls a function or method other than a method on a testing value, a conversion or a builtin.
func (c *nanChecker) calls(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(m ast.Node) bool {
		call, ok := m.(*ast.CallExpr)
		if found || !ok {
			return !found
		}
		if tv := c.info.Types[call.Fun]; tv.IsType() || tv.IsBuiltin() {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if tv, ok := c.info.Types[sel.X]; ok && fromTestingPkg(tv.Type) {
				return true
			}
			// Package math's functions are pure.
			if fn, ok := c.info.Uses[sel.Sel].(*types.Func); ok && fn.Pkg() != nil && fn.Pkg().Path() == "math" {
				return true
			}
		}
		found = true
		return false
	})
	return found
}

// refersTo reports whether e reads a variable named in names.
func (c *nanChecker) refersTo(e ast.Expr, names map[string]bool) bool {
	if len(names) == 0 {
		return false
	}
	found := false
	ast.Inspect(e, func(m ast.Node) bool {
		if id, ok := m.(*ast.Ident); ok && names[id.Name] {
			found = true
		}
		return !found
	})
	return found
}

// nanRoot strips parentheses, field selections, indexing and dereferences down to the variable they start from.
func nanRoot(e ast.Expr) ast.Expr {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.SelectorExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		default:
			return e
		}
	}
}

// accumulator reports `if v > acc { acc = v }` and `if v < acc { acc = v }` (the body may also assign an index or count beside acc) when NaN skips the update and a later check in the function reads acc: the check then sees the largest or smallest non-NaN value and passes. A clamp against a constant (`if v > 1 { v = 1 }`) is not an accumulator.
func (c *nanChecker) accumulator(n *ast.IfStmt, tested []ast.Expr) {
	var assigns []*ast.AssignStmt
	for _, st := range n.Body.List {
		switch s := st.(type) {
		case *ast.AssignStmt:
			if s.Tok != token.ASSIGN || len(s.Lhs) != len(s.Rhs) {
				return
			}
			assigns = append(assigns, s)
		case *ast.IncDecStmt:
		default:
			return
		}
	}
	if len(assigns) > 0 {
		c.accComparisons(n, n.Cond, assigns, tested, false)
	}
}

// accComparisons looks for accumulator comparisons reachable from e through parentheses and &&; inAnd records whether e is an operand of &&, which the fix then parenthesizes.
func (c *nanChecker) accComparisons(n *ast.IfStmt, e ast.Expr, assigns []*ast.AssignStmt, tested []ast.Expr, inAnd bool) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		c.accComparisons(n, x.X, assigns, tested, inAnd)
	case *ast.BinaryExpr:
		switch x.Op {
		case token.LAND:
			c.accComparisons(n, x.X, assigns, tested, true)
			c.accComparisons(n, x.Y, assigns, tested, true)
		case token.GTR, token.GEQ, token.LSS, token.LEQ:
			tx, ty := c.info.Types[x.X], c.info.Types[x.Y]
			if !isBasic(tx.Type, types.IsFloat) || !isBasic(ty.Type, types.IsFloat) || tx.Value != nil || ty.Value != nil {
				return
			}
			lt, rt := c.text(x.X), c.text(x.Y)
			for _, s := range assigns {
				for i := range s.Lhs {
					var acc, val ast.Expr
					switch l, r := c.text(s.Lhs[i]), c.text(s.Rhs[i]); {
					case l == lt && r == rt:
						acc, val = x.X, x.Y
					case l == rt && r == lt:
						acc, val = x.Y, x.X
					default:
						continue
					}
					if c.isTested(tested, val) || !c.runsAcross(acc, n) || !c.feedsCheck(acc, n) {
						return
					}
					v := c.text(val)
					if isBasic(c.info.Types[val].Type, types.IsFloat) && c.info.Types[val].Type.Underlying().(*types.Basic).Kind() == types.Float32 {
						v = "float64(" + v + ")"
					}
					fix := "math.IsNaN(" + v + ") || " + c.text(x)
					if inAnd {
						fix = "(" + fix + ")"
					}
					c.findings = append(c.findings, nanFinding{pos: c.fset.Position(x.Pos()), end: c.fset.Position(x.End()).Offset, old: c.text(x), fix: fix, acc: true})
					return
				}
			}
		}
	}
}

// runsAcross reports whether n sits in a loop and acc lives outside it, so acc carries a running value across iterations; `if got > want { got = want }` outside a loop clamps rather than accumulates.
func (c *nanChecker) runsAcross(acc ast.Expr, n *ast.IfStmt) bool {
	var loop ast.Node
	var stack []ast.Node
	ast.Inspect(c.fn, func(m ast.Node) bool {
		if loop != nil {
			return false
		}
		if m == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if m == n {
			for i := len(stack) - 1; i >= 0 && loop == nil; i-- {
				switch stack[i].(type) {
				case *ast.ForStmt, *ast.RangeStmt:
					loop = stack[i]
				}
			}
			return false
		}
		stack = append(stack, m)
		return true
	})
	if loop == nil {
		return false
	}
	root := acc
	for {
		switch x := root.(type) {
		case *ast.ParenExpr:
			root = x.X
			continue
		case *ast.SelectorExpr:
			root = x.X
			continue
		case *ast.IndexExpr:
			root = x.X
			continue
		case *ast.StarExpr:
			root = x.X
			continue
		}
		break
	}
	id, ok := root.(*ast.Ident)
	if !ok {
		return false
	}
	obj := c.info.Uses[id]
	return obj != nil && obj.Pos() < loop.Pos()
}

// feedsCheck reports whether a check after n in the function, an if whose body reports a test failure, reads acc in its condition.
func (c *nanChecker) feedsCheck(acc ast.Expr, n *ast.IfStmt) bool {
	want := c.text(acc)
	found := false
	ast.Inspect(c.fn, func(m ast.Node) bool {
		if found || m == nil {
			return false
		}
		ifs, ok := m.(*ast.IfStmt)
		if !ok || ifs.Pos() < n.End() || !c.reportsFailure(ifs.Body.List) {
			return true
		}
		ast.Inspect(ifs.Cond, func(e ast.Node) bool {
			if x, ok := e.(ast.Expr); ok && c.text(x) == want {
				found = true
			}
			return !found
		})
		return !found
	})
	return found
}

func (c *nanChecker) text(n ast.Node) string {
	return string(c.src[c.fset.Position(n.Pos()).Offset:c.fset.Position(n.End()).Offset])
}

func isBasic(t types.Type, flag types.BasicInfo) bool {
	if t == nil {
		return false
	}
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&flag != 0
}

var nanFailMethods = map[string]bool{"Error": true, "Errorf": true, "Fatal": true, "Fatalf": true, "Fail": true, "FailNow": true}

// reportsFailure reports whether the statements, outside nested function literals, call a failure method on a value from package testing (*testing.T, *testing.B, testing.TB and the like).
func (c *nanChecker) reportsFailure(stmts []ast.Stmt) bool {
	found := false
	for _, st := range stmts {
		ast.Inspect(st, func(n ast.Node) bool {
			if found {
				return false
			}
			switch n := n.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok || !nanFailMethods[sel.Sel.Name] {
					return true
				}
				if tv, ok := c.info.Types[sel.X]; ok && fromTestingPkg(tv.Type) {
					found = true
				}
			}
			return true
		})
	}
	return found
}

// testingCall returns the name of the testing method st calls, or "" when st is not such a call.
func (c *nanChecker) testingCall(st ast.Stmt) string {
	es, ok := st.(*ast.ExprStmt)
	if !ok {
		return ""
	}
	call, ok := es.X.(*ast.CallExpr)
	if !ok {
		return ""
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	if tv, ok := c.info.Types[sel.X]; !ok || !fromTestingPkg(tv.Type) {
		return ""
	}
	return sel.Sel.Name
}

// onlyFails reports whether the statements report a test failure and do nothing else: failure and log calls on a testing value, then optionally a return, continue or break. A body that also sets a flag, counts, assigns or branches selects values rather than checking them, and its condition keeps its form.
func (c *nanChecker) onlyFails(stmts []ast.Stmt) bool {
	failed := false
	for _, st := range stmts {
		switch s := st.(type) {
		case *ast.ReturnStmt:
			return failed
		case *ast.BranchStmt:
			return failed && (s.Tok == token.CONTINUE || s.Tok == token.BREAK)
		default:
			switch m := c.testingCall(st); {
			case nanFailMethods[m]:
				failed = true
			case m == "Log" || m == "Logf" || m == "Helper":
			default:
				return false
			}
		}
	}
	return failed
}

func fromTestingPkg(t types.Type) bool {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := t.(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "testing"
}

var nanNegated = map[token.Token]string{token.GTR: "<=", token.GEQ: "<", token.LSS: ">=", token.LEQ: ">"}

// comparisons reports the float ordering comparisons reachable from e through parentheses, && and ||, whose operands are not among the NaN-tested expressions. A comparison under ! is already true for NaN.
func (c *nanChecker) comparisons(e ast.Expr, tested []ast.Expr, conj bool) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		c.comparisons(x.X, tested, conj)
	case *ast.BinaryExpr:
		switch x.Op {
		case token.LOR, token.LAND:
			c.comparisons(x.X, tested, conj || x.Op == token.LAND)
			c.comparisons(x.Y, tested, conj || x.Op == token.LAND)
		case token.GTR, token.GEQ, token.LSS, token.LEQ:
			tx, ty := c.info.Types[x.X], c.info.Types[x.Y]
			if !isBasic(tx.Type, types.IsFloat) || !isBasic(ty.Type, types.IsFloat) || (c.nanFree(x.X) && c.nanFree(x.Y)) {
				return
			}
			if c.isTested(tested, x.X) || c.isTested(tested, x.Y) {
				return
			}
			c.findings = append(c.findings, nanFinding{
				pos:  c.fset.Position(x.Pos()),
				end:  c.fset.Position(x.End()).Offset,
				old:  c.text(x),
				fix:  "!(" + c.text(x.X) + " " + nanNegated[x.Op] + " " + c.text(x.Y) + ")",
				conj: conj,
			})
		}
	}
}

// nanFree reports whether e cannot be NaN: it is a constant, or, conversions aside, the value variable of a range over a composite literal of constants that the loop body never assigns, such as `for _, zeta := range []float64{0, 0.3, 1}`. A comparison of two such operands picks test inputs rather than checking a result.
func (c *nanChecker) nanFree(e ast.Expr) bool {
	if c.info.Types[e].Value != nil {
		return true
	}
	e = c.unconvert(e)
	if c.info.Types[e].Value != nil {
		return true
	}
	id, ok := e.(*ast.Ident)
	if !ok {
		return false
	}
	obj, ok := c.info.Uses[id].(*types.Var)
	if !ok {
		return false
	}
	free := false
	ast.Inspect(c.fn, func(n ast.Node) bool {
		r, ok := n.(*ast.RangeStmt)
		if !ok || r.Tok != token.DEFINE || r.Value == nil || r.Value.Pos() != obj.Pos() {
			return true
		}
		lit, ok := ast.Unparen(r.X).(*ast.CompositeLit)
		if !ok || len(lit.Elts) == 0 || c.writes(r.Body)[id.Name] {
			return false
		}
		free = true
		for _, el := range lit.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				el = kv.Value
			}
			if c.info.Types[el].Value == nil {
				free = false
			}
		}
		return false
	})
	return free
}

// isTested reports whether operand, without conversions, is spelled like one of the tested expressions.
func (c *nanChecker) isTested(tested []ast.Expr, operand ast.Expr) bool {
	want := c.text(c.unconvert(operand))
	return slices.ContainsFunc(tested, func(e ast.Expr) bool { return c.text(e) == want })
}

// unconvert strips parentheses and type conversions, so float64(x) and x name the same value.
func (c *nanChecker) unconvert(e ast.Expr) ast.Expr {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.CallExpr:
			if len(x.Args) != 1 || !c.info.Types[x.Fun].IsType() {
				return e
			}
			e = x.Args[0]
		default:
			return e
		}
	}
}

// isNaNArg returns the argument of a math.IsNaN call, without conversions, or nil when e is not such a call.
func (c *nanChecker) isNaNArg(e ast.Expr) ast.Expr {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return nil
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "IsNaN" {
		return nil
	}
	if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "math" {
		return nil
	}
	return c.unconvert(call.Args[0])
}

// allNaNTests returns the arguments of the math.IsNaN calls in cond, which guard the comparisons beside it, except under !: `!math.IsNaN(d) && d > tol` is false for a NaN d.
func (c *nanChecker) allNaNTests(cond ast.Expr) []ast.Expr {
	var args []ast.Expr
	ast.Inspect(cond, func(n ast.Node) bool {
		if u, ok := n.(*ast.UnaryExpr); ok && u.Op == token.NOT {
			return false
		}
		if e, ok := n.(ast.Expr); ok {
			if arg := c.isNaNArg(e); arg != nil {
				args = append(args, arg)
			}
		}
		return true
	})
	return args
}

// orNaNTests returns the arguments of the math.IsNaN calls that are operands of || in cond, through parentheses and &&: `math.IsNaN(e) || e > acc` takes the branch for a NaN e, `!math.IsNaN(e) && e > acc` does not.
func (c *nanChecker) orNaNTests(cond ast.Expr) []ast.Expr {
	var args []ast.Expr
	var walk func(e ast.Expr, underOr bool)
	walk = func(e ast.Expr, underOr bool) {
		switch x := e.(type) {
		case *ast.ParenExpr:
			walk(x.X, underOr)
		case *ast.BinaryExpr:
			if x.Op == token.LOR || x.Op == token.LAND {
				walk(x.X, x.Op == token.LOR)
				walk(x.Y, x.Op == token.LOR)
			}
		default:
			if arg := c.isNaNArg(e); arg != nil && underOr {
				args = append(args, arg)
			}
		}
	}
	walk(cond, false)
	return args
}

// nanTests returns the arguments of the math.IsNaN calls reachable from cond through parentheses and || only: an else branch, or the statements after an if that ends the path, run only when each of them is false.
func (c *nanChecker) nanTests(cond ast.Expr) []ast.Expr {
	switch x := cond.(type) {
	case *ast.ParenExpr:
		return c.nanTests(x.X)
	case *ast.BinaryExpr:
		if x.Op == token.LOR {
			return append(c.nanTests(x.X), c.nanTests(x.Y)...)
		}
	}
	if arg := c.isNaNArg(cond); arg != nil {
		return []ast.Expr{arg}
	}
	return nil
}
