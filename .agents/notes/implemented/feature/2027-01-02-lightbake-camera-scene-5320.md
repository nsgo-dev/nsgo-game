# Agent Note: one prepared scene for several path-traced views

Status: implemented

## Problem

`RenderCamera` posed the meshes, decoded the textures and built the BVH for every view. A turntable or a review sheet of one scene spent most of its time on work it had already done (#5320).

## Decision

`PrepareCameraScene` returns a `CameraScene` that carries the prepared geometry from one `Render` to the next. The geometry is keyed by everything it was made from: the meshes with their transforms and materials, the fur, `IgnoreCulling`, `Hair` and, for displaced meshes, where they were diced for. A render compares that key with its own and builds the geometry anew on any difference, so no option is refused except `Shutter`, and a caller cannot get a stale picture from an option it changed.

`Update` takes the built scene as an argument. Callers that light one model several ways render shallow copies of `scenemodel.Built` with other lights or another environment, and those share every mesh.

Arrays are told apart by address and length, since comparing vertices would cost what it saves. Positions, normals and tangents are the exception: posing and simulation write to them in place, so the scene keeps copies of them and compares contents at each `Update`.

A ray-query device keeps its side too: one scene per way of tracing (whole paths, or rays for the host to shade) and every pipeline used. A scene on the device belongs to one prepared geometry and is freed as soon as that is replaced, before the next one is uploaded, so two never share the device's memory. Each render gives it the lights, the sky and the portals anew, which are small, and leaves out those it already has. A light cookie lives in the texture table with the materials' maps, so one the table does not have uploads everything again. Pipelines depend on the features a picture needs rather than on the scene, and stay until the scene is closed or renders on another device. A render that fails on the device frees what was there, since a lost or suspended device may hold buffers that were never filled.

`RenderCamera` runs the same code with nothing kept, which is what makes the two agree to the byte.

## Alternatives considered

### Fixing the options when the scene is prepared

The options that shape the geometry would have to be told apart from the rest in the API, and a caller that alternates between two of them would need two scenes. Keying the geometry gives the same reuse without the rule.

### An update that says what changed

It would be cheaper than comparing, but every caller would have to get it right, and the comparison costs far less than a render.

## Consequences

- Labels, sprites, fur ribbons, distance-dependent foliage and camera-diced displacement are part of the key, so a scene that has them and a moving camera prepares its meshes again for each view and keeps only its textures.
- Writing to UVs, indices or the pixels of an image in place goes unnoticed. Replace them instead.
