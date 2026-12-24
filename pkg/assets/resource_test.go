package assets_test

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const kindAssetsPlugin resource.Kind = "assetsplug.item"

type assetsPluginItem struct {
	resource.Header `yaml:",inline"`
	Label           string `yaml:"label"`
	Power           int    `yaml:"power,omitempty"`
}

func (a *assetsPluginItem) Kind() resource.Kind { return kindAssetsPlugin }
func (a *assetsPluginItem) Validate() error     { return a.Header.Validate(kindAssetsPlugin) }

var registerAssetsPluginOnce sync.Once

func ensureAssetsPluginRegistered(t *testing.T) {
	t.Helper()
	var regErr error
	registerAssetsPluginOnce.Do(func() {
		if _, ok := resource.LookupKind(kindAssetsPlugin); !ok {
			regErr = resource.RegisterKind(resource.KindSpec{
				Kind: kindAssetsPlugin,
				New:  func(h resource.Header) resource.Resource { return &assetsPluginItem{Header: h} },
			})
		}
	})
	if regErr != nil {
		t.Fatalf("RegisterKind(%q): %v", kindAssetsPlugin, regErr)
	}
}

const (
	resTestMaterialYAML = "type: material\nversion: 1\nname: Enemy\nopacity: 0.8\nblend: multiply\n"
	resTestCurveYAML    = "type: curve\nversion: 1\nkeys:\n  - time: 0\n    value: 0\n  - time: 1\n    value: 1\n"
	resTestPluginYAML   = "type: assetsplug.item\nversion: 1\nlabel: Relic\npower: 7\n"
)

func TestGroupAddResourceProgressSharingAndRelease(t *testing.T) {
	ensureAssetsPluginRegistered(t)

	files := fstest.MapFS{
		"materials/enemy.material.yaml": &fstest.MapFile{Data: []byte(resTestMaterialYAML)},
		"curves/jump.curve.yaml":        &fstest.MapFile{Data: []byte(resTestCurveYAML)},
		"items/relic.item.yaml":         &fstest.MapFile{Data: []byte(resTestPluginYAML)},
	}
	lib := resource.NewLibrary(files)

	curveGate := make(chan struct{})
	curveRequested := make(chan struct{}, 1)

	var (
		mgr       *assets.Manager
		group     *assets.Group
		loopTicks int
		doneCh    = make(chan error, 1)
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		l := &gameloop.Loop{Update: func(time.Duration) { loopTicks++ }}
		l.Run(cx)

		mgr = assets.NewManager(cx,
			assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
				if uri == "curves/jump.curve.yaml" {
					select {
					case curveRequested <- struct{}{}:
					default:
					}
					select {
					case <-curveGate:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				return fs.ReadFile(files, uri)
			}),
			assets.WithSizes(map[string]int64{
				"materials/enemy.material.yaml": int64(len(resTestMaterialYAML)),
				"curves/jump.curve.yaml":        int64(len(resTestCurveYAML)),
				"items/relic.item.yaml":         int64(len(resTestPluginYAML)),
			}),
		)

		group = mgr.Group("level1").
			AddResource("enemyMat", "materials/enemy.material.yaml", lib).
			AddResource("jumpCurve", "curves/jump.curve.yaml", lib).
			AddResource("relic", "items/relic.item.yaml", lib)
		return core.View{}
	})

	app.Post(func() {
		group.Load(func(err error) { doneCh <- err })
	})

	app.WaitUntil(2*time.Second, func() bool {
		return len(curveRequested) > 0 && group.Loaded() == 2
	})
	app.Advance(50 * time.Millisecond)

	if p := group.Progress(); !(p > 0) || !(p < 1) {
		t.Fatalf("intermediate Progress() = %v, want strictly in (0, 1)", p)
	}
	if group.Total() != 3 || group.Loaded() != 2 {
		t.Fatalf("Loaded/Total = %d/%d, want 2/3", group.Loaded(), group.Total())
	}
	if group.BytesTotal() != int64(len(resTestMaterialYAML)+len(resTestCurveYAML)+len(resTestPluginYAML)) {
		t.Fatalf("BytesTotal = %d, unexpected", group.BytesTotal())
	}
	if group.BytesLoaded() <= 0 || group.BytesLoaded() >= group.BytesTotal() {
		t.Fatalf("intermediate BytesLoaded = %d, total = %d", group.BytesLoaded(), group.BytesTotal())
	}
	if loopTicks == 0 {
		t.Fatal("game loop did not tick while resources loaded")
	}

	close(curveGate)
	app.WaitUntil(2*time.Second, func() bool { return group.Done() })
	if err := <-doneCh; err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if !group.Done() || group.Progress() != 1 || group.Loaded() != 3 {
		t.Fatalf("after load: Done=%v Progress=%v Loaded=%d", group.Done(), group.Progress(), group.Loaded())
	}

	// Verify typed lookups, wrong-type refusal, Group.Get, Stats, and Library pointer sharing.
	var (
		mat     *resource.Material
		curve   *resource.Curve
		relic   *assetsPluginItem
		stats   assets.GroupStats
		checked bool
	)
	app.Post(func() {
		var ok bool
		if mat, ok = assets.GroupResource[*resource.Material](group, "enemyMat"); !ok {
			t.Errorf("GroupResource[*Material](enemyMat) = false")
		}
		if _, ok = assets.GroupResource[*resource.Curve](group, "enemyMat"); ok {
			t.Errorf("GroupResource[*Curve](enemyMat) succeeded for a Material")
		}
		if curve, ok = assets.GroupResource[*resource.Curve](group, "jumpCurve"); !ok {
			t.Errorf("GroupResource[*Curve](jumpCurve) = false")
		}
		if relic, ok = assets.GroupResource[*assetsPluginItem](group, "relic"); !ok {
			t.Errorf("GroupResource[*assetsPluginItem](relic) = false")
		}
		if got, ok := group.Get("relic"); !ok || got != relic {
			t.Errorf("group.Get(relic) = (%v, %v), want %v", got, ok, relic)
		}
		stats = group.Stats()
		checked = true
	})
	app.WaitUntil(2*time.Second, func() bool { return checked })

	for _, a := range stats.Assets {
		if a.Kind != "resource" || !a.Loaded || a.Bytes <= 0 {
			t.Errorf("asset stats %+v: want Kind=resource Loaded=true Bytes>0", a)
		}
	}
	if relic.Label != "Relic" || relic.Power != 7 {
		t.Fatalf("relic = %+v, want Label=Relic Power=7", relic)
	}

	libMat, err := lib.Material("materials/enemy.material.yaml")
	if err != nil {
		t.Fatalf("lib.Material: %v", err)
	}
	if libMat != mat {
		t.Fatal("GroupResource did not share the same *resource.Material pointer as Library")
	}
	libCurve, err := resource.LoadAs[*resource.Curve](lib, "curves/jump.curve.yaml")
	if err != nil {
		t.Fatalf("lib.LoadAs curve: %v", err)
	}
	if libCurve != curve {
		t.Fatal("GroupResource did not share the same *resource.Curve pointer as Library")
	}

	// Releasing the group drops all three resources from the library (even though lib.Material
	// and lib.LoadAs read them as cache hits while the group held them).
	released := false
	app.Post(func() {
		group.Release()
		if _, ok := assets.GroupResource[*resource.Material](group, "enemyMat"); ok {
			t.Errorf("GroupResource still returned enemyMat after Release")
		}
		released = true
	})
	app.WaitUntil(2*time.Second, func() bool { return released })

	for _, p := range []string{"materials/enemy.material.yaml", "curves/jump.curve.yaml", "items/relic.item.yaml"} {
		if lib.Loaded(p) {
			t.Errorf("lib.Loaded(%q) = true after group.Release", p)
		}
	}
}

func TestGroupAddResourceParseErrorIncludesFileAndLine(t *testing.T) {
	badYAML := "type: material\nversion: 1\nopacity: 2.5\n"
	files := fstest.MapFS{
		"materials/broken.material.yaml": &fstest.MapFile{Data: []byte(badYAML)},
	}
	lib := resource.NewLibrary(files)

	var (
		group   *assets.Group
		loadErr error
		done    bool
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx, assets.WithFS(files), assets.WithRetry(0, 0))
		group = mgr.Group("broken").AddResource("bad", "materials/broken.material.yaml", lib)
		return core.View{}
	})

	app.Post(func() {
		group.Load(func(err error) {
			loadErr = err
			done = true
		})
	})
	app.WaitUntil(2*time.Second, func() bool { return done })

	if loadErr == nil {
		t.Fatal("expected parse error, got nil")
	}
	var le *loaderr.Error
	if !errors.As(loadErr, &le) {
		t.Fatalf("error is %T (%v), want *loaderr.Error", loadErr, loadErr)
	}
	if le.File != "materials/broken.material.yaml" {
		t.Errorf("loaderr.File = %q, want materials/broken.material.yaml", le.File)
	}
	if le.Line != 3 {
		t.Errorf("loaderr.Line = %d, want 3 (error: %v)", le.Line, loadErr)
	}
	if !strings.Contains(loadErr.Error(), "materials/broken.material.yaml:3") {
		t.Errorf("error string %q does not include file:line", loadErr.Error())
	}
	if lib.Loaded("materials/broken.material.yaml") {
		t.Fatal("failed resource was cached in library")
	}
}

func TestGroupAddResourceMultiGroupRetainAndDirectLoadLifetime(t *testing.T) {
	files := fstest.MapFS{
		"materials/shared.material.yaml": &fstest.MapFile{Data: []byte(resTestMaterialYAML)},
		"curves/direct.curve.yaml":       &fstest.MapFile{Data: []byte(resTestCurveYAML)},
	}
	lib := resource.NewLibrary(files)

	// Load curves/direct.curve.yaml directly before any group touches it.
	directCurve, err := resource.LoadAs[*resource.Curve](lib, "curves/direct.curve.yaml")
	if err != nil {
		t.Fatalf("direct LoadAs: %v", err)
	}

	var (
		g1, g2       *assets.Group
		err1, err2   error
		done1, done2 bool
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx, assets.WithFS(files))
		g1 = mgr.Group("g1").
			AddResource("shared", "materials/shared.material.yaml", lib).
			AddResource("direct", "curves/direct.curve.yaml", lib)
		g2 = mgr.Group("g2").
			AddResource("shared", "materials/shared.material.yaml", lib)
		return core.View{}
	})

	app.Post(func() {
		g1.Load(func(err error) { err1, done1 = err, true })
		g2.Load(func(err error) { err2, done2 = err, true })
	})
	app.WaitUntil(2*time.Second, func() bool { return done1 && done2 })
	if err1 != nil || err2 != nil {
		t.Fatalf("Load errors: g1=%v g2=%v", err1, err2)
	}

	var m1, m2 *resource.Material
	var c1 *resource.Curve
	checked := false
	app.Post(func() {
		m1, _ = assets.GroupResource[*resource.Material](g1, "shared")
		m2, _ = assets.GroupResource[*resource.Material](g2, "shared")
		c1, _ = assets.GroupResource[*resource.Curve](g1, "direct")
		checked = true
	})
	app.WaitUntil(2*time.Second, func() bool { return checked })

	if m1 == nil || m1 != m2 {
		t.Fatalf("two groups did not share the same material pointer: %p vs %p", m1, m2)
	}
	if c1 != directCurve {
		t.Fatalf("group did not reuse directly loaded curve pointer: %p vs %p", c1, directCurve)
	}

	// Releasing g1 keeps shared (retained by g2) and direct (held by direct Load).
	step1 := false
	app.Post(func() {
		g1.Release()
		step1 = true
	})
	app.WaitUntil(2*time.Second, func() bool { return step1 })

	if !lib.Loaded("materials/shared.material.yaml") {
		t.Fatal("shared material dropped while g2 still retains it")
	}
	if !lib.Loaded("curves/direct.curve.yaml") {
		t.Fatal("directly loaded curve dropped when g1 released")
	}

	// Releasing g2 drops shared from lib.
	step2 := false
	app.Post(func() {
		g2.Release()
		step2 = true
	})
	app.WaitUntil(2*time.Second, func() bool { return step2 })

	if lib.Loaded("materials/shared.material.yaml") {
		t.Fatal("shared material still cached after last retaining group released")
	}
	// Direct load stays until the game explicitly releases it.
	if !lib.Loaded("curves/direct.curve.yaml") {
		t.Fatal("directly loaded curve vanished unexpectedly")
	}
	if !lib.Release("curves/direct.curve.yaml") {
		t.Fatal("explicit lib.Release for direct curve returned false")
	}
	if lib.Loaded("curves/direct.curve.yaml") {
		t.Fatal("direct curve still loaded after explicit lib.Release")
	}
}

func TestGroupAddResourceNilLibraryAndLibraryFSFallback(t *testing.T) {
	files := fstest.MapFS{
		"materials/enemy.material.yaml": &fstest.MapFile{Data: []byte(resTestMaterialYAML)},
		"curves/jump.curve.yaml":        &fstest.MapFile{Data: []byte(resTestCurveYAML)},
	}
	lib := resource.NewLibrary(files)

	var (
		gNilLib, gLibFS *assets.Group
		err1, err2      error
		done1, done2    bool
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgrWithFS := assets.NewManager(cx, assets.WithFS(files))
		gNilLib = mgrWithFS.Group("nillib").AddResource("mat", "materials/enemy.material.yaml", nil)

		// Manager without WithFS/WithReadAsset falls back to lib's fs.FS.
		mgrNoFS := assets.NewManager(cx)
		gLibFS = mgrNoFS.Group("libfs").AddResource("curve", "curves/jump.curve.yaml", lib)
		return core.View{}
	})

	app.Post(func() {
		gNilLib.Load(func(err error) { err1, done1 = err, true })
		gLibFS.Load(func(err error) { err2, done2 = err, true })
	})
	app.WaitUntil(2*time.Second, func() bool { return done1 && done2 })
	if err1 != nil || err2 != nil {
		t.Fatalf("Load errors: gNilLib=%v gLibFS=%v", err1, err2)
	}

	verified := false
	app.Post(func() {
		if m, ok := assets.GroupResource[*resource.Material](gNilLib, "mat"); !ok || m.Name != "Enemy" {
			t.Errorf("gNilLib mat = (%+v, %v), want Name=Enemy", m, ok)
		}
		if c, ok := assets.GroupResource[*resource.Curve](gLibFS, "curve"); !ok || len(c.Keys) != 2 {
			t.Errorf("gLibFS curve = (%+v, %v), want 2 keys", c, ok)
		}
		if _, ok := assets.GroupResource[*resource.Material](nil, "mat"); ok {
			t.Errorf("GroupResource on nil group returned true")
		}
		gNilLib.Release()
		gLibFS.Release()
		verified = true
	})
	app.WaitUntil(2*time.Second, func() bool { return verified })

	if lib.Loaded("curves/jump.curve.yaml") {
		t.Fatal("curve still cached in lib after gLibFS.Release")
	}
}
