### Fixed

- `game/pkg/resource`: `LabelStyle.Font` is documented as what it is, a font family name (a system family, or one whose file the app registers with `nsgo.Fonts` or `Scope.RegisterFont`), not a font file path (#3739).
- `game check`: checks `*.labelstyle.yaml` files, reporting one that does not load and warning when its `font` looks like a font file path, which draws the default font (#3739).
