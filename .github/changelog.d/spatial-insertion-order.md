### Fixed

- `spatial`: `Hash.Query`, `QueryPoint`, `QueryCircle` and `QueryPairs` list a cell's items in the order they entered it again, as before v0.4.0 changed them to newest first, so order-dependent simulations and replays recorded on v0.4.0 through v0.5.4 play out differently (#3923).
