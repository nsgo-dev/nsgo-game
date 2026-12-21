# Agent Note: Assets plan proposal fields

Status: implemented

## Problem

The initial assets plan codec could group approved batches but could not preserve the proposal state needed before editor job submission.

## Decision

Items now optionally record lifecycle status, generator, retry and reuse counts, and a fallback reason. Status and counts are strictly validated and encoded deterministically.

## Consequences

The file can carry planning metadata ahead of editor approvals. The generator syntax, attempt counting, approval state, comment-keeping updates and editor pick updates are recorded in [the generator and attempts note](2026-12-21-assets-plan-generator-attempts-4172.md).

## Alternatives considered

Keeping proposal metadata outside the plan file would prevent deterministic review and round trips. Encoding it in the existing versioned item format keeps planning state with the asset declaration.
