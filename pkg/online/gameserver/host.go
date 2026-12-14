package gameserver

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/game/pkg/online/netplay"
)

// DefaultIdleTimeout is how long a room may stay empty before Host stops its match when IdleTimeout is zero.
const DefaultIdleTimeout = 2 * time.Minute

// DefaultHostQueueSize is the maximum number of callbacks Host.Do and Host.Call
// accept before returning ErrHostQueueFull when Host.QueueSize is zero or negative.
const DefaultHostQueueSize = 1024

// DefaultHostLivenessTimeout is the default drain age beyond which Host.Alive
// reports false when maxAge is zero or negative (floored at 3*Step).
const DefaultHostLivenessTimeout = 5 * time.Second

const (
	// defaultHostStep is how often Host drains the transport and checks room lifecycles when the caller gives no interval.
	defaultHostStep = 5 * time.Millisecond
	// hostWorkBudget bounds how many queued Host.Do/Call callbacks run in a
	// single drain so a burst cannot starve transport draining or lifecycle checks.
	hostWorkBudget = 64
)

var (
	// ErrHostQueueFull is returned by Host.Do and Host.Call when the host's
	// work queue already holds QueueSize callbacks.
	ErrHostQueueFull = errors.New("gameserver: host queue full")
	// ErrHostStopped is returned by Host.Do and Host.Call when the host is nil,
	// the callback is nil, or Host.Run has stopped, and by a pending Host.Call
	// whose callback was dropped or panicked.
	ErrHostStopped = errors.New("gameserver: host stopped")
)

// Transport is one netplay server transport a Host drives: the messaging interface plus the peer lifecycle events and the Kick that ends one session.
type Transport interface {
	netplay.Transport
	NextEvent() (netplay.PeerEvent, bool)
	Kick(netplay.PeerID, string) error
}

// Host runs one server: it drains peer events and packets in the order the server needs, enforces per-peer limits, routes accepted packets within rooms, runs game callbacks serialized with membership changes, and runs one match per room that is running. It is the single entry point a room-based game needs instead of ordering NextEvent, Recv, Guard.Check, Room.Deliver and Runner.Start itself.
type Host struct {
	// Name identifies this host in /metrics when Runner.Health is set or
	// WithHostReadiness is used; unnamed hosts default to host_<index>.
	Name string
	// Transport is the server transport to drive, such as a *netplay.WebSocketServer or *netplay.UDPServer.
	Transport Transport
	// Guard enforces per-peer limits before a packet reaches a room; nil accepts everything.
	Guard *Guard
	// Rooms owns membership and room lifecycle.
	Rooms *Rooms
	// Runner steps the matches the rooms start.
	Runner *Runner
	// NewMatch builds the match a room runs when it enters RoomRunning. It runs
	// off Host's packet-routing goroutine on a bounded worker pool so slow world
	// construction does not stall routing or other rooms, and may be called
	// concurrently across rooms. Packets arriving for a room while its match is
	// building stay queued in the room's inbox until the match starts. Returning
	// nil leaves the room running without a simulation; a nil NewMatch starts no
	// match at all. A panic in NewMatch is recovered and reported through
	// Runner.OnPanic.
	NewMatch func(room *Room) *Match
	// IdleTimeout stops a room's match once the room has held no members for this long; 0 uses DefaultIdleTimeout.
	IdleTimeout time.Duration
	// Route, when set, decides where an accepted packet goes: a nil return drops it. When nil, the packet is delivered into the room its sender is in.
	Route func(room *Room, packet netplay.Packet) *Room
	// OnEvent, when set, is called for every peer event drained from Transport.NextEvent.
	// For PeerLeft and PeerDropped, Host removes the peer from its rooms and resets Guard before calling OnEvent.
	OnEvent func(netplay.PeerEvent)
	// OnDrain, when set, runs on the Host goroutine once per drain after peer
	// events, packets, and queued Do/Call callbacks have been processed and
	// before Rooms.Tick.
	OnDrain func()
	// QueueSize bounds the callbacks queued by Do and Call that have not run
	// yet; 0 or negative uses DefaultHostQueueSize (1024).
	QueueSize int
	// Now is the clock for idle timeouts and drain liveness timestamps
	// (LastDrain, Alive); nil uses time.Now.
	Now func() time.Time
	// Step is how often Run drains the transport and checks room lifecycles; 0 uses 5ms.
	Step time.Duration

	// maxBuildWorkers overrides buildWorkerLimit in tests when positive.
	maxBuildWorkers int

	// mu is a leaf lock guarding rooms, runActive, runGen, and the match build queue/pool.
	mu           sync.Mutex
	rooms        map[uint64]*hostedRoom
	runActive    bool
	runGen       uint64
	buildQueue   []matchBuild
	buildWorkers int
	buildClosing bool
	buildWg      sync.WaitGroup

	// queueMu is a leaf lock (never held across callbacks or other locks)
	// guarding the bounded Do/Call work queue and its shutdown/wake signals.
	queueMu      sync.Mutex
	queue        []func()
	queueStopped bool
	queueStopc   chan struct{}
	wake         chan struct{}

	running   atomic.Bool
	lastDrain atomic.Pointer[time.Time]
	drains    atomic.Uint64
}

// matchBuild is one queued NewMatch invocation for a room epoch.
type matchBuild struct {
	id    uint64
	room  *Room
	epoch uint64
	gen   uint64
}

// hostedRoom is one room's match and its stop function, with when it last became empty.
type hostedRoom struct {
	match          *Match
	stop           func()
	emptySince     time.Time
	attemptedEpoch uint64
	// idleStopped keeps an empty running room from starting a replacement
	// match until Room.Start advances its epoch explicitly.
	idleStopped bool
	idleEpoch   uint64
}

// Do queues fn to run on the Host goroutine in FIFO order after peer events
// (including PeerLeft/PeerDropped room sweeps) and packets (including
// GuardDisconnect room sweeps), before OnDrain and Rooms.Tick. It never
// blocks: a full queue returns ErrHostQueueFull and a nil host, nil callback,
// or stopped host returns ErrHostStopped. Safe to call concurrently from any
// goroutine, before Run starts, and from inside Host callbacks.
func (h *Host) Do(fn func()) error {
	if h == nil || fn == nil {
		return ErrHostStopped
	}
	_, err := h.enqueue(fn)
	return err
}

// Call runs fn on the Host goroutine in the same order as Do and waits for its
// result, for the Host to stop, or for ctx to end. It returns ErrHostQueueFull
// or ErrHostStopped as Do does, ctx.Err() if ctx ends before fn runs, and
// ErrHostStopped when the Host stops before fn runs or fn panics. Do not call
// Call from the Host goroutine itself (OnEvent, Route, OnDrain, or a
// Do/Call callback), since fn can only run after the current callback returns,
// and do not pass an uncanceled context from a match's Update or OnStop when
// the Host may be stopping that match.
func (h *Host) Call(ctx context.Context, fn func() error) error {
	if h == nil || fn == nil {
		return ErrHostStopped
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	done := make(chan error, 1)
	stopc, err := h.enqueue(func() {
		if err := ctx.Err(); err != nil {
			done <- err
			return
		}
		res := ErrHostStopped
		defer func() { done <- res }()
		res = fn()
	})
	if err != nil {
		return err
	}
	select {
	case err := <-done:
		return err
	case <-stopc:
		select {
		case err := <-done:
			return err
		default:
			return ErrHostStopped
		}
	case <-ctx.Done():
		return ctx.Err()
	}
}

// QueueLen reports how many callbacks queued by Do and Call have not run yet.
func (h *Host) QueueLen() int {
	if h == nil {
		return 0
	}
	h.queueMu.Lock()
	defer h.queueMu.Unlock()
	return len(h.queue)
}

// LastDrain returns the timestamp (from Host.Now, or time.Now) when the Host
// loop last completed a drain, or the zero time if no drain has completed yet.
// Safe to call concurrently from readiness probes or metrics collectors even
// while the Host loop is stalled.
func (h *Host) LastDrain() time.Time {
	if h == nil {
		return time.Time{}
	}
	if p := h.lastDrain.Load(); p != nil {
		return *p
	}
	return time.Time{}
}

// Alive reports whether Host.Run is currently running and completed a drain
// within maxAge according to Host.Now (time.Now when nil). When maxAge <= 0,
// it defaults to DefaultHostLivenessTimeout (5s) or 3*Step, whichever is
// larger. Safe to call concurrently even while the Host loop is stalled.
func (h *Host) Alive(maxAge time.Duration) bool {
	if h == nil || !h.running.Load() {
		return false
	}
	last := h.LastDrain()
	if last.IsZero() {
		return false
	}
	now := h.now()
	if now.Before(last) {
		return true
	}
	return now.Sub(last) <= h.livenessTimeout(maxAge)
}

// Run starts the runner, then drains the transport, queued work, and the rooms until ctx is canceled, and returns the runner's error.
// When Runner.Health is set, Run registers this host's liveness and queue metrics on it automatically.
func (h *Host) Run(ctx context.Context) error {
	if h == nil || h.Transport == nil || h.Rooms == nil || h.Runner == nil {
		return errors.New("gameserver: Host needs a Transport, Rooms and Runner")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	h.mu.Lock()
	if h.runActive {
		h.mu.Unlock()
		return errors.New("gameserver: Host.Run is already running")
	}
	h.runActive = true
	h.rooms = make(map[uint64]*hostedRoom)
	h.runGen++
	h.buildQueue = nil
	h.buildClosing = false
	h.running.Store(true)
	h.mu.Unlock()

	h.queueMu.Lock()
	if h.queueStopped {
		h.queueStopped = false
		h.queueStopc = make(chan struct{})
	}
	wake := h.wakeChanLocked()
	h.queueMu.Unlock()

	if h.Runner.Health != nil {
		h.Runner.Health.registerHost(h)
	}

	step := h.stepInterval()
	runErr := make(chan error, 1)
	go func() { runErr <- h.Runner.Run(ctx) }()
	ticker := time.NewTicker(step)
	defer ticker.Stop()
	defer func() {
		h.running.Store(false)
		h.stopQueue()
		h.stopAll()
		h.mu.Lock()
		h.runActive = false
		h.mu.Unlock()
	}()

	if ctx.Err() == nil {
		select {
		case <-wake:
		default:
		}
		h.step()
	}
	for {
		select {
		case <-ctx.Done():
			h.running.Store(false)
			h.stopQueue()
			h.beginStop()
			return <-runErr
		case err := <-runErr:
			h.running.Store(false)
			h.stopQueue()
			h.beginStop()
			return err
		default:
		}
		select {
		case <-ctx.Done():
			h.running.Store(false)
			h.stopQueue()
			h.beginStop()
			return <-runErr
		case err := <-runErr:
			h.running.Store(false)
			h.stopQueue()
			h.beginStop()
			return err
		case <-ticker.C:
			h.step()
		case <-wake:
			h.step()
		}
	}
}

func (h *Host) step() {
	h.drain()
	h.lifecycle()
}

// drain applies the server's event order: peer events, then packets through the guard and the router, then queued Do/Call callbacks and OnDrain, then Rooms.Tick, and finally records the drain heartbeat.
func (h *Host) drain() {
	for ev, ok := h.Transport.NextEvent(); ok; ev, ok = h.Transport.NextEvent() {
		switch ev.Kind {
		case netplay.PeerLeft, netplay.PeerDropped:
			h.leaveEveryRoom(ev.Peer)
			if h.Guard != nil {
				h.Guard.Reset(ev.Peer)
			}
		}
		if h.OnEvent != nil {
			h.OnEvent(ev)
		}
	}
	for packet, ok := h.Transport.Recv(); ok; packet, ok = h.Transport.Recv() {
		if h.Guard != nil {
			action, err := h.Guard.Check(packet.From, packet)
			if action == GuardDisconnect {
				_ = h.Transport.Kick(packet.From, err.Error())
				h.leaveEveryRoom(packet.From)
				h.Guard.Reset(packet.From)
				continue
			}
			if action != GuardAllow {
				continue
			}
		}
		room := h.roomOf(packet.From)
		if h.Route != nil {
			room = h.Route(room, packet)
		}
		if room == nil {
			continue
		}
		_ = room.Deliver(packet.From, packet)
	}
	h.drainWork()
	if h.OnDrain != nil {
		h.OnDrain()
	}
	h.Rooms.Tick()
	h.recordDrain(h.now())
}

// lifecycle starts a match for every room that entered RoomRunning and stops it once the room leaves it, closes, or stays empty past IdleTimeout.
func (h *Host) lifecycle() {
	now := h.now()
	listed := h.Rooms.List()
	seen := make(map[uint64]struct{}, len(listed))
	for _, info := range listed {
		seen[info.ID] = struct{}{}
		h.mu.Lock()
		hosted := h.rooms[info.ID]
		var (
			hasHosted      bool
			hasMatch       bool
			attemptedEpoch uint64
			idleStopped    bool
			idleEpoch      uint64
		)
		if hosted != nil {
			hasHosted = true
			hasMatch = hosted.match != nil
			attemptedEpoch = hosted.attemptedEpoch
			idleStopped = hosted.idleStopped
			idleEpoch = hosted.idleEpoch
		}
		h.mu.Unlock()
		switch {
		case info.State == RoomRunning && hasHosted && idleStopped && idleEpoch == info.Epoch:
			continue
		case info.State == RoomRunning && hasHosted && hasMatch && attemptedEpoch != info.Epoch:
			// The room ended and started a new epoch between ticks: stop the stale match before building the replacement.
			h.stop(info.ID)
			if h.Runner.isRunning() {
				_ = h.start(info.ID)
			}
			continue
		case info.State == RoomRunning && (!hasHosted || (!hasMatch && attemptedEpoch != info.Epoch)):
			// Runner.Run initializes asynchronously. Do not call Start until it is accepting runtime matches; otherwise Start is a documented no-op and this host would incorrectly mark the room as hosted forever.
			if !h.Runner.isRunning() {
				continue
			}
			_ = h.start(info.ID)
			continue
		case info.State != RoomRunning && hasHosted:
			h.stop(info.ID)
			continue
		}
		if !hasHosted || !hasMatch {
			continue
		}
		if info.Members == 0 {
			var idleExpired bool
			h.mu.Lock()
			if cur := h.rooms[info.ID]; cur != nil && cur.match != nil {
				if cur.emptySince.IsZero() {
					cur.emptySince = now
				} else if now.Sub(cur.emptySince) >= h.idleTimeout() {
					idleExpired = true
				}
			}
			h.mu.Unlock()
			if idleExpired {
				h.stopIdle(info.ID, info.Epoch)
			}
			continue
		}
		h.mu.Lock()
		if cur := h.rooms[info.ID]; cur != nil {
			cur.emptySince = time.Time{}
		}
		h.mu.Unlock()
	}
	h.mu.Lock()
	var closed []uint64
	for id := range h.rooms {
		if _, ok := seen[id]; !ok {
			closed = append(closed, id)
		}
	}
	h.mu.Unlock()
	for _, id := range closed {
		h.stop(id)
	}
}

// start queues an asynchronous match build for room id, leaving the room running without one when NewMatch is nil or returns nil.
func (h *Host) start(id uint64) error {
	room, ok := h.Rooms.Get(id)
	if !ok || room == nil {
		return fmt.Errorf("gameserver: room %d is gone", id)
	}
	if h.NewMatch == nil {
		return nil
	}
	room.mu.Lock()
	closed, state, epoch := room.closed, room.state, room.epoch
	room.mu.Unlock()
	if closed || state != RoomRunning {
		return nil
	}
	h.mu.Lock()
	if h.buildClosing {
		h.mu.Unlock()
		return nil
	}
	if h.rooms == nil {
		h.rooms = make(map[uint64]*hostedRoom)
	}
	hosted := h.rooms[id]
	if hosted != nil && (hosted.attemptedEpoch == epoch || (hosted.idleStopped && hosted.idleEpoch == epoch)) {
		h.mu.Unlock()
		return nil
	}
	if hosted == nil {
		hosted = &hostedRoom{}
		h.rooms[id] = hosted
	}
	hosted.attemptedEpoch = epoch
	hosted.idleStopped = false
	hosted.emptySince = time.Time{}
	h.buildQueue = append(h.buildQueue, matchBuild{
		id:    id,
		room:  room,
		epoch: epoch,
		gen:   h.runGen,
	})
	if h.buildWorkers < h.buildWorkerLimit() {
		h.buildWorkers++
		h.buildWg.Add(1)
		go h.runBuildWorker()
	}
	h.mu.Unlock()
	return nil
}

func (h *Host) buildWorkerLimit() int {
	if h.maxBuildWorkers > 0 {
		return h.maxBuildWorkers
	}
	n := runtime.GOMAXPROCS(0)
	if n < 4 {
		return 4
	}
	return n
}

func (h *Host) runBuildWorker() {
	defer h.buildWg.Done()
	for {
		h.mu.Lock()
		if h.buildClosing || len(h.buildQueue) == 0 {
			h.buildWorkers--
			h.mu.Unlock()
			return
		}
		req := h.buildQueue[0]
		h.buildQueue[0] = matchBuild{}
		h.buildQueue = h.buildQueue[1:]
		if len(h.buildQueue) == 0 {
			h.buildQueue = nil
		}
		h.mu.Unlock()

		h.buildMatch(req)
	}
}

func (h *Host) buildMatch(req matchBuild) {
	if !h.canAttachBuild(req) {
		return
	}
	req.room.mu.Lock()
	stillCurrent := !req.room.closed && req.room.state == RoomRunning && req.room.epoch == req.epoch
	req.room.mu.Unlock()
	if !stillCurrent {
		return
	}

	match, panicked := h.callNewMatch(req.room)
	if panicked || match == nil {
		return
	}

	// The room may have ended or advanced to another epoch while NewMatch
	// built the simulation. Keep the room lock across the state check and
	// Runner.Start so an external End or Start cannot leave a stale match
	// attached to the new epoch.
	req.room.mu.Lock()
	if req.room.closed || req.room.state != RoomRunning || req.room.epoch != req.epoch {
		req.room.mu.Unlock()
		return
	}
	if !h.canAttachBuild(req) {
		req.room.mu.Unlock()
		return
	}
	stop := h.Runner.Start(match)
	attached := false
	h.mu.Lock()
	if !h.buildClosing && h.runGen == req.gen {
		if hosted := h.rooms[req.id]; hosted != nil &&
			hosted.match == nil &&
			hosted.attemptedEpoch == req.epoch &&
			!(hosted.idleStopped && hosted.idleEpoch == req.epoch) {
			hosted.match = match
			hosted.stop = stop
			attached = true
		}
	}
	h.mu.Unlock()
	req.room.mu.Unlock()
	if !attached {
		stop()
	}
}

func (h *Host) canAttachBuild(req matchBuild) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.buildClosing || h.runGen != req.gen {
		return false
	}
	hosted := h.rooms[req.id]
	if hosted == nil || hosted.match != nil || hosted.attemptedEpoch != req.epoch {
		return false
	}
	if hosted.idleStopped && hosted.idleEpoch == req.epoch {
		return false
	}
	return true
}

func (h *Host) callNewMatch(room *Room) (match *Match, panicked bool) {
	defer func() {
		if v := recover(); v != nil {
			panicked = true
			match = nil
			h.Runner.reportBuildPanic(v)
		}
	}()
	return h.NewMatch(room), false
}

// beginStop drops queued match builds and prevents in-flight builds from attaching while Run shuts down.
func (h *Host) beginStop() {
	h.mu.Lock()
	h.buildClosing = true
	h.runGen++
	clear(h.buildQueue)
	h.buildQueue = nil
	h.mu.Unlock()
}

// stop ends the room's match and waits for its current tick to finish.
func (h *Host) stop(id uint64) {
	h.mu.Lock()
	hosted := h.rooms[id]
	delete(h.rooms, id)
	h.mu.Unlock()
	if hosted != nil && hosted.stop != nil {
		hosted.stop()
	}
}

// stopIdle ends a match while leaving its room epoch marked as idle-stopped.
// A later explicit Room.Start advances the epoch and allows a new match.
func (h *Host) stopIdle(id uint64, epoch uint64) {
	h.mu.Lock()
	hosted := h.rooms[id]
	var stop func()
	if hosted != nil {
		stop = hosted.stop
		hosted.match = nil
		hosted.stop = nil
		hosted.idleStopped = true
		hosted.idleEpoch = epoch
	}
	h.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// stopAll ends every hosted match and waits for in-flight match builders when the host itself stops.
func (h *Host) stopAll() {
	h.mu.Lock()
	h.buildClosing = true
	h.runGen++
	clear(h.buildQueue)
	h.buildQueue = nil
	rooms := h.rooms
	h.rooms = make(map[uint64]*hostedRoom)
	h.mu.Unlock()
	h.buildWg.Wait()
	for _, hosted := range rooms {
		if hosted.stop != nil {
			hosted.stop()
		}
	}
	h.mu.Lock()
	h.buildClosing = false
	h.mu.Unlock()
}

func (h *Host) hosted(id uint64) *hostedRoom {
	h.mu.Lock()
	defer h.mu.Unlock()
	hosted := h.rooms[id]
	if hosted == nil {
		return nil
	}
	cp := *hosted
	return &cp
}

// roomOf returns the room peer is a member of, or nil.
func (h *Host) roomOf(peer netplay.PeerID) *Room {
	for _, info := range h.Rooms.List() {
		room, ok := h.Rooms.Get(info.ID)
		if !ok || room == nil {
			continue
		}
		for _, member := range room.Members() {
			if member == peer {
				return room
			}
		}
	}
	return nil
}

// leaveEveryRoom removes peer from every open room, as a server must whether the game joined it to one or not.
func (h *Host) leaveEveryRoom(peer netplay.PeerID) {
	for _, info := range h.Rooms.List() {
		h.Rooms.Leave(info.ID, peer)
	}
}

func (h *Host) idleTimeout() time.Duration {
	if h.IdleTimeout > 0 {
		return h.IdleTimeout
	}
	return DefaultIdleTimeout
}

func (h *Host) stepInterval() time.Duration {
	if h.Step > 0 {
		return h.Step
	}
	return defaultHostStep
}

func (h *Host) queueCapacity() int {
	if h.QueueSize > 0 {
		return h.QueueSize
	}
	return DefaultHostQueueSize
}

func (h *Host) livenessTimeout(maxAge time.Duration) time.Duration {
	if maxAge > 0 {
		return maxAge
	}
	d := DefaultHostLivenessTimeout
	if min := 3 * h.stepInterval(); min > d {
		d = min
	}
	return d
}

// stopChanLocked returns the channel closed when the host stops. The caller holds queueMu.
func (h *Host) stopChanLocked() chan struct{} {
	if h.queueStopc == nil {
		h.queueStopc = make(chan struct{})
	}
	return h.queueStopc
}

// wakeChanLocked returns the buffered wake channel used to prompt an immediate drain on Do/Call. The caller holds queueMu.
func (h *Host) wakeChanLocked() chan struct{} {
	if h.wake == nil {
		h.wake = make(chan struct{}, 1)
	}
	return h.wake
}

func (h *Host) enqueue(fn func()) (chan struct{}, error) {
	h.queueMu.Lock()
	if h.queueStopped {
		h.queueMu.Unlock()
		return nil, ErrHostStopped
	}
	if len(h.queue) >= h.queueCapacity() {
		h.queueMu.Unlock()
		return nil, ErrHostQueueFull
	}
	stopc := h.stopChanLocked()
	wake := h.wakeChanLocked()
	h.queue = append(h.queue, fn)
	h.queueMu.Unlock()

	select {
	case wake <- struct{}{}:
	default:
	}
	return stopc, nil
}

// nextWork pops the oldest queued callback and reports whether more remain.
func (h *Host) nextWork() (func(), bool) {
	h.queueMu.Lock()
	defer h.queueMu.Unlock()
	if len(h.queue) == 0 {
		return nil, false
	}
	fn := h.queue[0]
	h.queue[0] = nil
	h.queue = h.queue[1:]
	if len(h.queue) == 0 {
		h.queue = nil
		return fn, false
	}
	return fn, true
}

// drainWork runs up to hostWorkBudget queued callbacks in FIFO order without
// holding queueMu. If callbacks remain when the budget is reached, it
// re-signals wake so the next loop iteration drains transport events first and
// then continues through the remaining queue.
func (h *Host) drainWork() {
	for range hostWorkBudget {
		fn, hasMore := h.nextWork()
		if fn == nil {
			return
		}
		fn()
		if !hasMore {
			return
		}
	}
	h.queueMu.Lock()
	var wake chan struct{}
	if len(h.queue) > 0 && !h.queueStopped {
		wake = h.wakeChanLocked()
	}
	h.queueMu.Unlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// stopQueue rejects further Do/Call submissions, drops queued work, and closes
// the stop channel so pending Call callers unblock with ErrHostStopped.
func (h *Host) stopQueue() {
	h.queueMu.Lock()
	defer h.queueMu.Unlock()
	if h.queueStopped {
		return
	}
	h.queueStopped = true
	h.queue = nil
	close(h.stopChanLocked())
}

func (h *Host) recordDrain(at time.Time) {
	t := at
	h.lastDrain.Store(&t)
	h.drains.Add(1)
}

func (h *Host) isRunning() bool {
	return h != nil && h.running.Load()
}

func (h *Host) drainCount() uint64 {
	if h == nil {
		return 0
	}
	return h.drains.Load()
}

func (h *Host) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}
