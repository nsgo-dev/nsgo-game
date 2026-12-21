# Agent Note: Transport pre-auth protection, progressive guard strikes, and server-side anti-cheat validators

Status: implemented

## Problem

Dedicated servers built on `pkg/online/netplay` and `pkg/online/gameserver` lacked defense-in-depth against pre-authentication floods and gameplay cheats (#4436):

1. `WebSocketServer.acceptLoop` spawned unbounded `handleConn` goroutines per TCP connection with no per-IP handshake rate limit, concurrent handshake cap, active-per-IP cap, or dynamic IP/CIDR banlist (`Auth.MaxPeers` ran only after upgrade, hello read, and `Auth.Verify`). `UDPServer.handleHello` validated stateless HMAC cookies against spoofed source addresses but allowed a non-spoofed IP to flood X25519 Noise NK DH and `Auth.Verify` on `readLoop`, and `WebTransportServer` had no pre-upgrade rate limit or banlist.
2. `gameserver.Guard.Check` hardcoded `GuardThrottle` on `Guard.Validate` errors even under `LimitDisconnect`, had no weighted violation strikes or decay, exposed no structured `OnViolation` audit callback before `Host.drain` wiped peer stats via `Guard.Reset`, and `LimitsConfig` in `server.yaml` omitted `ownerUpdatesPerSecond`/`burstOwnerUpdates` and strike thresholds.
3. `netplay.Router` defined `Middleware` and `CodeRateLimited` without shipping reusable per-peer/per-RPC rate-limit or payload-cap middlewares.
4. Games had no headless, zero-physics-dependency anti-cheat primitives for client clock-skew detection, `ServerWorld.OnOwnerUpdate` movement sanity validation, jitter-tolerant fire-rate cooldown validation, or RTT-clamped historical hitbox rewind with line-of-sight occlusion.

## Decision

### Transport pre-auth protection (`pkg/online/netplay/preauth.go`)

`Auth.PreAuth` (`PreAuthLimits`) and runtime methods `Ban`, `Unban`, `IsBanned`, `SetPreAuthLimits`, and `PreAuthStats` are added uniformly to `WebSocketServer`, `UDPServer`, and `WebTransportServer`:

- `preauth.go` has no `!js` build tag so `Auth` and `PreAuthLimits` compile identically on native and `js/wasm` targets without pulling `net/http` into browser bundles.
- Ban entries accept single IPv4/IPv6 addresses or CIDR prefixes, canonicalizing IPv4-mapped IPv6 addresses and rejecting zoned IPv6 entries (matching [netplay peer remote address](2026-12-14-netplay-peer-remote-addr-3906.md)).
- `WebSocketServer` enforces global `MaxConcurrentHandshakes`, per-IP token buckets, active-per-IP caps, and bans directly in `acceptLoop` (closing rejected sockets without spawning goroutines or blocking `acceptLoop` on writes) whenever the immediate socket peer is not in `Auth.TrustedProxies`. Connections arriving from a trusted proxy still consume a global `MaxConcurrentHandshakes` slot in `acceptLoop`, resolve the real client IP from `Forwarded` / `X-Forwarded-For` inside `handleConn`, and check the resolved IP before HTTP 101 upgrade or `Auth.Verify` (responding with 403 for bans and 429 for limits).
- `UDPServer` checks the IP/CIDR banlist at the top of `handleHello` before computing HMAC cookies, and enforces per-IP handshake token buckets, concurrency, and active-per-IP caps immediately after `validCookie` proves source IP ownership—before X25519 Noise NK DH (`decodeUDPHelloV2`) and `Auth.Verify`. Cached welcome retransmits (`byNonce`) bypass rate limiting so packet loss never punishes an already-admitted peer.
- `WebTransportServer` resolves `TrustedProxies` headers and enforces ban, rate, concurrency, and active-per-IP checks inside its HTTP/3 handler before `wtSrv.Upgrade` or `handleSession`.
- Active-per-IP accounting hooks `sessionTable.onUnlink` (called whenever `drop` or `leaveReason` clears `sess.link`) together with a per-link `ipTracked` flag guarded by the server mutex, preventing double-decrements or leaked counts across kicks, disconnects, idle expiry, resumes, and `ReplaceOld` duplicate logins.

### Built-in Router middlewares (`pkg/online/netplay/middleware.go`)

`RateLimitMiddleware`, `RPCRateLimitMiddleware`, and `MaxPayloadMiddleware` ship directly in `pkg/online/netplay`:

- `RPCRateLimitMiddleware` decodes `(method, requestID)` on `KindRPCRequest` packets, enforces per-method overrides (`Methods`) or per-peer/per-method default buckets, and returns `StatusError(CodeRateLimited, "rate limited")` without invoking the RPC handler. `Router.dispatch` already replies via `rpcReplyMiddlewareStatus` without caching the rejection so callers can retry once the bucket refills.
- `MaxPayloadMiddleware` rejects oversized non-RPC packets with `ErrPayloadTooLarge` and oversized `KindRPCRequest` packets with `StatusError(CodeInvalidArgument, "payload too large")` without invoking handlers.

### Progressive Guard strikes and audit hooks (`pkg/online/gameserver/limits.go`, `config.go`)

- `Guard.Check` now routes `Guard.Validate` errors through the same strike and `LimitPolicy` pipeline as rate and size violations (honoring `LimitDisconnect` immediately when `MaxViolationScore <= 0`, and wrapping the error with `ErrInvalidInput`). Callers may return `Strike(weight, reason)` (`*ViolationError`) for custom weights and kinds.
- When `Limits.MaxViolationScore > 0`, violations linearly decay prior score by `Limits.ViolationDecay` points/second before adding the new strike's weight (default 1 for rate limits and plain `Validate` errors, 2 for oversized messages). Scores below `MaxViolationScore` return `GuardThrottle`; scores at or above `MaxViolationScore` escalate to `GuardDisconnect` under `LimitDisconnect`. External validators can feed strikes via `Guard.RecordViolation`.
- `Guard.OnViolation` fires off-lock with a structured `ViolationEvent` (carrying pre-reset `PeerStats`, decayed/new `Score`, `Weight`, `Threshold`, `Kind`, and `Action`) before `Check` returns `GuardDisconnect`—guaranteeing `Host.drain` emits the audit event before calling `Guard.Reset`. `ViolationEvent.AuditRecord` and `ViolationAuditLogger` integrate directly with `pkg/online/audit` and `pkg/online/admin`.
- `LimitsConfig` in `server.yaml` exposes `ownerUpdatesPerSecond`, `burstOwnerUpdates`, `maxViolationScore`, and `violationDecay` (all validated as non-negative finite floats and mapped through `LimitsConfig.GuardLimits()`), extending [server.yaml](2026-11-30-server-yaml-1319.md) without changing existing `DefaultConfig` output.

### Server-side anti-cheat validators (`pkg/online/gameserver/anticheat_*.go`)

All four validators live in `pkg/online/gameserver` using only Go standard library math and `pkg/online/netplay` types so headless dedicated servers never pull in `pkg/physics`, `pkg/physics3d`, or `nsgo/core` (preserving the headless boundary established in [bounded netplay lag compensation](2026-12-04-netplay-lag-compensation.md)):

- `ClockSkewMonitor` tracks excess client tick lead against server wall-clock time (`allowed = serverDelta * (1 + MaxSkewRatio)`), ignoring out-of-order/duplicate ticks (`int32(tick - lastTick) <= 0`), clamping negative lead to 0 so idle pauses cannot bank credit for a later speedhack, and flagging when accumulated lead exceeds `JitterAllowance`.
- `MovementValidator` validates finite coordinates/velocities, vertical bounds (`MinY`/`MaxY`), single-step teleport caps (`MaxTeleportDistance`), and a real-time speed distance budget (`MaxSpeed`, `BurstDuration`, `SpeedTolerance`), invoking `OnRubberband` off-lock on rejection and providing `OwnerUpdateHandler()` for `netplay.ServerWorld.OnOwnerUpdate`.
- `CooldownValidator` uses GCRA virtual scheduling (`TAT`) with `JitterTolerance` and optional `MaxCharges` so normal packet jitter passes without allowing sustained fire-rate increases.
- `HitHistory` and `LagCompensator` store sorted entity hitboxes (`Vec3`, AABB/sphere) in a fixed-capacity ring buffer reusing per-slot slices, clamp rewind timestamps to `min(MaxRewind, peerBound + JitterMargin)` (updated from peer RTT or `netplay.LinkStats`), interpolate across bracketing snapshots, and reject shots where a static or per-query `Occluder` intersects the ray closer than the target hitbox.

## Alternatives considered

- **Creating a new `pkg/online/anticheat` package**: Keeps anti-cheat isolated, but requires updating package catalogs, stability tables, and shipping tables across shared docs and risks merge conflicts with concurrent online-stack PRs. Placing the validators directly in `pkg/online/gameserver` (as allowed by #4436) keeps them immediately accessible alongside `Guard` and `Host` with zero extra dependency edges.
- **Reusing `pkg/online/netplay/lagcomp` inside `gameserver.LagCompensator`**: `netplay/lagcomp` supports arbitrary 2D/3D `physics.Shape` / `physics3d.Shape` colliders, but imports `pkg/physics` and `nsgo/core`, which violates headless dedicated-server dependency boundaries. Providing lightweight pure-Go AABB/sphere hitboxes and AABB occluders in `gameserver` keeps `gameserver` headless while games that already link physics can continue using `netplay/lagcomp`.
- **Rate-limiting cookie-less UDP hellos per source IP**: Would allow an attacker spoofing a victim's IP address to exhaust the victim's rate-limit bucket. Applying the per-IP rate limit only after `validCookie` proves source-IP ownership preserves spoof resistance while still stopping valid-cookie Noise DH and `Auth.Verify` floods.
- **Naive `dt >= interval - jitter` cooldown checks**: Easy to write, but allows a cheater to fire continuously at `interval - jitter` forever. GCRA virtual scheduling absorbs single/oscillating jitter packets while catching any sustained speedup above `1/interval`.

## Consequences

- **Benefits**: Public dedicated servers gain transport-level DoS protection across WebSocket, UDP, and WebTransport before `Auth.Verify`/Noise DH, progressive strike auditing wired to JSONL `audit.Writer` before `Host.drain` resets peers, ready-to-use `Router` rate/payload middlewares, and deterministic headless gameplay sanity validators.
- **Costs and behavior changes**: Existing `Guard` callers using `LimitDisconnect` with `MaxViolationScore == 0` and a `Validate` callback will now disconnect peers on the first `Validate` error instead of throttling; callers wanting soft throttling before disconnect should set `MaxViolationScore > 0` or `LimitThrottle`. Pre-auth IP buckets cap memory via `MaxTrackedIPs` (default 16384), evicting idle full buckets first and oldest entries under extreme distributed IP rotation.
- **Verification**: Covered by `preauth_native_internal_test.go` (including `FuzzPreAuthBanAndRateLimit`), `middleware_test.go`, `limits_test.go`, `config_test.go`, `anticheat_test.go`, and runnable `Example` tests in both packages, verified under `-race` and `GOOS=js GOARCH=wasm` builds.
