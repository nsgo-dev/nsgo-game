# Agent Note: restart the vertex numbering in EncodeIndexBuffer

Status: implemented

## Problem

The triangle codec gives the next unseen vertex a code without extra data. `EncodeIndexBuffer` only ever counted that vertex up, so in a list joined from pieces that each number their vertices from 0, every new vertex after the first piece was sent as a delta (#5165).

## Decision

- **Same condition as meshoptimizer's `indexcodec.cpp`**: a triangle that shares no edge with the edge FIFO and is exactly (0, 1, 2), after the rotation that puts the next vertex first, while the next vertex is above 0. A triangle holding the next vertex as 1 or 2 is rotated and stays cheap without a restart.
- **Written as `0xfe` with a zero aux byte**, which is what meshoptimizer writes. `0xff`, as the issue has it, makes the decoder read the first index as a delta. The same triangle without a restart is the table code `0xf0`, so the two cannot be confused.
- **The vertex FIFO is not cleared.** meshoptimizer clears it in the encoder because it looks a vertex up there before comparing it with the next one, so stale low indices would hold the next vertex back. This encoder compares with the next vertex first. Neither decoder clears its FIFO, so keeping the entries stays in step with them.

## Alternatives considered

- **Clear the FIFO as meshoptimizer's encoder does**: a cleared entry holds `0xffffffff`, which a 4-byte index can equal, and the decoder would then return the stale vertex in its place.
- **Restart on any rotation of (0, 1, 2), or in place of an edge match**: departs from the reference and changes output for lists that do not restart.

## Consequences

- **Benefits**: joined pieces encode no larger than the pieces separately. Lists without such a triangle keep their bytes.
- **Costs and known limits**: a list that repeats (0, 1, 2) and then goes on with its old numbering also restarts, as in meshoptimizer, and sends its later new vertices as deltas.
- **Verification**: `pkg/gltf/internal/meshopt/encode_test.go` compares a restarted list with meshoptimizer's bytes, bounds joined pieces by the size of the separate ones, pins the output of lists without a restart to the bytes from before the change, and round-trips restarts with 2-byte and 4-byte indices, also as seeds of `FuzzEncodeIndexBuffer`.
