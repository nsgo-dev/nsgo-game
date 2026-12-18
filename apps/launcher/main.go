// Command launcher is experimental: its command-line interface may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Command launcher is the standalone desktop application for the NSGo Game Launcher.
// Launched with no arguments (such as by double-clicking the packaged desktop app),
// it opens on the workspace hub with projects, engine versions, Kiln modeling,
// examples, templates, offline docs, and the local game library.
package main

import (
	"os"
	"strings"

	_ "github.com/nsgo-dev/nsgo-game/apps/launcher/internal/locales"
	"github.com/nsgo-dev/nsgo-game/internal/gamecli"
)

func main() {
	os.Exit(gamecli.Run(launcherArgs(os.Args[1:])))
}

// launcherArgs prefixes the launcher subcommand unless invoked with a forwarded game
// subcommand (editor, release, render, dev, check, new), and drops macOS Finder's -psn_* flag.
func launcherArgs(args []string) []string {
	filtered := make([]string, 0, len(args))
	for _, a := range args {
		if strings.HasPrefix(a, "-psn_") {
			continue
		}
		filtered = append(filtered, a)
	}
	if len(filtered) > 0 {
		switch filtered[0] {
		case "editor", "release", "render", "bake", "export", "sprite", "dev", "check", "new", "launcher", "steam", "size", "pack", "assets", "plugin", "library":
			return filtered
		}
	}
	out := make([]string, 0, len(filtered)+1)
	out = append(out, "launcher")
	out = append(out, filtered...)
	return out
}
