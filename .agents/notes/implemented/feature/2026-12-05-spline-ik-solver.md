# Agent Note: Spline IK solver

Status: implemented

## Problem

The animation package only offered point-target IK solvers (`SolveTwoBoneIK`, `SolveFABRIK`, `SolveCCD`), so a caller could not lay a chain of any length along an authored 3D curve, which is how tails, ropes, spines and snakes are rigged in Blender (#3262).

## Decision

`anim3d.SolveSplineIK(joints, curve, distance)` takes `SplineIKCurve`, the arc-length subset of `math3d.Curve3D` (`Length`, `PointAtDistance`, `TangentAtDistance`, `Closed`), so math3d curves and the cutscene's Path3D adapter satisfy it directly. Joint 0 sits at arc length `distance`; each next joint sits at the first arc length past the previous one whose chord from the previous joint equals the bone's rest length (Blender's chord fit), so bone lengths never change. Before the start or past the end of an open curve the curve continues as a straight line along its tangent there; a closed curve wraps.

The search for each joint starts at the previous arc length plus the bone length (a chord is never longer than its arc, so no earlier point can be a solution), marches forward in steps of at most a quarter bone (at least 1/256 of the curve, to bound the work) until the chord reaches the bone length, and bisects the last step. The first version bracketed with `[previous, previous + curve length]` and bisected without checking that the upper end's chord reached the bone; a bone longer than the curve, or an open curve whose end returns near its start, then converged on the upper end and shortened the bone silently. On a closed curve too small for a bone (no point of one loop is a bone length away), the joint is placed a bone length from the previous joint towards the farthest point found, off the curve, so the bone-length promise still holds.

## Alternatives considered

- FABRIK with the curve as a soft constraint: approximates the fit but needs extra constraints, is iterative, and gives no deterministic arc-length placement for sliding.
- Placing each joint at an arc length of exactly one bone past the previous one: simple, but on a bend the chord is shorter than the arc, so bones would shrink.
- Bisecting directly on `[previous, previous + bone + curve length]`: on a curve that loops back, the chord is not monotonic, so bisection can land on a later crossing than the first; marching first keeps the first crossing for any wiggle wider than one step.

## Verification

`go tool nsgo test ./pkg/anim3d` covers a straight line, bones longer than the curve, a chain running past either end, an open circle whose end meets its start, a closed circle that wraps and one too small for a bone, a U-shaped `CubicBezier3D` and a closed `CatmullRom3D` (every joint within 1e-4 of the curve and every bone within 1e-4 of its rest length), bad input returning a copy, and the input left unchanged.

## Consequences

The solver returns positions only; turning joints to match is the caller's job (the cutscene `splineik` track does it with shortest-arc rotations). Roll from Path3D tilt, stretch-to-fit and glTF skeleton bones are not covered.
