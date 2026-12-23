# Agent Note: Per-ray motion blur in RenderCamera

Status: implemented

## Problem

`RenderCamera` traced one instant. Blurring a moving shot meant rendering many still frames and averaging them, which costs in proportion to their number and shows copies wherever the motion between two frames is wider than a pixel (#4616).

## Decision

- **The caller poses the scene; the tracer interpolates** (`camera_shutter.go`). `CameraRenderOptions.Shutter` calls `Pose` once per step, so scripts, clips, skins and constraints all work without the tracer knowing them. Each pose is collected exactly as a still render collects it, and `mergeSteps` matches meshes, lights and decals across the poses by the scene object they came from. What does not change stays in the ordinary static path.
- **Vertex arrays a drawable owns are copied per pose when they changed**, because `Cloth.SimulateTo` writes them in place and every pose would otherwise read the last one's. Terrain meshes are rebuilt per pose and shared while the heights stay the same.
- **One moment per camera path**, held by each worker's copy of the tracer, so shadow rays, bounces, light sampling and subsurface walks see the same instant without passing a time through every function.
- **The moment draws nothing from the random stream.** It comes from a pixel's own scrambled Sobol dimension under both samplers, with a set number far from the others. A scene in which nothing moves therefore renders bit for bit as without a shutter, and a pixel's moments are evenly spread even under independent sampling.
- **Transforms are split into rotation and scale-shear by polar decomposition** and the rotation is slerped, since interpolated matrices shrink what turns. Vertices move in straight lines. Lights turn by their node's rotation too, not by the shortest way between two directions, which would part a lamp's light from its mesh.
- **Moving meshes get their own trees in object space** (`bvh_motion.go`), under a tree over their swept world bounds. The box of each node is fitted at every step and interpolated at the ray's moment. The cost of a ray does not depend on the number of steps or on how far the mesh travels. Triangles are still tested in world space, so culling, alpha and biases match a still mesh.
- **Light sampling picks moving emissive triangles by their mean area** and spreads its points over the area at the moment. `emitterScale` puts the ratio into the density on both sides of the multiple importance weights.
- **Lights that move stay out of the light tree**, whose bounds hold for one moment, and are sampled at every shaded point like the distant ones. A tree of their first places would never pick a light where it only arrives later. Many moving lights therefore cost in proportion to their number.
- **Other options**: a shutter turns the GPU options off, since none of their trees move. With `Caustics` it is an error, because the photon map holds a single instant. A displaced mesh is diced once, at the first pose, and carried by its transform; one that deforms is an error, because dicing each pose alone would give each its own topology. Fur traced as fibers may stand beside things that move but is an error when it moves itself: its curves have a tree of their own that is built for one moment, and its ribbons do blur. Fog and smoke that `Volumes` traces must not change either, since the majorants free flights are drawn with hold for one state. Everything else is supported.
- **Moving triangles are not in the ordinary tree**, and `rayTracer.tris` holds no vertices for them. Code that walks `BVH.nodes` itself (`each`, `visitObject`, `alphaCrossings`, `intersectLayers`) must also call `tracerMotion.visit`, and code that reads a triangle's geometry must go through `rayTracer.triangle`. The two extra tracers of a shadow catcher are copied per worker and moved to the same moment as the main one.

## Alternatives considered

- **One world-space tree with swept leaf bounds**: needs no second level, but a fast or turning mesh turns into boxes as large as its path, all of which every ray nearby must open.
- **Averaging sub-frames inside `RenderCamera`**: the smallest change, but its cost grows with the frames and it leaves copies, which #4616 rules out.
- **Falling back to photons at the middle of the shutter**: caustics would then stay sharp under blurred glass. An error is clearer.
- **Interpolating triplanar coordinates of deforming meshes**: they stay as at the first pose instead, so a texture blurs with its surface.

## Consequences

- A mesh, light or decal that exists at only some poses switches halfway to the nearest one; a light fades instead, which gives the same light in total.
- Deformed vertices and node boxes are stored for each pose, so memory grows with `Steps` for skinned and morphed meshes only.
- The scene format and `game render` have no shutter yet, so callers set the option in code.
- `camera_shutter_test.go` and `camera_shutter_internal_test.go` compare blurs with the average of still frames, and cover the streak, traversal against brute force, determinism, cost, switching, defaults and validation.
