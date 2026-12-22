### Added

- `pkg/gltf`: parse attachment sockets from `Socket_*` / `*-socket` node names and `extras.socket` metadata via `NodeSocket`, `ParseNodeSocket`, `Node.IsSocket`, `Document.IsSocketNode`, and `Document.SocketNodes`, excluding socket nodes from `Node.IsDrawable` (#4437).
- `pkg/scenemodel`: populate `Built.Sockets` with `Socket`, `Built.Socket`, `Built.SocketsByTag`, and live animated `Built.SocketWorldTransform` tracking across root, rigid node-parented, and bone-parented sockets while excluding socket nodes and their child helper meshes from `Built.Drawables` (#4437).
- `tools/blender`: ship the official Blender 4.x+ `nsgo_bridge` add-on (`blender_manifest.toml`, N-panel UI for colliders/LODs/sockets/pre-flight, deterministic `.material.yaml` and `.import.yaml` sidecar generators, zip packager) and shared headless CLI `tools/blender/export_glb.py` (#4437).

### Changed

- `pkg/launcher`: wire the `kiln-blender-sync` plugin to locate and run `tools/blender/export_glb.py` via `blender --background ... --python ...` across project `.blend` sources followed by `game check` instead of `blender --version` (#4437).
