//go:build release

package hotreload_test

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestReleaseWatcherIsANoOp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hero.json")
	if err := os.WriteFile(path, []byte(`{"frames":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var (
		watcher *hotreload.Watcher
		calls   atomic.Int32
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		watcher = hotreload.NewWatcher(cx, dir,
			hotreload.WithPollInterval(10*time.Millisecond),
			hotreload.WithDebounce(10*time.Millisecond),
		)
		watcher.Watch("hero.json", func([]byte) { calls.Add(1) })
		watcher.WatchAtlas("hero.json", core.ImageSource{URI: "asset:hero.png"}, func(*sprite.Atlas, error) { calls.Add(1) })
		watcher.WatchPattern(".json", func(string, []byte) { calls.Add(1) })
		watcher.WatchResources(resource.NewLibrary(os.DirFS(dir)), func(string, error) { calls.Add(1) })
		watcher.WatchShader("quad.wgsl", func(*gpu.ShaderModule, error) { calls.Add(1) })
		sr := hotreload.NewShaderReloader(cx, nil, hotreload.WithShaderDir(dir))
		mr := hotreload.NewMaterialReloader(cx, sr, hotreload.WithMaterialDir(dir))
		watcher.WatchShaders(sr)
		watcher.WatchMaterials(mr)
		watcher.WatchScripts(nil, func(string, error) { calls.Add(1) })
		return core.View{}
	})

	if err := os.WriteFile(path, []byte(`{"frames":{"a":{"frame":{"x":0,"y":0,"w":8,"h":8}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	app.Settle()

	if calls.Load() != 0 {
		t.Fatalf("release watcher fired %d callbacks, want 0", calls.Load())
	}
	var gen int
	app.Post(func() { gen = watcher.Generation() })
	app.Settle()
	if gen != 0 {
		t.Fatalf("release watcher generation = %d, want 0", gen)
	}
	watcher.Stop()
}

func TestReleaseIgnoresGameDev(t *testing.T) {
	t.Setenv(hotreload.AssetsDirEnv, t.TempDir())
	if dir := hotreload.DevAssetsDir(); dir != "" {
		t.Fatalf("DevAssetsDir = %q in a release build, want empty", dir)
	}
	var w *hotreload.Watcher
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w = hotreload.NewDevWatcher(cx)
		w.WatchAssets(nil, func(string, []string, error) { t.Error("release watcher reloaded") })
		w.WatchAtlasFiles("a.json", "a.png", core.ImageSource{}, func(*sprite.Atlas, error) { t.Error("release watcher reloaded") })
		return core.View{}
	})
	if w != nil {
		t.Fatalf("NewDevWatcher = %v in a release build, want nil", w)
	}

	t.Setenv(hotreload.ScriptsDirEnv, t.TempDir())
	if dir := hotreload.DevScriptsDir(); dir != "" {
		t.Fatalf("DevScriptsDir = %q in a release build, want empty", dir)
	}
	var sw *hotreload.Watcher
	var world *entities.World
	var host *modding.ScriptHost
	var e entities.Entity
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		sw = hotreload.NewDevScriptWatcher(cx)
		sw.WatchScripts(nil, func(string, error) { t.Error("release script watcher reloaded") })
		world = entities.NewWorld()
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS: fstest.MapFS{
				"scripts/move.ts": &fstest.MapFile{Data: []byte(`
export function onStep(ctx, dt) {
  const p = ctx.getPosition();
  ctx.setPosition(p.x + 10 * dt, p.y);
}
`)},
			},
		})
		e = world.Spawn()
		if err := host.BindEntityScript(world, e, "hero", "world", "scripts/move.ts", true, nil); err != nil {
			t.Fatalf("bundled gameplay script failed in release build: %v", err)
		}
		return core.View{}
	})
	if sw != nil {
		t.Fatalf("NewDevScriptWatcher = %v in a release build, want nil", sw)
	}
	app.Post(func() { host.Step(1.0) })
	app.Settle()
	tr, _ := world.Hierarchy2D().Local(e)
	if tr.X != 10 {
		t.Fatalf("bundled gameplay script in release build moved to X=%v, want 10", tr.X)
	}
}
