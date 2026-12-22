# Agent Note: render3d 3D visual helpers, GPU debug lines, infinite grid, and ViewHelper

Status: implemented

## Problem

`render3d.DebugDraw` only offered seven low-level primitives projected on the CPU into a 2D `*core.Drawing` overlay with no depth occlusion, no GPU infinite ground grid, and no interactive corner orientation gizmo (#4298). Inspecting skeletons, lights, reflection probes, non-uniformly scaled mesh normals/tangents, camera frustums, and depth-occluded geometry in both games and editor viewports required ad-hoc boilerplate in every caller.

## Decision

- **Zero-allocation `DebugDraw` segment helpers (`pkg/render3d/debug_helpers.go`)**: add `Arrow`, `OBB`, `Plane`, `PolarGrid`, `DirectionalLight`, `SpotLight`, `PointLight`, `RectAreaLight` (scale-invariant Gram-Schmidt collinearity check), `ReflectionProbe`, `CameraFrustum` (preserving legacy `Frustum` while adding near-plane emphasis and a camera-up triangle using right-handed frustum orientation `right.Cross(up).Dot(z1Center - z0Center)` so both perspective and orthographic forward-Z/reversed-Z cameras identify the near plane accurately, and rejecting singular affine matrices via determinant checks), `Skeleton` / `SkeletonFrom` (via structural `SkeletonSource` so `pkg/render3d` does not import `pkg/scenemodel`), `VertexNormals` (using `math3d.NormalMatrix` inverse-transpose so non-uniform and negative-determinant scales preserve perpendicularity), and `VertexTangents`. Every helper sanitizes degenerate, extreme-magnitude, and non-finite inputs without panics, NaNs, or steady-state heap allocations.
- **Screen-space quad GPU debug lines (`pkg/render3d/debug_gpu.go`)**: `DebugLineRenderer` expands each 3D segment into 6 triangle-list vertices (a camera-facing screen-space quad clipped against the near plane in clip space before computing the screen perpendicular) and renders with cached pipelines per `(ColorFormat, DepthFormat, SampleCount, ReversedZ, DepthMode, LinearOutput, xrayPass)`. Parameter uniforms use a dynamic-offset uniform buffer (`HasDynamicOffset: true`, aligned to `MinUniformBufferAlignment`, 64-slot ring or dynamic growth under `BeginFrame()`), and `BeginFrame()` sub-allocates vertex slices and defers closing buffers replaced by growth until the next frame or `Close()`, so multiple `Upload`/`DrawWithOptions` calls in one command encoder never clobber each other's uniforms or vertices. Without an explicit viewport the renderer reads `dev.SurfaceSize()` at every draw rather than once at construction, so line widths survive a resize, and `SetViewport(0, 0)` returns to that tracking; widths are in the viewport's units, so a HiDPI view passes its size in points.
- **World-space camera-following XZ quad for `InfiniteGrid` (`pkg/render3d/infinite_grid.go`)**: the vertex stage generates a 6-vertex world-space quad directly on `y = y_offset` snapped to `floor(cam_pos.xz / major_step) * major_step` (recovering the camera position from `camera.eye` for perspective cameras and `-(R^T * t)` from `camera.view` for orthographic cameras), and the fragment stage evaluates independent X/Z analytical `fwidth` anti-aliased minor/major coverage in snapped local XZ coordinates (eliminating float32 swimming at large world coordinates) with per-axis Nyquist fade, X/Z axis highlights, horizon distance fade, and grazing-angle fade.
- **Interactive `ViewHelper` (`pkg/render3d/view_helper.go`)**: projects all 6 cardinal axis handles into a configurable viewport corner, insertion-sorts them back-to-front by view-space Z in a fixed `[6]ViewHelperHandle` array (zero allocations), renders into `*core.Drawing`, hit-tests front-to-back, computes exact right-handed `TargetForwardUp` / `TargetRotation` matching `scene3d.Camera` (`-Z` forward, `+Y` up), and runs cubic ease-out shortest-path slerp transitions via `StartSnap` / `Update`.

## Alternatives considered

- **`gpu.TopologyLineList` for `DebugLineRenderer`**: rejected because NSGo `v0.7.0`'s software rasterizer (`internal/driver/gpu_software.go:1677`, tracked in `nsgo-dev/nsgo#5324`) treats every non-`TriangleStrip` topology as `TriangleList`, dropping or mis-rasterizing line lists, and hardware Metal/D3D11/WebGPU backends lock native lines to 1px width regardless of `DebugLine.Width`. Screen-space quad expansion works identically across all backends and honors per-segment widths while preserving exact clip-space depth interpolation.
- **Fullscreen ray-plane intersection with `@builtin(frag_depth)` for `InfiniteGrid`**: rejected because NSGo `v0.7.0` parses `@builtin(frag_depth)` into `shaderir.BuiltinFragDepth` (`internal/shader/wgsl/pipeline.go:1657`, tracked in `nsgo-dev/nsgo#5097`) but its MSL, WGSL, GLSL, HLSL emitters and software VM ignore `Builtin` on `FragmentOutputMeta` and emit it as a conflicting `@location(0)` color output. Placing a camera-following quad directly on `y = y_offset` lets hardware and software rasterizers interpolate exact forward-Z and reversed-Z clip depth natively while keeping early-Z intact.
- **Direct `*scenemodel.Skin` parameter on `DebugDraw.Skeleton`**: rejected because `pkg/render3d` sits below `pkg/scenemodel` in the package dependency graph. Accepting `worldJointMatrices []math3d.Mat4, parents []int` plus the structural `SkeletonSource` interface keeps `pkg/render3d` decoupled.

## Consequences

- Games and editor viewports can draw depth-tested or X-ray 3D debug overlays, infinite fading ground grids, and interactive camera orientation widgets on every NSGo target (including headless software GPU tests and WebGL 2 / GLES 3.0 `NoGPUCompute` builds) without platform-specific workarounds.
- Two upstream NSGo limitations discovered during implementation (`nsgo-dev/nsgo#5324` for `GPUTopologyLineList` in `GPUSoftwareDevice`, and `nsgo-dev/nsgo#5097` for `shaderir.BuiltinFragDepth` in shader emitters/VM) are cleanly avoided in `pkg/render3d`.
- `DebugLineRenderer` expands each segment to 6 vertices (240 bytes) rather than 2, which is negligible for debug overlays (10k lines = 2.4 MB) and enables arbitrary line widths.

## Verification

- `gofmt -l ./pkg/render3d`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo check ./pkg/render3d/...`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./pkg/render3d -- -race -run 'Test.*Debug|Test.*Helper|Test.*Grid|Test.*ViewHelper|Test.*Skeleton|Test.*VertexNormal'`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 GOOS=js GOARCH=wasm go build ./pkg/render3d/...`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./pkg/render3d/...`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./internal/repocheck -- -run 'TestAgentSkillValid|TestNoPrivateFindings|TestStabilityTable|TestPackageCatalog|TestFormatPackagesRunConformance|TestDocGoSamples|TestCLI'`
- `go run ./tools/changelog check` and `bun .agents/skills/write-notes-like-deepseek/scripts/verify-*.ts`
