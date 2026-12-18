package repocheck_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// docSampleExcerptMarker marks a fenced Go block in docs/public/en or docs/public/zh as an
// intentional pseudo-code or incomplete excerpt that must not compile under the
// documentation sample checker.
const docSampleExcerptMarker = "<!-- go: excerpt -->"

// explicitDocImports maps package qualifiers to import paths for NSGo, the
// standard library, and disambiguated game packages. Every unique public
// package of this module (excluding pkg/pixelfx/* subpackages whose short names
// collide with common game variables) is merged in from `go list`, and explicit
// `import` declarations on a documentation page always take precedence.
var explicitDocImports = map[string]string{
	// NSGo packages.
	"audio":        "github.com/nsgo-dev/nsgo/audio",
	"cloud":        "github.com/nsgo-dev/nsgo/cloud",
	"core":         "github.com/nsgo-dev/nsgo/core",
	"desktop":      "github.com/nsgo-dev/nsgo/desktop",
	"gamepad":      "github.com/nsgo-dev/nsgo/gamepad",
	"gameservices": "github.com/nsgo-dev/nsgo/gameservices",
	"gpu":          "github.com/nsgo-dev/nsgo/gpu",
	"i18n":         "github.com/nsgo-dev/nsgo/i18n",
	"microphone":   "github.com/nsgo-dev/nsgo/microphone",
	"mobile":       "github.com/nsgo-dev/nsgo/mobile",
	"nsgotest":     "github.com/nsgo-dev/nsgo/nsgotest",
	"ui":           "github.com/nsgo-dev/nsgo/ui",
	"updater":      "github.com/nsgo-dev/nsgo/updater",
	"web":          "github.com/nsgo-dev/nsgo/web",
	"widget":       "github.com/nsgo-dev/nsgo/widget",

	// Disambiguated game packages (names shared by more than one package under pkg/).
	"assets":   "github.com/nsgo-dev/nsgo-game/pkg/assets",
	"remote":   "github.com/nsgo-dev/nsgo-game/pkg/assets/remote",
	"manifest": "github.com/nsgo-dev/nsgo-game/pkg/tooling/manifest",
	"spawn":    "github.com/nsgo-dev/nsgo-game/pkg/spawn",

	// Standard library packages commonly referenced without an import block.
	"binary":   "encoding/binary",
	"bufio":    "bufio",
	"bytes":    "bytes",
	"cmp":      "cmp",
	"color":    "image/color",
	"context":  "context",
	"draw":     "image/draw",
	"embed":    "embed",
	"errors":   "errors",
	"filepath": "path/filepath",
	"fmt":      "fmt",
	"fs":       "io/fs",
	"fstest":   "testing/fstest",
	"hex":      "encoding/hex",
	"http":     "net/http",
	"httptest": "net/http/httptest",
	"image":    "image",
	"io":       "io",
	"json":     "encoding/json",
	"log":      "log",
	"maps":     "maps",
	"math":     "math",
	"net":      "net",
	"os":       "os",
	"path":     "path",
	"png":      "image/png",
	"rand":     "math/rand/v2",
	"regexp":   "regexp",
	"runtime":  "runtime",
	"sha256":   "crypto/sha256",
	"slices":   "slices",
	"sort":     "sort",
	"sql":      "database/sql",
	"strconv":  "strconv",
	"strings":  "strings",
	"sync":     "sync",
	"testing":  "testing",
	"time":     "time",
	"url":      "net/url",
	"utf8":     "unicode/utf8",
	"yaml":     "go.yaml.in/yaml/v3",
}

// docGoBlock is one fenced Go block extracted from a Markdown documentation page.
type docGoBlock struct {
	page        string
	index       int // 0-based index among Go blocks on the page
	startLine   int // 1-based line number of the opening fence
	codeLine    int // 1-based line number of the first code line
	code        string
	excerpt     bool
	excerptLine int
}

// extractDocGoBlocks extracts all fenced `go` code blocks from a Markdown document,
// honoring `<!-- go: excerpt -->` markers immediately preceding a Go fence.
// It also returns any dangling `<!-- go: excerpt -->` errors.
func extractDocGoBlocks(page string, content []byte) ([]docGoBlock, []string) {
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	lines := strings.Split(text, "\n")

	var (
		blocks      []docGoBlock
		errs        []string
		inFence     bool
		fenceChar   byte
		fenceLen    int
		fenceIndent string
		inGoBlock   bool
		curBlock    docGoBlock
		curLines    []string
		excerptLine int
	)

	for i, raw := range lines {
		lineNum := i + 1
		if inFence {
			if isClosingFence(raw, fenceChar, fenceLen) {
				if inGoBlock {
					curBlock.code = strings.Join(curLines, "\n")
					blocks = append(blocks, curBlock)
				}
				inFence = false
				inGoBlock = false
				curLines = nil
				continue
			}
			if inGoBlock {
				line := raw
				if fenceIndent != "" && strings.HasPrefix(line, fenceIndent) {
					line = strings.TrimPrefix(line, fenceIndent)
				}
				curLines = append(curLines, line)
			}
			continue
		}

		trimmed := strings.TrimSpace(raw)
		if trimmed == docSampleExcerptMarker {
			if excerptLine > 0 {
				errs = append(errs, fmt.Sprintf("%s:%d: duplicate %s marker without a following Go code block", page, excerptLine, docSampleExcerptMarker))
			}
			excerptLine = lineNum
			continue
		}

		if ch, flen, indent, info, ok := parseOpeningFence(raw); ok {
			inFence = true
			fenceChar = ch
			fenceLen = flen
			fenceIndent = indent
			lang := ""
			if fields := strings.Fields(info); len(fields) > 0 {
				lang = fields[0]
			}
			if lang == "go" {
				inGoBlock = true
				curBlock = docGoBlock{
					page:        page,
					index:       len(blocks),
					startLine:   lineNum,
					codeLine:    lineNum + 1,
					excerpt:     excerptLine > 0,
					excerptLine: excerptLine,
				}
				curLines = nil
				excerptLine = 0
			} else if excerptLine > 0 {
				errs = append(errs, fmt.Sprintf("%s:%d: %s marker precedes a %q block instead of a Go block", page, excerptLine, docSampleExcerptMarker, lang))
				excerptLine = 0
			}
			continue
		}

		if trimmed == "" {
			// Allow blank lines between `<!-- go: excerpt -->` and the opening fence.
			continue
		}
		if excerptLine > 0 {
			errs = append(errs, fmt.Sprintf("%s:%d: %s marker is not immediately followed by a Go code block", page, excerptLine, docSampleExcerptMarker))
			excerptLine = 0
		}
	}
	if excerptLine > 0 {
		errs = append(errs, fmt.Sprintf("%s:%d: %s marker at end of file without a following Go code block", page, excerptLine, docSampleExcerptMarker))
	}
	return blocks, errs
}

func parseOpeningFence(line string) (ch byte, flen int, indent, info string, ok bool) {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return 0, 0, "", "", false
	}
	ch = line[i]
	j := i
	for j < len(line) && line[j] == ch {
		j++
	}
	flen = j - i
	if flen < 3 {
		return 0, 0, "", "", false
	}
	info = strings.TrimSpace(line[j:])
	// Backtick fence info strings cannot contain backticks (CommonMark).
	if ch == '`' && strings.ContainsRune(info, '`') {
		return 0, 0, "", "", false
	}
	return ch, flen, line[:i], info, true
}

func isClosingFence(line string, ch byte, minLen int) bool {
	trimmed := strings.TrimSpace(line)
	if len(trimmed) < minLen {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
}

type blockKind int

const (
	blockUnparseable blockKind = iota
	blockImportsOnly
	blockFullFile
	blockDecls
	blockStmts
	blockExpr
)

type parsedDocBlock struct {
	block      docGoBlock
	kind       blockKind
	imports    map[string]string // local qualifier -> import path
	importList []docImportSpec
	declCode   string // declarations without package/import header
	stmtCode   string // statements (for blockStmts) or `_ = (expr)` (for blockExpr)
	fset       *token.FileSet
	astFile    *ast.File
}

type docImportSpec struct {
	alias string // empty if default
	path  string
}

// parseDocGoBlock parses a single fenced Go block into one of the recognized
// structural forms (complete file, import-only, top-level decls, statements, or
// expression) and collects any explicit import specifications.
func parseDocGoBlock(b docGoBlock) parsedDocBlock {
	res := parsedDocBlock{
		block:   b,
		imports: map[string]string{},
	}
	code := strings.TrimSpace(b.code)
	if code == "" {
		return res
	}

	// 1. Try parsing as a complete Go file (starts with a package clause).
	fset := token.NewFileSet()
	if f, err := parser.ParseFile(fset, b.page, b.code, parser.SkipObjectResolution); err == nil {
		res.kind = blockFullFile
		res.fset = fset
		res.astFile = f
		res.extractImportsAndDecls(b.code, fset, f)
		return res
	}

	// 2. Try parsing as top-level imports and/or declarations.
	wrappedDecls := "package docsample\n" + b.code
	fset = token.NewFileSet()
	if f, err := parser.ParseFile(fset, b.page, wrappedDecls, parser.SkipObjectResolution); err == nil {
		res.fset = fset
		res.astFile = f
		res.extractImportsAndDecls(wrappedDecls, fset, f)
		if hasOnlyImports(f) {
			res.kind = blockImportsOnly
		} else {
			res.kind = blockDecls
		}
		return res
	}

	// 3. Try parsing as a sequence of statements inside a function.
	wrappedStmts := "package docsample\nfunc __doc_stmts() {\n" + b.code + "\n}\n"
	fset = token.NewFileSet()
	if f, err := parser.ParseFile(fset, b.page, wrappedStmts, parser.SkipObjectResolution); err == nil {
		res.kind = blockStmts
		res.fset = fset
		res.astFile = f
		res.stmtCode = b.code
		return res
	}

	// 4. Try parsing as a standalone expression (e.g., a struct literal).
	wrappedExpr := "package docsample\nfunc __doc_expr() {\n_ = (\n" + b.code + "\n)\n}\n"
	fset = token.NewFileSet()
	if f, err := parser.ParseFile(fset, b.page, wrappedExpr, parser.SkipObjectResolution); err == nil {
		res.kind = blockExpr
		res.fset = fset
		res.astFile = f
		res.stmtCode = "_ = (\n" + b.code + "\n)"
		return res
	}

	return res
}

func hasOnlyImports(f *ast.File) bool {
	if len(f.Decls) == 0 {
		return false
	}
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.IMPORT {
			return false
		}
	}
	return true
}

func (p *parsedDocBlock) extractImportsAndDecls(src string, fset *token.FileSet, f *ast.File) {
	for _, imp := range f.Imports {
		importPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		alias := ""
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		p.importList = append(p.importList, docImportSpec{alias: alias, path: importPath})
		if alias != "_" && alias != "." {
			qual := alias
			if qual == "" {
				qual = defaultImportQualifier(importPath)
			}
			p.imports[qual] = importPath
		}
	}

	// Slice non-import top-level declarations verbatim from src so line offsets stay predictable.
	var parts []string
	for _, d := range f.Decls {
		if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.IMPORT {
			continue
		}
		start := fset.Position(d.Pos()).Offset
		end := fset.Position(d.End()).Offset
		if start >= 0 && end <= len(src) && start < end {
			parts = append(parts, src[start:end])
		}
	}
	p.declCode = strings.Join(parts, "\n\n")
}

func defaultImportQualifier(importPath string) string {
	base := path.Base(importPath)
	// Handle v2+ module paths like "math/rand/v2" or "go.yaml.in/yaml/v3".
	if len(base) >= 2 && base[0] == 'v' {
		if _, err := strconv.Atoi(base[1:]); err == nil {
			parent := path.Base(path.Dir(importPath))
			if parent != "." && parent != "/" {
				return parent
			}
		}
	}
	return base
}

// collectBlockIdentifiers collects selector roots `X` (where `X.Sel` has an
// exported selector), locally declared identifier names, and page-local defined
// type names from a parsed block.
func collectBlockIdentifiers(f *ast.File, usedQuals, declared, localTypes map[string]bool) {
	if f == nil {
		return
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && x.Sel != nil && ast.IsExported(x.Sel.Name) {
				usedQuals[id.Name] = true
			}
		case *ast.ValueSpec:
			for _, name := range x.Names {
				if name.Name != "_" {
					declared[name.Name] = true
				}
			}
		case *ast.TypeSpec:
			if x.Name != nil && x.Name.Name != "_" {
				declared[x.Name.Name] = true
				localTypes[x.Name.Name] = true
			}
		case *ast.FuncDecl:
			if x.Recv == nil && x.Name != nil && x.Name.Name != "_" && x.Name.Name != "__doc_stmts" && x.Name.Name != "__doc_expr" {
				declared[x.Name.Name] = true
			}
			if x.Recv != nil {
				for _, field := range x.Recv.List {
					for _, name := range field.Names {
						if name.Name != "_" {
							declared[name.Name] = true
						}
					}
				}
			}
			if x.Type != nil {
				collectFieldNames(x.Type.Params, declared)
				collectFieldNames(x.Type.Results, declared)
			}
		case *ast.FuncLit:
			if x.Type != nil {
				collectFieldNames(x.Type.Params, declared)
				collectFieldNames(x.Type.Results, declared)
			}
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE {
				for _, lhs := range x.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
						declared[id.Name] = true
					}
				}
			}
		case *ast.RangeStmt:
			if x.Tok == token.DEFINE {
				if id, ok := x.Key.(*ast.Ident); ok && id.Name != "_" {
					declared[id.Name] = true
				}
				if id, ok := x.Value.(*ast.Ident); ok && id.Name != "_" {
					declared[id.Name] = true
				}
			}
		case *ast.TypeSwitchStmt:
			if a, ok := x.Assign.(*ast.AssignStmt); ok && a.Tok == token.DEFINE {
				for _, lhs := range a.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
						declared[id.Name] = true
					}
				}
			}
		}
		return true
	})
}

func collectFieldNames(fl *ast.FieldList, declared map[string]bool) {
	if fl == nil {
		return
	}
	for _, f := range fl.List {
		for _, name := range f.Names {
			if name.Name != "_" {
				declared[name.Name] = true
			}
		}
	}
}

// docExportLoader runs `go list -export -json -deps` and caches export data
// paths and loaded *types.Package values across all docs pages.
type docExportLoader struct {
	mu           sync.Mutex
	exports      map[string]string // importPath -> export .a file
	pkgNames     map[string]string // importPath -> package name
	importMaps   map[string]string // raw import path -> resolved import path
	moduleTable  map[string]string // unique qualifier -> importPath
	loadedPaths  map[string]bool
	fset         *token.FileSet
	pkgCache     map[string]*types.Package
	baseImporter types.Importer
}

var (
	sharedDocLoaderOnce sync.Once
	sharedDocLoader     *docExportLoader
	sharedDocLoaderErr  error
)

func getDocExportLoader(t *testing.T) *docExportLoader {
	t.Helper()
	sharedDocLoaderOnce.Do(func() {
		sharedDocLoader, sharedDocLoaderErr = newDocExportLoader()
	})
	if sharedDocLoaderErr != nil {
		t.Fatalf("initialize doc sample loader: %v", sharedDocLoaderErr)
	}
	return sharedDocLoader
}

type goListPkg struct {
	ImportPath string
	Name       string
	Export     string
	ImportMap  map[string]string
	Error      *struct {
		Err string
	}
}

func runGoList(args ...string) ([]byte, error) {
	cmd := exec.Command("go", append([]string{"list"}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return nil, fmt.Errorf("go list %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("go list %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

func newDocExportLoader() (*docExportLoader, error) {
	l := &docExportLoader{
		exports:     map[string]string{},
		pkgNames:    map[string]string{},
		importMaps:  map[string]string{},
		moduleTable: map[string]string{},
		loadedPaths: map[string]bool{},
		fset:        token.NewFileSet(),
		pkgCache:    map[string]*types.Package{},
	}

	// Discover all public packages in this module so the qualifier table stays
	// current as packages are added. Subpackages under pkg/pixelfx/ are skipped
	// from global auto-import because their short names (status, fire, ui, ...)
	// collide with common game variables; pages that use them import them explicitly.
	out, err := runGoList("-json", "./pkg/...")
	if err != nil {
		return nil, fmt.Errorf("list module packages: %w", err)
	}
	counts := map[string]int{}
	candidates := map[string]string{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p goListPkg
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("decode go list output: %w", err)
		}
		if p.Error != nil || p.Name == "main" || strings.Contains(p.ImportPath, "/internal") || strings.Contains(p.ImportPath, "/pkg/pixelfx/") {
			continue
		}
		l.pkgNames[p.ImportPath] = p.Name
		counts[p.Name]++
		candidates[p.Name] = p.ImportPath
	}
	for name, importPath := range candidates {
		if counts[name] == 1 {
			l.moduleTable[name] = importPath
		}
	}
	// Apply explicit table on top (NSGo, stdlib, and disambiguated game packages).
	for qual, importPath := range explicitDocImports {
		l.moduleTable[qual] = importPath
	}

	l.baseImporter = importer.ForCompiler(l.fset, "gc", func(importPath string) (io.ReadCloser, error) {
		l.mu.Lock()
		resolved := importPath
		if mapped, ok := l.importMaps[importPath]; ok {
			resolved = mapped
		}
		exp := l.exports[resolved]
		l.mu.Unlock()
		if exp == "" {
			return nil, fmt.Errorf("no export data for %q", importPath)
		}
		return os.Open(exp)
	})

	return l, nil
}

// ensureExports loads export data for all given import paths in a single
// `go list -export -json -deps` invocation for any paths not yet loaded.
func (l *docExportLoader) ensureExports(paths []string) error {
	l.mu.Lock()
	var missing []string
	for _, p := range paths {
		if p == "" || p == "C" || p == "unsafe" || l.loadedPaths[p] {
			continue
		}
		missing = append(missing, p)
	}
	l.mu.Unlock()

	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	missing = slices.Compact(missing)

	args := append([]string{"-e", "-export", "-json", "-deps"}, missing...)
	out, err := runGoList(args...)
	if err != nil {
		return fmt.Errorf("load export data: %w", err)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	for _, p := range missing {
		l.loadedPaths[p] = true
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p goListPkg
		if err := dec.Decode(&p); err != nil {
			return fmt.Errorf("decode go list -export output: %w", err)
		}
		if p.Error != nil {
			continue
		}
		if p.Export != "" {
			l.exports[p.ImportPath] = p.Export
		}
		if p.Name != "" {
			l.pkgNames[p.ImportPath] = p.Name
		}
		l.loadedPaths[p.ImportPath] = true
		for k, v := range p.ImportMap {
			l.importMaps[k] = v
		}
	}
	return nil
}

func (l *docExportLoader) Import(importPath string) (*types.Package, error) {
	if importPath == "unsafe" {
		return types.Unsafe, nil
	}
	l.mu.Lock()
	if pkg, ok := l.pkgCache[importPath]; ok {
		l.mu.Unlock()
		return pkg, nil
	}
	l.mu.Unlock()

	pkg, err := l.baseImporter.Import(importPath)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	l.pkgCache[importPath] = pkg
	l.mu.Unlock()
	return pkg, nil
}

// assembledLineMap records which original Markdown page line each line of the
// synthetic Go file came from, so errors point back to the exact doc line.
type assembledLineMap struct {
	page       string
	lineToDoc  []int // 1-based synthetic line -> 1-based Markdown line (0 if synthetic)
	blockStart []int // 1-based synthetic line -> opening fence line of the block
	localTypes map[string]bool
}

func (m *assembledLineMap) docLine(synthLine int) (docLine, fenceLine int) {
	if synthLine > 0 && synthLine < len(m.lineToDoc) {
		return m.lineToDoc[synthLine], m.blockStart[synthLine]
	}
	return 0, 0
}

// docSampleError is one filtered API error reported on a documentation page.
type docSampleError struct {
	page      string
	line      int
	fenceLine int
	msg       string
}

func (e docSampleError) String() string {
	if e.line > 0 {
		return fmt.Sprintf("%s:%d: %s", e.page, e.line, e.msg)
	}
	return fmt.Sprintf("%s: %s", e.page, e.msg)
}

// assembleDocPackage assembles the parsed blocks of a documentation page into
// one synthetic Go source file: imports at the top, top-level declarations at
// package scope, and statement blocks nested in sequence inside one function so
// variables carry over across blocks while allowing re-declaration with `:=`.
func assembleDocPackage(page string, blocks []parsedDocBlock, qualifierTable map[string]string) (src string, lmap assembledLineMap, importPaths []string) {
	pageExplicitImports := map[string]string{} // qual -> importPath
	usedQuals := map[string]bool{}
	declared := map[string]bool{}
	localTypes := map[string]bool{}

	for _, pb := range blocks {
		for q, p := range pb.imports {
			if _, exists := pageExplicitImports[q]; !exists {
				pageExplicitImports[q] = p
			}
		}
		collectBlockIdentifiers(pb.astFile, usedQuals, declared, localTypes)
	}

	// Build final import map: explicit imports on the page first (always honored
	// when referenced), then table entries for qualifiers not declared as local
	// identifiers on the page.
	chosen := map[string]string{} // qual -> importPath
	for q := range usedQuals {
		if p, ok := pageExplicitImports[q]; ok {
			chosen[q] = p
			continue
		}
		if declared[q] {
			continue
		}
		if p, ok := qualifierTable[q]; ok {
			chosen[q] = p
		}
	}

	var quals []string
	for q := range chosen {
		quals = append(quals, q)
	}
	slices.Sort(quals)

	var sb strings.Builder
	lmap = assembledLineMap{
		page:       page,
		lineToDoc:  []int{0},
		blockStart: []int{0},
		localTypes: localTypes,
	}
	writeSynthLine := func(s string, docLine, fenceLine int) {
		sb.WriteString(s)
		sb.WriteByte('\n')
		lmap.lineToDoc = append(lmap.lineToDoc, docLine)
		lmap.blockStart = append(lmap.blockStart, fenceLine)
	}

	writeSynthLine("package docsample", 0, 0)
	if len(quals) > 0 {
		writeSynthLine("import (", 0, 0)
		for _, q := range quals {
			imp := chosen[q]
			importPaths = append(importPaths, imp)
			writeSynthLine(fmt.Sprintf("\t%s %q", q, imp), 0, 0)
		}
		writeSynthLine(")", 0, 0)
	}

	// Emit top-level declarations from full-file and decl blocks.
	for _, pb := range blocks {
		if (pb.kind != blockFullFile && pb.kind != blockDecls) || strings.TrimSpace(pb.declCode) == "" {
			continue
		}
		baseLine := pb.block.codeLine
		if idx := strings.Index(pb.block.code, pb.declCode); idx > 0 {
			baseLine += strings.Count(pb.block.code[:idx], "\n")
		}
		for i, line := range strings.Split(pb.declCode, "\n") {
			writeSynthLine(line, baseLine+i, pb.block.startLine)
		}
		writeSynthLine("", 0, 0)
	}

	// Emit statement and expression blocks nested in sequence inside one function
	// so bindings carry over while later blocks can re-declare names with `:=`.
	var stmtBlocks []parsedDocBlock
	for _, pb := range blocks {
		if pb.kind == blockStmts || pb.kind == blockExpr {
			stmtBlocks = append(stmtBlocks, pb)
		}
	}
	if len(stmtBlocks) > 0 {
		writeSynthLine("func __doc_page_stmts() {", 0, 0)
		for i, pb := range stmtBlocks {
			if i > 0 {
				writeSynthLine("{", 0, 0)
			}
			lineOffset := 0
			if pb.kind == blockExpr {
				lineOffset = -1 // account for synthetic `_ = (` line
			}
			for j, line := range strings.Split(pb.stmtCode, "\n") {
				docLine := pb.block.codeLine + j + lineOffset
				if pb.kind == blockExpr && (j == 0 || j == strings.Count(pb.stmtCode, "\n")) {
					docLine = pb.block.codeLine
				}
				writeSynthLine(line, docLine, pb.block.startLine)
			}
		}
		for i := 1; i < len(stmtBlocks); i++ {
			writeSynthLine("}", 0, 0)
		}
		writeSynthLine("}", 0, 0)
	}

	return sb.String(), lmap, importPaths
}

// isRelevantDocAPIError reports whether a go/types error message represents a
// real API error (missing package-qualified identifier, struct field, method of
// a typed value, or call/conversion argument count) rather than noise from an
// incomplete prose snippet (undefined placeholder variable, unused variable,
// wrapper return mismatch, or an omitted helper method on a page-local type).
func isRelevantDocAPIError(msg string, localTypes map[string]bool) bool {
	// 1. Missing package-qualified identifier: "undefined: core.EdgesAll"
	//    (but NOT bare undefined placeholder variables like "undefined: player").
	if rest, ok := strings.CutPrefix(msg, "undefined: "); ok {
		return strings.Contains(rest, ".")
	}
	// Unexported package symbol reference.
	if strings.Contains(msg, "cannot refer to unexported name ") {
		return true
	}

	// 2. Struct field errors.
	if strings.HasPrefix(msg, "unknown field ") && strings.Contains(msg, " in struct literal of type ") {
		return true
	}
	if strings.HasPrefix(msg, "cannot use promoted field ") {
		return true
	}
	if strings.HasPrefix(msg, "too few values in struct literal") || strings.HasPrefix(msg, "too many values in struct literal") {
		return true
	}

	// 3. Missing field or method on a typed value:
	//    "safe.X undefined (type core.Bounds has no field or method X)"
	//    Ignore missing helpers on types declared locally on the page itself
	//    (e.g. a tutorial excerpt showing `type world struct` without every method).
	if _, afterType, ok := strings.Cut(msg, "(type "); ok {
		if typName, _, ok := strings.Cut(afterType, " has no field or method "); ok {
			base := strings.TrimLeft(typName, "*")
			return !localTypes[base]
		}
	}

	// 4. Argument count errors in calls and conversions:
	//    "not enough arguments in call to ...", "too many arguments in call to ...",
	//    "too many arguments in conversion to ..."
	if strings.HasPrefix(msg, "not enough arguments in call to ") ||
		strings.HasPrefix(msg, "too many arguments in call to ") ||
		strings.HasPrefix(msg, "too many arguments in conversion to ") {
		return true
	}

	// 5. Calling a non-function (e.g. calling a struct or constant as a function).
	if strings.HasPrefix(msg, "cannot call non-function ") {
		return true
	}

	return false
}

// typeCheckAssembledDoc parses and type-checks a synthetic Go source file and
// returns all filtered API errors.
func typeCheckAssembledDoc(loader *docExportLoader, src string, lmap assembledLineMap) ([]docSampleError, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, lmap.page, src, 0)
	if err != nil {
		return nil, fmt.Errorf("parse assembled doc %s: %w", lmap.page, err)
	}

	var apiErrs []docSampleError
	conf := types.Config{
		Importer: loader,
		Error: func(err error) {
			var te types.Error
			if !errors.As(err, &te) {
				return
			}
			if !isRelevantDocAPIError(te.Msg, lmap.localTypes) {
				return
			}
			pos := fset.Position(te.Pos)
			docLine, fenceLine := lmap.docLine(pos.Line)
			apiErrs = append(apiErrs, docSampleError{
				page:      lmap.page,
				line:      docLine,
				fenceLine: fenceLine,
				msg:       te.Msg,
			})
		},
	}
	_, _ = conf.Check("docsample", fset, []*ast.File{f}, nil)
	return apiErrs, nil
}

// checkDocPage checks one Markdown page: extracts its Go blocks, checks normal
// blocks together as one package, and verifies every `<!-- go: excerpt -->`
// block actually fails to parse or fails type-checking so markers do not rot.
func checkDocPage(loader *docExportLoader, page string, content []byte) ([]string, error) {
	blocks, markerErrs := extractDocGoBlocks(page, content)
	var failures []string
	failures = append(failures, markerErrs...)

	var normalParsed []parsedDocBlock
	var excerptBlocks []docGoBlock
	for _, b := range blocks {
		if b.excerpt {
			excerptBlocks = append(excerptBlocks, b)
			continue
		}
		pb := parseDocGoBlock(b)
		if pb.kind != blockUnparseable {
			normalParsed = append(normalParsed, pb)
		}
	}

	src, lmap, importPaths := assembleDocPackage(page, normalParsed, loader.moduleTable)
	if err := loader.ensureExports(importPaths); err != nil {
		return nil, err
	}
	if len(normalParsed) > 0 {
		apiErrs, err := typeCheckAssembledDoc(loader, src, lmap)
		if err != nil {
			return nil, err
		}
		for _, e := range apiErrs {
			failures = append(failures, e.String())
		}
	}

	// Verify opted-out excerpt blocks actually fail to parse or fail type-checking
	// so `<!-- go: excerpt -->` markers cannot rot.
	for _, eb := range excerptBlocks {
		pb := parseDocGoBlock(eb)
		if pb.kind == blockUnparseable {
			continue // genuinely unparseable pseudo-code / signature excerpt
		}
		combined := make([]parsedDocBlock, 0, len(normalParsed)+1)
		inserted := false
		for _, np := range normalParsed {
			if !inserted && pb.block.startLine < np.block.startLine {
				combined = append(combined, pb)
				inserted = true
			}
			combined = append(combined, np)
		}
		if !inserted {
			combined = append(combined, pb)
		}
		exSrc, exMap, exImports := assembleDocPackage(page, combined, loader.moduleTable)
		if err := loader.ensureExports(exImports); err != nil {
			return nil, err
		}
		apiErrs, err := typeCheckAssembledDoc(loader, exSrc, exMap)
		if err != nil {
			continue
		}
		hasErrInExcerpt := false
		for _, e := range apiErrs {
			if e.fenceLine == eb.startLine {
				hasErrInExcerpt = true
				break
			}
		}
		if !hasErrInExcerpt {
			failures = append(failures, fmt.Sprintf("%s:%d: %s marks a Go block (line %d) that parses and type-checks cleanly; remove the marker", page, eb.excerptLine, docSampleExcerptMarker, eb.startLine))
		}
	}

	return failures, nil
}

// normalizeGoBlockForParity tokenizes a Go code block without comments or
// layout whitespace so docs/public/zh blocks can be compared against docs/public/en blocks.
// Import path string literals are preserved verbatim; other string literals are
// normalized to a placeholder so Chinese guides may localize UI labels and log
// messages while still catching any API, identifier, field, method, argument,
// or import-path drift.
func normalizeGoBlockForParity(code string) string {
	src := []byte(strings.ReplaceAll(code, "\r\n", "\n"))
	fset := token.NewFileSet()
	file := fset.AddFile("block.go", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, func(token.Position, string) {}, 0)

	var (
		toks          []string
		expectImport  bool
		inImportParen bool
	)
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.SEMICOLON && lit == "\n" {
			continue
		}
		if expectImport {
			if tok == token.LPAREN {
				inImportParen = true
				expectImport = false
			} else if tok == token.STRING {
				toks = append(toks, lit)
				expectImport = false
				continue
			} else if tok != token.IDENT && tok != token.PERIOD {
				expectImport = false
			}
		} else if inImportParen {
			if tok == token.RPAREN {
				inImportParen = false
			} else if tok == token.STRING {
				toks = append(toks, lit)
				continue
			}
		}
		if tok == token.IMPORT {
			expectImport = true
		}
		switch tok {
		case token.STRING:
			toks = append(toks, "<STRING>")
		case token.IDENT, token.INT, token.FLOAT, token.IMAG, token.CHAR, token.ILLEGAL:
			toks = append(toks, lit)
		default:
			toks = append(toks, tok.String())
		}
	}
	return strings.Join(toks, " ")
}

// TestDocGoSamplesTypeCheck extracts the Go code blocks of every docs/public/en page,
// assembles each page into one package, and type-checks it with go/types
// against the current module and NSGo APIs.
func TestDocGoSamplesTypeCheck(t *testing.T) {
	loader := getDocExportLoader(t)

	pages, err := filepath.Glob(filepath.Join("docs", "public", "en", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) == 0 {
		t.Fatal("no documentation pages under docs/public/en")
	}
	slices.Sort(pages)

	// Pre-collect all referenced import paths across every page so `go list
	// -export -json -deps` runs once instead of once per page.
	type pageData struct {
		path    string
		content []byte
	}
	loadedPages := make([]pageData, 0, len(pages))
	var allImports []string
	for _, p := range pages {
		slash := filepath.ToSlash(p)
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		loadedPages = append(loadedPages, pageData{path: slash, content: data})
		blocks, _ := extractDocGoBlocks(slash, data)
		var parsed []parsedDocBlock
		for _, b := range blocks {
			if pb := parseDocGoBlock(b); pb.kind != blockUnparseable {
				parsed = append(parsed, pb)
			}
		}
		_, _, imps := assembleDocPackage(slash, parsed, loader.moduleTable)
		allImports = append(allImports, imps...)
	}
	if err := loader.ensureExports(allImports); err != nil {
		t.Fatal(err)
	}

	for _, pg := range loadedPages {
		failures, err := checkDocPage(loader, pg.path, pg.content)
		if err != nil {
			t.Errorf("%s: %v", pg.path, err)
			continue
		}
		for _, msg := range failures {
			t.Error(msg)
		}
	}
}

// TestDocGoSamplesZhMatchEn checks that every docs/public/zh page has the same Go code
// blocks as its docs/public/en counterpart after stripping Go comments (and normalizing
// non-import UI strings), so a fix to an English sample cannot leave a broken
// translation behind.
func TestDocGoSamplesZhMatchEn(t *testing.T) {
	enPages, err := filepath.Glob(filepath.Join("docs", "public", "en", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(enPages)
	for _, enPath := range enPages {
		name := filepath.Base(enPath)
		zhPath := filepath.Join("docs", "public", "zh", name)

		enData, err := os.ReadFile(enPath)
		if err != nil {
			t.Fatal(err)
		}
		zhData, err := os.ReadFile(zhPath)
		if err != nil {
			t.Errorf("missing Chinese page %s for %s: %v", filepath.ToSlash(zhPath), filepath.ToSlash(enPath), err)
			continue
		}

		enBlocks, enMarkerErrs := extractDocGoBlocks(filepath.ToSlash(enPath), enData)
		zhBlocks, zhMarkerErrs := extractDocGoBlocks(filepath.ToSlash(zhPath), zhData)
		for _, e := range enMarkerErrs {
			t.Error(e)
		}
		for _, e := range zhMarkerErrs {
			t.Error(e)
		}
		if len(enBlocks) != len(zhBlocks) {
			t.Errorf("%s has %d Go blocks, but %s has %d", filepath.ToSlash(zhPath), len(zhBlocks), filepath.ToSlash(enPath), len(enBlocks))
			continue
		}
		for i := range enBlocks {
			if enBlocks[i].excerpt != zhBlocks[i].excerpt {
				t.Errorf("%s:%d: excerpt marker mismatch with %s:%d (zh=%v, en=%v)",
					zhBlocks[i].page, zhBlocks[i].startLine,
					enBlocks[i].page, enBlocks[i].startLine,
					zhBlocks[i].excerpt, enBlocks[i].excerpt)
			}
			enNorm := normalizeGoBlockForParity(enBlocks[i].code)
			zhNorm := normalizeGoBlockForParity(zhBlocks[i].code)
			if enNorm != zhNorm {
				t.Errorf("%s:%d: Go block #%d differs from %s:%d after stripping comments",
					zhBlocks[i].page, zhBlocks[i].startLine, i+1,
					enBlocks[i].page, enBlocks[i].startLine)
			}
		}
	}
}

// TestDocGoSamplesCatchesIssue1562Errors verifies that every broken sample from
// issue #1562 fails the checker with a relevant API error.
func TestDocGoSamplesCatchesIssue1562Errors(t *testing.T) {
	loader := getDocExportLoader(t)

	cases := []struct {
		name    string
		page    string
		md      string
		wantSub string
	}{
		{
			name: "core.EdgesAll undefined",
			page: "docs/public/en/gameui.md",
			md: "```go\n" +
				"menu := &gameui.Panel{Padding: core.EdgesAll(16)}\n" +
				"```\n",
			wantSub: "undefined: core.EdgesAll",
		},
		{
			name: "core.RGB three arguments",
			page: "docs/public/en/lights2d.md",
			md: "```go\n" +
				"torch := lights2d.NewLight(160, 120, 180, core.RGB(255, 196, 120))\n" +
				"```\n",
			wantSub: "too many arguments in call to core.RGB",
		},
		{
			name: "core.RGBA four arguments",
			page: "docs/public/en/particles.md",
			md: "```go\n" +
				"_ = core.RGBA(0xff, 0xd1, 0x66, 0xff)\n" +
				"```\n",
			wantSub: "too many arguments in call to core.RGBA",
		},
		{
			name: "core.Text called as function",
			page: "docs/public/en/gameui.md",
			md: "```go\n" +
				"return core.Text(cx, \"Blacksmith\")\n" +
				"```\n",
			wantSub: "too many arguments in conversion to core.Text",
		},
		{
			name: "core.Bounds unknown fields",
			page: "docs/public/en/input.md",
			md: "```go\n" +
				"b := core.Bounds{X: 0, Y: 100, Width: 70, Height: 80}\n" +
				"```\n",
			wantSub: "unknown field X in struct literal of type core.Bounds",
		},
		{
			name: "core.Bounds missing field X on typed return",
			page: "docs/public/en/screen.md",
			md: "```go\n" +
				"vp := screen.Viewport{Width: 320, Height: 180}\n" +
				"```\n\n" +
				"```go\n" +
				"safe := vp.SafeGameRectForEnv(cx.Env())\n" +
				"scoreX := safe.X + 8\n" +
				"```\n",
			wantSub: "type core.Bounds has no field or method X",
		},
		{
			name: "core.FontBold undefined",
			page: "docs/public/en/text.md",
			md: "```go\n" +
				"f := core.Font{Size: 14, Weight: core.FontBold}\n" +
				"```\n",
			wantSub: "undefined: core.FontBold",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			failures, err := checkDocPage(loader, tc.page, []byte(tc.md))
			if err != nil {
				t.Fatalf("checkDocPage: %v", err)
			}
			joined := strings.Join(failures, "\n")
			if !strings.Contains(joined, tc.wantSub) {
				t.Fatalf("checkDocPage failures = %q, want substring %q", joined, tc.wantSub)
			}
		})
	}
}

// TestDocGoSamplesFiltering verifies that placeholder variables, unused locals,
// wrapper returns, qualifiers shadowed by local variables, and valid excerpts
// pass, while missing API symbols, wrong fields/methods/arities, and rotted
// excerpt markers fail.
func TestDocGoSamplesFiltering(t *testing.T) {
	loader := getDocExportLoader(t)

	t.Run("placeholder variables and wrapper noise pass", func(t *testing.T) {
		md := "```go\n" +
			"x := player.HP + 1\n" +
			"if err := server.Verify(token); err != nil {\n" +
			"\treturn err\n" +
			"}\n" +
			"_ = core.RGB(0x112233)\n" +
			"```\n"
		failures, err := checkDocPage(loader, "docs/public/en/sample.md", []byte(md))
		if err != nil {
			t.Fatalf("checkDocPage: %v", err)
		}
		if len(failures) != 0 {
			t.Fatalf("unexpected failures: %v", failures)
		}
	})

	t.Run("qualifier declared as local variable is skipped from auto-import", func(t *testing.T) {
		md := "```go\n" +
			"audio := customAudio()\n" +
			"audio.PlayCustomSound()\n" +
			"```\n"
		failures, err := checkDocPage(loader, "docs/public/en/sample.md", []byte(md))
		if err != nil {
			t.Fatalf("checkDocPage: %v", err)
		}
		if len(failures) != 0 {
			t.Fatalf("unexpected failures when qualifier is a local variable: %v", failures)
		}
	})

	t.Run("missing core function fails", func(t *testing.T) {
		md := "```go\n" +
			"core.DoesNotExist()\n" +
			"```\n"
		failures, err := checkDocPage(loader, "docs/public/en/sample.md", []byte(md))
		if err != nil {
			t.Fatalf("checkDocPage: %v", err)
		}
		if len(failures) == 0 || !strings.Contains(failures[0], "undefined: core.DoesNotExist") {
			t.Fatalf("failures = %v, want undefined: core.DoesNotExist", failures)
		}
	})

	t.Run("missing method on typed imported value fails", func(t *testing.T) {
		md := "```go\n" +
			"root := gameui.NewRoot(&gameui.Panel{})\n" +
			"root.NoSuchMethod()\n" +
			"```\n"
		failures, err := checkDocPage(loader, "docs/public/en/sample.md", []byte(md))
		if err != nil {
			t.Fatalf("checkDocPage: %v", err)
		}
		if len(failures) == 0 || !strings.Contains(failures[0], "has no field or method NoSuchMethod") {
			t.Fatalf("failures = %v, want has no field or method NoSuchMethod", failures)
		}
	})

	t.Run("omitted helper method on page-local struct passes", func(t *testing.T) {
		md := "```go\n" +
			"type world struct{ x float32 }\n" +
			"func (w *world) step(dt time.Duration) {\n" +
			"\tw.x += float32(dt.Seconds())\n" +
			"\tw.respawn()\n" +
			"}\n" +
			"```\n"
		failures, err := checkDocPage(loader, "docs/public/en/sample.md", []byte(md))
		if err != nil {
			t.Fatalf("checkDocPage: %v", err)
		}
		if len(failures) != 0 {
			t.Fatalf("unexpected failures: %v", failures)
		}
	})

	t.Run("excerpt marker skips genuine pseudo-code", func(t *testing.T) {
		md := "<!-- go: excerpt -->\n" +
			"```go\n" +
			"core.FakeAPI(...)\n" +
			"```\n\n" +
			"<!-- go: excerpt -->\n" +
			"```go\n" +
			"core.IntentionalPseudoCode()\n" +
			"```\n"
		failures, err := checkDocPage(loader, "docs/public/en/sample.md", []byte(md))
		if err != nil {
			t.Fatalf("checkDocPage: %v", err)
		}
		if len(failures) != 0 {
			t.Fatalf("unexpected failures on valid excerpt markers: %v", failures)
		}
	})

	t.Run("excerpt marker on compiling block fails so marker does not rot", func(t *testing.T) {
		md := "<!-- go: excerpt -->\n" +
			"```go\n" +
			"_ = core.RGB(0x112233)\n" +
			"```\n"
		failures, err := checkDocPage(loader, "docs/public/en/sample.md", []byte(md))
		if err != nil {
			t.Fatalf("checkDocPage: %v", err)
		}
		if len(failures) == 0 || !strings.Contains(failures[0], "remove the marker") {
			t.Fatalf("failures = %v, want rotted excerpt marker error", failures)
		}
	})

	t.Run("dangling excerpt marker fails", func(t *testing.T) {
		md := "<!-- go: excerpt -->\n\nSome prose instead of a Go block.\n"
		failures, err := checkDocPage(loader, "docs/public/en/sample.md", []byte(md))
		if err != nil {
			t.Fatalf("checkDocPage: %v", err)
		}
		if len(failures) == 0 || !strings.Contains(failures[0], "not immediately followed by a Go code block") {
			t.Fatalf("failures = %v, want dangling excerpt marker error", failures)
		}
	})
}

// TestDocGoSamplesParityNormalization checks comment stripping, localized UI
// strings, exact import paths, and API drift detection for docs/public/zh parity.
func TestDocGoSamplesParityNormalization(t *testing.T) {
	en := `// Draw the paused label
menu := &gameui.Label{Text: "Paused"}`
	zh := `// 绘制暂停标签
menu := &gameui.Label{Text: "已暂停"}`
	if normalizeGoBlockForParity(en) != normalizeGoBlockForParity(zh) {
		t.Fatalf("expected matching parity tokens for translated comment and UI string:\nen=%q\nzh=%q",
			normalizeGoBlockForParity(en), normalizeGoBlockForParity(zh))
	}

	fixedEn := `p := core.All(16)`
	staleZh := `p := core.EdgesAll(16)`
	if normalizeGoBlockForParity(fixedEn) == normalizeGoBlockForParity(staleZh) {
		t.Fatalf("expected API drift between en and zh to differ")
	}

	impEn := `import "github.com/nsgo-dev/nsgo-game/pkg/gameui"`
	impZh := `import "github.com/nsgo-dev/nsgo-game/pkg/oldgameui"`
	if normalizeGoBlockForParity(impEn) == normalizeGoBlockForParity(impZh) {
		t.Fatalf("expected import path drift between en and zh to differ")
	}
}
