### Fixed

- `render3d` / `scenemodel`: added optional `SpotLight.Up` and `ClusterLight.Up` projector orientation fields (populated from the light node's rotated local `+Y` axis in `scenemodel`) so rolling a spot light rotates its projected cookie smoothly and sweeping near vertical directions no longer flips at `|dir.Y| = 0.99` (#4450).
