# Agent Note: Launcher opened from Finder or the Dock finds go, git and gh

Status: implemented
Archived: 2026-12-27

## Problem

NSGo Launcher opened from Finder, the Dock or a Linux desktop launcher inherits the minimal system `PATH` (`/usr/bin:/bin:/usr/sbin:/sbin` on macOS), which excludes `/opt/homebrew/bin`, `/usr/local/go/bin` and version-manager shims. The SDK page failed with `无法获取线上版本：go list -m -versions github.com/nsgo-dev/nsgo: exec: "go": executable file not found in $PATH`, and the installed-version scan, which runs `go env GOMODCACHE`, reported no installed SDK. `pkg/launcher` starts more than thirty subprocesses by bare name (`go` in `platform_desktop.go` and `components_desktop.go`, plus `git`, `gh`, `kiln` and `nsgo`), none of them through `internal/gotoolchain`, so the editor's fix from 2026-11-28 (`2026-11-28-editor-go-toolchain-resolution.md`) never reached the launcher. Started from a terminal, the launcher inherits the shell's `PATH`, which is why development never hit it.

## Decision

Add `gotoolchain.EnsureProcessPATH` and call it once at the top of the `launcher` subcommand in `internal/gamecli/launcher.go`, before any hook, goroutine or window exists. When `exec.LookPath("go")` fails it runs the cached `Resolve` probe (current `PATH`, standard Go and tool directories, then the login shell's `PATH` with its 1.5 s bound) and sets the process `PATH` to the probe's resolved `PATH`, which keeps every original entry and adds the Go binary's directory, the standard directories that exist and the login shell's directories. When `go` is already on `PATH` it returns without touching anything or starting a shell.

## Alternatives considered

- **Route every launcher exec site through `gotoolchain.Command`**: covers only `go`. `git`, `gh`, `kiln` and `nsgo` would still fail from the Dock, and each call site would need its own `cmd.Env`, which is the same thirty-site change again for every future tool.
- **Per-command `Env` instead of process `PATH`**: the editor note rejected `os.Setenv` because of parallel tests, Retry after installing Go and concurrent readers of `os.Environ()`. The launcher sets it once before the UI and its goroutines start, so there is no concurrent reader; `exec.Command` resolves a bare name against the parent's `PATH`, not `cmd.Env`, so per-command `Env` alone would not fix `exec.Command("go", ...)` anyway.

## Consequences

- **Benefits**: every launcher action that runs a tool by name works the same from the Dock as from a terminal, including tools added later.
- **Costs**: the first launch from the Dock spends up to 1.5 s in the login shell when Go is in neither `PATH` nor a standard directory. If Go is installed while the launcher is open, the SDK page's Retry still fails until the launcher restarts, because the probe and `PATH` are set once at startup.
