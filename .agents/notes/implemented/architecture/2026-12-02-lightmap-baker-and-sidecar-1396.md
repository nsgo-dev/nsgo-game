# Agent Note: Lightmap baker pipeline and sidecar format

Status: implemented

## Problem

Scenes could declare static lightmap participation and light bake modes (see [scene lightmap settings](2026-11-29-lightmap-scene-settings-1396.md)), and `render3d` could draw PBR lightmaps from glTF extensions, but no pure-Go offline baker existed to unwrap UV2s, trace direct and indirect lighting, and write scene lightmap data, nor did `scenemodel` load or render baked lightmaps or `game check` detect stale bakes.

## Decision

The offline lightmap baker lives in `pkg/render3d/lightbake` (imported only by `internal/gamecli` and offline tests, never by game runtimes), while the runtime sidecar schema and UV2 `.bin` codec live in `pkg/render3d` (`lightmap_io.go`), and the lighting-relevant scene digest (`sceneformat.LightmapSceneHash`) lives in `pkg/sceneformat` so both the baker and `pkg/tooling/assetcheck` share one canonical hash without pulling `lightbake` into runtime or check binaries.

### Sidecar contract (`*.lightmaps.yaml`, version 1)

- Plain-text versioned YAML (`version: 1`, `KnownFields(true)`, `# yaml-language-server: $schema=https://nsgo.games/schemas/lightmaps.v1.json`) stored beside the scene as `<stem>.lightmaps.yaml` (or named explicitly by `SceneDoc.Lightmaps`).
- Records `sceneHash` (SHA-256 of lighting-relevant resolved scene state: environment, static geometry transforms/materials/lightmap settings, lights, and probe grids excluding `LightProbeGridDoc.Data`), optional `directional: true`, optional `probeGrid` path (`*.probes.yaml`, reusing `render3d.LightProbeGridDoc`), `atlases` (PNG RGBM or Radiance `.hdr` plus optional `_dir.png`), and `objects` (per `(object, part)`: `atlas`, `scale`, `offset`, `intensity`, optional `encoding`, and `uv2`).
- `uv2.source` is either `texcoord1` (reusing existing glTF `TEXCOORD_1`) or `bin` (a tightly packed glTF-style little-endian `float32x2` `.uv2.bin` buffer with `byteOffset`, `vertexCount`, and `perCorner`). When chart unwrapping splits a shared indexed vertex across a UV seam, `perCorner: true` stores one UV2 per triangle corner so the `.bin` remains pure `VEC2` buffer data with no custom remap header and `scenemodel` expands the indexed mesh cleanly on load.

### Baking and runtime separation

- `lightbake` segments meshes into non-folding, SAT-verified non-overlapping planar charts (accelerated by an adaptive UV spatial hash; see [spatial-hash acceleration for UnwrapMesh](../bug-fix/2026-12-08-lightbake-unwrap-spatial-hash-3616.md)), packs them deterministically with skyline bin packing enforcing `padding` gutters, builds a binned-SAH BVH, traces direct `bake: static` lights and emissive NEE plus multi-bounce cosine-hemisphere indirect lighting and sky with SplitMix64 per-texel seeds (bit-identical across worker counts), applies chart-isolated edge-stopping à-trous or bilateral denoising followed by texel dilation, and bakes a `LightProbeGrid` for dynamic objects.
- `scenemodel.BuildWith` (and `scenemodel.Build` via `SceneDoc.Lightmaps` or glTF `MOZ_lightmap` / `EXT_lightmap` / `extras.lightmap`) attaches baked lightmaps and probes. `scenemodel.Renderer` draws lightmapped parts through `render3d.NewPBRLightmapPipeline` with a dynamic-only `GPULightBuffer` (`bake: static` skipped), while dynamic parts remain lit by dynamic lights and the baked `LightProbeGrid`.

## Alternatives considered

- **Storing UV2 coordinates inline in YAML**: rejected because meshes with thousands of vertices would bloat diffs and slow YAML parsing, whereas raw `float32x2` vertex attributes are explicitly model buffer data (matching glTF `.bin`).
- **Storing a custom binary header or vertex-remap table in `.uv2.bin`**: rejected to keep `.bin` strictly glTF-style raw `VEC2` data; `perCorner: true` handles seam-split indexed meshes cleanly without custom binary framing.
- **Putting `LightmapSidecarDoc` in `pkg/render3d/lightbake`**: rejected because `pkg/scenemodel` and `pkg/tooling/assetcheck` must read sidecars without pulling the offline path tracer into game runtime binaries or WebAssembly size budgets.
- **Hashing raw scene YAML bytes for staleness**: rejected because editing unrelated gameplay components, connections, or moving dynamic objects would spuriously mark static lightmaps stale, and formatting changes would trigger false positives.

## Consequences

- **Benefits**: game runtimes stay lean (zero dependency on `lightbake`); `game bake lightmaps` is deterministic across machines and worker counts; `game check` catches stale or corrupt lightmap sidecars in CI; both sidecar-baked and Blender/glTF-exported lightmaps render through one `scenemodel` PBR lightmap path.
- **Costs**: seam-split indexed meshes with `perCorner: true` expand to non-indexed vertex buffers at runtime; `scenemodel.Renderer` allocates a separate `PBRLightmap` pipeline set and dynamic-only `GPULightBuffer` when a scene contains lightmapped parts (zero overhead for unlightmapped scenes).
