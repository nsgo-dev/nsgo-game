package gameserver_test

import (
	"bytes"
	"context"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
)

type memoryStore struct {
	mu      sync.Mutex
	data    map[string][]byte
	writes  []storeWrite
	writeFn func(ctx context.Context, key string, data []byte) error
	wroteCh chan storeWrite
}

type storeWrite struct {
	key  string
	data []byte
	at   time.Time
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		data:    make(map[string][]byte),
		wroteCh: make(chan storeWrite, 64),
	}
}

func (s *memoryStore) Write(ctx context.Context, key string, data []byte) error {
	if s.writeFn != nil {
		if err := s.writeFn(ctx, key, data); err != nil {
			return err
		}
	}
	cp := bytes.Clone(data)
	rec := storeWrite{key: key, data: cp, at: time.Now()}
	s.mu.Lock()
	s.data[key] = cp
	s.writes = append(s.writes, rec)
	s.mu.Unlock()
	select {
	case s.wroteCh <- rec:
	default:
	}
	return nil
}

func (s *memoryStore) Read(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.data[key]
	if !ok {
		return nil, os.ErrNotExist
	}
	return bytes.Clone(b), nil
}

func (s *memoryStore) writeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.writes)
}

// waitUntil polls cond until it holds, failing the test with message after a generous deadline.
func waitUntil(t *testing.T, cond func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal(message)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestAutosaveCoalescesDirtyMarks(t *testing.T) {
	store := newMemoryStore()
	var version int
	var snapshots atomic.Int32

	as := &gameserver.Autosave{
		Every: 40 * time.Millisecond,
		Store: store,
		Snapshot: func(key string) ([]byte, error) {
			snapshots.Add(1)
			return fmt.Appendf(nil, "version: 1\nkey: %s\nstep: %d\n", key, version), nil
		},
	}

	// The autosave clock moves only when Update advances it, so whether the three marking ticks land within Every no longer depends on how fast the runner's timer fires (Windows runners can stretch 10ms ticks well past 40ms).
	start := time.Now()
	var elapsed atomic.Int64
	gameserver.SetAutosaveClock(as, func() time.Time { return start.Add(time.Duration(elapsed.Load())) })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const settleTicks = 5
	var ticks atomic.Int32
	settled := make(chan struct{})
	m := &gameserver.Match{
		Name: "coalesce",
		Rate: 100,
		Update: func(_ time.Duration) {
			n := int(ticks.Add(1))
			if n <= 3 {
				version = n
				// Repeated marks on the same key before Every elapses must coalesce.
				for range 5 {
					as.MarkDirty("world.yaml")
				}
			}
			// From the last marking tick on, a full interval passes per tick: the first mark comes due right after tick 3's Update, and the later ticks show a clean key is not written again.
			if n >= 3 {
				elapsed.Add(int64(as.Every))
			}
			if n == 3+settleTicks {
				close(settled)
			}
		},
	}
	as.Attach(m)

	done := make(chan error, 1)
	go func() { done <- (&gameserver.Runner{Matches: []*gameserver.Match{m}}).Run(ctx) }()

	select {
	case rec := <-store.wroteCh:
		if rec.key != "world.yaml" {
			t.Fatalf("wrote key %q, want world.yaml", rec.key)
		}
		if !strings.Contains(string(rec.data), "step: 3") {
			t.Fatalf("snapshot = %q, want latest step: 3", rec.data)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for coalesced autosave write")
	}

	// Wait for several more intervals to pass on the autosave clock so a redundant write of the clean key would have been queued.
	select {
	case <-settled:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the match to tick past the write")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Runner.Run: %v", err)
	}
	if got := snapshots.Load(); got != 1 {
		t.Fatalf("snapshots = %d, want 1", got)
	}
	if got := store.writeCount(); got != 1 {
		t.Fatalf("store writes = %d, want 1", got)
	}
}

func TestAutosaveCoalescesPendingWriterQueueLatestWins(t *testing.T) {
	gate := make(chan struct{})
	firstStarted := make(chan struct{}, 1)
	store := newMemoryStore()
	var writeSeq atomic.Int32
	store.writeFn = func(_ context.Context, _ string, _ []byte) error {
		if writeSeq.Add(1) == 1 {
			firstStarted <- struct{}{}
			<-gate
		}
		return nil
	}

	var step atomic.Int32
	as := &gameserver.Autosave{
		Every: time.Hour,
		Store: store,
		Snapshot: func(key string) ([]byte, error) {
			return fmt.Appendf(nil, `{"key":%q,"step":%d}`, key, step.Load()), nil
		},
	}

	// Trigger write #1 in background (will block on gate).
	step.Store(1)
	as.MarkDirty("town.json")
	flush1Done := make(chan error, 1)
	go func() { flush1Done <- as.Flush(context.Background()) }()
	<-firstStarted

	// While write #1 is in flight, queue step 2, then supersede it with step 3.
	step.Store(2)
	as.MarkDirty("town.json")
	flush2Done := make(chan error, 1)
	go func() { flush2Done <- as.Flush(context.Background()) }()
	// A Flush waits on its writes only once it has queued its snapshot, so two waiting Flushes mean step 2 is pending behind write #1.
	waitUntil(t, func() bool { return gameserver.AutosaveFlushWaiters(as) == 2 }, "flush 2 never queued step 2")
	step.Store(3)
	as.MarkDirty("town.json")
	flush3Done := make(chan error, 1)
	go func() { flush3Done <- as.Flush(context.Background()) }()
	waitUntil(t, func() bool { return gameserver.AutosaveFlushWaiters(as) == 3 }, "flush 3 never queued step 3")

	close(gate)
	for i, ch := range []chan error{flush1Done, flush2Done, flush3Done} {
		if err := <-ch; err != nil {
			t.Fatalf("flush %d: %v", i+1, err)
		}
	}

	// Only write #1 (in flight) and write #3 (coalesced latest pending) should have run.
	if got := store.writeCount(); got != 2 {
		t.Fatalf("store writes = %d, want 2 (in-flight + coalesced latest)", got)
	}
	raw, err := store.Read(context.Background(), "town.json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"step":3`) {
		t.Fatalf("stored data = %q, want step 3", raw)
	}
}

func TestAutosaveSnapshotBetweenTicksRace(t *testing.T) {
	// Deliberately unsynchronized world state: any snapshot running off the
	// match goroutine while Update mutates world will trip go test -race.
	type worldState struct {
		Tick   int            `json:"tick"`
		Check  int            `json:"check"`
		Scores map[string]int `json:"scores"`
	}
	world := &worldState{Scores: map[string]int{"ada": 0}}
	// The deadline only guards against a hung Flush: each one writes and syncs a file, which on a loaded CI machine's network disk has taken over 2 seconds.
	const flushTimeout = 30 * time.Second

	dir := t.TempDir()
	store := gameserver.FileStore(dir)
	var snapCount atomic.Int32
	as := &gameserver.Autosave{
		Every: 25 * time.Millisecond,
		Store: store,
		Snapshot: func(_ string) ([]byte, error) {
			snapCount.Add(1)
			// Invariant: Check must always equal Tick*2 (no half-tick state).
			if world.Check != world.Tick*2 || world.Scores["ada"] != world.Tick {
				return nil, fmt.Errorf("inconsistent mid-tick state: %+v", world)
			}
			return json.Marshal(world)
		},
		OnError: func(key string, err error) {
			t.Errorf("unexpected autosave error for %q: %v", key, err)
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var flushedOnStop atomic.Bool
	m := &gameserver.Match{
		Name: "persistent-world",
		Rate: 120,
		Update: func(_ time.Duration) {
			// Split the mutation across multiple statements to expose any concurrent reader.
			world.Tick++
			world.Check = world.Tick * 2
			world.Scores["ada"] = world.Tick
			as.MarkDirty("world.json")
		},
		OnStop: func() {
			flushCtx, flushCancel := context.WithTimeout(context.Background(), flushTimeout)
			defer flushCancel()
			if err := as.Flush(flushCtx); err != nil {
				t.Errorf("OnStop Flush: %v", err)
			}
			flushedOnStop.Store(true)
		},
	}
	as.Attach(m)

	runDone := make(chan error, 1)
	go func() { runDone <- (&gameserver.Runner{Matches: []*gameserver.Match{m}}).Run(ctx) }()
	// Stops the runner before the test returns on any path, a failed mid-run Flush included, and before t.TempDir is removed (cleanups run last in, first out): a writer still running after the test would report into a finished t and panic the whole test binary.
	stop := sync.OnceValue(func() error {
		cancel()
		return <-runDone
	})
	t.Cleanup(func() { _ = stop() })

	// Issue concurrent external Flushes while the match is actively ticking.
	for range 3 {
		time.Sleep(25 * time.Millisecond)
		fctx, fcancel := context.WithTimeout(context.Background(), flushTimeout)
		if err := as.Flush(fctx); err != nil {
			fcancel()
			t.Fatalf("mid-run Flush: %v", err)
		}
		fcancel()
	}

	if err := stop(); err != nil {
		t.Fatalf("Runner.Run: %v", err)
	}
	if !flushedOnStop.Load() {
		t.Fatal("OnStop did not run")
	}
	if snapCount.Load() < 3 {
		t.Fatalf("expected at least 3 snapshots, got %d", snapCount.Load())
	}

	raw, err := store.Read(context.Background(), "world.json")
	if err != nil {
		t.Fatalf("FileStore.Read: %v", err)
	}
	var loaded worldState
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if loaded.Tick != world.Tick || loaded.Check != world.Tick*2 || loaded.Scores["ada"] != world.Tick {
		t.Fatalf("loaded = %+v, want final tick %d", loaded, world.Tick)
	}
}

func TestAutosaveBackgroundWriteDoesNotBlockUpdate(t *testing.T) {
	writeStarted := make(chan struct{}, 1)
	unblockWrite := make(chan struct{})
	store := newMemoryStore()
	store.writeFn = func(_ context.Context, _ string, _ []byte) error {
		select {
		case writeStarted <- struct{}{}:
		default:
		}
		<-unblockWrite
		return nil
	}

	as := &gameserver.Autosave{
		Every: 10 * time.Millisecond,
		Store: store,
		Snapshot: func(_ string) ([]byte, error) {
			return []byte("version: 1\nok: true\n"), nil
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var ticks atomic.Int32
	m := &gameserver.Match{
		Name: "nonblocking",
		Rate: 100,
		Update: func(_ time.Duration) {
			if ticks.Add(1) == 1 {
				as.MarkDirty("world.yaml")
			}
		},
	}
	as.Attach(m)

	done := make(chan error, 1)
	go func() { done <- (&gameserver.Runner{Matches: []*gameserver.Match{m}}).Run(ctx) }()

	select {
	case <-writeStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for background write to start")
	}

	// While Store.Write is blocked indefinitely, Update must keep ticking freely.
	before := ticks.Load()
	deadline := time.Now().Add(2 * time.Second)
	for ticks.Load() < before+15 {
		if time.Now().After(deadline) {
			close(unblockWrite)
			cancel()
			t.Fatalf("Update stalled while Store.Write was blocked (ticks stayed at %d)", ticks.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}

	close(unblockWrite)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Runner.Run: %v", err)
	}
}

func TestAutosaveRetriesFailingStoreWithBackoffAndLatestWins(t *testing.T) {
	const every = 25 * time.Millisecond
	// The autosave clock moves only in Update, one fifth of Every per tick, and stands still from a snapshot until its failed write has scheduled the retry (OnError), so the gaps between attempts are exactly the backoff delays however late the runner's timer or the writer goroutine runs.
	start := time.Now()
	var elapsed atomic.Int64
	var writing atomic.Bool
	clock := func() time.Time { return start.Add(time.Duration(elapsed.Load())) }

	store := newMemoryStore()
	var attempts atomic.Int32
	var attemptTimesMu sync.Mutex
	var attemptTimes []time.Time
	storeErr := errors.New("disk temporarily unavailable")

	store.writeFn = func(_ context.Context, _ string, _ []byte) error {
		attemptTimesMu.Lock()
		attemptTimes = append(attemptTimes, clock())
		attemptTimesMu.Unlock()
		if attempts.Add(1) <= 2 {
			return storeErr
		}
		return nil
	}

	var errCount atomic.Int32
	var state atomic.Int32
	state.Store(1)

	as := &gameserver.Autosave{
		Every: every,
		Store: store,
		Snapshot: func(_ string) ([]byte, error) {
			writing.Store(true)
			return fmt.Appendf(nil, `{"state":%d}`, state.Load()), nil
		},
		OnError: func(key string, err error) {
			if key != "world.json" || !errors.Is(err, storeErr) {
				t.Errorf("OnError(%q, %v), want world.json and storeErr", key, err)
			}
			// Mutate state after the failed write; the retry must snapshot the newer state.
			state.Store(int32(errCount.Add(1)) + 1)
			writing.Store(false)
		},
	}
	gameserver.SetAutosaveClock(as, clock)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var marked atomic.Bool
	m := &gameserver.Match{
		Name: "retry",
		Rate: 200,
		Update: func(_ time.Duration) {
			if marked.CompareAndSwap(false, true) {
				as.MarkDirty("world.json")
			}
			if !writing.Load() {
				elapsed.Add(int64(every / 5))
			}
		},
	}
	as.Attach(m)

	done := make(chan error, 1)
	go func() { done <- (&gameserver.Runner{Matches: []*gameserver.Match{m}}).Run(ctx) }()

	select {
	case rec := <-store.wroteCh:
		if !strings.Contains(string(rec.data), `"state":3`) {
			t.Fatalf("recovered write = %q, want latest state 3", rec.data)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for retry to succeed")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Runner.Run: %v", err)
	}

	if got := errCount.Load(); got != 2 {
		t.Fatalf("OnError count = %d, want 2", got)
	}
	attemptTimesMu.Lock()
	defer attemptTimesMu.Unlock()
	if len(attemptTimes) != 3 {
		t.Fatalf("attempts = %d, want 3", len(attemptTimes))
	}
	// The first retry waits Every and the second doubles it.
	firstGap := attemptTimes[1].Sub(attemptTimes[0])
	secondGap := attemptTimes[2].Sub(attemptTimes[1])
	if firstGap != every || secondGap != 2*every {
		t.Fatalf("backoff gaps = %v, %v, want %v, %v", firstGap, secondGap, every, 2*every)
	}
}

func TestAutosaveFlushHonorsContext(t *testing.T) {
	t.Run("already canceled", func(t *testing.T) {
		store := newMemoryStore()
		as := &gameserver.Autosave{
			Every: time.Hour,
			Store: store,
			Snapshot: func(_ string) ([]byte, error) {
				t.Error("Snapshot should not run when ctx is already canceled")
				return []byte("{}"), nil
			},
		}
		as.MarkDirty("world.json")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := as.Flush(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("Flush(canceled) = %v, want context.Canceled", err)
		}
	})

	t.Run("deadline expires while store blocks", func(t *testing.T) {
		unblock := make(chan struct{})
		defer close(unblock)

		store := newMemoryStore()
		store.writeFn = func(ctx context.Context, _ string, _ []byte) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-unblock:
				return nil
			}
		}
		as := &gameserver.Autosave{
			Every: time.Hour,
			Store: store,
			Snapshot: func(_ string) ([]byte, error) {
				return []byte("version: 1\n"), nil
			},
		}
		as.MarkDirty("world.yaml")

		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		start := time.Now()
		err := as.Flush(ctx)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Flush(timeout) = %v, want context.DeadlineExceeded", err)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("Flush took %v after 40ms deadline", elapsed)
		}
	})

	t.Run("deadline expires even when store ignores ctx", func(t *testing.T) {
		unblock := make(chan struct{})
		store := newMemoryStore()
		store.writeFn = func(_ context.Context, _ string, _ []byte) error {
			<-unblock
			return nil
		}
		as := &gameserver.Autosave{
			Every: time.Hour,
			Store: store,
			Snapshot: func(_ string) ([]byte, error) {
				return []byte("version: 1\n"), nil
			},
		}
		as.MarkDirty("world.yaml")

		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		err := as.Flush(ctx)
		close(unblock)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Flush(timeout) = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("flush returns write error and preserves dirty state", func(t *testing.T) {
		store := newMemoryStore()
		fail := true
		boom := errors.New("write failed")
		store.writeFn = func(_ context.Context, _ string, _ []byte) error {
			if fail {
				return boom
			}
			return nil
		}
		as := &gameserver.Autosave{
			Every: time.Hour,
			Store: store,
			Snapshot: func(_ string) ([]byte, error) {
				return []byte(`{"ok":true}`), nil
			},
		}
		as.MarkDirty("world.json")
		if err := as.Flush(context.Background()); !errors.Is(err, boom) {
			t.Fatalf("first Flush err = %v, want %v", err, boom)
		}

		// Key must remain dirty so a subsequent Flush retries immediately (ignoring backoff).
		fail = false
		if err := as.Flush(context.Background()); err != nil {
			t.Fatalf("second Flush err = %v, want nil", err)
		}
		if _, err := store.Read(context.Background(), "world.json"); err != nil {
			t.Fatalf("Read after recovery: %v", err)
		}
	})
}

func TestFileStoreAtomicWriteBackupAndCrashRecovery(t *testing.T) {
	dir := t.TempDir()
	store := gameserver.FileStore(dir)
	ctx := context.Background()

	// Missing key returns os.ErrNotExist.
	if _, err := store.Read(ctx, "world.yaml"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Read missing err = %v, want os.ErrNotExist", err)
	}

	// Stale temp file left by a prior crash is swept on first Write; fresh temp survives.
	staleTmp := filepath.Join(dir, ".save-stale.tmp")
	freshTmp := filepath.Join(dir, ".save-fresh.tmp")
	for _, p := range []string{staleTmp, freshTmp} {
		if err := os.WriteFile(p, []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(staleTmp, old, old); err != nil {
		t.Fatal(err)
	}

	v1 := []byte("version: 1\nworld: overworld\ntick: 10\n")
	if err := store.Write(ctx, "world.yaml", v1); err != nil {
		t.Fatalf("Write v1: %v", err)
	}
	if _, err := os.Stat(staleTmp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale temp file survived: %v", err)
	}
	if _, err := os.Stat(freshTmp); err != nil {
		t.Fatalf("fresh temp file removed: %v", err)
	}

	got, err := store.Read(ctx, "world.yaml")
	if err != nil || !bytes.Equal(got, v1) {
		t.Fatalf("Read v1 = (%q, %v), want %q", got, err, v1)
	}

	// Second write rotates v1 to world.yaml.bak.
	v2 := []byte("version: 1\nworld: overworld\ntick: 20\n")
	if err := store.Write(ctx, "world.yaml", v2); err != nil {
		t.Fatalf("Write v2: %v", err)
	}
	bak, err := os.ReadFile(filepath.Join(dir, "world.yaml.bak"))
	if err != nil || !bytes.Equal(bak, v1) {
		t.Fatalf("backup = (%q, %v), want %q", bak, err, v1)
	}

	// Simulate crash mid-write leaving truncated/corrupted primary: Read falls back to .bak.
	primary := filepath.Join(dir, "world.yaml")
	for name, broken := range map[string][]byte{
		"empty":          {},
		"truncated JSON": []byte(`{"tick":`),
		"binary garbage": {0x00, 0xff, 0xfe, 0x01},
	} {
		t.Run("corrupt_primary_"+name, func(t *testing.T) {
			if err := os.WriteFile(primary, broken, 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := store.Read(ctx, "world.yaml")
			if err != nil || !bytes.Equal(got, v1) {
				t.Fatalf("Read with %s primary = (%q, %v), want backup %q", name, got, err, v1)
			}
		})
	}

	// Writing over a corrupted primary must NOT overwrite the valid .bak with the corrupted bytes.
	if err := os.WriteFile(primary, []byte(`{"broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	v3 := []byte("version: 1\nworld: overworld\ntick: 30\n")
	if err := store.Write(ctx, "world.yaml", v3); err != nil {
		t.Fatalf("Write v3 over corrupt primary: %v", err)
	}
	bak, err = os.ReadFile(filepath.Join(dir, "world.yaml.bak"))
	if err != nil || !bytes.Equal(bak, v1) {
		t.Fatalf("backup after corrupt primary = (%q, %v), want v1 preserved", bak, err)
	}

	// Simulate crash leaving primary missing altogether: Read still recovers .bak.
	if err := os.Remove(primary); err != nil {
		t.Fatal(err)
	}
	got, err = store.Read(ctx, "world.yaml")
	if err != nil || !bytes.Equal(got, v1) {
		t.Fatalf("Read with missing primary = (%q, %v), want backup %q", got, err, v1)
	}
}

func TestFileStoreRefusesBinaryGobAndInvalidKeys(t *testing.T) {
	dir := t.TempDir()
	store := gameserver.FileStore(dir)
	ctx := context.Background()

	// Seed a valid JSON snapshot.
	validJSON := []byte(`{"version":1,"town":"Harbor"}`)
	if err := store.Write(ctx, "town.json", validJSON); err != nil {
		t.Fatal(err)
	}

	// Encode a struct with encoding/gob and verify FileStore refuses it without touching town.json.
	var gobBuf bytes.Buffer
	if err := gob.NewEncoder(&gobBuf).Encode(struct {
		Version int
		Town    string
	}{Version: 1, Town: "Harbor"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Write(ctx, "town.json", gobBuf.Bytes()); err == nil {
		t.Fatal("FileStore.Write accepted encoding/gob binary payload, want error")
	}
	if err := store.Write(ctx, "town.json", []byte(`{"unclosed`)); err == nil {
		t.Fatal("FileStore.Write accepted malformed JSON, want error")
	}
	if err := store.Write(ctx, "town.json", nil); err == nil {
		t.Fatal("FileStore.Write accepted empty snapshot, want error")
	}

	// Original valid JSON must remain untouched.
	got, err := store.Read(ctx, "town.json")
	if err != nil || !bytes.Equal(got, validJSON) {
		t.Fatalf("town.json after rejected writes = (%q, %v), want %q", got, err, validJSON)
	}

	// Invalid keys and case collisions are rejected.
	for _, bad := range []string{"", "../escape.yaml", "a/b.yaml", "world.bak", "world.TMP", "CON", "Town.json"} {
		if err := store.Write(ctx, bad, validJSON); err == nil {
			t.Errorf("FileStore.Write(%q) = nil, want error", bad)
		}
	}
	if err := gameserver.FileStore("").Write(ctx, "world.yaml", validJSON); err == nil {
		t.Error("FileStore(\"\").Write = nil, want error")
	}
}

func TestAutosaveConcurrentFlushWaitsForInProgressSnapshot(t *testing.T) {
	store := newMemoryStore()
	snapStarted := make(chan struct{})
	releaseSnap := make(chan struct{})
	var inSnap atomic.Int32
	var snapOnce sync.Once

	as := &gameserver.Autosave{
		Every: time.Hour,
		Store: store,
		Snapshot: func(key string) ([]byte, error) {
			if inSnap.Add(1) > 1 {
				t.Errorf("Snapshot invoked concurrently for %q", key)
			}
			defer inSnap.Add(-1)
			snapOnce.Do(func() {
				close(snapStarted)
				<-releaseSnap
			})
			return []byte("version: 1\nworld: ok\n"), nil
		},
	}

	as.MarkDirty("world.yaml")
	flush1Done := make(chan error, 1)
	go func() { flush1Done <- as.Flush(context.Background()) }()
	<-snapStarted

	// Second Flush arrives while Flush #1 is inside Snapshot (after clearing dirty
	// and before enqueueing the write). It must NOT return nil before the write completes.
	flush2Done := make(chan error, 1)
	go func() { flush2Done <- as.Flush(context.Background()) }()

	select {
	case err := <-flush2Done:
		close(releaseSnap)
		t.Fatalf("second Flush returned prematurely (%v) while first Snapshot was still running", err)
	case <-time.After(30 * time.Millisecond):
	}

	close(releaseSnap)
	if err := <-flush1Done; err != nil {
		t.Fatalf("flush1: %v", err)
	}
	if err := <-flush2Done; err != nil {
		t.Fatalf("flush2: %v", err)
	}
	if _, err := store.Read(context.Background(), "world.yaml"); err != nil {
		t.Fatalf("Read after concurrent flushes: %v", err)
	}
}

func TestAutosaveCanceledFirstFlushDoesNotPoisonSecondFlush(t *testing.T) {
	blockA := make(chan struct{})
	aStarted := make(chan struct{}, 1)
	store := newMemoryStore()
	store.writeFn = func(ctx context.Context, key string, _ []byte) error {
		if key == "a.yaml" {
			select {
			case aStarted <- struct{}{}:
			default:
			}
			<-blockA
			return nil
		}
		return ctx.Err()
	}

	as := &gameserver.Autosave{
		Every: time.Hour,
		Store: store,
		Snapshot: func(key string) ([]byte, error) {
			return fmt.Appendf(nil, "version: 1\nkey: %s\n", key), nil
		},
	}

	// Queue a.yaml (blocks writer) and b.yaml (waits in pending) under Flush #1, then cancel it once both are queued.
	as.MarkDirty("a.yaml")
	as.MarkDirty("b.yaml")
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	flush1Done := make(chan error, 1)
	go func() { flush1Done <- as.Flush(ctx1) }()
	<-aStarted
	waitUntil(t, func() bool { return gameserver.AutosaveFlushWaiters(as) == 1 }, "flush 1 never queued its writes")
	cancel1()
	if err := <-flush1Done; !errors.Is(err, context.Canceled) {
		close(blockA)
		t.Fatalf("flush1 err = %v, want context.Canceled", err)
	}

	// Flush #2 has a live context and waits for the still-pending b.yaml; a.yaml stays blocked until it has taken over b.yaml's write.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	flush2Done := make(chan error, 1)
	go func() { flush2Done <- as.Flush(ctx2) }()
	waitUntil(t, func() bool { return gameserver.AutosaveFlushWaiters(as) == 1 }, "flush 2 never started waiting")

	close(blockA)
	if err := <-flush2Done; err != nil {
		t.Fatalf("flush2 poisoned by expired flush1 context: %v", err)
	}
	if _, err := store.Read(context.Background(), "b.yaml"); err != nil {
		t.Fatalf("b.yaml missing after flush2: %v", err)
	}
}

func TestAutosaveFlushAbortedOnSnapshotPanic(t *testing.T) {
	store := newMemoryStore()
	var panicCount atomic.Int32
	as := &gameserver.Autosave{
		Every: time.Hour,
		Store: store,
		Snapshot: func(_ string) ([]byte, error) {
			panic("snapshot boom")
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	started := make(chan struct{}, 1)
	m := &gameserver.Match{
		Name: "panic-snap",
		Rate: 60,
		Update: func(_ time.Duration) {
			as.MarkDirty("world.yaml")
			select {
			case started <- struct{}{}:
			default:
			}
		},
	}
	as.Attach(m)

	runner := &gameserver.Runner{
		Matches: []*gameserver.Match{m},
		OnPanic: func(_ gameserver.Panic) gameserver.PanicAction {
			panicCount.Add(1)
			return gameserver.StopMatch
		},
	}
	runDone := make(chan error, 1)
	go func() { runDone <- runner.Run(ctx) }()
	<-started

	flushCtx, flushCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer flushCancel()
	err := as.Flush(flushCtx)
	if err == nil {
		t.Fatal("Flush returned nil when Snapshot panicked, want error")
	}

	cancel()
	if err := <-runDone; err != nil {
		t.Fatalf("Runner.Run: %v", err)
	}
	if got := panicCount.Load(); got != 1 {
		t.Fatalf("OnPanic count = %d, want 1", got)
	}
}

func TestAutosaveDrainIntegration(t *testing.T) {
	dir := t.TempDir()
	store := gameserver.FileStore(dir)
	var tick atomic.Int32
	as := &gameserver.Autosave{
		Every: time.Hour,
		Store: store,
		Snapshot: func(_ string) ([]byte, error) {
			return fmt.Appendf(nil, "version: 1\ntick: %d\n", tick.Load()), nil
		},
	}

	runCtx, cancelRunner := context.WithCancel(context.Background())
	ticked := make(chan struct{}, 1)
	m := &gameserver.Match{
		Name: "drain-world",
		Rate: 100,
		Update: func(_ time.Duration) {
			tick.Add(1)
			as.MarkDirty("world.yaml")
			select {
			case ticked <- struct{}{}:
			default:
			}
		},
		OnStop: func() {
			flushCtx, flushCancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer flushCancel()
			if err := as.Flush(flushCtx); err != nil {
				t.Errorf("OnStop Flush: %v", err)
			}
		},
	}
	as.Attach(m)

	runnerDone := make(chan error, 1)
	go func() { runnerDone <- (&gameserver.Runner{Matches: []*gameserver.Match{m}}).Run(runCtx) }()
	<-ticked

	drain := &gameserver.Drain{Deadline: 2 * time.Second}
	if err := drain.Run(context.Background(), func() {
		cancelRunner()
		if err := <-runnerDone; err != nil {
			t.Errorf("Runner.Run: %v", err)
		}
	}); err != nil {
		t.Fatalf("Drain.Run: %v", err)
	}

	raw, err := store.Read(context.Background(), "world.yaml")
	if err != nil {
		t.Fatalf("FileStore.Read after drain: %v", err)
	}
	want := fmt.Sprintf("version: 1\ntick: %d\n", tick.Load())
	if string(raw) != want {
		t.Fatalf("persisted snapshot = %q, want %q", raw, want)
	}
}

func TestFileStoreReadMissingPrimaryWithCorruptBackupReturnsError(t *testing.T) {
	dir := t.TempDir()
	store := gameserver.FileStore(dir)
	if err := os.WriteFile(filepath.Join(dir, "world.json.bak"), []byte(`{"corrupt`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := store.Read(context.Background(), "world.json")
	if err == nil {
		t.Fatal("Read returned nil for missing primary + corrupt backup, want error")
	}
	if errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Read returned os.ErrNotExist (%v) when corrupt backup exists, want corruption error", err)
	}
}

func TestAutosaveFlushKeyFromUpdateNonBlocking(t *testing.T) {
	writeStarted := make(chan struct{}, 1)
	unblockWrite := make(chan struct{})
	store := newMemoryStore()
	store.writeFn = func(_ context.Context, _ string, _ []byte) error {
		select {
		case writeStarted <- struct{}{}:
		default:
		}
		<-unblockWrite
		return nil
	}

	// Unsynchronized match-owned state: FlushKey must snapshot synchronously on
	// the match goroutine before Update removes the character, and must never
	// touch this map from another goroutine or after removal.
	type charState struct {
		Gold int    `json:"gold"`
		Zone string `json:"zone"`
	}
	chars := map[string]*charState{
		"char:ada": {Gold: 100, Zone: "hub"},
	}

	var snapCalls atomic.Int32
	as := &gameserver.Autosave{
		Every: time.Hour,
		Store: store,
		Snapshot: func(key string) ([]byte, error) {
			snapCalls.Add(1)
			c, ok := chars[key]
			if !ok {
				return nil, fmt.Errorf("missing character %q", key)
			}
			return json.Marshal(c)
		},
		OnError: func(key string, err error) {
			t.Errorf("unexpected OnError(%q, %v)", key, err)
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var ticks atomic.Int32
	flushChReady := make(chan (<-chan error), 1)
	m := &gameserver.Match{
		Name: "hub",
		Rate: 100,
		Update: func(_ time.Duration) {
			n := ticks.Add(1)
			if n == 1 {
				chars["char:ada"].Gold = 150
				as.MarkDirty("char:ada")
			}
			if n == 2 {
				chars["char:ada"].Gold = 200
				chars["char:ada"].Zone = "dungeon"
				done := as.FlushKey("char:ada")
				// Remove the player immediately after FlushKey, as a real logout or transfer does.
				delete(chars, "char:ada")
				flushChReady <- done
			}
		},
	}
	as.Attach(m)

	runDone := make(chan error, 1)
	go func() { runDone <- (&gameserver.Runner{Matches: []*gameserver.Match{m}}).Run(ctx) }()

	var flushCh <-chan error
	select {
	case flushCh = <-flushChReady:
	case <-time.After(2 * time.Second):
		close(unblockWrite)
		t.Fatal("timed out waiting for FlushKey inside Update")
	}

	select {
	case <-writeStarted:
	case <-time.After(2 * time.Second):
		close(unblockWrite)
		t.Fatal("timed out waiting for background write to start")
	}

	// While Store.Write is blocked, Update must keep ticking freely without stalling.
	before := ticks.Load()
	waitUntil(t, func() bool { return ticks.Load() >= before+15 }, "Update stalled while FlushKey write was blocked")

	// FlushKey completion channel must not resolve before Store.Write finishes.
	select {
	case err := <-flushCh:
		close(unblockWrite)
		t.Fatalf("FlushKey completed prematurely with %v", err)
	default:
	}

	// Read-your-writes on the standalone Autosave sees the in-flight snapshot.
	raw, err := as.Load(context.Background(), "char:ada")
	if err != nil {
		close(unblockWrite)
		t.Fatalf("Autosave.Load while in-flight: %v", err)
	}
	if !strings.Contains(string(raw), `"gold":200`) || !strings.Contains(string(raw), `"zone":"dungeon"`) {
		close(unblockWrite)
		t.Fatalf("Autosave.Load = %q, want gold:200 zone:dungeon", raw)
	}

	close(unblockWrite)
	select {
	case err := <-flushCh:
		if err != nil {
			t.Fatalf("FlushKey err = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for FlushKey completion")
	}

	cancel()
	if err := <-runDone; err != nil {
		t.Fatalf("Runner.Run: %v", err)
	}
	if got := snapCalls.Load(); got != 1 {
		t.Fatalf("Snapshot calls = %d, want 1", got)
	}
	stored, err := store.Read(context.Background(), "char:ada")
	if err != nil {
		t.Fatalf("store.Read: %v", err)
	}
	if !strings.Contains(string(stored), `"gold":200`) {
		t.Fatalf("stored = %q, want gold:200", stored)
	}
}

func TestAutosaveFlushKeyErrorsDoNotTriggerGhostRetries(t *testing.T) {
	t.Run("snapshot error", func(t *testing.T) {
		store := newMemoryStore()
		snapBoom := errors.New("encode failed")
		var onErrCalls atomic.Int32
		as := &gameserver.Autosave{
			Every: time.Hour,
			Store: store,
			Snapshot: func(_ string) ([]byte, error) {
				return nil, snapBoom
			},
			OnError: func(key string, err error) {
				if key != "char:1" || !errors.Is(err, snapBoom) {
					t.Errorf("OnError(%q, %v), want char:1 and snapBoom", key, err)
				}
				onErrCalls.Add(1)
			},
		}

		as.MarkDirty("char:1")
		if err := <-as.FlushKey("char:1"); !errors.Is(err, snapBoom) {
			t.Fatalf("FlushKey err = %v, want %v", err, snapBoom)
		}
		if got := onErrCalls.Load(); got != 1 {
			t.Fatalf("OnError calls = %d, want 1", got)
		}
		// FlushKey cleared dirty and must not leave ghost retries behind.
		if err := as.Flush(context.Background()); err != nil {
			t.Fatalf("Flush after failed FlushKey = %v, want nil", err)
		}
	})

	t.Run("write error", func(t *testing.T) {
		writeBoom := errors.New("db unavailable")
		store := newMemoryStore()
		store.writeFn = func(_ context.Context, _ string, _ []byte) error {
			return writeBoom
		}
		var snaps atomic.Int32
		var onErrCalls atomic.Int32
		as := &gameserver.Autosave{
			Every: time.Hour,
			Store: store,
			Snapshot: func(_ string) ([]byte, error) {
				snaps.Add(1)
				return []byte(`{"gold":50}`), nil
			},
			OnError: func(key string, err error) {
				if key != "char:1" || !errors.Is(err, writeBoom) {
					t.Errorf("OnError(%q, %v), want char:1 and writeBoom", key, err)
				}
				onErrCalls.Add(1)
			},
		}

		if err := <-as.FlushKey("char:1"); !errors.Is(err, writeBoom) {
			t.Fatalf("FlushKey err = %v, want %v", err, writeBoom)
		}
		waitUntil(t, func() bool { return onErrCalls.Load() == 1 }, "OnError never fired for failed FlushKey write")

		// Failed bytes must not remain in Load after the failure completes.
		if _, err := as.Load(context.Background(), "char:1"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Load after failed FlushKey = %v, want os.ErrNotExist", err)
		}
		// Flush must not re-snapshot the removed key.
		if err := as.Flush(context.Background()); err != nil {
			t.Fatalf("Flush after failed FlushKey = %v, want nil", err)
		}
		if got := snaps.Load(); got != 1 {
			t.Fatalf("Snapshot calls = %d, want 1", got)
		}
	})
}

func TestSaveQueueRoomTransferReadYourWrites(t *testing.T) {
	type character struct {
		Gold int    `json:"gold"`
		Room string `json:"room"`
	}

	firstWriteStarted := make(chan struct{}, 1)
	releaseFirstWrite := make(chan struct{})
	var activeWrites atomic.Int32
	var writeSeq atomic.Int32
	var writtenOrderMu sync.Mutex
	var writtenGolds []int

	baseStore := newMemoryStore()
	if err := baseStore.Write(context.Background(), "char:ada", []byte(`{"gold":50,"room":"hub"}`)); err != nil {
		t.Fatal(err)
	}
	baseStore.writeFn = func(_ context.Context, key string, data []byte) error {
		if activeWrites.Add(1) > 1 {
			t.Errorf("concurrent Store.Write for %q", key)
		}
		defer activeWrites.Add(-1)

		var c character
		if err := json.Unmarshal(data, &c); err != nil {
			return err
		}
		writtenOrderMu.Lock()
		writtenGolds = append(writtenGolds, c.Gold)
		writtenOrderMu.Unlock()

		if writeSeq.Add(1) == 1 {
			select {
			case firstWriteStarted <- struct{}{}:
			default:
			}
			<-releaseFirstWrite
		}
		return nil
	}

	queue := gameserver.NewSaveQueue(baseStore)

	// Match 1: Hub owns Ada initially, mutates her gold to 150, flushes her from
	// Update, removes her from hub state, and signals transfer to Dungeon.
	hubChars := map[string]*character{
		"char:ada": {Gold: 50, Room: "hub"},
	}
	hubSave := &gameserver.Autosave{
		Every: time.Hour,
		Store: queue,
		Snapshot: func(key string) ([]byte, error) {
			c, ok := hubChars[key]
			if !ok {
				return nil, fmt.Errorf("hub missing %q", key)
			}
			return json.Marshal(c)
		},
	}

	// Match 2: Dungeon receives Ada while Hub's write is still blocked in-flight.
	dungeonChars := map[string]*character{}
	dungeonSave := &gameserver.Autosave{
		Every: time.Hour,
		Store: queue,
		Snapshot: func(key string) ([]byte, error) {
			c, ok := dungeonChars[key]
			if !ok {
				return nil, fmt.Errorf("dungeon missing %q", key)
			}
			return json.Marshal(c)
		},
	}

	hubDoneCh := make(chan (<-chan error), 1)
	dungeonDoneCh := make(chan (<-chan error), 1)
	transferToDungeon := make(chan struct{}, 1)

	var hubTicked atomic.Bool
	hubMatch := &gameserver.Match{
		Name: "hub",
		Rate: 100,
		Update: func(_ time.Duration) {
			if hubTicked.CompareAndSwap(false, true) {
				hubChars["char:ada"].Gold = 150
				hubChars["char:ada"].Room = "dungeon"
				done := hubSave.FlushKey("char:ada")
				delete(hubChars, "char:ada")
				hubDoneCh <- done
				transferToDungeon <- struct{}{}
			}
		},
	}
	hubSave.Attach(hubMatch)

	dungeonMatch := &gameserver.Match{
		Name: "dungeon",
		Rate: 100,
		Update: func(_ time.Duration) {
			select {
			case <-transferToDungeon:
				// Wait until Hub's write is actually in-flight (blocked in baseStore.Write),
				// then load through the shared queue (read-your-writes for in-flight write).
				<-firstWriteStarted
				raw, err := dungeonSave.Load(context.Background(), "char:ada")
				if err != nil {
					t.Errorf("dungeon Load: %v", err)
					return
				}
				var c character
				if err := json.Unmarshal(raw, &c); err != nil {
					t.Errorf("dungeon Unmarshal: %v", err)
					return
				}
				if c.Gold != 150 || c.Room != "dungeon" {
					t.Errorf("dungeon loaded stale state %+v, want {Gold:150 Room:dungeon}", c)
					return
				}
				c.Gold = 225
				dungeonChars["char:ada"] = &c
				// Queue Dungeon's newer write while Hub's write is still in-flight.
				dungeonDoneCh <- dungeonSave.FlushKey("char:ada")
			default:
			}
		},
	}
	dungeonSave.Attach(dungeonMatch)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runDone := make(chan error, 1)
	go func() {
		runDone <- (&gameserver.Runner{Matches: []*gameserver.Match{hubMatch, dungeonMatch}}).Run(ctx)
	}()

	var hubFlush, dungeonFlush <-chan error
	select {
	case hubFlush = <-hubDoneCh:
	case <-time.After(2 * time.Second):
		close(releaseFirstWrite)
		t.Fatal("timed out waiting for hub FlushKey")
	}
	select {
	case dungeonFlush = <-dungeonDoneCh:
	case <-time.After(2 * time.Second):
		close(releaseFirstWrite)
		t.Fatal("timed out waiting for dungeon FlushKey")
	}

	// While Hub's gold=150 is still in-flight and Dungeon's gold=225 is pending behind it,
	// Load must return the newest pending state (gold=225).
	raw, err := queue.Load(context.Background(), "char:ada")
	if err != nil {
		close(releaseFirstWrite)
		t.Fatalf("queue.Load pending: %v", err)
	}
	var pendingChar character
	if err := json.Unmarshal(raw, &pendingChar); err != nil {
		close(releaseFirstWrite)
		t.Fatal(err)
	}
	if pendingChar.Gold != 225 {
		close(releaseFirstWrite)
		t.Fatalf("queue.Load pending gold = %d, want 225", pendingChar.Gold)
	}

	// Unblock Store.Write and verify both flushes complete in strict order.
	close(releaseFirstWrite)
	if err := <-hubFlush; err != nil {
		t.Fatalf("hub FlushKey err = %v", err)
	}
	if err := <-dungeonFlush; err != nil {
		t.Fatalf("dungeon FlushKey err = %v", err)
	}

	cancel()
	if err := <-runDone; err != nil {
		t.Fatalf("Runner.Run: %v", err)
	}

	writtenOrderMu.Lock()
	gotGolds := append([]int(nil), writtenGolds...)
	writtenOrderMu.Unlock()
	if len(gotGolds) != 2 || gotGolds[0] != 150 || gotGolds[1] != 225 {
		t.Fatalf("Store.Write gold sequence = %v, want [150 225]", gotGolds)
	}

	finalRaw, err := baseStore.Read(context.Background(), "char:ada")
	if err != nil {
		t.Fatalf("baseStore.Read: %v", err)
	}
	var finalChar character
	if err := json.Unmarshal(finalRaw, &finalChar); err != nil {
		t.Fatal(err)
	}
	if finalChar.Gold != 225 || finalChar.Room != "dungeon" {
		t.Fatalf("final stored state = %+v, want {Gold:225 Room:dungeon}", finalChar)
	}
}

func TestSaveQueueOfflineWriterReadYourWritesAndOrdering(t *testing.T) {
	type playerProfile struct {
		Gold int      `json:"gold"`
		Mail []string `json:"mail"`
	}

	blockerStarted := make(chan struct{}, 1)
	releaseBlocker := make(chan struct{})
	baseStore := newMemoryStore()
	// Seed stale on-disk copy (gold=20, no mail).
	if err := baseStore.Write(context.Background(), "char:bob", []byte(`{"gold":20,"mail":[]}`)); err != nil {
		t.Fatal(err)
	}
	baseStore.writeFn = func(_ context.Context, key string, _ []byte) error {
		if key == "blocker.json" {
			select {
			case blockerStarted <- struct{}{}:
			default:
			}
			<-releaseBlocker
		}
		return nil
	}

	queue := gameserver.NewSaveQueue(baseStore)

	// Stall the writer on an unrelated key so Bob's logout write stays pending in queue.
	blockerDone := queue.Enqueue("blocker.json", []byte(`{"ok":true}`))
	<-blockerStarted

	hubProfiles := map[string]*playerProfile{
		"char:bob": {Gold: 100, Mail: []string{}},
	}
	hubSave := &gameserver.Autosave{
		Every: time.Hour,
		Store: queue,
		Snapshot: func(key string) ([]byte, error) {
			return json.Marshal(hubProfiles[key])
		},
	}

	logoutDoneCh := make(chan (<-chan error), 1)
	var loggedOut atomic.Bool
	hubMatch := &gameserver.Match{
		Name: "hub-logout",
		Rate: 100,
		Update: func(_ time.Duration) {
			if loggedOut.CompareAndSwap(false, true) {
				hubProfiles["char:bob"].Gold = 100
				done := hubSave.FlushKey("char:bob")
				delete(hubProfiles, "char:bob")
				logoutDoneCh <- done
			}
		},
	}
	hubSave.Attach(hubMatch)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- (&gameserver.Runner{Matches: []*gameserver.Match{hubMatch}}).Run(ctx) }()

	var logoutDone <-chan error
	select {
	case logoutDone = <-logoutDoneCh:
	case <-time.After(2 * time.Second):
		close(releaseBlocker)
		t.Fatal("timed out waiting for logout FlushKey")
	}

	// Offline mail service (outside any match) loads Bob while his logout write is still queued.
	raw, err := queue.Load(context.Background(), "char:bob")
	if err != nil {
		close(releaseBlocker)
		t.Fatalf("offline Load: %v", err)
	}
	var bob playerProfile
	if err := json.Unmarshal(raw, &bob); err != nil {
		close(releaseBlocker)
		t.Fatal(err)
	}
	if bob.Gold != 100 {
		close(releaseBlocker)
		t.Fatalf("offline writer saw stale gold = %d, want pending 100", bob.Gold)
	}
	bob.Mail = append(bob.Mail, "welcome-gift")
	updated, err := json.Marshal(bob)
	if err != nil {
		close(releaseBlocker)
		t.Fatal(err)
	}
	mailDone := queue.Enqueue("char:bob", updated)

	// Another match loading Bob immediately after offline mail sees BOTH gold=100 and the mail.
	loginRaw, err := queue.Read(context.Background(), "char:bob")
	if err != nil {
		close(releaseBlocker)
		t.Fatalf("login Read: %v", err)
	}
	var loginBob playerProfile
	if err := json.Unmarshal(loginRaw, &loginBob); err != nil {
		close(releaseBlocker)
		t.Fatal(err)
	}
	if loginBob.Gold != 100 || len(loginBob.Mail) != 1 || loginBob.Mail[0] != "welcome-gift" {
		close(releaseBlocker)
		t.Fatalf("login Read = %+v, want gold=100 mail=[welcome-gift]", loginBob)
	}

	// Unblock writer; both the superseded logout FlushKey and the offline mail Enqueue complete cleanly.
	close(releaseBlocker)
	if err := <-blockerDone; err != nil {
		t.Fatalf("blocker err = %v", err)
	}
	if err := <-logoutDone; err != nil {
		t.Fatalf("logout FlushKey err = %v", err)
	}
	if err := <-mailDone; err != nil {
		t.Fatalf("offline mail Enqueue err = %v", err)
	}

	cancel()
	if err := <-runDone; err != nil {
		t.Fatalf("Runner.Run: %v", err)
	}

	persistedRaw, err := baseStore.Read(context.Background(), "char:bob")
	if err != nil {
		t.Fatalf("baseStore.Read: %v", err)
	}
	var persisted playerProfile
	if err := json.Unmarshal(persistedRaw, &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted.Gold != 100 || len(persisted.Mail) != 1 || persisted.Mail[0] != "welcome-gift" {
		t.Fatalf("persisted = %+v, want gold=100 mail=[welcome-gift]", persisted)
	}
}

func TestSaveQueuePerKeySerializationAndMonotonicOrder(t *testing.T) {
	var inFlight atomic.Int32
	var lastVersion atomic.Int64

	baseStore := newMemoryStore()
	baseStore.writeFn = func(_ context.Context, key string, data []byte) error {
		if inFlight.Add(1) > 1 {
			t.Errorf("concurrent Store.Write detected for %q", key)
		}
		defer inFlight.Add(-1)

		var payload struct {
			V int64 `json:"v"`
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			return err
		}
		prev := lastVersion.Swap(payload.V)
		if payload.V <= prev {
			t.Errorf("reordered write for %q: wrote v=%d after v=%d", key, payload.V, prev)
		}
		time.Sleep(time.Millisecond)
		return nil
	}

	queue := gameserver.NewSaveQueue(baseStore)

	// Sequentially assign strictly increasing versions across concurrent goroutines
	// (ordered by enqueue lock) so every enqueued version must land monotonically.
	const total = 60
	var seqMu sync.Mutex
	var nextV int64
	var wg sync.WaitGroup
	var doneChansMu sync.Mutex
	doneChans := make([]<-chan error, 0, total)

	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range total / 6 {
				seqMu.Lock()
				nextV++
				v := nextV
				buf := fmt.Appendf(nil, `{"v":%d}`, v)
				ch := queue.Enqueue("char:stress", buf)
				// Mutate caller buffer immediately after Enqueue to verify cloning.
				for i := range buf {
					buf[i] = 'X'
				}
				seqMu.Unlock()

				doneChansMu.Lock()
				doneChans = append(doneChans, ch)
				doneChansMu.Unlock()

				// Concurrent Load + caller mutation must never race or corrupt queued bytes.
				loaded, err := queue.Load(context.Background(), "char:stress")
				if err != nil {
					t.Errorf("Load: %v", err)
					return
				}
				var check struct {
					V int64 `json:"v"`
				}
				if err := json.Unmarshal(loaded, &check); err != nil {
					t.Errorf("Load returned corrupted JSON %q: %v", loaded, err)
					return
				}
				for i := range loaded {
					loaded[i] = 'Y'
				}
			}
		}()
	}
	wg.Wait()

	for i, ch := range doneChans {
		if err := <-ch; err != nil {
			t.Fatalf("enqueue %d err = %v", i, err)
		}
	}
	if err := queue.FlushKey(context.Background(), "char:stress"); err != nil {
		t.Fatalf("FlushKey: %v", err)
	}
	if got := lastVersion.Load(); got != total {
		t.Fatalf("final written version = %d, want %d", got, total)
	}
}

func TestSaveQueueWriteFlushAndFlushKeyHonorContext(t *testing.T) {
	t.Run("FileStore roundtrip and FlushKey", func(t *testing.T) {
		queue := gameserver.NewSaveQueue(gameserver.FileStore(t.TempDir()))
		ctx := context.Background()

		if err := queue.Write(ctx, "char.yaml", []byte("version: 1\ngold: 42\n")); err != nil {
			t.Fatalf("Write: %v", err)
		}
		got, err := queue.Load(ctx, "char.yaml")
		if err != nil || !strings.Contains(string(got), "gold: 42") {
			t.Fatalf("Load = (%q, %v), want gold: 42", got, err)
		}
		// FlushKey on a key with no pending writes returns nil immediately.
		if err := queue.FlushKey(ctx, "char.yaml"); err != nil {
			t.Fatalf("FlushKey idle: %v", err)
		}
	})

	t.Run("canceled Write does not poison later Flush", func(t *testing.T) {
		aStarted := make(chan struct{}, 1)
		blockA := make(chan struct{})
		store := newMemoryStore()
		store.writeFn = func(ctx context.Context, key string, _ []byte) error {
			if key == "a.yaml" {
				select {
				case aStarted <- struct{}{}:
				default:
				}
				<-blockA
				return nil
			}
			return ctx.Err()
		}

		queue := gameserver.NewSaveQueue(store)
		aDone := queue.Enqueue("a.yaml", []byte("version: 1\n"))
		<-aStarted

		ctx1, cancel1 := context.WithCancel(context.Background())
		writeErrCh := make(chan error, 1)
		go func() {
			writeErrCh <- queue.Write(ctx1, "b.yaml", []byte("version: 1\nkey: b\n"))
		}()
		waitUntil(t, func() bool {
			raw, err := queue.Load(context.Background(), "b.yaml")
			return err == nil && strings.Contains(string(raw), "key: b")
		}, "b.yaml never queued")

		cancel1()
		if err := <-writeErrCh; !errors.Is(err, context.Canceled) {
			close(blockA)
			t.Fatalf("canceled Write err = %v, want context.Canceled", err)
		}

		flushDone := make(chan error, 1)
		go func() {
			flushDone <- queue.Flush(context.Background())
		}()
		waitUntil(t, func() bool { return gameserver.SaveQueueFlushWaiters(queue) == 1 }, "Flush never registered waiter on queue")
		close(blockA)

		if err := <-aDone; err != nil {
			t.Fatalf("a.yaml err = %v", err)
		}
		if err := <-flushDone; err != nil {
			t.Fatalf("Flush poisoned by canceled Write: %v", err)
		}
		if _, err := store.Read(context.Background(), "b.yaml"); err != nil {
			t.Fatalf("b.yaml missing after Flush: %v", err)
		}
	})

	t.Run("FlushKey and Load honor canceled context", func(t *testing.T) {
		queue := gameserver.NewSaveQueue(newMemoryStore())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if _, err := queue.Load(ctx, "k"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Load(canceled) = %v, want context.Canceled", err)
		}
		if err := queue.Write(ctx, "k", []byte("{}")); !errors.Is(err, context.Canceled) {
			t.Fatalf("Write(canceled) = %v, want context.Canceled", err)
		}
		if err := queue.FlushKey(ctx, "k"); !errors.Is(err, context.Canceled) {
			t.Fatalf("FlushKey(canceled) = %v, want context.Canceled", err)
		}
		if err := queue.Flush(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("Flush(canceled) = %v, want context.Canceled", err)
		}
	})
}

func TestAutosaveSharedQueueFlushIsolation(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	baseStore := newMemoryStore()
	baseStore.writeFn = func(_ context.Context, key string, _ []byte) error {
		if key == "dungeon:1" {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
		return nil
	}

	queue := gameserver.NewSaveQueue(baseStore)
	asDungeon := &gameserver.Autosave{
		Every: time.Hour,
		Store: queue,
		Snapshot: func(_ string) ([]byte, error) {
			return []byte(`{"room":"dungeon"}`), nil
		},
	}
	asHub := &gameserver.Autosave{
		Every: time.Hour,
		Store: queue,
		Snapshot: func(_ string) ([]byte, error) {
			return []byte(`{"room":"hub"}`), nil
		},
	}

	dungeonDone := asDungeon.FlushKey("dungeon:1")
	<-started

	// asHub has no dirty or queued keys of its own, so asHub.Flush must return immediately
	// without waiting for asDungeon's blocked write.
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := asHub.Flush(ctx); err != nil {
		close(release)
		t.Fatalf("clean asHub.Flush blocked on unrelated dungeon write: %v", err)
	}

	// Once asHub queues its own FlushKey write, asHub.Flush waits for it too.
	_ = asHub.FlushKey("hub:1")
	hubFlushDone := make(chan error, 1)
	go func() { hubFlushDone <- asHub.Flush(context.Background()) }()
	waitUntil(t, func() bool { return gameserver.AutosaveFlushWaiters(asHub) == 1 }, "asHub.Flush did not wait for its FlushKey write")

	close(release)
	if err := <-dungeonDone; err != nil {
		t.Fatalf("dungeonDone: %v", err)
	}
	if err := <-hubFlushDone; err != nil {
		t.Fatalf("hubFlushDone: %v", err)
	}
}
