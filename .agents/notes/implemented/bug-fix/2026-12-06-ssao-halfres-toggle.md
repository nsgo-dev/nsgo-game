# Agent Note: Keep SSAO half-resolution targets synchronized

Status: implemented

## Problem

`SSAOPass.SetConfig` accepts `SSAOConfig.HalfRes`, but changing it after construction left the existing full-size or half-size render targets in place. The pass then used blur and composite resources with dimensions that no longer matched the configuration. The raw pass also used the full viewport texel size when reconstructing neighbors, which did not match the AO target resolution.

## Decision

`SSAOPass.ComputeAO` compares the configured AO dimensions with the dimensions last allocated by `allocTargets`. When they differ, it recreates both AO targets and clears dependent bind groups before encoding the frame. The raw SSAO uniform uses the active AO dimensions for its screen texel size. `Resize` uses the same dimensions when deciding whether target recreation is needed. `SetConfig` remains deferred until the next apply, matching Bloom's configuration behavior.

## Alternatives considered

- Reallocate targets directly inside `SetConfig`. This cannot be done safely because `SetConfig` has no device argument and callers may update configuration outside a recording frame.
- Keep targets at full resolution and only change uniforms. This avoids allocation but does not provide the requested half-resolution memory and fill-rate reduction.

## Consequences

Half-resolution SSAO can be toggled between frames without stale target sizes or mismatched blur sampling. The first frame after a toggle recreates two internal targets and dependent bind groups. AO neighbor reconstruction follows the actual AO target resolution, while depth and composite textures continue to use normalized coordinates.

The regression test applies SSAO at full resolution, half resolution, and full resolution again, checking the exposed AO texture dimensions after each frame.
