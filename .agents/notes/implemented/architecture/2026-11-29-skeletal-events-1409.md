# Agent Note: skeletal animation events

Status: implemented

## Problem

Skeletal clips had no deterministic callback markers for footsteps, impacts or gameplay timing.

## Decision

Add `AnimationEvent` markers and a `Skeleton.OnEvent` callback that fires when fixed-step playback crosses each marker.

The markers are part of the rig file: an animation's optional `events` list holds `{time, name}` records in increasing time order, each within `[0, duration]` with a non-empty name, and `Encode` writes them back in the same order as one-line flow mappings, so a round trip is byte-identical. The format version stays 1 because older rigs have no `events` and older readers refuse the unknown field instead of dropping it. Validation lives in `compile`, so code-built rigs passed to `NewSkeleton` or `Encode` obey the same rules.

An event may carry optional `int`, `float` and `string` payloads (#4129), named and typed as Spine's event keys (`int32`, `float32`, string), so a Spine-shaped JSON event loads as is and a footstep says which foot without a name per foot. Their zero values mean no payload and are left out of the file, so rigs without payloads encode byte for byte as before. `float` must be finite like every other number in the format, and `int` decodes through `eventInt`, which refuses any scalar not tagged `!!int`, because yaml.v3 truncates `1.5` into an integer field and the next save would silently drop the fraction. `Skeleton.OnEventData(animation, AnimationEvent)` receives the whole event right after `OnEvent(animation, name)`; both fire for every event, and playback stops firing a track's remaining events for the step once a callback switches that track to another animation or clears both callbacks.

Each `Update` fires the events in the half-open playback interval `[from, from+dt)`, unwrapped across loop passes: an event at time 0 fires on the first step, a looping animation fires every event once per pass even when one step wraps past the end, and a one-shot animation also fires the events at its end on the step that finishes it. The first version compared `prev < t <= cur` on the wrapped time, so a looping animation never fired the events between its last step and the wrap, and an event at 0 never fired.

## Consequences

Gameplay can react to authored event times without reading private playback state. Existing rigs and playback remain compatible.

## Alternatives considered

- Poll animation time from game code, which duplicates timing and drifts at loop boundaries.
- Fire events during seeking, which would make editor scrubbing mutate gameplay state.
- Fire on the closed interval `(prev, cur]` of wrapped time, as the first version did; it loses every event crossed by the wrap.
- Change `OnEvent` to take the whole event. It is the simplest API, but it breaks every existing `OnEvent` caller, which the payload change must not do; a second callback keeps them compiling and behaving as before.
- A free-form `data` map on each event. It carries any number of values, but it needs its own schema and key rules, maps poorly onto Spine and DragonBones exports, and allocates per event; three typed slots cover the footstep, hit and sound cases the issue names.
- Spine's audio `volume` and `balance` fields. Their defaults are 1 and 0, so a zero-valued `AnimationEvent` would mean silent unless they became pointers; `float` and `string` already carry a sound's volume and clip, so they are left out until a game needs Spine's audio semantics.
