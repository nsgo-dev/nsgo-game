# Agent Note: Align scenemodel BeforeStep with the simulation clock

Status: implemented

## Problem

`scenemodel.Physics.BeforeStep` is the hook for posing animated kinematic bodies before a fixed physics step. The initial implementation invoked it with the step's target time even though the API describes the callback as observing the time before the step. This made the first callback receive one fixed step instead of zero and shifted animation sampling by one frame.

## Decision

`Physics.stepOnce` invokes `BeforeStep` with `Physics.simTime`, the clock value at the beginning of the step. `Step` and `SeekTo` both use this path, so sequential stepping and checkpoint replay expose the same start-of-step timestamps. The feature note for [scene model physics](../feature/2026-12-06-scenemodel-buildphysics-3263.md) records the resulting contract.

## Alternatives considered

- Keep passing the target time and describe it as a pre-step target. This preserves existing animation timing but contradicts the callback's name and makes `t = 0` unavailable to the first callback.
- Add a second callback for start-of-step time. This would preserve both interpretations but expands the public API for a timing bug.

## Consequences

Animation callbacks can sample the exact current simulation state, including the initial state at `t = 0`. Existing callbacks that intentionally sampled the target time must add one fixed step when they need end-of-step poses. A regression test locks the first two callback values to `0` and one fixed step.
