# Agent Note: allow focal-length-only camera moves

Status: implemented

## Problem

Camera move clips accepted `focalLength` as the end lens value, but validation still required a positional, orientation, target or `fov` field. A move that only changes focal length was therefore rejected even though the timeline evaluator supports it.

## Decision

Treat `focalLength` as a valid camera move driver in the required-field check and include it in the validation guidance. Keep the existing requirement that `fromFocalLength` must have a matching `focalLength` endpoint.

## Alternatives considered

Requiring a no-op positional field would preserve the old validation branch but make lens-only animation needlessly verbose and contradict the evaluator's supported lens fields.

## Consequences

A timeline can animate only the camera lens while retaining the current camera pose. Existing positional and FOV move validation is unchanged.

## Verification

`go tool nsgo test ./pkg/cutscene` and `go tool nsgo check ./pkg/cutscene` pass, including a regression test for a focal-length-only move.
