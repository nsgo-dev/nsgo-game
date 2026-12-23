package mesh3d

import (
	"fmt"
	"maps"
	"math"
	"slices"
)

// VertexAttributeFormat is the component type a [VertexAttribute] is stored as when written to a file, such as a glTF accessor. Its values are always held as float32 in memory.
type VertexAttributeFormat uint8

const (
	// VertexAttributeFloat stores each component as a 32-bit float.
	VertexAttributeFloat VertexAttributeFormat = iota
	// VertexAttributeUnorm8 stores each component, which must be in [0, 1], as a normalized unsigned byte.
	VertexAttributeUnorm8
	// VertexAttributeUnorm16 stores each component, which must be in [0, 1], as a normalized unsigned short.
	VertexAttributeUnorm16
)

// String returns the format's name: "float", "unorm8" or "unorm16".
func (f VertexAttributeFormat) String() string {
	switch f {
	case VertexAttributeFloat:
		return "float"
	case VertexAttributeUnorm8:
		return "unorm8"
	case VertexAttributeUnorm16:
		return "unorm16"
	}
	return fmt.Sprintf("VertexAttributeFormat(%d)", uint8(f))
}

// VertexAttribute is an application-specific per-vertex attribute of a [Mesh] (see [Mesh.Custom]): Components values per vertex, indexed like [Mesh.Positions], so vertex i's values are Data[i*Components : (i+1)*Components].
type VertexAttribute struct {
	Format     VertexAttributeFormat
	Components int // 1 to 4, or 16 for MAT4
	Data       []float32
}

// Validate reports whether a is a valid attribute of a mesh with the given vertex count: a known Format, Components from 1 to 4 or 16 (MAT4), Components values per vertex, every value finite and, for the normalized formats, in [0, 1]. Every error wraps [ErrInvalidMesh].
func (a VertexAttribute) Validate(vertices int) error {
	if a.Format > VertexAttributeUnorm16 {
		return fmt.Errorf("%w: unknown format %s", ErrInvalidMesh, a.Format)
	}
	if (a.Components < 1 || a.Components > 4) && a.Components != 16 {
		return fmt.Errorf("%w: %d components, want 1 to 4 or 16", ErrInvalidMesh, a.Components)
	}
	if len(a.Data) != a.Components*vertices {
		return fmt.Errorf("%w: %d values for %d vertices of %d components", ErrInvalidMesh, len(a.Data), vertices, a.Components)
	}
	for i, v := range a.Data {
		if !finite(v) {
			return fmt.Errorf("%w: value %d is not finite", ErrInvalidMesh, i)
		}
		if a.Format != VertexAttributeFloat && (v < 0 || v > 1) {
			return fmt.Errorf("%w: value %d is %g, outside [0, 1] for %s", ErrInvalidMesh, i, v, a.Format)
		}
	}
	return nil
}

// Gather returns a copy of a whose vertex i holds vertex src[i] of a, as an operation that duplicates, reorders or drops vertices needs. Every entry of src must be a vertex of a.
func (a VertexAttribute) Gather(src []uint32) VertexAttribute {
	c := a.Components
	out := VertexAttribute{Format: a.Format, Components: c, Data: make([]float32, 0, len(src)*c)}
	for _, v := range src {
		out.Data = append(out.Data, a.Data[int(v)*c:int(v)*c+c]...)
	}
	return out
}

// gatherCustom returns attrs with each attribute gathered from src (see [VertexAttribute.Gather]), leaving out any whose length does not match the vertex count, or nil when none remains.
func gatherCustom(attrs map[string]VertexAttribute, vertices int, src []uint32) map[string]VertexAttribute {
	var out map[string]VertexAttribute
	for name, a := range attrs {
		if a.Components < 1 || len(a.Data) != a.Components*vertices {
			continue
		}
		if out == nil {
			out = make(map[string]VertexAttribute, len(attrs))
		}
		out[name] = a.Gather(src)
	}
	return out
}

// customVertexKeys returns, for each of the vertices, an ID that two vertices share exactly when every attribute in attrs whose length matches the vertex count has the same values at both, so welding can keep vertices apart that differ only in a custom attribute. It returns nil when no attribute applies.
func customVertexKeys(attrs map[string]VertexAttribute, vertices int) []uint32 {
	names := slices.Sorted(maps.Keys(attrs))
	names = slices.DeleteFunc(names, func(name string) bool {
		a := attrs[name]
		return a.Components < 1 || len(a.Data) != a.Components*vertices
	})
	if len(names) == 0 {
		return nil
	}
	keys := make([]uint32, vertices)
	ids := make(map[string]uint32)
	var buf []byte
	for v := range vertices {
		buf = buf[:0]
		for _, name := range names {
			a := attrs[name]
			for _, x := range a.Data[v*a.Components : (v+1)*a.Components] {
				b := math.Float32bits(cleanMeshFloat32(x))
				buf = append(buf, byte(b), byte(b>>8), byte(b>>16), byte(b>>24))
			}
		}
		id, ok := ids[string(buf)]
		if !ok {
			id = uint32(len(ids))
			ids[string(buf)] = id
		}
		keys[v] = id
	}
	return keys
}
