# Agent Note: Ray-traced bevels and ambient occlusion material inputs in RenderCamera

Status: implemented

## Problem

`lightbake.RenderCamera` shades every edge as perfectly sharp, so hard-surface renders miss the thin highlights real edges catch unless the mesh is beveled, and materials have no way to darken or mask creases: `Options.AORadius` and `AOStrength` exist for lightmaps only (#4630).

## Decision

- **Both inputs live on `lightbake.Material` and run in `surface_probes.go`**. `BevelRadius` replaces the interpolated normal with the kernel-weighted average normal of the object's surfaces within the radius, and `AORadius` with `AOStrength` mixes the base color toward `AOColor` by the occluded share of cosine-weighted rays. `camera.go`, `caustics.go` and `subsurface.go` only call into it.
- **Probes never touch the path's random stream.** Their numbers come from a hash of the ray and triangle, as alpha hashing does. A surface out of reach of both inputs therefore renders the same bits as with them off, on any number of workers.
- **The bevel estimator is Cycles' `svm_bevel` with balance-heuristic weights**: disk samples around the face normal and two tangents, probing every crossing of the same object, each crossing weighted by the sum of the three axes' densities. The summed normal is unbiased for the kernel integral; the normalized one is not, so few samples widen the highlight slightly, as in Cycles.
- **An object is a `StaticMesh.Object`, not a mesh**, so the parts of a multi-material model round into each other. Unnamed meshes round alone, and so does each foliage instance: they all carry their terrain's name, so `StaticMesh.instance` tells them apart, or plants would round into the ground. Fur strands, labels and sprites never take part, since their normals are not a surface's. Blended effect surfaces round only with each other, so a glow around a model leaves its normals alone.
- **The bevelled normal takes the place of the smooth normal, not of a normal map.** It goes through `ensureValidReflection` and shades without the normal-map microsurface; a mapped normal is turned by the rotation that carries the smooth normal onto the bevelled one. Shadow rays, offsets and side tests keep the face normal, so geometry and silhouettes stay.
- **Every option supports both.** Bevel probes always trace the host BVH, since they need every crossing; occlusion rays go through the shared visibility query, so `HardwareShadows` traces them on the GPU, `HardwareShading` receives the finished normal and base color, and `gpu.RayQuery` renders shade on the host through the same query. Caustic photons and random-walk exits use both. Straight shadow rays through glass take the tint but not the bevel, as they ignore normal maps. Unlit surfaces and bakes ignore both.
- **The material format carries them** as `bevel` and `ambientOcclusion` blocks, refused with `shader`, because `RenderCamera` reaches materials only through `scenemodel`. The rasterizer ignores them, so they stay out of `Material.HasFeatures`.

## Alternatives considered

- **Draw probe directions from the path's generator**: simpler, but turning the input on for one material would change the noise of every surface behind it and the flat parts of its own.
- **Pick one crossing per probe at random**, as a single closest-hit query would: it would allow GPU traversal but adds variance exactly at thin walls and corners, where the bevel matters.
- **Shade with a stochastically picked normal instead of the average**: unbiased for the blurred result, but it turns an edge into a mix of the two flat reflections rather than the continuous highlight a round edge shows.
- **Expose the fields in Go only**: `RenderCamera` builds its materials from `scenemodel`, so nobody outside the package could have set them.

## Consequences

- A bevelled material costs `BevelSamples` BVH traversals per shaded hit and an occluded one `AOSamples` visibility rays; materials without them cost one comparison.
- Caustic photons store the smooth normal, not the bevelled one, so gathering still matches receivers around an edge.
- The random walk derives its albedo from the tinted base color nonlinearly, so there `AOSamples` shifts the mean slightly as well as the noise.

## Verification

`surface_probes_internal_test.go` compares the bevel sum with a grid integral at a turned box edge, the crease darkening with the closed form `(acos c - c sqrt(1 - c^2)) / pi`, the highlight width at two radii, the silhouette and shadow pixels, explicit against zero defaults, worker counts, adaptive sampling with plan replay, all three fragment-shader GPU modes and `gpu.RayQuery`, foliage and blended surfaces, caustic photons, random-walk exits and glass shadow rays. `surface_probes_test.go` renders from material files; `pkg/resource` and `pkg/sceneformat` test the format round trip, refusals and hot reload.
