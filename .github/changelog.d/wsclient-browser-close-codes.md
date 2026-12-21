### Fixed

- `game/pkg/online/wsclient`: in the browser, an oversized incoming message and `Close` with a code other than 1000 or 3000-4999 close the socket with 1000 and a reason instead of panicking, and `CloseStatus` still reports the intended code (#4523).
