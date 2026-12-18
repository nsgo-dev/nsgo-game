package assets_test

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const sceneTestAtlasJSON = `{
	"frames": {
		"idle": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}
	},
	"meta": {"image": "hero.png", "scale": "1"}
}`

const sceneTestTilesetYAML = `version: 1
tileWidth: 16
tileHeight: 16
image: tiles/ground.png
columns: 2
tileCount: 4
`

const sceneTestMaterialYAML = `version: 1
type: material
opacity: 0.75
blend: lighter
`

const sceneTestParticlesYAML = `version: 1
rate: 10
maxParticles: 16
lifetimeMin: 1s
lifetimeMax: 2s
`

const sceneTestEnemyPrefabYAML = `version: 2
layers:
  - name: actors
    objects:
      - id: body
        sprite: {atlas: sprites/hero, frame: idle}
`

const sceneTestLevelYAML = `version: 2
name: Level 1
virtualWidth: 320
virtualHeight: 180
layers:
  - name: terrain
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 2
      height: 1
      tilesetFile: tiles/ground.tileset.yaml
      tileLayers:
        - name: floor
          rows: ["0 1"]
  - name: actors
    objects:
      - id: hero
        x: 32
        "y": 48
        sprite: {atlas: sprites/hero, frame: idle}
        material: materials/glow.material.yaml
        particles: {file: fx/sparks.particles.yaml}
      - id: enemy_1
        scene: prefabs/enemy.scene.yaml
`

func sceneTestFiles() fstest.MapFS {
	return fstest.MapFS{
		"scenes/level1.scene.yaml":     &fstest.MapFile{Data: []byte(sceneTestLevelYAML)},
		"prefabs/enemy.scene.yaml":     &fstest.MapFile{Data: []byte(sceneTestEnemyPrefabYAML)},
		"sprites/hero.json":            &fstest.MapFile{Data: []byte(sceneTestAtlasJSON)},
		"sprites/hero.png":             &fstest.MapFile{Data: []byte("PNGDATA")},
		"tiles/ground.tileset.yaml":    &fstest.MapFile{Data: []byte(sceneTestTilesetYAML)},
		"tiles/ground.png":             &fstest.MapFile{Data: []byte("TILEPNG")},
		"materials/glow.material.yaml": &fstest.MapFile{Data: []byte(sceneTestMaterialYAML)},
		"fx/sparks.particles.yaml":     &fstest.MapFile{Data: []byte(sceneTestParticlesYAML)},
	}
}

func TestGroupAddSceneProgressAndBuild(t *testing.T) {
	files := sceneTestFiles()
	atlasGate := make(chan struct{})
	particlesGate := make(chan struct{})
	atlasRequested := make(chan struct{}, 1)
	particlesRequested := make(chan struct{}, 1)

	var (
		mgr        *assets.Manager
		group      *assets.Group
		loopTicks  int
		progresses []float64
		doneCh     = make(chan error, 1)
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		l := &gameloop.Loop{Update: func(time.Duration) { loopTicks++ }}
		l.Run(cx)

		mgr = assets.NewManager(cx, assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
			switch uri {
			case "sprites/hero.json":
				select {
				case atlasRequested <- struct{}{}:
				default:
				}
				select {
				case <-atlasGate:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			case "fx/sparks.particles.yaml":
				select {
				case particlesRequested <- struct{}{}:
				default:
				}
				select {
				case <-particlesGate:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return fs.ReadFile(files, uri)
		}))

		group = mgr.Group("level1").AddScene("level1", "scenes/level1.scene.yaml", nil)
		cx.Effect(func() {
			progresses = append(progresses, group.Progress())
		})
		return core.View{}
	})

	app.Post(func() {
		group.Load(func(err error) { doneCh <- err })
	})

	// Wait until scene parsing discovered dependencies and both gated deps are in flight.
	app.WaitUntil(2*time.Second, func() bool {
		return group.Total() > 1 && len(atlasRequested) > 0 && len(particlesRequested) > 0
	})
	// Game loop ticks smoothly while dependencies load in the background.
	app.Advance(100 * time.Millisecond)
	app.WaitUntil(2*time.Second, func() bool {
		return group.Progress() > 0 && group.Progress() < 1
	})
	if loopTicks == 0 {
		t.Fatal("game loop did not tick while scene loaded")
	}
	if group.Done() {
		t.Fatal("group reported Done before gated dependencies finished")
	}
	if _, ok := group.Scene("level1"); ok {
		t.Fatal("Scene returned built scene before dependencies finished")
	}

	// Unblock atlas first; progress advances further while still waiting for particles.
	midProgress := group.Progress()
	close(atlasGate)
	app.WaitUntil(2*time.Second, func() bool {
		_, ok := group.Atlas("sprites/hero")
		return ok && group.Progress() > midProgress
	})
	if group.Done() {
		t.Fatal("group reported Done while particles still blocked")
	}

	// Unblock particles; Build runs on the engine goroutine and completes the group.
	close(particlesGate)
	app.WaitUntil(2*time.Second, func() bool { return group.Done() })
	var loadErr error
	select {
	case loadErr = <-doneCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Load callback")
	}
	if loadErr != nil {
		t.Fatalf("Load failed: %v", loadErr)
	}
	if group.Progress() != 1 {
		t.Fatalf("Progress=%v, want 1", group.Progress())
	}

	// Verify monotonic progress samples.
	for i := 1; i < len(progresses); i++ {
		if progresses[i] < progresses[i-1] {
			t.Fatalf("progress went backwards: %v", progresses)
		}
	}

	built, ok := group.Scene("level1")
	if !ok || built == nil {
		t.Fatal("group.Scene(level1) missing after Load")
	}
	if builtMgr, ok := mgr.Scene("level1"); !ok || builtMgr != built {
		t.Fatal("mgr.Scene(level1) mismatch")
	}
	if hero := built.Object("hero"); hero == nil || hero.Sprite == nil || hero.Material == nil || hero.Emitter == nil {
		t.Fatalf("hero built object incomplete: %+v", hero)
	}
	if enemyBody := built.Object("enemy_1/body"); enemyBody == nil || enemyBody.Sprite == nil {
		t.Fatalf("instanced enemy_1/body missing or has no sprite: %+v", enemyBody)
	}
	if terrain := built.Layer("terrain"); terrain == nil || terrain.Map == nil {
		t.Fatalf("terrain tilemap layer missing or has no Map: %+v", terrain)
	}
}

func TestGroupAddSceneDependencyFailureAndRetry(t *testing.T) {
	files := sceneTestFiles()
	var (
		failParticles atomic.Bool
		readCounts    sync.Map
		mgr           *assets.Manager
		group         *assets.Group
	)
	failParticles.Store(true)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithRetry(0, 0),
			assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
				v, _ := readCounts.LoadOrStore(uri, new(atomic.Int32))
				v.(*atomic.Int32).Add(1)
				if uri == "fx/sparks.particles.yaml" && failParticles.Load() {
					return nil, errors.New("boom: particles unreadable")
				}
				return fs.ReadFile(files, uri)
			}),
		)
		group = mgr.Group("level1").AddScene("level1", "scenes/level1.scene.yaml", nil)
		return core.View{}
	})

	firstDone := make(chan error, 1)
	app.Post(func() {
		group.Load(func(err error) { firstDone <- err })
	})

	app.WaitUntil(2*time.Second, func() bool { return group.Err() != nil })
	var err1 error
	select {
	case err1 = <-firstDone:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for first Load callback")
	}
	if err1 == nil || !strings.Contains(err1.Error(), "boom: particles unreadable") {
		t.Fatalf("first load error = %v, want boom", err1)
	}
	if group.Done() {
		t.Fatal("Done=true after failed load")
	}
	if _, ok := group.Scene("level1"); ok {
		t.Fatal("Scene should not be present after failed load")
	}

	// Retry after fixing the failing dependency: succeeds and builds the scene.
	failParticles.Store(false)
	secondDone := make(chan error, 1)
	app.Post(func() {
		group.Load(func(err error) { secondDone <- err })
	})

	app.WaitUntil(2*time.Second, func() bool { return group.Done() })
	var err2 error
	select {
	case err2 = <-secondDone:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for retry Load callback")
	}
	if err2 != nil {
		t.Fatalf("retry load error = %v, want nil", err2)
	}
	if group.Err() != nil {
		t.Fatalf("Err=%v after retry", group.Err())
	}
	if built, ok := group.Scene("level1"); !ok || built == nil || built.Object("hero") == nil {
		t.Fatalf("Scene missing after retry: %v, %v", built, ok)
	}
}

func TestGroupAddSceneReleaseAndReload(t *testing.T) {
	files := sceneTestFiles()
	var (
		mgr   *assets.Manager
		group *assets.Group
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(files))
		group = mgr.Group("level1").AddScene("level1", "scenes/level1.scene.yaml", sceneformat.FSAssets{FS: files})
		return core.View{}
	})

	doneCh := make(chan error, 1)
	app.Post(func() {
		group.Load(func(err error) { doneCh <- err })
	})
	app.WaitUntil(2*time.Second, func() bool { return group.Done() })
	if err := <-doneCh; err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, ok := group.Scene("level1"); !ok {
		t.Fatal("Scene missing after load")
	}

	// Release clears the built scene, drops generated dependency specs, and resets progress.
	app.Post(func() {
		mgr.ReleaseGroup("level1")
	})
	app.Settle()

	if _, ok := group.Scene("level1"); ok {
		t.Fatal("Scene still present after ReleaseGroup")
	}
	if _, ok := group.Atlas("sprites/hero"); ok {
		t.Fatal("Atlas still present after ReleaseGroup")
	}
	if group.Done() || group.Loading() || group.Progress() != 0 {
		t.Fatalf("after release: Done=%v Loading=%v Progress=%v", group.Done(), group.Loading(), group.Progress())
	}
	if group.Total() != 1 {
		t.Fatalf("after release: Total=%d, want 1 (generated dep specs stripped)", group.Total())
	}

	// Reload works cleanly after release.
	doneCh2 := make(chan error, 1)
	app.Post(func() {
		group.Load(func(err error) { doneCh2 <- err })
	})
	app.WaitUntil(2*time.Second, func() bool { return group.Done() })
	if err := <-doneCh2; err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if built, ok := group.Scene("level1"); !ok || built == nil || built.Object("hero") == nil {
		t.Fatalf("Scene missing after reload: %v, %v", built, ok)
	}
}

func TestGroupAddSceneCancelByReleaseGroupWhileLoading(t *testing.T) {
	files := sceneTestFiles()
	block := make(chan struct{})
	depStarted := make(chan struct{}, 1)
	depCanceled := make(chan struct{}, 1)

	var (
		mgr          *assets.Manager
		group        *assets.Group
		callbackRuns atomic.Int32
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
			if uri == "fx/sparks.particles.yaml" {
				select {
				case depStarted <- struct{}{}:
				default:
				}
				select {
				case <-block:
				case <-ctx.Done():
					select {
					case depCanceled <- struct{}{}:
					default:
					}
					return nil, ctx.Err()
				}
			}
			return fs.ReadFile(files, uri)
		}))
		group = mgr.Group("level1").AddScene("level1", "scenes/level1.scene.yaml", nil)
		return core.View{}
	})

	app.Post(func() {
		group.Load(func(error) {
			callbackRuns.Add(1)
		})
	})

	// Wait until dependency load is blocked in flight.
	app.WaitUntil(2*time.Second, func() bool {
		return len(depStarted) > 0 && group.Loading()
	})

	// Cancel via ReleaseGroup while loading.
	app.Post(func() {
		mgr.ReleaseGroup("level1")
	})
	app.Settle()

	select {
	case <-depCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked dependency worker context was not cancelled by ReleaseGroup")
	}

	close(block)
	app.Advance(100 * time.Millisecond)
	app.Settle()

	if callbackRuns.Load() != 0 {
		t.Fatalf("Load callback ran %d times after ReleaseGroup cancellation, want 0", callbackRuns.Load())
	}
	if group.Loading() || group.Done() || group.Progress() != 0 {
		t.Fatalf("after cancel: Loading=%v Done=%v Progress=%v", group.Loading(), group.Done(), group.Progress())
	}
	if _, ok := group.Scene("level1"); ok {
		t.Fatal("Scene should not exist after cancelled load")
	}
}

func TestGroupAddSceneExplicitAtlasAndGet(t *testing.T) {
	files := sceneTestFiles()
	var (
		mgr   *assets.Manager
		group *assets.Group
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(files))
		group = mgr.Group("level1").
			AddAtlas("sprites/hero", "sprites/hero.json", core.ImageSource{Data: []byte("PNGDATA")}).
			AddScene("level1", "scenes/level1.scene.yaml", nil)
		return core.View{}
	})

	doneCh := make(chan error, 1)
	app.Post(func() {
		group.Load(func(err error) { doneCh <- err })
	})
	app.WaitUntil(2*time.Second, func() bool { return group.Done() || group.Err() != nil })
	if err := <-doneCh; err != nil {
		t.Fatalf("Load: %v", err)
	}
	built, ok := group.Scene("level1")
	if !ok || built == nil {
		t.Fatal("group.Scene(level1) missing")
	}
	gotAny, ok := group.Get("level1")
	if !ok || gotAny != built {
		t.Fatalf("group.Get(level1) = (%v, %v), want built scene", gotAny, ok)
	}
	if hero := built.Object("hero"); hero == nil || hero.Sprite == nil {
		t.Fatalf("hero missing explicit atlas sprite: %+v", hero)
	}
}
