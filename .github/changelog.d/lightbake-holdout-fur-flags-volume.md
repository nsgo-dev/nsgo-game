### Fixed

- `render3d/lightbake`: hair traced as fibers honors its fur's `rayVisibility` and `holdout` as ribbons do, and fur that is a shadow catcher is an error with `Hair` instead of rendering as ordinary fur (#4823).
- `render3d/lightbake`: shadow catchers behind fog keep the shadows on them, since their two renders no longer scatter in the fog the camera's ray already crossed (#4875).
