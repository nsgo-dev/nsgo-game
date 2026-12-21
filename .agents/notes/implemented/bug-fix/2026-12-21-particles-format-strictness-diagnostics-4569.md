# Agent Note: Strictness, decoder parity, 3D error paths, and bound effect saving in pkg/particles

Status: implemented

## Problem

An audit of `pkg/particles` (#4569) found seven format contract violations across the 2D, 3D, and effect YAML/JSON loaders and savers:

1. `UnmarshalConfigJSON` used plain `json.Unmarshal`, silently dropping unknown keys, while `UnmarshalConfig3DJSON` decoded once without checking for trailing tokens after the root value.
2. `tryUnmarshalConfigYAMLFast` parsed leading-zero scalars (such as `010`) as decimal whereas `yaml.v3` resolves them as octal, so adding an unrelated key that bypassed the fast path changed decoded values.
3. Several nested child loops in `tryUnmarshalConfigYAMLFast` (`shape`, `collision`, curve stops, bursts, and sub-emitter rules) accepted inconsistent indentation that `yaml.v3` rejects, and no differential test or fuzzer compared the two decoders.
4. 2D emitter definitions allowed sub-emitter nesting up to depth 8 while the 2D runtime only fires up to `maxSubEmitterDepth` (4), silently ignoring levels 5 through 8.
5. `config3DFromDoc`, its helpers, and `UnmarshalEffectYAML`'s 3D emitter branch reported bare field names without parent or index prefixes, causing `loaderr.Locate` to report the wrong line in nested 3D configs and multi-emitter effects.
6. `MarshalEffectYAML` injected nonzero placeholder values into `Config` before calling `configToDoc` / `config3DToDoc`, causing valid loaded effects to fail on save when a bound section was inactive (e.g. `flipbook` with `columns: 1`) or when the placeholder violated a cross-field constraint (e.g. `ring` with bound `innerRadius: 0` and omitted `radius`).
7. 3D collider and attractor loaders accepted `sdf`, `heightGrid`, and `vectorField` grids on kinds that ignore them.

## Decision

- **Strict JSON decoding**: Both `unmarshalConfigJSON` and `unmarshalConfig3DJSON` decode with `json.NewDecoder` + `DisallowUnknownFields()` and verify a follow-up `dec.Decode(&extra)` returns `io.EOF`, refusing unknown fields and trailing data with `*loaderr.Error`.
- **Fast YAML decoder parity**: `parseFastInt`, `parseFastUint64`, and `parseFastFloat32` decline leading-zero numeric forms (other than plain `0` and `0.<frac>`) and non-plain float syntax so `yaml.v3` resolves them consistently; `parseFastFloat32` uses `strconv.ParseFloat(..., 64)` converted to `float32` to match `yaml.v3`. Every nested loop (`shape`, `collision`, `parseFloatCurve`, `parseColorCurve`, `parseBursts`, `subEmitters`) locks subsequent keys to the exact column of the first child/key, and `skipIgnorable` / `peekLine` decline bare `\r` in comments and non-printable/non-ASCII bytes. `TestFastYAMLMatchesSlow` and `FuzzFastYAMLMatchesSlow` differentially assert that whenever `tryUnmarshalConfigYAMLFast` succeeds, `unmarshalConfigYAML` succeeds with an identical normalized `Config`.
- **Single 2D sub-emitter depth limit**: `format.go` removes `maxConfigSubDepth` and uses `maxSubEmitterDepth` (4) everywhere (including depth-5 rules that omit `config`), matching the runtime and 3D.
- **Full 3D field paths**: `config3DFromDoc`, `config3DToDoc`, and every helper (`collider3D*`, `attractor3D*`, `validateFlipbook3D`, `validateTurbulence3D`, `trail3D*`, sub-emitters, draw passes) thread `at string` via `loaderr.Join`, and `unmarshalEffectYAML` passes `emitters3d[i].config`.
- **Document-level binding placeholders**: `MarshalEffectYAML` validates and encodes the real `Config` / `Emitter3DConfig` via `configToDoc` / `config3DToDoc` first, then runs `placeholderDocBindings2D` / `placeholderDocBindings3D` on the resulting `*configDoc` / `*config3DDoc` to allocate omitted value-backed sections (`flipbook`, `turbulence`, `collision`, `position`, `direction`, `up`, `axis`, `gravity`, `rotation`—preserving `Flipbook2D` fields and identity `Rotation.W = 1`) and fill zero bound leaves before `yaml.Node` replacement. Pointer-backed `Trail` stays an error when nil.
- **3D kind-payload validation**: `collider3DToDoc` refuses `sdf` when `Kind != Collider3DSDF` and `heightGrid` when `Kind != Collider3DHeightField`; `attractor3DToDoc` refuses `vectorField` when `Kind != Attractor3DVectorField`. Omitting inline grids on `sdf`, `heightfield`, `raycast`, and `vectorField` stays valid for runtime hooks.

## Alternatives considered

- **Mutating `Config` placeholders to satisfy cross-field constraints (e.g. raising `shape.radius` alongside `shape.innerRadius`)**: rejected because raising an unbound sibling field (`radius`) writes a spurious key into the saved YAML that was not in the loaded effect, breaking round-trip fidelity. Validating the real config first and inserting placeholders on `*configDoc` / `*config3DDoc` avoids both false validation failures and spurious fields across all 2D and 3D sections.
- **Removing the fast YAML decoder altogether**: rejected because `tryUnmarshalConfigYAMLFast` is a hot-path optimization for canonical emitter files (`BenchmarkUnmarshalConfigYAML`); keeping it bounded by a differential fuzzer (`FuzzFastYAMLMatchesSlow`) preserves performance while guaranteeing `yaml.v3` parity.
- **Refusing inactive flipbook or radius-less ring bindings at load time**: rejected because those files are semantically valid effects whose parameters can be updated at runtime via `SetParam`.

## Consequences

- 2D and 3D JSON decoders enforce identical unknown-field and trailing-token rules, and the fast YAML path cannot diverge from `yaml.v3`.
- 2D definitions with sub-emitters nested beyond depth 4 fail at load/marshal rather than loading silently and doing nothing at runtime.
- 3D emitter and 3D effect diagnostics point editors and `game check` at exact nested field paths and lines, and mismatched 3D collider/attractor payloads fail fast with field paths.
- Every effect accepted by `UnmarshalEffectYAML` saves cleanly and round-trips deterministically through `MarshalEffectYAML` without injecting spurious unbound keys.
- Related notes checked during audit (`2026-11-28-particle-effect-files.md`, `2026-12-02-particles3d-features.md`, `2026-12-21-particles-2d-fields-batching.md`) describe higher-level feature designs and need no edits.
