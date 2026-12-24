### Fixed

- `game/statedump`: docs and tests expect the scene `progress` `scene.Manager` clamps to [0, 1] during a transition with an overshooting curve, instead of a value past 1 (#5073).
