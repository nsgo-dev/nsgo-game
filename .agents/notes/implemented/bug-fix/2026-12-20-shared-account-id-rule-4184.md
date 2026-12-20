# Agent Note: One account-ID rule for every service that reads token subjects

Status: implemented

## Problem

Every online service takes the player's account ID from the subject of an `authtoken` bearer token, but each checked that ID with its own rule (#4184). `cloudsave` took 1 to 256 bytes of anything, `realtime` 1 to 256 bytes of UTF-8 without C0, DEL or C1 characters, `economy` and `liveops/inbox` 1 to 128 bytes of UTF-8 without C0 or DEL, and `social` (twice, in the service and in `social/sqlstore`) and `leaderboard/selfhost` 1 to 128 bytes of UTF-8 without C0, DEL or C1. `authtoken` itself only required a non-empty subject. Account IDs from `accounts` are 32 hex characters and pass every rule, but `economyd` and `leaderboardd` generate key sets of their own, so a game server can mint subjects such as `steam:<id>`, and one signed token could then be accepted by some services and refused by others. A subject with invalid UTF-8 or a NUL also reached `cloudsave`'s SQL store unchecked and failed there as an internal error.

## Decision

The rule lives once in `pkg/online/accounts/authtoken`, the package every service already imports to verify tokens:

- `MaxSubjectBytes = 128` and `ValidSubject(s string) error`: 1 to 128 bytes of valid UTF-8 with no rune in U+0000 to U+001F or U+007F to U+009F. Errors wrap `ErrInvalidSubject`.
- `Signer.IssueFor` (and so `Issue`) refuses a subject `ValidSubject` refuses, so an issuer learns at mint time.
- `Verifier.Verify` refuses a signed token whose subject `ValidSubject` refuses with an error wrapping both `ErrMalformed` and `ErrInvalidSubject`, so a token from a signer outside this package cannot carry one either.
- `cloudsave`, `realtime`, `economy`, `liveops/inbox`, `social`, `social/sqlstore` and `leaderboard/selfhost` validate account IDs by calling `ValidSubject`; their exported limits (`cloudsave.MaxAccountBytes`, `realtime.MaxAccountBytes`, `economy.MaxAccountLength`, `social.MaxAccountLength`, `selfhost.MaxAccountLength`) are `authtoken.MaxSubjectBytes`. Service-specific refusals stay in the service: `economy` refuses `economy.SystemOwner`, and `inbox` refuses both system owners.

The rule is the strictest one already in use, so any account ID every service accepted before is still accepted everywhere. `realtime` gains an import of `authtoken`, which depends only on the standard library, `go.yaml.in/yaml/v3` and `pkg/loaderr`, so `realtime` and `cloudsave` still link no `github.com/nsgo-dev/nsgo/` package.

## Testing

`authtoken` tests `ValidSubject` on a shared table (128 bytes, U+00A0 and non-ASCII accepted; empty, 129 bytes, invalid UTF-8, NUL, U+0001, DEL, U+0085 and U+009F refused), checks that `IssueFor` refuses the same subjects, and signs tokens by hand to check that `Verify` refuses 129-byte and control-character subjects. JSON decoding turns invalid UTF-8 into U+FFFD, so a hand-signed token cannot carry it. Each service has a test with the same cases (128 bytes accepted; 129 bytes, invalid UTF-8, U+0001 and U+0085 refused): `cloudsave` through `Service.Save`, `realtime` through `ValidateAccount`, `economy` through `Service.Balance`, `inbox` through `Service.ListInbox`, `social` and `social/sqlstore` through `storetest` (`Friends`), which the memory, SQLite and Postgres stores run, and `selfhost` through `Service.Submit`.

## Alternatives considered

1. **Keep the per-service rules and document them**: no behavior change. Rejected because the point of one token is that every service accepts it; a table of five rules leaves issuers to find the strictest one by hand, and `cloudsave` would still pass NUL and invalid UTF-8 to its SQL store.
2. **Adopt the loosest rule (256 bytes, no character checks)**: accepts more provider-scoped IDs. Rejected because four services would then accept IDs their stores and HTTP paths were never checked for, and `cloudsave`'s Postgres store fails on NUL and invalid UTF-8.
3. **Check only in the services, not in `IssueFor` and `Verify`**: smaller change. Rejected because the issuer would still find out at run time, service by service, and a new service could forget the check; enforcing at mint and verify time makes a bad subject impossible to carry.

## Consequences

- A game server minting its own tokens learns from `IssueFor` whether a subject works, and a token one service accepts every other one accepts.
- `cloudsave` and `realtime` refuse account IDs longer than 128 bytes or holding control characters, and `economy` and `inbox` refuse C1 characters. Slots or notifications already stored under such IDs can no longer be read through the services; accounts created by `accounts` are unaffected.
- A token with an invalid subject now fails verification as `ErrMalformed` in every consumer, including the game server's `Verify`, rather than being passed on to the service.

Related: [2026-11-28-token-audience-per-service.md](2026-11-28-token-audience-per-service.md)
