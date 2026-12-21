package roomstate

import (
	"math"
	"reflect"
	"slices"
	"strings"
)

const (
	authTagBool    byte = 1
	authTagInt     byte = 2
	authTagUint    byte = 3
	authTagFloat32 byte = 4
	authTagFloat64 byte = 5
	authTagString  byte = 6
	authTagBytes   byte = 7
	authTagList    byte = 8
	authTagMap     byte = 9
	authTagStruct  byte = 10

	maxAuthDepth = 32
)

var (
	bytesType = reflect.TypeOf([]byte(nil))
	enumValid = reflect.TypeOf((*interface{ Valid() bool })(nil)).Elem()
)

func isNilDocument(doc Document) bool {
	if doc == nil {
		return true
	}
	v := reflect.ValueOf(doc)
	return v.Kind() == reflect.Pointer && v.IsNil()
}

func isGeneratedStructPtr(t reflect.Type) bool {
	if t == nil || t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		return false
	}
	st := t.Elem()
	for i := range st.NumField() {
		if strings.HasPrefix(st.Field(i).Name, "f_") {
			return true
		}
	}
	return false
}

func generatedFieldNames(t reflect.Type) []string {
	st := t.Elem()
	names := make([]string, 0, st.NumField())
	for i := range st.NumField() {
		if name, ok := strings.CutPrefix(st.Field(i).Name, "f_"); ok && name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func encodeAuthoritativeDocument(doc Document) ([]byte, error) {
	v := reflect.ValueOf(doc)
	if !v.IsValid() || !isGeneratedStructPtr(v.Type()) || v.IsNil() {
		return nil, ErrMalformedPacket
	}
	return encodeAuthStruct(nil, v, 0)
}

func encodeAuthStruct(dst []byte, v reflect.Value, depth int) ([]byte, error) {
	if depth > maxAuthDepth || !v.IsValid() || v.Kind() != reflect.Pointer || v.IsNil() {
		return nil, ErrMalformedPacket
	}
	names := generatedFieldNames(v.Type())
	dst = AppendUvarint(dst, uint64(len(names)))
	for _, name := range names {
		getter := v.MethodByName(name)
		if !getter.IsValid() || getter.Type().NumIn() != 0 || getter.Type().NumOut() != 1 {
			return nil, ErrMalformedPacket
		}
		val := getter.Call(nil)[0]
		dst = AppendString(dst, name)

		var err error
		if isGeneratedStructPtr(val.Type()) {
			dst = append(dst, authTagStruct)
			dst, err = encodeAuthStruct(dst, val, depth+1)
		} else if hasListMethods(val) {
			dst = append(dst, authTagList)
			dst, err = encodeAuthList(dst, val, depth+1)
		} else if hasMapMethods(val) {
			dst = append(dst, authTagMap)
			dst, err = encodeAuthMap(dst, val, depth+1)
		} else if setter := v.MethodByName("Set" + name); setter.IsValid() && setter.Type().NumIn() == 1 {
			dst, err = encodeAuthScalar(dst, val)
		} else {
			return nil, ErrMalformedPacket
		}
		if err != nil {
			return nil, err
		}
	}
	return dst, nil
}

func hasListMethods(v reflect.Value) bool {
	if !v.IsValid() || v.Kind() != reflect.Pointer {
		return false
	}
	return v.MethodByName("Len").IsValid() &&
		v.MethodByName("At").IsValid() &&
		v.MethodByName("Append").IsValid() &&
		v.MethodByName("Clear").IsValid()
}

func hasMapMethods(v reflect.Value) bool {
	if !v.IsValid() || v.Kind() != reflect.Pointer {
		return false
	}
	return v.MethodByName("Keys").IsValid() &&
		v.MethodByName("Get").IsValid() &&
		v.MethodByName("Clear").IsValid()
}

func encodeAuthList(dst []byte, listVal reflect.Value, depth int) ([]byte, error) {
	if depth > maxAuthDepth {
		return nil, ErrMalformedPacket
	}
	n := int(listVal.MethodByName("Len").Call(nil)[0].Int())
	dst = AppendUvarint(dst, uint64(n))
	atFn := listVal.MethodByName("At")
	elemIsStruct := isGeneratedStructPtr(atFn.Type().Out(0))
	for i := range n {
		elem := atFn.Call([]reflect.Value{reflect.ValueOf(i)})[0]
		var err error
		if elemIsStruct {
			dst, err = encodeAuthStruct(dst, elem, depth+1)
		} else {
			dst, err = encodeAuthScalar(dst, elem)
		}
		if err != nil {
			return nil, err
		}
	}
	return dst, nil
}

func encodeAuthMap(dst []byte, mapVal reflect.Value, depth int) ([]byte, error) {
	if depth > maxAuthDepth {
		return nil, ErrMalformedPacket
	}
	keysVal := mapVal.MethodByName("Keys").Call(nil)[0]
	n := keysVal.Len()
	dst = AppendUvarint(dst, uint64(n))
	getFn := mapVal.MethodByName("Get")
	valIsStruct := isGeneratedStructPtr(getFn.Type().Out(0))
	for i := range n {
		k := keysVal.Index(i).String()
		dst = AppendString(dst, k)
		res := getFn.Call([]reflect.Value{reflect.ValueOf(k)})
		val := res[0]
		var err error
		if valIsStruct {
			dst, err = encodeAuthStruct(dst, val, depth+1)
		} else {
			dst, err = encodeAuthScalar(dst, val)
		}
		if err != nil {
			return nil, err
		}
	}
	return dst, nil
}

func encodeAuthScalar(dst []byte, v reflect.Value) ([]byte, error) {
	if v.Type() == bytesType {
		dst = append(dst, authTagBytes)
		return AppendBytes(dst, v.Bytes()), nil
	}
	switch v.Kind() {
	case reflect.Bool:
		dst = append(dst, authTagBool)
		return AppendBool(dst, v.Bool()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		dst = append(dst, authTagInt)
		return AppendSvarint(dst, v.Int()), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		dst = append(dst, authTagUint)
		return AppendUvarint(dst, v.Uint()), nil
	case reflect.Float32:
		dst = append(dst, authTagFloat32)
		return AppendFloat32LE(dst, float32(v.Float())), nil
	case reflect.Float64:
		dst = append(dst, authTagFloat64)
		return AppendFloat64LE(dst, v.Float()), nil
	case reflect.String:
		dst = append(dst, authTagString)
		return AppendString(dst, v.String()), nil
	default:
		return nil, ErrMalformedPacket
	}
}

func decodeAuthoritativeDocument(src []byte, doc Document) error {
	v := reflect.ValueOf(doc)
	if !v.IsValid() || !isGeneratedStructPtr(v.Type()) || v.IsNil() {
		return ErrMalformedPacket
	}
	n, err := decodeAuthStruct(src, v, 0)
	if err != nil {
		return err
	}
	if n != len(src) {
		return ErrTrailingBytes
	}
	return nil
}

func decodeAuthStruct(src []byte, v reflect.Value, depth int) (int, error) {
	if depth > maxAuthDepth || !v.IsValid() || v.Kind() != reflect.Pointer || v.IsNil() {
		return 0, ErrMalformedPacket
	}
	count, off, err := ReadCount(src, DefaultMaxCollectionLen)
	if err != nil {
		return 0, err
	}
	validNames := generatedFieldNames(v.Type())
	validSet := make(map[string]struct{}, len(validNames))
	for _, name := range validNames {
		validSet[name] = struct{}{}
	}
	if count > len(validSet) {
		return 0, ErrMalformedPacket
	}

	seen := make(map[string]struct{}, count)
	for range count {
		name, n, err := ReadString(src[off:], 256)
		if err != nil {
			return 0, err
		}
		off += n
		if _, ok := validSet[name]; !ok {
			return 0, ErrMalformedPacket
		}
		if _, dup := seen[name]; dup {
			return 0, ErrMalformedPacket
		}
		seen[name] = struct{}{}

		getter := v.MethodByName(name)
		if !getter.IsValid() || getter.Type().NumIn() != 0 || getter.Type().NumOut() != 1 {
			return 0, ErrMalformedPacket
		}
		fieldType := getter.Type().Out(0)
		targetVal := getter.Call(nil)[0]
		if !isGeneratedStructPtr(fieldType) && !hasListMethods(targetVal) && !hasMapMethods(targetVal) {
			setter := v.MethodByName("Set" + name)
			if setter.IsValid() && setter.Type().NumIn() == 1 {
				val, m, err := decodeAuthScalar(src[off:], fieldType)
				if err != nil {
					return 0, err
				}
				off += m
				setter.Call([]reflect.Value{val})
				continue
			}
			return 0, ErrMalformedPacket
		}

		tag, m, err := ReadUint8(src[off:])
		if err != nil {
			return 0, err
		}
		off += m

		switch {
		case isGeneratedStructPtr(fieldType):
			if tag != authTagStruct {
				return 0, ErrMalformedPacket
			}
			k, err := decodeAuthStruct(src[off:], targetVal, depth+1)
			if err != nil {
				return 0, err
			}
			off += k
		case hasListMethods(targetVal):
			if tag != authTagList {
				return 0, ErrMalformedPacket
			}
			k, err := decodeAuthList(src[off:], targetVal, depth+1)
			if err != nil {
				return 0, err
			}
			off += k
		case hasMapMethods(targetVal):
			if tag != authTagMap {
				return 0, ErrMalformedPacket
			}
			k, err := decodeAuthMap(src[off:], targetVal, depth+1)
			if err != nil {
				return 0, err
			}
			off += k
		default:
			return 0, ErrMalformedPacket
		}
	}
	return off, nil
}

func decodeAuthList(src []byte, listVal reflect.Value, depth int) (int, error) {
	if depth > maxAuthDepth {
		return 0, ErrMalformedPacket
	}
	count, off, err := ReadCount(src, DefaultMaxCollectionLen)
	if err != nil {
		return 0, err
	}
	if count > len(src)-off {
		return 0, ErrUnexpectedEOF
	}
	listVal.MethodByName("Clear").Call(nil)
	atFn := listVal.MethodByName("At")
	appendFn := listVal.MethodByName("Append")
	elemType := atFn.Type().Out(0)
	elemIsStruct := isGeneratedStructPtr(elemType)
	for i := range count {
		if elemIsStruct {
			appendFn.Call([]reflect.Value{reflect.Zero(elemType)})
			elem := atFn.Call([]reflect.Value{reflect.ValueOf(i)})[0]
			n, err := decodeAuthStruct(src[off:], elem, depth+1)
			if err != nil {
				return 0, err
			}
			off += n
		} else {
			elem, n, err := decodeAuthScalar(src[off:], elemType)
			if err != nil {
				return 0, err
			}
			off += n
			appendFn.Call([]reflect.Value{elem})
		}
	}
	return off, nil
}

func decodeAuthMap(src []byte, mapVal reflect.Value, depth int) (int, error) {
	if depth > maxAuthDepth {
		return 0, ErrMalformedPacket
	}
	count, off, err := ReadCount(src, DefaultMaxCollectionLen)
	if err != nil {
		return 0, err
	}
	if count > len(src)-off {
		return 0, ErrUnexpectedEOF
	}
	mapVal.MethodByName("Clear").Call(nil)
	getFn := mapVal.MethodByName("Get")
	valType := getFn.Type().Out(0)
	valIsStruct := isGeneratedStructPtr(valType)
	var prevKey string
	for i := range count {
		k, kn, err := ReadString(src[off:], 0)
		if err != nil {
			return 0, err
		}
		off += kn
		if i > 0 && k <= prevKey {
			return 0, ErrMalformedPacket
		}
		prevKey = k
		if valIsStruct {
			ensureFn := mapVal.MethodByName("Ensure")
			if !ensureFn.IsValid() {
				return 0, ErrMalformedPacket
			}
			elem := ensureFn.Call([]reflect.Value{reflect.ValueOf(k)})[0]
			n, err := decodeAuthStruct(src[off:], elem, depth+1)
			if err != nil {
				return 0, err
			}
			off += n
		} else {
			setFn := mapVal.MethodByName("Set")
			if !setFn.IsValid() {
				return 0, ErrMalformedPacket
			}
			val, n, err := decodeAuthScalar(src[off:], valType)
			if err != nil {
				return 0, err
			}
			off += n
			setFn.Call([]reflect.Value{reflect.ValueOf(k), val})
		}
	}
	return off, nil
}

func decodeAuthScalar(src []byte, target reflect.Type) (reflect.Value, int, error) {
	tag, off, err := ReadUint8(src)
	if err != nil {
		return reflect.Value{}, 0, err
	}
	if target == bytesType {
		if tag != authTagBytes {
			return reflect.Value{}, 0, ErrMalformedPacket
		}
		b, n, err := ReadBytes(src[off:], DefaultMaxBytesLen)
		if err != nil {
			return reflect.Value{}, 0, err
		}
		return reflect.ValueOf(b), off + n, nil
	}

	var out reflect.Value
	switch target.Kind() {
	case reflect.Bool:
		if tag != authTagBool {
			return reflect.Value{}, 0, ErrMalformedPacket
		}
		v, n, err := ReadBool(src[off:])
		if err != nil {
			return reflect.Value{}, 0, err
		}
		out = reflect.New(target).Elem()
		out.SetBool(v)
		off += n
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if tag != authTagInt {
			return reflect.Value{}, 0, ErrMalformedPacket
		}
		v, n, err := ReadSvarint(src[off:])
		if err != nil {
			return reflect.Value{}, 0, err
		}
		if !intFitsKind(v, target.Kind()) {
			return reflect.Value{}, 0, ErrMalformedPacket
		}
		out = reflect.New(target).Elem()
		out.SetInt(v)
		off += n
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if tag != authTagUint {
			return reflect.Value{}, 0, ErrMalformedPacket
		}
		v, n, err := ReadUvarint(src[off:])
		if err != nil {
			return reflect.Value{}, 0, err
		}
		if !uintFitsKind(v, target.Kind()) {
			return reflect.Value{}, 0, ErrMalformedPacket
		}
		out = reflect.New(target).Elem()
		out.SetUint(v)
		off += n
	case reflect.Float32:
		if tag != authTagFloat32 {
			return reflect.Value{}, 0, ErrMalformedPacket
		}
		v, n, err := ReadFloat32LE(src[off:])
		if err != nil {
			return reflect.Value{}, 0, err
		}
		out = reflect.New(target).Elem()
		out.SetFloat(float64(v))
		off += n
	case reflect.Float64:
		if tag != authTagFloat64 {
			return reflect.Value{}, 0, ErrMalformedPacket
		}
		v, n, err := ReadFloat64LE(src[off:])
		if err != nil {
			return reflect.Value{}, 0, err
		}
		out = reflect.New(target).Elem()
		out.SetFloat(v)
		off += n
	case reflect.String:
		if tag != authTagString {
			return reflect.Value{}, 0, ErrMalformedPacket
		}
		v, n, err := ReadString(src[off:], DefaultMaxBytesLen)
		if err != nil {
			return reflect.Value{}, 0, err
		}
		out = reflect.New(target).Elem()
		out.SetString(v)
		off += n
	default:
		return reflect.Value{}, 0, ErrMalformedPacket
	}

	if target.Implements(enumValid) {
		if !out.Interface().(interface{ Valid() bool }).Valid() {
			return reflect.Value{}, 0, ErrInvalidEnum
		}
	}
	return out, off, nil
}

func intFitsKind(v int64, k reflect.Kind) bool {
	switch k {
	case reflect.Int8:
		return v >= math.MinInt8 && v <= math.MaxInt8
	case reflect.Int16:
		return v >= math.MinInt16 && v <= math.MaxInt16
	case reflect.Int32:
		return v >= math.MinInt32 && v <= math.MaxInt32
	default:
		return true
	}
}

func uintFitsKind(v uint64, k reflect.Kind) bool {
	switch k {
	case reflect.Uint8:
		return v <= math.MaxUint8
	case reflect.Uint16:
		return v <= math.MaxUint16
	case reflect.Uint32:
		return v <= math.MaxUint32
	default:
		return true
	}
}
