# Agent Note: ambient occlusion takes one channel

Status: implemented

## Problem

`SSAOPass` and `GTAOPass` stored one value for each pixel in all color channels of two `RGBA8Unorm` targets. At 3024 by 1898 pixels that was 46 MB, and all readers take the red channel alone.

## Decision

Both targets of both passes are `R8Unorm` (`aoFormat`). Every backend can draw to it and filter it. The shaders still return a `vec4`, of which the target keeps the first channel.

## Alternatives considered

### Drop the raw target after the blur

The raw target is written and read in every frame, so it would have to be made anew each time.

## Consequences

- A custom shader that sampled `AOTexture` and read green or blue now gets 0 there.
