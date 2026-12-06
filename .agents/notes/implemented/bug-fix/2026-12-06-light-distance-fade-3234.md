# Agent Note: Apply scene light distance fades

Status: implemented

## Problem

Scene light `fade` settings were validated and serialized but ignored by scenemodel. Point and spot lights therefore stayed fully bright at every camera distance, and their local shadows never faded or released their shadow slot.

## Decision

`scenemodel` evaluates a shared `LightFade` helper for point and spot lights using the frame camera position (`cam.Pos` in `PrepareScene`, active 3D camera in `LightRig`, `SceneLights`, and `ShadowLights`). It uses a smoothstep falloff from `begin` over `length`, treats zero length as a hard cutoff, lets `shadow` override the shadow start while clamping shadow contribution to the light contribution, and sanitizes negative or non-finite inputs cleanly. Point and spot light rigs and clustered lights skip fully faded lights, and only lights whose shadow factor is positive claim shadow slot 0 so a light whose shadow has faded out hands the shadow slot to the next visible caster while remaining lit in clustered lights. Local shadow uniforms (`SpotShadowUniform`, `PointShadowUniform`) carry a `Strength` value applied in both WGSL sampling paths (hard and PCF3x3) and CPU reference evaluators (`EvaluateSpotShadow`, `EvaluatePointShadow`). Directional lights reject non-zero fade settings during scene validation.

## Alternatives considered

Keeping fade as metadata would preserve the existing renderer output, but leaves an accepted scene field with no effect. Implementing separate fade calculations in each render path would risk divergent behavior, so all paths call the shared helper.

## Consequences

Scenes can reduce local-light work and avoid distant shadow slots through authored fade settings, and spot and point lights now honor `shadow.opacity`. Spot shadow uniform layout grows from 80 to 96 bytes to carry strength (point shadow uniform reuses `near_pad.w` at 48 bytes), so custom shaders using these blocks must consume the added field through the published WGSL helpers.

## Verification

`go tool nsgo test ./pkg/render3d ./pkg/scenemodel ./pkg/sceneformat ./internal/repocheck`, `go tool nsgo check ./...`, `go run ./tools/gameschema -check`, `go run ./tools/changelog check`, and `bun run verify-notes` pass, including table tests for `LightFade` boundaries, `LightRig`/`LightRigNear`/`SceneLights`/`ShadowLights` slot handoff, directional fade parse rejection, local shadow uniform/CPU strength tests, and full + `nsgotest.NoGPUCompute` software GPU renders of the repro scene.
