package ai_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"go.yaml.in/yaml/v3"
)

func roundTripStateTreeYAML(t *testing.T, snap ai.StateTreeSnapshot) ai.StateTreeSnapshot {
	t.Helper()
	b1, err := yaml.Marshal(snap)
	if err != nil {
		t.Fatalf("yaml.Marshal failed: %v", err)
	}
	var decoded ai.StateTreeSnapshot
	if err := yaml.Unmarshal(b1, &decoded); err != nil {
		t.Fatalf("yaml.Unmarshal failed: %v", err)
	}
	b2, err := yaml.Marshal(decoded)
	if err != nil {
		t.Fatalf("second yaml.Marshal failed: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("YAML round-trip changed bytes:\n--- first ---\n%s\n--- second ---\n%s", b1, b2)
	}
	return decoded
}

func roundTripStateTreeJSON(t *testing.T, snap ai.StateTreeSnapshot) ai.StateTreeSnapshot {
	t.Helper()
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	var decoded ai.StateTreeSnapshot
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	return decoded
}

// bossRig wires testdata/statetree/boss.statetree.yaml with controllable deterministic tasks.
type bossRig struct {
	st          *ai.StateTree
	bb          *ai.Blackboard
	rng         *random.Stream
	slamTicks   int
	moveOutcome ai.Status
	summonFail  bool
	tauntTicks  int
	tauntResets int
	log         []string
}

func newBossRig(t *testing.T, seed uint64) *bossRig {
	t.Helper()
	data, err := os.ReadFile("testdata/statetree/boss.statetree.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := ai.ParseStateTreeWith(data, "testdata/statetree/boss.statetree.yaml")
	if err != nil {
		t.Fatal(err)
	}

	r := &bossRig{
		bb:          ai.NewBlackboard(),
		rng:         random.New(seed),
		slamTicks:   2,
		moveOutcome: ai.StatusSuccess,
	}

	bind := ai.BTBindings{
		Blackboard: r.bb,
		Stream:     r.rng,
		Actions: map[string]func(ai.BTNodeContext) (ai.Node, error){
			"watch": func(ctx ai.BTNodeContext) (ai.Node, error) {
				return ai.Action(func(time.Duration) ai.Status {
					r.log = append(r.log, "watch")
					return ai.StatusRunning
				}), nil
			},
			"taunt": func(ctx ai.BTNodeContext) (ai.Node, error) {
				line, _ := ctx.Params.String("line")
				return &stateTreeTrackNode{
					kind: "taunt",
					onTick: func(steps int) ai.Status {
						r.tauntTicks++
						r.log = append(r.log, fmt.Sprintf("taunt:%s:%d", line, steps))
						return ai.StatusRunning
					},
					onReset: func() {
						r.tauntResets++
					},
				}, nil
			},
			"slam": func(ctx ai.BTNodeContext) (ai.Node, error) {
				dmg, _ := ctx.Params.Int("damage")
				return &stateTreeTrackNode{
					kind: "slam",
					onTick: func(steps int) ai.Status {
						r.log = append(r.log, fmt.Sprintf("slam:%d:%d", dmg, steps))
						if steps >= r.slamTicks {
							return ai.StatusSuccess
						}
						return ai.StatusRunning
					},
				}, nil
			},
			"wait": func(ctx ai.BTNodeContext) (ai.Node, error) {
				secs, _ := ctx.Params.Float("seconds")
				return ai.Wait(time.Duration(secs * float64(time.Second))), nil
			},
			"move_to_cover": func(ctx ai.BTNodeContext) (ai.Node, error) {
				return ai.Action(func(time.Duration) ai.Status {
					r.log = append(r.log, "move_to_cover")
					return r.moveOutcome
				}), nil
			},
			"fireball": func(ctx ai.BTNodeContext) (ai.Node, error) {
				return &stateTreeTrackNode{
					kind: "fireball",
					onTick: func(steps int) ai.Status {
						r.log = append(r.log, fmt.Sprintf("fireball:%d", steps))
						if steps >= 2 {
							return ai.StatusSuccess
						}
						return ai.StatusRunning
					},
				}, nil
			},
			"summon_minions": func(ctx ai.BTNodeContext) (ai.Node, error) {
				count, _ := ctx.Params.Int("count")
				return ai.Action(func(time.Duration) ai.Status {
					r.log = append(r.log, fmt.Sprintf("summon:%d", count))
					if r.summonFail {
						return ai.StatusFailure
					}
					return ai.StatusRunning
				}), nil
			},
		},
	}

	st, err := ai.BuildStateTree(doc, bind)
	if err != nil {
		t.Fatalf("BuildStateTree(boss) failed: %v", err)
	}
	r.st = st
	return r
}

type stateTreeTrackNode struct {
	kind    string
	steps   int
	onTick  func(steps int) ai.Status
	onReset func()
}

func (n *stateTreeTrackNode) Tick(time.Duration) ai.Status {
	n.steps++
	st := n.onTick(n.steps)
	if st != ai.StatusRunning {
		n.steps = 0
	}
	return st
}

func (n *stateTreeTrackNode) Reset() {
	n.steps = 0
	if n.onReset != nil {
		n.onReset()
	}
}

func (n *stateTreeTrackNode) SnapshotKind() string { return n.kind }
func (n *stateTreeTrackNode) SnapshotState() (any, error) {
	return map[string]any{"steps": n.steps}, nil
}
func (n *stateTreeTrackNode) RestoreState(state any) error {
	m, ok := state.(map[string]any)
	if !ok {
		return fmt.Errorf("stateTreeTrackNode: want map, got %T", state)
	}
	switch v := m["steps"].(type) {
	case int:
		n.steps = v
	case float64:
		n.steps = int(v)
	default:
		return fmt.Errorf("stateTreeTrackNode: invalid steps %T", m["steps"])
	}
	return nil
}

func TestStateTreeBossLifecycle(t *testing.T) {
	const dt = 500 * time.Millisecond
	r := newBossRig(t, 42)

	// Verify blackboard defaults were seeded from boss.statetree.yaml.
	if hp, ok := r.bb.Int("hp"); !ok || hp != 100 {
		t.Fatalf("seeded hp = (%d, %v), want (100, true)", hp, ok)
	}
	if vis, ok := r.bb.Bool("player_visible"); !ok || vis {
		t.Fatalf("seeded player_visible = (%v, %v), want (false, true)", vis, ok)
	}
	if r.st.Name() != "boss" {
		t.Fatalf("Name() = %q, want boss", r.st.Name())
	}
	if r.st.Status() != ai.StatusRunning || len(r.st.ActiveStates()) != 0 {
		t.Fatalf("before first tick: status=%v active=%v", r.st.Status(), r.st.ActiveStates())
	}

	// Tick 1: enters idle and runs watch.
	if got := r.st.Tick(dt); got != ai.StatusRunning {
		t.Fatalf("tick 1 status = %v, want Running", got)
	}
	if got := r.st.ActiveStates(); !slices.Equal(got, []string{"idle"}) {
		t.Fatalf("tick 1 active = %v, want [idle]", got)
	}

	// Tick 2: player_visible becomes true -> transitions to phase_one -> selects attack.
	r.bb.SetBool("player_visible", true)
	if got := r.st.Tick(dt); got != ai.StatusRunning {
		t.Fatalf("tick 2 status = %v, want Running", got)
	}
	if got := r.st.ActiveStates(); !slices.Equal(got, []string{"phase_one", "attack"}) {
		t.Fatalf("tick 2 active = %v, want [phase_one attack]", got)
	}
	tauntResetsOnEntry := r.tauntResets

	// Tick 3: attack runs slam(1/2) + wait(0.5s/1.5s), both running; taunt runs(1).
	r.st.Tick(dt)
	if got := r.st.ActiveStates(); !slices.Equal(got, []string{"phase_one", "attack"}) {
		t.Fatalf("tick 3 active = %v, want [phase_one attack]", got)
	}

	// Tick 4: slam finishes (2/2) while wait is still at 1.0s/1.5s -> completeWhen: any completes attack -> transitions to reposition.
	// Shared ancestor phase_one must retain its running taunt task without resetting it!
	r.st.Tick(dt)
	if got := r.st.ActiveStates(); !slices.Equal(got, []string{"phase_one", "reposition"}) {
		t.Fatalf("tick 4 active = %v, want [phase_one reposition]", got)
	}
	if r.tauntResets != tauntResetsOnEntry {
		t.Fatalf("shared ancestor phase_one was unexpectedly reset (%d -> %d)", tauntResetsOnEntry, r.tauntResets)
	}

	// Tick 5: reposition's move_to_cover succeeds -> transitions to phase_one/attack (restart: true).
	// phase_one is a strict ancestor of target phase_one/attack, so taunt is still retained!
	r.moveOutcome = ai.StatusSuccess
	r.st.Tick(dt)
	if got := r.st.ActiveStates(); !slices.Equal(got, []string{"phase_one", "attack"}) {
		t.Fatalf("tick 5 active = %v, want [phase_one attack]", got)
	}
	if r.tauntResets != tauntResetsOnEntry {
		t.Fatalf("phase_one was reset on sibling target phase_one/attack (%d -> %d)", tauntResetsOnEntry, r.tauntResets)
	}
	// Verify taunt kept incrementing across attack -> reposition -> attack (steps 1, 2, 3).
	if !slices.Contains(r.log, "taunt:come_closer:3") {
		t.Fatalf("taunt did not retain progress across child transitions: log=%v", r.log)
	}

	// Test delay: 2 on reposition failure -> move back to reposition, then fail.
	r.slamTicks = 1
	r.st.Tick(dt) // slam succeeds in 1 tick -> reposition
	if got := r.st.ActiveStates(); !slices.Equal(got, []string{"phase_one", "reposition"}) {
		t.Fatalf("expected reposition, got %v", got)
	}
	r.moveOutcome = ai.StatusFailure
	r.st.Tick(dt) // move_to_cover fails -> arms delay: 2 (remaining=2)
	if got := r.st.ActiveStates(); !slices.Equal(got, []string{"phase_one", "reposition"}) {
		t.Fatalf("delay tick 0 active = %v, want [phase_one reposition]", got)
	}
	r.st.Tick(dt) // remaining 2 -> 1
	if got := r.st.ActiveStates(); !slices.Equal(got, []string{"phase_one", "reposition"}) {
		t.Fatalf("delay tick 1 active = %v, want [phase_one reposition]", got)
	}
	r.st.Tick(dt) // remaining 1 -> 0 -> executes transition to attack!
	if got := r.st.ActiveStates(); !slices.Equal(got, []string{"phase_one", "attack"}) {
		t.Fatalf("delay tick 2 active = %v, want [phase_one attack]", got)
	}

	// Test delay cancellation on state exit + priority resolution:
	// Move back to reposition, fail to arm delay: 2, then both hp <= 50 (priority 10 -> phase_two) AND player_fled (priority 0 -> idle) fire together!
	r.st.Tick(dt) // attack -> reposition
	r.st.Tick(dt) // move_to_cover fails -> arms delay: 2
	r.bb.SetInt("hp", 50)
	r.st.SendEvent("player_fled")
	r.st.Tick(dt) // priority 10 (phase_two) beats priority 0 (idle) and cancels reposition's delay!
	active := r.st.ActiveStates()
	if len(active) != 2 || active[0] != "phase_two" || (active[1] != "fireball" && active[1] != "summon") {
		t.Fatalf("expected [phase_two fireball|summon], got %v", active)
	}
	// Step several ticks to confirm the cancelled reposition delay never resurfaces and phase_two cycles/terminates cleanly.
	r.summonFail = true
	var finalStatus ai.Status
	for range 20 {
		finalStatus = r.st.Tick(dt)
		if finalStatus != ai.StatusRunning {
			break
		}
	}
	if finalStatus != ai.StatusFailure {
		t.Fatalf("expected summon failure to end tree with StatusFailure, got %v (active=%v)", finalStatus, r.st.ActiveStates())
	}
	if r.st.Status() != ai.StatusFailure || len(r.st.ActiveStates()) != 0 {
		t.Fatalf("after fail: status=%v active=%v", r.st.Status(), r.st.ActiveStates())
	}
	// Ticking a terminated tree keeps returning its terminal status until Reset().
	if got := r.st.Tick(dt); got != ai.StatusFailure {
		t.Fatalf("subsequent tick on failed tree = %v, want Failure", got)
	}
	// Reset restarts cleanly.
	r.bb.SetInt("hp", 100)
	r.bb.SetBool("player_visible", false)
	r.st.Reset()
	if r.st.Status() != ai.StatusRunning || len(r.st.ActiveStates()) != 0 {
		t.Fatalf("after Reset: status=%v active=%v", r.st.Status(), r.st.ActiveStates())
	}
	if got := r.st.Tick(dt); got != ai.StatusRunning || !slices.Equal(r.st.ActiveStates(), []string{"idle"}) {
		t.Fatalf("after Reset + Tick: status=%v active=%v", got, r.st.ActiveStates())
	}
}

func TestStateTreeCompleteWhenAllAndAny(t *testing.T) {
	const yamlAll = `version: 1
states:
  - id: work
    completeWhen: all
    tasks:
      - action: fast
      - action: slow
    transitions:
      - trigger: succeeded
        to: succeed
      - trigger: failed
        to: fail
`
	build := func(docYAML string, fastRes, slowRes []ai.Status) (*ai.StateTree, *int, *int) {
		doc, err := ai.ParseStateTree([]byte(docYAML))
		if err != nil {
			t.Fatal(err)
		}
		fastCalls, slowCalls := 0, 0
		st, err := ai.BuildStateTree(doc, ai.BTBindings{
			Actions: map[string]func(ai.BTNodeContext) (ai.Node, error){
				"fast": func(ai.BTNodeContext) (ai.Node, error) {
					return ai.Action(func(time.Duration) ai.Status {
						idx := min(fastCalls, len(fastRes)-1)
						fastCalls++
						return fastRes[idx]
					}), nil
				},
				"slow": func(ai.BTNodeContext) (ai.Node, error) {
					return ai.Action(func(time.Duration) ai.Status {
						idx := min(slowCalls, len(slowRes)-1)
						slowCalls++
						return slowRes[idx]
					}), nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return st, &fastCalls, &slowCalls
	}

	// completeWhen: all waits until both succeed, without re-ticking the already-finished task.
	st, fastCalls, slowCalls := build(yamlAll, []ai.Status{ai.StatusSuccess}, []ai.Status{ai.StatusRunning, ai.StatusSuccess})
	if got := st.Tick(time.Millisecond); got != ai.StatusRunning {
		t.Fatalf("tick 1 = %v, want Running", got)
	}
	if got := st.Tick(time.Millisecond); got != ai.StatusSuccess {
		t.Fatalf("tick 2 = %v, want Success", got)
	}
	if *fastCalls != 1 || *slowCalls != 2 {
		t.Fatalf("calls = (fast=%d, slow=%d), want (1, 2)", *fastCalls, *slowCalls)
	}

	// completeWhen: all fails immediately when any task fails.
	stFail, _, _ := build(yamlAll, []ai.Status{ai.StatusFailure}, []ai.Status{ai.StatusRunning, ai.StatusRunning})
	if got := stFail.Tick(time.Millisecond); got != ai.StatusFailure {
		t.Fatalf("all-fail tick 1 = %v, want Failure", got)
	}

	// completeWhen: any completes immediately when the first task finishes.
	yamlAny := strings.Replace(yamlAll, "completeWhen: all", "completeWhen: any", 1)
	stAny, _, _ := build(yamlAny, []ai.Status{ai.StatusSuccess}, []ai.Status{ai.StatusRunning, ai.StatusRunning})
	if got := stAny.Tick(time.Millisecond); got != ai.StatusSuccess {
		t.Fatalf("any-succeed tick 1 = %v, want Success", got)
	}
}

func TestStateTreeSelectionModesAndEnterConditions(t *testing.T) {
	const src = `version: 1
blackboard:
  - key: branch
    type: string
    default: none
states:
  - id: gated
    enter:
      - key: branch
        op: eq
        value: gated
    children:
      - id: sub_a
        enter:
          - key: allow_a
            op: eq
            value: true
      - id: sub_b
  - id: manual
    select: none
    transitions:
      - trigger: event
        event: go_child
        to: manual_child
    children:
      - id: manual_child
        transitions:
          - trigger: event
            event: back
            to: parent
  - id: fallback
`
	doc, err := ai.ParseStateTree([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	bb := ai.NewBlackboard()
	st, err := ai.BuildStateTree(doc, ai.BTBindings{Blackboard: bb})
	if err != nil {
		t.Fatal(err)
	}

	// Root selection skips gated (branch != "gated") and enters manual without auto-entering manual_child (select: none).
	st.Tick(time.Millisecond)
	if got := st.ActiveStates(); !slices.Equal(got, []string{"manual"}) {
		t.Fatalf("initial active = %v, want [manual]", got)
	}

	// Explicit event enters manual_child; event back targets parent -> exits manual_child and stays in manual.
	st.SendEvent("go_child")
	st.Tick(time.Millisecond)
	if got := st.ActiveStates(); !slices.Equal(got, []string{"manual", "manual_child"}) {
		t.Fatalf("after go_child = %v, want [manual manual_child]", got)
	}
	st.SendEvent("back")
	st.Tick(time.Millisecond)
	if got := st.ActiveStates(); !slices.Equal(got, []string{"manual"}) {
		t.Fatalf("after back = %v, want [manual]", got)
	}

	// Now enable gated with allow_a unset -> selects sub_b.
	bb.SetString("branch", "gated")
	st.Reset()
	st.Tick(time.Millisecond)
	if got := st.ActiveStates(); !slices.Equal(got, []string{"gated", "sub_b"}) {
		t.Fatalf("gated active = %v, want [gated sub_b]", got)
	}
	// Enable allow_a -> selects sub_a (first in file order).
	bb.SetBool("allow_a", true)
	st.Reset()
	st.Tick(time.Millisecond)
	if got := st.ActiveStates(); !slices.Equal(got, []string{"gated", "sub_a"}) {
		t.Fatalf("gated allow_a active = %v, want [gated sub_a]", got)
	}
}

func TestStateTreeRandomSelectDeterminismAndNilStream(t *testing.T) {
	const src = `version: 1
states:
  - id: hub
    select: random
    children:
      - id: a
        transitions:
          - trigger: event
            event: next_pick
            to: hub
            restart: true
      - id: b
        transitions:
          - trigger: event
            event: next_pick
            to: hub
            restart: true
      - id: c
        transitions:
          - trigger: event
            event: next_pick
            to: hub
            restart: true
`
	doc, err := ai.ParseStateTree([]byte(src))
	if err != nil {
		t.Fatal(err)
	}

	run := func(stream *random.Stream) []string {
		st, err := ai.BuildStateTree(doc, ai.BTBindings{Stream: stream})
		if err != nil {
			t.Fatal(err)
		}
		var picks []string
		for range 12 {
			st.Tick(time.Millisecond)
			picks = append(picks, st.ActiveStates()[1])
			st.SendEvent("next_pick")
		}
		return picks
	}

	p1 := run(random.New(99))
	p2 := run(random.New(99))
	if !slices.Equal(p1, p2) {
		t.Fatalf("same seed diverged: %v vs %v", p1, p2)
	}
	if len(slices.Compact(slices.Clone(p1))) < 2 {
		t.Fatalf("expected random stream to visit multiple children, got %v", p1)
	}

	// Nil stream deterministically picks the first eligible child every time.
	pNil := run(nil)
	for i, id := range pNil {
		if id != "a" {
			t.Fatalf("nil stream pick[%d] = %q, want a", i, id)
		}
	}
}

func TestStateTreeTransitionPriorityDepthFileOrderAndControlTargets(t *testing.T) {
	const src = `version: 1
states:
  - id: root_a
    transitions:
      - trigger: event
        event: tie_depth
        to: root_b
      - trigger: event
        event: parent_wins
        to: root_b
        priority: 5
    children:
      - id: step_one
        transitions:
          - trigger: event
            event: tie_depth
            to: next
          - trigger: event
            event: parent_wins
            to: next
            priority: 1
          - trigger: event
            event: file_order
            to: next
          - trigger: event
            event: file_order
            to: fail
      - id: step_two
        transitions:
          - trigger: event
            event: finish
            to: succeed
          - trigger: event
            event: no_next
            to: next
  - id: root_b
    transitions:
      - trigger: event
        event: go_root
        to: parent
`
	doc, err := ai.ParseStateTree([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	newTree := func() *ai.StateTree {
		st, err := ai.BuildStateTree(doc, ai.BTBindings{})
		if err != nil {
			t.Fatal(err)
		}
		st.Tick(time.Millisecond)
		return st
	}

	// Equal priority: deepest active state (step_one -> next = step_two) beats parent (root_a -> root_b).
	st1 := newTree()
	st1.SendEvent("tie_depth")
	st1.Tick(time.Millisecond)
	if got := st1.ActiveStates(); !slices.Equal(got, []string{"root_a", "step_two"}) {
		t.Fatalf("tie_depth active = %v, want [root_a step_two]", got)
	}
	// to: next on last sibling is unresolvable (no-op), tree stays in step_two.
	st1.SendEvent("no_next")
	st1.Tick(time.Millisecond)
	if got := st1.ActiveStates(); !slices.Equal(got, []string{"root_a", "step_two"}) {
		t.Fatalf("no_next active = %v, want [root_a step_two]", got)
	}
	// to: succeed terminates with StatusSuccess.
	if got := func() ai.Status { st1.SendEvent("finish"); return st1.Tick(time.Millisecond) }(); got != ai.StatusSuccess {
		t.Fatalf("finish status = %v, want Success", got)
	}

	// Higher priority on parent beats deeper child.
	st2 := newTree()
	st2.SendEvent("parent_wins")
	st2.Tick(time.Millisecond)
	if got := st2.ActiveStates(); !slices.Equal(got, []string{"root_b"}) {
		t.Fatalf("parent_wins active = %v, want [root_b]", got)
	}
	// to: parent from root state re-selects root states from top (root_a/step_one).
	st2.SendEvent("go_root")
	st2.Tick(time.Millisecond)
	if got := st2.ActiveStates(); !slices.Equal(got, []string{"root_a", "step_one"}) {
		t.Fatalf("go_root active = %v, want [root_a step_one]", got)
	}

	// Same priority & same state: file order breaks ties (next beats fail).
	st3 := newTree()
	st3.SendEvent("file_order")
	if got := st3.Tick(time.Millisecond); got != ai.StatusRunning || !slices.Equal(st3.ActiveStates(), []string{"root_a", "step_two"}) {
		t.Fatalf("file_order = (%v, %v), want (Running, [root_a step_two])", got, st3.ActiveStates())
	}
}

func TestStateTreeRestartVsRetention(t *testing.T) {
	const src = `version: 1
states:
  - id: combat
    tasks:
      - action: aura
    transitions:
      - trigger: event
        event: keep_self
        to: combat/strike
        restart: false
      - trigger: event
        event: restart_leaf
        to: combat/strike
        restart: true
      - trigger: event
        event: restart_parent
        to: combat
        restart: true
    children:
      - id: strike
        tasks:
          - action: swing
`
	doc, err := ai.ParseStateTree([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	auraSteps, swingSteps := 0, 0
	st, err := ai.BuildStateTree(doc, ai.BTBindings{
		Actions: map[string]func(ai.BTNodeContext) (ai.Node, error){
			"aura": func(ai.BTNodeContext) (ai.Node, error) {
				return &stateTreeTrackNode{
					kind: "aura",
					onTick: func(steps int) ai.Status {
						auraSteps = steps
						return ai.StatusRunning
					},
				}, nil
			},
			"swing": func(ai.BTNodeContext) (ai.Node, error) {
				return &stateTreeTrackNode{
					kind: "swing",
					onTick: func(steps int) ai.Status {
						swingSteps = steps
						return ai.StatusRunning
					},
				}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	st.Tick(time.Millisecond) // aura=1, swing=1
	st.SendEvent("keep_self")
	st.Tick(time.Millisecond) // aura=2, swing=2; keep_self keeps both
	st.Tick(time.Millisecond) // aura=3, swing=3
	if auraSteps != 3 || swingSteps != 3 {
		t.Fatalf("after keep_self: aura=%d swing=%d, want (3, 3)", auraSteps, swingSteps)
	}

	st.SendEvent("restart_leaf")
	st.Tick(time.Millisecond) // aura=4, swing=4 -> resets swing, keeps aura
	st.Tick(time.Millisecond) // aura=5, swing=1
	if auraSteps != 5 || swingSteps != 1 {
		t.Fatalf("after restart_leaf: aura=%d swing=%d, want (5, 1)", auraSteps, swingSteps)
	}

	st.SendEvent("restart_parent")
	st.Tick(time.Millisecond) // aura=6, swing=2 -> resets both combat and strike
	st.Tick(time.Millisecond) // aura=1, swing=1
	if auraSteps != 1 || swingSteps != 1 {
		t.Fatalf("after restart_parent: aura=%d swing=%d, want (1, 1)", auraSteps, swingSteps)
	}
}

func TestStateTreeCooldownTaskAdvancesWhileInactive(t *testing.T) {
	const src = `version: 1
states:
  - id: burst
    tasks:
      - action: cooled_shot
    transitions:
      - trigger: completed
        to: wait_state
  - id: wait_state
    transitions:
      - trigger: event
        event: retry
        to: burst
`
	doc, err := ai.ParseStateTree([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	shots := 0
	st, err := ai.BuildStateTree(doc, ai.BTBindings{
		Actions: map[string]func(ai.BTNodeContext) (ai.Node, error){
			"cooled_shot": func(ai.BTNodeContext) (ai.Node, error) {
				return ai.Cooldown(time.Second, ai.Action(func(time.Duration) ai.Status {
					shots++
					return ai.StatusSuccess
				})), nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Tick 1: enters burst, fires shot #1, enters cooldown (1s), transitions to wait_state.
	st.Tick(500 * time.Millisecond)
	if shots != 1 || !slices.Equal(st.ActiveStates(), []string{"wait_state"}) {
		t.Fatalf("tick 1: shots=%d active=%v", shots, st.ActiveStates())
	}
	// Tick 2 & 3 while inactive in wait_state: 1s elapses on the tree clock.
	st.Tick(500 * time.Millisecond)
	st.SendEvent("retry")
	st.Tick(500 * time.Millisecond) // enters burst
	// Tick 4: cooldown has expired, shot #2 fires!
	st.Tick(500 * time.Millisecond)
	if shots != 2 {
		t.Fatalf("shots = %d, want 2 (cooldown should advance while burst is inactive)", shots)
	}
}

func TestStateTreeSnapshotRestoreParity(t *testing.T) {
	const dt = 500 * time.Millisecond

	// Run a continuous boss rig and a snapshotted/restored boss rig through multi-task progress,
	// pending delay countdowns, queued events, and phase_two random selection.
	cont := newBossRig(t, 777)
	restored := newBossRig(t, 777)

	stepScript := func(r *bossRig, step int) {
		switch step {
		case 1:
			r.bb.SetBool("player_visible", true)
		case 3:
			// Mid-attack (slam 1/2, wait 0.5s/1.5s, taunt 1).
		case 5:
			// Switch move_to_cover to fail so reposition arms delay: 2.
			r.moveOutcome = ai.StatusFailure
		case 7:
			// Queue an event right before tick 7 (while delay has remaining=1).
			r.st.SendEvent("player_fled")
		case 9:
			r.bb.SetInt("hp", 40)
			r.bb.SetBool("player_visible", true)
		case 12:
			r.summonFail = true
		}
	}

	// Capture & restore across multiple tricky checkpoints (YAML and JSON).
	checkpoints := map[int]string{
		3: "yaml", // mid multi-task attack
		6: "json", // mid delay countdown (remaining=2)
		7: "yaml", // with queued event before tick
		9: "json", // mid phase_two random selection
	}

	for step := 1; step <= 18; step++ {
		stepScript(cont, step)
		stepScript(restored, step)

		if fmtMode, ok := checkpoints[step]; ok {
			snap, err := restored.st.Snapshot()
			if err != nil {
				t.Fatalf("step %d Snapshot failed: %v", step, err)
			}
			var rtSnap ai.StateTreeSnapshot
			if fmtMode == "yaml" {
				rtSnap = roundTripStateTreeYAML(t, snap)
			} else {
				rtSnap = roundTripStateTreeJSON(t, snap)
			}

			// Rebuild a brand new rig with a different RNG seed and restore both StateTree and RNG + BB state.
			fresh := newBossRig(t, 999999)
			fresh.slamTicks = restored.slamTicks
			fresh.moveOutcome = restored.moveOutcome
			fresh.summonFail = restored.summonFail
			fresh.log = slices.Clone(restored.log)
			// Copy blackboard entries.
			for _, k := range restored.bb.Keys(nil) {
				v, _ := restored.bb.Get(k)
				fresh.bb.Set(k, v)
			}
			fresh.rng.SetState(restored.rng.State())

			if err := fresh.st.Restore(rtSnap); err != nil {
				t.Fatalf("step %d Restore (%s) failed: %v", step, fmtMode, err)
			}
			restored = fresh
		}

		cStatus := cont.st.Tick(dt)
		rStatus := restored.st.Tick(dt)
		if cStatus != rStatus {
			t.Fatalf("step %d status mismatch: cont=%v restored=%v", step, cStatus, rStatus)
		}
		if !slices.Equal(cont.st.ActiveStates(), restored.st.ActiveStates()) {
			t.Fatalf("step %d active mismatch: cont=%v restored=%v", step, cont.st.ActiveStates(), restored.st.ActiveStates())
		}
		if !slices.Equal(cont.log, restored.log) {
			t.Fatalf("step %d log mismatch:\ncont:     %v\nrestored: %v", step, cont.log, restored.log)
		}
	}
}

func TestStateTreeRestoreRejectsInvalidSnapshotsAtomically(t *testing.T) {
	r := newBossRig(t, 123)
	r.bb.SetBool("player_visible", true)
	r.st.Tick(500 * time.Millisecond) // Tick 1: idle -> transitions to [phase_one, attack]
	r.st.Tick(500 * time.Millisecond) // Tick 2: slam step 1/2, wait 0.5s
	if !slices.Equal(r.st.ActiveStates(), []string{"phase_one", "attack"}) {
		t.Fatalf("setup active = %v, want [phase_one attack]", r.st.ActiveStates())
	}

	baseSnap, err := r.st.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	mutate := func(fn func(*ai.StateTreeSnapshot)) ai.StateTreeSnapshot {
		cp := roundTripStateTreeYAML(t, baseSnap)
		fn(&cp)
		return cp
	}

	bad := []struct {
		name string
		snap ai.StateTreeSnapshot
	}{
		{"wrong version", mutate(func(s *ai.StateTreeSnapshot) { s.Version = 99 })},
		{"unstarted with active", mutate(func(s *ai.StateTreeSnapshot) { s.Started = false })},
		{"finished with running", mutate(func(s *ai.StateTreeSnapshot) { s.Finished = true; s.Active = nil })},
		{"running with empty active", mutate(func(s *ai.StateTreeSnapshot) { s.Active = nil })},
		{"wrong state count", mutate(func(s *ai.StateTreeSnapshot) { s.States = s.States[:1] })},
		{"mismatched state id", mutate(func(s *ai.StateTreeSnapshot) { s.States[0].ID = "other" })},
		{"mismatched task action", mutate(func(s *ai.StateTreeSnapshot) { s.States[0].Tasks[0].Action = "wrong" })},
		{"non-root first active", mutate(func(s *ai.StateTreeSnapshot) { s.Active = s.Active[1:] })},
		{"broken parent link", mutate(func(s *ai.StateTreeSnapshot) {
			s.Active[1].ID = "fireball"
			s.Active[1].TaskStatuses = []ai.Status{ai.StatusRunning}
		})},
		{"wrong taskStatuses len", mutate(func(s *ai.StateTreeSnapshot) { s.Active[1].TaskStatuses = []ai.Status{ai.StatusRunning} })},
		{"completed without result", mutate(func(s *ai.StateTreeSnapshot) { s.Active[1].Completed = true; s.Active[1].Result = nil })},
		{"pending on inactive state", mutate(func(s *ai.StateTreeSnapshot) {
			s.Pending = []ai.PendingTransitionSnapshot{{State: "reposition", Transition: 1, Remaining: 1}}
		})},
		{"pending on non-delayed transition", mutate(func(s *ai.StateTreeSnapshot) {
			s.Pending = []ai.PendingTransitionSnapshot{{State: "phase_one", Transition: 0, Remaining: 1}}
		})},
		{"corrupt task node snapshot", mutate(func(s *ai.StateTreeSnapshot) {
			s.States[2].Tasks[1].Node.Nodes[0].Elapsed = -time.Second
		})},
		{"rollback earlier custom task when later task fails restore", mutate(func(s *ai.StateTreeSnapshot) {
			s.States[1].Tasks[0].Node.Nodes[0].State = map[string]any{"steps": 99}
			s.States[2].Tasks[1].Node.Nodes[0].Elapsed = -time.Second
		})},
		{"truncated active chain at auto-selecting parent", mutate(func(s *ai.StateTreeSnapshot) {
			s.Active = s.Active[:1]
		})},
		{"incomplete state with failed task", mutate(func(s *ai.StateTreeSnapshot) {
			s.Active[1].TaskStatuses = []ai.Status{ai.StatusFailure, ai.StatusRunning}
		})},
		{"incomplete completeWhen=any state with succeeded task", mutate(func(s *ai.StateTreeSnapshot) {
			s.Active[1].TaskStatuses = []ai.Status{ai.StatusSuccess, ai.StatusRunning}
		})},
		{"incomplete state with zero running tasks", mutate(func(s *ai.StateTreeSnapshot) {
			s.Active[1].TaskStatuses = []ai.Status{ai.StatusSuccess, ai.StatusSuccess}
		})},
		{"completed success state with failed task", mutate(func(s *ai.StateTreeSnapshot) {
			res := ai.StatusSuccess
			s.Active[1].Completed = true
			s.Active[1].Result = &res
			s.Active[1].TaskStatuses = []ai.Status{ai.StatusFailure, ai.StatusSuccess}
		})},
		{"completed failure state with zero failed tasks", mutate(func(s *ai.StateTreeSnapshot) {
			res := ai.StatusFailure
			s.Active[1].Completed = true
			s.Active[1].Result = &res
			s.Active[1].TaskStatuses = []ai.Status{ai.StatusRunning, ai.StatusRunning}
		})},
		{"completed completeWhen=all state with running task", mutate(func(s *ai.StateTreeSnapshot) {
			res := ai.StatusSuccess
			s.Active[0].Completed = true
			s.Active[0].Result = &res
			s.Active[0].TaskStatuses = []ai.Status{ai.StatusRunning}
		})},
		{"finished state tree with queued events", mutate(func(s *ai.StateTreeSnapshot) {
			s.Finished = true
			s.Status = ai.StatusSuccess
			s.Active = nil
			s.Pending = nil
			s.Events = []string{"late_event"}
		})},
		{"empty queued event", mutate(func(s *ai.StateTreeSnapshot) {
			s.Events = []string{""}
		})},
	}

	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			beforeSnap, err := r.st.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			beforeYAML, err := yaml.Marshal(beforeSnap)
			if err != nil {
				t.Fatal(err)
			}
			err = r.st.Restore(tc.snap)
			if !errors.Is(err, ai.ErrInvalidStateTreeSnapshot) {
				t.Fatalf("Restore(%s) error = %v, want ErrInvalidStateTreeSnapshot", tc.name, err)
			}
			afterSnap, err := r.st.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			afterYAML, err := yaml.Marshal(afterSnap)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(beforeYAML, afterYAML) {
				t.Fatalf("Restore(%s) mutated tree state:\n--- before ---\n%s\n--- after ---\n%s", tc.name, beforeYAML, afterYAML)
			}
		})
	}
}

func TestBuildStateTreeErrorsAndFS(t *testing.T) {
	data, err := os.ReadFile("testdata/statetree/boss.statetree.yaml")
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{"ai/boss.statetree.yaml": &fstest.MapFile{Data: data}}

	// BuildStateTreeFS reports missing action cleanly as *loaderr.Error with file name.
	_, err = ai.BuildStateTreeFS(fsys, "ai/boss.statetree.yaml", ai.BTBindings{})
	if err == nil {
		t.Fatal("expected unbound action error")
	}
	le, ok := loaderr.As(err)
	if !ok || le.File != "ai/boss.statetree.yaml" || !strings.Contains(le.Problem, "unbound action") {
		t.Fatalf("unexpected error: %v", err)
	}

	// Missing file in FS.
	if _, err := ai.BuildStateTreeFS(fsys, "ai/missing.statetree.yaml", ai.BTBindings{}); err == nil {
		t.Fatal("expected missing file error")
	}

	// Unbound ${param} in condition.
	docCond, err := ai.ParseStateTree([]byte("version: 1\nstates:\n  - id: s\n    enter:\n      - {key: hp, op: lte, value: '${missing}'}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ai.BuildStateTree(docCond, ai.BTBindings{}); err == nil || !strings.Contains(err.Error(), "unbound parameter") {
		t.Fatalf("expected unbound parameter error in condition, got %v", err)
	}

	// Unbound ${param} in task params.
	docTask, err := ai.ParseStateTree([]byte("version: 1\nstates:\n  - id: s\n    tasks:\n      - action: a\n        params:\n          x: '${missing}'\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ai.BuildStateTree(docTask, ai.BTBindings{
		Actions: map[string]func(ai.BTNodeContext) (ai.Node, error){
			"a": func(ai.BTNodeContext) (ai.Node, error) {
				return ai.Action(func(time.Duration) ai.Status { return ai.StatusSuccess }), nil
			},
		},
	}); err == nil || !strings.Contains(err.Error(), "unbound parameter") {
		t.Fatalf("expected unbound parameter error in task params, got %v", err)
	}

	// Nil and typed-nil action factory returns are both refused.
	docNilAction, err := ai.ParseStateTree([]byte("version: 1\nstates:\n  - id: s\n    tasks:\n      - action: nil_act\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ai.BuildStateTree(docNilAction, ai.BTBindings{
		Actions: map[string]func(ai.BTNodeContext) (ai.Node, error){
			"nil_act": func(ai.BTNodeContext) (ai.Node, error) { return nil, nil },
		},
	}); err == nil || !strings.Contains(err.Error(), "returned nil") {
		t.Fatalf("expected nil node error, got %v", err)
	}
	if _, err := ai.BuildStateTree(docNilAction, ai.BTBindings{
		Actions: map[string]func(ai.BTNodeContext) (ai.Node, error){
			"nil_act": func(ai.BTNodeContext) (ai.Node, error) {
				var typedNil *stateTreeTrackNode
				return typedNil, nil
			},
		},
	}); err == nil || !strings.Contains(err.Error(), "returned nil") {
		t.Fatalf("expected typed-nil node error, got %v", err)
	}

	// StateTree satisfies ai.Node and embeds cleanly inside a BehaviorTree Sequence.
	docSimple, err := ai.ParseStateTree([]byte("version: 1\nstates:\n  - id: done\n    tasks:\n      - action: ping\n    transitions:\n      - {trigger: succeeded, to: succeed}\n"))
	if err != nil {
		t.Fatal(err)
	}
	pinged := 0
	stNode, err := ai.BuildStateTree(docSimple, ai.BTBindings{
		Actions: map[string]func(ai.BTNodeContext) (ai.Node, error){
			"ping": func(ai.BTNodeContext) (ai.Node, error) {
				return ai.Action(func(time.Duration) ai.Status { pinged++; return ai.StatusSuccess }), nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var asNode ai.Node = stNode
	after := 0
	seq := ai.Sequence(asNode, ai.Action(func(time.Duration) ai.Status { after++; return ai.StatusSuccess }))
	if got := seq.Tick(time.Millisecond); got != ai.StatusSuccess || pinged != 1 || after != 1 {
		t.Fatalf("embedded Sequence = (%v, pinged=%d, after=%d)", got, pinged, after)
	}
}

func TestStateTreeInitialRootSelectionFailure(t *testing.T) {
	const src = `version: 1
blackboard:
  - key: ready
    type: bool
    default: false
states:
  - id: main
    enter:
      - key: ready
        op: eq
        value: true
`
	doc, err := ai.ParseStateTree([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	bb := ai.NewBlackboard()
	st, err := ai.BuildStateTree(doc, ai.BTBindings{Blackboard: bb})
	if err != nil {
		t.Fatal(err)
	}

	st.SendEvent("queued_before_start")
	if got := st.Tick(time.Millisecond); got != ai.StatusFailure {
		t.Fatalf("first tick = %v, want Failure", got)
	}
	if st.Status() != ai.StatusFailure || len(st.ActiveStates()) != 0 {
		t.Fatalf("after failed start: status=%v active=%v", st.Status(), st.ActiveStates())
	}
	snap, err := st.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Started || !snap.Finished || snap.Status != ai.StatusFailure || len(snap.Events) != 0 {
		t.Fatalf("snapshot after failed start = %+v", snap)
	}

	// Even if blackboard becomes eligible, terminated tree stays failed until Reset().
	bb.SetBool("ready", true)
	if got := st.Tick(time.Millisecond); got != ai.StatusFailure {
		t.Fatalf("subsequent tick = %v, want Failure", got)
	}

	st.Reset()
	if got := st.Tick(time.Millisecond); got != ai.StatusRunning || !slices.Equal(st.ActiveStates(), []string{"main"}) {
		t.Fatalf("after Reset + Tick: status=%v active=%v", got, st.ActiveStates())
	}
}

func TestStateTreeTransitionCycleAndSelfRestartBoundedPerTick(t *testing.T) {
	// Mutual cycle a <-> b executes at most one transition per Tick.
	const cycleYAML = `version: 1
states:
  - id: a
    tasks:
      - action: instant
    transitions:
      - trigger: completed
        to: b
  - id: b
    tasks:
      - action: instant
    transitions:
      - trigger: completed
        to: a
`
	docCycle, err := ai.ParseStateTree([]byte(cycleYAML))
	if err != nil {
		t.Fatal(err)
	}
	stCycle, err := ai.BuildStateTree(docCycle, ai.BTBindings{
		Actions: map[string]func(ai.BTNodeContext) (ai.Node, error){
			"instant": func(ai.BTNodeContext) (ai.Node, error) {
				return ai.Action(func(time.Duration) ai.Status { return ai.StatusSuccess }), nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	stCycle.Tick(time.Millisecond)
	if got := stCycle.ActiveStates(); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("cycle tick 1 active = %v, want [b]", got)
	}
	stCycle.Tick(time.Millisecond)
	if got := stCycle.ActiveStates(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("cycle tick 2 active = %v, want [a]", got)
	}

	// Always-true condition self-transition with restart: true executes once per Tick and resets task cleanly.
	const selfYAML = `version: 1
blackboard:
  - key: loop
    type: bool
    default: true
states:
  - id: spin
    tasks:
      - action: counter
    transitions:
      - trigger: condition
        conditions:
          - key: loop
            op: eq
            value: true
        to: spin
        restart: true
`
	docSelf, err := ai.ParseStateTree([]byte(selfYAML))
	if err != nil {
		t.Fatal(err)
	}
	var seenSteps []int
	stSelf, err := ai.BuildStateTree(docSelf, ai.BTBindings{
		Actions: map[string]func(ai.BTNodeContext) (ai.Node, error){
			"counter": func(ai.BTNodeContext) (ai.Node, error) {
				return &stateTreeTrackNode{
					kind: "counter",
					onTick: func(steps int) ai.Status {
						seenSteps = append(seenSteps, steps)
						return ai.StatusRunning
					},
				}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		stSelf.Tick(time.Millisecond)
	}
	if !slices.Equal(seenSteps, []int{1, 1, 1}) {
		t.Fatalf("self restart steps = %v, want [1 1 1]", seenSteps)
	}
}

func TestStateTreePendingDelayOnRetainedAncestorSurvivesChildTransition(t *testing.T) {
	const src = `version: 1
states:
  - id: phase
    transitions:
      - trigger: event
        event: arm_exit
        to: done
        delay: 2
    children:
      - id: step_a
        transitions:
          - trigger: event
            event: swap_child
            to: next
      - id: step_b
  - id: done
`
	doc, err := ai.ParseStateTree([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	st, err := ai.BuildStateTree(doc, ai.BTBindings{})
	if err != nil {
		t.Fatal(err)
	}

	st.Tick(time.Millisecond) // enters [phase, step_a]
	// On tick 2: arm delay=2 on retained ancestor phase AND swap child step_a -> step_b immediately.
	st.SendEvent("arm_exit")
	st.SendEvent("swap_child")
	st.Tick(time.Millisecond)
	if got := st.ActiveStates(); !slices.Equal(got, []string{"phase", "step_b"}) {
		t.Fatalf("tick 2 active = %v, want [phase step_b]", got)
	}
	// Tick 3: pending delay on phase decrements 2 -> 1.
	st.Tick(time.Millisecond)
	if got := st.ActiveStates(); !slices.Equal(got, []string{"phase", "step_b"}) {
		t.Fatalf("tick 3 active = %v, want [phase step_b]", got)
	}
	// Tick 4: pending delay decrements 1 -> 0 -> transitions to [done].
	st.Tick(time.Millisecond)
	if got := st.ActiveStates(); !slices.Equal(got, []string{"done"}) {
		t.Fatalf("tick 4 active = %v, want [done]", got)
	}
}

func TestStateTreeCooldownSnapshotRestoreFreshTreeParity(t *testing.T) {
	const src = `version: 1
states:
  - id: burst
    tasks:
      - action: cooled_shot
    transitions:
      - trigger: completed
        to: idle
  - id: idle
    transitions:
      - trigger: event
        event: retry
        to: burst
`
	doc, err := ai.ParseStateTree([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	build := func() (*ai.StateTree, *int) {
		shots := 0
		st, err := ai.BuildStateTree(doc, ai.BTBindings{
			Actions: map[string]func(ai.BTNodeContext) (ai.Node, error){
				"cooled_shot": func(ai.BTNodeContext) (ai.Node, error) {
					return ai.Cooldown(time.Second, ai.Action(func(time.Duration) ai.Status {
						shots++
						return ai.StatusSuccess
					})), nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return st, &shots
	}

	cont, contShots := build()
	// Tick 1: fires shot #1 (cooldown 1s starts at t=500ms -> readyAt=1500ms), exits to idle.
	cont.Tick(500 * time.Millisecond)
	// Tick 2: advances clock by 700ms while inactive in idle (remaining cooldown = 300ms).
	cont.Tick(700 * time.Millisecond)

	snap, err := cont.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	rtSnap := roundTripStateTreeYAML(t, snap)

	// Restore into a brand new StateTree whose internal btClock starts at 0.
	fresh, freshShots := build()
	*freshShots = *contShots
	if err := fresh.Restore(rtSnap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	// Advance both by 200ms (remaining = 100ms) and retry -> shot is still blocked by cooldown (Cooldown returns Failure -> state completes -> back to idle).
	cont.SendEvent("retry")
	fresh.SendEvent("retry")
	cont.Tick(200 * time.Millisecond)
	fresh.Tick(200 * time.Millisecond)
	cont.Tick(50 * time.Millisecond) // still 50ms left on cooldown
	fresh.Tick(50 * time.Millisecond)
	if *contShots != 1 || *freshShots != 1 {
		t.Fatalf("shots before cooldown expiry: cont=%d fresh=%d, want (1, 1)", *contShots, *freshShots)
	}

	// Advance by 100ms -> cooldown expires in both; retry and tick fires shot #2 in lockstep!
	cont.SendEvent("retry")
	fresh.SendEvent("retry")
	cont.Tick(100 * time.Millisecond)
	fresh.Tick(100 * time.Millisecond)
	cont.Tick(50 * time.Millisecond)
	fresh.Tick(50 * time.Millisecond)
	if *contShots != 2 || *freshShots != 2 {
		t.Fatalf("shots after cooldown expiry: cont=%d fresh=%d, want (2, 2)", *contShots, *freshShots)
	}
}

func TestStateTreeUnenterableHighPriorityFallsThroughWithoutConsumingStream(t *testing.T) {
	const srcWithBlocked = `version: 1
blackboard:
  - key: allow_blocked
    type: bool
    default: false
states:
  - id: start
    transitions:
      - trigger: event
        event: go
        to: blocked_random
        priority: 10
      - trigger: event
        event: go
        to: fallback_random
        priority: 0
  - id: blocked_random
    select: random
    children:
      - id: b1
        enter:
          - key: allow_blocked
            op: eq
            value: true
      - id: b2
        enter:
          - key: allow_blocked
            op: eq
            value: true
  - id: fallback_random
    select: random
    children:
      - id: f1
      - id: f2
      - id: f3
`
	const srcFallbackOnly = `version: 1
states:
  - id: start
    transitions:
      - trigger: event
        event: go
        to: fallback_random
  - id: fallback_random
    select: random
    children:
      - id: f1
      - id: f2
      - id: f3
`
	doc1, err := ai.ParseStateTree([]byte(srcWithBlocked))
	if err != nil {
		t.Fatal(err)
	}
	doc2, err := ai.ParseStateTree([]byte(srcFallbackOnly))
	if err != nil {
		t.Fatal(err)
	}
	rng1 := random.New(2026)
	rng2 := random.New(2026)
	st1, err := ai.BuildStateTree(doc1, ai.BTBindings{Stream: rng1})
	if err != nil {
		t.Fatal(err)
	}
	st2, err := ai.BuildStateTree(doc2, ai.BTBindings{Stream: rng2})
	if err != nil {
		t.Fatal(err)
	}

	st1.Tick(time.Millisecond)
	st2.Tick(time.Millisecond)
	st1.SendEvent("go")
	st2.SendEvent("go")
	st1.Tick(time.Millisecond)
	st2.Tick(time.Millisecond)

	if !slices.Equal(st1.ActiveStates(), st2.ActiveStates()) {
		t.Fatalf("active states diverged: %v vs %v", st1.ActiveStates(), st2.ActiveStates())
	}
	if rng1.State() != rng2.State() {
		t.Fatalf("rejected high-priority transition perturbed RNG stream: %+v vs %+v", rng1.State(), rng2.State())
	}
}

func TestStateTreeSendEventInsideTaskFiresSameTick(t *testing.T) {
	const src = `version: 1
states:
  - id: first
    tasks:
      - action: emit_boom
    transitions:
      - trigger: event
        event: boom
        to: second
  - id: second
`
	doc, err := ai.ParseStateTree([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var st *ai.StateTree
	st, err = ai.BuildStateTree(doc, ai.BTBindings{
		Actions: map[string]func(ai.BTNodeContext) (ai.Node, error){
			"emit_boom": func(ai.BTNodeContext) (ai.Node, error) {
				return ai.Action(func(time.Duration) ai.Status {
					st.SendEvent("boom")
					return ai.StatusRunning
				}), nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Tick(time.Millisecond); got != ai.StatusRunning {
		t.Fatalf("tick status = %v, want Running", got)
	}
	if got := st.ActiveStates(); !slices.Equal(got, []string{"second"}) {
		t.Fatalf("active after same-tick SendEvent = %v, want [second]", got)
	}
}

func TestEmbeddedStateTreeInBehaviorTreeSnapshotRestore(t *testing.T) {
	const dt = 500 * time.Millisecond
	buildEmbedded := func(seed uint64) (*ai.BehaviorTree, *bossRig, *int) {
		r := newBossRig(t, seed)
		after := 0
		bt := ai.NewBehaviorTree(ai.Sequence(
			r.st,
			ai.Action(func(time.Duration) ai.Status {
				after++
				return ai.StatusSuccess
			}),
		))
		return bt, r, &after
	}

	contBT, contRig, _ := buildEmbedded(314)
	contRig.bb.SetBool("player_visible", true)
	contBT.Tick(dt) // idle -> [phase_one, attack]
	contBT.Tick(dt) // slam 1/2, wait 0.5s, taunt 1

	snap, err := contBT.Snapshot()
	if err != nil {
		t.Fatalf("BehaviorTree.Snapshot with embedded StateTree failed: %v", err)
	}
	rtYAML := roundTripBTYAML(t, snap)
	rtJSON := roundTripBTJSON(t, snap)

	for _, tc := range []struct {
		name string
		snap ai.BehaviorTreeSnapshot
	}{
		{"yaml", rtYAML},
		{"json", rtJSON},
	} {
		t.Run(tc.name, func(t *testing.T) {
			freshBT, freshRig, _ := buildEmbedded(99999)
			for _, k := range contRig.bb.Keys(nil) {
				v, _ := contRig.bb.Get(k)
				freshRig.bb.Set(k, v)
			}
			freshRig.rng.SetState(contRig.rng.State())
			freshRig.log = slices.Clone(contRig.log)

			if err := freshBT.Restore(tc.snap); err != nil {
				t.Fatalf("Restore (%s) failed: %v", tc.name, err)
			}

			// Step both identically through attack completion -> reposition -> phase_one/attack.
			contCopyBT, contCopyRig, _ := buildEmbedded(314)
			contCopyRig.bb.SetBool("player_visible", true)
			contCopyBT.Tick(dt)
			contCopyBT.Tick(dt)

			for step := range 4 {
				cSt := contCopyBT.Tick(dt)
				fSt := freshBT.Tick(dt)
				if cSt != fSt || !slices.Equal(contCopyRig.st.ActiveStates(), freshRig.st.ActiveStates()) || !slices.Equal(contCopyRig.log, freshRig.log) {
					t.Fatalf("step %d diverged:\ncont=(%v, %v, %v)\nfresh=(%v, %v, %v)",
						step, cSt, contCopyRig.st.ActiveStates(), contCopyRig.log,
						fSt, freshRig.st.ActiveStates(), freshRig.log)
				}
			}
		})
	}

	// Corrupt embedded StateTree snapshot (and missing StateTree payload) fail atomically with ErrInvalidBTSnapshot without mutating outer BT.
	if len(snap.Nodes) < 2 || snap.Nodes[1].Kind != "state_tree" || snap.Nodes[1].StateTree == nil {
		t.Fatalf("unexpected embedded snapshot node: %+v", snap.Nodes)
	}
	beforeYAML, _ := yaml.Marshal(snap)
	for _, tc := range []struct {
		name   string
		mutate func(*ai.BehaviorTreeSnapshot)
	}{
		{"bad embedded version", func(s *ai.BehaviorTreeSnapshot) { s.Nodes[1].StateTree.Version = 999 }},
		{"missing embedded payload", func(s *ai.BehaviorTreeSnapshot) { s.Nodes[1].StateTree = nil }},
	} {
		badSnap := roundTripBTYAML(t, snap)
		tc.mutate(&badSnap)
		if err := contBT.Restore(badSnap); !errors.Is(err, ai.ErrInvalidBTSnapshot) {
			t.Fatalf("%s: expected ErrInvalidBTSnapshot, got %v", tc.name, err)
		}
		afterSnap, err := contBT.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		afterYAML, _ := yaml.Marshal(afterSnap)
		if !bytes.Equal(beforeYAML, afterYAML) {
			t.Fatalf("%s: failed embedded Restore mutated BehaviorTree:\n--- before ---\n%s\n--- after ---\n%s", tc.name, beforeYAML, afterYAML)
		}
	}
}
