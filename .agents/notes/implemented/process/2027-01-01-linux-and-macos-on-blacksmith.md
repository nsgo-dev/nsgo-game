# Agent Note: Linux and macOS jobs run on Blacksmith

Status: implemented

## Problem

The organization's repositories share twenty GitHub-hosted runners, five of them on macOS. Test (Linux) and Check and examples (Linux) had left that pool for Cirun's GCP Spot VMs on pull requests and pushes (`NSGO_LINUX_RUNNER`), which take about two minutes to start; every other Linux job and every macOS job still queued in it. Nightly's two dozen Linux jobs alone filled it each morning, and macOS jobs waited up to 18 minutes for one of five.

## Decision

- **Linux and macOS jobs name a Blacksmith label in the workflow** (`blacksmith-<n>vcpu-ubuntu-2404`, `blacksmith-6vcpu-macos-15`), as nsgo does ([nsgo#7597](https://github.com/nsgo-dev/nsgo/pull/7597)). Blacksmith sponsors the organization and does not cap concurrent jobs. `NSGO_LINUX_RUNNER` is no longer read, so fork pull requests, manual runs and the nightly run get the same machines as the repository's own pull requests.
- **The size follows the work**: 8 vCPUs for Test (Linux), Check and examples (Linux), their cache, CodeQL's Go analysis and the release's Linux suite and vet, which ran for 30 minutes to over two hours; 4, what GitHub's runners had, for jobs of 3 to 35 minutes; 2 for jobs of about a minute.
- **These keep GitHub's runners**: jobs of a few seconds (triage, labels, welcome, cancelling runs, CodeQL's actions analysis, starting Nightly, recording the eval history); the Android emulator; every Windows job; and in `release.yml` every job given a signing key (the editors, the Cave Run packages and the job that publishes) and the macOS jobs. The iOS simulator smoke run stays on GetMac.
- **`cache.yml` builds each cache on the runner that restores it.** Blacksmith's machines redirect the cache actions to Blacksmith's own cache, which GitHub's runners and GitHub's cache API do not see, so only the Windows job still deletes older caches. The `cirun` cache is now `linux`.
- **`release.yml` clears `GOCACHEPROG`.** On Blacksmith's Linux machines it serves Go's build cache from one shared by every branch and pull request of the repository, so a pull request can write entries a later build reads. That is fine for checks and not for the binaries a release signs and publishes.

## Alternatives considered

- **Set `NSGO_LINUX_RUNNER` to a Blacksmith label**: no workflow change, but the expression appends the run ID Cirun needs, which makes a label nobody serves, and the jobs would wait forever.
- **Drop the Linux Go cache for `GOCACHEPROG` alone**: the shared build cache already makes the saved one mostly modules. Rejected because it is an organization setting outside this repository, and the jobs would silently build cold if it were turned off.
- **Move the Windows jobs too**: Test (Windows) failed on `blacksmith-4vcpu-windows-2025` in #5286; it needs its own look.

## Consequences

- A pull request holds one hosted runner for more than seconds, Test (Windows), and Nightly two, with the Android emulator.
- CI depends on Blacksmith's sponsorship; going back means replacing the labels with `ubuntu-24.04` and `macos-15`, whose images Blacksmith's match.
- Each vet target's own `GOCACHE` in Check and examples (Linux) has no effect while `GOCACHEPROG` is set; it still bounds the disk use without it.
