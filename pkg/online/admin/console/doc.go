// Package console is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// It is the operator console of the self-hosted services, a web app written with NSGo (its source is in internal/web) whose build the package embeds, and serves from an admin listener at /admin/ (Handler, Serve), the origin of the listener's session cookie, so it needs no CORS for the service that serves it. The service daemons pass Serve as admin.ListenOptions.Console; a player-facing listener never serves it, and without an admin listener nothing does.
//
// The console signs an operator in to each service's admin listener (password and TOTP), shows each page only to an operator whose role has its permission and leaves out the actions the role lacks, and asks for a confirmation and a reason before a destructive action, sending the reason in admin.ReasonHeader so it lands in the audit record. Its pages are a dashboard (each service's readiness and metrics, and the game server's runtime), players (search, an account's identities, sessions, suspension, saves and scores, with suspend, unlink, revoke, export and delete), cloud save (slots, versions, download and restore), leaderboards (boards and entries, delete, hide and reset), the live server (matches, rooms and peers), the audit log with filters, and the operators, read-only, since operators.yaml stays the source of truth.
//
// When the services' admin listeners are on several origins, console.yaml (Config) gives the origin of each, named by the console field of the admin: block of the listener that serves the console; each other listener lists the console's origin in its allowedOrigins.
//
// The embedded build is regenerated with go generate ./pkg/online/admin/console, which runs internal/consolebuild, which also records the build's inputs in dist.inputs; CI fails when the sources' inputs differ from them. Files lists what it embeds, and the console's test holds its WebAssembly module to tools/benchmarks/admin-console-budget.json.
package console

//go:generate go run ./internal/consolebuild
