package entities_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

func TestSchedulerProcessModesAndOrder(t *testing.T) {
	s := entities.NewScheduler()
	var ran []string
	record := func(name string) func(*entities.World, time.Duration) {
		return func(*entities.World, time.Duration) { ran = append(ran, name) }
	}

	if err := s.AddSystem("hud", record("hud"), entities.Mode(entities.ProcessAlways), entities.After("pause_menu")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSystem("physics", record("physics")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSystem("pause_menu", record("pause_menu"), entities.Mode(entities.ProcessWhenPaused), entities.After("physics")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSystem("camera_shake", record("camera_shake"), entities.Mode(entities.ProcessAlways), entities.Before("physics")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSystem("ai", record("ai"), entities.Mode(entities.ProcessPausable), entities.After("physics")); err != nil {
		t.Fatal(err)
	}

	wantOrder := []string{"camera_shake", "physics", "pause_menu", "hud", "ai"}
	if got := s.Order(); !slices.Equal(got, wantOrder) {
		t.Fatalf("Order() = %v, want %v", got, wantOrder)
	}

	w := entities.NewWorld()
	if err := s.Step(w, time.Second/60); err != nil {
		t.Fatal(err)
	}
	wantStep := []string{"camera_shake", "physics", "hud", "ai"}
	if !slices.Equal(ran, wantStep) {
		t.Fatalf("Step ran %v, want %v", ran, wantStep)
	}

	ran = ran[:0]
	if err := s.StepPaused(w, time.Second/60); err != nil {
		t.Fatal(err)
	}
	wantPaused := []string{"camera_shake", "pause_menu", "hud"}
	if !slices.Equal(ran, wantPaused) {
		t.Fatalf("StepPaused ran %v, want %v", ran, wantPaused)
	}

	// ProcessMode.String covers every mode.
	if entities.ProcessPausable.String() != "pausable" ||
		entities.ProcessWhenPaused.String() != "when_paused" ||
		entities.ProcessAlways.String() != "always" {
		t.Fatalf("unexpected String(): %q %q %q", entities.ProcessPausable, entities.ProcessWhenPaused, entities.ProcessAlways)
	}
}

func TestSchedulerInvalidProcessModeRejected(t *testing.T) {
	s := entities.NewScheduler()
	err := s.AddSystem("bad", func(*entities.World, time.Duration) {}, entities.Mode(entities.ProcessMode(99)))
	if !errors.Is(err, entities.ErrInvalidProcessMode) {
		t.Fatalf("AddSystem invalid mode err = %v, want ErrInvalidProcessMode", err)
	}
	if s.HasSystem("bad") {
		t.Fatal("invalid system was registered")
	}
}

func TestSchedulerEnableDisableKeepsOrderAndSkipsCondition(t *testing.T) {
	s := entities.NewScheduler()
	var ran []string
	condEvaluated := 0

	_ = s.AddSystem("input", func(*entities.World, time.Duration) { ran = append(ran, "input") })
	_ = s.AddSystem("move", func(*entities.World, time.Duration) { ran = append(ran, "move") },
		entities.After("input"),
		entities.RunIf(func(*entities.World) bool {
			condEvaluated++
			return true
		}),
	)
	_ = s.AddSystem("render", func(*entities.World, time.Duration) { ran = append(ran, "render") }, entities.After("move"))

	if !s.Enabled("move") || s.Enabled("missing") || s.Enabled("") {
		t.Fatalf("Enabled checks failed: move=%v missing=%v empty=%v", s.Enabled("move"), s.Enabled("missing"), s.Enabled(""))
	}
	var nilSched *entities.Scheduler
	if nilSched.Enabled("move") {
		t.Fatal("nil Scheduler.Enabled returned true")
	}
	if err := nilSched.SetEnabled("move", false); !errors.Is(err, entities.ErrUnknownSystem) {
		t.Fatalf("nil SetEnabled err = %v, want ErrUnknownSystem", err)
	}
	if err := s.SetEnabled("", false); !errors.Is(err, entities.ErrEmptySystemName) {
		t.Fatalf("SetEnabled(\"\") err = %v, want ErrEmptySystemName", err)
	}
	if err := s.SetEnabled("missing", false); !errors.Is(err, entities.ErrUnknownSystem) {
		t.Fatalf("SetEnabled(\"missing\") err = %v, want ErrUnknownSystem", err)
	}

	if err := s.SetEnabled("move", false); err != nil {
		t.Fatal(err)
	}
	if s.Enabled("move") {
		t.Fatal("move still enabled after SetEnabled(false)")
	}
	if got := s.String(); got != "input -> move -> render" {
		t.Fatalf("Order changed while disabled: %q", got)
	}

	w := entities.NewWorld()
	if err := s.Step(w, time.Second/60); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ran, []string{"input", "render"}) {
		t.Fatalf("ran = %v, want [input render]", ran)
	}
	if condEvaluated != 0 {
		t.Fatalf("disabled system evaluated RunIf %d times, want 0", condEvaluated)
	}

	if err := s.SetEnabled("move", true); err != nil {
		t.Fatal(err)
	}
	ran = ran[:0]
	if err := s.Step(w, time.Second/60); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ran, []string{"input", "move", "render"}) || condEvaluated != 1 {
		t.Fatalf("after re-enable: ran=%v condEvaluated=%d, want [input move render] and 1", ran, condEvaluated)
	}
}

func TestSchedulerEnableDisableDuringStep(t *testing.T) {
	t.Run("step", func(t *testing.T) {
		s := entities.NewScheduler()
		var ran []string
		disableLater := true

		_ = s.AddSystem("controller", func(*entities.World, time.Duration) {
			ran = append(ran, "controller")
			if disableLater {
				_ = s.SetEnabled("later", false)
				_ = s.SetEnabled("woken", true)
			} else {
				_ = s.SetEnabled("later", true)
				_ = s.SetEnabled("woken", false)
			}
		})
		_ = s.AddSystem("later", func(*entities.World, time.Duration) {
			ran = append(ran, "later")
		}, entities.After("controller"))
		_ = s.AddSystem("woken", func(*entities.World, time.Duration) {
			ran = append(ran, "woken")
			// Disabling itself takes effect on the next step.
			_ = s.SetEnabled("woken", false)
		}, entities.After("later"))

		if err := s.SetEnabled("woken", false); err != nil {
			t.Fatal(err)
		}

		w := entities.NewWorld()
		if err := s.Step(w, time.Second/60); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(ran, []string{"controller", "woken"}) {
			t.Fatalf("step 1 ran = %v, want [controller woken]", ran)
		}
		if s.Enabled("woken") {
			t.Fatal("self-disabled system remained enabled")
		}

		disableLater = false
		ran = ran[:0]
		if err := s.Step(w, time.Second/60); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(ran, []string{"controller", "later"}) {
			t.Fatalf("step 2 ran = %v, want [controller later]", ran)
		}
	})

	t.Run("step_paused", func(t *testing.T) {
		s := entities.NewScheduler()
		var ran []string
		_ = s.AddSystem("pause_input", func(*entities.World, time.Duration) {
			ran = append(ran, "pause_input")
			_ = s.SetEnabled("pause_fx", false)
			_ = s.SetEnabled("pause_hint", true)
		}, entities.Mode(entities.ProcessWhenPaused))
		_ = s.AddSystem("pause_fx", func(*entities.World, time.Duration) {
			ran = append(ran, "pause_fx")
		}, entities.Mode(entities.ProcessAlways), entities.After("pause_input"))
		_ = s.AddSystem("pause_hint", func(*entities.World, time.Duration) {
			ran = append(ran, "pause_hint")
		}, entities.Mode(entities.ProcessWhenPaused), entities.After("pause_fx"))

		_ = s.SetEnabled("pause_hint", false)

		w := entities.NewWorld()
		if err := s.StepPaused(w, time.Second/60); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(ran, []string{"pause_input", "pause_hint"}) {
			t.Fatalf("StepPaused ran = %v, want [pause_input pause_hint]", ran)
		}
	})
}

func TestSchedulerStepPausedFlushesDeferredCommands(t *testing.T) {
	type tag struct{ V int }

	w := entities.NewWorld()
	s := entities.NewScheduler()
	var spawned entities.Entity
	seenMidStep := false

	_ = s.AddSystem("spawn_ui", func(w *entities.World, _ time.Duration) {
		cmds := w.Commands()
		spawned = cmds.Spawn(nil)
		entities.SetLater(cmds, spawned, tag{V: 7})
	}, entities.Mode(entities.ProcessWhenPaused), entities.FlushAfter())

	_ = s.AddSystem("inspect_ui", func(w *entities.World, _ time.Duration) {
		if v, ok := entities.Get[tag](w, spawned); ok && v.V == 7 {
			seenMidStep = true
		}
	}, entities.Mode(entities.ProcessAlways), entities.After("spawn_ui"))

	if err := s.StepPaused(w, time.Second/60); err != nil {
		t.Fatal(err)
	}
	if !seenMidStep || !w.Alive(spawned) {
		t.Fatalf("seenMidStep=%v alive=%v, want true, true", seenMidStep, w.Alive(spawned))
	}
}

func TestSchedulerStepAndStepPausedZeroAllocations(t *testing.T) {
	w := entities.NewWorld()
	s := entities.NewScheduler()
	var count int
	_ = s.AddSystem("pausable", func(*entities.World, time.Duration) { count++ })
	_ = s.AddSystem("when_paused", func(*entities.World, time.Duration) { count++ }, entities.Mode(entities.ProcessWhenPaused), entities.After("pausable"))
	_ = s.AddSystem("always", func(*entities.World, time.Duration) { count++ }, entities.Mode(entities.ProcessAlways), entities.After("when_paused"))
	_ = s.AddSystem("off", func(*entities.World, time.Duration) { count++ }, entities.Mode(entities.ProcessAlways), entities.After("always"))
	_ = s.SetEnabled("off", false)
	if err := s.Build(); err != nil {
		t.Fatal(err)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		_ = s.Step(w, time.Second/60)
	}); allocs != 0 {
		t.Fatalf("Step allocated %v times, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		_ = s.StepPaused(w, time.Second/60)
	}); allocs != 0 {
		t.Fatalf("StepPaused allocated %v times, want 0", allocs)
	}
	if count == 0 {
		t.Fatal("expected systems to execute")
	}
}
