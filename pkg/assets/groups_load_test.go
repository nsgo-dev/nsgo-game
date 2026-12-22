package assets_test

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// builtAssets is a built assets folder with two levels, files both levels load, and files no group selects or that are not assets.
var builtAssets = fstest.MapFS{
	"levels/1/map.tmj":                 {Data: []byte("map-1")},
	"levels/1/props/tree.png":          {Data: []byte("tree")},
	"levels/2/map.tmj":                 {Data: []byte("map-2")},
	"sprites/hero.png":                 {Data: []byte("hero")},
	"sprites/hero.png.import.yaml":     {Data: []byte("version: 1\n")},
	"sounds/jump.wav":                  {Data: []byte("jump")},
	"menu/title.png":                   {Data: []byte("title")},
	".cache/levels/1/stale.tmj":        {Data: []byte("stale")},
	"groups.yaml":                      {Data: []byte("version: 1\n")},
	"levels/1/notes.go":                {Data: []byte("package levels\n")},
	"levels/1/map.tmj.source.yaml":     {Data: []byte("version: 1\n")},
	"levels/2/props/rock.png.disabled": {Data: []byte("rock")},
}

// countingReader reads "asset:" URIs from fsys and counts the reads of each path.
type countingReader struct {
	fsys  fs.FS
	mu    sync.Mutex
	reads map[string]int
	fail  atomic.Pointer[string]
}

func newCountingReader(fsys fs.FS) *countingReader {
	return &countingReader{fsys: fsys, reads: map[string]int{}}
}

func (r *countingReader) read(_ context.Context, uri string) ([]byte, error) {
	p, ok := strings.CutPrefix(uri, "asset:")
	if !ok {
		return nil, errors.New("not an asset URI")
	}
	r.mu.Lock()
	r.reads[p]++
	r.mu.Unlock()
	if f := r.fail.Load(); f != nil && *f == p {
		return nil, errors.New("disk unplugged")
	}
	return fs.ReadFile(r.fsys, p)
}

func (r *countingReader) snapshot() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.reads)
}

func parseGroupsT(t *testing.T, yaml string) *assets.GroupsFile {
	t.Helper()
	f, err := assets.ParseGroups([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

const levelGroups = `version: 1
groups:
  - name: level1
    include: [levels/1/**]
    labels: [level1]
  - name: level2
    include: [levels/2/**]
    exclude: ['**/*.disabled']
    labels: [level2]
  - name: shared-hero
    include: [sprites/hero.png, sounds/*.wav]
    labels: [level1, level2]
  - name: menu
    include: [menu/*]
`

// setDone reports whether s, which a posted LoadLabel may not have assigned yet, finished loading.
func setDone(s *assets.GroupSet) bool { return s != nil && s.Done() }

func groupNames(groups []*assets.Group) []string {
	names := make([]string, len(groups))
	for i, g := range groups {
		names[i] = g.Name()
	}
	return names
}

func TestLoadLabelLoadsItsGroupsAndKeepsSharedGroupsWhileAnotherLabelHoldsThem(t *testing.T) {
	r := newCountingReader(builtAssets)
	var (
		mgr            *assets.Manager
		level1, level2 *assets.GroupSet
		registerErr    error
		level1Done     atomic.Int32
		level1Err      error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithReadAsset(r.read))
		registerErr = mgr.LoadGroupsFile(parseGroupsT(t, levelGroups), builtAssets)
		return core.View{}
	})
	if registerErr != nil {
		t.Fatal(registerErr)
	}
	if got := groupNames(mgr.GroupsByLabel("level1")); !slices.Equal(got, []string{"level1", "shared-hero"}) {
		t.Fatalf("GroupsByLabel(level1) = %v", got)
	}
	if got := mgr.GroupsByLabel("nope"); got != nil {
		t.Fatalf("GroupsByLabel(nope) = %v, want nil", groupNames(got))
	}
	// Each group holds exactly its globs' assets, addressed by asset:<path>; sidecars, Go files, dot folders and the manifest itself are not assets.
	wantTotals := map[string]int{"level1": 2, "level2": 1, "shared-hero": 2, "menu": 1}
	for name, want := range wantTotals {
		g, ok := mgr.LookupGroup(name)
		if !ok {
			t.Fatalf("group %s is not registered", name)
		}
		if got := g.Total(); got != want {
			t.Fatalf("group %s holds %d assets, want %d", name, got, want)
		}
	}

	app.Post(func() {
		level1 = mgr.LoadLabel("level1", func(err error) {
			level1Err = err
			level1Done.Add(1)
		})
	})
	app.WaitUntil(time.Second, func() bool { return level1Done.Load() == 1 })
	if level1Err != nil || !level1.Done() || level1.Progress() != 1 || level1.Loaded() != 4 || level1.Total() != 4 {
		t.Fatalf("level1: err=%v done=%v progress=%v loaded=%d/%d", level1Err, level1.Done(), level1.Progress(), level1.Loaded(), level1.Total())
	}
	want := map[string]int{"levels/1/map.tmj": 1, "levels/1/props/tree.png": 1, "sprites/hero.png": 1, "sounds/jump.wav": 1}
	if got := r.snapshot(); !maps.Equal(got, want) {
		t.Fatalf("level1 read %v, want exactly %v", got, want)
	}
	if b, ok := level1.Bytes("asset:levels/1/props/tree.png"); !ok || string(b) != "tree" {
		t.Fatalf("level1 tree = %q, %v", b, ok)
	}
	if b, ok := mgr.Bytes("asset:sprites/hero.png"); !ok || string(b) != "hero" {
		t.Fatalf("Manager.Bytes(hero) = %q, %v", b, ok)
	}

	app.Post(func() { level2 = mgr.LoadLabel("level2", nil) })
	app.WaitUntil(time.Second, func() bool { return setDone(level2) })
	want["levels/2/map.tmj"] = 1
	if got := r.snapshot(); !maps.Equal(got, want) {
		t.Fatalf("after level2 read %v, want %v (the shared group loads once)", got, want)
	}

	app.Post(level1.Release)
	app.Settle()
	if _, ok := mgr.Bytes("asset:levels/1/map.tmj"); ok {
		t.Fatal("releasing level1 kept its own group loaded")
	}
	if level1.Done() || level1.Progress() != 0 || level1.Groups() != nil {
		t.Fatal("a released set still reports its groups")
	}
	if b, ok := level2.Bytes("asset:sprites/hero.png"); !ok || string(b) != "hero" || !level2.Done() {
		t.Fatalf("releasing level1 dropped the shared group level2 holds: %q, %v", b, ok)
	}

	// Releasing the last set releases the shared group, so loading level1 again reads it again.
	app.Post(func() {
		level2.Release()
		level2.Release()
	})
	app.Settle()
	if _, ok := mgr.Bytes("asset:sprites/hero.png"); ok {
		t.Fatal("releasing every set kept the shared group loaded")
	}
	app.Post(func() { level1 = mgr.LoadLabel("level1", nil) })
	app.WaitUntil(time.Second, func() bool { return level1.Done() })
	if got := r.snapshot()["sprites/hero.png"]; got != 2 {
		t.Fatalf("hero read %d times after a reload, want 2", got)
	}
}

func TestGroupsManifestReadsAnAssetTwoGroupsHoldOnce(t *testing.T) {
	r := newCountingReader(builtAssets)
	var (
		mgr       *assets.Manager
		sky, map1 *assets.GroupSet
		err       error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithReadAsset(r.read))
		// Both groups select the hero sprite, so it is one shared read rather than one per group.
		err = mgr.LoadGroupsFileURIs(parseGroupsT(t, `version: 1
groups:
  - name: overworld
    include: [sprites/*.png, menu/title.png]
    labels: [sky]
  - name: dungeon
    include: [sprites/hero.png, levels/1/map.tmj]
    labels: [map1]
`), []string{"asset:sprites/hero.png", "asset:menu/title.png", "asset:levels/1/map.tmj", "asset:sprites/hero.png"})
		return core.View{}
	})
	if err != nil {
		t.Fatal(err)
	}
	app.Post(func() {
		sky = mgr.LoadLabel("sky", nil)
		map1 = mgr.LoadLabel("map1", nil)
	})
	app.WaitUntil(time.Second, func() bool { return setDone(sky) && setDone(map1) })
	if got := r.snapshot()["sprites/hero.png"]; got != 1 {
		t.Fatalf("hero read %d times by two groups, want 1", got)
	}
	a, _ := sky.Bytes("asset:sprites/hero.png")
	b, _ := map1.Bytes("asset:sprites/hero.png")
	if string(a) != "hero" || &a[0] != &b[0] {
		t.Fatal("the two groups hold different copies of the hero sprite")
	}

	app.Post(sky.Release)
	app.Settle()
	if b, ok := map1.Bytes("asset:sprites/hero.png"); !ok || string(b) != "hero" {
		t.Fatal("releasing one group dropped the asset the other holds")
	}
	// A later group acquiring the asset while map1 still holds it shares that read.
	app.Post(func() { sky = mgr.LoadLabel("sky", nil) })
	app.WaitUntil(time.Second, func() bool { return sky.Done() })
	if got := r.snapshot()["sprites/hero.png"]; got != 1 {
		t.Fatalf("hero read %d times while one group held it, want 1", got)
	}

	app.Post(func() {
		sky.Release()
		map1.Release()
	})
	app.Settle()
	app.Post(func() { map1 = mgr.LoadLabel("map1", nil) })
	app.WaitUntil(time.Second, func() bool { return map1.Done() })
	if got := r.snapshot()["sprites/hero.png"]; got != 2 {
		t.Fatalf("hero read %d times after every holder released it, want 2", got)
	}
}

func TestLoadLabelRetriesAFailedSharedRead(t *testing.T) {
	r := newCountingReader(builtAssets)
	hero := "sprites/hero.png"
	r.fail.Store(&hero)
	var (
		mgr      *assets.Manager
		set      *assets.GroupSet
		firstErr atomic.Pointer[error]
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithReadAsset(r.read), assets.WithRetry(0, 0))
		if err := mgr.LoadGroupsFile(parseGroupsT(t, levelGroups), builtAssets); err != nil {
			t.Error(err)
		}
		set = mgr.LoadLabel("level1", func(err error) { firstErr.Store(&err) })
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool { return firstErr.Load() != nil })
	if err := *firstErr.Load(); err == nil || !strings.Contains(err.Error(), "disk unplugged") || set.Err() == nil || set.Done() {
		t.Fatalf("onDone err = %v, set.Err = %v, done = %v", err, set.Err(), set.Done())
	}

	r.fail.Store(nil)
	app.Post(func() { set.Load(nil) })
	app.WaitUntil(time.Second, func() bool { return set.Done() })
	if set.Err() != nil {
		t.Fatal(set.Err())
	}
	if b, ok := set.Bytes("asset:" + hero); !ok || string(b) != "hero" {
		t.Fatalf("hero after retry = %q, %v", b, ok)
	}
}

func TestLoadLabelRetriesATransientSharedReadAsGroupItemsDo(t *testing.T) {
	var attempts atomic.Int32
	read := func(_ context.Context, uri string) ([]byte, error) {
		if attempts.Add(1) == 1 {
			return nil, errors.New("connection reset by peer")
		}
		p, _ := strings.CutPrefix(uri, "asset:")
		return fs.ReadFile(builtAssets, p)
	}
	var (
		set    *assets.GroupSet
		done   atomic.Bool
		gotErr error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx, assets.WithReadAsset(read), assets.WithRetry(1, time.Millisecond))
		if err := mgr.LoadGroupsFileURIs(parseGroupsT(t, "version: 1\ngroups:\n  - name: menu\n    include: [menu/*]\n    labels: [menu]\n"), []string{"asset:menu/title.png"}); err != nil {
			t.Error(err)
		}
		set = mgr.LoadLabel("menu", func(err error) {
			gotErr = err
			done.Store(true)
		})
		return core.View{}
	})
	app.WaitUntil(time.Second, done.Load)
	if gotErr != nil || attempts.Load() != 2 {
		t.Fatalf("onDone err = %v after %d reads, want the WithRetry retry to recover from a transient error", gotErr, attempts.Load())
	}
	if b, ok := set.Bytes("asset:menu/title.png"); !ok || string(b) != "title" {
		t.Fatalf("title = %q, %v", b, ok)
	}
}

func TestLoadLabelReportsAnUnknownLabel(t *testing.T) {
	var (
		set *assets.GroupSet
		got error
	)
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx)
		set = mgr.LoadLabel("level9", func(err error) { got = err })
		return core.View{}
	})
	if got == nil || !strings.Contains(got.Error(), `"level9"`) || set.Err() != got || set.Done() || set.Groups() != nil {
		t.Fatalf("onDone err = %v, set.Err = %v", got, set.Err())
	}
}

func TestLoadGroupsFileRefusesGlobsThatMatchNoAsset(t *testing.T) {
	tests := []struct {
		name, yaml, field, msg string
	}{
		{"include", "version: 1\ngroups:\n  - name: level1\n    include: [levels/1/**]\n  - name: level3\n    include: [levels/3/**]\n", "groups[1].include[0]", `group "level3" include glob "levels/3/**" matches no built asset`},
		{"exclude", "version: 1\ngroups:\n  - name: level1\n    include: [levels/1/**]\n    exclude: ['**/*.psd']\n", "groups[0].exclude[0]", `group "level1" exclude glob "**/*.psd" matches no built asset`},
		{"everything excluded", "version: 1\ngroups:\n  - name: menu\n    include: [menu/*]\n    exclude: [menu/title.png]\n", "groups[0].exclude", `group "menu" holds no asset`},
		{"sidecar", "version: 1\ngroups:\n  - name: settings\n    include: ['**/*.import.yaml']\n", "groups[0].include[0]", `group "settings" include glob`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				mgr *assets.Manager
				err error
			)
			nsgotest.Start(t, func(cx *core.Scope) core.Node {
				mgr = assets.NewManager(cx)
				err = mgr.LoadGroupsFile(parseGroupsT(t, tt.yaml), builtAssets)
				return core.View{}
			})
			e, ok := loaderr.As(err)
			if !ok || e.Field != tt.field || !strings.Contains(err.Error(), tt.msg) {
				t.Fatalf("err = %v, want field %s and %q", err, tt.field, tt.msg)
			}
			if names := mgr.GroupNames(); len(names) != 0 {
				t.Fatalf("a refused manifest registered groups %v", names)
			}
		})
	}
}

func TestLoadGroupsFileRefusesNamesInUseAndForeignURIs(t *testing.T) {
	var existsErr, uriErr, dupErr error
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx)
		mgr.Group("menu")
		existsErr = mgr.LoadGroupsFile(parseGroupsT(t, levelGroups), builtAssets)
		uriErr = mgr.LoadGroupsFileURIs(parseGroupsT(t, "version: 1\ngroups:\n  - name: a\n    include: ['*']\n"), []string{"https://cdn.example/a.png"})
		f := parseGroupsT(t, "version: 1\ngroups:\n  - name: a\n    include: [menu/*]\n    labels: [x]\n")
		if err := mgr.LoadGroupsFile(f, builtAssets); err != nil {
			t.Error(err)
		}
		dupErr = mgr.LoadGroupsFile(f, builtAssets)
		if n := len(mgr.GroupsByLabel("x")); n != 1 {
			t.Errorf("label x names %d groups after a refused second registration, want 1", n)
		}
		return core.View{}
	})
	if existsErr == nil || !strings.Contains(existsErr.Error(), `group "menu"`) {
		t.Fatalf("registering over an existing group: %v", existsErr)
	}
	if uriErr == nil || !strings.Contains(uriErr.Error(), "not an asset: URI") {
		t.Fatalf("foreign URI: %v", uriErr)
	}
	if dupErr == nil {
		t.Fatal("registering the same manifest twice succeeded")
	}
}

func TestGroupsExpandMatchesDoubleStarAcrossFolders(t *testing.T) {
	f := parseGroupsT(t, `version: 1
groups:
  - name: ui
    include: [ui/**/*.png, sounds/click.wav]
    exclude: [ui/debug/**]
  - name: all
    include: ['**']
`)
	paths := []string{"ui/b.png", "ui/x/y/a.png", "ui/a.txt", "ui/debug/grid.png", "sounds/click.wav", "sounds/click.wav", "ui.png"}
	got, err := f.Expand(paths)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"sounds/click.wav", "ui/b.png", "ui/x/y/a.png"}; !slices.Equal(got[0], want) {
		t.Fatalf("ui = %v, want %v", got[0], want)
	}
	if want := []string{"sounds/click.wav", "ui.png", "ui/a.txt", "ui/b.png", "ui/debug/grid.png", "ui/x/y/a.png"}; !slices.Equal(got[1], want) {
		t.Fatalf("all = %v, want %v", got[1], want)
	}
	if _, err := f.Expand([]string{"../ui/a.png"}); err == nil {
		t.Fatal("Expand accepted a path outside the assets folder")
	}
}
