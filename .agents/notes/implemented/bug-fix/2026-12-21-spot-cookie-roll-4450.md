# Agent Note: Orient spot light projector cookies with an explicit Up vector

Status: implemented

## Problem

`spotCookieViewProjParams` (`pkg/render3d/cookie.go`) built the cookie projection frame solely from `Direction` by calling `math3d.LookAt(pos, pos+dir, up)` with hardcoded `up = (0, 1, 0)` and switching to `(0, 0, 1)` when `|dir.Y| > 0.99`. `render3d.SpotLight` and `render3d.ClusterLight` carried no roll or up orientation, and `pkg/scenemodel/environment.go` extracted only the light node's rotated local `-Z` forward axis (#4450).

As a result:

1. Rolling a spot light around its emission axis never rotated its projected cookie in either GPU shading or CPU `EvaluateSpotCookie`.
2. Sweeping a spot light past `|dir.Y| = 0.99` jumped the `LookAt` right axis `f x up` by 90° or 180° (for example, pitching from `rotX: -1.42` to `-pi/2` flipped right from `+X` to `-X`), causing visible pops on asymmetric gobo, window, and IES-derived cookies.

This extends the projector cookie design in [2026-12-06-spot-light-projector-cookies](../feature/2026-12-06-spot-light-projector-cookies.md).

## Decision

- **Add `Up math3d.Vec3` to `SpotLight` and `ClusterLight`** (`pkg/render3d/spotlight.go`, `pkg/render3d/clustered.go`):
  - `Up` is an optional world-space up axis orienting the projector cookie around `Direction` (right is `Direction x Up`, top follows `Up` projected perpendicular to `Direction`). `ClusterLightFromSpot` copies `l.Up`.
  - GPU uniform/storage layouts (`LightUniformSize = 1808`, `ClusterLightGPUSize = 160`) and WGSL shaders are unchanged because both paths already upload the precomputed `cookie_view_proj` matrix (`SpotCookieViewProj` / `clusterSpotCookieViewProj`).
  - Cone attenuation, unprojected lights, and `SpotShadowViewProj` / shadow maps ignore `Up` and remain unchanged.
- **Gram-Schmidt resolution with legacy fallback** (`pkg/render3d/cookie.go`):
  - `spotCookieUnitDir(dir)` normalizes finite non-degenerate `Direction` in `float64` (avoiding `float32` length-squared overflow on huge vectors) and falls back to `(0, -1, 0)` when `Direction` is zero or non-finite. `sampleCookieProjected` uses NaN-safe bounds checks (`!finite(clip.W) || !(clip.W > 1e-6)` and `!(u >= 0 && u <= 1 && v >= 0 && v <= 1)`) so non-finite `Position`, `Direction`, or `worldPos` always returns `(0, 0, 0)` rather than sampling texel `(0, 0)`.
  - `spotCookieUp(unitDir, upHint)` normalizes finite non-zero `upHint` and performs the Gram-Schmidt orthogonal projection in `float64` (avoiding `float32` length-squared overflow and intermediate `float32` jitter on nearly-collinear inputs), checks that both the perpendicular component and `unitDir.Cross(perp)` exceed `minLightDirLenSq` so `math3d.LookAt` never hits its internal fallback, and falls back to the legacy `(0, 1, 0)` / `(0, 0, 1)` (`|unitDir.Y| > 0.99`) rule when `Up` is zero, non-finite, or collinear with `Direction`.
  - `SpotLight.Validate` and `ClusterLight.Validate` do not reject zero or fallback `Up` values, matching optional-field behavior such as `AreaLight.ShadowConeAngle`.
- **Populate `Up` from the light node's local `+Y` axis in `scenemodel`** (`pkg/scenemodel/environment.go`):
  - `lightRigNear`, `appendSceneLightsFilteredNear`, and `shadowLights` set `Up` to `wt.Rot.Norm().RotateVec3(math3d.Vec3Up())` (falling back to `Vec3Up()` on degenerate rotation). Because `Direction` comes from local `-Z`, the projected cookie's right and up axes follow the light node's local `+X` and `+Y` continuously across all orientations, including straight down (`rotX: -pi/2`).

## Alternatives considered

- **Add a scalar `Roll float32` angle instead of `Up math3d.Vec3`**: a scalar roll still needs a reference zero-roll frame derived from `Direction` alone, which has a hairy-ball singularity somewhere on the sphere and reintroduces a jump when sweeping across the pole. A 3D `Up` vector directly carries the light node's rotated `+Y` axis with no singularity when pitching through vertical.
- **Store a `math3d.Quat` orientation on `SpotLight` / `ClusterLight`**: replacing or duplicating `Direction` with a quaternion would either break existing callers setting `Direction` or create two fields that can disagree about the cone axis. Keeping `Direction` authoritative and adding an optional `Up` preserves full backwards compatibility with zero-value `Up`.
- **Also orient `SpotShadowViewProj` with `Up`**: shadow maps sample depth over a circular spot cone and do not project a 2D image; changing `SpotShadowViewProj` would alter texel grid alignment on existing shadow tests and violates the requirement to leave shadow maps unchanged.

## Consequences

- **Benefits**: Rolling a spot light rotates its projected cookie by the exact same angle across `GPULightBuffer`, `ClusteredLightSystem` (clustered and fallback), `scenemodel.Renderer`, and CPU `EvaluateSpotCookie` / `ShadePoint` / `ShadeClusteredPoint`. Pitching continuously through vertical (`|dir.Y| = 0.99`) has zero discontinuity. Zero `Up` keeps exact backwards compatibility with prior `SpotCookieViewProj` output.
- **Costs**: `SpotLight` grows by 8 bytes (72 → 80 bytes) and `ClusterLight` by 8 bytes (96 → 104 bytes, absorbing the prior 4-byte alignment padding before `*GPUTexture`) on CPU; GPU buffer sizes and WGSL shaders are untouched. Callers constructing `SpotLight` or `ClusterLight` directly without `scenemodel` must set `Up` if they want roll control or continuous vertical sweeps.
