# Agent Note: Preserve glTF COLOR_0 in scene model parts

Status: implemented

## Problem

The glTF loader decoded `COLOR_0`, but `scenemodel.Build` discarded it while converting primitives into parts. Renderers using a colored vertex pipeline could not obtain authored values from a built scene.

## Decision

Copy primitive colors into an exported `Part.VertexColors` slice in mesh vertex order. The copy is independent of the glTF document storage and is empty when the primitive has no colors. Renderer upload changes remain a separate follow-up because the existing scene renderer uses the uncolored mesh pipeline.

## Alternatives considered

1. Reparse the source glTF document in each renderer. This duplicates loading work and breaks consumers that only retain a `Built` scene.
2. Change the existing uncolored `render3d.Mesh` layout. This would alter all current pipelines, while a separate exported part attribute preserves compatibility.

## Consequences

Scene model consumers can preserve and upload `COLOR_0` without parsing the source model again. Existing mesh IDs and uncolored rendering remain unchanged.
