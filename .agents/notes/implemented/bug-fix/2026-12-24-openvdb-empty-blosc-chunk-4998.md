# Agent Note: OpenVDB empty value buffers accept Blosc's header-only chunk

Status: implemented

## Problem

`readData` in `pkg/render3d/openvdb.go` required the int64 chunk size of an empty, full-float, compressed value buffer to be 0. That holds for zip: `zipToStream` stores a buffer raw when compressing it does not shrink it, so an empty buffer writes `-0`. It does not hold for Blosc: `bloscToStream` writes whatever `blosc_compress_ctx` returns, and for 0 input bytes that is a 16-byte header-only chunk (version 2, flags `0x33`, typesize 4, nbytes 0, blocksize 1, cbytes 16), so the stream carries `int64(16)` and those 16 bytes. Sparse grids almost always have an internal node with no active values under `COMPRESS_ACTIVE_MASK`, so full-float Blosc grids from Blender's `openvdb` module and Houdini failed with "expected 0-byte compressed chunk for empty buffer, got 16" (#4998). Half-float streams were unaffected because `HalfReader` reads no chunk for an empty buffer.

## Decision

- For an empty buffer under Blosc, a chunk size of exactly `bloscHeaderSize` (16) reads the 16 bytes and passes them to `decompressBlosc` with an empty destination, which accepts only a supported format version, nbytes 0 and cbytes 16. Any other non-zero size, or that header with nbytes or cbytes different, still fails with `ErrInvalidOpenVDB`.
- A chunk size of 0 stays accepted under Blosc, since `bloscToStream` writes `-0` when Blosc fails to compress.
- Zip keeps requiring 0, because OpenVDB's zip writer never emits a compressed chunk for an empty buffer.

## Alternatives considered

- **Skip any `n`-byte chunk for an empty buffer**: the issue's broader proposal; it would accept chunks OpenVDB never writes and hide a corrupt stream behind a successful load.
- **Also inflate a non-empty zip chunk and require zero output bytes**: the issue proposed it for symmetry, but `zipToStream` cannot produce such a chunk, so the case would be untested acceptance of a layout no writer emits.

## Consequences

- Full-float Blosc VDB caches from Blender and Houdini load; files that loaded before decode identically.
- `TestOpenVDBBloscEmptyValueBufferHeaderOnlyChunk` in `pkg/render3d/openvdb_test.go` builds a Blosc|ActiveMask float grid whose empty internal2 buffer carries Blender's 16-byte header and checks its values and stats, and refuses that header with nbytes 4, version 3 or cbytes 32, an 8-byte or 20-byte chunk, and a 16-byte chunk under zip.
