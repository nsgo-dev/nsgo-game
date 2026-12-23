# Agent Note: Curve primitives and a hair BSDF in lightbake.RenderCamera

Status: implemented

## Problem

`RenderCamera` traced fur as the rasterizer's camera-facing ribbons, shaded through each strand's root normal by the surface BSDF. That matches the rasterizer, but fur neither glows when lit from behind nor shows the paired highlights of hair, and a strand whose root faces away gets no direct light (#4617).

## Decision

- **`CameraRenderOptions.Hair` switches a whole render**; nil keeps the ribbons. The default is parity with the rasterizer, which hair mode gives up, and a nil option leaves every existing path and its random numbers alone, so output stays byte-identical. The options live on the render, not in scene files: the rasterizer has nothing to do with them, and the color comes from the fur's own `rootColor` and `tipColor` unless pigments replace it.
- **Curves have a hierarchy of their own beside the triangles'** (`curves.go`), queried by `Intersect`, `intersectShadow` and `Occluded` after or before the triangles. The triangle traversal and its GPU copies stay as they are, and only code that reads a hit's triangle has to know that a curve hit has none. `buildBVH` builds both trees.
- **A strand is a chain of round cones**: the Catmull-Rom curve through its points is cut adaptively into straight pieces, each the convex hull of two spheres, so joints have no gaps and the intersection is closed-form. Shading interpolates the curve's tangent, so the cuts do not show in highlights. Intersections are in double precision, since a strand is thousands of times thinner than its distance to the camera.
- **A fiber is hit only from outside, and a ray leaving it ignores its own strand until it is out.** The BSDF already stands for the whole passage through the fiber. `Ray` carries the strand and the distance, so shadow rays, sampled rays and the emitters they meet all follow the same rule, which multiple importance sampling needs.
- **The ribbon shape faces each ray**, not the camera: from the camera it has the outline of the rasterizer's ribbons, and shadow and bounce rays never see it edge-on.
- **The BSDF is Chiang et al. 2016 with exact lobe normalization**: R, TT, TRT and one lobe for the rest, evaluated in double precision with the longitudinal term in logarithms, so a white fiber conserves energy at every roughness. The tilt is signed by geometry: scales lean toward the tip, so light off the surface leaves turned toward the root and light off the far side toward the tip, which on a coat puts the primary highlight nearer the tips and the secondary nearer the roots.
- **Other options**: adaptive sampling, sample plans, filters, depth of field, displacement and random-walk subsurface work unchanged. Hair in the scene renders on the CPU even with the GPU options set. Hair does not gather caustic photons, whose density is measured on surfaces; with `TransmissiveShadows` light reaches it straight through glass, also when caustics are on, so nothing is lost or counted twice. Fibers sample sphere and narrowed area lights as surfaces do, count as glossy or transmission bounces for the light-path limits and ray flags, are seen by every kind of path ray, and are matched by light and shadow masks through the fur's layer; `Passes` and `LightGroups` do not record them, so asking for either with fibers is an error rather than passes that miss the hair.

## Alternatives considered

- **Curves in the triangle hierarchy**: one traversal instead of two, but every leaf, the GPU trees and the batch queries would need a primitive type for a feature most scenes do not use.
- **Tessellating tubes into triangles**: works on the GPU paths, but needs some ten times the memory per strand, and rays leaving a fiber would have to be kept from hitting its inside anyway.
- **Recursive subdivision of the cubic at intersection time**: needs less memory, but costs more per ray, and what it intersects is a flat strip facing the ray rather than a tube.
- **Failing when hair meets a GPU option**: a caller that passes its GPU renderer for every scene would lose renders over a speed preference; `CameraImage.HardwareReadbacks` shows that the CPU did the work.

## Consequences

- Light fur is dark until `Bounces` is well above the default 3, since most of its color is light scattered between strands.
- An unlit surface lights hair no more than it lights a diffuse surface, while hair paths are not clamped as diffuse bounces are, because the transmission lobe is narrow and bright.
- A scene with several furs shares one roughness, tilt and pigment.
- `hair_internal_test.go` and `hair_test.go` cover the acceptance items: the white furnace per event, per fiber and for a clump, the back-lit transmission against its far-field integral, highlight shift, self-shadowing and glow on a ball, sampling against density, and determinism with every option above.
