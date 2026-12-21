### Fixed

- `pkg/online/netplay/worldsync`: `WorldMirror.ClearPrediction` makes the next `Poll` restore authoritative values on components without interpolation instead of keeping the locally predicted ones (#4472).
