# Agent Note: a scene's path agents follow its navMesh file's area costs

Status: implemented

## Problem

A navbake3d file prices and excludes navigation areas, and `File.NavFilter` turns that into a `NavFilter`. A 3D scene's `path_agent` never got it: the game sets `BuiltScene.NavMesh3D` from `Mesh.NavMesh`, which carries polygon areas but not their costs, so agents walked a costly or excluded area like any other (#5107).

## Decision

`BuiltScene.NavFilter3D` holds the scene's filter, set by the game beside `NavMesh3D`. A `path_agent` layers its own fields over it: its area costs, enter costs and include flags replace the scene's, and what either excludes stays excluded. Agents compare the pointer each step, as they do for the mesh, and hand a replaced filter to the new `NavAgent.SetFilter`, which replans.

## Alternatives considered

### Put the filter on the NavMesh

Every query on the mesh would then need a rule for combining it with the caller's filter, and `FindPath` documents `DefaultNavFilter`.

### Let the agent's fields replace the whole scene filter

An agent that only sets `areaCosts: {water: 9}` would lose the file's exclusions and walk through a hazard.

### Load the navMesh file inside Build

`Build` cannot know which agent type's mesh a game wants, and `pkg/sceneformat` would have to depend on the baker.

## Consequences

- A scene that leaves `NavFilter3D` nil behaves as before.
- An agent cannot re-enable an area the file excludes; a game that needs that assigns its own filter.
- `includeFlags` set to every flag is the same as unset, so it does not widen a scene filter that includes fewer.
