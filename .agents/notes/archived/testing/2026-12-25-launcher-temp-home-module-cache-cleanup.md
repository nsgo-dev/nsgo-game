# Agent Note: launcher tests make a temporary home's module cache removable

Status: implemented
Archived: 2026-12-27

## Problem

On obuild (Oracle Linux 9, linux/arm64, Red Hat's Go 1.27.5) `TestInspectMonorepoGoWorkResolvesNSGoAppSubdir` and the tilde-path subtest of `TestKilnBlenderSyncWorkflowAndErrorHandling` (pkg/launcher) failed in their TempDir cleanup:

```
TempDir RemoveAll cleanup: unlinkat .../001/go/pkg/mod/golang.org/fips140@v1.26.0-cd900eea/fips140/v1.26.0-cd900eea/aes/aes.go: permission denied
```

Both point HOME at a TempDir and then call `launcher.New`, which runs `go env GOMODCACHE`. With GOPATH unset, the go command's module cache is `$HOME/go/pkg/mod`, inside the TempDir. Red Hat's Go defaults GOFIPS140 to `v1.26.0`, and a go command with a GOFIPS140 snapshot extracts golang.org/fips140 into the module cache on every run, `go env` included (`HOME=$(mktemp -d) go env GOMODCACHE` leaves `go/pkg/mod/golang.org/fips140@v1.26.0-cd900eea` there). The go command makes extracted module directories read-only, so RemoveAll cannot unlink their files. Upstream Go's default (`GOFIPS140=off`) extracts nothing, which is why blackmac and Linux CI pass.

## Decision

`tempHomeWithoutGoTelemetry` registers a cleanup, after its `t.TempDir`, that walks the directory and restores write permission on every subdirectory, as `go clean -modcache` does, so the TempDir cleanup that runs after it can delete everything. The Kiln subtest now uses the same helper instead of setting HOME itself, which also gives it the telemetry-off setting the helper already applied for the same `launcher.New` call.

## Alternatives considered

### GOFLAGS=-modcacherw

Tried first: `go env` ignores the flag (GOFLAGS applies a flag only to commands that define it), so the snapshot stayed read-only and both tests still failed on obuild.

### Point GOMODCACHE at the real module cache

It would keep the snapshot out of the TempDir, but engine discovery scans GOMODCACHE, so tests built on an isolated home would start seeing the machine's installed NSGo versions.

### GOFIPS140=off in the tests

It removes this one extraction but not the read-only directories of anything else the go command might unpack into that cache.

## Consequences

- Both tests pass on obuild with Red Hat's Go, and pkg/launcher still passes on pbuild (linux/amd64).
- The other tests that move HOME (the pkg/editor agent tests, internal/gamecli's MCP test) passed in the same full run on obuild; a new test that moves HOME and runs the go command should use the helper.
