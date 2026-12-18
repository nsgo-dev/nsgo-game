//go:build !release

package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

//go:noinline
func mcpTestHotCPUWork(n int) uint64 {
	var acc uint64 = 7
	for i := range n {
		acc = acc*2862933555777941757 + uint64(i) + 3037000493
		acc ^= acc >> 17
	}
	return acc
}

var mcpHotSink uint64

// runMCPTestHotWorker burns CPU in mcpTestHotCPUWork until stop closes, yielding cooperatively every 2ms so sysmon never async-preempts it. An async preemption suspends the thread and injects a call to runtime.asyncPreempt; on a loaded Windows runner the resumed thread then waits for a CPU at that injected PC, and the Windows profiler samples every non-blocked thread wherever it is, so the samples land on asyncPreempt with mcpTestHotCPUWork below the leaf (Cum > 0, Flat = 0). A voluntary runtime.Gosched happens outside mcpTestHotCPUWork, so samples taken there never count against it. The caller runs it with GOMAXPROCS 1 so Gosched finds no idle P to wake and costs no syscall.
func runMCPTestHotWorker(stop <-chan struct{}) {
	lastYield := time.Now()
	for {
		select {
		case <-stop:
			return
		default:
			mcpHotSink ^= mcpTestHotCPUWork(150_000)
			if time.Since(lastYield) >= 2*time.Millisecond {
				runtime.Gosched()
				lastYield = time.Now()
			}
		}
	}
}

//go:noinline
func mcpTestHeapBurst(chunks int) [][]byte {
	out := make([][]byte, chunks)
	for i := range chunks {
		buf := make([]byte, 32*1024)
		buf[0] = byte(i)
		out[i] = buf
	}
	return out
}

func TestProfileCPUMCPHotFunctionAndConfinedFile(t *testing.T) {
	if !gamedebug.Enabled() {
		t.Skip("profiling disabled in release builds")
	}
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("CPU profiling unavailable in WebAssembly")
	}

	profileDir := t.TempDir()
	bridge := mcp.New(mcp.Config{ProfileDir: profileDir})

	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	stopHot := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		runMCPTestHotWorker(stopHot)
	}()

	raw, err := bridge.CallTool(context.Background(), mcp.ToolProfileCPU, json.RawMessage(`{"seconds":0.25,"top":15,"path":"runs/hot.pprof"}`))
	close(stopHot)
	wg.Wait()
	if err != nil {
		t.Fatalf("game_profile_cpu: %v", err)
	}

	var res mcp.ProfileResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("unmarshal ProfileResult: %v", err)
	}
	if res.Kind != "cpu" {
		t.Fatalf("Kind = %q, want cpu", res.Kind)
	}
	if res.Path != "runs/hot.pprof" {
		t.Fatalf("Path = %q, want runs/hot.pprof", res.Path)
	}
	if res.AbsPath == "" || !strings.HasSuffix(filepath.ToSlash(res.AbsPath), "/runs/hot.pprof") {
		t.Fatalf("unexpected AbsPath %q", res.AbsPath)
	}
	if res.Bytes <= 0 || res.Total <= 0 || len(res.Functions) == 0 {
		t.Fatalf("expected non-empty CPU profile summary, got bytes=%d total=%d funcs=%d", res.Bytes, res.Total, len(res.Functions))
	}

	// Verify the raw file on disk is a valid pprof profile that Summarize reads back cleanly.
	diskBytes, err := os.ReadFile(filepath.Join(profileDir, "runs", "hot.pprof"))
	if err != nil {
		t.Fatalf("read saved CPU profile: %v", err)
	}
	if len(diskBytes) != res.Bytes {
		t.Fatalf("disk bytes = %d, want %d", len(diskBytes), res.Bytes)
	}
	if _, err := gamedebug.Summarize(diskBytes, 5); err != nil {
		t.Fatalf("Summarize saved disk file: %v", err)
	}

	found := false
	for _, fn := range res.Functions {
		if strings.Contains(fn.Function, "mcpTestHotCPUWork") {
			found = true
			if fn.File == "" || fn.Line <= 0 || !strings.Contains(fn.Location, ":") {
				t.Errorf("hot function missing file:line: %+v", fn)
			}
			if fn.Flat <= 0 || fn.Cum <= 0 {
				t.Errorf("hot function expected positive flat/cum: %+v", fn)
			}
			break
		}
	}
	if !found {
		t.Fatalf("mcpTestHotCPUWork not found in top functions: %+v", res.Functions)
	}
}

func TestProfileHeapMCPAndAutoFilename(t *testing.T) {
	if !gamedebug.Enabled() {
		t.Skip("profiling disabled in release builds")
	}

	// 8 MiB >> default MemProfileRate (512 KiB) so sampling is virtually deterministic (P(miss) < 1e-7).
	kept := mcpTestHeapBurst(256)
	defer runtime.KeepAlive(kept)

	profileDir := t.TempDir()
	bridge := mcp.New(mcp.Config{ProfileDir: profileDir})

	raw, err := bridge.CallTool(context.Background(), mcp.ToolProfileHeap, json.RawMessage(`{"top":20}`))
	if err != nil {
		t.Fatalf("game_profile_heap: %v", err)
	}
	var res mcp.ProfileResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("unmarshal heap ProfileResult: %v", err)
	}
	if res.Kind != "heap" {
		t.Fatalf("Kind = %q, want heap", res.Kind)
	}
	if res.Path == "" || !strings.HasPrefix(res.Path, "heap-") || !strings.HasSuffix(res.Path, ".pprof") {
		t.Fatalf("unexpected auto heap Path = %q", res.Path)
	}
	if _, err := os.Stat(filepath.Join(profileDir, res.Path)); err != nil {
		t.Fatalf("saved heap profile missing: %v", err)
	}
	if res.Total <= 0 || len(res.Functions) == 0 {
		t.Fatalf("expected non-empty heap summary: %+v", res)
	}
	found := false
	for _, fn := range res.Functions {
		if strings.Contains(fn.Function, "mcpTestHeapBurst") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("mcpTestHeapBurst not found in heap top entries: %+v", res.Functions)
	}
}

func TestProfileToolsRefuseConcurrentProfileAndPathEscape(t *testing.T) {
	if !gamedebug.Enabled() {
		t.Skip("profiling disabled in release builds")
	}

	profileDir := t.TempDir()
	outsideDir := t.TempDir()
	bridge := mcp.New(mcp.Config{ProfileDir: profileDir})

	// Path traversal, absolute path, backslash, wrong extension, and symlink escape must all be refused.
	badPaths := []string{
		`../escape.pprof`,
		`sub/../../escape.pprof`,
		`/tmp/abs.pprof`,
		`bad\slash.pprof`,
		`not-a-profile.txt`,
	}
	for _, p := range badPaths {
		args, _ := json.Marshal(map[string]any{"path": p})
		if _, err := bridge.CallTool(context.Background(), mcp.ToolProfileHeap, args); err == nil {
			t.Errorf("game_profile_heap accepted bad path %q, want error", p)
		}
		argsCPU, _ := json.Marshal(map[string]any{"seconds": 0.05, "path": p})
		if _, err := bridge.CallTool(context.Background(), mcp.ToolProfileCPU, argsCPU); err == nil {
			t.Errorf("game_profile_cpu accepted bad path %q, want error", p)
		}
	}

	// Symlink escape inside ProfileDir must be refused by os.Root.
	linkPath := filepath.Join(profileDir, "linkout")
	if err := os.Symlink(outsideDir, linkPath); err == nil {
		if _, err := bridge.CallTool(context.Background(), mcp.ToolProfileHeap, json.RawMessage(`{"path":"linkout/escape.pprof"}`)); err == nil {
			t.Error("game_profile_heap followed symlink outside ProfileDir, want error")
		}
	}

	// Explicit path when ProfileDir is empty must be refused.
	noDirBridge := mcp.New(mcp.Config{})
	if _, err := noDirBridge.CallTool(context.Background(), mcp.ToolProfileHeap, json.RawMessage(`{"path":"heap.pprof"}`)); err == nil {
		t.Error("game_profile_heap accepted path with empty ProfileDir, want error")
	}

	// Invalid seconds cap (> 60 or <= 0) must be refused.
	if _, err := bridge.CallTool(context.Background(), mcp.ToolProfileCPU, json.RawMessage(`{"seconds":61}`)); err == nil {
		t.Error("game_profile_cpu accepted seconds=61, want error")
	}
	if _, err := bridge.CallTool(context.Background(), mcp.ToolProfileCPU, json.RawMessage(`{"seconds":0}`)); err == nil {
		t.Error("game_profile_cpu accepted seconds=0, want error")
	}

	// Concurrent CPU profile must be refused.
	if runtime.GOOS != "js" && runtime.GOOS != "wasip1" {
		// The tool's Start acquires the CPU profiler before it returns, so once it has returned without replying an error the profiler is held until the reply. The first profile runs until it is canceled, so it still holds the profiler however late the second call starts.
		var cpuTool automation.Tool
		for _, tool := range bridge.Tools() {
			if tool.Name == mcp.ToolProfileCPU {
				cpuTool = tool
			}
		}
		if cpuTool.Start == nil {
			t.Fatalf("%s has no Start handler", mcp.ToolProfileCPU)
		}
		firstCtx, cancelFirst := context.WithCancel(context.Background())
		firstDone := make(chan error, 1)
		cpuTool.Start(firstCtx, json.RawMessage(`{"seconds":60}`), func(_ any, err error) { firstDone <- err })
		select {
		case err := <-firstDone:
			cancelFirst()
			t.Fatalf("first game_profile_cpu failed to start: %v", err)
		default:
		}
		_, err := bridge.CallTool(context.Background(), mcp.ToolProfileCPU, json.RawMessage(`{"seconds":0.1}`))
		cancelFirst()
		if err == nil {
			t.Error("second concurrent game_profile_cpu succeeded, want error")
		} else if !errors.Is(err, gamedebug.ErrCPUProfileActive) {
			t.Errorf("second concurrent game_profile_cpu error = %v, want ErrCPUProfileActive", err)
		}
		if err := <-firstDone; !errors.Is(err, context.Canceled) {
			t.Fatalf("first game_profile_cpu after cancel = %v, want context.Canceled", err)
		}
	}
}

func TestProfileCPUAsyncOverAttachedScopeDoesNotBlockGraph(t *testing.T) {
	if !gamedebug.Enabled() {
		bridge := mcp.New(mcp.Config{ProfileDir: t.TempDir()})
		if _, err := bridge.CallTool(context.Background(), mcp.ToolProfileCPU, json.RawMessage(`{"seconds":0.1}`)); err == nil {
			t.Fatal("game_profile_cpu succeeded in release build, want disabled error")
		}
		if _, err := bridge.CallTool(context.Background(), mcp.ToolProfileHeap, json.RawMessage(`{}`)); err == nil {
			t.Fatal("game_profile_heap succeeded in release build, want disabled error")
		}
		return
	}
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("CPU profiling unavailable in WebAssembly")
	}

	profileDir := t.TempDir()
	bridge := mcp.New(mcp.Config{ProfileDir: profileDir})
	var rootScope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootScope = cx
		if err := bridge.Attach(cx); err != nil {
			t.Fatalf("bridge.Attach: %v", err)
		}
		return core.View{}
	})
	app.Settle()

	done := make(chan struct {
		raw json.RawMessage
		err error
	}, 1)
	app.Post(func() {
		automation.CallAsync(rootScope, context.Background(), mcp.ToolProfileCPU, json.RawMessage(`{"seconds":0.15,"path":"async.pprof"}`), func(raw json.RawMessage, err error) {
			done <- struct {
				raw json.RawMessage
				err error
			}{raw: raw, err: err}
		})
	})

	// While the CPU profile is running asynchronously, the graph goroutine must stay responsive.
	graphResponsive := false
	app.Post(func() { graphResponsive = true })
	app.Settle()
	if !graphResponsive {
		t.Fatal("graph goroutine was blocked during async game_profile_cpu")
	}

	res := <-done
	if res.err != nil {
		t.Fatalf("CallAsync(game_profile_cpu): %v", res.err)
	}
	var out mcp.ProfileResult
	if err := json.Unmarshal(res.raw, &out); err != nil {
		t.Fatalf("unmarshal async ProfileResult: %v", err)
	}
	if out.Kind != "cpu" || out.Path != "async.pprof" || out.Bytes <= 0 {
		t.Fatalf("unexpected async CPU profile result: %+v", out)
	}
}

func TestProfileCPUCancelAndDetachStopProfilerPromptly(t *testing.T) {
	if !gamedebug.Enabled() {
		t.Skip("profiling disabled in release builds")
	}
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("CPU profiling unavailable in WebAssembly")
	}

	profileDir := t.TempDir()
	bridge := mcp.New(mcp.Config{ProfileDir: profileDir})

	// 1. Canceling CallTool context must stop the CPU profiler before returning so a follow-up profile succeeds immediately.
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	if _, err := bridge.CallTool(ctx, mcp.ToolProfileCPU, json.RawMessage(`{"seconds":10}`)); err == nil {
		t.Fatal("canceled game_profile_cpu succeeded, want error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("canceled game_profile_cpu took %v, want prompt stop", elapsed)
	}
	if _, err := bridge.CallTool(context.Background(), mcp.ToolProfileCPU, json.RawMessage(`{"seconds":0.05,"path":"after-cancel.pprof"}`)); err != nil {
		t.Fatalf("follow-up game_profile_cpu after cancel failed: %v", err)
	}

	// 2. Detaching an attached Bridge during an active async CPU profile must stop the CPU profiler cleanly.
	var rootScope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootScope = cx
		if err := bridge.Attach(cx); err != nil {
			t.Fatalf("bridge.Attach: %v", err)
		}
		return core.View{}
	})
	app.Settle()

	asyncDone := make(chan error, 1)
	app.Post(func() {
		automation.CallAsync(rootScope, context.Background(), mcp.ToolProfileCPU, json.RawMessage(`{"seconds":10}`), func(_ json.RawMessage, err error) {
			asyncDone <- err
		})
	})
	app.Settle()

	app.Post(func() { bridge.Detach() })
	app.Settle()

	select {
	case err := <-asyncDone:
		if err == nil {
			t.Fatal("async game_profile_cpu succeeded after Detach, want error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async game_profile_cpu to stop on Detach")
	}

	if _, err := bridge.CallTool(context.Background(), mcp.ToolProfileCPU, json.RawMessage(`{"seconds":0.05,"path":"after-detach.pprof"}`)); err != nil {
		t.Fatalf("follow-up game_profile_cpu after detach failed: %v", err)
	}
}
