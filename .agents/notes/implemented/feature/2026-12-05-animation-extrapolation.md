# Agent Note: Per-track animation extrapolation

Status: implemented

## Problem

Numeric resource keys stopped at their first and last values, so a short cycle could not repeat inside a longer animation and ongoing motion required duplicated keys.

## Decision

`resource.Track` and `resource.Curve` carry an optional `extrapolate` mode. Numeric evaluation supports constant, linear, cycle, cycleOffset and pingPong continuation while frame and color tracks retain endpoint behavior. Animation clip time still wraps first, then each numeric track applies its own mode.

## Alternatives considered

Keeping whole-animation looping was insufficient because tracks with different periods could not share a clip. Copying keys into each cycle increased file size and made edits error-prone.

## Consequences

Authors can express repeating and unbounded numeric motion in compact YAML. Existing files keep constant endpoint behavior. The evaluator adds deterministic modulo and end-slope calculations, and invalid modes or non-numeric track usage are rejected during validation.
