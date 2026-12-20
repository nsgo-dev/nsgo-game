# Agent Note: Liveops version gates use internal/semver

Status: implemented

## Problem

`pkg/online/liveops/inbox` gated news by `NewsAudience.MinAppVersion` with a private parser whose comparator ordered pre-releases by plain string comparison, so `1.0.0-rc.10` sorted before `1.0.0-rc.2` and testers on `rc.10` missed news aimed at `rc.2` (#4196). The parser also skipped pre-release identifier validation, so `minAppVersion: 1.0.0-rc..1` loaded. `pkg/online/liveops/remoteconfig/semver.go` carried a second full SemVer 2.0.0 implementation behind `ValidVersion` and `CompareVersion`, even though [internal/semver](../architecture/2026-11-27-internal-semver-constraints.md) exists so version code has one fuzzed parser.

## Decision

Both liveops packages parse and order versions with `internal/semver`.

- `remoteconfig.ValidVersion` and `remoteconfig.CompareVersion` keep their signatures and wrap `semver.Parse` and `Version.Compare`; `CompareVersion` errors read `remoteconfig: invalid version "<raw>": <cause>`.
- `inbox` keeps one helper, `parseAppVersion`, used for both `minAppVersion` validation and client matching. It trims spaces, pads a core of one or two numeric parts with `.0` (keeping any `-pre` or `+build` suffix), and calls `semver.Parse`; `audienceMatches` compares with `Version.Compare`. Partial versions such as `1.2` therefore keep loading as a minimum and keep matching as a client version, exactly as `>=1.2` would in a constraint.

## Alternatives considered

- **Validate `minAppVersion` with `semver.ParseConstraint(">=" + min)` (the issue's proposal)**: it reuses the constraint grammar for partial bounds without any padding. Rejected because `ParseConstraint` splits on spaces and commas, so a value such as `1.0 <0.5` or `1.0, <2` would load as a multi-clause range instead of being refused as a version, and client versions still need padding anyway; one padding helper for both sides keeps the two inputs on one rule.

## Consequences

- Pre-release minimums follow SemVer 2.0.0 precedence in the inbox and agree with remote config gates; `TestNewsMinAppVersionUsesSemverPrecedence` in `pkg/online/liveops/inbox/inbox_test.go` covers `rc.10` over `rc.2`, partial and `v`-prefixed clients, and build metadata.
- `minAppVersion` loading is stricter: empty or malformed pre-release identifiers, leading zeros (`01.2.0`), and invalid build metadata are refused with a `*loaderr.Error`; a client reporting such a version no longer matches gated posts.
- `remoteconfig` behaviour is unchanged for valid input; only the wording of `CompareVersion` errors changes, and both packages stay free of NSGo imports because `internal/semver` links none.
