// Package analytics is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package analytics provides the NSGo-free wire contract, property validation,
// versioned YAML event catalog, session derivation, sinks (daily JSON Lines
// files and in-memory), HTTP client sink and self-hosted collector service for
// consented game analytics.
//
// Client games queue events through liveops.BatchProvider and deliver gzipped
// JSON Lines batches to Service.Handler (run standalone by apps/analyticsd or
// mounted inside pkg/online/backend). Game servers emit authoritative events
// (such as match results or granted purchases) through Service.Emit and update
// per-account custom properties through Service.UpdateProperties.
//
// This package depends only on the Go standard library, go.yaml.in/yaml/v3 and
// sibling headless packages; it never imports NSGo or any SQL driver. The
// Postgres sink lives in pkg/online/liveops/analytics/pgstore.
package analytics
