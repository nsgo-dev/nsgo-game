package gameserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
	"golang.org/x/text/unicode/norm"

	"github.com/nsgo-dev/nsgo-game/internal/savefile"
)

// DefaultAutosaveInterval is how long a dirty key waits before Autosave
// snapshots and writes it when Autosave.Every is zero or negative.
const DefaultAutosaveInterval = 30 * time.Second

var (
	errAutosaveNoStore    = errors.New("gameserver: autosave has no Store")
	errAutosaveNoSnapshot = errors.New("gameserver: autosave has no Snapshot function")
	errAutosaveAborted    = errors.New("gameserver: autosave snapshot aborted")
	errFileStoreEmptyDir  = errors.New("gameserver: file store requires a non-empty directory")
	errFileStoreInvalid   = errors.New("gameserver: invalid snapshot key")
	errFileStoreNotText   = errors.New("gameserver: snapshot must be valid YAML or JSON text")
)

// Store persists named world snapshots for Autosave.
type Store interface {
	// Write stores data under key, honoring ctx when possible.
	Write(ctx context.Context, key string, data []byte) error
	// Read loads the stored snapshot for key, or an error wrapping os.ErrNotExist when absent.
	Read(ctx context.Context, key string) ([]byte, error)
}

// SaveQueue wraps a Store with a write-behind queue shared across multiple
// matches, Autosave instances, and offline writers.
//
// Writes for the same key are strictly serialized and ordered: a newer queued
// write supersedes an unwritten older one for the same key, and the backing
// Store.Write is never invoked concurrently for the same key. Load and Read
// return the latest pending or in-flight value for a key before falling back
// to Store.Read (read-your-writes).
//
// SaveQueue implements Store, so it can be assigned directly to Autosave.Store
// on every Match that shares persistence. A background writer goroutine runs on
// demand and exits when the queue empties, so no Close method is required.
type SaveQueue struct {
	// Store is the backing Store that receives serialized writes and serves
	// reads for keys with no pending or in-flight write.
	Store Store
	// OnError, when set, receives background Store.Write failures without
	// holding locks.
	OnError func(key string, err error)

	mu             sync.Mutex
	nextSeq        uint64
	pending        map[string]*pendingWrite
	queue          []string
	inFlight       map[string]*inFlightWrite
	writerRunning  bool
	waiters        []*flushWaiter
	pendingFlushes int
	lastDone       map[string]writeOutcome
	lastSuccess    map[string]uint64
}

// NewSaveQueue returns a SaveQueue wrapping store.
func NewSaveQueue(store Store) *SaveQueue {
	return &SaveQueue{Store: store}
}

type writeOutcome struct {
	seq uint64
	err error
}

type writeDoneHook struct {
	mySeq uint64
	fn    func(mySeq, doneSeq uint64, err error) func(string, error)
}

type pendingWrite struct {
	data   []byte
	seq    uint64
	ctx    context.Context
	onDone []writeDoneHook
}

type inFlightWrite struct {
	data []byte
	seq  uint64
}

type flushWaiter struct {
	targets map[string]uint64
	errs    []error
	done    chan struct{}
	result  chan error
}

func resolvedErrChan(err error) <-chan error {
	ch := make(chan error, 1)
	ch <- err
	close(ch)
	return ch
}

func mergePendingCtx(pw *pendingWrite, flushCtx context.Context) {
	// Keep a flush context only if it is the sole live flush waiting on this key.
	if flushCtx == nil {
		pw.ctx = nil
		return
	}
	if pw.ctx != nil && pw.ctx != flushCtx {
		if pw.ctx.Err() != nil {
			pw.ctx = flushCtx
		} else {
			pw.ctx = nil
		}
	}
}

func (q *SaveQueue) setStore(store Store) {
	q.mu.Lock()
	q.Store = store
	q.mu.Unlock()
}

func (q *SaveQueue) hasPending(key string) bool {
	q.mu.Lock()
	_, ok := q.pending[key]
	q.mu.Unlock()
	return ok
}

func (q *SaveQueue) beginFlushTracking() {
	q.mu.Lock()
	q.pendingFlushes++
	q.mu.Unlock()
}

func (q *SaveQueue) endFlushTracking() {
	q.mu.Lock()
	q.endFlushTrackingLocked()
	q.mu.Unlock()
}

func (q *SaveQueue) endFlushTrackingLocked() {
	if q.pendingFlushes > 0 {
		q.pendingFlushes--
		if q.pendingFlushes == 0 {
			q.lastDone = nil
			q.lastSuccess = nil
		}
	}
}

// Load returns the latest value for key, serving a pending or in-flight write
// directly from the queue (read-your-writes) before falling back to Store.Read.
func (q *SaveQueue) Load(ctx context.Context, key string) ([]byte, error) {
	if q == nil {
		return nil, errAutosaveNoStore
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q.mu.Lock()
	if pw, ok := q.pending[key]; ok {
		out := bytes.Clone(pw.data)
		q.mu.Unlock()
		return out, nil
	}
	if ifw, ok := q.inFlight[key]; ok {
		out := bytes.Clone(ifw.data)
		q.mu.Unlock()
		return out, nil
	}
	store := q.Store
	q.mu.Unlock()
	if store == nil {
		return nil, errAutosaveNoStore
	}
	return store.Read(ctx, key)
}

// Read implements Store by delegating to Load so callers reading through the
// Store interface also observe pending and in-flight writes.
func (q *SaveQueue) Read(ctx context.Context, key string) ([]byte, error) {
	return q.Load(ctx, key)
}

// Enqueue clones data, schedules a serialized write for key on the background
// writer without blocking on I/O, and returns a buffered channel that receives
// nil once this write (or a superseding write for key) succeeds, or an error
// if the write fails.
//
// Immediately upon return, Load and Read serve the enqueued data.
func (q *SaveQueue) Enqueue(key string, data []byte) <-chan error {
	if q == nil {
		return resolvedErrChan(errAutosaveNoStore)
	}
	cloned := bytes.Clone(data)
	ch := make(chan error, 1)
	q.mu.Lock()
	seq := q.enqueueLocked(key, cloned, nil, nil)
	q.waiters = append(q.waiters, &flushWaiter{
		targets: map[string]uint64{key: seq},
		result:  ch,
	})
	q.mu.Unlock()
	return ch
}

// Write implements Store by enqueueing data onto the serialized queue and
// waiting until this write (or a superseding write for key) completes or ctx
// ends. It returns immediately if ctx is already canceled.
func (q *SaveQueue) Write(ctx context.Context, key string, data []byte) error {
	if q == nil {
		return errAutosaveNoStore
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cloned := bytes.Clone(data)
	waiter := &flushWaiter{
		targets: make(map[string]uint64, 1),
		done:    make(chan struct{}),
	}
	q.mu.Lock()
	seq := q.enqueueLocked(key, cloned, ctx, nil)
	waiter.targets[key] = seq
	q.waiters = append(q.waiters, waiter)
	q.mu.Unlock()

	select {
	case <-waiter.done:
		return errors.Join(waiter.errs...)
	case <-ctx.Done():
		q.removeWaiter(waiter)
		return ctx.Err()
	}
}

// FlushKey waits until any currently pending or in-flight write for key
// finishes, or until ctx ends. It returns nil immediately when key has no
// pending or in-flight write.
func (q *SaveQueue) FlushKey(ctx context.Context, key string) error {
	if q == nil || key == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var waiter *flushWaiter
	q.mu.Lock()
	var wantSeq uint64
	if ifw, ok := q.inFlight[key]; ok {
		wantSeq = ifw.seq
	}
	if pw, ok := q.pending[key]; ok {
		wantSeq = pw.seq
		mergePendingCtx(pw, ctx)
	}
	if wantSeq != 0 {
		waiter = &flushWaiter{
			targets: map[string]uint64{key: wantSeq},
			done:    make(chan struct{}),
		}
		q.waiters = append(q.waiters, waiter)
	}
	q.mu.Unlock()
	if waiter == nil {
		return nil
	}
	select {
	case <-waiter.done:
		return errors.Join(waiter.errs...)
	case <-ctx.Done():
		q.removeWaiter(waiter)
		return ctx.Err()
	}
}

// Flush waits until all currently pending and in-flight writes finish, or
// until ctx ends.
func (q *SaveQueue) Flush(ctx context.Context) error {
	if q == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var waiter *flushWaiter
	q.mu.Lock()
	if len(q.inFlight) > 0 || len(q.pending) > 0 {
		targets := make(map[string]uint64, len(q.inFlight)+len(q.pending))
		for k, ifw := range q.inFlight {
			targets[k] = ifw.seq
		}
		for k, pw := range q.pending {
			targets[k] = pw.seq
			mergePendingCtx(pw, ctx)
		}
		waiter = &flushWaiter{
			targets: targets,
			done:    make(chan struct{}),
		}
		q.waiters = append(q.waiters, waiter)
	}
	q.mu.Unlock()
	if waiter == nil {
		return nil
	}
	select {
	case <-waiter.done:
		return errors.Join(waiter.errs...)
	case <-ctx.Done():
		q.removeWaiter(waiter)
		return ctx.Err()
	}
}

func (q *SaveQueue) enqueueLocked(key string, data []byte, flushCtx context.Context, onDone func(mySeq, doneSeq uint64, err error) func(string, error)) uint64 {
	q.nextSeq++
	seq := q.nextSeq
	if q.pending == nil {
		q.pending = make(map[string]*pendingWrite)
	}
	if existing, ok := q.pending[key]; ok {
		existing.data = data
		existing.seq = seq
		mergePendingCtx(existing, flushCtx)
		if onDone != nil {
			existing.onDone = append(existing.onDone, writeDoneHook{mySeq: seq, fn: onDone})
		}
	} else {
		pw := &pendingWrite{data: data, seq: seq, ctx: flushCtx}
		if onDone != nil {
			pw.onDone = []writeDoneHook{{mySeq: seq, fn: onDone}}
		}
		q.pending[key] = pw
		q.queue = append(q.queue, key)
	}
	if !q.writerRunning {
		q.writerRunning = true
		go q.runWriter()
	}
	return seq
}

func (q *SaveQueue) removeWaiter(waiter *flushWaiter) {
	q.mu.Lock()
	for i, w := range q.waiters {
		if w == waiter {
			q.waiters = slices.Delete(q.waiters, i, i+1)
			break
		}
	}
	q.mu.Unlock()
}

func (q *SaveQueue) flushWaitersCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for _, w := range q.waiters {
		if w.done != nil {
			n++
		}
	}
	return n
}

func (q *SaveQueue) runWriter() {
	for {
		q.mu.Lock()
		if len(q.queue) == 0 {
			q.queue = nil
			q.writerRunning = false
			q.mu.Unlock()
			return
		}
		key := q.queue[0]
		q.queue[0] = ""
		q.queue = q.queue[1:]
		pw := q.pending[key]
		delete(q.pending, key)
		if q.inFlight == nil {
			q.inFlight = make(map[string]*inFlightWrite)
		}
		q.inFlight[key] = &inFlightWrite{data: pw.data, seq: pw.seq}
		store := q.Store
		onError := q.OnError
		writeCtx := pw.ctx
		if writeCtx == nil {
			writeCtx = context.Background()
		}
		q.mu.Unlock()

		var err error
		if store == nil {
			err = errAutosaveNoStore
		} else {
			err = store.Write(writeCtx, key, pw.data)
		}

		// Run Autosave completion hooks before clearing inFlight and waking
		// Flush/FlushKey waiters so retry state is visible as soon as a Flush
		// returns, while keeping strict lock order (Autosave.mu -> SaveQueue.mu).
		var errHandlers []func(string, error)
		for _, hook := range pw.onDone {
			if hook.fn != nil {
				if fn := hook.fn(hook.mySeq, pw.seq, err); fn != nil {
					errHandlers = append(errHandlers, fn)
				}
			}
		}

		q.mu.Lock()
		delete(q.inFlight, key)
		if q.pendingFlushes > 0 {
			if err == nil {
				if q.lastSuccess == nil {
					q.lastSuccess = make(map[string]uint64)
				}
				q.lastSuccess[key] = pw.seq
			}
			if q.lastDone == nil {
				q.lastDone = make(map[string]writeOutcome)
			}
			q.lastDone[key] = writeOutcome{seq: pw.seq, err: err}
		}
		q.notifyWaitersLocked(key, pw.seq, err)
		q.mu.Unlock()

		if err != nil {
			for _, fn := range errHandlers {
				fn(key, err)
			}
			if onError != nil {
				onError(key, err)
			}
		}
	}
}

func (q *SaveQueue) notifyWaitersLocked(key string, seq uint64, err error) {
	if len(q.waiters) == 0 {
		return
	}
	kept := q.waiters[:0]
	for _, w := range q.waiters {
		if wantSeq, ok := w.targets[key]; ok && seq >= wantSeq {
			delete(w.targets, key)
			if err != nil {
				w.errs = append(w.errs, fmt.Errorf("gameserver: write %q: %w", key, err))
			}
		}
		if len(w.targets) == 0 {
			if w.result != nil {
				w.result <- errors.Join(w.errs...)
				close(w.result)
			}
			if w.done != nil {
				close(w.done)
			}
		} else {
			kept = append(kept, w)
		}
	}
	for i := len(kept); i < len(q.waiters); i++ {
		q.waiters[i] = nil
	}
	q.waiters = kept
}

// Autosave performs write-behind persistence of a persistent world without
// stalling Match.Update on disk or database I/O.
//
// Call MarkDirty from Update whenever a key's state changes, and Attach to the
// Match that owns that state. At each Every interval, due dirty keys are
// snapshotted on the match goroutine between ticks and written on a background
// goroutine. Multiple MarkDirty calls for the same key coalesce into one
// snapshot, and a newer snapshot supersedes an unwritten older one. A failed
// write keeps the key dirty and retries with exponential backoff so the latest
// snapshot wins. Call FlushKey from Match.Update to snapshot and hand off a
// single key immediately without stalling the tick on I/O, or call Flush from
// Match.OnStop or during a graceful drain to snapshot and persist all dirty
// state before exit.
//
// Assign a shared *SaveQueue to Store across multiple matches to serialize
// per-key writes across rooms and serve read-your-writes through SaveQueue.Load
// or Autosave.Load.
type Autosave struct {
	// Every is how long a dirty key waits before it is snapshotted and written.
	// DefaultAutosaveInterval (30s) when zero or negative.
	Every time.Duration
	// Store persists encoded snapshots, such as FileStore(dir), a shared
	// *SaveQueue, or a custom store.
	Store Store
	// Snapshot encodes the current state for key as YAML or JSON text. It runs
	// on the attached match's goroutine between ticks, synchronously during
	// FlushKey, or on the caller's goroutine during Flush once the match is no
	// longer ticking.
	Snapshot func(key string) ([]byte, error)
	// OnError, when set, receives snapshot and write failures. Write failures
	// are reported from the background writer goroutine without holding locks.
	OnError func(key string, err error)

	now func() time.Time // defaults to time.Now; overridden in internal tests

	// snapMu serializes Snapshot calls across periodic autosaves, Flush, and
	// FlushKey so Snapshot is never invoked concurrently. Lock order:
	// snapMu -> mu -> SaveQueue.mu.
	snapMu sync.Mutex

	mu            sync.Mutex
	match         *Match
	keys          map[string]*autosaveKey
	nextDue       time.Time
	flushReqs     []*flushSnapshotReq
	internalQueue *SaveQueue
	tracked       map[string]uint64
}

type autosaveKey struct {
	dirty    bool
	dueAt    time.Time
	retryAt  time.Time
	failures int
}

type flushSnapshotReq struct {
	ctx     context.Context
	done    chan struct{}
	aborted bool
	targets map[string]uint64
	errs    []error
}

func (a *Autosave) queueLocked() *SaveQueue {
	if sq, ok := a.Store.(*SaveQueue); ok && sq != nil {
		return sq
	}
	if a.internalQueue == nil {
		a.internalQueue = &SaveQueue{Store: a.Store}
	} else {
		a.internalQueue.setStore(a.Store)
	}
	return a.internalQueue
}

func (a *Autosave) onWriteDone(key string, q *SaveQueue, retryOnError bool) func(mySeq, doneSeq uint64, err error) func(string, error) {
	return func(mySeq, doneSeq uint64, err error) func(string, error) {
		a.mu.Lock()
		defer a.mu.Unlock()

		onError := a.OnError
		if cur, ok := a.tracked[key]; ok && doneSeq >= cur {
			delete(a.tracked, key)
		}
		if err == nil {
			if ks := a.keys[key]; ks != nil {
				ks.failures = 0
				ks.retryAt = time.Time{}
				if !ks.dirty && a.tracked[key] == 0 {
					delete(a.keys, key)
				}
			}
			return nil
		}

		// Only the latest enqueued write for this key owns error reporting and retry.
		if doneSeq != mySeq {
			return nil
		}
		if retryOnError && a.tracked[key] == 0 && !q.hasPending(key) {
			ks := a.ensureKeyLocked(key)
			ks.dirty = true
			ks.failures++
			delay := a.backoff(ks.failures)
			ks.retryAt = a.clock().Add(delay)
			ks.dueAt = ks.retryAt
			a.recomputeNextDueLocked()
		}
		return onError
	}
}

func (a *Autosave) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

func (a *Autosave) interval() time.Duration {
	if a.Every > 0 {
		return a.Every
	}
	return DefaultAutosaveInterval
}

func (a *Autosave) ensureKeyLocked(key string) *autosaveKey {
	if a.keys == nil {
		a.keys = make(map[string]*autosaveKey)
	}
	ks := a.keys[key]
	if ks == nil {
		ks = &autosaveKey{}
		a.keys[key] = ks
	}
	return ks
}

func (a *Autosave) recomputeNextDueLocked() {
	var earliest time.Time
	for _, ks := range a.keys {
		if !ks.dirty {
			continue
		}
		if earliest.IsZero() || ks.dueAt.Before(earliest) {
			earliest = ks.dueAt
		}
	}
	a.nextDue = earliest
}

func (a *Autosave) backoff(failures int) time.Duration {
	interval := a.interval()
	base := interval
	if base > time.Second {
		base = time.Second
	}
	if base <= 0 {
		base = time.Millisecond
	}
	maxDelay := interval * 16
	if interval >= time.Second && maxDelay < 5*time.Minute {
		maxDelay = 5 * time.Minute
	}
	d := base
	for i := 1; i < failures && d < maxDelay; i++ {
		if d > maxDelay/2 {
			d = maxDelay
			break
		}
		d *= 2
	}
	if d > maxDelay {
		d = maxDelay
	}
	return d
}

// MarkDirty records that key's state changed and needs to be snapshotted and
// persisted. It is cheap, safe for concurrent use, and coalesces repeated
// calls for the same key.
func (a *Autosave) MarkDirty(key string) {
	if a == nil || key == "" {
		return
	}
	now := a.clock()
	a.mu.Lock()
	ks := a.ensureKeyLocked(key)
	if !ks.dirty {
		ks.dirty = true
		due := now.Add(a.interval())
		if !ks.retryAt.IsZero() && ks.retryAt.After(due) {
			due = ks.retryAt
		}
		ks.dueAt = due
		if a.nextDue.IsZero() || due.Before(a.nextDue) {
			a.nextDue = due
		}
	}
	a.mu.Unlock()
}

// Attach connects a to m so due dirty keys are snapshotted on m's goroutine
// between ticks and written on a background goroutine. Calling Attach more
// than once with the same match is a no-op.
func (a *Autosave) Attach(m *Match) {
	if a == nil || m == nil {
		return
	}
	a.mu.Lock()
	a.match = m
	a.mu.Unlock()
	m.attachAutosave(a)
}

// Load returns the latest value for key, serving any pending or in-flight
// write from the Autosave's queue (or shared SaveQueue when Store is a
// *SaveQueue) before falling back to Store.Read.
func (a *Autosave) Load(ctx context.Context, key string) ([]byte, error) {
	if a == nil {
		return nil, errAutosaveNoStore
	}
	a.mu.Lock()
	q := a.queueLocked()
	a.mu.Unlock()
	return q.Load(ctx, key)
}

// FlushKey snapshots key immediately on the calling goroutine, clears its dirty
// mark, hands the cloned bytes to the background writer (or shared SaveQueue)
// without blocking on I/O, and returns a buffered channel that receives nil
// once this write (or a superseding write for key) succeeds, or an error if
// snapshotting or writing fails.
//
// Call FlushKey from Match.Update (for example on logout or room transfer),
// from Match.OnStop, or when unattached. Because Snapshot runs synchronously on
// the calling goroutine, do not call FlushKey from a separate goroutine while
// the attached match is ticking unless Snapshot is safe for concurrent use with
// Update. A failed FlushKey reports the error on the returned channel (and
// OnError) without re-marking key dirty, so removing the key from the match
// immediately after FlushKey never triggers retries for missing state.
func (a *Autosave) FlushKey(key string) <-chan error {
	if a == nil || key == "" {
		return resolvedErrChan(nil)
	}

	var (
		data       []byte
		err        error
		onError    func(string, error)
		resultChan <-chan error
	)

	func() {
		a.snapMu.Lock()
		defer a.snapMu.Unlock()

		a.mu.Lock()
		if ks := a.keys[key]; ks != nil && ks.dirty {
			ks.dirty = false
			a.recomputeNextDueLocked()
		}
		snapshotFn := a.Snapshot
		onError = a.OnError
		a.mu.Unlock()

		if snapshotFn == nil {
			err = errAutosaveNoSnapshot
			return
		}
		data, err = snapshotFn(key)
		if err != nil {
			return
		}

		cloned := bytes.Clone(data)
		ch := make(chan error, 1)

		a.mu.Lock()
		q := a.queueLocked()
		q.mu.Lock()
		seq := q.enqueueLocked(key, cloned, nil, a.onWriteDone(key, q, false))
		q.waiters = append(q.waiters, &flushWaiter{
			targets: map[string]uint64{key: seq},
			result:  ch,
		})
		q.mu.Unlock()
		if a.tracked == nil {
			a.tracked = make(map[string]uint64)
		}
		if seq > a.tracked[key] {
			a.tracked[key] = seq
		}
		a.mu.Unlock()

		resultChan = ch
	}()

	if err != nil {
		if onError != nil {
			onError(key, err)
		}
		return resolvedErrChan(fmt.Errorf("gameserver: snapshot %q: %w", key, err))
	}
	return resultChan
}

// Flush snapshots every currently dirty key (ignoring Every and retry backoff)
// and waits until those snapshots and any already-queued or in-flight writes
// from this Autosave finish or ctx ends. While the attached match is ticking,
// snapshots are taken on the match goroutine between ticks; once the match has
// stopped (such as inside Match.OnStop) or when unattached, Flush snapshots
// directly. Do not call Flush from inside Match.Update; use FlushKey instead.
func (a *Autosave) Flush(ctx context.Context) error {
	if a == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	a.mu.Lock()
	m := a.match
	q := a.queueLocked()
	q.beginFlushTracking()
	a.mu.Unlock()

	trackingFlush := true
	defer func() {
		if trackingFlush {
			q.endFlushTracking()
		}
	}()

	var targets map[string]uint64
	var errs []error

	if m != nil {
		if tickDone := m.tickingChannel(); tickDone != nil {
			req := &flushSnapshotReq{
				ctx:  ctx,
				done: make(chan struct{}),
			}
			a.mu.Lock()
			a.flushReqs = append(a.flushReqs, req)
			a.mu.Unlock()
			m.wakeAutosave()

			select {
			case <-req.done:
				if req.aborted {
					return errAutosaveAborted
				}
				targets, errs = req.targets, req.errs
			case <-tickDone:
				select {
				case <-req.done:
					if req.aborted {
						return errAutosaveAborted
					}
					targets, errs = req.targets, req.errs
				default:
					a.cancelFlushReq(req)
					if err := ctx.Err(); err != nil {
						return err
					}
					targets, errs = a.snapshotAndQueue(true, ctx)
				}
			case <-ctx.Done():
				a.cancelFlushReq(req)
				return ctx.Err()
			}
		} else {
			targets, errs = a.snapshotAndQueue(true, ctx)
		}
	} else {
		targets, errs = a.snapshotAndQueue(true, ctx)
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if len(targets) == 0 {
		return errors.Join(errs...)
	}

	waiter := &flushWaiter{
		targets: targets,
		errs:    errs,
		done:    make(chan struct{}),
	}
	q.mu.Lock()
	// Collect outcomes for targets that already finished between snapshotAndQueue and waiter registration.
	for key, wantSeq := range waiter.targets {
		if q.lastSuccess[key] >= wantSeq {
			delete(waiter.targets, key)
			continue
		}
		if out, ok := q.lastDone[key]; ok && out.seq >= wantSeq {
			delete(waiter.targets, key)
			if out.err != nil {
				waiter.errs = append(waiter.errs, fmt.Errorf("gameserver: write %q: %w", key, out.err))
			}
		}
	}
	trackingFlush = false
	q.endFlushTrackingLocked()
	if len(waiter.targets) == 0 {
		close(waiter.done)
	} else {
		q.waiters = append(q.waiters, waiter)
	}
	q.mu.Unlock()

	select {
	case <-waiter.done:
		return errors.Join(waiter.errs...)
	case <-ctx.Done():
		q.removeWaiter(waiter)
		return ctx.Err()
	}
}

func (a *Autosave) cancelFlushReq(req *flushSnapshotReq) {
	a.mu.Lock()
	for i, r := range a.flushReqs {
		if r == req {
			a.flushReqs = slices.Delete(a.flushReqs, i, i+1)
			break
		}
	}
	a.mu.Unlock()
}

// stepMatch runs on the match goroutine between ticks.
func (a *Autosave) stepMatch(flushOnly bool) {
	a.mu.Lock()
	reqs := a.flushReqs
	a.flushReqs = nil
	if len(reqs) == 0 {
		if flushOnly || a.nextDue.IsZero() || a.clock().Before(a.nextDue) {
			a.mu.Unlock()
			return
		}
		a.mu.Unlock()
		_, _ = a.snapshotAndQueue(false, nil)
		return
	}
	a.mu.Unlock()

	completed := false
	defer func() {
		if !completed {
			for _, req := range reqs {
				req.aborted = true
				close(req.done)
			}
		}
	}()

	var writeCtx context.Context
	if len(reqs) == 1 {
		writeCtx = reqs[0].ctx
	}
	targets, errs := a.snapshotAndQueue(true, writeCtx)
	for _, req := range reqs {
		copiedTargets := make(map[string]uint64, len(targets))
		for k, v := range targets {
			copiedTargets[k] = v
		}
		req.targets = copiedTargets
		if len(errs) > 0 {
			req.errs = append([]error(nil), errs...)
		}
		close(req.done)
	}
	completed = true
}

// snapshotAndQueue snapshots either all dirty keys (all=true, for Flush) or
// only due dirty keys (all=false, for periodic autosave) and queues them for
// background writing. When all is true, it returns the target sequence numbers
// for every dirty, pending, or in-flight key owned by this Autosave plus any
// immediate snapshot errors.
func (a *Autosave) snapshotAndQueue(all bool, flushCtx context.Context) (map[string]uint64, []error) {
	type snapshotErr struct {
		key string
		err error
	}
	var (
		targets  map[string]uint64
		errs     []error
		onError  func(string, error)
		reported []snapshotErr
	)

	func() {
		a.snapMu.Lock()
		defer a.snapMu.Unlock()

		now := a.clock()
		a.mu.Lock()
		var keys []string
		for key, ks := range a.keys {
			if !ks.dirty {
				continue
			}
			if all || !now.Before(ks.dueAt) {
				keys = append(keys, key)
				ks.dirty = false
			}
		}
		if len(keys) > 0 || !all {
			a.recomputeNextDueLocked()
		}
		snapshotFn := a.Snapshot
		onError = a.OnError

		if all {
			q := a.queueLocked()
			q.mu.Lock()
			targets = make(map[string]uint64, len(keys)+len(a.tracked))
			for k, trackedSeq := range a.tracked {
				if ifw, ok := q.inFlight[k]; ok && ifw.seq >= trackedSeq {
					targets[k] = trackedSeq
					continue
				}
				if pw, ok := q.pending[k]; ok && pw.seq >= trackedSeq {
					targets[k] = trackedSeq
					mergePendingCtx(pw, flushCtx)
				}
			}
			q.mu.Unlock()
		}
		a.mu.Unlock()

		if len(keys) == 0 {
			return
		}
		slices.Sort(keys)

		for _, key := range keys {
			var data []byte
			var err error
			if snapshotFn == nil {
				err = errAutosaveNoSnapshot
			} else {
				data, err = snapshotFn(key)
			}
			if err != nil {
				a.mu.Lock()
				ks := a.ensureKeyLocked(key)
				ks.dirty = true
				ks.failures++
				delay := a.backoff(ks.failures)
				ks.retryAt = a.clock().Add(delay)
				ks.dueAt = ks.retryAt
				a.recomputeNextDueLocked()
				a.mu.Unlock()
				reported = append(reported, snapshotErr{key: key, err: err})
				if all {
					errs = append(errs, fmt.Errorf("gameserver: snapshot %q: %w", key, err))
				}
				continue
			}

			cloned := bytes.Clone(data)
			a.mu.Lock()
			q := a.queueLocked()
			q.mu.Lock()
			seq := q.enqueueLocked(key, cloned, flushCtx, a.onWriteDone(key, q, true))
			q.mu.Unlock()
			if a.tracked == nil {
				a.tracked = make(map[string]uint64)
			}
			if seq > a.tracked[key] {
				a.tracked[key] = seq
			}
			if all {
				targets[key] = seq
			}
			a.mu.Unlock()
		}
	}()

	if onError != nil {
		for _, se := range reported {
			onError(se.key, se.err)
		}
	}
	return targets, errs
}

// Match hook helpers for Autosave.

func (m *Match) attachAutosave(a *Autosave) {
	m.autosaveMu.Lock()
	defer m.autosaveMu.Unlock()
	if m.autosaveWake == nil {
		m.autosaveWake = make(chan struct{}, 1)
	}
	if slices.Contains(m.autosaves, a) {
		return
	}
	m.autosaves = append(m.autosaves, a)
}

func (m *Match) attachedAutosaves() []*Autosave {
	m.autosaveMu.Lock()
	defer m.autosaveMu.Unlock()
	if len(m.autosaves) == 0 {
		return nil
	}
	out := make([]*Autosave, len(m.autosaves))
	copy(out, m.autosaves)
	return out
}

func (m *Match) startAutosaveTicking() chan struct{} {
	m.autosaveMu.Lock()
	defer m.autosaveMu.Unlock()
	if m.autosaveWake == nil {
		m.autosaveWake = make(chan struct{}, 1)
	}
	m.ticking = true
	m.tickDone = make(chan struct{})
	return m.autosaveWake
}

func (m *Match) stopAutosaveTicking() {
	m.autosaveMu.Lock()
	defer m.autosaveMu.Unlock()
	if !m.ticking {
		return
	}
	m.ticking = false
	close(m.tickDone)
}

func (m *Match) tickingChannel() chan struct{} {
	m.autosaveMu.Lock()
	defer m.autosaveMu.Unlock()
	if !m.ticking {
		return nil
	}
	return m.tickDone
}

func (m *Match) wakeAutosave() {
	m.autosaveMu.Lock()
	wake := m.autosaveWake
	m.autosaveMu.Unlock()
	if wake == nil {
		return
	}
	select {
	case wake <- struct{}{}:
	default:
	}
}

// FileStore returns a Store that writes each key as a plain-text YAML or JSON
// file in dir using the same atomic staging, backup (.bak), directory sync,
// and stale temporary-file cleanup mechanics as pkg/save.
//
// Write refuses empty, binary, or syntactically invalid YAML/JSON snapshots
// without touching existing files. Read falls back to <key>.bak when the
// primary file is absent, unreadable, or corrupt.
func FileStore(dir string) Store {
	return &fileStore{dir: dir}
}

type fileStore struct {
	dir       string
	sweepOnce sync.Once
	mu        sync.Mutex
}

func (f *fileStore) primaryPath(key string) string { return filepath.Join(f.dir, key) }
func (f *fileStore) backupPath(key string) string  { return filepath.Join(f.dir, key+".bak") }

func validateFileStoreKey(key string) error {
	if err := savefile.ValidateName(key); err != nil {
		return fmt.Errorf("%w: %q", errFileStoreInvalid, key)
	}
	lower := strings.ToLower(key)
	if strings.HasSuffix(lower, ".bak") || strings.HasSuffix(lower, ".tmp") {
		return fmt.Errorf("%w: %q uses reserved suffix", errFileStoreInvalid, key)
	}
	return nil
}

func (f *fileStore) caseCollision(key string) (string, bool) {
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		return "", false
	}
	normKey := norm.NFC.String(key)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, ".save-") && strings.HasSuffix(name, ".tmp") {
			continue
		}
		base := strings.TrimSuffix(name, ".bak")
		if base != key && strings.EqualFold(norm.NFC.String(base), normKey) {
			return base, true
		}
	}
	return "", false
}

func validateSnapshotText(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return fmt.Errorf("%w: empty snapshot", errFileStoreNotText)
	}
	if !utf8.Valid(data) {
		return fmt.Errorf("%w: invalid UTF-8", errFileStoreNotText)
	}
	for _, b := range data {
		if (b < 0x20 && b != '\t' && b != '\n' && b != '\r') || b == 0x7f {
			return fmt.Errorf("%w: contains binary control byte 0x%02x", errFileStoreNotText, b)
		}
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	docs := 0
	for {
		var node yaml.Node
		err := dec.Decode(&node)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: %w", errFileStoreNotText, err)
		}
		docs++
	}
	if docs == 0 {
		return fmt.Errorf("%w: empty YAML document", errFileStoreNotText)
	}
	return nil
}

func isValidSnapshotText(data []byte) bool {
	return validateSnapshotText(data) == nil
}

func (f *fileStore) Write(ctx context.Context, key string, data []byte) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if f.dir == "" {
		return errFileStoreEmptyDir
	}
	if err := validateFileStoreKey(key); err != nil {
		return err
	}
	if err := validateSnapshotText(data); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if existing, collides := f.caseCollision(key); collides {
		return fmt.Errorf("%w: %q collides with existing key %q on a case-insensitive file system", errFileStoreInvalid, key, existing)
	}
	if err := os.MkdirAll(f.dir, 0o755); err != nil {
		return fmt.Errorf("gameserver: create store directory %q: %w", f.dir, err)
	}
	f.sweepOnce.Do(func() { savefile.SweepStaleTemps(f.dir) })

	if err := savefile.WriteWithBackup(f.dir, f.primaryPath(key), f.backupPath(key), data, isValidSnapshotText); err != nil {
		return fmt.Errorf("gameserver: write snapshot %q: %w", key, err)
	}
	return nil
}

func (f *fileStore) Read(ctx context.Context, key string) ([]byte, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if f.dir == "" {
		return nil, errFileStoreEmptyDir
	}
	if err := validateFileStoreKey(key); err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(f.primaryPath(key))
	if err == nil && isValidSnapshotText(data) {
		return data, nil
	}
	bak, bakErr := os.ReadFile(f.backupPath(key))
	if bakErr == nil && isValidSnapshotText(bak) {
		return bak, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		if errors.Is(bakErr, os.ErrNotExist) {
			return nil, fmt.Errorf("gameserver: read snapshot %q: %w", key, os.ErrNotExist)
		}
		if bakErr != nil {
			return nil, fmt.Errorf("gameserver: read backup snapshot %q: %w", key, bakErr)
		}
		return nil, fmt.Errorf("gameserver: read backup snapshot %q: %w", key, validateSnapshotText(bak))
	}
	if err != nil {
		return nil, fmt.Errorf("gameserver: read snapshot %q: %w", key, err)
	}
	return nil, fmt.Errorf("gameserver: read snapshot %q: %w", key, validateSnapshotText(data))
}
