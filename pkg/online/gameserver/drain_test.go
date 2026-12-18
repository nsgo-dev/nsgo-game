package gameserver_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

type fakeDrainTransport struct {
	mu            sync.Mutex
	peers         []netplay.PeerID
	draining      bool
	drainReason   string
	drainRetry    time.Duration
	kicked        []kickedPeer
	kickErr       map[netplay.PeerID]error
	closed        bool
	closeErr      error
	onSetDraining func()
	onKick        func(peer netplay.PeerID, reason string)
	onClose       func()
}

type kickedPeer struct {
	peer   netplay.PeerID
	reason string
}

func (f *fakeDrainTransport) SetDraining(reason string, retryAfter time.Duration) {
	if f.onSetDraining != nil {
		f.onSetDraining()
	}
	f.mu.Lock()
	f.draining = true
	f.drainReason = reason
	f.drainRetry = retryAfter
	f.mu.Unlock()
}

func (f *fakeDrainTransport) Peers() []netplay.PeerID {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.peers)
}

func (f *fakeDrainTransport) Kick(peer netplay.PeerID, reason string) error {
	if f.onKick != nil {
		f.onKick(peer, reason)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kicked = append(f.kicked, kickedPeer{peer: peer, reason: reason})
	if err, ok := f.kickErr[peer]; ok {
		return err
	}
	if i := slices.Index(f.peers, peer); i >= 0 {
		f.peers = slices.Delete(f.peers, i, i+1)
	}
	return nil
}

func (f *fakeDrainTransport) Close() error {
	if f.onClose != nil {
		f.onClose()
	}
	f.mu.Lock()
	f.closed = true
	err := f.closeErr
	f.mu.Unlock()
	return err
}

func probeStatus(h *gameserver.Health, path string) int {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code
}

type stepRecord struct {
	step gameserver.DrainStep
	took time.Duration
	err  error
}

var allDrainSteps = []gameserver.DrainStep{
	gameserver.DrainStepNotReady,
	gameserver.DrainStepRefuseSessions,
	gameserver.DrainStepNotice,
	gameserver.DrainStepWaitRooms,
	gameserver.DrainStepCancelRunner,
	gameserver.DrainStepKickPeers,
	gameserver.DrainStepCloseTransports,
}

func TestDrainStepOrderReadyzBeforeRefusalsAndRoomsFinishBeforeDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		health := gameserver.NewHealth(func() bool { return true }, nil)
		if got := probeStatus(health, "/readyz"); got != http.StatusOK {
			t.Fatalf("initial /readyz = %d, want 200", got)
		}

		rooms := gameserver.NewRooms()
		r1, err := rooms.Create(4, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rooms.Join(r1.ID(), 10); err != nil {
			t.Fatal(err)
		}
		if err := r1.Start(); err != nil {
			t.Fatal(err)
		}
		r2, err := rooms.Create(4, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rooms.Join(r2.ID(), 20); err != nil {
			t.Fatal(err)
		}

		var events []string
		var readyAtRefuse, healthAtRefuse int
		tx := &fakeDrainTransport{
			peers: []netplay.PeerID{10, 20},
			onSetDraining: func() {
				readyAtRefuse = probeStatus(health, "/readyz")
				healthAtRefuse = probeStatus(health, "/healthz")
				events = append(events, "refuse")
			},
			onKick: func(peer netplay.PeerID, reason string) {
				events = append(events, "kick")
			},
			onClose: func() {
				events = append(events, "close")
			},
		}

		var noticeRemaining time.Duration
		var steps []stepRecord
		drain := &gameserver.Drain{
			Health:     health,
			Transports: []gameserver.DrainTransport{tx},
			Rooms:      rooms,
			Deadline:   10 * time.Second,
			Notice: func(remaining time.Duration) {
				noticeRemaining = remaining
				events = append(events, "notice")
				time.Sleep(500 * time.Millisecond)
			},
			OnStep: func(step gameserver.DrainStep, took time.Duration, err error) {
				steps = append(steps, stepRecord{step: step, took: took, err: err})
			},
		}

		// End r1 at 2s and empty r2 at 4s (measured from start of Drain.Run).
		go func() {
			time.Sleep(2 * time.Second)
			r1.End()
			time.Sleep(2 * time.Second)
			rooms.Leave(r2.ID(), 20)
		}()

		err = drain.Run(context.Background(), func() {
			events = append(events, "cancel")
			time.Sleep(200 * time.Millisecond)
		})
		if err != nil {
			t.Fatalf("Drain.Run = %v, want nil", err)
		}

		if readyAtRefuse != http.StatusServiceUnavailable {
			t.Fatalf("/readyz at SetDraining = %d, want 503", readyAtRefuse)
		}
		if healthAtRefuse != http.StatusOK {
			t.Fatalf("/healthz at SetDraining = %d, want 200", healthAtRefuse)
		}
		if !tx.draining || tx.drainReason != "draining" || tx.drainRetry != 10*time.Second {
			t.Fatalf("transport drain = (%v, %q, %v), want (true, draining, 10s)", tx.draining, tx.drainReason, tx.drainRetry)
		}
		if noticeRemaining != 10*time.Second {
			t.Fatalf("notice remaining = %v, want 10s", noticeRemaining)
		}
		wantEvents := []string{"refuse", "notice", "cancel", "kick", "kick", "close"}
		if !slices.Equal(events, wantEvents) {
			t.Fatalf("events = %v, want %v", events, wantEvents)
		}
		wantKicked := []kickedPeer{{10, "shutdown"}, {20, "shutdown"}}
		if !slices.Equal(tx.kicked, wantKicked) {
			t.Fatalf("kicked = %+v, want %+v", tx.kicked, wantKicked)
		}
		if !tx.closed {
			t.Fatal("transport was not closed")
		}

		if len(steps) != len(allDrainSteps) {
			t.Fatalf("got %d steps, want %d: %+v", len(steps), len(allDrainSteps), steps)
		}
		for i, want := range allDrainSteps {
			if steps[i].step != want || steps[i].err != nil {
				t.Fatalf("step[%d] = %+v, want step=%s err=nil", i, steps[i], want)
			}
		}
		// Notice slept 500ms, WaitRooms waited until t=4s (3.5s after Notice), CancelRunner slept 200ms.
		if steps[2].took != 500*time.Millisecond {
			t.Fatalf("notice took = %v, want 500ms", steps[2].took)
		}
		if steps[3].took != 3500*time.Millisecond {
			t.Fatalf("wait_rooms took = %v, want 3.5s", steps[3].took)
		}
		if steps[4].took != 200*time.Millisecond {
			t.Fatalf("cancel_runner took = %v, want 200ms", steps[4].took)
		}
	})
}

func TestDrainDefaultDeadlineAndWholeSequenceBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rooms := gameserver.NewRooms()
		r, err := rooms.Create(4, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rooms.Join(r.ID(), 7); err != nil {
			t.Fatal(err)
		}
		if err := r.Start(); err != nil {
			t.Fatal(err)
		}

		tx := &fakeDrainTransport{peers: []netplay.PeerID{7}}
		var steps []stepRecord
		canceled := false

		drain := &gameserver.Drain{
			Transports: []gameserver.DrainTransport{tx},
			Rooms:      rooms,
			// Zero Deadline uses DefaultDrainDeadline (30s).
			Notice: func(remaining time.Duration) {
				if remaining != gameserver.DefaultDrainDeadline {
					t.Errorf("notice remaining = %v, want %v", remaining, gameserver.DefaultDrainDeadline)
				}
				time.Sleep(2 * time.Second)
			},
			OnStep: func(step gameserver.DrainStep, took time.Duration, err error) {
				steps = append(steps, stepRecord{step: step, took: took, err: err})
			},
		}

		err = drain.Run(context.Background(), func() { canceled = true })
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Drain.Run = %v, want context.DeadlineExceeded", err)
		}
		if !canceled {
			t.Fatal("cancelRunner was not called after deadline")
		}
		if len(tx.kicked) != 1 || tx.kicked[0] != (kickedPeer{7, "shutdown"}) {
			t.Fatalf("kicked = %+v, want peer 7 shutdown", tx.kicked)
		}
		if !tx.closed {
			t.Fatal("transport was not closed after deadline")
		}
		// WaitRooms must consume only the remaining 28s of the 30s whole-sequence deadline.
		if steps[3].step != gameserver.DrainStepWaitRooms || steps[3].took != 28*time.Second || !errors.Is(steps[3].err, context.DeadlineExceeded) {
			t.Fatalf("wait step = %+v, want wait_rooms took=28s err=DeadlineExceeded", steps[3])
		}
	})
}

func TestDrainSecondSignalShortCircuitsWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rooms := gameserver.NewRooms()
		r, err := rooms.Create(4, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rooms.Join(r.ID(), 3); err != nil {
			t.Fatal(err)
		}
		if err := r.Start(); err != nil {
			t.Fatal(err)
		}

		ctx, secondSignal := context.WithCancel(context.Background())
		tx := &fakeDrainTransport{peers: []netplay.PeerID{3}}
		var steps []stepRecord
		canceled := false

		drain := &gameserver.Drain{
			Transports: []gameserver.DrainTransport{tx},
			Rooms:      rooms,
			Deadline:   30 * time.Second,
			OnStep: func(step gameserver.DrainStep, took time.Duration, err error) {
				steps = append(steps, stepRecord{step: step, took: took, err: err})
			},
		}

		go func() {
			time.Sleep(1500 * time.Millisecond)
			secondSignal()
		}()

		err = drain.Run(ctx, func() { canceled = true })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Drain.Run = %v, want context.Canceled", err)
		}
		if !canceled {
			t.Fatal("cancelRunner was not called on second signal")
		}
		if len(tx.kicked) != 1 || tx.kicked[0] != (kickedPeer{3, "shutdown"}) {
			t.Fatalf("kicked = %+v, want peer 3 shutdown", tx.kicked)
		}
		if !tx.closed {
			t.Fatal("transport was not closed on second signal")
		}
		if steps[3].step != gameserver.DrainStepWaitRooms || steps[3].took != 1500*time.Millisecond || !errors.Is(steps[3].err, context.Canceled) {
			t.Fatalf("wait step = %+v, want wait_rooms took=1.5s err=Canceled", steps[3])
		}
	})
}

func TestDrainAlreadyCanceledSkipsNoticeAndWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		health := gameserver.NewHealth(nil, nil)
		rooms := gameserver.NewRooms()
		r, _ := rooms.Create(4, false)
		_, _ = rooms.Join(r.ID(), 1)
		_ = r.Start()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		noticeCalled := false
		runnerCanceled := false
		tx := &fakeDrainTransport{peers: []netplay.PeerID{1}}
		drain := &gameserver.Drain{
			Health:     health,
			Transports: []gameserver.DrainTransport{tx},
			Rooms:      rooms,
			Deadline:   30 * time.Second,
			Notice:     func(time.Duration) { noticeCalled = true },
		}

		err := drain.Run(ctx, func() { runnerCanceled = true })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Drain.Run = %v, want context.Canceled", err)
		}
		if noticeCalled {
			t.Fatal("Notice ran despite already-canceled context")
		}
		if probeStatus(health, "/readyz") != http.StatusServiceUnavailable {
			t.Fatal("/readyz did not turn 503")
		}
		if !tx.draining || !runnerCanceled || len(tx.kicked) != 1 || !tx.closed {
			t.Fatalf("cleanup incomplete: draining=%v canceled=%v kicked=%v closed=%v", tx.draining, runnerCanceled, tx.kicked, tx.closed)
		}
	})
}

func TestDrainSkipsWaitForEmptyOrEndedRooms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rooms := gameserver.NewRooms()
		// Empty waiting room:
		if _, err := rooms.Create(4, false); err != nil {
			t.Fatal(err)
		}
		// Occupied but already ended room:
		r2, err := rooms.Create(4, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rooms.Join(r2.ID(), 5); err != nil {
			t.Fatal(err)
		}
		if err := r2.Start(); err != nil {
			t.Fatal(err)
		}
		r2.End()

		var waitTook time.Duration
		drain := &gameserver.Drain{
			Rooms:    rooms,
			Deadline: 30 * time.Second,
			OnStep: func(step gameserver.DrainStep, took time.Duration, err error) {
				if step == gameserver.DrainStepWaitRooms {
					waitTook = took
				}
			},
		}
		if err := drain.Run(context.Background(), nil); err != nil {
			t.Fatalf("Drain.Run = %v, want nil", err)
		}
		if waitTook != 0 {
			t.Fatalf("wait_rooms took %v, want 0", waitTook)
		}
	})
}

func TestDrainTransportErrorsAndUnknownPeerIgnored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		kickBoom := errors.New("kick failed")
		closeBoom := errors.New("close failed")
		tx1 := &fakeDrainTransport{
			peers: []netplay.PeerID{1, 2, 3},
			kickErr: map[netplay.PeerID]error{
				1: netplay.ErrUnknownPeer, // ignored: peer already disconnected
				2: kickBoom,               // reported, does not stop peer 3
			},
			closeErr: closeBoom,
		}
		tx2 := &fakeDrainTransport{peers: []netplay.PeerID{4}}

		var stepErrs = map[gameserver.DrainStep]error{}
		drain := &gameserver.Drain{
			Transports: []gameserver.DrainTransport{nil, tx1, tx2},
			OnStep: func(step gameserver.DrainStep, _ time.Duration, err error) {
				stepErrs[step] = err
			},
		}

		err := drain.Run(context.Background(), nil)
		if !errors.Is(err, kickBoom) || !errors.Is(err, closeBoom) {
			t.Fatalf("Drain.Run err = %v, want both kickBoom and closeBoom", err)
		}
		if errors.Is(err, netplay.ErrUnknownPeer) {
			t.Fatalf("Drain.Run err = %v, should ignore ErrUnknownPeer", err)
		}
		if !errors.Is(stepErrs[gameserver.DrainStepKickPeers], kickBoom) {
			t.Fatalf("kick step err = %v, want kickBoom", stepErrs[gameserver.DrainStepKickPeers])
		}
		if !errors.Is(stepErrs[gameserver.DrainStepCloseTransports], closeBoom) {
			t.Fatalf("close step err = %v, want closeBoom", stepErrs[gameserver.DrainStepCloseTransports])
		}
		if len(tx1.kicked) != 3 || len(tx2.kicked) != 1 || !tx1.closed || !tx2.closed {
			t.Fatalf("did not finish all kicks/closes: tx1=%+v tx2=%+v", tx1, tx2)
		}
	})
}

func TestHealthSetDrainingOverridesReady(t *testing.T) {
	hNil := gameserver.NewHealth(nil, nil)
	if got := probeStatus(hNil, "/readyz"); got != http.StatusOK {
		t.Fatalf("nil Ready initial /readyz = %d, want 200", got)
	}
	hNil.SetDraining(true)
	if got := probeStatus(hNil, "/readyz"); got != http.StatusServiceUnavailable {
		t.Fatalf("draining /readyz = %d, want 503", got)
	}
	if got := probeStatus(hNil, "/healthz"); got != http.StatusOK {
		t.Fatalf("draining /healthz = %d, want 200", got)
	}
	hNil.SetDraining(false)
	if got := probeStatus(hNil, "/readyz"); got != http.StatusOK {
		t.Fatalf("undrained /readyz = %d, want 200", got)
	}

	ready := false
	hFn := gameserver.NewHealth(func() bool { return ready }, nil)
	hFn.SetDraining(false)
	if got := probeStatus(hFn, "/readyz"); got != http.StatusServiceUnavailable {
		t.Fatalf("Ready()=false with SetDraining(false) /readyz = %d, want 503", got)
	}
	ready = true
	if got := probeStatus(hFn, "/readyz"); got != http.StatusOK {
		t.Fatalf("Ready()=true /readyz = %d, want 200", got)
	}
	hFn.SetDraining(true)
	if got := probeStatus(hFn, "/readyz"); got != http.StatusServiceUnavailable {
		t.Fatalf("Ready()=true while draining /readyz = %d, want 503", got)
	}
}

func TestDrainStepStrings(t *testing.T) {
	for _, tc := range []struct {
		step gameserver.DrainStep
		want string
	}{
		{gameserver.DrainStepNotReady, "not ready"},
		{gameserver.DrainStepRefuseSessions, "refuse sessions"},
		{gameserver.DrainStepNotice, "notice"},
		{gameserver.DrainStepWaitRooms, "wait rooms"},
		{gameserver.DrainStepCancelRunner, "cancel runner"},
		{gameserver.DrainStepKickPeers, "kick peers"},
		{gameserver.DrainStepCloseTransports, "close transports"},
		{gameserver.DrainStep(99), "unknown"},
	} {
		if got := tc.step.String(); got != tc.want {
			t.Fatalf("DrainStep(%d).String() = %q, want %q", tc.step, got, tc.want)
		}
	}
}

func TestDrainWakesWhenActiveRoomCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rooms := gameserver.NewRooms()
		rooms.EmptyTimeout = time.Hour
		r1, err := rooms.Create(4, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rooms.Join(r1.ID(), 10); err != nil {
			t.Fatal(err)
		}
		if err := r1.Start(); err != nil {
			t.Fatal(err)
		}

		tx := &fakeDrainTransport{peers: []netplay.PeerID{10}}
		noticeEntered := make(chan struct{})
		d := &gameserver.Drain{
			Transports: []gameserver.DrainTransport{tx},
			Rooms:      rooms,
			Deadline:   10 * time.Second,
			Notice: func(time.Duration) {
				close(noticeEntered)
			},
		}

		runnerCanceled := false
		done := make(chan error, 1)
		go func() {
			done <- d.Run(context.Background(), func() { runnerCanceled = true })
		}()

		<-noticeEntered
		synctest.Wait()

		select {
		case err := <-done:
			t.Fatalf("Drain.Run finished while room was still active: %v", err)
		default:
		}

		// Closing the active room directly must wake DrainStepWaitRooms immediately without hitting Deadline.
		if !rooms.Close(r1.ID(), gameserver.LeaveKicked) {
			t.Fatal("rooms.Close = false, want true")
		}
		if err := <-done; err != nil {
			t.Fatalf("Drain.Run = %v, want nil", err)
		}
		if !runnerCanceled || !tx.closed {
			t.Fatalf("drain did not complete cleanup: canceled=%v closed=%v", runnerCanceled, tx.closed)
		}
	})
}
