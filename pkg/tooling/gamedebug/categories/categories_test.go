//go:build !release

package categories_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/perception3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug/categories"
	"github.com/nsgo-dev/nsgo/core"
)

func fieldMap(fields []gamedebug.Field) map[string]string {
	m := make(map[string]string, len(fields))
	for _, f := range fields {
		m[f.Name] = f.Value
	}
	return m
}

func TestAbilityCategorySnapshotsCaster(t *testing.T) {
	set, err := ability.Parse([]byte(`version: 1
abilities:
  - id: fireball
    castTime: 0.5s
    cooldown: 2s
  - id: dash
    charges: 2
    recharge: 1s
`))
	if err != nil {
		t.Fatal(err)
	}
	caster, err := ability.NewCaster(set, 60)
	if err != nil {
		t.Fatal(err)
	}
	if reason := caster.TryActivate("fireball"); reason != ability.ReasonOK {
		t.Fatalf("TryActivate(fireball) = %v, want OK", reason)
	}
	caster.Update(nil)

	cat := categories.Ability(func(entity string) *ability.Caster {
		if entity == "mage" {
			return caster
		}
		return nil
	})
	if cat.Name() != "ability" {
		t.Fatalf("Name() = %q, want ability", cat.Name())
	}
	if got := cat.Snapshot("unknown"); got != nil {
		t.Fatalf("Snapshot(unknown) = %+v, want nil", got)
	}
	fm := fieldMap(cat.Snapshot("mage"))
	if !strings.Contains(fm["active"], "fireball") || !strings.Contains(fm["active"], "casting") {
		t.Fatalf("active field = %q, want fireball casting", fm["active"])
	}
	if !strings.Contains(fm["dash"], "charges=2") || !strings.Contains(fm["dash"], "ready") {
		t.Fatalf("dash field = %q, want charges=2 ready", fm["dash"])
	}

	vlog := gamedebug.NewVLog(8)
	vlog.Snapshot(1, "mage", cat)
	entries := vlog.Entries("mage", "ability", 1, 1)
	if len(entries) != 1 || len(entries[0].Fields) == 0 {
		t.Fatalf("VLog.Snapshot(ability) = %+v", entries)
	}
}

func TestStatsCategorySnapshotsSheet(t *testing.T) {
	sheet, err := stats.NewSheet(
		stats.Def{Name: "hp", Base: 100},
		stats.Def{Name: "atk", Base: 12},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sheet.Add("buff:rage", stats.Modifier{Stat: "atk", Op: stats.OpAdd, Value: 5}); err != nil {
		t.Fatal(err)
	}
	sheet.AddTag("status.enraged")
	if _, err := sheet.Apply("poison", stats.Effect{
		Name:  "venom",
		Kind:  stats.EffectTimed,
		Steps: 30,
	}); err != nil {
		t.Fatal(err)
	}

	cat := categories.Stats(func(entity string) *stats.Sheet {
		if entity == "knight" {
			return sheet
		}
		return nil
	})
	if cat.Name() != "stats" {
		t.Fatalf("Name() = %q, want stats", cat.Name())
	}
	fm := fieldMap(cat.Snapshot("knight"))
	if fm["hp"] != "100" {
		t.Fatalf("hp = %q, want 100", fm["hp"])
	}
	if !strings.Contains(fm["atk"], "17") || !strings.Contains(fm["atk"], "base 12") {
		t.Fatalf("atk = %q, want 17 (base 12)", fm["atk"])
	}
	if fm["modifiers"] != "1" {
		t.Fatalf("modifiers = %q, want 1", fm["modifiers"])
	}
	if !strings.Contains(fm["effect:venom"], "30 steps") {
		t.Fatalf("effect:venom = %q, want 30 steps", fm["effect:venom"])
	}
	if !strings.Contains(fm["tags"], "status.enraged") {
		t.Fatalf("tags = %q, want status.enraged", fm["tags"])
	}
}

func TestPerceptionCategorySnapshotsAndDraws(t *testing.T) {
	var sys ai.PerceptionSystem
	agent := &ai.Perception{
		Self:        1,
		Team:        1,
		Pos:         core.Point{X: 10, Y: 10},
		Facing:      core.Point{X: 1, Y: 0},
		Sight:       ai.SightConfig{Range: 100, HalfAngle: math.Pi / 4},
		Hearing:     ai.HearingConfig{Range: 60},
		ForgetAfter: time.Second,
	}
	sys.Add(agent)
	sys.Step(time.Second/60, []ai.Target{{ID: 2, Team: 2, Pos: core.Point{X: 50, Y: 10}}})

	cat := categories.Perception(func(entity string) *ai.Perception {
		if entity == "guard" {
			return agent
		}
		return nil
	})
	if cat.Name() != "perception" {
		t.Fatalf("Name() = %q, want perception", cat.Name())
	}
	fm := fieldMap(cat.Snapshot("guard"))
	if !strings.Contains(fm["memories"], "1 (1 seen)") {
		t.Fatalf("memories = %q, want 1 (1 seen)", fm["memories"])
	}
	if !strings.Contains(fm["mem:2"], "seen") || !strings.Contains(fm["mem:2"], "sight") {
		t.Fatalf("mem:2 = %q, want seen sight", fm["mem:2"])
	}

	var d core.Drawing
	cat.Draw("guard", &d)
	if len(d.Ops) == 0 {
		t.Fatal("Perception.Draw emitted no ops")
	}
}

func TestPerception3DCategorySnapshots(t *testing.T) {
	var sys perception3d.System
	agent := &perception3d.Perception{
		Self:        1,
		Team:        1,
		Pos:         math3d.Vec3{X: 0, Y: 0, Z: 0},
		Forward:     math3d.Vec3{X: 0, Y: 0, Z: -1},
		Sight:       ai.SightConfig{Range: 50, HalfAngle: math.Pi / 3},
		Hearing:     ai.HearingConfig{Range: 25},
		ForgetAfter: time.Second,
	}
	sys.Add(agent)
	sys.Step(time.Second/60, []perception3d.Target{{ID: 9, Team: 2, Pos: math3d.Vec3{X: 0, Y: 0, Z: -10}}})

	cat := categories.Perception3D(func(entity string) *perception3d.Perception {
		if entity == "sentry" {
			return agent
		}
		return nil
	})
	fm := fieldMap(cat.Snapshot("sentry"))
	if !strings.Contains(fm["memories"], "1 (1 seen)") {
		t.Fatalf("3D memories = %q, want 1 (1 seen)", fm["memories"])
	}
}

func TestNavAgentCategorySnapshotsAndDraws(t *testing.T) {
	mesh := pathfind.BuildNavMesh([][]core.Point{
		{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 100}, {X: 0, Y: 100}},
	})
	agent := pathfind.NewNavAgent(mesh, core.Point{X: 10, Y: 10}, pathfind.NavAgentConfig{MaxSpeed: 60, Radius: 8})
	agent.SetTarget(core.Point{X: 80, Y: 80})
	agent.Step(time.Second / 60)

	cat := categories.NavAgent(func(entity string) *pathfind.NavAgent {
		if entity == "scout" {
			return agent
		}
		return nil
	})
	if cat.Name() != "nav" {
		t.Fatalf("Name() = %q, want nav", cat.Name())
	}
	fm := fieldMap(cat.Snapshot("scout"))
	if fm["state"] != "moving" {
		t.Fatalf("state = %q, want moving", fm["state"])
	}
	if !strings.Contains(fm["target"], "80.0") {
		t.Fatalf("target = %q, want (80.0, 80.0)", fm["target"])
	}
	if fm["path"] == "" {
		t.Fatal("missing path field")
	}

	var d core.Drawing
	cat.Draw("scout", &d)
	if len(d.Ops) == 0 {
		t.Fatal("NavAgent.Draw emitted no ops")
	}
}

func TestNavAgent3DCategorySnapshots(t *testing.T) {
	mesh := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		{
			{X: 0, Y: 0, Z: 0},
			{X: 10, Y: 0, Z: 0},
			{X: 10, Y: 0, Z: 10},
			{X: 0, Y: 0, Z: 10},
		},
	}, 0.01)
	agent := pathfind3d.NewNavAgent(mesh, math3d.Vec3{X: 1, Y: 0, Z: 1}, pathfind3d.NavAgentConfig{MaxSpeed: 5})
	agent.SetTarget(math3d.Vec3{X: 8, Y: 0, Z: 8})
	agent.Step(time.Second / 60)

	cat := categories.NavAgent3D(func(entity string) *pathfind3d.NavAgent {
		if entity == "bot3d" {
			return agent
		}
		return nil
	})
	if cat.Name() != "nav3d" {
		t.Fatalf("Name() = %q, want nav3d", cat.Name())
	}
	fm := fieldMap(cat.Snapshot("bot3d"))
	if fm["state"] != "moving" {
		t.Fatalf("3D nav state = %q, want moving", fm["state"])
	}
}

func TestNilLookupMissingEntitiesAndNilDrawingAreSafe(t *testing.T) {
	ab := categories.Ability(nil)
	st := categories.Stats(nil)
	p2 := categories.Perception(nil)
	p3 := categories.Perception3D(nil)
	n2 := categories.NavAgent(nil)
	n3 := categories.NavAgent3D(nil)

	for _, c := range []gamedebug.Category{ab, st, p2, p3, n2, n3} {
		if c.Name() == "" {
			t.Fatal("category returned empty Name")
		}
		if got := c.Snapshot("missing"); got != nil {
			t.Fatalf("%s.Snapshot with nil lookup = %+v, want nil", c.Name(), got)
		}
	}

	var d core.Drawing
	p2.Draw("missing", nil)
	p2.Draw("missing", &d)
	n2.Draw("missing", nil)
	n2.Draw("missing", &d)
	if len(d.Ops) != 0 {
		t.Fatalf("nil-lookup Draw emitted %d ops, want 0", len(d.Ops))
	}

	// Non-finite Perception position must not emit drawing ops.
	badAgent := &ai.Perception{
		Pos:   core.Point{X: core.Points(math.NaN()), Y: 0},
		Sight: ai.SightConfig{Range: 100, HalfAngle: math.Pi / 4},
	}
	badCat := categories.Perception(func(string) *ai.Perception { return badAgent })
	badCat.Draw("bad", &d)
	if len(d.Ops) != 0 {
		t.Fatalf("non-finite Perception.Draw emitted %d ops, want 0", len(d.Ops))
	}
}
