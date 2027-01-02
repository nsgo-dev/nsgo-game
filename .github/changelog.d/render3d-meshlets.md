### Added

- `pkg/render3d`: add pure-Go 64-triangle meshlet clusterizer and border-locked seamless Cluster Hierarchy LOD DAG (`BuildMeshlets`, `MeshletAsset`), and GPU-driven WGSL compute meshlet culler with `HiZPyramid` occlusion, telescoping 4x4 Bayer LOD crossfade, and single-`DrawIndirect` vertex pulling (`UploadMeshletAsset`, `MeshletCuller`, `MeshletVertexPullWGSLForGroup`, `MeshletDitherWGSL`).
