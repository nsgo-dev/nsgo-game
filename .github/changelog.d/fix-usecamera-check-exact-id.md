### Fixed

- `game check`: a `useCamera` target must name a model camera by its exact ID (`<object>/<name>` or `<object>/#<index>`); a node path that reaches a camera under another spelling, such as `body/#0` for `body/ShotCam`, is reported with the ID to use instead of passing and doing nothing at runtime (#3659).
