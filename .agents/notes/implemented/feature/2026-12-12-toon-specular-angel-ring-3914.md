# Agent Note: Toon specular and the strand highlight (angel ring)

Status: implemented

## Problem

`scenemodel`'s toon fragment stage drew banded diffuse light, unbanded SH irradiance, the Fresnel rim and emissive, but no specular. Anime character pipelines rely on a view-dependent hair highlight (the angel ring) and a small cel specular on eyes, metal and lacquer, so tools baked the hair highlight into the albedo, where it never moves with the camera or the head and reads as painted in a turntable (#3914; Kiln paints it into the hair texture).

## Decision

`ToonShading` gains `Specular` (linear RGB, zero draws none, so existing toon materials draw as before), `SpecularSize` (0 to 1, 0 meaning 0.5), `SpecularSmoothness` (0 to 0.5) and `SpecularStrands`, and the material file's `toon` block gains `specular` (CSS color), `specularSize`, `specularSmoothness` and `specularStrands`.

For every directional, point, spot, clustered and area light, the toon shader adds `specular * light * s`, where `s` is the stepped highlight `toonSpecular` in `pkg/scenemodel/toon.go` computes on the CPU:

- `s` is 0 where N·L is not positive. Otherwise `x` is N·H, or with `SpecularStrands` the sine between H and the strand tangent (the part's local Y axis projected onto the surface, a Kajiya-Kay term), and `pow(x, 32)` is stepped at `1 - size` with `smoothstep(thr - smoothness, thr + smoothness)`, exactly as `render3d.EvaluateToon` steps its specular with `SpecularPower` 32 and `SpecularThreshold` `1 - size`. So the spot mode has `render3d`'s reference as a second oracle.
- The highlight is capped by the same thresholded shadow step as the bands (`toonShadowStep`), so cast shadows remove it with the same edge.
- The strand axis is the part's model matrix's Y column. The toon pipelines use `MeshVertexLayout`, which has no tangents, and generated or scanned hair has UVs unrelated to its strands; a fixed local axis needs neither, and on a head of hair whose local Y points up the band rings the crown and slides along the strands as the view or light moves.

### Draw uniform layout

The parameters reach the shader in normal_matrix's fourth column (`drawToonSpecularOffset`, bytes 112-127): the color in `xyz`, and in `w` a float holding an integer below 2^24 with the size as a 12-bit unorm, the smoothness times 2 as an 11-bit unorm and the strand bit. Every shader multiplies `pbr_draw.normal_matrix` by a direction with `w = 0` and keeps `.xyz`, so that column never reaches a result; `TestDrawNormalMatrixFourthColumnIsUnread` scans this package's and `render3d`'s sources to keep it that way. The column is written only for a toon part with a nonzero specular color. `pbr_params.xy` stay metallic and roughness for SSR, and `visibility.w` and `ext_params` already carry the band controls ([toon controls](2026-12-10-toon-controls-thresholded-shadows.md)).

## Alternatives considered

- Metallic (`pbr_params.x`), which no pass reads for a toon part: one float, not enough for a color, size, smoothness and mode.
- Bit-casting packed `u32` values into float slots: denormal and NaN bit patterns are not safe through every backend's float uniforms; an integer-valued float below 2^24 converts exactly.
- Growing `render3d.PBRDrawUniform` or adding a toon uniform binding: widens every draw buffer, or adds a binding to every toon pipeline, for four floats that fit in an unread column.
- A strand tangent from screen-space UV derivatives or vertex tangents: hair from generators and scans has arbitrary UV charts and the toon vertex layout carries no tangents; the local axis works on any mesh, at the cost of not following curled strands.
- A matcap texture for the hair highlight: needs a texture binding and authored art, and does not respond to the scene's lights.

## Consequences

- Toon materials without `specular` render byte-identically; the existing toon goldens are unchanged.
- The highlight does not tint with `shadowColor` and is not multiplied by the base color, so a white specular reads as a white highlight on any albedo.
- Strands are assumed straight along local Y; a part whose strands run another way must be modeled or rotated so they do.
- Testing: `TestToonSpecular` pins the reference (spot equal to `render3d.EvaluateToon`, the strand band, shadow and back-light cutoffs); `TestToonSpecularParams` pins the packing and that parts without specular keep the column; `TestToonSpecularGolden` and `TestToonSpecularStrandsGolden` compare renders from two cameras with the reference and check the highlight moves with the view and the strand mode draws a band; `TestToonSpecularSmoothnessSoftensTheEdge` checks the smoothness and that a black specular draws exactly as none.
