package render3d

import "github.com/nsgo-dev/nsgo-game/pkg/mesh3d"

// MergeMeshes combines meshes into one [Mesh], preserving every per-vertex attribute
// (Positions, Normals, UVs, UV2s, Colors, LinearColors, Tangents, ExtraUVs, and Custom).
// It delegates to [mesh3d.MergeMeshes]; all CPU geometry methods on [Mesh] (WeldVertices,
// Transform, Center, BoundingSphere, ToNonIndexed, and FlipWinding) are available directly
// through the [Mesh] type alias.
func MergeMeshes(meshes []Mesh, buildGroups bool) (Mesh, error) {
	return mesh3d.MergeMeshes(meshes, buildGroups)
}
