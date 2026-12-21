### Added

- `game/pkg/online/wsclient`: `Client.BufferedAmount` reports how many bytes the browser has queued for sending (always 0 on native, where `Send` writes synchronously), so a realtime game can merge input into the next batch while the socket is backed up (#4370).
