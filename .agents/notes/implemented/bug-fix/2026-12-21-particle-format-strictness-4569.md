# Agent Note: Particle definition loaders agree with yaml.v3, name field paths, and save what they load

Status: implemented

## Problem

An audit of `pkg/particles` found seven places where the 2D and 3D definition formats broke the project's format rules (#4569):

1. `unmarshalConfigJSON` decoded with `json.Unmarshal`, silently dropping unknown keys, and `unmarshalConfig3DJSON` ignored data after the first JSON value.
2. `UnmarshalConfigYAML` returns `tryUnmarshalConfigYAMLFast`'s result whenever that hand-written scanner succeeds. The scanner read `010` as decimal 10, while yaml.v3 reads it as octal 8, so a value changed with an unrelated key that sends the file down the yaml.v3 path (`blend`).
3. The same scanner accepted children of `shape`, `collision`, curve stops, burst items and sub-emitter rules at any indent deeper than the parent, which yaml.v3 refuses.
4. 2D definitions loaded sub-emitters 8 levels deep, but `Emitter` fires them only while `subDepth < maxSubEmitterDepth` (4).
5. `config3DFromDoc` and its helpers reported bare field names (`colliders`, `subEmitters`) with no index or parent, so errors in nested sub-emitters and effect `emitters3d` pointed at the wrong line.
6. `MarshalEffectYAML` writes a nonzero placeholder into each bound field so the marshalled document carries a node to replace. A flipbook with only `columns: 1` was not written at all, and a placeholder `innerRadius` of 1 on a ring with radius 0 (or `stretchMin` of 1 above `stretchMax` 0.5) failed validation, so effects that loaded could not be saved.
7. 3D colliders and attractors accepted an `sdf`, `heightGrid` or `vectorField` payload their kind never reads.

## Decision

- **Strict JSON**: both JSON loaders decode with `DisallowUnknownFields` and call `refuseTrailingJSON` (`pkg/particles/format.go`), which reports the line and column of the first non-space byte after the value.
- **The fast YAML decoder only reads what yaml.v3 reads the same way**:
  - `tryUnmarshalConfigYAMLFast` declines any input with a byte outside printable ASCII, since yaml.v3 refuses control characters even in comments and handles non-ASCII text itself.
  - `parseFastInt`, `parseFastUint64` and `parseFastFloat32` decline a leading zero followed by a digit (`hasLeadingZero`); `parseFastFloat32` also declines underscores and anything but `[0-9+-.eE]`, and parses a float64 then narrows it, as yaml.v3 does for a float32 field.
  - Every nested loop fixes its children's indent: `shape` and `collision` on their first child, sequence items on the column of the key after `- ` (`itemFirstKey`).
  - `format_fast_test.go` runs seeds and their indent and leading-zero variants through both decoders and fails when the fast one accepts something yaml.v3 refuses or reads differently; `FuzzConfigYAMLFastDecoderAgreesWithYAMLv3` extends it.
- **One sub-emitter depth**: `maxConfigSubDepth` is `maxSubEmitterDepth`. Loading and saving refuse sub-emitters in a definition already 4 levels deep (`subEmitterDepthError`, field `...config.subEmitters`), so every level that loads fires.
- **3D field paths**: `config3DFromDoc`, `config3DToDoc` and the collider, attractor, trail, flipbook, turbulence and grid validators take the field path `at`, as 2D `configFromDoc` does. `UnmarshalEffectYAML` passes `emitters3d[i].config`, and `MarshalEffectYAML` the same path for save errors. Collider and attractor checks report the item (`colliders[1]`), whose problem text names the field.
- **Effect save keeps what loaded**:
  - `configToDoc` writes `flipbook` whenever columns, rows, fps or offset is nonzero, even when the flipbook is inactive, so it saves as it loaded and a bound field has a node.
  - `placeholderBindings` sets placeholders for `innerRadius`, `stretchMin` and `stretchMax` after the others, and picks values inside their partner field's bound (`stretchMin` at most `stretchMax`, `innerRadius` half a radius below 1).
  - A ring or circle with radius 0 admits no nonzero `innerRadius`, so its placeholder stays 0 and `replaceNodeValue` appends the missing last key to its mapping.
- **Payload matches kind**: `collider3DToDoc` refuses `sdf` unless the kind is `sdf` and `heightGrid` unless it is `heightfield`; `attractor3DToDoc` refuses `vectorField` unless the kind is `vectorField`. Both run on load and save. Runtime hooks (`SDFFunc`, `HeightField`, `Raycast`, `VectorFieldFn`) are not serialized and stay unchecked.

## Alternatives considered

- **Drop the fast YAML decoder**: it would remove every divergence at once, but it was added as a load-time optimization (`BenchmarkUnmarshalConfigYAML`); declining the rare forms keeps the speed for common definitions and lets the differential test prove agreement.
- **Raise the runtime sub-emitter depth to 8**: the runtime cap bounds work per particle death and is shared with 3D (`maxSubEmitterDepth3D`); lowering the loader limit keeps one cap for both dimensions and both directions.
- **Refuse binding `innerRadius` on a shape with radius 0 at load**: it would match the save side, but such files already load, and the runtime applies bound values without cross-field checks; appending the key saves them unchanged instead.
- **Raise `radius` together with the `innerRadius` placeholder**: it keeps the placeholder valid but writes a `radius` the file never had, so the effect would not round-trip.

## Consequences

- **Benefits**: the same definition loads to the same `Config` whatever path it takes; 2D JSON typos are reported; 3D errors point at the right line; effects the editor opens can be saved.
- **Costs**: a few hand-written definitions with leading-zero numbers, tabs or non-ASCII text now take the slower yaml.v3 path. 2D definitions and in-code `Config` values with sub-emitters 5 to 8 levels deep, which never fired those levels, are now refused on load and save. A `replaceNodeValue` key appended for a radius-0 shape sits at the end of its mapping.
