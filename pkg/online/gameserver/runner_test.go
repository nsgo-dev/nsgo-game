package gameserver_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
)

func TestRunnerCrashFromRuntimeMatchWaitsForOnStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixedTick := make(chan struct{}, 1)
		fixedStopped := make(chan struct{})
		r := &gameserver.Runner{
			Matches: []*gameserver.Match{{Update: func(time.Duration) {
				select {
				case fixedTick <- struct{}{}:
				default:
				}
			}, OnStop: func() { close(fixedStopped) }}},
			OnPanic: func(gameserver.Panic) gameserver.PanicAction { return gameserver.Crash },
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan any, 1)
		go func() {
			defer func() { done <- recover() }()
			_ = r.Run(ctx)
		}()
		<-fixedTick
		inOnStop := make(chan struct{})
		finishOnStop := make(chan struct{})
		r.Start(&gameserver.Match{
			Update: func(time.Duration) { panic("runtime match crash") },
			OnStop: func() {
				close(inOnStop)
				<-finishOnStop
			},
		})
		<-inOnStop
		<-fixedStopped
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("Run returned before the runtime match's OnStop finished")
		default:
		}
		close(finishOnStop)
		if p := <-done; p != "runtime match crash" {
			t.Fatalf("Run panic = %v", p)
		}
	})
}

func TestRunnerRejectsDuplicateInitialMatchBeforeStartingAnything(t *testing.T) {
	stopped := make(chan struct{}, 1)
	m := &gameserver.Match{Update: func(time.Duration) {
		t.Error("a rejected or canceled Run ticked")
	}, OnStop: func() {
		stopped <- struct{}{}
	}}
	r := &gameserver.Runner{Matches: []*gameserver.Match{m, m}}
	if err := r.Run(context.Background()); err == nil {
		t.Fatal("Run accepted the same match twice")
	}
	if m.Name != "" || len(stopped) != 0 {
		t.Fatalf("rejected Run prepared or started the match: name %q, %d stops", m.Name, len(stopped))
	}
	r.Matches = []*gameserver.Match{m}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.Run(ctx); err != nil {
		t.Fatalf("Run with one initial match: %v", err)
	}
	if len(stopped) != 1 {
		t.Fatalf("OnStop called %d times, want 1", len(stopped))
	}
}

func TestRunnerPreparesInitialMatchesBeforeCallbacks(t *testing.T) {
	update := func(time.Duration) {}
	second := &gameserver.Match{Update: update}
	first := &gameserver.Match{Update: update, OnStop: func() {
		if second.Name != "match_1" {
			t.Errorf("second match name = %q, want match_1 before any callback", second.Name)
		}
	}}
	r := &gameserver.Runner{Matches: []*gameserver.Match{first, second}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.Run(ctx); err != nil {
		t.Fatal(err)
	}
}
