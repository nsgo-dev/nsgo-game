package datatable

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
)

// ErrDuplicateKey is the error a CellError wraps when two rows share a primary key.
var ErrDuplicateKey = errors.New("duplicate primary key")

const fixPrimaryKey = "give each row a distinct primary key"

type tableOptions struct {
	key      bool
	ref      string
	textKey  bool
	isExpr   bool
	exprVars map[string]expr.Kind
	side     Side
	sideSet  bool
}

func parseTableOptions(f reflect.StructField) (tableOptions, error) {
	var options tableOptions
	_, raw, hasOptions := strings.Cut(f.Tag.Get("table"), ",")
	if !hasOptions {
		return options, nil
	}
	for part := range strings.SplitSeq(raw, ",") {
		option := strings.TrimSpace(part)
		name, reference := strings.CutPrefix(option, "ref=")
		varsSpec, hasVars := strings.CutPrefix(option, "vars=")
		switch {
		case option == "key":
			if options.key {
				return options, errors.New("repeated key option")
			}
			if !keyType(f.Type) {
				return options, fmt.Errorf("primary key must be a string or integer, got %s", f.Type)
			}
			options.key = true
		case reference:
			if options.ref != "" || strings.TrimSpace(name) == "" {
				return options, errors.New("ref requires a single nonempty table name")
			}
			if !keyType(referenceType(f.Type)) {
				return options, fmt.Errorf("reference must be a string, integer, or slice of those, got %s", f.Type)
			}
			options.ref = strings.TrimSpace(name)
		case option == "textkey":
			if options.textKey {
				return options, errors.New("repeated textkey option")
			}
			if !isTextKeyFieldType(f.Type) {
				return options, fmt.Errorf("textkey option requires string or []string, got %s", f.Type)
			}
			options.textKey = true
		case option == "expr":
			if options.isExpr {
				return options, errors.New("repeated expr option")
			}
			if !isExprFieldType(f.Type) {
				return options, fmt.Errorf("expr option requires *expr.Expr or []*expr.Expr, got %s", f.Type)
			}
			options.isExpr = true
		case hasVars:
			if options.exprVars != nil {
				return options, errors.New("repeated vars option")
			}
			if !isExprFieldType(f.Type) {
				return options, fmt.Errorf("vars option requires *expr.Expr or []*expr.Expr, got %s", f.Type)
			}
			parsed, err := parseExprVarsOption(varsSpec)
			if err != nil {
				return options, err
			}
			options.exprVars = parsed
		case option == "server":
			if options.sideSet {
				if options.side == Server {
					return options, errors.New("repeated server option")
				}
				return options, errors.New("server and client options cannot both be set")
			}
			options.side = Server
			options.sideSet = true
		case option == "client":
			if options.sideSet {
				if options.side == Client {
					return options, errors.New("repeated client option")
				}
				return options, errors.New("server and client options cannot both be set")
			}
			options.side = Client
			options.sideSet = true
		default:
			return options, fmt.Errorf("unknown table tag options %q", option)
		}
	}
	if options.key && options.side != Both {
		return options, errors.New("primary key column cannot be restricted to server or client")
	}
	return options, nil
}

func isTextKeyFieldType(t reflect.Type) bool {
	if t.Kind() == reflect.String {
		return true
	}
	return t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.String
}

func isExprFieldType(t reflect.Type) bool {
	if t == exprPtrType {
		return true
	}
	return t.Kind() == reflect.Slice && t.Elem() == exprPtrType
}

func parseExprVarsOption(spec string) (map[string]expr.Kind, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, errors.New("vars requires at least one variable name")
	}
	vars := make(map[string]expr.Kind)
	for entry := range strings.SplitSeq(spec, "|") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return nil, errors.New("vars contains an empty variable name")
		}
		name, kindStr, hasKind := strings.Cut(entry, ":")
		name = strings.TrimSpace(name)
		if !isValidExprVarName(name) {
			return nil, fmt.Errorf("invalid expression variable name %q", name)
		}
		kind := expr.KindNumber
		if hasKind {
			switch strings.TrimSpace(kindStr) {
			case "number":
				kind = expr.KindNumber
			case "bool":
				kind = expr.KindBool
			case "string":
				kind = expr.KindString
			default:
				return nil, fmt.Errorf("unknown expression variable kind %q for %q (want number, bool, or string)", strings.TrimSpace(kindStr), name)
			}
		}
		if _, dup := vars[name]; dup {
			return nil, fmt.Errorf("duplicate expression variable %q", name)
		}
		vars[name] = kind
	}
	return vars, nil
}

func isValidExprVarName(s string) bool {
	if s == "" || s == "true" || s == "false" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 {
			if c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
				return false
			}
			continue
		}
		if c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		if c == '.' && i+1 < len(s) {
			next := s[i+1]
			if next == '_' || (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z') || (next >= '0' && next <= '9') {
				continue
			}
		}
		return false
	}
	return true
}

func keyType(typ reflect.Type) bool {
	switch typ.Kind() {
	case reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	default:
		return false
	}
}

type keyIndex struct {
	field *fieldBinding
	rows  map[any]int
}

func newKeyIndex(field *fieldBinding) keyIndex {
	if field == nil {
		return keyIndex{}
	}
	return keyIndex{field: field, rows: make(map[any]int)}
}

func (k keyIndex) add(filename string, row int, value reflect.Value) *CellError {
	if k.field == nil {
		return nil
	}
	return k.addKey(filename, row, value.FieldByIndex(k.field.index).Interface())
}

func (k keyIndex) addKey(filename string, row int, key any) *CellError {
	if first, exists := k.rows[key]; exists {
		return &CellError{
			File: filename, Row: row, Field: k.field.name, Value: fmt.Sprint(key),
			Err: fmt.Errorf("%w: first used on row %d", ErrDuplicateKey, first+1),
		}
	}
	k.rows[key] = row - 1
	return nil
}

func (k keyIndex) lookup(key any) (int, bool) {
	if k.field == nil || reflect.TypeOf(key) != k.field.typ {
		return 0, false
	}
	i, ok := k.rows[key]
	return i, ok
}

func indexRows[T any](field *fieldBinding, rows []T) keyIndex {
	index := newKeyIndex(field)
	if field != nil {
		for i := range rows {
			// The loaders already checked uniqueness.
			index.rows[reflect.ValueOf(&rows[i]).Elem().FieldByIndex(field.index).Interface()] = i
		}
	}
	return index
}
