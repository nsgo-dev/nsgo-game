package assets_test

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// lfsPointer is a strict Git LFS pointer standing in for media whose content was not fetched.
const lfsPointer = "version https://git-lfs.github.com/spec/v1\noid sha256:1111111111111111111111111111111111111111111111111111111111111111\nsize 4096\n"

const (
	themeOGGURI  = "asset:music/theme.ogg"
	stonePNGURI  = "asset:images/stone.png"
	brokenOGGURI = "asset:music/broken.ogg"
)

// readLFSFixtures serves lfsPointer for the music and images the platform cannot decode, the hero atlas JSON, and a broken OGG that is not a pointer.
func readLFSFixtures(_ context.Context, uri string) ([]byte, error) {
	switch uri {
	case themeOGGURI, stonePNGURI:
		return []byte(lfsPointer), nil
	case heroJSONURI:
		return []byte(heroAtlasJSON), nil
	case brokenOGGURI:
		return []byte("OggS\x00broken"), nil
	}
	return nil, errors.New("not found")
}

// wantLFSError fails t unless err wraps the unfetched-pointer *loaderr.Error for file.
func wantLFSError(t *testing.T, what string, err error, file string) {
	t.Helper()
	e, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("%s: error %v is not a *loaderr.Error", what, err)
	}
	if e.File != file || e.Fix != `run "git lfs pull" to fetch the content` || !strings.Contains(e.Problem, "Git LFS pointer, content not fetched") {
		t.Fatalf("%s: error %#v, want the unfetched-pointer error for %s", what, e, file)
	}
}

// TestGroupReportsUnfetchedLFSPointer checks that a group's sound, image and atlas page whose files are unfetched Git LFS pointers fail the load with the error naming the file and the git lfs pull fix, instead of the platform's decode failure.
func TestGroupReportsUnfetchedLFSPointer(t *testing.T) {
	for _, tc := range []struct {
		name string
		add  func(*assets.Group)
		file string
		want string
	}{
		{"sound", func(g *assets.Group) { g.AddSound("theme", audio.Source{URI: themeOGGURI}) }, themeOGGURI, `assets: sound "theme": ` + themeOGGURI + ": Git LFS pointer"},
		{"image", func(g *assets.Group) { g.AddImage("stone", core.Src(stonePNGURI)) }, stonePNGURI, `assets: image "stone": ` + stonePNGURI + ": Git LFS pointer"},
		{"atlas", func(g *assets.Group) { g.AddAtlas("hero", heroJSONURI, core.Src(stonePNGURI)) }, stonePNGURI, `assets: atlas "hero": ` + stonePNGURI + ": Git LFS pointer"},
		{"inline image", func(g *assets.Group) {
			g.AddImage("stone", core.ImageSource{URI: stonePNGURI, Data: []byte(lfsPointer)})
		}, stonePNGURI, `assets: image "stone": ` + stonePNGURI + ": Git LFS pointer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan error, 1)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				mgr := assets.NewManager(cx, assets.WithReadAsset(readLFSFixtures))
				tc.add(mgr.Group("level"))
				mgr.LoadGroup("level", func(err error) { done <- err })
				return core.View{}
			}, envWithMedia()...)
			var err error
			app.WaitUntil(5*time.Second, func() bool {
				select {
				case err = <-done:
					return true
				default:
					return false
				}
			})
			wantLFSError(t, "LoadGroup", err, tc.file)
			if !strings.HasPrefix(err.Error(), tc.want) {
				t.Fatalf("LoadGroup error %q, want it to start with %q", err, tc.want)
			}
		})
	}
}

// TestLoadSoundReportsUnfetchedLFSPointer checks Manager.LoadSound for a pointer named by URI and passed as bytes, and that a sound that is not a pointer keeps the platform's decode error.
func TestLoadSoundReportsUnfetchedLFSPointer(t *testing.T) {
	var (
		mu   sync.Mutex
		errs = map[string]error{}
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx, assets.WithReadAsset(readLFSFixtures))
		for name, src := range map[string]audio.Source{
			"uri":    {URI: themeOGGURI},
			"data":   {Data: []byte(lfsPointer)},
			"broken": {URI: brokenOGGURI},
		} {
			mgr.LoadSound(src, func(_ *audio.Sound, err error) {
				mu.Lock()
				errs[name] = err
				mu.Unlock()
			})
		}
		return core.View{}
	}, envWithMedia()...)
	app.WaitUntil(5*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(errs) == 3
	})

	mu.Lock()
	defer mu.Unlock()
	wantLFSError(t, "LoadSound by URI", errs["uri"], themeOGGURI)
	wantLFSError(t, "LoadSound of bytes", errs["data"], "")
	if err := errs["broken"]; err == nil || !errors.Is(err, audio.Decode) || strings.Contains(err.Error(), "Git LFS") {
		t.Fatalf("LoadSound of a broken OGG = %v, want the platform's decode error", err)
	}
}

// TestSceneReportsUnfetchedLFSPointer checks that a scene's image dependency and atlas page, which the group keeps as bytes and the platform decodes only when drawn, fail the load with the error naming the file when they are unfetched Git LFS pointers.
func TestSceneReportsUnfetchedLFSPointer(t *testing.T) {
	for _, tc := range []struct {
		name string
		file string
		want string
	}{
		{"tileset image", "tiles/ground.png", "tiles/ground.png: Git LFS pointer"},
		{"atlas page", "sprites/hero.png", `assets: atlas "sprites/hero": sprites/hero.json: meta.image: sprites/hero.png: Git LFS pointer`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := sceneTestFiles()
			files[tc.file].Data = []byte(lfsPointer)
			done := make(chan error, 1)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				mgr := assets.NewManager(cx,
					assets.WithRetry(0, 0),
					assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) { return fs.ReadFile(files, uri) }),
				)
				mgr.Group("level1").AddScene("level1", "scenes/level1.scene.yaml", nil)
				mgr.LoadGroup("level1", func(err error) { done <- err })
				return core.View{}
			})
			var err error
			app.WaitUntil(5*time.Second, func() bool {
				select {
				case err = <-done:
					return true
				default:
					return false
				}
			})
			wantLFSError(t, "LoadGroup", err, tc.file)
			if !strings.HasPrefix(err.Error(), tc.want) {
				t.Fatalf("LoadGroup error %q, want it to start with %q", err, tc.want)
			}
		})
	}
}
