//go:build !release

package hotreload_test

import (
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

const atlasV1 = `{
	"frames": {
		"idle": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}
	},
	"meta": {"scale": "1"}
}`

const atlasV2 = `{
	"frames": {
		"idle": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}},
		"run":  {"frame": {"x": 16, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}
	},
	"meta": {"scale": "1"}
}`

func TestWatchAtlasReloadsOnEngineGoroutineAndRedrawsCanvas(t *testing.T) {
	dir := t.TempDir()
	atlasPath := filepath.Join(dir, "hero.json")
	if err := os.WriteFile(atlasPath, []byte(atlasV1), 0o644); err != nil {
		t.Fatal(err)
	}

	heroImg := core.ImageSource{URI: "asset:hero.png"}
	clock := newWatchClock()
	var (
		watcher     *hotreload.Watcher
		reloaded    atomic.Bool
		lastAtlas   *sprite.Atlas
		lastErr     error
		canvasDraws atomic.Int32
		stateSig    *core.Signal[int]
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		stateSig = core.NewSignal(cx, 0)
		watcher = hotreload.NewWatcher(cx, dir, hotreload.WithClock(clock.now))
		watcher.WatchAtlas("hero.json", heroImg, func(a *sprite.Atlas, err error) {
			// Mutating a signal here verifies the callback runs on the engine goroutine.
			stateSig.Set(stateSig.Get() + 1)
			lastAtlas = a
			lastErr = err
			reloaded.Store(true)
		})
		return core.Canvas{
			Style: core.Style{Width: core.Pt(64), Height: core.Pt(64)},
			Draw: func(d *core.Drawing, _ core.Size) {
				_ = watcher.Generation()
				canvasDraws.Add(1)
			},
		}
	})

	initialDraws := canvasDraws.Load()
	if initialDraws == 0 {
		t.Fatalf("expected initial canvas draw")
	}

	// The save truncates before it writes; the clock stands still until the watcher has seen the whole file, so the empty file in between can never settle and be delivered.
	if err := os.WriteFile(atlasPath, []byte(atlasV2), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.awaitPoll(app)
	clock.advance(hotreload.DefaultDebounce)

	app.WaitUntil(5*time.Second, func() bool {
		return reloaded.Load() && canvasDraws.Load() > initialDraws
	})
	if lastErr != nil {
		t.Fatalf("unexpected atlas reload error: %v", lastErr)
	}
	if lastAtlas == nil {
		t.Fatalf("reloaded atlas is nil")
	}
	if len(lastAtlas.Frames) != 2 {
		t.Fatalf("got %d frames, want 2", len(lastAtlas.Frames))
	}
	runFrame, ok := lastAtlas.Frames["run"]
	if !ok || runFrame.X != 16 || runFrame.W != 16 {
		t.Fatalf("unexpected run frame: %+v", runFrame)
	}
	var gen int
	app.Post(func() { gen = watcher.Version.Get() })
	app.Settle()
	if gen != 1 {
		t.Fatalf("watcher.Version = %d, want 1", gen)
	}
}

func TestWatchAtlasReportsParseErrorAndRecovers(t *testing.T) {
	dir := t.TempDir()
	atlasPath := filepath.Join(dir, "hero.json")
	if err := os.WriteFile(atlasPath, []byte(atlasV1), 0o644); err != nil {
		t.Fatal(err)
	}

	var (
		gotErr   atomic.Bool
		gotAtlas atomic.Bool
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w := hotreload.NewWatcher(cx, dir,
			hotreload.WithPollInterval(25*time.Millisecond),
			hotreload.WithDebounce(25*time.Millisecond),
		)
		w.WatchAtlas("hero.json", core.ImageSource{URI: "asset:hero.png"}, func(a *sprite.Atlas, err error) {
			if err != nil {
				gotErr.Store(true)
			} else if a != nil && len(a.Frames) == 2 {
				gotAtlas.Store(true)
			}
		})
		return core.View{}
	})

	if err := os.WriteFile(atlasPath, []byte(`{"frames": [`), 0o644); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(time.Second, gotErr.Load)

	if err := os.WriteFile(atlasPath, []byte(atlasV2), 0o644); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(time.Second, gotAtlas.Load)
}

// watchClock is a Watcher clock that moves only when a test advances it, so whether a file stays unchanged for the debounce window no longer depends on how promptly the runner schedules the test's writes and the watcher's polls.
type watchClock struct {
	start   time.Time
	elapsed atomic.Int64
	reads   atomic.Int64
}

func newWatchClock() *watchClock { return &watchClock{start: time.Now()} }

func (c *watchClock) now() time.Time {
	c.reads.Add(1)
	return c.start.Add(time.Duration(c.elapsed.Load()))
}

func (c *watchClock) advance(d time.Duration) { c.elapsed.Add(int64(d)) }

// awaitPoll waits until the watcher has run a whole poll that started after the call, so it has seen what is on disk now. Each poll reads the clock once as it starts: the first read after the call starts a poll that sees the disk as it is, and the next read comes after that poll ends.
func (c *watchClock) awaitPoll(app *nsgotest.App) {
	target := c.reads.Load() + 2
	app.WaitUntil(5*time.Second, func() bool { return c.reads.Load() >= target })
}

func TestRapidSavesDebounceIntoFinalContent(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "level.txt")
	if err := os.WriteFile(filePath, []byte("v0"), 0o644); err != nil {
		t.Fatal(err)
	}

	const debounce = 80 * time.Millisecond
	clock := newWatchClock()
	var (
		deliveries []string
		done       atomic.Bool
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w := hotreload.NewWatcher(cx, dir,
			hotreload.WithPollInterval(20*time.Millisecond),
			hotreload.WithDebounce(debounce),
			hotreload.WithClock(clock.now),
		)
		w.Watch("level.txt", func(data []byte) {
			s := string(data)
			deliveries = append(deliveries, s)
			if s == "final-complete-payload" {
				done.Store(true)
			}
		})
		return core.View{}
	})

	// Rapid partial writes spaced closer than the debounce window, each seen by the watcher before the next.
	writes := []string{"part1", "part1-part2", "part1-part2-part3", "final-complete-payload"}
	for _, content := range writes {
		if err := os.WriteFile(filePath, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		clock.awaitPoll(app)
		clock.advance(15 * time.Millisecond)
	}

	clock.advance(debounce)
	app.WaitUntil(5*time.Second, done.Load)

	// Another debounce window and poll must not deliver anything more.
	clock.advance(debounce)
	clock.awaitPoll(app)
	var got []string
	app.Post(func() { got = append([]string(nil), deliveries...) })
	app.Settle()
	if len(got) != 1 || got[0] != "final-complete-payload" {
		t.Fatalf("deliveries = %q, want only final payload", got)
	}
}

func TestTruncateThenWriteSettlesBeforeDeliveringEmpty(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "shader.txt")
	if err := os.WriteFile(filePath, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}

	const debounce = 15 * time.Millisecond
	clock := newWatchClock()
	var (
		deliveries []string
		count      atomic.Int32
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w := hotreload.NewWatcher(cx, dir,
			hotreload.WithPollInterval(15*time.Millisecond),
			hotreload.WithDebounce(debounce),
			hotreload.WithClock(clock.now),
		)
		w.Watch("shader.txt", func(data []byte) {
			deliveries = append(deliveries, string(data))
			count.Add(1)
		})
		return core.View{}
	})

	// Truncate, and let the watcher see the empty file for longer than the debounce before writing the real payload.
	f, err := os.OpenFile(filePath, os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	clock.awaitPoll(app)
	clock.advance(75 * time.Millisecond)
	clock.awaitPoll(app)
	if _, err := f.WriteString("v2"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	clock.awaitPoll(app)
	clock.advance(debounce)

	app.WaitUntil(5*time.Second, func() bool { return count.Load() >= 1 })
	app.Settle()

	var got []string
	app.Post(func() { got = append([]string(nil), deliveries...) })
	app.Settle()
	if len(got) != 1 || got[0] != "v2" {
		t.Fatalf("deliveries after truncate-then-write = %q, want [\"v2\"]", got)
	}

	// Leaving the file genuinely empty must eventually deliver the empty payload.
	if err := os.Truncate(filePath, 0); err != nil {
		t.Fatal(err)
	}
	clock.awaitPoll(app)
	clock.advance(250 * time.Millisecond)
	app.WaitUntil(5*time.Second, func() bool { return count.Load() >= 2 })
	app.Post(func() { got = append([]string(nil), deliveries...) })
	app.Settle()
	if len(got) != 2 || got[1] != "" {
		t.Fatalf("deliveries after genuine empty save = %q, want [\"v2\" \"\"]", got)
	}
}

func TestUnchangedContentDoesNotTriggerReload(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(filePath, []byte(`{"a":1}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w := hotreload.NewWatcher(cx, dir,
			hotreload.WithPollInterval(20*time.Millisecond),
			hotreload.WithDebounce(20*time.Millisecond),
		)
		w.Watch("config.json", func([]byte) {
			calls.Add(1)
		})
		return core.View{}
	})

	// Bump mtime without changing file content.
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(filePath, future, future); err != nil {
		t.Fatal(err)
	}

	time.Sleep(120 * time.Millisecond)
	app.Settle()
	if calls.Load() != 0 {
		t.Fatalf("got %d reload calls for unchanged content, want 0", calls.Load())
	}
}

func TestWatchPatternTracksModifiedAndCreatedFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"v":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	const debounce = 20 * time.Millisecond
	clock := newWatchClock()
	seen := map[string]string{}
	var count atomic.Int32

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w := hotreload.NewWatcher(cx, dir,
			hotreload.WithPollInterval(20*time.Millisecond),
			hotreload.WithDebounce(debounce),
			hotreload.WithClock(clock.now),
		)
		w.WatchPattern("json", func(relPath string, data []byte) {
			seen[relPath] = string(data)
			count.Add(1)
		})
		return core.View{}
	})

	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"v":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "maps")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "b.json"), []byte(`{"map":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Each save truncates before it writes; the clock stands still until the watcher has seen every file whole.
	clock.awaitPoll(app)
	clock.advance(debounce)

	app.WaitUntil(5*time.Second, func() bool {
		return count.Load() >= 2
	})

	if seen["a.json"] != `{"v":2}` {
		t.Fatalf("seen[a.json] = %q, want %q", seen["a.json"], `{"v":2}`)
	}
	if seen["maps/b.json"] != `{"map":true}` {
		t.Fatalf("seen[maps/b.json] = %q, want %q", seen["maps/b.json"], `{"map":true}`)
	}
	if _, ok := seen["ignore.txt"]; ok {
		t.Fatalf("unexpected callback for non-matching extension ignore.txt")
	}
}

func TestDisposingScopeStopsWatcher(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "hero.json")
	if err := os.WriteFile(filePath, []byte(atlasV1), 0o644); err != nil {
		t.Fatal(err)
	}

	var (
		shown *core.Signal[bool]
		calls atomic.Int32
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		shown = core.NewSignal(cx, true)
		return core.Show{
			When: shown.Get,
			Then: func(cx *core.Scope) core.Node {
				w := hotreload.NewWatcher(cx, dir,
					hotreload.WithPollInterval(20*time.Millisecond),
					hotreload.WithDebounce(20*time.Millisecond),
				)
				w.Watch("hero.json", func([]byte) {
					calls.Add(1)
				})
				return core.View{}
			},
		}
	})

	// Dispose the child scope.
	app.Post(func() { shown.Set(false) })
	app.Settle()

	if err := os.WriteFile(filePath, []byte(atlasV2), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(120 * time.Millisecond)
	app.Settle()

	if calls.Load() != 0 {
		t.Fatalf("got %d callbacks after scope disposal, want 0", calls.Load())
	}
}

func TestSameLengthWriteWithinTimestampGranularityIsSeen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.json")
	if err := os.WriteFile(path, []byte(`{"v":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var got atomic.Value
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w := hotreload.NewWatcher(cx, dir,
			hotreload.WithPollInterval(20*time.Millisecond),
			hotreload.WithDebounce(20*time.Millisecond),
		)
		w.Watch("a.json", func(data []byte) { got.Store(string(data)) })
		return core.View{}
	})

	// The same length within the file system's timestamp granularity: size and modification time both stay as they were.
	if err := os.WriteFile(path, []byte(`{"v":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}

	app.WaitUntil(time.Second, func() bool {
		v, _ := got.Load().(string)
		return v == `{"v":2}`
	})
}

func TestWatchPatternSeesChangesToFilesItDidNotHashAtRegistration(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour)
	for name, data := range map[string]string{"edited.json": `{"v":1}`, "kept.json": `{"k":1}`} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		// Files saved long before the game started are fingerprinted by modification time and size alone.
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}

	const debounce = 20 * time.Millisecond
	clock := newWatchClock()
	seen := map[string]string{}
	var calls atomic.Int32
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w := hotreload.NewWatcher(cx, dir,
			hotreload.WithPollInterval(20*time.Millisecond),
			hotreload.WithDebounce(debounce),
			hotreload.WithClock(clock.now),
		)
		w.WatchPattern("", func(relPath string, data []byte) {
			seen[relPath] = string(data)
			calls.Add(1)
		})
		return core.View{}
	})

	// The same length, so only the modification time tells the edit apart from the unhashed fingerprint.
	if err := os.WriteFile(filepath.Join(dir, "edited.json"), []byte(`{"v":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.json"), []byte(`{"n":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Each save truncates before it writes; the clock stands still until the watcher has seen both files whole.
	clock.awaitPoll(app)
	clock.advance(debounce)
	app.WaitUntil(5*time.Second, func() bool { return calls.Load() >= 2 })
	app.Settle()

	if seen["edited.json"] != `{"v":2}` || seen["new.json"] != `{"n":1}` {
		t.Fatalf("seen = %v, want the edit and the new file", seen)
	}
	if _, ok := seen["kept.json"]; ok || calls.Load() != 2 {
		t.Fatalf("seen = %v after %d calls, want the unchanged file left alone", seen, calls.Load())
	}
}

func TestPollCoalescesMultiplePatternWatchesIntoSingleWalk(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"a.json": `{"v":1}`,
		"b.yaml": "v: 1\n",
		"c.wgsl": "// v1",
		"d.wav":  "wav1",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	const debounce = 20 * time.Millisecond
	clock := newWatchClock()
	var (
		w          *hotreload.Watcher
		jsonSeen   atomic.Value
		yamlSeen   atomic.Value
		wgslSeen   atomic.Value
		allCount   atomic.Int32
		totalCalls atomic.Int32
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w = hotreload.NewWatcher(cx, dir,
			hotreload.WithPollInterval(20*time.Millisecond),
			hotreload.WithDebounce(debounce),
			hotreload.WithClock(clock.now),
		)
		w.WatchPattern(".json", func(rel string, data []byte) {
			jsonSeen.Store(rel + "=" + string(data))
			totalCalls.Add(1)
		})
		w.WatchPattern(".yaml", func(rel string, data []byte) {
			yamlSeen.Store(rel + "=" + string(data))
			totalCalls.Add(1)
		})
		w.WatchPattern(".wgsl", func(rel string, data []byte) {
			wgslSeen.Store(rel + "=" + string(data))
			totalCalls.Add(1)
		})
		w.WatchPattern(".wav", func(string, []byte) {
			totalCalls.Add(1)
		})
		w.WatchPattern("", func(string, []byte) {
			allCount.Add(1)
			totalCalls.Add(1)
		})
		return core.View{}
	})

	// Modifying files matching different patterns delivers to every matching pattern on the shared walk.
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"v":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.yaml"), []byte("v: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "c.wgsl"), []byte("// v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.awaitPoll(app)
	clock.advance(debounce)

	// 3 specific pattern callbacks + 3 wildcard ("") callbacks = 6 deliveries.
	app.WaitUntil(5*time.Second, func() bool { return totalCalls.Load() >= 6 })
	// Stop the watcher and wait for its loop goroutine to exit so counters are quiescent.
	w.Stop()
	hotreload.WaitStopped(w)
	const patternCount = 5
	pollTicks := clock.reads.Load() - patternCount
	walks := hotreload.PollWalkCount(w)
	if walks == 0 || walks > pollTicks {
		t.Fatalf("expected at most 1 WalkDir per poll across %d patterns; got walks=%d for pollTicks=%d", patternCount, walks, pollTicks)
	}
	if got, _ := jsonSeen.Load().(string); got != `a.json={"v":2}` {
		t.Fatalf("jsonSeen = %q", got)
	}
	if got, _ := yamlSeen.Load().(string); got != "b.yaml=v: 2\n" {
		t.Fatalf("yamlSeen = %q", got)
	}
	if got, _ := wgslSeen.Load().(string); got != "c.wgsl=// v2" {
		t.Fatalf("wgslSeen = %q", got)
	}
	if allCount.Load() != 3 {
		t.Fatalf("wildcard pattern deliveries = %d, want 3", allCount.Load())
	}
}

func TestPollCoalescedHandlesDeleteRecreatePermissionErrorAndMissingRoot(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "item.json")
	yamlPath := filepath.Join(dir, "other.yaml")
	if err := os.WriteFile(jsonPath, []byte(`{"k":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(yamlPath, []byte("a: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	const debounce = 20 * time.Millisecond
	clock := newWatchClock()
	var (
		jsonCount atomic.Int32
		allCount  atomic.Int32
		yamlSeen  atomic.Value
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w := hotreload.NewWatcher(cx, dir,
			hotreload.WithPollInterval(20*time.Millisecond),
			hotreload.WithDebounce(debounce),
			hotreload.WithClock(clock.now),
		)
		w.WatchPattern(".json", func(string, []byte) { jsonCount.Add(1) })
		w.WatchPattern(".yaml", func(rel string, data []byte) { yamlSeen.Store(rel + "=" + string(data)) })
		w.WatchPattern("", func(string, []byte) { allCount.Add(1) })
		return core.View{}
	})

	// 1. Delete item.json, poll so unseen reset runs, then recreate with IDENTICAL bytes:
	//    both .json and wildcard patterns must deliver the recreated file.
	if err := os.Remove(jsonPath); err != nil {
		t.Fatal(err)
	}
	clock.awaitPoll(app)
	if err := os.WriteFile(jsonPath, []byte(`{"k":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.awaitPoll(app)
	clock.advance(debounce)
	app.WaitUntil(5*time.Second, func() bool { return jsonCount.Load() >= 1 && allCount.Load() >= 1 })

	// 2. Unreadable file in the same directory must not block other matching patterns on the shared walk.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		secretPath := filepath.Join(dir, "unreadable.json")
		if err := os.WriteFile(secretPath, []byte(`{"s":1}`), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(secretPath, 0o644) })
		if err := os.WriteFile(yamlPath, []byte("a: 2\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		clock.awaitPoll(app)
		clock.advance(debounce)
		app.WaitUntil(5*time.Second, func() bool {
			v, _ := yamlSeen.Load().(string)
			return v == "other.yaml=a: 2\n"
		})
	}

	// 3. Watching a missing root directory does not panic across polls.
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	missingClock := newWatchClock()
	var missingWatcher *hotreload.Watcher
	appMissing := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		missingWatcher = hotreload.NewWatcher(cx, missingDir,
			hotreload.WithPollInterval(20*time.Millisecond),
			hotreload.WithDebounce(debounce),
			hotreload.WithClock(missingClock.now),
		)
		missingWatcher.WatchPattern(".json", func(string, []byte) {})
		missingWatcher.WatchPattern(".yaml", func(string, []byte) {})
		return core.View{}
	})
	missingClock.awaitPoll(appMissing)
	if hotreload.PollWalkCount(missingWatcher) == 0 {
		t.Fatal("expected watcher on missing root to complete at least one walk without panicking")
	}
}
