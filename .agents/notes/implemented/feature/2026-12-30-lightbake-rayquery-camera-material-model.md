# Agent Note: Whole Material Model in the RayQuery Camera Path Tracer

Status: implemented

## Problem

The full GPU path tracer of [the first version](2026-12-23-lightbake-gpu-camera-pathtracer-4843.md) drew only plain metallic-roughness materials, so almost no real scene reached it. One glass sphere, normal map, light with a radius or object that casts no shadow sent the whole render to the wavefront path, which shades on the CPU and pays a round trip per bounce. A room of 13 objects at 640x480 with 64 samples and 8 bounces took 63 s of wall time and 192 CPU seconds there, against 24 to 48 s and 79 to 93 CPU seconds with no device at all, and 2.7 to 4.2 s in Cycles on the same GPU (nsgo-dev/headless-kiln#3586).

## Decision

`rayquery_camera_wgsl.go` holds the camera shader and `rayquery_camera.go` its data, gate and dispatches; `rayquery.go` keeps what bakes and the wavefront path share, and the camera uses the bake shader's code for lights with a radius or a narrowed spread.

- **The shader follows the CPU path tracer function by function**: normal maps with the microfacet correction, clearcoat, sheen, anisotropy, specular strength and tint, thin films, rough and thin transmission with absorption, diffuse subsurface, blended and cut-out surfaces, second UVs and UV transforms, the thin lens with its blades, adaptive sampling, and objects hidden from some kinds of rays. The tests hold the mean of every feature to the CPU's.
- **Features are constants of the shader** (`rqCameraFeatures` to `CAM_*`), so a scene compiles and pays only for what it uses. A combination new to the machine takes Metal 1 to 2.7 s to compile once, and 15 to 50 ms from its cache afterwards; [its compile time on AMD](../architecture/2027-01-02-rayquery-camera-shader-compile-time-5332.md) decides how the shader is laid out.
- **Ray visibility is the instance mask**: each kind of ray has a bit, so hidden objects cost no traversal and no any-hit loop.
- **A dispatch is sized by time**: the first is small, and the next ones aim at 120 ms from the measured rate. A GPU that one dispatch holds for about two seconds is reset by other systems, and the desktop stutters long before that.
- **`rayQueryCameraFallbackReason` names what the shader lacks**, and `CameraImage.FallbackReason` returns it. `CameraRenderOptions.HardwareWholePaths` keeps such a scene off the device altogether, as the wavefront path was slower than the CPU on the scene above.
- **Host-only work waits until the host needs it**: the BVH is built and textures are decoded to linear floats only when the CPU traces or shades, and texture bytes go to the device as they are, packed in parallel. A character with large PNG textures spent about 6 s there before its first sample, and spends about 2.5 s on a busy machine now.

## Alternatives considered

- **Keep the gate and speed up the wavefront path**: its cost is the CPU's shading plus a round trip per bounce, so it cannot beat the CPU by much, let alone a renderer that shades on the GPU. The first version chose it to avoid duplicating the lobes in WGSL; the measurements above reverse that.
- **Remove the wavefront path**: scenes that are slow to trace and cheap to shade can still gain from it, and callers that do not set `HardwareWholePaths` keep their results.
- **One shader with every feature, branching on the material**: it compiles once per machine, but plain scenes would run 1.7 times slower (0.61 s against 0.36 s for 64 samples of the room).
- **Compile the shader without the missing feature and draw the scene anyway**: the picture would be silently wrong.

## Consequences

- The room renders in 0.92 to 1.16 s of wall time and 0.2 CPU seconds, with the same noise as the CPU path tracer at the same sample count.
- The camera shader is a second implementation of the material model, so a change to a lobe in `camera.go` or `bsdf` code needs the same change in WGSL; the comparison tests fail when only one side changes.
- The device's random numbers differ from the CPU's, so an eligible scene gives a different but equally noisy picture for the same seed. Recording any pass keeps the CPU's samples.
- Comparing the two found that `seenEmitters` left out lights with a radius, so an object with any ray flag, for example `castShadow: off`, lost their reflections on the CPU. It counts them now.
