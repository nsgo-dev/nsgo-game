### Added

- `sceneformat`: scenes set their sound zone router's default bus with `soundZoneDefaultBus`, so a bus that zones share with gameplay sounds stays audible outside every zone, and the `soundZone` docs say that sends are mixed only in software (#4166).

### Fixed

- `sound`: `NewZoneRouter` and `SetZones` start a default bus that a zone also uses at full weight instead of silent until the first step (#4166).
