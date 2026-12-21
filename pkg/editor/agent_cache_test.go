//go:build !ios && !android && !js

package editor

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/agentdir"
)

// init keeps the package's tests from reading or writing the person's agents-cache.yaml and from running the agent binaries installed on the machine; the tests below build their own localAgentProbe.
func init() {
	localAgentCachePath = func() (string, error) { return "", errors.New("editor tests keep no agent cache") }
	probeLocalAgent = func(_ context.Context, name, path string) (agentdir.Info, error) {
		return agentdir.Info{Name: name, Path: path, SignIn: agentdir.Unknown}, nil
	}
}

// fakeAgentDir writes a claude script into a new directory that prints version for --version, appending a line to the returned count file on each call.
func fakeAgentDir(t *testing.T, version string, exit int) (dir, count string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a shell script")
	}
	dir = t.TempDir()
	count = filepath.Join(t.TempDir(), "probes")
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo probe >> '" + count + "'; echo '" + version + "'; exit " + string(rune('0'+exit)) + "; fi\nexit 2\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, count
}

func probeCount(t *testing.T, count string) int {
	t.Helper()
	data, err := os.ReadFile(count)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "probe\n")
}

// isolateUserConfig points the user config directory, and with it agents.yaml and agents-cache.yaml, at a temporary home.
func isolateUserConfig(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
}

// waitUntil polls cond until it holds, failing the test after ten seconds.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestFirstRunDetectionProbesAgentsOffTheUIThreadAndReusesTheCacheForADay(t *testing.T) {
	isolateUserConfig(t)
	bin, count := fakeAgentDir(t, "2.1.0 (Claude Code)", 0)
	defs, err := UserAgentDefinitions()
	if err != nil {
		t.Fatal(err)
	}
	cachePath, err := defaultAgentCachePath()
	if err != nil {
		t.Fatal(err)
	}
	agentsYAML, err := DefaultAgentDefinitionsPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(filepath.Dir(agentsYAML), "agents-cache.yaml"); cachePath != want {
		t.Fatalf("cache path = %q, want %q beside agents.yaml", cachePath, want)
	}
	start := time.Date(2026, 12, 20, 9, 30, 15, 500, time.UTC)
	now := start
	// release holds the first --version back, so the test sees detection return before the probe finishes.
	release := make(chan struct{})
	prev := newLocalAgentProbe
	newLocalAgentProbe = func() localAgentProbe {
		return localAgentProbe{
			defs: defs,
			resolve: func(name string) (string, bool) {
				return searchBinaryInDirs(name, []string{bin}, []string{""}, runtime.GOOS)
			},
			probe: func(ctx context.Context, name, path string) (agentdir.Info, error) {
				<-release
				return agentdir.Probe(ctx, name, path)
			},
			cachePath: cachePath,
			now:       now,
		}
	}
	t.Cleanup(func() { newLocalAgentProbe = prev })
	ed, err := NewDemo()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ed.RunHeadless(func() { _ = ed.Close() }) })

	pick := func(opts []FirstRunAgentOption) FirstRunAgentOption {
		t.Helper()
		for _, opt := range opts {
			if opt.Kind == "claude" {
				return opt
			}
		}
		t.Fatal("no claude option")
		return FirstRunAgentOption{}
	}
	refresh := func() (opt FirstRunAgentOption) {
		t.Helper()
		ed.RunHeadless(func() { opt = pick(ed.RefreshDetectedLocalAgents()) })
		return opt
	}
	shown := func() (opt FirstRunAgentOption) {
		ed.RunHeadless(func() { opt = pick(ed.DetectedLocalAgents()) })
		return opt
	}
	probing := func() bool {
		ed.firstRun.mu.Lock()
		defer ed.firstRun.mu.Unlock()
		return ed.firstRun.agentProbing
	}

	opt := refresh()
	if !opt.Detected || opt.Version != "" || opt.Description != "Found on this computer" || opt.ExecutablePath != filepath.Join(bin, "claude") {
		t.Fatalf("claude option before the probe finished = %+v", opt)
	}
	close(release)
	waitUntil(t, "the background probe to fill in the version", func() bool { return shown().Version == "2.1.0" })
	if opt := shown(); opt.Description != "Found on this computer · 2.1.0" {
		t.Fatalf("claude option after the probe = %+v", opt)
	}
	waitUntil(t, "the probe pass to finish", func() bool { return !probing() })
	if n := probeCount(t, count); n != 1 {
		t.Fatalf("first detection ran --version %d times, want 1", n)
	}
	data, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	cache, err := agentdir.DecodeCache(data)
	if err != nil {
		t.Fatalf("agents-cache.yaml does not decode: %v\n%s", err, data)
	}
	want := agentdir.Info{Name: "claude", Path: filepath.Join(bin, "claude"), Version: "2.1.0 (Claude Code)", SignIn: agentdir.Unknown, Checked: start.Truncate(time.Second)}
	if len(cache.Agents) != 1 || cache.Agents[0].Name != want.Name || cache.Agents[0].Path != want.Path || cache.Agents[0].Version != want.Version || cache.Agents[0].SignIn != want.SignIn || !cache.Agents[0].Checked.Equal(want.Checked) {
		t.Fatalf("cache agents = %+v, want [%+v]", cache.Agents, want)
	}
	again, err := agentdir.EncodeCache(cache)
	if err != nil || !bytes.Equal(again, data) {
		t.Fatalf("agents-cache.yaml does not read back unchanged (%v):\n%s\n%s", err, data, again)
	}
	info, err := os.Stat(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("agents-cache.yaml mode = %v, want 0600", perm)
	}

	now = start.Add(23 * time.Hour)
	if opt := refresh(); opt.Version != "2.1.0" {
		t.Fatalf("claude option from the cache = %+v", opt)
	}
	if probing() {
		t.Fatal("detection within a day started a probe pass")
	}
	if n := probeCount(t, count); n != 1 {
		t.Fatalf("detection within a day ran --version again (%d calls)", n)
	}
	if after, _ := os.ReadFile(cachePath); !bytes.Equal(after, data) {
		t.Fatalf("detection within a day rewrote the cache:\n%s", after)
	}

	now = start.Add(25 * time.Hour)
	if opt := refresh(); opt.Version != "2.1.0" {
		t.Fatalf("claude option while its day-old entry is probed again = %+v", opt)
	}
	waitUntil(t, "the day-old entry to be probed again", func() bool { return probeCount(t, count) == 2 && !probing() })
}

// TestLocalAgentProbeGivesScriptAgentsTheRunnersPATH runs a script agent whose interpreter sits beside it, the way nvm installs node beside codex, under launchd's minimal PATH.
func TestLocalAgentProbeGivesScriptAgentsTheRunnersPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a shell script")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fakenode"), []byte("#!/bin/sh\necho codex-cli 0.46.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(dir, "codex")
	if err := os.WriteFile(codex, []byte("#!/usr/bin/env fakenode\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	if _, err := agentdir.Probe(context.Background(), "codex", codex); err == nil {
		t.Fatal("the script agent found its interpreter without an enriched PATH, so this test proves nothing")
	}
	info, err := probeLocalAgentBinary(context.Background(), "codex", codex)
	if err != nil {
		t.Fatalf("probe under the minimal PATH: %v", err)
	}
	if info.Version != "codex-cli 0.46.0" {
		t.Fatalf("Version = %q", info.Version)
	}
}

func TestLocalAgentProbeKeepsAFailedProbeAndReplacesABrokenCache(t *testing.T) {
	bin, count := fakeAgentDir(t, "", 1)
	cachePath := filepath.Join(t.TempDir(), "nsgo-game", "agents-cache.yaml")
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, []byte("version: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	run := func() map[string]agentdir.Info {
		return localAgentProbe{
			defs: BuiltinAgentDefinitions(),
			resolve: func(name string) (string, bool) {
				return searchBinaryInDirs(name, []string{bin}, []string{""}, runtime.GOOS)
			},
			probe:     agentdir.Probe,
			cachePath: cachePath,
			now:       now,
		}.run(context.Background())
	}
	found := run()
	if got := found["claude"]; got.Path != filepath.Join(bin, "claude") || got.Version != "" {
		t.Fatalf("claude = %+v, want found without a version", got)
	}
	if len(found) != 1 {
		t.Fatalf("found %d agents, want only claude", len(found))
	}
	data, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agentdir.DecodeCache(data); err != nil {
		t.Fatalf("the broken cache was not replaced: %v\n%s", err, data)
	}
	now = now.Add(time.Hour)
	run()
	if n := probeCount(t, count); n != 1 {
		t.Fatalf("a failed --version ran %d times within a day, want 1", n)
	}
}

func TestAgentVersionLabel(t *testing.T) {
	for printed, want := range map[string]string{
		"2.1.0 (Claude Code)":          "2.1.0",
		"codex-cli 0.46.0":             "0.46.0",
		"kimi, version 0.40\nmore":     "0.40",
		"v1.2.3":                       "v1.2.3",
		"opencode":                     "",
		"":                             "",
		strings.Repeat("9", 40) + " x": strings.Repeat("9", 32),
	} {
		if got := agentVersionLabel(printed); got != want {
			t.Errorf("agentVersionLabel(%q) = %q, want %q", printed, got, want)
		}
	}
}

// TestRunnerAndCacheAcceptTheSameModelIDs holds the runner's model and reasoning-effort check to agentdir.ValidateModelID, the rule agents-cache.yaml is read with.
func TestRunnerAndCacheAcceptTheSameModelIDs(t *testing.T) {
	for _, v := range []string{"gpt-5", "claude-opus-4", "vendor/model@2025+beta", "o3:high", "x-", strings.Repeat("x", 128), "-x", "--flag", "--dangerously-skip-permissions", "-", "bad model", "gpt;rm", "a\"b", "a=b", "é", strings.Repeat("x", 129)} {
		cacheErr := agentdir.ValidateModelID(v)
		for _, label := range []string{"model", "reasoning effort"} {
			runnerErr := validateCLIModelValue(label, v)
			if (cacheErr == nil) != (runnerErr == nil) {
				t.Errorf("%s %q: agentdir.ValidateModelID = %v, runner = %v", label, v, cacheErr, runnerErr)
			}
		}
	}
	for _, v := range []string{"-x", "--flag"} {
		if validateCLIModelValue("model", v) == nil {
			t.Errorf("runner accepted model %q", v)
		}
	}
	if err := validateCLIModelValue("model", "vendor/model@2025+beta"); err != nil {
		t.Errorf("runner refused vendor/model@2025+beta: %v", err)
	}
}

// TestFirstRunDetectionReprobesWhenAskedDuringAPass covers a re-scan that finds an agent at another path while a probe pass is still running: the newer pass waits for the running one and then fills in the version, instead of being dropped.
func TestFirstRunDetectionReprobesWhenAskedDuringAPass(t *testing.T) {
	isolateUserConfig(t)
	oldBin, _ := fakeAgentDir(t, "2.1.0 (Claude Code)", 0)
	newBin, _ := fakeAgentDir(t, "2.2.0 (Claude Code)", 0)
	defs, err := UserAgentDefinitions()
	if err != nil {
		t.Fatal(err)
	}
	cachePath, err := defaultAgentCachePath()
	if err != nil {
		t.Fatal(err)
	}
	var binMu sync.Mutex
	bin := oldBin
	release := make(chan struct{})
	prev := newLocalAgentProbe
	newLocalAgentProbe = func() localAgentProbe {
		binMu.Lock()
		dir := bin
		binMu.Unlock()
		return localAgentProbe{
			defs: defs,
			resolve: func(name string) (string, bool) {
				return searchBinaryInDirs(name, []string{dir}, []string{""}, runtime.GOOS)
			},
			probe: func(ctx context.Context, name, path string) (agentdir.Info, error) {
				<-release
				return agentdir.Probe(ctx, name, path)
			},
			cachePath: cachePath,
			now:       time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC),
		}
	}
	t.Cleanup(func() { newLocalAgentProbe = prev })
	ed, err := NewDemo()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ed.RunHeadless(func() { _ = ed.Close() }) })

	claude := func(opts []FirstRunAgentOption) FirstRunAgentOption {
		t.Helper()
		for _, opt := range opts {
			if opt.Kind == "claude" {
				return opt
			}
		}
		t.Fatal("no claude option")
		return FirstRunAgentOption{}
	}
	var opt FirstRunAgentOption
	ed.RunHeadless(func() { opt = claude(ed.RefreshDetectedLocalAgents()) })
	if opt.ExecutablePath != filepath.Join(oldBin, "claude") || opt.Version != "" {
		t.Fatalf("first detection = %+v", opt)
	}
	binMu.Lock()
	bin = newBin
	binMu.Unlock()
	ed.RunHeadless(func() { opt = claude(ed.RefreshDetectedLocalAgents()) })
	if opt.ExecutablePath != filepath.Join(newBin, "claude") || opt.Version != "" {
		t.Fatalf("re-scan during the first pass = %+v", opt)
	}
	close(release)
	waitUntil(t, "the re-scan's pass to fill in the new agent's version", func() bool {
		ed.RunHeadless(func() { opt = claude(ed.DetectedLocalAgents()) })
		return opt.Version == "2.2.0"
	})
	waitUntil(t, "both passes to finish", func() bool {
		ed.firstRun.mu.Lock()
		defer ed.firstRun.mu.Unlock()
		return !ed.firstRun.agentProbing && ed.firstRun.agentProbeNext == nil
	})
}
