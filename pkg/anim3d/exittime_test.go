package anim3d_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
)

const exitStep = 100 * time.Millisecond

// stepUntil calls Update(exitStep) n times and returns the state after each step.
func stepUntil(sm *anim3d.StateMachine, n int) []string {
	out := make([]string, n)
	for i := range n {
		sm.Update(exitStep)
		out[i] = sm.CurrentState()
	}
	return out
}

func TestExitTimeLeavesWithoutParameterChange(t *testing.T) {
	sm := anim3d.NewStateMachine("attack")
	sm.AddState(anim3d.State{Name: "attack", Clip: jointOnlyClip(1, false)})
	sm.AddState(anim3d.State{Name: "locomotion", Clip: jointOnlyClip(0, true)})
	sm.AddTransition(anim3d.Transition{From: "attack", To: "locomotion", ExitTime: 0.9, BlendDuration: 100 * time.Millisecond})

	states := stepUntil(sm, 9)
	for i, s := range states[:8] {
		if s != "attack" {
			t.Fatalf("step %d state = %q, want attack before 90%% of the clip", i+1, s)
		}
	}
	if states[8] != "locomotion" {
		t.Fatalf("state after 90%% of the clip = %q, want locomotion", states[8])
	}
	if !sm.IsBlending() || sm.PreviousState() != "attack" || sm.BlendProgress() != 0 {
		t.Fatalf("crossfade = blending %v from %q at %v, want a fresh crossfade from attack", sm.IsBlending(), sm.PreviousState(), sm.BlendProgress())
	}
	if got := sm.NormalizedTime(); got != 0 {
		t.Fatalf("NormalizedTime after entering locomotion = %v, want 0", got)
	}
}

func TestExitTimeWithWhenOpensWindow(t *testing.T) {
	build := func(combo *bool) *anim3d.StateMachine {
		sm := anim3d.NewStateMachine("attack1")
		sm.AddState(anim3d.State{Name: "attack1", Clip: jointOnlyClip(1, false)})
		sm.AddState(anim3d.State{Name: "attack2", Clip: jointOnlyClip(2, false)})
		sm.AddState(anim3d.State{Name: "locomotion", Clip: jointOnlyClip(0, true)})
		sm.AddTransition(anim3d.Transition{From: "attack1", To: "attack2", ExitTime: 0.6, When: func() bool { return *combo }})
		sm.AddTransition(anim3d.Transition{From: "attack1", To: "locomotion", ExitTime: 1})
		return sm
	}

	t.Run("EarlyInputWaitsForWindow", func(t *testing.T) {
		combo := true
		sm := build(&combo)
		states := stepUntil(sm, 6)
		for i, s := range states[:5] {
			if s != "attack1" {
				t.Fatalf("step %d state = %q, want attack1 until the window opens at 0.6", i+1, s)
			}
		}
		if states[5] != "attack2" {
			t.Fatalf("state at 0.6 = %q, want attack2", states[5])
		}
	})

	t.Run("InputInsideWindow", func(t *testing.T) {
		combo := false
		sm := build(&combo)
		stepUntil(sm, 7)
		if got := sm.CurrentState(); got != "attack1" {
			t.Fatalf("state at 0.7 without input = %q, want attack1", got)
		}
		combo = true
		sm.Update(exitStep)
		if got := sm.CurrentState(); got != "attack2" {
			t.Fatalf("state after input at 0.7 = %q, want attack2", got)
		}
	})

	t.Run("NoInputReturnsAtEnd", func(t *testing.T) {
		combo := false
		sm := build(&combo)
		states := stepUntil(sm, 10)
		if states[8] != "attack1" || states[9] != "locomotion" {
			t.Fatalf("states = %v, want attack1 until the clip ends and then locomotion", states)
		}
	})
}

func TestExitTimeAboveOneCountsLoops(t *testing.T) {
	sm := anim3d.NewStateMachine("idle")
	sm.AddState(anim3d.State{Name: "idle", Clip: jointOnlyClip(0, true)})
	sm.AddState(anim3d.State{Name: "fidget", Clip: jointOnlyClip(1, false)})
	sm.AddTransition(anim3d.Transition{From: "idle", To: "fidget", ExitTime: 2.5})

	states := stepUntil(sm, 25)
	if states[23] != "idle" || states[24] != "fidget" {
		t.Fatalf("states at 2.4 and 2.5 loops = %q, %q, want idle then fidget", states[23], states[24])
	}
}

func TestTransitionWithoutWhenOrExitTimeIsTravelOnly(t *testing.T) {
	sm := anim3d.NewStateMachine("idle")
	sm.AddState(anim3d.State{Name: "idle", Clip: jointOnlyClip(0, false)})
	sm.AddState(anim3d.State{Name: "run", Clip: jointOnlyClip(1, true)})
	sm.AddTransition(anim3d.Transition{From: "idle", To: "run"})
	stepUntil(sm, 30)
	if got := sm.CurrentState(); got != "idle" {
		t.Fatalf("Update followed a transition with neither When nor ExitTime to %q", got)
	}
	if !sm.Travel("run") || sm.CurrentState() != "run" {
		t.Fatalf("Travel did not follow the transition, state = %q", sm.CurrentState())
	}
}

func TestNormalizedTimeAcrossPoseSources(t *testing.T) {
	clip := makeFootCycleClip("walk", 2*time.Second, 0, 0, 0)
	for _, tc := range []struct {
		name  string
		state anim3d.State
		want  float32
	}{
		{"LoopingClip", anim3d.State{Clip: jointOnlyClip(0, true)}, 1.5},
		{"ReverseClip", anim3d.State{Clip: jointOnlyClip(0, false), Speed: -1}, 1.5},
		{"DoubleSpeed", anim3d.State{Clip: jointOnlyClip(0, true), Speed: 2}, 3},
		{"Blend1D", anim3d.State{Blend1D: anim3d.NewBlendSpace1D(anim3d.BlendSample1D{Clip: clip})}, 0.75},
		{"Blend2D", anim3d.State{Blend2D: anim3d.NewBlendSpace2D(anim3d.BlendSample2D{Clip: clip})}, 0.75},
		{"TimeScaledSeek", anim3d.State{Sampler: anim3d.NewTimeScale(anim3d.NewTimeSeek(jointOnlyClip(0, true)), 0.5)}, 0.75},
		{"CustomSampler", anim3d.State{Sampler: anim3d.NewTimeScale(constSampler{}, 1)}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := tc.state
			st.Name = "s"
			sm := anim3d.NewStateMachine("s")
			sm.AddState(st)
			stepUntil(sm, 15)
			if got := sm.NormalizedTime(); !near(got, tc.want) {
				t.Fatalf("NormalizedTime after 1.5s = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNormalizedTimeRestartsOnReentry(t *testing.T) {
	sm := anim3d.NewStateMachine("attack")
	sm.AddState(anim3d.State{Name: "attack", Clip: jointOnlyClip(1, false)})
	sm.AddState(anim3d.State{Name: "locomotion", Clip: jointOnlyClip(0, true)})
	sm.AddTransition(anim3d.Transition{From: "attack", To: "locomotion", ExitTime: 0.5})
	stepUntil(sm, 3)
	sm.Restart("attack", 0)
	if got := sm.NormalizedTime(); got != 0 {
		t.Fatalf("NormalizedTime after Restart = %v, want 0", got)
	}
	states := stepUntil(sm, 5)
	if states[3] != "attack" || states[4] != "locomotion" {
		t.Fatalf("states after Restart = %v, want a full 0.5 of attack again", states)
	}
}

type constSampler struct{}

func (constSampler) Update(time.Duration) anim3d.Pose { return anim3d.NewPose(2) }
func (constSampler) Pose() anim3d.Pose                { return anim3d.NewPose(2) }

func TestGraphExitTimeTransitions(t *testing.T) {
	const graphYAML = `type: animgraph
version: 1
model: models/hero.glb
params:
  - name: attack
    type: trigger
root:
  layers:
    - name: base
      machine:
        entry: attack1
        states:
          - name: locomotion
            clip: Idle
          - name: attack1
            clip: Slash
            loop: false
          - name: attack2
            clip: Slash
            loop: false
            timeScale:
              scale: 2
        transitions:
          - from: attack1
            to: attack2
            when: attack
            exitTime: 0.6
          - from: attack1
            to: locomotion
            exitTime: 0.9
            xfade: 0.1
          - from: attack2
            to: locomotion
            exitTime: 0.9
`
	load := func(t *testing.T) *anim3d.Graph {
		t.Helper()
		g, err := anim3d.ParseGraph([]byte(graphYAML), buildHeroGraphDoc())
		if err != nil {
			t.Fatalf("ParseGraph: %v", err)
		}
		return g
	}
	// Slash lasts 0.5s, so each 50ms step plays 0.1 of it.
	const step = 50 * time.Millisecond

	t.Run("ReturnsAfterNinetyPercent", func(t *testing.T) {
		g := load(t)
		for i := 1; i <= 9; i++ {
			g.Update(step)
			want := "attack1"
			if i == 9 {
				want = "locomotion"
			}
			if got := g.CurrentState(); got != want {
				t.Fatalf("state after %d steps = %q, want %q", i, got, want)
			}
		}
	})

	t.Run("ComboOnlyInsideWindow", func(t *testing.T) {
		g := load(t)
		g.Trigger("attack")
		g.Update(step)
		for range 5 {
			g.Update(step)
		}
		if got := g.CurrentState(); got != "attack1" {
			t.Fatalf("a trigger before the window moved to %q, want attack1", got)
		}
		g.Trigger("attack")
		g.Update(step)
		if got := g.CurrentState(); got != "attack2" {
			t.Fatalf("a trigger inside the window left state %q, want attack2", got)
		}
		// attack2 plays at timeScale 2 from the step that entered it, so it is at 0.8 after three more steps and passes 0.9 on the fourth.
		states := make([]string, 4)
		for i := range states {
			g.Update(step)
			states[i] = g.CurrentState()
		}
		if states[2] != "attack2" || states[3] != "locomotion" {
			t.Fatalf("states after the combo = %v, want attack2 until 0.9 at double speed, then locomotion", states)
		}
	})
}
