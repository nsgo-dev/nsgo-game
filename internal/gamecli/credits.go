package gamecli

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/credits"
)

// creditsCommand writes the credits file game release ships, listing the author and license of every asset game.yaml's assets section reaches, from the credit section of each one's import settings sidecar.
var creditsCommand = &command{
	name:    "credits",
	summary: "List every asset's author and license from its import settings sidecar as the credits file game release ships, failing when an asset has none",
	define:  defineCredits,
}

func defineCredits(a *app, fs *flag.FlagSet) func() error {
	inPath := inFlag(fs, project.FileName, "project file whose assets section names the assets")
	outPath := outFlag(fs, "", "the credits `file` to write (default: print it)")

	return func() error {
		if *inPath == "" {
			return usagef("-in is required")
		}
		if fs.NArg() > 0 {
			return usagef("unexpected arguments %q", fs.Args())
		}
		data, err := os.ReadFile(*inPath)
		if err != nil {
			return err
		}
		f, err := project.Parse(data)
		if err != nil {
			return fmt.Errorf("%s: %w", *inPath, err)
		}
		if f.Assets == nil && len(f.Packs) == 0 {
			return fmt.Errorf("%s has no assets section", *inPath)
		}
		dir := filepath.Dir(*inPath)
		var entries []credits.Entry
		if f.Assets != nil {
			entries, err = credits.Collect(dir, f.Assets)
			if err != nil {
				return err
			}
		}
		entries, err = appendPackCredits(dir, f.Packs, entries)
		if err != nil {
			return err
		}
		if f.Assets == nil && len(entries) == 0 {
			return fmt.Errorf("%s has no assets section", *inPath)
		}
		md := credits.Markdown(entries)
		if *outPath == "" {
			_, err := a.stdout.Write(md)
			return err
		}
		if dir := filepath.Dir(*outPath); dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		return os.WriteFile(*outPath, md, 0o644)
	}
}

// appendPackCredits reads credit sections from import sidecars beside files installed by packs that are not already listed in entries.
func appendPackCredits(dir string, packs []project.Pack, entries []credits.Entry) ([]credits.Entry, error) {
	if len(packs) == 0 {
		return entries, nil
	}
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		seen[e.Asset] = true
	}
	for _, pk := range packs {
		for _, p := range pk.Paths() {
			if seen[p] || importsettings.IsSidecar(p) {
				continue
			}
			sidecar := importsettings.Path(p)
			data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(sidecar)))
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("credits: %w", err)
			}
			sf, err := importsettings.Parse(data)
			if err != nil {
				return nil, fmt.Errorf("credits: %w", loaderr.WithFile(err, sidecar))
			}
			if sf.Credit == nil {
				continue
			}
			seen[p] = true
			entries = append(entries, credits.Entry{Asset: p, Credit: *sf.Credit})
		}
	}
	slices.SortStableFunc(entries, func(a, b credits.Entry) int { return strings.Compare(a.Asset, b.Asset) })
	return entries, nil
}
