# Agent Note: Cap restored platformer air jumps at configuration

Status: implemented

## Problem

`platformer.Controller.Restore` accepted any non-negative `AirJumpsLeft` value in a plain-text `ControllerSnapshot`. A forged or stale save could therefore restore more remaining air jumps than the controller's configured `Config.AirJumps`, changing the ability budget until the next landing or wall contact.

## Decision

`Restore` rejects snapshots whose `AirJumpsLeft` exceeds the receiving controller's configured `AirJumps`. Validation happens before any controller fields are written, so rejected snapshots remain atomic. Existing snapshots with a value between zero and the configured limit keep their prior behavior.

## Alternatives considered

- Clamp the restored value to `Config.AirJumps`: rejected because silently changing a save hides corruption and breaks the snapshot refusal contract.
- Raise the snapshot version: rejected because this fix changes validation of an existing field and does not alter the serialized shape.

## Consequences

Snapshots cannot grant abilities beyond the active controller configuration, and invalid restores return a clear error without mutating state. A caller that intentionally changes `AirJumps` must update the controller configuration before restoring a snapshot with the larger remaining count.

## Testing

`TestControllerSnapshotRestoreValidation` covers a forged snapshot with `AirJumpsLeft` above the default configuration and verifies that failed restoration leaves the controller snapshot unchanged. The platformer package tests and `go tool nsgo check ./pkg/platformer` pass.
