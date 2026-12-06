# Agent Note: material outlines honor alpha-mask textures

Status: implemented

## Problem

The material outline pass treated every outlined cutout surface as opaque because its fragment shader only read the outline color. Alpha-mask textures therefore received outlines across transparent holes.

## Decision

The outline pipeline binds the existing per-material base-color texture and sampler alongside the outline uniform. Its vertex stage applies the draw UV transform and passes UVs to the fragment stage. The fragment stage multiplies sampled alpha by the draw base alpha and applies the same alpha-cutoff discard used by the regular PBR pass. Materials without a texture continue to bind the renderer's white fallback texture.

## Verification

`TestOutlineShaderSamplesBaseAlphaCutout` pins texture sampling and alpha-cutoff discard in lit, linear and unlit outline shaders. Existing outline rendering tests pass with the expanded bind group layout.
