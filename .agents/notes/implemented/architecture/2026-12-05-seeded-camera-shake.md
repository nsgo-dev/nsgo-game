# Agent Note: Seeded camera shake clips

Status: implemented

## Problem

Timeline camera clips could not layer deterministic impact or handheld shake over an existing 3D shot. Stateful director impulses depend on update history and cannot reproduce independently seeked frames.

## Decision

Add a 3D camera `shake` action with amplitudes, frequency, decay, strength, and seed. Evaluate it in a pass after pose clips using a pure camera impulse sampler and clip-local time, so overlapping tracks add and seek order does not matter.

## Consequences

Shake offsets are world-space position and local Euler rotation offsets. Invalid fields and non-finite values are rejected during timeline validation. Existing camera pose actions remain unchanged.

## Alternatives considered

Director-only impulses were rejected because they are stateful and inaccessible to text-authored timelines. Screen-space post effects were rejected because they do not move a 3D camera or produce parallax.
