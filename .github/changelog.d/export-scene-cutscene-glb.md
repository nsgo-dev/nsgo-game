### Added

- `game/pkg/scenemodel`: `EncodeGLB` exports a built 3D scene (layers, objects, model sub-nodes, shared geometry/materials, cameras, and optional sampled `LINEAR` TRS animations) to a deterministic binary glTF 2.0 (`.glb`) asset (#3274).
- `game/pkg/cutscene`: `SampleGLTFAnimation` samples a 3D `TimelinePlayer` at a fixed fps (`1..240`) into `LINEAR` per-node TRS channels with quaternion hemisphere continuity and an optional `cutscene_camera` node for camera clips (#3274).
- `game/cmd/game`: `game export glb <scene.yaml> [--cutscene <file.cutscene.yaml>] [--fps 30] -o <out.glb>` exports a 3D scene and optional sampled timeline cutscene directly to `.glb` (#3274).
