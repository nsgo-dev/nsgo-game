package assets

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func TestMiniGameTargetsSupportSubpackagesThatNSGoLaysOut(t *testing.T) {
	for _, tc := range []struct {
		target           string
		supports, byNSGo bool
	}{
		{"minigame", true, true},
		{"minigame_wechat", true, true},
		{"minigame_douyin", true, true},
		{"miniprogram", true, false},
		{"miniprogram_wechat", true, false},
		{"web", false, false},
		{"macos_arm64", false, false},
	} {
		if got := SupportsSubpackages(tc.target); got != tc.supports {
			t.Errorf("SupportsSubpackages(%q) = %v, want %v", tc.target, got, tc.supports)
		}
		if got := NSGoLaysOutSubpackages(tc.target); got != tc.byNSGo {
			t.Errorf("NSGoLaysOutSubpackages(%q) = %v, want %v", tc.target, got, tc.byNSGo)
		}
	}
	rep, err := LayoutForPlatform("minigame_wechat", &project.AssetDelivery{Subpackages: map[string][]string{"chapter1": {"level1"}}}, []Group{{Name: "level1", Files: []File{{Path: "level1/a.bin", Bytes: 3}}}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Collapsed || len(rep.Subpackages) != 1 || rep.Subpackages[0].Name != "chapter1" {
		t.Fatalf("a mini game kept its subpackage apart: %+v", rep)
	}
}

func TestMiniGameSubpackagesNamesEachSubpackagesGroups(t *testing.T) {
	planned := Report{Subpackages: []Package{
		{Name: "music", Files: []File{{Path: "music/b.ogg", Bytes: 1}, {Path: "music/a.ogg", Bytes: 1}, {Path: "voice/x/y.ogg", Bytes: 1}}},
		{Name: "chapter1", Files: []File{{Path: "level1/map.tmx", Bytes: 1}}},
		{Name: "empty"},
	}}
	got, err := MiniGameSubpackages(planned)
	if err != nil {
		t.Fatal(err)
	}
	want := []project.NSGoMiniGameSubpackage{
		{Name: "chapter1", Resources: []string{"level1"}},
		{Name: "music", Resources: []string{"music", "voice"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MiniGameSubpackages = %+v, want %+v", got, want)
	}
	none, err := MiniGameSubpackages(Report{})
	if err != nil || none != nil {
		t.Fatalf("no subpackages = %+v, %v, want nil", none, err)
	}
}

func TestMiniGameSubpackagesRefusesNamesNSGoRefuses(t *testing.T) {
	files := []File{{Path: "g/a", Bytes: 1}}
	for _, name := range []string{"nsgo-app", "NSGO-APP", "_lead", "-lead", "has.dot", "has space", strings.Repeat("a", 65)} {
		if _, err := MiniGameSubpackages(Report{Subpackages: []Package{{Name: name, Files: files}}}); err == nil {
			t.Errorf("subpackage name %q accepted", name)
		}
	}
	if _, err := MiniGameSubpackages(Report{Subpackages: []Package{{Name: "Level", Files: files}, {Name: "level", Files: files}}}); err == nil {
		t.Error("two subpackages differing only in case accepted")
	}
	if _, err := MiniGameSubpackages(Report{Subpackages: []Package{{Name: strings.Repeat("a", 64), Files: files}, {Name: "a_b-1", Files: files}}}); err != nil {
		t.Errorf("valid names refused: %v", err)
	}
}

// TestApplyLayoutLeavesNSGosMiniGameLayout builds the package nsgo build writes for a mini game whose nsgo.yaml lists a subpackage: ApplyLayout must neither move nor re-declare anything, and measures the subpackage where NSGo put it.
func TestApplyLayoutLeavesNSGosMiniGameLayout(t *testing.T) {
	pkgDir := t.TempDir()
	gameJSON := `{"deviceOrientation":"portrait","subpackages":[{"name":"nsgo-app","root":"nsgo-app/"},{"name":"chapter1","root":"subpackages/chapter1/"}]}` + "\n"
	files := map[string]string{
		"game.js":                                 "require('nsgo/minigame.js')",
		"game.json":                               gameJSON,
		"nsgo-app/app.wasm.br":                    "wasm-bytes",
		"resources/boot/logo.bin":                 "boot",
		"resources/remote/big.bin":                "remote-bytes",
		"subpackages/chapter1/game.js":            "",
		"subpackages/chapter1/resources/level1/m": "level1-bytes",
	}
	for rel, body := range files {
		p := filepath.Join(pkgDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	delivery := &project.AssetDelivery{
		Main:        []string{"boot"},
		Subpackages: map[string][]string{"chapter1": {"level1"}},
		Remote:      []string{"remote"},
		Caps:        &project.AssetCaps{Main: 1 << 20},
	}
	planned, err := LayoutWithOptions(LayoutOptions{Platform: "minigame_wechat", Delivery: delivery, Groups: []Group{
		{Name: "boot", Files: []File{{Path: "boot/logo.bin", Bytes: 4}}},
		{Name: "level1", Files: []File{{Path: "level1/m", Bytes: 12}}},
		{Name: "remote", Files: []File{{Path: "remote/big.bin", Bytes: 12}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	remoteDir := t.TempDir()
	got, err := ApplyLayout(pkgDir, "minigame_wechat", delivery, planned, remoteDir, "https://cdn.example/")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(pkgDir, "game.json"))
	if err != nil || string(raw) != gameJSON {
		t.Fatalf("game.json changed (%v):\n%s", err, raw)
	}
	if _, err := os.Stat(filepath.Join(pkgDir, "subpackages", "chapter1", "resources", "level1", "m")); err != nil {
		t.Fatalf("NSGo's subpackage file moved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(pkgDir, "resources", "remote", "big.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a remote file stayed in the package: %v", err)
	}
	var names []string
	for _, sub := range got.Subpackages {
		names = append(names, sub.Name)
	}
	if !reflect.DeepEqual(names, []string{"chapter1", "nsgo-app"}) {
		t.Fatalf("measured subpackages = %v, want chapter1 and nsgo-app", names)
	}
	if got.Subpackages[0].Bytes != int64(len("level1-bytes")) {
		t.Fatalf("chapter1 measured %d bytes, want %d", got.Subpackages[0].Bytes, len("level1-bytes"))
	}
	if len(got.Remote) != 1 || got.Remote[0].Path != "remote/big.bin" {
		t.Fatalf("remote files = %+v", got.Remote)
	}
}

func TestFilterResourcesAppliesPresetFilterAndPruned(t *testing.T) {
	groups := []Group{
		{Name: "boot", Files: []File{{Path: "boot/logo.png", Bytes: 1}, {Path: "boot/notes.txt", Bytes: 2}}},
		{Name: "debug", Files: []File{{Path: "debug/overlay.png", Bytes: 3}}},
		{Name: "level1", Files: []File{{Path: "level1/map.tmj", Bytes: 4}, {Path: "level1/old.png", Bytes: 5}}},
	}
	loose := []File{{Path: "icon.png", Bytes: 6}, {Path: "readme.txt", Bytes: 7}}
	preset := project.Preset{Include: []string{"resources/**/*.png", "resources/**/*.tmj"}, Exclude: []string{"resources/debug/**"}}

	gotGroups, gotLoose := FilterResources(groups, loose, preset, []string{"resources/level1/old.png"})
	wantGroups := []Group{
		{Name: "boot", Files: []File{{Path: "boot/logo.png", Bytes: 1}}},
		{Name: "level1", Files: []File{{Path: "level1/map.tmj", Bytes: 4}}},
	}
	wantLoose := []File{{Path: "icon.png", Bytes: 6}}
	if !reflect.DeepEqual(gotGroups, wantGroups) || !reflect.DeepEqual(gotLoose, wantLoose) {
		t.Fatalf("FilterResources = %+v, %+v, want %+v, %+v", gotGroups, gotLoose, wantGroups, wantLoose)
	}
	if len(groups[0].Files) != 2 || len(groups) != 3 || len(loose) != 2 {
		t.Fatalf("FilterResources modified its inputs: %+v, %+v", groups, loose)
	}

	sameGroups, sameLoose := FilterResources(groups, loose, project.Preset{}, nil)
	if !reflect.DeepEqual(sameGroups, groups) || !reflect.DeepEqual(sameLoose, loose) {
		t.Fatalf("FilterResources without a filter = %+v, %+v, want the inputs", sameGroups, sameLoose)
	}
}
