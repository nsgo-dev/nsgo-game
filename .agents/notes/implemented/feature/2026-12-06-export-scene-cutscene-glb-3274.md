# Agent Note: Deterministic GLB export of 3D scenes and fixed-fps sampled timeline cutscenes

Status: implemented

## Problem

Text-authored 3D scenes (`scenemodel.Built`) and `kind: timeline` cutscenes (`cutscene.TimelinePlayer`) could only leave the engine as static meshes (`csg.EncodeGLB` in `pkg/world3d/csg/glb.go`, [World3D CSG BSP](../architecture/2026-12-02-world3d-csg-bsp-1394.md), and static/posed drawable export via `scenemodel.ExportGLB` in [Static GLB Export](2026-12-06-scenemodel-export-glb-3273.md)) or rendered images and video. `pkg/gltf` is read-only, and neither static writer carries cameras or glTF `animations`. Exporting an animated shot to Blender, a web viewer, or another engine requires a deterministic GLB writer for `scenemodel.Built` with cameras and sampled animations, a sampler that records `TimelinePlayer.Seek` output into glTF 2.0 animation channels without duplicating per-track evaluation logic, and a CLI entry point beside `game bake csg`.

## Decision

Three components implement animated GLB export on top of a shared `internal/glb` container and buffer-view/accessor builder:

### Shared GLB framing and accessor builder (`internal/glb`)

`internal/glb` owns the 12-byte GLB header, 4-byte space-padded JSON chunk, optional 4-byte zero-padded BIN chunk (`Write`/`Encode`), and `BufferBuilder` (`AddBufferView`, `AddScalars`, `AddVec2`, `AddVec3`, `AddQuats`, `AddIndicesUint32`, `AddIndicesCompact`). `pkg/world3d/csg/glb.go` delegates binary packing and container framing to `internal/glb` (as `scenemodel.EncodeGLB` did until it became an `ExportGLB` wrapper in nsgo-dev/nsgo-game#4179, [EncodeGLB as an ExportGLB wrapper](../simplification/2026-12-20-encodeglb-exportglb-wrapper-4179.md)), avoiding a second GLB encoder while keeping `csg.EncodeGLB` deterministic and compatible with existing bake tests. Negative zero (`-0.0`) is canonicalized to `+0.0` before writing binary floats or JSON.

### Built scene GLB encoder (`scenemodel.EncodeGLB`)

Since nsgo-dev/nsgo-game#4179 `EncodeGLB` wraps `ExportGLB` with the node tree and names below and is deprecated; [EncodeGLB as an ExportGLB wrapper](../simplification/2026-12-20-encodeglb-exportglb-wrapper-4179.md) records the change.

`scenemodel.EncodeGLB(b *Built, opts GLBExportOptions) ([]byte, error)` walks every `scene3d.Node` reachable from `Built.Layers` in deterministic document order (recovered from the shared parent's `Children()` slice with lexicographic fallback for detached layers):

- **Nodes and naming**: layer nodes keep their layer name, scene objects keep their object ID, and model sub-nodes created under an object are named `<objectID>/<nodeName>` (falling back to `<objectID>/node_<idx>` when unnamed). Each node carries its local `translation`, `rotation`, and `scale` (omitting identity components) and attaches a perspective or orthographic glTF camera when present in `Built.Cameras`.
- **Geometry and materials**: binary vertex/index accessors (`POSITION` with `min`/`max`, `NORMAL`, `TEXCOORD_0` when present, `uint32` triangle indices) are cached per distinct `Part.MeshID`, and glTF meshes are cached by ordered `(Part.MeshID, gltfMaterialIndex)` signature. One PBR metallic-roughness material is written per distinct `Part.MaterialID` with clamped base color/metallic/roughness, `emissiveFactor` (normalized with `KHR_materials_emissive_strength` when above 1), `alphaMode`, `alphaCutoff` (emitted only for `render3d.AlphaMask`), and `doubleSided`. Texture embedding is out of scope for `EncodeGLB`.
- **Animations**: `GLBExportOptions.Animations` embeds sampled `LINEAR` animations using one shared `SCALAR` float32 input accessor (with `min`/`max` and no `bufferView.target`) per animation and per-channel output accessors (also omitting `bufferView.target` per glTF 2.0). An animation with `CameraNode` adds a root camera node (such as `cutscene_camera`) so camera channels can target it by name.

### Fixed-fps timeline sampler (`cutscene.SampleGLTFAnimation`) and CLI (`game export glb`)

`cutscene.SampleGLTFAnimation(p *TimelinePlayer, b *scenemodel.Built, fps int) (scenemodel.GLBAnimation, error)` validates `fps` in `1..240` and 3D mode, snapshots every `Built` node's `Local` transform, and seeks `p` through `k = 0..ceil(Length*fps)` (computed with exact integer nanosecond arithmetic and clamped to `Length`, deduplicating if float32 rounding would repeat the final timestamp). For every node whose `Local` transform differs from its initial pose or first sample, only the changing paths emit `LINEAR` channels (`translation`, `rotation`, `scale`). Consecutive rotation keyframes are sign-flipped whenever their dot product is negative so `LINEAR` slerp never takes the long arc across the quaternion double cover. When camera clips exist, `TimelinePlayer.Camera3D()` is recorded on a `cutscene_camera` node with `translation` and `rotation` channels. A `defer` calls `p.Reset()` and restores all sampled `Built` node transforms so sampling leaves the caller's scene unchanged.

`game export glb <scene.yaml> [--cutscene <file.cutscene.yaml>] [--fps 30] -o <out.glb>` lives in `internal/gamecli/export.go` next to `bakeCommand`, hoisting flags written after positional arguments and refusing `--fps` outside `1..240`, non-timeline cutscenes, and cutscenes whose `scene:` field does not match `<scene.yaml>`.

## Alternatives considered

1. **Translate each timeline track kind analytically into glTF cubic-spline or keyframe curves**: produces sparser keyframes for simple linear clips, but requires reimplementing `move3d` paths, `easeInOut` curves, `animation` blending, `aim`, `ik`, `splineik`, and nested `control` cutscenes in the exporter and risks divergence from `TimelinePlayer.Seek`. Fixed-fps sampling of `Seek` handles every track kind that mutates `scene3d.Node.Local` identically with one compact code path.
2. **Export a generic encoder in `pkg/gltf` first**: requires designing a public writer for every glTF 2.0 feature (skins, morph targets, extensions, arbitrary buffer layouts) before animated cutscene export can ship. Sharing binary framing and accessor packing in `internal/glb` and keeping the scene/animation assembly in `pkg/scenemodel` keeps the public API focused while eliminating duplicate GLB encoding between `csg.EncodeGLB` and `scenemodel.EncodeGLB`.
3. **Mutate an existing scene camera node when camera clips are present**: fails when a cutscene uses multiple cameras, blends back to a gameplay camera, or has no authored camera object in the scene. Emitting a dedicated `cutscene_camera` root node preserves every authored scene camera intact while faithfully carrying the evaluated `TimelinePlayer.Camera3D()` viewpoint.

## Consequences

- **Benefits**: any built 3D scene and `kind: timeline` cutscene can be exported deterministically to a spec-compliant `.glb` file via Go API or `game export glb`, round-tripping through `gltf.Load` and `scenemodel.Renderer` with golden render verification. `csg.EncodeGLB` and `scenemodel.EncodeGLB` share one buffer/accessor builder and container framer in `internal/glb`.
- **Costs**: core glTF 2.0 omits activation/visibility, animated FOV, dialogue, sound, music, signals, 2D particles, embedded textures, and `anim3d` skeletal joint animation (tracked separately under #3192); these limitations are documented in `docs/en/` and `docs/zh/`. `pkg/scenemodel/testdata/golden/encode_glb_roundtrip.png` adds a small golden render reference.
- **Verification**: `go tool nsgo test ./internal/glb ./pkg/world3d/csg ./pkg/scenemodel ./pkg/cutscene ./internal/gamecli ./internal/repocheck`, `go tool nsgo check`, `go run ./tools/changelog check`, and `bun run verify-notes`.
