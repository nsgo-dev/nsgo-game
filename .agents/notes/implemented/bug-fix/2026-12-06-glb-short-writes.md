# Agent Note: Complete short writes while framing GLB files

Status: implemented

## Problem

The GLB framing helper passed each header, payload and padding slice directly to `io.Writer.Write`. A writer may legally consume only part of a slice and return a nil error, so a caller could receive a truncated file while `Write` reported success.

## Decision

All framing writes use a small `writeFull` loop. It retries partial progress and returns `io.ErrShortWrite` when a writer reports no progress without an error. Existing writer errors pass through unchanged.

## Consequences

`glb.Write` now produces complete output with chunking writers and refuses zero-progress writers instead of silently returning malformed GLB data. `Encode` keeps its existing behavior because it already writes into a `bytes.Buffer`.

## Testing

`TestWriteHandlesShortWrites` covers a writer limited to one byte per call and a zero-progress writer. `go tool nsgo check ./internal/glb` and `go tool nsgo test ./internal/glb` pass.
