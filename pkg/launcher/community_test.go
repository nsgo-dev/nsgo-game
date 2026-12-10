//go:build !js && !wasm

package launcher

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestFetchAwesomeNSGoCatalogAndCache(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/raw/scores.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"asOf": "2026-12-09",
			"entries": {
				"app:spruce": {"stars": 128, "likes": 3, "license": "MIT", "released": "2026-12-04", "repo": "yldm-tech/spruce", "activeWeeks": 5},
				"app:ember-vigil": {"stars": 42, "likes": 1, "license": "MIT", "released": "2026-11-30", "repo": "nsgo-dev/game-ember-vigil", "activeWeeks": 2}
			}
		}`))
	})
	// Simulate GitHub API returning an extra newly-submitted unscored app.
	mux.HandleFunc("/api/apps", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"name":"spruce.json"},{"name":"ember-vigil.json"},{"name":"kaji.json"}]`))
	})
	mux.HandleFunc("/raw/apps/spruce.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"slug": "spruce",
			"name": "Spruce",
			"author": "yldm-tech",
			"kind": "go",
			"group": "system",
			"platforms": ["mac", "win"],
			"url": "https://github.com/yldm-tech/spruce",
			"repo": "yldm-tech/spruce",
			"summary": {"zh-CN": "磁盘清理工具", "en": "Disk cleaner"},
			"description": {"zh-CN": "详细的磁盘清理介绍", "en": "Detailed disk cleaner description"},
			"icon": {"file": "spruce.webp"},
			"screenshot": "spruce.webp",
			"added": "2026-11-17T02:28:32Z"
		}`))
	})
	mux.HandleFunc("/raw/apps/ember-vigil.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"slug": "ember-vigil",
			"name": "Ember Vigil",
			"author": "nsgo-dev",
			"kind": "go",
			"group": "game",
			"platforms": ["mac", "win", "linux", "web"],
			"url": "https://nsgo-dev.github.io/game-ember-vigil/",
			"repo": "nsgo-dev/game-ember-vigil",
			"summary": {"zh-CN": "幸存者 2D 游戏", "en": "Survivors 2D game"},
			"description": {"zh-CN": "守住余烬直到黎明", "en": "Keep the last ember alive"},
			"icon": {"file": "ember-vigil.webp"},
			"screenshot": "ember-vigil.webp",
			"added": "2026-11-28T02:28:24Z"
		}`))
	})
	mux.HandleFunc("/raw/apps/kaji.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"slug": "kaji",
			"name": "Kaji",
			"author": "houko",
			"kind": "tsx",
			"group": "agents",
			"platforms": ["mac"],
			"url": "https://github.com/houko/kaji",
			"repo": "houko/kaji",
			"summary": {"zh-CN": "AI 编码工作台", "en": "AI coding workspace"},
			"description": {"zh-CN": "本地与远程 AI 编码工作台", "en": "Local & remote AI workspace"},
			"added": "2026-12-08T01:00:00Z"
		}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cat, err := fetchAwesomeNSGoCatalog(context.Background(), srv.URL+"/raw", srv.URL+"/api/apps", "https://awesomensgo.dev")
	if err != nil {
		t.Fatalf("fetchAwesomeNSGoCatalog failed: %v", err)
	}
	if cat.AsOf != "2026-12-09" {
		t.Fatalf("expected AsOf=2026-12-09, got %q", cat.AsOf)
	}
	if len(cat.Projects) != 3 {
		t.Fatalf("expected 3 projects (2 scored + 1 new from API), got %d", len(cat.Projects))
	}

	// Verify graceful fallback when GitHub API returns 403 rate limit.
	catRateLimited, err := fetchAwesomeNSGoCatalog(context.Background(), srv.URL+"/raw", srv.URL+"/403-not-found", "https://awesomensgo.dev")
	if err != nil {
		t.Fatalf("expected fallback to scores.json when API fails, got err: %v", err)
	}
	if len(catRateLimited.Projects) != 2 {
		t.Fatalf("expected 2 scored projects on API fallback, got %d", len(catRateLimited.Projects))
	}

	// Verify plain-text JSON cache round-trip.
	cacheFile := filepath.Join(t.TempDir(), "awesome-nsgo-cache.json")
	writeCommunityCache(cacheFile, cat)
	loaded, err := readCommunityCache(cacheFile)
	if err != nil || len(loaded.Projects) != 3 {
		t.Fatalf("cache round-trip failed: err=%v len=%d", err, len(loaded.Projects))
	}

	// Verify Launcher filters, sorting, detail view, and Clone & Import flow.
	projectsDir := t.TempDir()
	var clonedArgs []string
	l := New(Options{
		ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
		SeedDefaults: false,
		Hooks: Hooks{
			FetchCommunityProjects: func(cachedOnly bool) (CommunityCatalog, error) {
				if cachedOnly {
					return CommunityCatalog{}, os.ErrNotExist
				}
				return cat, nil
			},
			FetchCommunityRelease: func(repo string) (CommunityRelease, error) {
				return CommunityRelease{Repo: repo, NotFound: true}, nil
			},
			RunCommand: func(dir, name string, args []string, logf func(LogLevel, string)) error {
				clonedArgs = append([]string{name}, args...)
				dest := args[len(args)-1]
				_ = os.MkdirAll(dest, 0o755)
				_ = os.WriteFile(filepath.Join(dest, "go.mod"), []byte("module example.com/spruce\n\ngo 1.25\n\nrequire github.com/nsgo-dev/nsgo v0.5.0\n"), 0o644)
				_ = os.WriteFile(filepath.Join(dest, "nsgo.yaml"), []byte("name: Spruce\nid: dev.yldm.spruce\nversion: 0.1.0\n"), 0o644)
				return nil
			},
		},
	})
	defer l.Close()
	l.SetGamesDir(projectsDir)

	l.SetMode(ModeGame)
	l.Navigate(ViewCommunity)
	csGame := l.Community()
	if csGame.AllCount != 1 || len(csGame.Projects) != 1 || csGame.Projects[0].Slug != "ember-vigil" {
		t.Fatalf("Game mode should strictly filter to community games (expected ember-vigil only), got %+v", csGame)
	}
	l.SetCommunityPlatform("ios")
	if len(l.Community().Projects) != 0 {
		t.Fatalf("expected 0 games for platform=ios")
	}
	l.SetCommunityPlatform("web")
	if got := l.Community().Projects; len(got) != 1 || got[0].Slug != "ember-vigil" {
		t.Fatalf("platform=web filter mismatch: %+v", got)
	}

	// Switch to App mode: must exclude games and reset selection/filters.
	l.SetMode(ModeApp)
	cs := l.Community()
	if cs.AllCount != 2 || len(cs.Projects) != 2 {
		t.Fatalf("App mode should strictly exclude games (expected 2 apps: spruce & kaji), got %+v", cs)
	}
	// Default sort is "stars" (hot), so Spruce (128 stars) must come first.
	if cs.Projects[0].Slug != "spruce" {
		t.Fatalf("expected Spruce first under stars sort, got %q", cs.Projects[0].Slug)
	}
	if cs.Projects[0].ScreenshotURL != "https://awesomensgo.dev/shots/spruce.webp" {
		t.Fatalf("unexpected screenshot URL: %q", cs.Projects[0].ScreenshotURL)
	}

	l.SetCommunityGroup("agents")
	if got := l.Community().Projects; len(got) != 1 || got[0].Slug != "kaji" {
		t.Fatalf("group=agents filter mismatch: %+v", got)
	}
	l.SetCommunityGroup("all")
	l.SetCommunityKind("tsx")
	if got := l.Community().Projects; len(got) != 1 || got[0].Slug != "kaji" {
		t.Fatalf("kind=tsx filter mismatch: %+v", got)
	}
	l.SetCommunityKind("all")
	l.SetCommunitySort("newest")
	if got := l.Community().Projects; len(got) != 2 || got[0].Slug != "kaji" {
		t.Fatalf("sort=newest expected kaji first, got %+v", got)
	}
	l.SetCommunityQuery("磁盘")
	if got := l.Community().Projects; len(got) != 1 || got[0].Slug != "spruce" {
		t.Fatalf("query=磁盘 filter mismatch: %+v", got)
	}
	l.SetCommunityQuery("")

	l.OpenCommunityDetail("spruce")
	if !l.Community().HasSelected || l.Community().Selected.Name != "Spruce" {
		t.Fatalf("expected Spruce detail open")
	}
	l.CloneCommunityProject("spruce")
	if len(clonedArgs) < 4 || clonedArgs[0] != "git" || clonedArgs[1] != "clone" || !strings.Contains(strings.Join(clonedArgs, " "), "yldm-tech/spruce.git") {
		t.Fatalf("unexpected git clone args: %v", clonedArgs)
	}
	// Verify cloned project was automatically imported into the launcher workspace.
	foundImported := false
	for _, p := range l.Projects() {
		if p.Name == "Spruce" {
			foundImported = true
			break
		}
	}
	if !foundImported {
		t.Fatalf("expected cloned Spruce project to be imported into launcher workspace; projects=%+v", l.Projects())
	}
	l.CloseCommunityDetail()
	if l.Community().HasSelected {
		t.Fatalf("expected CloseCommunityDetail to clear selection")
	}
}

func TestCommunityPCReleaseSelectDownloadAndInstall(t *testing.T) {
	// 1. Verify platform/arch selection matches real NSGo GitHub Release naming.
	assets := []CommunityReleaseAsset{
		{Name: "appcast-macos_arm64.xml", DownloadURL: "https://example.invalid/appcast.xml"},
		{Name: "ember-vigil-0.1.0-macos-arm64.dmg.sha256", DownloadURL: "https://example.invalid/mac.sha256"},
		{Name: "ember-vigil-0.1.0-macos-arm64.dmg", Size: 19_000_000, DownloadURL: "https://example.invalid/mac-arm64.dmg"},
		{Name: "ember-vigil-0.1.0-macos-x64.dmg", Size: 19_100_000, DownloadURL: "https://example.invalid/mac-x64.dmg"},
		{Name: "ember-vigil-0.1.0-windows-x64-setup.exe", Size: 18_500_000, DownloadURL: "https://example.invalid/win-x64.exe"},
		{Name: "ember-vigil-0.1.0-windows-x64.zip", Size: 18_400_000, DownloadURL: "https://example.invalid/win-x64.zip"},
		{Name: "ember-vigil-0.1.0-windows-x64.msi", Size: 18_600_000, DownloadURL: "https://example.invalid/win-x64.msi"},
		{Name: "ember-vigil-0.1.0-windows-arm64-setup.exe", Size: 18_200_000, DownloadURL: "https://example.invalid/win-arm64.exe"},
		{Name: "ember-vigil-0.1.0-linux-x64.AppImage", Size: 18_900_000, DownloadURL: "https://example.invalid/linux-x64.AppImage"},
		{Name: "ember-vigil-0.1.0-linux-arm64.AppImage", Size: 18_100_000, DownloadURL: "https://example.invalid/linux-arm64.AppImage"},
		{Name: "ember-vigil-0.1.0-linux-arm64.deb", Size: 17_200_000, DownloadURL: "https://example.invalid/linux-arm64.deb"},
		{Name: "install.sh", DownloadURL: "https://example.invalid/install.sh"},
	}
	cases := []struct {
		goos, goarch, want string
	}{
		{"darwin", "arm64", "ember-vigil-0.1.0-macos-arm64.dmg"},
		{"darwin", "amd64", "ember-vigil-0.1.0-macos-x64.dmg"},
		// Installers (.msi, setup .exe) are never picked: the launcher would record the installer as the game.
		{"windows", "amd64", "ember-vigil-0.1.0-windows-x64.zip"},
		{"windows", "arm64", ""},
		{"linux", "amd64", "ember-vigil-0.1.0-linux-x64.AppImage"},
		{"linux", "arm64", "ember-vigil-0.1.0-linux-arm64.AppImage"},
	}
	for _, tc := range cases {
		got, ok := selectPCReleaseAsset(assets, tc.goos, tc.goarch)
		if tc.want == "" {
			if ok {
				t.Fatalf("selectPCReleaseAsset(%s/%s) = %q, want no asset", tc.goos, tc.goarch, got.Name)
			}
			continue
		}
		if !ok || got.Name != tc.want {
			t.Fatalf("selectPCReleaseAsset(%s/%s) = (%q, %v), want %q", tc.goos, tc.goarch, got.Name, ok, tc.want)
		}
	}

	// 2. Verify macOS hdiutil -plist mount point parser.
	samplePlist := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>system-entities</key><array>
<dict><key>dev-entry</key><string>/dev/disk4s1</string><key>mount-point</key><string>/Volumes/Ember Vigil 0.1.0</string></dict>
</array></dict></plist>`)
	if mp := parseHdiutilMountPoint(samplePlist); mp != "/Volumes/Ember Vigil 0.1.0" {
		t.Fatalf("parseHdiutilMountPoint = %q", mp)
	}

	// 3. Build a real zip release artifact and test fetchGitHubRelease + download + library discovery end-to-end.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	var innerEntry string
	switch runtime.GOOS {
	case "darwin":
		innerEntry = "Ember Vigil.app/Contents/MacOS/ember-vigil"
	case "windows":
		innerEntry = "ember-vigil.exe"
	default:
		innerEntry = "ember-vigil"
	}
	hdr := &zip.FileHeader{Name: innerEntry, Method: zip.Deflate}
	hdr.SetMode(0o755)
	fw, err := zw.CreateHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("#!/bin/sh\necho ember-vigil\n"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zipBytes := zipBuf.Bytes()

	var assetName string
	switch runtime.GOOS {
	case "darwin":
		assetName = "ember-vigil-0.1.0-macos-" + runtime.GOARCH + ".zip"
	case "windows":
		assetName = "ember-vigil-0.1.0-windows-" + runtime.GOARCH + ".zip"
	default:
		assetName = "ember-vigil-0.1.0-linux-" + runtime.GOARCH + ".zip"
	}

	mux := http.NewServeMux()
	var srvURL string
	mux.HandleFunc("/repos/nsgo-dev/game-ember-vigil/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"tag_name": "v0.1.0",
			"html_url": "https://github.com/nsgo-dev/game-ember-vigil/releases/tag/v0.1.0",
			"published_at": "2026-12-01T00:00:00Z",
			"assets": [
				{"name": "` + assetName + `.sha256", "size": 64, "browser_download_url": "` + srvURL + `/dl/sha"},
				{"name": "` + assetName + `", "size": 1024, "browser_download_url": "` + srvURL + `/dl/pkg.zip"}
			]
		}`))
	})
	zipSum := sha256.Sum256(zipBytes)
	mux.HandleFunc("/dl/sha", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(hex.EncodeToString(zipSum[:]) + "  " + assetName + "\n"))
	})
	mux.HandleFunc("/dl/pkg.zip", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBytes)
	})
	mux.HandleFunc("/repos/nsgo-dev/no-release/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux.HandleFunc("/repos/nsgo-dev/no-release/releases", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL

	// 404 repo returns NotFound=true cleanly without error.
	noRel, err := fetchGitHubRelease(context.Background(), srv.URL, "nsgo-dev/no-release", runtime.GOOS, runtime.GOARCH)
	if err != nil || !noRel.NotFound || noRel.HostAsset != nil {
		t.Fatalf("expected NotFound release for repo without releases, got rel=%+v err=%v", noRel, err)
	}

	// Valid repo resolves matching host asset.
	rel, err := fetchGitHubRelease(context.Background(), srv.URL, "nsgo-dev/game-ember-vigil", runtime.GOOS, runtime.GOARCH)
	if err != nil || rel.HostAsset == nil || rel.Tag != "v0.1.0" {
		t.Fatalf("fetchGitHubRelease failed: rel=%+v err=%v", rel, err)
	}
	if rel.HostAsset.SHA256URL != srv.URL+"/dl/sha" {
		t.Fatalf("expected the .sha256 sidecar to be attached to the host asset, got %q", rel.HostAsset.SHA256URL)
	}

	// End-to-end Launcher.DownloadCommunityProject -> installs into gamesDir -> visible in Game Library & Community InstalledBySlug.
	gamesDir := t.TempDir()
	l := New(Options{
		ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
		SeedDefaults: false,
		Hooks: Hooks{
			FetchCommunityProjects: func(cachedOnly bool) (CommunityCatalog, error) {
				if cachedOnly {
					return CommunityCatalog{}, os.ErrNotExist
				}
				return CommunityCatalog{
					Source: "test",
					Projects: []CommunityProject{{
						Slug:          "ember-vigil",
						Name:          "Ember Vigil",
						Author:        "nsgo-dev",
						Kind:          "go",
						Group:         "game",
						Platforms:     []string{"mac", "win", "linux", "web"},
						Repo:          "nsgo-dev/game-ember-vigil",
						URL:           "https://nsgo-dev.github.io/game-ember-vigil/",
						ScreenshotURL: "https://awesomensgo.dev/shots/ember-vigil.webp",
						Summary:       map[string]string{"zh-CN": "余烬守望", "en": "Ember Vigil"},
					}},
				}, nil
			},
			FetchCommunityRelease: func(repo string) (CommunityRelease, error) {
				return fetchGitHubRelease(context.Background(), srv.URL, repo, runtime.GOOS, runtime.GOARCH)
			},
			DownloadCommunityProject: downloadCommunityProjectDesktop,
		},
	})
	defer l.Close()
	l.SetGamesDir(gamesDir)
	l.SetMode(ModeGame)
	l.Navigate(ViewCommunity)

	l.DownloadCommunityProject("ember-vigil")

	cs := l.Community()
	inst, ok := cs.InstalledBySlug["ember-vigil"]
	if !ok {
		t.Fatalf("expected ember-vigil in Community().InstalledBySlug after download; games=%+v toast=%q", l.FilteredGames(), l.Toast())
	}
	if inst.Version != "v0.1.0" || inst.CoverURL != "https://awesomensgo.dev/shots/ember-vigil.webp" {
		t.Fatalf("unexpected installed LibraryGame metadata: %+v", inst)
	}
	if _, err := os.Stat(expandHome(inst.Path)); err != nil {
		t.Fatalf("installed game path %q missing on disk: %v", inst.Path, err)
	}
	// Verify plain-text YAML manifest exists and DiscoverLocalGames does not duplicate the .app entry.
	manifestPath := filepath.Join(gamesDir, ".nsgo-library", "ember-vigil.yaml")
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("expected plain-text library manifest %s: %v", manifestPath, err)
	}
	discovered, _ := DiscoverLocalGames(gamesDir, nil)
	if len(discovered) != 1 {
		t.Fatalf("expected exactly 1 deduplicated game from DiscoverLocalGames, got %d: %+v", len(discovered), discovered)
	}

	// A later community install rescans the library; another game that is running must stay running so its Stop action remains reachable.
	otherExe := filepath.Join(gamesDir, "other-game", "other-game")
	if err := os.MkdirAll(filepath.Dir(otherExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherExe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeInstalledLibraryManifest(gamesDir, installedLibraryManifest{Slug: "other-game", Title: "Other Game", Path: otherExe}); err != nil {
		t.Fatal(err)
	}
	l.mu.Lock()
	l.games = append(l.games, LibraryGame{ID: "other-game", Title: "Other Game", Path: otherExe, State: GameRunning})
	l.mu.Unlock()
	l.DownloadCommunityProject("ember-vigil")
	var other LibraryGame
	l.mu.Lock()
	for _, g := range l.games {
		if g.ID == "other-game" {
			other = g
		}
	}
	l.mu.Unlock()
	if other.State != GameRunning {
		t.Fatalf("expected running state to survive the library rescan, got %+v toast=%q", other, l.Toast())
	}
}

func TestCommunityDownloadDoesNotRemountCardsOrImages(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "launcher.yaml")
	cfg := DefaultConfig()
	cfg.GamesDir = filepath.Join(tmp, "games")
	if err := SaveConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	var dlTriggered string
	l := New(Options{
		ConfigPath:   cfgPath,
		SeedDefaults: false,
		Hooks: Hooks{
			FetchCommunityRelease: func(repo string) (CommunityRelease, error) {
				return CommunityRelease{
					Repo: repo,
					Tag:  "v1.0.0",
					HostAsset: &CommunityReleaseAsset{
						Name:        "govault-1.0.0-macos-arm64.dmg",
						Size:        1024,
						DownloadURL: "https://example.invalid/govault.dmg",
					},
				}, nil
			},
			DownloadCommunityProject: func(project CommunityProject, release CommunityRelease, gamesDir string, lang Language, onProgress func(CommunityDownloadProgress), logf func(LogLevel, string)) (CommunityInstallResult, error) {
				dlTriggered = project.Slug
				return CommunityInstallResult{}, os.ErrPermission
			},
			FetchCommunityProjects: func(cachedOnly bool) (CommunityCatalog, error) {
				if cachedOnly {
					return CommunityCatalog{}, os.ErrNotExist
				}
				return CommunityCatalog{
					Source: "test",
					AsOf:   "2026-12-09",
					Projects: []CommunityProject{
						{
							Slug:          "gallery",
							Name:          "Gallery",
							Author:        "oneo-me",
							Kind:          "go",
							Group:         "dev",
							Platforms:     []string{"mac", "win", "linux"},
							Repo:          "nsgo-dev/nsgo",
							ScreenshotURL: "https://awesomensgo.dev/shots/gallery.webp",
							IconURL:       "https://awesomensgo.dev/icons/gallery.png",
							Stars:         995,
							Summary:       map[string]string{"zh-CN": "NSGo 官方组件画廊"},
						},
						{
							Slug:          "govault",
							Name:          "GoVault",
							Author:        "txchen",
							Kind:          "go",
							Group:         "system",
							Platforms:     []string{"mac", "win", "linux"},
							Repo:          "txchen/govault",
							ScreenshotURL: "https://awesomensgo.dev/shots/govault.webp",
							IconURL:       "https://awesomensgo.dev/icons/govault.png",
							Stars:         357,
							Summary:       map[string]string{"zh-CN": "桌面密码客户端"},
						},
					},
				}, nil
			},
		},
	})
	defer l.Close()
	l.SetMode(ModeApp)
	l.Navigate(ViewCommunity)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return LauncherView(cx, l)
	}, nsgotest.Size(1440, 900))
	app.Settle()

	// Verify both cards mounted and record the grid mount count before downloading.
	if !app.Exists("id:community-card-gallery") || !app.Exists("id:community-card-govault") {
		t.Fatalf("expected both community cards mounted before download")
	}
	buildsBefore := communityGridBuilds.Load()

	// Verify pressing the Download PC button inside the memoized action slot actually triggers download without opening the detail view!
	app.Press("id:community-download-govault")
	app.Settle()
	if dlTriggered != "govault" {
		t.Fatalf("expected pressing id:community-download-govault to trigger DownloadCommunityProject, got %q (detail=%v)", dlTriggered, l.Community().HasSelected)
	}
	if l.Community().HasSelected {
		t.Fatalf("pressing download button on card should not open detail view")
	}

	// Simulate rapid download progress ticks (1% -> 6% -> 42% -> 99%).
	for _, pct := range []int{1, 6, 42, 99} {
		l.mu.Lock()
		l.communityDlSlug = "gallery"
		l.communityDlStage = "downloading"
		l.communityDlPct = pct
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		app.Settle()
	}

	// Grid must NOT have rebuilt/remounted any card or core.Image during progress updates!
	if buildsAfter := communityGridBuilds.Load(); buildsAfter != buildsBefore {
		t.Fatalf("community grid remounted %d times during download progress ticks (would flicker all card images)", buildsAfter-buildsBefore)
	}
	if !app.Exists("id:community-card-gallery") || !app.Exists("id:community-card-govault") {
		t.Fatalf("expected community cards to remain mounted during download")
	}
	if !app.Exists("下载 99%") {
		t.Fatalf("expected downloading card action pill to reflect live progress 99%%")
	}
}

func TestInstallDownloadedTarGzArtifactAndMonorepoGuard(t *testing.T) {
	// 1. Monorepo CLI repo (nsgo-dev/nsgo) must not be offered as a standalone PC app download.
	gallery := CommunityProject{
		Slug:      "nsgo-gallery",
		Name:      "Gallery",
		Repo:      "nsgo-dev/nsgo",
		Platforms: []string{"mac", "win", "linux", "web"},
	}
	if gallery.supportsHostPC() {
		t.Fatalf("expected nsgo-dev/nsgo monorepo entry to not offer direct PC CLI tarball download")
	}

	// 2. Real .tar.gz containing a macOS .app bundle extracts to gamesDir/<Name>.app instead of leaving .tar.gz.
	tmp := t.TempDir()
	gamesDir := filepath.Join(tmp, "games")
	if err := os.MkdirAll(gamesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tgzApp := filepath.Join(tmp, "demo_darwin_arm64.tar.gz")
	writeTestTarGz(t, tgzApp, map[string]struct {
		mode int64
		body []byte
	}{
		"DemoApp.app/Contents/Info.plist":    {mode: 0o644, body: []byte("<plist></plist>")},
		"DemoApp.app/Contents/MacOS/DemoApp": {mode: 0o755, body: []byte{0xcf, 0xfa, 0xed, 0xfe, 0x00}},
	})
	installedApp, err := installDownloadedPCArtifact(tgzApp, gamesDir, "demo-app", "darwin")
	if err != nil {
		t.Fatalf("installDownloadedPCArtifact(.tar.gz .app) failed: %v", err)
	}
	if filepath.Base(installedApp) != "DemoApp.app" {
		t.Fatalf("expected extracted DemoApp.app, got %q", installedApp)
	}
	if _, err := os.Stat(filepath.Join(installedApp, "Contents", "MacOS", "DemoApp")); err != nil {
		t.Fatalf("expected extracted executable inside .app: %v", err)
	}

	// 3. Real .tar.gz containing a standalone binary extracts the binary (not the .tar.gz archive). The launcher installs for the host it runs on, whose file system decides how an executable is recognised: Windows keeps no executable bits, so there the binary is an .exe.
	tool, toolBody := "mytool", []byte{0xcf, 0xfa, 0xed, 0xfe, 0x01}
	switch runtime.GOOS {
	case "windows":
		tool, toolBody = "mytool.exe", []byte("MZ\x90\x00")
	case "linux":
		toolBody = []byte{0x7f, 'E', 'L', 'F', 0x02}
	}
	tgzBin := filepath.Join(tmp, "tool_"+runtime.GOOS+"_"+runtime.GOARCH+".tar.gz")
	writeTestTarGz(t, tgzBin, map[string]struct {
		mode int64
		body []byte
	}{
		"README.md": {mode: 0o755, body: []byte("# Readme")},
		tool:        {mode: 0o755, body: toolBody},
	})
	installedBin, err := installDownloadedPCArtifact(tgzBin, gamesDir, "mytool", runtime.GOOS)
	if err != nil {
		t.Fatalf("installDownloadedPCArtifact(.tar.gz bin) failed: %v", err)
	}
	if filepath.Base(installedBin) != tool {
		t.Fatalf("expected extracted native binary %s, got %q", tool, installedBin)
	}

	// 4. When /releases/latest has no PC assets (e.g. Kando v0.78.x tag-only release), fetchGitHubRelease falls back to /releases?per_page=15 and selects the newest release with a desktop asset.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/yldm-tech/Kando/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v0.78.6","assets":[]}`))
		case "/repos/yldm-tech/Kando/releases":
			_, _ = w.Write([]byte(`[
				{"tag_name":"v0.78.6","assets":[]},
				{"tag_name":"v1.11.4","assets":[
					{"name":"kando-1.11.4-macos-arm64.dmg","size":24000000,"browser_download_url":"https://example.invalid/kando.dmg"}
				]}
			]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rel, err := fetchGitHubRelease(context.Background(), srv.URL, "yldm-tech/Kando", "darwin", "arm64")
	if err != nil {
		t.Fatalf("fetchGitHubRelease fallback failed: %v", err)
	}
	if rel.Tag != "v1.11.4" || rel.HostAsset == nil || rel.HostAsset.Name != "kando-1.11.4-macos-arm64.dmg" {
		t.Fatalf("expected fallback to v1.11.4 macOS dmg, got %+v", rel)
	}
}

func TestCommunityPlatformFilterNativeToggleAndSystemApps(t *testing.T) {
	appsDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(appsDir, "Kando.app", "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	projects := []CommunityProject{
		{Slug: "nsgo-gallery", Name: "Gallery", Group: "dev", Repo: "nsgo-dev/nsgo", Platforms: []string{"mac", "ios", "web"}, Stars: 995},
		{Slug: "kando", Name: "Kando", Group: "media", Repo: "yldm-tech/Kando", Platforms: []string{"mac", "win", "linux"}, Stars: 128},
		{Slug: "bowerbird", Name: "Bowerbird", Group: "media", Repo: "bowerbird-lab/bowerbird", Platforms: []string{"android"}, Stars: 30},
		{Slug: "freeview", Name: "FreeView", Group: "media", Repo: "OUBIGFA/FreeView", Platforms: []string{"win"}, Stars: 20},
	}

	sysFound := discoverInstalledAppsInDirs(projects, []string{appsDir})
	if sysFound["kando"] != filepath.Join(appsDir, "Kando.app") {
		t.Fatalf("expected Kando.app discovered, got %+v", sysFound)
	}

	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "launcher.yaml")
	cfg := DefaultConfig()
	cfg.GamesDir = filepath.Join(tmp, "games")
	_ = SaveConfig(cfgPath, cfg)

	var openedPath string
	l := New(Options{
		ConfigPath:   cfgPath,
		SeedDefaults: false,
		Hooks: Hooks{
			FetchCommunityProjects: func(cachedOnly bool) (CommunityCatalog, error) {
				if cachedOnly {
					return CommunityCatalog{}, os.ErrNotExist
				}
				return CommunityCatalog{Source: "test", Projects: projects}, nil
			},
			DiscoverInstalledApps: func(ps []CommunityProject) map[string]string {
				return discoverInstalledAppsInDirs(ps, []string{appsDir})
			},
			RevealPath: func(path string) error {
				openedPath = path
				return nil
			},
		},
	})
	defer l.Close()
	l.SetMode(ModeApp)
	l.Navigate(ViewCommunity)

	if got := len(l.Community().Projects); got != 4 {
		t.Fatalf("expected all 4 apps initially, got %d", got)
	}
	if l.Community().SystemApps["kando"] == "" {
		t.Fatalf("expected Kando recognized in Community().SystemApps")
	}
	l.OpenSystemCommunityApp("kando")
	if openedPath != filepath.Join(appsDir, "Kando.app") {
		t.Fatalf("expected OpenSystemCommunityApp to open Kando.app, got %q", openedPath)
	}

	// Platform filter works in App mode too.
	l.SetCommunityPlatform("android")
	if ps := l.Community().Projects; len(ps) != 1 || ps[0].Slug != "bowerbird" {
		t.Fatalf("expected android platform filter to return bowerbird, got %+v", ps)
	}
	l.SetCommunityPlatform("all")

	// Native toggle filters to host OS native apps only (excludes Gallery CLI-only & Android-only).
	l.SetCommunityNativeOnly(true)
	ps := l.Community().Projects
	for _, p := range ps {
		if p.Slug == "nsgo-gallery" || p.Slug == "bowerbird" {
			t.Fatalf("native toggle should exclude %s, got %+v", p.Slug, ps)
		}
	}
	if runtime.GOOS == "darwin" && (len(ps) != 1 || ps[0].Slug != "kando") {
		t.Fatalf("on macOS, native toggle should keep only Kando, got %+v", ps)
	}
}

func writeTestTarGz(t *testing.T, dst string, files map[string]struct {
	mode int64
	body []byte
}) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, spec := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name: name,
			Mode: spec.mode,
			Size: int64(len(spec.body)),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(spec.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCommunityLiveMacOSVisualAcceptance(t *testing.T) {
	outDir := os.Getenv("COMMUNITY_VISUAL_OUT")
	if outDir == "" {
		t.Skip("set COMMUNITY_VISUAL_OUT to capture live awesome-nsgo macOS screenshots")
	}
	l := New(Options{
		ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
		SeedDefaults: false,
		AsyncHooks:   true,
	})
	defer l.Close()
	l.Navigate(ViewCommunity)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return LauncherView(cx, l)
	}, nsgotest.Size(1440, 900))
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if l.Community().AllCount > 10 && !l.Community().Loading {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if l.Community().AllCount < 1 {
		t.Fatalf("expected live awesome-nsgo catalog >= 1 game, got %d (err=%q)", l.Community().AllCount, l.Community().Error)
	}
	t.Logf("live awesome-nsgo loaded %d projects (asOf=%s)", l.Community().AllCount, l.Community().AsOf)
	app.Settle()
	time.Sleep(800 * time.Millisecond)
	app.Screenshot(filepath.Join(outDir, "01-community-grid"))

	l.OpenCommunityDetail(l.Community().Projects[0].Slug)
	app.Settle()
	time.Sleep(500 * time.Millisecond)
	app.Screenshot(filepath.Join(outDir, "02-community-detail"))

	l.CloseCommunityDetail()
	l.SetMode(ModeApp)
	l.Navigate(ViewCommunity)
	app.Settle()
	time.Sleep(800 * time.Millisecond)
	app.Screenshot(filepath.Join(outDir, "03-community-app-grid"))
}
