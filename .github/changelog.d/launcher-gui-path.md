### Fixed

- `launcher`: opened from Finder, the Dock or a desktop launcher, the launcher now finds `go`, `git` and `gh` from the login shell's `PATH` and the standard install directories, so the SDK page lists installed and online versions instead of failing with `exec: "go": executable file not found in $PATH`.
