### Fixed

- `pkg/render3d`: `SimplifyMesh` and `SimplifySkinnedMesh` count how far a collapse slides the texture across the surface like surface error, also against `MaxError`, and never turn a triangle over in the texture, so painted details such as eyes no longer smear where UV seams end or meet (#5296).
