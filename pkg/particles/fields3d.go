package particles

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// FieldEncoding3D selects the number format of the binary file a [VectorField3D] or [SDFGrid3D] names in File.
// A field file has no header: its dimensions and bounds live in the YAML, and it holds exactly SizeX*SizeY*SizeZ samples (three components each for a vector field) in X-major order, index = (z*SizeY + y)*SizeX + x, as little-endian numbers.
type FieldEncoding3D uint8

const (
	// FieldFloat32 stores each component as a little-endian IEEE 754 binary32 number ("float32", the default).
	FieldFloat32 FieldEncoding3D = iota
	// FieldFloat16 stores each component as a little-endian IEEE 754 binary16 (half) number ("float16"), halving the file size.
	FieldFloat16
)

// String returns the canonical YAML name of the field encoding.
func (e FieldEncoding3D) String() string {
	if e == FieldFloat16 {
		return "float16"
	}
	return "float32"
}

func (e FieldEncoding3D) bytesPerComponent() int {
	if e == FieldFloat16 {
		return 2
	}
	return 4
}

func (e FieldEncoding3D) valid() bool {
	return e == FieldFloat32 || e == FieldFloat16
}

func parseFieldEncoding3D(s string) (FieldEncoding3D, error) {
	switch s {
	case "", "float32":
		return FieldFloat32, nil
	case "float16":
		return FieldFloat16, nil
	default:
		return 0, fmt.Errorf("particles: unknown field encoding %q", s)
	}
}

// validFieldFile reports whether p is a slash-separated path from the project root.
func validFieldFile(p string) bool {
	return p != "" && p != "." && fs.ValidPath(p) && !strings.ContainsRune(p, '\\')
}

// fieldByteLen returns the exact byte length of a field file with the given grid size, components per sample and encoding, or false when the grid is invalid or the length overflows.
func fieldByteLen(sx, sy, sz, comps int, enc FieldEncoding3D) (int, bool) {
	if sx < 2 || sy < 2 || sz < 2 || !enc.valid() {
		return 0, false
	}
	n := uint64(sx) * uint64(sy)
	n *= uint64(sz)
	if n/uint64(sz) != uint64(sx)*uint64(sy) {
		return 0, false
	}
	b := n * uint64(comps*enc.bytesPerComponent())
	if b/uint64(comps*enc.bytesPerComponent()) != n || b > math.MaxInt {
		return 0, false
	}
	return int(b), true
}

func putFieldComponent(dst []byte, v float32, enc FieldEncoding3D) error {
	if v == 0 {
		v = 0 // store -0 as +0 so equal fields encode to equal bytes
	}
	if enc == FieldFloat16 {
		h, ok := float32ToHalf(v)
		if !ok {
			return fmt.Errorf("particles: %v does not fit a float16 field sample", v)
		}
		binary.LittleEndian.PutUint16(dst, h)
		return nil
	}
	binary.LittleEndian.PutUint32(dst, math.Float32bits(v))
	return nil
}

func fieldComponent(src []byte, enc FieldEncoding3D) float32 {
	if enc == FieldFloat16 {
		return halfToFloat32(binary.LittleEndian.Uint16(src))
	}
	return math.Float32frombits(binary.LittleEndian.Uint32(src))
}

// MarshalBinary encodes Vectors as the contents of the field file named by File: SizeX*SizeY*SizeZ little-endian X, Y, Z triples in Encoding, in X-major order. It fails when the vector count does not match the grid, a vector is not finite, or a component does not fit float16.
func (f *VectorField3D) MarshalBinary() ([]byte, error) {
	n, ok := fieldByteLen(f.SizeX, f.SizeY, f.SizeZ, 3, f.Encoding)
	if !ok {
		return nil, errors.New("particles: vectorField needs sizeX, sizeY and sizeZ of at least 2 and a known encoding")
	}
	w := 3 * f.Encoding.bytesPerComponent()
	if len(f.Vectors)*w != n {
		return nil, fmt.Errorf("particles: vectorField has %d vectors, want %dx%dx%d", len(f.Vectors), f.SizeX, f.SizeY, f.SizeZ)
	}
	c := f.Encoding.bytesPerComponent()
	out := make([]byte, n)
	for i, v := range f.Vectors {
		if !v.IsFinite() {
			return nil, fmt.Errorf("particles: vectorField vector %d is not finite", i)
		}
		off := i * w
		for j, comp := range [3]float32{v.X, v.Y, v.Z} {
			if err := putFieldComponent(out[off+j*c:], comp, f.Encoding); err != nil {
				return nil, fmt.Errorf("particles: vectorField vector %d: %w", i, err)
			}
		}
	}
	return out, nil
}

// UnmarshalBinary decodes the contents of the field file named by File into Vectors, reading SizeX*SizeY*SizeZ X, Y, Z triples in Encoding. data must hold exactly that many bytes and only finite numbers.
func (f *VectorField3D) UnmarshalBinary(data []byte) error {
	n, ok := fieldByteLen(f.SizeX, f.SizeY, f.SizeZ, 3, f.Encoding)
	if !ok {
		return errors.New("particles: vectorField needs sizeX, sizeY and sizeZ of at least 2 and a known encoding")
	}
	if len(data) != n {
		return fmt.Errorf("particles: vectorField file has %d bytes, want %d for %dx%dx%d %s vectors", len(data), n, f.SizeX, f.SizeY, f.SizeZ, f.Encoding)
	}
	c := f.Encoding.bytesPerComponent()
	w := 3 * c
	vecs := make([]math3d.Vec3, n/w)
	for i := range vecs {
		off := i * w
		v := math3d.Vec3{
			X: fieldComponent(data[off:], f.Encoding),
			Y: fieldComponent(data[off+c:], f.Encoding),
			Z: fieldComponent(data[off+2*c:], f.Encoding),
		}
		if !v.IsFinite() {
			return fmt.Errorf("particles: vectorField file vector %d is not finite", i)
		}
		vecs[i] = v
	}
	f.Vectors = vecs
	return nil
}

// MarshalBinary encodes Distances as the contents of the field file named by File: SizeX*SizeY*SizeZ little-endian distances in Encoding, in X-major order. It fails when the distance count does not match the grid, a distance is not finite, or a distance does not fit float16.
func (g *SDFGrid3D) MarshalBinary() ([]byte, error) {
	n, ok := fieldByteLen(g.SizeX, g.SizeY, g.SizeZ, 1, g.Encoding)
	if !ok {
		return nil, errors.New("particles: SDF grid needs sizeX, sizeY and sizeZ of at least 2 and a known encoding")
	}
	c := g.Encoding.bytesPerComponent()
	if len(g.Distances)*c != n {
		return nil, fmt.Errorf("particles: SDF grid has %d distances, want %dx%dx%d", len(g.Distances), g.SizeX, g.SizeY, g.SizeZ)
	}
	out := make([]byte, n)
	for i, d := range g.Distances {
		if isBadFloat(d) {
			return nil, fmt.Errorf("particles: SDF grid distance %d is not finite", i)
		}
		if err := putFieldComponent(out[i*c:], d, g.Encoding); err != nil {
			return nil, fmt.Errorf("particles: SDF grid distance %d: %w", i, err)
		}
	}
	return out, nil
}

// UnmarshalBinary decodes the contents of the field file named by File into Distances, reading SizeX*SizeY*SizeZ distances in Encoding. data must hold exactly that many bytes and only finite numbers.
func (g *SDFGrid3D) UnmarshalBinary(data []byte) error {
	n, ok := fieldByteLen(g.SizeX, g.SizeY, g.SizeZ, 1, g.Encoding)
	if !ok {
		return errors.New("particles: SDF grid needs sizeX, sizeY and sizeZ of at least 2 and a known encoding")
	}
	if len(data) != n {
		return fmt.Errorf("particles: SDF file has %d bytes, want %d for %dx%dx%d %s distances", len(data), n, g.SizeX, g.SizeY, g.SizeZ, g.Encoding)
	}
	c := g.Encoding.bytesPerComponent()
	dists := make([]float32, n/c)
	for i := range dists {
		d := fieldComponent(data[i*c:], g.Encoding)
		if isBadFloat(d) {
			return fmt.Errorf("particles: SDF file distance %d is not finite", i)
		}
		dists[i] = d
	}
	g.Distances = dists
	return nil
}

// LoadFieldFiles3D reads the binary file of every vector field and SDF grid in cfg that names one in File, sub-emitters included, from fsys and fills its Vectors or Distances. fsys is the project root: File is a slash-separated path from it. Fields without File are left alone, and cfg's attractor, collider and sub-emitter slices are copied before they change, so other copies of cfg keep their fields. On error cfg is left unchanged.
// [LoadConfig3DFS] and [LoadConfig3DFile] call it; a caller that decodes YAML or JSON bytes itself calls it before simulating, as an unloaded field exerts no force and stops no particle.
func LoadFieldFiles3D(fsys fs.FS, cfg *Emitter3DConfig) error {
	if fsys == nil {
		return loaderr.Errorf("", "pass a non-nil fs.FS rooted at the project", "particles: nil fs.FS")
	}
	return loadFieldFilesRead3D(func(name string) ([]byte, error) { return fs.ReadFile(fsys, name) }, cfg, "")
}

// loadFieldFilesRead3D is [LoadFieldFiles3D] reading each field file through read, which takes the slash-separated path from the project root, and reporting errors at fields under at.
func loadFieldFilesRead3D(read func(name string) ([]byte, error), cfg *Emitter3DConfig, at string) error {
	loaded := *cfg
	if _, err := loadFieldFiles3D(read, &loaded, at); err != nil {
		return err
	}
	*cfg = loaded
	return nil
}

// hasFieldFiles3D reports whether any vector field or SDF grid in cfg or its sub-emitters names a binary file.
func hasFieldFiles3D(cfg Emitter3DConfig) bool {
	for i := range cfg.Attractors {
		if vf := cfg.Attractors[i].VectorField; vf != nil && vf.File != "" {
			return true
		}
	}
	for i := range cfg.Colliders {
		if g := cfg.Colliders[i].SDF; g != nil && g.File != "" {
			return true
		}
	}
	for i := range cfg.SubEmitters {
		if hasFieldFiles3D(cfg.SubEmitters[i].Config) {
			return true
		}
	}
	return false
}

// loadFieldFiles3D loads cfg's field files and reports whether it replaced any of cfg's slices.
func loadFieldFiles3D(read func(name string) ([]byte, error), cfg *Emitter3DConfig, at string) (bool, error) {
	attractorsCopied := false
	for i := range cfg.Attractors {
		vf := cfg.Attractors[i].VectorField
		if vf == nil || vf.File == "" {
			continue
		}
		field := loaderr.Join(at, "attractors", i, "vectorField", "file")
		n, _ := fieldByteLen(vf.SizeX, vf.SizeY, vf.SizeZ, 3, vf.Encoding)
		data, err := readFieldFile(read, vf.File, field, n)
		if err != nil {
			return false, err
		}
		loaded := *vf
		if err := loaded.UnmarshalBinary(data); err != nil {
			return false, loaderr.Errorf(field, "write the file with VectorField3D.MarshalBinary for the YAML's sizeX, sizeY, sizeZ and encoding", "%v (%s)", err, vf.File)
		}
		if !attractorsCopied {
			cfg.Attractors = slices.Clone(cfg.Attractors)
			attractorsCopied = true
		}
		cfg.Attractors[i].VectorField = &loaded
	}
	collidersCopied := false
	for i := range cfg.Colliders {
		g := cfg.Colliders[i].SDF
		if g == nil || g.File == "" {
			continue
		}
		field := loaderr.Join(at, "colliders", i, "sdf", "file")
		n, _ := fieldByteLen(g.SizeX, g.SizeY, g.SizeZ, 1, g.Encoding)
		data, err := readFieldFile(read, g.File, field, n)
		if err != nil {
			return false, err
		}
		loaded := *g
		if err := loaded.UnmarshalBinary(data); err != nil {
			return false, loaderr.Errorf(field, "write the file with SDFGrid3D.MarshalBinary for the YAML's sizeX, sizeY, sizeZ and encoding", "%v (%s)", err, g.File)
		}
		if !collidersCopied {
			cfg.Colliders = slices.Clone(cfg.Colliders)
			collidersCopied = true
		}
		cfg.Colliders[i].SDF = &loaded
	}
	subsCopied := false
	for i := range cfg.SubEmitters {
		child := cfg.SubEmitters[i].Config
		changed, err := loadFieldFiles3D(read, &child, loaderr.Join(at, "subEmitters", i, "config"))
		if err != nil {
			return false, err
		}
		if !changed {
			continue
		}
		if !subsCopied {
			cfg.SubEmitters = slices.Clone(cfg.SubEmitters)
			subsCopied = true
		}
		cfg.SubEmitters[i].Config = child
	}
	return attractorsCopied || collidersCopied || subsCopied, nil
}

// readFieldFile reads the field file name through read and checks that it holds exactly n bytes; n is 0 when the YAML's grid size or encoding is invalid.
func readFieldFile(read func(name string) ([]byte, error), name, field string, n int) ([]byte, error) {
	if n <= 0 {
		return nil, loaderr.Errorf(field, "set sizeX, sizeY and sizeZ to at least 2 and encoding to float32 or float16", "particles: field file %s has an invalid grid size or encoding", name)
	}
	if !validFieldFile(name) {
		return nil, loaderr.Errorf(field, "write the field file's path from the project root with slashes, such as fields/wind.vf.bin", "particles: field file %q must be a slash-separated path relative to the project root", name)
	}
	data, err := read(name)
	if err != nil {
		return nil, &loaderr.Error{Field: field, Problem: fmt.Sprintf("particles: read field file %s: %v", name, err), Fix: "write the field file's path from the project root, or bake the field again", Err: err}
	}
	if len(data) != n {
		return nil, loaderr.Errorf(field, "bake the field file again for the YAML's sizeX, sizeY, sizeZ and encoding", "particles: field file %s has %d bytes, want %d", name, len(data), n)
	}
	return data, nil
}

// halfToFloat32 converts an IEEE 754 binary16 bit pattern to float32 exactly.
func halfToFloat32(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32(h>>10) & 0x1f
	mant := uint32(h & 0x3ff)
	switch {
	case exp == 0:
		// Zero or subnormal: mant * 2^-24.
		v := float32(mant) * (1.0 / (1 << 24))
		if sign != 0 {
			return -v
		}
		return v
	case exp == 0x1f:
		return math.Float32frombits(sign | 0x7f800000 | mant<<13)
	default:
		return math.Float32frombits(sign | (exp+127-15)<<23 | mant<<13)
	}
}

// float32ToHalf converts f to the nearest IEEE 754 binary16 bit pattern, rounding ties to even. ok is false when f is not finite or rounds beyond the largest half (65504).
func float32ToHalf(f float32) (uint16, bool) {
	bits := math.Float32bits(f)
	sign := uint16(bits>>16) & 0x8000
	abs := bits & 0x7fffffff
	switch {
	case abs >= 0x477ff000:
		// NaN, Inf, or at least 65520, which rounds to Inf.
		return 0, false
	case abs < 0x33000000:
		// Below half the smallest subnormal (2^-25), including zero: rounds to zero.
		return sign, true
	case abs < 0x38800000:
		// Subnormal half: shift the full significand into units of 2^-24.
		mant := abs&0x7fffff | 0x800000
		shift := 126 - abs>>23
		h := mant >> shift
		rem := mant & (1<<shift - 1)
		half := uint32(1) << (shift - 1)
		if rem > half || (rem == half && h&1 == 1) {
			h++
		}
		return sign | uint16(h), true
	default:
		h := (abs>>23-127+15)<<10 | (abs&0x7fffff)>>13
		rem := abs & 0x1fff
		if rem > 0x1000 || (rem == 0x1000 && h&1 == 1) {
			h++
		}
		return sign | uint16(h), true
	}
}
