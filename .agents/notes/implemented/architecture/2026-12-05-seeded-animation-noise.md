# Agent Note: Seeded animation-track noise

Status: implemented

## Problem

Numeric animation tracks only interpolate authored keys. Headless timeline rendering seeks frames independently, so procedural motion must be a pure function of clip time to remain deterministic.

## Decision

Add an optional `noise` block to numeric `keys` tracks. Evaluation uses the existing seeded `random.Noise` FBM2D generator with clip time multiplied by frequency, amplitude scaling, and an explicit one-octave interpretation for `octaves: 0`. Validation rejects non-finite or non-positive amplitude and frequency, octave counts outside 0 through 8, and noise on non-numeric tracks.

## Consequences

Animation samples and direct track evaluation now include deterministic noise while frame and color tracks remain unchanged. Looping clips repeat noise after `ClipTime`, so authors should account for a possible seam discontinuity. Cloning an animation deep-copies the noise settings.

## Alternatives considered

Stateful camera shake and delta-time noise were rejected because seek order would change rendered output. Noise on frame and color tracks was rejected because those values do not support numeric offsets.
