# Agent Note: meshes remember the polygons their triangles come from

Status: implemented

## Problem

The OBJ and PLY importers know the quads and n-gons of a file and split them into triangles, and nothing kept which triangles belong together. Tools that edit models, such as Kiln, need the polygons for bevels, Catmull-Clark subdivision and an export to OBJ or FBX, and had to guess them back from coplanar triangles (nsgo-dev/headless-kiln#3594).

## Decision

- `mesh3d.Mesh.Faces` and `gltf.Primitive.Faces` hold the corner count of each face. Face f is the next `Faces[f]-2` triangles, so the triangle list stays what is drawn and no index is stored twice. A mesh whose faces are all triangles needs none.
- A record is valid when its triangles add up to exactly those of the mesh (`Mesh.FacesValid`). The glTF loader drops a record that does not, without an error, since another tool may have edited the file. `ExportGLB` does not write one, and `MergeMeshes` counts the triangles of such a mesh as faces of their own.
- `Mesh.Validate` does not check it. Code outside this repository copies a mesh and replaces its `Indices`; it would start to fail for a field it does not know.
- Every operation that splits, drops or reorders triangles clears `Faces`. Those that only change vertices keep it, flat normals and per-corner lightmap UVs included, because the triangles stay in their order.
- glTF has no polygons, so the record goes into the extras `nsgo_faces` of the primitive as pairs of a corner count and a run length: six quads are `[4,6]`. Extras need no extension declaration and other readers ignore them.
- Draco reorders triangles, so a record beside `KHR_draco_mesh_compression` is ignored. The meshopt index codec keeps the order and the record.

## Alternatives considered

- **Write `FB_ngon_encoding`**: an unmerged draft that marks polygons by the first vertex of a fan. A concave polygon is no fan, and two faces in a row may not start with the same vertex, so indices and vertices would have to change. It is read, for files whose exporter follows the draft.
- **Keep polygon index lists beside the triangles**: every operation that renumbers vertices would have to update both.
- **A polygon mesh type of its own**: `Build`, posing, morphing and export would need a second path.

## Consequences

- Code that replaces `Mesh.Indices` in place must clear or replace `Faces`. A replacement with the same number of triangles is not noticed by `FacesValid`.
- The corners of a face are found from its triangles: where flat shading gave them vertices of their own, the edges inside a face join by position, not by index.
