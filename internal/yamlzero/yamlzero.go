// Package yamlzero normalizes IEEE 754 negative zero (-0.0) floats to positive
// zero (0.0) in Go values decoded from or encoded to YAML.
//
// go.yaml.in/yaml/v3 formats a negative zero float as the plain scalar "-0",
// which YAML reads back as the integer 0, causing the next save to rewrite the
// field as "0". Normalizing on parse keeps parsed values free of negative zero
// in memory, and cleaning on encode guarantees idempotent round trips without
// mutating caller-owned values.
package yamlzero

import (
	"math"
	"reflect"
	"sync"
)

const maxDepth = 128

type fieldPlan struct {
	index int
	plan  *typePlan
}

type typePlan struct {
	kind     reflect.Kind
	canFloat bool
	elem     *typePlan
	fields   []fieldPlan
}

var (
	planCache   sync.Map // reflect.Type -> *typePlan
	planBuildMu sync.Mutex
)

func getTypePlan(rt reflect.Type) *typePlan {
	if p, ok := planCache.Load(rt); ok {
		return p.(*typePlan)
	}
	planBuildMu.Lock()
	defer planBuildMu.Unlock()
	if p, ok := planCache.Load(rt); ok {
		return p.(*typePlan)
	}
	building := make(map[reflect.Type]*typePlan)
	var visit func(t reflect.Type) *typePlan
	visit = func(t reflect.Type) *typePlan {
		if p, ok := planCache.Load(t); ok {
			return p.(*typePlan)
		}
		if p, ok := building[t]; ok {
			return p
		}
		p := &typePlan{kind: t.Kind()}
		building[t] = p
		switch t.Kind() {
		case reflect.Float32, reflect.Float64, reflect.Interface:
			p.canFloat = true
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			p.elem = visit(t.Elem())
			p.canFloat = p.elem.canFloat
		case reflect.Struct:
			n := t.NumField()
			fields := make([]fieldPlan, 0, n)
			for i := range n {
				sf := t.Field(i)
				if !sf.IsExported() && !sf.Anonymous {
					continue
				}
				fp := visit(sf.Type)
				fields = append(fields, fieldPlan{index: i, plan: fp})
			}
			p.fields = fields
		}
		return p
	}
	root := visit(rt)

	// Propagate canFloat through recursive/cyclic type references to a fixed point.
	for changed := true; changed; {
		changed = false
		for _, p := range building {
			if p.canFloat {
				continue
			}
			switch p.kind {
			case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
				if p.elem != nil && p.elem.canFloat {
					p.canFloat = true
					changed = true
				}
			case reflect.Struct:
				for _, fp := range p.fields {
					if fp.plan.canFloat {
						p.canFloat = true
						changed = true
						break
					}
				}
			}
		}
	}

	// Compact struct field lists to only fields that can contain a float.
	for _, p := range building {
		if p.kind == reflect.Struct && len(p.fields) > 0 {
			kept := p.fields[:0]
			for _, fp := range p.fields {
				if fp.plan.canFloat {
					kept = append(kept, fp)
				}
			}
			if len(kept) == 0 {
				p.fields = nil
			} else {
				p.fields = kept[:len(kept):len(kept)]
			}
		}
	}

	for t, p := range building {
		planCache.Store(t, p)
	}
	return root
}

// Has reports whether v contains any reachable float32 or float64 negative zero.
// It never mutates v and does not allocate when inspecting structs, pointers,
// slices, arrays, or interfaces.
func Has(v any) bool {
	if v == nil {
		return false
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return false
	}
	return hasWithPlan(rv, getTypePlan(rv.Type()), 0)
}

// Normalize replaces every reachable negative zero float32 and float64 in v
// with positive zero in place. Pass a pointer (or a slice/map) to mutate
// top-level values. When no negative zero is present in maps or interfaces,
// Normalize does not allocate.
func Normalize(v any) {
	if v == nil {
		return
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return
	}
	normalizeWithPlan(rv, getTypePlan(rv.Type()), 0)
}

// Clean returns v unchanged when it contains no negative zero float32 or
// float64. Otherwise it returns a copy along the paths containing negative
// zero with every negative zero replaced by positive zero, without mutating v.
func Clean[T any](v T) T {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return v
	}
	p := getTypePlan(rv.Type())
	if !hasWithPlan(rv, p, 0) {
		return v
	}
	return clean(rv, 0).Interface().(T)
}

func isNegZero(f float64) bool {
	return f == 0 && math.Signbit(f)
}

func has(rv reflect.Value, depth int) bool {
	if !rv.IsValid() || depth > maxDepth {
		return false
	}
	return hasWithPlan(rv, getTypePlan(rv.Type()), depth)
}

func hasWithPlan(rv reflect.Value, p *typePlan, depth int) bool {
	if !p.canFloat || depth > maxDepth {
		return false
	}
	switch p.kind {
	case reflect.Float32, reflect.Float64:
		return isNegZero(rv.Float())
	case reflect.Pointer:
		if rv.IsNil() {
			return false
		}
		return hasWithPlan(rv.Elem(), p.elem, depth+1)
	case reflect.Interface:
		if rv.IsNil() {
			return false
		}
		elem := rv.Elem()
		return hasWithPlan(elem, getTypePlan(elem.Type()), depth+1)
	case reflect.Struct:
		for i := range p.fields {
			fp := p.fields[i]
			f := rv.Field(fp.index)
			switch fp.plan.kind {
			case reflect.Float32, reflect.Float64:
				if isNegZero(f.Float()) {
					return true
				}
			case reflect.Pointer:
				if !f.IsNil() && hasWithPlan(f.Elem(), fp.plan.elem, depth+2) {
					return true
				}
			case reflect.Slice:
				if f.Len() > 0 && hasWithPlan(f, fp.plan, depth+1) {
					return true
				}
			case reflect.Map:
				if f.Len() > 0 && hasWithPlan(f, fp.plan, depth+1) {
					return true
				}
			default:
				if hasWithPlan(f, fp.plan, depth+1) {
					return true
				}
			}
		}
	case reflect.Slice:
		n := rv.Len()
		if n == 0 {
			return false
		}
		ep := p.elem
		if ep.kind == reflect.Float32 || ep.kind == reflect.Float64 {
			for i := range n {
				if isNegZero(rv.Index(i).Float()) {
					return true
				}
			}
			return false
		}
		for i := range n {
			if hasWithPlan(rv.Index(i), ep, depth+1) {
				return true
			}
		}
	case reflect.Array:
		n := rv.Len()
		ep := p.elem
		if ep.kind == reflect.Float32 || ep.kind == reflect.Float64 {
			for i := range n {
				if isNegZero(rv.Index(i).Float()) {
					return true
				}
			}
			return false
		}
		for i := range n {
			if hasWithPlan(rv.Index(i), ep, depth+1) {
				return true
			}
		}
	case reflect.Map:
		if rv.Len() == 0 {
			return false
		}
		ep := p.elem
		iter := rv.MapRange()
		for iter.Next() {
			if hasWithPlan(iter.Value(), ep, depth+1) {
				return true
			}
		}
	}
	return false
}

func normalizeWithPlan(rv reflect.Value, p *typePlan, depth int) {
	if !p.canFloat || depth > maxDepth {
		return
	}
	switch p.kind {
	case reflect.Float32, reflect.Float64:
		if rv.CanSet() && isNegZero(rv.Float()) {
			rv.SetFloat(0)
		}
	case reflect.Pointer:
		if !rv.IsNil() {
			normalizeWithPlan(rv.Elem(), p.elem, depth+1)
		}
	case reflect.Interface:
		if rv.IsNil() {
			return
		}
		elem := rv.Elem()
		ep := getTypePlan(elem.Type())
		if !ep.canFloat {
			return
		}
		switch ep.kind {
		case reflect.Float32, reflect.Float64:
			if rv.CanSet() && isNegZero(elem.Float()) {
				rv.Set(reflect.Zero(elem.Type()))
			}
		case reflect.Pointer, reflect.Slice, reflect.Map:
			normalizeWithPlan(elem, ep, depth+1)
		case reflect.Struct, reflect.Array:
			if rv.CanSet() && hasWithPlan(elem, ep, depth+1) {
				cp := reflect.New(elem.Type()).Elem()
				cp.Set(elem)
				normalizeWithPlan(cp, ep, depth+1)
				rv.Set(cp)
			}
		}
	case reflect.Struct:
		for i := range p.fields {
			fp := p.fields[i]
			f := rv.Field(fp.index)
			switch fp.plan.kind {
			case reflect.Float32, reflect.Float64:
				if f.CanSet() && isNegZero(f.Float()) {
					f.SetFloat(0)
				}
			case reflect.Pointer:
				if !f.IsNil() {
					normalizeWithPlan(f.Elem(), fp.plan.elem, depth+2)
				}
			case reflect.Slice, reflect.Map:
				if f.Len() > 0 {
					normalizeWithPlan(f, fp.plan, depth+1)
				}
			default:
				normalizeWithPlan(f, fp.plan, depth+1)
			}
		}
	case reflect.Slice:
		n := rv.Len()
		if n == 0 {
			return
		}
		ep := p.elem
		if ep.kind == reflect.Float32 || ep.kind == reflect.Float64 {
			for i := range n {
				elem := rv.Index(i)
				if elem.CanSet() && isNegZero(elem.Float()) {
					elem.SetFloat(0)
				}
			}
			return
		}
		for i := range n {
			normalizeWithPlan(rv.Index(i), ep, depth+1)
		}
	case reflect.Array:
		n := rv.Len()
		ep := p.elem
		if ep.kind == reflect.Float32 || ep.kind == reflect.Float64 {
			for i := range n {
				elem := rv.Index(i)
				if elem.CanSet() && isNegZero(elem.Float()) {
					elem.SetFloat(0)
				}
			}
			return
		}
		for i := range n {
			normalizeWithPlan(rv.Index(i), ep, depth+1)
		}
	case reflect.Map:
		if rv.Len() == 0 {
			return
		}
		ep := p.elem
		iter := rv.MapRange()
		for iter.Next() {
			val := iter.Value()
			switch ep.kind {
			case reflect.Float32, reflect.Float64:
				if isNegZero(val.Float()) {
					rv.SetMapIndex(iter.Key(), reflect.Zero(val.Type()))
				}
			case reflect.Pointer, reflect.Slice, reflect.Map:
				normalizeWithPlan(val, ep, depth+1)
			case reflect.Struct, reflect.Array:
				if hasWithPlan(val, ep, depth+1) {
					cp := reflect.New(val.Type()).Elem()
					cp.Set(val)
					normalizeWithPlan(cp, ep, depth+1)
					rv.SetMapIndex(iter.Key(), cp)
				}
			case reflect.Interface:
				if !val.IsNil() && hasWithPlan(val, ep, depth+1) {
					rv.SetMapIndex(iter.Key(), clean(val, depth+1))
				}
			}
		}
	}
}

func clean(rv reflect.Value, depth int) reflect.Value {
	if !rv.IsValid() || depth > maxDepth || !has(rv, depth) {
		return rv
	}
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		return reflect.Zero(rv.Type())
	case reflect.Pointer:
		dst := reflect.New(rv.Type().Elem())
		dst.Elem().Set(clean(rv.Elem(), depth+1))
		return dst
	case reflect.Interface:
		return clean(rv.Elem(), depth+1)
	case reflect.Struct:
		dst := reflect.New(rv.Type()).Elem()
		dst.Set(rv)
		rt := rv.Type()
		p := getTypePlan(rt)
		for _, fp := range p.fields {
			i := fp.index
			f := rv.Field(i)
			if hasWithPlan(f, fp.plan, depth+1) {
				dstField := dst.Field(i)
				if dstField.CanSet() {
					dstField.Set(clean(f, depth+1))
				} else if rt.Field(i).Anonymous && f.Kind() == reflect.Struct {
					// Embedded unexported struct: descend into its exported fields.
					cleanEmbeddedStruct(dstField, f, depth+1)
				}
			}
		}
		return dst
	case reflect.Array:
		dst := reflect.New(rv.Type()).Elem()
		dst.Set(rv)
		ep := getTypePlan(rv.Type().Elem())
		for i := range rv.Len() {
			elem := rv.Index(i)
			if hasWithPlan(elem, ep, depth+1) {
				dst.Index(i).Set(clean(elem, depth+1))
			}
		}
		return dst
	case reflect.Slice:
		dst := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		reflect.Copy(dst, rv)
		ep := getTypePlan(rv.Type().Elem())
		for i := range rv.Len() {
			elem := rv.Index(i)
			if hasWithPlan(elem, ep, depth+1) {
				dst.Index(i).Set(clean(elem, depth+1))
			}
		}
		return dst
	case reflect.Map:
		dst := reflect.MakeMapWithSize(rv.Type(), rv.Len())
		ep := getTypePlan(rv.Type().Elem())
		iter := rv.MapRange()
		for iter.Next() {
			val := iter.Value()
			if hasWithPlan(val, ep, depth+1) {
				val = clean(val, depth+1)
			}
			dst.SetMapIndex(iter.Key(), val)
		}
		return dst
	default:
		return rv
	}
}

func cleanEmbeddedStruct(dst, src reflect.Value, depth int) {
	if depth > maxDepth {
		return
	}
	rt := src.Type()
	p := getTypePlan(rt)
	for _, fp := range p.fields {
		i := fp.index
		f := src.Field(i)
		if hasWithPlan(f, fp.plan, depth+1) {
			df := dst.Field(i)
			if df.CanSet() {
				df.Set(clean(f, depth+1))
			} else if rt.Field(i).Anonymous && f.Kind() == reflect.Struct {
				cleanEmbeddedStruct(df, f, depth+1)
			}
		}
	}
}
