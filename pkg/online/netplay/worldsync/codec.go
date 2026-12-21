package worldsync

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"unsafe"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/wire"
)

// WireFormatVersion constants select the component framing format inside
// worldsync EntityState.Props payloads.
const (
	// WireFormatV1 encodes component entries with UTF-8 component names (default).
	WireFormatV1 uint8 = 1
	// WireFormatV2 encodes component entries with compact uvarint component
	// ordinals (sorted alphabetically by name), verified by a 64-bit combined
	// prefab-and-component schema fingerprint (SchemaHash).
	WireFormatV2 uint8 = 2
)

// Wire frame constants for worldsync payloads stored in netplay.EntityState.Props.
const (
	frameMagic0   byte = 'W'
	frameMagic1   byte = 0x01
	frameMagic1V2 byte = 0x02

	frameHasSpawnData     byte = 1 << 0
	frameHasComponents    byte = 1 << 1
	frameHasClientSeq     byte = 1 << 2
	frameHasCorrectionSeq byte = 1 << 3
	frameFlagsValid       byte = frameHasSpawnData | frameHasComponents | frameHasClientSeq | frameHasCorrectionSeq

	compFlagRemoved     byte = 1 << 0
	compFlagBinary      byte = 1 << 1
	compFlagClientOwned byte = 1 << 2
	compFlagsValid      byte = compFlagRemoved | compFlagBinary | compFlagClientOwned

	maxFrameComponents = 4096
)

// computeSchemaHash produces a deterministic 64-bit SHA-256 fingerprint combining
// the prefab table hash and the sorted component ordinal table for WireFormatV2.
func computeSchemaHash(prefabHash uint64, specs []*syncedComponent) uint64 {
	h := sha256.New()
	_, _ = h.Write([]byte("nsgo-worldsync-schema-v2\n"))
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], prefabHash)
	_, _ = h.Write(buf[:])
	for i, s := range specs {
		binary.LittleEndian.PutUint32(buf[0:4], uint32(i))
		binary.LittleEndian.PutUint32(buf[4:8], uint32(len(s.name)))
		_, _ = h.Write(buf[:])
		_, _ = h.Write([]byte(s.name))
		_, _ = h.Write([]byte{'\n'})
	}
	sum := h.Sum(nil)
	return binary.LittleEndian.Uint64(sum[:8])
}

// ErrMalformedPayload reports a corrupt or incompatible worldsync payload inside EntityState.Props.
var ErrMalformedPayload = errors.New("worldsync: malformed replication payload")

type wireComponent struct {
	name        string
	ordinal     int
	spec        *syncedComponent
	removed     bool
	binary      bool
	clientOwned bool
	data        []byte
}

type wireFrame struct {
	version          uint8
	tableHash        uint64
	hasSpawnData     bool
	spawnData        []byte
	hasClientSeq     bool
	clientSeq        uint32
	hasCorrectionSeq bool
	correctionSeq    uint32
	components       []wireComponent
}

func encodeWireFrameInto(buf []byte, f wireFrame) []byte {
	var flags byte
	if f.hasSpawnData {
		flags |= frameHasSpawnData
	}
	if len(f.components) > 0 {
		flags |= frameHasComponents
	}
	if f.hasClientSeq {
		flags |= frameHasClientSeq
	}
	if f.hasCorrectionSeq {
		flags |= frameHasCorrectionSeq
	}

	verByte := frameMagic1
	useOrdinals := f.version == WireFormatV2
	if useOrdinals {
		verByte = frameMagic1V2
	}

	buf = append(buf, frameMagic0, verByte)
	buf = binary.LittleEndian.AppendUint64(buf, f.tableHash)
	buf = append(buf, flags)

	if f.hasClientSeq {
		buf = binary.AppendUvarint(buf, uint64(f.clientSeq))
	}
	if f.hasCorrectionSeq {
		buf = binary.AppendUvarint(buf, uint64(f.correctionSeq))
	}
	if f.hasSpawnData {
		buf = binary.AppendUvarint(buf, uint64(len(f.spawnData)))
		buf = append(buf, f.spawnData...)
	}
	if len(f.components) > 0 {
		buf = binary.AppendUvarint(buf, uint64(len(f.components)))
		for i := range f.components {
			c := &f.components[i]
			var cf byte
			if c.removed {
				cf |= compFlagRemoved
			}
			if c.binary {
				cf |= compFlagBinary
			}
			if c.clientOwned {
				cf |= compFlagClientOwned
			}
			buf = append(buf, cf)
			if useOrdinals {
				buf = binary.AppendUvarint(buf, uint64(c.ordinal))
			} else {
				buf = binary.AppendUvarint(buf, uint64(len(c.name)))
				buf = append(buf, c.name...)
			}
			if !c.removed {
				buf = binary.AppendUvarint(buf, uint64(len(c.data)))
				buf = append(buf, c.data...)
			}
		}
	}
	return buf
}

func encodeWireFrame(f wireFrame) []byte {
	buf := make([]byte, 0, 16+len(f.spawnData)+len(f.components)*24)
	return encodeWireFrameInto(buf, f)
}

// checkFrameHeaderHash validates the frame magic and compares its table/schema
// hash against v1Hash (for WireFormatV1) or v2Hash (for WireFormatV2) before
// decoding component entries, so schema mismatches report ErrPrefabTableMismatch
// rather than out-of-range ordinals.
func checkFrameHeaderHash(src []byte, v1Hash, v2Hash uint64, entityID netplay.EntityID) error {
	if len(src) < 11 {
		return fmt.Errorf("entity %d: %w: truncated header (%d bytes)", entityID, ErrMalformedPayload, len(src))
	}
	if src[0] != frameMagic0 || (src[1] != frameMagic1 && src[1] != frameMagic1V2) {
		return fmt.Errorf("entity %d: %w: unexpected magic 0x%02x%02x", entityID, ErrMalformedPayload, src[0], src[1])
	}
	got := binary.LittleEndian.Uint64(src[2:10])
	want := v1Hash
	if src[1] == frameMagic1V2 {
		want = v2Hash
	}
	if got != want {
		return fmt.Errorf("%w: server table hash 0x%016x != client table hash 0x%016x (entity %d)", ErrPrefabTableMismatch, got, want, entityID)
	}
	return nil
}

// decodeWireFrameInto decodes src into dst, reusing dst.components capacity.
// Supports both WireFormatV1 (UTF-8 component names) and WireFormatV2 (uvarint
// component ordinals indexed into specs). When specsByName/specs are non-nil,
// known components are resolved without string allocation and duplicate detection
// uses the reusable seenEpoch/curEpoch table. When cloneData is false, spawnData
// and component data slices alias src.
func decodeWireFrameInto(
	src []byte,
	dst *wireFrame,
	specs []*syncedComponent,
	specsByName map[string]*syncedComponent,
	seenEpoch *[]uint32,
	curEpoch *uint32,
	cloneData bool,
) error {
	if len(src) < 11 {
		return fmt.Errorf("%w: truncated header (%d bytes)", ErrMalformedPayload, len(src))
	}
	if src[0] != frameMagic0 || (src[1] != frameMagic1 && src[1] != frameMagic1V2) {
		return fmt.Errorf("%w: unexpected magic 0x%02x%02x", ErrMalformedPayload, src[0], src[1])
	}
	version := src[1]
	useOrdinals := version == frameMagic1V2
	comps := dst.components[:0]
	*dst = wireFrame{
		version:    version,
		tableHash:  binary.LittleEndian.Uint64(src[2:10]),
		components: comps,
	}
	flags := src[10]
	if flags&^frameFlagsValid != 0 {
		return fmt.Errorf("%w: unknown frame flags 0x%02x", ErrMalformedPayload, flags)
	}
	src = src[11:]

	if flags&frameHasClientSeq != 0 {
		v, n := binary.Uvarint(src)
		if n <= 0 || v > math.MaxUint32 {
			return fmt.Errorf("%w: invalid client sequence", ErrMalformedPayload)
		}
		dst.hasClientSeq = true
		dst.clientSeq = uint32(v)
		src = src[n:]
	}
	if flags&frameHasCorrectionSeq != 0 {
		v, n := binary.Uvarint(src)
		if n <= 0 || v > math.MaxUint32 {
			return fmt.Errorf("%w: invalid correction sequence", ErrMalformedPayload)
		}
		dst.hasCorrectionSeq = true
		dst.correctionSeq = uint32(v)
		src = src[n:]
	}
	if flags&frameHasSpawnData != 0 {
		slen, n := binary.Uvarint(src)
		if n <= 0 || uint64(len(src)-n) < slen {
			return fmt.Errorf("%w: invalid spawn data length", ErrMalformedPayload)
		}
		src = src[n:]
		dst.hasSpawnData = true
		if slen > 0 {
			if cloneData {
				dst.spawnData = slices.Clone(src[:slen])
			} else {
				dst.spawnData = src[:slen]
			}
		}
		src = src[slen:]
	}
	if flags&frameHasComponents != 0 {
		count, n := binary.Uvarint(src)
		if n <= 0 || count > maxFrameComponents || count > uint64(len(src)-n) {
			return fmt.Errorf("%w: invalid component count %d", ErrMalformedPayload, count)
		}
		src = src[n:]
		if cap(dst.components) < int(count) {
			dst.components = make([]wireComponent, 0, count)
		}

		var epoch uint32
		if seenEpoch != nil && curEpoch != nil {
			*curEpoch++
			if *curEpoch == 0 {
				clear(*seenEpoch)
				*curEpoch = 1
			}
			epoch = *curEpoch
		}
		var unknownSeen []string
		var unknownSeenMap map[string]struct{}
		var ordSeen map[int]struct{}

		for range count {
			if len(src) < 2 {
				return fmt.Errorf("%w: truncated component entry", ErrMalformedPayload)
			}
			cf := src[0]
			if cf&^compFlagsValid != 0 {
				return fmt.Errorf("%w: unknown component flags 0x%02x", ErrMalformedPayload, cf)
			}
			src = src[1:]

			var name string
			var ordinal int
			var spec *syncedComponent
			if useOrdinals {
				ordVal, m := binary.Uvarint(src)
				if m <= 0 || ordVal >= maxFrameComponents {
					return fmt.Errorf("%w: invalid component ordinal", ErrMalformedPayload)
				}
				src = src[m:]
				ordinal = int(ordVal)
				if specs != nil {
					if ordinal >= len(specs) {
						return fmt.Errorf("%w: component ordinal %d out of range (%d registered)", ErrMalformedPayload, ordinal, len(specs))
					}
					spec = specs[ordinal]
					name = spec.name
					if seenEpoch != nil && curEpoch != nil {
						if ordinal >= len(*seenEpoch) {
							grown := make([]uint32, ordinal+1)
							copy(grown, *seenEpoch)
							*seenEpoch = grown
						}
						if (*seenEpoch)[ordinal] == epoch {
							return fmt.Errorf("%w: duplicate component ordinal %d (%q)", ErrMalformedPayload, ordinal, name)
						}
						(*seenEpoch)[ordinal] = epoch
					} else {
						if ordSeen == nil {
							ordSeen = make(map[int]struct{}, count)
						}
						if _, dup := ordSeen[ordinal]; dup {
							return fmt.Errorf("%w: duplicate component ordinal %d (%q)", ErrMalformedPayload, ordinal, name)
						}
						ordSeen[ordinal] = struct{}{}
					}
				} else {
					if ordSeen == nil {
						ordSeen = make(map[int]struct{}, count)
					}
					if _, dup := ordSeen[ordinal]; dup {
						return fmt.Errorf("%w: duplicate component ordinal %d", ErrMalformedPayload, ordinal)
					}
					ordSeen[ordinal] = struct{}{}
				}
			} else {
				nlen, m := binary.Uvarint(src)
				if m <= 0 || nlen == 0 || uint64(len(src)-m) < nlen {
					return fmt.Errorf("%w: invalid component name length", ErrMalformedPayload)
				}
				src = src[m:]
				nameBytes := src[:nlen]
				src = src[nlen:]

				if specsByName != nil {
					if s, ok := specsByName[string(nameBytes)]; ok {
						spec = s
						name = s.name
						ordinal = s.ordinal
						if seenEpoch != nil && curEpoch != nil {
							if s.ordinal >= len(*seenEpoch) {
								grown := make([]uint32, s.ordinal+1)
								copy(grown, *seenEpoch)
								*seenEpoch = grown
							}
							if (*seenEpoch)[s.ordinal] == epoch {
								return fmt.Errorf("%w: duplicate component %q", ErrMalformedPayload, name)
							}
							(*seenEpoch)[s.ordinal] = epoch
						} else {
							if ordSeen == nil {
								ordSeen = make(map[int]struct{}, count)
							}
							if _, dup := ordSeen[s.ordinal]; dup {
								return fmt.Errorf("%w: duplicate component %q", ErrMalformedPayload, name)
							}
							ordSeen[s.ordinal] = struct{}{}
						}
					}
				}
				if spec == nil {
					name = string(nameBytes)
					if unknownSeenMap != nil {
						if _, dup := unknownSeenMap[name]; dup {
							return fmt.Errorf("%w: duplicate component %q", ErrMalformedPayload, name)
						}
						unknownSeenMap[name] = struct{}{}
					} else {
						for _, prev := range unknownSeen {
							if prev == name {
								return fmt.Errorf("%w: duplicate component %q", ErrMalformedPayload, name)
							}
						}
						unknownSeen = append(unknownSeen, name)
						if len(unknownSeen) > 8 {
							unknownSeenMap = make(map[string]struct{}, len(unknownSeen)+4)
							for _, prev := range unknownSeen {
								unknownSeenMap[prev] = struct{}{}
							}
						}
					}
				}
			}

			wc := wireComponent{
				name:        name,
				ordinal:     ordinal,
				spec:        spec,
				removed:     cf&compFlagRemoved != 0,
				binary:      cf&compFlagBinary != 0,
				clientOwned: cf&compFlagClientOwned != 0,
			}
			if !wc.removed {
				dlen, k := binary.Uvarint(src)
				if k <= 0 || uint64(len(src)-k) < dlen {
					return fmt.Errorf("%w: invalid component %q data length", ErrMalformedPayload, name)
				}
				src = src[k:]
				if dlen > 0 {
					if cloneData {
						wc.data = slices.Clone(src[:dlen])
					} else {
						wc.data = src[:dlen]
					}
				}
				src = src[dlen:]
			}
			dst.components = append(dst.components, wc)
		}
	}
	if len(src) != 0 {
		return fmt.Errorf("%w: %d trailing bytes", ErrMalformedPayload, len(src))
	}
	return nil
}

func decodeWireFrame(src []byte) (wireFrame, error) {
	var f wireFrame
	if err := decodeWireFrameInto(src, &f, nil, nil, nil, nil, true); err != nil {
		return wireFrame{}, err
	}
	return f, nil
}

// LayoutCodec encodes and decodes component values of type T into compact wire bytes,
// such as quantized #1442 layout codecs or custom binary codecs. When provided via WithCodec
// or derived from ReplicatorConfig.Layouts, it takes precedence over entities.RegisterCodec.
type LayoutCodec[T any] struct {
	Encode func(v T) ([]byte, error)
	Decode func(data []byte) (T, error)
}

func (c LayoutCodec[T]) valid() bool {
	return c.Encode != nil && c.Decode != nil
}

// layoutFastCodec extends LayoutCodec with a zero-allocation append encoder for internal hot paths.
type layoutFastCodec[T any] struct {
	encodeAppend func(dst []byte, v T) ([]byte, error)
	decode       func(data []byte) (T, error)
	capHint      int
}

func (fc layoutFastCodec[T]) toLayoutCodec() LayoutCodec[T] {
	capHint := fc.capHint
	enc := fc.encodeAppend
	return LayoutCodec[T]{
		Encode: func(v T) ([]byte, error) {
			return enc(make([]byte, 0, capHint), v)
		},
		Decode: fc.decode,
	}
}

// layoutCodecFromField constructs a deterministic binary LayoutCodec[T] from a
// netplay.LayoutField when T's Go shape matches the field's declared wire type
// (such as quantized vec2/vec3/f32 or fixed integer types). Returns (zero, false)
// when T does not match the layout field shape so callers fall back cleanly.
func layoutCodecFromField[T any](field netplay.LayoutField) (LayoutCodec[T], bool) {
	fc, ok := layoutFastCodecFromField[T](field)
	if !ok {
		return LayoutCodec[T]{}, false
	}
	return fc.toLayoutCodec(), true
}

func layoutFastCodecFromField[T any](field netplay.LayoutField) (layoutFastCodec[T], bool) {
	t := reflect.TypeFor[T]()
	switch field.Type {
	case "f32":
		if t.Kind() == reflect.Float32 {
			return scalarFloat32LayoutFastCodec[T](field.Quant), true
		}
		if fields, ok := exportedFloatFields(t, 1); ok {
			return structFloatLayoutFastCodec[T](fields, field.Quant), true
		}
	case "vec2":
		if fields, ok := exportedFloatFields(t, 2); ok {
			return structFloatLayoutFastCodec[T](fields, field.Quant), true
		}
	case "vec3":
		if fields, ok := exportedFloatFields(t, 3); ok {
			return structFloatLayoutFastCodec[T](fields, field.Quant), true
		}
	case "quat":
		if fields, ok := exportedFloatFields(t, 4); ok {
			if field.Quant == nil {
				// Default 12-bit smallest-three quaternion (38 bits = 5 bytes).
				return quatLayoutFastCodec[T](fields, 12), true
			}
			if field.Quant.Bits >= 1 && field.Quant.Bits <= wire.MaxQuatBits {
				return quatLayoutFastCodec[T](fields, field.Quant.Bits), true
			}
			return structFloatLayoutFastCodec[T](fields, field.Quant), true
		}
	case "u8":
		if t.Kind() == reflect.Uint8 {
			return layoutFastCodec[T]{
				capHint: 1,
				encodeAppend: func(dst []byte, v T) ([]byte, error) {
					return append(dst, *(*uint8)(unsafe.Pointer(&v))), nil
				},
				decode: func(data []byte) (T, error) {
					var out T
					if len(data) != 1 {
						return out, fmt.Errorf("worldsync: u8 field %q expects 1 byte, got %d", field.Name, len(data))
					}
					*(*uint8)(unsafe.Pointer(&out)) = data[0]
					return out, nil
				},
			}, true
		}
	case "uvarint":
		if isUnsignedInt(t.Kind()) {
			return unsignedVarintFastCodec[T](t, field.Name), true
		}
	}
	return layoutFastCodec[T]{}, false
}

func unsignedVarintFastCodec[T any](t reflect.Type, fieldName string) layoutFastCodec[T] {
	kind := t.Kind()
	return layoutFastCodec[T]{
		capHint: binary.MaxVarintLen64,
		encodeAppend: func(dst []byte, v T) ([]byte, error) {
			p := unsafe.Pointer(&v)
			var u uint64
			switch kind {
			case reflect.Uint8:
				u = uint64(*(*uint8)(p))
			case reflect.Uint16:
				u = uint64(*(*uint16)(p))
			case reflect.Uint32:
				u = uint64(*(*uint32)(p))
			case reflect.Uint64:
				u = *(*uint64)(p)
			case reflect.Uint:
				u = uint64(*(*uint)(p))
			}
			return binary.AppendUvarint(dst, u), nil
		},
		decode: func(data []byte) (T, error) {
			var out T
			u, n := binary.Uvarint(data)
			if n <= 0 || n != len(data) {
				return out, fmt.Errorf("worldsync: invalid uvarint for field %q", fieldName)
			}
			p := unsafe.Pointer(&out)
			switch kind {
			case reflect.Uint8:
				if u > math.MaxUint8 {
					return out, fmt.Errorf("worldsync: uvarint %d overflows %s", u, t)
				}
				*(*uint8)(p) = uint8(u)
			case reflect.Uint16:
				if u > math.MaxUint16 {
					return out, fmt.Errorf("worldsync: uvarint %d overflows %s", u, t)
				}
				*(*uint16)(p) = uint16(u)
			case reflect.Uint32:
				if u > math.MaxUint32 {
					return out, fmt.Errorf("worldsync: uvarint %d overflows %s", u, t)
				}
				*(*uint32)(p) = uint32(u)
			case reflect.Uint64:
				*(*uint64)(p) = u
			case reflect.Uint:
				if u > uint64(^uint(0)) {
					return out, fmt.Errorf("worldsync: uvarint %d overflows %s", u, t)
				}
				*(*uint)(p) = uint(u)
			}
			return out, nil
		},
	}
}

func isUnsignedInt(k reflect.Kind) bool {
	switch k {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	default:
		return false
	}
}

type floatFieldInfo struct {
	offset  uintptr
	float64 bool
}

func exportedFloatFields(t reflect.Type, want int) ([]floatFieldInfo, bool) {
	if t.Kind() != reflect.Struct {
		return nil, false
	}
	var fields []floatFieldInfo
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		switch f.Type.Kind() {
		case reflect.Float32:
			fields = append(fields, floatFieldInfo{offset: f.Offset, float64: false})
		case reflect.Float64:
			fields = append(fields, floatFieldInfo{offset: f.Offset, float64: true})
		default:
			return nil, false
		}
	}
	if len(fields) != want {
		return nil, false
	}
	return fields, true
}

func quantRange(q *netplay.LayoutQuantization) (minV, maxV float32, bits int, ok bool) {
	if q == nil || q.Min == nil || q.Max == nil || q.Bits < 1 || q.Bits > 32 {
		return 0, 0, 0, false
	}
	lo := float32(*q.Min)
	hi := float32(*q.Max)
	if !isFiniteFloat32(lo) || !isFiniteFloat32(hi) || lo >= hi {
		return 0, 0, 0, false
	}
	return lo, hi, q.Bits, true
}

func bitPackedByteLen(totalBits int) int {
	return (totalBits + 7) / 8
}

func isFiniteFloat32(v float32) bool {
	return (math.Float32bits(v) & 0x7f800000) != 0x7f800000
}

func isFiniteFloat64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func quatLayoutFastCodec[T any](fields []floatFieldInfo, bitsPerComp int) layoutFastCodec[T] {
	totalBits := wire.QuatBitWidth(bitsPerComp)
	expectedBytes := bitPackedByteLen(int(totalBits))
	allF32 := !fields[0].float64 && !fields[1].float64 && !fields[2].float64 && !fields[3].float64
	if allF32 {
		o0, o1, o2, o3 := fields[0].offset, fields[1].offset, fields[2].offset, fields[3].offset
		return layoutFastCodec[T]{
			capHint: expectedBytes,
			encodeAppend: func(dst []byte, v T) ([]byte, error) {
				base := unsafe.Pointer(&v)
				x := *(*float32)(unsafe.Add(base, o0))
				y := *(*float32)(unsafe.Add(base, o1))
				z := *(*float32)(unsafe.Add(base, o2))
				w := *(*float32)(unsafe.Add(base, o3))
				if !isFiniteFloat32(x) || !isFiniteFloat32(y) || !isFiniteFloat32(z) || !isFiniteFloat32(w) {
					return nil, fmt.Errorf("%w: non-finite float32 in quat layout payload", ErrMalformedPayload)
				}
				packed := wire.QuantizeQuat(x, y, z, w, bitsPerComp)
				bw := wire.BitWriter{Dst: dst}
				bw.WriteBits(packed, totalBits)
				return bw.Flush(), nil
			},
			decode: func(data []byte) (T, error) {
				var out T
				if len(data) != expectedBytes {
					return out, fmt.Errorf("%w: quat payload expects %d bytes, got %d", ErrMalformedPayload, expectedBytes, len(data))
				}
				br := wire.BitReader{Src: data}
				packed, err := br.ReadBits(totalBits)
				if err != nil {
					return out, fmt.Errorf("%w: %v", ErrMalformedPayload, err)
				}
				if err := br.Align(); err != nil {
					return out, fmt.Errorf("%w: %v", ErrMalformedPayload, err)
				}
				x, y, z, w := wire.DequantizeQuat(packed, bitsPerComp)
				base := unsafe.Pointer(&out)
				*(*float32)(unsafe.Add(base, o0)) = x
				*(*float32)(unsafe.Add(base, o1)) = y
				*(*float32)(unsafe.Add(base, o2)) = z
				*(*float32)(unsafe.Add(base, o3)) = w
				return out, nil
			},
		}
	}
	return layoutFastCodec[T]{
		capHint: expectedBytes,
		encodeAppend: func(dst []byte, v T) ([]byte, error) {
			base := unsafe.Pointer(&v)
			var q [4]float32
			for i, fi := range fields {
				if fi.float64 {
					f := *(*float64)(unsafe.Add(base, fi.offset))
					f32 := float32(f)
					if !isFiniteFloat64(f) || !isFiniteFloat32(f32) {
						return nil, fmt.Errorf("%w: non-finite float64 in quat layout payload", ErrMalformedPayload)
					}
					q[i] = f32
				} else {
					f := *(*float32)(unsafe.Add(base, fi.offset))
					if !isFiniteFloat32(f) {
						return nil, fmt.Errorf("%w: non-finite float32 in quat layout payload", ErrMalformedPayload)
					}
					q[i] = f
				}
			}
			packed := wire.QuantizeQuat(q[0], q[1], q[2], q[3], bitsPerComp)
			bw := wire.BitWriter{Dst: dst}
			bw.WriteBits(packed, totalBits)
			return bw.Flush(), nil
		},
		decode: func(data []byte) (T, error) {
			var out T
			if len(data) != expectedBytes {
				return out, fmt.Errorf("%w: quat payload expects %d bytes, got %d", ErrMalformedPayload, expectedBytes, len(data))
			}
			br := wire.BitReader{Src: data}
			packed, err := br.ReadBits(totalBits)
			if err != nil {
				return out, fmt.Errorf("%w: %v", ErrMalformedPayload, err)
			}
			if err := br.Align(); err != nil {
				return out, fmt.Errorf("%w: %v", ErrMalformedPayload, err)
			}
			x, y, z, w := wire.DequantizeQuat(packed, bitsPerComp)
			vals := [4]float32{x, y, z, w}
			base := unsafe.Pointer(&out)
			for i, fi := range fields {
				if fi.float64 {
					*(*float64)(unsafe.Add(base, fi.offset)) = float64(vals[i])
				} else {
					*(*float32)(unsafe.Add(base, fi.offset)) = vals[i]
				}
			}
			return out, nil
		},
	}
}

func scalarFloat32LayoutFastCodec[T any](q *netplay.LayoutQuantization) layoutFastCodec[T] {
	minV, maxV, bits, useQuant := quantRange(q)
	if useQuant {
		expectedBytes := bitPackedByteLen(bits)
		bitWidth := uint8(bits)
		return layoutFastCodec[T]{
			capHint: expectedBytes,
			encodeAppend: func(dst []byte, v T) ([]byte, error) {
				f := *(*float32)(unsafe.Pointer(&v))
				u := wire.QuantizeFloat(f, minV, maxV, bits)
				bw := wire.BitWriter{Dst: dst}
				bw.WriteBits(uint64(u), bitWidth)
				return bw.Flush(), nil
			},
			decode: func(data []byte) (T, error) {
				var out T
				if len(data) != expectedBytes {
					return out, fmt.Errorf("%w: invalid quantized float32 payload length %d", ErrMalformedPayload, len(data))
				}
				br := wire.BitReader{Src: data}
				u, err := br.ReadBits(bitWidth)
				if err != nil {
					return out, fmt.Errorf("%w: invalid quantized float32 payload", ErrMalformedPayload)
				}
				if err := br.Align(); err != nil {
					return out, fmt.Errorf("%w: invalid quantized float32 payload padding", ErrMalformedPayload)
				}
				*(*float32)(unsafe.Pointer(&out)) = wire.DequantizeFloat(uint32(u), minV, maxV, bits)
				return out, nil
			},
		}
	}
	return layoutFastCodec[T]{
		capHint: 4,
		encodeAppend: func(dst []byte, v T) ([]byte, error) {
			f := *(*float32)(unsafe.Pointer(&v))
			if !isFiniteFloat32(f) {
				return nil, fmt.Errorf("%w: non-finite float32 in layout payload", ErrMalformedPayload)
			}
			return binary.LittleEndian.AppendUint32(dst, math.Float32bits(f)), nil
		},
		decode: func(data []byte) (T, error) {
			var out T
			if len(data) != 4 {
				return out, fmt.Errorf("%w: float32 expects 4 bytes, got %d", ErrMalformedPayload, len(data))
			}
			f := math.Float32frombits(binary.LittleEndian.Uint32(data))
			if !isFiniteFloat32(f) {
				return out, fmt.Errorf("%w: non-finite float32 in layout payload", ErrMalformedPayload)
			}
			*(*float32)(unsafe.Pointer(&out)) = f
			return out, nil
		},
	}
}

func structFloatLayoutFastCodec[T any](fields []floatFieldInfo, q *netplay.LayoutQuantization) layoutFastCodec[T] {
	minV, maxV, bits, useQuant := quantRange(q)
	allF32 := true
	for _, fi := range fields {
		if fi.float64 {
			allF32 = false
			break
		}
	}
	if allF32 {
		offsets := make([]uintptr, len(fields))
		for i, fi := range fields {
			offsets[i] = fi.offset
		}
		if useQuant {
			expectedLen := bitPackedByteLen(len(offsets) * bits)
			bitWidth := uint8(bits)
			return layoutFastCodec[T]{
				capHint: expectedLen,
				encodeAppend: func(dst []byte, v T) ([]byte, error) {
					base := unsafe.Pointer(&v)
					bw := wire.BitWriter{Dst: dst}
					for _, off := range offsets {
						f := *(*float32)(unsafe.Add(base, off))
						u := wire.QuantizeFloat(f, minV, maxV, bits)
						bw.WriteBits(uint64(u), bitWidth)
					}
					return bw.Flush(), nil
				},
				decode: func(data []byte) (T, error) {
					var out T
					if len(data) != expectedLen {
						return out, fmt.Errorf("%w: quantized float vector expects %d bytes, got %d", ErrMalformedPayload, expectedLen, len(data))
					}
					base := unsafe.Pointer(&out)
					br := wire.BitReader{Src: data}
					for _, off := range offsets {
						u, err := br.ReadBits(bitWidth)
						if err != nil {
							return out, fmt.Errorf("%w: %v", ErrMalformedPayload, err)
						}
						*(*float32)(unsafe.Add(base, off)) = wire.DequantizeFloat(uint32(u), minV, maxV, bits)
					}
					if err := br.Align(); err != nil {
						return out, fmt.Errorf("%w: %v", ErrMalformedPayload, err)
					}
					return out, nil
				},
			}
		}
		expectedLen := len(offsets) * 4
		return layoutFastCodec[T]{
			capHint: expectedLen,
			encodeAppend: func(dst []byte, v T) ([]byte, error) {
				base := unsafe.Pointer(&v)
				for _, off := range offsets {
					f := *(*float32)(unsafe.Add(base, off))
					if !isFiniteFloat32(f) {
						return nil, fmt.Errorf("%w: non-finite float32 in layout payload", ErrMalformedPayload)
					}
					dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(f))
				}
				return dst, nil
			},
			decode: func(data []byte) (T, error) {
				var out T
				if len(data) < expectedLen {
					return out, fmt.Errorf("%w: truncated float vector payload", ErrMalformedPayload)
				}
				if len(data) > expectedLen {
					return out, fmt.Errorf("%w: trailing bytes in float vector payload", ErrMalformedPayload)
				}
				base := unsafe.Pointer(&out)
				for i, off := range offsets {
					f := math.Float32frombits(binary.LittleEndian.Uint32(data[i*4 : i*4+4]))
					if !isFiniteFloat32(f) {
						return out, fmt.Errorf("%w: non-finite float32 in layout payload", ErrMalformedPayload)
					}
					*(*float32)(unsafe.Add(base, off)) = f
				}
				return out, nil
			},
		}
	}

	if useQuant {
		expectedLen := bitPackedByteLen(len(fields) * bits)
		bitWidth := uint8(bits)
		return layoutFastCodec[T]{
			capHint: expectedLen,
			encodeAppend: func(dst []byte, v T) ([]byte, error) {
				base := unsafe.Pointer(&v)
				bw := wire.BitWriter{Dst: dst}
				for _, fi := range fields {
					var f float32
					if fi.float64 {
						f = float32(*(*float64)(unsafe.Add(base, fi.offset)))
					} else {
						f = *(*float32)(unsafe.Add(base, fi.offset))
					}
					u := wire.QuantizeFloat(f, minV, maxV, bits)
					bw.WriteBits(uint64(u), bitWidth)
				}
				return bw.Flush(), nil
			},
			decode: func(data []byte) (T, error) {
				var out T
				if len(data) != expectedLen {
					return out, fmt.Errorf("%w: quantized float vector expects %d bytes, got %d", ErrMalformedPayload, expectedLen, len(data))
				}
				base := unsafe.Pointer(&out)
				br := wire.BitReader{Src: data}
				for _, fi := range fields {
					u, err := br.ReadBits(bitWidth)
					if err != nil {
						return out, fmt.Errorf("%w: %v", ErrMalformedPayload, err)
					}
					f := wire.DequantizeFloat(uint32(u), minV, maxV, bits)
					if fi.float64 {
						*(*float64)(unsafe.Add(base, fi.offset)) = float64(f)
					} else {
						*(*float32)(unsafe.Add(base, fi.offset)) = f
					}
				}
				if err := br.Align(); err != nil {
					return out, fmt.Errorf("%w: %v", ErrMalformedPayload, err)
				}
				return out, nil
			},
		}
	}

	expectedLen := len(fields) * 4
	return layoutFastCodec[T]{
		capHint: expectedLen,
		encodeAppend: func(dst []byte, v T) ([]byte, error) {
			base := unsafe.Pointer(&v)
			for _, fi := range fields {
				var f float32
				if fi.float64 {
					f = float32(*(*float64)(unsafe.Add(base, fi.offset)))
				} else {
					f = *(*float32)(unsafe.Add(base, fi.offset))
				}
				if !isFiniteFloat32(f) {
					return nil, fmt.Errorf("%w: non-finite float32 in layout payload", ErrMalformedPayload)
				}
				dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(f))
			}
			return dst, nil
		},
		decode: func(data []byte) (T, error) {
			var out T
			if len(data) != expectedLen {
				return out, fmt.Errorf("%w: float vector expects %d bytes, got %d", ErrMalformedPayload, expectedLen, len(data))
			}
			base := unsafe.Pointer(&out)
			for i, fi := range fields {
				f := math.Float32frombits(binary.LittleEndian.Uint32(data[i*4 : i*4+4]))
				if !isFiniteFloat32(f) {
					return out, fmt.Errorf("%w: non-finite float32 in layout payload", ErrMalformedPayload)
				}
				if fi.float64 {
					*(*float64)(unsafe.Add(base, fi.offset)) = float64(f)
				} else {
					*(*float32)(unsafe.Add(base, fi.offset)) = f
				}
			}
			return out, nil
		},
	}
}

// buildDefaultInterpolator returns a reflection-free interpolator for T based on mode.
// Float32/float64 scalars and structs with exported float32/float64 fields blend smoothly;
// 4-float structs with InterpolateSlerp use shortest-arc spherical linear interpolation;
// non-float fields step at alpha >= 0.5.
func buildDefaultInterpolator[T any](mode InterpolationMode) func(a, b T, alpha float32) T {
	if mode == "" || mode == InterpolateNone {
		return nil
	}
	if mode == InterpolateStep {
		return func(a, b T, alpha float32) T {
			if clampAlpha(float64(alpha)) < 0.5 {
				return a
			}
			return b
		}
	}
	t := reflect.TypeFor[T]()
	if mode == InterpolateSlerp {
		if fields, ok := exportedFloatFields(t, 4); ok {
			allF32 := !fields[0].float64 && !fields[1].float64 && !fields[2].float64 && !fields[3].float64
			if allF32 {
				off0, off1, off2, off3 := fields[0].offset, fields[1].offset, fields[2].offset, fields[3].offset
				return func(a, b T, alpha float32) T {
					pa := unsafe.Pointer(&a)
					pb := unsafe.Pointer(&b)
					qa := [4]float64{
						float64(*(*float32)(unsafe.Add(pa, off0))),
						float64(*(*float32)(unsafe.Add(pa, off1))),
						float64(*(*float32)(unsafe.Add(pa, off2))),
						float64(*(*float32)(unsafe.Add(pa, off3))),
					}
					qb := [4]float64{
						float64(*(*float32)(unsafe.Add(pb, off0))),
						float64(*(*float32)(unsafe.Add(pb, off1))),
						float64(*(*float32)(unsafe.Add(pb, off2))),
						float64(*(*float32)(unsafe.Add(pb, off3))),
					}
					out := slerpQuat4(qa, qb, clampAlpha(float64(alpha)))
					var dst T
					pd := unsafe.Pointer(&dst)
					*(*float32)(unsafe.Add(pd, off0)) = float32(out[0])
					*(*float32)(unsafe.Add(pd, off1)) = float32(out[1])
					*(*float32)(unsafe.Add(pd, off2)) = float32(out[2])
					*(*float32)(unsafe.Add(pd, off3)) = float32(out[3])
					return dst
				}
			}
			return func(a, b T, alpha float32) T {
				pa := unsafe.Pointer(&a)
				pb := unsafe.Pointer(&b)
				var qa, qb [4]float64
				for i, fi := range fields {
					if fi.float64 {
						qa[i] = *(*float64)(unsafe.Add(pa, fi.offset))
						qb[i] = *(*float64)(unsafe.Add(pb, fi.offset))
					} else {
						qa[i] = float64(*(*float32)(unsafe.Add(pa, fi.offset)))
						qb[i] = float64(*(*float32)(unsafe.Add(pb, fi.offset)))
					}
				}
				out := slerpQuat4(qa, qb, clampAlpha(float64(alpha)))
				var dst T
				pd := unsafe.Pointer(&dst)
				for i, fi := range fields {
					if fi.float64 {
						*(*float64)(unsafe.Add(pd, fi.offset)) = out[i]
					} else {
						*(*float32)(unsafe.Add(pd, fi.offset)) = float32(out[i])
					}
				}
				return dst
			}
		}
	}
	isAngle := mode == InterpolateAngle
	if t.Kind() == reflect.Float32 {
		return func(a, b T, alpha float32) T {
			af := float64(*(*float32)(unsafe.Pointer(&a)))
			bf := float64(*(*float32)(unsafe.Pointer(&b)))
			var dst T
			*(*float32)(unsafe.Pointer(&dst)) = float32(blendFloat64(af, bf, float64(alpha), isAngle))
			return dst
		}
	}
	if t.Kind() == reflect.Float64 {
		return func(a, b T, alpha float32) T {
			af := *(*float64)(unsafe.Pointer(&a))
			bf := *(*float64)(unsafe.Pointer(&b))
			var dst T
			*(*float64)(unsafe.Pointer(&dst)) = blendFloat64(af, bf, float64(alpha), isAngle)
			return dst
		}
	}
	if t.Kind() == reflect.Struct {
		var floatFields []floatFieldInfo
		allF32 := true
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			switch f.Type.Kind() {
			case reflect.Float32:
				floatFields = append(floatFields, floatFieldInfo{offset: f.Offset, float64: false})
			case reflect.Float64:
				floatFields = append(floatFields, floatFieldInfo{offset: f.Offset, float64: true})
				allF32 = false
			}
		}
		if len(floatFields) > 0 {
			if allF32 {
				offsets := make([]uintptr, len(floatFields))
				for i, fi := range floatFields {
					offsets[i] = fi.offset
				}
				return func(a, b T, alpha float32) T {
					al := clampAlpha(float64(alpha))
					var dst T
					if al < 0.5 {
						dst = a
					} else {
						dst = b
					}
					pa := unsafe.Pointer(&a)
					pb := unsafe.Pointer(&b)
					pd := unsafe.Pointer(&dst)
					for _, off := range offsets {
						af := float64(*(*float32)(unsafe.Add(pa, off)))
						bf := float64(*(*float32)(unsafe.Add(pb, off)))
						*(*float32)(unsafe.Add(pd, off)) = float32(blendFloat64(af, bf, al, isAngle))
					}
					return dst
				}
			}
			return func(a, b T, alpha float32) T {
				al := clampAlpha(float64(alpha))
				var dst T
				if al < 0.5 {
					dst = a
				} else {
					dst = b
				}
				pa := unsafe.Pointer(&a)
				pb := unsafe.Pointer(&b)
				pd := unsafe.Pointer(&dst)
				for _, fi := range floatFields {
					if fi.float64 {
						af := *(*float64)(unsafe.Add(pa, fi.offset))
						bf := *(*float64)(unsafe.Add(pb, fi.offset))
						*(*float64)(unsafe.Add(pd, fi.offset)) = blendFloat64(af, bf, al, isAngle)
					} else {
						af := float64(*(*float32)(unsafe.Add(pa, fi.offset)))
						bf := float64(*(*float32)(unsafe.Add(pb, fi.offset)))
						*(*float32)(unsafe.Add(pd, fi.offset)) = float32(blendFloat64(af, bf, al, isAngle))
					}
				}
				return dst
			}
		}
	}
	return func(a, b T, alpha float32) T {
		if clampAlpha(float64(alpha)) < 0.5 {
			return a
		}
		return b
	}
}

// hermiteScalar64 evaluates a non-uniform cubic Hermite / Catmull-Rom segment
// between a and b over interval dtMid using optional neighboring samples prev
// (at distance dtPrev before a) and next (at distance dtNext after b).
func hermiteScalar64(hasPrev bool, prev, dtPrev, a, b, dtMid float64, hasNext bool, next, dtNext, alpha float64) float64 {
	al := clampAlpha(alpha)
	if !isFiniteFloat64(a) || !isFiniteFloat64(b) || !isFiniteFloat64(dtMid) || dtMid <= 0 {
		return blendFloat64(a, b, al, false)
	}
	var m0, m1 float64
	if hasPrev && isFiniteFloat64(prev) && isFiniteFloat64(dtPrev) && dtPrev > 0 {
		m0 = (b - prev) / (dtPrev + dtMid)
	} else {
		m0 = (b - a) / dtMid
	}
	if hasNext && isFiniteFloat64(next) && isFiniteFloat64(dtNext) && dtNext > 0 {
		m1 = (next - a) / (dtMid + dtNext)
	} else {
		m1 = (b - a) / dtMid
	}
	if !isFiniteFloat64(m0) || !isFiniteFloat64(m1) {
		return blendFloat64(a, b, al, false)
	}
	u := al
	u2 := u * u
	u3 := u2 * u
	h00 := 2*u3 - 3*u2 + 1
	h10 := u3 - 2*u2 + u
	h01 := -2*u3 + 3*u2
	h11 := u3 - u2
	res := h00*a + h10*dtMid*m0 + h01*b + h11*dtMid*m1
	if !isFiniteFloat64(res) {
		return blendFloat64(a, b, al, false)
	}
	return res
}

func extrapScalar64(prev, latest, dtTicks, effTicks float64, angle bool) float64 {
	if !isFiniteFloat64(latest) {
		return 0
	}
	if !isFiniteFloat64(prev) || !isFiniteFloat64(dtTicks) || dtTicks <= 0 || !isFiniteFloat64(effTicks) || effTicks <= 0 {
		return latest
	}
	diff := latest - prev
	if angle {
		if diff <= -math.Pi || diff >= math.Pi || !isFiniteFloat64(diff) {
			diff = math.Remainder(diff, 2*math.Pi)
		}
	}
	if !isFiniteFloat64(diff) {
		return latest
	}
	res := latest + (diff/dtTicks)*effTicks
	if !isFiniteFloat64(res) {
		return latest
	}
	return res
}

// buildDefaultCatmullRom returns a reflection-free cubic Hermite / Catmull-Rom
// evaluator for float scalars and structs containing exported float32/float64
// fields (such as 2D or 3D positions/transforms). Returns nil for other types.
func buildDefaultCatmullRom[T any]() func(hasPrev bool, prev T, dtPrev float64, a, b T, dtMid float64, hasNext bool, next T, dtNext float64, alpha float32) T {
	t := reflect.TypeFor[T]()
	if t.Kind() == reflect.Float32 {
		return func(hasPrev bool, prev T, dtPrev float64, a, b T, dtMid float64, hasNext bool, next T, dtNext float64, alpha float32) T {
			var dst T
			*(*float32)(unsafe.Pointer(&dst)) = float32(hermiteScalar64(
				hasPrev, float64(*(*float32)(unsafe.Pointer(&prev))), dtPrev,
				float64(*(*float32)(unsafe.Pointer(&a))), float64(*(*float32)(unsafe.Pointer(&b))), dtMid,
				hasNext, float64(*(*float32)(unsafe.Pointer(&next))), dtNext,
				float64(alpha),
			))
			return dst
		}
	}
	if t.Kind() == reflect.Float64 {
		return func(hasPrev bool, prev T, dtPrev float64, a, b T, dtMid float64, hasNext bool, next T, dtNext float64, alpha float32) T {
			var dst T
			*(*float64)(unsafe.Pointer(&dst)) = hermiteScalar64(
				hasPrev, *(*float64)(unsafe.Pointer(&prev)), dtPrev,
				*(*float64)(unsafe.Pointer(&a)), *(*float64)(unsafe.Pointer(&b)), dtMid,
				hasNext, *(*float64)(unsafe.Pointer(&next)), dtNext,
				float64(alpha),
			)
			return dst
		}
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	var floatFields []floatFieldInfo
	allF32 := true
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		switch f.Type.Kind() {
		case reflect.Float32:
			floatFields = append(floatFields, floatFieldInfo{offset: f.Offset, float64: false})
		case reflect.Float64:
			floatFields = append(floatFields, floatFieldInfo{offset: f.Offset, float64: true})
			allF32 = false
		}
	}
	if len(floatFields) == 0 {
		return nil
	}
	if allF32 {
		offsets := make([]uintptr, len(floatFields))
		for i, fi := range floatFields {
			offsets[i] = fi.offset
		}
		return func(hasPrev bool, prev T, dtPrev float64, a, b T, dtMid float64, hasNext bool, next T, dtNext float64, alpha float32) T {
			al := clampAlpha(float64(alpha))
			var dst T
			if al < 0.5 {
				dst = a
			} else {
				dst = b
			}
			pp := unsafe.Pointer(&prev)
			pa := unsafe.Pointer(&a)
			pb := unsafe.Pointer(&b)
			pn := unsafe.Pointer(&next)
			pd := unsafe.Pointer(&dst)
			for _, off := range offsets {
				*(*float32)(unsafe.Add(pd, off)) = float32(hermiteScalar64(
					hasPrev, float64(*(*float32)(unsafe.Add(pp, off))), dtPrev,
					float64(*(*float32)(unsafe.Add(pa, off))), float64(*(*float32)(unsafe.Add(pb, off))), dtMid,
					hasNext, float64(*(*float32)(unsafe.Add(pn, off))), dtNext,
					al,
				))
			}
			return dst
		}
	}
	return func(hasPrev bool, prev T, dtPrev float64, a, b T, dtMid float64, hasNext bool, next T, dtNext float64, alpha float32) T {
		al := clampAlpha(float64(alpha))
		var dst T
		if al < 0.5 {
			dst = a
		} else {
			dst = b
		}
		pp := unsafe.Pointer(&prev)
		pa := unsafe.Pointer(&a)
		pb := unsafe.Pointer(&b)
		pn := unsafe.Pointer(&next)
		pd := unsafe.Pointer(&dst)
		for _, fi := range floatFields {
			if fi.float64 {
				*(*float64)(unsafe.Add(pd, fi.offset)) = hermiteScalar64(
					hasPrev, *(*float64)(unsafe.Add(pp, fi.offset)), dtPrev,
					*(*float64)(unsafe.Add(pa, fi.offset)), *(*float64)(unsafe.Add(pb, fi.offset)), dtMid,
					hasNext, *(*float64)(unsafe.Add(pn, fi.offset)), dtNext,
					al,
				)
			} else {
				*(*float32)(unsafe.Add(pd, fi.offset)) = float32(hermiteScalar64(
					hasPrev, float64(*(*float32)(unsafe.Add(pp, fi.offset))), dtPrev,
					float64(*(*float32)(unsafe.Add(pa, fi.offset))), float64(*(*float32)(unsafe.Add(pb, fi.offset))), dtMid,
					hasNext, float64(*(*float32)(unsafe.Add(pn, fi.offset))), dtNext,
					al,
				))
			}
		}
		return dst
	}
}

// buildDefaultExtrapolator returns a reflection-free dead-reckoning extrapolator
// for float scalars and structs containing exported float32/float64 fields.
func buildDefaultExtrapolator[T any](angle bool) func(prev, latest T, dtTicks, effTicks float64) T {
	t := reflect.TypeFor[T]()
	if t.Kind() == reflect.Float32 {
		return func(prev, latest T, dtTicks, effTicks float64) T {
			var dst T
			*(*float32)(unsafe.Pointer(&dst)) = float32(extrapScalar64(
				float64(*(*float32)(unsafe.Pointer(&prev))),
				float64(*(*float32)(unsafe.Pointer(&latest))),
				dtTicks, effTicks, angle,
			))
			return dst
		}
	}
	if t.Kind() == reflect.Float64 {
		return func(prev, latest T, dtTicks, effTicks float64) T {
			var dst T
			*(*float64)(unsafe.Pointer(&dst)) = extrapScalar64(
				*(*float64)(unsafe.Pointer(&prev)),
				*(*float64)(unsafe.Pointer(&latest)),
				dtTicks, effTicks, angle,
			)
			return dst
		}
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	var floatFields []floatFieldInfo
	allF32 := true
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		switch f.Type.Kind() {
		case reflect.Float32:
			floatFields = append(floatFields, floatFieldInfo{offset: f.Offset, float64: false})
		case reflect.Float64:
			floatFields = append(floatFields, floatFieldInfo{offset: f.Offset, float64: true})
			allF32 = false
		}
	}
	if len(floatFields) == 0 {
		return nil
	}
	if allF32 {
		offsets := make([]uintptr, len(floatFields))
		for i, fi := range floatFields {
			offsets[i] = fi.offset
		}
		return func(prev, latest T, dtTicks, effTicks float64) T {
			dst := latest
			pp := unsafe.Pointer(&prev)
			pl := unsafe.Pointer(&latest)
			pd := unsafe.Pointer(&dst)
			for _, off := range offsets {
				*(*float32)(unsafe.Add(pd, off)) = float32(extrapScalar64(
					float64(*(*float32)(unsafe.Add(pp, off))),
					float64(*(*float32)(unsafe.Add(pl, off))),
					dtTicks, effTicks, angle,
				))
			}
			return dst
		}
	}
	return func(prev, latest T, dtTicks, effTicks float64) T {
		dst := latest
		pp := unsafe.Pointer(&prev)
		pl := unsafe.Pointer(&latest)
		pd := unsafe.Pointer(&dst)
		for _, fi := range floatFields {
			if fi.float64 {
				*(*float64)(unsafe.Add(pd, fi.offset)) = extrapScalar64(
					*(*float64)(unsafe.Add(pp, fi.offset)),
					*(*float64)(unsafe.Add(pl, fi.offset)),
					dtTicks, effTicks, angle,
				)
			} else {
				*(*float32)(unsafe.Add(pd, fi.offset)) = float32(extrapScalar64(
					float64(*(*float32)(unsafe.Add(pp, fi.offset))),
					float64(*(*float32)(unsafe.Add(pl, fi.offset))),
					dtTicks, effTicks, angle,
				))
			}
		}
		return dst
	}
}

func clampAlpha(alpha float64) float64 {
	if math.IsNaN(alpha) || alpha <= 0 {
		return 0
	}
	if alpha >= 1 {
		return 1
	}
	return alpha
}

func slerpQuat4(a, b [4]float64, alpha float64) [4]float64 {
	aNorm, aOK := normalizeQuat4(a)
	bNorm, bOK := normalizeQuat4(b)
	switch {
	case !aOK && !bOK:
		return [4]float64{0, 0, 0, 1}
	case !aOK:
		return bNorm
	case !bOK:
		return aNorm
	}
	dot := aNorm[0]*bNorm[0] + aNorm[1]*bNorm[1] + aNorm[2]*bNorm[2] + aNorm[3]*bNorm[3]
	if dot < 0 {
		dot = -dot
		for i := range bNorm {
			bNorm[i] = -bNorm[i]
		}
	}
	if dot > 0.9995 {
		var out [4]float64
		for i := range out {
			out[i] = aNorm[i] + (bNorm[i]-aNorm[i])*alpha
		}
		if norm, ok := normalizeQuat4(out); ok {
			return norm
		}
		return aNorm
	}
	if dot > 1 {
		dot = 1
	}
	theta0 := math.Acos(dot)
	theta := theta0 * alpha
	sinTheta0 := math.Sin(theta0)
	if sinTheta0 == 0 || !isFiniteFloat64(sinTheta0) {
		return aNorm
	}
	s0 := math.Cos(theta) - dot*math.Sin(theta)/sinTheta0
	s1 := math.Sin(theta) / sinTheta0
	var out [4]float64
	for i := range out {
		out[i] = s0*aNorm[i] + s1*bNorm[i]
	}
	if norm, ok := normalizeQuat4(out); ok {
		return norm
	}
	return aNorm
}

func normalizeQuat4(q [4]float64) ([4]float64, bool) {
	for _, v := range q {
		if !isFiniteFloat64(v) {
			return [4]float64{}, false
		}
	}
	sq := q[0]*q[0] + q[1]*q[1] + q[2]*q[2] + q[3]*q[3]
	if sq == 0 || !isFiniteFloat64(sq) {
		return [4]float64{}, false
	}
	inv := 1 / math.Sqrt(sq)
	return [4]float64{q[0] * inv, q[1] * inv, q[2] * inv, q[3] * inv}, true
}

func blendFloat64(a, b, alpha float64, angle bool) float64 {
	al := clampAlpha(alpha)
	aFinite := isFiniteFloat64(a)
	bFinite := isFiniteFloat64(b)
	switch {
	case !aFinite && !bFinite:
		return 0
	case !aFinite:
		return b
	case !bFinite:
		return a
	}
	if angle {
		diff := b - a
		if diff <= -math.Pi || diff >= math.Pi || !isFiniteFloat64(diff) {
			diff = math.Remainder(diff, 2*math.Pi)
		}
		if !isFiniteFloat64(diff) {
			return a
		}
		res := a + diff*al
		if !isFiniteFloat64(res) {
			return a
		}
		return res
	}
	diff := b - a
	if !isFiniteFloat64(diff) {
		return a*(1-al) + b*al
	}
	res := a + diff*al
	if !isFiniteFloat64(res) {
		return a
	}
	return res
}

type eqFieldKind uint8

const (
	eqBytes eqFieldKind = iota
	eqString
)

type eqSpan struct {
	offset uintptr
	size   uintptr
	kind   eqFieldKind
}

func collectNoFloatEqSpans(t reflect.Type, baseOffset uintptr, out *[]eqSpan) bool {
	if !t.Comparable() {
		return false
	}
	switch t.Kind() {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		sz := t.Size()
		if sz == 0 {
			return true
		}
		if n := len(*out); n > 0 && (*out)[n-1].kind == eqBytes && (*out)[n-1].offset+(*out)[n-1].size == baseOffset {
			(*out)[n-1].size += sz
		} else {
			*out = append(*out, eqSpan{offset: baseOffset, size: sz, kind: eqBytes})
		}
		return true
	case reflect.String:
		*out = append(*out, eqSpan{offset: baseOffset, kind: eqString})
		return true
	case reflect.Array:
		elem := t.Elem()
		elemSize := elem.Size()
		for i := range t.Len() {
			if !collectNoFloatEqSpans(elem, baseOffset+uintptr(i)*elemSize, out) {
				return false
			}
		}
		return true
	case reflect.Struct:
		for i := range t.NumField() {
			f := t.Field(i)
			if !collectNoFloatEqSpans(f.Type, baseOffset+f.Offset, out) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// buildNoFloatEqual returns a reflection-free, zero-allocation equality comparator for T
// when T consists solely of non-float comparable values (integers, bools, strings, arrays,
// structs thereof). Used to skip redundant JSON marshaling on unchanged OnChange components.
func buildNoFloatEqual[T any](t reflect.Type) func(a, b *T) bool {
	var spans []eqSpan
	if !collectNoFloatEqSpans(t, 0, &spans) {
		return nil
	}
	if len(spans) == 0 {
		return func(_, _ *T) bool { return true }
	}
	if len(spans) == 1 && spans[0].kind == eqBytes && spans[0].offset == 0 {
		sz := spans[0].size
		switch sz {
		case 1:
			return func(a, b *T) bool { return *(*uint8)(unsafe.Pointer(a)) == *(*uint8)(unsafe.Pointer(b)) }
		case 2:
			return func(a, b *T) bool { return *(*uint16)(unsafe.Pointer(a)) == *(*uint16)(unsafe.Pointer(b)) }
		case 4:
			return func(a, b *T) bool { return *(*uint32)(unsafe.Pointer(a)) == *(*uint32)(unsafe.Pointer(b)) }
		case 8:
			return func(a, b *T) bool { return *(*uint64)(unsafe.Pointer(a)) == *(*uint64)(unsafe.Pointer(b)) }
		case 16:
			return func(a, b *T) bool {
				pa := (*[2]uint64)(unsafe.Pointer(a))
				pb := (*[2]uint64)(unsafe.Pointer(b))
				return pa[0] == pb[0] && pa[1] == pb[1]
			}
		default:
			return func(a, b *T) bool {
				return bytes.Equal(unsafe.Slice((*byte)(unsafe.Pointer(a)), sz), unsafe.Slice((*byte)(unsafe.Pointer(b)), sz))
			}
		}
	}
	return func(a, b *T) bool {
		pa := unsafe.Pointer(a)
		pb := unsafe.Pointer(b)
		for _, sp := range spans {
			if sp.kind == eqString {
				if *(*string)(unsafe.Add(pa, sp.offset)) != *(*string)(unsafe.Add(pb, sp.offset)) {
					return false
				}
			} else if !bytes.Equal(unsafe.Slice((*byte)(unsafe.Add(pa, sp.offset)), sp.size), unsafe.Slice((*byte)(unsafe.Add(pb, sp.offset)), sp.size)) {
				return false
			}
		}
		return true
	}
}
