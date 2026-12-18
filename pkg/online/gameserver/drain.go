package gameserver

import (
	"context"
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// DefaultDrainDeadline is how long Drain.Run waits for active rooms to finish
// when Drain.Deadline is zero or negative.
const DefaultDrainDeadline = 30 * time.Second

const (
	drainRefuseReason = "draining"
	drainKickReason   = "shutdown"
)

// DrainStep names one stage of Drain.Run, in execution order.
type DrainStep uint8

const (
	// DrainStepNotReady marks Health as draining so /readyz returns 503.
	DrainStepNotReady DrainStep = iota + 1
	// DrainStepRefuseSessions puts every transport into draining mode so new
	// handshakes are refused with netplay.RejectMaintenance and reason "draining".
	DrainStepRefuseSessions
	// DrainStepNotice runs Drain.Notice to warn connected peers of the restart.
	DrainStepNotice
	// DrainStepWaitRooms waits until every room in Drain.Rooms has ended or is
	// empty, or until the drain deadline or ctx ends.
	DrainStepWaitRooms
	// DrainStepCancelRunner calls cancelRunner so the Runner stops ticking,
	// drains pending async jobs, and runs every match's OnStop.
	DrainStepCancelRunner
	// DrainStepKickPeers kicks every remaining connected peer on every transport
	// with reason "shutdown".
	DrainStepKickPeers
	// DrainStepCloseTransports closes every transport in Drain.Transports.
	DrainStepCloseTransports
)

// String returns the step's name.
func (s DrainStep) String() string {
	switch s {
	case DrainStepNotReady:
		return "not ready"
	case DrainStepRefuseSessions:
		return "refuse sessions"
	case DrainStepNotice:
		return "notice"
	case DrainStepWaitRooms:
		return "wait rooms"
	case DrainStepCancelRunner:
		return "cancel runner"
	case DrainStepKickPeers:
		return "kick peers"
	case DrainStepCloseTransports:
		return "close transports"
	default:
		return "unknown"
	}
}

// DrainTransport is a server transport that Drain can put into draining mode,
// kick remaining peers from, and close. Both *netplay.WebSocketServer and
// *netplay.UDPServer implement it.
type DrainTransport interface {
	SetDraining(reason string, retryAfter time.Duration)
	Peers() []netplay.PeerID
	Kick(peer netplay.PeerID, reason string) error
	Close() error
}

// Drain runs a dedicated server's ordered shutdown sequence: flip /readyz to
// 503, refuse new handshakes with reason "draining", notify connected peers,
// wait for active rooms to end or empty up to Deadline, cancel the Runner so
// pending async jobs and OnStop finish, kick remaining peers with reason
// "shutdown", and close transports.
type Drain struct {
	// Health, when set, turns /readyz to 503 at step 1 while keeping /healthz 200.
	Health *Health
	// Transports are put into draining mode at step 2, have their remaining
	// connected peers kicked with reason "shutdown" at step 6, and are closed
	// at step 7. Nil entries are ignored.
	Transports []DrainTransport
	// Rooms, when set, is awaited at step 4 until every open room has ended
	// (RoomEnded) or holds no members.
	Rooms *Rooms
	// Deadline bounds the wait from the start of Run; DefaultDrainDeadline (30s)
	// when zero or negative. Time spent in earlier steps counts against it.
	Deadline time.Duration
	// Notice, when set, runs at step 3 with the remaining time until Deadline so
	// the game can broadcast a restart warning to connected peers.
	Notice func(remaining time.Duration)
	// OnStep, when set, is called after each step with its elapsed duration and
	// any error (such as context.DeadlineExceeded or context.Canceled from
	// DrainStepWaitRooms, or a transport Kick/Close failure).
	OnStep func(step DrainStep, took time.Duration, err error)
}

// Run executes the ordered shutdown sequence:
//
//  1. Mark Health not ready (/readyz returns 503).
//  2. Put each transport into draining mode (refuse new handshakes with
//     netplay.RejectMaintenance, reason "draining", and remaining RetryAfter).
//  3. Call Notice with the remaining time until Deadline (skipped if ctx is
//     already canceled).
//  4. Wait until every room in Rooms is empty or RoomEnded, until Deadline
//     elapses, or until ctx is canceled (for example by a second SIGTERM).
//  5. Call cancelRunner; wrap Runner cancellation with waiting for Runner.Run
//     to return so pending async jobs and OnStop run before peers are kicked.
//  6. Kick every remaining connected peer on each transport with reason
//     "shutdown" (ignoring netplay.ErrUnknownPeer if a peer already left).
//  7. Close every transport.
//
// Steps 5 through 7 always run even when step 4 hits Deadline or ctx is
// canceled, so OnStop flushes state and transports do not leak. Run returns
// the joined errors from every step, including context.DeadlineExceeded when
// rooms remained at the deadline and context.Canceled when ctx short-circuited
// the wait.
func (d *Drain) Run(ctx context.Context, cancelRunner context.CancelFunc) error {
	if d == nil {
		d = &Drain{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := d.Deadline
	if deadline <= 0 {
		deadline = DefaultDrainDeadline
	}
	startedAt := time.Now()
	deadlineAt := startedAt.Add(deadline)

	var errs []error
	ctxErrRecorded := false
	runStep := func(step DrainStep, fn func() error) {
		stepStart := time.Now()
		err := fn()
		took := time.Since(stepStart)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, ctxErr) {
				if !ctxErrRecorded {
					ctxErrRecorded = true
					errs = append(errs, err)
				}
			} else {
				errs = append(errs, err)
			}
		}
		if d.OnStep != nil {
			d.OnStep(step, took, err)
		}
	}

	// Step 1: flip /readyz to 503 before refusing new handshakes.
	runStep(DrainStepNotReady, func() error {
		if d.Health != nil {
			d.Health.SetDraining(true)
		}
		return nil
	})

	// Step 2: refuse new handshakes with RejectMaintenance ("draining").
	runStep(DrainStepRefuseSessions, func() error {
		remaining := max(0, time.Until(deadlineAt))
		for _, t := range d.Transports {
			if t != nil {
				t.SetDraining(drainRefuseReason, remaining)
			}
		}
		return nil
	})

	// Step 3: broadcast restart notice unless already short-circuited.
	runStep(DrainStepNotice, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.Notice != nil {
			d.Notice(max(0, time.Until(deadlineAt)))
		}
		return nil
	})

	// Step 4: wait until every room has ended or is empty, up to Deadline or ctx.
	runStep(DrainStepWaitRooms, func() error {
		return d.waitRooms(ctx, deadlineAt)
	})

	// Step 5: cancel the Runner (letting pending async jobs and OnStop run).
	runStep(DrainStepCancelRunner, func() error {
		if cancelRunner != nil {
			cancelRunner()
		}
		return nil
	})

	// Step 6: kick every remaining connected peer with reason "shutdown".
	runStep(DrainStepKickPeers, func() error {
		var kickErrs []error
		for _, t := range d.Transports {
			if t == nil {
				continue
			}
			for _, peer := range t.Peers() {
				if err := t.Kick(peer, drainKickReason); err != nil && !errors.Is(err, netplay.ErrUnknownPeer) {
					kickErrs = append(kickErrs, err)
				}
			}
		}
		return errors.Join(kickErrs...)
	})

	// Step 7: close every transport.
	runStep(DrainStepCloseTransports, func() error {
		var closeErrs []error
		for _, t := range d.Transports {
			if t == nil {
				continue
			}
			if err := t.Close(); err != nil {
				closeErrs = append(closeErrs, err)
			}
		}
		return errors.Join(closeErrs...)
	})

	return errors.Join(errs...)
}

func (d *Drain) waitRooms(ctx context.Context, deadlineAt time.Time) error {
	if d.Rooms == nil {
		return nil
	}
	for {
		ch := d.Rooms.stateChanged()
		if !hasActiveRooms(d.Rooms) {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		remaining := time.Until(deadlineAt)
		if remaining <= 0 {
			return context.DeadlineExceeded
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ch:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
			if !hasActiveRooms(d.Rooms) {
				return nil
			}
			return context.DeadlineExceeded
		}
	}
}

func hasActiveRooms(rs *Rooms) bool {
	if rs == nil {
		return false
	}
	for _, info := range rs.List() {
		if info.Members > 0 && info.State != RoomEnded {
			return true
		}
	}
	return false
}
