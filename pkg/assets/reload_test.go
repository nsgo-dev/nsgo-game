package assets_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const heroAtlasJSONWithJump = `{
	"frames": {
		"idle.png": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}},
		"run.png":  {"frame": {"x": 16, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}},
		"jump.png": {"frame": {"x": 32, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}
	},
	"meta": {"scale": "1"}
}`

// loadReloadGroup starts an app whose manager has loaded a group with an atlas, an image and raw bytes from memory, and a canvas drawing from the manager's Revision.
func loadReloadGroup(t *testing.T) (*nsgotest.App, *assets.Manager, *int) {
	t.Helper()
	fsys := fstest.MapFS{
		"sprites/hero.json": {Data: []byte(heroAtlasJSON)},
		"fonts/pixel.fnt":   {Data: []byte("BMFont-v1")},
	}
	var (
		mgr   *assets.Manager
		draws int
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(fsys))
		mgr.Group("level1").
			AddAtlas("hero", heroJSONURI, core.Src(heroPNGURI)).
			AddImage("bg", core.Src(bgPNGURI)).
			AddBytes("font", fontURI)
		mgr.LoadGroup("level1", func(err error) {
			if err != nil {
				t.Errorf("LoadGroup: %v", err)
			}
		})
		return core.Canvas{
			Style: core.Style{Width: core.Pt(32), Height: core.Pt(32)},
			Draw: func(*core.Drawing, core.Size) {
				_ = mgr.Revision()
				draws++
			},
		}
	}, envWithMedia()...)
	app.WaitUntil(time.Second, func() bool { return mgr.Group("level1").Done() })
	return app, mgr, &draws
}

func TestReloadReplacesAtlasFramesInPlaceAndRedraws(t *testing.T) {
	app, mgr, draws := loadReloadGroup(t)

	var (
		held   = mustAtlas(t, app, mgr)
		names  []string
		err    error
		before = *draws
	)
	app.Post(func() { names, err = mgr.Reload("asset:/sprites/./hero.json", []byte(heroAtlasJSONWithJump)) })
	app.Settle()
	if err != nil || !slices.Equal(names, []string{"hero"}) {
		t.Fatalf("Reload = %v, %v, want [hero], nil", names, err)
	}
	if _, ok := held.Frames["jump.png"]; !ok || len(held.Frames) != 3 {
		t.Fatalf("held atlas frames = %v, want the reloaded three", held.Frames)
	}
	if held.Image.URI != heroPNGURI {
		t.Fatalf("atlas image = %+v, want %s kept", held.Image, heroPNGURI)
	}
	if *draws <= before {
		t.Fatal("canvas reading Revision did not redraw")
	}
	var rev int
	app.Post(func() { rev = mgr.Revision() })
	app.Settle()
	if rev != 1 {
		t.Fatalf("Revision = %d, want 1", rev)
	}
}

func TestReloadKeepsAtlasWhenNewJSONIsBroken(t *testing.T) {
	app, mgr, _ := loadReloadGroup(t)
	held := mustAtlas(t, app, mgr)

	var (
		names []string
		err   error
		rev   int
	)
	app.Post(func() {
		names, err = mgr.Reload(heroJSONURI, []byte(`{"frames": [`))
		rev = mgr.Revision()
	})
	app.Settle()
	if err == nil || !strings.Contains(err.Error(), `atlas "hero"`) {
		t.Fatalf("Reload error = %v, want the atlas's parse error", err)
	}
	if len(names) != 0 || rev != 0 {
		t.Fatalf("Reload replaced %v (revision %d), want nothing", names, rev)
	}
	if len(held.Frames) != 2 {
		t.Fatalf("broken JSON changed the atlas: %v", held.Frames)
	}
}

func TestReloadAtlasImageImageAndBytes(t *testing.T) {
	app, mgr, _ := loadReloadGroup(t)
	held := mustAtlas(t, app, mgr)

	png := []byte("new hero pixels")
	var (
		atlasNames, bgNames, fontNames, none []string
		err                                  error
		bg                                   core.ImageSource
		font                                 []byte
		rev                                  int
	)
	app.Post(func() {
		atlasNames, err = mgr.Reload(heroPNGURI, png)
		if err != nil {
			return
		}
		bgNames, err = mgr.Reload(bgPNGURI, []byte("new bg"))
		if err != nil {
			return
		}
		fontNames, err = mgr.Reload(fontURI, []byte("BMFont-v2"))
		if err != nil {
			return
		}
		none, err = mgr.Reload("asset:sounds/click.wav", []byte("RIFF"))
		bg, _ = mgr.Image("bg")
		font, _ = mgr.Bytes("font")
		rev = mgr.Revision()
	})
	app.Settle()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(atlasNames, []string{"hero"}) || !slices.Equal(bgNames, []string{"bg"}) || !slices.Equal(fontNames, []string{"font"}) || len(none) != 0 {
		t.Fatalf("reloaded %v %v %v %v, want [hero] [bg] [font] []", atlasNames, bgNames, fontNames, none)
	}
	if string(held.Image.Data) != string(png) || held.Image.URI != heroPNGURI || len(held.Frames) != 2 {
		t.Fatalf("atlas after image reload = %+v", held)
	}
	if string(bg.Data) != "new bg" || bg.URI != bgPNGURI {
		t.Fatalf("bg = %+v, want the new bytes under %s", bg, bgPNGURI)
	}
	if string(font) != "BMFont-v2" {
		t.Fatalf("font = %q", font)
	}
	if rev != 3 {
		t.Fatalf("Revision = %d, want 3", rev)
	}

	// The atlas's JSON reloaded after its image keeps drawing the new image.
	app.Post(func() { _, err = mgr.Reload(heroJSONURI, []byte(heroAtlasJSONWithJump)) })
	app.Settle()
	if err != nil {
		t.Fatal(err)
	}
	if string(held.Image.Data) != string(png) || len(held.Frames) != 3 {
		t.Fatalf("atlas after JSON reload = %+v", held)
	}
}

func TestReloadSkipsReleasedGroups(t *testing.T) {
	app, mgr, _ := loadReloadGroup(t)
	var (
		names []string
		err   error
	)
	app.Post(func() {
		mgr.ReleaseGroup("level1")
		names, err = mgr.Reload(heroJSONURI, []byte(heroAtlasJSONWithJump))
	})
	app.Settle()
	if err != nil || len(names) != 0 {
		t.Fatalf("Reload after release = %v, %v, want nothing", names, err)
	}
}

func TestReloadSkipsFilesAPackGroupReadsFromItsOwnFS(t *testing.T) {
	const sharedURI = "asset:data/shared.txt"
	base := fstest.MapFS{
		"sprites/hero.json": {Data: []byte(heroAtlasJSON)},
		"fonts/pixel.fnt":   {Data: []byte("BMFont-v1")},
		"data/shared.txt":   {Data: []byte("shared v1")},
	}
	pack := fstest.MapFS{
		"sprites/hero.json": {Data: []byte(heroAtlasJSON)},
		"fonts/pixel.fnt":   {Data: []byte("pack font")},
	}
	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(base))
		mgr.Group("base").
			AddAtlas("hero", heroJSONURI, core.Src(heroPNGURI)).
			AddBytes("font", fontURI)
		mgr.Group("dlc").SetFS(pack).
			AddAtlas("packHero", heroJSONURI, core.Src(heroPNGURI)).
			AddBytes("packFont", fontURI).
			AddBytes("shared", sharedURI)
		for _, name := range []string{"base", "dlc"} {
			mgr.LoadGroup(name, func(err error) {
				if err != nil {
					t.Errorf("LoadGroup(%s): %v", name, err)
				}
			})
		}
		return core.Canvas{Style: core.Style{Width: core.Pt(8), Height: core.Pt(8)}}
	}, envWithMedia()...)
	app.WaitUntil(time.Second, func() bool { return mgr.Group("base").Done() && mgr.Group("dlc").Done() })

	var (
		atlasNames, fontNames, sharedNames []string
		err                                error
		packHero                           *sprite.Atlas
		packFont, shared                   []byte
	)
	app.Post(func() {
		atlasNames, err = mgr.Reload(heroJSONURI, []byte(heroAtlasJSONWithJump))
		if err != nil {
			return
		}
		fontNames, err = mgr.Reload(fontURI, []byte("BMFont-v2"))
		if err != nil {
			return
		}
		sharedNames, err = mgr.Reload(sharedURI, []byte("shared v2"))
		packHero, _ = mgr.Atlas("packHero")
		packFont, _ = mgr.Bytes("packFont")
		shared, _ = mgr.Bytes("shared")
	})
	app.Settle()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(atlasNames, []string{"hero"}) || !slices.Equal(fontNames, []string{"font"}) {
		t.Fatalf("reloaded %v and %v, want only the base group's [hero] and [font]", atlasNames, fontNames)
	}
	if len(packHero.Frames) != 2 || string(packFont) != "pack font" {
		t.Fatalf("the pack's own files changed: %d frames, font %q", len(packHero.Frames), packFont)
	}
	// The pack has no data/shared.txt, so its group read the base file and shows the edit.
	if !slices.Equal(sharedNames, []string{"shared"}) || string(shared) != "shared v2" {
		t.Fatalf("shared = %v %q, want [shared] %q", sharedNames, shared, "shared v2")
	}
}

func TestReloadFollowsTheDensityTheScreenShows(t *testing.T) {
	const (
		heroImage   = "asset:images/hero.png"
		heroImage2x = "asset:images/hero@2x.png"
		sheet2x     = "asset:sprites/hero@2x.png"
	)
	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(fstest.MapFS{"sprites/hero.json": {Data: []byte(heroAtlasJSON)}}))
		// Inline bytes keep the test off image prefetching; Reload matches by URI either way.
		mgr.Group("ui").
			AddImage("hero", core.ImageSource{URI: heroImage, Scales: core.ScalesOf(1, 2), Data: []byte("embedded")}).
			AddAtlas("sheet", heroJSONURI, core.ImageSource{URI: heroPNGURI, Scales: core.ScalesOf(1, 2), Data: []byte("embedded sheet")})
		mgr.LoadGroup("ui", func(err error) {
			if err != nil {
				t.Errorf("LoadGroup: %v", err)
			}
		})
		return core.Canvas{Style: core.Style{Width: core.Pt(8), Height: core.Pt(8)}}
	}, nsgotest.Environment(core.Environment{PixelRatio: 2}))
	app.WaitUntil(time.Second, func() bool { return mgr.Group("ui").Done() })

	reload := func(uri, data string) ([]string, core.ImageSource, *sprite.Atlas) {
		t.Helper()
		var (
			names []string
			err   error
			img   core.ImageSource
			sheet *sprite.Atlas
		)
		app.Post(func() {
			names, err = mgr.Reload(uri, []byte(data))
			img, _ = mgr.Image("hero")
			sheet, _ = mgr.Atlas("sheet")
		})
		app.Settle()
		if err != nil {
			t.Fatal(err)
		}
		return names, img, sheet
	}

	// A 2x screen does not show the 1x file: saving it changes nothing.
	names, img, _ := reload(heroImage, "1x")
	if len(names) != 0 || string(img.Data) != "embedded" || img.Scales != core.ScalesOf(1, 2) {
		t.Fatalf("saving the 1x file replaced %v: %+v", names, img)
	}
	for i, data := range []string{"2x v1", "2x v2"} {
		names, img, _ = reload(heroImage2x, data)
		if !slices.Equal(names, []string{"hero"}) || string(img.Data) != data || img.URI != heroImage2x || img.Density() != 2 {
			t.Fatalf("save %d of the 2x file: %v, %+v (density %v)", i+1, names, img, img.Density())
		}
	}
	var sheet *sprite.Atlas
	names, _, sheet = reload(sheet2x, "sheet 2x")
	if !slices.Equal(names, []string{"sheet"}) || string(sheet.Image.Data) != "sheet 2x" || sheet.Image.Density() != 2 || len(sheet.Frames) != 2 {
		t.Fatalf("saving the atlas's 2x image: %v, %+v", names, sheet.Image)
	}
}

// mustAtlas returns the hero atlas the manager holds, read on the engine goroutine.
func mustAtlas(t *testing.T, app *nsgotest.App, mgr *assets.Manager) *sprite.Atlas {
	t.Helper()
	var (
		atlas *sprite.Atlas
		ok    bool
	)
	app.Post(func() { atlas, ok = mgr.Atlas("hero") })
	app.Settle()
	if !ok || atlas == nil {
		t.Fatal("hero atlas not loaded")
	}
	return atlas
}

type reloadTestStepper struct {
	steps int
	done  int
	val   any
	err   error
}

func (s *reloadTestStepper) Step(time.Duration) bool {
	s.done++
	return s.done >= s.steps
}

func (s *reloadTestStepper) Result() (any, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.val, nil
}

func TestReloadCustomSizedAndSteppedAssets(t *testing.T) {
	const (
		glbURI  = "asset:models/crate.glb"
		meshURI = "asset:models/hero.mesh"
		ktxURI  = "asset:textures/albedo.ktx2"
	)
	fsys := fstest.MapFS{
		"models/crate.glb":     {Data: []byte("GLB-v1")},
		"models/hero.mesh":     {Data: []byte("MESH-v1")},
		"textures/albedo.ktx2": {Data: []byte("KTX2-v1")},
	}
	pack := fstest.MapFS{
		"models/crate.glb": {Data: []byte("PACK-GLB")},
	}
	var (
		mu       sync.Mutex
		released []string
		tracker  = gamedebug.NewMemoryTracker()
		mgr      *assets.Manager
	)
	recordRelease := func(v any) {
		mu.Lock()
		released = append(released, v.(string))
		mu.Unlock()
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(fsys), assets.WithMemoryTracker(tracker), assets.WithStepBudget(0))
		mgr.Group("world").
			AddCustom("crate", glbURI, func(b []byte) (any, error) {
				if string(b) == "CORRUPT" {
					return nil, errors.New("bad glb header")
				}
				return "model:" + string(b), nil
			}, recordRelease).
			AddCustomSized("heroMesh", meshURI, func(b []byte) (any, int64, error) {
				if string(b) == "CORRUPT" {
					return nil, 0, errors.New("bad mesh")
				}
				return "mesh:" + string(b), int64(len(b)) * 100, nil
			}, recordRelease).
			AddStepped("albedo", ktxURI, func(_ context.Context, b []byte) (assets.Stepper, error) {
				// SteppedLoader must run on the engine goroutine.
				_ = cx.Env().PixelRatio()
				if string(b) == "CORRUPT" {
					return &reloadTestStepper{steps: 1, err: errors.New("bad ktx2")}, nil
				}
				return &reloadTestStepper{steps: 2, val: "ktx2:" + string(b)}, nil
			}, recordRelease)
		mgr.Group("dlc").SetFS(pack).
			AddCustom("packCrate", glbURI, func(b []byte) (any, error) {
				return "pack:" + string(b), nil
			}, recordRelease)
		for _, g := range []string{"world", "dlc"} {
			mgr.LoadGroup(g, func(err error) {
				if err != nil {
					t.Errorf("LoadGroup(%s): %v", g, err)
				}
			})
		}
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool { return mgr.Group("world").Done() && mgr.Group("dlc").Done() })

	// Capture initial memory tracker accounting before reloads.
	worldBefore := tracker.GroupBytes("world")
	totalBefore := tracker.TotalBytes()
	wantMeshDelta := int64(len("MESH-v2-longer")-len("MESH-v1")) * 100
	if worldBefore <= 0 || totalBefore <= 0 {
		t.Fatalf("expected positive tracked memory before reload: world=%d total=%d", worldBefore, totalBefore)
	}

	var (
		names                   []string
		err                     error
		gotCrate, gotMesh, gotK any
		gotPack                 any
		rev                     int
	)
	app.Post(func() {
		names, err = mgr.Reload(glbURI, []byte("GLB-v2"))
		if err != nil {
			return
		}
		if !slices.Equal(names, []string{"crate"}) {
			t.Errorf("Reload(glb) = %v, want [crate] (packCrate must stay on pack FS)", names)
		}
		names, err = mgr.Reload(meshURI, []byte("MESH-v2-longer"))
		if err != nil {
			return
		}
		if !slices.Equal(names, []string{"heroMesh"}) {
			t.Errorf("Reload(mesh) = %v, want [heroMesh]", names)
		}
		names, err = mgr.Reload(ktxURI, []byte("KTX2-v2"))
		if err != nil {
			return
		}
		if !slices.Equal(names, []string{"albedo"}) {
			t.Errorf("Reload(ktx2) = %v, want [albedo]", names)
		}
		gotCrate, _ = mgr.Get("crate")
		gotMesh, _ = mgr.Get("heroMesh")
		gotK, _ = mgr.Get("albedo")
		gotPack, _ = mgr.Get("packCrate")
		rev = mgr.Revision()
	})
	app.Settle()
	if err != nil {
		t.Fatal(err)
	}
	if gotCrate != "model:GLB-v2" || gotMesh != "mesh:MESH-v2-longer" || gotK != "ktx2:KTX2-v2" || gotPack != "pack:PACK-GLB" {
		t.Fatalf("after reload: crate=%v mesh=%v ktx2=%v pack=%v", gotCrate, gotMesh, gotK, gotPack)
	}
	if rev != 3 {
		t.Fatalf("Revision = %d, want 3", rev)
	}
	// Verify memory tracker reflects the exact sizedLoader delta (plus crate/albedo raw byte deltas = 0).
	if got := tracker.GroupBytes("world"); got != worldBefore+wantMeshDelta {
		t.Fatalf("tracker.GroupBytes(world) = %d, want %d (before=%d + delta=%d)", got, worldBefore+wantMeshDelta, worldBefore, wantMeshDelta)
	}
	if got := tracker.TotalBytes(); got != totalBefore+wantMeshDelta {
		t.Fatalf("tracker.TotalBytes() = %d, want %d", got, totalBefore+wantMeshDelta)
	}
	mu.Lock()
	gotReleased := slices.Clone(released)
	mu.Unlock()
	if !slices.Equal(gotReleased, []string{"model:GLB-v1", "mesh:MESH-v1", "ktx2:KTX2-v1"}) {
		t.Fatalf("released = %v, want old v1 values disposed", gotReleased)
	}

	// Corrupt payloads fail cleanly, keep previous values intact, do not release them, and do not bump Revision.
	for _, tc := range []struct {
		uri  string
		want string
	}{
		{glbURI, "bad glb header"},
		{meshURI, "bad mesh"},
		{ktxURI, "bad ktx2"},
	} {
		app.Post(func() {
			names, err = mgr.Reload(tc.uri, []byte("CORRUPT"))
			rev = mgr.Revision()
		})
		app.Settle()
		if err == nil || !strings.Contains(err.Error(), tc.want) || len(names) != 0 || rev != 3 {
			t.Fatalf("corrupt Reload(%s) = (%v, %v) rev=%d, want error %q and rev=3", tc.uri, names, err, rev, tc.want)
		}
	}
	app.Post(func() {
		gotCrate, _ = mgr.Get("crate")
		gotMesh, _ = mgr.Get("heroMesh")
		gotK, _ = mgr.Get("albedo")
	})
	app.Settle()
	if gotCrate != "model:GLB-v2" || gotMesh != "mesh:MESH-v2-longer" || gotK != "ktx2:KTX2-v2" {
		t.Fatalf("corrupt reloads mutated live values: crate=%v mesh=%v ktx2=%v", gotCrate, gotMesh, gotK)
	}
	mu.Lock()
	afterCorrupt := len(released)
	mu.Unlock()
	if afterCorrupt != 3 {
		t.Fatalf("corrupt reloads invoked release hook (%d total, want 3)", afterCorrupt)
	}
	if got := tracker.TotalBytes(); got != totalBefore+wantMeshDelta {
		t.Fatalf("corrupt reloads mutated tracker.TotalBytes() = %d, want %d", got, totalBefore+wantMeshDelta)
	}
}

func TestReloadSoundAsyncSwapCleanupAndErrorPreservation(t *testing.T) {
	fsys := fstest.MapFS{
		"sounds/click.wav": {Data: []byte("wav-disk-v1")},
	}
	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(fsys))
		mgr.Group("sfx").
			AddSound("click", audio.Source{URI: clickURI}).
			AddSound("inline", audio.Source{Data: []byte("inline-v1")}).
			AddSound("platformOnly", audio.Source{URI: jumpURI})
		mgr.LoadGroup("sfx", func(err error) {
			if err != nil {
				t.Errorf("LoadGroup: %v", err)
			}
		})
		return core.View{}
	},
		nsgotest.Environment(playsAudio),
		func(a *nsgotest.App) {
			a.AudioDurations = map[string]time.Duration{
				clickURI:      100 * time.Millisecond,
				jumpURI:       150 * time.Millisecond,
				"inline-v1":   80 * time.Millisecond,
				"wav-v2":      250 * time.Millisecond,
				"wav-disk-v2": 400 * time.Millisecond,
			}
		},
	)
	app.WaitUntil(time.Second, func() bool { return mgr.Group("sfx").Done() })

	var firstSound *audio.Sound
	app.Post(func() { firstSound, _ = mgr.Sound("click") })
	app.Settle()
	if firstSound == nil || firstSound.Duration() != 100*time.Millisecond {
		t.Fatalf("initial sound = %v, want 100ms", firstSound)
	}
	// A looping playback of the sound the game kept, such as background music, must survive the reload.
	var looping *audio.Playback
	app.Post(func() { looping = firstSound.Play(audio.Voice{Loop: true}) })
	app.Settle()
	if looping.Ended() {
		t.Fatal("looping playback ended before any reload")
	}

	// Live reload via Manager.Reload decodes asynchronously, swaps the sound, keeps the old one open, and bumps Revision.
	var (
		names []string
		err   error
	)
	app.Post(func() { names, err = mgr.Reload(clickURI, []byte("wav-v2")) })
	app.Settle()
	if err != nil || !slices.Equal(names, []string{"click"}) {
		t.Fatalf("Reload(click) = (%v, %v), want [click], nil", names, err)
	}
	var (
		secondSound *audio.Sound
		rev         int
	)
	app.Post(func() {
		secondSound, _ = mgr.Sound("click")
		rev = mgr.Revision()
	})
	app.Settle()
	if secondSound == nil || secondSound == firstSound || secondSound.Duration() != 250*time.Millisecond {
		t.Fatalf("reloaded sound = %v (dur %v), want new 250ms sound", secondSound, secondSound.Duration())
	}
	if rev != 1 {
		t.Fatalf("Revision after sound reload = %d, want 1", rev)
	}
	// The replaced sound stays open: its playbacks go on and a handle the game kept (a sound.Mixer effect, say) still plays.
	var replayed *audio.Playback
	app.Post(func() { replayed = firstSound.Play(audio.Voice{Loop: true}) })
	app.Settle()
	if looping.Ended() || replayed.Ended() {
		t.Fatalf("replaced sound was closed: looping ended=%v, new play ended=%v", looping.Ended(), replayed.Ended())
	}

	// Corrupt/undecodable sound bytes preserve the previous working sound and leave Revision unchanged.
	app.Post(func() { _, err = mgr.Reload(clickURI, []byte("corrupt-wav-not-in-durations")) })
	app.Settle()
	if err != nil {
		t.Fatalf("unexpected sync error: %v", err)
	}
	var afterCorrupt *audio.Sound
	app.Post(func() {
		afterCorrupt, _ = mgr.Sound("click")
		rev = mgr.Revision()
	})
	app.Settle()
	if afterCorrupt != secondSound || rev != 1 {
		t.Fatalf("corrupt sound reload replaced sound (%v != %v) or bumped rev=%d", afterCorrupt, secondSound, rev)
	}

	// Empty sound file fails immediately and keeps previous sound.
	app.Post(func() { names, err = mgr.Reload(clickURI, nil) })
	app.Settle()
	if err == nil || len(names) != 0 {
		t.Fatalf("empty sound Reload = (%v, %v), want error", names, err)
	}

	// ReloadAsset and ReloadGroup reload file-backed sounds, skip inline-only sounds, and skip missing-file sounds on ReloadGroup.
	fsys["sounds/click.wav"] = &fstest.MapFile{Data: []byte("wav-disk-v2")}
	var groupRes []assets.ReloadedAsset
	app.Post(func() { groupRes, err = mgr.ReloadGroup(context.Background(), "sfx") })
	app.Settle()
	if err != nil || len(groupRes) != 3 {
		t.Fatalf("ReloadGroup(sfx) = (%+v, %v)", groupRes, err)
	}
	if groupRes[0].Name != "click" || groupRes[0].Skipped != "" || groupRes[0].Err != nil {
		t.Fatalf("click reload item = %+v", groupRes[0])
	}
	if groupRes[1].Name != "inline" || groupRes[1].Skipped != assets.SkippedNoFile {
		t.Fatalf("inline reload item = %+v, want SkippedNoFile", groupRes[1])
	}
	if groupRes[2].Name != "platformOnly" || groupRes[2].Skipped != assets.SkippedNoFile {
		t.Fatalf("platformOnly reload item = %+v, want SkippedNoFile", groupRes[2])
	}
	var thirdSound *audio.Sound
	app.Post(func() {
		thirdSound, _ = mgr.Sound("click")
		rev = mgr.Revision()
	})
	app.Settle()
	if thirdSound == nil || thirdSound == secondSound || thirdSound.Duration() != 400*time.Millisecond {
		t.Fatalf("ReloadGroup sound = %v (dur %v), want new 400ms sound", thirdSound, thirdSound.Duration())
	}
	if rev != 2 {
		t.Fatalf("Revision after ReloadGroup sound = %d, want 2", rev)
	}
	if looping.Ended() || replayed.Ended() {
		t.Fatalf("ReloadGroup closed a replaced sound: looping ended=%v, replayed ended=%v", looping.Ended(), replayed.Ended())
	}

	// Releasing the group closes the current sound and every sound a reload replaced.
	app.Post(func() { mgr.ReleaseGroup("sfx") })
	app.Settle()
	var afterRelease []*audio.Playback
	app.Post(func() {
		for _, s := range []*audio.Sound{firstSound, secondSound, thirdSound} {
			afterRelease = append(afterRelease, s.Play(audio.Voice{}))
		}
	})
	app.Settle()
	for i, p := range afterRelease {
		if !p.Ended() {
			t.Fatalf("sound %d still playable after ReleaseGroup", i)
		}
	}
	if !looping.Ended() || !replayed.Ended() {
		t.Fatalf("playbacks of a replaced sound outlived ReleaseGroup: looping ended=%v, replayed ended=%v", looping.Ended(), replayed.Ended())
	}
}

// TestReloadSoundDecodeErrorReachesOnReloadError checks that a sound decode failing after Reload returned is reported to WithOnReloadError, and that a decode that succeeds reports nothing.
func TestReloadSoundDecodeErrorReachesOnReloadError(t *testing.T) {
	type reloadErr struct {
		group, name string
		err         error
	}
	var (
		mgr    *assets.Manager
		failed []reloadErr
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithOnReloadError(func(group, name string, err error) {
			failed = append(failed, reloadErr{group, name, err})
		}))
		mgr.Group("sfx").AddSound("click", audio.Source{URI: clickURI})
		mgr.LoadGroup("sfx", func(err error) {
			if err != nil {
				t.Errorf("LoadGroup: %v", err)
			}
		})
		return core.View{}
	},
		nsgotest.Environment(playsAudio),
		func(a *nsgotest.App) {
			a.AudioDurations = map[string]time.Duration{clickURI: 100 * time.Millisecond, "wav-v2": 250 * time.Millisecond}
		},
	)
	app.WaitUntil(time.Second, func() bool { return mgr.Group("sfx").Done() })

	var err error
	app.Post(func() { _, err = mgr.Reload(clickURI, []byte("wav-v2")) })
	app.Settle()
	if err != nil || len(failed) != 0 {
		t.Fatalf("decodable Reload = %v, OnReloadError calls %+v, want none", err, failed)
	}

	app.Post(func() { _, err = mgr.Reload(clickURI, []byte("corrupt-wav-not-in-durations")) })
	app.Settle()
	if err != nil {
		t.Fatalf("Reload returned %v, want the decode error to arrive later", err)
	}
	if len(failed) != 1 || failed[0].group != "sfx" || failed[0].name != "click" || failed[0].err == nil || !strings.Contains(failed[0].err.Error(), `sound "click"`) {
		t.Fatalf("OnReloadError calls = %+v, want one for sfx/click", failed)
	}
	var snd *audio.Sound
	app.Post(func() { snd, _ = mgr.Sound("click") })
	app.Settle()
	if snd == nil || snd.Duration() != 250*time.Millisecond {
		t.Fatalf("sound after failed decode = %v, want the 250ms sound kept", snd)
	}
}

// TestReplacingSoundSpecClosesRetiredSounds checks that registering a loaded sound's name again closes the sounds earlier reloads replaced, not only the current one.
func TestReplacingSoundSpecClosesRetiredSounds(t *testing.T) {
	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx)
		mgr.Group("sfx").AddSound("click", audio.Source{URI: clickURI})
		mgr.LoadGroup("sfx", func(err error) {
			if err != nil {
				t.Errorf("LoadGroup: %v", err)
			}
		})
		return core.View{}
	},
		nsgotest.Environment(playsAudio),
		func(a *nsgotest.App) {
			a.AudioDurations = map[string]time.Duration{clickURI: 100 * time.Millisecond, "wav-v2": 250 * time.Millisecond}
		},
	)
	app.WaitUntil(time.Second, func() bool { return mgr.Group("sfx").Done() })

	var retired, current *audio.Sound
	app.Post(func() { retired, _ = mgr.Sound("click") })
	app.Settle()
	app.Post(func() { _, _ = mgr.Reload(clickURI, []byte("wav-v2")) })
	app.Settle()
	app.Post(func() { current, _ = mgr.Sound("click") })
	app.Settle()
	if retired == nil || current == nil || current == retired {
		t.Fatalf("sound reload did not swap: retired=%v current=%v", retired, current)
	}
	var looping *audio.Playback
	app.Post(func() { looping = retired.Play(audio.Voice{Loop: true}) })
	app.Settle()
	if looping.Ended() {
		t.Fatal("retired sound closed before the spec was replaced")
	}

	app.Post(func() { mgr.Group("sfx").AddSound("click", audio.Source{URI: clickURI}) })
	app.Settle()
	var plays []*audio.Playback
	app.Post(func() {
		plays = append(plays, retired.Play(audio.Voice{}), current.Play(audio.Voice{}))
	})
	app.Settle()
	if !looping.Ended() || !plays[0].Ended() {
		t.Fatalf("retired sound outlived its replaced spec: looping ended=%v, new play ended=%v", looping.Ended(), plays[0].Ended())
	}
	if !plays[1].Ended() {
		t.Fatal("current sound outlived its replaced spec")
	}
}

// TestReloadCancelMidCustomFetchReleasesUnusedValue exercises disposing a scope
// while Manager.Reload is blocked inside an off-thread kindCustom loader, verifying
// no data race and that the fetched value is released once the loader unblocks.
func TestReloadCancelMidCustomFetchReleasesUnusedValue(t *testing.T) {
	const modelURI = "asset:models/statue.glb"
	fsys := fstest.MapFS{"models/statue.glb": {Data: []byte("v1")}}
	var (
		mu       sync.Mutex
		released []string
		calls    int
	)
	started := make(chan struct{})
	unblock := make(chan struct{})

	posted := make(chan func(), 64)
	root := core.NewRoot(core.RootOptions{Post: func(fn func()) { posted <- fn }})
	mgr := assets.NewManager(root, assets.WithFS(fsys))
	mgr.Group("world").AddCustomLoader("statue", modelURI, func(_ context.Context, data []byte) (any, error) {
		mu.Lock()
		calls++
		c := calls
		mu.Unlock()
		if c == 2 {
			close(started)
			<-unblock
		}
		return "statue:" + string(data), nil
	}, func(v any) {
		mu.Lock()
		released = append(released, v.(string))
		mu.Unlock()
	})
	done := false
	mgr.LoadGroup("world", func(err error) {
		if err != nil {
			t.Errorf("LoadGroup: %v", err)
		}
		done = true
	})
	for !done {
		(<-posted)()
	}

	reloadDone := make(chan error, 1)
	go func() {
		_, err := mgr.Reload(modelURI, []byte("v2"))
		reloadDone <- err
	}()
	<-started

	// Dispose the manager scope while the worker is blocked inside the custom loader.
	root.Dispose()
	select {
	case err := <-reloadDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Reload after dispose = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Reload did not unblock after scope disposal")
	}

	// Unblock the worker; the abandoned v2 value must be released cleanly with no race.
	close(unblock)
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		hasV2 := slices.Contains(released, "statue:v2")
		mu.Unlock()
		if hasV2 {
			break
		}
		if time.Now().After(deadline) {
			mu.Lock()
			t.Fatalf("abandoned v2 custom value was not released; released=%v", released)
			mu.Unlock()
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestReloadCustomReentrantReleaseAndPostSteppedGroupChange verifies that
// g.custom is swapped before old.release runs (preventing double-release or nil-map
// panics on re-entrant Release/Get) and that a stepped loader mutating the group
// releases its newly produced value cleanly.
func TestReloadCustomReentrantReleaseAndPostSteppedGroupChange(t *testing.T) {
	const (
		reentrantURI = "asset:data/reentrant.bin"
		steppedURI   = "asset:data/stepped.ktx2"
	)
	fsys := fstest.MapFS{
		"data/reentrant.bin": {Data: []byte("v1")},
		"data/stepped.ktx2":  {Data: []byte("s1")},
	}
	var (
		mgr             *assets.Manager
		mu              sync.Mutex
		released        []string
		seenDuringClose any
		triggerRelease  bool
		stepRelease     bool
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(fsys), assets.WithStepBudget(0))
		mgr.Group("reentrant").AddCustom("item", reentrantURI, func(b []byte) (any, error) {
			return "item:" + string(b), nil
		}, func(v any) {
			s := v.(string)
			mu.Lock()
			released = append(released, s)
			mu.Unlock()
			if triggerRelease && s == "item:v1" {
				// Re-entrantly inspect the new value and release the group inside old.release.
				seenDuringClose, _ = mgr.Get("item")
				mgr.ReleaseGroup("reentrant")
			}
		})
		mgr.Group("stepped").AddStepped("tex", steppedURI, func(_ context.Context, b []byte) (assets.Stepper, error) {
			return &reloadTestStepper{steps: 1, val: "tex:" + string(b)}, nil
		}, func(v any) {
			mu.Lock()
			released = append(released, v.(string))
			mu.Unlock()
		})
		mgr.LoadGroup("reentrant", func(err error) {
			if err != nil {
				t.Errorf("LoadGroup(reentrant): %v", err)
			}
		})
		mgr.LoadGroup("stepped", func(err error) {
			if err != nil {
				t.Errorf("LoadGroup(stepped): %v", err)
			}
		})
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool {
		return mgr.Group("reentrant").Done() && mgr.Group("stepped").Done()
	})

	// 1. Re-entrant Get + ReleaseGroup inside old.release sees v2 and releases v2 cleanly without double-releasing v1.
	app.Post(func() {
		triggerRelease = true
		_, err := mgr.Reload(reentrantURI, []byte("v2"))
		if err != nil {
			t.Errorf("Reload(reentrant): %v", err)
		}
	})
	app.Settle()
	if seenDuringClose != "item:v2" {
		t.Fatalf("Get during old.release = %v, want item:v2", seenDuringClose)
	}
	mu.Lock()
	relCopy := slices.Clone(released)
	mu.Unlock()
	v1Count, v2Count := 0, 0
	for _, r := range relCopy {
		switch r {
		case "item:v1":
			v1Count++
		case "item:v2":
			v2Count++
		}
	}
	if v1Count != 1 || v2Count != 1 {
		t.Fatalf("release counts = v1:%d v2:%d (released=%v), want 1 each", v1Count, v2Count, relCopy)
	}

	// 2. Group released during steppedLoader execution must release the produced value and return an error.
	var stepErr error
	app.Post(func() {
		mgr.Group("stepped").Release()
		mgr.Group("stepped").AddStepped("tex", steppedURI, func(_ context.Context, b []byte) (assets.Stepper, error) {
			if stepRelease {
				mgr.ReleaseGroup("stepped")
			}
			return &reloadTestStepper{steps: 1, val: "tex:" + string(b)}, nil
		}, func(v any) {
			mu.Lock()
			released = append(released, v.(string))
			mu.Unlock()
		})
		mgr.LoadGroup("stepped", func(err error) {
			if err != nil {
				t.Errorf("reload stepped LoadGroup: %v", err)
			}
		})
	})
	app.WaitUntil(time.Second, func() bool { return mgr.Group("stepped").Done() })

	app.Post(func() {
		stepRelease = true
		_, stepErr = mgr.Reload(steppedURI, []byte("s2"))
	})
	app.Settle()
	if stepErr == nil || !strings.Contains(stepErr.Error(), "changed during the reload") {
		t.Fatalf("Reload when steppedLoader released group = %v, want group changed error", stepErr)
	}
	mu.Lock()
	hasS2Released := slices.Contains(released, "tex:s2")
	mu.Unlock()
	if !hasS2Released {
		t.Fatalf("produced stepped value tex:s2 was not released after group change; released=%v", released)
	}
}

// TestReloadSkipsNonLoadedGroups verifies Reload and ReloadAsset skip groups in
// stateFailed or stateLoading rather than running loaders or discarding sounds.
func TestReloadSkipsNonLoadedGroups(t *testing.T) {
	const (
		okURI   = "asset:data/ok.txt"
		failURI = "asset:data/missing.txt"
	)
	var (
		mgr       *assets.Manager
		loadCalls int
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithRetry(0, 0), assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
			if uri == failURI {
				return nil, errors.New("intentional missing file")
			}
			return []byte("ok-v1"), nil
		}))
		mgr.Group("broken").
			AddCustom("ok", okURI, func(b []byte) (any, error) {
				loadCalls++
				return string(b), nil
			}, nil).
			AddBytes("bad", failURI)
		mgr.LoadGroup("broken", nil)
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool { return mgr.Group("broken").Err() != nil })

	callsBefore := loadCalls
	var (
		names []string
		items []assets.ReloadedAsset
		err   error
	)
	app.Post(func() {
		names, err = mgr.Reload(okURI, []byte("ok-v2"))
		if err != nil {
			return
		}
		items, err = mgr.ReloadAsset(context.Background(), "broken", "ok")
	})
	app.Settle()
	if err != nil || len(names) != 0 || len(items) != 0 || loadCalls != callsBefore {
		t.Fatalf("non-loaded group reload ran unexpectedly: names=%v items=%+v err=%v calls=%d->%d", names, items, err, callsBefore, loadCalls)
	}
}

// TestReloadSoundStaleGenerationGuards covers overlapping rapid reloads,
// ReleaseGroup while a sound decode is in flight, and spec replacement via AddSound.
func TestReloadSoundStaleGenerationGuards(t *testing.T) {
	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx)
		mgr.Group("sfx").AddSound("click", audio.Source{URI: clickURI})
		mgr.LoadGroup("sfx", func(err error) {
			if err != nil {
				t.Errorf("LoadGroup: %v", err)
			}
		})
		return core.View{}
	},
		nsgotest.Environment(playsAudio),
		func(a *nsgotest.App) {
			a.AudioDurations = map[string]time.Duration{
				clickURI: 100 * time.Millisecond,
				"wav-v2": 200 * time.Millisecond,
				"wav-v3": 350 * time.Millisecond,
				"wav-v4": 450 * time.Millisecond,
			}
		},
	)
	app.WaitUntil(time.Second, func() bool { return mgr.Group("sfx").Done() })

	// 1. Overlapping reloads in the same engine turn: v2 is superseded by v3.
	var rev int
	app.Post(func() {
		_, _ = mgr.Reload(clickURI, []byte("wav-v2"))
		_, _ = mgr.Reload(clickURI, []byte("wav-v3"))
	})
	app.Settle()
	var snd *audio.Sound
	app.Post(func() {
		snd, _ = mgr.Sound("click")
		rev = mgr.Revision()
	})
	app.Settle()
	if snd == nil || snd.Duration() != 350*time.Millisecond || rev != 1 {
		t.Fatalf("overlapping sound reload: snd=%v dur=%v rev=%d, want 350ms rev=1", snd, snd.Duration(), rev)
	}

	// 2. ReleaseGroup while sound reload is in flight must not resurrect the sound or bump Revision.
	app.Post(func() {
		_, _ = mgr.Reload(clickURI, []byte("wav-v4"))
		mgr.ReleaseGroup("sfx")
	})
	app.Settle()
	var ok bool
	app.Post(func() {
		snd, ok = mgr.Sound("click")
		rev = mgr.Revision()
	})
	app.Settle()
	if ok || snd != nil || rev != 1 {
		t.Fatalf("in-flight sound reload resurrected released group: ok=%v snd=%v rev=%d", ok, snd, rev)
	}

	// 3. Re-loading and replacing the spec with AddSound while a reload is in flight invalidates soundReloadGen.
	app.Post(func() {
		mgr.LoadGroup("sfx", func(err error) {
			if err != nil {
				t.Errorf("reload sfx: %v", err)
			}
		})
	})
	app.WaitUntil(time.Second, func() bool { return mgr.Group("sfx").Done() })
	app.Post(func() {
		_, _ = mgr.Reload(clickURI, []byte("wav-v2"))
		// Replacing the spec invokes releaseSpecValue, bumping soundReloadGen.
		mgr.Group("sfx").AddSound("click", audio.Source{URI: clickURI})
	})
	app.Settle()
	app.Post(func() {
		snd, ok = mgr.Sound("click")
		rev = mgr.Revision()
	})
	app.Settle()
	if ok || snd != nil || rev != 1 {
		t.Fatalf("in-flight sound reload resurrected replaced spec: ok=%v snd=%v rev=%d", ok, snd, rev)
	}
}
