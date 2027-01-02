# Agent Note: vertex colors below zero under MSAA

Status: implemented

## Problem

With MSAA a GPU evaluates an interpolated value at the pixel center even when the triangle covers only some samples and the center lies outside it. Across a sliver a vertex color changes by more than one within a pixel, so it arrived in the fragment shader below zero. The shaded HDR color was then negative, and the resolve subtracted it from the other samples of the pixel, which turned black (#5370). The software device and a single sample never show it.

## Decision

- Every fragment shader that multiplies by the interpolated vertex color takes `max(in.color, vec4<f32>(0.0))`, RGB and alpha alike. The vertex stages pass the color on as it is.
- There is no upper clamp: vertex colors above one are allowed as light, and an extrapolated one cannot darken its neighbors.
- `TestFragmentShadersClampVertexColor` reads the shader sources for a product without the clamp, because most of these shaders show a negative color only in an HDR target and a new variant would otherwise go unnoticed.

## Alternatives considered

### Centroid interpolation

It keeps the value inside the triangle, for texture coordinates and normals too. NSGo's shader translation has only linear and flat interpolation, so it needs a change there on every backend, and it makes the derivatives that pick a texture's mip level less exact along edges.

### Clamping the shaded color before it is written

One clamp at the end of each shader would also keep a pixel from turning black, but lighting a negative base color still gives a wrong color where the specular part hides the sign, and it would hide other faults that make a color negative.

## Consequences

A vertex color below zero in an asset, which glTF does not allow, now shades as black instead of taking light away.
