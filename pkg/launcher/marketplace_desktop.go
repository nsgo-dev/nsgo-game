//go:build !js && !wasm

package launcher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
)

const fallbackOfficialIndexURL = "https://raw.githubusercontent.com/nsgo-dev/nsgo-game/main/library/index.yaml"

func loadMarketplaceDesktop(sources []MarketplaceSourceInput) ([]MarketplaceSourceStatus, []MarketplaceItem) {
	statuses := make([]MarketplaceSourceStatus, 0, len(sources))
	var items []MarketplaceItem
	seenItem := map[string]bool{}

	for _, src := range sources {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		var lib *library.Library
		var err error
		displayLoc := src.Location

		if src.Location == "official" {
			displayLoc = library.DefaultIndex
			lib, err = library.Open(ctx, library.DefaultIndex)
			if err != nil {
				if lib2, err2 := library.Open(ctx, fallbackOfficialIndexURL); err2 == nil {
					lib, err = lib2, nil
					displayLoc = fallbackOfficialIndexURL
				}
			}
		} else {
			loc := src.Location
			if !strings.HasPrefix(loc, "http://") && !strings.HasPrefix(loc, "https://") {
				loc = expandHome(loc)
			}
			lib, err = library.Open(ctx, loc)
			if err == nil && lib != nil {
				displayLoc = lib.Location
			}
		}
		cancel()

		if err != nil {
			statuses = append(statuses, MarketplaceSourceStatus{
				Location:  shortenHome(displayLoc),
				ConfigKey: src.Location,
				Label:     src.Label,
				Official:  src.Official,
				Custom:    src.Custom,
				Error:     err.Error(),
			})
			continue
		}

		statuses = append(statuses, MarketplaceSourceStatus{
			Location:    shortenHome(displayLoc),
			ConfigKey:   src.Location,
			Label:       src.Label,
			Official:    src.Official,
			Custom:      src.Custom,
			PackCount:   len(lib.Index.Packs),
			PluginCount: len(lib.Index.Plugins),
		})

		for _, e := range lib.Index.Packs {
			kind := MarketplaceItemKind(e.Kind)
			id := fmt.Sprintf("%s:%s@%s", kind, e.Name, displayLoc)
			if seenItem[id] {
				continue
			}
			seenItem[id] = true

			review := lib.Review(e)
			if src.Official && e.Review != "" {
				review = e.Review
			} else if src.Official && review == library.ReviewCommunity {
				review = library.ReviewOfficial
			}
			signed := false
			publisher := ""
			if v, verr := lib.Verify(e.Name, nil, false); verr == nil && v.Signed {
				signed = true
				publisher = v.Publisher
			}
			items = append(items, MarketplaceItem{
				ID:             id,
				Kind:           kind,
				Name:           e.Name,
				Version:        e.PackVersion,
				Description:    e.Description,
				Tags:           slices.Clone(e.Tags),
				License:        e.License,
				Authors:        slices.Clone(e.Authors),
				Homepage:       e.Homepage,
				SHA256:         e.SHA256,
				Review:         review,
				Signed:         signed,
				Publisher:      publisher,
				SourceLocation: displayLoc,
				SourceLabel:    src.Label,
			})
		}

		for _, pe := range lib.Index.Plugins {
			id := fmt.Sprintf("%s:%s@%s", MarketKindPlugin, pe.Name, displayLoc)
			if seenItem[id] {
				continue
			}
			seenItem[id] = true
			review := library.ReviewCommunity
			if src.Official {
				review = library.ReviewOfficial
			}
			items = append(items, MarketplaceItem{
				ID:             id,
				Kind:           MarketKindPlugin,
				Name:           pe.Name,
				Version:        pe.Version,
				Description:    pe.Description,
				Tags:           slices.Clone(pe.Tags),
				License:        pe.License,
				Authors:        slices.Clone(pe.Authors),
				Homepage:       pe.Homepage,
				SHA256:         pe.ManifestSHA256,
				Module:         pe.Module,
				Engine:         pe.Engine,
				Review:         review,
				SourceLocation: displayLoc,
				SourceLabel:    src.Label,
			})
		}
	}

	slices.SortStableFunc(items, func(a, b MarketplaceItem) int {
		if a.Kind != b.Kind {
			return strings.Compare(string(a.Kind), string(b.Kind))
		}
		return strings.Compare(a.Name, b.Name)
	})
	return statuses, items
}

func installMarketplacePackDesktop(projectDir string, item MarketplaceItem, logf func(LogLevel, string)) error {
	dir := expandHome(strings.TrimSpace(projectDir))
	if dir == "" {
		return fmt.Errorf("project directory is empty")
	}
	gameYAMLPath := filepath.Join(dir, project.FileName)
	rawProj, err := os.ReadFile(gameYAMLPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", project.FileName, err)
	}
	projFile, err := project.Parse(rawProj)
	if err != nil {
		return fmt.Errorf("parse %s: %w", project.FileName, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	loc := item.SourceLocation
	if !strings.HasPrefix(loc, "http://") && !strings.HasPrefix(loc, "https://") {
		loc = expandHome(loc)
	}
	lib, err := library.Open(ctx, loc)
	if err != nil {
		return fmt.Errorf("open library %s: %w", item.SourceLocation, err)
	}
	if logf != nil {
		logf(LogInfo, fmt.Sprintf("verifying signature & trust for %s...", item.Name))
	}
	if _, err := lib.VerifyInProject(dir, projFile, item.Name); err != nil {
		return err
	}
	if logf != nil {
		logf(LogInfo, fmt.Sprintf("fetching %s v%s (sha256 %s)...", item.Name, item.Version, shortDigest(item.SHA256)))
	}
	pack, err := lib.Fetch(ctx, item.Name)
	if err != nil {
		return err
	}
	change, err := library.PlanInstall(os.DirFS(dir), projFile, pack, "")
	if err != nil {
		return err
	}
	if change.NoOp() {
		if logf != nil {
			logf(LogInfo, fmt.Sprintf("pack %s v%s is already up to date in %s", item.Name, item.Version, change.Pack.Dir))
		}
		return nil
	}
	undo, err := change.ApplyFiles(dir)
	if err != nil {
		return err
	}
	encoded, err := project.Encode(change.Project)
	if err != nil {
		return errors.Join(err, undo())
	}
	if err := os.WriteFile(gameYAMLPath, encoded, 0o644); err != nil {
		return errors.Join(err, undo())
	}
	if logf != nil {
		logf(LogSuccess, fmt.Sprintf("installed %s v%s into %s (%d files)", change.Pack.Name, change.Pack.PackVersion, change.Pack.Dir, len(change.Pack.Files)))
	}
	return nil
}

func removeMarketplacePackDesktop(projectDir, packName string, logf func(LogLevel, string)) error {
	dir := expandHome(strings.TrimSpace(projectDir))
	if dir == "" {
		return fmt.Errorf("project directory is empty")
	}
	gameYAMLPath := filepath.Join(dir, project.FileName)
	rawProj, err := os.ReadFile(gameYAMLPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", project.FileName, err)
	}
	projFile, err := project.Parse(rawProj)
	if err != nil {
		return fmt.Errorf("parse %s: %w", project.FileName, err)
	}
	change, err := library.PlanRemove(os.DirFS(dir), projFile, packName)
	if err != nil {
		return err
	}
	undo, err := change.ApplyFiles(dir)
	if err != nil {
		return err
	}
	encoded, err := project.Encode(change.Project)
	if err != nil {
		return errors.Join(err, undo())
	}
	if err := os.WriteFile(gameYAMLPath, encoded, 0o644); err != nil {
		return errors.Join(err, undo())
	}
	if logf != nil {
		logf(LogSuccess, fmt.Sprintf("removed pack %s (%d files removed)", packName, len(change.Remove)))
	}
	return nil
}

func shortDigest(h string) string {
	if len(h) > 12 {
		return h[:12] + "…"
	}
	return h
}
