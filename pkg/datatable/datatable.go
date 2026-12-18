// Package datatable is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package datatable loads typed game data tables (enemies, items, levels, quests) from CSV, JSON, and YAML with rich per-cell error reporting and live hot reload.
//
// YAML is the table format this repository defines: a mapping with a version field (FormatVersion) and a rows list, in which every key of a row names a field of the row type. Unknown fields, duplicate fields, missing or unsupported versions are refused. MarshalYAML and SaveYAML write the same format deterministically (fields in struct order, two-space indentation), so a table loaded and saved again is unchanged. CSV and JSON tables are read as their tools export them.
package datatable

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

var (
	durationType = reflect.TypeOf(time.Duration(0))
	exprType     = reflect.TypeOf(expr.Expr{})
	exprPtrType  = reflect.TypeOf((*expr.Expr)(nil))
)

// CellError identifies the exact file, 1-based data row, and column/field name
// where parsing or type conversion failed.
//
// The loaders return it inside a *loaderr.Error, which adds the cell's line and column in the file and a fix; errors.As finds either.
type CellError struct {
	File  string
	Row   int
	Field string
	Value string
	Err   error
}

// Error returns the file name, row, field, value, and underlying parsing or conversion problem.
func (e *CellError) Error() string {
	file := e.File
	if file == "" {
		file = "<input>"
	}
	return file + ": " + e.detail()
}

// detail is the message without the file name.
func (e *CellError) detail() string {
	if e.Field == "" {
		return fmt.Sprintf("row %d: %v", e.Row, e.Err)
	}
	return fmt.Sprintf("row %d, field %q (value %q): %v", e.Row, e.Field, e.Value, e.Err)
}

// located returns e as a *loaderr.Error at line and column in its file, about field (a path in the document, or "" in CSV), with fix.
func (e *CellError) located(line, column int, field, fix string) error {
	return &loaderr.Error{File: e.File, Line: line, Column: column, Field: field, Problem: e.detail(), Fix: fix, Err: e}
}

// Fixes for the errors the loaders report.
const (
	fixRowShape  = "give every row one value per header column"
	fixTable     = "correct the table so it parses: a header row of column names plus one row per record (CSV), or an array (JSON) or list (YAML) of objects keyed by column name"
	fixCSVNested = "store tables with nested structs, maps, or lists of structs in a YAML (.yaml) data table"
)

// cellPathError carries a nested field path (relative to a top-level column), offending value,
// source position, and fix out of recursive YAML/JSON decoding and YAML encoding.
type cellPathError struct {
	path  string
	value string
	line  int
	col   int
	fix   string
	err   error
}

func (e *cellPathError) Error() string { return e.err.Error() }
func (e *cellPathError) Unwrap() error { return e.err }

func joinCellPath(base, rel string) string {
	if rel == "" {
		return base
	}
	if base == "" {
		return rel
	}
	if rel[0] == '[' {
		return base + rel
	}
	return base + "." + rel
}

func wrapCellPathError(seg string, value string, line, col int, fix string, err error) *cellPathError {
	var inner *cellPathError
	if errors.As(err, &inner) {
		return &cellPathError{
			path:  joinCellPath(seg, inner.path),
			value: inner.value,
			line:  inner.line,
			col:   inner.col,
			fix:   inner.fix,
			err:   inner.err,
		}
	}
	return &cellPathError{
		path:  seg,
		value: value,
		line:  line,
		col:   col,
		fix:   fix,
		err:   err,
	}
}

func isStructCellType(t reflect.Type) bool {
	return t != nil && t.Kind() == reflect.Struct && t != exprType &&
		!implementsTextUnmarshaler(t) && !implementsTextMarshaler(t)
}

func isStructuredElement(t reflect.Type) bool {
	seen := 0
	for t != nil && t.Kind() == reflect.Pointer {
		if t == exprPtrType {
			return false
		}
		seen++
		if seen > maxYAMLDepth {
			return true
		}
		t = t.Elem()
	}
	if t == nil || implementsTextUnmarshaler(t) || implementsTextMarshaler(t) {
		return false
	}
	switch t.Kind() {
	case reflect.Struct, reflect.Map, reflect.Slice:
		return true
	default:
		return false
	}
}

func isCSVUnsupportedType(t reflect.Type) bool {
	seen := 0
	for t != nil && t.Kind() == reflect.Pointer {
		if t == exprPtrType {
			return false
		}
		seen++
		if seen > maxYAMLDepth {
			return true
		}
		t = t.Elem()
	}
	if t == nil || implementsTextUnmarshaler(t) || implementsTextMarshaler(t) {
		return false
	}
	switch t.Kind() {
	case reflect.Struct, reflect.Map:
		return true
	case reflect.Slice:
		return isStructuredElement(t.Elem())
	default:
		return false
	}
}

func isMapKeyDecodeType(t reflect.Type) bool {
	if t == nil || t.Kind() == reflect.Pointer || t.Kind() == reflect.Interface {
		return false
	}
	return t.Kind() == reflect.String || implementsTextUnmarshaler(t)
}

func isMapKeyEncodeType(t reflect.Type) bool {
	if t == nil || t.Kind() == reflect.Pointer || t.Kind() == reflect.Interface {
		return false
	}
	return t.Kind() == reflect.String || implementsTextMarshaler(t)
}

func yamlNodeKindName(n *yaml.Node) string {
	if n == nil {
		return "null"
	}
	switch n.Kind {
	case yaml.MappingNode:
		return "YAML mapping"
	case yaml.SequenceNode:
		return "YAML sequence"
	case yaml.ScalarNode:
		return "YAML scalar"
	default:
		return "non-scalar YAML node"
	}
}

// fixCell is the fix for a value that does not convert to a field of type t.
func fixCell(t reflect.Type) string {
	if isExprFieldType(t) {
		return "write a valid expression in this cell; https://nsgo.games/docs/expr/ lists the syntax"
	}
	return fmt.Sprintf("write a value of the field's type, %s, in this cell", t)
}

// Unwrap returns the underlying parsing or conversion error.
func (e *CellError) Unwrap() error { return e.Err }

// FormatVersion is the schema version of a YAML data table: LoadYAML accepts only this version and MarshalYAML writes it.
const FormatVersion = 1

// ErrUnknownField is the error a CellError wraps when a YAML row has a key that names no field of the row type.
var ErrUnknownField = errors.New("unknown field")

// ErrDuplicateField is the error a CellError wraps when a YAML row sets the same field twice, for example as "hp" and "HP".
var ErrDuplicateField = errors.New("duplicate field")

type fieldBinding struct {
	index       []int
	name        string
	typ         reflect.Type
	ref         string
	textKey     bool
	side        Side
	exprVars    map[string]expr.Kind
	constraints jsonschema.Tag
	// pos identifies the struct field, so two keys that resolve to the same field can be detected.
	pos int
}

type structPlan struct {
	exact map[string]fieldBinding
	lower map[string]fieldBinding
	// fields lists each column once, in struct declaration order, under the name MarshalYAML writes.
	fields   []fieldBinding
	n        int
	key      *fieldBinding
	refs     []fieldBinding
	textKeys []fieldBinding
	// shadowed names the first column claimed by more than one field; CSV and JSON keep the first field, YAML refuses the type because the other field could never be saved or loaded.
	shadowed string
}

func buildStructPlan(t reflect.Type) (*structPlan, error) {
	if t == nil || t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("datatable: target type %v must be a struct", t)
	}
	plan := &structPlan{
		exact: make(map[string]fieldBinding),
		lower: make(map[string]fieldBinding),
	}
	if err := collectFields(t, nil, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

func collectFields(t reflect.Type, prefix []int, plan *structPlan) error {
	for i := range t.NumField() {
		f := t.Field(i)
		idx := append(append([]int(nil), prefix...), i)
		if f.Anonymous && isStructCellType(f.Type) && f.Tag.Get("table") == "" && f.Tag.Get("json") == "" {
			if err := collectFields(f.Type, idx, plan); err != nil {
				return err
			}
			continue
		}
		if !f.IsExported() {
			continue
		}
		colName, skip := resolveColumnName(f)
		options, err := parseTableOptions(f)
		if err != nil {
			return fmt.Errorf("datatable: %v field %s: %w", t, f.Name, err)
		}
		if skip {
			if options.key || options.ref != "" || options.textKey || options.isExpr || len(options.exprVars) > 0 || options.side != Both {
				return fmt.Errorf("datatable: %v field %s: an ignored column cannot declare a key, reference, textkey, side, or expression options", t, f.Name)
			}
			continue
		}
		constraints, err := jsonschema.ParseTag(f)
		if err != nil {
			return fmt.Errorf("datatable: %v field %s: %w", t, f.Name, err)
		}
		fb := fieldBinding{
			index:       idx,
			name:        colName,
			typ:         f.Type,
			ref:         options.ref,
			textKey:     options.textKey,
			side:        options.side,
			exprVars:    options.exprVars,
			constraints: constraints,
			pos:         plan.n,
		}
		plan.n++
		_, exists := plan.exact[colName]
		if exists && (options.key || options.ref != "" || options.textKey) {
			return fmt.Errorf("datatable: %v key, reference, or textkey column %q is hidden by an earlier column", t, colName)
		}
		if options.key {
			if plan.key != nil {
				return fmt.Errorf("datatable: %v has two primary keys, %q and %q", t, plan.key.name, colName)
			}
			plan.key = &fb
		}
		if options.ref != "" {
			plan.refs = append(plan.refs, fb)
		}
		if options.textKey {
			plan.textKeys = append(plan.textKeys, fb)
		}
		if !exists {
			plan.exact[colName] = fb
			plan.fields = append(plan.fields, fb)
		} else if plan.shadowed == "" {
			plan.shadowed = colName
		}
		low := strings.ToLower(colName)
		if _, exists := plan.lower[low]; !exists {
			plan.lower[low] = fb
		}
		// Also register the Go field name case-insensitively as a fallback when no tag is present, only if no other field already claimed it.
		fieldLow := strings.ToLower(f.Name)
		if _, exists := plan.lower[fieldLow]; !exists && f.Tag.Get("table") == "" && f.Tag.Get("json") == "" {
			plan.lower[fieldLow] = fb
		}
	}
	return nil
}

func resolveColumnName(f reflect.StructField) (string, bool) {
	if raw, ok := f.Tag.Lookup("table"); ok {
		name := strings.TrimSpace(strings.Split(raw, ",")[0])
		if name == "-" {
			return "", true
		}
		if name != "" {
			return name, false
		}
	}
	if raw, ok := f.Tag.Lookup("json"); ok {
		name := strings.TrimSpace(strings.Split(raw, ",")[0])
		if name == "-" {
			return "", true
		}
		if name != "" {
			return name, false
		}
	}
	return f.Name, false
}

func (p *structPlan) lookup(col string) (fieldBinding, bool) {
	trimmed := strings.TrimSpace(col)
	if fb, ok := p.exact[trimmed]; ok {
		return fb, true
	}
	fb, ok := p.lower[strings.ToLower(trimmed)]
	return fb, ok
}

// LoadFile reads path from disk and decodes it into []T based on its file extension
// (.csv, .json, .yaml, or .yml).
func LoadFile[T any](path string) ([]T, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, loaderr.Locate(err, path, nil, "check that the table exists at this path and can be read")
	}
	return loadByExtension[T](path, data)
}

func loadByExtension[T any](filename string, data []byte) ([]T, error) {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".csv":
		return LoadCSV[T](filename, data)
	case ".json":
		return LoadJSON[T](filename, data)
	case ".yaml", ".yml":
		return LoadYAML[T](filename, data)
	default:
		return nil, &loaderr.Error{File: filename, Problem: fmt.Sprintf("unsupported file extension %q", filepath.Ext(filename)), Expected: ".csv, .json, .yaml or .yml", Fix: "save the table with one of those extensions"}
	}
}

// LoadCSV parses UTF-8 CSV data with a header row into []T.
// Slice fields in CSV cells may be delimited by ';', '|', or ','.
func LoadCSV[T any](filename string, data []byte) ([]T, error) {
	var zero T
	plan, err := buildStructPlan(reflect.TypeOf(zero))
	if err != nil {
		return nil, err
	}

	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}) // strip UTF-8 BOM
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}

	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1

	header, err := r.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, loaderr.Locate(err, filename, data, fixTable)
	}

	bindings := make([]*fieldBinding, len(header))
	present := make(map[int]bool, len(plan.fields))
	keyColumn := 0
	for i, col := range header {
		if fb, ok := plan.lookup(col); ok {
			if isCSVUnsupportedType(fb.typ) {
				line, colPos := r.FieldPos(i)
				return nil, (&CellError{
					File:  filename,
					Row:   1,
					Field: strings.TrimSpace(col),
					Value: "",
					Err:   fmt.Errorf("CSV does not support nested field type %s; use a YAML data table instead", fb.typ),
				}).located(line, colPos, "", fixCSVNested)
			}
			copyFB := fb
			bindings[i] = &copyFB
			present[fb.pos] = true
			if plan.key != nil && fb.pos == plan.key.pos {
				keyColumn = i
			}
		}
	}

	var rows []T
	primaryKeys := newKeyIndex(plan.key)
	rowNum := 0
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		rowNum++
		if err != nil {
			ce := &CellError{
				File: filename,
				Row:  rowNum,
				Err:  err,
			}
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				return nil, ce.located(pe.Line, pe.Column, "", "correct the quoting: a quoted cell starts and ends with \" and doubles any \" inside it")
			}
			return nil, ce.located(0, 0, "", fixTable)
		}
		if len(rec) != len(header) {
			line, _ := r.FieldPos(0)
			return nil, (&CellError{
				File:  filename,
				Row:   rowNum,
				Field: "<row>",
				Value: strings.Join(rec, ","),
				Err:   fmt.Errorf("expected %d columns, got %d", len(header), len(rec)),
			}).located(line, 1, "", fixRowShape)
		}
		var elem T
		rv := reflect.ValueOf(&elem).Elem()
		for c, val := range rec {
			fb := bindings[c]
			if fb == nil {
				continue
			}
			fv := rv.FieldByIndex(fb.index)
			if err := assignFromString(fv, val, fb.exprVars); err != nil {
				line, col := r.FieldPos(c)
				var pe *expr.ParseError
				if errors.As(err, &pe) && pe.Pos > 0 {
					col += pe.Pos - 1
				}
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: strings.TrimSpace(header[c]),
					Value: val,
					Err:   err,
				}).located(line, col, "", fixCell(fb.typ))
			}
			if fix, err := checkFieldConstraints(*fb, fv, val); err != nil {
				line, col := r.FieldPos(c)
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: strings.TrimSpace(header[c]),
					Value: val,
					Err:   err,
				}).located(line, col, "", fix)
			}
		}
		for _, fb := range plan.fields {
			// Single-side columns (server or client) may be absent in stripped builds;
			// required on those columns is checked against the canonical file by RowType/CheckFS.
			if fb.constraints.Required && fb.side == Both && !present[fb.pos] {
				line, col := r.FieldPos(0)
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: fb.name,
					Value: "",
					Err:   missingRequiredError(fb.name),
				}).located(line, col, "", fixRequiredCSV(fb.name))
			}
		}
		if err := primaryKeys.add(filename, rowNum, rv); err != nil {
			line, col := r.FieldPos(keyColumn)
			return nil, err.located(line, col, "", fixPrimaryKey)
		}
		rows = append(rows, elem)
	}
	return rows, nil
}

// LoadJSON parses a JSON array of objects into []T.
func LoadJSON[T any](filename string, data []byte) ([]T, error) {
	var zero T
	plan, err := buildStructPlan(reflect.TypeOf(zero))
	if err != nil {
		return nil, err
	}

	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var rawRows []json.RawMessage
	if err := dec.Decode(&rawRows); err != nil {
		return nil, loaderr.Locate(err, filename, data, "write the table as a JSON array of row objects")
	}
	end := int(dec.InputOffset())
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		// Point at the first byte after the array that is not white space.
		for end < len(data) && strings.IndexByte(" \t\r\n", data[end]) >= 0 {
			end++
		}
		line := 1 + bytes.Count(data[:end], []byte("\n"))
		return nil, &loaderr.Error{File: filename, Line: line, Problem: "unexpected trailing JSON data", Fix: "keep one JSON array in the file; remove what follows it"}
	}

	rows := make([]T, 0, len(rawRows))
	seen := make(map[int]bool, len(plan.fields))
	primaryKeys := newKeyIndex(plan.key)
	for i, rawRow := range rawRows {
		rowNum := i + 1
		rowDec := json.NewDecoder(bytes.NewReader(rawRow))
		rowDec.UseNumber()
		var obj map[string]any
		if err := rowDec.Decode(&obj); err != nil || obj == nil {
			errMsg := err
			if errMsg == nil {
				errMsg = errors.New("row must be a JSON object")
			}
			field := loaderr.Path(i)
			line, col := loaderr.FindField(data, field)
			return nil, (&CellError{
				File:  filename,
				Row:   rowNum,
				Field: "<row>",
				Value: strings.TrimSpace(string(rawRow)),
				Err:   errMsg,
			}).located(line, col, field, "make each row a JSON object of column names to values")
		}

		clear(seen)
		var elem T
		rv := reflect.ValueOf(&elem).Elem()
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		keyColumn := ""
		for _, k := range keys {
			fb, ok := plan.lookup(k)
			if !ok {
				continue
			}
			seen[fb.pos] = true
			val := obj[k]
			if plan.key != nil && fb.pos == plan.key.pos {
				keyColumn = k
			}
			fv := rv.FieldByIndex(fb.index)
			if err := assignFromAny(fv, val, 0, fb.exprVars); err != nil {
				var cpe *cellPathError
				if errors.As(err, &cpe) {
					fullField := joinCellPath(k, cpe.path)
					locField := joinCellPath(loaderr.Path(i), fullField)
					line, col := loaderr.FindField(data, locField)
					valStr := cpe.value
					if valStr == "" && cpe.err != nil && !errors.Is(cpe.err, ErrConstraint) {
						valStr = formatAny(val)
					}
					fix := cpe.fix
					if fix == "" {
						fix = fixCell(fb.typ)
					}
					return nil, (&CellError{
						File:  filename,
						Row:   rowNum,
						Field: fullField,
						Value: valStr,
						Err:   cpe.err,
					}).located(line, col, locField, fix)
				}
				field := loaderr.Path(i, k)
				line, col := loaderr.FindField(data, field)
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: k,
					Value: formatAny(val),
					Err:   err,
				}).located(line, col, field, fixCell(fb.typ))
			}
			if fix, err := checkFieldConstraints(fb, fv, formatAny(val)); err != nil {
				field := loaderr.Path(i, k)
				line, col := loaderr.FindField(data, field)
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: k,
					Value: formatAny(val),
					Err:   err,
				}).located(line, col, field, fix)
			}
		}
		for _, fb := range plan.fields {
			if fb.constraints.Required && fb.side == Both && !seen[fb.pos] {
				field := loaderr.Path(i)
				line, col := loaderr.FindField(data, field)
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: fb.name,
					Value: "",
					Err:   missingRequiredError(fb.name),
				}).located(line, col, field, fixRequired(fb.name))
			}
		}
		if err := primaryKeys.add(filename, rowNum, rv); err != nil {
			field := loaderr.Path(i)
			if keyColumn != "" {
				field = loaderr.Path(i, keyColumn)
			}
			line, col := loaderr.FindField(data, field)
			return nil, err.located(line, col, field, fixPrimaryKey)
		}
		rows = append(rows, elem)
	}
	return rows, nil
}

const (
	maxYAMLDepth      = 32
	maxYAMLAliasNodes = 65536
)

// yamlAliasBudget bounds the total number of YAML nodes expanded through aliases
// across a single decode operation, preventing exponential alias-expansion (billion
// laughs) attacks while placing no cap on large alias-free tables.
type yamlAliasBudget struct {
	remaining int
}

func newYAMLAliasBudget() *yamlAliasBudget {
	return &yamlAliasBudget{remaining: maxYAMLAliasNodes}
}

func (b *yamlAliasBudget) consume(inAlias bool) error {
	if !inAlias || b == nil {
		return nil
	}
	if b.remaining <= 0 {
		return errors.New("YAML alias expansion limit exceeded")
	}
	b.remaining--
	return nil
}

func resolveYAMLAlias(n *yaml.Node, depth int) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		if depth >= maxYAMLDepth {
			return nil
		}
		n = n.Alias
		depth++
	}
	return n
}

func assignFromYAMLNode(fv reflect.Value, n *yaml.Node, depth int, exprVars map[string]expr.Kind, budget *yamlAliasBudget, inAlias, strictSides bool) error {
	if depth > maxYAMLDepth {
		return errors.New("YAML nesting limit exceeded")
	}
	orig := n
	if orig != nil && orig.Kind == yaml.AliasNode {
		inAlias = true
	}
	n = resolveYAMLAlias(n, depth)
	if orig != nil && n == nil {
		return errors.New("YAML alias nesting limit exceeded")
	}
	if err := budget.consume(inAlias); err != nil {
		return err
	}
	if n == nil || n.Tag == "!!null" {
		return nil
	}
	if fv.Type() == exprPtrType {
		if n.Kind != yaml.ScalarNode {
			return fmt.Errorf("expected scalar expression for %s, got non-scalar YAML node", fv.Type())
		}
		parsed, err := expr.ParseVars(n.Value, exprVars, nil)
		if err != nil {
			return err
		}
		fv.Set(reflect.ValueOf(parsed))
		return nil
	}
	if fv.Kind() == reflect.Pointer {
		elem := reflect.New(fv.Type().Elem())
		if err := assignFromYAMLNode(elem.Elem(), n, depth+1, exprVars, budget, inAlias, strictSides); err != nil {
			return err
		}
		fv.Set(elem)
		return nil
	}
	if implementsTextUnmarshaler(fv.Type()) {
		if n.Kind != yaml.ScalarNode {
			return fmt.Errorf("expected scalar for %s, got non-scalar YAML node", fv.Type())
		}
		return unmarshalText(fv, n.Value)
	}
	if fv.Kind() == reflect.Slice {
		structured := isStructuredElement(fv.Type().Elem())
		switch n.Kind {
		case yaml.SequenceNode:
			slice := reflect.MakeSlice(fv.Type(), len(n.Content), len(n.Content))
			for i, child := range n.Content {
				if err := assignFromYAMLNode(slice.Index(i), child, depth+1, exprVars, budget, inAlias, strictSides); err != nil {
					if structured {
						return wrapCellPathError(loaderr.Path(i), formatYAMLNode(child), child.Line, child.Column, fixCell(fv.Type().Elem()), err)
					}
					return fmt.Errorf("element %d: %w", i, err)
				}
			}
			fv.Set(slice)
			return nil
		case yaml.ScalarNode:
			if structured {
				return fmt.Errorf("expected sequence for %s, got YAML scalar", fv.Type())
			}
			return assignSliceFromString(fv, n.Value, exprVars)
		default:
			return fmt.Errorf("expected sequence for %s, got YAML mapping", fv.Type())
		}
	}
	if fv.Kind() == reflect.Struct {
		if fv.Type() == exprType {
			return fmt.Errorf("unsupported field type %s (use *expr.Expr)", fv.Type())
		}
		if implementsTextMarshaler(fv.Type()) {
			return fmt.Errorf("unsupported field type %s: implements encoding.TextMarshaler without encoding.TextUnmarshaler", fv.Type())
		}
		if n.Kind != yaml.MappingNode {
			return fmt.Errorf("expected mapping for %s, got %s", fv.Type(), yamlNodeKindName(n))
		}
		plan, err := buildNestedYAMLPlan(fv.Type())
		if err != nil {
			return err
		}
		seen := make(map[int]string, len(plan.fields))
		for j := 0; j+1 < len(n.Content); j += 2 {
			rawK := n.Content[j]
			rawV := n.Content[j+1]
			kNode := resolveYAMLAlias(rawK, depth+1)
			vNode := resolveYAMLAlias(rawV, depth+1)
			if rawK != nil && kNode == nil {
				return &cellPathError{
					path:  "<key>",
					value: formatYAMLNode(rawK),
					line:  rawK.Line,
					col:   rawK.Column,
					fix:   "remove the cyclic YAML alias",
					err:   errors.New("YAML alias nesting limit exceeded"),
				}
			}
			if kNode == nil || kNode.Kind != yaml.ScalarNode {
				return &cellPathError{
					path:  "<key>",
					value: formatYAMLNode(kNode),
					line:  rawK.Line,
					col:   rawK.Column,
					fix:   "name each field with a plain key",
					err:   errors.New("mapping keys must be scalars"),
				}
			}
			if kNode.Tag == yamlMergeTag {
				return &cellPathError{
					path:  kNode.Value,
					value: formatYAMLNode(vNode),
					line:  kNode.Line,
					col:   kNode.Column,
					fix:   "write each field out in full",
					err:   errYAMLMergeKey,
				}
			}
			if rawV != nil && vNode == nil {
				return &cellPathError{
					path:  loaderr.Path(kNode.Value),
					value: formatYAMLNode(rawV),
					line:  rawV.Line,
					col:   rawV.Column,
					fix:   "remove the cyclic YAML alias",
					err:   errors.New("YAML alias nesting limit exceeded"),
				}
			}
			fieldName := kNode.Value
			fb, ok := plan.lookup(fieldName)
			if !ok {
				return &cellPathError{
					path:  loaderr.Path(fieldName),
					value: formatYAMLNode(vNode),
					line:  kNode.Line,
					col:   kNode.Column,
					fix:   "remove the field or correct its name to one of the struct's fields",
					err:   ErrUnknownField,
				}
			}
			if prev, dup := seen[fb.pos]; dup {
				return &cellPathError{
					path:  loaderr.Path(fieldName),
					value: formatYAMLNode(vNode),
					line:  kNode.Line,
					col:   kNode.Column,
					fix:   "set the field once",
					err:   fmt.Errorf("%w: also set as %q", ErrDuplicateField, prev),
				}
			}
			seen[fb.pos] = fieldName
			subFV := fv.FieldByIndex(fb.index)
			valInAlias := inAlias || (rawV != nil && rawV.Kind == yaml.AliasNode)
			if err := assignFromYAMLNode(subFV, vNode, depth+1, fb.exprVars, budget, valInAlias, strictSides); err != nil {
				line, col := cellYAMLPos(kNode, vNode, err)
				return wrapCellPathError(loaderr.Path(fieldName), formatYAMLNode(vNode), line, col, fixCell(fb.typ), err)
			}
			if fix, err := checkFieldConstraints(fb, subFV, formatYAMLNode(vNode)); err != nil {
				return &cellPathError{
					path:  loaderr.Path(fieldName),
					value: formatYAMLNode(vNode),
					line:  kNode.Line,
					col:   kNode.Column,
					fix:   fix,
					err:   err,
				}
			}
		}
		for _, fb := range plan.fields {
			if fb.constraints.Required && (strictSides || fb.side == Both) {
				if _, ok := seen[fb.pos]; !ok {
					return &cellPathError{
						path:  loaderr.Path(fb.name),
						value: "",
						line:  n.Line,
						col:   n.Column,
						fix:   fmt.Sprintf("add required field %q", fb.name),
						err:   missingRequiredError(fb.name),
					}
				}
			}
		}
		return nil
	}
	if fv.Kind() == reflect.Map {
		kt := fv.Type().Key()
		if !isMapKeyDecodeType(kt) {
			return fmt.Errorf("unsupported map key type %s", kt)
		}
		if n.Kind != yaml.MappingNode {
			return fmt.Errorf("expected mapping for %s, got %s", fv.Type(), yamlNodeKindName(n))
		}
		mVal := reflect.MakeMapWithSize(fv.Type(), len(n.Content)/2)
		seenRaw := make(map[string]struct{}, len(n.Content)/2)
		var seenDecoded map[any]string
		if kt.Comparable() {
			seenDecoded = make(map[any]string, len(n.Content)/2)
		}
		for j := 0; j+1 < len(n.Content); j += 2 {
			rawK := n.Content[j]
			rawV := n.Content[j+1]
			kNode := resolveYAMLAlias(rawK, depth+1)
			vNode := resolveYAMLAlias(rawV, depth+1)
			if rawK != nil && kNode == nil {
				return &cellPathError{
					path:  "<key>",
					value: formatYAMLNode(rawK),
					line:  rawK.Line,
					col:   rawK.Column,
					fix:   "remove the cyclic YAML alias",
					err:   errors.New("YAML alias nesting limit exceeded"),
				}
			}
			if kNode == nil || kNode.Kind != yaml.ScalarNode {
				return &cellPathError{
					path:  "<key>",
					value: formatYAMLNode(kNode),
					line:  rawK.Line,
					col:   rawK.Column,
					fix:   "name each map entry with a plain key",
					err:   errors.New("mapping keys must be scalars"),
				}
			}
			if kNode.Tag == yamlMergeTag {
				return &cellPathError{
					path:  kNode.Value,
					value: formatYAMLNode(vNode),
					line:  kNode.Line,
					col:   kNode.Column,
					fix:   "write each map entry out in full",
					err:   errYAMLMergeKey,
				}
			}
			rawKey := kNode.Value
			if rawV != nil && vNode == nil {
				return &cellPathError{
					path:  loaderr.Path(rawKey),
					value: formatYAMLNode(rawV),
					line:  rawV.Line,
					col:   rawV.Column,
					fix:   "remove the cyclic YAML alias",
					err:   errors.New("YAML alias nesting limit exceeded"),
				}
			}
			if _, dup := seenRaw[rawKey]; dup {
				return &cellPathError{
					path:  loaderr.Path(rawKey),
					value: formatYAMLNode(vNode),
					line:  kNode.Line,
					col:   kNode.Column,
					fix:   "set each map key once",
					err:   ErrDuplicateField,
				}
			}
			seenRaw[rawKey] = struct{}{}
			kv := reflect.New(kt).Elem()
			if implementsTextUnmarshaler(kt) {
				if err := unmarshalText(kv, rawKey); err != nil {
					return &cellPathError{
						path:  loaderr.Path(rawKey),
						value: rawKey,
						line:  kNode.Line,
						col:   kNode.Column,
						fix:   fixCell(kt),
						err:   err,
					}
				}
			} else {
				kv.SetString(rawKey)
			}
			if seenDecoded != nil {
				if prev, dup := seenDecoded[kv.Interface()]; dup {
					return &cellPathError{
						path:  loaderr.Path(rawKey),
						value: formatYAMLNode(vNode),
						line:  kNode.Line,
						col:   kNode.Column,
						fix:   "set each map key once",
						err:   fmt.Errorf("%w: also set as %q", ErrDuplicateField, prev),
					}
				}
				seenDecoded[kv.Interface()] = rawKey
			}
			elemVal := reflect.New(fv.Type().Elem()).Elem()
			valInAlias := inAlias || (rawV != nil && rawV.Kind == yaml.AliasNode)
			if err := assignFromYAMLNode(elemVal, vNode, depth+1, nil, budget, valInAlias, strictSides); err != nil {
				line, col := cellYAMLPos(kNode, vNode, err)
				return wrapCellPathError(loaderr.Path(rawKey), formatYAMLNode(vNode), line, col, fixCell(fv.Type().Elem()), err)
			}
			mVal.SetMapIndex(kv, elemVal)
		}
		fv.Set(mVal)
		return nil
	}
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("expected scalar for %s, got non-scalar YAML node", fv.Type())
	}
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(n.Value)
		return nil
	case reflect.Bool:
		if n.Tag == "!!str" {
			return assignBoolFromString(fv, n.Value)
		}
		if n.Tag != "!!bool" && n.Tag != "" {
			return fmt.Errorf("cannot convert YAML %s %q to bool", n.Tag, n.Value)
		}
		return assignBoolFromString(fv, n.Value)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if fv.Type() == durationType {
			return assignDurationFromString(fv, n.Value)
		}
		if n.Tag == "!!bool" {
			return fmt.Errorf("cannot convert bool %q to %s", n.Value, fv.Type())
		}
		return assignIntFromString(fv, n.Value)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if n.Tag == "!!bool" {
			return fmt.Errorf("cannot convert bool %q to %s", n.Value, fv.Type())
		}
		return assignUintFromString(fv, n.Value)
	case reflect.Float32, reflect.Float64:
		if n.Tag == "!!bool" {
			return fmt.Errorf("cannot convert bool %q to %s", n.Value, fv.Type())
		}
		return assignFloatFromString(fv, n.Value)
	default:
		return fmt.Errorf("unsupported field type %s", fv.Type())
	}
}

func assignFromAny(fv reflect.Value, val any, depth int, exprVars map[string]expr.Kind) error {
	if depth > maxYAMLDepth {
		return errors.New("JSON nesting limit exceeded")
	}
	if val == nil {
		return nil
	}
	if fv.Type() == exprPtrType {
		var src string
		switch v := val.(type) {
		case string:
			src = v
		case json.Number:
			src = v.String()
		case bool:
			src = strconv.FormatBool(v)
		case float64:
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return fmt.Errorf("non-finite expression number %v", v)
			}
			src = strconv.FormatFloat(v, 'g', -1, 64)
		default:
			return fmt.Errorf("expected expression string, got %T", val)
		}
		parsed, err := expr.ParseVars(src, exprVars, nil)
		if err != nil {
			return err
		}
		fv.Set(reflect.ValueOf(parsed))
		return nil
	}
	if fv.Kind() == reflect.Pointer {
		elem := reflect.New(fv.Type().Elem())
		if err := assignFromAny(elem.Elem(), val, depth+1, exprVars); err != nil {
			return err
		}
		fv.Set(elem)
		return nil
	}
	if implementsTextUnmarshaler(fv.Type()) {
		s, ok := val.(string)
		if !ok {
			return fmt.Errorf("expected string for %s, got %T", fv.Type(), val)
		}
		return unmarshalText(fv, s)
	}
	if fv.Kind() == reflect.Slice {
		structured := isStructuredElement(fv.Type().Elem())
		switch s := val.(type) {
		case []any:
			slice := reflect.MakeSlice(fv.Type(), len(s), len(s))
			for i, item := range s {
				if err := assignFromAny(slice.Index(i), item, depth+1, exprVars); err != nil {
					if structured {
						return wrapCellPathError(loaderr.Path(i), formatAny(item), 0, 0, fixCell(fv.Type().Elem()), err)
					}
					return fmt.Errorf("element %d: %w", i, err)
				}
			}
			fv.Set(slice)
			return nil
		case string:
			if structured {
				return fmt.Errorf("expected array for %s, got string", fv.Type())
			}
			return assignSliceFromString(fv, s, exprVars)
		default:
			return fmt.Errorf("expected array for %s, got %T", fv.Type(), val)
		}
	}
	if fv.Kind() == reflect.Struct {
		if fv.Type() == exprType {
			return fmt.Errorf("unsupported field type %s (use *expr.Expr)", fv.Type())
		}
		if implementsTextMarshaler(fv.Type()) {
			return fmt.Errorf("unsupported field type %s: implements encoding.TextMarshaler without encoding.TextUnmarshaler", fv.Type())
		}
		obj, ok := val.(map[string]any)
		if !ok {
			return fmt.Errorf("expected object for %s, got %T", fv.Type(), val)
		}
		plan, err := buildStructPlan(fv.Type())
		if err != nil {
			return err
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		seen := make(map[int]bool, len(plan.fields))
		for _, k := range keys {
			fb, ok := plan.lookup(k)
			if !ok {
				continue
			}
			seen[fb.pos] = true
			subVal := obj[k]
			subFV := fv.FieldByIndex(fb.index)
			if err := assignFromAny(subFV, subVal, depth+1, fb.exprVars); err != nil {
				return wrapCellPathError(loaderr.Path(k), formatAny(subVal), 0, 0, fixCell(fb.typ), err)
			}
			if fix, err := checkFieldConstraints(fb, subFV, formatAny(subVal)); err != nil {
				return &cellPathError{
					path:  loaderr.Path(k),
					value: formatAny(subVal),
					fix:   fix,
					err:   err,
				}
			}
		}
		for _, fb := range plan.fields {
			if fb.constraints.Required && fb.side == Both && !seen[fb.pos] {
				return &cellPathError{
					path:  loaderr.Path(fb.name),
					value: "",
					fix:   fmt.Sprintf("add required field %q", fb.name),
					err:   missingRequiredError(fb.name),
				}
			}
		}
		return nil
	}
	if fv.Kind() == reflect.Map {
		kt := fv.Type().Key()
		if !isMapKeyDecodeType(kt) {
			return fmt.Errorf("unsupported map key type %s", kt)
		}
		obj, ok := val.(map[string]any)
		if !ok {
			return fmt.Errorf("expected object for %s, got %T", fv.Type(), val)
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		mVal := reflect.MakeMapWithSize(fv.Type(), len(obj))
		var seenDecoded map[any]string
		if kt.Comparable() {
			seenDecoded = make(map[any]string, len(obj))
		}
		for _, k := range keys {
			kv := reflect.New(kt).Elem()
			if implementsTextUnmarshaler(kt) {
				if err := unmarshalText(kv, k); err != nil {
					return &cellPathError{
						path:  loaderr.Path(k),
						value: k,
						fix:   fixCell(kt),
						err:   err,
					}
				}
			} else {
				kv.SetString(k)
			}
			if seenDecoded != nil {
				if prev, dup := seenDecoded[kv.Interface()]; dup {
					return &cellPathError{
						path:  loaderr.Path(k),
						value: formatAny(obj[k]),
						fix:   "set each map key once",
						err:   fmt.Errorf("%w: also set as %q", ErrDuplicateField, prev),
					}
				}
				seenDecoded[kv.Interface()] = k
			}
			elemVal := reflect.New(fv.Type().Elem()).Elem()
			if err := assignFromAny(elemVal, obj[k], depth+1, nil); err != nil {
				return wrapCellPathError(loaderr.Path(k), formatAny(obj[k]), 0, 0, fixCell(fv.Type().Elem()), err)
			}
			mVal.SetMapIndex(kv, elemVal)
		}
		fv.Set(mVal)
		return nil
	}

	switch fv.Kind() {
	case reflect.String:
		s, ok := val.(string)
		if !ok {
			return fmt.Errorf("expected string, got %T", val)
		}
		fv.SetString(s)
		return nil
	case reflect.Bool:
		switch b := val.(type) {
		case bool:
			fv.SetBool(b)
			return nil
		case string:
			return assignBoolFromString(fv, b)
		default:
			return fmt.Errorf("expected bool, got %T", val)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if fv.Type() == durationType {
			switch v := val.(type) {
			case string:
				return assignDurationFromString(fv, v)
			case json.Number:
				return assignDurationFromString(fv, v.String())
			default:
				return fmt.Errorf("expected duration string or integer, got %T", val)
			}
		}
		switch v := val.(type) {
		case json.Number:
			return assignIntFromString(fv, v.String())
		case float64:
			if math.Trunc(v) != v || math.IsNaN(v) || math.IsInf(v, 0) {
				return fmt.Errorf("non-integer float %v for %s", v, fv.Type())
			}
			return assignIntFromString(fv, strconv.FormatInt(int64(v), 10))
		default:
			return fmt.Errorf("expected integer for %s, got %T", fv.Type(), val)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		switch v := val.(type) {
		case json.Number:
			return assignUintFromString(fv, v.String())
		case float64:
			if v < 0 || math.Trunc(v) != v || math.IsNaN(v) || math.IsInf(v, 0) {
				return fmt.Errorf("invalid unsigned integer %v for %s", v, fv.Type())
			}
			return assignUintFromString(fv, strconv.FormatUint(uint64(v), 10))
		default:
			return fmt.Errorf("expected unsigned integer for %s, got %T", fv.Type(), val)
		}
	case reflect.Float32, reflect.Float64:
		switch v := val.(type) {
		case json.Number:
			return assignFloatFromString(fv, v.String())
		case float64:
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return fmt.Errorf("non-finite %s value %v", fv.Type(), v)
			}
			if fv.OverflowFloat(v) {
				return fmt.Errorf("float %v overflows %s", v, fv.Type())
			}
			fv.SetFloat(v)
			return nil
		default:
			return fmt.Errorf("expected number for %s, got %T", fv.Type(), val)
		}
	default:
		return fmt.Errorf("unsupported field type %s", fv.Type())
	}
}

func assignFromString(fv reflect.Value, raw string, exprVars map[string]expr.Kind) error {
	if fv.Type() == exprPtrType {
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		parsed, err := expr.ParseVars(raw, exprVars, nil)
		if err != nil {
			return err
		}
		fv.Set(reflect.ValueOf(parsed))
		return nil
	}
	if fv.Kind() == reflect.Pointer {
		if isCSVUnsupportedType(fv.Type()) {
			return fmt.Errorf("CSV does not support nested field type %s; use a YAML data table instead", fv.Type())
		}
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		elem := reflect.New(fv.Type().Elem())
		if err := assignFromString(elem.Elem(), raw, exprVars); err != nil {
			return err
		}
		fv.Set(elem)
		return nil
	}
	if implementsTextUnmarshaler(fv.Type()) {
		return unmarshalText(fv, raw)
	}
	if fv.Kind() == reflect.Slice {
		return assignSliceFromString(fv, raw, exprVars)
	}
	if fv.Kind() == reflect.Struct || fv.Kind() == reflect.Map {
		return fmt.Errorf("CSV does not support nested field type %s; use a YAML data table instead", fv.Type())
	}
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(raw)
		return nil
	case reflect.Bool:
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		return assignBoolFromString(fv, raw)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		if fv.Type() == durationType {
			return assignDurationFromString(fv, raw)
		}
		return assignIntFromString(fv, raw)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		return assignUintFromString(fv, raw)
	case reflect.Float32, reflect.Float64:
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		return assignFloatFromString(fv, raw)
	default:
		return fmt.Errorf("unsupported field type %s", fv.Type())
	}
}

func assignSliceFromString(fv reflect.Value, raw string, exprVars map[string]expr.Kind) error {
	if isStructuredElement(fv.Type().Elem()) {
		return fmt.Errorf("CSV does not support nested field type %s; use a YAML data table instead", fv.Type())
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	sep := ","
	switch {
	case strings.Contains(trimmed, ";"):
		sep = ";"
	case strings.Contains(trimmed, "|"):
		sep = "|"
	}
	parts := strings.Split(trimmed, sep)
	slice := reflect.MakeSlice(fv.Type(), len(parts), len(parts))
	for i, part := range parts {
		item := strings.TrimSpace(part)
		if err := assignFromString(slice.Index(i), item, exprVars); err != nil {
			return fmt.Errorf("element %d (%q): %w", i, item, err)
		}
	}
	fv.Set(slice)
	return nil
}

func assignIntFromString(fv reflect.Value, raw string) error {
	s := strings.TrimSpace(raw)
	n, err := strconv.ParseInt(s, 10, fv.Type().Bits())
	if err != nil {
		return fmt.Errorf("invalid %s: %w", fv.Type(), err)
	}
	fv.SetInt(n)
	return nil
}

func assignUintFromString(fv reflect.Value, raw string) error {
	s := strings.TrimSpace(raw)
	n, err := strconv.ParseUint(s, 10, fv.Type().Bits())
	if err != nil {
		return fmt.Errorf("invalid %s: %w", fv.Type(), err)
	}
	fv.SetUint(n)
	return nil
}

func assignFloatFromString(fv reflect.Value, raw string) error {
	s := strings.TrimSpace(raw)
	f, err := strconv.ParseFloat(s, fv.Type().Bits())
	if err != nil {
		return fmt.Errorf("invalid %s: %w", fv.Type(), err)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return fmt.Errorf("non-finite %s value %q", fv.Type(), s)
	}
	fv.SetFloat(f)
	return nil
}

func assignBoolFromString(fv reflect.Value, raw string) error {
	s := strings.TrimSpace(raw)
	switch strings.ToLower(s) {
	case "yes", "y", "on":
		fv.SetBool(true)
		return nil
	case "no", "n", "off":
		fv.SetBool(false)
		return nil
	}
	b, err := strconv.ParseBool(s)
	if err != nil {
		return fmt.Errorf("invalid bool: %w", err)
	}
	fv.SetBool(b)
	return nil
}

func assignDurationFromString(fv reflect.Value, raw string) error {
	s := strings.TrimSpace(raw)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		fv.SetInt(n)
		return nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration: %w", err)
	}
	fv.SetInt(int64(d))
	return nil
}

func formatAny(v any) string {
	if v == nil {
		return "null"
	}
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		return string(b)
	}
}

func formatYAMLNode(n *yaml.Node) string {
	if n == nil {
		return "null"
	}
	if n.Kind == yaml.ScalarNode {
		return n.Value
	}
	b, err := yaml.Marshal(n)
	if err != nil {
		return n.Value
	}
	return strings.TrimSpace(string(b))
}
