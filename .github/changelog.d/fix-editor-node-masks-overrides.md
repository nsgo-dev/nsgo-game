### Fixed

- `game/editor`: an instance or inherited-object override that only sets `nodeMasks` (or skew, `topLevel`, `receiveShadow`, 2D draw-order, canvas, planar-probe, liquid, soft-body, sound-portal or acoustic fields) is kept instead of deleted as empty, inspector edits carry `nodeMasks` into overrides, and changing an object's `nodeMasks` rebuilds the 3D viewport (#4864, #4939).
