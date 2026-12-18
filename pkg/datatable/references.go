package datatable

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// ErrDanglingReference is the error a CellError wraps when a referenced key is
// missing from the candidate snapshot.
var ErrDanglingReference = errors.New("unknown referenced key")

func referenceType(typ reflect.Type) reflect.Type {
	if typ.Kind() == reflect.Slice {
		return typ.Elem()
	}
	return typ
}

type refFieldSpec struct {
	column string
	ref    string
	typ    reflect.Type
}

func collectTypeRefs(t reflect.Type) []refFieldSpec {
	var out []refFieldSpec
	collectTypeRefsVisited(t, "", make(map[reflect.Type]bool), &out)
	return out
}

func collectTypeRefsVisited(t reflect.Type, prefix string, seen map[reflect.Type]bool, out *[]refFieldSpec) {
	for t != nil {
		if t == exprPtrType || t == exprType || implementsTextUnmarshaler(t) || implementsTextMarshaler(t) {
			return
		}
		if seen[t] {
			return
		}
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
			seen[t] = true
			t = t.Elem()
		case reflect.Struct:
			seen[t] = true
			plan, err := buildStructPlan(t)
			if err != nil {
				return
			}
			for _, fb := range plan.fields {
				colPath := joinCellPath(prefix, loaderr.Path(fb.name))
				if fb.ref != "" {
					*out = append(*out, refFieldSpec{
						column: colPath,
						ref:    fb.ref,
						typ:    fb.typ,
					})
				}
				collectTypeRefsVisited(fb.typ, colPath, seen, out)
			}
			return
		default:
			return
		}
	}
}

func hasTypeTextKeys(t reflect.Type) bool {
	return hasTypeTextKeysVisited(t, make(map[reflect.Type]bool))
}

func hasTypeTextKeysVisited(t reflect.Type, seen map[reflect.Type]bool) bool {
	for t != nil {
		if t == exprPtrType || t == exprType || implementsTextUnmarshaler(t) || implementsTextMarshaler(t) {
			return false
		}
		if seen[t] {
			return false
		}
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
			seen[t] = true
			t = t.Elem()
		case reflect.Struct:
			seen[t] = true
			plan, err := buildStructPlan(t)
			if err != nil {
				return false
			}
			if len(plan.textKeys) > 0 {
				return true
			}
			for _, fb := range plan.fields {
				if hasTypeTextKeysVisited(fb.typ, seen) {
					return true
				}
			}
			return false
		default:
			return false
		}
	}
	return false
}

func checkValueRefs(file string, row int, fieldPath string, rv reflect.Value, lookupTarget func(refTable string) (keyIndex, bool), depth int) *CellError {
	if !rv.IsValid() || depth > maxYAMLDepth {
		return nil
	}
	if rv.Type() == exprPtrType || rv.Type() == exprType || implementsTextUnmarshaler(rv.Type()) || implementsTextMarshaler(rv.Type()) {
		return nil
	}
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		return checkValueRefs(file, row, fieldPath, rv.Elem(), lookupTarget, depth+1)
	case reflect.Slice:
		for i := range rv.Len() {
			elemPath := joinCellPath(fieldPath, loaderr.Path(i))
			if ce := checkValueRefs(file, row, elemPath, rv.Index(i), lookupTarget, depth+1); ce != nil {
				return ce
			}
		}
		return nil
	case reflect.Map:
		if rv.Len() == 0 {
			return nil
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
			entryPath := joinCellPath(fieldPath, loaderr.Path(e.key))
			if ce := checkValueRefs(file, row, entryPath, e.val, lookupTarget, depth+1); ce != nil {
				return ce
			}
		}
		return nil
	case reflect.Struct:
		plan, err := buildStructPlan(rv.Type())
		if err != nil {
			return nil
		}
		for _, fb := range plan.fields {
			subPath := joinCellPath(fieldPath, loaderr.Path(fb.name))
			subVal := rv.FieldByIndex(fb.index)
			if fb.ref != "" {
				if target, ok := lookupTarget(fb.ref); ok {
					if ce := checkRefValue(file, row, subPath, fb.ref, subVal, target); ce != nil {
						return ce
					}
				}
			}
			if ce := checkValueRefs(file, row, subPath, subVal, lookupTarget, depth+1); ce != nil {
				return ce
			}
		}
		return nil
	default:
		return nil
	}
}

func (source tableSource) checkReferences(snapshot *Snapshot) error {
	for _, spec := range source.refs {
		target := snapshot.tables[spec.ref].keys
		if target.field == nil {
			return fmt.Errorf("datatable: %q column %q references %q, which needs a registered primary key", source.name, spec.column, spec.ref)
		}
		if typ := referenceType(spec.typ); typ != target.field.typ {
			return fmt.Errorf("datatable: %q column %q references %q with Go type %v, want %v", source.name, spec.column, spec.ref, typ, target.field.typ)
		}
	}
	if len(source.refs) == 0 {
		return nil
	}
	lookupTarget := func(refTable string) (keyIndex, bool) {
		return snapshot.tables[refTable].keys, true
	}
	rows := reflect.ValueOf(snapshot.tables[source.name].rows)
	for row := range rows.Len() {
		if ce := checkValueRefs(source.path, row, "", rows.Index(row), lookupTarget, 0); ce != nil {
			return ce
		}
	}
	return nil
}
