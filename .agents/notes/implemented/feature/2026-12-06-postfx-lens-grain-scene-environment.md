# Agent Note: Postfx lens distortion, chromatic aberration, seeded film grain, and scene environment wiring

Status: implemented

## Problem

`pkg/postfx` lacked whole-frame radial lens distortion, chromatic aberration, and deterministic film grain, and `version: 4` scene files (`sceneformat.EnvironmentDoc`) had no way to author camera-look finishing passes (including the existing `VignetteEffect`). Headless scene renderers need deterministic grain whose GPU Kage shader and CPU `Reference` agree bit-for-bit, while interactive games need the same passes fused into a single `postfx.Chain` without breaking premultiplied alpha or multiplying multi-tap passes unexpectedly.

## Decision

### Built-in `pkg/postfx` effects

Two new built-in effects join the existing `LensDistortionEffect()` in `pkg/postfx`, each registered in `pkg/postfx/internal/postfxgen` (pre-parsed into `effects_gen.go`), wired into the fused WGSL builder in `pkg/postfx/wgsl.go` (`Over` / `OverScreen`), and paired with a matching CPU `Reference`:

- `LensDistortionEffect()` (`pkg/postfx/lens_distortion.go`, added earlier in #3243): radial Brown-Conrady model `r' = r*(1 + K1*r^2 + K2*r^4) / Scale` with `r` normalized to the half-diagonal around frame center (`K1`/`K2` clamped to `[-16, 16]` with NaN as `0`; `Scale` above `1` zooms in and below `1` zooms out, clamped to `[1/16, 16]` with `<= 0` or NaN as `1`). Out-of-frame samples read transparent via `Input`. Single `Input` tap per pixel.
- `ChromaticAberrationEffect()` (`pkg/postfx/chromatic_aberration.go`): radial per-channel sampling at `pos + d*shift` (red), `pos` (green), and `pos - d*shift` (blue) where `shift = clamp(Amount*r^2, -1e6, 1e6)` and `Center` is a normalized `[0, 1]` `vec2` defaulting to `(0.5, 0.5)` when `(0, 0)` or non-finite. Preserves each pixel's alpha and clamps RGB to `[0, alpha]` so translucent pixels remain strictly premultiplied. Three `Input` taps per pixel, documented as multiplying upstream taps in fused chains just like `Bloom`.
- `FilmGrainEffect()` (`pkg/postfx/film_grain.go`): zero-mean luminance noise added to unpremultiplied RGB and re-premultiplied while keeping alpha. Uniforms are `Strength` (clamped `[0, 1]`), `Size` (grain cell size in frame pixels, default `1`, floor `0.001`), `Seed`, and `Frame`. The hash splits `Seed` and `Frame` into two 12-bit limbs (`mod(..., 4096.0)` and `floor(.../4096.0)`), guards cell coordinates against exceeding `2^24`, and mixes cell coordinates and limbs through a bijective 6+6-bit Feistel/affine permutation (`grainMix`) on `{0..4095}` whose intermediate values stay strictly below `2^24` and whose divisions/mods use exact powers of two (`64`, `2048`, `4096`). In WGSL (`pkg/postfx/wgsl.go`), a `floorMod(x, m)` helper replaces WGSL's truncating `%` operator so negative coordinates and seeds match GLSL/Kage `mod` and CPU `Reference`. Mapping `(h + 0.5)/2048.0 - 1.0` has exact zero mean over `{0..4095}`.

### Scene format and `scenemodel` wiring

- `sceneformat.EnvironmentDoc.Lens` (`LensDoc` with `Distortion *LensDistortionDoc`, `ChromaticAberration float32`, `Vignette *LensVignetteDoc`, `Grain *FilmGrainDoc`) adds text-authored camera-look settings to `version: 4` scenes with `schema` tags, `Effective*` defaults, deep `Clone`, 3-way `Merge`, and `FieldError` path validation (`scale` in `[1/16, 16]`, `size > 0`, `strength` in `[0, 1]`, `radius >= 0`, `softness >= 0`, `seed` in `[0, 2^24 - 1]`, finite floats, valid CSS vignette color). The `scale` and `seed` bounds are the range the effects draw distinctly: `LensDistortionEffect` clamps `Scale` to `[1/16, 16]`, and `FilmGrainEffect` receives `Seed` as a float32 uniform and resets `|Seed| >= 2^24` to `0`, so a larger value would load and silently render as the clamped zoom or as seed `0`'s grain. `sceneformat.MinLensDistortionScale`, `MaxLensDistortionScale` and `MaxFilmGrainSeed` name the bounds and the schema tags repeat them.. Pointer fields for `Scale`, `Size`, `Radius`, and `Softness` distinguish omitted defaults from explicit `0` so `scale: 0` and `size: 0` are rejected while explicit hard-edge `vignette.softness: 0` is preserved.
- `scenemodel.Build` resolves `doc.Lens` into `Environment.Lens` and `Environment.HasLens`. `(Environment).LensChain(frame int) (*postfx.Chain, []core.Uniforms)` returns `(nil, nil)` when absent or all passes are inactive, and otherwise returns a cached `*postfx.Chain` (keyed by the 4-bit enabled-pass mask so `*core.ShaderProgram` identity stays stable across frames) and fresh uniforms in the fixed order: distortion, chromatic aberration, vignette, grain, with `frame` reduced modulo `2^24` feeding grain's `Frame`. `FilmGrainEffect` resets a `Frame` whose magnitude reaches `2^24` to `0`, so passing the raw index would freeze the grain into frame 0's pattern after about 77 hours at 60 fps. Frames are a running counter, not an authored identity, so wrapping them is harmless, unlike seeds (see below). As with `Environment.Antialiasing`, callers own the render target and apply the chain via `postfx.View` (GPU) or `Chain.Reference` (headless).

## Alternatives considered

### `fract(sin(...))` hash or non-power-of-two prime modulus for film grain

A classic `fract(sin(dot(...)) * 43758.5453)` hash is short, and a prime modulus like `4093` avoids powers of two. Both fail GPU/CPU bit-exactness: `sin` precision varies across GPU drivers and CPU `math.Sin`, and HLSL lowers `mod(x, y)` to `x - y * floor(x / y)`, where dividing by a non-power-of-two in float32 can round an exact multiple down by 1 ULP and mis-evaluate `floor`. Using exact powers of two (`64`, `2048`, `4096`) and integers strictly below `2^24` makes every operation exact in IEEE 754 float32 and float64 across every backend.

### Applying `LensChain` automatically inside `scenemodel.RenderImage`

Wiring `LensChain` into `RenderImage` would let single-frame offline renders pick up `environment.lens` without an extra call, but `RenderImage` has no `frame` parameter for moving grain sequences and other caller-owned post effects (`Environment.Antialiasing`) intentionally stay explicit on `Environment`. Keeping `LensChain(frame)` explicit matches `Environment.Antialiasing` and gives sequence renderers deterministic per-frame control.

### Wrapping or hashing out-of-range seeds instead of refusing them

`LensChain` could reduce a large seed modulo `2^24` (or hash it) before handing it to the effect, so every integer stays accepted. That makes two different authored seeds draw the same grain without any signal, which is the defect the bound exists to remove, and it adds a second seed mapping that the `postfx` docs do not describe. Refusing the value in validation keeps the authored seed equal to the uniform and reports the problem in `game check` with a field path.

### Non-pointer `float32` fields for `distortion.scale` and `grain.size`

Plain `float32` fields would simplify struct initialization, but YAML decoding could not distinguish an omitted `scale` (valid, defaults to `1`) from an explicit `scale: 0` (invalid under `scale > 0`). Using `*float32` matches `EnvironmentDoc.Exposure` and `LightDoc.OuterCone` and makes the JSON Schema bounds agree with Go validation.

## Consequences

- **Benefit:** Games and headless scene renderers gain radial lens distortion, chromatic aberration, vignette, and deterministic seeded film grain both programmatically in `pkg/postfx` and declaratively from `.scene.yaml` files.
- **Benefit:** Caching the 15 possible lens chains by bitmask avoids shader recompilation across frames and preserves GPU pipeline cache hits in `postfx.View`.
- **Cost:** `ChromaticAberrationEffect` runs 3 upstream taps per pixel in fused chains, so putting it after `Bloom` would multiply bloom's 17 taps by 3; ordering distortion before chromatic aberration and keeping vignette/grain single-tap after it keeps `LensChain` at 3 distortion taps per pixel.
- **Cost:** Headless `nsgotest` does not currently rasterize 2D Kage `core.Shader` views (`nsgo/internal/driver/gpu_software.go` evaluates 3D WGSL pipelines only), so headless tests verify Kage compilation, backend translation (`nsgotest.TranslateShader`), mounted shader lanes/nodes, and CPU `Reference` parity, while pixel-level `postfx.View` GPU parity runs when `nsgotest.Target()` is set.
