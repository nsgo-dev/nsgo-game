//go:build !js && !wasm

package launcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
}
