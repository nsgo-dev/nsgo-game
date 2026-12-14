### Fixed

- `online/gameserver`: `Host` now builds each room's match via `NewMatch` off the packet-routing goroutine on a bounded worker pool so slow world construction never stalls routing or other rooms (#3937).
