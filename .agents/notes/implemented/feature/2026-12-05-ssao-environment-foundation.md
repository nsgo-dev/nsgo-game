# Agent Note: SSAO environment foundation

Status: implemented

## Problem

Scene files accepted `environment.ssao`, but the scene model discarded the settings and accepted sample counts and intensities that `render3d.SSAOConfig.Validate` refuses, so a file could load and then fail only once a renderer tried to use it.

## Decision

`scenemodel.Environment` resolves SSAO from `DefaultSSAOConfig`, applying authored radius, intensity and sample count when they are non-zero. The presence of the `ssao` block is the switch: `HasSSAO` is true whenever the block is set, and a zero field keeps the default. `ForQuality` disables the feature when the preset disables effects, and does not follow the preset's SSR override, so a preset can drop reflections and keep SSAO. Scene validation accepts sample count zero or 4–16 and limits intensity to 4, matching `SSAOConfig.Validate`, so files fail at their field path before rendering; the `SSAODoc` comments, its `schema:` tags and the published `scene.v4.json` carry the same bounds.

## Alternatives considered

Treating `intensity: 0` as "SSAO off" was rejected: the field is a non-pointer `float32` with `omitempty`, so an authored 0 cannot be told apart from an omitted field, and a gate on `Intensity > 0` after defaulting was dead code that never fired. Making the field a pointer or adding an `enabled` flag would change the on-disk format for no gain, because omitting the block already turns SSAO off.

Applying SSAO directly to the final tone-mapped image was rejected because it would darken direct light and lose HDR precision. Leaving validation permissive was rejected because the post-process API would fail later with a less useful runtime error.

## Consequences

Environment consumers can make a single quality-aware decision from `HasSSAO` and a validated `render3d.SSAOConfig`. Scene files with `samples` of 1–3 or above 16, or `intensity` above 4, which loaded before, are now refused under the same format version; such values were never usable by the SSAO pass. The renderer depth prepass and ambient-only shader integration remain a follow-up.
