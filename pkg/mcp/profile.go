//go:build !release

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/automation"
)

var profileFileSeq atomic.Uint64

var (
	schemaProfileCPU = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"seconds": {
				"type": "number",
				"exclusiveMinimum": 0,
				"maximum": 60,
				"description": "Duration to sample CPU usage in seconds (default 5, maximum 60)."
			},
			"top": {
				"type": "integer",
				"minimum": 0,
				"maximum": 200,
				"description": "Maximum number of top functions to return (default 25; 0 returns all functions)."
			},
			"path": {
				"type": "string",
				"description": "Optional relative output path under Config.ProfileDir (must end in .pprof, .prof, or .pb.gz). When omitted and Config.ProfileDir is set, an auto-named .pprof file is written inside Config.ProfileDir."
			}
		}
	}`)

	schemaProfileHeap = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"top": {
				"type": "integer",
				"minimum": 0,
				"maximum": 200,
				"description": "Maximum number of top functions to return (default 25; 0 returns all functions)."
			},
			"path": {
				"type": "string",
				"description": "Optional relative output path under Config.ProfileDir (must end in .pprof, .prof, or .pb.gz). When omitted and Config.ProfileDir is set, an auto-named .pprof file is written inside Config.ProfileDir."
			}
		}
	}`)
)

func (b *Bridge) profileTools() []automation.Tool {
	return []automation.Tool{
		{
			Name:        ToolProfileCPU,
			Description: "Sample CPU usage of the running game for a capped number of seconds without blocking the game loop, save the raw pprof profile under Config.ProfileDir via os.Root, and return a JSON summary of the top functions by flat and cumulative cost with file:line locations. Refuses a second concurrent CPU profile and reports unavailability on WebAssembly.",
			InputSchema: schemaProfileCPU,
			Start:       b.handleProfileCPUStart,
		},
		{
			Name:        ToolProfileHeap,
			Description: "Run runtime.GC and capture a Go heap profile (in-use and allocation samples) of the running game, save the raw pprof profile under Config.ProfileDir via os.Root, and return a JSON summary of the top allocating/retaining functions with file:line locations.",
			InputSchema: schemaProfileHeap,
			Handler:     b.handleProfileHeap,
		},
	}
}

type profileCPUArgs struct {
	Seconds *float64 `json:"seconds"`
	Top     *int     `json:"top"`
	Path    string   `json:"path"`
}

type profileHeapArgs struct {
	Top  *int   `json:"top"`
	Path string `json:"path"`
}

func (b *Bridge) handleProfileCPUStart(ctx context.Context, raw json.RawMessage, reply func(any, error)) {
	if ctx == nil {
		ctx = context.Background()
	}
	args, err := decodeArgs[profileCPUArgs](raw)
	if err != nil {
		reply(nil, err)
		return
	}
	if !gamedebug.Enabled() {
		reply(nil, errors.New("mcp: runtime profiling is disabled in release builds"))
		return
	}

	seconds := DefaultProfileCPUSeconds
	if args.Seconds != nil {
		seconds = *args.Seconds
	}
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 || seconds > MaxProfileCPUSeconds {
		reply(nil, fmt.Errorf("mcp: profile seconds must be in (0, %.0f] (got %v)", MaxProfileCPUSeconds, seconds))
		return
	}

	top, err := resolveProfileTop(args.Top)
	if err != nil {
		reply(nil, err)
		return
	}

	profileDir, relPath, err := b.resolveProfileOutputPath("cpu", args.Path)
	if err != nil {
		reply(nil, err)
		return
	}

	var buf bytes.Buffer
	if err := gamedebug.StartCPUProfile(&buf); err != nil {
		reply(nil, fmt.Errorf("mcp: start CPU profile: %w", err))
		return
	}

	duration := time.Duration(seconds * float64(time.Second))
	if duration <= 0 {
		duration = time.Millisecond
	}

	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	b.profileMu.Lock()
	b.profileCancel = cancel
	b.profileDone = stopped
	b.profileMu.Unlock()

	go func() {
		defer cancel()
		timer := time.NewTimer(duration)
		defer timer.Stop()
		var canceled bool
		select {
		case <-timer.C:
		case <-runCtx.Done():
			canceled = true
		}
		gamedebug.StopCPUProfile()
		b.profileMu.Lock()
		if b.profileDone == stopped {
			b.profileCancel = nil
			b.profileDone = nil
		}
		b.profileMu.Unlock()
		close(stopped)
		if canceled {
			cancelErr := runCtx.Err()
			if ctx.Err() != nil {
				cancelErr = ctx.Err()
			}
			reply(nil, cancelErr)
			return
		}
		res, err := finalizeProfileResult(gamedebug.ProfileKindCPU, seconds, buf.Bytes(), top, profileDir, relPath)
		reply(res, err)
	}()
}

func (b *Bridge) stopProfileOnCleanup() {
	if b == nil {
		return
	}
	b.profileMu.Lock()
	cancel := b.profileCancel
	done := b.profileDone
	b.profileCancel = nil
	b.profileDone = nil
	b.profileMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (b *Bridge) handleProfileHeap(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[profileHeapArgs](raw)
	if err != nil {
		return nil, err
	}
	if !gamedebug.Enabled() {
		return nil, errors.New("mcp: runtime profiling is disabled in release builds")
	}

	top, err := resolveProfileTop(args.Top)
	if err != nil {
		return nil, err
	}

	profileDir, relPath, err := b.resolveProfileOutputPath("heap", args.Path)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if err := gamedebug.WriteHeapProfile(&buf); err != nil {
		return nil, fmt.Errorf("mcp: write heap profile: %w", err)
	}
	return finalizeProfileResult(gamedebug.ProfileKindHeap, 0, buf.Bytes(), top, profileDir, relPath)
}

func resolveProfileTop(arg *int) (int, error) {
	top := DefaultProfileTop
	if arg != nil {
		top = *arg
	}
	if top < 0 || top > MaxProfileTop {
		return 0, fmt.Errorf("mcp: profile top must be between 0 and %d (got %d)", MaxProfileTop, top)
	}
	return top, nil
}

func (b *Bridge) resolveProfileOutputPath(prefix, requested string) (profileDir, relPath string, err error) {
	profileDir = strings.TrimSpace(b.cfg.ProfileDir)
	req := strings.TrimSpace(requested)
	if req != "" {
		if profileDir == "" {
			return "", "", errors.New("mcp: profile output path requested but Config.ProfileDir is not configured")
		}
		clean, err := sanitizeProfilePath(req)
		if err != nil {
			return "", "", err
		}
		return profileDir, clean, nil
	}
	if profileDir == "" {
		return "", "", nil
	}
	seq := profileFileSeq.Add(1)
	autoName := fmt.Sprintf("%s-%s-%d.pprof", prefix, time.Now().UTC().Format("20060102-150405"), seq)
	return profileDir, autoName, nil
}

func finalizeProfileResult(kind gamedebug.ProfileKind, durationSec float64, raw []byte, top int, profileDir, relPath string) (ProfileResult, error) {
	sum, err := gamedebug.Summarize(raw, top)
	if err != nil {
		return ProfileResult{}, fmt.Errorf("mcp: summarize %s profile: %w", kind, err)
	}

	var savedRel, savedAbs string
	if profileDir != "" && relPath != "" {
		if err := writeConfinedProfile(profileDir, relPath, raw); err != nil {
			return ProfileResult{}, err
		}
		savedRel = relPath
		if absDir, err := filepath.Abs(profileDir); err == nil {
			savedAbs = filepath.Join(absDir, filepath.FromSlash(relPath))
		} else {
			savedAbs = filepath.Join(profileDir, filepath.FromSlash(relPath))
		}
	}

	funcs := make([]ProfileFunctionResult, len(sum.Entries))
	for i, e := range sum.Entries {
		funcs[i] = ProfileFunctionResult{
			Function:      e.Function,
			File:          e.File,
			Line:          e.Line,
			Location:      e.Location,
			Flat:          e.Flat,
			FlatPct:       e.FlatPct,
			Cum:           e.Cum,
			CumPct:        e.CumPct,
			InuseBytes:    e.InuseBytes,
			InusePct:      e.InusePct,
			InuseCumBytes: e.InuseCumBytes,
			InuseCumPct:   e.InuseCumPct,
			AllocBytes:    e.AllocBytes,
			AllocPct:      e.AllocPct,
			AllocCumBytes: e.AllocCumBytes,
			AllocCumPct:   e.AllocCumPct,
		}
	}

	resKind := string(sum.Kind)
	if resKind == "" || resKind == string(gamedebug.ProfileKindUnknown) {
		resKind = string(kind)
	}

	return ProfileResult{
		Kind:            resKind,
		SampleType:      sum.SampleType,
		Unit:            sum.Unit,
		DurationSeconds: durationSec,
		DurationNanos:   sum.DurationNanos,
		Path:            savedRel,
		AbsPath:         savedAbs,
		Bytes:           len(raw),
		Total:           sum.Total,
		TotalInuseBytes: sum.TotalInuse,
		TotalAllocBytes: sum.TotalAlloc,
		TotalFunctions:  sum.TotalFunctions,
		Functions:       funcs,
	}, nil
}

func sanitizeProfilePath(p string) (string, error) {
	if p == "" {
		return "", errors.New("mcp: empty profile path")
	}
	if strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("mcp: invalid profile path %q: contains NUL byte", p)
	}
	if strings.ContainsAny(p, "\\:") {
		return "", fmt.Errorf("mcp: invalid profile path %q: must be a relative slash-separated path", p)
	}
	lower := strings.ToLower(p)
	if !strings.HasSuffix(lower, ".pprof") && !strings.HasSuffix(lower, ".prof") && !strings.HasSuffix(lower, ".pb.gz") {
		return "", fmt.Errorf("mcp: invalid profile path %q: must end in .pprof, .prof, or .pb.gz", p)
	}
	if strings.HasPrefix(p, "/") || filepath.IsAbs(p) {
		return "", fmt.Errorf("mcp: invalid profile path %q: absolute paths are not allowed", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("mcp: invalid profile path %q: parent traversal is not allowed", p)
		}
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("mcp: invalid profile path %q: path escapes ProfileDir", p)
	}
	return cleaned, nil
}

func writeConfinedProfile(dir, relSlash string, data []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mcp: create ProfileDir: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("mcp: open ProfileDir: %w", err)
	}
	defer root.Close()

	if parent := path.Dir(relSlash); parent != "." && parent != "" {
		var cur string
		for _, seg := range strings.Split(parent, "/") {
			if cur == "" {
				cur = seg
			} else {
				cur = filepath.Join(cur, seg)
			}
			if err := root.Mkdir(cur, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
				return fmt.Errorf("mcp: create profile directory %q: %w", cur, err)
			}
		}
	}
	f, err := root.OpenFile(filepath.FromSlash(relSlash), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("mcp: write profile %q: %w", relSlash, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("mcp: write profile %q: %w", relSlash, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("mcp: close profile %q: %w", relSlash, err)
	}
	return nil
}
