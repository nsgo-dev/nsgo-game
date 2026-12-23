---
title: scene3d
description: Nodes, cameras, orbit and first-person controls, culling and picking.
group: 3D & Real-Time
order: 96
---

`game/scene3d` provides a 3D scene graph with dirty-propagated transforms, named sockets and typed attachments, a dynamic fat-AABB / SAH `BVH` for fast spatial queries, perspective/orthographic cameras with Orbit/FPS/ThirdPerson controllers, screen-space 3D picking, and box-projected 3D decals for the mobile forward path.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/scene3d"
```

All transforms, projections, frustums, and rays follow [math3d](math3d.md) conventions (right-handed Y-up, column-major, `[0, 1]` NDC depth).

## Node hierarchy, sockets, and attachments

Build hierarchies with `NewScene()` and `NewNode(name)` so transforms, visibility, layers, and bounds initialize cleanly:

```go
sc := scene3d.NewScene()
hero := scene3d.NewNode("hero")
hero.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: -4})
hero.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: 0, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 1.8, Z: 0.5}})

// Define a named socket and attach a weapon node:
hero.DefineSocket("hand_r", math3d.Transform{
	Pos:   math3d.Vec3{X: 0.4, Y: 1.1, Z: -0.2},
	Rot:   math3d.QuatIdentity(),
	Scale: math3d.Vec3One(),
})
sword := scene3d.NewNode("sword")
_ = hero.Attach("hand_r", sword)

// Store typed gameplay metadata on any node:
hero.SetAttachment("hp", 100)
hp, ok := scene3d.AttachmentAs[int](hero, "hp")
_ = sc.Add(hero)
_, _ = hp, ok
```

Use `SetParent(parent, keepWorld)`, `Detach`, `Clone(recursive)`, `LookAt(target, up)`, `LocalToWorld` / `WorldToLocal` (points) and `LocalDirToWorld` / `WorldDirToLocal` (directions), `FindByName`, `FindByTag`, `Walk`, `WalkVisible`, `WorldTransform()`, `WorldMatrix()`, `WorldBounds()`, and `HierarchyBounds()`. `Clone(recursive)` returns a detached copy with independent `Tags`/`Attachments` and remapped sockets (no parent, `Scene`, or BVH membership); `LookAt(target, up)` aims local `-Z` toward world `target` accurately even under rotated, non-uniformly scaled, or mirrored parents; `WalkVisible` skips hidden or disabled subtrees. Set `SkipFrustumCull` (prefer `SetSkipFrustumCull` on nodes already in a `Scene`) so sky domes, vertex-displaced meshes, or procedural nodes survive `Scene.CullFrustum*` and `render3d.Queue.Build*` even with empty or off-frustum bounds, and set `OnBeforeRender` for camera-dependent per-view updates invoked by `scenemodel.Renderer` before draw upload. Calling `sc.UpdateTransforms()` propagates only dirty subtrees and queues the changed nodes for the scene's internal BVH; every query applies the queue first, and `sc.SyncBVH()` applies it on demand.

`SetParent(parent, true)` solves the new local transform from the world matrices, so the node stays exactly where it is drawn. When that local transform would need shear, as for an unrotated child under a rotated, non-uniformly scaled parent, or the new parent's scale has a zero component, it returns `ErrNotDecomposable` and leaves the node where it was in the hierarchy.

Migrate `Reparent(parent)` to `SetParent(parent, false)` and `ReparentKeepWorld(parent)` to `SetParent(parent, true)`. Migrate `QueryFrustumVolume(frustum)` to `CullFrustum(frustum)`.

## Dynamic fat-AABB / SAH `BVH` and spatial queries

`Scene` maintains a dynamic fat-AABB Bounding Volume Hierarchy (`BVH`) for fast culling and spatial queries across large scenes (10k–50k+ nodes):

```go
sc.UpdateTransforms()

// Frustum culling (reusing caller slice with CullFrustumInto avoids allocations):
visible = sc.CullFrustumInto(cam.Frustum(), visible[:0])

// Spatial volume, layer-masked, and ray queries:
nearby := sc.QuerySphere(math3d.Sphere{Center: heroPos, Radius: 12})
inBox := sc.QueryAABB(triggerBox)
layerVis := sc.CullFrustumLayer(cam.Frustum(), cam.EffectiveLayerMask())
hit, ok := sc.RaycastFirst(ray, scene3d.LayerAll)
_, _, _, _, _ = nearby, inBox, layerVis, hit, ok
```

Call `sc.RebuildBVH()` after bulk level loads to run a top-down Surface Area Heuristic (SAH) rebuild. Use `CullFrustumLayer` / `CullFrustumLayerInto`, `QueryAABBLayer` / `QueryAABBLayerInto`, and `QuerySphereLayer` / `QuerySphereLayerInto` to filter spatial queries by 32-bit `Node.Layer` bitmask (where `0` matches nothing; pass `cam.EffectiveLayerMask()` or `scene3d.LayerAll`). You can also use `scene3d.NewBVH()` standalone (`Insert`, `Update`, `Remove`, `Rebuild`, `QueryFrustum`, `QueryAABB`, `QuerySphere`, `Raycast`, `RaycastAll`).

## Cameras and controllers

Create perspective or orthographic cameras with `NewPerspectiveCamera` / `NewOrthographicCamera` (or sync a camera to a scene node via `cam.SyncFromNode(node)`), and drive them with one of the three built-in controllers:

| Controller | Constructor | Key methods |
| --- | --- | --- |
| `OrbitController` | `NewOrbitController(target, dist)`, `NewMapController(target, dist)` | `Orbit`, `Zoom`, `ZoomBy`, `ZoomToCursor`, `Pan` (`PanScreenSpace` / `PanGroundPlane`), `MinYaw`/`MaxYaw`, `AutoRotate`, `OrthoHeight` zoom, `Snap`, `Update(cam, dt)` |
| `ArcballController` | `NewArcballController(target, dist)` | Gimbal-free quaternion `DragArcball`, `Rotate`, `Roll`, `Pan`, `Zoom`/`ZoomBy`, `OrthoHeight` zoom, `Update(cam, dt)` |
| `FlyController` | `NewFreeFlyController(pos)` | 6-DOF quaternion `Look`, `Roll`, `Rotate`, `Move`, `MoveKeys` (WASD/QE/Shift), `MoveDamping`/`LookDamping`, `Update(cam, dt)` |
| `FPSController` | `NewFPSController(pos)`, `NewFlyController(pos, target)` | `Look(dYaw, dPitch)` (with `MaxLookDelta` spike guard), `LookAt(target)`, `Move(fwd, right, up, dt)`, `Apply(cam)` (`Grounded` locks horizontal motion to XZ) |
| `ThirdPersonController` | `NewThirdPersonController()` | `Snap`, `Update(cam, targetPos, targetForward, dt)` with `ObstructionCheck` |

Route platform-neutral pointer, wheel, and multi-touch gestures (1-finger orbit/look, 2-finger pinch-zoom + pan) to any of `OrbitController`, `ArcballController`, or `FlyController` through `CameraInputAdapter` (`NewOrbitInputAdapter`, `NewArcballInputAdapter`, `NewFlyInputAdapter`) with customizable `CameraInputConfig.Bind` presets (`DefaultCameraBinding`, `MapCameraBinding`, `FlyCameraBinding`).

For direct 3D object manipulation, `TransformControls` (`NewTransformControls`) attaches to a `*Node` with `TransformTranslate`/`TransformRotate`/`TransformScale` modes, `TransformSpaceWorld`/`TransformSpaceLocal` alignment, axis/planar/screen-ring picking (`PointerDown`/`PointerMove`/`PointerUp`/`Cancel`), snapping (`TranslateSnap`/`RotateSnap`/`ScaleSnap`), and parent-hierarchy-aware world-to-local updates (render its handles with `render3d.DrawTransformControls`). `DragControls` (`NewDragControls`) drags picked or attached nodes directly on either the camera-facing plane (`DragPlaneCamera`) or a custom `math3d.Plane` (`DragPlaneCustom`) with optional snapping and rollback on `Cancel`.

```go
cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3, Z: 8}, math3d.DegToRad(60), 16.0/9.0, 0.1, 300)
tp := scene3d.NewThirdPersonController()
tp.ObstructionCheck = scene3d.SceneObstructionCheck(sc, scene3d.LayerDefault, hero)

// In gameloop.Loop.Update:
tp.Update(cam, heroPos, heroForward, dt)
```

Apply the player's `save.CameraSettings` with `cam.ApplyCameraSettings(settings)`, which sets a perspective camera's `FOVY` from the field of view in degrees and copies `MotionBlur` for renderers with a motion-blur pass, and with `ApplyCameraSettings` on `FPSController` and `ThirdPersonController`, which store `CameraBob` and `CameraSway` for the game's head-bob and sway code to scale its motion by.

### Projection, viewport and interpolation

A camera's `Projection` is either perspective (`FOVY`, in radians) or orthographic (`OrthoHeight`, the visible height in world units), with `Aspect`, `Near`, `Far`, `ShiftX` and `ShiftY`; `ViewMatrix`, `ProjMatrix` and `ViewProj` give the matrices with [0, 1] clip depth, as WebGPU, Metal and Direct3D expect. `FOVYFromFocalLength(focalMM, sensorWidthMM, sensorHeightMM, fit, aspect)` converts a focal length and sensor size in millimetres to a vertical field of view in radians for the viewport aspect using `SensorFit` (`SensorFitAuto`, `SensorFitHorizontal`, `SensorFitVertical`, where `SensorFitAuto` applies the sensor width to the larger frame dimension like Blender). `ShiftX` and `ShiftY` slide the projection window across the sensor without tilting the camera (matching Blender's camera shift): each is a fraction of the larger frame dimension, with positive `ShiftX` moving the frame right (subjects left) and positive `ShiftY` moving the frame up (subjects down) so verticals stay parallel to the image edges. Non-finite shift values are treated as 0, and zero shift produces the exact symmetric `math3d.Perspective` or `math3d.Ortho` matrix; `FullMatrix` applies the shift before `Region` crops it. Call `cam.SetViewport(width, height)` when the drawable resizes so `Aspect` follows it; sizes that are not positive and finite (zero, negative, NaN or infinite) leave the camera unchanged. `cam.Eye()` returns the homogeneous eye point: `(Pos, 1)` for a perspective camera and `(-Forward, 0)` for an orthographic one, whose eye lies at infinity, so a shader finds the direction toward the viewer as `normalize(eye.xyz - p * eye.w)` under both. `render3d.DepthOfFieldConfigFromCamera(cam, focusDistance, focusRange, maxBlur)` reads the clip planes and projection kind a depth-of-field pass needs from the camera's projection; a scene file camera's `dof` resolves through it with `scenemodel.Camera.DepthOfField` ([Scene model](scenemodel.md#depth-of-field)).

`Projection.Region` renders one rectangle of the full frame on its own, like Blender's render region with "Crop to Render Region". A `ProjectionRegion{MinX, MinY, MaxX, MaxY}` is normalized to the full frame, with (0, 0) at the top-left and (1, 1) at the bottom-right as in image coordinates; the zero value and `scene3d.FullRegion()`, (0, 0, 1, 1), both mean the full frame, and `Aspect` stays the full frame's. `Projection.Matrix` builds the full-frame matrix, `Projection.FullMatrix`, and left-multiplies it by the clip-space offset for `Jitter` and the scale and offset that map the region to [-1, 1] in X and Y, leaving depth alone, so every pixel of a region image is the pixel at the same place in the full frame, under a perspective or an orthographic projection. `ProjectionRegion.Validate` rejects non-finite bounds, bounds outside [0, 1] and empty rectangles (`MinX >= MaxX` or `MinY >= MaxY`); `Matrix` ignores a region that fails it (while still applying any valid `Jitter`), so validate a region that comes from outside before rendering with it.

`Projection.Jitter` adds a sub-pixel clip-space offset in full-frame NDC (`+X` right, `+Y` up) for accumulation or temporal antialiasing, without altering depth or requiring a larger render target. Use `scene3d.ProjectionJitterFromPixels(offsetX, offsetY, width, height)` or `cam.SetSubPixelJitter(offsetX, offsetY, width, height)` to convert top-left pixel offsets (`+X` right, `+Y` down) for a `width x height` frame into NDC (`+2*offsetX/width`, `-2*offsetY/height`); zero jitter leaves `Matrix()` bit-for-bit identical to the unjittered matrix, and non-finite jitter components or non-positive/non-finite frame sizes resolve to 0. `Matrix` applies `Jitter` before `Region` crops the frame, so a jittered region still matches the corresponding rectangle of the jittered full frame.

`ProjMatrix`, `ViewProj` and `Frustum` follow both `Jitter` and `Region`, so culling removes only what lies outside the rendered frame, and `ScreenRay` and `WorldToScreen` stay consistent with the rendered pixels (of the region image when `Region` is set). `FullProjMatrix` and `FullViewProj` ignore both `Region` and `Jitter`, and every decision that depends on the whole frame uses them: `render3d.Queue.BuildWithLODViewProj`, which `scenemodel.Renderer` calls with `FullViewProj`, picks LOD levels by coverage of the full frame, and `render3d.FitCascadesFromCamera` fits shadow cascades to `FullProjMatrix`, so neither a region crop nor per-sample AA jitter shifts LOD levels or shadow maps. Screen-space post effects (SSAO, SSR, bloom, depth of field, motion blur) read neighboring pixels that may lie outside the region, so near its edges they can differ from the full frame.

For VR/AR headsets, off-axis walls, and stereoscopic displays, `Projection` also supports explicit asymmetric perspective frustum tangents (`Asymmetric: true` with `TanLeft`, `TanRight`, `TanBottom`, `TanTop`, or `AsymmetricPerspectiveProjection` / `AsymmetricPerspectiveReversedProjection` / `AsymmetricPerspectiveFromAngles` / `SetAsymmetricAngles` for OpenXR `XrFovf` radians), explicit asymmetric orthographic bounds (`Asymmetric: true` with `OrthoLeft`, `OrthoRight`, `OrthoBottom`, `OrthoTop`, or `AsymmetricOrthographicProjection` / `AsymmetricOrthographicReversedProjection` / `SetAsymmetricOrthoBounds`), an optical `Zoom` multiplier (`Projection.Zoom` / `WithZoom`, defaulting `<= 0` or non-finite to `1`, dividing perspective frustum tangents and orthographic half-extents by `Zoom` around the window center), and an explicit override matrix (`CustomProjection`, `HasCustomMatrix`, `CustomMatrix`, for external WebXR projection matrices). `Camera.LayerMask` (`EffectiveLayerMask()` defaulting `0` to `LayerAll`) carries per-camera 3D layer visibility from `sceneformat.Camera3DDoc` (`layerMask`, `zoom`, `orthoLeft`/`orthoRight`/`orthoBottom`/`orthoTop`) through `scenemodel.Camera` to `render3d.CameraView` and `scenemodel.Renderer`. Both standard `[0, 1]` and `ReversedZ` (including infinite far plane) match `math3d.PerspectiveOffCenter`, `math3d.PerspectiveOffCenterReversedZO`, `math3d.Ortho`, and `math3d.OrthoReversedZO`, composing with `Zoom`, `ShiftX`/`ShiftY`, `Region`, `Jitter`, `Frustum()`, `ScreenRay()`, `WorldToScreen()`, and `Lerp()`. Invalid or non-finite bounds fall back cleanly to default symmetric parameters.

`StereoCamera` (`NewStereoCamera()`) derives converging off-axis `Left` and `Right` `*Camera` views from a center camera via `Update(center)` (or from a parented/scaled scene node via `UpdateFromNode(node, center)`): both eyes keep parallel optical axes shifted by `±EyeSeparation/2` (default `0.064`) along world right, with asymmetric horizontal frustum shifts `±(EyeSeparation/2)/Focus` (default `10.0`) so the zero-parallax plane lies at `Focus`. Pair it with `render3d.StereoCompositePass` and `scenemodel.Renderer.PrepareStereoFrame` / `PrepareEye` / `PrepareStereo` for dual-eye rendering.

`Camera.ReflectAcrossPlane(plane)` computes a `ReflectedCamera` (`View` with `det == -1`, `ClipPlaneView`, Lengyel `ObliqueProj`, `ViewProj`, `Eye`, and `Frustum()`) mirrored across `plane` without mutating the source camera, preserving `ReversedZ`, `Aspect`, `Near`, `Far`, `FOVY`, and `OrthoHeight` and returning `ok == false` when the camera lies on or behind `plane` or `plane` is degenerate. Pair it with `render3d.PlanarReflectionPass` (`Reflector`) and `render3d.WaterPass`.

Step the camera in `gameloop.Loop.Update` and draw it interpolated in `Draw`: keep the camera from the previous update and draw `prev.Lerp(cam, alpha)`. `Lerp` blends `Pos` linearly, `Rot` by shortest-path slerp and the projection's fields linearly between the values `Matrix` uses, so a field left at zero blends from its default rather than from zero, and `Region` blends with the zero value standing for the full frame; projections of different kinds do not blend, so the first holds until `t` reaches 1.

```go
prev := *cam
loop := &gameloop.Loop{
	Update: func(dt time.Duration) {
		prev = *cam
		orbit.Update(cam, dt)
	},
	Draw: func(alpha float64) {
		drawn := prev.Lerp(cam, float32(alpha))
		camBuf.WriteCamera(&drawn) // render3d.CameraBuffer
		// record and submit draws
	},
}
```

## 3D picking

Attach a `Collider` (`*MeshCollider`, `*SphereCollider`, `*InstancedCollider`, `*LineCollider`, or `*PointCloudCollider`) to pickable nodes (or fall back to `LocalBounds`) and pick directly from pointer coordinates. A node's world bounds cover both its `LocalBounds` and its collider. `RayHit` reports `Barycentric` + `HasBarycentric`, barycentrically interpolated `UV` + `HasUV` when the collider provides UVs, `InstanceID` (`>= 0` for `InstancedCollider`, `-1` for non-instanced hits), and `ElementIndex` (triangle, segment, or point index).

`MeshCollider` accelerates ray-triangle intersection with a thread-safe lazy local triangle BVH, supports optional `UVs` and `CullBackfaces` (consistent across normal and mirrored `det < 0` transforms, with float64 scale-normalized inverse-transpose hit normals), and detects replaced slices automatically; after editing vertices in place call `collider.MarkDirty()` (or `SetTriangles` / `SetTrianglesWithUVs`) and `node.MarkDirty()`. Use `InstancedCollider` (`NewInstancedColliderFromTransforms`, or `scenemodel.NewMultiMeshCollider`) for BVH-accelerated per-instance picking with optional `Visible` masks, `LineCollider` (`LineList`, `LineStrip`, `LineLoop`) for 3D polylines, and `PointCloudCollider` (with optional per-point `Radii`) for 3D point clouds using world `Threshold` and/or screen-space `AngularThreshold` (`PixelPickThreshold` / `PixelAngularThreshold`). Visibility filtering is memoized per query, so hits deep in a hierarchy do not each walk every ancestor. Nodes built by `scenemodel` have no collider unless `BuildOptions.PickColliders` is set or `Built.AttachMeshColliders` is called ([scenemodel](scenemodel.md#building)).

```go
if hit, ok := scene3d.Pick(sc, cam, pointerX, pointerY, viewW, viewH, scene3d.LayerAll); ok {
	fmt.Printf("picked %s at %v (tri %d)\n", hit.Node.Name, hit.Point, hit.TriangleIndex)
}
```

Use `PickAll` when you need every hit sorted front-to-back along `cam.ScreenRay(screenX, screenY, viewW, viewH)`, and `cam.WorldToScreen` to project 3D points into 2D viewport coordinates.

For 3D marquee selection, `SelectionFrustum(cam, x0, y0, x1, y1, viewW, viewH)` builds the exact 6-plane sub-frustum across perspective, orthographic, forward-Z, finite reversed-Z, and infinite reversed-Z cameras regardless of corner drag order. Query the scene's BVH with `sc.SelectBox` or zero-allocation `sc.SelectBoxInto` in either `SelectBoxTouch` (intersects sub-frustum) or `SelectBoxEnclose` (all 8 AABB corners inside sub-frustum) mode while honoring visibility and layer masks.

## Box-projected 3D decals

Place impact marks, scorches, blob shadows, and splats onto scene geometry with `Decal`, `DecalPool`, `ProjectDecal`, and `GPUDecalRenderer`. Decals project along their local `-Z` axis onto surfaces facing `+Z`, using BVH box overlap and 6-plane Sutherland–Hodgman polygon clipping to emit forward-path triangle geometry—no deferred G-buffer, compute shaders, or depth-buffer readback are needed, so decals run identically on WebGPU, Metal, Vulkan, OpenGL ES 3.0, and WebGL 2.

- **Normals and angle fade**: surfaces within `AngleFadeStart` receive full opacity; surfaces between `AngleFadeStart` and `AngleFadeEnd` fade smoothly by surface normal; perpendicular and back-facing surfaces are discarded so decals never bleed onto side or rear faces. `DepthFade` fades smoothly near the front and back faces of the projection box.
- **Atlas regions and tint**: `Decal.Region` maps the box onto one `(u, v, width, height)` cell of the texture and its normal map, so many marks share one atlas, and `Decal.Albedo` multiplies the texture's color, its alpha with `Opacity`, so one texture is reused in other colors. `GPUDecalRenderer.Upload` moves a smaller region's UVs half a texel inside it, so linear filtering never blends in a neighbouring cell; bind the texture before `Upload`.
- **Layer masks**: `Decal.LayerMask` filters receiver nodes against `Node.Layer` (`LayerAll` matches everything, `0` matches nothing); hidden and disabled subtrees are skipped automatically. Any node with a `*MeshCollider` or an attached `DecalReceiver` (`node.SetDecalReceiver(&scene3d.DecalReceiverMesh{...})`) can receive decals.
- **Fixed-capacity pool**: `NewDecalPool(maxDecals)` caps the live decal count with deterministic eviction (lowest `SortOrder`, then oldest spawn order), ages and expires decals in `Step(dt)` with `FadeIn`/`FadeOut`, and reuses scratch buffers so steady-state `Spawn`, `Step`, and `BuildGeometry` allocate zero times per frame.

```go
pool := scene3d.NewDecalPool(64)

// Place a red impact mark from a raycast hit, excluding character layers:
mark := scene3d.NewDecalOnSurface(hit.Point, hit.Normal, math3d.Vec3Up(), math3d.Vec3{X: 0.35, Y: 0.35, Z: 0.25})
mark.Albedo = core.RGB(0xdd2222)
mark.LayerMask = scene3d.LayerDefault
mark.Lifetime = 10 * time.Second
mark.FadeOut = 2 * time.Second
pool.Spawn(mark)

// Each update & frame:
pool.Step(dt)
var geom scene3d.DecalGeometry
pool.BuildGeometry(sc, &geom)
_ = decalRenderer.Upload(&geom)
// Inside the forward render pass after opaque geometry:
decalRenderer.DrawWithCamera(pass, camBuf.BindGroup())
```

Create `GPUDecalRenderer` once in `gpu.View`'s `OnReady` with `NewGPUDecalRenderer(cx, dev, opts)`. Pass `render3d.CameraBuffer.Layout()` as `CameraLayout` to share the frame's camera bind group (`DrawWithCamera`), or leave `CameraLayout` nil to use the renderer's own camera buffer (`WriteCamera` + `Draw`). Bind custom textures per `Decal.TextureID` with `SetTexture` or `UploadTextureRGBA`; consecutive batches sharing a texture merge into a single `DrawIndexed` call.

`GPUDecalOptions.ColorFormat` and `SampleCount` match the pipeline to the pass it draws in (zero is the surface format and single sampling), and `LinearOutput` decodes the sRGB texture and tint to linear color for a floating-point HDR target that is tone mapped later. `GPUDecalRenderer` blends a decal's color over what the pass already drew, so its decals are unlit: lights and shadows do not reach them. `scenemodel.Renderer` instead lights a scene file's `decal` objects inside its surface shaders ([Scene decals](scenemodel.md#scene-decals)); `Decal.WorldToBox` and `Decal.AngleFadeCosines` give such a shader the box mapping and angle fade `ProjectDecal` applies.

`UploadNormalMapRGBA` binds a tangent-space normal map (glTF convention, decoded without sRGB) to a `TextureID`, and its decals then add relief: after a batch's albedo, a relief pipeline compares the diffuse light of the lights given to `WriteLights` (an ambient radiance and up to `MaxDecalLights` `DecalLight`s, directional or local) on the map's normal with that on the receiver's normal, in the tangent frame of `DecalVertex.Tangent` (the decal's local +X) and the vertex normal, and multiplies the color already in the target by the ratio, weighted by the decal's alpha. Bind normal maps before `Upload`, which uploads the tangents only while one is bound. Without a normal map nothing changes, and with no light written the relief leaves the target as it was.

## Scene lighting limits per target

When a 3D scene file is built and rendered through [`scenemodel.Renderer`](scenemodel.md#light-limits-per-target), its visible directional lights (up to 4) and first shadow-casting point and spot lights stay in the `render3d.LightRig` uniform block, while every other visible point and spot light is shaded through `render3d.ClusteredLightSystem`:

- **Storage-buffer targets** (macOS/iOS Metal, WebGPU, Vulkan, Direct3D 11, and headless software tests): up to **512** visible unshadowed local lights (point + spot) per frame (`64` per frustum cluster cell), plus `4` directional lights and `1` shadow-casting point + `1` shadow-casting spot light.
- **Fallback targets without storage buffers** (WebGL 2, OpenGL ES 3.0, Linux GtkGLArea, `nsgotest.NoGPUCompute`): up to **16** prioritized visible unshadowed local lights per frame (frustum-culled and ranked by luminous power, range, and camera distance), plus `4` directional lights and `1` shadow-casting point + `1` shadow-casting spot light.
- **Direct `render3d.LightRig` without clustering** (`Built.LightRig()` / `Built.LightRigNear`): up to `4` directional, `16` point, and `8` spot lights, keeping slot 0's shadow caster and picking the nearest lights to the camera when truncating.

Run `game check` to flag scenes whose unshadowed local light count exceeds the 16-light fallback cap (with file, line, and dropped count).

## Scene environment lens effects

A `version: 4` scene can configure camera-look post-processing under `environment.lens` (`sceneformat.LensDoc`):

```yaml
version: 4
environment:
  tonemapping: aces
  lens:
    distortion: { k1: 0.08, k2: 0.02, scale: 1.1 }
    chromaticAberration: 0.004
    vignette: { strength: 0.5, radius: 0.55, softness: 0.4, color: "#000000" }
    grain: { strength: 0.06, size: 1.5, seed: 7 }
```

- `distortion`: radial Brown-Conrady distortion with finite `k1` and `k2` (positive for barrel, negative for pincushion) and `scale` in `[0.0625, 16]` (above 1 zooms in, below 1 zooms out; defaults to `1`; the range is what `postfx.LensDistortionEffect` clamps to).
- `chromaticAberration`: finite radial RGB fringe offset as a fraction of the frame's half-diagonal at the corners (`0` disables the pass).
- `vignette`: radial edge darkening with finite `strength` in `[0, 1]`, non-negative finite `radius` and `softness` (both default to `0.5`), and CSS `color` (defaults to `"#000000"`).
- `grain`: seeded zero-mean luminance film grain with finite `strength` in `[0, 1]`, positive finite `size` in frame pixels (defaults to `1`), and integer `seed` in `[0, 16777215]` (the effect carries the seed as a float32 uniform and draws seed `0`'s pattern for `2^24` and above, so larger seeds are refused).

Validation rejects non-finite values, non-positive `size`, out-of-range `scale`, `strength` or `seed`, negative `radius`/`softness`, and invalid CSS colors with field paths and line numbers in `game check`. `scenemodel.Build` resolves the block into `Built.Environment.Lens`, and `Environment.LensChain(frame)` returns a compiled `*postfx.Chain` and per-effect `[]core.Uniforms` containing only the enabled passes in a fixed order (distortion, chromatic aberration, vignette, grain), or `(nil, nil)` when `lens` is absent or all passes are disabled. As with `Environment.Antialiasing`, the caller owns the render target: draw the `scenemodel.Renderer` output through the chain with `postfx.View` on the GPU, or read the frame back and call `Chain.Reference` for deterministic headless renders with `frame` driving the grain's `Frame` uniform, reduced modulo 2^24 so the grain keeps moving past the largest frame a float32 uniform counts exactly ([postfx](postfx.md#lens-distortion-chromatic-aberration-and-film-grain)).

## Terrain objects

A 3D scene object in a `version: 4` scene may name a relative `.terrain.yaml` or `.terrain.yml` file with `terrain` (exclusive with `mesh`, `model`, and `gridMap`):

```yaml
version: 4
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/island.terrain.yaml
        components:
          collider3d:
            version: 1
            shape: heightfield
```

- **Runtime building and rendering (`scenemodel`)**: `scenemodel.Build` loads the terrain with `world3d.LoadTerrainFS` and `render3d.TerrainMaterialFromDoc` (through `scenemodel.TerrainResolver`, implemented by `scenemodel.Assets`), builds a chunked `world3d.TerrainLOD`, scatters any embedded `foliage` layers into `world3d.FoliageField`s, and exposes the result in `Built.Terrains`. `scenemodel.Renderer` draws visible stitched terrain chunks each frame with `render3d.GPUTerrainMaterial` (splat blending, height blending, triplanar projection, scene lights, shadows, fog, and tone mapping on both full and `NoGPUCompute` profiles) and draws visible foliage layers through instanced `render3d.InstanceBuffer` draws.
- **Shared heightfield physics**: `scenemodel.Assets` also implements `sceneformat.TerrainResolver`, and a `heightfield` `collider3d` on a terrain object defaults its `terrain` path to `ObjectDoc.Terrain`, so visual chunks and physics collision share the same `*world3d.Heightmap`.
- **Editor 3D GPU viewport**: the editor draws scene terrain objects through `scenemodel.Renderer`; selecting a terrain object binds the terrain brushes to it and updates modified chunks, splat maps, and foliage live in the GPU viewport after each dab, undo, or redo without reopening the scene.
- **Validation and refactoring**: `game check` validates scene `terrain` references (including overrides) and the referenced terrain's assets, and `game mv` rewrites scene `terrain` paths when moving terrain files.

## Scene-authored 3D objects

Scene objects can carry `decal`, `particles3d`, `label3d`, `sprite3d` and `path3d` records. Validation checks project-relative asset paths, finite non-negative sizes and ranges, positive sprite frame grids, sprite ranges and direction bands that fit the grid, supported billboard modes, label `align` and `fit` values and at least two finite path points. Paths use explicit points with in/out handles and tilt, while labels and sprites keep their texture/font paths and billboard settings in text for deterministic tooling. `scenemodel` builds and draws `decal` records ([Scene decals](scenemodel.md#scene-decals)), `particles3d` emitters, and `label3d` and `sprite3d` records ([Scene labels and sprites](scenemodel.md#scene-labels-and-sprites)); `path3d` curves are not drawn by themselves. To draw a `path3d` curve, sweep a CSG `shape: tube` or a `shape: polygon` with `mode: path` along it (see [CSG](world3d.md)).

`particles3d` objects build and render at run time. Each `particles3d` record sets exactly one of `file` (a single `*.particles3d.yaml` emitter loaded through a `Particles3DResolver` such as `scenemodel.Assets`, exposed on `Built.Emitters3D` / `Built.Emitter3D`) and `effect` (a composite `*.effect.yaml` loaded through an `EffectResolver` with optional per-object `params`, exposed on `Built.Effects3D` / `Built.Effect3D`). `autostart` controls whether it emits immediately. Call `Built.StepParticles`, `StartEmitter`, `StopEmitter`, `ClearEmitter` and `StopAndClearEmitter` from a game loop, or `SeekParticles` with a fixed step for deterministic offline poses: a seek resets every emitter and effect to its `autostart` state, and starting a stopped emitter restarts its scheduled `bursts` from that moment. Each step and draw follows the object's world transform, keeping any config `position` and effect slot offsets relative to the node and composing node rotation with the file's `rotation`. `scenemodel.Renderer` draws visible live emitters and effect slots in the transparent stage after alpha-blended parts and foliage, depth-tested against opaque geometry without depth writes, honoring `alpha` (depth-sorted back to front within each emitter and ordered across emitters by camera depth with stable document-order ties), `additive` and `premultiplied` blends, flipbook frames, instanced mesh draw passes (`drawPasses` with `kind: mesh`, single `meshPath` or optionally weighted `meshPaths` variants lit by the scene's `LightRig` or unlit via the pass material), and 3D `trail` ribbons and tubes (`mode: ribbon` or `tube`), counting billboard, mesh instance/triangle and trail vertex totals in `RenderStats`. Material base-color textures remain sRGB-decoded even when `RendererOptions.LinearOutput` renders into a linear HDR target.

`game check` parses every `*.particles3d.yaml` file a scene object or override names, loading the model a `mesh` shape's `meshPath` names from the project root, and reports a malformed or missing file or model at its `particles3d.file` line. Moving the file with `game mv` or in the editor rewrites `particles3d.file` in scenes, prefabs, overrides and nested objects, including scenes open in the editor.

## On-screen visibility notifier (`VisibleOnScreenNotifier3D`)

`VisibleOnScreenNotifier3D` tracks whether a 3D `Node`'s world-space bounding box (either its `LocalBounds` or an explicit `LocalBounds` override) is visible to any of the cameras passed to `Update(cams ...*Camera)` (or to a custom view-projection matrix via `UpdateView`). Optional `BeginDistance` / `EndDistance` restrict visibility by camera distance, and `Margin` adds a one-directional hysteresis band when exiting so an object near a frustum edge does not flap. State commits before `OnEnter` / `OnExit` fire, so re-entrant callbacks observe consistent state without double-firing, and steady-state `Update` allocates zero heap memory.

## Virtual cameras and Director

`game/camera` adds Cinemachine-style virtual cameras (`*camera.VirtualCamera`) coordinated by a `camera.Director` that writes one final pose per step into `*scene3d.Camera`:

- **Priority arbitration & Solo**: register cameras with `dir.Add(vcam, priority)` and change priorities dynamically with `SetPriority`, `SetEnabled`, or `Solo(vcam)` (`Active()` reports the current winner; `NextActive` picks the next-highest fallback). Ties break deterministically by `Add` order.
- **Interruptible blends**: configure `Director.DefaultBlend` and per-pair overrides via `SetBlendOverride` / `SetBlendOverrideByName` using `BlendCut`, `BlendLinear`, `BlendSmooth`, `BlendEaseIn`, `BlendEaseOut`, `BlendEaseInOut`, any `resource.Interp`, or a `camera.BlendCurve` such as a `*resource.Curve`. Interrupting a transition mid-blend immediately starts a new blend from the camera's current blended pose with zero jump.
- **3D virtual camera kinds**: wrap `scene3d` controllers (`NewOrbit3D`, `NewFPS3D`, `NewThirdPerson3D`), fixed/look-at mounts (`NewFixed3D`, `NewLookAt3D`), spline dollies (`NewDolly3D` over `math3d.Curve3D` or `camera.NewPath3D` with tangent/look-at/fixed orientation and optional target tracking), multi-target framing (`NewGroup3D` using `GroupFrameDistance`, `GroupFrameFOV`, or `GroupFrameBoth` with per-target weights and radii), or custom functions (`NewFunc3D`).
- **3D confiners**: clamp or smooth-damped-clamp the camera inside a `Confiner3D` built from an axis-aligned box (`NewBoxConfiner3D`), oriented box (`NewOrientedBoxConfiner3D`), or convex plane/point hull (`NewConvexConfiner3D` / `NewConvexHullConfiner3D`).
- **Post-blend impulses & reduced motion**: trigger additive, deterministically seeded noise hits with `dir.Impulse(source, strength)` (optionally attenuated by distance via `ImpulseSource.HasPosition` and `MaxDistance`). Impulses apply after blending and scale automatically via `Director.Assist` (`a11y.Assist`), `Director.Scope` (`core.Scope.Env().ReduceMotion()`), or `Director.ReduceMotion` / `ReducedMotionImpulseScale`.
- **Scene components & cutscenes**: author `"vcam"` and `"vcam_trigger"` components in `.scene.yaml` (`BuiltScene.BuildVCamDirector`), where a vcam's `confiner` object holds the camera inside its scaled box, the hull of its `path3d` points, or the hull of its convex `collider3d` or `trigger3d`, and attach `cutscene.TimelineTarget.Director` so cutscene timelines hand back control seamlessly.

```go
cam3d := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3, Z: 8}, math3d.DegToRad(55), 16.0/9.0, 0.1, 200)
dir3d := camera.NewDirector3D(cam3d)
dir3d.DefaultBlend = camera.BlendDef{Duration: 400 * time.Millisecond, Style: camera.BlendEaseInOut}
dir3d.Confiner3D = camera.NewBoxConfiner3D(math3d.AABB{
	Min: math3d.Vec3{X: -12, Y: 1, Z: -12},
	Max: math3d.Vec3{X: 12, Y: 12, Z: 12},
})

heroOrbit := scene3d.NewOrbitController(math3d.Vec3{X: -2, Y: 1, Z: 1.5}, 5.5)
vOrbit := camera.NewOrbit3D("orbit", heroOrbit)
vArena := camera.NewGroup3D("arena_group",
	camera.GroupTarget3D{Pos: math3d.Vec3{X: -2, Y: 1, Z: 1.5}, Weight: 1, Radius: 1},
	camera.GroupTarget3D{Pos: math3d.Vec3{X: 3, Y: 1, Z: -2}, Weight: 1, Radius: 1},
)
dir3d.Add(vOrbit, 10)
dir3d.Add(vArena, 5)
dir3d.Snap()

// Switch to arena framing and add a decaying impact shake:
dir3d.SetPriority(vArena, 20)
hitSrc := &camera.ImpulseSource{Profile: camera.DefaultImpulseProfile(), Seed: 7}
dir3d.Impulse(hitSrc, 0.6)
dir3d.Step(16 * time.Millisecond)
```

![3D Orbit camera before switching to arena Group framing](../../screenshots/virtual-cameras/action3d-before.png)

![3D Director blended to arena Group camera inside Confiner3D](../../screenshots/virtual-cameras/action3d-after.png)
