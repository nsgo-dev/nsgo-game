package assets_test

import (
	"context"
	"fmt"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func runOnEngine(app *nsgotest.App, fn func()) {
	app.Post(fn)
	app.Settle()
}

func waitForLoad(t *testing.T, app *nsgotest.App, ch <-chan error) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-ch:
			if err != nil {
				t.Fatalf("Load failed: %v", err)
			}
			return
		default:
			app.Settle()
			app.Advance(16 * time.Millisecond)
			time.Sleep(2 * time.Millisecond)
		}
	}
	t.Fatal("timed out waiting for asset load")
}

func waitUntil(t *testing.T, app *nsgotest.App, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		app.Settle()
		if cond() {
			return
		}
		app.Advance(16 * time.Millisecond)
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}

func TestLocaleCatalogReloadsOnlyAffectedGroupAndReturnsNewVariant(t *testing.T) {
	const manifest = `version: 1
base_locale: en
assets:
  sfx/click.wav:
    en: locales/en/sfx/click.wav
  ui/title.png:
    en: locales/en/ui/title.png
    ja: locales/ja/ui/title.png
  voice/boss.wav:
    en: locales/en/voice/boss.wav
    ja: locales/ja/voice/boss.wav
  voice/intro.wav:
    en: locales/en/voice/intro.wav
    ja: locales/ja/voice/intro.wav
    zh-Hans: locales/zh-Hans/voice/intro.wav
groups:
  boss:
    - voice/boss.wav
  shared:
    - sfx/click.wav
  ui:
    - ui/title.png
  voice:
    - voice/intro.wav
`
	cat := l10n.NewAssetCatalog("en")
	if err := cat.LoadAssetManifestYAML([]byte(manifest)); err != nil {
		t.Fatalf("LoadAssetManifestYAML: %v", err)
	}

	files := map[string][]byte{
		"asset:locales/en/sfx/click.wav":        []byte("click-en"),
		"asset:locales/en/voice/intro.wav":      []byte("intro-en"),
		"asset:locales/ja/voice/intro.wav":      []byte("intro-ja"),
		"asset:locales/zh-Hans/voice/intro.wav": []byte("intro-zh"),
		"asset:locales/en/voice/boss.wav":       []byte("boss-en"),
		"asset:locales/ja/voice/boss.wav":       []byte("boss-ja"),
	}

	var (
		mu    sync.Mutex
		reads = map[string]int{}
	)
	readCount := func(uri string) int {
		mu.Lock()
		defer mu.Unlock()
		return reads[uri]
	}

	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithLocaleCatalog(cat),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				mu.Lock()
				reads[uri]++
				mu.Unlock()
				data, ok := files[uri]
				if !ok {
					return nil, fmt.Errorf("missing %q", uri)
				}
				return append([]byte(nil), data...), nil
			}),
		)
		mgr.Group("voice").
			AddBytes("intro", "asset:voice/intro.wav").
			AddSound("intro_sfx", audio.Source{URI: "asset:voice/intro.wav"})
		mgr.Group("ui").
			AddImage("title", core.Src("asset:ui/title.png"))
		mgr.Group("shared").
			AddBytes("click", "asset:sfx/click.wav")
		mgr.Group("boss").
			AddBytes("boss", "asset:voice/boss.wav")
		return core.View{}
	}, nsgotest.Environment(playsAudio), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{
			"asset:locales/en/voice/intro.wav":      100 * time.Millisecond,
			"asset:locales/ja/voice/intro.wav":      120 * time.Millisecond,
			"asset:locales/zh-Hans/voice/intro.wav": 140 * time.Millisecond,
		}
		a.ImageSizes = map[string]core.Size{
			"asset:locales/en/ui/title.png": {Width: 160, Height: 40},
			"asset:locales/ja/ui/title.png": {Width: 180, Height: 40},
		}
	})

	loadGroup := func(name string) {
		t.Helper()
		ch := make(chan error, 1)
		app.Post(func() {
			mgr.LoadGroup(name, func(err error) { ch <- err })
		})
		waitForLoad(t, app, ch)
	}

	// Load voice, ui, and shared in base locale "en"; leave boss idle.
	loadGroup("voice")
	loadGroup("ui")
	loadGroup("shared")

	var (
		gotBytes []byte
		gotImg   core.ImageSource
		gotClick []byte
		rev0     int
	)
	runOnEngine(app, func() {
		gotBytes, _ = mgr.Bytes("intro")
		gotImg, _ = mgr.Image("title")
		gotClick, _ = mgr.Bytes("click")
		rev0 = mgr.Revision()
	})
	if string(gotBytes) != "intro-en" {
		t.Fatalf("initial voice/intro = %q, want intro-en", gotBytes)
	}
	if gotImg.URI != "asset:locales/en/ui/title.png" {
		t.Fatalf("initial ui/title URI = %q, want asset:locales/en/ui/title.png", gotImg.URI)
	}
	if string(gotClick) != "click-en" {
		t.Fatalf("initial shared/click = %q, want click-en", gotClick)
	}
	if readCount("asset:locales/en/voice/boss.wav") != 0 {
		t.Fatalf("idle boss group was read prematurely")
	}

	// Switch locale to "ja": voice and ui reload, shared is untouched, idle boss stays idle.
	chVoice := make(chan error, 1)
	chUI := make(chan error, 1)
	app.Post(func() {
		cat.SetLocale("ja")
		// Calling LoadGroup immediately attaches to the locale-triggered reload.
		mgr.LoadGroup("voice", func(err error) { chVoice <- err })
		mgr.LoadGroup("ui", func(err error) { chUI <- err })
	})
	waitForLoad(t, app, chVoice)
	waitForLoad(t, app, chUI)

	var rev1 int
	runOnEngine(app, func() {
		gotBytes, _ = mgr.Bytes("intro")
		gotImg, _ = mgr.Image("title")
		rev1 = mgr.Revision()
	})
	if string(gotBytes) != "intro-ja" {
		t.Fatalf("after ja switch voice/intro = %q, want intro-ja", gotBytes)
	}
	if gotImg.URI != "asset:locales/ja/ui/title.png" {
		t.Fatalf("after ja switch ui/title URI = %q, want asset:locales/ja/ui/title.png", gotImg.URI)
	}
	if rev1 <= rev0 {
		t.Fatalf("Revision did not advance after locale reload: before=%d after=%d", rev0, rev1)
	}
	if got := readCount("asset:locales/en/sfx/click.wav"); got != 1 {
		t.Fatalf("unaffected shared group read count = %d, want 1", got)
	}
	if got := readCount("asset:locales/ja/voice/boss.wav"); got != 0 {
		t.Fatalf("idle boss group was eagerly loaded on locale switch: reads = %d", got)
	}

	// Switch to "zh-Hans": voice switches to zh-Hans; ui falls back to en; shared stays untouched.
	chVoice = make(chan error, 1)
	chUI = make(chan error, 1)
	app.Post(func() {
		cat.SetLocale("zh-Hans")
		mgr.LoadGroup("voice", func(err error) { chVoice <- err })
		mgr.LoadGroup("ui", func(err error) { chUI <- err })
	})
	waitForLoad(t, app, chVoice)
	waitForLoad(t, app, chUI)

	runOnEngine(app, func() {
		gotBytes, _ = mgr.Bytes("intro")
		gotImg, _ = mgr.Image("title")
	})
	if string(gotBytes) != "intro-zh" {
		t.Fatalf("after zh-Hans switch voice/intro = %q, want intro-zh", gotBytes)
	}
	if gotImg.URI != "asset:locales/en/ui/title.png" {
		t.Fatalf("after zh-Hans switch ui/title URI = %q, want fallback asset:locales/en/ui/title.png", gotImg.URI)
	}
	if got := readCount("asset:locales/en/sfx/click.wav"); got != 1 {
		t.Fatalf("shared group read count after zh-Hans = %d, want 1", got)
	}

	// Switch to "fr": voice falls back to en (reloads), ui ALREADY resolved to en so it does NOT reload!
	var uiGenBefore bool
	chVoice = make(chan error, 1)
	runOnEngine(app, func() {
		cat.SetLocale("fr")
		uiGenBefore = mgr.Group("ui").Loading()
		mgr.LoadGroup("voice", func(err error) { chVoice <- err })
	})
	if uiGenBefore {
		t.Fatalf("ui group should not reload when zh-Hans -> fr both fall back to en")
	}
	waitForLoad(t, app, chVoice)
	runOnEngine(app, func() {
		gotBytes, _ = mgr.Bytes("intro")
	})
	if string(gotBytes) != "intro-en" {
		t.Fatalf("after fr fallback voice/intro = %q, want intro-en", gotBytes)
	}

	// Loading previously-idle boss group in "fr" resolves base locale "en"; then switching to "ja" reloads it!
	loadGroup("boss")
	var gotBoss []byte
	runOnEngine(app, func() { gotBoss, _ = mgr.Bytes("boss") })
	if string(gotBoss) != "boss-en" {
		t.Fatalf("boss in fr = %q, want boss-en", gotBoss)
	}
	chBoss := make(chan error, 1)
	app.Post(func() {
		cat.SetLocale("ja")
		mgr.LoadGroup("boss", func(err error) { chBoss <- err })
	})
	waitForLoad(t, app, chBoss)
	runOnEngine(app, func() { gotBoss, _ = mgr.Bytes("boss") })
	if string(gotBoss) != "boss-ja" {
		t.Fatalf("boss after ja switch = %q, want boss-ja", gotBoss)
	}
}

func TestLocaleCatalogWatchLocaleTriggersSelectiveReload(t *testing.T) {
	cat := l10n.NewAssetCatalog("en")
	cat.RegisterMap("voice/greeting.wav", map[string]string{
		"en": "locales/en/voice/greeting.wav",
		"ja": "locales/ja/voice/greeting.wav",
	})
	cat.RegisterMap("sfx/beep.wav", map[string]string{
		"en": "locales/en/sfx/beep.wav",
	})
	cat.RegisterGroup("voice", "voice/greeting.wav")
	cat.RegisterGroup("sfx", "sfx/beep.wav")

	files := map[string][]byte{
		"asset:locales/en/voice/greeting.wav": []byte("hello"),
		"asset:locales/ja/voice/greeting.wav": []byte("konnichiwa"),
		"asset:locales/en/sfx/beep.wav":       []byte("beep"),
	}
	var (
		mu    sync.Mutex
		reads = map[string]int{}
	)

	var (
		mgr       *assets.Manager
		localeSig *core.Signal[string]
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		localeSig = core.NewSignal(cx, "en")
		cat.WatchLocale(cx, localeSig, nil)
		mgr = assets.NewManager(cx,
			assets.WithLocaleCatalog(cat),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				mu.Lock()
				reads[uri]++
				mu.Unlock()
				data, ok := files[uri]
				if !ok {
					return nil, fmt.Errorf("missing %q", uri)
				}
				return append([]byte(nil), data...), nil
			}),
		)
		mgr.Group("voice").AddBytes("greeting", "asset:voice/greeting.wav")
		mgr.Group("sfx").AddBytes("beep", "asset:sfx/beep.wav")
		return core.View{}
	})

	for _, name := range []string{"voice", "sfx"} {
		ch := make(chan error, 1)
		app.Post(func() { mgr.LoadGroup(name, func(err error) { ch <- err }) })
		waitForLoad(t, app, ch)
	}

	runOnEngine(app, func() {
		localeSig.Set("ja")
	})

	waitUntil(t, app, func() bool {
		var ok bool
		runOnEngine(app, func() {
			b, found := mgr.Bytes("greeting")
			ok = found && string(b) == "konnichiwa"
		})
		return ok
	})

	mu.Lock()
	snapshot := maps.Clone(reads)
	mu.Unlock()
	if snapshot["asset:locales/en/sfx/beep.wav"] != 1 {
		t.Fatalf("unaffected sfx group reloaded unexpectedly: reads=%v", snapshot)
	}
}

func TestLocaleResolverOneOffLoadsAndRapidSwitch(t *testing.T) {
	cat := l10n.NewAssetCatalog("en")
	cat.RegisterMap("data/msg.txt", map[string]string{
		"en": "locales/en/data/msg.txt",
		"ja": "locales/ja/data/msg.txt",
		"es": "locales/es/data/msg.txt",
	})
	cat.RegisterMap("ui/hud.json", map[string]string{
		"en": "locales/en/ui/hud.json",
		"ja": "locales/ja/ui/hud.json",
	})
	cat.RegisterMap("ui/hud.png", map[string]string{
		"en": "locales/en/ui/hud.png",
		"ja": "locales/ja/ui/hud.png",
	})
	cat.RegisterGroup("data", "data/msg.txt")

	jaGate := make(chan struct{})
	files := map[string][]byte{
		"asset:locales/en/data/msg.txt": []byte("msg-en"),
		"asset:locales/ja/data/msg.txt": []byte("msg-ja"),
		"asset:locales/es/data/msg.txt": []byte("msg-es"),
		"asset:locales/en/ui/hud.json":  []byte(heroAtlasJSON),
		"asset:locales/ja/ui/hud.json":  []byte(heroAtlasJSON),
	}

	var (
		mgr *assets.Manager
		sub *core.Scope
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		sub = cx.Child()
		mgr = assets.NewManager(sub,
			assets.WithLocaleCatalog(cat),
			assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
				if uri == "asset:locales/ja/data/msg.txt" {
					select {
					case <-jaGate:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				data, ok := files[uri]
				if !ok {
					return nil, fmt.Errorf("missing %q", uri)
				}
				return append([]byte(nil), data...), nil
			}),
		)
		mgr.Group("data").AddBytes("msg", "asset:data/msg.txt")
		return core.View{}
	}, func(a *nsgotest.App) {
		a.ImageSizes = map[string]core.Size{
			"asset:locales/en/ui/hud.png": {Width: 32, Height: 16},
			"asset:locales/ja/ui/hud.png": {Width: 32, Height: 16},
		}
	})

	// One-off LoadBytes and LoadAtlas follow active locale.
	checkBytes := func(want string) {
		t.Helper()
		ch := make(chan []byte, 1)
		errCh := make(chan error, 1)
		app.Post(func() {
			mgr.LoadBytes("asset:data/msg.txt", func(b []byte, err error) {
				if err != nil {
					errCh <- err
					return
				}
				ch <- b
			})
		})
		waitUntil(t, app, func() bool {
			select {
			case err := <-errCh:
				t.Fatalf("LoadBytes: %v", err)
			case b := <-ch:
				if string(b) != want {
					t.Fatalf("LoadBytes = %q, want %q", b, want)
				}
				return true
			default:
				return false
			}
			return false
		})
	}
	checkBytes("msg-en")

	// Load group in "en", then switch en -> ja (blocked on jaGate) -> es rapidly.
	ch := make(chan error, 1)
	app.Post(func() { mgr.LoadGroup("data", func(err error) { ch <- err }) })
	waitForLoad(t, app, ch)

	finalCh := make(chan error, 1)
	app.Post(func() {
		cat.SetLocale("ja")
		mgr.LoadGroup("data", func(err error) { finalCh <- err })
		cat.SetLocale("es")
	})
	waitForLoad(t, app, finalCh)
	close(jaGate)

	var got []byte
	runOnEngine(app, func() { got, _ = mgr.Bytes("msg") })
	if string(got) != "msg-es" {
		t.Fatalf("after rapid switch data/msg = %q, want msg-es", got)
	}
	checkBytes("msg-es")

	// One-off LoadAtlas resolves both JSON and image URI.
	var atlas *sprite.Atlas
	atlasDone := make(chan error, 1)
	app.Post(func() {
		cat.SetLocale("ja")
		mgr.LoadAtlas("asset:ui/hud.json", core.Src("asset:ui/hud.png"), func(a *sprite.Atlas, err error) {
			atlas = a
			atlasDone <- err
		})
	})
	waitForLoad(t, app, atlasDone)
	if atlas == nil || atlas.Image.URI != "asset:locales/ja/ui/hud.png" {
		t.Fatalf("LoadAtlas image URI = %v, want asset:locales/ja/ui/hud.png", atlas)
	}

	// Disposing the scope unsubscribes cleanly so later SetLocale calls do not panic.
	runOnEngine(app, func() {
		sub.Dispose()
	})
	cat.SetLocale("en")
}

func TestWithLocaleResolverStandalone(t *testing.T) {
	locale := "en"
	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithLocaleResolver(func(name string) (string, bool) {
				if name == "voice/hi.wav" {
					return "locales/" + locale + "/voice/hi.wav", true
				}
				return "", false
			}),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				return []byte("from:" + uri), nil
			}),
		)
		return core.View{}
	})

	readOnce := func() string {
		t.Helper()
		ch := make(chan string, 1)
		app.Post(func() {
			mgr.LoadBytes("asset:voice/hi.wav", func(b []byte, err error) {
				if err != nil {
					t.Errorf("LoadBytes: %v", err)
					ch <- ""
					return
				}
				ch <- string(b)
			})
		})
		var res string
		waitUntil(t, app, func() bool {
			select {
			case res = <-ch:
				return true
			default:
				return false
			}
		})
		return res
	}

	if got := readOnce(); got != "from:asset:locales/en/voice/hi.wav" {
		t.Fatalf("got %q, want en variant", got)
	}
	locale = "ja"
	if got := readOnce(); got != "from:asset:locales/ja/voice/hi.wav" {
		t.Fatalf("got %q, want ja variant", got)
	}
}

func TestLocaleResolverConfinementAndAssetPrefixPreservation(t *testing.T) {
	resolvedMap := map[string]string{
		// Direct match with "asset:" key returning a bare relative path must preserve "asset:".
		"asset:voice/direct.wav": "locales/ja/voice/direct.wav",
		// Direct match returning an explicit confined "asset:" URI is accepted.
		"voice/explicit.wav": "asset:locales/ja/voice/explicit.wav",
		// Path traversal, absolute paths, Windows paths, and non-asset schemes must be rejected.
		"voice/dotdot.wav":    "../secret.txt",
		"voice/nested_up.wav": "locales/../../secret.txt",
		"voice/abs.wav":       "/etc/passwd",
		"voice/file_uri.wav":  "file:///etc/passwd",
		"voice/http_uri.wav":  "https://evil.example/payload.wav",
		"voice/backslash.wav": `locales\ja\voice.wav`,
		"voice/drive.wav":     "C:/Windows/win.ini",
		"voice/asset_up.wav":  "asset:../secret.txt",
		"voice/asset_abs.wav": "asset://host/secret.txt",
	}

	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithLocaleResolver(func(name string) (string, bool) {
				v, ok := resolvedMap[name]
				return v, ok
			}),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				return []byte(uri), nil
			}),
		)
		return core.View{}
	})

	readURI := func(in string) string {
		t.Helper()
		ch := make(chan string, 1)
		app.Post(func() {
			mgr.LoadBytes(in, func(b []byte, err error) {
				if err != nil {
					t.Errorf("LoadBytes(%q): %v", in, err)
					ch <- ""
					return
				}
				ch <- string(b)
			})
		})
		var got string
		waitUntil(t, app, func() bool {
			select {
			case got = <-ch:
				return true
			default:
				return false
			}
		})
		return got
	}

	cases := []struct {
		in   string
		want string
	}{
		{"asset:voice/direct.wav", "asset:locales/ja/voice/direct.wav"},
		{"asset:voice/explicit.wav", "asset:locales/ja/voice/explicit.wav"},
		{"asset:voice/dotdot.wav", "asset:voice/dotdot.wav"},
		{"asset:voice/nested_up.wav", "asset:voice/nested_up.wav"},
		{"asset:voice/abs.wav", "asset:voice/abs.wav"},
		{"asset:voice/file_uri.wav", "asset:voice/file_uri.wav"},
		{"asset:voice/http_uri.wav", "asset:voice/http_uri.wav"},
		{"asset:voice/backslash.wav", "asset:voice/backslash.wav"},
		{"asset:voice/drive.wav", "asset:voice/drive.wav"},
		{"asset:voice/asset_up.wav", "asset:voice/asset_up.wav"},
		{"asset:voice/asset_abs.wav", "asset:voice/asset_abs.wav"},
	}
	for _, tc := range cases {
		if got := readURI(tc.in); got != tc.want {
			t.Errorf("resolve %q = %q, want %q", tc.in, got, tc.want)
		}
	}
}

type duplicateGroupCatalog struct {
	mu       sync.Mutex
	variant  string
	listener func([]string, string)
}

func (c *duplicateGroupCatalog) ResolvePath(name string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if name == "voice/dup.wav" {
		return "locales/" + c.variant + "/voice/dup.wav", true
	}
	return "", false
}

func (c *duplicateGroupCatalog) OnReload(fn func([]string, string)) func() {
	c.mu.Lock()
	c.listener = fn
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		c.listener = nil
		c.mu.Unlock()
	}
}

func TestLocaleCatalogHotReloadAndDuplicateGroups(t *testing.T) {
	cat := &duplicateGroupCatalog{variant: "en"}
	var (
		mu    sync.Mutex
		reads = map[string]int{}
		files = map[string][]byte{
			"asset:locales/en/voice/dup.wav": []byte("dup-en"),
			"asset:locales/ja/voice/dup.wav": []byte("dup-ja"),
		}
	)

	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithLocaleCatalog(cat),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				mu.Lock()
				reads[uri]++
				data, ok := files[uri]
				mu.Unlock()
				if !ok {
					return nil, fmt.Errorf("missing %q", uri)
				}
				return append([]byte(nil), data...), nil
			}),
		)
		mgr.Group("voice").AddBytes("dup", "asset:voice/dup.wav")
		return core.View{}
	})

	ch := make(chan error, 1)
	app.Post(func() { mgr.LoadGroup("voice", func(err error) { ch <- err }) })
	waitForLoad(t, app, ch)

	// Duplicate group names in OnReload must reload the group only once.
	ch = make(chan error, 1)
	app.Post(func() {
		cat.mu.Lock()
		cat.variant = "ja"
		fn := cat.listener
		cat.mu.Unlock()
		fn([]string{"voice", "voice"}, "ja")
		mgr.LoadGroup("voice", func(err error) { ch <- err })
	})
	waitForLoad(t, app, ch)

	mu.Lock()
	jaReads := reads["asset:locales/ja/voice/dup.wav"]
	mu.Unlock()
	if jaReads != 1 {
		t.Fatalf("duplicate group notification read ja variant %d times, want 1", jaReads)
	}

	// Manager.Reload matches the active locale's resolved variant path.
	var (
		reloaded []string
		relErr   error
		gotBytes []byte
	)
	runOnEngine(app, func() {
		reloaded, relErr = mgr.Reload("asset:locales/ja/voice/dup.wav", []byte("dup-ja-hot"))
		gotBytes, _ = mgr.Bytes("dup")
	})
	if relErr != nil {
		t.Fatalf("Reload: %v", relErr)
	}
	if len(reloaded) != 1 || reloaded[0] != "dup" || string(gotBytes) != "dup-ja-hot" {
		t.Fatalf("Reload = %v, bytes = %q, want [dup] and dup-ja-hot", reloaded, gotBytes)
	}

	// Manager.ReloadAsset matches both logical URI and resolved variant URI.
	mu.Lock()
	files["asset:locales/ja/voice/dup.wav"] = []byte("dup-ja-v2")
	mu.Unlock()
	runOnEngine(app, func() {
		res, err := mgr.ReloadAsset(context.Background(), "", "asset:voice/dup.wav")
		if err != nil {
			t.Errorf("ReloadAsset(logical): %v", err)
		}
		if len(res) != 1 || res[0].Name != "dup" {
			t.Errorf("ReloadAsset(logical) = %+v", res)
		}
		gotBytes, _ = mgr.Bytes("dup")
	})
	if string(gotBytes) != "dup-ja-v2" {
		t.Fatalf("after ReloadAsset(logical) bytes = %q, want dup-ja-v2", gotBytes)
	}
}
