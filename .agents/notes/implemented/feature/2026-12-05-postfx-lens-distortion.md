# Agent Note: Radial lens distortion postfx effect

Status: implemented

## Problem

`pkg/postfx` had CRT curvature and vignette passes but no general radial lens model. Consumers that render deterministic frames could not apply barrel or pincushion distortion through the existing effect-chain and CPU reference APIs.

## Decision

Add `postfx.LensDistortionEffect`, implemented as a Brown–Conrady radial pass with `K1`, `K2`, and `Scale` uniforms. The shader and `Reference` normalize radius by the frame half-diagonal, sample around the frame center, preserve premultiplied pixels, and return transparent samples outside the input. A non-positive or non-finite `Scale` uses the documented default of 1. The effect is a standalone built-in pass and can be chained with existing effects.

## Alternatives considered

- Reusing `CRT()` curvature would avoid another shader, but its orthogonal tube mapping pins edge midpoints and includes bezel behavior, so it cannot represent radial Brown–Conrady coefficients.
- Adding scene-format wiring in the same change would expose the pass to more consumers, but it would couple a reusable postfx primitive to a larger environment schema and renderer contract. Scene selection remains a follow-up slice of #3243.

## Consequences

The effect works in GPU chains and deterministic CPU `Chain.Reference` rendering, with identity behavior when coefficients are zero. It adds one source file and tests to `pkg/postfx`, plus bilingual API documentation. Scene files and chromatic or grain effects still need separate work.

## Verification

- `env -u GOROOT go tool nsgo test ./pkg/postfx/... -- -run 'TestLensDistortion|TestTheEffectsCompileAloneAndChained' -count=1`
- `gofmt` applied to the new Go files.
