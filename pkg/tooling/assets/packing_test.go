package assets

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/assets/remote"
	"github.com/nsgo-dev/game/pkg/project"
)

func TestLayoutDeterministicAndCaps(t *testing.T) {
	d := &project.AssetDelivery{
		Main:        []string{"boot"},
		Subpackages: map[string][]string{"chapter": {"level"}},
		Remote:      []string{"music"},
		Caps:        &project.AssetCaps{Main: 10, Total: 15},
	}
	r, err := Layout(d, []Group{
		{Name: "music", Files: []File{{Path: "music.ogg", Bytes: 300}}},
		{Name: "level", Files: []File{{Path: "z.bin", Bytes: 4}, {Path: "a.bin", Bytes: 5}}},
		{Name: "boot", Files: []File{{Path: "boot.bin", Bytes: 8}}},
	})
	var capErr *CapExceededError
	if !errors.As(err, &capErr) || len(r.Violations) != 1 || r.Main.Bytes != 8 || r.Subpackages[0].Files[0].Path != "a.bin" {
		t.Fatalf("report = %+v, err=%v", r, err)
	}
	// TotalBytes sums main + subpackages (8 + 9 = 17); remote (300) is tracked in RemoteBytes only.
	if r.TotalBytes != 17 || r.RemoteBytes != 300 {
		t.Fatalf("total = %d remote = %d, want 17 / 300", r.TotalBytes, r.RemoteBytes)
	}
	// CapExceededError lists the largest files per package.
	msg := err.Error()
	for _, want := range []string{"total is 2 bytes over 15", "boot.bin", "a.bin", "z.bin"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error missing %q:\n%s", want, msg)
		}
	}
}

func TestLayoutRemoteExcludedFromPackageTotalCap(t *testing.T) {
	d := &project.AssetDelivery{
		Main:        []string{"boot"},
		Subpackages: map[string][]string{"chapter": {"level"}},
		Remote:      []string{"music"},
		Caps:        &project.AssetCaps{Main: 10, Total: 20},
	}
	r, err := Layout(d, []Group{
		{Name: "music", Files: []File{{Path: "music.ogg", Bytes: 1000}}},
		{Name: "level", Files: []File{{Path: "a.bin", Bytes: 9}}},
		{Name: "boot", Files: []File{{Path: "boot.bin", Bytes: 8}}},
	})
	if err != nil {
		t.Fatalf("remote files should not trip package total cap: %v", err)
	}
	if r.TotalBytes != 17 || r.RemoteBytes != 1000 {
		t.Fatalf("total=%d remote=%d, want 17/1000", r.TotalBytes, r.RemoteBytes)
	}
}

func TestLayoutUnmentionedGroupsStayInMain(t *testing.T) {
	r, err := Layout(nil, []Group{{Name: "b", Files: []File{{Path: "b", Bytes: 2}}}, {Name: "a", Files: []File{{Path: "a", Bytes: 1}}}})
	if err != nil || r.Main.Name != "main" || r.Main.Bytes != 3 || r.Main.Files[0].Path != "a" {
		t.Fatalf("report = %+v, err=%v", r, err)
	}
}

func TestLayoutSortsFilesAcrossGroupsAndKeepsInputs(t *testing.T) {
	ui := []File{{Path: "z.png", Bytes: 1}, {Path: "b.png", Bytes: 1}}
	r, err := Layout(nil, []Group{{Name: "ui", Files: ui}, {Name: "boot", Files: []File{{Path: "y.bin", Bytes: 1}}}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range r.Main.Files {
		got = append(got, f.Path)
	}
	if want := []string{"b.png", "y.bin", "z.png"}; !slices.Equal(got, want) {
		t.Fatalf("main files = %v, want %v", got, want)
	}
	if ui[0].Path != "z.png" {
		t.Fatalf("Layout reordered the caller's files: %v", ui)
	}
}

func TestLayoutRefusesSubpackageNamedMain(t *testing.T) {
	d := &project.AssetDelivery{Subpackages: map[string][]string{"main": {"level"}}}
	if _, err := Layout(d, []Group{{Name: "level", Files: []File{{Path: "a", Bytes: 1}}}}); err == nil {
		t.Fatal("a subpackage named main was merged into the main package")
	}
}

func TestLayoutForPlatformCollapsesWithoutSubpackages(t *testing.T) {
	d := &project.AssetDelivery{
		Main:        []string{"boot"},
		Subpackages: map[string][]string{"chapter1": {"level1"}},
		Remote:      []string{"music"},
		Caps:        &project.AssetCaps{Main: 20, Total: 20},
	}
	groups := []Group{
		{Name: "boot", Files: []File{{Path: "boot/a.bin", Bytes: 5}}},
		{Name: "level1", Files: []File{{Path: "level1/b.bin", Bytes: 10}}},
		{Name: "music", Files: []File{{Path: "music/c.ogg", Bytes: 50}}},
	}

	webReport, err := LayoutForPlatform("web", d, groups)
	if err != nil {
		t.Fatalf("LayoutForPlatform(web): %v", err)
	}
	if !webReport.Collapsed || len(webReport.Subpackages) != 0 || webReport.Main.Bytes != 15 || webReport.RemoteBytes != 50 {
		t.Fatalf("web report = %+v", webReport)
	}

	mpReport, err := LayoutForPlatform("miniprogram_wechat", d, groups)
	if err != nil {
		t.Fatalf("LayoutForPlatform(miniprogram_wechat): %v", err)
	}
	if mpReport.Collapsed || len(mpReport.Subpackages) != 1 || mpReport.Main.Bytes != 5 || mpReport.Subpackages[0].Bytes != 10 {
		t.Fatalf("miniprogram report = %+v", mpReport)
	}
	for _, target := range []string{"minigame_wechat", "minigame_douyin"} {
		t.Run(target, func(t *testing.T) {
			report, err := LayoutForPlatform(target, d, groups)
			if err != nil {
				t.Fatalf("LayoutForPlatform(%s): %v", target, err)
			}
			if report.Collapsed || len(report.Subpackages) != 1 || report.Main.Bytes != 5 || report.Subpackages[0].Bytes != 10 {
				t.Fatalf("%s report = %+v, want split subpackage", target, report)
			}
		})
	}
}

func TestSupportsSubpackagesIncludesMiniGames(t *testing.T) {
	for _, target := range []string{"minigame", "minigame_wechat", "minigame_douyin"} {
		if !SupportsSubpackages(target) {
			t.Errorf("SupportsSubpackages(%q) = false, want true", target)
		}
	}
	if SupportsSubpackages("minigame_other") == false {
		t.Fatal("SupportsSubpackages(minigame_other) = false, want target-prefix support")
	}
}

func TestPackageLargestFilesDeterministic(t *testing.T) {
	p := Package{
		Name: "main",
		Files: []File{
			{Path: "c.bin", Bytes: 10},
			{Path: "a.bin", Bytes: 20},
			{Path: "b.bin", Bytes: 20},
			{Path: "d.bin", Bytes: 5},
		},
	}
	got := p.LargestFiles(3)
	want := []File{{Path: "a.bin", Bytes: 20}, {Path: "b.bin", Bytes: 20}, {Path: "c.bin", Bytes: 10}}
	if !slices.Equal(got, want) {
		t.Fatalf("LargestFiles(3) = %+v, want %+v", got, want)
	}
	if p.Files[0].Path != "c.bin" {
		t.Fatal("LargestFiles mutated Package.Files")
	}
}

func TestMeasureDirAndApplyLayoutMiniProgramDeterministic(t *testing.T) {
	makePkg := func(t *testing.T) (pkgDir, remoteDir string, report Report) {
		t.Helper()
		root := t.TempDir()
		pkgDir = filepath.Join(root, "pkg")
		remoteDir = filepath.Join(root, "remote")

		write := func(rel string, data []byte) {
			p := filepath.Join(pkgDir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("app.json", []byte(`{"pages":["pages/index/index"],"subPackages":[{"root":"nsgo-app","name":"nsgo-app","pages":["index"]}]}`+"\n"))
		write("nsgo-app/app.wasm.br", bytes.Repeat([]byte("w"), 32))
		write("resources/boot/logo.bin", bytes.Repeat([]byte("b"), 16))
		write("resources/level1/map.bin", bytes.Repeat([]byte("1"), 24))
		write("resources/level2/map.bin", bytes.Repeat([]byte("2"), 20))
		write("resources/music/theme.ogg", bytes.Repeat([]byte("m"), 200))
		write("resources/icon.png", bytes.Repeat([]byte("i"), 8))

		groups, loose, err := MeasureDir(filepath.Join(pkgDir, "resources"))
		if err != nil {
			t.Fatalf("MeasureDir: %v", err)
		}
		if len(loose) != 1 || loose[0].Path != "icon.png" {
			t.Fatalf("loose = %+v, want icon.png", loose)
		}

		delivery := &project.AssetDelivery{
			Main:        []string{"boot"},
			Subpackages: map[string][]string{"chapter1": {"level1", "level2"}},
			Remote:      []string{"music"},
			Caps:        &project.AssetCaps{Main: 1024, Total: 4096},
		}
		planned, err := LayoutWithOptions(LayoutOptions{
			Platform:   "miniprogram_wechat",
			Delivery:   delivery,
			Groups:     groups,
			MainExtras: loose,
		})
		if err != nil {
			t.Fatalf("LayoutWithOptions: %v", err)
		}
		report, err = ApplyLayout(pkgDir, "miniprogram_wechat", delivery, planned, remoteDir, "https://cdn.example.com/game/")
		if err != nil {
			t.Fatalf("ApplyLayout: %v", err)
		}
		return pkgDir, remoteDir, report
	}

	pkg1, rem1, rep1 := makePkg(t)
	pkg2, rem2, rep2 := makePkg(t)

	// Subpackage files moved out of main resources/ into subpackages/chapter1/resources/.
	if _, err := os.Stat(filepath.Join(pkg1, "resources", "level1", "map.bin")); !os.IsNotExist(err) {
		t.Fatalf("level1/map.bin still in main resources/")
	}
	if _, err := os.Stat(filepath.Join(pkg1, "subpackages", "chapter1", "resources", "level1", "map.bin")); err != nil {
		t.Fatalf("level1/map.bin missing from subpackage: %v", err)
	}
	// Remote files removed from package and written with remote.yaml.
	if _, err := os.Stat(filepath.Join(pkg1, "resources", "music", "theme.ogg")); !os.IsNotExist(err) {
		t.Fatalf("music/theme.ogg still in package")
	}
	manifestBytes1, err := os.ReadFile(filepath.Join(rem1, remote.ManifestFile))
	if err != nil {
		t.Fatalf("read remote.yaml: %v", err)
	}
	manifest, err := remote.ParseManifest(manifestBytes1)
	if err != nil || len(manifest.Files) != 1 || manifest.Files[0].URI != "asset:music/theme.ogg" {
		t.Fatalf("parsed remote.yaml = %+v, err=%v", manifest, err)
	}

	// app.json preserves nsgo-app and declares chapter1.
	app1, err := os.ReadFile(filepath.Join(pkg1, "app.json"))
	if err != nil {
		t.Fatal(err)
	}
	var parsedApp struct {
		SubPackages []struct {
			Name  string   `json:"name"`
			Root  string   `json:"root"`
			Pages []string `json:"pages"`
		} `json:"subPackages"`
	}
	if err := json.Unmarshal(app1, &parsedApp); err != nil {
		t.Fatal(err)
	}
	if len(parsedApp.SubPackages) != 2 || parsedApp.SubPackages[0].Name != "nsgo-app" || parsedApp.SubPackages[1].Name != "chapter1" || parsedApp.SubPackages[1].Root != "subpackages/chapter1" {
		t.Fatalf("app.json subPackages = %+v", parsedApp.SubPackages)
	}

	// Determinism across repeated runs.
	app2, err := os.ReadFile(filepath.Join(pkg2, "app.json"))
	if err != nil {
		t.Fatal(err)
	}
	manifestBytes2, err := os.ReadFile(filepath.Join(rem2, remote.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(app1, app2) {
		t.Fatalf("app.json not deterministic:\n%s\nvs\n%s", app1, app2)
	}
	if !bytes.Equal(manifestBytes1, manifestBytes2) {
		t.Fatalf("remote.yaml not deterministic:\n%s\nvs\n%s", manifestBytes1, manifestBytes2)
	}
	if rep1.Format(5) != rep2.Format(5) {
		t.Fatalf("report format not deterministic:\n%s\nvs\n%s", rep1.Format(5), rep2.Format(5))
	}
}

func TestApplyLayoutGameJSONAndConflictProtection(t *testing.T) {
	t.Run("game.json subPackages and game.js stub", func(t *testing.T) {
		pkgDir := t.TempDir()
		write := func(rel string, data []byte) {
			p := filepath.Join(pkgDir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("game.json", []byte(`{"deviceOrientation":"portrait","subpackages":[{"name":"nsgo-app","root":"nsgo-app/"}]}`+"\n"))
		write("resources/boot/logo.bin", []byte("boot"))
		write("resources/level1/map.bin", []byte("level1"))

		groups, loose, err := MeasureDir(filepath.Join(pkgDir, "resources"))
		if err != nil {
			t.Fatal(err)
		}
		delivery := &project.AssetDelivery{
			Main:        []string{"boot"},
			Subpackages: map[string][]string{"chapter1": {"level1"}},
		}
		planned, err := LayoutWithOptions(LayoutOptions{
			Platform:   "miniprogram_wechat",
			Delivery:   delivery,
			Groups:     groups,
			MainExtras: loose,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ApplyLayout(pkgDir, "miniprogram_wechat", delivery, planned, "", ""); err != nil {
			t.Fatalf("ApplyLayout(game.json): %v", err)
		}
		if _, err := os.Stat(filepath.Join(pkgDir, "subpackages", "chapter1", "game.js")); err != nil {
			t.Fatalf("missing subpackages/chapter1/game.js: %v", err)
		}
		raw, err := os.ReadFile(filepath.Join(pkgDir, "game.json"))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Subpackages []struct {
				Name  string   `json:"name"`
				Root  string   `json:"root"`
				Pages []string `json:"pages"`
			} `json:"subpackages"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Subpackages) != 2 || doc.Subpackages[0].Name != "nsgo-app" || doc.Subpackages[1].Name != "chapter1" || doc.Subpackages[1].Root != "subpackages/chapter1/" || len(doc.Subpackages[1].Pages) != 0 {
			t.Fatalf("game.json subpackages = %+v", doc.Subpackages)
		}
	})

	t.Run("refuses clobbering existing manifest subpackage at different root", func(t *testing.T) {
		pkgDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(pkgDir, "resources", "level1"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkgDir, "app.json"), []byte(`{"subPackages":[{"name":"nsgo-app","root":"nsgo-app","pages":["index"]}]}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkgDir, "resources", "level1", "a.bin"), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		groups, loose, err := MeasureDir(filepath.Join(pkgDir, "resources"))
		if err != nil {
			t.Fatal(err)
		}
		delivery := &project.AssetDelivery{
			Subpackages: map[string][]string{"nsgo-app": {"level1"}},
		}
		planned, err := LayoutWithOptions(LayoutOptions{
			Platform:   "miniprogram_wechat",
			Delivery:   delivery,
			Groups:     groups,
			MainExtras: loose,
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = ApplyLayout(pkgDir, "miniprogram_wechat", delivery, planned, "", "")
		if err == nil || !strings.Contains(err.Error(), `conflicts with existing app.json entry`) {
			t.Fatalf("ApplyLayout err = %v, want manifest conflict error", err)
		}
	})
}
