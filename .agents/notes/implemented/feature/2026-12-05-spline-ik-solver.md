# Agent Note: Spline IK solver

Status: implemented

## Problem

The animation package only offered point-target IK solvers, so callers could not fit a chain to an authored 3D path.

## Decision

`anim3d.SolveSplineIK` accepts the arc-length subset of `math3d.Curve3D`, places the root at a requested distance, and bisects each next arc distance until its chord matches the original bone length. Open curves continue along their end tangent and closed curves wrap distances.

## Alternatives considered

FABRIK can approximate a curve fit but needs extra constraints and does not provide deterministic arc-length placement. The direct arc-length bisection keeps the solver small and preserves each segment length.

## Consequences

Any timeline or scene integration can reuse one deterministic solver. Roll and tilt are left to the caller because the solver returns positions only.
