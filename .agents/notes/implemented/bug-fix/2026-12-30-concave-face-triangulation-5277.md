# Agent Note: Concave Faces of Imported Models

Status: implemented

## Problem

OBJ faces came out of `gwob`, and PLY faces out of the importer, as a fan from their first corner. A fan covers convex faces only, so a gear, a plus or a bracket got webs across its notches. FBX, Collada and USD faces went through `triangulatePolygon`, whose ear clipper gave up on faces of more than 512 corners, on faces that used up its budget of 64 tests per corner, and on holes joined to their outline by an edge walked twice, and fanned those too.

## Decision

`polygonClipper` in `pkg/gltf/polygon.go` decides whether a face is right by the orientation of its triangles alone. The triangles of a closed outline cover each point, counted with their orientation, as often as the outline winds around it. If none of them faces the other way, they cover the inside once and nothing else, whatever the outline's shape.

- OBJ and PLY keep the fan wherever it passes that test, and only the others are clipped. Convex faces, and concave ones that start at a corner which sees all others, keep the triangles they had.
- A face that crosses itself has no right triangulation. Rounding alone makes narrow parts of a face far from the origin cross, so once no ear is left the clipper takes the next corner that turns the right way and goes on, and the face gets that result where its triangles have less area in all than the fan's. Every face gives two triangles fewer than it has corners, which the smoothing groups and the PLY triangle limit count on.
- Tolerances are relative to the face's extent, plus the rounding of 32-bit coordinates at its distance from the origin.
- `triangulatePolygon` keeps its order of clipping, so FBX, Collada and USD files that loaded right give the same bytes, and calls `polygonClipper` where it used to give up.

PLY may declare its faces before its vertices, so both importers read all faces as fans first and correct them afterwards.

## Alternatives considered

- **`math2d.TriangulatePolygon`**: refuses outlines that touch themselves, drops repeated and collinear corners, which changes the count of triangles, and has absolute tolerances.
- **Clip every face of more than three corners**: simpler, but it changes the triangles, and so the bytes, of every convex face.
- **Triangulate from `LoadOBJTopology` and drop `gwob`**: a second change of the importer's behavior for malformed lines and groups, not needed for this fault.

## Consequences

One face spends at most 2^28 corner tests, which covers outlines of about 20,000 corners and spirals of about 10,000; in a larger concave face the corners left over are clipped without testing. A notch shallower than 1e-5 of its face's extent is taken for rounding.
