//go:build !release

package hotreload_test

import (
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestWatchScriptsHotReloadsWithStateHandoffAndErrorRecovery(t *testing.T) {
	dir := t.TempDir()
	scriptsDir := filepath.Join(dir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptFile := filepath.Join(scriptsDir, "patrol.tsx")
	v1 := `
export const props = {
  speed: { type: "number", default: 10 },
};

export function onSpawn(ctx) {
  ctx.state.steps = 0;
}

export function onStep(ctx, dt) {
  ctx.state.steps += 1;
  const p = ctx.getPosition();
  ctx.setPosition(p.x + ctx.props.speed * dt, p.y);
}

export function onSaveState(ctx) {
  return { steps: ctx.state.steps };
}

export function onRestoreState(ctx, prev) {
  ctx.state.steps = prev ? prev.steps : 0;
}
`
	v2 := `
export const props = {
  speed: { type: "number", default: 10 },
};

export function onStep(ctx, dt) {
  ctx.state.steps += 100;
  const p = ctx.getPosition();
  ctx.setPosition(p.x + ctx.props.speed * 3 * dt, ctx.state.steps);
}

export function onSaveState(ctx) {
  return { steps: ctx.state.steps };
}

export function onRestoreState(ctx, prev) {
  ctx.state.steps = prev ? prev.steps : 0;
}
`
	if err := os.WriteFile(scriptFile, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}

	sceneDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: guard
        x: 0
        y: 0
        script:
          path: scripts/patrol.tsx
          props:
            speed: 10
`))
	if err != nil {
		t.Fatalf("Parse scene: %v", err)
	}

	clock := newWatchClock()
	var (
		host      *modding.ScriptHost
		world     *entities.World
		guard     entities.Entity
		reloadCnt atomic.Int32
		lastPath  string
		lastErr   error
		engineSig *core.Signal[int]
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		engineSig = core.NewSignal(cx, 0)
		world = entities.NewWorld()
		// The default call limit is wall-clock time, which a heavily loaded machine can spend without running the script.
		limits := modding.DefaultModLimits
		limits.Call = 500 * time.Millisecond
		limits.CallTotal = 2 * time.Second
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			Dir:    dir,
			Limits: &limits,
			OnError: func(scriptPath string, _ entities.Entity, err error) {
				t.Logf("%s: %v", scriptPath, err)
			},
		})
		spawned, err := sceneformat.SpawnEntitiesWith(sceneDoc, world, sceneformat.SpawnOptions{
			Scripts: host,
		})
		if err != nil {
			t.Fatalf("SpawnEntitiesWith: %v", err)
		}
		guard = spawned["guard"]
		w := hotreload.NewWatcher(cx, dir, hotreload.WithClock(clock.now))
		w.WatchScripts(host, func(p string, err error) {
			// Signal write verifies delivery on the engine goroutine.
			engineSig.Set(engineSig.Get() + 1)
			lastPath = p
			lastErr = err
			reloadCnt.Add(1)
		})
		return core.View{}
	})

	// Step 2 ticks under v1: X = 10*1*2 = 20, state.steps = 2.
	app.Post(func() {
		host.Step(1.0)
		host.Step(1.0)
	})
	app.Settle()

	tr, _ := world.Hierarchy2D().Local(guard)
	if !(math.Abs(float64(tr.X-20)) <= 1e-4) {
		t.Fatalf("X after v1 = %v, want 20", tr.X)
	}

	// Write broken syntax: WatchScripts reports *loaderr.Error and keeps v1 running!
	if err := os.WriteFile(scriptFile, []byte("export function onStep( { syntax error"), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.awaitPoll(app)
	clock.advance(hotreload.DefaultDebounce)
	app.WaitUntil(5*time.Second, func() bool { return reloadCnt.Load() == 1 })

	if lastPath != "scripts/patrol.tsx" || lastErr == nil {
		t.Fatalf("broken reload got (%q, %v), want error", lastPath, lastErr)
	}
	if _, ok := loaderr.As(lastErr); !ok {
		t.Fatalf("expected *loaderr.Error, got %T: %v", lastErr, lastErr)
	}

	// Step once more while broken: v1 stays active (X=30, state.steps=3).
	app.Post(func() { host.Step(1.0) })
	app.Settle()
	tr, _ = world.Hierarchy2D().Local(guard)
	if !(math.Abs(float64(tr.X-30)) <= 1e-4) {
		t.Fatalf("v1 did not stay active during broken edit: X = %v, want 30", tr.X)
	}

	// Write fixed v2: hot-reloads with state handoff (steps=3 preserved -> becomes 103, X=30+30=60).
	if err := os.WriteFile(scriptFile, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.awaitPoll(app)
	clock.advance(hotreload.DefaultDebounce)
	app.WaitUntil(5*time.Second, func() bool { return reloadCnt.Load() == 2 })

	if lastErr != nil {
		t.Fatalf("v2 reload failed: %v", lastErr)
	}
	app.Post(func() { host.Step(1.0) })
	app.Settle()

	tr, _ = world.Hierarchy2D().Local(guard)
	if !(math.Abs(float64(tr.X-60)) <= 1e-4) || !(math.Abs(float64(tr.Y-103)) <= 1e-4) {
		t.Fatalf("after v2 reload + step: pos = (%v, %v), want (60, 103)", tr.X, tr.Y)
	}
	if !world.Alive(guard) {
		t.Fatal("guard entity handle was lost across hot reload")
	}

	// Writing a .d.ts file does not trigger a reload.
	if err := os.WriteFile(filepath.Join(scriptsDir, "types.d.ts"), []byte("export type X = number;"), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.awaitPoll(app)
	clock.advance(hotreload.DefaultDebounce)
	app.Settle()
	if reloadCnt.Load() != 2 {
		t.Fatalf(".d.ts file unexpectedly triggered reload (count=%d)", reloadCnt.Load())
	}
}

func TestDevScriptsDirAndWatcher(t *testing.T) {
	if hotreload.DevScriptsDir() != "" {
		t.Fatalf("DevScriptsDir without env = %q, want empty", hotreload.DevScriptsDir())
	}
	dir := t.TempDir()
	t.Setenv(hotreload.ScriptsDirEnv, dir)
	if got := hotreload.DevScriptsDir(); got != filepath.Clean(dir) {
		t.Fatalf("DevScriptsDir = %q, want %q", got, filepath.Clean(dir))
	}
	var w *hotreload.Watcher
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w = hotreload.NewDevScriptWatcher(cx)
		return core.View{}
	})
	if w == nil || w.Dir() != filepath.Clean(dir) {
		t.Fatalf("NewDevScriptWatcher = %v, want dir %q", w, dir)
	}
}

type recordingReloader struct {
	calls atomic.Int32
	last  atomic.Value
}

func (r *recordingReloader) ReloadScript(relPath string, _ []byte) (bool, error) {
	r.last.Store(relPath)
	r.calls.Add(1)
	return true, nil
}

func TestWatchScriptsRefusesExternalSymlinkAndSkipsIgnoredDirs(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.ts")
	if err := os.WriteFile(outsideFile, []byte("export const v = 1;"), 0o644); err != nil {
		t.Fatal(err)
	}

	scriptsDir := filepath.Join(dir, "scripts")
	nodeModulesDir := filepath.Join(dir, "node_modules", "pkg")
	hiddenDir := filepath.Join(dir, ".hidden")
	testdataDir := filepath.Join(dir, "testdata")
	for _, d := range []string{scriptsDir, nodeModulesDir, hiddenDir, testdataDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outsideFile, filepath.Join(scriptsDir, "escape.ts")); err != nil {
		t.Skipf("symlinks unsupported on this platform: %v", err)
	}
	validFile := filepath.Join(scriptsDir, "ok.ts")
	if err := os.WriteFile(validFile, []byte("export const v = 1;"), 0o644); err != nil {
		t.Fatal(err)
	}

	clock := newWatchClock()
	reloader := &recordingReloader{}
	var patternHits atomic.Int32
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w := hotreload.NewWatcher(cx, dir, hotreload.WithClock(clock.now))
		w.WatchScripts(reloader, nil)
		w.WatchPattern(".ts", func(relPath string, _ []byte) {
			if relPath == "scripts/escape.ts" {
				patternHits.Add(1)
			}
		})
		return core.View{}
	})

	// Mutate the outside symlink target AND write files inside node_modules, .hidden, and testdata.
	if err := os.WriteFile(outsideFile, []byte("export const v = 2;"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nodeModulesDir, "dep.ts"), []byte("export const a = 1;"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hiddenDir, "secret.ts"), []byte("export const b = 1;"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(testdataDir, "fixture.ts"), []byte("export const c = 1;"), 0o644); err != nil {
		t.Fatal(err)
	}

	clock.awaitPoll(app)
	clock.advance(hotreload.DefaultDebounce)
	clock.awaitPoll(app)
	app.Settle()

	if reloader.calls.Load() != 0 {
		t.Fatalf("WatchScripts unexpectedly fired %d times (last=%v) for ignored/symlinked files", reloader.calls.Load(), reloader.last.Load())
	}
	if patternHits.Load() != 0 {
		t.Fatalf("WatchPattern unexpectedly delivered external symlink %d times", patternHits.Load())
	}

	// Sanity check: editing the legitimate script still fires WatchScripts.
	if err := os.WriteFile(validFile, []byte("export const v = 2;"), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.awaitPoll(app)
	clock.advance(hotreload.DefaultDebounce)
	app.WaitUntil(5*time.Second, func() bool { return reloader.calls.Load() == 1 })
	if got, _ := reloader.last.Load().(string); got != "scripts/ok.ts" {
		t.Fatalf("reloaded = %q, want scripts/ok.ts", got)
	}
}
