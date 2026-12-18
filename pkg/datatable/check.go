package datatable

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/projectwalk"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// Problem describes a file read or validation error from Registry.CheckFS.
type Problem struct {
	// File is the slash-separated path relative to the checked filesystem root.
	File string
	// Line and Column are 1-based, or zero if the location is unknown.
	Line, Column int
	// Message describes the problem without the file position.
	Message string
}

type checkedFile struct {
	file      string
	tableName string
	rt        *RowType
	doc       *Document
	problem   *Problem
}

type fsTableKeys struct {
	keys     keyIndex
	conflict error
}

// CheckFS checks the .yaml and .yml data tables matched by r, returning problems
// in filesystem walk order. It validates each file against its matched RowType,
// checks cross-table `ref=<table>` columns across all matched tables using each
// table's registered name (or filename stem), and checks every non-empty `textkey`
// column cell against every localization string table locale in the same project.
// It reports the first parse/type/ref problem per matching file, every missing
// localization key per locale when a table otherwise validates, and any errors
// walking fsys. It skips directories whose names start with a dot or an underscore,
// and directories named testdata. A nil or empty registry does no work.
func (r *Registry) CheckFS(fsys fs.FS) []Problem {
	if r == nil || len(r.entries) == 0 {
		return nil
	}
	hasTextKeys := false
	for _, e := range r.entries {
		if e.rowType != nil && hasTypeTextKeys(e.rowType.typ) {
			hasTextKeys = true
			break
		}
	}

	var checked []checkedFile
	tableKeys := make(map[string]*fsTableKeys)
	brokenTables := make(map[string]bool)
	var localeTables map[string]map[string]map[string]bool
	var roots map[string]string
	if hasTextKeys {
		localeTables = make(map[string]map[string]map[string]bool)
		roots = make(map[string]string)
	}

	_ = fs.WalkDir(fsys, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			p := tableProblem(file, err)
			checked = append(checked, checkedFile{file: file, problem: &p})
			return nil
		}
		if entry.IsDir() {
			if file != "." && projectwalk.SkipDir(entry.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(path.Ext(file))
		if ext != ".yaml" && ext != ".yml" {
			return nil
		}
		rt, explicitName := r.matchEntry(file)
		if rt == nil {
			if hasTextKeys {
				if data, readErr := fs.ReadFile(fsys, file); readErr == nil {
					if locale, keys, ok := parseLocaleStringTableKeys(data); ok {
						proj := fsProjectRoot(fsys, path.Dir(file), roots)
						if localeTables[proj] == nil {
							localeTables[proj] = make(map[string]map[string]bool)
						}
						if localeTables[proj][locale] == nil {
							localeTables[proj][locale] = make(map[string]bool)
						}
						for k := range keys {
							localeTables[proj][locale][k] = true
						}
					}
				}
			}
			return nil
		}
		tableName := explicitName
		if tableName == "" {
			tableName = defaultTableName(file)
		}
		doc, checkErr := rt.checkFileDoc(fsys, file)
		if checkErr != nil {
			p := tableProblem(file, checkErr)
			checked = append(checked, checkedFile{file: file, tableName: tableName, rt: rt, problem: &p})
			brokenTables[tableName] = true
			return nil
		}
		checked = append(checked, checkedFile{file: file, tableName: tableName, rt: rt, doc: doc})
		if rt.plan.key != nil {
			indexDocumentKeys(tableKeys, tableName, file, rt, doc)
		}
		return nil
	})

	var problems []Problem
	for i := range checked {
		cf := &checked[i]
		if cf.problem == nil && cf.rt != nil && len(collectTypeRefs(cf.rt.typ)) > 0 {
			if err := checkDocumentReferences(cf, tableKeys, brokenTables); err != nil {
				p := tableProblem(cf.file, err)
				cf.problem = &p
			}
		}
		if cf.problem != nil {
			problems = append(problems, *cf.problem)
			continue
		}
		if cf.rt != nil && hasTypeTextKeys(cf.rt.typ) {
			proj := fsProjectRoot(fsys, path.Dir(cf.file), roots)
			if locs := localeTables[proj]; len(locs) > 0 {
				problems = append(problems, checkDocumentTextKeys(cf, locs)...)
			}
		}
	}
	return problems
}

func checkDocumentTextKeys(cf *checkedFile, locales map[string]map[string]bool) []Problem {
	sortedLocales := slices.Sorted(maps.Keys(locales))
	var problems []Problem
	for rowIdx, row := range cf.doc.rows {
		for _, fb := range cf.rt.plan.fields {
			if !fb.textKey && !hasTypeTextKeys(fb.typ) {
				continue
			}
			var (
				found     bool
				fieldName string
				cellVal   Value
			)
			for _, c := range row.Cells {
				matched, ok := cf.rt.plan.lookup(c.Key)
				if !ok || matched.pos != fb.pos {
					continue
				}
				found = true
				fieldName = c.Key
				cellVal = c.Value
				break
			}
			if !found {
				continue
			}
			decoded, err := decodeCell(cf.file, rowIdx, fieldName, cellVal, fb)
			if err != nil {
				continue
			}
			if fb.textKey {
				checkTextKeyValue(cf, rowIdx, fieldName, decoded, sortedLocales, locales, &problems)
				continue
			}
			checkNestedTextKeys(cf, rowIdx, fieldName, decoded, sortedLocales, locales, 0, &problems)
		}
	}
	return problems
}

func checkTextKeyValue(cf *checkedFile, rowIdx int, fieldPath string, decoded reflect.Value, sortedLocales []string, locales map[string]map[string]bool, problems *[]Problem) {
	if decoded.Kind() == reflect.Slice {
		for elemIdx := range decoded.Len() {
			key := decoded.Index(elemIdx).String()
			if key == "" {
				continue
			}
			line, col := cf.doc.cellErrorPosition(rowIdx, joinCellPath(fieldPath, loaderr.Path(elemIdx)), nil)
			if line == 0 {
				line, col = cf.doc.cellListItemPosition(rowIdx, fieldPath, elemIdx)
			}
			for _, loc := range sortedLocales {
				if !locales[loc][key] {
					*problems = append(*problems, Problem{
						File:    cf.file,
						Line:    line,
						Column:  col,
						Message: fmt.Sprintf("row %d (locale %q): %s %q is missing from locale %q", rowIdx+1, loc, fieldPath, key, loc),
					})
				}
			}
		}
		return
	}
	key := decoded.String()
	if key == "" {
		return
	}
	line, col := cf.doc.cellErrorPosition(rowIdx, fieldPath, nil)
	for _, loc := range sortedLocales {
		if !locales[loc][key] {
			*problems = append(*problems, Problem{
				File:    cf.file,
				Line:    line,
				Column:  col,
				Message: fmt.Sprintf("row %d (locale %q): %s %q is missing from locale %q", rowIdx+1, loc, fieldPath, key, loc),
			})
		}
	}
}

func checkNestedTextKeys(cf *checkedFile, rowIdx int, fieldPath string, rv reflect.Value, sortedLocales []string, locales map[string]map[string]bool, depth int, problems *[]Problem) {
	if !rv.IsValid() || depth > maxYAMLDepth {
		return
	}
	if rv.Type() == exprPtrType || rv.Type() == exprType || implementsTextUnmarshaler(rv.Type()) || implementsTextMarshaler(rv.Type()) {
		return
	}
	switch rv.Kind() {
	case reflect.Pointer:
		if !rv.IsNil() {
			checkNestedTextKeys(cf, rowIdx, fieldPath, rv.Elem(), sortedLocales, locales, depth+1, problems)
		}
	case reflect.Slice:
		for i := range rv.Len() {
			checkNestedTextKeys(cf, rowIdx, joinCellPath(fieldPath, loaderr.Path(i)), rv.Index(i), sortedLocales, locales, depth+1, problems)
		}
	case reflect.Map:
		if rv.Len() == 0 {
			return
		}
		type entry struct {
			key string
			val reflect.Value
		}
		entries := make([]entry, 0, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			k := iter.Key()
			var ks string
			if tm, ok := asTextMarshaler(k); ok {
				if b, err := tm.MarshalText(); err == nil {
					ks = string(b)
				}
			} else if k.Kind() == reflect.String {
				ks = k.String()
			} else {
				ks = fmt.Sprint(k.Interface())
			}
			entries = append(entries, entry{key: ks, val: iter.Value()})
		}
		slices.SortFunc(entries, func(a, b entry) int { return cmp.Compare(a.key, b.key) })
		for _, e := range entries {
			checkNestedTextKeys(cf, rowIdx, joinCellPath(fieldPath, loaderr.Path(e.key)), e.val, sortedLocales, locales, depth+1, problems)
		}
	case reflect.Struct:
		plan, err := buildStructPlan(rv.Type())
		if err != nil {
			return
		}
		for _, fb := range plan.fields {
			subPath := joinCellPath(fieldPath, loaderr.Path(fb.name))
			subVal := rv.FieldByIndex(fb.index)
			if fb.textKey {
				checkTextKeyValue(cf, rowIdx, subPath, subVal, sortedLocales, locales, problems)
				continue
			}
			if hasTypeTextKeys(fb.typ) {
				checkNestedTextKeys(cf, rowIdx, subPath, subVal, sortedLocales, locales, depth+1, problems)
			}
		}
	}
}

// fsProjectRoot resolves the nearest ancestor directory of dir containing game.yaml,
// nsgo.yaml, or go.mod, defaulting to "." when none exists (matching assetcheck).
func fsProjectRoot(fsys fs.FS, dir string, cache map[string]string) string {
	if r, ok := cache[dir]; ok {
		return r
	}
	root := "."
	if dir != "." {
		for _, marker := range []string{"game.yaml", "nsgo.yaml", "go.mod"} {
			if _, err := fs.Stat(fsys, path.Join(dir, marker)); err == nil {
				root = dir
				break
			}
		}
		if root == "." {
			root = fsProjectRoot(fsys, path.Dir(dir), cache)
		}
	}
	cache[dir] = root
	return root
}

// parseLocaleStringTableKeys inspects a YAML file without importing pkg/l10n (keeping
// pkg/datatable headless and NSGo-free) and extracts its locale and string/plural keys
// when it matches the version 1 l10n YAML string table shape.
func parseLocaleStringTableKeys(data []byte) (string, map[string]bool, bool) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) != 1 {
		return "", nil, false
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode || hasYAMLRefs(doc) {
		return "", nil, false
	}
	var (
		hasVersion bool
		locale     string
		keys       = make(map[string]bool)
	)
	for i := 0; i+1 < len(doc.Content); i += 2 {
		k, v := doc.Content[i].Value, doc.Content[i+1]
		switch k {
		case "version":
			if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!int" || v.Value != "1" {
				return "", nil, false
			}
			hasVersion = true
		case "locale":
			if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" || strings.TrimSpace(v.Value) == "" {
				return "", nil, false
			}
			locale = v.Value
		case "strings":
			if v.Kind != yaml.MappingNode {
				return "", nil, false
			}
			for j := 0; j+1 < len(v.Content); j += 2 {
				ek, ev := v.Content[j], v.Content[j+1]
				if ek.Kind == yaml.ScalarNode && ek.Value != "" && ev.Kind == yaml.ScalarNode && ev.ShortTag() != "!!null" {
					keys[ek.Value] = true
				}
			}
		case "plurals":
			if v.Kind != yaml.MappingNode {
				return "", nil, false
			}
			for j := 0; j+1 < len(v.Content); j += 2 {
				ek, ev := v.Content[j], v.Content[j+1]
				if ek.Kind == yaml.ScalarNode && ek.Value != "" && ev.Kind == yaml.MappingNode && len(ev.Content) > 0 {
					keys[ek.Value] = true
				}
			}
		default:
			return "", nil, false
		}
	}
	if !hasVersion || locale == "" {
		return "", nil, false
	}
	return locale, keys, true
}

func hasYAMLRefs(n *yaml.Node) bool {
	if n == nil {
		return false
	}
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return true
	}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 && c.Tag == "!!merge" {
			return true
		}
		if hasYAMLRefs(c) {
			return true
		}
	}
	return false
}

func indexDocumentKeys(tableKeys map[string]*fsTableKeys, tableName, file string, rt *RowType, doc *Document) {
	entry := tableKeys[tableName]
	if entry == nil {
		entry = &fsTableKeys{keys: newKeyIndex(rt.plan.key)}
		tableKeys[tableName] = entry
	} else if entry.keys.field.typ != rt.plan.key.typ {
		if entry.conflict == nil {
			entry.conflict = fmt.Errorf("datatable: table %q has incompatible primary key types %v and %v", tableName, entry.keys.field.typ, rt.plan.key.typ)
		}
		return
	}
	keyField := rt.plan.key
	for rowIdx, row := range doc.rows {
		keyVal := reflect.Zero(keyField.typ).Interface()
		for _, c := range row.Cells {
			fb, ok := rt.plan.lookup(c.Key)
			if !ok || fb.pos != keyField.pos {
				continue
			}
			if decoded, err := decodeCell(file, rowIdx, c.Key, c.Value, fb); err == nil {
				keyVal = decoded.Interface()
			}
			break
		}
		entry.keys.rows[keyVal] = rowIdx
	}
}

func checkDocumentReferences(cf *checkedFile, tableKeys map[string]*fsTableKeys, brokenTables map[string]bool) error {
	refSpecs := collectTypeRefs(cf.rt.typ)
	for _, spec := range refSpecs {
		if brokenTables[spec.ref] {
			continue
		}
		target := tableKeys[spec.ref]
		if target == nil || target.keys.field == nil {
			return fmt.Errorf("datatable: %q column %q references %q, which needs a registered primary key", cf.tableName, spec.column, spec.ref)
		}
		if target.conflict != nil {
			return target.conflict
		}
		if typ := referenceType(spec.typ); typ != target.keys.field.typ {
			return fmt.Errorf("datatable: %q column %q references %q with Go type %v, want %v", cf.tableName, spec.column, spec.ref, typ, target.keys.field.typ)
		}
	}
	lookupTarget := func(refTable string) (keyIndex, bool) {
		if brokenTables[refTable] {
			return keyIndex{}, false
		}
		target := tableKeys[refTable]
		if target == nil || target.keys.field == nil {
			return keyIndex{}, false
		}
		return target.keys, true
	}
	for _, fb := range cf.rt.plan.fields {
		hasNested := len(collectTypeRefs(fb.typ)) > 0
		if fb.ref == "" && !hasNested {
			continue
		}
		if fb.ref != "" && brokenTables[fb.ref] && !hasNested {
			continue
		}
		for rowIdx, row := range cf.doc.rows {
			fieldName := fb.name
			fv := reflect.Zero(fb.typ)
			for _, c := range row.Cells {
				matched, ok := cf.rt.plan.lookup(c.Key)
				if !ok || matched.pos != fb.pos {
					continue
				}
				fieldName = c.Key
				decoded, err := decodeCell(cf.file, rowIdx, c.Key, c.Value, matched)
				if err != nil {
					return err
				}
				fv = decoded
				break
			}
			if fb.ref != "" {
				if target, ok := lookupTarget(fb.ref); ok {
					if ce := checkRefValue(cf.file, rowIdx, fieldName, fb.ref, fv, target); ce != nil {
						line, col := cf.doc.cellErrorPosition(rowIdx, fieldName, ce.Err)
						return ce.located(line, col, "", "")
					}
				}
			}
			if hasNested {
				if ce := checkValueRefs(cf.file, rowIdx, fieldName, fv, lookupTarget, 0); ce != nil {
					line, col := cf.doc.cellErrorPosition(rowIdx, ce.Field, ce.Err)
					return ce.located(line, col, "", "")
				}
			}
		}
	}
	return nil
}

func checkRefValue(file string, row int, fieldName, refTable string, value reflect.Value, target keyIndex) *CellError {
	check := func(v reflect.Value) *CellError {
		key := v.Interface()
		if _, ok := target.lookup(key); ok {
			return nil
		}
		return &CellError{
			File: file, Row: row + 1, Field: fieldName, Value: fmt.Sprint(key),
			Err: fmt.Errorf("%w in table %q", ErrDanglingReference, refTable),
		}
	}
	if value.Kind() != reflect.Slice {
		return check(value)
	}
	for i := range value.Len() {
		if ce := check(value.Index(i)); ce != nil {
			return ce
		}
	}
	return nil
}

func tableProblem(file string, err error) Problem {
	p := Problem{File: file}
	if located, ok := loaderr.As(err); ok {
		p.Line, p.Column = located.Line, located.Column
		message := *located
		message.File, message.Line, message.Column = "", 0, 0
		p.Message = message.Error()
		return p
	}
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = pathErr.Err
	}
	p.Message = err.Error()
	return p
}

func (rt *RowType) checkFileDoc(fsys fs.FS, file string) (*Document, error) {
	data, err := fs.ReadFile(fsys, file)
	if err != nil {
		return nil, err
	}
	doc, err := ParseDocument(file, data)
	if err != nil {
		return nil, err
	}
	err = rt.ValidateDocument(file, doc)
	if cell, ok := err.(*CellError); ok {
		line, col := doc.cellErrorPosition(cell.Row-1, cell.Field, cell.Err)
		return nil, cell.located(line, col, "", "")
	}
	if err != nil {
		return nil, err
	}
	return doc, nil
}
