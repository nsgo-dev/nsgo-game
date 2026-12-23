### Added

- `particles`: `Shape.WithInnerRadius` sets the inner radius of a circle or ring and keeps its kind (#4566).
- `sceneformat`: `BuiltScene.ReloadEmitterConfig` applies a reloaded definition to a placed emitter with its object's rotation and `z` override, re-sorting its layer when the effective `z` changes (#4566).

### Fixed

- `editor`: the Particle Emitter panel keeps a circle's or ring's `innerRadius` when the radius changes, edits it with undo and redo, offers `line` shapes with a length field, keeps a shape's `arc`, `emitFrom`, `offset`, `rotation` and `scale` through size and kind edits, and shows the kind of a `points` or `image` shape; the viewport overlay draws line segments and annulus inner circles (#4566).
- `editor`: edits in the Particle Emitter panel, saved or not, reach placed copies of the file with its `rotation` added to each object's rotation, also after `BuiltObject.Sync`, and each object's `z` override kept (#4566).
- `editor`: placed emitters no longer run at double speed in the edit viewport when the scene has animated tiles, and placed effects animate there whether or not it does (#4566).
- `editor`: 2D and 3D particle thumbnails include sub-emitter particles (#4566).
- `docs`: the editor guide no longer claims the Particle Emitter panel edits every `particles.Config` field, and lists the fields it lacks (#4566).
