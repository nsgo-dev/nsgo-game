package modding

import (
	"errors"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-tsx/pkg/nsgopkg"
	"github.com/nsgo-dev/nsgo-tsx/pkg/tsx"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestWebIsolationAndUnavailableFallback(t *testing.T) {
	fsys := fstest.MapFS{
		"hello/mod.yaml": {Data: []byte("manifestVersion: 1\nid: hello\nname: Hello\nversion: 1.0.0\nentry: mod.js\n")},
		"hello/mod.js":   {Data: []byte(`export {};`)},
	}

	t.Run("iframe isolation supported loads without WebUnisolated", func(t *testing.T) {
		saved := loadTSXPlugin
		var sawWebUnisolated bool
		var sawOnError, sawOnStop bool
		loadTSXPlugin = func(cx *core.Scope, p *nsgopkg.Package, s tsx.Sandbox) (*tsx.Plugin, error) {
			sawWebUnisolated = s.WebUnisolated
			sawOnError = s.OnError != nil
			sawOnStop = s.OnStop != nil
			return saved(cx, p, s)
		}
		t.Cleanup(func() { loadTSXPlugin = saved })

		var loadErr error
		var state ModState
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := NewManager(cx, ManagerOptions{})
			if _, err := mgr.DiscoverFS(fsys); err != nil {
				t.Fatalf("DiscoverFS: %v", err)
			}
			loadErr = mgr.Load("hello")
			info, _ := mgr.Info("hello")
			state = info.State
			return core.View{}
		})
		if loadErr != nil || state != StateLoaded {
			t.Fatalf("Load = %v, state = %v; want nil and loaded", loadErr, state)
		}
		if sawWebUnisolated {
			t.Fatal("expected Sandbox.WebUnisolated == false by default")
		}
		if !sawOnError || !sawOnStop {
			t.Fatalf("expected OnError (%v) and OnStop (%v) to be wired", sawOnError, sawOnStop)
		}
	})

	t.Run("iframe isolation unavailable returns ErrWebUnisolated unless WebUnisolated", func(t *testing.T) {
		saved := loadTSXPlugin
		loadTSXPlugin = func(cx *core.Scope, p *nsgopkg.Package, s tsx.Sandbox) (*tsx.Plugin, error) {
			if !s.WebUnisolated {
				return nil, tsx.ErrUnisolated
			}
			return saved(cx, p, s)
		}
		t.Cleanup(func() { loadTSXPlugin = saved })

		for _, optIn := range []bool{false, true} {
			var loadErr error
			var state ModState
			nsgotest.Start(t, func(cx *core.Scope) core.Node {
				mgr := NewManager(cx, ManagerOptions{WebUnisolated: optIn})
				if _, err := mgr.DiscoverFS(fsys); err != nil {
					t.Fatalf("DiscoverFS: %v", err)
				}
				loadErr = mgr.Load("hello")
				info, _ := mgr.Info("hello")
				state = info.State
				return core.View{}
			})
			if optIn {
				if loadErr != nil || state != StateLoaded {
					t.Fatalf("with WebUnisolated: Load = %v, state %v", loadErr, state)
				}
				continue
			}
			if !errors.Is(loadErr, ErrWebUnisolated) || !errors.Is(loadErr, tsx.ErrUnisolated) || state != StateFailed {
				t.Fatalf("without WebUnisolated: Load = %v, state %v; want ErrWebUnisolated wrapping tsx.ErrUnisolated and failed", loadErr, state)
			}
		}
	})
}

func TestStepRollingOverrunStrikesDeterministic(t *testing.T) {
	savedNow := monotonicNow
	current := time.Unix(1_700_000_000, 0)
	monotonicNow = func() time.Time { return current }
	t.Cleanup(func() { monotonicNow = savedNow })

	fsys := fstest.MapFS{
		"slow/mod.yaml":    {Data: []byte("manifestVersion: 1\nid: slow\nname: Slow\nversion: 1.0.0\nentry: mod.js\ncapabilities: [ui, writeState]\n")},
		"slow/mod.js":      {Data: []byte(`export {};`)},
		"healthy/mod.yaml": {Data: []byte("manifestVersion: 1\nid: healthy\nname: Healthy\nversion: 1.0.0\nentry: mod.js\ncapabilities: [writeState]\n")},
		"healthy/mod.js":   {Data: []byte(`export {};`)},
	}

	var mgr *Manager
	var slowStepDelay time.Duration
	var healthyTicks int
	var slowTicks int

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = NewManager(cx, ManagerOptions{
			StepBudget:       10 * time.Millisecond,
			StepOverrunLimit: 3,
		})
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}
		slowAPI, ok := mgr.API("slow")
		if !ok {
			t.Fatal("slow API missing")
		}
		if _, err := slowAPI.OnStep(func(float64) {
			slowTicks++
			current = current.Add(slowStepDelay)
		}); err != nil {
			t.Fatal(err)
		}
		if err := slowAPI.MountPanel("slow-hud", func() core.Node { return core.Text{Content: "slow"} }, "hud"); err != nil {
			t.Fatal(err)
		}
		healthyAPI, ok := mgr.API("healthy")
		if !ok {
			t.Fatal("healthy API missing")
		}
		if _, err := healthyAPI.OnStep(func(float64) {
			healthyTicks++
			current = current.Add(2 * time.Millisecond)
		}); err != nil {
			t.Fatal(err)
		}
		return core.View{}
	})

	// 2 consecutive overruns -> still loaded, streak = 2.
	app.Post(func() {
		slowStepDelay = 15 * time.Millisecond
		mgr.Step(16 * time.Millisecond)
		mgr.Step(16 * time.Millisecond)
	})
	app.Settle()

	info, _ := mgr.Info("slow")
	if info.State != StateLoaded || info.BudgetOverruns != 2 || info.LastStepDuration != 15*time.Millisecond {
		t.Fatalf("after 2 overruns: state=%v overruns=%d lastStep=%v", info.State, info.BudgetOverruns, info.LastStepDuration)
	}

	// 1 in-budget step resets consecutive overrun streak while preserving cumulative BudgetOverruns.
	app.Post(func() {
		slowStepDelay = 5 * time.Millisecond
		mgr.Step(16 * time.Millisecond)
	})
	app.Settle()

	info, _ = mgr.Info("slow")
	if info.State != StateLoaded || info.BudgetOverruns != 2 || info.LastStepDuration != 5*time.Millisecond {
		t.Fatalf("after in-budget step: state=%v overruns=%d lastStep=%v", info.State, info.BudgetOverruns, info.LastStepDuration)
	}

	// 2 more overruns -> still loaded (streak reset earlier).
	app.Post(func() {
		slowStepDelay = 12 * time.Millisecond
		mgr.Step(16 * time.Millisecond)
		mgr.Step(16 * time.Millisecond)
	})
	app.Settle()

	info, _ = mgr.Info("slow")
	if info.State != StateLoaded || info.BudgetOverruns != 4 {
		t.Fatalf("after 2 post-reset overruns: state=%v overruns=%d", info.State, info.BudgetOverruns)
	}

	// 3rd consecutive overrun -> auto-faulted with ErrStepBudgetExceeded (wrapping tsx.ErrBudget), panels removed.
	app.Post(func() {
		mgr.Step(16 * time.Millisecond)
		mgr.Step(16 * time.Millisecond) // slow should no longer run; healthy keeps ticking.
	})
	app.Settle()

	info, _ = mgr.Info("slow")
	if info.State != StateFailed || !errors.Is(info.Error, ErrStepBudgetExceeded) || !errors.Is(info.Error, tsx.ErrBudget) {
		t.Fatalf("after 3rd consecutive overrun: state=%v err=%v", info.State, info.Error)
	}
	if info.BudgetOverruns != 5 {
		t.Fatalf("slow BudgetOverruns = %d, want 5", info.BudgetOverruns)
	}
	if panels := mgr.Panels("hud"); len(panels) != 0 {
		t.Fatalf("expected slow mod panels to be cleaned up, got %+v", panels)
	}
	if slowTicks != 6 {
		t.Fatalf("slowTicks = %d, want 6 (stopped after faulting)", slowTicks)
	}
	if healthyTicks != 7 {
		t.Fatalf("healthyTicks = %d, want 7 (sibling kept running)", healthyTicks)
	}
	if hInfo, _ := mgr.Info("healthy"); hInfo.State != StateLoaded || hInfo.BudgetOverruns != 0 || hInfo.LastStepDuration != 2*time.Millisecond {
		t.Fatalf("healthy info = %+v", hInfo)
	}
}
