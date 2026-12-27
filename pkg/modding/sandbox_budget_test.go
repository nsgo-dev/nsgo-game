package modding_test

import (
	"errors"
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
	if modding.DefaultModLimits.Call != modding.DefaultStepBudget || modding.DefaultModLimits.Call <= 0 || modding.DefaultModLimits.Call > 16*time.Millisecond {
		t.Fatalf("DefaultModLimits.Call = %v, want tight game-loop budget in (0, 16ms]", modding.DefaultModLimits.Call)
	}
	if modding.DefaultModLimits.CallTotal <= modding.DefaultModLimits.Call {
		t.Fatalf("DefaultModLimits.CallTotal = %v, want > Call (%v)", modding.DefaultModLimits.CallTotal, modding.DefaultModLimits.Call)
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
capabilities: [writeState]
`,
		"sibling/mod.js": `import { onStep, setState } from "game";
let steps = 0;
onStep(() => {
	steps++;
	setState("siblingSteps", steps);
	// Work well inside the step budget that still measures more than 0 on Windows' coarse clock.
	for (let i = 0; i < 300000; i++) {}
});`,
	})

	var mgr *modding.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = modding.NewManager(cx, modding.ManagerOptions{
			StepBudget: 50 * time.Millisecond,
		})
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}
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

	// Allow generous headroom on loaded CI boxes while ensuring we do not stall near the old 2s limit.
	if elapsed > 200*time.Millisecond {
		t.Fatalf("Step with infinite loop took %v, expected prompt budget interruption", elapsed)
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
	if sibInfo.JSTime <= 0 {
		t.Fatalf("sibling JSTime = %v, want > 0", sibInfo.JSTime)
	}
	if got, _ := mgr.GetState("siblingSteps"); got != int64(2) && got != float64(2) {
		t.Fatalf("siblingSteps = %#v, want 2", got)
	}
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
			limits.Call = 15 * time.Millisecond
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
