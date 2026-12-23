# Agent Note: Full-Precision Linear Light Colors in Scene Files

Status: implemented

## Problem

`sceneformat.LightDoc.Color`, `LightDoc.GroundColor`, and `HemisphereDoc.{SkyColor,GroundColor}` were parsed through `core.ParseColor`, which packs every channel into 8-bit sRGB (`uint8`). Tools converting scenes from Blender, glTF `KHR_lights_punctual`, or USD carry light colors as linear floats; round-tripping through a scene file quantized every channel to 8-bit sRGB, losing precision especially for dark or saturated tints (#4842).

## Decision

Keep existing CSS string fields (`color`, `groundColor`, `skyColor`) unchanged for hand-authored scenes, and add two lossless `float32` linear RGB paths:

1. **Explicit linear tuple fields**:
   - `LightDoc.ColorLinear` (`colorLinear: [r, g, b]`, mutually exclusive with `color`) and `LightDoc.GroundColorLinear` (`groundColorLinear: [r, g, b]`, hemisphere lights only, mutually exclusive with `groundColor`).
   - `HemisphereDoc.SkyColorLinear` (`skyColorLinear: [r, g, b]`, mutually exclusive with `skyColor`) and `HemisphereDoc.GroundColorLinear` (`groundColorLinear: [r, g, b]`, mutually exclusive with `groundColor`).
   - Typed as `*[3]float32` with `yaml:"...,omitempty,flow"`: `yaml.v3` rejects sequences whose length is not 3, `omitempty` omits nil tuples so existing scenes round-trip byte-identically, and validation rejects negative, NaN, or Inf channels with located `*FieldError` paths.
2. **Direct CSS `color(srgb-linear r g b [/ alpha])` parsing**:
   - `internal/csscolor.ParseLinearRGB` parses CSS Color 4 `color(srgb-linear ...)` directly into finite, non-negative `[3]float32` linear channels without passing through 8-bit `core.Color`, while falling back to `csscolor.Parse` + IEC sRGB-to-linear decoding for all other CSS colors.

All light-color consumers (`scenemodel.lightLinearColor`, `lightGroundLinearColor`, `hemisphereSkyLinearColor`, `hemisphereGroundLinearColor`, `lightbake.lightLinearColor`, and `scenemodel.ExportGLB` via `lightLinearColor`) read the linear tuple when set and otherwise parse through `csscolor.ParseLinearRGB`. `Clone`, three-way `Merge`, `lightEqual`, `hemisphereEqual`, `LightmapSceneHash` (only hashed when non-nil so existing hashes stay stable), and `docs/public/schemas/scene.v4.json` all carry the new fields.

## Alternatives considered

- **Only parsing CSS `color(srgb-linear ...)` without tuple fields**: keeps struct schemas smaller, but forces DCC exporters and YAML authors to format and parse string syntax instead of native YAML float tuples (`[r, g, b]`) matching `rayleighScattering` and `ozoneAbsorption`.
- **Only adding `colorLinear` without `color(srgb-linear ...)`**: leaves CSS Color 4 linear strings failing or quantized in `color:`. Supporting both in `csscolor.ParseLinearRGB` is small and avoids surprising authors who write `color(srgb-linear ...)`.
- **Changing `core.ParseColor` upstream in NSGo**: affects UI widget colors (`core.Color` is a packed `uint32` by design) and still could not represent unbounded HDR linear floats without changing `core.Color`'s representation.

## Consequences

- **Benefits**: DCC imports, real-time `scenemodel` rigs, `lightbake`, and `ExportGLB` (`KHR_lights_punctual`) preserve exact `float32` linear light colors, while existing `#rrggbb` scenes load, hash, and render identically.
- **Costs**: `LightDoc` and `HemisphereDoc` each gain two pointer fields that must remain mutually exclusive with their CSS string counterparts and stay wired through `Clone`, `Merge`, `MarshalYAML`, `LightmapSceneHash`, and JSON schemas.
