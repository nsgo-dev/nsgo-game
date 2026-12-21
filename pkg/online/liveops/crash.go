package liveops

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/atomicfile"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/crashreport"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
)

// DefaultHistorySize is the number of recent steps a CrashReporter keeps when CrashOptions.HistorySize is 0 or negative.
const DefaultHistorySize = 120

// DefaultLogCapacity is the default number of release-safe log lines kept by a LogRing.
const DefaultLogCapacity = crashreport.DefaultLogCapacity

// DefaultReplayTailSteps is the default rolling window length (5 seconds at 60 Hz) kept by NewReplayTailRecorder.
const DefaultReplayTailSteps = 300

// StepRecord describes one recorded step in a CrashReporter's fixed-size ring buffer. It is an alias for crashreport.StepRecord, so headless servers build the same schema without importing liveops.
type StepRecord = crashreport.StepRecord

// LogLine is one release-safe diagnostic log entry captured before a crash. It is an alias for crashreport.LogLine.
type LogLine = crashreport.LogLine

// LogRing is a release-safe, fixed-capacity ring buffer of diagnostic LogLines. It is an alias for crashreport.LogRing.
type LogRing = crashreport.LogRing

// GPUAdapter identifies the active graphics API and GPU adapter reported at runtime. It is an alias for crashreport.GPUAdapter.
type GPUAdapter = crashreport.GPUAdapter

// Environment describes the OS, CPU, Go runtime, build info and GPU adapter at crash time. It is an alias for crashreport.Environment.
type Environment = crashreport.Environment

// CrashReport is a JSON-marshalable snapshot built when a guarded callback panics. It is an alias for crashreport.CrashReport, so headless servers build the same schema without importing liveops.
type CrashReport = crashreport.CrashReport

// NewLogRing returns a release-safe LogRing pre-allocated to hold capacity lines (DefaultLogCapacity when capacity <= 0).
func NewLogRing(capacity int) *LogRing { return crashreport.NewLogRing(capacity) }

// CollectEnvironment gathers release-safe OS, CPU, Go runtime, build-info and optional GPU adapter diagnostics.
func CollectEnvironment(gpu *GPUAdapter) *Environment { return crashreport.CollectEnvironment(gpu) }

// ScrubCrashReport redacts OS user home paths, email addresses, bearer/auth/API tokens and forbidden PII metadata keys from r in place.
func ScrubCrashReport(r *CrashReport) { crashreport.ScrubPII(r) }

// ExportCrashBundle writes a scrubbed, deterministic offline diagnostic .zip archive for rep to w.
// PII is scrubbed unconditionally from a deep copy before writing, so rep is not mutated.
func ExportCrashBundle(w io.Writer, rep CrashReport) error {
	return crashreport.ExportBundle(w, rep)
}

// CrashOptions configures a CrashReporter.
type CrashOptions struct {
	// HistorySize is how many recent steps the ring buffer keeps; DefaultHistorySize (120) when <= 0.
	HistorySize int
	// Reporter receives every CrashReport produced by a recovered panic.
	Reporter func(CrashReport)
	// CaptureState optionally returns a JSON-marshalable snapshot of the game's state when a panic is caught.
	// When Consent is set and does not allow ConsentPurpose, CaptureState is never invoked.
	CaptureState func() any
	// Metadata holds initial key-value pairs copied into every CrashReport (such as app version, target OS or scene name).
	Metadata map[string]string
	// Logs attaches a shared release-safe LogRing whose buffered lines are copied into every CrashReport.
	// When nil and LogCapacity > 0, NewCrashReporter creates an internal LogRing of size LogCapacity.
	Logs *LogRing
	// LogCapacity configures an internal LogRing when Logs is nil.
	LogCapacity int
	// Environment optionally overrides the OS/CPU/build-info diagnostics attached to each CrashReport.
	// When nil, CollectEnvironment gathers current release-safe environment diagnostics at crash time.
	Environment *Environment
	// GPUAdapter optionally returns the active GPU adapter metadata at crash time.
	GPUAdapter func() GPUAdapter
	// CaptureReplayTail optionally returns a rolling last-N-ticks replay recording (for example ReplayTailRecorder.Recording) for deterministic crash reproduction.
	CaptureReplayTail func() *replay.Recording
	// Scrub optionally transforms each CrashReport before persisting to QueueDir and invoking Reporter.
	Scrub func(*CrashReport)
	// Rethrow re-panics with the recovered value after Reporter returns.
	Rethrow bool
	// QueueDir persists reports before Reporter runs so a process exit does not lose them. Empty disables the queue.
	QueueDir string
	// Now returns the clock time for CrashReport.Timestamp; time.Now when nil.
	Now func() time.Time
	// Consent optionally gates crash diagnostics on player consent. When non-nil and
	// Consent.Allowed(ConsentPurpose) is false, panics are still recovered (and rethrown when Rethrow is true),
	// but CaptureState is not called, no report is persisted to QueueDir, and Reporter is not invoked.
	Consent *Consent
	// ConsentPurpose is the purpose checked on Consent; CrashPurpose when empty.
	ConsentPurpose Purpose
	// AgeGate, when set and in ChildMode (or when Consent is linked to an AgeGate in ChildMode),
	// prevents CaptureState from being called and drops State snapshots from crash reports.
	AgeGate *AgeGate
}

// CrashReporter records recent simulation steps in a fixed-size ring buffer and catches panics in guarded callbacks or gameloop.Loop runs, building a CrashReport for the app's Reporter.
type CrashReporter struct {
	mu                sync.Mutex
	ring              []StepRecord
	head              int
	count             int
	step              uint64
	report            func(CrashReport)
	captureState      func() any
	metadata          map[string]string
	logs              *LogRing
	env               *Environment
	gpu               GPUAdapter
	captureGPU        func() GPUAdapter
	captureReplayTail func() *replay.Recording
	scrub             func(*CrashReport)
	rethrow           bool
	queueDir          string
	now               func() time.Time
	consent           *Consent
	consentPurpose    Purpose
	ageGate           *AgeGate
}

// CrashUploader delivers queued reports after the game starts again. Consent
// is checked before reading or uploading any report. When AgeGate is set and in
// ChildMode, State snapshots are cleared before Scrub and Upload. When Scrub is
// nil, crashreport.ScrubPII runs by default before Upload. A failed upload
// leaves the queue intact for a later retry.
type CrashUploader struct {
	QueueDir string
	Consent  func() bool
	AgeGate  *AgeGate
	Upload   func(CrashReport) error
	Scrub    func(*CrashReport)
}

// Flush uploads every queued report in lexical order and removes each file
// only after Upload succeeds. It is a no-op without consent or an uploader.
func (u CrashUploader) Flush() error {
	if u.Consent != nil && !u.Consent() {
		return nil
	}
	if u.Upload == nil || u.QueueDir == "" {
		return nil
	}
	entries, err := os.ReadDir(u.QueueDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(u.QueueDir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var report CrashReport
		if err := json.Unmarshal(data, &report); err != nil {
			continue
		}
		if u.AgeGate != nil && u.AgeGate.ChildMode() {
			report.State = nil
		}
		if u.Scrub != nil {
			u.Scrub(&report)
		} else {
			crashreport.ScrubPII(&report)
		}
		if err := u.Upload(report); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// NewCrashReporter returns a CrashReporter configured by opts, pre-allocating its step ring buffer so steady-state RecordStep calls perform no heap allocations.
func NewCrashReporter(opts CrashOptions) *CrashReporter {
	size := opts.HistorySize
	if size <= 0 {
		size = DefaultHistorySize
	}
	purpose := opts.ConsentPurpose
	if purpose == "" {
		purpose = CrashPurpose
	}
	logs := opts.Logs
	if logs == nil && opts.LogCapacity > 0 {
		logs = NewLogRing(opts.LogCapacity)
		if opts.Now != nil {
			logs.SetClock(opts.Now)
		}
	}
	return &CrashReporter{
		ring:              make([]StepRecord, size),
		report:            opts.Reporter,
		captureState:      opts.CaptureState,
		metadata:          copyStringMap(opts.Metadata),
		logs:              logs,
		env:               opts.Environment.Clone(),
		captureGPU:        opts.GPUAdapter,
		captureReplayTail: opts.CaptureReplayTail,
		scrub:             opts.Scrub,
		rethrow:           opts.Rethrow,
		queueDir:          opts.QueueDir,
		now:               opts.Now,
		consent:           opts.Consent,
		consentPurpose:    purpose,
		ageGate:           opts.AgeGate,
	}
}

// RecordStep appends a step to the ring buffer and returns its monotonic step number. It allocates nothing in steady state.
func (c *CrashReporter) RecordStep(dt time.Duration, summary string) uint64 {
	return c.RecordStepData(dt, summary, nil)
}

// RecordStepData appends a step with optional structured data to the ring buffer and returns its monotonic step number. It allocates nothing in steady state.
func (c *CrashReporter) RecordStepData(dt time.Duration, summary string, data any) uint64 {
	c.mu.Lock()
	c.step++
	s := c.step
	if len(c.ring) > 0 {
		c.ring[c.head] = StepRecord{
			Step:    s,
			DT:      dt,
			Summary: summary,
			Data:    data,
		}
		c.head++
		if c.head == len(c.ring) {
			c.head = 0
		}
		if c.count < len(c.ring) {
			c.count++
		}
	}
	c.mu.Unlock()
	return s
}

// Step returns the reporter's current monotonic step count.
func (c *CrashReporter) Step() uint64 {
	c.mu.Lock()
	s := c.step
	c.mu.Unlock()
	return s
}

// LastSteps returns a chronological copy (oldest to newest) of the buffered steps.
func (c *CrashReporter) LastSteps() []StepRecord {
	c.mu.Lock()
	steps := c.snapshotStepsLocked()
	c.mu.Unlock()
	return steps
}

// Reset clears the buffered steps without reallocating the ring buffer. The monotonic step counter continues from its current value.
func (c *CrashReporter) Reset() {
	c.mu.Lock()
	clear(c.ring)
	c.head = 0
	c.count = 0
	c.mu.Unlock()
}

// SetMetadata sets or updates a metadata key included in subsequent CrashReports.
func (c *CrashReporter) SetMetadata(key, value string) {
	c.mu.Lock()
	if c.metadata == nil {
		c.metadata = make(map[string]string)
	}
	c.metadata[key] = value
	c.mu.Unlock()
}

// DeleteMetadata removes a metadata key from subsequent CrashReports.
func (c *CrashReporter) DeleteMetadata(key string) {
	c.mu.Lock()
	delete(c.metadata, key)
	c.mu.Unlock()
}

// Log records a release-safe diagnostic log line into the reporter's LogRing,
// lazily creating a DefaultLogCapacity ring if neither CrashOptions.Logs nor
// CrashOptions.LogCapacity was provided. When CrashOptions.Now is nil, Log
// delegates to the ring's own clock.
func (c *CrashReporter) Log(level, category, message string) {
	c.mu.Lock()
	logs := c.logs
	nowFn := c.now
	if logs == nil {
		logs = NewLogRing(DefaultLogCapacity)
		if nowFn != nil {
			logs.SetClock(nowFn)
		}
		c.logs = logs
	}
	c.mu.Unlock()

	if nowFn != nil {
		logs.LogAt(nowFn(), level, category, message)
		return
	}
	logs.Log(level, category, message)
}

// LastLogs returns a chronological copy (oldest to newest) of the buffered
// release-safe log lines, or nil when no logs have been recorded.
func (c *CrashReporter) LastLogs() []LogLine {
	c.mu.Lock()
	logs := c.logs
	c.mu.Unlock()
	return logs.Snapshot()
}

// SetGPUAdapter records the active GPU adapter metadata included in subsequent
// CrashReports' Environment field. Call this once the GPU device is ready.
func (c *CrashReporter) SetGPUAdapter(adapter GPUAdapter) {
	c.mu.Lock()
	c.gpu = adapter
	c.mu.Unlock()
}

// RunSafe runs fn and recovers any panic into a CrashReport passed to Reporter.
// It reports whether fn panicked. When CrashOptions.Rethrow is true, RunSafe re-panics with the original value after Reporter returns.
func (c *CrashReporter) RunSafe(fn func()) (panicked bool) {
	if fn == nil {
		return false
	}
	var rethrowVal any
	func() {
		defer func() {
			if r := recover(); r != nil {
				panicked = true
				rethrowVal = c.reportPanic(r)
			}
		}()
		fn()
	}()
	if panicked && c.rethrow {
		panic(rethrowVal)
	}
	return panicked
}

// WrapLoop returns a new *gameloop.Loop that delegates to l.Update and l.Draw with panic recovery and step recording.
// If l.Update does not call RecordStep itself during a step, the wrapper records an "update" step automatically (including for a step that panics).
// Returns nil when l is nil.
func (c *CrashReporter) WrapLoop(l *gameloop.Loop) *gameloop.Loop {
	if l == nil {
		return nil
	}
	return &gameloop.Loop{
		Rate:     l.Rate,
		MaxSteps: l.MaxSteps,
		Update: func(dt time.Duration) {
			if l.Update == nil {
				return
			}
			c.runUpdateStep(dt, l.Update)
		},
		Draw: func(alpha float64) {
			if l.Draw == nil {
				return
			}
			c.RunSafe(func() { l.Draw(alpha) })
		},
	}
}

// GuardLoop wraps l.Update and l.Draw in place with panic recovery and step recording.
// If l.Update does not call RecordStep itself during a step, the guard records an "update" step automatically (including for a step that panics).
func (c *CrashReporter) GuardLoop(l *gameloop.Loop) {
	if l == nil {
		return
	}
	if orig := l.Update; orig != nil {
		l.Update = func(dt time.Duration) {
			c.runUpdateStep(dt, orig)
		}
	}
	if orig := l.Draw; orig != nil {
		l.Draw = func(alpha float64) {
			c.RunSafe(func() { orig(alpha) })
		}
	}
}

func (c *CrashReporter) runUpdateStep(dt time.Duration, fn func(time.Duration)) (panicked bool) {
	prev := c.Step()
	var rethrowVal any
	func() {
		defer func() {
			if r := recover(); r != nil {
				panicked = true
				if c.Step() == prev {
					c.RecordStep(dt, "update")
				}
				rethrowVal = c.reportPanic(r)
			}
		}()
		fn(dt)
	}()
	if panicked {
		if c.rethrow {
			panic(rethrowVal)
		}
		return true
	}
	if c.Step() == prev {
		c.RecordStep(dt, "update")
	}
	return false
}

func (c *CrashReporter) reportPanic(r any) any {
	c.mu.Lock()
	consent := c.consent
	consentPurpose := c.consentPurpose
	ageGate := c.ageGate
	c.mu.Unlock()
	if consent != nil && !consent.Allowed(consentPurpose) {
		return r
	}
	childMode := (ageGate != nil && ageGate.ChildMode()) || (consent != nil && consent.ChildMode())

	stack := string(debug.Stack())
	c.mu.Lock()
	nowFn := c.now
	step := c.step
	steps := c.snapshotStepsLocked()
	meta := copyStringMap(c.metadata)
	logsRing := c.logs
	envOverride := c.env.Clone()
	gpuStatic := c.gpu
	captureGPU := c.captureGPU
	captureReplayTail := c.captureReplayTail
	capture := c.captureState
	scrub := c.scrub
	reporter := c.report
	c.mu.Unlock()

	var ts time.Time
	if nowFn != nil {
		ts = nowFn()
	} else {
		ts = time.Now()
	}

	var state any
	if capture != nil && !childMode {
		state = safeCapture(capture)
	}

	var gpuPtr *GPUAdapter
	if captureGPU != nil {
		if g := safeCaptureGPU(captureGPU); !g.IsZero() {
			gpuPtr = &g
		}
	}
	if gpuPtr == nil && !gpuStatic.IsZero() {
		g := gpuStatic
		gpuPtr = &g
	}

	env := envOverride
	if env == nil {
		env = crashreport.CollectEnvironment(gpuPtr)
	} else if env.GPU == nil && gpuPtr != nil {
		g := *gpuPtr
		env.GPU = &g
	}

	var replayTail *replay.Recording
	if captureReplayTail != nil {
		replayTail = safeCaptureReplayTail(captureReplayTail)
	}

	rep := CrashReport{
		Timestamp:   ts,
		Panic:       r,
		Message:     fmt.Sprint(r),
		Stack:       stack,
		Step:        step,
		LastSteps:   steps,
		State:       state,
		Metadata:    meta,
		Logs:        logsRing.Snapshot(),
		Environment: env,
		ReplayTail:  replayTail,
	}
	if scrub != nil {
		scrub(&rep)
	}
	if c.queueDir != "" {
		_ = persistCrashReport(c.queueDir, rep)
	}
	if reporter != nil {
		reporter(rep)
	}
	return r
}

func safeCapture(fn func() any) (state any) {
	defer func() {
		if r := recover(); r != nil {
			state = fmt.Sprintf("<capture state panic: %v>", r)
		}
	}()
	return fn()
}

func safeCaptureGPU(fn func() GPUAdapter) (gpu GPUAdapter) {
	defer func() {
		if recover() != nil {
			gpu = GPUAdapter{}
		}
	}()
	return fn()
}

func safeCaptureReplayTail(fn func() *replay.Recording) (rec *replay.Recording) {
	defer func() {
		if recover() != nil {
			rec = nil
		}
	}()
	return fn().Clone()
}

func (c *CrashReporter) snapshotStepsLocked() []StepRecord {
	if c.count == 0 {
		return nil
	}
	out := make([]StepRecord, c.count)
	if c.count < len(c.ring) {
		copy(out, c.ring[:c.count])
		return out
	}
	n := copy(out, c.ring[c.head:])
	copy(out[n:], c.ring[:c.head])
	return out
}

func copyStringMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func persistCrashReport(dir string, rep CrashReport) error {
	data, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	name := fmt.Sprintf("%020d-%d.json", rep.Timestamp.UnixNano(), rep.Step)
	return atomicfile.Write(filepath.Join(dir, name), data, 0o600)
}

// LoadQueuedReports reads persisted JSON reports in lexical order. Invalid files are skipped.
func LoadQueuedReports(dir string) ([]CrashReport, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []CrashReport
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var rep CrashReport
		if json.Unmarshal(data, &rep) != nil {
			continue
		}
		out = append(out, rep)
	}
	return out, nil
}
