# Agent Note: Game-specific numeric params on ability.Def

Status: implemented

## Problem

`ability.Parse` decodes YAML with `dec.KnownFields(true)` and rejects unknown keys, while `ability.Def` previously had no extension slot for game-specific numeric tuning (base power, heal amount, scaling coefficients, threat multipliers, rank curves). Games had to split one ability across multiple data files or hardcode tuning numbers in Go (#3908).

## Decision

`ability.Def` adds an optional `Params map[string]float64` field (`json:"params,omitempty" yaml:"params,omitempty"`) supported in both version 1 and version 2 ability sets without weakening `KnownFields(true)` for any other key.

- **Validation and normalization**: `Validate` enforces at most `MaxParams` (256) entries, checks each key with `checkName` (1 to `MaxNameLength` bytes of ASCII letters, digits, `_`, `-` and `.`), and requires every value to be a finite `float64` (rejecting `NaN`, `+Inf`, and `-Inf`), iterating keys in sorted order so `*loaderr.Error` paths and messages are deterministic. `parseSet` normalizes empty `params: {}` maps to `nil` so `Encode` (`omitempty`) round-trips losslessly, and `yamlzero` normalizes negative zero `-0.0` to `0` on parse and encode without mutating caller maps.
- **Clone and JSON/YAML serialization**: `Def.Clone` and `Set.Clone` deep-copy all reference fields including `Params`, slices, and `*tags.QueryDoc` trees. `Set`, `Def`, `Cost`, and `EffectRef` carry matching `json` and `yaml` struct tags so `Params` round-trips cleanly through both `ability.Parse`/`Encode` and `encoding/json`.
- **Caster isolation and lookup**: `NewCaster` clones `Def.Params` into each internal slot so post-construction mutations to `Set` never affect a running `Caster`. `Def.Param`, `Caster.Param`, and `Caster.Params` expose zero-allocation single-key lookup and defensive map copies without touching `Caster.Update`'s zero-allocation hot path.

## Alternatives considered

- **Use `map[string]any` with typed accessors**: supports strings, booleans, and nested structures, but introduces ambiguous YAML scalar typing (e.g. `int` vs `float64`), recursive validation/clone/equality complexity, and non-deterministic coercion when round-tripping YAML and JSON. Keeping `Def.Params` typed as `map[string]float64` matches `ability.Cost.Amount`, keeps validation simple and strict, and covers numeric tuning directly.
- **Disable `KnownFields(true)` or add a cross-package top-level `extensions:` section across `pkg/stats` and other strict loaders**: disabling `KnownFields` violates the repository's strict-YAML contract and hides typos; a cross-package top-level `extensions:` convention (discussed in #3908's comments for `pkg/stats`) addresses file-level sections across multiple packages and remains orthogonal to per-ability numeric parameters on `ability.Def`.

## Consequences

- **Benefits**: Games keep per-ability numeric tuning beside cooldowns, costs, tags, and effects in a single strict YAML file; existing v1 and v2 files without `params` parse and encode byte-for-byte unchanged; `Def.Clone`, `Set.Clone`, and `Caster.Param`/`Params` prevent shared-map aliasing bugs while keeping `Caster.Update` allocation-free.
- **Costs**: `Params` accepts only finite `float64` values (non-numeric per-ability metadata is rejected at decode time) and adds `MaxParams` (256) as an explicit cap per ability.
- **Verification**: `go tool nsgo check ./pkg/ability`, `go tool nsgo test ./pkg/ability` (including `TestFormatConformance` on `testdata/hero_params.abilities.yaml` and `docs/public/{en,zh}/formats.md`), `go tool nsgo test ./internal/repocheck`, `go run ./tools/changelog check`, and `.agents/skills/write-notes-like-deepseek/scripts/verify-*.ts`.
