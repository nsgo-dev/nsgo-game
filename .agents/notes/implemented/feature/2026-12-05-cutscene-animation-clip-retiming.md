# Agent Note: Cutscene animation clip retiming

Status: implemented

## Problem

Animation-track clips sampled a resource animation at unmodified clip-local time. A timeline could not slow or speed a shared animation, start it at an offset, or loop a non-looping resource for one clip, forcing duplicate animation files for common editorial retiming.

## Decision

Animation clips accept an optional positive `speed`, non-negative `clipOffset`, and `loop`. The player maps the timeline-local duration to resource seconds as `clipOffset + local * speed`, using float64 arithmetic from the absolute timeline duration before converting to the resource sample. It wraps the mapped time when the clip or resource loops and otherwise clamps it to the animation length. Ease weights remain based on timeline-local time, and a clip offset beyond the loaded resource length is rejected at the `clipOffset` field path.

## Alternatives considered

Editing resource key times or duplicating resources would preserve the old player but makes shared animations diverge and cannot phase-shift two users independently. Applying speed to `clipOffset` as well as local time would be a simpler single multiply, but it changes the authored starting resource time and does not match the cutscene contract.

## Consequences

Existing clips retain the same default mapping. The cutscene schema and bilingual guide expose the new fields, while resource animation files remain unchanged. Runtime validation now depends on the loaded resource length, so a malformed offset can be reported only when a timeline player resolves its animation loader.
