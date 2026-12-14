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

	"github.com/nsgo-dev/game/pkg/online/gameserver"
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
