### Changed

- `gltf/meshopt`: `EncodeIndexBuffer`, and with it `gltf.CompressGLB`, restarts the vertex numbering at a triangle (0, 1, 2), so index lists joined from several pieces encode smaller (#5165).
