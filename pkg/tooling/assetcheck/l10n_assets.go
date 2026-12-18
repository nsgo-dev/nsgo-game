package assetcheck

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"go.yaml.in/yaml/v3"
)

// checkL10nAssetManifests validates every localized asset manifest declared in
// game.yaml's l10n.assetManifests section: each manifest must parse strictly
// with l10n.ParseAssetManifest, every referenced variant file must exist
// relative to the project root (errors in Report.Problems), and missing
// per-locale variants reported by l10n.AssetCatalog.CheckMissing against the
// project's string-table locales are listed as warnings in Report.Warnings.
func (c *checker) checkL10nAssetManifests(gameYAMLs []string) {
	for _, gp := range gameYAMLs {
		data, err := fs.ReadFile(c.fsys, gp)
		if err != nil {
			continue
		}
		pf, err := project.Parse(data)
		if err != nil || pf.L10n == nil || len(pf.L10n.AssetManifests) == 0 {
			continue
		}
		projRoot := path.Dir(gp)
		cat := l10n.NewAssetCatalog("")
		var (
			firstManifest   string
			firstAssetsLine int
		)

		for _, rel := range pf.L10n.AssetManifests {
			mp := path.Clean(path.Join(projRoot, rel))
			// A missing manifest file is already reported by checkRefs at its game.yaml line.
			if _, statErr := fs.Stat(c.fsys, mp); errors.Is(statErr, fs.ErrNotExist) {
				continue
			}
			mdata, ok := c.readFile(mp)
			if !ok {
				continue
			}
			c.report.AssetManifests++
			m, err := l10n.ParseAssetManifest(mdata)
			if err != nil {
				if le, ok := loaderr.As(err); ok {
					msg := le.Problem
					if le.Field != "" {
						msg = le.Field + ": " + msg
					}
					c.problemAt(mp, le.Line, le.Column, "%s", msg)
				} else {
					c.yamlError(mp, mdata, err)
				}
				continue
			}

			var root yaml.Node
			_ = yaml.Unmarshal(mdata, &root)
			lines := yamlLineCount(mdata)
			for _, name := range slices.Sorted(maps.Keys(m.Assets)) {
				variants := m.Assets[name]
				for _, loc := range slices.Sorted(maps.Keys(variants)) {
					variantPath := variants[loc]
					line := min(yamlLine(&root, []string{"assets", name, loc}), lines)
					c.fileRef(mp, line, projRoot, variantPath, fmt.Sprintf("localized asset %q (%s)", name, loc))
				}
			}

			if err := cat.ApplyAssetManifest(m); err != nil {
				c.problem(mp, 0, "%v", err)
				continue
			}
			if firstManifest == "" {
				firstManifest = mp
				firstAssetsLine = min(yamlLine(&root, []string{"assets"}), lines)
				if firstAssetsLine <= 0 {
					firstAssetsLine = 1
				}
			}
		}

		if firstManifest == "" || len(cat.Names()) == 0 {
			continue
		}

		locales := c.stringTableLocales(projRoot)
		for _, rep := range cat.CheckMissing(locales...) {
			if rep.Complete() {
				continue
			}
			word := "variants"
			if len(rep.Missing) == 1 {
				word = "variant"
			}
			c.warning(firstManifest, firstAssetsLine, "locale %q: missing %d of %d localized asset %s (%.0f%% coverage): %s",
				rep.Locale, len(rep.Missing), rep.TotalAssets, word, rep.Coverage*100, strings.Join(rep.Missing, ", "))
		}
	}
}

func (c *checker) stringTableLocales(projRoot string) []string {
	pl := c.localeTables[projRoot]
	if pl == nil || len(pl.files) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(pl.files))
	out := make([]string, 0, len(pl.files))
	for _, tf := range pl.files {
		if tf.table == nil || tf.table.Locale == "" {
			continue
		}
		if _, dup := seen[tf.table.Locale]; !dup {
			seen[tf.table.Locale] = struct{}{}
			out = append(out, tf.table.Locale)
		}
	}
	slices.Sort(out)
	return out
}
