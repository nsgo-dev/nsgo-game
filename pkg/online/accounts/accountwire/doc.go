// Package accountwire is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package accountwire holds the values the account service (package accounts) and its game-side client (liveops.Account) share: the account, profile and identity types the HTTP API carries, the Secret wrapper for credentials, ServiceAudience, and the error sentinels the service's error codes map to. It imports only the standard library, so a game client that speaks to the service links none of the service's admin listener, audit log, health handlers or password hashing.
//
// Package accounts declares every name here as an alias, so accounts.Profile and accountwire.Profile are one type and errors.Is matches either package's sentinel.
package accountwire
