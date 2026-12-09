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

func TestFetchAwesomeNSGoComponentsCatalogAndCache(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/scores.json":
			_, _ = w.Write([]byte(`{
				"asOf": "2026-12-09",
				"entries": {
					"ui:nsgo-ui": {"stars": 820, "repo": "nsgo-dev/nsgo"},
					"ui:nsgo-kubai-icons": {"stars": 145, "repo": "nsgo-dev/nsgo-icons-kubai"},
					"plugin:nsgo-media": {"stars": 92, "repo": "oneo-me/nsgo-media"}
				}
			}`))
		case "/ui/nsgo-ui.json":
			_, _ = w.Write([]byte(`{
				"slug": "nsgo-ui",
				"name": "NSGo UI",
				"author": "oneo-me",
				"tag": "theme",
				"surface": "both",
				"summary": {"zh-CN": "NSGo 内置带样式组件库", "en": "NSGo built-in styled UI kit"},
				"repo": "nsgo-dev/nsgo",
				"url": "https://github.com/nsgo-dev/nsgo/tree/main/ui",
				"homepage": "https://nsgo.dev/docs/ui/",
				"screenshot": "nsgo-ui.webp"
			}`))
		case "/ui/nsgo-kubai-icons.json":
			_, _ = w.Write([]byte(`{
				"slug": "nsgo-kubai-icons",
				"name": "NSGo Kubai Icons",
				"author": "oneo-me",
				"tag": "icons",
				"surface": "go",
				"summary": {"zh-CN": "2871 个 Kubai 矢量图标", "en": "2,871 Kubai icons for NSGo"},
				"repo": "nsgo-dev/nsgo-icons-kubai",
				"url": "https://github.com/nsgo-dev/nsgo-icons-kubai",
				"homepage": "https://nsgo-dev.github.io/nsgo-icons-kubai/",
				"screenshot": "nsgo-kubai-icons.webp"
			}`))
		case "/plugins/ui-chat.json":
			_, _ = w.Write([]byte(`{
				"slug": "ui-chat",
				"name": "Chat",
				"mark": "Ch",
				"official": true,
				"surface": "both",
				"package": "ui/chat",
				"tags": ["ai", "chat", "onevra"],
				"summary": {"zh-CN": "Onevra 风格 AI 对话组件", "en": "Onevra AI conversation UI", "ja": "Onevra AI チャット UI"}
			}`))
		case "/plugins/datatable.json":
			_, _ = w.Write([]byte(`{
				"slug": "datatable",
				"name": "Data table",
				"mark": "Dt",
				"official": true,
				"surface": "both",
				"package": "base/datatable",
				"tags": ["table", "virtualized"],
				"doc": "lists#tables",
				"summary": {"zh-CN": "百万行虚拟化表格", "en": "Virtualized table of a million rows"}
			}`))
		case "/plugins/nsgo-media.json":
			_, _ = w.Write([]byte(`{
				"slug": "nsgo-media",
				"name": "NSGo Media",
				"mark": "Nm",
				"official": false,
				"surface": "go",
				"import": "github.com/oneo-me/nsgo-media",
				"tags": ["video", "ffmpeg"],
				"docs": "https://media.nsgo.dev/",
				"summary": {"zh-CN": "FFmpeg 视频播放器核心", "en": "FFmpeg video player core"}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cat, err := fetchAwesomeNSGoComponentsCatalog(
		context.Background(),
		srv.URL,
		"",
		"",
		"https://awesomensgo.dev",
		defaultNSGoRegistryComponents(),
	)
	if err != nil {
		t.Fatalf("fetchAwesomeNSGoComponentsCatalog failed: %v", err)
	}
	if cat.AsOf != "2026-12-09" {
		t.Fatalf("expected asOf 2026-12-09, got %q", cat.AsOf)
	}
	// 8 copyables (ui-chat merged into component:chat, not duplicated) + 2 UI kits + 2 modules = 12
	if len(cat.Items) != 12 {
		t.Fatalf("expected 12 merged items, got %d", len(cat.Items))
	}

	byID := map[string]NSGoComponent{}
	for _, it := range cat.Items {
		byID[it.ID] = it
	}
	if _, dup := byID["module:ui-chat"]; dup {
		t.Fatalf("expected module:ui-chat to be merged into component:chat, not duplicated")
	}
	chat := byID["component:chat"]
	if chat.Summary["ja"] == "" || !chat.Copyable || chat.InstallSpec != "chat" {
		t.Fatalf("expected component:chat enriched with multilingual summary, got %+v", chat)
	}
	kubai := byID["ui:nsgo-kubai-icons"]
	if kubai.ModulePath != "github.com/nsgo-dev/nsgo-icons-kubai" || kubai.InstallSpec != "github.com/nsgo-dev/nsgo-icons-kubai" {
		t.Fatalf("unexpected kubai module path: %+v", kubai)
	}
	if kubai.ScreenshotURL != "https://awesomensgo.dev/shots/nsgo-kubai-icons.webp" || kubai.Stars != 145 {
		t.Fatalf("unexpected kubai screenshot/stars: %+v", kubai)
	}
	nsgoUI := byID["ui:nsgo-ui"]
	if nsgoUI.ModulePath != "" || nsgoUI.ImportPath != "github.com/nsgo-dev/nsgo/ui" {
		t.Fatalf("nsgo-ui should be built-in package, got %+v", nsgoUI)
	}
	dt := byID["module:datatable"]
	if dt.DocsURL != "https://nsgo.dev/docs/lists#tables" || dt.ImportPath != "github.com/nsgo-dev/nsgo/base/datatable" {
		t.Fatalf("unexpected datatable fields: %+v", dt)
	}
	media := byID["module:nsgo-media"]
	if media.ModulePath != "github.com/oneo-me/nsgo-media" || media.Stars != 92 || media.DocsURL != "https://media.nsgo.dev/" {
		t.Fatalf("unexpected media fields: %+v", media)
	}

	// Verify disk cache round-trip.
	cacheFile := filepath.Join(t.TempDir(), "nsgo-components-cache.json")
	writeComponentsCache(cacheFile, cat)
	reloaded, err := readComponentsCache(cacheFile)
	if err != nil {
		t.Fatalf("readComponentsCache failed: %v", err)
	}
	if len(reloaded.Items) != len(cat.Items) || reloaded.AsOf != cat.AsOf {
		t.Fatalf("cache round-trip mismatch: got %d items / %q", len(reloaded.Items), reloaded.AsOf)
	}
}

func TestParseNSGoAddListOutput(t *testing.T) {
	sample := `Components:
  chat          ui/chat         Conversation view, composer, turn actions and find bar
  calendar      ui/calendar     Date and range picker calendar component
`
	parsed := parseNSGoAddListOutput(sample)
	if len(parsed) != 2 {
		t.Fatalf("expected 2 parsed components, got %d", len(parsed))
	}
	if parsed[1].Slug != "calendar" || parsed[1].Name != "Calendar" || parsed[1].Package != "ui/calendar" || !parsed[1].Copyable {
		t.Fatalf("unexpected second parsed component: %+v", parsed[1])
	}
}

func TestInspectProjectComponentsDesktop(t *testing.T) {
	dir := t.TempDir()
	goMod := `module example.com/my-nsgo-app

go 1.26.0

require (
	github.com/nsgo-dev/nsgo v0.5.0
	github.com/nsgo-dev/nsgo-icons-kubai v0.2.1
)
`
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	copyDir := filepath.Join(dir, "internal", "components", "chat")
	if err := os.MkdirAll(copyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	copyYAML := `version: 1
module: github.com/nsgo-dev/nsgo
module_version: v0.5.0
component: chat
tests: true
files:
  - chat.go
  - composer.go
`
	if err := os.WriteFile(filepath.Join(copyDir, "nsgo-copy.yaml"), []byte(copyYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	got := inspectProjectComponentsDesktop(dir)
	chatInfo, ok := got["chat"]
	if !ok {
		t.Fatalf("expected copied component 'chat' to be detected, got %+v", got)
	}
	if !chatInfo.Copyable || chatInfo.RelDir != "internal/components/chat" || chatInfo.FileCount != 2 || chatInfo.Version != "v0.5.0" {
		t.Fatalf("unexpected chat info: %+v", chatInfo)
	}
	kubaiInfo, ok := got["github.com/nsgo-dev/nsgo-icons-kubai"]
	if !ok || kubaiInfo.Copyable || kubaiInfo.Version != "v0.2.1" {
		t.Fatalf("expected go.mod require kubai icons to be detected, got %+v", kubaiInfo)
	}
}

func TestLauncherComponentsWorkflowAndFiltering(t *testing.T) {
	projDir := t.TempDir()
	installed := map[string]InstalledComponentInfo{}
	var ops []string

	l := New(Options{
		SeedDefaults: true,
		Hooks: Hooks{
			FetchNSGoComponents: func(cachedOnly bool) (ComponentsCatalog, error) {
				if cachedOnly {
					return ComponentsCatalog{}, os.ErrNotExist
				}
				items := mergeNSGoComponents(
					defaultNSGoRegistryComponents(),
					[]NSGoComponent{{
						ID:          "ui:nsgo-kubai-icons",
						Slug:        "nsgo-kubai-icons",
						Name:        "NSGo Kubai Icons",
						Kind:        ComponentKindUI,
						Official:    true,
						Surface:     "go",
						ModulePath:  "github.com/nsgo-dev/nsgo-icons-kubai",
						ImportPath:  "github.com/nsgo-dev/nsgo-icons-kubai",
						InstallSpec: "github.com/nsgo-dev/nsgo-icons-kubai",
						Summary:     map[string]string{"zh-CN": "Kubai 图标库"},
					}},
					[]NSGoComponent{{
						ID:         "module:datatable",
						Slug:       "datatable",
						Name:       "Data table",
						Kind:       ComponentKindModule,
						Official:   true,
						Surface:    "both",
						Package:    "base/datatable",
						ImportPath: "github.com/nsgo-dev/nsgo/base/datatable",
						Summary:    map[string]string{"zh-CN": "虚拟化数据表格"},
					}},
				)
				return ComponentsCatalog{Source: "test", AsOf: "2026-12-09", Items: items}, nil
			},
			InspectProjectComponents: func(dir string) map[string]InstalledComponentInfo {
				out := make(map[string]InstalledComponentInfo, len(installed))
				for k, v := range installed {
					out[k] = v
				}
				return out
			},
			RunNSGoComponentOp: func(dir, op, spec string, logf func(LogLevel, string)) error {
				ops = append(ops, op+":"+spec)
				switch op {
				case "add":
					if spec == "chat" {
						installed["chat"] = InstalledComponentInfo{Key: "chat", Copyable: true, RelDir: "ui/chat", AbsDir: filepath.Join(dir, "ui/chat")}
					} else {
						installed[spec] = InstalledComponentInfo{Key: spec, Copyable: false, Version: "v0.2.1"}
					}
				case "remove":
					delete(installed, spec)
				}
				return nil
			},
		},
	})
	l.mu.Lock()
	l.projects = append([]Project{{
		ID:   "app-demo",
		Kind: ProjectKindApp,
		Name: "My Notes",
		Path: projDir,
	}}, l.projects...)
	l.mu.Unlock()

	l.SetMode(ModeApp)
	l.Navigate(ViewComponents)

	cs := l.Components()
	if cs.AllCount != 34 {
		t.Fatalf("expected 34 total components (10 + 24 built-in ui), got %d", cs.AllCount)
	}
	if cs.Kind != string(ComponentKindModule) {
		t.Fatalf("expected default kind %q, got %q", ComponentKindModule, cs.Kind)
	}
	if len(cs.Items) != 1 || cs.Items[0].Slug != "datatable" {
		t.Fatalf("expected default module filter to return datatable, got %+v", cs.Items)
	}
	if cs.TargetProjectID != "app-demo" {
		t.Fatalf("expected default target project app-demo, got %q", cs.TargetProjectID)
	}

	// Filter by kind
	l.SetComponentKind(string(ComponentKindBuiltin))
	if got := len(l.Components().Items); got != 24 {
		t.Fatalf("expected 24 built-in ui components, got %d", got)
	}
	l.SetComponentKind(string(ComponentKindCopyable))
	if got := len(l.Components().Items); got != 8 {
		t.Fatalf("expected 8 copyable components, got %d", got)
	}
	l.SetComponentKind("all")

	// Filter by surface=tsx (chat + datatable + 24 built-in ui have surface="both")
	l.SetComponentSurface("tsx")
	if got := len(l.Components().Items); got != 26 {
		t.Fatalf("expected 26 TSX-compatible items, got %d", got)
	}
	l.SetComponentSurface("all")

	// Search filter
	l.SetComponentQuery("kubai")
	if got := l.Components().Items; len(got) != 1 || got[0].Slug != "nsgo-kubai-icons" {
		t.Fatalf("expected kubai search hit, got %+v", got)
	}
	l.SetComponentQuery("")

	// Add copyable component -> Diff -> Add external module -> Remove external module
	l.AddComponentToProject("component:chat")
	if _, ok := l.Components().Installed["chat"]; !ok {
		t.Fatalf("expected chat to be marked installed after add")
	}
	l.DiffProjectComponents("chat")
	l.AddComponentToProject("ui:nsgo-kubai-icons")
	if _, ok := l.Components().Installed["github.com/nsgo-dev/nsgo-icons-kubai"]; !ok {
		t.Fatalf("expected kubai icons to be marked installed after add")
	}
	l.RemoveComponentFromProject("ui:nsgo-kubai-icons")
	if _, ok := l.Components().Installed["github.com/nsgo-dev/nsgo-icons-kubai"]; ok {
		t.Fatalf("expected kubai icons to be removed after remove")
	}
	if len(ops) != 4 || ops[0] != "add:chat" || ops[1] != "diff:chat" || ops[2] != "add:github.com/nsgo-dev/nsgo-icons-kubai" || ops[3] != "remove:github.com/nsgo-dev/nsgo-icons-kubai" {
		t.Fatalf("unexpected CLI op sequence: %v", ops)
	}

	// Switching to ModeGame should redirect away from ViewComponents.
	l.SetMode(ModeGame)
	if l.View() != ViewHome {
		t.Fatalf("expected ModeGame switch to redirect ViewComponents to ViewHome, got %q", l.View())
	}
}

func TestEmbeddedComponentPreviewsCoverAllCopyablesAndModules(t *testing.T) {
	for _, c := range defaultNSGoRegistryComponents() {
		data, ok := loadComponentArtwork(c.ID, c.Slug)
		if !ok || len(data) < 2000 {
			t.Fatalf("missing or tiny embedded preview for copyable component %q (%d bytes)", c.Slug, len(data))
		}
	}
	for _, c := range defaultNSGoBuiltinUIComponents() {
		data, ok := loadComponentArtwork(c.ID, c.Slug)
		if !ok || len(data) < 2000 {
			t.Fatalf("missing or tiny embedded preview for built-in UI component %q (%d bytes)", c.Slug, len(data))
		}
	}
	moduleSlugs := []string{
		"commitgraph", "datatable", "desktop", "diagram", "diff", "dock",
		"editor", "flow", "formula", "highlight", "i18n", "lucide",
		"microphone", "mobile", "nsgo-media", "nsgotest", "plot",
		"richeditor", "terminal", "textview", "toast", "tsx", "updater", "widget",
	}
	for _, slug := range moduleSlugs {
		data, ok := loadComponentArtwork("module:"+slug, slug)
		if !ok || len(data) < 2000 {
			t.Fatalf("missing or tiny embedded preview for module %q (%d bytes)", slug, len(data))
		}
	}
}

func TestComponentDefaultReadmeCoversAll62Components(t *testing.T) {
	all := make([]NSGoComponent, 0, 62)
	all = append(all, defaultNSGoRegistryComponents()...)
	all = append(all, defaultNSGoBuiltinUIComponents()...)
	for _, slug := range knownAwesomeUISlugs {
		all = append(all, NSGoComponent{
			ID:          "ui:" + slug,
			Slug:        slug,
			Name:        titleFromSlug(slug),
			Kind:        ComponentKindUI,
			ModulePath:  "github.com/example/" + slug,
			ImportPath:  "github.com/example/" + slug,
			InstallSpec: "github.com/example/" + slug,
			Summary:     map[string]string{"zh-CN": "摘要", "en": "Summary"},
		})
	}
	for _, slug := range knownAwesomePluginSlugs {
		if slug == "ui-chat" || slug == "filepicker" {
			continue
		}
		all = append(all, NSGoComponent{
			ID:         "module:" + slug,
			Slug:       slug,
			Name:       titleFromSlug(slug),
			Kind:       ComponentKindModule,
			Package:    "base/" + slug,
			ImportPath: "github.com/nsgo-dev/nsgo/base/" + slug,
			Summary:    map[string]string{"zh-CN": "模块摘要", "en": "Module summary"},
		})
	}
	if len(all) != 62 {
		t.Fatalf("expected 62 components in readme coverage test, got %d", len(all))
	}

	for _, c := range all {
		for _, lang := range []Language{LanguageZH, LanguageEN} {
			md := componentDefaultReadme(c, lang)
			if !strings.Contains(md, "# "+c.Name) {
				t.Fatalf("readme for %s (%s) missing title heading", c.ID, lang)
			}
			if !strings.Contains(md, "## ") {
				t.Fatalf("readme for %s (%s) missing section heading", c.ID, lang)
			}
			if !strings.Contains(md, "```") {
				t.Fatalf("readme for %s (%s) missing fenced code block", c.ID, lang)
			}
			blocks := parseMarkdownBlocks(md)
			hasCode := false
			hasList := false
			for _, b := range blocks {
				if b.Kind == mdCode && strings.TrimSpace(b.Text) != "" {
					hasCode = true
				}
				if b.Kind == mdList && len(b.Items) > 0 {
					hasList = true
				}
			}
			if !hasCode || !hasList {
				t.Fatalf("readme for %s (%s) missing parsed code (%v) or features list (%v)", c.ID, lang, hasCode, hasList)
			}
		}
	}

	// Verify parser handles frontmatter, blockquotes, tables, and rules cleanly.
	sample := `---
title: Demo
---

# Demo Kit

> Official note line.

| Option | Default |
| --- | --- |
| Theme | Light |

---

` + "```go\nfmt.Println(\"ok\")\n```\n"
	blocks := parseMarkdownBlocks(sample)
	kinds := map[mdBlockKind]bool{}
	for _, b := range blocks {
		kinds[b.Kind] = true
	}
	for _, want := range []mdBlockKind{mdHeading, mdQuote, mdTable, mdRule, mdCode} {
		if !kinds[want] {
			t.Fatalf("parseMarkdownBlocks missing expected block kind %d", want)
		}
	}
}

func TestFetchGitHubReadmeAndOpenComponentDetail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oneo-me/nsgo-media/master/README.md":
			_, _ = w.Write([]byte("# NSGo Media\n\nLive GitHub README content for media playback.\n\n```go\nimport \"github.com/oneo-me/nsgo-media\"\n```\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Verifies main -> master fallback.
	md, err := fetchGitHubReadme(context.Background(), srv.URL, "oneo-me/nsgo-media")
	if err != nil {
		t.Fatalf("fetchGitHubReadme failed: %v", err)
	}
	if !strings.Contains(md, "Live GitHub README content") {
		t.Fatalf("unexpected fetched readme: %q", md)
	}

	l := New(Options{
		SeedDefaults: true,
		Hooks: Hooks{
			FetchComponentReadme: func(comp NSGoComponent, lang Language) (string, string, error) {
				if comp.Slug == "ui-button" {
					return "# Button Live\n\nCustom fetched README body.\n\n```go\nui.Button{Text: \"Hi\"}\n```\n", "test://button/README.md", nil
				}
				return componentDefaultReadme(comp, lang), "NSGo SDK · README.md", nil
			},
		},
	})
	l.SetMode(ModeApp)
	l.Navigate(ViewComponents)
	l.OpenComponentDetail("builtin:ui-button")

	cs := l.Components()
	if !cs.HasSelected || cs.Selected.ID != "builtin:ui-button" {
		t.Fatalf("expected builtin:ui-button selected, got %+v", cs)
	}
	if !strings.Contains(cs.Readme, "Custom fetched README body") || cs.ReadmeSource != "test://button/README.md" {
		t.Fatalf("expected fetched readme & source, got %q / %q", cs.Readme, cs.ReadmeSource)
	}

	l.CloseComponentDetail()
	if l.Components().HasSelected {
		t.Fatalf("expected CloseComponentDetail to clear selection")
	}
}

func TestComponentsLiveMacOSVisualAcceptance(t *testing.T) {
	outDir := os.Getenv("COMPONENTS_VISUAL_OUT")
	if outDir == "" {
		t.Skip("set COMPONENTS_VISUAL_OUT to capture live NSGo Components macOS screenshots")
	}
	l := New(Options{
		ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
		SeedDefaults: true,
		AsyncHooks:   true,
	})
	defer l.Close()
	l.SetMode(ModeApp)
	l.SetTheme(ThemeLight)
	l.Navigate(ViewComponents)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return LauncherView(cx, l)
	}, nsgotest.Size(1440, 900))
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if l.Components().AllCount > 15 && !l.Components().Loading {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	app.Settle()
	time.Sleep(800 * time.Millisecond)
	app.Screenshot("01-components-light-all")

	l.SetComponentKind(string(ComponentKindCopyable))
	app.Settle()
	time.Sleep(300 * time.Millisecond)
	app.Screenshot("02-components-light-copyable")

	l.SetComponentKind(string(ComponentKindBuiltin))
	app.Settle()
	time.Sleep(300 * time.Millisecond)
	app.Screenshot("03-components-light-builtin")

	l.SetComponentKind("all")
	l.SetTheme(ThemeDark)
	app.Settle()
	time.Sleep(400 * time.Millisecond)
	app.Screenshot("04-components-dark-all")

	l.SetTheme(ThemeLight)
	l.OpenComponentDetail("module:datatable")
	app.Settle()
	time.Sleep(500 * time.Millisecond)
	app.Screenshot("05-components-light-readme")

	l.SetTheme(ThemeDark)
	l.OpenComponentDetail("builtin:ui-button")
	app.Settle()
	time.Sleep(500 * time.Millisecond)
	app.Screenshot("06-components-dark-readme")
}
