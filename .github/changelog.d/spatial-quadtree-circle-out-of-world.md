### Fixed

- `spatial`: `Quadtree.QueryCircle` finds items outside the world when the circle reaches them, and a zero radius finds the items touching the center, as `spatial/index` does (#4188).
- `spatial`: `NewQuadtree` with a non-finite world no longer splits it into NaN or infinite quadrants (#4188).
