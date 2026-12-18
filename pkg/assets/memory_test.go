//go:build !release

package assets_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const memoryAtlasJSON = `{
	"frames": {"idle.png": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}},
	"meta": {"scale": "1", "size": {"w": 32, "h": 16}}
}`

func TestMemoryTrackerTracksDecodedSizesAndRelease(t *testing.T) {
	mem := gamedebug.NewMemoryTracker()
	var (
		mgr   *assets.Manager
		group *assets.Group
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithMemoryTracker(mem),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				switch uri {
				case heroJSONURI:
					return []byte(memoryAtlasJSON), nil
				case fontURI:
					return []byte("BMFont-data"), nil
				case mapURI:
					return []byte("map"), nil
				default:
					return nil, fmt.Errorf("unexpected uri %q", uri)
				}
			}),
		)
		group = mgr.Group("level1").
			AddAtlas("hero", heroJSONURI, core.Src(heroPNGURI)).
			AddImage("bg", core.Src(bgPNGURI)).
			AddSound("click", audio.Source{URI: clickURI}).
			AddBytes("font", fontURI).
			AddCustomSized("map", mapURI, func(data []byte) (any, int64, error) {
				return &fakeMap{Name: string(data)}, 4096, nil
			}, nil)
		mgr.LoadGroup("level1", nil)
		return core.View{}
	}, envWithMedia()...)
	app.WaitUntil(time.Second, func() bool { return group.Done() })

	pcmBytes := int64(math.Round((100 * time.Millisecond).Seconds() * 44100 * 2 * 2))
	want := int64(32*16*4 + 320*180*4 + len("BMFont-data") + 4096)
	want += pcmBytes
	if got := mem.GroupBytes("level1"); got != want {
		t.Fatalf("GroupBytes(level1) = %d, want %d", got, want)
	}
	if got := mem.TotalBytes(); got != want {
		t.Fatalf("TotalBytes() = %d, want %d", got, want)
	}
	groups := mem.Groups()
	if len(groups) != 1 || groups[0].Count != 5 || groups[0].ByKind[gamedebug.AssetAtlas] != 32*16*4 || groups[0].ByKind[gamedebug.AssetImage] != 320*180*4 || groups[0].ByKind[gamedebug.AssetAudio] != pcmBytes || groups[0].ByKind[gamedebug.AssetOther] != int64(len("BMFont-data")+4096) {
		t.Fatalf("Groups() = %+v, want one entry per loaded asset with decoded sizes", groups)
	}

	// Loading an already-loaded group does not track its assets a second time.
	app.Post(func() { mgr.LoadGroup("level1", nil) })
	app.Settle()
	if got := mem.TotalBytes(); got != want {
		t.Fatalf("TotalBytes() after repeated Load = %d, want %d", got, want)
	}

	app.Post(func() { mgr.ReleaseGroup("level1") })
	app.Settle()
	if got := mem.TotalBytes(); got != 0 {
		t.Fatalf("TotalBytes() after Release = %d, want 0", got)
	}

	app.Post(func() { mgr.LoadGroup("level1", nil) })
	app.WaitUntil(time.Second, func() bool { return group.Done() })
	if got := mem.TotalBytes(); got != want {
		t.Fatalf("TotalBytes() after reloading the released group = %d, want %d", got, want)
	}
	app.Post(func() { group.Reset() })
	app.Settle()
	if got := mem.TotalBytes(); got != 0 {
		t.Fatalf("TotalBytes() after Reset = %d, want 0", got)
	}
}

func TestMemoryTrackerAtlasWithoutPageSizeUsesImageSize(t *testing.T) {
	mem := gamedebug.NewMemoryTracker()
	var group *assets.Group
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx,
			assets.WithMemoryTracker(mem),
			assets.WithReadAsset(func(context.Context, string) ([]byte, error) {
				return []byte(`{"frames":{"idle.png":{"frame":{"x":0,"y":0,"w":16,"h":16},"sourceSize":{"w":16,"h":16}}}}`), nil
			}),
		)
		group = mgr.Group("level1").AddAtlas("hero", heroJSONURI, core.Src(heroPNGURI))
		mgr.LoadGroup("level1", nil)
		return core.View{}
	}, envWithMedia()...)
	app.WaitUntil(time.Second, func() bool { return group.Done() })
	if got, want := mem.TotalBytes(), int64(32*16*4); got != want {
		t.Fatalf("TotalBytes() for an atlas without meta.size = %d, want the prefetched 32x16 page, %d", got, want)
	}
	if atlas, ok := group.Atlas("hero"); !ok || atlas.PageWidth != 32 || atlas.PageHeight != 16 {
		t.Fatalf("Atlas(hero) = %v, ok %v; want a 32x16 page from the image", atlas, ok)
	}
}

func TestMemoryTrackerSetFSUntracksLoadedAssets(t *testing.T) {
	mem := gamedebug.NewMemoryTracker()
	var group *assets.Group
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx, assets.WithMemoryTracker(mem), assets.WithFS(fstest.MapFS{"data/value.txt": {Data: []byte("1234")}}))
		group = mgr.Group("level1").AddBytes("value", "asset:data/value.txt")
		mgr.LoadGroup("level1", nil)
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool { return group.Done() })
	if got := mem.TotalBytes(); got != 4 {
		t.Fatalf("TotalBytes() before SetFS = %d, want 4", got)
	}
	app.Post(func() { group.SetFS(fstest.MapFS{}) })
	app.Settle()
	if got := mem.TotalBytes(); got != 0 {
		t.Fatalf("TotalBytes() after SetFS = %d, want 0", got)
	}
}

func TestMemoryTrackerSetFSSameFilesystemKeepsLoadedAssets(t *testing.T) {
	mem := gamedebug.NewMemoryTracker()
	fsys := fstest.MapFS{"data/value.txt": {Data: []byte("1234")}}
	var group *assets.Group
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx, assets.WithMemoryTracker(mem))
		group = mgr.Group("level1").SetFS(fsys).AddBytes("value", "asset:data/value.txt")
		mgr.LoadGroup("level1", nil)
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool { return group.Done() })
	app.Post(func() { group.SetFS(fsys) })
	app.Settle()
	if got := mem.TotalBytes(); got != 4 {
		t.Fatalf("TotalBytes() after setting the same FS = %d, want 4", got)
	}
}

func TestMemoryTrackerFailedLoadUntracksPartialAssets(t *testing.T) {
	mem := gamedebug.NewMemoryTracker()
	fail := make(chan struct{})
	var (
		mgr     *assets.Manager
		group   *assets.Group
		doneErr error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithMemoryTracker(mem),
			assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
				switch uri {
				case "asset:good":
					return []byte("tracked before the failure"), nil
				case "asset:bad":
					select {
					case <-fail:
						return nil, errors.New("broken")
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				default:
					return nil, fmt.Errorf("unexpected uri %q", uri)
				}
			}),
		)
		group = mgr.Group("broken").AddBytes("good", "asset:good").AddBytes("bad", "asset:bad")
		mgr.LoadGroup("broken", func(err error) { doneErr = err })
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool { return group.Loaded() == 1 })
	if got, want := mem.TotalBytes(), int64(len("tracked before the failure")); got != want {
		t.Fatalf("TotalBytes() before failure = %d, want %d", got, want)
	}
	close(fail)
	app.WaitUntil(time.Second, func() bool { return doneErr != nil })
	// Already-loaded items stay retained (and accounted for) so Retry only loads
	// missing items; releasing the failed group untracks them completely.
	if got, want := mem.TotalBytes(), int64(len("tracked before the failure")); got != want {
		t.Fatalf("TotalBytes() while partial assets retained for retry = %d, want %d", got, want)
	}
	app.Post(func() { group.Release() })
	app.Settle()
	if got := mem.TotalBytes(); got != 0 {
		t.Fatalf("TotalBytes() after releasing failed group = %d, want 0", got)
	}
}

func TestMemoryTrackerReloadReplacesDecodedSizes(t *testing.T) {
	mem := gamedebug.NewMemoryTracker()
	fsys := fstest.MapFS{
		"sprites/hero.json": {Data: []byte(memoryAtlasJSON)},
		"fonts/pixel.fnt":   {Data: []byte("v1")},
	}
	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithMemoryTracker(mem), assets.WithFS(fsys))
		mgr.Group("level1").
			AddAtlas("hero", heroJSONURI, core.Src(heroPNGURI)).
			AddImage("bg", core.Src(bgPNGURI)).
			AddBytes("font", fontURI)
		mgr.LoadGroup("level1", nil)
		return core.View{}
	}, envWithMedia()...)
	app.WaitUntil(time.Second, func() bool { return mgr.Group("level1").Done() })
	if got, want := mem.TotalBytes(), int64(32*16*4+320*180*4+2); got != want {
		t.Fatalf("initial TotalBytes() = %d, want %d", got, want)
	}

	var err error
	app.Post(func() { _, err = mgr.Reload(heroJSONURI, []byte("{")) })
	app.Settle()
	if err == nil {
		t.Fatal("Reload with malformed atlas JSON succeeded")
	}
	if got, want := mem.TotalBytes(), int64(32*16*4+320*180*4+2); got != want {
		t.Fatalf("TotalBytes() after failed reload = %d, want unchanged %d", got, want)
	}

	atlas64 := atlasWithPageSize(64, 32)
	bg2x3 := encodedPNG(t, 2, 3)
	app.Post(func() {
		_, err = mgr.Reload(heroJSONURI, []byte(atlas64))
		if err != nil {
			return
		}
		_, err = mgr.Reload(bgPNGURI, bg2x3)
		if err != nil {
			return
		}
		_, err = mgr.Reload(fontURI, []byte("replacement"))
	})
	app.Settle()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := mem.TotalBytes(), int64(64*32*4+2*3*4+len("replacement")); got != want {
		t.Fatalf("TotalBytes() after hot reload = %d, want %d", got, want)
	}

	fsys["sprites/hero.json"] = &fstest.MapFile{Data: []byte(atlasWithPageSize(8, 7))}
	fsys["sprites/hero.png"] = &fstest.MapFile{Data: encodedPNG(t, 8, 7)}
	fsys["images/bg.png"] = &fstest.MapFile{Data: encodedPNG(t, 4, 5)}
	fsys["fonts/pixel.fnt"] = &fstest.MapFile{Data: []byte("next")}
	app.Post(func() { _, err = mgr.ReloadGroup(context.Background(), "level1") })
	app.Settle()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := mem.TotalBytes(), int64(8*7*4+4*5*4+len("next")); got != want {
		t.Fatalf("TotalBytes() after ReloadGroup = %d, want %d", got, want)
	}

	fsys["fonts/pixel.fnt"] = &fstest.MapFile{Data: []byte("final-size")}
	app.Post(func() { _, err = mgr.ReloadAsset(context.Background(), "level1", "font") })
	app.Settle()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := mem.TotalBytes(), int64(8*7*4+4*5*4+len("final-size")); got != want {
		t.Fatalf("TotalBytes() after ReloadAsset = %d, want %d", got, want)
	}
}

func TestMemoryTrackerReloadCustomSized(t *testing.T) {
	mem := gamedebug.NewMemoryTracker()
	fsys := fstest.MapFS{"maps/level.txt": {Data: []byte("aa")}}
	var (
		mgr   *assets.Manager
		group *assets.Group
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithMemoryTracker(mem), assets.WithFS(fsys))
		group = mgr.Group("level1").AddCustomSized("map", "asset:maps/level.txt", func(data []byte) (any, int64, error) {
			if string(data) == "bad" {
				return nil, 0, errors.New("invalid map")
			}
			return string(data), int64(len(data) * 16), nil
		}, nil)
		mgr.LoadGroup("level1", nil)
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool { return group.Done() })
	if got := mem.TotalBytes(); got != 32 {
		t.Fatalf("initial TotalBytes() = %d, want 32", got)
	}

	fsys["maps/level.txt"] = &fstest.MapFile{Data: []byte("bbbb")}
	var err error
	app.Post(func() { _, err = mgr.ReloadAsset(context.Background(), "level1", "map") })
	app.Settle()
	if err != nil {
		t.Fatal(err)
	}
	if got := mem.TotalBytes(); got != 64 {
		t.Fatalf("TotalBytes() after custom reload = %d, want 64", got)
	}

	fsys["maps/level.txt"] = &fstest.MapFile{Data: []byte("bad")}
	app.Post(func() { _, err = mgr.ReloadAsset(context.Background(), "level1", "map") })
	app.Settle()
	if err == nil {
		t.Fatal("ReloadAsset with an invalid custom asset succeeded")
	}
	if got := mem.TotalBytes(); got != 64 {
		t.Fatalf("TotalBytes() after failed custom reload = %d, want unchanged 64", got)
	}
}

func TestCustomSizedInitialLoadErrorFailsGroup(t *testing.T) {
	fsys := fstest.MapFS{"maps/bad.txt": {Data: []byte("bad")}}
	var (
		mgr     *assets.Manager
		group   *assets.Group
		loadErr error
		done    bool
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(fsys))
		group = mgr.Group("level1").AddCustomSized("map", "asset:maps/bad.txt", func([]byte) (any, int64, error) {
			return nil, 0, errors.New("corrupt map")
		}, nil)
		mgr.LoadGroup("level1", func(err error) {
			loadErr = err
			done = true
		})
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool { return done })
	if loadErr == nil || !strings.Contains(loadErr.Error(), "corrupt map") {
		t.Fatalf("LoadGroup err = %v, want corrupt map error", loadErr)
	}
	if group.Err() == nil {
		t.Fatal("group.Err() = nil, want load error")
	}
}

func TestMemoryTrackerBudgetCallbackFiresOncePerCrossing(t *testing.T) {
	mem := gamedebug.NewMemoryTracker()
	mem.SetBudget("level1", 4)
	mem.SetTotalBudget(4)
	var (
		mgr      *assets.Manager
		group    *assets.Group
		warnings []string
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithMemoryTracker(mem),
			assets.WithOnBudget(func(group string, err error) {
				if err == nil {
					t.Error("OnBudget received a nil error")
				}
				warnings = append(warnings, group)
			}),
			assets.WithFS(fstest.MapFS{"data/value.txt": {Data: []byte("12345")}}),
		)
		group = mgr.Group("level1").AddBytes("value", "asset:data/value.txt")
		mgr.LoadGroup("level1", nil)
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool { return group.Done() })
	if !slices.Equal(warnings, []string{"level1", ""}) {
		t.Fatalf("warnings after loading over budget = %v, want [level1 total]", warnings)
	}

	reload := func(data string) {
		t.Helper()
		var err error
		app.Post(func() { _, err = mgr.Reload("asset:data/value.txt", []byte(data)) })
		app.Settle()
		if err != nil {
			t.Fatal(err)
		}
	}
	reload("123456")
	if len(warnings) != 2 {
		t.Fatalf("warnings after growing while already over budget = %v, want no new crossing", warnings)
	}
	reload("1234")
	if len(warnings) != 2 {
		t.Fatalf("warnings at the exact budget boundary = %v, want none", warnings)
	}
	reload("12345")
	if !slices.Equal(warnings, []string{"level1", "", "level1", ""}) {
		t.Fatalf("warnings after returning under and crossing again = %v", warnings)
	}

	app.Post(func() { mgr.ReleaseGroup("level1") })
	app.Settle()
	app.Post(func() { mgr.LoadGroup("level1", nil) })
	app.WaitUntil(time.Second, func() bool { return group.Done() })
	if !slices.Equal(warnings, []string{"level1", "", "level1", "", "level1", ""}) {
		t.Fatalf("warnings after release and a new crossing = %v", warnings)
	}
}

func atlasWithPageSize(width, height int) string {
	return fmt.Sprintf(`{"frames":{"idle.png":{"frame":{"x":0,"y":0,"w":1,"h":1},"sourceSize":{"w":1,"h":1}}},"meta":{"size":{"w":%d,"h":%d}}}`, width, height)
}

func encodedPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
