# Agent Note: nsgo-cycles import as a build-time converter in its own module

Status: implemented

## Problem

nsgo-cycles (`github.com/oneo-dev/nsgo-cycles`) is a pure-Go modeler and path tracer whose UI-free engine packages (`scene`, `sceneyaml`, `gltfio`, `bake`) are meant for games. Games need to load its YAML scenes and bake lighting with its path tracer at build time (#4013). It is unreleased and its repository is private, so neither every consumer of the root module nor CI's `github.token` can fetch it, and its path tracer is dev-only code that release builds must not link.

## Decision

`pkg/tooling/cycles3d` is a module of its own (`github.com/nsgo-dev/game/pkg/tooling/cycles3d`) that requires nsgo-cycles at a pseudo-version of its main branch and the root module through `replace github.com/nsgo-dev/game => ../../..`. It is not listed in `go.work`, and the root `go.mod` does not require it, so the root module graph, the root module zip and every CI job stay free of nsgo-cycles. Contributors test it with `GOWORK=off GOPRIVATE=github.com/oneo-dev/*` from its directory.

It is a converter, not a runtime loader. `Convert` writes NSGo Game's own formats, so a game loads the result with `sceneformat`, `scenemodel` and `render3d` and links no nsgo-cycles code:

- **Model**: one GLB from nsgo-cycles' `gltfio`, exported from a flat scene of the already evaluated meshes, so each visible mesh or curve object is a root node at the origin named after it. Exporting the source scene directly would nest children under their parents, so `modelNode` would draw a subtree twice, and re-evaluating modifiers after moving objects would change booleans and displacement that depend on placement.
- **Scene file**: one object per mesh object (`model`, `modelNode`) at its world transform converted to Y up (`zToY·W·yToZ`; lights and cameras `zToY·W`, since both formats look along local -Z), and native `light` and `camera` objects rather than `modelLights` and glTF cameras, so lights can carry `bake: static`.
- **Units**: lights convert so the rasterizer's `BRDF × intensity × N·L / d²` gives the radiance the path tracer does: `P / 4π` for point and spot, strength for sun, `P / π` for area, world radiance as ambient.
- **Lightmaps**: `bake.Bake` of type diffuse with `NoColor`, which is the factor `EvaluatePBRLightmap` multiplies base color by, one RGBM PNG or `.hdr` per object, bound per part through a `*.lightmaps.yaml` sidecar whose `sceneHash` is `sceneformat.LightmapSceneHash` of the written scene, so `game check` detects staleness. The lightmap UV map must export as `TEXCOORD_1` (sidecar `texcoord1`) or `TEXCOORD_0` (copied into a `.uv2.bin` buffer), because `pkg/gltf` reads no higher sets.

## Alternatives considered

1. **Require nsgo-cycles from the root module, with a runtime `pkg/cycles3d` loader**: games could ship the YAML and load it directly. Rejected because a private, unreleased requirement breaks `go mod download` for every consumer and every CI job, and evaluating modifiers and booleans at load time links most of nsgo-cycles into shipped games for no gain over converted files.
2. **glTF exchange only, with lightmaps embedded as `EXT_lightmap` in the GLB**: one self-contained file. Rejected because the extension sits on materials, which objects share, so every baked object would need cloned materials written by patching nsgo-cycles' output, and the scene would lose `game check`'s staleness check and `bake: static` lights.
3. **List the module in `go.work`**: one `go` invocation would cover it. Rejected because the workspace build list would then include nsgo-cycles, and every root command in CI would try to fetch it.

## Consequences

- Games and the root module are unaffected: nothing outside `pkg/tooling/cycles3d` imports it, and its tree stays out of the root module zip by its own `go.mod`.
- CI does not test the module until nsgo-cycles can be fetched without credentials; its tests run locally (`go tool nsgo test ./...` in the module), and the require of the root module lags main like any pseudo-version.
- Each object gets its own lightmap file instead of a packed atlas, and hierarchy, animation, HDRI worlds and depth of field are not carried over; the converter warns about each.
- On the default render path lightmapped parts skip the in-shader tone map (#4014), so the guide renders baked scenes through an HDR target until that is fixed.
- Testing: `convert_test.go` builds the converted sample room with `scenemodel.Build`, checks materials, lights, the active camera and transforms against the source's world matrices, renders it with `scenemodel.RenderImage` with and without lightmaps, checks the floor lightmap is lit in the open and dark under the block, and checks that conversions are byte-identical across thread counts.
