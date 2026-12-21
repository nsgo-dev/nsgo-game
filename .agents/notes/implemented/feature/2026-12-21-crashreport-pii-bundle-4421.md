# Agent Note: Crash report PII scrubber, release-safe collectors, and offline bundle export

Status: implemented

## Problem

`liveops.CrashReporter` and `crashreport.CrashReport` (introduced in [crash report durability and grouping](../../implemented/architecture/2026-11-29-crash-report-pipeline.md) and [crash report fingerprints](../../implemented/architecture/2026-11-28-crash-fingerprint-1654.md)) left three production gaps:

1. `CrashUploader` exposed a `Scrub` hook without shipping a built-in scrubber for OS home paths, email addresses, auth/bearer/API tokens, or `analytics.IsForbiddenKey` metadata keys, risking PII leaks on upload or offline export.
2. `pkg/tooling/gamedebug` compiles out under `-tags release`, leaving release builds with no structured diagnostic log tail, OS/CPU/build-info/GPU adapter context, or bounded rolling replay input tail for deterministic reproduction.
3. No helper exported a single scrubbed, deterministic offline diagnostic `.zip` archive combining YAML metadata, logs, stack traces, and replay inputs.

## Decision

### Package boundary and schema

`pkg/online/liveops/crashreport` owns the extended schema (`LogLine`, `GPUAdapter`, `Environment`, and `CrashReport` fields `Logs`, `Environment`, `ReplayTail`), `ScrubPII`, `LogRing`, `CollectEnvironment`, and `ExportBundle`. `pkg/online/liveops` re-exports type aliases (`LogLine`, `LogRing`, `GPUAdapter`, `Environment`) and helpers (`NewLogRing`, `CollectEnvironment`, `ScrubCrashReport`, `ExportCrashBundle`), plus `ReplayTailRecorder`.

`pkg/online/liveops/crashreport` imports `pkg/online/liveops/analytics` (solely for `analytics.IsForbiddenKey`) and `pkg/replay` (for `*replay.Recording`). Both dependencies are headless and import no NSGo packages, preserving the `TestHeadlessPackagesDoNotDependOnNSGo` contract for `gameserver`.

`GPUAdapter` mirrors `nsgo/gpu.AdapterInfo` as plain strings (`API`, `Vendor`, `Architecture`, `Description`) rather than importing `github.com/nsgo-dev/nsgo/gpu`, preventing 2D games that use `liveops` from linking the WGSL/MSL shader compiler stack.

### PII scrubbing and fingerprint stability

`crashreport.ScrubPII` redacts in place:
- macOS, Linux, and Windows user home directory segments (including spaces, Unicode, email-as-username, and adjacent/nested home segments), replacing only the username segment with `<redacted>` while preserving directory separators, leading tabs, and newlines so Go stack frame parsing and `CrashReport.Fingerprint()` remain identical before and after scrubbing.
- Email addresses (`<redacted-email>`), skipping exact Go module semver suffixes (`^v[0-9]+\.[0-9]+\.[0-9]+...`) in stack traces while still redacting `v<digit>` email domains.
- PEM private key blocks, JSON/slog-escaped and plain HTTP `Authorization`/`Proxy-Authorization`/`Cookie`/`Set-Cookie` headers (including multi-parameter `Digest` and `AWS4-HMAC-SHA256` schemes while preserving trailing log fields), standalone `Bearer` and Base64-like `Basic` tokens (without over-redacting ordinary prose), JWTs, well-known provider API keys, and credential `key=value` / `key: value` pairs (including `x_api_key` and slog-escaped JSON).
- `Metadata`, `State`, `LastSteps.Data`, and `ReplayTail.Result` keys matching `analytics.IsForbiddenKey` or HTTP auth credential key names (`authorization`, `api_key`, `x_api_key`, `cookie`, etc.), with acronym-aware `camelCase`/`PascalCase` normalization to snake_case. Arbitrary structs in `State` are walked with `reflect` (handling typed-nil errors safely and capping depth at `<redacted-depth-limit>` so deep or cyclic values never leak PII or hang encoders), keeping `crashreport` free of JSON file-format decoder registrations.
- `LogLine.Level`, `Category`, and `Message` are scrubbed, and `ExportBundle` normalizes `LogLine.Time` to UTC alongside `Timestamp` for timezone-independent byte determinism.

`CrashUploader.Flush` runs `crashreport.ScrubPII` by default whenever `CrashUploader.Scrub` is nil. `ExportBundle` / `ExportCrashBundle` unconditionally clones the report and runs `ScrubPII` before writing so offline archives never leak PII and never mutate the caller's report.

### Release-safe collectors and rolling replay tails

- `LogRing` is a thread-safe, pre-allocated ring buffer (`DefaultLogCapacity = 256`, zero allocations on steady-state `LogAt`) implementing `io.Writer` for direct integration with `log/slog` under `-tags release`.
- `CollectEnvironment` reads `runtime` and `runtime/debug.ReadBuildInfo` alongside optional `GPUAdapter` metadata, and runs automatically in `CrashReporter` panics unless overridden via `CrashOptions.Environment`.
- `pkg/replay` adds `Recording.Tail(maxSteps)` and `Recorder.Tail(maxSteps)`, while `liveops.ReplayTailRecorder` provides a thread-safe, bounded rolling-window `replay.ActionSource` (`DefaultReplayTailSteps = 300`). Evicted events fold into baseline action/axis state that is synthesized at rebased step 0, ensuring `replay.NewPlayer` reproduces held actions and active axes accurately across the window boundary while bounding memory to O(`maxSteps`).

### Deterministic offline bundle archive

`ExportBundle` writes a deterministic `.zip` archive with entries in fixed order (`crash.yaml`, optional `logs.txt`, optional `replay.yaml` via `replay.Recording.Encode`, optional `stack.txt`) and normalized UTC timestamps clamped to the ZIP DOS epoch so repeated exports produce byte-for-byte identical archives.

## Alternatives considered

1. **Importing `github.com/nsgo-dev/nsgo/gpu` directly in `liveops` to accept `gpu.AdapterInfo`**: rejected because `nsgo/gpu` transitively imports the WGSL/MSL shader compiler packages, which would bloat 2D games and non-GPU callers of `liveops`.
2. **Duplicating `analytics.ForbiddenKeys()` inside `crashreport`**: rejected because duplicating the key list would drift over time; `pkg/online/liveops/analytics` is already headless and NSGo-free.
3. **Wrapping an unbounded `replay.Recorder` inside `ReplayTailRecorder` and slicing only at crash time**: rejected because long play sessions would accumulate unbounded input event history in memory; folding evicted events into baseline state keeps memory strictly O(`maxSteps`).
4. **Adding a `//go:build` hook into `pkg/tooling/gamedebug`**: rejected because `pkg/tooling/` packages intentionally compile out in release builds; runtime crash diagnostics must live in `pkg/online/liveops` and `pkg/online/liveops/crashreport`.

## Consequences

- **Benefits**: Production `-tags release` builds capture bounded logs, hardware/GPU/build diagnostics, and deterministic replay tails, scrub PII automatically on upload and offline export without breaking crash grouping fingerprints, and export reproducible `.zip` bundles without pulling in NSGo or GPU shaders on headless servers.
- **Costs**: `pkg/online/liveops/crashreport` now depends on `pkg/online/liveops/analytics`, `pkg/replay`, and `go.yaml.in/yaml/v3` (all NSGo-free). Actions already held before a rolling replay window begins appear as `JustPressed` on rebased step 0 during tail playback because `replay.Recording` has no separate pre-step-0 state.
