package assets_test

import (
	"context"
	"errors"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type fakeStepper struct {
	stepsNeeded int
	stepsDone   int
	value       any
	err         error
	closed      *atomic.Bool
}

func (s *fakeStepper) Step(budget time.Duration) bool {
	s.stepsDone++
	return s.stepsDone >= s.stepsNeeded
}

func (s *fakeStepper) Progress() float64 {
	if s.stepsNeeded <= 0 {
		return 1
	}
	return float64(s.stepsDone) / float64(s.stepsNeeded)
}

func (s *fakeStepper) Result() (any, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.value, nil
}

func (s *fakeStepper) Close() error {
	if s.closed != nil {
		s.closed.Store(true)
	}
	return nil
}

func TestGroupAddSteppedSpreadsWorkAndReportsProgress(t *testing.T) {
	var (
		mgr        *assets.Manager
		group      *assets.Group
		progresses []float64
		released   atomic.Bool
		doneCh     = make(chan error, 1)
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		l := &gameloop.Loop{Update: func(time.Duration) {}, Draw: func(float64) {}}
		l.Run(cx)

		mgr = assets.NewManager(cx,
			assets.WithStepBudget(0),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				return []byte("raw:" + uri), nil
			}),
		)
		group = mgr.Group("stepped").AddStepped("tex", "asset:albedo.ktx2", func(_ context.Context, data []byte) (assets.Stepper, error) {
			return &fakeStepper{
				stepsNeeded: 4,
				value:       "loaded:" + string(data),
			}, nil
		}, func(v any) {
			released.Store(true)
		})

		cx.Effect(func() {
			progresses = append(progresses, group.Progress())
		})
		mgr.LoadGroup("stepped", func(err error) { doneCh <- err })
		return core.View{}
	})

	app.WaitUntil(2*time.Second, func() bool { return group.Done() })

	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("LoadGroup error: %v", err)
		}
	default:
		t.Fatal("onDone did not fire")
	}

	got, ok := group.Get("tex")
	if !ok || got != "loaded:raw:asset:albedo.ktx2" {
		t.Fatalf("Get(tex) = %v (%v), want loaded:raw:asset:albedo.ktx2", got, ok)
	}

	// Progress should have intermediate steps between 0 and 1, strictly non-decreasing.
	sawIntermediate := false
	for i := 1; i < len(progresses); i++ {
		if !(progresses[i] >= progresses[i-1]) {
			t.Fatalf("progress went backwards: %v", progresses)
		}
		if progresses[i] > 0 && progresses[i] < 1 {
			sawIntermediate = true
		}
	}
	if !sawIntermediate {
		t.Fatalf("expected intermediate stepped progress values, got %v", progresses)
	}

	group.Release()
	if !released.Load() {
		t.Fatal("release callback was not called on Group.Release")
	}
}

func TestGroupAddSteppedCancelClosesStepperAndPropagatesErrors(t *testing.T) {
	var (
		closed  atomic.Bool
		stepped atomic.Int32
		group   *assets.Group
		errGrp  *assets.Group
		errCh   = make(chan error, 1)
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx,
			assets.WithStepBudget(0),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				return []byte(uri), nil
			}),
		)
		group = mgr.Group("cancel").AddStepped("slow", "asset:slow.ktx2", func(_ context.Context, _ []byte) (assets.Stepper, error) {
			return &fakeStepper{
				stepsNeeded: 500,
				closed:      &closed,
			}, nil
		}, nil)
		cx.Effect(func() {
			if group.Progress() > 0 {
				stepped.Add(1)
			}
		})
		group.Load(nil)

		errGrp = mgr.Group("fail").AddStepped("bad", "asset:bad.ktx2", func(_ context.Context, _ []byte) (assets.Stepper, error) {
			return &fakeStepper{
				stepsNeeded: 2,
				err:         errors.New("transcode failed"),
			}, nil
		}, nil)
		errGrp.Load(func(err error) { errCh <- err })
		return core.View{}
	})

	app.WaitUntil(2*time.Second, func() bool { return stepped.Load() > 0 })
	group.Release()
	app.WaitUntil(2*time.Second, func() bool { return closed.Load() })

	app.WaitUntil(2*time.Second, func() bool { return errGrp.Err() != nil })
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected error from failing stepped loader")
		}
	default:
		t.Fatal("error callback did not fire")
	}
}

type nanProgressStepper struct {
	steps int
}

func (s *nanProgressStepper) Step(time.Duration) bool {
	s.steps++
	return s.steps >= 3
}

func (s *nanProgressStepper) Progress() float64 { return math.NaN() }
func (s *nanProgressStepper) Result() (any, error) {
	return "ok", nil
}

func TestGroupAddSteppedReloadAndEdgeCases(t *testing.T) {
	var (
		mgr       *assets.Manager
		group     *assets.Group
		nanGrp    *assets.Group
		version   atomic.Int32
		returnNil atomic.Bool
		released  []string
	)
	version.Store(1)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithStepBudget(0),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				if version.Load() == 1 {
					return []byte("v1:" + uri), nil
				}
				return []byte("v2:" + uri), nil
			}),
		)
		group = mgr.Group("reload").AddStepped("tex", "asset:albedo.ktx2", func(_ context.Context, data []byte) (assets.Stepper, error) {
			// Verify SteppedLoader runs on the engine goroutine by touching cx.
			_ = cx.Env().PixelRatio()
			if returnNil.Load() {
				return nil, nil
			}
			return &fakeStepper{
				stepsNeeded: 2,
				value:       "val:" + string(data),
			}, nil
		}, func(v any) {
			if s, ok := v.(string); ok {
				released = append(released, s)
			}
		})
		group.Load(nil)

		nanGrp = mgr.Group("nan").AddStepped("nan", "asset:nan.ktx2", func(_ context.Context, _ []byte) (assets.Stepper, error) {
			return &nanProgressStepper{}, nil
		}, nil)
		nanGrp.Load(nil)
		return core.View{}
	})

	app.WaitUntil(2*time.Second, func() bool { return group.Done() && nanGrp.Done() })
	if math.IsNaN(nanGrp.Progress()) || nanGrp.Progress() != 1 {
		t.Fatalf("nanGrp.Progress() = %v, want 1", nanGrp.Progress())
	}

	version.Store(2)
	var reloadErr error
	app.Post(func() {
		_, reloadErr = mgr.ReloadGroup(context.Background(), "reload")
	})
	app.Settle()
	if reloadErr != nil {
		t.Fatalf("ReloadGroup error: %v", reloadErr)
	}
	got, ok := group.Get("tex")
	if !ok || got != "val:v2:asset:albedo.ktx2" {
		t.Fatalf("after reload Get(tex) = %v (%v), want val:v2:asset:albedo.ktx2", got, ok)
	}
	if len(released) != 1 || released[0] != "val:v1:asset:albedo.ktx2" {
		t.Fatalf("released = %v, want [val:v1:asset:albedo.ktx2]", released)
	}

	// Returning a nil stepper during reload must fail and keep the previous value intact.
	returnNil.Store(true)
	app.Post(func() {
		_, reloadErr = mgr.ReloadGroup(context.Background(), "reload")
	})
	app.Settle()
	if reloadErr == nil {
		t.Fatal("expected error when SteppedLoader returns nil stepper during ReloadGroup")
	}
	got, ok = group.Get("tex")
	if !ok || got != "val:v2:asset:albedo.ktx2" {
		t.Fatalf("after failed reload Get(tex) = %v (%v), want previous value kept", got, ok)
	}
}
