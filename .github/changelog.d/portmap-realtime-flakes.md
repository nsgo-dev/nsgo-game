### Fixed

- `game/pkg/online/realtime/client`: `State` already reports `StateClosed` (replaced session) or `StateDisconnected` when the game loop polls `EventDisconnected`, instead of still reporting `StateConnected` (#3188).
