# Agent Note: Preserve CSG polygon hole cap area

Status: implemented

## Problem

A valid concave polygon with multiple holes could produce a mesh with a larger volume than its authored outline minus holes. `Solid.ToMesh` repeatedly healed coincident bridge vertices created by hole-cap triangulation. The repeated splits reached the global T-junction budget and retained the expanded triangles, adding cap area.

## Decision

Polygon solids that carry holes skip the generic BSP T-junction healing pass. Their caps and side walls are generated from the same normalized loops and bridged triangulation, so healing those coincident bridge vertices is unnecessary and can change the requested area. Solids without holes keep the existing healing path.

The regression test uses a concave 12-point outline and two valid rectangular holes. It checks the depth-one mesh volume against the signed 2D area difference.

## Consequences

Hole polygon meshes retain their authored cap area for depth, spin, and path extrusion. Existing CSG and hole-free polygon healing behavior remains unchanged.

## Alternatives considered

- Repairing the generic T-junction splitter to recognize every duplicate bridge occurrence would keep healing enabled, but it would require matching cap-specific duplicate vertices through the generic mesh path and risks changing established BSP healing behavior.
- Retriangulating hole caps through a separate mesh representation would avoid the splitter, but duplicates the polygon extrusion path and makes side-wall and cap indexing harder to keep deterministic.
