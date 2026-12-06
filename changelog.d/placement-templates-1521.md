### Changed

- `template/towerdefense2d`: move tower buildability, cell occupancy, multi-cell footprint support, and build previews onto `game/placement`, `game/placement/tileterrain`, and `data/footprints.yaml` (#1521).
- `template/rts2d`: move headquarters (3×3) and barracks (2×2) footprint checks and occupancy onto `game/placement` and `data/footprints.yaml`, and add interactive 2×2 barracks placement with a per-cell green/red `placement.Ghost` supporting touch drag-then-confirm, mouse hover, keyboard, and gamepad controls (#1521).
