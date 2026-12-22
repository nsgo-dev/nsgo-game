# Agent Note: Panoramic cameras in RenderCamera

Status: implemented

## Problem

`RenderCamera` made every primary ray through the inverse view-projection matrix, which cannot express a view of 180 degrees or more. HDRI captures of a scene, VR and dome output, and matches of real fisheye lenses had to use the rasterizer (#4625).

## Decision

- **`CameraRenderOptions.Panorama` replaces the projection, not the camera** (`camera_panorama.go`). `scene3d.Projection` describes a matrix that the rasterizer, culling and picking all use, and no panorama has one. The camera still gives the eye, the orientation, the near distance, and `Region` and `Jitter`, so a crop shows exactly its part of the full panorama.
- **The mappings are Cycles'**, with longitude 0 in the view direction and growing to the right. Three details differ. The equidistant fisheye and the mirror ball fit a round circle into an image that is not square. The polynomial gives the angle itself, not its negative. The cylinder has no radius, since only the ratio of height to radius matters.
- **An upright camera looking along +X writes the layout `render3d.CubemapFromHDREquirectangular` reads**, which a test pins with a round trip through a cube of six colors.
- **Pixels outside a circle are transparent**, so `CameraImage` gains `Alpha`, nil for images that fill the frame, with `Pix` premultiplied by it. A sample outside counts as black and uncovered, and adaptive sampling waits for the coverage as well as the color, or the rim over a black scene would stop at the minimum.
- **The lens faces each ray and focuses on a sphere**, as in Cycles, so a fisheye blurs evenly out to its rim. Its axes follow the image's right and up, which keeps the bokeh of [polygonal apertures](2026-12-22-lightbake-polygonal-bokeh-4626.md) upright. The blur is calibrated by the angle a pixel spans on a fisheye's axis or a cylinder's horizon; over small angles the image equals the perspective one, which a test checks for all these kinds. The equirectangular and mirror-ball kinds model no lens, so `DepthOfField` is an error with them.
- **Labels and sprites that face the view plane turn toward the eye instead.** A panorama has no single view plane, and beside the camera such a quad would be seen edge-on.
- **Orthographic cameras and custom matrices are errors.** The first has no eye point to look around from, and the second usually carries a clip plane the panorama would drop.
- **A field the kind does not use is an error**, so a field of view on an equirectangular image is not silently dropped.

## Alternatives considered

- **Rendering six perspective faces and resampling them**: needs no new rays, but it filters twice, leaves seams in the noise and cannot blur with one lens.
- **Leaving the outside of the circle black without alpha**: keeps `CameraImage` as it was. Rejected because a black scene and no scene would look the same, and #4625 asks for transparency.
- **Rejecting a pixel position in the circle's corner and drawing another**: gives full coverage at the rim, but a varying count of numbers breaks the Sobol pixel set, and the rim would alias.

## Consequences

- Every mode shares the change, since the host makes the primary rays for the CPU and all GPU modes. Caustic photons and subsurface walks do not depend on the camera.
- The scene format and `game render` have no panorama yet, so callers set the option in code, as Kiln would.
- Cycles' equiangular cubemap face is not included; #4625 does not propose it.
- `camera_panorama_test.go` and `camera_panorama_scene_test.go` cover the cube, seam, circle and straight-line checks, each formula, regions, the lens, determinism, defaults, validation, sprites and GPU parity.
