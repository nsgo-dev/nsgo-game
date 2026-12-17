### Added

- `game/pkg/render3d`, `game/pkg/gltf`, `game/pkg/scenemodel`: application-specific vertex attributes (names starting with an underscore, such as `_MASK`) load from glTF into `render3d.Mesh.Custom` through `gltf.Primitive.Custom` and `Build`, and `ExportGLB` writes them back as accessors with the same name and component type, so masks baked in code reach the file without post-processing (#4030).
