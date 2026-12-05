# Agent Note: Procedural base color textures in material files

Status: implemented

## Problem

A material file could only name its base color texture as an image path. An agent that writes a scene as text and renders it headlessly has no way to paint or download an image for every surface, so a checker floor or a noisy stone wall meant writing a PNG encoder in a side script and committing binary files beside the YAML. The look should be described in the material file itself, reviewable as text and reproducible from the same seed (#3219).

## Decision

`resource.Material.Procedural` is an optional `resource.ProceduralTexture` with `kind` (`checker`, `gradient` or `noise`), `size`, `scale`, `colors`, `seed`, `octaves` and `direction`. `ProceduralTexture.Validate` checks the kind, that `size` is a power of two from 16 through 2048, that a checker `scale` is a whole number dividing `size` and a noise `scale` is finite and above 0, two colors for checker and two through eight for the others, and that `scale`, `seed`, `octaves` and `direction` are set only for the kinds they apply to. `Material.Validate` refuses `procedural` together with `texture` (field `procedural`) or `shader` (through the shader material's built-in field list). `Resolved` fills the defaults, so the format, the generator and the cache agree on one set. The schema stays version 1: the field is optional and no existing field changes meaning, as with [material file maps](../architecture/2026-11-29-material-file-maps-1384.md).

`pkg/proctex.Generate` turns a spec into an `*image.NRGBA`, and its output is byte-identical on every platform:

- Every float64 product is wrapped in an explicit `float64(...)` conversion, so the compiler cannot fuse it into an FMA on arm64, the way `pkg/random`'s noise is written.
- The sRGB decode table is computed with a fixed 40-step Newton iteration for the fifth root instead of `math.Pow`, whose pure Go code may itself be fused differently per architecture; only `math.Sqrt` and `math.Floor`, which IEEE-754 rounds exactly, are used. The encode back to 8 bits is a nearest search in that table, so an exact stop color survives the round trip.
- Gradient and noise blend neighboring stops in linear light; alpha blends straight.
- Noise is `random.NewNoise(seed).FBM2D`, made tileable by blending four samples one period apart, weighted by the pixel's position, and divided by the root of the summed squared weights so the middle keeps the edges' contrast. The samples are shifted off the integer lattice lines (`latticeOffsetX`, `latticeOffsetY`): sampled on them, the wrap edges stepped measurably faster than other columns, and `texseam.Check` failed for some seeds.
- Radial gradients measure distance from the texture center to pixel centers, normalized by half the size and clamped to 1.

`scenemodel` generates the texture in `builder.materialFromFile`. `fileTexKey` has a `procedural` field holding the canonical form of the resolved spec (`proceduralKey`), with colors written as `#rrggbbaa`, so specs that differ only in defaults or color notation share a key. The key goes through the same `materialTexture` cache as file textures, in the builder or in `Assets`; the cache takes a load function, which reads the image for a path key and calls `proctex.Generate` with the material's spec for a procedural one, so the key never has to be decoded back into a spec. The texture gets the material's sampler and mipmap setup from `materialSampler`, so `filter` and `repeat` apply as they do to image textures.

## Alternatives considered

- **A custom WGSL shader per pattern** — no CPU texture at all, but `scenemodel` does not draw material-file shaders yet, and a shader pattern could not be cached, sampled with mipmaps or checked with `texseam`.
- **`math.Pow` for the sRGB curve** — shorter and exact to the last bit on one machine, but Go does not promise the same bits on arm64 and amd64 for code that may be contracted, and the pinned SHA-256 per kind would then fail on one CI architecture.
- **Mixing stops in sRGB** — what the first draft did and simpler, but a red to blue gradient then darkens in the middle (128 instead of 188 per channel), unlike every DCC tool's ramp.
- **Encoding the spec as JSON in the key and decoding it in `loadFileTexture`** — keeps the loader's signature, but makes `scenemodel` a JSON decoder that `internal/repocheck`'s formats check expects to document a file format, for a string that never leaves the process.
- **Keying the cache by the raw spec** — no normalization code, but `size: 256` and an unset size, or `#fff` and `#ffffff`, would generate and upload the same texture twice.

## Consequences

- **Benefits**: a scene can be written and rendered from text alone for checker, gradient and noise surfaces; the generated pixels are pinned by hash in `pkg/proctex/proctex_test.go`, which passes on arm64 and amd64 alike.
- **Costs and known limits**: only the base color texture can be procedural; normal and roughness maps derived through `texseam.Normal` and `texseam.Roughness`, and further kinds such as voronoi, wave and brick, are follow-ups. Generation runs on the CPU at build time, about four FBM evaluations per pixel per octave, so a 2048 pixel noise with eight octaves takes noticeably longer to build than the default 256 pixels with four. Changing the generator's arithmetic changes every pinned hash and every scene's look, so it needs a deliberate update of the test hashes.

## Verification

- `go tool nsgo test ./pkg/proctex/ ./pkg/resource/ ./pkg/scenemodel/`: hashes, checker cells, gradient endpoints and the linear midpoint, `texseam.Check` on tiled noise, the validation table, the round trip, the clone, and `scenemodel` setting and sharing the texture with `filter` and `repeat`.
- `GOARCH=amd64 go test ./pkg/proctex/` on an Apple silicon machine runs the amd64 build under Rosetta and gives the same hashes.
