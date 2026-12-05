# Agent Note: Radial lens distortion postfx effect

Status: implemented

## Problem

`pkg/postfx` had CRT curvature and vignette passes but no general radial lens model. Consumers that render deterministic frames could not apply barrel or pincushion distortion through the existing effect-chain and CPU reference APIs.

## Decision

Add `postfx.LensDistortionEffect`, implemented as a Brown–Conrady radial pass with `K1`, `K2`, and `Scale` uniforms. The shader and `Reference` normalize radius by the frame half-diagonal, sample around the frame center, preserve premultiplied pixels, and return transparent samples outside the input. `Scale` divides the sampling factor, so above 1 zooms in and below 1 zooms out; a barrel distortion keeps its corners inside the frame at `Scale = 1 + K1 + K2`. The shader and `Reference` bound the uniforms with the same comparisons, which Kage can express without `isnan` or `isinf`, as `CRT` does: NaN `K1` and `K2` act as 0 and are clamped to -16 to 16, and `Scale` of 0 or less or NaN acts as 1 and is clamped to 1/16 to 16. Without these bounds a NaN or infinite `Scale` drew the identity frame on the CPU but a NaN or center-only sample on the GPU. The effect is a standalone built-in pass and can be chained with existing effects.

## Alternatives considered

- Reusing `CRT()` curvature would avoid another shader, but its orthogonal tube mapping pins edge midpoints and includes bezel behavior, so it cannot represent radial Brown–Conrady coefficients.
- Multiplying by `Scale` instead of dividing would make larger values zoom out, which reads backwards next to the zoom-in a barrel distortion needs. Dividing was kept, and tests pin the direction.
- Adding scene-format wiring in the same change would expose the pass to more consumers, but it would couple a reusable postfx primitive to a larger environment schema and renderer contract. Scene selection remains a follow-up slice of #3243.

## Consequences

The effect works in GPU chains and deterministic CPU `Chain.Reference` rendering, with identity behavior when coefficients are zero. It adds one source file and tests to `pkg/postfx`, plus bilingual API documentation. Scene files and chromatic or grain effects still need separate work.

## Verification

- A golden picture `lens-distortion.png` in `TestEachEffectDrawsItsReferencePicture`, exact-sample tests for `Scale` above and below 1, negative `K1` and `K2` alone, and tests for NaN, infinite and out-of-range uniforms.
- `env -u GOROOT go tool nsgo test ./pkg/postfx/... -- -run 'TestLensDistortion|TestTheEffectsCompileAloneAndChained' -count=1`
- `gofmt` applied to the new Go files.
