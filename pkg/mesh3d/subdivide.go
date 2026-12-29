package mesh3d

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/loopsubdiv"
)

// Limits of [Mesh.Subdivide].
const (
	// MaxSubdivideLevels is the largest number of levels [Mesh.Subdivide] accepts.
	MaxSubdivideLevels = 3
	// MaxSubdivideTriangles is the largest triangle count [Mesh.Subdivide] produces; each level multiplies the count by 4, so a mesh of more than MaxSubdivideTriangles / 4^levels triangles is refused with [ErrSubdivideTooLarge] before anything is allocated.
	MaxSubdivideTriangles = 1 << 19
)

// ErrSubdivideTooLarge is wrapped by the error [Mesh.Subdivide] returns when the result would exceed [MaxSubdivideTriangles] triangles.
var ErrSubdivideTooLarge = errors.New("mesh3d: subdivided mesh too large")

// Subdivide returns m smoothed by levels rounds of Loop subdivision, from 1 to [MaxSubdivideLevels]; m is left unchanged.
//
// Topology is built after welding positions on a fixed grid, so a mesh whose faces have their own vertices (a flat-shaded box) subdivides as one connected surface. An edge shared by exactly two triangles is smoothed with Loop's interior rules; any other edge (an open border, an unhealed seam or a non-manifold edge) is a crease that follows Loop's boundary rules, and a vertex on more or fewer than two creases, or where the two creases turn by more than 45 degrees, stays in place, so a plane keeps its outline and corners.
//
// UVs, UV2s, Colors, LinearColors and every attribute of Custom (whatever its [VertexAttributeFormat]) are interpolated per triangle corner, linearly within each input triangle, so UV, color and custom attribute seams stay where they are (LinearColors and Custom are interpolated directly in floating-point space without 8-bit quantization, and a corner vertex keeps its values exactly). The result is indexed: its vertices are shared where both position and attributes are, and its normals are smooth across the welded surface, seams included. Tangents are regenerated when m has them. Triangle i of the result lies in triangle i / 4^levels of m, in m's triangle order, so per-triangle data such as material IDs carries over by that division. The output depends only on m and levels.
//
// It returns an error wrapping [ErrInvalidMesh] for a mesh [Mesh.Validate] refuses or levels out of range, and one wrapping [ErrSubdivideTooLarge] when the result would have more than [MaxSubdivideTriangles] triangles.
func (m Mesh) Subdivide(levels int) (Mesh, error) {
	if levels < 1 || levels > MaxSubdivideLevels {
		return Mesh{}, fmt.Errorf("%w: subdivision levels %d must be in [1, %d]", ErrInvalidMesh, levels, MaxSubdivideLevels)
	}
	if err := m.Validate(); err != nil {
		return Mesh{}, err
	}
	var (
		customNames []string
		custom      []loopsubdiv.Attribute
	)
	if len(m.Custom) > 0 {
		customNames = slices.Sorted(maps.Keys(m.Custom))
		custom = make([]loopsubdiv.Attribute, len(customNames))
		for i, name := range customNames {
			a := m.Custom[name]
			custom[i] = loopsubdiv.Attribute{Components: a.Components, Data: a.Data}
		}
	}
	in := loopsubdiv.Input{
		Positions:    m.Positions,
		UVs:          m.UVs,
		UV2s:         m.UV2s,
		Colors:       m.Colors,
		LinearColors: m.LinearColors,
		Custom:       custom,
		Indices:      m.Indices,
	}
	tris := loopsubdiv.TriangleCount(in)
	if tris > MaxSubdivideTriangles>>(2*levels) {
		return Mesh{}, fmt.Errorf("%w: %d triangles subdivided %d times exceed %d", ErrSubdivideTooLarge, tris, levels, MaxSubdivideTriangles)
	}
	s := loopsubdiv.Subdivide(in, levels)
	out := Mesh{
		Positions:    s.Positions,
		Normals:      s.Normals,
		UVs:          s.UVs,
		UV2s:         s.UV2s,
		Colors:       s.Colors,
		LinearColors: s.LinearColors,
		Indices:      s.Indices,
	}
	if len(customNames) > 0 {
		out.Custom = make(map[string]VertexAttribute, len(customNames))
		for i, name := range customNames {
			out.Custom[name] = VertexAttribute{Format: m.Custom[name].Format, Components: s.Custom[i].Components, Data: s.Custom[i].Data}
		}
	}
	if len(m.Tangents) > 0 && len(out.UVs) > 0 {
		if err := out.GenerateTangents(); err != nil {
			return Mesh{}, err
		}
	}
	return out, nil
}
