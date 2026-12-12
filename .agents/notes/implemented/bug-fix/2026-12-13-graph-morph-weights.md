# Agent Note: Preserve shape weights across graph evaluation

Status: implemented

## Problem

A glTF blink worked in Player but disappeared when a machine sampled the same clip. The graph built clips from transforms and events alone. A downstream baker could see the skeleton and the triggered events but could not recover the active shapes or their timing (#3961).

## Decision

Clip conversion owns copies of the weight channels and retains the glTF interpolator. Pose carries a sparse map indexed by mesh node. Each entry owns its sampled values and shares read-only defaults. State interpolation fills a missing input from those defaults. Layer composition keeps a missing overlay transparent, so an upper-body action can leave the face alone. Additive shapes use signed differences.

## Alternatives considered

Sampling the current clip again in the exporter would keep the pose API smaller. A state name cannot identify the weights and independent phases of all active blend samples or the snapshot in an interrupted transition.

## Consequences

Skeletal poses keep a nil map. Consumers applying a sequence of sparse poses restore defaults when a previously animated node disappears. External positional Pose or Clip literals must switch to keyed fields. TestGraphMorphPlayback exercises the transition, sparse layer semantics, snapshot ownership and modifiers. TestMorphClipSampling checks interpolation and isolation from changes to source keys.
