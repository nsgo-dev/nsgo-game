package library_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
)

// writeIndex writes index as dir's index.yaml and returns dir.
func writeIndex(t *testing.T, index string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, library.IndexFileName), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func pack(name, description string) string {
	return "  - {name: " + name + ", kind: asset, packVersion: 1.0.0, description: " + description + ", license: CC0-1.0, source: " + name + ", sha256: " + testSum + "}\n"
}

func plugin(name, module, description string) string {
	return "  - {name: " + name + ", module: " + module + ", version: 1.0.0, engine: '^0.4', description: " + description + ", license: MIT, manifestSHA256: " + testSum + "}\n"
}

func TestProjectLocations(t *testing.T) {
	const shared = "https://example.com/shared/index.yaml"
	dir := filepath.Join("games", "clinic")
	for _, c := range []struct {
		libraries, want []string
	}{
		{nil, []string{shared}},
		{[]string{"https://studio.example.com/index.yaml", "../studio"}, []string{shared, "https://studio.example.com/index.yaml", filepath.Join("games", "studio")}},
		{[]string{"libs/index.yaml", shared}, []string{filepath.Join(dir, "libs", "index.yaml"), shared}},
	} {
		if got := library.ProjectLocations(dir, shared, c.libraries); !slices.Equal(got, c.want) {
			t.Errorf("ProjectLocations(%q) = %q, want %q", c.libraries, got, c.want)
		}
	}
}

func TestLibrariesMergeSearchesAndRefuseAmbiguousNames(t *testing.T) {
	shared := writeIndex(t, "version: 2\npacks:\n"+pack("dungeon-tiles", "Stone tiles.")+pack("ward-art", "Ward sprites.")+"plugins:\n"+plugin("healthkit", "example.com/healthkit", "Health component."))
	studio := writeIndex(t, "version: 2\npacks:\n"+pack("ward-art", "The studio's ward sprites.")+pack("music-box", "Ward music.")+"plugins:\n"+plugin("healthkit", "studio.example.com/healthkit", "The studio's health component.")+plugin("navkit", "studio.example.com/navkit", "Ward pathfinding."))
	libs, err := library.OpenAll(context.Background(), []string{shared, studio})
	if err != nil {
		t.Fatal(err)
	}

	type row struct{ name, location string }
	var packs []row
	for _, m := range libs.Search("", "ward") {
		packs = append(packs, row{m.Entry.Name, m.Library.Location})
	}
	sharedLoc, studioLoc := filepath.Join(shared, library.IndexFileName), filepath.Join(studio, library.IndexFileName)
	if want := []row{{"music-box", studioLoc}, {"ward-art", sharedLoc}, {"ward-art", studioLoc}}; !slices.Equal(packs, want) {
		t.Errorf("Search(ward) = %v, want %v", packs, want)
	}
	var plugins []row
	for _, m := range libs.SearchPlugins("") {
		plugins = append(plugins, row{m.Entry.Module, m.Library.Location})
	}
	if want := []row{{"example.com/healthkit", sharedLoc}, {"studio.example.com/healthkit", studioLoc}, {"studio.example.com/navkit", studioLoc}}; !slices.Equal(plugins, want) {
		t.Errorf("SearchPlugins() = %v, want %v", plugins, want)
	}

	if m, err := libs.Find("dungeon-tiles"); err != nil || m.Library.Location != sharedLoc {
		t.Errorf("Find(dungeon-tiles) = %v, %v", m.Library, err)
	}
	if m, err := libs.FindPlugin("navkit"); err != nil || m.Entry.Module != "studio.example.com/navkit" {
		t.Errorf("FindPlugin(navkit) = %+v, %v", m.Entry, err)
	}
	if _, err := libs.Find("nothing"); err == nil || !strings.Contains(err.Error(), `no pack "nothing"`) {
		t.Errorf("Find(nothing): %v", err)
	}
	if _, err := libs.FindPlugin("nothing"); err == nil || !strings.Contains(err.Error(), `no plugin "nothing"`) {
		t.Errorf("FindPlugin(nothing): %v", err)
	}

	var amb *library.AmbiguousError
	_, err = libs.Find("ward-art")
	if !errors.As(err, &amb) || amb.Kind != "pack" || amb.Name != "ward-art" || !slices.Equal(amb.Locations, []string{sharedLoc, studioLoc}) {
		t.Errorf("Find(ward-art): %v", err)
	}
	_, err = libs.FindPlugin("healthkit")
	if !errors.As(err, &amb) || amb.Kind != "plugin" || !slices.Equal(amb.Locations, []string{sharedLoc, studioLoc}) {
		t.Errorf("FindPlugin(healthkit): %v", err)
	}
	if !strings.Contains(err.Error(), `plugin "healthkit" is listed by 2 libraries`) {
		t.Errorf("FindPlugin(healthkit) error = %q", err)
	}

	// A directory and the index.yaml in it are one library, read once, so its names are not ambiguous with themselves.
	once, err := library.OpenAll(context.Background(), []string{shared, sharedLoc, studio})
	if err != nil || len(once) != 2 || once[0].Location != sharedLoc || once[1].Location != studioLoc {
		t.Fatalf("OpenAll of one library named twice = %v, %v", once, err)
	}
	if m, err := once.Find("dungeon-tiles"); err != nil || m.Library.Location != sharedLoc {
		t.Errorf("Find(dungeon-tiles) in one library named twice: %v", err)
	}

	if _, err := library.OpenAll(context.Background(), []string{shared, filepath.Join(t.TempDir(), "none")}); err == nil {
		t.Error("OpenAll read a missing library")
	}
}
