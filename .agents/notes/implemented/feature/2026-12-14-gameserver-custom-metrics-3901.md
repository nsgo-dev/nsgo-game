# Agent Note: Custom game metrics on gameserver /metrics

Status: implemented

## Problem

`gameserver.Metrics` holds a fixed set of server fields (`Peers`, `Rooms`, `TickNanos`, `BytesIn`, `BytesOut`), and `Health.AddCollector` requires callers to hand-format raw Prometheus exposition text, including `# HELP` / `# TYPE` discipline, name validation, label escaping, and deterministic grouping (#3901). Authoritative game servers need to expose game-level signals (failed persistence writes, pending save retries, rejected joins, anti-cheat events, per-zone player counts) on the same `/metrics` endpoint without duplicating exposition formatting or risking malformed scrapes.

## Decision

`pkg/online/gameserver` adds a structured extension point alongside [server metrics](2026-11-28-server-metrics.md) without changing `Metrics` or `NewHealth`:

- `Metric` (`{Name, Help, Type string; Value float64; Labels map[string]string}`) and type constants `MetricCounter`, `MetricGauge`, `MetricUntyped` represent one custom sample.
- `WithExtraMetrics(func() []Metric)` (`HealthOption` for `NewHealthWith`) and `Health.AddExtraMetrics(func() []Metric)` register callbacks stored under `Health.mu` and invoked outside `Health.mu` on every `/metrics` scrape, after built-in metrics and collectors.
- Rendering groups samples across all registered callbacks by `Name`, validates metric names (`[a-zA-Z_:][a-zA-Z0-9_:]*`), skips collisions with the built-in `Health` series, validates label names (`[a-zA-Z_][a-zA-Z0-9_]*`, rejecting `__`-prefixed reserved names), escapes `# HELP` text (`\` and newlines) and label values (`servicehealth.Label`), normalizes `Type` to `counter`/`gauge`/`untyped` (defaulting empty or unrecognized values to `gauge`), sorts metric families by name and samples by canonical label string, and deduplicates identical `(name, labels)` series by keeping the first sample.
- When no extra metrics are registered, `writeExtraMetrics` writes nothing, leaving existing `NewHealth` output byte-for-byte unchanged.

## Alternatives considered

- **Add `Extra map[string]float64` to `gameserver.Metrics`**: keeps registration inside the existing `metrics func() Metrics` callback, but limits custom metrics to unlabeled gauges with no `# HELP` text and widens the `Metrics` value struct on every scrape.
- **Silently sanitize invalid metric or label names (for example replacing `-` with `_`)**: accepts sloppy names without dropping them, but risks colliding two distinct caller names or drifting silently from operator alert rules; rejecting invalid samples keeps emitted names exact and prevents orphaned family headers or collapsed label sets.
- **Wrap each `WithExtraMetrics` call in an independent `AddCollector` closure**: avoids a field on `Health`, but two callbacks emitting samples in the same metric family would emit duplicate `# HELP` and `# TYPE` lines; collecting all extra callbacks in one pass guarantees a single valid family header.

## Consequences

- **Benefits**: games publish labeled counters and gauges on `/metrics` with zero Prometheus formatting boilerplate, guaranteed valid exposition output, deterministic ordering across map iterations, and safe concurrent registration/scraping.
- **Costs and known limits**: invalid metric names, reserved or malformed label names, and collisions with always-emitted built-in `Health` names are skipped silently rather than returning an error (since callbacks run during scrapes). `Metric` covers scalar families (`counter`, `gauge`, `untyped`); custom histograms still use `Health.AddCollector`.
- **Verification**: `pkg/online/gameserver/metrics_test.go` tests unchanged output without extra metrics, counter/gauge/untyped rendering, multi-callback family grouping, deterministic sorting and deduplication, invalid name/label rejection, built-in collision protection, help/label escaping, `NaN`/`+Inf`/`-Inf` values, nil-receiver safety, and concurrent `-race` scrapes with re-entrant callbacks, all validated by the strict Prometheus exposition parser.
