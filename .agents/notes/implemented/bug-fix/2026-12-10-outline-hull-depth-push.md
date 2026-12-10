# Agent Note: The outline hull moves away from the camera so folds do not draw dashes

Status: implemented

## Problem

The inverted-hull outline of [material outlines](../feature/2026-12-06-material-outline-inverted-hull-3218.md) drew rows of short dark dashes across smooth surfaces, such as the knees, boots and skirt of a sculpted character and the ring seams of a sculpted bell, with or without shadows. A sculpted or marching-cubes mesh carries small folds: on each, a few back faces sit just behind a front face. The hull draws those back faces and slides them sideways by the outline's width, in screen space along the projected normal or in world space along the normal, out from behind the front face onto a part of the surface that lies farther away, where they pass the depth test.

## Decision

`vs_outline` moves every hull vertex away from the camera along its view ray by `outline_depth_push` (2) outline widths before extruding it: for `space: screen`, the world size of that many pixels at the vertex's depth (`2 * w / (viewport height * proj[1][1])` per pixel, for perspective and orthographic cameras alike), for `space: world` that many world units. The move is along the view ray, so the hull covers the same pixels; only its depth changes. A fold's back faces are then hidden unless the surface they slide onto lies more than that distance behind them, which happens at a silhouette, where the background or another object is behind, and not on a smooth surface.

## Alternatives considered

- A constant depth bias in the pipeline: in clip depth it grows with distance and hides outlines near the far plane less than near the camera, and it could not follow the outline's width.
- Extruding only vertices whose normals face away from the camera: the hull would no longer be closed around silhouettes where normals turn, and folds facing away would still slide out.
- A screen-space edge pass on depth and normals: the clean answer for creases too, but a new pass with its own targets, and it would change every outline, not only remove the dashes.

## Consequences

- Outlines on smooth surfaces draw only along silhouettes; silhouettes against the background are unchanged, and `material_outline_repro`, `_screen` and `_world` goldens still pass.
- An outline against a surface less than two widths behind it, such as where a foot meets the floor or an arm lies against a body, is hidden; inner contours of small folds no longer draw either.
- Testing: `TestMaterialOutlineHasNoDashesInsideSmoothSurface` renders a rippled bell, built by `rippledBellGLB`, with screen and world outlines and checks no pixel more than 10 pixels inside its silhouette changes (1941 and 210 such pixels before).
