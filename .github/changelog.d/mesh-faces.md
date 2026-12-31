### Added

- `game/pkg/mesh3d`: `Mesh.Faces` records which consecutive triangles are one quad or n-gon, and `Mesh.FacesValid` tells whether it still fits the triangles; merging, normals, tangents, welding, transforms and deformations without cuts keep it, and operations that split, drop or reorder triangles clear it (nsgo-dev/headless-kiln#3594).
- `game/pkg/gltf`: `Primitive.Faces` holds the polygons of OBJ and PLY files and of glTF primitives that record them in the extras `nsgo_faces` or mark them with `FB_ngon_encoding` (nsgo-dev/headless-kiln#3594).
- `game/pkg/scenemodel`: `Build` gives a model's meshes their polygons and `ExportGLB` writes them as the extras `nsgo_faces`, which other viewers ignore (nsgo-dev/headless-kiln#3594).
