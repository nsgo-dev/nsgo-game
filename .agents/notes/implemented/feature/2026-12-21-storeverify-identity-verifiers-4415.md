# Agent Note: Google Play, Steam MicroTxn, Game Center, Play Games, and EOS Connect verifiers

Status: implemented

## Problem

Server-side commerce in `pkg/online/storeverify` covered only Apple App Store StoreKit 2 (`AppStore`) and WeChat Pay (`wechatpay/`), while `pkg/online/accounts/identity` covered only generic OIDC/Apple JWTs and callback adapters for Steam and mini-programs ([accounts identity boundary](../../implemented/architecture/2026-11-29-accounts-identity-verifiers.md)). Cross-platform games shipping on Android, Steam, iOS Game Center, and Epic Games Store needed authoritative pure-Go server verifiers without pulling in third-party OAuth/JWT SDKs or NSGo UI dependencies (#4415).

## Decision

Add five pure-Go standard-library verifiers directly in `pkg/online/storeverify` and `pkg/online/accounts/identity`, keeping `go.mod` unchanged and preserving the NSGo-free headless guarantee of `pkg/online/storeverify`:

- **Google Play Billing (`storeverify.GooglePlayVerifier`)**: signs RS256 OAuth2 service-account JWT assertions (supporting PKCS#8 and PKCS#1 PEM via `ParseServiceAccountJSON` or custom `AccessToken`), caches access tokens under a mutex with a 60-second refresh skew, and queries Android Publisher v3 products (`VerifyProduct`, `AcknowledgeProduct`, `ConsumeProduct`) and `subscriptionsv2` (`VerifySubscription`). Defaults fail closed: test purchases return `ErrEnvironmentMismatch` unless `AllowTestPurchases` is set, and already-consumed products return `ErrPurchaseConsumed` unless `AllowConsumed` is set. `ParseRTDN` decodes Cloud Pub/Sub push envelopes and checks `packageName`; `RTDNHandler` requires OIDC push authentication (`RTDNAudience` / `RTDNServiceAccountEmail` against Google JWKS or custom `VerifyPushToken`) unless `AllowUnauthenticatedRTDN` is explicitly opted into.
- **Steam Microtransactions (`storeverify.SteamMicroTxnVerifier`)**: wraps `InitTxn/v3`, `FinalizeTxn/v2`, `QueryTxn/v2`, and fail-closed `VerifyTxn` over `ISteamMicroTxn` (default) or `ISteamMicroTxnSandbox` (`Sandbox: true`). Maps known Steam failure codes (such as already committed `6`, expired finalization `101`, and user/fraud denial `10`/`104`/`107`) to shared `storeverify` sentinels through `SteamAPIError.Unwrap`, refuses HTTP redirects, caps response bodies at 1 MiB, and sanitizes request/transport errors so `WebAPIKey` never leaks in logs or redirect targets.
- **Apple Game Center (`identity.GameCenter`)**: strictly restricts `publicKeyUrl` to HTTPS port 443 under `*.apple.com` (rejecting bare `apple.com`, IP literals, userinfo, non-443 ports, query strings/fragments, and HTTP redirects via an overridden `CheckRedirect`), normalizes cache keys, caches parsed X.509 certificates with TTL and bounded capacity (64 entries), checks certificate validity windows and optional root pinning, enforces timestamp freshness (`MaxAge` 5m, `MaxFutureSkew` 1m), reconstructs Apple's exact `playerID || bundleID || big-endian uint64(timestamp) || salt` buffer, and verifies RSA-2048+ or ECDSA P-256/P-384 signatures.
- **Google Play Games (`identity.PlayGames`)**: accepts raw server auth codes, raw Google ID token JWTs, or structured `PlayGamesCredential` JSON (`authCode`, `idToken`, or `accessToken`). Auth-code exchanges verify any returned ID token against Google's JWKS and `ClientID` audience before fetching the authoritative `playerId` from `games/v1/players/me`; direct access tokens verify `aud`/`azp == ClientID` via `tokeninfo` first to block cross-app token reuse.
- **EOS Connect (`identity.EOSConnect`)**: verifies EOS Connect ID tokens against Epic's Connect JWKS (`https://api.epicgames.dev/auth/v1/oauth/jwks`, issuer `https://api.epicgames.dev/auth/v1/oauth`, or overrides) with an explicit asymmetric algorithm allowlist (`RS256`, `RS384`, `RS512`, `ES256`, `EdDSA`), rejecting `alg: "none"` and symmetric `HS*` confusion, checking `ClientIDs` against `aud`, `DeploymentID` strictly against `pfdid`, optional `SandboxID` against `pfsid`, and returning `sub` (`ProductUserID`) plus `EOSClaims`.

## Alternatives considered

### Pulling in `google.golang.org/api`, `golang.org/x/oauth2`, and a third-party JWT library

Strongest argument: avoids writing OAuth2 JWT assertion signing and JWKS parsing in the repository. Rejected: adds heavy transitive dependencies to `go.mod` for a small, stable protocol surface (already implemented in `accounts/identity/oidc.go`), and makes offline test injection and secret-redaction guarantees harder to control uniformly.

### Putting Google Play and Steam verifiers in separate subpackages under `storeverify/`

Strongest argument: isolates each store into its own import path like `storeverify/wechatpay`. Rejected: `GooglePlayVerifier` and `SteamMicroTxnVerifier` use only the Go standard library (no SQL stores or persistence packages like `wechatpay`), share sentinel errors and `Transaction` conversion helpers with `AppStore`, and issue #4415 explicitly targets `pkg/online/storeverify/`.

### Allowing `GameCenter` to accept arbitrary `publicKeyUrl` hosts in tests via a toggle field

Strongest argument: lets tests point `PublicKeyURL` directly at `httptest.NewServer` (`127.0.0.1`). Rejected: a relaxed-host toggle on a production verifier is an SSRF footgun if misconfigured; injecting a custom `http.RoundTripper` via `GameCenter.Client` keeps the strict `*.apple.com` allowlist active in every test while running completely offline.

## Consequences

- Cross-platform games can verify App Store, Google Play, WeChat Pay, and Steam purchases and sign in or link accounts across OIDC, Apple, Game Center, Play Games, EOS Connect, Steam, and mini-programs with zero new dependencies in `go.mod`.
- `GooglePlayVerifier.RTDNHandler` fails closed (`500`) if deployed without `RTDNAudience`, `VerifyPushToken`, or explicit `AllowUnauthenticatedRTDN: true`, preventing accidental unauthenticated Pub/Sub webhooks.
- `GameCenter` refuses all HTTP redirects on certificate fetches and caps its in-memory certificate cache at 64 entries; servers requiring pinned Apple roots beyond TLS verification can supply `GameCenter.Roots`.
- Deterministic offline unit tests and `accounts.Service` integration tests cover valid flows, token/certificate caching, key rotation, SSRF/redirect blocks, algorithm confusion, expired/revoked/already-consumed receipts, and secret redaction.
