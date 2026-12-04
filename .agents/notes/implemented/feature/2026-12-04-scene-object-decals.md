# Agent Note: Scene object decals

Status: implemented

## Problem

Scene files accepted `decal` records and scene3d provided projection and GPU drawing, but scenemodel ignored the records. The renderer also assumed surface color and single-sample pipelines, so a decal pipeline could not share custom formats or MSAA passes.

## Decision

Build resolves decal color and normal images, records runtime decals in `Built.Decals`, and the renderer projects them onto built mesh receivers after opaque geometry. GPUDecalRenderer accepts the renderer color format and sample count. Normal images remain retained metadata until normal-map projection is implemented.

## Consequences

Scene decals now render through the forward path and fail with a field-specific error when their texture cannot be resolved. Decal geometry is rebuilt from current node transforms before each draw. Normal maps are documented as resolved but currently unused.

## Alternatives considered

Using a separate textured quad would not wrap decals onto curved receivers. Requiring callers to construct scene3d decals manually would leave text-authored scene fields silently unrendered.
