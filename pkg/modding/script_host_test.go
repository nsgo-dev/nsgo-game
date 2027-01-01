package modding_test

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-tsx/pkg/tsx"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// testScriptLimits gives a call 500 ms rather than the wall-clock time [modding.DefaultModLimits] does: a heavily loaded machine can keep the process waiting longer than that in the middle of a call, which faults the script. Only the tests of the budget itself should run into it.
func testScriptLimits() *tsx.Limits {
	l := modding.DefaultModLimits
	l.Call = 500 * time.Millisecond
	l.CallTotal = 2 * time.Second
	return &l
}

func TestScriptHostSceneLifecycleAndStateHandoff(t *testing.T) {
	scriptV1 := `
export const props = {
  speed: { type: "number", default: 10, min: 0, max: 500 },
  label: { type: "string", default: "unit", enum: ["unit", "scout", "boss"] },
  stepsLimit: { type: "int", default: 5, min: 1 },
};

export function onSpawn(ctx) {
  ctx.state.ticks = 0;
  ctx.state.events = [];
  ctx.log("spawned:" + ctx.objectId + ":" + ctx.props.label);
}

export function onStep(ctx, dt) {
  ctx.state.ticks += 1;
  const pos = ctx.getPosition();
  ctx.setPosition(pos.x + ctx.props.speed * dt, pos.y);
}

export function onEvent(ctx, name, payload) {
  if (name !== "ping") return;
  ctx.state.events.push(name + ":" + (payload && payload.v));
  ctx.emit("ack", { id: ctx.objectId, ticks: ctx.state.ticks, events: ctx.state.events.length });
}

export function onSaveState(ctx) {
  return { ticks: ctx.state.ticks, events: ctx.state.events };
}

export function onRestoreState(ctx, prev) {
  ctx.state.ticks = prev ? prev.ticks : 0;
  ctx.state.events = prev && prev.events ? prev.events : [];
  ctx.log("restored:" + ctx.objectId + ":ticks=" + ctx.state.ticks);
}

export function onDestroy(ctx) {
  ctx.log("destroyed:" + ctx.objectId);
}
`
	// V2 doubles velocity and adds a tag on restore, proving live code update with state handoff.
	scriptV2 := `
export const props = {
  speed: { type: "number", default: 10, min: 0, max: 500 },
  label: { type: "string", default: "unit", enum: ["unit", "scout", "boss"] },
  stepsLimit: { type: "int", default: 5, min: 1 },
};

export function onStep(ctx, dt) {
  ctx.state.ticks += 1;
  const pos = ctx.getPosition();
  ctx.setPosition(pos.x + ctx.props.speed * 2 * dt, pos.y + 1);
}

export function onEvent(ctx, name, payload) {
  if (name !== "check") return;
  ctx.emit("v2ack", { id: ctx.objectId, ticks: ctx.state.ticks, events: ctx.state.events.length });
}

export function onSaveState(ctx) {
  return { ticks: ctx.state.ticks, events: ctx.state.events };
}

export function onRestoreState(ctx, prev) {
  ctx.state.ticks = prev ? prev.ticks : 0;
  ctx.state.events = prev && prev.events ? prev.events : [];
  ctx.log("v2restored:" + ctx.objectId + ":ticks=" + ctx.state.ticks);
}

export function onDestroy(ctx) {
  ctx.log("v2destroyed:" + ctx.objectId);
}
`

	sceneYAML := `version: 4
name: arena
layers:
  - name: actors
    objects:
      - id: scout1
        x: 0
        y: 0
        script:
          path: scripts/mover.tsx
          props:
            speed: 20
            label: scout
      - id: idle1
        x: 5
        y: 5
        script:
          path: scripts/mover.tsx
          enabled: false
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse scene: %v", err)
	}

	var (
		host    *modding.ScriptHost
		world   *entities.World
		spawned map[string]entities.Entity
		events  []modding.ScriptEvent
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		world = entities.NewWorld()
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS: modFS(map[string]string{
				"scripts/mover.tsx": scriptV1,
			}),
			Limits: testScriptLimits(),
			OnEvent: func(ev modding.ScriptEvent) {
				events = append(events, ev)
			},
			OnError: func(scriptPath string, _ entities.Entity, err error) {
				t.Logf("%s: %v", scriptPath, err)
			},
		})
		var err error
		spawned, err = sceneformat.SpawnEntitiesWith(doc, world, sceneformat.SpawnOptions{
			Scripts: host,
		})
		if err != nil {
			t.Fatalf("SpawnEntitiesWith: %v", err)
		}
		return core.View{}
	})

	scout := spawned["scout1"]
	idle := spawned["idle1"]

	app.Post(func() {
		// Step twice under v1: scout moves +20*0.5 * 2 = +20; disabled idle stays at (5, 5).
		host.Step(0.5)
		host.Step(0.5)
		if err := host.Emit("ping", map[string]any{"v": 7}); err != nil {
			t.Fatalf("Emit: %v", err)
		}
	})
	app.Settle()

	trScout, _ := world.Hierarchy2D().Local(scout)
	trIdle, _ := world.Hierarchy2D().Local(idle)
	if !(math.Abs(float64(trScout.X-20)) <= 1e-4) {
		t.Fatalf("scout X after v1 steps = %v, want 20", trScout.X)
	}
	if trIdle.X != 5 || trIdle.Y != 5 {
		t.Fatalf("disabled idle moved to (%v, %v), want (5, 5)", trIdle.X, trIdle.Y)
	}
	if len(events) != 1 || events[0].Name != "ack" || events[0].Entity != scout {
		t.Fatalf("events after v1 = %+v", events)
	}

	// Prop schema inspection.
	schema, ok := host.PropSchema("scripts/mover.tsx")
	if !ok || schema["speed"].Type != "number" || schema["label"].Default != "unit" {
		t.Fatalf("PropSchema = (%+v, %v)", schema, ok)
	}

	// Syntax error during reload returns *loaderr.Error with file/line and keeps v1 active!
	var badReloadErr error
	var badReloaded bool
	app.Post(func() {
		badReloaded, badReloadErr = host.ReloadScript("scripts/mover.tsx", []byte("export function onStep( { broken"))
		// V1 MUST still run cleanly after failed reload.
		host.Step(0.5)
	})
	app.Settle()

	if !badReloaded || badReloadErr == nil {
		t.Fatalf("bad reload = (%v, %v), want (true, error)", badReloaded, badReloadErr)
	}
	le, isLE := loaderr.As(badReloadErr)
	if !isLE || le.File != "scripts/mover.tsx" || le.Line <= 0 {
		t.Fatalf("bad reload error is not structured *loaderr.Error with file/line: %v (%+v)", badReloadErr, le)
	}
	trScout, _ = world.Hierarchy2D().Local(scout)
	if !(math.Abs(float64(trScout.X-30)) <= 1e-4) {
		t.Fatalf("v1 did not stay active after syntax error: scout X = %v, want 30", trScout.X)
	}

	// Runtime error in onRestoreState also rolls back and keeps v1 active!
	var restoreThrowErr error
	app.Post(func() {
		_, restoreThrowErr = host.ReloadScript("scripts/mover.tsx", []byte(`
export const props = {
  speed: { type: "number", default: 10, min: 0, max: 500 },
  label: { type: "string", default: "unit", enum: ["unit", "scout", "boss"] },
  stepsLimit: { type: "int", default: 5, min: 1 },
};
export function onRestoreState(ctx, prev) {
  throw new Error("restore exploded");
}
`))
		host.Step(0.5)
	})
	app.Settle()

	if restoreThrowErr == nil || !strings.Contains(restoreThrowErr.Error(), "restore exploded") {
		t.Fatalf("expected onRestoreState error, got %v", restoreThrowErr)
	}
	trScout, _ = world.Hierarchy2D().Local(scout)
	if !(math.Abs(float64(trScout.X-40)) <= 1e-4) {
		t.Fatalf("v1 did not stay active after onRestoreState throw: scout X = %v, want 40", trScout.X)
	}

	// Valid reload to v2 preserves Entity handle, transfers ticks=4 and events=1, and applies new speed*2 + y+1!
	var goodReloadErr error
	app.Post(func() {
		_, goodReloadErr = host.ReloadScript("scripts/mover.tsx", []byte(scriptV2))
		host.Step(0.5)
		_ = host.EmitTo(world, scout, "check", nil)
	})
	app.Settle()

	if goodReloadErr != nil {
		t.Fatalf("valid v2 reload failed: %v", goodReloadErr)
	}
	if host.LastError("scripts/mover.tsx") != nil {
		t.Fatalf("LastError not cleared after recovery: %v", host.LastError("scripts/mover.tsx"))
	}
	if host.ScriptGeneration("scripts/mover.tsx") != 2 {
		t.Fatalf("ScriptGeneration = %d, want 2", host.ScriptGeneration("scripts/mover.tsx"))
	}
	trScout, _ = world.Hierarchy2D().Local(scout)
	// X was 40; v2 adds speed*2*0.5 = 20 -> 60; Y becomes 1.
	if !(math.Abs(float64(trScout.X-60)) <= 1e-4) || !(math.Abs(float64(trScout.Y-1)) <= 1e-4) {
		t.Fatalf("scout pos after v2 step = (%v, %v), want (60, 1)", trScout.X, trScout.Y)
	}
	lastEv := events[len(events)-1]
	payload, _ := lastEv.Payload.(map[string]any)
	asInt := func(v any) int64 {
		switch n := v.(type) {
		case int64:
			return n
		case int:
			return int64(n)
		case float64:
			return int64(n)
		default:
			return -1
		}
	}
	if lastEv.Name != "v2ack" || lastEv.Entity != scout || asInt(payload["ticks"]) != 5 || asInt(payload["events"]) != 1 {
		t.Fatalf("v2 handoff event = %+v (want ticks=5, events=1, same entity %v)", lastEv, scout)
	}

	// Destroying entity in world triggers onDestroy on next Step.
	app.Post(func() {
		world.Destroy(scout)
		host.Step(0.016)
	})
	app.Settle()

	foundDestroy := false
	for _, entry := range host.Logs() {
		if entry.Message == "v2destroyed:scout1" {
			foundDestroy = true
		}
	}
	if !foundDestroy {
		t.Fatalf("expected v2destroyed:scout1 log after world.Destroy, logs = %+v", host.Logs())
	}
}

func TestScriptHostPropValidationAndImportedHelperReload(t *testing.T) {
	helperV1 := `export function mult(x: number): number { return x * 1; }`
	helperV2 := `export function mult(x: number): number { return x * 10; }`
	mainScript := `
import { mult } from "./math";

export const props = {
  power: { type: "int", required: true, min: 1, max: 100 },
  mode: { type: "string", default: "normal", enum: ["normal", "turbo"] },
};

export function onStep(ctx, dt) {
  const pos = ctx.getPosition();
  ctx.setPosition(pos.x + mult(ctx.props.power) * dt, pos.y);
}
`

	var (
		host  *modding.ScriptHost
		world *entities.World
		e     entities.Entity
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		world = entities.NewWorld()
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS: modFS(map[string]string{
				"scripts/math.ts": helperV1,
				"scripts/hero.ts": mainScript,
			}),
			Limits: testScriptLimits(),
		})
		e = world.Spawn()
		return core.View{}
	})

	// Missing required prop fails with *loaderr.Error wrapping ErrScriptPropValidation.
	var propErrs []error
	app.Post(func() {
		propErrs = append(propErrs,
			host.BindEntityScript(world, e, "hero", "actors", "scripts/hero.ts", true, nil),
			host.BindEntityScript(world, e, "hero", "actors", "scripts/hero.ts", true, map[string]any{"power": 1.5}),
			host.BindEntityScript(world, e, "hero", "actors", "scripts/hero.ts", true, map[string]any{"power": 10, "unknown": 1}),
			host.BindEntityScript(world, e, "hero", "actors", "scripts/hero.ts", true, map[string]any{"power": 10, "mode": "invalid"}),
			host.BindEntityScript(world, e, "hero", "actors", "scripts/hero.ts", true, map[string]any{"power": 500}),
		)
	})
	app.Settle()

	for i, err := range propErrs {
		if err == nil || !errors.Is(err, modding.ErrScriptPropValidation) {
			t.Fatalf("propErrs[%d] = %v, want ErrScriptPropValidation", i, err)
		}
		if _, ok := loaderr.As(err); !ok {
			t.Fatalf("propErrs[%d] is not *loaderr.Error: %v", i, err)
		}
	}

	// Valid bind + helper reload automatically reloads hero.ts!
	var helperReloaded bool
	var helperErr error
	app.Post(func() {
		if err := host.BindEntityScript(world, e, "hero", "actors", "scripts/hero.ts", true, map[string]any{"power": 2}); err != nil {
			t.Fatalf("valid bind failed: %v", err)
		}
		host.Step(1.0) // +2*1 = 2
		helperReloaded, helperErr = host.ReloadScript("scripts/math.ts", []byte(helperV2))
		host.Step(1.0) // +2*10 = 22
	})
	app.Settle()

	if !helperReloaded || helperErr != nil {
		t.Fatalf("helper reload = (%v, %v), want (true, nil)", helperReloaded, helperErr)
	}
	tr, _ := world.Hierarchy2D().Local(e)
	if !(math.Abs(float64(tr.X-22)) <= 1e-4) {
		t.Fatalf("hero X after helper hot-reload = %v, want 22", tr.X)
	}
}

func TestScriptHostFaultIsolationAndBudget(t *testing.T) {
	badScript := `
export function onStep(ctx, dt) {
  while (true) {}
}
`
	goodScript := `
export function onStep(ctx, dt) {
  const pos = ctx.getPosition();
  ctx.setPosition(pos.x + 1, pos.y);
}
`
	var (
		host     *modding.ScriptHost
		world    *entities.World
		eBad     entities.Entity
		eGood    entities.Entity
		gotError error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		world = entities.NewWorld()
		limits := modding.DefaultModLimits
		limits.Call = 150 * time.Millisecond
		limits.CallTotal = 500 * time.Millisecond
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS: modFS(map[string]string{
				"scripts/bad.js":  badScript,
				"scripts/good.js": goodScript,
			}),
			Limits: &limits,
			OnError: func(_ string, _ entities.Entity, err error) {
				gotError = err
			},
		})
		eBad = world.Spawn()
		eGood = world.Spawn()
		if err := host.BindEntityScript(world, eBad, "bad", "world", "scripts/bad.js", true, nil); err != nil {
			t.Fatalf("bind bad: %v", err)
		}
		if err := host.BindEntityScript(world, eGood, "good", "world", "scripts/good.js", true, nil); err != nil {
			t.Fatalf("bind good: %v", err)
		}
		return core.View{}
	})

	app.Post(func() {
		host.Step(0.016)
		host.Step(0.016)
	})
	app.Settle()

	if gotError == nil || !errors.Is(gotError, tsx.ErrBudget) {
		t.Fatalf("gotError = %v, want tsx.ErrBudget", gotError)
	}
	// Good sibling script kept stepping undisturbed!
	tr, _ := world.Hierarchy2D().Local(eGood)
	if tr.X != 2 {
		t.Fatalf("good sibling X = %v, want 2", tr.X)
	}
}

func TestScriptHostReloadSkipsDeadEntityWithoutSkippingLive(t *testing.T) {
	v1 := `
export function onSpawn(ctx) {
  ctx.state.tag = ctx.objectId;
  ctx.state.count = 1;
}
export function onStep(ctx, dt) {
  ctx.state.count += 1;
  ctx.setPosition(ctx.state.count, 1);
}
export function onSaveState(ctx) {
  return { tag: ctx.state.tag, count: ctx.state.count };
}
export function onRestoreState(ctx, prev) {
  ctx.state.tag = prev ? prev.tag : "";
  ctx.state.count = prev ? prev.count : 0;
}
`
	v2 := `
export function onStep(ctx, dt) {
  ctx.state.count += 100;
  ctx.setPosition(ctx.state.count, 2);
}
export function onSaveState(ctx) {
  return { tag: ctx.state.tag, count: ctx.state.count };
}
export function onRestoreState(ctx, prev) {
  ctx.state.tag = prev ? prev.tag : "";
  ctx.state.count = prev ? prev.count : 0;
}
`
	var (
		host                *modding.ScriptHost
		world               *entities.World
		dead0, live1, live2 entities.Entity
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		world = entities.NewWorld()
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS:     modFS(map[string]string{"scripts/u.ts": v1}),
			Limits: testScriptLimits(),
		})
		dead0 = world.Spawn()
		live1 = world.Spawn()
		live2 = world.Spawn()
		for _, pair := range []struct {
			e  entities.Entity
			id string
		}{{dead0, "dead0"}, {live1, "live1"}, {live2, "live2"}} {
			if err := host.BindEntityScript(world, pair.e, pair.id, "world", "scripts/u.ts", true, nil); err != nil {
				t.Fatalf("bind %s: %v", pair.id, err)
			}
		}
		return core.View{}
	})

	app.Post(func() {
		host.Step(0.1) // count = 2 for all three
		world.Destroy(dead0)
		reloaded, err := host.ReloadScript("scripts/u.ts", []byte(v2))
		if !reloaded || err != nil {
			t.Fatalf("ReloadScript = (%v, %v), want (true, nil)", reloaded, err)
		}
		host.Step(0.1) // live1 and live2 must both migrate and advance to 102
	})
	app.Settle()

	for name, e := range map[string]entities.Entity{"live1": live1, "live2": live2} {
		tr, ok := world.Hierarchy2D().Local(e)
		if !ok || tr.X != 102 || tr.Y != 2 {
			t.Fatalf("%s pos after reload = (%v, %v), want (102, 2)", name, tr.X, tr.Y)
		}
	}
	if host.BoundCount() != 2 {
		t.Fatalf("BoundCount = %d, want 2", host.BoundCount())
	}
}

func TestScriptHostOwnershipScopingAndReloadPhaseIsolation(t *testing.T) {
	scriptA := `
import * as hostApi from "game/script";
export function onSpawn(ctx) {
  ctx.setPosition(10, 0);
}
export function onEvent(ctx, name, payload) {
  if (name === "steal") {
    hostApi.setPosition(payload.target, 999, 999);
  }
}
export function onSaveState(ctx) {
  return { ok: true };
}
export function onRestoreState(ctx, prev) {
  ctx.state.ok = prev ? prev.ok : false;
}
`
	scriptB := `
export function onSpawn(ctx) {
  ctx.setPosition(50, 50);
  ctx.state.key = ctx.entity;
  ctx.emit("leak_key", { key: ctx.entity });
}
`
	loadMutate := `
import * as hostApi from "game/script";
hostApi.setPosition("w1:entity:0:1", 7, 7);
export function onSpawn(ctx) {}
`
	badRestoreMutate := `
export function onSpawn(ctx) {}
export function onRestoreState(ctx, prev) {
  ctx.setPosition(777, 777);
}
`
	badRestoreEmit := `
export function onSpawn(ctx) {}
export function onRestoreState(ctx, prev) {
  ctx.emit("candidate_side_effect", { x: 1 });
}
`
	var (
		host       *modding.ScriptHost
		world      *entities.World
		eA, eB     entities.Entity
		leakedKey  string
		sawSideEff bool
		loadErr    error
		stealErr   error
		mutRestErr error
		emitRestEr error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		world = entities.NewWorld()
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS: modFS(map[string]string{
				"scripts/a.ts":        scriptA,
				"scripts/b.ts":        scriptB,
				"scripts/load_bad.ts": loadMutate,
			}),
			Limits: testScriptLimits(),
			OnEvent: func(ev modding.ScriptEvent) {
				if ev.Name == "leak_key" {
					if m, ok := ev.Payload.(map[string]any); ok {
						leakedKey, _ = m["key"].(string)
					}
				}
				if ev.Name == "candidate_side_effect" {
					sawSideEff = true
				}
			},
		})
		eA = world.Spawn()
		eB = world.Spawn()
		if err := host.BindEntityScript(world, eA, "a", "world", "scripts/a.ts", true, nil); err != nil {
			t.Fatalf("bind a: %v", err)
		}
		if err := host.BindEntityScript(world, eB, "b", "world", "scripts/b.ts", true, nil); err != nil {
			t.Fatalf("bind b: %v", err)
		}
		eBad := world.Spawn()
		loadErr = host.BindEntityScript(world, eBad, "bad", "world", "scripts/load_bad.ts", true, nil)
		return core.View{}
	})

	if loadErr == nil {
		t.Fatal("expected module-load entity API call to be rejected")
	}
	if leakedKey == "" {
		t.Fatal("expected scriptB to emit its entity key")
	}

	app.Post(func() {
		stealErr = host.EmitTo(world, eA, "steal", map[string]any{"target": leakedKey})
		_, mutRestErr = host.ReloadScript("scripts/a.ts", []byte(badRestoreMutate))
		_, emitRestEr = host.ReloadScript("scripts/a.ts", []byte(badRestoreEmit))
	})
	app.Settle()

	if stealErr == nil {
		t.Fatal("expected cross-script entity mutation to be rejected")
	}
	trB, _ := world.Hierarchy2D().Local(eB)
	if trB.X != 50 || trB.Y != 50 {
		t.Fatalf("scriptB entity was mutated by scriptA: (%v, %v), want (50, 50)", trB.X, trB.Y)
	}
	if mutRestErr == nil {
		t.Fatal("expected world mutation in uncommitted candidate onRestoreState to fail")
	}
	if emitRestEr == nil {
		t.Fatal("expected emit in uncommitted candidate onRestoreState to fail")
	}
	if sawSideEff {
		t.Fatal("failed candidate onRestoreState emitted an event to the live host")
	}
	trA, _ := world.Hierarchy2D().Local(eA)
	if trA.X != 10 || trA.Y != 0 {
		t.Fatalf("failed candidate onRestoreState mutated live entity A: (%v, %v), want (10, 0)", trA.X, trA.Y)
	}
}

func TestScriptHostMultiWorldIsolation(t *testing.T) {
	v1 := `
export const props = { delta: { type: "number", required: true } };
export function onSpawn(ctx) {
  ctx.state.sum = 0;
}
export function onStep(ctx, dt) {
  ctx.state.sum += ctx.props.delta;
  ctx.setPosition(ctx.state.sum, 1);
}
export function onSaveState(ctx) {
  return { sum: ctx.state.sum };
}
export function onRestoreState(ctx, prev) {
  ctx.state.sum = prev ? prev.sum : 0;
}
`
	v2 := `
export const props = { delta: { type: "number", required: true } };
export function onStep(ctx, dt) {
  ctx.state.sum += ctx.props.delta * 10;
  ctx.setPosition(ctx.state.sum, 2);
}
export function onSaveState(ctx) {
  return { sum: ctx.state.sum };
}
export function onRestoreState(ctx, prev) {
  ctx.state.sum = prev ? prev.sum : 0;
}
`
	var (
		host   *modding.ScriptHost
		w1, w2 *entities.World
		e1, e2 entities.Entity
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		w1 = entities.NewWorld()
		w2 = entities.NewWorld()
		e1 = w1.Spawn()
		e2 = w2.Spawn()
		if e1 != e2 {
			t.Fatalf("expected identical Entity handles across fresh worlds: %v vs %v", e1, e2)
		}
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS:     modFS(map[string]string{"scripts/w.ts": v1}),
			Limits: testScriptLimits(),
		})
		if err := host.BindEntityScript(w1, e1, "a", "world", "scripts/w.ts", true, map[string]any{"delta": 2}); err != nil {
			t.Fatalf("bind w1: %v", err)
		}
		if err := host.BindEntityScript(w2, e2, "b", "world", "scripts/w.ts", true, map[string]any{"delta": 5}); err != nil {
			t.Fatalf("bind w2: %v", err)
		}
		return core.View{}
	})

	app.Post(func() {
		host.Step(1) // w1=2, w2=5
		reloaded, err := host.ReloadScript("scripts/w.ts", []byte(v2))
		if !reloaded || err != nil {
			t.Fatalf("ReloadScript = (%v, %v)", reloaded, err)
		}
		host.Step(1) // w1=2+20=22, w2=5+50=55
	})
	app.Settle()

	tr1, _ := w1.Hierarchy2D().Local(e1)
	tr2, _ := w2.Hierarchy2D().Local(e2)
	if tr1.X != 22 || tr1.Y != 2 {
		t.Fatalf("w1 entity pos = (%v, %v), want (22, 2)", tr1.X, tr1.Y)
	}
	if tr2.X != 55 || tr2.Y != 2 {
		t.Fatalf("w2 entity pos = (%v, %v), want (55, 2)", tr2.X, tr2.Y)
	}
}

func TestScriptHostFailedReloadPreservesOverlayAndDualMatches(t *testing.T) {
	helperV1 := `export const FACTOR = 2;`
	mainV1 := `
import { FACTOR } from "./helper.ts";
export function onStep(ctx, dt) {
  ctx.setPosition(FACTOR, 0);
}
`
	secondScript := `
import { FACTOR } from "./helper.ts";
export function onStep(ctx, dt) {
  ctx.setPosition(FACTOR * 10, 0);
}
`
	var (
		host     *modding.ScriptHost
		world    *entities.World
		e1, e2   entities.Entity
		badErr   error
		bind2Err error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		world = entities.NewWorld()
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS: modFS(map[string]string{
				"scripts/helper.ts": helperV1,
				"scripts/main.ts":   mainV1,
				"scripts/second.ts": secondScript,
				// Also provide a root-level copy to test dual candidate key matching when WatchPrefix is set.
				"helper.ts": `export const FACTOR = 2;`,
				"root.ts": `
import { FACTOR } from "./helper.ts";
export function onStep(ctx, dt) {
  ctx.setPosition(FACTOR * 100, 0);
}
`,
			}),
			Limits:      testScriptLimits(),
			WatchPrefix: "scripts",
		})
		e1 = world.Spawn()
		if err := host.BindEntityScript(world, e1, "m1", "world", "scripts/main.ts", true, nil); err != nil {
			t.Fatalf("bind main: %v", err)
		}
		return core.View{}
	})

	// Failed reload of helper.ts must NOT leave broken bytes in overlay when binding second.ts later.
	app.Post(func() {
		_, badErr = host.ReloadScript("scripts/helper.ts", []byte("export const FACTOR = (;"))
		e2 = world.Spawn()
		bind2Err = host.BindEntityScript(world, e2, "m2", "world", "scripts/second.ts", true, nil)
		host.Step(0.1)
	})
	app.Settle()

	if badErr == nil {
		t.Fatal("expected syntax error on broken helper reload")
	}
	if bind2Err != nil {
		t.Fatalf("subsequent BindEntityScript was poisoned by failed reload overlay: %v", bind2Err)
	}
	tr2, _ := world.Hierarchy2D().Local(e2)
	if tr2.X != 20 {
		t.Fatalf("second script X = %v, want 20 (from clean helper v1)", tr2.X)
	}

	// Dual candidate match: load root.ts (depends on "helper.ts") alongside scripts/main.ts (depends on "scripts/helper.ts").
	// Reloading "helper.ts" with WatchPrefix="scripts" matches both "helper.ts" and "scripts/helper.ts".
	var eRoot entities.Entity
	app.Post(func() {
		eRoot = world.Spawn()
		if err := host.BindEntityScript(world, eRoot, "r", "world", "root.ts", true, nil); err != nil {
			t.Fatalf("bind root: %v", err)
		}
		reloaded, err := host.ReloadScript("helper.ts", []byte("export const FACTOR = 5;"))
		if !reloaded || err != nil {
			t.Fatalf("dual ReloadScript = (%v, %v), want (true, nil)", reloaded, err)
		}
		host.Step(0.1)
	})
	app.Settle()

	tr1, _ := world.Hierarchy2D().Local(e1)
	trRoot, _ := world.Hierarchy2D().Local(eRoot)
	if tr1.X != 5 || trRoot.X != 500 {
		t.Fatalf("dual match reload positions = (main=%v, root=%v), want (5, 500)", tr1.X, trRoot.X)
	}
}

func TestScriptHostBrokenV1SaveStateAllowsFixedV2ReloadAndRejectsNonJSON(t *testing.T) {
	cases := []struct {
		name      string
		saveBody  string
		wantInErr string
	}{
		{name: "throw", saveBody: `throw new Error("save boom");`, wantInErr: "save boom"},
		{name: "symbol", saveBody: `return { tag: Symbol("x") };`, wantInErr: "symbol"},
		{name: "bigint", saveBody: `return { big: 123n };`, wantInErr: "bigint"},
		{name: "function", saveBody: `return { fn: () => 1 };`, wantInErr: "function"},
		{name: "nan", saveBody: `return { n: NaN };`, wantInErr: "non-finite"},
		{name: "circular", saveBody: `const a = {}; a.self = a; return a;`, wantInErr: "circular"},
	}

	v2 := `
export function onRestoreState(ctx, prev) {
  ctx.state.restoredWasNull = prev === null;
}
export function onStep(ctx, dt) {
  ctx.setPosition(ctx.state.restoredWasNull ? 42 : -1, 2);
}
`
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v1 := `
export function onSpawn(ctx) { ctx.setPosition(1, 1); }
export function onSaveState(ctx) { ` + tc.saveBody + ` }
export function onStep(ctx, dt) { ctx.setPosition(1, 1); }
`
			var (
				host    *modding.ScriptHost
				world   *entities.World
				e       entities.Entity
				onErrs  []error
				relErr  error
				relFlag bool
			)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				world = entities.NewWorld()
				host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
					FS:     modFS(map[string]string{"scripts/s.ts": v1}),
					Limits: testScriptLimits(),
					OnError: func(_ string, _ entities.Entity, err error) {
						onErrs = append(onErrs, err)
					},
				})
				e = world.Spawn()
				if err := host.BindEntityScript(world, e, "s", "world", "scripts/s.ts", true, nil); err != nil {
					t.Fatalf("bind: %v", err)
				}
				return core.View{}
			})

			app.Post(func() {
				relFlag, relErr = host.ReloadScript("scripts/s.ts", []byte(v2))
				host.Step(0.1)
			})
			app.Settle()

			if !relFlag || relErr != nil {
				t.Fatalf("fixed v2 reload should succeed despite broken v1 onSaveState, got (%v, %v)", relFlag, relErr)
			}
			if len(onErrs) == 0 || !strings.Contains(strings.ToLower(onErrs[0].Error()), tc.wantInErr) {
				t.Fatalf("OnError = %v, want diagnostic mentioning %q", onErrs, tc.wantInErr)
			}
			tr, _ := world.Hierarchy2D().Local(e)
			if tr.X != 42 || tr.Y != 2 {
				t.Fatalf("v2 pos = (%v, %v), want (42, 2) with prev === null fallback", tr.X, tr.Y)
			}
		})
	}
}

func TestScriptHostEmitSanitizesAndClonesPayloads(t *testing.T) {
	sender := `
export function onEvent(ctx, name, payload) {
  if (name === "send_good") {
    ctx.emit("shared", { nested: { n: 1 } });
  } else if (name === "send_fn") {
    ctx.emit("bad", { fn: () => 1 });
  } else if (name === "send_sym") {
    ctx.emit("bad", { s: Symbol("x") });
  } else if (name === "send_circ") {
    const o = {}; o.self = o;
    ctx.emit("bad", o);
  }
}
`
	mutator := `
export function onEvent(ctx, name, payload) {
  if (name === "shared") {
    ctx.setPosition(payload.nested.n, 1);
    payload.nested.n = 999;
  }
}
`
	observer := `
export function onEvent(ctx, name, payload) {
  if (name === "shared") {
    ctx.setPosition(payload.nested.n, 2);
  }
}
`
	var (
		host               *modding.ScriptHost
		world              *entities.World
		eSend, eMut, eObs  entities.Entity
		fnErr, symErr, cEr error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		world = entities.NewWorld()
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS: modFS(map[string]string{
				"scripts/sender.ts":   sender,
				"scripts/mutator.ts":  mutator,
				"scripts/observer.ts": observer,
			}),
			Limits: testScriptLimits(),
		})
		eSend = world.Spawn()
		eMut = world.Spawn()
		eObs = world.Spawn()
		if err := host.BindEntityScript(world, eSend, "send", "world", "scripts/sender.ts", true, nil); err != nil {
			t.Fatalf("bind sender: %v", err)
		}
		if err := host.BindEntityScript(world, eMut, "mut", "world", "scripts/mutator.ts", true, nil); err != nil {
			t.Fatalf("bind mutator: %v", err)
		}
		if err := host.BindEntityScript(world, eObs, "obs", "world", "scripts/observer.ts", true, nil); err != nil {
			t.Fatalf("bind observer: %v", err)
		}
		return core.View{}
	})

	app.Post(func() {
		if err := host.EmitTo(world, eSend, "send_good", nil); err != nil {
			t.Fatalf("send_good: %v", err)
		}
		fnErr = host.EmitTo(world, eSend, "send_fn", nil)
		symErr = host.EmitTo(world, eSend, "send_sym", nil)
		cEr = host.EmitTo(world, eSend, "send_circ", nil)
	})
	app.Settle()

	trMut, _ := world.Hierarchy2D().Local(eMut)
	trObs, _ := world.Hierarchy2D().Local(eObs)
	if trMut.X != 1 || trObs.X != 1 {
		t.Fatalf("cloned payload failed: mutator saw %v, observer saw %v (want both 1)", trMut.X, trObs.X)
	}
	if fnErr == nil || symErr == nil || cEr == nil {
		t.Fatalf("expected non-JSON emit payloads to fail, got fn=%v sym=%v circ=%v", fnErr, symErr, cEr)
	}
}

func TestRunawayTimersFaultTheScript(t *testing.T) {
	if !modding.SandboxCapabilities().CanInterrupt {
		t.Skip("runtime does not support preemptive JS interruption")
	}
	for _, tc := range runawayTimerCases {
		t.Run(tc.name, func(t *testing.T) {
			steps := 0
			var errs []error
			var host *modding.ScriptHost
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				world := entities.NewWorld()
				host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
					FS: modFS(map[string]string{"scripts/timer.js": fmt.Sprintf(`
export function onStep(ctx, dt) {
  ctx.emit("stepped");
  setTimeout(() => { while (true) {} }, %d);
}
`, tc.delay.Milliseconds())}),
					Limits:  tc.limits,
					OnError: func(_ string, _ entities.Entity, err error) { errs = append(errs, err) },
					OnEvent: func(modding.ScriptEvent) { steps++ },
				})
				if err := host.BindEntityScript(world, world.Spawn(), "timer", "world", "scripts/timer.js", true, nil); err != nil {
					t.Fatalf("bind: %v", err)
				}
				return core.View{}
			})

			step := func() { host.Step(0.016) }
			frames := stepUntil(app, tc.delay, step, func() bool { return len(errs) > 0 })
			if len(errs) != 1 || !errors.Is(errs[0], tsx.ErrBudget) || errors.Is(errs[0], modding.ErrStepBudgetExceeded) != tc.overrun {
				t.Fatalf("after %d frames: errors = %v, want one for the script's time, from overruns: %v", frames, errs, tc.overrun)
			}

			ran := steps
			app.Post(step)
			app.Settle()
			if steps != ran {
				t.Fatal("the script stepped after its timer was cut off")
			}
		})
	}
}

func TestSlowEventsApartKeepAScriptWithoutOnStep(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("the web does not count the time between steps")
	}
	var host *modding.ScriptHost
	var failure error
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		world := entities.NewWorld()
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS: modFS(map[string]string{"scripts/event.js": `
export function onEvent(ctx, name, payload) {
  for (let i = 0; i < 10000; i++) {}
}
`}),
			StepBudget: time.Nanosecond,
			OnError:    func(_ string, _ entities.Entity, err error) { failure = err },
		})
		if err := host.BindEntityScript(world, world.Spawn(), "event", "world", "scripts/event.js", true, nil); err != nil {
			t.Fatalf("bind: %v", err)
		}
		return core.View{}
	})
	overrunApart(t, app, func() {
		if err := host.Emit("level", nil); err != nil {
			t.Errorf("emit: %v", err)
		}
	}, func() { host.Step(0.016) },
		func() int { return modding.ScriptOverruns(host, "scripts/event.js") },
		func() error { return failure })
}

func TestScriptHostDeterministicStepBudgetOverrunOrder(t *testing.T) {
	// Every reading of the host's clock is a millisecond later, so each step overruns its budget without work that a slow build cannot finish within the call limit.
	now := time.Unix(1_700_000_000, 0)
	modding.SetMonotonicNow(t, func() time.Time {
		now = now.Add(time.Millisecond)
		return now
	})
	slow := `
export function onStep(ctx, dt) {
  ctx.state.stepped = true;
}
`
	var (
		host     *modding.ScriptHost
		world    *entities.World
		errOrder []string
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		world = entities.NewWorld()
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS: modFS(map[string]string{
				"scripts/z_slow.js": slow,
				"scripts/a_slow.js": slow,
			}),
			Limits:           testScriptLimits(),
			StepBudget:       time.Nanosecond,
			StepOverrunLimit: 1,
			OnError: func(scriptPath string, _ entities.Entity, err error) {
				if errors.Is(err, modding.ErrStepBudgetExceeded) {
					errOrder = append(errOrder, scriptPath)
				}
			},
		})
		// Bind in reverse alphabetical order; reporting must still be sorted by scriptPath.
		if err := host.BindEntityScript(world, world.Spawn(), "z", "world", "scripts/z_slow.js", true, nil); err != nil {
			t.Fatalf("bind z: %v", err)
		}
		if err := host.BindEntityScript(world, world.Spawn(), "a", "world", "scripts/a_slow.js", true, nil); err != nil {
			t.Fatalf("bind a: %v", err)
		}
		return core.View{}
	})

	app.Post(func() { host.Step(0.016) })
	app.Settle()

	want := []string{"scripts/a_slow.js", "scripts/z_slow.js"}
	if !slices.Equal(errOrder, want) {
		t.Fatalf("step budget overrun OnError order = %v, want %v", errOrder, want)
	}
}

func TestScriptHostPropIntOverflowTypedSlicesAndDefaultValidation(t *testing.T) {
	validSchema := `
export const props = {
  count: { type: "int" },
  nums: { type: "array" },
  floats: { type: "array" },
};
export function onSpawn(ctx) {
  ctx.setPosition(ctx.props.nums.length, ctx.props.floats.length);
}
`
	badDefaultSchema := `
export const props = {
  arr: { type: "array", default: [NaN] },
};
export function onSpawn(ctx) {}
`
	var (
		host          *modding.ScriptHost
		world         *entities.World
		overflowErr   error
		nanSliceErr   error
		badDefaultErr error
		okEntity      entities.Entity
	)
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		world = entities.NewWorld()
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS: modFS(map[string]string{
				"scripts/typed.ts":   validSchema,
				"scripts/bad_def.ts": badDefaultSchema,
			}),
			Limits: testScriptLimits(),
		})
		overflowErr = host.BindEntityScript(world, world.Spawn(), "ov", "world", "scripts/typed.ts", true, map[string]any{
			"count": float64(1e20),
		})
		nanSliceErr = host.BindEntityScript(world, world.Spawn(), "nan", "world", "scripts/typed.ts", true, map[string]any{
			"count":  1,
			"floats": []float32{1.5, float32(math.NaN())},
		})
		badDefaultErr = host.BindEntityScript(world, world.Spawn(), "bdef", "world", "scripts/bad_def.ts", true, nil)

		okEntity = world.Spawn()
		if err := host.BindEntityScript(world, okEntity, "ok", "world", "scripts/typed.ts", true, map[string]any{
			"count":  int64(42),
			"nums":   []int64{1, 2, 3},
			"floats": []float32{0.5, 1.5},
		}); err != nil {
			t.Fatalf("valid typed slices bind failed: %v", err)
		}
		return core.View{}
	})

	if overflowErr == nil {
		t.Fatal("expected int prop out-of-int64-range float64 to fail")
	}
	if nanSliceErr == nil {
		t.Fatal("expected []float32 with NaN to fail")
	}
	if badDefaultErr == nil {
		t.Fatal("expected array default containing NaN to fail")
	}
	tr, _ := world.Hierarchy2D().Local(okEntity)
	if tr.X != 3 || tr.Y != 2 {
		t.Fatalf("typed slices entity pos = (%v, %v), want (3, 2)", tr.X, tr.Y)
	}
}

func TestScriptHostBindFaultedScriptAndSelfDestroyingSpawn(t *testing.T) {
	faulty := `
export function onSpawn(ctx) {
  ctx.setPosition(11, 0);
}
export function onStep(ctx, dt) {
  // Milliseconds of work, as a shorter step can measure 0 on Windows' coarse clock.
  let s = 0;
  for (let i = 0; i < 1000000; i++) s += i;
  ctx.state.s = s;
}
`
	healed := `
export function onRestoreState(ctx, prev) {
  ctx.state.ready = true;
}
export function onStep(ctx, dt) {
  ctx.setPosition(99, 1);
}
`
	selfDestruct := `
export function onSpawn(ctx) {
  ctx.destroy();
}
`
	var (
		host            *modding.ScriptHost
		world           *entities.World
		eFirst, eSecond entities.Entity
		eSelf           entities.Entity
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		world = entities.NewWorld()
		host = modding.NewScriptHost(cx, modding.ScriptHostOptions{
			FS: modFS(map[string]string{
				"scripts/faulty.js": faulty,
				"scripts/self.js":   selfDestruct,
			}),
			Limits:           testScriptLimits(),
			StepBudget:       time.Nanosecond,
			StepOverrunLimit: 1,
		})
		eSelf = world.Spawn()
		if err := host.BindEntityScript(world, eSelf, "self", "world", "scripts/self.js", true, nil); err != nil {
			t.Fatalf("bind self-destroying script: %v", err)
		}
		eFirst = world.Spawn()
		if err := host.BindEntityScript(world, eFirst, "first", "world", "scripts/faulty.js", true, nil); err != nil {
			t.Fatalf("bind first: %v", err)
		}
		return core.View{}
	})

	if world.Alive(eSelf) {
		t.Fatal("self-destroying entity should be destroyed after onSpawn")
	}
	if host.BoundCount() != 1 {
		t.Fatalf("BoundCount after self-destroying onSpawn = %d, want 1", host.BoundCount())
	}

	app.Post(func() {
		host.Step(0.016) // faults scripts/faulty.js
		eSecond = world.Spawn()
		if err := host.BindEntityScript(world, eSecond, "second", "world", "scripts/faulty.js", true, nil); err != nil {
			t.Fatalf("bind second to faulted script: %v", err)
		}
	})
	app.Settle()

	// Second entity must NOT have executed onSpawn while scripts/faulty.js is faulted.
	tr2, _ := world.Hierarchy2D().Local(eSecond)
	if tr2.X != 0 {
		t.Fatalf("entity bound to faulted script ran onSpawn: X = %v, want 0", tr2.X)
	}

	// Reloading healed v2 clears fault and activates both entities cleanly.
	app.Post(func() {
		reloaded, err := host.ReloadScript("scripts/faulty.js", []byte(healed))
		if !reloaded || err != nil {
			t.Fatalf("reload healed = (%v, %v)", reloaded, err)
		}
		host.Step(0.016)
	})
	app.Settle()

	tr2, _ = world.Hierarchy2D().Local(eSecond)
	if tr2.X != 99 || tr2.Y != 1 {
		t.Fatalf("second entity after healed reload = (%v, %v), want (99, 1)", tr2.X, tr2.Y)
	}
}
