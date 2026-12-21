# Agent Note: Let a scene set its sound zone router's default bus

Status: implemented

## Problem

`sceneformat.Build` and `BuildSoundEmitters3D` routed a scene's sound zones with `sound.NewZoneRouter("", zones...)`, and the scene format had no field for a default bus (#4166). `ZoneRouter` gives full weight to exactly one bus at a time: the active zone's bus inside a zone, the default bus outside every zone. With no default bus, every zone bus fades to 0 outside the zones, so as soon as a level put a `soundZone` on the bus its gameplay sounds play on (the usual setup for room reverb on `effects`), those sounds went silent outdoors, in rooms the analysis missed, and past the level's edge. Kiln's `acoustics -engine nsgo` worked around it with a level-wide zone at priority 0, and games still had to call `Zones.SetDefaultBus` themselves.

A second defect sat underneath: `ZoneRouter.SetZones` registered each zone bus at weight 0 before it registered the default bus at 1, and it skipped a bus it already tracked. A default bus that a zone also uses therefore started at 0 and only reached 1 on the first `Step`, so `Mixer.SetZones("effects", zoneOnEffects)` muted `effects` until the next frame.

## Decision

- `SceneDoc.SoundZoneDefaultBus` (`soundZoneDefaultBus`) names the router's default bus. Every version accepts it, since sound zones exist in all of them. `Build` and `BuildSoundEmitters3D` pass it to `NewZoneRouter`. An empty value keeps the old routing, so existing scenes parse, encode and route unchanged.
- `Validate` refuses a value that is blank or has leading or trailing spaces, since it could never match a bus name.
- The field behaves like the other top-level scalars. An inheriting scene's non-empty value replaces the base's (`resolve.go`). `Merge` merges it as a scalar and reports conflicts at `soundZoneDefaultBus`, which `ApplyConflictField` accepts. The always-loaded document of a partitioned scene keeps it. `refs` counts it as a scene-only key. The editor's disk-change merge takes a disk edit of it.
- `SetZones` registers the default bus before the zone buses, so a default bus shared with a zone starts at weight 1. The `ZoneRouter` doc comment states the one-bus-at-full-weight rule and the shared-bus pattern: with the default bus set to the zone bus, that bus stays at 1 inside and outside the zones, and only the sends fade.
- The `soundZone` field docs, the published scene schemas and `docs/public/{en,zh}/scene.md` say that `reverbSend` and `sendBus` are mixed only in software: on a `sound.SoftwareMixer`, or on a `sound.Mixer` after `EnableSoftwareOutput`.

## Alternatives considered

- **Give a zone's bus weight 1 outside every zone when sounds play on it**: the router does not know which buses sounds play on. Adding that knowledge would also change routing for existing callers who rely on zone buses being silent outside zones, for example a `cave` ambience bus.
- **A nested `audio: {zoneDefaultBus: ...}` block, as the issue suggested**: one setting does not justify the extra type, clone, merge and conflict-path wiring. A flat scalar sits beside the other scene-level settings, and the key name already ties it to `soundZone`.
- **Only fix `SetZones` and leave the format alone**: games would still need Go code after every scene load, and a scene file could not describe its own mix.

## Consequences

- A scene with `soundZoneDefaultBus: effects` and zones on `effects` keeps `effects` at full weight everywhere, while the zones' reverb sends fade over each zone's `fade`. Kiln can drop its level-wide outdoor zone.
- `TestSoundZoneDefaultBusKeepsZoneBusAudibleOutsideZones2D` and `TestSoundZoneDefaultBusKeepsZoneBusAudibleOutsideZones3D` cover this for 2D and 3D scenes. `TestSoundZoneWithoutDefaultBusRoutesAsBefore` checks that a scene without the field routes as before, and `TestZoneRouterDefaultBusSharedWithZoneStartsAndStaysFull` covers the starting-weight fix.
