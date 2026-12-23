# Agent Note: Planar reflection probes, sphere influence, and capture clip distances in scene files

Status: implemented

## Problem

Blender scenes imported into NSGo Game scene files (via Kiln) contain three light-probe kinds: sphere (cubemap reflection), plane (planar reflection), and volume (irradiance grid). Previously `sceneformat.ReflectionProbeDoc` only supported box-shaped cubemap probes with hardcoded capture clip distances, and scene files had no representation for planar reflection probes even though `render3d.PlanarReflectionPass` already existed.

## Decision

1. **Dedicated `ObjectDoc.PlanarReflectionProbe` (`PlanarReflectionProbeDoc`)**: Planar reflection probes are attached as a version-4 field `planarReflectionProbe` on `ObjectDoc` (and `ObjectOverride`), matching how `reflectionProbe` and `lightProbeGrid` are structured. The object's 3D world transform places and orients the mirror plane (local XZ plane with `+Y` normal, matching `PrimitiveMesh("plane")`), `size: [width, depth]` sets its local extents, `clipOffset` feeds `render3d.PlanarReflectionOptions.ClipBias`, and `resolutionScale`, `intensity`, `roughness`, `roughnessFade`, `fresnelPower`, `fresnelF0`, `tint`, `baseColor`, and `opacity` configure the `PlanarReflectionPass` and `ReflectorOptions`.
2. **`shape: box | sphere` and `clipNear` / `clipFar` on `ReflectionProbeDoc`**:
   - `shape` defaults to `"box"` when empty and is omitted on encode for backward compatibility.
   - `render3d.ReflectionProbe` gains `Shape ReflectionProbeShape` (`ReflectionProbeBox` / `ReflectionProbeSphere`). Sphere probes evaluate spherical/ellipsoidal `Influence` and `BoxVolume`, and use `SphereProjectDirection` (`sphere_project_dir` in `ProbeIBLWGSL`) when `BoxProjection` is enabled. `ProbeIBLUniform.Encode` encodes projection mode in the existing `probe0_min.w` / `probe1_min.w` float (`0` = off, `1` = box, `2` = sphere), keeping `ProbeIBLUniformSize` unchanged at 304 bytes.
   - `scenemodel.ReflectionProbe.WorldBounds` scales local half-extents by world scale column lengths for sphere probes so node rotation does not inflate the sphere radius.
   - `clipNear` (default `0.05`) and `clipFar` (default `200`) are validated (`clipNear > 0`, `clipFar > clipNear`) and wired into `scenemodel.BakeReflectionProbe` and `scenemodel.BakeReflectionProbeGPU` whenever `ProbeBakeOptions.Near`/`Far` are not explicitly overridden.
3. **Real-time planar reflection rendering in `scenemodel.Renderer`**:
   - `Renderer.RecordPlanarReflections` runs before the main pass (called automatically by `RecordScene`, `CaptureFrame`, and `ImageRenderer`), capturing all visible opaque scene items (including items culled from the main camera's frustum, skipping the reflector object itself) with `PlanarReflectionPass.CameraBuffer()` and flipped winding (`mirroredPipeline` XOR).
   - `Renderer.DrawPlanarReflections` draws the captured reflector quads via `PlanarReflectionPass.DrawReflector` immediately after `DrawOpaque` (called automatically by `Draw` and `RecordScene`).

## Alternatives considered

- **Tagged union on `ReflectionProbeDoc` (`kind: cubemap | planar`)**: Putting planar fields onto `ReflectionProbeDoc` would reuse one YAML key, but `size` is 3D `[w, h, d]` for cubemaps and 2D `[w, d]` for planes, and almost every other field (`cubemap`, `boxProjection`, `shape`, `clipNear`/`clipFar` vs `clipOffset`, `resolutionScale`, `fresnelPower`, `opacity`) would be mutually exclusive. Every other 3D feature on `ObjectDoc` uses its own typed field, so a dedicated `planarReflectionProbe` field keeps both the Go API and JSON schema strictly typed.
- **Expanding `ProbeIBLUniform` with extra vec4 fields for sphere projection**: Adding fields would change `ProbeIBLUniformSize` (304 bytes) and require updating custom shader layouts. Encoding `0` / `1` / `2` in the existing `probe0_min.w` / `probe1_min.w` float preserves exact binary and WGSL struct layout compatibility.

## Consequences

- Scene files can losslessly author, validate, merge, and render cubemap probes (box or sphere, with custom capture clip distances), planar reflection probes, and light probe grids.
- Scenes without planar reflection probes incur zero extra pipeline compilation or draw-upload work.
- `docs/public/schemas/scene.v4.json` and `merge_test.go` field counts are updated in lockstep.
