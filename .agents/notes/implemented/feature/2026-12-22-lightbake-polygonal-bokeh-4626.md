# Agent Note: Polygonal and anamorphic bokeh in RenderCamera

Status: implemented

## Problem

`RenderCamera` sampled its thin lens as a disk, so every out-of-focus highlight was a perfect circle. Real lenses have blades, and anamorphic ones squeeze the opening; Cycles models both with an aperture's blades, rotation and ratio (#4626).

## Decision

- **`CameraRenderOptions.Aperture` holds the shape** (`camera_aperture.go`), beside `DepthOfField` rather than in it. `render3d.DepthOfFieldConfig` also drives the rasterizer's post pass, whose fixed disk gather cannot follow a polygon, and fields it ignored would mislead.
- **The polygon has the area of the disk it replaces.** Cycles inscribes the polygon in the disk instead, so its blur shrinks as blades are removed. Equal area keeps the brightness of a highlight and the blur calibrated by [LensBlur and MaxBlurRadius](2026-12-17-camera-physical-dof-4042.md), and is what #4626 asks for.
- **`Ratio` divides the width after the rotation**, as Cycles does, so the authored blur radius stays the bokeh's height. The opening's area falls by the same factor.
- **The first number picks the distance from the center and the second the place on the rim**, for the polygon as for the disk. Both shapes take the same two numbers of the lens set, and deriving the side and the point on it from the second number alone keeps the radius at full precision for any number of blades.
- **An aperture without `DepthOfField` is an error**, since nothing would show it. A rotation without blades is accepted because a turned circle is the same circle.
- **Every other option combines with it.** Lens rays are made on the host in the path code that the CPU and all GPU modes share, and caustic photons and subsurface walks start after the lens.

## Alternatives considered

- **Fields on `DepthOfFieldConfig`**: one struct for all depth of field. Rejected because the post pass, its stack and the scene's `dof` would accept values they do not draw.
- **Rejection sampling from the bounding circle**: simple, but it draws a varying count of numbers, which breaks the Sobol lens set.
- **Cycles' inscribed polygon**: matches its size exactly. Rejected because a hexagon would then cover 17% less than the round bokeh of the same aperture.

## Consequences

- A scene moved from Cycles gets a slightly larger polygon: 10% wider for six blades and 25% for four at the same blur radius.
- The scene format's `dof` has no blades yet, so callers set `Aperture` in code.
- `camera_aperture_test.go` renders highlights and checks their area, outline, orientation on both sides of the focal plane, and ratio, the evenness of the samples over the polygon, byte identity of explicit defaults, determinism, validation and GPU parity.
