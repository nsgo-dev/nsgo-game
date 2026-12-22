package render3d

import "github.com/nsgo-dev/nsgo-game/pkg/mesh3d"

// MeshSurfaceSampler is an O(log T) area- and optional weight-weighted deterministic
// surface point sampler over a [Mesh]. It is [mesh3d.MeshSurfaceSampler], so packages
// that only process meshes or particles do not need to link the GPU renderer.
type MeshSurfaceSampler = mesh3d.MeshSurfaceSampler

// MeshSurfaceSample is one deterministic point sampled from a triangle mesh surface.
// It is [mesh3d.MeshSurfaceSample].
type MeshSurfaceSample = mesh3d.MeshSurfaceSample

// MeshSurfaceSamplerOptions configures [NewMeshSurfaceSamplerWithOptions] and
// [NewColoredMeshSurfaceSampler]. It is [mesh3d.MeshSurfaceSamplerOptions].
type MeshSurfaceSamplerOptions = mesh3d.MeshSurfaceSamplerOptions

// NewMeshSurfaceSampler builds a uniform area-weighted [MeshSurfaceSampler] over m.
// Degenerate zero-area triangles are skipped; invalid meshes or meshes with no
// positive-area triangles return an error wrapping [ErrInvalidMesh].
func NewMeshSurfaceSampler(m Mesh) (*MeshSurfaceSampler, error) {
	return mesh3d.NewMeshSurfaceSampler(m)
}

// NewMeshSurfaceSamplerWithOptions builds an area- and optional per-vertex-weight-weighted
// [MeshSurfaceSampler] over m. Every validation error wraps [ErrInvalidMesh].
func NewMeshSurfaceSamplerWithOptions(m Mesh, opts MeshSurfaceSamplerOptions) (*MeshSurfaceSampler, error) {
	return mesh3d.NewMeshSurfaceSamplerWithOptions(m, opts)
}

// NewColoredMeshSurfaceSampler builds a [MeshSurfaceSampler] over a [ColoredMesh],
// carrying its linear RGBA vertex colors into [MeshSurfaceSample.Color] (defaulting to
// opaque white (1, 1, 1, 1) when Colors is empty).
func NewColoredMeshSurfaceSampler(m ColoredMesh, opts MeshSurfaceSamplerOptions) (*MeshSurfaceSampler, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return mesh3d.NewMeshSurfaceSamplerWithOptions(Mesh{
		Positions:    m.Positions,
		Normals:      m.Normals,
		UVs:          m.UVs,
		LinearColors: m.Colors,
		Indices:      m.Indices,
	}, opts)
}
