# Agent Note: A rigid part keeps the box of its mesh

Status: implemented

## Problem

`Renderer.partBounds` walked every vertex of a rigid part's mesh. Each frame asks for that box several times for each part: for the scene box the directional shadow is fitted to, for culling and for the choice of probes. In a desktop app with a furnished office at rest, this was the largest part of its CPU time (#5205). `hasPlainUVs` came second: it normalized the UV transforms of five maps, several times for each part and frame, although nearly all of them hold the zero value.

## Decision

- `partRecord.meshBounds` keeps the box with what it was measured from: the part's `MeshID`, which `Built.GeometryChanged` renews, and the address and length of the position slice, which another mesh changes.
- A cloth's and a soft body's vertices move in place without a new `MeshID`, so their boxes are measured on every call, as before.
- `readsPlainUVs` compares a map's UV with the zero value first.

## Alternatives considered

- Keep the box in `mesh3d.Mesh`. `Mesh` is a value that callers build and copy field by field, so the box could belong to other vertices than the ones beside it.
- Use `Node.LocalBounds`. It is the box of all parts of a drawable and may be the caller's own.
- Keep the answer of `hasPlainUVs` for each material. A material may be edited at any time without notice, so the check would have to look at the same fields again.

## Consequences

An edit in place of a mesh's positions without `Built.GeometryChanged` no longer moves the part's box. Such an edit never reached the GPU either, so the box now matches what is drawn.
