package assets_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetbuild"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestAtlasScaleLoadsVariantFallsBackAndMatchesPoints(t *testing.T) {
	// Build a real multi-scale atlas (1x and 0.5x) plus a 1x-only atlas via assetbuild.
	dir := t.TempDir()
	mustWrite := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(project.FileName, []byte(`version: 2
name: ScaledAtlases
id: dev.example.scaled
appVersion: '1'
window: {width: 320, height: 240}
assets:
  atlases:
    - name: actors
      in: art/actors
      out: atlases
      scales: [1, 0.5]
    - name: solo
      in: art/solo
      out: atlases
`))

	makeSpritePNG := func(w, h, margin int, c color.NRGBA) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := margin; y < h-margin; y++ {
			for x := margin; x < w-margin; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	mustWrite("art/actors/hero.png", makeSpritePNG(32, 32, 4, color.NRGBA{R: 220, G: 40, B: 60, A: 255}))
	mustWrite("art/actors/hero.png.import.yaml", []byte(`version: 1
image:
  pivot:
    default: [0.5, 1]
  points:
    muzzle: [26, 12]
`))
	mustWrite("art/solo/coin.png", makeSpritePNG(16, 16, 2, color.NRGBA{R: 240, G: 200, B: 40, A: 255}))

	pf, err := project.ReadFS(os.DirFS(dir))
	if err != nil {
		t.Fatalf("project.ReadFS: %v", err)
	}
	builder := &assetbuild.Builder{Root: dir}
	if _, err := builder.Build(context.Background(), pf.Assets); err != nil {
		t.Fatalf("assetbuild.Build: %v", err)
	}

	pngSize := func(rel string) core.Size {
		t.Helper()
		f, err := os.Open(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		cfg, err := png.DecodeConfig(f)
		if err != nil {
			t.Fatal(err)
		}
		return core.Size{Width: core.Points(cfg.Width), Height: core.Points(cfg.Height)}
	}

	sel, err := quality.NewSelector(quality.DefaultConfig(), quality.Device{OS: core.OSAndroid})
	if err != nil {
		t.Fatal(err)
	}
	if sel.Level() != quality.Low || sel.AtlasScale() != 0.5 {
		t.Fatalf("selector started at level=%v atlasScale=%v, want low / 0.5", sel.Level(), sel.AtlasScale())
	}

	mem := gamedebug.NewMemoryTracker()
	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithFS(os.DirFS(dir)),
			assets.WithAtlasScale(sel.AtlasScale),
			assets.WithMemoryTracker(mem),
		)
		mgr.Group("level1").
			AddAtlas("actors", "asset:atlases/actors.json", core.Src("asset:atlases/actors.png")).
			AddAtlas("solo", "asset:atlases/solo.json", core.Src("asset:atlases/solo.png"))
		return core.View{}
	}, func(a *nsgotest.App) {
		a.ImageSizes = map[string]core.Size{
			"asset:atlases/actors.png":      pngSize("atlases/actors.png"),
			"asset:atlases/actors@0.5x.png": pngSize("atlases/actors@0.5x.png"),
			"asset:atlases/solo.png":        pngSize("atlases/solo.png"),
		}
	})

	// 1. Load on Low quality (atlas_scale 0.5): actors resolves @0.5x, solo falls back to 1x.
	var loadErr error
	app.Post(func() {
		mgr.LoadGroup("level1", func(err error) { loadErr = err })
	})
	app.WaitUntil(time.Second, func() bool { return mgr.Group("level1").Done() })
	if loadErr != nil {
		t.Fatalf("LoadGroup (Low): %v", loadErr)
	}

	var (
		lowActors *sprite.Atlas
		lowSolo   *sprite.Atlas
		lowStats  assets.GroupStats
	)
	app.Post(func() {
		lowActors, _ = mgr.Atlas("actors")
		lowSolo, _ = mgr.Atlas("solo")
		lowStats = mgr.Group("level1").Stats()
	})
	app.Settle()

	if lowActors == nil || lowActors.Image.URI != "asset:atlases/actors@0.5x.png" {
		t.Fatalf("Low actors image URI = %v, want asset:atlases/actors@0.5x.png", lowActors)
	}
	if lowActors.Image.Density() != 0.5 {
		t.Fatalf("Low actors image density = %v, want 0.5", lowActors.Image.Density())
	}
	if lowSolo == nil || lowSolo.Image.URI != "asset:atlases/solo.png" {
		t.Fatalf("Low solo fallback image URI = %v, want asset:atlases/solo.png", lowSolo)
	}
	if lowStats.Assets[0].URI != "asset:atlases/actors@0.5x.json" || lowStats.Assets[0].ImageURI != "asset:atlases/actors@0.5x.png" {
		t.Fatalf("Low actors stats = %+v", lowStats.Assets[0])
	}
	lowTrackedBytes := mem.GroupBytes("level1")

	// 2. Switching quality to High while loaded does NOT hot-swap the loaded atlas.
	if err := sel.SetSetting("high"); err != nil {
		t.Fatal(err)
	}
	var stillLow *sprite.Atlas
	app.Post(func() {
		mgr.LoadGroup("level1", func(err error) {
			if err != nil {
				t.Errorf("idempotent LoadGroup: %v", err)
			}
		})
		stillLow, _ = mgr.Atlas("actors")
	})
	app.Settle()
	if stillLow != lowActors || stillLow.Image.URI != "asset:atlases/actors@0.5x.png" {
		t.Fatalf("changing scale hot-swapped loaded atlas: got %+v", stillLow)
	}

	// 3. Release and reload on High quality loads the 1x atlas.
	app.Post(func() {
		mgr.ReleaseGroup("level1")
		mgr.LoadGroup("level1", func(err error) { loadErr = err })
	})
	app.WaitUntil(time.Second, func() bool { return mgr.Group("level1").Done() })
	if loadErr != nil {
		t.Fatalf("LoadGroup (High): %v", loadErr)
	}

	var highActors *sprite.Atlas
	app.Post(func() {
		highActors, _ = mgr.Atlas("actors")
	})
	app.Settle()

	if highActors == nil || highActors.Image.URI != "asset:atlases/actors.png" {
		t.Fatalf("High actors image URI = %v, want asset:atlases/actors.png", highActors)
	}
	if highActors.PageWidth <= lowActors.PageWidth || highActors.PageHeight <= lowActors.PageHeight {
		t.Fatalf("High page %dx%d should be larger than Low page %dx%d", highActors.PageWidth, highActors.PageHeight, lowActors.PageWidth, lowActors.PageHeight)
	}
	highTrackedBytes := mem.GroupBytes("level1")
	if lowTrackedBytes >= highTrackedBytes {
		t.Fatalf("Low tracked bytes (%d) should be less than High tracked bytes (%d)", lowTrackedBytes, highTrackedBytes)
	}

	// 4. Frames from 0.5x and 1x compare equal in points.
	fLow := lowActors.Frames["hero.png"]
	fHigh := highActors.Frames["hero.png"]
	if fLow.W != fHigh.W || fLow.H != fHigh.H || fLow.Width != fHigh.Width || fLow.Height != fHigh.Height ||
		fLow.OffsetX != fHigh.OffsetX || fLow.OffsetY != fHigh.OffsetY ||
		fLow.PivotX != fHigh.PivotX || fLow.PivotY != fHigh.PivotY ||
		!reflect.DeepEqual(fLow.Points, fHigh.Points) {
		t.Fatalf("hero.png differs in points:\nlow:  %+v\nhigh: %+v", fLow, fHigh)
	}

	// 5. SetAtlasScale overrides callback for next load, and invalid scales load 1x.
	app.Post(func() {
		mgr.SetAtlasScale(0.5)
		mgr.ReleaseGroup("level1")
		mgr.LoadGroup("level1", func(err error) { loadErr = err })
	})
	app.WaitUntil(time.Second, func() bool { return mgr.Group("level1").Done() })
	if loadErr != nil {
		t.Fatalf("LoadGroup (SetAtlasScale 0.5): %v", loadErr)
	}
	var setHalf *sprite.Atlas
	app.Post(func() { setHalf, _ = mgr.Atlas("actors") })
	app.Settle()
	if setHalf == nil || setHalf.Image.URI != "asset:atlases/actors@0.5x.png" {
		t.Fatalf("SetAtlasScale(0.5) loaded %+v, want @0.5x", setHalf)
	}

	// One-off Manager.LoadAtlas also resolves variant and falls back.
	var (
		oneOffActors *sprite.Atlas
		oneOffSolo   *sprite.Atlas
		oneOffDone   int
	)
	app.Post(func() {
		mgr.LoadAtlas("asset:atlases/actors.json", core.Src("asset:atlases/actors.png"), func(a *sprite.Atlas, err error) {
			if err != nil {
				t.Errorf("LoadAtlas actors: %v", err)
			}
			oneOffActors = a
			oneOffDone++
		})
		mgr.LoadAtlas("asset:atlases/solo.json", core.Src("asset:atlases/solo.png"), func(a *sprite.Atlas, err error) {
			if err != nil {
				t.Errorf("LoadAtlas solo: %v", err)
			}
			oneOffSolo = a
			oneOffDone++
		})
	})
	app.WaitUntil(time.Second, func() bool { return oneOffDone == 2 })
	if oneOffActors == nil || oneOffActors.Image.URI != "asset:atlases/actors@0.5x.png" {
		t.Fatalf("LoadAtlas actors = %+v, want @0.5x", oneOffActors)
	}
	if oneOffSolo == nil || oneOffSolo.Image.URI != "asset:atlases/solo.png" {
		t.Fatalf("LoadAtlas solo = %+v, want fallback 1x", oneOffSolo)
	}

	// Non-positive, >= 1, NaN, and Inf scales fall back to full resolution.
	for _, s := range []float32{0, -0.5, 1, 2, float32(math.NaN()), float32(math.Inf(1))} {
		app.Post(func() {
			mgr.SetAtlasScale(s)
			mgr.ReleaseGroup("level1")
			mgr.LoadGroup("level1", func(err error) { loadErr = err })
		})
		app.WaitUntil(time.Second, func() bool { return mgr.Group("level1").Done() })
		if loadErr != nil {
			t.Fatalf("LoadGroup(scale=%v): %v", s, loadErr)
		}
		var a *sprite.Atlas
		app.Post(func() { a, _ = mgr.Atlas("actors") })
		app.Settle()
		if a == nil || a.Image.URI != "asset:atlases/actors.png" {
			t.Fatalf("SetAtlasScale(%v) loaded %+v, want 1x", s, a)
		}
	}

	// Inline-data images are not paired with reduced-scale JSON variants.
	app.Post(func() {
		mgr.SetAtlasScale(0.5)
		mgr.Group("inline").AddAtlas("inlineActors", "asset:atlases/actors.json", core.ImageSource{Data: []byte("inline-1x")})
		mgr.LoadGroup("inline", func(err error) { loadErr = err })
	})
	app.WaitUntil(time.Second, func() bool { return mgr.Group("inline").Done() })
	if loadErr != nil {
		t.Fatalf("LoadGroup(inline): %v", loadErr)
	}
	var inlineAtlas *sprite.Atlas
	app.Post(func() { inlineAtlas, _ = mgr.Atlas("inlineActors") })
	app.Settle()
	if inlineAtlas == nil || inlineAtlas.PageWidth != highActors.PageWidth {
		t.Fatalf("inline image atlas = %+v, want full-scale JSON (PageWidth %d)", inlineAtlas, highActors.PageWidth)
	}
}

func TestAtlasScaleSceneErrorsConcurrencyAndSuffixGuards(t *testing.T) {
	fullJSON := []byte(`{
  "frames": {"idle": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}},
  "meta": {"image": "hero.png", "size": {"w": 16, "h": 16}, "scale": "1"}
}`)
	halfJSON := []byte(`{
  "frames": {"idle": {"frame": {"x": 0, "y": 0, "w": 8, "h": 8}, "sourceSize": {"w": 8, "h": 8}}},
  "meta": {"image": "hero@0.5x.png", "size": {"w": 8, "h": 8}, "scale": "0.5"}
}`)
	soloJSON := []byte(`{
  "frames": {"coin": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}},
  "meta": {"image": "solo.png", "size": {"w": 16, "h": 16}, "scale": "1"}
}`)
	sceneYAML := []byte(`version: 2
name: ScaledScene
virtualWidth: 320
virtualHeight: 180
layers:
  - name: actors
    objects:
      - id: hero
        sprite: {atlas: sprites/hero, frame: idle}
      - id: coin
        sprite: {atlas: sprites/solo, frame: coin}
`)
	fsys := fstest.MapFS{
		"scenes/level.scene.yaml":  {Data: sceneYAML},
		"sprites/hero.json":        {Data: fullJSON},
		"sprites/hero.png":         {Data: []byte("png-1x")},
		"sprites/hero@0.5x.json":   {Data: halfJSON},
		"sprites/hero@0.5x.png":    {Data: []byte("png-0.5x")},
		"sprites/solo.json":        {Data: soloJSON},
		"sprites/solo.png":         {Data: []byte("solo-1x")},
		"sprites/broken@0.5x.json": {Data: []byte(`{not json`)},
		"sprites/broken.json":      {Data: fullJSON},
		"sprites/broken.png":       {Data: []byte("png-1x")},
		"sprites/broken@0.5x.png":  {Data: []byte("png-0.5x")},
	}

	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(fsys))
		mgr.SetAtlasScale(0.5)
		mgr.Group("scene").AddScene("level", "scenes/level.scene.yaml", nil)
		// Image already has @2x suffix: must NOT pair actors@0.5x.json with actors@2x.png.
		mgr.Group("suffixed").AddAtlas("fixed", "asset:sprites/hero.json", core.Src("asset:sprites/hero@2x.png"))
		// Corrupted @0.5x JSON must propagate parse error instead of silently falling back to 1x.
		mgr.Group("broken").AddAtlas("broken", "asset:sprites/broken.json", core.Src("asset:sprites/broken.png"))
		return core.View{}
	}, func(a *nsgotest.App) {
		a.ImageSizes = map[string]core.Size{
			"asset:sprites/hero.png":        {Width: 16, Height: 16},
			"asset:sprites/hero@0.5x.png":   {Width: 8, Height: 8},
			"asset:sprites/hero@2x.png":     {Width: 32, Height: 32},
			"asset:sprites/solo.png":        {Width: 16, Height: 16},
			"asset:sprites/broken.png":      {Width: 16, Height: 16},
			"asset:sprites/broken@0.5x.png": {Width: 8, Height: 8},
		}
	})

	// 1. AddScene resolves hero@0.5x.json and falls back to solo.json.
	var sceneErr error
	app.Post(func() {
		mgr.LoadGroup("scene", func(err error) { sceneErr = err })
	})
	app.WaitUntil(10*time.Second, func() bool { return mgr.Group("scene").Done() })
	if sceneErr != nil {
		t.Fatalf("LoadGroup(scene): %v", sceneErr)
	}
	var sceneHero, sceneSolo *sprite.Atlas
	app.Post(func() {
		sceneHero, _ = mgr.Atlas("sprites/hero")
		sceneSolo, _ = mgr.Atlas("sprites/solo")
	})
	app.Settle()
	if sceneHero == nil || sceneHero.PageWidth != 8 || !strings.HasSuffix(sceneHero.Image.URI, "hero@0.5x.png") {
		t.Fatalf("scene hero atlas = %+v, want @0.5x (PageWidth 8)", sceneHero)
	}
	if sceneSolo == nil || sceneSolo.PageWidth != 16 || !strings.HasSuffix(sceneSolo.Image.URI, "solo.png") {
		t.Fatalf("scene solo atlas = %+v, want fallback 1x (PageWidth 16)", sceneSolo)
	}

	// 2. Already-suffixed image URI stays paired with full JSON.
	var suffixedErr error
	app.Post(func() {
		mgr.LoadGroup("suffixed", func(err error) { suffixedErr = err })
	})
	app.WaitUntil(10*time.Second, func() bool { return mgr.Group("suffixed").Done() })
	if suffixedErr != nil {
		t.Fatalf("LoadGroup(suffixed): %v", suffixedErr)
	}
	var fixedAtlas *sprite.Atlas
	app.Post(func() { fixedAtlas, _ = mgr.Atlas("fixed") })
	app.Settle()
	if fixedAtlas == nil || fixedAtlas.PageWidth != 16 || fixedAtlas.Image.URI != "asset:sprites/hero@2x.png" {
		t.Fatalf("suffixed atlas = %+v, want 1x JSON with hero@2x.png", fixedAtlas)
	}

	// 3. Corrupted @0.5x JSON propagates parse error (no silent fallback to 1x).
	brokenDone := make(chan error, 1)
	app.Post(func() {
		mgr.LoadGroup("broken", func(err error) { brokenDone <- err })
	})
	app.WaitUntil(10*time.Second, func() bool { return mgr.Group("broken").Err() != nil })
	var brokenErr error
	select {
	case brokenErr = <-brokenDone:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for broken atlas error")
	}
	if brokenErr == nil || !strings.Contains(brokenErr.Error(), "broken@0.5x.json") {
		t.Fatalf("broken atlas err = %v, want error naming broken@0.5x.json", brokenErr)
	}

	// 4. Non-not-found IO error on @0.5x propagates (no silent fallback), and query strings are preserved.
	ioErr := errors.New("disk read failed")
	var (
		ioMgr *assets.Manager
		seen  []string
		mu    sync.Mutex
	)
	ioApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ioMgr = assets.NewManager(cx)
		ioMgr.SetAtlasScale(0.5)
		ioMgr.ReadAsset = func(_ context.Context, uri string) ([]byte, error) {
			mu.Lock()
			seen = append(seen, uri)
			mu.Unlock()
			switch uri {
			case "https://cdn.example/atlases/hero@0.5x.json?v=1":
				return nil, ioErr
			case "https://cdn.example/atlases/fallback@0.5x.json?v=2":
				return nil, fs.ErrNotExist
			case "https://cdn.example/atlases/fallback.json?v=2":
				return fullJSON, nil
			default:
				return nil, fs.ErrNotExist
			}
		}
		return core.View{}
	})
	errCh := make(chan error, 1)
	fbCh := make(chan *sprite.Atlas, 1)
	ioApp.Post(func() {
		ioMgr.LoadAtlas("https://cdn.example/atlases/hero.json?v=1", core.ImageSource{}, func(_ *sprite.Atlas, err error) {
			errCh <- err
		})
		ioMgr.LoadAtlas("https://cdn.example/atlases/fallback.json?v=2", core.ImageSource{}, func(a *sprite.Atlas, err error) {
			if err != nil {
				t.Errorf("fallback LoadAtlas: %v", err)
			}
			fbCh <- a
		})
	})
	ioApp.WaitUntil(10*time.Second, func() bool { return len(errCh) == 1 && len(fbCh) == 1 })
	if gotErr := <-errCh; !errors.Is(gotErr, ioErr) {
		t.Fatalf("IO error LoadAtlas = %v, want %v", gotErr, ioErr)
	}
	if fb := <-fbCh; fb == nil || fb.PageWidth != 16 {
		t.Fatalf("fallback LoadAtlas = %+v, want PageWidth 16", fb)
	}

	// 5. Concurrent SetAtlasScale while loading scenes and atlases must be race-free under -race.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				if i%2 == 0 {
					mgr.SetAtlasScale(0.5)
				} else {
					mgr.SetAtlasScale(1)
				}
			}
		}
	}()
	for range 6 {
		done := make(chan error, 1)
		app.Post(func() {
			mgr.ReleaseGroup("scene")
			mgr.LoadGroup("scene", func(err error) { done <- err })
		})
		app.WaitUntil(10*time.Second, func() bool { return len(done) == 1 })
		if err := <-done; err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("concurrent scene LoadGroup: %v", err)
		}
	}
	close(stop)
	wg.Wait()
}

type scaledLocaleCatalog struct {
	mu       sync.Mutex
	locale   string
	listener func([]string, string)
}

func (c *scaledLocaleCatalog) ResolvePath(name string) (string, bool) {
	c.mu.Lock()
	loc := c.locale
	c.mu.Unlock()
	switch name {
	case "atlases/ui.json", "atlases/ui.png":
		return "locales/" + loc + "/" + name, true
	default:
		return "", false
	}
}

func (c *scaledLocaleCatalog) OnReload(fn func([]string, string)) func() {
	c.mu.Lock()
	c.listener = fn
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		c.listener = nil
		c.mu.Unlock()
	}
}

func TestAtlasScaleWithLocaleCatalog(t *testing.T) {
	fullJSON := []byte(`{
  "frames": {"btn": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}},
  "meta": {"image": "ui.png", "size": {"w": 16, "h": 16}, "scale": "1"}
}`)
	halfJSON := []byte(`{
  "frames": {"btn": {"frame": {"x": 0, "y": 0, "w": 8, "h": 8}, "sourceSize": {"w": 8, "h": 8}}},
  "meta": {"image": "ui@0.5x.png", "size": {"w": 8, "h": 8}, "scale": "0.5"}
}`)
	fsys := fstest.MapFS{
		"locales/en/atlases/ui.json":      {Data: fullJSON},
		"locales/en/atlases/ui.png":       {Data: []byte("en-1x")},
		"locales/en/atlases/ui@0.5x.json": {Data: halfJSON},
		"locales/en/atlases/ui@0.5x.png":  {Data: []byte("en-0.5x")},
		"locales/ja/atlases/ui.json":      {Data: fullJSON},
		"locales/ja/atlases/ui.png":       {Data: []byte("ja-1x")},
	}
	cat := &scaledLocaleCatalog{locale: "en"}
	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithFS(fsys),
			assets.WithLocaleCatalog(cat),
			assets.WithAtlasScale(func() float32 { return 0.5 }),
			assets.WithSizes(map[string]int64{
				"asset:locales/en/atlases/ui@0.5x.json": 100,
				"asset:locales/en/atlases/ui@0.5x.png":  200,
				"asset:locales/en/atlases/ui.json":      1000,
				"asset:locales/en/atlases/ui.png":       2000,
			}),
		)
		mgr.Group("ui").AddAtlas("ui", "asset:atlases/ui.json", core.Src("asset:atlases/ui.png"))
		return core.View{}
	}, func(a *nsgotest.App) {
		a.ImageSizes = map[string]core.Size{
			"asset:locales/en/atlases/ui.png":      {Width: 16, Height: 16},
			"asset:locales/en/atlases/ui@0.5x.png": {Width: 8, Height: 8},
			"asset:locales/ja/atlases/ui.png":      {Width: 16, Height: 16},
		}
	})

	ch := make(chan error, 1)
	app.Post(func() { mgr.LoadGroup("ui", func(err error) { ch <- err }) })
	waitForLoad(t, app, ch)

	var (
		gotAtlas   *sprite.Atlas
		gotStats   assets.GroupStats
		bytesTotal int64
	)
	runOnEngine(app, func() {
		gotAtlas, _ = mgr.Atlas("ui")
		gotStats = mgr.Group("ui").Stats()
		bytesTotal = mgr.Group("ui").BytesTotal()
	})
	if gotAtlas == nil || gotAtlas.PageWidth != 8 || gotAtlas.Image.URI != "asset:locales/en/atlases/ui@0.5x.png" {
		t.Fatalf("en scaled localized atlas = %+v, want PageWidth 8 and locales/en/atlases/ui@0.5x.png", gotAtlas)
	}
	if len(gotStats.Assets) != 1 || gotStats.Assets[0].URI != "asset:locales/en/atlases/ui@0.5x.json" {
		t.Fatalf("en scaled localized stats = %+v, want locales/en/atlases/ui@0.5x.json", gotStats.Assets)
	}
	if bytesTotal != 300 {
		t.Fatalf("BytesTotal = %d, want 300 (locale-resolved 0.5x variant sizes)", bytesTotal)
	}

	// Standalone LoadAtlas also resolves locale first, then @0.5x variant.
	oneOffCh := make(chan *sprite.Atlas, 1)
	app.Post(func() {
		mgr.LoadAtlas("asset:atlases/ui.json", core.Src("asset:atlases/ui.png"), func(a *sprite.Atlas, err error) {
			if err != nil {
				t.Errorf("LoadAtlas: %v", err)
			}
			oneOffCh <- a
		})
	})
	waitUntil(t, app, func() bool { return len(oneOffCh) == 1 })
	if oneOff := <-oneOffCh; oneOff == nil || oneOff.PageWidth != 8 || oneOff.Image.URI != "asset:locales/en/atlases/ui@0.5x.png" {
		t.Fatalf("LoadAtlas en scaled localized = %+v, want PageWidth 8 and locales/en/atlases/ui@0.5x.png", oneOff)
	}

	// Switching to ja (which has only 1x atlas) reloads the group and falls back cleanly.
	app.Post(func() {
		cat.mu.Lock()
		cat.locale = "ja"
		fn := cat.listener
		cat.mu.Unlock()
		fn([]string{"ui"}, "ja")
	})
	waitUntil(t, app, func() bool {
		a, ok := mgr.Atlas("ui")
		return ok && a != nil && a.Image.URI == "asset:locales/ja/atlases/ui.png"
	})
	runOnEngine(app, func() {
		gotAtlas, _ = mgr.Atlas("ui")
		gotStats = mgr.Group("ui").Stats()
	})
	if gotAtlas.PageWidth != 16 || gotStats.Assets[0].URI != "asset:locales/ja/atlases/ui.json" {
		t.Fatalf("ja fallback localized atlas = %+v, stats = %+v, want PageWidth 16 and locales/ja/atlases/ui.json", gotAtlas, gotStats.Assets)
	}
}
