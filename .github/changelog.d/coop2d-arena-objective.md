### Added

- `template/coop2d`: players move in an arena by the directions they hold, with the server authoritative over positions, a downed player is revived only by a standing teammate within `reviveRadius` and respawns alone at their spawn point, the room charges and clears a shared objective, each `View` carries every player's position and the objective's charge, the room screen draws the arena and reads the arrow keys, WASD and the D-pad, and `coop.yaml` holds the movement speed, arena, spawn points and objective (#1959).
