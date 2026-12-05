# Resolve test paths without runtime.Caller

## Context
Go `-trimpath` makes runtime.Caller paths module-relative, breaking testdata lookup and silently skipping pixelfx parity tests.

## Decision
Resolve paths from the package working directory (tests) or repository root (generators), removing source-file path dependence.

## Rejected
Keeping runtime.Caller with path heuristics remains fragile under alternate worktrees and trimpath modes.
