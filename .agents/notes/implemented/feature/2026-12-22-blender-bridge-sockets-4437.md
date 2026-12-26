# Agent Note: Blender 4.x+ Bridge Add-on, glTF Socket Empties, and Material Sidecar Export

Status: implemented

## Problem

Authors preparing 3D assets in Blender 4.x had to follow manual checklists for metric units, `-Y` forward orientation, 4-bone weight normalization, and Pose Marker event scripts, copy-paste a non-existent `tools/convert_to_glb.py` helper from documentation, and hand-type collider suffixes or raw JSON custom properties. On the runtime side, `pkg/gltf` and `pkg/scenemodel` lacked a first-class convention and live animated transform API for attachment sockets (`Socket_*` / `-socket` / `extras.socket`), nothing emitted `.material.yaml` sidecars matching `pkg/tooling/hotreload/material.go`, and the launcher's `kiln-blender-sync` plugin only executed `blender --version`.

## Decision

1. **First-class glTF socket contract (`pkg/gltf/socket.go`)**:
   - `ParseNodeSocket`, `Node.IsSocket`, `Document.IsSocketNode`, and `Document.SocketNodes` recognize `Socket_<Name>` prefixes, `<Name>-socket` suffixes (case-insensitive, stripping Blender `.001` duplicate numbers), and explicit `extras.socket` (`true`/`false`, string shorthand, or structured `{name, bone, tags, offset, rotation, scale}`, accepting `tags` as either a JSON string array or a Blender `IDProperty`-compatible comma-separated string).
   - `Document.SocketNodes` returns results deterministically by node index, resolves parent bone/skin indices either from explicit `extras.socket.bone`, self-joint binding, or cycle-guarded ancestor traversal, aligns bind-pose `WorldMatrix` with `boneWorld * socketLocal` for unparented `extras.socket.bone` sockets, preserves node TRS components not overridden in `extras.socket`, and rejects non-finite TRS or malformed `extras.socket` fields cleanly.
   - `Node.IsDrawable` returns `false` for socket nodes, and `Document.DrawableNodes` / `SceneDrawableNodes` exclude both socket nodes and child helper meshes parented beneath them.
2. **Live animated socket tracking (`pkg/scenemodel/socket.go`, `pkg/scenemodel/build.go`)**:
   - `scenemodel.Build` propagates an `inSocket` flag down glTF node recursion so both socket nodes and any debug helper meshes parented beneath them are omitted from `Built.Drawables` while preserving their `scene3d.Node` hierarchy for transforms.
   - `Built.Sockets` records each instantiated socket with `Built.Socket`, `Built.SocketsByTag`, and `Built.SocketWorldTransform(name, modelWorld)`. World transforms are computed live from the `scene3d.Node` local transform chain relative to the owning object's root (`modelWorld * animatedParentWorld * socketLocal`), supporting root sockets, rigid node-parented sockets, hierarchy bone-parented sockets, and `extras.socket.bone`-bound sockets posed via `anim3d.Player` or `Skin.ApplyPose`.
3. **Official Blender 4.x+ add-on and headless CLI (`tools/blender/nsgo_bridge/`, `tools/blender/export_glb.py`)**:
   - Ships both `blender_manifest.toml` (Blender 4.2+ Extension, `blender_version_min = "4.2.0"`, packaged at the ZIP root by default) and `bl_info` (Blender 4.0–4.1 legacy add-on via `--legacy-zip`), with a pure-Python deterministic `.zip` packager (`--package-addon`).
   - All pre-flight validators (metric units, `-Y` forward / `+Z` up, negative/unapplied scale, signed-volume/normal orientation, top-4 weight limiting + normalization, Pose Marker → `action["events"]`), collider/LOD/socket metadata builders, and `.material.yaml` / `.import.yaml` renderers are pure Python with zero third-party or `bpy` import-time dependencies so unit tests run under plain `python3 -m unittest` and Go integration tests verify emitted YAML directly against `hotreload.ParseMaterial` and `importsettings.Parse`.
   - `.material.yaml` sidecars emit strictly `hotreload.MaterialDef` version 1 fields (`blend`, `cull`, `frontFace`, `depthWrite`, sorted `scalars`, `vec3`/`vec4`, quoted CSS `colors`, and validated slash-separated relative `textures`) with zero unknown keys.
4. **NSGo Launcher `kiln-blender-sync` bridge** (now in [its own repository](../architecture/2026-12-27-launcher-in-its-own-repository.md)):
   - Locates `tools/blender/export_glb.py` (from the `exportScript` setting or project/`repoDir`/workspace ancestor search with `~/` expansion), enforces `sourceDir`/`outputDir` containment inside the project directory, discovers `.blend` files under `sourceDir` (default `art/`) deterministically, invokes `blender --background <blend> --python <export_glb.py> -- --output <glb> ...` via `Hooks.RunCommand`, and runs `game check` via `Hooks.RunGameTool` only after every export succeeds.

## Alternatives considered

- **Emit flat PBR keys (`baseColor`, `metallic`, `roughness`, `doubleSided`) at the top level of `.material.yaml`**: rejected because `pkg/tooling/hotreload/material.go` enforces `yaml.Decoder.KnownFields(true)` against `MaterialDef`; mapping PBR parameters onto `blend`, `cull`, `depthWrite`, `scalars`, `vec3`/`vec4`, `colors`, and `textures` keeps full compatibility with the existing hot-reload material schema without widening or forking the file format.
- **Require `PyYAML` or Blender's `bpy` inside the Python test suite**: rejected because neither Blender nor PyYAML is guaranteed on CI hosts; a deterministic pure-Python YAML writer and `bpy`-decoupled preflight/exporter modules allow full Python unittest coverage plus Go-to-Python round-trip validation on every platform.
- **Compute `SocketWorldTransform` by inverting `ModelNode.WorldMatrix()` and multiplying `Node.WorldMatrix()`**: rejected because a singular/zero-scaled `ModelNode` would fail matrix inversion and introduce extra floating-point drift; composing the live local transform chain from `ModelNode` down to `Socket.Node` (or `Socket.BoneNode`) is exact and always succeeds.

## Consequences

- **Benefits**: Artists get one-click pre-flight, collider/LOD/socket authoring UI, deterministic `.glb` + sidecar export, and launcher-integrated `game check`; gameplay code gets live animated bone/node socket queries without rendering debug gizmo meshes; CI validates Python and Go format contracts together without needing Blender installed.
- **Costs**: `material_yaml.py` maintains a pure-Python serializer that must stay aligned with `hotreload.MaterialDef` and `importsettings.File` when those schemas evolve; `TestBlenderBridgeGeneratedSidecarsAndGLTF` enforces that alignment automatically in `pkg/scenemodel`.
- **Related notes**: [EncodeGLB and ExportGLB wrapper simplification](../simplification/2026-12-20-encodeglb-exportglb-wrapper-4179.md) notes future `ExportGLB` node-retention options (`KeepNodes`, `KeepSkeleton`) for sockets; this change focuses on glTF import and runtime tracking without modifying `ExportGLB`.
