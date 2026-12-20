### Fixed

- `online/liveops/inbox`: `minAppVersion` orders pre-releases by SemVer 2.0.0 precedence, so a client on `1.0.0-rc.10` sees news aimed at `1.0.0-rc.2`, and malformed pre-release identifiers such as `1.0.0-rc..1` are refused (#4196).
