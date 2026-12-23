# Agent Note: Read a Shape3D's kind and ring inner radius through accessors

Status: implemented

## Problem

`particles.Shape3D` already had readers for its sizes (`Radius`, `Angle`, `Width`, `Height`, `Depth`, `ConeLength`, `ArcAngle`, `ThicknessValue`) and point and mesh data, but not for its kind or for the inner radius `RingThick3D` sets. Tools that translate an `Emitter3DConfig` into another engine's emission shape (Godot `ParticleProcessMaterial`, Unity `ShapeModule`) could only get the kind as the string from `Shape3D.String`, and had to marshal the config with `MarshalConfig3DJSON` and decode the private `shape3DDoc` layout to tell a `Ring3D` circumference from a `RingThick3D` annulus or disc (#4114).

## Decision

- **The kind type is exported in place**: `shape3DKind` and its constants become `Shape3DKind` and `Shape3DPoint` … `Shape3DMesh` with unchanged values and order, and the rest of the package uses them directly. `Shape3DKind.String` returns the same canonical names `shape3DToDoc` writes as `kind`, and `Shape3D.String` delegates to it. `Kind()` returns it.
- **`InnerRadius` returns `(inner, ok)`**: `RingThick3D(r, 0)` fills a disc while `Ring3D(r)` emits on the circumference, so a lone `0` cannot tell them apart. `ok` mirrors the format, which writes `innerRadius` only for a `RingThick3D` shape. The value is returned as given, not clamped to `[0, radius]` as emission does.
- **No `Size() math3d.Vec3`**: the issue proposed it, but `Width`, `Height` and `Depth` landed on main for the same purpose first, matching the 2D `Shape`; a second reader for the same fields would add nothing.

## Alternatives considered

- **Exported aliases beside the unexported constants**: leaves the internal code untouched, but every kind has two names and a reader cannot tell which one the switch statements mean. The rename is mechanical and confined to `pkg/particles`.
- **`InnerRadius` returning the radius for a `Ring3D`**: a circumference ring behaves like an annulus whose inner radius equals its radius, so one `float32` would be enough for emission, but `RingThick3D(r, r)` and `Ring3D(r)` save differently and an exporter could not reproduce the source file.

## Consequences

- **Benefits**: exporters, editors and tests read every constructor's parameters directly and stay correct if the serialized layout changes. The API is additive, so `tools/apidiffcheck` sees no break.
- **Costs**: `Shape3DKind` values are now public, so reordering or renumbering them is a breaking change; new kinds must be appended.
- **Verification**: `TestShape3DAccessorsRoundTrip` in `pkg/particles/format3d_test.go` reads every constructor (including the zero value, `RingThick3D` annulus and disc, `PointCloud3D`, `PointCacheShape3D` and the three mesh constructors) through the accessors before and after a `MarshalConfig3DJSON`/`UnmarshalConfig3DJSONWith` round trip (with a mesh resolver), and checks that the serialized `kind` equals `Shape3DKind.String`; mesh shapes without a `meshPath`, which the format refuses to save, are checked only as constructed. `TestShape3DPointAccessorsReturnCopies` checks that the point slices are copies.
- **Related**: [particles3d features](2026-12-02-particles3d-features.md) keeps `Shape3D` comparable by storing points and mesh data behind pointers; the accessors do not change that.
