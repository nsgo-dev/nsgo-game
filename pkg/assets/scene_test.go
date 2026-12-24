package assets_test

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/audio"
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
		if !(progresses[i] >= progresses[i-1]) {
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

func TestReloadSceneSubSceneAndTransitiveDeps(t *testing.T) {
	baseSceneV1 := `version: 2
name: Base
layers:
  - name: backdrop
    objects:
      - id: banner
        x: 10
        "y": 10
        sprite: {atlas: sprites/hero, frame: idle}
`
	baseSceneV2 := `version: 2
name: Base
layers:
  - name: backdrop
    objects:
      - id: banner
        x: 77
        "y": 10
        sprite: {atlas: sprites/hero, frame: idle}
`
	enemyV2 := `version: 2
layers:
  - name: actors
    objects:
      - id: body
        x: 55
        sprite: {atlas: sprites/hero, frame: idle}
`
	bossV1 := `version: 2
layers:
  - name: actors
    objects:
      - id: crown
        x: 12
        sprite: {atlas: sprites/hero, frame: idle}
`
	bossV2 := `version: 2
layers:
  - name: actors
    objects:
      - id: crown
        x: 99
        sprite: {atlas: sprites/hero, frame: idle}
`
	levelWithExtendsAndSound := `version: 2
name: Level 1
inherits: scenes/base.scene.yaml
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
        sound: {sound: sounds/hit.wav}
      - id: enemy_1
        scene: prefabs/enemy.scene.yaml
`
	files := sceneTestFiles()
	files["scenes/base.scene.yaml"] = &fstest.MapFile{Data: []byte(baseSceneV1)}
	files["scenes/level1.scene.yaml"] = &fstest.MapFile{Data: []byte(levelWithExtendsAndSound)}
	files["sounds/hit.wav"] = &fstest.MapFile{Data: []byte("hit-v1")}
	files["prefabs/boss.scene.yaml"] = &fstest.MapFile{Data: []byte(bossV1)}

	var (
		mgr   *assets.Manager
		group *assets.Group
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(files))
		group = mgr.Group("level1").AddScene("level1", "scenes/level1.scene.yaml", nil)
		group.Load(func(err error) {
			if err != nil {
				t.Errorf("Load: %v", err)
			}
		})
		return core.View{}
	},
		nsgotest.Environment(playsAudio),
		func(a *nsgotest.App) {
			a.AudioDurations = map[string]time.Duration{
				"hit-v1": 100 * time.Millisecond,
				"hit-v2": 300 * time.Millisecond,
			}
		},
	)
	app.WaitUntil(2*time.Second, func() bool { return group.Done() })

	getScene := func() (*sceneformat.BuiltScene, int) {
		var (
			sc  *sceneformat.BuiltScene
			rev int
		)
		app.Post(func() {
			sc, _ = group.Scene("level1")
			rev = mgr.Revision()
		})
		app.Settle()
		return sc, rev
	}

	sc, rev := getScene()
	if sc == nil || sc.Object("hero").Doc.X != 32 || sc.Object("banner").Doc.X != 10 || rev != 0 {
		t.Fatalf("initial built scene unexpected: hero=%+v banner=%+v rev=%d", sc.Object("hero"), sc.Object("banner"), rev)
	}

	// 1. Direct scene YAML edit via Manager.Reload updates BuiltScene and increments Revision.
	levelMoved := strings.Replace(levelWithExtendsAndSound, "x: 32", "x: 96", 1)
	files["scenes/level1.scene.yaml"] = &fstest.MapFile{Data: []byte(levelMoved)}
	var (
		names []string
		err   error
	)
	app.Post(func() { names, err = mgr.Reload("asset:scenes/level1.scene.yaml", []byte(levelMoved)) })
	app.Settle()
	if err != nil || !slices.Equal(names, []string{"level1"}) {
		t.Fatalf("Reload(scene) = (%v, %v), want [level1], nil", names, err)
	}
	sc, rev = getScene()
	if sc.Object("hero").Doc.X != 96 || rev != 1 {
		t.Fatalf("after scene reload: hero.X=%v rev=%d, want 96, 1", sc.Object("hero").Doc.X, rev)
	}

	// 2. Broken scene YAML fails cleanly, preserving previous working BuiltScene and Revision.
	app.Post(func() {
		names, err = mgr.Reload("asset:scenes/level1.scene.yaml", []byte("version: 2\nlayers: [unterminated"))
	})
	app.Settle()
	if err == nil || len(names) != 0 {
		t.Fatalf("broken scene Reload = (%v, %v), want error", names, err)
	}
	sc, rev = getScene()
	if sc.Object("hero").Doc.X != 96 || rev != 1 {
		t.Fatalf("broken scene mutated live state: hero.X=%v rev=%d", sc.Object("hero").Doc.X, rev)
	}

	// 3. Inherited base scene edit triggers live rebuild of child scene.
	files["scenes/base.scene.yaml"] = &fstest.MapFile{Data: []byte(baseSceneV2)}
	app.Post(func() { names, err = mgr.Reload("asset:scenes/base.scene.yaml", []byte(baseSceneV2)) })
	app.Settle()
	if err != nil || !slices.Equal(names, []string{"level1"}) {
		t.Fatalf("Reload(base scene) = (%v, %v), want [level1], nil", names, err)
	}
	sc, rev = getScene()
	if sc.Object("banner").Doc.X != 77 || rev != 2 {
		t.Fatalf("after inherited base reload: banner.X=%v rev=%d, want 77, 2", sc.Object("banner").Doc.X, rev)
	}

	// 4. Instanced sub-scene edit triggers live rebuild of parent scene; broken sub-scene keeps previous scene.
	files["prefabs/enemy.scene.yaml"] = &fstest.MapFile{Data: []byte(enemyV2)}
	app.Post(func() { names, err = mgr.Reload("asset:prefabs/enemy.scene.yaml", []byte(enemyV2)) })
	app.Settle()
	if err != nil || !slices.Equal(names, []string{"level1"}) {
		t.Fatalf("Reload(prefab) = (%v, %v), want [level1], nil", names, err)
	}
	sc, rev = getScene()
	if sc.Object("enemy_1/body").Doc.X != 55 || rev != 3 {
		t.Fatalf("after prefab reload: enemy_1/body.X=%v rev=%d, want 55, 3", sc.Object("enemy_1/body").Doc.X, rev)
	}
	app.Post(func() { names, err = mgr.Reload("asset:prefabs/enemy.scene.yaml", []byte("not: [valid")) })
	app.Settle()
	if err == nil || len(names) != 0 {
		t.Fatalf("broken prefab Reload = (%v, %v), want error", names, err)
	}
	sc, rev = getScene()
	if sc.Object("enemy_1/body").Doc.X != 55 || rev != 3 {
		t.Fatalf("broken prefab mutated scene: X=%v rev=%d", sc.Object("enemy_1/body").Doc.X, rev)
	}

	// 5. Transitive tileset and material dependency edits rebuild BuiltScene live.
	tilesetV2 := strings.Replace(sceneTestTilesetYAML, "tileCount: 4", "tileCount: 8", 1)
	files["tiles/ground.tileset.yaml"] = &fstest.MapFile{Data: []byte(tilesetV2)}
	app.Post(func() { names, err = mgr.Reload("asset:tiles/ground.tileset.yaml", []byte(tilesetV2)) })
	app.Settle()
	if err != nil || !slices.Equal(names, []string{"level1"}) {
		t.Fatalf("Reload(tileset) = (%v, %v), want [level1], nil", names, err)
	}
	if _, rev = getScene(); rev != 4 {
		t.Fatalf("rev after tileset reload = %d, want 4", rev)
	}

	matV2 := strings.Replace(sceneTestMaterialYAML, "opacity: 0.75", "opacity: 0.25", 1)
	files["materials/glow.material.yaml"] = &fstest.MapFile{Data: []byte(matV2)}
	app.Post(func() { names, err = mgr.Reload("asset:materials/glow.material.yaml", []byte(matV2)) })
	app.Settle()
	if err != nil || !slices.Equal(names, []string{"level1"}) {
		t.Fatalf("Reload(material) = (%v, %v), want [level1], nil", names, err)
	}
	sc, rev = getScene()
	if sc.Object("hero").Material == nil || sc.Object("hero").Material.Opacity == nil || *sc.Object("hero").Material.Opacity != 0.25 || rev != 5 {
		t.Fatalf("after material reload: mat=%+v rev=%d, want opacity 0.25, rev 5", sc.Object("hero").Material, rev)
	}

	// 6. Scene sound dependency edit decodes asynchronously, updates generated dep rawBytes, and preserves previous sound on decode error.
	var oldHit *audio.Sound
	app.Post(func() { oldHit, _ = group.Sound("sounds/hit.wav") })
	app.Settle()
	if oldHit == nil || oldHit.Duration() != 100*time.Millisecond {
		t.Fatalf("initial scene sound dep = %v", oldHit)
	}
	files["sounds/hit.wav"] = &fstest.MapFile{Data: []byte("hit-v2")}
	app.Post(func() { names, err = mgr.Reload("asset:sounds/hit.wav", []byte("hit-v2")) })
	app.Settle()
	if err != nil || !slices.Equal(names, []string{"level1"}) {
		t.Fatalf("Reload(scene sound dep) = (%v, %v)", names, err)
	}
	var (
		newHit   *audio.Sound
		depBytes int64
	)
	app.Post(func() {
		newHit, _ = group.Sound("sounds/hit.wav")
		rev = mgr.Revision()
		for _, as := range group.Stats().Assets {
			if as.Name == "scene_dep:sound:sounds/hit.wav" {
				depBytes = as.Bytes
			}
		}
	})
	app.Settle()
	if newHit == nil || newHit == oldHit || newHit.Duration() != 300*time.Millisecond || rev != 6 {
		t.Fatalf("after sound dep reload: sound=%v dur=%v rev=%d, want new 300ms rev=6", newHit, newHit.Duration(), rev)
	}
	if depBytes != int64(len("hit-v2")) {
		t.Fatalf("scene_dep:sound rawBytes = %d, want %d", depBytes, len("hit-v2"))
	}
	// Corrupt sound dep preserves working sound and does not bump Revision.
	app.Post(func() { _, err = mgr.Reload("asset:sounds/hit.wav", []byte("undecodable")) })
	app.Settle()
	var afterBadHit *audio.Sound
	app.Post(func() {
		afterBadHit, _ = group.Sound("sounds/hit.wav")
		rev = mgr.Revision()
	})
	app.Settle()
	if afterBadHit != newHit || rev != 6 {
		t.Fatalf("corrupt sound dep changed sound or rev=%d", rev)
	}

	// 7. Adding a brand-new sub-scene via scene edit registers it for subsequent live invalidation.
	levelWithBoss := levelMoved + "      - id: boss_1\n        scene: prefabs/boss.scene.yaml\n"
	files["scenes/level1.scene.yaml"] = &fstest.MapFile{Data: []byte(levelWithBoss)}
	app.Post(func() { _, err = mgr.ReloadAsset(context.Background(), "", "level1") })
	app.Settle()
	if err != nil {
		t.Fatalf("ReloadAsset(level1): %v", err)
	}
	sc, rev = getScene()
	if sc.Object("boss_1/crown") == nil || sc.Object("boss_1/crown").Doc.X != 12 || rev <= 6 {
		t.Fatalf("after adding boss prefab: crown=%+v rev=%d", sc.Object("boss_1/crown"), rev)
	}
	revBeforeBoss := rev
	files["prefabs/boss.scene.yaml"] = &fstest.MapFile{Data: []byte(bossV2)}
	var reloaded []assets.ReloadedAsset
	app.Post(func() { reloaded, err = mgr.ReloadAsset(context.Background(), "", "prefabs/boss.scene.yaml") })
	app.Settle()
	if err != nil || len(reloaded) != 1 || reloaded[0].Name != "level1" || reloaded[0].Kind != "scene" {
		t.Fatalf("ReloadAsset(prefabs/boss.scene.yaml) = (%+v, %v)", reloaded, err)
	}
	sc, rev = getScene()
	if sc.Object("boss_1/crown").Doc.X != 99 || rev != revBeforeBoss+1 {
		t.Fatalf("after ReloadAsset(boss prefab): crown.X=%v rev=%d, want 99, %d", sc.Object("boss_1/crown").Doc.X, rev, revBeforeBoss+1)
	}

	// 8. ReloadGroup rebuilds the scene and its dependencies cleanly.
	matV3 := strings.Replace(sceneTestMaterialYAML, "opacity: 0.75", "opacity: 0.5", 1)
	files["materials/glow.material.yaml"] = &fstest.MapFile{Data: []byte(matV3)}
	app.Post(func() { reloaded, err = mgr.ReloadGroup(context.Background(), "level1") })
	app.Settle()
	if err != nil || len(reloaded) != 1 || reloaded[0].Name != "level1" || reloaded[0].Kind != "scene" {
		t.Fatalf("ReloadGroup(level1) = (%+v, %v)", reloaded, err)
	}
	sc, _ = getScene()
	if sc.Object("hero").Material == nil || sc.Object("hero").Material.Opacity == nil || *sc.Object("hero").Material.Opacity != 0.5 {
		t.Fatalf("after ReloadGroup: mat=%+v, want opacity 0.5", sc.Object("hero").Material)
	}
}

// TestReloadSceneBuildFailureRollsBackInPlaceAtlasSwap verifies that when a
// scene-owned atlas JSON parses validly (removing a frame the scene still uses)
// and sceneformat.Build fails, the in-place *sprite.Atlas pointer is rolled back
// to its previous frames and Revision does not increment.
func TestReloadSceneBuildFailureRollsBackInPlaceAtlasSwap(t *testing.T) {
	files := sceneTestFiles()
	var (
		mgr   *assets.Manager
		group *assets.Group
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(files))
		group = mgr.Group("level1").AddScene("level1", "scenes/level1.scene.yaml", nil)
		group.Load(func(err error) {
			if err != nil {
				t.Errorf("Load: %v", err)
			}
		})
		return core.View{}
	})
	app.WaitUntil(2*time.Second, func() bool { return group.Done() })

	var (
		beforeAtlas, afterAtlas *sceneformat.BuiltScene
		heldAtlas               any
		rev                     int
		names                   []string
		err                     error
	)
	app.Post(func() {
		beforeAtlas, _ = group.Scene("level1")
		heldAtlas, _ = group.Atlas("sprites/hero")
	})
	app.Settle()

	// Valid atlas JSON that removes frame "idle", so sprite.LoadAtlas succeeds but sceneformat.Build fails.
	atlasWithoutIdle := `{
		"frames": {
			"other": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}
		},
		"meta": {"image": "hero.png", "scale": "1"}
	}`
	app.Post(func() {
		names, err = mgr.Reload("asset:sprites/hero.json", []byte(atlasWithoutIdle))
		afterAtlas, _ = group.Scene("level1")
		rev = mgr.Revision()
	})
	app.Settle()
	if err == nil || len(names) != 0 || rev != 0 {
		t.Fatalf("Reload with missing frame = (%v, %v) rev=%d, want Build error and rev=0", names, err, rev)
	}
	if afterAtlas != beforeAtlas {
		t.Fatal("failed Build replaced BuiltScene")
	}
	atlas, ok := group.Atlas("sprites/hero")
	if !ok || atlas != heldAtlas {
		t.Fatalf("atlas pointer changed on failed Build")
	}
	if _, hasIdle := atlas.Frames["idle"]; !hasIdle {
		t.Fatalf("in-place atlas was not rolled back after Build failure: frames=%+v", atlas.Frames)
	}
}

// TestReloadSceneNewlyReferencedExplicitAssetAndScopedGroups verifies:
//  1. Editing a scene to reference an already-loaded explicit atlas on g or another group
//     binds the explicit atlas without attempting to read a nonexistent path or clobbering it.
//  2. Reloading an explicit asset in group A does not spuriously rebuild a scene in group B
//     whose own pack-backed explicit asset shares the same name.
func TestReloadSceneNewlyReferencedExplicitAssetAndScopedGroups(t *testing.T) {
	extraAtlasJSON := `{
		"frames": {
			"gem": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}
		},
		"meta": {"scale": "1"}
	}`
	sharedAtlasJSON := `{
		"frames": {
			"star": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}
		},
		"meta": {"scale": "1"}
	}`
	heroV2JSON := `{
		"frames": {
			"idle": {"frame": {"x": 0, "y": 0, "w": 24, "h": 24}, "sourceSize": {"w": 24, "h": 24}}
		},
		"meta": {"scale": "1"}
	}`
	minimalSceneV1 := `version: 2
layers:
  - name: actors
    objects:
      - id: hero
        sprite: {atlas: sprites/hero, frame: idle}
`
	minimalSceneV2 := `version: 2
layers:
  - name: actors
    objects:
      - id: hero
        sprite: {atlas: sprites/hero, frame: idle}
      - id: pickup
        sprite: {atlas: sprites/extra, frame: gem}
      - id: badge
        sprite: {atlas: sprites/shared, frame: star}
`
	baseFS := fstest.MapFS{
		"scenes/level.scene.yaml": {Data: []byte(minimalSceneV1)},
		"sprites/hero.json":       {Data: []byte(sceneTestAtlasJSON)},
		"sprites/hero.png":        {Data: []byte("PNGDATA")},
		"custom/extra_only.json":  {Data: []byte(extraAtlasJSON)},
		"custom/shared_only.json": {Data: []byte(sharedAtlasJSON)},
	}
	packFS := fstest.MapFS{
		"scenes/dlc.scene.yaml": {Data: []byte(minimalSceneV1)},
		"sprites/hero.json":     {Data: []byte(sceneTestAtlasJSON)},
	}

	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(baseFS))
		mgr.Group("shared").
			AddAtlas("sprites/shared", "asset:custom/shared_only.json", core.ImageSource{Data: []byte("S")})
		mgr.Group("base").
			AddAtlas("sprites/hero", "asset:sprites/hero.json", core.ImageSource{Data: []byte("H")}).
			AddAtlas("sprites/extra", "asset:custom/extra_only.json", core.ImageSource{Data: []byte("E")}).
			AddScene("level", "scenes/level.scene.yaml", nil)
		mgr.Group("dlc").SetFS(packFS).
			AddAtlas("sprites/hero", "asset:sprites/hero.json", core.ImageSource{Data: []byte("PACK-H")}).
			AddScene("dlc_level", "scenes/dlc.scene.yaml", nil)
		for _, g := range []string{"shared", "base", "dlc"} {
			mgr.LoadGroup(g, func(err error) {
				if err != nil {
					t.Errorf("LoadGroup(%s): %v", g, err)
				}
			})
		}
		return core.View{}
	})
	app.WaitUntil(2*time.Second, func() bool {
		return mgr.Group("shared").Done() && mgr.Group("base").Done() && mgr.Group("dlc").Done()
	})

	// 1. Edit base's scene to newly reference both same-group explicit "sprites/extra"
	//    and cross-group explicit "sprites/shared" (neither exists at sprites/*.json in baseFS).
	extraAtlas, _ := mgr.Group("base").Atlas("sprites/extra")
	sharedAtlas, _ := mgr.Group("shared").Atlas("sprites/shared")
	baseFS["scenes/level.scene.yaml"] = &fstest.MapFile{Data: []byte(minimalSceneV2)}
	var (
		names []string
		err   error
	)
	app.Post(func() { names, err = mgr.Reload("asset:scenes/level.scene.yaml", []byte(minimalSceneV2)) })
	app.Settle()
	if err != nil || !slices.Equal(names, []string{"level"}) {
		t.Fatalf("Reload scene with newly referenced explicit atlases = (%v, %v), want [level], nil", names, err)
	}
	sc, _ := mgr.Group("base").Scene("level")
	if sc.Object("pickup") == nil || sc.Object("pickup").Atlas != extraAtlas {
		t.Fatalf("pickup did not bind existing explicit atlas on same group: %+v", sc.Object("pickup"))
	}
	if sc.Object("badge") == nil || sc.Object("badge").Atlas != sharedAtlas {
		t.Fatalf("badge did not bind existing explicit atlas on shared group: %+v", sc.Object("badge"))
	}

	// 2. Reload base's sprites/hero.json: base's explicit atlas and base's scene rebuild,
	//    while dlc's scene (which owns its own pack-backed sprites/hero) must NOT rebuild.
	dlcSceneBefore, _ := mgr.Group("dlc").Scene("dlc_level")
	baseSceneBefore, _ := mgr.Group("base").Scene("level")
	app.Post(func() { names, err = mgr.Reload("asset:sprites/hero.json", []byte(heroV2JSON)) })
	app.Settle()
	if err != nil {
		t.Fatalf("Reload(base hero.json): %v", err)
	}
	if !slices.Equal(names, []string{"sprites/hero", "level"}) {
		t.Fatalf("Reload(base hero.json) names = %v, want [sprites/hero level] (not dlc_level)", names)
	}
	dlcSceneAfter, _ := mgr.Group("dlc").Scene("dlc_level")
	baseSceneAfter, _ := mgr.Group("base").Scene("level")
	if dlcSceneAfter != dlcSceneBefore {
		t.Fatal("dlc_level was spuriously rebuilt when base's sprites/hero changed")
	}
	if baseSceneAfter == baseSceneBefore {
		t.Fatal("base level scene did not rebuild when base's sprites/hero changed")
	}
}

// TestReloadRebuildsSceneBoundToAnotherScenesAtlas checks that a scene drawing an atlas another group's scene loaded (bindExistingSceneDep) rebuilds when that atlas's file changes, even when its group comes first in registration order and so would apply before the scene whose reload replaces the atlas.
func TestReloadRebuildsSceneBoundToAnotherScenesAtlas(t *testing.T) {
	sceneYAML := `version: 2
layers:
  - name: actors
    objects:
      - id: hero
        sprite: {atlas: sprites/hero, frame: idle}
`
	heroV2JSON := `{
		"frames": {
			"idle": {"frame": {"x": 0, "y": 0, "w": 24, "h": 24}, "sourceSize": {"w": 24, "h": 24}}
		},
		"meta": {"image": "hero.png", "scale": "1"}
	}`
	files := fstest.MapFS{
		"scenes/owner.scene.yaml":  {Data: []byte(sceneYAML)},
		"scenes/viewer.scene.yaml": {Data: []byte(sceneYAML)},
		"sprites/hero.json":        {Data: []byte(sceneTestAtlasJSON)},
		"sprites/hero.png":         {Data: []byte("PNGDATA")},
	}
	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(files))
		mgr.Group("viewer").AddScene("viewer_level", "scenes/viewer.scene.yaml", nil)
		mgr.Group("owner").AddScene("owner_level", "scenes/owner.scene.yaml", nil)
		mgr.LoadGroup("owner", func(err error) {
			if err != nil {
				t.Errorf("LoadGroup(owner): %v", err)
			}
		})
		return core.View{}
	})
	app.WaitUntil(2*time.Second, func() bool { return mgr.Group("owner").Done() })
	app.Post(func() {
		mgr.LoadGroup("viewer", func(err error) {
			if err != nil {
				t.Errorf("LoadGroup(viewer): %v", err)
			}
		})
	})
	app.WaitUntil(2*time.Second, func() bool { return mgr.Group("viewer").Done() })

	ownerAtlas, ok := mgr.Group("owner").Atlas("sprites/hero")
	if !ok {
		t.Fatal("owner scene did not load sprites/hero")
	}
	if _, own := mgr.Group("viewer").Atlas("sprites/hero"); own {
		t.Fatal("viewer loaded its own sprites/hero instead of binding the owner's")
	}
	scenes := func() (*sceneformat.BuiltScene, *sceneformat.BuiltScene) {
		v, _ := mgr.Group("viewer").Scene("viewer_level")
		o, _ := mgr.Group("owner").Scene("owner_level")
		return v, o
	}
	viewerBefore, ownerBefore := scenes()

	files["sprites/hero.json"] = &fstest.MapFile{Data: []byte(heroV2JSON)}
	var (
		names []string
		err   error
	)
	app.Post(func() { names, err = mgr.Reload("asset:sprites/hero.json", []byte(heroV2JSON)) })
	app.Settle()
	if err != nil || !slices.Equal(names, []string{"viewer_level", "owner_level"}) {
		t.Fatalf("Reload(hero.json) = (%v, %v), want [viewer_level owner_level], nil", names, err)
	}
	viewerAfter, ownerAfter := scenes()
	if ownerAfter == ownerBefore {
		t.Fatal("owner scene did not rebuild")
	}
	if viewerAfter == viewerBefore {
		t.Fatal("viewer scene bound to the owner's atlas did not rebuild")
	}
	if obj := viewerAfter.Object("hero"); obj == nil || obj.Atlas != ownerAtlas {
		t.Fatalf("viewer hero does not draw the owner's atlas: %+v", obj)
	}
	if f := ownerAtlas.Frames["idle"]; f.W != 24 {
		t.Fatalf("owner atlas not updated in place: idle = %+v", f)
	}

	// ReloadAsset matches the same scenes by the atlas file.
	viewerBefore, ownerBefore = viewerAfter, ownerAfter
	var res []assets.ReloadedAsset
	app.Post(func() { res, err = mgr.ReloadAsset(context.Background(), "", "sprites/hero.json") })
	app.Settle()
	if err != nil || len(res) != 2 || res[0].Name != "viewer_level" || res[1].Name != "owner_level" {
		t.Fatalf("ReloadAsset(hero.json) = (%+v, %v), want viewer_level and owner_level", res, err)
	}
	if viewerAfter, ownerAfter = scenes(); viewerAfter == viewerBefore || ownerAfter == ownerBefore {
		t.Fatalf("ReloadAsset rebuilt viewer=%v owner=%v, want both", viewerAfter != viewerBefore, ownerAfter != ownerBefore)
	}
}

const sceneTestStreamedYAML = `version: 2
name: World
virtualWidth: 32
virtualHeight: 32
camera:
  x: 16
  "y": 16
layers:
  - name: terrain
    tilemap:
      tileWidth: 16
      tileHeight: 16
      tilesetFile: tiles/ground.tileset.yaml
      chunks:
        dir: maps/world.chunks
        size: 2
      tileLayers:
        - name: floor
`

func TestGroupAddSceneStreamsChunkFiles(t *testing.T) {
	files := sceneTestFiles()
	files["scenes/world.scene.yaml"] = &fstest.MapFile{Data: []byte(sceneTestStreamedYAML)}
	files["maps/world.chunks/floor/chunk_0_0.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nx: 0\n\"y\": 0\nsize: 2\nruns: [\"2*4\"]\n")}
	files["maps/world.chunks/floor/chunk_5_0.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nx: 5\n\"y\": 0\nsize: 2\nruns: [\"3*4\"]\n")}

	load := func(t *testing.T, opt assets.Option) (*assets.Group, *nsgotest.App, error) {
		var group *assets.Group
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			group = assets.NewManager(cx, opt).Group("world").AddScene("world", "scenes/world.scene.yaml", nil)
			return core.View{}
		})
		done := make(chan error, 1)
		app.Post(func() { group.Load(func(err error) { done <- err }) })
		app.WaitUntil(2*time.Second, func() bool { return len(done) > 0 })
		return group, app, <-done
	}

	group, app, err := load(t, assets.WithFS(files))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	built, ok := group.Scene("world")
	if !ok {
		t.Fatal("scene missing after Load")
	}
	m := built.Layer("terrain").Map
	if got := m.TileAt(0, 1, 1); got != 2 {
		t.Fatalf("cell (1, 1) = %d, want 2 from the chunk file read at Build", got)
	}
	app.Post(func() {
		built.Camera.X = 16 + 32*5
		built.Update(0)
	})
	app.WaitUntil(2*time.Second, func() bool { return m.TileAt(0, 10, 0) == 3 })
	if err := built.LastChunkError(); err != nil {
		t.Fatalf("LastChunkError = %v", err)
	}

	// Without a file system, the app's resources cannot be read on the engine goroutine, so the scene fails to load with a reason.
	read := assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) { return fs.ReadFile(files, uri) })
	if _, _, err := load(t, read); err == nil || !strings.Contains(err.Error(), "needs a file system") {
		t.Fatalf("Load without a file system: %v", err)
	}
}
