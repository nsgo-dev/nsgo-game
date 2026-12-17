# Agent Note: Deterministic 3D smoke and fire domains rendered as density-texture fog volumes

Status: implemented

## Problem

Scene files could previously express volumetric media only through analytic `fogVolume` boxes, ellipsoids, and cylinders with constant density and closed-form integration (`pkg/render3d/fog_volume_pass.go`). Text-authored scenes and headless timeline renderers (such as `scenemodel.Renderer` on NSGo's software GPU) could not author rising smoke plumes, billowing eddies, self-shadowed clouds, or fire transitioning into smoke over time, nor scrub a timeline backwards and reach the exact grids produced by playing forward.

## Decision

We simulate gas domains on the CPU in pure Go (`pkg/fluid3d`), expose them in version 4 scenes (`sceneformat.ObjectDoc.SmokeDomain`), manage checkpointed timeline seeking in `pkg/scenemodel` (`Built.SmokeDomains`, `Built.SeekTime`), and render them by extending `render3d.FogVolume` and `FogVolumePass` with a lazily compiled 3D density-texture ray-march pipeline variant backed by NSGo's `gpu.Dim3D` `FormatRGBA16Float` volume textures.

### Solver and determinism (`pkg/fluid3d`)

- `Domain` runs Stam's stable-fluids loop on a MAC staggered grid (`velX`, `velY`, `velZ` on cell faces; `density`, `temperature` on cell centers) so the 6-neighbor pressure Laplacian matches discrete face divergence with zero checkerboard nullspace and exact closed (Neumann) or open (Dirichlet zero-pressure) walls.
- Every multiply-add product wraps products in explicit `float32(...)` conversions (matching `internal/detmath`) to prevent Go's arm64 compiler from fusing `FMADDS` / `FMSUBS`, and density/temperature decay uses implicit Euler `1 / (1 + float32(rate*dt))` rather than `math.Exp` so `amd64`, `arm64`, and `wasm` produce bit-identical grids.
- Multi-core Z-slab parallelism never performs cross-worker floating-point reductions (red-black Gauss-Seidel updates opposite parity cells in two passes; advection, buoyancy, vorticity, and decay write disjoint cells), guaranteeing identical FNV-1a digests under `GOMAXPROCS=1` and `GOMAXPROCS=8`.
- `Buoyancy` and `HeatBuoyancy` are signed: the vertical force is linear in both, so a negative value makes cold, heavy gas sink and pool (#4034), while `Vorticity`, `Dissipation` and `Cooling` stay non-negative because negative rates would amplify instead of decay. The buoyancy pass runs when either coefficient is non-zero, so configs that were valid before take the same code path and keep their golden hashes; flipping gravity on the whole domain was rejected because it would also invert heat-driven rise.
- Seeded symmetry-breaking curl perturbation hashes `(seed, substep, sourceIndex, i, j, k)` with SplitMix64 inside active sources.
- Directional self-shadowing precomputes per-cell Beer-Lambert transmittance toward the primary directional light in O(N) via a causal upwind slice sweep along the light's dominant axis (`Domain.ComputeLightTransmittance`).

### Formats, seeking, and GPU rendering

- `sceneformat.SmokeDomainDoc` lives on `ObjectDoc` and `ObjectOverride` (version 4 only), with `Resolution` in `[4, 128]`, total cell cap `MaxSmokeCells = 1 << 20` (1,048,576), `StepRate` in `(0, 240]` Hz, `Substeps` in `[1, 16]`, 2–8 CSS emission ramp stops, cross-object source ID validation in `Validate`, instance ID prefixing in `Resolve`, and field-wise three-way merge in `Merge`.
- `scenemodel.SmokeDomain.SeekTime(t)` steps at fixed `stepRate`, skips hidden/disabled domains, reads current world transforms of source nodes on every step (so cutscene `actor` tracks move emitters naturally), and caches deep snapshots every 12 steps so backward seeks restore the nearest checkpoint or step 0 and replay to grids byte-identical to a fresh seek.
- `render3d.FogVolume.DensityVolume` carries a `gpu.Dim3D` `FormatRGBA16Float` texture (`R`=density, `G`=temperature, `B`=precomputed directional light transmittance, `A`=1) plus optional CPU `Grid` (for `EvaluateRay`) and `Fire` ramp. `FormatRGBA16Float` is used because NSGo exposes `FormatRGBA16Float` (core and linear-filterable across Metal, Vulkan, OpenGL, WebGL 2, GLES 3.0, and software GPU) rather than `R16Float`/`RG16Float`, and packing all three channels avoids multiple 3D textures.
- `FogVolumePass` compiles the 48-step (`FogVolumeDensitySteps`) ray-march shader lazily on first density-volume draw, keeping the analytic `FogVolumeWGSL` untouched and allocating zero 3D textures or density pipelines for scenes without smoke domains. `scenemodel.NewRenderer` fails immediately with a clear error if a scene contains smoke domains on a device where `Device.SupportsTexture3D()` is false, and `Renderer` re-uploads a domain's 3D texture only when its revision or directional light direction changes.

## Alternatives considered

1. **Compute-shader GPU fluid solver**: running advection and pressure projection on the GPU could lower per-step latency on discrete desktop GPUs. Rejected because NSGo's WebGL 2 and Android GLES 3.0 targets do not support compute shaders, GPU floating-point reduction and scheduling vary across vendors (breaking headless bit-exact determinism), and only the scalar density/temperature/transmittance volume needs to reach the GPU.
2. **Collocated cell-centered velocity grid**: storing `velX/velY/velZ` at cell centers simplifies indexing. Rejected because central-difference divergence paired with a 6-neighbor pressure Laplacian admits checkerboard pressure modes and weaker wall flux conservation than a MAC staggered grid.
3. **Separate `SmokeVolumePass` instead of a pipeline variant on `FogVolumePass`**: isolating density ray marching into a second pass would leave `FogVolumePass` untouched. Rejected because analytic fog volumes, smoke domains, and transparent meshes must interleave in exact back-to-front `render3d.Queue` order without duplicating scene depth, shadow-map, and bind-group plumbing.
4. **Two-channel `RG8Unorm` 3D texture or separate light-shadow ray march in the fragment shader**: `RG8Unorm` uses 4× less VRAM than `RGBA16Float`, and marching a secondary shadow ray inside the fragment shader would avoid CPU light propagation. Rejected because unnormalized densities and temperatures above `1.0` clip in `RG8Unorm`, NSGo does not expose `R16Float`/`RG16Float`, and inner shadow marches multiply software-GPU fragment cost by 6–8× whereas the CPU causal slice sweep runs in O(N) (<1 ms) and fits cleanly into channel B of `RGBA16Float`.

## Consequences

- **Benefits**: YAML scenes author deterministic, seekable 3D smoke and fire with self-shadowing, moving sources, and full software-GPU/WebGL 2/GLES 3.0 portability; scenes without smoke domains pay zero memory or shader compilation cost; pure-Go `EvaluateRay` verifies the GPU shader pixel-for-pixel.
- **Costs**: `64^3` domains take ~89.7 ms per simulation step on a 12-core/24-thread Ryzen 9 3900X (`BenchmarkDomainStep64`) and ~2 MB of 3D texture memory (`FormatRGBA16Float` at 8 bytes/voxel, up to 8 MB at the `2^20`-cell cap), plus checkpoint snapshots stored in RAM every 12 steps while seeking forward. Liquids, interior mesh obstacles, and sparse/adaptive grids remain out of scope.
- **Verification**: `go tool nsgo test ./pkg/fluid3d ./pkg/sceneformat ./pkg/render3d ./pkg/scenemodel ./internal/repocheck`, cross-architecture (`amd64` and `arm64`) and `GOMAXPROCS=1`/`GOMAXPROCS=8` 48-step hash verification in `pkg/fluid3d`, `go run ./tools/gameschema -check`, `go run ./tools/changelog check`, `bun run verify-notes`, and `go tool nsgo check`.
