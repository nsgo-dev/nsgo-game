# Agent Note: Cave Run 1,000-sprite performance report

Status: implemented

## Problem

Issue #64 required a 1,000-moving-sprite performance reading on macOS, Windows, Linux, the web, iOS and Android. Cave Run already had the deterministic swarm and headless benchmark, but its README table was maintained separately from the readings and had no machine-checkable representation for pending physical-device measurements. Headless benchmark timings cannot establish display FPS.

## Decision

The repository stores the six-target report in `benchmarks/caverun-sprites.yaml` with a strict version, scenario name and one record per target. A target is either `measured`, with a device, display rate and positive FPS range, or `pending`, with an explanatory note and no FPS values. `tools/caverunperf` validates this contract and renders the current report as a Markdown table. The Cave Run README documents the monitor procedure and uses the report as the source for its table. Existing deterministic `BenchmarkLevel1000Sprites` remains the CPU-side regression benchmark.

The report records the measured macOS, web, iOS and Android readings already present in the README. Windows and Linux remain explicitly pending until a physical display is available. This keeps the issue reproducible without turning a CI or headless result into a fabricated device reading.

## Alternatives considered

- Keeping only a prose README table is simpler, but it permits duplicate targets, incomplete rows and accidental guessed values when the remaining devices are measured.
- Treating `go test` benchmark timings as FPS would be fully automatable, but it would conflate simulation and drawing-operation cost with the display and GPU measurement required by the issue.

## Consequences

The report and validator add a small tools-module dependency on the existing YAML parser and make future readings reviewable as deterministic text. The validator does not launch a device or capture the NSGo overlay, so maintainers still collect physical readings manually with `go tool nsgo dev -fps` and then update the YAML. The generated table can be checked before copying it into the README.

Verification covers strict decoding, all six targets, rejection of FPS values on pending targets, and Markdown rendering with `go test ./tools/caverunperf`.
