package modding_test

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-tsx/pkg/tsx"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestSandboxCapabilities(t *testing.T) {
	caps := modding.SandboxCapabilities()
	if runtime.GOOS == "js" {
		if caps.CanInterrupt || caps.MemoryQuota {
			t.Fatalf("on js: SandboxCapabilities() = %+v, want CanInterrupt=false MemoryQuota=false", caps)
		}
		return
	}
	if !caps.CanInterrupt || !caps.MemoryQuota || caps.WebIsolated {
		t.Fatalf("on native: SandboxCapabilities() = %+v, want CanInterrupt=true MemoryQuota=true WebIsolated=false", caps)
	}
}

func TestDefaultModLimitsValues(t *testing.T) {
	if modding.DefaultStepBudget <= 0 || modding.DefaultStepBudget > 16*time.Millisecond {
		t.Fatalf("DefaultStepBudget = %v, want tight game-loop budget in (0, 16ms]", modding.DefaultStepBudget)
	}
	// Cutting a call off fails the mod at once, so the limit must leave room for the process to wait for a processor, yet end a runaway script before the game seems to hang.
	if call := modding.DefaultModLimits.Call; call != modding.DefaultCallLimit || call < 5*modding.DefaultStepBudget || call > 200*time.Millisecond {
		t.Fatalf("DefaultModLimits.Call = %v, want DefaultCallLimit (%v) in [5*DefaultStepBudget, 200ms]", call, modding.DefaultCallLimit)
	}
	// A slice that reaches the end of CallTotal before its own limit is dropped without failing the mod, so the total must leave most timers a whole Call.
	if modding.DefaultModLimits.CallTotal < 10*modding.DefaultModLimits.Call {
		t.Fatalf("DefaultModLimits.CallTotal = %v, want >= 10*Call (%v)", modding.DefaultModLimits.CallTotal, modding.DefaultModLimits.Call)
	}
	if !modding.DefaultModLimits.Harden {
		t.Fatal("DefaultModLimits.Harden must be true")
	}
	if modding.DefaultModLimits.Nodes <= 0 || modding.DefaultModLimits.Nodes >= tsx.DefaultLimits.Nodes {
		t.Fatalf("DefaultModLimits.Nodes = %d, want tighter than tsx.DefaultLimits.Nodes (%d)", modding.DefaultModLimits.Nodes, tsx.DefaultLimits.Nodes)
	}
	if modding.DefaultModLimits.Timers <= 0 || modding.DefaultModLimits.Timers >= tsx.DefaultLimits.Timers {
		t.Fatalf("DefaultModLimits.Timers = %d, want tighter than tsx.DefaultLimits.Timers (%d)", modding.DefaultModLimits.Timers, tsx.DefaultLimits.Timers)
	}
	if modding.DefaultModLimits.Memory <= 0 {
		t.Fatalf("DefaultModLimits.Memory = %d, want > 0", modding.DefaultModLimits.Memory)
	}
}

func TestStepInfiniteLoopInterruptedWithinBudgetAndSiblingContinues(t *testing.T) {
	if !modding.SandboxCapabilities().CanInterrupt {
		t.Skip("runtime does not support preemptive JS interruption")
	}

	fsys := modFS(map[string]string{
		"hang/mod.yaml": `manifestVersion: 1
id: hang
name: Hang Mod
version: "1.0.0"
entry: mod.tsx
capabilities: [ui, writeState]
`,
		"hang/mod.tsx": `import { Text } from "nsgo";
import { onStep, mountPanel, setState } from "game";
mountPanel("hang-panel", () => <Text testID="hang-panel">Hang</Text>, "hud");
onStep(() => {
	setState("hangStarted", true);
	while (true) {}
});`,
		"sibling/mod.yaml": `manifestVersion: 1
id: sibling
name: Sibling Mod
version: "1.0.0"
entry: mod.js
capabilities: [readState, writeState]
`,
		"sibling/mod.js": `import { getState, onStep, setState } from "game";
let steps = 0;
onStep(() => {
	steps++;
	setState("siblingSteps", steps);
	// Work until the time measured for the script moves, which a fixed amount of work may not reach on Windows' coarse clock or may overdo in a slow build. The time inside getState is not the script's, so most of the work is outside it.
	while (!getState("measured")) {
		for (let i = 0; i < 1000; i++) {}
	}
});`,
	})

	var mgr *modding.Manager
	state := map[string]any{}
	var loadTime time.Duration
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = modding.NewManager(cx, modding.ManagerOptions{
			StepBudget: 50 * time.Millisecond,
			Bridge: modding.GameBridge{
				OnSetState: func(_, key string, val any) error {
					state[key] = val
					return nil
				},
				OnGetState: func(modID, _ string) (any, bool) {
					info, _ := mgr.Info(modID)
					return info.JSTime > loadTime, true
				},
			},
		})
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}
		info, _ := mgr.Info("sibling")
		loadTime = info.JSTime
		return core.View{Children: []core.Node{mgr.PanelsView("hud")}}
	})

	if !app.Exists("id:hang-panel") {
		t.Fatal("expected hang-panel before step")
	}

	var elapsed time.Duration
	app.Post(func() {
		start := time.Now()
		mgr.Step(time.Second / 60)
		elapsed = time.Since(start)
		mgr.Step(time.Second / 60)
	})
	app.Settle()

	// Without the limit on a single call, the loop runs until the limit on a call's total time cuts it off. A loaded machine can take well over the single call's limit.
	if limit := modding.DefaultModLimits.CallTotal; elapsed >= limit {
		t.Fatalf("Step with infinite loop took %v, expected an interruption at the %v of a single call, before the total's %v", elapsed, modding.DefaultCallLimit, limit)
	}

	info, ok := mgr.Info("hang")
	if !ok {
		t.Fatal("missing hang mod info")
	}
	if info.State != modding.StateFailed || !errors.Is(info.Error, tsx.ErrBudget) {
		t.Fatalf("hang info: state=%v err=%v, want StateFailed with tsx.ErrBudget", info.State, info.Error)
	}
	if info.BudgetOverruns < 1 {
		t.Fatalf("hang BudgetOverruns = %d, want >= 1", info.BudgetOverruns)
	}
	if info.JSTime <= 0 {
		t.Fatalf("hang JSTime = %v, want > 0", info.JSTime)
	}
	if info.LastStepDuration <= 0 {
		t.Fatalf("hang LastStepDuration = %v, want > 0", info.LastStepDuration)
	}
	if app.Exists("id:hang-panel") || len(mgr.Panels("hud")) != 0 {
		t.Fatalf("hang panel should be cleaned up after budget fault, panels=%+v", mgr.Panels("hud"))
	}

	sibInfo, _ := mgr.Info("sibling")
	if sibInfo.State != modding.StateLoaded {
		t.Fatalf("sibling state = %v, want loaded (err=%v)", sibInfo.State, sibInfo.Error)
	}
	if sibInfo.JSTime <= loadTime {
		t.Fatalf("sibling JSTime = %v, want > %v, what loading took", sibInfo.JSTime, loadTime)
	}
	if got := state["siblingSteps"]; got != int64(2) && got != float64(2) {
		t.Fatalf("siblingSteps = %#v, want 2", got)
	}
}

// A process kept waiting for a processor spends wall-clock time in the middle of a mod's call without running it. A host call that sleeps stands in for the wait.
func TestStalledCallIsAnOverrunNotAFault(t *testing.T) {
	const stall = 2 * modding.DefaultStepBudget
	fsys := modFS(map[string]string{
		"mod/mod.yaml": `manifestVersion: 1
id: mod
name: Mod
version: "1.0.0"
entry: mod.js
capabilities: [writeState]
`,
		"mod/mod.js": `import { onStep, setState } from "game";
let steps = 0;
export function work() {
	setState("stall", true);
	let sum = 0;
	for (let i = 0; i < 100; i++) sum += i;
	return sum;
}
onStep(() => {
	work();
	steps++;
	setState("steps", steps);
});`,
	})
	copied := modding.DefaultModLimits
	copied.Nodes /= 2
	noCall := modding.DefaultModLimits
	noCall.Call = 0
	for _, tc := range []struct {
		name string
		opts modding.ManagerOptions
	}{
		{"defaults", modding.ManagerOptions{}},
		{"step budget", modding.ManagerOptions{StepBudget: modding.DefaultStepBudget}},
		{"step budget and no call limit", modding.ManagerOptions{StepBudget: modding.DefaultStepBudget, Limits: &noCall}},
		{"copied limits", modding.ManagerOptions{Limits: &copied}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var steps any
			tc.opts.Bridge.OnSetState = func(_, key string, val any) error {
				switch key {
				case "stall":
					time.Sleep(stall)
				case "steps":
					steps = val
				}
				return nil
			}
			var mgr *modding.Manager
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				mgr = modding.NewManager(cx, tc.opts)
				if _, err := mgr.DiscoverFS(fsys); err != nil {
					t.Fatalf("DiscoverFS: %v", err)
				}
				if err := mgr.LoadAll(); err != nil {
					t.Fatalf("LoadAll: %v", err)
				}
				return core.View{}
			})

			var sum any
			var callErr error
			app.Post(func() {
				mgr.Step(time.Second / 60)
				mgr.Call("mod", "work", nil, func(v any, err error) { sum, callErr = v, err })
			})
			app.Settle()

			info, _ := mgr.Info("mod")
			if info.State != modding.StateLoaded || info.BudgetOverruns != 1 {
				t.Fatalf("after a step stalled for %v: state=%v overruns=%d err=%v, want loaded with 1 overrun", stall, info.State, info.BudgetOverruns, info.Error)
			}
			if steps != int64(1) && steps != float64(1) {
				t.Fatalf("steps = %#v, want 1", steps)
			}
			if callErr != nil || sum != int64(4950) && sum != float64(4950) {
				t.Fatalf("call stalled for %v = (%#v, %v), want (4950, nil)", stall, sum, callErr)
			}

			// A step that is slow every time is still removed.
			app.Post(func() {
				for range modding.DefaultStepOverrunLimit - 1 {
					mgr.Step(time.Second / 60)
				}
			})
			app.Settle()
			if info, _ := mgr.Info("mod"); info.State != modding.StateFailed || !errors.Is(info.Error, modding.ErrStepBudgetExceeded) {
				t.Fatalf("after %d slow steps in a row: state=%v err=%v, want failed with ErrStepBudgetExceeded", modding.DefaultStepOverrunLimit, info.State, info.Error)
			}
		})
	}
}

// runawayTimerCases are limits under which a timer that never returns is cut off: by the call limit, which fails its script at once, and by the end of the total limit, which nsgo-tsx reports to nobody and only counts as an overrun.
var runawayTimerCases = []struct {
	name    string
	delay   time.Duration
	limits  *tsx.Limits
	overrun bool
}{
	{"call limit", 160 * time.Millisecond, nil, false},
	{"end of the total", 0, func() *tsx.Limits {
		// The part of a longer total that is left when a timer runs near its end.
		l := modding.DefaultModLimits
		l.CallTotal = l.Call
		return &l
	}(), true},
}

// stepUntil steps a game whose scripts set timers of delay, until stop or 30 frames. The app's clock is not the system's, which the sandbox's limits use, so each frame lets delay pass on both.
func stepUntil(app *nsgotest.App, delay time.Duration, step func(), stop func() bool) (frames int) {
	for frames < 30 && !stop() {
		frames++
		app.Post(step)
		app.Settle()
		time.Sleep(delay)
		app.Advance(delay + time.Millisecond)
	}
	return frames
}

func TestRunawayTimersFailTheMod(t *testing.T) {
	if !modding.SandboxCapabilities().CanInterrupt {
		t.Skip("runtime does not support preemptive JS interruption")
	}
	for _, hook := range []string{`onStep(arm);`, `onEvent("tick", arm);`} {
		for _, tc := range runawayTimerCases {
			t.Run(hook+" "+tc.name, func(t *testing.T) {
				var mgr *modding.Manager
				app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
					mgr = modding.NewManager(cx, modding.ManagerOptions{Limits: tc.limits})
					if _, err := mgr.DiscoverFS(modFS(map[string]string{
						"mod/mod.yaml": `manifestVersion: 1
id: mod
name: Mod
version: "1.0.0"
entry: mod.js
`,
						"mod/mod.js": fmt.Sprintf(`import { onEvent, onStep } from "game";
const arm = () => { setTimeout(() => { while (true) {} }, %d); };
%s`, tc.delay.Milliseconds(), hook),
					})); err != nil {
						t.Fatalf("DiscoverFS: %v", err)
					}
					if err := mgr.LoadAll(); err != nil {
						t.Fatalf("LoadAll: %v", err)
					}
					return core.View{}
				})

				frames := stepUntil(app, tc.delay, func() {
					mgr.Step(time.Second / 60)
					mgr.Emit("tick", nil)
				}, func() bool {
					info, _ := mgr.Info("mod")
					return info.State != modding.StateLoaded
				})
				if info, _ := mgr.Info("mod"); info.State != modding.StateFailed || !errors.Is(info.Error, tsx.ErrBudget) || errors.Is(info.Error, modding.ErrStepBudgetExceeded) != tc.overrun {
					t.Fatalf("after %d frames: state=%v overruns=%d err=%v, want failed for its time, from overruns: %v", frames, info.State, info.BudgetOverruns, info.Error, tc.overrun)
				}
			})
		}
	}
}

// overrunApart emits events until four of them, each followed by a step in which nothing runs, have overrun the step budget. An event can be too short for a coarse clock to measure, so it may take more than four.
func overrunApart(t *testing.T, app *nsgotest.App, emit, step func(), overruns func() int, failure func() error) {
	t.Helper()
	for range 1000 {
		app.Post(func() {
			emit()
			step()
			step()
		})
		app.Settle()
		if err := failure(); err != nil {
			t.Fatalf("disabled after %d overruns with idle steps between them: %v", overruns(), err)
		}
		if overruns() >= 4 {
			return
		}
	}
	t.Fatalf("%d overruns after 1000 events, want 4", overruns())
}

func TestSlowEventsApartKeepAModWithoutStepHook(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("the web does not count the time between steps")
	}
	var mgr *modding.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = modding.NewManager(cx, modding.ManagerOptions{StepBudget: time.Nanosecond})
		if _, err := mgr.DiscoverFS(modFS(map[string]string{
			"mod/mod.yaml": `manifestVersion: 1
id: mod
name: Mod
version: "1.0.0"
entry: mod.js
`,
			"mod/mod.js": `import { onEvent } from "game";
onEvent("level", () => { for (let i = 0; i < 10000; i++) {} });`,
		})); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}
		return core.View{}
	})
	overrunApart(t, app, func() { mgr.Emit("level", nil) }, func() { mgr.Step(time.Second / 60) },
		func() int { info, _ := mgr.Info("mod"); return info.BudgetOverruns },
		func() error { info, _ := mgr.Info("mod"); return info.Error })
}

func TestAsyncFaultIsolationCleansUpHooksAndPanels(t *testing.T) {
	caps := modding.SandboxCapabilities()

	cases := []struct {
		name           string
		script         string
		needInterrupt  bool
		needMemory     bool
		wantErr        error
		wantCode       string
		wantErrSubstr  string
		triggerTimeout time.Duration
	}{
		{
			name: "setTimeout throw",
			script: `import { Text } from "nsgo";
import { onStep, mountPanel, setState } from "game";
let ticks = 0;
onStep(() => { ticks++; setState("faultTicks", ticks); });
mountPanel("p", () => <Text testID="fault-panel">Active</Text>, "hud");
setTimeout(() => { throw new Error("async timer boom"); }, 2);`,
			wantErrSubstr:  "async timer boom",
			triggerTimeout: 10 * time.Millisecond,
		},
		{
			name: "setInterval throw",
			script: `import { Text } from "nsgo";
import { onStep, mountPanel, setState } from "game";
let ticks = 0;
onStep(() => { ticks++; setState("faultTicks", ticks); });
mountPanel("p", () => <Text testID="fault-panel">Active</Text>, "hud");
setInterval(() => { throw new Error("interval boom"); }, 2);`,
			wantErrSubstr:  "interval boom",
			triggerTimeout: 10 * time.Millisecond,
		},
		{
			name: "requestAnimationFrame throw",
			script: `import { Text } from "nsgo";
import { onStep, mountPanel, setState } from "game";
let ticks = 0;
onStep(() => { ticks++; setState("faultTicks", ticks); });
mountPanel("p", () => <Text testID="fault-panel">Active</Text>, "hud");
requestAnimationFrame(() => { throw new Error("raf boom"); });`,
			wantErrSubstr:  "raf boom",
			triggerTimeout: 25 * time.Millisecond,
		},
		{
			name: "queueMicrotask throw",
			script: `import { Text } from "nsgo";
import { onStep, mountPanel, setState } from "game";
let ticks = 0;
onStep(() => { ticks++; setState("faultTicks", ticks); });
mountPanel("p", () => <Text testID="fault-panel">Active</Text>, "hud");
queueMicrotask(() => { throw new Error("microtask boom"); });`,
			wantErrSubstr:  "microtask boom",
			triggerTimeout: 10 * time.Millisecond,
		},
		{
			name: "rejected Promise via queueMicrotask",
			script: `import { Text } from "nsgo";
import { onStep, mountPanel, setState } from "game";
let ticks = 0;
onStep(() => { ticks++; setState("faultTicks", ticks); });
mountPanel("p", () => <Text testID="fault-panel">Active</Text>, "hud");
queueMicrotask(() => Promise.reject(new Error("rejected promise boom")));`,
			wantErrSubstr:  "rejected promise boom",
			triggerTimeout: 10 * time.Millisecond,
		},
		{
			name: "setTimeout budget overrun",
			script: `import { Text } from "nsgo";
import { onStep, mountPanel, setState } from "game";
let ticks = 0;
onStep(() => { ticks++; setState("faultTicks", ticks); });
mountPanel("p", () => <Text testID="fault-panel">Active</Text>, "hud");
setTimeout(() => { while (true) {} }, 2);`,
			needInterrupt:  true,
			wantErr:        tsx.ErrBudget,
			triggerTimeout: 10 * time.Millisecond,
		},
		{
			name: "Promise reaction budget overrun",
			script: `import { Text } from "nsgo";
import { onStep, mountPanel, setState } from "game";
let ticks = 0;
onStep(() => { ticks++; setState("faultTicks", ticks); });
mountPanel("p", () => <Text testID="fault-panel">Active</Text>, "hud");
let trigger;
const p = new Promise((_, reject) => { trigger = reject; });
p.catch(() => { while (true) {} });
setTimeout(() => trigger(new Error("go")), 2);`,
			needInterrupt:  true,
			wantErr:        tsx.ErrBudget,
			triggerTimeout: 10 * time.Millisecond,
		},
		{
			name: "setTimeout OOM memory quota",
			script: `import { Text } from "nsgo";
import { onStep, mountPanel, setState } from "game";
let ticks = 0;
onStep(() => { ticks++; setState("faultTicks", ticks); });
mountPanel("p", () => <Text testID="fault-panel">Active</Text>, "hud");
setTimeout(() => { new ArrayBuffer(32 * 1024 * 1024); }, 2);`,
			needMemory:     true,
			wantCode:       core.CodeQuotaExceeded,
			triggerTimeout: 10 * time.Millisecond,
		},
		{
			name: "rejected Promise reaction OOM memory quota",
			script: `import { Text } from "nsgo";
import { onStep, mountPanel, setState } from "game";
let ticks = 0;
onStep(() => { ticks++; setState("faultTicks", ticks); });
mountPanel("p", () => <Text testID="fault-panel">Active</Text>, "hud");
let trigger;
const p = new Promise((_, reject) => { trigger = reject; });
p.catch(() => { new ArrayBuffer(32 * 1024 * 1024); });
setTimeout(() => trigger(new Error("oom")), 2);`,
			needMemory:     true,
			wantCode:       core.CodeQuotaExceeded,
			triggerTimeout: 10 * time.Millisecond,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.needInterrupt && !caps.CanInterrupt {
				t.Skip("runtime does not support preemptive JS interruption")
			}
			if tc.needMemory && !caps.MemoryQuota {
				t.Skip("runtime does not enforce Limits.Memory")
			}

			fsys := modFS(map[string]string{
				"faulty/mod.yaml": `manifestVersion: 1
id: faulty
name: Faulty
version: "1.0.0"
entry: mod.tsx
capabilities: [ui, writeState]
`,
				"faulty/mod.tsx": tc.script,
				"sibling/mod.yaml": `manifestVersion: 1
id: sibling
name: Sibling
version: "1.0.0"
entry: mod.js
capabilities: [writeState]
`,
				"sibling/mod.js": `import { onStep, setState } from "game";
let n = 0;
onStep(() => { n++; setState("siblingTicks", n); });`,
			})

			limits := modding.DefaultModLimits
			limits.Memory = 1 << 20 // 1 MiB for fast OOM checks

			var mgr *modding.Manager
			var appErrors []error
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				mgr = modding.NewManager(cx, modding.ManagerOptions{
					Limits: &limits,
				})
				if _, err := mgr.DiscoverFS(fsys); err != nil {
					t.Fatalf("DiscoverFS: %v", err)
				}
				if err := mgr.LoadAll(); err != nil {
					t.Fatalf("LoadAll: %v", err)
				}
				return core.View{Children: []core.Node{mgr.PanelsView("hud")}}
			}, nsgotest.Errors(func(err error) { appErrors = append(appErrors, err) }))

			app.Advance(tc.triggerTimeout)
			app.Settle()

			if len(appErrors) != 0 {
				t.Fatalf("async mod fault leaked to host app report: %v", appErrors)
			}

			info, ok := mgr.Info("faulty")
			if !ok {
				t.Fatal("missing faulty info")
			}
			if info.State != modding.StateFailed || info.Error == nil {
				t.Fatalf("faulty info: state=%v err=%v, want StateFailed", info.State, info.Error)
			}
			if tc.wantErr != nil && !errors.Is(info.Error, tc.wantErr) {
				t.Fatalf("faulty err = %v, want errors.Is(_, %v)", info.Error, tc.wantErr)
			}
			if tc.wantCode != "" && core.ErrorCode(info.Error) != tc.wantCode {
				t.Fatalf("faulty error code = %q (err=%v), want %q", core.ErrorCode(info.Error), info.Error, tc.wantCode)
			}
			if tc.wantErrSubstr != "" && !strings.Contains(info.Error.Error(), tc.wantErrSubstr) {
				t.Fatalf("faulty err = %v, want substring %q", info.Error, tc.wantErrSubstr)
			}
			if app.Exists("id:fault-panel") || len(mgr.Panels("hud")) != 0 {
				t.Fatalf("faulty panel still mounted after async failure, panels=%+v", mgr.Panels("hud"))
			}

			// Step twice: faulty hooks must not run; sibling continues running cleanly.
			app.Post(func() {
				mgr.Step(time.Second / 60)
				mgr.Step(time.Second / 60)
			})
			app.Settle()

			if _, ran := mgr.GetState("faultTicks"); ran {
				t.Fatal("faulted mod's onStep hook ran after async failure")
			}
			if got, _ := mgr.GetState("siblingTicks"); got != int64(2) && got != float64(2) {
				t.Fatalf("siblingTicks = %#v, want 2", got)
			}
		})
	}
}

func TestManagerInterruptHaltsRunningMod(t *testing.T) {
	fsys := modFS(map[string]string{
		"worker/mod.yaml": `manifestVersion: 1
id: worker
name: Worker
version: "1.0.0"
entry: mod.tsx
capabilities: [ui, writeState]
`,
		"worker/mod.tsx": `import { Text } from "nsgo";
import { onStep, mountPanel, setState } from "game";
let steps = 0;
onStep(() => {
	steps++;
	setState("workerSteps", steps);
});
mountPanel("w", () => <Text testID="worker-panel">Worker</Text>, "hud");
export function ping() { return "pong"; }`,
	})

	var mgr *modding.Manager
	var rootCX *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootCX = cx
		mgr = modding.NewManager(cx, modding.ManagerOptions{})
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}
		return core.View{Children: []core.Node{mgr.PanelsView("hud")}}
	})

	if err := mgr.Interrupt("unknown", nil); !errors.Is(err, modding.ErrNotFound) {
		t.Fatalf("Interrupt(unknown) = %v, want ErrNotFound", err)
	}

	app.Post(func() { mgr.Step(time.Second / 60) })
	app.Settle()
	if got, _ := mgr.GetState("workerSteps"); got != int64(1) && got != float64(1) {
		t.Fatalf("workerSteps before interrupt = %#v, want 1", got)
	}

	why := errors.New("operator killed mod")
	if err := mgr.Interrupt("worker", why); err != nil {
		t.Fatalf("Interrupt(worker): %v", err)
	}
	// Verify ProvideMod refuses a stopped mod immediately, even before posted OnStop runs.
	var provideErr error
	app.Post(func() {
		provideErr = mgr.ProvideMod(rootCX, "worker")
	})
	app.Settle()
	if !errors.Is(provideErr, modding.ErrModFailed) || !errors.Is(provideErr, why) {
		t.Fatalf("ProvideMod on interrupted mod = %v, want ErrModFailed wrapping %v", provideErr, why)
	}

	info, _ := mgr.Info("worker")
	if info.State != modding.StateFailed || !errors.Is(info.Error, why) {
		t.Fatalf("after Interrupt: state=%v err=%v, want StateFailed wrapping %v", info.State, info.Error, why)
	}
	if app.Exists("id:worker-panel") || len(mgr.Panels("hud")) != 0 {
		t.Fatalf("worker panel still mounted after Interrupt: %+v", mgr.Panels("hud"))
	}

	var callErr error
	app.Post(func() {
		mgr.Step(time.Second / 60)
		mgr.Call("worker", "ping", nil, func(_ any, err error) { callErr = err })
	})
	app.Settle()

	if got, _ := mgr.GetState("workerSteps"); got != int64(1) && got != float64(1) {
		t.Fatalf("workerSteps after interrupt = %#v, want 1", got)
	}
	if callErr == nil {
		t.Fatal("expected Call on interrupted mod to fail")
	}

	// Reload restores the mod, resets telemetry, and Interrupt(id, nil) uses tsx.ErrInterrupted.
	app.Post(func() {
		if err := mgr.Reload("worker"); err != nil {
			t.Errorf("Reload: %v", err)
		}
	})
	app.Settle()
	if err := mgr.Interrupt("worker", nil); err != nil {
		t.Fatalf("Interrupt(worker, nil): %v", err)
	}
	app.Settle()
	info, _ = mgr.Info("worker")
	if info.State != modding.StateFailed || !errors.Is(info.Error, tsx.ErrInterrupted) {
		t.Fatalf("after nil Interrupt: state=%v err=%v, want tsx.ErrInterrupted", info.State, info.Error)
	}
}

func TestManagerInterruptFromAnotherGoroutinePreemptsSpinLoop(t *testing.T) {
	if !modding.SandboxCapabilities().CanInterrupt {
		t.Skip("runtime does not support preemptive JS interruption")
	}

	fsys := modFS(map[string]string{
		"spinner/mod.yaml": `manifestVersion: 1
id: spinner
name: Spinner
version: "1.0.0"
entry: mod.js
capabilities: [writeState]
`,
		"spinner/mod.js": `import { onStep, setState } from "game";
onStep(() => {
	setState("entered", true);
	while (true) {}
});`,
	})

	entered := make(chan struct{}, 1)
	var mgr *modding.Manager
	limits := modding.DefaultModLimits
	limits.Call = 2 * time.Second // long slice limit so only Interrupt preempts quickly
	limits.CallTotal = 5 * time.Second

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = modding.NewManager(cx, modding.ManagerOptions{
			Limits: &limits,
			Bridge: modding.GameBridge{
				OnSetState: func(modID, key string, val any) error {
					if modID == "spinner" && key == "entered" {
						select {
						case entered <- struct{}{}:
						default:
						}
					}
					return nil
				},
			},
		})
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}
		return core.View{}
	})

	why := errors.New("watchdog preempted spinner")
	doneInterrupt := make(chan error, 1)
	go func() {
		<-entered
		doneInterrupt <- mgr.Interrupt("spinner", why)
	}()

	var stepElapsed time.Duration
	app.Post(func() {
		start := time.Now()
		mgr.Step(time.Second / 60)
		stepElapsed = time.Since(start)
	})
	app.Settle()

	if err := <-doneInterrupt; err != nil {
		t.Fatalf("concurrent Interrupt returned %v", err)
	}
	if stepElapsed > 500*time.Millisecond {
		t.Fatalf("Step took %v, expected immediate preemption by Interrupt", stepElapsed)
	}

	info, _ := mgr.Info("spinner")
	if info.State != modding.StateFailed || !errors.Is(info.Error, why) {
		t.Fatalf("spinner info: state=%v err=%v, want StateFailed wrapping %v", info.State, info.Error, why)
	}
}
