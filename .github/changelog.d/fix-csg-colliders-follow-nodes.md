### Fixed

- `game/scenemodel`, `game/cutscene`: CSG colliders follow their nodes. `Built.RefreshCSGColliders()` rebakes the world-space collider of every CSG object that moved since Build (or the last refresh), and `BuildPhysics`, `AddCSGCollidersToWorld`, `Built.SimulateTo` (cloth) and the ragdoll track refresh first, so a ragdoll or cloth that starts after a track moved a CSG floor collides with it where it is, as with a `collider3d` floor (#3674).
