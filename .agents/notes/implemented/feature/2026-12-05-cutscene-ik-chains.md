# Agent Note: cutscene IK chains

Status: implemented

## Problem

Cutscene IK tracks could pose only two bones. Longer scene-object chains such as tails, spines and tentacles could not use the existing FABRIK and CCD solvers, and tooling did not index their object references.

## Decision

The `ik` track accepts a mutually exclusive `chain` list of at least three direct-child scene object IDs. `solver` selects FABRIK or CCD, with bounded `iterations` and a non-negative `tolerance`. Playback solves in the root-parent space like the two-bone form, and converts the world tolerance there by dividing it by the parent's largest axis scale. The exported `anim3d.SolveChainRotations` turns the solved points into local rotations root first; its per-joint step, the shortest arc from the current to the solved bone direction conjugated by the parent's rotation, is the unexported `aimJointLocal`, which `ChainIK`'s FABRIK and CCD solves now call too, so the conversion exists once. `ChainIK` keeps its own loop around that step because it clamps each joint to its limit before moving on, which the scene-object track does not need. An optional pole, `pole` or `poleTarget` (#3766), runs the usual FABRIK pole step: each interior joint is turned about the line through its neighbours toward the pole, which keeps both segment lengths. Every joint but the last two must scale its axes alike, because turning a joint below a non-uniformly scaled one shears the segments, which `math3d.Transform.Mul` and the rigid-length solvers do not model; the last turned joint and the tip may scale freely. Unsolved joint rotations are restored before every frame. The parser, timeline player (including `Scene3DTarget.Node` lookups), asset checker, schema, docs and reference scanner validate and describe the same contract.

## Alternatives considered

Keeping multiple two-bone tracks would avoid a new format but makes shared joints fight and cannot converge as one chain. Calling the rig modifier directly would reuse more code but scene-object cutscenes do not own a glTF `Rig` pose. Rotating the whole solved chain rigidly about the root-to-tip axis toward the pole was simpler, but it only aligns the first interior joint, so later joints of an S-shaped solve could stay on the far side. Requiring uniform scale only on the root, as the two-bone form does, holds there because the joint below `lower` is never turned, but not for longer chains.

## Consequences

Long scene-object chains can reach moving targets deterministically under `Seek` and stepped playback, while existing two-bone tracks keep their pole requirement and behavior. Goldens under `pkg/cutscene/testdata/golden/chain_ik_*.png` pin the drawn result. The chain runtime allocates temporary slices per solve and does not yet support per-joint angle limits: the two-bone `limits` block that landed on main alongside this work names only `upper` and `lower`, so `cutscene.Parse` refuses `limits` on a chain track rather than silently ignoring it. The `chain` field is shared with the `splineik` track, which landed at the same time; it is valid on both kinds, the schema bounds it at two items (the `splineik` minimum) while the parser enforces three on `ik`, and `refs` tags each entry `FieldCutsceneIKChain` or `FieldCutsceneSplineIKChain` by the track's kind.
