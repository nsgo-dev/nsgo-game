package gamecli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// steamVerbs are what follows game steam's flags.
var steamVerbs = []string{"actions"}

// steamCommand writes the Steam files a game derives from game.yaml.
var steamCommand = &command{
	name:        "steam",
	args:        "actions [dir]",
	summary:     "Write the Steam Input in-game actions file, game_actions_<appid>.vdf, from game.yaml's input map, or check that the written one is current",
	define:      defineSteam,
	prepareArgs: hoistFlags(map[string]bool{"appid": true, "out": true, "check": false}),
	complete: map[string]completion{
		"out": filePaths,
		"":    oneOf(steamVerbs...),
	},
}

func defineSteam(a *app, fs *flag.FlagSet) func() error {
	appID := fs.Uint("appid", 0, "the game's Steam app `ID`, which names the file game_actions_<ID>.vdf (required)")
	out := outFlag(fs, "", "the `file` to write; defaults to game_actions_<appid>.vdf in the project directory")
	check := fs.Bool("check", false, "fail unless the file matches game.yaml, without writing it")

	return func() error {
		if fs.NArg() == 0 {
			return usagef("expected one of %s", strings.Join(steamVerbs, ", "))
		}
		verb, args := fs.Arg(0), fs.Args()[1:]
		if !slices.Contains(steamVerbs, verb) {
			return usagef("unknown verb %q; use %s", verb, strings.Join(steamVerbs, ", "))
		}
		if len(args) > 1 {
			return usagef("%s takes at most one directory", verb)
		}
		if *appID == 0 || *appID > 1<<32-1 {
			return usagef("set -appid to the game's Steam app ID")
		}
		dir := "."
		if len(args) == 1 {
			dir = args[0]
		}
		f, err := project.ReadFS(os.DirFS(dir))
		if err != nil {
			return err
		}
		m, err := steamworks.InputActionsFor(f.Input)
		if err != nil {
			return err
		}
		path := *out
		if path == "" {
			path = filepath.Join(dir, steamworks.ActionsFileName(uint32(*appID)))
		}
		data := m.VDF()
		if *check {
			have, err := os.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%s does not exist; run game steam actions -appid %d to write it", path, *appID)
			}
			if err != nil {
				return err
			}
			if !bytes.Equal(have, data) {
				return fmt.Errorf("%s does not match game.yaml's input map; run game steam actions -appid %d to rewrite it", path, *appID)
			}
			fmt.Fprintf(a.stdout, "%s: ok\n", path)
			return nil
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "wrote %s (%d action sets)\n", path, len(m.Sets))
		return nil
	}
}
