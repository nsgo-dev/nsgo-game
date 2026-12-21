package crashreport

import (
	"bytes"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

// DefaultLogCapacity is the number of recent log lines a LogRing keeps when
// NewLogRing receives capacity <= 0.
const DefaultLogCapacity = 256

// LogRing is a release-safe, fixed-capacity ring buffer of diagnostic LogLines.
// Unlike gamedebug's visual log, LogRing is never compiled out under -tags release.
// It is safe for concurrent use and allocates nothing on steady-state LogAt calls.
type LogRing struct {
	mu    sync.Mutex
	ring  []LogLine
	head  int
	count int
	now   func() time.Time
}

// NewLogRing returns a LogRing pre-allocated to hold capacity lines
// (DefaultLogCapacity when capacity <= 0).
func NewLogRing(capacity int) *LogRing {
	if capacity <= 0 {
		capacity = DefaultLogCapacity
	}
	return &LogRing{
		ring: make([]LogLine, capacity),
	}
}

// SetClock sets the clock used by Log and Write; time.Now when nil.
func (b *LogRing) SetClock(now func() time.Time) {
	b.mu.Lock()
	b.now = now
	b.mu.Unlock()
}

// Log appends a log entry stamped with the ring's clock (or time.Now).
func (b *LogRing) Log(level, category, message string) {
	b.mu.Lock()
	nowFn := b.now
	b.mu.Unlock()
	var ts time.Time
	if nowFn != nil {
		ts = nowFn()
	} else {
		ts = time.Now()
	}
	b.LogAt(ts, level, category, message)
}

// LogAt appends a log entry with an explicit timestamp. Steady-state calls do
// not allocate.
func (b *LogRing) LogAt(at time.Time, level, category, message string) {
	b.mu.Lock()
	if len(b.ring) > 0 {
		b.ring[b.head] = LogLine{
			Time:     at,
			Level:    level,
			Category: category,
			Message:  message,
		}
		b.head++
		if b.head == len(b.ring) {
			b.head = 0
		}
		if b.count < len(b.ring) {
			b.count++
		}
	}
	b.mu.Unlock()
}

// Write implements io.Writer so standard log and log/slog handlers can feed
// directly into a release-safe LogRing. Each non-empty line in p is recorded as
// a separate LogLine with level "info".
func (b *LogRing) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b.mu.Lock()
	nowFn := b.now
	b.mu.Unlock()
	var ts time.Time
	if nowFn != nil {
		ts = nowFn()
	} else {
		ts = time.Now()
	}
	rest := p
	for len(rest) > 0 {
		var line []byte
		if idx := bytes.IndexByte(rest, '\n'); idx >= 0 {
			line = rest[:idx]
			rest = rest[idx+1:]
		} else {
			line = rest
			rest = nil
		}
		line = bytes.TrimSuffix(line, []byte{'\r'})
		if len(line) == 0 {
			continue
		}
		b.LogAt(ts, "info", "", string(line))
	}
	return len(p), nil
}

// Snapshot returns a chronological copy (oldest to newest) of the buffered log lines.
func (b *LogRing) Snapshot() []LogLine {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.count == 0 {
		return nil
	}
	out := make([]LogLine, b.count)
	if b.count < len(b.ring) {
		copy(out, b.ring[:b.count])
		return out
	}
	n := copy(out, b.ring[b.head:])
	copy(out[n:], b.ring[:b.head])
	return out
}

// Reset clears buffered log lines without reallocating the ring buffer.
func (b *LogRing) Reset() {
	b.mu.Lock()
	clear(b.ring)
	b.head = 0
	b.count = 0
	b.mu.Unlock()
}

// Len returns the number of buffered log lines currently stored in b.
func (b *LogRing) Len() int {
	b.mu.Lock()
	n := b.count
	b.mu.Unlock()
	return n
}

// Cap returns the maximum number of log lines b holds before overwriting older entries.
func (b *LogRing) Cap() int {
	b.mu.Lock()
	n := len(b.ring)
	b.mu.Unlock()
	return n
}

// CollectEnvironment gathers release-safe OS, CPU, Go toolchain, build-info and
// optional GPU adapter diagnostics. It works identically under -tags release and
// imports no NSGo packages.
func CollectEnvironment(gpu *GPUAdapter) *Environment {
	env := &Environment{
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		NumCPU:    runtime.NumCPU(),
		GoVersion: runtime.Version(),
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi != nil {
		env.MainPath = bi.Main.Path
		env.MainVersion = bi.Main.Version
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				env.VCSRevision = s.Value
			case "vcs.time":
				env.VCSTime = s.Value
			case "vcs.modified":
				env.VCSModified = strings.EqualFold(s.Value, "true")
			case "-tags":
				env.BuildTags = s.Value
			}
		}
	}
	if gpu != nil && !gpu.IsZero() {
		cp := *gpu
		env.GPU = &cp
	}
	return env
}
