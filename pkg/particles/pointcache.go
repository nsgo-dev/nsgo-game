package particles

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// PointCache is a baked set of emission points with optional per-point normals, colors and UVs, as Unity VFX Graph's .pcache files store them. Normals, Colors and UVs are each empty or as long as Positions.
type PointCache struct {
	// Positions are the points' local positions.
	Positions []math3d.Vec3
	// Normals are the points' emission directions; a zero normal emits along the emitter's Direction.
	Normals []math3d.Vec3
	// Colors tint each particle spawned at the point, multiplying its color and alpha.
	Colors []core.Color
	// UVs are the points' texture coordinates, which [Particle3D.PointUV] reports for the particles spawned there.
	UVs [][2]float32
}

// pcacheType is the storage type of one .pcache property.
type pcacheType uint8

const (
	pcacheFloat pcacheType = iota
	pcacheInt
	pcacheUchar
)

func (t pcacheType) size() int {
	if t == pcacheUchar {
		return 1
	}
	return 4
}

// pcacheProperty is one declared property: its type and, when the property feeds a point attribute, which attribute and component it fills.
type pcacheProperty struct {
	name      string
	typ       pcacheType
	attr      pcacheAttr
	component int
}

type pcacheAttr uint8

const (
	pcacheIgnored pcacheAttr = iota
	pcachePosition
	pcacheNormal
	pcacheColor
	pcacheUV
)

// pcacheComponents maps a property name such as "position.x" to the point attribute and component it fills. Unity writes vectors as .x/.y/.z/.w and colors as .r/.g/.b/.a; UVs may also be written .u/.v.
func pcacheComponent(name string) (pcacheAttr, int) {
	base, comp, ok := strings.Cut(name, ".")
	if !ok {
		return pcacheIgnored, 0
	}
	switch base {
	case "position":
		if i := strings.Index("xyz", comp); len(comp) == 1 && i >= 0 {
			return pcachePosition, i
		}
	case "normal":
		if i := strings.Index("xyz", comp); len(comp) == 1 && i >= 0 {
			return pcacheNormal, i
		}
	case "color":
		if len(comp) == 1 {
			if i := strings.Index("rgba", comp); i >= 0 {
				return pcacheColor, i
			}
			if i := strings.Index("xyzw", comp); i >= 0 {
				return pcacheColor, i
			}
		}
	case "uv":
		if len(comp) == 1 {
			if i := strings.Index("xy", comp); i >= 0 {
				return pcacheUV, i
			}
			if i := strings.Index("uv", comp); i >= 0 {
				return pcacheUV, i
			}
		}
	}
	return pcacheIgnored, 0
}

// ParsePointCache decodes a Unity VFX Graph point cache (.pcache), in its ascii or binary form, version 1.0. Binary data is little-endian, as the format defines it; the header may also call it binary_little_endian.
//
// It reads position.x/y/z (required), normal.x/y/z, color.r/g/b with optional color.a (or color.x/y/z/w), and uv.x/y (or uv.u/v), in float, int or uchar properties; uchar values are normalized to [0, 1] and colors are clamped to [0, 1]. Other properties are skipped. It refuses a missing or repeated header line, an unknown property type, a partial normal, color or UV, no points, non-finite values, and a body shorter or longer than its elements.
func ParsePointCache(data []byte) (PointCache, error) {
	header, body, err := splitPCacheHeader(data)
	if err != nil {
		return PointCache{}, err
	}
	var (
		binaryBody bool
		haveFormat bool
		elements   = -1
		props      []pcacheProperty
		names      = map[string]bool{}
	)
	for i, line := range header {
		fields := strings.Fields(line)
		if i == 0 {
			if len(fields) != 1 || fields[0] != "pcache" {
				return PointCache{}, errors.New("particles: point cache must start with a \"pcache\" line")
			}
			continue
		}
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "comment":
		case "format":
			if haveFormat {
				return PointCache{}, errors.New("particles: point cache declares its format twice")
			}
			if len(fields) != 3 || fields[2] != "1.0" {
				return PointCache{}, fmt.Errorf("particles: point cache format line %q must be \"format ascii 1.0\" or \"format binary 1.0\"", line)
			}
			switch fields[1] {
			case "ascii":
			case "binary", "binary_little_endian":
				binaryBody = true
			default:
				return PointCache{}, fmt.Errorf("particles: unsupported point cache format %q", fields[1])
			}
			haveFormat = true
		case "elements":
			if elements >= 0 {
				return PointCache{}, errors.New("particles: point cache declares its elements twice")
			}
			if len(fields) != 2 {
				return PointCache{}, fmt.Errorf("particles: point cache elements line %q must give one count", line)
			}
			n, err := strconv.Atoi(fields[1])
			if err != nil || n <= 0 {
				return PointCache{}, fmt.Errorf("particles: point cache element count %q must be a positive integer", fields[1])
			}
			elements = n
		case "property":
			if len(fields) != 3 {
				return PointCache{}, fmt.Errorf("particles: point cache property line %q must give a type and a name", line)
			}
			var typ pcacheType
			switch fields[1] {
			case "float":
				typ = pcacheFloat
			case "int":
				typ = pcacheInt
			case "uchar", "byte":
				typ = pcacheUchar
			default:
				return PointCache{}, fmt.Errorf("particles: point cache property %q has unsupported type %q", fields[2], fields[1])
			}
			if names[fields[2]] {
				return PointCache{}, fmt.Errorf("particles: point cache declares property %q twice", fields[2])
			}
			names[fields[2]] = true
			attr, comp := pcacheComponent(fields[2])
			props = append(props, pcacheProperty{name: fields[2], typ: typ, attr: attr, component: comp})
		default:
			return PointCache{}, fmt.Errorf("particles: unknown point cache header line %q", line)
		}
	}
	if !haveFormat {
		return PointCache{}, errors.New("particles: point cache has no format line")
	}
	if elements < 0 {
		return PointCache{}, errors.New("particles: point cache has no elements line")
	}
	var mask [5]uint8
	for _, p := range props {
		mask[p.attr] |= 1 << p.component
	}
	if mask[pcachePosition] != 0b111 {
		return PointCache{}, errors.New("particles: point cache needs position.x, position.y and position.z properties")
	}
	if m := mask[pcacheNormal]; m != 0 && m != 0b111 {
		return PointCache{}, errors.New("particles: point cache normal needs normal.x, normal.y and normal.z")
	}
	if m := mask[pcacheColor]; m != 0 && m&0b111 != 0b111 {
		return PointCache{}, errors.New("particles: point cache color needs red, green and blue components")
	}
	if m := mask[pcacheUV]; m != 0 && m != 0b11 {
		return PointCache{}, errors.New("particles: point cache uv needs two components")
	}

	// Every element takes at least one byte per property, so a count over that bound cannot fit and is refused before anything is allocated.
	if elements > len(body)/len(props) {
		return PointCache{}, fmt.Errorf("particles: point cache declares %d elements but its body holds fewer", elements)
	}
	pc := PointCache{Positions: make([]math3d.Vec3, elements)}
	if mask[pcacheNormal] != 0 {
		pc.Normals = make([]math3d.Vec3, elements)
	}
	var colors [][4]float32
	if mask[pcacheColor] != 0 {
		colors = make([][4]float32, elements)
		if mask[pcacheColor]&0b1000 == 0 {
			for i := range colors {
				colors[i][3] = 1
			}
		}
	}
	if mask[pcacheUV] != 0 {
		pc.UVs = make([][2]float32, elements)
	}
	set := func(elem int, p pcacheProperty, v float32) error {
		if p.attr == pcacheIgnored {
			return nil
		}
		if isBadFloat(v) {
			return fmt.Errorf("particles: point cache element %d property %q is not finite", elem, p.name)
		}
		switch p.attr {
		case pcachePosition:
			setVec3Component(&pc.Positions[elem], p.component, v)
		case pcacheNormal:
			setVec3Component(&pc.Normals[elem], p.component, v)
		case pcacheColor:
			colors[elem][p.component] = v
		case pcacheUV:
			pc.UVs[elem][p.component] = v
		}
		return nil
	}

	if binaryBody {
		stride := 0
		for _, p := range props {
			stride += p.typ.size()
		}
		if len(body) != elements*stride {
			return PointCache{}, fmt.Errorf("particles: point cache binary body is %d bytes, want %d for %d elements", len(body), elements*stride, elements)
		}
		off := 0
		for elem := range elements {
			for _, p := range props {
				var v float32
				switch p.typ {
				case pcacheFloat:
					v = math.Float32frombits(binary.LittleEndian.Uint32(body[off:]))
				case pcacheInt:
					v = float32(int32(binary.LittleEndian.Uint32(body[off:])))
				case pcacheUchar:
					v = float32(body[off]) / 255
				}
				off += p.typ.size()
				if err := set(elem, p, v); err != nil {
					return PointCache{}, err
				}
			}
		}
	} else {
		rest := body
		for elem := range elements {
			var line []byte
			for len(line) == 0 && len(rest) > 0 {
				line, rest, _ = bytes.Cut(rest, []byte{'\n'})
				line = bytes.TrimSpace(line)
			}
			fields := strings.Fields(string(line))
			if len(fields) != len(props) {
				return PointCache{}, fmt.Errorf("particles: point cache element %d has %d values, want %d", elem, len(fields), len(props))
			}
			for k, p := range props {
				v, err := parsePCacheValue(fields[k], p.typ)
				if err != nil {
					return PointCache{}, fmt.Errorf("particles: point cache element %d property %q: %w", elem, p.name, err)
				}
				if err := set(elem, p, v); err != nil {
					return PointCache{}, err
				}
			}
		}
		if len(bytes.TrimSpace(rest)) != 0 {
			return PointCache{}, fmt.Errorf("particles: point cache has data after its %d elements", elements)
		}
	}

	if colors != nil {
		pc.Colors = make([]core.Color, elements)
		for i, c := range colors {
			pc.Colors[i] = core.Color(uint32(unitByte(c[0]))<<24 | uint32(unitByte(c[1]))<<16 | uint32(unitByte(c[2]))<<8 | uint32(unitByte(c[3])))
		}
	}
	return pc, nil
}

// splitPCacheHeader returns the header's lines, up to but not including end_header, and the bytes after the end_header line.
func splitPCacheHeader(data []byte) (header []string, body []byte, err error) {
	rest := data
	for len(rest) > 0 {
		line, after, found := bytes.Cut(rest, []byte{'\n'})
		text := strings.TrimSpace(string(line))
		if text == "end_header" {
			return header, after, nil
		}
		header = append(header, text)
		if !found {
			break
		}
		rest = after
	}
	if len(header) == 0 {
		return nil, nil, errors.New("particles: empty point cache")
	}
	return nil, nil, errors.New("particles: point cache has no end_header line")
}

func parsePCacheValue(s string, typ pcacheType) (float32, error) {
	switch typ {
	case pcacheInt:
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil {
			return 0, fmt.Errorf("%q is not an int", s)
		}
		return float32(n), nil
	case pcacheUchar:
		n, err := strconv.ParseUint(s, 10, 8)
		if err != nil {
			return 0, fmt.Errorf("%q is not a uchar", s)
		}
		return float32(n) / 255, nil
	default:
		f, err := strconv.ParseFloat(s, 32)
		if err != nil {
			return 0, fmt.Errorf("%q is not a float", s)
		}
		return float32(f), nil
	}
}

func setVec3Component(v *math3d.Vec3, i int, f float32) {
	switch i {
	case 0:
		v.X = f
	case 1:
		v.Y = f
	default:
		v.Z = f
	}
}

// unitByte maps a [0, 1] channel to a byte, clamping values outside that range.
func unitByte(v float32) uint8 {
	return uint8(math.Round(float64(clamp01(v)) * 255))
}

// validPointCachePath reports whether p is a slash-separated path relative to the asset root that stays inside it.
func validPointCachePath(p string) bool {
	return p != "." && fs.ValidPath(p) && !strings.Contains(p, `\`)
}

// ResolvePointCaches3D loads the point cache that each points shape of cfg, its sub-emitters' included, names but does not hold yet, reading each through read with the slash-separated path the definition gives, relative to the asset root. It leaves shapes that already hold their points alone and never changes the slices cfg shares with its caller.
//
// [LoadConfig3DFS] and [LoadConfig3DFile] call it; a caller that reads a definition's bytes and decodes them itself calls it with a reader of the same assets. A nil read is an error only when a point cache needs loading.
func ResolvePointCaches3D(cfg *Emitter3DConfig, read func(path string) ([]byte, error)) error {
	if cfg == nil {
		return nil
	}
	loaded := map[string]PointCache{}
	out, err := resolvePointCaches3D(*cfg, read, "", loaded, 0)
	if err != nil {
		return err
	}
	*cfg = out
	return nil
}

func resolvePointCaches3D(cfg Emitter3DConfig, read func(string) ([]byte, error), field string, loaded map[string]PointCache, depth int) (Emitter3DConfig, error) {
	if depth > maxSubEmitterDepth3D {
		return cfg, nil
	}
	if path := cfg.Shape.PointCachePath(); path != "" && len(cfg.Shape.points.points) == 0 {
		at := field + "shape.pointCache"
		pc, ok := loaded[path]
		if !ok {
			if read == nil {
				return cfg, loaderr.Errorf(at, "load the definition with LoadConfig3DFS, or call ResolvePointCaches3D with a reader of its assets",
					"particles: point cache %q is not loaded", path)
			}
			data, err := read(path)
			if err != nil {
				return cfg, loaderr.Errorf(at, "add the .pcache file or correct the path, which is relative to the asset root",
					"particles: read point cache %q: %w", path, err)
			}
			pc, err = ParsePointCache(data)
			if err != nil {
				return cfg, loaderr.Errorf(at, "re-export the point cache", "particles: point cache %q: %w", path, err)
			}
			loaded[path] = pc
		}
		// Swap in only the points so the shape's offset, rotation, scale and emitFrom survive.
		cfg.Shape.points = PointCacheShape3D(path, pc).points
	}
	if len(cfg.SubEmitters) > 0 {
		subs := append([]SubEmitterRule3D(nil), cfg.SubEmitters...)
		for i := range subs {
			child, err := resolvePointCaches3D(subs[i].Config, read, fmt.Sprintf("%ssubEmitters[%d].config.", field, i), loaded, depth+1)
			if err != nil {
				return cfg, err
			}
			subs[i].Config = child
		}
		cfg.SubEmitters = subs
	}
	return cfg, nil
}
