package ai_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

func TestSmartObjectBTActionsFindClaimUseAndRelease(t *testing.T) {
	reg := ai.NewSmartObjects()
	reg.Register(ai.SmartObject{
		ID: "bench_far", X: 80, Y: 0, Tags: []string{"activity.rest"},
		Slots: []ai.SmartSlot{{ID: "s1", Tags: []string{"activity.rest.sit"}, Behavior: "sit"}},
	})
	reg.Register(ai.SmartObject{
		ID: "bench_near", X: 20, Y: 0, Tags: []string{"activity.rest"},
		Slots: []ai.SmartSlot{{ID: "s1", X: -4, Y: 0, Facing: 1.5, Tags: []string{"activity.rest.sit"}, Behavior: "sit"}},
	})

	bb := ai.NewBlackboard()
	bb.Set(ai.SmartBBAgentPosKey, ai.BBVec2(math2d.V2(10, 0)))

	ticks := 0
	tree := ai.Sequence(
		ai.FindSmartObjectAction(reg, bb, ai.FindSmartObjectConfig{
			Radius:  100,
			Query:   ai.SmartQuery{Tags: []string{"activity.rest"}},
			Nearest: true,
		}),
		ai.ClaimSlotAction(reg, bb, "npc1", ai.ClaimSlotConfig{}),
		ai.UseSlotAction(reg, bb, "npc1", ai.UseSlotConfig{
			Handlers: map[string]ai.SmartBehaviorFunc{
				"sit": func(dt time.Duration, obj ai.SmartObject, slot ai.SmartSlot) ai.Status {
					ticks++
					if ticks < 2 {
						return ai.StatusRunning
					}
					return ai.StatusSuccess
				},
			},
		}),
	)

	if st := tree.Tick(16 * time.Millisecond); st != ai.StatusRunning {
		t.Fatalf("tick 1 = %v, want Running", st)
	}
	// Must have picked bench_near and claimed it.
	if objID, ok := bb.Get(ai.SmartBBObjectKey); !ok || objID.String != "bench_near" {
		t.Fatalf("chosen object = %+v, want bench_near", objID)
	}
	if !reg.Use(ai.SmartClaim{ObjectID: "bench_near", SlotID: "s1", Agent: "npc1"}) {
		t.Fatal("npc1 does not hold claimed slot while Running")
	}
	if st := tree.Tick(16 * time.Millisecond); st != ai.StatusSuccess {
		t.Fatalf("tick 2 = %v, want Success", st)
	}
	// Slot must be released upon completion.
	if reg.Use(ai.SmartClaim{ObjectID: "bench_near", SlotID: "s1", Agent: "npc1"}) {
		t.Fatal("claim was not released after UseSlotAction completed")
	}
}

func TestSmartObjectBTUseSlotDisableAndResetRelease(t *testing.T) {
	reg := ai.NewSmartObjects()
	reg.Register(ai.SmartObject{
		ID: "anvil", X: 0, Y: 0,
		Slots: []ai.SmartSlot{{ID: "front", Behavior: "craft"}},
	})
	bb := ai.NewBlackboard()
	bb.Set(ai.SmartBBObjectKey, ai.BBString("anvil"))
	bb.Set(ai.SmartBBSlotKey, ai.BBString("front"))

	// 1. Preempting (Reset) releases the held claim automatically.
	use := ai.UseSlotAction(reg, bb, "smith", ai.UseSlotConfig{Duration: time.Second})
	claim, ok := reg.Claim("smith", "anvil", "front")
	if !ok {
		t.Fatal("claim failed")
	}
	if st := use.Tick(100 * time.Millisecond); st != ai.StatusRunning {
		t.Fatalf("use tick = %v, want Running", st)
	}
	use.Reset()
	if reg.Use(claim) {
		t.Fatal("Reset did not release active smart-object claim")
	}

	// 2. Disabling the object mid-use causes UseSlotAction to fail cleanly.
	_, ok = reg.Claim("smith", "anvil", "front")
	if !ok {
		t.Fatal("re-claim failed")
	}
	if st := use.Tick(100 * time.Millisecond); st != ai.StatusRunning {
		t.Fatalf("use tick 2 = %v, want Running", st)
	}
	reg.Disable("anvil")
	if st := use.Tick(100 * time.Millisecond); st != ai.StatusFailure {
		t.Fatalf("use tick after Disable = %v, want Failure", st)
	}
}

func TestSmartObjectBTYAMLIntegration(t *testing.T) {
	reg := ai.NewSmartObjects()
	reg.Register(ai.SmartObject{
		ID: "bench", X: 32, Y: 16, Tags: []string{"activity.rest"},
		Slots: []ai.SmartSlot{
			{ID: "left", X: -8, Y: 0, Tags: []string{"activity.rest.sit"}, Behavior: "sit"},
		},
	})

	yamlSrc := []byte(`version: 1
name: rest_on_bench
root:
  type: sequence
  children:
    - type: action
      action: find_smart_object
      params:
        radius: 64
        all: "activity.rest, activity.rest.sit"
        nearest: true
    - type: action
      action: claim_slot
      params:
        lease: "5s"
    - type: action
      action: use_slot
      params:
        duration: "50ms"
`)
	doc, err := ai.ParseBehaviorTree(yamlSrc)
	if err != nil {
		t.Fatalf("ParseBehaviorTree: %v", err)
	}
	bb := ai.NewBlackboard()
	bb.Set(ai.SmartBBAgentPosKey, ai.BBVec2(math2d.V2(20, 16)))

	tree, err := ai.BuildBehaviorTree(doc, ai.BTBindings{
		Blackboard: bb,
		Actions:    ai.SmartObjectActions(reg, "villager", nil),
	})
	if err != nil {
		t.Fatalf("BuildBehaviorTree: %v", err)
	}

	if st := tree.Tick(20 * time.Millisecond); st != ai.StatusRunning {
		t.Fatalf("tick 1 = %v, want Running", st)
	}
	if !reg.Use(ai.SmartClaim{ObjectID: "bench", SlotID: "left", Agent: "villager"}) {
		t.Fatal("villager should hold bench/left while running")
	}
	if st := tree.Tick(40 * time.Millisecond); st != ai.StatusSuccess {
		t.Fatalf("tick 2 = %v, want Success", st)
	}
	if reg.Use(ai.SmartClaim{ObjectID: "bench", SlotID: "left", Agent: "villager"}) {
		t.Fatal("villager claim should be released after duration completes")
	}
}
