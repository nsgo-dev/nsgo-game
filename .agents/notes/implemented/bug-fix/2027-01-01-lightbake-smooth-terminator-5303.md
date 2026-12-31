# Agent Note: lightbake smooth terminator

Status: implemented

## Problem

The path tracer and the bakers took a direction for outside the surface when it was above the flat triangle. On a smooth-shaded mesh of few triangles the shading normal still faces a light that the triangle already faces away from, so whole triangles went black along the shadow line and drew their edges into the picture (#5303). Taking the light by the shading normal alone does not help: its shadow ray starts on the triangle, inside the surface the normals describe, and meets the neighbouring triangles.

## Decision

`terminator.go` decides both questions, which side of the surface a direction is on and where its ray starts, and everything in the package that evaluates, samples, weights or shadows light asks it. `rq_edge`, `rq_over`, `rq_start` in `rqCommonWGSL` and `cam_over`, `cam_start` in the camera shader are the WGSL copies.

- **A triangle is curved when a vertex normal is more than 0.6 degrees off its face normal**, which leaves out rounding and normals quantized to 8 bits. Flat triangles, fur, and hits whose interpolated normal faces away from the viewer keep the old rule and the old rays.
- **Outside, for reflection from a curved triangle, is above both the shading normal and the interpolated normal.** Every reflecting lobe and its pdf use it. Light above the face but below the interpolated normal no longer counts. Only the diffuse lobe of a normal map ever took it, and a coarse sphere now shows the same edge there as a fine one.
- **Inside is unchanged**: refraction and the back lobe of a thin subsurface need a direction below both normals, and the wrapped light of a solid subsurface below the shading normal still starts under the triangle.
- **A ray below the face starts from the rounded surface**, the point lifted toward the tangent planes of the corners as in Hanika 2021 (Ray Tracing Gems II, chapter 4). The lift eases in over the last 0.1 of the sine above the face, the default of Cycles' geometry offset, so no edge appears where it begins. Shadow rays to a finite light aim at the same point of the light as before.
- **The way from the triangle to that start must be clear.** One occlusion ray per point answers it for all lights. Without it a lifted start could lie beyond a wall that stands against the surface. When it is blocked, light below the face is dark and light above it starts from the triangle as before.
- Sampled directions start where shadow rays do, so light sampling and BSDF sampling weigh the same light.
- The wavefront tracer packs lights for `HardwareShading` with their rays starting on the triangle. The few lights that start elsewhere are traced as ordinary queries and shaded on the host; the shaders of that batch are unchanged.

## Alternatives considered

### Fading the light toward the terminator

Chiang 2019 and Cycles' shading offset darken the diffuse lobe near the terminator so that the edges fall into the dark. This makes the light depend on how coarse the mesh is and leaves the specular lobes alone. The issue asks for the brightness of a fine sphere.

### Letting shadow rays skip triangles near their start

Ignoring the first part of a ray, or the triangles around the one it leaves, also hides the edges, but lets light through walls thinner than the part skipped.

### An option

The flat rule is right for flat triangles, which are recognized, and wrong for the others.

## Consequences

- A lit curved point near the terminator costs one more occlusion ray.
- Ambient occlusion probes, and the photons of caustics, still leave from the triangle.
- Hits at a silhouette whose interpolated normal faces away from the viewer are shaded with the face normal, as before, so a pixel or two there may still show the triangle.
- A concave crease has no lift and shadows itself, as before.

## Verification

`terminator_internal_test.go` holds every visible point of a 16 by 8 sphere to its unshadowed shading under a sun, a point and an area light, its brightness to a 256 by 128 sphere's, sampled directions to the integral of `evalCos` for each kind of lobe, closed boxes with averaged normals, a bent open sheet and a ball in a shell closer than its lift to black, a faceted sphere to the old rays, and the ray-query shader, the wavefront tracer and the lightmap shader to the CPU.
