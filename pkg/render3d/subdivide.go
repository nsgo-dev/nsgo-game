package render3d

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/internal/loopsubdiv"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

// Limits of [Mesh.Subdivide] and [SubdivideSkinned], as [mesh3d] defines them.
const (
	// MaxSubdivideLevels is the largest number of levels [Mesh.Subdivide] and [SubdivideSkinned] accept.
	MaxSubdivideLevels = mesh3d.MaxSubdivideLevels
	// MaxSubdivideTriangles is the largest triangle count [Mesh.Subdivide] and [SubdivideSkinned] produce; see [mesh3d.MaxSubdivideTriangles].
	MaxSubdivideTriangles = mesh3d.MaxSubdivideTriangles
)

// ErrSubdivideTooLarge is wrapped by the error [Mesh.Subdivide] and [SubdivideSkinned] return when the result would exceed [MaxSubdivideTriangles] triangles. It is [mesh3d.ErrSubdivideTooLarge].
var ErrSubdivideTooLarge = mesh3d.ErrSubdivideTooLarge

// The skin accumulator of loopsubdiv sizes its tables by loopsubdiv.MaxJoints, so every joint [SkinnedMesh.Validate] accepts must fit.
var _ [loopsubdiv.MaxJoints - MaxBoneTextureJoints]struct{}

// SubdivideSkinned returns m smoothed by levels rounds of Loop subdivision, from 1 to [MaxSubdivideLevels], carrying joint indices and weights across the subdivided surface; m is left unchanged.
//
// Positions, normals, UVs, UV2s, Colors, LinearColors, Tangents and triangle ordering follow [Mesh.Subdivide] identically: positions are welded on the same grid before building edges, UVs, UV2s, Colors and LinearColors interpolate linearly per triangle corner so their seams stay in place, smooth normals are averaged over the welded surface, tangents are regenerated with [Mesh.GenerateTangents] when m has tangents and UVs, and output triangle i lies in input triangle i / 4^levels.
//
// Skin influences are welded and interpolated on the topological (welded) vertices using the same Loop stencils as positions (Loop's beta weights on interior vertices, 3/4-1/8-1/8 on smooth creases, fixed on corners and non-manifold junctions, 3/8-3/8-1/8-1/8 on interior edges, and 1/2-1/2 on boundary edges). Coincident vertices split on UV or normal seams share one welded vertex and therefore receive bit-identical Joints and Weights, keeping deformed seams watertight. At each step duplicate joint indices are merged, the top four influences are kept in descending weight order (breaking ties by ascending joint index), weights are normalized via [NormalizeSkinWeights], and zero-weight slots are assigned joint index 0. JointCount is preserved. The output depends only on m and levels.
//
// It returns an error wrapping [ErrInvalidMesh] for invalid geometry or levels out of range, one wrapping [ErrInvalidSkin] for invalid skinning attributes, and one wrapping [ErrSubdivideTooLarge] when the result would have more than [MaxSubdivideTriangles] triangles.
func SubdivideSkinned(m SkinnedMesh, levels int) (SkinnedMesh, error) {
	if levels < 1 || levels > MaxSubdivideLevels {
		return SkinnedMesh{}, fmt.Errorf("%w: subdivision levels %d must be in [1, %d]", ErrInvalidMesh, levels, MaxSubdivideLevels)
	}
	if err := m.Validate(); err != nil {
		return SkinnedMesh{}, err
	}
	in := loopsubdiv.Input{
		Positions:    m.Positions,
		UVs:          m.UVs,
		UV2s:         m.UV2s,
		Colors:       m.Colors,
		LinearColors: m.LinearColors,
		Indices:      m.Indices,
		Joints:       m.Joints,
		Weights:      m.Weights,
	}
	tris := loopsubdiv.TriangleCount(in)
	if tris > MaxSubdivideTriangles>>(2*levels) {
		return SkinnedMesh{}, fmt.Errorf("%w: %d triangles subdivided %d times exceed %d", ErrSubdivideTooLarge, tris, levels, MaxSubdivideTriangles)
	}
	s := loopsubdiv.Subdivide(in, levels)
	out := SkinnedMesh{
		Positions:    s.Positions,
		Normals:      s.Normals,
		UVs:          s.UVs,
		UV2s:         s.UV2s,
		Colors:       s.Colors,
		LinearColors: s.LinearColors,
		Joints:       s.Joints,
		Weights:      s.Weights,
		Indices:      s.Indices,
		JointCount:   m.JointCount,
	}
	if len(m.Tangents) > 0 && len(out.UVs) > 0 {
		tm := Mesh{Positions: out.Positions, Normals: out.Normals, UVs: out.UVs, Indices: out.Indices}
		if err := tm.GenerateTangents(); err != nil {
			return SkinnedMesh{}, err
		}
		out.Tangents = tm.Tangents
	}
	return out, nil
}
