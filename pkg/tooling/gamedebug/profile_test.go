//go:build !release

package gamedebug

import (
	"bytes"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

//go:noinline
func deliberateHotCPUWork(n int) uint64 {
	var acc uint64 = 1
	for i := range n {
		acc = acc*1664525 + uint64(i) + 1013904223
		acc ^= acc >> 13
	}
	return acc
}

var hotCPUSink uint64

// runHotCPUWork burns CPU in deliberateHotCPUWork for d, yielding cooperatively every 2ms so sysmon never async-preempts it. An async preemption suspends the thread and injects a call to runtime.asyncPreempt; on a loaded Windows runner the resumed thread then waits for a CPU at that injected PC, and the Windows profiler samples every non-blocked thread wherever it is, so the samples land on asyncPreempt with deliberateHotCPUWork below the leaf (Cum > 0, Flat = 0). A voluntary runtime.Gosched happens outside deliberateHotCPUWork, so samples taken there never count against it. The caller runs it with GOMAXPROCS 1 so Gosched finds no idle P to wake and costs no syscall.
func runHotCPUWork(d time.Duration) {
	deadline := time.Now().Add(d)
	lastYield := time.Now()
	for time.Now().Before(deadline) {
		hotCPUSink ^= deliberateHotCPUWork(200_000)
		if time.Since(lastYield) >= 2*time.Millisecond {
			runtime.Gosched()
			lastYield = time.Now()
		}
	}
}

//go:noinline
func deliberateHeapAllocation(chunks int) [][]byte {
	out := make([][]byte, chunks)
	for i := range chunks {
		b := make([]byte, 32*1024)
		b[0] = byte(i)
		out[i] = b
	}
	return out
}

func TestProfileHeap(t *testing.T) {
	// 8 MiB >> default MemProfileRate (512 KiB) so sampling is virtually deterministic (P(miss) < 1e-7).
	kept := deliberateHeapAllocation(256)
	defer runtime.KeepAlive(kept)

	b, err := ProfileHeap()
	if err != nil || len(b) == 0 {
		t.Fatalf("ProfileHeap() = (%d bytes, %v), want non-empty profile", len(b), err)
	}
	sum, err := Summarize(b, 20)
	if err != nil {
		t.Fatalf("Summarize(heap): %v", err)
	}
	if sum.Kind != ProfileKindHeap {
		t.Fatalf("Kind = %q, want %q", sum.Kind, ProfileKindHeap)
	}
	if sum.Total <= 0 || len(sum.Entries) == 0 {
		t.Fatalf("expected non-empty heap summary, got total=%d entries=%d", sum.Total, len(sum.Entries))
	}
	found := false
	for _, e := range sum.Entries {
		if strings.Contains(e.Function, "deliberateHeapAllocation") {
			found = true
			if e.File == "" || e.Line <= 0 || !strings.Contains(e.Location, ":") {
				t.Errorf("deliberateHeapAllocation missing file:line: %+v", e)
			}
			if e.Flat <= 0 && e.Cum <= 0 {
				t.Errorf("deliberateHeapAllocation expected positive bytes: %+v", e)
			}
			break
		}
	}
	if !found {
		t.Fatalf("deliberateHeapAllocation not found in top %d heap entries: %+v", len(sum.Entries), sum.Entries)
	}
}

func TestWriteHeapProfile(t *testing.T) {
	if err := WriteHeapProfile(nil); err == nil {
		t.Fatal("WriteHeapProfile(nil) succeeded, want error")
	}
	var b bytes.Buffer
	if err := WriteHeapProfile(&b); err != nil || b.Len() == 0 {
		t.Fatalf("WriteHeapProfile wrote %d bytes, error %v", b.Len(), err)
	}
}

func TestStartCPUProfileRefusesConcurrentProfile(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		if err := StartCPUProfile(&bytes.Buffer{}); !errors.Is(err, ErrCPUProfileUnsupported) {
			t.Fatalf("StartCPUProfile on wasm = %v, want ErrCPUProfileUnsupported", err)
		}
		return
	}
	if err := StartCPUProfile(nil); err == nil {
		t.Fatal("StartCPUProfile(nil) succeeded, want error")
	}
	var first, second bytes.Buffer
	if err := StartCPUProfile(&first); err != nil {
		t.Fatalf("StartCPUProfile: %v", err)
	}
	err := StartCPUProfile(&second)
	StopCPUProfile()
	// Calling StopCPUProfile a second time must be a safe no-op.
	StopCPUProfile()
	if !errors.Is(err, ErrCPUProfileActive) {
		t.Fatalf("second StartCPUProfile error = %v, want ErrCPUProfileActive", err)
	}
	if first.Len() == 0 {
		t.Fatal("StopCPUProfile flushed no profile data")
	}
}

func TestSummarizeHotCPUFunction(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("CPU profiling is unavailable in WebAssembly")
	}

	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	var buf bytes.Buffer
	if err := StartCPUProfile(&buf); err != nil {
		t.Fatalf("StartCPUProfile: %v", err)
	}
	runHotCPUWork(250 * time.Millisecond)
	StopCPUProfile()

	sum, err := Summarize(buf.Bytes(), 10)
	if err != nil {
		t.Fatalf("Summarize(cpu): %v", err)
	}
	if sum.Kind != ProfileKindCPU {
		t.Fatalf("Kind = %q, want %q", sum.Kind, ProfileKindCPU)
	}
	if sum.Total <= 0 || len(sum.Entries) == 0 {
		t.Fatalf("expected CPU samples, got total=%d entries=%d", sum.Total, len(sum.Entries))
	}
	if len(sum.Entries) > 10 {
		t.Fatalf("top=10 returned %d entries", len(sum.Entries))
	}

	found := false
	for _, e := range sum.Entries {
		if strings.Contains(e.Function, "deliberateHotCPUWork") {
			found = true
			if e.Flat <= 0 || e.Cum <= 0 || !(e.FlatPct > 0) || !(e.CumPct > 0) {
				t.Errorf("deliberateHotCPUWork expected positive flat/cum stats: %+v", e)
			}
			if e.File == "" || e.Line <= 0 || !strings.Contains(e.Location, ":") {
				t.Errorf("deliberateHotCPUWork missing file:line: %+v", e)
			}
			break
		}
	}
	if !found {
		t.Fatalf("deliberateHotCPUWork not found in top %d CPU entries: %+v", len(sum.Entries), sum.Entries)
	}
}

func TestSummarizeValidation(t *testing.T) {
	if _, err := Summarize(nil, 10); err == nil {
		t.Fatal("Summarize(nil) succeeded, want error")
	}
	if _, err := Summarize([]byte("not a pprof"), 10); err == nil {
		t.Fatal("Summarize(invalid) succeeded, want error")
	}
	if _, err := Summarize([]byte("abc"), -1); err == nil {
		t.Fatal("Summarize(top=-1) succeeded, want error")
	}
}
