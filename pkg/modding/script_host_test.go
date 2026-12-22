package modding_test

import (
	"errors"
	"math"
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
			OnEvent: func(ev modding.ScriptEvent) {
				events = append(events, ev)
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
	if math.Abs(float64(trScout.X-20)) > 1e-4 {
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
	if math.Abs(float64(trScout.X-30)) > 1e-4 {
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
	if math.Abs(float64(trScout.X-40)) > 1e-4 {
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
	if math.Abs(float64(trScout.X-60)) > 1e-4 || math.Abs(float64(trScout.Y-1)) > 1e-4 {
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
	if math.Abs(float64(tr.X-22)) > 1e-4 {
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
		limits.Call = 25 * time.Millisecond
		limits.CallTotal = 100 * time.Millisecond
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
