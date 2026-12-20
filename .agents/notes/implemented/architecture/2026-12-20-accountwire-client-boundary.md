# Agent Note: Game clients share account values through accountwire, not the account service

Status: implemented

## Problem

`pkg/online/liveops` is the game-side SDK, but `Account` and the mini-game purchase errors imported `pkg/online/accounts`, the self-hosted account service, for its profile types, `Secret`, `ServiceAudience` and error sentinels. Through `accounts`, every game that used liveops, web and mini-game builds included, linked `online/admin`, `online/audit`, `online/servicehealth`, `online/internal/passhash` and `golang.org/x/crypto/argon2`, none of which a client runs, and rebuilt whenever the server's dependencies changed (#4182).

## Decision

`pkg/online/accounts/accountwire` holds the values the service and its client share: `Account`, `Suspension`, `Identity`, `Profile`, `RealName` and `RealNameStatus` with its constants, `Secret` and `NewSecret`, `ServiceAudience`, `SuspendedError`, and the sentinels the service's error codes map to (`ErrNotFound`, `ErrTaken`, `ErrAlreadyLinked`, `ErrInvalidEmail`, `ErrWeakPassword`, `ErrUnknownProvider`, `ErrUnknownAudience`, `ErrGuestsDisabled`, `ErrLastCredential`, `ErrSuspended`, `ErrSpendCapExceeded`). It imports only the standard library.

`accounts` declares each of those names as an alias (`type Profile = accountwire.Profile`, `var ErrNotFound = accountwire.ErrNotFound`, `const ServiceAudience = accountwire.ServiceAudience`) and keeps `NewSecret` as a function, so its exported names, JSON and `errors.Is` identity do not change and its stores need no edits. Server-only values (`ErrInvalidCredentials`, `MaxSuspensionReasonBytes`, `Session`, `Code`, `Credentials`) stay in `accounts`. liveops imports only `accountwire`.

## Guards

- `internal/repocheck`'s `TestGameClientsDoNotLinkAccountService` fails when `go list -deps` of liveops or accountwire contains `accounts`, `admin`, `audit`, `servicehealth`, `internal/passhash` or argon2; accountwire is also in `headlessPackages`.
- `accounts`' `TestAccountWireAliases` checks that `accountwire.ServiceAudience` equals `authtoken.AccountServiceAudience` (the two are separate constants because authtoken imports YAML) and that a profile's JSON is unchanged.

## Alternatives considered

- Have accountwire import `authtoken` for `ServiceAudience`. That keeps one constant, but authtoken pulls in YAML and `loaderr` for key sets, which a leaf of wire values does not need; a test keeps the two values equal instead.
- Define the shared types in liveops and leave `accounts` alone. The service and its client would then have two `Profile` types and two sets of sentinels, and `errors.Is` would no longer match across them.
- Unify `accounts.ErrSpendCapExceeded` with `antiaddiction.ErrSpendCapExceeded`. It removes a duplicate, but changes the service's error text and HTTP mapping, so it is left for a separate decision.

## Consequences

Game clients that use liveops no longer link the account service's admin, audit, health or password-hashing code. `accounts`' godoc shows the moved names as aliases, and their documentation lives in accountwire. A new value the client needs from the service goes into accountwire with an alias in `accounts`, never through a liveops import of `accounts`. The same pattern in `realtime/client` and `social` is not covered here.
