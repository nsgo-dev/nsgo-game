### Changed

- `pkg/gltf`: specialize packed and strided accessor decoding, cache shared animation keyframe timestamps, pre-size `DrawableTriangles`, and eliminate cubic-spline sampling allocations.
- `pkg/sceneformat`: accelerate 3D scene validation, copy-on-write YAML canonicalization, and cached negative-zero normalization in `internal/yamlzero`.
- `pkg/render3d`: optimize `Queue.Build` with compact sort keys, lazy visibility ID maps, and precomputed frustum tolerances, and optimize mesh, skin, material, light, and camera buffer packing.
- `pkg/mesh3d`: optimize vertex/index buffer packing, smooth normal generation, tangent generation, and bounding-box calculation.
