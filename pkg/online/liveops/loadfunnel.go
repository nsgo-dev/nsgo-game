package liveops

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/internal/startuptime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
	"github.com/nsgo-dev/nsgo/core"
)

// EventLoad is the analytics event name emitted once per session by LoadFunnel.
const EventLoad = "load"

// HostEventLoadStage is the host-bridge event name (sent by a web host module
// via player.hostEvent) carrying loader stage timings and environment metadata
// to LoadFunnel.AttachHost.
const HostEventLoadStage = "loadStage"

// Canonical load funnel stage names in expected chronological order from page
// open through module download and Go startup to first playable.
const (
	// LoadStagePageOpen marks navigation start (0 ms on the web).
	LoadStagePageOpen = "page_open"
	// LoadStageDownloadStart marks when the loader starts fetching the Wasm module.
	LoadStageDownloadStart = "download_start"
	// LoadStageDownloadEnd marks when the Wasm module finishes downloading.
	LoadStageDownloadEnd = "download_end"
	// LoadStageCompileEnd marks when WebAssembly compilation and instantiation finish.
	LoadStageCompileEnd = "compile_end"
	// LoadStageGoStart marks when Go package initialization starts running.
	LoadStageGoStart = "go_start"
	// LoadStageFirstUpdate marks the first completed gameloop.Loop.Update callback.
	LoadStageFirstUpdate = "first_update"
	// LoadStageFirstFrame marks the first completed rendered frame (gameloop.Loop.Draw).
	LoadStageFirstFrame = "first_frame"
	// LoadStageFirstAssetGroup marks when the first assets.Group finishes loading.
	LoadStageFirstAssetGroup = "first_asset_group"
	// LoadStagePlayable marks when the game first accepts player input.
	LoadStagePlayable = "playable"
)

var canonicalLoadStages = [...]string{
	LoadStagePageOpen,
	LoadStageDownloadStart,
	LoadStageDownloadEnd,
	LoadStageCompileEnd,
	LoadStageGoStart,
	LoadStageFirstUpdate,
	LoadStageFirstFrame,
	LoadStageFirstAssetGroup,
	LoadStagePlayable,
}

var preGoLoaderStages = [...]string{
	LoadStagePageOpen,
	LoadStageDownloadStart,
	LoadStageDownloadEnd,
	LoadStageCompileEnd,
}

// maxSafeElapsedMs guards float64-to-int64 conversion against overflow.
const maxSafeElapsedMs = float64(math.MaxInt64 / 2)

// maxCustomLoadStages caps non-canonical stage entries retained per funnel so
// oversized caller or host payloads cannot grow memory without bound.
const maxCustomLoadStages = 64

// maxHostEventItems caps the number of slice entries processed per
// HandleHostEvent call to bound work on oversized host payloads.
const maxHostEventItems = 128

var canonicalStageAliases = [...]string{
	LoadStagePageOpen, "pageOpen",
	LoadStageDownloadStart, "downloadStart",
	LoadStageDownloadEnd, "downloadEnd",
	LoadStageCompileEnd, "compileEnd",
	LoadStageGoStart, "goStart",
	LoadStageFirstUpdate, "firstUpdate",
	LoadStageFirstFrame, "firstFrame", "firstDraw", "first_draw",
	LoadStageFirstAssetGroup, "firstAssetGroup", "firstGroup", "first_group",
	LoadStagePlayable,
}

// LoadStartupMark is one startup milestone's elapsed duration and whether it
// was recorded.
type LoadStartupMark struct {
	Elapsed  time.Duration
	Recorded bool
}

// LoadStartup holds the Go-side startup milestones (#1625): Go initialization,
// first update, first rendered frame, first asset group load duration, and
// first playable.
//
// When GoStart.Recorded is true, GoStart, FirstUpdate, FirstFrame and Playable
// are interpreted as elapsed durations from browser navigation start
// (page_open); otherwise they are interpreted as elapsed durations from Go
// startup and anchored after any loader stages. FirstAssetGroup is always the
// load duration of the first assets.Group.
type LoadStartup struct {
	GoStart         LoadStartupMark
	FirstUpdate     LoadStartupMark
	FirstFrame      LoadStartupMark
	FirstAssetGroup LoadStartupMark
	Playable        LoadStartupMark
}

// LoadFunnel records web and native startup stages and emits at most one
// consent-gated "load" event per session through Analytics.
//
// Nothing is sent from Go before consent allows analytics collection. If Finish
// runs while consent is still ConsentUnknown, the finalized payload is held in
// memory and flushed automatically once consent is granted (or when Flush is
// called after an external consent update); if consent is denied or revoked,
// the pending payload is dropped cleanly.
//
// LoadFunnel is safe for concurrent use.
type LoadFunnel struct {
	mu               sync.Mutex
	analytics        *Analytics
	now              func() time.Time
	started          time.Time
	goMarks          map[string]time.Time
	loaderMarks      map[string]int64
	relativeMarks    map[string]int64
	customStages     int
	firstGroupDurMs  int64
	hasFirstGroupDur bool
	bytes            int64
	gpuBackend       string
	pageHidden       bool
	finished         bool
	emitted          bool
	dropped          bool
	sending          bool
	consentSeq       uint64
	pending          map[string]any
	unsubConsent     func()
}

// NewLoadFunnel creates a load-funnel recorder backed by a. A nil Analytics
// instance records stages safely and never emits.
func NewLoadFunnel(a *Analytics) *LoadFunnel {
	return &LoadFunnel{
		analytics:     a,
		now:           time.Now,
		goMarks:       make(map[string]time.Time),
		loaderMarks:   make(map[string]int64),
		relativeMarks: make(map[string]int64),
	}
}

// SetClock sets the clock used by Mark; time.Now is used when nil.
func (f *LoadFunnel) SetClock(now func() time.Time) {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.now = now
	f.mu.Unlock()
}

// Mark records a Go-side stage once using the funnel's clock. Repeated marks
// for the same stage and marks after Finish are ignored so a session's timings
// stay stable when callbacks retry.
func (f *LoadFunnel) Mark(stage string) {
	if f == nil {
		return
	}
	stage = normalizeLoadStage(stage)
	if !validLoadStage(stage) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finished || f.emitted || f.dropped {
		return
	}
	now := f.clockLocked()
	if f.started.IsZero() {
		f.started = now
	}
	if f.hasStageLocked(stage) || !f.reserveStageLocked(stage) {
		return
	}
	f.goMarks[stage] = now
}

// MarkLoader records a loader-side stage timestamp in elapsed milliseconds
// since navigation start (page_open). Non-finite (NaN or Inf) and overflowing
// timestamps are ignored; negative timestamps are clamped to 0. Repeated marks
// for the same stage and marks after Finish are ignored.
func (f *LoadFunnel) MarkLoader(stage string, elapsedMs float64) {
	if f == nil {
		return
	}
	stage = normalizeLoadStage(stage)
	if !validLoadStage(stage) {
		return
	}
	ms, ok := sanitizeElapsedMs(elapsedMs)
	if !ok {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finished || f.emitted || f.dropped {
		return
	}
	if f.hasStageLocked(stage) || !f.reserveStageLocked(stage) {
		return
	}
	f.loaderMarks[stage] = ms
}

// SetBytes records the number of bytes downloaded during startup. Negative
// values and calls after Finish are ignored; repeated positive updates keep the
// largest observed byte count.
func (f *LoadFunnel) SetBytes(n int64) {
	if f == nil || n < 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finished || f.emitted || f.dropped {
		return
	}
	if n > f.bytes {
		f.bytes = n
	}
}

// SetGPUBackend records the active GPU backend name (for example "webgpu",
// "webgl2", "metal", "vulkan", or "software"). Empty strings and calls after
// Finish are ignored.
func (f *LoadFunnel) SetGPUBackend(backend string) {
	if f == nil {
		return
	}
	backend = strings.TrimSpace(backend)
	if len(backend) > analytics.DefaultMaxPropertyStringLength {
		backend = truncateUTF8(backend, analytics.DefaultMaxPropertyStringLength)
	}
	if backend == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finished || f.emitted || f.dropped {
		return
	}
	f.gpuBackend = backend
}

// SetPageHidden records whether the page or app was hidden during loading.
// Once hidden is observed as true before Finish, the flag remains latched true
// even if the page later becomes visible again. Calls after Finish are ignored.
func (f *LoadFunnel) SetPageHidden(hidden bool) {
	if f == nil || !hidden {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finished || f.emitted || f.dropped {
		return
	}
	f.pageHidden = true
}

// SetFirstAssetGroupDuration records the load duration of the first asset group
// loaded during startup. Negative durations are clamped to 0. Repeated calls
// and calls after Finish are ignored.
func (f *LoadFunnel) SetFirstAssetGroupDuration(d time.Duration) {
	if f == nil {
		return
	}
	if d < 0 {
		d = 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finished || f.emitted || f.dropped || f.hasFirstGroupDur {
		return
	}
	f.firstGroupDurMs = d.Milliseconds()
	f.hasFirstGroupDur = true
}

// RecordStartup imports Go-side startup milestones (#1625) into the funnel.
// Stages already recorded are left unchanged, and calls after Finish are
// ignored.
func (f *LoadFunnel) RecordStartup(s LoadStartup) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finished || f.emitted || f.dropped {
		return
	}
	dst := f.relativeMarks
	if s.GoStart.Recorded {
		dst = f.loaderMarks
		f.recordStartupStageLocked(dst, LoadStageGoStart, s.GoStart)
	}
	f.recordStartupStageLocked(dst, LoadStageFirstUpdate, s.FirstUpdate)
	f.recordStartupStageLocked(dst, LoadStageFirstFrame, s.FirstFrame)
	f.recordStartupStageLocked(dst, LoadStagePlayable, s.Playable)
	if s.FirstAssetGroup.Recorded && !f.hasFirstGroupDur {
		d := s.FirstAssetGroup.Elapsed
		if d < 0 {
			d = 0
		}
		f.firstGroupDurMs = d.Milliseconds()
		f.hasFirstGroupDur = true
	}
}

// SyncStartup copies the process's recorded startup milestones from the
// internal startup recorder (#1625) into the funnel. In release builds where
// the development startup recorder is stripped, SyncStartup is a no-op.
func (f *LoadFunnel) SyncStartup() {
	if f == nil {
		return
	}
	snap := startuptime.Current()
	if !snap.HasMarks() {
		return
	}
	f.RecordStartup(LoadStartup{
		GoStart:         LoadStartupMark{Elapsed: snap.GoInit.Elapsed, Recorded: snap.GoInit.Recorded},
		FirstUpdate:     LoadStartupMark{Elapsed: snap.FirstUpdate.Elapsed, Recorded: snap.FirstUpdate.Recorded},
		FirstFrame:      LoadStartupMark{Elapsed: snap.FirstDraw.Elapsed, Recorded: snap.FirstDraw.Recorded},
		FirstAssetGroup: LoadStartupMark{Elapsed: snap.FirstGroup.Elapsed, Recorded: snap.FirstGroup.Recorded},
		Playable:        LoadStartupMark{Elapsed: snap.Playable.Elapsed, Recorded: snap.Playable.Recorded},
	})
}

// AttachHost subscribes the funnel to HostEventLoadStage events on cx's host
// bridge (#1486) and watches cx's lifecycle so moving to the background during
// loading latches page_hidden to true. It is a no-op when f or cx is nil.
func (f *LoadFunnel) AttachHost(cx *core.Scope) {
	if f == nil || cx == nil {
		return
	}
	cx.OnHostEvent(HostEventLoadStage, f.HandleHostEvent)
	if core.Untracked(cx, cx.Env().Lifecycle) == core.LifecycleBackground {
		f.SetPageHidden(true)
	}
	cx.Effect(func() {
		if cx.Env().Lifecycle() == core.LifecycleBackground {
			f.SetPageHidden(true)
		}
	})
}

// HandleHostEvent ingests a HostEventLoadStage payload delivered over the host
// bridge (#1486). It accepts:
//   - a stage object: {"stage": "download_end", "ms": 840, "bytes": 6291456}
//   - a metadata/batch object: {"stages": {"download_start": 40, ...}, "bytes": 6291456, "gpuBackend": "webgpu", "pageHidden": true}
//   - a slice of stage objects: [{"stage": "download_start", "ms": 40}, ...]
//
// Malformed, non-finite or unknown fields are ignored safely without panicking.
func (f *LoadFunnel) HandleHostEvent(data any) {
	if f == nil || data == nil {
		return
	}
	switch v := data.(type) {
	case map[string]any:
		f.applyHostMap(v)
	case []any:
		limit := min(len(v), maxHostEventItems)
		for _, elem := range v[:limit] {
			if m, ok := elem.(map[string]any); ok {
				f.applyHostMap(m)
			}
		}
	case []map[string]any:
		limit := min(len(v), maxHostEventItems)
		for _, m := range v[:limit] {
			f.applyHostMap(m)
		}
	}
}

func (f *LoadFunnel) applyHostMap(m map[string]any) {
	if m == nil {
		return
	}
	if stage, ok := m["stage"].(string); ok && stage != "" {
		if ms, ok := extractFloat64(m, "ms", "elapsed_ms", "elapsedMs"); ok {
			f.MarkLoader(stage, ms)
		}
	}
	if stages, ok := m["stages"].(map[string]any); ok {
		if len(stages) <= maxHostEventItems {
			// Process in sorted key order so repeated aliases behave deterministically.
			keys := make([]string, 0, len(stages))
			for k := range stages {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				if ms, ok := toFloat64(stages[k]); ok {
					f.MarkLoader(k, ms)
				}
			}
		} else {
			// Oversized stage maps still apply every canonical stage in fixed order
			// without allocating or sorting an unbounded slice.
			for _, alias := range canonicalStageAliases {
				if raw, exists := stages[alias]; exists {
					if ms, ok := toFloat64(raw); ok {
						f.MarkLoader(alias, ms)
					}
				}
			}
			customKeys := make([]string, 0, maxCustomLoadStages)
			for k := range stages {
				norm := normalizeLoadStage(k)
				if isCanonicalLoadStage(norm) || !validLoadStage(norm) {
					continue
				}
				customKeys = append(customKeys, k)
				if len(customKeys) >= maxCustomLoadStages {
					break
				}
			}
			slices.Sort(customKeys)
			for _, k := range customKeys {
				if ms, ok := toFloat64(stages[k]); ok {
					f.MarkLoader(k, ms)
				}
			}
		}
	}
	if b, ok := extractNonNegInt64(m, "bytes", "loaded", "total"); ok {
		f.SetBytes(b)
	}
	if gpu, ok := extractString(m, "gpu_backend", "gpuBackend", "gpu"); ok {
		f.SetGPUBackend(gpu)
	}
	if hidden, ok := extractBool(m, "page_hidden", "pageHidden", "hidden"); ok && hidden {
		f.SetPageHidden(true)
	}
}

// Finish marks the playable stage (if not already recorded), freezes the funnel
// timings, and attempts to emit the session's single "load" event through
// Analytics.
//
// It returns true only on the call that actually sends the event. If consent is
// ConsentUnknown, Finish queues the finalized payload in memory (sending
// nothing yet), subscribes to consent updates on Analytics so granting consent
// flushes it automatically, and returns false. If consent is ConsentDenied (or
// Analytics is nil), Finish drops the payload cleanly and returns false.
func (f *LoadFunnel) Finish() bool {
	if f == nil {
		return false
	}
	f.mu.Lock()
	if f.emitted || f.dropped {
		f.mu.Unlock()
		return false
	}
	if !f.finished {
		if !f.hasStageLocked(LoadStagePlayable) {
			now := f.clockLocked()
			if f.started.IsZero() {
				f.started = now
			}
			f.goMarks[LoadStagePlayable] = now
		}
		f.finished = true
		if f.analytics == nil {
			f.dropped = true
			f.mu.Unlock()
			return false
		}
		f.pending = f.buildPropsLocked()
	}
	f.mu.Unlock()
	return f.Flush()
}

// Flush attempts to emit a finished-and-pending "load" event if Analytics
// consent now allows collection. If consent is explicitly denied, Flush drops
// the pending payload cleanly. At most one "load" event is ever emitted per
// funnel instance.
func (f *LoadFunnel) Flush() bool {
	if f == nil {
		return false
	}
	for {
		f.mu.Lock()
		if !f.finished || f.emitted || f.dropped || f.sending {
			f.mu.Unlock()
			return false
		}
		an := f.analytics
		if an == nil || f.pending == nil {
			f.dropped = true
			f.pending = nil
			unsub := f.unsubConsent
			f.unsubConsent = nil
			f.mu.Unlock()
			if unsub != nil {
				unsub()
			}
			return false
		}
		props := cloneMap(f.pending)
		seq := f.consentSeq
		f.sending = true
		f.mu.Unlock()

		allowed := an.allowed()
		if allowed {
			if an.Track(EventLoad, props) {
				f.mu.Lock()
				f.sending = false
				f.emitted = true
				f.pending = nil
				unsub := f.unsubConsent
				f.unsubConsent = nil
				f.mu.Unlock()
				if unsub != nil {
					unsub()
				}
				return true
			}
		}

		if !allowed && an.Consent() == ConsentDenied {
			f.mu.Lock()
			f.sending = false
			f.dropped = true
			f.pending = nil
			unsub := f.unsubConsent
			f.unsubConsent = nil
			f.mu.Unlock()
			if unsub != nil {
				unsub()
			}
			return false
		}

		// Consent is still unknown (or Track did not emit yet, e.g. nil provider):
		// retain pending payload in memory only and watch Analytics for consent
		// decisions or revocations.
		f.mu.Lock()
		f.sending = false
		needSub := !f.emitted && !f.dropped && f.pending != nil && f.unsubConsent == nil
		retry := !needSub && !allowed && !f.emitted && !f.dropped && f.pending != nil && f.consentSeq != seq
		f.mu.Unlock()

		if retry {
			continue
		}
		if !needSub {
			return false
		}

		unsub := an.onConsentChange(func(state ConsentState) {
			if state == ConsentDenied {
				f.dropPending()
				return
			}
			f.mu.Lock()
			f.consentSeq++
			f.mu.Unlock()
			f.Flush()
		})
		f.mu.Lock()
		if f.emitted || f.dropped || f.pending == nil || f.unsubConsent != nil {
			f.mu.Unlock()
			unsub()
			return false
		}
		f.unsubConsent = unsub
		f.mu.Unlock()

		// Re-check once after subscribing so a concurrent SetConsent between
		// the consent check and onConsentChange registration is never missed.
		if an.Consent() == ConsentDenied {
			f.dropPending()
			return false
		}
		if !allowed && an.allowed() {
			continue
		}
		return false
	}
}

// Close discards any pending unsent load payload and releases any consent
// listener held by the funnel.
func (f *LoadFunnel) Close() {
	if f == nil {
		return
	}
	f.dropPending()
}

func (f *LoadFunnel) dropPending() {
	f.mu.Lock()
	f.dropped = true
	f.pending = nil
	unsub := f.unsubConsent
	f.unsubConsent = nil
	f.mu.Unlock()
	if unsub != nil {
		unsub()
	}
}

func (f *LoadFunnel) clockLocked() time.Time {
	if f.now != nil {
		return f.now()
	}
	return time.Now()
}

func (f *LoadFunnel) hasStageLocked(stage string) bool {
	if _, ok := f.loaderMarks[stage]; ok {
		return true
	}
	if _, ok := f.relativeMarks[stage]; ok {
		return true
	}
	_, ok := f.goMarks[stage]
	return ok
}

func (f *LoadFunnel) reserveStageLocked(stage string) bool {
	if isCanonicalLoadStage(stage) {
		return true
	}
	if f.customStages >= maxCustomLoadStages {
		return false
	}
	f.customStages++
	return true
}

func isCanonicalLoadStage(stage string) bool {
	return slices.Contains(canonicalLoadStages[:], stage)
}

func (f *LoadFunnel) recordStartupStageLocked(dst map[string]int64, stage string, m LoadStartupMark) {
	if !m.Recorded || f.hasStageLocked(stage) {
		return
	}
	d := m.Elapsed
	if d < 0 {
		d = 0
	}
	dst[stage] = d.Milliseconds()
}

func (f *LoadFunnel) buildPropsLocked() map[string]any {
	// Anchor Go-clock and relative startup marks onto the loader's navigation
	// timeline when loader marks are present.
	var goOriginMs int64
	if ms, ok := f.loaderMarks[LoadStageGoStart]; ok {
		goOriginMs = ms
	} else if len(f.loaderMarks) > 0 {
		for _, stage := range preGoLoaderStages {
			if ms, ok := f.loaderMarks[stage]; ok && ms > goOriginMs {
				goOriginMs = ms
			}
		}
		if goOriginMs == 0 {
			for _, ms := range f.loaderMarks {
				if ms > goOriginMs {
					goOriginMs = ms
				}
			}
		}
	}

	resolved := make(map[string]int64, len(f.loaderMarks)+len(f.relativeMarks)+len(f.goMarks))
	for stage, ms := range f.loaderMarks {
		if ms < 0 {
			ms = 0
		}
		resolved[stage] = ms
	}
	for stage, rel := range f.relativeMarks {
		if _, exists := resolved[stage]; exists {
			continue
		}
		if rel < 0 {
			rel = 0
		}
		resolved[stage] = goOriginMs + rel
	}
	for stage, t := range f.goMarks {
		if _, exists := resolved[stage]; exists {
			continue
		}
		d := t.Sub(f.started).Milliseconds()
		if d < 0 {
			d = 0
		}
		resolved[stage] = goOriginMs + d
	}

	// Enforce canonical ordering and monotonically non-decreasing timestamps
	// across the known funnel stages.
	var highWater int64
	ordered := make([]string, 0, len(resolved))
	canonicalSet := make(map[string]struct{}, len(canonicalLoadStages))
	for _, stage := range canonicalLoadStages {
		canonicalSet[stage] = struct{}{}
		ms, ok := resolved[stage]
		if !ok {
			continue
		}
		if ms < highWater {
			ms = highWater
		}
		resolved[stage] = ms
		highWater = ms
		ordered = append(ordered, stage)
	}

	var custom []string
	for stage := range resolved {
		if _, ok := canonicalSet[stage]; !ok && validLoadStage(stage) {
			custom = append(custom, stage)
		}
	}
	slices.Sort(custom)

	props := make(map[string]any, len(ordered)+len(custom)+8)
	props["page_hidden"] = f.pageHidden
	if f.bytes > 0 {
		props["bytes"] = f.bytes
	}
	if f.gpuBackend != "" {
		props["gpu_backend"] = f.gpuBackend
	}

	// Emit canonical stage timestamps first so they are never evicted by
	// analytics.DefaultMaxProperties.
	for _, stage := range ordered {
		props[stage+"_ms"] = resolved[stage]
	}

	// Derived non-negative interval durations.
	if startMs, okStart := resolved[LoadStageDownloadStart]; okStart {
		if endMs, okEnd := resolved[LoadStageDownloadEnd]; okEnd {
			props["download_ms"] = endMs - startMs
		}
	}
	if dlEnd, okDL := resolved[LoadStageDownloadEnd]; okDL {
		if compEnd, okComp := resolved[LoadStageCompileEnd]; okComp {
			props["compile_ms"] = compEnd - dlEnd
		}
	}
	if compEnd, okComp := resolved[LoadStageCompileEnd]; okComp {
		if goStart, okGo := resolved[LoadStageGoStart]; okGo {
			props["go_boot_ms"] = goStart - compEnd
		}
	}
	if f.hasFirstGroupDur {
		props["first_asset_group_load_ms"] = f.firstGroupDurMs
	}
	if playableMs, ok := resolved[LoadStagePlayable]; ok {
		props["total_ms"] = playableMs
	}

	// Reserve one slot for stage_order before adding optional custom stages,
	// and never let a custom stage overwrite a derived duration property
	// (download_ms, compile_ms, go_boot_ms, first_asset_group_load_ms, total_ms).
	for _, stage := range custom {
		if len(props)+1 >= analytics.DefaultMaxProperties {
			break
		}
		key := stage + "_ms"
		if _, exists := props[key]; exists {
			continue
		}
		props[key] = resolved[stage]
		ordered = append(ordered, stage)
	}

	if summary := joinStageOrder(ordered, analytics.DefaultMaxPropertyStringLength); summary != "" {
		props["stage_order"] = summary
	}
	return props
}

func joinStageOrder(stages []string, maxLen int) string {
	if len(stages) == 0 || maxLen <= 0 {
		return ""
	}
	var b strings.Builder
	for _, s := range stages {
		need := len(s)
		if b.Len() > 0 {
			need++
		}
		if b.Len()+need > maxLen {
			break
		}
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s)
	}
	return b.String()
}

func normalizeLoadStage(stage string) string {
	switch strings.TrimSpace(stage) {
	case "pageOpen":
		return LoadStagePageOpen
	case "downloadStart":
		return LoadStageDownloadStart
	case "downloadEnd":
		return LoadStageDownloadEnd
	case "compileEnd":
		return LoadStageCompileEnd
	case "goStart":
		return LoadStageGoStart
	case "firstUpdate":
		return LoadStageFirstUpdate
	case "firstFrame", "firstDraw", "first_draw":
		return LoadStageFirstFrame
	case "firstAssetGroup", "firstGroup", "first_group":
		return LoadStageFirstAssetGroup
	default:
		return strings.TrimSpace(stage)
	}
}

func validLoadStage(stage string) bool {
	if stage == "" {
		return false
	}
	return analytics.ValidatePropertyKey(stage+"_ms", analytics.DefaultMaxPropertyKeyLength) == nil
}

func sanitizeElapsedMs(v float64) (int64, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v > maxSafeElapsedMs {
		return 0, false
	}
	if v < 0 {
		return 0, true
	}
	return int64(math.Round(v)), true
}

func toFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case uint64:
		if x > uint64(math.MaxInt64/2) {
			return 0, false
		}
		return float64(x), true
	case uint:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func extractFloat64(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if raw, ok := m[k]; ok {
			if f, ok := toFloat64(raw); ok {
				return f, true
			}
		}
	}
	return 0, false
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func extractNonNegInt64(m map[string]any, keys ...string) (int64, bool) {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		switch x := raw.(type) {
		case int64:
			if x >= 0 {
				return x, true
			}
		case int:
			if x >= 0 {
				return int64(x), true
			}
		case int32:
			if x >= 0 {
				return int64(x), true
			}
		case uint:
			if uint64(x) <= math.MaxInt64 {
				return int64(x), true
			}
		case uint32:
			return int64(x), true
		case uint64:
			if x <= math.MaxInt64 {
				return int64(x), true
			}
		case float32:
			f := float64(x)
			if !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 && f <= maxSafeElapsedMs {
				return int64(math.Round(f)), true
			}
		case float64:
			if !math.IsNaN(x) && !math.IsInf(x, 0) && x >= 0 && x <= maxSafeElapsedMs {
				return int64(math.Round(x)), true
			}
		case json.Number:
			if i, err := x.Int64(); err == nil && i >= 0 {
				return i, true
			}
			if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 && f <= maxSafeElapsedMs {
				return int64(math.Round(f)), true
			}
		}
	}
	return 0, false
}

func extractString(m map[string]any, keys ...string) (string, bool) {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return s, true
		}
	}
	return "", false
}

func extractBool(m map[string]any, keys ...string) (bool, bool) {
	for _, k := range keys {
		if b, ok := m[k].(bool); ok {
			return b, true
		}
	}
	return false, false
}
