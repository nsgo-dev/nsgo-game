# Agent Note: Seeded animation track noise

Status: implemented

## Problem

Numeric animation tracks only interpolate authored keys, so procedural motion requires large hand-authored key sets and is difficult to sample deterministically.

## Decision

Numeric `resource.Track` values accept an optional `TrackNoise` block. The evaluator adds seeded FBM simplex noise at clip time to the keyed value. Amplitude and frequency are finite and positive, octaves range from zero through eight, and zero explicitly maps to one octave. Frame and color tracks reject noise.

## Alternatives considered

Adding noise in the cutscene player was rejected because `resource.Animation.Sample` and `Track.Eval` are both public evaluation paths and must agree.

## Consequences

Animation sampling remains a pure function of clip time and authored settings, including under random seek order. Noise is evaluated through the shared deterministic `pkg/random` generator. The implementation currently constructs the immutable generator per sample, which keeps the resource value copyable and preserves deterministic behavior at the cost of extra setup work.
