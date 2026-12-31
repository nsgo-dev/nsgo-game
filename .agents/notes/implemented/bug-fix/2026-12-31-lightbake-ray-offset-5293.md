# Agent Note: lightbake ray offset from the rounding of the hit point

Status: implemented

## Problem

Every ray of the path tracer, the lightmap baker and the probe bakers left its surface by a fixed 1 mm along the face normal and ignored what it met in its first 0.1 mm, on the CPU and in WGSL. In a scene a few centimetres wide 1 mm is a visible distance: rays started beyond the lid of a box with a thin gap, contact shadows let go of what casts them, and light leaked through seams (#5293). The triangle tests had fixed limits too: a ray missed a triangle whose determinant was below `1e-8`, and triangles with a doubled area below `1e-10` were dropped, which frays the outline of a ball 1.5 mm across.

## Decision

`rayBias` in `tracer.go` returns `min(size * 2^-17, 1 mm)`, where size is the largest of the hit distance and the coordinates of the triangle's first corner and two edges. Those are the numbers the hit position is worked out from, so its rounding error is a few parts in `2^24` of size, and the bias is 128 of them. `rq_ray_bias` is the WGSL copy.

- The bias is found per hit and carried in `Hit.bias`, `surface.bias` and `texelSample.bias` (in WGSL `CamVertex.bias` and the free fourth component of a lightmap texel's face normal), so whatever leaves a point uses the same value.
- A ray that leaves a surface also ignores what it meets before distance `closeBias`, where that was 0.1 mm; `Ray.start` carries that distance to whatever traces it. The step along the normal does not always clear a surface. A fur ribbon is offset along the normal of its root, which can lie in the ribbon's own plane, and starting at 0 halved the light of fur. A lightmap texel at the edge of a face is clamped onto that edge and so lies exactly in the plane of whatever stands against it, where rounding would decide texel by texel whether that plane shadows it.
- `closeBias` holds the bias to 0.1 mm where the old code used 0.1 mm: where a ray starts to look, caustic photons, and points on no surface, such as probes.
- `endBias` is how far short of a light or emissive triangle a shadow ray stops: a thousandth of the way, at most 1 mm, and never less than the bias. Beyond 1 m that is the old 1 mm. A lamp mounted flush on a wall needs this margin, because a ray that arrives at a grazing angle passes within less than the rounding of the wall.
- `leastDet` and `degenerate` make the triangle limits relative to the edges below about 10 cm and leave them alone above.

## Alternatives considered

### One offset for the whole scene, from its bounds

One uniform would do, but a ring on a floor of 50 m would then get the offset of the floor, which is the case the issue is about.

### The integer offset of Wächter and Binder (Ray Tracing Gems, chapter 6)

It steps each coordinate by 256 units in the last place of its own value and so needs no triangle, but it only covers rounding in the hit position's own coordinates. A hit found from 100 m away near the origin has small coordinates and a large error, because positions here are origin plus direction times distance. The scale here is of the same order as theirs, applied to all the numbers involved.

### An option

Nobody can choose this value better than the arithmetic does, and scenes that mix sizes have no single right one.

## Consequences

- A scene scaled to 1 m, 10 cm, 2 cm or 5 mm gives the same picture, lightmap and probes, with the same random numbers.
- The offset at ordinary sizes is about 8 µm per metre instead of 1 mm, so contact shadows at 1 m are also tighter: the picture of the issue's scene there changes by 0.03% on average. No golden changed.
- The self-shadow test still passes with a scale of 2^-22 on amd64, arm64 and Metal and fails with 2^-23, so 2^-17 has a margin of 32.
- The cap of 1 mm is too small for hits from many kilometres away, as before: a ball of 100 m seen from 17 km shadows itself.
- Lengths of other kinds are still fixed and still show in very small scenes: the `1e-4` m² floor under the squared distance to area and emissive lights, the 0.25 m² floor under a probe's, the area of `1e-8` m² below which an emissive triangle is not sampled as a light, and `minDicedEdge` for displacement.

## Verification

- `ray_offset_internal_test.go` compares the issue's scene at the four sizes, rendered and baked, and looks for self-shadowing on flat, grazing and curved surfaces from 5 mm to 100 m, at the origin and away from it, against the same body casting no shadow. It runs on the CPU and on a ray-query device, the software one where there is no other.
- `TestFurnaceEnergyConservation` takes 1024 samples instead of 256. Its average is unchanged by this fix (1.8866 before and 1.8865 after, over 40 seeds), but with 256 samples a face is noisy enough to cross the tolerance by chance, and its seed did.
