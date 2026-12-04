# Agent Note: SSAO environment foundation

Status: implemented

## Problem

Scene files accepted `environment.ssao`, but the scene model discarded the settings and accepted sample counts that the SSAO pass could not validate.

## Decision

`scenemodel.Environment` resolves SSAO from `DefaultSSAOConfig`, applying authored radius, intensity, and sample count. `ForQuality` disables the feature when the preset disables effects. Scene validation accepts sample count zero or 4–16 and limits intensity to 4 so files fail at their field path before rendering.

## Alternatives considered

Applying SSAO directly to the final tone-mapped image was rejected because it would darken direct light and lose HDR precision. Leaving validation permissive was rejected because the post-process API would fail later with a less useful runtime error.

## Consequences

Environment consumers can make a single quality-aware decision from `HasSSAO` and a validated `render3d.SSAOConfig`. The renderer depth prepass and ambient-only shader integration remain a follow-up.
