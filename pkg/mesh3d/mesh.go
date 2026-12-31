package mesh3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// Interleaved vertex layout written by [Mesh.AppendVertexData], which [github.com/nsgo-dev/nsgo-game/pkg/render3d.MeshVertexLayout] describes to the GPU. Every mesh uses the same layout; a missing normal or UV is written as zeros.
const (
	// VertexStride is the byte size of one interleaved vertex: position (12 bytes), normal (12 bytes) and UV (8 bytes).
	VertexStride = 32

	// PositionOffset is the byte offset of the float32x3 position inside a vertex.
	PositionOffset = 0
	// NormalOffset is the byte offset of the float32x3 normal inside a vertex.
	NormalOffset = 12
	// UVOffset is the byte offset of the float32x2 texture coordinate inside a vertex.
	UVOffset = 24
)

// maxUint16Vertices is the largest vertex count whose indices are written as uint16. Index 0xFFFF is left unused because WebGL 2 always treats it as a primitive restart.
const maxUint16Vertices = math.MaxUint16

// ErrInvalidMesh is wrapped by every error [Mesh.Validate] and the geometry operations return for malformed geometry.
var ErrInvalidMesh = errors.New("mesh3d: invalid mesh")

// MeshGroup describes a contiguous triangle-list draw range within a [Mesh]'s index list (when indexed) or position list (when non-indexed) assigned to a single material slot.
type MeshGroup struct {
	// Start is the first index (for indexed meshes) or first vertex (for non-indexed meshes) of the group; it must be a multiple of three.
	Start uint32
	// Count is the number of indices (for indexed meshes) or vertices (for non-indexed meshes) drawn for the group; it must be a multiple of three.
	Count uint32
	// MaterialIndex identifies the caller-defined material slot for the group; it must be non-negative.
	MaterialIndex int
}

// Mesh is indexed or non-indexed triangle-list geometry kept on the CPU, which [github.com/nsgo-dev/nsgo-game/pkg/render3d.UploadMesh] uploads to a GPU view's buffers.
//
// Positions is required. Normals and UVs are optional: each is either empty or holds one entry per position. Indices is optional: when empty, every three consecutive positions form a triangle; otherwise every three indices do, and each index must be less than len(Positions). Triangles are counter-clockwise when front-facing, matching glTF and [math3d]. A glTF triangle primitive maps directly: Positions, Normals, TexCoords0 and Indices of [github.com/nsgo-dev/nsgo-game/pkg/gltf.Primitive] have these types.
type Mesh struct {
	Positions []math3d.Vec3
	Normals   []math3d.Vec3
	UVs       []math3d.Vec2
	Indices   []uint32
	// Colors, LinearColors, Tangents and UV2s are optional per-vertex data for CPU mesh generation, geometry operations and extended layouts.
	// Colors holds 8-bit packed sRGB colors; LinearColors holds linear RGBA float32 colors (matching glTF COLOR_0 and scenemodel.Part.VertexColors).
	Colors       []core.Color
	LinearColors []math3d.Vec4
	Tangents     []math3d.Vec4
	UV2s         []math3d.Vec2
	// ExtraUVs holds the UV sets after UVs and UV2s, ExtraUVs[i] being glTF TEXCOORD_(i+2), such as the piece index and pivot vertex animation textures keep in a third and fourth set. Each set is empty or has one entry per position. The GPU draw paths ignore them; [Mesh.GenerateNormals] and render3d.SplitMeshSpatialXZ carry them to the vertices they make, while [Mesh.Subdivide], render3d.SimplifyMesh and the other operations that build new vertices drop them.
	ExtraUVs [][]math3d.Vec2
	// ExtraColors holds the linear RGBA vertex color sets after LinearColors (COLOR_0), ExtraColors[i] being glTF COLOR_(i+1). Each set is empty or has one finite entry per position. The GPU draw paths ignore them; [Mesh.GenerateNormals], [MergeMeshes], [Mesh.WeldVertices], [Mesh.ToNonIndexed], [Mesh.FlipWinding] and render3d.SplitMeshSpatialXZ carry them to the vertices they make, while [Mesh.Subdivide], render3d.SimplifyMesh and the other operations that build new vertices drop them.
	ExtraColors [][]math3d.Vec4
	// Custom holds application-specific per-vertex attributes by name, such as a baked dirt or wind mask, which glTF writes as accessors named with a leading underscore (_DIRT, _WIND). Each name must start with an underscore. The GPU draw paths ignore them; [Mesh.GenerateNormals] and render3d.SplitMeshSpatialXZ carry them to the vertices they make, [Mesh.Subdivide] and render3d.SimplifyMesh interpolate them as they do LinearColors and keep their seams, and the other operations that build new vertices drop them.
	Custom map[string]VertexAttribute
	// Groups optionally partitions the mesh's draw range into per-material sub-ranges for multi-material rendering without splitting GPU vertex/index buffers.
	Groups []MeshGroup
	// Faces optionally keeps the polygons a modelling tool drew before they were split into triangles: the corner count of each face, face f being the next Faces[f]-2 triangles in index order (or, without Indices, in vertex order). Nil means every triangle is a face. The draw paths ignore it, and [Mesh.Validate] accepts any value; readers skip one for which [Mesh.FacesValid] is false. Operations that keep every triangle in its place carry it ([MergeMeshes], [Mesh.GenerateNormals], [Mesh.WeldVertices], [Mesh.ToNonIndexed], [Mesh.FlipWinding], [Mesh.Transform] and tangent generation), and those that split, drop, merge or reorder triangles, such as [Mesh.Subdivide] and render3d.SimplifyMesh, leave it nil. Code that replaces Indices must replace or clear it as well.
	Faces []uint32
}

// Validate reports whether m can be uploaded: at least one triangle, normals, UVs, colors, linear colors, tangents, UV2s and extra UV sets that are each empty or match the position count, finite attribute values, custom attributes that [VertexAttribute.Validate] accepts for the position count under names starting with an underscore, an index count (or, without indices, a vertex count) that is a multiple of three, every index in range, and every group in Groups having a non-negative MaterialIndex, triangle-aligned Start and Count (multiples of three), and Start+Count within the index or vertex count. Every error wraps [ErrInvalidMesh].
func (m Mesh) Validate() error {
	n := len(m.Positions)
	if n == 0 {
		return fmt.Errorf("%w: no positions", ErrInvalidMesh)
	}
	if uint64(n) > math.MaxUint32 {
		return fmt.Errorf("%w: %d positions exceed the uint32 index range", ErrInvalidMesh, n)
	}
	if len(m.Normals) != 0 && len(m.Normals) != n {
		return fmt.Errorf("%w: %d normals for %d positions", ErrInvalidMesh, len(m.Normals), n)
	}
	if len(m.UVs) != 0 && len(m.UVs) != n {
		return fmt.Errorf("%w: %d UVs for %d positions", ErrInvalidMesh, len(m.UVs), n)
	}
	if len(m.Colors) != 0 && len(m.Colors) != n {
		return fmt.Errorf("%w: %d colors for %d positions", ErrInvalidMesh, len(m.Colors), n)
	}
	if len(m.LinearColors) != 0 && len(m.LinearColors) != n {
		return fmt.Errorf("%w: %d linear colors for %d positions", ErrInvalidMesh, len(m.LinearColors), n)
	}
	if len(m.Tangents) != 0 && len(m.Tangents) != n {
		return fmt.Errorf("%w: %d tangents for %d positions", ErrInvalidMesh, len(m.Tangents), n)
	}
	if len(m.UV2s) != 0 && len(m.UV2s) != n {
		return fmt.Errorf("%w: %d UV2s for %d positions", ErrInvalidMesh, len(m.UV2s), n)
	}
	for k, set := range m.ExtraUVs {
		if len(set) != 0 && len(set) != n {
			return fmt.Errorf("%w: %d extra UVs in set %d for %d positions", ErrInvalidMesh, len(set), k, n)
		}
	}
	for k, set := range m.ExtraColors {
		if len(set) != 0 && len(set) != n {
			return fmt.Errorf("%w: %d extra colors in set %d for %d positions", ErrInvalidMesh, len(set), k, n)
		}
	}
	if i := firstNonFiniteVec3(m.Positions); i >= 0 {
		return fmt.Errorf("%w: position %d is not finite", ErrInvalidMesh, i)
	}
	if i := firstNonFiniteVec3(m.Normals); i >= 0 {
		return fmt.Errorf("%w: normal %d is not finite", ErrInvalidMesh, i)
	}
	if i := firstNonFiniteVec2(m.UVs); i >= 0 {
		return fmt.Errorf("%w: UV %d is not finite", ErrInvalidMesh, i)
	}
	if i := firstNonFiniteVec4(m.LinearColors); i >= 0 {
		return fmt.Errorf("%w: linear color %d is not finite", ErrInvalidMesh, i)
	}
	if i := firstNonFiniteVec4(m.Tangents); i >= 0 {
		return fmt.Errorf("%w: tangent %d is not finite", ErrInvalidMesh, i)
	}
	if i := firstNonFiniteVec2(m.UV2s); i >= 0 {
		return fmt.Errorf("%w: UV2 %d is not finite", ErrInvalidMesh, i)
	}
	for k, set := range m.ExtraUVs {
		if i := firstNonFiniteVec2(set); i >= 0 {
			return fmt.Errorf("%w: extra UV %d in set %d is not finite", ErrInvalidMesh, i, k)
		}
	}
	for k, set := range m.ExtraColors {
		if i := firstNonFiniteVec4(set); i >= 0 {
			return fmt.Errorf("%w: extra color %d in set %d is not finite", ErrInvalidMesh, i, k)
		}
	}
	if len(m.Custom) > 0 {
		for _, name := range slices.Sorted(maps.Keys(m.Custom)) {
			a := m.Custom[name]
			if !strings.HasPrefix(name, "_") {
				return fmt.Errorf("%w: custom attribute %q does not start with an underscore", ErrInvalidMesh, name)
			}
			if err := a.Validate(n); err != nil {
				return fmt.Errorf("custom attribute %q: %w", name, err)
			}
		}
	}
	var elemCount uint64
	if len(m.Indices) == 0 {
		if n%3 != 0 {
			return fmt.Errorf("%w: %d non-indexed vertices are not whole triangles", ErrInvalidMesh, n)
		}
		elemCount = uint64(n)
	} else {
		if len(m.Indices)%3 != 0 {
			return fmt.Errorf("%w: %d indices are not whole triangles", ErrInvalidMesh, len(m.Indices))
		}
		if uint64(len(m.Indices)) > math.MaxUint32 {
			return fmt.Errorf("%w: %d indices exceed the uint32 draw range", ErrInvalidMesh, len(m.Indices))
		}
		un := uint32(n)
		idx := m.Indices
		i := 0
		for ; i+4 <= len(idx); i += 4 {
			a, b, c, d := idx[i], idx[i+1], idx[i+2], idx[i+3]
			if max(max(a, b), max(c, d)) >= un {
				for j := i; j < i+4; j++ {
					if idx[j] >= un {
						return fmt.Errorf("%w: index %d is %d, out of range for %d positions", ErrInvalidMesh, j, idx[j], n)
					}
				}
			}
		}
		for ; i < len(idx); i++ {
			if idx[i] >= un {
				return fmt.Errorf("%w: index %d is %d, out of range for %d positions", ErrInvalidMesh, i, idx[i], n)
			}
		}
		elemCount = uint64(len(m.Indices))
	}
	for i, g := range m.Groups {
		if g.MaterialIndex < 0 {
			return fmt.Errorf("%w: group %d has negative material index %d", ErrInvalidMesh, i, g.MaterialIndex)
		}
		if g.Start%3 != 0 || g.Count%3 != 0 {
			return fmt.Errorf("%w: group %d range [%d, %d) is not aligned to whole triangles", ErrInvalidMesh, i, g.Start, uint64(g.Start)+uint64(g.Count))
		}
		if uint64(g.Start)+uint64(g.Count) > elemCount {
			return fmt.Errorf("%w: group %d range [%d, %d) exceeds %d elements", ErrInvalidMesh, i, g.Start, uint64(g.Start)+uint64(g.Count), elemCount)
		}
	}
	return nil
}

// VertexCount returns the number of vertices, len(m.Positions).
func (m Mesh) VertexCount() int { return len(m.Positions) }

// Indexed reports whether m has an index list.
func (m Mesh) Indexed() bool { return len(m.Indices) != 0 }

// Uses32BitIndices reports whether [Mesh.AppendIndexData] writes 32-bit indices: false when every vertex fits below 0xFFFF (kept free because WebGL 2 always restarts primitives on it), so indices are written as uint16, and true otherwise.
func (m Mesh) Uses32BitIndices() bool {
	return len(m.Positions) > maxUint16Vertices
}

// Bounds returns the axis-aligned box around m's positions, or [math3d.AABBEmpty] when m has none.
func (m Mesh) Bounds() math3d.AABB {
	if len(m.Positions) == 0 {
		return math3d.AABBEmpty()
	}
	minV := m.Positions[0]
	maxV := m.Positions[0]
	for _, p := range m.Positions[1:] {
		if p.X < minV.X {
			minV.X = p.X
		}
		if p.Y < minV.Y {
			minV.Y = p.Y
		}
		if p.Z < minV.Z {
			minV.Z = p.Z
		}
		if p.X > maxV.X {
			maxV.X = p.X
		}
		if p.Y > maxV.Y {
			maxV.Y = p.Y
		}
		if p.Z > maxV.Z {
			maxV.Z = p.Z
		}
	}
	return math3d.AABB{Min: minV, Max: maxV}
}

// VertexDataSize returns the byte length [Mesh.AppendVertexData] appends.
func (m Mesh) VertexDataSize() int { return len(m.Positions) * VertexStride }

// IndexDataSize returns the byte length [Mesh.AppendIndexData] appends: the indices at the width [Mesh.Uses32BitIndices] selects, padded with zeros to a multiple of four bytes as WebGPU requires for buffer sizes. It is zero for a non-indexed mesh.
func (m Mesh) IndexDataSize() int {
	n := len(m.Indices)
	if m.Uses32BitIndices() {
		return n * 4
	}
	return (n*2 + 3) &^ 3
}

// AppendVertexData appends m's vertices to dst in the little-endian interleaved layout of [VertexStride] bytes per vertex at [PositionOffset], [NormalOffset] and [UVOffset] and returns the extended slice. Missing normals and UVs are written as zeros. It allocates only when dst lacks capacity for [Mesh.VertexDataSize] more bytes. It does not validate m: call [Mesh.Validate] first, because for a mesh that fails it the bytes written are unspecified (normals or UVs whose count does not match the positions, for example, are written as zeros).
func (m Mesh) AppendVertexData(dst []byte) []byte {
	n := len(m.Positions)
	if n == 0 {
		return dst
	}
	start := len(dst)
	dst = grow(dst, n*VertexStride)
	out := dst[start:]
	pos := m.Positions
	hasNormals := len(m.Normals) == n
	hasUVs := len(m.UVs) == n

	switch {
	case hasNormals && hasUVs:
		nrm := m.Normals[:n]
		uvs := m.UVs[:n]
		_ = out[n*VertexStride-1]
		for i, p := range pos {
			nr := nrm[i]
			uv := uvs[i]
			v := out[:VertexStride:VertexStride]
			_ = v[31]
			binary.LittleEndian.PutUint32(v[0:4], math.Float32bits(p.X))
			binary.LittleEndian.PutUint32(v[4:8], math.Float32bits(p.Y))
			binary.LittleEndian.PutUint32(v[8:12], math.Float32bits(p.Z))
			binary.LittleEndian.PutUint32(v[12:16], math.Float32bits(nr.X))
			binary.LittleEndian.PutUint32(v[16:20], math.Float32bits(nr.Y))
			binary.LittleEndian.PutUint32(v[20:24], math.Float32bits(nr.Z))
			binary.LittleEndian.PutUint32(v[24:28], math.Float32bits(uv.X))
			binary.LittleEndian.PutUint32(v[28:32], math.Float32bits(uv.Y))
			out = out[VertexStride:]
		}
	case hasNormals:
		nrm := m.Normals[:n]
		_ = out[n*VertexStride-1]
		for i, p := range pos {
			nr := nrm[i]
			v := out[:VertexStride:VertexStride]
			_ = v[31]
			binary.LittleEndian.PutUint32(v[0:4], math.Float32bits(p.X))
			binary.LittleEndian.PutUint32(v[4:8], math.Float32bits(p.Y))
			binary.LittleEndian.PutUint32(v[8:12], math.Float32bits(p.Z))
			binary.LittleEndian.PutUint32(v[12:16], math.Float32bits(nr.X))
			binary.LittleEndian.PutUint32(v[16:20], math.Float32bits(nr.Y))
			binary.LittleEndian.PutUint32(v[20:24], math.Float32bits(nr.Z))
			binary.LittleEndian.PutUint64(v[24:32], 0)
			out = out[VertexStride:]
		}
	case hasUVs:
		uvs := m.UVs[:n]
		_ = out[n*VertexStride-1]
		for i, p := range pos {
			uv := uvs[i]
			v := out[:VertexStride:VertexStride]
			_ = v[31]
			binary.LittleEndian.PutUint32(v[0:4], math.Float32bits(p.X))
			binary.LittleEndian.PutUint32(v[4:8], math.Float32bits(p.Y))
			binary.LittleEndian.PutUint32(v[8:12], math.Float32bits(p.Z))
			binary.LittleEndian.PutUint64(v[12:20], 0)
			binary.LittleEndian.PutUint32(v[20:24], 0)
			binary.LittleEndian.PutUint32(v[24:28], math.Float32bits(uv.X))
			binary.LittleEndian.PutUint32(v[28:32], math.Float32bits(uv.Y))
			out = out[VertexStride:]
		}
	default:
		_ = out[n*VertexStride-1]
		for _, p := range pos {
			v := out[:VertexStride:VertexStride]
			_ = v[31]
			binary.LittleEndian.PutUint32(v[0:4], math.Float32bits(p.X))
			binary.LittleEndian.PutUint32(v[4:8], math.Float32bits(p.Y))
			binary.LittleEndian.PutUint32(v[8:12], math.Float32bits(p.Z))
			binary.LittleEndian.PutUint64(v[12:20], 0)
			binary.LittleEndian.PutUint64(v[20:28], 0)
			binary.LittleEndian.PutUint32(v[28:32], 0)
			out = out[VertexStride:]
		}
	}
	return dst
}

// AppendIndexData appends m's indices to dst at the width [Mesh.Uses32BitIndices] selects, little-endian and zero-padded to [Mesh.IndexDataSize], and returns the extended slice. It appends nothing for a non-indexed mesh and allocates only when dst lacks capacity. It does not validate m: call [Mesh.Validate] first, because for a mesh that fails it the bytes written are unspecified (an out-of-range index is truncated to the index width, for example).
func (m Mesh) AppendIndexData(dst []byte) []byte {
	n := len(m.Indices)
	if n == 0 {
		return dst
	}
	start := len(dst)
	dst = grow(dst, m.IndexDataSize())
	out := dst[start:]
	if m.Uses32BitIndices() {
		s := out[:n*4]
		_ = s[n*4-1]
		idx := m.Indices
		i := 0
		for ; i+4 <= n; i += 4 {
			b := s[:16]
			_ = b[15]
			binary.LittleEndian.PutUint32(b[0:4], idx[i])
			binary.LittleEndian.PutUint32(b[4:8], idx[i+1])
			binary.LittleEndian.PutUint32(b[8:12], idx[i+2])
			binary.LittleEndian.PutUint32(b[12:16], idx[i+3])
			s = s[16:]
		}
		for ; i < n; i++ {
			binary.LittleEndian.PutUint32(s[:4], idx[i])
			s = s[4:]
		}
		return dst
	}
	s := out[:n*2]
	_ = s[n*2-1]
	idx := m.Indices
	i := 0
	for ; i+4 <= n; i += 4 {
		b := s[:8]
		_ = b[7]
		binary.LittleEndian.PutUint16(b[0:2], uint16(idx[i]))
		binary.LittleEndian.PutUint16(b[2:4], uint16(idx[i+1]))
		binary.LittleEndian.PutUint16(b[4:6], uint16(idx[i+2]))
		binary.LittleEndian.PutUint16(b[6:8], uint16(idx[i+3]))
		s = s[8:]
	}
	for ; i < n; i++ {
		binary.LittleEndian.PutUint16(s[:2], uint16(idx[i]))
		s = s[2:]
	}
	clear(out[n*2:])
	return dst
}

func grow(dst []byte, n int) []byte {
	if cap(dst)-len(dst) < n {
		next := make([]byte, len(dst), len(dst)+n)
		copy(next, dst)
		dst = next
	}
	return dst[:len(dst)+n]
}

func putVec3(b []byte, v math3d.Vec3) {
	_ = b[11]
	binary.LittleEndian.PutUint32(b[0:4], math.Float32bits(v.X))
	binary.LittleEndian.PutUint32(b[4:8], math.Float32bits(v.Y))
	binary.LittleEndian.PutUint32(b[8:12], math.Float32bits(v.Z))
}

func finite(f float32) bool { return math.Float32bits(f)&0x7f800000 != 0x7f800000 }

func finite3(v math3d.Vec3) bool { return finite(v.X) && finite(v.Y) && finite(v.Z) }

func finite4(v math3d.Vec4) bool { return finite(v.X) && finite(v.Y) && finite(v.Z) && finite(v.W) }

// firstNonFiniteVec3 returns the index of the first non-finite Vec3 in s, or -1.
// For any IEEE-754 float32 sum containing NaN or ±Inf, s-s is NaN (!= 0), so
// normal finite coordinates pass in one branch per 4 vertices while rare finite
// sums that overflow fall back to exact per-component checks.
func firstNonFiniteVec3(s []math3d.Vec3) int {
	n := len(s)
	i := 0
	for ; i+4 <= n; i += 4 {
		v0, v1, v2, v3 := s[i], s[i+1], s[i+2], s[i+3]
		sum := (v0.X + v0.Y + v0.Z) + (v1.X + v1.Y + v1.Z) + (v2.X + v2.Y + v2.Z) + (v3.X + v3.Y + v3.Z)
		if sum-sum != 0 {
			for j := i; j < i+4; j++ {
				if !finite3(s[j]) {
					return j
				}
			}
		}
	}
	for ; i < n; i++ {
		if !finite3(s[i]) {
			return i
		}
	}
	return -1
}

func firstNonFiniteVec2(s []math3d.Vec2) int {
	n := len(s)
	i := 0
	for ; i+4 <= n; i += 4 {
		v0, v1, v2, v3 := s[i], s[i+1], s[i+2], s[i+3]
		sum := (v0.X + v0.Y) + (v1.X + v1.Y) + (v2.X + v2.Y) + (v3.X + v3.Y)
		if sum-sum != 0 {
			for j := i; j < i+4; j++ {
				if !finite(s[j].X) || !finite(s[j].Y) {
					return j
				}
			}
		}
	}
	for ; i < n; i++ {
		if !finite(s[i].X) || !finite(s[i].Y) {
			return i
		}
	}
	return -1
}

func firstNonFiniteVec4(s []math3d.Vec4) int {
	n := len(s)
	i := 0
	for ; i+4 <= n; i += 4 {
		v0, v1, v2, v3 := s[i], s[i+1], s[i+2], s[i+3]
		sum := (v0.X + v0.Y + v0.Z + v0.W) + (v1.X + v1.Y + v1.Z + v1.W) + (v2.X + v2.Y + v2.Z + v2.W) + (v3.X + v3.Y + v3.Z + v3.W)
		if sum-sum != 0 {
			for j := i; j < i+4; j++ {
				if !finite4(s[j]) {
					return j
				}
			}
		}
	}
	for ; i < n; i++ {
		if !finite4(s[i]) {
			return i
		}
	}
	return -1
}
