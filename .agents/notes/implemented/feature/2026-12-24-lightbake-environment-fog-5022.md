# Agent Note: The environment's fog in RenderCamera

Status: implemented

## Problem

`RenderCamera` left out the environment's fog, so reference renders of foggy scenes could not be compared with the rasterizer (#5022). [Fog volumes](2026-12-22-lightbake-participating-media-4611.md) are traced as media, but this fog cannot be: it fills all space, which would leave no light of the sun or the sky, and its linear and squared falloffs depend on the distance to the camera.

## Decision

- **The fog is a composite over the view, not a medium** (`camera_fog.go`, `cameraRadiance`). At the first surface a camera path meets, the light of that surface is scaled by one minus `render3d.Fog.Factor` and the fog's color takes the rest, as `apply_fog` does. Light that has scattered crosses no fog.
- **It is opt-in** (`CameraRenderOptions.Fog`), because scenes with fog already render without it and those images must not change.
- **The view goes on through glass and blended surfaces.** Each blended surface has the fog of its own distance. Glass takes the fog in front of it only for the share it does not transmit, since what shows through brings its own, as in the rasterizer. That share comes from a refraction drawn apart from the path's own (`entersGlass`), so the light that rough glass loses leaves fog and not black. Adding the fog in full and taking back what the path's refraction carries needs no second draw, but gives negative pixels, which `ClampDirect` cannot limit, and a negative transmission pass.
- **What stays clear follows the rasterizer**: the sky, labels, sprites and `noFog` materials. An orthographic view measures from the camera's plane.
- **Passes and light groups count the fog as the environment's light**, so they still add up to the image.

## Alternatives considered

- **Blending the fog over the finished image by a depth pass**: one depth per pixel is wrong at edges, behind glass and blended surfaces, and under depth of field and motion blur.
- **Fogging every path segment**: reflections would show fog, but by a distance from the camera that means nothing on a reflected segment, and the image would stop matching the rasterizer.

## Consequences

- Reflections show surfaces without fog.
- The drawn refraction judges a normal-mapped surface by its shading normal, not by the microsurface the path refracts through, so a steep normal map on smooth glass makes dense fog a few percent too bright.
- Holdouts and shadow catchers have no fog, since they stand for a photographed background.
- A `Shutter` whose `Pose` changes the fog uses the last pose's fog for the whole exposure.
- The full GPU path tracer does not know the fog, so such renders use the wavefront path, which shades on the CPU.
- `camera_fog_test.go` compares surfaces with the rasterizer in perspective and orthographic views, and glass with `DirectOnly` and in dense fog, every fog mode with `Fog.Apply`, and checks that fog that is off or absent leaves the image byte-identical.
