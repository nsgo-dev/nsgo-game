package datatable

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

const (
	yamlVersionKey = "version"
	yamlRowsKey    = "rows"
	yamlMergeTag   = "!!merge"
)

// errYAMLMergeKey refuses a merge key (<<) by name, rather than as an unknown field, so a designer sharing row defaults through an anchor learns that every row must spell out its own columns.
var errYAMLMergeKey = errors.New("merge keys (<<) are not supported; write each column in the row")

// fixYAMLTable is the fix for a YAML table whose layout is wrong.
const fixYAMLTable = "write the table as a mapping with version: 1 and rows, a list of mappings of column names to values"

// yamlTableError returns the *loaderr.Error for a problem at n, a node of the YAML table in filename, whose message is format formatted with args.
func yamlTableError(filename string, n *yaml.Node, fix, format string, args ...any) error {
	e := loaderr.Errorf("", fix, format, args...)
	e.File = filename
	if n != nil {
		e.Line, e.Column = n.Line, n.Column
	}
	return e
}

// buildYAMLPlan is buildStructPlan for the YAML paths, which also refuse a row type (or any nested struct reachable from it) in which two fields share a column name, since only the first of them could be saved or loaded, and refuse a primary key (,key) inside a nested struct.
func buildYAMLPlan(t reflect.Type) (*structPlan, error) {
	return buildYAMLPlanVisited(t, make(map[reflect.Type]bool), false)
}

func buildNestedYAMLPlan(t reflect.Type) (*structPlan, error) {
	return buildYAMLPlanVisited(t, make(map[reflect.Type]bool), true)
}

func buildYAMLPlanVisited(t reflect.Type, seen map[reflect.Type]bool, nested bool) (*structPlan, error) {
	plan, err := buildStructPlan(t)
	if err != nil {
		return nil, err
	}
	if plan.shadowed != "" {
		return nil, fmt.Errorf("datatable: %v has more than one field for column %q; give each field its own table tag or tag one of them \"-\"", t, plan.shadowed)
	}
	if nested && plan.key != nil {
		return nil, fmt.Errorf("datatable: nested struct %v cannot declare a primary key (,key) on field %q", t, plan.key.name)
	}
	seen[t] = true
	for _, fb := range plan.fields {
		if err := validateNestedStructPlans(fb.typ, seen); err != nil {
			return nil, err
		}
	}
	return plan, nil
}

func validateNestedStructPlans(t reflect.Type, seen map[reflect.Type]bool) error {
	for t != nil {
		if t == exprPtrType || t == exprType || implementsTextUnmarshaler(t) || implementsTextMarshaler(t) {
			return nil
		}
		if seen[t] {
			return nil
		}
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
			seen[t] = true
			t = t.Elem()
		case reflect.Struct:
			_, err := buildYAMLPlanVisited(t, seen, true)
			return err
		default:
			return nil
		}
	}
	return nil
}

// LoadYAML parses a versioned YAML data table into []T. Its errors about the document are *loaderr.Error values that name filename, the line and a fix; one about a cell wraps the *CellError.
//
// The document is a mapping with two keys: version, which must equal FormatVersion, and rows, a list of mappings whose keys name fields of T by their table tag, json tag or Go field name (matched exactly first, then case-insensitively). A missing or empty rows key is an empty table. Struct fields (named or inline) decode from nested mappings with the same tag, unknown-field, duplicate-field, and `schema` constraint rules; maps take string or encoding.TextUnmarshaler keys and refuse duplicate keys; slices of structs or maps decode from YAML sequences. Any other top-level key, a missing or unsupported version, a key that names no field (ErrUnknownField), a field or map key set twice (ErrDuplicateField), and any `schema` struct tag constraint violation (ErrConstraint) are refused, as are a merge key (<<), a second YAML document in the same file, and a struct type in which two fields share a column name; errors inside a row are a *CellError naming the 1-based row and the field or nested path (such as rewards[1].count). Fields whose type implements encoding.TextUnmarshaler decode through UnmarshalText.
func LoadYAML[T any](filename string, data []byte) ([]T, error) {
	var zero T
	plan, err := buildYAMLPlan(reflect.TypeOf(zero))
	if err != nil {
		return nil, err
	}

	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if !errors.Is(err, io.EOF) {
			return nil, loaderr.Locate(err, filename, data, fixTable)
		}
	} else {
		// Like LoadJSON's trailing-data check: a second document would otherwise be ignored, along with any unknown keys or version in it.
		var extra yaml.Node
		if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
			if err != nil {
				return nil, loaderr.Locate(err, filename, data, fixTable)
			}
			return nil, yamlTableError(filename, &extra, "keep one document in the file; remove the --- and what follows it", "unexpected second YAML document; a data table is one document")
		}
	}
	var root *yaml.Node
	if doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 {
		rawRoot := doc.Content[0]
		root = resolveYAMLAlias(rawRoot, 0)
		if rawRoot != nil && root == nil {
			return nil, yamlTableError(filename, rawRoot, "remove the cyclic YAML alias", "YAML alias nesting limit exceeded")
		}
	}
	if root == nil || root.Tag == "!!null" {
		return nil, yamlTableError(filename, nil, fixYAMLTable, "empty YAML data table: want a mapping with %s: %d and %s", yamlVersionKey, FormatVersion, yamlRowsKey)
	}
	if root.Kind == yaml.SequenceNode {
		return nil, yamlTableError(filename, root, "put version: 1 first and the list under rows:", "a YAML data table is a mapping with %s: %d and %s, not a bare list of rows", yamlVersionKey, FormatVersion, yamlRowsKey)
	}
	if root.Kind != yaml.MappingNode {
		return nil, yamlTableError(filename, root, fixYAMLTable, "a YAML data table must be a mapping with %s and %s", yamlVersionKey, yamlRowsKey)
	}

	var versionNode, rowsNode *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		rawK := root.Content[i]
		rawV := root.Content[i+1]
		kNode := resolveYAMLAlias(rawK, 0)
		if rawK != nil && kNode == nil {
			return nil, yamlTableError(filename, rawK, "remove the cyclic YAML alias", "YAML alias nesting limit exceeded")
		}
		vNode := resolveYAMLAlias(rawV, 0)
		if kNode == nil || kNode.Kind != yaml.ScalarNode {
			return nil, yamlTableError(filename, rawK, fixYAMLTable, "top-level keys must be scalars")
		}
		if kNode.Tag == yamlMergeTag {
			return nil, yamlTableError(filename, kNode, "write version and rows out in full", "%v", errYAMLMergeKey)
		}
		if rawV != nil && vNode == nil {
			return nil, yamlTableError(filename, rawV, "remove the cyclic YAML alias", "YAML alias nesting limit exceeded")
		}
		switch kNode.Value {
		case yamlVersionKey:
			if versionNode != nil {
				return nil, yamlTableError(filename, kNode, "remove one of the two keys", "duplicate key %q", kNode.Value)
			}
			versionNode = vNode
		case yamlRowsKey:
			if rowsNode != nil {
				return nil, yamlTableError(filename, kNode, "remove one of the two keys", "duplicate key %q", kNode.Value)
			}
			rowsNode = vNode
		default:
			return nil, yamlTableError(filename, kNode, "remove the key; a table has only version and rows", "unknown top-level key %q (want %s and %s)", kNode.Value, yamlVersionKey, yamlRowsKey)
		}
	}
	if versionNode == nil {
		return nil, yamlTableError(filename, root, fmt.Sprintf("add %s: %d", yamlVersionKey, FormatVersion), "missing %s (want %d)", yamlVersionKey, FormatVersion)
	}
	if versionNode.Kind != yaml.ScalarNode || versionNode.Tag != "!!int" {
		return nil, yamlTableError(filename, versionNode, fmt.Sprintf("set %s: %d", yamlVersionKey, FormatVersion), "%s must be an integer (want %d)", yamlVersionKey, FormatVersion)
	}
	if v, err := strconv.Atoi(versionNode.Value); err != nil || v != FormatVersion {
		return nil, yamlTableError(filename, versionNode, fmt.Sprintf("set %s: %d", yamlVersionKey, FormatVersion), "unsupported %s %s (want %d)", yamlVersionKey, versionNode.Value, FormatVersion)
	}

	if rowsNode == nil || rowsNode.Tag == "!!null" {
		return nil, nil
	}
	if rowsNode.Kind != yaml.SequenceNode {
		return nil, yamlTableError(filename, rowsNode, "write rows as a list, each row starting with \"- \"", "%s must be a list of mappings", yamlRowsKey)
	}

	rows := make([]T, 0, len(rowsNode.Content))
	seen := make(map[int]string, len(plan.fields))
	primaryKeys := newKeyIndex(plan.key)
	aliasBudget := newYAMLAliasBudget()
	for i, item := range rowsNode.Content {
		rowNum := i + 1
		rowInAlias := item != nil && item.Kind == yaml.AliasNode
		node := resolveYAMLAlias(item, 0)
		if item != nil && node == nil {
			return nil, (&CellError{
				File:  filename,
				Row:   rowNum,
				Field: "<row>",
				Value: formatYAMLNode(item),
				Err:   errors.New("YAML alias nesting limit exceeded"),
			}).located(item.Line, item.Column, loaderr.Path(yamlRowsKey, i), "remove the cyclic YAML alias")
		}
		if err := aliasBudget.consume(rowInAlias); err != nil {
			return nil, (&CellError{
				File:  filename,
				Row:   rowNum,
				Field: "<row>",
				Value: formatYAMLNode(item),
				Err:   err,
			}).located(item.Line, item.Column, loaderr.Path(yamlRowsKey, i), "reduce YAML alias expansion in this table")
		}
		if node == nil || node.Kind != yaml.MappingNode {
			return nil, (&CellError{
				File:  filename,
				Row:   rowNum,
				Field: "<row>",
				Value: formatYAMLNode(node),
				Err:   errors.New("row must be a YAML mapping"),
			}).located(item.Line, item.Column, loaderr.Path(yamlRowsKey, i), "make each row a mapping of column names to values")
		}

		clear(seen)
		var elem T
		rv := reflect.ValueOf(&elem).Elem()
		keyNode := node
		for j := 0; j+1 < len(node.Content); j += 2 {
			rawK := node.Content[j]
			rawV := node.Content[j+1]
			kNode := resolveYAMLAlias(rawK, 0)
			if rawK != nil && kNode == nil {
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: "<key>",
					Value: formatYAMLNode(rawK),
					Err:   errors.New("YAML alias nesting limit exceeded"),
				}).located(rawK.Line, rawK.Column, loaderr.Path(yamlRowsKey, i), "remove the cyclic YAML alias")
			}
			vNode := resolveYAMLAlias(rawV, 0)
			if kNode == nil || kNode.Kind != yaml.ScalarNode {
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: "<key>",
					Value: formatYAMLNode(kNode),
					Err:   errors.New("row keys must be scalars"),
				}).located(rawK.Line, rawK.Column, loaderr.Path(yamlRowsKey, i), "name each column with a plain key")
			}
			if kNode.Tag == yamlMergeTag {
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: kNode.Value,
					Value: formatYAMLNode(vNode),
					Err:   errYAMLMergeKey,
				}).located(kNode.Line, kNode.Column, loaderr.Path(yamlRowsKey, i), "write each column in the row")
			}
			fieldName := kNode.Value
			if rawV != nil && vNode == nil {
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: fieldName,
					Value: formatYAMLNode(rawV),
					Err:   errors.New("YAML alias nesting limit exceeded"),
				}).located(rawV.Line, rawV.Column, loaderr.Path(yamlRowsKey, i, fieldName), "remove the cyclic YAML alias")
			}
			fb, ok := plan.lookup(fieldName)
			if !ok {
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: fieldName,
					Value: formatYAMLNode(vNode),
					Err:   ErrUnknownField,
				}).located(kNode.Line, kNode.Column, loaderr.Path(yamlRowsKey, i, fieldName), "remove the column or correct its name to one of the row type's columns")
			}
			if prev, dup := seen[fb.pos]; dup {
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: fieldName,
					Value: formatYAMLNode(vNode),
					Err:   fmt.Errorf("%w: also set as %q", ErrDuplicateField, prev),
				}).located(kNode.Line, kNode.Column, loaderr.Path(yamlRowsKey, i, fieldName), "set the column once in the row")
			}
			seen[fb.pos] = fieldName
			if plan.key != nil && fb.pos == plan.key.pos {
				keyNode = kNode
			}
			fv := rv.FieldByIndex(fb.index)
			valInAlias := rowInAlias || (rawV != nil && rawV.Kind == yaml.AliasNode)
			if err := assignFromYAMLNode(fv, vNode, 0, fb.exprVars, aliasBudget, valInAlias, false); err != nil {
				var cpe *cellPathError
				if errors.As(err, &cpe) {
					fullField := joinCellPath(fieldName, cpe.path)
					line, col := cpe.line, cpe.col
					if line == 0 {
						line, col = cellYAMLPos(kNode, vNode, cpe.err)
					}
					val := cpe.value
					if val == "" && cpe.err != nil && !errors.Is(cpe.err, ErrConstraint) {
						val = formatYAMLNode(vNode)
					}
					fix := cpe.fix
					if fix == "" {
						fix = fixCell(fb.typ)
					}
					return nil, (&CellError{
						File:  filename,
						Row:   rowNum,
						Field: fullField,
						Value: val,
						Err:   cpe.err,
					}).located(line, col, joinCellPath(loaderr.Path(yamlRowsKey, i), fullField), fix)
				}
				line, col := cellYAMLPos(kNode, vNode, err)
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: fieldName,
					Value: formatYAMLNode(vNode),
					Err:   err,
				}).located(line, col, loaderr.Path(yamlRowsKey, i, fieldName), fixCell(fb.typ))
			}
			if fix, err := checkFieldConstraints(fb, fv, formatYAMLNode(vNode)); err != nil {
				return nil, (&CellError{
					File:  filename,
					Row:   rowNum,
					Field: fieldName,
					Value: formatYAMLNode(vNode),
					Err:   err,
				}).located(kNode.Line, kNode.Column, loaderr.Path(yamlRowsKey, i, fieldName), fix)
			}
		}
		for _, fb := range plan.fields {
			// Single-side columns (server or client) may be absent in stripped builds;
			// required on those columns is checked against the canonical file by RowType/CheckFS.
			if fb.constraints.Required && fb.side == Both {
				if _, ok := seen[fb.pos]; !ok {
					return nil, (&CellError{
						File:  filename,
						Row:   rowNum,
						Field: fb.name,
						Value: "",
						Err:   missingRequiredError(fb.name),
					}).located(node.Line, node.Column, loaderr.Path(yamlRowsKey, i), fixRequired(fb.name))
				}
			}
		}
		if err := primaryKeys.add(filename, rowNum, rv); err != nil {
			field := loaderr.Path(yamlRowsKey, i)
			if keyNode != node {
				field = loaderr.Path(yamlRowsKey, i, keyNode.Value)
			}
			return nil, err.located(keyNode.Line, keyNode.Column, field, fixPrimaryKey)
		}
		yamlzero.Normalize(&elem)
		rows = append(rows, elem)
	}
	return rows, nil
}

// MarshalYAML encodes rows as a versioned YAML data table that LoadYAML reads back, SchemaComment on its first line.
//
// The output is deterministic: SchemaComment, version, then rows, each row writing every field of T in struct declaration order under its table tag, json tag or Go field name, with two-space indentation. Flat scalar lists are written inline ([a, b]), lists of structs, maps or nested lists are written in block style, structs and maps (with string or encoding.TextMarshaler keys sorted) are written inline when they fit on one line and in block style otherwise, a nil pointer as null, a time.Duration as its String form (such as 1.5s), and a value implementing encoding.TextMarshaler through MarshalText. A nil or empty list is written as [], and a nil or empty map as {}, which load back as empty. Non-finite floats, unsupported field types (interfaces, channels, functions, maps with non-text keys) and a struct type in which two fields share a column name are an error.
func MarshalYAML[T any](rows []T) ([]byte, error) {
	return MarshalYAMLSide(rows, Both)
}

// MarshalYAMLSide encodes rows as a canonical versioned YAML data table containing only the columns read by side, in struct declaration order.
//
// When side is Both, every column is written (matching MarshalYAML). When side is Client, columns tagged `server` are omitted; when side is Server, columns tagged `client` are omitted. The output is deterministic `version: 1` YAML that LoadYAML[T] loads back with any stripped columns left at their zero values.
func MarshalYAMLSide[T any](rows []T, side Side) ([]byte, error) {
	if !side.valid() {
		return nil, fmt.Errorf("datatable: invalid side %v", side)
	}
	var zero T
	plan, err := buildYAMLPlan(reflect.TypeOf(zero))
	if err != nil {
		return nil, err
	}
	var fields []fieldBinding
	for _, fb := range plan.fields {
		if side.Includes(fb.side) {
			fields = append(fields, fb)
		}
	}

	rowsNode := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	if len(rows) == 0 {
		rowsNode.Style = yaml.FlowStyle
	}
	primaryKeys := newKeyIndex(plan.key)
	for i := range rows {
		rv := reflect.ValueOf(&rows[i]).Elem()
		if err := primaryKeys.add("", i+1, rv); err != nil {
			return nil, err
		}
		rowNode := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		if len(fields) == 0 {
			rowNode.Style = yaml.FlowStyle
		}
		for _, fb := range fields {
			vNode, err := yamlNodeFromValue(rv.FieldByIndex(fb.index), 0, side)
			if err != nil {
				var cpe *cellPathError
				if errors.As(err, &cpe) {
					return nil, &CellError{
						Row:   i + 1,
						Field: joinCellPath(fb.name, cpe.path),
						Value: cpe.value,
						Err:   cpe.err,
					}
				}
				return nil, &CellError{
					Row:   i + 1,
					Field: fb.name,
					Value: fmt.Sprint(rv.FieldByIndex(fb.index).Interface()),
					Err:   err,
				}
			}
			rowNode.Content = append(rowNode.Content, yamlString(fb.name), vNode)
		}
		rowsNode.Content = append(rowsNode.Content, rowNode)
	}

	root := &yaml.Node{
		Kind: yaml.MappingNode,
		Tag:  "!!map",
		Content: []*yaml.Node{
			yamlString(yamlVersionKey), {Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(FormatVersion)},
			yamlString(yamlRowsKey), rowsNode,
		},
	}

	var buf bytes.Buffer
	buf.WriteString(SchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, fmt.Errorf("datatable: encode YAML: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("datatable: encode YAML: %w", err)
	}
	return buf.Bytes(), nil
}

// SaveYAML writes rows to path as a versioned YAML data table in the form MarshalYAML produces.
func SaveYAML[T any](path string, rows []T) error {
	return SaveYAMLSide(path, rows, Both)
}

// SaveYAMLSide writes rows to path as a canonical versioned YAML data table containing only the columns read by side.
func SaveYAMLSide[T any](path string, rows []T, side Side) error {
	data, err := MarshalYAMLSide(rows, side)
	if err != nil {
		return fmt.Errorf("datatable: %s: %w", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("datatable: write %q: %w", path, err)
	}
	return nil
}

func yamlString(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
}

func cellYAMLPos(kNode, vNode *yaml.Node, err error) (line, col int) {
	if kNode != nil {
		line, col = kNode.Line, kNode.Column
	}
	if vNode == nil || vNode.Line <= 0 {
		return line, col
	}
	var pe *expr.ParseError
	if errors.As(err, &pe) && pe.Pos > 0 {
		// Single-line scalar: advance column to the offending token inside the expression.
		if vNode.Kind == yaml.ScalarNode && !strings.ContainsRune(vNode.Value, '\n') {
			switch vNode.Style {
			case yaml.DoubleQuotedStyle, yaml.SingleQuotedStyle:
				return vNode.Line, vNode.Column + pe.Pos
			case 0:
				return vNode.Line, vNode.Column + pe.Pos - 1
			}
		}
		return vNode.Line, vNode.Column
	}
	if errors.Is(err, expr.ErrCostLimit) {
		return vNode.Line, vNode.Column
	}
	return line, col
}

const maxInlineYAMLWidth = 60

func applyMappingStyle(m *yaml.Node, depth int) {
	if len(m.Content) == 0 {
		m.Style = yaml.FlowStyle
		return
	}
	if canInlineMapping(m, depth) {
		m.Style = yaml.FlowStyle
	}
}

func canInlineMapping(m *yaml.Node, depth int) bool {
	if depth > 2 || len(m.Content) == 0 {
		return false
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		if k.Kind != yaml.ScalarNode || v.Kind != yaml.ScalarNode {
			return false
		}
		if strings.ContainsAny(k.Value, "\r\n") || strings.ContainsAny(v.Value, "\r\n") {
			return false
		}
	}
	probe := *m
	probe.Style = yaml.FlowStyle
	s, ok := formatInlineYAMLNode(&probe)
	return ok && len(s) <= maxInlineYAMLWidth
}

func validateEncodeType(t reflect.Type, seen map[reflect.Type]bool) error {
	return validateEncodeTypeVisited(t, make(map[reflect.Type]bool), seen)
}

func validateEncodeTypeVisited(t reflect.Type, active, seen map[reflect.Type]bool) error {
	if t == nil {
		return nil
	}
	if t == exprPtrType {
		return nil
	}
	if t.Kind() == reflect.Pointer {
		if isCyclicPointerType(t) {
			return fmt.Errorf("unsupported cyclic pointer type %s", t)
		}
		return validateEncodeTypeVisited(t.Elem(), active, seen)
	}
	if implementsTextMarshaler(t) {
		return nil
	}
	switch t.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return nil
	case reflect.Slice:
		if seen[t] || active[t] {
			return nil
		}
		active[t] = true
		err := validateEncodeTypeVisited(t.Elem(), active, seen)
		delete(active, t)
		if err == nil {
			seen[t] = true
		}
		return err
	case reflect.Map:
		if !isMapKeyEncodeType(t.Key()) {
			return fmt.Errorf("unsupported map key type %s", t.Key())
		}
		if seen[t] || active[t] {
			return nil
		}
		active[t] = true
		err := validateEncodeTypeVisited(t.Elem(), active, seen)
		delete(active, t)
		if err == nil {
			seen[t] = true
		}
		return err
	case reflect.Struct:
		if t == exprType {
			return fmt.Errorf("unsupported field type %s (use *expr.Expr)", t)
		}
		if implementsTextUnmarshaler(t) {
			return fmt.Errorf("unsupported field type %s: implements encoding.TextUnmarshaler without encoding.TextMarshaler", t)
		}
		if seen[t] || active[t] {
			return nil
		}
		active[t] = true
		plan, err := buildNestedYAMLPlan(t)
		if err != nil {
			delete(active, t)
			return err
		}
		for _, fb := range plan.fields {
			if err := validateEncodeTypeVisited(fb.typ, active, seen); err != nil {
				delete(active, t)
				return err
			}
		}
		delete(active, t)
		seen[t] = true
		return nil
	default:
		return fmt.Errorf("unsupported field type %s", t)
	}
}

func yamlNodeFromValue(fv reflect.Value, depth int, side Side) (*yaml.Node, error) {
	if depth > maxYAMLDepth {
		return nil, errors.New("YAML nesting limit exceeded")
	}
	if fv.Type() == exprPtrType {
		if fv.IsNil() {
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
		}
		e := fv.Interface().(*expr.Expr)
		if e.Source() == "" {
			return nil, errors.New("unparsed expression")
		}
		return yamlString(e.Source()), nil
	}
	if fv.Kind() == reflect.Pointer {
		if fv.IsNil() {
			if err := validateEncodeType(fv.Type(), make(map[reflect.Type]bool)); err != nil {
				return nil, err
			}
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
		}
		return yamlNodeFromValue(fv.Elem(), depth+1, side)
	}
	if tm, ok := asTextMarshaler(fv); ok {
		text, err := tm.MarshalText()
		if err != nil {
			return nil, err
		}
		return yamlString(string(text)), nil
	}
	switch fv.Kind() {
	case reflect.Slice:
		if err := validateEncodeType(fv.Type().Elem(), make(map[reflect.Type]bool)); err != nil {
			return nil, err
		}
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		structured := isStructuredElement(fv.Type().Elem())
		hasCompound := false
		for i := range fv.Len() {
			child, err := yamlNodeFromValue(fv.Index(i), depth+1, side)
			if err != nil {
				if structured {
					return nil, wrapCellPathError(loaderr.Path(i), fmt.Sprint(fv.Index(i).Interface()), 0, 0, "", err)
				}
				return nil, fmt.Errorf("element %d: %w", i, err)
			}
			if child.Kind == yaml.MappingNode || child.Kind == yaml.SequenceNode {
				hasCompound = true
			}
			seq.Content = append(seq.Content, child)
		}
		if len(seq.Content) == 0 || !hasCompound {
			seq.Style = yaml.FlowStyle
		}
		return seq, nil
	case reflect.Struct:
		if fv.Type() == exprType {
			return nil, fmt.Errorf("unsupported field type %s (use *expr.Expr)", fv.Type())
		}
		if implementsTextUnmarshaler(fv.Type()) {
			return nil, fmt.Errorf("unsupported field type %s: implements encoding.TextUnmarshaler without encoding.TextMarshaler", fv.Type())
		}
		plan, err := buildNestedYAMLPlan(fv.Type())
		if err != nil {
			return nil, err
		}
		m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for _, fb := range plan.fields {
			if !side.Includes(fb.side) {
				continue
			}
			subFV := fv.FieldByIndex(fb.index)
			child, err := yamlNodeFromValue(subFV, depth+1, side)
			if err != nil {
				return nil, wrapCellPathError(loaderr.Path(fb.name), fmt.Sprint(subFV.Interface()), 0, 0, "", err)
			}
			m.Content = append(m.Content, yamlString(fb.name), child)
		}
		applyMappingStyle(m, depth)
		return m, nil
	case reflect.Map:
		kt := fv.Type().Key()
		if !isMapKeyEncodeType(kt) {
			return nil, fmt.Errorf("unsupported map key type %s", kt)
		}
		if err := validateEncodeType(fv.Type().Elem(), make(map[reflect.Type]bool)); err != nil {
			return nil, err
		}
		m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		if fv.Len() == 0 {
			m.Style = yaml.FlowStyle
			return m, nil
		}
		type mapEntry struct {
			key string
			val reflect.Value
		}
		entries := make([]mapEntry, 0, fv.Len())
		iter := fv.MapRange()
		for iter.Next() {
			k := iter.Key()
			var keyStr string
			if tm, ok := asTextMarshaler(k); ok {
				b, err := tm.MarshalText()
				if err != nil {
					return nil, err
				}
				keyStr = string(b)
			} else {
				keyStr = k.String()
			}
			entries = append(entries, mapEntry{key: keyStr, val: iter.Value()})
		}
		slices.SortFunc(entries, func(a, b mapEntry) int {
			return cmp.Compare(a.key, b.key)
		})
		for i, entry := range entries {
			if i > 0 && entries[i-1].key == entry.key {
				return nil, wrapCellPathError(loaderr.Path(entry.key), entry.key, 0, 0, "", fmt.Errorf("%w: duplicate marshaled map key %q", ErrDuplicateField, entry.key))
			}
			child, err := yamlNodeFromValue(entry.val, depth+1, side)
			if err != nil {
				return nil, wrapCellPathError(loaderr.Path(entry.key), fmt.Sprint(entry.val.Interface()), 0, 0, "", err)
			}
			m.Content = append(m.Content, yamlString(entry.key), child)
		}
		applyMappingStyle(m, depth)
		return m, nil
	case reflect.String:
		return yamlString(fv.String()), nil
	case reflect.Bool:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(fv.Bool())}, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if fv.Type() == durationType {
			return yamlString(time.Duration(fv.Int()).String()), nil
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatInt(fv.Int(), 10)}, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatUint(fv.Uint(), 10)}, nil
	case reflect.Float32, reflect.Float64:
		f := fv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("non-finite %s value %v", fv.Type(), f)
		}
		if f == 0 {
			f = 0
		}
		// Untagged so an integral value such as 3 is written plain rather than as "!!float 3"; LoadYAML parses it by the field's type.
		return &yaml.Node{Kind: yaml.ScalarNode, Value: strconv.FormatFloat(f, 'g', -1, fv.Type().Bits())}, nil
	default:
		return nil, fmt.Errorf("unsupported field type %s", fv.Type())
	}
}
