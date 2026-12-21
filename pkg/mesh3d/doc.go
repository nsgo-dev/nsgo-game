// Package mesh3d is experimental: its API may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package mesh3d holds the CPU triangle mesh every 3D geometry tool shares: [Mesh] with its positions, normals, UVs, indices, colors, tangents, second UV set and [VertexAttribute] custom attributes, validation, interleaved vertex and index encoding, normal and tangent generation (including MikkTSpace), Loop subdivision, and procedural and parametric mesh generators (planes, circles, rings, segmented boxes, partial spheres/cylinders/cones, Platonic solids, torus knots, open lathe profiles, parametric surfaces, flat 2D shapes with holes, and unbounded 3D convex hulls).
//
// It depends only on pkg/math2d, pkg/math3d and nsgo/core (for [Mesh].Colors), so a CSG, voxel or collision baker that builds meshes links neither the GPU renderer nor the audio stack. Package render3d aliases [Mesh] as render3d.Mesh and uploads it to the GPU.
package mesh3d
