# Agent Note: scenemodel draw item IDs are never zero

Status: implemented

## Problem

`render3d.Queue` reads `DrawItem.ID == 0` as "no ID" and keeps no history for it: no LOD hysteresis (`prevLOD`), no visibility-range hysteresis (`prevRangeVisible`) and no `Queue.Visible` entry (`pkg/render3d/queue.go`). `scenemodel` built IDs as `slot<<32 | part`, where the slot is the drawable's index in `Built.Drawables` (`Built.AppendDrawItems`, `DrawItemID`) or the renderer's handle slot (`Renderer.Prepare`), both counted from 0. The first part of the first drawable therefore always had ID 0, so a scene with one LOD model popped between levels at the threshold and never showed up in `Queue.Visible` (#3665). Fog volume items, whose IDs are their index from 0, also shared IDs with handle slot 0's parts.

## Decision

- `DrawItemID(slot, part)` (`pkg/scenemodel/build.go`) is `(slot+1)<<32 | part`, and it is the only encoder: `Built.AppendDrawItems` and `Renderer.Prepare` both call it. Every scenemodel draw item ID is at least `1<<32`.
- `splitDrawItemID` is the only decoder. It returns slot `-1` for an ID below `1<<32`, and its callers (`Built.Part`, `Renderer.partRecordFor`, the shadow caster lookup in `RecordShadows`, and the lightmap material label in `syncLightmapMaterial`) reject a negative slot.
- Fog volume items keep their 0-based IDs. They have no LODs or visibility range and the renderer's queue is private, so ID 0 costs them nothing, and they no longer collide with part IDs.

## Alternatives considered

- Make `render3d.Queue` track ID 0: this would fix every caller at once, but 0 is the zero value of `DrawItem.ID`, so every item built without an ID would share one history entry and one `Queue.Visible` answer.
- Offset only the part index (`slot<<32 | part+1`): it also avoids 0, but slot 0 part IDs would still collide with fog volume IDs below `1<<32`.

## Consequences

- A single LOD model keeps its level inside the hysteresis deadband and is reported by `Queue.Visible`, through both `Built.AppendDrawItems` with a game's own queue and `scenemodel.Renderer`.
- `DrawItemID` returns different numbers for the same drawable and part. Code that goes through `DrawItemID` and `Built.Part` is unaffected; code that decoded `Built.AppendDrawItems` IDs by hand with `id>>32` gets the drawable index plus one. Frame capture `ObjectID`s and the `object_<ID>` fallback name change the same way.
- Testing: `TestOnlyModelKeepsLODHysteresisAndVisibility` (`pkg/scenemodel/lod_occluder_test.go`) walks one model through far, deadband, near and deadband screen ratios with `LODHysteresis` 0.2 and checks the LOD index and visibility through a `render3d.Queue` and through `Renderer`. With the old IDs it fails on the ID, on `Queue.Visible` and on the renderer's LOD inside the deadband.
- Related: [scenemodel dynamic drawables](../feature/2026-12-01-scenemodel-dynamic-drawables.md), [scene LODs and occluders](../feature/2026-11-25-scene3d-lod-occluders.md).
