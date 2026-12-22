//go:build release

package gamedebug

import (
	"context"
	"io"
	"time"
)

var releaseProfiler Profiler

// ScopeToken is a zero-cost stub in release builds.
type ScopeToken struct{}

// End is a no-op in release builds.
func (ScopeToken) End() {}

// Profiler is a zero-cost stub in release builds.
type Profiler struct{}

// NewProfiler returns a no-op Profiler in release builds.
func NewProfiler(int) *Profiler { return &releaseProfiler }

// SetNow is a no-op in release builds.
func (*Profiler) SetNow(func() time.Time) {}

// SetTraceContext is a no-op in release builds.
func (*Profiler) SetTraceContext(context.Context) {}

// BeginFrame is a no-op in release builds.
func (*Profiler) BeginFrame() {}

// EndFrame is a no-op in release builds.
func (*Profiler) EndFrame() {}

// Begin is a no-op in release builds.
func (*Profiler) Begin(string) ScopeToken { return ScopeToken{} }

// Scope is a no-op in release builds.
func (*Profiler) Scope(string) ScopeToken { return ScopeToken{} }

// End is a no-op in release builds.
func (*Profiler) End(ScopeToken) {}

// StartRecording is a no-op in release builds.
func (*Profiler) StartRecording(int) {}

// RecordCounter is a no-op in release builds.
func (*Profiler) RecordCounter(string, string, float64) {}

// RecordGPUPass is a no-op in release builds.
func (*Profiler) RecordGPUPass(string, time.Duration) {}

// RecordGPUPassWithDraws is a no-op in release builds.
func (*Profiler) RecordGPUPassWithDraws(string, time.Duration, int) {}

// StopRecording is a no-op in release builds.
func (*Profiler) StopRecording() {}

// Recording always returns false in release builds.
func (*Profiler) Recording() bool { return false }

// RecordedFrames always returns 0 in release builds.
func (*Profiler) RecordedFrames() int { return 0 }

// Reset is a no-op in release builds.
func (*Profiler) Reset() {}

// TopScopes always returns nil in release builds.
func (*Profiler) TopScopes(int) []ScopeSummary { return nil }

// WriteChromeTrace is a no-op in release builds.
func (*Profiler) WriteChromeTrace(io.Writer) error { return nil }

// FrameSpanSummaries always returns nil in release builds.
func (*Profiler) FrameSpanSummaries() []FrameSpanSummary { return nil }

// FrameSpans always returns an empty snapshot in release builds.
func (*Profiler) FrameSpans(int) FrameSpanSnapshot { return FrameSpanSnapshot{} }

// SpikeFrameSpans always returns an empty snapshot in release builds.
func (*Profiler) SpikeFrameSpans() FrameSpanSnapshot { return FrameSpanSnapshot{} }
