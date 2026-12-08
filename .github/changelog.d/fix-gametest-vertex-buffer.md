### Fixed

- `gametest`: the software golden renderer reads a `DrawVertices` op's triangles with `Drawing.MeshVertices`, so a project on NSGo main, where the op no longer carries a `Mesh` (nsgo-dev/nsgo@283201a), builds with `gametest` again; the game layer, the tools module and the sample games build against NSGo main at f98798a (`v0.5.1-nightly.20261208.0.20261208141945-f98798a613eb`) (#3646).
