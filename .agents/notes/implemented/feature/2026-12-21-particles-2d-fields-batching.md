# Agent Note: 2D particle force fields, curl turbulence, flipbooks, velocity stretch, blend modes, and DrawVertices batching

Status: implemented

## Problem

The 2D `particles.Emitter` trailed both `Emitter3D` and standard 2D engines on core VFX capabilities and rendering throughput:

1. Motion forces were limited to constant gravity, spawn-sampled damping, and emitter-centered radial/tangential acceleration (see [Deterministic 2D particle forces](2026-11-29-particles-2d-forces.md)), with no world-space attractors, repulsors, vortices, box wind, 2D vector fields, or curl-noise turbulence.
2. Particle sprites picked one static random frame at spawn with uniform `ScaleX == ScaleY` and no `Blend` mode, `Flipbook2D`, `AlignToVelocity`, or `VelocityStretch`.
3. `Emitter.Draw` submitted live particles through `sprite.Batch`, where `Sprite.atlasForm()` drops out of `DrawAtlas` batching for any tinted, non-default-blend, or non-uniformly scaled sprite. Every 2D emitter with a `ColorCurve` degraded to one individual `DrawImageFrom` call per particle.
4. `Shape` lacked a line-segment emitter and an annulus (`InnerRadius`) emitter.

## Decision

`Emitter` and `Config` now support world-space 2D force fields (`Attractors []Attractor2D` covering `point`, `vortex`, `box`, and bilinear `vectorField` grids or callbacks), deterministic divergence-free 2D curl-of-value-noise turbulence (`Turbulence Turbulence2D`), animated sequential or grid-atlas flipbooks (`Flipbook Flipbook2D`), velocity alignment and clamped elongation (`AlignToVelocity`, `VelocityStretch`, `StretchMin`, `StretchMax`), canvas composite blend modes (`Blend core.CompositeOp` serialized as `alpha`, `additive`, `multiply`, `screen`), and `Line(length)` plus `Annulus(innerRadius, outerRadius)` emission shapes.

In `Emitter.Draw`, all live visible particles are packed into a reusable `[]core.CanvasVertex` slice and submitted in one `d.DrawVertices(e.Atlas.Image, e.vertices)` call per emitter (wrapped in `Save`/`SetComposite`/`Restore` only when `Blend != core.CompositeSourceOver`). Vertex colors carry per-particle `ColorCurve` RGB multiplied by `Emitter.Tint` and 8-bit alpha; particles whose quantized alpha is 0 are skipped so a vertex never collides with `DrawVertices`'s zero-color-means-white sentinel. `softraster.Rasterize` also handles `core.DrawVertices` via the shared `drawVerticesMesh` rasterizer so headless screenshots (`mcp.RenderRGBA` / `RenderPNG` and golden effect tests) render `DrawVertices` batches accurately.

In YAML and JSON (`format.go` and `schema.go`), zero values for all new fields remain omitted so existing emitter files round-trip unchanged. `tryMarshalConfigYAMLFast` falls back to the canonical `yaml.v3` encoder whenever any new field is set, avoiding drift between two encoders while keeping the fast path intact for legacy configs. `Effect` parameter bindings (`effect_bind.go`) cover the new numeric fields, shape sizes (`shape.length`, `shape.innerRadius`), flipbook fields, attractor fields, and turbulence fields.

## Alternatives considered

- **Extend `sprite.Batch` / `DrawAtlas` for tint, non-uniform scale, and blend**: `core.AtlasSprite` only carries a similarity transform (uniform scale + rotation) and cannot represent velocity-stretched quads without changing NSGo's `core` driver contract. `Drawing.DrawVertices` already exists across all NSGo targets and natively supports arbitrary quad transforms and per-vertex RGBA colors in one draw call.
- **Keep `sprite.Batch` for untinted emitters and use `DrawVertices` only when tinted/stretched/blended**: maintaining two rendering paths doubles geometry and testing surface and introduces visual sampling differences whenever a `ColorCurve` is added or removed. Using one `DrawVertices` path uniformly eliminates batch-break cliffs and still passes the existing effect-playback golden screenshots.
- **Sample 2D turbulence from two offset 2D noise fields instead of a scalar stream-function curl**: two independent noise components are not divergence-free, causing particles to clump into sinks. Taking `(dpsi/dy, -dpsi/dx)` from one quintic value-noise potential (using a 4-corner 2D slice at `phase == 0` matching the `z == 0` plane of the 3D potential for `Speed != 0`) guarantees zero analytical divergence with half the lattice lookups when static.

## Consequences

- **Benefits**: 10,000 tinted, additive, velocity-stretched 2D particles draw in 1 `DrawVertices` op with 0 steady-state heap allocations per frame for both `Update` and `Draw`. Existing untinted configs remain byte-for-byte compatible in YAML and PRNG sequence. `softraster.Rasterize` now renders `DrawVertices` meshes consistently for particles, lines, polygons, and skeletal meshes.
- **Costs**: `Emitter.Draw` emits `core.DrawVertices` rather than `core.DrawImage` / `core.DrawAtlas`, so tests inspecting raw `Drawing.Ops` or `gametest.ImageDraws` for particles (`pkg/particles`, `pkg/sceneformat`, `pkg/editor`, `examples/fountain`) were updated to inspect `DrawVertices` ops and vertex buffers.

## Verification

- `pkg/particles/features2d_test.go` covers all four `Attractor2D` kinds (world and rotated local space), `Turbulence2D` determinism and numerical zero-divergence, `Flipbook2D` sequential and grid modes, `AlignToVelocity` and clamped `VelocityStretch`, all four `Blend` modes, `Line` and `Annulus` distributions, YAML/JSON round-trip and validation errors, `Effect` parameter bindings, and `TestTenThousandTintedAdditiveStretchedSingleDrawZeroAllocs` (1 `DrawVertices` op, 0 allocs/frame).
- `TestFormatConformance`, `TestEffectFormatConformance`, `TestEffectPlaybackScreenshots`, `tools/gameschema -check`, `tools/changelog check`, `internal/repocheck`, `pkg/softraster`, `pkg/sceneformat`, `pkg/editor`, and `examples/fountain` tests verify cross-package compatibility.
