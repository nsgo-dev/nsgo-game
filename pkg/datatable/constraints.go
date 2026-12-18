package datatable

import (
	"encoding"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
)

// ErrConstraint is the error a CellError wraps when a cell or row violates a
// `schema` struct tag constraint such as required, const, enum, minimum,
// maximum, exclusiveMinimum, exclusiveMaximum, minLength, minItems, or maxItems.
var ErrConstraint = errors.New("constraint violation")

var (
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	textMarshalerType   = reflect.TypeFor[encoding.TextMarshaler]()
)

func implementsTextUnmarshaler(t reflect.Type) bool {
	if t == nil || t.Kind() == reflect.Interface {
		return false
	}
	if t.Implements(textUnmarshalerType) {
		return true
	}
	return t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(textUnmarshalerType)
}

func implementsTextMarshaler(t reflect.Type) bool {
	if t == nil || t.Kind() == reflect.Interface {
		return false
	}
	if t.Implements(textMarshalerType) {
		return true
	}
	return t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(textMarshalerType)
}

func asTextMarshaler(fv reflect.Value) (encoding.TextMarshaler, bool) {
	if !fv.IsValid() {
		return nil, false
	}
	if fv.Type().Implements(textMarshalerType) {
		if fv.Kind() == reflect.Pointer && fv.IsNil() {
			return nil, false
		}
		if tm, ok := fv.Interface().(encoding.TextMarshaler); ok {
			return tm, true
		}
	}
	if fv.Kind() != reflect.Pointer && reflect.PointerTo(fv.Type()).Implements(textMarshalerType) {
		if fv.CanAddr() {
			if tm, ok := fv.Addr().Interface().(encoding.TextMarshaler); ok {
				return tm, true
			}
		}
		cp := reflect.New(fv.Type())
		cp.Elem().Set(fv)
		if tm, ok := cp.Interface().(encoding.TextMarshaler); ok {
			return tm, true
		}
	}
	return nil, false
}

func unmarshalText(fv reflect.Value, raw string) error {
	if fv.CanAddr() && fv.Addr().Type().Implements(textUnmarshalerType) {
		return fv.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(raw))
	}
	if fv.Type().Implements(textUnmarshalerType) {
		return fv.Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(raw))
	}
	return fmt.Errorf("type %s does not implement encoding.TextUnmarshaler", fv.Type())
}

func missingRequiredError(field string) error {
	return fmt.Errorf("%w: missing required column %q", ErrConstraint, field)
}

func fixRequired(field string) string {
	return fmt.Sprintf("add required column %q to this row", field)
}

func fixRequiredCSV(field string) string {
	return fmt.Sprintf("add required column %q to the CSV header and fill it in each row", field)
}

func (fb fieldBinding) hasValueConstraints() bool {
	tag := fb.constraints
	return tag.Const != nil ||
		len(tag.Enum) > 0 ||
		tag.Minimum != nil ||
		tag.Maximum != nil ||
		tag.ExclusiveMinimum != nil ||
		tag.ExclusiveMaximum != nil ||
		tag.MinLength != nil ||
		tag.MinItems != nil ||
		tag.MaxItems != nil
}

// checkFieldConstraints verifies the decoded field value fv against fb's `schema`
// tag constraints. On violation it returns a human-readable fix and an error
// wrapping ErrConstraint.
func checkFieldConstraints(fb fieldBinding, fv reflect.Value, rawText string) (string, error) {
	if !fb.hasValueConstraints() {
		return "", nil
	}
	for fv.Kind() == reflect.Pointer {
		if fv.IsNil() {
			return "", nil
		}
		fv = fv.Elem()
	}

	tag := fb.constraints
	isText := implementsTextMarshaler(fv.Type()) || implementsTextUnmarshaler(fv.Type())
	var textVal string
	if fv.Type() == exprType {
		isText = true
		if fv.CanAddr() {
			textVal = fv.Addr().Interface().(*expr.Expr).Source()
		} else {
			cp := reflect.New(exprType)
			cp.Elem().Set(fv)
			textVal = cp.Interface().(*expr.Expr).Source()
		}
	} else if isText {
		if tm, ok := asTextMarshaler(fv); ok {
			b, err := tm.MarshalText()
			if err != nil {
				return fixCell(fb.typ), fmt.Errorf("%w: marshal text: %v", ErrConstraint, err)
			}
			textVal = string(b)
		} else if fv.Kind() == reflect.String {
			textVal = fv.String()
		} else {
			textVal = rawText
		}
	}

	if tag.Const != nil && !fieldValueEquals(fv, isText, textVal, tag.Const) {
		want := describeConstraintValue(tag.Const)
		got := describeFieldValue(fv, isText, textVal)
		return fmt.Sprintf("set %q to %s", fb.name, want),
			fmt.Errorf("%w: %s is not the allowed value %s", ErrConstraint, got, want)
	}

	if len(tag.Enum) > 0 {
		matched := false
		for _, item := range tag.Enum {
			if fieldValueEquals(fv, isText, textVal, item) {
				matched = true
				break
			}
		}
		if !matched {
			allowed := make([]string, len(tag.Enum))
			for i, item := range tag.Enum {
				allowed[i] = describeConstraintValue(item)
			}
			list := strings.Join(allowed, ", ")
			got := describeFieldValue(fv, isText, textVal)
			return fmt.Sprintf("set %q to one of %s", fb.name, list),
				fmt.Errorf("%w: %s is not one of %s", ErrConstraint, got, list)
		}
	}

	if !isText {
		if n, ok := fieldNumber(fv); ok {
			isF32 := fv.Kind() == reflect.Float32
			if tag.Minimum != nil && lessThanBound(n, *tag.Minimum, isF32) {
				b := formatConstraintNumber(*tag.Minimum)
				return fmt.Sprintf("set %q to at least %s", fb.name, b),
					fmt.Errorf("%w: %s is less than minimum %s", ErrConstraint, formatConstraintNumber(n), b)
			}
			if tag.ExclusiveMinimum != nil && lessOrEqualBound(n, *tag.ExclusiveMinimum, isF32) {
				b := formatConstraintNumber(*tag.ExclusiveMinimum)
				return fmt.Sprintf("set %q to a value greater than %s", fb.name, b),
					fmt.Errorf("%w: %s is not greater than %s", ErrConstraint, formatConstraintNumber(n), b)
			}
			if tag.Maximum != nil && greaterThanBound(n, *tag.Maximum, isF32) {
				b := formatConstraintNumber(*tag.Maximum)
				return fmt.Sprintf("set %q to at most %s", fb.name, b),
					fmt.Errorf("%w: %s is greater than maximum %s", ErrConstraint, formatConstraintNumber(n), b)
			}
			if tag.ExclusiveMaximum != nil && greaterOrEqualBound(n, *tag.ExclusiveMaximum, isF32) {
				b := formatConstraintNumber(*tag.ExclusiveMaximum)
				return fmt.Sprintf("set %q to a value less than %s", fb.name, b),
					fmt.Errorf("%w: %s is not less than %s", ErrConstraint, formatConstraintNumber(n), b)
			}
		}
	}

	if tag.MinLength != nil {
		if isText {
			if utf8.RuneCountInString(textVal) < *tag.MinLength {
				return fmt.Sprintf("give %q at least %d characters", fb.name, *tag.MinLength),
					fmt.Errorf("%w: string is shorter than %d characters", ErrConstraint, *tag.MinLength)
			}
		} else if fv.Kind() == reflect.String {
			if utf8.RuneCountInString(fv.String()) < *tag.MinLength {
				return fmt.Sprintf("give %q at least %d characters", fb.name, *tag.MinLength),
					fmt.Errorf("%w: string is shorter than %d characters", ErrConstraint, *tag.MinLength)
			}
		}
	}

	if !isText && (fv.Kind() == reflect.Slice || fv.Kind() == reflect.Array) {
		if tag.MinItems != nil && fv.Len() < *tag.MinItems {
			return fmt.Sprintf("give %q at least %d items", fb.name, *tag.MinItems),
				fmt.Errorf("%w: list has %d items, want at least %d", ErrConstraint, fv.Len(), *tag.MinItems)
		}
		if tag.MaxItems != nil && fv.Len() > *tag.MaxItems {
			return fmt.Sprintf("give %q at most %d items", fb.name, *tag.MaxItems),
				fmt.Errorf("%w: list has %d items, want at most %d", ErrConstraint, fv.Len(), *tag.MaxItems)
		}
	}

	return "", nil
}

func fieldNumber(fv reflect.Value) (float64, bool) {
	switch fv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(fv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(fv.Uint()), true
	case reflect.Float32, reflect.Float64:
		return fv.Float(), true
	default:
		return 0, false
	}
}

func lessThanBound(v, bound float64, isF32 bool) bool {
	if isF32 && math.Abs(bound) <= math.MaxFloat32 {
		return float32(v) < float32(bound)
	}
	return v < bound
}

func lessOrEqualBound(v, bound float64, isF32 bool) bool {
	if isF32 && math.Abs(bound) <= math.MaxFloat32 {
		return float32(v) <= float32(bound)
	}
	return v <= bound
}

func greaterThanBound(v, bound float64, isF32 bool) bool {
	if isF32 && math.Abs(bound) <= math.MaxFloat32 {
		return float32(v) > float32(bound)
	}
	return v > bound
}

func greaterOrEqualBound(v, bound float64, isF32 bool) bool {
	if isF32 && math.Abs(bound) <= math.MaxFloat32 {
		return float32(v) >= float32(bound)
	}
	return v >= bound
}

func fieldValueEquals(fv reflect.Value, isText bool, textVal string, want any) bool {
	if isText {
		s, ok := want.(string)
		return ok && textVal == s
	}
	switch fv.Kind() {
	case reflect.String:
		s, ok := want.(string)
		return ok && fv.String() == s
	case reflect.Bool:
		b, ok := want.(bool)
		return ok && fv.Bool() == b
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, ok := want.(int64)
		return ok && fv.Int() == n
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, ok := want.(uint64)
		return ok && fv.Uint() == n
	case reflect.Float32:
		n, ok := want.(float64)
		if !ok {
			return false
		}
		if math.Abs(n) <= math.MaxFloat32 {
			return float32(fv.Float()) == float32(n)
		}
		return fv.Float() == n
	case reflect.Float64:
		n, ok := want.(float64)
		return ok && fv.Float() == n
	default:
		return false
	}
}

func describeFieldValue(fv reflect.Value, isText bool, textVal string) string {
	if isText {
		return strconv.Quote(textVal)
	}
	switch fv.Kind() {
	case reflect.String:
		return strconv.Quote(fv.String())
	case reflect.Bool:
		return strconv.FormatBool(fv.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(fv.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(fv.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return formatConstraintNumber(fv.Float())
	default:
		return fmt.Sprint(fv.Interface())
	}
}

func describeConstraintValue(v any) string {
	switch x := v.(type) {
	case string:
		return strconv.Quote(x)
	case bool:
		return strconv.FormatBool(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return formatConstraintNumber(x)
	default:
		return fmt.Sprint(v)
	}
}

func formatConstraintNumber(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}
