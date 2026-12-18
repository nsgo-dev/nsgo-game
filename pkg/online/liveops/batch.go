package liveops

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
	"github.com/nsgo-dev/nsgo/core"
)

// BatchStateVersion is the schema version of BatchProvider's JSON state sidecar file.
const BatchStateVersion = 1

// Default limits and timings for BatchOptions.
const (
	DefaultBatchMaxBytes       = 1 << 20 // 1 MiB
	DefaultBatchMaxAge         = 7 * 24 * time.Hour
	DefaultBatchMaxEvents      = 100
	DefaultBatchQueueBuffer    = 256
	DefaultBatchFlushInterval  = 30 * time.Second
	DefaultBatchInitialBackoff = 1 * time.Second
	DefaultBatchMaxBackoff     = 5 * time.Minute
	DefaultBatchJitterFraction = 0.25
	DefaultSessionTimeout      = 30 * time.Minute
)

// Sentinel errors returned by BatchProvider.
var (
	ErrBatchClosed    = errors.New("liveops: batch provider closed")
	ErrBatchQueueFull = errors.New("liveops: batch provider in-memory queue full")
)

// BatchSink receives a durable JSON-lines batch. Returning an error leaves the
// queue intact for a later retry.
type BatchSink func([]byte) error

// BatchOptions configures a durable, non-blocking BatchProvider created by
// NewBatchProviderWithOptions.
type BatchOptions struct {
	// Path is the durable JSON Lines queue file in the app's data directory. Required.
	Path string
	// StatePath stores the install ID, monotonic sequence counter and session state as versioned JSON.
	// Defaults to Path + ".state.json" when empty.
	StatePath string
	// Sink delivers one JSON Lines batch. Required unless Endpoint is set.
	Sink BatchSink
	// Endpoint is the collector's POST /v1/events URL. When set and Sink is nil,
	// BatchProvider uploads gzipped JSON Lines batches to Endpoint.
	Endpoint string
	// HTTPClient is used with Endpoint (defaults to a 15s timeout client).
	HTTPClient *http.Client
	// Token optionally returns the player's current bearer token for Endpoint.
	Token func() string
	// MaxBytes caps the on-disk queue file size in bytes (DefaultBatchMaxBytes when <= 0).
	// Oldest whole events are dropped first when exceeded.
	MaxBytes int
	// MaxAge drops queued events older than MaxAge (DefaultBatchMaxAge when 0; negative disables age expiry).
	MaxAge time.Duration
	// MaxBatchEvents is the maximum number of events uploaded per batch (DefaultBatchMaxEvents when <= 0).
	MaxBatchEvents int
	// QueueBuffer is the capacity of the non-blocking in-memory channel feeding the background worker (DefaultBatchQueueBuffer when <= 0).
	QueueBuffer int
	// FlushInterval triggers periodic background uploads (DefaultBatchFlushInterval when 0; negative disables periodic uploads).
	FlushInterval time.Duration
	// InitialBackoff is the initial retry delay after a failed upload (DefaultBatchInitialBackoff when <= 0).
	InitialBackoff time.Duration
	// MaxBackoff caps the exponential retry delay (DefaultBatchMaxBackoff when <= 0).
	MaxBackoff time.Duration
	// JitterFraction sets symmetric jitter on backoff delays in [0, 1] (DefaultBatchJitterFraction when 0; negative disables jitter).
	JitterFraction float64
	// SessionTimeout starts a new session ID after this much time in the background or idle (DefaultSessionTimeout when <= 0).
	SessionTimeout time.Duration
	// AppVersion, Platform and Locale are attached to every queued event (Platform defaults to runtime.GOOS when empty).
	AppVersion string
	Platform   string
	Locale     string
	// Limits optionally overrides property validation caps; zero uses analytics.DefaultLimits().
	Limits analytics.Limits
	// Now overrides the clock for tests (defaults to time.Now).
	Now func() time.Time
	// Rand overrides randomness for install/session IDs and retry jitter in tests (defaults to crypto/rand.Reader).
	Rand io.Reader
	// AgeGate, when set and in ChildMode, causes BatchProvider to send nothing (Send returns
	// ErrChildModeRestricted, Flush and background uploads become no-ops, and entering child mode
	// purges queued events and state).
	AgeGate *AgeGate
	// OnError optionally receives asynchronous disk or upload errors.
	OnError func(error)
}

type batchState struct {
	Version    int    `json:"version"`
	Install    string `json:"install"`
	Seq        uint64 `json:"seq"`
	Session    string `json:"session,omitempty"`
	LastActive string `json:"last_active,omitempty"`
}

type batchCmdKind int

const (
	cmdFlush batchCmdKind = iota
	cmdFlushAsync
	cmdPurge
	cmdPending
	cmdClose
)

type batchCmd struct {
	kind    batchCmdKind
	reply   chan error
	pending chan int
}

type uploadResult struct {
	gen uint64
	err error
}

type queuedEvent struct {
	gen uint64
	ev  Event
}

// BatchProvider is an AnalyticsProvider backed by a bounded JSON-lines queue.
// Providers created with NewBatchProviderWithOptions never block Send/Track on
// disk or network I/O, stamp install/session/seq/app/platform/locale context,
// enforce size and age caps, upload batches in the background with exponential
// backoff and jitter, flush on going to the background, and purge + rotate the
// install ID when consent is revoked.
type BatchProvider struct {
	// Legacy synchronous mode (NewBatchProvider) uses mu directly with no goroutine.
	async bool

	mu       sync.Mutex
	path     string
	maxBytes int
	sink     BatchSink

	// Async durable worker fields (NewBatchProviderWithOptions).
	statePath      string
	endpoint       string
	httpClient     *http.Client
	token          func() string
	maxAge         time.Duration
	maxBatchEvents int
	flushInterval  time.Duration
	initialBackoff time.Duration
	maxBackoff     time.Duration
	jitterFraction float64
	sessionTimeout time.Duration
	appVersion     string
	platform       string
	locale         string
	limits         analytics.Limits
	now            func() time.Time
	rand           io.Reader
	onError        func(error)

	metaMu         sync.Mutex
	closed         bool
	ageGate        *AgeGate
	unsubAge       func()
	sendGen        uint64
	installID      string
	sessionID      string
	seq            uint64
	lastActive     time.Time
	backgroundedAt time.Time

	inbox   chan queuedEvent
	cmdCh   chan batchCmd
	done    chan struct{}
	dropped atomic.Uint64

	// Worker-owned state (accessed only on run goroutine).
	pendingOnDisk int
	inFlightCount int
	purgeGen      uint64
	failures      int
	uploading     bool
	// asyncFlushPending records an OnBackground flush that arrived while an upload was in flight, so the upload's completion starts another one for the events queued after it.
	asyncFlushPending bool
	uploadCancel      context.CancelFunc
	uploadDone        chan uploadResult
	flushWaiters      []chan error
}

// NewBatchProvider returns a synchronous provider that queues events as JSON
// lines in the file at path, creating its directory, keeps at most maxBytes of
// them (1 MiB when zero), dropping the oldest whole events, and hands the queue
// to sink on Flush.
//
// For non-blocking background delivery, session/install context, backoff with
// jitter, age caps and HTTP collector upload, use NewBatchProviderWithOptions.
func NewBatchProvider(path string, maxBytes int, sink BatchSink) (*BatchProvider, error) {
	if path == "" || sink == nil {
		return nil, errors.New("liveops: batch provider needs path and sink")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultBatchMaxBytes
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return &BatchProvider{path: path, maxBytes: maxBytes, sink: sink}, nil
}

// NewBatchProviderWithOptions returns an asynchronous durable BatchProvider
// configured by opts. Call Close when the app exits to persist any remaining
// in-memory events to disk and stop the background worker.
func NewBatchProviderWithOptions(opts BatchOptions) (*BatchProvider, error) {
	if opts.Path == "" {
		return nil, errors.New("liveops: BatchOptions.Path is required")
	}
	if opts.Sink == nil && opts.Endpoint == "" {
		return nil, errors.New("liveops: BatchOptions requires Sink or Endpoint")
	}
	if err := os.MkdirAll(filepath.Dir(opts.Path), 0o755); err != nil {
		return nil, err
	}
	statePath := opts.StatePath
	if statePath == "" {
		statePath = opts.Path + ".state.json"
	}
	if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
		return nil, err
	}

	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultBatchMaxBytes
	}
	maxAge := opts.MaxAge
	if maxAge == 0 {
		maxAge = DefaultBatchMaxAge
	}
	maxBatchEvents := opts.MaxBatchEvents
	if maxBatchEvents <= 0 {
		maxBatchEvents = DefaultBatchMaxEvents
	}
	bufSize := opts.QueueBuffer
	if bufSize <= 0 {
		bufSize = DefaultBatchQueueBuffer
	}
	flushInterval := opts.FlushInterval
	if flushInterval == 0 {
		flushInterval = DefaultBatchFlushInterval
	}
	initialBackoff := opts.InitialBackoff
	if initialBackoff <= 0 {
		initialBackoff = DefaultBatchInitialBackoff
	}
	maxBackoff := opts.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = DefaultBatchMaxBackoff
	}
	if maxBackoff < initialBackoff {
		maxBackoff = initialBackoff
	}
	jitter := opts.JitterFraction
	if jitter == 0 {
		jitter = DefaultBatchJitterFraction
	} else if jitter < 0 {
		jitter = 0
	} else if jitter > 1 {
		jitter = 1
	}
	sessionTimeout := opts.SessionTimeout
	if sessionTimeout <= 0 {
		sessionTimeout = DefaultSessionTimeout
	}
	platform := opts.Platform
	if platform == "" {
		platform = runtime.GOOS
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	rnd := opts.Rand
	if rnd == nil {
		rnd = rand.Reader
	}
	httpClient := opts.HTTPClient
	if httpClient == nil && opts.Endpoint != "" {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}

	b := &BatchProvider{
		async:          true,
		path:           opts.Path,
		statePath:      statePath,
		maxBytes:       maxBytes,
		sink:           opts.Sink,
		endpoint:       opts.Endpoint,
		httpClient:     httpClient,
		token:          opts.Token,
		maxAge:         maxAge,
		maxBatchEvents: maxBatchEvents,
		flushInterval:  flushInterval,
		initialBackoff: initialBackoff,
		maxBackoff:     maxBackoff,
		jitterFraction: jitter,
		sessionTimeout: sessionTimeout,
		appVersion:     opts.AppVersion,
		platform:       platform,
		locale:         opts.Locale,
		limits:         opts.Limits,
		now:            nowFn,
		rand:           rnd,
		onError:        opts.OnError,
		ageGate:        opts.AgeGate,
		inbox:          make(chan queuedEvent, bufSize),
		cmdCh:          make(chan batchCmd, 16),
		done:           make(chan struct{}),
		uploadDone:     make(chan uploadResult, 1),
	}

	b.loadInitialState()
	b.pendingOnDisk = countQueueLines(b.path)

	go b.run()
	if opts.AgeGate != nil {
		unsub := opts.AgeGate.OnChange(func(_ AgeBand, childMode bool) {
			if childMode {
				_ = b.Purge()
			}
		})
		b.metaMu.Lock()
		b.unsubAge = unsub
		b.metaMu.Unlock()
	}
	return b, nil
}

// SetAgeGate attaches or replaces the AgeGate guarding this BatchProvider. When g is in
// ChildMode, Send returns ErrChildModeRestricted, Flush and background uploads send nothing,
// and transitioning into child mode purges queued events and persisted state.
func (b *BatchProvider) SetAgeGate(g *AgeGate) {
	if b == nil {
		return
	}
	b.metaMu.Lock()
	prevUnsub := b.unsubAge
	b.unsubAge = nil
	b.ageGate = g
	b.metaMu.Unlock()
	if prevUnsub != nil {
		prevUnsub()
	}
	if g != nil {
		unsub := g.OnChange(func(_ AgeBand, childMode bool) {
			if childMode {
				_ = b.Purge()
			}
		})
		b.metaMu.Lock()
		if b.closed || b.ageGate != g {
			b.metaMu.Unlock()
			unsub()
			return
		}
		b.unsubAge = unsub
		b.metaMu.Unlock()
		if g.ChildMode() {
			_ = b.Purge()
		}
	}
}

func (b *BatchProvider) isChildMode() bool {
	if b == nil {
		return false
	}
	b.metaMu.Lock()
	g := b.ageGate
	b.metaMu.Unlock()
	return g != nil && g.ChildMode()
}

func (b *BatchProvider) loadInitialState() {
	if data, err := os.ReadFile(b.statePath); err == nil && len(bytes.TrimSpace(data)) > 0 {
		if st, err := decodeBatchState(data); err == nil {
			b.installID = st.Install
			b.seq = st.Seq
			b.sessionID = st.Session
			if st.LastActive != "" {
				if ts, err := time.Parse(time.RFC3339Nano, st.LastActive); err == nil {
					b.lastActive = ts.UTC()
				}
			}
		}
	}
	// If state file was absent or corrupt while a queue file already exists,
	// recover install + max seq from the queue so retried uploads never collide.
	if b.installID == "" {
		if data, err := os.ReadFile(b.path); err == nil && len(data) > 0 {
			sc := bufio.NewScanner(bytes.NewReader(data))
			sc.Buffer(make([]byte, 0, 64<<10), b.maxBytes+64<<10)
			for sc.Scan() {
				line := bytes.TrimSpace(sc.Bytes())
				if len(line) == 0 {
					continue
				}
				var ev Event
				if err := json.Unmarshal(line, &ev); err != nil {
					continue
				}
				if ev.Install != "" {
					if b.installID == "" {
						b.installID = ev.Install
					}
					if ev.Install == b.installID && ev.Seq > b.seq {
						b.seq = ev.Seq
					}
				}
			}
		}
	}
	if b.installID == "" && !b.isChildMode() {
		b.installID = b.randomID()
	}
}

func decodeBatchState(data []byte) (batchState, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var st batchState
	if err := dec.Decode(&st); err != nil {
		return batchState{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return batchState{}, errors.New("liveops: trailing data in batch state")
	}
	if st.Version != BatchStateVersion {
		return batchState{}, fmt.Errorf("liveops: unsupported batch state version %d", st.Version)
	}
	if st.Install == "" {
		return batchState{}, errors.New("liveops: batch state missing install")
	}
	return st, nil
}

func encodeBatchState(st batchState) ([]byte, error) {
	st.Version = BatchStateVersion
	b, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// InstallID returns the current random per-install identifier. It is rotated
// whenever Purge is called on consent revocation.
func (b *BatchProvider) InstallID() string {
	b.metaMu.Lock()
	defer b.metaMu.Unlock()
	return b.installID
}

// SessionID returns the current active session identifier (empty until the
// first event is queued or after Purge).
func (b *BatchProvider) SessionID() string {
	b.metaMu.Lock()
	defer b.metaMu.Unlock()
	return b.sessionID
}

// Dropped returns how many events were dropped because the in-memory channel
// filled before the background writer could drain it.
func (b *BatchProvider) Dropped() uint64 {
	return b.dropped.Load()
}

// AttachLifecycle wires NSGo's app lifecycle into OnBackground and OnForeground
// so queued events flush when the app goes to the background and a new session
// starts after SessionTimeout spent in the background.
func (b *BatchProvider) AttachLifecycle(cx *core.Scope) {
	if cx == nil || !b.async {
		return
	}
	prev := core.Untracked(cx, cx.Env().Lifecycle)
	cx.Effect(func() {
		lc := cx.Env().Lifecycle()
		if lc == prev {
			return
		}
		wasBackground := prev == core.LifecycleBackground
		prev = lc
		switch lc {
		case core.LifecycleBackground:
			b.OnBackground()
		case core.LifecycleActive:
			if wasBackground {
				b.OnForeground()
			}
		}
	})
}

// OnBackground records the background timestamp and schedules an immediate
// non-blocking upload flush of queued events.
func (b *BatchProvider) OnBackground() {
	if !b.async || b.isChildMode() {
		return
	}
	b.metaMu.Lock()
	if b.closed {
		b.metaMu.Unlock()
		return
	}
	b.backgroundedAt = b.now().UTC()
	b.metaMu.Unlock()
	select {
	case b.cmdCh <- batchCmd{kind: cmdFlushAsync}:
	default:
	}
}

// OnForeground marks the app active again and rotates the session ID when the
// time spent in the background reached or exceeded SessionTimeout.
func (b *BatchProvider) OnForeground() {
	if !b.async {
		return
	}
	b.metaMu.Lock()
	defer b.metaMu.Unlock()
	if b.closed {
		return
	}
	if !b.backgroundedAt.IsZero() {
		now := b.now().UTC()
		if now.Sub(b.backgroundedAt) >= b.sessionTimeout {
			b.sessionID = ""
		}
		b.backgroundedAt = time.Time{}
	}
}

// Send validates ev, attaches install/session/seq/app/platform/locale context
// (in async mode), and queues it without blocking on disk or network I/O.
// When BatchOptions.AgeGate is in ChildMode, Send drops the event and returns ErrChildModeRestricted.
func (b *BatchProvider) Send(ev Event) error {
	if b.isChildMode() {
		return ErrChildModeRestricted
	}
	if !b.async {
		return b.sendSync(ev)
	}
	if err := analytics.ValidateEvent(ev, b.limits); err != nil {
		return err
	}
	if len(ev.Properties) > 0 {
		ev.Properties = maps.Clone(ev.Properties)
	} else {
		ev.Properties = nil
	}

	b.metaMu.Lock()
	if b.closed {
		b.metaMu.Unlock()
		return ErrBatchClosed
	}
	gen := b.sendGen
	now := ev.Time
	if now.IsZero() {
		now = b.now()
	}
	now = now.UTC()
	ev.Time = now

	if b.installID == "" {
		b.installID = b.randomID()
	}
	if b.sessionID == "" || (!b.lastActive.IsZero() && now.Sub(b.lastActive) >= b.sessionTimeout) {
		b.sessionID = b.randomID()
	}
	b.lastActive = now
	if ev.Install == "" {
		ev.Install = b.installID
	}
	if ev.Session == "" {
		ev.Session = b.sessionID
	}
	if ev.Seq == 0 {
		b.seq++
		ev.Seq = b.seq
	}
	if ev.AppVersion == "" {
		ev.AppVersion = b.appVersion
	}
	if ev.Platform == "" {
		ev.Platform = b.platform
	}
	if ev.Locale == "" {
		ev.Locale = b.locale
	}
	b.metaMu.Unlock()

	if b.isChildMode() {
		return ErrChildModeRestricted
	}

	select {
	case b.inbox <- queuedEvent{gen: gen, ev: ev}:
		return nil
	default:
		b.dropped.Add(1)
		return ErrBatchQueueFull
	}
}

func (b *BatchProvider) sendSync(ev Event) error {
	raw, e := json.Marshal(ev)
	if e != nil {
		return e
	}
	raw = append(raw, '\n')
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.isChildMode() {
		return ErrChildModeRestricted
	}
	f, e := os.OpenFile(b.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if e != nil {
		return e
	}
	defer func() { _ = f.Close() }()
	if _, e = f.Write(raw); e != nil {
		return e
	}
	st, e := f.Stat()
	if e != nil {
		return e
	}
	if st.Size() > int64(b.maxBytes) {
		data, e := os.ReadFile(b.path)
		if e != nil {
			return e
		}
		data = trimToMaxBytes(data, b.maxBytes)
		return os.WriteFile(b.path, data, 0o600)
	}
	return nil
}

func trimToMaxBytes(data []byte, maxBytes int) []byte {
	if len(data) <= maxBytes {
		return data
	}
	// Keep the newest maxBytes, then drop the partial event they start in, unless the cut falls exactly on an event boundary.
	cut := len(data) - maxBytes
	startsEvent := data[cut-1] == '\n'
	data = data[cut:]
	if !startsEvent {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		} else {
			return nil
		}
	}
	return data
}

// Flush drains queued events to disk and uploads all pending batches to the
// sink, returning the first sink error while leaving failed batches intact.
// When BatchOptions.AgeGate is in ChildMode, Flush is a no-op returning nil.
func (b *BatchProvider) Flush() error {
	if b.isChildMode() {
		return nil
	}
	if !b.async {
		return b.flushSync()
	}
	reply := make(chan error, 1)
	b.metaMu.Lock()
	closed := b.closed
	b.metaMu.Unlock()
	if closed {
		return ErrBatchClosed
	}
	select {
	case b.cmdCh <- batchCmd{kind: cmdFlush, reply: reply}:
	case <-b.done:
		return ErrBatchClosed
	}
	select {
	case err := <-reply:
		return err
	case <-b.done:
		return ErrBatchClosed
	}
}

func (b *BatchProvider) flushSync() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, e := os.ReadFile(b.path)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if len(data) == 0 {
		return nil
	}
	if e = b.sink(data); e != nil {
		return e
	}
	return os.WriteFile(b.path, nil, 0o600)
}

// Purge discards all buffered and on-disk queued events without sending them,
// deletes the queue and state files, resets the sequence counter and rotates
// the install ID, as required when a player revokes analytics consent.
func (b *BatchProvider) Purge() error {
	if !b.async {
		b.mu.Lock()
		defer b.mu.Unlock()
		if e := os.Remove(b.path); e != nil && !os.IsNotExist(e) {
			return e
		}
		return nil
	}
	reply := make(chan error, 1)
	select {
	case b.cmdCh <- batchCmd{kind: cmdPurge, reply: reply}:
	case <-b.done:
		return b.purgeClosed()
	}
	select {
	case err := <-reply:
		return err
	case <-b.done:
		return b.purgeClosed()
	}
}

func (b *BatchProvider) purgeClosed() error {
	childMode := b.isChildMode()
	b.metaMu.Lock()
	if childMode {
		b.installID = ""
	} else {
		b.installID = b.randomID()
	}
	b.sessionID = ""
	b.seq = 0
	b.lastActive = time.Time{}
	b.backgroundedAt = time.Time{}
	b.metaMu.Unlock()
	err1 := removeIfExists(b.path)
	err2 := removeIfExists(b.statePath)
	return errors.Join(err1, err2)
}

// Pending returns how many events are currently queued (in memory and on disk).
func (b *BatchProvider) Pending() int {
	if !b.async {
		b.mu.Lock()
		defer b.mu.Unlock()
		return countQueueLines(b.path)
	}
	ch := make(chan int, 1)
	select {
	case b.cmdCh <- batchCmd{kind: cmdPending, pending: ch}:
	case <-b.done:
		return countQueueLines(b.path)
	}
	select {
	case n := <-ch:
		return n
	case <-b.done:
		return countQueueLines(b.path)
	}
}

// Close flushes all in-memory events to the durable queue file on disk and
// stops the background worker goroutine. Safe to call more than once.
func (b *BatchProvider) Close() error {
	b.metaMu.Lock()
	unsub := b.unsubAge
	b.unsubAge = nil
	if !b.async {
		b.closed = true
		b.metaMu.Unlock()
		if unsub != nil {
			unsub()
		}
		return nil
	}
	if b.closed {
		b.metaMu.Unlock()
		if unsub != nil {
			unsub()
		}
		<-b.done
		return nil
	}
	b.closed = true
	b.metaMu.Unlock()
	if unsub != nil {
		unsub()
	}

	select {
	case b.cmdCh <- batchCmd{kind: cmdClose}:
	case <-b.done:
	}
	<-b.done
	return nil
}

// run is the single background worker owning all file I/O and retry scheduling.
func (b *BatchProvider) run() {
	defer close(b.done)

	var periodicTicker *time.Ticker
	var periodicCh <-chan time.Time
	if b.flushInterval > 0 {
		periodicTicker = time.NewTicker(b.flushInterval)
		periodicCh = periodicTicker.C
		defer periodicTicker.Stop()
	}

	var retryTimer *time.Timer
	var retryCh <-chan time.Time
	stopRetry := func() {
		if retryTimer != nil {
			if !retryTimer.Stop() {
				select {
				case <-retryTimer.C:
				default:
				}
			}
			retryTimer = nil
			retryCh = nil
		}
	}
	defer stopRetry()

	scheduleRetry := func() {
		delay := b.backoffDelay(b.failures)
		stopRetry()
		retryTimer = time.NewTimer(delay)
		retryCh = retryTimer.C
	}

	drainInboxToDisk := func() {
		var batch []Event
		for {
			select {
			case qe := <-b.inbox:
				if qe.gen == b.purgeGen {
					batch = append(batch, qe.ev)
				}
			default:
				goto doneDrain
			}
		}
	doneDrain:
		if len(batch) == 0 || b.isChildMode() {
			return
		}
		if err := b.appendEventsToDisk(batch); err != nil {
			b.reportErr(err)
		}
	}

	replyFlushWaiters := func(err error) {
		for _, ch := range b.flushWaiters {
			ch <- err
		}
		b.flushWaiters = nil
	}

	startUpload := func(force bool) {
		if b.isChildMode() {
			replyFlushWaiters(nil)
			return
		}
		if b.uploading {
			return
		}
		if !force && retryCh != nil {
			return
		}
		data, count, err := b.readUploadBatch()
		if err != nil {
			b.reportErr(err)
			replyFlushWaiters(err)
			return
		}
		if count == 0 {
			replyFlushWaiters(nil)
			return
		}
		b.uploading = true
		b.inFlightCount = count
		gen := b.purgeGen
		ctx, cancel := context.WithCancel(context.Background())
		b.uploadCancel = cancel
		go func(payload []byte, g uint64) {
			err := b.deliverBatch(ctx, payload)
			cancel()
			b.uploadDone <- uploadResult{gen: g, err: err}
		}(data, gen)
	}

	for {
		select {
		case qe := <-b.inbox:
			var batch []Event
			if qe.gen == b.purgeGen {
				batch = append(batch, qe.ev)
			}
			for len(batch) < b.maxBatchEvents {
				select {
				case next := <-b.inbox:
					if next.gen == b.purgeGen {
						batch = append(batch, next.ev)
					}
				default:
					goto persist
				}
			}
		persist:
			if len(batch) == 0 || b.isChildMode() {
				continue
			}
			if err := b.appendEventsToDisk(batch); err != nil {
				b.reportErr(err)
			}
			if b.pendingOnDisk >= b.maxBatchEvents && !b.uploading && retryCh == nil {
				startUpload(false)
			}

		case <-periodicCh:
			drainInboxToDisk()
			if b.pendingOnDisk > 0 {
				startUpload(false)
			}

		case <-retryCh:
			retryTimer = nil
			retryCh = nil
			drainInboxToDisk()
			if b.pendingOnDisk > 0 {
				startUpload(true)
			}

		case res := <-b.uploadDone:
			inFlight := b.inFlightCount
			b.inFlightCount = 0
			b.uploading = false
			b.uploadCancel = nil
			if res.gen != b.purgeGen {
				// Queue was purged while upload was in flight; ignore stale result,
				// but wake any post-purge Flush waiters or pending full batches.
				drainInboxToDisk()
				if len(b.flushWaiters) > 0 || (b.asyncFlushPending && b.pendingOnDisk > 0) {
					b.asyncFlushPending = false
					startUpload(true)
				} else if b.pendingOnDisk >= b.maxBatchEvents && retryCh == nil {
					startUpload(false)
				}
				continue
			}
			if res.err != nil {
				b.failures++
				b.reportErr(res.err)
				scheduleRetry()
				replyFlushWaiters(res.err)
				continue
			}
			b.failures = 0
			stopRetry()
			if err := b.removePrefixLines(inFlight); err != nil {
				b.reportErr(err)
				replyFlushWaiters(err)
				continue
			}
			drainInboxToDisk()
			if b.pendingOnDisk > 0 && (len(b.flushWaiters) > 0 || b.asyncFlushPending || b.pendingOnDisk >= b.maxBatchEvents) {
				b.asyncFlushPending = false
				startUpload(true)
			} else {
				b.asyncFlushPending = false
				replyFlushWaiters(nil)
			}

		case cmd := <-b.cmdCh:
			switch cmd.kind {
			case cmdFlush:
				drainInboxToDisk()
				stopRetry()
				b.flushWaiters = append(b.flushWaiters, cmd.reply)
				if !b.uploading {
					startUpload(true)
				}

			case cmdFlushAsync:
				drainInboxToDisk()
				stopRetry()
				if b.uploading {
					b.asyncFlushPending = true
				} else if b.pendingOnDisk > 0 {
					startUpload(true)
				}

			case cmdPending:
				drainInboxToDisk()
				cmd.pending <- b.pendingOnDisk

			case cmdPurge:
				// Discard any events already sitting in inbox before bumping sendGen.
				for {
					select {
					case <-b.inbox:
					default:
						goto drainedPurge
					}
				}
			drainedPurge:
				b.purgeGen++
				b.inFlightCount = 0
				b.failures = 0
				b.asyncFlushPending = false
				stopRetry()
				if b.uploadCancel != nil {
					b.uploadCancel()
				}
				childMode := b.isChildMode()
				b.metaMu.Lock()
				b.sendGen = b.purgeGen
				if childMode {
					b.installID = ""
				} else {
					b.installID = b.randomID()
				}
				b.sessionID = ""
				b.seq = 0
				b.lastActive = time.Time{}
				b.backgroundedAt = time.Time{}
				b.metaMu.Unlock()
				err1 := removeIfExists(b.path)
				err2 := removeIfExists(b.statePath)
				b.pendingOnDisk = 0
				replyFlushWaiters(nil)
				cmd.reply <- errors.Join(err1, err2)

			case cmdClose:
				stopRetry()
				if b.uploadCancel != nil {
					b.uploadCancel()
				}
				if b.uploading {
					inFlight := b.inFlightCount
					b.inFlightCount = 0
					res := <-b.uploadDone
					b.uploading = false
					b.uploadCancel = nil
					if res.gen == b.purgeGen && res.err == nil && inFlight > 0 {
						_ = b.removePrefixLines(inFlight)
					}
				}
				drainInboxToDisk()
				replyFlushWaiters(ErrBatchClosed)
				return
			}
		}
	}
}

func (b *BatchProvider) deliverBatch(ctx context.Context, payload []byte) error {
	if b.sink != nil {
		return b.sink(payload)
	}
	return analytics.PostBatch(ctx, b.httpClient, b.endpoint, b.token, payload)
}

func (b *BatchProvider) appendEventsToDisk(events []Event) error {
	var buf bytes.Buffer
	for _, ev := range events {
		raw, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		buf.Write(raw)
		buf.WriteByte('\n')
	}
	f, err := os.OpenFile(b.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		_ = f.Close()
		return err
	}
	st, statErr := f.Stat()
	closeErr := f.Close()
	if closeErr != nil {
		return closeErr
	}
	if statErr != nil {
		return statErr
	}
	b.pendingOnDisk += len(events)

	if st.Size() > int64(b.maxBytes) || b.maxAge > 0 {
		if err := b.compactQueue(); err != nil {
			return err
		}
	}
	return b.saveState()
}

func (b *BatchProvider) compactQueue() error {
	data, err := os.ReadFile(b.path)
	if os.IsNotExist(err) {
		b.pendingOnDisk = 0
		b.inFlightCount = 0
		return nil
	}
	if err != nil {
		return err
	}
	type keptLine struct {
		raw      []byte
		inFlight bool
	}
	var kept []keptLine
	totalBytes := 0
	var cutoff time.Time
	if b.maxAge > 0 {
		cutoff = b.now().UTC().Add(-b.maxAge)
	}
	changed := false
	origIdx := 0
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), len(data)+64<<10)
	for sc.Scan() {
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			changed = true
			continue
		}
		wasInFlight := origIdx < b.inFlightCount
		origIdx++
		if b.maxAge > 0 {
			var ev struct {
				Time time.Time `json:"time"`
			}
			if err := json.Unmarshal(raw, &ev); err != nil {
				changed = true
				continue
			}
			if !ev.Time.IsZero() && ev.Time.UTC().Before(cutoff) {
				changed = true
				continue
			}
		}
		line := make([]byte, len(raw)+1)
		copy(line, raw)
		line[len(raw)] = '\n'
		kept = append(kept, keptLine{raw: line, inFlight: wasInFlight})
		totalBytes += len(line)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	// Drop oldest whole events until totalBytes <= maxBytes.
	dropIdx := 0
	for totalBytes > b.maxBytes && dropIdx < len(kept) {
		totalBytes -= len(kept[dropIdx].raw)
		dropIdx++
		changed = true
	}
	kept = kept[dropIdx:]
	survivingInFlight := 0
	for _, line := range kept {
		if line.inFlight {
			survivingInFlight++
		}
	}
	b.pendingOnDisk = len(kept)
	if !changed {
		b.inFlightCount = survivingInFlight
		return nil
	}
	var out bytes.Buffer
	out.Grow(totalBytes)
	for _, line := range kept {
		out.Write(line.raw)
	}
	if err := writeFileAtomic(b.path, out.Bytes(), 0o600); err != nil {
		return err
	}
	b.inFlightCount = survivingInFlight
	return nil
}

func (b *BatchProvider) readUploadBatch() ([]byte, int, error) {
	if b.maxAge > 0 {
		if err := b.compactQueue(); err != nil {
			return nil, 0, err
		}
	}
	data, err := os.ReadFile(b.path)
	if os.IsNotExist(err) {
		b.pendingOnDisk = 0
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if len(data) == 0 {
		b.pendingOnDisk = 0
		return nil, 0, nil
	}
	var out bytes.Buffer
	count := 0
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), len(data)+64<<10)
	for sc.Scan() && count < b.maxBatchEvents {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		out.Write(line)
		out.WriteByte('\n')
		count++
	}
	return out.Bytes(), count, sc.Err()
}

func (b *BatchProvider) removePrefixLines(n int) error {
	if n <= 0 {
		return nil
	}
	data, err := os.ReadFile(b.path)
	if os.IsNotExist(err) {
		b.pendingOnDisk = 0
		return nil
	}
	if err != nil {
		return err
	}
	var rest bytes.Buffer
	skipped := 0
	remaining := 0
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), len(data)+64<<10)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if skipped < n {
			skipped++
			continue
		}
		rest.Write(line)
		rest.WriteByte('\n')
		remaining++
	}
	if err := sc.Err(); err != nil {
		return err
	}
	b.pendingOnDisk = remaining
	return writeFileAtomic(b.path, rest.Bytes(), 0o600)
}

func (b *BatchProvider) saveState() error {
	b.metaMu.Lock()
	st := batchState{
		Version: BatchStateVersion,
		Install: b.installID,
		Seq:     b.seq,
		Session: b.sessionID,
	}
	if !b.lastActive.IsZero() {
		st.LastActive = b.lastActive.UTC().Format(time.RFC3339Nano)
	}
	b.metaMu.Unlock()
	raw, err := encodeBatchState(st)
	if err != nil {
		return err
	}
	return writeFileAtomic(b.statePath, raw, 0o600)
}

func (b *BatchProvider) backoffDelay(failures int) time.Duration {
	if failures < 1 {
		failures = 1
	}
	delay := b.initialBackoff
	for i := 1; i < failures && delay < b.maxBackoff; i++ {
		if delay > b.maxBackoff/2 {
			delay = b.maxBackoff
			break
		}
		delay *= 2
	}
	if delay > b.maxBackoff {
		delay = b.maxBackoff
	}
	if b.jitterFraction > 0 {
		// Map random uint64 to [-1, +1] * jitterFraction.
		var raw [8]byte
		_, _ = io.ReadFull(b.rand, raw[:])
		u := float64(binary.LittleEndian.Uint64(raw[:])) / float64(^uint64(0))
		factor := 1.0 + b.jitterFraction*(2*u-1)
		delay = time.Duration(float64(delay) * factor)
		if delay < time.Millisecond {
			delay = time.Millisecond
		}
		if delay > b.maxBackoff {
			delay = b.maxBackoff
		}
	}
	return delay
}

func (b *BatchProvider) randomID() string {
	var buf [16]byte
	if _, err := io.ReadFull(b.rand, buf[:]); err != nil {
		binary.LittleEndian.PutUint64(buf[:8], uint64(b.now().UnixNano()))
	}
	return hex.EncodeToString(buf[:])
}

func (b *BatchProvider) reportErr(err error) {
	if b.onError != nil && err != nil {
		b.onError(err)
	}
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".analytics-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func removeIfExists(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func countQueueLines(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer func() { _ = f.Close() }()
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) > 0 {
			n++
		}
	}
	return n
}
