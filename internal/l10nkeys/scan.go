// Package l10nkeys extracts localization message key usages from Go source
// (Localizer.T, Localizer.Plural, Localizer.Format, Catalog.T, Catalog.Plural,
// Catalog.Format), scenes (*.scene.yaml), screens (*.screen.yaml), cutscenes
// (*.cutscene.yaml), and data tables (registered or Go struct-tagged `table:"...,textkey"`),
// and compares them against a project's YAML string tables to report used,
// missing, and unused keys.
package l10nkeys

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"go.yaml.in/yaml/v3"
)

// UsageKind classifies where a localization key reference was found.
type UsageKind string

const (
	KindGo        UsageKind = "go"
	KindScreen    UsageKind = "screen"
	KindCutscene  UsageKind = "cutscene"
	KindScene     UsageKind = "scene"
	KindDataTable UsageKind = "datatable"
)

// Usage is one occurrence of a localization key in Go source or an asset file.
type Usage struct {
	Key    string    `json:"key"`
	File   string    `json:"file"`
	Line   int       `json:"line"`
	Column int       `json:"column,omitempty"`
	Kind   UsageKind `json:"kind"`
	Plural bool      `json:"plural,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

// Location returns "file:line" when Line > 0 or "file" otherwise.
func (u Usage) Location() string {
	if u.Line > 0 {
		return u.File + ":" + strconv.Itoa(u.Line)
	}
	return u.File
}

// TableFile describes one discovered YAML l10n string table.
type TableFile struct {
	Path   string
	Locale string
	Table  *l10n.StringTable
	Data   []byte
}

// UsedKey groups all references to one localization key.
type UsedKey struct {
	Key    string  `json:"key"`
	Usages []Usage `json:"usages"`
}

// UnusedKey describes a key defined in string tables that no scanned file uses.
type UnusedKey struct {
	Key   string   `json:"key"`
	Files []string `json:"files"`
}

// Report is the result of Scan.
type Report struct {
	Tables  []TableFile
	Locales []string
	Usages  []Usage
	Used    []UsedKey
	Missing []Usage
	Unused  []UnusedKey
}

// Options configures Scan.
type Options struct {
	// DataTables, when non-nil, binds YAML file patterns to Go row types for
	// extracting `textkey` columns from data tables. When nil, Scan falls back
	// to Go AST discovery of struct fields tagged `table:"...,textkey"`.
	DataTables *datatable.Registry
	// TableDir, when non-empty, restricts string table discovery to this
	// slash-separated fs.FS-relative directory while still scanning the entire
	// project for code and asset key usages.
	TableDir string
	// IncludeTests controls whether *_test.go files are scanned (default false).
	IncludeTests bool
}

// Scan walks fsys, loads every YAML localization string table, extracts key
// usages from Go source, scenes, screens, cutscenes, and data tables, and
// computes used, missing, and unused keys.
func Scan(fsys fs.FS, opts Options) (*Report, error) {
	var (
		goFiles       []string
		screenFiles   []string
		cutsceneFiles []string
		sceneFiles    []string
		otherYAMLs    []string
	)
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if p == "." {
				return walkErr
			}
			return nil
		}
		if d.IsDir() {
			if p != "." && project.SkipDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		name := strings.ToLower(d.Name())
		switch {
		case strings.HasSuffix(name, ".go"):
			if !opts.IncludeTests && strings.HasSuffix(name, "_test.go") {
				return nil
			}
			goFiles = append(goFiles, p)
		case strings.HasSuffix(name, ".screen.yaml"), strings.HasSuffix(name, ".screen.yml"):
			screenFiles = append(screenFiles, p)
		case strings.HasSuffix(name, ".cutscene.yaml"), strings.HasSuffix(name, ".cutscene.yml"):
			cutsceneFiles = append(cutsceneFiles, p)
		case strings.HasSuffix(name, ".scene.yaml"), strings.HasSuffix(name, ".scene.yml"):
			sceneFiles = append(sceneFiles, p)
		case strings.HasSuffix(name, ".yaml"), strings.HasSuffix(name, ".yml"):
			if d.Name() != project.FileName && d.Name() != project.NSGoFileName {
				otherYAMLs = append(otherYAMLs, p)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("l10nkeys: %w", err)
	}

	var (
		rep        Report
		definedMap = make(map[string][]string) // key -> table file paths
		localeSet  = make(map[string]bool)
		refEdges   = make(map[string][]string) // key -> referenced {@other.key}
		dataYAMLs  []string
	)

	tableDir := ""
	if opts.TableDir != "" {
		clean := path.Clean(opts.TableDir)
		if !fs.ValidPath(clean) {
			return nil, fmt.Errorf("l10nkeys: invalid TableDir %q", opts.TableDir)
		}
		if clean != "." {
			tableDir = clean
		}
	}

	// 1. Discover YAML l10n string tables; remaining YAML files may be data tables.
	for _, p := range otherYAMLs {
		data, readErr := fs.ReadFile(fsys, p)
		if readErr != nil {
			continue
		}
		if looksLikeStringTable(data) {
			if tableDir != "" && p != tableDir && !strings.HasPrefix(p, tableDir+"/") {
				continue
			}
			tbl, parseErr := l10n.ParseYAML(data)
			if parseErr != nil {
				continue
			}
			rep.Tables = append(rep.Tables, TableFile{
				Path:   p,
				Locale: tbl.Locale,
				Table:  tbl,
				Data:   data,
			})
			localeSet[tbl.Locale] = true
			for k, v := range tbl.Strings {
				definedMap[k] = append(definedMap[k], p)
				if refs := extractTemplateRefs(v); len(refs) > 0 {
					refEdges[k] = append(refEdges[k], refs...)
				}
			}
			for k, forms := range tbl.Plurals {
				definedMap[k] = append(definedMap[k], p)
				forms.EachForm(func(_ l10n.PluralCategory, tmpl string) {
					if refs := extractTemplateRefs(tmpl); len(refs) > 0 {
						refEdges[k] = append(refEdges[k], refs...)
					}
				})
			}
			continue
		}
		dataYAMLs = append(dataYAMLs, p)
	}

	// 2. Scan Go source for T/Plural/Format calls AND AST-declared datatable textkey structs.
	goUsages, astTables, err := scanGoFilesDetailed(fsys, goFiles)
	if err != nil {
		return nil, err
	}
	rep.Usages = append(rep.Usages, goUsages...)

	// 3. Scan screens, cutscenes, scenes.
	for _, p := range screenFiles {
		if data, readErr := fs.ReadFile(fsys, p); readErr == nil {
			rep.Usages = append(rep.Usages, scanScreenFile(p, data)...)
		}
	}
	for _, p := range cutsceneFiles {
		if data, readErr := fs.ReadFile(fsys, p); readErr == nil {
			rep.Usages = append(rep.Usages, scanCutsceneFile(p, data)...)
		}
	}
	for _, p := range sceneFiles {
		if data, readErr := fs.ReadFile(fsys, p); readErr == nil {
			rep.Usages = append(rep.Usages, ScanSceneFile(p, data)...)
		}
	}

	// 4. Scan data tables (registered Registry when supplied, else AST-discovered textkey columns).
	for _, p := range dataYAMLs {
		data, readErr := fs.ReadFile(fsys, p)
		if readErr != nil {
			continue
		}
		if opts.DataTables != nil {
			if rt := opts.DataTables.Match(p); rt != nil {
				cols := rt.TextKeyColumns()
				if len(cols) > 0 {
					colSet := make(map[string]bool, len(cols))
					for _, c := range cols {
						colSet[strings.ToLower(c.Name)] = true
					}
					rep.Usages = append(rep.Usages, scanDataTableYAML(p, data, colSet)...)
				}
			}
			continue
		}
		if len(astTables.structs) > 0 {
			if colSet := astTables.matchColumns(p, data); len(colSet) > 0 {
				rep.Usages = append(rep.Usages, scanDataTableYAML(p, data, colSet)...)
			}
		}
	}

	// Sort tables, locales, usages deterministically.
	slices.SortFunc(rep.Tables, func(a, b TableFile) int {
		return cmp.Compare(a.Path, b.Path)
	})
	for loc := range localeSet {
		rep.Locales = append(rep.Locales, loc)
	}
	slices.Sort(rep.Locales)

	slices.SortFunc(rep.Usages, compareUsage)
	rep.Usages = slices.Compact(rep.Usages)

	// Group used keys, identify missing usages, and compute transitive {@key} reachability.
	usedByKey := make(map[string][]Usage)
	for _, u := range rep.Usages {
		usedByKey[u.Key] = append(usedByKey[u.Key], u)
		if _, defined := definedMap[u.Key]; !defined {
			rep.Missing = append(rep.Missing, u)
		}
	}
	usedKeys := make([]string, 0, len(usedByKey))
	for k := range usedByKey {
		usedKeys = append(usedKeys, k)
	}
	slices.Sort(usedKeys)
	for _, k := range usedKeys {
		rep.Used = append(rep.Used, UsedKey{Key: k, Usages: usedByKey[k]})
	}

	// Mark every key reachable via {@key} references from any used key as used too.
	reachable := make(map[string]bool, len(usedByKey))
	queue := make([]string, 0, len(usedKeys))
	for _, k := range usedKeys {
		reachable[k] = true
		queue = append(queue, k)
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, target := range refEdges[cur] {
			if !reachable[target] {
				reachable[target] = true
				queue = append(queue, target)
			}
		}
	}

	for k, files := range definedMap {
		if reachable[k] {
			continue
		}
		sortedFiles := slices.Clone(files)
		slices.Sort(sortedFiles)
		sortedFiles = slices.Compact(sortedFiles)
		rep.Unused = append(rep.Unused, UnusedKey{Key: k, Files: sortedFiles})
	}
	slices.SortFunc(rep.Unused, func(a, b UnusedKey) int {
		return cmp.Compare(a.Key, b.Key)
	})

	return &rep, nil
}

// ScanGoFiles parses the given Go files in fsys and returns all extracted
// localization key usages sorted by file, line, column, and key.
func ScanGoFiles(fsys fs.FS, files []string) ([]Usage, error) {
	usages, _, err := scanGoFilesDetailed(fsys, files)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(usages, compareUsage)
	return slices.Compact(usages), nil
}

func compareUsage(a, b Usage) int {
	return cmp.Or(
		cmp.Compare(a.File, b.File),
		cmp.Compare(a.Line, b.Line),
		cmp.Compare(a.Column, b.Column),
		cmp.Compare(a.Key, b.Key),
		cmp.Compare(a.Kind, b.Kind),
		cmp.Compare(a.Detail, b.Detail),
	)
}

// looksLikeStringTable reports whether data is a YAML mapping with version,
// locale, and only StringTable top-level keys.
func looksLikeStringTable(data []byte) bool {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return false
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return false
	}
	hasVersion, hasLocale := false, false
	for i := 0; i+1 < len(doc.Content); i += 2 {
		k, v := doc.Content[i].Value, doc.Content[i+1]
		switch k {
		case "version":
			if v.Kind != yaml.ScalarNode {
				return false
			}
			hasVersion = true
		case "locale":
			if v.Kind != yaml.ScalarNode || v.Value == "" {
				return false
			}
			hasLocale = true
		case "strings", "plurals":
		default:
			return false
		}
	}
	return hasVersion && hasLocale
}

// extractTemplateRefs scans a message template for {@other.key} references.
// Doubled braces ("{{" / "}}") are treated as escaped literal braces only at
// top level (matching pkg/l10n/message.go), so {@key} references at the start
// of nested inline select or plural branches (such as "{g, select, other {{@k}}}")
// are extracted accurately.
func extractTemplateRefs(tmpl string) []string {
	if !strings.Contains(tmpl, "{@") {
		return nil
	}
	var refs []string
	depth := 0
	for i := 0; i < len(tmpl); {
		switch tmpl[i] {
		case '{':
			if depth == 0 && i+1 < len(tmpl) && tmpl[i+1] == '{' {
				i += 2
				continue
			}
			if i+1 < len(tmpl) && tmpl[i+1] == '@' {
				end := strings.IndexByte(tmpl[i+2:], '}')
				if end > 0 {
					key := strings.TrimSpace(tmpl[i+2 : i+2+end])
					if key != "" && !strings.ContainsAny(key, "{}\n\r") {
						refs = append(refs, key)
					}
					i = i + 2 + end + 1
					continue
				}
			}
			depth++
			i++
		case '}':
			if depth == 0 && i+1 < len(tmpl) && tmpl[i+1] == '}' {
				i += 2
				continue
			}
			if depth > 0 {
				depth--
			}
			i++
		default:
			i++
		}
	}
	return refs
}

// --- Go AST scanning ---

const l10nImportPath = "github.com/nsgo-dev/nsgo-game/pkg/l10n"

type astReceiverKind uint8

const (
	recvUnknown astReceiverKind = iota
	recvLocalizer
	recvCatalog
	recvOther
)

type astTableStruct struct {
	name        string
	allCols     map[string]bool // lowercased column names
	textKeyCols map[string]bool // lowercased textkey column names
}

type astTableBinding struct {
	pattern    string
	structName string
}

type astDataTables struct {
	structs  map[string]*astTableStruct
	bindings []astTableBinding
}

func (a *astDataTables) matchColumns(file string, data []byte) map[string]bool {
	if len(a.structs) == 0 {
		return nil
	}
	// First check explicit Register[T](..., pattern) bindings discovered in Go AST.
	for _, b := range a.bindings {
		if st := a.structs[b.structName]; st != nil && matchTablePattern(b.pattern, file) {
			return st.textKeyCols
		}
	}
	// Fallback: check whether data is a canonical version: 1 + rows: YAML data table
	// whose row columns are a subset of a single textkey-bearing struct's columns.
	cols := sniffDataTableRowColumns(data)
	if len(cols) == 0 {
		return nil
	}
	var matched map[string]bool
	for _, st := range a.structs {
		if len(st.textKeyCols) == 0 {
			continue
		}
		fits := true
		hasTextKeyCol := false
		for col := range cols {
			if !st.allCols[col] {
				fits = false
				break
			}
			if st.textKeyCols[col] {
				hasTextKeyCol = true
			}
		}
		if fits && hasTextKeyCol {
			if matched == nil {
				matched = make(map[string]bool)
			}
			for col := range st.textKeyCols {
				matched[col] = true
			}
		}
	}
	return matched
}

func matchTablePattern(pattern, file string) bool {
	pattern = path.Clean(strings.TrimPrefix(pattern, "./"))
	file = path.Clean(strings.TrimPrefix(file, "./"))
	if pattern == file {
		return true
	}
	if ok, _ := path.Match(pattern, file); ok {
		return true
	}
	if !strings.Contains(pattern, "/") {
		if ok, _ := path.Match(pattern, path.Base(file)); ok {
			return true
		}
	}
	return false
}

type pkgReceiverHints struct {
	fields   map[string]astReceiverKind // struct field name -> Localizer/Catalog (or recvOther if ambiguous)
	pkgVars  map[string]astReceiverKind // package-level var name -> Localizer/Catalog/Other
	funcRets map[string]astReceiverKind // package func/method name -> Localizer/Catalog
}

func scanGoFilesDetailed(fsys fs.FS, files []string) ([]Usage, astDataTables, error) {
	tables := astDataTables{
		structs: make(map[string]*astTableStruct),
	}
	if len(files) == 0 {
		return nil, tables, nil
	}

	// Group files by directory (Go package) so receiver type hints declared in
	// one file (e.g. struct fields or package vars) inform call sites in sibling files.
	byDir := make(map[string][]string)
	for _, f := range files {
		dir := path.Dir(f)
		byDir[dir] = append(byDir[dir], f)
	}
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)

	var usages []Usage
	for _, dir := range dirs {
		pkgFiles := byDir[dir]
		slices.Sort(pkgFiles)

		fset := token.NewFileSet()
		type parsedGo struct {
			path         string
			file         *ast.File
			l10nAlias    string
			importedPkgs map[string]bool
		}
		parsed := make([]parsedGo, 0, len(pkgFiles))
		hints := pkgReceiverHints{
			fields:   make(map[string]astReceiverKind),
			pkgVars:  make(map[string]astReceiverKind),
			funcRets: make(map[string]astReceiverKind),
		}

		for _, fp := range pkgFiles {
			src, err := fs.ReadFile(fsys, fp)
			if err != nil {
				continue
			}
			af, err := parser.ParseFile(fset, fp, src, 0)
			if err != nil {
				continue
			}
			alias := findImportAlias(af, l10nImportPath)
			impPkgs := collectOtherImportNames(af, l10nImportPath)
			parsed = append(parsed, parsedGo{path: fp, file: af, l10nAlias: alias, importedPkgs: impPkgs})
			collectPackageReceiverHints(af, alias, &hints)
			collectDataTableStructs(af, &tables)
		}

		for _, pg := range parsed {
			usages = append(usages, extractGoFileUsages(fset, pg.path, pg.file, pg.l10nAlias, pg.importedPkgs, &hints)...)
		}
	}

	return usages, tables, nil
}

func findImportAlias(f *ast.File, target string) string {
	for _, imp := range f.Imports {
		val, err := strconv.Unquote(imp.Path.Value)
		if err != nil || val != target {
			continue
		}
		if imp.Name != nil {
			if imp.Name.Name == "_" || imp.Name.Name == "." {
				return ""
			}
			return imp.Name.Name
		}
		return path.Base(target)
	}
	return ""
}

func collectOtherImportNames(f *ast.File, excludePath string) map[string]bool {
	out := make(map[string]bool, len(f.Imports))
	for _, imp := range f.Imports {
		val, err := strconv.Unquote(imp.Path.Value)
		if err != nil || val == excludePath {
			continue
		}
		if imp.Name != nil {
			if imp.Name.Name == "_" || imp.Name.Name == "." {
				continue
			}
			out[imp.Name.Name] = true
			continue
		}
		out[path.Base(val)] = true
	}
	return out
}

func classifyL10nType(expr ast.Expr, l10nAlias string) astReceiverKind {
	if expr == nil {
		return recvUnknown
	}
	for {
		if star, ok := expr.(*ast.StarExpr); ok {
			expr = star.X
			continue
		}
		break
	}
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return recvOther
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok {
		return recvOther
	}
	wantPkg := l10nAlias
	if wantPkg == "" {
		wantPkg = "l10n"
	}
	if ident.Name != wantPkg {
		return recvOther
	}
	switch sel.Sel.Name {
	case "Localizer":
		return recvLocalizer
	case "Catalog":
		return recvCatalog
	}
	return recvOther
}

func classifyL10nConstructorCall(expr ast.Expr, l10nAlias string) astReceiverKind {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return recvUnknown
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return recvUnknown
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok {
		return recvUnknown
	}
	wantPkg := l10nAlias
	if wantPkg == "" {
		wantPkg = "l10n"
	}
	if ident.Name != wantPkg {
		return recvUnknown
	}
	switch sel.Sel.Name {
	case "NewLocalizer":
		return recvLocalizer
	case "NewCatalog":
		return recvCatalog
	}
	return recvUnknown
}

func mergeHint(m map[string]astReceiverKind, name string, kind astReceiverKind) {
	if name == "" || name == "_" {
		return
	}
	prev, exists := m[name]
	if !exists {
		m[name] = kind
		return
	}
	if prev != kind {
		m[name] = recvOther
	}
}

func collectPackageReceiverHints(f *ast.File, l10nAlias string, hints *pkgReceiverHints) {
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					st, ok := s.Type.(*ast.StructType)
					if !ok || st.Fields == nil {
						continue
					}
					for _, field := range st.Fields.List {
						k := classifyL10nType(field.Type, l10nAlias)
						for _, name := range field.Names {
							mergeHint(hints.fields, name.Name, k)
						}
					}
				case *ast.ValueSpec:
					if d.Tok != token.VAR {
						continue
					}
					if s.Type != nil {
						k := classifyL10nType(s.Type, l10nAlias)
						for _, name := range s.Names {
							mergeHint(hints.pkgVars, name.Name, k)
						}
						continue
					}
					for i, name := range s.Names {
						k := recvOther
						if i < len(s.Values) {
							if ck := classifyL10nConstructorCall(s.Values[i], l10nAlias); ck != recvUnknown {
								k = ck
							}
						}
						mergeHint(hints.pkgVars, name.Name, k)
					}
				}
			}
		case *ast.FuncDecl:
			if d.Type == nil || d.Type.Results == nil || len(d.Type.Results.List) != 1 {
				continue
			}
			k := classifyL10nType(d.Type.Results.List[0].Type, l10nAlias)
			if k == recvLocalizer || k == recvCatalog {
				mergeHint(hints.funcRets, d.Name.Name, k)
			}
		}
	}
}

func collectDataTableStructs(f *ast.File, out *astDataTables) {
	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.TypeSpec:
			st, ok := node.Type.(*ast.StructType)
			if !ok || st.Fields == nil {
				return true
			}
			allCols := make(map[string]bool)
			tkCols := make(map[string]bool)
			for _, field := range st.Fields.List {
				if len(field.Names) == 0 {
					continue
				}
				var tag reflect.StructTag
				if field.Tag != nil {
					if unq, err := strconv.Unquote(field.Tag.Value); err == nil {
						tag = reflect.StructTag(unq)
					}
				}
				colName, isTK, ignored := parseStructFieldTableTag(field.Names[0].Name, tag)
				if ignored || colName == "" {
					continue
				}
				lower := strings.ToLower(colName)
				allCols[lower] = true
				if isTK {
					tkCols[lower] = true
				}
			}
			if len(tkCols) > 0 {
				out.structs[node.Name.Name] = &astTableStruct{
					name:        node.Name.Name,
					allCols:     allCols,
					textKeyCols: tkCols,
				}
			}
		case *ast.CallExpr:
			// Match datatable.Register[RowType](reg, "pattern") or RegisterNamed[RowType](reg, "name", "pattern").
			var typeArg ast.Expr
			var method string
			switch fun := node.Fun.(type) {
			case *ast.IndexExpr:
				typeArg = fun.Index
				if sel, ok := fun.X.(*ast.SelectorExpr); ok {
					method = sel.Sel.Name
				}
			}
			if typeArg == nil {
				return true
			}
			typeName := ""
			switch t := typeArg.(type) {
			case *ast.Ident:
				typeName = t.Name
			case *ast.SelectorExpr:
				typeName = t.Sel.Name
			}
			if typeName == "" {
				return true
			}
			var patArgIdx int
			switch method {
			case "RegisterRowType", "Register":
				patArgIdx = 1
			case "RegisterNamedRowType", "RegisterNamed":
				patArgIdx = 2
			default:
				return true
			}
			if len(node.Args) > patArgIdx {
				if pat, ok := stringLiteral(node.Args[patArgIdx]); ok && pat != "" {
					out.bindings = append(out.bindings, astTableBinding{
						pattern:    pat,
						structName: typeName,
					})
				}
			}
		}
		return true
	})
}

func parseStructFieldTableTag(fieldName string, tag reflect.StructTag) (colName string, textKey bool, ignored bool) {
	if raw, ok := tag.Lookup("table"); ok {
		name, opts, hasOpts := strings.Cut(raw, ",")
		if name == "-" {
			return "", false, true
		}
		if hasOpts {
			for opt := range strings.SplitSeq(opts, ",") {
				if strings.TrimSpace(opt) == "textkey" {
					textKey = true
				}
			}
		}
		if strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name), textKey, false
		}
	}
	if raw, ok := tag.Lookup("json"); ok {
		name, _, _ := strings.Cut(raw, ",")
		if name == "-" {
			return "", false, true
		}
		if strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name), textKey, false
		}
	}
	return fieldName, textKey, false
}

type goFileScanner struct {
	fset         *token.FileSet
	filePath     string
	l10nAlias    string
	importedPkgs map[string]bool
	hints        *pkgReceiverHints
	scopes       []map[string]astReceiverKind
	usages       []Usage
}

func (s *goFileScanner) pushScope() {
	s.scopes = append(s.scopes, make(map[string]astReceiverKind))
}

func (s *goFileScanner) popScope() {
	s.scopes = s.scopes[:len(s.scopes)-1]
}

func (s *goFileScanner) bind(name string, kind astReceiverKind) {
	if name == "" || name == "_" || len(s.scopes) == 0 {
		return
	}
	s.scopes[len(s.scopes)-1][name] = kind
}

func (s *goFileScanner) bindFieldList(fl *ast.FieldList) {
	if fl == nil {
		return
	}
	for _, field := range fl.List {
		k := classifyL10nType(field.Type, s.l10nAlias)
		for _, name := range field.Names {
			s.bind(name.Name, k)
		}
	}
}

func (s *goFileScanner) lookupIdent(name string) astReceiverKind {
	for i := len(s.scopes) - 1; i >= 0; i-- {
		if k, ok := s.scopes[i][name]; ok {
			return k
		}
	}
	if k, ok := s.hints.pkgVars[name]; ok {
		return k
	}
	if s.importedPkgs[name] {
		return recvOther
	}
	return recvUnknown
}

func (s *goFileScanner) receiverKind(expr ast.Expr) astReceiverKind {
	for {
		if p, ok := expr.(*ast.ParenExpr); ok {
			expr = p.X
			continue
		}
		break
	}
	switch x := expr.(type) {
	case *ast.Ident:
		return s.lookupIdent(x.Name)
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok && s.importedPkgs[id.Name] {
			return recvOther
		}
		if k, ok := s.hints.fields[x.Sel.Name]; ok && (k == recvLocalizer || k == recvCatalog) {
			return k
		}
		return recvUnknown
	case *ast.CallExpr:
		if ck := classifyL10nConstructorCall(x, s.l10nAlias); ck != recvUnknown {
			return ck
		}
		switch fn := x.Fun.(type) {
		case *ast.SelectorExpr:
			if fn.Sel.Name == "Catalog" && s.receiverKind(fn.X) == recvLocalizer {
				return recvCatalog
			}
			if k, ok := s.hints.funcRets[fn.Sel.Name]; ok && (k == recvLocalizer || k == recvCatalog) {
				return k
			}
		case *ast.Ident:
			if k, ok := s.hints.funcRets[fn.Name]; ok && (k == recvLocalizer || k == recvCatalog) {
				return k
			}
		}
		return recvUnknown
	}
	return recvUnknown
}

func (s *goFileScanner) isImportedPkgIdent(expr ast.Expr) bool {
	id, ok := expr.(*ast.Ident)
	if !ok {
		return false
	}
	for i := len(s.scopes) - 1; i >= 0; i-- {
		if _, shadowed := s.scopes[i][id.Name]; shadowed {
			return false
		}
	}
	return s.importedPkgs[id.Name]
}

func (s *goFileScanner) hasL10nParamArg(args []ast.Expr) bool {
	wantPkg := s.l10nAlias
	if wantPkg == "" {
		wantPkg = "l10n"
	}
	for _, arg := range args {
		call, ok := arg.(*ast.CallExpr)
		if !ok {
			continue
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Param" {
			continue
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			continue
		}
		if id.Name == wantPkg {
			return true
		}
	}
	return false
}

func (s *goFileScanner) walkDecl(decl ast.Decl) {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		s.pushScope()
		s.bindFieldList(d.Recv)
		if d.Type != nil {
			s.bindFieldList(d.Type.Params)
			s.bindFieldList(d.Type.Results)
		}
		if d.Body != nil {
			s.walkStmtList(d.Body.List)
		}
		s.popScope()
	case *ast.GenDecl:
		for _, spec := range d.Specs {
			if vs, ok := spec.(*ast.ValueSpec); ok {
				for _, val := range vs.Values {
					s.walkExpr(val)
				}
			}
		}
	}
}

func (s *goFileScanner) walkStmtList(list []ast.Stmt) {
	for _, st := range list {
		s.walkStmt(st)
	}
}

func (s *goFileScanner) walkStmt(stmt ast.Stmt) {
	if stmt == nil {
		return
	}
	switch st := stmt.(type) {
	case *ast.BlockStmt:
		s.pushScope()
		s.walkStmtList(st.List)
		s.popScope()
	case *ast.DeclStmt:
		if gd, ok := st.Decl.(*ast.GenDecl); ok && gd.Tok == token.VAR {
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, val := range vs.Values {
					s.walkExpr(val)
				}
				if vs.Type != nil {
					k := classifyL10nType(vs.Type, s.l10nAlias)
					for _, name := range vs.Names {
						s.bind(name.Name, k)
					}
					continue
				}
				for i, name := range vs.Names {
					k := recvOther
					if i < len(vs.Values) {
						if rk := s.receiverKind(vs.Values[i]); rk == recvLocalizer || rk == recvCatalog {
							k = rk
						}
					}
					s.bind(name.Name, k)
				}
			}
		}
	case *ast.AssignStmt:
		for _, rhs := range st.Rhs {
			s.walkExpr(rhs)
		}
		for _, lhs := range st.Lhs {
			if _, isIdent := lhs.(*ast.Ident); !isIdent {
				s.walkExpr(lhs)
			}
		}
		for i, lhs := range st.Lhs {
			id, ok := lhs.(*ast.Ident)
			if !ok {
				continue
			}
			var rk astReceiverKind
			if i < len(st.Rhs) {
				rk = s.receiverKind(st.Rhs[i])
			}
			if st.Tok == token.DEFINE {
				if rk != recvLocalizer && rk != recvCatalog {
					rk = recvOther
				}
				s.bind(id.Name, rk)
			} else if rk == recvLocalizer || rk == recvCatalog {
				s.bind(id.Name, rk)
			}
		}
	case *ast.ExprStmt:
		s.walkExpr(st.X)
	case *ast.ReturnStmt:
		for _, r := range st.Results {
			s.walkExpr(r)
		}
	case *ast.DeferStmt:
		s.walkExpr(st.Call)
	case *ast.GoStmt:
		s.walkExpr(st.Call)
	case *ast.SendStmt:
		s.walkExpr(st.Chan)
		s.walkExpr(st.Value)
	case *ast.IncDecStmt:
		s.walkExpr(st.X)
	case *ast.LabeledStmt:
		s.walkStmt(st.Stmt)
	case *ast.IfStmt:
		s.pushScope()
		s.walkStmt(st.Init)
		s.walkExpr(st.Cond)
		if st.Body != nil {
			s.walkStmt(st.Body)
		}
		if st.Else != nil {
			s.walkStmt(st.Else)
		}
		s.popScope()
	case *ast.ForStmt:
		s.pushScope()
		s.walkStmt(st.Init)
		s.walkExpr(st.Cond)
		s.walkStmt(st.Post)
		if st.Body != nil {
			s.walkStmt(st.Body)
		}
		s.popScope()
	case *ast.RangeStmt:
		s.pushScope()
		s.walkExpr(st.X)
		if st.Tok == token.DEFINE {
			if id, ok := st.Key.(*ast.Ident); ok {
				s.bind(id.Name, recvOther)
			}
			if id, ok := st.Value.(*ast.Ident); ok {
				s.bind(id.Name, recvOther)
			}
		}
		if st.Body != nil {
			s.walkStmt(st.Body)
		}
		s.popScope()
	case *ast.SwitchStmt:
		s.pushScope()
		s.walkStmt(st.Init)
		s.walkExpr(st.Tag)
		if st.Body != nil {
			s.walkStmtList(st.Body.List)
		}
		s.popScope()
	case *ast.TypeSwitchStmt:
		s.pushScope()
		s.walkStmt(st.Init)
		s.walkStmt(st.Assign)
		if st.Body != nil {
			s.walkStmtList(st.Body.List)
		}
		s.popScope()
	case *ast.SelectStmt:
		if st.Body != nil {
			s.walkStmtList(st.Body.List)
		}
	case *ast.CaseClause:
		for _, e := range st.List {
			s.walkExpr(e)
		}
		s.pushScope()
		s.walkStmtList(st.Body)
		s.popScope()
	case *ast.CommClause:
		s.pushScope()
		s.walkStmt(st.Comm)
		s.walkStmtList(st.Body)
		s.popScope()
	}
}

func (s *goFileScanner) walkExpr(expr ast.Expr) {
	if expr == nil {
		return
	}
	switch e := expr.(type) {
	case *ast.FuncLit:
		s.pushScope()
		if e.Type != nil {
			s.bindFieldList(e.Type.Params)
			s.bindFieldList(e.Type.Results)
		}
		if e.Body != nil {
			s.walkStmtList(e.Body.List)
		}
		s.popScope()
	case *ast.CallExpr:
		s.inspectCall(e)
		s.walkExpr(e.Fun)
		for _, arg := range e.Args {
			s.walkExpr(arg)
		}
	case *ast.SelectorExpr:
		s.walkExpr(e.X)
	case *ast.IndexExpr:
		s.walkExpr(e.X)
		s.walkExpr(e.Index)
	case *ast.IndexListExpr:
		s.walkExpr(e.X)
		for _, idx := range e.Indices {
			s.walkExpr(idx)
		}
	case *ast.SliceExpr:
		s.walkExpr(e.X)
		s.walkExpr(e.Low)
		s.walkExpr(e.High)
		s.walkExpr(e.Max)
	case *ast.TypeAssertExpr:
		s.walkExpr(e.X)
	case *ast.CompositeLit:
		for _, elt := range e.Elts {
			s.walkExpr(elt)
		}
	case *ast.KeyValueExpr:
		s.walkExpr(e.Key)
		s.walkExpr(e.Value)
	case *ast.ParenExpr:
		s.walkExpr(e.X)
	case *ast.StarExpr:
		s.walkExpr(e.X)
	case *ast.UnaryExpr:
		s.walkExpr(e.X)
	case *ast.BinaryExpr:
		s.walkExpr(e.X)
		s.walkExpr(e.Y)
	}
}

func (s *goFileScanner) inspectCall(call *ast.CallExpr) {
	if len(call.Args) == 0 {
		return
	}
	var method string
	var rk astReceiverKind
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		if s.isImportedPkgIdent(fn.X) {
			return
		}
		method = fn.Sel.Name
		rk = s.receiverKind(fn.X)
	case *ast.Ident:
		if s.lookupIdent(fn.Name) == recvOther {
			return
		}
		method = fn.Name
		rk = recvLocalizer
	default:
		return
	}

	switch method {
	case "T":
		keyExpr, detail := pickTKeyArg(call.Args, rk)
		if keyExpr == nil {
			return
		}
		if key, ok := stringLiteral(keyExpr); ok && key != "" {
			pos := s.fset.Position(keyExpr.Pos())
			s.usages = append(s.usages, Usage{
				Key:    key,
				File:   s.filePath,
				Line:   pos.Line,
				Column: pos.Column,
				Kind:   KindGo,
				Detail: detail,
			})
		}

	case "Plural":
		keyExpr, detail := pickPluralKeyArg(call.Args, rk)
		if keyExpr == nil {
			return
		}
		if key, ok := stringLiteral(keyExpr); ok && key != "" {
			pos := s.fset.Position(keyExpr.Pos())
			s.usages = append(s.usages, Usage{
				Key:    key,
				File:   s.filePath,
				Line:   pos.Line,
				Column: pos.Column,
				Kind:   KindGo,
				Plural: true,
				Detail: detail,
			})
		}

	case "Format":
		// Only inspect Format calls that target l10n.Localizer/Catalog
		// or pass l10n.Param(...) so stdlib time.Format / shadowed locals are never misread.
		if rk != recvLocalizer && rk != recvCatalog && !s.hasL10nParamArg(call.Args) {
			return
		}
		keyExpr, detail := pickFormatKeyArg(call.Args, rk)
		if keyExpr == nil {
			return
		}
		if key, ok := stringLiteral(keyExpr); ok && key != "" {
			pos := s.fset.Position(keyExpr.Pos())
			s.usages = append(s.usages, Usage{
				Key:    key,
				File:   s.filePath,
				Line:   pos.Line,
				Column: pos.Column,
				Kind:   KindGo,
				Detail: detail,
			})
		}
	}
}

func extractGoFileUsages(fset *token.FileSet, filePath string, af *ast.File, l10nAlias string, importedPkgs map[string]bool, hints *pkgReceiverHints) []Usage {
	sc := &goFileScanner{
		fset:         fset,
		filePath:     filePath,
		l10nAlias:    l10nAlias,
		importedPkgs: importedPkgs,
		hints:        hints,
	}
	for _, decl := range af.Decls {
		sc.walkDecl(decl)
	}
	return sc.usages
}

func pickTKeyArg(args []ast.Expr, rk astReceiverKind) (ast.Expr, string) {
	if rk == recvCatalog {
		if len(args) >= 2 {
			return args[1], "Catalog.T"
		}
		return nil, ""
	}
	if rk == recvLocalizer {
		if len(args) >= 1 {
			if _, ok := stringLiteral(args[0]); ok {
				return args[0], "Localizer.T"
			}
		}
		return nil, ""
	}
	if len(args) == 1 {
		if _, ok := stringLiteral(args[0]); ok {
			return args[0], "Localizer.T"
		}
		return nil, ""
	}
	// Two or more args: distinguish Localizer.T(key, Param...) vs Catalog.T(locale, key, Param...).
	_, arg0Str := stringLiteral(args[0])
	_, arg1Str := stringLiteral(args[1])
	if arg0Str && !arg1Str {
		return args[0], "Localizer.T"
	}
	if arg1Str {
		return args[1], "Catalog.T"
	}
	return nil, ""
}

func pickPluralKeyArg(args []ast.Expr, rk astReceiverKind) (ast.Expr, string) {
	if rk == recvCatalog {
		if len(args) >= 3 {
			return args[1], "Catalog.Plural"
		}
		return nil, ""
	}
	if rk == recvLocalizer {
		if len(args) >= 2 {
			if _, ok := stringLiteral(args[0]); ok {
				return args[0], "Localizer.Plural"
			}
		}
		return nil, ""
	}
	if len(args) >= 2 {
		if _, ok := stringLiteral(args[0]); ok {
			if len(args) >= 3 {
				if _, arg1Str := stringLiteral(args[1]); arg1Str {
					return args[1], "Catalog.Plural"
				}
			}
			return args[0], "Localizer.Plural"
		}
	}
	if len(args) >= 3 {
		if _, ok := stringLiteral(args[1]); ok {
			return args[1], "Catalog.Plural"
		}
	}
	return nil, ""
}

func pickFormatKeyArg(args []ast.Expr, rk astReceiverKind) (ast.Expr, string) {
	if rk == recvCatalog {
		if len(args) >= 2 {
			return args[1], "Catalog.Format"
		}
		return nil, ""
	}
	if rk == recvLocalizer {
		if len(args) >= 1 {
			if _, ok := stringLiteral(args[0]); ok {
				return args[0], "Localizer.Format"
			}
		}
		return nil, ""
	}
	if len(args) == 1 {
		if _, ok := stringLiteral(args[0]); ok {
			return args[0], "Localizer.Format"
		}
		return nil, ""
	}
	_, arg0Str := stringLiteral(args[0])
	_, arg1Str := stringLiteral(args[1])
	if arg0Str && !arg1Str {
		return args[0], "Localizer.Format"
	}
	if arg1Str {
		return args[1], "Catalog.Format"
	}
	return nil, ""
}

func stringLiteral(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return s, true
}

// --- YAML asset scanning (screens, cutscenes, scenes, data tables) ---

func yamlMapField(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func yamlStringScalar(n *yaml.Node) (string, bool) {
	if n == nil || n.Kind != yaml.ScalarNode || n.Value == "" {
		return "", false
	}
	if n.Tag != "" && n.Tag != "!!str" {
		return "", false
	}
	return n.Value, true
}

func scanScreenFile(file string, data []byte) []Usage {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return nil
	}
	doc := root.Content[0]
	var usages []Usage
	var walk func(nodes *yaml.Node, depth int)
	walk = func(nodes *yaml.Node, depth int) {
		if nodes == nil || nodes.Kind != yaml.SequenceNode || depth > 64 {
			return
		}
		for _, n := range nodes.Content {
			if n.Kind != yaml.MappingNode {
				continue
			}
			nodeID := ""
			if idN := yamlMapField(n, "id"); idN != nil && idN.Kind == yaml.ScalarNode {
				nodeID = idN.Value
			}
			record := func(field string) {
				v := yamlMapField(n, field)
				if key, ok := yamlStringScalar(v); ok {
					detail := field
					if nodeID != "" {
						detail = fmt.Sprintf("node %q %s", nodeID, field)
					}
					usages = append(usages, Usage{
						Key:    key,
						File:   file,
						Line:   v.Line,
						Column: v.Column,
						Kind:   KindScreen,
						Detail: detail,
					})
				}
			}
			record("textKey")
			record("placeholderKey")
			record("titleKey")
			record("messageKey")
			if kind := yamlMapField(n, "type"); kind != nil && kind.Value == "prompt" {
				record("label")
			}
			walk(yamlMapField(n, "children"), depth+1)
		}
	}
	walk(yamlMapField(doc, "nodes"), 0)
	return usages
}

func scanCutsceneFile(file string, data []byte) []Usage {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return nil
	}
	doc := root.Content[0]
	tracks := yamlMapField(doc, "tracks")
	if tracks == nil || tracks.Kind != yaml.SequenceNode {
		return nil
	}
	var usages []Usage
	for _, tr := range tracks.Content {
		kind := yamlMapField(tr, "kind")
		if kind == nil || kind.Value != "dialogue" {
			continue
		}
		clips := yamlMapField(tr, "clips")
		if clips == nil || clips.Kind != yaml.SequenceNode {
			continue
		}
		for _, cl := range clips.Content {
			lineNode := yamlMapField(cl, "line")
			if key, ok := yamlStringScalar(lineNode); ok {
				usages = append(usages, Usage{
					Key:    key,
					File:   file,
					Line:   lineNode.Line,
					Column: lineNode.Column,
					Kind:   KindCutscene,
					Detail: "dialogue line",
				})
			}
		}
	}
	return usages
}

// isSceneTextKeyField reports whether a scene component property name holds
// localization message key(s).
func isSceneTextKeyField(name string) bool {
	switch name {
	case "textKey", "labelKey", "titleKey", "messageKey", "promptKey", "descriptionKey", "nameKey", "placeholderKey",
		"text_key", "label_key", "title_key", "message_key", "prompt_key", "description_key", "name_key", "placeholder_key":
		return true
	}
	return strings.HasSuffix(name, "TextKey") || strings.HasSuffix(name, "_text_key")
}

// ScanSceneFile extracts localization key properties from component maps in a
// *.scene.yaml file (including nested children and instance overrides).
func ScanSceneFile(file string, data []byte) []Usage {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return nil
	}
	doc := root.Content[0]
	var usages []Usage

	scanComponents := func(objID string, comps *yaml.Node) {
		if comps == nil || comps.Kind != yaml.MappingNode {
			return
		}
		for i := 0; i+1 < len(comps.Content); i += 2 {
			compName := comps.Content[i].Value
			compVal := comps.Content[i+1]
			if compVal.Kind != yaml.MappingNode {
				continue
			}
			for j := 0; j+1 < len(compVal.Content); j += 2 {
				fieldName := compVal.Content[j].Value
				if !isSceneTextKeyField(fieldName) {
					continue
				}
				fieldVal := compVal.Content[j+1]
				detail := fmt.Sprintf("object %q component %q %s", objID, compName, fieldName)
				if key, ok := yamlStringScalar(fieldVal); ok {
					usages = append(usages, Usage{
						Key:    key,
						File:   file,
						Line:   fieldVal.Line,
						Column: fieldVal.Column,
						Kind:   KindScene,
						Detail: detail,
					})
				} else if fieldVal.Kind == yaml.SequenceNode {
					for _, elem := range fieldVal.Content {
						if key, ok := yamlStringScalar(elem); ok {
							usages = append(usages, Usage{
								Key:    key,
								File:   file,
								Line:   elem.Line,
								Column: elem.Column,
								Kind:   KindScene,
								Detail: detail,
							})
						}
					}
				}
			}
		}
	}

	var walkObjects func(objs *yaml.Node, depth int)
	walkObjects = func(objs *yaml.Node, depth int) {
		if objs == nil || objs.Kind != yaml.SequenceNode || depth > 64 {
			return
		}
		for _, o := range objs.Content {
			if o.Kind != yaml.MappingNode {
				continue
			}
			objID := ""
			if idN := yamlMapField(o, "id"); idN != nil && idN.Kind == yaml.ScalarNode {
				objID = idN.Value
			}
			scanComponents(objID, yamlMapField(o, "components"))
			if overrides := yamlMapField(o, "overrides"); overrides != nil && overrides.Kind == yaml.MappingNode {
				for i := 0; i+1 < len(overrides.Content); i += 2 {
					ovID := overrides.Content[i].Value
					ovVal := overrides.Content[i+1]
					scanComponents(ovID, yamlMapField(ovVal, "components"))
				}
			}
			walkObjects(yamlMapField(o, "children"), depth+1)
		}
	}

	if layers := yamlMapField(doc, "layers"); layers != nil && layers.Kind == yaml.SequenceNode {
		for _, layer := range layers.Content {
			walkObjects(yamlMapField(layer, "objects"), 0)
		}
	}
	if overrides := yamlMapField(doc, "overrides"); overrides != nil && overrides.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(overrides.Content); i += 2 {
			ovID := overrides.Content[i].Value
			ovVal := overrides.Content[i+1]
			scanComponents(ovID, yamlMapField(ovVal, "components"))
		}
	}
	return usages
}

func sniffDataTableRowColumns(data []byte) map[string]bool {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return nil
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return nil
	}
	ver := yamlMapField(doc, "version")
	rows := yamlMapField(doc, "rows")
	if ver == nil || ver.Kind != yaml.ScalarNode || ver.Value != "1" || rows == nil || rows.Kind != yaml.SequenceNode {
		return nil
	}
	// Ensure no unexpected top-level keys (canonical datatable has only version & rows).
	for i := 0; i+1 < len(doc.Content); i += 2 {
		k := doc.Content[i].Value
		if k != "version" && k != "rows" {
			return nil
		}
	}
	cols := make(map[string]bool)
	for _, r := range rows.Content {
		if r.Kind != yaml.MappingNode {
			return nil
		}
		for i := 0; i+1 < len(r.Content); i += 2 {
			cols[strings.ToLower(r.Content[i].Value)] = true
		}
	}
	return cols
}

func scanDataTableYAML(file string, data []byte, textKeyCols map[string]bool) []Usage {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return nil
	}
	doc := root.Content[0]
	rows := yamlMapField(doc, "rows")
	if rows == nil || rows.Kind != yaml.SequenceNode {
		return nil
	}
	var usages []Usage
	for rowIdx, r := range rows.Content {
		if r.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(r.Content); i += 2 {
			col := r.Content[i].Value
			if !textKeyCols[strings.ToLower(col)] {
				continue
			}
			val := r.Content[i+1]
			detail := fmt.Sprintf("row %d column %q", rowIdx+1, col)
			if key, ok := yamlStringScalar(val); ok {
				usages = append(usages, Usage{
					Key:    key,
					File:   file,
					Line:   val.Line,
					Column: val.Column,
					Kind:   KindDataTable,
					Detail: detail,
				})
			} else if val.Kind == yaml.SequenceNode {
				for _, elem := range val.Content {
					if key, ok := yamlStringScalar(elem); ok {
						usages = append(usages, Usage{
							Key:    key,
							File:   file,
							Line:   elem.Line,
							Column: elem.Column,
							Kind:   KindDataTable,
							Detail: detail,
						})
					}
				}
			}
		}
	}
	return usages
}
