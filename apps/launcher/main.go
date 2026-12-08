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

	"github.com/nsgo-dev/game/internal/gamecli"
)

func main() {
	os.Exit(gamecli.Run(launcherArgs(os.Args[1:])))
}

// launcherArgs prefixes the launcher subcommand and drops macOS Finder's -psn_* process serial flag.
func launcherArgs(args []string) []string {
	out := make([]string, 0, len(args)+1)
	out = append(out, "launcher")
	for _, a := range args {
		if strings.HasPrefix(a, "-psn_") {
			continue
		}
		out = append(out, a)
	}
	return out
}
