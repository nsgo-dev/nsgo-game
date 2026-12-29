package worldsync

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sync"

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

// layoutFastCodec extends LayoutCodec with pointer-based zero-allocation append/decode helpers for internal hot paths.
type layoutFastCodec[T any] struct {
	encodeAppendPtr func(dst []byte, v *T) ([]byte, error)
	decodeInto      func(data []byte, dst *T) error
	capHint         int
}

func (fc layoutFastCodec[T]) encodeAppend(dst []byte, v T) ([]byte, error) {
	return fc.encodeAppendPtr(dst, &v)
}

func (fc layoutFastCodec[T]) toLayoutCodec() LayoutCodec[T] {
	capHint := fc.capHint
	encPtr := fc.encodeAppendPtr
	decInto := fc.decodeInto
	pool := sync.Pool{New: func() any { return new(T) }}
	return LayoutCodec[T]{
		Encode: func(v T) ([]byte, error) {
			box := pool.Get().(*T)
			*box = v
			out, err := encPtr(make([]byte, 0, capHint), box)
			var zero T
			*box = zero
			pool.Put(box)
			return out, err
		},
		Decode: func(data []byte) (T, error) {
			box := pool.Get().(*T)
			var zero T
			*box = zero
			err := decInto(data, box)
			out := *box
			*box = zero
			pool.Put(box)
			return out, err
		},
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
			if t == reflect.TypeFor[uint8]() {
				return layoutFastCodec[T]{
					capHint: 1,
					encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
						return append(dst, *any(v).(*uint8)), nil
					},
					decodeInto: func(data []byte, dst *T) error {
						if len(data) != 1 {
							return fmt.Errorf("worldsync: u8 field %q expects 1 byte, got %d", field.Name, len(data))
						}
						*any(dst).(*uint8) = data[0]
						return nil
					},
				}, true
			}
			return layoutFastCodec[T]{
				capHint: 1,
				encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
					return append(dst, uint8(reflect.ValueOf(v).Elem().Uint())), nil
				},
				decodeInto: func(data []byte, dst *T) error {
					if len(data) != 1 {
						return fmt.Errorf("worldsync: u8 field %q expects 1 byte, got %d", field.Name, len(data))
					}
					reflect.ValueOf(dst).Elem().SetUint(uint64(data[0]))
					return nil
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
	maxVal := uint64(math.MaxUint64)
	switch kind {
	case reflect.Uint8:
		maxVal = math.MaxUint8
	case reflect.Uint16:
		maxVal = math.MaxUint16
	case reflect.Uint32:
		maxVal = math.MaxUint32
	case reflect.Uint:
		maxVal = uint64(^uint(0))
	}
	switch t {
	case reflect.TypeFor[uint8]():
		return layoutFastCodec[T]{
			capHint: binary.MaxVarintLen64,
			encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
				return binary.AppendUvarint(dst, uint64(*any(v).(*uint8))), nil
			},
			decodeInto: func(data []byte, dst *T) error {
				u, n := binary.Uvarint(data)
				if n <= 0 || n != len(data) {
					return fmt.Errorf("worldsync: invalid uvarint for field %q", fieldName)
				}
				if u > math.MaxUint8 {
					return fmt.Errorf("worldsync: uvarint %d overflows %s", u, t)
				}
				*any(dst).(*uint8) = uint8(u)
				return nil
			},
		}
	case reflect.TypeFor[uint16]():
		return layoutFastCodec[T]{
			capHint: binary.MaxVarintLen64,
			encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
				return binary.AppendUvarint(dst, uint64(*any(v).(*uint16))), nil
			},
			decodeInto: func(data []byte, dst *T) error {
				u, n := binary.Uvarint(data)
				if n <= 0 || n != len(data) {
					return fmt.Errorf("worldsync: invalid uvarint for field %q", fieldName)
				}
				if u > math.MaxUint16 {
					return fmt.Errorf("worldsync: uvarint %d overflows %s", u, t)
				}
				*any(dst).(*uint16) = uint16(u)
				return nil
			},
		}
	case reflect.TypeFor[uint32]():
		return layoutFastCodec[T]{
			capHint: binary.MaxVarintLen64,
			encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
				return binary.AppendUvarint(dst, uint64(*any(v).(*uint32))), nil
			},
			decodeInto: func(data []byte, dst *T) error {
				u, n := binary.Uvarint(data)
				if n <= 0 || n != len(data) {
					return fmt.Errorf("worldsync: invalid uvarint for field %q", fieldName)
				}
				if u > math.MaxUint32 {
					return fmt.Errorf("worldsync: uvarint %d overflows %s", u, t)
				}
				*any(dst).(*uint32) = uint32(u)
				return nil
			},
		}
	case reflect.TypeFor[uint64]():
		return layoutFastCodec[T]{
			capHint: binary.MaxVarintLen64,
			encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
				return binary.AppendUvarint(dst, *any(v).(*uint64)), nil
			},
			decodeInto: func(data []byte, dst *T) error {
				u, n := binary.Uvarint(data)
				if n <= 0 || n != len(data) {
					return fmt.Errorf("worldsync: invalid uvarint for field %q", fieldName)
				}
				*any(dst).(*uint64) = u
				return nil
			},
		}
	case reflect.TypeFor[uint]():
		return layoutFastCodec[T]{
			capHint: binary.MaxVarintLen64,
			encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
				return binary.AppendUvarint(dst, uint64(*any(v).(*uint))), nil
			},
			decodeInto: func(data []byte, dst *T) error {
				u, n := binary.Uvarint(data)
				if n <= 0 || n != len(data) {
					return fmt.Errorf("worldsync: invalid uvarint for field %q", fieldName)
				}
				if u > uint64(^uint(0)) {
					return fmt.Errorf("worldsync: uvarint %d overflows %s", u, t)
				}
				*any(dst).(*uint) = uint(u)
				return nil
			},
		}
	}
	return layoutFastCodec[T]{
		capHint: binary.MaxVarintLen64,
		encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
			return binary.AppendUvarint(dst, reflect.ValueOf(v).Elem().Uint()), nil
		},
		decodeInto: func(data []byte, dst *T) error {
			u, n := binary.Uvarint(data)
			if n <= 0 || n != len(data) {
				return fmt.Errorf("worldsync: invalid uvarint for field %q", fieldName)
			}
			if u > maxVal {
				return fmt.Errorf("worldsync: uvarint %d overflows %s", u, t)
			}
			reflect.ValueOf(dst).Elem().SetUint(u)
			return nil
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
	index   int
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
			fields = append(fields, floatFieldInfo{index: i, float64: false})
		case reflect.Float64:
			fields = append(fields, floatFieldInfo{index: i, float64: true})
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
	i0, i1, i2, i3 := fields[0].index, fields[1].index, fields[2].index, fields[3].index
	if allF32 {
		return layoutFastCodec[T]{
			capHint: expectedBytes,
			encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
				rv := reflect.ValueOf(v).Elem()
				x := float32(rv.Field(i0).Float())
				y := float32(rv.Field(i1).Float())
				z := float32(rv.Field(i2).Float())
				w := float32(rv.Field(i3).Float())
				if !isFiniteFloat32(x) || !isFiniteFloat32(y) || !isFiniteFloat32(z) || !isFiniteFloat32(w) {
					return nil, fmt.Errorf("%w: non-finite float32 in quat layout payload", ErrMalformedPayload)
				}
				packed := wire.QuantizeQuat(x, y, z, w, bitsPerComp)
				bw := wire.BitWriter{Dst: dst}
				bw.WriteBits(packed, totalBits)
				return bw.Flush(), nil
			},
			decodeInto: func(data []byte, dst *T) error {
				if len(data) != expectedBytes {
					return fmt.Errorf("%w: quat payload expects %d bytes, got %d", ErrMalformedPayload, expectedBytes, len(data))
				}
				br := wire.BitReader{Src: data}
				packed, err := br.ReadBits(totalBits)
				if err != nil {
					return fmt.Errorf("%w: %v", ErrMalformedPayload, err)
				}
				if err := br.Align(); err != nil {
					return fmt.Errorf("%w: %v", ErrMalformedPayload, err)
				}
				x, y, z, w := wire.DequantizeQuat(packed, bitsPerComp)
				rv := reflect.ValueOf(dst).Elem()
				rv.Field(i0).SetFloat(float64(x))
				rv.Field(i1).SetFloat(float64(y))
				rv.Field(i2).SetFloat(float64(z))
				rv.Field(i3).SetFloat(float64(w))
				return nil
			},
		}
	}
	return layoutFastCodec[T]{
		capHint: expectedBytes,
		encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
			rv := reflect.ValueOf(v).Elem()
			var q [4]float32
			for i, fi := range fields {
				f := rv.Field(fi.index).Float()
				f32 := float32(f)
				if fi.float64 {
					if !isFiniteFloat64(f) || !isFiniteFloat32(f32) {
						return nil, fmt.Errorf("%w: non-finite float64 in quat layout payload", ErrMalformedPayload)
					}
				} else if !isFiniteFloat32(f32) {
					return nil, fmt.Errorf("%w: non-finite float32 in quat layout payload", ErrMalformedPayload)
				}
				q[i] = f32
			}
			packed := wire.QuantizeQuat(q[0], q[1], q[2], q[3], bitsPerComp)
			bw := wire.BitWriter{Dst: dst}
			bw.WriteBits(packed, totalBits)
			return bw.Flush(), nil
		},
		decodeInto: func(data []byte, dst *T) error {
			if len(data) != expectedBytes {
				return fmt.Errorf("%w: quat payload expects %d bytes, got %d", ErrMalformedPayload, expectedBytes, len(data))
			}
			br := wire.BitReader{Src: data}
			packed, err := br.ReadBits(totalBits)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrMalformedPayload, err)
			}
			if err := br.Align(); err != nil {
				return fmt.Errorf("%w: %v", ErrMalformedPayload, err)
			}
			x, y, z, w := wire.DequantizeQuat(packed, bitsPerComp)
			vals := [4]float32{x, y, z, w}
			rv := reflect.ValueOf(dst).Elem()
			for i, fi := range fields {
				rv.Field(fi.index).SetFloat(float64(vals[i]))
			}
			return nil
		},
	}
}

func scalarFloat32LayoutFastCodec[T any](q *netplay.LayoutQuantization) layoutFastCodec[T] {
	minV, maxV, bits, useQuant := quantRange(q)
	exactF32 := reflect.TypeFor[T]() == reflect.TypeFor[float32]()
	readF32 := func(v *T) float32 {
		if exactF32 {
			return *any(v).(*float32)
		}
		return float32(reflect.ValueOf(v).Elem().Float())
	}
	writeF32 := func(dst *T, f float32) {
		if exactF32 {
			*any(dst).(*float32) = f
			return
		}
		reflect.ValueOf(dst).Elem().SetFloat(float64(f))
	}
	if useQuant {
		expectedBytes := bitPackedByteLen(bits)
		bitWidth := uint8(bits)
		fq := wire.NewFloatQuantizer(minV, maxV, bits)
		return layoutFastCodec[T]{
			capHint: expectedBytes,
			encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
				u := fq.Quantize(readF32(v))
				bw := wire.BitWriter{Dst: dst}
				bw.WriteBits(uint64(u), bitWidth)
				return bw.Flush(), nil
			},
			decodeInto: func(data []byte, dst *T) error {
				if len(data) != expectedBytes {
					return fmt.Errorf("%w: invalid quantized float32 payload length %d", ErrMalformedPayload, len(data))
				}
				br := wire.BitReader{Src: data}
				u, err := br.ReadBits(bitWidth)
				if err != nil {
					return fmt.Errorf("%w: invalid quantized float32 payload", ErrMalformedPayload)
				}
				if err := br.Align(); err != nil {
					return fmt.Errorf("%w: invalid quantized float32 payload padding", ErrMalformedPayload)
				}
				writeF32(dst, fq.Dequantize(uint32(u)))
				return nil
			},
		}
	}
	return layoutFastCodec[T]{
		capHint: 4,
		encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
			f := readF32(v)
			if !isFiniteFloat32(f) {
				return nil, fmt.Errorf("%w: non-finite float32 in layout payload", ErrMalformedPayload)
			}
			return binary.LittleEndian.AppendUint32(dst, math.Float32bits(f)), nil
		},
		decodeInto: func(data []byte, dst *T) error {
			if len(data) != 4 {
				return fmt.Errorf("%w: float32 expects 4 bytes, got %d", ErrMalformedPayload, len(data))
			}
			f := math.Float32frombits(binary.LittleEndian.Uint32(data))
			if !isFiniteFloat32(f) {
				return fmt.Errorf("%w: non-finite float32 in layout payload", ErrMalformedPayload)
			}
			writeF32(dst, f)
			return nil
		},
	}
}

func structFloatLayoutFastCodec[T any](fields []floatFieldInfo, q *netplay.LayoutQuantization) layoutFastCodec[T] {
	minV, maxV, bits, useQuant := quantRange(q)
	indices := make([]int, len(fields))
	for i, fi := range fields {
		indices[i] = fi.index
	}
	if useQuant {
		expectedLen := bitPackedByteLen(len(indices) * bits)
		bitWidth := uint8(bits)
		fq := wire.NewFloatQuantizer(minV, maxV, bits)
		return layoutFastCodec[T]{
			capHint: expectedLen,
			encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
				rv := reflect.ValueOf(v).Elem()
				bw := wire.BitWriter{Dst: dst}
				for _, idx := range indices {
					f := float32(rv.Field(idx).Float())
					u := fq.Quantize(f)
					bw.WriteBits(uint64(u), bitWidth)
				}
				return bw.Flush(), nil
			},
			decodeInto: func(data []byte, dst *T) error {
				if len(data) != expectedLen {
					return fmt.Errorf("%w: quantized float vector expects %d bytes, got %d", ErrMalformedPayload, expectedLen, len(data))
				}
				rv := reflect.ValueOf(dst).Elem()
				br := wire.BitReader{Src: data}
				for _, idx := range indices {
					u, err := br.ReadBits(bitWidth)
					if err != nil {
						return fmt.Errorf("%w: %v", ErrMalformedPayload, err)
					}
					rv.Field(idx).SetFloat(float64(fq.Dequantize(uint32(u))))
				}
				if err := br.Align(); err != nil {
					return fmt.Errorf("%w: %v", ErrMalformedPayload, err)
				}
				return nil
			},
		}
	}

	expectedLen := len(indices) * 4
	return layoutFastCodec[T]{
		capHint: expectedLen,
		encodeAppendPtr: func(dst []byte, v *T) ([]byte, error) {
			rv := reflect.ValueOf(v).Elem()
			for _, idx := range indices {
				f := float32(rv.Field(idx).Float())
				if !isFiniteFloat32(f) {
					return nil, fmt.Errorf("%w: non-finite float32 in layout payload", ErrMalformedPayload)
				}
				dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(f))
			}
			return dst, nil
		},
		decodeInto: func(data []byte, dst *T) error {
			if len(data) < expectedLen {
				return fmt.Errorf("%w: truncated float vector payload", ErrMalformedPayload)
			}
			if len(data) > expectedLen {
				return fmt.Errorf("%w: trailing bytes in float vector payload", ErrMalformedPayload)
			}
			rv := reflect.ValueOf(dst).Elem()
			for i, idx := range indices {
				f := math.Float32frombits(binary.LittleEndian.Uint32(data[i*4 : i*4+4]))
				if !isFiniteFloat32(f) {
					return fmt.Errorf("%w: non-finite float32 in layout payload", ErrMalformedPayload)
				}
				rv.Field(idx).SetFloat(float64(f))
			}
			return nil
		},
	}
}

func buildDefaultInterpolatorRV[T any](mode InterpolationMode) func(dst, a, b reflect.Value, alpha float32) {
	if mode == "" || mode == InterpolateNone || mode == InterpolateStep {
		return nil
	}
	t := reflect.TypeFor[T]()
	if mode == InterpolateSlerp {
		if fields, ok := exportedFloatFields(t, 4); ok {
			i0, i1, i2, i3 := fields[0].index, fields[1].index, fields[2].index, fields[3].index
			return func(dst, a, b reflect.Value, alpha float32) {
				qa := [4]float64{
					a.Field(i0).Float(),
					a.Field(i1).Float(),
					a.Field(i2).Float(),
					a.Field(i3).Float(),
				}
				qb := [4]float64{
					b.Field(i0).Float(),
					b.Field(i1).Float(),
					b.Field(i2).Float(),
					b.Field(i3).Float(),
				}
				out := slerpQuat4(qa, qb, clampAlpha(float64(alpha)))
				dst.Field(i0).SetFloat(out[0])
				dst.Field(i1).SetFloat(out[1])
				dst.Field(i2).SetFloat(out[2])
				dst.Field(i3).SetFloat(out[3])
			}
		}
	}
	isAngle := mode == InterpolateAngle
	if t.Kind() == reflect.Struct {
		var indices []int
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			if k := f.Type.Kind(); k == reflect.Float32 || k == reflect.Float64 {
				indices = append(indices, i)
			}
		}
		if len(indices) == 2 {
			i0, i1 := indices[0], indices[1]
			return func(dst, a, b reflect.Value, alpha float32) {
				al := clampAlpha(float64(alpha))
				dst.Field(i0).SetFloat(blendFloat64(a.Field(i0).Float(), b.Field(i0).Float(), al, isAngle))
				dst.Field(i1).SetFloat(blendFloat64(a.Field(i1).Float(), b.Field(i1).Float(), al, isAngle))
			}
		}
		if len(indices) == 3 {
			i0, i1, i2 := indices[0], indices[1], indices[2]
			return func(dst, a, b reflect.Value, alpha float32) {
				al := clampAlpha(float64(alpha))
				dst.Field(i0).SetFloat(blendFloat64(a.Field(i0).Float(), b.Field(i0).Float(), al, isAngle))
				dst.Field(i1).SetFloat(blendFloat64(a.Field(i1).Float(), b.Field(i1).Float(), al, isAngle))
				dst.Field(i2).SetFloat(blendFloat64(a.Field(i2).Float(), b.Field(i2).Float(), al, isAngle))
			}
		}
		if len(indices) > 0 {
			return func(dst, a, b reflect.Value, alpha float32) {
				al := clampAlpha(float64(alpha))
				for _, idx := range indices {
					dst.Field(idx).SetFloat(blendFloat64(a.Field(idx).Float(), b.Field(idx).Float(), al, isAngle))
				}
			}
		}
	}
	return nil
}

func buildDefaultInterpolator[T any](mode InterpolationMode) func(a, b T, alpha float32) T {
	fn := buildDefaultInterpolatorPtr[T](mode)
	if fn == nil {
		return nil
	}
	return func(a, b T, alpha float32) T {
		var dst T
		fn(&dst, &a, &b, alpha)
		return dst
	}
}

// buildDefaultInterpolatorPtr returns a pointer-based interpolator for T based on mode.
// Float32/float64 scalars and structs with exported float32/float64 fields blend smoothly;
// 4-float structs with InterpolateSlerp use shortest-arc spherical linear interpolation;
// non-float fields step at alpha >= 0.5.
func buildDefaultInterpolatorPtr[T any](mode InterpolationMode) func(dst, a, b *T, alpha float32) {
	if mode == "" || mode == InterpolateNone {
		return nil
	}
	if mode == InterpolateStep {
		return func(dst, a, b *T, alpha float32) {
			if clampAlpha(float64(alpha)) < 0.5 {
				*dst = *a
			} else {
				*dst = *b
			}
		}
	}
	t := reflect.TypeFor[T]()
	if mode == InterpolateSlerp {
		if fields, ok := exportedFloatFields(t, 4); ok {
			i0, i1, i2, i3 := fields[0].index, fields[1].index, fields[2].index, fields[3].index
			return func(dst, a, b *T, alpha float32) {
				ra := reflect.ValueOf(a).Elem()
				rb := reflect.ValueOf(b).Elem()
				qa := [4]float64{
					ra.Field(i0).Float(),
					ra.Field(i1).Float(),
					ra.Field(i2).Float(),
					ra.Field(i3).Float(),
				}
				qb := [4]float64{
					rb.Field(i0).Float(),
					rb.Field(i1).Float(),
					rb.Field(i2).Float(),
					rb.Field(i3).Float(),
				}
				out := slerpQuat4(qa, qb, clampAlpha(float64(alpha)))
				rd := reflect.ValueOf(dst).Elem()
				rd.Field(i0).SetFloat(out[0])
				rd.Field(i1).SetFloat(out[1])
				rd.Field(i2).SetFloat(out[2])
				rd.Field(i3).SetFloat(out[3])
			}
		}
	}
	isAngle := mode == InterpolateAngle
	if t == reflect.TypeFor[float32]() {
		return func(dst, a, b *T, alpha float32) {
			af := float64(*any(a).(*float32))
			bf := float64(*any(b).(*float32))
			*any(dst).(*float32) = float32(blendFloat64(af, bf, float64(alpha), isAngle))
		}
	}
	if t == reflect.TypeFor[float64]() {
		return func(dst, a, b *T, alpha float32) {
			af := *any(a).(*float64)
			bf := *any(b).(*float64)
			*any(dst).(*float64) = blendFloat64(af, bf, float64(alpha), isAngle)
		}
	}
	if t.Kind() == reflect.Float32 || t.Kind() == reflect.Float64 {
		return func(dst, a, b *T, alpha float32) {
			af := reflect.ValueOf(a).Elem().Float()
			bf := reflect.ValueOf(b).Elem().Float()
			reflect.ValueOf(dst).Elem().SetFloat(blendFloat64(af, bf, float64(alpha), isAngle))
		}
	}
	if t.Kind() == reflect.Struct {
		var indices []int
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			if k := f.Type.Kind(); k == reflect.Float32 || k == reflect.Float64 {
				indices = append(indices, i)
			}
		}
		if len(indices) > 0 {
			return func(dst, a, b *T, alpha float32) {
				al := clampAlpha(float64(alpha))
				if al < 0.5 {
					*dst = *a
				} else {
					*dst = *b
				}
				ra := reflect.ValueOf(a).Elem()
				rb := reflect.ValueOf(b).Elem()
				rd := reflect.ValueOf(dst).Elem()
				for _, idx := range indices {
					af := ra.Field(idx).Float()
					bf := rb.Field(idx).Float()
					rd.Field(idx).SetFloat(blendFloat64(af, bf, al, isAngle))
				}
			}
		}
	}
	return func(dst, a, b *T, alpha float32) {
		if clampAlpha(float64(alpha)) < 0.5 {
			*dst = *a
		} else {
			*dst = *b
		}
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

// buildDefaultCatmullRomPtr returns a pointer-based cubic Hermite / Catmull-Rom
// evaluator for float scalars and structs containing exported float32/float64
// fields (such as 2D or 3D positions/transforms). Returns nil for other types.
func buildDefaultCatmullRomPtr[T any]() func(dst *T, hasPrev bool, prev *T, dtPrev float64, a, b *T, dtMid float64, hasNext bool, next *T, dtNext float64, alpha float32) {
	t := reflect.TypeFor[T]()
	if t == reflect.TypeFor[float32]() {
		return func(dst *T, hasPrev bool, prev *T, dtPrev float64, a, b *T, dtMid float64, hasNext bool, next *T, dtNext float64, alpha float32) {
			var pv, nv float64
			if hasPrev && prev != nil {
				pv = float64(*any(prev).(*float32))
			}
			if hasNext && next != nil {
				nv = float64(*any(next).(*float32))
			}
			*any(dst).(*float32) = float32(hermiteScalar64(
				hasPrev, pv, dtPrev,
				float64(*any(a).(*float32)), float64(*any(b).(*float32)), dtMid,
				hasNext, nv, dtNext,
				float64(alpha),
			))
		}
	}
	if t == reflect.TypeFor[float64]() {
		return func(dst *T, hasPrev bool, prev *T, dtPrev float64, a, b *T, dtMid float64, hasNext bool, next *T, dtNext float64, alpha float32) {
			var pv, nv float64
			if hasPrev && prev != nil {
				pv = *any(prev).(*float64)
			}
			if hasNext && next != nil {
				nv = *any(next).(*float64)
			}
			*any(dst).(*float64) = hermiteScalar64(
				hasPrev, pv, dtPrev,
				*any(a).(*float64), *any(b).(*float64), dtMid,
				hasNext, nv, dtNext,
				float64(alpha),
			)
		}
	}
	if t.Kind() == reflect.Float32 || t.Kind() == reflect.Float64 {
		return func(dst *T, hasPrev bool, prev *T, dtPrev float64, a, b *T, dtMid float64, hasNext bool, next *T, dtNext float64, alpha float32) {
			var pv, nv float64
			if hasPrev && prev != nil {
				pv = reflect.ValueOf(prev).Elem().Float()
			}
			if hasNext && next != nil {
				nv = reflect.ValueOf(next).Elem().Float()
			}
			reflect.ValueOf(dst).Elem().SetFloat(hermiteScalar64(
				hasPrev, pv, dtPrev,
				reflect.ValueOf(a).Elem().Float(), reflect.ValueOf(b).Elem().Float(), dtMid,
				hasNext, nv, dtNext,
				float64(alpha),
			))
		}
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	var indices []int
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		if k := f.Type.Kind(); k == reflect.Float32 || k == reflect.Float64 {
			indices = append(indices, i)
		}
	}
	if len(indices) == 0 {
		return nil
	}
	return func(dst *T, hasPrev bool, prev *T, dtPrev float64, a, b *T, dtMid float64, hasNext bool, next *T, dtNext float64, alpha float32) {
		al := clampAlpha(float64(alpha))
		if al < 0.5 {
			*dst = *a
		} else {
			*dst = *b
		}
		var rp, rn reflect.Value
		if hasPrev && prev != nil {
			rp = reflect.ValueOf(prev).Elem()
		}
		if hasNext && next != nil {
			rn = reflect.ValueOf(next).Elem()
		}
		ra := reflect.ValueOf(a).Elem()
		rb := reflect.ValueOf(b).Elem()
		rd := reflect.ValueOf(dst).Elem()
		for _, idx := range indices {
			var pv, nv float64
			if rp.IsValid() {
				pv = rp.Field(idx).Float()
			}
			if rn.IsValid() {
				nv = rn.Field(idx).Float()
			}
			rd.Field(idx).SetFloat(hermiteScalar64(
				hasPrev, pv, dtPrev,
				ra.Field(idx).Float(), rb.Field(idx).Float(), dtMid,
				hasNext, nv, dtNext,
				al,
			))
		}
	}
}

// buildDefaultExtrapolatorPtr returns a pointer-based dead-reckoning extrapolator
// for float scalars and structs containing exported float32/float64 fields.
func buildDefaultExtrapolatorPtr[T any](angle bool) func(dst, prev, latest *T, dtTicks, effTicks float64) {
	t := reflect.TypeFor[T]()
	if t == reflect.TypeFor[float32]() {
		return func(dst, prev, latest *T, dtTicks, effTicks float64) {
			*any(dst).(*float32) = float32(extrapScalar64(
				float64(*any(prev).(*float32)),
				float64(*any(latest).(*float32)),
				dtTicks, effTicks, angle,
			))
		}
	}
	if t == reflect.TypeFor[float64]() {
		return func(dst, prev, latest *T, dtTicks, effTicks float64) {
			*any(dst).(*float64) = extrapScalar64(
				*any(prev).(*float64),
				*any(latest).(*float64),
				dtTicks, effTicks, angle,
			)
		}
	}
	if t.Kind() == reflect.Float32 || t.Kind() == reflect.Float64 {
		return func(dst, prev, latest *T, dtTicks, effTicks float64) {
			reflect.ValueOf(dst).Elem().SetFloat(extrapScalar64(
				reflect.ValueOf(prev).Elem().Float(),
				reflect.ValueOf(latest).Elem().Float(),
				dtTicks, effTicks, angle,
			))
		}
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	var indices []int
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		if k := f.Type.Kind(); k == reflect.Float32 || k == reflect.Float64 {
			indices = append(indices, i)
		}
	}
	if len(indices) == 0 {
		return nil
	}
	return func(dst, prev, latest *T, dtTicks, effTicks float64) {
		*dst = *latest
		rp := reflect.ValueOf(prev).Elem()
		rl := reflect.ValueOf(latest).Elem()
		rd := reflect.ValueOf(dst).Elem()
		for _, idx := range indices {
			rd.Field(idx).SetFloat(extrapScalar64(
				rp.Field(idx).Float(),
				rl.Field(idx).Float(),
				dtTicks, effTicks, angle,
			))
		}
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
	sinTheta, cosTheta := math.Sincos(theta)
	s0 := cosTheta - dot*sinTheta/sinTheta0
	s1 := sinTheta / sinTheta0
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
	eqBool eqFieldKind = iota
	eqInt
	eqUint
	eqString
)

type eqFieldStep struct {
	idx  int
	kind eqFieldKind
}

func isNoFloatComparable(t reflect.Type) bool {
	if !t.Comparable() {
		return false
	}
	switch t.Kind() {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.String:
		return true
	case reflect.Array:
		return isNoFloatComparable(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if !isNoFloatComparable(t.Field(i).Type) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func flatStructEqSteps(t reflect.Type) ([]eqFieldStep, bool) {
	if t.Kind() != reflect.Struct {
		return nil, false
	}
	steps := make([]eqFieldStep, 0, t.NumField())
	for i := range t.NumField() {
		f := t.Field(i)
		switch f.Type.Kind() {
		case reflect.Bool:
			steps = append(steps, eqFieldStep{idx: i, kind: eqBool})
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			steps = append(steps, eqFieldStep{idx: i, kind: eqInt})
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			steps = append(steps, eqFieldStep{idx: i, kind: eqUint})
		case reflect.String:
			steps = append(steps, eqFieldStep{idx: i, kind: eqString})
		default:
			return nil, false
		}
	}
	return steps, true
}

func reflectNoFloatEqual(a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.Bool:
		return a.Bool() == b.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return a.Int() == b.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return a.Uint() == b.Uint()
	case reflect.String:
		return a.String() == b.String()
	case reflect.Array:
		for i := range a.Len() {
			if !reflectNoFloatEqual(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Struct:
		for i := range a.NumField() {
			if !reflectNoFloatEqual(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// buildNoFloatEqual returns a zero-allocation equality comparator for T when T
// consists solely of non-float comparable values (integers, bools, strings,
// arrays, structs thereof). Used to skip redundant JSON marshaling on unchanged
// OnChange components.
func buildNoFloatEqual[T any](t reflect.Type) func(a, b *T) bool {
	if !isNoFloatComparable(t) {
		return nil
	}
	if t.Size() == 0 {
		return func(_, _ *T) bool { return true }
	}
	switch t {
	case reflect.TypeFor[bool]():
		return func(a, b *T) bool { return *any(a).(*bool) == *any(b).(*bool) }
	case reflect.TypeFor[int]():
		return func(a, b *T) bool { return *any(a).(*int) == *any(b).(*int) }
	case reflect.TypeFor[int32]():
		return func(a, b *T) bool { return *any(a).(*int32) == *any(b).(*int32) }
	case reflect.TypeFor[int64]():
		return func(a, b *T) bool { return *any(a).(*int64) == *any(b).(*int64) }
	case reflect.TypeFor[uint8]():
		return func(a, b *T) bool { return *any(a).(*uint8) == *any(b).(*uint8) }
	case reflect.TypeFor[uint16]():
		return func(a, b *T) bool { return *any(a).(*uint16) == *any(b).(*uint16) }
	case reflect.TypeFor[uint32]():
		return func(a, b *T) bool { return *any(a).(*uint32) == *any(b).(*uint32) }
	case reflect.TypeFor[uint64]():
		return func(a, b *T) bool { return *any(a).(*uint64) == *any(b).(*uint64) }
	case reflect.TypeFor[string]():
		return func(a, b *T) bool { return *any(a).(*string) == *any(b).(*string) }
	}
	if steps, ok := flatStructEqSteps(t); ok {
		return func(a, b *T) bool {
			ra := reflect.ValueOf(a).Elem()
			rb := reflect.ValueOf(b).Elem()
			for _, st := range steps {
				switch st.kind {
				case eqBool:
					if ra.Field(st.idx).Bool() != rb.Field(st.idx).Bool() {
						return false
					}
				case eqInt:
					if ra.Field(st.idx).Int() != rb.Field(st.idx).Int() {
						return false
					}
				case eqUint:
					if ra.Field(st.idx).Uint() != rb.Field(st.idx).Uint() {
						return false
					}
				case eqString:
					if ra.Field(st.idx).String() != rb.Field(st.idx).String() {
						return false
					}
				}
			}
			return true
		}
	}
	return func(a, b *T) bool {
		return reflectNoFloatEqual(reflect.ValueOf(a).Elem(), reflect.ValueOf(b).Elem())
	}
}
