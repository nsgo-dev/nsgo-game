# Agent Note: Interpolate custom atmosphere keyframes across midnight

Status: implemented

## Problem

`SampleAtmosphereKeyframes` selected the first keyframe as the fallback start whenever a wrapped hour fell after the final keyframe or before the first keyframe. Custom keyframe sets without entries at both 0 and 24 therefore extrapolated across the wrong interval around midnight.

## Decision

The sampler treats the final-to-first pair as a cyclic segment. Hours before the first keyframe are evaluated after adding 24 hours, and the first keyframe's hour is shifted by 24 for the wrap segment. Existing in-range interpolation remains unchanged.

## Alternatives considered

- Require callers to duplicate keyframes at 0 and 24. This would preserve the old implementation but makes valid custom schedules depend on redundant authored data.
- Sort and duplicate keyframes inside the sampler. Sorting would change the documented input contract and add hidden mutation or allocation, so the fix only resolves the cyclic segment while retaining caller ordering.

## Consequences

Custom 24-hour schedules now interpolate continuously through midnight. Keyframe slices still need to be ordered by hour as documented, and schedules that include explicit 24-hour endpoints retain their existing behavior.
