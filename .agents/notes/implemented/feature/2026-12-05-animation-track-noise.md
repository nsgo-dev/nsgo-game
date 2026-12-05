# Agent Note: Seeded animation track noise

Status: implemented

## Problem

Numeric animation tracks only interpolate authored keys, so procedural motion requires large hand-authored key sets and is difficult to sample deterministically.

## Decision

Numeric `resource.Track` values accept an optional `TrackNoise` block. The evaluator adds seeded FBM simplex noise at clip time to the keyed value. Amplitude and frequency are finite and positive, octaves range from zero through eight, and zero explicitly maps to one octave. Frame and color tracks reject noise.

## Alternatives considered

Adding noise in the cutscene player was rejected because `resource.Animation.Sample` and `Track.Eval` are both public evaluation paths and must agree.

In `animclip.Player`, adding noise on top of the per-segment key tweens was rejected: a segment tween only runs between its two keys, so the noise would freeze before the first key and after the last, and the player would disagree with `Animation.Sample`. A noisy track instead compiles to one tween over the whole clip whose setter evaluates `Track.Eval` at the clip time.

Building the generator in `Validate` was rejected because code that constructs animations without validating them, and code that edits `Seed` afterwards, would sample a missing or stale generator.

## Consequences

Animation sampling remains a pure function of clip time and authored settings, including under random seek order. Noise is evaluated through the shared deterministic `pkg/random` generator. `TrackNoise` caches the immutable `random.Noise` in an unexported atomic pointer the first time it samples, and rebuilds it when the cached generator's seed no longer matches `Seed`, so the permutation tables are built once per track rather than per sample. YAML and the JSON Schema ignore the unexported field, and `Clone` gives the copy a fresh empty cache. Because the cache holds an atomic value, a `TrackNoise` must not be copied by value; tracks hold it by pointer.
