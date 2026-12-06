// Package csg is experimental: its API may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package csg provides pure-Go constructive solid geometry (CSG) boolean
// operations (union, intersection, subtraction) on closed manifold triangle
// meshes, parametric blockout shape generators (box, sphere, cylinder, cone,
// capsule, torus, extruded/spun/path-swept polygons, extruded text, and arbitrary meshes),
// render3d.Mesh output with normals, UVs, and per-face material IDs,
// physics3d.TriMeshCollider generation, and deterministic GLB export.
package csg
