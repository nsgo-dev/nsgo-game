# Agent Note: Rectangular area lights (`kind: area` with `size`)

Status: implemented

## Problem

3D scene lights were limited to `directional`, `point`, and `spot` punctual emitters (`sceneformat.LightKind`, `render3d.ClusterLightKind`). Authoring a softbox or key/fill panel required approximating it with multiple point lights, which produces pinpoint highlights on glossy surfaces and consumes multiple slots in the clustered light budget; headless scene authors and agents porting Blender lighting setups had no area light field to write (#3230).

## Decision

`sceneformat.LightArea` (`kind: area`) adds one-sided rectangular emitters centered on the object's origin in its local XY plane, emitting along local `-Z`. `LightDoc.Size` (`[2]float32`, `yaml:"size,omitempty"`) records width along local X and height along local Y in world units, multiplied at runtime by the absolute values of the object's world scale X and Y. Because `go.yaml.in/yaml/v3` does not omit fixed-length arrays under `omitempty`, `LightDoc.MarshalYAML` omits `size` when zero and writes non-zero sizes in flow style (`[w, h]`), keeping existing directional, point and spot scene files byte-identical on round-trip. `validateLight` requires finite positive `size` on `area`, refuses `size` on other kinds, refuses `innerCone`/`outerCone`/`projector` on `area`, and refuses `shadows: true` and `bake: static` on `area` with field-path errors stating they are not supported yet. `mergeLight`, `lightEqual`, `scene.v4.json`, and `mcp3d`'s `builtSignature` carry `Size`.

In `pkg/render3d`, `AreaLight` and `ClusterLightArea` (`ClusterLightKind = 2`) represent rectangular emitters, with `ClusterLightFromArea` and `NewAreaClusterLight` mirroring the point and spot APIs and deriving a cutoff range via `clusterRange` when `Range == 0`. `ClusterLightGPU` keeps its 80-byte size (`ClusterLightGPUSize = 80`, `ClusteredFallbackUniformSize = 1296`): point and spot lights encode byte-for-byte identically to before (leaving cone cosines in `spot_params.zw` untouched), while area lights set `dir_kind.w = 2.0`, pack the unit `Right` axis and `HalfWidth` into `spot_params`, and pack `math.Float32bits(HalfHeight)` into `mask_pad.y` (decoded in WGSL via `bitcast<f32>(light.mask_pad.y)`), deriving `Up = cross(Right, Direction)`.

Cluster binning (`ClusterGrid.AssignLights`) and fallback frustum culling (`clusterLightBounds`, `SelectFallbackLights`) bound an area light by a sphere of radius `Range + half-diagonal` around `Position`, matching the smooth distance window evaluated from the closest point on the rectangle so culling never clips lit fragments.

Shading in `cluster_light_radiance` (and its CPU mirror `areaLightRadiance` used by `ShadeClusteredPoint`) splits diffuse and specular terms with no lookup tables, running identically across storage-buffer clustered mode, 16-light uniform fallback (`nsgotest.NoGPUCompute`), and the software GPU:
- **Intensity convention**: `Intensity` is the same total luminous quantity as a `PointLight`'s, spread uniformly over the rectangle (`radiance = Intensity / (4 * halfW * halfH)`), so a small area light far away along its normal matches a point light of the same intensity times the emitter's cosine.
- **Diffuse**: clips the 4-corner quad against the surface horizon plane `(X - P) · N >= 0` into 0, 3, 4, or 5 vertices without dynamic local array indexing, integrates the exact vector irradiance via `cross(a, b - a) / (|a||b|)` and `atan2(sin, cos)` (avoiding `acos` precision loss for small lights), and evaluates Schlick Fresnel along the average incoming flux direction.
- **Specular**: intersects the reflection ray with the light plane (clamping the denominator smoothly across grazing/away angles), clamps to the rectangle for Karis' representative point, and applies anisotropic roughness energy normalization `(a / (a + halfW / (sqrt(pi) * d))) * (a / (a + halfH / (sqrt(pi) * d)))` multiplied by the emitter cosine `d_plane / d_rep` so close-range radiance stays bounded and small lights converge to punctual GGX.

In `pkg/scenemodel`, `Built.SceneLights()` routes `LightArea` into the clustered `[]render3d.ClusterLight` slice (never `LightRig` or `ShadowLights`). `assetcheck` counts area lights toward the local light cap, and `pkg/editor` supports creating, inspecting, and drawing the world-scaled rectangle wireframe gizmo and direction/range handles for area lights.

## Alternatives considered

- **Growing `ClusterLightGPU` by an extra `vec4<f32>` (from 80 to 96 bytes)**: simpler unpacking without `bitcast<f32>`, at the cost of expanding `ClusteredFallbackUniformSize` by 256 bytes and changing the buffer stride for every point and spot light even when no area light is present. Reusing `spot_params` and `mask_pad.y` keeps the 80-byte record and zero overhead for punctual lights.
- **LTC (Linearly Transformed Cosines) with 2D lookup textures**: higher accuracy at grazing specular angles, but requires uploading and binding two extra LUT textures in every clustered and fallback bind group layout (including custom shaders and terrain). Diffuse exact polygon form factor + Karis representative point requires no new bindings and can be upgraded to LTC later without changing the scene format or `ClusterLight` API.
- **Using `acos(dot(ua, ub))` directly for polygon edge angles**: shorter formula, but in float32 `1 - dot(ua, ub)` loses almost all precision for small lights (`0.01 × 0.01` at distance 5 has `cos ≈ 1 - 2e-6`), failing energy parity. Computing `cross(a, b - a) / (|a||b|)` with `atan2` and a small-angle Taylor branch preserves full float32 accuracy.
- **Typing `LightDoc.Size` as `*[2]float32` instead of `[2]float32`**: avoids writing `MarshalYAML`, but diverges from the issue's specified Go struct signature (`Size [2]float32`) and complicates equality and cloning. `MarshalYAML` keeps the value type and omits zero sizes cleanly.

## Consequences

Scene files, `scenemodel.Renderer`, `game check`, and the editor support unshadowed rectangular area lights end-to-end on both clustered and `NoGPUCompute` fallback profiles. Disk/ellipse emitters, area shadows, and lightmap baking for area lights remain out of scope and are explicitly refused at parse/validate time so they are never silently ignored.

Verified by `pkg/sceneformat/scene3d_test.go` (table tests and round-trip), `pkg/render3d/arealight_internal_test.go` (byte layout regression), `pkg/render3d/arealight_test.go` (validation, 1% energy parity, backface zero, CPU/WGSL parity over clipped angles and roughnesses, glossy `2 × 0.5` specular elongation golden `area_light_specular_shape.png`, and `range + half-diagonal` cluster binning), `pkg/scenemodel/area_light_test.go` (world-scaled `SceneLights` and repro goldens on full and `NoGPUCompute`), `pkg/tooling/assetcheck/lights_test.go`, and `pkg/editor/lighting3d_gpu_internal_test.go`.
