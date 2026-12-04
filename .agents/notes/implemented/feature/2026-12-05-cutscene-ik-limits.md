# Agent Note: Cutscene IK joint limits

Status: implemented

## Problem

Two-bone timeline IK could rotate scene joints beyond a rig's intended hinge or swing range. The existing animation modifier already had a deterministic limit clamp, but cutscene files could not configure it.

## Decision

`cutscene.Track.Limits` stores optional `IKLimit` entries. Hinge limits provide a non-zero local axis and degree `min`/`max` bounds. Entries without an axis form a swing cone with a positive degree `max`. Parsing validates joint names, finite vectors, ranges, and duplicate entries. Timeline IK applies limits after the analytic two-bone solve relative to each joint's initial local rotation. The shared `anim3d.ClampJointLimit` wrapper keeps hinge and cone semantics consistent with animation modifiers.

## Alternatives considered

Copying the clamp implementation into cutscene would avoid an exported helper, but would allow the two solvers to diverge. A full CCD refinement pass was deferred because the existing two-bone solve and deterministic clamp provide a complete first slice.

## Consequences

Scene-authored IK can prevent hyperextension while `Seek` and stepping remain deterministic. The limited analytic solve may leave a target outside the reachable constrained pose because refinement is deferred.
