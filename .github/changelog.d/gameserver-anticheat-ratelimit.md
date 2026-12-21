### Added

- `pkg/online/netplay`: pre-auth handshake protection (`PreAuthLimits`, `PreAuthStats`, `Ban`/`Unban`/`IsBanned`/`SetPreAuthLimits`/`PreAuthStats`) on `WebSocketServer`, `UDPServer`, and `WebTransportServer`, enforcing per-IP handshake token buckets, concurrent in-flight handshake caps, per-IP active connection caps, and dynamic IP/CIDR banlists honoring `TrustedProxies` (#4436).
- `pkg/online/netplay`: built-in router middlewares `RateLimitMiddleware`, `RPCRateLimitMiddleware` (answering over-quota RPCs with `CodeRateLimited` without running handlers), and `MaxPayloadMiddleware` (#4436).
- `pkg/online/gameserver`: progressive violation strike scoring with decay (`MaxViolationScore`, `ViolationDecay`, `ViolationError`, `Strike`, `Guard.RecordViolation`, `Guard.Score`), structured `ViolationEvent` and `Guard.OnViolation` / `ViolationAuditLogger` hooks emitted before `Host.drain` resets a peer, and `ownerUpdatesPerSecond`/`burstOwnerUpdates`/`maxViolationScore`/`violationDecay` fields in `server.yaml` `LimitsConfig` (#4436).
- `pkg/online/gameserver`: server-side anti-cheat validators `ClockSkewMonitor`, `MovementValidator` (with `ServerWorld.OnOwnerUpdate` adapter and rubberband hook), `CooldownValidator`, and pure-Go `HitHistory` / `LagCompensator` with RTT-clamped rewind and line-of-sight occlusion checks (#4436).

### Fixed

- `pkg/online/gameserver`: `Guard.Validate` errors now honor `LimitPolicy` (including `LimitDisconnect` and progressive `MaxViolationScore` thresholds) instead of always returning `GuardThrottle` (#4436).
